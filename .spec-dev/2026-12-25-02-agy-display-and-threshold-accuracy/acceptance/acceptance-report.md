# Acceptance Report: agy-display-and-threshold-accuracy

> Time: 2026-12-25T10:52:00+08:00 | Trigger: 询问门 | Scope: A1–A6 全量代验 + 全量回归套件
> Spec: `.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/spec/agy-display-and-threshold-accuracy-design.md`
> Prototype: 不适用（纯终端 HUD 留白与语义色修正，无界面定稿）
> Runtime: 候选分支 `plan/2026-12-25-02-agy-display-and-threshold-accuracy`（提交 `ecc1129`），`CGO_ENABLED=0` 本地静态编译二进制 `./cmd/agent-hud` + 隔离 `HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME` + `TERM=xterm-256color` / `COLORTERM=truecolor` / `COLUMNS=120`；并结合全量 Go/Pi 自动化测试套件

## Result

**通过**（A1–A6 全部 `pass`；全量回归 `go vet ./...`、`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./...` 33 包 800 项、`CGO_ENABLED=0 go test -shuffle=on -count=1 ./...` 33 包 800 项、`node --test adapters/pi/__tests__/*.test.ts` 30 项均通过）。

## Checklist

| 行为 / 检查项 | 怎么看 | 预期 | 实际 | 状态 | 证据 |
|---|---|---|---|---|---|
| A1 未配置 `paddingTop` 首行无前导空行 | 隔离目录运行 `render --host agy`、`render --host claude`、`preview --preset compact --width 120`、`config get layout.paddingTop` 并核对 `schemas/config.schema.json` | 不以 `\n` 开头，首行即状态栏正文；`config get` 返回 `"0"`；Schema default 为 `0` | `agy`：`exit=0 startsWithNL=False lineCount=1 line0='  Gemini 4 │ ctx ░░░░░░░░░░ 1% (10k/1M) │ ...'`；`claude`：`exit=0 startsWithNL=False lineCount=1`；`preview compact`：`exit=0 startsWithNL=False lineCount=2`；`config get`=`'0'`；`schemaDefault=0` | pass | 本次 CLI 实测 + `TestDefaultPaddingTopZeroAndSchemaDefault` / `TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine` |
| A2 显式 `layout.paddingTop=1` 与 Pi `below` 槽位保护 | 写入全局 `{"layout":{"paddingTop":1}}` 渲染 `agy`/`pi(footer)`/`pi(below)`；再加 `hostOverrides.pi.layout.paddingTop=1` 渲染 `pi(below)` | `agy` 与 `pi(footer)` 含前导空行；未覆写 `pi(below)` 无前导空行；覆写后 `pi(below)` 恢复前导空行 | `agy`: `startsWithNL=True lineCount=2`；`pi(footer)`: `startsWithNL=True lineCount=2`；`pi(below)` 未覆写: `startsWithNL=False lineCount=1`；`pi(below)` 覆写: `startsWithNL=True lineCount=2` | pass | 本次 CLI 实测 + `TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed` + `daemon_ipc_e2e.test.ts` |
| A3 `PaddingTop=0` 保留 Notice 与矮终端 `hardMax` | 损坏 `config.jsonc` 下运行单行 `render --host claude`，并核对 Go `ApplyVerticalBudget` 与 Pi `capCachedLinesForSync` 边界测试 | 充裕/无界高度保留正文 + `Notice`（及可选 `ext`）；矮终端 `H=8, res=6, ext=true` 退至 1 行正文 + `ext` | 损坏配置单行 `claude`：`exit=0 startsWithNL=False lineCount=2 lines=['  Opus 4.6 │ ctx ░░░░░░░░░░ 0% │ ...', '  ⚠ Config error, using defaults. Type /agent-hud to fix config.']`；Go 5 项子用例与 Pi `termRows=24/8` 用例全绿 | pass | 本次 CLI 实测 + `TestApplyVerticalBudgetZeroPaddingTopPreservesNotice` + `extension_ui.test.ts` |
| A4 配额 `89.5%–89.9%` 显示 `90%` 即切换 Critical 红色 | `render --host agy` 传入 `remaining_fraction` `0.104`/`0.105`/`0.100`/`0.106` 检查文本与 TrueColor SGR | `89.6%`/`89.5%`/`90.0%` 显示 `90%` 且带 Critical 红色（`38;2;247;118;142`）；`89.4%` 显示 `89%` 且带 Warn 橙黄（`38;2;224;175;104`） | `89.6%`/`89.5%`/`90.0%`：`plain='Gemini 5h █████████░ 90%' sgr(crit=True warn=False ok=False)`；`89.4%`：`plain='Gemini 5h █████████░ 89%' sgr(crit=False warn=True ok=False)` | pass | 本次 CLI 实测 + `TestQuotaThresholdColorMatchesRoundedDisplay` |
| A5 `context`/`memory`/warn 边界与分数型 `quota` 对齐 | `render --host claude` 测试 `context` `59.5%`/`84.5%`/`84.4%`，并核对 `memory`（`74.5%`/`89.5%`）与无 `HasPct` 的 `quota`（`896/1000`）布局边界测试 | `context` `60%`=Warn、`85%`=Critical、`84%`=Warn；`memory` `75%`=Warn、`90%`=Critical；无 `HasPct` `quota` `90%`=Critical | CLI：`ctx 59.5%`→`60% warn=True`、`ctx 84.5%`→`85% crit=True`、`ctx 84.4%`→`84% warn=True`；`TestContextMemoryWarnAndFractionQuotaThresholdAlignment` 全部子用例通过 | pass | 本次 CLI 实测 + `TestContextMemoryWarnAndFractionQuotaThresholdAlignment` |
| A6 含小数阈值对与混配阈值单调不倒挂、异常浮点钳位为 `0%` | 配置 `{59.7, 89.7}` 与 `{89.6, 90.0}` 实测 CLI `89.5%`/`89.6%`/`89.7%`/`90.0%`/`59.6%`，并核对 `NaN`/`±Inf`/`-5` 布局边界测试 | `{59.7, 89.7}` 下 `89.6`=Warn、`89.7`=Critical、`59.6`=OK；`{89.6, 90.0}` 下 `89.5`=OK、`89.6`=Warn、`90.0`=Critical；异常浮点=`0%` `RoleOK` | CLI `{59.7, 89.7}`：`89.6%`→`warn=True`、`89.7%`→`crit=True`、`59.6%`→`ok=True`；CLI `{89.6, 90.0}`：`89.5%`→`ok=True`、`89.6%`→`warn=True`、`90.0%`→`crit=True`；`TestFractionalThresholdsAndInvalidPctClamping` 全绿 | pass | 本次 CLI 实测 + `TestFractionalThresholdsAndInvalidPctClamping` |

## Gaps / Findings

无阻塞或功能缺陷。

## Not Covered

- 未在真实外部 Agy / Claude Code / Pi / Codex 宿主终端界面做人工视觉截屏（已通过真实 `CGO_ENABLED=0` CLI 二进制 ANSI 原始字节输出与 Pi 适配器全量 30 项测试验证）。
