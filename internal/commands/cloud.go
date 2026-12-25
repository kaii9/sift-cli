package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

// CloudUploadData is the structured JSON payload returned by `sift-cli cloud upload --json`.
type CloudUploadData struct {
	JobID      int64             `json:"jobId"`
	JobIDs     []int64           `json:"jobIds"`
	Count      int               `json:"count"`
	KeepLocal  bool              `json:"keepLocal"`
	Providers  []string          `json:"providers"`
	TaskID     string            `json:"taskId,omitempty"`
	Path       string            `json:"path,omitempty"`
	PackageDir string            `json:"packageDir,omitempty"`
	Jobs       []engine.CloudJob `json:"jobs"`
}

func (a *App) runCloud(ctx context.Context, rawArgs []string) int {
	if len(rawArgs) == 0 {
		_, _ = io.WriteString(a.Stdout, cloudUsage)
		return output.ExitOK
	}

	action, rest, ok := extractSubcommand(rawArgs)
	if !ok {
		for _, arg := range rawArgs {
			if arg == "-h" || arg == "--help" {
				_, _ = io.WriteString(a.Stdout, cloudUsage)
				return output.ExitOK
			}
		}
		return a.fail(detectJSONIntent(rawArgs), output.NewError(
			"INVALID_ARGUMENT",
			"cloud requires a subcommand: status or upload (`sift-cli cloud --help`)",
			output.ExitInvalidArgs,
			false,
		))
	}

	switch action {
	case "help":
		_, _ = io.WriteString(a.Stdout, cloudUsage)
		return output.ExitOK
	case "status":
		return a.runCloudStatus(ctx, rest)
	case "upload":
		return a.runCloudUpload(ctx, rest)
	default:
		return a.fail(detectJSONIntent(rawArgs), output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("unknown cloud subcommand %q: expected status or upload", action),
			output.ExitInvalidArgs,
			false,
		))
	}
}

func (a *App) runCloudStatus(ctx context.Context, rawArgs []string) int {
	specs := []flagSpec{
		{Name: "job-id", TakesVal: true},
		{Name: "wait", TakesVal: false},
		{Name: "poll-interval", TakesVal: true},
		{Name: "wait-timeout", TakesVal: true},
	}
	parsed, perr := parseCommandArgs(rawArgs, specs)
	if perr != nil {
		return a.fail(detectJSONIntent(rawArgs), perr)
	}
	if parsed.Global.Help {
		_, _ = io.WriteString(a.Stdout, cloudUsage)
		return output.ExitOK
	}
	if len(parsed.Positional) > 0 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("cloud status accepts no positional arguments, got %d", len(parsed.Positional)),
			output.ExitInvalidArgs,
			false,
		))
	}

	var targetJobID int64
	if parsed.SetFlags["job-id"] {
		id, err := strconv.ParseInt(strings.TrimSpace(parsed.Values["job-id"]), 10, 64)
		if err != nil || id <= 0 {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --job-id %q: must be a positive integer", parsed.Values["job-id"]),
				output.ExitInvalidArgs,
				false,
			))
		}
		targetJobID = id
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
	if waitMode && targetJobID == 0 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"--wait requires --job-id: sift-cli cloud status --wait --job-id <ID> [--json]",
			output.ExitInvalidArgs,
			false,
		))
	}

	cfg, cerr := a.loadConfig(parsed.Global)
	if cerr != nil {
		return a.fail(parsed.Global.JSON, cerr)
	}
	client := a.newClient(cfg, parsed.Global.Timeout)

	if waitMode {
		return a.waitForCloudJob(ctx, client, cfg.Token, targetJobID, pollInterval, waitTimeout, parsed.Global.JSON)
	}

	cs, supported, rerr := client.CloudStatus(ctx)
	if rerr != nil {
		return a.fail(parsed.Global.JSON, rerr, cfg.Token)
	}
	if !supported {
		return a.fail(parsed.Global.JSON, cloudUnsupportedError(), cfg.Token)
	}

	if targetJobID > 0 {
		job, found := findCloudJob(cs.Jobs, targetJobID)
		if !found {
			return a.fail(parsed.Global.JSON, output.NewError(
				"CLOUD_JOB_NOT_FOUND",
				fmt.Sprintf("cloud upload job %d was not found in Sift", targetJobID),
				output.ExitSubmissionOrTaskError,
				false,
			).WithDetails(map[string]any{"jobId": targetJobID}), cfg.Token)
		}
		if parsed.Global.JSON {
			_ = output.WriteSuccessJSON(a.Stdout, job, nil, cfg.Token)
			return output.ExitOK
		}
		printCloudJob(a.Stdout, job, nil)
		return output.ExitOK
	}

	if parsed.Global.JSON {
		_ = output.WriteSuccessJSON(a.Stdout, cs, nil, cfg.Token)
		return output.ExitOK
	}

	_, _ = fmt.Fprintf(a.Stdout, "Cloud Sync: enabled=%v, ready=%v, keepLocal=%v, supportsDir=%v\n",
		cs.Enabled, cs.Ready, cs.KeepLocal, cs.SupportsDir)
	_, _ = fmt.Fprintf(a.Stdout, "Selected providers: %v (ready: %v)\n", cs.SelectedProviders, cs.ReadyProviders)
	if len(cs.Jobs) == 0 {
		_, _ = io.WriteString(a.Stdout, "Jobs: none\n")
		return output.ExitOK
	}
	for _, j := range cs.Jobs {
		_, _ = fmt.Fprintf(a.Stdout, "  #%d [%s] (%s) %.0f%% %s\n", j.ID, j.Provider, j.Status, j.Progress*100, j.Title)
	}
	return output.ExitOK
}

