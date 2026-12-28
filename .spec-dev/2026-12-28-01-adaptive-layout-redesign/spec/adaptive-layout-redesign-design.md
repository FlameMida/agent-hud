# 自适应宽/窄双布局与四端统一视觉重设计（adaptive-layout-redesign）设计

## 目标与成功标准

> 原始需求：重新设计一下布局，现在太拥挤、太丑（需要考虑4个agent各自的特性和实际的情况与接入第三方api时的情况），窄屏和宽屏情况需要有2套不同的布局以避免窄屏情况下超宽导致部分内容缺失

以 `final-hud-v8` 为界面定稿，重设计 `agent-hud` 的默认视觉语言、宽/窄双套内置预设与四宿主（Claude Code、Antigravity CLI `agy`、Pi、Codex CLI）在官方订阅与第三方 API/BYOM 下的统一自适应布局，解决现有界面拥挤、窄屏丢核心信息、Agy 4 桶配额失衡及四端格式不统一问题。

**成功标准**：
1. 宽屏（`HostWidth >= 110` 列）与窄屏（`HostWidth < 110` 列，含 80 列与 `<76` 极窄紧凑档）在 4 套内置预设下使用独立宽/窄排布，四宿主 × 官方订阅/第三方 API × 中/英文均在支持多行 `col` 的终端（含 Codex `>= 0.174.0`）下 0 超宽、0 折行、0 核心信息缺失，且空行自动折叠（Codex 旧版 `< 0.174.0` 与版本未知沿 `ADR-0005`/`ADR-0011` 保留 `row(wrap)` 兼容例外）。
2. 材质 3 默认视觉落地：精修实心条 `█░`（`context` 宽 8 / 窄 5 格，`quota` 宽 5 / 窄 4 格，`cache` 默认无柱纯百分比）、默认主段分隔符 `"  "`（ASCII 保持 `" | "`，显式 `theme.separator` 优先）、组内淡点 `" · "`（ASCII `" . "`，通过 IR 分组同时在 ANSI 与 Codex `UiTree` 生效）、完整路径上移至 Row 1（默认 `style="full"`, `maxLength=32`, 窄屏上限 `24`）、默认移出 `session` 标题（模块保留）。
3. 四端四角统一且具高信噪比：Row 1 去除 `⚙ WORKING / ● READY / AUTO`，仅待确认时亮起 `⚠ 待确认 (+N)`；`cost.enabled` 默认 `false`（关闭 HUD 费用展示、计费写盘与按需计费采集，保留解耦上下文窗口解析，设为 `true` 即恢复 4 层计费）；无配额/3P API 时 Row 2 右升 `tokens (↑ ↓)` 明细；Agy 4 桶拆 `quota:primary`（宽 Row 2 右 / 窄 Row 3 右）与 `quota:secondary`（宽 Row 3 右 / 窄 Row 4 右）共享降级并跨行对齐且布局不生成尾随空格；底行左具名显示具体脱敏 MCP 服务器 + `rules/hooks`，底行右统一 `[沙箱 ON/OFF]  ⚡ N tok/s · avg M`（状态栏不显 TTFT，TTFT 完整保留在 `agent-hud -p`）。
4. 保持 `ADR-0011` 单行不折行、优先级感知的全域垂直预算、10 色槽、既有 `config.jsonc` 兼容（显式宽/窄行来源追踪、`hostOverrides.<host>.preset`、旧 `hideSegments: ["quota"]`、显式 `theme.separator`/`paddingLeft`、旧单槽 `quota` 与合并 `environment` 均兼容）、Codex `UiTree` 256 节点约束、5 语词典键一致与 `TestASTArchitectureBoundaries` 全绿。

## 非目标

