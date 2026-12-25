package commands

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

// SelectedOptionData summarizes the chosen video or audio option returned by `sift-cli download --json`.
type SelectedOptionData struct {
	Index           int    `json:"index"`
	Kind            string `json:"kind,omitempty"`
	Label           string `json:"label"`
	Tag             string `json:"tag"`
	Resolution      int    `json:"resolution"`
	ResolutionKnown bool   `json:"resolutionKnown"`
	AudioCodec      string `json:"audioCodec,omitempty"`
	Convert         string `json:"convert,omitempty"`
}

// DownloadData is the structured JSON payload returned immediately upon successful download submission.
type DownloadData struct {
	TaskID               string             `json:"taskId"`
	Status               string             `json:"status"`
	Title                string             `json:"title"`
	Platform             string             `json:"platform"`
	URL                  string             `json:"url"`
	SelectedOption       SelectedOptionData `json:"selectedOption"`
	SubtitleRequested    bool               `json:"subtitleRequested"`
	CoverRequested       bool               `json:"coverRequested,omitempty"`
	CloudUploadRequested bool               `json:"cloudUploadRequested,omitempty"`
	CloudTargets         []string           `json:"cloudTargets,omitempty"`
	Section              []float64          `json:"section,omitempty"`
	Precise              bool               `json:"precise,omitempty"`
	OutDir               string             `json:"outDir,omitempty"`
	ClientRequestID      string             `json:"clientRequestId,omitempty"`
}

