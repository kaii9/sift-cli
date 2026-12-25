package commands

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

// SearchSubtitleMatch is a normalized subtitle cue match returned by `sift-cli search --json`.
type SearchSubtitleMatch struct {
	Text       string `json:"text"`
	StartSec   int    `json:"startSec"`
	StartMS    int64  `json:"startMs"`
	EndMS      int64  `json:"endMs"`
	Timecode   string `json:"timecode"`
	Lang       string `json:"lang,omitempty"`
	Filepath   string `json:"filepath,omitempty"`
	FileExists bool   `json:"fileExists"`
}

// SearchItem contains only the essential library record fields (omitting base64 thumbnails).
type SearchItem struct {
	HistoryID                int64                 `json:"historyId"`
	Title                    string                `json:"title"`
	Platform                 string                `json:"platform"`
	SourceKey                string                `json:"sourceKey,omitempty"`
	SourceLabel              string                `json:"sourceLabel,omitempty"`
	ContentType              string                `json:"contentType"`
	Quality                  string                `json:"quality,omitempty"`
	URL                      string                `json:"url"`
	Filepath                 string                `json:"filepath,omitempty"`
	PackageDir               string                `json:"packageDir,omitempty"`
	Size                     int64                 `json:"size"`
	FileExists               bool                  `json:"fileExists"`
	SubtitleMatches          []SearchSubtitleMatch `json:"subtitleMatches"`
	SubtitleMatchesTruncated bool                  `json:"subtitleMatchesTruncated,omitempty"`
}

// SearchData is the structured JSON payload for `sift-cli search --json <TEXT>`.
type SearchData struct {
	Query          string       `json:"query"`
	Count          int          `json:"count"`
	SubtitleSearch string       `json:"subtitleSearch"` // "supported" | "unsupported" | "unknown"
	Items          []SearchItem `json:"items"`
}

// HistorySubtitleSearchData is the structured JSON payload for `sift-cli search --history-id <ID> --json <TEXT>`.
type HistorySubtitleSearchData struct {
	Query           string                `json:"query"`
	HistoryID       int64                 `json:"historyId"`
	Count           int                   `json:"count"`
	SubtitleSearch  string                `json:"subtitleSearch"`
	Truncated       bool                  `json:"truncated"`
	SubtitleMatches []SearchSubtitleMatch `json:"subtitleMatches"`
}

const (
	historyListSubtitleCap   = 5
	historyDetailSubtitleCap = 100
)