func (a *App) waitForCloudJob(
	ctx context.Context,
	client *engine.Client,
	token string,
	jobID int64,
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
		cs, supported, rerr := client.CloudStatus(ctx)
		if rerr != nil {
			return a.fail(asJSON, rerr, token)
		}
		if !supported {
			return a.fail(asJSON, cloudUnsupportedError(), token)
		}
		job, found := findCloudJob(cs.Jobs, jobID)
		if !found {
			return a.fail(asJSON, output.NewError(
				"CLOUD_JOB_NOT_FOUND",
				fmt.Sprintf("cloud upload job %d was not found in Sift", jobID),
				output.ExitSubmissionOrTaskError,
				false,
			).WithDetails(map[string]any{"jobId": jobID}), token)
		}
		if isTerminalCloudJobStatus(job.Status) {
			if asJSON {
				_ = output.WriteSuccessJSON(a.Stdout, job, nil, token)
				return output.ExitOK
			}
			printCloudJob(a.Stdout, job, nil)
			return output.ExitOK
		}

		remaining := deadline.Sub(nowFn())
		if remaining <= 0 {
			warnings := []output.Warning{{
				Code:    "WAIT_TIMEOUT",
				Message: fmt.Sprintf("cloud upload job %d is still %s after waiting %s; re-run `sift-cli cloud status --wait --job-id %d --json` to keep tracking", job.ID, job.Status, waitTimeout, job.ID),
			}}
			if asJSON {
				_ = output.WriteSuccessJSON(a.Stdout, job, warnings, token)
				return output.ExitOK
			}
			printCloudJob(a.Stdout, job, warnings)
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
				fmt.Sprintf("waiting for cloud upload job %d was canceled or timed out", jobID),
				output.ExitConnectionOrAuth,
				true,
			), token)
		case <-timer.C:
		}
	}
}

