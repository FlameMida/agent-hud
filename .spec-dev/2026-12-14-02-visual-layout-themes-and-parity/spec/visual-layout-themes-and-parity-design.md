# 视觉排版、多主题体系与四端一致性（visual-layout-themes-and-parity）设计

## 目标与成功标准

> 原始需求：见总路线图 [.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md](../../roadmaps/2026-12-13-01-agent-hud-v2.md)（子项目 `#3 visual-layout-themes-and-parity`，对应原始需求 `#0`、`#7` 及后续视觉澄清）。

以用户已确认的视觉定稿 `final-hud-v2-r5` 为目标，重构 `agent-hud` 的排版预算、外边距、路径压缩、多主题与多宿主发射链路：在 `LayoutIR` 统一承载真实宽度、外边距、垂直预算与显式主题覆写标记，消除双处扣减与超宽拆行抖动，并实现 Claude Code、Antigravity CLI（`agy`）、Pi 与 Codex CLI 四端视觉与布局能力对齐。

**成功标准**：
1. 宽度单次扣减与真实外边距落地：四宿主 `HostNormalizer.DetectWidth` 取消对已知正宽度的 `20` 列人工抬升（仅未知宽度回退 `120`；Claude 扣框架 `4` 列后 `<= 0` 返回不可用哨兵 `-1` 触发空帧），`RenderService`（含 `RenderFallback`）恒传 `horizPadding=0` 取宿主容器净宽 `HostWidth`（保留接口签名与直调 `DetectWidth(..., pad)` 单测契约）；唯一有效 Profile 经单入口解析后，由 `layout.Builder` 唯一执行 `ContentWidth = HostWidth - PaddingLeft - PaddingRight`（默认 `paddingLeft=2, paddingRight=2, paddingTop=1, rowGap=0, alignMode="between", minGap=4`），`ansi.Emitter` 真实输出左缩进与顶留白且每行可见宽严格 `<= HostWidth`；`Render`、`RenderFallback`（按 `(hostID, canonicalCWD, configPath)` 有界缓存隔离工作区）、`Preview`、`Daemon` 与 `MCP` 全路径一致。
2. 5 级单行渐进降级与双约束垂直预算：`Builder` 以独立降级状态（不复用旧 `narrow`/`compact` 二态）在任何宽度下严格按「L1 动态路径压缩（`>= 8` 列预算底线）→ L2 Git 紧缩 → L3 进度条单调缩小至 `min(current, NarrowBarWidth)` → L4 剥离次要括号/后缀 → L5 保护 Row2 右锚点 `speed` 与 Row1 核心段最低预算的低优裁剪与终极截断」收敛至单行，严禁拆行或终端软折行；`ApplyVerticalBudget` 同时施加“相对正常帧稳定零跳高”与“终端硬高度上限”，依次收敛 `PaddingTop -> RowGap -> 裁剪末正文行` 且安全处理纯 `Notice` 帧；`full` 预设对齐 R5 三行均衡右锚点（80 列窄屏保留 Row2 右侧精简速率）；会话 `duration` 对 `<=0s` 隐藏、`1..59s` 显示 `<N>s`（隔离配额倒计时），且 MCP 正确将合法空 `UiTree`（`null`）纳入获胜门清除旧帧。
3. 4 级路径智能压缩与安全 OSC-8 生效：`layout.path`（`style`: `basename`/`tail`/`fish`/`full` 默认 `fish`，`depth` `*int` 默认 `2`，`maxLength` `*int` 默认 `24`）经纯领域零 IO 逻辑（通过非空非根 `WorkspaceInfo.HomeDir` 按路径分隔符边界执行 `$HOME -> ~`，完整支持 POSIX 根、Windows 盘符与 UNC 锚点）与行剩余列宽联动执行字素簇安全四级压缩；ANSI 出站适配器完成 `file://` URI 百分号编码（空格/`#`/`?`/`%` 与 Windows 盘符），非法目标降级纯文本，Codex 保持纯文本。
4. 6 套内置主题与显式覆写标记生效：`theme.name` 支持 `default`/`tokyo-night`/`catppuccin-mocha`/`nord`/`minimal-mono`/`capsule`（全部采用 R5 TrueColor 调色板、默认保留全高 `█░` 与 ` │ ` 并兼容 `ascii`/`blocks`/`squares`/自定义 glyph）；以 `ExplicitName` + 10 槽 `ColorOverrideMask` 取代 `DefaultTheme()` 值判等；`capsule` 在 ANSI 渲染统一计宽（`+2` 列）的着色胶囊徽章（`status`/`model`），空间不足 `<3` 列时先剥胶囊再截断，`NO_COLOR`/`TERM=dumb`/Codex 下等价降级 `[text]`。
5. 四端能力对齐与配置链路完整：Pi 扩展维护 `(width, height, surface, hasVisibleExtensionStatus)` 复合布局状态并透传白名单显示环境（`NO_COLOR`/`TERM`/`HOME`/`USERPROFILE`/`LINES`），`footer` 完整留白、`below`/`above` 默认抑制 `paddingTop`（显式 `hostOverrides.pi.layout.paddingTop` 优先）；Codex `UiTree` 落地三层间距、显式覆写颜色、结构化裁剪（连带分隔符整段裁剪、真实末尾追加省略号、字素簇截断）并守四项硬上限与旧版 `row(wrap)` 兼容；`config` 全链路（含 `ConfigService.Get` 生效值保真、非递归 Schema、CLI `preview --theme`、TUI Section 2/4 表单与恢复继承、`PreviewDock` 物理高度与折行截断、5 语词典、`internal/arch_test.go`）100% 打通。

## 非目标

- **不包含 Agent 内置无头生命周期命令重构**：`/agent-hud <init|config|doctor|uninstall|sync>` 的四端 Skill、无头 `--json` 命令引擎与多步可恢复卸载归属 `#4 agent-native-lifecycle-and-commands`。
- **不改变 `#1`/`#2` 数据采集、配额仲裁、速度测算与计费账本逻辑**：不修改 `CostResolver`、`CostLedger v2`、配额合并仲裁、`renderSpeed` 的实测/估算（`~`）口径与宽/窄文本格式，以及 `#1` 消歧后的活动计数格式 `tools×N · mcp×M · agents×K`。
- **不新增第 11 个可配置颜色槽**：进度条空轨继续复用 `RoleSeparator` 语义槽，保持 10 个语义颜色槽契约稳定。
- **不在 Codex `UiTree` 中伪造空白外边距节点或引入非协议属性**：不输出 `statusline.d.ts` 未定义的 `padding`/`background` 字段，不输出 `file://` 或可执行点击链接；因 Codex MCP 快照当前无实时终端尺寸字段（`BaseEnv["COLUMNS"]`/默认 `120`），Codex 一致性以逻辑 `LayoutIR` 预算、原生布局属性、版本门控（旧版 `row(wrap)` 为宿主侧呈现例外）及四项硬上限为准，不宣称未收到实时缩放事件时的宿主端像素级单行同步。
- **不可接受的结果（对应下方 Scenario 验证）**：
  - 任一 ANSI 渲染行可见列宽超过 `HostWidth`（含 `<20` 列极窄终端）、或单行超宽被拆为多行导致挤压/遮挡宿主底栏；
  - `horizontalPadding` 与 `paddingLeft`/`paddingRight` 重复扣减、`WidthOverride > 0` 跳过边距扣减、或 `WithHostOverride` 重复应用导致 CLI 参数被宿主配置覆写；
  - `RenderFallback` 跨工作区借用其他工作区的视觉配置，或共享 Daemon 下 `NO_COLOR`/`TERM`/`HOME`/`LINES` 跨 Pi 窗口串用；
  - Codex MCP 将合法空 `UiTree`（`null`）误判失败导致永久回放陈旧帧或吞掉 `Commit`；
  - 修改 `duration` 导致配额重置倒计时格式回归；
  - 显式设置与 `default` 同值的颜色槽时 Codex 误退回语义色；
  - `capsule` 宽度未计入截断导致行尾溢出、或截断破坏 `\x1b[0m`/OSC-8 闭合；
  - `internal/domain/...` 引入 `os`/`net/url` 等禁止包或 `func init()` 破坏 `internal/arch_test.go`；
  - 5 语词典键集合不一致，或 TUI 保存配置丢失 `#3` 任意字段/显式 `0` 边距，或 Studio/Wizard 在长 `UiTree` JSON / 大间距下突破物理高度 `H`。