func (a *App) runSearch(ctx context.Context, rawArgs []string) int {
	specs := []flagSpec{
		{Name: "limit", TakesVal: true},
		{Name: "content-type", TakesVal: true},
		{Name: "source", TakesVal: true},
		{Name: "history-id", TakesVal: true},
		{Name: "all-subtitles", TakesVal: false},
	}
	parsed, perr := parseCommandArgs(rawArgs, specs)
	if perr != nil {
		return a.fail(detectJSONIntent(rawArgs), perr)
	}
	if parsed.Global.Help {
		_, _ = io.WriteString(a.Stdout, searchUsage)
		return output.ExitOK
	}
	if len(parsed.Positional) == 0 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"search requires a query text argument: sift-cli search [--json] <TEXT>",
			output.ExitInvalidArgs,
			false,
		))
	}

	queryText := strings.TrimSpace(strings.Join(parsed.Positional, " "))
	if queryText == "" {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"search query text must not be empty",
			output.ExitInvalidArgs,
			false,
		))
	}

	var historyID int64
	if parsed.SetFlags["history-id"] {
		id, err := strconv.ParseInt(strings.TrimSpace(parsed.Values["history-id"]), 10, 64)
		if err != nil || id <= 0 {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --history-id %q: must be a positive integer", parsed.Values["history-id"]),
				output.ExitInvalidArgs,
				false,
			))
		}
		if parsed.SetFlags["limit"] || parsed.SetFlags["content-type"] || parsed.SetFlags["source"] || parsed.SetFlags["all-subtitles"] {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				"--history-id cannot be combined with --limit, --content-type, --source, or --all-subtitles",
				output.ExitInvalidArgs,
				false,
			))
		}
		historyID = id
	}

	limit := 20
	if rawLim, ok := parsed.Values["limit"]; ok {
		n, err := strconv.Atoi(strings.TrimSpace(rawLim))
		if err != nil || n < 1 || n > 500 {
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --limit %q: must be an integer between 1 and 500", rawLim),
				output.ExitInvalidArgs,
				false,
			))
		}
		limit = n
	}

	contentType := strings.TrimSpace(parsed.Values["content-type"])
	if contentType != "" {
		switch strings.ToLower(contentType) {
		case "all", "video", "audio", "gallery":
			contentType = strings.ToLower(contentType)
		default:
			return a.fail(parsed.Global.JSON, output.NewError(
				"INVALID_ARGUMENT",
				fmt.Sprintf("invalid --content-type %q: expected all, video, audio, or gallery", contentType),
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

	if historyID > 0 {
		return a.runHistorySubtitleSearch(ctx, client, cfg.Token, historyID, queryText, parsed.Global.JSON)
	}

	allSubtitles := parsed.Bools["all-subtitles"]

	rows, rerr := client.HistoryList(ctx, engine.HistoryQuery{
		Search:      queryText,
		Limit:       limit,
		Source:      strings.TrimSpace(parsed.Values["source"]),
		ContentType: contentType,
	})
	if rerr != nil {
		return a.fail(parsed.Global.JSON, rerr, cfg.Token)
	}

	items := make([]SearchItem, 0, len(rows))
	hasAnySubtitleMatch := false
	expandSupported := true
	var warnings []output.Warning
	warnedExpandUnsupported := false

	for _, r := range rows {
		fileExists := false
		if r.Filepath != "" && r.Exists {
			if st, err := os.Stat(r.Filepath); err == nil && !st.IsDir() {
				fileExists = true
			}
		}

		rawMatches := r.SubtitleMatches
		truncated := len(rawMatches) >= historyListSubtitleCap
		if allSubtitles && truncated && expandSupported {
			expanded, ok, expErr := client.HistorySubtitleMatches(ctx, r.ID, queryText)
			if expErr != nil {
				return a.fail(parsed.Global.JSON, expErr, cfg.Token)
			}
			if ok {
				if len(expanded) > 0 {
					rawMatches = expanded
				}
				truncated = len(rawMatches) >= historyDetailSubtitleCap
			} else {
				expandSupported = false
				if !warnedExpandUnsupported {
					warnedExpandUnsupported = true
					warnings = append(warnings, output.Warning{
						Code:    "SUBTITLE_EXPAND_UNSUPPORTED",
						Message: "connected Sift Engine does not support full per-item subtitle expansion (`historySubtitleMatches`); showing up to 5 cues per item (upgrade to Sift v2.8.1+)",
					})
				}
			}
		}

		subMatches := normalizeSubtitleMatches(rawMatches)
		if len(subMatches) > 0 {
			hasAnySubtitleMatch = true
		}

		items = append(items, SearchItem{
			HistoryID:                r.ID,
			Title:                    r.Title,
			Platform:                 r.Platform,
			SourceKey:                r.SourceKey,
			SourceLabel:              r.SourceLabel,
			ContentType:              r.ContentType,
			Quality:                  r.Quality,
			URL:                      r.URL,
			Filepath:                 r.Filepath,
			PackageDir:               r.PackageDir,
			Size:                     r.Size,
			FileExists:               fileExists,
			SubtitleMatches:          subMatches,
			SubtitleMatchesTruncated: truncated,
		})
	}

	subCapability := "supported"
	if !hasAnySubtitleMatch {
		var capWarnings []output.Warning
		subCapability, capWarnings = detectSubtitleSearchCapability(ctx, client)
		warnings = append(warnings, capWarnings...)
	}

	data := SearchData{
		Query:          queryText,
		Count:          len(items),
		SubtitleSearch: subCapability,
		Items:          items,
	}

	if parsed.Global.JSON {
		_ = output.WriteSuccessJSON(a.Stdout, data, warnings, cfg.Token)
		return output.ExitOK
	}

	_, _ = fmt.Fprintf(a.Stdout, "Search %q: %d match(es) (subtitle search: %s)\n", data.Query, data.Count, data.SubtitleSearch)
	for _, item := range data.Items {
		_, _ = fmt.Fprintf(a.Stdout, "- #%d %s [%s] exists=%v %s\n", item.HistoryID, item.Title, item.Quality, item.FileExists, item.Filepath)
		for _, sm := range item.SubtitleMatches {
			_, _ = fmt.Fprintf(a.Stdout, "    [%s | %d-%dms] %s\n", sm.Timecode, sm.StartMS, sm.EndMS, sm.Text)
		}
		if item.SubtitleMatchesTruncated {
			_, _ = fmt.Fprintf(a.Stdout, "    (more subtitle cues may exist; run `sift-cli search --history-id %d --json -- %q`)\n", item.HistoryID, data.Query)
		}
	}
	for _, warn := range warnings {
		_, _ = fmt.Fprintf(a.Stdout, "Warning [%s]: %s\n", warn.Code, warn.Message)
	}
	return output.ExitOK
}

func (a *App) runHistorySubtitleSearch(
	ctx context.Context,
	client *engine.Client,
	token string,
	historyID int64,
	queryText string,
	asJSON bool,
) int {
	rawMatches, supported, rerr := client.HistorySubtitleMatches(ctx, historyID, queryText)
	if rerr != nil {
		return a.fail(asJSON, rerr, token)
	}
	if !supported {
		return a.fail(asJSON, output.NewError(
			"SUBTITLE_DETAIL_UNSUPPORTED",
			"connected Sift Engine build does not support `historySubtitleMatches`; upgrade to Sift v2.8.1+ or run `sift-cli search` without --history-id",
			output.ExitUnsupportedOrParse,
			false,
		), token)
	}

	subMatches := normalizeSubtitleMatches(rawMatches)
	data := HistorySubtitleSearchData{
		Query:           queryText,
		HistoryID:       historyID,
		Count:           len(subMatches),
		SubtitleSearch:  "supported",
		Truncated:       len(subMatches) >= historyDetailSubtitleCap,
		SubtitleMatches: subMatches,
	}
	if asJSON {
		_ = output.WriteSuccessJSON(a.Stdout, data, nil, token)
		return output.ExitOK
	}

	_, _ = fmt.Fprintf(a.Stdout, "Subtitle search in #%d for %q: %d cue(s)\n", data.HistoryID, data.Query, data.Count)
	for _, sm := range data.SubtitleMatches {
		_, _ = fmt.Fprintf(a.Stdout, "  [%s | %d-%dms] (exists=%v) %s\n", sm.Timecode, sm.StartMS, sm.EndMS, sm.FileExists, sm.Text)
	}
	return output.ExitOK
}

func normalizeSubtitleMatches(raw []engine.SubtitleMatch) []SearchSubtitleMatch {
	subMatches := make([]SearchSubtitleMatch, 0, len(raw))
	for _, sm := range raw {
		subExists := false
		if sm.Filepath != "" {
			if st, err := os.Stat(sm.Filepath); err == nil && !st.IsDir() {
				subExists = true
			}
		}
		subMatches = append(subMatches, SearchSubtitleMatch{
			Text:       sm.Text,
			StartSec:   sm.StartSec,
			StartMS:    sm.StartMS,
			EndMS:      sm.EndMS,
			Timecode:   sm.Timecode,
			Lang:       sm.Lang,
			Filepath:   sm.Filepath,
			FileExists: subExists,
		})
	}
	return subMatches
}

// detectSubtitleSearchCapability prefers the engine's explicit `capabilities` RPC when available,
// falling back to `historyFacets.byContentType` on older 2.7.0 builds.
func detectSubtitleSearchCapability(ctx context.Context, client *engine.Client) (string, []output.Warning) {
	if caps, ok, err := client.Capabilities(ctx); err == nil && ok {
		if caps.SubtitleSearch {
			return "supported", nil
		}
		return "unsupported", []output.Warning{{
			Code:    "SUBTITLE_SEARCH_UNSUPPORTED",
			Message: "connected Sift Engine reports subtitle search is unsupported; results only reflect title/metadata matching",
		}}
	}
	facets, err := client.HistoryFacets(ctx, false)
	if err != nil {
		return "unsupported", []output.Warning{{
			Code:    "SUBTITLE_SEARCH_UNSUPPORTED",
			Message: "unable to verify subtitle search support on this Sift Engine build",
		}}
	}
	if facets.Total == 0 {
		return "unknown", nil
	}
	if len(facets.ByContentType) > 0 {
		return "supported", nil
	}
	return "unsupported", []output.Warning{{
		Code:    "SUBTITLE_SEARCH_UNSUPPORTED",
		Message: "connected Sift Engine build does not appear to support subtitle cue search; results only reflect title/metadata matching",
	}}
}

const searchUsage = `Usage: sift-cli search [flags] <TEXT>

Search the local Sift library by title, uploader, platform, and indexed
subtitle cues (returning startMs/endMs timecodes and file existence).

Flags:
  --json                   Output a single structured JSON object
  --history-id <id>        Fetch up to 100 matching subtitle cues for one library record (Sift v2.8.1+)
  --all-subtitles          Expand 5-cue library matches up to 100 cues per item (Sift v2.8.1+)
  --limit <int>            Maximum results to return (1-500, default: 20)
  --content-type <type>    Filter by content type: all, video, audio, gallery
  --source <key>           Filter by source key (e.g. youtube, bilibili, generic)
  --port <int>             Override local loopback port (default: 8787)
  --config <path>          Path to config JSON file
  --timeout <dur>          RPC timeout (default: 15s)
  -h, --help               Show this help
`
