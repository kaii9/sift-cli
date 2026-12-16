package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/kaii9/sift-cli/internal/config"
	"github.com/kaii9/sift-cli/internal/output"
	"github.com/kaii9/sift-cli/internal/version"
)

const (
	DefaultRPCTimeout    = 15 * time.Second
	DefaultSubmitTimeout = 30 * time.Second
	maxRPCResponseBytes  = 16 << 20 // 16 MiB
)

var errRedirectBlocked = errors.New("HTTP redirect disallowed for local Sift Engine connection")

// Client communicates with the local Sift Engine HTTP RPC and SSE endpoints over 127.0.0.1.
type Client struct {
	baseURL       string
	token         string
	httpClient    *http.Client
	sseHTTPClient *http.Client
}

// NewClient constructs a local loopback-only Sift Engine client with redirects and proxies disabled.
func NewClient(cfg config.Config, rpcTimeout time.Duration) *Client {
	if rpcTimeout <= 0 {
		rpcTimeout = DefaultRPCTimeout
	}
	tr := &http.Transport{
		Proxy: nil, // Never route 127.0.0.1 through system/env proxies.
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: rpcTimeout,
		IdleConnTimeout:       30 * time.Second,
	}
	return NewClientWithTransport(cfg, tr, rpcTimeout)
}

// NewClientWithTransport allows injecting a custom RoundTripper (primarily for unit tests).
func NewClientWithTransport(cfg config.Config, rt http.RoundTripper, rpcTimeout time.Duration) *Client {
	if rpcTimeout <= 0 {
		rpcTimeout = DefaultRPCTimeout
	}
	noRedirect := func(req *http.Request, via []*http.Request) error {
		return errRedirectBlocked
	}
	return &Client{
		baseURL: cfg.Endpoint(),
		token:   cfg.Token,
		httpClient: &http.Client{
			Transport:     rt,
			Timeout:       rpcTimeout,
			CheckRedirect: noRedirect,
		},
		sseHTTPClient: &http.Client{
			Transport:     rt,
			Timeout:       0, // Streaming response bounded by request context.
			CheckRedirect: noRedirect,
		},
	}
}

// Endpoint returns the fixed 127.0.0.1 base URL.
func (c *Client) Endpoint() string {
	return c.baseURL
}

type rpcRequest struct {
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
}

// Ping verifies local connectivity and authentication, returning the engine version string.
func (c *Client) Ping(ctx context.Context) (string, *output.CLIError) {
	var ver string
	if err := c.CallRPC(ctx, "ping", map[string]any{}, &ver); err != nil {
		return "", err
	}
	ver = strings.TrimSpace(ver)
	if ver == "" {
		return "", output.NewError("ENGINE_ERROR", "engine returned an empty version on ping", output.ExitSubmissionOrTaskError, false)
	}
	return ver, nil
}

// CallRPC invokes a non-mutating or idempotent RPC method on POST /api/rpc.
func (c *Client) CallRPC(ctx context.Context, method string, params any, out any) *output.CLIError {
	return c.doRPC(ctx, method, params, out, false)
}

// CallSubmitRPC invokes a side-effecting submission RPC (e.g. download).
// Once dispatched over the wire, any ambiguous failure (timeout, disconnect, 5xx, bad JSON)
// maps to SUBMISSION_UNKNOWN (retryable=false, exit=5) and NEVER retries automatically.
func (c *Client) CallSubmitRPC(ctx context.Context, method string, params any, out any) *output.CLIError {
	return c.doRPC(ctx, method, params, out, true)
}

