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
- 经两轮第三方独立审查（Codex `gpt-6.3-astra`）解耦并收口关键契约：① 配置来源区分（稀疏 vs 已解析 `ProvenanceResolved`）、预设能力并集、CLI 原生 JSON Patch 布尔分类与基础新槽位兼容分派在 T01 一次打牢，保证每一步可独立转绿；② 应用层能力映射、v2 配额读取门控、`cost.enabled` 全链路、Inspect 显式关态与 Pi `hello` 延后至首次 scoped `render` 的 Rule 3 优先有界重同步在 T02 收口并同步迁移全部受影响旧测试；③ 统一相邻段分隔符解析、共享配额有限收敛与 L5b、具名 MCP 零 ID 泄露旁路与 6-tool 错态保活、Codex `limits.go` 底行优先裁剪与 `HudLineRoles` 垂直预算按层分治（T03–T06），最后统一配置入口、跨层预览一致性并执行核心测试与本地 CI 对齐验收（T07）。
- 关键取舍详见 Spec「关键决策」：`ActiveSegmentCapabilitiesForProfile` 以内置预设能力并集驱动预剪枝；`MCPInfo` 仅持久化有界 `UsedServers`/`ConfiguredServers` 且采用不透明/脱敏工具 ID 彻底阻断旁路；`ApplyVerticalBudget` 与 Pi `HudLineRoles` 按精确 `bodyCap` 真值表保护底行 `mcp`/`sandbox`/`speed`。

**界面定稿**：`.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html`（来源 `final-hud-v8.html` SHA-256 `8278d758d84df5c61f2462727f1028d2ea3abb20399df1213b378a8635e9a795`，归档 SHA-256 `97a80dd37532be32c59e865c5314d802b2075ff14291c4f4a0f9dbc6323e2c70`）；界面约定摘要、组件映射表与还原要点见 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8-mapping.md`。

**测试命令**：
- 单个测试：`go test -v -count=1 -run <TestName> ./<pkg>`（Pi 适配器：`node --test --test-name-pattern="<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
- 受影响范围：`go test -race -count=1 ./internal/domain/... ./internal/app/... ./internal/adapter/outbound/collector/workspace/... ./internal/adapter/outbound/collector/transcript/... ./internal/adapter/outbound/host/pi/... ./internal/adapter/outbound/emitter/... ./internal/adapter/outbound/i18n/... ./internal/adapter/outbound/storage/cache/... ./internal/adapter/inbound/tui/... ./internal/adapter/inbound/cli/... ./internal/adapter/inbound/daemon/... ./internal/adapter/inbound/mcp/... && node --test adapters/pi/__tests__/*.test.ts`
- Go/TS 核心测试套件：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`
- 本地 CI 对齐检查（对应 `.github/workflows/ci.yml`）：`test -z "$(gofmt -l .)" && go mod tidy && git diff --exit-code go.mod go.sum && go vet ./...` + 上述 Go/TS 核心测试套件 + `sh -n scripts/ensure-binary.sh scripts/install.sh && python3 -m unittest discover -s scripts -p '*_test.py' -v && python3 scripts/bump-version.py --verify-sync` +（若本机已安装工具则执行，否则在验收报告标明未安装跳过）`golangci-lint run` / `govulncheck ./...` 与 `make build-all && make checksums`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 配置来源区分、宽/窄兼容、预设能力并集、`cost.enabled` 与基础槽位兼容 | — | — | `Profile.{ProvenanceResolved,ExplicitWideRows,ExplicitNarrowRows,ExplicitHideSegments}`; `CostSpec.Enabled *bool`; `(Profile).CostEnabled() bool`; `(Profile).EffectivePaddingForWidth(int) (int, int)`; `(Profile).EffectiveMinGapForWidth(int) int`; `ActiveSegmentCapabilities([]RowSpec)` & `ActiveSegmentCapabilitiesForProfile(Profile, string, int)`; `ExpandHiddenSegments([]string)`; `config_lifecycle_cmd.go` JSON Patch 布尔分类; `preview_service.go` `applyDraftProfile`/`--preset` 来源保留与重置; `segments.go` 基础 `quota:primary`/`quota:secondary`/`sandbox` 兼容分派; `schemas/config.schema.json` |
| T02 应用层能力映射、`cost.enabled` 门控、Inspect 显式关态与 Pi 因果重同步 | T01 | `CostEnabled()`, `ActiveSegmentCapabilitiesForProfile`, `EffectiveRows`, 基础 `quota:primary` 分派 | `RenderService` 能力驱动配额回填（含 v2 仲裁读盘门控）与 Agy `!SawBYOM` 门控; `CostResolver`/`TelemetryEval`/`InspectService`（+ `port.InspectReport.CostEnabled` 与 TUI/`--plain` 显式未开计费文案及 5 语键）; `daemon/server.go` `hello` 去 `CostState` 读取 + `SessionRevisionResyncNeeded` 跨层契约 + `adapters/pi/{client,extension}.ts` Rule 3 优先有界单次重同步; 全仓受影响既有计费/锁/Outbox/回执测试迁移 |
| T03 自适应状态排版核心、材质 3、静默状态、独立 `sandbox` 与统一组内分隔符 | T01 | `ProvenanceResolved`/`Explicit*`, `CostEnabled()`, `EffectivePaddingForWidth`, `EffectiveMinGapForWidth`, `ExpandHiddenSegments` | `SegmentNode.CompactGroup`; `layout.InterSegmentSeparator`; `layoutStateFacts`; 独立窄屏/极窄(`HostWidth<76`)与 4 预设状态矩阵; `renderStatus`/`renderSandbox`/`renderEnvironment`/`renderCache`/`renderTokens`/`renderSpeed`/`renderCost`/基础 `renderQuotaSlot`; 5 语紧凑 HUD 短标签与 `phase3_app_test.go` 断点迁移 |
| T04 Agy 双族配额共享降级收敛、L5b 能力化、缺桶/非标准窗口与 `formatQuotaReset` | T03 | `layoutStateFacts`, `Builder.Build`, `renderQuotaSlot` | 共享双族配额降级单元 `quotaAlignSpec`（二次渲染复测 `<=3` 步收敛、缺末桶零尾空自然右齐平、保留 Pi/Codex/Agy 非标准窗口）; L5b 槽位能力识别 `hasQuotaSegmentNode`; `formatQuotaReset(int64) string`（保留 `2d4h`） |
| T05 全四端具名 MCP 采集、合并、动态过期、防 ID 旁路与 Pi 错态保活 | T02, T03 | `ActiveSegmentCapabilitiesForProfile`, `Builder.Build`, `layout.RedactSensitive` | `hud.MCPInfo.{UsedServers,ConfiguredServers []string}` + `CloneMCPInfo`; 不透明/脱敏工具 ID（Pi `pi-call-<seq>-<ts>` + Go `opaqueToolCallID` 覆盖 `ActiveTools`/`ToolChip.ID`/`AgentIDIndex`/`SeenCompletedIDs`/Snapshot/Inspect）; Pi 6-tool IPC 优先保留未过期 MCP 错态 + 3 场景 `resetForSession`; `renderMCP` 四级优先级动态派生渲染 |
| T06 双发射器零漂移、Codex 257 节点底行保护、精确垂直预算与 Pi `HudLineRoles` | T03, T04 | `LayoutIR`, `SegmentNode.CompactGroup`, `InterSegmentSeparator`, `Builder.Build` | 同步 `"  "` 与组内 `" · "` 的 `ansi.Emitter` & `uitree.Emitter`; `uitree/limits.go` 非序列化 `prunePriority` 保底行存活; `RowNode.Role` + 精确 `bodyCap` 真值表 `ApplyVerticalBudget`; `HudLineRoles []string` 贯通 `port`/`daemon`/`adapters/pi/{client,extension}.ts` + 旧 Daemon 兼容降级 + 合法空帧保护 |
| T07 配置入口（CLI/TUI/Wizard/Pi）、跨层预览一致性与核心套件/CI 验收 | T01, T02, T03, T04, T05, T06 | 全部新配置、来源追踪、段 ID、具名 MCP 与双发射器契约 | `tui.BuiltInModules`（含 `quota` 互斥）/ `SeparatorPresets` / `studio_layout` / `studio_forms` 三态 `cost.enabled` / `motion.go` + `PreviewService` 跨层一致性 / `wizard.go` / `adapters/pi/commands.ts` / 5 语词典同步与 Go/TS 核心套件 + 本地 CI 对齐验收 |

---

### 任务 1：配置来源区分、宽/窄兼容、预设能力并集、`cost.enabled` 与基础槽位兼容

**交付与验证**：打牢配置、兼容性与可独立转绿地基 —— 引入非序列化 `ProvenanceResolved`/`ExplicitWideRows`/`ExplicitNarrowRows`/`ExplicitHideSegments` 严格区分稀疏配置与已解析 `Profile`（防旧 `layout.rows` 被内置 `Narrow.Rows` 覆盖、防 `config preview` 二次合并误标内置预设为显式行、确保 `--preset` 与 `hostOverrides.<host>.preset` 同步切换宽/窄行并重置显式标记）；落地 `ActiveSegmentCapabilities` + `ActiveSegmentCapabilitiesForProfile`（内置预设按全状态分支并集计算）与 `ExpandHiddenSegments`；落地 `cost.enabled`（默认 `false`、`isEmptyProfile`/`cleanupHostOverride` 保留显式 `false`、`ValidateAndCoerceSet`/`ValidateUnsetPath`/`ConfigService.Get`/Schema，并补齐 `config_lifecycle_cmd.go` 原生 JSON Patch 布尔分类）；更新材质 3 默认值（`barWidth=8`/`narrowBarWidth=5`、`path.style="full"`/`maxLength=32`、`breakpoint=110`、默认分隔符 `"  "`、窄屏默认边距 `1/1` 与 `EffectiveMinGapForWidth` 窄屏 `2`/宽屏 `4`）、4 套内置预设宽/窄双行，并同步在 `segments.go` 放入 10 行基础槽位兼容分派（`quota:primary` → `renderQuota(rc)`，`quota:secondary`/`sandbox` 暂返空），确保 T01 与 T02 均无断层独立转绿。对应 Spec Requirements：`独立窄屏预设布局、显式行来源追踪与自适应默认边距`、`计费默认关闭开关（cost.enabled）`、`独立 sandbox 段`（隐藏别名部分）、`默认视觉材质`（配置层）。

**文件**：
- 修改：`internal/domain/config/profile.go`（`CostSpec.Enabled *bool`, `CostEnabled()`, `ProvenanceResolved`/`ExplicitWideRows`/`ExplicitNarrowRows`/`ExplicitHideSegments`, `DefaultMetricDisplaySpec()` 8/5, `DefaultPathStyle="full"`, `DefaultPathMaxLength=32`, `NarrowBreakpoint()` 110, `EffectivePaddingForWidth(int)`, `EffectiveMinGapForWidth(int)`, `ActiveSegmentCapabilities([]RowSpec)`, `ActiveSegmentCapabilitiesForProfile(Profile, string, int)`, `ExpandHiddenSegments([]string)`, `EffectiveRows` 兼容矩阵）
- 修改：`internal/domain/config/presets.go`（4 套预设宽/窄双行定义，含 `sandbox`/`quota:primary`/`quota:secondary`、移出默认 `session`，`PresetProfile` 置 `ProvenanceResolved = true` 且三个 `Explicit* = false`）
- 修改：`internal/domain/config/themes.go`（6 套内置主题默认分隔符改为 `"  "`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`overlayProfileFields`、`cloneProfile` 正确传播 `Cost.Enabled`，区分稀疏输入 vs `ProvenanceResolved == true` 已解析 `Profile` 保留来源标记，并在 `preset` 切换时同步替换 `Narrow.Rows`/`HideSegments` 并重置三个 `Explicit*`）
- 修改：`internal/domain/config/diff.go`（`DiffProfile`、`isEmptyProfile` 处理 `Cost.Enabled` 保留显式 `false`）
- 修改：`internal/domain/config/validate.go`（`isKnownPath`、`validatePartsAndCoerce` 支持 `cost.enabled` 布尔校验与 `unset`）
- 修改：`internal/app/config_service.go`（`ConfigService.Get` 展示副本补齐有效 `Cost.Enabled`）
- 修改：`internal/app/preview_service.go`（`applyDraftProfile` 保留已解析 `DraftProfile` 的 `Explicit*` 来源标记不被二次合并污染；`--preset` 覆盖时重置三个 `Explicit*` 并置 `ProvenanceResolved = true`）
- 修改：`internal/adapter/inbound/cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 在 `case "cost":` 下将 `"enabled"` 归为 `kindBool`，自动覆盖 `hostOverrides.<host>.cost.enabled`）
- 修改：`internal/domain/layout/segments.go`（最小兼容分派：`case "quota:primary": return renderQuota(rc)`、`case "quota:secondary", "sandbox": return SegmentNode{}, false`）与 `internal/app/render_service.go`（`collectActiveSegments` 先委托 `config.ActiveSegmentCapabilities(rows)`，确保 T01 切换预设后全仓现有 `internal/app` 配额与渲染测试即刻转绿，T02 再升级至 `ActiveSegmentCapabilitiesForProfile` 并补 v2 仲裁门控）
- 修改：`schemas/config.schema.json`（新增 `cost.enabled` 默认 `false`，更新 `breakpoint: 110`、`path.style: "full"`、`path.maxLength: 32`、`barWidth: 8`）
- 测试：`internal/domain/config/adaptive_layout_config_test.go`（新建），`internal/adapter/outbound/storage/jsonc/` 真实 JSONC 加载测试，`internal/adapter/inbound/cli/` JSON Patch 布尔校验测试，以及更新受 4 行默认 `full` 预设首次影响的 `internal/adapter/inbound/cli/preview_cli_test.go` 行数断言（保留 `maxWidth` 与非空校验）与既有配置单测基线断言

