package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/kaii9/sift-cli/internal/output"
)

func TestInspectVideoPageVsDirectFileNeverEnqueues(t *testing.T) {
	var methods []string
	app := &App{
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-inspect", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			var req struct {
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			body, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(body, &req)
			methods = append(methods, req.Method)
			if req.Method != "detectLinks" {
				t.Fatalf("inspect must ONLY call detectLinks, got %q", req.Method)
			}
			text, _ := req.Params["text"].(string)
			switch text {
			case "http://127.0.0.1:18080/lesson.html":
				return jsonResp(http.StatusOK, `{"result":{"videoUrls":["http://127.0.0.1:18080/lesson.html"],"directUrls":[],"panUrls":[],"tgUrls":[],"magnets":[],"totalCount":1}}`), nil
			case "http://127.0.0.1:18080/Workshop.mp4":
				return jsonResp(http.StatusOK, `{"result":{"videoUrls":[],"directUrls":["http://127.0.0.1:18080/Workshop.mp4"],"panUrls":[],"tgUrls":[],"magnets":[],"hasDirect":true,"totalCount":1}}`), nil
			default:
				return jsonResp(http.StatusOK, `{"result":{"videoUrls":[],"directUrls":[],"panUrls":["https://pan.baidu.com/s/1abc"],"tgUrls":[],"magnets":["magnet:?xt=urn:btih:1234"],"hasPan":true,"totalCount":2}}`), nil
			}
		}),
	}

	// 1. Video webpage
	var out1, err1 bytes.Buffer
	app.Stdout, app.Stderr = &out1, &err1
	code := app.Run(context.Background(), []string{"inspect", "--json", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out1.String())
	}
	var env1 struct {
		Ok   bool        `json:"ok"`
		Data InspectData `json:"data"`
	}
	if err := json.Unmarshal(out1.Bytes(), &env1); err != nil {
		t.Fatalf("decode inspect1: %v", err)
	}
	if !env1.Ok || env1.Data.SourceType != "video_page" || !env1.Data.AcceptedInV1 || !env1.Data.ClassificationOnly {
		t.Fatalf("unexpected inspect video_page data: %+v", env1)
	}

	// 2. Direct MP4 URL (with --json after positional URL)
	var out2, err2 bytes.Buffer
	app.Stdout, app.Stderr = &out2, &err2
	code = app.Run(context.Background(), []string{"inspect", "http://127.0.0.1:18080/Workshop.mp4", "--json"})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out2.String())
	}
	var env2 struct {
		Ok   bool        `json:"ok"`
		Data InspectData `json:"data"`
	}
	if err := json.Unmarshal(out2.Bytes(), &env2); err != nil {
		t.Fatalf("decode inspect2: %v", err)
	}
	if !env2.Ok || env2.Data.SourceType != "direct_file" || env2.Data.AcceptedInV1 {
		t.Fatalf("unexpected inspect direct_file data: %+v", env2)
	}

	// 3. Mixed unsupported sources
	var out3, err3 bytes.Buffer
	app.Stdout, app.Stderr = &out3, &err3
	code = app.Run(context.Background(), []string{"inspect", "--json", "https://pan.baidu.com/s/1abc magnet:?xt=urn:btih:1234"})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d", code)
	}
	var env3 struct {
		Ok   bool        `json:"ok"`
		Data InspectData `json:"data"`
	}
	_ = json.Unmarshal(out3.Bytes(), &env3)
	if env3.Data.SourceType != "mixed" || env3.Data.AcceptedInV1 || env3.Data.TotalCount != 2 {
		t.Fatalf("unexpected mixed inspect data: %+v", env3)
	}

	if len(methods) != 3 {
		t.Fatalf("expected 3 detectLinks calls, got %v", methods)
	}
}

func TestInspectProbeReadOnlyAndOlderEngineRejection(t *testing.T) {
	// 1. Older engine without capabilities -> PROBE_UNSUPPORTED (exit 4)
	var outOld, errOld bytes.Buffer
	appOld := &App{
		Stdout:    &outOld,
		Stderr:    &errOld,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-p", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			var req struct {
				Method string `json:"method"`
			}
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &req)
			switch req.Method {
			case "detectLinks":
				return jsonResp(http.StatusOK, `{"result":{"videoUrls":["http://127.0.0.1:18080/lesson.html"],"totalCount":1}}`), nil
			case "capabilities":
				return jsonResp(http.StatusOK, `{"error":"未知的方法：capabilities"}`), nil
			default:
				t.Fatalf("probe must NOT call %q when readOnlyParse is unsupported", req.Method)
				return nil, nil
			}
		}),
	}
	code := appOld.Run(context.Background(), []string{"inspect", "--probe", "--json", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitUnsupportedOrParse {
		t.Fatalf("expected exit 4 PROBE_UNSUPPORTED, got %d (%s)", code, outOld.String())
	}
	var envOld output.Envelope
	_ = json.Unmarshal(outOld.Bytes(), &envOld)
	if envOld.Error == nil || envOld.Error.Code != "PROBE_UNSUPPORTED" {
		t.Fatalf("expected PROBE_UNSUPPORTED, got %+v", envOld)
	}

	// 2. New engine with readOnlyParse=true -> returns options & duration cleanly
	broker := &sseMockBroker{videoToEmit: sampleParsedVideo()}
	var outNew, errNew bytes.Buffer
	appNew := &App{
		Stdout:    &outNew,
		Stderr:    &errNew,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-p", "SIFT_PORT": "18787"}),
		Transport: broker,
	}
	code = appNew.Run(context.Background(), []string{"inspect", "--probe", "--json", "http://127.0.0.1:18080/lesson.html"})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0 for inspect --probe, got %d (%s)", code, outNew.String())
	}
	var envNew struct {
		Ok   bool        `json:"ok"`
		Data InspectData `json:"data"`
	}
	_ = json.Unmarshal(outNew.Bytes(), &envNew)
	if !envNew.Ok || envNew.Data.ClassificationOnly || envNew.Data.Probe == nil || envNew.Data.Probe.Duration != 12.0 || len(envNew.Data.Probe.Options) != 4 {
		t.Fatalf("unexpected probe response: %+v", envNew)
	}
	if broker.dlCalls != 0 {
		t.Fatalf("inspect --probe must NEVER call download")
	}
}
