# 显示留白统一与指标阈值变色对齐设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-25-01-agent-hud-v2-polish-and-distribution.md` 子项目 #1（对应原始反馈 #3「agy首行空的太多了,其他agent不会」、#4「到90%还没有变色」、#5「上下文与agy提供的上下文对不上，看看是什么问题」）。

统一四端默认顶部留白为紧贴分割线（消除 Agy 首行多余空行，同时确保零顶部留白下单/双行配置错误 `Notice` 不被垂直预算软上限抹除），并消除指标整数百分比显示与阈值变色判定之间的浮点取整错位。

**成功标准**：
1. 未显式配置 `layout.paddingTop` 时，Agy、Claude、Pi（含 `footer`/`below`/`above`）、Codex 与 `preview` 默认输出首行无前导空行（`PaddingTop == 0`），显式配置 `layout.paddingTop: 1..4` 时仍正常生效；在 `PaddingTop == 0` 且终端高度充裕或无界时，单行/双行正文叠加 `Notice`（及可选 Pi `ext` 行）仍完整保留 `Notice`，矮终端继续服从 `hardMax` 硬上限。
2. `context`、`quota`、`memory` 在默认或任意全整数阈值对下，凡界面显示达到 `warn` 或 `critical`（如 `89.5%–89.9%` 显示 `90%`），进度条与数值同步切换至对应语义色（`RoleWarn` / `RoleCritical`）；若该指标任一阈值显式带有小数，则整对阈值按原始钳位浮点精度单调比较。
3. 全量 Go 测试（含 `-race` 与架构边界测试）及 Pi 适配器测试通过。

## 非目标

- 不改动 Agy 上下文窗口与百分比计算口径（经排查与用户确认，保持现行 `cf7fd9c` / `c100a35` 物理窗口计算逻辑）。
- 不修改现有默认阈值数值（继续保持 `context: 60/85`、`quota: 60/90`、`memory: 75/90`）。
- 不涉及二进制安装路径/`PATH` 与静默自动更新（归属路线图子项目 #2）。
- 不移除 `layout.paddingTop` 配置项、不改变 `0..4` 校验范围，也不改变显式非 0 配置下 Pi `below`/`above` 的槽位抑制逻辑。

## 关键决策

- **全局默认 `DefaultPaddingTop = 0`**：用户明确决定四端全部统一为紧贴分割线；同步更新 `schemas/config.schema.json` 中 `#/$defs/layoutSpec/properties/paddingTop/default` 为 `0`，保留 `applyPiSlotPaddingPolicy` 以保护用户显式配置全局 `paddingTop > 0` 时的 Pi `below`/`above` 槽位。
- **同步修订 `ApplyVerticalBudget` 与 Pi `capCachedLinesForSync` 零跳高软上限（修订 `ADR-0011` 第 1 条）**：原 `ADR-0011` 的 `stableMax = max(normalHeight, extRows+1)` 依赖旧默认 `paddingTop=1` 让单行 HUD 的 `normalHeight >= 2`；默认归零后单行正文 `normalHeight == 1`（或双行带 `ext`）触发 `hudCapacity == 1` 会静默清空 `ir.Notice`。本次统一将 Go `ApplyVerticalBudget` 与 Pi `capCachedLinesForSync` 的软上限修正为 `stableMax = max(normalHeight, 1 + noticeRows + extRows)`，在 `normalHeight` 充裕时继续零跳高优先回收 `PaddingTop`/`RowGap`/末行，在极简 1–2 行下保证至少保留「1 行正文 + Notice + 可选 ext」，同时矮终端 `H > 0` 仍严格受 `hardMax` 约束（全域可行不变量 `hudHeight(ir) + extRows <= hardMax` 不变）。
- **阈值对级整数取整对齐与单调性保障**：用户确认保持默认阈值数值并对齐显示取整；为避免「小数 `warn` + 整数/`.0` `critical`」（如 `{warn: 89.6, critical: 90.0}`）按单阈值独立判定时 `89.5%` 低于 `warn` 却提前触发 `RoleCritical` 造成阈值倒挂，代理采用 **ThresholdPair 成对判定**：仅当 `pair.Warn` 与 `pair.Critical` 均为整数（含 `0`）时将钳位后的 `p` 取 `math.Round(p)` 比较，任一阈值含小数时整对均按原始钳位浮点 `p` 比较；同时 `thresholdColor` 复用与 `metric.go` 一致的 `[0, 100]` 异常值钳位（`NaN`/`±Inf`/`<0` 归 `0`），并将 `renderQuota` 统一改用 `effectiveRatioPct(q.Ratio)`。
- **Agy 上下文维持现状**：用户基于实测数据（物理窗口 `1,048,576` vs 自动压缩线 ~500k–512k）明确选择保持现行物理窗口口径，且已实测确认 Agy 自动压缩（`CHECKPOINT`）后 HUD 的 `ctx` 会立即按压缩后 prompt 重新计数。
- **不新建 ADR**：属于默认常量、对称软上限下界补正与局部比较精度修正，在交付提交与本 spec 中显式注明对 `ADR-0011` 第 1 条 `stableMax` 公式与 `2026-12-14-02` spec 默认 `paddingTop=1` 表述的修订即可。

