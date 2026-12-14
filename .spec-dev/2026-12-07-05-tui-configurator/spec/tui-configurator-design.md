# tui-configurator 设计

## 目标与成功标准

> 原始需求：见 [.spec-dev/roadmaps/2026-12-07-01-agent-hud.md](../../roadmaps/2026-12-07-01-agent-hud.md)（子项目 `#4 tui-configurator`）。

为 `agent-hud` Go 单二进制补齐终端图形化引导、全量配置与实时检查体验：提供独立的 `agent-hud setup` 分步引导向导（`Huh v2`，含对 `WireableHosts` 全部宿主的可选检测与安全绑定）、全屏图形化逐项配置与双宽实时 HUD 预览工作室（`agent-hud config`，`Bubble Tea v2 + Lip Gloss v2` + `hujson` SHA-256 乐观锁保注释回写）、以及终端溢出详情检查弹窗（`agent-hud inspect` / `-p`，带最近会话快照与 1s 自动轮询），完整支持五语实时切换、可访问性动效退化与 `CGO_ENABLED=0` 6 平台纯静态构建。

**成功标准**：
1. `agent-hud setup`（及等价别名 `agent-hud config --wizard`）提供 5 步嵌入式 `Huh v2` 实时预览向导（语言/HUD 短标签 → 预设 → 正交指标与柱状图 → 图标与币种 → 对 `WireableHosts` 全部宿主的可选自动检测与安全 `wire`），仅对本机已检测到（`Detected=true`）且未绑定的无冲突宿主默认预勾选，遇 agent-hud 未托管的 `statusLine`/`status_line_provider`（第三方命令、宿主内置预设或显式关闭）强制弹窗二次确认备份替换；首次无 `config.jsonc` 时在交互终端运行 `agent-hud config` 自动引导进入向导。
2. `agent-hud config [--project]` 提供采纳定稿 `v5`（方案 A）的全屏 TUI 配置工作室：顶部全宽实时预览（Wide 120 列 + Narrow 80 列 + `SupportedHosts` 全部宿主切换 + Codex `UiTree` JSON + 可选 `[a]` 动态负载跨越阈值演示，终端 `<32` 行自动折页签）+ 下方 7 分区左导航 / 右表单，覆盖 `schemas/config.schema.json` 全量可配字段（含二维行编排 `layout.rows` / `layout.narrow.rows` 切换 + 单次唯一可用模块库 + `horizontalPadding`、单模块指标覆写与自定义柱字符、`hostOverrides`、全局 `customSegments` 并在 `--project` 模式按 `ADR-0003` 安全锁定）。
3. 配置保存采用独占文件锁 + SHA-256 乐观锁 + `DiffProfile` 最小化 `hujson` CST 补丁回写：100% 保留手写注释与空行、保存前自动写 `config.undo.jsonc`（或 `.agent-hud.undo.jsonc`），外部并发修改时返回 `port.ErrConfigConflict` 并在 TUI 弹出冲突决策框（重加载 / 备份后强制保存 / 取消）；显式清空 `layout.narrow.hideSegments: []` 在重新加载时生效而不被预设默认覆盖。
4. `RenderService` 在非冒烟渲染（跳过 `doctor` 假负载）后按 `<host>:<sessionID>` 变更去重原子持久化轻量 `SessionSnapshot` 至 `<cacheDir>/sessions/`（`0600`，保留最新 20 条/清理 >24h）；`agent-hud inspect`（及顶层简写 `agent-hud -p`）提供单键关闭交互弹窗（多会话切换、单键 `0–5` 分区筛选、`j/k` 滚动、1s 自动轮询心跳、对窄屏裁剪隐藏探针与逐条任务/子代理/已完成工具目标补采），无快照时降级展示当前环境与本地缓存，非 TTY 或 `--json`/`--plain`/`--sessions` 直接输出结构化文本/JSON 返回 `0`。
5. 全 7 分区、18 模块名、10 色槽名、5 步向导与检查弹窗完整支持 `en`/`zh-CN`/`zh-TW`/`ja`/`ko` 五语实时切换、双行「本地化名称 + 下方配置属性名」与稳定双列网格对齐；`internal/arch_test.go`（新增禁 `charm.land/` 泄漏至 `domain`/`port`/`app`）、全部既有 CLI 契约与 `CGO_ENABLED=0` 6 平台交叉编译全绿。

## 非目标

- 不发起外部网络请求、不读宿主私有凭据/数据库、不主动轮询云端额度 API（额度延续 4 宿主原生下推与 5 分钟跨端快照，`inspect` 诚实标注快照年龄与 `stale` 状态）。
- 不破坏 `#1`/`#2`/`#3` 既有非交互子命令与退出码契约（`render` 恒返回 `0`、`config get/set/unset/undo/reset/schema`、`preview`、`wire`/`unwire`、`doctor`、`daemon`、`mcp`）。
- 不在 Claude Code / Agy CLI / Codex 宿主底栏强推超出宿主刷新周期的后台帧动画（动效与 1s 自动轮询仅作用于本特性新增的交互式 TUI / 向导 / 检查弹窗）。
- **不可接受的结果（对应下方 Scenario 验证）**：
  - `internal/domain`、`internal/port` 或 `internal/app` 反向依赖 `charm.land/` 或 `internal/adapter`；
  - TUI 保存洗掉用户 `config.jsonc` 手写注释/空行、忽略外部并发修改静默覆盖、或在 `--project` 模式允许编辑/写入 `customSegments`；
  - `agent-hud doctor` 的 `"SmokeCheck"` 冒烟渲染覆盖用户真实会话快照，或快照落盘阻塞 `render` / 导致非 `0` 退出码；
  - 版面编排允许在多行重复添加同一模块 ID，或移出模块后无法从模块库加回；
  - `setup` 向导未经用户二次确认覆盖 agent-hud 未托管的 `statusLine` / `status_line_provider`（第三方命令、宿主内置预设或显式关闭）；
  - 引入 CGO 依赖导致任一目标平台（`darwin/linux/windows` × `arm64/amd64`）`CGO_ENABLED=0` 静态编译失败。