func (a *App) runDownload(ctx context.Context, rawArgs []string) int {
	specs := []flagSpec{
		{Name: "quality", Alias: "q", TakesVal: true},
		{Name: "audio", Alias: "audio-only", TakesVal: false},
		{Name: "audio-format", TakesVal: true},
		{Name: "subtitle", Alias: "subtitles", TakesVal: false},
		{Name: "cover", TakesVal: false},
		{Name: "cloud-upload", TakesVal: false},
		{Name: "output", Alias: "o", TakesVal: true},
		{Name: "start", TakesVal: true},
		{Name: "end", TakesVal: true},
		{Name: "precise", TakesVal: false},
		{Name: "overwrite", TakesVal: false},
		{Name: "parse-timeout", TakesVal: true},
		{Name: "request-id", TakesVal: true},
	}
	parsed, perr := parseCommandArgs(rawArgs, specs)
	if perr != nil {
		return a.fail(detectJSONIntent(rawArgs), perr)
	}
	if parsed.Global.Help {
		_, _ = io.WriteString(a.Stdout, downloadUsage)
		return output.ExitOK
	}

	if len(parsed.Positional) == 0 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"download requires a single video webpage URL: sift-cli download [flags] <URL>",
			output.ExitInvalidArgs,
			false,
		))
	}
	if len(parsed.Positional) > 1 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("download accepts exactly one URL in v1, got %d", len(parsed.Positional)),
			output.ExitInvalidArgs,
			false,
		))
	}
	rawURL := strings.TrimSpace(parsed.Positional[0])
	if rawURL == "" {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"URL must not be empty",
			output.ExitInvalidArgs,
			false,
		))
	}

	// Validate --quality cap and --audio / --audio-format if provided.
	var maxRes int
	if rawQ, ok := parsed.Values["quality"]; ok {
		capRes, qerr := parseQualityCap(rawQ)
		if qerr != nil {
			return a.fail(parsed.Global.JSON, qerr)
		}
		maxRes = capRes
	}

	audioOnly := parsed.Bools["audio"]
	var audioFormat string
	if rawAF, ok := parsed.Values["audio-format"]; ok {
		af := strings.ToLower(strings.TrimSpace(rawAF))
		switch af {
		case "best", "mp3", "aac", "opus":
			audioFormat = af
		default:
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --audio-format %q: expected best, mp3, aac, or opus", rawAF),
				output.ExitInvalidArgs,
				false,
			))
		}
		if parsed.SetFlags["audio"] && !parsed.Bools["audio"] {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				"--audio-format cannot be combined with --audio=false",
				output.ExitInvalidArgs,
				false,
			))
		}
		audioOnly = true
	}
	if audioOnly && parsed.SetFlags["quality"] {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"--audio/--audio-format cannot be combined with --quality (video resolution cap)",
			output.ExitInvalidArgs,
			false,
		))
	}

	// Validate --start / --end pair and bounds.
	hasStart := parsed.SetFlags["start"]
	hasEnd := parsed.SetFlags["end"]
	var section []float64
	precise := false
	if hasStart || hasEnd {
		if !hasStart || !hasEnd {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_RANGE",
				"--start and --end must be provided together",
				output.ExitInvalidArgs,
				false,
			))
		}
		startSec, serr := parseFiniteFloat(parsed.Values["start"], "--start")
		if serr != nil {
			return a.fail(parsed.Global.JSON, serr)
		}
		endSec, eerr := parseFiniteFloat(parsed.Values["end"], "--end")
		if eerr != nil {
			return a.fail(parsed.Global.JSON, eerr)
		}
		if startSec < 0 || endSec <= startSec {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_RANGE",
				fmt.Sprintf("invalid time range [%.3f, %.3f]: require 0 <= start < end", startSec, endSec),
				output.ExitInvalidArgs,
				false,
			).WithDetails(map[string]any{"start": startSec, "end": endSec}))
		}
		section = []float64{startSec, endSec}
		// Default to precise clipping when a section is requested unless --precise=false is explicitly passed.
		precise = true
		if parsed.SetFlags["precise"] {
			precise = parsed.Bools["precise"]
		}
	}

	// Validate --output directory path if specified.
	var absOutDir string
	if rawOut, ok := parsed.Values["output"]; ok {
		trimmed := strings.TrimSpace(rawOut)
		if trimmed == "" {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				"--output directory path must not be empty",
				output.ExitInvalidArgs,
				false,
			))
		}
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --output path %q: %v", trimmed, err),
				output.ExitInvalidArgs,
				false,
			))
		}
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("--output path %q exists and is not a directory", abs),
				output.ExitInvalidArgs,
				false,
			))
		}
		absOutDir = abs
	}

	parseTimeout := engine.DefaultParseTimeout
	if rawPT, ok := parsed.Values["parse-timeout"]; ok {
		d, err := time.ParseDuration(strings.TrimSpace(rawPT))
		if err != nil || d <= 0 {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --parse-timeout %q: expected a positive duration such as 90s", rawPT),
				output.ExitInvalidArgs,
				false,
			))
		}
		parseTimeout = d
	}

	var clientReqID string
	if parsed.SetFlags["request-id"] {
		clientReqID = strings.TrimSpace(parsed.Values["request-id"])
		if clientReqID == "" || len(clientReqID) > 128 {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				"invalid --request-id: must be 1 to 128 non-whitespace characters",
				output.ExitInvalidArgs,
				false,
			))
		}
	}

	cfg, cerr := a.loadConfig(parsed.Global)
	if cerr != nil {
		return a.fail(parsed.Global.JSON, cerr)
	}
	client := a.newClient(cfg, parsed.Global.Timeout)

	// Step 1: Pure pre-classification via detectLinks so unsupported links never enter parse.
	detected, derr := client.DetectLinks(ctx, rawURL)
	if derr != nil {
		return a.fail(parsed.Global.JSON, derr, cfg.Token)
	}
	inspected := buildInspectData(rawURL, detected)
	if !inspected.AcceptedInV1 || len(detected.VideoURLs) != 1 {
		msg := inspected.Reason
		if msg == "" {
			msg = fmt.Sprintf("unsupported link type %q for sift-cli v1 download", inspected.SourceType)
		}
		return a.fail(parsed.Global.JSON, output.NewError(
			"UNSUPPORTED_SOURCE",
			msg,
			output.ExitUnsupportedOrParse,
			false,
		).WithDetails(map[string]any{
			"sourceType": inspected.SourceType,
			"totalCount": inspected.TotalCount,
		}), cfg.Token)
	}
	targetURL := detected.VideoURLs[0]

	saveSubs := parsed.Bools["subtitle"]
	saveCover := parsed.Bools["cover"]
	saveDanmaku := false
	cloudUpload := parsed.Bools["cloud-upload"]
	var cloudTargets []string
	var warnings []output.Warning

	if cloudUpload {
		cs, supported, clErr := client.CloudStatus(ctx)
		if clErr != nil {
			return a.fail(parsed.Global.JSON, clErr, cfg.Token)
		}
		if supported {
			if !cs.Ready {
				return a.fail(parsed.Global.JSON, output.NewError(
					"CLOUD_NOT_READY",
					"no cloud sync target is ready in Sift; configure Google Drive, Quark Drive, or rclone in Sift Account Center → Cloud Archive first",
					output.ExitUnsupportedOrParse,
					false,
				).WithDetails(map[string]any{
					"selectedProviders": cs.SelectedProviders,
					"readyProviders":    cs.ReadyProviders,
				}), cfg.Token)
			}
			cloudTargets = cs.ReadyProviders
			if !cs.KeepLocal {
				warnings = append(warnings, output.Warning{
					Code:    "CLOUD_DELETE_LOCAL_ENABLED",
					Message: "Sift is configured with keepLocal=false; local output will be moved to Trash after all cloud targets finish uploading",
				})
			}
		} else {
			warnings = append(warnings, output.Warning{
				Code:    "CLOUD_STATUS_UNVERIFIED",
				Message: "connected Sift Engine (< 2.8.2) does not expose unified cloudStatus; requested cloudUpload without readiness preflight",
			})
		}
	}

	// Step 2: Establish SSE first, then call parse, and wait for matching jobId.
	parseCtx, cancelParse := context.WithTimeout(ctx, parseTimeout)
	defer cancelParse()
	video, perr2 := client.ParseSingleVideo(parseCtx, targetURL)
	if perr2 != nil {
		return a.fail(parsed.Global.JSON, perr2, cfg.Token)
	}

	if video.IsGallery {
		return a.fail(parsed.Global.JSON, output.NewError(
			"UNSUPPORTED_SOURCE",
			"gallery/photo posts are not supported by sift-cli v1 single-video download; use Sift desktop app",
			output.ExitUnsupportedOrParse,
			false,
		), cfg.Token)
	}

	// Step 3: Validate section against known duration.
	if len(section) == 2 && video.Duration > 0 {
		if section[0] >= video.Duration || section[1] > video.Duration+0.05 {
			return a.fail(parsed.Global.JSON, output.NewError(
				"RANGE_OUT_OF_BOUNDS",
				fmt.Sprintf("requested range [%.2f, %.2f] exceeds video duration %.2fs", section[0], section[1], video.Duration),
				output.ExitUnsupportedOrParse,
				false,
			).WithDetails(map[string]any{
				"start":    section[0],
				"end":      section[1],
				"duration": video.Duration,
			}), cfg.Token)
		}
	}

	// Step 4: Choose video or audio option strictly according to v1 contract.
	var chosen engine.QualityOption
	var qselErr *output.CLIError
	if audioOnly {
		chosen, qselErr = selectAudioOption(video.Options, audioFormat)
	} else {
		chosen, qselErr = selectVideoOption(video.Options, maxRes)
	}
	if qselErr != nil {
		return a.fail(parsed.Global.JSON, qselErr, cfg.Token)
	}

	if saveSubs && !video.HasSubs {
		warnings = append(warnings, output.Warning{
			Code:    "NO_SUBTITLES_DETECTED",
			Message: "no subtitles were advertised in parse metadata; Sift will still attempt best-effort subtitle fetch and preserve the video",
		})
	}

	// Step 5: Submit download ONCE (never auto-retry; ambiguous transport failure -> SUBMISSION_UNKNOWN).
	submitTimeout := parsed.Global.Timeout
	if submitTimeout <= 0 {
		submitTimeout = engine.DefaultSubmitTimeout
	}
	submitCtx, cancelSubmit := context.WithTimeout(ctx, submitTimeout)
	defer cancelSubmit()

	dlReq := engine.DownloadRequest{
		VideoID:         video.VideoID,
		OptionIndex:     chosen.Index,
		OutDir:          absOutDir,
		SaveCover:       &saveCover,
		SaveSubs:        &saveSubs,
		SaveDanmaku:     &saveDanmaku,
		Overwrite:       parsed.Bools["overwrite"],
		Section:         section,
		Precise:         precise,
		CloudUpload:     &cloudUpload,
		ClientRequestID: clientReqID,
	}

	task, serr := client.SubmitDownload(submitCtx, dlReq)
	if serr != nil {
		return a.fail(parsed.Global.JSON, serr, cfg.Token)
	}

	knownRes := isKnownResolutionOption(chosen)
	reportedRes := chosen.Res
	if !knownRes {
		reportedRes = 0
	}

	res := DownloadData{
		TaskID:   task.ID,
		Status:   task.Status,
		Title:    firstNonEmpty(task.Title, video.Title),
		Platform: firstNonEmpty(task.Platform, video.Platform),
		URL:      firstNonEmpty(task.URL, targetURL),
		SelectedOption: SelectedOptionData{
			Index:           chosen.Index,
			Kind:            chosen.Kind,
			Label:           chosen.Label,
			Tag:             chosen.Tag,
			Resolution:      reportedRes,
			ResolutionKnown: knownRes,
			AudioCodec:      chosen.AudioCodec,
			Convert:         chosen.Convert,
		},
		SubtitleRequested:    saveSubs,
		CoverRequested:       saveCover,
		CloudUploadRequested: cloudUpload,
		CloudTargets:         cloudTargets,
		Section:              section,
		Precise:              precise,
		OutDir:               firstNonEmpty(task.PackageDir, task.OutDir, absOutDir),
		ClientRequestID:      firstNonEmpty(task.ClientRequestID, clientReqID),
	}

	if parsed.Global.JSON {
		_ = output.WriteSuccessJSON(a.Stdout, res, warnings, cfg.Token)
		return output.ExitOK
	}

	_, _ = fmt.Fprintf(a.Stdout, "Queued task %s (%s)\n", res.TaskID, res.Status)
	_, _ = fmt.Fprintf(a.Stdout, "Title: %s\n", res.Title)
	_, _ = fmt.Fprintf(a.Stdout, "Option: %s\n", res.SelectedOption.Label)
	if len(res.Section) == 2 {
		_, _ = fmt.Fprintf(a.Stdout, "Section: %.2fs - %.2fs (precise=%v)\n", res.Section[0], res.Section[1], res.Precise)
	}
	_, _ = fmt.Fprintf(a.Stdout, "Subtitles: %v\n", res.SubtitleRequested)
	if res.OutDir != "" {
		_, _ = fmt.Fprintf(a.Stdout, "Output Dir: %s\n", res.OutDir)
	}
	for _, w := range warnings {
		_, _ = fmt.Fprintf(a.Stdout, "Warning [%s]: %s\n", w.Code, w.Message)
	}
	return output.ExitOK
}

