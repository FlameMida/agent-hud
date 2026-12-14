<p align="right">
  <strong>English</strong> · <a href="./README.zh-CN.md">简体中文</a> · <a href="./README.zh-TW.md">繁體中文</a> · <a href="./README.ja.md">日本語</a> · <a href="./README.ko.md">한국어</a>
</p>

<p align="center">
  <img src="./assets/readme/en/hero.svg" width="100%" alt="agent-hud — One modular statusline engine and TUI studio for Claude Code, Antigravity CLI, Pi, and Codex CLI.">
</p>

**`agent-hud`** gives every terminal AI coding agent you use the same fast, modular, customizable HUD statusline—powered by a **single zero-dependency static Go binary** (`~7.4 MB`, `CGO_ENABLED=0`, 6 platforms) with **zero network calls** and **zero extra LLM tokens**.

Instead of maintaining separate statusline scripts for **Claude Code**, **Antigravity CLI (`agy`)**, **Pi**, and **Codex CLI**, configure once via the interactive TUI (`agent-hud config`) or comment-preserving JSONC (`~/.config/agent-hud/config.jsonc`) and enjoy consistent layout, orthogonal metric bars, cross-host quota/cost sharing, and 5 built-in languages everywhere.

---

<p align="center">
  <img src="./assets/readme/en/section-01.svg" width="100%" alt="01 — Live Launch Showcase (full preset) across the four launch agents, Config Studio, and Session Inspector.">
</p>

All captures below are real launches of `agent-hud` running the default **`full`** preset inside iTerm2 across every supported Agent CLI.

### Claude Code

<p align="center">
  <img src="./assets/readme/screenshots/en/claude-full.png" width="100%" alt="Claude Code live launch with agent-hud full preset showing model, context bar, project link, git status, duration, and session/daily cost.">
</p>

Subprocess ANSI pipeline (`stdin -> stdout`) displaying active model, context utilization bar + token fraction, clickable project link, read-only Git status, and right-aligned duration + offline daily spend ledger.

### Antigravity CLI (`agy`)

<p align="center">
  <img src="./assets/readme/screenshots/en/agy-full.png" width="100%" alt="Antigravity CLI live launch with agent-hud full preset showing mode, model, context bar, and paired Gemini 5h/7d and 3P 5h/7d quota groups.">
</p>

Automatically normalizes Agy's remaining-fraction quotas into clean family pairs—**`Gemini 5h / 7d`** grouped side by side and **`3P 5h / 7d`** grouped side by side—with live reset countdowns and zero duplicate effort tags.

### Pi Coding Agent

<p align="center">
  <img src="./assets/readme/screenshots/en/pi-full.png" width="100%" alt="Pi Coding Agent live launch with agent-hud full preset connected through the thin TypeScript extension and local companion socket daemon.">
</p>

Thin zero-dependency TypeScript bridge communicating asynchronously over a session-scoped companion socket daemon (auto-starts with Pi, auto-exits when the terminal closes) with strict width clamping.

### Codex CLI (`v0.174+`)

<p align="center">
  <img src="./assets/readme/screenshots/en/codex-full.png" width="100%" alt="Codex CLI v0.174+ live launch with agent-hud full preset rendered as a multi-line native MCP UiTree with zero refresh tokens.">
</p>

Built-in `agent-hud mcp` stdio provider serving version-gated multi-line **Codex `UiTree` JSON** (`resources/read` bypassing the LLM for zero refresh tokens) with crisp `gap: 1` spacing and native semantic theme colors.

### Interactive Config Studio (`agent-hud config`) & Session Inspector (`agent-hud -p`)

<details open>
<summary><strong>Config Studio — Dual-Width Live Preview (Wide 120 + Narrow 80) & 5-Language Live Switching</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/en/studio-tui.png" width="100%" alt="agent-hud Config Studio TUI showing Wide 120 and Narrow 80 live HUD previews, 7-section editor, 5 language selectors, and pinned bottom shortcuts.">
</p>
</details>

<details>
<summary><strong>Session Inspector (<code>agent-hud -p</code>) — Cross-Host Sessions, Deduped Quotas & System Memory</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/en/inspect-popup.png" width="100%" alt="agent-hud Session Inspector popup displaying active host sessions, deduped provider and Agy quota snapshots, spend ledger, and readable GB system memory.">
</p>
</details>

---

<p align="center">
  <img src="./assets/readme/en/section-02.svg" width="100%" alt="02 — Installation by Agent CLI with native plugin channels and standalone fallback.">
