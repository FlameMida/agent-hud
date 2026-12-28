# 自适应宽/窄双布局与四端统一视觉重设计 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：按 `final-hud-v8` 定稿落地材质 3 默认视觉、宽/窄/极窄三档独立内置预设（断点 `110` 列）、四宿主（Agy/Claude/Pi/Codex）× 官方订阅/第三方 API 自适应统一四锚点布局、Agy 双行共享降级右对齐配额、全链路具名 MCP、独立 `sandbox` 段、静默状态（仅待确认亮起）、默认关闭计费开关（`cost.enabled: false`）、优先级垂直预算与无 HUD TTFT 统一速率格式。

**Spec**：`.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/adaptive-layout-redesign-design.md`

**非目标与全局约束**：
- **非目标**：不改动 `ADR-0011` 单次宽度扣减、确定性边距收缩、5 级单行降级、10 色槽、零盘零锁 `RenderFallback` 与路径合法尾随空格语义；不新增第 11 颜色槽；不改动 4 层定价公式或配额仲裁算法；不在 `agent-hud -p` 移除 TTFT；不含借鉴 `agy-hud` 的 SQLite/Protobuf 上下文增强（已登记至 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md` 子项目 `#2`）。
- **全局约束**：Go 1.27 `CGO_ENABLED=0` 静态单二进制；六边形单向依赖 `cmd -> adapter -> app -> port -> domain`（`TestASTArchitectureBoundaries` 必须通过，`internal/domain/...` 含 `_test.go` 严禁导入 `internal/adapter`/`internal/app`/`os`/`net`，`internal/` 零 `func init()`）；`render`/`hook` 热路径零同步网络且恒返回退出码 `0`；5 语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）键集合 100% 一致；任意支持 `col` 的渲染行以 Go `uniseg` 测宽严格 `<= HostWidth`、零折行、零悬空分隔符、布局零尾随空格；Codex `UiTree` 守四项硬上限与版本门控（`<0.174.0` 走 `row(wrap)`）；严格向后兼容既有 `config.jsonc`（单显式 `layout.rows`、`hostOverrides.<host>.preset`、旧 `hideSegments: ["quota"]`、显式 `theme.separator`/`paddingLeft`、单槽 `quota` 与合并 `environment`）。

**架构与关键取舍**：
- 经第三方独立审查（Codex `gpt-6.3-astra`）解耦三处核心职责：① 配置来源追踪与宽/窄兼容在配置层独立完成（T01）；② 段能力映射与计费门控在应用层统一收口（T02）；③ 状态矩阵排版、共享配额降级、具名 MCP 链路、双发射器与垂直预算按层分治，确保每个任务独立转绿且 `domain` 测试零 `adapter` 导入（T03–T06），最后统一配置入口/动态预览并执行 CI 等价全量验收（T07）。
- 关键取舍详见 Spec「关键决策」：`ActiveSegmentCapabilities` 防止新配额槽绕过 `LoadFresh` 与 Agy `!SawBYOM`；`MCPInfo` 仅持久化有界 `UsedServers`/`ConfiguredServers`，`Active`/`Error` 按保留窗动态派生；`ApplyVerticalBudget` 按语义优先级淘汰活动行以保护底行 `mcp`/`sandbox`/`speed`。

**界面定稿**：`.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html`（来源 `final-hud-v8.html` SHA-256 `8278d758d84df5c61f2462727f1028d2ea3abb20399df1213b378a8635e9a795`，归档 SHA-256 `97a80dd37532be32c59e865c5314d802b2075ff14291c4f4a0f9dbc6323e2c70`）；界面约定摘要、组件映射表与还原要点见 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8-mapping.md`。

**测试命令**：
- 单个测试：`go test -v -count=1 -run <TestName> ./<pkg>`（Pi 适配器：`node --test --test-name-pattern="<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
- 受影响范围：`go test -race -count=1 ./internal/domain/... ./internal/app/... ./internal/adapter/outbound/collector/workspace/... ./internal/adapter/outbound/collector/transcript/... ./internal/adapter/outbound/host/pi/... ./internal/adapter/outbound/emitter/... ./internal/adapter/outbound/i18n/... ./internal/adapter/outbound/storage/cache/... ./internal/adapter/inbound/tui/... ./internal/adapter/inbound/cli/... ./internal/adapter/inbound/daemon/... ./internal/adapter/inbound/mcp/... && node --test adapters/pi/__tests__/*.test.ts`
- 全量：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 配置来源追踪、宽/窄兼容矩阵、能力映射与 `cost.enabled` | — | — | `Profile.{ExplicitWideRows,ExplicitNarrowRows,ExplicitHideSegments}`; `CostSpec.Enabled *bool`; `(Profile).CostEnabled() bool`; `(Profile).EffectivePaddingForWidth(int) (int, int)`; `(Profile).EffectivePresetName() string`; `ActiveSegmentCapabilities([]RowSpec) map[string]struct{}`; `ExpandHiddenSegments([]string) map[string]struct{}`; 更新后的 `PresetProfile`/`ThemePreset`/`DefaultMetricDisplaySpec`/`ApplyGlobalProfile`/`MergeWorkspaceOverlay`/`DiffProfile`/`ValidateAndCoerceSet`/`ValidateUnsetPath`/`ConfigService.Get`/`schemas/config.schema.json` |
| T02 应用层采集能力映射、`cost.enabled` 门控与上下文窗口解耦 | T01 | `CostEnabled()`, `ActiveSegmentCapabilities([]RowSpec)`, `EffectiveRows` | `RenderService` 能力驱动配额快照读取（v2+legacy）与 Agy `!SawBYOM` 门控; `needsTranscriptForCost`/`CostResolver`/`EvaluateTelemetryReadOnly`/`RenderService`/`InspectService`/`Daemon` 计费门控与 Pi 暂停恢复契约 |
| T03 自适应状态排版核心、材质 3、静默状态、独立 `sandbox` 与组内淡点 | T01 | `ExplicitWideRows`/`ExplicitNarrowRows`, `CostEnabled()`, `EffectivePaddingForWidth`, `ExpandHiddenSegments`, `PresetProfile`/`ThemePreset` | `SegmentNode.CompactGroup`; `layoutStateFacts`; 独立窄屏/极窄(`HostWidth<76`)初始化与 4 预设状态矩阵; `renderStatus`/`renderSandbox`/`renderEnvironment`/`renderCache`/`renderTokens`/`renderSpeed`/`renderCost`/基础 `renderQuotaSlot`; 5 语紧凑 HUD 短标签 |
| T04 Agy 双族配额共享降级、跨行右对齐、行末零尾空与 `formatQuotaReset` | T03 | `layoutStateFacts`, `Builder.Build`, `renderQuotaSlot` | 共享双族配额降级单元 `quotaAlignSpec`（按 `5h`/`7d` 窗口语义 + `uniseg` 实宽对齐、布局零尾空）; `formatQuotaReset(int64) string`（保留 `2d4h`） |
| T05 全四端具名 MCP 采集、合并、动态过期、深拷贝与双层脱敏 | T02, T03 | `ActiveSegmentCapabilities`, `Builder.Build`, `layout.RedactSensitive` | `hud.MCPInfo.{UsedServers,ConfiguredServers []string}` + `CloneMCPInfo`/`RedactMCPInfo`; `workspace`/`transcript`/`mergeCollectorResult`/`activity_merge`/`adapters/pi/state.ts`/`host/pi` 具名提取与 7 处脱敏; `renderMCP` 四级优先级动态派生渲染 |
| T06 双发射器零漂移、优先级垂直预算与 Pi Extension 同步 | T03, T04 | `LayoutIR`, `SegmentNode.CompactGroup`, `Builder.Build` | 同步 `"  "` 默认回退与组内 `" · "` 渲染的 `ansi.Emitter` & `uitree.Emitter`（守 `SupportsCol` 与四项硬上限）; 语义优先级淘汰 `ApplyVerticalBudget` 与 `adapters/pi/extension.ts` 同步限高 + `RenderFallback`/MCP 合法空帧保护 |
| T07 配置入口（CLI/TUI/Wizard/Pi）、动态预览统一与全仓 CI 验收 | T01, T02, T03, T04, T05, T06 | 全部新配置、段 ID、具名 MCP 与双发射器契约 | `tui.BuiltInModules`（含 `quota` 互斥）/ `SeparatorPresets` / `studio_layout` / `studio_forms` 三态 `cost.enabled` / `motion.go` + `PreviewService` 四端统一仿真 / `wizard.go` / `adapters/pi/commands.ts` / 5 语词典同步与全量回归验收 |

