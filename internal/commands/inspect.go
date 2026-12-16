package commands

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

// InspectedLink is a single classified link inside InspectData.
type InspectedLink struct {
	URL          string `json:"url"`
	SourceType   string `json:"sourceType"` // video_page | direct_file | cloud_drive | telegram | magnet
	AcceptedInV1 bool   `json:"acceptedInV1"`
	Reason       string `json:"reason,omitempty"`
}

// InspectCounts summarizes link counts by category.
type InspectCounts struct {
	VideoPage  int `json:"videoPage"`
	DirectFile int `json:"directFile"`
	CloudDrive int `json:"cloudDrive"`
	Telegram   int `json:"telegram"`
	Magnet     int `json:"magnet"`
}

// InspectData is the structured JSON payload for `sift-cli inspect --json <URL>`.
type InspectData struct {
	Input              string          `json:"input"`
	SourceType         string          `json:"sourceType"`
	AcceptedInV1       bool            `json:"acceptedInV1"`
	Reason             string          `json:"reason,omitempty"`
	ClassificationOnly bool            `json:"classificationOnly"`
	Note               string          `json:"note"`
	TotalCount         int             `json:"totalCount"`
	Counts             InspectCounts   `json:"counts"`
	Links              []InspectedLink `json:"links"`
}

func (a *App) runInspect(ctx context.Context, rawArgs []string) int {
	parsed, perr := parseCommandArgs(rawArgs, nil)
	if perr != nil {
		return a.fail(detectJSONIntent(rawArgs), perr)
	}
	if parsed.Global.Help {
		_, _ = io.WriteString(a.Stdout, inspectUsage)
		return output.ExitOK
	}
	if len(parsed.Positional) == 0 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"inspect requires a URL argument: sift-cli inspect [--json] <URL>",
			output.ExitInvalidArgs,
			false,
		))
	}
	if len(parsed.Positional) > 1 {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			fmt.Sprintf("inspect accepts a single URL or text argument, got %d", len(parsed.Positional)),
			output.ExitInvalidArgs,
			false,
		))
	}

	input := strings.TrimSpace(parsed.Positional[0])
	if input == "" {
		return a.fail(parsed.Global.JSON, output.NewError(
			"INVALID_ARGUMENT",
			"inspect URL argument must not be empty",
			output.ExitInvalidArgs,
			false,
		))
	}

	cfg, cerr := a.loadConfig(parsed.Global)
	if cerr != nil {
		return a.fail(parsed.Global.JSON, cerr)
	}
	client := a.newClient(cfg, parsed.Global.Timeout)

	detected, rerr := client.DetectLinks(ctx, input)
	if rerr != nil {
		return a.fail(parsed.Global.JSON, rerr, cfg.Token)
	}

	data := buildInspectData(input, detected)
	if parsed.Global.JSON {
		_ = output.WriteSuccessJSON(a.Stdout, data, nil, cfg.Token)
		return output.ExitOK
	}

	_, _ = fmt.Fprintf(a.Stdout, "Source type: %s\n", data.SourceType)
	_, _ = fmt.Fprintf(a.Stdout, "Accepted in v1 CLI download: %v\n", data.AcceptedInV1)
	if data.Reason != "" {
		_, _ = fmt.Fprintf(a.Stdout, "Reason: %s\n", data.Reason)
	}
	_, _ = fmt.Fprintf(a.Stdout, "Detected links (%d):\n", data.TotalCount)
	for _, l := range data.Links {
		_, _ = fmt.Fprintf(a.Stdout, "  - [%s] %s\n", l.SourceType, l.URL)
	}
	_, _ = fmt.Fprintf(a.Stdout, "Note: %s\n", data.Note)
	return output.ExitOK
}

func buildInspectData(input string, d engine.DetectedLinks) InspectData {
	links := make([]InspectedLink, 0, d.TotalCount)
	for _, u := range d.VideoURLs {
		links = append(links, InspectedLink{
			URL:          u,
			SourceType:   "video_page",
			AcceptedInV1: true,
		})
	}
	for _, u := range d.DirectURLs {
		links = append(links, InspectedLink{
			URL:          u,
			SourceType:   "direct_file",
			AcceptedInV1: false,
			Reason:       "direct file links are not enqueued by sift-cli v1; use the Sift desktop app",
		})
	}
	for _, u := range d.PanURLs {
		links = append(links, InspectedLink{
			URL:          u,
			SourceType:   "cloud_drive",
			AcceptedInV1: false,
			Reason:       "cloud drive share links require file selection in the Sift desktop app",
		})
	}
	for _, u := range d.TGURLs {
		links = append(links, InspectedLink{
			URL:          u,
			SourceType:   "telegram",
			AcceptedInV1: false,
			Reason:       "Telegram links are not supported by sift-cli v1; use the Sift desktop app",
		})
	}
	for _, u := range d.Magnets {
		links = append(links, InspectedLink{
			URL:          u,
			SourceType:   "magnet",
			AcceptedInV1: false,
			Reason:       "magnet/BitTorrent links are not supported by sift-cli v1; use the Sift desktop app",
		})
	}

	counts := InspectCounts{
		VideoPage:  len(d.VideoURLs),
		DirectFile: len(d.DirectURLs),
		CloudDrive: len(d.PanURLs),
		Telegram:   len(d.TGURLs),
		Magnet:     len(d.Magnets),
	}
	total := counts.VideoPage + counts.DirectFile + counts.CloudDrive + counts.Telegram + counts.Magnet

	sourceType := "none"
	accepted := false
	reason := ""

	activeTypes := make([]string, 0, 5)
	if counts.VideoPage > 0 {
		activeTypes = append(activeTypes, "video_page")
	}
	if counts.DirectFile > 0 {
		activeTypes = append(activeTypes, "direct_file")
	}
	if counts.CloudDrive > 0 {
		activeTypes = append(activeTypes, "cloud_drive")
	}
	if counts.Telegram > 0 {
		activeTypes = append(activeTypes, "telegram")
	}
	if counts.Magnet > 0 {
		activeTypes = append(activeTypes, "magnet")
	}

	switch {
	case total == 0:
		sourceType = "none"
		accepted = false
		reason = "no recognizable URL or magnet link detected"
	case len(activeTypes) > 1:
		sourceType = "mixed"
		accepted = false
		reason = "multiple link types detected; sift-cli v1 download accepts a single video webpage URL"
	case activeTypes[0] == "video_page":
		sourceType = "video_page"
		if total == 1 {
			accepted = true
		} else {
			accepted = false
			reason = "multiple video webpage URLs detected; sift-cli v1 download accepts one URL per invocation"
		}
	default:
		sourceType = activeTypes[0]
		accepted = false
		if len(links) > 0 {
			reason = links[0].Reason
		}
	}

	return InspectData{
		Input:              input,
		SourceType:         sourceType,
		AcceptedInV1:       accepted,
		Reason:             reason,
		ClassificationOnly: true,
		Note:               "Classification only via detectLinks; target webpage was not fetched, available qualities were not probed, and no download was queued.",
		TotalCount:         total,
		Counts:             counts,
		Links:              links,
	}
}

const inspectUsage = `Usage: sift-cli inspect [flags] <URL>

Classify a URL using Sift Engine's detectLinks without fetching the target
webpage or queuing any download (even for direct file URLs).

Flags:
  --json             Output a single structured JSON object
  --port <int>       Override local loopback port (default: 8787)
  --config <path>    Path to config JSON file
  --timeout <dur>    RPC timeout (default: 15s)
  -h, --help         Show this help
`
