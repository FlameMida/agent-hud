# 显示留白统一与指标阈值变色对齐 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：将 `agent-hud` 默认顶部留白归零（消除 Agy 首行多余空行并统一四端紧贴分割线），并使 `context`、`quota`、`memory` 的阈值变色判定与显示取整百分比严格对齐。

**Spec**：`.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/spec/agy-display-and-threshold-accuracy-design.md`

**非目标与全局约束**：
- 不改动 Agy 上下文窗口与百分比计算口径（保持现行 `cf7fd9c` / `c100a35` 物理窗口计算逻辑）。
- 不修改现有默认阈值数值（保持 `context: 60/85`、`quota: 60/90`、`memory: 75/90`）。
- 不移除 `layout.paddingTop`（`0..4`）显式配置能力，也不移除 `applyPiSlotPaddingPolicy` 对用户显式设置全局 `paddingTop > 0` 时 Pi `below`/`above` 槽位的保护逻辑。
- 严守六边形单向依赖（`internal/arch_test.go`：`domain` 零 IO / 零 `adapter` 导入）、无 `init()`、`CGO_ENABLED=0` 静态单二进制与 `render`/`hook` 恒退出码 `0`。

**架构与关键取舍**：
- 将 `config.DefaultPaddingTop` 与 `schemas/config.schema.json` 默认值统一下调为 `0`（见 spec「关键决策」），所有宿主默认输出首行无前导空行，显式设置 `layout.paddingTop` 与 `hostOverrides.<host>.layout.paddingTop` 继续按原优先级生效。
- 在 `domain/layout` 的 `thresholdColor` 中复用与 `metric.go` 一致的 `[0, 100]` 异常值钳位，并对整数阈值（`limit == math.Trunc(limit)`）按 `math.Round(pct) >= limit` 比较、对非整数阈值保留 `pct >= limit`，同时将 `renderQuota` 统一改用 `effectiveRatioPct(q.Ratio)`。
- 两个任务相互独立、无前置依赖，分别形成可独立验证的垂直闭环。

**界面定稿**：无

**测试命令**：

- 单个测试：`go test -v ./<pkg> -run '<TestName>'`（Pi 适配器：`node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts`）
- 快检：`go vet ./...`
- 受影响范围：`go test -race -count=1 ./internal/domain/config/... ./internal/domain/layout/... ./internal/adapter/outbound/emitter/ansi/... ./internal/app/... ./internal/adapter/inbound/cli/... ./internal/adapter/inbound/tui/... && node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts`
- 全量：`go vet ./... && CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 全局默认顶部留白归零并同步全宿主与 Schema | — | — | `config.DefaultPaddingTop == 0`, `Profile.EffectivePaddingTop() int`, `schemas/config.schema.json` (`layout.paddingTop.default == 0`) |
| T02 指标阈值变色对齐显示取整百分比与配额比例统一 | — | — | `layout.Builder.Build(hud.CanonicalState, config.Profile, int) LayoutIR` 中 `context`/`quota`/`memory` 语义色契约 |

### 任务 1：全局默认顶部留白归零并同步全宿主与 Schema

**交付与验证**：将全局默认 `PaddingTop` 由 `1` 改为 `0` 并同步 JSON Schema，使 Agy、Claude、Pi、Codex 与 `preview` 在未显式配置 `layout.paddingTop` 时首行均无前导空行，同时保持显式配置与 Pi `below`/`above` 槽位保护行为不变。覆盖 spec `MODIFIED Requirement: 默认顶部留白归零` 的全部 2 个 Scenario。

**文件**：

- 修改：`internal/domain/config/profile.go`（`DefaultPaddingTop`、`EffectivePaddingTop` 注释）
- 修改：`schemas/config.schema.json`（`#/properties/layout/properties/paddingTop/default`）
- 测试：`internal/domain/config/phase3_config_test.go`、`internal/app/phase3_app_test.go`、`internal/adapter/outbound/emitter/ansi/emitter_test.go`、`internal/adapter/inbound/cli/preview_cli_test.go`、`internal/adapter/inbound/cli/render_cli_test.go`、`internal/adapter/inbound/cli/doctor_cli_test.go`、`internal/adapter/inbound/tui/phase3_tui_test.go`、`adapters/pi/__tests__/daemon_ipc_e2e.test.ts`

**接口**：

- 消费：—
- 产出：`config.DefaultPaddingTop == 0`、`Profile.EffectivePaddingTop() int`（未显式配置时返回 `0`）、`schemas/config.schema.json` 中 `layout.paddingTop.default == 0`

