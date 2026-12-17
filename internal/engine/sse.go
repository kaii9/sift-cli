package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kaii9/sift-cli/internal/output"
	"github.com/kaii9/sift-cli/internal/version"
)

const (
	DefaultParseTimeout = 90 * time.Second
	sseReadyTimeout     = 5 * time.Second
	maxSSEScannerBytes  = 16 << 20 // 16 MiB to handle thumbData base64 in parseResult
)

// SSEEvent represents a single JSON event frame from GET /api/events.
type SSEEvent struct {
	Channel string          `json:"channel"`
	Event   string          `json:"event"`
	Data    json.RawMessage `json:"data"`
}

// SSESubscription streams server-sent events from the local Sift Engine.
type SSESubscription struct {
	events chan SSEEvent
	cancel context.CancelFunc
	body   io.ReadCloser
	done   chan struct{}

	mu      sync.Mutex
	readErr error
	closed  bool
}

// Events returns the channel of parsed SSE frames.
func (s *SSESubscription) Events() <-chan SSEEvent {
	return s.events
}

// Err returns any read error encountered after Events() closes.
func (s *SSESubscription) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readErr
}

// Close terminates the SSE stream and waits for the reader goroutine to exit.
func (s *SSESubscription) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.cancel()
		if s.body != nil {
			_ = s.body.Close()
		}
	}
	s.mu.Unlock()
	<-s.done
}

// SubscribeSSE opens GET /api/events and waits until the stream is ready (and initial ready frame observed if emitted).
func (c *Client) SubscribeSSE(parentCtx context.Context) (*SSESubscription, *output.CLIError) {
	ctx, cancel := context.WithCancel(parentCtx)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/events", nil)
	if err != nil {
		cancel()
		return nil, output.NewError("INVALID_CONFIG", fmt.Sprintf("failed to build SSE request: %v", err), output.ExitInvalidArgs, false)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("User-Agent", "sift-cli/"+version.ClientVersion)

	resp, err := c.sseHTTPClient.Do(req)
	if err != nil {
		cancel()
		return nil, c.classifyTransportError(err, false)
	}

	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return nil, output.NewError(
				"AUTH_FAILED",
				"local Sift Engine rejected the access token for /api/events (HTTP 401)",
				output.ExitConnectionOrAuth,
				false,
			)
		case http.StatusForbidden:
			return nil, output.NewError(
				"FORBIDDEN",
				"local Sift Engine forbade /api/events access (HTTP 403)",
				output.ExitConnectionOrAuth,
				false,
			)
		default:
			return nil, output.NewError(
				"ENGINE_ERROR",
				fmt.Sprintf("unexpected HTTP %d when subscribing to /api/events", resp.StatusCode),
				output.ExitSubmissionOrTaskError,
				resp.StatusCode >= 500,
			)
		}
	}

	sub := &SSESubscription{
		events: make(chan SSEEvent, 128),
		cancel: cancel,
		body:   resp.Body,
		done:   make(chan struct{}),
	}

	readyCh := make(chan struct{}, 1)

	go func() {
		defer close(sub.done)
		defer close(sub.events)
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64*1024), maxSSEScannerBytes)

		var dataLines []string
		readySignaled := false
		signalReady := func() {
			if !readySignaled {
				readySignaled = true
				select {
				case readyCh <- struct{}{}:
				default:
				}
			}
		}

		flushFrame := func() bool {
			if len(dataLines) == 0 {
				return true
			}
			raw := strings.Join(dataLines, "\n")
			dataLines = dataLines[:0]
			var ev SSEEvent
			if err := json.Unmarshal([]byte(raw), &ev); err != nil {
				return true
			}
			if ev.Event == "ready" {
				signalReady()
			}
			select {
			case sub.events <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}

		for scanner.Scan() {
			line := strings.TrimRight(scanner.Text(), "\r")
			if line == "" {
				if !flushFrame() {
					return
				}
				continue
			}
			if strings.HasPrefix(line, ":") {
				// Keepalive or comment line confirms active stream.
				signalReady()
				continue
			}
			if strings.HasPrefix(line, "data:") {
				payload := strings.TrimPrefix(line, "data:")
				if strings.HasPrefix(payload, " ") {
					payload = payload[1:]
				}
				dataLines = append(dataLines, payload)
			}
		}
		// Flush trailing frame if stream ended without trailing blank line.
		_ = flushFrame()
		signalReady()

		if serr := scanner.Err(); serr != nil {
			sub.mu.Lock()
			sub.readErr = serr
			sub.mu.Unlock()
		}
	}()

	// Wait briefly for the initial SSE ready frame emitted by sift-engine right after hub.subscribe().
	timer := time.NewTimer(sseReadyTimeout)
	defer timer.Stop()
	select {
	case <-readyCh:
	case <-ctx.Done():
		sub.Close()
		return nil, c.classifyTransportError(ctx.Err(), false)
	case <-timer.C:
		// Stream is HTTP 200 even if a mock didn't emit an initial ready event; proceed.
	}

	return sub, nil
}

