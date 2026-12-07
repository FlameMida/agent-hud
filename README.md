# agent-hud

Zero-dependency static Go (`CGO_ENABLED=0`) modular HUD statusline engine for **Claude Code** and **Antigravity CLI (`agy`)**, architected with DDD Hexagonal Ports & Adapters (`cmd/agent-hud -> internal/adapter -> internal/app -> internal/port -> internal/domain`).

## Highlights

- **Dual-Host Normalization**: Normalizes opposite quota semantics (`used_percentage` vs `remaining_fraction`) and terminal width budgets across `claude` and `agy`, exiting `0` on any malformed input or probe timeout.
- **18 Pluggable Modules & 4 Built-in Presets**: `full` (3-row layered overview), `compact`, `minimal`, `zen`, with 2D left/right alignment (`layout.rows`), `<100`-col narrow adaptation, empty-row collapsing, and lazy collector pre-pruning.
- **Orthogonal Metric Display (`valueFormat × barStyle`)**: Combine `percent` / `fraction` (`100k/1M`) / `both` / `none` with `none` / `bar` (`█░`) / `blocks` (`▰▱`) or `ascii` (`#-`), with automatic fallback to `%` when a denominator is absent.
- **Lossless JSONC Config & Security Guard**: Comment-preserving edits via `hujson`, one-step `config undo`, JSON Schema (`schemas/config.schema.json`), and strict blocking of workspace `.agent-hud.jsonc` `customSegments` commands.
- **5-Language i18n & East Asian Width**: Embedded `en`, `zh-CN`, `zh-TW`, `ja`, `ko` catalogs + `~/.config/agent-hud/locales/*.json` overrides, decoupled `locale` / `hudLocale`, and `rivo/uniseg` grapheme-width alignment.
- **Safe Transactional Host Wiring**: Protects third-party `statusLine` configs (exit code `3` without `--replace`), preserves symlinks and `0600` permissions, and restores backups on `unwire`.

## Quick Start

### Native Plugin Installation

```sh
# Claude Code
/plugin install agent-hud --marketplace maverick/agent-hud

# Antigravity CLI (agy)
agy plugin install https://github.com/maverick/agent-hud
```

### Standalone / Git Clone Fallback

```sh
# 1. Bootstrap or build the static binary into ~/.local/share/agent-hud/bin/agent-hud
./scripts/install.sh

# 2. Preview layouts
~/.local/share/agent-hud/bin/agent-hud preview --preset full --width 120
~/.local/share/agent-hud/bin/agent-hud preview --preset full --width 80 --locale zh-CN

# 3. Wire into Claude Code or Antigravity CLI
~/.local/share/agent-hud/bin/agent-hud wire --host claude
~/.local/share/agent-hud/bin/agent-hud wire --host agy

# 4. Run diagnostics
~/.local/share/agent-hud/bin/agent-hud doctor
```

## CLI Reference

- `agent-hud render --host <claude|agy> [--width <cols>] [--config <path>] [--locale <tag>]`
- `agent-hud preview [--host <claude|agy>] [--width <cols>] [--preset <full|compact|minimal|zen>] [--locale <tag>] [--hud-locale <tag>] [--icons <unicode|nerd|ascii>]`
- `agent-hud config <get [path] | set path=val... | unset path... | undo | reset | schema> [--project]`
- `agent-hud wire --host <claude|agy> [--replace]`
- `agent-hud unwire --host <claude|agy>`
- `agent-hud doctor [--host <claude|agy|all>] [--json]`
