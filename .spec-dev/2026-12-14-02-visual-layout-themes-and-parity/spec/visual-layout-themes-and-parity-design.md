# 视觉排版、多主题体系与四端一致性（visual-layout-themes-and-parity）设计

## 目标与成功标准

> 原始需求：见总路线图 [.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md](../../roadmaps/2026-12-13-01-agent-hud-v2.md)（子项目 `#3 visual-layout-themes-and-parity`，对应原始需求 `#0`、`#7` 及后续视觉澄清）。

以用户已确认的视觉定稿 `final-hud-v2-r5` 为目标，重构 `agent-hud` 的排版预算、外边距、路径压缩、多主题与多宿主发射链路：在 `LayoutIR` 统一承载真实宽度、外边距、垂直预算与显式主题覆写标记，消除双处扣减与超宽拆行抖动，并实现 Claude Code、Antigravity CLI（`agy`）、Pi 与 Codex CLI 四端视觉与布局能力对齐。

**成功标准**：
1. 宽度单次扣减与真实外边距落地：四宿主 `HostNormalizer.DetectWidth` 取消对已知正宽度的 `20` 列人工抬升（仅未知宽度回退 `120`；Claude 扣框架 `4` 列后 `<= 0` 返回不可用哨兵 `-1` 触发空帧），`RenderService`（含 `RenderFallback`）恒传 `horizPadding=0` 取宿主容器净宽 `HostWidth`（保留接口签名与直调 `DetectWidth(..., pad)` 单测契约）；唯一有效 Profile 经单入口解析后，由 `layout.Builder` 唯一执行确定性边距收缩与 `ContentWidth = HostWidth - PaddingLeft - PaddingRight`（默认 `paddingLeft=2, paddingRight=2, paddingTop=1, rowGap=0, alignMode="between", minGap=4`），`ansi.Emitter` 真实输出左缩进与顶留白且每行可见宽严格 `<= HostWidth`；`Render`、`RenderFallback`（纯内存零盘归一化/翻译 + 按 `(hostID, canonicalCWD, configPath)` 有界缓存隔离）、`Preview`（与 `Render` 对非法工作区配置保持一致回退）、`Daemon` 与 `MCP` 全路径一致。
2. 5 级单行渐进降级与全域可行垂直预算：`Builder` 以独立降级状态（不复用旧 `narrow`/`compact` 二态，窄屏初始柱宽亦受 `min(wide, narrow)` 约束）在任意正宽度下严格按「L1 动态路径压缩（`>= 8` 列预算底线与逐级左至右停止）→ L2 Git 紧缩 → L3 进度条单调缩小 → L4 剥离次要括号/后缀 → L5 保护 Row2 右锚点 `speed`（含五语满额四桶场景先缩配额主柱/退间距）与 Row1 核心段可行淘汰/按剩余空间分配的低优裁剪与终极截断」收敛至单行，严禁拆行或终端软折行；`ApplyVerticalBudget` 按 `hudCapacity = max(0, targetMax - extRows)` 对全部 `(H, bodyRows, top, gap, notice, extRows)` 组合恒存在可行解；`full` 预设对齐 R5 三行均衡右锚点（80 列窄屏保留 Row2 右侧精简速率）；会话 `duration` 对 `<=0s` 隐藏、`1..59s` 显示 `<N>s`（隔离配额倒计时），MCP 保留合法空帧序号缓存防迟到旧帧复活，`DoctorService` 不因合法空帧误报失败。
3. 4 级路径智能压缩、跨平台锚点与隐私安全 OSC-8 生效：`layout.path`（`style`: `basename`/`tail`/`fish`/`full` 默认 `fish`，`depth` `*int` 默认 `2`，`maxLength` `*int` 默认 `24`，窄屏上限 `min(maxLength, 16)`）经纯领域零 IO 逻辑（先识别 POSIX/Windows 盘符/UNC 路径类型与根目录再执行非根 `$HOME -> ~`）与行剩余列宽联动执行字素簇安全四级压缩；命中敏感信息（邮箱/凭据/内部账户标识）先执行 `RedactSensitive` 脱敏并关闭可点击链接；普通路径由 ANSI 出站适配器完成 `file://` URI 百分号编码（含 Windows `file:///D:/...` 与 UNC `file://server/share/...`），非法目标降级纯文本，Codex 保持纯文本。
4. 6 套内置主题与显式覆写标记生效：`theme.name` 支持 `default`/`tokyo-night`/`catppuccin-mocha`/`nord`/`minimal-mono`/`capsule`（全部采用 R5 策展 TrueColor 调色板、默认保留全高 `█░` 与 ` │ ` 并兼容 `ascii`/`blocks`/`squares`/自定义 glyph）；以 `ExplicitName` + 10 槽 `ColorOverrideMask` 取代 `DefaultTheme()` 值判等；`capsule` 在 ANSI 渲染统一计宽（`+2` 列）的着色胶囊徽章（`status`/`model`），按精确 `1..4` 列胶囊边界决定保留/内置省略号/先剥胶囊再截断，`NO_COLOR`/`TERM=dumb`/Codex 下等价降级 `[text]`。
5. 四端能力对齐与配置链路完整：Pi 扩展维护 `(width, height, surface, hasVisibleExtensionStatus)` 复合布局状态（含 SGR 剥离可见判定与同步失配缓存限高裁剪）并透传白名单显示环境 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}`，`footer` 完整留白、`below`/`above` 默认抑制 `paddingTop`（显式 `hostOverrides.pi.layout.paddingTop` 优先）；Codex `UiTree` 落地三层间距（含自定义分隔符跨发射器零漂移）、显式覆写颜色、结构化裁剪并守四项硬上限与旧版 `row(wrap)` 兼容；`config` 全链路（含 `ConfigService.Get` 生效值保真、显式 `null`/空嵌套 `hostOverrides` 拒绝、非递归 Schema、CLI `preview --theme`、TUI Section 2/4 与作用域级恢复继承、`PreviewDock` 基于 `GetHorizontalFrameSize()` 物理画布折行裁剪、5 语词典、`internal/arch_test.go`）100% 打通。

## 非目标

- **不包含 Agent 内置无头生命周期命令重构**：`/agent-hud <init|config|doctor|uninstall|sync>` 的四端 Skill、无头 `--json` 命令引擎与多步可恢复卸载归属 `#4 agent-native-lifecycle-and-commands`。
- **不改变 `#1`/`#2` 数据采集、配额仲裁、速度测算与计费账本逻辑**：不修改 `CostResolver`、`CostLedger v2`、配额合并仲裁、`renderSpeed` 的实测/估算（`~`）口径与宽/窄文本格式，以及 `#1` 消歧后的活动计数格式 `tools×N · mcp×M · agents×K`。
- **不新增第 11 个可配置颜色槽**：进度条空轨继续复用 `RoleSeparator` 语义槽，保持 10 个语义颜色槽契约稳定。
- **不在 Codex `UiTree` 中伪造空白外边距节点或引入非协议属性**：不输出 `statusline.d.ts` 未定义的 `padding`/`background` 字段，不输出 `file://` 或可执行点击链接；因 Codex MCP 快照当前无实时终端尺寸字段（`BaseEnv["COLUMNS"]`/默认 `120`），Codex 一致性以逻辑 `LayoutIR` 预算、原生布局属性、版本门控（旧版 `row(wrap)` 为宿主侧呈现例外）及四项硬上限为准，不宣称未收到实时缩放事件时的宿主端像素级单行同步。
- **不可接受的结果（对应下方 Scenario 验证）**：
  - 任一 ANSI 渲染行可见列宽超过 `HostWidth`（含 `<20` 列极窄终端）、或单行超宽被拆为多行、或垂直总高超限导致挤压/遮挡宿主底栏；
  - `horizontalPadding` 与 `paddingLeft`/`paddingRight` 重复扣减、`WidthOverride > 0` 跳过边距扣减、或 `WithHostOverride` 重复应用导致 CLI 参数被宿主配置覆写；
  - `RenderFallback` 执行隐蔽磁盘 IO（读取 Claude 设置文件、外部语言包或解析符号链接）或与 MCP 帧缓存跨工作区串用视觉配置；
  - 共享 Daemon 下 `NO_COLOR`/`TERM`/`HOME`/`LINES` 跨 Pi 窗口串用，或 Pi 同步渲染返回超高旧缓存；
  - Codex MCP 将合法空 `UiTree`（`null`）误判失败或让迟到旧请求覆盖新空帧，或 `doctor` 因用户合法空布局误报 `SmokeRenderOK=false`；
  - 完整路径或 OSC-8 `file://` 链接泄露明文邮箱/凭据/内部账户标识；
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
  - **高度来源与全域可行垂直预算 `layout.ApplyVerticalBudget(ir *LayoutIR, heightBudget int, hostReservedLines int, hasVisibleExtensionStatus bool)`**：
    - 高度来源：Pi 取 `payload.terminal_height`（`activeTui?.terminal?.rows > stdout.rows(isTTY) > env.LINES > 0`）> `env["LINES"]` > `0`；Claude / Agy / Codex 取正整数 `env["LINES"]` > `0`（`0` 表示高度未知）。`configuredTop` 为已应用 Pi `below`/`above` 槽位策略后的顶部留白值。
    - 设 `bodyRows = len(ir.Rows)`、`noticeRows = 1`（`strings.TrimSpace(ir.Notice) != ""` 时，否则 `0`）、`extRows = 1`（`hasVisibleExtensionStatus` 时，否则 `0`）。
    - 计算可行总上限 `targetMax`（初始无界 `hasLimit = false`）：
      1. **零跳高软上限**（仅当 `bodyRows > 0 && (noticeRows > 0 || extRows > 0)`）：`normalHeight = configuredTop + bodyRows + max(0, bodyRows-1)*configuredGap`，令 `stableMax = max(normalHeight, extRows + 1)`（确保 24 行正常终端上 1 行 `minimal`/`zen` + `top=0` 不因第三方 `setStatus` 被清空），施加 `targetMax = min(targetMax, stableMax)`，`hasLimit = true`。
      2. **终端硬上限**（当 `heightBudget > 0`）：`hostReservedLines` 为 `claude=6`、`agy=6`、`pi(footer)=6`（`extRows` 单独计入不重复扣）、`pi(below|above)=8`、`codex=0`；`heightBudget >= 20` 取 `hardMax = max(1, heightBudget - hostReservedLines)`，`heightBudget < 20` 取 `hardMax = max(1, min(max(1, heightBudget - hostReservedLines), max(1, heightBudget/4)))`，施加 `targetMax = min(targetMax, hardMax)`，`hasLimit = true`。
    - 若 `!hasLimit`：当 `bodyRows == 0 && noticeRows > 0`（纯 `Notice` 帧）时置 `ir.PaddingTop = 0, ir.RowGap = 0`；否则保持原值。
    - 若 `hasLimit`：计算 HUD 可用容量 **`hudCapacity = max(0, targetMax - extRows)`**，保证 `resultHUDLines + extRows <= targetMax` 对全部组合恒成立：
      - `hudCapacity == 0`：清空 `ir.Rows = nil, ir.Notice = "", ir.PaddingTop = 0, ir.RowGap = 0`（让出唯一可用行给独立第三方状态，总高 `0 + extRows <= targetMax`）；
      - `hudCapacity == 1`：置 `ir.PaddingTop = 0, ir.RowGap = 0`；若 `len(ir.Rows) > 0` 则保留 `ir.Rows[:1]` 并清空 `ir.Notice`，否则保留 `ir.Notice`（总高 `1 + extRows <= targetMax`）；
      - `hudCapacity >= 2`：设 `hudLines = top + blocks + max(0, blocks-1)*gap`（`blocks = len(ir.Rows) + noticeRows`）；若 `hudLines > hudCapacity`，依次 ① 递减 `ir.PaddingTop` 至 `0` → ② 递减 `ir.RowGap` 至 `0` → ③ 从底部逐行裁剪 `ir.Rows`（当 `len(ir.Rows) > 0` 时最多裁至留 `ir.Rows[:1]`，连同可选 `ir.Notice` 最多占 `2 <= hudCapacity` 行，绝不越界索引）。
  - **Pi 四元组布局同步、同步缓存限高与共享 Daemon 白名单环境隔离**：
    - `adapters/pi/extension.ts` 定义 `hasVisibleText(s)`（剥离 SGR 与非 SGR 控制序列后检查 `.trim().length > 0`），`hasVisibleExtensionStatus` 与实际渲染第三方状态行共用该函数（纯色空白 SGR 不算可见）。
    - 维护四元组布局键 `(width, height, surface, hasVisibleExtensionStatus)` 与 `layoutGeneration`：四元组任一变化即递增 `layoutGeneration` 并调度防抖重绘，丢弃旧 `layoutGeneration` 或旧 `sessionGeneration` 的迟到响应。
    - 同步 `renderSyncLines` 若发现 `cachedLines` 属于旧 `layoutGeneration`（或超过当前 `height`/`surface`/`hasVisibleExt` 计算出的同步 `hudCapacity`），立即在同步阶段执行有界裁剪（先剥首部空白留白行，再截留前 `hudCapacity` 行；`hudCapacity == 0` 时清空 HUD 行），再按自身可见性独立追加第三方状态行；收到 `{ok:true, lines:[]}` 清空 `cachedLines` 而不抑制可见第三方状态行。
    - `adapters/pi/client.ts` 每次 `render` 请求透传严格白名单显示环境 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}`（未设键传显式 `""` 以清除 Daemon 启动环境继承值，严禁透传整份 `process.env`）。
  - **MCP 合法空帧、作用域帧缓存、纯内存零盘 `RenderFallback` 与 `DoctorService` 空帧解耦**：
    - `mcp/server.go` 对每个缓存条目记录 `scopeKey = lexicalClean(cwd) + "\x00" + configPath`（缺失 `thread.id` 时以 `"default:" + scopeKey` 作 `threadKey` 防止不同工作区互串）；合法空帧 `"null"` 进入正常原子获胜门，写入带 `seq`、`scopeKey`、`isValidEmpty: true`、`text: "null"` 的缓存记录（绝不删条目丢 `seq`）并调用 `Commit()`。
    - 所有进入 `degradeFrame` 的路径（满池、错误、非法 JSON、超时、取消、关闭、序号竞争失败）复用缓存前须校验 `cf.scopeKey == reqScopeKey`：若命中更新的 `cf.isValidEmpty == true` 直接返回 `"null"`（防止迟到旧请求通过自身旧 stdin 复活已清空的 `WORKING` 帧）；若命中未过期非空帧返回 `cf.text`；否则调用 `RenderFallback`。
    - `RenderService.RenderFallback` 保证 **100% 零磁盘 IO**：① 以有界（上限 `32`）LRU 内存表 `lastKnownProfiles[hostID+"\x00"+lexicalClean(cwd)+"\x00"+configPath]` 取代全局单指针（只读锁 O(1) 返回不可变副本、仅直接 `Render` 或 `PrepareRender` 获胜 `Commit()` 写入、使用纯词法 `filepath.Clean` 绝不 `EvalSymlinks`）；② `claude.Normalizer` 实现可选 `port.DisklessNormalizer`（`RenderFallback` 跳过读取 `~/.claude/settings.json`）；③ `i18n.EmbedTranslator` 实现可选 `port.MemoryOnlyTranslator`（`RenderFallback` 仅读已加载内存词典或 `embed.FS`，绝不 `os.ReadFile` 外部语言包）。
    - `DoctorService` 冒烟检查：`smokePayloadForHost` 补充非零默认时长，同时将冒烟渲染成功条件设为 `err == nil`（且 Codex 为合法 JSON，含用户自定义无数据布局合法产出的 `"null"`），不再把合法空帧误判为 `SmokeRenderOK=false`。
- **跨平台路径、隐私脱敏 OSC-8、`capsule` 边界与 Codex 分隔符/结构化裁剪（代理选择）**：
  - **跨平台路径与非根 `HomeDir`**：先识别路径类型与锚点（UNC `\\host\share` / `//host/share` 锚点 `//host/share`；Windows 盘符 `^[A-Za-z]:[\\/]` 锚点 `<Drive>:`；盘符相对路径 `D:foo` 非绝对路径不替换 `~` 不生链接；POSIX `/` 仅保留原文件名内反斜杠不做盲转换）。仅当 `HomeDir` 属于同路径类型且在其根目录之下至少含一级子目录（排除 `""`、`"/"`、`"D:"`/`"D:/"`、`"//server/share"`）时，才按分隔符边界替换为 `~`。
  - **隐私优先（遵循 `ADR-0008` 与 `#2`）**：展示路径先经 `layout.RedactSensitive` 脱敏；若原始路径触发脱敏（`RedactSensitive(raw) != raw`，命中邮箱、API 密钥、凭据或内部账户标识），强制关闭 `SpanLink` 降级为普通 `SpanText`，杜绝通过 OSC-8 泄露原始敏感目标。普通路径由 `ansi/sanitizer.go`（位于 `adapter` 层可安全用 `net/url`）编码 `file://` URI（POSIX `file:///tmp/a%20b/%23x%3Fy/100%25done`、Windows `file:///D:/work/repo`、UNC `file://server/share/apps/MDM`），遇控制符或非法目标降级纯文本。
  - **精确 `capsule` 截断边界（`1..4` 列）**：`SpanVisibleWidth` 在 `Builder` 与 `ansi.Emitter` 共用。给定 `sp.Capsule == true` 与可用列宽 `rem`：① 若 `MeasureVisibleWidth(sp.Text)+2 <= rem` 保持完整胶囊（如 `"A"` 于 `3` 列得 `[A]`/` A `，`"中"` 于 `4` 列得 `[中]`/` 中 `）；② 否则若 `rem >= 4` 且首字素宽 + 省略号宽 + `2 <= rem` 保留胶囊并在内部截断（如 `"Alpha"` 于 `4` 列得 `[A…]`/` A… `）；③ 其余情况（`rem < 3`、或 `rem == 3` 装不下完整文本、或内部连 1 字素 + 省略号都装不下如 `"中"` 于 `3` 列）先取消 `sp.Capsule = false`，再按普通文本字素簇截断至 `rem` 列（`"中"` 于 `3` 列得纯文本 `"中"`），随后再包裹 SGR/OSC-8 确保 `\x1b[0m` 闭合。明确“行末无未着色尾随空格”不排除行末胶囊自身带背景色的 1 格内边距。
  - **Codex 自定义分隔符与结构化裁剪**：段内多 run 包裹 `row(gap:0)` 保留精确段内空格（不 `TrimSpace`）；段间（及 `flow` 左右连接）按分隔符外围空白分三类：① 带外围空格（如 `" │ "`/`" | "`/`" · "`）修剪首尾 1 空格放 `row(gap:1, wrap:"wrap")`；② 纯空白省略节点放 `row(gap:max(1, visibleW), wrap:"wrap")`；③ 无外围空格（如 `"|"`）放 `row(gap:0, wrap:"wrap")` 保留原样字符实现与 ANSI 零漂移；`enforceLimits` 按容器角色（`root`/`side`/`segment`/`bar`）连带相邻分隔符整段裁剪、向真正末尾保留行追加省略号，并用 `uniseg` 字素边界截断不撕裂 Emoji/ZWJ。