- [ ] **步骤 1：写失败测试**

  在以下位置新增对应 2 个 Scenario 的失败测试（保留对显式配置的验证）：
  1. `internal/domain/config/phase3_config_test.go` 新增 `TestDefaultPaddingTopZeroAndSchemaDefault`：
     - 断言 `config.DefaultPaddingTop == 0`、零值 `config.Profile{}.EffectivePaddingTop() == 0`；
     - 解析 `schemas.ConfigSchemaJSON`（或 `schemas/config.schema.json`）断言 `properties.layout.properties.paddingTop.default == 0`。
  2. `internal/app/phase3_app_test.go` 新增 `TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine` 与 `TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed`：
     - Scenario 1：未配置 `layout.paddingTop` 时，分别对 `host=agy`、`host=claude` 执行 `RenderService.RenderWithMeta` 及 `PreviewService.Preview`，断言输出不以 `"\n"` 开头、第一行即为状态栏正文，且 `ConfigService.Get("", "layout.paddingTop")` 返回 `0`。
     - Scenario 2：全局配置显式写入 `{"layout":{"paddingTop":1}}`，分别渲染 `host=agy`、`host=pi (surface=footer)`、`host=pi (surface=below)`；再写入 `{"layout":{"paddingTop":1},"hostOverrides":{"pi":{"layout":{"paddingTop":1}}}}` 渲染 `host=pi (surface=below)`。断言 `agy` 与 `pi (footer)` 以 `"\n"` 开头（`HudNormalHeight == 2`），未显式覆写的 `pi (below)` 不以 `"\n"` 开头（`HudNormalHeight == 1`），显式覆写后的 `pi (below)` 恢复以 `"\n"` 开头（`HudNormalHeight == 2`）。

- [ ] **步骤 2：确认有效红**

  运行：`go test -v ./internal/domain/config -run TestDefaultPaddingTopZeroAndSchemaDefault && go test -v ./internal/app -run "TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine|TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed"`
  预期：断言失败——`DefaultPaddingTop` 实际为 `1`、Schema default 为 `1`、`agy`/`claude` 输出以 `"\n"` 开头、`ConfigService.Get` 返回 `1`。