- 不改动 `ADR-0011` 核心管道契约（单次宽度扣减、确定性边距收缩、5 级单行降级、10 色槽、零盘零锁 `RenderFallback`、`CWDDigest` 脱敏与路径合法尾随空格身份语义）。
- 不新增第 11 个颜色槽，不改动 4 层定价公式或配额仲裁算法（仅在 `cost.enabled == false` 时门控计费输出、按需计费采集与账本写入）。
- 不在 `agent-hud -p`（Session Inspector）中移除 TTFT 指标（TTFT 仅从状态栏移除以保持四端一致）。
- 不包含借鉴 `agy-hud` 的 Agy SQLite/Protobuf 上下文对账与四端上下文增强（已登记为后续独立子项目至 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md`）。
- 不为 Codex MCP 新增协议外属性或伪造空白外边距节点。
- **不可接受的结果（由下方 Scenario 与验收矩阵验证）**：
  - 新增 `quota:primary`/`quota:secondary` 导致应用层跳过配额快照读取（`LoadFresh`）或跳过 Agy `!SawBYOM` transcript 门控；
  - 老用户仅显式设置 `layout.rows` 在 80 列窄屏被内置 `Narrow.Rows` 静默覆盖，或 `hostOverrides.<host>.preset` 混出跨预设宽/窄行；
  - `mergeCollectorResult` 丢弃具名 MCP、或 `ErrorServers` 超过保留窗口永久亮红、或 Pi 连续 >6 次普通工具调用后丢失本会话已用 MCP / 跨会话残留旧 MCP、或 MCP 名称在 SWR/Snapshot/Inspect/Pi IPC 泄露敏感明文；
  - `cost.enabled` 默认 `false` 时仍输出 `cost` 段、读写 `CostState`/`daily-cost-v2.json`、泄露宿主直报费用到快照，或连带破坏目录/覆写上下文窗口解析；
  - `Notice` 或 Pi `ExtensionStatus` 出现时默认先裁掉包含 `mcp`/`sandbox`/`speed` 的底行；
  - 常规运行/空闲态仍输出 `⚙ WORKING` / `● READY`；
  - 任一支持 `col` 的渲染行超宽、折行、产生悬空分隔符或布局生成的行末尾随空格；
  - `internal/domain/...`（含 `_test.go`）违反 `TestASTArchitectureBoundaries` 或 5 语词典键不一致。

## 关键决策

- **视觉定稿与离线归档交接（用户明确决定）**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
|---|---|---|---|---|---|
| `assets/final-hud-v8/index.html`（来源 `final-hud-v8.html` SHA-256 `8278d758d84df5c61f2462727f1028d2ea3abb20399df1213b378a8635e9a795`；归档 `index.html` SHA-256 `97a80dd37532be32c59e865c5314d802b2075ff14291c4f4a0f9dbc6323e2c70`，已停服离线验证交互通过） | 4 宿主（Agy/Claude/Pi/Codex）× 官方订阅 & 3P API × 计费关/开 × 4 预设 × 5 状态（运行/空闲/告警/待确认+MCP错/Notice）× 宽 120 / 窄 80 / 动态 60..140 列 × 6 主题 × 中/英文 | Go 1.27 六边形 + `uniseg` 终端宽度等价演示（已知偏差：① 浏览器字体与终端像素微差；② 原型 JS `visWidth` 将 `⚡` 计 1 列而真实 Go `uniseg` 为 2 列，实现严格以 `uniseg` 为准；③ Codex 无实时列宽按 `COLUMNS`/120 预算且旧版 `<0.174.0` 走 `row(wrap)`）；组件映射表与还原要点见 [final-hud-v8-mapping.md](assets/final-hud-v8-mapping.md) | 采纳材质 3 精修实心条、宽/窄双套预设（断点 110 + `<76` 极窄紧凑档）、四锚点自适应、Agy 双行共享降级右齐平配额、独立 `sandbox` 于 `speed` 前、组内 `" · "` 分隔、具名 MCP、静默状态（仅待确认亮起）、`cost.enabled` 默认关、无 HUD TTFT 速率与优先级垂直预算；对应下方 ADDED/MODIFIED Requirements | 模型、配额、MCP 服务器名、费用、速率与工具样例均为前端静态仿真；真实数据由宿主 Normalizer、Hook/Transcript/Workspace 采集器与仲裁引擎提供 | 对话内用户审阅 `final-hud-v8` 后明确确认 `ok`；经 Codex `gpt-6.3-astra` 独立源码审查修订补齐契约边界 |

- **配置来源追踪、宽/窄兼容与采集能力契约（经源码核实冻结）**：
  - **显式行来源标记（非序列化）**：`Profile` 记录 `ExplicitWideRows`、`ExplicitNarrowRows`、`ExplicitHideSegments`（贯穿 `ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`overlayProfileFields`、`ResolveForHost`、`CloneProfile`、CLI `--preset` 与 `RenderFallback`）。兼容矩阵：
    - 未配置任何行 → 内置预设宽屏 + 内置预设窄屏；
    - 仅显式配置 `layout.rows` → 用户宽屏 + 窄屏继承用户宽屏并应用 `hideSegments`（不被内置窄屏预设覆盖）；
    - 仅显式配置 `layout.narrow.rows` → 内置预设宽屏 + 用户窄屏；
    - 两者均显式配置 → 用户宽屏 + 用户窄屏；
    - `hostOverrides.<host>.preset` 切换预设（未显式设行）→ 同步切换该预设的宽屏与窄屏行。
  - **统一采集能力映射**：在领域配置层定义 `ActiveSegmentCapabilities(rows []RowSpec) map[string]struct{}`，将 `quota` / `quota:primary` / `quota:secondary` 统一映射至 `"quota"` 能力，将 `sandbox` / `environment` 映射至 `"environment"` 能力（同时保留原始段 ID）。`RenderService` 的采集器按需剪枝、`applyQuotaAccessMatrix`（v2 与旧版 `LoadFresh`）及 `shouldConditionallyRunTranscript`（Agy `!SawBYOM` 门控）统一消费能力集合；`hideSegments: ["quota"]` 自动同时隐藏 `quota:primary` 与 `quota:secondary`。
  - **宽/窄/极窄三档与边距边界**：断点 `110` 列严格基于 `HostWidth`（注意 Claude `COLUMNS=80` 扣框架 4 列后 `HostWidth=76`）。窄屏（`HostWidth < 110`）在未显式设置 `paddingLeft`/`paddingRight` 且 `horizontalPadding == 0` 时默认左右边距 `1/1`（宽屏 `2/2`；历史整型 `horizontalPadding: 0` 沿既有合并语义视同未设，显式 0 边距使用 `paddingLeft: 0`/`paddingRight: 0`）。窄屏初始化**不提前强制开启 `gitCompact` 或 `stripDetails`**，80–109 列从完整窄屏细节起测宽，仅超宽时触发 L1→L5；`HostWidth < 76` 启用明确定义的极窄紧凑档（短路径 14、Git 11 列、无柱配额、去 `420k/1M` 与 `(↑↓)`、`⚡ N/s`、仅当前费用、底行省略 `agents`/`tasks`），保证零超宽与零悬空分隔符。