- **配置存在性校验、JSONC 显式 `null`/空嵌套拒绝与 TUI 物理视口（用户明确决定 + 代理细化）**：
  - `layout.{paddingLeft,paddingRight,paddingTop,rowGap,minGap}` 与 `layout.path.{depth,maxLength}` 均用 `*int`；`jsonc/store.go` 在 `hujson.Value` AST 阶段严格拒绝上述类型字段的显式 JSON `null`、空枚举字符串及 `hostOverrides.<host>` 内任意 `"hostOverrides"` 键（含空对象 `{}`），并在剥离工作区 `customSegments` 后直接校验原始安全覆盖层；`schemas/config.schema.json` 用非递归 `$defs/hostOverrideProfile` 与运行时 100% 对齐。
  - TUI Config Studio Section 4 主题项提供 `inherit` + 6 套显式主题，Section 2/4 单字段恢复继承（`Backspace`/`u`）**仅删除当前编辑作用域的该字段**（最终 Codex 是否用语义色由全部配置层合并后的 `ExplicitName`/`ExplicitColors` 决定，且重置 `theme.name` 不误删显式 `theme.colors.*`）；Section 2 用声明式字段描述表规避 `+/-` 冲突；`PreviewDock.CycleCompactTab()` 同步更新 `d.Format`；`StudioModel`/`WizardModel` 先算物理高度预算，并用 `canvasW = max(16, boxWidth - style.GetHorizontalFrameSize())` 与 `maxContentLines = max(1, maxBoxH - style.GetVerticalFrameSize())` 同时驱动 ANSI 水平裁剪与 `UiTree` 单行 JSON 硬折行（截断提示计入限高，渲染后再复核总物理行数 `== H`、底栏固定 `H-1`）。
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
│       ├── ir.go             # 扩展：LayoutIR 几何/对齐/NoColor 字段、RowNode.MinGap、Span.Capsule、SpanVisibleWidth
│       ├── path.go           # 新增：FormatSmartPath（POSIX/Windows/UNC 路径类型与非根 $HOME->~、4 风格、逐级左至右停止 4 级压缩）
│       ├── metric.go         # 扩展：内部 formatMetricEx(compactBars, omitExtra)（保留 FormatMetric 签名），窄屏/L3 统一 min(wide, narrow)
│       ├── builder.go        # 重构：确定性边距收缩、独立 degradeState 五级单行降级（含 L5b 保护 speed 与核心段可行分配）、全域可行 ApplyVerticalBudget
│       └── segments.go       # 扩展：renderProject 接 smart path + RedactSensitive 隐私门；renderDuration 隐藏<=0s & 1..59s -> Ns；status/model 标 Capsule
├── port/
│   ├── inbound.go            # 扩展：PreviewRequest.Theme
│   └── outbound.go           # 扩展：可选 DisklessNormalizer / MemoryOnlyTranslator 接口（零破坏）
├── app/
│   ├── render_service.go     # 更新：DetectWidth 恒传 0、ResolveForHost、注入 HomeDir/NoColor/HeightBudget、ApplyVerticalBudget、纯内存零盘 RenderFallback + 分作用域 32-LRU
│   ├── preview_service.go    # 更新：ErrWorkspaceConfigInvalid 保留全局 Profile、ResolveForHost 后叠 CLI flags（含 req.Theme）、深路径样例
│   ├── config_service.go     # 更新：Get 在展示副本补齐有效 Theme/Layout 默认值（零回流）
│   └── doctor_service.go     # 更新：冒烟 payload 含非零时长且解耦合法空帧误判
└── adapter/
    ├── inbound/
    │   ├── cli/root.go       # 扩展：preview --theme
    │   ├── mcp/server.go     # 修复：合法空 UiTree("null") 带 seq+scopeKey 进获胜门并清旧帧；帧缓存按 scopeKey 隔离防跨工作区串用
    │   └── tui/              # 更新：theme.go、studio_forms.go(Sec4 inherit+6主题+作用域重置)、studio_layout.go(Sec2 声明式字段表+重置)、preview_dock.go(GetHorizontalFrameSize/GetVerticalFrameSize 物理预算+JSON 硬折行+CycleCompactTab 同步+Env 透传)
    └── outbound/
        ├── emitter/
        │   ├── ansi/         # 重构：emitter.go(真实缩进/顶留白/between|flow/行级 MinGap/NO_COLOR/capsule 1..4 列边界/零拆行)；sanitizer.go(file:// URI 百分号编码含 Windows/UNC)；新增 emitter_test.go 承接真实 Builder->ANSI 测试
        │   └── uitree/       # 重构：color.go(ExplicitName/ColorOverrideMask)；emitter.go(段内 gap:0 保空格/段间三类分隔符零漂移/左右组行级 MinGap+between|flow/col.gap=rowGap/capsule 降级)；limits.go(容器角色/整段含分隔符裁剪/末尾省略号/uniseg 字素截断)
        ├── host/{claude,agy,pi,codex}/normalizer.go # 修复：取消已知正宽度 20 列抬升（Claude <=0 返 -1）；claude 实现 DisklessNormalizer；pi 解析 surface/terminal_height/has_extension_status
        ├── i18n/             # 扩展：translator.go 实现 MemoryOnlyTranslator；5 语 locales/*.json 同步新增键与必需键门禁
        └── storage/jsonc/store.go # 修复：AST 阶段拒绝显式 null、空枚举与空嵌套 hostOverrides；工作区剥离 customSegments 后直验原始安全覆盖层
