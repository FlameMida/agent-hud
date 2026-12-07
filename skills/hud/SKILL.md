---
name: hud
description: >-
  Configure, preview, wire, unwire, and diagnose the multi-host agent-hud
  statusline for Claude Code and Antigravity CLI (agy). Use when the user
  invokes /hud or asks to set up, customize, switch presets, change metric bar
  styles, switch languages, or troubleshoot agent-hud.
license: MIT
---

# agent-hud Configuration & Diagnostics (`/hud`)

Manage the **agent-hud** Go single-binary statusline across **Claude Code** and **Antigravity CLI (`agy`)**.

## Deterministic CLI Commands

Always invoke the deterministic `agent-hud` binary (installed at `${XDG_DATA_HOME:-~/.local/share}/agent-hud/bin/agent-hud` via `scripts/ensure-binary.sh`). Never hand-edit `config.jsonc` or host `settings.json` with ad-hoc `sed`/`jq`.

| Command | Purpose |
| --- | --- |
| `agent-hud doctor [--host claude\|agy\|all] [--json]` | Inspect binary version, host `statusLine` wiring, `config.jsonc` validity, workspace security warnings, and smoke render |
| `agent-hud preview [--preset full\|compact\|minimal\|zen] [--width 120\|80] [--locale en\|zh-CN\|zh-TW\|ja\|ko] [--icons unicode\|nerd\|ascii]` | Render an offline preview without writing files |
| `agent-hud config get [dot.path]` | Read effective merged configuration |
| `agent-hud config set [--project] key=val ...` | Validate and losslessly edit JSONC while preserving comments and creating an undo backup |
| `agent-hud config unset [--project] key ...` | Remove overrides while preserving comments |
| `agent-hud config undo [--project]` | Restore the exact file from the last pre-edit backup |
| `agent-hud config reset [--project]` | Back up and reset to default template |
| `agent-hud config schema` | Emit JSON Schema for IDE auto-completion |
| `agent-hud wire --host <claude\|agy> [--replace]` | Safely wire stable native binary into host `settings.json` (exit code `3` protects foreign statusLine unless `--replace` is confirmed) |
| `agent-hud unwire --host <claude\|agy>` | Remove `agent-hud` or restore any previously backed-up third-party `statusLine` |

## Standard Workflow

1. **Bootstrap & Diagnose**: Ensure the native binary is present via `scripts/ensure-binary.sh`, then run `agent-hud doctor`.
2. **Wire Safely**: Never pass `--replace` without first informing the user if `agent-hud wire` exits with code `3` (foreign statusLine detected) and getting confirmation.
3. **Customize Losslessly**: Map user requests (presets, orthogonal `metrics.default.valueFormat` × `metrics.default.barStyle`, `theme.colors.*`, `locale` vs `hudLocale`, `layout.narrow.*`) to `agent-hud config set ...`.
4. **Security Boundary**: Workspace `.agent-hud.jsonc` (`--project`) strictly blocks `customSegments` executable commands; define custom commands only in global `config.jsonc`.
5. **Verify**: Run `agent-hud preview --width 120` and `agent-hud preview --width 80` to confirm the updated layout.