---

### 任务 1：配置来源追踪、宽/窄兼容矩阵、能力映射与 `cost.enabled`

**交付与验证**：打牢配置与兼容性地基 —— 引入非序列化 `ExplicitWideRows`/`ExplicitNarrowRows`/`ExplicitHideSegments` 追踪配置来源并冻结 5 态宽/窄兼容矩阵（防止旧 `layout.rows` 被内置 `Narrow.Rows` 覆盖、防止 `hostOverrides.<host>.preset` 混出跨预设行）；落地 `ActiveSegmentCapabilities` 与 `ExpandHiddenSegments`；落地 `cost.enabled`（默认 `false`，`isEmptyProfile`/`cleanupHostOverride` 保留显式 `false`、`ValidateAndCoerceSet`/`ValidateUnsetPath`/`ConfigService.Get`/Schema）；更新材质 3 默认值（`barWidth=8`/`narrowBarWidth=5`、`path.style="full"`/`maxLength=32`、`breakpoint=110`、默认分隔符 `"  "`、窄屏默认边距 `1/1`）及 4 套内置预设宽/窄双行。对应 Spec Requirements：`独立窄屏预设布局、显式行来源追踪与自适应默认边距`、`计费默认关闭开关（cost.enabled）`、`独立 sandbox 段位于底行 speed 之前并兼容旧 environment 与 hideSegments`、`默认视觉材质、组内分隔符、路径与 4 预设骨架`（配置层）。

**文件**：
- 修改：`internal/domain/config/profile.go`（`CostSpec.Enabled *bool`, `CostEnabled()`, `ExplicitWideRows`/`ExplicitNarrowRows`/`ExplicitHideSegments`, `DefaultMetricDisplaySpec()` 8/5, `DefaultPathStyle="full"`, `DefaultPathMaxLength=32`, `NarrowBreakpoint()` 110, `EffectivePaddingForWidth(int)`, `ActiveSegmentCapabilities([]RowSpec)`, `ExpandHiddenSegments([]string)`, `EffectiveRows` 兼容矩阵）
- 修改：`internal/domain/config/presets.go`（4 套预设宽/窄双行定义，含 `sandbox`/`quota:primary`/`quota:secondary`、移出默认 `session`）
- 修改：`internal/domain/config/themes.go`（6 套内置主题默认分隔符改为 `"  "`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`overlayProfileFields`、`cloneProfile` 正确传播 `Cost.Enabled`、显式行来源标记，并在 `preset` 切换时同步替换 `Narrow.Rows` 与 `HideSegments`）
- 修改：`internal/domain/config/diff.go`（`DiffProfile`、`isEmptyProfile` 处理 `Cost.Enabled` 保留显式 `false`）
- 修改：`internal/domain/config/validate.go`（`isKnownPath`、`validatePartsAndCoerce` 支持 `cost.enabled` 布尔校验与 `unset`）
- 修改：`internal/app/config_service.go`（`ConfigService.Get` 展示副本补齐有效 `Cost.Enabled`）
- 修改：`schemas/config.schema.json`（新增 `cost.enabled` 默认 `false`，更新 `breakpoint: 110`、`path.style: "full"`、`path.maxLength: 32`、`barWidth: 8`）
- 测试：`internal/domain/config/adaptive_layout_config_test.go`（新建），以及真实 JSONC 加载测试于 `internal/adapter/outbound/storage/jsonc/`；同步既有配置单测断言

**接口**：
- 消费：无
- 产出：
  - `Profile.ExplicitWideRows`, `Profile.ExplicitNarrowRows`, `Profile.ExplicitHideSegments`（`json:"-"`）
  - `CostSpec.Enabled *bool`（`json:"enabled,omitempty"`）与 `(p Profile) CostEnabled() bool`
  - `(p Profile) EffectivePaddingForWidth(widthBudget int) (left int, right int)`
  - `ActiveSegmentCapabilities(rows []RowSpec) map[string]struct{}`（将 `quota`/`quota:primary`/`quota:secondary` 均映射为 `"quota"`，`sandbox` 映射为 `"environment"` 与 `"sandbox"`）
  - `ExpandHiddenSegments(hide []string) map[string]struct{}`（`"quota"` 自动展开覆盖 `quota:primary`/`quota:secondary`）