adapters/pi/
├── state.ts                  # 扩展：toPayload 透传 surface、terminal_height、has_extension_status
├── client.ts                 # 扩展：每次 render 透传白名单显示环境 {NO_COLOR,TERM,HOME,USERPROFILE,LINES}（显式空串清继承）
└── extension.ts              # 扩展：SGR 剥离可见判定、四元组重绘、旧代次拒收与同步失配缓存限高裁剪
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
5. **L5 三段式低优裁剪与可行核心分配**（每轮严格删去至少 1 段，有限步必终止）：
   - **L5a 常规低优裁剪**：依次移除 `session` → `environment` → `memory` → `custom:*` → `mcp` → `tasks` → `agents` → `duration` → `tokens` → `cache`。
   - **L5b Row2 右锚点 `speed` 保护**：若行同时含 `speed` 与 `quota` 且仍超 `ContentWidth`，先置 `quotaPrimaryPercentOnly = true`（将配额主柱退为纯百分比，80 列日文满额四桶 + `~68 tok/s` 由 78 列降至 72 列 `<= 76` 列且保留完整 `minGap=4`）；若仍超宽，先仅将当前行 `RowNode.MinGap` 退让至 `1` 再判断，避免过早删除 `speed`。
   - **L5c 剩余淘汰与可行核心预算分配**：若仍超宽，继续依次移除 `speed` → `git` → `project` → `tools` → `quota` → `cost`；若仍超宽则先将当前行 `RowNode.MinGap` 退至 `1`。当剩余核心段（如 `status`/`model`/`context`）仍超 `ContentWidth` 时：定义最低可辨识宽度 `minW("context")=4`（先去柱保百分比）、`minW("model")=4`、`minW("status")=3`、其余 `3`；按淘汰顺序（`status` → `model` → `context` 最后存活）在 `sum(minW) + overhead > ContentWidth && len(remaining) > 1` 时逐个淘汰低优核心段，直到可行或仅剩 1 段；随后将 `avail = ContentWidth - overhead` 优先满足各存活段 `minW`，再按 `context`（上限 `min(contextW, max(minW, avail/3))`）→ `model` → `status` 分配余量并逐段截断（单段剩余直接用 `ContentWidth`，`capsule` 按精确 `1..4` 列规则剥离/截断），数学保证任意 `ContentWidth >= 1` 恒可行、单行零溢出且永不拆行。

