# final-tui-v5 界面约定摘要、组件映射表与还原要点

## 1. 项目界面约定摘要（含证据路径）

- **技术栈与纯静态约束**：Go 1.27（`CGO_ENABLED=0` 6 平台静态构建，证据：`go.mod`、`Makefile`），新增 Charm v2 TUI 生态：`charm.land/bubbletea/v2 v2.2.0`、`charm.land/lipgloss/v2 v2.1.1`、`charm.land/bubbles/v2 v2.2.2`、`charm.land/huh/v2 v2.0.3`（全部限定于入站适配器 `internal/adapter/inbound/tui`，受 `internal/arch_test.go` AST 门禁守护）。
- **设计令牌与五语体系**：复用 `internal/domain/config/profile.go` 10 语义色槽（`ok`/`warn`/`critical`/`model`/`project`/`git`/`muted`/`accent`/`separator`/`number`）、`internal/domain/layout/width.go` `rivo/uniseg` 东亚宽字符列宽计算与 `internal/adapter/outbound/i18n/` 五语词条体系（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）。
- **参照基准**：顶部实时 HUD 预览条沿用子项目 `#1` 定稿 `final-hud-v1`（`.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/assets/final-hud-v1/`）。
- **渲染档位与已知偏差**：3 份归档定稿（`final-config-studio-v5`、`final-setup-wizard-v5`、`final-inspect-popup-v5`）为浏览器等宽终端模拟器**等价演示**。已知偏差：
  1. 浏览器等宽字体与真实终端（Ghostty / iTerm2 / WezTerm / Windows Terminal）存在像素级字距与真彩色降级差异；
  2. 原型通过快捷预设按钮演示代表性选项（如 2 组阈值、4 个断点预设、示例自定义段），生产 TUI 在保持完全一致的布局壳与双列网格基础上，提供全量 `schemas/config.schema.json` 表单输入与校验（含 `layout.narrow.rows` 切换编排、`layout.horizontalPadding`、`metrics.*.barFilled`/`barEmpty`、全 18+ 模块 `hideSegments`、10 色槽自由输入与 `customSegments` 完整 CRUD）；
  3. 浏览器以鼠标点击替代终端键盘导航，生产环境采用键盘事件循环驱动（`1-7`、`Tab`、`↑↓/jk`、`←→`、`Space`、`Enter`、`r`、`x/Del`、`h`、`f`、`a`、`p`、`Ctrl+S`、`Ctrl+Z`、`?`、`q/Esc`）。

## 2. 组件映射表

