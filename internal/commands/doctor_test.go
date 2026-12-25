package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/kaii9/sift-cli/internal/output"
)

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func envLookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestDoctorJSONSuccessAndNoTokenEcho(t *testing.T) {
	secret := "top-secret-local-token-abc123"
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"port":18787,"token":"`+secret+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	app := &App{
		Stdout:    &stdout,
		Stderr:    &stderr,
		LookupEnv: envLookup(nil),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "http://127.0.0.1:18787/api/rpc" {
				t.Fatalf("unexpected URL: %s", r.URL.String())
			}
			if r.Header.Get("Authorization") != "Bearer "+secret {
				return jsonResp(http.StatusUnauthorized, `{"error":"unauthorized"}`), nil
			}
			return jsonResp(http.StatusOK, `{"result":"2.7.0"}`), nil
		}),
	}

	code := app.Run(context.Background(), []string{"doctor", "--json", "--config", cfgPath})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (stdout=%s stderr=%s)", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
		t.Fatalf("secret token leaked in output!")
	}

	var env struct {
		SchemaVersion int        `json:"schemaVersion"`
		Ok            bool       `json:"ok"`
		Data          DoctorData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v (%s)", err, stdout.String())
	}
	if env.SchemaVersion != 1 || !env.Ok || env.Data.EngineVersion != "2.7.0" || !env.Data.Connected || !env.Data.Authenticated || env.Data.TokenSource != "config_file" {
		t.Fatalf("unexpected doctor payload: %+v", env)
	}
}

func TestDoctorRejectsTokenCLIFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := &App{Stdout: &stdout, Stderr: &stderr, LookupEnv: envLookup(nil)}

	code := app.Run(context.Background(), []string{"doctor", "--json", "--token", "secret-val"})
	if code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2, got %d", code)
	}
	if strings.Contains(stdout.String(), "secret-val") || strings.Contains(stderr.String(), "secret-val") {
		t.Fatalf("token leaked in error output")
	}
	var env output.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if env.Ok || env.Error == nil || env.Error.Code != "INVALID_ARGUMENT" {
		t.Fatalf("expected INVALID_ARGUMENT error envelope, got %+v", env)
	}
}

func TestDoctorWrongTokenAndEngineStopped(t *testing.T) {
	secret := "wrong-secret-000"
	// 1. Wrong token -> AUTH_FAILED (exit 3)
	var stdout1, stderr1 bytes.Buffer
	app1 := &App{
		Stdout:    &stdout1,
		Stderr:    &stderr1,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": secret, "SIFT_PORT": "18788"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			return jsonResp(http.StatusUnauthorized, `{"error":"invalid token `+secret+`"}`), nil
		}),
	}
	code1 := app1.Run(context.Background(), []string{"--json", "doctor"})
	if code1 != output.ExitConnectionOrAuth {
		t.Fatalf("expected exit 3, got %d", code1)
	}
	if strings.Contains(stdout1.String(), secret) {
		t.Fatalf("secret leaked in AUTH_FAILED output")
	}
	var env1 output.Envelope
	_ = json.Unmarshal(stdout1.Bytes(), &env1)
	if env1.Ok || env1.Error == nil || env1.Error.Code != "AUTH_FAILED" {
		t.Fatalf("expected AUTH_FAILED, got %+v", env1)
	}

	// 2. Engine stopped -> ENGINE_UNREACHABLE (exit 3)
	var stdout2, stderr2 bytes.Buffer
	app2 := &App{
		Stdout:    &stdout2,
		Stderr:    &stderr2,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": secret, "SIFT_PORT": "18788"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		}),
	}
	code2 := app2.Run(context.Background(), []string{"doctor", "--json"})
	if code2 != output.ExitConnectionOrAuth {
		t.Fatalf("expected exit 3, got %d", code2)
	}
	var env2 output.Envelope
	_ = json.Unmarshal(stdout2.Bytes(), &env2)
	if env2.Ok || env2.Error == nil || env2.Error.Code != "ENGINE_UNREACHABLE" || !env2.Error.Retryable {
		t.Fatalf("expected retryable ENGINE_UNREACHABLE, got %+v", env2)
	}
}

func TestInvalidArgumentsAndUnknownCommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := &App{Stdout: &stdout, Stderr: &stderr, LookupEnv: envLookup(nil)}

	code := app.Run(context.Background(), []string{"doctor", "--json", "extra-arg"})
	if code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for extra arg, got %d", code)
	}

	stdout.Reset()
	code = app.Run(context.Background(), []string{"nonexistent", "--json"})
	if code != output.ExitInvalidArgs {
		t.Fatalf("expected exit 2 for unknown command, got %d", code)
	}
}

func TestDoctorV280SettingsAndNoSensitiveLeak(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := &App{
		Stdout:    &stdout,
		Stderr:    &stderr,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-doc-280", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			switch req.Method {
			case "ping":
				return jsonResp(http.StatusOK, `{"result":"2.8.0"}`), nil
			case "capabilities":
				return jsonResp(http.StatusOK, `{"result":{"engineVersion":"2.8.0","appVersion":"2.8.0","httpRpc":true,"sse":true,"subtitleSearch":true,"sectionSubtitleAlign":true,"nativeSectionClip":true,"clientRequestId":true,"readOnlyParse":true,"isolateParseEvents":true,"subtitleStatus":true}}`), nil
			case "settingsGet":
				return jsonResp(http.StatusOK, `{"result":{"max_concurrent":4,"speed_limit_kbps":5120,"proxy":"http://secretuser:secretpass@proxy.local:8080","yt_api_key":"AIzaSecretKeyShouldNeverLeak","cookie_file":"/tmp/cookies.txt"}}`), nil
			default:
				return jsonResp(http.StatusOK, `{"error":"unknown method"}`), nil
			}
		}),
	}

	code := app.Run(context.Background(), []string{"doctor", "--json"})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, stdout.String())
	}
	rawOut := stdout.String()
	for _, secret := range []string{"secretuser", "secretpass", "AIzaSecretKeyShouldNeverLeak", "/tmp/cookies.txt"} {
		if strings.Contains(rawOut, secret) {
			t.Fatalf("sensitive settings field %q leaked in doctor output: %s", secret, rawOut)
		}
	}
	var env struct {
		Ok   bool       `json:"ok"`
		Data DoctorData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v", err)
	}
	if !env.Ok || env.Data.EngineVersion != "2.8.0" || env.Data.EngineSettings == nil {
		t.Fatalf("expected v2.8.0 engineSettings, got %+v", env.Data)
	}
	if env.Data.EngineSettings.MaxConcurrent != 4 || env.Data.EngineSettings.SpeedLimitKBPS != 5120 {
		t.Fatalf("unexpected engineSettings: %+v", env.Data.EngineSettings)
	}

	stdout.Reset()
	code = app.Run(context.Background(), []string{"version", "--json"})
	if code != output.ExitOK {
		t.Fatalf("version expected exit 0, got %d", code)
	}
	var verEnv struct {
		Ok   bool        `json:"ok"`
		Data VersionData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &verEnv); err != nil {
		t.Fatalf("unmarshal version JSON: %v", err)
	}
	if !verEnv.Ok || verEnv.Data.RecommendedEngineVersion != "2.8.2" || verEnv.Data.MinEngineVersion != "2.7.0" {
		t.Fatalf("unexpected version payload: %+v", verEnv.Data)
	}
}