## 关键决策

- **视觉定稿交接与已知差量（用户明确决定）**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
|---|---|---|---|---|---|
| `assets/final-hud-v2-r5.html`（来源 `.spec-dev/visual/16277-1797143350/content/final-hud-v2-r5.html`，SHA-256 `664b410e1a6ae8d61d8b82c0e95803329a72ab94d567e01fdcb385d99f47b10d`，独立内联单文件无外链） | 4 宿主（Claude/Agy 订阅 & API/Codex/Pi）× 宽屏 140 列 & 窄屏 80 列 × 运行中/5s 保留/清除/配置降级态 × 6 主题 × 4 路径风格 | Go 1.27 `CGO_ENABLED=0` 六边形架构 + `uniseg` 东亚宽列宽 + 等价演示（终端字体像素存在模拟器级差异）；完整组件映射表、已知视觉差量清单与还原要点见 [final-hud-v2-r5-mapping.md](assets/final-hud-v2-r5-mapping.md) | 采纳边距 C（`2/2/1/0`）、`between` + `minGap=4`、三行右锚点、`█░` + ` │ `、6 套 R5 TrueColor 主题、4 级路径压缩与 5 级单行降级；全部已知差量（含 `#1` `tools×N`、`#2` `speed` 格式、空轨复用 `RoleSeparator`、Go 字素列宽与 `.w` 隐藏目录规则、`Notice` 零跳高算法）均已登记于映射表与下方 Requirements | 原型中模型、配额、速度、费用、5s 倒计时与点击展开抽屉均为前端静态演示数据；真实数据由宿主 Normalizer、Transcript/Rollout/Hook 采集器、计费与配额引擎提供 | 路线图 `2026-12-13-01-agent-hud-v2.md` 记录用户确认 `final-hud-v2-r5` 通过 + 本轮 4 题逐题确认 |

- **单入口有效 Profile 解析与 `default` 主题/显式覆写标记（用户明确决定；单入口解析与 `ConfigService.Get` 兼容为代理选择）**：
  - `default` 及另 5 套主题全部采用 R5 策展 TrueColor 调色板并默认保留全高 `█░` 与 ` │ `。
  - `PresetProfile` 保持 `Theme.Name == ""`、`Theme.Separator == ""` 与 `Theme.Colors` 为零值，由 `EffectiveTheme()` 填充所选 `ThemePreset(name)` 并写入非序列化 `ExplicitName bool` 与可比较 10 槽值类型 `ExplicitColors ColorOverrideMask`（`domain/config` 仅以纯槽位名方法查询，绝不反向导入 `domain/layout`）。Codex `uitree/color.go` 仅在 `!theme.ExplicitName && !theme.ExplicitColors.Has(slot)` 时映射原生 `status-*` 语义色；一旦用户显式设置 `theme.name`（含 `"default"`）或显式设置某 `theme.colors.<slot>`，即透传标准化 `#RRGGBB` / 合法色。
  - **单入口解析契约**：`config.ResolveForHost(base, hostID)` 按严格顺序 `preset → global → workspace → hostOverride` 一次性展开，记录 `PiPaddingTopExplicit bool`（判断 `hostOverrides["pi"].Layout.PaddingTop != nil`）并清空结果上的 `HostOverrides = nil`，再叠加 CLI 显式覆写（如 `preview --theme/--preset/--icons/--locale`）。`RenderService`、`PreviewService`、`Builder.Build`、`EffectiveRows` 与 `Emitter` 均消费同一份已解析 Profile，彻底消除二次 `WithHostOverride` 导致 CLI 主题与 Builder 分裂。
  - **`ConfigService.Get` 契约保真**：`ConfigService.Get` 保留既有生效值读取语义，在序列化输出副本上补齐有效 `Theme`（`Name`/`Icons`/`Separator`/`Colors`）与 `Layout`（`PaddingLeft`/`PaddingRight`/`PaddingTop`/`RowGap`/`AlignMode`/`MinGap`/`Path`）默认值；该展示副本严禁回流至配置合并或显式标记推断。详见 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md)。
