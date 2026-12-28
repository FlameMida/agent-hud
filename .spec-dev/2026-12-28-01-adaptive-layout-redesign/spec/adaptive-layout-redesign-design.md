# 自适应宽/窄双布局与四端统一视觉重设计（adaptive-layout-redesign）设计

## 目标与成功标准

> 原始需求：重新设计一下布局，现在太拥挤、太丑（需要考虑4个agent各自的特性和实际的情况与接入第三方api时的情况），窄屏和宽屏情况需要有2套不同的布局以避免窄屏情况下超宽导致部分内容缺失

以 `final-hud-v8` 为界面定稿，重设计 `agent-hud` 的默认视觉语言、宽/窄双套内置预设与四宿主（Claude Code、Antigravity CLI `agy`、Pi、Codex CLI）在官方订阅与第三方 API/BYOM 下的统一自适应布局，解决现有界面拥挤、窄屏丢核心信息、Agy 4 桶配额失衡及四端格式不统一问题。

**成功标准**：
1. 宽屏（`>=110` 列）与窄屏（`<110` 列，含 80 列）在 4 套内置预设下使用独立 `Rows` / `Narrow.Rows`，四宿主 × 官方订阅/第三方 API × 中/英文均在 120 列与 80 列下 0 超宽、0 折行、0 核心信息缺失，且空行自动折叠。
2. 材质 3 默认视觉落地：精修实心条 `█░`（`context` 宽 8 / 窄 5 格，`quota` 宽 5 / 窄 4 格，`cache` 默认无柱纯百分比）、默认主分隔符 `"  "`（ASCII 保持 `" | "`，显式 `theme.separator` 优先）、组内淡点 `" · "`、完整路径上移至 Row 1（默认 `style="full"`, `maxLength=32`, 窄屏上限 `24`）、默认移出 `session` 标题（模块保留）。
3. 四端四角统一且具高信噪比：Row 1 去除 `⚙ WORKING / ● READY / AUTO`，仅待确认时亮起 `⚠ 待确认 (+N)`；`cost.enabled` 默认 `false`（关闭 HUD 费用与账本写入但保留上下文窗口解析，设为 `true` 即恢复 4 层计费）；无配额/3P API 时 Row 2 右升 `tokens (↑ ↓)` 明细；Agy 4 桶拆 `quota:primary`（Row 2 右）与 `quota:secondary`（Row 3 右）跨行对齐且行末零尾空；底行左具名显示具体 MCP 服务器 + `rules/hooks`，底行右统一 `[沙箱 ON/OFF]  ⚡ N tok/s · avg M`（状态栏不显 TTFT，TTFT 完整保留在 `agent-hud -p`）。
4. 保持 `ADR-0011` 单行不折行、全域垂直预算、10 色槽、既有 `config.jsonc` 兼容（显式 `layout.rows` / `hostOverrides` / `theme.separator` / 旧单槽 `quota` 与 `environment` 均兼容）、Codex `UiTree` 256 节点约束、5 语词典键一致与 `internal/arch_test.go` 全绿。

## 非目标