</p>

Every supported agent can be installed through its **native plugin/package channel** (where one exists) or wired safely via the standalone Go binary. Beyond Claude Code, Agy, Pi, and Codex, the same binary now also serves **Kimi Code, Qwen Code, Cursor CLI, Grok Build, and GitHub Copilot CLI**. Third-party `statusLine` / `status_line_provider` configs are **never overwritten silently**—`agent-hud` backs them up automatically before replacing and restores them cleanly on `unwire`.

### 1. Claude Code

```sh
# Option A: Native Claude Code plugin (recommended)
/plugin install agent-hud --marketplace FlameMida/agent-hud

# Option B: Standalone binary + safe wiring
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host claude
```

> If a third-party `statusLine` already exists in `~/.claude/settings.json`, `wire` exits with code `3` to protect it. Pass `--replace` (or run `agent-hud setup`) to back it up and switch cleanly.

### 2. Antigravity CLI (`agy`)

```sh
# Option A: Native Agy plugin (recommended)
agy plugin install https://github.com/FlameMida/agent-hud

# Option B: Standalone binary + safe wiring
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host agy
```

### 3. Pi Coding Agent

```sh
# Option A: Native Pi package (recommended)
pi install npm:agent-hud
# Or install directly from GitHub:
pi install git:github.com/FlameMida/agent-hud

# Option B: Wire a local checkout into ~/.pi/agent/settings.json
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host pi --package-dir "$(pwd)"
```

### 4. Codex CLI (`v0.174+`)

```sh
# Option A: Native Codex plugin marketplace (recommended)
codex plugin marketplace add https://github.com/FlameMida/agent-hud
codex plugin add agent-hud@agent-hud

# Option B: Standalone binary + safe ~/.codex/config.toml wiring
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host codex
```

> `wire --host codex` validates `~/.codex/config.toml` before and after editing, enables `features.tui_extensions_statusline`, registers `[mcp_servers.agent-hud]`, and preserves comments and formatting.

### 5. Kimi Code (`kimi`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host kimi
```

> `wire --host kimi` writes `[status_line] command = "<binary> render --host kimi"` into `~/.kimi-code/tui.toml` (or `$KIMI_CODE_HOME/tui.toml`) with the same comment-preserving TOML editor as Codex, and never touches sibling keys such as `items`.
>
> Kimi Code renders **only the first line** of the status command's output, so multi-row presets (`full`, `compact`) show just their top row there. Use `minimal`/`zen`, or a Kimi-specific override (`agent-hud config set hostOverrides.kimi.preset=minimal`) to keep the layout single-row.

### 6. Qwen Code (`qwen`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host qwen
```

> `wire --host qwen` sets `ui.statusLine` in `~/.qwen/settings.json` (or `$QWEN_HOME/settings.json`) with `respectUserColors: true` so the HUD's ANSI colors are never dimmed — the key the classic Qwen Code CLI (0.x) reads. The next-generation CLI (`@qwen-code/cli` 1.0) reads the top-level `statusLine` instead: a settings file that already holds one is managed there, and a file that holds both is refused with an explanation rather than guessed at.

### 7. Cursor CLI (`cursor`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host cursor
```

> `wire --host cursor` sets `statusLine` in `$XDG_CONFIG_HOME/cursor/cli-config.json` (fallback `~/.cursor/cli-config.json`, or `$CURSOR_CONFIG_DIR`). Cursor spawns the command without a shell, so `wire` stores the absolute binary path; the HUD honors the payload's `render_width_chars` when present.

### 8. Grok Build (`grok`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host grok
```

> `wire --host grok` sets `[ui.status_line] type = "command"` and `command = "<binary> render --host grok"` in `~/.grok/config.toml` (or `$GROK_HOME/config.toml`). Grok drops the status row when a command prints nothing, so `render --host grok` always emits at least one line, including for an empty or malformed payload.

### 9. GitHub Copilot CLI (`copilot`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host copilot
```

> `wire --host copilot` sets `statusLine` in `~/.copilot/settings.json` (or `$COPILOT_HOME/settings.json`). The file may contain comments and trailing commas (JSONC); `wire`/`unwire` edit it losslessly and keep every comment that does not belong to agent-hud's own key.

All five hosts share the same protection as the built-in ones: a third-party `statusLine`/`status_line` command makes `wire` exit with code `3`; `--replace` backs the previous document up byte-for-byte and `unwire` restores it exactly.

### First-Time Guided Setup & Diagnostics

Run the interactive TUI commands directly in your **terminal shell** (no leading `/`):

```sh
# Launch the 5-step interactive Setup Wizard (detects installed hosts)
agent-hud setup