- **宽度真实契约、双约束垂直预算与宿主隔离（用户明确决定；极窄哨兵、双约束公式与分作用域缓存为代理选择）**：
  - **真实宽度契约**：4 个 `HostNormalizer.DetectWidth` 仅在宽度未知（无 `terminal_width` 且无 `COLUMNS`）时使用默认 `120`；已知正宽度下取消 `min 20` 人工抬升（仍保留对传入非零 `horizPadding` 的兼容扣减以保既有直调单测）；Claude 扣框架 `4` 列后若 `<= 0` 返回哨兵 `-1`（`Builder`/`Emitter` 视 `< 0` 为无可用列直接输出空帧，严格区分 `0` = 无宽度限制）。`RenderService`（含 `RenderFallback`）向 `DetectWidth` 恒传 `0`，唯一边距扣减与极窄夹紧（`HostWidth <= 20` 时 `padL=padR=0`，否则保至少 `20` 列内容区）集中在 `Builder.Build`。
  - **双约束垂直预算 `layout.ApplyVerticalBudget(ir *LayoutIR, heightBudget int, hostReservedLines int, hasVisibleExtensionStatus bool)`**：
    - 设 `bodyRows = len(ir.Rows)`、`noticeRows = 1`（`strings.TrimSpace(ir.Notice) != ""` 时，否则 `0`）、`extRows = 1`（`hasVisibleExtensionStatus` 时，否则 `0`）。
    - **物理高度**：`physicalHeight(top, gap, rows, notice) = top + rows + notice + max(0, rows+notice-1)*gap + extRows`（当 `rows+notice == 0` 时，HUD 自身占 `0` 行）。
    - **稳定零跳高上限**：当 `bodyRows > 0 && (noticeRows > 0 || extRows > 0)` 时，`normalHeight = configuredTop + bodyRows + max(0, bodyRows-1)*configuredGap`，施加 `targetMax = min(targetMax, max(1, normalHeight))`；当 `bodyRows == 0`（纯 `Notice` 帧）时直接令 `ir.PaddingTop = 0, ir.RowGap = 0` 且不受 `normalHeight=0` 误删。
    - **终端硬高度上限**：当 `heightBudget > 0` 时，按宿主预留 `hostReservedLines`（`claude=6`、`agy=6`、`pi(footer)=6`（`extRows` 已单独计入不重复扣）、`pi(below|above)=8`、`codex=0`）计算：`heightBudget >= 20` 取 `hardMax = max(1, heightBudget - hostReservedLines)`；`heightBudget < 20` 取 `hardMax = max(1, min(max(1, heightBudget - hostReservedLines), max(1, heightBudget/4)))`，并施加 `targetMax = min(targetMax, hardMax)`。
    - **确定性收敛序**：当 `physicalHeight > targetMax` 时，严格依次 ① 递减 `ir.PaddingTop` 至 `0` → ② 递减 `ir.RowGap` 至 `0` → ③ 从底部逐行裁剪 `ir.Rows`（有 `Notice` 且 `targetMax - extRows >= 2` 时保留 `ir.Rows[0]` 与 `ir.Notice`；若 `len(ir.Rows) > 0 && targetMax - extRows <= 1` 则仅保留 `ir.Rows[0]` 并省略 `ir.Notice`；若 `len(ir.Rows) == 0` 则保留 `ir.Notice` 绝不越界访问 `ir.Rows[0]`）。
  - **Pi 布局状态同步与共享 Daemon 环境隔离**：Pi `adapters/pi/extension.ts` 维护四元组布局状态 `(width, height, surface, hasVisibleExtensionStatus)`，其中 `hasVisibleExtensionStatus` 与实际渲染共用同一 `sanitizeSingleLine` 非空判定（而非 `statusMap.size > 0`），`height` 按 `activeTui?.terminal?.rows > stdout.rows(isTTY) > env.LINES > 0` 采样；四元组任一变化均触发防抖重绘并丢弃旧布局代次的迟到响应；`lines:[]` 清空 `cachedLines` 而第三方可见 `setStatus` 仍独立显示。Pi `client.ts` 每次 `render` 请求透传严格白名单显示环境 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}`（客户端未设的键发送显式 `""` 以覆盖 Daemon 启动环境继承值，严禁透传整份 `process.env`）。
  - **MCP 合法空帧与分作用域 `RenderFallback` 缓存**：
    - `mcp/server.go` 区分合法空 `UiTree`（`err == nil && bytes.Equal(trimmed, []byte("null"))`）与错误/超时：合法 `"null"` 进入原子获胜门，更新该线程缓存清除旧帧并执行 `Commit()`，仅真实错误/非法 JSON/超时进入 `degradeFrame`。
    - `RenderService` 以有界（上限 `32`）LRU 内存表 `lastKnownProfiles[scopeKey]`（`scopeKey = hostID + "\x00" + canonicalCWD + "\x00" + configPath`）取代全局单原子指针，仅在直接 `Render` 或 `PrepareRender` 获胜 `Commit()` 时写入，未命中回退内存 `PresetProfile("full")`，零磁盘 IO 且彻底消除跨工作区视觉串味与被放弃请求污染。
- **跨平台路径、安全 OSC-8 URI、`capsule` 统一截断与 Codex 结构化裁剪（代理选择）**：
  - `FormatSmartPath` 仅当规范化并剥除尾分隔符后的 `HomeDir` 非空且不等于 `"/"` 时按分隔符边界替换为 `~`；支持 POSIX 根 `/`、Windows 盘符 `D:` 与 UNC `//server/share` 锚点。`SpanLink` 保留原始绝对路径目标，`ansi/sanitizer.go`（位于 `adapter` 层，可安全使用 `net/url`）执行 `file://` URI 百分号编码（空格/`#`/`?`/`%` 与 Windows `file:///D:/...`），遇控制符或无法解析目标降级为普通文本；Codex 保持本地路径纯文本。
  - `SpanVisibleWidth(sp)` 在 `Builder` 测量、截断与 `ansi.Emitter` 最终保护三处完全共用（`sp.Capsule` 计 `MeasureVisibleWidth(sp.Text) + 2`）。剩余可用列 `< 3` 时先取消 `sp.Capsule = false` 再按字素簇截断纯文本，随后再包裹 SGR/OSC-8 保证 `\x1b[0m` 自闭合。明确“行末无尾随空格”指不输出未着色的 `PaddingRight` 填充空格（行末胶囊自身的着色 1 格内边距属于徽章本体）。
  - `uitree/emitter.go` 与 `uitree/limits.go`：段内多 run 包裹在 `row(gap:0)` 且**严禁对段内 run 执行 `strings.TrimSpace`**（保 `"ctx "` + `"███"` + `" 10%"` 精确空格），仅修剪段间分隔符外围空格（空白分隔符退为省略节点由 `gap:1` 承载）；为树节点标记容器角色（`root`/`side`/`segment`/`bar`），使 `dropLastLeafOrRow` 连带相邻分隔符整段裁剪、`findEllipsisRow` 仅向末尾保留行追加省略号、`truncateUTF8Bytes` 按 `uniseg` 字素簇边界截断不撕裂 Emoji/ZWJ。
- **配置 Schema、`*int` 存在性校验与 TUI 交互完善（用户明确决定 + 代理工程细化）**：
  - `layout.paddingLeft`/`paddingRight`（`*int`, `0..20`, 默认 `2`）、`layout.paddingTop`（`*int`, `0..4`, 默认 `1`）、`layout.rowGap`（`*int`, `0..2`, 默认 `0`）、`layout.alignMode`（`"between"|"flow"`, 默认 `"between"`）、`layout.minGap`（`*int`, `1..16`, 默认 `4`）、`layout.path.{style,depth,maxLength}`（`style`: `"basename"|"tail"|"fish"|"full"` 默认 `"fish"`；`depth` `*int`, `1..10` 默认 `2`；`maxLength` `*int`, `8..120` 默认 `24` —— 使用 `*int` 使手写 `0` 被严格拒绝而非视作未设置）。旧 `layout.horizontalPadding`（`0..20`）继续合法，仅在对应侧新边距为 `nil` 且 `> 0` 时作回退。
  - `jsonc/store.go` 在剥离工作区 `customSegments` 后直接校验原始安全覆盖层（不经只复制正值的合并函数过滤），防止非法零/负值被静默吞掉；`schemas/config.schema.json` 为 `hostOverrides` 定义不含 `hostOverrides` 的 `$defs/hostOverrideProfile` 消除与运行时校验的递归分歧。
  - TUI Config Studio Section 4 主题选择器包含 `inherit`（未配置，Codex 保持原生语义色）+ 6 套显式主题，且 Section 2/4 所有新字段均支持单字段恢复继承（`Backspace`/`u`）；Section 2 设置区使用声明式字段描述表统一焦点/上下限/重置，避免与行增删热键 `+/-` 冲突；`PreviewDock.CycleCompactTab()` 同步更新 `d.Format`；`StudioModel`/`WizardModel` 先计算物理高度预算再渲染 `PreviewDock`，对单行 `UiTree` JSON 按 `innerW-2` 可见列硬折行并把 `... (truncated)` 计入限高，同时对 `Wide 120` 按真实 `120` 列渲染并在容器窄于 120 时水平裁剪（或显式标注渲染宽度）保双宽验证有效。
- **既有断言迁移完整清单（代理选择）**：实施时同步更新以下被 `#3` 显式取代的旧测试断言：`cli/render_cli_test.go`（默认 `\x1b[93m` → TrueColor `#e0af68` 与首行顶空行）、`cli/preview_cli_test.go`（含 `paddingTop=1` 行数与 `full(80)` 单行不拆行）、`cli/doctor_cli_test.go:54`（`compact` 含 `paddingTop=1` 为 3 行）、`app/preview_draft_and_inspect_test.go:77`（拆分模块存在性宽屏断言与窄屏降级断言）、`layout/builder_test.go`（用真实 `ansi.Emitter` 替代旧模拟拼接辅助函数，75 列单行降级替代拆行、窄屏 `full` 保留 Row2 `speed`）、`uitree/emitter_test.go`（显式标记替代改 `DefaultTheme()` 值判等）、`uitree/spacing_test.go`（段内 `gap:0` 保留内空格与段间 `gap:1`）、`tui/review_fixes_test.go`（Section 4 索引偏移）、`i18n/translator_test.go:145`（必需键由旧 `tui.field.horizontal_padding` 迁移为新 Section 2/4 键，同时保留配置层 `horizontalPadding` 兼容）。

## 方案设计

### 1. 六边形分层变更全景

