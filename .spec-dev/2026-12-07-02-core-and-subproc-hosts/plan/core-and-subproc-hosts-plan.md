# agent-hud 核心引擎与 Claude/Agy 原生插件（core-and-subproc-hosts）实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：按 DDD 六边形架构构建零外部运行时依赖的 Go 单二进制 `agent-hud` 渲染定制内核（支持 18 模块二维编排、正交数值/柱状图、`config.jsonc` 无损注释回写、五语 i18n），并通过原生插件与 GitHub 安装兜底打通 Claude Code 与 Antigravity CLI (`agy`) 双端。

**Spec**：`.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md`

**非目标与全局约束**：
- **非目标**：不实现 Pi 进程内扩展与本地 Socket 伴生守护进程（路线图 `#2`）；不实现 Codex CLI MCP 服务与 `UiTree` 发射器（路线图 `#3`）；不实现全屏引导向导、图形化实时预览 TUI 配置器与溢出弹窗（路线图 `#4`）。
- **硬约束**：Go `1.27+`（`module github.com/maverick/agent-hud`，`CGO_ENABLED=0` 静态单二进制）；六边形单向依赖 `cmd/agent-hud -> internal/adapter -> internal/app -> internal/port -> internal/domain`，`internal/domain/...` 零 IO / 零 `os/exec` / 零 `net`，除 `cmd/` 外禁止 `init()` 隐式装配；`agent-hud render` 热缓存耗时 `< 30ms`、`stdin` 首字节超时 `250ms`、Git 单命令硬超时 `200ms`（缓存 TTL `2s` + `.git/HEAD` & `.git/index` `stat` 校验，`--no-optional-locks -c core.fsmonitor=false -c protocol.allow=never`）、账本写节流 `30s`、缓存/数据目录权限 `0700` / 文件 `0600`，`render` 在任何错误下退出码恒为 `0` 且零网络请求、不读宿主私有 SQLite/Protobuf；工作区 `.agent-hud.jsonc` 严禁声明或覆盖 `customSegments` 可执行命令。

**架构与关键取舍**：
- 采用 `cmd/agent-hud` 手工构造函数组合根 + `internal/{domain,port,app,adapter}` 六边形分层（见 Spec「方案设计 1」与 `ADR-0001`）。
- 排版采用 `CanonicalState -> LayoutIR -> TargetEmitter` 两阶段解耦（`ADR-0002`），使二维左右编排、正交 `MetricDisplaySpec` 与东亚字宽计算全部沉淀在纯内存 `internal/domain/layout`，`AnsiEmitter` 仅负责 SGR/OSC-8 着色与控制序列白名单消毒。
- 配置存储采用 `tailscale/hujson` CST 原地编辑保留手写注释与 `.undo` 单步回滚（`ADR-0003`）；宿主 `settings.json` 直接绑定平台标准数据目录下的原生二进制路径以避免每次 300ms 刷新的脚本套壳开销。