## ADDED Requirements

### Requirement: 动态四级路径智能压缩、跨平台锚点与隐私安全 OSC-8 链接保真

`layout.FormatSmartPath`、`project` 段与 `ansi.SanitizeURL` SHALL 先识别跨平台路径类型与根目录再执行非根 `$HOME -> ~` 替换与字素簇安全四级渐进压缩；对命中敏感信息的路径优先执行展示脱敏并关闭可点击链接；对普通绝对路径由 ANSI 出站适配器完成合法 `file://` URI 编码（Codex `UiTree` 保持纯文本）。

- 路径来源与类型识别：`Workspace.ProjectDir` > `Workspace.CWD` > `Workspace.ProjectName`。先识别 UNC（`\\host\share` / `//host/share`，锚点 `//host/share`）、Windows 盘符绝对路径（`^[A-Za-z]:[\\/]`，锚点 `<Drive>:`，反斜杠归一化为 `/`）、盘符相对路径（`D:foo`，非绝对路径不替换 `~` 不生链接）与 POSIX 路径（`/`，保留文件名内合法反斜杠）。
- 非根家目录替换：仅当 `HomeDir` 属于同路径类型且在其根目录之下至少含一级非空子目录（严格排除 `""`、`"/"`、`"D:"`/`"D:/"`、`"//server/share"`）时按分隔符边界替换为 `~`；`HomeDir` 由上层经 `WorkspaceInfo.HomeDir`（`json:"-"`）注入，领域层严禁导入 `os` 或 `net/url`。
- 风格、窄屏上限与逐级左至右四级压缩：`basename` 取末级；`tail` 取末 `depth` 级（默认 `2`）；`fish`（默认）缩写全部中间目录（隐藏目录保留 `.` + 次字素簇如 `.w`）；`full` 从完整路径出发。窄屏基线上限 `effectiveMaxLength = min(configuredMaxLength, 16)`；超 `limit` 时按 L0 完整 → L1 **自左向右逐个中间目录缩写，遇到首个 `<= limit` 立即停止** → L2 `<anchor>/…/<leaf>`（ASCII `.`）→ L3 `…/<leaf>` → L4 仅保 `<leaf>` 并在超长时按字素簇截断为 `<leaf_prefix>…`。
- 隐私与安全 OSC-8 编码：展示路径先过 `layout.RedactSensitive`；若原始路径触发脱敏（含邮箱、凭据或内部账户标识），强制关闭 `SpanLink` 降级为普通 `SpanText`。普通绝对路径由 `ansi/sanitizer.go` 完成百分号编码（空格/`#`/`?`/`%`，POSIX `file:///...`、Windows `file:///D:/...`、UNC `file://server/share/...`），非法控制符降级纯文本。

#### Scenario: 四风格、跨平台根/UNC 守卫、L4 截断、隐私脱敏与特殊字符 OSC-8 编码

- **GIVEN** `HomeDir="/Users/maverick"`（另含 `HomeDir=""`、`HomeDir="/"`、`HomeDir="D:\\"`、`HomeDir="\\\\server\\share\\"` 边界）与六组路径：① `/Users/maverick/workspace/项目中心/.worktrees/MDM`、② `/Users/maverick2/repo/MDM`、③ `/Users/maverick/workspace/very-long-service-directory-name`、④ `D:\work\apps\MDM` 与 `\\server\share\apps\MDM` 与 `D:rel\repo`、⑤ `/tmp/a b/#x?y/100%done`、⑥ `/tmp/dev@example.com/repo`
- **WHEN** 对 ① 分别以 `fish(24)`、`tail(2,24)`、`basename`、`full(maxLength=40, dynamicBudget=40/16/10/6)` 调用 `FormatSmartPath`，并对 ②–⑥ 分别经 `FormatSmartPath` + ANSI 与 Codex 发射
- **THEN** ① 中 `fish` 产出 `~/w/项/.w/MDM`（13 列），`tail` 产出 `.worktrees/MDM`（14 列），`basename` 产出 `MDM`（3 列），`full` 依次产出 35 列完整路径（L0）→ 13 列（L1）→ `~/…/MDM`（L2）→ `…/MDM`（L3）；② 及全部空/POSIX 根/Windows 盘符根/UNC 共享根 `HomeDir` 绝不误替换 `~`；③ 在 `maxLength=16` 产出 `very-long-servi…`（16 列）；④ `D:\work\apps\MDM` 生成 `file:///D:/work/apps/MDM`、`\\server\share\apps\MDM` 生成 `file://server/share/apps/MDM`、`D:rel\repo` 不生链接；⑤ 生成 `file:///tmp/a%20b/%23x%3Fy/100%25done`；⑥ 展示路径邮箱被脱敏且不输出 OSC-8 链接；Codex 全部输出纯文本无 `file://`