- **状态感知排版与组内分隔符（分离配置与状态）**：
  - 配置层只负责解析用户显式行或所选内置预设；当使用内置预设（`!ExplicitWideRows` / `!ExplicitNarrowRows`）时，布局层基于归一化状态事实 `layoutStateFacts`（`QuotaFamilyCount`、`HasQuota`、`HasTools`、`HasAgents`、`HasTasks`、`HasSpeed`、`HasSandbox`、`HasCost`、`HasTokens`、`HasCache`）生成 4 套预设在宽/窄/极窄下的确定行排布（含 `full` 宽屏无配额升 `tokens` 明细至 Row 2 右、空闲无活动无底行右侧时 Agy 环境并入 Row 3 左；`full` 窄屏双族/单族/无配额三种排布；`compact`、`minimal`、`zen` 宽/窄排布）。
  - `LayoutIR` 通过 `SegmentNode.CompactGroup`（同一非空组名相邻段之间使用组内分隔符 `" · "` / ASCII `" . "`，跨组使用主分隔符 `"  "` / ASCII `" | "`；用户显式设 `theme.separator` 时主分隔符按显式值，组内分隔符参与 Builder 测宽、L5 段淘汰并在 ANSI 与 Codex `UiTree` 一致输出，且绝不产生悬空分隔符）。ANSI 与 `UiTree` 发射器空主题回退分隔符统一为 `"  "`；`PreviewService` 在 `--icons ascii` 时仅当 `Theme.Separator == ""` 才回退 `" | "`，不覆盖用户显式分隔符。
- **`CostSpec.Enabled *bool`（JSON `cost.enabled`，默认 `false`）与暂停/恢复契约**：
  - CLI 语法严格遵循现有 `key=value`：`agent-hud config set cost.enabled=true|false`、`agent-hud config unset cost.enabled`（走 `ValidateUnsetPath` / `isKnownPath`；`isEmptyProfile` 与 `cleanupHostOverride` 必须保留显式 `false`；TUI Section 5 与 Pi 菜单提供三态 `inherit/true/false` 编辑）。
  - `!CostEnabled()` 时：`needsTranscriptForCost` 立即返 `false`；`CostResolver` 仅执行解耦上下文窗口解析（`ResolveContextWindow`，含 `override > host > model_tag > catalog > builtin`）不读写 `CostState`/`daily-cost-v2.json`；`RenderService` 在 `LayoutIR` 与 `SessionSnapshot` 前清空 `state.Cost = nil`（覆盖 `s.costResolver == nil` 路径）并跳过旧账本写入；`InspectService` 跳过实时计费与账本读取（仍做上下文窗口解析并完整输出 TTFT/速率/配额/MCP）；Pi Daemon 响应省略费用修订字段且 `hello` 不恢复旧修订。
  - 重新开启 `cost.enabled=true` 时：沿用既有 `CostState` 因果链与 `Outbox` 幂等恢复（绝不在关闭时删除 `CostState`），按当前会话累计用量与 `LockedUsage` 继续增量计费（若关闭期间 Pi 发生分支切换导致旧修订锚点失配，安全重建当前叶子分支账本；未确认 Outbox 前缀按 `ADR-0010` 幂等回放）。
