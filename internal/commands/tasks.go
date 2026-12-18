package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

const (
	defaultTaskPollInterval = 2 * time.Second
	minTaskPollInterval     = 100 * time.Millisecond
	maxTaskPollInterval     = 30 * time.Second
	defaultTaskWaitTimeout  = 10 * time.Minute
)

// FileStatus reports the path, disk existence, and size of a primary file or attachment.
type FileStatus struct {
	Path   string `json:"path"`
	Kind   string `json:"kind,omitempty"`
	Exists bool   `json:"exists"`
	Size   int64  `json:"size"`
}

// TaskView is the normalized media task payload returned by `sift-cli tasks --json`.
type TaskView struct {
	TaskID             string       `json:"taskId"`
	Title              string       `json:"title"`
	Platform           string       `json:"platform"`
	Uploader           string       `json:"uploader,omitempty"`
	URL                string       `json:"url"`
	Status             string       `json:"status"`
	StatusText         string       `json:"statusText,omitempty"`
	Stage              string       `json:"stage,omitempty"`
	Progress           float64      `json:"progress"`
	Downloaded         int64        `json:"downloaded"`
	Total              int64        `json:"total"`
	Quality            string       `json:"quality,omitempty"`
	OptionLabel        string       `json:"optionLabel,omitempty"`
	Kind               string       `json:"kind,omitempty"`
	Section            []float64    `json:"section,omitempty"`
	SaveSubs           bool         `json:"saveSubs"`
	File               FileStatus   `json:"file"`
	PackageDir         string       `json:"packageDir,omitempty"`
	Attachments        []FileStatus `json:"attachments"`
	SubtitlesDelivered bool         `json:"subtitlesDelivered"`
	SubtitleStatus     string       `json:"subtitleStatus,omitempty"`
	ClientRequestID    string       `json:"clientRequestId,omitempty"`
	EngineWarnings     []string     `json:"engineWarnings,omitempty"`
	HistoryID          int64        `json:"historyId,omitempty"`
	NeedsLogin         bool         `json:"needsLogin"`
	Error              string       `json:"error,omitempty"`
}

// TaskListData is the structured JSON payload for `sift-cli tasks --json` (without TASK_ID).
type TaskListData struct {
	Count int        `json:"count"`
	Tasks []TaskView `json:"tasks"`
}

func (a *App) runTasks(ctx context.Context, rawArgs []string) int {
	specs := []flagSpec{
		{Name: "wait", TakesVal: false},
		{Name: "poll-interval", TakesVal: true},
		{Name: "wait-timeout", TakesVal: true},
	}
	parsed, perr := parseCommandArgs(rawArgs, specs)
	if perr != nil {
		return a.fail(detectJSONIntent(rawArgs), perr)
	}
	if parsed.Global.Help {
		_, _ = io.WriteString(a.Stdout, tasksUsage)
		return output.ExitOK
	}
	if len(parsed.Positional) > 1 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("tasks accepts at most one TASK_ID argument, got %d", len(parsed.Positional)),
			output.ExitInvalidArgs,
			false,
		))
	}

	var targetID string
	if len(parsed.Positional) == 1 {
		targetID = strings.TrimSpace(parsed.Positional[0])
		if targetID == "" {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				"TASK_ID must not be empty",
				output.ExitInvalidArgs,
				false,
			))
		}
	}

	waitMode := parsed.Bools["wait"]
	pollInterval := defaultTaskPollInterval
	if rawPI, ok := parsed.Values["poll-interval"]; ok {
		d, err := time.ParseDuration(strings.TrimSpace(rawPI))
		if err != nil || d < minTaskPollInterval || d > maxTaskPollInterval {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --poll-interval %q: expected a duration between %s and %s", rawPI, minTaskPollInterval, maxTaskPollInterval),
				output.ExitInvalidArgs,
				false,
			))
		}
		pollInterval = d
	}
	waitTimeout := defaultTaskWaitTimeout
	if rawWT, ok := parsed.Values["wait-timeout"]; ok {
		d, err := time.ParseDuration(strings.TrimSpace(rawWT))
		if err != nil || d <= 0 {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --wait-timeout %q: expected a positive duration such as 60s or 5m", rawWT),
				output.ExitInvalidArgs,
				false,
			))
		}
		waitTimeout = d
	}
	if waitMode && targetID == "" {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"--wait requires a TASK_ID argument: sift-cli tasks --wait [--json] <TASK_ID>",
			output.ExitInvalidArgs,
			false,
		))
	}

	cfg, cerr := a.loadConfig(parsed.Global)
	if cerr != nil {
		return a.fail(parsed.Global.JSON, cerr)
	}
	client := a.newClient(cfg, parsed.Global.Timeout)

	if targetID != "" && waitMode {
		return a.waitForSingleTask(ctx, client, cfg.Token, targetID, pollInterval, waitTimeout, parsed.Global.JSON)
	}

	rawTasks, rerr := client.TaskList(ctx)
	if rerr != nil {
		return a.fail(parsed.Global.JSON, rerr, cfg.Token)
	}

	if targetID != "" {
		for _, t := range rawTasks {
			if matchesTaskID(t, targetID) {
				view, warnings := buildTaskView(t)
				if parsed.Global.JSON {
					_ = output.WriteSuccessJSON(a.Stdout, view, warnings, cfg.Token)
					return output.ExitOK
				}
				printTaskView(a.Stdout, view, warnings)
				return output.ExitOK
			}
		}
		return a.fail(parsed.Global.JSON, output.NewError(
			"TASK_NOT_FOUND",
			fmt.Sprintf("media task %q was not found in the Sift queue", targetID),
			output.ExitSubmissionOrTaskError,
			false,
		).WithDetails(map[string]any{"taskId": targetID}), cfg.Token)
	}

	views := make([]TaskView, 0, len(rawTasks))
	for _, t := range rawTasks {
		v, _ := buildTaskView(t)
		views = append(views, v)
	}
	data := TaskListData{
		Count: len(views),
		Tasks: views,
	}
	if parsed.Global.JSON {
		_ = output.WriteSuccessJSON(a.Stdout, data, nil, cfg.Token)
		return output.ExitOK
	}

	if len(views) == 0 {
		_, _ = io.WriteString(a.Stdout, "No media tasks in queue.\n")
		return output.ExitOK
	}
	for _, v := range views {
		_, _ = fmt.Fprintf(a.Stdout, "%s\t[%s]\t%.0f%%\t%s\n", v.TaskID, v.Status, v.Progress*100, v.Title)
	}
	return output.ExitOK
}

