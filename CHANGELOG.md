# Changelog / 更新日志

All notable changes to **Agent HUD** are documented in this file. / 本文档记录 **Agent HUD** 的所有重要版本变更。

This project adheres to [Semantic Versioning](https://semver.org/) and [Conventional Commits](https://www.conventionalcommits.org/).

## [Unreleased]

### English

#### Fixed

- **CLI hot path**: `main.go` now routes through `cli.Run`, so `render` / `daemon` / `mcp` build only the render dependency graph on every statusline refresh instead of the full preview/config/doctor/wire/inspect/TUI graph. `extractHostFlag` and `runRender` now parse the same flag set: `render <positional> --host X` and `--host=X --unknown --host Y` resolve the host exactly as `flag.Parse` does instead of preloading the wrong normalizer and blanking the statusline.
- **Codex `config.toml` editor**: inline-table edits splice only the edited key's bytes (sibling separators, spacing and key order are preserved); a replaced owned key keeps its indentation and trailing comment, including when the value's closing bracket shares its line with the last element (`"mcp"]  # note`); multi-line strings/arrays/inline tables are scanned with a real TOML lexer state so `x = 1` inside a string is never mistaken for an assignment; shapes the editor cannot splice safely are refused with an error naming the blocking form instead of corrupting the file; mixed LF/CRLF documents keep each line's own terminator.
- **Codex `unwire`**: refuses (exit `2`, file untouched, backup kept) when agent-hud's `tui.status_line_provider` or `[mcp_servers.agent-hud]` would survive the edit because the key sits inside a multi-line construct — previously it deleted the MCP server and exited `0` while the provider still pointed at it. When the previous provider cannot be restored because `tui` was redefined as a non-table, agent-hud's keys are still removed, the backup is kept, and the CLI now prints a `warning:` on stderr naming the backup path instead of a bare `unwired codex`.
- **Install scripts**: download mirrors are opt-in. `ensure-binary.sh/.ps1` no longer ship third-party proxies as a default route; set `AGENT_HUD_MIRRORS="https://mirror.example"` to enable fallbacks. SHA-256 verification stays mandatory on every path.
- `TestSessionSnapshotDedupeCap20AndPrune24h` used a hard-coded date that had already passed and failed on `main`; it now derives its base time from the clock.
- Docs: `CONTRIBUTING.md` and the five READMEs ran the race detector with `CGO_ENABLED=0`, which fails on Linux (`-race requires cgo`); the command now matches `ci.yml` (`CGO_ENABLED=1`). `SECURITY.md` no longer describes `checksums.txt` as signed (the release has no signing step; the installer compares against the digest embedded by the release workflow) and lists the hyperlink scheme allowlist per output format (ANSI: `file:`/`https:`; Codex UiTree: absolute `http`/`https` only).

#### Added

- `SECURITY.md` and `CONTRIBUTING.md`.
- Mutation-verified tests for the ANSI emitter (SGR reset pairing, grapheme-aware truncation, OSC-8 URL smuggling), the transcript collector (malformed lines, partial trailing line, validated-cursor resume, context cancellation) and the Pi extension's host-alias contract; a strict TOML 1.0 fuzz oracle for the Codex editor (`pelletier/go-toml/v2`, test scope only) with a comment-preservation oracle.
- CI: all third-party actions pinned to full commit SHAs; `golangci-lint`, `govulncheck` and `benchstat` pinned to fixed versions; `release.yml` runs the same lint and vulnerability gates as CI before tagging.

---

### 简体中文

#### 修复

- **CLI 热路径**：`main.go` 改为经由 `cli.Run` 分发，`render` / `daemon` / `mcp` 每次状态栏刷新只构建渲染依赖图，不再构建完整的 preview/config/doctor/wire/inspect/TUI 图。`extractHostFlag` 与 `runRender` 共用同一份 flag 定义：`render <位置参数> --host X`、`--host=X --unknown --host Y` 现在按 `flag.Parse` 的语义解析宿主，不会再预载错误的 normalizer 导致状态栏空白。
- **Codex `config.toml` 编辑器**：行内表只拼接被编辑键的字节（兄弟键的分隔符、空格与顺序全部保留）；被替换的自有键保留缩进与行尾注释，包括闭括号与末元素同行的写法（`"mcp"]  # note`）；多行字符串/数组/行内表用真正的 TOML 词法状态扫描，字符串内的 `x = 1` 不会再被当成赋值；无法安全拼接的形态会明确拒绝并指出阻塞形态，而不是损坏文件；混合 LF/CRLF 的文档逐行保留各自的换行符。
- **Codex `unwire`**：当 agent-hud 的 `tui.status_line_provider` 或 `[mcp_servers.agent-hud]` 因位于多行结构内而无法删除时，现在会拒绝（退出码 `2`、文件不变、备份保留）——此前它会删掉 MCP 服务并返回 `0`，而 provider 仍指向它。当 `tui` 被改成非表形态导致旧 provider 无法放回时，agent-hud 的键仍会移除、备份保留，CLI 会在 stderr 打印带备份路径的 `warning:`，而不是只显示 `unwired codex`。
- **安装脚本**：下载镜像改为显式开启。`ensure-binary.sh/.ps1` 不再默认把下载导向第三方代理；设置 `AGENT_HUD_MIRRORS="https://mirror.example"` 才启用回退。所有路径仍强制校验 SHA-256。
- `TestSessionSnapshotDedupeCap20AndPrune24h` 使用了已过期的硬编码日期，在 `main` 上已经失败；现在从时钟取基准时间。
- 文档：`CONTRIBUTING.md` 与五份 README 的竞态检测命令写成了 `CGO_ENABLED=0`，在 Linux 上会直接失败（`-race requires cgo`）；现在与 `ci.yml` 一致（`CGO_ENABLED=1`）。`SECURITY.md` 不再把 `checksums.txt` 描述为已签名（发布流程没有签名步骤；安装器比对的是发布工作流嵌入的摘要），并按输出格式分别列出超链接协议白名单（ANSI：`file:`/`https:`；Codex UiTree：仅绝对 `http`/`https`）。

#### 新增

- `SECURITY.md` 与 `CONTRIBUTING.md`。
- ANSI 发射器（SGR 重置配对、字素簇感知截断、OSC-8 URL 走私）、transcript 收集器（畸形行、末尾半行、校验游标后续读、上下文取消）与 Pi 扩展宿主别名契约的变异验证测试；Codex 编辑器的严格 TOML 1.0 fuzz 校验器（`pelletier/go-toml/v2`，仅测试作用域）与注释保留校验器。
- CI：所有第三方 Action 固定到完整 commit SHA；`golangci-lint`、`govulncheck`、`benchstat` 固定版本；`release.yml` 在打 tag 前跑与 CI 相同的 lint 与漏洞扫描门禁。

---

## [v1.0.0] - 2026-12-08

### English

First stable release of **Agent HUD** — a single zero-dependency static Go binary providing one unified, modular statusline engine and interactive TUI studio across **Claude Code**, **Antigravity CLI (`agy`)**, **Pi**, and **Codex CLI (`v0.174+`)**.

#### Highlights

- **Unified 4-Host Statusline Engine**:
  - **Claude Code & Antigravity CLI (`agy`)**: Fast ANSI subprocess rendering (`stdin -> stdout`) with normalized quota semantics (`used_percentage` and `remaining_fraction`), grouped Agy `Gemini 5h / 7d` and `3P 5h / 7d` buckets, and live reset countdowns.
  - **Pi Coding Agent**: Zero-dependency TypeScript bridge communicating asynchronously over a session-scoped companion IPC daemon with strict width clamping.
  - **Codex CLI (`v0.174+`)**: Built-in pure-Go stdio MCP server (`agent-hud mcp`) emitting version-gated multi-line `UiTree` JSON with zero refresh tokens.
- **18 Pluggable Modules, 4 Presets & Orthogonal Metric Bars**:
  - Presets `full` (3 rows), `compact` (2 rows), `minimal` (1 row), and `zen` (1 row) with automatic narrow-terminal degradation (`<100` cols) and empty-row collapsing.
  - Independently combine `valueFormat` (`percent`, `fraction`, `both`, `none`) with `barStyle` (`bar` `█░`, `blocks` `▰▱`, `squares` `■`, `none`), plus global `customSegments`, clickable project links, and a read-only 200ms-bounded Git collector.
- **Interactive TUI Suite**:
  - `agent-hud setup`: 5-step guided Huh v2 setup wizard with automatic host detection and safe wiring.
  - `agent-hud config`: Full-screen Bubble Tea v2 Config Studio with Wide 120 + Narrow 80 live preview across all 4 hosts.
  - `agent-hud -p` / `agent-hud inspect`: Auto-polling Session Inspector showing active cross-host sessions, deduped quotas, spend ledger, and system memory (`--json` / `--plain` supported).
- **Cross-Host Quotas, Offline Spend Ledger & Fast Startup**:
  - Provider-scoped quota sharing, incremental byte-offset transcript cursor, offline session/daily cost ledger, and streaming `json/v2` `jsontext` encoding to cut cold-start latency and eliminate row flash-in.
- **Lossless JSONC Config & 5-Language i18n**:
  - Comment-preserving JSONC storage with optimistic concurrency checks, automatic `.undo.jsonc` rollback, IDE JSON Schema, and workspace security guard blocking project-level executable `customSegments`.
  - Embedded `en`, `zh-CN`, `zh-TW`, `ja`, and `ko` catalogs with custom locale pack overrides and accurate CJK grapheme width alignment.
- **Safe Installation & 6-Platform Verified Distribution**:
  - Native plugins/packages for Claude Code, Agy, Pi, and Codex, plus transactional `wire`/`unwire` that backs up and restores existing third-party statuslines without silent overwrites.
  - Static `CGO_ENABLED=0` binaries and compressed archives for macOS, Linux, and Windows (`arm64` & `amd64`) with retry/mirror downloads and fail-closed SHA-256 verification.

---

### 简体中文

**Agent HUD** 首个正式稳定版 —— 基于单文件零外部依赖静态 Go 二进制，一套引擎统一驱动 **Claude Code**、**Antigravity CLI (`agy`)**、**Pi** 与 **Codex CLI (`v0.174+`)** 的模块化终端状态栏与全屏 TUI 配置工作室。

#### 核心亮点

- **四端统一状态栏引擎**：
  - **Claude Code 与 Antigravity CLI (`agy`)**：极速 ANSI 子进程渲染（`stdin -> stdout`），统一归一化相反的配额语义（`used_percentage` 与 `remaining_fraction`），Agy 端按系列成组展示 `Gemini 5h / 7d` 与 `3P 5h / 7d` 配额及精确重置倒计时。
  - **Pi Coding Agent**：零外部依赖 TypeScript 薄桥接，通过随会话启停的本地伴生 Socket Daemon 异步通信，并做严格列宽裁剪防止折行。
  - **Codex CLI (`v0.174+`)**：内置纯 Go stdio MCP 服务（`agent-hud mcp`），按版本自动门控输出多行原生 `UiTree` JSON，刷新过程零 Token 消耗。
- **18 个可插拔模块、4 套预设与正交进度条**：
  - 内置 `full`（3 行）、`compact`（2 行）、`minimal`（1 行）与 `zen`（1 行）四套预设，支持 `<100` 列窄屏自动降级与空行折叠。
  - 数值格式 `valueFormat`（`percent`、`fraction`、`both`、`none`）与进度条样式 `barStyle`（`bar` `█░`、`blocks` `▰▱`、`squares` `■`、`none`）自由正交组合，并支持全局自定义命令模块 `customSegments`、可点击项目链接及 200ms 超时封顶的只读无锁 Git 采集器。
- **全套交互式 TUI 工具链**：
  - `agent-hud setup`：5 步 Huh v2 引导向导，自动探测已安装宿主并安全绑定。
  - `agent-hud config`：Bubble Tea v2 全屏配置工作室（Config Studio），支持 Wide 120 + Narrow 80 双宽度四宿主实时预览。
  - `agent-hud -p` / `agent-hud inspect`：自动轮询的会话详情检查器（Session Inspector），一站查看跨宿主活跃会话、去重配额快照、费用账本与系统内存（支持 `--json` / `--plain` 导出）。
- **跨宿主配额共享、离线费用账本与极速冷启动**：
  - 按 provider 维度的跨宿主配额共享、字节偏移增量 JSONL 游标、本地离线会话/当日费用账本，以及基于 `json/v2` `jsontext` 的流式热路径，大幅降低冷启动延迟并消除首屏行闪烁。
- **无损 JSONC 配置与五语内置（东亚宽字符对齐）**：
  - 保留注释的 JSONC 无损回写，具备乐观锁并发检测、写入前自动 `.undo.jsonc` 回滚备份、IDE JSON Schema 补全，并严格拦截项目级 `.agent-hud.jsonc` 中的可执行 `customSegments`。
  - 内置 `en`、`zh-CN`、`zh-TW`、`ja`、`ko` 五种完整词条，支持外部自定义语言包覆盖及精确的中日韩与 Emoji 终端列宽对齐。
- **安全绑定安装与 6 平台强制校验分发**：
  - 支持四端原生插件/包渠道安装，事务式 `wire`/`unwire` 自动备份与还原既有第三方状态栏，绝不静默覆盖。
  - 提供 macOS / Linux / Windows（`arm64` & `amd64`）全静态 `CGO_ENABLED=0` 二进制与压缩包，支持下载重试、镜像源与强制失败关闭的 SHA-256 校验。

---

### Quick Install / 快速安装

```bash
# Claude Code (native plugin / 原生插件)
/plugin install agent-hud --marketplace FlameMida/agent-hud

# Antigravity CLI (native plugin / 原生插件)
agy plugin install https://github.com/FlameMida/agent-hud

# Pi Coding Agent (native package / 原生包)
pi install npm:agent-hud

# Codex CLI (native plugin marketplace / 原生插件市场)
codex plugin marketplace add https://github.com/FlameMida/agent-hud
codex plugin add agent-hud@agent-hud

# Standalone binary (fail-closed SHA-256 verified / 独立二进制安装，强制 SHA-256 校验)
AGENT_HUD_VERSION=1.0.0 ./scripts/install.sh
```

**Full Changelog**: [v1.0.0](https://github.com/FlameMida/agent-hud/commits/v1.0.0)
