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
  - **显式行来源标记与稀疏/已解析区分（非序列化）**：`Profile` 记录 `ProvenanceResolved`、`ExplicitWideRows`、`ExplicitNarrowRows`、`ExplicitHideSegments`（`json:"-"`，贯穿 `ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`overlayProfileFields`、`ResolveForHost`、`CloneProfile`、`applyDraftProfile`、CLI `--preset`、Studio 编辑与 `RenderFallback`）：
    - 未解析的稀疏配置（JSONC 反序列化、项目 `.agent-hud.jsonc`、`StudioModel.draft` 单作用域编辑副本或手工稀疏 `Profile`）具有 `ProvenanceResolved == false`，合并时按 `len(Layout.Rows)>0` / `len(Layout.Narrow.Rows)>0` / `Layout.Narrow.HideSegments!=nil` 建立显式来源标记，并在产出的生效 `Profile` 上置 `ProvenanceResolved = true`（`PresetProfile` 产出 `ProvenanceResolved = true` 且三个 `Explicit*` 均为 `false`）。
    - 已解析 `Profile`（`ProvenanceResolved == true`，例如 `ConfigService.PreviewDraft` 传入 `PreviewService` 的 `DraftProfile`、`StudioModel.effectiveEditProfile()`）再次传递或二次合并时**严格保留**原有 `Explicit*` 标记，绝不因 `len(Rows)>0` 将内置预设误标为用户自定义行；`--preset <name>`、`hostOverrides.<host>.preset`（未显式设行）及 Studio 两处切预设入口（`studio_forms.go` Section 1 与 Section 6）均**统一清空旧显式行/隐藏列表并重置** `ExplicitWideRows = false`、`ExplicitNarrowRows = false`、`ExplicitHideSegments = false`；Studio 保持编辑用稀疏 `draft` 与预览用生效 `Profile` 分离，仅在操作合法且实际完成矩阵修改后再置位对应 `Explicit*`（边界移动失败或无操作保持原状不变）。
    - 宽/窄兼容矩阵：① 未配置任何行 → 内置预设宽屏 + 内置预设窄屏；② 仅显式配置 `layout.rows` → 用户宽屏 + 窄屏继承用户宽屏并应用 `hideSegments`（不被内置窄屏预设覆盖）；③ 仅显式配置 `layout.narrow.rows` → 内置预设宽屏 + 用户窄屏；④ 两者均显式配置 → 用户宽屏 + 用户窄屏；⑤ `hostOverrides.<host>.preset` 切换预设（未显式设行）→ 同步切换该预设的宽屏与窄屏行。
  - **统一采集能力映射与预设能力并集**：在领域配置层定义 `ActiveSegmentCapabilities(rows []RowSpec) map[string]struct{}`（将 `quota` / `quota:primary` / `quota:secondary` 统一映射至 `"quota"` 能力，`sandbox` / `environment` 映射至 `"environment"` 能力，同时保留原段 ID）及 `ActiveSegmentCapabilitiesForProfile(p Profile, hostID string, widthBudget int) map[string]struct{}`：显式自定义行按实际生效行（扣 `ExpandHiddenSegments`）计算；内置预设按该预设在全部状态分支下与定稿原型 `final-hud-v8/index.html` 一致的**段能力并集**（扣 `ExpandHiddenSegments`）计算；其中内置 `minimal` 预设分离**展示能力**与**Transcript 采集触发** —— 保留 `duration` 展示（仅消费宿主已有时长 `state.DurationSec`，不把内置 `minimal` 的 `duration` 计入无条件 Transcript 触发集，且不含 `speed`/`tokens`/`tools`/`mcp`），从而在官方 Claude 含宿主费用时严格保持零 Transcript 采集（显式自定义含 `duration` 行、`full`/`compact` 预设，以及上下文缺失/Agy `!SawBYOM`/计费开启条件采集全部保留）。`RenderService` 的采集器按需剪枝、`applyQuotaAccessMatrix`（无内联配额且无 `"quota"` 能力时跳过 v2 `LoadArbitratedState` 与旧版 `LoadFresh` 读盘回填）及 `shouldConditionallyRunTranscript`（Agy `!SawBYOM` 门控）统一消费该能力集合；`hideSegments: ["quota"]` 自动同时隐藏 `quota:primary` 与 `quota:secondary`。
  - **宽/窄/极窄三档、边距与窄屏间隔边界**：断点 `110` 列严格基于 `HostWidth`（注意 Claude `COLUMNS=80` 扣框架 4 列后 `HostWidth=76`）。窄屏（`HostWidth < 110`）在未显式设置 `paddingLeft`/`paddingRight` 且 `horizontalPadding == 0` 时默认左右边距 `1/1`（宽屏 `2/2`；历史整型 `horizontalPadding: 0` 沿既有语义视同未设，显式 0 边距用 `paddingLeft: 0`/`paddingRight: 0`），且未显式设 `layout.minGap` 时窄屏默认最小间隔 `MinGap = 2`（宽屏 `4`，经 `EffectiveMinGapForWidth` 计算），既保留既有 Git 方括号短格式（如 `⎇ feat/layout-v3 [+2 !3 ↑1]`），又使 Claude `HostWidth=76` 在定稿标准样例（`~/workspace/agent-hud` + `⎇ feat/layout-v3 [+2 !3 ↑1]`，无额外 `+Added -Del`/worktree/PR 附加徽章时可用 74 列：`21+2+27+2+21 = 73 <= 74`）下不触发路径压缩（存在额外 Git 附加字段时由 L1–L5 安全压缩保零超宽）。窄屏初始化**不提前强制开启 `gitCompact` 或 `stripDetails`**，76–109 列从完整窄屏细节起测宽，仅超宽时触发 L1→L5；`HostWidth < 76` 启用明确定义的极窄紧凑档（短路径 14、Git 11 列、无柱配额、去 `420k/1M` 与 `(↑↓)`、`⚡ N/s`、仅当前费用、底行省略 `agents`/`tasks`），保证零超宽与零悬空分隔符。
- **状态感知排版与统一相邻段分隔符（分离配置与状态）**：
  - 配置层只负责解析用户显式行或所选内置预设；当使用内置预设（`!ExplicitWideRows` / `!ExplicitNarrowRows`）时，布局层基于归一化状态事实 `layoutStateFacts`（`QuotaFamilyCount`、`HasQuota`、`HasTools`、`HasAgents`、`HasTasks`、`HasSpeed`、`HasSandbox`、`HasCost`、`HasTokens`、`HasCache`）严格按 `final-hud-v8/index.html` 生成 4 套预设逐状态排布真值表：
    - `zen`：宽 `[status, model, ctx]`；窄 `[status, model] | [ctx]`。
    - `minimal`（不含 `speed`/`tokens`）：宽 `[status, model, ctx, path, git] | [quota:primary 首桶 或 cost/duration]`；窄 Row 1 `[status, model] | [ctx]`，Row 2 `[path, git] | [quota:primary 去倒计时 或 cost/duration]`。
    - `compact`：宽 Row 1 `[status, model, path, git] | [duration, cost]`，Row 2 `[ctx, cache] | [quota:primary 或 sandbox+speed]`，双族增 Row 3 `[活动或 sandbox+speed] | [quota:secondary]`；窄 Row 1 `[status, model] | [duration, cost]`，Row 2 `[path, git] | [ctx]`，Row 3+ 双族为 `[cache·speedShort | quota:primary]` + `[活动或 mcp | quota:secondary]`、单族为 `[quota:primary | speedShort]`（无 `cache`/`mcp`）、无配额运行中为 `[cache·tokShort | sandbox+speed]`（无配额空闲 2 行）。
    - `full`：宽 3–4 行（Row 2 无配额右升 `tokFull`，空闲无底行右侧时 Agy 环境并入 Row 3 左）；窄屏：Agy 双族固定 5 行（R1 身份、R2 路径/Git/ctx、R3 `cache·tokShort | Gemini`、R4 `tools | 3P`、R5 `mcp·agents·tasks | sandbox speed`）；单族 4–5 行；无配额**空闲态 3 行**（R1 身份、R2 路径/Git/ctx、R3 `mcp | sandbox speed`）、**运行中 4–5 行**（插入 `cache | tokFull` 及可选活动行）。
  - `LayoutIR` 通过 `SegmentNode.CompactGroup` 与单一权威相邻段分隔符解析函数 `layout.InterSegmentSeparator(prev, next, mainSep, ascii)` 统一驱动普通测宽、`rowOverhead`（接收段切片而非计数）、`rowPlainText`、整行复测、预算分配、段淘汰、截断（`truncateSegmentToBudget` 必须保留 `CompactGroup`）以及 ANSI / Codex `UiTree` 双发射器：`flow` 模式左右锚点边界始终使用主分隔符；同侧相邻同组段使用 `" · "`（ASCII `" . "`），覆盖活动组（`tools`/`agents`/`tasks`）、底行左组（`mcp`/`environment`，含 Agy 窄屏 `mcp`/`agents`/`tasks`）与紧凑指标组（窄屏 `cache`/`tokens` 及 `compact` 的 `cache`/`speed`）；显式 `theme.separator` 优先作用于主分隔符；ANSI 与 `UiTree` 空主题回退分隔符统一为 `"  "`；`PreviewService` 在 `--icons ascii` 时仅当 `Theme.Separator == ""` 才回退 `" | "`。
- **`CostSpec.Enabled *bool`（JSON `cost.enabled`，默认 `false`）与暂停/恢复因果契约**：
  - CLI 语法严格遵循现有 `key=value`：`agent-hud config set cost.enabled=true|false`、`agent-hud config unset cost.enabled`（走 `ValidateUnsetPath` / `isKnownPath`），且 `internal/adapter/inbound/cli/config_lifecycle_cmd.go` 的 `classifyConfigFieldKind` 注册 `cost.enabled` 为布尔类型，使原生 `--patch-json`/`--patch-stdin`/`--dry-run` 及 `hostOverrides.<host>.cost.enabled` 均合法通过；`isEmptyProfile` 与 `cleanupHostOverride` 保留显式 `false`；TUI Section 5 与 Pi 菜单提供三态 `inherit/true/false` 编辑。
  - `!CostEnabled()` 时：`needsTranscriptForCost` 立即返 `false`；`CostResolver` 仅执行解耦上下文窗口解析（`ResolveContextWindow`，含 `override > host > model_tag > catalog > builtin`）且 `ShouldCommit == false`，不读/写 `CostState`/`daily-cost-v2.json`；`RenderService` 在 `LayoutIR` 与 `SessionSnapshot` 前清空 `state.Cost = nil`（覆盖 `s.costResolver == nil` 宿主直报路径）并跳过旧账本写入；`InspectService` 在完成可信 host/CWD 身份校验（`inspect_service.go:142-165`）之后、首次计费依赖调用之前统一解析 `effProfile`，当 `!CostEnabled()` 时跳过 `BoundChannelHost` 与 `Ledger.Summarize` 读盘、清空快照历史 `state.Cost = nil`、在 `port.InspectReport` 暴露 `CostEnabled: false`（TUI/`--plain` 明确显示“未开启计费”而非 `$0.00`，仍执行上下文窗口解析并完整输出 TTFT/速率/配额/MCP）。
  - **Pi Daemon 握手、连接复用与权威重同步协议（严格保留 Rule 3 优先于 Rule 4）**：
    - `daemon/server.go` 的 `hello` 握手不再直接读取 `CostState`，同时清理 `adapters/pi/client.ts` `prewarm()` 在已连接状态下调用不存在的 `this.sendHello(...)` 的既有缺陷（已连接时直接安全返回）；修订恢复统一延迟至首次携带完整作用域（`host`/`cwd`/`env`/`configPath`）的 `render` 请求。
    - **权威修订发布、分宿主并发 CAS 策略与跨配置域 Outbox 恢复（严格保留 Rule 3 优先于 Rule 4）**：
      - `CostEvalCandidate` 显式保留提交前已验证磁盘基线（`ExpectedBaseline` 固定 6 字段：`HasDisk`/`StateRevision`/`SourceGen`/`LastLeafEntryID`/`LastOutboxCommitID`/`ConfigSeq`，及 `HasDisk == false` 恢复路径的 `ExpectedLedgerCommitID`，关闭 R11-08）。在 `port` 新增非破坏性可选扩展接口 `ConditionalCostStateStore`（`SaveIfBaselineMatches(state, expected, now) (persisted, conflict bool, current CostState, err error)`），由 `cache/cost_state.go` 在 L2 共享租约 + 分片锁 + `.lock` 文件锁内**重新读取磁盘并校验 6 字段基线**（当 `expected.HasDisk == false` 且磁盘文件仍不存在时，在锁内经只读 `LedgerSessionReader` 复验账本权威因果头 `liveWM.LastAppliedCommitID == expected.ExpectedLedgerCommitID` 及 `ConfigSeq`/`StateRevision` 防 ABA 窗口，严格单向锁序 `L2 → CostState 条目锁 → CostLedger 读锁`）后再原子写盘：租约未获返 `(false, false, zero, nil)`（保留 `cost_resolver_test.go:442-468` 无阻塞降级）；基线冲突或 ABA 冲突拒绝覆盖并返 `(false, true, latestState, nil)`；匹配写入返 `(true, false, nextState, nil)`。
      - **分宿主 CAS 冲突语义、单调 `LockedUsage`/代际守卫、配置快照一致性、异步策略复验与双 Ledger 刷新**：① **Pi（`hostID == "pi"`）** 具分支树与主动重同步客户端，冲突时严格 fail-closed 拒绝覆盖并返回最新磁盘锚点 + `SessionRevisionResyncNeeded = true`；② **非 Pi 宿主（Codex/Claude/Agy，含延迟异步提交队列）** 无 Pi 重同步客户端，遇到 CAS 冲突时由 `CostResolver.CommitCandidate` 基于最新 `latestDisk` 执行**有界重算重试（最多 3 次）**；③ **单调锁定用量、代际续接（含停计费重建校准）与失效暂存阻断（R8-06 / R9-05 / R10-08 / R10-09 / R11-05）**：非 Pi 普通评估与 CAS 冲突重算均严格拒绝低于磁盘代际（`state.SourceGen > 0 && state.SourceGen < disk.SourceGen`）的旧用量输入；计费开启路径读取会话既有代际写入 `state.PersistedSourceGen` 并透传至 `cloneStateForCollector`（计费关闭零读盘、传 `0`）；当 Cursor 独立淘汰导致 `!hasDisk` 时：若计费开启（`PersistedSourceGen > 0`），重建直接沿用 `max(1, PersistedSourceGen)` 且 `SourceGenUnanchored = false`；若在**停计费期间**重建（`PersistedSourceGen == 0`），则标记 `CursorState.SourceGenUnanchored = true`（`SourceGen = 1`），待后续重新开启计费时在 `WithEntryLock` 与文件连续性校验通过后执行**一次性可信校准**（提升至 `PersistedSourceGen` 并清 `SourceGenUnanchored = false`），同时真正已锚定的迟到低代际扫描（`SourceGenUnanchored == false`）仍被严格拒绝、普通增量绝不随意自增代际；在同有效代际且同一定价策略的增量锁定路径（`hasDisk && !isFullRebuild && !policyChanged`）下，下一份 `CostState.LockedUsage` 必须与 `disk.LockedUsage` 按模型与全 10 计价维度逐项取 `max` 并保留迟到快照中缺失的既有模型，绝不因迟到/回退用量快照覆盖更新水位导致后续重复计费（合法 `SourceGen` 重建与定价策略变更仍允许全量重算）；在 `PrepareRender` 延迟提交中，凡涉及变更用量的暂存 Transcript Cursor 提交均记录显式提交结果 `cursorOutcome`（`committed` / `conflict` / `failed`），仅当该 Cursor 明确 `committed` 时才继续执行后续 `CostResolver.CommitCandidate`，若因竞争冲突（`port.ErrStagedCommitConflict`）、锁超时、写盘 I/O 失败或更早缓存条目报错未执行而未达 `committed`，一律跳过依赖该 Cursor 的计费提交（并对非冲突的真实 I/O 故障保留错误记录；直接渲染落败则回填获胜磁盘 Cursor）；④ **配置与摘要单快照绑定及异步策略复验（R8-07 / R9-06 / R10-11）**：`jsonc.Store` 实现非破坏性可选接口 `ConfigSnapshotLoader`（`LoadEffectiveWithDigest`），使生效 `Profile` 与 `(ConfigDomainKey, ConfigFileHash)` 源自**同一份磁盘文件快照**（共享 `computeDigestFromSnaps`）；采集器执行完毕后、计费评估前若 `VerifyCurrentFileHash` 检测到配置已变，执行**至多 1 次有界重载**重算生效配置与摘要；`CostResolver.CommitCandidate` 在每次写盘前与每次 CAS 冲突重算前经 `PricingPolicyVerifier.VerifyCurrentFileHash` 复验候选 `ConfigFileHash` 仍为当前磁盘有效配置（若 `!valid || liveHash != cand.ConfigFileHash` 则立即中止写盘，绝不用迟到旧配置覆写新 `CostState`；而当候选 `ConfigFileHash == liveHash` 属于**同一当前有效配置**时，即使 `latestDisk.ConfigSeq` 已由并发提交从 `0` 推进至正数，仍允许基于 `latestDisk` 与其 `ConfigSeq` 有界重算重试，无 `verifier` 时仅在 `latestDisk.ConfigSeq > expected.ConfigSeq` 且配置哈希不同才中止）；⑤ 若长驻 `inMem` 账本因另一进程/实例已推进磁盘而命中前驱不匹配（`PrevCommitID != lastApplied`），`CostLedger.ApplyOutboxBatch` 执行**至多 1 次有界磁盘基线重载并合并本地未刷提交**后重试（仍严格拦截真正孤立前驱），确保跨进程/双实例并发提交水位单调且 Outbox 因果链连贯。
      - `RenderService` **仅在 `CostState` 确认成功落盘后**才发布新候选修订（含后续 `Ledger`/`AckOutbox` 失败时仍以已落盘锚点为准）；未落盘或 Pi 并发 CAS 冲突时只发布最新磁盘权威锚点（Pi 冲突置 `SessionRevisionResyncNeeded = true`），绝不发布不存在于磁盘的修订。
      - **纯单调配置谱系、会话隔离持久化前缀、版本化完整恢复基线、零金额基线检查点、锁保护 Prune 与渠道双闭环（F01/R02/R7-01/R7-03/R8-02..05/R9-02..04/R9-06/R10-03..07/R11-01..08）**：① 当重新开启计费后 `len(disk.PendingLedgerCommits) > 0`、`!needsNewCommit` 且最新 pending 项 `ConfigFileHash != currentConfigFileHash` 时，`CostResolver` 在当前配置摘要 `H2` 下追加一条链接至 `disk.LastOutboxCommitID` 的**零增量因果对账提交 `c2(H2)`**；② **纯单调 `ConfigSeq` 谱系取代判定与深拷贝隔离（R11-06 / R11-07）**：移除可变 `HashSeq` map，`configDomainLineageV2` 保持纯值结构；`CostResolver` 始终从 `max(disk.ConfigSeq, wm.ConfigSeq)` 同步回填 `ConfigSeq`，`cache/ledger_v2.go`（活跃 `316–329,381–390` 与归档 `620–637`）的 `isHistoricalOutboxSuperseded` 严格仅按本会话单调序号 **`c.ConfigSeq > 0 && sessConfigSeq > c.ConfigSeq`** 判定是否被本会话取代 —— 彻底消除 `H0 → H1 → H2`、配置撤销 `H0 → H1 → H0` 与历史摘要复用 `H0 → 旧 H1 → H2` 的跨日错账，亦不因同目录会话 B 更新共享域跳过会话 A 归账，配合 `CommitCandidate` 实时 `VerifyCurrentFileHash` 守卫与严格前驱校验阻断迟到 `H1` 覆写 `H2`；所有涉及 `LockedUsage` map 的路径（`cloneLedgerV2`、活跃转归档、`LookupSessionWatermark` 及提交落账）均强制深拷贝隔离；③ 当 `staleRejected && !hasLaterCurrentConfig` 拒绝未入账且未推进 `LastAppliedCommitID` 的提交时返回 `acked: false`；且 `cache/ledger.go` 将持久化证据改为**会话隔离索引 `lastDiskPersistedBySession[sessionID]`**（每次加载/刷盘后按最新 `disk` 载荷的活跃与归档会话记录全量重建，禁止跨会话平铺集合与仅凭 `flushedVersion >= targetVer` 盲返刷盘前 `appliedIDs`），短进程 Flush 成功后严格按当前 `SessionID` 磁盘证据重算连续已持久化前缀（同步兼容正常 `<=64` 与超 64 条连续前缀锚定）；④ **统一四路径批次重放、版本化完整恢复水位、零金额基线检查点与升级防误删 Prune（R8-03 / R9-02 / R10-03..05 / R11-01..03）**：`ApplyOutboxBatch`、`replayPendingEntries`（Flush 与重载合并）、长驻重载合并及 `PreviewOutboxBatch` 统一走同一单会话批次应用逻辑 —— 单会话因果连续批次命中本会话持久化 `LastAppliedCommitID`/`AppliedCommitIDs` 时按因果归纳跳过已落盘前缀并续接；已有非空因果头 `lastApplied != ""` 且遇到未命中幂等与连续锚点的空前驱提交（`CommitID != "" && PrevCommitID == ""`）时**必须拒绝（`acked: false`，零金额与因果头回退）**；`LedgerOutboxEntry`/`LedgerOutboxCommit`、活跃/归档账本记录与 `port.LedgerSessionReader`（`LookupSessionWatermark`，计费关闭零调用）引入 **`RecoveryBaselineVersion`（当前 `= 1`）** 随提交持久化已脱敏的完整恢复基线（10 维 `LockedUsage`、`PricingPolicyHash` 及 Pi 分支锚点 `StateRevision`/`LastLeafEntryID`/`LastBranchDepth`/`LastBranchPathHash`），且每当恢复基线变化（Pi 同金额分支前进、首次非空渠道绑定、`LockedUsage` 扩展、或旧账本 `RecoveryBaselineVersion < 1` 需回填）时 `CostResolver` 均生成持久化**零金额因果检查点**（账本落盘更新基线且 `Days` 零增量，关闭 R11-03）；`CostStateStore.Prune` 两条淘汰路径在删除前按 `L2 → 同键条带锁 → 条目 .lock` 锁内重检文件身份、`len(PendingLedgerCommits) == 0`、更新时间未刷新，**且若账本仍处于旧版 `RecoveryBaselineVersion < 1` 则保护该 `CostState` 不被淘汰直至回填完成**；若旧版 `CostState` 升级前已手工缺失（`!hasDisk && wm.Exists && wm.RecoveryBaselineVersion < 1`），非 Pi 采用防双算单调下界 `max(wm.TotalNano, calcNano)`（严禁空锁价叠加双算 `$12`）并升级为版本 `1`，Pi 对无证明或祖先回退 fail-closed 严禁落入首次建账分支（关闭 R11-02）；⑤ **公开端口 `AppendOutbox` 完整保留未确认队列（R8-04）**：`cache/cost_state.go` 移除 `AppendOutbox` 在 64 条处静默截头（仅极端防御上限 `4096` 显式报错且不改写原队列与 `LastOutboxCommitID`）；⑥ **渠道绑定、独立断链混合分裂迁移、归档首次绑定与空渠道保护（R8-05 / R9-03 / R9-04 / R10-06 / R10-07 / R11-04）**：在 `policyChanged` 判断与价格查找**之前**规范化有效渠道 —— 独立于 `disk.BoundChannelHost` 当前是否已与 `wm.BoundChannelHost` 相等，凡检测到 `wm.Exists && wm.BoundChannelHost != "" && wm.LastAppliedCommitID != ""` 且 `pending[0]` 前驱相对 `wm.LastAppliedCommitID` 已断裂且 `pending[0].BoundChannelHost` 与 `wm.BoundChannelHost` 冲突（如旧版误 Ack `c1(relay-b)` 后队列残留 `[c2(prev=c1, relay-b), c3(prev=c2, relay-a)]` 使 `disk.BoundChannelHost` 已回到 `"relay-a"`），或 `disk.BoundChannelHost != wm.BoundChannelHost`（含空 pending 或未断裂队列），均按账本权威绑定修复并剔除队列中断裂的异渠道条目、将合法原渠道尾部重链至 `wm.LastAppliedCommitID`（普通同渠道/空渠道孤立前驱 `prev="bogus"` 绝不放行）；空账本渠道绝不覆写已有非空绑定；已有有效绑定且新请求渠道为空时**严格继承原绑定渠道**；新请求为另一非空渠道则 `CostResolver` 不覆写绑定也不入队冲突提交；`ledger_v2.go` 归档路径与活跃路径对称建立首次非空 `BoundChannelHost` 持久化绑定（`changed=true`），且活跃与归档路径对直接端口或遗留队列中的渠道冲突 Outbox 提交（`CommitID != ""`）记录为可持久化零金额因果检查点（保留无 `CommitID` 的 `ledger_v2_test.go:334–385` 既有行为）。
      - 当 `hostID == "pi"` 且磁盘已有锚点（`disk.StateRevision > 0`）但载荷缺失 `BranchProof` 时，`CostResolver` fail-closed 走 Rule 3 拒绝并返回磁盘权威锚点；在 `sameLeaf` 分支若客户端基线与磁盘锚点不一致（`bp.BaseStateRevision != disk.StateRevision || (disk.LastLeafEntryID != "" && bp.BaseLeafEntryID != disk.LastLeafEntryID)`，同时涵盖基线领先与同修订异叶 `disk=(5,B), base=(5,A), target=B`），亦返回磁盘权威锚点并置位 `SessionRevisionResyncNeeded = true` 让客户端回正。
      - **全量 render 回包统一代际守卫与 Mock 兼容（R8-09）**：`adapters/pi/client.ts` 的 `render()` 不再提前改写 `sessionRevisions` 缓存（涵盖普通成功回包与重同步回包）；在 `ExtensionClientLike` 补充可选 `recordSessionRevision?(...)` 方法并由 `adapters/pi/extension.ts` 在完成 `reqGen === sessionGeneration` 与当前 `sessionId` 代际校验后以安全可选链调用 `recordSessionRevision` 与 `state.syncDaemonSessionRevision`（当 `res.sessionRevisionResyncNeeded === true` 时以 `authoritative = true` 无条件覆写并立即重算含正/反向扫描的 `branchProof`），并按 `(sessionId, leafEntryId, diskStateRevision)` 触发**至多 1 次**即时重同步 `render`（同分支走 Rule 2、真分叉走 Rule 4、祖先回退仍被 Rule 3 拦截零循环、未确认 Outbox 幂等回放）。
- **具名 MCP 生命周期、工具 ID 防泄露（含 Hook 与历史缓存）、Pi 错态保活与双层脱敏**：
  - `hud.MCPInfo` 新增有界（上限 16）持久化字段 `UsedServers []string`（本会话最近优先）与 `ConfiguredServers []string`（字典序，过滤 `agent-hud` 自身）；**活跃运行中与报错 MCP 名称不靠静态无时间戳字段永久持有，而是在渲染时结合 `NowUnixMs` 与 `ActivityRetentionSec` 从最终合并后的 `state.Tools` 动态派生**，从而与 `computeNextActivityExpiry` 与 `activityRetentionSec=0` 100% 同步、绝不永久亮红（保留无名 `ErrorCount > 0 && Activity == nil && !anyMCPErrChip` 的旧载荷兜底）。
  - **嵌入式密钥匹配与全链路工具 ID 脱敏（含 Hook 入口与旧缓存）**：修复 Go `layout/redact.go` 与 TS `adapters/pi/state.ts` 中 `reAPIKeys` 因 `\b` 无法匹配下划线内嵌密钥（如 `mcp__sk-ant-dummy123456__find`）的缺陷；禁止任何路径用原始工具名作为调用 ID 或持久化 map key ——
    - **Hook 入口与持久化边界（含 `AgentID` 与 `ActiveAgents`）**：`internal/app/hook_service.go` 解析时（涵盖 `ToolID` 与 `subagent-start`/`subagent-stop` 的 `AgentID`）与 `internal/adapter/outbound/storage/cache/hook_store.go` 全部三条路径（`Apply` 去重/墓碑前、`LoadFresh` 读旧 sidecar、`CommitMatchedInvocations` 重写旧 sidecar）共用同一幂等规范化函数调用 `layout.SanitizeToolCallID`（常规干净 ID 保留用于跨源去重，含敏感信息或撞内部保留前缀的 ID 转确定性 `call-<12hex>`/`ext-<12hex>`），同步覆盖 `ActiveTools`、`ActiveAgents[].ID`、`CompletedEvents` 与 `Tombstones` 键（严格保留乱序防复活语义）；
    - **Transcript 全字段版本化脱敏边界与全路径条目锁（R8-01/R8-08/R9-01/R9-05/R10-01/R10-02/R10-08/R10-09）**：`transcript/{cursor,claude_speed,codex_speed}.go` 以版本标记 `CursorState.CorrelationEncodingVersion`（当前 `= 1`）与全字段规范化函数封堵**全部**外部可控 `CursorState` 持久化字段 —— ① 工具调用严格隔离外部 ID 与内部匿名 ID 命名空间（内部匿名 ID 用保留前缀 `__hud_anon:<seq>`；外部撞前缀转 `ext-<12hex>`，含敏感模式转 `call-<12hex>`，常规干净 ID 保留）；匿名配对用无明文 `k-<12hex>` 持久化至 `CursorState.AnonQueues[corrKey]`；② `codex_speed.go` 的 `TurnOpenTools` 复用 `applyCodexRolloutEvent` 返回的脱敏/不透明调用 ID，严禁写入原始 `CallID`/`Name`；③ **无碰撞外部关联 ID 编码（R9-01 / R10-02）**：外部原始关联 ID 入口统一调用 `layout.EncodeCorrelationID(rawID)`（始终计算 `cid-<16hex>`，**严禁仅凭字符串形状跳过编码**，确保原值 `x` 与 `y = EncodeCorrelationID(x)` 永不碰撞），覆盖 `ClaudeTrack.{APIRequests,APIRequestOrder,Messages,MessageOrder,Aliases(k+v),Key}` 与 `Codex.{SeenResponseIDs,SessionMetaID,CurrentTurnID}`；旧 Cursor 加载仅在 `CorrelationEncodingVersion < 1` 时迁移一次并置为 `1`，已编码版本不再二次哈希；④ **模型/提供方/努力度/Agy 步骤与展示字段全覆脱敏（R10-01）**：新增 `layout.SanitizeModelIdentifier(raw)`（常规干净模型名原样保留供定价查找，含敏感模式转确定性不碰撞 `redacted-model-<12hex>` / `redacted-provider-<12hex>` 防两敏感模型合并 `ModelUsage`，并在脱敏前保留 `SawBYOM` 判定），同步覆盖 `LatestModel`、`LatestEffortModel`、`LatestEffort`（非白名单敏感努力度走 `RedactSensitive`）、`ModelUsage` 键、`AgyStepResponses[].Model`、`claudeTrackedMsg.Model`、`Codex.ModelProvider`、`Codex.CurrentModel` 及 `ActiveTools`/`RecentCompleted`/`AgentRoles`/`AgentItems`/`TodoItems`/`MCPUsedServers`（并同步扩展至 `SessionSnapshot` 与 `Inspect` DTO 的 `Model.*`/`ModelUsage` 键），上述全部字段与 `CorrelationEncodingVersion < 1` 统一驱动 `NeedsSanitizeRewrite`；⑤ 通过 `port.LockedCacheStore`（`WithEntryLock(bucket, key, fn func(locked port.CacheStore) error)`，严格锁序 **`L2 共享租约 → 同键条带互斥锁 → 条目 `.lock` 文件锁`**，受限句柄直接原子写当前条目且 `maybePruneLocked()` 移出条目临界区，`pruneOlderThanLocked` 删除 transcript 文件前加同一物理条目锁并重检身份与过期时间）保护所有写入与清理；Inspect 只读与未提交 `PrepareRender` 零写盘且不发布 SWR 新鲜缓存，延迟提交 `PrepareRender` 的增量/全量/零增量清洗均经 `port.ConditionalStagingCacheStore`（保留读己之写语义）将复验与落盘延后至 `Commit` 并在 `WithEntryLock` 内执行；若变更用量的暂存 Cursor 提交因冲突（`port.ErrStagedCommitConflict`）、锁超时、写盘 I/O 失败或前序条目报错未能达到明确 `committed` 状态，一律跳过依赖该 Cursor 的计费提交。
    - **Pi 宿主直报模型/用量全边界脱敏、宿主权威数量优先级与末端边界（R11-01）**：`adapters/pi/state.ts` 缺失 `toolCallId` 生成不透明 `pi-call-<seq>-<ts>` 并脱敏外部 ID（私有内存字段做起止配对不外发），同时以与 Go 同格式 `sanitizeModelIdentifier` 脱敏 `model.{id,displayName,provider}`、`thinkingLevel` 与 `serializeModelUsage()` 全部模型键；`host/pi/normalizer.go`、`RenderService` 归一化后边界、`CostResolver.extractCanonicalModelUsage()`（含 `ModelUsage` 与无 map 时的 `Model.ID`/`DisplayName` 回退，确保写入 `CostState.LockedUsage`、Outbox、活跃及归档账本的模型键全零明文）、`renderModel`、`activity_merge.go`、`session_snapshot.go`（覆盖全部 `ModelInfo` 含 **`Model.Thinking`** 与 `ModelUsage` 键）、`inspect_redact.go` 均同步执行模型/工具 ID 脱敏（保留常规模型定价与不同敏感模型键独立性）。在 `mergeCollectorResult` 中，若宿主（如旧版仅计数 Pi 载荷）已上报权威 `ServerCount > 0` 且未提供 `ConfiguredServers`、且 `.mcp.json` 名称数少于宿主 `ServerCount`，则保留宿主权威数量兜底（不以不完整的 `.mcp.json` 子集覆盖 `mcp:3`）。
  - **Pi 有界错态保留与切会话隔离**：`adapters/pi/state.ts` 独立维护有界 16 项 `mcpUsedServers` 与 `mcpServerNames`（单名 `<=64` UTF-8 字节、过滤 `agent-hud`），对最近 60s（Go `activityRetentionSec` 允许上限）内的 MCP 报错独立有界保留（不受 20 条普通工具历史淘汰影响）；`toPayload` 6 条 `tools[]` 裁剪采用确定性饱和优先级：**有近期 MCP 报错时固定为最新 MCP 报错预留至多 2 槽**（即使 6 条 `running` 占满也不挤出最新 MCP 报错），其余槽按 `running` → 其余 `completed` 填充，最终由 Go `renderMCP` 按生效 `effProfile.Behavior.ActivityRetentionSec`（`0..60s`）权威判定过期（无需 Pi 同步读取 Go 配置）；`resetForSession()` 在 `hydrateFromContext` 之前先全清 `mcpUsedServers`/`mcpServerNames`/`mcpServerCount = 0`（空列表/有效列表/抛错三态均零旧会话残留）；Pi 补齐 `agy-<12hex>` 脱敏规则。`mergeCollectorResult` 合并 MCP 名称（Pi 宿主 `ConfiguredServers` 优先于 `.mcp.json`，`UsedServers` 去重截断至 16）。
- **优先级感知垂直预算（冻结 4/5 行角色 + 精确真值表 + Pi 行角色元数据）**：
  - `layout.RowNode` 记录明确语义角色 `Role`：`identity`（Row 1）、`metrics`（上下文/主度量行）、`primary_quota`（独立承载主配额且不含 `context` 的行，如 Agy 窄屏 Row 3 `cache·tokShort | Gemini`）、`secondary_quota`（承载 `quota:secondary` 的行，如 Agy 窄屏 Row 4 `tools | 3P` 与宽屏双族 Row 3）、`activity`（纯活动行，无配额/上下文/底行）、`bottom`（含 `mcp`/`sandbox`/`speed` 的核心底行）。
  - `ApplyVerticalBudget` 维持 `ADR-0011` `hudCapacity = max(0, targetMax - extRows)` 总高不变式（浏览器原型 HTML 演示中 Notice 简单追加在 5 行下方，真实 Go 渲染按本节垂直预算裁剪以守住高度与零跳动契约）：抽出纯裁剪函数 `applyVerticalBudgetWithCapacity(ir, hudCapacity)`，先剥离 `PaddingTop` 与 `RowGap`，再按 Notice 占行得出有效正文行预算 `bodyCap`（`hudCapacity==0 -> 0`；`hudCapacity==1 -> 1` 且丢 Notice 保 Row 1；`hudCapacity>=2 && hasNotice -> hudCapacity-1`；`hudCapacity>=2 && !hasNotice -> hudCapacity`），当 `len(bodyRows) > bodyCap` 时严格按 **`activity` → `secondary_quota` → `primary_quota` → `bottom` → `metrics`** 语义顺序逐行淘汰（`identity` Row 1 最后保留）。
  - **精确真值表（覆盖 4 行宽屏与 5 行 Agy 窄屏 `[R1:identity, R2:metrics, R3:primary_quota, R4:secondary_quota, R5:bottom]`）**：
    - `hudCapacity = 0` → 空帧；`hudCapacity = 1` → 仅 `R1`；
    - 无 Notice：`hudCapacity = 2`（`bodyCap=2`）→ `[R1, R2(metrics)]`；`hudCapacity = 3`（`bodyCap=3`）→ 4 行删 R3、5 行删 R4+R3，均得 **`[R1, R2(metrics), bottom]`**（底行存活）；`hudCapacity = 4`（`bodyCap=4`）→ 4 行全留，5 行删 `R4(secondary_quota)` 得 **`[R1, R2, R3(Gemini), R5(bottom)]`**；`hudCapacity >= 5` → 全留；
    - 含 Notice：`hudCapacity = 2`（`bodyCap=1`）→ `[R1, Notice]`；`hudCapacity = 3`（`bodyCap=2`）→ `[R1, R2(metrics), Notice]`；`hudCapacity = 4`（`bodyCap=3`）→ **`[R1, R2(metrics), bottom, Notice]`**（底行与 Notice 均存活）；`hudCapacity = 5`（`bodyCap=4`）→ 4 行全留 + Notice，5 行删 `R4(secondary_quota)` 得 **`[R1, R2, R3(Gemini), R5(bottom), Notice]`**。
  - 将可选每行角色数组 `HudLineRoles []string`（JSON `hudLineRoles,omitempty`）贯通 `RenderResult`/`PreparedRender`、`daemon/protocol.go`、`daemon/server.go`、`adapters/pi/client.ts` 与 `adapters/pi/extension.ts`，使 Pi 同步失配缓存限高执行与 Go 完全一致的语义淘汰（对接旧 Daemon 无该字段时保留兼容降级）。
- **ADR 判断**：所有变更均在 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md) 与 [ADR-0010](../../adr/0010-async-background-sync-tiered-pricing-and-reversible-ledger.md) 既有架构红线内增量演进、可逆配置化，不新增 ADR。

## ADDED Requirements

### Requirement: 独立窄屏预设布局、显式行来源追踪与自适应默认边距

4 套内置预设（`full`、`compact`、`minimal`、`zen`）SHALL 各自定义独立的宽屏（`HostWidth >= 110`）、窄屏（`76 <= HostWidth < 110`）与极窄（`HostWidth < 76`）排布；窄屏且未显式设 `paddingLeft`/`paddingRight`（且 `horizontalPadding == 0`）时默认左右外边距 SHALL 为 `1/1`（宽屏 `2/2`），未显式设 `layout.minGap` 时窄屏默认最小间隔 SHALL 为 `2`（宽屏 `4`）；仅显式设 `layout.rows` 的旧配置在窄屏下 SHALL 继承用户宽屏行并应用 `hideSegments`，不得被内置 `Narrow.Rows` 覆盖；已解析 `Profile` 经 `config preview` 二次合并时 SHALL 保持显式来源标记不被误污染，`--preset` 与 `hostOverrides.<host>.preset` 切换预设时 SHALL 同步切换宽/窄行并重置显式标记。

#### Scenario: 80 列与 Claude 76 列窄屏切换独立多行布局且按原型逐预设逐状态保必保核心

- **GIVEN** 4 套内置预设（`full`/`compact`/`minimal`/`zen`）× 四宿主订阅与 3P API 状态（含 Agy 4 桶订阅、Claude 3P API、Pi、Codex `>=0.174.0`）且 `HostWidth == 80`（另含 Claude `COLUMNS=80 -> HostWidth=76` 标准样例）
- **WHEN** `Builder.Build` 渲染 `LayoutIR` 并经 ANSI / `UiTree` 输出
- **THEN** 启用 `Narrow.Rows`（默认边距 `1/1`、默认窄屏 `MinGap=2`），严格按 `final-hud-v8/index.html` 逐预设逐状态真值表保留必保核心（`full` 含模型/effort、标准样例路径/Git `[+2 !3 ↑1]` 在 76 列不压缩、`context 420k/1M`、配额含倒计时或 3P Token 明细、`mcp`、`[sandbox]` 与 `speed` 含 `avg`；`compact` 双族保 `cache·speedShort`/`quota:primary` 与 `活动或mcp`/`quota:secondary`，单族保 `quota:primary | speedShort`，无配额运行中保 `cache·tokShort | sandbox+speed`；`minimal` 窄屏仅保 Row 1 `[status, model | ctx]` + Row 2 `[path, git | quota:primary 去倒计时 或 cost/duration]`，不含 `speed`/`tokens`；`zen` 仅保模型与 `context`），每行可见宽 `<= HostWidth`、零折行、零悬空分隔符

#### Scenario: 旧配置仅设 layout.rows、config preview 二次合并与 hostOverrides 切预设兼容

- **GIVEN** ① 真实 JSONC 仅设置 `layout.rows: [["model","context","custom:project"]]`（配套提供 `state.Custom["project"] = "core"`）；② 全局 `full` 叠加 `hostOverrides.pi.preset: "zen"`；③ 显式设置 `layout.paddingLeft: 3, layout.paddingRight: 3`；④ 内置 `full` 经 `ConfigService.PreviewDraft` 二次合并至 `PreviewService` 与 `--preset zen` 覆盖
- **WHEN** 分别在 `120` 列与 `80` 列下加载配置并构建 `LayoutIR`
- **THEN** ① 80 列仍保留用户自定义行并实际渲染 `custom:project`；② Pi 宽/窄屏均采用 `zen` 排布；③ 80 列遵循显式边距 `3/3`（经确定性收缩守卫）而非 `1/1`；④ `PreviewDraft` 不将内置预设误标为显式行（无配额 Token 升位正常生效），`--preset zen` 重置旧显式标记

#### Scenario: 极窄 60..75 列与 1..45 列渐进降级零超宽零悬空

- **GIVEN** 默认 `full`/`compact` 预设在 `HostWidth` 为 `1, 2, 4, 8, 12, 16, 19, 20, 21, 22, 23, 24, 45, 60, 64, 75, 76, 80, 109, 110, 120`（中/英文、运行中/待确认）
- **WHEN** 构建 `LayoutIR` 并测宽（以 Go `uniseg` 为准，`⚡` 计 2 列）
- **THEN** `<76` 列启用极窄紧凑档（短路径/Git/无柱配额/`⚡ N/s`），全宽矩阵每行严格 `<= HostWidth`、零折行、无悬空分隔符或空段

### Requirement: 计费默认关闭开关（`cost.enabled`）与暂停恢复因果契约

`cost.enabled` SHALL 默认为 `false`（CLI `config set`/`unset` 与原生 `--patch-json`/`--patch-stdin` 布尔类型均支持）；为 `false` 时，状态栏 SHALL 不产出 `cost` 段、`RenderService` SHALL 跳过按需计费采集（`needsTranscriptForCost`）与 `CostState`/`daily-cost-v2.json` 读写并清理 `state.Cost`（含无 resolver 路径与快照）、`InspectService` 跳过 `BoundChannelHost` 与账本读取并在 `InspectReport` 暴露 `CostEnabled: false`（TUI/`--plain` 显式展示未开启计费而非 `$0.00`，并清掉历史快照旧 `state.Cost`），但解耦上下文窗口解析（`ResolveContextWindow` 含目录与覆写）SHALL 继续正常运行；`daemon/server.go` `hello` 不直接读 `CostState`，Pi 修订恢复延迟至首次完整作用域 `render`，显式设为 `true` 后严格保持 **Rule 3 优先于 Rule 4** 并以有界单次重同步恢复四宿主计费与因果账本。

#### Scenario: 默认配置下四宿主隐藏费用、零账本读写且三类上下文窗口夹具与 Inspect 显式关态成立

- **GIVEN** 默认配置（未设 `cost.enabled`）并拆分三类夹具：① 带 resolver + 目录模型 `gemini-4-neon (ContextWindow: 1_048_576)`；② 带 resolver + 显式 `pricing.overrides` 窗口覆写；③ 无 resolver（`s.costResolver == nil`）且宿主直报 `total_cost_usd`（含 Git `Stashed: 2` 输出 `$2`）；以及计数型 `CostStateStore`（`Load`/`Save`/`AppendOutbox`/`AckOutbox`/`Prune`）与 `LedgerStore`/`VersionedLedgerStore`+previewer（`RecordAndSummarize`/`Flush`/`Summarize`/`ApplyOutboxBatch`/`RecordSessionCost`/`PreviewSessionCost`/`FlushWithContext`/`PreviewOutboxBatch`/`PreviewSummary`）和含历史费用/无历史快照两类 Inspect 夹具（附 `cost.enabled=true` 正对照验证 Spy 可捕获调用）
- **WHEN** 执行 `RenderService.Render`、`CostResolver.EvaluateReadOnlyWithPolicy` 与 `InspectService.Inspect`
- **THEN** 渲染 IR 不含 `ID=="cost"` 段（Git `$2` 正常保留）、全部 Store 计费读写计数为 `0`、`ShouldCommit == false`、`daily-cost-v2.json` 未创建、`SessionSnapshot.State.Cost == nil`；①/② 分别解析出目录与覆写窗口，③ 安全清理宿主直报费用；Inspect 在完成可信 host/CWD 校验后跳过计费读盘，返回 `CostEnabled == false`、`State.Cost == nil` 且 TUI/`--plain` 展示未开启计费而非 `$0.00`

#### Scenario: CLI/Patch 开关切换与 Pi 跨作用域、提交失败及权威重同步恢复

- **GIVEN** 真实 JSONC 经 `agent-hud config set cost.enabled=true`、`config apply --patch-json '{"set":{"cost.enabled":true}}'`、`--patch-stdin`、`--dry-run`、`hostOverrides.pi.cost.enabled=false`、`unset` 往返；以及真实 Pi Daemon IPC 场景（全局开+项目关相反配置、已连接 socket 跨会话 `prewarm`、关闭期间 Pi 重启、同分支前进、真实分叉、真实祖先回退、同修订异叶、客户端修订领先磁盘、提交失败、锚定会话缺失 `BranchProof` 与未确认 Outbox）
- **WHEN** 执行配置命令与四宿主渲染（宽 120 / 窄 80，覆盖 `$`/`¥`/`both`）
- **THEN** 开启时四宿主 Row 1 右展示精确/估算费用（宽 `$0.48 · 今日 $3.20` / `~$0.26 · 今日 $1.84`，窄 `$0.48/$3.20`）；`cost.enabled=maybe` 报错；`false` 不被 `isEmptyProfile`/`cleanupHostOverride` 误删；Pi `hello` 零 `CostState` 读盘、`prewarm` 无运行时异常、提交失败不返回未持久化修订、缺证明 fail-closed 走 Rule 3，权威重同步（`authoritative=true`）正确覆盖同修订异叶与客户端领先并仅重同步 1 次，同分支走 Rule 2、真分叉走 Rule 4、祖先回退仍被 Rule 3 拦截零循环、未确认 Outbox 幂等回放

### Requirement: 独立 `sandbox` 段位于底行 `speed` 之前并兼容旧 `environment` 与 `hideSegments`

系统 SHALL 提供独立段 `sandbox`，在内置 `full` 预设（宽/窄）底行右侧置于 `speed` 之前（`["sandbox", "speed"]`），渲染 `沙箱 ON`（绿粗）或 `沙箱 OFF`（琥珀粗）；当生效布局（过滤 `hideSegments` 之前）已声明 `sandbox` 或用户显式隐藏了 `sandbox` 时，`environment` SHALL 仅渲染 `rules`/`hooks`；老自定义布局仅含 `environment` 且未声明/隐藏 `sandbox` 时 SHALL 向后兼容连带输出沙箱；`hideSegments: ["quota"]` SHALL 同时隐藏 `quota:primary` 与 `quota:secondary`。

#### Scenario: Agy 与 Codex 底行右展示沙箱于速率前，隐藏与老配置兼容无回弹

- **GIVEN** ① 默认 `full` 下 Agy（`SandboxOn=true`）、Codex（`SandboxOn=false`）、Claude（`SandboxKnown=false`）；② 自定义行含 `environment` + `sandbox` 且窄屏 `hideSegments: ["sandbox"]`；③ 老配置仅含 `environment` 不含 `sandbox`；④ 老配置 `hideSegments: ["quota"]`
- **WHEN** 在 `120` 列与 `80` 列下渲染
- **THEN** ① Agy 底行右 `沙箱 ON  ⚡ 92 tok/s · avg 78`、Codex `沙箱 OFF  ⚡ 84 tok/s · avg 71`、Claude `⚡ 68 tok/s · avg 54`，底行左不重复；② 窄屏沙箱保持隐藏不被 `environment` 复活；③ 老配置 `environment` 仍输出 `沙箱 ON`；④ `quota:primary` 与 `quota:secondary` 均被隐藏

### Requirement: Agy 多族配额双行共享降级右对齐与行末零尾空（`quota:primary` / `quota:secondary`）

系统 SHALL 支持 `quota:primary` 与 `quota:secondary` 两个配额槽位并与 `quota` 共享同一 `"quota"` 采集能力（确保配额快照 `LoadFresh`/仲裁回填与 Agy `!SawBYOM` 门控正常触发，且 L5a/L5b/L5c 均按配额能力识别）：多族配额（如 Agy `Gemini` 与 `3P`）拆至两行右侧（宽屏 Row 2/3 右、窄屏 Row 3/4 右），作为共享降级单元在对齐二次渲染后重新测宽并在有限步数（`<=3`）内收敛；按窗口语义（`5h`/`7d`）用 `uniseg` 最终宽跨行对齐，非末项倒计时右补、末项左补且布局 SHALL 绝不生成行末尾随空白（一族缺末桶如仅 `5h` vs `5h+7d` 时，不伪造尾随空格占位，缺失末桶之族按共享降级格式右缘自然贴齐）；`host/agy/normalizer.go` 与 `layout/segments.go` 均 SHALL 使用精确窗口标识匹配（避免 `strings.Contains` 子串误将 `gemini-15h`/`3p-25h`/`gemini-17d` 归一化为标准 `5h`/`7d`），完整保留 Pi `req`/`tok`/`limit` 与 Codex/Agy 非标准窗口标签与数值；使用专用 `formatQuotaReset` 保留 `2d4h`；单族配额仅落 `quota:primary`；旧单槽 `quota` 向后兼容。

#### Scenario: Agy 4 桶配额跨行共享降级收敛、缺桶与非标准窗口端到端保真及无内联配额回填快照

- **GIVEN** ① Agy 4 桶含不等宽倒计时（`1h47m`/`4d` vs `3h15m`/`2d4h`）、左侧严重不对称（Row 3 长工具名触降级，含二次对齐后触发收敛重测）、缺 reset、缺末桶（仅 `5h` vs `5h+7d`）、`LeftText`、真实 Agy stdin 混合窗口（`gemini-5h` + `gemini-15h` + `3p-25h` + `gemini-17d` 经 Normalizer → 仲裁 → IR）、Pi `req`/`tok`/`limit` 与 Codex 非标准窗口、`compact` 窄屏同行 `quota:primary` + `speed`（命中 L5b）；② Agy stdin 无内联配额但带有效订阅信号（如 `plan_tier:"PRO"`）与有效订阅快照（及 BYOM 切换不借用旧快照对照，另含全隐藏且无内联配额时零 `LoadArbitratedState`/`LoadFresh` 对照）
- **WHEN** 在 `120` 列与 `80` 列经 ANSI 和 Codex `UiTree`（`>=0.174.0`）渲染
- **THEN** ① 宽屏 `Gemini` 在 Row 2 右、`3P` 在 Row 3 右，窄屏 `Gemini` 在 Row 3 右、`3P` 在 Row 4 右，两行共享一致降级格式、有限收敛不超宽、垂直齐平且布局无行末尾随空格（缺末桶之族右缘齐平零尾空），`2d4h` 不退化为 `2d`，`gemini-15h`/`3p-25h`/`gemini-17d` 及 Pi/Codex 非标准窗口标签经 Normalizer→仲裁→IR 完整保留不被合并丢失，L5b 在 `compact` 窄屏保护 `speed`；单族无活动 Codex 宽屏 3 行、窄屏 4 行；② 订阅态成功回填快照不误切 3P API 布局，BYOM 态不借用/不写入/不同步订阅快照，全隐藏无内联配额时零配额存储读盘

### Requirement: 具名 MCP 服务器状态全链路采集、动态过期、防 ID 旁路（含 Hook/旧缓存）与双层脱敏

`mcp` 段 SHALL 按「报错（保留窗内动态派生）> 正在调用（运行中动态派生）> 本会话已用（有界 16 项最近优先）> 已配置（`.mcp.json` / Pi `getMcpServers()` 过滤 `agent-hud`，Pi 优先；若旧版仅计数 Pi 上报权威 `ServerCount` 且大于 `.mcp.json` 数量则保留宿主权威数量兜底）> 数量兜底」优先级展示脱敏后的具体 MCP 服务器名（宽最多 2 个 `+N` / 窄最多 1 个 `+N`，单名上限 16/12 列）；`hook_service.go`、`hook_store.go`（`Apply`/`LoadFresh`/`CommitMatchedInvocations` 覆盖 `ToolID`、`AgentID`/`ActiveAgents[].ID` 与旧 sidecar 脱敏）、`transcript/{cursor,claude_speed,codex_speed,collector}.go`（版本化 `CorrelationEncodingVersion=1` 无形状跳过 `EncodeCorrelationID` + 独立 `__hud_anon:<seq>`/`k-<12hex>` 匿名关联 + Codex `TurnOpenTools` 共享脱敏 + `SanitizeModelIdentifier`/`LatestModel`/`LatestEffortModel`/`LatestEffort`/`ModelUsage` 键/`AgyStepResponses[].Model`/`claudeTrackedMsg.Model`/`Codex.{ModelProvider,CurrentModel}` 全字段脱敏与旧 Cursor 清洗，且全路径写入与 `FileCache` Prune 清理共用 `L2 → 条带锁 → 条目 .lock` 严格锁序保护，Inspect 只读与未提交 `PrepareRender` 零写盘且不污染 SWR 新鲜缓存）、`adapters/pi/state.ts` + `host/pi/normalizer.go` + `cost_resolver.go` + `renderModel`（宿主直报 `Model.*` 含 `Thinking` 与 `ModelUsage` 键全链路脱敏，确保 `CostState`/`Outbox`/活跃与归档账本及 HUD 全零明文）、`mergeCollectorResult`、`activity_merge`、SWR 缓存、`SessionSnapshot`（含 `Model.{ID,DisplayName,Provider,Effort,Thinking,RouteTag}` 与 `ModelUsage` 键）、`Inspect` DTO 与 Pi IPC SHALL 执行深拷贝与完整脱敏（含下划线内嵌密钥如 `mcp__sk-ant-dummy123456__find`、`agy-<12hex>` 及不透明/脱敏 `ToolChip.ID`、`ActiveTools`/`ActiveAgents`/`Tombstones`/`AgentIDIndex`/`Codex.TurnOpenTools`/`ClaudeTrack.*`/`ModelUsage`/`LockedUsage` 键、`SeenCompletedIDs`/`Codex.SeenResponseIDs`）；Pi 对 60s 内 MCP 报错独立有界保活并在 6 条 `tools[]` IPC 切片满载时（含 6 条 `running`）预留至多 2 槽给最新 MCP 报错，由 Go 端按生效 `activityRetentionSec`（`0..60s`）权威判定过期，且 `resetForSession()` 清空旧会话 MCP 数据。

#### Scenario: 按运行时优先级显示具名 MCP、跨越保留窗恢复、全持久化边界零泄露且 Pi 满载不丢错态

- **GIVEN** ① 真实 `RenderService` 经 `.mcp.json` + Transcript + Hook + `mergeCollectorResult` 覆盖 5 态（报错/运行中/已用/已配置/仅计数）；② MCP 报错跨越 `activityRetentionSec` `0/5/60s` 边界；③ Pi 执行 `mcp__codegraph__find` 失败后经历 6 次 `read`、6 条并发 `running` 工具、>20 条普通完成历史及多 MCP 报错，随后 `resetForSession()` 分别面对新宿主返回空列表、新有效列表、读取抛错三种情况；④ 缺失 `toolCallId`（含同名重复/并发匿名调用、无名结束事件）、含邮箱（`mcp__dev@example.com__find`）、下划线内嵌密钥（`mcp__sk-ant-dummy123456__find`）、`agy-0123456789ab` 的敏感工具调用、预置旧 Cursor/Hook sidecar 脏缓存、Hook 乱序事件与并发 SWR 请求
- **WHEN** 经 Hook 写盘、Transcript Cursor 落盘、渲染、`SessionSnapshot` 持久化、`InspectService` 与 Pi `toPayload` 执行
- **THEN** ① 依次输出 `⚠ mcp:blender err`、`▸ mcp:codegraph`、宽 `mcp:context7, blender` / 窄 `mcp:context7 +1`、宽 `mcp:blender, context7 +1` / 窄 `mcp:blender +2`、`mcp:2`；② 按 `0/5/60s` 边界准确亮红与恢复并归零过期时间；③ Pi 在 6 次 `read`/6 条 `running`/>20 条历史下仍保活未过期 MCP 错态与已用名，切会话三态均零旧会话残留；④ Hook sidecar、旧/新 Cursor、Snapshot、Pi IPC JSON、Inspect DTO 与终端输出全字节零明文（含 `id` 与 map key），匿名起止关联无错关、Hook 乱序防复活与并发副本隔离均通过

### Requirement: 第三方 API / 无配额模式自适应右侧 Token 明细

在使用内置预设（用户未显式覆盖对应宽/窄行）且当前会话无有效配额（如第三方 API / BYOM）时，`full` 宽屏 Row 2 右侧 SHALL 自动展示完整 `tokens` 明细（总计与 `(in↑ out↓)`），`full` 窄屏与 `compact`/`minimal` 亦按 `final-hud-v8` 无配额排布渲染；若用户显式设置了 `layout.rows`（即使内容恰好与预设一致），SHALL 严格按用户配置不自动改写。

#### Scenario: Claude 3P API 与 Agy BYOM 自动填充 Row 2 右侧 Token 明细且尊重显式行

- **GIVEN** ① 默认 `full` 预设、无配额、`Tokens = {Total: 142500, Input: 118000, Output: 24500}`；② 真实 JSONC 显式写明与默认 `full` 相同的 `layout.rows`
- **WHEN** 在 `120` 列与 `80` 列下渲染
- **THEN** ① 宽屏 Row 2 左为 `ctx ...  缓存 88%`、右为 `142.5k (118k↑ 24.5k↓)`，窄屏 Row 3 左 `缓存 88%`、右 `142.5k (118k↑ 24.5k↓)`；② 显式用户行不被自动改写

## MODIFIED Requirements

### Requirement: 默认视觉材质、组内分隔符、路径与 4 预设骨架（升级至 `final-hud-v8` 材质 3）

默认度量与样式 SHALL 更新为：进度条 `barWidth=8` / `narrowBarWidth=5`（`quota` 宽 5 / 窄 4 格，Agy 4 桶窄屏纯百分比 + 倒计时），`context` 分数与 `quota` 倒计时去括号，`cache` 默认 `barStyle="none"` 纯百分比；默认主分隔符为双空格 `"  "`（ASCII 保持 `" | "`，显式 `theme.separator` 优先；ANSI 与 Codex `UiTree` 空主题回退一致为 `"  "`；Codex 同侧段间 `row` 自动转 `row(gap: 2)` 零分隔节点）；同行紧凑组（`tools`/`agents`/`tasks`、`mcp`/`environment`、Agy 窄屏 `mcp`/`agents`/`tasks`、窄屏 `cache`/`tokens`、`compact` 的 `cache`/`speed`）使用单一权威 `InterSegmentSeparator` 输出 `" · "`（ASCII `" . "`），截断保留 `CompactGroup`，`flow` 模式左右边界始终用主分隔符；Codex `uitree/limits.go` 全部超限路径（`pruneExcessNodes`、`capLeafBytes`、`dropLastLeafOrRow`、`applyWidthAwareEllipsis`）SHALL 统一依据非序列化内部 `prunePriority` 先裁活动/次要节点以保护底行 `mcp`/`sandbox`/`speed` 与完整速率数值；默认 `layout.path.style="full"`, `maxLength=32`（窄屏上限 `24`）置于 `full` 宽屏 Row 1；`full` 默认移除 `session` 标题（模块保留）。

#### Scenario: 默认样式、组内淡点、显式覆盖与 Codex 全硬上限底行保护在双发射器一致生效

- **GIVEN** 默认配置、显式 `theme.separator: " │ "` + `layout.path.style: "fish"` 配置，以及 `--icons ascii` 叠加显式分隔符配置；覆盖 Codex `0.174.0` 与旧版 `<0.174.0` 及四类真实包含底行 `mcp`/`sandbox`/`speed` 的超限夹具（255/256/257 节点、节点未超限但叶文本 `>16 KiB`、JSON 字节超限、底行恰好占满可用宽度）
- **WHEN** 经 ANSI 与 Codex `UiTree` 发射器渲染 `120` 列与 `80` 列
- **THEN** 默认配置主段使用 `"  "`（Codex 同侧段间 `row(gap: 2)` 无多余分隔节点）、紧凑组输出 `" · "` 且首/中段隐藏无悬空点、8 格 `context` 条、无柱 `缓存 88%`、Row 1 完整路径且不含 `session`；Codex `>=0.174.0` 在四类超限触发 `uitree/limits.go` 裁剪后均优先裁低优先级活动节点并完整保留底行 `mcp`/`sandbox`/`speed` 及速率数值不被省略号截断（零孤立分隔符、四项硬上限全通过且零非协议 JSON 属性），旧版按 `ADR-0005` 走 `row(wrap)`；自定义分隔符与路径风格严格优先不被 `--icons ascii` 覆写

### Requirement: 优先级感知垂直预算与 Pi 行角色同步（保护核心底行不因 Notice 或 Pi ExtensionStatus 被首删）

`ApplyVerticalBudget` 在维持 `ADR-0011` `hudCapacity = max(0, targetMax - extRows)` 总高上限的前提下，通过纯函数 `applyVerticalBudgetWithCapacity(ir, hudCapacity)` 剥离 `PaddingTop`/`RowGap` 并按 Notice 占行算出有效正文行预算 `bodyCap` 后，SHALL 严格按语义角色顺序淘汰正文行（`activity` → `secondary_quota` → `primary_quota` → `bottom` → `metrics`，`identity` Row 1 最后保留，冻结 Agy 5 行窄屏 R1=`identity`/R2=`metrics`/R3=`primary_quota`/R4=`secondary_quota`/R5=`bottom`）；可选 `HudLineRoles []string` SHALL 贯通 `RenderResult`/`Daemon`/`client.ts`/`extension.ts` 使 Pi 同步失配缓存限高执行完全一致的语义淘汰（对接旧 Daemon 时优雅兼容降级）。

#### Scenario: 4 行宽屏与 5 行 Agy 窄屏叠加 Notice 或 Pi ExtensionStatus 按精确真值表保护底行

- **GIVEN** `full` 预设（宽 4 行 / Agy 窄 5 行），分别通过 `applyVerticalBudgetWithCapacity` 覆盖 `hudCapacity = 0..5` × `{无, 含 Notice}` 完整真值表、通过公开 `ApplyVerticalBudget` 覆盖真实可达高度/Notice/ExtStatus 组合，以及 Pi 真实协议 `hudLineRoles` 透传与旧 Daemon 无该字段兼容路径
- **WHEN** 执行垂直预算裁剪与 Pi 扩展 `capCachedLinesForSync`
- **THEN** 总高严格不超过目标上限；按真值表：① `hudCapacity==0` 空帧、`hudCapacity==1` 仅 R1；② `bodyCap==2` 保留 `[R1, R2(metrics)]`（有 Notice 再保 Notice）；③ `bodyCap==3`（无 Notice `hudCapacity==3` / 含 Notice `hudCapacity==4`）4 行删活动、5 行删 R4+R3 均保留 `[R1, R2, bottom]`（+ Notice）；④ `bodyCap==4` 5 行 Agy 窄屏删 `R4(secondary_quota)` 保留 `[R1, R2, R3(Gemini), R5(bottom)]`（+ Notice）；Pi 同步缓存与 Go 输出行序 100% 一致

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
