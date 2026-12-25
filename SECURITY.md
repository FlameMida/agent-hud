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
| Binary installer & self-update (`scripts/install.{sh,ps1}`, `scripts/ensure-binary.{sh,ps1}`, `agent-hud update`, `agent-hud path`, `adapters/pi/binary.ts`) | GitHub release artifacts, `AGENT_HUD_MIRRORS` endpoints, local shell rc files, symlinks, and `HKCU\Environment\Path` | Executing a binary whose SHA-256 does not match the official `checksums.txt` / embedded digest, following non-allowlisted redirects, overwriting foreign files/symlinks/rc modifications, or launching a drifted executable in background triggers |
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

- **Fail-closed binary verification & GitHub-anchored self-update four-gate check.**
  Every downloaded `agent-hud` binary must match the SHA-256 published in the
  release's `checksums.txt`; both the install scripts and `agent-hud update`
  abort fail-closed on any mismatch. The release is **not signed** — install
  scripts compare against digests embedded by the release workflow
  (`bump-version.py --embed-checksums`) or explicitly passed by the user, while
  `agent-hud update` anchors trust strictly to official GitHub HTTPS endpoints:
  1. `releases/latest` is probed without following redirects (`10s` timeout,
     rejecting non-3xx, userinfo, and non-default ports) and must point to a
     strict stable tag `vX.Y.Z` (never pre-releases).
  2. `checksums.txt` is fetched strictly over HTTPS (`<= 5` redirects, stripping
     `Authorization`/`Cookie`/`Proxy-Authorization` across hosts, `1 MiB + 1`
     sentinel cap, rejecting conflicting digests) from an exact 5-host official
     allowlist (`github.com`, `objects.githubusercontent.com`,
     `release-assets.githubusercontent.com`,
     `github-releases.githubusercontent.com`, `raw.githubusercontent.com`).
  3. Archive downloads (`AGENT_HUD_MIRRORS`; set `AGENT_HUD_MIRRORS=""` to
     disable default mirrors) enforce HTTPS, `<= 5` hops, `64 MiB + 1` sentinel
     cap, and official archive SHA-256 verification before extraction.
  4. Safe extraction rejects path traversal, symlinks, hard links (`TypeLink`),
     device nodes, duplicate target entries, and decompression bombs
     (`<= 128` entries, `<= 64 MiB + 1` expanded bytes), verifies the extracted
     binary's live SHA-256 against the official bare-binary digest, and **only
     after all prior gates succeed** executes `<staged> --version` (`5s`
     timeout, `1 KiB` output cap). Any pre-gate failure guarantees zero
     execution of downloaded code.
- **Unified trusted executable identity for background triggers.** Both
  `BackgroundTrigger` (pricing/quota sync) and `BackgroundUpdateTrigger`
  (silent update) capture the running executable's absolute path, OS file
  identity (`os.SameFile`), and SHA-256 digest at startup and re-verify
  `Lstat` (regular non-symlink) + `os.SameFile` + live SHA-256 immediately
  before every launch, rejecting empty/relative/bare names, symlinks, or
  replaced binaries.
- **Two-tier acyclic locking & 5-state 14-row re-entrant publish transactions.**
  All lifecycle, publish, update, sweep, PATH, and uninstall paths obey a
  single global acyclic lock order (`Tier 1: L1a Data -> L1b Binary -> L2 Cache
  -> L3 Config` -> `Tier 2: update.flock -> bin/agent-hud-publish.flock ->
  [PATH Shared Lock | Asset Locks]`; `*.flock` sentinels are never unlinked).
  Binary replacement runs under a persisted 5-state 14-row closed re-entrant
  transaction (`.agent-hud-publish-tx.json` with Windows rename-aside `.old`),
  lock-internal anti-downgrade and live `.agent-hud-managed.json` ownership
  verification (refusing to overwrite or execute unmanaged third-party files
  even with `AGENT_HUD_FORCE=1`), and write-lock generation re-verification in
  Stage 3 `--post-apply` (`superseded` on concurrent newer publish).
