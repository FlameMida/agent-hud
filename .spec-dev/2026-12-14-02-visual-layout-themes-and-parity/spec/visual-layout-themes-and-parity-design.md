# 视觉排版、多主题体系与四端一致性（visual-layout-themes-and-parity）设计

## 目标与成功标准

> 原始需求：见总路线图 [.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md](../../roadmaps/2026-12-13-01-agent-hud-v2.md)（子项目 `#3 visual-layout-themes-and-parity`，对应原始需求 `#0`、`#7` 及后续视觉澄清）。

以用户已确认的视觉定稿 `final-hud-v2-r5` 为目标，重构 `agent-hud` 的排版预算、外边距、路径压缩、多主题与多宿主发射链路：在 `LayoutIR` 统一承载真实宽度、外边距、垂直预算与显式主题覆写标记，消除双处扣减与超宽拆行抖动，并实现 Claude Code、Antigravity CLI（`agy`）、Pi 与 Codex CLI 四端视觉与布局能力对齐。

**成功标准**：
1. 宽度单次扣减与真实外边距落地：四宿主 `HostNormalizer.DetectWidth` 取消对已知正宽度的 `20` 列人工抬升（仅未知宽度回退 `120`；Claude 扣框架 `4` 列后 `<= 0` 返回不可用哨兵 `-1` 触发空帧），`RenderService`（含 `RenderFallback`）恒传 `horizPadding=0` 取宿主容器净宽 `HostWidth`（保留接口签名与直调 `DetectWidth(..., pad)` 单测契约）；唯一有效 Profile 经单入口解析后，由 `layout.Builder` 唯一执行确定性边距收缩与 `ContentWidth = HostWidth - PaddingLeft - PaddingRight`（默认 `paddingLeft=2, paddingRight=2, paddingTop=1, rowGap=0, alignMode="between", minGap=4`），`ansi.Emitter` 真实输出左缩进与顶留白且每行可见宽严格 `<= HostWidth`；`Render`、`RenderFallback`（纯内存零盘归一化/UTC 时区解析/无应用层共享锁的原子快照翻译与 32-LRU Profile 缓存 + 按与 Store 同源规范化的 `(hostID, hasCWD, cleanCWD, configPath)` 隔离）、`Preview`（与 `Render` 对非法工作区配置保持一致回退）、`Daemon` 与 `MCP` 全路径一致。
2. 5 级单行渐进降级与全域可行垂直预算：`Builder` 以独立降级状态（不复用旧 `narrow`/`compact` 二态，窄屏初始柱宽亦受 `min(wide, narrow)` 约束）在任意正宽度下严格按「L1 动态路径压缩（`>= 8` 列预算底线与逐级左至右停止）→ L2 Git 紧缩 → L3 进度条单调缩小 → L4 剥离次要括号/后缀 → L5 保护 Row2 右锚点 `speed`（通用超宽触发、默认几何/分隔符下五语满额四桶按需先缩配额主柱/退间距）与 Row1 核心段可行淘汰/按剩余空间分配的低优裁剪与终极截断」收敛至单行（含跨段字素拼接整行复测），严禁拆行或终端软折行；`ir.Notice` 始终存原始未加前缀文本，由 `ApplyVerticalBudget` 按 `hudCapacity = max(0, targetMax - extRows)` 对全部 `(H, bodyRows, top, gap, notice, extRows)` 组合执行全域可行垂直预算（`bodyRows==0` 前置归零顶留白，`hudCapacity>=1` 时纯 `Notice` 占 1 行、`hudCapacity==0` 时清空），并在发射阶段由双发射器共用同一 `layout.FormatNoticeLine` 与有效宽度回退规则执行唯一一次前缀拼接与横向裁剪；`full` 预设对齐 R5 三行均衡右锚点（80 列窄屏保留 Row2 右侧精简速率）；会话 `duration` 对 `<=0s` 隐藏、`1..59s` 显示 `<N>s`（隔离配额倒计时），MCP 以在途固定 `winningSeq` 与降级前后双检查保护合法空帧防淘汰/切换/降级窗口复活旧帧，`DoctorService` 通过 `RenderWithMeta` 的 `EmitSucceeded` 与 `UiTree` 根结构校验严格区分合法空帧、真实发射错误与非法 `UiTree`。
3. 4 级路径智能压缩、跨平台锚点与隐私安全 OSC-8/快照脱敏生效：`layout.path`（`style`: `basename`/`tail`/`fish`/`full` 默认 `fish`，`depth` `*int` 默认 `2`，`maxLength` `*int` 默认 `24`，窄屏上限 `min(maxLength, 16)`）经纯领域零 IO 逻辑（先在原始未脱敏路径组件上识别 POSIX/Windows 盘符/UNC 路径类型与非根 `$HOME -> ~` 归属，再对原始路径判定敏感性并对展示组件脱敏）与行剩余列宽联动执行字素簇安全四级压缩；专用 `layout.RedactPathSensitive` 仅检测并脱敏敏感信息（邮箱/凭据/内部账户标识，不做长度截断且保留合法空白），命中时返回 `sensitive=true` 关闭可点击链接，同时由 `SessionSnapshot` 持久化层对磁盘快照副本路径字段执行同类脱敏（零明文落盘）；普通路径宽度仅交由 `FormatSmartPath` 处理并由 ANSI 出站适配器完成 `file://` URI 百分号编码（含 Windows `file:///D:/...` 与 UNC `file://server/share/...`），非法目标降级纯文本，Codex 保持纯文本。
4. 6 套内置主题与显式覆写标记生效：`theme.name` 支持 `default`/`tokyo-night`/`catppuccin-mocha`/`nord`/`minimal-mono`/`capsule`（全部采用 R5 策展 TrueColor 调色板、默认保留全高 `█░` 与 ` │ ` 并兼容 `ascii`/`blocks`/`squares`/自定义 glyph）；以 `ExplicitName` + 10 槽 `ColorOverrideMask` 取代 `DefaultTheme()` 值判等；`capsule` 在 ANSI 渲染统一计宽（`+2` 列）的着色胶囊徽章（`status`/`model`），按精确 `1..4` 列胶囊边界决定保留/内置省略号/先剥胶囊再截断，且与 `Builder` 共用统一 1 列字素截断函数 `layout.TruncateVisible`，`NO_COLOR`/`TERM=dumb`/Codex 下等价降级 `[text]`。
5. 四端能力对齐与配置链路完整：Pi 扩展维护 `(width, height, surface, hasVisibleExtensionStatus)` 复合布局状态（含 SGR 剥离可见判定与基于 `RenderResponse` 可选 `hudNormalHeight`/`hudHasNotice` 及终端硬上限的同步失配缓存限高裁剪），两端共同执行 5 键显示环境白名单 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}` 并将本窗口 `AGENT_HUD_OFFLINE` 独立映射至 `Request.Offline` 执行单调离线收紧，`footer` 完整留白、`below`/`above` 默认抑制 `paddingTop`（显式 `hostOverrides.pi.layout.paddingTop` 优先）；Codex `UiTree` 落地三层间距（含 4 分类清洗分隔符、`row(gap>0)` 禁止裸字符串合并、`Notice` 统一横向裁剪与行宽感知的 `enforceLimits` 省略号裁剪）、显式覆写颜色并守四项硬上限与旧版 `row(wrap)` 兼容；`config` 全链路（含 `ConfigService.Get` 生效值保真、AST 阶段父容器/叶子显式 `null`/空嵌套 `hostOverrides` 拒绝及 `1.0`/`1e0` 整数规范化、非递归 Schema、CLI `preview --theme`、TUI Section 2/4 与作用域级恢复继承、Studio/Wizard 全层物理视口统一预算含极小视口降级、5 语词典、`internal/arch_test.go`）100% 打通。

## 非目标

- **不包含 Agent 内置无头生命周期命令重构**：`/agent-hud <init|config|doctor|uninstall|sync>` 的四端 Skill、无头 `--json` 命令引擎与多步可恢复卸载归属 `#4 agent-native-lifecycle-and-commands`。
- **不改变 `#1`/`#2` 数据采集、配额仲裁、速度测算与计费账本逻辑**：不修改 `CostResolver`、`CostLedger v2`、配额合并仲裁、`renderSpeed` 的实测/估算（`~`）口径与宽/窄文本格式，以及 `#1` 消歧后的活动计数格式 `tools×N · mcp×M · agents×K`。
- **不新增第 11 个可配置颜色槽**：进度条空轨继续复用 `RoleSeparator` 语义槽，保持 10 个语义颜色槽契约稳定。
- **不在 Codex `UiTree` 中伪造空白外边距节点或引入非协议属性**：不输出 `statusline.d.ts` 未定义的 `padding`/`background` 字段，不输出 `file://` 或可执行点击链接；因 Codex MCP 快照当前无实时终端尺寸字段（`BaseEnv["COLUMNS"]`/默认 `120`），Codex 一致性以逻辑 `LayoutIR` 预算、原生布局属性、版本门控（旧版 `row(wrap)` 为宿主侧呈现例外）及四项硬上限为准，不宣称未收到实时缩放事件时的宿主端像素级单行同步。
- **不可接受的结果（对应下方 Scenario 验证）**：
  - 任一 ANSI 渲染行可见列宽超过 `HostWidth`（含 `<20` 列极窄终端）、或单行超宽被拆为多行、或垂直总高超限导致挤压/遮挡宿主底栏；
  - `horizontalPadding` 与 `paddingLeft`/`paddingRight` 重复扣减、`WidthOverride > 0` 跳过边距扣减、或 `WithHostOverride` 重复应用导致 CLI 参数被宿主配置覆写；
  - `RenderFallback` 执行隐蔽磁盘 IO（读取 Claude 设置文件、外部语言包、`time.Local` 时区文件或解析符号链接）、等待应用层共享锁（外部语言包写锁或 Profile 缓存锁），或与 MCP 帧缓存跨工作区/空 CWD 与 `"."`/尾随空格路径串用视觉配置；
  - 共享 Daemon 下 `NO_COLOR`/`TERM`/`HOME`/`LINES` 跨 Pi 窗口串用、非白名单环境键渗透至 Daemon、离线窗口（`AGENT_HUD_OFFLINE=1`）复用在线 Daemon 触发后台联网同步，或 Pi 同步渲染返回超高旧缓存；
  - Codex MCP 将合法空 `UiTree`（`null`）误判失败、因缓存淘汰/同线程切换工作区/降级返回竞争窗口让迟到旧请求覆盖或复活旧帧，Codex `Notice` 或限额省略号绕过逻辑宽度预算，或 `doctor` 因用户合法空布局误报 `SmokeRenderOK=false` / 将真实发射错误或非法 `UiTree` 根（如 `true`）误判为成功；
  - 完整路径、OSC-8 `file://` 链接或落盘 `SessionSnapshot` 泄露明文邮箱/凭据/内部账户标识；
  - `internal/domain/...`（含 `_test.go`）导入 `internal/adapter`/`os`/`net/url` 或 `func init()` 破坏 `internal/arch_test.go`；
  - 5 语词典键集合不一致，或 TUI 保存配置丢失 `#3` 任意字段/显式 `0` 边距，或 Studio/Wizard 在长 `UiTree` JSON / 大间距下突破物理高度 `H`。

## 关键决策

- **视觉定稿交接与已知差量（用户明确决定）**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
|---|---|---|---|---|---|
| `assets/final-hud-v2-r5.html`（来源 `.spec-dev/visual/16277-1797143350/content/final-hud-v2-r5.html`，SHA-256 `664b410e1a6ae8d61d8b82c0e95803329a72ab94d567e01fdcb385d99f47b10d`，独立内联单文件无外链） | 4 宿主（Claude/Agy 订阅 & API/Codex/Pi）× 宽屏 140 列 & 窄屏 80 列 × 运行中/5s 保留/清除/配置降级态 × 6 主题 × 4 路径风格 | Go 1.27 `CGO_ENABLED=0` 六边形架构 + `uniseg` 东亚宽列宽 + 等价演示（终端字体像素存在模拟器级差异）；完整组件映射表、全部 8 项已知视觉差量与还原要点见 [final-hud-v2-r5-mapping.md](assets/final-hud-v2-r5-mapping.md) | 采纳边距 C（`2/2/1/0`）、`between` + `minGap=4`、三行右锚点、`█░` + ` │ `、6 套 R5 TrueColor 主题、4 级路径压缩（窄屏上限 `min(maxLength,16)`）与 5 级单行降级；全部已知差量均已登记于映射表与下方 Requirements | 原型中模型、配额、速度、费用、5s 倒计时与点击展开抽屉均为前端静态演示数据；真实数据由宿主 Normalizer、Transcript/Rollout/Hook 采集器、计费与配额引擎提供 | 路线图 `2026-12-13-01-agent-hud-v2.md` 记录用户确认 `final-hud-v2-r5` 通过 + 本轮 4 题逐题确认 |

