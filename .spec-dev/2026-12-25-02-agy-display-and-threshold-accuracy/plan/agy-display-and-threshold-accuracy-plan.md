# 显示留白统一与指标阈值变色对齐 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：将 `agent-hud` 默认顶部留白归零（消除 Agy 首行多余空行、统一四端紧贴分割线并修正零留白下的 `Notice` 垂直软上限），并使 `context`、`quota`、`memory` 的阈值变色判定与显示取整百分比严格对齐且单调无倒挂。

**Spec**：`.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/spec/agy-display-and-threshold-accuracy-design.md`

**非目标与全局约束**：
- 不改动 Agy 上下文窗口与百分比计算口径（保持现行 `cf7fd9c` / `c100a35` 物理窗口计算逻辑）。
- 不修改现有默认阈值数值（保持 `context: 60/85`、`quota: 60/90`、`memory: 75/90`）。
- 不移除 `layout.paddingTop`（`0..4`）显式配置能力，也不移除 `applyPiSlotPaddingPolicy` 对用户显式设置全局 `paddingTop > 0` 时 Pi `below`/`above` 槽位的保护逻辑。
- 严守六边形单向依赖（`internal/arch_test.go`：`domain` 含 `_test.go` 严格零 IO / 零 `os` / 零 `io/fs` / 零 `adapter` 导入）、根包内嵌门禁（`pi_embed_arch_test.go`）、无 `init()`、`CGO_ENABLED=0` 静态单二进制与 `render`/`hook` 恒退出码 `0`。

**架构与关键取舍**：
- 将 `config.DefaultPaddingTop` 与 `schemas/config.schema.json`（`#/$defs/layoutSpec/properties/paddingTop/default`）默认值统一下调为 `0`，并同步修订 `ApplyVerticalBudget`（`internal/domain/layout/builder.go:623`）与 Pi `capCachedLinesForSync`（`adapters/pi/extension.ts:261`）的零跳高软上限为 `max(normalHeight, 1 + noticeRows + extRows)`，防止单/双行零留白 HUD 静默丢弃 `Notice`（修订 `ADR-0011` 第 1 条软上限公式，见 spec「关键决策」）。
- 在 `domain/layout` 的 `thresholdColor` 中复用与 `metric.go` 一致的 `[0, 100]` 异常值钳位，并以 `ThresholdPair` 成对粒度判定取整模式（仅当 `pair.Warn` 与 `pair.Critical` 均为整数时取 `math.Round(p)`，任一含小数时整对按原始钳位浮点 `p` 比较以保证单调不倒挂），同时将 `renderQuota` 统一改用 `effectiveRatioPct(q.Ratio)`。
- 两个任务相互独立、无前置依赖，分别形成可独立验证的垂直闭环。

**界面定稿**：无

**测试命令**：

- 单个测试：`go test -v ./<pkg> -run '<TestName>'`（Pi 适配器：`node --test adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
- 受影响范围：`go test -race -count=1 ./internal ./internal/domain/config/... ./internal/domain/layout/... ./internal/adapter/outbound/emitter/ansi/... ./internal/app/... ./internal/adapter/inbound/cli/... ./internal/adapter/inbound/tui/... && node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts adapters/pi/__tests__/extension_ui.test.ts`
- 全量：`go vet ./... && CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 全局默认顶部留白归零、零留白 Notice 软上限修正与全宿主同步 | — | — | `config.DefaultPaddingTop == 0`, `Profile.EffectivePaddingTop() int`, `schemas/config.schema.json` (`#/$defs/layoutSpec/properties/paddingTop/default == 0`), `layout.ApplyVerticalBudget(*LayoutIR, int, int, bool)`, `adapters/pi/extension.ts` (`capCachedLinesForSync`) |
| T02 指标阈值变色对齐显示取整百分比与配额比例统一 | — | — | `layout.Builder.Build(hud.CanonicalState, config.Profile, int) LayoutIR` 中 `context`/`quota`/`memory` 语义色契约 |

### 任务 1：全局默认顶部留白归零、零留白 Notice 软上限修正与全宿主同步