## 关键决策

- **Charm v2 纯 Go 栈与六边形隔离（用户明确决定 + 代理版本核实，详见 [ADR-0006](../../adr/0006-charm-v2-tui-optimistic-jsonc-and-session-snapshots.md)）**：引入纯 Go `CGO_ENABLED=0` Charm v2 模块（`charm.land/bubbletea/v2 v2.2.0`、`charm.land/lipgloss/v2 v2.1.1`、`charm.land/bubbles/v2 v2.2.2`、`charm.land/huh/v2 v2.0.3`），全部交互状态机与视图收口在入站适配器 `internal/adapter/inbound/tui`；`internal/arch_test.go` 增设禁 `domain`/`port`/`app` 导入 `charm.land/` 的静态守卫。
- **独立 `setup` 命令与本机宿主检测（用户明确决定 + 代理补充 `Detected` 检测）**：`agent-hud setup`（别名 `agent-hud config --wizard`）执行 5 步嵌入 `Huh v2` 的实时预览向导；`port.HostWireStatus` 与 `port.HostCheck` 新增只读 `Detected bool`（仅在宿主配置文件或其目录已存在，或 `PATH` 上有宿主自身的程序名——如 `grok`、`cursor-agent`，泛称 `agent`/`agent-host` 不算——时为 `true`），Step 5 对 `WireableHosts` 的每个宿主仅对 `Detected && !Wired && !ForeignOwner` 默认预勾选，`ForeignOwner` 同时覆盖第三方命令与不以命令形式配置的既有状态栏（宿主内置预设、显式 `null`、`type = "disabled"`、只含用户自己键的表），勾选它强制二次确认 `--replace`；首步提供快捷键直接跳过进入全屏 Config Studio。
- **全屏 Config Studio 方案 A 布局、全量 Schema 与表单还原规范（用户明确决定）**：采纳方案 A（顶部全宽双宽实时预览 + 下方 7 分区左导航 / 右表单）；表单采用稳定双列网格对齐（左固定标签列 + 右选项列内自动续行，终端 `<90` 列统一切为上下 2 行堆叠，绝不混排 1 行与 2 行）；全量字段双行显示「当前语言名称 + 下方 JSONC 属性名」；版面编排模块芯片零内嵌按钮 + 上方单行操作条 + 下方完整模块库并强制全版面单模块唯一性；覆盖 `schemas/config.schema.json` 全量字段（含复用 `RowComposer` 切换编辑 `layout.rows` / `layout.narrow.rows`、`layout.horizontalPadding`、`metrics.*.barFilled`/`barEmpty`、全 18+ 模块 `hideSegments`、数值/色槽输入校验与全局 `customSegments` CRUD）；`--project` 锁定 `customSegments`。
- **SHA-256 乐观锁、强存语义与稀疏校验（用户明确决定 + 代理选择）**：
  - `port.ConfigStore` 新增 `LoadEditable(targetProject bool, cwd string) (port.EditableConfig, error)`（返回单作用域稀疏 `Profile`、`Exists`、`Path`、`RawSHA256`）与 `SaveDraft(targetProject bool, cwd string, base, draft config.Profile, expectedSHA256 string, force bool) (string, error)`，以及哨兵 `port.ErrConfigConflict`。
  - `SaveDraft` 在 `paths.AcquireFileLock` 下校验磁盘当前 SHA-256（不存在视为空串 `""`）：`!force` 且不匹配返回 `port.ErrConfigConflict` 且不改盘；`force=true` 时先将当前磁盘原字节备份至 `.undo.jsonc`，若磁盘 JSONC 合法则解析为 `diskProfile` 并按 `DiffProfile(diskProfile, draft)` 保留注释补丁至与 `draft` 一致，若磁盘语法损坏则在备份损坏原字节后由 `draft` 生成带 `$schema` 头注释的合法 JSONC。
  - `domain/config.ValidateProfile(p, targetProject)` 按稀疏语义放行零值（未配置/继承），严格校验全部非零字段枚举与数值范围、颜色、`warn <= critical`（双设时单层校验 + TUI 保存前校验合并有效阈值）、禁止嵌套 `hostOverrides` 及 `--project` 下禁止任何层级 `customSegments`。同步将 [merge.go](../../../internal/domain/config/merge.go) 与 [profile.go](../../../internal/domain/config/profile.go) 中 `HideSegments` 覆盖条件从 `len > 0` 修正为 `!= nil`，使显式清空 `[]` 生效。
