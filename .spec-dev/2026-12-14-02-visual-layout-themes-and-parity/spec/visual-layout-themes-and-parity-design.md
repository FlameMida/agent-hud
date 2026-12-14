# 视觉排版、多主题体系与四端一致性（visual-layout-themes-and-parity）设计

## 目标与成功标准

> 原始需求：见总路线图 [.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md](../../roadmaps/2026-12-13-01-agent-hud-v2.md)（子项目 `#3 visual-layout-themes-and-parity`，对应原始需求 `#0`、`#7` 及后续视觉澄清）。

以用户已确认的视觉定稿 `final-hud-v2-r5` 为目标，重构 `agent-hud` 的排版预算、外边距、路径压缩、多主题与多宿主发射链路：在 `LayoutIR` 统一承载真实宽度、外边距、垂直预算与显式主题覆写标记，消除双处扣减与超宽拆行抖动，并实现 Claude Code、Antigravity CLI（`agy`）、Pi 与 Codex CLI 四端视觉与布局能力对齐。

**成功标准**：
1. 宽度单次扣减与真实外边距落地：`RenderService`（含 `RenderFallback`）向 `HostNormalizer.DetectWidth` 恒传 `0` 获取宿主容器净宽 `HostWidth`（保留接口签名与各 Normalizer 既有单测契约），由 `layout.Builder` 唯一执行 `ContentWidth = HostWidth - PaddingLeft - PaddingRight`（默认 `paddingLeft=2, paddingRight=2, paddingTop=1, rowGap=0, alignMode="between", minGap=4`），`ansi.Emitter` 真实输出左侧缩进与顶部留白且每行可见宽严格 `<= HostWidth`；`Render`、`RenderFallback`、`Preview`、`Daemon` 与 `MCP` 全路径一致。
2. 5 级单行渐进降级与统一垂直预算：`Builder` 在任何宽度（含 80 列窄屏与极端超窄终端）下严格按「L1 动态路径压缩（含 `>= 8` 列可读底线）→ L2 Git 紧缩 → L3 进度条缩至 5 格 → L4 剥离次要括号/后缀 → L5 低优段裁剪与终极叶级安全截断」收敛至单行，绝不将单行拆为多行或发生终端软折行；通过确定性垂直预算函数 `ApplyVerticalBudget` 在出现配置恢复 `Notice`、Pi 第三方 `setStatus` 或受限终端高度时依次收敛 `paddingTop -> rowGap -> 末行` 保正文行不遮挡底栏；`full` 预设对齐 R5 三行均衡右锚点（Row1 `duration·cost`、Row2 `speed`、Row3 `environment·session`），80 列窄屏保留 Row2 右侧精简速率；会话 `duration` 对 `<=0s` 隐藏、`1..59s` 显示 `<N>s`（不影响配额重置倒计时）。
3. 4 级路径智能压缩生效：`layout.path`（`style`: `basename`/`tail`/`fish`/`full` 默认 `fish`，`depth` 默认 `2`，`maxLength` 默认 `24`）经纯领域零 IO 逻辑（通过 `WorkspaceInfo.HomeDir` 按路径分隔符边界执行 `$HOME -> ~`）与行剩余列宽联动，按字素簇安全执行四级压缩并始终保尾；ANSI 保留 OSC-8 `file://` 超链接，Codex 降级纯文本。
4. 6 套内置主题与显式覆写标记生效：`theme.name` 支持 `default`/`tokyo-night`/`catppuccin-mocha`/`nord`/`minimal-mono`/`capsule`（全部采用 R5 策展 TrueColor 调色板、默认保留全高 `█░` 与 ` │ ` 并兼容 `ascii`/`blocks`/`squares`/自定义 glyph）；以 `ExplicitName` + 10 槽 `ColorOverrideMask` 取代 `DefaultTheme()` 值判等；`capsule` 在 ANSI 渲染带 `+2` 列预算计入的着色胶囊徽章（`status`/`model`），在 `NO_COLOR`/`TERM=dumb`/Codex 下等价降级为 `[text]`。
5. 四端能力对齐与配置链路完整：Pi 扩展向 Daemon 上报 `surface`（`footer`/`below`/`above`）、`terminal_height` 与 `has_extension_status`，`footer` 应用完整留白、`below`/`above` 默认抑制 `paddingTop`（显式 `hostOverrides.pi.layout.paddingTop` 优先）；Codex `UiTree` 分别控制段内（`gap:0` 多 run 分组）/段间（`gap:1` + 去空格分隔符）/左右组（`minGap` + `between` vs `flow` 单行合并）间距与 `col.gap = rowGap`，保留 `< 0.174.0` `row(wrap)` 降级与四项硬上限；`config` 全链路（校验、差量、克隆、合并、JSON Schema、CLI `preview --theme`、TUI Section 2/4 表单、5 语词典）100% 打通且通过 `internal/arch_test.go` 与 `CGO_ENABLED=0` 约束。

## 非目标

- **不包含 Agent 内置无头生命周期命令重构**：`/agent-hud <init|config|doctor|uninstall|sync>` 的四端 Skill、无头 `--json` 命令引擎与多步可恢复卸载归属 `#4 agent-native-lifecycle-and-commands`。
- **不改变 `#1`/`#2` 数据采集、配额仲裁、速度测算与计费账本逻辑**：不修改 `CostResolver`、`CostLedger v2`、配额合并仲裁、`renderSpeed` 的实测/估算（`~`）口径与宽/窄文本格式，以及 `#1` 消歧后的活动计数格式 `tools×N · mcp×M · agents×K`。
- **不新增第 11 个可配置颜色槽**：进度条空轨继续复用 `RoleSeparator` 语义槽，保持 10 个语义颜色槽契约稳定。
- **不在 Codex `UiTree` 中伪造空白外边距节点或引入非协议属性**：不输出 `statusline.d.ts` 未定义的 `padding`/`background` 字段，不输出 `file://` 或可执行点击链接。
- **不可接受的结果（对应下方 Scenario 验证）**：
  - 任一 ANSI 渲染行可见列宽超过 `HostWidth` 或单行超宽后被拆成多行导致挤压/遮挡宿主底栏；
  - `horizontalPadding` 与 `paddingLeft`/`paddingRight` 发生重复扣减，或 `WidthOverride > 0`（Pi Daemon / CLI `--width` / Preview）跳过边距扣减；
  - 修改 `duration` 导致配额重置倒计时格式回归；
  - 仅用户显式设置与 `default` 同值的颜色槽时，Codex 仍错误退回语义色；
  - 6 主题破坏 `ascii`/`blocks`/`squares`/自定义 `barFilled`/`barEmpty` 契约，或 `capsule` 胶囊宽度未计入列宽预算导致行尾溢出；
  - `internal/domain/...` 引入 `os` 等 IO 依赖或 `func init()` 破坏 `internal/arch_test.go`；
  - 5 语词典键集合不一致，或 TUI 保存配置丢失 `#3` 任意新字段或显式 `0` 边距。