- [ ] **步骤 1：写失败测试**
  - 在 `internal/domain/config/adaptive_layout_config_test.go` 编写：
    1. `TestExplicitRowsCompatMatrixAndHostPresetSwitch`（覆盖 A01/A02/A03 + Scenario `旧配置仅设 layout.rows 与 hostOverrides 切预设兼容`）：经 `ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`ResolveForHost`、`CloneProfile` 测试 5 种组合（未配置行、仅显式 `layout.rows`、仅显式 `layout.narrow.rows`、两者均显式、全局 `full` + `hostOverrides.pi.preset="zen"`、显式行恰好等于预设），验证 80 列窄屏与 `ExplicitWideRows`/`ExplicitNarrowRows` 行为准确无误。
    2. `TestNarrowDefaultMarginsAndExplicitOverride`：未显式设边距时 `EffectivePaddingForWidth(120)==(2,2)`、`EffectivePaddingForWidth(80)==(1,1)`；显式 `PaddingLeft=3, PaddingRight=3` 返 `(3,3)`；`HorizontalPadding=0` 沿既有语义回退默认。
    3. `TestActiveSegmentCapabilitiesAndHideSegmentsAlias`（覆盖 A04）：验证仅含 `quota:primary`/`quota:secondary` 的行在 `ActiveSegmentCapabilities` 中包含 `"quota"`；`ExpandHiddenSegments([]string{"quota"})` 同时匹配 `quota`/`quota:primary`/`quota:secondary`；`hideSegments: []string{}` 仍清除继承隐藏项。
    4. `TestCostEnabledTriStateValidationAndDiff`：验证默认 `CostEnabled()==false`、`ValidateAndCoerceSet("cost.enabled", "true", false)` / `"false"` 通过、`"maybe"` 报错、`ValidateUnsetPath("cost.enabled", false)` 通过、`DiffProfile` 与 `isEmptyProfile` 保留显式 `false`。
    5. `TestMaterial3DefaultsAndExplicitOverrides`：验证 8/5 柱宽、`full/32` 路径、断点 `110`、`"  "` 分隔符、ASCII `" | "`、显式覆写优先与默认不含 `session`。
  - 在 `internal/adapter/outbound/storage/jsonc/` 补真实 JSONC 加载测试验证旧配置仅写 `layout.rows` 后加载出的 `ExplicitWideRows == true && !ExplicitNarrowRows`。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestExplicitRowsCompatMatrixAndHostPresetSwitch|TestNarrowDefaultMarginsAndExplicitOverride|TestActiveSegmentCapabilitiesAndHideSegmentsAlias|TestCostEnabledTriStateValidationAndDiff|TestMaterial3DefaultsAndExplicitOverrides" ./internal/domain/config`
  预期：编译/断言失败（缺新字段与方法，旧默认断点 `100`、旧分隔符 `" │ "`、空 `Narrow.Rows`）。

- [ ] **步骤 3：最小实现**
  - 按文件清单实现配置来源追踪、宽/窄兼容矩阵、能力与隐藏别名、`CostSpec.Enabled` 全链路、`PresetProfile` 宽/窄 4 套预设、`ThemePreset` 双空格默认值、`ConfigService.Get` 与 `schemas/config.schema.json`。
  - 同步既有配置与 `ConfigService` 单测中依赖旧默认常量的基线断言。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/app -run "TestExplicitRows|TestNarrowDefault|TestActiveSegment|TestCostEnabled|TestMaterial3|TestConfig|TestStore"` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过，架构测试真实运行并绿。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): add explicit row provenance, capability mapping, cost.enabled, and Material 3 presets"`

红转绿记录：

---

### 任务 2：应用层采集能力映射、`cost.enabled` 门控与上下文窗口解耦

**交付与验证**：打通应用层关键数据依赖（关闭 P0-01 与 P1-07/08/09）—— `RenderService` 改用 `ActiveSegmentCapabilities` 驱动采集器剪枝、配额快照读取（v2 与旧版 `LoadFresh`）和 Agy `!SawBYOM` transcript 门控；全面落地 `cost.enabled` 门控（`needsTranscriptForCost`、无 resolver 路径、计费与账本零读写、解耦上下文窗口仍走目录/覆写解析、`InspectService` 同步策略与 Pi 修订暂停/恢复契约）。对应 Spec Requirements：`计费默认关闭开关（cost.enabled）与暂停恢复契约`、`Agy 多族配额双行共享降级右对齐与行末零尾空`（配额快照与 BYOM 隔离部分）、`四端状态栏速率格式统一`（Inspect TTFT 部分）。

**文件**：
- 修改：`internal/app/render_service.go`（`collectActiveSegments` 改用 `config.ActiveSegmentCapabilities` 驱动采集重叠、`applyQuotaAccessMatrix` 两处 `LoadFresh` 与 `shouldConditionallyRunTranscript` Agy `!SawBYOM`；`needsTranscriptForCost` 首行检查 `effProfile.CostEnabled()`；`!effProfile.CostEnabled()` 时清空 `state.Cost = nil` 并跳过传统账本与快照费用写入）
- 修改：`internal/app/cost_resolver.go`（`EvaluateReadOnlyWithPolicy` 当 `!prof.CostEnabled()` 时完成步骤 1–2 目录/覆写 `ResolveContextWindow` 后直接返回零盘结果，不读/写 `CostState`/`CostLedger`）
- 修改：`internal/app/telemetry_eval.go`（当 `!prof.CostEnabled()` 时仅应用 `ContextLimit`/`ResolvedContextPct` 并清空 `state.Cost = nil`）
- 修改：`internal/app/inspect_service.go`（当 `!effProfile.CostEnabled()` 时跳过 `BoundChannelHost` 与 `Ledger.Summarize` 读盘并保持上下文窗口解析、完整输出 JSON/`--plain`/TUI 的实测/估算 TTFT 与 provenance）
- 修改：`internal/adapter/inbound/daemon/server.go`（`hello` 仅在生效配置 `CostEnabled()` 时从 `CostState` 恢复修订锚点，关闭时响应省略费用修订字段）
- 测试：`internal/app/cost_and_quota_capabilities_test.go`（新建），并更新既有 `internal/app/*_test.go` 专门测试计费引擎的夹具显式设 `Cost.Enabled = boolPtr(true)`

**接口**：
- 消费：`T01` 的 `CostEnabled()`、`ActiveSegmentCapabilities([]RowSpec)`、`EffectiveRows`
- 产出：能力感知的 `RenderService` 配额读取与 Agy `!SawBYOM` 门控；零账本读写的 `cost.enabled=false` 全链路与 Pi 修订暂停/恢复行为

- [ ] **步骤 1：写失败测试**（新建 `internal/app/cost_and_quota_capabilities_test.go`）
  - `TestQuotaSplitSlotsTriggerLoadFreshAndAgyBYOMGate`（覆盖 A06/A07）：分别使用旧 `quota`、仅 `quota:primary`、仅 `quota:secondary`、双槽与全隐藏 5 种布局，验证 Agy/Claude/Pi/Codex 无内联配额但有有效快照时正确回填，且 Agy BYOM 切换时不借用/不写入/不同步旧订阅快照。
  - `TestDefaultCostDisabledZeroLedgerIOAndCatalogContextWindow`（覆盖 A11/A12 + Scenario `默认配置下四宿主隐藏费用、零账本读写但目录上下文窗口正常解析`）：
    - 使用计数型 `CostStateStore` 与 `LedgerStore`（真实文件名 `daily-cost-v2.json`）及目录夹具 `cat.Models["gemini-4-neon"].ContextWindow = 1_048_576`（区别于 builtin `1_000_000`）；
    - 覆盖四宿主（Agy/Claude/Pi/Codex）以及 `s.costResolver == nil` 宿主直报费用路径；
    - 断言 `Load/Save/Summarize/CommitCandidate` 调用次数全为 0、`daily-cost-v2.json` 未创建、`SessionSnapshot.State.Cost == nil`，且 `Context.Limit == 1_048_576`。
  - `TestCostEnabledTrueAndPiToggleBranchRecovery`（覆盖 A13 + Scenario `CLI/配置开启与切换 cost.enabled 恢复四端计费及 Pi 修订安全`）：验证四宿主（含 Pi）开启后正常计算与落账；验证 Pi `开 → 关 → 同分支前进/真实分叉 → 重开` 后修订与账本因果无错乱。
  - `TestInspectPreservesTTFTAcrossJSONPlainAndTUI`（Scenario `四宿主状态栏速率格式一致且 Inspect 三端输出保留 TTFT`）：验证 `InspectService`（JSON / `--plain` / TUI 数据模型）在 `cost.enabled == false` 下仍完整保留 Pi 实测与 Claude 估算 TTFT 与 provenance。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestQuotaSplitSlotsTriggerLoadFreshAndAgyBYOMGate|TestDefaultCostDisabledZeroLedgerIOAndCatalogContextWindow|TestCostEnabledTrueAndPiToggleBranchRecovery|TestInspectPreservesTTFTAcrossJSONPlainAndTUI" ./internal/app`
  预期：目标断言失败（`activeSet["quota"]` 漏掉新槽位导致快照未回填、`cost.enabled=false` 仍读/写了 `CostState` 和 `daily-cost-v2.json`）。

