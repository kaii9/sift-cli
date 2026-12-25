//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type cliRunResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

func runCLI(t *testing.T, cliBin string, env map[string]string, args ...string) cliRunResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, cliBin, args...)
	cleanEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
	}
	for k, v := range env {
		cleanEnv = append(cleanEnv, k+"="+v)
	}
	cmd.Env = cleanEnv

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		} else {
			t.Fatalf("failed to run %s %v: %v", cliBin, args, err)
		}
	}
	return cliRunResult{
		ExitCode: exitCode,
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
	}
}

func findEngineBinary(t *testing.T) string {
	t.Helper()
	if p := strings.TrimSpace(os.Getenv("SIFT_ENGINE_BIN")); p != "" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	candidates := []string{
		filepath.Join("..", "..", "link-downloader", "pan", "bin", "sift-engine"),
		filepath.Join("..", "..", "link-downloader", "dist", "Sift.app", "Contents", "Resources", "sift-engine"),
		"/Applications/Sift.app/Contents/Resources/sift-engine",
	}
	for _, c := range candidates {
		abs, err := filepath.Abs(c)
		if err != nil {
			continue
		}
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			return abs
		}
	}
	t.Skip("real sift-engine binary not found; set SIFT_ENGINE_BIN to run integration tests")
	return ""
}

func findBundledTool(engineBin, relSubdir, tool string) string {
	resDir := filepath.Dir(engineBin)
	cand := filepath.Join(resDir, relSubdir, tool)
	if st, err := os.Stat(cand); err == nil && !st.IsDir() {
		return cand
	}
	if p, err := exec.LookPath(tool); err == nil {
		return p
	}
	return ""
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate loopback port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func randomToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func sha256File(t *testing.T, p string) string {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatalf("open %s for sha256: %v", p, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatalf("hash %s: %v", p, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

type probeResult struct {
	Duration float64
	HasVideo bool
	HasAudio bool
}

func ffprobeMedia(t *testing.T, ffprobeBin, path string) probeResult {
	t.Helper()
	out, err := exec.Command(ffprobeBin,
		"-v", "error",
		"-show_entries", "format=duration:stream=codec_type,start_time,duration",
		"-of", "json",
		path,
	).Output()
	if err != nil {
		t.Fatalf("ffprobe %s failed: %v", path, err)
	}
	var parsed struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("parse ffprobe json: %v (%s)", err, string(out))
	}
	dur, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64)
	if err != nil {
		t.Fatalf("parse duration %q: %v", parsed.Format.Duration, err)
	}
	res := probeResult{Duration: dur}
	for _, s := range parsed.Streams {
		if s.CodecType == "video" {
			res.HasVideo = true
		}
		if s.CodecType == "audio" {
			res.HasAudio = true
		}
	}
	return res
}

func extractRGBFrame(t *testing.T, ffmpegBin, path string, sec float64) []byte {
	t.Helper()
	out, err := exec.Command(ffmpegBin,
		"-v", "error",
		"-ss", fmt.Sprintf("%.2f", sec),
		"-i", path,
		"-frames:v", "1",
		"-f", "rawvideo",
		"-pix_fmt", "rgb24",
		"-",
	).Output()
	if err != nil || len(out) == 0 {
		t.Fatalf("extract frame at %.2fs from %s: err=%v len=%d", sec, path, err, len(out))
	}
	return out
}

func meanAbsDiff(a, b []byte) float64 {
	n := min(len(a), len(b))
	if n == 0 {
		return 255
	}
	var total float64
	for i := 0; i < n; i++ {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		total += float64(d)
	}
	return total / float64(n)
}

func buildTestCLIBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "sift-cli")
	cmd := exec.Command("go", "build", "-o", bin, "../cmd/sift-cli")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build sift-cli failed: %v\n%s", err, string(out))
	}
	return bin
}

func startRealEngine(t *testing.T, engineBin string) (port int, token string, dataDir string, cfgPath string) {
	return startRealEngineWithConfig(t, engineBin, nil)
}

func startRealEngineWithConfig(t *testing.T, engineBin string, extraCfg map[string]any) (port int, token string, dataDir string, cfgPath string) {
	t.Helper()
	dataDir = t.TempDir()
	defaultDL := filepath.Join(dataDir, "default-downloads")
	if err := os.MkdirAll(defaultDL, 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-seed isolated config.json inside temp dataDir so engine never touches host downloads or plays sounds.
	cfgMap := map[string]any{
		"download_dir":       defaultDL,
		"notify_sound":       false,
		"notify_done":        false,
		"open_dir_when_done": false,
		"save_danmaku":       true,
		"burn_danmaku":       true,
		"cloud_upload":       false,
		"sub_langs":          "all",
	}
	for k, v := range extraCfg {
		cfgMap[k] = v
	}
	engineCfgBytes, err := json.Marshal(cfgMap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "config.json"), engineCfgBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	port = freeLoopbackPort(t)
	token = randomToken(t)

	cmd := exec.Command(engineBin,
		"--headless",
		"--data", dataDir,
		"--http", fmt.Sprintf("127.0.0.1:%d", port),
		"--token", token,
	)
	// Strip host proxy env vars so local loopback media fetches never route through an external proxy.
	var cleanEnv []string
	for _, kv := range os.Environ() {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "HTTP_PROXY=") ||
			strings.HasPrefix(upper, "HTTPS_PROXY=") ||
			strings.HasPrefix(upper, "ALL_PROXY=") ||
			strings.HasPrefix(upper, "NO_PROXY=") {
			continue
		}
		cleanEnv = append(cleanEnv, kv)
	}
	cleanEnv = append(cleanEnv, "NO_PROXY=127.0.0.1,localhost")
	cmd.Env = cleanEnv

	var logBuf bytes.Buffer
	cmd.Stdout = &logBuf
	cmd.Stderr = &logBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sift-engine: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(os.Interrupt)
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		}
		if t.Failed() {
			t.Logf("sift-engine logs:\n%s", logBuf.String())
		}
	})

	// Wait for engine HTTP endpoint to accept authenticated ping.
	httpClient := &http.Client{
		Transport: &http.Transport{Proxy: nil},
		Timeout:   2 * time.Second,
	}
	deadline := time.Now().Add(15 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/rpc", port), strings.NewReader(`{"method":"ping","params":{}}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("sift-engine did not become ready on 127.0.0.1:%d; logs:\n%s", port, logBuf.String())
	}

	cfgDir := t.TempDir()
	cfgPath = filepath.Join(cfgDir, "sift-cli-config.json")
	cfgContent := fmt.Sprintf(`{"port":%d,"token":%q}`, port, token)
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o600); err != nil {
		t.Fatal(err)
	}
	return port, token, dataDir, cfgPath
}

type fixtureServer struct {
	server     *httptest.Server
	siteDir    string
	mp4Path    string
	mp4SHA256  string
	lessonURL  string
	directURL  string
	ffmpegBin  string
	ffprobeBin string
}

