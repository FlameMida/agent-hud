# final-hud-v2-r5 界面约定摘要、组件映射表与还原要点

## 1. 项目界面约定摘要

- **技术栈与分层**：Go 1.27（`CGO_ENABLED=0` 静态单二进制），DDD 六边形端口适配器架构：`internal/domain/layout` 产出纯值对象排版树 `LayoutIR`，`internal/adapter/outbound/emitter/{ansi,uitree}` 分别发射终端 ANSI SGR/OSC-8 文本与 Codex `UiTree` JSON；Pi 侧经零依赖薄 TypeScript 扩展（`adapters/pi/`）通过本地 Companion Daemon 消费 ANSI 行数组；终端配置器使用 Charm v2（`internal/adapter/inbound/tui`）。
- **设计令牌与主题体系**：由 `internal/domain/config/themes.go` 提供 6 套内置 TrueColor 主题（`default`、`tokyo-night`、`catppuccin-mocha`、`nord`、`minimal-mono`、`capsule`），共享 10 个语义色槽（`ok`/`warn`/`critical`/`model`/`project`/`git`/`muted`/`accent`/`separator`/`number`，空轨复用 `separator`）与显式覆盖标记（`ExplicitName` + `ColorOverrideMask`）；默认统一保留全高 `█░` 与竖线 ` │ `，兼容 `ascii`/`blocks`/`squares`/自定义 glyph。
- **列宽与多语言排版**：基于 `github.com/rivo/uniseg` 按字素簇与东亚字符宽（CJK/Emoji = 2 列）在 `layout.Builder` 统一单次扣减外边距与执行独立状态 5 级单行渐进降级；`domain` 层严格零 IO（家目录、`NO_COLOR`、高度预算由 `app` 注入；`file://` URI 编码由 `ansi` 出站适配器完成）。
- **渲染档位与已知视觉差量清单**：定稿 [final-hud-v2-r5.html](final-hud-v2-r5.html)（SHA-256 `664b410e1a6ae8d61d8b82c0e95803329a72ab94d567e01fdcb385d99f47b10d`，独立内联单文件无外链）采用浏览器 HTML 等宽终端模拟器**等价演示**。全部已知偏差与定稿差量如下（以 Spec Requirements 为准，不修改已归档原型）：
  1. **终端像素级差异**：浏览器 CSS 等宽字距与真实终端模拟器存在字体级差异；顶部控件栏与点击计数抽屉为演示控件，真实配置经 `config.jsonc` / CLI / TUI Studio 生效，详情经 `agent-hud inspect` 唤起。
  2. **活动计数格式（沿用 `#1` 契约）**：实现输出 `tools×N · mcp×M · agents×K`（非原型旧 `tools:N`）。
  3. **速度格式（沿用 `#2` 契约）**：实现宽屏输出 `68 tok/s · TTFT 1.2s · avg 54`、窄屏/紧凑输出 `68 tok/s` 并保留估算 `~` 前缀（非原型旧 `TTFT 1.4s · 68t/s (avg 54)`）。
  4. **进度条空轨颜色（冻结 10 色槽）**：原型在 `default`(`#343b58`)、`nord`(`#434c5e`)、`minimal-mono`(`#2f333d`)、`capsule`(`#2d3752`) 演示了独立 `barE` 灰阶；实现不增第 11 色槽，空轨统一复用该主题 `separator` 槽位（`#454e6b` / `#4c566a` / `#3a3f4b` / `#3a4563`）。
  5. **路径宽度与隐藏目录缩写**：原型用 JS `str.length` 模拟且对隐藏目录取首字符 `.`；实现以 Go `uniseg` 东亚宽列宽为准，且隐藏目录保留 `.` + 次字素簇（如 `.w`）避免与当前目录 `.` 混淆。
  6. **配置降级 `Notice` 高度行为**：原型演示态保留了顶部空行并额外叠加 1 行警告；实现按双约束垂直预算自动将 `paddingTop` 收敛至 `0`（必要时再收敛 `rowGap`/末行）防止总高度跳变挤压底栏。
  7. **Codex 容器尺寸边界**：Codex MCP 快照当前无实时终端尺寸字段（以 `BaseEnv["COLUMNS"]`/120 作逻辑预算），旧版 `<0.174.0` 的 `row(wrap)` 宿主折行为协议呈现例外。

## 2. 组件映射表

