# Contributing to agent-hud

Thanks for your interest in improving agent-hud. This document covers the parts
of the workflow that are not already in the README's *Local Development & Pull
Requests* section — read that first for the toolchain and the test commands.

**Security issues follow [SECURITY.md](SECURITY.md)** — use private vulnerability
reporting, or a public issue that withholds the exploit details until a
maintainer opens a private channel. Never put a proof-of-concept in a pull
request or issue body.

## Before You Start

- **Open an issue first** for anything larger than a typo or a one-line fix.
  Describe the behaviour you want to change and why; the maintainer will
  sanity-check the approach before you invest time in it.
- **New host adapters**: bring a sample of the host's statusline payload
  (subprocess stdout, extension IPC message, or MCP response). The design
  discussion revolves around the payload shape, so a sanitized capture is the
  most useful thing you can attach. See *Adding a host adapter* below.
- **Check the CHANGELOG and closed issues** — several edge cases (quoted TOML
  tables, multi-line strings, CRLF documents, Windows temp paths) have already
  been worked through.

## Development Workflow

1. Fork and create a topic branch from `main`.
2. Make the change. Keep the commit history readable; a pull request with a
   few focused commits is easier to review than one squash. Commit messages
   follow `type(scope): summary` (`feat(pi): …`, `fix(scripts): …`,
   `docs: …`, `test(git): …`, `ci(release): …`), matching the existing log.
3. Run the full verification set (below) and paste the summary in the pull
   request.
4. Fill in the pull request template if one is added later; otherwise describe
   **what changed, why, how you tested it, and any user-facing impact**.

### Verification Checklist

Run all of these from the repository root. CI runs the same set; failing
locally saves a round trip.

```sh
# Go: formatting, vet, race tests, static build
gofmt -l . && go vet ./...
CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./...   # -race needs cgo (same as ci.yml)
CGO_ENABLED=0 go test -shuffle=on -count=1 ./...          # static build, as released

# Pi TypeScript adapter (Node 24, as in CI; the alias test uses module.registerHooks)
node --test adapters/pi/__tests__/*.test.ts

# Release scripts, manifests, README audit, shell syntax
python3 -m unittest discover -s scripts -p '*_test.py'
python3 scripts/bump-version.py --verify-sync
sh -n scripts/*.sh

# Lint and vulnerability scan (same pins as .github/workflows/ci.yml)
golangci-lint run ./...
govulncheck ./...
```

If `gofmt -l .` prints **any** file name, the check has failed — `gofmt` exits
`0` even when it lists files.

### Tests Are Part of the Change

Every bug fix ships with a test that **fails without the fix**. Before you open
the pull request, revert your fix locally and confirm the new test goes red; if
it stays green, the test is not testing what you think. The same applies to
tests for hand-written parsers and editors: prefer a table of concrete inputs
plus, where the input space is open-ended, a `testing.F` fuzz target with a few
seed corpus entries (see `internal/adapter/outbound/storage/settings/codex_toml_fuzz_test.go`
for the pattern).

Architecture boundaries are enforced by an AST test
(`TestASTArchitectureBoundaries`): `cmd → adapter → app → port → domain` must
stay unidirectional, and `domain`, `port` and `app` must never import
`adapter` or `charm.land/*`. If you need a new capability, add it to `port`
first and implement it in `adapter`.

### Performance-Sensitive Paths

`render` runs on every statusline refresh; keep it allocation-light and
**network-free**. The `daemon` and `mcp` subcommands share the same fast
dispatch (`cli.Run → newFastRenderRunner`); do not make them construct the
preview / config / doctor dependency graph. Hot-path collectors have
micro-benchmarks — run them before and after if you touch
`collector/transcript` or `emitter/uitree`:

```sh
CGO_ENABLED=0 go test -cpu=1 -run=^$ -bench=. -benchmem -count=5 \
  ./internal/adapter/outbound/collector/transcript \
  ./internal/adapter/outbound/emitter/uitree
```

## Project Conventions

### Go

- Go **1.27+**, `CGO_ENABLED=0` for anything that ships.
- No package-level `init()` in `internal/`; wire dependencies through
  constructors so the fast dispatch can skip them.
- Errors on the render path never surface to the user as a failure — `render`
  must exit `0` with a graceful fallback. Errors on the **wiring** path fail
  loudly and leave the file byte-identical (back up first, restore on failure).
- User-facing strings go through the i18n catalog, not `fmt` literals.

### TypeScript (Pi adapter)

- `adapters/pi/index.ts` must stay loadable under **both** maintained Pi
  forks. It imports the host's TUI helpers by the legacy `@mariozechner/pi-tui`
  name, which the current fork aliases for back-compatibility; `__tests__/entry_host_alias.test.ts`
  pins that contract. Update `peerDependencies` in `package.json` together
  with the alias table in that test if a fork changes.
- No runtime dependencies beyond the host-provided modules.

### Documentation and Localization

- The README exists in five languages (`en`, `zh-CN`, `zh-TW`, `ja`, `ko`). A
  user-facing change updates **all five**; keep the structure identical so the
  `scripts/bump-version.py --verify-sync` audit and the local-image check stay
  green.
- UI strings live in `internal/adapter/outbound/i18n/locales/<tag>.json`. When
  you add a key, add it to every locale file (a missing key falls back to
  English, but the catalogs should stay complete).
- Screenshot changes: recapture for every language, keep the file names, and
  make sure the images are referenced with relative paths.

### Versioning and Releases

- Version is bumped with `python3 scripts/bump-version.py --bump <patch|minor|major>`;
  it keeps `package.json` and the plugin manifests in sync (verify with
  `--verify-sync`). Never edit one manifest by hand.
- Release notes are generated from the commit log and curated under
  `.github/release-notes/<tag>.md` in English and Chinese.
- GitHub Actions are pinned by commit SHA; when you bump one, add the matching
  `# vX.Y.Z` comment. `golangci-lint` and `govulncheck` are pinned to the same
  versions in `ci.yml` and `release.yml` — change them together.

### Supply Chain

- `scripts/ensure-binary.sh` / `.ps1` download release binaries with mandatory
  SHA-256 verification; third-party mirrors are **opt-in** via
  `AGENT_HUD_MIRRORS`. Do not add default mirrors.
- New Go module dependencies need a justification in the pull request and must
  pass `govulncheck`.

## Adding a Host Adapter

agent-hud normalizes each Agent CLI into one canonical state
(`internal/domain/hud`), then renders it through shared layout and emitters.
A new host needs:

1. A `Normalizer` in `internal/adapter/outbound/host/<host>/` implementing
   `port.HostNormalizer` — pure, no I/O beyond reading the payload.
2. A settings adapter in `internal/adapter/outbound/storage/settings/` if the
   host is wired through a config file (follow `codex_settings.go`: back up
   before replacing, validate after editing, never widen file permissions).
3. Locale entries for any new status message.
4. Tests with a sanitized real payload, including malformed variants; the
   normalizer must degrade to an empty state, never panic.
5. A README section in all five languages and a `skills/agent-hud/SKILL.md`
   entry.

## Code of Conduct

Be respectful and constructive. The maintainer reserves the right to close
discussions that are abusive, unconstructive, or unrelated to the project.