## 关键决策

- **视觉定稿交接与已知差量（用户明确决定）**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
|---|---|---|---|---|---|
| `assets/final-hud-v2-r5.html`（来源 `.spec-dev/visual/16277-1797143350/content/final-hud-v2-r5.html`，SHA-256 `664b410e1a6ae8d61d8b82c0e95803329a72ab94d567e01fdcb385d99f47b10d`，独立内联单文件无外链） | 4 宿主（Claude/Agy 订阅 & API/Codex/Pi）× 宽屏 140 列 & 窄屏 80 列 × 运行中/5s 保留/清除/配置降级态 × 6 主题 × 4 路径风格 | Go 1.27 `CGO_ENABLED=0` 六边形架构 + `uniseg` 东亚宽列宽 + 等价演示（终端字体像素存在模拟器级差异）；完整组件映射表与还原要点见 [final-hud-v2-r5-mapping.md](assets/final-hud-v2-r5-mapping.md) | 采纳边距 C（`2/2/1/0`）、`between` + `minGap=4`、三行右锚点、`█░` + ` │ `、6 套 R5 TrueColor 主题、4 级路径压缩与 5 级单行降级；显式两项已知差量：① 执行计数沿用 `#1` 消歧格式 `tools×N · mcp×M · agents×K`（非原型旧 `tools:N`）；② `speed` 文本沿用 `#2` 实测/估算口径 `68 tok/s · TTFT 1.2s · avg 54`（宽）/ `68 tok/s`（窄），详见下方 ADDED/MODIFIED Requirements | 原型中模型、配额、速度、费用、5s 倒计时与点击展开抽屉均为前端静态演示数据；真实数据由宿主 Normalizer、Transcript/Rollout/Hook 采集器、计费与配额引擎提供 | 路线图 `2026-12-13-01-agent-hud-v2.md` 记录用户确认 `final-hud-v2-r5` 通过 + 本轮 4 题逐题确认 |

- **`default` 主题调色板与 Codex 显式覆写标记（用户明确决定）**：`default` 同步采用 R5 策展 TrueColor 调色板（`#7dcfff`/`#7aa2f7`/`#9ece6a`/`#e0af68`/`#f7768e`/`#73daca`/`#bb9af7`/`#8b95b5`/`#454e6b`/`#eef2ff`），6 套内置主题均使用 R5 TrueColor 调色板且默认保留全高 `█░` 与 ` │ `；`ThemeSpec` 增加非序列化元数据 `ExplicitName bool` 与可比较值类型 10 槽 `ExplicitColors ColorOverrideMask`（`PresetProfile` 保持 `Theme.Name == ""`、`Theme.Separator == ""` 与 `Theme.Colors` 为零值，由 `EffectiveTheme()` 按 `ThemePreset(name)` 填底板并标记显式配置，同时消除旧版 `Separator` 预填遮蔽 `icons="ascii"` 的隐患；`ConfigService.Get` 延续 `#2` 稀疏读取语义仅返回已显式配置项）。Codex `uitree/color.go` 彻底废除与 `DefaultTheme().Colors` 值判等：当 `!theme.ExplicitName && !theme.ExplicitColors.Has(role)` 时映射 Codex 原生 `status-*` 语义色，一旦用户显式设置 `theme.name`（含 `"default"`）或显式设置某 `theme.colors.<slot>` 即透传对应标准化 `#RRGGBB` / Codex 有效色。详见 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md)。
- **跨宿主外边距、Pi 槽位差异与确定性垂直高度预算（用户明确决定；具体预留行数与公式为代理选择）**：
  - Claude Code、Agy CLI 与 Pi `footer` 完整应用 `paddingLeft=2, paddingRight=2, paddingTop=1, rowGap=0`；Pi 扩展在 IPC payload 上报 `surface`（`"footer"|"below"|"above"`）、`terminal_height`（按 `activeTui?.terminal?.rows > process.stdout?.rows(isTTY) > env.LINES > 0` 读取）与 `has_extension_status`（仅 `footer` 模式下 `footerData.getExtensionStatuses().size > 0` 时为 `true`）。当 `surface` 为 `"below"` 或 `"above"` 时，若未显式配置 `hostOverrides.pi.layout.paddingTop` 则默认抑制 `paddingTop` 为 `0`（保留左右 `2` 格缩进）；若用户显式设置了 `hostOverrides.pi.layout.paddingTop` 则以显式值为准。
  - Codex `UiTree` 映射 `rowGap -> col.props.gap`、`minGap -> 外层 row.props.gap`、`alignMode -> justify:"between"` 或单行合并（`flow`），外边距交由 Codex 容器原生承载，绝不伪造空白文本节点。
  - **确定性垂直预算函数 `layout.ApplyVerticalBudget(ir *LayoutIR, heightBudget int, hostReservedLines int, hasExtensionStatus bool)`**：
    - `RenderService` 按宿主与槽位传入 `hostReservedLines`：`claude=6`、`agy=6`、`pi(footer)=6`（`hasExtensionStatus=true` 时额外 `+1` 即 `7`）、`pi(below|above)=8`、`codex=0`；`heightBudget` 来自 `state.HeightBudget`（Pi `terminal_height` > `env["LINES"]` > `0` 未知）。
    - **规则 A（`Notice` 零跳高）**：只要 `strings.TrimSpace(ir.Notice) != ""`，无条件将 `ir.PaddingTop` 置 `0`，使警告行占用顶部留白位而不增加总高度。
    - **规则 B（Pi `footer` 第三方 `setStatus` 零跳高）**：当 `hasExtensionStatus == true` 且 `len(ir.Rows) + noticeRows + 1 >= 4` 时，无条件将 `ir.PaddingTop` 置 `0`（3 行正文 + 1 行第三方状态维持 4 行总高，避免叠成 5 行挤压底栏）。
    - **规则 C（有界终端高度 `heightBudget > 0`）**：
      - 当 `heightBudget >= 20` 时，`maxHUDLines = max(1, heightBudget - hostReservedLines)`（标准 24 行终端 `24 - 6 = 18 >= 4` 不误裁剪）；
      - 当 `heightBudget < 20`（矮分屏）时，`maxHUDLines = max(1, min(heightBudget - hostReservedLines, heightBudget/4))`（例如 12 行分屏 `maxHUDLines = 3`，8 行极矮分屏 `maxHUDLines = 2`）；
      - 当 `totalLines = ir.PaddingTop + blocks + max(0, blocks-1)*ir.RowGap > maxHUDLines`（`blocks = len(ir.Rows) + noticeRows`）时，严格按序收敛：① 逐行递减 `ir.PaddingTop` 至 `0` → ② 逐行递减 `ir.RowGap` 至 `0` → ③ 从底部逐行裁剪 `ir.Rows`（当 `hasNotice && maxHUDLines >= 2` 时保留 `ir.Rows[0]` 与 `ir.Notice`；仅当 `maxHUDLines == 1` 时仅保 `ir.Rows[0]` 并省略 `ir.Notice`）。
