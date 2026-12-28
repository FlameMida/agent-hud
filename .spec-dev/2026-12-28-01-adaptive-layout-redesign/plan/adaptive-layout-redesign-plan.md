# 自适应宽/窄双布局与四端统一视觉重设计 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：按 `final-hud-v8` 定稿落地材质 3 默认视觉、宽/窄双套独立内置预设（断点 `110` 列）、四宿主（Agy/Claude/Pi/Codex）× 官方订阅/第三方 API 自适应统一四锚点布局、Agy 双行右对齐配额、具名 MCP、独立 `sandbox` 段、静默状态（仅待确认亮起）、默认关闭计费开关（`cost.enabled: false`）与无 HUD TTFT 统一速率格式。

**Spec**：`.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/adaptive-layout-redesign-design.md`

**非目标与全局约束**：
- **非目标**：不改动 `ADR-0011` 单次宽度扣减、确定性边距收缩、5 级单行不折行降级、全域垂直预算、10 色槽与零盘 `RenderFallback` 管道；不新增第 11 颜色槽；不改动 4 层定价公式或配额仲裁算法；不在 `agent-hud -p` 移除 TTFT；不含借鉴 `agy-hud` 的 SQLite/Protobuf 上下文增强（已登记至 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md` 子项目 `#2`）。
- **全局约束**：Go 1.27 `CGO_ENABLED=0` 静态单二进制；六边形单向依赖 `cmd -> adapter -> app -> port -> domain`（`internal/arch_test.go` 必须通过，`internal/` 零 `func init()`）；`internal/domain/...` 零 IO / 零 `adapter` 导入；`render`/`hook` 热路径零同步网络且恒返回退出码 `0`；5 语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）键集合 100% 一致；任意渲染行可见列宽 `<= HostWidth`、零折行、行末零尾随空白；Codex `UiTree` 遵守 256 节点等四项硬上限且不伪造空白外边距节点；保持对现有 `config.jsonc`（含显式 `layout.rows`/`hostOverrides`/`theme.separator`/旧单槽 `quota` 与合并 `environment`）向后兼容。

**架构与关键取舍**：
- 沿 `domain/config -> domain/layout -> app -> adapter` 单向演进：先冻结配置与 4 套宽/窄预设契约（T01），紧接打通核心排版与双发射器第一条真实闭环（T02），再并行推进 Agy 双行右对齐配额（T03）、应用层 `cost.enabled` 门控（T04）与全四端具名 MCP 采集渲染（T05），最后汇总 TUI 配置工作室、PreviewService、5 语词典与全仓架构门禁验证（T06）。
- 关键取舍详见 Spec「关键决策」：`cost.enabled` 默认 `false` 门控计费输出与账本写入但绝不跳过解耦上下文窗口解析；默认分隔符 `"  "` 复用 Codex `classifySeparator` 零节点映射 `row(gap: 2)`；布局含 `sandbox` 时 `environment` 自动不重复输出沙箱，未含时向后兼容保留。