- [ ] **步骤 3：最小实现**
  - 按文件清单修改 `render_service.go`、`cost_resolver.go`、`telemetry_eval.go`、`inspect_service.go` 与 `daemon/server.go`。
  - 为既有专门验证 4 层定价/账本/Outbox 的单测显式传 `Cost.Enabled = boolPtr(true)`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/app ./internal/adapter/inbound/daemon` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T02): wire capability-based quota/transcript loading and full cost.enabled gating"`

红转绿记录：

---

### 任务 3：自适应状态排版核心、材质 3、静默状态、独立 `sandbox` 与组内淡点

**交付与验证**：在纯领域层打通完整的材质 3 与状态自适应 `LayoutIR` 排版（关闭 P1-01/02/06/13/14/16）：分离配置解析与状态排版（`layoutStateFacts` 覆盖 4 套预设 × 宽/窄/极窄 `<76` × 1族/2族/无配额/空闲/活动）；解除 80 列窄屏提前强设 `gitCompact`/`stripDetails` 的限制；在 `LayoutIR` 引入 `SegmentNode.CompactGroup` 表达组内 `" · "` 分隔符并参与测宽与淘汰（零悬空点）；实现静默 `renderStatus`、独立 `renderSandbox`、防复活 `renderEnvironment`、无柱 `renderCache`、无 HUD TTFT 统一 `renderSpeed`、`CostEnabled()` 门控 `renderCost` 与基础 `renderQuotaSlot` 分派；同步 5 语紧凑 HUD 短标签与 `translator_test.go`。对应 Spec Requirements：`独立窄屏预设布局`、`独立 sandbox 段`、`第三方 API / 无配额模式自适应右侧 Token 明细`、`默认视觉材质、组内分隔符、路径与 4 预设骨架`、`状态段静默化`、`四端状态栏速率格式统一`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 第 1–3 区（宽 120 / 窄 80 / 极窄 64 / 4 预设 / 订阅 & 3P API / 计费关 & 开 / 运行中 & 空闲 & 待确认），对应 `final-hud-v8-mapping.md` 组件映射第 1、2、3 行。

**文件**：
- 修改：`internal/domain/layout/ir.go`（`SegmentNode` 新增 `CompactGroup string` 字段，同组相邻段用组内淡点 `" · "` / ASCII `" . "` 拼接）
- 修改：`internal/domain/layout/metric.go`（默认 `cells=8`/`narrowCells=5`，`both` 格式去括号输出 `42% 420k/1M`）
- 修改：`internal/domain/layout/segments.go`（`renderStatus` 静默常规态仅 `confirm` + 显式 Vim/OutputStyle；`renderSandbox`；`renderEnvironment` 按过滤前 `rc.hasDeclaredSandbox` 决定是否省略沙箱；`renderCache` 默认 `barStyle="none"`；`renderTokens` 按宽/窄/右侧 3P API 态决定是否带 `(in↑ out↓)`；`renderSpeed` 统一 `⚡ <rate> · avg <avg>` / 极窄 `⚡ <N>/s` 无 HUD TTFT；`renderCost` 受 `CostEnabled()` 门控、宽 `$0.48 · 今日 $3.20` / 窄 `$0.48/$3.20` / 极窄 `$0.48`；基础 `renderQuotaSlot` 分派 `"quota:primary"` / `"quota:secondary"` 使本任务独立全绿）
- 修改：`internal/domain/layout/builder.go`（`layoutStateFacts` + `resolveAdaptivePresetRows` 覆盖 4 预设全状态矩阵；`EffectivePaddingForWidth`；窄屏路径上限 `24`、极窄 `<76` 档位；窄屏初始化不再提前强开 `gitCompact`/`stripDetails`；行测宽/淘汰感知 `CompactGroup` 组内分隔符；更新 `l5aDropOrder`/`l5cDropOrder` 含 `sandbox`/`quota:primary`/`quota:secondary`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（更新紧凑 HUD 短标签 `hud.ctx="ctx"`、`hud.q5h="5h"`、`hud.q7d="7d"`）
- 修改：`internal/adapter/outbound/i18n/translator_test.go`（同步新紧凑标签与静默状态断言，保留诊断语、外部语言包回退与 80 列东亚宽校验）
- 测试：`internal/domain/layout/adaptive_layout_ir_test.go`（新建，纯 `LayoutIR` 断言，**绝不导入 `internal/adapter`**），并更新既有 layout 测试中显式依赖旧 R5 默认视觉的基线断言（旧 1–45 列单行测试改用显式单行配置保留原有保护）

**接口**：
- 消费：`T01` 全部配置接口
- 产出：
  - `SegmentNode.CompactGroup string`
  - `layoutStateFacts`（`QuotaFamilyCount`, `HasQuota`, `HasTools`, `HasAgents`, `HasTasks`, `HasSpeed`, `HasSandbox`, `HasCost`, `HasTokens`, `HasCache`）
  - `renderSandbox(rc renderCtx) (SegmentNode, bool)`、`renderQuotaSlot(slot string, rc renderCtx) (SegmentNode, bool)`
  - 更新后的 `(*Builder).Build`（纯 `LayoutIR` 产出，含完整宽度矩阵守卫）

