# final-hud-v8 界面约定摘要、组件映射表与还原要点

## 1. 项目界面约定摘要

- **技术栈与分层**：Go 1.27（`CGO_ENABLED=0` 静态单二进制），DDD 六边形架构（`cmd -> adapter -> app -> port -> domain`，受 `internal/arch_test.go` 的 `TestASTArchitectureBoundaries` 守卫，覆盖 `internal/domain/...` 含 `_test.go`）：`internal/domain/layout` 输出纯值对象排版树 `LayoutIR`，`internal/adapter/outbound/emitter/{ansi,uitree}` 分别发射终端 ANSI SGR/OSC-8 与 Codex MCP `UiTree` JSON；Pi 侧经薄 TypeScript 扩展（`adapters/pi/`）通过本地 Companion Daemon 消费 ANSI 行；配置工作室使用 Charm v2（`internal/adapter/inbound/tui`）。
- **设计令牌与材质 3 体系**：保留 `internal/domain/config/themes.go` 的 6 套 TrueColor 主题与 10 个语义色槽（不增第 11 槽，空轨复用 `separator`）及 `ExplicitName` + `ColorOverrideMask` 覆写标记；默认视觉更新为**材质 3（精修实心条）**：`█░` 宽 `8` / 窄 `5` 格（`quota` 宽 `5` / 窄 `4` 格，Agy 4 桶窄屏纯百分比 + 倒计时；`cache` 默认 `barStyle="none"` 纯百分比），主段间默认双空格 `"  "`（ASCII 保持 `" | "`；ANSI 与 Codex `UiTree` 空主题回退一致为 `"  "`；Codex 同侧段间 `row` 自动零节点映射 `row(gap: 2)`），同行紧凑组通过 IR `CompactGroup` 渲染淡点 `" · "`（ASCII `" . "`）。
- **渲染档位与已知偏差**：定稿 [final-hud-v8/index.html](final-hud-v8/index.html)（来源 `final-hud-v8.html` SHA-256 `8278d758d84df5c61f2462727f1028d2ea3abb20399df1213b378a8635e9a795`；归档 `index.html` SHA-256 `97a80dd37532be32c59e865c5314d802b2075ff14291c4f4a0f9dbc6323e2c70`，已离线实测验证）为浏览器 HTML 等宽终端模拟器**等价演示**。已知偏差：
  1. **字体与测宽差异**：浏览器 CSS 等宽字距与真实终端存在轻微像素差异；原型 JS `visWidth` 将 `⚡` 计为 1 列，而真实 Go `uniseg` 为 **2 列**，实际实现与列宽守卫严格以 Go `uniseg` 为准。
  2. **Codex 容器列宽与版本边界**：Codex MCP 快照当前无实时终端尺寸字段，按 `COLUMNS`/120 逻辑预算渲染；多行无折行保证适用于 `SupportsCol == true`（`>= 0.174.0`），旧版 `< 0.174.0` 或版本未知按 `ADR-0005`/`ADR-0011` 保留 `row(wrap:"wrap", gap:3)` 兼容路径；未显式设主题时继续映射 Codex 原生 `status-*` 语义色，且不输出 OSC-8 链接与背景胶囊。
  3. **模拟边界**：原型中的模型、配额、MCP 服务器名、费用、速率与工具均为前端静态样例（Codex 示例态展示无工具折叠，真实 Codex 仍可通过 transcript 采集工具与 MCP）；真实数据由四宿主 Normalizer、Hook/Transcript/Workspace 采集器与计费/配额仲裁引擎提供。

## 2. 组件映射表