func (a *App) runCloudUpload(ctx context.Context, rawArgs []string) int {
	specs := []flagSpec{
		{Name: "task", TakesVal: true},
		{Name: "path", TakesVal: true},
		{Name: "provider", Alias: "providers", TakesVal: true},
		{Name: "keep-local", TakesVal: false},
	}
	parsed, perr := parseCommandArgs(rawArgs, specs)
	if perr != nil {
		return a.fail(detectJSONIntent(rawArgs), perr)
	}
	if parsed.Global.Help {
		_, _ = io.WriteString(a.Stdout, cloudUsage)
		return output.ExitOK
	}
	if len(parsed.Positional) > 0 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("cloud upload accepts no positional arguments (use --task or --path), got %d", len(parsed.Positional)),
			output.ExitInvalidArgs,
			false,
		))
	}

	taskID := strings.TrimSpace(parsed.Values["task"])
	rawPath := strings.TrimSpace(parsed.Values["path"])
	if (taskID == "" && rawPath == "") || (taskID != "" && rawPath != "") {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"cloud upload requires exactly one of --task <TASK_ID> or --path <MANAGED_PATH>",
			output.ExitInvalidArgs,
			false,
		))
	}

	var providers []string
	if parsed.SetFlags["provider"] {
		parsedProvs, pErr := parseCloudProviders(parsed.Values["provider"])
		if pErr != nil {
			return a.fail(parsed.Global.JSON, pErr)
		}
		providers = parsedProvs
	}

	// Safe default: always keep local files unless --keep-local=false is explicitly requested.
	keepLocal := true
	var warnings []output.Warning
	if parsed.SetFlags["keep-local"] && !parsed.Bools["keep-local"] {
		keepLocal = false
		warnings = append(warnings, output.Warning{
			Code:    "CLOUD_DELETE_LOCAL_ENABLED",
			Message: "keepLocal=false was explicitly requested; Sift will move local files to Trash after all targeted cloud uploads succeed",
		})
	}

	var absPath string
	if rawPath != "" {
		abs, err := filepath.Abs(rawPath)
		if err != nil {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --path %q: %v", rawPath, err),
				output.ExitInvalidArgs,
				false,
			))
		}
		if _, err := os.Stat(abs); err != nil {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("upload path %q does not exist on disk", abs),
				output.ExitInvalidArgs,
				false,
			))
		}
		absPath = abs
	}

	cfg, cerr := a.loadConfig(parsed.Global)
	if cerr != nil {
		return a.fail(parsed.Global.JSON, cerr)
	}
	client := a.newClient(cfg, parsed.Global.Timeout)

	// Step 1: Verify cloud sync capability & target readiness before mutating anything.
	cs, supported, csErr := client.CloudStatus(ctx)
	if csErr != nil {
		return a.fail(parsed.Global.JSON, csErr, cfg.Token)
	}
	if !supported {
		return a.fail(parsed.Global.JSON, cloudUnsupportedError(), cfg.Token)
	}
	effectiveProviders := providers
	if len(providers) > 0 {
		var notReady []string
		for _, p := range providers {
			st, ok := cs.Providers[p]
			if !ok || !st.Ready {
				notReady = append(notReady, p)
			}
		}
		if len(notReady) > 0 {
			return a.fail(parsed.Global.JSON, output.NewError(
				"CLOUD_NOT_READY",
				fmt.Sprintf("requested cloud provider(s) not ready: %s; configure them in Sift Account Center → Cloud Archive", strings.Join(notReady, ", ")),
				output.ExitUnsupportedOrParse,
				false,
			).WithDetails(map[string]any{
				"notReady":       notReady,
				"readyProviders": cs.ReadyProviders,
			}), cfg.Token)
		}
	} else {
		if !cs.Ready {
			return a.fail(parsed.Global.JSON, output.NewError(
				"CLOUD_NOT_READY",
				"no selected cloud sync target is ready in Sift; configure Google Drive, Quark Drive, or rclone in Sift Account Center → Cloud Archive",
				output.ExitUnsupportedOrParse,
				false,
			).WithDetails(map[string]any{
				"selectedProviders": cs.SelectedProviders,
				"readyProviders":    cs.ReadyProviders,
			}), cfg.Token)
		}
		effectiveProviders = cs.ReadyProviders
	}

	// Step 2: Resolve upload path & metadata from --task or --path.
	req := engine.CloudUploadRequest{
		Providers: providers,
		KeepLocal: keepLocal,
	}
	resolvedTaskID := ""
	if taskID != "" {
		rawTasks, terr := client.TaskList(ctx)
		if terr != nil {
			return a.fail(parsed.Global.JSON, terr, cfg.Token)
		}
		var matched *engine.MediaTask
		for i := range rawTasks {
			if matchesTaskID(rawTasks[i], taskID) {
				matched = &rawTasks[i]
				break
			}
		}
		if matched == nil {
			return a.fail(parsed.Global.JSON, output.NewError(
				"TASK_NOT_FOUND",
				fmt.Sprintf("media task %q was not found in the Sift queue", taskID),
				output.ExitSubmissionOrTaskError,
				false,
			).WithDetails(map[string]any{"taskId": taskID}), cfg.Token)
		}
		if matched.Status != "done" && matched.Status != "exists" {
			return a.fail(parsed.Global.JSON, output.NewError(
				"TASK_NOT_COMPLETED",
				fmt.Sprintf("media task %s is %q and not yet completed; wait for completion before uploading to cloud", matched.ID, matched.Status),
				output.ExitUnsupportedOrParse,
				false,
			).WithDetails(map[string]any{"taskId": matched.ID, "status": matched.Status}), cfg.Token)
		}

		fileOK := false
		if matched.Filepath != "" {
			if st, err := os.Stat(matched.Filepath); err == nil && !st.IsDir() {
				fileOK = true
			}
		}
		pkgOK := false
		if matched.PackageDir != "" {
			if st, err := os.Stat(matched.PackageDir); err == nil && st.IsDir() {
				pkgOK = true
			}
		}
		if !fileOK && !pkgOK {
			return a.fail(parsed.Global.JSON, output.NewError(
				"PRIMARY_FILE_MISSING",
				fmt.Sprintf("media task %s output does not exist on disk", matched.ID),
				output.ExitSubmissionOrTaskError,
				false,
			).WithDetails(map[string]any{"taskId": matched.ID}), cfg.Token)
		}
		if fileOK {
			req.Path = matched.Filepath
		}
		if pkgOK {
			req.PackageDir = matched.PackageDir
		}
		req.Title = matched.Title
		req.Platform = matched.Platform
		resolvedTaskID = matched.ID
	} else {
		st, _ := os.Stat(absPath)
		if st != nil && st.IsDir() {
			req.PackageDir = absPath
		} else {
			req.Path = absPath
		}
		req.Title = filepath.Base(absPath)
	}

	// Step 3: Submit cloud upload ONCE (never auto-retry on disconnect).
	submitTimeout := parsed.Global.Timeout
	if submitTimeout <= 0 {
		submitTimeout = engine.DefaultSubmitTimeout
	}
	submitCtx, cancel := context.WithTimeout(ctx, submitTimeout)
	defer cancel()

	res, uerr := client.CloudUpload(submitCtx, req)
	if uerr != nil {
		return a.fail(parsed.Global.JSON, uerr, cfg.Token)
	}

	createdJobs := make([]engine.CloudJob, 0, len(res.JobIDs))
	wanted := make(map[int64]bool, len(res.JobIDs))
	for _, id := range res.JobIDs {
		wanted[id] = true
	}
	for _, j := range res.Jobs {
		if wanted[j.ID] {
			createdJobs = append(createdJobs, j)
		}
	}

	outData := CloudUploadData{
		JobID:      res.JobID,
		JobIDs:     res.JobIDs,
		Count:      res.Count,
		KeepLocal:  keepLocal,
		Providers:  effectiveProviders,
		TaskID:     resolvedTaskID,
		Path:       req.Path,
		PackageDir: req.PackageDir,
		Jobs:       createdJobs,
	}

	if parsed.Global.JSON {
		_ = output.WriteSuccessJSON(a.Stdout, outData, warnings, cfg.Token)
		return output.ExitOK
	}

	_, _ = fmt.Fprintf(a.Stdout, "Queued %d cloud upload job(s): %v (keepLocal=%v)\n", outData.Count, outData.JobIDs, outData.KeepLocal)
	for _, j := range outData.Jobs {
		_, _ = fmt.Fprintf(a.Stdout, "  #%d [%s] (%s) %s\n", j.ID, j.Provider, j.Status, j.Title)
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintf(a.Stdout, "Warning [%s]: %s\n", w.Code, w.Message)
	}
	return output.ExitOK
}