- **渲染会话快照、明细补采与 `inspect`/`-p` 弹窗（用户明确决定 + 代理防污染与明细扩展）**：
  - `domain/hud` 非破坏新增可选字段：`TaskCounts.Items []TaskItem`（`{Text, Done}`）、`AgentCounts.Items []AgentItem`（`{Role, Running}`）及全结构 camelCase JSON tags；`transcript/cursor.go` 增量捕获（上限 32 条）与最近完成工具目标 `LastCompletedTarget`，对旧游标文件完全向后兼容；无明细字段宿主优雅退化为计数摘要。
  - 新增 `port.SessionSnapshotStore`（`<cacheDir>/sessions/`，`0700`/`0600`，内容哈希 5s 去重，保留最新 20 条/清理 >24h）；`RenderRequest.SkipSnapshot` 由 `DoctorService` 固定置 `true` 杜绝 `"SmokeCheck"` 假数据污染。
  - `port.LedgerStore` 新增只读 `Summarize(now time.Time) (todayUSD, weekUSD float64, sessionCount int)`；`port.QuotaSnapshotStore` 新增只读 `ListAll(now time.Time) []port.ScopedQuotaSnapshot`（对 `claude` 与 `provider-anthropic` 去重并携带 `SavedAtUnix`/`Stale`）；`port.InspectUseCase` 定义 `Inspect(ctx, req)` 与 `ListSessions(ctx)`，加载快照并对窄屏跳过的本地探针（`git`/`workspace`/`sysmem`/`transcript`）现场补采，无快照时返回 `FallbackEmpty=true` 降级报告。
- **非破坏扩展 `PreviewRequest` 与动效可访问性（代理选择）**：`port.PreviewRequest` 新增可选 `DraftProfile *config.Profile` 与 `StateOverride *hud.CanonicalState`（维持 `PreviewUseCase.Preview` 单方法契约）；`PreviewService` 内置样例补齐 `Cost.HasWeek`、`MCP`、`Memory` 与草稿 `CustomSegments` 演示值。TUI 动效（160ms `tea.Tick` 微动效、`[a]` 动态负载、`inspect` 1s 轮询）检测到 `NO_COLOR` 非空、`TERM=dumb` 或 `AGENT_HUD_REDUCED_MOTION=1` 自动关闭退化静帧。
- **公开 CLI 契约（扩展 `internal/adapter/inbound/cli`）**：
  - `agent-hud setup`：TTY 启动 5 步向导（正常/取消均退出 `0`）；非 TTY 返回 `2` 并指引使用 `config set`/`wire`。
  - `agent-hud config [--project] [--wizard]`：`--project` 与 `--wizard` 互斥返回 `2`；无子命令时非 TTY 返回 `2`；磁盘已有语法损坏 JSONC 时交互打开返回 `2` 并提示修复或 `config reset`（不静默覆盖损坏文件）；既有 `get/set/unset/undo/reset/schema` 行为与退出码保持不变。
  - `agent-hud inspect [--host <h>] [--session <id>] [--sessions] [--json] [--plain]` 与顶层简写 `agent-hud -p [同参数]`：交互 TTY 且未传 `--json`/`--plain`/`--sessions` 默认启动单键关闭弹窗（退出 `0`）；非 TTY 或指定 `--json`/`--plain`/`--sessions` 直接输出结构化文本/JSON 退出 `0`；非法参数返回 `2`。
- **界面定稿与组件映射契约**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
|---|---|---|---|---|---|
| [assets/final-config-studio-v5/index.html](assets/final-config-studio-v5/index.html)（源 SHA-256: `91e669ac72cdceffafa308cfd756f031731f9d62686e0ffd5677b2e99b4b695e`；产物 SHA-256: `98c7cec7792a88c3d6399f3cb26a3602addf259fb6b1db821d9f0aaef48454df`）<br/>[assets/final-setup-wizard-v5/index.html](assets/final-setup-wizard-v5/index.html)（源 SHA-256: `e05dfe76fd081a3f1f2b238877fb5ab983628871b5acf5bec129fd99b165b1f3`；产物 SHA-256: `f0d142cacb41e766ab5a9bebc3cbe65d81bad7212889bf4717db469aa9b5ae42`）<br/>[assets/final-inspect-popup-v5/index.html](assets/final-inspect-popup-v5/index.html)（源 SHA-256: `16489e246d2f88e0cf37fd9d9cdbe1125175ef829cd76b70737f041c76bb1e0b`；产物 SHA-256: `3ac5b195dcb8d3096af1a2063c92470238ab4f8c4561481d6f258263c259f674`） | 终端 Agent CLI 用户；宽屏（≥120 列）、窄屏（80 列）、矮屏（<32 行）；Config Studio 7 分区 + `--project` 锁定 + 冲突/脏退出弹窗 + 动态负载；Setup 5 步 + 第三方冲突确认；Inspect 多会话 + `0–5` 过滤 + 1s 自动轮询 + 无快照降级 + `--json` 直出 | Charm v2 终端等价演示，完整约定摘要、组件映射表与还原要点见 [assets/final-tui-v5-mapping.md](assets/final-tui-v5-mapping.md) | 采纳方案 A、独立 `setup` 向导、模块芯片零内嵌按钮+单行操作条、单模块全局唯一、双列稳定对齐与双行属性标签；对应下方 ADDED / MODIFIED Requirements | 原型用快捷选项演示代表性预设，保存/宿主检测/会话快照均为内存模拟；生产 TUI 沿同一布局壳提供全量 Schema 表单校验与 Go 真实用例驱动 | 用户对话明确选定方案 A 并最终确认 `v5`（「OK，定稿」）；3 份归档停服后经 `ego-browser` 离线验证通过 |

## ADDED Requirements

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写

