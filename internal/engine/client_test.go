package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kaii9/sift-cli/internal/config"
	"github.com/kaii9/sift-cli/internal/output"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func makeResponse(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header)
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestClientPingSuccess(t *testing.T) {
	cfg := config.Config{Host: config.FixedLoopbackHost, Port: 8787, Token: "secret-tok-123"}
	var gotAuth string
	var gotURL string
	c := NewClientWithTransport(cfg, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotAuth = r.Header.Get("Authorization")
		gotURL = r.URL.String()
		return makeResponse(http.StatusOK, `{"result":"2.7.0"}`, nil), nil
	}), 5*time.Second)

	ver, cerr := c.Ping(context.Background())
	if cerr != nil {
		t.Fatalf("Ping failed: %v", cerr)
	}
	if ver != "2.7.0" {
		t.Fatalf("expected 2.7.0, got %q", ver)
	}
	if gotAuth != "Bearer secret-tok-123" {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	if gotURL != "http://127.0.0.1:8787/api/rpc" {
		t.Fatalf("unexpected URL: %q", gotURL)
	}
}

func TestClientRejectsRedirect(t *testing.T) {
	cfg := config.Config{Host: config.FixedLoopbackHost, Port: 8787, Token: "secret-tok-123"}
	calls := 0
	c := NewClientWithTransport(cfg, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return makeResponse(http.StatusFound, "", map[string]string{"Location": "http://evil.example/steal"}), nil
	}), 5*time.Second)

	_, cerr := c.Ping(context.Background())
	if cerr == nil || cerr.Code != "REDIRECT_BLOCKED" || cerr.ExitCode != output.ExitConnectionOrAuth {
		t.Fatalf("expected REDIRECT_BLOCKED (exit 3), got %+v", cerr)
	}
	if calls != 1 {
		t.Fatalf("expected exactly 1 HTTP call (no redirect follow), got %d", calls)
	}
}

func TestClientAuthFailedAndConnRefused(t *testing.T) {
	cfg := config.Config{Host: config.FixedLoopbackHost, Port: 8787, Token: "wrong-tok-999"}

	c401 := NewClientWithTransport(cfg, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return makeResponse(http.StatusUnauthorized, `{"error":"unauthorized"}`, nil), nil
	}), 5*time.Second)
	_, cerr := c401.Ping(context.Background())
	if cerr == nil || cerr.Code != "AUTH_FAILED" || cerr.ExitCode != output.ExitConnectionOrAuth {
		t.Fatalf("expected AUTH_FAILED (exit 3), got %+v", cerr)
	}
	if strings.Contains(cerr.Message, cfg.Token) {
		t.Fatalf("token leaked in AUTH_FAILED message: %s", cerr.Message)
	}

	cRefused := NewClientWithTransport(cfg, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}), 5*time.Second)
	_, cerr = cRefused.Ping(context.Background())
	if cerr == nil || cerr.Code != "ENGINE_UNREACHABLE" || cerr.ExitCode != output.ExitConnectionOrAuth {
		t.Fatalf("expected ENGINE_UNREACHABLE (exit 3), got %+v", cerr)
	}
}

func TestCallSubmitRPCDisconnectReturnsSubmissionUnknownWithoutRetry(t *testing.T) {
	cfg := config.Config{Host: config.FixedLoopbackHost, Port: 8787, Token: "tok-submit-1"}
	calls := 0
	c := NewClientWithTransport(cfg, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected EOF")
	}), 5*time.Second)

	var out map[string]any
	cerr := c.CallSubmitRPC(context.Background(), "download", map[string]any{"videoId": "vid-1"}, &out)
	if cerr == nil || cerr.Code != "SUBMISSION_UNKNOWN" || cerr.ExitCode != output.ExitSubmissionOrTaskError || cerr.Retryable {
		t.Fatalf("expected non-retryable SUBMISSION_UNKNOWN (exit 5), got %+v", cerr)
	}
	if calls != 1 {
		t.Fatalf("CallSubmitRPC must NEVER auto-retry; got %d calls", calls)
	}
}