func startWorkshopMediaServer(t *testing.T, engineBin string) *fixtureServer {
	t.Helper()
	ffmpegBin := findBundledTool(engineBin, "ffmpeg", "ffmpeg")
	ffprobeBin := findBundledTool(engineBin, "ffmpeg", "ffprobe")
	if ffmpegBin == "" || ffprobeBin == "" {
		t.Fatalf("ffmpeg/ffprobe not found near %s or on PATH", engineBin)
	}

	siteDir := t.TempDir()
	mp4Path := filepath.Join(siteDir, "Workshop.mp4")
	out, err := exec.Command(ffmpegBin,
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=12",
		"-f", "lavfi", "-i", "sine=frequency=880:duration=12",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-movflags", "+faststart",
		mp4Path,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("generate Workshop.mp4: %v (%s)", err, string(out))
	}

	vtt := "WEBVTT\n\n" +
		"00:00:01.000 --> 00:00:06.000\n" +
		"Camera exposure\n\n" +
		"00:00:06.000 --> 00:00:11.000\n" +
		"Shutter priority\n"
	if err := os.WriteFile(filepath.Join(siteDir, "Workshop.vtt"), []byte(vtt), 0o644); err != nil {
		t.Fatal(err)
	}

	html := `<!doctype html><title>Sift Workshop</title>
<video controls>
  <source src="/Workshop.mp4" type="video/mp4">
  <track kind="subtitles" srclang="en" src="/Workshop.vtt" label="English">
</video>
`
	if err := os.WriteFile(filepath.Join(siteDir, "lesson.html"), []byte(html), 0o644); err != nil {
		t.Fatal(err)
	}

	// Page with 7 matching subtitle cues ("Aperture") to verify v2.8.1 historySubtitleMatches expansion.
	manyVTT := "WEBVTT\n\n" +
		"00:00:01.000 --> 00:00:02.000\nAperture lesson cue one\n\n" +
		"00:00:02.000 --> 00:00:03.000\nAperture lesson cue two\n\n" +
		"00:00:03.000 --> 00:00:04.000\nAperture lesson cue three\n\n" +
		"00:00:04.000 --> 00:00:05.000\nAperture lesson cue four\n\n" +
		"00:00:05.000 --> 00:00:06.000\nAperture lesson cue five\n\n" +
		"00:00:06.000 --> 00:00:07.000\nAperture lesson cue six\n\n" +
		"00:00:07.000 --> 00:00:08.000\nAperture lesson cue seven\n"
	if err := os.WriteFile(filepath.Join(siteDir, "ManyCues.vtt"), []byte(manyVTT), 0o644); err != nil {
		t.Fatal(err)
	}
	manyHTML := `<!doctype html><title>Aperture Deep Dive</title>
<video controls>
  <source src="/Workshop.mp4" type="video/mp4">
  <track kind="subtitles" srclang="en" src="/ManyCues.vtt" label="English">
</video>
`
	if err := os.WriteFile(filepath.Join(siteDir, "manycues.html"), []byte(manyHTML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Second page for concurrent parse event isolation test.
	html2 := `<!doctype html><title>Concurrent Other Lesson</title>
<video controls>
  <source src="/Workshop.mp4" type="video/mp4">
</video>
`
	if err := os.WriteFile(filepath.Join(siteDir, "other.html"), []byte(html2), 0o644); err != nil {
		t.Fatal(err)
	}

	// Also generate a 2-variant HLS fixture (360p + 720p) to verify real --quality cap enforcement.
	for _, v := range []struct {
		name string
		size string
	}{
		{"v360", "640x360"},
		{"v720", "1280x720"},
	} {
		out, err := exec.Command(ffmpegBin,
			"-v", "error", "-y",
			"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%s:rate=25:duration=4", v.size),
			"-f", "lavfi", "-i", "sine=frequency=660:duration=4",
			"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
			"-c:a", "aac", "-f", "hls", "-hls_time", "4", "-hls_playlist_type", "vod",
			"-hls_segment_filename", filepath.Join(siteDir, v.name+"_%03d.ts"),
			filepath.Join(siteDir, v.name+".m3u8"),
		).CombinedOutput()
		if err != nil {
			t.Fatalf("generate HLS %s: %v (%s)", v.name, err, string(out))
		}
	}
	masterM3U8 := "#EXTM3U\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=600000,RESOLUTION=640x360,CODECS=\"avc1.42e01e,mp4a.40.2\"\n" +
		"v360.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=1800000,RESOLUTION=1280x720,CODECS=\"avc1.4d401f,mp4a.40.2\"\n" +
		"v720.m3u8\n"
	if err := os.WriteFile(filepath.Join(siteDir, "master.m3u8"), []byte(masterM3U8), 0o644); err != nil {
		t.Fatal(err)
	}
	hlsHTML := `<!doctype html><title>MultiRes Workshop</title>
<video controls>
  <source src="/master.m3u8" type="application/x-mpegURL">
</video>
`
	if err := os.WriteFile(filepath.Join(siteDir, "multires.html"), []byte(hlsHTML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Also generate an HLS stream with a separate audio rendition to test real --audio / --audio-format mp3.
	if out, err := exec.Command(ffmpegBin,
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=523:duration=4",
		"-c:a", "aac", "-b:a", "128k",
		"-f", "hls", "-hls_time", "4", "-hls_playlist_type", "vod",
		"-hls_segment_filename", filepath.Join(siteDir, "aud_%03d.ts"),
		filepath.Join(siteDir, "audio.m3u8"),
	).CombinedOutput(); err != nil {
		t.Fatalf("generate audio HLS: %v (%s)", err, string(out))
	}
	audioMaster := "#EXTM3U\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=128000,CODECS=\"mp4a.40.2\"\n" +
		"audio.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=600000,RESOLUTION=640x360,CODECS=\"avc1.42e01e,mp4a.40.2\"\n" +
		"v360.m3u8\n"
	if err := os.WriteFile(filepath.Join(siteDir, "audio_master.m3u8"), []byte(audioMaster), 0o644); err != nil {
		t.Fatal(err)
	}
	audioHTML := `<!doctype html><title>Audio Workshop</title>
<video controls>
  <source src="/audio_master.m3u8" type="application/x-mpegURL">
</video>
`
	if err := os.WriteFile(filepath.Join(siteDir, "audio.html"), []byte(audioHTML), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.FileServer(http.Dir(siteDir)))
	t.Cleanup(srv.Close)

	return &fixtureServer{
		server:     srv,
		siteDir:    siteDir,
		mp4Path:    mp4Path,
		mp4SHA256:  sha256File(t, mp4Path),
		lessonURL:  srv.URL + "/lesson.html",
		directURL:  srv.URL + "/Workshop.mp4",
		ffmpegBin:  ffmpegBin,
		ffprobeBin: ffprobeBin,
	}
}

func pollTaskDone(t *testing.T, cliBin, cfgPath, taskID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		res := runCLI(t, cliBin, nil, "tasks", "--json", "--config", cfgPath, taskID)
		if res.ExitCode != 0 {
			t.Fatalf("tasks %s failed (rc=%d): %s %s", taskID, res.ExitCode, res.Stdout, res.Stderr)
		}
		var env map[string]any
		if err := json.Unmarshal([]byte(res.Stdout), &env); err != nil {
			t.Fatalf("invalid tasks JSON: %v (%s)", err, res.Stdout)
		}
		data := env["data"].(map[string]any)
		status, _ := data["status"].(string)
		switch status {
		case "done", "exists", "failed", "canceled":
			return env
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for task %s to finish", taskID)
	return nil
}

func taskCount(t *testing.T, cliBin, cfgPath string) int {
	t.Helper()
	res := runCLI(t, cliBin, nil, "tasks", "--json", "--config", cfgPath)
	if res.ExitCode != 0 {
		t.Fatalf("tasks list failed (rc=%d): %s", res.ExitCode, res.Stdout)
	}
	var env struct {
		Ok   bool `json:"ok"`
		Data struct {
			Count int `json:"count"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &env); err != nil || !env.Ok {
		t.Fatalf("decode tasks list: %v (%s)", err, res.Stdout)
	}
	return env.Data.Count
}

func TestX01RealEngineEndToEndAcceptance(t *testing.T) {
	engineBin := findEngineBinary(t)
	cliBin := buildTestCLIBinary(t)
	port, token, _, cfgPath := startRealEngine(t, engineBin)
	fx := startWorkshopMediaServer(t, engineBin)
	outRoot := t.TempDir()

	// =========================================================================
	// 1. Doctor & Auth & Error handling (no token, bad token, bad perms, stopped)
	// =========================================================================
	t.Run("DoctorAndAuthErrors", func(t *testing.T) {
		// Happy path via 0600 config file
		res := runCLI(t, cliBin, nil, "doctor", "--json", "--config", cfgPath)
		if res.ExitCode != 0 {
			t.Fatalf("doctor failed rc=%d stdout=%s stderr=%s", res.ExitCode, res.Stdout, res.Stderr)
		}
		if strings.Contains(res.Stdout, token) || strings.Contains(res.Stderr, token) {
			t.Fatalf("token leaked in doctor output!")
		}
		var env struct {
			SchemaVersion int  `json:"schemaVersion"`
			Ok            bool `json:"ok"`
			Data          struct {
				EngineVersion string `json:"engineVersion"`
				Connected     bool   `json:"connected"`
				Authenticated bool   `json:"authenticated"`
				TokenSource   string `json:"tokenSource"`
				Capabilities  *struct {
					SubtitleSearch     bool `json:"subtitleSearch"`
					ClientRequestID    bool `json:"clientRequestId"`
					ReadOnlyParse      bool `json:"readOnlyParse"`
					IsolateParseEvents bool `json:"isolateParseEvents"`
					SubtitleStatus     bool `json:"subtitleStatus"`
				} `json:"capabilities"`
				EngineSettings *struct {
					MaxConcurrent    int    `json:"maxConcurrent"`
					SpeedLimitKBPS   int    `json:"speedLimitKbps"`
					FilenameTemplate string `json:"filenameTemplate"`
					Subfolder        string `json:"subfolder"`
				} `json:"engineSettings"`
				Cloud *struct {
					Enabled   bool `json:"enabled"`
					KeepLocal bool `json:"keepLocal"`
					Ready     bool `json:"ready"`
				} `json:"cloud"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(res.Stdout), &env); err != nil {
			t.Fatalf("decode doctor: %v", err)
		}
		if env.SchemaVersion != 1 || !env.Ok || !env.Data.Connected || !env.Data.Authenticated || env.Data.TokenSource != "config_file" {
			t.Fatalf("unexpected doctor response: %+v", env)
		}
		if env.Data.Capabilities == nil || !env.Data.Capabilities.SubtitleSearch || !env.Data.Capabilities.ClientRequestID || !env.Data.Capabilities.ReadOnlyParse {
			t.Fatalf("expected full engine capabilities in doctor response: %s", res.Stdout)
		}
		if env.Data.EngineSettings == nil || env.Data.EngineSettings.MaxConcurrent <= 0 || env.Data.EngineSettings.FilenameTemplate == "" {
			t.Fatalf("expected non-empty engineSettings with naming in doctor response: %s", res.Stdout)
		}
		if env.Data.Cloud == nil {
			t.Fatalf("expected v2.8.2 cloud summary in doctor response: %s", res.Stdout)
		}
		t.Logf("doctor OK: engineVersion=%s capabilities=full maxConcurrent=%d naming=%s/%s cloudReady=%v",
			env.Data.EngineVersion, env.Data.EngineSettings.MaxConcurrent, env.Data.EngineSettings.FilenameTemplate, env.Data.EngineSettings.Subfolder, env.Data.Cloud.Ready)

		// Empty-library search must now report subtitleSearch="supported" via capabilities RPC!
		emptySearch := runCLI(t, cliBin, nil, "search", "--json", "--config", cfgPath, "--", "NothingYet")
		if emptySearch.ExitCode != 0 || !strings.Contains(emptySearch.Stdout, `"subtitleSearch":"supported"`) {
			t.Fatalf("expected empty-library search to report subtitleSearch=supported, got rc=%d out=%s", emptySearch.ExitCode, emptySearch.Stdout)
		}

		// Missing token -> TOKEN_MISSING (exit 3)
		noTok := runCLI(t, cliBin, map[string]string{"SIFT_PORT": strconv.Itoa(port)}, "doctor", "--json")
		if noTok.ExitCode != 3 || !strings.Contains(noTok.Stdout, `"TOKEN_MISSING"`) {
			t.Fatalf("expected TOKEN_MISSING (exit 3), got rc=%d out=%s", noTok.ExitCode, noTok.Stdout)
		}

		// Wrong token -> AUTH_FAILED (exit 3), token not echoed
		badTok := "definitely-wrong-token-123456"
		authFail := runCLI(t, cliBin, map[string]string{"SIFT_PORT": strconv.Itoa(port), "SIFT_TOKEN": badTok}, "doctor", "--json")
		if authFail.ExitCode != 3 || !strings.Contains(authFail.Stdout, `"AUTH_FAILED"`) {
			t.Fatalf("expected AUTH_FAILED (exit 3), got rc=%d out=%s", authFail.ExitCode, authFail.Stdout)
		}
		if strings.Contains(authFail.Stdout, badTok) || strings.Contains(authFail.Stderr, badTok) {
			t.Fatalf("wrong token leaked in AUTH_FAILED output")
		}

		// Stopped / unused port -> ENGINE_UNREACHABLE (exit 3)
		deadPort := freeLoopbackPort(t)
		stopped := runCLI(t, cliBin, map[string]string{"SIFT_PORT": strconv.Itoa(deadPort), "SIFT_TOKEN": token}, "doctor", "--json")
		if stopped.ExitCode != 3 || !strings.Contains(stopped.Stdout, `"ENGINE_UNREACHABLE"`) {
			t.Fatalf("expected ENGINE_UNREACHABLE (exit 3), got rc=%d out=%s", stopped.ExitCode, stopped.Stdout)
		}

		// Insecure config permissions (0644) -> INSECURE_CONFIG (exit 3)
		badCfg := filepath.Join(t.TempDir(), "bad.json")
		_ = os.WriteFile(badCfg, []byte(fmt.Sprintf(`{"port":%d,"token":%q}`, port, token)), 0o644)
		insec := runCLI(t, cliBin, nil, "doctor", "--json", "--config", badCfg)
		if insec.ExitCode != 3 || !strings.Contains(insec.Stdout, `"INSECURE_CONFIG"`) {
			t.Fatalf("expected INSECURE_CONFIG (exit 3), got rc=%d out=%s", insec.ExitCode, insec.Stdout)
		}
	})

	// =========================================================================
	// 2. Inspect only (video webpage vs direct MP4, zero tasks queued)
	// =========================================================================
	t.Run("InspectOnlyNoQueueMutation", func(t *testing.T) {
		before := taskCount(t, cliBin, cfgPath)
		if before != 0 {
			t.Fatalf("expected 0 tasks initially, got %d", before)
		}

		rWeb := runCLI(t, cliBin, nil, "inspect", "--json", "--config", cfgPath, "--", fx.lessonURL)
		if rWeb.ExitCode != 0 {
			t.Fatalf("inspect webpage failed: %s", rWeb.Stdout)
		}
		var webEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				SourceType   string `json:"sourceType"`
				AcceptedInV1 bool   `json:"acceptedInV1"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(rWeb.Stdout), &webEnv)
		if !webEnv.Ok || webEnv.Data.SourceType != "video_page" || !webEnv.Data.AcceptedInV1 {
			t.Fatalf("unexpected webpage inspect: %s", rWeb.Stdout)
		}

		rDirect := runCLI(t, cliBin, nil, "inspect", "--json", "--config", cfgPath, "--", fx.directURL)
		if rDirect.ExitCode != 0 {
			t.Fatalf("inspect direct mp4 failed: %s", rDirect.Stdout)
		}
		var dirEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				SourceType   string `json:"sourceType"`
				AcceptedInV1 bool   `json:"acceptedInV1"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(rDirect.Stdout), &dirEnv)
		if !dirEnv.Ok || dirEnv.Data.SourceType != "direct_file" || dirEnv.Data.AcceptedInV1 {
			t.Fatalf("unexpected direct file inspect: %s", rDirect.Stdout)
		}

		after := taskCount(t, cliBin, cfgPath)
		if after != before {
			t.Fatalf("inspect must NEVER enqueue tasks: before=%d after=%d", before, after)
		}

		// Read-only --probe on multi-resolution HLS webpage must expose 360p/720p without queuing or writing parses history!
		rProbe := runCLI(t, cliBin, nil, "inspect", "--probe", "--json", "--config", cfgPath, "--", fx.server.URL+"/multires.html")
		if rProbe.ExitCode != 0 {
			t.Fatalf("inspect --probe failed rc=%d out=%s err=%s", rProbe.ExitCode, rProbe.Stdout, rProbe.Stderr)
		}
		var probeEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				ClassificationOnly bool `json:"classificationOnly"`
				Probe              *struct {
					Title   string `json:"title"`
					Options []struct {
						Resolution      int  `json:"resolution"`
						ResolutionKnown bool `json:"resolutionKnown"`
					} `json:"options"`
				} `json:"probe"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(rProbe.Stdout), &probeEnv)
		if !probeEnv.Ok || probeEnv.Data.ClassificationOnly || probeEnv.Data.Probe == nil || len(probeEnv.Data.Probe.Options) < 2 {
			t.Fatalf("unexpected inspect --probe output: %s", rProbe.Stdout)
		}
		if taskCount(t, cliBin, cfgPath) != before {
			t.Fatalf("inspect --probe must NEVER enqueue tasks")
		}
		t.Logf("inspect OK: webpage=%s (accepted=%v), mp4=%s (accepted=%v), probeOptions=%d, tasks=%d",
			webEnv.Data.SourceType, webEnv.Data.AcceptedInV1, dirEnv.Data.SourceType, dirEnv.Data.AcceptedInV1, len(probeEnv.Data.Probe.Options), after)
	})

	// =========================================================================
	// 3. Full video + subtitles download (verify byte-for-byte SHA-256 + SRT)
	// =========================================================================
	var fullTaskID string
	var fullFilePath string
	t.Run("FullVideoWithSubtitles", func(t *testing.T) {
		fullDir := filepath.Join(outRoot, "full")
		res := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath, "--subtitle", "--output", fullDir, "--", fx.lessonURL)
		if res.ExitCode != 0 {
			t.Fatalf("full download submit failed rc=%d out=%s err=%s", res.ExitCode, res.Stdout, res.Stderr)
		}
		var dlEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				TaskID string `json:"taskId"`
				Status string `json:"status"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(res.Stdout), &dlEnv); err != nil || !dlEnv.Ok || dlEnv.Data.TaskID == "" {
			t.Fatalf("unexpected download submit payload: %s", res.Stdout)
		}
		fullTaskID = dlEnv.Data.TaskID
		t.Logf("full download queued: taskId=%s status=%s", fullTaskID, dlEnv.Data.Status)

		doneEnv := pollTaskDone(t, cliBin, cfgPath, fullTaskID)
		data := doneEnv["data"].(map[string]any)
		if data["status"] != "done" {
			t.Fatalf("expected full task done, got %+v", data)
		}
		fileObj := data["file"].(map[string]any)
		fullFilePath = fileObj["path"].(string)
		if exists, _ := fileObj["exists"].(bool); !exists {
			t.Fatalf("full task file.exists must be true: %+v", fileObj)
		}
		gotSHA := sha256File(t, fullFilePath)
		if gotSHA != fx.mp4SHA256 {
			t.Fatalf("full MP4 SHA-256 mismatch: got %s want %s", gotSHA, fx.mp4SHA256)
		}
		if subsDeliv, _ := data["subtitlesDelivered"].(bool); !subsDeliv {
			t.Fatalf("expected subtitlesDelivered=true on full video: %+v", data)
		}
		atts := data["attachments"].([]any)
		var srtPath string
		for _, rawAtt := range atts {
			att := rawAtt.(map[string]any)
			if att["kind"] == "subtitle" && att["exists"] == true {
				srtPath = att["path"].(string)
				break
			}
		}
		if srtPath == "" {
			t.Fatalf("no existing subtitle attachment found: %+v", atts)
		}
		srtBytes, err := os.ReadFile(srtPath)
		if err != nil {
			t.Fatalf("read full srt: %v", err)
		}
		srtText := string(srtBytes)
		if !strings.Contains(srtText, "Camera exposure") || !strings.Contains(srtText, "Shutter priority") {
			t.Fatalf("full SRT missing expected cues:\n%s", srtText)
		}
		t.Logf("full video verified: sha256=%s path=%s srt=%s", gotSHA[:16], fullFilePath, srtPath)
	})

	// =========================================================================
	// 4. Precise 6-10s clip + aligned subtitles + concurrent parse isolation
	// =========================================================================
	var clipTaskID string
	var clipFilePath string
	t.Run("PreciseClip6To10WithAlignedSubtitlesAndConcurrentNoise", func(t *testing.T) {
		// Fire a concurrent parse RPC on another URL to verify SSE jobId filtering isolates events cleanly.
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			httpClient := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 10 * time.Second}
			body := fmt.Sprintf(`{"method":"parse","params":{"urls":[%q],"probe":true}}`, fx.server.URL+"/other.html")
			req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/rpc", port), strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			if resp, err := httpClient.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}()

		clipDir := filepath.Join(outRoot, "clip")
		res := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath,
			"--start", "6", "--end", "10", "--subtitle", "--output", clipDir, "--", fx.lessonURL)
		wg.Wait()
		if res.ExitCode != 0 {
			t.Fatalf("clip download submit failed rc=%d out=%s err=%s", res.ExitCode, res.Stdout, res.Stderr)
		}
		var dlEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				TaskID  string    `json:"taskId"`
				Title   string    `json:"title"`
				Section []float64 `json:"section"`
				Precise bool      `json:"precise"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(res.Stdout), &dlEnv)
		if !dlEnv.Ok || dlEnv.Data.TaskID == "" || !strings.Contains(dlEnv.Data.Title, "Sift Workshop") || !dlEnv.Data.Precise {
			t.Fatalf("unexpected clip submit (possible concurrent jobId mixup?): %s", res.Stdout)
		}
		clipTaskID = dlEnv.Data.TaskID

		doneEnv := pollTaskDone(t, cliBin, cfgPath, clipTaskID)
		data := doneEnv["data"].(map[string]any)
		if data["status"] != "done" {
			t.Fatalf("expected clip task done, got %+v", data)
		}
		fileObj := data["file"].(map[string]any)
		clipFilePath = fileObj["path"].(string)

		// Independent ffprobe duration check: 4.0 +/- 0.1s with both video & audio tracks
		probed := ffprobeMedia(t, fx.ffprobeBin, clipFilePath)
		if math.Abs(probed.Duration-4.0) > 0.1 || !probed.HasVideo || !probed.HasAudio {
			t.Fatalf("unexpected clip ffprobe: duration=%.3fs hasVideo=%v hasAudio=%v", probed.Duration, probed.HasVideo, probed.HasAudio)
		}

		// Verify frame at 0.5s of clip matches source at 6.5s (and NOT source at 0.5s)
		clipFrame := extractRGBFrame(t, fx.ffmpegBin, clipFilePath, 0.5)
		srcAt65 := extractRGBFrame(t, fx.ffmpegBin, fx.mp4Path, 6.5)
		srcAt05 := extractRGBFrame(t, fx.ffmpegBin, fx.mp4Path, 0.5)
		diff65 := meanAbsDiff(clipFrame, srcAt65)
		diff05 := meanAbsDiff(clipFrame, srcAt05)
		if diff65 >= diff05 || diff65 > 25 {
			t.Fatalf("clip frame at 0.5s did not match source 6.5s: diff65=%.2f diff05=%.2f", diff65, diff05)
		}

		// Verify aligned SRT contains ONLY Shutter priority at 00:00:00,000 --> 00:00:04,000
		atts := data["attachments"].([]any)
		var clipSRT string
		for _, rawAtt := range atts {
			att := rawAtt.(map[string]any)
			if att["kind"] == "subtitle" && att["exists"] == true {
				clipSRT = att["path"].(string)
				break
			}
		}
		if clipSRT == "" {
			t.Fatalf("clip missing aligned SRT attachment: %+v", atts)
		}
		srtBytes, err := os.ReadFile(clipSRT)
		if err != nil {
			t.Fatalf("read clip srt: %v", err)
		}
		srtText := strings.TrimSpace(strings.ReplaceAll(string(srtBytes), "\r\n", "\n"))
		wantSRT := "1\n00:00:00,000 --> 00:00:04,000\nShutter priority"
		if srtText != wantSRT {
			t.Fatalf("aligned clip SRT mismatch:\ngot:\n%s\nwant:\n%s", srtText, wantSRT)
		}
		t.Logf("clip verified: duration=%.3fs diff65=%.2f (vs diff05=%.2f) srt=%q", probed.Duration, diff65, diff05, srtText)
	})

	// =========================================================================
	// 5. Library & Subtitle Search + Missing File Verification
	// =========================================================================
	t.Run("LibrarySubtitleSearchAndMissingFile", func(t *testing.T) {
		// Search "Shutter priority" -> must hit full video at 6000ms AND clip at 0ms
		rShutter := runCLI(t, cliBin, nil, "search", "--json", "--config", cfgPath, "--", "Shutter priority")
		if rShutter.ExitCode != 0 {
			t.Fatalf("search Shutter priority failed: %s", rShutter.Stdout)
		}
		var sEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				Count          int    `json:"count"`
				SubtitleSearch string `json:"subtitleSearch"`
				Items          []struct {
					Filepath        string `json:"filepath"`
					FileExists      bool   `json:"fileExists"`
					SubtitleMatches []struct {
						Text     string `json:"text"`
						StartMS  int64  `json:"startMs"`
						EndMS    int64  `json:"endMs"`
						Timecode string `json:"timecode"`
					} `json:"subtitleMatches"`
				} `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(rShutter.Stdout), &sEnv); err != nil {
			t.Fatalf("decode search: %v (%s)", err, rShutter.Stdout)
		}
		if !sEnv.Ok || sEnv.Data.SubtitleSearch != "supported" || sEnv.Data.Count != 2 {
			t.Fatalf("expected 2 supported hits for Shutter priority, got: %s", rShutter.Stdout)
		}
		foundFullAt6s, foundClipAt0s := false, false
		for _, item := range sEnv.Data.Items {
			if !item.FileExists {
				t.Fatalf("expected existing file for %s", item.Filepath)
			}
			for _, m := range item.SubtitleMatches {
				if item.Filepath == fullFilePath && m.StartMS == 6000 {
					foundFullAt6s = true
				}
				if item.Filepath == clipFilePath && m.StartMS == 0 && m.EndMS == 4000 {
					foundClipAt0s = true
				}
			}
		}
		if !foundFullAt6s || !foundClipAt0s {
			t.Fatalf("missing expected timecodes (full@6s=%v, clip@0s=%v): %s", foundFullAt6s, foundClipAt0s, rShutter.Stdout)
		}

		// Search "Camera exposure" -> must hit ONLY full video at 1000ms (NOT the 6-10s clip!)
		rCam := runCLI(t, cliBin, nil, "search", "--json", "--config", cfgPath, "--", "Camera exposure")
		if rCam.ExitCode != 0 {
			t.Fatalf("search Camera exposure failed: %s", rCam.Stdout)
		}
		var camEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				Count int `json:"count"`
				Items []struct {
					Filepath        string `json:"filepath"`
					SubtitleMatches []struct {
						StartMS int64 `json:"startMs"`
					} `json:"subtitleMatches"`
				} `json:"items"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(rCam.Stdout), &camEnv)
		if camEnv.Data.Count != 1 || camEnv.Data.Items[0].Filepath != fullFilePath || len(camEnv.Data.Items[0].SubtitleMatches) == 0 || camEnv.Data.Items[0].SubtitleMatches[0].StartMS != 1000 {
			t.Fatalf("expected Camera exposure only on full video @ 1000ms, got: %s", rCam.Stdout)
		}

		// Remove fullFilePath from temp disk -> search & tasks must NOT report it as available!
		if err := os.Remove(fullFilePath); err != nil {
			t.Fatalf("remove temp fullFilePath: %v", err)
		}
		rAfterDel := runCLI(t, cliBin, nil, "search", "--json", "--config", cfgPath, "--", "Shutter priority")
		if rAfterDel.ExitCode != 0 {
			t.Fatalf("search after delete failed: %s", rAfterDel.Stdout)
		}
		var delEnv struct {
			Data struct {
				Items []struct {
					Filepath   string `json:"filepath"`
					FileExists bool   `json:"fileExists"`
				} `json:"items"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(rAfterDel.Stdout), &delEnv)
		for _, item := range delEnv.Data.Items {
			if item.Filepath == fullFilePath && item.FileExists {
				t.Fatalf("deleted file %s was erroneously reported as fileExists=true", fullFilePath)
			}
		}
		rTaskAfterDel := runCLI(t, cliBin, nil, "tasks", "--json", "--config", cfgPath, fullTaskID)
		if rTaskAfterDel.ExitCode != 0 || !strings.Contains(rTaskAfterDel.Stdout, `"exists":false`) || !strings.Contains(rTaskAfterDel.Stdout, `"PRIMARY_FILE_MISSING"`) {
			t.Fatalf("tasks after delete should report file.exists=false and PRIMARY_FILE_MISSING: %s", rTaskAfterDel.Stdout)
		}
		t.Logf("library search & missing file verification OK")
	})

	// =========================================================================
	// 5b. Real multi-resolution quality cap verification (HLS 360p + 720p)
	// =========================================================================
	t.Run("MultiResolutionQualityCap", func(t *testing.T) {
		hlsURL := fx.server.URL + "/multires.html"

		// Request --quality 240p -> neither 360p nor 720p satisfies <= 240p -> QUALITY_UNAVAILABLE (exit 4)
		before := taskCount(t, cliBin, cfgPath)
		failRes := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath, "--quality", "240p", "--", hlsURL)
		if failRes.ExitCode != 4 || !strings.Contains(failRes.Stdout, `"QUALITY_UNAVAILABLE"`) {
			t.Fatalf("expected QUALITY_UNAVAILABLE (exit 4) for 240p cap, got rc=%d out=%s", failRes.ExitCode, failRes.Stdout)
		}
		if taskCount(t, cliBin, cfgPath) != before {
			t.Fatalf("QUALITY_UNAVAILABLE must not enqueue any task")
		}

		// Request --quality 480p -> must select 360p (highest known <= 480p), NOT 720p!
		qDir := filepath.Join(outRoot, "quality-cap")
		okRes := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath, "--quality", "480p", "--output", qDir, "--", hlsURL)
		if okRes.ExitCode != 0 {
			t.Fatalf("expected 480p cap download to succeed, got rc=%d out=%s err=%s", okRes.ExitCode, okRes.Stdout, okRes.Stderr)
		}
		var qEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				TaskID         string `json:"taskId"`
				SelectedOption struct {
					Resolution      int  `json:"resolution"`
					ResolutionKnown bool `json:"resolutionKnown"`
				} `json:"selectedOption"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(okRes.Stdout), &qEnv)
		if !qEnv.Ok || !qEnv.Data.SelectedOption.ResolutionKnown || qEnv.Data.SelectedOption.Resolution != 360 {
			t.Fatalf("expected known 360p selection under 480p cap, got: %s", okRes.Stdout)
		}
		doneEnv := pollTaskDone(t, cliBin, cfgPath, qEnv.Data.TaskID)
		data := doneEnv["data"].(map[string]any)
		if data["status"] != "done" {
			t.Fatalf("expected 360p HLS task done, got %+v", data)
		}
		t.Logf("multi-res quality cap verified: 240p rejected, 480p selected 360p and finished (%s)", qEnv.Data.TaskID)
	})

	// =========================================================================
	// 5c. Audio-only MP3 extraction + built-in `tasks --wait` against real v2.8.0 engine
	// =========================================================================
	t.Run("AudioOnlyMP3AndTasksWait", func(t *testing.T) {
		audioURL := fx.server.URL + "/audio.html"
		audioDir := filepath.Join(outRoot, "audio-mp3")

		subRes := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath, "--audio-format", "mp3", "--output", audioDir, "--", audioURL)
		if subRes.ExitCode != 0 {
			t.Fatalf("download --audio-format mp3 failed (rc=%d): %s %s", subRes.ExitCode, subRes.Stdout, subRes.Stderr)
		}
		var dlEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				TaskID         string `json:"taskId"`
				SelectedOption struct {
					Kind    string `json:"kind"`
					Convert string `json:"convert"`
				} `json:"selectedOption"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(subRes.Stdout), &dlEnv); err != nil {
			t.Fatalf("decode audio download: %v", err)
		}
		if !dlEnv.Ok || dlEnv.Data.TaskID == "" || dlEnv.Data.SelectedOption.Kind != "audio" || dlEnv.Data.SelectedOption.Convert != "mp3" {
			t.Fatalf("unexpected audio download payload: %s", subRes.Stdout)
		}

		// Use built-in `tasks --wait` instead of external polling loop.
		waitRes := runCLI(t, cliBin, nil, "tasks", "--wait", "--poll-interval", "200ms", "--wait-timeout", "60s", "--json", "--config", cfgPath, dlEnv.Data.TaskID)
		if waitRes.ExitCode != 0 {
			t.Fatalf("tasks --wait failed (rc=%d): %s %s", waitRes.ExitCode, waitRes.Stdout, waitRes.Stderr)
		}
		var taskEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				Status string `json:"status"`
				File   struct {
					Path   string `json:"path"`
					Exists bool   `json:"exists"`
					Size   int64  `json:"size"`
				} `json:"file"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(waitRes.Stdout), &taskEnv); err != nil {
			t.Fatalf("decode tasks --wait: %v", err)
		}
		if !taskEnv.Ok || taskEnv.Data.Status != "done" || !taskEnv.Data.File.Exists || taskEnv.Data.File.Size <= 0 {
			t.Fatalf("audio task did not finish cleanly via tasks --wait: %s", waitRes.Stdout)
		}
		if !strings.EqualFold(filepath.Ext(taskEnv.Data.File.Path), ".mp3") {
			t.Fatalf("expected .mp3 output file, got %s", taskEnv.Data.File.Path)
		}
		pm := ffprobeMedia(t, fx.ffprobeBin, taskEnv.Data.File.Path)
		if !pm.HasAudio || pm.HasVideo || math.Abs(pm.Duration-4.0) > 0.5 {
			t.Fatalf("expected ~4s audio-only MP3, got %+v (%s)", pm, taskEnv.Data.File.Path)
		}
		t.Logf("audio MP3 + tasks --wait verified: taskId=%s duration=%.3fs size=%d path=%s",
			dlEnv.Data.TaskID, pm.Duration, taskEnv.Data.File.Size, taskEnv.Data.File.Path)
	})

	// =========================================================================
	// 6. Invalid range + Post-submission disconnect (SUBMISSION_UNKNOWN, no duplicate!)
	// =========================================================================
	t.Run("InvalidRangeAndPostSubmitDisconnectNoDuplicate", func(t *testing.T) {
		before := taskCount(t, cliBin, cfgPath)

		// Inverted range 10..6 -> exit 2 INVALID_RANGE
		badRange := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath, "--start", "10", "--end", "6", "--", fx.lessonURL)
		if badRange.ExitCode != 2 || !strings.Contains(badRange.Stdout, `"INVALID_RANGE"`) {
			t.Fatalf("expected INVALID_RANGE (exit 2), got rc=%d out=%s", badRange.ExitCode, badRange.Stdout)
		}
		if taskCount(t, cliBin, cfgPath) != before {
			t.Fatalf("invalid range must not create any task")
		}

		// Start a cut-off proxy in front of real sift-engine that forwards `download` RPC to the real engine
		// and then abruptly closes the client connection before returning the response.
		proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		proxyPort := proxyLn.Addr().(*net.TCPAddr).Port
		upstreamClient := &http.Client{Transport: &http.Transport{Proxy: nil}}
		var dlForwardedCount int
		var mu sync.Mutex

		proxySrv := &http.Server{
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				targetURL := fmt.Sprintf("http://127.0.0.1:%d%s", port, r.URL.RequestURI())
				if r.URL.Path == "/api/events" {
					upReq, _ := http.NewRequestWithContext(r.Context(), r.Method, targetURL, nil)
					upReq.Header = r.Header.Clone()
					upResp, err := upstreamClient.Do(upReq)
					if err != nil {
						http.Error(w, err.Error(), http.StatusBadGateway)
						return
					}
					defer upResp.Body.Close()
					for k, vv := range upResp.Header {
						for _, v := range vv {
							w.Header().Add(k, v)
						}
					}
					w.WriteHeader(upResp.StatusCode)
					flusher, _ := w.(http.Flusher)
					buf := make([]byte, 4096)
					for {
						n, rerr := upResp.Body.Read(buf)
						if n > 0 {
							_, _ = w.Write(buf[:n])
							if flusher != nil {
								flusher.Flush()
							}
						}
						if rerr != nil {
							return
						}
					}
				}

				bodyBytes, _ := io.ReadAll(r.Body)
				var rpc struct {
					Method string `json:"method"`
				}
				_ = json.Unmarshal(bodyBytes, &rpc)

				upReq, _ := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bytes.NewReader(bodyBytes))
				upReq.Header = r.Header.Clone()
				upResp, err := upstreamClient.Do(upReq)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadGateway)
					return
				}
				defer upResp.Body.Close()

				if rpc.Method == "download" {
					mu.Lock()
					dlForwardedCount++
					mu.Unlock()
					// Drain upstream response so engine definitely finished creating the task, then hijack & close!
					_, _ = io.Copy(io.Discard, upResp.Body)
					if hj, ok := w.(http.Hijacker); ok {
						if conn, _, herr := hj.Hijack(); herr == nil {
							_ = conn.Close()
							return
						}
					}
					return
				}

				for k, vv := range upResp.Header {
					for _, v := range vv {
						w.Header().Add(k, v)
					}
				}
				w.WriteHeader(upResp.StatusCode)
				_, _ = io.Copy(w, upResp.Body)
			}),
		}
		go func() { _ = proxySrv.Serve(proxyLn) }()
		t.Cleanup(func() { _ = proxySrv.Close() })

		discDir := filepath.Join(outRoot, "disconnect")
		discRes := runCLI(t, cliBin, map[string]string{
			"SIFT_PORT":  strconv.Itoa(proxyPort),
			"SIFT_TOKEN": token,
		}, "download", "--json", "--output", discDir, "--", fx.lessonURL)

		if discRes.ExitCode != 5 || !strings.Contains(discRes.Stdout, `"SUBMISSION_UNKNOWN"`) || !strings.Contains(discRes.Stdout, `"retryable":false`) {
			t.Fatalf("expected non-retryable SUBMISSION_UNKNOWN (exit 5), got rc=%d out=%s err=%s", discRes.ExitCode, discRes.Stdout, discRes.Stderr)
		}

		mu.Lock()
		gotForwards := dlForwardedCount
		mu.Unlock()
		if gotForwards != 1 {
			t.Fatalf("sift-cli must NEVER auto-retry download; saw %d forwarded download RPCs", gotForwards)
		}

		// Verify via real engine tasks that exactly 1 new task exists (zero duplicate submission!)
		after := taskCount(t, cliBin, cfgPath)
		if after != before+1 {
			t.Fatalf("expected exactly 1 task created on real engine after disconnect, before=%d after=%d", before, after)
		}

		// Verify --request-id engine-side idempotency: retrying with the same --request-id returns the exact same taskId with 0 duplicates!
		idemDir := filepath.Join(outRoot, "idempotent")
		reqID := "e2e-idem-key-2026"
		r1 := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath, "--request-id", reqID, "--output", idemDir, "--", fx.lessonURL)
		if r1.ExitCode != 0 {
			t.Fatalf("idempotent download #1 failed: rc=%d out=%s", r1.ExitCode, r1.Stdout)
		}
		r2 := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath, "--request-id", reqID, "--output", idemDir, "--", fx.lessonURL)
		if r2.ExitCode != 0 {
			t.Fatalf("idempotent download #2 failed: rc=%d out=%s", r2.ExitCode, r2.Stdout)
		}
		var e1, e2 struct {
			Data struct {
				TaskID          string `json:"taskId"`
				ClientRequestID string `json:"clientRequestId"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(r1.Stdout), &e1)
		_ = json.Unmarshal([]byte(r2.Stdout), &e2)
		if e1.Data.TaskID == "" || e1.Data.TaskID != e2.Data.TaskID || e2.Data.ClientRequestID != reqID {
			t.Fatalf("expected identical taskId for duplicate --request-id: #1=%+v #2=%+v", e1.Data, e2.Data)
		}
		if taskCount(t, cliBin, cfgPath) != after+1 {
			t.Fatalf("expected exactly 1 task added across two identical --request-id calls")
		}
		t.Logf("post-submit disconnect & --request-id idempotency verified: SUBMISSION_UNKNOWN (exit 5), forwarded=%d, idem taskId=%s", gotForwards, e1.Data.TaskID)
	})

	// =========================================================================
	// 7. Sift v2.8.1 Deep Subtitle Search (5-cue truncation -> --all-subtitles & --history-id)
	// =========================================================================
	t.Run("DeepSubtitleSearchV281", func(t *testing.T) {
		manyURL := fx.server.URL + "/manycues.html"
		manyDir := filepath.Join(outRoot, "many-cues")
		dlRes := runCLI(t, cliBin, nil, "download", "--json", "--config", cfgPath, "--subtitle", "--output", manyDir, "--", manyURL)
		if dlRes.ExitCode != 0 {
			t.Fatalf("download manycues failed: rc=%d out=%s err=%s", dlRes.ExitCode, dlRes.Stdout, dlRes.Stderr)
		}
		var dlEnv struct {
			Data struct {
				TaskID string `json:"taskId"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(dlRes.Stdout), &dlEnv)
		waitRes := runCLI(t, cliBin, nil, "tasks", "--wait", "--poll-interval", "200ms", "--wait-timeout", "60s", "--json", "--config", cfgPath, dlEnv.Data.TaskID)
		if waitRes.ExitCode != 0 {
			t.Fatalf("tasks --wait manycues failed: rc=%d out=%s", waitRes.ExitCode, waitRes.Stdout)
		}
		var taskEnv struct {
			Data struct {
				Status    string `json:"status"`
				HistoryID int64  `json:"historyId"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(waitRes.Stdout), &taskEnv)
		if taskEnv.Data.Status != "done" || taskEnv.Data.HistoryID <= 0 {
			t.Fatalf("expected done task with historyId > 0, got: %s", waitRes.Stdout)
		}

		// Default search returns 5 cues and marks subtitleMatchesTruncated=true
		rDefault := runCLI(t, cliBin, nil, "search", "--json", "--config", cfgPath, "--", "Aperture lesson")
		if rDefault.ExitCode != 0 {
			t.Fatalf("search default failed: %s", rDefault.Stdout)
		}
		var defEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				Items []struct {
					HistoryID                int64 `json:"historyId"`
					SubtitleMatches          []any `json:"subtitleMatches"`
					SubtitleMatchesTruncated bool  `json:"subtitleMatchesTruncated"`
				} `json:"items"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(rDefault.Stdout), &defEnv)
		if !defEnv.Ok || len(defEnv.Data.Items) != 1 || len(defEnv.Data.Items[0].SubtitleMatches) != 5 || !defEnv.Data.Items[0].SubtitleMatchesTruncated {
			t.Fatalf("expected 5 truncated cues on default search, got: %s", rDefault.Stdout)
		}

		// --all-subtitles expands all 7 cues and clears truncation
		rAll := runCLI(t, cliBin, nil, "search", "--json", "--all-subtitles", "--config", cfgPath, "--", "Aperture lesson")
		if rAll.ExitCode != 0 {
			t.Fatalf("search --all-subtitles failed: %s", rAll.Stdout)
		}
		var allEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				Items []struct {
					SubtitleMatches          []any `json:"subtitleMatches"`
					SubtitleMatchesTruncated bool  `json:"subtitleMatchesTruncated"`
				} `json:"items"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(rAll.Stdout), &allEnv)
		if !allEnv.Ok || len(allEnv.Data.Items) != 1 || len(allEnv.Data.Items[0].SubtitleMatches) != 7 || allEnv.Data.Items[0].SubtitleMatchesTruncated {
			t.Fatalf("expected 7 expanded cues without truncation, got: %s", rAll.Stdout)
		}

		// --history-id fetches all 7 cues directly via historySubtitleMatches RPC
		rDetail := runCLI(t, cliBin, nil, "search", "--json", "--history-id", strconv.FormatInt(taskEnv.Data.HistoryID, 10), "--config", cfgPath, "--", "Aperture lesson")
		if rDetail.ExitCode != 0 {
			t.Fatalf("search --history-id failed: %s", rDetail.Stdout)
		}
		var detEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				HistoryID       int64 `json:"historyId"`
				Count           int   `json:"count"`
				Truncated       bool  `json:"truncated"`
				SubtitleMatches []struct {
					Text       string `json:"text"`
					FileExists bool   `json:"fileExists"`
				} `json:"subtitleMatches"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(rDetail.Stdout), &detEnv)
		if !detEnv.Ok || detEnv.Data.HistoryID != taskEnv.Data.HistoryID || detEnv.Data.Count != 7 || detEnv.Data.Truncated || !detEnv.Data.SubtitleMatches[6].FileExists {
			t.Fatalf("expected 7 verified cues from --history-id, got: %s", rDetail.Stdout)
		}
		t.Logf("v2.8.1 deep subtitle search verified: default=5 (truncated), --all-subtitles=7, --history-id=%d -> 7 cues", taskEnv.Data.HistoryID)
	})

	// =========================================================================
	// 8. Sift v2.8.1 Custom Naming + v2.8.2 Multi-Target Cloud Sync (Real rclone shim E2E)
	// =========================================================================
	t.Run("CustomNamingAndCloudSyncV282", func(t *testing.T) {
		// 8a. On unconfigured main engine: cloud status works cleanly and upload/download --cloud-upload fail fast with CLOUD_NOT_READY
		csRes := runCLI(t, cliBin, nil, "cloud", "status", "--json", "--config", cfgPath)
		if csRes.ExitCode != 0 || !strings.Contains(csRes.Stdout, `"ready":false`) {
			t.Fatalf("expected cloud status ready=false on unconfigured engine, got rc=%d out=%s", csRes.ExitCode, csRes.Stdout)
		}
		dlCloudFail := runCLI(t, cliBin, nil, "download", "--json", "--cloud-upload", "--config", cfgPath, "--", fx.lessonURL)
		if dlCloudFail.ExitCode != 4 || !strings.Contains(dlCloudFail.Stdout, `"CLOUD_NOT_READY"`) {
			t.Fatalf("expected CLOUD_NOT_READY (exit 4) for download --cloud-upload, got rc=%d out=%s", dlCloudFail.ExitCode, dlCloudFail.Stdout)
		}
		jobMiss := runCLI(t, cliBin, nil, "cloud", "status", "--job-id", "999", "--json", "--config", cfgPath)
		if jobMiss.ExitCode != 5 || !strings.Contains(jobMiss.Stdout, `"CLOUD_JOB_NOT_FOUND"`) {
			t.Fatalf("expected CLOUD_JOB_NOT_FOUND (exit 5), got rc=%d out=%s", jobMiss.ExitCode, jobMiss.Stdout)
		}

		// 8b. Spin up a second isolated engine with v2.8.1 custom naming + local rclone shim to verify real upload & wait!
		remoteDest := filepath.Join(t.TempDir(), "remote-dest")
		_ = os.MkdirAll(remoteDest, 0o755)
		shimPath := filepath.Join(t.TempDir(), "fake-rclone.sh")
		shimScript := fmt.Sprintf(`#!/bin/sh
set -eu
DEST_ROOT=%q
for arg in "$@"; do
  case "$arg" in
    version) echo "rclone v1.68.0-test"; exit 0 ;;
    listremotes) echo "testremote: local"; exit 0 ;;
  esac