`domain/config` 与 `jsonc.Store` SHALL 在文件锁下执行稀疏 `Profile` 语义校验、SHA-256 乐观锁检查、前版 `.undo.jsonc` 备份与基于 `hujson` CST 的最小化差量回写，100% 保留未改动字段及全部注释空白，并支持显式清空 `layout.narrow.hideSegments: []`。

- `ValidateProfile(p config.Profile, targetProject bool) error` 按稀疏语义放行零值（未配置/继承），严格校验所有非零枚举、数值范围（`horizontalPadding 0..20`、`narrow.breakpoint 40..300`、`barWidth 1..40`、`narrowBarWidth 1..20`、`thresholds 0..100` 且双设时 `warn <= critical`、`fxRateCNY > 0`、`timeoutMs 50..5000`、`cacheTTLMs 0..300000`）、颜色合法性、禁止嵌套 `hostOverrides`，并在 `targetProject == true` 时拒绝任何层级的 `customSegments`。
- `DiffProfile(base, draft config.Profile) []PatchOp` 仅对实际变更字段生成最小 `set` 或 `remove` RFC 6901 操作（支持 `$schema`、删除整个 `hostOverrides.<host>` 与 `metrics.modules.<mod>` 容器键），未变更字段及简写 `layout.rows` 不触碰。
- `LoadEditable(targetProject, cwd)` 返回单作用域稀疏 `Profile`、`Exists`、`Path` 与 `RawSHA256`（文件不存在为空串 `""`）。
- `SaveDraft(targetProject, cwd, base, draft, expectedSHA256, force)` 在 `paths.AcquireFileLock` 下重读磁盘计算 SHA-256：若 `!force` 且不匹配（含加载时不存在但保存前已被外部新建），拒绝写入并返回 `port.ErrConfigConflict`；若 `force == true`，先备份当前磁盘字节至 `.undo.jsonc`，磁盘 JSONC 合法时按 `DiffProfile(diskProfile, draft)` 保留注释补丁至与 `draft` 一致，磁盘语法损坏时在备份损坏原文后由 `draft` 生成带 `$schema` 头注释的合法 JSONC；全部写入均以 `0600` 原子替换完成并返回新 SHA-256。
- 差量补丁中的每个 `remove` 操作沿用 `config unset` 的注释规则（设置带走的注释随之而去，被清空且不含注释的父对象随设置一起移除）。「本次保存是否只有删除」SHALL 逐个操作判定，而不以指针数量与操作数量相比较：只有删除的保存 SHALL 对真正移除的指针（设置本身与随之清空的父对象，顶层叶子亦不例外）运行「文档含义不变」检查；混合了修改的保存 SHALL 正常写入编辑，不得因被清空的父对象被误判为纯删除而遭到拒绝。

#### Scenario: 乐观锁拦截外部并发编辑、强存保留注释且单步 undo 可逐字节恢复

- **GIVEN** 包含中文头注释、行内注释、空行与简写 `layout.rows` 的 `config.jsonc`，经 `LoadEditable` 获得摘要 `sha1`
- **WHEN** 外部进程修改磁盘文件使其摘要变为 `sha2`，随后先以 `expectedSHA256=sha1, force=false` 调用 `SaveDraft`，再以 `force=true` 保存对 `metrics.modules.quota.barStyle="blocks"` 的修改，最后执行 `Undo`（另测外部写入损坏 JSONC 后 `force=true` 的恢复分支）
- **THEN** `force=false` 返回 `port.ErrConfigConflict` 且磁盘逐字节未变；`force=true` 成功落盘、原中文头/行内注释与空行 100% 保留、`config.undo.jsonc` 逐字节等于 `sha2` 版本，执行 `Undo` 精准还原至 `sha2`；外部写入损坏 JSONC 时 `force=true` 备份损坏原文并落盘合法 JSONC

#### Scenario: 同一次保存混合「修改 + 删除」不误报也不跳过语义校验

- **GIVEN** `config.jsonc` 含带行内注释的顶层 `"locale": "en", // lang`，以及只含 `"horizontalPadding": 2` 一个成员的 `"layout"` 对象；Studio 草稿把 `locale` 改为 `"ja"` 并把 `layout.horizontalPadding` 从 `2` 减到 `0`。另有两份只做删除的草稿：一份移除 `"layout": { // keep … }` 里的 `horizontalPadding`（对象保留注释），一份移除顶层叶子 `"hudLocale"`
- **WHEN** 先以 `expectedSHA256` 为加载摘要、`force=false` 保存混合草稿，再分别保存两份纯删除草稿
- **THEN** 混合保存成功并写入 `locale` 的编辑，被清空且不含注释的 `layout` 对象随 `horizontalPadding` 一起移除（文件成为 `{"locale": "ja", // lang}`），返回的摘要是新文件的 SHA-256，`config.undo.jsonc` 逐字节等于保存前的文件；两份纯删除保存都通过「文档含义不变」检查——该检查对真正移除的指针运行，顶层 `hudLocale` 这样的叶子也纳入其中——移除后文档对其余每个设置的含义与移除前一致（含注释的 `layout` 对象保留为空对象），且文件可被重新加载

#### Scenario: 稀疏校验、工作区禁写 customSegments、删除整块宿主覆写与显式清空 hideSegments

