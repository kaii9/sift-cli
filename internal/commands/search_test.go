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