- **窄屏 `speed` 保留与 `full` 预设三行均衡（用户明确决定）**：`full` 预设调整为 Row1 `Left:[status,model,context,project,git] Right:[duration,cost]`、Row2 `Left:[quota,cache,tokens] Right:[speed]`、Row3 `Left:[tools,agents,tasks,mcp] Right:[environment,session]`；默认 `narrow.hideSegments` 改为 `["environment", "session"]`，80 列窄屏在 Row2 右侧保留精简 `speed`（沿用 `#2` 的 `68 tok/s` / `~68 tok/s` 口径），仅当 Row2 实测超宽进入 L5 降级时按优先级裁剪。
- **TUI Config Studio 联动与 CLI `preview --theme`（用户明确决定）**：`#3` 交付底层引擎、Schema 与 CLI `preview --theme <name>`，并在既有 TUI Studio Section 4 增加 6 套内置主题切换（`theme.name`）、Section 2 适配新边距/对齐/路径设置项（取代旧 `horizontalPadding` 控件，全字段含显式 `0` 经 `DiffProfile` 往返无损）；`PreviewDock` 透传 `m.opts.Env`（保持 `NO_COLOR`/`HOME` 一致）并适配含顶空行的预览高度而不突破 AltScreen 高度 `H` 与底栏 `H-1`；Agent 原生 `/agent-hud config` 流程留给 `#4`。
- **配置结构与旧 `horizontalPadding` 兼容迁移（代理选择）**：
  - 新排版字段全部位于既有 `layout` 节下：`layout.paddingLeft`（`*int`, `0..20`, 默认 `2`）、`layout.paddingRight`（`*int`, `0..20`, 默认 `2`）、`layout.paddingTop`（`*int`, `0..4`, 默认 `1`）、`layout.rowGap`（`*int`, `0..2`, 默认 `0`）、`layout.alignMode`（`string`, `"between"|"flow"`, 默认 `"between"`）、`layout.minGap`（`*int`, `1..16`, 默认 `4`）、`layout.path.{style,depth,maxLength}`（`style`: `"basename"|"tail"|"fish"|"full"` 默认 `"fish"`；`depth`: `1..10` 默认 `2`；`maxLength`: `8..120` 默认 `24`）。
  - 兼容迁移规则：既有 `layout.horizontalPadding`（`0..20`）保持合法，仅当对应侧 `paddingLeft`（或 `paddingRight`）为 `nil` 且 `horizontalPadding > 0` 时作为回退；显式设置的 `paddingLeft`/`paddingRight`（含显式 `0`）始终优先于 `horizontalPadding`。
- **宽度单次扣减、`NoColor` 与零 IO 家目录注入（代理选择）**：
  - `RenderService`（含 `RenderFallback`）向 `norm.DetectWidth(req.RawStdin, req.Env, 0)` 恒传 `0`，获取原始容器净宽 `HostWidth`（Claude 在 `COLUMNS > 0` 时仍扣宿主框架 `4` 列，不扣 `2*horizPadding`）；`WidthOverride > 0` 直接作 `HostWidth`。
  - 唯一扣减点在 `layout.Builder.Build(state, profile, hostWidth)`：当 `hostWidth > 0` 时对极窄宽度夹紧 `padL`/`padR`（`hostWidth <= 20` 时 `padL=padR=0`，否则保证 `padL+padR <= hostWidth-20`），再算 `ContentWidth = hostWidth - padL - padR`；`IsNarrow` 始终按 `hostWidth < NarrowBreakpoint()` 判定。
  - `ansi.Emitter` 仅在行首输出 `PaddingLeft` 个空格，行末不输出尾随空格（右侧由 `ContentWidth` 自然留出 `PaddingRight` 呼吸空间且零折行风险）。
  - `RenderService`/`PreviewService` 从 `req.Env` 提取 `HOME`/`USERPROFILE` 注入 `state.Workspace.HomeDir`（`json:"-"`）、从 `NO_COLOR`/`TERM=dumb` 注入 `state.NoColor`（`json:"-"`）、从 Pi `terminal_height`/`LINES` 注入 `state.HeightBudget`（`json:"-"`），保持 `internal/domain/...` 100% 零 IO。
- **`capsule` 胶囊渲染与降级契约（代理选择）**：仅对 `theme.Capsule == true` 时的 Row1 核心身份标识（`status` 状态徽章与 `model` 名称）设置 `Span.Capsule = true`；`measureSegmentsWidth` 统一按 `MeasureVisibleWidth(sp.Text) + 2` 计宽。ANSI 彩色模式发射 `48;2;bgR;bgG;bgB` 暗调背景 + 前景色 + 粗体包裹 `" " + text + " "` 并以 `\x1b[0m` 自闭合（`RoleAccent:#213041`、`RoleModel:#202a40`、`RoleOK:#253328`、`RoleWarn:#382f23`、`RoleCritical:#3a212a`、回退 `#1d2436`）；`NO_COLOR`/`TERM=dumb` 或 Codex `UiTree` 统一降级为 `"[<text>]"`（同为 `+2` 列宽，零宽度漂移）。
- **既有契约演进与受影响单测清单（代理选择）**：以下既有单测断言属于被 `#3` 显式取代的旧行为，实施时同步迁移至新契约：`cli/render_cli_test.go`（默认 `\x1b[93m` → TrueColor `#e0af68` 与首行顶空行）、`cli/preview_cli_test.go`（含默认 `paddingTop=1` 行数与 `full(80)` 不再拆行）、`layout/builder_test.go`（75 列窄屏单行降级替代拆行、窄屏 `full` 保留 Row2 `speed`）、`uitree/emitter_test.go`（显式标记替代直接改 `DefaultTheme()` 值判等）、`uitree/spacing_test.go`（段内 `gap:0` 分组与段间 `gap:1`）、`tui/review_fixes_test.go`（Section 4 字段 0 为 `theme.name` 后的索引偏移）。
- **公开接口与 CLI 契约**：
  - `port.TargetEmitter.Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error)` 与 `port.HostNormalizer` 签名保持零破坏；`layout.LayoutIR` 扩展 `HostWidth`/`ContentWidth`/`PaddingLeft`/`PaddingRight`/`PaddingTop`/`RowGap`/`AlignMode`/`MinGap`/`NoColor`，`layout.Span` 扩展 `Capsule bool`；新增纯函数 `layout.ApplyVerticalBudget(ir *LayoutIR, heightBudget int, hostReservedLines int, hasExtensionStatus bool)` 与 `layout.FormatSmartPath(...)`。
  - `port.PreviewRequest` 新增 `Theme string`；CLI `agent-hud preview --theme <default|tokyo-night|catppuccin-mocha|nord|minimal-mono|capsule>` 正常返回 `0`，未知主题名返回退出码 `2`；`agent-hud config set/unset` 完整支持所有新配置键与 `hostOverrides.<host>.*`，越界值返回非 `0` 错误且不改写磁盘文件。