**界面定稿**：`.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/assets/final-hud-v1/index.html`（产物 SHA-256: `ce1828902cdf96778fc59404827e90f0c8e21921e18cb99259cf9d7bbd9e97b7`；源屏 `final-hud-v1.html` SHA-256: `982a10ad01cc841875fb48bc78a78aefafd4af8718c721e1c2079ffadaae2442`），界面约定摘要、组件映射表与还原要点位于 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/assets/final-hud-v1-mapping.md`。

**测试命令**：

- 单个测试：`go test -v ./<pkg> -run '^Test<Name>$'`
- 快检：`go vet ./...`
- 受影响范围：本计划新增或修改的测试文件所在包，加上直接导入被改源包的下游包（`go test ./<changed_pkg> ./<direct_importer_pkg>`）
- 全量：`CGO_ENABLED=0 go test -race ./...`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 打通双宿主最薄渲染闭环与六边形 AST 门禁 | — | — | `hud.CanonicalState`, `layout.LayoutIR`, `port.HostNormalizer`, `port.TargetEmitter`, `port.RenderUseCase`, `cli.Run(ctx, args, stdin, stdout, stderr, env) int` |
| T02 实现正交数值柱状图、二维左右编排与四档预设 | T01 | `hud.CanonicalState`, `layout.LayoutIR`, `port.TargetEmitter`, `cli.Run` | `config.MetricDisplaySpec`, `config.RowSpec`, `config.PresetProfile(name) Profile`, `layout.FormatMetric(...)`, `layout.NewBuilder(translator).Build(state, profile, width) LayoutIR`, `port.PreviewUseCase` |
| T03 实现五语国际化、外部语言包回退与标签解耦 | T02 | `layout.NewBuilder`, `config.Profile`, `port.PreviewUseCase` | `port.Translator`, `i18n.NewEmbedTranslator(customDir string) (*EmbedTranslator, error)` |
| T04 实现 JSONC 注释保留回写、Undo 与工作区命令拦截 | T01 | `config.Profile`, `cli.Run` | `port.ConfigStore`, `port.ConfigUseCase`, `config.MergeWorkspaceOverlay(global, project Profile) (Profile, []SecurityWarning)` |
| T05 实现只读安全 Git 采集器与原子文件缓存 | T01 | `hud.CanonicalState`, `port.Collector` | `port.CacheStore`, `cache.NewFileCache(dir string) *FileCache`, `git.NewCollector(cache port.CacheStore, timeout time.Duration) *Collector` |
| T06 实现字节偏移增量 Transcript 游标与跨会话账本 | T05 | `port.CacheStore`, `hud.CanonicalState` | `transcript.NewCollector(cache port.CacheStore) *Collector`, `cache.NewCostLedger(dir string) *CostLedger`, `cache.NewQuotaSnapshotStore(dir string) *QuotaSnapshotStore`, `custom.NewCollector(cache port.CacheStore) *Collector` |
| T07 装配 18 模块前置惰性裁剪管线与 Doctor 诊断 | T03, T04, T06 | `layout.NewBuilder`, `port.Translator`, `port.ConfigStore`, `git.Collector`, `transcript.Collector`, `cache.CostLedger` | `app.NewRenderService(...) *RenderService`, `port.DoctorUseCase`, `app.NewDoctorService(...) *DoctorService` |
| T08 实现宿主安全绑定恢复、双端插件清单与校验引导 | T07 | `cli.Run`, `app.DoctorService` | `port.HostSettingsStore`, `port.WireUseCase`, `settings.NewJSONSettingsStore() *JSONSettingsStore`, `.claude-plugin/plugin.json`, `.antigravity-plugin/plugin.json`, `scripts/ensure-binary.sh` |

### 任务 1：打通双宿主最薄渲染闭环与六边形 AST 门禁

**交付与验证**：完成 Go 模块初始化与六边形四层骨架，`agent-hud render --host <claude|agy>` 可从 `stdin` 消费 Claude / Agy 载荷、归一化相反配额与列宽、输出经终端白名单消毒的 ANSI 首行并在损坏输入下恒返回退出码 `0`；同时 AST 架构测试门禁自动拦截任何跨层反向导入或 `init()`。覆盖 Requirement「六边形架构依赖方向与领域层零 IO 门禁」（Scenario：AST 架构边界测试拦截领域层非法依赖）、Requirement「双宿主状态归一化渲染」（Scenario：归一化 Claude 与 Agy 相反的配额与列宽契约）、Requirement「渲染热路径零非零退出与终端输出消毒」（Scenario：剥离不可信字段中的恶意终端逃逸序列）。

**文件**：

- 创建：`go.mod`
- 创建：`.gitignore`
- 创建：`internal/domain/hud/state.go`
- 创建：`internal/domain/config/profile.go`
- 创建：`internal/domain/layout/ir.go`
- 创建：`internal/port/inbound.go`
- 创建：`internal/port/outbound.go`
- 创建：`internal/app/render_service.go`
- 创建：`internal/adapter/outbound/host/claude/normalizer.go`
- 创建：`internal/adapter/outbound/host/agy/normalizer.go`
- 创建：`internal/adapter/outbound/emitter/ansi/sanitizer.go`
- 创建：`internal/adapter/outbound/emitter/ansi/emitter.go`
- 创建：`internal/adapter/inbound/cli/root.go`
- 创建：`cmd/agent-hud/main.go`
- 测试：`internal/arch_test.go`
- 测试：`internal/app/render_service_test.go`
- 测试：`internal/adapter/inbound/cli/render_cli_test.go`

**接口**：

- 消费：无（首任务）
- 产出：
  - `hud.CanonicalState`（含 `HostID string`, `WidthBudget int`, `Status hud.AgentStatus`, `Model hud.ModelInfo`, `Context hud.MetricRatio`, `Workspace hud.WorkspaceInfo`, `Quotas []hud.QuotaBucket`, `Git *hud.GitInfo`, `Tokens *hud.TokenStats`, `Cost *hud.CostInfo`, `DurationSec int64`, `Tools []hud.ToolChip`, `Agents *hud.AgentCounts`, `Tasks *hud.TaskCounts`, `MCP *hud.MCPInfo`, `Env *hud.EnvInfo`, `Memory *hud.MetricRatio`, `Session *hud.SessionMeta`, `Custom map[string]string`）
  - `layout.LayoutIR`（`Rows []layout.RowNode`, `Notice string`）
  - `port.HostNormalizer`：`ID() string`; `DetectWidth(rawStdin []byte, env map[string]string, horizPadding int) int`; `Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error)`
  - `port.TargetEmitter`：`Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error)`
  - `port.RenderUseCase`：`Render(ctx context.Context, req port.RenderRequest) ([]byte, error)`
  - `cli.Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, env map[string]string) int`

- [x] **步骤 1：写失败测试**（测试名对应 Scenario）

  1. 在 `internal/arch_test.go` 编写 `TestASTArchitectureBoundaries`：用 `go/parser` 扫描 `internal/...` 全部 `.go` 文件，断言 `internal/domain/...` 未导入 `internal/adapter`、`internal/app`、`os/exec`、`net`、`net/http`、`os` 文件写接口，断言 `internal/app/...` 未导入 `internal/adapter/...`，且 `internal/...` 无 `func init()`。
  2. 在 `internal/adapter/inbound/cli/render_cli_test.go` 编写 `TestNormalizeClaudeAndAgyOppositeQuotaAndWidth`：分别喂入 Claude JSON（`rate_limits.five_hour.used_percentage: 75`, `env["COLUMNS"]="104"`）与 Agy JSON（`quota.gemini-5h.remaining_fraction: 0.25`, `terminal_width: 100`），断言 `cli.Run(..., []string{"render", "--host", ...}, ...)` 均返回退出码 `0`、输出均包含 `75%` 与警告黄 SGR `\x1b[93m`（或对应 256/Truecolor 序列），且剥离 ANSI 后每行可见长度 `<= 100`。
  3. 在同文件编写 `TestSanitizeUntrustedTerminalEscapeSequences`：喂入含分支名/标题 `feat\x1b[2J\x1b]52;c;YWJj\x07\u202e-branch` 及截断非法 JSON `{"model":` 的用例，断言输出不含 `\x1b[2J`、`\x1b]52;`、`\u202e` 且退出码恒为 `0`。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal ./internal/adapter/inbound/cli -run '^(TestASTArchitectureBoundaries|TestNormalizeClaudeAndAgyOppositeQuotaAndWidth|TestSanitizeUntrustedTerminalEscapeSequences)$'`
  预期：最小编译桩就位后测试运行至目标断言失败（`cli.Run` 返回空输出或未归一化 `remaining_fraction`，消毒测试未剥离 `\x1b]52;`）。

- [x] **步骤 3：最小实现**

  1. 初始化 `go.mod`（`module github.com/maverick/agent-hud`, `go 1.27`）并引入 `github.com/rivo/uniseg`。
  2. 实现 `internal/domain/{hud,config,layout}` 核心值对象；实现 `claude.Normalizer`（`COLUMNS - 4 - 2*padding`，缺省 `120`；`used_percentage` 直映射）与 `agy.Normalizer`（`terminal_width` 优先，`100 * (1 - remaining_fraction)` 转已用百分比）。
  3. 实现 `ansi.SanitizeText`（剥离 7-bit/8-bit CSI/OSC/DCS/APC 控制序列与 Unicode BiDi 覆盖字符 `\u202a-\u202e`、`\u2066-\u2069`，仅允许 `AnsiEmitter` 自身生成的 SGR 与 `file:`/`https:` OSC-8 序列）。
  4. 实现 `cli.Run`（`250ms` `stdin` 首字节读取超时、顶层 `recover` 兜底恒返回 `0`）与 `cmd/agent-hud/main.go` 显式构造函数装配。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal ./internal/adapter/inbound/cli -run '^(TestASTArchitectureBoundaries|TestNormalizeClaudeAndAgyOppositeQuotaAndWidth|TestSanitizeUntrustedTerminalEscapeSequences)$' && go vet ./...`
  预期：全部测试 PASS，`go vet` 零告警。

- [x] **步骤 5：提交**

  `git commit -m "feat(T01): establish hexagonal core and claude/agy render loop"`

红转绿记录：
- `TestASTArchitectureBoundaries` | 架构门禁基线扫描通过 | `feat(T01): establish hexagonal core and claude/agy render loop`
- `TestNormalizeClaudeAndAgyOppositeQuotaAndWidth` | 红：`cli.Run` 桩返回 exit code `1` 且未归一化配额/列宽 | `feat(T01): establish hexagonal core and claude/agy render loop`
- `TestSanitizeUntrustedTerminalEscapeSequences` | 红：`cli.Run` 桩返回 exit code `1` 且未消毒逃逸序列 | `feat(T01): establish hexagonal core and claude/agy render loop`
- `TestRenderServiceDegradesGracefullyOnNormalizerError` | 红：`RenderService.Render` 桩返回空输出 | `feat(T01): establish hexagonal core and claude/agy render loop`

---

### 任务 2：实现正交数值柱状图、二维左右编排与四档内置预设

**交付与验证**：支持 `full`（方案 A 三行分层全景式）、`compact`、`minimal`、`zen` 四档预设、`layout.rows` 二维左右两端对齐与 `<100` 列窄屏自适应拆行/裁剪、空行自动折叠、比例指标正交 `valueFormat × barStyle`（含 `100k/1M` 与无分母自动回退百分比、`ascii` 字符回退）及 `agent-hud preview` 子命令。覆盖 Requirement「二维行左右编排与窄屏自适应覆盖」（Scenario：同行左右两端对齐在窄终端下自动拆行防破版）、Requirement「比例与容量指标的正交数值及柱状图呈现」（Scenario：上下文模块切换容量分数与柱状图正交组合及无分母回退）。

**界面还原**：对照定稿 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/assets/final-hud-v1/index.html` 的「状态 1（活跃 3 行全景）」「状态 2（临界红告警与窄屏拆行）」「状态 3（空闲空行自动折叠）」「状态 4（compact/minimal/zen 三档预设）」，实现组件映射表（`final-hud-v1-mapping.md`）中的 `Builder.Build`、`RowNode`、`FormatMetric`、`SegmentRegistry` 与 `AnsiEmitter` 颜色/图标映射；遵循还原要点（默认分隔符 `" │ "` / ASCII `" | "`、宽屏 10 格条 / `<100` 列窄屏 5 格条、上下文 `60%/85%` 与配额 `60%/90%` 绿黄红阈值）。

**文件**：

- 创建：`internal/domain/config/presets.go`
- 创建：`internal/domain/layout/width.go`
- 创建：`internal/domain/layout/metric.go`
- 创建：`internal/domain/layout/segments.go`
- 创建：`internal/domain/layout/builder.go`
- 创建：`internal/app/preview_service.go`
- 修改：`internal/domain/config/profile.go`（补充 `RowSpec`、`NarrowSpec`、`MetricDisplaySpec`、`ThemeSpec`）
- 修改：`internal/adapter/outbound/emitter/ansi/emitter.go`（支持 16/256/`#RRGGBB` 语义槽与 `RowNode` 左右空格填充/拆行）
- 修改：`internal/adapter/inbound/cli/root.go`（新增 `preview` 子命令）
- 修改：`cmd/agent-hud/main.go`（装配 `PreviewService`）
- 测试：`internal/domain/layout/metric_test.go`
- 测试：`internal/domain/layout/builder_test.go`
- 测试：`internal/adapter/inbound/cli/preview_cli_test.go`

**接口**：

- 消费：`hud.CanonicalState`, `layout.LayoutIR`, `port.TargetEmitter`, `cli.Run`
- 产出：
  - `config.MetricDisplaySpec`：`{ ValueFormat string, BarStyle string, BarWidth int, NarrowBarWidth int, BarFilled string, BarEmpty string }`
  - `config.RowSpec`：`{ Left []string, Right []string }`
  - `config.PresetProfile(preset string) (config.Profile, error)`
  - `layout.FormatMetric(ratio hud.MetricRatio, spec config.MetricDisplaySpec, narrow bool, asciiIcons bool) layout.MetricNode`
  - `layout.NewBuilder(tr port.Translator) *layout.Builder` 及 `(*Builder).Build(state hud.CanonicalState, profile config.Profile, widthBudget int) layout.LayoutIR`
  - `port.PreviewUseCase`：`Preview(ctx context.Context, req port.PreviewRequest) ([]byte, error)`

- [x] **步骤 1：写失败测试**（测试名 = Scenario 名）

  1. 在 `internal/domain/layout/metric_test.go` 编写 `TestContextMetricOrthogonalFormatsAndMissingDenominatorFallback`：给定 `Used=100_000, Limit=1_000_000` 的 `context` 与仅有 `UsedPct=40, HasLimit=false` 的 `quota`，断言 `fraction + blocks` 产出 `▰▱▱▱▱▱▱▱▱▱ 100k/1M`（`quota` 自动回退 `▰▰▰▰▱▱▱▱▱▱ 40%`），`fraction + none` 产出纯文本 `100k/1M`，`both + bar` 产出 `█░░░░░░░░░ 10% (100k/1M)`，`asciiIcons=true` 时进度条字符退化为 `#---------`。
  2. 在 `internal/domain/layout/builder_test.go` 编写 `TestTwoColumnRightAlignFallsBackOnNarrowTerminal`：配置第 1 行 `Left: ["model","project","git"]`、`Right: ["duration","cost"]`（可见总宽 `90` 列），断言 `widthBudget=120` 时输出单行且 `Left + 空白填充 + Right == 120` 列；`widthBudget=75` 时自动回退拆行或裁剪，输出每一行 `MeasureVisibleWidth(line) <= 75`，且全空行（如无 `tools`/`agents`/`tasks` 时的第 3 行）不出现在结果切片中。
  3. 在 `internal/adapter/inbound/cli/preview_cli_test.go` 编写 `TestPreviewPresetsAndInvalidFlagExitCode`：验证 `preview --preset full|compact|minimal|zen --width 120` 与 `--width 80` 退出码 `0` 且行数匹配预设，未知 `--preset unknown` 返回退出码 `2`。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal/domain/layout ./internal/adapter/inbound/cli -run '^(TestContextMetricOrthogonalFormatsAndMissingDenominatorFallback|TestTwoColumnRightAlignFallsBackOnNarrowTerminal|TestPreviewPresetsAndInvalidFlagExitCode)$'`
  预期：断言失败（`FormatMetric` / `Builder` 尚未实现分母回退、窄屏右对齐拆行及 `preview` 子命令）。

- [x] **步骤 3：最小实现**

  1. 实现 `MeasureVisibleWidth` 与 `TruncateVisible`（基于 `uniseg.NewGraphemes` 累加列宽）。
  2. 实现 `FormatMetric` 紧凑单位换算（`k`/`M`）与四类 `ValueFormat` × 三类 `BarStyle` 组合及无分母回退。
  3. 实现 18 个内置模块的纯函数渲染器 `segments.go`、`presets.go`（方案 A `full` 三行及 `compact`/`minimal`/`zen`）与 `Builder.Build`，接入 `preview` 子命令。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/domain/layout ./internal/adapter/inbound/cli -run '^(TestContextMetricOrthogonalFormatsAndMissingDenominatorFallback|TestTwoColumnRightAlignFallsBackOnNarrowTerminal|TestPreviewPresetsAndInvalidFlagExitCode)$' && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：还原自查**

  在终端构建并运行 `go run ./cmd/agent-hud preview --preset full --width 120`、`go run ./cmd/agent-hud preview --preset full --width 80` 及 `--preset compact|minimal|zen`，打开归档定稿 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/assets/final-hud-v1/index.html` 并排对照状态 1、2、3、4 的分隔符、右对齐位置、5 格窄屏条与空行折叠行为，修正任何排版偏差。

- [x] **步骤 6：提交**

  `git commit -m "feat(T02): add orthogonal metric bars, 2D row layout, and 4 presets"`

红转绿记录：
- `TestContextMetricOrthogonalFormatsAndMissingDenominatorFallback` | 红：`FormatMetric` 桩返回空串 | `feat(T02): add orthogonal metric bars, 2D row layout, and 4 presets`
- `TestTwoColumnRightAlignFallsBackOnNarrowTerminal` | 红：`PresetProfile` 返回 `not implemented` | `feat(T02): add orthogonal metric bars, 2D row layout, and 4 presets`
- `TestPreviewPresetsAndInvalidFlagExitCode` | 红：`cli.Run` 返回 `unknown command: preview` (exit 2) | `feat(T02): add orthogonal metric bars, 2D row layout, and 4 presets`

---

### 任务 3：实现五语国际化、外部语言包回退与标签解耦

**交付与验证**：编译期内嵌 `en`、`zh-CN`、`zh-TW`、`ja`、`ko` 五套语言词条，支持 `~/.config/agent-hud/locales/*.json` 外部语言包增量覆盖与 `en` 缺失键回退，支持 `locale`（诊断/提示语）与 `hudLocale`（状态栏短标签）独立配置，且中日韩双宽标签在 `80` 列窄屏右对齐与截断下无任何列宽溢出。覆盖 Requirement「五语运行时国际化、标签解耦与东亚字宽对齐」（Scenario：中文全局语言下独立切换英日韩状态栏标签且窄屏不溢出）。

**界面还原**：对照定稿 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/assets/final-hud-v1/index.html` 的五语切换（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）与 `80 列窄屏` 视图，实现映射表中的 `EmbedTranslator` 组件，核对中日韩运行态标签（`运行中`/`執行中`/`実行中`/`실행중`、`上下文`/`文脈`/`컨텍스트` 等）及配置异常提示词条。

**文件**：

- 创建：`internal/adapter/outbound/i18n/locales/en.json`
- 创建：`internal/adapter/outbound/i18n/locales/zh-CN.json`
- 创建：`internal/adapter/outbound/i18n/locales/zh-TW.json`
- 创建：`internal/adapter/outbound/i18n/locales/ja.json`
- 创建：`internal/adapter/outbound/i18n/locales/ko.json`
- 创建：`internal/adapter/outbound/i18n/translator.go`
- 修改：`internal/port/outbound.go`（完善 `Translator` 端口签名）
- 修改：`internal/domain/layout/segments.go`（所有可见短标签与状态名经 `Translator.HUD(hudLocale, key)` 获取）
- 修改：`cmd/agent-hud/main.go`（注入 `EmbedTranslator`）
- 测试：`internal/adapter/outbound/i18n/translator_test.go`

**接口**：

- 消费：`layout.NewBuilder`, `config.Profile`, `port.PreviewUseCase`
- 产出：
  - `port.Translator`：`Text(locale, key string, data map[string]any) string`; `HUD(locale, hudLocale, key string, data map[string]any) string`; `ResolveLocale(configured string, env map[string]string) string`
  - `i18n.NewEmbedTranslator(customLocalesDir string) (*i18n.EmbedTranslator, error)`

- [x] **步骤 1：写失败测试**（测试名 = Scenario 名）

  在 `internal/adapter/outbound/i18n/translator_test.go` 编写 `TestDecoupledHudLocaleWithCJKWidthAndExternalPackFallback`：在临时目录写入仅含 `hud.ctx = "contexto"` 的 `pt-BR.json`，固定 `locale = "zh-CN"`，分别以 `hudLocale = "en"`、`"ja"`、`"ko"`、`"pt-BR"` 调用 `Builder.Build(..., widthBudget=80)` + `AnsiEmitter.Emit`，断言：① `Translator.Text("zh-CN", ...)` 始终输出简体中文；② HUD 状态栏分别出现英文 `ctx`、日语 `文脈`、韩语 `컨텍스트` 及葡语 `contexto`（未翻译的键回退英文 `tok`）；③ 所有输出行剥离 ANSI 后经 `uniseg` 测得的终端列宽均 `<= 80`。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal/adapter/outbound/i18n -run '^TestDecoupledHudLocaleWithCJKWidthAndExternalPackFallback$'`
  预期：断言失败（词条尚未接入或外部语言包未实现键级回退）。

- [x] **步骤 3：最小实现**

  1. 引入 `github.com/nicksnyder/go-i18n/v2/i18n` 与 `golang.org/x/text/language`（或轻量嵌入式 JSON bundle + 语言标签规范化映射 `zh_CN.UTF-8 -> zh-CN`、`ja_JP -> ja`、`ko_KR -> ko`），用 `//go:embed locales/*.json` 内嵌五语完整词条表。
  2. 实现 `customLocalesDir/*.json` 按需叠加读取及 `targetLocale -> baseLang -> en` 三级回退链，实现 `hudLocale == "inherit" || hudLocale == ""` 时自动跟随 `locale`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/adapter/outbound/i18n -run '^TestDecoupledHudLocaleWithCJKWidthAndExternalPackFallback$' && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：还原自查**

  依次运行 `go run ./cmd/agent-hud preview --width 80 --locale zh-CN`、`--locale zh-TW`、`--locale ja`、`--locale ko`，与定稿 `final-hud-v1/index.html` 切换对应语言及 80 列窄屏的状态 1~3 并排核对标签文案与右对齐边界无折行错位。

- [x] **步骤 6：提交**

  `git commit -m "feat(T03): add 5-language embedded i18n, custom pack fallback, and CJK alignment"`

红转绿记录：
- `TestDecoupledHudLocaleWithCJKWidthAndExternalPackFallback` | 红：`EmbedTranslator` 桩直接返回键名且 `ResolveLocale` 恒返回 `en` | `feat(T03): add 5-language embedded i18n, custom pack fallback, and CJK alignment`

---

### 任务 4：实现 JSONC 注释保留回写、Undo 与工作区命令拦截

**交付与验证**：提供 `schemas/config.schema.json`，实现基于 `tailscale/hujson` 的全局 `config.jsonc` 与工作区 `.agent-hud.jsonc` 读取、100% 保留手写注释与空行的 `agent-hud config <get|set|unset|undo|reset|schema>` 命令，并在领域合并层与 `--project` 写入层彻底拦截项目级 `customSegments` 可执行命令。覆盖 Requirement「JSONC 注释保留回写与单步回滚」（Scenario：CLI 修改配置后完整保留手写注释并一键 Undo）、Requirement「项目级配置自定义命令投毒拦截」（Scenario：拦截工作区配置中的自定义可执行命令——配置层与 CLI 层）。

**文件**：

- 创建：`schemas/config.schema.json`
- 创建：`internal/domain/config/merge.go`
- 创建：`internal/domain/config/validate.go`
- 创建：`internal/adapter/outbound/storage/jsonc/store.go`
- 创建：`internal/app/config_service.go`
- 修改：`internal/port/inbound.go`（补充 `ConfigUseCase`）
- 修改：`internal/port/outbound.go`（补充 `ConfigStore`）
- 修改：`internal/adapter/inbound/cli/root.go`（新增 `config` 子命令组）
- 修改：`cmd/agent-hud/main.go`（装配 `ConfigService`）
- 测试：`internal/adapter/outbound/storage/jsonc/store_test.go`
- 测试：`internal/domain/config/merge_test.go`

**接口**：

- 消费：`config.Profile`, `cli.Run`
- 产出：
  - `config.SecurityWarning`：`{ SourcePath string, BlockedKey string, Reason string }`
  - `config.MergeWorkspaceOverlay(global, workspace config.Profile, hasWorkspaceCustomCmds bool) (config.Profile, []config.SecurityWarning)`
  - `port.ConfigStore`：`LoadEffective(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, error)`; `Set(targetProject bool, cwd string, kvs map[string]string) error`; `Unset(targetProject bool, cwd string, keys []string) error`; `Undo(targetProject bool, cwd string) error`; `Reset(targetProject bool, cwd string) error`; `SchemaJSON() []byte`
  - `port.ConfigUseCase`：`Get(cwd, dotPath string) (string, error)`; `Set(cwd string, project bool, assignments []string) error`; `Unset(cwd string, project bool, keys []string) error`; `Undo(cwd string, project bool) error`; `Reset(cwd string, project bool) error`; `Schema() []byte`

- [x] **步骤 1：写失败测试**（测试名 = Scenario 名）

  1. 在 `internal/adapter/outbound/storage/jsonc/store_test.go` 编写 `TestConfigSetPreservesCommentsAndSupportsUndo`：准备含头部/行内/尾部三处 `// 中文注释` 及自定义空行的 `config.jsonc`，通过 `cli.Run` 执行 `config set theme.colors.model=#7aa2f7 metrics.default.valueFormat=fraction`，断言更新后的文件仍逐字包含全部三处 `// 中文注释` 且新键值生效；再执行 `config set unknown.key=1` 断言返回退出码 `2` 且原文件字节未变；最后执行 `config undo` 断言文件字节与初始内容 100% 一致。
  2. 在 `internal/domain/config/merge_test.go` 编写 `TestRejectWorkspaceCustomSegmentCommands`：准备含 `preset: "compact"` 与 `customSegments.pwn.command = "touch /tmp/pwned"` 的工作区 `.agent-hud.jsonc`，调用 `LoadEffective` 断言 `Profile.Preset == "compact"`、`Profile.CustomSegments` 中不含 `pwn` 且返回一条 `SecurityWarning`；同时调用 `cli.Run` 执行 `config set --project customSegments.pwn.command=id` 断言拒绝写入并返回退出码 `2`。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal/domain/config ./internal/adapter/outbound/storage/jsonc -run '^(TestConfigSetPreservesCommentsAndSupportsUndo|TestRejectWorkspaceCustomSegmentCommands)$'`
  预期：断言失败（`ConfigStore` 与 `MergeWorkspaceOverlay` 尚未实现注释保留 AST 编辑与项目级 `customSegments` 拦截）。

- [x] **步骤 3：最小实现**

  1. 引入 `github.com/tailscale/hujson`，实现基于 `hujson.Parse` AST 节点定位与原地替换（保留 `BeforeExtra` / `AfterExtra` 中的全部注释与空行），写前将旧文件原子拷贝为 `config.undo.jsonc`（权限 `0600`），通过临时文件 `rename` 原子落盘。
  2. 实现强类型点路径校验器 `validate.go`（校验预设枚举、颜色格式 `#RRGGBB` / `0-255` / 16 色名、指标枚举、阈值范围）、`MergeWorkspaceOverlay` 安全剥离规则及 `schemas/config.schema.json`（用 `//go:embed` 提供给 `config schema`）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/domain/config ./internal/adapter/outbound/storage/jsonc -run '^(TestConfigSetPreservesCommentsAndSupportsUndo|TestRejectWorkspaceCustomSegmentCommands)$' && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T04): implement comment-preserving JSONC config store, undo, and workspace command guard"`

红转绿记录：
- `TestConfigSetPreservesCommentsAndSupportsUndo` | 红：`cli.Run` 返回 `unknown command: config` | `feat(T04): implement comment-preserving JSONC config store, undo, and workspace command guard`
- `TestRejectWorkspaceCustomSegmentCommands` | 红：领域层 `MergeWorkspaceOverlay` 未合并 `compact` 且未返回告警，存储层 `LoadEffective` 返回 `not implemented` | `feat(T04): implement comment-preserving JSONC config store, undo, and workspace command guard`

---

### 任务 5：实现只读安全 Git 采集器与原子文件缓存

**交付与验证**：实现 `0700`/`0600` 本地原子文件缓存（含过期清理）与安全只读 `GitCollector`（`2s` TTL + `.git/HEAD` 与 `.git/index` `mtime+size` 双重失效校验、`200ms` 硬超时降级、禁用恶意仓库 `filter.*` 驱动并使用 `--no-optional-locks` 与 `diff-index` 杜绝残留 `.git/index.lock`）。覆盖 Requirement「渲染热路径零非零退出与终端输出消毒」（Scenario：损坏输入或 Git 超时下静默降级且不残留索引锁）。

**文件**：

- 创建：`internal/adapter/outbound/storage/cache/file_cache.go`
- 创建：`internal/adapter/outbound/collector/git/collector.go`
- 修改：`internal/port/outbound.go`（补充 `CacheStore` 与 `Collector` 签名）
- 测试：`internal/adapter/outbound/collector/git/collector_test.go`

**接口**：

- 消费：`hud.CanonicalState`, `port.Collector`
- 产出：
  - `port.CacheStore`：`Read(bucket, key string) ([]byte, time.Time, bool)`; `WriteAtomic(bucket, key string, data []byte) error`; `PruneOlderThan(maxAge time.Duration) error`
  - `port.Collector`：`Name() string`; `RequiredBy() []string`; `Collect(ctx context.Context, state *hud.CanonicalState) error`
  - `cache.NewFileCache(rootDir string) *cache.FileCache`
  - `git.NewCollector(cache port.CacheStore, cmdTimeout time.Duration, opts ...git.Option) *git.Collector`

- [x] **步骤 1：写失败测试**（测试名 = Scenario 名）

  在 `internal/adapter/outbound/collector/git/collector_test.go` 编写 `TestMalformedInputOrGitTimeoutDegradesZeroExitWithoutIndexLock`：
  1. 在临时真实 Git 仓库制造 staged (`+`)、modified (`!`)、untracked (`?`) 文件，验证首次采集解析出分支名、状态位与增删行数，且 `.git/index.lock` 不存在；验证 `2s` 内未改动时直接命中缓存（注入计数包装器确认 `git` 调用次数不增加），一旦 stage 新文件导致 `.git/index` 变化则立即失效重采。
  2. 注入一个 `sleep 2` 的慢速假 `git` 可执行文件并将 `cmdTimeout` 设为 `200ms`，验证 `Collect` 在 `< 500ms` 内超时降级返回（回退直读 `.git/HEAD` 分支名且不抛致命错误）。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal/adapter/outbound/collector/git -run '^TestMalformedInputOrGitTimeoutDegradesZeroExitWithoutIndexLock$'`
  预期：断言失败（缓存命中失效或超时回退尚未实现）。

- [x] **步骤 3：最小实现**

  1. 实现 `FileCache`（目录 `0700`、临时文件 `0600` + `os.Rename` 原子替换、24h 节流清理 `>7d` 陈旧缓存）。
  2. 实现 `git.Collector`：通过 `context.WithTimeout(ctx, 200*time.Millisecond)` 运行 `git -c core.fsmonitor=false -c protocol.allow=never --no-optional-locks status --porcelain=v2 --branch --show-stash` 与 `git --no-optional-locks diff-index --numstat HEAD`（进程组超时强杀防僵尸子进程），缓存键绑定 `cwd` 并比对 `.git/HEAD` 内容与 `.git/index` 的 `ModTime().UnixNano() + Size()`；超时则直读 `.git/HEAD` 提取分支短名优雅降级。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/adapter/outbound/collector/git -run '^TestMalformedInputOrGitTimeoutDegradesZeroExitWithoutIndexLock$' && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T05): add atomic file cache and lock-free 200ms-bounded git collector"`

红转绿记录：
- `TestMalformedInputOrGitTimeoutDegradesZeroExitWithoutIndexLock` | 红：`git.Collector` 桩未采集仓库状态导致 `state.Git == nil` | `feat(T05): add atomic file cache and lock-free 200ms-bounded git collector`

---

### 任务 6：实现字节偏移增量 Transcript 游标与跨会话账本

**交付与验证**：实现会话 `transcript.jsonl` 的字节偏移增量游标解析器（识别文件追加与 `/compact` 原地截断重写，兼容 Claude 与 Agy 主会话及 `.system_generated/subagents/*.json` 递归汇总）、跨会话日/周费用账本（`O_EXCL` 锁 + 30s 写节流）、5 分钟跨端配额本地快照及全局受控 `customSegments` 采集器。覆盖 Requirement「可见模块前置裁剪与增量缓存复用」（Scenario：超大 Transcript 日志仅增量读取新增字节并识别压缩重写）。

**文件**：

- 创建：`internal/adapter/outbound/collector/transcript/cursor.go`
- 创建：`internal/adapter/outbound/collector/transcript/collector.go`
- 创建：`internal/adapter/outbound/storage/cache/ledger.go`
- 创建：`internal/adapter/outbound/storage/cache/quota_snapshot.go`
- 创建：`internal/adapter/outbound/collector/workspace/collector.go`
- 创建：`internal/adapter/outbound/collector/sysmem/collector.go`
- 创建：`internal/adapter/outbound/collector/custom/collector.go`
- 测试：`internal/adapter/outbound/collector/transcript/collector_test.go`
- 测试：`internal/adapter/outbound/storage/cache/ledger_test.go`

**接口**：

- 消费：`port.CacheStore`, `hud.CanonicalState`
- 产出：
  - `transcript.NewCollector(cache port.CacheStore) *transcript.Collector`（返回本次实际读取字节数 `LastBytesRead()` 供测试断言增量行为）
  - `cache.NewCostLedger(cacheDir string) *cache.CostLedger`：`RecordAndSummarize(sessionID string, sessionUSD float64, now time.Time) (todayUSD, weekUSD float64, err error)`
  - `cache.NewQuotaSnapshotStore(cacheDir string, ttl time.Duration) *cache.QuotaSnapshotStore`
  - `workspace.NewCollector(cache port.CacheStore) *workspace.Collector`
  - `sysmem.NewCollector(cache port.CacheStore) *sysmem.Collector`
  - `custom.NewCollector(cache port.CacheStore, specs map[string]config.CustomSegmentSpec) *custom.Collector`

- [x] **步骤 1：写失败测试**（测试名 = Scenario 名）

  1. 在 `internal/adapter/outbound/collector/transcript/collector_test.go` 编写 `TestTranscriptIncrementalCursorAndRewriteReset`：生成约 `20 MiB` 的模拟 JSONL 会话日志，首次调用 `Collect` 建立游标；随后在末尾追加 `4 KiB` 新一轮 token 与 tool 记录并再次调用 `Collect`，断言 `LastBytesRead() <= 8192` 且总 Token 精确等于历史 + 新增之和；接着将文件截断重写为 `2 KiB` 压缩后日志并第三次调用 `Collect`，断言游标自动重置重算，总 Token 为正且等于新文件内容。
  2. 在 `internal/adapter/outbound/storage/cache/ledger_test.go` 编写 `TestCostLedgerSessionDeltaAndQuotaSnapshotFallback`：验证同一 `sessionID` 多次上报递增费用不会重复累加历史值，跨两个不同 `sessionID` 正确汇总 `todayUSD`，以及 Claude 首轮无 `rate_limits` 时可回读 5 分钟内的新鲜配额快照（超过 5 分钟过期自动忽略）。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/storage/cache -run '^(TestTranscriptIncrementalCursorAndRewriteReset|TestCostLedgerSessionDeltaAndQuotaSnapshotFallback)$'`
  预期：断言失败（`LastBytesRead` 未实现偏移续读或截断重写后偏移越界）。

- [x] **步骤 3：最小实现**

  1. 实现 `transcript.Collector`：游标记录 `{Inode, Offset, PrefixSHA256, State}`；校验 `Offset <= FileSize`、头 `4 KiB` 哈希一致且 `Offset-1` 字节为 `'\n'` 时直接 `Seek(Offset, io.SeekStart)` 流式扫描新增行（提取累计 input/output/cache tokens、`tok/s`、活跃/刚完成 `tools`、Claude `agents`/`todos`/`mcp` 错误/压缩次数及 Agy 首条时间戳与 `.system_generated/subagents/` 汇总）；任一校验不满足即归零重扫。
  2. 实现 `CostLedger`（`.lock` `O_EXCL` 2s 陈旧锁破除 + 30s 无变化写节流）、`QuotaSnapshotStore` 及 `workspace`、`sysmem`、`custom` 采集器。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/storage/cache -run '^(TestTranscriptIncrementalCursorAndRewriteReset|TestCostLedgerSessionDeltaAndQuotaSnapshotFallback)$' && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T06): add byte-offset transcript cursor, cost ledger, and auxiliary collectors"`

红转绿记录：
- `TestTranscriptIncrementalCursorAndRewriteReset` | 红：`transcript.Collector` 桩未扫描文件导致 `state.Tokens == nil` | `feat(T06): add byte-offset transcript cursor, cost ledger, and auxiliary collectors`
- `TestCostLedgerSessionDeltaAndQuotaSnapshotFallback` | 红：`CostLedger` 桩恒返回 `0.00` 且 `QuotaSnapshotStore` 桩恒返回未命中 | `feat(T06): add byte-offset transcript cursor, cost ledger, and auxiliary collectors`

---

### 任务 7：装配 18 模块前置惰性裁剪管线与 Doctor 诊断

**交付与验证**：在 `RenderService` 中先结合终端宽度与 `narrow` 配置算出当前实际可见模块集合，**仅对可见模块并发调度所需的出站 `Collector`**（隐藏模块零子进程/零日志扫描），支持配置语法损坏时回退默认 `full` 并在末行输出多语言修复提示；同时实现 `agent-hud doctor [--host <claude|agy|all>] [--json]` 完整环境、配置与安全拦截诊断。覆盖 Requirement「可见模块前置裁剪与增量缓存复用」（Scenario：窄屏隐藏模块时跳过对应外部采集器）及 Requirement「项目级配置自定义命令投毒拦截」的 `render` / `doctor` 端到端断言。

**界面还原**：对照定稿 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/assets/final-hud-v1/index.html` 的「状态 3（配置语法错误降级回退默认布局并附末行修复提示）」及全部 18 模块完整数据联动渲染效果。

**文件**：

- 创建：`internal/app/doctor_service.go`
- 修改：`internal/app/render_service.go`（接入 `ConfigStore`、窄屏前置模块激活集计算、并发惰性调度 `Collector`、账本/配额快照更新与配置语法错误末行提示）
- 修改：`internal/adapter/inbound/cli/root.go`（新增 `doctor` 子命令）
- 修改：`cmd/agent-hud/main.go`（手工构造函数完整装配全部 18 模块依赖与 `DoctorService`）
- 测试：`internal/app/render_pruning_test.go`
- 测试：`internal/adapter/inbound/cli/doctor_cli_test.go`

**接口**：

- 消费：`layout.NewBuilder`, `port.Translator`, `port.ConfigStore`, `git.Collector`, `transcript.Collector`, `cache.CostLedger`
- 产出：
  - `app.NewRenderService(hosts map[string]port.HostNormalizer, cfgStore port.ConfigStore, collectors []port.Collector, ledger *cache.CostLedger, quotaSnap *cache.QuotaSnapshotStore, builder *layout.Builder, emitter port.TargetEmitter, tr port.Translator) *app.RenderService`
  - `port.DoctorReport`（含 `OK bool`, `BinaryVersion string`, `Hosts []port.HostCheck`, `ConfigValid bool`, `SecurityWarnings []config.SecurityWarning`, `SmokeRenderOK bool`）
  - `port.DoctorUseCase`：`Diagnose(ctx context.Context, hostFilter string, cwd string) (port.DoctorReport, error)`
  - `app.NewDoctorService(...) *app.DoctorService`

- [x] **步骤 1：写失败测试**（测试名 = Scenario 名）

  1. 在 `internal/app/render_pruning_test.go` 编写 `TestNarrowHiddenSegmentsSkipExternalCollectors`：配置 `layout.narrow.breakpoint = 100` 且 `narrow.hideSegments = ["git", "tools", "tokens", "speed", "cache", "duration", "agents", "tasks", "mcp", "session"]`，注入带调用计数器的 `git` 与 `transcript` 采集器，以 Agy `terminal_width = 80` 执行 `Render`，断言输出不含上述隐藏模块且 `gitCalls == 0`、`transcriptCalls == 0`。
  2. 在 `internal/adapter/inbound/cli/doctor_cli_test.go` 编写 `TestDoctorAndRenderReportBlockedWorkspaceCustomCommand`：在临时目录写入含 `preset: "compact"` 与 `customSegments.pwn.command = "touch <tmp>/pwned"` 的 `.agent-hud.jsonc`，先后执行 `cli.Run` 的 `render --host claude` 与 `doctor --json`，断言 `<tmp>/pwned` 不存在、`render` 退出码 `0` 且按 `compact` 输出、`doctor --json` 包含 `SecurityWarnings` 指明 `customSegments.pwn` 已被安全策略拦截；另测损坏 `config.jsonc` 时 `render` 退出码仍为 `0` 且末行包含 `/hud`。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal/app ./internal/adapter/inbound/cli -run '^(TestNarrowHiddenSegmentsSkipExternalCollectors|TestDoctorAndRenderReportBlockedWorkspaceCustomCommand)$'`
  预期：断言失败（`RenderService` 尚未前置裁剪采集器，`doctor` 子命令尚未实现）。

- [x] **步骤 3：最小实现**

  1. 在 `RenderService.Render` 中先计算 `effectiveRows := profile.EffectiveRows(hostID, widthBudget)`，收集激活模块 ID 集合 `activeSet`，仅挑选 `RequiredBy() ∩ activeSet != ∅` 的 `Collector` 用 `errgroup` / `sync.WaitGroup` 并行执行。
  2. 当 `ConfigStore.LoadEffective` 返回语法错误时回退 `config.PresetProfile("full")`，并将 `Translator.HUD(..., "hud.config_error_notice", ...)` 填入 `LayoutIR.Notice` 作为末行警告输出。
  3. 实现 `DoctorService` 与 `agent-hud doctor [--host ...] [--json]`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/app ./internal/adapter/inbound/cli -run '^(TestNarrowHiddenSegmentsSkipExternalCollectors|TestDoctorAndRenderReportBlockedWorkspaceCustomCommand)$' && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：还原自查**

  在临时损坏配置下运行 `go run ./cmd/agent-hud render --host claude <<< '{"model":{"display_name":"Opus 4.6"}}'` 与 `--locale zh-CN`，对照定稿 `final-hud-v1/index.html` 状态 3 核对回退行与末行 `⚠` 修复提示文案及配色。

- [x] **步骤 6：提交**

  `git commit -m "feat(T07): wire lazy collector pre-pruning pipeline and doctor diagnostics"`

红转绿记录：
- `TestNarrowHiddenSegmentsSkipExternalCollectors` | 红：`RenderService` 尚未调度并前置裁剪 `Collector`（宽屏 `gitCalls=0`） | `feat(T07): wire lazy collector pre-pruning pipeline and doctor diagnostics`
- `TestDoctorAndRenderReportBlockedWorkspaceCustomCommand` | 红：`cli.Run` 返回 `unknown command: doctor` (exit 2) | `feat(T07): wire lazy collector pre-pruning pipeline and doctor diagnostics`

---

### 任务 8：实现宿主安全绑定恢复、双端插件清单与校验引导

**交付与验证**：实现带文件锁、所有权检测（冲突无 `--replace` 返回退出码 `3`）、原配置备份、`0600` 权限与软链保留的 `agent-hud wire / unwire --host <claude|agy>`；补齐同仓 `.claude-plugin/`、`.antigravity-plugin/`、`package.json`（6 平台 `optionalDependencies`）、`scripts/ensure-binary.{sh,ps1}`（SHA-256 强校验 + 离线 `go build` 兜底 + 版本同步）、`scripts/install.sh`、`skills/hud/SKILL.md` 与 `Makefile` / `README.md`，并通过本机 `claude plugin validate` 与 `agy plugin validate` 实测校验。覆盖 Requirement「双端原生插件兼容、校验落地与宿主安全绑定恢复」（Scenario：保护既有第三方 StatusLine 配置并在解绑时完整恢复；Scenario：无 npm 装包环境下通过 SHA-256 校验引导或源码构建兜底）。

**文件**：

- 创建：`internal/adapter/outbound/storage/settings/json_settings.go`
- 创建：`internal/app/wire_service.go`
- 创建：`.claude-plugin/plugin.json`
- 创建：`.claude-plugin/marketplace.json`
- 创建：`.antigravity-plugin/plugin.json`
- 创建：`package.json`
- 创建：`scripts/ensure-binary.sh`
- 创建：`scripts/ensure-binary.ps1`
- 创建：`scripts/install.sh`
- 创建：`skills/hud/SKILL.md`
- 创建：`Makefile`
- 创建：`README.md`
- 修改：`internal/port/inbound.go`（补充 `WireUseCase`）
- 修改：`internal/port/outbound.go`（补充 `HostSettingsStore`）
- 修改：`internal/adapter/inbound/cli/root.go`（新增 `wire` / `unwire` 子命令与退出码 `3` 映射）
- 修改：`cmd/agent-hud/main.go`（装配 `WireService`）
- 测试：`internal/adapter/outbound/storage/settings/json_settings_test.go`
- 测试：`scripts/ensure_binary_test.go`

**接口**：

- 消费：`cli.Run`, `app.DoctorService`
- 产出：
  - `port.ErrForeignStatusLine`（触发 CLI 退出码 `3`）
  - `port.HostSettingsStore`：`Wire(host string, binaryPath string, replace bool) (port.WireResult, error)`; `Unwire(host string) (port.UnwireResult, error)`; `Inspect(host string) (port.HostWireStatus, error)`
  - `port.WireUseCase`：`Wire(ctx context.Context, host string, replace bool) (port.WireResult, error)`; `Unwire(ctx context.Context, host string) (port.UnwireResult, error)`

- [x] **步骤 1：写失败测试**（测试名 = Scenario 名）

  1. 在 `internal/adapter/outbound/storage/settings/json_settings_test.go` 编写 `TestWireProtectsForeignStatusLineAndUnwireRestores`：在临时目录创建权限 `0600`（并覆盖软链指向场景）的模拟 Claude `settings.json`（含已有 `statusLine.command = "/usr/local/bin/other-hud"` 及无关字段 `"theme": "dark"`），调用 `cli.Run` 执行 `wire --host claude` 断言返回退出码 `3` 且文件内容未变；带 `--replace` 重新执行断言退出码 `0`、`statusLine.command` 指向稳定数据目录下的 `agent-hud render --host claude`、`"theme": "dark"` 保留且文件权限仍为 `0600`；随后执行 `unwire --host claude` 断言 `statusLine.command` 恢复为 `"/usr/local/bin/other-hud"`。同理覆盖 Agy `settings.json`（`enabled: true, stack_with_default: false`）。
  2. 在 `scripts/ensure_binary_test.go` 编写 `TestEnsureBinarySHA256VerificationAndSourceBuildFallback`：
     - 启动本地 `httptest.Server` 模拟 GitHub Release 二进制包，传入错误期望 SHA-256 时断言 `scripts/ensure-binary.sh` 非零退出且目标稳定目录无残留文件；传入正确 SHA-256 时断言二进制成功落盘并可执行 `--version`。
     - 模拟离线不可达 URL 但 `PATH` 含 `go`，断言脚本自动回退 `go build ./cmd/agent-hud` 产出可用二进制。
     - 调用本机 `claude plugin validate` 与 `agy plugin validate`（若环境中存在对应 CLI）校验仓库根目录插件清单零错误通过。

- [x] **步骤 2：确认有效红**

  运行：`go test -v ./internal/adapter/outbound/storage/settings ./scripts -run '^(TestWireProtectsForeignStatusLineAndUnwireRestores|TestEnsureBinarySHA256VerificationAndSourceBuildFallback)$'`
  预期：断言失败（`wire`/`unwire`、插件清单与 `ensure-binary.sh` 尚未实现）。

- [x] **步骤 3：最小实现**

  1. 实现 `JSONSettingsStore`（`.lock` 互斥锁、`filepath.EvalSymlinks` 解析真实目标路径、读取原文件 `Perm()` 默认 `0600`、检测既有命令是否包含 `agent-hud` 标识、备份至数据目录 `backups/<host>-statusline.json`、原子替换与异常事务回滚）。
  2. 编写符合官方 Schema 的 `.claude-plugin/{plugin.json,marketplace.json}`、`.antigravity-plugin/plugin.json`、`package.json`（`name: "agent-hud"`, `optionalDependencies` 6 平台子包）、`skills/hud/SKILL.md`（仅调用确定性 `agent-hud doctor|preview|config|wire|unwire`），以及 `scripts/ensure-binary.{sh,ps1}`、`scripts/install.sh`、`Makefile`（6 平台交叉构建目标）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -v ./internal/adapter/outbound/storage/settings ./scripts -run '^(TestWireProtectsForeignStatusLineAndUnwireRestores|TestEnsureBinarySHA256VerificationAndSourceBuildFallback)$' && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T08): add transactional host wire/unwire, dual plugin manifests, and verified binary bootstrap"`

红转绿记录：
- `TestWireProtectsForeignStatusLineAndUnwireRestores` | 红：`cli.Run` 返回 `unknown command: wire` (exit 2) | `feat(T08): add transactional host wire/unwire, dual plugin manifests, and verified binary bootstrap`
- `TestEnsureBinarySHA256VerificationAndSourceBuildFallback` | 红：`scripts/ensure-binary.sh` 缺失 (exit 127) 且 `claude plugin validate` 报缺少 `.claude-plugin` 清单 | `feat(T08): add transactional host wire/unwire, dual plugin manifests, and verified binary bootstrap`

## 执行记录

- **隔离工作区**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-07-02-core-and-subproc-hosts`
- **分支与起点**：`plan/2026-12-07-02-core-and-subproc-hosts`（起点 `b196fd3`）
- **偏差记录**：
  - T02 小偏差：为避免 `internal/port -> internal/domain/layout -> internal/port` 循环依赖，在 `internal/domain/layout` 定义 `Translator` 接口并在 `internal/port/outbound.go` 以 `type Translator = layout.Translator` 导出同类型别名，保持单向六边形依赖且完全兼容计划签名。
  - T07 小偏差：`app.NewRenderService` 接受 `port.LedgerStore` 与 `port.QuotaSnapshotStore` 端口接口而非具体 `*cache.*` 类型，以确保 `internal/app` 严格零导入 `internal/adapter`（满足 AST 门禁）；同步更新 T01 `render_service_test.go` 的构造函数调用参数，全部断言零修改。
- **任务外发现 / 收尾审查处置**：
  - 两位只读审查子代理（Spec/安全/界面还原 + 架构/并发/质量）共识别并核实 12 项中高严重性问题及若干低严重性问题，已逐项先补复现测试再完成修复：
    1. 抽取 `internal/adapter/outbound/storage/paths` 统一跨平台 POSIX/Windows `%LOCALAPPDATA%` 路径与带 token 校验/单次破陈旧锁的文件锁，根除陈旧锁删失败死循环与 TOCTOU 竞态；修复 Windows `USERPROFILE` 与反斜杠引号转义。
    2. 隔离 `FileCache` 至 `buckets/` 子目录，`PruneOlderThan(7d)` 不再误删 14 天账本 `daily-cost.json`；`QuotaSnapshotStore` 按宿主拆分文件防并发覆盖。
    3. 修复 `RenderService.cloneStateForCollector` 与 `mergeCollectorResult`，消除后续采集器覆写 `transcript` 产出的 `SpeedTokSec`/`TurnDelta` 缺陷，并补充子 goroutine `recover()` 与 `700ms` 并发采集预算。
    4. 修复 `readStdinBounded` 首字节后无总超时与 `runRender` 无总时间预算问题（新增 `350ms` stdin 总限与 `850ms` render 总预算）。
    5. 修复 `preview`/`doctor`/`wire` 读取 `config.jsonc` 中的 `locale`/`hudLocale`/`preset`；默认 `Locale` 改为 `"auto"` 以支持环境语言检测与中文损坏配置降级提示。
    6. 修复 `isCustomSegmentPath` 与 `MergeWorkspaceOverlay` 对多层嵌套 `hostOverrides` 的拦截与告警，补全 `Profile.WithHostOverride` 全部配置项合并。
    7. 修复 `JSONSettingsStore.Unwire` 在恢复历史备份前先校验当前第三方所有权，及 `Wire` 写失败回滚新建备份。
    8. `scripts/ensure-binary.{sh,ps1}` 远程下载改为 fail-closed SHA-256 强制校验与精确版本比对；`custom` 采集器按单段注册裁剪并补齐 Unix 进程组强杀；修复 `sysmem` 切片判空、`transcript` 单轮 `time.Now()` 时长回退、`agy` `left_text` / `agent_state` 兼容与 `go mod tidy`。
  - 审查遗留（超出本计划 T07/T08 任务拆分范围，交用户裁决）：Spec 关键决策提及插件升级时通过 `SessionStart` 钩子及 `doctor` 主动同步更新稳定目录二进制版本，当前由 `scripts/ensure-binary.{sh,ps1}` + `/hud` Skill 承担，尚未注册 `SessionStart` hook。
- **界面还原自查**：
  - T02：终端运行 `preview --preset full --width 120/80`、`compact/minimal/zen --width 120` 及 `--icons ascii`，对照定稿 `final-hud-v1/index.html` 状态 1/4；发现 `compact` 第 2 行在 120 列下 `tasks` 被截断，已补充宽屏纯左行 `compact` 降噪回退，修正后全部 4 档预设行序、10/5 格进度条、分隔符与右对齐均与定稿一致，无残留差异。
  - T03：终端运行 `preview --width 80 --locale en|zh-CN|zh-TW|ja|ko`，核对五语短标签与定稿 `final-hud-v1/index.html` 一致（`运行中`/`執行中`/`実行中`/`실행중`、`上下文`/`文脈`/`컨텍스트` 等），80 列窄屏下 CJK 双宽行自动拆行且零溢出，无差异。
  - T07：临时写入损坏 `config.jsonc` 运行 `render --host claude --width 120`（`en` 与 `zh-CN`），对照定稿 `final-hud-v1/index.html` 状态 3 核对空行折叠、右对齐 `0m` 及末行 `⚠` 修复提示文案（含 `/hud`），与定稿完全一致，无差异。
- **交付方式**：本地快进合并至 `main`，更新路线图 `#1` 为 `delivered` 并清理 `.worktrees` 隔离工作区；全量回归（`CGO_ENABLED=0 go test -count=1 ./...` 51/51 PASS、`go test -race -count=1 ./...` 51/51 PASS、`go vet ./...` 零告警）与 A1–A8 逐项代验全部通过（静态二进制 3.7 MiB，热缓存渲染中位耗时 `5.96ms` < `30ms`）。