- **单入口有效 Profile 解析、`default` 主题/显式覆写标记与配置异常一致回退（用户明确决定；工程边界为代理选择）**：
  - `default` 及另 5 套主题全部采用 R5 策展 TrueColor 调色板并默认保留全高 `█░` 与 ` │ `。
  - `PresetProfile` 保持 `Theme.Name == ""`、`Theme.Separator == ""` 与 `Theme.Colors` 为零值，由 `EffectiveTheme()` 填充 `ThemePreset(name)` 并写入非序列化 `ExplicitName bool` 与可比较 10 槽值类型 `ExplicitColors ColorOverrideMask`（纯槽位名查询，绝不反向导入 `domain/layout`）。Codex `uitree/color.go` 仅在 `!theme.ExplicitName && !theme.ExplicitColors.Has(slot)` 时映射原生 `status-*` 语义色；一旦任一生效配置层显式设置 `theme.name`（含 `"default"`）或显式设置某 `theme.colors.<slot>` 即透传标准化 `#RRGGBB` / 合法色。
  - **单入口解析与异常一致性**：`config.ResolveForHost(base, hostID)` 按严格顺序 `preset → global → workspace → hostOverride` 一次性展开，记录 `PiPaddingTopExplicit bool`（`hostOverrides["pi"].Layout.PaddingTop != nil`）后清空 `HostOverrides = nil`，再叠加 CLI 显式覆写；`RenderService`、`PreviewService`、`Builder.Build`、`EffectiveRows` 与 `Emitter` 均消费同一份已解析 Profile。遇到 `port.ErrWorkspaceConfigInvalid` 时，`PreviewService` 与 `RenderService` 统一保留合法全局视觉 Profile（不误回退默认 `full`），同时保持 `#2` 的异常强制离线策略。
  - **`ConfigService.Get` 契约保真**：在序列化展示副本上补齐有效 `Theme`（`Name`/`Icons`/`Separator`/`Colors`）与 `Layout`（`PaddingLeft`/`PaddingRight`/`PaddingTop`/`RowGap`/`AlignMode`/`MinGap`/`Path`）默认值；该展示副本严禁回流至配置合并或显式标记推断。详见 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md)。
- **真实宽度契约、确定性边距收缩与全域可行垂直预算（用户明确决定；闭式公式为代理选择）**：
  - **真实宽度与 21–23 列边距收缩**：4 个 `HostNormalizer.DetectWidth` 仅在宽度未知时使用默认 `120`；已知正宽度取消 `min 20` 人工抬升（仍保留传入非零 `horizPadding` 的兼容扣减）；Claude 扣框架 `4` 列后 `<= 0` 返回哨兵 `-1`（`Builder`/`Emitter` 视 `< 0` 为无可用列直接输出空帧，严格区分 `0` = 无宽度限制）。`RenderService`（含 `RenderFallback`）向 `DetectWidth` 恒传 `0`。在 `Builder.Build` 中当 `HostWidth > 0`：
    - 若 `HostWidth <= 20`：`padL = 0, padR = 0`；
    - 若 `HostWidth > 20`：令 `maxTotalPad = HostWidth - 20`；当 `padL + padR > maxTotalPad` 时，循环每次将 `padL` 与 `padR` 中的较大者减 `1`（相等时先减 `padR`，使奇数余量留在 `padL` 优先保留左呼吸边距，且尽可能保留非对称显式配置），最终 `ContentWidth = HostWidth - padL - padR >= 20`（例：默认 `2/2` 在 `21/22/23/24` 列分别收敛为 `1/0`、`1/1`、`2/1`、`2/2`；非对称 `6/1` 在 `24` 列收敛为 `3/1`）。
  - **高度来源、`Notice` 唯一发射阶段格式化与全域可行垂直预算 `layout.ApplyVerticalBudget(ir *LayoutIR, heightBudget int, hostReservedLines int, hasVisibleExtensionStatus bool)`**：
    - 高度来源：Pi 取 `payload.terminal_height`（`activeTui?.terminal?.rows > stdout.rows(isTTY) > env.LINES > 0`）> `env["LINES"]` > `0`；Claude / Agy / Codex 取正整数 `env["LINES"]` > `0`（`0` 表示高度未知）。`configuredTop` 为已应用 Pi `below`/`above` 槽位策略后的顶部留白值。
    - **冻结 `Notice` 所有权与唯一格式化阶段**：`ir.Notice` 始终仅保存**原始未加前缀文本**（绝不在 `RenderService` 或 `ApplyVerticalBudget` 中提前拼接 `"⚠ "`/`"! "` 防止双前缀）。`RenderService` 附加原始 `ir.Notice` 后先记录裁剪前 `HudNormalHeight`（`bodyRows > 0` 时为 `configuredTop + bodyRows + max(0, bodyRows-1)*configuredGap`，否则 `0`），执行 `ApplyVerticalBudget`（仅用 `strings.TrimSpace(SanitizeText(ir.Notice)) != ""` 判定存在性并按预算决定保留或清空）后再记录裁剪后实际保留的 `HudHasNotice`。格式化、前缀拼接与横向裁剪**唯一发生在发射阶段**：`ansi.Emitter` 与 `uitree.Emitter` 均先守 `ir.HostWidth < 0 || widthBudget < 0` 直接输出空帧，其余均按同一有效宽度回退公式 `effNoticeWidth = ir.ContentWidth`（若 `ir.ContentWidth == 0 && widthBudget > 0` 则回退 `widthBudget`，否则 `0` 无界）调用共享纯领域函数 `layout.FormatNoticeLine(ir.Notice, ascii, effNoticeWidth)`（先清洗，为空返 `""`，否则拼 `"⚠ "`/`"! "` 前缀并在 `effNoticeWidth > 0` 时用统一 `layout.TruncateVisible` 裁至 `<= effNoticeWidth`），保证常规路径与手工构造 `LayoutIR`（`ContentWidth==0, widthBudget>0`）在双发射器侧行为 100% 一致。
    - 设 `bodyRows = len(ir.Rows)`、`noticeRows = 1`（`strings.TrimSpace(SanitizeText(ir.Notice)) != ""` 时，否则 `0`）、`extRows = 1`（`hasVisibleExtensionStatus` 时，否则 `0`）。
    - **纯 `Notice`/空正文前置归零（位于 `hasLimit` 判断之前）**：若 `bodyRows == 0`，立即置 `ir.PaddingTop = 0, ir.RowGap = 0`（确保纯 `Notice` 绝不带顶部空行：`hudCapacity >= 1` 或无高度上限时占 1 行，`hudCapacity == 0` 时在下方分支清空让位第三方状态）。
    - 计算可行总上限 `targetMax`（初始无界 `hasLimit = false`）：
      1. **零跳高软上限**（仅当 `bodyRows > 0 && (noticeRows > 0 || extRows > 0)`）：`normalHeight = configuredTop + bodyRows + max(0, bodyRows-1)*configuredGap`，令 `stableMax = max(normalHeight, extRows + 1)`（确保 24 行正常终端上 1 行 `minimal`/`zen` + `top=0` 不因第三方 `setStatus` 被清空），施加 `targetMax = min(targetMax, stableMax)`，`hasLimit = true`。
      2. **终端硬上限**（当 `heightBudget > 0`）：`hostReservedLines` 为 `claude=6`、`agy=6`、`pi(footer)=6`（`extRows` 单独计入不重复扣）、`pi(below|above)=8`、`codex=0`；`heightBudget >= 20` 取 `hardMax = max(1, heightBudget - hostReservedLines)`，`heightBudget < 20` 取 `hardMax = max(1, min(max(1, heightBudget - hostReservedLines), max(1, heightBudget/4)))`，施加 `targetMax = min(targetMax, hardMax)`，`hasLimit = true`。
    - 若 `!hasLimit`：保持当前值（纯 `Notice` 已在前置步骤归零）。
    - 若 `hasLimit`：计算 HUD 可用容量 **`hudCapacity = max(0, targetMax - extRows)`**，保证 `resultHUDLines + extRows <= targetMax` 对全部组合恒成立：
      - `hudCapacity == 0`：清空 `ir.Rows = nil, ir.Notice = "", ir.PaddingTop = 0, ir.RowGap = 0`（让出唯一可用行给独立第三方状态，总高 `0 + extRows <= targetMax`）；
      - `hudCapacity == 1`：置 `ir.PaddingTop = 0, ir.RowGap = 0`；若 `len(ir.Rows) > 0` 则保留 `ir.Rows[:1]` 并清空 `ir.Notice`，否则保留 `ir.Notice`（总高 `1 + extRows <= targetMax`）；
      - `hudCapacity >= 2`：设 `hudLines = top + blocks + max(0, blocks-1)*gap`（`blocks = len(ir.Rows) + noticeRows`）；若 `hudLines > hudCapacity`，依次 ① 递减 `ir.PaddingTop` 至 `0` → ② 递减 `ir.RowGap` 至 `0` → ③ 从底部逐行裁剪 `ir.Rows`（当 `len(ir.Rows) > 0` 时最多裁至留 `ir.Rows[:1]`，连同可选 `ir.Notice` 最多占 `2 <= hudCapacity` 行，绝不越界索引）。
  - **Pi 四元组布局同步、同步缓存限高与共享 Daemon 双向白名单/离线单调收紧**：
    - `adapters/pi/extension.ts` 定义 `hasVisibleText(s)`（剥离 SGR 与非 SGR 控制序列后检查 `.trim().length > 0`），`hasVisibleExtensionStatus` 与实际渲染第三方状态行共用该函数（纯色空白 SGR 不算可见）。
    - 维护四元组布局键 `(width, height, surface, hasVisibleExtensionStatus)` 与 `layoutGeneration`：四元组任一变化即递增 `layoutGeneration` 并调度防抖重绘，丢弃旧 `layoutGeneration` 或旧 `sessionGeneration` 的迟到响应。
    - `port.RenderResult` 与 `daemon.RenderResponse` 新增向后兼容可选字段 `HudNormalHeight`（`hudNormalHeight?: number`，裁剪前 `normalHeight`，纯 Notice/空正文为 `0`）与 `HudHasNotice`（`hudHasNotice?: boolean`，裁剪后实际是否保留 Notice），由扩展随 `cachedLines` 与 `cachedSurface` 一并缓存。同步 `renderSyncLines` 按当前 `(height, surface, extRows)` 计算同步上限：① 若 `height > 0`，先算终端硬上限 `syncHardMax`（与 Go 公式完全一致）；② 仅当 `cachedHudNormalHeight > 0 && surface === cachedSurface && (extRows > 0 || cachedHudHasNotice)` 时叠加零跳高软上限 `syncStableMax = max(cachedHudNormalHeight, extRows + 1)`，取 `syncTargetMax = min(syncHardMax, syncStableMax)`（缺省字段或 `surface` 刚切换时降级为纯终端硬上限保守护栏，等待随即触发的异步权威重绘）；③ 存在有限上限时令 `syncHudCap = max(0, syncTargetMax - extRows)`，仅当 `out.length > syncHudCap` 时按与 Go 一致优先级依次剥离首部空白留白行 → 剥离行间空白 `rowGap` 行 → 按 `syncHudCap == 0` 清空、`== 1` 保首行、`>= 2 && cachedHudHasNotice` 保前 `syncHudCap - 1` 行加末行 Notice、否则截留前 `syncHudCap` 行，再按自身可见性独立追加第三方状态行；收到 `{ok:true, lines:[]}` 清空 `cachedLines` 而不抑制可见第三方状态行。
    - **双向 5 键显示环境白名单 + 单调离线契约**：`adapters/pi/client.ts` 发送端与 `daemon/server.go` 接收端**双向**仅允许 5 键显示环境 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}`（客户端未设键发显式 `""` 清除 Daemon 启动环境继承；服务端丢弃 `req.Env` 中一切白名单之外的键，绝不接受任意环境变量注入）。客户端同时检测本窗口 `AGENT_HUD_OFFLINE`（`1`/`true`/`yes`/`on`，与 `config/network_policy.go` 严格一致），为真时独立设置既有协议字段 `Request.Offline = true`；Daemon 侧执行单调收紧（`effectiveOffline = daemonOffline || req.Offline`），在线客户端绝不放宽离线 Daemon，离线窗口共享在线 Daemon 时也绝不触发任何后台联网刷新。
  - **MCP 合法空帧、在途序号固定与降级双检查、作用域帧缓存、纯内存无应用锁 `RenderFallback` 与 `DoctorService` `UiTree` 结构校验**：
    - 与 `Store` 同源的结构化作用域键：定义统一规范化入口 `canonicalScopeCWD(cwd)`——仅用 `strings.TrimSpace(cwd) == ""` 判定 CWD 缺失（返 `hasCWD=false, cleanCWD=""`）；非空时直接对**原始 `cwd`** 执行词法 `filepath.Clean(cwd)`（绝不对非空路径做 `TrimSpace`，避免 `"/tmp/repo "` 与 `"/tmp/repo"` 碰撞，与 `storage/jsonc/store.go` 使用原始 `cwd` 拼接 `.agent-hud.jsonc` 100% 同源）；`scopeKey` 由 `(hasCWD, cleanCWD, configPath)` 唯一编码。
    - `mcp/server.go` 缺失 `thread.id` 时以 `"default:" + scopeKey` 作 `threadKey`；将**在途获胜序号保护**（`inFlight[threadKey] int` 与 `winningSeq[threadKey] uint64`）与可注入上限（默认 `64`）的**有界帧内容缓存**（`frames[threadKey]`）解耦：请求取得并发槽后在同一 `frameMu` 临界区内原子完成 `reqSeq := s.seq.Add(1)` 与 `inFlight[threadKey]++`（离开获胜门及降级后 `defer` 递减并在 `inFlight==0` 时删除零计数记录且当未缓存于 `frames` 时清理 `winningSeq`）；`frames` 淘汰优先选 `inFlight==0` 条目（淘汰空闲条目时同步清理其 `winningSeq` 与零计数记录防内存增长），即便所有条目均在途被迫淘汰 `frames[k]` 也绝不删除仍在途线程的 `winningSeq[k]`；合法空帧 `"null"` 经原子获胜门（`reqSeq > winningSeq[threadKey]`）更新 `winningSeq`、写入带 `seq`/`scopeKey`/`isValidEmpty:true`/`text:"null"` 的缓存记录并调用 `Commit()`。
    - **降级前后双检查（消除 `RenderFallback` 计算返回窗口竞争）**：所有进入 `degradeFrame(threadKey, reqScopeKey, reqSeq, req)` 的路径在前检 `frameMu` 临界区内统一确定入场水位 `entryWinSeq`（工作池请求取 `reqSeq`；满池拒绝 `reqSeq==0` 时直接快照当前 `winningSeq[threadKey]`，确保即使已早于入场拿到序号的在途 worker 在降级期间获胜提交也能被精确感知）：① **前检（`frameMu` 内）**：若 `frames[threadKey]` 命中同 `reqScopeKey` 且 `isValidEmpty` 返 `"null"`、未过期非空返 `cf.text`；若 `reqSeq > 0 && winningSeq[threadKey] > entryWinSeq` 直接返回安全 `"null"`；② **锁外生成**：仅当未被更新胜者取代时，在锁外调用 `RenderFallback(req)` 生成候选降级帧；③ **后检（返回前再次入 `frameMu`）**：重新检查同 `reqScopeKey` 缓存与 `winningSeq[threadKey] > entryWinSeq`——若降级计算期间已有任意更新胜者提交（含 `"null"`、缓存被淘汰或同线程切换工作区 `Y`），丢弃陈旧候选帧并返回最新同作用域缓存或安全 `"null"`，彻底闭合降级返回窗口竞争。
    - `RenderService.RenderFallback` 保证 **100% 零磁盘 IO 且不等待任何应用层共享锁**（明确限定于应用层锁，不涵盖 Go 标准库内部 `FixedZone` 初始化的 `sync.Once`）：① 有界（上限 `32`）LRU Profile 表 `lastKnownProfiles` 改用写时复制 **`atomic.Pointer[profileSnapshot]`**（写侧在仅限写路径的互斥锁内维护淘汰序并原子发布不可变快照，仅直接 `Render` 或 `PrepareRender` 获胜 `Commit()` 写入；`RenderFallback` 通过无等待 `.Load()` 读取，零 `RWMutex` 读锁阻塞）；② `claude.Normalizer` 实现可选 `port.DisklessNormalizer`（跳过 `~/.claude/settings.json`），且 `host/{claude,agy,pi}/normalizer.go` 全部时间戳解析改用 `time.ParseInLocation(..., time.UTC)` 彻底杜绝冷进程触发 Go `time.Local` 懒加载读取 `/etc/localtime`；③ `i18n.EmbedTranslator` 改用锁外读盘 + `atomic.Pointer` 不可变词典快照并实现无锁 `port.MemoryOnlyTranslator`（注入独立 `layout.NewBuilder(memTr)` 执行构建，绝不等待 `t.mu` 或 `os.ReadFile`）。
    - `DoctorService` 冒烟检查：`port.PreparedRender` 与 `port.RenderResult` 新增 `EmitSucceeded bool`（仅当 `targetEmitter != nil && emitErr == nil` 时为 `true`，普通 `Render()` 保持静默退出 0 契约）；`smokePayloadForHost("codex")` 补齐 `statusline.d.ts` 要求的 `"name": null` 与 `"cwd": cwd`（保持最简不伪造无对应字段）；`DoctorService` 优先调用 `port.RenderWithMetaUseCase.RenderWithMeta`，要求 `err == nil && res.EmitSucceeded`，且对 Codex 通过 `isValidUiTreeJSON(trimmed)` 严格校验根节点只能是 `"null"` 或含合法 `type`（`"row"`/`"col"`/`"text"`/`"bar"`/`"spacer"`）的 JSON 对象（拒绝 `true`/`123`/`{"type":"unknown"}` 等合法 JSON 但非法 `UiTree` 的响应）。
- **跨平台路径、隐私脱敏 OSC-8/快照、`capsule` 边界与 Codex 分隔符/结构化裁剪（代理选择）**：
  - **跨平台路径、原始归属判定与隐私脱敏（遵循 `ADR-0008` 与 `#2`）**：
    - 严格执行顺序：**先识别类型与原始家目录归属 → 再判定敏感性与脱敏展示**。先在原始未脱敏路径组件上识别 UNC（`\\host\share` / `//host/share`，锚点 `//host/share`）、Windows 盘符绝对路径（`^[A-Za-z]:[\\/]`，锚点 `<Drive>:`，反斜杠归一化为 `/`）、盘符相对路径（`D:foo`，非绝对路径不替换 `~` 不生链接）与 POSIX 路径（`/`，保留文件名内合法反斜杠）；仅当 `HomeDir` 属于同路径类型且在其根目录之下至少含一级非空子目录（排除 `""`、`"/"`、`"D:"`/`"D:/"`、`"//server/share"`）且原始路径组件按分隔符边界真正归属于 `HomeDir` 时，才替换为 `~`（杜绝 `/Users/a@example.com` 与 `/Users/b@example.com/repo` 先脱敏撞前缀误得 `~/repo`）。
    - 新增专用纯领域路径脱敏函数 `layout.RedactPathSensitive(raw string) (display string, sensitive bool)`——仅处理控制/转义字符并检测替换邮箱、API 密钥/Token、凭据或内部 `agy-<12hex>` 账户标识（命中时置 `sensitive=true`），**绝不做 `48` 列长度截断、绝不折叠或修剪目录名内合法连续空格**（路径宽度完全交由 `FormatSmartPath` 处理，不影响既有 `RedactText`/`RedactSensitive` 语义）。敏感判定始终覆盖**原始完整路径 `raw`**；若 `sensitive == true`，对 `~` 替换后的剩余展示组件执行脱敏并强制关闭 `SpanLink` 降级为普通 `SpanText`。
    - **会话快照与 `inspect` 隐私闭合（补齐 `ADR-0008:11` / `S1:23`）**：`storage/cache/session_snapshot.go` 的 `cloneAndRedactSessionSnapshot` 同步对落盘副本的 `CWD`、`State.Workspace.{CWD, ProjectDir, ProjectName}` 调用 `layout.RedactPathSensitive`，杜绝敏感路径以明文落入磁盘快照；`app/inspect_service.go` 遇已脱敏快照路径时，若调用方实时 `req.CWD` 脱敏后与 `snap.CWD` 一致则仅在内存中以实时 `req.CWD` 执行只读补采（且报告输出仅展示脱敏路径），否则跳过依赖目录存在的补采，避免探查含 `***` 的伪路径。
    - 普通路径由 `ansi/sanitizer.go`（位于 `adapter` 层可安全用 `net/url`）编码 `file://` URI（POSIX `file:///tmp/a%20%20b/%23x%3Fy/100%25done`、Windows `file:///D:/work/repo`、UNC `file://server/share/apps/MDM`），遇控制符或非法目标降级纯文本。
  - **精确 `capsule` 截断边界（`1..4` 列）与统一 1 列普通截断**：`SpanVisibleWidth` 与 `layout.TruncateVisible` 由 `Builder` 与 `ansi.Emitter` 共用（废除 `ansi/emitter.go` 独立分歧截断分支）。冻结 `layout.TruncateVisible(s, maxCols, ell)` 在 `ellW >= maxCols`（含 `maxCols == 1`）的确定性规则：优先保留可容纳的首字素簇（如 `"Alpha"` 于 `1` 列得 `"A"`）；若首字素宽超过 `maxCols`（如双宽 `"中"` 或 2 列组合 Emoji 于 `1` 列）且 `ellW <= maxCols`，返回 `ell`（`"…"` / ASCII `"."`），确保 1 列下绝不产出空串导致误折叠行。给定 `sp.Capsule == true` 与可用列宽 `rem`：① 若 `MeasureVisibleWidth(sp.Text)+2 <= rem` 保持完整胶囊（如 `"A"` 于 `3` 列得 `[A]`/` A `，`"中"` 于 `4` 列得 `[中]`/` 中 `）；② 否则若 `rem >= 4` 且首字素宽 + 省略号宽 + `2 <= rem` 保留胶囊并在内部截断（如 `"Alpha"` 于 `4` 列得 `[A…]`/` A… `）；③ 其余情况先取消 `sp.Capsule = false`，再调用上述统一 `layout.TruncateVisible` 截断至 `rem` 列（`"中"` 于 `3` 列得 `"中"`、`"中"` 于 `1` 列得 `"…"`、`"Alpha"` 于 `1` 列得 `"A"`），随后再包裹 SGR/OSC-8 确保 `\x1b[0m` 闭合。明确“行末无未着色尾随空格”不排除行末胶囊自身带背景色的 1 格内边距。
  - **跨段字素边界护栏、Codex 4 分类分隔符零漂移与行宽感知的结构化裁剪**：
    - 新增共享函数 `layout.SanitizeSeparator(rawSep string) string`（`Builder`、`ansi.Emitter`、`uitree.Emitter` 共用）：先执行 `SanitizeText(rawSep)`，再剥离首部零宽组合/变体选择符/ZWJ/肤色修饰符（如 `U+FE00..U+FE0F`、`U+E0100..U+E01EF`、`U+200D`、`U+200C`、`U+1F3FB..U+1F3FF` 及零宽 `Mn`/`Me`/`Cf`），防止分隔符（如 `"\uFE0F|"`）附着前段末字符（如 `⚠`）将列宽隐式抬升；同时 `Builder` 与 `ansi.Emitter` 对拼接后的**完整单行纯文本**执行最终 `MeasureVisibleWidth` 复测护栏，确保任何跨段字素结合都不突破 `ContentWidth`/`HostWidth`。
    - Codex `uitree.Emitter`：段内多 run 包裹 `row(gap:0)` 保留精确段内空格（不 `TrimSpace`）；**所有 `row(gap > 0)` 容器内的每个段及分隔符子项必须包装为显式元素节点（`text` 或 `row`），绝不发射相邻裸字符串**（防 Codex 按 `statusline.d.ts:87-96` 将相邻裸字符串合并为单布局项吞掉 `gap`）；段间（及 `flow` 左右连接）按 4 类精确映射：① 零宽（`sep == ""` 或 `MeasureVisibleWidth(sep) == 0`，如清洗后 `"\t"`）省略分隔符节点、用 `row(gap:0, wrap:"wrap")`；② 纯 ASCII 空格 `' '`（`len(sep) > 0 && strings.Trim(sep, " ") == ""`，如 `"  "`）省略分隔符节点、用 `row(gap:len(sep), wrap:"wrap")`（左右段为独立元素）；③ 首尾恰各 1 个 ASCII 空格且核心可见宽 `> 0`（如 `" │ "`/`" | "`/`" · "`）修剪首尾 1 空格放 `row(gap:1, wrap:"wrap")`；④ 其余非空分隔符（单侧空格 `" |"`/`"| "`、多空格 `"  |  "`、全角空格 `"\u3000|\u3000"`、裸 `"|"`）原样保留 `sep` 放 `row(gap:0, wrap:"wrap")`；`enforceLimits` 接收有效逻辑行宽 `effWidth`（`ir.ContentWidth > 0 ? ir.ContentWidth : widthBudget`），按容器角色（`root`/`side`/`segment`/`bar`）连带相邻分隔符整段裁剪，向真正末尾保留行追加省略号前须预留省略号及节点间距（必要时就地截断末文本节点），并用 `uniseg` 字素边界截断不撕裂 Emoji/ZWJ，同时满足最终保留行宽 `<= effWidth` 与四项协议硬上限。
