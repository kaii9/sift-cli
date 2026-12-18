package engine

import (
	"context"

	"github.com/kaii9/sift-cli/internal/output"
)

// DetectedLinks mirrors sift.DetectedLinks returned by the detectLinks RPC.
type DetectedLinks struct {
	VideoURLs  []string `json:"videoUrls"`
	DirectURLs []string `json:"directUrls"`
	PanURLs    []string `json:"panUrls"`
	TGURLs     []string `json:"tgUrls"`
	Magnets    []string `json:"magnets"`
	HasPan     bool     `json:"hasPan"`
	HasTG      bool     `json:"hasTg"`
	HasDirect  bool     `json:"hasDirect"`
	TotalCount int      `json:"totalCount"`
}

// EngineCapabilities mirrors the optional `capabilities` RPC introduced in updated 2.7.0+ builds.
type EngineCapabilities struct {
	EngineVersion        string `json:"engineVersion,omitempty"`
	AppVersion           string `json:"appVersion,omitempty"`
	HTTPRPC              bool   `json:"httpRpc"`
	SSE                  bool   `json:"sse"`
	SubtitleSearch       bool   `json:"subtitleSearch"`
	SectionSubtitleAlign bool   `json:"sectionSubtitleAlign"`
	NativeSectionClip    bool   `json:"nativeSectionClip"`
	ClientRequestID      bool   `json:"clientRequestId"`
	ReadOnlyParse        bool   `json:"readOnlyParse"`
	IsolateParseEvents   bool   `json:"isolateParseEvents"`
	SubtitleStatus       bool   `json:"subtitleStatus"`
}

// EngineSettings exposes non-sensitive runtime settings from Sift Engine (such as v2.8.0 global speed limit).
type EngineSettings struct {
	MaxConcurrent  int `json:"maxConcurrent"`
	SpeedLimitKBPS int `json:"speedLimitKbps"`
}

// QualityOption mirrors sift.QualityOption returned inside parseResult.
type QualityOption struct {
	Index           int    `json:"index"`
	Label           string `json:"label"`
	Tag             string `json:"tag"`
	Format          string `json:"format"`
	Kind            string `json:"kind"` // video | audio | gallery
	Res             int    `json:"res"`
	ResolutionKnown *bool  `json:"resolutionKnown,omitempty"`
	Size            int64  `json:"size"`
	SizeText        string `json:"sizeText"`
	Convert         string `json:"convert"`
	AudioCodec      string `json:"audioCodec,omitempty"`
	AudioLanguage   string `json:"audioLanguage,omitempty"`
}

// ParsedVideo mirrors sift.ParsedVideo returned inside SSE parseResult.
type ParsedVideo struct {
	VideoID          string          `json:"videoId"`
	URL              string          `json:"url"`
	WebpageURL       string          `json:"webpageUrl"`
	Title            string          `json:"title"`
	Platform         string          `json:"platform"`
	Duration         float64         `json:"duration"`
	Uploader         string          `json:"uploader"`
	ContentType      string          `json:"contentType"`
	Locked           string          `json:"locked"`
	IsGallery        bool            `json:"isGallery"`
	GalleryCount     int             `json:"galleryCount"`
	HasDanmaku       bool            `json:"hasDanmaku"`
	HasSubs          bool            `json:"hasSubs"`
	SubCount         int             `json:"subCount"`
	CommentSupported bool            `json:"commentSupported"`
	Options          []QualityOption `json:"options"`
}

// MediaTask mirrors sift.MediaTask returned by taskList and download RPCs.
type MediaTask struct {
	ID              string    `json:"id"`
	NumericID       int64     `json:"numericId"`
	Engine          string    `json:"engine"`
	Title           string    `json:"title"`
	Platform        string    `json:"platform"`
	Uploader        string    `json:"uploader"`
	URL             string    `json:"url"`
	Quality         string    `json:"quality"`
	OptionLabel     string    `json:"optionLabel"`
	Kind            string    `json:"kind"`
	Status          string    `json:"status"`
	StatusText      string    `json:"statusText"`
	Stage           string    `json:"stage"`
	Progress        float64   `json:"progress"`
	Speed           float64   `json:"speed"`
	ETA             *float64  `json:"eta"`
	Downloaded      int64     `json:"downloaded"`
	Total           int64     `json:"total"`
	Filepath        string    `json:"filepath"`
	OutDir          string    `json:"outDir"`
	PackageDir      string    `json:"packageDir,omitempty"`
	HistoryID       int64     `json:"historyId,omitempty"`
	FileExists      bool      `json:"fileExists"`
	Error           string    `json:"error"`
	NeedsLogin      bool      `json:"needsLogin"`
	SaveCover       bool      `json:"saveCover"`
	SaveSubs        bool      `json:"saveSubs"`
	SaveDanmaku     bool      `json:"saveDanmaku"`
	Section         []float64 `json:"section"`
	Extras          []string  `json:"extras"`
	OwnedFiles      []string  `json:"ownedFiles,omitempty"`
	Rev             int64     `json:"rev"`
	BurnedPath      string    `json:"burnedPath"`
	ClientRequestID string    `json:"clientRequestId,omitempty"`
	SubtitleStatus  string    `json:"subtitleStatus,omitempty"`
	Warnings        []string  `json:"warnings,omitempty"`
}

// SubtitleMatch mirrors sift.SubtitleMatch returned inside HistoryRow.
type SubtitleMatch struct {
	Text     string `json:"text"`
	StartSec int    `json:"startSec"`
	StartMS  int64  `json:"startMs"`
	EndMS    int64  `json:"endMs"`
	Timecode string `json:"timecode"`
	Lang     string `json:"lang,omitempty"`
	Filepath string `json:"filepath,omitempty"`
}