- **具名 MCP 生命周期、深拷贝与双层脱敏**：
  - `hud.MCPInfo` 新增有界（上限 16）持久化字段 `UsedServers []string`（本会话最近优先）与 `ConfiguredServers []string`（字典序，过滤 `agent-hud` 自身）；**活跃运行中与报错 MCP 名称不靠静态无时间戳字段永久持有，而是在渲染时结合 `NowUnixMs` 与 `ActivityRetentionSec` 从最终合并后的 `state.Tools` 动态派生**，从而与 `computeNextActivityExpiry` 与 `activityRetentionSec=0` 100% 同步、绝不永久亮红（保留无名 `ErrorCount > 0 && Activity == nil && !anyMCPErrChip` 的旧载荷兜底）。
  - Pi `adapters/pi/state.ts` 独立维护有界 `mcpUsedServers`（最多 16 项、单名 `<=64` UTF-8 字节，不受 6-tool IPC 裁剪影响）与 `mcpServerNames`（最多 16 项、过滤 `agent-hud`），在 `resetForSession()` 全部清零（含 `mcpServerCount = 0`），并在 Pi 侧补齐 `agy-<12hex>` 脱敏规则。
  - `mergeCollectorResult` 合并 MCP 名称（Pi 宿主 `ConfiguredServers` 优先于 `.mcp.json`，`UsedServers` 按最近优先去重截断至 16）；全链路深拷贝 + 脱敏覆盖 Workspace 缓存、Transcript Cursor、`SWR` 克隆、`SessionSnapshot` 落盘、`Inspect` `RedactExternalDTO` 与 `renderMCP`。
- **优先级感知垂直预算**：`ApplyVerticalBudget` 维持 `ADR-0011` `hudCapacity = max(0, targetMax - extRows)` 总高不变式，但在需要删正文行时按语义优先级淘汰：**纯活动行（无 `quota:secondary`）→ 次配额行 → 底行（`mcp`/`sandbox`/`speed`）→ 上下文/主配额行 → Row 1 最后保留**，避免 `Notice` 或 Pi `ExtensionStatus` 首选删掉包含速率与沙箱的底行；Pi 同步失配缓存限高保持单调一致。
- **ADR 判断**：所有变更均在 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md) 与 [ADR-0010](../../adr/0010-async-background-sync-tiered-pricing-and-reversible-ledger.md) 既有架构红线内增量演进、可逆配置化，不新增 ADR。

## ADDED Requirements

### Requirement: 独立窄屏预设布局、显式行来源追踪与自适应默认边距

4 套内置预设（`full`、`compact`、`minimal`、`zen`）SHALL 各自定义独立的宽屏（`HostWidth >= 110`）、窄屏（`76 <= HostWidth < 110`）与极窄（`HostWidth < 76`）排布；窄屏且未显式设 `paddingLeft`/`paddingRight`（且 `horizontalPadding == 0`）时默认左右外边距 SHALL 为 `1/1`（宽屏 `2/2`）；仅显式设 `layout.rows` 的旧配置在窄屏下 SHALL 继承用户宽屏行并应用 `hideSegments`，不得被内置 `Narrow.Rows` 覆盖；`hostOverrides.<host>.preset` SHALL 同步切换宽屏与窄屏预设行。

#### Scenario: 80 列窄屏切换独立多行布局且零核心缺失

- **GIVEN** 使用默认 `full` 预设、四宿主任一运行中状态（含 Agy 4 桶订阅、Claude 3P API、Pi、Codex `>=0.174.0`）且 `HostWidth == 80`（另含 Claude `COLUMNS=80 -> HostWidth=76`）
- **WHEN** `Builder.Build` 渲染 `LayoutIR` 并经 ANSI / `UiTree` 输出
- **THEN** 启用 `Narrow.Rows`（默认边距 `1/1`），保留模型/effort、完整路径/Git、`context`（含 `420k/1M`）、配额（含倒计时）或 3P Token 明细、`mcp`、`[sandbox]` 与 `speed`（含 `avg`），每行可见宽 `<= HostWidth`、零折行、零悬空分隔符

#### Scenario: 旧配置仅设 layout.rows 与 hostOverrides 切预设兼容