- **GIVEN** 稀疏 `Profile`（未配置数值保持零值）、工作区草稿尝试添加 `customSegments.pwn`、全局草稿删除已有 `hostOverrides.codex` 且将 `layout.narrow.hideSegments` 显式设为非 nil 空切片 `[]string{}`
- **WHEN** 分别调用 `ValidateProfile`、`SaveDraft` 及 `LoadEffective`
- **THEN** 合法稀疏配置校验通过；工作区写入返回安全策略错误且不改动 `.agent-hud.jsonc`；全局保存仅移除 `/hostOverrides/codex` 保留其余注释与字段，且 `LoadEffective` 重载后 `Layout.Narrow.HideSegments` 保持为空切片而不被 `full` 预设默认隐藏项覆盖

### Requirement: 首次运行分步引导向导（`agent-hud setup` / `config --wizard`）

`agent-hud setup`（及等价别名 `agent-hud config --wizard`）SHALL 在交互 TTY 运行 5 步嵌入 `Huh v2` 的实时预览向导，并在末步按本机真实检测态对 `WireableHosts` 提供可选宿主安全 `wire` 绑定。

- 5 步依次为：① 语言与 HUD 短标签（`locale`/`hudLocale`，切换后整套向导文案与预览即时五语重译）；② 布局预设（`full`/`compact`/`minimal`/`zen`）；③ 指标数值与柱状图（`metrics.default.{valueFormat,barStyle}`）；④ 图标与离线币种（`theme.icons`/`cost.currency`）；⑤ 可选宿主绑定（调用 `DoctorUseCase` 检测 `WireableHosts` 全部宿主的 `Detected`/`Wired`/`ForeignOwner`，仅默认预勾选 `Detected && !Wired && !ForeignOwner` 的宿主，支持跳过仅保存 `config.jsonc`）。
- `Detected` 只接受宿主自身的程序名（如 `grok`、`cursor-agent`）、其设置文件或设置目录；泛称 `agent` / `agent-host` 不得使 Grok Build 或 Cursor CLI 被检测到，因而也不得被预勾选。
- 勾选了 `ForeignOwner == true` 的宿主时，提交前 MUST 弹出显式二次确认框。凡宿主以 `statusLine` / `status_line` 一类键承载状态栏，`ForeignOwner` SHALL 覆盖一切 agent-hud 未托管的既有状态栏：第三方命令，以及不以命令形式配置的值——宿主内置预设（`{"type": "preset", …}`）、显式 `null`、`type = "disabled"`、只含用户自己键的表。确认框的备份提示 SHALL 给出备份目录，并对每个受影响宿主给出「`<host>: <settingsPath>`」（来自诊断报告的设置文件路径），不得拼出一个它无从得知的备份文件名；拒绝绝不传 `Replace: true`，确认后仅对这些宿主传 `Replace: true`。
- 交互 TTY 首次运行 `agent-hud config`（非 `--project`）且全局 `config.jsonc` 不存在时自动进入引导向导（首步提供快捷键直接跳过进全屏 Config Studio）；非 TTY 运行 `setup`/`config --wizard` 或同时传 `--project --wizard` 均返回退出码 `2` 且不修改磁盘。

#### Scenario: 仅预选已检测无冲突宿主并强制二次确认第三方 statusLine

- **GIVEN** 隔离环境下尚无 `config.jsonc`，存在未绑定的 `~/.claude/settings.json`（`Detected=true, Wired=false`）与含第三方 `statusLine` 的 `~/.gemini/antigravity-cli/settings.json`（`Detected=true, ForeignOwner=true`），`pi` 与 `codex` 未安装（`Detected=false`）
- **WHEN** 驱动 `WizardModel` 在 Step 1 切 `zh-CN`、`hudLocale="inherit"`，完成 Step 2–4，在 Step 5 检查默认勾选集并手动勾选 `agy` 提交，分别测试“拒绝替换 `agy`”与“确认备份替换 `agy`”两个分支
- **THEN** Step 1 切 `zh-CN` 后全部步骤文案与顶部预览立即转为中文；Step 5 初始仅默认勾选 `claude`（未预选未安装的 `pi`/`codex` 与冲突的 `agy`）；勾选 `agy` 提交触发二次确认，拒绝分支仅绑定 `claude` 且 `agy` 第三方配置逐字节不变，确认分支调用 `Replace: true` 生成备份；落盘 `config.jsonc` 含 `$schema` 与全部所选项

#### Scenario: 非命令形式状态栏不预选且强制二次确认

- **GIVEN** 隔离环境下 `~/.qwen/settings.json` 持有不以命令形式配置的状态栏（如 `ui.statusLine` 为 `{"type": "preset", "items": ["model-with-reasoning"]}`；显式 `null` 与 Grok Build 的 `type = "disabled"` 同理），机器上未安装任何宿主 CLI，向导经真实 `DoctorUseCase` 取得诊断
- **WHEN** 打开 Step 5 查看默认勾选集与 `qwen` 的状态标签，再手动勾选 `qwen` 提交，分别测试「拒绝」「确认」两个分支，并在确认分支之后对同一设置文件执行 `unwire`
- **THEN** 诊断把 `qwen` 报告为 `Detected=true, Wired=false, ForeignOwner=true` 且 `Command` 为空；Step 5 不预选 `qwen`，其状态标签说明该宿主持有 agent-hud 未托管的 `statusLine`、需二次确认备份替换，而不是单纯的「已检测到」；勾选提交后弹出二次确认框，确认之前没有任何 `wire` 调用；拒绝分支不绑定 `qwen`、设置文件逐字节不变；确认分支仅以 `Replace: true` 绑定 `qwen`，设置文件先被备份，随后 `unwire` 报告已恢复备份且该预设逐字节还原