- [ ] **步骤 1：写失败测试**（新建 `internal/domain/layout/adaptive_layout_ir_test.go`，严格纯领域零 `adapter` 导入）
  - `TestFourPresetsWideNarrowTinyMatrixAndUnisegWidth`（覆盖 A20 + Scenarios `80 列窄屏切换独立多行布局且零核心缺失`、`极窄 60..75 列与 1..45 列渐进降级零超宽零悬空`）：遍历 `full`/`compact`/`minimal`/`zen` × `1, 2, 4, 8, 12, 16, 19, 20, 21, 22, 23, 24, 45, 60, 64, 75, 76, 79, 80, 81, 99, 100, 109, 110, 111, 120` 列（含 Claude `HostWidth=76`、中/英文、运行中/待确认），断言 80 列保留努力度/完整路径/Git/`420k/1M`/倒计时/`avg`，`<76` 启用极窄档，所有行按 `uniseg`（`⚡`=2 列）严格 `<= HostWidth`、零悬空分隔符。
  - `TestSandboxBeforeSpeedAndHideResurrectionGuard`（覆盖 A05 + Scenario `Agy 与 Codex 底行右展示沙箱于速率前，隐藏与老配置兼容无回弹`）：验证默认 `full` 底行右 `sandbox + speed`、老自定义仅 `environment` 仍输出沙箱、同时声明 `environment`+`sandbox` 且窄屏 `hideSegments:["sandbox"]` 时沙箱不复活。
  - `TestThirdPartyAPIPromotesTokensOnlyOnBuiltinPresets`（覆盖 A03 + Scenario `Claude 3P API 与 Agy BYOM 自动填充 Row 2 右侧 Token 明细且尊重显式行`）：验证内置 `full` 无配额时宽屏 Row 2 右升 `tokens (in↑ out↓)`；`ExplicitWideRows=true` 即使行内容与预设相同也不改写。
  - `TestStatusSilentUnlessConfirmAndEmptyFrame`（覆盖 A18 + Scenario `运行与空闲态静默、待确认态亮起且纯静默布局安全返回空帧`）：验证 `working`/`ready` 无 `status` 段、`confirm` 输出 `⚠ 待确认 (+1)`/`⚠ CONFIRM (+1)`；仅 `[["status"]]` 静默配置返回 `len(ir.Rows)==0`。
  - `TestCompactGroupDotSeparatorAndExplicitSeparator`（Scenario `默认样式、组内淡点与显式覆盖` IR 层）：验证 `tools`/`agents`/`tasks` 与 `mcp`/`environment` 带相同 `CompactGroup`，首段/中段隐藏无悬空 `" · "`，显式 `theme.separator` 保留。
  - `TestSpeedZeroHUDTTFTAndCostDisabledKeepsGitStashDollar`（覆盖 P2-03 + Scenario `四宿主状态栏速率格式一致` IR 层）：验证 `Speed` 含 `TTFTMs=310` 时 IR 文本不含 `TTFT` 且为 `⚡ 74 tok/s · avg 62`；`CostEnabled()==false` 时 IR 不含 `ID=="cost"` 段但 Git `Stashed:2` 仍输出 `$2`；`CostEnabled()==true` 覆盖 `$`/`¥`/`both`。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestFourPresetsWideNarrowTinyMatrixAndUnisegWidth|TestSandboxBeforeSpeedAndHideResurrectionGuard|TestThirdPartyAPIPromotesTokensOnlyOnBuiltinPresets|TestStatusSilentUnlessConfirmAndEmptyFrame|TestCompactGroupDotSeparatorAndExplicitSeparator|TestSpeedZeroHUDTTFTAndCostDisabledKeepsGitStashDollar" ./internal/domain/layout`
  预期：目标断言失败（旧窄屏强开 `stripDetails`、仍出 `⚙ WORKING`/HUD `TTFT`、`CompactGroup` 尚未存在）。

- [ ] **步骤 3：最小实现**
  - 按文件清单更新 `ir.go`、`metric.go`、`segments.go`、`builder.go`、5 语 JSON 与 `translator_test.go`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/domain/layout ./internal/adapter/outbound/i18n` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过，领域层零违规导入。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host claude --width 120`、`--width 80`、`--host pi`、`--host codex --width 120`、`--width 80`，对照 `spec/assets/final-hud-v8/index.html` 核对材质 3 进度条、无 `⚙ WORKING`、默认关计费、`sandbox` 位置与组内淡点（Codex 完整 `UiTree` 细节在 T06 闭环）。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T03): implement adaptive state layout matrix, Material 3, silent status, sandbox, and compact groups"`

红转绿记录：

---

### 任务 4：Agy 双族配额共享降级、跨行右对齐、行末零尾空与 `formatQuotaReset`

**交付与验证**：将多族配额（`quota:primary` + `quota:secondary`）升级为共享降级单元与窗口语义对齐器（关闭 P1-04/05）：两行左侧不对称时同步配额降级格式防错位；按窗口语义（`5h`/`7d`）而非数组下标计算最终 `uniseg` 渲染列宽，兼容缺失 reset、缺桶与 `LeftText`；中间倒计时右补、末项左补确保布局不生成尾随空格；引入 `formatQuotaReset` 保留 `2d4h` 精度。对应 Spec Requirement：`Agy 多族配额双行共享降级右对齐与行末零尾空（quota:primary / quota:secondary）`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的 Agy 官方订阅（运行中 / 空闲态 / 高水位告警 × 120 列 & 80 列），对应 `final-hud-v8-mapping.md` 组件映射第 4 行；核对宽屏 Row 2/3 右、窄屏 Row 3/4 右 `Gemini` 与 `3P` 垂直齐平、零尾空、80 列无柱零超宽。

**文件**：
- 修改：`internal/domain/layout/segments.go`（新增 `formatQuotaReset(sec int64) string`；完善 `quotaAlignSpec` 按窗口槽位 `5h`/`7d` 与最终 `uniseg` 可见宽对齐，支持缺 reset/缺桶/`LeftText`，末项左补零尾空；保留单槽 `quota` 向后兼容）
- 修改：`internal/domain/layout/builder.go`（当两行分别承载 `quota:primary` 与 `quota:secondary` 时，在行降级阶段同步共享配额降级档位 `sharedQuotaMode` 再二次对齐渲染，保证两行柱/百分比/倒计时格式一致）
- 测试：`internal/domain/layout/quota_split_align_test.go`（新建，纯 `LayoutIR` 断言，零 `adapter` 导入）

**接口**：
- 消费：`T03` 的 `Builder.Build` 与 `renderQuotaSlot`
- 产出：
  - `formatQuotaReset(sec int64) string`（`<60s -> <1m` / `XhYm` / `XdYh` / `Xd`）
  - 共享降级与窗口语义对齐的 `quotaAlignSpec` 与 `renderQuotaSlot`

- [ ] **步骤 1：写失败测试**（新建 `internal/domain/layout/quota_split_align_test.go`）
  - `TestAgyDualRowQuotaSharedDegradationAndAlignment`（覆盖 A08/A09 + Scenario `Agy 4 桶配额跨行共享降级齐平且无内联配额时正确回填快照` IR 层）：
    - 120 列：断言 `Gemini` 在正文 Row 2 右、`3P` 在正文 Row 3 右，`5h`/`7d` 窗口列宽与末项对齐，布局零尾随空格；`ResetInSec = 2*86400 + 4*3600` 渲染 `2d4h` 而非 `2d`。
    - 80 列：断言 `Gemini` 在正文 Row 3 右、`3P` 在正文 Row 4 右，均为无柱纯百分比 + 倒计时且跨行对齐、零尾空；单族 Codex 宽屏 3 行、窄屏 4 行。
    - 不对称压力测试：Row 3 左挂超长工具+子代理+任务触发配额降级时，Row 2 与 Row 3 共享一致的最终配额降级格式不错位。
    - 异常配额测试：一族无 reset（`ResetInSec=0`）、缺单桶、含 `LeftText` 时无错位填充、无尾空；老单槽 `quota` 向后兼容。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run TestAgyDualRowQuotaSharedDegradationAndAlignment ./internal/domain/layout`
  预期：目标断言失败（不对称行错位、缺 reset 错位、`2d4h` 被 `formatDurationShort` 截成 `2d`）。

- [ ] **步骤 3：最小实现**
  - 在 `segments.go` 实现 `formatQuotaReset` 与窗口语义对齐，在 `builder.go` 实现双族配额共享降级协同。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/domain/layout` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host agy --width 120` 与 `--width 80`（中/英文），对照 `spec/assets/final-hud-v8/index.html` 的 Agy 宽/窄屏，核对双行右缘齐平、零尾空与行号一致。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T04): add shared dual-family quota degradation, window-aligned columns, and formatQuotaReset"`

