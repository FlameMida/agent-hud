# Changelog / 更新日志

All notable changes to **Agent HUD** are documented in this file. / 本文档记录 **Agent HUD** 的所有重要版本变更。

This project adheres to [Semantic Versioning](https://semver.org/) and [Conventional Commits](https://www.conventionalcommits.org/).

## [Unreleased]

## [v2.0.2] - 2026-12-16

### Bug Fixes / 问题修复

- **agy**: Resolve provisional 512k startup context window against model catalog ([`c100a35`](https://github.com/FlameMida/agent-hud/commit/c100a35c587e675b8936cc1d634c2e5a0736bb0b))

**Full Changelog**: [v2.0.1...v2.0.2](https://github.com/FlameMida/agent-hud/compare/v2.0.1...v2.0.2)

## [v2.0.1] - 2026-12-16

### Bug Fixes / 问题修复

- **agy**: Derive context percentage from real prompt tokens and window size ([`cf7fd9c`](https://github.com/FlameMida/agent-hud/commit/cf7fd9cc37e292a5c80e7b4f9e18458b91db3a9a))

**Full Changelog**: [v2.0.0...v2.0.1](https://github.com/FlameMida/agent-hud/compare/v2.0.0...v2.0.1)

## [v2.0.0] - 2026-12-15

### English

Major **v2.0.0** release of **Agent HUD** — introducing agent-native lifecycle commands, 6 built-in themes with unified cross-host layout parity, cross-window quota arbitration, live speed & fixed-point pricing intelligence, OS-level stability barriers, and the brand-new **Desk Console** visual identity.

#### Highlights

- **Agent-Native Lifecycle & Headless Commands**:
  - Added headless `--json` commands for agents and automation: `agent-hud init --detect/--apply`, `agent-hud config inspect/apply/themes/preview/undo/reset`, and two-phase resumable `agent-hud uninstall --plan/--apply` (`--resume` & `--expected-run-id`).
  - Added native Pi `/agent-hud init|config|doctor|uninstall|sync` interactive `ctx.ui` menus, managed `SKILL.md` synchronization, and an offline embedded Pi package (`pi_embed.go`).
  - Protected concurrent lifecycle operations with 4 OS-level advisory file locks (`lifecycle-{data,binary,cache,config}.flock`) and per-request Daemon shutdown receipts.
- **6 Built-in Themes & Cross-Host Visual Parity**:
  - Added 6 TrueColor themes (`default`, `tokyo-night`, `catppuccin-mocha`, `nord`, `minimal-mono`, `capsule`), real outer margins (`paddingTop` / `paddingLeft` / `paddingRight`), and 4-level smart path compression.
  - Updated the `full` preset layout (moving `speed` to row 2 right and `environment`/`session` to row 3 right; `<100`-col narrow mode hides `environment` and `session`) with strict width/height parity across ANSI, Codex `UiTree`, and Pi.
- **Cross-Window Quota Arbitration, Speed & Real-Time Pricing Intelligence**:
  - Added lossless cross-window quota arbitration (`quota-snapshot-v2`) and background singleflight `agent-hud sync` (`--target all|pricing|quota`) with zero synchronous network calls on the render hot path and one-toggle offline mode (`behavior.offline` / `AGENT_HUD_OFFLINE=1`).
  - Added unified 4-host TTFT / `tok/s` / session average speed metrics, fixed-point integer `CostLedger` v2 with 4-tier live model pricing, downward correction support, and context-window overrides.
- **Stability, Self-Healing & Security Hardening**:
  - Added three-state host ownership verification with complete original backups (`wire-state/<host>.json`), CC/Agy lightweight Hooks sidecars with 5s transient activity cleanup, and strictly read-only redacted `doctor` diagnostics.
  - Added `SECURITY.md`, `CONTRIBUTING.md`, bilingual issue/PR templates, SHA-pinned CI/Release workflows with `golangci-lint` + `govulncheck` release gates, and hardened lock/shutdown concurrency across macOS, Linux, and Windows.
- **New Desk Console Brand Identity**:
  - Replaced the legacy brand kit with the **Desk Console** identity across logos, module icons, 3D console artwork, social previews, 5-language adaptive README diagrams, and reproducible `assets/source/` build scripts.

---

### 简体中文

**Agent HUD v2.0.0** 大版本发布 —— 带来 Agent 原生生命周期命令、6 套内置主题与四端视觉布局对齐、跨窗口配额仲裁、实时生成速度与定点计费引擎、OS 级稳定性屏障以及全新 **Desk Console（桌面控制台）** 品牌视觉。

#### 核心亮点

- **Agent 原生生命周期与无头命令**：
  - 新增无头 `--json` 生命周期子命令：`agent-hud init --detect/--apply`、`agent-hud config inspect/apply/themes/preview/undo/reset` 以及支持 `--resume` 与 `--expected-run-id` 的两阶段可恢复卸载 `agent-hud uninstall --plan/--apply`。
  - Pi 端新增 `/agent-hud init|config|doctor|uninstall|sync` 原生 `ctx.ui` 交互菜单、受管 `SKILL.md` 自动同步与仓库根离线内嵌 Pi 包（`pi_embed.go`）。
  - 新增四锁 OS 内核并发屏障（`lifecycle-{data,binary,cache,config}.flock`）与按请求隔离的 Daemon 关停收据，保障升级、渲染与卸载并发安全。
- **6 套内置主题与四端视觉对齐**：
  - 新增 6 套 TrueColor 内置主题（`default`、`tokyo-night`、`catppuccin-mocha`、`nord`、`minimal-mono`、`capsule`）、真实外边距与 4 级路径智能压缩。
  - 优化 `full` 预设布局（`speed` 移至第 2 行右侧、`environment`/`session` 移至第 3 行右侧，`<100` 列窄屏仅隐藏 `environment` 与 `session`），在 ANSI、Codex `UiTree` 与 Pi 端实现一致的宽高预算控制。
- **跨窗口配额仲裁、速度统计与实时计费**：
  - 新增无损跨窗口配额仲裁（`quota-snapshot-v2`）与后台单飞同步命令 `agent-hud sync`（`--target all|pricing|quota`），渲染热路径保持零同步网络等待，并支持 `behavior.offline` / `AGENT_HUD_OFFLINE=1` 一键离线关闭。
  - 新增四端统一的 TTFT / `tok/s` / 会话均速统计，升级定点整数 `CostLedger` v2 与四级实时模型定价，支持向下校正与上下文窗口覆写。
- **稳定性底座、自愈与供应链安全**：
  - 新增分宿主三态所有权校验、完整原始配置备份（`wire-state/<host>.json`）、CC/Agy 轻量 Hooks 侧车与 5s 瞬态活动清理，以及严格只读脱敏的 `doctor` 诊断。
  - 新增 `SECURITY.md`、`CONTRIBUTING.md` 与双语 Issue/PR 模板，将 CI 与 Release 供应链全部固定至 40 位 SHA 并加入 `golangci-lint` / `govulncheck` 发布门禁，同时加固多平台文件锁与异步关停并发稳定性。
- **全新 Desk Console（桌面控制台）品牌视觉**：
  - 全面换用 **Desk Console** 品牌体系，覆盖 Logo、18 个模块图标、3D 控制台插图、社交分享图、五语明暗自适应 README 配图及可复现的 `assets/source/` 工程源文件。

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
AGENT_HUD_VERSION=2.0.0 ./scripts/install.sh
```

**Full Changelog**: [v1.0.0...v2.0.0](https://github.com/FlameMida/agent-hud/compare/v1.0.0...v2.0.0)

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