func parseQualityCap(raw string) (int, *output.CLIError) {
	s := strings.ToLower(strings.TrimSpace(raw))
	switch s {
	case "8k", "4320p", "4320":
		return 4320, nil
	case "4k", "2160p", "2160":
		return 2160, nil
	case "2k", "1440p", "1440":
		return 1440, nil
	}
	trimmed := strings.TrimSuffix(s, "p")
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 144 || n > 8640 {
		return 0, output.NewError(
			"INVALID_QUALITY",
			fmt.Sprintf("invalid --quality %q: expected a resolution cap like 1080p, 720p, 480p, 2k, or 4k", raw),
			output.ExitInvalidArgs,
			false,
		)
	}
	return n, nil
}

func parseFiniteFloat(raw, flagName string) (float64, *output.CLIError) {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, output.NewError(
			"INVALID_RANGE",
			fmt.Sprintf("invalid %s value %q: must be a finite number of seconds", flagName, raw),
			output.ExitInvalidArgs,
			false,
		)
	}
	return v, nil
}

// isKnownResolutionOption distinguishes explicit resolution buckets from sift-engine's
// unprobed generic fallback (`bestvideo+bestaudio/best`). Honors the engine's explicit
// resolutionKnown flag when present, with fallback heuristics for older 2.7.0 builds.
func isKnownResolutionOption(opt engine.QualityOption) bool {
	if opt.Kind != "video" {
		return false
	}
	if opt.ResolutionKnown != nil {
		return *opt.ResolutionKnown && opt.Res > 0
	}
	if opt.Res <= 0 {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(opt.Format), "bestvideo+bestaudio/best") {
		return false
	}
	return true
}