## 方案设计

### 1. 六边形分层变更全景

```text
internal/
├── domain/
│   ├── config/
│   │   ├── themes.go         # 新增：6 套内置主题调色板、ThemePreset(name)、ThemeNames()、ColorOverrideMask
│   │   ├── profile.go        # 扩展：LayoutSpec(6新字段+PathSpec)、ThemeSpec(Name+显式覆盖标记+Capsule)、EffectivePadding*/AlignMode/MinGap/Path/Theme
│   │   ├── presets.go        # 更新：full 三行右锚点 + narrow.hideSegments=["environment","session"]；Theme 保留空 Name/Separator/Colors
│   │   ├── validate.go       # 扩展：ValidateProfile / isKnownPath / validatePartsAndCoerce 覆盖全部新字段
│   │   ├── diff.go           # 扩展：DiffProfile / isEmptyProfile 覆盖全部新字段（指针零值保真）
│   │   └── merge.go          # 扩展：ApplyGlobalProfile / MergeWorkspaceOverlay / cloneProfile 覆盖全部新字段
│   ├── hud/
│   │   └── state.go          # 扩展：WorkspaceInfo.HomeDir(json:"-"), CanonicalState.{Surface,HeightBudget,NoColor,HasExtensionStatus}(json:"-")
│   └── layout/
│       ├── ir.go             # 扩展：LayoutIR 几何/对齐/NoColor 字段、Span.Capsule
│       ├── path.go           # 新增：FormatSmartPath（分隔符边界 $HOME->~、跨平台路径归一化、4 风格、字素簇安全 4 级压缩）
│       ├── builder.go        # 重构：单次扣减、5 级单行渐进降级（严禁拆行）、ApplyVerticalBudget
│       └── segments.go       # 扩展：renderProject 接 smart path（ProjectDir>CWD>ProjectName）；renderDuration 隐藏<=0s & 1..59s -> Ns（隔离配额倒计时）；status/model 标 Capsule
├── port/
│   └── inbound.go            # 扩展：PreviewRequest.Theme
├── app/
│   ├── render_service.go     # 更新：DetectWidth 恒传 0、注入 HomeDir/NoColor/HeightBudget、Notice 后按宿主预留行调用 ApplyVerticalBudget
│   └── preview_service.go    # 更新：支持 req.Theme、注入样例深路径与 HomeDir、与 Render 走同源单次扣减
└── adapter/
    ├── inbound/
    │   ├── cli/root.go       # 扩展：preview --theme
    │   └── tui/              # 更新：theme.go(6 主题常量)、studio_forms.go(Sec4 theme.name)、studio_layout.go(Sec2 新边距/对齐/路径)、preview_dock.go(高度护栏+Env 透传)
    └── outbound/
        ├── emitter/
        │   ├── ansi/emitter.go   # 重构：真实 paddingLeft/paddingTop/rowGap、between/flow、NO_COLOR、capsule 背景与 [text] 降级、严禁超宽拆行
        │   └── uitree/           # 重构：color.go 改用 ExplicitName/ColorOverrideMask；emitter.go 段内 gap:0 分组 / 段间 gap:1 / 左右组 minGap+between|flow / col.gap=rowGap / capsule 降级
        ├── host/pi/normalizer.go # 扩展：解析 payload.surface / terminal_height / has_extension_status
        └── i18n/locales/*.json   # 同步 5 语（en/zh-CN/zh-TW/ja/ko）新增 TUI 键
adapters/pi/
├── state.ts                  # 扩展：toPayload 透传 surface、terminal_height、has_extension_status
└── extension.ts              # 传递当前 surface、终端高度与 footerData 第三方状态标记
schemas/config.schema.json    # 同步所有新增 layout.* / layout.path.* / theme.name 约束
```

### 2. 五级单行渐进降级与裁剪优先级

当单行 `requiredWidth > ContentWidth` 时按以下顺序逐级收敛（首次满足即停止）：
1. **L1 动态路径压缩（带 `>= 8` 列可读底线）**：若行含 `project`，计算同列其余段、分隔符、最小间距（若右栏非空）以及 `project` 自身 ` (+N)` 附加目录后缀的总占宽 `siblingW`，取 `availPathCols = ContentWidth - siblingW`、`pathBudget = min(configuredMaxLength, max(8, availPathCols))`（窄屏上限 `min(configuredMaxLength, 16)`）重新执行 `FormatSmartPath`。若 `availPathCols < 8`，路径先压缩至 `8` 列保可读性并因仍超 `ContentWidth` 自然升级至 L2（避免在未收缩 Git 前就把路径压成 2 列残片）。
2. **L2 Git 紧缩**：`git` 切紧缩态（分支截断 + 脏标记 `*`，省去 `[!N ↑M]` / `+add -del` / `wt` / `PR#N`），并立即重算 L1 路径预算（利用 Git 释放的列宽）。
3. **L3 进度条缩至 5 格**：行内所有进度条（`context`/`quota`/`cache`/`memory`）缩至 `NarrowBarWidth`（默认 `5`），次要配额桶退为纯百分比。
4. **L4 剥离次要括号与后缀**：剥离 `status` 模式后缀、`model` 思考强度/路线标签、`context` `(used/limit)`、`project` `(+N)`、`quota` 重置倒计时、`tokens` `(in↑ out↓)`、`speed` TTFT/均速、`cost` `(Today/Week)`、`tools` 限 1 芯片、`agents`/`tasks` 扩展明细，并重算 L1 路径预算。
5. **L5 低优段裁剪与终极安全夹紧**：按固定低优优先顺序逐段移除直至满足 `ContentWidth`：`session` → `environment` → `memory` → `custom:*` → `mcp` → `tasks` → `agents` → `duration` → `speed` → `tokens` → `cache` → `git` → `project` → `tools` → `quota` → `cost`；若剩余核心段仍超宽，先将行内 `between` 间距退让至 `1`，仍超宽则按字素簇安全截断并补 `…`（ASCII `.`），严格保证单行 `<= ContentWidth` 且永不拆行。

