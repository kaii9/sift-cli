READY

# Sift CLI v0.1.0 Release & Acceptance Report

- **Date**: 2026-12-16
- **Repository**: `kaii9/sift-cli` (private; visibility MUST remain private until `kaii9` explicitly approves public release)
- **CLI Version**: `0.1.0` (`schemaVersion: 1`, pure Go `1.25.4`, zero external dependencies, `CGO_ENABLED=0`)
- **Tested Sift Engine Build**: Local `2.7.0` development build (`link-downloader/dist/Sift.app/Contents/Resources/sift-engine`, built `2026-12-16 02:43`) containing local HTTP RPC `/api/rpc`, SSE `/api/events`, native/yt-dlp section clipping with subtitle alignment, and SQLite subtitle cue indexing.
  - **Upstream Engine Provenance Note**: Public `kaii9/sift@main` (`2e6505ec`) does not yet include those uncommitted local `2.7.0` engine changes. No uncommitted code from `link-downloader` was copied into `sift-cli`, and `link-downloader` was not modified.
- **Paired Skill**: `kaii9/sift-skill` (`skills/sift/SKILL.md`, contract v1)

## Completed Milestones

- **C01**: Fixed `127.0.0.1` loopback transport, proxy bypass, redirect rejection, `0600` config file enforcement, `SIFT_TOKEN` env override, disallowed `--token` CLI flag, token scrubbing, `doctor` (`ping`), `version`, exit codes `0/2/3/4/5`, frozen `contracts/v1/contract.md` and golden fixtures.
- **C02**: `inspect` (pure `detectLinks` classification, zero webpage fetch/queuing), `tasks` (queue + single-ID filter + primary/attachment disk verification + `SUBTITLE_MISSING` / `PRIMARY_FILE_MISSING` warnings + `TASK_NOT_FOUND`), `search` (`historyList` + `subtitleMatches` + `startMs`/`endMs` + `fileExists` + `historyFacets` subtitle-capability detection).
- **C03**: SSE-first `/api/events` subscription (16 MiB scanner buffer + `ready` sync + strict `jobId` filtering against concurrent events) → `parse` → quality-cap selection (known resolutions only under `--quality`; engine preferred option when omitted; `resolutionKnown` reporting) → paired finite `--start`/`--end` range validation & duration bounds → single-attempt `download` with `saveDanmaku: false`, `cloudUpload: false`, and non-retryable `SUBMISSION_UNKNOWN` (exit `5`) on post-submit disconnect.
- **X01**: Real Sift Engine end-to-end integration test suite (`integration/real_engine_test.go`, `-tags=integration`) run in an isolated temp data directory with random token, ephemeral loopback port, and generated 12s `Workshop.mp4` + `Workshop.vtt` + `lesson.html` + 2-variant HLS `multires.html`.
- **S02**: Clean-session Skill behavioral verification (11/11 PASS across preflight and all 10 behavioral cases against real `sift-engine` and compiled `sift-cli`; full transcript summarized in `kaii9/sift-skill/RELEASE.md`).
- **R01**: Bilingual `README.md` / `README.en.md`, `LICENSE` (MIT — confirm before public release), GitHub Actions multi-OS CI (`.github/workflows/ci.yml`), and release packaging script (`scripts/build-release.sh`).

## Verification Commands & Evidence

### 1. Unit Tests, Race Detector, Vet, and Formatting (macOS arm64, Go 1.25.4)

```bash
gofmt -l .
go vet ./...
go test -race -count=1 ./...
```

- **Result**: PASS (`internal/commands`, `internal/config`, `internal/engine`, `internal/output` — 21/21 tests PASS, 0 race findings, 0 vet issues, 0 formatting diffs).

### 2. Real Sift Engine Integration Suite (X01, macOS arm64)

```bash
go test -tags=integration -v -count=1 ./integration/...
```