**交付与验证**：将全局默认 `PaddingTop` 由 `1` 改为 `0` 并同步 JSON Schema，同时将 Go `ApplyVerticalBudget` 与 Pi `capCachedLinesForSync` 的零跳高软上限修正为 `max(normalHeight, 1 + noticeRows + extRows)`，确保所有宿主与 `preview` 默认无前导空行、单/双行零留白下完整保留配置错误 `Notice`、显式配置与 Pi `below`/`above` 槽位保护行为不变。覆盖 spec `MODIFIED Requirement: 默认顶部留白归零与零留白下 Notice 保留` 全部 3 个 Scenario。

**文件**：

- 修改：`internal/domain/config/profile.go`（`DefaultPaddingTop`、`EffectivePaddingTop` 注释）
- 修改：`schemas/config.schema.json`（`#/$defs/layoutSpec/properties/paddingTop/default`）
- 修改：`internal/domain/layout/builder.go`（`ApplyVerticalBudget` L623 `stableMax`）
- 修改：`adapters/pi/extension.ts`（`capCachedLinesForSync` L261 `stableMax`）
- 测试：`internal/domain/config/phase3_config_test.go`、`internal/domain/layout/phase3_layout_test.go`、`internal/app/phase3_app_test.go`、`internal/adapter/outbound/emitter/ansi/emitter_test.go`、`internal/adapter/inbound/cli/preview_cli_test.go`、`internal/adapter/inbound/cli/render_cli_test.go`、`internal/adapter/inbound/cli/doctor_cli_test.go`、`internal/adapter/inbound/tui/phase3_tui_test.go`、`adapters/pi/__tests__/daemon_ipc_e2e.test.ts`、`adapters/pi/__tests__/extension_ui.test.ts`

**接口**：

- 消费：—
- 产出：`config.DefaultPaddingTop == 0`、`Profile.EffectivePaddingTop() int`（未显式配置时返回 `0`）、`schemas.ConfigSchemaJSON` 中 `$defs.layoutSpec.properties.paddingTop.default == 0`、`layout.ApplyVerticalBudget(*LayoutIR, int, int, bool)`（`stableMax = max(normalHeight, 1 + noticeRows + extRows)`）、`adapters/pi/extension.ts`（同步镜像 `stableMax`）

- [x] **步骤 1：写失败测试**

  新增对应 3 个 Scenario 的失败测试（严禁在 `domain/*_test.go` 中导入 `os` 或 `io/fs`）：
  1. `internal/domain/config/phase3_config_test.go` 新增 `TestDefaultPaddingTopZeroAndSchemaDefault`：
     - 断言 `config.DefaultPaddingTop == 0`、零值 `config.Profile{}.EffectivePaddingTop() == 0`；
     - 仅导入 `"github.com/FlameMida/agent-hud/schemas"` 解析内存字节 `schemas.ConfigSchemaJSON`，定位 `$defs.layoutSpec.properties.paddingTop.default`，断言其存在且数值为 `0`。
  2. `internal/app/phase3_app_test.go` 新增 `TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine` 与 `TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed`：
     - Scenario 1：未配置 `layout.paddingTop` 时，分别对 `host=agy`、`host=claude` 执行 `RenderService.RenderWithMeta` 及 `PreviewService.Preview`，断言输出不以 `"\n"` 开头、第一行即为状态栏正文，且 `ConfigService.Get("", "layout.paddingTop")` 返回字符串 `"0"`。
     - Scenario 2：全局配置显式写入 `{"layout":{"paddingTop":1}}`，分别渲染 `host=agy`、`host=pi (surface=footer)`、`host=pi (surface=below)`；再写入 `{"layout":{"paddingTop":1},"hostOverrides":{"pi":{"layout":{"paddingTop":1}}}}` 渲染 `host=pi (surface=below)`。断言 `agy` 与 `pi (footer)` 以 `"\n"` 开头（`HudNormalHeight == 2`），未显式覆写的 `pi (below)` 不以 `"\n"` 开头（`HudNormalHeight == 1`），显式覆写后的 `pi (below)` 恢复以 `"\n"` 开头（`HudNormalHeight == 2`）。
  3. `internal/domain/layout/phase3_layout_test.go` 新增 `TestApplyVerticalBudgetZeroPaddingTopPreservesNotice`：
     - Scenario 3（Go 侧）：在 `PaddingTop=0, RowGap=0, Notice="Config error"` 下测试 `(H=0, body=1, ext=false)`、`(H=24, res=6, body=1, ext=false)`、`(H=24, res=6, body=1, ext=true)`、`(H=24, res=6, body=2, ext=true)` 均保留 `ir.Notice != ""` 且 `len(ir.Rows) >= 1`；并测试矮终端 `(H=8, res=6, body=1, ext=true)`（`hardMax=2`）退至 `len(ir.Rows)==1, ir.Notice==""` 满足 `hudHeight+extRows <= 2`。
  4. `adapters/pi/__tests__/extension_ui.test.ts` 新增 `zero-paddingTop single-row HUD with Notice preserves Notice in sync cap`：
     - Scenario 3（Pi 侧）：缓存帧为 `lines=["R0", "⚠ Config error"], hudNormalHeight=1, hudHasNotice=true`，在 `termRows=24` 下测试无 `ext` 输出 `["R0", "⚠ Config error"]`、有可见 `ext` 输出 `["R0", "⚠ Config error", "EXT_VISIBLE"]`，而矮终端 `termRows=8` 且有可见 `ext` 时（`hardMax=2`）退至 `["R0", "EXT_VISIBLE"]`。

