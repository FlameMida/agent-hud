---
name: agent-hud
description: >-
  Initialize, configure, diagnose, sync, and safely uninstall the multi-host
  agent-hud statusline across Claude Code, Antigravity CLI (agy), Pi, and Codex
  CLI using the deterministic headless --json CLI engine. Use when the user
  invokes /agent-hud (or /agent-hud init|config|doctor|uninstall|sync) or asks
  to set up, customize, troubleshoot, or remove agent-hud.
license: GPL-3.0-only
---

# agent-hud Lifecycle & Configuration (`/agent-hud`)

Manage the **agent-hud** zero-dependency Go single-binary statusline across **Claude Code**, **Antigravity CLI (`agy`)**, **Pi**, and **Codex CLI**.

## Golden Rules

1. **Always use the headless `--json` CLI engine** (`${XDG_DATA_HOME:-~/.local/share}/agent-hud/bin/agent-hud`, or `agent-hud` on `PATH`). Never hand-edit `config.jsonc`, `.agent-hud.jsonc`, host `settings.json`, `hooks.json`, or `~/.codex/config.toml` with `sed`/`jq`.
2. **Use native multi-choice / confirmation prompts** (never ask the user to type raw JSON or guess flags). Stop immediately with zero writes whenever the user cancels.
3. **Never bypass conflict or purge gates silently**:
   - Foreign `statusLine` / `status_line_provider` (exit `3`): show the existing owner and require explicit confirmation before passing `--replace-hosts` (or `--replace`).
   - Configuration conflict (`config_conflict`, exit `1`): re-run `agent-hud config inspect --json`, show the refreshed diff, and require explicit confirmation before re-applying. **Never auto-resubmit.**
   - Destructive Phase B purge: require explicit confirmation before passing `--confirm-purge`.
4. **Always forward `--cwd <workspace>`** on commands that accept it (`init`, `config inspect/apply/preview/undo/reset`, `doctor`, `sync`, `uninstall`) and preserve trailing spaces verbatim. Do **not** pass `--cwd` to `agent-hud config themes --json`.
5. **Never invoke `agent-hud setup` or bare `agent-hud config` inside a non-TTY agent shell** — those are interactive terminal TUIs and exit `2` without a TTY. Guide users who want the full visual **Config Studio** TUI to run `agent-hud config` (or `agent-hud config --project` / `agent-hud setup`) in an external interactive terminal.

## Command Routing (`/agent-hud [subcommand]`)

If the user invokes `/agent-hud` with no subcommand, present a single multi-choice prompt covering `init`, `config`, `doctor`, `uninstall`, and `sync`.

| Subcommand | First Read-Only Step | Mutating / Action Step |
| --- | --- | --- |
| `init` | `agent-hud init --detect --json` | `agent-hud init --apply [--hosts detected\|all\|none\|<h1,h2>] [--replace-hosts <h1,h2>] [--preset ...] [--theme ...] [--no-install-binary] [--no-skill] [--expected-sha256 <sha>] --json` |
| `config` | `agent-hud config inspect --json` (add `--project` for workspace) | `agent-hud config apply [--project] --expected-sha256 <sha> --set k=v ... --unset k ... [--dry-run] --json`, `agent-hud config undo --json`, `agent-hud config reset --json` |
| `doctor` | `agent-hud doctor --host all --json` | `agent-hud doctor --fix --json` (or `--host all`, only after user confirms) |
| `sync` | — | `agent-hud sync --json` (or `--target pricing\|quota`, `--force`, `--offline`) |
| `uninstall` | `agent-hud uninstall --plan --json` | `agent-hud uninstall --apply [--hosts all\|<h1,h2>] [--purge-cache] [--purge-config] [--purge-pi-package] [--purge-binary] [--purge all] [--confirm-purge] [--resume --expected-run-id <runId>] --json` |

### Binary & `PATH` Guidance

If `agent-hud` is missing, instruct the user to install the native binary to `${XDG_DATA_HOME:-~/.local/share}/agent-hud/bin/agent-hud` (Windows: `%LOCALAPPDATA%\agent-hud\data\bin\agent-hud.exe`) or onto `PATH`. When `init --detect --json` or `doctor --json` reports `binary.inPath == false` or `binary.pathShadowed == true`, display the exact shell command from `binary.pathGuidance`.

## Workflow: `/agent-hud init`

1. Run `agent-hud init --detect --json` (strictly read-only, zero locks).
2. Present detected hosts, binary status (`stablePath`, `needsInstall`, `pathShadowed`), and config status (`globalExists`, `rawSha256`).
3. Ask the user to select target hosts (`detected`, `all`, explicit list, or `none`) and optional initial preset/theme/locale.
4. If any explicitly selected host reports `foreignOwner == true`, ask whether to skip it or authorize `--replace-hosts <host>`.
5. Run `agent-hud init --apply ... --json`. If exit `3` (`foreign_conflict`), report the conflict without overwriting. If `config_conflict` occurs, re-detect and confirm again. Display any `binary.pathGuidance` returned.

## Workflow: `/agent-hud config`