## MODIFIED Requirements

### Requirement: 默认顶部留白归零与零留白下 Notice 保留（由默认 1 与 `max(normalHeight, extRows+1)` 改为默认 0 与 `max(normalHeight, 1+noticeRows+extRows)`）

When `layout.paddingTop` (and the active host's `hostOverrides.<host>.layout.paddingTop`) is unset, the layout builder SHALL resolve `LayoutIR.PaddingTop` to `0` across all hosts and preview modes so rendered ANSI output starts directly on Row 0 without a leading blank line; AND when enforcing the vertical budget soft limit (`ApplyVerticalBudget` and Pi `capCachedLinesForSync`), the minimum soft ceiling SHALL be `max(normalHeight, 1 + noticeRows + extRows)` so a `Notice` line is never silently discarded on 1-row or 2-row zero-top-padding HUDs unless constrained by the terminal hard limit `hardMax`.

#### Scenario: 未配置 paddingTop 时 Agy 与 Claude 渲染输出不含前导空行

- **GIVEN** 全局与工作区配置均未设置 `layout.paddingTop`（亦无 `hostOverrides.*.layout.paddingTop`）
- **WHEN** 分别对 `host=agy` 与 `host=claude` 执行 `Render`（以及 `preview`）
- **THEN** 输出文本不以空行（`\n`）开头，第一行即为首行状态栏内容，且 `ConfigService.Get("", "layout.paddingTop")` 返回 `"0"`，JSON Schema `#/$defs/layoutSpec/properties/paddingTop/default` 为 `0`

#### Scenario: 显式配置 layout.paddingTop 仍正常生效且受 Pi 槽位策略约束

- **GIVEN** 全局配置显式设置 `layout.paddingTop = 1`
- **WHEN** 分别渲染 `host=agy`、`host=pi (surface=footer)`、`host=pi (surface=below)` 以及显式配置 `hostOverrides.pi.layout.paddingTop = 1` 的 `host=pi (surface=below)`
- **THEN** `agy` 与 `pi (footer)` 输出 1 行前导空行；未显式覆写的 `pi (below)` 仍抑制为 `0` 行前导空行；显式覆写 `hostOverrides.pi.layout.paddingTop = 1` 的 `pi (below)` 恢复 1 行前导空行

#### Scenario: PaddingTop 为 0 时单行与双行 HUD 完整保留 Notice 且矮终端仍服从 hardMax

- **GIVEN** `PaddingTop == 0`、`RowGap == 0` 且存在配置告警 `Notice`（`noticeRows == 1`）
- **WHEN** 分别在无界高度（`heightBudget == 0`）和充裕高度（`heightBudget == 24`）下执行 `ApplyVerticalBudget`（`bodyRows == 1, ext=false/true` 及 `bodyRows == 2, ext=true`）与 Pi `capCachedLinesForSync`（`cachedHudNormalHeight == 1, cachedHudHasNotice == true, extRows == 0/1`），并在矮终端（`heightBudget == 8, reserved == 6, ext=true`，`hardMax == 2`）下执行 `ApplyVerticalBudget`
- **THEN** 无界与充裕高度下均完整保留至少 1 行正文 + `Notice`（及可见 `ext`），不静默清空 `Notice`；矮终端 `hardMax == 2` 且 `ext == true` 时仍严格满足 `hudHeight + extRows <= hardMax`（退至 1 行正文 + `ext`）

### Requirement: 指标阈值变色与显示取整百分比一致（由原始浮点比较改为全整数阈值对对齐取整值、含小数阈值对保持原始精度）

When assigning semantic color roles (`RoleOK`, `RoleWarn`, `RoleCritical`) to `context`, `quota`, and `memory` metrics, the layout engine SHALL extract the metric percentage via `effectiveRatioPct`, sanitize invalid/out-of-range percentages identically to metric formatting (`NaN`/`Inf`/`<0` clamped to `0`, `>100` clamped to `100`), apply `math.Round(pct)` before threshold comparison if and only if both `pair.Warn` and `pair.Critical` are integral values (including `0`), and compare raw clamped `pct` whenever either threshold in the pair has a fractional part so color transitions remain strictly monotonic (`Warn <= Critical`).

#### Scenario: 配额 89.5%–89.9% 显示 90% 时立即切换为 Critical 红色

- **GIVEN** 默认阈值 `quota = {warn: 60, critical: 90}`
- **WHEN** 渲染配额桶 `usedPct = 89.6`（及 `89.5`、`90.0`）与 `usedPct = 89.4`
- **THEN** `89.6`、`89.5` 与 `90.0` 均显示 `90%` 且实心进度条与百分比文本均着 `RoleCritical`（红）；`89.4` 显示 `89%` 且着 `RoleWarn`（橙黄）

#### Scenario: context、memory 及 warn 边界与非 HasPct 比例统一对齐

- **GIVEN** 默认阈值 `context = {warn: 60, critical: 85}`、`memory = {warn: 75, critical: 90}`、`quota = {warn: 60, critical: 90}`
- **WHEN** 渲染 `context` 为 `59.5%` / `84.5%` / `84.4%`、`memory` 为 `74.5%` / `89.5%`，以及仅提供 `Used=896, Limit=1000, HasLimit=true, HasPct=false` 的 `quota` 桶
- **THEN** `context 59.5%` 显示 `60%` 着 `RoleWarn`、`84.5%` 显示 `85%` 着 `RoleCritical`、`84.4%` 显示 `84%` 着 `RoleWarn`；`memory 74.5%` 着 `RoleWarn`、`89.5%` 着 `RoleCritical`；无 `HasPct` 的 `quota` 桶按 `89.6% → 90%` 着 `RoleCritical`

#### Scenario: 含小数阈值对保持原始精度不倒挂且异常浮点值安全钳位为 0

- **GIVEN** 用户分别配置 `thresholds.quota = {warn: 59.7, critical: 89.7}` 与混配小数/整数阈值 `{warn: 89.6, critical: 90.0}`
- **WHEN** 在 `{59.7, 89.7}` 下渲染 `usedPct = 89.6`、`89.7`、`59.6`、`NaN`、`+Inf`、`-Inf`、`-5`，以及在 `{89.6, 90.0}` 下渲染 `89.5`、`89.6`、`90.0`
- **THEN** `{59.7, 89.7}` 下 `89.6` 着 `RoleWarn`、`89.7` 着 `RoleCritical`、`59.6` 着 `RoleOK`，`NaN`/`±Inf`/`-5` 均安全钳位为 `0%`（无实心条、`"0%"` 文本着 `RoleOK`）；`{89.6, 90.0}` 下 `89.5` 着 `RoleOK`、`89.6` 着 `RoleWarn`、`90.0` 着 `RoleCritical`（无阈值倒挂与死区）
