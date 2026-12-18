READY

# Sift CLI v0.3.0 Release & Acceptance Report

- **Date**: 2026-12-18
- **Repository**: `kaii9/sift-cli` (private; visibility MUST remain private until `kaii9` explicitly approves public release)
- **CLI Version**: `0.3.0` (`schemaVersion: 1`, pure Go `1.25.4`, zero external dependencies, `CGO_ENABLED=0`)
- **Minimum / Recommended Sift Engine**: `>= 2.7.0` / **`2.8.0`** ([`kaii9/sift@v2.8.0`](https://github.com/kaii9/sift/releases/tag/v2.8.0), commit `3c575d8`)
- **Tested Sift Engine Build**: `kaii9/sift` **`2.8.0`** (`3c575d8`, freshly built `link-downloader/pan/bin/sift-engine`) with full P1 + v2.8.0 capabilities (`capabilities`, `clientRequestId`, read-only & isolated `parse`, `resolutionKnown`, `subtitleStatus`, 3-min sanitized parse cache, multi-conn native streams, concurrent subtitle/danmaku post-processing, Tailscale companion `127.0.0.1` loopback listener, and global `speed_limit_kbps`).
  - No code from `link-downloader` was copied into `sift-cli`.
- **Paired Skill**: `kaii9/sift-skill` v0.2.0 (`skills/sift/SKILL.md`, contract v1)

## Completed Milestones

- **C01**: Fixed `127.0.0.1` loopback transport, proxy bypass, redirect rejection, `0600` config file enforcement, `SIFT_TOKEN` env override, disallowed `--token` CLI flag, token scrubbing, `doctor` (`ping`), `version`, exit codes `0/2/3/4/5`, frozen `contracts/v1/contract.md` and golden fixtures.
- **C02**: `inspect` (pure `detectLinks` classification, zero webpage fetch/queuing), `tasks` (queue + single-ID filter + primary/attachment disk verification + `SUBTITLE_MISSING` / `PRIMARY_FILE_MISSING` warnings + `TASK_NOT_FOUND`), `search` (`historyList` + `subtitleMatches` + `startMs`/`endMs` + `fileExists` + `historyFacets` subtitle-capability detection).
- **C03**: SSE-first `/api/events` subscription (16 MiB scanner buffer + `ready` sync + strict `jobId` filtering against concurrent events) → `parse` → quality-cap selection (known resolutions only under `--quality`; engine preferred option when omitted; `resolutionKnown` reporting) → paired finite `--start`/`--end` range validation & duration bounds → single-attempt `download` with `saveDanmaku: false`, `cloudUpload: false`, and non-retryable `SUBMISSION_UNKNOWN` (exit `5`) on post-submit disconnect.
- **C04 (v0.2.0)**: `capabilities` RPC consumption in `doctor` and empty-library `search`; `inspect --probe` read-only format/duration/subtitle preview guarded by `readOnlyParse`; `--request-id` idempotency key deduplicated by engine; `isolateEvents: true` parse isolation from desktop UI; and rich `subtitleStatus` / `engineWarnings` surfacing in `tasks`.
- **v0.3.0 (Sift v2.8.0 Alignment)**:
  - `doctor --json` surfaces non-sensitive `engineSettings` (`maxConcurrent`, `speedLimitKbps`) via `settingsGet` while strictly ignoring proxy/cookie/API-key secrets; `version --json` adds `recommendedEngineVersion: "2.8.0"`.
  - `download --audio` / `--audio-format <best|mp3|aac|opus>` for audio-only & MP3 extraction (mutually exclusive with `--quality`).
  - `tasks --wait [--poll-interval <dur>] [--wait-timeout <dur>] <TASK_ID>` built-in safe polling with disk verification and non-fatal `WAIT_TIMEOUT` warning (keeping `download` single-shot with zero `SUBMISSION_UNKNOWN` ambiguity).
  - Full 6-target release matrix matching Sift v2.8.0 (`darwin/arm64`, `darwin/amd64`, `windows/amd64`, `windows/arm64`, `linux/amd64`, `linux/arm64`) in `scripts/build-release.sh`, `.github/workflows/ci.yml`, and automated tag `.github/workflows/release.yml`.
- **X01 + S02 (Re-verified on Sift v2.8.0)**: 8/8 real-engine integration subtests PASS and 10/10 clean-session Skill behavioral checks PASS against live Sift Engine `2.8.0`.

## Verification Commands & Evidence

### 1. Unit Tests, Race Detector, Vet, and Formatting (macOS arm64, Go 1.25.4)

```bash
gofmt -l .
go vet ./...
go test -race -count=1 ./...
```

- **Result**: PASS (`internal/commands`, `internal/config`, `internal/engine`, `internal/output` — all unit tests PASS including v2.8.0 `engineSettings` secret-isolation, `--audio`/`--audio-format`, and `tasks --wait` tests; 0 race findings, 0 vet issues, 0 formatting diffs).

### 2. Real Sift Engine v2.8.0 Integration Suite (X01, macOS arm64)

```bash
SIFT_ENGINE_BIN=/path/to/sift-engine go test -tags=integration -v -count=1 ./integration/...
```

- **Result**: **PASS** (`TestX01RealEngineEndToEndAcceptance`, 12.92s — 8/8 subtests):
  - `DoctorAndAuthErrors`: `doctor` verified `engineVersion=2.8.0`, full `capabilities`, and `engineSettings` (`maxConcurrent=3`, `speedLimitKbps=0`) with zero token echo; empty-library `search` confirmed `subtitleSearch="supported"`; missing/wrong token, stopped port, and `0644` config all exited `3`.
  - `InspectOnlyNoQueueMutation`: `lesson.html` → `video_page` (`acceptedInV1=true`), `Workshop.mp4` → `direct_file` (`acceptedInV1=false`), `inspect --probe` on `multires.html` returned 2 known-res options (`360p`/`720p`) with task count `0 -> 0`.
  - `FullVideoWithSubtitles`: Downloaded full MP4 matched source `Workshop.mp4` byte-for-byte (`SHA-256: 0594c23088796552...`); `.en.srt` delivered with both `Camera exposure` and `Shutter priority`.
  - `PreciseClip6To10WithAlignedSubtitlesAndConcurrentNoise`: Concurrent `other.html` parse ignored cleanly via `jobId`; independent `ffprobe` measured `4.000s` (video + audio); RGB frame at clip `0.5s` matched source `6.5s` (`meanAbsDiff = 0.83` vs source `0.5s` `14.52`); aligned `.en.srt` contained solely `00:00:00,000 --> 00:00:04,000` `Shutter priority`.
  - `LibrarySubtitleSearchAndMissingFile`: `Shutter priority` matched full video at `startMs=6000` and clip at `startMs=0, endMs=4000`; `Camera exposure` matched only full video at `startMs=1000`; after deleting the full MP4 on disk, both `search` and `tasks` reported `fileExists=false` (plus `PRIMARY_FILE_MISSING`).
  - `MultiResolutionQualityCap`: Local 360p+720p HLS fixture rejected `--quality 240p` with `QUALITY_UNAVAILABLE` (exit `4`, 0 tasks) and selected `360p` (`resolutionKnown=true`) under `--quality 480p`, completing cleanly.
  - `AudioOnlyMP3AndTasksWait`: Local HLS fixture with separate AAC audio stream downloaded via `--audio-format mp3`, awaited via built-in `tasks --wait --poll-interval 200ms --wait-timeout 60s --json`, and verified with independent `ffprobe` (`duration=4.040s`, audio-only `.mp3`, `size=39022`, `file.exists=true`).
  - `InvalidRangeAndPostSubmitDisconnectNoDuplicate`: `--start 10 --end 6` rejected with `INVALID_RANGE` (exit `2`, 0 tasks); real TCP disconnect proxy cutting the connection after `download` reached `sift-engine` returned `SUBMISSION_UNKNOWN` (exit `5`, `retryable: false`), forwarded exactly `1` `download` RPC; two identical `--request-id` calls returned the exact same `taskId` with zero duplicates.

### 3. Release Packaging & Platform Verification Matrix (`dist/v0.3.0/`)

Built via `./scripts/build-release.sh` (re-built cleanly by `.github/workflows/release.yml` when pushing tag `v0.3.0`):

| Target | Artifact | Build / CI Status | Native Runtime Verification Status |
| --- | --- | --- | --- |
| macOS Apple Silicon (`darwin/arm64`) | `sift-cli_0.3.0_darwin_arm64.tar.gz` (`Mach-O 64-bit arm64`) | Verified locally + `macos-latest` CI | **Runtime-verified** (unpacked archive `version --json` + 8/8 real Sift Engine v2.8.0 E2E + 10/10 clean-session Skill verification) |
| macOS Intel (`darwin/amd64`) | `sift-cli_0.3.0_darwin_amd64.tar.gz` | Cross-compiled locally + CI cross-build | **Cross-compile only** (not natively run on Intel Mac hardware) |
| Windows x64 (`windows/amd64`) | `sift-cli_0.3.0_windows_amd64.zip` | Cross-compiled locally + `windows-latest` unit/race/smoke CI | **Unit/smoke CI verified; NOT natively E2E-verified against Windows Sift Engine** |
| Windows ARM64 (`windows/arm64`) | `sift-cli_0.3.0_windows_arm64.zip` | Cross-compiled locally + CI cross-build | **Cross-compile only** (not natively run on Windows ARM64 hardware) |
| Linux x64 (`linux/amd64`) | `sift-cli_0.3.0_linux_amd64.tar.gz` | Cross-compiled locally + `ubuntu-latest` unit/race/smoke CI | **Unit/smoke CI verified; NOT natively E2E-verified against Linux headless Sift Engine** |
| Linux ARM64 (`linux/arm64`) | `sift-cli_0.3.0_linux_arm64.tar.gz` | Cross-compiled locally + CI cross-build | **Cross-compile only** (not natively run on Linux ARM64 hardware) |

## Remaining Limitations & Pre-Public Checklist for `kaii9`

1. **Non-macOS-arm64 native E2E**: Windows x64 (`sift-cli.exe` against Sift desktop on Windows) and Linux headless (`sift-cli` against `Sift-2.8.0-linux-amd64-headless.tar.gz`) have CI unit/smoke coverage and cross-compiled archives, but have not been natively E2E-run on physical Windows/Linux hosts.
2. **Release Tag & Visibility Decision**: `kaii9/sift` `v2.8.0` is already live. When ready to publish, review `LICENSE` (MIT vs GPLv3), decide when to switch `kaii9/sift-cli` and `kaii9/sift-skill` from **private** to **public**, and push tag `v0.3.0` to trigger `.github/workflows/release.yml`.