done
# Parse copy / copyto args after "--"
while [ "$#" -gt 0 ]; do
  if [ "$1" = "--" ]; then shift; break; fi
  shift
done
SRC="$1"
TGT="${2#testremote:}"
OUT="$DEST_ROOT/$TGT"
if [ -d "$SRC" ]; then
  mkdir -p "$OUT"
  cp -R "$SRC"/. "$OUT"/
else
  mkdir -p "$(dirname "$OUT")"
  cp "$SRC" "$OUT"
fi
exit 0
`, remoteDest)
		if err := os.WriteFile(shimPath, []byte(shimScript), 0o755); err != nil {
			t.Fatal(err)
		}

		_, _, dataDir2, cfgPath2 := startRealEngineWithConfig(t, engineBin, map[string]any{
			"filename_template": "custom",
			"custom_filename":   "{title} [{quality}]",
			"subfolder":         "custom",
			"custom_subfolder":  "{platform}/{date}",
			"cloud_providers":   []string{"rclone"},
			"cloud_provider":    "rclone",
			"cloud_keep_local":  true,
			"rclone_bin":        shimPath,
			"rclone_remote":     "testremote",
			"rclone_base_path":  "SiftArchive",
		})

		// doctor reports custom naming + cloud ready WITHOUT leaking shimPath or "testremote"
		doc2 := runCLI(t, cliBin, nil, "doctor", "--json", "--config", cfgPath2)
		if doc2.ExitCode != 0 {
			t.Fatalf("doctor2 failed: rc=%d out=%s", doc2.ExitCode, doc2.Stdout)
		}
		if strings.Contains(doc2.Stdout, shimPath) || strings.Contains(doc2.Stdout, "testremote") {
			t.Fatalf("doctor2 leaked rclone host path or remote name: %s", doc2.Stdout)
		}
		if !strings.Contains(doc2.Stdout, `"customSubfolder":"{platform}/{date}"`) || !strings.Contains(doc2.Stdout, `"readyProviders":["rclone"]`) {
			t.Fatalf("doctor2 missing custom naming or rclone readiness: %s", doc2.Stdout)
		}

		// Download inside the engine's download_dir so server-side isManagedOutputPath authorizes cloud upload
		managedSubdir := filepath.Join(dataDir2, "default-downloads", "cloud-e2e")
		dl2 := runCLI(t, cliBin, nil, "download", "--json", "--subtitle", "--output", managedSubdir, "--config", cfgPath2, "--", fx.lessonURL)
		if dl2.ExitCode != 0 {
			t.Fatalf("download2 failed: rc=%d out=%s", dl2.ExitCode, dl2.Stdout)
		}
		var dl2Env struct {
			Data struct {
				TaskID string `json:"taskId"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(dl2.Stdout), &dl2Env)
		w2 := runCLI(t, cliBin, nil, "tasks", "--wait", "--poll-interval", "200ms", "--wait-timeout", "60s", "--json", "--config", cfgPath2, dl2Env.Data.TaskID)
		if w2.ExitCode != 0 {
			t.Fatalf("tasks --wait2 failed: rc=%d out=%s", w2.ExitCode, w2.Stdout)
		}
		var t2Env struct {
			Data struct {
				Status string `json:"status"`
				File   struct {
					Path   string `json:"path"`
					Exists bool   `json:"exists"`
				} `json:"file"`
				PackageDir string `json:"packageDir"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(w2.Stdout), &t2Env)
		today := time.Now().Format("2006-01-02")
		if t2Env.Data.Status != "done" || !t2Env.Data.File.Exists || !strings.Contains(t2Env.Data.PackageDir, today) {
			t.Fatalf("expected v2.8.1 custom date subfolder (%s) and existing file, got: %s", today, w2.Stdout)
		}

		// Upload completed task to rclone via `sift-cli cloud upload --task` and wait via `cloud status --wait`
		upRes := runCLI(t, cliBin, nil, "cloud", "upload", "--json", "--task", dl2Env.Data.TaskID, "--provider", "rclone", "--config", cfgPath2)
		if upRes.ExitCode != 0 {
			t.Fatalf("cloud upload failed: rc=%d out=%s err=%s", upRes.ExitCode, upRes.Stdout, upRes.Stderr)
		}
		var upEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				JobID     int64 `json:"jobId"`
				Count     int   `json:"count"`
				KeepLocal bool  `json:"keepLocal"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(upRes.Stdout), &upEnv)
		if !upEnv.Ok || upEnv.Data.JobID <= 0 || upEnv.Data.Count != 1 || !upEnv.Data.KeepLocal {
			t.Fatalf("unexpected cloud upload response: %s", upRes.Stdout)
		}

		cwRes := runCLI(t, cliBin, nil, "cloud", "status", "--wait", "--job-id", strconv.FormatInt(upEnv.Data.JobID, 10), "--poll-interval", "100ms", "--wait-timeout", "30s", "--json", "--config", cfgPath2)
		if cwRes.ExitCode != 0 {
			t.Fatalf("cloud status --wait failed: rc=%d out=%s", cwRes.ExitCode, cwRes.Stdout)
		}
		var cwEnv struct {
			Ok   bool `json:"ok"`
			Data struct {
				Status     string `json:"status"`
				RemotePath string `json:"remotePath"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(cwRes.Stdout), &cwEnv)
		if !cwEnv.Ok || cwEnv.Data.Status != "done" {
			t.Fatalf("expected cloud upload job done, got: %s", cwRes.Stdout)
		}

		// Verify uploaded media actually exists in remoteDest AND local file was preserved!
		var uploadedFiles int
		_ = filepath.WalkDir(remoteDest, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				uploadedFiles++
			}
			return nil
		})
		if uploadedFiles < 2 {
			t.Fatalf("expected uploaded video + subtitle in remoteDest (%s), found %d files", remoteDest, uploadedFiles)
		}
		if _, err := os.Stat(t2Env.Data.File.Path); err != nil {
			t.Fatalf("local file was unexpectedly deleted despite keepLocal=true: %v", err)
		}
		t.Logf("v2.8.1 custom naming + v2.8.2 cloud upload & wait verified: pkg=%s jobId=%d uploadedFiles=%d localPreserved=true",
			t2Env.Data.PackageDir, upEnv.Data.JobID, uploadedFiles)
	})
}