- **GIVEN** ① 真实 JSONC 仅设置 `layout.rows: [["model","context","custom:project"]]`；② 全局 `full` 叠加 `hostOverrides.pi.preset: "zen"`；③ 显式设置 `layout.paddingLeft: 3, layout.paddingRight: 3`
- **WHEN** 分别在 `120` 列与 `80` 列下加载配置并构建 `LayoutIR`
- **THEN** ① 80 列仍保留用户自定义行含 `custom:project`；② Pi 宽/窄屏均采用 `zen` 排布；③ 80 列遵循显式边距 `3/3`（经确定性收缩守卫）而非 `1/1`

#### Scenario: 极窄 60..75 列与 1..45 列渐进降级零超宽零悬空

- **GIVEN** 默认 `full`/`compact` 预设在 `HostWidth` 为 `1, 2, 4, 8, 12, 16, 19, 20, 21, 22, 23, 24, 45, 60, 64, 75, 76, 80, 109, 110, 120`（中/英文、运行中/待确认）
- **WHEN** 构建 `LayoutIR` 并测宽（以 Go `uniseg` 为准，`⚡` 计 2 列）
- **THEN** `<76` 列启用极窄紧凑档（短路径/Git/无柱配额/`⚡ N/s`），全宽矩阵每行严格 `<= HostWidth`、零折行、无悬空分隔符或空段

### Requirement: 计费默认关闭开关（`cost.enabled`）与暂停恢复契约

`cost.enabled` SHALL 默认为 `false`；为 `false` 时，状态栏 SHALL 不产出 `cost` 段、`RenderService` SHALL 跳过按需计费采集（`needsTranscriptForCost`）与 `CostState`/`daily-cost-v2.json` 读写并清理 `state.Cost`（含无 resolver 路径与快照）、`InspectService` 跳过实时计费估算与账本读取，但解耦上下文窗口解析（`ResolveContextWindow` 含目录与覆写）SHALL 继续正常运行；显式设为 `true` 后四宿主（Agy/Claude/Pi/Codex）SHALL 恢复 4 层定价与因果账本并在 Row 1 右侧展示。

#### Scenario: 默认配置下四宿主隐藏费用、零账本读写但目录上下文窗口正常解析

- **GIVEN** 默认配置（未设 `cost.enabled`）、目录存在非内置窗口模型 `gemini-4-neon (1_048_576)`、Agy（`provisional` 512k）/Claude/Pi/Codex 含 token 与宿主直报费用（含 Git `Stashed: 2` 输出 `$2`）、以及无 resolver 与计数型 `CostState`/`Ledger` Store 夹具
- **WHEN** 执行 `RenderService.Render` 与 `InspectService.Inspect`
- **THEN** 渲染 IR 不含 `ID=="cost"` 段（但 Git `$2` 正常保留）、`CostState`/`daily-cost-v2.json` 零读写、`SessionSnapshot.State.Cost == nil`，且 `Context.Limit == 1_048_576` 被正确解析

#### Scenario: CLI/配置开启与切换 cost.enabled 恢复四端计费及 Pi 修订安全

- **GIVEN** 真实 JSONC 经 `agent-hud config set cost.enabled=true`、`hostOverrides.pi.cost.enabled=false`、`unset` 往返，以及 Pi `开 -> 关 -> 分支切换 -> 重开` 会话流
- **WHEN** 执行配置命令与四宿主渲染（宽 120 / 窄 80，覆盖 `$`/`¥`/`both`）
- **THEN** 开启时四宿主 Row 1 右展示精确/估算费用（宽 `$0.48 · 今日 $3.20` / `~$0.26 · 今日 $1.84`，窄 `$0.48/$3.20`）；`cost.enabled=maybe` 报错；`false` 不被 `isEmptyProfile`/`cleanupHostOverride` 误删；Pi 重开后修订与账本因果一致无损坏

### Requirement: 独立 `sandbox` 段位于底行 `speed` 之前并兼容旧 `environment` 与 `hideSegments`

系统 SHALL 提供独立段 `sandbox`，在内置 `full` 预设（宽/窄）底行右侧置于 `speed` 之前（`["sandbox", "speed"]`），渲染 `沙箱 ON`（绿粗）或 `沙箱 OFF`（琥珀粗）；当生效布局（过滤 `hideSegments` 之前）已声明 `sandbox` 或用户显式隐藏了 `sandbox` 时，`environment` SHALL 仅渲染 `rules`/`hooks`；老自定义布局仅含 `environment` 且未声明/隐藏 `sandbox` 时 SHALL 向后兼容连带输出沙箱；`hideSegments: ["quota"]` SHALL 同时隐藏 `quota:primary` 与 `quota:secondary`。

#### Scenario: Agy 与 Codex 底行右展示沙箱于速率前，隐藏与老配置兼容无回弹