func selectVideoOption(options []engine.QualityOption, maxRes int) (engine.QualityOption, *output.CLIError) {
	var videoOpts []engine.QualityOption
	for _, opt := range options {
		if opt.Kind == "video" {
			videoOpts = append(videoOpts, opt)
		}
	}
	if len(videoOpts) == 0 {
		return engine.QualityOption{}, output.NewError(
			"UNSUPPORTED_SOURCE",
			"parsed resource contains no downloadable video options",
			output.ExitUnsupportedOrParse,
			false,
		)
	}

	// No quality cap -> engine's preferred video option.
	if maxRes <= 0 {
		return videoOpts[0], nil
	}

	var best *engine.QualityOption
	var knownRes []int
	hasUnknownFallback := false
	for i := range videoOpts {
		opt := videoOpts[i]
		if !isKnownResolutionOption(opt) {
			hasUnknownFallback = true
			continue
		}
		knownRes = append(knownRes, opt.Res)
		if opt.Res <= maxRes {
			if best == nil || opt.Res > best.Res {
				candidate := opt
				best = &candidate
			}
		}
	}
	if best != nil {
		return *best, nil
	}

	msg := fmt.Sprintf("no video option with known resolution <= %dp is available", maxRes)
	if len(knownRes) == 0 && hasUnknownFallback {
		msg = fmt.Sprintf("source did not expose known video resolutions to enforce --quality %dp; omit --quality to use the engine default", maxRes)
	}
	return engine.QualityOption{}, output.NewError(
		"QUALITY_UNAVAILABLE",
		msg,
		output.ExitUnsupportedOrParse,
		false,
	).WithDetails(map[string]any{
		"requestedMaxRes":      maxRes,
		"availableResolutions": knownRes,
		"hasUnknownFallback":   hasUnknownFallback,
	})
}