## ADDED Requirements

### Requirement: 动态四级路径智能压缩与 OSC-8 链接保真

`layout.FormatSmartPath` 与 `project` 段 SHALL 根据 `layout.path.{style,depth,maxLength}` 与当行动态剩余列宽，以字素簇安全列宽计算（`MeasureVisibleWidth`）执行家目录 `~` 替换与四级渐进路径压缩，并在 ANSI 终端保留指向原始完整目录的 OSC-8 `file://` 超链接（Codex `UiTree` 按协议降级为纯文本）。

- 路径来源优先级：`Workspace.ProjectDir` 优先，其次 `Workspace.CWD`，两者皆空回退 `Workspace.ProjectName`；跨平台将 `\` 归一化为 `/`，保留非 `$HOME` POSIX 绝对路径前导 `/` 与 Windows 盘符锚点（如 `D:`）。
- 家目录替换：仅在路径分隔符边界匹配 `HomeDir`（`raw == homeDir` 或 `strings.HasPrefix(raw, homeDir+"/")`），防止 `/Users/maverick2` 误替换为 `~2`；`HomeDir` 由上层经 `WorkspaceInfo.HomeDir`（`json:"-"`）传入，不持久化，领域层严禁调用 `os`。
- 风格语义：`basename` 仅取末级目录名；`tail` 取末 `depth` 级（默认 `2`，`1..10`）；`fish`（默认）保留首尾段、将全部中间目录缩写为首字素簇（以 `.` 开头的隐藏目录保留 `.` + 次字素簇如 `.w`）；`full` 从 `~` 替换后的完整路径出发。
- 四级预算压缩（上限 `cap = min(maxLength, dynamicBudget)`）：L0 完整命中 → L1 自左向右逐级缩写中间目录为首字素簇 → L2 折叠为 `<anchor>/…/<leaf>`（ASCII 用 `.`）→ L3 折叠为 `…/<leaf>` → L4 仅保 `<leaf>` 并在超长时按字素簇截断为 `<leaf_prefix>…`（始终优先折叠祖先保叶目录完整）。

#### Scenario: 四种路径风格、CJK/隐藏目录、家目录边界与超长叶目录 L4 截断

- **GIVEN** `HomeDir="/Users/maverick"` 与三组路径：① `/Users/maverick/workspace/项目中心/.worktrees/MDM`（`maxLength=24`）、② `/Users/maverick2/repo/MDM`（验证边界防误替换）、③ `/Users/maverick/workspace/very-long-service-directory-name`（`maxLength=16`）
- **WHEN** 对路径 ① 分别以 `fish`、`tail(depth=2)`、`basename`、`full`（预算 `40`/`16`/`10`/`6` 列）调用 `FormatSmartPath`，并对 ②、③ 调用 `FormatSmartPath` 及渲染 `project` 段
- **THEN** ① 中 `fish` 产出 `~/w/项/.w/MDM`（13 列且零 UTF-8 截断乱码），`tail(depth=2)` 产出 `.worktrees/MDM`，`basename` 产出 `MDM`，`full` 随预算依次呈 `~/workspace/项目中心/.worktrees/MDM`（L0）→ `~/w/项/.w/MDM`（L1）→ `~/…/MDM`（L2）→ `…/MDM`（L3）；② 不误替换为 `~2` 且保留前导 `/`；③ 因叶目录超 `16` 列跌入 L4 输出 `very-long-servi…`（精确 16 列）；ANSI 携带原完整路径 OSC-8 `file://` 链接，Codex `UiTree` 输出纯文本无 `file://`

#### Scenario: 宽屏 Row 1 动态剩余预算驱动 `full` 路径退阶且 L1 底线先触发 L2 Git 紧缩

- **GIVEN** `style="full"`、`maxLength=40`、`narrow.breakpoint=80`、路径 `/Users/maverick/workspace/company/apps/MDM`（`~` 替换后 30 列）、`ExtraDirCount=2`（` (+2)`）与长模型名、长 Git 分支及费用段
- **WHEN** 分别在 `140` 列、`104` 列与 `86` 列（均 `>= 80` 保持宽屏模式，携带 ` (+2)` 与完整 Git）下构建 Row 1 `LayoutIR`
- **THEN** `140` 列充裕时显示完整 `~/workspace/company/apps/MDM`；`104` 列行宽轻度受限时优先触发 L1 路径压缩（如 `~/w/c/a/MDM` 或 `~/…/MDM`，计入 ` (+2)` 宽度）并完整保留 Git 徽章；`86` 列下当扣除兄弟段与 ` (+2)` 后路径可用宽 `< 8` 列时，L1 守住 `8` 列可读底线并升级 L2 紧缩 Git，再借释放列宽展示可读路径而非把项目名压成 2 列残片

### Requirement: 六套内置主题库、显式覆盖标记与胶囊降级

`domain/config` 与双发射器 SHALL 提供 `default`、`tokyo-night`、`catppuccin-mocha`、`nord`、`minimal-mono`、`capsule` 六套内置 TrueColor 主题（与布局预设正交），默认保留全高 `█░` 与 ` │ ` 并完整兼容 `ascii`/`blocks`/`squares`/自定义 glyph；以显式配置标记区分未配置与显式覆盖，并为 `capsule` 主题在支持/不支持背景色的环境下提供等宽胶囊渲染与降级。

- 六套内置主题均支持按字段显式覆写 `theme.icons`、`theme.separator`、`theme.colors.<slot>`，以及工作区/宿主级逐层叠加。
- `ThemeSpec` 维护非序列化显式标记 `ExplicitName` 与可比较 10 槽 `ExplicitColors`（`ColorOverrideMask`）；`PresetProfile` 保持 `Theme.Name`/`Separator`/`Colors` 为零值，确保 `EffectiveTheme()` 精确区分默认继承与显式设定。
- `capsule` 主题仅对 Row 1 `status` 状态徽章与 `model` 名称启用 `Span.Capsule = true`（`Builder` 统一计入 `+2` 列宽）：ANSI 彩色下渲染带暗调背景色（`48;2;...`）的 ` <text> ` 并自闭合 `\x1b[0m`；`NO_COLOR` 非空、`TERM=dumb` 或 Codex `UiTree` 下降级为等宽 `[<text>]` 纯文本徽章。

