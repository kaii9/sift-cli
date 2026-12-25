# Sift CLI JSON Contract v1

- **Protocol Version (`schemaVersion`)**: `1`
- **Minimum Sift Engine Version**: `2.7.0` (recommended: `2.8.2+`, requires local HTTP RPC `/api/rpc`, SSE `/api/events`, native/yt-dlp section clipping with subtitle alignment, and library subtitle cue search; v2.8.1+ adds `historySubtitleMatches` and custom naming rules; v2.8.2+ adds unified multi-target `cloudStatus`/`cloudUpload`)
- **Transport**: Fixed loopback `http://127.0.0.1:<port>`, HTTP redirects disabled, system proxies bypassed
- **Authentication**: `Authorization: Bearer <token>` loaded from restricted (`0600`) config file or `SIFT_TOKEN` environment variable. CLI flags for tokens are explicitly forbidden. Tokens are scrubbed from all stdout/stderr output.

## Envelope

When `--json` is set, stdout receives **exactly one** JSON object per invocation. Diagnostics go to stderr.

### Success Envelope

```json
{"schemaVersion":1,"ok":true,"data":{...}}
```

When non-fatal warnings occur (for example, requested subtitles were unavailable while the primary video succeeded):

```json
{"schemaVersion":1,"ok":true,"data":{...},"warnings":[{"code":"SUBTITLE_MISSING","message":"..."}]}
```

### Error Envelope

```json
{"schemaVersion":1,"ok":false,"error":{"code":"SUBMISSION_UNKNOWN","message":"...","retryable":false}}
```

Optional `error.details` object may carry structured machine-readable context (such as `needsLogin`, `availableResolutions`, `duration`).

## Exit Codes

| Exit Code | Meaning |
| --- | --- |
| `0` | Command succeeded (`ok: true`). Note: `sift-cli tasks <id>` exits `0` even when `data.status` is `"failed"` or `"canceled"`; callers MUST inspect `data.status`. |
| `2` | Invalid arguments, flags, time range, quality format, or config syntax/host |
| `3` | Local connection failure, redirect blocked, missing token, insecure config permissions, or authentication failure (`401`/`403`) |
| `4` | Unsupported link/source, parse error, parse timeout, quality cap cannot be satisfied, section out of bounds, or direct-file fallback |
| `5` | Ambiguous submission result (`SUBMISSION_UNKNOWN`), download rejected, task not found (`TASK_NOT_FOUND`), or unexpected engine error |

## Error Codes

| Code | Exit | Retryable | Description |
| --- | --- | --- | --- |
| `INVALID_ARGUMENT` | 2 | false | Invalid CLI arguments, unknown flag, missing operand, or disallowed `--token` flag |
| `INVALID_RANGE` | 2 | false | Unpaired `--start`/`--end`, non-finite number, negative start, or `start >= end` |
| `INVALID_QUALITY` | 2 | false | Unrecognized `--quality` format |
| `INVALID_CONFIG` | 2 | false | Malformed config JSON, missing explicit `--config`, invalid port, or non-loopback host |
| `TOKEN_MISSING` | 3 | false | No local access token in config file or `SIFT_TOKEN` |
| `INSECURE_CONFIG` | 3 | false | Unix config file permissions allow group/other access (`mode & 0077 != 0`) |
| `ENGINE_UNREACHABLE` | 3 | true | Cannot connect to `127.0.0.1:<port>` |
| `REDIRECT_BLOCKED` | 3 | false | Endpoint responded with an HTTP redirect |
| `AUTH_FAILED` | 3 | false/true | Engine rejected token (`401`) or rate-limited (`429`) |
| `FORBIDDEN` | 3 | false | Engine forbade the request (`403`) |
| `ENGINE_TIMEOUT` | 3 | true | Non-mutating RPC timed out |
| `PROBE_UNSUPPORTED` | 4 | false | `--probe` requested on an engine build that does not advertise `readOnlyParse: true` |
| `SUBTITLE_DETAIL_UNSUPPORTED` | 4 | false | `search --history-id` requested on an engine build (`< 2.8.1`) lacking `historySubtitleMatches` |
| `CLOUD_UNSUPPORTED` | 4 | false | `cloud` command requested on an engine build (`< 2.8.2`) lacking unified `cloudStatus` |
| `CLOUD_NOT_READY` | 4 | false | `--cloud-upload` or `cloud upload` requested while no targeted/selected cloud provider is ready |
| `TASK_NOT_COMPLETED` | 4 | false | `cloud upload --task` targeted a media task that is not yet `done`/`exists` |
| `UNSUPPORTED_SOURCE` | 4 | false | Not a v1 single-video webpage (cloud drive, direct file, magnet, Telegram, playlist, gallery, or multiple URLs) |
| `DIRECT_FILE_FALLBACK` | 4 | false | Engine emitted `directFileDetected`; check desktop queue before retrying |
| `PARSE_FAILED` | 4 | varies | Engine emitted `parseError` |
| `PARSE_TIMEOUT` | 4 | true | Timed out waiting for SSE parse event for the job |
| `QUALITY_UNAVAILABLE` | 4 | false | No video option with known resolution satisfies `--quality` cap |
| `RANGE_OUT_OF_BOUNDS` | 4 | false | Requested `--start`/`--end` exceeds known video duration |
| `SUBMISSION_UNKNOWN` | 5 | false | Transport/decode error after sending `download` or `cloudUpload` RPC; MUST NOT auto-retry — check `tasks`/`cloud status` first |
| `DOWNLOAD_REJECTED` | 5 | false | Engine explicitly rejected the `download` or `cloudUpload` RPC without creating a task/job |
| `TASK_NOT_FOUND` | 5 | false | Requested `taskId` is not present in the engine media queue |
| `CLOUD_JOB_NOT_FOUND` | 5 | false | Requested `--job-id` is not present in Sift's cloud upload job list |
| `PRIMARY_FILE_MISSING` | 5 | false | `cloud upload --task` found the completed task, but its output does not exist on disk |
| `ENGINE_ERROR` | 5 | varies | Unexpected engine RPC error or malformed response |