- [x] **步骤 2：确认有效红**

  运行：
  `go test -v ./internal/domain/config -run TestDefaultPaddingTopZeroAndSchemaDefault && go test -v ./internal/domain/layout -run TestApplyVerticalBudgetZeroPaddingTopPreservesNotice && go test -v ./internal/app -run "TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine|TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed" && node --test --test-name-pattern "zero-paddingTop single-row HUD with Notice" adapters/pi/__tests__/extension_ui.test.ts`
  预期：4 组测试全部在目标断言失败——`DefaultPaddingTop` 为 `1`、Schema `$defs.layoutSpec.properties.paddingTop.default` 为 `1`、`agy`/`claude` 输出以 `"\n"` 开头、`ConfigService.Get` 返回 `"1"`、`ApplyVerticalBudget` 与 Pi `capCachedLinesForSync` 在 `body=1, top=0` 时清空了 `Notice`。

- [x] **步骤 3：最小实现与既有测试同步**

  1. 修改 `internal/domain/config/profile.go`：将 `DefaultPaddingTop` 由 `1` 改为 `0`，更新 `EffectivePaddingTop` 注释为 `(default 0)`。
  2. 修改 `schemas/config.schema.json`：将 `#/$defs/layoutSpec/properties/paddingTop/default`（L73）由 `1` 改为 `0`。
  3. 修改 `internal/domain/layout/builder.go`（L623）：将 `stableMax := max(normalHeight, extRows+1)` 改为 `stableMax := max(normalHeight, 1+noticeRows+extRows)`。
  4. 修改 `adapters/pi/extension.ts`（L261）：将 `const stableMax = Math.max(cachedHudNormalHeight, extRows + 1);` 改为 `const stableMax = Math.max(cachedHudNormalHeight, 1 + (cachedHudHasNotice ? 1 : 0) + extRows);`。
  5. 同步 7 处依赖旧默认 `paddingTop=1` 的既有回归测试断言（不削弱宽度、缩进、零拆行、显式配置与 Pi 保护断言）：
     - `internal/app/phase3_app_test.go`（L144-L176：`lines100` 首行为正文行且带 2 空格左缩进；**L302-L305**：先 `strings.TrimSuffix(..., "\n")` 再校验 `noSpaceLines[0]` 带 2 空格而非 8 空格，防止断言退化为空串检查）；
     - `internal/adapter/outbound/emitter/ansi/emitter_test.go`（L244-L345：默认 `100` 列 1 行正文、`asym` 首行索引 `0`、极窄宽度 1 行零拆行、`80` 列 5 语言 3 行正文且 Row 2 位于 `lines80[1]`；补充显式 `PaddingTop=1` 仍输出前导空行的断言）；
     - `internal/adapter/inbound/cli/preview_cli_test.go`（L19-L50：`wantLines` 分别为 `3/3/2/1/1`，首行非空）；
     - `internal/adapter/inbound/cli/render_cli_test.go`（L79-L83：首行即为非空状态栏内容，无前导空行）；
     - `internal/adapter/inbound/cli/doctor_cli_test.go`（L53-L56：`compact` 渲染 2 行正文且首行非空；同时确认 L90-L102 损坏配置 Notice 断言继续通过）；
     - `internal/adapter/inbound/tui/phase3_tui_test.go`（L110, L126-L130：`paddingTop` 从默认 `0` 按 4 次 `KeyRight` 到 `4`）；
     - `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`（L220-L275：`footer` 默认无前导空行且 `hudNormalHeight == 1`，补充写入全局 `layout.paddingTop: 1` 后 `footer` 恢复前导空行而 `below` 仍抑制、显式 `hostOverrides.pi.layout.paddingTop: 1` 恢复 `below` 前导空行）。

