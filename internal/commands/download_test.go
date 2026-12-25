package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

type sseMockBroker struct {
	mu              sync.Mutex
	sseConnected    bool
	pipeW           *io.PipeWriter
	parseCalled     bool
	dlCalls         int
	lastDLReq       engine.DownloadRequest
	videoToEmit     engine.ParsedVideo
	emitOverride    func(w *io.PipeWriter, jobID string)
	dlFailErr       error
	cloudStatusJSON string
}

func (b *sseMockBroker) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet && r.URL.Path == "/api/events" {
		pr, pw := io.Pipe()
		b.mu.Lock()
		b.sseConnected = true
		b.pipeW = pw
		b.mu.Unlock()
		go func() {
			_, _ = io.WriteString(pw, "data: {\"channel\":\"both\",\"event\":\"ready\",\"data\":{\"version\":\"2.7.0\"}}\n\n")
		}()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       pr,
		}, nil
	}

	if r.Method == http.MethodPost && r.URL.Path == "/api/rpc" {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(body, &req)
		switch req.Method {
		case "capabilities":
			return jsonResp(http.StatusOK, `{"result":{"engineVersion":"2.7.0","httpRpc":true,"sse":true,"subtitleSearch":true,"clientRequestId":true,"readOnlyParse":true,"isolateParseEvents":true,"subtitleStatus":true}}`), nil

		case "cloudStatus":
			if b.cloudStatusJSON != "" {
				return jsonResp(http.StatusOK, b.cloudStatusJSON), nil
			}
			return jsonResp(http.StatusOK, `{"error":"未知的方法：cloudStatus"}`), nil

		case "detectLinks":
			var p struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if strings.HasSuffix(p.Text, ".mp4") {
				return jsonResp(http.StatusOK, fmt.Sprintf(`{"result":{"videoUrls":[],"directUrls":[%q],"panUrls":[],"tgUrls":[],"magnets":[],"hasDirect":true,"totalCount":1}}`, p.Text)), nil
			}
			return jsonResp(http.StatusOK, fmt.Sprintf(`{"result":{"videoUrls":[%q],"directUrls":[],"panUrls":[],"tgUrls":[],"magnets":[],"totalCount":1}}`, p.Text)), nil

		case "parse":
			b.mu.Lock()
			if !b.sseConnected {
				b.mu.Unlock()
				return nil, errors.New("SSE must be connected BEFORE parse RPC is called")
			}
			b.parseCalled = true
			pw := b.pipeW
			override := b.emitOverride
			vid := b.videoToEmit
			b.mu.Unlock()

			jobID := "job-77"
			go func() {
				if override != nil {
					override(pw, jobID)
					return
				}
				// Emit concurrent noise from another job first; CLI must ignore it.
				_, _ = io.WriteString(pw, "data: {\"channel\":\"media\",\"event\":\"parseResult\",\"data\":{\"jobId\":\"job-other\",\"video\":{\"videoId\":\"vid-wrong\",\"title\":\"Wrong\"}}}\n\n")
				_, _ = io.WriteString(pw, "data: {\"channel\":\"media\",\"event\":\"taskUpdate\",\"data\":{\"task\":{\"id\":\"vid-bg\"}}}\n\n")
				frame, _ := json.Marshal(map[string]any{
					"channel": "media",
					"event":   "parseResult",
					"data": map[string]any{
						"jobId": jobID,
						"url":   vid.URL,
						"video": vid,
					},
				})
				_, _ = fmt.Fprintf(pw, "data: %s\n\n", frame)
			}()
			return jsonResp(http.StatusOK, fmt.Sprintf(`{"result":{"jobId":%q,"urls":[%q]}}`, jobID, vid.URL)), nil

		case "download":
			var dlReq engine.DownloadRequest
			_ = json.Unmarshal(req.Params, &dlReq)
			b.mu.Lock()
			b.dlCalls++
			b.lastDLReq = dlReq
			failErr := b.dlFailErr
			b.mu.Unlock()
			if failErr != nil {
				return nil, failErr
			}
			task := engine.MediaTask{
				ID:              "vid-42",
				NumericID:       42,
				Title:           b.videoToEmit.Title,
				Platform:        b.videoToEmit.Platform,
				URL:             b.videoToEmit.URL,
				Status:          "queued",
				PackageDir:      filepath.Join(dlReq.OutDir, "[网页-视频] "+b.videoToEmit.Title),
				Section:         dlReq.Section,
				SaveSubs:        dlReq.SaveSubs != nil && *dlReq.SaveSubs,
				ClientRequestID: dlReq.ClientRequestID,
			}
			raw, _ := json.Marshal(map[string]any{"result": task})
			return jsonResp(http.StatusOK, string(raw)), nil
		}
	}
	return jsonResp(http.StatusNotFound, `{"error":"not found"}`), nil
}