红转绿记录：

---

### 任务 5：全四端具名 MCP 采集、合并、动态过期、深拷贝与双层脱敏

**交付与验证**：打通全四端具名 MCP 端到端数据链路（关闭 P0-03 与 P1-10/11/12）：持久化仅存有界 `UsedServers`/`ConfiguredServers`，运行中与报错 MCP 名称结合当前时钟与 `ActivityRetentionSec` 动态派生防永久亮红；补齐 `mergeCollectorResult` 合并与全 7 处深拷贝+脱敏边界；修复 Pi 超过 6 次工具调用丢已用 MCP、`resetForSession` 残留及缺 `agy-<12hex>` 脱敏；实现 `renderMCP` 四级优先级渲染。对应 Spec Requirement：`具名 MCP 服务器状态全链路采集、动态过期与双层脱敏`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的「运行中」（Agy/Pi `▸ mcp:codegraph`、Claude `mcp:context7, blender` / 窄 `mcp:context7 +1`、Codex `mcp:blender`）与「待确认 + MCP 错」（`⚠ mcp:blender err`），对应 `final-hud-v8-mapping.md` 组件映射第 5 行。

**文件**：
- 修改：`internal/domain/hud/state.go`（`MCPInfo` 新增有界 `UsedServers`, `ConfiguredServers []string`；新增 `CloneMCPInfo`）
- 修改：`internal/domain/layout/redact.go`（新增 `RedactMCPServerName` 辅助）
- 修改：`internal/adapter/outbound/collector/workspace/collector.go`（`cachedWorkspaceInfo` 存排序脱敏且过滤 `agent-hud` 的 `MCPServerNames []string`，写入前脱敏并填 `state.MCP.ConfiguredServers`）
- 修改：`internal/adapter/outbound/collector/transcript/cursor.go`（`CursorState` 增有界 16 项 `MCPUsedServers []string`、同步更新 `clone()`、落盘前脱敏、`applyToState` 填 `state.MCP.UsedServers`）
- 修改：`internal/app/render_service.go`（更新 `mergeCollectorResult` 合并 `ConfiguredServers`（Pi 宿主优先于 workspace）与 `UsedServers`（去重截断至 16））
- 修改：`internal/app/activity_merge.go`（从 Hook MCP 活跃/已完成记录提取脱敏服务器名更新有界 `UsedServers`；活跃与错误态均保持由最终 `state.Tools` 驱动）
- 修改：`internal/app/swr_coordinator.go`（`cloneCanonicalState` 深拷贝 `MCPInfo` 切片）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（`cloneSessionSnapshot` 深拷贝 + `cloneAndRedactSessionSnapshot` 脱敏 `MCPInfo` 切片）
- 修改：`internal/app/inspect_redact.go`（`RedactExternalDTO` 深拷贝并脱敏 `MCPInfo` 切片）
- 修改：`adapters/pi/state.ts`（独立维护有界 16 项 `mcpUsedServers` 与 `mcpServerNames`（单名 `<=64` 字节、过滤 `agent-hud`），`resetForSession()` 全清含 `mcpServerCount=0`，`redactSensitive` 补齐 `agy-<12hex>`，IPC `payload.mcp` 输出 `server_names`/`used_servers` 且守载荷预算）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（解析 `mcp.server_names` 与 `mcp.used_servers` 写入 `state.MCP`）
- 修改：`internal/domain/layout/segments.go`（重写 `renderMCP`：动态扫描 `state.Tools` 结合 `NowUnixMs`/`ActivityRetentionSec` 派生错误名与活跃名，回退 `UsedServers` -> `ConfiguredServers` -> `ServerCount`，宽最多 2 个 `+N` / 窄最多 1 个 `+N`，单名 16/12 列截断与脱敏）
- 测试：`internal/domain/layout/mcp_named_render_test.go`（新建）、`internal/adapter/outbound/collector/workspace/collector_test.go`、`internal/app/activity_merge_test.go`、`internal/app/mcp_named_e2e_test.go`（新建真实 `RenderService -> mergeCollectorResult -> SessionSnapshot -> InspectService` 链路）、`adapters/pi/__tests__/v2_activity_and_restart.test.ts`

**接口**：
- 消费：`T02` 能力集与 `RenderService`、`T03` `Builder.Build` 与 `RedactSensitive`
- 产出：
  - `hud.MCPInfo.{UsedServers,ConfiguredServers []string}`、`hud.CloneMCPInfo(*MCPInfo) *MCPInfo`
  - Pi payload `mcp.{server_count,server_names,used_servers}`
  - 完整合并、动态过期、7 边界脱敏与四级优先级 `renderMCP`