**接口**：
- 消费：无
- 产出：
  - `Profile.{ProvenanceResolved,ExplicitWideRows,ExplicitNarrowRows,ExplicitHideSegments}`（`json:"-"`）
  - `CostSpec.Enabled *bool`（`json:"enabled,omitempty"`）与 `(p Profile) CostEnabled() bool`
  - `(p Profile) EffectivePaddingForWidth(widthBudget int) (left int, right int)` 与 `(p Profile) EffectiveMinGapForWidth(widthBudget int) int`
  - `ActiveSegmentCapabilities(rows []RowSpec) map[string]struct{}` 与 `ActiveSegmentCapabilitiesForProfile(p Profile, hostID string, widthBudget int) map[string]struct{}`
  - `ExpandHiddenSegments(hide []string) map[string]struct{}`（`"quota"` 自动展开覆盖 `quota:primary`/`quota:secondary`）

- [ ] **步骤 1：写失败测试**
  - 在 `internal/domain/config/adaptive_layout_config_test.go` 编写：
    1. `TestExplicitRowsCompatMatrixAndSecondaryMergeProvenance`（覆盖 A01/A02/A03 + Scenario `旧配置仅设 layout.rows、config preview 二次合并与 hostOverrides 切预设兼容`）：经 `ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`ResolveForHost`、`CloneProfile` 与已解析 `Profile` 二次合并测试 6 种组合（未配置行、仅显式 `layout.rows`、仅显式 `layout.narrow.rows`、两者均显式、全局 `full` + `hostOverrides.pi.preset="zen"`、已解析内置 `full` 再次经过 `MergeWorkspaceOverlay` 保持 `!ExplicitWideRows && !ExplicitNarrowRows`、显式行再叠加 `--preset zen` 重置三个 `Explicit*`）。
    2. `TestNarrowDefaultMarginsMinGapAndExplicitOverride`：未显式设时 `EffectivePaddingForWidth(120)==(2,2)`、`EffectivePaddingForWidth(80)==(1,1)`、`EffectiveMinGapForWidth(120)==4`、`EffectiveMinGapForWidth(80)==2`；显式 `PaddingLeft=3, PaddingRight=3, MinGap=5` 优先返回显式值；`HorizontalPadding=0` 沿既有语义回退默认。
    3. `TestActiveSegmentCapabilitiesUnionAndHideAlias`（覆盖 A04 + P1-R2）：验证仅含 `quota:primary`/`quota:secondary` 的行映射 `"quota"`；内置 `compact` 预设在 `ActiveSegmentCapabilitiesForProfile(p, "claude", 80)` 中返回全状态并集（含 `speed`/`mcp`/`tokens`/`quota`），显式自定义行严格按声明行计算；`ExpandHiddenSegments([]string{"quota"})` 同时隐藏三者且从能力集中扣除；`hideSegments: []string{}` 仍清除继承隐藏项。
    4. `TestCostEnabledTriStateValidationAndDiff`：验证默认 `CostEnabled()==false`、`ValidateAndCoerceSet("cost.enabled", "true", false)` / `"false"` 通过、`"maybe"` 报错、`ValidateUnsetPath("cost.enabled", false)` 通过、`DiffProfile` 与 `isEmptyProfile` 保留显式 `false`。
    5. `TestMaterial3DefaultsAndExplicitOverrides`：验证 8/5 柱宽、`full/32` 路径、断点 `110`、`"  "` 分隔符、ASCII `" | "`、显式覆写优先与默认不含 `session`。
  - 在 `internal/adapter/outbound/storage/jsonc/` 补真实 JSONC 加载测试验证旧配置仅写 `layout.rows` 后加载出的 `ProvenanceResolved && ExplicitWideRows && !ExplicitNarrowRows`。
  - 在 `internal/adapter/inbound/cli/` 补原生 JSON Patch 测试：`agent-hud config apply --patch-json '{"set":{"cost.enabled":true}}'`、`--patch-stdin`、`--dry-run` 与 `hostOverrides.pi.cost.enabled: false` 往返通过。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestExplicitRowsCompatMatrixAndSecondaryMergeProvenance|TestNarrowDefaultMarginsMinGapAndExplicitOverride|TestActiveSegmentCapabilitiesUnionAndHideAlias|TestCostEnabledTriStateValidationAndDiff|TestMaterial3DefaultsAndExplicitOverrides" ./internal/domain/config`
  预期：编译/断言失败（缺新字段与方法，旧默认断点 `100`、旧分隔符 `" │ "`、空 `Narrow.Rows`，`config_lifecycle_cmd.go` 拒绝 `cost.enabled` JSON 布尔值）。

- [ ] **步骤 3：最小实现**
  - 按文件清单实现配置来源追踪、宽/窄兼容矩阵、预设能力并集与隐藏别名、`CostSpec.Enabled` 全链路、`config_lifecycle_cmd.go` 布尔分类、`preview_service.go` 来源保留与重置、`segments.go` 基础槽位兼容分派、`PresetProfile` 宽/窄 4 套预设、`ThemePreset` 双空格默认值、`ConfigService.Get` 与 `schemas/config.schema.json`。
  - 同步既有配置、`ConfigService` 与 `cli/preview_cli_test.go`（`full` 宽/窄行数，保留宽上限与非空检查）基线断言。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 -run "TestExplicitRows|TestNarrowDefault|TestActiveSegment|TestCostEnabled|TestMaterial3|TestConfig|TestStore|TestPreview|TestPatch|TestReviewClaude" ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli ./internal/app` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过，架构测试真实运行并绿。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): add provenance tracking, preset capability union, cost.enabled patch support, and compat dispatch"`