#### Scenario: 切换 6 套主题、保留自定义 glyph 与单槽覆写继承

- **GIVEN** 分别配置 `theme.name` 为 6 套内置主题之一，并叠加 `metrics.default.barStyle="blocks"`、`theme.colors.model="#FF5500"` 与 `theme.icons="ascii"` 变体
- **WHEN** 经 `Builder` + `ansi.Emitter` 渲染
- **THEN** 6 套主题均输出对应 R5 调色板 TrueColor SGR 且默认保持 `█░` + ` │ `；显式 `theme.colors.model` 覆盖主题模型色而其余 9 槽保留主题值；`blocks` 输出 `▰▱`、`ascii` 强制退化为 `#-` 与 ` | ` 且不受主题切换破坏

#### Scenario: `capsule` 胶囊等宽预算与 `NO_COLOR`/Codex 优雅降级

- **GIVEN** 配置 `theme.name="capsule"`，在 `100` 列宽度下分别渲染普通 ANSI、`NO_COLOR=1` ANSI 与 Codex `UiTree`
- **WHEN** 检查渲染结果与每行可见列宽
- **THEN** 普通 ANSI 的 `status`/`model` 含 `48;2;` 背景 SGR、前后各 1 格内边距并以 `\x1b[0m` 闭合；`NO_COLOR=1` ANSI 不含任何 SGR 颜色码且将胶囊降级为 `[<text>]`；Codex `UiTree` 降级为粗体 `[<text>]` 文本节点且无非法背景属性；三者均严格满足列宽预算零溢出

## MODIFIED Requirements

### Requirement: 二维行左右编排与窄屏自适应覆盖（改自 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md`：单次扣减外边距、5 级单行渐进降级、统一垂直预算、三行均衡与时长去噪）

`layout.Builder`、`ansi.Emitter` 与 `RenderService`/`PreviewService` SHALL 执行全链路单次宽度扣减、真实外边距与顶部留白渲染、5 级单行渐进降级、确定性垂直预算控制、R5 三行均衡预设排布与会话时长去噪。

- **单次扣减与外边距**：`RenderService`（含 `RenderFallback`）向 `HostNormalizer.DetectWidth` 恒传 `0` 仅获取宿主净宽 `HostWidth`；`Builder.Build` 唯一执行 `ContentWidth = HostWidth - PaddingLeft - PaddingRight`（`HostWidth <= 20` 时夹紧边距至 `0`，否则保留至少 `20` 列内容区），并将 `HostWidth`/`ContentWidth`/`PaddingLeft`/`PaddingRight`/`PaddingTop`/`RowGap`/`AlignMode`/`MinGap`/`NoColor` 写入 `LayoutIR`。默认值：`paddingLeft=2`、`paddingRight=2`、`paddingTop=1`、`rowGap=0`、`alignMode="between"`、`minGap=4`；旧 `horizontalPadding > 0` 仅在对应侧新边距为 `nil` 时作回退。
- **对齐与 5 级单行渐进降级**：`between` 模式下左右段间保持 `>= MinGap` 空白（`flow` 模式以 `Separator` 顺排左对齐）；超宽时按 L1 路径（`>= 8` 列底线）→ L2 Git → L3 5 格柱 → L4 次要括号 → L5 低优段裁剪与终极截断逐级收敛至单行，`Builder` 与 `ansi.Emitter` 严禁将单行拆为多行或输出可见宽 `> HostWidth` 的行；`ansi.Emitter` 行首输出 `PaddingLeft` 空格、行末不补尾随空格，全空 `LayoutIR` 仍返回空输出不附空行。
- **三行均衡预设与窄屏 `speed`**：`full` 预设为 Row1 `Left:[status,model,context,project,git] Right:[duration,cost]`、Row2 `Left:[quota,cache,tokens] Right:[speed]`、Row3 `Left:[tools,agents,tasks,mcp] Right:[environment,session]`，`narrow.hideSegments` 默认 `["environment", "session"]`，80 列窄屏保留 Row2 右侧精简速率；`IsNarrow` 按 `HostWidth < Breakpoint` 判定。
- **确定性垂直预算**：`ApplyVerticalBudget` 在 `Notice != ""` 时无条件收敛 `PaddingTop` 至 `0`；在 `HeightBudget > 0` 且超 `maxHUDLines`（`HeightBudget >= 20` 取 `max(1, HeightBudget - hostReservedLines)`，`< 20` 取 `max(1, min(HeightBudget - hostReservedLines, HeightBudget/4))`）时严格依次收敛 `PaddingTop -> RowGap -> 裁剪末行`（`maxHUDLines >= 2` 时在 `Notice` 存在下保留 Row 0 与 `Notice`，`maxHUDLines == 1` 时仅保 Row 0）。
- **会话时长去噪**：`renderDuration` 在 `DurationSec <= 0` 时隐藏整段，`1..59` 秒显示 `<N>s`，`>= 60` 秒保持 `%dm`/`%dh%02dm`/`%dd`；配额重置倒计时独立格式化不受影响。

#### Scenario: 宽屏真实对称留白、单次扣减与全路径一致

- **GIVEN** 默认配置（`paddingLeft=2, paddingRight=2, paddingTop=1`）及一组 `COLUMNS=104`（Claude 净宽 `100`）、`WidthOverride=100`（Pi/CLI `--width`）与 `Preview(width=100)` 请求
- **WHEN** 分别渲染满载 3 行状态
- **THEN** 三条路径的 `LayoutIR` 均满足 `HostWidth=100`、`ContentWidth=96`（零重复扣减且无漏扣减）；ANSI 首行为空行（`paddingTop=1`），3 行正文均以精确 2 个空格开头、行末无尾随空格、每行可见宽 `<= 98 <= 100`，且左右段间距 `>= 4`

#### Scenario: 80 列窄屏与 45 列极端窄屏单行 5 级降级不拆行且保留 Row 2 精简速度

- **GIVEN** 含长路径、长分支、双配额、速度（`68 tok/s · TTFT 1.2s · avg 54`）、费用（含 `Today`）与活动计数的满载状态
- **WHEN** 在 `80` 列与 `45` 列下分别执行 `Builder.Build` + `ansi.Emitter.Emit`
- **THEN** `80` 列输出精确 3 行正文（含 Row 2 右侧精简 `68 tok/s`），绝不拆成 4+ 行正文，每行可见宽 `<= 78 <= 80`；`45` 列下经 5 级渐进降级与终极夹紧仍保持每行单行无拆行、可见宽 `<= 45`，且不丢失 Row 1 核心模型/上下文信息