// DownloadRequest mirrors sift.DownloadRequest sent to the download RPC.
type DownloadRequest struct {
	VideoID         string    `json:"videoId"`
	OptionIndex     int       `json:"optionIndex"`
	OutDir          string    `json:"outDir,omitempty"`
	SaveCover       *bool     `json:"saveCover,omitempty"`
	SaveSubs        *bool     `json:"saveSubs,omitempty"`
	SaveDanmaku     *bool     `json:"saveDanmaku,omitempty"`
	Overwrite       bool      `json:"overwrite,omitempty"`
	Section         []float64 `json:"section,omitempty"`
	Precise         bool      `json:"precise,omitempty"`
	CloudUpload     *bool     `json:"cloudUpload,omitempty"`
	ClientRequestID string    `json:"clientRequestId,omitempty"`
}

// ParseOptions configures SSE parse isolation and read-only preview behavior.
type ParseOptions struct {
	ReadOnly      bool
	IsolateEvents bool
}

// ParseSingleVideo subscribes to SSE first, calls parse with isolated events, and waits strictly for jobId.
func (c *Client) ParseSingleVideo(ctx context.Context, rawURL string) (ParsedVideo, *output.CLIError) {
	return c.ParseSingleVideoWithOptions(ctx, rawURL, ParseOptions{IsolateEvents: true})
}