```text
internal/
├── domain/
│   ├── config/
│   │   ├── themes.go         # 新增：6 套 R5 TrueColor 主题、ThemePreset(name)、ThemeNames()、ColorOverrideMask（纯槽位名查询，零反向依赖 layout）
│   │   ├── profile.go        # 扩展：LayoutSpec(6新字段+PathSpec *int)、ThemeSpec(Name+显式标记+Capsule)、ResolveForHost 单入口解析（含 PiPaddingTopExplicit）
│   │   ├── presets.go        # 更新：full 三行右锚点 + narrow.hideSegments=["environment","session"]；Theme 保留空 Name/Separator/Colors
│   │   ├── validate.go       # 扩展：全量新字段稀疏/存在性校验（拒 path.depth=0 / path.maxLength=0）、白名单与 coerce
│   │   ├── diff.go           # 扩展：DiffProfile / isEmptyProfile 覆盖全部新字段（指针零值保真，忽略 json:"-" 标记）
│   │   └── merge.go          # 扩展：ApplyGlobalProfile / MergeWorkspaceOverlay / cloneProfile 覆盖全部新字段
│   ├── hud/
│   │   └── state.go          # 扩展：WorkspaceInfo.HomeDir(json:"-"), CanonicalState.{Surface,HeightBudget,NoColor,HasExtensionStatus}(json:"-")
│   └── layout/
│       ├── ir.go             # 扩展：LayoutIR 几何/对齐/NoColor 字段、RowNode.MinGap（行级实际间距）、Span.Capsule、SpanVisibleWidth
│       ├── path.go           # 新增：FormatSmartPath（非空非根边界 $HOME->~、POSIX/Windows/UNC 归一化、4 风格、字素簇 4 级压缩）
│       ├── metric.go         # 扩展：分离 compactBars 与 omitExtra 参数，L3 使用 min(current, NarrowBarWidth) 单调缩柱
│       ├── builder.go        # 重构：单次扣减、独立 degradeState 五级单行渐进降级（严禁拆行 + 有限终止）、双约束 ApplyVerticalBudget
│       └── segments.go       # 扩展：renderProject 接 smart path；renderDuration 隐藏<=0s & 1..59s -> Ns（隔离配额倒计时）；status/model 标 Capsule
├── port/
│   └── inbound.go            # 扩展：PreviewRequest.Theme
├── app/
│   ├── render_service.go     # 更新：DetectWidth 恒传 0、单入口 ResolveForHost、注入 HomeDir/NoColor/HeightBudget、双约束 ApplyVerticalBudget、分作用域有界 LRU lastKnownProfiles（仅获胜 Commit 写）
│   ├── preview_service.go    # 更新：单入口 ResolveForHost 再叠加 CLI flags（含 req.Theme）、注入深路径样例与 HomeDir
│   └── config_service.go     # 更新：Get 在展示副本补齐有效 Theme/Layout 默认值（零回流）
└── adapter/
    ├── inbound/
    │   ├── cli/root.go       # 扩展：preview --theme
    │   ├── mcp/server.go     # 修复：合法空 UiTree("null") 进入原子获胜门清除旧帧并执行 Commit()
    │   └── tui/              # 更新：theme.go、studio_forms.go(Sec4 inherit+6主题+重置)、studio_layout.go(Sec2 声明式字段表+重置)、preview_dock.go(物理高度预算+JSON 折行裁剪+CycleCompactTab 同步 Format+Env 透传)
    └── outbound/
        ├── emitter/
        │   ├── ansi/         # 重构：emitter.go(真实缩进/顶留白/between|flow/行级 MinGap/NO_COLOR/capsule 统一计宽与 <3 列降级/零拆行)；sanitizer.go(file:// URI 百分号编码与 Windows 盘符编码)
        │   └── uitree/       # 重构：color.go(ExplicitName/ColorOverrideMask)；emitter.go(段内 gap:0 保空格/段间 gap:1/左右组行级 MinGap+between|flow/col.gap=rowGap/capsule 降级)；limits.go(容器角色标记/整段含分隔符裁剪/真实末尾省略号/uniseg 字素截断)
        ├── host/{claude,agy,pi,codex}/normalizer.go # 修复：已知正宽度取消 20 列人工抬升（Claude <=0 返 -1 空帧哨兵）；pi 解析 surface/terminal_height/has_extension_status
        ├── storage/jsonc/store.go # 修复：工作区剥离 customSegments 后直接校验原始安全覆盖层
        └── i18n/locales/*.json    # 同步 5 语（en/zh-CN/zh-TW/ja/ko）新增 TUI 键与必需键门禁
adapters/pi/
├── state.ts                  # 扩展：toPayload 透传 surface、terminal_height、has_extension_status
├── client.ts                 # 扩展：每次 render 透传白名单显示环境 {NO_COLOR,TERM,HOME,USERPROFILE,LINES}（显式空串清继承）
└── extension.ts              # 扩展：维护 (width,height,surface,hasVisibleExtensionStatus) 四元组触发重绘并拒旧代次迟到帧
schemas/config.schema.json    # 同步全部新增字段约束与非递归 $defs/hostOverrideProfile
```

### 2. 五级单行渐进降级（独立 `degradeState` + 严格终止不变量）

统一单行宽度公式（仅左右均非空时计中间开销）：
- `between`：`leftW + rowMinGap + rightW`
- `flow`：`leftW + sepW + rightW`

`Builder` 为每行维护独立 `degradeState{pathBudget, gitCompact, compactBars, stripDetails, rowMinGap}`，宽屏从初始态、窄屏从窄基线出发，各阶段**至多执行一次**（禁止回退），首次满足 `rowWidth <= ContentWidth` 即停止：
1. **L1 动态路径压缩（`>= 8` 列预算底线）**：若行含 `project`，计算当前阶段实际存在的兄弟段、分隔符、中间间距（`between` 为 `rowMinGap`，`flow` 为 `sepW`，单侧为 `0`）以及当前仍存在的 ` (+N)` 宽度得 `siblingW`；令 `availPathCols = ContentWidth - siblingW`、`pathBudget = min(cap, max(8, availPathCols))` 重渲 `project`（实际产出可短于 8 列，如 `MDM` = 3 列）。若整行已 `<= ContentWidth` 且未因 `availPathCols < 8` 强压过长路径，立即停止；若 `availPathCols < 8` 且未压缩路径宽 `> availPathCols`（或整行仍溢出），升级至 L2。
2. **L2 Git 紧缩**：置 `gitCompact = true`（不触发 L3 缩柱与 L4 删括号），若行含 `project` 则用本阶段最新兄弟宽度重跑 L1 一次。
3. **L3 进度条单调缩小**：置 `compactBars = true`，`FormatMetric` 仅将柱宽收紧为 `min(currentCells, NarrowBarWidth)`（绝不扩大已有更窄柱宽，保留 `barStyle="none"`，且不提前删 `(used/limit)`），次要配额桶退为纯百分比。
4. **L4 剥离次要括号与后缀**：置 `stripDetails = true`（剥离 `status` 模式、`model` 思考强度/路线、`context` `(used/limit)`、`project` `(+N)`、`quota` 倒计时、`tokens` `(in↑ out↓)`、`speed` TTFT/均速、`cost` `(Today/Week)`、`tools` 限 1 芯片、`agents`/`tasks` 扩展），若行含 `project` 则用最新宽度（不再含 `(+N)`）重跑 L1 一次。
5. **L5 低优段裁剪与终极安全夹紧**（有限次循环，每轮严格删去至少 1 段，最多执行 `len(segs)` 步必终止）：
   - 保护 Row2 右锚点 `speed`：裁剪顺序为 `session` → `environment` → `memory` → `custom:*` → `mcp` → `tasks` → `agents` → `duration` → `tokens` → `cache` → `speed` → `git` → `project` → `tools` → `quota` → `cost`。
   - 若所有非核心段已移除仍超 `ContentWidth`：先仅将**当前行** `RowNode.MinGap` 退让至 `1`（不影响其他行）；若仍超宽，为 Row1 核心段分配保底预算（`model` 与 `context` 均存在时，先保 `context` 至少 `min(contextW, max(12, ContentWidth/3))` 列，再截断 `model` 与剩余段），且对任何剩余 `Span.Capsule` 若余宽 `< 3` 先取消胶囊装饰再按 `uniseg` 字素簇截断补 `…`（ASCII `.`），严格保证单行 `<= ContentWidth` 且永不拆行。

## ADDED Requirements

### Requirement: 动态四级路径智能压缩与安全 OSC-8 链接保真

