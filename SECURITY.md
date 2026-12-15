# Security Policy

## Supported Versions

agent-hud is a single-track project: only the **latest release** receives security
fixes. There are no maintenance branches for older versions. If you are reporting
a vulnerability, please confirm it reproduces on the newest tag (or on `main`)
before filing.

## What Counts as a Security Issue

agent-hud runs on every statusline refresh of your Agent CLI and has access to
your shell session, workspace, and host configuration. The following are in scope:

| Surface | Untrusted input | What a bug would look like |
|---|---|---|
| Statusline render (`render`, `daemon`, `mcp`) | stdin JSON / IPC payloads written by the host CLI | ANSI/OSC escape injection into the terminal, path traversal via workspace fields, crashes that break the host's statusline |
| Transcript collector | JSONL session files written by Claude Code / Codex / Pi | Parsing a crafted transcript leaks unrelated file contents or executes code |
| Host wiring (`init`, `wire`, `setup`, `unwire`, `uninstall`) | The host's own settings file (`~/.claude/settings.json`, `~/.codex/config.toml`, `~/.pi/agent/settings.json`, Antigravity CLI settings/plugin files) | Corrupting or widening permissions on a user config file, disabling a third-party `statusLine` without backup, following a symlink outside the user's home |
| Binary installer (`scripts/install.sh`, `scripts/ensure-binary.*`, `adapters/pi/binary.ts`) | GitHub release artifacts and `AGENT_HUD_MIRRORS` endpoints | Executing a binary whose SHA-256 does not match the digest embedded in the installer (from the release's `checksums.txt`) or the one the user passed explicitly, or a mirror that can bypass verification |
| Custom segments / user config | Global `~/.config/agent-hud/*` and per-project `.agent-hud.jsonc` | A project-level config in a cloned repository defining an executable `customSegments` command (this is blocked by design — see below), or a config value reaching the shell unquoted |
| MCP server (`agent-hud mcp`) | Tool-call requests from the host | Reading files outside the configured workspace |

Out of scope: a user deliberately pointing `custom` segments at their own shell
commands, self-inflicted permission changes, and issues in upstream Agent CLIs.

## Reporting a Vulnerability

Pick the first channel that is available to you:

1. **Private vulnerability reporting** (preferred when enabled): **Security →
   Report a vulnerability** on this repository. Reports land only in a private
   advisory thread visible to the maintainers.
2. **A public GitHub issue with the exploit details withheld.** If the private
   form is not available, open a normal issue titled **"Security: <one-line
   impact>"** and describe only the affected component, the impact and the
   version — **do not post the reproduction, payload or proof-of-concept in the
   issue**. A maintainer will reply with a private channel (a draft advisory or a
   direct contact) for the details.

What to include once you have a private channel:

1. The affected command or integration and the version (`agent-hud --version`).
2. A minimal reproduction — for render bugs a captured stdin payload is ideal;
   for wiring bugs a copy of the (sanitized) settings file.
3. The impact you observed, and whether user interaction is required.
4. Whether you believe it is already being exploited in the wild.

You can expect an initial response within **7 days** and a fix or a written
assessment within **30 days** for high-severity issues. Coordinated disclosure is
preferred; please give the maintainer reasonable time to ship a fix before
publishing. CVE assignment is at the reporter's discretion — request one through
your preferred coordinator and the maintainer will confirm the record.

## Hardening Defaults That Must Not Regress

These are deliberate design decisions; changes that weaken them need explicit
review:

- **Fail-closed binary verification.** Every downloaded `agent-hud` binary must
  match the SHA-256 published in the release's `checksums.txt`; the installer
  aborts on mismatch. The release is **not signed** — the digest is embedded
  into the installer by the release workflow (`bump-version.py --embed-checksums`)
  and the installer compares against that embedded table, or against a digest
  the user passes explicitly. Fallback mirrors (and custom mirrors via
  `AGENT_HUD_MIRRORS`; set `AGENT_HUD_MIRRORS=""` to disable defaults) never
  bypass verification.
- **Render is escape-free.** All text that originates from the host or the
  transcript is passed through `layout.SanitizeText` before emission. Hyperlink
  targets are restricted per output format: the ANSI emitter (`ansi.SanitizeURL`,
  used by every subprocess host) allows only `file:` (including absolute local
  or UNC paths encoded to `file:`) and `https:`, rejecting control and BiDi
  characters; the UiTree emitter for Codex (`sanitizeCodexLinkHref`) allows only
  absolute `http:` and `https:` with a non-empty host, no userinfo, and an 8 KiB
  limit, and downgrades `file:` to plain text. A change to either allowlist is a
  security-relevant change.
- **Wiring never overwrites without a backup.** Replacing a foreign
  `statusLine` / `status_line_provider` requires `--replace`, writes a backup
  first, and restores it on failure. Edited TOML is validated in memory before
  it touches disk.
- **Files are created `0600`** (configs, caches, locks, backups) and directories
  `0700` (embedded Pi package extraction uses `0750` directories and `0600`
  files); world-writable state is a bug.
- **No network on the render hot path.** `render` must stay offline; any feature
  that needs the network belongs in `daemon` or an explicit subcommand.
- **Workspace config cannot execute code.** `customSegments` commands are
  honoured only from the user's global config; a project-level
  `.agent-hud.jsonc` that defines or overrides them is rejected with a notice.

If a change you are contributing touches any of these areas, say so in the pull
request so it gets a security-focused review.
