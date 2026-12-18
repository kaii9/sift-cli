package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

func TestTasksSingleListWarningsFailedAndNotFound(t *testing.T) {
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "Sift Workshop.mp4")
	srtPath := filepath.Join(dir, "Sift Workshop.en.srt")
	missingVideoPath := filepath.Join(dir, "Deleted.mp4")

	if err := os.WriteFile(videoPath, []byte("mp4-bytes-123456"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srtPath, []byte("1\n00:00:00,000 --> 00:00:04,000\nShutter priority\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mockTasks := []engine.MediaTask{
		{
			ID:         "vid-1",
			NumericID:  1,
			Title:      "Sift Workshop",
			Platform:   "网页",
			URL:        "http://127.0.0.1:18080/lesson.html",
			Quality:    "360P [片段 0m06s-0m10s]",
			Kind:       "video",
			Status:     "done",
			StatusText: "已完成",
			Progress:   1.0,
			Filepath:   videoPath,
			PackageDir: dir,
			FileExists: true,
			SaveSubs:   true,
			Section:    []float64{6, 10},
			Extras:     []string{srtPath},
			OwnedFiles: []string{videoPath},
		},
		{
			ID:         "vid-2",
			NumericID:  2,
			Title:      "No Subtitles Video",
			Platform:   "网页",
			URL:        "http://127.0.0.1:18080/nosub.html",
			Kind:       "video",
			Status:     "done",
			Progress:   1.0,
			Filepath:   videoPath,
			FileExists: true,
			SaveSubs:   true,
			Extras:     []string{},
		},
		{
			ID:         "vid-3",
			NumericID:  3,
			Title:      "Failed Task",
			Platform:   "YouTube",
			URL:        "https://youtube.com/watch?v=fail",
			Kind:       "video",
			Status:     "failed",
			StatusText: "失败",
			Error:      "需要登录后访问",
			NeedsLogin: true,
			FileExists: true, // engine default for non-done tasks; CLI must normalize to false
		},
		{
			ID:         "vid-4",
			NumericID:  4,
			Title:      "Deleted File Task",
			Platform:   "网页",
			Kind:       "video",
			Status:     "done",
			Progress:   1.0,
			Filepath:   missingVideoPath,
			FileExists: true, // stale/mock; CLI checks os.Stat too
		},
	}

	rawResult, _ := json.Marshal(map[string]any{"result": mockTasks})
	newApp := func() (*App, *bytes.Buffer, *bytes.Buffer) {
		var out, errBuf bytes.Buffer
		return &App{
			Stdout:    &out,
			Stderr:    &errBuf,
			LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-tasks", "SIFT_PORT": "18787"}),
			Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
				return jsonResp(http.StatusOK, string(rawResult)), nil
			}),
		}, &out, &errBuf
	}

	// 1. Single done task with subtitle delivered
	app, out, _ := newApp()
	if code := app.Run(context.Background(), []string{"tasks", "--json", "vid-1"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out.String())
	}
	var env1 struct {
		Ok       bool             `json:"ok"`
		Data     TaskView         `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	if err := json.Unmarshal(out.Bytes(), &env1); err != nil {
		t.Fatal(err)
	}
	if !env1.Ok || env1.Data.TaskID != "vid-1" || !env1.Data.File.Exists || !env1.Data.SubtitlesDelivered || len(env1.Data.Attachments) != 1 || len(env1.Warnings) != 0 {
		t.Fatalf("unexpected vid-1 result: %+v", env1)
	}

	// 2. Numeric ID lookup ("2" -> "vid-2") with SUBTITLE_MISSING warning
	app, out, _ = newApp()
	if code := app.Run(context.Background(), []string{"tasks", "--json", "2"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d", code)
	}
	var env2 struct {
		Ok       bool             `json:"ok"`
		Data     TaskView         `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out.Bytes(), &env2)
	if !env2.Ok || env2.Data.SubtitlesDelivered || len(env2.Warnings) != 1 || env2.Warnings[0].Code != "SUBTITLE_MISSING" {
		t.Fatalf("expected SUBTITLE_MISSING warning, got %+v", env2)
	}

	// 3. Failed task: query itself succeeds (exit 0, ok=true), data.status == "failed", file.exists == false
	app, out, _ = newApp()
	if code := app.Run(context.Background(), []string{"tasks", "--json", "vid-3"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 when querying failed task, got %d", code)
	}
	var env3 struct {
		Ok   bool     `json:"ok"`
		Data TaskView `json:"data"`
	}
	_ = json.Unmarshal(out.Bytes(), &env3)
	if !env3.Ok || env3.Data.Status != "failed" || !env3.Data.NeedsLogin || env3.Data.File.Exists || env3.Data.Error == "" {
		t.Fatalf("unexpected failed task view: %+v", env3)
	}

	// 4. Missing primary file on done task -> file.exists=false + PRIMARY_FILE_MISSING warning
	app, out, _ = newApp()
	if code := app.Run(context.Background(), []string{"tasks", "--json", "vid-4"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d", code)
	}
	var env4 struct {
		Ok       bool             `json:"ok"`
		Data     TaskView         `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out.Bytes(), &env4)
	if env4.Data.File.Exists || len(env4.Warnings) != 1 || env4.Warnings[0].Code != "PRIMARY_FILE_MISSING" {
		t.Fatalf("expected PRIMARY_FILE_MISSING warning and file.exists=false, got %+v", env4)
	}

	// 5. Missing task ID -> TASK_NOT_FOUND (exit 5)
	app, out, _ = newApp()
	if code := app.Run(context.Background(), []string{"tasks", "--json", "vid-999"}); code != output.ExitSubmissionOrTaskError {
		t.Fatalf("expected exit 5 for missing task, got %d (%s)", code, out.String())
	}
	var env5 output.Envelope
	_ = json.Unmarshal(out.Bytes(), &env5)
	if env5.Ok || env5.Error == nil || env5.Error.Code != "TASK_NOT_FOUND" {
		t.Fatalf("expected TASK_NOT_FOUND, got %+v", env5)
	}

	// 6. Full task list
	app, out, _ = newApp()
	if code := app.Run(context.Background(), []string{"tasks", "--json"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d", code)
	}
	var env6 struct {
		Ok   bool         `json:"ok"`
		Data TaskListData `json:"data"`
	}
	_ = json.Unmarshal(out.Bytes(), &env6)
	if !env6.Ok || env6.Data.Count != 4 || len(env6.Data.Tasks) != 4 {
		t.Fatalf("unexpected task list: %+v", env6)
	}

	// 7. Tailored subtitleStatus warning (rate_limited) + clientRequestId surfaced
	rateTask := engine.MediaTask{
		ID:              "vid-77",
		NumericID:       77,
		Title:           "Rate Limited Subtitles",
		Kind:            "video",
		Status:          "done",
		Progress:        1.0,
		Filepath:        videoPath,
		FileExists:      true,
		SaveSubs:        true,
		SubtitleStatus:  "rate_limited",
		ClientRequestID: "req-rl-1",
		Warnings:        []string{"字幕抓取触发平台限流 (429)"},
	}
	view7, warns7 := buildTaskView(rateTask)
	if view7.SubtitleStatus != "rate_limited" || view7.ClientRequestID != "req-rl-1" || len(view7.EngineWarnings) != 1 {
		t.Fatalf("unexpected rate-limited view: %+v", view7)
	}
	if len(warns7) != 1 || warns7[0].Code != "SUBTITLE_MISSING" || warns7[0].Message == "" {
		t.Fatalf("expected tailored SUBTITLE_MISSING warning, got %+v", warns7)
	}
}

func TestTasksWaitCompletionTimeoutAndValidation(t *testing.T) {
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(videoPath, []byte("done-mp4"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. --wait polls until terminal done state and verifies file on disk
	var calls atomic.Int32
	var out bytes.Buffer
	app := &App{
		Stdout:    &out,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-wait", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			n := calls.Add(1)
			status := "running"
			progress := 0.5
			exists := false
			if n >= 3 {
				status = "done"
				progress = 1.0
				exists = true
			}
			tasks := []engine.MediaTask{{
				ID:         "vid-55",
				Title:      "Wait Demo",
				Status:     status,
				Progress:   progress,
				Filepath:   videoPath,
				FileExists: exists,
			}}
			raw, _ := json.Marshal(map[string]any{"result": tasks})
			return jsonResp(http.StatusOK, string(raw)), nil
		}),
	}
	code := app.Run(context.Background(), []string{
		"tasks", "--wait", "--poll-interval", "100ms", "--wait-timeout", "5s", "--json", "vid-55",
	})
	if code != output.ExitOK {
		t.Fatalf("tasks --wait expected exit 0, got %d (%s)", code, out.String())
	}
	if calls.Load() < 3 {
		t.Fatalf("expected at least 3 polls before done, got %d", calls.Load())
	}
	var env struct {
		Ok       bool             `json:"ok"`
		Data     TaskView         `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out.Bytes(), &env)
	if !env.Ok || env.Data.Status != "done" || !env.Data.File.Exists || len(env.Warnings) != 0 {
		t.Fatalf("unexpected completed wait response: %+v", env)
	}

	// 2. --wait-timeout returns ok=true with live status + WAIT_TIMEOUT warning
	out.Reset()
	stuckApp := &App{
		Stdout:    &out,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-wait", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			tasks := []engine.MediaTask{{
				ID:       "vid-56",
				Title:    "Long Running",
				Status:   "running",
				Stage:    "下载中",
				Progress: 0.42,
			}}
			raw, _ := json.Marshal(map[string]any{"result": tasks})
			return jsonResp(http.StatusOK, string(raw)), nil
		}),
	}
	code = stuckApp.Run(context.Background(), []string{
		"tasks", "--wait", "--poll-interval", "100ms", "--wait-timeout", "150ms", "--json", "vid-56",
	})
	if code != output.ExitOK {
		t.Fatalf("tasks --wait timeout expected exit 0, got %d (%s)", code, out.String())
	}
	var timeoutEnv struct {
		Ok       bool             `json:"ok"`
		Data     TaskView         `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out.Bytes(), &timeoutEnv)
	if !timeoutEnv.Ok || timeoutEnv.Data.Status != "running" || len(timeoutEnv.Warnings) != 1 || timeoutEnv.Warnings[0].Code != "WAIT_TIMEOUT" {
		t.Fatalf("expected WAIT_TIMEOUT warning with live task view, got %+v", timeoutEnv)
	}

	// 3. --wait without TASK_ID fails with exit 2
	out.Reset()
	if code := stuckApp.Run(context.Background(), []string{"tasks", "--wait", "--json"}); code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for --wait without TASK_ID, got %d (%s)", code, out.String())
	}

	// 4. Invalid --poll-interval fails with exit 2
	out.Reset()
	if code := stuckApp.Run(context.Background(), []string{"tasks", "--wait", "--poll-interval", "10ms", "--json", "vid-56"}); code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for too-small --poll-interval, got %d (%s)", code, out.String())
	}
	_ = time.Second
}