`layout.FormatSmartPath`、`project` 段与 `ansi.SanitizeURL` SHALL 根据 `layout.path.{style,depth,maxLength}` 与当行动态剩余列宽，以字素簇安全列宽计算（`MeasureVisibleWidth`）执行跨平台家目录 `~` 替换与四级渐进路径压缩；ANSI 出站适配器将原始绝对路径编码为合法 `file://` OSC-8 超链接（Codex `UiTree` 保持纯文本）。

- 路径来源优先级：`Workspace.ProjectDir` 优先，其次 `Workspace.CWD`，两者皆空回退 `Workspace.ProjectName`；跨平台将 `\` 归一化为 `/`，保留非 `$HOME` POSIX 前导 `/`、Windows 盘符锚点（如 `D:`）与 UNC 共享锚点（如 `//server/share`）。
- 家目录替换：仅当清洗尾分隔符后的 `HomeDir` 非空且不等于 `"/"` 时，按路径分隔符边界匹配（`raw == homeDir` 或 `strings.HasPrefix(raw, homeDir+"/")`），防止空 `HomeDir` 匹配全路径或 `/Users/maverick2` 误匹配 `/Users/maverick`；`HomeDir` 由上层经 `WorkspaceInfo.HomeDir`（`json:"-"`）传入，领域层严禁导入 `os` 或 `net/url`。
- 风格与四级预算压缩（上限 `cap = min(maxLength, dynamicBudget)`）：`basename` 取末级；`tail` 取末 `depth` 级（默认 `2`）；`fish`（默认）缩写中间目录为首字素簇（隐藏目录保留 `.` + 次字素簇如 `.w`）；`full` 从完整路径出发。超 `cap` 时严格按 L0 完整 → L1 自左向右缩写中间目录 → L2 `<anchor>/…/<leaf>`（ASCII `.`）→ L3 `…/<leaf>` → L4 仅保 `<leaf>` 并在超长时按字素簇截断为 `<leaf_prefix>…`。
- 安全 OSC-8 编码：`SpanLink` 承载原始路径目标，`ansi/sanitizer.go` 负责编码 `file://` URI（保留 `/` 并百分号编码空格、`#`、`?`、`%`；Windows `D:/work/repo` 编码为 `file:///D:/work/repo`），含控制符或非法路径自动降级为普通文本。

#### Scenario: 四种路径风格、CJK/隐藏目录、跨平台/家目录边界、L4 截断与特殊字符 OSC-8 编码

- **GIVEN** `HomeDir="/Users/maverick"`（及 `HomeDir=""`、`HomeDir="/"` 边界）与五组路径：① `/Users/maverick/workspace/项目中心/.worktrees/MDM`、② `/Users/maverick2/repo/MDM`、③ `/Users/maverick/workspace/very-long-service-directory-name`、④ `D:\work\apps\MDM` 与 `\\server\share\apps\MDM`、⑤ `/tmp/a b/#x?y/100%done`
- **WHEN** 对 ① 分别以 `fish`（`maxLength=24`）、`tail(depth=2, maxLength=24)`、`basename` 与 `full`（`maxLength=40`，动态预算 `40`/`16`/`10`/`6` 列）调用 `FormatSmartPath`，并对 ②–⑤ 分别调用 `FormatSmartPath`、ANSI 发射与 Codex `UiTree` 发射
- **THEN** ① 中 `fish` 产出 `~/w/项/.w/MDM`（13 列且零 UTF-8 乱码），`tail(depth=2)` 产出 `.worktrees/MDM`（14 列），`basename` 产出 `MDM`（3 列），`full` 随预算依次输出 35 列完整路径（L0）→ `~/w/项/.w/MDM`（L1）→ `~/…/MDM`（L2）→ `…/MDM`（L3）；② 与空/根 `HomeDir` 绝不误替换 `~` 且保留前导 `/`；③ 在 `maxLength=16` 跌入 L4 输出 `very-long-servi…`（16 列）；④ 正确保留 `D:` 与 `//server/share` 锚点且 Windows 路径在 ANSI 生成 `file:///D:/work/apps/MDM`；⑤ 在 ANSI 生成百分号编码后的 `file:///tmp/a%20b/%23x%3Fy/100%25done`，Codex 均输出纯文本无 `file://`

#### Scenario: 宽屏 Row 1 动态剩余预算驱动 `full` 路径退阶且 L1 底线先触发 L2 Git 紧缩

- **GIVEN** `style="full"`、`maxLength=40`、`narrow.breakpoint=80`、`paddingLeft=2, paddingRight=2, minGap=4`，路径 `/Users/maverick/workspace/company/apps/MDM`（`~` 后 28 列）、`ExtraDirCount=2`（` (+2)` 5 列）与确定兄弟段：`status="● READY"`（7）、`model="Opus 4.6"`（8）、`context="ctx ████░░░░░░ 40%"`（18）、`git="⎇ feat/layout [!4] +12 -3"`（25）、`Right="14m │ $0.48"`（11），扣除路径文本本体后 `siblingW = 90` 列
- **WHEN** 分别在 `140` 列（`contentW=136`）、`112` 列（`contentW=108`）与 `98` 列（`contentW=94`，均 `>= 80` 宽屏）构建 Row 1 `LayoutIR`
- **THEN** `140` 列下 `availPathCols=46 >= 28`，显示完整 28 列 `~/workspace/company/apps/MDM`；`112` 列下 `availPathCols=18`，触发 L1 输出 `~/w/c/a/MDM`（11 列）且完整保留 Git `[!4] +12 -3`；`98` 列下 `availPathCols=4 < 8`，L1 守住 8 列底线后升级 L2 紧缩 Git 为 `⎇ feat/layout*`（14 列）再重跑 L1 一次输出可读 `~/w/c/a/MDM`（总宽 `90 <= 94`），不破坏项目目录可读性

### Requirement: 六套内置主题库、显式覆盖标记与胶囊降级

`domain/config` 与双发射器 SHALL 提供 `default`、`tokyo-night`、`catppuccin-mocha`、`nord`、`minimal-mono`、`capsule` 六套内置 TrueColor 主题（与布局预设正交），默认保留全高 `█░` 与 ` │ ` 并完整兼容 `ascii`/`blocks`/`squares`/自定义 glyph；通过单入口解析维护 `ExplicitName` + 10 槽 `ColorOverrideMask` 显式配置标记；并为 `capsule` 主题提供全路径统一计宽、超窄先剥胶囊再截断与 `NO_COLOR`/Codex 降级。

- 六套内置主题均支持按字段显式覆写 `theme.icons`、`theme.separator`、`theme.colors.<slot>`，且单入口 `ResolveForHost` 按 `preset → global → workspace → hostOverride → CLI` 展开一次，确保 `Builder` 与 `Emitter` 永远使用同一份有效主题。
- `capsule` 主题仅对 Row 1 `status` 状态徽章与 `model` 名称启用 `Span.Capsule = true`（`SpanVisibleWidth` 在 `Builder` 与 `ansi.Emitter` 统一计 `MeasureVisibleWidth(sp.Text) + 2`）：ANSI 彩色下渲染带暗调背景色（`48;2;...`）的 ` <text> ` 并自闭合 `\x1b[0m`；余宽 `< 3` 列时先取消胶囊装饰再截断纯文本，随后再包裹 SGR/OSC-8；`NO_COLOR` 非空、`TERM=dumb` 或 Codex `UiTree` 下降级为等宽 `[<text>]`。

#### Scenario: 切换 6 套主题、保留自定义 glyph、单槽覆写与 CLI 主题压过 hostOverrides

- **GIVEN** 全局配置含 `theme.colors.model="#FF5500"`、`hostOverrides.codex.theme.name="capsule"`，以及叠加 `barStyle="blocks"`、`icons="ascii"` 与 CLI `preview --host codex --theme nord`
- **WHEN** 分别经单入口解析 + `Builder` + 双发射器渲染
- **THEN** 6 套主题均输出对应 R5 调色板 TrueColor SGR 且默认保持 `█░` + ` │ `；`blocks` 输出 `▰▱`、`ascii` 退化为 `#-` 与 ` | `；CLI `--theme nord` 在 `Builder` 与 `Emitter` 两侧同时生效（不被 `hostOverrides.codex` 改回 `capsule`），且未覆写槽位取 `nord`、显式 `theme.colors.model` 保留 `#FF5500`