- **配置存在性校验、JSONC AST 严格校验与整数等价规范化、TUI 全层物理视口与 `hujson` 注释边界（用户明确决定 + 代理细化）**：
  - `layout.{paddingLeft,paddingRight,paddingTop,rowGap,minGap}` 与 `layout.path.{depth,maxLength}` 均用 `*int`。职责严格分层：① **原始 JSONC AST 预校验（`jsonc/store.go` 对 `hujson.Value`）**负责与非递归 Schema 的 JSON 存在性与节点类型 100% 对齐——拒绝容器节点（`layout`、`layout.narrow`、`layout.path`、`theme`、`theme.colors`、`hostOverrides`、`hostOverrides.<host>` 及其内部容器）和新增叶子字段的显式 JSON `null`/错类型、空枚举字符串及 `hostOverrides.<host>` 内任意 `"hostOverrides"` 键（含 `{}`/`null`）；对新增整数字段按精确数学值判整（拒绝 `1.5` 等小数），仅在**标准化解码副本**上将 Schema 合法的等价整数写法（`1.0`、`1e0`）规范化为十进制整数 token（原 CST 保持不动）；在剥离工作区 `customSegments` 后直接校验原始安全覆盖层；② **已解码 `config.ValidateProfile`** 负责全部调用路径（CLI/TUI/IPC/内存 Profile）的取值范围与语义约束校验；`schemas/config.schema.json` 用非递归 `$defs/hostOverrideProfile` 与上述 AST/语义规则 100% 对齐。
  - TUI Config Studio Section 4 主题项提供 `inherit` + 6 套显式主题，Section 2/4 单字段恢复继承（`Backspace`/`u`）**仅删除当前编辑作用域的该字段**（最终 Codex 是否用语义色由全部配置层合并后的 `ExplicitName`/`ExplicitColors` 决定，且重置 `theme.name` 不误删显式 `theme.colors.*`；遵循 `ADR-0003` 与锁定 `hujson.Patch` `removeAt` 注释归属契约：保存 100% 保留文件头注释、所有未改动节点/兄弟字段注释以及与被删除成员之间存在空行分隔的父块注释；仅直接归属被删除成员/值的行内注释及无空行紧邻其上的前导注释随该成员移除）；Section 2 用声明式字段描述表规避 `+/-` 冲突；`WizardModel.buildDraftProfile()` 继承已有全局 `Layout` 基线（与保存时合并已有配置对齐，确保大间距布局在 Wizard 实时预览可达）；`PreviewDock.CycleCompactTab()` 同步更新 `d.Format`；`StudioModel`/`WizardModel` 对外层标题、导航/步进条、预览区、正文/表单/弹窗与底栏执行**全层统一物理视口预算**——移除所有可突破小视口的硬编码最小下限（`innerW>=40`、`max(16,...)`、`max(1,...)`、`navW>=20`、`bodyH>=4`、`vpW>=24`、`vpH>=2`、`boxW>=36`），隐藏块（如极小视口省略的预览盒）直接从拼接列表移除不留幽灵空行，极窄 `<24` 列切换单当前分区标签 + 可滚动正文，按真实 `canvasW = boxWidth - style.GetHorizontalFrameSize()` 与 `maxContentLines = maxBoxH - style.GetVerticalFrameSize()` 裁剪 ANSI 与硬折行 `UiTree` JSON，渲染收口复核确保全尺寸（含 `16×10`）均严格满足总物理行数 `== H`、底栏固定 `H-1`、每行宽 `<= W`。