func isTerminalTaskStatus(status string) bool {
	switch status {
	case "done", "exists", "failed", "canceled":
		return true
	default:
		return false
	}
}

func (a *App) waitForSingleTask(
	ctx context.Context,
	client *engine.Client,
	token string,
	targetID string,
	pollInterval time.Duration,
	waitTimeout time.Duration,
	asJSON bool,
) int {
	nowFn := a.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	deadline := nowFn().Add(waitTimeout)

	for {
		rawTasks, rerr := client.TaskList(ctx)
		if rerr != nil {
			return a.fail(asJSON, rerr, token)
		}

		var matched *engine.MediaTask
		for i := range rawTasks {
			if matchesTaskID(rawTasks[i], targetID) {
				matched = &rawTasks[i]
				break
			}
		}
		if matched == nil {
			return a.fail(asJSON, output.NewError(
				"TASK_NOT_FOUND",
				fmt.Sprintf("media task %q was not found in the Sift queue", targetID),
				output.ExitSubmissionOrTaskError,
				false,
			).WithDetails(map[string]any{"taskId": targetID}), token)
		}

		if isTerminalTaskStatus(matched.Status) {
			view, warnings := buildTaskView(*matched)
			if asJSON {
				_ = output.WriteSuccessJSON(a.Stdout, view, warnings, token)
				return output.ExitOK
			}
			printTaskView(a.Stdout, view, warnings)
			return output.ExitOK
		}

		remaining := deadline.Sub(nowFn())
		if remaining <= 0 {
			view, warnings := buildTaskView(*matched)
			warnings = append(warnings, output.Warning{
				Code:    "WAIT_TIMEOUT",
				Message: fmt.Sprintf("task %s is still %s after waiting %s; re-run `sift-cli tasks --wait --json %s` to keep tracking", view.TaskID, view.Status, waitTimeout, view.TaskID),
			})
			if asJSON {
				_ = output.WriteSuccessJSON(a.Stdout, view, warnings, token)
				return output.ExitOK
			}
			printTaskView(a.Stdout, view, warnings)
			return output.ExitOK
		}

		sleepDur := pollInterval
		if remaining < sleepDur {
			sleepDur = remaining
		}
		timer := time.NewTimer(sleepDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return a.fail(asJSON, output.NewError(
				"ENGINE_TIMEOUT",
				fmt.Sprintf("waiting for task %s was canceled or timed out", targetID),
				output.ExitConnectionOrAuth,
				true,
			), token)
		case <-timer.C:
		}
	}
}

func matchesTaskID(t engine.MediaTask, query string) bool {
	q := strings.TrimSpace(query)
	if strings.EqualFold(t.ID, q) {
		return true
	}
	if !strings.HasPrefix(strings.ToLower(q), "vid-") {
		if strings.EqualFold(t.ID, "vid-"+q) {
			return true
		}
	}
	return false
}