- [ ] **步骤 1：写失败测试**
  - `internal/domain/layout/mcp_named_render_test.go`：`TestMCPNamedPriorityExpiryAndRedaction`（覆盖 A14 + Scenario `按运行时优先级显示具名 MCP`）：覆盖报错/运行中/已用/已配置/仅计数 5 态、超长与敏感名称先脱敏再截断、以及 T=103s（亮红）→ T=106s（超 5s 保留窗恢复正常）与 `activityRetentionSec=0` 不亮红。
  - `internal/adapter/outbound/collector/workspace/collector_test.go`：`TestWorkspaceCollectorExtractsRedactedMCPNames`（验证 `.mcp.json` 提取、排除 `agent-hud`、落盘缓存字节已脱敏）。
  - `internal/app/activity_merge_test.go`：`TestActivityMergePopulatesNamedMCPServers`（验证 Hook 活跃/完成/报错与 tombstone 清理）。
  - `internal/app/mcp_named_e2e_test.go`：`TestNamedMCPEndToEndRenderSnapshotInspectAndConcurrency`（覆盖 P0-03 + A16）：真实 `RenderService` 跑 `.mcp.json` + Transcript + Hook + `mergeCollectorResult` → 校验 ANSI 输出具名 MCP、`SessionSnapshot` 磁盘字节零敏感明文、`InspectService` DTO 脱敏、`computeNextActivityExpiry` 在错误过期后归零，以及 `-race` 并发 SWR 副本隔离。
  - `adapters/pi/__tests__/v2_activity_and_restart.test.ts`（覆盖 A15 + A16）：调用 `mcp__codegraph__find` 失败后再完成 6 次 `read`，断言 `toPayload(80).mcp.used_servers` 仍含 `"codegraph"`；`resetForSession()` 切新会话后 `mcp` 全清；含 `agy-0123456789ab` 名称在发送前即被掩码。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run TestMCPNamedPriorityExpiryAndRedaction ./internal/domain/layout && go test -v -count=1 -run TestWorkspaceCollectorExtractsRedactedMCPNames ./internal/adapter/outbound/collector/workspace && go test -v -count=1 -run "TestActivityMergePopulatesNamedMCPServers|TestNamedMCPEndToEndRenderSnapshotInspectAndConcurrency" ./internal/app && node --test adapters/pi/__tests__/v2_activity_and_restart.test.ts`
  预期：目标断言失败（缺切片字段、`mergeCollectorResult` 丢弃名称、Pi 6 次 `read` 后丢 `codegraph` 且未清 `server_count`、`agy-<12hex>` 未掩码）。

- [ ] **步骤 3：最小实现**
  - 按文件清单逐一更新全部 Go 与 Pi TypeScript 文件，保证 7 处边界均深拷贝+脱敏。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -v -count=1 ./internal/domain/layout ./internal/adapter/outbound/collector/workspace ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/storage/cache ./internal/app && node --test adapters/pi/__tests__/v2_activity_and_restart.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过，`-race` 零数据竞争。

- [ ] **步骤 5：还原自查**
  使用真实 `.mcp.json` + Hook/Transcript 集成夹具（经 `RenderService` 渲染，而非仅靠静态 `preview`）输出宽 120 / 窄 80 终端文本，对照 `spec/assets/final-hud-v8/index.html` 的「运行中」与「待确认 + MCP 错」核对具名 MCP 配色、截断与过期恢复。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T05): implement end-to-end named MCP collection, merge, dynamic expiry, and redaction"`

红转绿记录：

---

### 任务 6：双发射器零漂移、优先级垂直预算与 Pi Extension 同步

**交付与验证**：完成 ANSI 与 Codex `UiTree` 双发射器与垂直预算闭环（关闭 P1-03/14/15 与 P2-04）：同步双发射器空主题默认分隔符为 `"  "` 与 IR `CompactGroup` 组内 `" · "` 渲染；严格验证 Codex `SupportsCol` 版本门控（`>=0.174.0` 分层 `gap` 与 255/256/257 节点裁剪后核心底行存活 vs `<0.174.0` `row(wrap)`）；升级 `ApplyVerticalBudget` 为语义优先级淘汰（`Notice` 或 Pi `ExtensionStatus` 出现时优先折叠活动行保护底行 `mcp`/`sandbox`/`speed`）；对齐 `adapters/pi/extension.ts` 同步缓存裁剪与 `RenderFallback`/MCP 合法空帧不复活旧帧。对应 Spec Requirements：`默认视觉材质、组内分隔符、路径与 4 预设骨架`（发射器层）、`优先级感知垂直预算`、`状态段静默化`（合法空帧部分）。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的 Codex（120/80 列）与 Notice 场景，对应 `final-hud-v8-mapping.md` 组件映射第 3 行；验证 `agent-hud preview --host codex --format uitree` 输出真实 `UiTree` JSON。

**文件**：
- 修改：`internal/adapter/outbound/emitter/ansi/emitter.go`（空主题非 ASCII 回退改为 `"  "`；同行渲染感知 `SegmentNode.CompactGroup` 输出 `" · "` / ASCII `" . "`；确保布局对齐零尾空同时保留路径合法尾随空格）
- 修改：`internal/adapter/outbound/emitter/uitree/emitter.go`（空主题非 ASCII 回退改为 `"  "`；同行子组感知 `SegmentNode.CompactGroup` 经 `classifySeparator(" · ")` 输出 `gap:1, core:"·"` 与 ANSI 零漂移；主段间 `"  "` 保持 `row(gap:2)` 零分隔节点）
- 修改：`internal/domain/layout/builder.go`（`ApplyVerticalBudget` 当 `hudLines() > hudCapacity` 时按语义优先级淘汰正文行：纯活动行 → 次配额行 → 底行 → 上下文/主配额行 → Row 1 最后保留）
- 修改：`adapters/pi/extension.ts`（检查同步失配缓存限高与 Go 新优先级保持一致，防止失配缓存误裁超限）
- 测试：`internal/adapter/outbound/emitter/ansi/adaptive_layout_ansi_test.go`（新建）、`internal/adapter/outbound/emitter/uitree/adaptive_layout_uitree_test.go`（新建）、`internal/domain/layout/vertical_budget_priority_test.go`（新建）、`internal/adapter/inbound/mcp/` 空帧回归测试与 `adapters/pi/__tests__/`

**接口**：
- 消费：`T03` `SegmentNode.CompactGroup`、`T04` 共享配额对齐 `LayoutIR`
- 产出：双发射器零漂移渲染（ANSI + Codex `UiTree`）、语义优先级 `ApplyVerticalBudget` 与 Pi 同步缓存限高对齐

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/emitter/ansi/adaptive_layout_ansi_test.go`：验证默认 `"  "` + 组内 `" · "`、Agy 4 桶 120/80 列真实 ANSI 剥离后行末零尾空（但自定义末段含合法尾随空格的路径不被破坏）、单行不折行与显式 `theme.separator` 优先。
  - `internal/adapter/outbound/emitter/uitree/adaptive_layout_uitree_test.go`（覆盖 A17）：分层检查同侧主段 `gap==2` 无多余分隔节点、段内 `gap==0`、组内 `gap==1` + `"·"`、`SupportsCol==true`（`0.174.0`）多行零折行且在 255/256/257 节点边界仍保留底行 `mcp`/`sandbox`/`speed`、`SupportsCol==false`（`<0.174.0` 与版本未知）走 `row(wrap:"wrap", gap:3)`、纯静默布局输出 `"null"`。
  - `internal/domain/layout/vertical_budget_priority_test.go`（覆盖 A10）：测试 `hudCapacity` 为 `0, 1, 2, 3, 4, 5` × `{无, Notice, ExtStatus, Notice+ExtStatus}`，验证宽 4 行与 Agy 窄 5 行在叠加 Notice/ExtStatus 时优先折叠中间纯活动行、保护 Row 1 与底行 `mcp`/`sandbox`/`speed`。
  - 验证 `RenderFallback` 与 MCP 在仅 `[["status"]]` 静默布局下返回合法空帧（零盘零锁不复活旧帧，覆盖 A18）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 ./internal/adapter/outbound/emitter/ansi -run TestAdaptive && go test -v -count=1 ./internal/adapter/outbound/emitter/uitree -run TestAdaptive && go test -v -count=1 ./internal/domain/layout -run TestVerticalBudgetPriority`
  预期：目标断言失败（`ansi`/`uitree` 尚未处理 `CompactGroup` 与 `"  "` 回退，`ApplyVerticalBudget` 仍先删最后一行）。

