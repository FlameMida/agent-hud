# Changelog

All notable changes to **Agent HUD** are documented in this file.

This project adheres to [Semantic Versioning](https://semver.org/) and [Conventional Commits](https://www.conventionalcommits.org/).

## [Unreleased]

## [v1.0.0] - 2026-12-08

### Features

- **scripts**: support archive downloads, retries, mirrors, and dual SHA-256 verification ([`310e547`](https://github.com/FlameMida/agent-hud/commit/310e5477ab2bab6ef5dd1e79275f8beb76d1934a))
- **layout,tui**: use two-tone continuous ▆ bar by default and add squares ■ style ([`f902fe7`](https://github.com/FlameMida/agent-hud/commit/f902fe72161d3620cc32d12d5ec311625d9d200e))
- **T06**: wire setup, interactive config, and inspect/-p CLI entrypoints with docs ([`0760fd6`](https://github.com/FlameMida/agent-hud/commit/0760fd6907d59aa59b1e928e494fde7c0bffe091))
- **T05**: implement Huh v2 5-step setup wizard and auto-polling inspect popup ([`1600ff0`](https://github.com/FlameMida/agent-hud/commit/1600ff0c54eeeaee8fbfe6c7c3068b23c338d450))
- **T04**: implement full-screen Bubble Tea v2 Config Studio with live dual-width preview ([`cf37a23`](https://github.com/FlameMida/agent-hud/commit/cf37a23ace24d367909ae6f9e0212369982b3a75))
- **T03**: add Charm v2 deps, complete 5-language TUI catalogs, and tighten AST arch guard ([`e1356b6`](https://github.com/FlameMida/agent-hud/commit/e1356b6882e3f19ed228b20d978a5f37cf1adea7))
- **T02**: add draft preview, deduped session snapshots, host detection, and inspect service ([`7e6b42a`](https://github.com/FlameMida/agent-hud/commit/7e6b42af5b2a35c2fef1310ea88a36bd5ca2391a))
- **T01**: add sparse profile validation, diff patcher, and optimistic-lock JSONC save ([`f63e0ce`](https://github.com/FlameMida/agent-hud/commit/f63e0ce767ce8e0ec9db48cc12f48b8da3fca68b))
- **T05**: add codex plugin and marketplace manifests, coexistence tests, and skill docs ([`ba3798c`](https://github.com/FlameMida/agent-hud/commit/ba3798c3aa874324842f0335f276508b9ad76169))
- **T04**: add comment-preserving codex config.toml wire/unwire and 4-host doctor ([`d8d7172`](https://github.com/FlameMida/agent-hud/commit/d8d7172fe7a872f7f2cf2149e391706e1fc5d897))
- **T03**: add pure-Go stdio MCP statusline server with non-blocking sub-second render guard ([`eac4305`](https://github.com/FlameMida/agent-hud/commit/eac430576683deba9f13798996b5786b0fada4e3))
- **T02**: add version-gated UiTreeEmitter, hard-limit guard, and codex render/preview formats ([`ccb3b06`](https://github.com/FlameMida/agent-hud/commit/ccb3b06f786811d1650a87db000c095971b49155))
- **T01**: add codex host normalizer, shared text sanitizer, and provider quota scope ([`2f60008`](https://github.com/FlameMida/agent-hud/commit/2f6000842458666e9f31f4f281ab4ebcf8f81f48))
- **T05**: add pi native package manifest, zero-dep TS bridge, cross-language IPC tests, and skill docs ([`8f42338`](https://github.com/FlameMida/agent-hud/commit/8f42338ed0df4b46ac7da8cc33bc35be0628dd2f))
- **T04**: add pi wire/unwire packages management, pi preview, and read-only daemon doctor ([`d129a96`](https://github.com/FlameMida/agent-hud/commit/d129a96034e54e76c73155e465a1bd38f91de7f7))
- **T03**: add cross-platform companion IPC daemon, socket paths, and git singleflight ([`e0ec89d`](https://github.com/FlameMida/agent-hud/commit/e0ec89d9810f41ba7a38f700c23c6c9e967923b8))
- **T02**: add provider-scoped quota sharing, ledger flush/cap, and dynamic custom segment runner ([`45d639d`](https://github.com/FlameMida/agent-hud/commit/45d639ddd444de88269fd9dad1bc01e7bc254b05))
- **T01**: add pi host normalizer, canonical provider mapping, and family-based rate-limit parser ([`d9dd470`](https://github.com/FlameMida/agent-hud/commit/d9dd470403fb31058416a03f594a2e43c2edadc0))
- **T08**: add transactional host wire/unwire, dual plugin manifests, and verified binary bootstrap ([`68408a1`](https://github.com/FlameMida/agent-hud/commit/68408a1e5d214107469dfa27d436b3b08c0b1510))
- **T07**: wire lazy collector pre-pruning pipeline and doctor diagnostics ([`c65aecd`](https://github.com/FlameMida/agent-hud/commit/c65aecd4b63f59cf527f683dd5133a797defdff2))
- **T06**: add byte-offset transcript cursor, cost ledger, and auxiliary collectors ([`39ea9f9`](https://github.com/FlameMida/agent-hud/commit/39ea9f9249e64ece2eda90d79152f93591809e07))
- **T05**: add atomic file cache and lock-free 200ms-bounded git collector ([`04f5443`](https://github.com/FlameMida/agent-hud/commit/04f54435ea7444515ffd55dec31e7fa6f146478d))
- **T04**: implement comment-preserving JSONC config store, undo, and workspace command guard ([`970bf2d`](https://github.com/FlameMida/agent-hud/commit/970bf2d7079711fe2cd42b81dda388ecb508c813))
- **T03**: add 5-language embedded i18n, custom pack fallback, and CJK alignment ([`2d22d19`](https://github.com/FlameMida/agent-hud/commit/2d22d19fe2359788d3c6031318e321ef26e117b7))
- **T02**: add orthogonal metric bars, 2D row layout, and 4 presets ([`6671d7e`](https://github.com/FlameMida/agent-hud/commit/6671d7e2df476f46993fedee21af037ee01b3595))
- **T01**: establish hexagonal core and claude/agy render loop ([`205c67c`](https://github.com/FlameMida/agent-hud/commit/205c67c2a9e7f4f005a72f3bd8c4165805508f3b))

### Performance

- **startup,pi,git,i18n**: eliminate row flash-in and cut cold-start HUD latency ([`ed85fbb`](https://github.com/FlameMida/agent-hud/commit/ed85fbb2c55e1aa8fe7972174104fa26de1f5073))
- **transcript,uitree**: use json/v2 jsontext streaming and typed UiTree nodes ([`b01bd75`](https://github.com/FlameMida/agent-hud/commit/b01bd757da41ac406e2583ec8cfefc8a4d43bfea))

### Bug Fixes

- **test**: JSON-escape Windows temp paths in CLI and daemon test fixtures ([`cebf200`](https://github.com/FlameMida/agent-hud/commit/cebf200fee44e431094c64eaf324831d9d90011e))
- resolve Windows tests, Linux Pi E2E path length, lint findings, and bump version to 1.0.0 ([`e323469`](https://github.com/FlameMida/agent-hud/commit/e3234697dd8581b681e2bb40576a8f0f05ad0740))
- **docs**: merge dark/light SVGs into self-adaptive single SVGs for universal Markdown preview compatibility ([`d63f10b`](https://github.com/FlameMida/agent-hud/commit/d63f10b5663ab0c1a15cc529ae903af817ecb158))
- **tui,agy,uitree**: pin footers, group agy quotas, fix narrow preview wrap and spacing ([`1afd303`](https://github.com/FlameMida/agent-hud/commit/1afd303cd8bad649e7670b8ec065a890bb7d898d))
- **regression**: preserve host-authoritative MCP.ServerCount in mergeCollectorResult ([`1f78848`](https://github.com/FlameMida/agent-hud/commit/1f78848667f1d45713781c7dcbde1da955848fc3))
- **review**: resolve High and Medium findings from independent code and UI review ([`0a95bae`](https://github.com/FlameMida/agent-hud/commit/0a95baefafb8b14f90cc0d760c7764c22ac554c9))
- **review**: resolve all high/medium TOML, UiTree, MCP concurrency, and app findings ([`b19d21b`](https://github.com/FlameMida/agent-hud/commit/b19d21b65368bc9c8194615f7c9fa71863ad6944))
- **review**: resolve high/medium daemon, ledger, pi_settings, and TS client review findings ([`0a07335`](https://github.com/FlameMida/agent-hud/commit/0a07335cb91001174ee8eaa2819d9f6ac74a8baf))
- **review**: resolve high/medium security, concurrency, and cross-platform findings ([`c60d03a`](https://github.com/FlameMida/agent-hud/commit/c60d03ad0748c4059d2ec25f73818cb1c21065e3))

### CI & Release

- **workflows**: cover macos-15/26 arm64+intel matrices and standardize dispatch-only release ([`0896085`](https://github.com/FlameMida/agent-hud/commit/0896085ab443d41c7a930007e2f743e3b17d897d))
- **release**: add multi-OS CI test workflow and automated v1.0.0+ release pipeline ([`8dfe4fb`](https://github.com/FlameMida/agent-hud/commit/8dfe4fba401fca0424f7814867e029c60dfad57f))
- **benchmark**: add 4-platform paired same-runner benchmark workflow ([`b65f84d`](https://github.com/FlameMida/agent-hud/commit/b65f84d3e47c16342e85978e0f0e5c0d676608ee))

### Documentation

- adopt Terminal Dock brand identity and dark/light adaptive README visuals ([`d8ef260`](https://github.com/FlameMida/agent-hud/commit/d8ef2606e33f3df10b25190d5050a8b312425121))
- recapture 5-language README screenshots with two-tone █░ bars and clean Pi startup ([`81816ce`](https://github.com/FlameMida/agent-hud/commit/81816ce350acf69a50f1b69eb46d1df057c6934e))
- **readme**: localize all 30 live screenshots and 5 architecture SVGs per language ([`cb4e1a6`](https://github.com/FlameMida/agent-hud/commit/cb4e1a6b2ac0449d01a8a04ffd39ce974b2f67d6))
- **readme**: recapture 3-row full-preset screenshots across all 4 agents ([`a3d8113`](https://github.com/FlameMida/agent-hud/commit/a3d811364dec1199723a0b81d3b0fce2e3edd275))
- **readme**: redesign 5-language READMEs with live 4-agent showcase and SVG visual system ([`ede40be`](https://github.com/FlameMida/agent-hud/commit/ede40be652f6f9cc98c520fe69e8515afac22b6c))
- **delivery**: mark roadmap #4 tui-configurator delivered ([`aaf915c`](https://github.com/FlameMida/agent-hud/commit/aaf915c5108553520b11291ac72d1029f22c3a32))
- **acceptance**: save #4 tui-configurator acceptance report and execution log ([`eb452fb`](https://github.com/FlameMida/agent-hud/commit/eb452fb5be0efc7330032a524fe4d8ba9cf9e8c1))
- **plan**: add #4 tui-configurator TDD implementation plan ([`86474b7`](https://github.com/FlameMida/agent-hud/commit/86474b714360f7a7ae82f2938ab330a40ae31055))
- **spec**: add #4 tui-configurator design, v5 assets, ADR-0006, and glossary ([`9a77af5`](https://github.com/FlameMida/agent-hud/commit/9a77af5109d08a517fd2bd5ea977ed9cb062b26f))
- **delivery**: mark roadmap #3 codex-mcp-adapter delivered ([`600af1b`](https://github.com/FlameMida/agent-hud/commit/600af1bc4f09401ed4d8389036254a3b714656fb))
- **acceptance**: save #3 codex-mcp-adapter acceptance report and execution log ([`bd3316b`](https://github.com/FlameMida/agent-hud/commit/bd3316bbee948004fe75fb822057e2bc86018b2b))
- **plan**: add #3 codex-mcp-adapter TDD implementation plan ([`ad43990`](https://github.com/FlameMida/agent-hud/commit/ad439907e87ca0c75f5ad3681b11f73043d4792d))
- **spec**: add #3 codex-mcp-adapter design, ADR-0005, glossary, and mark roadmap in-progress ([`f4a1e85`](https://github.com/FlameMida/agent-hud/commit/f4a1e85dee3ba46d799b9d2c59e183090b3fc528))
- **delivery**: mark roadmap #2 daemon-and-pi-adapter delivered ([`0b18ade`](https://github.com/FlameMida/agent-hud/commit/0b18ade00c8f906db512c6e0b389d87f37c3b34d))
- **acceptance**: save #2 daemon-and-pi-adapter acceptance report and execution log ([`9e3cccf`](https://github.com/FlameMida/agent-hud/commit/9e3cccfe2fcbc3bee2daf31344b24cf8f13e2699))
- **plan**: add #2 daemon-and-pi-adapter TDD implementation plan ([`5f0c9e8`](https://github.com/FlameMida/agent-hud/commit/5f0c9e80e33be7dd5715b2288e2fedfdc50153b9))
- **spec**: add #2 daemon-and-pi-adapter design, ADR-0004, glossary, and mark roadmap in-progress ([`b59a8e3`](https://github.com/FlameMida/agent-hud/commit/b59a8e31e70f80207b0749b89ed40ed6ea843d32))
- **delivery**: mark roadmap #1 delivered, note deferred SessionStart hook, and save acceptance report ([`7ded193`](https://github.com/FlameMida/agent-hud/commit/7ded19345a1113dd241cf8f639b16faa45796e45))
- **plan**: add core-and-subproc-hosts implementation plan ([`b4bd1a6`](https://github.com/FlameMida/agent-hud/commit/b4bd1a61ef196d98926841f446bb8bd6a03ee71b))
- **spec**: add core-and-subproc-hosts design spec, UI archive, ADRs, and glossary ([`00e19b9`](https://github.com/FlameMida/agent-hud/commit/00e19b951aab0b71746b6691260a777557207b8e))
- **roadmap**: register agent-hud 4-subproject roadmap ([`111cbe0`](https://github.com/FlameMida/agent-hud/commit/111cbe0f4227c37066019c66db1798089875a888))

### Maintenance & Refactoring

- **git**: replace flaky wall-clock concurrency budget with deterministic rendezvous barrier ([`15ff4c2`](https://github.com/FlameMida/agent-hud/commit/15ff4c2a44f7e290a88bcbe8840209449f21ee05))
- update Go module path and repository URLs to FlameMida/agent-hud ([`2770bbc`](https://github.com/FlameMida/agent-hud/commit/2770bbc7f00427fe93a23f735c01ee95d1df4ddc))
- unify slash command naming to /agent-hud across all hosts and docs ([`f7d51ce`](https://github.com/FlameMida/agent-hud/commit/f7d51ceb261f936914c9be556983a251eaea451d))
- **git**: stop tracking .spec-dev/ artifacts ([`1e99d7f`](https://github.com/FlameMida/agent-hud/commit/1e99d7f3ad68cc2b9d3a1d01ea9a69ad10729ba9))
- **git**: ignore /.spec/ directory ([`e170e74`](https://github.com/FlameMida/agent-hud/commit/e170e74f7479efebdcb7d63caa95d30e22e7e213))
- **license,git**: switch to GPL-3.0-only and expand .gitignore rules ([`0eef417`](https://github.com/FlameMida/agent-hud/commit/0eef41736ff37de735bf79110415655c9e86ceb7))
- **plan**: record worktree and branch in execution log ([`cb2136d`](https://github.com/FlameMida/agent-hud/commit/cb2136da3349977e650c985d27e5343309958252))
- ignore .worktrees directory ([`b196fd3`](https://github.com/FlameMida/agent-hud/commit/b196fd33db4f070c9d37d18c709c5c32f26f1a38))

### Other Changes

- use two-tone █░ default bar and refine quota separators (5h / 7d | 3P) ([`16b77b6`](https://github.com/FlameMida/agent-hud/commit/16b77b63c19f88ec4e139a0dc57215628ce3f0dd))

**Full Changelog**: [v1.0.0](https://github.com/FlameMida/agent-hud/commits/v1.0.0)