- **受影响既有测试迁移清单（严守 `internal/arch_test.go`）**：
  - **纯领域测试（严禁导入 `internal/adapter/...`）**：`internal/domain/layout/builder_test.go` 与 `polish_fixes_test.go` 保留纯 `LayoutIR` / `SpanVisibleWidth` / 降级状态断言并更新 `renderPlainRows` 为单行无拆行辅助函数；保持 `FormatMetric` 既有签名不变（新增内部 `formatMetricEx`）使 `layout/metric_test.go` 零破坏。
  - **真实 `Builder → ANSI` 集成测试**：新建/扩展于 `internal/adapter/outbound/emitter/ansi/emitter_test.go` 与 `internal/app/`（完全遵守 `arch_test.go` 领域测试零 `adapter` 导入红线）。
  - **其余同步迁移断言**：`cli/render_cli_test.go`（TrueColor `#e0af68` 与顶空行）、`cli/preview_cli_test.go`（`paddingTop=1` 行数与 `full(80)` 不拆行）、`cli/doctor_cli_test.go:54`（`compact` 含顶空行为 3 行）、`app/preview_draft_and_inspect_test.go:77`（拆分宽屏模块存在性与窄屏降级断言）、`uitree/emitter_test.go`（显式标记替代改 `DefaultTheme()`）、`uitree/spacing_test.go`（段内 `gap:0` 保空格与段间 `gap:1`）、`tui/review_fixes_test.go`（Section 4 索引偏移）、`i18n/translator_test.go:145`（必需键迁移为新 Section 2/4 键）。

## 方案设计

### 1. 六边形分层变更全景

```text
internal/
├── domain/
│   ├── config/
│   │   ├── themes.go         # 新增：6 套 R5 TrueColor 主题、ThemePreset(name)、ThemeNames()、ColorOverrideMask（纯槽位名查询）
│   │   ├── profile.go        # 扩展：LayoutSpec(6新字段+PathSpec *int)、ThemeSpec(Name+显式标记+Capsule)、ResolveForHost 单入口解析（含 PiPaddingTopExplicit）
│   │   ├── presets.go        # 更新：full 三行右锚点 + narrow.hideSegments=["environment","session"]；Theme 保留空 Name/Separator/Colors
│   │   ├── validate.go       # 扩展：全量新字段存在性校验（拒 path.depth=0 / path.maxLength=0 / 空枚举）、白名单与 coerce
│   │   ├── diff.go           # 扩展：DiffProfile / isEmptyProfile 覆盖全部新字段（指针零值保真，忽略 json:"-" 标记）
│   │   └── merge.go          # 扩展：ApplyGlobalProfile / MergeWorkspaceOverlay / cloneProfile 覆盖全部新字段
│   ├── hud/
│   │   └── state.go          # 扩展：WorkspaceInfo.HomeDir(json:"-"), CanonicalState.{Surface,HeightBudget,NoColor,HasExtensionStatus}(json:"-")
│   └── layout/
│       ├── ir.go             # 扩展：LayoutIR 几何/对齐/NoColor 字段、RowNode.MinGap、Span.Capsule、SpanVisibleWidth、FormatNoticeLine
│       ├── sanitize.go       # 扩展：SanitizeSeparator（剥离首部零宽组合/VS/ZWJ/肤色修饰符防跨段字素粘连）
│       ├── width.go          # 统一：TruncateVisible 1 列确定性字素截断（首字素不可纳时回退 ellipsis，与 ANSI 共用）
│       ├── redact.go         # 新增：RedactPathSensitive（零长度截断、保合法空白、显式 sensitive bool）
│       ├── path.go           # 新增：FormatSmartPath（在原始路径组件上识类型与非根 $HOME->~、4 风格、逐级左至右停止 4 级压缩）
│       ├── metric.go         # 扩展：内部 formatMetricEx(compactBars, omitExtra)（保留 FormatMetric 签名），窄屏/L3 统一 min(wide, narrow)
│       ├── builder.go        # 重构：确定性边距收缩、独立 degradeState 五级单行降级（含 L5b 保护 speed、核心段可行分配与整行拼接复测）、全域可行 ApplyVerticalBudget
│       └── segments.go       # 扩展：renderProject 先判定原始归属再接 RedactPathSensitive + smart path 隐私门；renderDuration 隐藏<=0s & 1..59s -> Ns；status/model 标 Capsule
├── port/
│   ├── inbound.go            # 扩展：PreviewRequest.Theme；PreparedRender/RenderResult 增 EmitSucceeded、HudNormalHeight、HudHasNotice
│   └── outbound.go           # 扩展：可选 DisklessNormalizer / MemoryOnlyTranslator 接口（零破坏）
├── app/
│   ├── render_service.go     # 更新：DetectWidth 恒传 0、ResolveForHost、注入 HomeDir/NoColor/HeightBudget、ApplyVerticalBudget、记录 EmitSucceeded/HudNormalHeight/HudHasNotice、无应用层锁 RenderFallback（atomic.Pointer 32-LRU + UTC + 无锁翻译）+ 同源结构化作用域键
│   ├── preview_service.go    # 更新：ErrWorkspaceConfigInvalid 保留全局 Profile、ResolveForHost 后叠 CLI flags（含 req.Theme）、深路径样例
│   ├── inspect_service.go    # 更新：兼容已脱敏快照路径（匹配实时 req.CWD 仅内存只读补采、不回显敏感原文，否则跳过目录补采）
│   ├── config_service.go     # 更新：Get 在展示副本补齐有效 Theme/Layout 默认值（零回流）
│   └── doctor_service.go     # 更新：补齐 Codex 冒烟 payload name/cwd，经 RenderWithMetaUseCase 校验 EmitSucceeded + isValidUiTreeJSON
└── adapter/
    ├── inbound/
    │   ├── cli/root.go       # 扩展：preview --theme
    │   ├── daemon/           # 扩展：protocol.go/server.go 透传可选 hudNormalHeight/hudHasNotice、接收侧 5 键环境白名单过滤与单调离线收紧
    │   ├── mcp/server.go     # 修复：合法空 UiTree("null") 带 seq+scopeKey 进获胜门；inFlight 固定 winningSeq 与可注入上限 64-帧缓存解耦（空闲淘汰同步清理）；degradeFrame 前后双检查 + 满池入场水位；同源结构化 scopeKey
    │   └── tui/              # 更新：theme.go、studio_forms.go、studio_layout.go、studio.go/wizard.go(全层统一物理视口预算含极小视口降级、Wizard 继承全局 Layout 基线)、preview_dock.go(无人工最小钳制+JSON 硬折行+CycleCompactTab 同步+Env 透传)
    └── outbound/
        ├── emitter/
        │   ├── ansi/         # 重构：emitter.go(真实缩进/顶留白/between|flow/行级 MinGap/NO_COLOR/capsule 1..4 列边界/共用 SanitizeSeparator+TruncateVisible+FormatNoticeLine/整行拼接复测/零拆行)；sanitizer.go(file:// URI 百分号编码含 Windows/UNC)；新增 emitter_test.go 承接真实 Builder->ANSI 测试
        │   └── uitree/       # 重构：color.go(ExplicitName/ColorOverrideMask)；emitter.go(段内 gap:0 保空格/row(gap>0) 显式元素包装禁裸字符串合并/4 分类 SanitizeSeparator 零漂移/共用 FormatNoticeLine 有效宽度回退/左右组行级 MinGap+between|flow/col.gap=rowGap/capsule 降级)；limits.go(行宽感知的容器角色整段裁剪与省略号预留/uniseg 字素截断)
        ├── host/{claude,agy,pi,codex}/normalizer.go # 修复：取消已知正宽度 20 列抬升（Claude <=0 返 -1）；全部时间戳改用 time.ParseInLocation(..., time.UTC) 零 /etc/localtime 读取；claude 实现 DisklessNormalizer；pi 解析 surface/terminal_height/has_extension_status
        ├── i18n/             # 扩展：translator.go 改用锁外读盘 + atomic.Pointer 快照并实现无锁 MemoryOnlyTranslator；5 语 locales/*.json 同步新增键与必需键门禁
        └── storage/
            ├── cache/session_snapshot.go # 扩展：cloneAndRedactSessionSnapshot 对持久化副本路径字段调用 RedactPathSensitive 零明文落盘
            └── jsonc/store.go            # 修复：AST 阶段拒绝父容器/叶子显式 null、空枚举与空嵌套 hostOverrides，并在解码副本规范化 1.0/1e0 等价整数；工作区剥离 customSegments 后直验原始安全覆盖层
adapters/pi/
├── state.ts                  # 扩展：toPayload 透传 surface、terminal_height、has_extension_status
├── client.ts                 # 扩展：每次 render 透传 5 键白名单显示环境 {NO_COLOR,TERM,HOME,USERPROFILE,LINES}（显式空串清继承），将本窗口 AGENT_HUD_OFFLINE 映射至 Request.Offline，接收可选 hudNormalHeight/hudHasNotice
└── extension.ts              # 扩展：SGR 剥离可见判定、四元组重绘、旧代次拒收与基于 hudNormalHeight/hudHasNotice+硬上限的同步失配缓存限高裁剪
schemas/config.schema.json    # 同步全部新增字段约束与非递归 $defs/hostOverrideProfile
```

### 2. 五级单行渐进降级（独立 `degradeState` + 严格终止与可行性不变量）

统一单行宽度公式（仅左右均非空时计中间开销）：
- `between`：`leftW + rowMinGap + rightW`
- `flow`：`leftW + sepW + rightW`

`Builder` 为每行维护独立 `degradeState{pathBudget, gitCompact, compactBars, stripDetails, quotaPrimaryPercentOnly, rowMinGap}`。宽屏从初始态出发；窄屏（`HostWidth < Breakpoint`）基线默认启用：`Narrow.Rows`/`Narrow.HideSegments`、窄路径上限 `effectiveMaxLength = min(configuredMaxLength, 16)`、`gitCompact = true`、`compactBars = true`（柱宽取 `min(wideCells, narrowCells)` 绝不反向扩大）、`stripDetails = true`（隐藏 `(used/limit)`、`(+N)`、`(reset)`、`(in↑ out↓)`、`TTFT`/`avg`、`(Today/Week)`、模式/思考强度/角色/bg/art 后缀、限 1 工具芯片、次要配额桶纯百分比）。