#### Scenario: `capsule` 等宽预算、极窄 `<3` 列剥胶囊截断与 `NO_COLOR`/Codex 降级

- **GIVEN** 配置 `theme.name="capsule"`，在 `100` 列与极窄 `1`/`2`/`3`/`4` 列下分别渲染普通 ANSI（含 CJK/Emoji 模型名）、`NO_COLOR=1`、`TERM=dumb` 与 Codex `UiTree`
- **WHEN** 检查渲染结果、SGR 闭合与每行可见列宽
- **THEN** `100` 列普通 ANSI 的 `status`/`model` 含 `48;2;` 背景 SGR、前后各 1 格内边距并以 `\x1b[0m` 闭合；`NO_COLOR=1` 与 `TERM=dumb` 不含任何 SGR 颜色码且降级为 `[<text>]`；Codex `UiTree` 降级为粗体 `[<text>]` 且无非法背景属性；极窄 `1..4` 列下先剥胶囊再按字素簇截断，所有输出可见宽严格 `<= HostWidth` 且零残留未闭合转义序列

## MODIFIED Requirements

### Requirement: 二维行左右编排与窄屏自适应覆盖（改自 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md`：真实宽度单次扣减、独立五级单行降级、双约束垂直预算、三行均衡与时长去噪）

`HostNormalizer`、`layout.Builder`、`ansi.Emitter` 与 `RenderService`/`PreviewService` SHALL 执行真实宽度单次扣减、真实外边距渲染、独立状态 5 级单行渐进降级、双约束垂直预算控制、R5 三行均衡预设排布、分作用域降级缓存与会话时长去噪。

- **真实宽度与单次扣减**：已知正宽度下四宿主 `DetectWidth` 不再向上抬升至 `20`（Claude 扣框架 `4` 列后 `<= 0` 返回 `-1` 空帧哨兵，未知宽度仍回退 `120`）；`RenderService`（含 `RenderFallback`）向 `DetectWidth` 恒传 `0` 取 `HostWidth`（与 `WidthOverride` 口径一致）。`Builder.Build` 唯一执行极窄边距夹紧（`HostWidth <= 20` 时 `padL=padR=0`，否则保至少 `20` 列内容区）与 `ContentWidth = HostWidth - padL - padR`，写入 `LayoutIR` 与行级 `RowNode.MinGap`。默认 `paddingLeft=2, paddingRight=2, paddingTop=1, rowGap=0, alignMode="between", minGap=4`；旧 `horizontalPadding > 0` 仅在对应侧新边距为 `nil` 时回退。
- **对齐与独立状态 5 级单行渐进降级**：统一行宽公式（`between: leftW + rowMinGap + rightW`；`flow: leftW + sepW + rightW`，仅双侧非空时计中间开销）；各降级阶段（L1 路径 → L2 Git → L3 `min(current, NarrowBarWidth)` 缩柱不删括号 → L4 剥次要括号 → L5 低优段裁剪与保底截断）状态正交且严格有限步终止；L5 将 `speed` 排在 `tokens`/`cache` 之后保护 Row2 右锚点，并保护 Row1 `context` 最低展示预算；`Builder` 与 `ansi.Emitter` 严禁将单行拆为多行或输出可见宽 `> HostWidth` 的行；`ansi.Emitter` 行首输出 `PaddingLeft` 空格，行末不输出未着色的 `PaddingRight` 填充空格，全空或 `HostWidth < 0` 输出空字节流。
- **三行均衡预设与窄屏 `speed`**：`full` 预设为 Row1 `Left:[status,model,context,project,git] Right:[duration,cost]`、Row2 `Left:[quota,cache,tokens] Right:[speed]`、Row3 `Left:[tools,agents,tasks,mcp] Right:[environment,session]`，`narrow.hideSegments` 默认 `["environment", "session"]`；`IsNarrow` 按 `HostWidth < Breakpoint` 判定。
- **双约束垂直预算**：`ApplyVerticalBudget` 同时施加“正常帧零跳高上限”（`bodyRows > 0 && (noticeRows > 0 || extRows > 0)` 时 `physicalHeight <= normalHeight`）与“终端硬高度上限”（`heightBudget > 0` 按宿主预留行计算 `hardMax`），按 `PaddingTop -> RowGap -> 裁剪末正文行` 收敛并安全处理 `bodyRows == 0` 纯 `Notice` 帧与 `heightBudget <= hostReservedLines`。
- **会话时长去噪与分作用域降级缓存**：`renderDuration` 对 `DurationSec <= 0` 隐藏、`1..59s` 显示 `<N>s`、`>= 60s` 维持既有格式（配额重置倒计时独立格式化不受影响）；`RenderService` 的无盘 `RenderFallback` 改用按 `(hostID, canonicalCWD, configPath)` 隔离的有界内存缓存（上限 32，仅获胜 `Commit`/直接渲染更新），杜绝跨工作区视觉配置串用。

#### Scenario: 宽屏对称留白、极窄 `1..20` 列真实宽度与 override/非 override 等价

- **GIVEN** 默认配置（`2/2/top=1`）及一组 `COLUMNS=104`（Claude 净宽 `100`）、`WidthOverride=100`、`Preview(width=100)`，以及极窄输入 Claude `COLUMNS=14`（净宽 `10`）、Claude `COLUMNS=4`（净宽 `<=0`）、Agy `terminal_width=8`、Pi `width=1`
- **WHEN** 分别渲染满载状态
- **THEN** 三条 `100` 列路径均满足 `HostWidth=100, ContentWidth=96`、首行为顶空行、正文以 2 空格起、无未着色尾随空格、每行宽 `<= 98 <= 100`；`COLUMNS=14`（10 列）、`terminal_width=8`（8 列）、`width=1`（1 列）均按真实窄宽截断零溢出（不再被抬升至 20 列），与同值 `WidthOverride` 输出逐字节等价；Claude `COLUMNS=4` 输出空帧

#### Scenario: 80 列五语/Agy 四桶与 45 列极端窄屏单行 5 级降级保护 `speed` 与核心段

- **GIVEN** 包含英文双桶、日文双桶（宽 CJK 标签）、Agy 4 配额桶与超长模型名（含 `barWidth=2, narrowBarWidth=20` 配置变体）的满载状态
- **WHEN** 在 `80` 列与 `45` 列下分别经 `Builder.Build` + `ansi.Emitter.Emit` 渲染
- **THEN** `80` 列全部三组场景均严格输出 3 行正文零拆行、每行可见宽 `<= 78 <= 80`，且 Row 2 右锚点精简 `68 tok/s` 在 L5 先裁 `tokens`/`cache` 后完整保留；`barWidth=2, narrowBarWidth=20` 在 L3 保持 `2` 格绝不反向扩大；`45` 列下长模型名不会饿死 `context`，整行单行无拆行且每行宽 `<= 45`

#### Scenario: 双约束垂直预算（`gap=1+Notice`、`Notice+setStatus`、纯 `Notice` 帧、矮终端）与会话时长边界