#### Scenario: 二次确认框的备份提示列出备份目录与设置文件而非文件名

- **GIVEN** 向导以 `BackupDir` 为 agent-hud 数据目录下的 `backups`，诊断报告中 `agy` 与 `qwen` 各带自己的 `SettingsPath`，两者都被勾选且 `ForeignOwner=true`
- **WHEN** 提交 Step 5 打开二次确认框并查看「备份路径」一行
- **THEN** 该行对每个受影响宿主给出备份目录与「`<host>: <settingsPath>`」（如 `agy: ~/.gemini/antigravity-cli/settings.json`、`qwen: ~/.qwen/settings.json`），不出现任何拼出的备份文件名；`BackupDir` 为空时目录回退为 `~/.local/share/agent-hud/backups`，诊断未给出设置路径的宿主只列出目录

#### Scenario: 仅凭泛称程序名不得判定宿主已安装

- **GIVEN** 隔离环境下 `HOME` 不含任何宿主设置文件，`PATH` 上只有 `cursor-agent` 以及一个指向它的 `agent` 符号链接；另两种布局分别只放一个名为 `agent` 或 `agent-host` 的可执行文件
- **WHEN** 对三种布局分别经真实 `DoctorUseCase` 诊断，并在第一种布局下打开向导 Step 5 接受默认勾选提交
- **THEN** 名为 `agent` 的程序不使 `grok` 被检测到，名为 `agent-host` 的程序不使 `cursor` 被检测到（设置文件与设置目录仍照常作为证据）；第一种布局下 `cursor` 凭自身的程序名 `cursor-agent` 被检测到而 `grok` 不被检测到，默认勾选集恰为 `cursor`，提交后只绑定 `cursor` 且不会为未安装的 Grok Build 创建 `~/.grok/config.toml`

#### Scenario: 首次无 config.jsonc 自动引导与非 TTY/互斥参数拦截

- **GIVEN** 全局目录不存在 `config.jsonc`
- **WHEN** 分别在 TTY 模式执行 `agent-hud config`、在非 TTY 模式执行 `agent-hud setup` / `agent-hud config` / `agent-hud config --wizard`、以及执行 `agent-hud config --project --wizard`
- **THEN** TTY 下自动进入引导向导并支持直切全屏 Config Studio；其余非 TTY 或互斥参数调用均不写盘、向 `stderr` 输出清晰提示并返回退出码 `2`

### Requirement: 引导文案覆盖非命令形式的既有状态栏

凡因「既有状态栏不归 agent-hud 托管」而拒绝或要求确认的用户可见文案——`wire` 不带 `--replace` 时的冲突提示（`wire.conflict`）、向导 Step 5 的宿主状态标签（`wizard.host.foreign`）与二次确认框的标题、正文、接受与拒绝选项（`wizard.foreign_confirm.*`）——SHALL 把触发条件表述为 agent-hud 未托管的 `statusLine`/`status_line_provider`，并明示其三种形态：第三方命令、宿主内置预设、显式关闭；不得只说「第三方」，也不得把确认框的接受/拒绝选项限定为「第三方宿主」。五份内嵌词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）SHALL 对这些键逐一给出非空译文并保持键集合一致；`wire.conflict` 仍 SHALL 保留 `{{.Host}}` 占位符与 `--replace` 的指引。

#### Scenario: 冲突提示、状态标签与确认框在五语下都点明三种形态

- **GIVEN** 宿主设置文件中的状态栏分别是不以命令形式配置的宿主内置预设、显式 `null` 与 `type = "disabled"`，以及一条第三方命令；界面语言依次为 `en`、`zh-CN`、`zh-TW`、`ja`、`ko`
- **WHEN** 不带 `--replace` 执行 `agent-hud wire --host <该宿主>` 使其以退出码 `3` 拒绝；打开向导 Step 5 查看该宿主的状态标签；勾选该宿主提交并查看二次确认框的标题、正文与 `[Y]`/`[N]` 两个选项
- **THEN** 五种语言下，冲突提示都说该宿主已有 agent-hud 未托管的 `statusLine`（第三方命令、预设或显式关闭）并指引附加 `--replace`；状态标签都说明这是 agent-hud 未托管的状态栏且需要确认，而不是「检测到第三方」；确认框的标题、正文、接受与拒绝选项都以「既有状态栏」立论，正文点明第三方命令、预设、显式关闭三种形态并说明替换前自动备份、可经 `agent-hud unwire` 还原；这些键在五份词典中都存在且非空

### Requirement: 全屏图形化 TUI 配置工作室（`agent-hud config`）

`agent-hud config [--project]` SHALL 在交互 TTY 启动采纳定稿 `v5` 方案 A 的全屏 Bubble Tea v2 配置工作室，覆盖全量 Schema 7 分区、双宽/`SupportedHosts` 全部宿主/`UiTree` 实时预览、五语即时切换、双列稳定对齐与双行属性标签、单模块全局唯一编排、可降级微动效及冲突/脏退出保护。