各阶段**至多执行一次**（禁止回退），首次满足 `rowWidth <= ContentWidth` 即停止（仅 L1 含下述 8 列可读底线升级例外）：
1. **L1 动态路径压缩**：若行含 `project`，计算当前阶段实际存在的兄弟段、分隔符、中间间距（`between` 为 `rowMinGap`，`flow` 为 `sepW`，单侧为 `0`）与当前仍存在的 ` (+N)` 宽度得 `siblingW`；令 `availPathCols = ContentWidth - siblingW`、`dynamicBudget = min(effectiveMaxLength, max(8, availPathCols))`（绝不向格式化器传入 `< 8` 的 `dynamicBudget`），调用 `FormatSmartPath` 按**逐级左至右停止**压缩（遇到首个 `<= dynamicBudget` 即停）。**L1 升级例外**：若 `availPathCols < 8` 且未压缩路径宽 `> availPathCols`（且行含未紧缩的 `git`），即使压缩结果恰好 `<= ContentWidth` 仍继续升级 L2 紧缩 Git，避免先压毁路径；若自然路径本就 `<= availPathCols`（如 `"MDM"` = 3 列）且整行满足，立即停止不触碰 Git。
2. **L2 Git 紧缩**：置 `gitCompact = true`（不触发 L3 缩柱与 L4 删括号），若行含 `project` 则以最新兄弟宽重跑 L1 一次。
3. **L3 进度条单调缩小**：置 `compactBars = true`，所有柱宽收敛为 `min(currentCells, NarrowBarWidth)`（保留 `barStyle="none"`，不提前删 `(used/limit)`），次要配额桶退为纯百分比。
4. **L4 剥离次要括号与后缀**：置 `stripDetails = true`（此时移除 `(+N)` 等全部次要明细），若行含 `project` 则以最新兄弟宽重跑 L1 一次。
5. **L5 三段式低优裁剪与可行核心分配**（L5a/L5c 淘汰循环每轮严格删去至少 1 段，L5b 至多执行 2 次单向状态切换，全过程有限步必终止）：
   - **L5a 常规低优裁剪**：依次移除 `session` → `environment` → `memory` → `custom:*` → `mcp` → `tasks` → `agents` → `duration` → `tokens` → `cache`。
   - **L5b Row2 右锚点 `speed` 保护**：若行同时含 `speed` 与 `quota` 且仍超 `ContentWidth`，先置 `quotaPrimaryPercentOnly = true`（将配额主柱退为纯百分比，默认几何与默认分隔符下 80 列日文满额四桶 + `~68 tok/s` 由 78 列降至 72 列 `<= 76` 列且保留完整 `minGap=4`）；若仍超宽（如超宽自定义分隔符），先仅将当前行 `RowNode.MinGap` 退让至 `1` 再判断，避免过早删除 `speed`（仍超宽则合法进入 L5c 守零溢出）。
   - **L5c 剩余淘汰与可行核心预算分配**：若仍超宽，继续依次移除 `speed` → `git` → `project` → `tools` → `quota` → `cost`；若仍超宽则先将当前行 `RowNode.MinGap` 退至 `1`。当剩余核心段（如 `status`/`model`/`context`）仍超 `ContentWidth` 时：定义最低可辨识宽度 `minW("context")=4`（先去柱保百分比）、`minW("model")=4`、`minW("status")=3`、其余 `3`；按淘汰顺序（`status` → `model` → `context` 最后存活）在 `sum(minW) + overhead > ContentWidth && len(remaining) > 1` 时逐个淘汰低优核心段，直到可行或仅剩 1 段；随后将 `avail = ContentWidth - overhead` 优先满足各存活段 `minW`，再按 `context`（上限 `min(contextW, max(minW, avail/3))`）→ `model` → `status` 分配余量并逐段截断（单段剩余直接用 `ContentWidth`，`capsule` 按精确 `1..4` 列规则剥离/截断），数学保证任意 `ContentWidth >= 1` 恒可行、单行零溢出且永不拆行。

## ADDED Requirements

### Requirement: 动态四级路径智能压缩、跨平台锚点与隐私安全 OSC-8 链接保真

`layout.FormatSmartPath`、`project` 段与 `ansi.SanitizeURL` SHALL 先识别跨平台路径类型与根目录再执行非根 `$HOME -> ~` 替换与字素簇安全四级渐进压缩；对命中敏感信息的路径优先执行展示脱敏并关闭可点击链接；对普通绝对路径由 ANSI 出站适配器完成合法 `file://` URI 编码（Codex `UiTree` 保持纯文本）。

- 路径来源与类型识别：`Workspace.ProjectDir` > `Workspace.CWD` > `Workspace.ProjectName`。先识别 UNC（`\\host\share` / `//host/share`，锚点 `//host/share`）、Windows 盘符绝对路径（`^[A-Za-z]:[\\/]`，锚点 `<Drive>:`，反斜杠归一化为 `/`）、盘符相对路径（`D:foo`，非绝对路径不替换 `~` 不生链接）与 POSIX 路径（`/`，保留文件名内合法反斜杠）。
- 非根家目录替换：仅当 `HomeDir` 属于同路径类型且在其根目录之下至少含一级非空子目录（严格排除 `""`、`"/"`、`"D:"`/`"D:/"`、`"//server/share"`）时按分隔符边界替换为 `~`；`HomeDir` 由上层经 `WorkspaceInfo.HomeDir`（`json:"-"`）注入，领域层严禁导入 `os` 或 `net/url`。
- 风格、窄屏上限与逐级左至右四级压缩：`basename` 取末级；`tail` 取末 `depth` 级（默认 `2`）；`fish`（默认）缩写全部中间目录（隐藏目录保留 `.` + 次字素簇如 `.w`）；`full` 从完整路径出发。窄屏基线上限 `effectiveMaxLength = min(configuredMaxLength, 16)`；超 `limit` 时按 L0 完整 → L1 **自左向右逐个中间目录缩写，遇到首个 `<= limit` 立即停止** → L2 `<anchor>/…/<leaf>`（ASCII `.`）→ L3 `…/<leaf>` → L4 仅保 `<leaf>` 并在超长时按字素簇截断为 `<leaf_prefix>…`。
- 隐私、原始归属判定与安全 OSC-8/快照脱敏：先在原始未脱敏路径组件上执行同类型非根 `HomeDir -> ~` 归属判定；敏感判定始终经专用 `layout.RedactPathSensitive(raw)` 覆盖原始完整路径 `raw`（零长度截断、保留目录名连续空格，仅检测并脱敏邮箱、API 密钥/Token、凭据或内部 `agy-<12hex>` 账户标识）；若 `sensitive == true`，对 `~` 替换后的剩余展示组件执行脱敏并强制关闭 `SpanLink` 降级为普通 `SpanText`；`cloneAndRedactSessionSnapshot` 同步对落盘快照的 `CWD`/`Workspace` 路径脱敏（`InspectService` 对匹配实时 `req.CWD` 仅内存只读补采、绝不回显原文）。普通绝对路径宽度仅由 `FormatSmartPath` 处理，并由 `ansi/sanitizer.go` 完成百分号编码（空格/`#`/`?`/`%`，POSIX `file:///...`、Windows `file:///D:/...`、UNC `file://server/share/...`），非法控制符降级纯文本。

#### Scenario: 四风格、跨平台根/UNC 守卫、原始家目录归属、长路径/双空格保真、快照脱敏与特殊字符 OSC-8 编码

- **GIVEN** `HomeDir="/Users/maverick"`（另含 `HomeDir=""`、`HomeDir="/"`、`HomeDir="D:\\"`、`HomeDir="\\\\server\\share\\"` 及含邮箱家目录 `HomeDir="/Users/a@example.com"` 边界）与七组路径：① `/Users/maverick/workspace/项目中心/.worktrees/MDM`（49 列 `> 48`）、② `/Users/maverick2/repo/MDM`、③ `/Users/maverick/workspace/very-long-service-directory-name`（58 列 `> 48`）、④ `D:\work\apps\MDM` 与 `\\server\share\apps\MDM` 与 `D:rel\repo`、⑤ `/tmp/a  b/#x?y/100%done`（含连续双空格）、⑥ `/tmp/dev@example.com/repo`（执行可写渲染并持久化 `SessionSnapshot`）、⑦ 配合 `HomeDir="/Users/a@example.com"` 分别输入 `/Users/a@example.com/repo` 与 `/Users/b@example.com/repo`
- **WHEN** 对 ① 分别以 `fish(24)`、`tail(2,24)`、`basename`、`full(maxLength=40, dynamicBudget=40/16/10/6)` 调用路径压缩，并对 ②–⑦ 分别经路径脱敏/压缩 + ANSI/Codex 发射及落盘快照字节与 `InspectService` 核验
- **THEN** ①（49 列）与 ③（58 列）及 ⑤（双空格）均不被 `RedactPathSensitive` 截断或误判敏感（`sensitive==false` 且保留 OSC-8）：① 中 `fish` 产出 `~/w/项/.w/MDM`（13 列），`tail` 产出 `.worktrees/MDM`（14 列），`basename` 产出 `MDM`（3 列），`full` 依次产出 35 列完整路径（L0）→ 13 列（L1）→ `~/…/MDM`（L2）→ `…/MDM`（L3）；② 及全部空/POSIX 根/Windows 盘符根/UNC 共享根 `HomeDir` 绝不误替换 `~`；③ 在 `maxLength=16` 产出 `very-long-servi…`（16 列）；④ `D:\work\apps\MDM` 生成 `file:///D:/work/apps/MDM`、`\\server\share\apps\MDM` 生成 `file://server/share/apps/MDM`、`D:rel\repo` 不生链接；⑤ 保留连续双空格并生成 `file:///tmp/a%20%20b/%23x%3Fy/100%25done`；⑥ 展示脱敏、不输出 OSC-8 且落盘 `SessionSnapshot` JSON 字节零明文邮箱（`InspectService` 不回显明文）；⑦ 中同属家目录 `/Users/a@example.com/repo` 得 `~/repo`、异主目录 `/Users/b@example.com/repo` 绝不误得 `~/repo` 而得 `/Users/***/repo` 且两者均关闭 OSC-8；Codex 全部输出纯文本无 `file://`

#### Scenario: 宽屏 Row 1 动态剩余预算逐级左至右停止与 L1 底线触发 L2 Git 紧缩

- **GIVEN** `style="full"`、`maxLength=40`、`narrow.breakpoint=80`、`paddingLeft=2, paddingRight=2, minGap=4`，路径 `/Users/maverick/workspace/company/apps/MDM`（`~` 后 28 列）、`ExtraDirCount=2`（` (+2)` 5 列）与确定兄弟段：`status="● READY"`（7）、`model="Opus 4.6"`（8）、`context="ctx ████░░░░░░ 40%"`（18）、`git="⎇ feat/layout [!4] +12 -3"`（25）、`Right="14m │ $0.48"`（11），扣除路径本体后 `siblingW = 90` 列
- **WHEN** 分别在 `140` 列（`contentW=136`）、`112` 列（`contentW=108`）与 `98` 列（`contentW=94`，均 `>= 80` 宽屏）构建 Row 1 `LayoutIR`
- **THEN** `140` 列下 `availPathCols=46 >= 28` 显示完整 28 列 `~/workspace/company/apps/MDM`；`112` 列下 `availPathCols=18` 按逐级左至右首次满足即停输出 **`~/w/c/apps/MDM`**（14 列 `<= 18`，总宽 `104 <= 108`）且完整保留 Git `[!4] +12 -3`；`98` 列下 `availPathCols=4 < 8` 且未压缩路径 `28 > 4`，L1 守住 8 列底线后升级 L2 紧缩 Git 为 `⎇ feat/layout*`（14 列，释放 11 列得 `availPathCols=15`）再重跑 L1 一次停在 **`~/w/c/apps/MDM`**（14 列，总宽 `93 <= 94`）

### Requirement: 六套内置主题库、显式覆盖标记与胶囊降级

`domain/config` 与双发射器 SHALL 提供 `default`、`tokyo-night`、`catppuccin-mocha`、`nord`、`minimal-mono`、`capsule` 六套内置 TrueColor 主题（与布局预设正交），默认保留全高 `█░` 与 ` │ ` 并完整兼容 `ascii`/`blocks`/`squares`/自定义 glyph；通过单入口 `ResolveForHost` 维护 `ExplicitName` + 10 槽 `ColorOverrideMask`；并为 `capsule` 主题按精确 `1..4` 列边界提供统一计宽渲染、剥胶囊截断与 `NO_COLOR`/Codex 降级。

- 单入口 `ResolveForHost` 按 `preset → global → workspace → hostOverride` 一次性展开并清空 `HostOverrides`，再叠加 CLI 显式参数，确保 `Builder`、`EffectiveRows` 与 `Emitter` 永远使用同一份有效主题。
- `capsule` 主题仅对 Row 1 `status` 状态徽章与 `model` 名称启用 `Span.Capsule = true`（`SpanVisibleWidth` 与统一字素截断 `layout.TruncateVisible` 由 `Builder` 与 `ansi.Emitter` 共用，统一计 `MeasureVisibleWidth(sp.Text)+2`）：① `textW+2 <= rem` 保留完整胶囊（ANSI `48;2;...` 包裹 `" " + text + " "` 自闭合 `\x1b[0m`，`NO_COLOR`/`TERM=dumb`/Codex 为 `[text]`）；② `textW+2 > rem` 且 `rem >= 4` 且 `firstGraphemeW + ellW + 2 <= rem` 保留胶囊并在内部截断（如 `[A…]`/` A… `）；③ 否则先剥胶囊再调用统一 `layout.TruncateVisible` 截断至 `rem` 列（`rem == 1` 时单宽首字素留 `"A"`、双宽 `"中"`/组合 Emoji 退 `"…"` 或 ASCII `"."`，零空串），随后包裹 SGR/OSC-8 确保闭合。

#### Scenario: 切换 6 套主题、保留自定义 glyph、单槽覆写与 CLI 主题压过 hostOverrides

- **GIVEN** 全局配置含 `theme.colors.model="#FF5500"`、`hostOverrides.codex.theme.name="capsule"`，以及叠加 `barStyle="blocks"`、`icons="ascii"` 与 CLI `preview --host codex --theme nord`
- **WHEN** 分别经单入口解析 + `Builder` + 双发射器渲染
- **THEN** 6 套主题均输出对应 R5 调色板 TrueColor SGR 且默认保持 `█░` + ` │ `；`blocks` 输出 `▰▱`、`ascii` 退化为 `#-` 与 ` | `；CLI `--theme nord` 在 `Builder` 与 `Emitter` 两侧同时生效（不被 `hostOverrides.codex` 改回 `capsule`），未覆写槽位取 `nord`、显式 `theme.colors.model` 保留 `#FF5500`