红转绿记录：

---

### 任务 2：应用层能力映射、`cost.enabled` 门控、Inspect 显式关态与 Pi 因果重同步

**交付与验证**：打通应用层关键数据依赖与跨进程契约 —— `RenderService` 改用 `ActiveSegmentCapabilitiesForProfile` 驱动采集器剪枝、配额快照读取（无内联配额且无 `"quota"` 能力时同步门控 v2 `LoadArbitratedState` 与旧版 `LoadFresh`）和 Agy `!SawBYOM` transcript 门控；全面落地 `cost.enabled` 门控（`needsTranscriptForCost`、无 resolver 宿主直报路径、计费与账本零读写、解耦上下文窗口仍走目录/覆写解析）；统一 `InspectService` 提前解析配置并在 `port.InspectReport` 增加 `CostEnabled bool`（TUI/`--plain` 明确显示未开启计费而非 `$0.00`，并清掉历史快照旧费用，5 语同步 `inspect.ledger.disabled`）；`daemon/server.go` `hello` 不再直接读 `CostState`，将 Pi 修订恢复延迟至首次完整作用域 `render`，通过 `SessionRevisionResyncNeeded` 在 `adapters/pi/{client,extension}.ts` 实现严守 **Rule 3 优先于 Rule 4** 的有界单次重同步；同步迁移全部受默认关闭计费影响的既有测试夹具（保留 100% 原有锁竞争/Outbox/回执断言）。对应 Spec Requirements：`计费默认关闭开关（cost.enabled）与暂停恢复因果契约`、`Agy 多族配额`（快照回填与 BYOM 隔离部分）、`四端状态栏速率格式统一`（Inspect TTFT 部分）。

**文件**：
- 修改：`internal/port/inbound.go`（`RenderResult` 与 `PreparedRender` 新增 `SessionRevisionResyncNeeded bool`；`InspectReport` 新增 `CostEnabled bool \`json:"costEnabled"\``）
- 修改：`internal/app/render_service.go`（改用 `config.ActiveSegmentCapabilitiesForProfile` 驱动采集重叠、`computeNextActivityExpiry`、`applyQuotaAccessMatrix`（无内联配额且无 `"quota"` 能力时跳过 v2 `LoadArbitratedState` 与旧版 `LoadFresh`）与 `shouldConditionallyRunTranscript` Agy `!SawBYOM`；`needsTranscriptForCost` 首行检查 `effProfile.CostEnabled()`；`!effProfile.CostEnabled()` 时清空 `state.Cost = nil` 并跳过传统账本与快照费用写入；透传 `evalRes.CostCandidate.RejectedByAncestry` 到 `SessionRevisionResyncNeeded`）
- 修改：`internal/app/cost_resolver.go`（`EvaluateReadOnlyWithPolicy` 当 `!prof.CostEnabled()` 时完成步骤 1–2 目录/覆写 `ResolveContextWindow` 后直接返回零盘结果 `ShouldCommit=false`，不读/写 `CostState`/`CostLedger`；保持 Rule 3 严格优先于 Rule 4 不变）
- 修改：`internal/app/telemetry_eval.go`（当 `!prof.CostEnabled()` 时仅应用 `ContextLimit`/`ResolvedContextPct` 并清空 `state.Cost = nil`）
- 修改：`internal/app/inspect_service.go`（在 `Inspect` 入口统一提前解析 `effProfile` 并写入 `report.CostEnabled = effProfile.CostEnabled()`；当 `!effProfile.CostEnabled()` 时跳过 `BoundChannelHost` 与 `Ledger.Summarize` 读盘并清空 `state.Cost = nil`，仍做上下文窗口解析并完整输出 JSON/`--plain`/TUI 的实测/估算 TTFT 与 provenance）
- 修改：`internal/adapter/inbound/tui/inspect.go`（TUI 与 `--plain` 在 `!rep.CostEnabled` 时展示本地化“未开启计费”提示而非 `$0.00`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（5 语同步新增 `inspect.ledger.disabled` 键）
- 修改：`internal/adapter/inbound/daemon/protocol.go` 与 `internal/adapter/inbound/daemon/server.go`（`hello` 停止读取 `CostState`；`RenderResponse` 新增 `SessionRevisionResyncNeeded bool \`json:"sessionRevisionResyncNeeded,omitempty"\`` 并由 `executeRender` 透传）
- 修改：`adapters/pi/client.ts` 与 `adapters/pi/extension.ts`（`RenderResult` 透传 `sessionRevisionResyncNeeded`；`extension.ts` 收到 `sessionRevisionResyncNeeded === true` 时在 `syncDaemonSessionRevision` 重算含正/反向扫描的 `branchProof` 后，按 `(sessionId, leafEntryId, diskStateRevision)` 触发**至多 1 次**即时重同步 `render`）
- 测试：`internal/app/cost_and_quota_capabilities_test.go`（新建），`internal/adapter/inbound/daemon/` 与 `adapters/pi/__tests__/` 真实 IPC 重同步测试；**显式迁移全部依赖旧默认 `cost.enabled=true` 的既有测试夹具**（`internal/app/{codex_quota_and_ledger,cost_resolver,inspect_phase2,inspect_review_fixes,phase2_permutation_invariants,phase2_render_integration,phase2_review_fixes,preview_draft_and_inspect,v2_render_activity_quota,v2_review_concurrency,v2_review_fixes}_test.go`、`internal/adapter/inbound/daemon/{server_test,unconditional_shutdown_test}.go`、`internal/adapter/inbound/mcp/{phase2_winning_gate_test,deadline_isolation_test}.go`、`internal/adapter/inbound/cli/{inspect_cli_test,host_flag_test,tui_review_fixes_test}.go`、`internal/adapter/inbound/tui/{inspect_test,review_fixes_test}.go`）显式设置 `Cost.Enabled = boolPtr(true)`，**严格保留原有锁竞争、Outbox 回放、故障回执与回滚断言，不得删断言换绿**

**接口**：
- 消费：`T01` 的 `CostEnabled()`、`ActiveSegmentCapabilitiesForProfile`、`EffectiveRows`、基础 `quota:primary` 兼容分派
- 产出：能力感知的 `RenderService` 配额读取与 Agy `!SawBYOM` 门控；零账本读写的 `cost.enabled=false` 全链路；`port.InspectReport.CostEnabled`；`SessionRevisionResyncNeeded` 跨层契约与 Pi Rule 3 优先有界重同步

- [ ] **步骤 1：写失败测试**
  - 新建 `internal/app/cost_and_quota_capabilities_test.go`：
    - `TestQuotaSplitSlotsTriggerLoadFreshAndAgyBYOMGate`（覆盖 A06/A07 + P1-R2）：分别使用旧 `quota`、仅 `quota:primary`、仅 `quota:secondary`、双槽与全隐藏（无内联配额）5 种布局；Agy 无内联配额正例提供有效订阅信号 `plan_tier: "PRO"`；分别断言采集触发、`LoadFresh`/仲裁回填、快照写入、BYOM 验证与后台同步（全隐藏无内联配额时 `LoadArbitratedState` 与 `LoadFresh` 计数均为 0；BYOM 切换时不借用/不写入/不同步旧订阅快照）。
    - `TestDefaultCostDisabledZeroLedgerIOAndThreeContextFixtures`（覆盖 A11/A12 + P1-R7 + Scenario `默认配置下四宿主隐藏费用、零账本读写且三类上下文窗口夹具与 Inspect 显式关态成立`）：
      - 使用真实 `port` 接口计数型 Store：`CostStateStore` 统计 `Load`/`Save`/`PreviewOutboxBatch`/`AckOutbox`；`LedgerStore`/`VersionedLedgerStore` 统计 `RecordAndSummarize`/`Summarize`/`ApplyOutboxBatch`（真实文件名 `daily-cost-v2.json`）；
      - **夹具 A（带 resolver + 目录解析）**：以合法 Go 赋值 `m := cat.Models["gemini-4-neon"]; m.ContextWindow = 1_048_576; cat.Models["gemini-4-neon"] = m` 构造目录，验证 `Context.Limit == 1_048_576`、`CostResolver.EvaluateReadOnlyWithPolicy` 返回 `ShouldCommit == false`、`state.Cost == nil`、全 Store 计数为 0；
      - **夹具 B（带 resolver + `pricing.overrides` 上下文窗口覆写）**：覆写 `2_097_152`，验证覆写胜出且全 Store 计数为 0；
      - **夹具 C（无 resolver `s.costResolver == nil` + 宿主直报 `total_cost_usd`）**：验证 `state.Cost == nil`、`SessionSnapshot.State.Cost == nil`、`daily-cost-v2.json` 未创建且静态窗口回退正常。
    - `TestInspectCostDisabledExplicitDisplayAndTTFTPreservation`（覆盖 P2-R3 + Scenario `Inspect 三端输出保留 TTFT`）：分别用含历史费用快照与无快照两类夹具，验证 `cost.enabled=false` 时 `InspectReport.CostEnabled == false`、`State.Cost == nil`、`Ledger.Summarize` 与 `BoundChannelHost` 调用次数为 0、TUI 与 `--plain` 输出未开启计费提示而非 `$0.00`，且 Pi 实测与 Claude 估算 TTFT 与 provenance 完整保留。
    - `TestCostEnabledTrueAndPiRule3ResyncRecovery`（覆盖 A13 + P0-R1 + Scenario `CLI/Patch 开关切换与 Pi 跨作用域及重启分叉的 Rule 3 优先重同步恢复`）：真实 Daemon IPC + `adapters/pi/__tests__/` 测试覆盖：① 全局开 + 项目 `hostOverrides.pi.cost.enabled=false` 时 `hello` 与 `render` 均零 `CostState` 读盘；② 关闭期间 Pi 重启、同分支前进、真实分叉、真实祖先回退及未确认 Outbox → 重开后首帧经 Rule 3 返回权威锚点 + `sessionRevisionResyncNeeded: true` → Pi 仅重同步 1 次后同分支走 Rule 2、真分叉走 Rule 4、祖先回退仍被 Rule 3 拒绝且不循环、未确认 Outbox 幂等回放。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestQuotaSplitSlotsTriggerLoadFreshAndAgyBYOMGate|TestDefaultCostDisabledZeroLedgerIOAndThreeContextFixtures|TestInspectCostDisabledExplicitDisplayAndTTFTPreservation|TestCostEnabledTrueAndPiRule3ResyncRecovery" ./internal/app`
  预期：目标断言失败（`activeSet["quota"]` 漏新槽、`cost.enabled=false` 仍读/写 `CostState`/`daily-cost-v2.json`、`hello` 误读 `CostState`、Inspect 缺 `CostEnabled` 渲染 `$0.00`）。

