# final-hud-v1 界面约定摘要、组件映射表与还原要点

## 1. 项目界面约定摘要

- **技术栈与分层**：Go（`CGO_ENABLED=0` 单文件静态二进制），DDD 六边形端口适配器分层（`internal/domain/layout` 产出纯值对象排版树 `LayoutIR`，`internal/adapter/outbound/emitter/ansi` 产出终端 SGR/OSC-8 字节流）。
- **设计令牌与主题**：由 `internal/domain/config.Theme` 定义语义颜色槽（`ok`、`warn`、`critical`、`model`、`project`、`git`、`muted`、`accent`、`separator`），支持标准 ANSI 16 色、256 色与 `#RRGGBB` Truecolor，并内置图标风格回退（`nerd` / `unicode` / `ascii`）。
- **列宽与多语言排版**：基于 `github.com/rivo/uniseg` 按字素簇与东亚字符宽度计算列宽（CJK 汉字、日语假名、韩语谚文与双宽 Emoji 按 2 列计宽）。
- **渲染档位与已知偏差**：定稿 [index.html](final-hud-v1/index.html) 采用浏览器 HTML 等宽终端模拟器**等价演示**。已知偏差：① 浏览器 CSS 等宽字距与具体终端模拟器（iTerm2 / Ghostty / WezTerm / Windows Terminal）存在字体级像素差异；② 页面顶部的交互按钮栏仅为原型演示控件，生产环境通过 `config.jsonc`、`agent-hud config set` 或 `/hud` Skill 配置生效。

## 2. 组件映射表

| 原型区域 | 项目组件与变体 | 源码路径 | 类型 | 说明 |
|---|---|---|---|---|
| 多行状态栏外框与空行自动折叠 | `Builder.Build` → `LayoutIR (Col / Row)` | `internal/domain/layout/builder.go` | 新增 | 按激活的 `preset`（默认 `full` 三行全景）或自定义 `layout.rows` 组装行；整行所有模块为空时折叠该行不输出空换行 |
| 同行左右两端对齐与窄屏自动拆行 | `RowNode { Left, Right }` + `MeasureVisibleWidth` | `internal/domain/layout/width.go` | 新增 | `Left + Gap + Right <= Budget` 时填空格右对齐；超出预算或 `<100` 列窄屏放不下时自动拆分为上下行或按截断预算裁剪 |
| 正交指标条与数值（`100k/1M` / `%` / 条形 / 分格柱） | `FormatMetric` (`MetricDisplaySpec`) | `internal/domain/layout/metric.go` | 新增 | 实现 `percent`/`fraction`/`both`/`none` × `none`/`bar`(`█░`)/`blocks`(`▰▱`)；`ascii` 图标下退化为 `#-`；缺分母指标自动回退 `percent` |
| 18 个内置可插拔信息段与全局 `custom:<id>` | `SegmentRegistry` 及各段构建函数 | `internal/domain/layout/segments.go` | 新增 | 纯函数消费 `domain/hud.CanonicalState`、`domain/config.Profile` 与 `port.Translator` |
| SGR 着色、OSC-8 链接与终端逃逸消毒 | `AnsiEmitter` + `SanitizeText` | `internal/adapter/outbound/emitter/ansi/` | 新增 | 将 `LayoutIR` 序列化为终端 ANSI 行，每行末尾自闭合重置 `\x1b[0m`，剥离非白名单 CSI/OSC/DCS 与双向字符 |
| 五语短标签与配置异常降级提示 | `EmbedTranslator` (`locale` / `hudLocale`) | `internal/adapter/outbound/i18n/` | 新增 | `//go:embed` 内嵌 `en`/`zh-CN`/`zh-TW`/`ja`/`ko` 词条并叠加 `~/.config/agent-hud/locales/*.json` |

## 3. 还原要点与模拟边界

- **默认版面（方案 A `preset: "full"`）**：
  - 第 1 行：左侧 `status`、`model`、`context`、`project`、`git`；右侧右对齐 `duration`、`cost`（含可选 `Today` 累计）。
  - 第 2 行：左侧 `quota`（5h / 7d / 第三方配额桶）、`cache`、`tokens`、`speed`。
  - 第 3 行：左侧 `tools`、`agents`、`tasks`、`mcp`、`environment`、`session`（无工具/子代理/任务等有效内容时自动折叠）。
- **分隔符与进度条尺寸**：默认段间分隔符为 `" │ "`（`ascii` 图标模式下为 `" | "`）；宽屏（`>= 100` 列）默认进度条宽 `10` 格，窄屏（`< 100` 列）自动缩为 `5` 格并隐藏 `speed`、`environment`、`session` 及次要括号明细。
- **告警变色阈值**：上下文默认 `< 60%` 正常绿 (`ok`)、`60%..84%` 警告黄 (`warn`)、`>= 85%` 临界红 (`critical`)；配额默认 `< 60%` 正常绿、`60%..89%` 警告黄、`>= 90%` 临界红。
- **配置错误降级态**：当 `config.jsonc` 存在语法错误时，以默认 `full` 配置继续输出状态栏，并在末行附加对应语言的修复提示（如 `⚠ Config error, using defaults. Type /hud to fix config.`），退出码保持 `0`。
- **模拟边界**：原型中的模型名称、分支增删行数、配额百分比、会话耗时与金额均为静态演示输入；真实实现由宿主 `stdin` JSON、Git 采集器、Transcript 增量游标及本地账本实时填充。