#### Scenario: `capsule` `1..4` 列精确边界（单宽/双宽 CJK/Emoji）与 `NO_COLOR`/Codex 降级

- **GIVEN** 配置 `theme.name="capsule"`，测试单宽 `"A"`、双宽 `"中"`、长串 `"Alpha"` 与组合 Emoji 在 `rem = 1/2/3/4/100` 下分别渲染普通 ANSI、`NO_COLOR=1`、`TERM=dumb` 与 Codex `UiTree`
- **WHEN** 检查渲染结果、SGR 闭合与每行可见列宽
- **THEN** `"A"` 于 `3` 列保留完整胶囊 `[A]`/` A `、`"中"` 于 `4` 列保留完整胶囊 `[中]`/` 中 `、`"Alpha"` 于 `4` 列输出内置省略号胶囊 `[A…]`/` A… `、`"中"` 于 `3` 列剥胶囊输出纯文本 `"中"`（2 列）、`"Alpha"` 于 `2` 列剥胶囊输出 `"A…"`（2 列）；`1` 列下 `Builder` 与 `ansi.Emitter` 完全一致：`"A"`/`"Alpha"` 均输出 `"A"`（1 列）、`"中"` 与双宽组合 Emoji 均输出 `"…"`（ASCII 模式 `"."`，1 列且绝不退化为空串）；`NO_COLOR=1` 与 `TERM=dumb` 零 SGR 颜色码；Codex 降级粗体 `[text]` 无非法背景属性；全部输出可见宽严格 `<= HostWidth` 且零未闭合转义序列

## MODIFIED Requirements

### Requirement: 二维行左右编排与窄屏自适应覆盖（改自 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md`：真实宽度与确定性边距收缩、独立五级单行降级、全域可行垂直预算、三行均衡与零盘分作用域降级）

`HostNormalizer`、`layout.Builder`、`ansi.Emitter` 与 `RenderService`/`PreviewService` SHALL 执行真实宽度单次扣减与确定性边距收缩、真实外边距渲染、独立状态 5 级单行渐进降级、全域可行双约束垂直预算、R5 三行均衡预设排布、纯内存零盘分作用域降级缓存与会话时长去噪。

- **真实宽度与确定性边距收缩**：已知正宽度下四宿主 `DetectWidth` 取消 `20` 列人工抬升（Claude 扣框架 `4` 列后 `<= 0` 返回 `-1` 空帧哨兵，未知宽度仍回退 `120`）；`RenderService`（含 `RenderFallback`）向 `DetectWidth` 恒传 `0` 取 `HostWidth`。`Builder.Build` 唯一执行确定性边距收缩：`HostWidth <= 20` 时 `padL=padR=0`；`HostWidth > 20` 时当 `padL+padR > HostWidth-20` 循环每次将较大侧减 `1`（相等先减 `padR`，奇数余量留 `padL`），得 `ContentWidth = HostWidth - padL - padR` 并写入 `LayoutIR` 与行级 `RowNode.MinGap`。默认 `2/2/top=1/rowGap=0/between/minGap=4`；旧 `horizontalPadding > 0` 仅在对应侧新边距为 `nil` 时回退。
- **对齐与独立状态 5 级单行渐进降级**：统一行宽公式（`between: leftW + rowMinGap + rightW`；`flow: leftW + sepW + rightW`，仅双侧非空计中间开销，分隔符先经 `layout.SanitizeSeparator` 统一清洗并剥离首部零宽组合/VS/ZWJ 修饰符）；`Builder` 与 `ansi.Emitter` 对拼接后的整行纯文本执行最终 `MeasureVisibleWidth` 复测护栏防跨段字素粘连超宽；窄屏基线与 L3 柱宽均取 `min(wideCells, narrowCells)` 绝不反向扩大；L5b 在任意行同时含 `quota` 与 `speed` 且仍超 `ContentWidth` 时先将配额主柱退为纯百分比再退让行级 `MinGap` 至 `1`（默认几何与默认分隔符下保五语满额四桶 80 列不丢 `speed`）；L5c 按核心段最低可辨识宽度与淘汰序（`status -> model -> context`）在扣除分隔符后分配可行预算；`ir.Notice` 始终存原始未加前缀文本，在双发射器侧共用 `layout.FormatNoticeLine` 与同一有效宽度回退公式执行唯一一次前缀拼接与横向裁剪；`Builder` 与 `ansi.Emitter` 严禁将单行拆为多行或输出可见宽 `> HostWidth`；`ansi.Emitter` 行首输出 `PaddingLeft` 空格，行末不输出未着色的 `PaddingRight` 填充空格（不排除行末胶囊自身带背景色的 1 格内边距），全空或 `HostWidth < 0` 输出空字节流。
- **三行均衡预设与窄屏 `speed`**：`full` 预设为 Row1 `Left:[status,model,context,project,git] Right:[duration,cost]`、Row2 `Left:[quota,cache,tokens] Right:[speed]`、Row3 `Left:[tools,agents,tasks,mcp] Right:[environment,session]`，`narrow.hideSegments` 默认 `["environment", "session"]`；`IsNarrow` 按 `HostWidth < Breakpoint` 判定。
- **全域可行双约束垂直预算**：`ApplyVerticalBudget` 先对 `bodyRows == 0` 归零 `PaddingTop`/`RowGap`（纯 `Notice` 无顶部留白：`hudCapacity >= 1` 或无高度上限时占 1 行，`hudCapacity == 0` 时清空让位第三方状态），再按四宿主高度来源（Pi `terminal_height > LINES > 0`，Claude/Agy/Codex `LINES > 0`）与槽位后 `configuredTop` 联合计算 `stableMax = max(normalHeight, extRows+1)` 与 `hardMax`，令 `hudCapacity = max(0, targetMax - extRows)`，按 `hudCapacity == 0 / 1 / >= 2` 分支确定性收敛，数学保证所有合法组合均满足 `resultHUDLines + extRows <= targetMax` 且零越界 panic。
- **会话时长去噪与真零盘无应用锁分作用域 `RenderFallback`**：`renderDuration` 对 `DurationSec <= 0` 隐藏、`1..59s` 显示 `<N>s`、`>= 60s` 维持既有格式（配额倒计时不受影响）；`RenderFallback` 使用纯内存 `DisklessNormalizer`（含 `time.ParseInLocation(..., time.UTC)` 零 `/etc/localtime` 读盘）+ 无锁快照 `MemoryOnlyTranslator`（直连独立 `layout.NewBuilder(memTr)`）+ 写时复制 `atomic.Pointer` 32-LRU Profile 缓存（仅获胜提交写入，读路径零 `RWMutex` 等待）+ 与 `Store` 同源的结构化作用域键（`TrimSpace` 仅判缺失，非空按原始 `cwd` 词法 `filepath.Clean` 区分 `""`、`"."` 及含尾随空格路径，绝不 `EvalSymlinks`），彻底杜绝隐蔽磁盘 IO、应用层共享锁阻塞与跨工作区视觉配置串用。

#### Scenario: 宽屏留白、极窄 `1..23` 列确定性边距收缩与 override/非 override 等价

- **GIVEN** ① 默认 `2/2`（`100` 列下 Claude `COLUMNS=104` / `WidthOverride=100` / `Preview(100)` 三路径，以及 `21/22/23/24` 列）；② 非对称 `6/1`（`100` 列与 `24` 列）；③ 极窄 `HostWidth = 1/2/8/10/12/13/16` 列（Claude 以框架扣减后等价 `COLUMNS = W + 4` 对比 `WidthOverride = W`）；④ Claude `COLUMNS=4`（扣框架后 `<= 0` 返 `-1`）
- **WHEN** 分别渲染满载状态（在 `emitter/ansi` 与 `app` 层用真实 `ansi.Emitter` 验收，在 `domain/layout` 层用纯 IR 验收）
- **THEN** ① 默认 `2/2` 在 `100` 列三路径均 `HostWidth=100, ContentWidth=96`、顶空行 1 行、左缩进 2 空格、每行宽 `<= 98 <= 100`，且在 `21/22/23/24` 列分别收敛为 `padL/padR = 1/0, 1/1, 2/1, 2/2`（`ContentWidth=20`）；② 非对称 `6/1` 在 `100` 列 `ContentWidth=93`、左缩进 6 空格、每行宽 `<= 99 <= 100`，在 `24` 列收敛为 `3/1`（`ContentWidth=20`）；③ 极窄 `HostWidth = 1..16` 列（Claude `COLUMNS = W + 4` 与 `WidthOverride = W`）逐字节等价、核心段可行截断且可见宽严格 `<= HostWidth`；④ Claude `COLUMNS=4` 输出空字节流

#### Scenario: 80 列五语满额四桶（实测/估算 `speed`）与 45 列核心段可行分配

- **GIVEN** 默认几何（`80` 列、`2/2`、`minGap=4`）与默认分隔符（`" │ "`）下的满载 3 行状态（Row 1 含完整基础段；Row 2 含 Agy 4 配额桶全 `100%` + 有效 `cache` 与 `tokens`（使 L5a 先裁去 `tokens`/`cache` 进入核心四桶矩阵）+ 实测 `68 tok/s` / 估算 `~68 tok/s`；Row 3 含有效 `tools`/`agents`/`tasks`/`mcp`/`environment`/`session`），分别运行英文/简中/繁中/日文/韩文 5 语及 `barWidth=2, narrowBarWidth=20` 变体，另含超长模型名与长 `status` 的 `45` 列满载状态
- **WHEN** 在 `80` 列与 `45` 列下分别经 `Builder` + `ansi.Emitter` 渲染
- **THEN** `80` 列全部 5 语 × 4 桶 `100%` × 实测/估算场景均输出 3 行正文零拆行、每行可见宽 `<= 78 <= 80` 且完整保住 Row2 右锚点 `speed`：在移除 `tokens`/`cache` 后，`en`（65/66 列）、`zh-CN`/`zh-TW`/`ko`（73/74 列 `<= 76`）与全 5 语 `barWidth=2, narrowBarWidth=20` 变体（含日文 `74/75 <= 76` 列）均提前停止保留主柱（且 `barWidth=2` 在窄屏初始态与 L3 均保持 `2` 格绝不扩大），而日文默认 5 格主柱（`77/78 > 76` 列）触发 L5b 将主柱退纯百分比降至 `71/72 <= 76` 列并保留 `minGap=4` 与 `speed`；`45` 列下按核心预算分配同时保留可辨识 `context` 与 `model`，零溢出零拆行

#### Scenario: 全域可行垂直预算边界组合与会话时长去噪

- **GIVEN** 七组垂直边界：① 3 行 `top=1, gap=1` + `Notice`（`H=24`）；② 3 行 `top=1, gap=0` + `Notice` + `extRows=1`（`H=24`）；③ Pi `footer` `H=24`、1 行 `minimal`、`top=0`、`extRows=1`；④ Pi `footer` `H=7`（`hardMax=1`）+ `extRows=1`；⑤ Pi `footer` `H=4` 纯 `Notice` + `extRows=1`；⑥ `footer`/`reserved=6` 下 `H=12`（`3` 正文、`top=1, gap=0`、`extRows=0`，分别测**无 `Notice`** 与**含 `Notice`**）及 `H=8`（同上含 `Notice`）；⑦ `H=24` 纯 `Notice`（`bodyRows=0, top=1, notice=1, extRows=0`）；及 `DurationSec=0/1/45/60` 配 `ResetInSec=45`
- **WHEN** 分别执行 `ApplyVerticalBudget` 与渲染
- **THEN** ① 4 行 `<= 6`（3 正文+Notice）；② 4 行 `<= 4`（2 正文+Notice+ext）；③ `stableMax=2, hudCapacity=1` 保住 Row 0 + ext 共 2 行不清空 1 行 HUD；④⑤ `hudCapacity=0` 清空 HUD 仅留 ext（`0+1=1 <= 1`）零不可行与零 panic；⑥ `H=12` 无 `Notice` 压 `top=0` 保全部 3 行正文，`H=12` 含 `Notice`（`hardMax=3, hudCapacity=3`）保 2 正文 + Notice 共 3 行，`H=8` 含 `Notice`（`hardMax=2, hudCapacity=2`）保 Row 0 + Notice 共 2 行；⑦ `H=24` 纯 `Notice` 前置归零 `PaddingTop=0` 仅输出 1 行 Notice；`DurationSec` 正确隐藏 `0s`/显示 `1s`/`45s`/`1m` 且配额倒计时不变

#### Scenario: `RenderFallback` 跨工作区/同源 CWD 隔离与 100% 零磁盘 IO/零应用锁等待（含冷数字时区、阻塞外部语言包与阻塞 Profile 写侧）

- **GIVEN** 工作区 A 设 `theme.name="capsule", paddingLeft=6`（含一次被放弃的 `PrepareRender` 修改），对比 `CWD=""`、`CWD="."` 及 `CWD="/tmp/repo "` vs `CWD="/tmp/repo"`，并构造冷进程含数字时区偏移的配额时间戳（`"2026-12-14T20:00:00+08:00"`）、存在 `~/.claude/settings.json`、正阻塞于慢速外部语言包读取的并发翻译器，以及正持有 Profile 写侧互斥锁的并发提交线程
- **WHEN** 对无缓存帧的工作区 B（及上述 CWD 边界组）以非 nil `Env` 调用 `RenderFallback`
- **THEN** 工作区 B 回退内存默认 `full` 绝不借用工作区 A 的视觉配置或未提交变更，`""`、`"."`、`"/tmp/repo "` 与 `"/tmp/repo"` 缓存键互不碰撞；且 `RenderFallback` 全程不等待任何应用层共享锁（外部语言包写锁或 Profile 写锁），对配置、快照、Claude 设置、`/etc/localtime` 时区文件、符号链接与外部语言包执行零次磁盘 IO