func parseCloudProviders(raw string) ([]string, *output.CLIError) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		id := strings.ToLower(strings.TrimSpace(p))
		if id == "" {
			continue
		}
		switch id {
		case "gdrive", "quark", "rclone":
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		default:
			return nil, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --provider %q: expected gdrive, quark, or rclone (comma-separated)", p),
				output.ExitInvalidArgs,
				false,
			)
		}
	}
	if len(out) == 0 {
		return nil, output.NewError(
			"INVALID_ARGUMENT",
			"--provider must specify at least one of gdrive, quark, or rclone",
			output.ExitInvalidArgs,
			false,
		)
	}
	return out, nil
}

func cloudUnsupportedError() *output.CLIError {
	return output.NewError(
		"CLOUD_UNSUPPORTED",
		"connected Sift Engine build does not support unified multi-target cloud sync (`cloudStatus`); upgrade to Sift v2.8.2+",
		output.ExitUnsupportedOrParse,
		false,
	)
}

func findCloudJob(jobs []engine.CloudJob, id int64) (engine.CloudJob, bool) {
	for _, j := range jobs {
		if j.ID == id {
			return j, true
		}
	}
	return engine.CloudJob{}, false
}

func isTerminalCloudJobStatus(status string) bool {
	switch status {
	case "done", "failed", "canceled":
		return true
	default:
		return false
	}
}