| 原型区域 | 项目组件与变体 | 源码路径 | 类型 | 说明 |
|---|---|---|---|---|
| 宽/窄/极窄三档预设、显式行来源与自适应默认边距 | `PresetProfile`、`ExplicitWideRows`/`ExplicitNarrowRows`、`EffectivePaddingForWidth`、`ActiveSegmentCapabilities`、`layoutStateFacts` | `internal/domain/config/{presets,profile,themes,merge,diff,validate}.go`<br>`internal/domain/layout/builder.go` | 扩展 | 4 套内置预设补齐宽/窄/极窄(`HostWidth<76`)排布与断点 `110`；非序列化来源标记守护老 `layout.rows` 与 `hostOverrides.<host>.preset`；窄屏默认边距 `1/1`（显式配置优先）；能力映射统一配额与沙箱采集依赖；旧 `hideSegments:["quota"]` 隐藏新双槽 |
| 静默状态、默认关闭计费与独立 `sandbox` | `CostSpec.Enabled`、`renderStatus`、`renderCost`、`renderSandbox`、`renderEnvironment`、`CostResolver`、`RenderService`、`InspectService` | `internal/domain/config/{profile,merge,diff,validate}.go`<br>`internal/domain/layout/segments.go`<br>`internal/app/{telemetry_eval,cost_resolver,render_service,inspect_service}.go` | 新增/扩展 | `renderStatus` 静默常规 `working`/`ready`/`ActiveThinking`/`CycleMode`，仅 `confirm` 亮起 `⚠ 待确认 (+N)`（保留显式 Vim/OutputStyle）；`cost.enabled` 默认 `false` 门控渲染、按需计费采集、账本读写与快照清理，同时保留 `ResolveContextWindow` 与 Pi 暂停/恢复契约；独立 `sandbox` 置于 `speed` 前并按过滤前声明防 `environment` 复活 |
| 材质 3 进度条、IR 组内淡点、双空格与统一速率 | `DefaultMetricDisplaySpec`、`formatMetricEx`、`SegmentNode.CompactGroup`、`renderCache`、`renderSpeed`、双发射器与优先级垂直预算 | `internal/domain/config/{profile,themes}.go`<br>`internal/domain/layout/{ir,metric,segments,builder}.go`<br>`internal/adapter/outbound/emitter/{ansi,uitree}/`<br>`adapters/pi/extension.ts` | 扩展 | 默认 `barWidth=8`/`narrowBarWidth=5`、去括号分数/倒计时、`cache` 默认无柱；双发射器空主题回退统一为 `"  "`；IR 组内 `" · "` 参与测宽、淘汰与双发射器零漂移；`renderSpeed` 统一 `⚡ N tok/s · avg M` / 极窄 `⚡ N/s`（去 HUD TTFT，保 `inspect` TTFT）；`ApplyVerticalBudget` 优先折叠活动行保护底行 |
| Agy 双行共享降级右对齐配额与行末零尾空 | `quota:primary`、`quota:secondary`、共享配额降级单元、`formatQuotaReset` | `internal/domain/layout/{segments,builder}.go` | 新增/扩展 | 多族配额（Gemini / 3P）拆分至宽 Row 2/3 右、窄 Row 3/4 右，共享降级模式防止左右不对称错位，按窗口语义（`5h`/`7d`）对齐且末项倒计时左补确保布局零尾空，`formatQuotaReset` 保留 `2d4h`；保留单槽 `quota` 兼容 |
| 具名 MCP 全四端采集、动态过期与双层脱敏 | `MCPInfo.{Used,Configured}Servers`、`renderMCP`、`mergeCollectorResult`、深拷贝/脱敏与 Pi 扩展 | `internal/domain/hud/state.go`<br>`internal/domain/layout/segments.go`<br>`internal/adapter/outbound/collector/{workspace,transcript}/`<br>`internal/app/{render_service,activity_merge,swr_coordinator,inspect_redact}.go`<br>`internal/adapter/outbound/storage/cache/session_snapshot.go`<br>`adapters/pi/state.ts`<br>`internal/adapter/outbound/host/pi/normalizer.go` | 新增/扩展 | Active/Error 名称按保留窗动态从 `state.Tools` 派生防永久亮红；`mergeCollectorResult` 完整合并有界 `UsedServers`/`ConfiguredServers`；Pi 独立维护 16 项已用 MCP 并在 `resetForSession` 清空、补齐 `agy-<12hex>` 脱敏；全 7 处持久化/缓存/IPC/DTO 边界深拷贝脱敏 |
| TUI 配置工作室（含动态预览）、Wizard、Pi 菜单、Schema 与 5 语同步 | `StudioModel`、`LoadAnimator`、`WizardModel`、`PreviewService`、Pi 菜单、`config.schema.json`、`locales/*.json` | `internal/adapter/inbound/tui/{theme,studio_forms,studio_layout,motion,wizard}.go`<br>`internal/app/{preview_service,config_service}.go`<br>`adapters/pi/commands.ts`<br>`schemas/config.schema.json`<br>`internal/adapter/outbound/i18n/locales/*.json` | 扩展 | 模块库增 `sandbox`/`quota:primary`/`quota:secondary`（与 `quota` 互斥）；分隔符预设首位加 `"  "`；Section 5 与 Pi 菜单增 `cost.enabled` 三态；`motion.go` 与 `PreviewService` 统一四端仿真（`--icons ascii` 不覆盖显式分隔符）；Schema 与 5 语词典键集合 100% 同步 |