func sampleParsedVideo() engine.ParsedVideo {
	return engine.ParsedVideo{
		VideoID:  "vid-parse-1",
		URL:      "http://127.0.0.1:18080/lesson.html",
		Title:    "Sift Workshop",
		Platform: "网页",
		Duration: 12.0,
		HasSubs:  true,
		SubCount: 1,
		Options: []engine.QualityOption{
			{Index: 0, Label: "4K · H.264", Tag: "4K", Format: "f-2160", Kind: "video", Res: 2160},
			{Index: 1, Label: "1080P · H.264", Tag: "1080P", Format: "f-1080", Kind: "video", Res: 1080},
			{Index: 2, Label: "720P · H.264", Tag: "720P", Format: "f-720", Kind: "video", Res: 720},
			{Index: 3, Label: "仅音频 · AAC", Tag: "仅音频", Format: "f-audio", Kind: "audio", Res: 0},
		},
	}
}

func TestDownloadSSEFirstQualityCapSectionAndSafeDefaults(t *testing.T) {
	outDir := t.TempDir()
	broker := &sseMockBroker{videoToEmit: sampleParsedVideo()}
	var stdout, stderr bytes.Buffer
	app := &App{
		Stdout:    &stdout,
		Stderr:    &stderr,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker,
	}

	code := app.Run(context.Background(), []string{
		"download", "--json",
		"--quality", "1080p",
		"--subtitle",
		"--start", "6",
		"--end", "10",
		"--output", outDir,
		"http://127.0.0.1:18080/lesson.html",
	})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}

	var env struct {
		SchemaVersion int          `json:"schemaVersion"`
		Ok            bool         `json:"ok"`
		Data          DownloadData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, stdout.String())
	}
	if !env.Ok || env.Data.TaskID != "vid-42" || env.Data.Status != "queued" {
		t.Fatalf("unexpected download envelope: %+v", env)
	}
	if env.Data.SelectedOption.Index != 1 || env.Data.SelectedOption.Resolution != 1080 {
		t.Fatalf("expected 1080p option index 1, got %+v", env.Data.SelectedOption)
	}

	broker.mu.Lock()
	dlReq := broker.lastDLReq
	dlCalls := broker.dlCalls
	broker.mu.Unlock()

	if dlCalls != 1 {
		t.Fatalf("expected exactly 1 download RPC call, got %d", dlCalls)
	}
	if dlReq.VideoID != "vid-parse-1" || dlReq.OptionIndex != 1 {
		t.Fatalf("unexpected download req target: %+v", dlReq)
	}
	if dlReq.SaveDanmaku == nil || *dlReq.SaveDanmaku {
		t.Fatalf("saveDanmaku must be explicitly false, got %v", dlReq.SaveDanmaku)
	}
	if dlReq.CloudUpload == nil || *dlReq.CloudUpload {
		t.Fatalf("cloudUpload must be explicitly false, got %v", dlReq.CloudUpload)
	}
	if dlReq.SaveSubs == nil || !*dlReq.SaveSubs {
		t.Fatalf("saveSubs must be true, got %v", dlReq.SaveSubs)
	}
	if len(dlReq.Section) != 2 || dlReq.Section[0] != 6 || dlReq.Section[1] != 10 || !dlReq.Precise {
		t.Fatalf("expected precise section [6,10], got section=%v precise=%v", dlReq.Section, dlReq.Precise)
	}
}