func selectAudioOption(options []engine.QualityOption, audioFormat string) (engine.QualityOption, *output.CLIError) {
	var audioOpts []engine.QualityOption
	var sourceOpts []engine.QualityOption
	for _, opt := range options {
		if opt.Kind == "audio" {
			audioOpts = append(audioOpts, opt)
			if strings.TrimSpace(opt.Convert) == "" {
				sourceOpts = append(sourceOpts, opt)
			}
		}
	}
	if len(audioOpts) == 0 {
		return engine.QualityOption{}, output.NewError(
			"QUALITY_UNAVAILABLE",
			"parsed resource exposed no separate audio-only options",
			output.ExitUnsupportedOrParse,
			false,
		).WithDetails(map[string]any{
			"requestedAudioFormat": firstNonEmpty(audioFormat, "best"),
			"availableAudioCount":  0,
		})
	}

	switch audioFormat {
	case "", "best":
		if len(sourceOpts) > 0 {
			return sourceOpts[0], nil
		}
		return audioOpts[0], nil
	case "mp3":
		for _, opt := range audioOpts {
			if strings.EqualFold(strings.TrimSpace(opt.Convert), "mp3") || strings.EqualFold(strings.TrimSpace(opt.AudioCodec), "mp3") {
				return opt, nil
			}
		}
	case "aac", "opus":
		for _, opt := range sourceOpts {
			if strings.EqualFold(strings.TrimSpace(opt.AudioCodec), audioFormat) {
				return opt, nil
			}
		}
	}

	avail := make([]string, 0, len(audioOpts))
	for _, opt := range audioOpts {
		avail = append(avail, opt.Label)
	}
	return engine.QualityOption{}, output.NewError(
		"QUALITY_UNAVAILABLE",
		fmt.Sprintf("requested audio format %q is not available for this source", audioFormat),
		output.ExitUnsupportedOrParse,
		false,
	).WithDetails(map[string]any{
		"requestedAudioFormat":  audioFormat,
		"availableAudioOptions": avail,
	})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

const downloadUsage = `Usage: sift-cli download [flags] <URL>

Parse a single video webpage via Sift Engine (SSE first, then parse) and submit
one download task. Immediately returns the created taskId; track completion with
` + "`sift-cli tasks --json <TASK_ID>`" + `.

Cloud upload and danmaku burn-in are disabled by default. On ambiguous transport
errors after submission, returns SUBMISSION_UNKNOWN without auto-retrying.

Flags:
  --json                   Output a single structured JSON object
  -q, --quality <cap>      Max video resolution cap (e.g. 1080p, 720p, 4k)
  --audio                  Download audio-only track instead of video
  --audio-format <fmt>     Audio format: best, mp3, aac, opus (implies --audio)
  --subtitle               Download subtitles (best-effort; video preserved if missing)
  --cover                  Also save the cover thumbnail image alongside the media
  --cloud-upload           Auto-sync completed output to Sift's ready cloud target(s) (default: false)
  -o, --output <dir>       Custom output directory
  --start <sec>            Clip start time in seconds (must pair with --end)
  --end <sec>              Clip end time in seconds (must pair with --start)
  --precise                Use precise keyframe cutting for sections (default: true)
  --overwrite              Overwrite existing output files if present
  --request-id <id>        Optional idempotency key (1-128 chars) deduplicated by Sift Engine
  --parse-timeout <dur>    Max wait for parse SSE result (default: 90s)
  --port <int>             Override local loopback port (default: 8787)
  --config <path>          Path to config JSON file
  --timeout <dur>          RPC timeout (default: 15s; submit default: 30s)
  -h, --help               Show this help
`