| 原型区域 | 项目组件与变体 | 源码路径 | 类型 | 说明 |
|---|---|---|---|---|
| 外边距、顶部留白与对齐壳 | `LayoutSpec`（`PaddingLeft/Right/Top`、`RowGap`、`AlignMode`、`MinGap`）+ `LayoutIR` + 双 Emitter | `internal/domain/config/profile.go`<br>`internal/domain/layout/{ir,builder}.go`<br>`internal/adapter/outbound/emitter/{ansi,uitree}/` | 扩展 | 取消已知正宽度 `20` 列抬升，`RenderService` 向 `DetectWidth` 恒传 `0`，由 `Builder` 单次扣减；ANSI 实出左缩进与顶空行；Codex 映射三层间距、结构化裁剪与 `col.gap`，不伪造外边距节点；Pi `below`/`above` 默认抑制 `paddingTop` |
| 6 套内置主题与胶囊徽章 | `ThemePreset(name)` + `ColorOverrideMask` + `Span.Capsule` + `ResolveForHost` | `internal/domain/config/{themes,profile}.go`<br>`internal/adapter/outbound/emitter/{ansi,uitree}/` | 新增 | 6 套 R5 TrueColor 主题，单入口解析 + 显式标记替代 `DefaultTheme()` 判等；`capsule` 对 Row1 `status`/`model` 渲染统一计宽 `+2` 胶囊（`<3` 列先剥胶囊再截断），`NO_COLOR`/Codex 降级 `[text]` |
| 动态 4 级路径智能压缩段 | `FormatSmartPath` + `renderProject` + `ansi.SanitizeURL` | `internal/domain/layout/{path,segments}.go`<br>`internal/adapter/outbound/emitter/ansi/sanitizer.go` | 新增/扩展 | `ProjectDir > CWD > ProjectName`，非空非根边界 `$HOME -> ~`，支持 POSIX/Windows/UNC，4 风格 + 4 级压缩（`>=8` 列 L1 底线），ANSI 百分号编码 `file://` OSC-8，Codex 纯文本 |
| 三行均衡预设、独立 5 级单行降级与双约束垂直预算 | `PresetProfile("full")` + `Builder.Build` + `ApplyVerticalBudget` | `internal/domain/config/presets.go`<br>`internal/domain/layout/{builder,metric,segments}.go` | 扩展 | Row1 右 `duration·cost`、Row2 右 `speed`（L5 排 `tokens`/`cache` 之后保护）、Row3 右 `environment·session`；独立 `degradeState` 严禁拆行；`duration` 隐藏 `<=0s`、`1..59s -> Ns`（隔离配额倒计时）；双约束垂直预算防跳高；MCP 合法 `"null"` 清旧帧 |
| Pi 复合状态与白名单环境隔离 | `PiSessionState` + `DaemonClient` + `extension.ts` + `host/pi` | `adapters/pi/{state,client,extension}.ts`<br>`internal/adapter/outbound/host/pi/normalizer.go` | 扩展 | 四元组 `(width,height,surface,hasVisibleExtensionStatus)` 触发重绘并拒旧代次；每次请求透传白名单显示环境 `{NO_COLOR,TERM,HOME,USERPROFILE,LINES}` |
| TUI Config Studio 联动与 `preview --theme` | `StudioModel`（Section 2 & 4）+ `PreviewDock` + `cli.preview` | `internal/adapter/inbound/tui/{theme,studio_forms,studio_layout,preview_dock}.go`<br>`internal/adapter/inbound/cli/root.go`<br>`internal/adapter/outbound/i18n/locales/*.json` | 扩展 | Section 4 增 `inherit` + 6 主题；Section 2 声明式字段表 + 恢复继承；`PreviewDock` 物理高度与 JSON 折行截断 + `Env` 透传；`preview --theme` 与 5 语词典 100% 对齐 |

## 3. 还原要点与模拟边界

- **默认间距与对齐**：`paddingLeft=2`、`paddingRight=2`、`paddingTop=1`（Pi `below`/`above` 默认 `0`）、`rowGap=0`、`alignMode="between"`、`minGap=4`；每行可见宽严格 `<= HostWidth`，行末无未着色尾随空格。
- **默认三行均衡**：Row1 `status · model · ctx · project · git | duration · cost`；Row2 `quota · cache · tok | speed`；Row3 `tools · agents · tasks · mcp | environment · session`；80 列窄屏仅默认隐藏 `environment`/`session`，并在 L5 中优先裁剪 `tokens`/`cache` 以在 5 语及 Agy 4 桶场景下保留 Row2 右侧精简 `speed`。
- **防挤压与双约束零跳高**：超宽按独立状态 L1 路径（`>=8` 列底线）→ L2 Git → L3 单调缩柱 → L4 剥次要括号 → L5 低优段裁剪与 Row1 核心段保底截断收敛单行；出现 `Notice` 或 Pi 第三方可见 `setStatus` 或受限高度时，按 `PaddingTop -> RowGap -> 末正文行` 确定性收敛。
- **模拟边界**：原型中的模型、配额、速度、费用、5s 倒计时与抽屉均为演示静态数据；真实实现由宿主 Normalizer、采集器、计费与配额仲裁器提供。