- **GIVEN** 四组垂直场景：① 3 行正文 `top=1, gap=1` 叠加 `Notice`（24 行终端）；② 3 行正文 `top=1, gap=0` 同时叠加 `Notice` 与 Pi `extRows=1`；③ 空正文 `bodyRows=0` 仅含 `Notice`；④ `HeightBudget=12`、`HeightBudget=8`（含 `Notice`）与 `HeightBudget=4 <= hostReservedLines(6)`；以及 `DurationSec` 为 `0`/`1`/`45`/`60` 且携带 `ResetInSec=45` 的状态
- **WHEN** 分别执行渲染与 `ApplyVerticalBudget`
- **THEN** ① 将 `top` 与 `gap` 均收敛至 `0`（总高 `4 <= normalHeight(6)`，保全部 3 行 + `Notice`）；② 将 `top` 收敛至 `0` 并裁剪末正文行（总高 `4 <= normalHeight(4)`，零跳高）；③ 无越界 panic，输出 1 行 `Notice`；④ `12` 行保 3 行正文、`8` 行保 Row 0 + `Notice` 共 2 行、`4` 行保 Row 0 共 1 行；`DurationSec=0` 隐藏、`1`/`45` 输出 `"1s"`/`"45s"`、`60` 输出 `"1m"`，配额重置倒计时格式不变

#### Scenario: `RenderFallback` 跨工作区视觉配置隔离

- **GIVEN** 工作区 A 配置 `theme.name="capsule", paddingLeft=6` 并完成渲染（另含一次被放弃的 `PrepareRender` 修改），随后工作区 B（无缓存帧）在 MCP 满池/超时触发无盘 `RenderFallback`
- **WHEN** 比较工作区 B 的降级输出
- **THEN** 工作区 B 绝不借用工作区 A 的 `capsule` 或 `paddingLeft=6`（亦不被未提交的放弃请求污染），未命中时回退内存默认 `full` 预设且零磁盘 IO

### Requirement: LayoutIR 到 Codex UiTree 发射与四项硬上限保障（改自 `.spec-dev/2026-12-07-04-codex-mcp-adapter/spec/codex-mcp-adapter-design.md`：三层间距、显式主题覆写标记、结构化裁剪与 MCP 合法空帧）

`uitree.Emitter` 与 `mcp.Server` SHALL 将扩展后的 `LayoutIR` 序列化为符合 Codex `statusline.d.ts` 的合法 JSON `UiTree`，落实三层间距、显式主题覆写颜色解析、`capsule` 降级、结构化限额裁剪与合法空帧处理，并无条件维持版本门控与四项硬上限。

- **三层间距与对齐**：① 段内多样式 run 包裹进 `row(gap:0)`（单 run 直接内联）并**保留段内必要空格**（绝不对段内 run 调用 `TrimSpace`）；② `leftRow`/`rightRow` 段间保持 `row(gap:1, wrap:"wrap")` 并仅修剪段间分隔符外围空格（空白分隔符省略分隔符节点由 `gap:1` 承载）；③ `AlignMode=="between"` 时左右双组用 `row(gap:rowMinGap, justify:"between", wrap:"wrap")`，`AlignMode=="flow"` 时合并为单 `row(gap:1, wrap:"wrap")`；多行在 `SupportsCol(HostVersion)==true` 时发射根 `col(gap:ir.RowGap)`，旧版降级为根 `row(gap:3, wrap:"wrap")`（旧版宿主侧折行为合法呈现例外，树中绝不含 `col`）；不伪造空白文本叶子模拟外部 `paddingLeft`/`paddingTop`。
- **显式主题覆写颜色解析与胶囊降级**：仅当 `!theme.ExplicitName && !theme.ExplicitColors.Has(slot)` 时映射 Codex 原生语义色；显式设置 `theme.name` 或对应色槽即输出标准化合法 Codex 色或 `#RRGGBB`（含与默认同值）；`Span.Capsule==true` 降级为粗体 `"[<text>]"`；`file://` 降级为纯文本。
- **结构化裁剪与 MCP 合法空帧**：`enforceLimits` 按节点容器角色（`root`/`side`/`segment`/`bar`）连带相邻分隔符整段裁剪（零孤立分隔符）、向真正末尾保留行追加省略号、并按 `uniseg` 字素簇边界截断保证不撕裂组合 Emoji，严格满足 `64 KiB / 256 节点 / 深度 16 / 16 KiB` 叶子上限；`mcp.Server` 将成功计算且输出合法 `"null"` 的空帧纳入正常原子获胜门（清除该线程旧缓存并执行 `Commit()`），仅错误/非法 JSON/超时进入 `degradeFrame`。

#### Scenario: Codex 三层间距保内空格、显式同值覆写、256 节点结构化裁剪与 MCP 合法空帧清除

- **GIVEN** 含双色进度条与多样式段（`ctx ` + `████` + ` 40%`）的 `LayoutIR`、超 `256` 节点（如 40 个双样式段 + 组合 Emoji）的极端 `LayoutIR`，以及仅配置 `duration` 段的 Codex MCP 线程（先渲染 `DurationSec=60` 非空帧，再切 `DurationSec=0`）
- **WHEN** 分别以 ① 未设 `theme.name` 但显式覆写 `theme.colors.model="#7aa2f7"`、② 显式 `theme.name="tokyo-night"` + `AlignMode="flow"`、③ `HostVersion="0.173.9"`、④ 超 256 节点树调用 `uitree.Emitter.Emit`，并经 `mcp.Server` 执行“非空 → 合法空 → 再非空”与迟到请求竞争
- **THEN** ① 仅 `model` 输出 `"#7AA2F7"` 其余保持语义色，段内 `"ctx "`/`" 40%"` 空格完整保留、无 `ctx████40%` 粘连，外层 `gap==4, justify=="between"`，根 `col.props.gap==ir.RowGap`；② 全部色槽输出 `tokyo-night` `#RRGGBB` 且无 `justify:"between"`；③ 无 `col` 节点；④ 裁剪后满足四项硬上限、无孤立分隔符、省略号位于真正末尾且零截断半个 Emoji；MCP 收到合法 `"null"` 进入获胜门清除旧帧、返回 `"null"` 并调用 `Commit()`，且迟到非空帧不得覆盖更新的空帧

### Requirement: Pi 零依赖薄扩展、默认 Footer 槽位切换与防超宽崩溃保护（改自 `.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md`：复合布局状态同步、白名单环境隔离与槽位感知留白）

Pi 扩展（`adapters/pi/`）、`client.ts` 与 `host/pi` 归一化器 SHALL 维护 `(width, height, surface, hasVisibleExtensionStatus)` 复合布局状态触发防抖重绘并隔离多窗口显示环境，使 Daemon 侧统一执行槽位感知留白与双约束垂直预算，同时保持同步 `render(width)` 零阻塞、逐行 `truncateToWidth` 防崩溃与合法空帧清除契约。

- `hasVisibleExtensionStatus` 与实际追加第三方状态行共用同一 `sanitizeSingleLine` 非空判定；`terminal_height` 按 `activeTui?.terminal?.rows > stdout.rows(isTTY) > env.LINES > 0` 采集；四元组任一变化均调度异步重绘，丢弃旧布局代次的迟到响应。
- `client.ts` 每次 `render` 请求透传严格白名单显示环境 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}`（未设键传 `""` 覆盖 Daemon 启动环境，禁止透传完整 `process.env`）。
- `surface=="footer"` 默认应用完整 `2/2/top=1` 并受双约束垂直预算保护；`surface=="below"` 或 `"above"` 在未显式配置 `hostOverrides.pi.layout.paddingTop` 时默认抑制 `paddingTop=0`（显式配置优先）；收到 `{ok:true, lines:[]}` 清空 `cachedLines`，而可见第三方 `setStatus` 仍按既有契约独立渲染。

#### Scenario: Pi 复合状态重绘、`footer`/`below`/`above` 留白差异、空帧与共享 Daemon 多窗口 `NO_COLOR` 隔离

- **GIVEN** 两个连接同一 Companion Daemon 的 Pi 客户端（窗口 A 彩色终端 `NO_COLOR=""`，窗口 B `NO_COLOR=1` + `theme.name="capsule"`），以及宽 `80` 列下经历高度 `24 → 8`、第三方 `setStatus`（空白串 vs 可见文本）与 `footer`/`below`/`above` 切换的会话
- **WHEN** 触发各状态变更与 `{ok:true, lines:[]}` 空帧渲染
- **THEN** 高度或可见 `setStatus` 变更（即使宽度不变）立即触发重绘并拒绝旧代次迟到帧；纯空白 `setStatus` 不触发 `hasVisibleExtensionStatus`；`below`/`above` 默认抑制顶空行、显式 `hostOverrides.pi.layout.paddingTop=1` 恢复顶空行；空帧清除 HUD 行但保留独立可见 `setStatus`；共享 Daemon 下窗口 A 收到彩色胶囊、窗口 B 收到零 SGR `[<text>]` 降级且零串扰

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`：新增排版/路径/主题全链路、存在性校验与 `Get` 兼容）