| 原型区域 | 项目组件与变体 | 源码路径 | 类型 | 说明 |
|---|---|---|---|---|
| Config Studio 顶部全宽双宽 + UiTree + 动态负载实时预览区 | `PreviewDock` + `LoadAnimator` + `PreviewService.Preview`（`DraftProfile`/`StateOverride`） | `internal/adapter/inbound/tui/preview_dock.go`<br/>`internal/app/preview_service.go` | 扩展 | 零写盘渲染 Wide 120 + Narrow 80 + 4 宿主 + `UiTree JSON`；补齐样例 `MCP`/`Memory`/`Week`/`Custom`；支持 `[a]` 动态负载跨越阈值演示；终端 `<32` 行自动折为单页签 |
| Config Studio 7 分区左导航、稳定双列表单、双行属性标签与弹窗 | `StudioModel`（`FormGrid` + `MetricOverrideForm` + `ColorSlotEditor` + `CustomSegEditor` + `ConflictModal` + `QuitModal`） | `internal/adapter/inbound/tui/studio.go`<br/>`internal/adapter/inbound/tui/studio_forms.go`<br/>`internal/adapter/inbound/tui/modals.go` | 新增 | 左固定标签列 + 右选项列内自动续行（`<90` 列统一切上下堆叠）；全量双行「本地化名称 + 属性路径」；`locale` 切换即时五语重译；`--project` 锁定分区 7；SHA-256 冲突三选一与脏退出确认框 |
| Config Studio 分区 2 二维行编排器、单行操作条与单次唯一模块库 | `RowComposer` + `ActionHintBar` + `ModulePalette` | `internal/adapter/inbound/tui/studio_layout.go` | 新增 | 行内模块芯片零内嵌按钮；上方醒目单行操作提示条；下方完整模块库强制每模块在当前矩阵全局最多出现一次（已放置锁定，移出即解锁）；支持切换编辑 `layout.rows` / `layout.narrow.rows` |
| Setup 5 步引导向导与可选宿主自动检测绑定 | `WizardModel`（嵌入 `huh/v2.Form`）+ `DoctorUseCase` + `WireUseCase` | `internal/adapter/inbound/tui/wizard.go` | 新增 | 5 步向导随 Step 1 实时五语重译并标注属性路径；Step 5 仅预勾选 `Detected && !Wired && !ForeignOwner`，勾选 `ForeignOwner` 强制弹窗二次确认 `--replace` |
| Inspect 溢出详情检查弹窗、1s 轮询心跳与无快照降级 | `InspectModel` + `InspectService` + `SessionSnapshotStore` | `internal/adapter/inbound/tui/inspect.go`<br/>`internal/app/inspect_service.go`<br/>`internal/adapter/outbound/storage/cache/session_snapshot.go` | 新增 | `RenderService` 非冒烟变更去重落盘快照；`InspectModel` 单键 `q`/`Esc`/`Enter` 退出、`0-5` 过滤、`←/→` 切会话、`p` 启停 1s 轮询、`r` 强制刷新补采；支持非 TTY 与 `--json`/`--plain` 直出 |
| 稀疏校验、最小化差量、SHA-256 乐观锁回写与五语词条 | `domain/config`（`ValidateProfile`/`DiffProfile`）+ `jsonc.Store`（`LoadEditable`/`SaveDraft`）+ `EmbedTranslator` + `cli.Runner` | `internal/domain/config/diff.go`<br/>`internal/domain/config/validate.go`<br/>`internal/adapter/outbound/storage/jsonc/store.go`<br/>`internal/adapter/outbound/i18n/locales/*.json`<br/>`internal/adapter/inbound/cli/root.go` | 扩展 | 独占文件锁下校验 SHA-256、写 `.undo.jsonc` 并仅 patch 变更路径 100% 保注释；补齐 5 语全量键集合；兼容全部既有 CLI 子命令与退出码 |

## 3. 还原要点与模拟边界

1. **方案 A 主画布比例**：Config Studio 顶部吸顶全宽预览区（默认同时显示 Wide 120 与 Narrow 80；高度 `<32` 行自动收折为 `[Wide 120 | Narrow 80 | UiTree]` 单页签）；下方左栏固定 7 分区导航（宽度 ~24–28 列，窄终端 `<90` 列收紧为顶部紧凑条）+ 右侧编辑区；底行常驻快捷键与状态提示条。
2. **稳定双列网格对齐（强制）**：所有表单行在标准终端（`>=90` 列）固定为 `左标签列（固定列宽） + 右选项列`，超长选项列表在右侧选项列内直接换行接续对齐（同一起始列），严禁出现部分字段 1 行、部分字段选项整块掉到左标签下方的不齐现象；极窄终端（`<90` 列）统一全部切换为上下 2 行堆叠。
3. **双行字段标识与五语一致（强制）**：全部 7 个配置分区与 5 步向导中的每一个可配置字段，上方显示当前界面语言的清晰名称，正下方以淡色等宽字标注对应 JSONC 属性路径（如 `图标风格` / `theme.icons`）；所有选项值、18 个模块名、10 个色槽名、弹窗按钮与状态提示均随 `locale` 实时五语切换。
4. **版面编排洁净与单模块全局唯一（强制）**：行内模块芯片仅展示「本地化名称 + 模块 ID」，禁止在卡片内嵌入小按钮；统一在行上方渲染一行醒目的操作提示条；模块库中已被放置到任意行的模块置灰禁用，严禁跨行重复添加同一模块 ID，移出后立即可重新选用。
5. **动效与可访问性降级**：160ms `tea.Tick` 柔和微动效（运行态旋转帧、动态负载 `[a]`、保存高亮、`inspect` 1s 自动轮询），检测到 `NO_COLOR`、`TERM=dumb` 或 `AGENT_HUD_REDUCED_MOTION=1` 自动退化为静帧。
6. **模拟边界**：归档 HTML 原型中的配置保存/撤销/冲突、4 宿主检测结果与两份多宿主会话快照均为静态前端模拟，不触碰本机磁盘；生产环境全部由 Go 应用层用例与出站适配器真实执行。
