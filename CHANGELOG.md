# Changelog / 更新日志

All notable changes to **Agent HUD** are documented in this file. / 本文档记录 **Agent HUD** 的所有重要版本变更。

This project adheres to [Semantic Versioning](https://semver.org/) and [Conventional Commits](https://www.conventionalcommits.org/).

## [Unreleased]

## [v2.3.0] - 2026-12-30

### English

**Agent HUD v2.3.0** unifies the CLI under a zero-`init()` Cobra command tree with modern dual-stream human output and 5-locale OS auto-detection, fixes Antigravity CLI (`agy`) context model-family matching so effective context ratios render reliably by default, and delivers 7 lightweight fail-closed storage & IPC boundary hardening upgrades (zero new persistent transaction files, zero new nested lock levels, and zero breaking `--json` Schema or exit-code changes).

#### Highlights

- **Cobra Command Tree, Unified Dual-Stream Human CLI & 5-Locale Auto-Detection**:
  - Migrated public CLI commands onto an explicitly constructed zero-`init()` Cobra command tree (`github.com/spf13/cobra`) with grouped help (`core`, `lifecycle`, utilities), full public flag documentation, and shell completions (`agent-hud completion bash|zsh|fish|powershell`) that hide internal commands/flags.
  - Preserved dual-layer zero-Cobra hot-path bypass for `render`, `hook`, `daemon`, `mcp`, and fast `-v`/`--version`/`version`, while retaining full backward compatibility for `-p`/`--popup`, legacy single-dash long flags, `--json` single-line error envelopes, and strict anti-mutation guards against misplaced flags, `--help=false`, and `-test.*`.
  - Added a unified dual-stream human presenter across `doctor`, `doctor --fix`, `update`, `path`, `init`, `wire`, `unwire`, `sync`, `uninstall`, and `config` subcommands with independent `stdout`/`stderr` TTY & `NO_COLOR`/`TERM=dumb` degradation, conservative safe-folding (never hiding failures, third-party protections, or manual follow-ups), and `--verbose` expansion.
  - Aligned `"auto"`, `C`/`POSIX` locale handling, and non-hot-path OS locale fallback (`macOS` / `Windows`) across CLI help, presenter output, `inspect`, and `render` with complete 5-language catalog parity (`en`, `zh-CN`, `zh-TW`, `ja`, `ko`).
- **Agy Context Window Model-Family Matching & Full-Chain Provenance Isolation**:
  - Upgraded Agy local DB cache & transcript cursors (`v2`) with dedicated `CanonicalAgyModelFamily` normalization, redacted/escaped model-ID collision guards, and 5-step tiered compatibility matching so same-model Agy sessions (e.g., `gemini-4-neon-xhigh` / `Gemini Neon (XHigh)`) render full effective context ratios (`used/limit`) by default instead of falsely degrading as model-switched.
  - Isolated stdin, transcript, and Agy DB context numerator provenance end-to-end across `RenderService`, SWR merging, `ReconcileContextBudget`, and offline `inspect` tri-state reprojection (`PreEvaluatedSwitched *bool`) with zero public JSON Schema drift.
- **Lightweight Storage & IPC Boundary Hardening (7 Fail-Closed Upgrades)**:
  - **Symmetric Bounded Regular-File I/O & Error-Aware State Reads**: Introduced `ReadBoundedRegularFile` / `ReadBoundedRegularFileInRoot` (preserving `os.Root` pinning) with symmetric read/write size caps (`4 MiB` configs/pricing/backups/Pi assets, `2 MiB` custom i18n, `1 MiB` sync/update/quota/wire-state/SKILL.md/manifest/journal/receipt), error-aware multi-key sync & all-path update guards, `sweeper` protected-list error preservation (`IncompleteDomains`), and explicit `jsonc` undo read/rollback error propagation.
  - **Per-CacheDir Runtime Socket Isolation & Cross-Language `CacheDirHash`**: Switched short `XDG_RUNTIME_DIR` POSIX endpoints to `<rt>/agent-hud/d-<hash[:12]>.sock` (with 95/96/97 UTF-8 byte boundary fallback matching Go & Pi TS byte-for-byte), blocked ASCII control characters before any side effects across `daemon`, `doctor --fix`, and `uninstall` (exit `2` / `invalid_socket_path`), added 64-hex `cacheDirHash` to `hello_ok`/`pong` across all 5 compatibility paths, and prevented non-isolated stale socket auto-unlink across startup, shutdown, and exit polling.
  - **Bounded Idempotent Periodic Flush Stop & Fail-Closed Shutdown Receipts**: Added `CostLedger.StartPeriodicFlushBounded` and upfront shutdown-budget slicing in `daemon.Server` with non-double-blocking CLI outer `defer`, propagating periodic flush timeouts and receipt write errors so `uninstall` fails closed (`daemon_flush_unverified`) before Phase B.
  - **Acyclic Host Lock Order, Target-Attributed Backups, Pi 7-State Recovery & Uninstall Consistency**: Added `settingsPath`/`targetPath` attribution to all 4 host backup formats under a complete acyclic lock order (`settings -> hooks -> {pi-package, skill} -> wire-state`), implemented `CleanManifestOwnedDirDetailed` (never deleting read-failed paths) and in-lock Pi 7-state recovery with anti-downgrade arbitration, moved uninstall journal semantic validation to shared `port.ValidateUninstallJournal` (`<= 1 MiB` `SaveJournal` preserving prior valid journals), and reconciled `UninstallReport.Steps[].PreservedPaths` across success, no-purge/partial-purge failures (`finalize_failed` preserving journal), and `--resume`.

---

### 简体中文

**Agent HUD v2.3.0** 推出零 `init()` 的 Cobra 命令树、现代简洁双流人类可读 CLI 输出与 5 语言系统语言自动识别，修复 Antigravity CLI（`agy`）本地数据库模型族误判导致的上下文比例默认隐藏问题，并一次性落地全部 7 项轻量 Fail-Closed 存储与 IPC 边界加固（零新增持久化事务文件、零新增嵌套锁层级、零公开 `--json` Schema 或退出码破坏性变更）。

#### 核心亮点

- **Cobra 命令树治理、统一双流人类可读输出与 5 语言自动识别**：
  - 将全部公开 CLI 命令迁移至显式装配的零 `init()` Cobra 命令树，提供清晰分组帮助（核心 / 生命周期 / 辅助工具）、完整公开参数说明与 Shell 自动补全（`agent-hud completion bash|zsh|fish|powershell`），天然隐藏内部命令与内部 flag。
  - 在 `cli.Run` 与 `Runner.Run` 双层保持 `render`、`hook`、`daemon`、`mcp` 及极速 `-v`/`--version`/`version` 零 Cobra 直通，完整兼容 `-p`/`--popup`、旧单横杠长参数、`--json` 单行错误信封，并补齐错位参数、`--help=false` 与 `-test.*` 防误写守卫。
  - 为 `doctor`、`doctor --fix`、`update`、`path`、`init`、`wire`、`unwire`、`sync`、`uninstall` 及 `config` 子命令落地统一双流人类可读输出：按 `stdout`/`stderr` 独立探测 TTY 与 `NO_COLOR`/`TERM=dumb` 降级、仅按白名单折叠良性无动作项（绝不吞掉故障/第三方保护/人工指引），支持 `--verbose` 展开明细。
  - 全链路统一 `"auto"` 与 `C`/`POSIX` 变体跳过策略及非热路径 OS 系统语言兜底（`macOS` / `Windows`），`en`/`zh-CN`/`zh-TW`/`ja`/`ko` 5 语言帮助与人类输出 100% 键一致。
- **Agy 上下文模型家族匹配与全链路分子出处隔离修复**：
  - 升级 Agy 本地 DB 缓存与转录游标（`v2`），引入 Agy 专属 `CanonicalAgyModelFamily`、脱敏 ID 冲突防线与五步分级匹配，修复同模型会话（如 `gemini-4-neon-xhigh` / `Gemini Neon (XHigh)`）被误判切模型的问题，默认完整显示有效上下文比例（`used/limit`）。
  - 在 `RenderService`、SWR 合并、`ReconcileContextBudget` 与离线 `inspect` 三态重投影（`PreEvaluatedSwitched *bool`）全链路隔离 stdin / transcript / Agy DB 三源分子出处，公开 `--json` Schema 零漂移。
- **7 项轻量存储与 IPC 边界加固（ADR-0016）**：
  - **对称有界常规文件读写与错误感知状态读**：新增 `ReadBoundedRegularFile` / `ReadBoundedRegularFileInRoot`（完整保留 `os.Root` 固定边界）并建立对称读写容量矩阵（`4 MiB` 配置/定价/宿主备份/Pi 资产、`2 MiB` 自定义词典、`1 MiB` 同步/更新/配额/wire-state/SKILL.md/清单/卸载日志/关停收据），打通同步多键与更新全路径写前校验、清扫器保护清单错误保真（`IncompleteDomains`）及 `jsonc` undo 读错/回滚删错透传。
  - **跨缓存目录 Socket 隔离与跨语言 `CacheDirHash` 校验**：短 `XDG_RUNTIME_DIR` 默认 POSIX 端点升级为 `<rt>/agent-hud/d-<hash[:12]>.sock`（95/96/97 UTF-8 字节边界与 Go/Pi TS 逐字节一致）；在 `daemon`、`doctor --fix`、`uninstall` 破坏性入口前置零副作用拦截 ASCII 控制字符（退出 `2` / `invalid_socket_path`）；在 `hello_ok`/`pong` 引入 64 位十六进制 `cacheDirHash` 并贯通 5 类兼容矩阵，非隔离端点全路径禁删陈旧 Socket。
  - **Daemon 周期刷盘幂等有界停止与可信失败收据**：新增 `CostLedger.StartPeriodicFlushBounded` 与 `daemon.Server` 前置总预算切分，消除 CLI 外层 `defer` 二次阻塞；周期刷盘超时或收据写错强制失败并阻断卸载 Phase B（`daemon_flush_unverified`）。
  - **宿主完整无环锁序、备份归属校验、Pi 7 态恢复与卸载一致性**：为全部 4 类宿主备份补齐 `settingsPath`/`targetPath` 归属校验并严守全局无环锁序（`settings -> hooks -> {pi-package, skill} -> wire-state`）；落地 `CleanManifestOwnedDirDetailed`（读错绝不误删）与锁内 Pi 7 态恢复/防降级仲裁；将卸载日志纯函数校验下沉至共享 `port.ValidateUninstallJournal`（`SaveJournal` `1 MiB` 超限保留旧有效日志）；统一校正成功、无 purge/部分 purge 失败（`finalize_failed` 保留日志）与 `--resume` 下的 `PreservedPaths`。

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

# Linux / macOS standalone binary (auto PATH + fail-closed SHA-256 / 独立安装脚本)
AGENT_HUD_VERSION=2.3.0 ./scripts/install.sh
```

```powershell
# Windows standalone binary (auto User PATH + fail-closed SHA-256 / Windows 独立安装脚本)
$env:AGENT_HUD_VERSION = "2.3.0"; .\scripts\install.ps1
```

**Full Changelog**: [v2.2.0...v2.3.0](https://github.com/FlameMida/agent-hud/compare/v2.2.0...v2.3.0)

## [v2.2.0] - 2026-12-29

### English

**Agent HUD v2.2.0** delivers a unified wide/narrow adaptive layout redesign across all four supported hosts, switches context bars to honest effective auto-compact budgets by default (`context.budgetMode`), and introduces a zero-dependency pure-Go Zero-Mutation read-only SQLite3/WAL + Protobuf telemetry collector for Antigravity CLI (`agy`).

#### Highlights

- **Adaptive Wide/Narrow Layout Redesign & Four-Host Visual Parity**:
  - Added independent built-in wide (`>= 110` cols) and narrow (`< 110` cols, plus `< 76` ultra-narrow compact tier) layouts across all 4 presets (`full`, `compact`, `minimal`, `zen`) with config provenance tracking (preserving explicit `layout.rows`, `layout.narrow.rows`, `hideSegments`, and `hostOverrides.<host>.preset`) and priority-aware vertical budgeting (`activity -> secondary_quota -> primary_quota -> bottom -> metrics`).
  - Adopted refined solid bars (`█░`), unified intra-group compact separators (`·`) across ANSI and Codex `UiTree`, promoted full project paths to Row 1, made status silent during normal running/idle states (lighting up only for pending confirmations), split Agy's 4-bucket quotas into aligned `quota:primary` and `quota:secondary` rows with shared degradation, added named sanitized MCP servers on the bottom row, and unified `[sandbox]  ⚡ N tok/s · avg M` (preserving TTFT in `agent-hud -p`).
  - Added opt-in `cost.enabled` (default `false`), suppressing HUD cost output, ledger writes, and on-demand cost collection while keeping decoupled context-window resolution intact; set `agent-hud config set cost.enabled=true` to re-enable 4-tier pricing.
- **Four-Host Effective Context Budget & Honest Estimation (`context.budgetMode`)**:
  - Added `context.budgetMode` (`"autoCompact"` default | `"physical"`) powered by unified `ResolvePhysicalContextWindow` and `ReconcileContextBudget` across Claude Code, Antigravity CLI (`agy`), Pi, and Codex CLI, formatting `1M`/`2M` context caps cleanly and marking estimated context figures with `~`.
  - Upgraded all four host normalizers and transcript/billing pipelines: Claude native 400k-eligible model handling and coherent Layer 1 token accounting; Codex `DisklessNormalizer`, post-compaction `~total_tokens` estimation, reasoning watermarks, and single-handle full-prefix SHA-256 rollout continuity checks; Pi `cacheWrite1h` fix, `usage_accounting_version: 2` with bounded `<= 60 KiB` paid-prefix migration evidence, and daemon `"pi_usage_v2"` capability negotiation.
- **Zero-Mutation Read-Only Agy Local DB Telemetry (`behavior.agyLocalDb`)**:
  - Built a zero-new-dependency pure-Go SQLite3/WAL streaming reader and Agy Protobuf decoder (`internal/adapter/outbound/collector/agydb`) for Agy conversation context, compaction detection (`CHECKPOINT`), and step telemetry—using chained `os.Root` handle pinning across POSIX and Windows with strict Zero-Mutation guarantees (no `-wal`/`-shm`/journal/temp writes).
  - Enforced shared bounded `OperationBudget` (`200ms`, `128 MiB` read, `32 MiB` alloc, `32,768` pages, `100,000` rows, `16 MiB` single BLOB cap), pre-read bounded cache loading, deferred SWR publication verified on reload, and monotonic `behavior.agyLocalDb` privacy gating (`default: true`; workspace configs cannot relax global `false`, with fail-closed JSONC AST validation rejecting `null` and Unicode-folded alias keys).
- **Session Inspector (`agent-hud -p`), Security & Cross-Platform Hardening**:
  - Upgraded `agent-hud -p` and `--plain` with versioned HMAC-verified root/policy privacy gates, zero-env lossless bidirectional budget reprojection, full context reconciliation diagnostics (auto-compact trigger thresholds, Pi reserve validation, Layer 1/2 token breakdown, and named MCP status), and comprehensive external redaction for embedded secrets, protocol-relative URL credentials, Bearer tokens, and correlation/tool-call IDs.
  - Synced `schemas/config.schema.json`, CLI/TUI Config Studio, Pi `/agent-hud` menus, and all 5 locales (`en`, `zh-CN`, `zh-TW`, `ja`, `ko`) while keeping `CGO_ENABLED=0` and zero new `go.mod` dependencies.

---

### 简体中文

**Agent HUD v2.2.0** 带来面向四宿主的宽/窄双布局视觉重设计、默认按「有效自动压缩上限」对账的四端上下文预算引擎（`context.budgetMode`），以及零新增依赖的纯 Go Zero-Mutation 只读 SQLite3/WAL + Protobuf Agy 本地遥测采集能力。

#### 核心亮点

- **自适应宽/窄双布局与四端统一视觉重设计**：
  - 为 4 套内置预设（`full`、`compact`、`minimal`、`zen`）提供独立的宽屏（`>= 110` 列）与窄屏（`< 110` 列，含 `< 76` 极窄紧凑档）排布，结合配置来源追踪（完整兼容用户显式 `layout.rows`、`layout.narrow.rows`、`hideSegments` 与 `hostOverrides.<host>.preset`）及优先级感知的全域垂直预算（`activity -> secondary_quota -> primary_quota -> bottom -> metrics`），消除窄屏截断与核心信息丢失。
  - 落地精修实心条（`█░`）、ANSI 与 Codex `UiTree` 统一的组内淡点分隔符（`·`）、首行完整路径、静默常规状态（仅待确认时亮起）、Agy 4 桶拆分为共享降级对齐的 `quota:primary` / `quota:secondary`、底行左具名脱敏 MCP 服务器与底行右统一 `[沙箱]  ⚡ N tok/s · avg M`（TTFT 完整保留于 `agent-hud -p`）。
  - 新增 `cost.enabled` 开关（默认 `false`），默认关闭 HUD 费用展示、账本写盘与按需计费采集并保留解耦上下文窗口解析；可通过 `agent-hud config set cost.enabled=true` 按需重新启用 4 层计费。
- **四宿主有效上下文预算对账与诚实估算（`context.budgetMode`）**：
  - 新增 `context.budgetMode`（默认 `"autoCompact"` | `"physical"`），在 Claude Code、Antigravity CLI（`agy`）、Pi 与 Codex CLI 上统一落地 `ResolvePhysicalContextWindow` 与 `ReconcileContextBudget`，支持 `1M`/`2M` 紧凑容量展示与估算值 `~` 标记。
  - 全面升级四端 Normalizer 与转录/计费管线：Claude 原生 400k 适配与相干 Layer 1 用量核算；Codex `DisklessNormalizer`、压缩后 `~total_tokens` 估算、推理水位与单句柄完整前缀 SHA-256 Rollout 连续性校验；Pi 修复 `cacheWrite1h`、新增 `usage_accounting_version: 2`（含 `<= 60 KiB` 紧凑已付前缀迁移证据）及 Daemon `"pi_usage_v2"` 能力协商。
- **零侵入只读 Agy 本地数据库遥测（`behavior.agyLocalDb`）**：
  - 零新增第三方依赖，实现纯 Go SQLite3/WAL 流式解析器与 Agy Protobuf 解码器（`internal/adapter/outbound/collector/agydb`），采集 Agy 对话上下文、压缩状态（`CHECKPOINT`）与步骤遥测；基于逐级 `os.Root` 句柄链式钉住防范 POSIX/Windows 符号链接与重解析点穿越，严格满足 Zero-Mutation（绝不创建或修改 `-wal`/`-shm`/journal/临时文件）。
  - 通过共享 `OperationBudget`（`200ms` / `128 MiB` 读 / `32 MiB` 分配 / `32,768` 页 / `100,000` 行 / `16 MiB` 单 BLOB 上限）、前置限流缓存读取、重载复验后延迟发布 SWR 与单调隐私开关 `behavior.agyLocalDb`（默认 `true`；工作区不可放宽全局 `false`，JSONC AST 严格拦截 `null` 与 Unicode 折叠别名键）保障性能与安全边界。
- **会话检视器（`agent-hud -p`）、安全脱敏与跨平台加固**：
  - `agent-hud -p` 与 `--plain` 新增版本化 HMAC 根/策略隐私门控、无环境变量双向无损预算重投影、完整上下文对账诊断（自动压缩阈值、Pi 预留空间校验、Layer 1/2 Token Breakdown 与具名 MCP 状态），并全面加固嵌入式密钥、协议相对 URL 凭据、Bearer Token 与关联/工具调用 ID 的全链路脱敏。
  - 同步更新 `schemas/config.schema.json`、CLI/TUI Config Studio、Pi `/agent-hud` 菜单与 5 语本地化词典（`en`、`zh-CN`、`zh-TW`、`ja`、`ko`），保持 `CGO_ENABLED=0` 静态单二进制且 `go.mod` 零新增依赖。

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

# Linux / macOS standalone binary (auto PATH + fail-closed SHA-256 / 独立安装脚本)
AGENT_HUD_VERSION=2.2.0 ./scripts/install.sh
```

```powershell
# Windows standalone binary (auto User PATH + fail-closed SHA-256 / Windows 独立安装脚本)
$env:AGENT_HUD_VERSION = "2.2.0"; .\scripts\install.ps1
```

**Full Changelog**: [v2.1.0...v2.2.0](https://github.com/FlameMida/agent-hud/compare/v2.1.0...v2.2.0)

## [v2.1.0] - 2026-12-28

### English

**Agent HUD v2.1.0** delivers cross-platform managed `PATH` integration so `agent-hud` is directly runnable from any terminal on Linux, macOS, and Windows, introduces fail-closed silent background self-updates anchored to official GitHub `checksums.txt`, and polishes HUD top spacing and metric threshold color accuracy.

#### Highlights

- **Cross-Platform Managed `PATH` Integration (`agent-hud path`)**:
  - Kept `<DataDir>/bin/agent-hud[.exe]` as the sole authoritative binary and lock directory while automatically wiring terminal access across Linux, macOS, and Windows via a unified Go `PathManager` (`agent-hud path status|install|uninstall`, `agent-hud init --apply`, `agent-hud setup`, `agent-hud config --wizard`, `scripts/install.sh`, and the new Windows `scripts/install.ps1`).
  - POSIX installs a managed symlink at `~/.local/bin/agent-hud` (skipping rc edits when `~/.local/bin` is already on `PATH`, or writing a single paired marker block with shell startup priority and concurrent-editor protection); Windows updates user-level `HKCU\Environment\Path` preserving `REG_EXPAND_SZ` with out-of-lock `WM_SETTINGCHANGE` broadcast (no admin required).
  - Supports `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` opt-out, strict three-state protection against overwriting third-party binaries or user-modified rc blocks, and generation-checked reversible cleanup in `agent-hud uninstall --apply --purge-binary` (with `preservedPaths` reporting and `--resume` reinstall protection).
- **Silent Self-Update & Version Check (`agent-hud update`)**:
  - Added top-level `update` config (`update.mode`: `"auto"|"notify"|"off"`, default `"auto"`; `update.checkIntervalHours`: `1..168`, default `24`), strict JSON Patch integer enforcement, workspace anti-relaxation guards, and Fail-Closed `EffectiveNetworkPolicy` integration (zero synchronous network calls on the render hot path).
  - Anchored version discovery (`releases/latest`) and `checksums.txt` strictly to a 5-host official GitHub HTTPS allowlist, with `AGENT_HUD_MIRRORS` archive fallback and four-gate verification (archive SHA-256, safe archive extraction, extracted binary SHA-256, and staged `--version` probe).
  - Introduced a two-tier acyclic lock order, 5-state 14-row crash-recoverable publish transaction (`.agent-hud-publish-tx.json` with Windows rename-aside `.agent-hud.old.*.exe`), and write-lock generation-verified `--post-apply` reconciliation for managed skills, Pi package, symlinks, and outdated daemons.
  - Silent in `auto` mode (zero HUD notice clutter); displays a low-priority localized `Notice` in `notify` mode without overriding higher-priority config warnings.
- **Display & Threshold Accuracy Polish**:
  - Changed global `layout.paddingTop` default from `1` to `0` to eliminate the extra blank top line in Antigravity CLI while preserving `Notice` rows under zero top padding.
  - Aligned metric threshold colors (`warn` / `critical`) with the rounded integer percentage displayed on screen (e.g., `89.5%`–`89.9%` displayed as `90%` now immediately renders in critical color).
- **Diagnostics, Security & Reliability Hardening**:
  - Extended read-only `agent-hud doctor` with managed `PATH` status, cached `update` summary, and unverified publish-lock recovery guidance; extended `doctor --fix` with conservative `path.symlink` repair and crash-recovered orphan sweeping.
  - Unified startup-captured `TrustedExecutableIdentity` (`absPath + SameFile + SHA-256`) across both `sync` and `update` background triggers, hardened Windows file-lock release contention, and synced `SECURITY.md`, `SKILL.md`, 5-language locales, and 5-language READMEs.

---

### 简体中文

**Agent HUD v2.1.0** 带来 Linux / macOS / Windows 跨平台受管 `PATH` 自动接入（安装后终端可直接运行 `agent-hud`）、基于官方 GitHub `checksums.txt` 锚定校验的静默后台自动更新，以及 HUD 首行留白与指标阈值变色精度打磨。

#### 核心亮点

- **跨平台受管 `PATH` 自动接入（`agent-hud path`）**：
  - 保持 `<DataDir>/bin/agent-hud[.exe]` 作为唯一权威二进制与锁目录，由统一 Go `PathManager` 为 Linux、macOS 与 Windows 提供可逆的终端直启接入，覆盖 `agent-hud path status|install|uninstall`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard`、`scripts/install.sh` 及新增的 Windows 对称脚本 `scripts/install.ps1`。
  - Linux/macOS 在 `~/.local/bin/agent-hud` 维护受管软链（`~/.local/bin` 已在 `PATH` 中时零改 shell rc；否则按启动文件优先级写入带摘要校验的唯一配对标记块，带并发编辑器保护）；Windows 维护用户级 `HKCU\Environment\Path`（保留 `REG_EXPAND_SZ`、锁外广播 `WM_SETTINGCHANGE`，无需管理员权限）。
  - 全入口支持 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 跳过，严格三态保护第三方文件与用户手改配置，并在 `agent-hud uninstall --apply --purge-binary` 中按冻结代际安全清理（公开 `preservedPaths` 并在 `--resume` 时防误删重装新版本）。
- **静默自动更新与版本检查（`agent-hud update`）**：
  - 新增全局 `update` 配置（`update.mode` 支持 `"auto"|"notify"|"off"` 默认 `"auto"`，`update.checkIntervalHours` 范围 `1..168` 默认 `24`），强化 `config apply --patch-json` 原生整数校验、工作区防放宽与 Fail-Closed 离线门控，渲染热路径保持零同步网络。
  - 版本发现（`releases/latest`）与 `checksums.txt` 严格锚定至 5 个官方 GitHub HTTPS 白名单主机，归档下载支持 `AGENT_HUD_MIRRORS` 镜像回退并强制四重门禁（归档 SHA-256、安全解压、二进制 SHA-256 与暂存 `--version` 探测）。
  - 建立两层无环锁偏序、三端统一的 5 态 14 行可重入发布事务崩溃自愈（`.agent-hud-publish-tx.json` 与 Windows rename-aside `.agent-hud.old.*.exe`）以及写锁内代际校验的保守 `--post-apply` 后置联动。
  - `auto` 模式下 HUD 完全静默零打扰；仅 `notify` 模式且无高优配置告警时展示本地化低优先级更新提示。
- **显示留白与阈值变色精度打磨**：
  - 全局默认 `layout.paddingTop` 由 `1` 调整为 `0`，消除 Antigravity CLI 首行多余空行，同时确保单/双行布局下不裁切 `Notice`。
  - 统一 `context` / `quota` / `memory` 的阈值变色与界面四舍五入百分比口径（如 `89.5%`–`89.9%` 显示为 `90%` 时即刻切换 Critical 警示色）。
- **诊断、安全与跨平台稳定性加固**：
  - 只读 `agent-hud doctor` 新增受管 `PATH`、缓存更新摘要及异常发布锁人工恢复指引；`doctor --fix` 新增保守 `path.symlink` 修复与发布事务/孤儿文件自愈。
  - 统一 `sync` 与 `update` 后台触发器的可信可执行文件身份重验（`absPath + SameFile + SHA-256`），加固 Windows 并发锁释放瞬态重试，并同步更新 `SECURITY.md`、`SKILL.md`、5 语本地化词典与 5 语 README。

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

# Linux / macOS standalone binary (auto PATH + fail-closed SHA-256 / 独立安装脚本)
AGENT_HUD_VERSION=2.1.0 ./scripts/install.sh
```

```powershell
# Windows standalone binary (auto User PATH + fail-closed SHA-256 / Windows 独立安装脚本)
$env:AGENT_HUD_VERSION = "2.1.0"; .\scripts\install.ps1
```

**Full Changelog**: [v2.0.2...v2.1.0](https://github.com/FlameMida/agent-hud/compare/v2.0.2...v2.1.0)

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