#### Scenario: 宽屏 Row 1 动态剩余预算逐级左至右停止与 L1 底线触发 L2 Git 紧缩

- **GIVEN** `style="full"`、`maxLength=40`、`narrow.breakpoint=80`、`paddingLeft=2, paddingRight=2, minGap=4`，路径 `/Users/maverick/workspace/company/apps/MDM`（`~` 后 28 列）、`ExtraDirCount=2`（` (+2)` 5 列）与确定兄弟段：`status="● READY"`（7）、`model="Opus 4.6"`（8）、`context="ctx ████░░░░░░ 40%"`（18）、`git="⎇ feat/layout [!4] +12 -3"`（25）、`Right="14m │ $0.48"`（11），扣除路径本体后 `siblingW = 90` 列
- **WHEN** 分别在 `140` 列（`contentW=136`）、`112` 列（`contentW=108`）与 `98` 列（`contentW=94`，均 `>= 80` 宽屏）构建 Row 1 `LayoutIR`
- **THEN** `140` 列下 `availPathCols=46 >= 28` 显示完整 28 列 `~/workspace/company/apps/MDM`；`112` 列下 `availPathCols=18` 按逐级左至右首次满足即停输出 **`~/w/c/apps/MDM`**（14 列 `<= 18`，总宽 `104 <= 108`）且完整保留 Git `[!4] +12 -3`；`98` 列下 `availPathCols=4 < 8` 且未压缩路径 `28 > 4`，L1 守住 8 列底线后升级 L2 紧缩 Git 为 `⎇ feat/layout*`（14 列，释放 11 列得 `availPathCols=15`）再重跑 L1 一次停在 **`~/w/c/apps/MDM`**（14 列，总宽 `93 <= 94`）

### Requirement: 六套内置主题库、显式覆盖标记与胶囊降级

`domain/config` 与双发射器 SHALL 提供 `default`、`tokyo-night`、`catppuccin-mocha`、`nord`、`minimal-mono`、`capsule` 六套内置 TrueColor 主题（与布局预设正交），默认保留全高 `█░` 与 ` │ ` 并完整兼容 `ascii`/`blocks`/`squares`/自定义 glyph；通过单入口 `ResolveForHost` 维护 `ExplicitName` + 10 槽 `ColorOverrideMask`；并为 `capsule` 主题按精确 `1..4` 列边界提供统一计宽渲染、剥胶囊截断与 `NO_COLOR`/Codex 降级。

- 单入口 `ResolveForHost` 按 `preset → global → workspace → hostOverride` 一次性展开并清空 `HostOverrides`，再叠加 CLI 显式参数，确保 `Builder`、`EffectiveRows` 与 `Emitter` 永远使用同一份有效主题。
- `capsule` 主题仅对 Row 1 `status` 状态徽章与 `model` 名称启用 `Span.Capsule = true`（`SpanVisibleWidth` 在 `Builder` 与 `ansi.Emitter` 统一计 `MeasureVisibleWidth(sp.Text)+2`）：① `textW+2 <= rem` 保留完整胶囊（ANSI `48;2;...` 包裹 `" " + text + " "` 自闭合 `\x1b[0m`，`NO_COLOR`/`TERM=dumb`/Codex 为 `[text]`）；② `textW+2 > rem` 且 `rem >= 4` 且 `firstGraphemeW + ellW + 2 <= rem` 保留胶囊并在内部截断（如 `[A…]`/` A… `）；③ 否则先剥胶囊再按字素簇截断纯文本，随后包裹 SGR/OSC-8 确保闭合。

#### Scenario: 切换 6 套主题、保留自定义 glyph、单槽覆写与 CLI 主题压过 hostOverrides

- **GIVEN** 全局配置含 `theme.colors.model="#FF5500"`、`hostOverrides.codex.theme.name="capsule"`，以及叠加 `barStyle="blocks"`、`icons="ascii"` 与 CLI `preview --host codex --theme nord`
- **WHEN** 分别经单入口解析 + `Builder` + 双发射器渲染
- **THEN** 6 套主题均输出对应 R5 调色板 TrueColor SGR 且默认保持 `█░` + ` │ `；`blocks` 输出 `▰▱`、`ascii` 退化为 `#-` 与 ` | `；CLI `--theme nord` 在 `Builder` 与 `Emitter` 两侧同时生效（不被 `hostOverrides.codex` 改回 `capsule`），未覆写槽位取 `nord`、显式 `theme.colors.model` 保留 `#FF5500`

#### Scenario: `capsule` `1..4` 列精确边界（单宽/双宽 CJK/Emoji）与 `NO_COLOR`/Codex 降级

- **GIVEN** 配置 `theme.name="capsule"`，测试单宽 `"A"`、双宽 `"中"`、长串 `"Alpha"` 与组合 Emoji 在 `rem = 1/2/3/4/100` 下分别渲染普通 ANSI、`NO_COLOR=1`、`TERM=dumb` 与 Codex `UiTree`
- **WHEN** 检查渲染结果、SGR 闭合与每行可见列宽
- **THEN** `"A"` 于 `3` 列保留完整胶囊 `[A]`/` A `、`"中"` 于 `4` 列保留完整胶囊 `[中]`/` 中 `、`"Alpha"` 于 `4` 列输出内置省略号胶囊 `[A…]`/` A… `、`"中"` 于 `3` 列剥胶囊输出纯文本 `"中"`（2 列）、`"Alpha"` 于 `2` 列剥胶囊输出 `"A…"`（2 列）；`NO_COLOR=1` 与 `TERM=dumb` 零 SGR 颜色码；Codex 降级粗体 `[text]` 无非法背景属性；全部输出可见宽严格 `<= HostWidth` 且零未闭合转义序列

## MODIFIED Requirements

### Requirement: 二维行左右编排与窄屏自适应覆盖（改自 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md`：真实宽度与确定性边距收缩、独立五级单行降级、全域可行垂直预算、三行均衡与零盘分作用域降级）

`HostNormalizer`、`layout.Builder`、`ansi.Emitter` 与 `RenderService`/`PreviewService` SHALL 执行真实宽度单次扣减与确定性边距收缩、真实外边距渲染、独立状态 5 级单行渐进降级、全域可行双约束垂直预算、R5 三行均衡预设排布、纯内存零盘分作用域降级缓存与会话时长去噪。