- **GIVEN** ① 默认 `full` 下 Agy（`SandboxOn=true`）、Codex（`SandboxOn=false`）、Claude（`SandboxKnown=false`）；② 自定义行含 `environment` + `sandbox` 且窄屏 `hideSegments: ["sandbox"]`；③ 老配置仅含 `environment` 不含 `sandbox`；④ 老配置 `hideSegments: ["quota"]`
- **WHEN** 在 `120` 列与 `80` 列下渲染
- **THEN** ① Agy 底行右 `沙箱 ON  ⚡ 92 tok/s · avg 78`、Codex `沙箱 OFF  ⚡ 84 tok/s · avg 71`、Claude `⚡ 68 tok/s · avg 54`，底行左不重复；② 窄屏沙箱保持隐藏不被 `environment` 复活；③ 老配置 `environment` 仍输出 `沙箱 ON`；④ `quota:primary` 与 `quota:secondary` 均被隐藏

### Requirement: Agy 多族配额双行共享降级右对齐与行末零尾空（`quota:primary` / `quota:secondary`）

系统 SHALL 支持 `quota:primary` 与 `quota:secondary` 两个配额槽位并与 `quota` 共享同一 `"quota"` 采集能力（确保配额快照 `LoadFresh` 与 Agy `!SawBYOM` 门控正常触发）：多族配额（如 Agy `Gemini` 与 `3P`）拆至两行右侧（宽屏 Row 2/3 右、窄屏 Row 3/4 右），作为共享降级单元统一最终柱/倒计时格式并按窗口语义（`5h`/`7d`）用 `uniseg` 最终宽跨行对齐，非末项倒计时右补、末项左补且布局 SHALL 不生成行末尾随空白（保留路径合法尾随空格）；使用专用 `formatQuotaReset` 保留 `2d4h`；单族配额仅落 `quota:primary`；旧单槽 `quota` 向后兼容。

#### Scenario: Agy 4 桶配额跨行共享降级齐平且无内联配额时正确回填快照

- **GIVEN** ① Agy 4 桶含不等宽倒计时（`1h47m`/`4d` vs `3h15m`/`2d4h`）及左侧严重不对称（Row 3 长工具名触降级）、以及缺失 reset/缺桶/`LeftText` 变体；② Agy stdin 无内联配额但存在有效订阅快照（及 BYOM 切换不借用旧快照对照）
- **WHEN** 在 `120` 列与 `80` 列经 ANSI 和 Codex `UiTree`（`>=0.174.0`）渲染
- **THEN** ① 宽屏 `Gemini` 在 Row 2 右、`3P` 在 Row 3 右，窄屏 `Gemini` 在 Row 3 右、`3P` 在 Row 4 右，两行共享一致降级格式、垂直齐平且布局无行末尾随空格，`2d4h` 不退化为 `2d`；单族无活动 Codex 宽屏 3 行、窄屏 4 行；② 订阅态成功回填快照不误切 3P API 布局，BYOM 态不借用/不写入/不同步订阅快照

### Requirement: 具名 MCP 服务器状态全链路采集、动态过期与双层脱敏

`mcp` 段 SHALL 按「报错（保留窗内动态派生）> 正在调用（运行中动态派生）> 本会话已用（有界 16 项最近优先）> 已配置（`.mcp.json` / Pi `getMcpServers()` 过滤 `agent-hud`，Pi 优先）> 数量兜底」优先级展示脱敏后的具体 MCP 服务器名（宽最多 2 个 `+N` / 窄最多 1 个 `+N`，单名上限 16/12 列）；`mergeCollectorResult`、SWR 缓存、`SessionSnapshot`、`Inspect` DTO 与 Pi IPC SHALL 执行深拷贝与完整脱敏（含 `agy-<12hex>`），且 Pi 在连续 >6 次普通工具调用后仍保留已用 MCP 并在 `resetForSession()` 清空。

#### Scenario: 按运行时优先级显示具名 MCP、跨越保留窗恢复且全链路脱敏不丢不串

- **GIVEN** ① 真实 `RenderService` 经 `.mcp.json` + Transcript + Hook + `mergeCollectorResult` 覆盖 5 态（报错/运行中/已用/已配置/仅计数）；② MCP 报错跨越 5s 保留窗及 `activityRetentionSec=0`；③ Pi 执行 `mcp__codegraph__find` 后连续 6 次 `read`，随后 `resetForSession()` 切新会话；④ 含邮箱/token/`agy-0123456789ab` 的敏感 MCP 名与并发 SWR 请求
- **WHEN** 经渲染、快照持久化、`InspectService` 与 Pi `toPayload` 执行
- **THEN** ① 依次输出 `⚠ mcp:blender err`、`▸ mcp:codegraph`、宽 `mcp:context7, blender` / 窄 `mcp:context7 +1`、宽 `mcp:blender, context7 +1` / 窄 `mcp:blender +2`、`mcp:2`；② 超出保留窗或 `retention=0` 后自动脱离红错态并归零过期时间；③ Pi 仍保留 `codegraph` 且切会话后全部清空；④ 缓存字节、IPC、Inspect DTO 与终端输出零明文且并发副本隔离无数据竞争