## 3. 还原要点与对照检查项

- **宽屏 120 列（`full` 默认，计费关闭）**：
  - Row 1：`[⚠ 待确认] Model  ~/workspace/agent-hud  ⎇ feat/layout-v3 +2 !3 ↑1` ⟷ `14m`
  - Row 2：`ctx ███░░░░░ 42% 420k/1M  缓存 88%  142.5k` ⟷ `Gemini  5h ███░░ 62% 1h47m  7d ████░ 75% 4d`（单族去族名；无配额/3P API 时右侧为 `142.5k (118k↑ 24.5k↓)`）
  - Row 3：`▸ read_file(builder.go) 0.4s · tools×6 · 子代理 2/3 · 任务 3/5` ⟷ `    3P  5h █░░░░ 12% 3h15m  7d █░░░░ 24% 5d`（单族无活动折叠为 3 行，如 Codex 宽屏 3 行）
  - Row 4：`▸ mcp:codegraph · rules:2 hooks:1` ⟷ `沙箱 ON  ⚡ 92 tok/s · avg 78`（Claude/Pi 无沙箱时右侧仅速率）
- **窄屏 80 列（`full` 默认，边距 `1/1`，正文行号）**：
  - Row 1：`[⚠ 待确认] Model` ⟷ `14m`（开启 `cost.enabled` 时 `14m  $0.48/$3.20`）
  - Row 2：`~/workspace/agent-hud  ⎇ feat/layout-v3 +2 !3 ↑1` ⟷ `ctx ██░░░ 42% 420k/1M`
  - Row 3+：Agy 为 Row 3 `缓存 88% · 142.5k ⟷ Gemini 5h/7d` + Row 4 `▸ builder.go · tools×6 ⟷ 3P 5h/7d` + Row 5 `▸ mcp:codegraph · 子代理 2/3 · 任务 3/5 ⟷ 沙箱 ON  ⚡ 92 tok/s · avg 78`；Claude/Pi/Codex 为 Row 3 `5h/7d ⟷ 缓存 88% · 142.5k`（或 API `缓存 88% ⟷ 142.5k (118k↑ 24.5k↓)`）+ 活动行（有则显）+ 底行 `mcp ⟷ [沙箱] ⚡ N tok/s · avg M`（Codex 无工具共 4 行）。
- **关键红线**：全部支持 `col` 的场景 0 超宽、0 折行、布局 0 尾随空格、0 悬空分隔符、状态栏 0 `TTFT`、默认态无 `cost` 段（不误伤 Git `$N` stash）且无 `⚙ WORKING / ● READY`。