- **真实宽度与确定性边距收缩**：已知正宽度下四宿主 `DetectWidth` 取消 `20` 列人工抬升（Claude 扣框架 `4` 列后 `<= 0` 返回 `-1` 空帧哨兵，未知宽度仍回退 `120`）；`RenderService`（含 `RenderFallback`）向 `DetectWidth` 恒传 `0` 取 `HostWidth`。`Builder.Build` 唯一执行确定性边距收缩：`HostWidth <= 20` 时 `padL=padR=0`；`HostWidth > 20` 时当 `padL+padR > HostWidth-20` 循环每次将较大侧减 `1`（相等先减 `padR`，奇数余量留 `padL`），得 `ContentWidth = HostWidth - padL - padR` 并写入 `LayoutIR` 与行级 `RowNode.MinGap`。默认 `2/2/top=1/rowGap=0/between/minGap=4`；旧 `horizontalPadding > 0` 仅在对应侧新边距为 `nil` 时回退。
- **对齐与独立状态 5 级单行渐进降级**：统一行宽公式（`between: leftW + rowMinGap + rightW`；`flow: leftW + sepW + rightW`，仅双侧非空计中间开销）；窄屏基线与 L3 柱宽均取 `min(wideCells, narrowCells)` 绝不反向扩大；L5b 在删除 Row2 `speed` 前先将配额主柱退为纯百分比再退让行级 `MinGap` 至 `1`，保五语满额四桶 80 列不丢 `speed`；L5c 按核心段最低可辨识宽度与淘汰序（`status -> model -> context`）在扣除分隔符后分配可行预算；`Builder` 与 `ansi.Emitter` 严禁将单行拆为多行或输出可见宽 `> HostWidth`；`ansi.Emitter` 行首输出 `PaddingLeft` 空格，行末不输出未着色的 `PaddingRight` 填充空格（不排除行末胶囊自身带背景色的 1 格内边距），全空或 `HostWidth < 0` 输出空字节流。
- **三行均衡预设与窄屏 `speed`**：`full` 预设为 Row1 `Left:[status,model,context,project,git] Right:[duration,cost]`、Row2 `Left:[quota,cache,tokens] Right:[speed]`、Row3 `Left:[tools,agents,tasks,mcp] Right:[environment,session]`，`narrow.hideSegments` 默认 `["environment", "session"]`；`IsNarrow` 按 `HostWidth < Breakpoint` 判定。
- **全域可行双约束垂直预算**：`ApplyVerticalBudget` 按四宿主高度来源（Pi `terminal_height > LINES > 0`，Claude/Agy/Codex `LINES > 0`）与槽位后 `configuredTop` 联合计算 `stableMax = max(normalHeight, extRows+1)` 与 `hardMax`，令 `hudCapacity = max(0, targetMax - extRows)`，按 `hudCapacity == 0 / 1 / >= 2` 分支确定性收敛，数学保证所有合法组合均满足 `resultHUDLines + extRows <= targetMax` 且零越界 panic。
- **会话时长去噪与真零盘分作用域 `RenderFallback`**：`renderDuration` 对 `DurationSec <= 0` 隐藏、`1..59s` 显示 `<N>s`、`>= 60s` 维持既有格式（配额倒计时不受影响）；`RenderFallback` 使用纯内存 `DisklessNormalizer` + `MemoryOnlyTranslator` + 词法 `filepath.Clean` + 分作用域有界 32-LRU 缓存（仅获胜提交写入），彻底杜绝任何隐蔽磁盘 IO 与跨工作区视觉配置串用。

#### Scenario: 宽屏留白、极窄 `1..23` 列确定性边距收缩与 override/非 override 等价

- **GIVEN** 默认 `2/2` 与非对称 `6/1` 配置，以及 `100` 列（Claude `COLUMNS=104` / `WidthOverride=100` / `Preview(100)`）、`21/22/23/24` 列、极窄 `1/2/8/10/12/13/16` 列及 Claude `COLUMNS=4` 输入
- **WHEN** 分别渲染满载状态（在 `emitter/ansi` 与 `app` 层用真实 `ansi.Emitter` 验收，在 `domain/layout` 层用纯 IR 验收）
- **THEN** `100` 列三路径均 `HostWidth=100, ContentWidth=96`、顶空行 1 行、左缩进 2 空格、每行宽 `<= 98 <= 100`；默认 `2/2` 在 `21/22/23/24` 列分别收敛为 `padL/padR = 1/0, 1/1, 2/1, 2/2`（`ContentWidth=20`），非对称 `6/1` 在 `24` 列收敛为 `3/1`；`1..16` 列均与同值 `WidthOverride` 逐字节等价、核心段可行截断且可见宽严格 `<= HostWidth`；Claude `COLUMNS=4` 输出空字节流

#### Scenario: 80 列五语满额四桶（实测/估算 `speed`）与 45 列核心段可行分配

- **GIVEN** 英文/简中/繁中/日文/韩文 5 语 × Agy 4 配额桶全 `100%`（含实测 `68 tok/s` 与估算 `~68 tok/s`）、`barWidth=2, narrowBarWidth=20` 变体，以及含超长模型名与长 `status` 的 `45` 列满载状态
- **WHEN** 在 `80` 列与 `45` 列下分别经 `Builder` + `ansi.Emitter` 渲染
- **THEN** `80` 列全部 5 语 × 4 桶 `100%` × 实测/估算场景均输出 3 行正文零拆行、每行可见宽 `<= 78 <= 80`，且 L5b 在先将配额主柱退纯百分比后完整保住 Row2 右锚点 `speed`；`barWidth=2, narrowBarWidth=20` 在窄屏初始态与 L3 均保持 `2` 格绝不扩大；`45` 列下按核心预算分配同时保留可辨识 `context` 与 `model`，零溢出零拆行

#### Scenario: 全域可行垂直预算边界组合与会话时长去噪

- **GIVEN** 六组垂直边界：① 3 行 `top=1, gap=1` + `Notice`（24 行）；② 3 行 `top=1, gap=0` + `Notice` + `extRows=1`；③ Pi `footer` `H=24`、1 行 `minimal`、`top=0`、`extRows=1`；④ Pi `footer` `H=7`（`hardMax=1`）+ `extRows=1`；⑤ Pi `footer` `H=4` 纯 `Notice` + `extRows=1`；⑥ `H=12` 与 `H=8`（含 `Notice`, `extRows=0`）；及 `DurationSec=0/1/45/60` 配 `ResetInSec=45`
- **WHEN** 分别执行 `ApplyVerticalBudget` 与渲染
- **THEN** ① 4 行 `<= 6`（3 正文+Notice）；② 4 行 `<= 4`（2 正文+Notice+ext）；③ `stableMax=2, hudCapacity=1` 保住 Row 0 + ext 共 2 行不清空 1 行 HUD；④⑤ `hudCapacity=0` 清空 HUD 仅留 ext（`0+1=1 <= 1`）零不可行与零 panic；⑥ `12` 行保 3 正文、`8` 行保 Row 0 + Notice 共 2 行；`DurationSec` 正确隐藏 `0s`/显示 `1s`/`45s`/`1m` 且配额倒计时不变

#### Scenario: `RenderFallback` 跨工作区隔离与 100% 零磁盘 IO（含非 nil Env 与冷自定义语言包）

- **GIVEN** 工作区 A 设 `theme.name="capsule", paddingLeft=6`（含一次被放弃的 `PrepareRender` 修改），并注入监控文件系统读取的环境变量（含存在 `~/.claude/settings.json` 与未预热外部语言包目录）
- **WHEN** 对无缓存帧的工作区 B 以非 nil `Env` 调用 `RenderFallback`
- **THEN** 工作区 B 回退内存默认 `full` 绝不借用工作区 A 的视觉配置或未提交变更；且 `RenderFallback` 全程对配置、快照、Claude 设置、符号链接与外部语言包执行零次磁盘 IO

### Requirement: LayoutIR 到 Codex UiTree 发射与四项硬上限保障（改自 `.spec-dev/2026-12-07-04-codex-mcp-adapter/spec/codex-mcp-adapter-design.md`：三层间距零漂移、显式主题覆写、结构化裁剪与 MCP 作用域空帧安全）

`uitree.Emitter` 与 `mcp.Server` SHALL 将扩展后的 `LayoutIR` 序列化为符合 Codex `statusline.d.ts` 的合法 JSON `UiTree`，落实跨发射器零漂移三层间距、显式主题覆写颜色解析、`capsule` 降级、结构化限额裁剪，并在 MCP 侧实现作用域隔离与合法空帧防迟到复活，同时无条件维持版本门控与四项硬上限。