func TestDoctorV282NamingAndCloudSummaryNoPIILeak(t *testing.T) {
	var stdout, stderr bytes.Buffer
	app := &App{
		Stdout:    &stdout,
		Stderr:    &stderr,
		LookupEnv: envLookup(map[string]string{"SIFT_TOKEN": "tok-doc-282", "SIFT_PORT": "18787"}),
		Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &req)
			switch req.Method {
			case "ping":
				return jsonResp(http.StatusOK, `{"result":"2.8.2"}`), nil
			case "capabilities":
				return jsonResp(http.StatusOK, `{"result":{"engineVersion":"2.8.2","appVersion":"2.8.2","httpRpc":true,"sse":true,"subtitleSearch":true,"sectionSubtitleAlign":true,"nativeSectionClip":true,"clientRequestId":true,"readOnlyParse":true,"isolateParseEvents":true,"subtitleStatus":true}}`), nil
			case "settingsGet":
				return jsonResp(http.StatusOK, `{"result":{"max_concurrent":3,"speed_limit_kbps":0,"filename_template":"custom","custom_filename":"{uploader} - {title} [{quality}]","subfolder":"custom","custom_subfolder":"{platform}/{uploader}/{date}","rclone_bin":"/usr/local/bin/secret-rclone","rclone_config":"/Users/private/.config/rclone/rclone.conf","rclone_remote":"private-nas"}}`), nil
			case "cloudStatus":
				return jsonResp(http.StatusOK, `{"result":{"enabled":true,"keepLocal":true,"activeProvider":"rclone","selectedProviders":["rclone","quark"],"readyProviders":["rclone"],"ready":true,"supportsDir":true,"targetLabel":"rclone (private-nas:Sift)","gdrive":{"available":true,"connected":true,"email":"alice@private.example"},"quark":{"available":true,"connected":true,"nickname":"AliceSecretNick","uid":"99887766"},"rclone":{"available":true,"ready":true,"binPath":"/usr/local/bin/secret-rclone","customBin":"/opt/rclone","configPath":"/Users/private/rclone.conf","remote":"private-nas","remotes":[{"name":"private-nas","type":"s3"}]},"jobs":[{"id":1,"provider":"rclone","status":"running","title":"Active"},{"id":2,"provider":"rclone","status":"done","title":"Done"}]}}`), nil
			default:
				return jsonResp(http.StatusOK, `{"error":"unknown method"}`), nil
			}
		}),
	}

	code := app.Run(context.Background(), []string{"doctor", "--json"})
	if code != output.ExitOK {
		t.Fatalf("expected exit 0, got %d (%s)", code, stdout.String())
	}
	rawOut := stdout.String()
	for _, secret := range []string{
		"alice@private.example", "AliceSecretNick", "99887766",
		"secret-rclone", "/Users/private", "private-nas", "/opt/rclone",
	} {
		if strings.Contains(rawOut, secret) {
			t.Fatalf("PII or host-config value %q leaked in doctor output: %s", secret, rawOut)
		}
	}

	var env struct {
		Ok   bool       `json:"ok"`
		Data DoctorData `json:"data"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v", err)
	}
	if !env.Ok || env.Data.EngineSettings == nil || env.Data.Cloud == nil {
		t.Fatalf("expected engineSettings and cloud summary, got %+v", env.Data)
	}
	if env.Data.EngineSettings.FilenameTemplate != "custom" ||
		env.Data.EngineSettings.CustomFilename != "{uploader} - {title} [{quality}]" ||
		env.Data.EngineSettings.Subfolder != "custom" ||
		env.Data.EngineSettings.CustomSubfolder != "{platform}/{uploader}/{date}" {
		t.Fatalf("unexpected naming settings: %+v", env.Data.EngineSettings)
	}
	if !env.Data.Cloud.Enabled || !env.Data.Cloud.Ready || !env.Data.Cloud.SupportsDir || env.Data.Cloud.ActiveJobs != 1 {
		t.Fatalf("unexpected cloud summary: %+v", env.Data.Cloud)
	}
	if len(env.Data.Cloud.ReadyProviders) != 1 || env.Data.Cloud.ReadyProviders[0] != "rclone" {
		t.Fatalf("unexpected readyProviders: %+v", env.Data.Cloud.ReadyProviders)
	}
}
