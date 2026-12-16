package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/kaii9/sift-cli/internal/version"
)

// Standardized process exit codes defined by Sift CLI contract v1.
const (
	ExitOK                    = 0
	ExitInvalidArgs           = 2
	ExitConnectionOrAuth      = 3
	ExitUnsupportedOrParse    = 4
	ExitSubmissionOrTaskError = 5
)

// Warning represents a non-fatal condition surfaced alongside a successful result.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorBody is the structured error payload inside Envelope when Ok is false.
type ErrorBody struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Retryable bool           `json:"retryable"`
	Details   map[string]any `json:"details,omitempty"`
}

// Envelope is the single top-level JSON object written to stdout when --json is enabled.
type Envelope struct {
	SchemaVersion int        `json:"schemaVersion"`
	Ok            bool       `json:"ok"`
	Data          any        `json:"data,omitempty"`
	Warnings      []Warning  `json:"warnings,omitempty"`
	Error         *ErrorBody `json:"error,omitempty"`
}

// CLIError is a typed error carrying contract code, exit code, retryability, and optional details.
type CLIError struct {
	Code      string
	Message   string
	ExitCode  int
	Retryable bool
	Details   map[string]any
}

func (e *CLIError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewError creates a typed CLIError.
func NewError(code, message string, exitCode int, retryable bool) *CLIError {
	return &CLIError{
		Code:      code,
		Message:   message,
		ExitCode:  exitCode,
		Retryable: retryable,
	}
}

// WithDetails attaches structured details to a CLIError.
func (e *CLIError) WithDetails(details map[string]any) *CLIError {
	e.Details = details
	return e
}

// Redact removes any occurrence of secret tokens from arbitrary text.
func Redact(text string, secrets ...string) string {
	out := text
	for _, s := range secrets {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		out = strings.ReplaceAll(out, s, "[REDACTED]")
	}
	return out
}

// WriteSuccessJSON encodes a single ok=true JSON envelope to w, scrubbing any secrets.
func WriteSuccessJSON(w io.Writer, data any, warnings []Warning, secrets ...string) error {
	env := Envelope{
		SchemaVersion: version.ProtocolVersion,
		Ok:            true,
		Data:          data,
		Warnings:      warnings,
	}
	return writeEnvelope(w, env, secrets...)
}

// WriteErrorJSON encodes a single ok=false JSON envelope to w, scrubbing any secrets.
func WriteErrorJSON(w io.Writer, err *CLIError, secrets ...string) error {
	env := Envelope{
		SchemaVersion: version.ProtocolVersion,
		Ok:            false,
		Error: &ErrorBody{
			Code:      err.Code,
			Message:   Redact(err.Message, secrets...),
			Retryable: err.Retryable,
			Details:   err.Details,
		},
	}
	return writeEnvelope(w, env, secrets...)
}

func writeEnvelope(w io.Writer, env Envelope, secrets ...string) error {
	raw, err := json.Marshal(env)
	if err != nil {
		return err
	}
	scrubbed := Redact(string(raw), secrets...)
	_, err = io.WriteString(w, scrubbed+"\n")
	return err
}

// WriteErrorText writes a concise human-readable error message to w, scrubbing secrets.
func WriteErrorText(w io.Writer, err *CLIError, secrets ...string) {
	msg := Redact(err.Message, secrets...)
	_, _ = fmt.Fprintf(w, "Error [%s]: %s\n", err.Code, msg)
}
