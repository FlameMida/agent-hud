# 显示留白统一与指标阈值变色对齐设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-25-01-agent-hud-v2-polish-and-distribution.md` 子项目 #1（对应原始反馈 #3「agy首行空的太多了,其他agent不会」、#4「到90%还没有变色」、#5「上下文与agy提供的上下文对不上，看看是什么问题」）。

统一四端默认顶部留白为紧贴分割线（消除 Agy 首行多余空行），并消除指标整数百分比显示与阈值变色判定之间的浮点取整错位。

**成功标准**：
1. 未显式配置 `layout.paddingTop` 时，Agy、Claude、Pi（含 `footer`/`below`/`above`）、Codex 与 `preview` 默认输出首行无前导空行（`PaddingTop == 0`），显式配置 `layout.paddingTop: 1..4` 时仍正常生效。
2. `context`、`quota`、`memory` 在默认或任意整数阈值下，凡界面显示达到 `warn` 或 `critical`（如 `89.5%–89.9%` 显示 `90%`），进度条与数值同步切换至对应语义色（`RoleWarn` / `RoleCritical`）；显式小数阈值按原始精度判定。
3. 全量 Go 测试（含 `-race`）与 Pi 适配器测试通过。

## 非目标

- 不改动 Agy 上下文窗口与百分比计算口径（经排查与用户确认，保持现行 `cf7fd9c` / `c100a35` 物理窗口计算逻辑）。
- 不修改现有默认阈值数值（继续保持 `context: 60/85`、`quota: 60/90`、`memory: 75/90`）。
- 不涉及二进制安装路径/`PATH` 与静默自动更新（归属路线图子项目 #2）。
- 不移除 `layout.paddingTop` 配置项、不改变 `0..4` 校验范围，也不改变显式非 0 配置下 `ApplyVerticalBudget` 与 Pi `below`/`above` 的保护逻辑。

## 关键决策

- **全局默认 `DefaultPaddingTop = 0`**：用户明确决定四端全部统一为紧贴分割线；同步更新 `schemas/config.schema.json` 默认值为 `0`，保留 `applyPiSlotPaddingPolicy` 以保护用户显式配置全局 `paddingTop > 0` 时的 Pi `below`/`above` 槽位。
- **整数阈值对齐显示取整、小数阈值保留原始精度**：用户确认保持默认阈值数值并对齐显示取整；代理选定 `limit == math.Trunc(limit)` 分支规则并在 `thresholdColor` 内复用与 `metric.go` 一致的 `[0, 100]` 钳位逻辑，同时将 `renderQuota` 统一改用 `effectiveRatioPct(q.Ratio)`，避免比例来源差异导致漏算。
- **Agy 上下文维持现状**：用户基于实测数据（物理窗口 `1,048,576` vs 自动压缩线 ~500k–512k）明确选择保持现行物理窗口口径，且已实测确认 Agy 自动压缩（`CHECKPOINT`）后 HUD 的 `ctx` 会立即按压缩后 prompt 重新计数。
- **不新建 ADR**：属于默认常量与局部比较精度修正，完全可逆且无跨架构取舍（在交付提交中注明修订 `ADR-0011` 中关于默认 `paddingTop=1` 的表述）。

## MODIFIED Requirements

### Requirement: 默认顶部留白归零（由默认 1 改为默认 0）

When `layout.paddingTop` (and the active host's `hostOverrides.<host>.layout.paddingTop`) is unset, the layout builder SHALL resolve `LayoutIR.PaddingTop` to `0` across all hosts and preview modes so rendered ANSI output starts directly on Row 0 without a leading blank line.

#### Scenario: 未配置 paddingTop 时 Agy 与 Claude 渲染输出不含前导空行

- **GIVEN** 全局与工作区配置均未设置 `layout.paddingTop`（亦无 `hostOverrides.*.layout.paddingTop`）
- **WHEN** 分别对 `host=agy` 与 `host=claude` 执行 `Render`（以及 `preview`）
- **THEN** 输出文本不以空行（`\n`）开头，第一行即为首行状态栏内容，且 `ConfigService.Get` 展示的 `layout.paddingTop` 默认值为 `0`

#### Scenario: 显式配置 layout.paddingTop 仍正常生效且受垂直预算与 Pi 槽位策略约束

- **GIVEN** 全局配置显式设置 `layout.paddingTop = 1`
- **WHEN** 分别渲染 `host=agy`、`host=pi (surface=footer)`、`host=pi (surface=below)` 以及显式配置 `hostOverrides.pi.layout.paddingTop = 1` 的 `host=pi (surface=below)`
- **THEN** `agy` 与 `pi (footer)` 输出 1 行前导空行；未显式覆写的 `pi (below)` 仍抑制为 `0` 行前导空行；显式覆写 `hostOverrides.pi.layout.paddingTop = 1` 的 `pi (below)` 恢复 1 行前导空行

### Requirement: 指标阈值变色与显示取整百分比一致（由原始浮点比较改为整数阈值对齐取整值）

When assigning semantic color roles (`RoleOK`, `RoleWarn`, `RoleCritical`) to `context`, `quota`, and `memory` metrics, the layout engine SHALL sanitize invalid/out-of-range percentages identically to metric formatting (`NaN`/`Inf`/`<0` clamped to `0`, `>100` clamped to `100`), evaluate integer thresholds against `math.Round(pct)` so displayed integer percentages always match their threshold color, and evaluate non-integer thresholds against raw clamped `pct`.

#### Scenario: 配额 89.5%–89.9% 显示 90% 时立即切换为 Critical 红色

- **GIVEN** 默认阈值 `quota = {warn: 60, critical: 90}`
- **WHEN** 渲染配额桶 `usedPct = 89.6`（及 `89.5`、`90.0`）与 `usedPct = 89.4`
- **THEN** `89.6`、`89.5` 与 `90.0` 均显示 `90%` 且进度条与百分比着 `RoleCritical`（红）；`89.4` 显示 `89%` 且着 `RoleWarn`（橙黄）

#### Scenario: context、memory 及 warn 边界与非 HasPct 比例统一对齐

- **GIVEN** 默认阈值 `context = {warn: 60, critical: 85}`、`memory = {warn: 75, critical: 90}`、`quota = {warn: 60, critical: 90}`
- **WHEN** 渲染 `context` 为 `59.5%` / `84.5%` / `84.4%`、`memory` 为 `74.5%` / `89.5%`，以及仅提供 `Used=896, Limit=1000, HasLimit=true, HasPct=false` 的 `quota` 桶
- **THEN** `context 59.5%` 显示 `60%` 着 `RoleWarn`、`84.5%` 显示 `85%` 着 `RoleCritical`、`84.4%` 显示 `84%` 着 `RoleWarn`；`memory 74.5%` 着 `RoleWarn`、`89.5%` 着 `RoleCritical`；无 `HasPct` 的 `quota` 桶按 `89.6% → 90%` 着 `RoleCritical`

#### Scenario: 显式小数阈值保留原始浮点精度且异常浮点值不误报红

- **GIVEN** 用户显式配置 `thresholds.quota = {warn: 59.7, critical: 89.7}`
- **WHEN** 渲染 `usedPct = 89.6`、`89.7`、`59.6`、`NaN`、`+Inf`、`-5`
- **THEN** `89.6` 着 `RoleWarn`、`89.7` 着 `RoleCritical`、`59.6` 着 `RoleOK`；`NaN`、`+Inf`、`-5` 均安全钳位为 `0` 着 `RoleOK`