`domain/config`、`jsonc.Store`、`ConfigService` 与 `schemas/config.schema.json` SHALL 将全部 `#3` 新增字段完整纳入存在性校验、CLI `set/unset` 白名单、最小化 RFC 6901 `DiffProfile`、深拷贝、合并、非递归 Schema 与 `ConfigService.Get` 生效值读取，同时保持旧 `layout.horizontalPadding` 兼容回退。

- 合法范围：`layout.paddingLeft`/`paddingRight`（`*int`, `0..20`）、`layout.paddingTop`（`*int`, `0..4`）、`layout.rowGap`（`*int`, `0..2`）、`layout.alignMode`（`"between"|"flow"`）、`layout.minGap`（`*int`, `1..16`）、`layout.path.style`（`"basename"|"tail"|"fish"|"full"`）、`layout.path.depth`（`*int`, `1..10`，显式 `0` 报错）、`layout.path.maxLength`（`*int`, `8..120`，显式 `0` 报错）、`theme.name`（6 套主题名）；全部支持单层 `hostOverrides.<host>.*`。
- 工作区校验与 Schema 一致：`jsonc.Store` 剥离工作区 `customSegments` 后直接校验原始安全覆盖层（不让合并提前吞掉非法零/负值）；`schemas/config.schema.json` 用非递归 `$defs/hostOverrideProfile` 禁止嵌套 `hostOverrides`；`ConfigService.Get` 在展示副本上补齐有效 `Theme`/`Layout` 默认值保持既有 CLI 读默认键契约。

#### Scenario: 显式零边距保真、非法零 `path.depth/maxLength` 拒绝、非递归 Schema 与 `config get` 默认值兼容

- **GIVEN** 全局含旧 `horizontalPadding: 4`、工作区设 `paddingLeft: 0` 与 `theme.name: "nord"`，以及非法输入（工作区/全局/CLI 传 `path.depth: 0`、`path.maxLength: 0`、`paddingTop: 9`、嵌套 `hostOverrides`）和一份空全局配置
- **WHEN** 依次执行合并、往返 `DiffProfile`、`ValidateProfile`/`LoadEffective`/`ValidateAndCoerceSet` 与 `ConfigService.Get("", "theme.colors.model")` / `Get("", "layout.paddingLeft")`
- **THEN** 生效 `paddingLeft=0, paddingRight=4, theme.name="nord"` 且 `DiffProfile` 对显式 `0` 发 Set 非 Remove；所有非法输入（含工作区里的 `path.depth: 0`）均被直接拒绝且 Schema 同步禁止嵌套 `hostOverrides`；空配置下 `config get theme.colors.model` 与 `layout.paddingLeft` 正常返回有效默认值（退出码 `0`）且不污染显式覆写标记

### Requirement: 全屏图形化 TUI 配置工作室（`agent-hud config`）（改自 `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`：主题/边距/路径联动、恢复继承与物理高度护栏）

TUI Config Studio（与共用 `PreviewDock` 的 Setup Wizard）SHALL 在 Section 4 暴露 `inherit` + 6 套内置主题切换器、在 Section 2 通过声明式字段表暴露新边距/对齐/路径配置项与单字段恢复继承操作，并在任意合法大间距与长 `UiTree` JSON 下严格守住 AltScreen 物理高度 `H` 与底栏 `H-1`。

- Section 4 字段 0 为 `theme.name`（可选 `inherit` 恢复未配置语义色或 6 套显式主题），其余 `icons`/`separator`/10 色槽支持单字段恢复继承（`Backspace`/`u`）；Section 2 声明式字段表暴露 `paddingLeft`/`paddingRight`/`paddingTop`/`rowGap`/`alignMode`/`minGap`、`path.{style,depth,maxLength}`、`narrow.breakpoint`、`narrow.hideSegments`，支持单字段恢复继承且不与 `+/-` 行增删热键冲突。
- `PreviewDock`：`CycleCompactTab()` 同步更新 `d.Format`；透传 `m.opts.Env`（保 `NO_COLOR`/`HOME` 一致）；`StudioModel`/`WizardModel` 先分配物理预览高度上限再渲染，`UiTree` 单行 JSON 按可见列硬折行并把截断行计入限高，合法大间距（如 4 行 + `paddingTop=4, rowGap=2`）自动在预览框内裁剪；`Wide 120` 按真实 120 列生成并水平裁剪至画布宽度保证双宽对齐可验证。

#### Scenario: TUI 主题切换与恢复继承、长 `UiTree` JSON 与极端大间距 `90×24` 矮屏物理高度守恒

- **GIVEN** 带注释 `config.jsonc` 及真实 `PreviewService`/`ConfigService` 装配的 TUI Studio（终端 `120×36` 与矮屏 `90×24`）
- **WHEN** 在 Section 4 切换 `theme.name` 至 `catppuccin-mocha` 并测试恢复 `inherit`，在 Section 2 将 `paddingLeft` 设 `0`、`paddingTop` 设 `4`、`rowGap` 设 `2`、`path.style` 设 `full`，切换 `CompactTab` 至 `UiTree` 预览超长单行 JSON，再按 `Ctrl+S` 保存
- **THEN** `CompactTab` 与 `Format` 严格同步；无论大间距预览还是超长 `UiTree` JSON，Studio（含 Wizard）总物理行数恒 `== H`、底栏固定在 `H-1`、每行可见宽 `<= W`；保存后保留全部注释并精准写入变更字段（恢复 `inherit` 的字段被精准移除而非残留 `"default"`）

### Requirement: 统一 CLI 渲染、预览、绑定与诊断（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`：扩展 `preview --theme`、五语新增键对齐与架构门禁继承）

CLI 入口、嵌入五语词典与架构测试门禁 SHALL 完整继承 `#2` 已冻结的 `render`/`preview`/`wire`/`doctor`/`sync` 契约，扩展 `agent-hud preview --theme <name>` 参数与样例深路径展示，并保持五语词典 100% 键对齐与 `internal/arch_test.go` / `pi_embed_arch_test.go` 全绿。

- `agent-hud preview` 新增 `--theme <name>`（合法值为 6 套内置主题，非法值返回退出码 `2`），经单入口解析压过 `hostOverrides.<host>.theme.name`，样例状态含深层路径与 `HomeDir`。
- 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 同步所有新增 TUI 主题/边距/路径/恢复继承翻译键并纳入 `translator_test.go` 必需键门禁；`internal/domain/...` 严格零 IO（含禁 `os`/`net/url`）与零 `init()`，`CGO_ENABLED=0` 六平台交叉编译不受破坏。

#### Scenario: CLI `preview --theme` 合法/非法校验、五语键对齐与六边形架构门禁

- **GIVEN** 隔离临时目录环境下的 CLI 与全量嵌入五语词典
- **WHEN** 依次执行 `agent-hud preview --theme tokyo-night --width 120`、`agent-hud preview --theme tokyo-night --host codex --format uitree`、`agent-hud preview --theme invalid`，并运行五语键一致性与 AST 架构测试
- **THEN** `tokyo-night` ANSI 预览退出 `0` 且含对应 TrueColor 序列与压缩路径，`uitree` 预览输出 `tokyo-night` `#RRGGBB` 合法 `UiTree` JSON，`--theme invalid` 退出 `2`；五语词典键集合 100% 相等且 `TestASTArchitectureBoundaries` 与 `TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` 均通过
