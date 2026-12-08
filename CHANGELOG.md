# Changelog

All notable changes to **Agent HUD** are documented in this file.

This project adheres to [Semantic Versioning](https://semver.org/) and [Conventional Commits](https://www.conventionalcommits.org/).

## [Unreleased]

## [v1.0.0] - 2026-12-08

First stable release of **Agent HUD** — a single zero-dependency static Go binary providing one unified, modular statusline engine and interactive TUI studio across **Claude Code**, **Antigravity CLI (`agy`)**, **Pi**, and **Codex CLI (`v0.174+`)**.

### Highlights

- **Unified 4-Host Statusline Engine**:
  - **Claude Code & Antigravity CLI (`agy`)**: Fast ANSI subprocess rendering (`stdin -> stdout`) with normalized quota semantics (`used_percentage` and `remaining_fraction`), grouped Agy `Gemini 5h / 7d` and `3P 5h / 7d` buckets, and reset countdowns.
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

### Quick Install

```bash
# Claude Code (native plugin)
/plugin install agent-hud --marketplace FlameMida/agent-hud

# Antigravity CLI (native plugin)
agy plugin install https://github.com/FlameMida/agent-hud

# Pi Coding Agent (native package)
pi install npm:agent-hud

# Codex CLI (native plugin marketplace)
codex plugin marketplace add https://github.com/FlameMida/agent-hud
codex plugin add agent-hud@agent-hud

# Or install the standalone binary (fail-closed SHA-256 verified)
AGENT_HUD_VERSION=1.0.0 ./scripts/install.sh
```

**Full Changelog**: [v1.0.0](https://github.com/FlameMida/agent-hud/commits/v1.0.0)