**界面定稿**：`.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html`（来源 `final-hud-v8.html` SHA-256 `8278d758d84df5c61f2462727f1028d2ea3abb20399df1213b378a8635e9a795`，归档 SHA-256 `97a80dd37532be32c59e865c5314d802b2075ff14291c4f4a0f9dbc6323e2c70`）；界面约定摘要、组件映射表与还原要点见 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8-mapping.md`。

**测试命令**：
- 单个测试：`go test -v -count=1 -run <TestName> ./<pkg>`（Pi 适配器：`node --test --test-name-pattern="<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./... && go test -count=1 ./internal -run TestHexagonalArchitecture`
- 受影响范围：`go test -race -count=1 ./internal/domain/... ./internal/app/... ./internal/adapter/outbound/collector/workspace/... ./internal/adapter/outbound/collector/transcript/... ./internal/adapter/outbound/host/pi/... ./internal/adapter/outbound/emitter/... ./internal/adapter/outbound/i18n/... ./internal/adapter/inbound/tui/... ./internal/adapter/inbound/cli/... && node --test adapters/pi/__tests__/*.test.ts`
- 全量：`go test -race -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 配置契约、双套宽/窄预设与 Schema | — | — | `CostSpec.Enabled *bool`; `(Profile).CostEnabled() bool`; `(Profile).EffectivePaddingForWidth(widthBudget int) (int, int)`; `(Profile).EffectiveRowsForState(hostID string, widthBudget int, hasQuotas bool) []RowSpec`; 更新后的 `PresetProfile`/`ThemePreset`/`DefaultMetricDisplaySpec`/`ValidateAndCoerceSet`/`ConfigService.Get`/`schemas/config.schema.json` |
| T02 材质 3 渲染闭环、静默状态、独立 `sandbox` 与统一速率 | T01 | `CostEnabled()`, `EffectivePaddingForWidth(int)`, `EffectiveRowsForState(string, int, bool)`, `PresetProfile`, `ThemePreset` | 更新后的 `layout.Builder.Build`, `renderStatus`, `renderSandbox`, `renderEnvironment`, `renderCache`, `renderTokens`, `renderSpeed`, `renderCost`, `uitree.Emitter.Emit` 默认 `"  "` 与 5 语紧凑 HUD 短标签 |
| T03 Agy 双行右对齐配额与行末零尾空（`quota:primary`/`quota:secondary`） | T02 | `layout.Builder.Build`, `EffectiveRowsForState`, 材质 3 `formatMetricEx` | `renderQuotaSlot(slot string, rc renderCtx) (SegmentNode, bool)`; 跨行配额对齐结构 `quotaAlignSpec`（末项倒计时左补零尾空）与单槽 `quota` 兼容 |
| T04 应用层 `cost.enabled` 门控与上下文窗口解耦保护 | T01, T02 | `(Profile).CostEnabled() bool`, `renderCost`, `renderSpeed` | `CostResolver.EvaluateReadOnlyWithPolicy`（`!prof.CostEnabled()` 时仅做 `ResolveContextWindow` 零账本读写）; `EvaluateTelemetryReadOnly` / `RenderService` 门控; `InspectService` 保留 TTFT 验证 |
| T05 具名 MCP 服务器全四端采集与优先级渲染 | T02 | `layout.Builder.Build`, `layout.RedactSensitive` | `hud.MCPInfo.{ActiveServers,UsedServers,ConfiguredServers,ErrorServers []string}`; `workspace.Collector`/`transcript.CursorState`/`mergeHookActivity`/`adapters/pi/state.ts`/`host/pi.Normalizer` 具名提取; `renderMCP` 四级优先级渲染 |
| T06 TUI 配置工作室、PreviewService 与 5 语全仓整合验证 | T01, T02, T03, T04, T05 | 全部新配置项、段 ID（`sandbox`/`quota:primary`/`quota:secondary`）、`MCPInfo` 具名字段与渲染输出 | `tui.BuiltInModules`/`SeparatorPresets`; Section 5 `cost.enabled` 开关与 Section 2 窄屏行同步; 更新后的 `PreviewService` 仿真样例与 5 语 `tui.field.cost_enabled` 键对齐 |

---

### 任务 1：配置契约、双套宽/窄预设与 Schema

**交付与验证**：完成 `cost.enabled`（默认 `false`）配置项全链路（struct/merge/clone/diff/validate/set/unset/`ConfigService.Get`/JSON Schema），更新 4 套内置预设同时自带宽屏 `Rows` 与独立 `Narrow.Rows`（断点 `110`、窄屏默认边距 `1/1`、宽屏 `2/2`），更新材质 3 默认值（`barWidth=8`/`narrowBarWidth=5`、`path.style="full"`/`maxLength=32`、默认主题分隔符 `"  "` 兼容 ASCII `" | "` 与显式覆写）。对应 Spec Requirements：`独立窄屏预设布局与自适应默认边距`、`计费默认关闭开关（cost.enabled）`、`默认视觉材质、路径与 4 预设骨架`。

**文件**：
- 修改：`internal/domain/config/profile.go`（`CostSpec`, `CostEnabled`, `DefaultMetricDisplaySpec`, `DefaultPathStyle`, `DefaultPathMaxLength`, `NarrowBreakpoint`, `EffectivePaddingForWidth`, `EffectiveRowsForState`, `EffectiveRows`, `EffectiveTheme`）
- 修改：`internal/domain/config/presets.go`（`PresetProfile` 四套预设宽/窄双行定义，含 `sandbox`/`quota:primary`/`quota:secondary`、移除默认 `session`）
- 修改：`internal/domain/config/themes.go`（`ThemePreset` 6 套内置主题默认分隔符改为 `"  "`）
- 修改：`internal/domain/config/merge.go`（`overlayProfileFields`、`cloneProfile` 处理 `Cost.Enabled`）
- 修改：`internal/domain/config/diff.go`（`DiffProfiles`、`isEmptyProfile` 处理 `Cost.Enabled`）
- 修改：`internal/domain/config/validate.go`（`isKnownPath`、`validatePartsAndCoerce` 支持 `cost.enabled` 布尔校验）
- 修改：`internal/app/config_service.go`（`ConfigService.Get` 展示副本补齐有效 `Cost.Enabled`）
- 修改：`schemas/config.schema.json`（新增 `cost.enabled` 默认 `false`，更新 `breakpoint: 110`、`path.style: "full"`、`path.maxLength: 32`、`barWidth: 8`）
- 测试：`internal/domain/config/adaptive_layout_config_test.go`（新建），并同步既有受默认值变更影响的断言于 `internal/domain/config/*_test.go` 与 `internal/app/config_service_test.go`

**接口**：
- 消费：无
- 产出：
  - `CostSpec.Enabled *bool`（json `"enabled,omitempty"`）
  - `(p Profile) CostEnabled() bool`（`nil` 返 `false`）
  - `(p Profile) EffectivePaddingForWidth(widthBudget int) (left int, right int)`（当 `p.IsNarrow(widthBudget)` 且未显式设 `PaddingLeft`/`PaddingRight`/`HorizontalPadding` 时返 `1, 1`；否则按 `EffectivePaddingLeft()`/`EffectivePaddingRight()` 返回，宽屏默认 `2, 2`）
  - `(p Profile) EffectiveRowsForState(hostID string, widthBudget int, hasQuotas bool) []RowSpec`（用户未显式覆盖 `layout.rows` 且为宽屏 `full` 预设且 `!hasQuotas` 时，将 Row 2 `Left` 中的 `tokens` 移至 Row 2 `Right` 替代配额；窄屏直接用独立 `Narrow.Rows`；用户显式自定义 `layout.rows` 或 `layout.narrow.rows` 时原样尊重不改写）

- [ ] **步骤 1：写失败测试**（新建 `internal/domain/config/adaptive_layout_config_test.go`）
  - `TestNarrowPresetIndependentRowsAndDefaultMargins`：验证 4 套内置预设（`full`/`compact`/`minimal`/`zen`）的 `NarrowBreakpoint() == 110` 且各自 `Narrow.Rows` 非空；`full` 宽屏 120 列与窄屏 80 列返回的 `EffectiveRowsForState` 不同；未显式设边距时 `EffectivePaddingForWidth(120)` 返 `(2, 2)`、`EffectivePaddingForWidth(80)` 返 `(1, 1)`。
  - `TestExplicitMarginsOverrideNarrowDefault`（对应 Scenario `用户显式边距配置优先于窄屏默认 1/1`）：GIVEN `PaddingLeft=3, PaddingRight=3`，WHEN 调用 `EffectivePaddingForWidth(80)`，THEN 返回 `(3, 3)`。
  - `TestCostEnabledDefaultFalseAndValidation`（对应 Scenario `开启 cost.enabled 后立即展示计费无需改动 layout.rows` 校验部分）：验证默认 `Profile{}.CostEnabled() == false`；`ValidateAndCoerceSet("cost.enabled", "true", false)` 返回 `/cost/enabled` 与 `true`；`ValidateAndCoerceSet("cost.enabled", "maybe", false)` 返回错误；`CloneProfile`/`MergeProfiles`/`DiffProfiles` 均正确传播 `Cost.Enabled`。
  - `TestMaterial3DefaultsAndExplicitOverrides`（对应 Scenario `默认样式与显式覆盖并存不冲突` 配置层）：验证 `DefaultMetricDisplaySpec()` 为 `BarWidth=8, NarrowBarWidth=5`、`EffectivePathStyle()=="full"`、`EffectivePathMaxLength()==32`、`EffectiveTheme().Separator=="  "`、ASCII 图标为 `" | "`、显式 `Theme.Separator=" │ "` 与 `Path.Style="fish"` 优先保留；`full` 宽屏默认不含 `session`、底行右为 `["sandbox", "speed"]`、Row 2/3 右为 `["quota:primary"]`/`["quota:secondary"]`；无配额时 `EffectiveRowsForState("claude", 120, false)` 将 `tokens` 放 Row 2 右；显式设 `Layout.Rows` 时不被改写。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestNarrowPresetIndependentRowsAndDefaultMargins|TestExplicitMarginsOverrideNarrowDefault|TestCostEnabledDefaultFalseAndValidation|TestMaterial3DefaultsAndExplicitOverrides" ./internal/domain/config`
  预期：编译/断言失败（缺少 `CostEnabled`/`EffectivePaddingForWidth`/`EffectiveRowsForState`，旧默认断点 `100`、旧分隔符 `" │ "`、旧路径 `fish/24`、空 `Narrow.Rows`）。

- [ ] **步骤 3：最小实现**
  - 按上述文件清单更新 `profile.go`、`presets.go`、`themes.go`、`merge.go`、`diff.go`、`validate.go`、`config_service.go` 与 `schemas/config.schema.json`。
  - `full` 预设宽屏 4 行：`Row1(L:[status,model,project,git], R:[duration,cost])`、`Row2(L:[context,cache,tokens], R:[quota:primary])`、`Row3(L:[tools,agents,tasks], R:[quota:secondary])`、`Row4(L:[mcp,environment], R:[sandbox,speed])`；窄屏独立 `Narrow.Rows` 按 `final-hud-v8` 映射表定义，且 `compact`/`minimal`/`zen` 均配齐独立 `Narrow.Rows`。
  - 同步既有配置测试中依赖旧默认常量（`100`、`fish`、`24`、`" │ "`、`10`）的基线断言（保留测试原有语义）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/domain/config ./internal/app -run "TestNarrowPresetIndependentRowsAndDefaultMargins|TestExplicitMarginsOverrideNarrowDefault|TestCostEnabledDefaultFalseAndValidation|TestMaterial3DefaultsAndExplicitOverrides|TestConfig"` 和 `go vet ./... && go test -count=1 ./internal -run TestHexagonalArchitecture`
  预期：全部通过，零 vet 警告，六边形架构测试绿。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): add cost.enabled, Material 3 defaults, and dual wide/narrow presets"`

红转绿记录：

---

### 任务 2：材质 3 渲染闭环、静默状态、独立 `sandbox` 与统一速率

**交付与验证**：打通第一条真实端到端渲染闭环 —— `layout.Builder` + `segments.go` + `metric.go` + `uitree.Emitter` + 5 语紧凑 HUD 短标签全面切换至材质 3 与新四锚点骨架，实现 80 列独立窄屏零缺失、静默状态（仅 `confirm` 亮起）、独立 `sandbox` 段置于 `speed` 前且兼容老 `environment`、3P API 自动 Row 2 右升 `tokens` 明细、默认关闭 `cost` 渲染与无 HUD TTFT 统一速率格式。对应 Spec Requirements：`独立窄屏预设布局与自适应默认边距`、`独立 sandbox 段位于底行 speed 之前并兼容旧 environment`、`第三方 API / 无配额模式自适应右侧 Token 明细`、`默认视觉材质、路径与 4 预设骨架`、`状态段静默化`、`四端状态栏速率格式统一`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 第 1 区（宽 120 / 窄 80）、第 2 区（动态列宽 64..140 跨 110 断点）与第 3 区（四宿主矩阵：运行中/空闲态/待确认/第三方 API/计费开关），对应 `final-hud-v8-mapping.md` 组件映射第 1、2、3 行；还原要点：8 格/5 格 `█░`、`cache` 无柱、去括号分数/倒计时、双空格分隔符（Codex `row(gap: 2)` 零分隔节点）、无 `⚙ WORKING / ● READY`、底行右 `[沙箱 ON/OFF]  ⚡ N tok/s · avg M` 无 TTFT、默认关计费。

**文件**：
- 修改：`internal/domain/layout/metric.go`（默认 `cells=8`/`narrowCells=5`，`both` 格式去括号输出 `42% 420k/1M`）
- 修改：`internal/domain/layout/segments.go`（`renderStatus` 仅 `confirm` + 显式 Vim/OutputStyle；新增 `renderSandbox`；`renderEnvironment` 据 `rc.hasSandboxSegment` 决定是否省略沙箱；`renderCache` 默认 `barStyle="none"` 除非 `metrics.modules.cache` 显式配置；`renderTokens` 在 Row 2 左配额态精简总数、Row 2 右 3P API 态带 `(in↑ out↓)` 明细；`renderSpeed` 统一输出 `⚡ <rate> · avg <avg>` / 极窄 `⚡ <N>/s`，移除状态栏 TTFT；`renderCost` 在 `!rc.profile.CostEnabled()` 时返回 `false`，宽屏 `$0.48 · 今日 $3.20`、窄屏 `$0.48/$3.20`）
- 修改：`internal/domain/layout/builder.go`（接入 `EffectivePaddingForWidth`、`EffectiveRowsForState`、窄屏路径上限 `24`、默认分隔符 `"  "`、扫描生效行计算 `hasSandboxSegment`、更新 `l5aDropOrder`/`l5cDropOrder` 含 `sandbox`/`quota:primary`/`quota:secondary`）
- 修改：`internal/adapter/outbound/emitter/uitree/emitter.go`（无显式分隔符时非 ASCII 回退 `"  "`，自动映射 `row(gap: 2)` 零分隔节点）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（更新紧凑 HUD 标签 `hud.ctx="ctx"`、`hud.q5h="5h"`、`hud.q7d="7d"`）
- 测试：`internal/domain/layout/adaptive_layout_render_test.go`（新建）、`internal/adapter/outbound/emitter/uitree/adaptive_layout_uitree_test.go`（新建），并更新因默认视觉升级而变更的既有 layout/emitter 快照断言

**接口**：
- 消费：`T01` 产出的 `CostEnabled()`, `EffectivePaddingForWidth(int)`, `EffectiveRowsForState(string, int, bool)`, `PresetProfile`, `ThemePreset`
- 产出：
  - `renderSandbox(rc renderCtx) (SegmentNode, bool)`
  - 更新后的 `(*Builder).Build(state hud.CanonicalState, profile config.Profile, widthBudget int) LayoutIR`（支持 `sandbox`、宽/窄默认边距、3P API Row 2 右升 `tokens`、材质 3 渲染）

- [ ] **步骤 1：写失败测试**
  - 在 `internal/domain/layout/adaptive_layout_render_test.go` 中逐条直译 Spec Scenario：
    1. `TestNarrow80IndependentLayoutZeroCoreLoss`（Scenario `80 列窄屏切换独立多行布局且零核心缺失`）：4 宿主运行中态在 80 列构建并经 `ansi.Emitter` 输出，断言 `PaddingLeft==1, PaddingRight==1`，含模型/完整路径/Git/`context`/配额或 Token/`mcp`/`speed`，每行可见宽 `<= 80` 且零折行。
    2. `TestSandboxBeforeSpeedAndLegacyEnvironmentCompat`（Scenarios `Agy 与 Codex 底行右展示沙箱于速率前，Claude 与 Pi 自动省略`、`老自定义 layout.rows 仅含 environment 时不丢失沙箱`）：验证默认 `full` 下 Agy 底行右为 `沙箱 ON  ⚡ 92 tok/s · avg 78`、Codex 为 `沙箱 OFF  ⚡ 84 tok/s · avg 71`、Claude 仅 `⚡ 68 tok/s · avg 54` 且底行左不重复；自定义 `layout.rows` 仅含 `environment` 不含 `sandbox` 时 `environment` 仍输出 `沙箱 ON`。
    3. `TestThirdPartyAPIPromotesTokensToRow2Right`（Scenario `Claude 3P API 与 Agy BYOM 自动填充 Row 2 右侧 Token 明细`）：无配额时默认 `full` 120 列 Row 2 右输出 `142.5k (118k↑ 24.5k↓)`；显式自定义 `layout.rows` 时保持原排布。
    4. `TestMaterial3DefaultsAndExplicitStyleOverrides`（Scenario `默认样式与显式覆盖并存不冲突`）：默认配置渲染 8 格 `context` 实心条、无柱 `缓存 88%`、双空格分隔符、Row 1 完整路径 `~/workspace/agent-hud` 且不含 `session`；显式设 `theme.separator=" │ "`、`layout.path.style="fish"` 时严格保留。
    5. `TestStatusSilentUnlessConfirm`（Scenario `运行与空闲态状态段静默，待确认态立即亮起`）：`working`/`ready` 时 Row 1 不含 `运行中`/`WORKING`/`就绪`/`READY` 且以模型名开头；`confirm (PendingCount=1)` 时行首输出 `⚠ 待确认 (+1)`（英文 `⚠ CONFIRM (+1)`）。
    6. `TestSpeedUnifiedFormatZeroHUDTTFT`（Scenario `四宿主状态栏速率格式一致且 Inspect 保留 TTFT` 状态栏侧）：即使 `Speed.TTFTMs=310`（Pi 实测）或 `420`（Claude 估算），状态栏输出均不含 `TTFT` 且格式统一为 `⚡ <rate> · avg <M>`（估算保留 `~`）。
    7. `TestCostToggleDefaultOffAndOptIn`（Scenario `开启 cost.enabled 后立即展示计费无需改动 layout.rows` 渲染侧）：默认态输出不含 `$`，`cost.enabled=true` 时 120 列输出 `$0.48 · 今日 $3.20`、80 列输出 `$0.48/$3.20`。
  - 在 `internal/adapter/outbound/emitter/uitree/adaptive_layout_uitree_test.go` 中：
    - `TestCodexUiTreeDoubleSpaceMapsToZeroSeparatorNodes`：默认配置渲染 Codex `UiTree` JSON，验证 `row.gap == 2`、无多余 `" │ "` 分隔文本节点且总节点数 `<= 256`。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestNarrow80IndependentLayoutZeroCoreLoss|TestSandboxBeforeSpeedAndLegacyEnvironmentCompat|TestThirdPartyAPIPromotesTokensToRow2Right|TestMaterial3DefaultsAndExplicitStyleOverrides|TestStatusSilentUnlessConfirm|TestSpeedUnifiedFormatZeroHUDTTFT|TestCostToggleDefaultOffAndOptIn" ./internal/domain/layout && go test -v -count=1 -run TestCodexUiTreeDoubleSpaceMapsToZeroSeparatorNodes ./internal/adapter/outbound/emitter/uitree`
  预期：目标断言失败（仍输出 `⚙ WORKING`、`TTFT`、`$0.48`、10 格条、`" │ "`、旧 3 行结构与未拆分 `sandbox`）。

- [ ] **步骤 3：最小实现**
  - 按上述文件清单实现 `metric.go`、`segments.go`、`builder.go`、`uitree/emitter.go` 与 5 语 JSON 短标签。
  - 更新既有测试中断言旧 R5 视觉格式（旧 `" │ "`、旧 `⚙ WORKING`、旧 HUD `TTFT`、旧默认开 `cost`）的测试基线，确保不削弱任何不变量断言（如单行不超宽、垂直预算、脱敏、显式主题覆写）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/domain/layout ./internal/adapter/outbound/emitter/... ./internal/adapter/outbound/i18n/...` 和 `go vet ./... && go test -count=1 ./internal -run TestHexagonalArchitecture`
  预期：全部通过。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host agy --width 120`、`--width 80` 以及 `--host claude/pi/codex`（含 `--width 120` 与 `--width 80`），对照打开的归档定稿 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html`（默认态：计费关、无 `⚙ WORKING`、材质 3 实心条、双空格、底行 `sandbox + speed`），修正任何视觉差异。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T02): implement Material 3 rendering, silent status, standalone sandbox, and unified speed"`

红转绿记录：

---

### 任务 3：Agy 双行右对齐配额与行末零尾空（`quota:primary` / `quota:secondary`）

**交付与验证**：支持 `quota:primary`（主族配额，如 Agy `Gemini 5h/7d` 或单族 `5h/7d`）与 `quota:secondary`（次族配额，如 Agy `3P 5h/7d`）独立槽位，跨行对齐族名、百分比与倒计时列且行末零尾随空白；单族配额 `quota:secondary` 自动返回空并折叠空行；老自定义配置中的单槽 `quota` 完整向后兼容。对应 Spec Requirement：`Agy 多族配额双行右对齐与行末零尾空（quota:primary / quota:secondary）`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 中 Agy 官方订阅（运行中 / 空闲态 / 高水位告警 × 120 列 & 80 列），对应 `final-hud-v8-mapping.md` 组件映射第 4 行；还原要点：`Gemini` 在 Row 2 右、`3P` 在 Row 3 右，`5h`/`7d` 柱与百分比/倒计时垂直齐平，末项 `4d`/`5d`/`2d4h` 左补对齐且行末零尾空，80 列窄屏 Agy 4 桶退纯百分比 + 倒计时不超宽。

**文件**：
- 修改：`internal/domain/layout/segments.go`（新增 `quotaAlignSpec`、`splitQuotaFamilies`、`computeQuotaAlignSpec`、`renderQuotaSlot`；更新 `renderSegment` 分派 `"quota:primary"` 与 `"quota:secondary"`；保留 `renderQuota` 单槽向后兼容；`quota` 默认宽 5 / 窄 4 格、Agy 4 桶窄屏 0 格纯百分比，倒计时去括号且中间右补/末项左补）
- 修改：`internal/domain/layout/builder.go`（在 `Build` 预先计算跨行 `quotaAlignSpec` 写入 `baseRC`；L5b 保护逻辑兼容 `"quota"` 与 `"quota:primary"`/`"quota:secondary"`；验证空闲态无活动时空行自动折叠不留空行）
- 测试：`internal/domain/layout/quota_split_align_test.go`（新建）

**接口**：
- 消费：`T02` 的 `Builder.Build` 与 `formatMetricEx`
- 产出：
  - `quotaAlignSpec`（`famW int`, `pctW []int`, `resetW []int`）
  - `renderQuotaSlot(slot string, rc renderCtx) (SegmentNode, bool)`

- [ ] **步骤 1：写失败测试**（新建 `internal/domain/layout/quota_split_align_test.go`）
  - `TestAgyFourBucketDualRowRightAlignedZeroTrailingSpaces`（对应 Scenario `Agy 4 桶配额跨行垂直齐平且行末零尾随空格`）：
    - GIVEN Agy 4 桶（`gemini-5h 62% 1h47m`、`gemini-weekly 75% 4d`、`3p-5h 12% 3h15m`、`3p-weekly 24% 5d`，以及不等宽变体 `2d4h` vs `4d`）在 120 列与 80 列下经 `ansi.Emitter` 和 `uitree.Emitter` 渲染；
    - THEN Row 2 右含 `Gemini`、Row 3 右含 `3P`；剥离 ANSI 后两行每行均无尾随空白（`!strings.HasSuffix(line, " ")`），且 `Gemini`/`3P` 右对齐、`5h`/`7d` 百分比与末项倒计时列严格对齐；
    - 验证单族配额（Claude/Codex/Pi）`quota:secondary` 返回空，Codex 无工具活动时 Row 3 自动折叠为 3 行总高；
    - 验证老自定义配置单槽 `quota` 仍能渲染全部配额桶不回归。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run TestAgyFourBucketDualRowRightAlignedZeroTrailingSpaces ./internal/domain/layout`
  预期：失败（`quota:primary` / `quota:secondary` 尚未实现，返回空或不对齐）。

- [ ] **步骤 3：最小实现**
  - 在 `segments.go` 实现多族拆分、跨行宽度对齐计算、中间倒计时右补与末项左补渲染（零尾空），并在 `builder.go` 注入跨行 `quotaAlignSpec` 与更新 L5b/L5c 识别。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 -run TestAgyFourBucketDualRowRightAlignedZeroTrailingSpaces ./internal/domain/layout && go test -v -count=1 ./internal/adapter/outbound/emitter/...` 和 `go vet ./... && go test -count=1 ./internal -run TestHexagonalArchitecture`
  预期：全部通过。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host agy --width 120` 与 `--width 80`（中/英文），对照 `spec/assets/final-hud-v8/index.html` 的 Agy 120/80 列，核对 `Gemini` 与 `3P` 右缘齐平、零尾空、80 列无截断。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T03): add cross-row right-aligned quota:primary and quota:secondary slots"`

红转绿记录：

---

### 任务 4：应用层 `cost.enabled` 门控与上下文窗口解耦保护

**交付与验证**：确保当 `cost.enabled == false`（默认）时，`RenderService` 与 `EvaluateTelemetryReadOnly` 完全跳过费用计算、不写入 `state.Cost` 且零写入 `CostState`/`CostLedger` 磁盘文件，同时仍正常执行解耦上下文窗口解析（如 Agy `provisional` 512k 升级至真实 `1M`）；当 `cost.enabled == true` 时四宿主正常按 4 层定价计算并落账展示；并验证 `InspectService`（`agent-hud -p`）完整保留实测与估算 TTFT。对应 Spec Requirements：`计费默认关闭开关（cost.enabled）`、`四端状态栏速率格式统一`。

**文件**：
- 修改：`internal/app/cost_resolver.go`（在 `EvaluateReadOnlyWithPolicy` 中，当 `!prof.CostEnabled()` 时完成步骤 1–2 的 `ResolveContextWindow` 后直接返回，不读取/写入 `CostState` 或 `CostLedger`，`HasSession=false, ShouldCommit=false`）
- 修改：`internal/app/telemetry_eval.go`（当 `!prof.CostEnabled()` 时清空 `state.Cost = nil` 并仅应用 `ContextLimit`/`ResolvedContextPct`）
- 修改：`internal/app/render_service.go`（步骤 9 传统 `s.ledger` 分支增加 `effProfile.CostEnabled()` 门控；无费用开启时避免对宿主要求 `cost` 相关写盘）
- 测试：`internal/app/cost_enabled_gate_test.go`（新建），并更新依赖旧默认开启计费的既有 `internal/app/*_test.go` 测试夹具（显式传 `Cost.Enabled = boolPtr(true)` 保留原有计费引擎测试覆盖）

**接口**：
- 消费：`T01` 的 `(Profile).CostEnabled() bool`、`T02` 的 `renderCost`/`renderSpeed`
- 产出：更新后的 `(*CostResolver).EvaluateReadOnlyWithPolicy`、`EvaluateTelemetryReadOnly`、`(*RenderService).Render`（默认关计费零账本写盘 + 保持上下文窗口解耦）

- [ ] **步骤 1：写失败测试**（新建 `internal/app/cost_enabled_gate_test.go`）
  - `TestDefaultCostDisabledSkipsLedgerAndKeepsContextWindow`（对应 Scenario `默认配置下四宿主隐藏费用且不写账本但上下文窗口正常`）：
    - GIVEN 默认配置（`Cost.Enabled == nil`）、带 token 用量与 `provisional` 512k 窗口的 Agy 会话（模型 `gemini-3-pro`）及 Claude/Codex 会话；
    - WHEN 调用 `RenderService.Render`；
    - THEN 渲染文本不含 `$`/`~$`、缓存目录未创建 `cost-state` 与 `cost-ledger` 文件，且经由 `SessionSnapshot` / `EvaluateTelemetryReadOnly` 观察到 `state.Context.Limit == 1_000_000`（成功解耦解析）。
  - `TestCostEnabledTrueRestoresFourHostPricingAndLedger`（对应 Scenario `开启 cost.enabled 后立即展示计费无需改动 layout.rows` 应用层）：
    - GIVEN `Cost.Enabled = true` 与默认 `full` 预设；
    - WHEN `RenderService.Render` 渲染 Agy/Claude/Codex 会话；
    - THEN 输出 Row 1 右含费用（目录估算带 `~`、宿主直报不带 `~`）且正常落盘账本。
  - `TestInspectPreservesTTFTWhileStatuslineOmitsIt`（对应 Scenario `四宿主状态栏速率格式一致且 Inspect 保留 TTFT` 端到端）：
    - GIVEN 含实测 TTFT 的 Pi 会话与含估算 TTFT 的 Claude 会话；
    - WHEN 分别调用 `RenderService.Render` 与 `InspectService.Inspect`；
    - THEN 状态栏输出不含 `TTFT` 且统一为 `⚡ <rate> · avg <M>`，而 `InspectService` 报告（JSON 与 plain 文本）仍完整输出 TTFT 数值与 provenance。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestDefaultCostDisabledSkipsLedgerAndKeepsContextWindow|TestCostEnabledTrueRestoresFourHostPricingAndLedger|TestInspectPreservesTTFTWhileStatuslineOmitsIt" ./internal/app`
  预期：`TestDefaultCostDisabledSkipsLedgerAndKeepsContextWindow` 失败（仍计算并写入了 `CostState`/`CostLedger` 且 `state.Cost` 被填充）。

- [ ] **步骤 3：最小实现**
  - 按上述文件清单在 `cost_resolver.go`、`telemetry_eval.go`、`render_service.go` 实施 `CostEnabled()` 门控。
  - 为既有专门测试 4 层计费/账本/Outbox 的用例（如 `phase2_render_integration_test.go`、`phase2_review_fixes_test.go`、`cost_resolver_test.go`）显式开启 `Cost.Enabled = boolPtr(true)`，确保全部计费回归测试继续严格保护计费引擎。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/app` 和 `go vet ./... && go test -count=1 ./internal -run TestHexagonalArchitecture`
  预期：全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T04): gate cost pricing and ledger writes behind cost.enabled while keeping context window resolution"`

红转绿记录：

---

### 任务 5：具名 MCP 服务器全四端采集与优先级渲染

**交付与验证**：打通全四端 MCP 服务器名采集（`.mcp.json`、`pi.getMcpServers()` 与 Agy/Claude/Pi/Codex 运行中/本会话/报错 `ToolChip(IsMCP)`）与 `renderMCP` 四级优先级具名展示（`报错 > 正在调用 > 本会话已用 > 已配置 > 数量兜底`），全部名称经 `RedactSensitive` 脱敏并受 16/12 列单名截断保护。对应 Spec Requirement：`具名 MCP 服务器状态展示`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的「运行中」（Agy/Pi `▸ mcp:codegraph`、Claude `mcp:context7, blender` / 窄 `mcp:context7 +1`、Codex `mcp:blender`）与「待确认 + MCP 错」（`⚠ mcp:blender err`），对应 `final-hud-v8-mapping.md` 组件映射第 5 行。

**文件**：
- 修改：`internal/domain/hud/state.go`（`MCPInfo` 新增 `ActiveServers`, `UsedServers`, `ConfiguredServers`, `ErrorServers []string`）
- 修改：`internal/adapter/outbound/collector/workspace/collector.go`（`cachedWorkspaceInfo` 新增 `MCPServerNames []string`，从 `.mcp.json` 收集排序去重并过滤 `agent-hud` 自身后的名称写入 `state.MCP.ConfiguredServers`）
- 修改：`internal/adapter/outbound/collector/transcript/cursor.go`（`CursorState` 新增有界 `MCPUsedServers []string` 记录本会话按最近优先的 MCP 服务器名，并在 `applyToState` 填充 `state.MCP.{ActiveServers,UsedServers,ErrorServers}`）
- 修改：`internal/app/activity_merge.go`（在 `mergeAgyHookAuthoritative` 与 `mergeWatermarkHookActivity` 中从 `ToolChip(IsMCP)` 提取去重脱敏后的服务器名填入 `state.MCP.{ActiveServers,UsedServers,ErrorServers}`）
- 修改：`adapters/pi/state.ts`（`refreshMcpReadOnly` 提取非 `agent-hud` 的服务器名数组写入 `payload.mcp.server_names`）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（解析 `mcp.server_names` 写入 `state.MCP.ConfiguredServers`，并从 Pi 活跃/已完成 `IsMCP` 工具填充 `ActiveServers`/`UsedServers`/`ErrorServers`）
- 修改：`internal/domain/layout/segments.go`（新增辅助 `extractMCPServerName` 与重写 `renderMCP` 实现四级优先级、宽最多 2 个 `+N` / 窄最多 1 个 `+N`、单名 16/12 列截断与脱敏）
- 测试：`internal/domain/layout/mcp_named_render_test.go`（新建）、`internal/adapter/outbound/collector/workspace/collector_test.go`、`internal/app/activity_merge_test.go`、`adapters/pi/__tests__/v2_activity_and_restart.test.ts`

**接口**：
- 消费：`T02` 的 `Builder.Build` 与 `layout.RedactSensitive`
- 产出：
  - `hud.MCPInfo` 新增 JSON 字段：`activeServers`, `usedServers`, `configuredServers`, `errorServers`（均 `omitempty`）
  - Pi payload 可选字段：`mcp.server_names?: string[]`
  - `renderMCP(rc renderCtx) (SegmentNode, bool)` 具名四级优先级渲染

- [ ] **步骤 1：写失败测试**
  - 在 `internal/domain/layout/mcp_named_render_test.go` 中编写 `TestMCPNamedPriorityAndTruncation`（对应 Scenario `按运行时优先级显示具体 MCP 服务器名`）：覆盖 5 个状态（报错 `blender` -> `⚠ mcp:blender err`；运行中 `codegraph` -> `▸ mcp:codegraph`；本会话已用 `["context7","blender"]` -> 宽 `mcp:context7, blender` / 窄 `mcp:context7 +1`；已配置 `["blender","context7","github"]` -> 宽 `mcp:blender, context7 +1` / 窄 `mcp:blender +2`；仅 `ServerCount=2` 无名 -> `mcp:2`）以及超长名称（>20 字符）和含敏感 token 名称的先脱敏再截断断言。
  - 在 `internal/adapter/outbound/collector/workspace/collector_test.go` 中新增 `TestWorkspaceCollectorExtractsMCPServerNames`：验证 `.mcp.json` 服务器名按字典序提取至 `state.MCP.ConfiguredServers` 且跳过 `agent-hud`。
  - 在 `internal/app/activity_merge_test.go` 中新增 `TestActivityMergePopulatesNamedMCPServers`：验证 Agy/Claude Hook 活跃与出错 `mcp:codegraph`/`mcp:blender` 正确填充 `ActiveServers`/`UsedServers`/`ErrorServers`。
  - 在 `adapters/pi/__tests__/v2_activity_and_restart.test.ts` 中新增用例验证 `refreshMcpReadOnly` 发出 `payload.mcp.server_names`（排除 `agent-hud`）且 `mcp__codegraph__find` 被正确归类。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run TestMCPNamedPriorityAndTruncation ./internal/domain/layout && go test -v -count=1 -run TestWorkspaceCollectorExtractsMCPServerNames ./internal/adapter/outbound/collector/workspace && node --test adapters/pi/__tests__/v2_activity_and_restart.test.ts`
  预期：目标断言失败（`MCPInfo` 尚无服务器名字段、`renderMCP` 仅输出 `mcp:2` / `⚠ mcp:1 err`、Pi payload 不含 `server_names`）。

- [ ] **步骤 3：最小实现**
  - 按上述文件清单更新 `state.go`、`workspace/collector.go`、`transcript/cursor.go`、`activity_merge.go`、`adapters/pi/state.ts`、`host/pi/normalizer.go` 与 `segments.go`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/domain/layout ./internal/adapter/outbound/collector/workspace ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/host/pi ./internal/app && node --test adapters/pi/__tests__/v2_activity_and_restart.test.ts` 和 `go vet ./... && go test -count=1 ./internal -run TestHexagonalArchitecture`
  预期：全部通过。

- [ ] **步骤 5：还原自查**
  运行带 `.mcp.json` 与运行中/出错 MCP 仿真数据的 `go run ./cmd/agent-hud preview`（120 & 80 列），对照 `spec/assets/final-hud-v8/index.html` 的「运行中」与「待确认 + MCP 错」状态，核对具名 MCP 颜色与宽度截断。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T05): collect and render named MCP servers by runtime priority across all 4 hosts"`

红转绿记录：

---

### 任务 6：TUI 配置工作室、PreviewService 与 5 语全仓整合验证

**交付与验证**：将全部新模块（`sandbox`、`quota:primary`、`quota:secondary`）、新默认分隔符（`"  "`）、`cost.enabled` 开关、窄屏预设行编辑与具名 MCP 仿真数据同步至 TUI 配置工作室、`PreviewService` 与 5 语词典，完成全仓端到端整合与架构门禁验证。对应 Spec Requirement：`5 语短标签、Schema、TUI 与六边形架构同步`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 全部 4 宿主 × 120/80 列 × 计费关/开，对应 `final-hud-v8-mapping.md` 组件映射第 6 行；核对 TUI 配置工作室的 Section 2（宽/窄行矩阵能直接读到预设 `Narrow.Rows` 且模块库含 `sandbox`/`quota:primary`/`quota:secondary`）、Section 4（分隔符预设含 `"  "`）与 Section 5（含 `cost.enabled` 切换项且实时驱动预览窗）。

**文件**：
- 修改：`internal/adapter/inbound/tui/theme.go`（`BuiltInModules` 增加 `"sandbox"`, `"quota:primary"`, `"quota:secondary"`；`SeparatorPresets` 首位加入 `"  "`）
- 修改：`internal/adapter/inbound/tui/studio_forms.go`（Section 5 新增 `cost.enabled` 开关行并顺移按键索引；确保 Section 2 默认展示更新后的断点 `110` 与路径 `full/32`）
- 修改：`internal/adapter/inbound/tui/studio_layout.go`（`activeMatrixRows` 在编辑窄屏行且用户未显式覆盖时直接读取预设的 `Narrow.Rows`，不再回退宽屏行）
- 修改：`internal/app/preview_service.go`（仿真状态填充具名 `MCP` `ActiveServers`/`UsedServers`/`ConfiguredServers`，Agy/Claude/Pi/Codex 各自贴合真实遥测能力，如 Claude/Pi 无沙箱、Agy 4 桶、Codex 无子代理/工具）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（全部 5 语新增 `tui.field.cost_enabled` 键并核对键集合 100% 相等）
- 测试：`internal/adapter/inbound/tui/studio_adaptive_layout_test.go`（新建），并运行 `internal/adapter/outbound/i18n` parity 测试与 `internal/arch_test.go`

**接口**：
- 消费：`T01`–`T05` 全部配置、布局、计费开关与具名 MCP 产出接口
- 产出：完整同步的 TUI 配置工作室模型、5 语词典键集合与四宿主实态 `PreviewService`

- [ ] **步骤 1：写失败测试**（新建 `internal/adapter/inbound/tui/studio_adaptive_layout_test.go`）
  - `TestStudioPaletteIncludesNewSegmentsAndNarrowPresetRows`：验证 `BuiltInModules` 含 `sandbox`/`quota:primary`/`quota:secondary`；切换到窄屏行编辑时 `activeMatrixRows()` 返回预设独立 `Narrow.Rows`（而非宽屏行）。
  - `TestStudioSection5TogglesCostEnabledAndUpdatesPreview`（对应 Scenario `Schema 校验、5 语键集合与架构测试全绿` 的 TUI 闭环）：验证 Section 5 默认显示 `cost.enabled` 关闭、按键切换为 `true` 后 `draft.Cost.Enabled` 变为 `true` 且实时预览出现费用文本；验证 5 语词典含 `tui.field.cost_enabled` 且键集合完全一致。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestStudioPaletteIncludesNewSegmentsAndNarrowPresetRows|TestStudioSection5TogglesCostEnabledAndUpdatesPreview" ./internal/adapter/inbound/tui`
  预期：断言失败（`BuiltInModules` 缺新段、Section 5 无 `cost.enabled` 字段、`activeMatrixRows` 回退宽屏行）。

- [ ] **步骤 3：最小实现**
  - 按上述文件清单更新 `tui/theme.go`、`tui/studio_forms.go`、`tui/studio_layout.go`、`preview_service.go` 与 5 语词典 JSON。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n ./internal/app` 和 `go vet ./... && go test -count=1 ./internal -run TestHexagonalArchitecture`
  预期：全部通过，5 语键集合 parity 绿，架构测试绿。

- [ ] **步骤 5：还原自查**
  执行 `go run ./cmd/agent-hud preview --host agy --width 120`、`--width 80`、`--host claude`、`--host pi`、`--host codex` 并启动 `go run ./cmd/agent-hud config` 核对 Section 2 窄屏行/新模块、Section 5 `cost.enabled` 开关与右侧 120/80 实时预览，与 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html` 逐宿主并排比对，确认全部还原要点一致且零超宽。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T06): sync TUI Config Studio, PreviewService, and 5-locale catalog with adaptive layout"`

红转绿记录：

---

## 执行记录