### Requirement: LayoutIR 到 Codex UiTree 发射与四项硬上限保障（改自 `.spec-dev/2026-12-07-04-codex-mcp-adapter/spec/codex-mcp-adapter-design.md`：三层间距零漂移、显式主题覆写、行宽感知结构化裁剪与 MCP 作用域空帧安全）

`uitree.Emitter` 与 `mcp.Server` SHALL 将扩展后的 `LayoutIR` 序列化为符合 Codex `statusline.d.ts` 的合法 JSON `UiTree`，落实跨发射器零漂移三层间距、显式主题覆写颜色解析、`capsule` 降级、行宽感知的结构化限额裁剪，并在 MCP 侧实现作用域隔离与合法空帧防迟到/降级窗口复活，同时无条件维持版本门控与四项硬上限。

- **三层间距、4 分类清洗分隔符零漂移与防裸字符串合并**：① 段内多样式 run 包裹进 `row(gap:0)`（单 run 直接内联）且**保留段内必要空格**（不 `TrimSpace`）；② `Builder`、`ansi.Emitter` 与 `uitree.Emitter` 共用同一份 `sep = layout.SanitizeSeparator(rawSep)`（剥离首部零宽组合/VS/ZWJ 防跨段字素粘连），**所有 `row(gap > 0)` 容器内的每个段及分隔符子项必须包装为显式元素节点（`text`/`row`）绝不发射相邻裸字符串**，段间（及 `flow` 左右连接）按 4 类精确映射：零宽（`sep == ""` 或 `MeasureVisibleWidth(sep) == 0`，如清洗后 `"\t"`）省略节点用 `row(gap:0, wrap:"wrap")`；纯 ASCII 空格 `' '` 省略节点用 `row(gap:len(sep), wrap:"wrap")`（左右段为独立元素）；首尾恰各 1 个 ASCII 空格且核心可见宽 `> 0`（如 `" │ "`）修剪首尾 1 空格放 `row(gap:1, wrap:"wrap")`；其余非空分隔符（单侧空格 `" |"`/`"| "`、多空格 `"  |  "`、全角空格 `"\u3000|\u3000"`、裸 `"|"`）原样保留 `sep` 放 `row(gap:0, wrap:"wrap")` 实现全输入域与 ANSI 零列漂移；③ `AlignMode=="between"` 时左右双组用 `row(gap:rowMinGap, justify:"between", wrap:"wrap")`，`AlignMode=="flow"` 时合并为单 `row`；多行在 `SupportsCol(HostVersion)==true` 时发射根 `col(gap:ir.RowGap)`，旧版降级为根 `row(gap:3, wrap:"wrap")`（旧版宿主侧折行为合法呈现例外，树中绝不含 `col`）；不伪造空白文本叶子模拟外部 `paddingLeft`/`paddingTop`。
- **显式主题覆写、胶囊降级、发射阶段 `Notice` 裁剪与行宽感知结构化裁剪**：仅当 `!theme.ExplicitName && !theme.ExplicitColors.Has(slot)` 时映射 Codex 原生语义色；显式设置即输出标准化合法色或 `#RRGGBB`；`Span.Capsule==true` 降级粗体 `"[<text>]"`；`file://` 降纯文本；原始 `ir.Notice` 与 ANSI 共用同一有效宽度回退公式 `effWidth = ir.ContentWidth > 0 ? ir.ContentWidth : widthBudget` 在发射阶段调用 `layout.FormatNoticeLine(ir.Notice, ascii, effWidth)` 生成 `UiTree` 文本节点；`enforceLimits(..., effWidth)` 按容器角色（`root`/`side`/`segment`/`bar`）连带相邻分隔符整段裁剪，向真正末尾保留行追加省略号前须按 `effWidth` 预留省略号及节点间距（必要时就地截断末文本节点），并用 `uniseg` 字素边界截断不撕裂 Emoji/ZWJ，同时守住最终保留行宽 `<= effWidth` 与四项硬上限。
- **MCP 作用域隔离、在途固定序号与降级前后双检查**：帧缓存携带同源结构化 `scopeKey`（`TrimSpace` 仅判缺失，非空按原始 `cwd` 词法 Clean 区分 `""`、`"."` 与尾随空格，缺 `thread.id` 按 `"default:" + scopeKey` 隔离不同工作区）；将 `inFlight[threadKey]` + `winningSeq[threadKey]` 与可注入容量（默认 `64`）的 `frames` 缓存分离（淘汰空闲条目时同步删除其 `winningSeq` 与零计数记录，在途线程的 `winningSeq` 免于淘汰）；合法 `"null"` 经原子获胜门（`reqSeq > winningSeq[threadKey]`）更新 `winningSeq`、写入带 `seq`/`scopeKey`/`isValidEmpty:true` 的缓存条目并调用 `Commit()`；任意降级路径（工作池请求取 `entryWinSeq = reqSeq`，满池 `reqSeq=0` 于前检锁内快照 `entryWinSeq = winningSeq[threadKey]`）在调用 `RenderFallback` 前与返回前**两次入 `frameMu` 复核**同 `scopeKey` 缓存与 `winningSeq[threadKey] > entryWinSeq`，一旦命中 `isValidEmpty` 或期间出现任意新胜者（含缓存淘汰/切至工作区 `Y`/降级期间并发获胜）立即丢弃陈旧候选帧并返回最新同作用域缓存或安全 `"null"`，跨工作区 `scopeKey` 不匹配禁止复用缓存帧。

#### Scenario: Codex 4 分类/跨字素分隔符零漂移、`Notice` 与 256 节点行宽感知裁剪、显式同值覆写及 MCP 淘汰/跨区/降级竞争防复活

- **GIVEN** 含多样式 `ctx` 段与八种分隔符（`" │ "`、`"|"`、`"  "`、`" |"`、`"| "`、`"\t"`、`"\u3000|\u3000"` 及首带 VS16 的 `"\uFE0F|"` 拼 `⚠` + `1s` 于 `4` 列）的 `LayoutIR`、现代 Codex `COLUMNS=8, LINES=8` 含 62 列英文配置损坏 `Notice`（含 `ContentWidth=0, widthBudget=8` 手工 IR）、86 行每行恰满 `8` 列共 `259` 节点含组合 Emoji 的 `LayoutIR`，以及 Codex MCP 四组并发/隔离用例：① 可注入受控缓存淘汰下同线程 A(`seq=1, WORKING`) 在途、B(`seq=2, "null"`) 获胜后显式断言 B 已从 `frames` 被淘汰，随后 A 完成；② 同线程 A(工作区 X, `seq=1, WORKING`) 在途、B(X, `seq=2, "null"`) 获胜、C(工作区 Y, `seq=3`) 覆盖缓存，随后 A 完成；③ 降级窗口竞争：A(`seq=1` 及满池 `reqSeq=0`) 进入可控阻塞 `RenderFallback` 后 B(`seq=2`) 获胜提交 `"null"`，随后 A 的 `RenderFallback` 返回；④ 缺失 `thread.id` 的工作区 A/B 及 `CWD=""` vs `"."` vs `"/tmp/repo "` vs `"/tmp/repo"` 满池降级
- **WHEN** 分别调用 `uitree.Emitter.Emit`、`ansi.Emitter.Emit` 与 `mcp.Server` 处理上述请求
- **THEN** 八种分隔符均与 `ansi.Emitter` 列宽完全一致（`"\uFE0F|"` 首部 VS16 被剥离使 `⚠|1s` 严格 `4 <= 4` 列，纯空格 `"  "` 下 Codex `row(gap:2)` 左右段为独立元素不被合并）；`COLUMNS=8, LINES=8` 及手工 IR(`ContentWidth=0, widthBudget=8`) 下 Codex `Notice` 均裁至 `<= 8` 列（零 62 列溢出）；显式同值 `#7aa2f7` 仅该槽输出 `#7AA2F7` 其余保持语义色；86 行 `259` 节点裁剪后满足四项硬上限、零孤立分隔符、Emoji 完整且带省略号的最终保留行宽仍严格 `<= 8` 列；MCP ①（断言 `frames` 已淘汰 B）、②（切至工作区 Y）与 ③（降级计算期间 B 获胜）中 A 均零 `Commit()` 且返回安全 `"null"` 绝不复活 `WORKING`；④ 中所有不同作用域均绝不串用彼此缓存帧

### Requirement: Pi 零依赖薄扩展、默认 Footer 槽位切换与防超宽崩溃保护（改自 `.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md`：复合布局状态同步、同步缓存限高、双向白名单环境隔离、单调离线与槽位感知留白）

Pi 扩展（`adapters/pi/`）、`client.ts`、`daemon/server.go` 与 `host/pi` 归一化器 SHALL 维护 `(width, height, surface, hasVisibleExtensionStatus)` 复合布局状态触发防抖重绘、对同步失配旧缓存执行有界限高、在客户端与 Daemon 接收侧双向强制 5 键显示环境白名单并单调收紧离线策略，使 Daemon 侧统一执行槽位感知留白与全域可行垂直预算，同时保持同步 `render(width)` 零阻塞、逐行 `truncateToWidth` 防崩溃与合法空帧清除契约。

- `hasVisibleExtensionStatus` 与实际追加第三方状态行共用 `hasVisibleText`（剥离 SGR 及非 SGR 转义后检查非空）；四元组任一变化递增 `layoutGeneration` 调度重绘并拒收旧代次迟到响应；`RenderResult`/`RenderResponse` 透传向后兼容可选字段 `hudNormalHeight`（裁剪前常规高度，纯 Notice/空正文为 `0`）与 `hudHasNotice`（裁剪后实际保留状态），扩展连同 `cachedSurface` 一并缓存。同步 `render()` 先算终端硬上限 `syncHardMax`，同槽位且存在 `hudNormalHeight > 0` 与 `(extRows > 0 || cachedHudHasNotice)` 时叠加零跳高软上限 `syncStableMax = max(cachedHudNormalHeight, extRows + 1)`（缺字段或槽位刚切换时保守取硬上限等待异步刷新），仅当缓存超 `syncHudCap = max(0, syncTargetMax - extRows)` 时依次剥首部顶空行 → 剥内部 `rowGap` 空行 → 截留前 `syncHudCap` 行（`syncHudCap >= 2 && cachedHudHasNotice` 保末行 Notice，`0` 则清空）再独立追加可见第三方状态行。
- `client.ts` 发送端与 `daemon/server.go` 接收端**双向**强制 5 键显示环境白名单 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}`（客户端未设键发显式 `""` 清除 Daemon 启动环境继承，服务端过滤丢弃非白名单键）；客户端将本窗口 `AGENT_HUD_OFFLINE`（`1`/`true`/`yes`/`on`）独立转换为 `Request.Offline = true`，Daemon 侧与自身离线策略执行单调收紧（`daemonOffline || req.Offline`）。
- `surface=="footer"` 默认应用完整 `2/2/top=1`；`surface=="below"` 或 `"above"` 未显式配置 `hostOverrides.pi.layout.paddingTop` 时默认抑制 `paddingTop=0`（显式配置优先）；收到 `{ok:true, lines:[]}` 清空 `cachedLines` 而可见第三方 `setStatus` 仍独立渲染。

#### Scenario: Pi 复合状态重绘、同步失配缓存精确/保守限高、SGR 纯色状态忽略、双向环境白名单与在线/离线共享 Daemon 隔离

- **GIVEN** 两个连接同一在线 Companion Daemon 的 Pi 客户端（窗口 A `NO_COLOR=""` 在线；窗口 B `NO_COLOR=1` + `AGENT_HUD_OFFLINE=1` + `theme.name="capsule"`，并尝试附带非白名单 env 键探测 Daemon 过滤），以及宽 `80` 列下经历：① 高度 `24 → 8`（模拟 IPC 延迟/失败）；② 高度 `8 → 24` 且 `extRows=1`（两组均缓存 `[R0, R1]` 但 `hudNormalHeight` 分别为 `2` 与 `3` 的场景 A/B）；③ 纯色空白 `setStatus`（`"\x1b[32m  \x1b[0m"`）vs 可见 `setStatus`；④ `footer`/`below`/`above` 切换与 `{ok:true, lines:[]}` 的会话
- **WHEN** 触发各状态变更并检查同步 `render()`、Daemon 接收过滤、后台联网刷新触发与异步刷新后的输出
- **THEN** ① 高度骤降至 `8` 时，即使异步重绘尚未返回或 IPC 失败，同步 `render()` 立即剥首空行并截留 `<= 2` 行绝不返回超高 5 行；② 场景 A（`hudNormalHeight=2`）与场景 B（`hudNormalHeight=3`）在同步阶段即分别精确给出 `syncHudCap=1`（`[R0]+ext`）与 `syncHudCap=2`（`[R0,R1]+ext`），旧版无该字段响应则安全退回终端硬上限保守裁剪；③ 纯色空白 `setStatus` 既不渲染也不触发 `hasVisibleExtensionStatus`；④ `below`/`above` 默认抑制顶空行、显式 `hostOverrides.pi.layout.paddingTop=1` 恢复顶空行，空帧清除 HUD 保留独立可见 `setStatus`；共享 Daemon 下非白名单 env 键被服务端过滤丢弃、窗口 A 收到彩色胶囊、窗口 B 收到零 SGR `[text]` 且因 `Request.Offline=true` 零触发任何后台联网刷新

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`：新增排版/路径/主题存在性校验、AST 空/null 拒绝与整数等价规范化、异常回退一致与 `Get` 兼容）