# Open the full-screen Config Studio anytime
agent-hud config

# Verify host detection, wiring health, and binary paths
agent-hud doctor

# Safely undo wiring and restore any previous third-party statusline backup
agent-hud unwire --host <claude|agy|pi|codex|kimi|qwen|cursor|grok|copilot>
```

> **Configuring inside an Agent chat?** All hosts share the unified slash command **`/agent-hud`** (e.g., `/agent-hud`, `/agent-hud setup`, `/agent-hud preview 80`, or ask in plain language to change presets/bars/locale). In **Pi**, `/agent-hud footer|below|above|off|status|reload` also switches the HUD slot live.

---

<p align="center">
  <img src="./assets/readme/en/section-03.svg" width="100%" alt="03 — Features and hexagonal architecture of agent-hud.">
</p>

<p align="center">
  <img src="./assets/readme/en/architecture.svg" width="100%" alt="Hexagonal architecture diagram showing Agent CLI hosts flowing through Host Normalizers, Lazy Collectors, LayoutIR, and ANSI/UiTree emitters into Interactive TUI and lossless JSONC storage.">
</p>

### Core Capabilities

| Area | What You Get |
| :--- | :--- |
| **Multi-Host Unified Engine** | Normalizes opposite quota semantics (`used_percentage` vs `remaining_fraction`), width budgets, and 3 distinct transports (ANSI subprocess, companion socket daemon, MCP `UiTree`). `render` always exits `0` cleanly even on malformed input or probe timeouts. |
| **18 Pluggable Modules & 4 Presets** | `status`, `model`, `context`, `project`, `git`, `duration`, `cost`, `quota`, `cache`, `tokens`, `speed`, `tools`, `agents`, `tasks`, `mcp`, `environment`, `session`, `memory` + global `customSegments`. Built-in presets: `full` (3-row), `compact` (2-row), `minimal` (1-row), `zen`, with automatic `<100`-col narrow degradation and empty-row collapsing. |
| **Orthogonal Metric Display** | Independently combine `valueFormat` (`percent` · `fraction` like `100k/1M` · `both` · `none`) × `barStyle` (`bar` `█░` · `blocks` `▰▱` · `squares` `■` · `none`), globally or per module (`context`, `quota`, `cache`, `memory`). |
| **Interactive TUI Suite** | `agent-hud setup` (5-step Huh v2 wizard), `agent-hud config` (Bubble Tea v2 Config Studio with Wide 120 + Narrow 80 + every host + UiTree live preview and `[a]` load animation), and `agent-hud -p` (single-key-quit Session Inspector with 1s auto-polling and `--json`/`--plain` output). |
| **Lossless JSONC & Security** | Comment-preserving CST editing via `hujson`, exclusive lock + SHA-256 optimistic concurrency check, automatic `.undo.jsonc` rollback before every write, IDE-ready JSON Schema (`schemas/config.schema.json`), and strict blocking of executable `customSegments` inside project-level `.agent-hud.jsonc`. |
| **5-Language i18n & CJK Width** | Embedded `en`, `zh-CN`, `zh-TW`, `ja`, `ko` catalogs across HUD, Studio, Wizard, and Inspector; decoupled `locale` vs `hudLocale`; custom overrides via `~/.config/agent-hud/locales/*.json`; accurate Unicode East Asian grapheme width via `rivo/uniseg`. |
| **Zero-Dependency Performance** | Pure static Go 1.27 (`CGO_ENABLED=0`, ~7.1–7.9 MB across 6 platforms), `encoding/json/v2` + `jsontext` streaming transcript & `UiTree` hot paths, incremental byte-offset JSONL cursors, read-only lockless Git probes, and zero external runtime or network dependencies. |

### Built-in Presets

<p align="center">
  <img src="./assets/readme/en/presets.svg" width="100%" alt="Built-in preset comparison matrix for full (3 rows), compact (2 rows), minimal (1 row), and zen (1 row) showing exact module row placement and narrow-terminal hiding rules.">
</p>

### CLI Command Reference

| Command | Purpose |
| :--- | :--- |
| `agent-hud setup` | 5-step guided setup wizard with live preview and safe host wiring |
| `agent-hud config [--project] [--wizard]` | Full-screen Config Studio (`get`/`set`/`unset`/`undo`/`reset`/`schema` for scripting) |
| `agent-hud inspect` / `agent-hud -p` | Full unclipped session inspector popup (`--sessions`, `--json`, `--plain`) |
| `agent-hud preview [--host <h>] [--width <n>]` | Offline preview for any host, width, preset, locale, or `--format uitree` |
| `agent-hud wire / unwire --host <h>` | Transactional host integration with automatic backup and restore |
| `agent-hud doctor [--host all] [--json]` | Diagnose installed hosts, wiring state, binary paths, and config validity |
| `agent-hud render --host <h>` | Hot-path statusline renderer invoked by Claude Code / Agy |
| `agent-hud daemon` / `agent-hud mcp` | Companion socket daemon (Pi) and stdio MCP `UiTree` server (Codex) |

---

<p align="center">
  <img src="./assets/readme/en/section-04.svg" width="100%" alt="04 — Acknowledgements and reference projects that inspired agent-hud.">
</p>

`agent-hud` was designed with deep appreciation for the open-source statusline projects and Go libraries below:

- **[jarrodwatts/claude-hud](https://github.com/jarrodwatts/claude-hud)** — Primary design benchmark for layered 3-row HUD ergonomics, incremental transcript telemetry, and offline daily cost ledger concepts.
- **[linbo0518/antigravity-hud](https://github.com/linbo0518/antigravity-hud)** & **[ifelseboyxx/agy-hud](https://github.com/ifelseboyxx/agy-hud)** — Essential reference for Antigravity CLI (`agy`) quota semantics (`remaining_fraction`), reset countdowns, and multi-bucket display.
- **Pi & Codex Statusline Ecosystems** — Inspired by `pi-shannon-statusline` and `@earendil-works/pi-coding-agent` / `@mariozechner/pi-coding-agent` extension conventions, as well as OpenAI Codex CLI's native MCP `UiTree` statusline protocol.
- **Go & TUI Foundations** — Built with [Charm Bracelet (`bubbletea`, `lipgloss`, `bubbles`, `huh` v2)](https://charm.sh/), [tailscale/hujson](https://github.com/tailscale/hujson), [BurntSushi/toml](https://github.com/BurntSushi/toml), [rivo/uniseg](https://github.com/rivo/uniseg), and [Microsoft/go-winio](https://github.com/Microsoft/go-winio).

---

<p align="center">
  <img src="./assets/readme/en/section-05.svg" width="100%" alt="05 — Contributing and feedback guide for agent-hud.">
</p>

Bug reports, feature ideas, translations, and new Agent CLI host adapters are warmly welcome.

### Reporting Issues & Feedback

- **Bug Reports**: Please open a GitHub Issue including your OS, terminal emulator, Agent CLI version, and the sanitized output of `agent-hud doctor --json`.
- **Feature Requests & New Hosts**: Describe the target Agent CLI's statusline transport (subprocess, extension IPC, or MCP) and sample payload schema so we can design a clean `HostNormalizer` adapter.

### Local Development & Pull Requests

Requires **Go 1.27+**. All tests, architecture boundary checks, and cross-platform builds run with `CGO_ENABLED=0`:

```sh
# 1. Run the full test suite with race detector (includes AST hexagonal boundary guard)
CGO_ENABLED=0 go test -race ./...

# 2. Run static analysis
CGO_ENABLED=0 go vet ./...

# 3. Verify 6-platform static release builds (darwin/linux/windows × arm64/amd64)
make build-all

# 4. Run hot-path JSON/UiTree micro-benchmarks
CGO_ENABLED=0 go test -cpu=1 -run=^$ -bench=. -benchmem -count=5 \
  ./internal/adapter/outbound/collector/transcript \
  ./internal/adapter/outbound/emitter/uitree
```

**Architecture Guidelines**:
- Maintain strict unidirectional hexagonal dependencies (`cmd -> adapter -> app -> port -> domain`); `domain`, `port`, and `app` must never import `adapter` or `charm.land/*` (enforced by `TestASTArchitectureBoundaries`).
- Avoid package-level `init()` functions in `internal/`; wire dependencies explicitly via constructors.
- Keep `render` strictly network-free and resilient (exit `0` with graceful fallback on malformed stdin or timeouts).
- Adding a language? Add a new catalog under `internal/adapter/outbound/i18n/locales/` (or test locally in `~/.config/agent-hud/locales/<tag>.json`).

---

<p align="center">
  Licensed under the <a href="./LICENSE"><strong>GNU General Public License v3.0 (GPLv3)</strong></a>.
</p>
