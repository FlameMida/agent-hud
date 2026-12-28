# final-hud-v8 界面约定摘要、组件映射表与还原要点

## 1. 项目界面约定摘要

- **技术栈与分层**：Go 1.27（`CGO_ENABLED=0` 静态单二进制），DDD 六边形架构（`cmd -> adapter -> app -> port -> domain`，受 `internal/arch_test.go` 守卫）：`internal/domain/layout` 输出纯值对象排版树 `LayoutIR`，`internal/adapter/outbound/emitter/{ansi,uitree}` 分别发射终端 ANSI SGR/OSC-8 与 Codex MCP `UiTree` JSON；Pi 侧经薄 TypeScript 扩展（`adapters/pi/`）通过本地 Companion Daemon 消费 ANSI 行；配置工作室使用 Charm v2（`internal/adapter/inbound/tui`）。
- **设计令牌与材质 3 体系**：保留 `internal/domain/config/themes.go` 的 6 套 TrueColor 主题与 10 个语义色槽（不增第 11 槽，空轨复用 `separator`）及 `ExplicitName` + `ColorOverrideMask` 覆写标记；默认视觉更新为**材质 3（精修实心条）**：`█░` 宽 `8` / 窄 `5` 格（`quota` 宽 `5` / 窄 `4` 格，Agy 4 桶窄屏纯百分比 + 倒计时；`cache` 默认 `barStyle="none"` 纯百分比），主段间默认双空格 `"  "`（ASCII 保持 `" | "`；Codex 自动零节点映射 `row(gap: 2)`），组内淡点 `" · "`。
- **渲染档位与已知偏差**：定稿 [final-hud-v8/index.html](final-hud-v8/index.html)（来源 `final-hud-v8.html` SHA-256 `8278d758d84df5c61f2462727f1028d2ea3abb20399df1213b378a8635e9a795`；归档 `index.html` SHA-256 `97a80dd37532be32c59e865c5314d802b2075ff14291c4f4a0f9dbc6323e2c70`，已离线实测验证）为浏览器 HTML 等宽终端模拟器**等价演示**。已知偏差：
  1. **字体级像素差异**：浏览器 CSS 等宽字距与真实终端模拟器存在轻微像素级差异；页面顶部工具栏与列宽滑块仅用于演示交互。
  2. **Codex 容器列宽边界**：Codex MCP 快照当前无实时终端尺寸字段，按 `COLUMNS`/120 逻辑预算渲染；未显式设主题时继续映射 Codex 原生 `status-*` 语义色，且不输出 OSC-8 链接与背景胶囊。
  3. **模拟边界**：原型中的模型、配额、MCP 服务器名、费用、速率与工具均为前端静态样例；真实数据由四宿主 Normalizer、Hook/Transcript/Workspace 采集器与计费/配额仲裁引擎提供。

## 2. 组件映射表