func (c *Client) doRPC(ctx context.Context, method string, params any, out any, isSubmission bool) *output.CLIError {
	payload, err := json.Marshal(rpcRequest{
		Method: method,
		Params: params,
	})
	if err != nil {
		return output.NewError("INVALID_ARGUMENT", fmt.Sprintf("failed to encode RPC payload: %v", err), output.ExitInvalidArgs, false)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/rpc", bytes.NewReader(payload))
	if err != nil {
		return output.NewError("INVALID_CONFIG", fmt.Sprintf("failed to build RPC request: %v", err), output.ExitInvalidArgs, false)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "sift-cli/"+version.ClientVersion)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return c.classifyTransportError(err, isSubmission)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRPCResponseBytes+1))
	if readErr != nil {
		if isSubmission {
			return submissionUnknownError("connection interrupted while reading download submission response")
		}
		return output.NewError(
			"ENGINE_ERROR",
			output.Redact(fmt.Sprintf("failed to read engine response: %v", readErr), c.token),
			output.ExitSubmissionOrTaskError,
			true,
		)
	}
	if int64(len(body)) > maxRPCResponseBytes {
		if isSubmission {
			return submissionUnknownError("download submission response exceeded maximum allowed size")
		}
		return output.NewError("ENGINE_ERROR", "engine response exceeded maximum size", output.ExitSubmissionOrTaskError, false)
	}

	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return output.NewError(
			"AUTH_FAILED",
			"local Sift Engine rejected the access token (HTTP 401); check your local token configuration",
			output.ExitConnectionOrAuth,
			false,
		)
	case http.StatusForbidden:
		return output.NewError(
			"FORBIDDEN",
			"local Sift Engine forbade this request (HTTP 403)",
			output.ExitConnectionOrAuth,
			false,
		)
	case http.StatusTooManyRequests:
		return output.NewError(
			"AUTH_FAILED",
			"local Sift Engine rate-limited authentication attempts (HTTP 429); wait and check your token",
			output.ExitConnectionOrAuth,
			true,
		)
	case http.StatusBadRequest:
		msg := extractHTTPError(body, "engine rejected malformed RPC request (HTTP 400)")
		code := "ENGINE_ERROR"
		if isSubmission {
			code = "DOWNLOAD_REJECTED"
		}
		return output.NewError(code, output.Redact(msg, c.token), output.ExitSubmissionOrTaskError, false)
	case http.StatusOK:
		// Continue below.
	default:
		if isSubmission {
			return submissionUnknownError(fmt.Sprintf("engine returned unexpected HTTP %d during download submission", resp.StatusCode))
		}
		return output.NewError(
			"ENGINE_ERROR",
			output.Redact(fmt.Sprintf("engine returned unexpected HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), c.token),
			output.ExitSubmissionOrTaskError,
			resp.StatusCode >= 500,
		)
	}

	var rpcResp rpcResponse
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		if isSubmission {
			return submissionUnknownError("malformed JSON response after download submission")
		}
		return output.NewError(
			"ENGINE_ERROR",
			output.Redact(fmt.Sprintf("invalid JSON from Sift Engine: %v", err), c.token),
			output.ExitSubmissionOrTaskError,
			false,
		)
	}

	if strings.TrimSpace(rpcResp.Error) != "" {
		code := "ENGINE_ERROR"
		if isSubmission {
			code = "DOWNLOAD_REJECTED"
		}
		return output.NewError(code, output.Redact(strings.TrimSpace(rpcResp.Error), c.token), output.ExitSubmissionOrTaskError, false)
	}

	if out != nil {
		if len(rpcResp.Result) == 0 || string(bytes.TrimSpace(rpcResp.Result)) == "null" {
			if isSubmission {
				return submissionUnknownError("engine returned empty result after download submission")
			}
			return nil
		}
		if err := json.Unmarshal(rpcResp.Result, out); err != nil {
			if isSubmission {
				return submissionUnknownError(fmt.Sprintf("failed to decode download submission response: %v", err))
			}
			return output.NewError(
				"ENGINE_ERROR",
				output.Redact(fmt.Sprintf("unexpected result format for %s: %v", method, err), c.token),
				output.ExitSubmissionOrTaskError,
				false,
			)
		}
	}
	return nil
}

func (c *Client) classifyTransportError(err error, isSubmission bool) *output.CLIError {
	if errors.Is(err, errRedirectBlocked) {
		return output.NewError(
			"REDIRECT_BLOCKED",
			"refused HTTP redirect from local Sift Engine endpoint",
			output.ExitConnectionOrAuth,
			false,
		)
	}
	if isConnRefused(err) {
		return output.NewError(
			"ENGINE_UNREACHABLE",
			fmt.Sprintf("cannot connect to local Sift Engine at %s; make sure Sift is running with local access enabled", c.baseURL),
			output.ExitConnectionOrAuth,
			true,
		)
	}
	if isSubmission {
		return submissionUnknownError("connection interrupted or timed out after sending download request")
	}
	if errors.Is(err, context.DeadlineExceeded) || isNetTimeout(err) {
		return output.NewError(
			"ENGINE_TIMEOUT",
			fmt.Sprintf("request to local Sift Engine at %s timed out", c.baseURL),
			output.ExitConnectionOrAuth,
			true,
		)
	}
	return output.NewError(
		"ENGINE_UNREACHABLE",
		output.Redact(fmt.Sprintf("failed to reach local Sift Engine at %s: %v", c.baseURL, err), c.token),
		output.ExitConnectionOrAuth,
		true,
	)
}

func submissionUnknownError(detail string) *output.CLIError {
	return output.NewError(
		"SUBMISSION_UNKNOWN",
		"提交结果未知，请核对已有任务（运行 sift-cli tasks --json）",
		output.ExitSubmissionOrTaskError,
		false,
	).WithDetails(map[string]any{
		"reason": detail,
		"action": "Run `sift-cli tasks --json` before deciding whether to retry.",
	})
}

func extractHTTPError(body []byte, fallback string) string {
	var m map[string]any
	if json.Unmarshal(body, &m) == nil {
		if s, ok := m["error"].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	if s := strings.TrimSpace(string(body)); s != "" && len(s) <= 200 {
		return s
	}
	return fallback
}

func isConnRefused(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		if errors.Is(opErr.Err, syscall.ECONNREFUSED) {
			return true
		}
		if strings.Contains(strings.ToLower(opErr.Err.Error()), "connection refused") ||
			strings.Contains(strings.ToLower(opErr.Err.Error()), "actively refused") {
			return true
		}
	}
	return false
}

func isNetTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