`domain/config`、`jsonc.Store`、`ConfigService`、`PreviewService` 与 `schemas/config.schema.json` SHALL 将全部 `#3` 新增字段完整纳入存在性校验、AST 显式 `null`/空嵌套拒绝及整数等价规范化、CLI `set/unset` 白名单、最小化 RFC 6901 `DiffProfile`、深拷贝、合并、非递归 Schema、异常一致回退与 `ConfigService.Get` 生效值读取，并保持旧 `layout.horizontalPadding` 兼容回退。

- 合法范围：`layout.{paddingLeft,paddingRight}`（`*int`, `0..20`）、`layout.paddingTop`（`*int`, `0..4`）、`layout.rowGap`（`*int`, `0..2`）、`layout.alignMode`（`"between"|"flow"`）、`layout.minGap`（`*int`, `1..16`）、`layout.path.style`（`"basename"|"tail"|"fish"|"full"`）、`layout.path.depth`（`*int`, `1..10`）、`layout.path.maxLength`（`*int`, `8..120`）、`theme.name`（6 套主题名）；均支持单层 `hostOverrides.<host>.*`。
- AST 严格存在性校验、整数等价规范化与 `ValidateProfile` 职责分层：`jsonc.Store` 在原始 `hujson` AST 阶段负责 JSON 存在性与节点类型校验——拒绝父容器对象（`layout`、`layout.narrow`、`layout.path`、`theme`、`theme.colors`、`hostOverrides`、`hostOverrides.<host>` 及宿主覆写内嵌容器）和新增叶子字段的显式 JSON `null`/错类型、空枚举字符串及 `hostOverrides.<host>` 内任意 `"hostOverrides"` 键（含 `{}`/`null`）；对新增整数字段按精确数学值判整（拒绝非整数 `1.5`），并在**标准化解码副本**上将 Schema 合法的整数等价写法（如 `1.0`、`1e0`）规范化为普通十进制整数 token（原 CST 不变）；在剥离工作区 `customSegments` 后直接校验原始安全覆盖层；`config.ValidateProfile` 负责已解码 `Profile` 的取值范围与语义约束；工作区非法（`ErrWorkspaceConfigInvalid`）时 `RenderService` 与 `PreviewService` 统一保留合法全局视觉 Profile（强制离线不变）；`schemas/config.schema.json` 用非递归 `$defs/hostOverrideProfile` 与上述规则 100% 一致；`ConfigService.Get` 在展示副本上补齐有效 `Theme`/`Layout` 默认值保持既有 CLI 读默认键契约。

#### Scenario: 显式零边距保真、等价整数写法、父容器/叶子显式 `null` 与空嵌套拒绝、非法工作区 `Render`/`Preview` 一致与 `config get` 兼容

- **GIVEN** 全局设 `theme.name="nord", layout.horizontalPadding=4`，合法工作区覆写 `layout.paddingLeft=0`（另含整数等价写法 `paddingLeft: 1.0`、`minGap: 1e0`），以及一组非法输入（`path.depth: 0`、`path.depth: 1.5`、`path.depth: null`、`layout.path: null`、`hostOverrides: null`、`hostOverrides.pi: null`、`alignMode: ""`、`hostOverrides.pi.hostOverrides: {}`）和一份空全局配置
- **WHEN** 依次执行合并、往返 `DiffProfile`、`LoadEffective`/`ValidateProfile`/`ValidateAndCoerceSet`、`Render`/`Preview` 对比与 `ConfigService.Get`
- **THEN** 合法工作区生效 `paddingLeft=0, paddingRight=4, theme.name="nord"` 且 `DiffProfile` 对显式 `0` 发 Set；`1.0`/`1e0` 与 JSON Schema 一致被解码为精确整数 `1`（原 CST 注释无损）；全部非法输入（含小数 `1.5`、父容器与叶子显式 `null`、空枚举与空嵌套 `hostOverrides: {}`）均被运行时与 Schema 一致拒绝；工作区非法时 `Render` 与 `Preview` 均保留全局 `nord` 主题；空配置下 `config get theme.colors.model` 与 `layout.paddingLeft` 返回有效默认值（退出码 `0`）且不污染显式覆写标记

### Requirement: 全屏图形化 TUI 配置工作室（`agent-hud config`）（改自 `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`：主题/边距/路径联动、作用域级恢复继承与全层统一物理视口护栏）

TUI Config Studio（与共用 `PreviewDock` 的 Setup Wizard）SHALL 在 Section 4 暴露 `inherit` + 6 套内置主题切换器、在 Section 2 通过声明式字段表暴露新边距/对齐/路径配置项与作用域级恢复继承操作，并对全部外层与内层组件执行统一物理视口预算，严格守住全尺寸 AltScreen 物理高度 `H` 与底栏 `H-1`。

- 作用域级 `inherit` 语义与 `hujson` 注释归属边界：Section 4 主题项含 `inherit` + 6 套显式主题，Section 2/4 单字段恢复继承（`Backspace`/`u`）**仅删除当前编辑作用域的对应字段**（如在 `hostOverrides.codex` 层置 `theme.name` 为 `inherit` 时若全局仍设 `nord`，合并后 `ExplicitName` 仍为 `true` 且 Codex 输出 `nord`；重置 `theme.name` 不删除显式 `theme.colors.*`；遵循 `ADR-0003` 与锁定 `hujson.Patch` `removeAt`/`extractLeadingComments` 注释归属规则：100% 保留文件头注释、未改动节点/兄弟字段注释以及与被删成员间存在空行分隔的父块注释，直接附着于被删成员/值的行内注释及无空行紧邻其上的前导注释随该成员移除）；Section 2 用声明式字段描述表统一导航/上下限/重置，不与 `+/-` 增删行热键冲突。
- 全层统一物理视口护栏（`StudioModel`/`WizardModel`/`PreviewDock`）：`CycleCompactTab()` 同步更新 `d.Format`；透传 `m.opts.Env`；`WizardModel.buildDraftProfile()` 继承已有全局 `Layout` 基线（与保存合并行为一致）；取消所有可突破小视口的独立最小钳制（`innerW>=40`、`max(16,...)`、`max(1,...)`、`navW>=20`、`bodyH>=4`、`vpW>=24`、`vpH>=2`、`boxW>=36`），对标题、导航/步进条、预览区、编辑区/表单/弹窗与底栏统一按剩余物理空间分配，隐藏块直接从拼接列表移除不留空行，极窄 `<24` 列切换单当前分区标签 + 可滚动正文；`PreviewDock` 按真实 `canvasW = boxWidth - style.GetHorizontalFrameSize()` 与 `maxContentLines = maxBoxH - style.GetVerticalFrameSize()` 裁剪 ANSI 与硬折行 `UiTree` JSON（`canvasW <= 0 || maxContentLines <= 0` 时省略预览盒），渲染收口复核总物理行数恒 `== H`、底栏固定 `H-1`、每行宽 `<= W`；`Wide 120` 在 `canvasW > 0` 时按 `120` 列生成并按 `canvasW` 水平裁剪。

#### Scenario: Studio 多层 `inherit`、切回基础层编辑与空宿主块删除，以及 Wizard 与 `16×10` 极小视口全层物理高度守恒

- **GIVEN** 全局设 `theme.name="nord", theme.colors.model="#FF5500"` 且 `hostOverrides.codex` 仅含最后一项 `theme.name="capsule"` 的带注释 `config.jsonc`（含文件头注释、未改动全局兄弟字段注释、空行分隔的 `hostOverrides` 父块注释及紧邻 `codex` 成员的专属注释），分别装配真实 `StudioModel`（`120×36`、`90×24`、`16×10`）与加载同一配置基线的 `WizardModel`（`120×36`、`90×24`、`16×10`，沿用 `singleLineCompact=true` ANSI 预览，含 4 行 + `top=4, gap=2` 全局布局基线与弹窗态）
- **WHEN** ① 在 Studio 的 Codex 宿主层将唯一字段 `theme.name` 恢复为 `inherit`（清空 `hostOverrides.codex`），**显式切回基础/全局作用域**后再在 Section 2 设 `paddingLeft=0, paddingTop=4, rowGap=2, path.style=full`，按 `t` 切 `CompactTab` 至 `UiTree` 渲染超长单行 JSON，再 `Ctrl+S` 保存；② 在 Wizard 消费全局大间距布局基线（4 行 + `top=4, gap=2`）于 `120×36`、`90×24`、`16×10`（含替换确认弹窗）下渲染
- **THEN** ① Studio 保存后 `hostOverrides.codex` 保持干净移除（未因仍在宿主层编辑 Section 2 被重建）、预览立即回退至全局 `nord` + `#FF5500` 模型色，`CompactTab` 与 `Format` 同步，文件头、未改动兄弟字段与空行分隔的父块注释 100% 保留；② 无论 Studio（大间距 + 超长 `UiTree` JSON）还是 Wizard（大间距 ANSI 预览 + 弹窗），在 `120×36`、`90×24` 及 `16×10` 极小视口（外层导航/正文/弹窗/预览统一降级）均严格满足总物理行数 `== H`、底栏固定 `H-1`、每行宽 `<= W`

### Requirement: 统一 CLI 渲染、预览、绑定与诊断（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`：扩展 `preview --theme`、`doctor` 发射成功与 `UiTree` 结构六态判定、五语门禁与架构红线）

CLI 入口、`DoctorService`、嵌入五语词典与架构测试门禁 SHALL 完整继承 `#2` 已冻结的 `render`/`preview`/`wire`/`doctor`/`sync` 契约，扩展 `agent-hud preview --theme <name>`，通过 `RenderWithMeta` 的 `EmitSucceeded` 与 `isValidUiTreeJSON` 精准区分合法空帧、真实发射错误与非法 `UiTree` 根结构，并保持五语词典 100% 键对齐与 `internal/arch_test.go` / `pi_embed_arch_test.go` 零放宽全绿。

- `agent-hud preview` 新增 `--theme <name>`（合法值为 6 套内置主题，非法值返回退出码 `2`），经单入口解析压过 `hostOverrides.<host>.theme.name`，样例状态含深层路径与 `HomeDir`。
- `DoctorService` 冒烟渲染：`smokePayloadForHost("codex")` 补齐 `statusline.d.ts` 要求的 `"name": null` 与 `"cwd": cwd`（不伪造无对应字段）；通过 `port.RenderWithMetaUseCase.RenderWithMeta` 读取 `EmitSucceeded`（仅 `targetEmitter != nil && emitErr == nil` 时为 `true`），对无错误且 `EmitSucceeded==true` 的合法空帧（ANSI 空字节或 Codex `"null"`）判定 `SmokeRenderOK=true`，而对 `nil` emitter、真实发射异常（`EmitSucceeded==false`）、非法 JSON 或合法 JSON 但非法 `UiTree` 根（非 `"null"` 且非含合法 `type` 的对象，如 `true`）严格判定 `SmokeRenderOK=false`。
- 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 同步所有新增 TUI 主题/边距/路径/恢复继承翻译键并纳入 `translator_test.go` 必需键门禁；`internal/domain/...`（含 `_test.go`）严格零 `internal/adapter`/`os`/`net/url` 导入与零 `init()`，`CGO_ENABLED=0` 六平台交叉编译不受破坏。

#### Scenario: CLI `preview --theme`、`doctor` 六态冒烟校验、`arch_test.go` 零放宽与五语键对齐

- **GIVEN** 隔离临时目录环境下的 CLI、六组 `DoctorService` 冒烟用例（① 默认 `full` 非空输出；② `layout.rows=[["duration"]]` 触发 Claude/Agy/Pi 合法 ANSI 空帧；③ 同配置触发 Codex 合法 `"null"` 空帧；④ 注入失败或 `nil` emitter 触发 `EmitSucceeded==false`；⑤ 注入非法 Codex JSON `"{bad"`；⑥ 注入合法 JSON 但非法 `UiTree` 根 `true` / `{"type":"unknown"}`）与全量嵌入五语词典
- **WHEN** 依次执行 `agent-hud preview --theme tokyo-night --width 120`、`agent-hud preview --theme tokyo-night --host codex --format uitree`、`agent-hud preview --theme invalid`、`agent-hud doctor --host all --json` 与六组冒烟测试，并运行五语键一致性与 AST 架构测试
- **THEN** `tokyo-night` ANSI/UiTree 预览均退出 `0`、`--theme invalid` 退出 `2`；`doctor` 在 ①②③ 均 `SmokeRenderOK==true && report.OK==true`，在 ④（真实发射错误 / `nil` emitter）、⑤（非法 JSON）与 ⑥（合法 JSON 但非法 `UiTree`）均严格 `SmokeRenderOK==false && report.OK==false`；五语词典键集合 100% 相等且 `TestASTArchitectureBoundaries`（含全部 `domain/*_test.go`）与 `TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` 零放宽全绿
