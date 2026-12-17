# Sift CLI (`sift-cli`)

[中文文档](./README.md) · JSON Contract [contracts/v1/contract.md](./contracts/v1/contract.md) · Release Report [RELEASE.md](./RELEASE.md)

`sift-cli` is a standalone, zero-dependency Go CLI bridge for the local [Sift (析流)](https://github.com/kaii9/sift) download engine. It powers [Sift Skill (`kaii9/sift-skill`)](https://github.com/kaii9/sift-skill) so AI agents (Codex, Claude Code, Antigravity, and other Agent Skills clients) can inspect links, download authorized single-webpage videos or precise time-range clips with aligned subtitles, track tasks, and search the local Sift library—all locally with no cloud server or extra LLM API keys.

## Architecture

```text
AI Agent (Codex / Claude Code / Antigravity)
    ↓
Sift Skill (kaii9/sift-skill)
    ↓  sift-cli --json
Sift CLI (kaii9/sift-cli)           ← Argument validation, local auth, HTTP RPC/SSE, JSON contract v1
    ↓  http://127.0.0.1:<port> (Bearer Token, redirects blocked, proxy bypassed)
Sift Engine (kaii9/sift)            ← Existing engine: parsing, downloading, clipping, subtitle alignment, SQLite library
```

## Compatibility

| Component | Requirement | Notes |
| --- | --- | --- |
| `sift-cli` | `0.2.0` | JSON contract `schemaVersion: 1` (backward compatible with 0.1.0) |
| `sift-engine` | `>= 2.7.0` (with local HTTP API) | Requires `POST /api/rpc`, `GET /api/events`, section subtitle alignment, and subtitle cue indexing |
| Go Toolchain | `Go 1.25+` | Pure Go standard library, zero external modules, `CGO_ENABLED=0` |
| Platforms | macOS Apple Silicon (`darwin/arm64`), Windows x64 (`windows/amd64`) | See [RELEASE.md](./RELEASE.md) for runtime-verified vs cross-compiled status |

> **Engine build note**: `kaii9/sift@main` (`dff5ce4` and newer) includes the local HTTP RPC/SSE API, clipped subtitle time-alignment, subtitle full-text search indexing, and P1 capability endpoints (`capabilities`, `clientRequestId`, read-only/isolated `parse`). Make sure local/remote HTTP access is enabled in Sift desktop or headless `sift-engine`.

## Installation

### Build from source

```bash
git clone https://github.com/kaii9/sift-cli.git
cd sift-cli
go build -trimpath -o sift-cli ./cmd/sift-cli
```

Place the binary on your `PATH`:
- **macOS**: `install -m 0755 sift-cli /usr/local/bin/sift-cli` (or `~/.local/bin/sift-cli`)
- **Windows (PowerShell)**: Copy `sift-cli.exe` to a directory on `PATH` (for example, `%LOCALAPPDATA%\Programs\sift-cli\sift-cli.exe`).

### Build release archives

```bash
./scripts/build-release.sh
# Produces darwin/arm64 tar.gz, windows/amd64 zip, and SHA256SUMS.txt under dist/v0.2.0/
```

## Local Configuration & Security

`sift-cli` connects **exclusively to `127.0.0.1`**, refuses HTTP redirects, and bypasses proxy environment variables for loopback traffic. Passing tokens via CLI flags (`--token`) is explicitly rejected to avoid leaking secrets in process lists.

1. Start Sift desktop with local/remote HTTP access enabled in **Settings → Network & Remote** (you can click **Copy CLI Config** directly), or launch `sift-engine` in headless mode:
   ```bash
   sift-engine --headless --http 127.0.0.1:8787 --token "<your-local-token>"
   ```
2. Create a restricted-permission config file (recommended):
   - **macOS**: `~/Library/Application Support/sift-cli/config.json` (fallback: `~/.config/sift-cli/config.json`)
   - **Linux**: `~/.config/sift-cli/config.json`
   - **Windows**: `%APPDATA%\sift-cli\config.json`
   ```json
   {
     "port": 8787,
     "token": "<your-local-token>"
   }
   ```
   Restrict permissions on macOS/Linux (required; broader modes fail with `INSECURE_CONFIG`):
   ```bash
   chmod 600 "$HOME/Library/Application Support/sift-cli/config.json"
   ```
3. Environment variable overrides (useful for isolated sessions/tests):
   - `SIFT_TOKEN`: local access token
   - `SIFT_PORT`: loopback port (default `8787`)
   - `SIFT_CONFIG`: explicit path to config JSON file
4. Verify connectivity (read-only; never echoes the token):
   ```bash
   sift-cli doctor --json
   ```

## Command Reference

Global flags (accepted before or after subcommands and positional arguments):
- `--json`: Write a single JSON envelope to stdout (diagnostics go to stderr)
- `--port <int>`: Override local loopback port (1–65535)
- `--config <path>`: Explicit config JSON file path
- `--timeout <duration>`: Override RPC timeout (default `15s`; download submit default `30s`)
- `-h, --help`: Show help

### `sift-cli doctor`
Read-only health, auth, and protocol check via `ping`.
```bash
sift-cli doctor --json
```

### `sift-cli inspect [--probe] <URL>`
Default mode performs pure classification via `detectLinks` (does **not** fetch target webpages, probe formats, or enqueue downloads).

Passing `--probe` (requires engine `readOnlyParse` capability) performs a **read-only metadata & quality preview** for a single video webpage (title, duration, subtitle availability, and quality options—writes no parse history, queues no downloads, and isolates events from the desktop UI).
```bash
sift-cli inspect --json -- 'https://example.com/video'
sift-cli inspect --probe --json -- 'https://example.com/video'
```

### `sift-cli download [flags] <URL>`
Subscribes to SSE `/api/events` first, invokes `parse`, matches strictly by `jobId`, selects a video option, and submits a single media task (returning `taskId` immediately). Cloud upload and danmaku burn-in are explicitly disabled.

Flags:
- `-q, --quality <cap>`: Max resolution cap (`1080p`, `720p`, `480p`, `2k`, `4k`, etc.). Chooses the highest **known** resolution `<= cap`; fails with `QUALITY_UNAVAILABLE` (exit `4`) if unsatisfied. Omit to use the engine's preferred video option.
- `--subtitle`: Request best-effort subtitle download (automatically trimmed and time-shifted for clips; primary video is preserved with a warning if subtitles are unavailable).
- `-o, --output <dir>`: Custom output directory.
- `--start <sec>` and `--end <sec>`: Paired finite timestamps (`0 <= start < end`, bounded by known duration). Uses `--precise` keyframe cutting by default.
- `--precise=false`: Opt into fast keyframe cutting.
- `--overwrite`: Allow overwriting existing output files.
- `--request-id <id>`: Optional idempotency key (1–128 chars). When the engine supports `clientRequestId`, replaying the same key returns the existing `taskId` with zero duplicate tasks or directories.
- `--parse-timeout <dur>`: Max wait for SSE parse result (default `90s`).

```bash
sift-cli download --json --quality 1080p --subtitle --output ./clips -- 'https://example.com/video'
sift-cli download --json --start 6 --end 10 --subtitle --output ./clips -- 'https://example.com/video'
```

> **Duplicate-submission safety**: If the connection drops, times out, or returns an unreadable response after sending `download`, `sift-cli` NEVER auto-retries; it exits `5` with `SUBMISSION_UNKNOWN` (`retryable: false`) so you or the agent can inspect `sift-cli tasks --json` first.

### `sift-cli tasks [TASK_ID]`
Lists media queue tasks or fetches a single task by ID (`vid-42` or `42`) with disk existence verification for the primary file and attachments (`subtitlesDelivered`).
```bash
sift-cli tasks --json
sift-cli tasks --json vid-42
```

### `sift-cli search [flags] <TEXT>`
Searches the local Sift library by title, uploader, platform, and indexed subtitle cues (`startMs`, `endMs`, `timecode`, `fileExists`). Distinguishes genuine zero hits from engines without subtitle indexing.
```bash
sift-cli search --json -- 'Shutter priority'
sift-cli search --json --limit 10 --content-type video -- 'Camera exposure'
```

### `sift-cli version`
Prints client version, protocol version, and minimum engine version.

## Exit Codes & Contract

See [contracts/v1/contract.md](./contracts/v1/contract.md) and golden fixtures in [contracts/v1/examples/](./contracts/v1/examples/):
- `0`: Success (`ok: true`; for `tasks <id>`, always inspect `data.status`)
- `2`: Invalid arguments, range, quality, disallowed `--token`, or malformed config
- `3`: Engine unreachable, redirect blocked, missing token, insecure config permissions, or 401/403 auth failure
- `4`: Unsupported source, parse error/timeout, quality unavailable, out-of-bounds range, or direct-file fallback
- `5`: `SUBMISSION_UNKNOWN`, download rejected, `TASK_NOT_FOUND`, or unexpected engine error

## Uninstallation

1. Remove the binary (`rm -f /usr/local/bin/sift-cli` on macOS, or remove `sift-cli.exe` on Windows).
2. Optionally remove local config (`~/Library/Application Support/sift-cli`, `~/.config/sift-cli`, or `%APPDATA%\sift-cli`).
Your Sift desktop downloads and library remain untouched.

## Testing

```bash
go test -race -count=1 ./...
go vet ./...

# Real Sift Engine end-to-end suite (isolated temp dir, self-generated media fixture)
SIFT_ENGINE_BIN=/path/to/sift-engine go test -tags=integration -v -count=1 ./integration/...
```

## Scope & Limits (v1)

- Single video webpages only. Cloud drive shares, direct HTTP files, magnets/BT, Telegram channels, playlists/collections, and photo galleries should be handled in the Sift desktop app.
- `inspect` performs local URL classification by default (zero webpage fetches); pass `--probe` for an opt-in read-only metadata/quality preview on a single video webpage (requires engine `readOnlyParse` capability).
- Intended only for media resources the user is authorized to access and process.

## License

[MIT](./LICENSE)