- [ ] **步骤 3：最小实现与受旧默认影响的既有测试同步**

  1. 修改 `internal/domain/config/profile.go`：将 `DefaultPaddingTop` 由 `1` 改为 `0`，更新 `EffectivePaddingTop` 注释为 `(default 0)`。
  2. 修改 `schemas/config.schema.json`：将 `layout.paddingTop.default` 由 `1` 改为 `0`。
  3. 同步 6 处显式断言旧默认 `paddingTop=1` 的既有回归测试（不削弱宽度、缩进、零拆行、显式配置与 Pi 保护断言）：
     - `internal/app/phase3_app_test.go`（L144-L176：`lines100` 首行为正文行且带 2 空格左缩进，不再要求 `lines100[0] == ""`）；
     - `internal/adapter/outbound/emitter/ansi/emitter_test.go`（L244-L345：默认 `100` 列为 1 行正文、`asym` 首行索引 `0`、极窄宽度为 1 行零拆行、`80` 列 5 语言 3 行正文且 Row 2 位于 `lines80[1]`；并补充显式 `PaddingTop=1` 仍输出前导空行的断言）；
     - `internal/adapter/inbound/cli/preview_cli_test.go`（L19-L50：`wantLines` 分别为 `3/3/2/1/1`，首行非空）；
     - `internal/adapter/inbound/cli/render_cli_test.go`（L79-L83：首行即为非空状态栏内容，无前导空行）；
     - `internal/adapter/inbound/cli/doctor_cli_test.go`（L53-L56：`compact` 渲染 2 行正文且首行非空）；
     - `internal/adapter/inbound/tui/phase3_tui_test.go`（L110, L126-L130：`paddingTop` 从默认 `0` 按 4 次 `KeyRight` 到 `4`）；
     - `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`（L220-L275：`footer` 默认无前导空行且 `hudNormalHeight == 1`，补充写入全局 `layout.paddingTop: 1` 后 `footer` 恢复前导空行而 `below` 仍抑制、显式 `hostOverrides.pi.layout.paddingTop: 1` 恢复 `below` 前导空行）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/domain/config -run TestDefaultPaddingTopZeroAndSchemaDefault && go test -v ./internal/app -run "TestDefaultPaddingTopZeroAgyAndClaudeNoLeadingBlankLine|TestExplicitPaddingTopStillHonoredAndPiBelowSuppressed|TestPhase3" && go test -v ./internal/adapter/outbound/emitter/ansi ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui -run "TestAnsi|TestPreview|TestRender|TestDoctor|TestPhase3" && node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts && go vet ./...`
  预期：全部测试与 `go vet ./...` 均通过。

- [ ] **步骤 5：提交**

  `git commit -m "fix(T01): set DefaultPaddingTop to 0 across all hosts"`

红转绿记录：[执行时填写]

---

### 任务 2：指标阈值变色对齐显示取整百分比与配额比例统一

**交付与验证**：在 `domain/layout` 统一用 `effectiveRatioPct` 提取 `context`/`quota`/`memory` 百分比，并在 `thresholdColor` 中先将非法/越界浮点安全钳位至 `[0, 100]`，对整数阈值按 `math.Round(pct) >= limit` 判定、对非整数阈值按原始 `pct >= limit` 判定，确保界面显示达到阈值（如 `89.6% → 90%`）即同步变色。覆盖 spec `MODIFIED Requirement: 指标阈值变色与显示取整百分比一致` 的全部 3 个 Scenario。

**文件**：

- 修改：`internal/domain/layout/segments.go`（`renderQuota`、`thresholdColor`，新增私有辅助 `clampMetricPct` / `meetsThreshold`）
- 测试：`internal/domain/layout/threshold_color_test.go`（新建）

**接口**：

- 消费：—
- 产出：`layout.Builder.Build(state hud.CanonicalState, profile config.Profile, widthBudget int) LayoutIR` 中 `context`、`quota`、`memory` 段各进度条实心块与数值 `Span.Role` 语义色契约

- [ ] **步骤 1：写失败测试**

  新建 `internal/domain/layout/threshold_color_test.go`，通过公共边界 `layout.NewBuilder(nil).Build(state, prof, 120)` 编写 3 个 Scenario 具名测试（提取对应段的实心 `SpanBar` 与百分比 `SpanText` 的 `Role` 与文本）：
  1. `TestQuotaThresholdColorMatchesRoundedDisplay`：
     - 使用默认阈值 `quota = {warn: 60, critical: 90}`；
     - 依次传入 `usedPct = 89.6`、`89.5`、`90.0`、`89.4`；
     - 断言 `89.6`/`89.5`/`90.0` 文本均为 `"90%"` 且进度条实心块与百分比文本 `Role == layout.RoleCritical`；`89.4` 文本为 `"89%"` 且 `Role == layout.RoleWarn`。
  2. `TestContextMemoryWarnAndFractionQuotaThresholdAlignment`：
     - 使用默认阈值 `context = {warn: 60, critical: 85}`、`memory = {warn: 75, critical: 90}`、`quota = {warn: 60, critical: 90}`；
     - 断言 `context 59.5%` 文本 `"60%"` 且 `Role == layout.RoleWarn`、`84.5%` 文本 `"85%"` 且 `Role == layout.RoleCritical`、`84.4%` 文本 `"84%"` 且 `Role == layout.RoleWarn`；
     - 断言 `memory 74.5%` 着 `RoleWarn`、`89.5%` 着 `RoleCritical`；
     - 断言无 `HasPct` 仅带 `Used: 896, Limit: 1000, HasLimit: true` 的 `quota` 桶文本 `"90%"` 且 `Role == layout.RoleCritical`。
  3. `TestFractionalThresholdsAndInvalidPctClamping`：
     - 显式配置 `thresholds.quota = {warn: 59.7, critical: 89.7}`；
     - 断言 `usedPct = 89.6` 着 `RoleWarn`、`89.7` 着 `RoleCritical`、`59.6` 着 `RoleOK`；
     - 断言 `math.NaN()`、`math.Inf(1)`、`math.Inf(-1)`、`-5` 均安全钳位为 `0` 且着 `RoleOK`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -v ./internal/domain/layout -run "TestQuotaThresholdColorMatchesRoundedDisplay|TestContextMemoryWarnAndFractionQuotaThresholdAlignment|TestFractionalThresholdsAndInvalidPctClamping"`
  预期：3 个测试均在目标断言处失败——`89.6`/`89.5` 返回 `RoleWarn` 而非 `RoleCritical`、`context 59.5%/84.5%` 与无 `HasPct` 的 `quota` 桶色阶偏低、`+Inf` 误判 `RoleCritical`。

- [ ] **步骤 3：最小实现**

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

     func meetsThreshold(pct, limit float64) bool {
         if limit <= 0 {
             return false
         }
         if limit == math.Trunc(limit) {
             return math.Round(pct) >= limit
         }
         return pct >= limit
     }

     func thresholdColor(pct float64, pair config.ThresholdPair) ColorRole {
         p := clampMetricPct(pct)
         if meetsThreshold(p, pair.Critical) {
             return RoleCritical
         }
         if meetsThreshold(p, pair.Warn) {
             return RoleWarn
         }
         return RoleOK
     }
     ```

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/domain/layout -run "TestQuotaThresholdColorMatchesRoundedDisplay|TestContextMemoryWarnAndFractionQuotaThresholdAlignment|TestFractionalThresholdsAndInvalidPctClamping" && go vet ./...`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "fix(T02): align metric threshold colors with rounded display percentage"`

红转绿记录：[执行时填写]

## 执行记录

[执行时填写：工作区与分支、偏差、任务外发现、Requirement 对账、交付方式]
