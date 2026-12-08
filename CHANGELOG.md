# Changelog / 更新日志

All notable changes to **Agent HUD** are documented in this file. / 本文档记录 **Agent HUD** 的所有重要版本变更。

This project adheres to [Semantic Versioning](https://semver.org/) and [Conventional Commits](https://www.conventionalcommits.org/).

## [Unreleased]

### English

#### Added

- **Five new statusline hosts** wired through the same safe `wire`/`unwire` pipeline as the built-in ones (third-party status lines are never overwritten silently; exit code `3` without `--replace`, byte-exact backup and restore with it):
  - **Kimi Code (`kimi`)** — `[status_line]` in `~/.kimi-code/tui.toml` (or `$KIMI_CODE_HOME`), comment-preserving TOML editing that leaves sibling keys such as `items` untouched.
  - **Qwen Code (`qwen`)** — `ui.statusLine` in `~/.qwen/settings.json` (or `$QWEN_HOME`) with `respectUserColors: true`.
  - **Cursor CLI (`cursor`)** — `statusLine` in `$XDG_CONFIG_HOME/cursor`/`~/.cursor/cli-config.json` (or `$CURSOR_CONFIG_DIR`); honours the payload's `render_width_chars`.
  - **Grok Build (`grok`)** — `[ui.status_line]` in `~/.grok/config.toml` (or `$GROK_HOME`); always emits at least one line because Grok hides an empty status row.
  - **GitHub Copilot CLI (`copilot`)** — `statusLine` in `~/.copilot/settings.json` (or `$COPILOT_HOME`), edited losslessly as JSONC so comments and trailing commas survive.
- `wire --host kimi` prints a localised hint on stderr that Kimi Code renders only the first stdout line, together with the `hostOverrides.kimi.preset=minimal` command that keeps the layout single-row.
- All five hosts work in `render`, `preview`, `doctor` (per-host smoke render), `setup`, `config` host overrides, and the Session Inspector; `--host` flags and error messages list every host.
- Added a comment-preserving JSONC document editor used by the Copilot wiring; it never mutates the caller's input buffer.
- Added tolerant payload decoding for the new hosts: a single number the payload struct cannot represent (a float where an int was documented, an `int64`/`float64` overflow such as `1e400`) now degrades to a missing field instead of blanking the whole status line, while malformed JSON still fails loudly in tests.
- Context ratios reported by the new hosts are sanitised (negative limits/usage dropped, usage capped at the window size), non-finite or negative costs are ignored, and unknown third-party models routed through Kimi Code or Qwen Code are no longer attributed to Moonshot/Alibaba (which would mis-scope cross-host quota snapshots).

#### Fixed

- Settings files that fail to parse are now reported as an error by `doctor`/`inspect` for the new TOML hosts instead of being silently treated as "not wired".
- Unwiring a TOML host removes only agent-hud's own `command`/`type` keys and drops the table header only when it is empty, so user settings placed in the same table are preserved; inline-table forms (`status_line = { command = "..." }`) are edited in place without duplicating keys.
- `unwire` after `wire --replace` restores the third-party status line without discarding unrelated changes made to the settings file in between: the byte-exact backup is replayed only when nothing else changed, otherwise only the status-line entry is transplanted into the current file (comments included).
- `unwire` on a 0-byte settings file is now a no-op instead of failing for the JSON/JSONC hosts.
- An empty `worktree.branch` from Grok Build no longer hides a valid `workspace.branch`.
- The width budget is now capped at 1000 columns for every source, not only Cursor's `render_width_chars`: an exported `COLUMNS=1000000` used to make the emitter pad right-aligned rows to a 1,000,247-byte line on every refresh for Kimi Code, Qwen Code, Grok Build and Copilot CLI.
- `render -host <id>` and `-host=<id>` (single dash), as well as mixed-case host names, now reach the right normalizer. The render fast path used to pre-scan only `--host`, so those spellings built a Claude-only normalizer map and every other host's payload was silently discarded (`model:--`, exit code 0).
- Grok Build's "always emits at least one line" guarantee is now enforced in code: a layout that collapses to zero segments (for example a `[git]`-only row outside a repository) falls back to a model+context row, and finally to a single space, instead of letting Grok remove the status row. Other hosts keep rendering nothing in that case.
- Grok Build reports the WORKING badge on every refresh during a turn: a non-empty `prompt_id` marks the agent as working regardless of whether the trigger was `state` or `refresh_interval`, so the badge no longer disappears for most of a long turn.
- A Claude-shaped `context_window.current_usage` object in a Qwen Code payload no longer fails the whole decode and blanks the HUD; the classic numeric form is still accepted as the last-resort fallback.

### 简体中文

#### 新增

- **新增五个状态栏宿主**，与内置宿主走同一套安全的 `wire`/`unwire` 流程（绝不静默覆盖第三方状态栏；无 `--replace` 时退出码 `3`，带 `--replace` 时按字节备份并原样恢复）：
  - **Kimi Code（`kimi`）** — 写入 `~/.kimi-code/tui.toml`（或 `$KIMI_CODE_HOME`）的 `[status_line]`，注释保留式 TOML 编辑，不触碰 `items` 等同表内的其他键。
  - **Qwen Code（`qwen`）** — 写入 `~/.qwen/settings.json`（或 `$QWEN_HOME`）的 `ui.statusLine`，并设置 `respectUserColors: true`。
  - **Cursor CLI（`cursor`）** — 写入 `$XDG_CONFIG_HOME/cursor`/`~/.cursor/cli-config.json`（或 `$CURSOR_CONFIG_DIR`）的 `statusLine`；优先采用 payload 中的 `render_width_chars`。
  - **Grok Build（`grok`）** — 写入 `~/.grok/config.toml`（或 `$GROK_HOME`）的 `[ui.status_line]`；因 Grok 会隐藏空输出的状态行，`render` 始终至少输出一行。
  - **GitHub Copilot CLI（`copilot`）** — 写入 `~/.copilot/settings.json`（或 `$COPILOT_HOME`）的 `statusLine`，按 JSONC 无损编辑，注释与尾随逗号全部保留。
- `wire --host kimi` 会在 stderr 输出一条本地化提示，说明 Kimi Code 只渲染 stdout 第一行，并给出保持单行布局的 `hostOverrides.kimi.preset=minimal` 命令。
- 五个宿主均可在 `render`、`preview`、`doctor`（逐宿主冒烟渲染）、`setup`、`config` 宿主覆写以及会话详情检查器中使用；所有 `--host` 参数与错误提示均已列出全部宿主。
- 新增注释保留式 JSONC 文档编辑器（供 Copilot 绑定使用），且绝不修改调用方的输入缓冲区。
- 新增宿主的宽容 payload 解码：当某个数值字段无法用目标类型表示（文档写 int 却收到浮点、`int64`/`float64` 溢出如 `1e400`）时，只丢弃该字段而不是让整条状态栏消失；非法 JSON 仍会在测试中明确报错。
- 对新宿主上报的上下文比例做一致性清洗（丢弃负的窗口/用量、用量不超过窗口大小），忽略非有限或负的费用；经 Kimi Code / Qwen Code 接入的未知第三方模型不再被归为 Moonshot/Alibaba（否则会错误划分跨宿主配额快照）。

#### 修复

- 对新增的 TOML 宿主，解析失败的配置文件现在会在 `doctor`/`inspect` 中作为错误报告，而不是被静默当作"未绑定"。
- 解除 TOML 宿主绑定时只删除 agent-hud 自己的 `command`/`type` 键，并仅在表为空时移除表头，从而保留用户放在同一张表里的其他设置；内联表形式（`status_line = { command = "..." }`）会被原地编辑而不产生重复键。
- `wire --replace` 之后的 `unwire` 会在恢复第三方状态栏的同时，保留期间对配置文件所做的无关修改：仅当文件其余部分未变时才按字节回放备份，否则只把状态栏条目（含注释）移植回当前文件。
- 对 0 字节配置文件执行 `unwire` 现在是无操作，而不再对 JSON/JSONC 宿主报错。
- Grok Build 返回空的 `worktree.branch` 时不再覆盖有效的 `workspace.branch`。
- 宽度预算现在对所有来源统一上限为 1000 列，而不再只限 Cursor 的 `render_width_chars`：此前导出的 `COLUMNS=1000000` 会让 emitter 在每次刷新时把右对齐行填充成一条 1,000,247 字节的状态行（Kimi Code、Qwen Code、Grok Build、Copilot CLI 均受影响）。
- `render -host <id>`、`-host=<id>`（单横线）以及大小写混写的宿主名现在都能正确路由到对应 normalizer。此前 render 快速路径只预扫描 `--host`，这些写法会构建出仅含 Claude 的 normalizer 映射，其他宿主的 payload 被静默丢弃（显示 `model:--`，退出码 0）。
- Grok Build 的「始终至少输出一行」承诺现在由代码保证：折叠为零段的布局（例如在非仓库目录下只有 `[git]` 一行）会回退到 model+context 行，再不行则输出单个空格，不再让 Grok 移除状态行；其他宿主在此情况下行为不变（仍不输出）。
- Grok Build 在回合进行中的每次刷新都会显示 WORKING 标记：只要 `prompt_id` 非空即视为工作中，无论是 `state` 还是 `refresh_interval` 触发，标记不会再在长回合的大部分时间里消失。
- Qwen Code payload 中 Claude 形态的 `context_window.current_usage` 对象不再导致整个解码失败、状态栏空白；经典数值形式仍作为兜底被接受。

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