### Requirement: 第三方 API / 无配额模式自适应右侧 Token 明细

在使用内置预设（用户未显式覆盖对应宽/窄行）且当前会话无有效配额（如第三方 API / BYOM）时，`full` 宽屏 Row 2 右侧 SHALL 自动展示完整 `tokens` 明细（总计与 `(in↑ out↓)`），`full` 窄屏与 `compact`/`minimal` 亦按 `final-hud-v8` 无配额排布渲染；若用户显式设置了 `layout.rows`（即使内容恰好与预设一致），SHALL 严格按用户配置不自动改写。

#### Scenario: Claude 3P API 与 Agy BYOM 自动填充 Row 2 右侧 Token 明细且尊重显式行

- **GIVEN** ① 默认 `full` 预设、无配额、`Tokens = {Total: 142500, Input: 118000, Output: 24500}`；② 真实 JSONC 显式写明与默认 `full` 相同的 `layout.rows`
- **WHEN** 在 `120` 列与 `80` 列下渲染
- **THEN** ① 宽屏 Row 2 左为 `ctx ...  缓存 88%`、右为 `142.5k (118k↑ 24.5k↓)`，窄屏 Row 3 左 `缓存 88%`、右 `142.5k (118k↑ 24.5k↓)`；② 显式用户行不被自动改写

## MODIFIED Requirements

### Requirement: 默认视觉材质、组内分隔符、路径与 4 预设骨架（升级至 `final-hud-v8` 材质 3）

默认度量与样式 SHALL 更新为：进度条 `barWidth=8` / `narrowBarWidth=5`（`quota` 宽 5 / 窄 4 格，Agy 4 桶窄屏纯百分比 + 倒计时），`context` 分数与 `quota` 倒计时去括号，`cache` 默认 `barStyle="none"` 纯百分比；默认主分隔符为双空格 `"  "`（ASCII 保持 `" | "`，显式 `theme.separator` 优先；ANSI 与 Codex `UiTree` 空主题回退一致为 `"  "`；Codex 同侧段间 `row` 自动转 `row(gap: 2)` 零分隔节点）；同行紧凑组（`tools`/`agents`/`tasks`、`mcp`/`environment`、窄屏 `cache`/`tokens`）使用 IR 组内淡点 `" · "`（ASCII `" . "`）；默认 `layout.path.style="full"`, `maxLength=32`（窄屏上限 `24`）置于 `full` 宽屏 Row 1；`full` 默认移除 `session` 标题（模块保留）。

#### Scenario: 默认样式、组内淡点与显式覆盖在 ANSI 与 Codex UiTree 一致生效

- **GIVEN** 默认配置、显式 `theme.separator: " │ "` + `layout.path.style: "fish"` 配置，以及 `--icons ascii` 叠加显式分隔符配置；覆盖 Codex `0.174.0` 与旧版 `<0.174.0` 及 255/256/257 节点边界
- **WHEN** 经 ANSI 与 Codex `UiTree` 发射器渲染 `120` 列与 `80` 列
- **THEN** 默认配置主段使用 `"  "`（Codex 同侧段间 `row(gap: 2)` 无多余分隔节点）、紧凑组输出 `" · "` 且首/中段隐藏无悬空点、8 格 `context` 条、无柱 `缓存 88%`、Row 1 完整路径且不含 `session`；Codex `>=0.174.0` 在 256 节点内完整保留底行 `mcp`/`sandbox`/`speed`，旧版按 `ADR-0005` 走 `row(wrap)`；自定义分隔符与路径风格严格优先不被 `--icons ascii` 覆写

### Requirement: 优先级感知垂直预算（保护核心底行不因 Notice 或 Pi ExtensionStatus 被首删）

`ApplyVerticalBudget` 在维持 `ADR-0011` `hudCapacity = max(0, targetMax - extRows)` 总高上限的前提下，当需要裁剪正文行时 SHALL 按语义优先级淘汰（纯活动行 → 次配额行 → 底行 → 上下文/主配额行 → Row 1 最后保留），而非盲目删除最后一行；Pi 同步失配缓存限高 SHALL 保持一致。