| 原型区域 | 项目组件与变体 | 源码路径 | 类型 | 说明 |
|---|---|---|---|---|
| 宽/窄双套预设与自适应默认边距 | `PresetProfile`、`NarrowSpec`、`EffectivePaddingForWidth`、`EffectiveRowsForState` | `internal/domain/config/{presets,profile,themes,merge,diff,validate}.go`<br>`internal/domain/layout/builder.go` | 扩展 | 4 套内置预设补齐独立 `Narrow.Rows`，默认断点 `110` 列，窄屏未显式配边距时默认 `1/1`（宽屏 `2/2`），默认 `path.style="full"` / `maxLength=32`（窄屏上限 `24`）；无配额/第三方 API 时 `full` 宽屏 Row 2 右升 `tokens (in↑ out↓)` 明细；默认移出 `session` 标题 |
| 静默状态、默认关闭计费与独立 `sandbox` | `CostSpec.Enabled`、`renderStatus`、`renderCost`、`renderSandbox`、`renderEnvironment`、`CostResolver` | `internal/domain/config/profile.go`<br>`internal/domain/layout/segments.go`<br>`internal/app/{telemetry_eval,cost_resolver,render_service}.go` | 新增/扩展 | `renderStatus` 静默常规 `working`/`ready`/`ActiveThinking`/`CycleMode`，仅 `confirm` 亮起 `⚠ 待确认 (+N)`（保留显式 Vim/OutputStyle）；`cost.enabled` 默认 `false` 门控 HUD 费用渲染与账本持久化同时保留解耦上下文窗口解析；新增独立 `sandbox` 段置于底行 `speed` 前并向后兼容老 `environment` 配置 |
| 材质 3 进度条、双空格分隔符与统一速率 | `DefaultMetricDisplaySpec`、`formatMetricEx`、`renderCache`、`renderSpeed`、`uitree.Emitter` | `internal/domain/config/{profile,themes}.go`<br>`internal/domain/layout/{metric,segments,builder}.go`<br>`internal/adapter/outbound/emitter/uitree/emitter.go` | 扩展 | 默认 `barWidth=8`/`narrowBarWidth=5`、`context` 分数与 `quota` 倒计时去括号、`cache` 默认无柱纯百分比；默认分隔符 `"  "`（Codex `classifySeparator` 自动转 `row(gap: 2)` 零节点）；`renderSpeed` 统一为 `⚡ N tok/s · avg M` / 极窄 `⚡ N/s`（去 HUD TTFT，保留 `~` 估算前缀与 `agent-hud -p` TTFT） |
| Agy 双行右对齐配额与行末零尾空 | `quota:primary`、`quota:secondary`、跨行配额列对齐器 | `internal/domain/layout/{segments,builder}.go` | 新增/扩展 | 多族配额（Gemini / 3P）拆分至 Row 2/3 右（窄屏 Row 3/4 右），跨行计算 `(famW, pctW, resetW)`，中间倒计时右补、末项倒计时左补确保行末零尾空；保留单槽 `quota` 向后兼容 |
| 具名 MCP 服务器状态采集与渲染 | `MCPInfo.{Active,Used,Configured,Error}Servers`、`renderMCP`、采集器与 Pi 扩展 | `internal/domain/hud/state.go`<br>`internal/domain/layout/segments.go`<br>`internal/adapter/outbound/collector/{workspace,transcript}/`<br>`internal/app/activity_merge.go`<br>`adapters/pi/state.ts`<br>`internal/adapter/outbound/host/pi/normalizer.go` | 新增/扩展 | 按 `Error > Active > Used > Configured > CountFallback` 具名渲染脱敏服务器名（宽最多 2 个 `+N` / 窄最多 1 个 `+N`，单名上限 16/12 列）；覆盖 `.mcp.json`、`pi.getMcpServers()` 与全四端运行时 `ToolChip(IsMCP)` |
| TUI 配置工作室、预览、Schema 与 5 语同步 | `StudioModel`、`PreviewService`、`config.schema.json`、`locales/*.json` | `internal/adapter/inbound/tui/{theme,studio_forms,studio_layout}.go`<br>`internal/app/{preview_service,config_service}.go`<br>`schemas/config.schema.json`<br>`internal/adapter/outbound/i18n/locales/*.json` | 扩展 | 模块库增 `sandbox`/`quota:primary`/`quota:secondary`、分隔符预设首位加 `"  "`；Section 5 增 `cost.enabled` 开关；`PreviewService` 对齐具名 MCP 与四端仿真；Schema 与 5 语词典键集合 100% 同步 |

## 3. 还原要点与对照检查项

- **宽屏 120 列（`full` 默认，计费关闭）**：
  - Row 1：`[⚠ 待确认] Model  ~/workspace/agent-hud  ⎇ feat/layout-v3 +2 !3 ↑1` ⟷ `14m`
  - Row 2：`ctx ███░░░░░ 42% 420k/1M  缓存 88%  142.5k` ⟷ `Gemini  5h ███░░ 62% 1h47m  7d ████░ 75% 4d`（单族去族名；无配额/3P API 时右侧为 `142.5k (118k↑ 24.5k↓)`）
  - Row 3：`▸ read_file(builder.go) 0.4s · tools×6 · 子代理 2/3 · 任务 3/5` ⟷ `    3P  5h █░░░░ 12% 3h15m  7d █░░░░ 24% 5d`（单族且无活动时自动折叠）
  - Row 4：`▸ mcp:codegraph · rules:2 hooks:1` ⟷ `沙箱 ON  ⚡ 92 tok/s · avg 78`（Claude/Pi 无沙箱时右侧仅速率）
- **窄屏 80 列（`full` 默认，边距 `1/1`）**：
  - Row 1：`[⚠ 待确认] Model` ⟷ `14m`（开启 `cost.enabled` 时 `14m  $0.48/$3.20`）
  - Row 2：`~/workspace/agent-hud  ⎇ feat/layout-v3 +2 !3 ↑1` ⟷ `ctx ██░░░ 42% 420k/1M`
  - Row 3+：Agy 为 `缓存/tok ⟷ Gemini 5h/7d` + `tools ⟷ 3P 5h/7d` + `mcp·agents·tasks ⟷ 沙箱 ON  ⚡ 92 tok/s · avg 78`；Claude/Pi/Codex 为 `5h/7d ⟷ 缓存/tok`（或 API `缓存 ⟷ tok明细`）+ 活动行（有则显）+ `mcp ⟷ [沙箱] ⚡ N tok/s · avg M`。
- **关键红线**：全部场景 0 超宽、0 折行、行末 0 尾随空格、状态栏 0 `TTFT`、默认态 0 `$` 与 0 `⚙ WORKING / ● READY`。