1. Run `agent-hud config inspect --json` (or `--project` for `.agent-hud.jsonc`) and record `rawSha256`. If `corrupt_config` (exit `2`), report the error and offer `config undo --json` or `config reset --json` only after explicit confirmation.
2. Fetch live built-in palettes with `agent-hud config themes --json` (do not pass `--cwd`).
3. Offer the **5 high-frequency configuration groups** via native multi-choice menus:
   - **Preset & Theme**: `preset` (`full|compact|minimal|zen`), `theme.name`, `theme.icons` (`nerd|unicode|ascii`).
   - **Layout & Spacing**: `layout.path.style` (`basename|tail|fish|full`), `layout.paddingLeft`, `layout.paddingRight`, `layout.rowGap`.
   - **Language & Metrics**: `locale`, `hudLocale`, `metrics.default.valueFormat` (`percent|fraction|both|none`), `metrics.default.barStyle` (`none|bar|blocks|squares`), `cost.currency` (`$|¥|both`).
   - **Pricing & Sync**: `pricing.autoRefresh`, `quota.agyAutoSync`, `behavior.offline`.
   - **Scope & Overrides**: switch global vs `--project` workspace scope (`.agent-hud.jsonc` blocks `customSegments` per ADR-0003), edit `hostOverrides.<host>.*`, or run `agent-hud config undo --json` / `agent-hud config reset --json`.
4. Optionally preview drafts with `agent-hud config preview [--project] --host <claude|agy|pi|codex> --format <ansi|uitree> --width 120 --set ... --json` (zero disk writes) and show `plainLines`.
5. Save with `agent-hud config apply [--project] --expected-sha256 <rawSha256> ... --json`. On `config_conflict`, re-run `agent-hud config inspect --json`, inform the user of the change on disk, and wait for fresh confirmation before retrying.

## Workflow: `/agent-hud doctor` & `/agent-hud sync`

- **Doctor**: Run `agent-hud doctor --host all --json` (strictly read-only). Summarize binary status, host wiring, `skillStatus`, `wireStateDrift`, daemon status, and security warnings. Ask before running `agent-hud doctor --fix --host all --json` (which never implies `--replace` and repairs missing/outdated managed skills independently while skipping `foreign_preserved` and `--no-skill` opt-outs).
- **Sync**: Run `agent-hud sync --json` to refresh the pricing catalog and Agy quota snapshot. If `uninstall_in_progress` is returned (exit `1`), inform the user that an uninstall holds the lifecycle lock.

## Workflow: `/agent-hud uninstall`

1. **Always start read-only**: run `agent-hud uninstall --plan --json` (zero locks, zero disk writes).
2. **Check `hasUnfinishedJournal` first**:
   - When `plan.hasUnfinishedJournal === true`, display `journalSummary.runId` and `journalSummary.request` (hosts and purge flags) from the unfinished journal.
   - Ask the user to confirm resuming that exact journal. If the inherited request includes any purge option (`purgeAll`, `purgeCache`, `purgeConfig`, `purgePiPackage`, `purgeBinary`, or `requiresConfirmPurge`), ask a **second** explicit purge confirmation.
   - Always pass `--expected-run-id <runId>` when resuming:
     `agent-hud uninstall --apply --resume --expected-run-id <runId> [--confirm-purge] --json`
     (This prevents resuming a different journal created concurrently.)
   - **Stop immediately without retrying** if the CLI returns:
     - `resume_run_id_mismatch`: the unfinished journal's `runId` changed concurrently; re-run `--plan` and inspect before taking action.
     - `resume_target_drift`: one or more canonical directories, `settings.json`, or Agy `hooks.json` symlink targets drifted; restore the original environment/paths before resuming.
     - `daemon_flush_unverified`: the prior daemon instance's isolated shutdown receipt could not be verified; Phase B was intentionally blocked to prevent data loss. Inspect the receipt/daemon state manually before continuing.
3. **Fresh uninstall (`hasUnfinishedJournal === false`)**:
   - Let the user choose **Phase A only** (reversible host unwiring, default) or **Phase A + Phase B** (`--purge-cache`, `--purge-config`, `--purge-pi-package`, `--purge-binary`, or `--purge all`).
   - Show any `blockingReasons` (e.g., unselected hosts still depending on the managed binary or Pi package), foreign slots that will be preserved (`partial_foreign_preserved`), and `manualFollowups` (e.g., workspace `.agent-hud.jsonc`, custom `locales/`, external `PATH` binaries).
   - For any Phase B purge, require a **second** explicit confirmation before passing `--confirm-purge`. If the user declines, stop with zero writes.
   - Execute `agent-hud uninstall --apply ... --json`. Report any `manualActionRequired` items (e.g., running Windows executable lock, repository checkout overlap, or unverified/mismatched `.agent-hud-managed.json` provenance) clearly; unknown user files and `*.flock` sentinels are preserved by design.

## Host-Specific Notes

- **Pi**: Supports 11 native `/agent-hud` subcommands (`init`, `config`, `doctor`, `uninstall`, `sync`, `footer`, `below`, `above`, `off`, `status`, `reload`) with native `ctx.ui` menus. Install offline via `agent-hud wire --host pi` or from git via `pi install git:github.com/FlameMida/agent-hud` (or `--package-dir <path>`). During Pi uninstall the HUD stays `off`; after a failed uninstall, run `/agent-hud uninstall` again to resume or explicitly run `/agent-hud footer`, `/agent-hud below`, or `/agent-hud above` to restore display.
- **Codex CLI**: Install via `codex plugin marketplace add <repo-path-or-url>` and `codex plugin add agent-hud@agent-hud`, or wire directly with `agent-hud wire --host codex` (registers `[mcp_servers.agent-hud]` running `agent-hud mcp`, enables `[features] tui_extensions_statusline = true`, and sets `[tui] status_line_provider`). Switch or restart anytime via Codex `/statusline` -> **Choose a status line provider** -> **Agent HUD**.
- **Claude Code & Antigravity CLI**: `init --apply` and `wire` keep Claude `settings.json` hooks and Agy `~/.gemini/config/hooks.json` (preserving sibling keys such as `orca-status`) synchronized, along with managed `SKILL.md` copies (pass `--no-skill` to opt out).
