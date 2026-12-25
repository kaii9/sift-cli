package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kaii9/sift-cli/internal/engine"
	"github.com/kaii9/sift-cli/internal/output"
)

func TestCloudStatusSanitizationWaitAndUnsupported(t *testing.T) {
	// 1. Full cloud status strips PII and local rclone config paths
	var out1 bytes.Buffer
	app1 := &App{
		Stdout:    &out1,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-cloud", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			return jsonResp(http.StatusOK, `{"result":{"enabled":true,"keepLocal":true,"activeProvider":"quark","selectedProviders":["quark","rclone"],"readyProviders":["quark"],"ready":true,"supportsDir":true,"targetLabel":"Quark / PrivateFolder","gdrive":{"available":true,"connected":true,"email":"user@secret.example"},"quark":{"available":true,"connected":true,"nickname":"SecretNick","uid":"12345678"},"rclone":{"available":true,"ready":false,"binPath":"/usr/local/bin/rclone-secret","customBin":"/opt/rclone","configPath":"/home/user/rclone.conf","remote":"secret-remote","remotes":[{"name":"secret-remote","type":"s3"}]},"jobs":[{"id":9,"provider":"quark","title":"Clip","path":"/tmp/clip.mp4","status":"done","progress":1,"done":1024,"size":1024,"remotePath":"Sift/Clip"}]}}`), nil
		}),
	}
	if code := app1.Run(context.Background(), []string{"cloud", "status", "--json"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out1.String())
	}
	raw := out1.String()
	for _, secret := range []string{"user@secret.example", "SecretNick", "12345678", "rclone-secret", "/home/user/rclone.conf", "secret-remote", "PrivateFolder"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("PII/host config %q leaked in cloud status: %s", secret, raw)
		}
	}
	var env1 struct {
		Ok   bool               `json:"ok"`
		Data engine.CloudStatus `json:"data"`
	}
	if err := json.Unmarshal(out1.Bytes(), &env1); err != nil {
		t.Fatal(err)
	}
	if !env1.Ok || !env1.Data.Ready || !env1.Data.Providers["quark"].Ready || env1.Data.Providers["rclone"].Ready || len(env1.Data.Jobs) != 1 {
		t.Fatalf("unexpected cloud status payload: %+v", env1.Data)
	}

	// 2. --wait --job-id polls until terminal status
	var calls atomic.Int32
	var out2 bytes.Buffer
	app2 := &App{
		Stdout:    &out2,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-cloud", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			n := calls.Add(1)
			status := "running"
			prog := 0.5
			if n >= 2 {
				status = "done"
				prog = 1.0
			}
			body, _ := json.Marshal(map[string]any{
				"result": map[string]any{
					"enabled":           true,
					"keepLocal":         true,
					"activeProvider":    "rclone",
					"selectedProviders": []string{"rclone"},
					"readyProviders":    []string{"rclone"},
					"ready":             true,
					"jobs": []map[string]any{{
						"id":         11,
						"provider":   "rclone",
						"title":      "Demo",
						"status":     status,
						"progress":   prog,
						"remotePath": "Sift/Demo",
					}},
				},
			})
			return jsonResp(http.StatusOK, string(body)), nil
		}),
	}
	if code := app2.Run(context.Background(), []string{"cloud", "status", "--wait", "--job-id", "11", "--poll-interval", "100ms", "--wait-timeout", "5s", "--json"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 for cloud --wait, got %d (%s)", code, out2.String())
	}
	var env2 struct {
		Ok   bool            `json:"ok"`
		Data engine.CloudJob `json:"data"`
	}
	_ = json.Unmarshal(out2.Bytes(), &env2)
	if !env2.Ok || env2.Data.ID != 11 || env2.Data.Status != "done" || calls.Load() < 2 {
		t.Fatalf("expected waited job done after >=2 polls, got calls=%d data=%+v", calls.Load(), env2.Data)
	}

	// 3. --wait timeout returns ok=true with WAIT_TIMEOUT warning
	var out3 bytes.Buffer
	app3 := &App{
		Stdout:    &out3,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-cloud", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			return jsonResp(http.StatusOK, `{"result":{"enabled":true,"keepLocal":true,"activeProvider":"rclone","selectedProviders":["rclone"],"readyProviders":["rclone"],"ready":true,"jobs":[{"id":12,"provider":"rclone","status":"running","progress":0.25}]}}`), nil
		}),
	}
	if code := app3.Run(context.Background(), []string{"cloud", "status", "--wait", "--job-id", "12", "--poll-interval", "100ms", "--wait-timeout", "150ms", "--json"}); code != output.ExitOK {
		t.Fatalf("expected exit 0 on WAIT_TIMEOUT, got %d (%s)", code, out3.String())
	}
	var env3 struct {
		Ok       bool             `json:"ok"`
		Data     engine.CloudJob  `json:"data"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out3.Bytes(), &env3)
	if !env3.Ok || env3.Data.Status != "running" || len(env3.Warnings) != 1 || env3.Warnings[0].Code != "WAIT_TIMEOUT" {
		t.Fatalf("expected WAIT_TIMEOUT warning, got %+v", env3)
	}

	// 4. Older engine without cloudStatus -> CLOUD_UNSUPPORTED (exit 4)
	var out4 bytes.Buffer
	app4 := &App{
		Stdout:    &out4,
		Stderr:    &bytes.Buffer{},
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-cloud", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			return jsonResp(http.StatusOK, `{"error":"未知的方法：cloudStatus"}`), nil
		}),
	}
	if code := app4.Run(context.Background(), []string{"cloud", "status", "--json"}); code != output.ExitUnsupportedOrParse {
		t.Fatalf("expected exit 4 on older engine, got %d (%s)", code, out4.String())
	}
	var errEnv output.Envelope
	_ = json.Unmarshal(out4.Bytes(), &errEnv)
	if errEnv.Error == nil || errEnv.Error.Code != "CLOUD_UNSUPPORTED" {
		t.Fatalf("expected CLOUD_UNSUPPORTED, got %+v", errEnv)
	}
}

func TestCloudUploadByTaskPathSafetyAndSubmissionUnknown(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "[网页-视频] Demo")
	_ = os.MkdirAll(pkgDir, 0o755)
	filePath := filepath.Join(pkgDir, "Demo.mp4")
	_ = os.WriteFile(filePath, []byte("video"), 0o644)

	var lastReq engine.CloudUploadRequest
	var uploadCalls atomic.Int32
	var failUpload bool

	makeApp := func(taskStatus string) (*App, *bytes.Buffer) {
		var out bytes.Buffer
		return &App{
			Stdout:    &out,
			Stderr:    &bytes.Buffer{},
			LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-cloud", "SIFT_PORT": "18787"}),
			Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
				b, _ := io.ReadAll(r.Body)
				var req struct {
					Method string          `json:"method"`
					Params json.RawMessage `json:"params"`
				}
				_ = json.Unmarshal(b, &req)
				switch req.Method {
				case "cloudStatus":
					return jsonResp(http.StatusOK, `{"result":{"enabled":true,"keepLocal":false,"activeProvider":"rclone","selectedProviders":["rclone","quark"],"readyProviders":["rclone","quark"],"ready":true,"supportsDir":true,"gdrive":{"available":false,"connected":false},"quark":{"available":true,"connected":true},"rclone":{"available":true,"ready":true},"jobs":[]}}`), nil
				case "taskList":
					raw, _ := json.Marshal(map[string]any{"result": []engine.MediaTask{{
						ID:         "vid-42",
						Title:      "Demo",
						Platform:   "网页",
						Status:     taskStatus,
						Filepath:   filePath,
						PackageDir: pkgDir,
						FileExists: true,
					}}})
					return jsonResp(http.StatusOK, string(raw)), nil
				case "cloudUpload":
					uploadCalls.Add(1)
					_ = json.Unmarshal(req.Params, &lastReq)
					if failUpload {
						return nil, errors.New("connection reset by peer")
					}
					return jsonResp(http.StatusOK, `{"result":{"jobId":21,"jobIds":[21,22],"count":2,"jobs":[{"id":21,"provider":"rclone","title":"Demo","status":"queued"},{"id":22,"provider":"quark","title":"Demo","status":"queued"}]}}`), nil
				default:
					return jsonResp(http.StatusOK, `{"error":"unknown method"}`), nil
				}
			}),
		}, &out
	}

	// 1. Upload by --task defaults keepLocal=true even when Sift settings had keepLocal=false
	app1, out1 := makeApp("done")
	if code := app1.Run(context.Background(), []string{"cloud", "upload", "--json", "--task", "vid-42", "--provider", "rclone,quark"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out1.String())
	}
	if !lastReq.KeepLocal {
		t.Fatalf("cloud upload MUST default keepLocal=true for safety")
	}
	if lastReq.Path != filePath || lastReq.PackageDir != pkgDir || len(lastReq.Providers) != 2 {
		t.Fatalf("unexpected cloudUpload request: %+v", lastReq)
	}
	var env1 struct {
		Ok   bool            `json:"ok"`
		Data CloudUploadData `json:"data"`
	}
	_ = json.Unmarshal(out1.Bytes(), &env1)
	if !env1.Ok || env1.Data.Count != 2 || !env1.Data.KeepLocal || env1.Data.TaskID != "vid-42" {
		t.Fatalf("unexpected cloud upload payload: %+v", env1.Data)
	}

	// 2. Upload by --path with explicit --keep-local=false emits CLOUD_DELETE_LOCAL_ENABLED warning
	app2, out2 := makeApp("done")
	if code := app2.Run(context.Background(), []string{"cloud", "upload", "--json", "--path", filePath, "--keep-local=false"}); code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, out2.String())
	}
	if lastReq.KeepLocal {
		t.Fatalf("expected keepLocal=false when explicitly requested")
	}
	var env2 struct {
		Ok       bool             `json:"ok"`
		Warnings []output.Warning `json:"warnings"`
	}
	_ = json.Unmarshal(out2.Bytes(), &env2)
	if !env2.Ok || len(env2.Warnings) != 1 || env2.Warnings[0].Code != "CLOUD_DELETE_LOCAL_ENABLED" {
		t.Fatalf("expected CLOUD_DELETE_LOCAL_ENABLED warning, got %+v", env2)
	}

	// 3. Reject uncompleted task (exit 4 TASK_NOT_COMPLETED)
	app3, out3 := makeApp("running")
	if code := app3.Run(context.Background(), []string{"cloud", "upload", "--json", "--task", "vid-42"}); code != output.ExitUnsupportedOrParse {
		t.Fatalf("expected exit 4 for running task, got %d (%s)", code, out3.String())
	}
	var env3 output.Envelope
	_ = json.Unmarshal(out3.Bytes(), &env3)
	if env3.Error == nil || env3.Error.Code != "TASK_NOT_COMPLETED" {
		t.Fatalf("expected TASK_NOT_COMPLETED, got %+v", env3)
	}

	// 4. Reject non-ready provider (gdrive -> CLOUD_NOT_READY exit 4)
	app4, out4 := makeApp("done")
	if code := app4.Run(context.Background(), []string{"cloud", "upload", "--json", "--task", "vid-42", "--provider", "gdrive"}); code != output.ExitUnsupportedOrParse {
		t.Fatalf("expected exit 4 for unready provider, got %d (%s)", code, out4.String())
	}
	var env4 output.Envelope
	_ = json.Unmarshal(out4.Bytes(), &env4)
	if env4.Error == nil || env4.Error.Code != "CLOUD_NOT_READY" {
		t.Fatalf("expected CLOUD_NOT_READY, got %+v", env4)
	}

	// 5. Post-submit disconnect -> SUBMISSION_UNKNOWN (exit 5, retryable=false, single attempt!)
	uploadCalls.Store(0)
	failUpload = true
	app5, out5 := makeApp("done")
	if code := app5.Run(context.Background(), []string{"cloud", "upload", "--json", "--task", "vid-42"}); code != output.ExitSubmissionOrTaskError {
		t.Fatalf("expected exit 5 on disconnect, got %d (%s)", code, out5.String())
	}
	if uploadCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 cloudUpload attempt on disconnect, got %d", uploadCalls.Load())
	}
	var env5 output.Envelope
	_ = json.Unmarshal(out5.Bytes(), &env5)
	if env5.Error == nil || env5.Error.Code != "SUBMISSION_UNKNOWN" || env5.Error.Retryable {
		t.Fatalf("expected non-retryable SUBMISSION_UNKNOWN, got %+v", env5)
	}
	if reason, _ := env5.Error.Details["reason"].(string); !strings.Contains(reason, "cloud upload") {
		t.Fatalf("expected cloud upload wording in SUBMISSION_UNKNOWN reason, got %q", reason)
	}

	// 6. Reject invalid flag combos (exit 2)
	app6, out6 := makeApp("done")
	if code := app6.Run(context.Background(), []string{"cloud", "upload", "--json", "--task", "vid-42", "--path", filePath}); code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 when both --task and --path provided, got %d (%s)", code, out6.String())
	}
	out6.Reset()
	if code := app6.Run(context.Background(), []string{"cloud", "upload", "--json", "--task", "vid-42", "--provider", "dropbox"}); code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for invalid provider, got %d (%s)", code, out6.String())
	}
}