- [x] **步骤 4：确认绿并跑快检**

  运行：
  `go test -v ./internal/domain/config -run TestDefaultPaddingTopZeroAndSchemaDefault && go test -v ./internal/domain/layout -run "TestApplyVerticalBudgetZeroPaddingTopPreservesNotice|TestApplyVerticalBudgetSevenBoundariesAndDurationDenoise" && go test -v ./internal/app -run "TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine|TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed|TestRenderServiceRealWidthPiSlotAndRenderFallbackZeroDiskZeroAppLock" && go test -v ./internal/adapter/outbound/emitter/ansi -run TestANSIRealBuilderMarginsSingleLineAndFiveLanguages80Col && go test -v ./internal/adapter/inbound/cli -run "TestPreviewPresetsAndInvalidFlagExitCode|TestNormalizeClaudeAndAgyOppositeQuotaAndWidth|TestDoctorAndRenderReportBlockedWorkspaceCustomCommand" && go test -v ./internal/adapter/inbound/tui -run TestStudioScopedInheritBaseSwitchLongUiTreeJSONAndTinyViewport16x10 && node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts adapters/pi/__tests__/extension_ui.test.ts && go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：上述全部具名测试（每包均有真实用例执行，零静默跳过）、Pi 测试、`go vet ./...` 与架构边界测试全部通过。

- [x] **步骤 5：提交**

  `git commit -m "fix(T01): set DefaultPaddingTop to 0 and preserve Notice on zero-top HUDs"`

红转绿记录：先行红绿。红：`TestDefaultPaddingTopZeroAndSchemaDefault`（`DefaultPaddingTop=1`、`EffectivePaddingTop()=1`、schema `default=1`）、`TestApplyVerticalBudgetZeroPaddingTopPreservesNotice`（4 组无界/充裕高度子用例均清空 `Notice`）、`TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine`（`agy`/`claude` 渲染与预览以 `\n` 开头、`ConfigService.Get` 为 `"1"`）、Pi `zero-paddingTop single-row HUD with Notice preserves Notice in sync cap`（`termRows=24` 丢弃 `⚠ Config error`）。绿：上述目标测试、7 处同步回归测试、`go vet ./...` 与 `TestASTArchitectureBoundaries` 全部通过（提交见 T01 commit）。

---

### 任务 2：指标阈值变色对齐显示取整百分比与配额比例统一

**交付与验证**：在 `domain/layout` 统一用 `effectiveRatioPct` 提取 `context`/`quota`/`memory` 百分比，并在 `thresholdColor` 中先将非法/越界浮点安全钳位至 `[0, 100]`，以 `ThresholdPair` 成对粒度判定取整模式（全整数阈值对用 `math.Round(p)` 对齐显示取整；任一阈值含小数时整对按原始钳位浮点 `p` 单调比较），确保界面显示达到阈值（如 `89.6% → 90%`）即同步变色且混配小数/整数阈值绝不倒挂。覆盖 spec `MODIFIED Requirement: 指标阈值变色与显示取整百分比一致` 全部 3 个 Scenario。

**文件**：

- 修改：`internal/domain/layout/segments.go`（`renderQuota`、`thresholdColor`，新增私有辅助 `clampMetricPct` / `isIntegralFloat`）
- 测试：`internal/domain/layout/threshold_color_test.go`（新建）

**接口**：

- 消费：—
- 产出：`layout.Builder.Build(state hud.CanonicalState, profile config.Profile, widthBudget int) LayoutIR` 中 `context`、`quota`、`memory` 段各进度条实心块与数值 `Span.Role` 语义色契约

- [x] **步骤 1：写失败测试**

  新建 `internal/domain/layout/threshold_color_test.go`，通过公共边界 `layout.NewBuilder(nil).Build(state, prof, 120)` 编写 3 个 Scenario 具名测试（测试辅助函数按 `metric.go` 真实渲染语义提取语义色：`filled > 0` 时同时断言实心 `SpanBar`（非 `RoleSeparator` 空轨）与百分比 `SpanText` 均着目标色；`pct == 0` 即 `filled == 0` 时断言无实心 `SpanBar`、空轨着 `RoleSeparator` 且 `"0%"` `SpanText` 着 `RoleOK`）：
  1. `TestQuotaThresholdColorMatchesRoundedDisplay`：
     - 使用默认阈值 `quota = {warn: 60, critical: 90}`；
     - 依次传入 `usedPct = 89.6`、`89.5`、`90.0`、`89.4`；
     - 断言 `89.6`/`89.5`/`90.0` 文本均为 `"90%"` 且实心 `SpanBar` 与百分比 `SpanText` 均着 `layout.RoleCritical`；`89.4` 文本为 `"89%"` 且着 `layout.RoleWarn`。
  2. `TestContextMemoryWarnAndFractionQuotaThresholdAlignment`：
     - 使用默认阈值 `context = {warn: 60, critical: 85}`、`memory = {warn: 75, critical: 90}`、`quota = {warn: 60, critical: 90}`；
     - 断言 `context 59.5%` 文本 `"60%"` 着 `layout.RoleWarn`、`84.5%` 文本 `"85%"` 着 `layout.RoleCritical`、`84.4%` 文本 `"84%"` 着 `layout.RoleWarn`；
     - 断言 `memory 74.5%` 着 `layout.RoleWarn`、`89.5%` 着 `layout.RoleCritical`；
     - 断言无 `HasPct` 仅带 `Used: 896, Limit: 1000, HasLimit: true` 的 `quota` 桶文本 `"90%"` 且着 `layout.RoleCritical`。
  3. `TestFractionalThresholdsAndInvalidPctClamping`：
     - 用例 A：显式配置 `thresholds.quota = {warn: 59.7, critical: 89.7}`，断言 `89.6` 着 `layout.RoleWarn`、`89.7` 着 `layout.RoleCritical`、`59.6` 着 `layout.RoleOK`；`math.NaN()`、`math.Inf(1)`、`math.Inf(-1)`、`-5` 均显示 `"0%"`、无实心 `SpanBar` 且 `"0%"` 文本着 `layout.RoleOK`；
     - 用例 B（单调性防倒挂）：显式配置混配阈值 `thresholds.quota = {warn: 89.6, critical: 90.0}`，断言 `89.5` 着 `layout.RoleOK`、`89.6` 着 `layout.RoleWarn`、`90.0` 着 `layout.RoleCritical`。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal/domain/layout -run "TestQuotaThresholdColorMatchesRoundedDisplay|TestContextMemoryWarnAndFractionQuotaThresholdAlignment|TestFractionalThresholdsAndInvalidPctClamping"`
  预期：3 个测试均在目标断言处失败——`89.6`/`89.5` 返回 `RoleWarn` 而非 `RoleCritical`、`context 59.5%/84.5%` 与无 `HasPct` 的 `quota` 桶色阶偏低、`+Inf` 误判 `RoleCritical`。

