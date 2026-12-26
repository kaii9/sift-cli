# Sift CLI (`sift-cli`)

**v0.4.1** · [手动配置](#manual) · [AI 配置提示词](#agent) · [验证与排错](#verify)

**中文** · [English](./README.en.md) · 协议契约 [contracts/v1/contract.md](https://github.com/kaii9/sift-cli/blob/main/contracts/v1/contract.md) · 验收记录 [RELEASE.md](https://github.com/kaii9/sift-cli/blob/main/RELEASE.md)

`sift-cli` 是面向 [Sift（析流）](https://github.com/kaii9/sift-download-every-link) 本机下载引擎的纯 Go、零第三方依赖跨平台命令行工具，同时作为 [Sift Skill (`kaii9/sift-skill`)](https://github.com/kaii9/sift-skill) 与 AI Agent（Codex、Claude Code、Antigravity 等）操作本机 Sift 引擎的稳定协议桥接层。

所有下载、剪辑、字幕校时、归档与检索均在用户本机 Sift Engine 中完成，无需云服务器，无需额外购买大模型 API。

## 架构定位

```text
AI Agent (Codex / Claude Code / Antigravity)
    ↓
Sift Skill (kaii9/sift-skill)
    ↓  sift-cli --json
Sift CLI (kaii9/sift-cli)                     ← 本仓库：参数校验、本机鉴权、HTTP RPC/SSE、结构化协议
    ↓  http://127.0.0.1:<port> (Bearer Token, 禁止重定向, 绕过代理)
Sift Engine (kaii9/sift-download-every-link)  ← 复用既有引擎：解析、下载、剪辑、字幕校时、SQLite 资料库
```

## 版本与兼容性

| 组件 | 要求 | 说明 |
| --- | --- | --- |
| `sift-cli` | `0.4.1` | JSON 输出协议 `schemaVersion: 1`（向后兼容 0.1.0–0.4.0） |
| `sift-engine` | `>= 2.7.0`（推荐 **[v2.8.1+](https://github.com/kaii9/sift-download-every-link/releases/latest)** / `2.8.2`） | 需包含 `POST /api/rpc`、`GET /api/events`、片段字幕对齐与字幕全文索引；`v2.8.1+` 新增自定义命名与单视频深度字幕检索（`historySubtitleMatches`），`v2.8.2+` 新增多目标云端归档（Google Drive / 夸克网盘 / rclone） |
| Go 构建环境 | `Go 1.25+` | 纯标准库，零外部依赖，`CGO_ENABLED=0` |
| 支持平台 | macOS (`arm64` / `amd64`)、Windows (`amd64` / `arm64`)、Linux (`amd64` / `arm64`) | 详见 [RELEASE.md](https://github.com/kaii9/sift-cli/blob/main/RELEASE.md) 中的实机验收、CI 验证与交叉编译标注 |

> **兼容性说明**：[Sift 最新版](https://github.com/kaii9/sift-download-every-link/releases/latest) 提供全平台桌面端与 Linux 无头服务端包，支持本机 HTTP RPC/SSE、Tailscale 模式伴随 `127.0.0.1` 回环监听、解析缓存、自定义文件命名、单视频 100 条字幕深度检索与多目标云端归档。使用前请开启 Sift 桌面端的「偏好设置 → 网络与手机访问」或启动无头引擎。

## 安装

### 方式一：下载预编译发布包（推荐）

前往 [GitHub Releases](https://github.com/kaii9/sift-cli/releases/latest) 下载对应平台归档（支持 macOS / Windows / Linux 的 `arm64` 与 `amd64`）及 `SHA256SUMS.txt` 校验文件，解压后将 `sift-cli`（或 `sift-cli.exe`）放入 `PATH`。

### 方式二：从源码构建

```bash
git clone https://github.com/kaii9/sift-cli.git
cd sift-cli
go build -trimpath -o sift-cli ./cmd/sift-cli
```

安装到 `PATH`：
- **macOS / Linux**：`install -m 0755 sift-cli /usr/local/bin/sift-cli`（或 `~/.local/bin/sift-cli`）
- **Windows (PowerShell)**：将 `sift-cli.exe` 复制到已加入 `PATH` 的目录（如 `%LOCALAPPDATA%\Programs\sift-cli\sift-cli.exe`）。

### 方式三：本地打包全部平台归档

```bash
./scripts/build-release.sh
# 生成 dist/v0.4.1/ 下的 6 平台归档（darwin/windows/linux × arm64/amd64）与 SHA256SUMS.txt
```

<a id="manual"></a>
## 手动配置

1. 在同一台电脑上启动 [Sift 桌面端](https://github.com/kaii9/sift-download-every-link/releases/latest)。在 **偏好设置 → 网络与手机访问** 开启访问。首次仅在本机使用时选 **仅本机（127.0.0.1）**。已有可用的访问模式可以保留。保持 Sift 运行。
2. 从 [CLI Releases](https://github.com/kaii9/sift-cli/releases/latest) 下载匹配系统和处理器的包。macOS 选 darwin，Apple 芯片选 arm64，Intel 或 AMD 64 位选 amd64。用 macOS 的 `shasum -a 256 文件名`、Linux 的 `sha256sum 文件名` 或 PowerShell 的 `Get-FileHash 文件名` 与同版 `SHA256SUMS.txt` 对照。解压后将可执行文件放入用户 PATH，重开终端，执行 `sift-cli version --json`。
3. 运行 `sift-cli doctor --json`。若已连接并认证，直接跳到[验证](#verify)。首次配置时，在 Sift 点击 **复制 CLI 配置**，将完整 JSON 粘贴到下面的本地编辑器。保留实际端口（默认 8787）和令牌。请勿粘贴到聊天、终端命令行或代码仓库，保存后清空剪贴板。

| OS | config.json |
| --- | --- |
| macOS | `~/Library/Application Support/sift-cli/config.json` |
| Linux | `~/.config/sift-cli/config.json` |
| Windows | `%APPDATA%\sift-cli\config.json` |

**macOS / Linux** 在终端运行下列命令。已有文件时先核对路径，避免覆盖。nano 中按 Ctrl+O、回车保存，再按 Ctrl+X 退出。

```bash
dir="$HOME/.config/sift-cli"
if [ "$(uname -s)" = Darwin ]; then
  dir="$HOME/Library/Application Support/sift-cli"
fi
mkdir -p "$dir" && (umask 077 && touch "$dir/config.json") &&
  chmod 600 "$dir/config.json" && nano "$dir/config.json"
```

**Windows PowerShell** 使用当前用户的应用数据目录。记事本中保存为 UTF-8 的 `config.json`，避免附加 `.txt`。

```powershell
$dir = Join-Path $env:APPDATA 'sift-cli'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$file = Join-Path $dir 'config.json'
if (-not (Test-Path $file)) { New-Item -ItemType File -Path $file | Out-Null }
notepad.exe $file
```

**无头模式** 在 Linux 服务端本机通过安全的环境变量注入 `SIFT_WEB_TOKEN`，运行 `./start.sh -http 127.0.0.1:8787`。CLI 配置文件使用相同的端口和令牌，格式为 `{"port":8787,"token":"替换为本机令牌"}`。CLI 仅连接回环地址，拒绝重定向并绕过环境代理。可用 `SIFT_CONFIG` 指定配置路径，`SIFT_PORT` 和 `SIFT_TOKEN` 可覆盖文件值。不要传 `--token`。

<a id="agent"></a>
## 让 AI Agent 配置

将下面整段发给能操作本机文件和终端的 Agent。需要安装技能时保留第二段，只用 CLI 时删掉第二段。遇到凭据步骤时，自己在本地编辑器中粘贴并保存，然后回复「已保存，请继续验证」。

```text
请在这台电脑上配置 Sift。先检查系统、架构、PATH 和已有的 sift-cli。
缺少 CLI 时，从 https://github.com/kaii9/sift-cli/releases/latest 下载匹配的包，
对照 SHA256SUMS.txt 校验后安装到用户 PATH。保留现有可用配置，不覆盖文件。

请从 https://github.com/kaii9/sift-skill/releases/latest 下载并校验技能包，
把 skills/sift 安装到当前客户端的技能目录。若无法确定客户端，请先问我。
检查目标下直接存在 sift/SKILL.md，告诉我如何重新加载。

运行 sift-cli doctor --json。若未认证，指导我在 Sift 开启仅本机访问并复制 CLI 配置。
请创建当前用户专用的配置目录和缺失的空文件，macOS/Linux 文件权限设为 600，
打开本地编辑器让我自行粘贴并保存。不要读取剪贴板、输出配置内容、索要令牌或更换令牌。
保存后重新运行 doctor。认证成功后仅用 inspect --probe --json 测试下方视频，
报告版本、连接和认证状态、视频标题和可用画质。不要下载媒体或上传文件。
https://www.youtube.com/watch?v=jNQXAC9IVRw
```

<a id="verify"></a>
## 验证与排错

```bash
sift-cli doctor --json
sift-cli inspect --probe --json -- 'https://www.bilibili.com/video/BV1vs411M7aT/'
sift-cli inspect --probe --json -- 'https://www.youtube.com/watch?v=jNQXAC9IVRw'
```

`doctor` 应返回 `schemaVersion: 1`，且 `ok`、`data.connected`、`data.authenticated` 均为 `true`。普通 `inspect` 只分类，`--probe` 会访问视频页并返回 `data.probe.title` 和 `options`。两者都不会创建下载任务。

| 现象 | 处理方法 |
| --- | --- |
| 找不到命令 | 检查 PATH，重开终端和 Agent 客户端。 |
| `TOKEN_MISSING` / `INVALID_CONFIG` | 核对路径、文件扩展名及 JSON，检查是否设置了其他 `SIFT_CONFIG`。 |
| `INSECURE_CONFIG` | 对实际配置文件执行 `chmod 600`。 |
| `AUTH_FAILED` | 检查是否有旧的环境变量覆盖配置，重新复制当前 CLI 配置。 |
| `ENGINE_UNREACHABLE` | 确认 Sift 正在运行、访问已开启且端口一致。 |
| 认证通过但探测失败 | 检查站点网络、登录状态和 `data.capabilities.readOnlyParse`。 |

## 命令与参数参考

所有命令均支持全局参数（可放在子命令前或位置参数后）：
- `--json`：在 stdout 输出唯一一个 JSON 对象（诊断信息写入 stderr）
- `--port <int>`：覆盖回环端口（1–65535）
- `--config <path>`：指定配置文件路径
- `--timeout <duration>`：覆盖 RPC 超时（默认 `15s`，提交下载默认 `30s`）
- `-h, --help`：查看帮助

### 1. `sift-cli doctor`
只读检测本机引擎连接、鉴权、能力集（`capabilities`）、安全运行配置（`engineSettings`：并发数、全局限速与 v2.8.1 命名/子目录规则）及脱敏后的 v2.8.2 云端归档就绪摘要（`cloud`），绝不读取或回显令牌、代理、Cookie、邮箱、昵称、UID 或本机 rclone 路径。

```bash
sift-cli doctor --json
```

### 2. `sift-cli inspect [--probe] <URL>`
默认纯分类检测（调用 `detectLinks`），**不访问目标网页、不探测清晰度、不入队**（即使遇到 MP4 直链也不下载）。

加入可选 `--probe` 参数后（需引擎支持 `readOnlyParse` 能力），可对单个视频网页执行**只读元数据/画质预览**（返回标题、时长、是否有字幕及可选清晰度列表，不写解析历史、不入队、不干扰桌面端界面）。

```bash
sift-cli inspect --json -- 'https://example.com/video'
sift-cli inspect --probe --json -- 'https://example.com/video'
```

返回 `sourceType`（`video_page` / `direct_file` / `cloud_drive` / `telegram` / `magnet` / `mixed` / `none`）与 `acceptedInV1`（开启 `--probe` 时额外返回 `probe`）。

### 3. `sift-cli download [flags] <URL>`
先建立 SSE `/api/events` 连接并等待就绪，再调用 `parse` 按 `jobId` 匹配结果，最后提交单个视频网页下载任务并立即返回 `taskId`。默认关闭云上传（`cloudUpload: false`）与弹幕烧录（`saveDanmaku: false`）。

常用参数：
- `-q, --quality <cap>`：画质上限（如 `1080p`、`720p`、`480p`、`2k`、`4k`）。仅在**已知分辨率**中选择不超过上限的最高档，无法满足时返回 `QUALITY_UNAVAILABLE`（退出码 `4`）；未指定上限时使用引擎首选视频。不可与 `--audio` 同时使用。
- `--audio` / `--audio-format <best|mp3|aac|opus>`：仅下载音频轨（`--audio-format` 自动启用 `--audio`，支持原轨 `best`/`aac`/`opus` 或内置 FFmpeg 转码 `mp3`）。
- `--subtitle`：下载字幕（最佳努力；缺失字幕时保留视频主文件并附带显式警告）。
- `--cover`：同时保存视频封面缩略图（默认关闭）。
- `--cloud-upload`：下载完成后自动归档至 Sift 已就绪的云端目标（默认关闭；在 Sift `v2.8.2+` 上先校验 `cloudStatus.ready`，未就绪时直接返回 `CLOUD_NOT_READY` 退出码 `4`）。
- `-o, --output <dir>`：自定义保存目录（Sift `v2.8.1+` 会按命名与子目录规则在目标目录下创建归档目录和独立素材包）。
- `--start <sec>` 与 `--end <sec>`：精确时间片段截取（必须成对、有限数值且 `0 <= start < end`，已知总时长时不得越界，默认启用 `--precise` 精确关键帧剪裁）。
- `--precise=false`：显式切换为快速关键帧剪裁。
- `--overwrite`：允许覆盖已有同名文件。
- `--request-id <id>`：可选请求幂等键（1–128 字符）。引擎支持 `clientRequestId` 时，相同请求键重复提交会直接返回已有 `taskId`，零重复目录与重复下载。
- `--parse-timeout <dur>`：等待解析 SSE 事件的超时（默认 `90s`）。

示例：
```bash
# 下载最高 1080P 并保留字幕
sift-cli download --json --quality 1080p --subtitle --output ./clips -- 'https://example.com/video'

# 仅提取音频（转为 MP3）
sift-cli download --json --audio-format mp3 --output ./audio -- 'https://example.com/video'

# 精确截取第 6 至 10 秒并保留时间轴对齐后的字幕
sift-cli download --json --start 6 --end 10 --subtitle --output ./clips -- 'https://example.com/video'
```

> **防重复提交保障**：提交 `download` 后如遇网络中断、超时或响应异常，CLI 绝不自动重提，而是返回 `SUBMISSION_UNKNOWN`（退出码 `5`，`retryable: false`），提示先运行 `sift-cli tasks --json` 核对队列。

### 4. `sift-cli tasks [flags] [TASK_ID]`
查询本机媒体下载任务队列或按 `TASK_ID`（如 `vid-42` 或 `42`）筛选单个任务，返回状态、进度、主文件与附件的实际磁盘存在性（`file.exists`、`attachments`、`subtitlesDelivered`、`subtitleStatus`）。

支持内置等待参数（需配合 `TASK_ID` 使用）：
- `--wait`：持续轮询直至任务进入终态（`done` / `exists` / `failed` / `canceled`）或到达 `--wait-timeout`。
- `--poll-interval <dur>`：轮询间隔（默认 `2s`，范围 `100ms`–`30s`）。
- `--wait-timeout <dur>`：最长等待时长（默认 `10m`）；超时时返回退出码 `0`、`ok: true`、实时任务状态及 `WAIT_TIMEOUT` 警告，不会丢弃 `taskId`。

```bash
sift-cli tasks --json
sift-cli tasks --json vid-42
sift-cli tasks --wait --wait-timeout 60s --json vid-42
```

- 找不到指定 `TASK_ID` 时返回 `TASK_NOT_FOUND`（退出码 `5`）。
- 查询到 `failed` 任务时查询本身成功（退出码 `0`，`ok: true`），调用方必须检查 `data.status`。

### 5. `sift-cli search [flags] <TEXT>`
检索本机 Sift 资料库标题与已索引字幕原句（调用 `historyList`），返回匹配句、`startMs`、`endMs`、`timecode` 与文件存在性，并区分引擎不支持字幕索引与零命中。若单条视频命中超过 5 条，会在结果中标记 `subtitleMatchesTruncated: true`。

参数：
- `--all-subtitles`：对触发 5 条上限的记录自动调用 Sift `v2.8.1+` 的 `historySubtitleMatches` 展开至最多 100 条台词（旧引擎自动回退并附警告）
- `--history-id <ID>`：直接查询指定 `historyId` 记录内的最多 100 条匹配字幕时间码（不可与 `--limit` / `--content-type` / `--source` / `--all-subtitles` 同时使用）
- `--limit <int>`：返回条数上限（1–500，默认 `20`）
- `--content-type <all|video|audio|gallery>`：按内容类型筛选
- `--source <key>`：按来源筛选

```bash
sift-cli search --json -- 'Shutter priority'
sift-cli search --all-subtitles --json -- 'Aperture lesson'
sift-cli search --history-id 42 --json -- 'Aperture lesson'
```

### 6. `sift-cli cloud <status|upload> [flags]`（需 Sift `v2.8.2+`）
查询多目标云端归档（Google Drive、夸克网盘、rclone）就绪状态与任务进度，或将已完成的本机受管成品同步至云端。所有账号登录、OAuth 密钥与 rclone 路径配置均保留在 Sift 桌面端，CLI 输出严格剔除邮箱、昵称、UID 与本机 rclone 路径。

- `sift-cli cloud status [--job-id <ID>] [--wait] [--poll-interval 2s] [--wait-timeout 10m] --json`：查看各云端目标就绪状态与上传任务，或按 `--job-id` 等待上传完成（超时返回退出码 `0` 与 `WAIT_TIMEOUT` 警告）。
- `sift-cli cloud upload (--task <TASK_ID> | --path <PATH>) [--provider gdrive,quark,rclone] [--keep-local=true|false] --json`：提交一次云端上传任务，**默认 `keepLocal: true` 保留本地文件**；断线时返回 `SUBMISSION_UNKNOWN`（退出码 `5`）绝不自动重提。

```bash
sift-cli cloud status --json
sift-cli cloud upload --json --task vid-42 --provider rclone
sift-cli cloud status --wait --job-id 1 --wait-timeout 60s --json
```

### 7. `sift-cli version`
打印客户端版本、协议版本、最低引擎版本与推荐引擎版本。

## 退出码与 JSON 协议

详见 [contracts/v1/contract.md](https://github.com/kaii9/sift-cli/blob/main/contracts/v1/contract.md) 与 [contracts/v1/examples/](./contracts/v1/examples/)：

| 退出码 | 含义 |
| --- | --- |
| `0` | 命令执行成功（`ok: true`） |
| `2` | 参数错误、非法区间、非法画质、禁止的 `--token` 参数或配置格式错误 |
| `3` | 引擎未启动、重定向拦截、缺少令牌、配置文件权限过宽或鉴权失败（401/403） |
| `4` | 不支持的来源、解析失败/超时、画质上限无法满足、区间越界或直链回退 |
| `5` | 提交结果未知（`SUBMISSION_UNKNOWN`）、下载被拒绝、任务不存在或引擎异常 |

## 卸载

1. 删除二进制文件：
   - macOS：`rm -f /usr/local/bin/sift-cli`（或你的安装路径）
   - Windows：删除 `sift-cli.exe` 并从 `PATH` 移除目录
2. 如需移除本地配置：
   - macOS：`rm -rf "$HOME/Library/Application Support/sift-cli" "$HOME/.config/sift-cli"`
   - Windows：删除 `%APPDATA%\sift-cli`

卸载 `sift-cli` 不会删除 Sift 桌面端已下载的媒体文件或资料库。

## 开发与测试

```bash
# 单元测试 + 竞态检测 + 静态检查
go test -race -count=1 ./...
go vet ./...

# 真实 Sift Engine 端到端集成测试（需指定或已构建 sift-engine，全程使用临时隔离目录）
SIFT_ENGINE_BIN=/path/to/sift-engine go test -tags=integration -v -count=1 ./integration/...
```

## 首版范围限制

- 仅支持单个视频网页下载；网盘选文件、磁力/BT、Telegram、整频道/播放列表、图文与普通直链队列请使用 Sift 桌面端。
- `inspect` 默认仅做本地分类（不访问网页）；显式传入 `--probe` 时可对单个视频网页执行只读元数据/画质预览（不写历史、不入队、需引擎支持 `readOnlyParse`）。
- 仅支持用户有权获取和处理的媒体资源。

## License

[MIT](./LICENSE)