func printCloudJob(w io.Writer, j engine.CloudJob, warnings []output.Warning) {
	_, _ = fmt.Fprintf(w, "Cloud Job #%d [%s] (%s)\n", j.ID, j.Provider, j.Status)
	_, _ = fmt.Fprintf(w, "Title: %s\n", j.Title)
	_, _ = fmt.Fprintf(w, "Progress: %.0f%% (%d/%d bytes)\n", j.Progress*100, j.Done, j.Size)
	if j.RemotePath != "" {
		_, _ = fmt.Fprintf(w, "Remote: %s\n", j.RemotePath)
	}
	if j.Error != "" {
		_, _ = fmt.Fprintf(w, "Error: %s\n", j.Error)
	}
	for _, warn := range warnings {
		_, _ = fmt.Fprintf(w, "Warning [%s]: %s\n", warn.Code, warn.Message)
	}
}

const cloudUsage = `Usage:
  sift-cli cloud status [flags]
  sift-cli cloud upload [flags]

Inspect multi-target cloud archive readiness/jobs (Google Drive, Quark Drive,
rclone) or upload a completed local Sift artifact (requires Sift v2.8.2+).

Cloud account credentials and rclone configuration remain desktop-only.
Uploads keep local files by default unless --keep-local=false is passed.

Status Flags:
  --json                  Output a single structured JSON object
  --job-id <id>           Inspect a single cloud upload job by numeric ID
  --wait                  Wait until --job-id finishes (requires --job-id)
  --poll-interval <dur>   Polling interval for --wait (default: 2s, 100ms-30s)
  --wait-timeout <dur>    Max wait duration before returning live status (default: 10m)

Upload Flags:
  --json                  Output a single structured JSON object
  --task <TASK_ID>        Upload the completed output of a local Sift media task
  --path <path>           Upload a managed file or package directory under Sift downloads
  --provider <list>       Target provider(s): gdrive, quark, rclone (comma-separated)
  --keep-local[=bool]     Keep local copy after upload (default: true)

Global Flags:
  --port <int>            Override local loopback port (default: 8787)
  --config <path>         Path to config JSON file
  --timeout <dur>         Per-RPC timeout (default: 15s)
  -h, --help              Show this help
`
