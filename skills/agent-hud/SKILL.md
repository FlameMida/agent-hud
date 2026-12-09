---
name: agent-hud
description: >-
  Configure, preview, wire, unwire, and diagnose the multi-host agent-hud
  statusline for Claude Code, Antigravity CLI (agy), Pi, Codex CLI, Kimi Code,
  Qwen Code, Cursor CLI, Grok Build, and GitHub Copilot CLI. Use
  when the user invokes /agent-hud or asks to set up, customize, switch presets,
  change metric bar styles, switch languages, or troubleshoot agent-hud.
license: GPL-3.0-only
---

# agent-hud Configuration & Diagnostics (`/agent-hud`)

Manage the **agent-hud** Go single-binary statusline across **Claude Code**, **Antigravity CLI (`agy`)**, **Pi**, **Codex CLI**, **Kimi Code**, **Qwen Code**, **Cursor CLI**, **Grok Build**, and **GitHub Copilot CLI**.

## Deterministic CLI Commands

Always invoke the deterministic `agent-hud` binary (installed at `${XDG_DATA_HOME:-~/.local/share}/agent-hud/bin/agent-hud` via `scripts/ensure-binary.sh`). Never hand-edit `config.jsonc`, host `settings.json`, or `~/.codex/config.toml` with ad-hoc `sed`/`jq`.

| Command | Purpose |
| --- | --- |
| `agent-hud setup` (`agent-hud config --wizard`) | Interactive 5-step `Huh v2` guided setup wizard with live HUD preview, live 5-language switching, and optional safe multi-host detection & wiring (requires TTY; prompts confirmation before replacing third-party `statusLine`/`status_line_provider`) |
| `agent-hud config [--project]` | Full-screen Bubble Tea v2 Config Studio with top dual-width live preview (Wide 120 + Narrow 80 + every host + Codex `UiTree JSON`), 7-section full Schema editing, single-use module composer, and SHA-256 optimistic-lock comment-preserving saves (`--project` locks `customSegments` per ADR-0003; first run with no global `config.jsonc` auto-guides into setup wizard) |
| `agent-hud inspect` / `agent-hud -p` `[--host <h>] [--session <id>] [--sessions] [--json] [--plain]` | Single-key-quit (`q`/`Esc`/`Enter`) overflow detail popup with `0–5` section filters, `←/→` session switching, 1s auto-polling, narrow-skipped local probe supplement, and non-TTY/`--json`/`--plain` structured output |
| `agent-hud doctor [--host claude\|agy\|pi\|codex\|kimi\|qwen\|cursor\|grok\|copilot\|all] [--json]` | Inspect binary version, host detection & wiring across every supported host (including Codex `features.tui_extensions_statusline` & MCP enabled check), read-only companion daemon status (never spawns daemon), `config.jsonc` validity, workspace security warnings, and per-host smoke render (skipped from session snapshots) |
| `agent-hud preview [--host claude\|agy\|pi\|codex\|kimi\|qwen\|cursor\|grok\|copilot] [--format ansi\|uitree] [--preset full\|compact\|minimal\|zen] [--width 120\|80] [--locale en\|zh-CN\|zh-TW\|ja\|ko] [--icons unicode\|nerd\|ascii]` | Render an offline preview without writing files (`--format uitree` inspects Codex UiTree JSON) |
| `agent-hud config get [dot.path]` | Read effective merged configuration |
| `agent-hud config set [--project] key=val ...` | Validate and losslessly edit JSONC while preserving comments and creating an undo backup |
| `agent-hud config unset [--project] key ...` | Remove overrides while preserving comments |
| `agent-hud config undo [--project]` | Restore the exact file from the last pre-edit backup |
| `agent-hud config reset [--project]` | Back up and reset to default template |
| `agent-hud config schema` | Emit JSON Schema for IDE auto-completion |
| `agent-hud wire --host <claude\|agy\|pi\|codex> [--package-dir <path>] [--replace]` | Safely wire stable native binary into Claude/Agy `settings.json`, Pi `settings.json` `packages`, or Codex `${CODEX_HOME:-~/.codex}/config.toml` (preserving comments and setting `[mcp_servers.agent-hud]`, `[features] tui_extensions_statusline = true`, and `[tui] status_line_provider`; exit code `3` protects foreign providers unless `--replace` is confirmed) |
| `agent-hud unwire --host <claude\|agy\|pi\|codex>` | Remove `agent-hud` or restore any previously backed-up third-party `statusLine` / `status_line_provider` while preserving user comments and unrelated entries |
| `agent-hud daemon [--socket <path>] [--idle-timeout 15s]` | On-demand single-user companion IPC daemon (auto-spawned by Pi extension; exits automatically after all sessions disconnect and idle timeout elapses) |
| `agent-hud mcp` | Stdio NDJSON JSON-RPC 2.0 MCP statusline provider for Codex CLI (`tools/list` single discovery entrypoint `ui://agent-hud/footer`, zero refresh tokens, sub-second render budget) |