#### Scenario: 80 列与 120 列叠加 Notice 或 Pi ExtensionStatus 优先保护底行速率与沙箱

- **GIVEN** `full` 预设（宽 4 行 / Agy 窄 5 行）分别叠加 `Notice`、`hasVisibleExtensionStatus`、两者同时存在，以及 `hudCapacity` 为 `0, 1, 2, 3, 4, 5`
- **WHEN** 执行 `ApplyVerticalBudget` 与 Pi 扩展渲染
- **THEN** 总高严格不超过目标上限；当 `hudCapacity >= 3` 且存在中间纯活动行时，优先折叠活动行并保留 Row 1 与底行 `mcp`/`sandbox`/`speed`

### Requirement: 状态段静默化（移除 `working` / `ready` / 冗余 `AUTO`，仅待确认亮起）

`renderStatus` SHALL 不再渲染 `working`、`ready`、`ActiveThinking` 与冗余 `CycleMode` 常规徽章，仅在 `State == "confirm"` 时于行首高亮渲染 `⚠ 待确认 (+N)` / `⚠ CONFIRM (+N)`（保留显式 `VimMode` 如 `[N]` 或非默认 `OutputStyle`）；仅含 `status` 的自定义静默布局输出合法空帧且在 `RenderFallback`/MCP 中不得复活旧帧。

#### Scenario: 运行与空闲态静默、待确认态亮起且纯静默布局安全返回空帧

- **GIVEN** 会话状态依次为 `working`、`ready`、`confirm (PendingCount=1)`，以及仅配置 `[["status"]]` 的静默布局
- **WHEN** 经 `Builder`、ANSI、Codex MCP 与 `RenderFallback` 渲染
- **THEN** `working` 与 `ready` 时 `status` 不输出、Row 1 以粗体模型名开头；`confirm` 时行首输出琥珀粗体 `⚠ 待确认 (+1)`（英文 `⚠ CONFIRM (+1)`）；纯静默布局返回合法空帧（Codex `"null"`）且零盘零锁不复活旧帧

### Requirement: 四端状态栏速率格式统一（移除状态栏 TTFT，保留 `agent-hud -p` TTFT）

`renderSpeed` 在状态栏中 SHALL 统一输出 `⚡ <rate> · avg <avg>`（保留 `~` 估算前缀；极窄降级 `⚡ <N>/s`），不再于状态栏输出 `TTFT`；`InspectService`（`agent-hud -p` JSON / `--plain` / TUI）SHALL 继续完整展示实测或估算的 `TTFT` 与 provenance。

#### Scenario: 四宿主状态栏速率格式一致且 Inspect 三端输出保留 TTFT

- **GIVEN** Pi（实测 `74 tok/s`, `avg 62`, `TTFT 310ms`）、Claude（估算 `68 tok/s`, `avg 54`, `TTFT ~420ms`）、Agy（实测 `92 tok/s`, `avg 78`, 无 TTFT）与 Codex（实测 `84 tok/s`, `avg 71`, 无 TTFT）
- **WHEN** 分别运行状态栏渲染与 `agent-hud -p`（JSON / `--plain` / TUI）
- **THEN** 四端状态栏右下角均不含 `TTFT`，格式统一为 `⚡ <rate> · avg <M>`；`agent-hud -p` 三种输出均完整保留 Pi 实测与 Claude 估算的 TTFT 与来源

### Requirement: 5 语短标签、Schema、TUI（含动态预览与 Wizard）、Pi 菜单与六边形架构同步

5 语词典（`en`、`zh-CN`、`zh-TW`、`ja`、`ko`）紧凑 HUD 标签（`ctx`/`5h`/`7d`）与新 TUI 字段、`schemas/config.schema.json`、TUI 配置工作室（含 `motion.go` 动/静一致预览、Section 2 窄屏行与 `quota` 互斥校验、Section 5 `cost.enabled` 三态）、Wizard、Pi 交互配置菜单、`PreviewService` SHALL 全部同步，且 `go vet`、`TestASTArchitectureBoundaries`、`CGO_ENABLED=1 -race`、`CGO_ENABLED=0` 与 Pi 适配器测试 SHALL 100% 通过。

#### Scenario: 配置入口、动态静态预览、5 语键集合与全量静态/竞态测试全绿

- **GIVEN** 完整实现新布局、新配置项与多语言更新后的代码库
- **WHEN** 验证 Studio（开/关动画、reduced motion）、Wizard、Pi 菜单、5 语 parity 测试与全量 Go/TS 套件
- **THEN** 动/静态四端预览语义一致，5 语 JSON 键集合完全一致，无领域层非法导入，竞态与 `CGO_ENABLED=0` 静态测试全绿