## Warning Codes

| Code | Command | Description |
| --- | --- | --- |
| `NO_SUBTITLES_DETECTED` | `download` | `--subtitle` was requested, but parse metadata reported zero subtitles (engine will still attempt best-effort subtitle fetch) |
| `CLOUD_DELETE_LOCAL_ENABLED` | `download`, `cloud upload` | Local files will be moved to Trash by Sift after all targeted cloud uploads succeed (`keepLocal=false`) |
| `CLOUD_STATUS_UNVERIFIED` | `download` | `--cloud-upload` was requested against an older engine (`< 2.8.2`) without `cloudStatus` preflight |
| `SUBTITLE_MISSING` | `tasks` | Task finished (`done`/`exists`) with `saveSubs: true`, but no existing subtitle attachment was delivered; primary video is preserved |
| `PRIMARY_FILE_MISSING` | `tasks` | Task status is `done`/`exists`, but primary file does not exist on disk |
| `WAIT_TIMEOUT` | `tasks`, `cloud status` | `--wait` reached `--wait-timeout` while the task or cloud job is still active; returns `ok: true` with current live status |
| `SUBTITLE_SEARCH_UNSUPPORTED` | `search` | Connected engine build does not appear to support subtitle cue indexing |
| `SUBTITLE_EXPAND_UNSUPPORTED` | `search` | `--all-subtitles` was requested on an older engine (`< 2.8.1`) without `historySubtitleMatches`; kept initial 5 cues per item |

## Commands Summary

| Command | Engine RPC(s) | Side Effects |
| --- | --- | --- |
| `sift-cli doctor --json` | `ping` (+ optional `capabilities`, read-only safe `settingsGet`, sanitized `cloudStatus`) | Read-only (surfaces `engineSettings` concurrency/speed/naming and non-PII `cloud` readiness without exposing credentials, emails, nicknames, or rclone host paths) |
| `sift-cli inspect --json [--probe] <URL>` | `detectLinks` (+ optional read-only SSE `parse` when `--probe` is set) | Read-only (no history write, no queue write) |
| `sift-cli download --json [flags] <URL>` | `detectLinks` → optional `cloudStatus` (if `--cloud-upload`) → SSE `/api/events` → `parse` (`isolateEvents: true`) → `download` (supports `--quality`, `--audio`/`--audio-format`, `--subtitle`, `--cover`, `--cloud-upload`, `--start`/`--end`, `--request-id`) | Submits at most 1 media task; never auto-retries after submission |
| `sift-cli tasks --json [--wait] [TASK_ID]` | `taskList` (polled when `--wait` is set) | Read-only (includes `subtitleStatus`, `clientRequestId`, `engineWarnings`, disk verification) |
| `sift-cli search --json [flags] <TEXT>` | `historyList` (+ optional `historySubtitleMatches` via `--history-id` or `--all-subtitles`, + `capabilities`/`historyFacets` on zero hits) | Read-only (supports up to 100 cues per recording on Sift v2.8.1+) |
| `sift-cli cloud status --json [--job-id <ID>] [--wait]` | `cloudStatus` (polled when `--wait` is set) | Read-only (sanitized multi-target cloud sync readiness & jobs on Sift v2.8.2+) |
| `sift-cli cloud upload --json (--task <ID> \| --path <P>) [flags]` | `cloudStatus` (+ `taskList` if `--task`) → `cloudUpload` | Submits managed artifact upload once (`keepLocal: true` by default); never auto-retries after submission |
