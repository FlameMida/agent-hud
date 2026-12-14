# final-hud-v2-r5 界面约定摘要、组件映射表与还原要点

## 1. 项目界面约定摘要

- **技术栈与分层**：Go 1.27（`CGO_ENABLED=0` 静态单二进制），DDD 六边形端口适配器架构：`internal/domain/layout` 产出纯值对象排版树 `LayoutIR`，`internal/adapter/outbound/emitter/{ansi,uitree}` 分别发射终端 ANSI SGR/OSC-8 文本与 Codex `UiTree` JSON；Pi 侧经零依赖薄 TypeScript 扩展（`adapters/pi/`）通过本地 Companion Daemon 消费 ANSI 行数组；终端配置器使用 Charm v2（`internal/adapter/inbound/tui`）。
- **设计令牌与主题体系**：由 `internal/domain/config/themes.go` 提供 6 套内置 TrueColor 主题（`default`、`tokyo-night`、`catppuccin-mocha`、`nord`、`minimal-mono`、`capsule`），共享 10 个语义色槽（`ok`/`warn`/`critical`/`model`/`project`/`git`/`muted`/`accent`/`separator`/`number`，空轨复用 `separator`）与显式覆盖标记（`ExplicitName` + `ColorOverrideMask`）；默认统一保留全高 `█░` 与竖线 ` │ `，兼容 `ascii`/`blocks`/`squares`/自定义 glyph。
- **列宽与多语言排版**：基于 `github.com/rivo/uniseg` 按字素簇与东亚字符宽（CJK/Emoji = 2 列）在 `layout.Builder` 统一单次扣减外边距与执行 5 级单行渐进降级；`domain` 层严格零 IO（家目录与 `NO_COLOR`/高度预算由 `app` 注入）。
- **渲染档位与已知偏差**：定稿 [final-hud-v2-r5.html](final-hud-v2-r5.html)（SHA-256 `664b410e1a6ae8d61d8b82c0e95803329a72ab94d567e01fdcb385d99f47b10d`，独立内联单文件无外链）采用浏览器 HTML 等宽终端模拟器**等价演示**。已知偏差：① 浏览器 CSS 等宽字距与具体终端模拟器存在字体像素级差异；② 顶部按钮栏与点击计数展开抽屉仅作原型演示，真实配置经 `config.jsonc` / CLI / TUI Studio 生效，详情面板经 `agent-hud inspect` 唤起；③ 两项已确认业务差量以 `#1`/`#2` 现行契约为准（活动计数 `tools×N · mcp×M · agents×K`；`speed` 文本 `68 tok/s · TTFT 1.2s · avg 54` 宽 / `68 tok/s` 窄，保留 `~` 估算前缀）。

## 2. 组件映射表

| 原型区域 | 项目组件与变体 | 源码路径 | 类型 | 说明 |
|---|---|---|---|---|
| 外边距、顶部留白与对齐壳 | `LayoutSpec`（`PaddingLeft/Right/Top`、`RowGap`、`AlignMode`、`MinGap`）+ `LayoutIR` + 双 Emitter | `internal/domain/config/profile.go`<br>`internal/domain/layout/{ir,builder}.go`<br>`internal/adapter/outbound/emitter/{ansi,uitree}/` | 扩展 | `RenderService` 向 `DetectWidth` 恒传 `0`，由 `Builder` 单次扣减；ANSI 实出左缩进与顶空行（零尾随空格）；Codex 映射三层间距与 `col.gap`，不伪造外边距节点；Pi `below`/`above` 默认抑制 `paddingTop` |
| 6 套内置主题与胶囊徽章 | `ThemePreset(name)` + `ColorOverrideMask` + `Span.Capsule` | `internal/domain/config/themes.go`<br>`internal/domain/config/profile.go`<br>`internal/adapter/outbound/emitter/{ansi,uitree}/` | 新增 | 6 套 R5 TrueColor 主题，显式标记替代 `DefaultTheme()` 判等；`capsule` 对 Row1 `status`/`model` 渲染 `+2` 列背景胶囊并在 `NO_COLOR`/Codex 降级为 `[text]` |
| 动态 4 级路径智能压缩段 | `FormatSmartPath` + `renderProject` | `internal/domain/layout/path.go`<br>`internal/domain/layout/segments.go` | 新增/扩展 | `ProjectDir > CWD > ProjectName`，分隔符边界 `$HOME -> ~`，`fish`/`tail`/`basename`/`full` + 4 级压缩（`>=8` 列 L1 底线），ANSI 挂 OSC-8 `file://`，Codex 纯文本 |
| 三行均衡预设、5 级单行降级与垂直预算 | `PresetProfile("full")` + `Builder.Build` + `ApplyVerticalBudget` | `internal/domain/config/presets.go`<br>`internal/domain/layout/builder.go`<br>`internal/domain/layout/segments.go` | 扩展 | Row1 右 `duration·cost`、Row2 右 `speed`（80 列保留）、Row3 右 `environment·session`；5 级单行降级零拆行；`duration` 隐藏 `<=0s`、`1..59s -> Ns`（隔离配额倒计时）；`Notice`/矮屏优先收敛 `paddingTop`/`rowGap` |
| Pi 槽位与高度元数据透传 | `PiSessionState.toPayload` + `host/pi.Normalizer` | `adapters/pi/{state,extension}.ts`<br>`internal/adapter/outbound/host/pi/normalizer.go` | 扩展 | 上报 `surface`、`terminal_height`、`has_extension_status`，由 Daemon 统一执行槽位感知留白与垂直预算 |
| TUI Config Studio 主题/边距联动与 `preview --theme` | `StudioModel`（Section 2 & 4）+ `PreviewDock` + `cli.preview` | `internal/adapter/inbound/tui/{theme,studio_forms,studio_layout,preview_dock}.go`<br>`internal/adapter/inbound/cli/root.go`<br>`internal/adapter/outbound/i18n/locales/*.json` | 扩展 | Section 4 增 6 主题切换；Section 2 暴露新边距/对齐/路径设置；`preview --theme` 与 5 语词典 100% 对齐 |

## 3. 还原要点与模拟边界

- **默认间距与对齐**：`paddingLeft=2`、`paddingRight=2`、`paddingTop=1`（Pi `below`/`above` 默认 `0`）、`rowGap=0`、`alignMode="between"`、`minGap=4`；每行可见宽严格 `<= HostWidth`，行末无尾随空格。
- **默认三行均衡**：Row1 `status · model · ctx · project · git | duration · cost`；Row2 `quota · cache · tok | speed`；Row3 `tools · agents · tasks · mcp | environment · session`；80 列窄屏仅隐藏 `environment`/`session`，保留 Row2 右侧精简 `speed`。
- **防挤压与零跳高**：超宽按 L1 路径（`>=8` 列底线，计入 `(+N)`）→ L2 Git → L3 5 格柱 → L4 次要括号 → L5 低优段裁剪与终极截断收敛单行；出现 `Notice` 或 Pi `footer` 第三方 `setStatus`（总高 `>=4`）时 `paddingTop` 立即收敛至 `0` 防止总高度跳变。
- **模拟边界**：原型中的模型、配额、速度、费用、5s 倒计时与抽屉均为演示静态数据；真实实现由宿主 Normalizer、采集器、计费与配额仲裁器提供。
