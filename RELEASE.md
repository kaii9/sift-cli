READY

# Sift CLI v0.4.1

[中文配置教程](https://github.com/kaii9/sift-cli/blob/v0.4.1/README.md#manual) · [English setup guide](https://github.com/kaii9/sift-cli/blob/v0.4.1/README.en.md#manual)

本次更新在发布包中提供中英文手动配置教程、可直接复制的 AI Agent 提示词、认证排错步骤，以及 B 站和 YouTube 只读探测示例。已有配置可继续使用。

Both READMEs now include manual setup, a copyable AI agent prompt, authentication troubleshooting and read-only Bilibili and YouTube checks. Existing configurations continue to work.

Sift CLI v0.4.1 · Sift Agent Skill v0.3.1 · Sift Engine v2.8.2 · JSON schema v1

---

# Sift CLI v0.4.0 Release & Acceptance Report

- **Date**: 2026-12-26
- **Repository**: [`kaii9/sift-cli`](https://github.com/kaii9/sift-cli) (public, MIT License)
- **CLI Version**: `0.4.0` (`schemaVersion: 1`, pure Go `1.25`, zero external dependencies, `CGO_ENABLED=0`)
- **Minimum / Recommended Sift Engine**: `>= 2.7.0` / **`2.8.2`** ([`kaii9/sift-download-every-link`](https://github.com/kaii9/sift-download-every-link), tested against `main@5a4340e`)
- **Tested Sift Engine Build**: `kaii9/sift-download-every-link` **`2.8.2`** (`5a4340e`, freshly built `link-downloader/pan/bin/sift-engine`) covering v2.8.1 custom naming rules & `historySubtitleMatches` plus v2.8.2 unified multi-target `CloudSyncService` (Google Drive / Quark Drive / rclone), `cookies.txt` fallback, loopback proxy bypass, and cross-platform filename resolution.
  - No code from `link-downloader` was copied into `sift-cli`.
- **Paired Skill**: `kaii9/sift-skill` v0.3.0 (`skills/sift/SKILL.md`, contract v1)

## What's New in v0.4.0 (Sift v2.8.1 + v2.8.2 Alignment)

- **`doctor --json` naming & cloud diagnostics**:
  - Surfaces v2.8.1 naming rules (`filenameTemplate`, `customFilename`, `subfolder`, `customSubfolder`) inside `engineSettings`.
  - Surfaces sanitized v2.8.2 `cloud` summary (`enabled`, `keepLocal`, `ready`, `supportsDir`, `selectedProviders`, `readyProviders`, `activeJobs`) while strictly discarding emails, nicknames, UIDs, rclone remote lists, and local rclone binary/config paths.
- **`search --all-subtitles` & `--history-id <ID>` (v2.8.1)**:
  - Marks 5-cue truncated `historyList` matches with `subtitleMatchesTruncated: true`.
  - Expands truncated items (`--all-subtitles`) or queries a single recording directly (`--history-id <ID>`) up to 100 matching cues via `historySubtitleMatches`, with clean fallbacks (`SUBTITLE_EXPAND_UNSUPPORTED` / `SUBTITLE_DETAIL_UNSUPPORTED`) on older `< 2.8.1` engines.
- **`cloud status` & `cloud upload` (v2.8.2)**:
  - `sift-cli cloud status [--job-id <ID>] [--wait] [--json]`: sanitized multi-target cloud readiness & job polling (`WAIT_TIMEOUT` on expiry, `CLOUD_UNSUPPORTED` on `< 2.8.2`).
  - `sift-cli cloud upload (--task <TASK_ID> | --path <PATH>) [--provider gdrive,quark,rclone] [--keep-local=true|false] [--json]`: submits managed uploads once via `CallSubmitRPC` (`SUBMISSION_UNKNOWN` disconnect safety, `keepLocal: true` default, `CLOUD_NOT_READY` preflight).
- **`download --cover` & `--cloud-upload`**:
  - Opt-in cover thumbnail saving and opt-in post-download cloud archiving (default `false`; preflights `cloudStatus.ready` on v2.8.2+ and warns `CLOUD_DELETE_LOCAL_ENABLED` if Sift's `keepLocal` is false).
- **CI modernization**: Upgraded GitHub Actions workflows to `actions/checkout@v6` and `actions/setup-go@v6` (`cache: false`), eliminating Node 20 deprecation warnings.

## Verification Commands & Evidence

### 1. Unit Tests, Race Detector, Vet, and Formatting (macOS arm64, Go 1.25)

```bash
gofmt -l .
go vet ./...
go test -race -count=1 ./...
```

- **Result**: PASS (`internal/commands`, `internal/config`, `internal/engine`, `internal/output` — all unit tests PASS including v2.8.1/v2.8.2 naming/cloud PII-isolation, `--history-id`/`--all-subtitles`, `--cover`/`--cloud-upload`, and `cloud status`/`cloud upload` tests; 0 race findings, 0 vet issues, 0 formatting diffs).

### 2. Real Sift Engine v2.8.2 Integration Suite (macOS arm64)

```bash
SIFT_ENGINE_BIN=/path/to/sift-engine go test -tags=integration -v -count=1 ./integration/...
```

- **Result**: **PASS** (`TestX01RealEngineEndToEndAcceptance`, 20.14s — **10/10 subtests**):
  1. `DoctorAndAuthErrors`: Verified `engineVersion=2.8.2`, full `capabilities`, `engineSettings` (`maxConcurrent=3`, `naming=title_quality/none`), `cloudReady=false`, zero token echo, empty-library `subtitleSearch="supported"`, and exit `3` on missing/wrong token, stopped port, and `0644` config.
  2. `InspectOnlyNoQueueMutation`: `lesson.html` → `video_page` (`acceptedInV1=true`), `Workshop.mp4` → `direct_file` (`acceptedInV1=false`), `inspect --probe` on `multires.html` returned 2 known-res options with task count `0 -> 0`.
  3. `FullVideoWithSubtitles`: Downloaded full MP4 matched source `Workshop.mp4` byte-for-byte (`SHA-256: 0594c23088796552...`) with `.en.srt` delivered.
  4. `PreciseClip6To10WithAlignedSubtitlesAndConcurrentNoise`: Independent `ffprobe` measured `4.000s`, frame diff `0.83` (vs `14.52`), and aligned `.en.srt` contained solely `00:00:00,000 --> 00:00:04,000` `Shutter priority`.
  5. `LibrarySubtitleSearchAndMissingFile`: Verified full (`6000ms`), clip (`0..4000ms`), and missing-file detection (`fileExists=false` + `PRIMARY_FILE_MISSING`).
  6. `MultiResolutionQualityCap`: `240p` rejected with `QUALITY_UNAVAILABLE` (exit `4`); `480p` selected `360p` and completed.
  7. `AudioOnlyMP3AndTasksWait`: `--audio-format mp3` + `tasks --wait` verified via `ffprobe` (`4.040s` audio-only `.mp3`, `39022` bytes).
  8. `InvalidRangeAndPostSubmitDisconnectNoDuplicate`: Inverted range rejected (`INVALID_RANGE` exit `2`); real cut-off proxy returned `SUBMISSION_UNKNOWN` (exit `5`, `retryable: false`, `forwarded=1`); duplicate `--request-id` returned identical `taskId`.
  9. `DeepSubtitleSearchV281`: Downloaded 7-cue video (`manycues.html`); default `search` returned 5 cues + `subtitleMatchesTruncated=true`; `--all-subtitles` expanded to all 7 cues (`truncated=false`); `--history-id` returned all 7 cues with `fileExists=true`.
  10. `CustomNamingAndCloudSyncV282`: Verified `cloud status` + `CLOUD_NOT_READY` + `CLOUD_JOB_NOT_FOUND` guardrails on unconfigured engine; on isolated custom-naming + local `rclone` shim engine verified `doctor` (zero host path/remote leak), nested `{platform}/{date}` package dir creation, real `cloud upload --task` (`keepLocal=true`) + `cloud status --wait` (`status="done"`), uploaded MP4+SRT in remote destination, and preserved local files.

### 3. Platform Verification Matrix

Built via `./scripts/build-release.sh` (and `.github/workflows/release.yml` on tag push):

| Target | Artifact | Build / CI Status | Native Runtime Verification Status |
| --- | --- | --- | --- |
| macOS Apple Silicon (`darwin/arm64`) | `sift-cli_0.4.0_darwin_arm64.tar.gz` | Verified locally + `macos-latest` CI | **Runtime-verified** (10/10 real Sift Engine v2.8.2 E2E + 8/8 clean-session Skill v0.3.0 verification) |
| macOS Intel (`darwin/amd64`) | `sift-cli_0.4.0_darwin_amd64.tar.gz` | Cross-compiled in CI | **Cross-compile only** (not natively run on Intel Mac hardware) |
| Windows x64 (`windows/amd64`) | `sift-cli_0.4.0_windows_amd64.zip` | `windows-latest` unit/race/smoke CI + cross-compile | **Unit/smoke CI verified; NOT natively E2E-verified against Windows Sift Engine** |
| Windows ARM64 (`windows/arm64`) | `sift-cli_0.4.0_windows_arm64.zip` | Cross-compiled in CI | **Cross-compile only** (not natively run on Windows ARM64 hardware) |
| Linux x64 (`linux/amd64`) | `sift-cli_0.4.0_linux_amd64.tar.gz` | `ubuntu-latest` unit/race/smoke CI + cross-compile | **Unit/smoke CI verified; NOT natively E2E-verified against Linux headless Sift Engine** |
| Linux ARM64 (`linux/arm64`) | `sift-cli_0.4.0_linux_arm64.tar.gz` | Cross-compiled in CI | **Cross-compile only** (not natively run on Linux ARM64 hardware) |

## Known Limitations

1. **Non-macOS-arm64 native E2E**: Windows x64 and Linux headless have CI unit/race/smoke coverage and cross-compiled archives, but have not been natively E2E-run against physical Windows/Linux Sift Engine hosts.
2. **Desktop-only v2.8.1/v2.8.2 features**: Browser extension pairing/handoff, favorite collection import/auto-sync, cloud provider OAuth/rclone configuration, and interactive subtitle-click playback remain desktop-only (blocked over HTTP RPC by Sift Engine design).