- **Result**: **PASS** (`TestX01RealEngineEndToEndAcceptance`, 14.20s):
  - `DoctorAndAuthErrors`: `doctor` verified `engineVersion=2.7.0` via `0600` config with zero token echo; missing token (`TOKEN_MISSING`), wrong token (`AUTH_FAILED`, zero echo), stopped port (`ENGINE_UNREACHABLE`), and `0644` config (`INSECURE_CONFIG`) all exited `3`.
  - `InspectOnlyNoQueueMutation`: `lesson.html` → `video_page` (`acceptedInV1=true`), `Workshop.mp4` → `direct_file` (`acceptedInV1=false`), task count `0 -> 0`.
  - `FullVideoWithSubtitles`: Downloaded full MP4 matched source `Workshop.mp4` byte-for-byte (`SHA-256: 0594c23088796552...`); `.en.srt` delivered with both `Camera exposure` and `Shutter priority`.
  - `PreciseClip6To10WithAlignedSubtitlesAndConcurrentNoise`: Concurrent `other.html` parse ignored cleanly via `jobId`; independent `ffprobe` measured `4.000s` (video + audio); RGB frame at clip `0.5s` matched source `6.5s` (`meanAbsDiff = 0.83` vs source `0.5s` `14.52`); aligned `.en.srt` contained solely `00:00:00,000 --> 00:00:04,000` `Shutter priority`.
  - `LibrarySubtitleSearchAndMissingFile`: `Shutter priority` matched full video at `startMs=6000` and clip at `startMs=0, endMs=4000`; `Camera exposure` matched only full video at `startMs=1000`; after deleting the full MP4 on disk, both `search` and `tasks` reported `fileExists=false` (plus `PRIMARY_FILE_MISSING`).
  - `MultiResolutionQualityCap`: Local 360p+720p HLS fixture rejected `--quality 240p` with `QUALITY_UNAVAILABLE` (exit `4`, 0 tasks) and selected `360p` (`resolutionKnown=true`) under `--quality 480p`, completing cleanly.
  - `InvalidRangeAndPostSubmitDisconnectNoDuplicate`: `--start 10 --end 6` rejected with `INVALID_RANGE` (exit `2`, 0 tasks); real TCP disconnect proxy cutting the connection after `download` reached `sift-engine` returned `SUBMISSION_UNKNOWN` (exit `5`, `retryable: false`), forwarded exactly `1` `download` RPC, and left tasks `3 -> 4` (zero duplicates).

### 3. Release Packaging & Platform Verification Matrix

Built via `./scripts/build-release.sh` (from commit `13d6f8b` prior to docs/CI commit; re-run on tag for final GitHub Release):

| Target | Artifact | Build Status | Runtime Verification Status |
| --- | --- | --- | --- |
| macOS Apple Silicon (`darwin/arm64`) | `sift-cli_0.1.0_darwin_arm64.tar.gz` (`Mach-O 64-bit arm64`) | Verified locally | **Runtime-verified** (clean unpack + `--version` + full X01 & S02 suites against real `sift-engine` 2.7.0) |
| Windows x64 (`windows/amd64`) | `sift-cli_0.1.0_windows_amd64.zip` (`PE32+ x86-64`) | Cross-compiled locally on macOS arm64; `windows-latest` unit/smoke CI configured | **NOT natively runtime-verified against Windows Sift Engine** (cross-compile only; requires physical/VM Windows Sift Engine check before claiming native Windows E2E verification) |

## Remaining Limitations & Pre-Public Checklist for `kaii9`

1. **Publish matching `kaii9/sift` 2.7.0+ engine changes**: External users cannot run `sift-cli` against `kaii9/sift@2e6505ec` until the local HTTP RPC/SSE, native/yt-dlp section clipping, subtitle alignment, and subtitle search commits are pushed and released in `kaii9/sift`.
2. **Windows native runtime check**: Verify `sift-cli.exe` on a Windows x64 host running Sift desktop / `sift-engine.exe` (NTFS config ACL guidance, path handling, and `windows-latest` GitHub Actions run).
3. **Engine capability endpoint (future C04 / engine enhancement)**: `sift-engine`'s `ping` currently returns only `"2.7.0"` (shared with builds lacking HTTP API/subtitle indexing), and `search` infers subtitle support via `historyFacets.byContentType` (reporting `"unknown"` on an empty library). Adding a structured `capabilities` RPC and idempotency `clientRequestId` in a future `kaii9/sift` release is recommended for C04.
4. **License & Visibility Decision**: Review `LICENSE` (MIT vs GPLv3), audit git history, and manually decide when to change repository visibility from **private** to **public**.