- [ ] **步骤 3：最小实现**
  - 按文件清单修改 `ansi/emitter.go`、`uitree/emitter.go`、`builder.go` 与 `adapters/pi/extension.ts`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/domain/layout ./internal/adapter/outbound/emitter/... ./internal/adapter/inbound/mcp && node --test adapters/pi/__tests__/*.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host codex --format uitree --width 120`、`--width 80` 与 `go run ./cmd/agent-hud preview --host agy --width 120`、`--width 80`，核对真实 `UiTree` JSON 分层 `gap`、零冗余节点、以及 ANSI 输出与 `spec/assets/final-hud-v8/index.html` 的一致性。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T06): align ANSI/UiTree compact-group separators and priority-aware vertical budget"`

红转绿记录：

---

### 任务 7：配置入口（CLI/TUI/Wizard/Pi）、动态预览统一与全仓 CI 验收

**交付与验证**：打通全部用户配置入口与预览一致性（关闭 P1-17、P2-01/02/04/05）：同步 TUI 模块库（含 `quota` 与分槽互斥）、分隔符预设、Section 2 窄屏预设行读取、Section 5 `cost.enabled` 三态（`inherit/true/false`）、`motion.go` 动态预览与 `PreviewService` 静态预览统一（含 `--icons ascii` 不覆盖显式分隔符）、Wizard 与 Pi 交互菜单 `cost.enabled` 入口、5 语词典键同步，并执行 CLI 往返与全量 CI 等价验证。对应 Spec Requirement：`5 语短标签、Schema、TUI（含动态预览与 Wizard）、Pi 菜单与六边形架构同步`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 全部 4 宿主 × 宽 120 / 窄 80 × 计费关/开，对应 `final-hud-v8-mapping.md` 组件映射第 6 行；验证 TUI 配置工作室（动态负载开/关与 reduced motion）、Wizard 与 `agent-hud preview`。

**文件**：
- 修改：`internal/adapter/inbound/tui/theme.go`（`BuiltInModules` 增 `"sandbox"`, `"quota:primary"`, `"quota:secondary"`；`SeparatorPresets` 首位加入 `"  "`）
- 修改：`internal/adapter/inbound/tui/studio_layout.go`（`activeMatrixRows` 编辑窄屏行时优先读取预设 `Narrow.Rows`；`ModulePlacement`/`TryAddPaletteModule` 禁止旧 `quota` 与 `quota:primary`/`quota:secondary` 混放）
- 修改：`internal/adapter/inbound/tui/studio_forms.go`（Section 5 增 `cost.enabled` 三态编辑，支持 `backspace`/`u` 恢复 `nil` 继承；同步 Section 2 默认断点 `110` 与路径 `full/32` 展示）
- 修改：`internal/adapter/inbound/tui/motion.go`（与 `PreviewService` 统一四端仿真特征：Agy 4 桶、Claude/Pi 无沙箱、具名 MCP、完整 `SpeedInfo`、完整路径 `~/workspace/agent-hud`、保留 Codex 真实工具/MCP 能力示例）
- 修改：`internal/adapter/inbound/tui/wizard.go`（在 Step 4 货币步骤同步提供 `cost.enabled` 开关或明确提示，保留既有全局布局基线不丢失）
- 修改：`internal/app/preview_service.go`（修复 `--icons ascii` 仅在 `Theme.Separator == ""` 时设 `" | "` 不覆写显式分隔符；更新 `sampleState` 具名 MCP 与四端真实能力）
- 修改：`adapters/pi/commands.ts`（在 Pi 交互配置菜单暴露 `cost.enabled` 开关 `true/false/inherit`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（5 语同步新增 `tui.field.cost_enabled` 及相关三态文案，保证键集合 100% 一致）
- 测试：`internal/adapter/inbound/tui/studio_adaptive_layout_test.go`（新建）、`internal/adapter/inbound/cli/config_cost_enabled_cli_test.go`（新建 CLI 往返测试）、`adapters/pi/__tests__/`

**接口**：
- 消费：`T01`–`T06` 全部接口
- 产出：完整同步的 CLI / TUI Studio（动静一致预览）/ Wizard / Pi 菜单 / 5 语词典与全量 CI 验证结果

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/tui/studio_adaptive_layout_test.go`（覆盖 A19）：验证 `BuiltInModules` 含新段且 `quota` 与分槽互斥；切换窄屏行编辑返回预设 `Narrow.Rows`；Section 5 `cost.enabled` 支持 `inherit -> true -> false -> inherit` 三态且实时驱动预览；开/关 `LoadAnimator`（`motion.go`）与静态 `PreviewService` 四宿主语义一致（Agy 4 桶、Claude/Pi 无沙箱、具名 MCP、完整路径）；Wizard 保存后不丢既有全局布局。
  - `internal/adapter/inbound/cli/config_cost_enabled_cli_test.go`（覆盖 P2-01）：真实 CLI 执行 `agent-hud config set cost.enabled=true`、`hostOverrides.pi.cost.enabled=false`、`unset hostOverrides.pi.cost.enabled`、`unset cost.enabled`、`undo` 与非法值 `cost.enabled=maybe` 校验。
  - 验证 `PreviewService` 传入 `--icons ascii` 时不覆写用户显式 `theme.separator`。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestStudio|TestMotion|TestWizard" ./internal/adapter/inbound/tui && go test -v -count=1 -run TestConfigCostEnabledCLI ./internal/adapter/inbound/cli`
  预期：目标断言失败（缺新段互斥、`cost.enabled` 控件、`motion.go` 旧双桶/全沙箱、`--icons ascii` 覆写分隔符）。

- [ ] **步骤 3：最小实现**
  - 按文件清单更新 `tui/{theme,studio_layout,studio_forms,motion,wizard}.go`、`preview_service.go`、`adapters/pi/commands.ts` 与 5 语 JSON。

- [ ] **步骤 4：确认绿并跑全套快检与 CI 等价全量检查**
  运行：
  - 目标测试：`go test -v -count=1 ./internal/adapter/inbound/tui ./internal/adapter/inbound/cli ./internal/adapter/outbound/i18n ./internal/app`
  - 快检：`go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  - 全量验证（留待确认全仓无回归）：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`
  预期：全部通过，5 语键集合 parity 绿，竞态与 `CGO_ENABLED=0` 静态测试全绿。

- [ ] **步骤 5：还原自查**
  执行 `go run ./cmd/agent-hud preview --host agy --width 120`、`--width 80`、`--host claude`、`--host pi`、`--host codex --format uitree` 并启动 `go run ./cmd/agent-hud config` 检查 Section 2 窄屏行/新模块、Section 5 `cost.enabled` 三态、动态负载开/关与右侧 120/80 实时预览，与 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html` 逐宿主并排比对，确认全部还原要点一致且零超宽。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T07): sync CLI, TUI Studio/motion/Wizard, Pi menu, PreviewService, and 5-locale catalog"`

红转绿记录：

---

## 执行记录