#### Scenario: 矮终端垂直预算递进收敛、配置恢复 `Notice` 零跳高与会话时长边界

- **GIVEN** 配置 `paddingTop=1, rowGap=1` 的 3 行状态（`hostReservedLines=6`），以及 `DurationSec` 为 `0`/`1`/`45`/`60` 且携带 `ResetInSec=45` 配额桶的状态
- **WHEN** 分别在 ① 正常 24 行触发 `ErrConfigRecoveredFromUndo`、② 12 行矮分屏（`HeightBudget=12`）、③ 8 行极矮分屏（`HeightBudget=8`，含 `Notice`）及 ④ 四组 `DurationSec` 条件下渲染
- **THEN** ① `Notice` 将 `PaddingTop` 收敛为 `0` 防总高跳变；② `HeightBudget=12`（`maxHUDLines=3`）依次将 `PaddingTop` 与 `RowGap` 收敛至 `0` 完整保住全部 3 行正文；③ `HeightBudget=8`（`maxHUDLines=2`）收敛间距并裁剪末行，保住 Row 0 与 `Notice` 共 2 行；④ `DurationSec=0` 隐藏、`1`/`45` 输出 `"1s"`/`"45s"`、`60` 输出 `"1m"`，配额重置倒计时格式完全不受影响

### Requirement: LayoutIR 到 Codex UiTree 发射与四项硬上限保障（改自 `.spec-dev/2026-12-07-04-codex-mcp-adapter/spec/codex-mcp-adapter-design.md`：三层间距、显式主题覆写标记与胶囊降级）

`uitree.Emitter` SHALL 将扩展后的 `LayoutIR` 序列化为符合 Codex `statusline.d.ts` 的合法 JSON `UiTree`，并同步落实三层间距、显式主题覆写颜色解析与 `capsule` 降级，同时无条件维持版本门控与四项硬上限。

- **三层间距与对齐**：① 段内多样式 run 包裹进 `row(gap:0)` 保留精确段内空白与双色进度条零缝隙（单 run 直接内联以省节点）；② `leftRow`/`rightRow` 段间保持 `row(gap:1, wrap:"wrap")` 并修剪分隔符外围空格（如 `"│"`）；③ `AlignMode=="between"` 时左右双组用 `row(gap:ir.MinGap, justify:"between", wrap:"wrap")`，`AlignMode=="flow"` 时合并为单 `row(gap:1, wrap:"wrap")`；多行在 `SupportsCol(HostVersion)==true` 时发射根 `col(gap:ir.RowGap)`，旧版继续降级为根 `row(gap:3, wrap:"wrap")` 且树中绝不含 `col`；不伪造空白文本叶子模拟外部 `paddingLeft`/`paddingTop`。
- **显式主题覆写颜色解析**：仅当 `!theme.ExplicitName && !theme.ExplicitColors.Has(role)` 时映射 Codex 原生语义色（`status-model`/`status-path`/`status-branch`/`status-metadata`/`accent`/`green`/`yellow`/`red`/`primary`）；一旦 `ExplicitName==true` 或对应色槽 `ExplicitColors.Has(role)==true`，即输出标准化合法 Codex 色或 `#RRGGBB`（即使该色值恰好与默认主题相同）。
- **胶囊与安全边界**：`Span.Capsule==true` 降级为粗体 `"[<text>]"` 文本节点；`file://` 链接降级为普通 `text`（仅放行 `http(s)`）；继续强制保证 `JSON <= 65536B`、`非空节点 <= 256`、`深度 <= 16`、`叶子 UTF-8 <= 16384B`。

#### Scenario: Codex 三层间距、`flow` 模式、显式同值颜色覆写与版本门控

- **GIVEN** 包含双色进度条、多样式 `ctx`/`git` 段、右锚点 `duration · cost` 与 `RowGap=1, MinGap=4` 的 2 行 `LayoutIR`
- **WHEN** 分别以 ① 未设 `theme.name` 但显式覆写 `theme.colors.model="#7aa2f7"`（与 `default` 同值）、② 显式 `theme.name="tokyo-night"` + `AlignMode="flow"`、③ `HostVersion="0.173.9"` 调用 `uitree.Emitter.Emit`
- **THEN** ① 仅 `model` 输出 `"#7AA2F7"` 而其余未覆写槽位保持 `status-path`/`status-branch` 等语义色，外层双栏 `gap==4, justify=="between"`，根 `col.props.gap==1`；② 全部色槽输出 `tokyo-night` 对应 `#RRGGBB` 且无 `justify:"between"`；③ 不含 `col` 节点且全树经 `MeasureTree` 验证满足四项硬上限

### Requirement: Pi 零依赖薄扩展、默认 Footer 槽位切换与防超宽崩溃保护（改自 `.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md`：槽位感知留白与高度元数据透传）

Pi 扩展（`adapters/pi/`）与 `host/pi` 归一化器 SHALL 透传当前挂载槽位（`surface`）、可选终端高度（`terminal_height`）与第三方状态栏占用标志（`has_extension_status`），使 Daemon 侧统一执行槽位感知留白与垂直预算，同时保持同步 `render(width)` 零阻塞、逐行 `truncateToWidth` 防崩溃与合法空帧清除契约。

- `surface=="footer"` 默认应用完整 `paddingLeft=2, paddingRight=2, paddingTop=1`，当 `has_extension_status==true` 且 `len(Rows)+noticeRows+1 >= 4` 时垂直预算自动收敛 `paddingTop` 至 `0` 防总高膨胀至 5 行；`surface=="below"` 或 `"above"` 在未显式配置 `hostOverrides.pi.layout.paddingTop` 时默认抑制 `paddingTop` 为 `0`（保留左右 `2` 格缩进），显式配置 `hostOverrides.pi.layout.paddingTop` 时以显式值为准。
- `adapters/pi/extension.ts` 保持 1:1 透传 Daemon 返回的 `lines[]`（含空帧 `lines:[]` 清空旧缓存），不在 TS 端叠加重复缩进或硬编码空行。

#### Scenario: Pi `footer`/`below`/`above` 槽位留白、第三方 `setStatus` 收敛与显式宿主覆写

