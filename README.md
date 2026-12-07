# agent-hud

Zero-dependency static Go (`CGO_ENABLED=0`) modular HUD statusline engine and terminal configurator for **Claude Code**, **Antigravity CLI (`agy`)**, **Pi**, and **Codex CLI**, architected with DDD Hexagonal Ports & Adapters (`cmd/agent-hud -> internal/adapter -> internal/app -> internal/port -> internal/domain`).

## Highlights

- **4-Host Unified Engine**: Normalizes opposite quota semantics (`used_percentage` vs `remaining_fraction`), terminal width budgets, and render transports across **Claude Code** / **Antigravity CLI** (ANSI subprocess), **Pi** (companion IPC daemon), and **Codex CLI** (stdio MCP `UiTree` JSON provider), exiting `0` on `render` even on malformed input or probe timeout.
- **Interactive Guided Setup & Full-Screen Config Studio**:
  - `agent-hud setup` (`agent-hud config --wizard`): 5-step `Huh v2` guided onboarding wizard with live HUD preview, live 5-language switching, and safe 4-host detection & wiring (explicit confirmation before replacing any third-party `statusLine`/`status_line_provider`).
  - `agent-hud config [--project]`: Full-screen `Bubble Tea v2 + Lip Gloss v2` Config Studio with top full-width dual-width live preview (Wide 120 + Narrow 80 + 4-host switcher + Codex `UiTree` JSON + optional `[a]` live load animation), 7-section full Schema editing, single-use module composer (`layout.rows` & `layout.narrow.rows`), and SHA-256 optimistic-lock comment-preserving saves.
- **Session Overflow Inspector (`agent-hud inspect` / `-p`)**: Single-key-quit (`q`/`Esc`/`Enter`) detail popup showing unclipped active/completed tool targets, task lists, subagent states, deduped quota snapshots (with staleness indicators), spend ledger totals, and live workspace probes, with `0–5` filters, `←/→` session switching, 1s auto-polling, and `--json` / `--plain` / `--sessions` output.
- **18 Pluggable Modules & 4 Built-in Presets**: `full` (3-row layered overview), `compact`, `minimal`, `zen`, with 2D left/right alignment (`layout.rows`), `<100`-col narrow adaptation, empty-row collapsing, and lazy collector pre-pruning.
- **Orthogonal Metric Display (`valueFormat × barStyle`)**: Combine `percent` / `fraction` (`100k/1M`) / `both` / `none` with `none` / `bar` (`█░`) / `blocks` (`▰▱`) or `ascii` (`#-`), globally or per module (`context`, `quota`, `cache`, `memory`).
- **Lossless JSONC Config & Security Guard**: Comment-preserving CST edits via `hujson`, exclusive file lock + SHA-256 optimistic lock, automatic `.undo.jsonc` backup before every write, JSON Schema (`schemas/config.schema.json`), and strict blocking of workspace `.agent-hud.jsonc` `customSegments` commands (`ADR-0003`).
- **5-Language i18n & East Asian Width**: Complete embedded `en`, `zh-CN`, `zh-TW`, `ja`, `ko` catalogs across HUD, Config Studio, Setup Wizard, and Inspector + `~/.config/agent-hud/locales/*.json` overrides, decoupled `locale` / `hudLocale`, and `rivo/uniseg` grapheme-width alignment.
- **Safe Transactional Host Wiring**: Protects third-party `statusLine` / `status_line_provider` configs (exit code `3` without `--replace`), preserves symlinks, JSON/TOML comments, and `0600` permissions, and restores backups on `unwire`.

## Quick Start

### Native Plugin Installation

```sh
# Claude Code
/plugin install agent-hud --marketplace maverick/agent-hud

# Antigravity CLI (agy)
agy plugin install https://github.com/maverick/agent-hud

# Pi Coding Agent
pi install npm:agent-hud

# Codex CLI
codex plugin marketplace add https://github.com/maverick/agent-hud
codex plugin add agent-hud@agent-hud
```

### Standalone / Interactive Setup

```sh
# 1. Bootstrap or build the static binary into ~/.local/share/agent-hud/bin/agent-hud
./scripts/install.sh

# 2. Run the 5-step guided setup wizard (or launch full-screen Config Studio)
agent-hud setup
agent-hud config

# 3. Inspect full unclipped session details (short flag -p)
agent-hud inspect
agent-hud -p --json

# 4. Preview layouts offline
agent-hud preview --preset full --width 120
agent-hud preview --host codex --format uitree

# 5. Wire hosts or run diagnostics
agent-hud wire --host claude
agent-hud wire --host codex
agent-hud doctor
```

## CLI Reference

- `agent-hud setup` — 5-step interactive guided setup wizard (TTY)
- `agent-hud config [--project] [--wizard]` — full-screen TUI Config Studio (first run without global `config.jsonc` auto-guides into setup)
- `agent-hud config <get [path] | set path=val... | unset path... | undo | reset | schema> [--project]` — non-interactive lossless JSONC management
- `agent-hud inspect [--host <h>] [--session <id>] [--sessions] [--json] [--plain]` (alias: `agent-hud -p [...]`) — overflow detail inspector popup & structured output
- `agent-hud render --host <claude|agy|pi|codex> [--width <cols>] [--config <path>] [--locale <tag>] [--format <ansi|uitree>]`
- `agent-hud preview [--host <claude|agy|pi|codex>] [--width <cols>] [--preset <full|compact|minimal|zen>] [--locale <tag>] [--hud-locale <tag>] [--icons <unicode|nerd|ascii>] [--format <ansi|uitree>]`
- `agent-hud wire --host <claude|agy|pi|codex> [--package-dir <path>] [--replace]`
- `agent-hud unwire --host <claude|agy|pi|codex>`
- `agent-hud doctor [--host <claude|agy|pi|codex|all>] [--json]`
- `agent-hud daemon [--socket <path>] [--idle-timeout 15s]`
- `agent-hud mcp`