- **顶部实时预览区**：调用 `PreviewUseCase` 零写盘渲染内存草稿，呈现 Wide 120 列与 Narrow 80 列真实 ANSI 行；支持 `[h]` 循环切换 `SupportedHosts` 全部宿主、`[f]` 切 `ANSI`/`UiTree JSON`、`[a]` 启停动态负载跨越阈值演示，终端高度 `<32` 行自动折为单页签（`Wide 120 | Narrow 80 | UiTree`）。
- **表单对齐与五语双行呈现**：7 分区表单统一采用固定左标签列 + 右选项列（超长选项在右列内直接换行接续，终端 `<90` 列统一切为上下 2 行堆叠，不混排 1 行与 2 行）；每个可配置字段均显示当前语言名称与选项值并在下方标注 JSONC 属性路径；切换 `locale` 时全部 7 分区、18 模块名、10 色槽名、弹窗与快捷键栏即时重译。
- **版面编排洁净与单模块全局唯一**：行内模块芯片不放任何内嵌按钮，上方渲染单行醒目操作条（对选中模块执行 `←/→` 调序、`r` 切左右对齐、`x/Del` 移回模块库，及整行增删/上下移，并支持在 `layout.rows` 与 `layout.narrow.rows` 间切换编排）；下方「完整可用模块库」列出 18 内置模块与已定义 `custom:*`，**每个模块在当前编排矩阵中全局最多出现一次**，已放置模块在模块库禁用锁定，移出后立即解锁可加回任意行。
- **全量 Schema 与安全/保存守卫**：支持 `horizontalPadding`、全 18+ `narrow.hideSegments`、单模块 `metrics.modules.{context,quota,cache,memory}` 覆写与一键恢复继承、`barFilled`/`barEmpty`、10 色槽实时校验、`thresholds`（强制 `warn <= critical`）与 `cost`、`hostOverrides.<host>` 层切换与清除、以及全局 `customSegments` CRUD；`--project` 模式锁定分区 7 并展示 `ADR-0003` 提示。`Ctrl+S` 保存（冲突弹三选一框）、`Ctrl+Z` 调用 `Undo` 重载、有未保存变更按 `q` 弹保存/放弃/继续框；磁盘 `config.jsonc` 已有语法损坏时启动返回 `2` 并提示修复或 `config reset`。
- **动效可访问性降级**：检测到 `NO_COLOR` 非空、`TERM=dumb` 或 `AGENT_HUD_REDUCED_MOTION=1` 自动关闭旋转帧与动态负载动画，退化静帧。

#### Scenario: 实时零写盘预览、五语双行切换、单模块全局唯一编排与单模块指标覆写

- **GIVEN** 启动 `StudioModel`（加载默认 `full` 配置）
- **WHEN** ① 在分区 1 切 `locale="ja"`；② 在分区 2 核对行内模块芯片不含操作按钮，通过上方操作条将 `Row 1` 的 `context` 按 `x` 移回模块库，尝试从模块库重复添加仍在 `Row 1` 的 `git`，再将 `context` 重新加回 `Row 2`，并切换编辑 `layout.narrow.rows`；③ 在分区 3 为单模块 `quota` 设 `barStyle="blocks"` 而全局保持 `bar`
- **THEN** ① 导航与全 7 分区文案立即切换日文且各字段保留下方属性路径；② `git` 因已放置处于禁用锁定态无法重复添加，`context` 移出后立即解锁并成功加入 `Row 2` 且全矩阵无重复模块 ID；③ 顶部预览未改磁盘即同时展示 `context` 水平条与 `quota` 阶梯柱（`▰▱`）

#### Scenario: --project 安全锁定、冲突弹窗、脏退出确认、损坏配置拒开与动效降级

- **GIVEN** ① `project=true` 模式启动 `StudioModel`；② 全局模式外部改盘后按 `Ctrl+S`；③ 有脏变更按 `q`；④ 损坏 JSONC 磁盘文件运行交互 `config`；⑤ `AGENT_HUD_REDUCED_MOTION=1` 启动 `StudioModel`
- **THEN** ① 分区 7 展示 `ADR-0003` 安全锁定横幅并禁止增删改；② `Ctrl+S` 捕获 `ErrConfigConflict` 弹出三选一冲突框，重加载后恢复最新磁盘状态；③ `q` 弹出未保存确认框不直接丢失修改；④ 损坏配置返回退出码 `2` 且不覆盖磁盘；⑤ 动效标志关闭、tick 不驱动动画帧变化

### Requirement: 渲染会话快照持久化与溢出详情检查弹窗（`agent-hud inspect` / `-p`）

`RenderService` SHALL 在非冒烟渲染后按 `<host>:<sessionID>` 变更去重原子持久化轻量 `SessionSnapshot`，`agent-hud inspect`（及顶层简写 `agent-hud -p`）SHALL 提供单键退出的溢出详情检查弹窗（含 1s 自动轮询与窄屏隐藏探针补采）及非 TTY/`--json` 直出。