- **GIVEN** 连接真实 Companion Daemon 的 Pi 扩展，终端宽 `80` 列
- **WHEN** 依次在 ① 默认配置 `footer`（无第三方状态）、② `footer` 叠加第三方 `setStatus`（`has_extension_status=true`）、③ `below` 与 `above` 槽位、④ 配置 `hostOverrides.pi.layout.paddingTop=1` 的 `below` 槽位下执行渲染
- **THEN** ① 首行为顶部留白空行、正文 2 格左缩进且每行 `visibleWidth <= 80`；② 自动抑制顶部空行（总高 3 行 HUD + 1 行第三方状态 = 4 行不跳高）；③ `below` 与 `above` 均不含顶部空行且保留 2 格左缩进；④ 显式 `hostOverrides.pi.layout.paddingTop=1` 生效恢复顶部空行；收到 `{ok:true, lines:[]}` 时立即清空返回 `[]`

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`：新增排版/路径/主题全链路契约）

`domain/config` 与 `schemas/config.schema.json` SHALL 将全部 `#3` 新增字段完整纳入稀疏校验、CLI `set/unset` 键白名单、最小化 RFC 6901 `DiffProfile`、深拷贝 `CloneProfile`、安全合并 `ApplyGlobalProfile`/`MergeWorkspaceOverlay`/`WithHostOverride` 与嵌入 JSON Schema，并保持旧 `layout.horizontalPadding` 向后兼容回退。

- 合法范围：`layout.paddingLeft`/`paddingRight` `0..20`、`layout.paddingTop` `0..4`、`layout.rowGap` `0..2`、`layout.alignMode` `"between"|"flow"`、`layout.minGap` `1..16`、`layout.path.style` `"basename"|"tail"|"fish"|"full"`、`layout.path.depth` `1..10`、`layout.path.maxLength` `8..120`、`theme.name` 六套内置主题名之一（均支持 `hostOverrides.<host>.*`）。
- 指针零值保真：显式 `paddingLeft: 0` / `paddingTop: 0` / `rowGap: 0` 在 `CloneProfile`、`MergeWorkspaceOverlay`、`WithHostOverride` 与 `DiffProfile` 中严格区分于 `nil`（未设置），绝不回退为默认值或被静默删除。

#### Scenario: 显式零边距往返保真、旧 `horizontalPadding` 兼容与非法值拒绝

- **GIVEN** 全局配置含旧字段 `layout.horizontalPadding: 4`，工作区覆盖 `layout.paddingLeft: 0` 与 `theme.name: "nord"`，以及一组非法输入（`layout.paddingTop: 9`、`layout.alignMode: "center"`、`theme.name: "unknown"`、`layout.path.maxLength: 3`）
- **WHEN** 依次执行合并、往返 `DiffProfile` 与 `ValidateProfile` / `ValidateAndCoerceSet`
- **THEN** 合并后生效 `paddingLeft=0`（不被 `4` 覆盖）、`paddingRight=4`（回退旧字段）、`theme.name="nord"`；`DiffProfile` 对显式 `0` 产出 Set 操作而非 Remove；所有非法输入均返回明确校验错误且不改写磁盘

### Requirement: 全屏图形化 TUI 配置工作室（`agent-hud config`）（改自 `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`：6 套主题切换与新边距/对齐/路径表单联动）

TUI Config Studio SHALL 在 Section 4 暴露 `theme.name` 6 套内置主题切换器、在 Section 2 暴露新边距/对齐/路径配置项，经 `DiffProfile` 与乐观锁无损保存至 JSONC，并维持 `PreviewDock` 高度护栏与 `NO_COLOR`/`HOME` 环境透传。

- Section 4 字段 0 为 `theme.name`（循环 6 套主题，实时刷新顶部双宽/`UiTree` 预览与未覆写色槽色块），其余 `icons`/`separator`/10 色槽顺延并保持单槽显式覆写与恢复能力。
- Section 2 暴露 `paddingLeft`/`paddingRight`/`paddingTop`/`rowGap`/`alignMode`/`minGap` 与 `path.{style,depth,maxLength}`（取代旧 `horizontalPadding` 控件），编辑显式 `0` 经 `DiffProfile` 精准落盘且不丢失其他无关配置；`PreviewDock` 透传 `m.opts.Env` 并确保 AltScreen 输出总行数恒 `== H`、底栏固定在 `H-1`、每行宽 `<= W`。

#### Scenario: TUI 切换内置主题与显式零边距实时预览并无损保存

- **GIVEN** 带手写注释的 `config.jsonc` 及真实 `PreviewService` / `ConfigService` 装配的 TUI Studio（终端尺寸 `120×36` 与矮屏 `90×24`）
- **WHEN** 在 Section 4 切换 `theme.name` 至 `catppuccin-mocha`，切至 Section 2 将 `paddingLeft` 调至 `0`、`path.style` 调至 `full`，按 `Ctrl+S` 保存
- **THEN** 顶部预览实时刷新为 `catppuccin-mocha` 配色与左零边距；全程输出行数 `== H`、每行宽 `<= W`；磁盘 `config.jsonc` 100% 保留原注释并精准写入 `theme.name="catppuccin-mocha"`、`layout.paddingLeft=0` 与 `layout.path.style="full"`

### Requirement: 统一 CLI 渲染、预览、绑定与诊断（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`：扩展 `preview --theme`、五语新增键对齐与架构门禁继承）

CLI 入口、嵌入五语词典与架构测试门禁 SHALL 完整继承 `#2` 已冻结的 `render`/`preview`/`wire`/`doctor`/`sync` 契约，扩展 `agent-hud preview --theme <name>` 参数与样例深路径展示，并保持五语词典 100% 键对齐与 `internal/arch_test.go` / `pi_embed_arch_test.go` 全绿。

- `agent-hud preview` 新增 `--theme <name>`（合法值为 6 套内置主题，非法值返回退出码 `2`），样例状态含深层路径与 `HomeDir` 以便直观预览路径压缩与主题效果。
- 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 同步所有新增 TUI 主题/边距/路径翻译键；`internal/domain/...` 严格保持零 IO 与零 `init()`，`CGO_ENABLED=0` 六平台交叉编译不受破坏。

#### Scenario: CLI `preview --theme` 合法/非法校验、五语键对齐与六边形架构门禁

- **GIVEN** 隔离临时目录环境下的 CLI 与全量嵌入五语词典
- **WHEN** 依次执行 `agent-hud preview --theme tokyo-night --width 120`、`agent-hud preview --theme tokyo-night --host codex --format uitree`、`agent-hud preview --theme invalid`，并运行五语键一致性与 AST 架构测试
- **THEN** `tokyo-night` ANSI 预览退出 `0` 且含对应 TrueColor 序列与压缩路径，`uitree` 预览输出 `tokyo-night` `#RRGGBB` 合法 `UiTree` JSON，`--theme invalid` 退出 `2`；五语词典键集合 100% 相等且 `TestASTArchitectureBoundaries` 与 `TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` 均通过