- [x] **步骤 3：最小实现**

  修改 `internal/domain/layout/segments.go`：
  1. `renderQuota`（约 L424）：将 `thresholdColor(q.Ratio.UsedPct, rc.thresholds.Quota)` 改为 `thresholdColor(effectiveRatioPct(q.Ratio), rc.thresholds.Quota)`。
  2. 在 `thresholdColor` 附近新增私有辅助函数并更新 `thresholdColor`：
     ```go
     func clampMetricPct(pct float64) float64 {
         if pct < 0 || math.IsNaN(pct) || math.IsInf(pct, 0) {
             return 0
         }
         if pct > 100 {
             return 100
         }
         return pct
     }

     func isIntegralFloat(v float64) bool {
         return v == math.Trunc(v)
     }

     func thresholdColor(pct float64, pair config.ThresholdPair) ColorRole {
         p := clampMetricPct(pct)
         if isIntegralFloat(pair.Warn) && isIntegralFloat(pair.Critical) {
             p = math.Round(p)
         }
         if pair.Critical > 0 && p >= pair.Critical {
             return RoleCritical
         }
         if pair.Warn > 0 && p >= pair.Warn {
             return RoleWarn
         }
         return RoleOK
     }
     ```

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/domain/layout -run "TestQuotaThresholdColorMatchesRoundedDisplay|TestContextMemoryWarnAndFractionQuotaThresholdAlignment|TestFractionalThresholdsAndInvalidPctClamping" && go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "fix(T02): align metric threshold colors with rounded display percentage"`

红转绿记录：先行红绿。红：`TestQuotaThresholdColorMatchesRoundedDisplay`（`89.6`/`89.5` 均返回 `RoleWarn` 而非 `RoleCritical`）、`TestContextMemoryWarnAndFractionQuotaThresholdAlignment`（`context 59.5%`/`84.5%`、`memory 74.5%`/`89.5%`、无 `HasPct` 的 `quota 896/1000` 色阶偏低）、`TestFractionalThresholdsAndInvalidPctClamping`（`+Inf` 误判 `RoleCritical`）。绿：全部 27 个子用例、`go vet ./...` 与 `TestASTArchitectureBoundaries` 通过（提交见 T02 commit）。

## 执行记录

- **工作区路径**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-25-02-agy-display-and-threshold-accuracy`
- **分支**：`plan/2026-12-25-02-agy-display-and-threshold-accuracy`（基于 `main` 提交 `3128674`）
- **偏差**：无
- **任务外发现**：独立审查提示既有测试 `internal/adapter/inbound/cli/preview_cli_test.go`（L31-L38）与 `internal/adapter/inbound/cli/render_cli_test.go`（L55-L64）原本传入未隔离 `HOME`/`XDG_CONFIG_HOME` 的 `env`（非本次引入），若本机 `~/.config/agent-hud/config.jsonc` 显式配置了 `layout.paddingTop > 0` 会影响本地测试隔离性；不在本计划范围内改动。
- **独立审查**：已派只读子代理审查 `3128674...HEAD` 全量变更，结果高 0 / 中 0 / 低 0。
- **回归与验收**：
  - 全量回归通过：`go vet ./...`、`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./...`（33 包 800 项）、`CGO_ENABLED=0 go test -shuffle=on -count=1 ./...`（33 包 800 项）、`node --test adapters/pi/__tests__/*.test.ts`（30 项）。
  - A1–A6 全量代验通过，详见 `.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/acceptance/acceptance-report.md`。
- **Requirement 对账**：
  - `MODIFIED Requirement: 默认顶部留白归零与零留白下 Notice 保留` → T01（`000e39d`），测试：`TestDefaultPaddingTopZeroAndSchemaDefault`、`TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine`、`TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed`、`TestApplyVerticalBudgetZeroPaddingTopPreservesNotice`、Pi `zero-paddingTop single-row HUD with Notice preserves Notice in sync cap` 及 7 处既有回归同步 → **已交付**
  - `MODIFIED Requirement: 指标阈值变色与显示取整百分比一致` → T02（`ecc1129`），测试：`TestQuotaThresholdColorMatchesRoundedDisplay`、`TestContextMemoryWarnAndFractionQuotaThresholdAlignment`、`TestFractionalThresholdsAndInvalidPctClamping` → **已交付**
- **交付方式**：本地合并到 `main`，同步更新 Roadmap 子项目 #1 为 `delivered` 并清理隔离 worktree（用户询问门已授权）。