// DuplicatePeer mirrors sift.DuplicatePeer returned inside HistoryRow.
type DuplicatePeer struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Platform    string `json:"platform"`
	SourceKey   string `json:"sourceKey,omitempty"`
	SourceLabel string `json:"sourceLabel,omitempty"`
	Quality     string `json:"quality,omitempty"`
	Filepath    string `json:"filepath,omitempty"`
}

// HistoryRow mirrors sift.HistoryRow returned by historyList.
type HistoryRow struct {
	ID              int64           `json:"id"`
	Title           string          `json:"title"`
	OrigTitle       string          `json:"orig_title,omitempty"`
	Platform        string          `json:"platform"`
	Uploader        string          `json:"uploader"`
	URL             string          `json:"url"`
	Quality         string          `json:"quality,omitempty"`
	Filepath        string          `json:"filepath,omitempty"`
	PackageDir      string          `json:"packageDir,omitempty"`
	Size            int64           `json:"size"`
	TS              float64         `json:"ts"`
	Kind            string          `json:"kind"`
	Count           int             `json:"count"`
	ContentType     string          `json:"contentType"`
	Category        string          `json:"category,omitempty"`
	SourceKey       string          `json:"sourceKey,omitempty"`
	SourceLabel     string          `json:"sourceLabel,omitempty"`
	Exists          bool            `json:"exists"`
	ContentHash     string          `json:"contentHash,omitempty"`
	Duplicates      []DuplicatePeer `json:"duplicates,omitempty"`
	SubtitleMatches []SubtitleMatch `json:"subtitleMatches,omitempty"`
}

// HistoryFacets mirrors sift.HistoryFacets returned by historyFacets.
type HistoryFacets struct {
	Total         int            `json:"total"`
	ByCategory    map[string]int `json:"byCategory"`
	ByContentType map[string]int `json:"byContentType,omitempty"`
}

// HistoryQuery defines parameters sent to historyList.
type HistoryQuery struct {
	Search      string `json:"search"`
	Limit       int    `json:"limit,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Source      string `json:"source,omitempty"`
	ContentType string `json:"contentType,omitempty"`
}

// Capabilities queries the optional `capabilities` RPC. When connected to an older engine build
// that does not implement `capabilities`, returns (zero, false, nil) so callers can fall back gracefully.
func (c *Client) Capabilities(ctx context.Context) (EngineCapabilities, bool, *output.CLIError) {
	var res EngineCapabilities
	if err := c.CallRPC(ctx, "capabilities", map[string]any{}, &res); err != nil {
		if err.Code == "ENGINE_ERROR" {
			return EngineCapabilities{}, false, nil
		}
		return EngineCapabilities{}, false, err
	}
	if res.EngineVersion == "" && !res.HTTPRPC && !res.SSE {
		return EngineCapabilities{}, false, nil
	}
	return res, true, nil
}

// SafeSettings queries `settingsGet` and extracts ONLY non-sensitive integer concurrency and
// global speed-limit fields (introduced in Sift v2.8.0), discarding all proxy/cookie/API-key fields.
func (c *Client) SafeSettings(ctx context.Context) (EngineSettings, bool, *output.CLIError) {
	var raw struct {
		MaxConcurrent  int `json:"max_concurrent"`
		SpeedLimitKBPS int `json:"speed_limit_kbps"`
	}
	if err := c.CallRPC(ctx, "settingsGet", map[string]any{}, &raw); err != nil {
		if err.Code == "ENGINE_ERROR" {
			return EngineSettings{}, false, nil
		}
		return EngineSettings{}, false, err
	}
	if raw.MaxConcurrent <= 0 && raw.SpeedLimitKBPS <= 0 {
		return EngineSettings{}, false, nil
	}
	if raw.SpeedLimitKBPS < 0 {
		raw.SpeedLimitKBPS = 0
	}
	return EngineSettings{
		MaxConcurrent:  raw.MaxConcurrent,
		SpeedLimitKBPS: raw.SpeedLimitKBPS,
	}, true, nil
}

// DetectLinks classifies URLs in text purely locally via engine's detectLinks RPC (no webpage fetch).
func (c *Client) DetectLinks(ctx context.Context, text string) (DetectedLinks, *output.CLIError) {
	var res DetectedLinks
	if err := c.CallRPC(ctx, "detectLinks", map[string]any{"text": text}, &res); err != nil {
		return DetectedLinks{}, err
	}
	return res, nil
}

// TaskList fetches the current media download queue via taskList RPC.
func (c *Client) TaskList(ctx context.Context) ([]MediaTask, *output.CLIError) {
	var res []MediaTask
	if err := c.CallRPC(ctx, "taskList", map[string]any{}, &res); err != nil {
		return nil, err
	}
	if res == nil {
		res = []MediaTask{}
	}
	return res, nil
}

// HistoryList searches downloaded library records via historyList RPC.
func (c *Client) HistoryList(ctx context.Context, q HistoryQuery) ([]HistoryRow, *output.CLIError) {
	var res []HistoryRow
	if err := c.CallRPC(ctx, "historyList", q, &res); err != nil {
		return nil, err
	}
	if res == nil {
		res = []HistoryRow{}
	}
	return res, nil
}

// HistoryFacets fetches library facet counts via historyFacets RPC.
func (c *Client) HistoryFacets(ctx context.Context, isParse bool) (HistoryFacets, *output.CLIError) {
	var res HistoryFacets
	if err := c.CallRPC(ctx, "historyFacets", map[string]any{"isParse": isParse}, &res); err != nil {
		return HistoryFacets{}, err
	}
	return res, nil
}