- **Three-state managed `PATH` protection.** `agent-hud path` operates strictly
  at user scope (never system `/usr/local/bin` or `HKLM`), uses kernel
  `os.Symlink` / `O_CREATE|O_EXCL` (`0600`, preserving existing rc file modes),
  re-verifies `Lstat + SameFile + SHA-256` immediately before rc rename and
  `Lstat + SameFile + Readlink` immediately before managed broken-symlink
  removal, verifies `blockSha256` before stripping rc blocks on uninstall, and
  preserves Windows `REG_EXPAND_SZ` and unrelated `HKCU\Environment\Path`
  entries.
- **Global-only update policy & workspace anti-relaxation.** `update.mode` and
  `update.checkIntervalHours` cannot be set under `hostOverrides.<host>.update`;
  a workspace `.agent-hud.jsonc` can only tighten (never relax) global
  `update.mode` / `behavior.offline` and cannot shorten the effective global
  `update.checkIntervalHours`.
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
- **No synchronous network on the render hot path.** `render` must stay free of
  synchronous network waits and always exit `0`; detached background sync and
  self-update triggers strictly honor `behavior.offline`, `AGENT_HUD_OFFLINE`,
  `update.mode`, and fail-closed config-error policies.
- **Workspace config cannot execute code.** `customSegments` commands are
  honoured only from the user's global config; a project-level
  `.agent-hud.jsonc` that defines or overrides them is rejected with a notice.

## Local & OS Primitive Threat Boundaries

The following boundaries reflect inherent limits of local same-UID userspace and
portable OS primitives rather than silent guarantees:

- **Same-UID malicious processes & local provenance metadata.** Local
  `.agent-hud-managed.json` and `.agent-hud-path-managed.json` prove managed
  ownership to prevent accidental overwrite of third-party binaries or user
  files; they cannot defend against an attacker who already has arbitrary write
  access as the same OS user (which is outside the local trust boundary).
- **Portable `os/exec` (`execve`) TOCTOU.** Re-verifying `Lstat + os.SameFile +
  SHA-256` immediately before `exec.Command` (in background triggers and
  `PostApplyRunner`) closes startup-to-exec drift, but Go's portable `os/exec`
  cannot invoke Linux `fexecve(2)` across macOS/Windows/Linux, so a concurrent
  same-UID swap between verification and kernel `execve` remains an OS-level
  residual window.
- **Non-cooperative POSIX `rename(2)` and `unlinkat(2)`.** Standard POSIX
  filesystems provide neither a kernel-atomic conditional `rename(2)` for shell
  rc commits nor a kernel-atomic conditional `unlinkat(2)` for broken symlink
  cleanup. Re-verifying file identity/digest immediately before `root.Rename`
  and `root.Remove` protects against cooperative editors and normal concurrent
  writes, not an adversarial same-UID racer in the microsecond window between
  check and syscall.
- **Mixed-version legacy `bin/agent-hud.lock` compatibility.** Modern binaries
  and scripts serialize via permanent OS kernel lock `bin/agent-hud-publish.flock`
  and hold legacy `bin/agent-hud.lock` (published via exact-target hard link)
  inside it for bidirectional exclusion with older v2.0.2 installers. Unverifiable
  0-byte/truncated locks (`LockUnknown`) are never force-removed; dead legacy
  locks invalidate existing `publishGenId` records via
  `.agent-hud-gen-invalidated.json`, and coexisting legacy dead locks + open
  transactions fail closed to manual recovery.
- **Cross-platform file identity freezing (`uninstall --resume`).**
  `FrozenBinaryFileIdentity` records Unix `Dev/Ino` or Windows
  `VolumeSerial/FileIndex` plus size/mtime alongside `publishGenId` and
  SHA-256; on filesystems with aggressive inode reuse or synthetic IDs,
  generation IDs and digests remain the primary defense, and missing/drifted
  evidence conservatively fails safe (`manual_required (target_reinstalled)`).

If a change you are contributing touches any of these areas, say so in the pull
request so it gets a security-focused review.