- **快照持久化与防污染**：`SessionSnapshotStore` 将 `SessionSnapshot` 原子写入 `<cacheDir>/sessions/<sanitized-key>.json`（`0700`/`0600`，与 `buckets/` 隔离）；按内容哈希去重（内容未变且 `<5s` 跳过写盘），仅保留最新 20 个会话并清理 `>24h` 过期文件；`DoctorService` 冒烟渲染固定设 `RenderRequest.SkipSnapshot = true`，杜绝 `"SmokeCheck"` 污染；任何快照写盘失败静默忽略，不阻塞 `render` 且退出码恒为 `0`。
- **明细补采与空降级**：`domain/hud` 与 `transcript/cursor.go` 非破坏捕获逐条任务文本（`TaskCounts.Items`）、逐代理状态（`AgentCounts.Items`）与最近完成工具目标（上限 32 条，旧游标缓存兼容）；`InspectService.Inspect` 按最新或 `--session`/`--host` 加载快照，并对窄屏跳过的 `git`/`workspace`/`sysmem`/`transcript` 实时补采，聚合 `LedgerStore.Summarize` 与 `QuotaSnapshotStore.ListAll`（对 `claude`/`provider-anthropic` 去重并附 `Stale` 标记）；无快照时降级返回当前工作区探针与本地缓存（`FallbackEmpty=true`）。
- **交互弹窗与脚本直出**：交互 TTY 下 `agent-hud inspect` / `-p` 启动 `InspectModel`（`q`/`Esc`/`Enter` 单键关闭、`0–5` 分区筛选、`←/→` 切最近会话、`j/k` 滚动、`p` 启停 1s 自动轮询、`r` 立即刷新，明确标示快照年龄与 4 宿主原生下推机制）；非 TTY 或指定 `--json`/`--plain`/`--sessions` 直接输出并退出 `0`，非法参数退出 `2`。

#### Scenario: 快照去重落盘、doctor 零污染、明细补采与空缓存降级

- **GIVEN** 隔离缓存目录，先以 `preset="full"` 窄屏 `width=80`（隐藏 `environment`/`session`）加含 `TodoWrite`/子代理/工具记录的 transcript 执行 `claude` 渲染，紧接执行 `agent-hud doctor --host all`
- **WHEN** 执行 `agent-hud inspect --json`（并在全新空缓存目录执行 `agent-hud inspect --json` 与 `agent-hud -p --plain`）
- **THEN** ① 有快照时 `inspect --json` 返回 `claude` 真实会话（含补采的隐藏环境/Git、逐条任务文本与完成工具目标）而非 `doctor` 的 `"SmokeCheck"`；② 空缓存目录执行均退出 `0`、`FallbackEmpty == true` 并包含当前目录实时 Git/工作区状态与去重后的配额/费用缓存（带 `stale` 标记）

#### Scenario: 交互检查弹窗支持单键过滤、多会话切换、1s 轮询控制与单键关闭

- **GIVEN** 缓存存在 `claude` 与 `codex` 两份会话快照
- **WHEN** 驱动 `InspectModel` 依次发送按键 `2`（仅工具）、`→`（切至 `codex`）、`p`（暂停 1s 轮询）、`r`（手动刷新）、`q`（及独立用例测试 `Esc`、`Enter`）
- **THEN** 按 `2` 仅渲染工具分区、按 `→` 切至 `codex` 并更新快照年龄、按 `p` 暂停自动轮询心跳、按 `q`/`Esc`/`Enter` 均立即返回 `tea.Quit`

## MODIFIED Requirements

### Requirement: 统一 CLI 渲染、预览、绑定与诊断（扩展自 `#3` 同名 Requirement，新增内存草稿预览、`setup`、交互 `config` 与 `inspect`/`-p`）

`PreviewUseCase.Preview` SHALL 在保持既有磁盘加载与 CLI 参数覆盖不变的前提下，支持通过 `PreviewRequest.DraftProfile` 零写盘预览内存草稿与 `StateOverride` 动态负载预览，并补齐内置样例中的 `Cost.HasWeek`、`MCP`、`Memory` 与草稿 `CustomSegments` 演示值；`cli.Runner`、`skills/hud/SKILL.md` 与 `README.md` SHALL 在保留全部既有子命令与退出码不变的前提下新增 `setup`、交互 `config` 与 `inspect`/`-p` 分发与使用说明。

#### Scenario: 内存草稿实时预览覆盖全部 18+ 模块且磁盘零修改

- **GIVEN** 磁盘 `config.jsonc` 为默认 `full` 预设，内存中构造启用 `memory`、`mcp`、`custom:k8s` 与 `cost.showWeekly=true` 的草稿 `DraftProfile`
- **WHEN** 调用 `PreviewService.Preview` 传入 `DraftProfile`（分别指定 `width=120`、`width=80` 及 `host="codex", format="uitree"`）
- **THEN** 预览输出立即包含 `memory`、`mcp`、`custom:k8s` 与 `Week` 费用，`codex uitree` 为合法 JSON，且磁盘 `config.jsonc` 逐字节未改

### Requirement: 五语运行时国际化与六边形架构依赖门禁（扩展自 `#1`「五语运行时国际化、标签解耦与东亚字宽对齐」与「六边形架构依赖方向与领域层零 IO 门禁」）

5 份内嵌语言词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）SHALL 补齐全部 TUI 7 分区、18 模块名、10 色槽名、5 步向导与检查弹窗词条且保持键集合完全一致无空值；`internal/arch_test.go` SHALL 额外阻断 `domain`/`port`/`app` 对 `charm.land/` 的任何依赖，并保证 6 平台 `CGO_ENABLED=0` 静态构建通过。

#### Scenario: 五语词条零缺键、AST 架构守卫阻断 TUI 渗透与 6 平台纯静态构建

- **GIVEN** 嵌入的 5 份语言词典与扩展后的全部业务包
- **WHEN** 运行五语词条键集合一致性测试、`internal/arch_test.go` 与 `CGO_ENABLED=0` 6 平台交叉编译检查
- **THEN** 5 份语言文件键集合完全一致且无空值；`internal/arch_test.go` 验证 `domain`/`port`/`app` 对 `charm.land/` 及 `adapter` 导入为 `0`；`darwin/linux/windows` × `arm64/amd64` 全部无错编译