## Pi-Specific Integration

- **Install natively**: `pi install npm:agent-hud` or `pi install git:github.com/FlameMida/agent-hud` (or `agent-hud wire --host pi --package-dir <path>` for a local checkout).
- **Live Surface Switching in Pi**: Run `/agent-hud footer` (default, replaces built-in footer), `/agent-hud below` (`belowEditor` widget), `/agent-hud above` (`aboveEditor` widget), `/agent-hud off` (restores built-in footer and disconnects daemon), `/agent-hud status`, or `/agent-hud reload`.

## Codex-Specific Integration

- **Install natively via Codex plugin marketplace**: `codex plugin marketplace add <repo-path-or-url>` followed by `codex plugin add agent-hud@agent-hud` (uses `.codex-plugin/plugin.json` and `.mcp.codex.json`).
- **One-click wire & enable**: Run `agent-hud wire --host codex` to register `[mcp_servers.agent-hud]` with the absolute stable binary path, enable `[features] tui_extensions_statusline = true`, and select `[tui] status_line_provider = { server = "agent-hud", tool = "statusline" }` in `${CODEX_HOME:-~/.codex}/config.toml` without disturbing comments or formatting.
- **Restart & Picker**: Restart Codex TUI; you can also switch or restart the provider anytime via Codex `/statusline` -> **Choose a status line provider** -> **Agent HUD**.

## Standard Workflow

1. **Bootstrap & Diagnose**: Ensure the native binary is present via `scripts/ensure-binary.sh`, then run `agent-hud doctor`.
2. **Wire Safely**: Never pass `--replace` without first informing the user if `agent-hud wire` exits with code `3` (foreign statusLine/provider detected) and getting confirmation. For Pi, `wire --host pi` preserves all existing packages; for Codex, `wire --host codex` preserves all TOML comments and unrelated tables; for Kimi (`~/.kimi-code/tui.toml`), Qwen (`~/.qwen/settings.json`), Cursor (`~/.cursor/cli-config.json`), Grok (`~/.grok/config.toml`), and Copilot (`~/.copilot/settings.json`, JSONC), `wire` edits only agent-hud's own status-line key, validates the document before writing, and keeps every other setting and comment.
3. **Customize Losslessly**: Map user requests (presets, orthogonal `metrics.default.valueFormat` × `metrics.default.barStyle`, `theme.colors.*`, `locale` vs `hudLocale`, `layout.narrow.*`, `hostOverrides.<host>.*`) to `agent-hud config set ...`.
4. **Security Boundary**: Workspace `.agent-hud.jsonc` (`--project`) strictly blocks `customSegments` executable commands; define custom commands only in global `config.jsonc`.
5. **Verify**: Run `agent-hud preview --host <claude|agy|pi|codex|kimi|qwen|cursor|grok|copilot> --width 120` and `--width 80` (or `--format uitree` for Codex JSON) to confirm the updated layout.