// ParseSingleVideoWithOptions subscribes to SSE first, invokes parse with ParseOptions, and waits for jobId.
func (c *Client) ParseSingleVideoWithOptions(ctx context.Context, rawURL string, opts ParseOptions) (ParsedVideo, *output.CLIError) {
	sub, serr := c.SubscribeSSE(ctx)
	if serr != nil {
		return ParsedVideo{}, serr
	}
	defer sub.Close()

	params := map[string]any{
		"urls":  []string{rawURL},
		"probe": true,
	}
	if opts.ReadOnly {
		params["readOnly"] = true
	}
	if opts.IsolateEvents || opts.ReadOnly {
		params["isolateEvents"] = true
	}

	var parseResp struct {
		JobID string   `json:"jobId"`
		URLs  []string `json:"urls"`
	}
	if rerr := c.CallRPC(ctx, "parse", params, &parseResp); rerr != nil {
		return ParsedVideo{}, rerr
	}
	jobID := strings.TrimSpace(parseResp.JobID)
	if jobID == "" {
		return ParsedVideo{}, output.NewError("ENGINE_ERROR", "engine parse RPC returned an empty jobId", output.ExitSubmissionOrTaskError, false)
	}

	for {
		select {
		case <-ctx.Done():
			return ParsedVideo{}, output.NewError(
				"PARSE_TIMEOUT",
				fmt.Sprintf("timed out waiting for parse result for job %s", jobID),
				output.ExitUnsupportedOrParse,
				true,
			).WithDetails(map[string]any{"jobId": jobID})

		case ev, ok := <-sub.Events():
			if !ok {
				return ParsedVideo{}, output.NewError(
					"PARSE_TIMEOUT",
					fmt.Sprintf("SSE event stream closed before parse job %s completed", jobID),
					output.ExitUnsupportedOrParse,
					true,
				).WithDetails(map[string]any{"jobId": jobID})
			}

			switch ev.Event {
			case "parseResult":
				var p struct {
					JobID string      `json:"jobId"`
					URL   string      `json:"url"`
					Video ParsedVideo `json:"video"`
				}
				if json.Unmarshal(ev.Data, &p) != nil || p.JobID != jobID {
					continue
				}
				return p.Video, nil

			case "parseCollection":
				var p struct {
					JobID      string `json:"jobId"`
					Collection struct {
						Title   string `json:"title"`
						Kind    string `json:"kind"`
						Summary string `json:"summary"`
						Entries []any  `json:"entries"`
					} `json:"collection"`
				}
				if json.Unmarshal(ev.Data, &p) != nil || p.JobID != jobID {
					continue
				}
				return ParsedVideo{}, output.NewError(
					"UNSUPPORTED_SOURCE",
					"URL resolved to a playlist or collection; sift-cli v1 only downloads single video pages (use Sift desktop app for collections)",
					output.ExitUnsupportedOrParse,
					false,
				).WithDetails(map[string]any{
					"jobId":      jobID,
					"title":      p.Collection.Title,
					"kind":       p.Collection.Kind,
					"summary":    p.Collection.Summary,
					"entryCount": len(p.Collection.Entries),
				})

			case "directFileDetected":
				var p struct {
					JobID    string `json:"jobId"`
					URL      string `json:"url"`
					FileName string `json:"fileName"`
					Size     int64  `json:"size"`
				}
				if json.Unmarshal(ev.Data, &p) != nil || p.JobID != jobID {
					continue
				}
				return ParsedVideo{}, output.NewError(
					"DIRECT_FILE_FALLBACK",
					"URL fell back to a direct downloadable file during parse; check the Sift desktop queue before retrying to avoid duplicate downloads",
					output.ExitUnsupportedOrParse,
					false,
				).WithDetails(map[string]any{
					"jobId":    jobID,
					"fileName": p.FileName,
					"size":     p.Size,
				})

			case "parseError":
				var p struct {
					JobID         string `json:"jobId"`
					URL           string `json:"url"`
					Message       string `json:"message"`
					NeedsLogin    bool   `json:"needsLogin"`
					LooksOutdated bool   `json:"looksOutdated"`
					Sniffable     bool   `json:"sniffable"`
				}
				if json.Unmarshal(ev.Data, &p) != nil || p.JobID != jobID {
					continue
				}
				msg := strings.TrimSpace(p.Message)
				if msg == "" {
					msg = "failed to parse video URL"
				}
				return ParsedVideo{}, output.NewError(
					"PARSE_FAILED",
					output.Redact(msg, c.token),
					output.ExitUnsupportedOrParse,
					!p.NeedsLogin && !p.LooksOutdated,
				).WithDetails(map[string]any{
					"jobId":         jobID,
					"needsLogin":    p.NeedsLogin,
					"looksOutdated": p.LooksOutdated,
					"sniffable":     p.Sniffable,
				})
			}
		}
	}
}

// SubmitDownload submits a single download request to Sift Engine without automatic retries.
func (c *Client) SubmitDownload(ctx context.Context, req DownloadRequest) (MediaTask, *output.CLIError) {
	var task MediaTask
	if err := c.CallSubmitRPC(ctx, "download", req, &task); err != nil {
		return MediaTask{}, err
	}
	if strings.TrimSpace(task.ID) == "" {
		return MediaTask{}, submissionUnknownError("engine returned a task payload without a taskId")
	}
	return task, nil
}
