package engine

import (
	"context"
	"strings"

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

// EngineSettings exposes non-sensitive runtime settings from Sift Engine (such as v2.8.0 global
// speed limit and v2.8.1 custom naming/subfolder rules), strictly discarding all secrets and host paths.
type EngineSettings struct {
	MaxConcurrent    int    `json:"maxConcurrent"`
	SpeedLimitKBPS   int    `json:"speedLimitKbps"`
	FilenameTemplate string `json:"filenameTemplate,omitempty"`
	CustomFilename   string `json:"customFilename,omitempty"`
	Subfolder        string `json:"subfolder,omitempty"`
	CustomSubfolder  string `json:"customSubfolder,omitempty"`
}

// CloudProviderState exposes non-PII readiness booleans for a cloud sync target.
type CloudProviderState struct {
	Available bool `json:"available"`
	Connected bool `json:"connected,omitempty"`
	Ready     bool `json:"ready"`
}

// CloudJob mirrors non-sensitive upload job fields returned by Sift v2.8.2's CloudSyncService.
type CloudJob struct {
	ID         int64    `json:"id"`
	Provider   string   `json:"provider"`
	Title      string   `json:"title"`
	Path       string   `json:"path"`
	Folder     []string `json:"folder,omitempty"`
	IsDir      bool     `json:"isDir,omitempty"`
	Status     string   `json:"status"` // queued | running | done | failed | canceled
	Progress   float64  `json:"progress"`
	Done       int64    `json:"done"`
	Size       int64    `json:"size"`
	Speed      float64  `json:"speed"`
	Error      string   `json:"error,omitempty"`
	Link       string   `json:"link,omitempty"`
	RemotePath string   `json:"remotePath,omitempty"`
}

// CloudStatus holds sanitized multi-target cloud sync status returned by `cloudStatus` RPC (v2.8.2+).
// Personal identifiers (emails, nicknames, UIDs) and host rclone binary/config paths are strictly omitted.
type CloudStatus struct {
	Enabled           bool                          `json:"enabled"`
	KeepLocal         bool                          `json:"keepLocal"`
	ActiveProvider    string                        `json:"activeProvider,omitempty"`
	SelectedProviders []string                      `json:"selectedProviders"`
	ReadyProviders    []string                      `json:"readyProviders"`
	Ready             bool                          `json:"ready"`
	SupportsDir       bool                          `json:"supportsDir"`
	Providers         map[string]CloudProviderState `json:"providers"`
	Jobs              []CloudJob                    `json:"jobs"`
}

// CloudUploadRequest defines parameters sent to Sift v2.8.2's `cloudUpload` RPC.
type CloudUploadRequest struct {
	Path       string   `json:"path,omitempty"`
	PackageDir string   `json:"packageDir,omitempty"`
	Title      string   `json:"title,omitempty"`
	Platform   string   `json:"platform,omitempty"`
	Providers  []string `json:"providers,omitempty"`
	KeepLocal  bool     `json:"keepLocal"`
}

// CloudUploadResult holds the job IDs created by `cloudUpload`.
type CloudUploadResult struct {
	JobID  int64      `json:"jobId"`
	JobIDs []int64    `json:"jobIds"`
	Count  int        `json:"count"`
	Jobs   []CloudJob `json:"jobs"`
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

// SafeSettings queries `settingsGet` and extracts ONLY non-sensitive concurrency, global speed-limit,
// and v2.8.1 naming/subfolder rule fields, strictly discarding proxy/cookie/API-key/rclone secrets.
func (c *Client) SafeSettings(ctx context.Context) (EngineSettings, bool, *output.CLIError) {
	var raw struct {
		MaxConcurrent    int    `json:"max_concurrent"`
		SpeedLimitKBPS   int    `json:"speed_limit_kbps"`
		FilenameTemplate string `json:"filename_template"`
		CustomFilename   string `json:"custom_filename"`
		Subfolder        string `json:"subfolder"`
		CustomSubfolder  string `json:"custom_subfolder"`
	}
	if err := c.CallRPC(ctx, "settingsGet", map[string]any{}, &raw); err != nil {
		if err.Code == "ENGINE_ERROR" {
			return EngineSettings{}, false, nil
		}
		return EngineSettings{}, false, err
	}
	if raw.MaxConcurrent <= 0 && raw.SpeedLimitKBPS <= 0 && raw.FilenameTemplate == "" && raw.Subfolder == "" {
		return EngineSettings{}, false, nil
	}
	if raw.SpeedLimitKBPS < 0 {
		raw.SpeedLimitKBPS = 0
	}
	res := EngineSettings{
		MaxConcurrent:    raw.MaxConcurrent,
		SpeedLimitKBPS:   raw.SpeedLimitKBPS,
		FilenameTemplate: raw.FilenameTemplate,
		Subfolder:        raw.Subfolder,
	}
	if raw.FilenameTemplate == "custom" {
		res.CustomFilename = raw.CustomFilename
	}
	if raw.Subfolder == "custom" {
		res.CustomSubfolder = raw.CustomSubfolder
	}
	return res, true, nil
}

// CloudStatus queries Sift v2.8.2's `cloudStatus` RPC and returns strictly sanitized readiness and
// job data (omitting emails, nicknames, UIDs, remote lists, and local rclone binary/config paths).
// Returns (zero, false, nil) on older engines that do not implement `cloudStatus`.
func (c *Client) CloudStatus(ctx context.Context) (CloudStatus, bool, *output.CLIError) {
	var raw struct {
		Enabled           bool       `json:"enabled"`
		KeepLocal         bool       `json:"keepLocal"`
		ActiveProvider    string     `json:"activeProvider"`
		SelectedProviders []string   `json:"selectedProviders"`
		ReadyProviders    []string   `json:"readyProviders"`
		Ready             bool       `json:"ready"`
		SupportsDir       bool       `json:"supportsDir"`
		Jobs              []CloudJob `json:"jobs"`
		GDrive            *struct {
			Available bool `json:"available"`
			Connected bool `json:"connected"`
		} `json:"gdrive"`
		Quark *struct {
			Available bool `json:"available"`
			Connected bool `json:"connected"`
		} `json:"quark"`
		Rclone *struct {
			Available bool `json:"available"`
			Ready     bool `json:"ready"`
		} `json:"rclone"`
	}
	if err := c.CallRPC(ctx, "cloudStatus", map[string]any{}, &raw); err != nil {
		if err.Code == "ENGINE_ERROR" {
			return CloudStatus{}, false, nil
		}
		return CloudStatus{}, false, err
	}
	if raw.ActiveProvider == "" && raw.SelectedProviders == nil && raw.GDrive == nil && raw.Quark == nil && raw.Rclone == nil {
		return CloudStatus{}, false, nil
	}

	selected := filterCanonicalCloudProviders(raw.SelectedProviders)
	readyList := filterCanonicalCloudProviders(raw.ReadyProviders)
	providers := make(map[string]CloudProviderState, 3)
	if raw.GDrive != nil {
		providers["gdrive"] = CloudProviderState{
			Available: raw.GDrive.Available,
			Connected: raw.GDrive.Connected,
			Ready:     raw.GDrive.Available && raw.GDrive.Connected,
		}
	}
	if raw.Quark != nil {
		providers["quark"] = CloudProviderState{
			Available: raw.Quark.Available,
			Connected: raw.Quark.Connected,
			Ready:     raw.Quark.Available && raw.Quark.Connected,
		}
	}
	if raw.Rclone != nil {
		providers["rclone"] = CloudProviderState{
			Available: raw.Rclone.Available,
			Ready:     raw.Rclone.Ready,
		}
	}
	jobs := raw.Jobs
	if jobs == nil {
		jobs = []CloudJob{}
	}
	active := ""
	if isCanonicalCloudProvider(raw.ActiveProvider) {
		active = raw.ActiveProvider
	}
	return CloudStatus{
		Enabled:           raw.Enabled,
		KeepLocal:         raw.KeepLocal,
		ActiveProvider:    active,
		SelectedProviders: selected,
		ReadyProviders:    readyList,
		Ready:             raw.Ready,
		SupportsDir:       raw.SupportsDir,
		Providers:         providers,
		Jobs:              jobs,
	}, true, nil
}

func isCanonicalCloudProvider(id string) bool {
	switch id {
	case "gdrive", "quark", "rclone":
		return true
	default:
		return false
	}
}

func filterCanonicalCloudProviders(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, id := range in {
		if isCanonicalCloudProvider(id) && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// CloudUpload submits a managed local file or package directory to Sift v2.8.2's `cloudUpload` RPC
// without automatic retries (transport failure -> SUBMISSION_UNKNOWN).
func (c *Client) CloudUpload(ctx context.Context, req CloudUploadRequest) (CloudUploadResult, *output.CLIError) {
	var res CloudUploadResult
	if err := c.CallSubmitRPC(ctx, "cloudUpload", req, &res); err != nil {
		if err.Code == "SUBMISSION_UNKNOWN" {
			reason, _ := err.Details["reason"].(string)
			reason = strings.ReplaceAll(reason, "download submission", "cloud upload submission")
			reason = strings.ReplaceAll(reason, "download request", "cloud upload request")
			if strings.TrimSpace(reason) == "" {
				reason = "connection interrupted or timed out after sending cloud upload request"
			}
			return CloudUploadResult{}, output.NewError(
				"SUBMISSION_UNKNOWN",
				"云端上传提交结果未知，请核对已有上传任务（运行 sift-cli cloud status --json）",
				output.ExitSubmissionOrTaskError,
				false,
			).WithDetails(map[string]any{
				"reason": reason,
				"action": "Run `sift-cli cloud status --json` before deciding whether to retry.",
			})
		}
		return CloudUploadResult{}, err
	}
	if res.JobIDs == nil {
		res.JobIDs = []int64{}
	}
	if res.Jobs == nil {
		res.Jobs = []CloudJob{}
	}
	return res, nil
}

// HistorySubtitleMatches queries Sift v2.8.1's `historySubtitleMatches` RPC for up to 100 matching
// subtitle cues within a single library recording. Returns (nil, false, nil) on older engines.
func (c *Client) HistorySubtitleMatches(ctx context.Context, id int64, search string) ([]SubtitleMatch, bool, *output.CLIError) {
	var res []SubtitleMatch
	if err := c.CallRPC(ctx, "historySubtitleMatches", map[string]any{
		"id":     id,
		"search": search,
	}, &res); err != nil {
		if err.Code == "ENGINE_ERROR" {
			return nil, false, nil
		}
		return nil, false, err
	}
	if res == nil {
		res = []SubtitleMatch{}
	}
	return res, true, nil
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