- **三层间距与自定义分隔符零漂移**：① 段内多样式 run 包裹进 `row(gap:0)`（单 run 直接内联）且**保留段内必要空格**（不 `TrimSpace`）；② 段间（及 `flow` 左右连接）按分隔符特征分三类：带外围空格（如 `" │ "`）修剪首尾 1 空格放 `row(gap:1, wrap:"wrap")`；纯空白省略分隔符节点放 `row(gap:max(1, visibleW), wrap:"wrap")`；无外围空格（如 `"|"`）放 `row(gap:0, wrap:"wrap")` 保留原样字符实现与 ANSI 零列漂移；③ `AlignMode=="between"` 时左右双组用 `row(gap:rowMinGap, justify:"between", wrap:"wrap")`，`AlignMode=="flow"` 时合并为单 `row`；多行在 `SupportsCol(HostVersion)==true` 时发射根 `col(gap:ir.RowGap)`，旧版降级为根 `row(gap:3, wrap:"wrap")`（旧版宿主侧折行为合法呈现例外，树中绝不含 `col`）；不伪造空白文本叶子模拟外部 `paddingLeft`/`paddingTop`。
- **显式主题覆写、胶囊降级与结构化裁剪**：仅当 `!theme.ExplicitName && !theme.ExplicitColors.Has(slot)` 时映射 Codex 原生语义色；显式设置即输出标准化合法色或 `#RRGGBB`；`Span.Capsule==true` 降级粗体 `"[<text>]"`；`file://` 降纯文本；`enforceLimits` 按容器角色（`root`/`side`/`segment`/`bar`）连带相邻分隔符整段裁剪、向真正末尾保留行追加省略号，并用 `uniseg` 字素边界截断不撕裂 Emoji/ZWJ，守四项硬上限。
- **MCP 作用域隔离与合法空帧防迟到复活**：帧缓存携带 `scopeKey`（缺 `thread.id` 按 `"default:" + scopeKey` 隔离不同工作区）；成功计算且输出合法 `"null"` 进入原子获胜门，写入带 `seq`/`scopeKey`/`isValidEmpty:true` 的缓存条目并调用 `Commit()`；任意降级路径（满池/错误/非法 JSON/超时/取消/关闭/序号竞争失败）命中同 `scopeKey` 且 `isValidEmpty==true` 的更新记录时直接返回 `"null"`，绝不借旧请求 stdin 复活已清空的旧帧；跨工作区 `scopeKey` 不匹配禁止复用缓存帧。

#### Scenario: Codex 分隔符零漂移、显式同值覆写、256 节点结构化裁剪、MCP 空帧防复活与跨工作区隔离

- **GIVEN** 含多样式 `ctx` 段与 `" │ "`/`"|"`/`"  "` 三种分隔符的 `LayoutIR`、超 `256` 节点含组合 Emoji 的 `LayoutIR`，以及 Codex MCP 同线程并发竞争（旧请求 A `WORKING` 迟到、新请求 B 合法 `"null"` 先获胜）和工作区 A/B 均缺失 `thread.id` 时的满池降级场景
- **WHEN** 分别调用 `uitree.Emitter.Emit` 与 `mcp.Server` 处理并发请求
- **THEN** `" │ "` 用 `gap:1` + `"│"`、`"|"` 用 `gap:0` + `"|"`、`"  "` 用 `gap:2` 无分隔符节点，段内 `"ctx "`/`" 40%"` 完整保留；显式同值 `#7aa2f7` 仅该槽输出 `#7AA2F7` 其余保持语义色；256 节点裁剪零孤立分隔符、省略号在真末尾、Emoji 完整；MCP 竞争中 B 合法 `"null"` 获胜并提交 `Commit()`，迟到 A 落败后命中 B 的 `isValidEmpty` 缓存同样返回 `"null"` 不复活 `WORKING` 且不提交；缺 `thread.id` 的工作区 B 降级绝不复用工作区 A 的缓存帧

### Requirement: Pi 零依赖薄扩展、默认 Footer 槽位切换与防超宽崩溃保护（改自 `.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md`：复合布局状态同步、同步缓存限高、白名单环境隔离与槽位感知留白）

Pi 扩展（`adapters/pi/`）、`client.ts` 与 `host/pi` 归一化器 SHALL 维护 `(width, height, surface, hasVisibleExtensionStatus)` 复合布局状态触发防抖重绘、对同步失配旧缓存执行有界限高并隔离多窗口显示环境，使 Daemon 侧统一执行槽位感知留白与全域可行垂直预算，同时保持同步 `render(width)` 零阻塞、逐行 `truncateToWidth` 防崩溃与合法空帧清除契约。

- `hasVisibleExtensionStatus` 与实际追加第三方状态行共用 `hasVisibleText`（剥离 SGR 及非 SGR 转义后检查非空）；四元组任一变化递增 `layoutGeneration` 调度重绘并拒收旧代次迟到响应；同步 `render()` 中若旧缓存超出当前 `(height, surface, hasVisibleExtensionStatus)` 对应的 `hudCapacity`，先剥顶空行并截留前 `hudCapacity` 行（`0` 则清空）再独立追加可见第三方状态行。
- `client.ts` 每次 `render` 请求透传白名单显示环境 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}`（未设键发显式 `""` 清除 Daemon 启动环境继承，禁止透传整份 `process.env`）。
- `surface=="footer"` 默认应用完整 `2/2/top=1`；`surface=="below"` 或 `"above"` 未显式配置 `hostOverrides.pi.layout.paddingTop` 时默认抑制 `paddingTop=0`（显式配置优先）；收到 `{ok:true, lines:[]}` 清空 `cachedLines` 而可见第三方 `setStatus` 仍独立渲染。

#### Scenario: Pi 复合状态重绘、同步失配缓存限高、SGR 纯色状态忽略与共享 Daemon 多窗口 `NO_COLOR` 隔离

- **GIVEN** 两个连接同一 Companion Daemon 的 Pi 客户端（窗口 A `NO_COLOR=""`，窗口 B `NO_COLOR=1` + `theme.name="capsule"`），以及宽 `80` 列下经历高度 `24 → 8`（模拟 IPC 延迟/失败）、纯色空白 `setStatus`（`"\x1b[32m  \x1b[0m"`）vs 可见 `setStatus`、`footer`/`below`/`above` 切换与 `{ok:true, lines:[]}` 的会话
- **WHEN** 触发各状态变更并检查同步 `render()` 与异步刷新后的输出
- **THEN** 高度从 `24` 骤降至 `8` 时，即使异步重绘尚未返回或 IPC 失败，同步 `render()` 立即对旧缓存执行有界裁剪绝不返回超高 5 行；纯色空白 `setStatus` 既不渲染也不触发 `hasVisibleExtensionStatus`；`below`/`above` 默认抑制顶空行、显式 `hostOverrides.pi.layout.paddingTop=1` 恢复顶空行；空帧清除 HUD 保留独立可见 `setStatus`；共享 Daemon 下窗口 A 收到彩色胶囊、窗口 B 收到零 SGR `[text]` 降级且零串扰

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`：新增排版/路径/主题存在性校验、AST 空/null 拒绝、异常回退一致与 `Get` 兼容）

`domain/config`、`jsonc.Store`、`ConfigService`、`PreviewService` 与 `schemas/config.schema.json` SHALL 将全部 `#3` 新增字段完整纳入存在性校验、AST 显式 `null`/空嵌套拒绝、CLI `set/unset` 白名单、最小化 RFC 6901 `DiffProfile`、深拷贝、合并、非递归 Schema、异常一致回退与 `ConfigService.Get` 生效值读取，并保持旧 `layout.horizontalPadding` 兼容回退。