func buildTaskView(t engine.MediaTask) (TaskView, []output.Warning) {
	isTerminalSuccess := t.Status == "done" || t.Status == "exists"

	primary := FileStatus{
		Path:   t.Filepath,
		Kind:   t.Kind,
		Exists: false,
		Size:   0,
	}
	if t.Filepath != "" {
		if st, err := os.Stat(t.Filepath); err == nil && !st.IsDir() {
			primary.Size = st.Size()
			// Only claim disk availability if both engine and local filesystem agree (or file is materialized).
			if isTerminalSuccess {
				primary.Exists = t.FileExists
			} else {
				primary.Exists = true
			}
		}
	}

	seen := map[string]bool{}
	if primary.Path != "" {
		seen[filepath.Clean(primary.Path)] = true
	}

	attachments := make([]FileStatus, 0, len(t.Extras)+len(t.OwnedFiles))
	addAttachment := func(rawPath string) {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if seen[clean] {
			return
		}
		seen[clean] = true
		att := FileStatus{
			Path:   p,
			Kind:   classifyAttachmentKind(p),
			Exists: false,
			Size:   0,
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			att.Exists = true
			att.Size = st.Size()
		}
		attachments = append(attachments, att)
	}
	for _, p := range t.Extras {
		addAttachment(p)
	}
	for _, p := range t.OwnedFiles {
		addAttachment(p)
	}

	subsDelivered := false
	for _, att := range attachments {
		if att.Kind == "subtitle" && att.Exists {
			subsDelivered = true
			break
		}
	}

	var warnings []output.Warning
	if isTerminalSuccess {
		if !primary.Exists {
			warnings = append(warnings, output.Warning{
				Code:    "PRIMARY_FILE_MISSING",
				Message: "task status is complete, but the primary output file does not exist on disk",
			})
		}
		if t.SaveSubs && !subsDelivered {
			subMsg := "subtitles were requested, but no subtitle file was delivered; primary video is preserved"
			switch t.SubtitleStatus {
			case "rate_limited":
				subMsg = "subtitle fetch hit platform rate limit (HTTP 429); primary video is preserved"
			case "needs_login":
				subMsg = "subtitles require logging in via Sift desktop Account Center; primary video is preserved"
			case "align_failed":
				subMsg = "clip subtitle timeline alignment failed and unaligned subtitle was discarded; primary video is preserved"
			case "empty_in_clip":
				subMsg = "no subtitle cues overlapped the requested clip window; primary video is preserved"
			}
			warnings = append(warnings, output.Warning{
				Code:    "SUBTITLE_MISSING",
				Message: subMsg,
			})
		}
	}

	view := TaskView{
		TaskID:             t.ID,
		Title:              t.Title,
		Platform:           t.Platform,
		Uploader:           t.Uploader,
		URL:                t.URL,
		Status:             t.Status,
		StatusText:         t.StatusText,
		Stage:              t.Stage,
		Progress:           t.Progress,
		Downloaded:         t.Downloaded,
		Total:              t.Total,
		Quality:            t.Quality,
		OptionLabel:        t.OptionLabel,
		Kind:               t.Kind,
		Section:            t.Section,
		SaveSubs:           t.SaveSubs,
		File:               primary,
		PackageDir:         t.PackageDir,
		Attachments:        attachments,
		SubtitlesDelivered: subsDelivered,
		SubtitleStatus:     t.SubtitleStatus,
		ClientRequestID:    t.ClientRequestID,
		EngineWarnings:     t.Warnings,
		HistoryID:          t.HistoryID,
		NeedsLogin:         t.NeedsLogin,
		Error:              t.Error,
	}
	return view, warnings
}

func classifyAttachmentKind(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".srt", ".vtt", ".ass", ".ssa", ".lrc":
		return "subtitle"
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif":
		return "cover"
	default:
		return "other"
	}
}

func printTaskView(w io.Writer, v TaskView, warnings []output.Warning) {
	_, _ = fmt.Fprintf(w, "Task: %s (%s)\n", v.TaskID, v.Status)
	_, _ = fmt.Fprintf(w, "Title: %s\n", v.Title)
	if v.Quality != "" {
		_, _ = fmt.Fprintf(w, "Quality: %s\n", v.Quality)
	}
	_, _ = fmt.Fprintf(w, "Progress: %.0f%%\n", v.Progress*100)
	if v.File.Path != "" {
		_, _ = fmt.Fprintf(w, "File: %s (exists=%v, size=%d)\n", v.File.Path, v.File.Exists, v.File.Size)
	}
	for _, att := range v.Attachments {
		_, _ = fmt.Fprintf(w, "Attachment [%s]: %s (exists=%v, size=%d)\n", att.Kind, att.Path, att.Exists, att.Size)
	}
	if v.Error != "" {
		_, _ = fmt.Fprintf(w, "Error: %s\n", v.Error)
	}
	for _, warn := range warnings {
		_, _ = fmt.Fprintf(w, "Warning [%s]: %s\n", warn.Code, warn.Message)
	}
}

const tasksUsage = `Usage: sift-cli tasks [flags] [TASK_ID]

Query Sift media download tasks. When TASK_ID is provided, returns that
single task (including file existence and attachments) or exits with
TASK_NOT_FOUND if absent.

Pass --wait with TASK_ID to poll until the task reaches a terminal state
(done, exists, failed, or canceled) or --wait-timeout expires.

Flags:
  --json                  Output a single structured JSON object
  --wait                  Wait until TASK_ID finishes (requires TASK_ID)
  --poll-interval <dur>   Polling interval when --wait is set (default: 2s, 100ms-30s)
  --wait-timeout <dur>    Max duration for --wait before returning live status (default: 10m)
  --port <int>            Override local loopback port (default: 8787)
  --config <path>         Path to config JSON file
  --timeout <dur>         Per-RPC timeout (default: 15s)
  -h, --help              Show this help
`