- [ ] **步骤 3：最小实现**
  - 按文件清单修改 `port/inbound.go`、`render_service.go`、`cost_resolver.go`、`telemetry_eval.go`、`inspect_service.go`、`tui/inspect.go`、5 语 JSON、`daemon/{protocol,server}.go` 与 `adapters/pi/{client,extension}.ts`。
  - 按文件清单为既有专门验证 4 层定价/账本/锁竞争/Outbox/shutdown 回执的跨包测试显式设置 `Cost.Enabled = boolPtr(true)`，保留全部既有断言。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/daemon ./internal/adapter/inbound/mcp ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n && node --test adapters/pi/__tests__/*.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过，零旧夹具遗留失败，5 语键集合一致。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T02): wire capability-based loading, cost.enabled gating, Inspect disabled state, and Pi Rule 3 resync"`

红转绿记录：

---

### 任务 3：自适应状态排版核心、材质 3、静默状态、独立 `sandbox` 与统一组内分隔符

**交付与验证**：在纯领域层打通完整的材质 3 与状态自适应 `LayoutIR` 排版：分离配置解析与状态排版（`layoutStateFacts` 覆盖 4 套预设 × 宽/窄/极窄 `<76` × 1族/2族/无配额/空闲/活动）；接入 `EffectivePaddingForWidth`（断点 `110`，窄屏 `1/1`）与 `EffectiveMinGapForWidth`（窄屏 `2`、宽屏 `4`，保留既有 Git `[+2 !3 ↑1]` 方括号使 Claude `HostWidth=76` 完整显示路径/Git/ctx 不提前压缩）；解除 76–109 列窄屏提前强设 `gitCompact`/`stripDetails` 的限制；在 `LayoutIR` 引入 `SegmentNode.CompactGroup` 与单一权威 `layout.InterSegmentSeparator` 覆盖全部测宽、`rowOverhead`（接收段切片）、`rowPlainText`、整行复测、预算分配、淘汰与截断（`truncateSegmentToBudget` 保留 `CompactGroup`），明确 `flow` 左右边界用主分隔符及 Agy 窄屏 `mcp/agents/tasks` 与 `compact` `cache/speed` 分组；实现静默 `renderStatus`、独立 `renderSandbox`、防复活 `renderEnvironment`、无柱 `renderCache`、无 HUD TTFT 统一 `renderSpeed`、`CostEnabled()` 门控 `renderCost` 与基础 `renderQuotaSlot`；同步 5 语紧凑 HUD 短标签、`translator_test.go` 与受 110 断点影响的 `internal/app/phase3_app_test.go`。对应 Spec Requirements：`独立窄屏预设布局`、`独立 sandbox 段`、`第三方 API / 无配额模式自适应右侧 Token 明细`、`默认视觉材质、组内分隔符、路径与 4 预设骨架`（IR 层）、`状态段静默化`、`四端状态栏速率格式统一`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 第 1–3 区（宽 120 / 窄 80 / 极窄 64 / 4 预设 / 订阅 & 3P API / 计费关 & 开 / 运行中 & 空闲 & 待确认），对应 `final-hud-v8-mapping.md` 组件映射第 1、2、3 行（注：组内淡点 `" · "` 在本任务验证 `LayoutIR` 分组与测宽，双发射器真实输出目视核验安排在 T06）。

**文件**：
- 修改：`internal/domain/layout/ir.go`（`SegmentNode` 新增 `CompactGroup string` 字段；导出 `InterSegmentSeparator(prev, next SegmentNode, mainSep string, ascii bool) string`）
- 修改：`internal/domain/layout/metric.go`（默认 `cells=8`/`narrowCells=5`，`both` 格式去括号输出 `42% 420k/1M`）
- 修改：`internal/domain/layout/segments.go`（`renderStatus` 静默常规态仅 `confirm` + 显式 Vim/OutputStyle；`renderSandbox`；`renderEnvironment` 按过滤前 `rc.hasDeclaredSandbox` 决定是否省略沙箱；`renderCache` 默认 `barStyle="none"`；`renderTokens` 按宽/窄/右侧 3P API 态决定是否带 `(in↑ out↓)`；`renderSpeed` 统一 `⚡ <rate> · avg <avg>` / 极窄 `⚡ <N>/s` 无 HUD TTFT；`renderCost` 受 `CostEnabled()` 门控、宽 `$0.48 · 今日 $3.20` / 窄 `$0.48/$3.20` / 极窄 `$0.48`；完善 `renderQuotaSlot` 分派 `"quota:primary"` / `"quota:secondary"`）
- 修改：`internal/domain/layout/builder.go`（`layoutStateFacts` + `resolveAdaptivePresetRows` 覆盖 4 预设全状态矩阵，并为活动组 `tools/agents/tasks`、底行左 `mcp/environment`、Agy 窄屏 `mcp/agents/tasks`、窄屏 `cache/tokens` 与 `compact` `cache/speed` 标注 `CompactGroup`；接入 `EffectivePaddingForWidth` 与 `EffectiveMinGapForWidth`；窄屏路径上限 `24`、极窄 `<76` 档位；窄屏初始化不再提前强开 `gitCompact`/`stripDetails`；`segmentsVisibleWidth`/`rowOverhead(left, right, ...)`/`rowPlainText`/`rowEffectiveWidth`/预算分配/截断全链路统一走 `InterSegmentSeparator` 且 `truncateSegmentToBudget` 保留 `CompactGroup`，`flow` 模式左右边界始终用 `mainSep`；更新 `l5aDropOrder`/`l5cDropOrder` 含 `sandbox`/`quota:primary`/`quota:secondary`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（更新紧凑 HUD 短标签 `hud.ctx="ctx"`、`hud.q5h="5h"`、`hud.q7d="7d"`）
- 修改：`internal/adapter/outbound/i18n/translator_test.go`（同步新紧凑标签与静默状态断言，保留诊断语、外部语言包回退与 80 列东亚宽校验）
- 测试：`internal/domain/layout/adaptive_layout_ir_test.go`（新建，纯 `LayoutIR` 断言，**绝不导入 `internal/adapter`**），同步更新 `internal/domain/layout/{builder_test,phase3_layout_test}.go` 的分隔符测宽辅助函数以调用 `InterSegmentSeparator`（旧 1–45 列单行测试改用显式单行配置保留原有保护），并更新 `internal/app/phase3_app_test.go:143-178`（100 列验证窄屏 1 空格缩进与 `<=99`，新增 110+ 宽屏 2 空格缩进验证，保留宽度一致性不变量）

**接口**：
- 消费：`T01` 全部配置接口
- 产出：
  - `SegmentNode.CompactGroup string` 与 `layout.InterSegmentSeparator(prev, next SegmentNode, mainSep string, ascii bool) string`
  - `layoutStateFacts`（`QuotaFamilyCount`, `HasQuota`, `HasTools`, `HasAgents`, `HasTasks`, `HasSpeed`, `HasSandbox`, `HasCost`, `HasTokens`, `HasCache`）
  - `renderSandbox(rc renderCtx) (SegmentNode, bool)`、`renderQuotaSlot(slot string, rc renderCtx) (SegmentNode, bool)`
  - 更新后的 `(*Builder).Build`（纯 `LayoutIR` 产出，含完整宽度矩阵守卫）

- [ ] **步骤 1：写失败测试**（新建 `internal/domain/layout/adaptive_layout_ir_test.go`，严格纯领域零 `adapter` 导入）
  - `TestFourPresetsWideNarrowTinyMatrixAndUnisegWidth`（覆盖 A20 + P2-R2 + Scenarios `80 列与 Claude 76 列窄屏切换独立多行布局且按预设保必保核心`、`极窄 60..75 列与 1..45 列渐进降级零超宽零悬空`）：遍历 `full`/`compact`/`minimal`/`zen` × `1, 2, 4, 8, 12, 16, 19, 20, 21, 22, 23, 24, 45, 60, 64, 75, 76, 79, 80, 81, 99, 100, 109, 110, 111, 120` 列（含 Claude `HostWidth=76`、中/英文、运行中/待确认），按预设分别断言必保核心（`full` 80/76 列保努力度、完整路径不压缩、Git `[+2 !3 ↑1]`、`420k/1M`、倒计时、`avg`；`compact` 保模型/ctx/配额或 tokens/`cache`+`speed`或`mcp`；`minimal` 保模型/ctx/配额或 tokens/紧凑速率；`zen` 仅断言模型与 ctx），`<76` 启用极窄档，所有行按 `uniseg`（`⚡`=2 列）严格 `<= HostWidth`、零悬空分隔符。
  - `TestSandboxBeforeSpeedAndHideResurrectionGuard`（覆盖 A05 + Scenario `Agy 与 Codex 底行右展示沙箱于速率前，隐藏与老配置兼容无回弹`）：验证默认 `full` 底行右 `sandbox + speed`、老自定义仅 `environment` 仍输出沙箱、同时声明 `environment`+`sandbox` 且窄屏 `hideSegments:["sandbox"]` 时沙箱不复活。
  - `TestThirdPartyAPIPromotesTokensOnlyOnBuiltinPresets`（覆盖 A03 + Scenario `Claude 3P API 与 Agy BYOM 自动填充 Row 2 右侧 Token 明细且尊重显式行`）：验证内置 `full` 无配额时宽屏 Row 2 右升 `tokens (in↑ out↓)`；`ExplicitWideRows=true` 即使行内容与预设相同也不改写。
  - `TestStatusSilentUnlessConfirmAndEmptyFrame`（覆盖 A18 + Scenario `运行与空闲态静默、待确认态亮起且纯静默布局安全返回空帧`）：验证 `working`/`ready` 无 `status` 段、`confirm` 输出 `⚠ 待确认 (+1)`/`⚠ CONFIRM (+1)`；仅 `[["status"]]` 静默配置返回 `len(ir.Rows)==0`。
  - `TestCompactGroupSeparatorWidthTruncationAndFlowBoundary`（覆盖 P1-R3）：验证 3 个紧凑段精确计 2 个 3 列淡点分隔符（而非 2 个 2 列主分隔符）、`truncateSegmentToBudget` 截断后保留 `CompactGroup`、`flow` 模式左右边界使用 `mainSep`、Agy 窄屏 `mcp/agents/tasks` 与 `compact` `cache/speed` 正确分组、首/中段隐藏无悬空 `" · "`、显式 `theme.separator` 保留。
  - `TestSpeedZeroHUDTTFTAndCostDisabledKeepsGitStashDollar`（覆盖 P2-03 + Scenario `四宿主状态栏速率格式一致` IR 层）：验证 `Speed` 含 `TTFTMs=310` 时 IR 文本不含 `TTFT` 且为 `⚡ 74 tok/s · avg 62`；`CostEnabled()==false` 时 IR 不含 `ID=="cost"` 段但 Git `Stashed:2` 仍输出 `$2`；`CostEnabled()==true` 覆盖 `$`/`¥`/`both`。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestFourPresetsWideNarrowTinyMatrixAndUnisegWidth|TestSandboxBeforeSpeedAndHideResurrectionGuard|TestThirdPartyAPIPromotesTokensOnlyOnBuiltinPresets|TestStatusSilentUnlessConfirmAndEmptyFrame|TestCompactGroupSeparatorWidthTruncationAndFlowBoundary|TestSpeedZeroHUDTTFTAndCostDisabledKeepsGitStashDollar" ./internal/domain/layout`
  预期：目标断言失败（旧窄屏强开 `stripDetails`、仍出 `⚙ WORKING`/HUD `TTFT`、`CompactGroup`/`InterSegmentSeparator` 尚未存在）。

- [ ] **步骤 3：最小实现**
  - 按文件清单更新 `ir.go`、`metric.go`、`segments.go`、`builder.go`、5 语 JSON、`translator_test.go`、`builder_test.go`、`phase3_layout_test.go` 与 `internal/app/phase3_app_test.go`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 -run "TestFourPresets|TestSandbox|TestThirdParty|TestStatus|TestCompactGroup|TestSpeed|TestBuilder|TestPhase3|TestTranslator|TestLocale" ./internal/domain/layout ./internal/adapter/outbound/i18n ./internal/app` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过，领域层零违规导入。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host claude --width 120`、`--width 80`、`--host pi`、`--host codex --width 120`、`--width 80`，对照 `spec/assets/final-hud-v8/index.html` 核对材质 3 进度条、无 `⚙ WORKING`、默认关计费、`sandbox` 位置与 76/80 列不超宽（组内淡点 `" · "` 的 ANSI / Codex `UiTree` 真实发射在 T06 闭环并目视核验）。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T03): implement adaptive state layout matrix, unified compact-group separator, silent status, and sandbox"`

红转绿记录：

---

### 任务 4：Agy 双族配额共享降级收敛、L5b 能力化、缺桶/非标准窗口与 `formatQuotaReset`

**交付与验证**：将多族配额（`quota:primary` + `quota:secondary`）升级为共享降级单元与窗口语义对齐器（关闭 P1-04/05 与 P1-R6）：L5b 改按配额能力识别（`quota`/`quota:primary`/`quota:secondary`）使 `compact` 窄屏同行 `quota:primary + speed` 命中保护；双族配额对齐二次渲染后重新测宽并在有限步数（`<=3`）内收敛保证零超宽；按窗口语义（`5h`/`7d`）用 `uniseg` 实宽对齐，缺末桶（如仅 `5h` vs `5h+7d`）不伪造尾随空格而自然右齐平；完整保留 Pi（`req`/`tok`/`limit`）与 Codex/Agy 非标准窗口标签与数据；引入 `formatQuotaReset` 保留 `2d4h` 精度。对应 Spec Requirement：`Agy 多族配额双行共享降级右对齐与行末零尾空（quota:primary / quota:secondary）`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的 Agy 官方订阅（运行中 / 空闲态 / 高水位告警 × 120 列 & 80 列），对应 `final-hud-v8-mapping.md` 组件映射第 4 行；核对宽屏 Row 2/3 右、窄屏 Row 3/4 右 `Gemini` 与 `3P` 垂直齐平、零尾空、80 列无柱零超宽。

**文件**：
- 修改：`internal/domain/layout/segments.go`（新增 `formatQuotaReset(sec int64) string`；完善 `quotaAlignSpec` 按窗口槽位 `5h`/`7d` 与最终 `uniseg` 可见宽对齐，支持缺 reset、缺末桶零尾空自然右齐平、`LeftText`，并原样保留 Pi `req`/`tok`/`limit` 与 Codex/Agy 非标准窗口标签与数值；保留单槽 `quota` 向后兼容）
- 修改：`internal/domain/layout/builder.go`（L5b 改用 `hasQuotaSegmentNode(leftSegs, rightSegs)` 识别全部配额槽；当两行分别承载 `quota:primary` 与 `quota:secondary` 时，在共享降级 `sharedQuotaMode` + `quotaAlignSpec` 二次渲染后重新测宽并执行 `<=3` 步有界降级收敛，保证两行一致且严格 `<= contentWidth`）
- 测试：`internal/domain/layout/quota_split_align_test.go`（新建，纯 `LayoutIR` 断言，零 `adapter` 导入）

**接口**：
- 消费：`T03` 的 `Builder.Build` 与 `renderQuotaSlot`
- 产出：
  - `formatQuotaReset(sec int64) string`（`<60s -> <1m` / `XhYm` / `XdYh` / `Xd`）
  - 共享降级有限收敛与窗口语义对齐的 `quotaAlignSpec`、`hasQuotaSegmentNode` 与 `renderQuotaSlot`

- [ ] **步骤 1：写失败测试**（新建 `internal/domain/layout/quota_split_align_test.go`）
  - `TestAgyDualRowQuotaSharedDegradationConvergenceAndEdgeWindows`（覆盖 A08/A09 + P1-R6 + Scenario `Agy 4 桶配额跨行共享降级收敛、缺桶与非标准窗口保真` IR 层）：
    - 120 列：断言 `Gemini` 在正文 Row 2 右、`3P` 在正文 Row 3 右，`5h`/`7d` 窗口列宽与末项对齐，布局零尾随空格；`ResetInSec = 2*86400 + 4*3600` 渲染 `2d4h` 而非 `2d`。
    - 80 列：断言 `Gemini` 在正文 Row 3 右、`3P` 在正文 Row 4 右，均为无柱纯百分比 + 倒计时且跨行对齐、零尾空；单族 Codex 宽屏 3 行、窄屏 4 行。
    - 不对称压力与二次复测收敛：Row 3 左挂超长工具触发降级，以及对齐补宽后恰好越过 `contentWidth` 的边界宽度，验证 `<=3` 步内收敛、两行格式一致且严格 `<= HostWidth`。
    - L5b 保护：`compact` 窄屏同行 `quota:primary` + `speed` 紧宽度时命中 L5b，配额优先切纯百分比以保住 `speed`。
    - 缺桶与非标准窗口：一族无 reset（`ResetInSec=0`）、一族仅 `5h` vs 另一族 `5h+7d`（零尾空自然右齐平）、含 `LeftText`、Pi `req`/`tok`/`limit` 桶、Codex/Agy 非标准桶标签均完整保留无错位；老单槽 `quota` 向后兼容。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run TestAgyDualRowQuotaSharedDegradationConvergenceAndEdgeWindows ./internal/domain/layout`
  预期：目标断言失败（L5b 仅认字面 `"quota"`、不对称行错位、缺末桶/非标准窗口异常、`2d4h` 被截成 `2d`）。

- [ ] **步骤 3：最小实现**
  - 在 `segments.go` 实现 `formatQuotaReset`、窗口语义对齐、缺末桶零尾空与非标准窗口保真；在 `builder.go` 实现 `hasQuotaSegmentNode` L5b 与 `<=3` 步有界共享降级收敛。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -v -count=1 ./internal/domain/layout` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host agy --width 120` 与 `--width 80`（中/英文），对照 `spec/assets/final-hud-v8/index.html` 的 Agy 宽/窄屏，核对双行右缘齐平、零尾空与行号一致。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T04): add bounded dual-family quota convergence, L5b slot capability, non-standard windows, and formatQuotaReset"`

红转绿记录：

---

### 任务 5：全四端具名 MCP 采集、合并、动态过期、防 ID 旁路与 Pi 错态保活

**交付与验证**：打通全四端具名 MCP 端到端数据链路并彻底封堵工具 ID 脱敏旁路（关闭 P0-R2 与 P2-R1）：持久化仅存有界 `UsedServers`/`ConfiguredServers`，运行中与报错 MCP 名称结合当前时钟与 `ActivityRetentionSec` 动态派生防永久亮红；禁止在任何链路用原始工具名构造调用 ID 或持久化 map key（Pi 使用不透明单调 `pi-call-<seq>-<ts>` 并脱敏外部 `toolCallId`，Go `transcript/cursor.go` 与 `activity_merge.go` 使用确定性 `opaqueToolCallID` 统一覆盖 `ActiveTools` map key、`ToolChip.ID`、`AgentIDIndex` 与 `SeenCompletedIDs`，保证起止与 tombstone 去重一致且零明文）；补齐 `mergeCollectorResult` 合并与全链路深拷贝+脱敏；Pi 6-tool IPC 切片优先保留未过期 MCP 报错记录防止 6 次普通 `read` 挤掉错态，完善 `resetForSession` 清理与 3 场景测试及 `agy-<12hex>` 脱敏；实现 `renderMCP` 四级优先级渲染。对应 Spec Requirement：`具名 MCP 服务器状态全链路采集、动态过期、防 ID 旁路与双层脱敏`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的「运行中」（Agy/Pi `▸ mcp:codegraph`、Claude `mcp:context7, blender` / 窄 `mcp:context7 +1`、Codex `mcp:blender`）与「待确认 + MCP 错」（`⚠ mcp:blender err`），对应 `final-hud-v8-mapping.md` 组件映射第 5 行。

**文件**：
- 修改：`internal/domain/hud/state.go`（`MCPInfo` 新增有界 `UsedServers`, `ConfiguredServers []string`；新增 `CloneMCPInfo`）
- 修改：`internal/domain/layout/redact.go`（新增 `RedactMCPServerName` 与确定性 `OpaqueToolCallID(rawID, fallbackRawName string) string` 辅助：空 ID 或含敏感模式 ID 转 `anon-<12hex>`/`call-<12hex>`）
- 修改：`internal/adapter/outbound/collector/workspace/collector.go`（`cachedWorkspaceInfo` 存排序脱敏且过滤 `agent-hud` 的 `MCPServerNames []string`，写入前脱敏并填 `state.MCP.ConfiguredServers`）
- 修改：`internal/adapter/outbound/collector/transcript/cursor.go`（`CursorState` 增有界 16 项 `MCPUsedServers []string`、同步更新 `clone()`、落盘前脱敏、`applyToState` 填 `state.MCP.UsedServers`；`tool_use`/`tool_result` 与 `function_call`/`function_call_output` 均经 `OpaqueToolCallID` 生成 `ActiveTools` key、`ToolChip.ID`、`AgentIDIndex` key 与 `SeenCompletedIDs`，绝不将原始工具名写入 ID 或 map key）
- 修改：`internal/app/render_service.go`（更新 `mergeCollectorResult` 合并 `ConfiguredServers`（Pi 宿主优先于 workspace）与 `UsedServers`（去重截断至 16））
- 修改：`internal/app/activity_merge.go`（从 Hook MCP 活跃/已完成记录提取脱敏服务器名更新有界 `UsedServers`，并对 Hook 工具 ID 应用同一 `OpaqueToolCallID` 保持与 Transcript 起止及 tombstone 去重一致；活跃与错误态均保持由最终 `state.Tools` 驱动）
- 修改：`internal/app/swr_coordinator.go`（`cloneCanonicalState` 深拷贝 `MCPInfo` 切片）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（`cloneSessionSnapshot` 深拷贝 + `cloneAndRedactSessionSnapshot` 脱敏 `MCPInfo` 切片与 `ToolChip.ID`）
- 修改：`internal/app/inspect_redact.go`（`RedactExternalDTO` 深拷贝并脱敏 `MCPInfo` 切片与 `ToolChip.ID`）
- 修改：`adapters/pi/state.ts`（独立维护有界 16 项 `mcpUsedServers` 与 `mcpServerNames`（单名 `<=64` 字节、过滤 `agent-hud`）；缺失 `toolCallId` 生成不透明 `pi-call-<seq>-<ts>` 并脱敏传入 `toolCallId`，用不外发的私有内存字段做起止配对；`toPayload` 6-tool 裁剪按 `running -> 未过期 MCP error -> 其余 completed` 优先保留未过期 MCP 错态，且 `MAX_TRACKED_TOOLS` 淘汰优先保未过期 MCP 错态；`resetForSession()` 在 `hydrateFromContext` 前先全清旧 MCP 状态含 `mcpServerCount=0`；`redactSensitive` 补齐 `agy-<12hex>`，IPC `payload.mcp` 输出 `server_names`/`used_servers` 且守载荷预算）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（解析 `mcp.server_names` 与 `mcp.used_servers` 写入 `state.MCP`，并对 `ToolChip.ID` 执行 `layout.RedactSensitive`）
- 修改：`internal/domain/layout/segments.go`（重写 `renderMCP`：动态扫描 `state.Tools` 结合 `NowUnixMs`/`ActivityRetentionSec` 派生错误名与活跃名，回退 `UsedServers` -> `ConfiguredServers` -> `ServerCount`，宽最多 2 个 `+N` / 窄最多 1 个 `+N`，单名 16/12 列截断与脱敏）
- 测试：`internal/domain/layout/mcp_named_render_test.go`（新建）、`internal/adapter/outbound/collector/workspace/collector_test.go`、`internal/adapter/outbound/collector/transcript/` 缺失 ID 脱敏与起止配对测试、`internal/app/activity_merge_test.go`、`internal/app/mcp_named_e2e_test.go`（新建真实 `RenderService -> mergeCollectorResult -> Cursor/SessionSnapshot -> InspectService` 链路）、`adapters/pi/__tests__/v2_activity_and_restart.test.ts`

**接口**：
- 消费：`T02` 能力集与 `RenderService`、`T03` `Builder.Build` 与 `RedactSensitive`
- 产出：
  - `hud.MCPInfo.{UsedServers,ConfiguredServers []string}`、`hud.CloneMCPInfo(*MCPInfo) *MCPInfo`、`layout.OpaqueToolCallID`
  - Pi payload `mcp.{server_count,server_names,used_servers}` 与不透明工具 ID + 6-tool 错态保活
  - 完整合并、动态过期、全链路脱敏与四级优先级 `renderMCP`

- [ ] **步骤 1：写失败测试**
  - `internal/domain/layout/mcp_named_render_test.go`：`TestMCPNamedPriorityExpiryAndRedaction`（覆盖 A14 + Scenario `按运行时优先级显示具名 MCP`）：覆盖报错/运行中/已用/已配置/仅计数 5 态、超长与敏感名称先脱敏再截断、以及 T=103s（亮红）→ T=106s（超 5s 保留窗恢复正常）与 `activityRetentionSec=0` 不亮红。
  - `internal/adapter/outbound/collector/workspace/collector_test.go`：`TestWorkspaceCollectorExtractsRedactedMCPNames`（验证 `.mcp.json` 提取、排除 `agent-hud`、落盘缓存字节已脱敏）。
  - `internal/app/activity_merge_test.go`：`TestActivityMergePopulatesNamedMCPServersAndOpaqueIDDedup`（验证 Hook 活跃/完成/报错、tombstone 清理与缺失/敏感 ID 的起止关联一致）。
  - `internal/app/mcp_named_e2e_test.go`：`TestNamedMCPEndToEndRenderSnapshotCursorInspectAndZeroIDLeak`（覆盖 P0-R2 + A16）：真实 `RenderService` 跑 `.mcp.json` + Transcript（含无 `toolCallId` 的邮箱 `mcp__dev@example.com__find`、API token `sk-ant-...`、`agy-0123456789ab` 夹具）+ Hook + `mergeCollectorResult` → 校验 ANSI 输出具名 MCP、**Transcript Cursor 落盘字节、`SessionSnapshot` 落盘字节与 `InspectService` DTO JSON 字节全零敏感明文（含 `id` 与 map key）**、`computeNextActivityExpiry` 在错误过期后归零，以及 `-race` 并发 SWR 副本隔离。
  - `adapters/pi/__tests__/v2_activity_and_restart.test.ts`（覆盖 P0-R2 + P2-R1 + A15/A16）：
    1. 固定时钟下调用 `mcp__codegraph__find` 失败后再完成 6 次 `read`，断言 `toPayload(80)` 同时保留 `mcp.used_servers` 含 `"codegraph"` **且 `payload.tools` 仍含该未过期 MCP 报错芯片**；
    2. 缺失 `toolCallId` 调用 `mcp__dev@example.com__find` / 含 API token / `agy-0123456789ab`，断言完整 `JSON.stringify(toPayload(80))` 零明文泄露（含 `tools[].id`），且后续 `onToolExecutionEnd("", ...)` 仍正确闭合计数；
    3. `resetForSession()` 分别覆盖新宿主 `getMcpServers()` 返回 `[]`、返回 `["new-mcp"]`、抛异常三种场景，均断言零旧会话 MCP 名称/计数残留。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run TestMCPNamedPriorityExpiryAndRedaction ./internal/domain/layout && go test -v -count=1 -run TestWorkspaceCollectorExtractsRedactedMCPNames ./internal/adapter/outbound/collector/workspace && go test -v -count=1 -run "TestActivityMergePopulatesNamedMCPServersAndOpaqueIDDedup|TestNamedMCPEndToEndRenderSnapshotCursorInspectAndZeroIDLeak" ./internal/app && node --test adapters/pi/__tests__/v2_activity_and_restart.test.ts`
  预期：目标断言失败（无 ID 邮箱经 `tools[].id` 和 Cursor 泄露、Pi 6 次 `read` 挤掉 MCP 报错芯片、`mergeCollectorResult` 丢弃名称、`agy-<12hex>` 未掩码）。

- [ ] **步骤 3：最小实现**
  - 按文件清单逐一更新全部 Go 与 Pi TypeScript 文件，保证不透明/脱敏 ID、6-tool 错态保活、全边界深拷贝脱敏与起止/tombstone 去重一致。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -v -count=1 ./internal/domain/layout ./internal/adapter/outbound/collector/workspace ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/storage/cache ./internal/app && node --test adapters/pi/__tests__/v2_activity_and_restart.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过，`-race` 零数据竞争。

- [ ] **步骤 5：还原自查**
  使用真实 `.mcp.json` + Hook/Transcript 集成夹具（经 `RenderService` 渲染，而非仅靠静态 `preview`）输出宽 120 / 窄 80 终端文本，对照 `spec/assets/final-hud-v8/index.html` 的「运行中」与「待确认 + MCP 错」核对具名 MCP 配色、截断与过期恢复。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T05): implement named MCP pipeline, opaque tool IDs, Pi error-chip survival, and full redaction"`

红转绿记录：

---

### 任务 6：双发射器零漂移、Codex 257 节点底行保护、精确垂直预算与 Pi `HudLineRoles`

**交付与验证**：完成 ANSI 与 Codex `UiTree` 双发射器、256 节点底行优先裁剪与跨边界垂直预算闭环（关闭 P1-R4、P1-R5 与 P2-R2 发射核验）：同步双发射器空主题默认分隔符为 `"  "` 并复用 `layout.InterSegmentSeparator` 输出组内 `" · "`；在 `uitree/limits.go` 落地非序列化 `prunePriority` 使 257+ 节点或字节超限时优先裁掉活动/次要节点、保护底行 `mcp`/`sandbox`/`speed` 且零非协议属性；升级 `ApplyVerticalBudget` 为基于 `RowNode.Role` 与 `bodyCap` 精确真值表的语义淘汰，并将可选 `HudLineRoles []string` 贯通 `RenderResult`/`PreparedRender`/`daemon/protocol.go`/`daemon/server.go`/`adapters/pi/{client,extension}.ts`（对接旧 Daemon 无该字段时保留兼容降级）；守住 `RenderFallback`/MCP 纯静默空帧不复活旧帧。对应 Spec Requirements：`默认视觉材质、组内分隔符、路径与 4 预设骨架`（发射器与裁剪层）、`优先级感知垂直预算与 Pi 行角色同步`、`状态段静默化`（合法空帧部分）。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的全四宿主（含组内 `" · "` 淡点真实发射）、Codex（120/80 列）与 Notice 场景，对应 `final-hud-v8-mapping.md` 组件映射第 3 行；验证 `agent-hud preview --host codex --format uitree` 输出真实 `UiTree` JSON。

**文件**：
- 修改：`internal/domain/layout/ir.go`（`RowNode` 新增语义角色枚举 `Role RowRole`：`RowRoleIdentity` / `RowRoleMetrics` / `RowRoleSecondaryQuota` / `RowRoleActivity` / `RowRoleBottom`）
- 修改：`internal/domain/layout/builder.go`（生成行时标注 `RowNode.Role`；`ApplyVerticalBudget` 按 `bodyCap` 精确真值表执行 `activity -> secondary_quota -> bottom -> metrics` 淘汰，`identity` Row 1 最后保留）
- 修改：`internal/port/inbound.go`（`RenderResult` 与 `PreparedRender` 新增 `HudLineRoles []string`）
- 修改：`internal/app/render_service.go`（构建 `HudLineRoles` 与渲染输出行一一对应，含 `blank`/`identity`/`metrics`/`secondary_quota`/`activity`/`bottom`/`notice`）
- 修改：`internal/adapter/outbound/emitter/ansi/emitter.go`（空主题非 ASCII 回退改为 `"  "`；同行相邻段复用 `layout.InterSegmentSeparator` 输出 `" · "` / ASCII `" . "`；确保布局对齐零尾空同时保留路径合法尾随空格）
- 修改：`internal/adapter/outbound/emitter/uitree/emitter.go`（空主题非 ASCII 回退改为 `"  "`；同行相邻段复用 `layout.InterSegmentSeparator` 经 `classifySeparator(" · ")` 输出 `gap:1, core:"·"` 与 ANSI 零漂移；主段间 `"  "` 保持 `row(gap:2)` 零分隔节点；为内部元素附加非序列化 `prunePriority` 标记）
- 修改：`internal/adapter/outbound/emitter/uitree/limits.go`（`pruneExcessNodes` 与 `dropLastLeafOrRow` 依据非序列化内部 `prunePriority` 优先裁剪低优先级活动/次要节点，保护 Row 1 与底行 `mcp`/`sandbox`/`speed`，同时守住零孤立分隔符、最后一行宽度感知省略号与四项硬上限）
- 修改：`internal/adapter/inbound/daemon/protocol.go` 与 `internal/adapter/inbound/daemon/server.go`（`RenderResponse` 新增 `HudLineRoles []string \`json:"hudLineRoles,omitempty"\`` 并由 `executeRender` 透传）
- 修改：`adapters/pi/client.ts` 与 `adapters/pi/extension.ts`（透传并缓存 `hudLineRoles`；`capCachedLinesForSync` 有 `hudLineRoles` 时按与 Go 完全一致的 `bodyCap` 真值表与 `activity -> secondary_quota -> bottom -> metrics` 顺序裁剪，缺失该字段时保留兼容旧 Daemon 降级路径）
- 测试：`internal/adapter/outbound/emitter/ansi/adaptive_layout_ansi_test.go`（新建）、`internal/adapter/outbound/emitter/uitree/adaptive_layout_uitree_test.go`（新建）、`internal/domain/layout/vertical_budget_priority_test.go`（新建）、`internal/adapter/inbound/mcp/` 空帧回归测试与 `adapters/pi/__tests__/` `hudLineRoles` 同步裁剪及旧 Daemon 兼容测试

**接口**：
- 消费：`T03` `SegmentNode.CompactGroup`/`InterSegmentSeparator`、`T04` 共享配额对齐 `LayoutIR`
- 产出：双发射器零漂移渲染（ANSI + Codex `UiTree` + `limits.go` 底行优先裁剪）、`RowNode.Role` + 精确真值表 `ApplyVerticalBudget`、`HudLineRoles` 跨 Go↔TS 契约

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/emitter/ansi/adaptive_layout_ansi_test.go`：验证默认 `"  "` + 组内 `" · "`（含首/中段隐藏零悬空点）、Agy 4 桶 120/80 列真实 ANSI 剥离后行末零尾空（但自定义末段含合法尾随空格的路径不被破坏）、单行不折行与显式 `theme.separator` 优先。
  - `internal/adapter/outbound/emitter/uitree/adaptive_layout_uitree_test.go`（覆盖 A17 + P1-R4）：分层检查同侧主段 `gap==2` 无多余分隔节点、段内 `gap==0`、组内 `gap==1` + `"·"`、`SupportsCol==true`（`0.174.0`）多行零折行；构造**真实包含目标底行 `mcp`/`sandbox`/`speed` 的 255、256、257 节点夹具**，断言 257 节点触发 `limits.go` 裁剪后活动节点先裁、底行 `mcp`/`sandbox`/`speed` 完整存活、零孤立分隔符、最后一行省略号不超宽、四项硬上限全通过且 JSON 零非协议属性；`SupportsCol==false`（`<0.174.0` 与版本未知）走 `row(wrap:"wrap", gap:3)`；纯静默布局输出 `"null"`。
  - `internal/domain/layout/vertical_budget_priority_test.go`（覆盖 A10 + P1-R5）：测试 `hudCapacity` 为 `0, 1, 2, 3, 4, 5` × `{无, Notice, ExtStatus, Notice+ExtStatus}`，严格验证真值表（无 Notice `hudCapacity=2 -> [Row1, Metrics]`、`hudCapacity>=3 -> 底行存活`；含 Notice `hudCapacity=2 -> [Row1, Notice]`、`hudCapacity=3 -> [Row1, Metrics, Notice]`、`hudCapacity>=4 -> 底行与 Notice 均存活`）。
  - `adapters/pi/__tests__/`：验证收到 `hudLineRoles` 时 `capCachedLinesForSync` 与 Go 真值表 100% 一致（4 行+Notice 在 `hudCapacity=4` 删活动保底行、`hudCapacity=3` 保留 Row1+Metrics+Notice），以及旧 Daemon 不返 `hudLineRoles` 时优雅降级不崩。
  - 验证 `RenderFallback` 与 MCP 在仅 `[["status"]]` 静默布局下返回合法空帧（零盘零锁不复活旧帧，覆盖 A18）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run TestAdaptive ./internal/adapter/outbound/emitter/ansi && go test -v -count=1 -run TestAdaptive ./internal/adapter/outbound/emitter/uitree && go test -v -count=1 -run TestVerticalBudgetPriority ./internal/domain/layout`
  预期：目标断言失败（`ansi`/`uitree` 尚未消费 `InterSegmentSeparator`、`limits.go` 裁掉末尾底行、`ApplyVerticalBudget` 与 Pi 缓存尚无行角色语义）。

- [ ] **步骤 3：最小实现**
  - 按文件清单修改 `ir.go`、`builder.go`、`port/inbound.go`、`render_service.go`、`ansi/emitter.go`、`uitree/{emitter,limits}.go`、`daemon/{protocol,server}.go` 与 `adapters/pi/{client,extension}.ts`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/domain/layout ./internal/app ./internal/adapter/outbound/emitter/... ./internal/adapter/inbound/daemon ./internal/adapter/inbound/mcp && node --test adapters/pi/__tests__/*.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部通过。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host codex --format uitree --width 120`、`--width 80` 与 `go run ./cmd/agent-hud preview --host agy --width 120`、`--width 80`、`--host claude --width 120`、`--width 80`，核对真实 `UiTree` JSON 分层 `gap`、零冗余节点、以及双发射器中组内淡点 `" · "` 与 `spec/assets/final-hud-v8/index.html` 的一致性。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T06): align ANSI/UiTree compact groups, 257-node bottom-row pruning, vertical budget truth table, and Pi HudLineRoles"`

红转绿记录：

---

### 任务 7：配置入口（CLI/TUI/Wizard/Pi）、跨层预览一致性与核心套件/CI 验收

**交付与验证**：打通全部用户配置入口与跨层预览一致性：同步 TUI 模块库（含 `quota` 与分槽互斥）、分隔符预设、Section 2 窄屏预设行读取（只读查看不污染 `Explicit*`，仅实际编辑经 `ensureEditableMatrix` 置位，切预设重置）、Section 5 `cost.enabled` 三态（`inherit/true/false`）、`motion.go` 动态预览与 `PreviewService` 静态预览及 `ConfigService.Preview` / `RenderService` 同输入一致性（含 `--icons ascii` 不覆盖显式分隔符）、Wizard 与 Pi 交互菜单 `cost.enabled` 入口、5 语词典键同步，并执行 CLI（含 `--patch-json`/`--patch-stdin`）往返、Go/TS 核心测试套件与本地 CI 对齐检查。对应 Spec Requirement：`5 语短标签、Schema、TUI（含动态预览与 Wizard）、Pi 菜单与六边形架构同步`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 全部 4 宿主 × 宽 120 / 窄 80 × 计费关/开，对应 `final-hud-v8-mapping.md` 组件映射第 6 行；验证 TUI 配置工作室（动态负载开/关与 reduced motion）、Wizard 与 `agent-hud preview`。

**文件**：
- 修改：`internal/adapter/inbound/tui/theme.go`（`BuiltInModules` 增 `"sandbox"`, `"quota:primary"`, `"quota:secondary"`；`SeparatorPresets` 首位加入 `"  "`）
- 修改：`internal/adapter/inbound/tui/studio_layout.go`（`activeMatrixRows` 编辑窄屏行时优先读取预设 `Narrow.Rows` 且不置位 `Explicit*`；仅 `ensureEditableMatrix` 实际写入时置位对应 `ExplicitWideRows`/`ExplicitNarrowRows`，切预设时重置三个 `Explicit*`；`ModulePlacement`/`TryAddPaletteModule` 禁止旧 `quota` 与 `quota:primary`/`quota:secondary` 混放）
- 修改：`internal/adapter/inbound/tui/studio_forms.go`（Section 5 增 `cost.enabled` 三态编辑，支持 `backspace`/`u` 恢复 `nil` 继承；同步 Section 2 默认断点 `110` 与路径 `full/32` 展示）
- 修改：`internal/adapter/inbound/tui/motion.go`（与 `PreviewService` 统一四端仿真特征：Agy 4 桶、Claude/Pi 无沙箱、具名 MCP、完整 `SpeedInfo`、完整路径 `~/workspace/agent-hud`、保留 Codex 真实工具/MCP 能力示例）
- 修改：`internal/adapter/inbound/tui/wizard.go`（在 Step 4 货币步骤同步提供 `cost.enabled` 开关或明确提示，保留既有全局布局基线不丢失）
- 修改：`internal/app/preview_service.go`（修复 `--icons ascii` 仅在 `Theme.Separator == ""` 时设 `" | "` 不覆写显式分隔符；更新 `sampleState` 具名 MCP 与四端真实能力）
- 修改：`adapters/pi/commands.ts`（在 Pi 交互配置菜单暴露 `cost.enabled` 开关 `true/false/inherit`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（5 语同步新增 `tui.field.cost_enabled` 及相关三态文案，保证键集合 100% 一致）
- 测试：`internal/adapter/inbound/tui/studio_adaptive_layout_test.go`（新建）、`internal/adapter/inbound/cli/config_cost_enabled_cli_test.go`（新建 CLI 往返与 JSON Patch 测试）、`internal/app/preview_render_parity_test.go`（新建跨层预览与渲染同输入一致性测试）、`adapters/pi/__tests__/`

**接口**：
- 消费：`T01`–`T06` 全部接口
- 产出：完整同步的 CLI / TUI Studio（动静一致预览）/ Wizard / Pi 菜单 / 5 语词典与 Go/TS 核心套件 + 本地 CI 对齐验收结果

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/tui/studio_adaptive_layout_test.go`（覆盖 A19 + P1-R1）：验证 `BuiltInModules` 含新段且 `quota` 与分槽互斥；查看窄屏行不置位 `ExplicitNarrowRows`，经 `ensureEditableMatrix` 实际编辑后才置位、切换预设后重置；Section 5 `cost.enabled` 支持 `inherit -> true -> false -> inherit` 三态且实时驱动预览；开/关 `LoadAnimator`（`motion.go`）与静态 `PreviewService` 四宿主语义一致（Agy 4 桶、Claude/Pi 无沙箱、具名 MCP、完整路径）；Wizard 保存后不丢既有全局布局。
  - `internal/app/preview_render_parity_test.go`（覆盖 P1-R1）：同输入配置（含内置 `full` 无配额 3P API 与显式 `layout.rows` 两类配置）经普通 `PreviewService.Preview`、`ConfigService.Preview`（`config preview` 二次合并）、Studio 动/静态预览与 `RenderService.Render` 渲染输出完全一致；验证 `--icons ascii` 不覆写用户显式 `theme.separator`。
  - `internal/adapter/inbound/cli/config_cost_enabled_cli_test.go`（覆盖 P1-R8 + P2-01）：真实 CLI 执行 `agent-hud config set cost.enabled=true`、`hostOverrides.pi.cost.enabled=false`、`config apply --patch-json '{"set":{"cost.enabled":true,"hostOverrides.pi.cost.enabled":false}}'`、`--patch-stdin`、`--dry-run`、`unset`、`undo` 与非法值 `cost.enabled=maybe` 校验。

- [ ] **步骤 2：确认有效红**
  运行：`go test -v -count=1 -run "TestStudio|TestMotion|TestWizard" ./internal/adapter/inbound/tui && go test -v -count=1 -run TestPreviewRenderParity ./internal/app && go test -v -count=1 -run TestConfigCostEnabledCLI ./internal/adapter/inbound/cli`
  预期：目标断言失败（缺新段互斥、`cost.enabled` 控件、`motion.go` 旧双桶/全沙箱、`--icons ascii` 覆写分隔符）。

- [ ] **步骤 3：最小实现**
  - 按文件清单更新 `tui/{theme,studio_layout,studio_forms,motion,wizard}.go`、`preview_service.go`、`adapters/pi/commands.ts` 与 5 语 JSON。

- [ ] **步骤 4：确认绿并跑 Go/TS 核心测试套件与本地 CI 对齐检查**
  运行：
  - 目标测试：`go test -v -count=1 ./internal/adapter/inbound/tui ./internal/adapter/inbound/cli ./internal/adapter/outbound/i18n ./internal/app`
  - 快检：`go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  - **Go/TS 核心测试套件**：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`
  - **本地 CI 对齐检查（对应 `.github/workflows/ci.yml`）**：`test -z "$(gofmt -l .)" && go mod tidy && git diff --exit-code go.mod go.sum && sh -n scripts/ensure-binary.sh scripts/install.sh && python3 -m unittest discover -s scripts -p '*_test.py' -v && python3 scripts/bump-version.py --verify-sync`（以及在已安装对应工具时运行 `golangci-lint run`、`govulncheck ./...` 与 `make build-all && make checksums`，未安装工具在验收记录中明确标注跳过原因）。
  预期：全部执行项通过，5 语键集合 parity 绿，竞态与 `CGO_ENABLED=0` 静态测试全绿。

- [ ] **步骤 5：还原自查**
  执行 `go run ./cmd/agent-hud preview --host agy --width 120`、`--width 80`、`--host claude`、`--host pi`、`--host codex --format uitree` 并启动 `go run ./cmd/agent-hud config` 检查 Section 2 窄屏行/新模块、Section 5 `cost.enabled` 三态、动态负载开/关与右侧 120/80 实时预览，与 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html` 逐宿主并排比对，确认全部还原要点一致且零超宽。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T07): sync CLI, TUI Studio/motion/Wizard, Pi menu, cross-layer preview parity, and 5-locale catalog"`

红转绿记录：

---

## 执行记录