func TestDownloadQualityUnavailableAndUnknownFallbackRejected(t *testing.T) {
	// 1. Quality cap 480p when only 2160/1080/720 exist -> QUALITY_UNAVAILABLE (exit 4)
	broker1 := &sseMockBroker{videoToEmit: sampleParsedVideo()}
	var out1, err1 bytes.Buffer
	app1 := &App{
		Stdout:    &out1,
		Stderr:    &err1,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker1,
	}
	code := app1.Run(context.Background(), []string{"download", "--json", "--quality", "480p", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitUnsupportedOrParse {
		t.Fatalf("expected exit 4, got %d (%s)", code, out1.String())
	}
	if broker1.dlCalls != 0 {
		t.Fatalf("download must NOT be called when quality cap cannot be satisfied")
	}
	var env1 output.Envelope
	_ = json.Unmarshal(out1.Bytes(), &env1)
	if env1.Error == nil || env1.Error.Code != "QUALITY_UNAVAILABLE" {
		t.Fatalf("expected QUALITY_UNAVAILABLE, got %+v", env1)
	}

	// 2. Unprobed generic fallback `bestvideo+bestaudio/best` with --quality 1080p -> QUALITY_UNAVAILABLE
	genericVid := sampleParsedVideo()
	genericVid.Options = []engine.QualityOption{
		{Index: 0, Label: "最佳画质（自动合并）", Tag: "最佳画质", Format: "bestvideo+bestaudio/best", Kind: "video", Res: 1080},
	}
	broker2 := &sseMockBroker{videoToEmit: genericVid}
	var out2, err2 bytes.Buffer
	app2 := &App{
		Stdout:    &out2,
		Stderr:    &err2,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker2,
	}
	code = app2.Run(context.Background(), []string{"download", "--json", "--quality", "1080p", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitUnsupportedOrParse || broker2.dlCalls != 0 {
		t.Fatalf("expected unknown-res fallback rejected under --quality cap, got code=%d dlCalls=%d (%s)", code, broker2.dlCalls, out2.String())
	}

	// 3. Same generic fallback WITHOUT --quality -> succeeds using engine preferred option 0!
	broker3 := &sseMockBroker{videoToEmit: genericVid}
	var out3, err3 bytes.Buffer
	app3 := &App{
		Stdout:    &out3,
		Stderr:    &err3,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker3,
	}
	code = app3.Run(context.Background(), []string{"download", "--json", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitOK || broker3.dlCalls != 1 {
		t.Fatalf("expected engine default without --quality to succeed, got code=%d dlCalls=%d (%s)", code, broker3.dlCalls, out3.String())
	}
}

func TestDownloadRangeValidationAndBounds(t *testing.T) {
	badArgCases := [][]string{
		{"download", "--json", "--start", "6", "http://127.0.0.1:18080/lesson.html"},
		{"download", "--json", "--end", "10", "http://127.0.0.1:18080/lesson.html"},
		{"download", "--json", "--start", "10", "--end", "6", "http://127.0.0.1:18080/lesson.html"},
		{"download", "--json", "--start", "6", "--end", "6", "http://127.0.0.1:18080/lesson.html"},
		{"download", "--json", "--start", "-1", "--end", "5", "http://127.0.0.1:18080/lesson.html"},
		{"download", "--json", "--start", "NaN", "--end", "5", "http://127.0.0.1:18080/lesson.html"},
		{"download", "--json", "--start", "0", "--end", "Inf", "http://127.0.0.1:18080/lesson.html"},
	}
	for _, args := range badArgCases {
		var out, errBuf bytes.Buffer
		app := &App{Stdout: &out, Stderr: &errBuf, LookupEnv: envLookup(nil)}
		code := app.Run(context.Background(), args)
		if code != output.ExitInvalidArgs {
			t.Fatalf("args %v expected exit 2, got %d (%s)", args, code, out.String())
		}
		var env output.Envelope
		_ = json.Unmarshal(out.Bytes(), &env)
		if env.Error == nil || env.Error.Code != "INVALID_RANGE" {
			t.Fatalf("args %v expected INVALID_RANGE, got %+v", args, env)
		}
	}

	// Out-of-bounds against known video duration (12s) -> RANGE_OUT_OF_BOUNDS (exit 4)
	broker := &sseMockBroker{videoToEmit: sampleParsedVideo()}
	var out, errBuf bytes.Buffer
	app := &App{
		Stdout:    &out,
		Stderr:    &errBuf,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker,
	}
	code := app.Run(context.Background(), []string{"download", "--json", "--start", "6", "--end", "15", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitUnsupportedOrParse || broker.dlCalls != 0 {
		t.Fatalf("expected RANGE_OUT_OF_BOUNDS (exit 4) with 0 download calls, got code=%d calls=%d (%s)", code, broker.dlCalls, out.String())
	}
	var env output.Envelope
	_ = json.Unmarshal(out.Bytes(), &env)
	if env.Error == nil || env.Error.Code != "RANGE_OUT_OF_BOUNDS" {
		t.Fatalf("expected RANGE_OUT_OF_BOUNDS, got %+v", env)
	}
}

func TestDownloadDirectFileFallbackCollectionAndSubmissionUnknown(t *testing.T) {
	// 1. Pre-classified direct MP4 -> UNSUPPORTED_SOURCE before parse
	broker1 := &sseMockBroker{videoToEmit: sampleParsedVideo()}
	var out1, err1 bytes.Buffer
	app1 := &App{
		Stdout:    &out1,
		Stderr:    &err1,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker1,
	}
	code := app1.Run(context.Background(), []string{"download", "--json", "http://127.0.0.1:18080/Workshop.mp4"})
	if code != output.ExitUnsupportedOrParse || broker1.parseCalled || broker1.dlCalls != 0 {
		t.Fatalf("direct file should fail before parse; code=%d parse=%v dl=%d", code, broker1.parseCalled, broker1.dlCalls)
	}

	// 2. directFileDetected SSE fallback -> DIRECT_FILE_FALLBACK (exit 4)
	broker2 := &sseMockBroker{
		videoToEmit: sampleParsedVideo(),
		emitOverride: func(w *io.PipeWriter, jobID string) {
			_, _ = fmt.Fprintf(w, "data: {\"channel\":\"media\",\"event\":\"directFileDetected\",\"data\":{\"jobId\":%q,\"fileName\":\"raw.bin\",\"size\":1024}}\n\n", jobID)
		},
	}
	var out2, err2 bytes.Buffer
	app2 := &App{
		Stdout:    &out2,
		Stderr:    &err2,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker2,
	}
	code = app2.Run(context.Background(), []string{"download", "--json", "http://127.0.0.1:18080/extensionless"})
	if code != output.ExitUnsupportedOrParse || broker2.dlCalls != 0 {
		t.Fatalf("expected exit 4 on directFileDetected, got code=%d dl=%d (%s)", code, broker2.dlCalls, out2.String())
	}
	var env2 output.Envelope
	_ = json.Unmarshal(out2.Bytes(), &env2)
	if env2.Error == nil || env2.Error.Code != "DIRECT_FILE_FALLBACK" {
		t.Fatalf("expected DIRECT_FILE_FALLBACK, got %+v", env2)
	}

	// 3. Disconnect after sending download RPC -> SUBMISSION_UNKNOWN (exit 5, retryable=false, 1 call only!)
	broker3 := &sseMockBroker{
		videoToEmit: sampleParsedVideo(),
		dlFailErr:   errors.New("read tcp 127.0.0.1: connection reset by peer"),
	}
	var out3, err3 bytes.Buffer
	app3 := &App{
		Stdout:    &out3,
		Stderr:    &err3,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker3,
	}
	code = app3.Run(context.Background(), []string{"download", "--json", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitSubmissionOrTaskError || broker3.dlCalls != 1 {
		t.Fatalf("expected exit 5 and exactly 1 submit attempt, got code=%d calls=%d (%s)", code, broker3.dlCalls, out3.String())
	}
	var env3 output.Envelope
	_ = json.Unmarshal(out3.Bytes(), &env3)
	if env3.Error == nil || env3.Error.Code != "SUBMISSION_UNKNOWN" || env3.Error.Retryable {
		t.Fatalf("expected non-retryable SUBMISSION_UNKNOWN, got %+v", env3)
	}
}

func TestDownloadNoSubtitleWarningPreservesVideo(t *testing.T) {
	vid := sampleParsedVideo()
	vid.HasSubs = false
	vid.SubCount = 0
	broker := &sseMockBroker{videoToEmit: vid}
	var out, errBuf bytes.Buffer
	app := &App{
		Stdout:    &out,
		Stderr:    &errBuf,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker,
	}
	code := app.Run(context.Background(), []string{"download", "--json", "--subtitle", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0 with warning, got %d (%s)", code, out.String())
	}
	var env struct {
		Ok       bool             `json:"ok"`
		Data     DownloadData     `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out.Bytes(), &env)
	if !env.Ok || len(env.Warnings) != 1 || env.Warnings[0].Code != "NO_SUBTITLES_DETECTED" {
		t.Fatalf("expected NO_SUBTITLES_DETECTED warning, got %+v", env)
	}
}

func TestDownloadRequestIDForwardingAndValidation(t *testing.T) {
	broker := &sseMockBroker{videoToEmit: sampleParsedVideo()}
	var out, errBuf bytes.Buffer
	app := &App{
		Stdout:    &out,
		Stderr:    &errBuf,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: broker,
	}

	code := app.Run(context.Background(), []string{
		"download", "--json", "--request-id", "job-idem-007", "http://127.0.0.1:18080/lesson.html",
	})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out.String())
	}
	if broker.lastDLReq.ClientRequestID != "job-idem-007" {
		t.Fatalf("expected clientRequestId forwarded, got %q", broker.lastDLReq.ClientRequestID)
	}
	var env struct {
		Ok   bool         `json:"ok"`
		Data DownloadData `json:"data"`
	}
	_ = json.Unmarshal(out.Bytes(), &env)
	if env.Data.ClientRequestID != "job-idem-007" {
		t.Fatalf("expected clientRequestId in DownloadData, got %+v", env.Data)
	}

	// Reject >128 char request-id with exit 2
	out.Reset()
	code = app.Run(context.Background(), []string{
		"download", "--json", "--request-id", strings.Repeat("a", 129), "http://127.0.0.1:18080/lesson.html",
	})
	if code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for oversized --request-id, got %d (%s)", code, out.String())
	}
}

func TestDownloadAudioOnlySelectionAndValidation(t *testing.T) {
	vid := sampleParsedVideo()
	vid.Options = []engine.QualityOption{
		{Index: 0, Label: "1080P · H.264", Tag: "1080P", Format: "f-1080", Kind: "video", Res: 1080},
		{Index: 1, Label: "仅音频 · AAC · 128 kbps", Tag: "仅音频", Kind: "audio", Format: "140", AudioCodec: "AAC"},
		{Index: 2, Label: "仅音频 · MP3", Tag: "MP3", Kind: "audio", Format: "140", Convert: "mp3"},
		{Index: 3, Label: "仅音频 · Opus · 160 kbps", Tag: "音频 Opus 2", Kind: "audio", Format: "251", AudioCodec: "Opus"},
	}

	newApp := func() (*App, *sseMockBroker, *bytes.Buffer) {
		broker := &sseMockBroker{videoToEmit: vid}
		var out, errBuf bytes.Buffer
		return &App{
			Stdout:    &out,
			Stderr:    &errBuf,
			LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
			Transport: broker,
		}, broker, &out
	}

	// 1. Bare --audio selects best source audio (index 1, non-convert)
	app, broker, out := newApp()
	if code := app.Run(context.Background(), []string{"download", "--json", "--audio", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 for --audio, got %d (%s)", code, out.String())
	}
	if broker.lastDLReq.OptionIndex != 1 {
		t.Fatalf("expected source audio optionIndex 1, got %d", broker.lastDLReq.OptionIndex)
	}
	var env1 struct {
		Ok   bool         `json:"ok"`
		Data DownloadData `json:"data"`
	}
	_ = json.Unmarshal(out.Bytes(), &env1)
	if !env1.Ok || env1.Data.SelectedOption.Kind != "audio" || env1.Data.SelectedOption.AudioCodec != "AAC" {
		t.Fatalf("unexpected audio SelectedOption: %+v", env1.Data.SelectedOption)
	}

	// 2. --audio-format mp3 implies --audio and selects MP3 convert option (index 2)
	app, broker, out = newApp()
	if code := app.Run(context.Background(), []string{"download", "--json", "--audio-format", "mp3", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 for --audio-format mp3, got %d (%s)", code, out.String())
	}
	if broker.lastDLReq.OptionIndex != 2 {
		t.Fatalf("expected mp3 optionIndex 2, got %d", broker.lastDLReq.OptionIndex)
	}

	// 3. --audio-format opus selects Opus source option (index 3)
	app, broker, out = newApp()
	if code := app.Run(context.Background(), []string{"download", "--json", "--audio-format", "opus", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 for --audio-format opus, got %d (%s)", code, out.String())
	}
	if broker.lastDLReq.OptionIndex != 3 {
		t.Fatalf("expected opus optionIndex 3, got %d", broker.lastDLReq.OptionIndex)
	}

	// 4. Reject combining --audio with --quality (exit 2)
	app, _, out = newApp()
	if code := app.Run(context.Background(), []string{"download", "--json", "--audio", "--quality", "1080p", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for --audio + --quality, got %d (%s)", code, out.String())
	}

	// 5. Reject invalid --audio-format (exit 2)
	app, _, out = newApp()
	if code := app.Run(context.Background(), []string{"download", "--json", "--audio-format", "wav", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for invalid --audio-format, got %d (%s)", code, out.String())
	}

	// 6. Missing audio options returns QUALITY_UNAVAILABLE (exit 4)
	videoOnly := sampleParsedVideo()
	videoOnly.Options = videoOnly.Options[:3]
	noAudioBroker := &sseMockBroker{videoToEmit: videoOnly}
	var noAudioOut bytes.Buffer
	noAudioApp := &App{
		Stdout:    &noAudioOut,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: noAudioBroker,
	}
	if code := noAudioApp.Run(context.Background(), []string{"download", "--json", "--audio", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitUnsupportedOrParse {
		t.Fatalf("expected exit 4 when source has no audio options, got %d (%s)", code, noAudioOut.String())
	}
	var errEnv output.Envelope
	_ = json.Unmarshal(noAudioOut.Bytes(), &errEnv)
	if errEnv.Ok || errEnv.Error == nil || errEnv.Error.Code != "QUALITY_UNAVAILABLE" {
		t.Fatalf("expected QUALITY_UNAVAILABLE, got %+v", errEnv)
	}
}

func TestDownloadCoverAndCloudUploadOptIn(t *testing.T) {
	// 1. --cover + --cloud-upload when cloud is NOT ready -> fail fast CLOUD_NOT_READY (exit 4, 0 parse/download)
	brokerNotReady := &sseMockBroker{
		videoToEmit:     sampleParsedVideo(),
		cloudStatusJSON: `{"result":{"enabled":false,"keepLocal":true,"activeProvider":"gdrive","selectedProviders":["gdrive"],"readyProviders":[],"ready":false,"supportsDir":false,"gdrive":{"available":false,"connected":false},"jobs":[]}}`,
	}
	var out1 bytes.Buffer
	app1 := &App{
		Stdout:    &out1,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: brokerNotReady,
	}
	if code := app1.Run(context.Background(), []string{"download", "--json", "--cover", "--cloud-upload", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitUnsupportedOrParse {
		t.Fatalf("expected exit 4 for CLOUD_NOT_READY, got %d (%s)", code, out1.String())
	}
	if brokerNotReady.parseCalled || brokerNotReady.dlCalls != 0 {
		t.Fatalf("must fail before parse/download when cloud target not ready")
	}
	var errEnv output.Envelope
	_ = json.Unmarshal(out1.Bytes(), &errEnv)
	if errEnv.Error == nil || errEnv.Error.Code != "CLOUD_NOT_READY" {
		t.Fatalf("expected CLOUD_NOT_READY, got %+v", errEnv)
	}

	// 2. --cover + --cloud-upload when cloud is ready with keepLocal=false -> succeeds with warning & targets
	brokerReady := &sseMockBroker{
		videoToEmit:     sampleParsedVideo(),
		cloudStatusJSON: `{"result":{"enabled":true,"keepLocal":false,"activeProvider":"rclone","selectedProviders":["rclone","quark"],"readyProviders":["rclone","quark"],"ready":true,"supportsDir":true,"rclone":{"available":true,"ready":true},"quark":{"available":true,"connected":true},"jobs":[]}}`,
	}
	var out2 bytes.Buffer
	app2 := &App{
		Stdout:    &out2,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: brokerReady,
	}
	if code := app2.Run(context.Background(), []string{"download", "--json", "--cover", "--cloud-upload", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out2.String())
	}
	if brokerReady.lastDLReq.SaveCover == nil || !*brokerReady.lastDLReq.SaveCover {
		t.Fatalf("expected saveCover=true, got %v", brokerReady.lastDLReq.SaveCover)
	}
	if brokerReady.lastDLReq.CloudUpload == nil || !*brokerReady.lastDLReq.CloudUpload {
		t.Fatalf("expected cloudUpload=true, got %v", brokerReady.lastDLReq.CloudUpload)
	}
	var env2 struct {
		Ok       bool             `json:"ok"`
		Data     DownloadData     `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out2.Bytes(), &env2)
	if !env2.Ok || !env2.Data.CoverRequested || !env2.Data.CloudUploadRequested || len(env2.Data.CloudTargets) != 2 {
		t.Fatalf("unexpected download cloud data: %+v", env2.Data)
	}
	if len(env2.Warnings) != 1 || env2.Warnings[0].Code != "CLOUD_DELETE_LOCAL_ENABLED" {
		t.Fatalf("expected CLOUD_DELETE_LOCAL_ENABLED warning, got %+v", env2.Warnings)
	}

	// 3. --cloud-upload on older engine without cloudStatus -> succeeds with CLOUD_STATUS_UNVERIFIED warning
	brokerLegacy := &sseMockBroker{videoToEmit: sampleParsedVideo()}
	var out3 bytes.Buffer
	app3 := &App{
		Stdout:    &out3,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-dl", "SIFT_PORT": "18787"}),
		Transport: brokerLegacy,
	}
	if code := app3.Run(context.Background(), []string{"download", "--json", "--cloud-upload", "http://127.0.0.1:18080/lesson.html"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 on legacy engine fallback, got %d (%s)", code, out3.String())
	}
	var env3 struct {
		Ok       bool             `json:"ok"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out3.Bytes(), &env3)
	if !env3.Ok || len(env3.Warnings) != 1 || env3.Warnings[0].Code != "CLOUD_STATUS_UNVERIFIED" {
		t.Fatalf("expected CLOUD_STATUS_UNVERIFIED warning, got %+v", env3)
	}
}