- 合法范围：`layout.{paddingLeft,paddingRight}`（`*int`, `0..20`）、`layout.paddingTop`（`*int`, `0..4`）、`layout.rowGap`（`*int`, `0..2`）、`layout.alignMode`（`"between"|"flow"`）、`layout.minGap`（`*int`, `1..16`）、`layout.path.style`（`"basename"|"tail"|"fish"|"full"`）、`layout.path.depth`（`*int`, `1..10`）、`layout.path.maxLength`（`*int`, `8..120`）、`theme.name`（6 套主题名）；均支持单层 `hostOverrides.<host>.*`。
- AST 严格存在性校验与 Schema 一致：`jsonc.Store` 在原始 `hujson` AST 阶段拒绝上述字段显式 JSON `null`、空枚举字符串及 `hostOverrides.<host>` 内任意 `"hostOverrides"` 键（含空对象 `{}`）；剥离工作区 `customSegments` 后直接校验原始安全覆盖层；工作区非法（`ErrWorkspaceConfigInvalid`）时 `RenderService` 与 `PreviewService` 统一保留合法全局视觉 Profile（强制离线不变）；`schemas/config.schema.json` 用非递归 `$defs/hostOverrideProfile`；`ConfigService.Get` 在展示副本上补齐有效 `Theme`/`Layout` 默认值保持既有 CLI 读默认键契约。

#### Scenario: 显式零边距保真、显式 `null`/空嵌套 `hostOverrides` 拒绝、非法工作区 `Render`/`Preview` 一致与 `config get` 兼容

- **GIVEN** 全局设 `theme.name="nord", layout.horizontalPadding=4`，合法工作区覆写 `layout.paddingLeft=0`，以及一组非法输入（`path.depth: 0`、`path.depth: null`、`alignMode: ""`、`hostOverrides.pi.hostOverrides: {}`）和一份空全局配置
- **WHEN** 依次执行合并、往返 `DiffProfile`、`LoadEffective`/`ValidateProfile`/`ValidateAndCoerceSet`、`Render`/`Preview` 对比与 `ConfigService.Get`
- **THEN** 合法工作区生效 `paddingLeft=0, paddingRight=4, theme.name="nord"` 且 `DiffProfile` 对显式 `0` 发 Set；全部非法输入（含显式 `null`、空枚举与空嵌套 `hostOverrides: {}`）均被运行时与 Schema 一致拒绝；工作区非法时 `Render` 与 `Preview` 均保留全局 `nord` 主题；空配置下 `config get theme.colors.model` 与 `layout.paddingLeft` 返回有效默认值（退出码 `0`）且不污染显式覆写标记

### Requirement: 全屏图形化 TUI 配置工作室（`agent-hud config`）（改自 `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`：主题/边距/路径联动、作用域级恢复继承与基于边框尺寸的物理高度护栏）

TUI Config Studio（与共用 `PreviewDock` 的 Setup Wizard）SHALL 在 Section 4 暴露 `inherit` + 6 套内置主题切换器、在 Section 2 通过声明式字段表暴露新边距/对齐/路径配置项与作用域级恢复继承操作，并基于 Lip Gloss 真实边框/内边距尺寸严格守住 AltScreen 物理高度 `H` 与底栏 `H-1`。

- 作用域级 `inherit` 语义：Section 4 主题项含 `inherit` + 6 套显式主题，Section 2/4 单字段恢复继承（`Backspace`/`u`）**仅删除当前编辑作用域的对应字段**（如在 `hostOverrides.codex` 层置 `theme.name` 为 `inherit` 时若全局仍设 `nord`，合并后 `ExplicitName` 仍为 `true` 且 Codex 输出 `nord`；重置 `theme.name` 不删除显式 `theme.colors.*`）；Section 2 用声明式字段描述表统一导航/上下限/重置，不与 `+/-` 增删行热键冲突。
- `PreviewDock` 真实物理画布护栏：`CycleCompactTab()` 同步更新 `d.Format`；透传 `m.opts.Env`；`StudioModel`/`WizardModel` 先分配物理预览盒高度上限，再按 `canvasW = max(16, boxWidth - style.GetHorizontalFrameSize())` 与 `maxContentLines = max(1, maxBoxH - style.GetVerticalFrameSize())` 同时执行 `UiTree` 单行 JSON 硬折行与 ANSI 水平裁剪（截断提示计入 `maxContentLines`），渲染后复核总物理行数恒 `== H`、底栏固定 `H-1`；`Wide 120` 按真实 `120` 列生成并按 `canvasW` 水平裁剪保留双宽对齐验证能力。

#### Scenario: TUI 多层 `inherit` 语义、长 `UiTree` JSON 按 `GetHorizontalFrameSize` 硬折行与 `90×24` 大间距物理高度守恒

- **GIVEN** 全局设 `theme.name="nord", theme.colors.model="#FF5500"` 且 `hostOverrides.codex.theme.name="capsule"` 的带注释 `config.jsonc`，装配真实 Studio 与 Wizard（`120×36` 与 `90×24`）
- **WHEN** 在 Codex 宿主编辑层将 `theme.name` 恢复为 `inherit`，在 Section 2 设 `paddingLeft=0, paddingTop=4, rowGap=2, path.style=full`，按 `t` 切 `CompactTab` 至 `UiTree` 渲染超长单行 JSON，再 `Ctrl+S` 保存
- **THEN** Codex 宿主层仅删除 `hostOverrides.codex.theme.name`（预览立即回退至全局 `nord` + `#FF5500` 模型色，而非误清空全局颜色或退回默认语义色）；`CompactTab` 与 `Format` 同步；无论 4 行 + `top=4, gap=2` 大间距还是超长 `UiTree` JSON，按 `boxWidth - GetHorizontalFrameSize()` 折行裁剪后 Studio 与 Wizard 均严格满足总物理行数 `== H`、底栏固定 `H-1`、每行宽 `<= W`；保存 100% 保留注释

### Requirement: 统一 CLI 渲染、预览、绑定与诊断（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`：扩展 `preview --theme`、`doctor` 合法空帧解耦、五语门禁与架构红线）

CLI 入口、`DoctorService`、嵌入五语词典与架构测试门禁 SHALL 完整继承 `#2` 已冻结的 `render`/`preview`/`wire`/`doctor`/`sync` 契约，扩展 `agent-hud preview --theme <name>`，解耦 `doctor` 对用户合法空布局的误报，并保持五语词典 100% 键对齐与 `internal/arch_test.go` / `pi_embed_arch_test.go` 零放宽全绿。

- `agent-hud preview` 新增 `--theme <name>`（合法值为 6 套内置主题，非法值返回退出码 `2`），经单入口解析压过 `hostOverrides.<host>.theme.name`，样例状态含深层路径与 `HomeDir`。
- `DoctorService` 冒烟渲染：`smokePayloadForHost` 补充非零默认时长，且对无错误返回合法空帧（ANSI 空字节或 Codex 合法 JSON `"null"`）不误判 `SmokeRenderOK=false`（真实错误或非法 JSON 仍判定失败）。
- 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 同步所有新增 TUI 主题/边距/路径/恢复继承翻译键并纳入 `translator_test.go` 必需键门禁；`internal/domain/...`（含 `_test.go`）严格零 `internal/adapter`/`os`/`net/url` 导入与零 `init()`，`CGO_ENABLED=0` 六平台交叉编译不受破坏。

#### Scenario: CLI `preview --theme`、`doctor` 合法空布局、`arch_test.go` 零放宽与五语键对齐

- **GIVEN** 隔离临时目录环境下的 CLI（含一份仅配置 `layout.rows=[["duration"]]` 的合法配置）与全量嵌入五语词典
- **WHEN** 依次执行 `agent-hud preview --theme tokyo-night --width 120`、`agent-hud preview --theme tokyo-night --host codex --format uitree`、`agent-hud preview --theme invalid`、`agent-hud doctor --host all --json`，并运行五语键一致性与 AST 架构测试
- **THEN** `tokyo-night` ANSI/UiTree 预览均退出 `0`、`--theme invalid` 退出 `2`；`doctor` 在合法空布局配置下 `SmokeRenderOK==true` 且 `report.OK==true`（不因空帧误报）；五语词典键集合 100% 相等且 `TestASTArchitectureBoundaries`（含全部 `domain/*_test.go`）与 `TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` 零放宽全绿
