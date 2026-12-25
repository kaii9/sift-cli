package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

func TestSearchSubtitleMatchesAndMissingFileHandling(t *testing.T) {
	dir := t.TempDir()
	fullVideo := filepath.Join(dir, "full.mp4")
	fullSRT := filepath.Join(dir, "full.en.srt")
	clipVideo := filepath.Join(dir, "clip.mp4")
	clipSRT := filepath.Join(dir, "clip.en.srt")
	deletedVideo := filepath.Join(dir, "gone.mp4")

	for _, p := range []string{fullVideo, fullSRT, clipVideo, clipSRT} {
		if err := os.WriteFile(p, []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rows := []map[string]any{
		{
			"id":          1,
			"title":       "Sift Workshop",
			"platform":    "网页",
			"contentType": "video",
			"quality":     "360P",
			"url":         "http://127.0.0.1:18080/lesson.html",
			"filepath":    fullVideo,
			"exists":      true,
			"thumbData":   "data:image/jpeg;base64,HUGEBLOBSHOULDNOTBEINOUTPUT",
			"subtitleMatches": []engine.SubtitleMatch{
				{Text: "Shutter priority", StartSec: 6, StartMS: 6000, EndMS: 11000, Timecode: "00:06", Lang: "en", Filepath: fullSRT},
			},
		},
		{
			"id":          2,
			"title":       "Sift Workshop",
			"platform":    "网页",
			"contentType": "video",
			"quality":     "360P [片段 0m06s-0m10s]",
			"url":         "http://127.0.0.1:18080/lesson.html",
			"filepath":    clipVideo,
			"exists":      true,
			"subtitleMatches": []engine.SubtitleMatch{
				{Text: "Shutter priority", StartSec: 0, StartMS: 0, EndMS: 4000, Timecode: "00:00", Lang: "en", Filepath: clipSRT},
			},
		},
		{
			"id":          3,
			"title":       "Moved Video",
			"platform":    "网页",
			"contentType": "video",
			"filepath":    deletedVideo,
			"exists":      true, // even if stale, CLI checks disk
		},
	}
	raw, _ := json.Marshal(map[string]any{"result": rows})

	var out, errBuf bytes.Buffer
	app := &App{
		Stdout:    &out,
		Stderr:    &errBuf,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-search", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			return jsonResp(http.StatusOK, string(raw)), nil
		}),
	}

	if code := app.Run(context.Background(), []string{"search", "--json", "Shutter priority"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out.String())
	}
	if strings.Contains(out.String(), "HUGEBLOBSHOULDNOTBEINOUTPUT") {
		t.Fatalf("thumbData must be stripped from search output")
	}

	var env struct {
		Ok   bool       `json:"ok"`
		Data SearchData `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if !env.Ok || env.Data.Count != 3 || env.Data.SubtitleSearch != "supported" {
		t.Fatalf("unexpected search envelope: %+v", env)
	}
	if env.Data.Items[0].SubtitleMatches[0].StartMS != 6000 || env.Data.Items[0].SubtitleMatches[0].EndMS != 11000 {
		t.Fatalf("unexpected full video match: %+v", env.Data.Items[0])
	}
	if env.Data.Items[1].SubtitleMatches[0].StartMS != 0 || env.Data.Items[1].SubtitleMatches[0].EndMS != 4000 {
		t.Fatalf("unexpected clip match: %+v", env.Data.Items[1])
	}
	if env.Data.Items[2].FileExists {
		t.Fatalf("missing file must NOT be reported as fileExists=true")
	}
}

func TestSearchDistinguishesZeroHitsVsUnsupportedEngine(t *testing.T) {
	runCase := func(capsResp, facetsResp string) (SearchData, []output.Warning) {
		var out, errBuf bytes.Buffer
		app := &App{
			Stdout:    &out,
			Stderr:    &errBuf,
			LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-s", "SIFT_PORT": "18787"}),
			Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
				var req struct {
					Method string `json:"method"`
				}
				b, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(b, &req)
				switch req.Method {
				case "historyList":
					return jsonResp(http.StatusOK, `{"result":[]}`), nil
				case "capabilities":
					return jsonResp(http.StatusOK, capsResp), nil
				case "historyFacets":
					return jsonResp(http.StatusOK, facetsResp), nil
				default:
					t.Fatalf("unexpected RPC method %q", req.Method)
					return nil, nil
				}
			}),
		}
		if code := app.Run(context.Background(), []string{"search", "--json", "NonExistentPhrase"}); code != output.ExitOK {
			t.Fatalf("expected exit 0, got %d (%s)", code, out.String())
		}
		var env struct {
			Ok       bool             `json:"ok"`
			Data     SearchData       `json:"data"`
			Warnings []output.Warning `json:"warnings"`
		}
		_ = json.Unmarshal(out.Bytes(), &env)
		return env.Data, env.Warnings
	}

	unknownMethod := `{"error":"未知的方法：capabilities"}`

	// 1. Capable engine via fallback (no capabilities RPC, has byContentType) -> genuine zero hit
	d1, w1 := runCase(unknownMethod, `{"result":{"total":2,"byCategory":{"all":2,"video":2},"byContentType":{"video":2}}}`)
	if d1.SubtitleSearch != "supported" || d1.Count != 0 || len(w1) != 0 {
		t.Fatalf("expected supported zero hit, got data=%+v warnings=%+v", d1, w1)
	}

	// 2. Older engine (no capabilities RPC, total > 0, no byContentType) -> unsupported + warning
	d2, w2 := runCase(unknownMethod, `{"result":{"total":2,"byCategory":{"all":2,"video":2}}}`)
	if d2.SubtitleSearch != "unsupported" || len(w2) != 1 || w2[0].Code != "SUBTITLE_SEARCH_UNSUPPORTED" {
		t.Fatalf("expected unsupported warning, got data=%+v warnings=%+v", d2, w2)
	}

	// 3. Empty library on older engine without capabilities RPC -> unknown, no false unsupported warning
	d3, w3 := runCase(unknownMethod, `{"result":{"total":0,"byCategory":{"all":0}}}`)
	if d3.SubtitleSearch != "unknown" || len(w3) != 0 {
		t.Fatalf("expected unknown on empty library, got data=%+v warnings=%+v", d3, w3)
	}

	// 4. New engine with explicit capabilities RPC -> supported even when library is empty!
	d4, w4 := runCase(`{"result":{"engineVersion":"2.7.0","httpRpc":true,"sse":true,"subtitleSearch":true}}`, `{"result":{"total":0}}`)
	if d4.SubtitleSearch != "supported" || len(w4) != 0 {
		t.Fatalf("expected supported via capabilities RPC on empty library, got data=%+v warnings=%+v", d4, w4)
	}
}

func TestSearchHistoryIDAndAllSubtitlesExpansion(t *testing.T) {
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "talk.mp4")
	srtPath := filepath.Join(dir, "talk.en.srt")
	_ = os.WriteFile(videoPath, []byte("mp4"), 0o644)
	_ = os.WriteFile(srtPath, []byte("srt"), 0o644)

	fiveCues := []engine.SubtitleMatch{
		{Text: "cue 1", StartSec: 1, StartMS: 1000, EndMS: 2000, Timecode: "00:01", Lang: "en", Filepath: srtPath},
		{Text: "cue 2", StartSec: 2, StartMS: 2000, EndMS: 3000, Timecode: "00:02", Lang: "en", Filepath: srtPath},
		{Text: "cue 3", StartSec: 3, StartMS: 3000, EndMS: 4000, Timecode: "00:03", Lang: "en", Filepath: srtPath},
		{Text: "cue 4", StartSec: 4, StartMS: 4000, EndMS: 5000, Timecode: "00:04", Lang: "en", Filepath: srtPath},
		{Text: "cue 5", StartSec: 5, StartMS: 5000, EndMS: 6000, Timecode: "00:05", Lang: "en", Filepath: srtPath},
	}
	sevenCues := append(append([]engine.SubtitleMatch{}, fiveCues...),
		engine.SubtitleMatch{Text: "cue 6", StartSec: 6, StartMS: 6000, EndMS: 7000, Timecode: "00:06", Lang: "en", Filepath: srtPath},
		engine.SubtitleMatch{Text: "cue 7", StartSec: 7, StartMS: 7000, EndMS: 8000, Timecode: "00:07", Lang: "en", Filepath: srtPath},
	)

	makeApp := func(supportDetail bool) (*App, *bytes.Buffer) {
		var out, errBuf bytes.Buffer
		return &App{
			Stdout:    &out,
			Stderr:    &errBuf,
			LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-s281", "SIFT_PORT": "18787"}),
			Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				var req struct {
					Method string `json:"method"`
				}
				_ = json.Unmarshal(b, &req)
				switch req.Method {
				case "historyList":
					raw, _ := json.Marshal(map[string]any{"result": []map[string]any{{
						"id":              42,
						"title":           "Long Talk",
						"platform":        "YouTube",
						"contentType":     "video",
						"filepath":        videoPath,
						"exists":          true,
						"subtitleMatches": fiveCues,
					}}})
					return jsonResp(http.StatusOK, string(raw)), nil
				case "historySubtitleMatches":
					if !supportDetail {
						return jsonResp(http.StatusOK, `{"error":"未知的方法：historySubtitleMatches"}`), nil
					}
					raw, _ := json.Marshal(map[string]any{"result": sevenCues})
					return jsonResp(http.StatusOK, string(raw)), nil
				default:
					return jsonResp(http.StatusOK, `{"error":"unknown method"}`), nil
				}
			}),
		}, &out
	}

	// 1. Default search marks 5-cue hit as truncated
	app1, out1 := makeApp(true)
	if code := app1.Run(context.Background(), []string{"search", "--json", "cue"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out1.String())
	}
	var env1 struct {
		Ok   bool       `json:"ok"`
		Data SearchData `json:"data"`
	}
	_ = json.Unmarshal(out1.Bytes(), &env1)
	if !env1.Ok || len(env1.Data.Items) != 1 || len(env1.Data.Items[0].SubtitleMatches) != 5 || !env1.Data.Items[0].SubtitleMatchesTruncated {
		t.Fatalf("expected 5-cue truncated hit, got %+v", env1.Data)
	}

	// 2. --all-subtitles expands to all 7 cues and clears truncated flag
	app2, out2 := makeApp(true)
	if code := app2.Run(context.Background(), []string{"search", "--json", "--all-subtitles", "cue"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 for --all-subtitles, got %d (%s)", code, out2.String())
	}
	var env2 struct {
		Ok       bool             `json:"ok"`
		Data     SearchData       `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out2.Bytes(), &env2)
	if !env2.Ok || len(env2.Data.Items[0].SubtitleMatches) != 7 || env2.Data.Items[0].SubtitleMatchesTruncated || len(env2.Warnings) != 0 {
		t.Fatalf("expected 7 expanded cues without truncation, got data=%+v warnings=%+v", env2.Data, env2.Warnings)
	}

	// 3. --all-subtitles on older engine preserves 5 cues with SUBTITLE_EXPAND_UNSUPPORTED warning
	app3, out3 := makeApp(false)
	if code := app3.Run(context.Background(), []string{"search", "--json", "--all-subtitles", "cue"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 fallback, got %d (%s)", code, out3.String())
	}
	var env3 struct {
		Ok       bool             `json:"ok"`
		Data     SearchData       `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out3.Bytes(), &env3)
	if !env3.Ok || len(env3.Data.Items[0].SubtitleMatches) != 5 || len(env3.Warnings) != 1 || env3.Warnings[0].Code != "SUBTITLE_EXPAND_UNSUPPORTED" {
		t.Fatalf("expected fallback warning, got data=%+v warnings=%+v", env3.Data, env3.Warnings)
	}

	// 4. --history-id 42 fetches all 7 cues directly
	app4, out4 := makeApp(true)
	if code := app4.Run(context.Background(), []string{"search", "--json", "--history-id", "42", "cue"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 for --history-id, got %d (%s)", code, out4.String())
	}
	var env4 struct {
		Ok   bool                      `json:"ok"`
		Data HistorySubtitleSearchData `json:"data"`
	}
	_ = json.Unmarshal(out4.Bytes(), &env4)
	if !env4.Ok || env4.Data.HistoryID != 42 || env4.Data.Count != 7 || env4.Data.Truncated || !env4.Data.SubtitleMatches[6].FileExists {
		t.Fatalf("unexpected --history-id payload: %+v", env4.Data)
	}

	// 5. --history-id on older engine returns SUBTITLE_DETAIL_UNSUPPORTED (exit 4)
	app5, out5 := makeApp(false)
	if code := app5.Run(context.Background(), []string{"search", "--json", "--history-id", "42", "cue"}); code != output.ExitUnsupportedOrParse {
		t.Fatalf("expected exit 4 on older engine, got %d (%s)", code, out5.String())
	}
	var errEnv output.Envelope
	_ = json.Unmarshal(out5.Bytes(), &errEnv)
	if errEnv.Error == nil || errEnv.Error.Code != "SUBTITLE_DETAIL_UNSUPPORTED" {
		t.Fatalf("expected SUBTITLE_DETAIL_UNSUPPORTED, got %+v", errEnv)
	}

	// 6. Reject invalid --history-id or combining with --limit (exit 2)
	app6, out6 := makeApp(true)
	if code := app6.Run(context.Background(), []string{"search", "--json", "--history-id", "42", "--limit", "5", "cue"}); code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for conflicting flags, got %d (%s)", code, out6.String())
	}
}