- 不改动 `ADR-0011` 核心管道契约（单次宽度扣减、确定性边距收缩、5 级单行降级、全域垂直预算、10 色槽、零盘 `RenderFallback`、`CWDDigest` 脱敏）。
- 不新增第 11 个颜色槽，不改动 4 层定价公式或配额仲裁算法（仅在 `cost.enabled == false` 时门控计费输出与账本写入）。
- 不在 `agent-hud -p`（Session Inspector）中移除 TTFT 指标（TTFT 仅从状态栏移除以保持四端一致）。
- 不包含借鉴 `agy-hud` 的 Agy SQLite/Protobuf 上下文对账与四端上下文增强（已登记为后续独立子项目至 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md`）。
- 不为 Codex MCP 新增协议外属性或伪造空白外边距节点。
- **不可接受的结果（由下方 Scenario 验证）**：
  - 80 列窄屏沿用宽屏行导致丢失速度/配额/完整项目名，或任一渲染行超宽、折行、行末带尾随空格；
  - `cost.enabled` 默认为 `false` 时仍输出 `$` / `~$` 或写入成本账本，或因此破坏解耦上下文窗口解析；
  - 常规运行/空闲态仍输出 `⚙ WORKING` / `● READY`；
  - 老用户自定义 `layout.rows`（含单槽 `quota`、合并 `environment`）或显式 `theme.separator` / `paddingLeft` 被静默覆盖或出现重复沙箱；
  - `internal/domain/...` 违反 `internal/arch_test.go` 或 5 语词典键不一致。

## 关键决策

- **视觉定稿与离线归档交接（用户明确决定）**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
|---|---|---|---|---|---|
| `assets/final-hud-v8/index.html`（来源 `final-hud-v8.html` SHA-256 `8278d758d84df5c61f2462727f1028d2ea3abb20399df1213b378a8635e9a795`；归档 `index.html` SHA-256 `97a80dd37532be32c59e865c5314d802b2075ff14291c4f4a0f9dbc6323e2c70`，已停服离线验证交互通过） | 4 宿主（Agy/Claude/Pi/Codex）× 官方订阅 & 3P API × 计费关/开 × 4 预设 × 5 状态（运行/空闲/告警/待确认+MCP错/Notice）× 宽 120 / 窄 80 / 动态 60..140 列 × 6 主题 × 中/英文 | Go 1.27 六边形 + `uniseg` 终端宽度等价演示（已知偏差：浏览器字体与终端像素微差、Codex 无实时列宽按 `COLUMNS`/120 预算）；组件映射表与还原要点见 [final-hud-v8-mapping.md](assets/final-hud-v8-mapping.md) | 采纳材质 3 精修实心条、宽/窄双套预设（断点 110）、四锚点自适应、Agy 双行右齐平配额、独立 `sandbox` 于 `speed` 前、具名 MCP、静默状态（仅待确认亮起）、`cost.enabled` 默认关与无 HUD TTFT 速率；对应下方 ADDED/MODIFIED Requirements | 模型、配额、MCP 服务器名、费用、速率与工具样例均为前端静态仿真；真实数据由宿主 Normalizer、Hook/Transcript/Workspace 采集器与仲裁引擎提供 | 对话内用户审阅 `final-hud-v8` 后明确确认 `ok` |

- **配置与接口契约（用户明确决定 + 工程边界由代理补齐）**：
  - **`CostSpec.Enabled *bool`（JSON `cost.enabled`，默认 `false`）**：调用方通过 `profile.CostEnabled()` 读取（`nil` 返 `false`）；CLI `agent-hud config set cost.enabled true|false` 与 `unset cost.enabled` 走 `ValidateAndCoerceSet`（非布尔值返回校验错误）；`RenderService` 在 `!effProfile.CostEnabled()` 时仍运行上下文窗口解析（`ResolveContextWindow`）但不写入 `state.Cost` 且不提交 `CostState`/`CostLedger`；`renderCost` 在 `!rc.profile.CostEnabled()` 时返回未渲染。
  - **新增合法段 ID：`sandbox`、`quota:primary`、`quota:secondary`**（`layout.rows` / `layout.narrow.rows` / `hideSegments` 均支持，保留旧 `quota` 与 `environment` 完整兼容）：
    - 当当前生效布局任一行包含 `sandbox` 时，`renderEnvironment` 仅输出 `rules:N hooks:N`；当未包含 `sandbox`（老自定义配置）时，`renderEnvironment` 向后兼容继续包含沙箱徽章。
    - 单族配额仅落入 `quota:primary`（`quota:secondary` 返回空）；多族配额（如 Agy Gemini + 3P）按族拆分至 `quota:primary` 与 `quota:secondary`，由 `Builder` 跨行计算 `(famW, pctW, resetW)` 对齐，末项倒计时左补且行末零尾空。
  - **具名 `MCPInfo` 扩展**：`hud.MCPInfo` 新增 `ActiveServers`, `UsedServers`, `ConfiguredServers`, `ErrorServers []string`（均经 `RedactSensitive` 脱敏，Pi 侧新增 `server_names?: string[]` 可选字段并过滤自身 `agent-hud` 状态栏 MCP）；向后兼容仅传 `server_count` 的旧载荷。
  - **状态感知行解析**：仅在用户未显式覆盖 `layout.rows`（或窄屏 `layout.narrow.rows`）时，内置预设按当前状态自动适配：① 无配额（如第三方 API / BYOM）时，`full` 宽屏 Row 2 右槽展示 `tokens`（含 `(in↑ out↓)` 明细），避免右侧配额空洞；② 窄屏（`<110` 列）未显式设置 `paddingLeft`/`paddingRight`/`horizontalPadding` 时默认外边距为 `1/1`（宽屏保持 `2/2`）。
  - **ADR 判断**：所有变更均在 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md) 既有架构边界内增量演进、可逆配置化，不满足 ADR 不可逆三条件，不新增 ADR。

## ADDED Requirements

### Requirement: 独立窄屏预设布局与自适应默认边距

4 套内置预设（`full`、`compact`、`minimal`、`zen`）SHALL 在低于断点（默认 `110` 列）时切换至各自独立的 `Narrow.Rows` 多行排布；在窄屏且用户未显式配置 `paddingLeft`/`paddingRight`/`horizontalPadding` 时，默认左右外边距 SHALL 为 `1/1`（宽屏保持 `2/2`）。

#### Scenario: 80 列窄屏切换独立多行布局且零核心缺失

- **GIVEN** 使用默认 `full` 预设、四宿主任一运行中状态（含 Agy 4 桶订阅与 Claude 3P API）且终端宽度为 `80` 列
- **WHEN** `Builder.Build` 渲染 `LayoutIR`
- **THEN** 自动启用 `Narrow.Rows`（左右外边距 `1/1`、内容宽 `78` 列），行 1 含模型与时长、行 2 含路径/Git 与 `context`、配额与缓存/Token 明细及底行 `mcp` + `[sandbox] speed` 均完整保留，每行可见宽 `<= 80` 列且无折行

#### Scenario: 用户显式边距配置优先于窄屏默认 1/1

- **GIVEN** 用户在配置中显式设置 `layout.paddingLeft: 3` 与 `layout.paddingRight: 3`
- **WHEN** 在 `80` 列窄屏下构建 `LayoutIR`
- **THEN** 遵循显式边距 `3/3`（经确定性收缩守卫）而非覆盖为 `1/1`

### Requirement: 计费默认关闭开关（`cost.enabled`）

`cost.enabled` SHALL 默认为 `false`；当 `cost.enabled` 为 `false` 时，状态栏 SHALL 不渲染 `cost` 段且 `RenderService` SHALL 跳过费用结算与成本账本持久化，同时仍保留解耦上下文窗口大小解析；当显式设为 `true` 时，四宿主 SHALL 正常按 4 层定价计算并在内置预设 Row 1 右侧展示费用。

#### Scenario: 默认配置下四宿主隐藏费用且不写账本但上下文窗口正常

- **GIVEN** 默认配置（未设 `cost.enabled`）且输入为带 token 用量与模型 ID 的 Agy（`provisional` 512k 窗口）或 Claude/Codex 会话
- **WHEN** `RenderService.Render` 执行渲染
- **THEN** 输出不包含 `$` / `~$` 费用文本、不创建或写入 `CostState`/`CostLedger` 文件，且 `Context.Limit` 仍正确解析为真实模型窗口（如 `1M`）

#### Scenario: 开启 cost.enabled 后立即展示计费无需改动 layout.rows

- **GIVEN** 使用默认 `full` 预设并将 `cost.enabled` 设为 `true`，会话含有效费用或可定价 token 用量
- **WHEN** 执行渲染（宽屏 `120` 列与窄屏 `80` 列）
- **THEN** Row 1 右侧展示 `duration` 与 `cost`（宽屏含当日累计如 `$0.48 · 今日 $3.20` 或目录估算 `~$0.26 · 今日 $1.84`，窄屏为 `$0.48/$3.20`）；非法布尔值 `agent-hud config set cost.enabled maybe` 返回校验错误

### Requirement: 独立 `sandbox` 段位于底行 `speed` 之前并兼容旧 `environment`

系统 SHALL 提供独立段 `sandbox`，在内置 `full` 预设（宽屏与窄屏）底行右侧置于 `speed` 之前（`["sandbox", "speed"]`），渲染 `沙箱 ON`（绿色加粗）或 `沙箱 OFF`（琥珀色加粗）；当生效布局已包含 `sandbox` 时 `environment` SHALL 仅渲染 `rules`/`hooks`，未包含 `sandbox` 时 `environment` SHALL 保持旧行为连带输出沙箱状态。

#### Scenario: Agy 与 Codex 底行右展示沙箱于速率前，Claude 与 Pi 自动省略

- **GIVEN** 默认 `full` 预设运行中状态，Agy（`SandboxOn=true`）、Codex（`SandboxOn=false`）、Claude（`SandboxKnown=false`）
- **WHEN** 在 `120` 列与 `80` 列下渲染
- **THEN** Agy 底行右为 `沙箱 ON  ⚡ 92 tok/s · avg 78`，Codex 为 `沙箱 OFF  ⚡ 84 tok/s · avg 71`，Claude 为 `⚡ 68 tok/s · avg 54`，且四宿主底行左 `environment` 均不重复输出沙箱

#### Scenario: 老自定义 layout.rows 仅含 environment 时不丢失沙箱

- **GIVEN** 用户自定义 `layout.rows` 包含 `environment` 但不包含 `sandbox`，且 `SandboxKnown=true, SandboxOn=true`
- **WHEN** 构建 `LayoutIR`
- **THEN** `environment` 段仍输出 `沙箱 ON` 与 `rules`/`hooks`，无重复且无丢失

### Requirement: Agy 多族配额双行右对齐与行末零尾空（`quota:primary` / `quota:secondary`）

系统 SHALL 支持 `quota:primary` 与 `quota:secondary` 两个配额槽位：多族配额（如 Agy `Gemini` 与 `3P`）按族拆分至两行右侧并跨行对齐族名、百分比与倒计时列，其中非末项倒计时右补空白、末项倒计时左补空白且行末 SHALL 不存在尾随空白；单族配额仅输出于 `quota:primary`；旧单槽 `quota` SHALL 保持向后兼容。

#### Scenario: Agy 4 桶配额跨行垂直齐平且行末零尾随空格

- **GIVEN** Agy 订阅态含 `Gemini 5h 62% 1h47m / 7d 75% 4d` 与 `3P 5h 12% 3h15m / 7d 24% 5d`（或含 `2d4h` 等不等宽倒计时）
- **WHEN** 在 `120` 列与 `80` 列下通过 `ansi.Emitter` 和 `uitree.Emitter` 渲染
- **THEN** `Gemini` 位于 Row 2 右、`3P` 位于 Row 3 右，两行 `5h`/`7d` 列垂直对齐且右侧末字符紧贴右边距，每行去除 ANSI 后均无尾随空格；单族配额（Claude/Codex/Pi）的 `quota:secondary` 为空且无活动时该行自动折叠

### Requirement: 具名 MCP 服务器状态展示

`mcp` 段 SHALL 按「报错 > 正在调用 > 本会话已用 > 已配置」优先级展示脱敏后的具体 MCP 服务器名（宽屏最多 2 个加 `+N`，窄屏最多 1 个加 `+N`，单名上限 16/12 列）；仅知服务器数量且无名称时回退 `mcp:N`，数量与名称均为空时隐藏。

#### Scenario: 按运行时优先级显示具体 MCP 服务器名

- **GIVEN** 同一会话分别处于：① `blender` 报错（保留窗内）、② `codegraph` 正在运行、③ 无运行中但本会话已用 `context7` 与 `blender`、④ 空闲仅 `.mcp.json` 配置 `["blender", "context7", "github"]`、⑤ 仅宿主回报 `ServerCount=2` 无名
- **WHEN** 在 `120` 列与 `80` 列下渲染 `mcp` 段
- **THEN** 依次输出：① `⚠ mcp:blender err`（红粗）、② `▸ mcp:codegraph`（高亮粗）、③ 宽 `mcp:context7, blender` / 窄 `mcp:context7 +1`、④ 宽 `mcp:blender, context7 +1` / 窄 `mcp:blender +2`、⑤ `mcp:2`；超长或含敏感字符名称先脱敏再截断

### Requirement: 第三方 API / 无配额模式自适应右侧 Token 明细

在使用内置 `full` 预设（用户未显式覆盖 `layout.rows`）且当前会话无配额（如第三方 API / BYOM）时，宽屏 Row 2 右侧 SHALL 自动展示完整 `tokens` 明细（总计与 `(in↑ out↓)`），避免配额槽位留空；有配额时 `tokens` 精简总数位于 Row 2 左侧。

#### Scenario: Claude 3P API 与 Agy BYOM 自动填充 Row 2 右侧 Token 明细

- **GIVEN** 默认 `full` 预设、会话 `Quotas` 为空且 `Tokens = {Total: 142500, Input: 118000, Output: 24500}`
- **WHEN** 在 `120` 列下渲染
- **THEN** Row 2 左为 `ctx ...  缓存 88%`，Row 2 右为 `142.5k (118k↑ 24.5k↓)`；若用户显式自定义了 `layout.rows` 则严格按自定义排布不改写

## MODIFIED Requirements

### Requirement: 默认视觉材质、路径与 4 预设骨架（从 `final-hud-v2-r5` 升级至 `final-hud-v8` 材质 3）

默认度量与样式 SHALL 更新为：进度条 `barWidth=8` / `narrowBarWidth=5`（`quota` 宽 5 / 窄 4 格，Agy 4 桶窄屏纯百分比 + 倒计时），`cache` 默认 `barStyle="none"` 纯百分比；默认段间分隔符为双空格 `"  "`（ASCII 保持 `" | "`，显式 `theme.separator` 优先；Codex `UiTree` 沿现有 4 分类映射自动转 `row(gap: 2)` 零分隔节点）；默认 `layout.path.style="full"`, `maxLength=32`（窄屏上限 `24`）并置于 `full` 宽屏 Row 1；`full` 默认移除 `session` 标题（模块仍保留于配置与面板）。

#### Scenario: 默认样式与显式覆盖并存不冲突

- **GIVEN** 未显式设 `theme.separator`、`layout.path`、`metrics` 的默认配置，以及另行显式设 `theme.separator: " │ "`、`layout.path.style: "fish"` 的自定义配置
- **WHEN** 在 ANSI 与 Codex `UiTree` 下分别渲染 `120` 列 `full` 预设
- **THEN** 默认配置使用 `"  "`（Codex `row(gap: 2)` 无分隔节点）、8 格 `context` 实心条、无柱 `缓存 88%`、第 1 行完整路径 `~/workspace/agent-hud` 且不含 `session`；自定义配置严格保留 `" │ "` 与 `fish` 缩写路径

### Requirement: 状态段静默化（移除 `working` / `ready` / 冗余 `AUTO`，仅待确认亮起）

`renderStatus` SHALL 不再渲染 `working`、`ready`、`ActiveThinking` 与冗余 `CycleMode` 常规徽章，仅在 `State == "confirm"` 时于行首高亮渲染 `⚠ 待确认 (+N)` / `⚠ CONFIRM (+N)`（保留显式 `VimMode` 如 `[N]` 或非默认 `OutputStyle`）。

#### Scenario: 运行与空闲态状态段静默，待确认态立即亮起

- **GIVEN** 同一会话状态依次为 `working`、`ready`、`confirm (PendingCount=1)`
- **WHEN** 渲染 Row 1
- **THEN** `working` 与 `ready` 时 `status` 段不输出，行 1 以粗体模型名开头；`confirm` 时行首输出琥珀色粗体 `⚠ 待确认 (+1)`（英文 `⚠ CONFIRM (+1)`）

### Requirement: 四端状态栏速率格式统一（移除状态栏 TTFT，保留 `agent-hud -p` TTFT）

`renderSpeed` 在状态栏中 SHALL 统一输出 `⚡ <rate> · avg <avg>`（保留 `~` 估算前缀；窄屏极窄降级 `⚡ <N>/s`），不再于状态栏输出 `TTFT`；`InspectService`（`agent-hud -p`）SHALL 继续完整展示实测或估算的 `TTFT` 与来源。

#### Scenario: 四宿主状态栏速率格式一致且 Inspect 保留 TTFT

- **GIVEN** Pi（实测 `74 tok/s`, `avg 62`, `TTFT 310ms`）、Claude（估算 `68 tok/s`, `avg 54`, `TTFT ~420ms`）、Agy（实测 `92 tok/s`, `avg 78`, 无 TTFT）与 Codex（实测 `84 tok/s`, `avg 71`, 无 TTFT）
- **WHEN** 分别运行状态栏渲染与 `agent-hud -p`
- **THEN** 四端状态栏右下角均不含 `TTFT`，格式统一为 `⚡ <rate> · avg <M>`；`agent-hud -p` 仍完整输出 Pi 实测与 Claude 估算的 TTFT 字段

### Requirement: 5 语短标签、Schema、TUI 与六边形架构同步

5 语词典（`en`、`zh-CN`、`zh-TW`、`ja`、`ko`）的 HUD 紧凑标签（如 `ctx`/`5h`/`7d`）、`schemas/config.schema.json`（新增 `cost.enabled` 与新默认值）、TUI 配置工作室（增 `cost.enabled` 开关与新预设/120&80 预览）与 `PreviewService` SHALL 同步更新，且全仓单测与 `internal/arch_test.go` SHALL 100% 通过。

#### Scenario: Schema 校验、5 语键集合与架构测试全绿

- **GIVEN** 完成新默认值、新配置项与多语言更新后的代码库
- **WHEN** 运行全量 Go 测试（含 `internal/arch_test.go` 与 5 语 parity 测试）及 Pi 适配器测试
- **THEN** 所有测试通过，无新增领域层非法依赖，5 语 JSON 键集合完全一致
