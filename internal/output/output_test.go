package output

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestWriteSuccessJSONAndSecretRedaction(t *testing.T) {
	var buf bytes.Buffer
	secret := "super-secret-token-xyz"
	data := map[string]any{
		"message": "connected with " + secret,
	}
	if err := WriteSuccessJSON(&buf, data, nil, secret); err != nil {
		t.Fatalf("WriteSuccessJSON: %v", err)
	}
	raw := buf.String()
	if strings.Contains(raw, secret) {
		t.Fatalf("secret leaked in JSON output: %s", raw)
	}
	if strings.Count(raw, "\n") != 1 {
		t.Fatalf("expected single-line JSON output, got %q", raw)
	}
	var env Envelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if env.SchemaVersion != 1 || !env.Ok || env.Error != nil {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}

func TestWriteErrorJSON(t *testing.T) {
	var buf bytes.Buffer
	secret := "tok-99999"
	cerr := NewError("AUTH_FAILED", "bad token "+secret, ExitConnectionOrAuth, false)
	if err := WriteErrorJSON(&buf, cerr, secret); err != nil {
		t.Fatalf("WriteErrorJSON: %v", err)
	}
	raw := buf.String()
	if strings.Contains(raw, secret) {
		t.Fatalf("secret leaked in error JSON: %s", raw)
	}
	var env Envelope
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if env.SchemaVersion != 1 || env.Ok || env.Error == nil || env.Error.Code != "AUTH_FAILED" || env.Error.Retryable {
		t.Fatalf("unexpected error envelope: %+v", env)
	}
}
