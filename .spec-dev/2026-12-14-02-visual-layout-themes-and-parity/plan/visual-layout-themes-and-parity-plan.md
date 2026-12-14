# visual-layout-themes-and-parity 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：交付 `agent-hud v2` 路线图子项目 `#3 visual-layout-themes-and-parity`，以视觉定稿 `final-hud-v2-r5` 为目标重构 `LayoutIR` 真实宽度单次扣减、确定性外边距收缩、独立状态 5 级单行渐进降级、全域可行垂直预算、4 级路径智能压缩与隐私安全 OSC-8/快照脱敏、6 套内置 TrueColor 主题与显式覆盖标记，以及 Claude Code、Agy CLI、Pi、Codex CLI 四端能力对齐和 TUI Studio / CLI 配置闭环。

**Spec**：`.spec-dev/2026-12-14-02-visual-layout-themes-and-parity/spec/visual-layout-themes-and-parity-design.md`（归属路线图 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md` 子项目 `#3`，经 Codex R1–R9 只读复审签收 `Approved — 0 P0 / 0 P1 / 0 P2`；配套 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md)）

**非目标与全局约束**：
- **非目标**：不包含 Agent 内置无头 `/agent-hud <init|config|doctor|uninstall|sync>` Skill 与多步可恢复卸载（归属 `#4`）；不改变 `#1`/`#2` 数据采集、配额仲裁、速度测算与计费账本逻辑（保留 `tools×N · mcp×M · agents×K`、`68 tok/s` / `~68 tok/s` 口径）；不新增第 11 个可配置颜色槽（空轨继续复用 `RoleSeparator`）；不在 Codex `UiTree` 中伪造空白外边距节点或输出 `statusline.d.ts` 未定义的 `padding`/`background`/`file://` 字段；完全忽略历史分支 `feature/hud-consistency`。
- **硬约束**：
  - `CGO_ENABLED=0` 6 平台（`darwin/linux/windows` × `arm64/amd64`）纯静态单二进制；
  - 严守 `internal/arch_test.go`（`internal/` 零 `func init()`；`internal/domain/...` **含 `_test.go`** 禁导 `internal/adapter`/`internal/app`/`charm.land`/`os`/`os/exec`/`net`/`net/http`/`net/url`/`io/fs`/`syscall`；`internal/port` 禁导 `adapter`/`app`；`internal/app` 非测试禁导 `adapter`/`paths`/`charm.land`）与 `pi_embed_arch_test.go`；
  - 保持既有 `port.HostNormalizer`、`port.TargetEmitter` 与 `layout.FormatMetric` 签名零破坏；
  - 任一 ANSI 渲染行可见宽严格 `<= HostWidth` 且零拆行；`ApplyVerticalBudget` 数学保证 `resultHUDLines + extRows <= targetMax`；
  - `RenderFallback` 100% 零磁盘 IO 且不等待任何应用层共享锁（严禁 `os.Getwd()` / `EvalSymlinks` / `time.Local` / 写锁等待）；
  - 落盘 `SessionSnapshot`（5 路径字段 + `State.Custom`）与 `custom` 磁盘缓存零明文邮箱/凭据/`agy-<12hex>`；
  - 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 键对齐；提交时保留既有未跟踪的 `#1`/`#2` `acceptance/` 目录不动。

**架构与关键取舍**：
遵循六边形单向依赖与 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md)：先在 `T01` 冻结 6 套内置主题、显式覆盖标记、新布局/路径配置域与 `ResolveForHost` 单入口；并行推进 JSONC AST 严格校验与非递归 Schema（`T02`）及纯领域路径脱敏/智能压缩/字素工具（`T03`）；在 `T04` 完成 `LayoutIR`、确定性边距收缩、独立 5 级单行降级与全域可行垂直预算后，经 `T05`（ANSI 发射器）第一时间打通首条完整视觉渲染闭环，并与 `T06`（Codex `UiTree` 发射器）和 `T07`（四宿主归一化/无锁翻译/脱敏快照与采集隔离）并行；随后在 `T08` 汇聚 `RenderService`/`PreviewService`/`InspectService`/`DoctorService` 核心编排，并行推进 `T09`（MCP 全生命周期水位与后台同步缺失工作区贯通）、`T10`（Pi 复合状态同步与双向白名单/单调离线）及 `T11`（TUI Studio/Wizard 全层物理视口联动与五语 TUI 词典同步）；最后由 `T12` 收口 CLI `preview --theme` / `inspect` 语言消费、既有 CLI 测试迁移与全量架构门禁（详见 Spec「方案设计」与 [ADR-0011](../../adr/0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md)）。

**界面定稿**：
- 定稿原型：`.spec-dev/2026-12-14-02-visual-layout-themes-and-parity/spec/assets/final-hud-v2-r5.html`（SHA-256 `664b410e1a6ae8d61d8b82c0e95803329a72ab94d567e01fdcb385d99f47b10d`，独立内联单文件无外链）
- 界面约定摘要、组件映射表（6 行）、8 项已知视觉差量与还原要点：`.spec-dev/2026-12-14-02-visual-layout-themes-and-parity/spec/assets/final-hud-v2-r5-mapping.md`

**测试命令**：
- 单个测试：`go test -race -count=1 ./<pkg> -run <TestName>`（TS：`node --test --test-name-pattern "<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./...`
- 受影响范围：本计划新增或修改的 Go/TS 测试文件 + 直接引用被改源文件的包测试 + `go test -race -count=1 ./internal -run TestASTArchitectureBoundaries` + `go test -race -count=1 . -run TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets`
- 全量：`go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 内置主题库、显式覆盖标记、布局/路径配置域与 `ResolveForHost` | — | — | `config.{ThemePreset,ThemeNames,ColorOverrideMask,PathSpec,ResolveForHost}`, `config.LayoutSpec`（6 新字段 + `Path`）, `config.ThemeSpec`（`Name`/`ExplicitName`/`ExplicitColors`/`Capsule`）, `config.Profile.PiPaddingTopExplicit`, `PresetProfile("full")`（R5 三行均衡）, `ValidateProfile`/`ValidateAndCoerceSet`/`DiffProfile`/`Merge`/`Clone` 全覆盖, `hud.{WorkspaceInfo.HomeDir,CanonicalState.{Surface,HeightBudget,NoColor,HasExtensionStatus}}`, `port` 非破坏扩展类型与接口 |
| T02 JSONC AST 容器/叶子 `null` 拒绝、整数等价规范化、非递归 Schema 与 `ConfigService.Get` | T01 | `config.{Profile,LayoutSpec,PathSpec,ThemeSpec,ValidateProfile,DiffProfile}` | `jsonc.Store`（原始 AST 容器/叶子 `null`/错类型/空嵌套 `hostOverrides` 拒绝 + 解码副本 `1.0`/`1e0` 整数规范化 + 工作区剥离 `customSegments` 后直验安全覆盖层）, `schemas/config.schema.json`（非递归 `$defs/hostOverrideProfile`）, `app.ConfigService.Get`（展示副本有效默认值保真，零回流）, 锁定 `hujson` 七组 `Patch -> Pack` 注释归属回归 |
| T03 路径隐私脱敏 `RedactPathSensitive`、四级智能压缩 `FormatSmartPath` 与统一字素工具 | T01 | `config.PathSpec` | `layout.RedactPathSensitive(raw string) (display string, sensitive bool)`, `layout.FormatSmartPath(rawPath, homeDir string, spec config.PathSpec, maxCols int, ascii bool) (display string, sensitive bool)`, `layout.SanitizeSeparator(rawSep string) string`, `layout.TruncateVisible`（统一 1 列确定性规则）, `layout.FormatNoticeLine(rawNotice string, ascii bool, maxCols int) string` |
| T04 `LayoutIR` 扩展、确定性边距收缩、独立 5 级单行降级与全域可行 `ApplyVerticalBudget` | T01, T03 | `config.{Profile,ResolveForHost,ThemeSpec,PathSpec}`, `hud.CanonicalState`, `layout.{RedactPathSensitive,FormatSmartPath,SanitizeSeparator,TruncateVisible}` | `layout.LayoutIR`（`HostWidth`/`ContentWidth`/`PaddingLeft`/`PaddingRight`/`PaddingTop`/`RowGap`/`AlignMode`/`MinGap`/`NoColor`）, `layout.RowNode.MinGap`, `layout.Span.Capsule`, `layout.SpanVisibleWidth`, `layout.ApplyVerticalBudget(ir *LayoutIR, heightBudget, hostReservedLines int, hasVisibleExtensionStatus bool)`, `layout.Builder.Build`（独立 `degradeState` 五级单行降级 + 整行拼接复测 + `renderProject` 隐私门 + `renderDuration` 去噪 + 保留 `FormatMetric` 签名） |
| T05 ANSI 真实外边距/零拆行发射器、`capsule` 精确 `1..4` 列边界与跨平台 `file://` OSC-8 | T01, T03, T04 | `config.ThemeSpec`, `layout.{LayoutIR,SpanVisibleWidth,SanitizeSeparator,TruncateVisible,FormatNoticeLine,Builder}` | `ansi.SanitizeURL(raw string) string`（POSIX/Windows/UNC 百分号编码）, `ansi.Emitter.Emit`（真实左缩进/顶留白/`between|flow`/行级 `MinGap`/`NO_COLOR`/胶囊 `1..4` 列边界/整行复测/零拆行/共用 `FormatNoticeLine`/`HostWidth<0` 空帧）与 `emitter/ansi/emitter_test.go` 真实集成套件 |
| T06 Codex `UiTree` 显式覆写色、4 分类分隔符零漂移、`row(gap>0)` 显式元素与行宽感知裁剪 | T01, T03, T04 | `config.{ThemeSpec,ColorOverrideMask}`, `layout.{LayoutIR,SanitizeSeparator,FormatNoticeLine,TruncateVisible}` | `uitree.resolveColor`（`ExplicitName`/`ColorOverrideMask`）, `uitree.Emitter.Emit`（段内 `gap:0` 保空格、`row(gap>0)` 禁裸字符串合并、4 分类分隔符零漂移、发射阶段 `FormatNoticeLine`、`col.gap=rowGap`、`capsule` `[text]` 降级）, `uitree.enforceLimits(..., effWidth int)`（容器角色整段连带分隔符裁剪、省略号行宽预留、`uniseg` 字素截断） |
| T07 四宿主真实宽度/UTC/原值 CWD、无锁 `MemoryOnlyTranslator`、脱敏快照与采集/SWR 隔离 | T01, T03 | `port.{DisklessNormalizer,MemoryOnlyTranslator,SnapshotCWDVerifier,SessionSnapshot}`, `layout.{RedactPathSensitive,RedactText}` | `{claude,agy,pi,codex}.Normalizer`（取消已知正宽度 `20` 列抬升、Claude `<=0` 返 `-1`、全 UTC `time.ParseInLocation`、去非空 CWD `TrimSpace`、`claude` 实现 `DisklessNormalizer`、`pi` 解析复合字段）, `i18n.EmbedTranslator`（锁外读盘 + `atomic.Pointer` 快照 + 无锁 `MemoryOnlyTranslator`）, `cache.SessionSnapshotStore`（5 路径 + `State.Custom` 脱敏、`absCWD` 本地 `0600` 密钥 HMAC `CWDDigest` + `SnapshotCWDVerifier`、5 秒去重含 4 新字段）, `collector/{git,workspace,custom}` & `app.SWRCoordinator`（非空原值/`absCWD` 共享缓存隔离/`custom` 无工作区禁用与缓存脱敏） |
| T08 `RenderService`、`PreviewService`、`InspectService` 与 `DoctorService` 核心编排 | T01, T02, T04, T05, T06, T07 | `config.ResolveForHost`, `layout.{Builder,ApplyVerticalBudget}`, `ansi.Emitter`, `uitree.Emitter`, `port.{DisklessNormalizer,MemoryOnlyTranslator,SnapshotCWDVerifier,RenderWithMetaUseCase}` | `app.RenderService`（`DetectWidth` 恒传 `0`、单入口解析、垂直预算、`EmitSucceeded`/`HudNormalHeight`/`HudHasNotice`、可写 `absCWD`/`NoWorkspace` 贯通、零盘无应用锁 `RenderFallback` 写时复制 `atomic.Pointer` 32-LRU）, `app.PreviewService`（`ErrWorkspaceConfigInvalid` 保全局 Profile + `req.Theme` + 深路径样例）, `app.InspectService`（`NoWorkspace`/历史相对路径禁借用、端口恒时验签 `CWDDigest`、`EffectiveLocale`）, `app.DoctorService`（Codex payload `name`/`cwd` + `EmitSucceeded` + `app` 层冻结根协议 `isValidUiTreeJSON`） |
| T09 Codex MCP `activeRefs` 水位、降级双检查、缺失工作区隔离与后台同步 `--cwd=` 贯通 | T06, T07, T08 | `app.RenderService`（`PrepareRender`/`RenderFallback`）, `port.BackgroundSyncRequest.NoWorkspace` | `mcp.Options.MaxCachedFrames`, `mcp.Server`（合法 `"null"` 进获胜门并 `Commit()`、`activeRefs` 固定工作槽与满池水位、空闲淘汰同步清理、`degradeFrame` 前后双检查、缺失 `workspace.cwd` 删除 `effEnv["PWD"]`）, `sync.BackgroundTrigger`（`NoWorkspace` 显式 `--cwd=` 不带字面引号、非空传原值）, `cli/sync.go`（`fs.Visit` 区分显式空参不回退 `PWD`） |
| T10 Pi 四元组同步、同步缓存限高与 `visibleWidth` 护栏、双向白名单、单调离线与槽位留白 | T07, T08 | `port.RenderResult.{HudNormalHeight,HudHasNotice}`, `app.RenderService` | `daemon/{protocol,server}.go`（透传 `hudNormalHeight`/`hudHasNotice`、接收侧 5 键环境白名单过滤、非空 CWD 原值保真、单调离线收紧）, `adapters/pi/{state,client,extension}.ts`（SGR 剥离 `hasVisibleText`、四元组与 `layoutGeneration`、同步缓存限高裁剪、`safeTruncate` 宿主 `visibleWidth` 纯文本字素重裁护栏、发送侧 5 键白名单 + `AGENT_HUD_OFFLINE -> offline`） |
| T11 TUI Studio（Section 2/4 与 `inherit`）、Wizard 布局继承、全层物理视口护栏与五语 TUI 词典同步 | T01, T02, T08 | `config.{ThemeNames,DiffProfile,ResolveForHost}`, `jsonc.Store`, `app.PreviewService` | `tui/{theme,modals,studio_forms,studio_layout,preview_dock,studio,wizard}.go`（Section 4 `inherit` + 6 主题作用域重置、Section 2 声明式字段表与重置、`WizardModel` 继承全局 `Layout` 基线、`PreviewDock.CycleCompactTab` 同步 `Format` + `Env` 透传、取消全层硬编码最小钳制与 `16×10` 极小视口降级）, 5 语 `i18n/locales/*.json` 同步全部新增 TUI 键与 `translator_test.go` 必需键门禁 |
| T12 CLI `preview --theme` / `inspect` 语言消费、既有 CLI 测试迁移与全量架构门禁 | T05, T06, T08, T09, T10, T11 | `port.{PreviewRequest.Theme,InspectReport.EffectiveLocale}`, 全部服务与适配器 | `cli/root.go`（`preview --theme <name>` 非法退出码 `2`、`inspect` `--plain`/非 TTY/TUI 消费 `report.EffectiveLocale`）, 迁移 `cli/{render,preview,doctor}_cli_test.go`, 新增 `cli/inspect_cli_test.go`, 五语全量键对齐与 `arch_test.go`/`pi_embed_arch_test.go` 终验 |

---

### 任务 1：内置主题库、显式覆盖标记、布局/路径配置域与 `ResolveForHost`

**交付与验证**：冻结 6 套 R5 TrueColor 内置主题（`default`/`tokyo-night`/`catppuccin-mocha`/`nord`/`minimal-mono`/`capsule`，默认保留全高 `█░` 与 ` │ ` 并兼容 `ascii`/`blocks`/`squares`/自定义 glyph）、可比较 10 槽 `ColorOverrideMask`、`LayoutSpec` 6 新字段 + `PathSpec`（指针区分未设与显式 `0`）、单入口 `ResolveForHost`（记录 `PiPaddingTopExplicit` 后清空 `HostOverrides`）、R5 三行均衡 `full` 预设（`narrow.hideSegments=["environment","session"]`），以及全量新字段的存在性校验、合并、深拷贝、最小化 `DiffProfile` 和非破坏 `hud`/`port` 扩展。对应 ADDED Requirement 2（配置域与单入口解析）、MODIFIED Requirement 3（三行均衡预设）与 MODIFIED Requirement 6（配置域校验/合并/Diff，覆盖显式零边距保真与非法范围拒绝）。

**文件**：
- 创建：`internal/domain/config/themes.go`、`internal/domain/config/phase3_config_test.go`
- 修改：`internal/domain/config/profile.go`、`internal/domain/config/presets.go`、`internal/domain/config/validate.go`、`internal/domain/config/merge.go`、`internal/domain/config/diff.go`、`internal/domain/hud/state.go`、`internal/port/inbound.go`、`internal/port/outbound.go`
- 测试：`internal/domain/config/phase3_config_test.go`、`internal/arch_test.go`

**接口**：
- 消费：—
- 产出：
  - `config.ThemeNames() []string`（顺序：`["default", "tokyo-night", "catppuccin-mocha", "nord", "minimal-mono", "capsule"]`）
  - `config.ThemePreset(name string) (ThemeSpec, bool)`（6 套 R5 TrueColor 调色板，`capsule` 置 `Capsule: true`，默认空轨复用 `Separator` 槽）
  - `config.ColorOverrideMask`（值类型可比较 10 槽掩码，`Has(slot string) bool` / `Set(slot string)` / `Any() bool`，纯槽位名查询，零导入 `domain/layout`）
  - `config.PathSpec{Style string; Depth *int; MaxLength *int}`（`style`: `basename|tail|fish|full`，`depth`: `1..10`，`maxLength`: `8..120`）
  - `config.LayoutSpec` 新增 `PaddingLeft *int`（`0..20`）、`PaddingRight *int`（`0..20`）、`PaddingTop *int`（`0..4`）、`RowGap *int`（`0..2`）、`AlignMode string`（`"between"|"flow"`）、`MinGap *int`（`1..16`）、`Path PathSpec`
  - `config.ThemeSpec` 新增 `Name string`、`ExplicitName bool`（`json:"-"`）、`ExplicitColors ColorOverrideMask`（`json:"-"`）、`Capsule bool`（`json:"-"`）
  - `config.Profile.PiPaddingTopExplicit bool`（`json:"-"`）与 `config.ResolveForHost(base Profile, hostID string) Profile`（按 `preset → global → workspace → hostOverride` 单次展开，记录 `PiPaddingTopExplicit = hostOverrides["pi"].Layout.PaddingTop != nil` 后清空 `HostOverrides = nil`）
  - `config.PresetProfile("full")`：Row1 `Left:[status,model,context,project,git] Right:[duration,cost]`、Row2 `Left:[quota,cache,tokens] Right:[speed]`、Row3 `Left:[tools,agents,tasks,mcp] Right:[environment,session]`，`Narrow.HideSegments: ["environment", "session"]`；`Theme.Name`/`Separator`/`Colors` 保持零值由 `EffectiveTheme()` 填充
  - `hud.WorkspaceInfo.HomeDir string`（`json:"-"`）、`hud.CanonicalState.{Surface string, HeightBudget int, NoColor bool, HasExtensionStatus bool}`（均 `json:"-"`）
  - `port.PreviewRequest.Theme string`、`port.PreparedRender.{EmitSucceeded bool, HudNormalHeight int, HudHasNotice bool}`、`port.RenderResult.{EmitSucceeded bool, HudNormalHeight int, HudHasNotice bool}`、`port.InspectReport.EffectiveLocale string`、`port.BackgroundSyncRequest.NoWorkspace bool`、`port.SessionSnapshot.{CWDDigest string, CWDWasRedacted bool, TranscriptPathRedacted bool, NoWorkspace bool}`、`port.DisklessNormalizer`、`port.MemoryOnlyTranslator`、`port.SnapshotCWDVerifier`

- [x] **步骤 1：写失败测试**
  - `internal/domain/config/phase3_config_test.go`：
    - `TestBuiltinThemesSixPalettesAndExplicitOverrideMask`：验证 6 套内置主题调色板、空轨复用 `Separator`、`capsule.Capsule==true`；验证默认 `PresetProfile("full").EffectiveTheme()` 的 `ExplicitName==false && !ExplicitColors.Any()`；显式设置 `theme.name="default"` 时 `ExplicitName==true`；显式设置与默认色同值的 `theme.colors.model="#7aa2f7"` 时仅 `ExplicitColors.Has("model")==true` 其余槽为 `false`。
    - `TestResolveForHostSingleEntryAndCLIOverridePrecedence`：全局 `theme.colors.model="#FF5500"` + `hostOverrides.codex.theme.name="capsule"` + `hostOverrides.pi.layout.paddingTop=1`，调用 `ResolveForHost(p, "codex")` 后再叠加 CLI `theme.name="nord"`，断言 `HostOverrides == nil`、二次调用幂等、最终 `Theme.Name=="nord"` 且 `Colors.Model=="#FF5500"`；调用 `ResolveForHost(p, "pi")` 断言 `PiPaddingTopExplicit==true`。
    - `TestLayoutAndPathValidationMergeDiffZeroPreservation`：验证全局 `horizontalPadding=4` + 工作区 `paddingLeft=0` 合并后 `paddingLeft==0`（非 nil）、`DiffProfile` 对显式 `0` 产出 Set 操作、往返 `CloneProfile`/`isEmptyProfile` 无损；拒绝 `path.depth=0`、`path.maxLength=7`、`paddingLeft=21`、`paddingTop=5`、`rowGap=3`、`minGap=0`、`alignMode="center"`、`theme.name="unknown"`；验证 `ValidateAndCoerceSet` 白名单覆盖全部新路径；验证 `PresetProfile("full")` 三行右锚点与 `narrow.hideSegments=["environment","session"]`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/domain/config -run "TestBuiltinThemes|TestResolveForHost|TestLayoutAndPathValidation"`
  预期：编译/断言失败（`ThemePreset`、`ColorOverrideMask`、`ResolveForHost`、`PathSpec` 与新 `LayoutSpec` 字段尚未定义）。

- [x] **步骤 3：最小实现**
  - 新建 `internal/domain/config/themes.go`，按 `final-hud-v2-r5` 调色板定义 6 套 R5 TrueColor 主题、`ThemeNames()`、`ThemePreset(name)` 与值类型 `ColorOverrideMask`（绝不导入 `domain/layout`）。
  - 扩展 `profile.go`（`PathSpec`、`LayoutSpec` 6 字段、`ThemeSpec` 新字段、`DefaultTheme()` 对齐 R5 `default` 调色板、`EffectiveTheme()` 填充所选主题并记录 `ExplicitName`/`ExplicitColors`、`ResolveForHost`、`PiPaddingTopExplicit`、有效边距/路径 helper）；同步更新 `presets.go`、`validate.go`（含 `barStyle="squares"` 与全部新字段范围/白名单/coerce）、`merge.go`、`diff.go`（含 `diffOptInt` 对 `*int` 显式 `0` 保真与 `isEmptyProfile` 覆盖全部新字段，忽略 `json:"-"` 标记）。
  - 扩展 `internal/domain/hud/state.go`、`internal/port/inbound.go` 与 `internal/port/outbound.go` 非破坏新字段与可选端口接口。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/domain/config ./internal/domain/hud ./internal -run "TestBuiltinThemes|TestResolveForHost|TestLayoutAndPathValidation|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，`TestASTArchitectureBoundaries` 零违规，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T01): add built-in themes, ColorOverrideMask, layout/path config model, ResolveForHost, and ports"`

红转绿记录：先行红绿 | `TestBuiltinThemesSixPalettesAndExplicitOverrideMask`, `TestResolveForHostSingleEntryAndCLIOverridePrecedence`, `TestLayoutAndPathValidationMergeDiffZeroPreservation` | 红：`ThemeNames`/`ThemePreset`/`ColorOverrideMask`/`ResolveForHost`/新配置字段尚未定义 | 绿：`feat(T01)`（68 tests in config/hud/internal + `TestASTArchitectureBoundaries` + `go vet` 全通过）

---

### 任务 2：JSONC AST 容器/叶子 `null` 拒绝、整数等价规范化、非递归 Schema 与 `ConfigService.Get`

**交付与验证**：在 `jsonc.Store` 原始 `hujson.Value` AST 阶段实现与非递归 Schema 100% 一致的存在性校验（拒绝父容器对象与新增叶子显式 `null`/错类型、空枚举字符串、`hostOverrides.<host>` 内任意 `"hostOverrides"` 键含 `{}`/`null`，并在标准化解码副本上将 `1.0`/`1e0` 等价整数规范化为十进制整数 token、原 CST 不动；剥离工作区 `customSegments` 后直验原始安全覆盖层）；同步非递归 `$defs/hostOverrideProfile` Schema；确保 `ConfigService.Get` 在展示副本上补齐有效 `Theme`/`Layout` 默认值且零回流；锁定 `hujson@cb690bbf4833` 七组 `Patch -> Pack` 注释归属字节契约。对应 MODIFIED Requirement 6 Scenario（存储/Schema/`config get` 部分）与 MODIFIED Requirement 7（`hujson` 七组注释归属契约）。

**文件**：
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`、`internal/app/config_service.go`、`schemas/config.schema.json`
- 测试：`internal/adapter/outbound/storage/jsonc/store_test.go`、`internal/app/config_service_test.go`

**接口**：
- 消费：`config.{Profile,LayoutSpec,PathSpec,ThemeSpec,ValidateProfile,DiffProfile}`（T01）
- 产出：
  - `jsonc.Store` AST 预校验（`validateRawJSONCAST` + 解码副本精确整数规范化，不改原 CST）
  - `schemas/config.schema.json`（含全部 `#3` 字段约束与非递归 `$defs/hostOverrideProfile`）
  - `app.ConfigService.Get(cwd, dotPath string) (string, error)`（在展示副本上补齐有效 `Theme` 与 `Layout` 默认值，绝不回流至合并/显式标记推断）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/jsonc/store_test.go`：
    - `TestStoreASTRejectsContainerAndLeafNullsEmptyNestedAndNormalizesIntegralFloats`：验证合法等价整数 `paddingLeft: 1.0`、`minGap: 1e0` 解码为精确 `1` 且原 CST 注释无损；拒绝 `path.depth: 0`、`path.depth: 1.5`、`path.depth: null`、`layout.path: null`、`hostOverrides: null`、`hostOverrides.pi: null`、`alignMode: ""`、`hostOverrides.pi.hostOverrides: {}`、`hostOverrides.pi.hostOverrides: null`；验证剥离工作区 `customSegments` 后直接校验原始安全覆盖层；同时校验 `schemas/config.schema.json` 非递归 `$defs/hostOverrideProfile` 与运行时判定 100% 一致。
    - `TestStoreHujsonPatchPackSevenCommentOwnershipCases`：对锁定 `hujson` 七组样例删除 `/theme/name` 后执行真实 `Patch -> Pack` 字节断言：① `"name":"nord" /* c */}`（保留）、② `"name":"nord" /* c */\n}`（保留）、③ `"name":"nord" /* c */,`（删除）、④ `"name":"nord", /* c */ "colors":{}`（保留）、⑤ `"name":"nord", // c\n`（删除）、⑥ `"name":"nord", /* c */\n\n"colors":{}`（删除）、⑦ `"name":"nord" /* c */\n\n}`（删除），并覆盖删除 `hostOverrides.codex` 最后一个字段移除空宿主块同时 100% 保留文件头、兄弟字段与空行分隔父块 `//` 注释。
  - `internal/app/config_service_test.go`：
    - `TestConfigServiceGetDefaultThemeAndLayoutWithoutPollutingExplicitMask`：空全局配置下 `config get theme.colors.model` 与 `config get layout.paddingLeft` 返回有效默认值（退出码 `0`）且底层 `LoadEffective` 的 `ExplicitName==false && !ExplicitColors.Any()` 未被污染。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/app -run "TestStoreASTRejects|TestStoreHujsonPatchPackSeven|TestConfigServiceGetDefaultThemeAndLayout"`
  预期：断言失败（`layout.path: null`/`hostOverrides.pi: null`/`hostOverrides.pi.hostOverrides: {}` 未被 AST 拒绝、`paddingLeft: 1.0` 直接解码 `*int` 报错、空配置 `config get theme.colors.model` 返回空字符串）。

- [x] **步骤 3：最小实现**
  - 在 `internal/adapter/outbound/storage/jsonc/store.go` 增加 `hujson.Value` 原始 AST 校验函数：检查容器对象类型（`layout`/`layout.narrow`/`layout.path`/`theme`/`theme.colors`/`hostOverrides`/`hostOverrides.<host>` 及其内嵌容器）、新增叶子 `null`/错类型/空枚举、禁止 `hostOverrides.<host>` 内任意 `"hostOverrides"` 键；对新增整数字段在标准化解码副本上验证精确数学整数（拒绝 `1.5` 与溢出）并将 `1.0`/`1e0` 规范化为十进制整数 token（保持原 CST 不动）；工作区剥离 `customSegments` 后直验原始安全覆盖层。
  - 更新 `schemas/config.schema.json`：定义全部新字段范围/枚举及非递归 `$defs/hostOverrideProfile`。
  - 更新 `internal/app/config_service.go` `Get`：在展示副本上补齐有效 `Theme`（`Name`/`Icons`/`Separator`/`Colors`）与 `Layout`（`PaddingLeft`/`PaddingRight`/`PaddingTop`/`RowGap`/`AlignMode`/`MinGap`/`Path`）默认值，仅用于该次 `Get` 序列化查询。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/app -run "TestStoreASTRejects|TestStoreHujsonPatchPackSeven|TestConfigServiceGetDefaultThemeAndLayout" && go vet ./...`
  预期：全部通过，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T02): enforce JSONC AST strict validation, integral normalization, non-recursive schema, and ConfigService.Get defaults"`

红转绿记录：先行红绿 | `TestStoreASTRejectsContainerAndLeafNullsEmptyNestedAndNormalizesIntegralFloats`, `TestStoreHujsonPatchPackSevenCommentOwnershipCases`, `TestConfigServiceGetDefaultThemeAndLayoutWithoutPollutingExplicitMask` | 红：容器/叶子 `null` 与空嵌套未拒、`1.0`/`1e0` 解码失败、工作区原始覆盖层未直验、schema 仍用 `$ref: "#"`、`ConfigService.Get` 缺默认主题/布局 | 绿：`feat(T02)`（48 tests in jsonc/app + `go vet` 全通过）

---

### 任务 3：路径隐私脱敏 `RedactPathSensitive`、四级智能压缩 `FormatSmartPath` 与统一字素工具

**交付与验证**：在纯领域层（零 `os`/`net/url`/`adapter` 导入）交付专用无长度截断/保连续空格的路径脱敏函数 `RedactPathSensitive`、先识别跨平台路径类型（POSIX/Windows 盘符/UNC/盘符相对）与原始非根 `$HOME -> ~` 归属再做脱敏与逐级左至右停止四级压缩的 `FormatSmartPath`、剥离首部零宽组合/VS16/ZWJ/肤色修饰符的 `SanitizeSeparator`、统一 1 列确定性截断 `TruncateVisible`（双宽字素回退省略号绝不返空串），以及双发射器共用的原始 `Notice` 格式化函数 `FormatNoticeLine`。对应 ADDED Requirement 1（纯领域部分）与 ADDED Requirement 2（1 列统一截断契约）。

**文件**：
- 创建：`internal/domain/layout/path.go`、`internal/domain/layout/path_test.go`、`internal/domain/layout/width_test.go`
- 修改：`internal/domain/layout/redact.go`、`internal/domain/layout/sanitize.go`、`internal/domain/layout/width.go`、`internal/domain/layout/ir.go`
- 测试：`internal/domain/layout/path_test.go`、`internal/domain/layout/redact_test.go`、`internal/domain/layout/width_test.go`

**接口**：
- 消费：`config.PathSpec`（T01）
- 产出：
  - `layout.RedactPathSensitive(raw string) (display string, sensitive bool)`（剥离控制/转义序列并检测替换邮箱/凭据/Token/`agy-<12hex>`，绝不做 48 列截断、绝不折叠或修剪合法连续空格）
  - `layout.FormatSmartPath(rawPath, homeDir string, spec config.PathSpec, maxCols int, ascii bool) (display string, sensitive bool)`（严格顺序：先在原始未脱敏路径组件上识类型与非根 `HomeDir -> ~` 归属 → 用 `RedactPathSensitive(rawPath)` 覆盖原始完整路径判 `sensitive` → 若敏感则对 `~` 后剩余组件脱敏 → 执行 4 风格 `basename|tail|fish|full` + 逐级左至右停止 L0→L1→L2→L3→L4 字素簇压缩）
  - `layout.SanitizeSeparator(rawSep string) string`（先 `SanitizeText`，再剥离首部零宽组合/VS16/ZWJ/肤色修饰符）
  - `layout.TruncateVisible(s string, maxCols int, ellipsis string) string`（`ellW >= maxCols` 时优先留可纳首字素如 `"Alpha" -> "A"`，不可纳如 `"中"`/2 列 Emoji 且 `ellW <= maxCols` 返 `ellipsis`）
  - `layout.FormatNoticeLine(rawNotice string, ascii bool, maxCols int) string`（清洗原始 `Notice`，为空返 `""`，否则拼 `"⚠ "`/`"! "` 前缀并在 `maxCols > 0` 时调用 `TruncateVisible`）

- [x] **步骤 1：写失败测试**
  - `internal/domain/layout/path_test.go`：
    - `TestFormatSmartPathFourStylesCrossPlatformGuardsAndPrivacy`（直译 ADDED Requirement 1 Scenario 1 纯领域部分）：验证 `HomeDir="/Users/maverick"`（及 `""`/`"/"`/`"D:\\"`/`"\\\\server\\share\\"`/`"/Users/a@example.com"` 边界）下：① `/Users/maverick/workspace/项目中心/.worktrees/MDM`（49 列）`fish(24)->"~/w/项/.w/MDM"`（13 列）、`tail(2,24)->".worktrees/MDM"`（14 列）、`basename->"MDM"`、`full(40, 40/16/10/6)` 依次产出 L0(35)→L1(13)→`~/…/MDM`→`…/MDM` 且 `sensitive==false`；② `/Users/maverick2/repo/MDM` 及全部根 `HomeDir` 绝不误替 `~`；③ 58 列长目录 `maxLength=16 -> "very-long-servi…"`（16 列，`sensitive==false`）；④ `D:\work\apps\MDM`、`\\server\share\apps\MDM`、`D:rel\repo` 锚点与非绝对守卫；⑤ `/tmp/a  b/#x?y/100%done` 保留连续双空格且 `sensitive==false`；⑥ `/tmp/dev@example.com/repo` `sensitive==true` 且邮箱掩码；⑦ `HomeDir="/Users/a@example.com"` 下 `/Users/a@example.com/repo` 在 `full(24)`/`fish(24)` 均得 `"~/repo"`，而 `/Users/b@example.com/repo` 分别得 `"/Users/***/repo"` 与 `"/U/***/repo"`（绝不误得 `~/repo`，两者 `sensitive==true`）。
  - `internal/domain/layout/width_test.go` & `redact_test.go`：
    - `TestTruncateVisibleOneColumnDeterministicAndSanitizeSeparator`：验证 `TruncateVisible` 于 `1` 列 `"A"->"A"`、`"Alpha"->"A"`、`"中"->"…"`（ASCII `"."`）、2 列组合 Emoji `->"…"`（零空串）；验证 `SanitizeSeparator("\uFE0F|") == "|"` 使 `MeasureVisibleWidth("⚠" + sep + "1s") == 4`；验证 `FormatNoticeLine("Config error...", false, 8)` 宽 `<= 8`、`maxCols=1` 宽 `<= 1`、纯 ANSI 空白返 `""`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/domain/layout -run "TestFormatSmartPathFourStyles|TestTruncateVisibleOneColumn"`
  预期：编译/断言失败（`FormatSmartPath`、`RedactPathSensitive`、`SanitizeSeparator`、`FormatNoticeLine` 尚未定义；`TruncateVisible("中", 1, "…")` 返回空串）。

- [x] **步骤 3：最小实现**
  - 在 `redact.go` 新增 `RedactPathSensitive(raw string) (string, bool)`（保留既有 `RedactText`/`RedactSensitive` 不变）。
  - 在 `sanitize.go` 新增 `SanitizeSeparator(rawSep string) string`；在 `width.go` 更新 `TruncateVisible` 1 列回退 `ellipsis` 逻辑；在 `ir.go` 新增 `FormatNoticeLine`。
  - 新建 `path.go` 实现 `FormatSmartPath`（跨平台类型与锚点识别 → 原始组件非根 `$HOME -> ~` 归属 → `RedactPathSensitive` 判定与脱敏 → 4 风格与逐级左至右停止 L0–L4 压缩，隐藏目录保 `.` + 次字素簇，零导入 `os`/`net/url`）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/domain/layout ./internal -run "TestFormatSmartPathFourStyles|TestTruncateVisibleOneColumn|TestRedactSensitive|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，`TestASTArchitectureBoundaries` 零违规，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T03): add RedactPathSensitive, cross-platform FormatSmartPath, SanitizeSeparator, FormatNoticeLine, and unified 1-col TruncateVisible"`

红转绿记录：先行红绿 | `TestFormatSmartPathFourStylesCrossPlatformGuardsAndPrivacy`, `TestTruncateVisibleOneColumnDeterministicAndSanitizeSeparator` | 红：`RedactPathSensitive`/`FormatSmartPath`/`SanitizeSeparator`/`FormatNoticeLine` 尚未定义 | 绿：`feat(T03)`（20 tests in layout/internal + `TestASTArchitectureBoundaries` + `go vet` 全通过）

---

### 任务 4：`LayoutIR` 扩展、确定性边距收缩、独立 5 级单行降级与全域可行 `ApplyVerticalBudget`

**交付与验证**：在纯领域层完成 `LayoutIR` 几何/对齐/`NoColor` 字段与 `RowNode.MinGap` / `Span.Capsule` / `SpanVisibleWidth` 扩展；在 `Builder.Build` 落地 `HostWidth <= 20` 归零与 `> 20` 确定性较大侧递减（等值先减 `padR`）边距收缩、独立 `degradeState` 五级单行渐进降级（L1 `>=8` 底线与 L2 触发例外、L3 `min(wide,narrow)` 单调缩柱不破坏 `FormatMetric` 签名、L4 剥次要明细、L5a 低优淘汰、L5b 通用超宽保护 `speed`、L5c 核心段按最低可辨识宽度可行淘汰/分配 + 整行拼接复测防跨段字素超宽）、`renderProject` 接入智能路径与隐私门、`renderDuration` 隐藏 `<=0s` 且 `1..59s -> Ns`、`status`/`model` 标 `Capsule`；实现全域可行双约束 `ApplyVerticalBudget`（`bodyRows==0` 前置归零、`hudCapacity = max(0, targetMax - extRows)`）。对应 ADDED Requirement 1 Scenario 2、MODIFIED Requirement 3（纯 IR 部分）并同步迁移纯领域测试 `builder_test.go` / `polish_fixes_test.go`（零 `adapter` 导入）。

**文件**：
- 修改：`internal/domain/layout/ir.go`、`internal/domain/layout/metric.go`、`internal/domain/layout/segments.go`、`internal/domain/layout/builder.go`
- 测试：`internal/domain/layout/builder_test.go`、`internal/domain/layout/polish_fixes_test.go`、`internal/domain/layout/phase3_layout_test.go`（新建纯 IR 测试，严禁导入 `adapter`）

**接口**：
- 消费：`config.{Profile,ResolveForHost,ThemeSpec,PathSpec}`（T01）、`layout.{RedactPathSensitive,FormatSmartPath,SanitizeSeparator,TruncateVisible}`（T03）
- 产出：
  - `layout.LayoutIR` 新增 `HostWidth, ContentWidth, PaddingLeft, PaddingRight, PaddingTop, RowGap, MinGap int`、`AlignMode string`、`NoColor bool`
  - `layout.RowNode.MinGap int`、`layout.Span.Capsule bool`、`layout.SpanVisibleWidth(sp Span) int`
  - `layout.ApplyVerticalBudget(ir *LayoutIR, heightBudget, hostReservedLines int, hasVisibleExtensionStatus bool)`
  - `layout.Builder.Build(state hud.CanonicalState, profile config.Profile, widthBudget int) LayoutIR`（`widthBudget < 0` 返回空 IR；`widthBudget == 0` 视作无横向限制；`widthBudget > 0` 严格单行零溢出）
  - 保留 `layout.FormatMetric` 既有导出签名不变（新增内部 `formatMetricEx(..., compactBars, omitExtra bool)`）

- [x] **步骤 1：写失败测试**
  - `internal/domain/layout/phase3_layout_test.go`（严格纯 `domain` 导入）：
    - `TestBuilderWideRow1DynamicPathBudgetAndL2GitTrigger`（直译 ADDED Requirement 1 Scenario 2）：`style="full", maxLength=40, breakpoint=80, pad=2/2, minGap=4`，路径 28 列 + `(+2)` 5 列 + `siblingW=90`；在 `140`/`112`/`98` 列构建 Row 1 IR，断言 `140` 列得完整 28 列、`112` 列停在 `~/w/c/apps/MDM`（14 列）且保留完整 Git `[!4] +12 -3`、`98` 列守 8 列底线触发 L2 紧缩 Git 为 `⎇ feat/layout*` 后重跑 L1 停在 `~/w/c/apps/MDM`（总宽 `93 <= 94`）。
    - `TestBuilderMarginShrinkDeterministicAndExtremeNarrowCoreAllocation`（直译 MODIFIED Requirement 3 Scenario 1 纯 IR 部分）：验证 `2/2` 在 `21/22/23/24/100` 列收敛为 `1/0, 1/1, 2/1, 2/2, 2/2`、`6/1` 在 `24/100` 列收敛为 `3/1` 与 `6/1`（`ContentWidth=20/93`）；极窄 `1/2/8/10/12/13/16` 列与 `45` 列核心段可行分配零溢出零拆行；`widthBudget == -1` 输出空 IR；整行拼接 `⚠` + `"\uFE0F|"` + `1s` 于 `4` 列不超宽。
    - `TestBuilderFiveLanguages80ColFourBucketsL5bAnd76ColCacheBoundary`（直译 MODIFIED Requirement 3 Scenario 2 纯 IR 部分）：80 列满载 3 行状态（`tokens=12345`, `CacheRatio={HasPct:true, UsedPct:100}`, Agy 4×100%, 实测 `68 tok/s` & 估算 `~68 tok/s`）× 5 语 + `metrics.default.{barWidth:2, narrowBarWidth:20}` 变体，断言 `en`(65/66)、`zh-CN`/`zh-TW`/`ko`(73/74) 与全 5 语 2 格变体（含日文 74/75）提前停止保主柱（绝不反向扩大），日文默认 5 格触发 L5b 降至 71/72 并保留 `minGap=4` 与 `speed`；边界用例 `en` + 全局 `barWidth=2` + `tokens=100` + `CacheRatio={HasPct:true, UsedPct:1}` + 实测 `68 tok/s` 在 `76 <= 76` 列提前停止保 `cache`。
    - `TestApplyVerticalBudgetSevenBoundariesAndDurationDenoise`（直译 MODIFIED Requirement 3 Scenario 3）：验证全部 7 组垂直边界（① 24 行 `top=1,gap=1`+Notice -> 4 行；② 24 行 `top=1,gap=0`+Notice+ext -> 2 正文+Notice+ext；③ Pi footer 24 行 1 行 minimal `top=0` + ext -> Row 0 + ext；④⑤ H=7 / H=4 纯 Notice + ext -> `hudCapacity=0` 清空 HUD 仅留 ext；⑥ `reserved=6` 下 H=12 无 Notice 保 3 正文、H=12 含 Notice 保 2 正文+Notice、H=8 含 Notice 保 Row 0+Notice；⑦ H=24 纯 Notice 前置归零 `PaddingTop=0` 仅占 1 行）+ 参数化全域可行不变量扫测；验证 `DurationSec=0` 隐藏、`1/45` 显示 `1s/45s`、`60` 显示 `1m` 且 `ResetInSec=45` 不受影响。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/domain/layout -run "TestBuilderWideRow1Dynamic|TestBuilderMarginShrink|TestBuilderFiveLanguages80Col|TestApplyVerticalBudgetSeven"`
  预期：编译/断言失败（`LayoutIR` 新字段与 `ApplyVerticalBudget` 未定义，旧 `Builder` 未执行 5 级独立降级与确定性边距收缩）。

- [x] **步骤 3：最小实现**
  - 扩展 `ir.go`（`LayoutIR`/`RowNode.MinGap`/`Span.Capsule`/`SpanVisibleWidth`）。
  - 在 `metric.go` 新增内部 `formatMetricEx`（保持 `FormatMetric` 签名，窄屏与 L3 统一 `min(wideCells, narrowCells)`）。
  - 更新 `segments.go`：`renderProject` 接 `FormatSmartPath` 与 `sensitive` 隐私门（敏感时发 `SpanText` 关闭 `SpanLink`）；`renderDuration` 隐藏 `<=0s`、`1..59s -> Ns`；`status`/`model` 在 `theme.Capsule` 下设 `Span.Capsule=true`。
  - 重构 `builder.go`：确定性边距收缩、独立 `degradeState` 五级单行降级（L1→L2→L3→L4→L5a/b/c + `SanitizeSeparator` + 整行纯文本 `MeasureVisibleWidth` 复测护栏）、`ApplyVerticalBudget`（`bodyRows==0` 前置归零 + 双约束 `hudCapacity`）。
  - 同步迁移 `builder_test.go`、`polish_fixes_test.go` 的 `renderPlainRows` 辅助函数与单行断言（零 `adapter` 导入）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/domain/layout ./internal -run "Test|TestASTArchitectureBoundaries" && go vet ./...`
  预期：`internal/domain/layout` 全部单测（含迁移后的旧测试与 `metric_test.go`）及 `TestASTArchitectureBoundaries` 全绿，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T04): extend LayoutIR, deterministic margin shrink, 5-level single-line degradation, and ApplyVerticalBudget"`

红转绿记录：先行红绿 | `TestBuilderWideRow1DynamicPathBudgetAndL2GitTrigger`, `TestBuilderMarginShrinkDeterministicAndExtremeNarrowCoreAllocation`, `TestBuilderFiveLanguages80ColFourBucketsL5bAnd76ColCacheBoundary`, `TestApplyVerticalBudgetSevenBoundariesAndDurationDenoise` | 红：`LayoutIR` 几何字段/`Span.Capsule`/`RowNode.MinGap`/`ApplyVerticalBudget` 尚未定义 | 绿：`feat(T04)`（39 tests in layout/internal + `TestASTArchitectureBoundaries` + `go vet` 全通过）

---

### 任务 5：ANSI 真实外边距/零拆行发射器、`capsule` 精确 `1..4` 列边界与跨平台 `file://` OSC-8

**交付与验证**：打通第一条完整视觉渲染闭环（`config.ResolveForHost -> layout.Builder -> ansi.Emitter`）：在 `ansi/sanitizer.go` 实现 POSIX/Windows/UNC 跨平台 `file://` URI 百分号编码（非法控制符/相对路径降级纯文本）；重构 `ansi/emitter.go` 真实输出 `PaddingTop` 空行、`RowGap` 空行、`PaddingLeft` 左缩进（行末无未着色尾随空格）、`between`/`flow` 与行级 `RowNode.MinGap`、`NO_COLOR`/`TERM=dumb` 零 SGR、`capsule` 精确 `1..4` 列边界（共用 `SpanVisibleWidth` 与 `layout.TruncateVisible` 废除旧分歧截断）、共用 `SanitizeSeparator`/`FormatNoticeLine`、`HostWidth < 0` 空帧及整行拼接可见宽复测护栏，彻底废除单行超宽拆行。对应 ADDED Requirement 1 Scenario 1（ANSI 侧）、ADDED Requirement 2 Scenarios 1 & 2、MODIFIED Requirement 3 Scenarios 1 & 2（真实 `Builder -> ANSI` 集成测试）。

**界面还原**：
- 定稿屏与状态：`final-hud-v2-r5.html` 的 Claude/Agy/Pi 宽屏 `140` 列 & 窄屏 `80` 列、运行态与配置降级 `Notice` 态、全部 6 套主题与 4 种路径风格；
- 组件映射行：`final-hud-v2-r5-mapping.md` 第 1 行（外边距、顶部留白与对齐壳）、第 2 行（6 套内置主题与胶囊徽章）、第 3 行（动态 4 级路径智能压缩段）、第 4 行（三行均衡与 5 级单行降级）；
- 还原要点：默认 `2/2/top=1/rowGap=0/between/minGap=4`、全高 `█░` + ` │ `、空轨复用 `separator` 槽、每行可见宽严格 `<= HostWidth` 且行末无未着色尾随空格（遵循映射表 8 项已登记视觉差量）。

**文件**：
- 修改：`internal/adapter/outbound/emitter/ansi/sanitizer.go`、`internal/adapter/outbound/emitter/ansi/emitter.go`
- 创建：`internal/adapter/outbound/emitter/ansi/emitter_test.go`
- 测试：`internal/adapter/outbound/emitter/ansi/emitter_test.go`

**接口**：
- 消费：`config.ThemeSpec`（T01）、`layout.{LayoutIR,SpanVisibleWidth,SanitizeSeparator,TruncateVisible,FormatNoticeLine,Builder}`（T03, T04）
- 产出：
  - `ansi.SanitizeURL(raw string) string`（支持 POSIX `file:///tmp/a%20%20b/%23x%3Fy/100%25done`、Windows `file:///D:/work/repo`、UNC `file://server/share/apps/MDM`；盘符相对 `D:rel\repo` 与含控制字符返回 `""`）
  - `ansi.Emitter.Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error)`（保持 `port.TargetEmitter` 签名）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/emitter/ansi/emitter_test.go`：
    - `TestANSISanitizeURLCrossPlatformPercentEncodingAndPrivacyGuard`（直译 ADDED Requirement 1 Scenario 1 ANSI 侧）：验证 POSIX 双空格/`#`/`?`/`%`、Windows `D:\work\apps\MDM`、UNC `\\server\share\apps\MDM` 编码正确；`D:rel\repo`、控制符及 `sensitive==true` 邮箱路径绝不输出 OSC-8。
    - `TestANSISixThemesCustomGlyphsAndCapsuleExact1To4ColBoundaries`（直译 ADDED Requirement 2 Scenarios 1 & 2 ANSI 侧）：验证 6 套主题输出 R5 TrueColor SGR、默认 `█░` + ` │ `、`blocks`/`squares`/`ascii` 兼容；验证 `capsule` 主题下 `"A"`/`"中"`/`"Alpha"`/2 列组合 Emoji 于 `rem=1/2/3/4/100` 在彩色 ANSI、`NO_COLOR=1`、`TERM=dumb` 下的精确输出、`\x1b[0m` 闭合与零空串。
    - `TestANSIRealBuilderMarginsSingleLineAndFiveLanguages80Col`（直译 MODIFIED Requirement 3 Scenarios 1 & 2 真实 `Builder -> ANSI` 集成）：验证 `100` 列默认 `2/2`（顶空行 1、左缩进 2、行宽 `<= 98`、行末无未着色尾随空格）与非对称 `6/1`（左缩进 6、行宽 `<= 99`）、`21/22/23/24` 列收缩、极窄 `1..16` 列与 `45` 列零拆行零超宽、`HostWidth=-1` 输出空字节流、80 列五语 4×100% + 实测/估算 `speed`（含 76 列 `cache=1%` 边界）零拆行、手工 `IR(ContentWidth=0, widthBudget=8)` 与常规 `Notice` 统一裁剪至 `<= 8` 列、跨段 `⚠` + `"\uFE0F|"` + `1s` 于 `4` 列整行复测 `<= 4`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/emitter/ansi -run "TestANSISanitizeURL|TestANSISixThemes|TestANSIRealBuilder"`
  预期：断言失败（旧 `ansi.Emitter` 存在超宽拆行、无 `PaddingLeft`/`PaddingTop` 输出、无 `capsule` 渲染、`1` 列截断返回 `"…"` 与 `Builder` 分歧、未支持 Windows/UNC `file://` 百分号编码）。

- [x] **步骤 3：最小实现**
  - 更新 `ansi/sanitizer.go`：`SanitizeURL` 基于 `net/url` 实现 POSIX/Windows/UNC `file://` 百分号编码并拒控制字符/非绝对路径。
  - 重构 `ansi/emitter.go`：前置 `ir.HostWidth < 0 || widthBudget < 0` 空帧守卫；按 `PaddingTop`/`RowGap` 输出空行；按 `PaddingLeft` 缩进且不输出未着色右填充；支持 `between`（行级 `RowNode.MinGap`）与 `flow`（`SanitizeSeparator`）；实现 `capsule` 精确 `1..4` 列规则与 `NO_COLOR`/`TERM=dumb` `[text]` 降级；委托统一 `layout.TruncateVisible` 与 `layout.FormatNoticeLine`（有效宽回退 `ir.ContentWidth > 0 ? ir.ContentWidth : widthBudget`）；废除拆行分支并加整行纯文本 `MeasureVisibleWidth <= HostWidth` 终极护栏。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/emitter/ansi && go vet ./...`
  预期：全部通过，`go vet` 零告警。

- [x] **步骤 5：还原自查**
  - 运行 `go run ./cmd/agent-hud preview --width 140` 与 `--width 80`（此时 `PreviewService` 已直连新 `Builder -> ansi.Emitter`，深路径样例与 `--theme` 切换将在 T08/T12 补齐），分别检查宽屏 `140` 列与窄屏 `80` 列 ANSI 效果；
  - 用浏览器打开定稿原型 `.spec-dev/2026-12-14-02-visual-layout-themes-and-parity/spec/assets/final-hud-v2-r5.html` 的 Claude/Agy 宽屏 `140` & 窄屏 `80` 屏，逐项核对：顶部 1 行留白、左右 2 格缩进、三行右锚点对齐（Row1 `duration·cost`、Row2 `speed`、Row3 `env·session`）、全高 `█░` 与 ` │ `、TrueColor 色值与 `NO_COLOR=1` 降级，以及 8 项已登记差量外无意外偏离。

- [x] **步骤 6：提交**
  `git commit -m "feat(T05): rewrite ANSI emitter with real margins, single-line guard, capsule 1..4 col rules, and cross-platform OSC-8"`

红转绿记录：先行红绿 | `TestANSISanitizeURLCrossPlatformPercentEncodingAndPrivacyGuard`, `TestANSISixThemesCustomGlyphsAndCapsuleExact1To4ColBoundaries`, `TestANSIRealBuilderMarginsSingleLineAndFiveLanguages80Col` | 红：旧 ANSI 发射器缺真外边距/顶空行/胶囊/NO_COLOR/跨平台 file:// 百分号编码且超宽拆行 | 绿：`feat(T05)`（3 test suites in `emitter/ansi` + `go vet` + 140/80 列 CLI 预览还原自查全通过）

---

### 任务 6：Codex `UiTree` 显式覆写色、4 分类分隔符零漂移、`row(gap>0)` 显式元素与行宽感知裁剪

**交付与验证**：重构 Codex `uitree` 发射器：以 `ExplicitName`/`ColorOverrideMask` 取代 `DefaultTheme()` 值判等解析颜色；落实段内 `row(gap:0)` 保留内空格、所有 `row(gap>0)` 子项包装为显式元素（`text`/`row`，绝不发射相邻裸字符串防 Codex 合并吞 `gap`）、共用 `layout.SanitizeSeparator` 的 4 分类自定义分隔符零漂移、`AlignMode`（`between`/`flow`）与行级 `RowNode.MinGap`、`SupportsCol` 多行 `col(gap:ir.RowGap)` 与旧版 `<0.174.0` 降级、`capsule` 粗体 `[text]` 降级、`file://` 纯文本降级、发射阶段共用 `layout.FormatNoticeLine`（同有效宽度回退公式）；重构 `enforceLimits(..., effWidth int)` 按容器角色连带相邻分隔符整段裁剪、向真正末尾保留行追加省略号前按 `effWidth` 预留列宽并用 `uniseg` 字素截断，同步迁移既有 `uitree/{emitter,spacing}_test.go`。对应 MODIFIED Requirement 4（Codex `UiTree` 发射与限额裁剪部分）及 ADDED Requirement 1/2 Codex 侧断言。

**界面还原**：
- 定稿屏与状态：`final-hud-v2-r5.html` 的 Codex 宽屏 `140` & 窄屏 `80`、`capsule` `[text]` 降级与配置降级 `Notice` 态；
- 组件映射行：`final-hud-v2-r5-mapping.md` 第 1 行（Codex 三层间距与 4 分类分隔符）、第 2 行（显式覆写颜色与胶囊降级）、第 3 行（Codex 纯文本路径）；
- 还原要点：零伪造外部空白节点、`status-*` 默认语义色 vs 显式 `#RRGGBB`、四项协议硬上限（`<= 64 KiB`、`<= 256` 节点、`<= 16` 深度、`<= 16 KiB` 叶子）与最终保留行宽 `<= effWidth`。

**文件**：
- 修改：`internal/adapter/outbound/emitter/uitree/color.go`、`internal/adapter/outbound/emitter/uitree/emitter.go`、`internal/adapter/outbound/emitter/uitree/limits.go`
- 测试：`internal/adapter/outbound/emitter/uitree/emitter_test.go`、`internal/adapter/outbound/emitter/uitree/spacing_test.go`

**接口**：
- 消费：`config.{ThemeSpec,ColorOverrideMask}`（T01）、`layout.{LayoutIR,SanitizeSeparator,FormatNoticeLine,TruncateVisible}`（T03, T04）
- 产出：
  - `uitree.Emitter.Emit(ir layout.LayoutIR, theme config.ThemeSpec, widthBudget int) ([]byte, error)`（保持 `port.TargetEmitter` 签名；`ir.HostWidth < 0 || widthBudget < 0` 返 `"null"`）
  - `uitree.enforceLimits(root *element, ellipsis string, effWidth int) ([]byte, error)`

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/emitter/uitree/emitter_test.go` & `spacing_test.go`：
    - `TestUiTreeFourClassSeparatorsCrossGraphemeAndNoBareStringMerge`（直译 MODIFIED Requirement 4 Scenario 分隔符部分）：测试八种分隔符（`" │ "`、`"|"`、`"  "`、`" |"`、`"| "`、`"\t"`、`"\u3000|\u3000"`、`"\uFE0F|"` 拼 `⚠` + `1s` 于 `4` 列），断言与 `ansi.Emitter` 逻辑列宽 100% 一致；纯空格 `"  "` 下 `row(gap:2)` 左右段均为显式元素节点而非相邻裸字符串；段内 `"ctx "`/`" 40%"` 空格在 `row(gap:0)` 完整保留。
    - `TestUiTreeExplicitColorMaskSameHexOverrideAndCapsulePlainLink`（直译 ADDED Requirement 2 & MODIFIED Requirement 4 颜色/胶囊部分）：未显式设置主题时输出 `status-*` 语义色；显式 `theme.name="default"` 输出 R5 `#RRGGBB`；显式单槽同值 `theme.colors.model="#7aa2f7"` 仅该槽输出 `#7AA2F7` 其余保持语义色；`capsule` 降级粗体 `"[text]"`；路径无 `file://`。
    - `TestUiTreeNoticeWidthClipAnd259NodeWidthAwareLimits`（直译 MODIFIED Requirement 4 Scenario 限额/Notice 部分）：现代 Codex `COLUMNS=8, LINES=8` 与手工 `IR(ContentWidth=0, widthBudget=8)` 下 62 列英文 `Notice` 裁至 `<= 8` 列；86 行每行恰满 `8` 列共 `259` 节点含组合 Emoji 的 `LayoutIR` 裁剪后满足四项硬上限、零孤立分隔符、省略号在真末尾、Emoji 完整且末行逻辑宽仍 `<= 8` 列；旧版 `<0.174.0` 树中绝不含 `col`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/emitter/uitree -run "TestUiTreeFourClass|TestUiTreeExplicitColorMask|TestUiTreeNoticeWidthClip"`
  预期：断言失败（旧 `color.go` 用 `DefaultTheme()` 值判等、旧 `emitter.go` 忽略 `widthBudget` 未裁剪 `Notice` 且未按 4 分类处理分隔符/显式元素、旧 `limits.go` 缺少 `effWidth` 参数导致 8 列行加省略号变为 9 列）。

- [x] **步骤 3：最小实现**
  - 重构 `uitree/color.go`：`resolveColor` 仅在 `!theme.ExplicitName && !theme.ExplicitColors.Has(slot)` 时映射 `semanticCodexColor(role)`，否则输出标准化合法色/`#RRGGBB`。
  - 重构 `uitree/emitter.go`：前置 `< 0` 宽度返回 `"null"`；段内多 run 包裹 `row(gap:0)` 保空格；所有 `row(gap>0)` 子项包装为显式 `text`/`row` 元素禁裸字符串；共用 `layout.SanitizeSeparator` 落实 4 分类分隔符与 `AlignMode`（`between`/`flow`）及行级 `MinGap`；`SupportsCol` 输出 `col(gap:ir.RowGap)`；`Span.Capsule` 输出粗体 `"[<text>]"`；用 `layout.FormatNoticeLine(ir.Notice, ascii, effWidth)`（`effWidth = ir.ContentWidth > 0 ? ir.ContentWidth : widthBudget`）发射 `Notice`。
  - 重构 `uitree/limits.go`：给容器标注角色（`root`/`side`/`segment`/`bar`），连带相邻分隔符整段裁剪，向真正末尾保留行追加省略号前按 `effWidth` 预留列宽（必要时以 `layout.TruncateVisible` 就地截断末文本节点），全字素边界截断不撕裂 Emoji/ZWJ。
  - 同步迁移 `uitree/emitter_test.go`、`uitree/spacing_test.go` 中依赖旧 `DefaultTheme()` 判等或旧 `TrimSpace` 的测试断言。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/emitter/uitree && go vet ./...`
  预期：全部通过，`go vet` 零告警。

- [x] **步骤 5：还原自查**
  - 运行 `go run ./cmd/agent-hud preview --host codex --format uitree --width 120` 与 `--width 80`，检查输出合法 JSON `UiTree`；
  - 对照定稿 `.spec-dev/2026-12-14-02-visual-layout-themes-and-parity/spec/assets/final-hud-v2-r5.html` Codex 屏与 `statusline.d.ts` 核对：无伪造空白外边距节点、多行 `col(gap:0)`、左右 `justify:"between"`、`gap:rowMinGap`、默认 `status-*` 语义色、无 `file://`、四项硬上限达标。

- [x] **步骤 6：提交**
  `git commit -m "feat(T06): implement explicit Codex theme overrides, 4-class zero-drift separators, notice clip, and width-aware limits"`

红转绿记录：先行红绿 | `TestUiTreeFourClassSeparatorsCrossGraphemeAndNoBareStringMerge`, `TestUiTreeExplicitColorMaskSameHexOverrideAndCapsulePlainLink`, `TestUiTreeNoticeWidthClipAnd259NodeWidthAwareLimits` | 红：分隔符漂移/裸字符串合并/段内空格丢失/Notice 62 列溢出/胶囊未降级 | 绿：`feat(T06)`（17 tests in `emitter/uitree` + `go vet` + Codex 120/80 预览还原自查全通过）

---

### 任务 7：四宿主真实宽度/UTC/原值 CWD、无锁 `MemoryOnlyTranslator`、脱敏快照与采集/SWR 隔离

**交付与验证**：修复四宿主 `HostNormalizer`（取消已知正宽度 `20` 列人工抬升、Claude 扣框架 `4` 列 `<= 0` 返 `-1`、全部时间戳改用 `time.ParseInLocation(..., time.UTC)` 杜绝冷进程 `/etc/localtime` 读盘、移除全部非空 CWD `TrimSpace`、`claude` 实现 `port.DisklessNormalizer`、`pi` 解析 `surface`/`terminal_height`/`has_extension_status`）；改造 `i18n.EmbedTranslator` 锁外读盘 + `atomic.Pointer` 快照并实现无锁 `port.MemoryOnlyTranslator`；强化 `SessionSnapshotStore` 持久化脱敏（全部 5 个路径字段含 `TranscriptPath` + 按键排序 `State.Custom` 键值）、本地 `0600` 密钥 HMAC `CWDDigest` + `port.SnapshotCWDVerifier` 实现并将 4 新字段纳入 5 秒去重 `sessionHashPayload`；强化 `collector/{git,workspace,custom}` 与 `app.SWRCoordinator` 保留非空原值并按 `absCWD` 隔离共享磁盘缓存（`custom` 在 `hasCWD==false` 跳过执行与缓存复用，落盘前脱敏输出）。对应 MODIFIED Requirement 3（真实宽度与零盘无锁底层）、ADDED Requirement 1 Scenarios ⑥⑧⑨ 与 MODIFIED Requirement 4 Scenario ⑥（存储/采集底层）。

**文件**：
- 创建：`internal/adapter/outbound/host/claude/normalizer_test.go`、`internal/adapter/outbound/collector/workspace/collector_test.go`、`internal/adapter/outbound/collector/custom/collector_test.go`
- 修改：`internal/adapter/outbound/host/claude/normalizer.go`、`internal/adapter/outbound/host/agy/normalizer.go`、`internal/adapter/outbound/host/pi/normalizer.go`、`internal/adapter/outbound/host/codex/normalizer.go`、`internal/adapter/outbound/i18n/translator.go`、`internal/adapter/outbound/storage/cache/session_snapshot.go`、`internal/adapter/outbound/collector/git/collector.go`、`internal/adapter/outbound/collector/workspace/collector.go`、`internal/adapter/outbound/collector/custom/collector.go`、`internal/app/swr_coordinator.go`
- 测试：`internal/adapter/outbound/host/claude/normalizer_test.go`、`internal/adapter/outbound/host/agy/normalizer_test.go`、`internal/adapter/outbound/host/pi/normalizer_test.go`、`internal/adapter/outbound/host/codex/normalizer_test.go`、`internal/adapter/outbound/i18n/translator_test.go`、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`、`internal/adapter/outbound/collector/workspace/collector_test.go`、`internal/adapter/outbound/collector/custom/collector_test.go`

**接口**：
- 消费：`port.{DisklessNormalizer,MemoryOnlyTranslator,SnapshotCWDVerifier,SessionSnapshot}`（T01）、`layout.{RedactPathSensitive,RedactText}`（T03）
- 产出：
  - `{claude,agy,pi,codex}.Normalizer.DetectWidth`（已知正宽零抬升；Claude `<= 0` 返 `-1`；未知回退 `120`；保留 `horizPadding` 签名兼容）
  - `claude.Normalizer.NormalizeDiskless(rawStdin []byte, env map[string]string) (hud.CanonicalState, error)`（跳过 `~/.claude/settings.json`）
  - `i18n.EmbedTranslator.MemoryOnlyView() layout.Translator`（读取 `atomic.Pointer` 快照或独立内存 `embed.FS`，绝不等待 `t.mu` 或 `os.ReadFile`）
  - `cache.SessionSnapshotStore` 实现 `port.SnapshotCWDVerifier`（`VerifyCWDDigest(absCWD, digest string) bool` 恒时比较本地 `0600` 密钥 HMAC-SHA256）；`cloneAndRedactSessionSnapshot` 脱敏 5 路径 + 排序 `State.Custom` 键值；`sessionHashPayload` 含 `CWDDigest`/`CWDWasRedacted`/`TranscriptPathRedacted`/`NoWorkspace`
  - `collector/{git,workspace,custom}` 与 `app.SWRCoordinator`：非空 CWD 原值保真；`custom` 在 `cwd == ""` 时 `RunCacheOnly` 与 `Collect` 均直接返回不执行、不读/写缓存，写入缓存前 `layout.RedactText` 脱敏

- [x] **步骤 1：写失败测试**
  - 四宿主测试（`claude/normalizer_test.go` `TestClaudeDetectWidthAndDisklessUTC`、`agy/normalizer_test.go` `TestAgyDetectWidthAndUTC`、`pi/normalizer_test.go` `TestPiDetectWidthCompositeAndRawCWD`、`codex/normalizer_test.go` `TestCodexDetectWidthAndRawCWD`）：验证四宿主 `DetectWidth` 对 `1/2/8/16` 列不抬升至 `20`（Claude `COLUMNS=4` 返 `-1`、`COLUMNS=104` 返 `100`）；验证冷数字偏移时间戳 `"2026-12-14T20:00:00+08:00"` 走 UTC 解析；验证 `claude.NormalizeDiskless` 不读 `~/.claude/settings.json`；验证 `codex`/`pi` 保留含尾随空格 `"/tmp/repo "` 原值不 `TrimSpace`（含 `codex/normalizer.go:162-163,182-186,300-301,452`）；验证 `pi` 解析 `surface`/`terminal_height`/`has_extension_status`。
  - `i18n/translator_test.go`：`TestMemoryOnlyTranslatorZeroWaitWhileCustomPackBlocks`：构造阻塞在慢速外部语言包读取的并发调用，断言 `MemoryOnlyView()` 立即返回内存词典且零阻塞、零读外部文件。
  - `storage/cache/session_snapshot_test.go`：`TestSessionSnapshotFullRedactionHMACVerifyAnd5sDedupe`（直译 ADDED Requirement 1 Scenario ⑥ 持久化与去重部分）：保存含 `CWD="/tmp/a@example.com/repo"`、`TranscriptPath="/Users/dev@example.com/session.jsonl"`、`State.Custom={"d":"/tmp/a@example.com/repo"}` 的快照，断言落盘字节零明文邮箱、`VerifyCWDDigest` 同目录通过/异目录拒绝；同会话 2 秒后切至 `"/tmp/b@example.com/repo"` 验证 `CWDDigest` 变化触发覆盖（旧目录拒绝、新目录通过），第 4 秒相同内容仍命中 5 秒去重；验证不同 map 遍历顺序下 `State.Custom` 内容哈希稳定。
  - `collector/{workspace,custom}/collector_test.go`：`TestWorkspaceTrailingSpaceAndAbsCWDCacheIsolation`（直译 ADDED Requirement 1 Scenarios ⑧⑨ 采集与共享磁盘缓存部分）：两个仅差尾随空格目录（1 个 vs 2 个规则文件）冷采集与 SWR 命中互不串用；两个启动目录 `/project/A`（1 规则）与 `/project/B`（2 规则）经 `absCWD` 共享磁盘缓存 2 秒 TTL 内互不撞键；`TestCustomCollectorNoWorkspaceIsolationAndCacheRedaction`（直译 MODIFIED Requirement 4 Scenario ⑥ & ADDED Requirement 1 Scenario ⑥）：空 CWD 跳过 `RunCacheOnly` 与执行；敏感目录下 `pwd` 写入磁盘缓存字节零明文邮箱。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/host/... ./internal/adapter/outbound/i18n ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/collector/workspace ./internal/adapter/outbound/collector/custom -run "Test.*DetectWidth|TestMemoryOnlyTranslatorZeroWait|TestSessionSnapshotFullRedaction|TestWorkspaceTrailingSpace|TestCustomCollectorNoWorkspace"`
  预期：断言失败（`DetectWidth` 抬升至 `20`、`MemoryOnlyView` 未定义、`SessionSnapshot` 落盘含明文 `TranscriptPath`/`Custom` 且去重丢弃新 `CWDDigest`、`custom` 缓存含明文且空 CWD 仍执行）。

- [x] **步骤 3：最小实现**
  - 更新四宿主 `normalizer.go`：移除已知正宽 `< 20 -> 20` 抬升（Claude 扣框架 `4` 后 `<= 0` 返 `-1`）；6 处 `time.Parse` 改 `time.ParseInLocation(..., time.UTC)`；移除全部非空 CWD `TrimSpace`；`claude` 实现 `NormalizeDiskless`；`pi` 解析 `surface`/`terminal_height`/`has_extension_status`。
  - 改造 `i18n/translator.go`：外部 `os.ReadFile` 移至锁外并以 `atomic.Pointer` 发布不可变词典快照，实现 `MemoryOnlyView()` 返回无锁纯内存 `layout.Translator`。
  - 更新 `storage/cache/session_snapshot.go`：维护本地 `0600` 密钥文件（不可用时 fail-closed 返回空摘要）、实现 `VerifyCWDDigest`；`cloneAndRedactSessionSnapshot` 脱敏 5 个路径字段与排序 `State.Custom` 键值；`sessionHashPayload` 纳入 `CWDDigest`/`CWDWasRedacted`/`TranscriptPathRedacted`/`NoWorkspace`。
  - 更新 `collector/{git,workspace,custom}/collector.go` 与 `app/swr_coordinator.go`：仅 `TrimSpace(s) == ""` 判空保留非空原值；`custom` 在无工作区时跳过 `RunCacheOnly` 与 `Collect`，有工作区时输出经 `layout.RedactText` 后再写磁盘缓存。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/host/... ./internal/adapter/outbound/i18n ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/collector/... ./internal/app -run "Test.*DetectWidth|TestMemoryOnlyTranslatorZeroWait|TestSessionSnapshotFullRedaction|TestWorkspaceTrailingSpace|TestCustomCollectorNoWorkspace|TestSWR" && go vet ./...`
  预期：全部通过，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T07): fix host real widths and UTC parsing, lock-free MemoryOnlyTranslator, full snapshot redaction/HMAC, and collector CWD isolation"`

红转绿记录：先行红绿 | `TestClaudeDetectWidthAndDisklessUTC`, `TestAgyDetectWidthAndUTC`, `TestPiDetectWidthCompositeAndRawCWD`, `TestCodexDetectWidthAndRawCWD`, `TestMemoryOnlyTranslatorZeroWaitWhileCustomPackBlocks`, `TestSessionSnapshotFullRedactionHMACVerifyAnd5sDedupe`, `TestWorkspaceTrailingSpaceAndAbsCWDCacheIsolation`, `TestCustomCollectorNoWorkspaceIsolationAndCacheRedaction` | 红：8/8 包编译或断言失败（缺 DisklessNormalizer/MemoryOnlyView/SnapshotCWDVerifier、`DetectWidth` 抬升 20、尾随空格被 TrimSpace、custom 空 CWD 命中伪缓存） | 绿：`feat(T07)`（55 passed in 12 packages + `go vet ./...` 零告警；同步为 `AsyncSessionSnapshotStore` 补齐 `VerifyCWDDigest` 委派）

---

### 任务 8：`RenderService`、`PreviewService`、`InspectService` 与 `DoctorService` 核心编排

**交付与验证**：完成应用层四大核心服务重构：① `RenderService` 恒传 `horizPadding=0` 取 `HostWidth`、调用单入口 `ResolveForHost`（叠加 Pi `below`/`above` 抑制 `paddingTop` 除非 `PiPaddingTopExplicit`）、注入 `HomeDir`/`NoColor`/`HeightBudget`、记录裁剪前 `HudNormalHeight` 与裁剪后 `HudHasNotice` 及 `EmitSucceeded`、可写路径解析 `absCWD` 并注入快照/后台同步/Git/Workspace/custom 采集副本（`hasCWD==false` 传 `NoWorkspace=true` 且跳过 custom）、`RenderFallback` 改用写时复制 `atomic.Pointer` 32-LRU Profile 缓存 + 无锁 `MemoryOnlyTranslator` 独立 `layout.NewBuilder(memTr)` + `DisklessNormalizer` + 零 `os.Getwd()` 同源词法 `scopeKey`；② `PreviewService` 在 `ErrWorkspaceConfigInvalid` 保留合法全局视觉 Profile（与 `Render` 一致）、单入口后叠 CLI flags（含 `req.Theme`）、更新深层路径样例并迁移 `app/preview_draft_and_inspect_test.go:77`；③ `InspectService` 严禁用 `***` 判身份、对 `NoWorkspace` 与历史相对路径快照禁借用调用目录、通过 `SnapshotCWDVerifier` 端口恒时验签 `callerAbsCWD` 后才允许仅内存只读补采与工作区配置读取，并产出 `InspectReport.EffectiveLocale`；④ `DoctorService` 补齐 Codex payload `"name": null, "cwd": cwd`，经 `RenderWithMetaUseCase` 校验 `EmitSucceeded` + `app` 层冻结根协议 `isValidUiTreeJSON`（零 `adapter` 导入）。对应 MODIFIED Requirement 3 Scenario 4、ADDED Requirement 1 Scenarios ⑥⑧⑨（服务层）、MODIFIED Requirement 6 Scenario（`Render`/`Preview` 一致）与 MODIFIED Requirement 8 Scenario（Doctor 7 态冒烟）。

**文件**：
- 修改：`internal/app/render_service.go`、`internal/app/preview_service.go`、`internal/app/inspect_service.go`、`internal/app/doctor_service.go`
- 创建：`internal/app/uitree_validate.go`（`app` 层零 `adapter` 导入的冻结根协议 `isValidUiTreeJSON`）、`internal/app/phase3_app_test.go`
- 测试：`internal/app/phase3_app_test.go`、`internal/app/preview_draft_and_inspect_test.go`

**接口**：
- 消费：`config.ResolveForHost`（T01）、`jsonc.Store`（T02）、`layout.{Builder,ApplyVerticalBudget}`（T04）、`ansi.Emitter`（T05）、`uitree.Emitter`（T06）、`port.{DisklessNormalizer,MemoryOnlyTranslator,SnapshotCWDVerifier}`（T07）
- 产出：
  - `app.RenderService.RenderWithMeta` / `PrepareRender`（填齐 `EmitSucceeded`/`HudNormalHeight`/`HudHasNotice`）
  - `app.RenderService.RenderFallback`（100% 零磁盘 IO、无应用层共享锁、写时复制 `atomic.Pointer` 32-LRU 按 `{HostID, HasCWD, CleanCWD, ConfigPath}` 隔离）
  - `app.PreviewService.Preview`（支持 `req.Theme`、异常保留全局视觉 Profile）
  - `app.InspectService.Inspect`（绝对身份端口验签、历史相对路径/`NoWorkspace` fail-closed 跳过、`EffectiveLocale`）
  - `app.DoctorService.Diagnose`（`EmitSucceeded` + `isValidUiTreeJSON` 7 态校验）

- [x] **步骤 1：写失败测试**
  - `internal/app/phase3_app_test.go`：
    - `TestRenderServiceRealWidthPiSlotAndRenderFallbackZeroDiskZeroAppLock`（直译 MODIFIED Requirement 3 Scenarios 1 & 4）：验证 `Render`/`WidthOverride`/`Preview` 100 列等价与 Claude `COLUMNS=4` 空帧；验证 Pi `below`/`above` 默认抑制 `paddingTop=0`、`hostOverrides.pi.layout.paddingTop=1` 恢复顶空行；验证工作区 A（含未提交 `PrepareRender`）绝不串用工作区 B，`""`/`"."`/`"/tmp/repo "`/`"/tmp/repo"` 缓存键互不碰撞；在持 Profile 写侧锁、慢速阻塞外部语言包、存在 `~/.claude/settings.json` 与冷数字时区偏移下调用 `RenderFallback`，断言零磁盘 IO 与零应用层锁等待。
    - `TestPreviewServiceWorkspaceInvalidParityAndCLIThemePrecedence`（直译 MODIFIED Requirement 6 Scenario `Render`/`Preview` 一致与 ADDED Requirement 2 Scenario 1）：工作区损坏时 `Preview` 与 `Render` 均保留全局 `nord` 主题；CLI `req.Theme="nord"` 压过 `hostOverrides.codex.theme.name="capsule"` 同时保留全局单槽 `theme.colors.model="#FF5500"`。
    - `TestInspectServiceRelativeAbsIdentityHMACAndNoWorkspaceLocale`（直译 ADDED Requirement 1 Scenarios ⑥⑧⑨ 与 MODIFIED Requirement 4 Scenario ⑤ 服务层部分）：① 覆盖 Claude/Agy 可写渲染（`CWD="/tmp/a@example.com/repo"`、`transcript_path="/Users/dev@example.com/session.jsonl"`、全局 `custom:d` 命令 `pwd` 涵盖直接执行与缓存命中）及 Codex 自动解析敏感路径持久化 `SessionSnapshot`，断言落盘快照与 `custom` 缓存字节均零明文邮箱；同目录调用 `InspectService` 验签通过且跳过已脱敏 `TranscriptPath` 探查、报告零明文邮箱且不含 `CWDDigest`，异目录 `/tmp/b@example.com/repo` 被拒绝；② 真实磁盘两相邻目录 `"/tmp/a@example.com/repo "`（`feat-space`、1 规则文件）与 `"/tmp/a@example.com/repo"`（`main`、2 规则文件）经 `InspectService` 验签通过后冷采集与 SWR 缓存命中均严格区分；③ 共享同一缓存目录的两个实例分别启动于 `/project/A`（1 规则）与 `/project/B`（2 规则）在 2 秒 TTL 内先后以 `CWD="."` 渲染分别得 `1` 与 `2` 个规则文件，`/project/A` 下 `"."` 落盘绝对 `/project/A` 且相对敏感路径 `a@example.com/repo` 在 `/project/B` 被拒绝，遗留历史相对路径快照 fail-closed 跳过；④ `NoWorkspace=true` 与验签失败时 `InspectReport.EffectiveLocale` 返回全局 `en`（不读当前目录 `ja`）。
    - `TestDoctorServiceSevenSmokeStatesAndFrozenRootUiTreeProtocol`（直译 MODIFIED Requirement 8 Scenario Doctor 七态）：覆盖①默认 `full` 非空、②`layout.rows=[["duration"]]` 合法 ANSI 空帧、③Codex 合法 `"null"`、④合法字符串根 `"ok"`、⑤失败或 `nil` emitter（`EmitSucceeded==false`）、⑥非法 JSON `"{bad"`、⑦全部 12 类违反冻结根约束的非法根（`true`、`{"type":"bar"}`、`{"type":"row"}`、`{"type":"unknown"}`、`{"type":"box","props":{},"children":[]}`、`{"type":"box","props":{"gap":0,"direction":"bad"},"children":[]}`、`{"type":"box","props":{"gap":0,"wrap":"wrap"},"children":[]}`、`{"type":"badge","children":[]}`、`{"type":"icon","props":{"name":"invalid"}}`、`{"type":"row","props":{"gap":9007199254740992},"children":[]}`、`{"type":"list","children":[null]}`、`{"type":"link","props":{"href":"file:///tmp/x"},"children":[]}`），断言 ①–④ `SmokeRenderOK==true`、⑤–⑦ `SmokeRenderOK==false`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app -run "TestRenderServiceRealWidth|TestPreviewServiceWorkspaceInvalid|TestInspectServiceRelativeAbsIdentity|TestDoctorServiceSevenSmoke"`
  预期：断言失败（`RenderFallback` 共享单指针且调用旧 `s.builder`/`DetectWidth(..., pad)`、`PreviewService` 工作区损坏回退 `full`、`DoctorService` 把合法空帧判失败且接受 `true`/`{"type":"bar"}`、`InspectService` 借用调用目录且无 `EffectiveLocale`）。

- [x] **步骤 3：最小实现**
  - 重构 `internal/app/render_service.go`：恒传 `horizPadding=0`；使用 `config.ResolveForHost`；应用 Pi `below`/`above` 槽位 `paddingTop` 策略；注入 `HomeDir`/`NoColor`/`HeightBudget`；记录裁剪前 `HudNormalHeight` → 调用 `layout.ApplyVerticalBudget` → 记录裁剪后 `HudHasNotice` 与 `EmitSucceeded`；可写路径绑定 `absCWD`（保留末尾空格、零 `EvalSymlinks`）与 `NoWorkspace` 注入快照/后台同步/Git/Workspace/custom 采集副本（`hasCWD==false` 跳过 `custom`）；`lastKnownProfiles` 改用写时复制 `atomic.Pointer[profileSnapshot]`（32-LRU，仅获胜 `Commit()` 或直接 `Render` 写入），`RenderFallback` 使用 `DisklessNormalizer` + `MemoryOnlyTranslator` 独立 `layout.NewBuilder(memTr)` + 纯词法 `canonicalScopeCWD`（严禁 `os.Getwd()`）。
  - 更新 `internal/app/preview_service.go`：`ErrWorkspaceConfigInvalid` 保留合法全局视觉 Profile、`ResolveForHost` 后叠加 CLI flags（含 `req.Theme`）、样例补深层路径与 `HomeDir`；同步迁移 `preview_draft_and_inspect_test.go:77`。
  - 更新 `internal/app/inspect_service.go`：处理 `NoWorkspace` 与历史相对路径快照 fail-closed 跳过；经 `SnapshotCWDVerifier` 端口接口恒时验签 `callerAbsCWD`；产出 `report.EffectiveLocale`（报告外部输出剔除 `CWDDigest` 与明文敏感路径）。
  - 新建 `internal/app/uitree_validate.go` 实现冻结根协议 `isValidUiTreeJSON`（仅用标准库 `encoding/json`/`net/url`/`math` 零 `adapter` 导入），并在 `internal/app/doctor_service.go` 补齐 Codex 冒烟 payload `"name": null, "cwd": cwd` 与 `RenderWithMetaUseCase` `EmitSucceeded` 判定。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal -run "TestRenderServiceRealWidth|TestPreviewServiceWorkspaceInvalid|TestInspectServiceRelativeAbsIdentity|TestDoctorServiceSevenSmoke|TestPreviewDraft|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，`TestASTArchitectureBoundaries` 零违规，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T08): integrate RenderService lock-free fallback, Preview parity, Inspect HMAC identity, and Doctor UiTree validation"`

红转绿记录：先行红绿 | `TestRenderServiceRealWidthPiSlotAndRenderFallbackZeroDiskZeroAppLock`, `TestPreviewServiceWorkspaceInvalidParityAndCLIThemePrecedence`, `TestInspectServiceRelativeAbsIdentityHMACAndNoWorkspaceLocale`, `TestDoctorServiceSevenSmokeStatesAndFrozenRootUiTreeProtocol` | 红：编译失败（无 `profileWriteMu` 写时复制表及 `InspectService.SetTranslator` 等） | 绿：`feat(T08)`（`./internal/app` 83/83 passed + `TestASTArchitectureBoundaries` 零违规 + `go vet ./...` 零告警）

---

### 任务 9：Codex MCP `activeRefs` 水位、降级双检查、缺失工作区隔离与后台同步 `--cwd=` 贯通

**交付与验证**：彻底闭合 Codex MCP 并发空帧与跨工作区隔离链路：① 移除 `mcp/server.go:596` 非空 CWD `TrimSpace`，缺失 `thread.workspace.cwd` 时严禁回退 `BaseEnv["PWD"]` 并删除副本 `effEnv["PWD"]`；② 合法空帧 `"null"` 进入正常原子获胜门并调用 `Commit()`，写入 `isValidEmpty: true`；③ 以 `activeRefs[threadKey]` 同时固定工作槽与满池降级请求的 `winningSeq` 生命周期（与可注入容量的 `frames` 缓存分离，仅 `activeRefs==0 && 未缓存于 frames` 时清理 `winningSeq`，空闲淘汰同步清理）；④ `degradeFrame` 在调用 `RenderFallback` 前与返回前两次入 `frameMu` 复核同 `scopeKey` 缓存与 `winningSeq[threadKey] > entryWinSeq`；⑤ 贯通后台同步缺失工作区语义（`sync/bg_trigger.go` 在 `NoWorkspace==true` 时向 `exec.Command` 显式传 `--cwd=` 不带字面引号，非空传原值；`cli/sync.go` 用 `fs.Visit` 区分显式 `--cwd=""` 不回退 `env["PWD"]`，非空保原值）。对应 MODIFIED Requirement 4 Scenario（MCP 全部 6 组并发/淘汰/切区/满池+淘汰/非空 `BaseEnv["PWD"]="."`/双实例 `custom:d` 隔离用例）。

**文件**：
- 创建：`internal/adapter/inbound/mcp/phase3_mcp_parity_test.go`、`internal/adapter/outbound/sync/bg_trigger_test.go`
- 修改：`internal/adapter/inbound/mcp/server.go`、`internal/adapter/outbound/sync/bg_trigger.go`、`internal/adapter/inbound/cli/sync.go`
- 测试：`internal/adapter/inbound/mcp/phase3_mcp_parity_test.go`、`internal/adapter/outbound/sync/bg_trigger_test.go`、`internal/adapter/inbound/cli/sync_cli_test.go`

**接口**：
- 消费：`app.RenderService`（`PrepareRender`/`RenderFallback`，T08）、`port.BackgroundSyncRequest.NoWorkspace`（T01）
- 产出：
  - `mcp.Options.MaxCachedFrames int`（可选，默认 `64`，支持受控淘汰测试）
  - `mcp.Server`（`activeRefs` + `winningSeq` + `frames` 解耦、前后双检查、合法 `"null"` 获胜提交、缺失 `workspace.cwd` 删除 `effEnv["PWD"]`）
  - `sync.BackgroundTrigger.Trigger`（`NoWorkspace==true` 追加 `--cwd=`，非空保原值）
  - `cli/sync.go`（`fs.Visit` 区分显式 `--cwd` 与未传参数，保留非空原值）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/inbound/mcp/phase3_mcp_parity_test.go`（直译 MODIFIED Requirement 4 Scenario MCP ①–⑥）：
    - `TestMCPValidEmptyNullWinsAndSurvivesControlledEvictionAndScopeSwitch`：① 可注入 `MaxCachedFrames=2`，A(`seq=1, WORKING`) 在途、B(`seq=2, "null"`) 获胜并 `Commit()` 后触发淘汰并显式断言 B 已从 `frames` 移除，随后 A 完成零 `Commit()` 返 `"null"`；② 同线程 A(工作区 X, `seq=1`) 在途、B(X, `seq=2, "null"`) 获胜、C(工作区 Y, `seq=3`) 覆盖缓存，A 完成零 `Commit()` 返 `"null"`。
    - `TestMCPDegradeWindowRaceAndPoolFullWithEviction`：③ 常规降级窗口竞争（A `seq=1` 阻塞于可控 `RenderFallback`，B `seq=2` 提交 `"null"` 后 A 返回仍返 `"null"`）；④ 满池＋并发获胜＋实际淘汰组合（`MaxInFlight=1, MaxCachedFrames=1`，B 占槽、同线程 A 满池降级阻塞于 `RenderFallback`，期间 B 获胜 `"null"` 退出、线程 U 获胜实际淘汰 T 的帧缓存，A 完成降级因 `activeRefs` 保住 `winningSeq` 仍丢弃 `WORKING` 返 `"null"`）。
    - `TestMCPMissingWorkspaceIsolationUnderNonEmptyBaseEnvPWDAndCustomNoLeak`：⑤ `BaseEnv["PWD"]="."` 下缺失 `thread.id` 工作区 A/B、缺失 `workspace.cwd` vs 显式 `"."`、以及 `"/tmp/repo "` vs `"/tmp/repo"` 均严格隔离互不串用；⑥ 两个共享缓存目录、分别启动于 `/project/A` 与 `/project/B` 的 MCP 实例在全局激活 `custom:d`（`pwd`）下收到缺失 `workspace.cwd` 请求，均跳过执行与缓存复用不泄露 `/project/A`。
  - `internal/adapter/outbound/sync/bg_trigger_test.go` & `internal/adapter/inbound/cli/sync_cli_test.go`：
    - `TestBackgroundSyncNoWorkspaceExplicitEmptyCWDAndRawTrailingSpace`：验证 `NoWorkspace=true` 传 argv `--cwd=`（不带字面引号）、非空 `"/tmp/repo "` 原样传递；`cli/sync.go` 在 `env["PWD"]="."` 下收到显式 `--cwd=` 传 `""` 给 `SyncService`（绝不回退 `"."`），未传 `--cwd` 才回退原值 `env["PWD"]`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/mcp ./internal/adapter/outbound/sync ./internal/adapter/inbound/cli -run "TestMCPValidEmptyNull|TestMCPDegradeWindowRace|TestMCPMissingWorkspace|TestBackgroundSyncNoWorkspace"`
  预期：断言失败（`mcp/server.go:462` 拒绝 `"null"` 进入获胜门、无 `activeRefs`/后检、`extractThreadMeta` 对 CWD 做 `TrimSpace` 且回退 `BaseEnv["PWD"]`、`bg_trigger.go` 空 CWD 不传 `--cwd=`、`cli/sync.go` 总是回退 `PWD`）。

- [x] **步骤 3：最小实现**
  - 更新 `internal/adapter/inbound/mcp/server.go`：移除 `extractThreadMeta` 非空 `TrimSpace`；缺失 `workspace.cwd` 时 `delete(effEnv, "PWD")` 且不从 `BaseEnv["PWD"]` 回退；编码同源结构化 `scopeKey`（缺失 `thread.id` 用 `"default:" + scopeKey`）；允许合法 `"null"` 进获胜门并设置 `isValidEmpty: true` 调用 `Commit()`；实现 `activeRefs` + `winningSeq` + 可注入容量 `frames` 分离管理及空闲淘汰同步清理；`degradeFrame` 实现 `frameMu` 前检（满池原子快照 `entryWinSeq` + `activeRefs++`）→ 锁外 `RenderFallback` → 后检（重查同作用域缓存与 `winningSeq > entryWinSeq`）+ `defer` 递减与清理。
  - 更新 `internal/adapter/outbound/sync/bg_trigger.go`（`NoWorkspace==true` 追加 `"--cwd="`，非空 `req.CWD` 保原值传递）与 `internal/adapter/inbound/cli/sync.go`（`fs.Visit` 检测是否显式传入 `"cwd"`，非空保原值不 `TrimSpace`）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/inbound/mcp ./internal/adapter/outbound/sync ./internal/adapter/inbound/cli -run "TestMCP|TestBackgroundSync|TestSync" && go vet ./...`
  预期：全部通过（含既有 `phase2_winning_gate_test.go` 与 `deadline_isolation_test.go`），`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T09): harden MCP activeRefs watermark and double-checked degrade, propagate NoWorkspace through sync"`

红转绿记录：先行红绿 | `TestMCPValidEmptyNullWinsAndSurvivesControlledEvictionAndScopeSwitch`, `TestMCPDegradeWindowRaceAndPoolFullWithEviction`, `TestMCPMissingWorkspaceIsolationUnderNonEmptyBaseEnvPWDAndCustomNoLeak`, `TestBackgroundSyncNoWorkspaceExplicitEmptyCWDAndRawTrailingSpace` | 红：3/3 包失败（缺 `MaxCachedFrames`、`bg_trigger` 漏 `--cwd=`、`cli/sync` 强制回退 `PWD`） | 绿：`feat(T09)`（26 passed across mcp/sync/cli + 22/22 mcp & sync 全套含 `phase2_winning_gate_test`/`deadline_isolation_test` + `go vet ./...` 零告警）

---

### 任务 10：Pi 四元组同步、同步缓存限高与 `visibleWidth` 护栏、双向白名单、单调离线与槽位留白

**交付与验证**：打通 Pi 扩展与共享 Companion Daemon 的完整视觉与隔离对齐：① `daemon/protocol.go` 与 `daemon/server.go` 透传向后兼容可选字段 `hudNormalHeight`/`hudHasNotice`、在服务端接收侧严格过滤 5 键显示环境白名单 `{NO_COLOR, TERM, HOME, USERPROFILE, LINES}`（丢弃非白名单键）、移除 `server.go:451` 非空 CWD `TrimSpace` 并对 `effectiveOffline = daemonOffline || req.Offline` 执行单调离线收紧；② `adapters/pi/state.ts` 透传 `surface`/`terminal_height`/`has_extension_status`；③ `adapters/pi/client.ts` 发送严格 5 键显示环境白名单（未设键发显式 `""` 清继承）、将本窗口 `AGENT_HUD_OFFLINE`（`1/true/yes/on`）映射至 `Request.Offline`、接收可选 `hudNormalHeight`/`hudHasNotice`；④ `adapters/pi/extension.ts` 实现 SGR 剥离 `hasVisibleText`、四元组 `(width, height, surface, hasVisibleExtensionStatus)` 与 `layoutGeneration` 重绘/拒收、基于 `hudNormalHeight`/`hudHasNotice` + `syncHardMax` 的同步缓存限高裁剪（旧 Daemon 缺字段或槽位切换退回硬上限保守护栏），以及 `safeTruncate` 在宿主 `truncateToWidth` 后的 `visibleWidth` 最终复核与完整纯文本字素重裁护栏（覆盖 HUD 缓存行与第三方 `setStatus`）。对应 MODIFIED Requirement 5 及 Scenario 全部 5 组用例。

**界面还原**：
- 定稿屏与状态：`final-hud-v2-r5.html` 的 Pi 宿主 `140` / `80` 列及 `footer`/`below`/`above` 槽位切换、第三方 `setStatus` 共存与空帧清除态；
- 组件映射行：`final-hud-v2-r5-mapping.md` 第 1 行（Pi 槽位留白）、第 5 行（Pi 复合状态与白名单环境隔离）；
- 还原要点：`footer` 完整 `2/2/top=1`、`below`/`above` 默认抑制 `paddingTop=0`（显式 `hostOverrides.pi.layout.paddingTop` 优先）、高度骤降或缩宽同步帧零超高零超宽、`{ok:true, lines:[]}` 清空 HUD 仍保留独立可见 `setStatus`。

**文件**：
- 修改：`internal/adapter/inbound/daemon/protocol.go`、`internal/adapter/inbound/daemon/server.go`、`adapters/pi/state.ts`、`adapters/pi/client.ts`、`adapters/pi/extension.ts`
- 测试：`internal/adapter/inbound/daemon/server_test.go`、`adapters/pi/__tests__/extension_ui.test.ts`、`adapters/pi/__tests__/daemon_ipc_e2e.test.ts`

**接口**：
- 消费：`port.RenderResult.{HudNormalHeight,HudHasNotice}`（T01, T08）、`app.RenderService`（T08）
- 产出：
  - `daemon.RenderResponse.{HudNormalHeight int, HudHasNotice bool}`（`omitempty`）
  - `daemon.Server` 接收侧 5 键环境白名单过滤 + `effectiveOffline = daemonOffline || req.Offline` + 非空 CWD 原值保真
  - `adapters/pi/extension.ts`：`hasVisibleText(s)`、`layoutGeneration` 四元组同步、同步缓存限高裁剪与 `safeTruncate` 宿主 `visibleWidth` 纯文本字素重裁护栏
  - `adapters/pi/client.ts`：5 键白名单显式 `""` 清继承 + `AGENT_HUD_OFFLINE -> offline: true`

- [x] **步骤 1：写失败测试**
  - `internal/adapter/inbound/daemon/server_test.go`：
    - `TestDaemonEnvAllowlistMonotonicOfflineAndHudNormalHeightForwarding`：验证服务端透传 `hudNormalHeight`/`hudHasNotice`；验证非白名单 `req.Env` 键（如 `AGENT_HUD_CONFIG`/`HTTP_PROXY`）被服务端丢弃、白名单显式 `""` 清除 Daemon 启动期 `NO_COLOR` 继承；验证在线 Daemon 收到窗口 B `offline:true` 时零触发后台联网刷新，且窗口 A 在线请求无法放宽离线 Daemon；验证 `req.CWD="/tmp/repo "` 原值保真。
  - `adapters/pi/__tests__/extension_ui.test.ts` & `daemon_ipc_e2e.test.ts`（直译 MODIFIED Requirement 5 Scenario ①–⑤）：
    - ① 高度 `24 → 8`（IPC 延迟/失败）同步 `render()` 立即剥顶空行并截留 `<= 2` 行；
    - ② 高度 `8 → 24` 且 `extRows=1`：两组缓存 `[R0, R1]` 但 `hudNormalHeight=2`（场景 A -> `syncHudCap=1`）vs `hudNormalHeight=3`（场景 B -> `syncHudCap=2`），以及缺字段旧响应退回终端硬上限保守裁剪；
    - ③ 缩宽 `10 → 9` 列时分段 SGR 跨段字素结合文本（`● READY` + `⚠` + `\uFE0FZ`）与同类第三方 `setStatus` 经 `safeTruncate` `visibleWidth` 复核重裁后均严格 `visibleWidth <= 9`；
    - ④ 纯色空白 `setStatus`（`"\x1b[32m  \x1b[0m"`）既不渲染也不触发 `hasVisibleExtensionStatus`；
    - ⑤ `below`/`above` 默认抑制顶空行、显式 `hostOverrides.pi.layout.paddingTop=1` 恢复顶空行、`{ok:true, lines:[]}` 清空 HUD 保留可见 `setStatus`；共享在线 Daemon 下窗口 A（`NO_COLOR=""`）收彩色胶囊、窗口 B（`NO_COLOR=1`, `AGENT_HUD_OFFLINE=1`）收零 SGR `[text]` 且零后台联网刷新。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon -run TestDaemonEnvAllowlist && node --test --test-name-pattern "height|visibleWidth|SGR|offline|below" adapters/pi/__tests__/extension_ui.test.ts adapters/pi/__tests__/daemon_ipc_e2e.test.ts`
  预期：断言失败（`RenderResponse` 无 `hudNormalHeight`、Daemon 未过滤非白名单 `req.Env`、Pi 扩展无四元组/`visibleWidth` 复核/`AGENT_HUD_OFFLINE` 映射）。

- [x] **步骤 3：最小实现**
  - 更新 `daemon/protocol.go`（增可选 `HudNormalHeight`/`HudHasNotice`）与 `daemon/server.go`（转发两字段、接收侧 5 键白名单过滤、非空 CWD 不 `TrimSpace`、单调收紧 `reqOffline`）。
  - 更新 `adapters/pi/state.ts`（`toPayload` 透传 `surface`/`terminal_height`/`has_extension_status`）、`adapters/pi/client.ts`（发送 5 键白名单显式 `""` 清继承、`AGENT_HUD_OFFLINE` 映射 `offline: true`、解析可选两字段）与 `adapters/pi/extension.ts`（`hasVisibleText`、四元组与 `layoutGeneration`、同步限高裁剪优先剥顶空行 → 剥 `rowGap` 空行 → 截留并保 Notice、以及 `safeTruncate` 宿主 `visibleWidth` 复核 + 剥转义纯文本字素重裁）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon && node --test adapters/pi/__tests__/*.test.ts && go vet ./...`
  预期：Go Daemon 与 Pi 全部 TS 测试通过，`go vet` 零告警。

- [x] **步骤 5：还原自查**
  - 启动真实 Companion Daemon + Pi IPC 端到端测试脚本（`daemon_ipc_e2e.test.ts`）并在 `140` / `80` 列与 `footer`/`below`/`above` 下打印实际渲染行；
  - 对照定稿 `.spec-dev/2026-12-14-02-visual-layout-themes-and-parity/spec/assets/final-hud-v2-r5.html` Pi 屏确认：`footer` 带 1 行顶留白与 2 格左缩进、`below`/`above` 紧贴无顶留白、第三方 `setStatus` 同存不跳高、缩宽无溢出。

- [x] **步骤 6：提交**
  `git commit -m "feat(T10): align Pi quad-state sync, visibleWidth guard, bidirectional env allowlist, and monotonic offline"`

红转绿记录：先行红绿 | `TestDaemonEnvAllowlistMonotonicOfflineAndHudNormalHeightForwarding`, `extension_ui.test.ts` (Phase 3 height/visibleWidth/SGR/empty), `daemon_ipc_e2e.test.ts` (Phase 3 below/above & NO_COLOR/offline isolation) | 红：Daemon 缺 `hudNormalHeight`、Pi `extension.ts` 未限高返回 4 行、未传 5 键白名单 | 绿：`feat(T10)`（11/11 Go daemon + 21/21 Pi TS tests + `go vet ./...` 零告警 + 实跑 Daemon IPC 140/80 × footer/below/above 还原自查全通过；同步在 `adapters/pi/index.ts` 接入宿主 `visibleWidth`）

---

### 任务 11：TUI Studio（Section 2/4 与 `inherit`）、Wizard 布局继承、全层物理视口护栏与五语 TUI 词典同步

**交付与验证**：升级 Charm v2 TUI Config Studio 与 Setup Wizard 并同步全部五语新增 TUI 翻译键：① Section 4 增加 `inherit` + 6 套内置主题切换器，单字段恢复继承（`Backspace`/`u`）仅删除当前编辑作用域字段（不误删全局色槽或退回默认语义色）；② Section 2 通过声明式字段描述表暴露 6 个新边距/对齐/路径配置项与作用域级恢复继承操作（不与 `+/-` 增删行热键冲突）；③ `WizardModel.buildDraftProfile()` 继承已有全局 `Layout` 基线（与保存时合并已有配置一致）；④ `PreviewDock.CycleCompactTab()` 同步更新 `d.Format` 并透传 `m.opts.Env`；⑤ 在 `StudioModel`/`WizardModel`/`PreviewDock`/`modals.go` 全层取消可突破小视口的硬编码最小钳制（`innerW>=40`、`max(16,...)`、`max(1,...)`、`navW>=20`、`bodyH>=4`、`vpW>=24`、`vpH>=2`、`boxW>=36`），统一按真实 `boxWidth - GetHorizontalFrameSize()` / `maxBoxH - GetVerticalFrameSize()` 裁剪 ANSI 与硬折行 `UiTree` JSON，隐藏块从拼接列表移除不留空行，极窄 `<24` 列切换单当前分区标签 + 可滚动正文，确保 `120×36`/`90×24`/`16×10` 全尺寸物理行数恒 `== H`、底栏固定 `H-1`、每行宽 `<= W`；⑥ 同步 5 语 `i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json` 全部新增 TUI 主题/边距/对齐/路径/恢复继承翻译键并更新 `i18n/translator_test.go:145` 必需键门禁；同步迁移 `tui/review_fixes_test.go`。对应 MODIFIED Requirement 7 及 Scenario 与 MODIFIED Requirement 8 五语词典同步部分。

**界面还原**：
- 定稿屏与状态：`final-hud-v2-r5.html` 6 套主题切换、4 路径风格与边距 C 实时预览效果（嵌入 TUI `PreviewDock` 的宽屏 `120` / 窄屏 `80` / `UiTree JSON` 预览盒）；
- 组件映射行：`final-hud-v2-r5-mapping.md` 第 6 行（TUI Config Studio 联动）；
- 还原要点：Studio Section 4 主题切选即时刷新 `PreviewDock`、Section 2 改边距/对齐/路径即时生效、作用域恢复继承仅删当前层、大间距与超长 `UiTree` JSON 下 AltScreen 物理高度严守 `== H` 且底栏钉死 `H-1`、五语界面标签零缺失键回退。

**文件**：
- 创建：`internal/adapter/inbound/tui/phase3_tui_test.go`
- 修改：`internal/adapter/inbound/tui/theme.go`、`internal/adapter/inbound/tui/modals.go`、`internal/adapter/inbound/tui/studio_forms.go`、`internal/adapter/inbound/tui/studio_layout.go`、`internal/adapter/inbound/tui/preview_dock.go`、`internal/adapter/inbound/tui/studio.go`、`internal/adapter/inbound/tui/wizard.go`、`internal/adapter/outbound/i18n/locales/en.json`、`internal/adapter/outbound/i18n/locales/zh-CN.json`、`internal/adapter/outbound/i18n/locales/zh-TW.json`、`internal/adapter/outbound/i18n/locales/ja.json`、`internal/adapter/outbound/i18n/locales/ko.json`
- 测试：`internal/adapter/inbound/tui/phase3_tui_test.go`、`internal/adapter/inbound/tui/review_fixes_test.go`、`internal/adapter/outbound/i18n/translator_test.go`

**接口**：
- 消费：`config.{ThemeNames,DiffProfile,ResolveForHost}`（T01）、`jsonc.Store`（T02）、`app.PreviewService`（T08）
- 产出：
  - `tui.StudioModel`（Section 4 `inherit` + 6 主题、Section 2 声明式布局/路径字段表与 `Backspace`/`u` 作用域恢复继承、全层统一物理视口布局含 `<24` 列单分区标签降级）
  - `tui.WizardModel`（`buildDraftProfile()` 继承已有全局 `Layout` 基线、全层统一物理视口布局含弹窗小视口降级）
  - `tui.PreviewDock`（`CycleCompactTab()` 同步 `d.Format`、透传 `Env`、无人工最小钳制的真实 `GetHorizontalFrameSize`/`GetVerticalFrameSize` 物理画布裁剪与 JSON 硬折行、`canvasW<=0 || maxContentLines<=0` 隐藏预览盒）
  - 5 语 `locales/*.json` 新增 TUI 翻译键（100% 键集合相等）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/inbound/tui/phase3_tui_test.go`（直译 MODIFIED Requirement 7 Scenario）：
    - `TestStudioScopedInheritBaseSwitchLongUiTreeJSONAndTinyViewport16x10`：加载全局 `theme.name="nord", theme.colors.model="#FF5500"` 且 `hostOverrides.codex` 仅含 `theme.name="capsule"` 的带注释 `config.jsonc`；在 Codex 宿主层将 `theme.name` 恢复为 `inherit`（清空 `hostOverrides.codex`），断言预览立即回退至全局 `nord` + `#FF5500`；显式切回基础/全局层再于 Section 2 设 `paddingLeft=0, paddingTop=4, rowGap=2, path.style=full`，按 `t` 切 `CompactTab` 至 `UiTree`（断言 `d.Format=="uitree"`）渲染超长单行 JSON，再 `Ctrl+S` 保存，断言 `hostOverrides.codex` 保持干净移除、未改动注释 100% 保留；在 `120×36`、`90×24`、`16×10` 下均满足物理行数 `== H`、底栏位于 `H-1`、每行可见宽 `<= W`。
    - `TestWizardInheritsGlobalLayoutAndTinyViewport16x10WithModal`：加载含 4 行 + `top=4, gap=2` 全局布局基线的配置装配 `WizardModel`，在 `120×36`、`90×24`、`16×10`（含常规步进与 `foreignConfirmOpen` 替换确认弹窗态）下渲染，断言 `Wizard` 预览反映全局大间距布局且全尺寸满足物理行数 `== H`、底栏位于 `H-1`、每行可见宽 `<= W`。
  - `internal/adapter/outbound/i18n/translator_test.go`：`TestFiveLocaleParityForPhase3TUIKeys` 断言全部新增 Section 2/4 TUI 翻译键（主题/边距/对齐/路径/恢复继承）存在于五语词典且五语键集合 100% 相等。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n -run "TestStudioScopedInherit|TestWizardInheritsGlobalLayout|TestFiveLocaleParityForPhase3TUIKeys"`
  预期：断言失败（Section 4 无主题项、Section 2 无新边距/路径字段、`CycleCompactTab` 不同步 `d.Format`、`WizardModel.buildDraftProfile` 不带全局 `Layout`、长 JSON 与 `16×10` 突破物理高度/宽度、五语词典缺新增 TUI 键）。

- [x] **步骤 3：最小实现**
  - 更新 `studio_forms.go`（Section 4 新增 `inherit` + 6 主题项与 `Backspace`/`u` 作用域单字段删除，移除 `boxW<36` 下限）与 `studio_layout.go`（Section 2 用声明式字段描述表暴露 `paddingLeft`/`paddingRight`/`paddingTop`/`rowGap`/`alignMode`/`minGap`/`path.{style,depth,maxLength}` 及 `Backspace`/`u` 恢复继承，保留 `+/-` 增删行热键零冲突）。
  - 更新 `modals.go` 移除 `boxW < 36` 硬编码最小钳制，使极小视口弹窗宽 `<= W` 且高不越界。
  - 更新 `preview_dock.go`：`CycleCompactTab()` 同步更新 `d.Format`；`Render` 接收 `env` 与物理上限 `(boxWidth, maxBoxH)` 并透传 `Env` 至 `PreviewRequest`；移除 `innerW >= 40` / `w >= 40` 与 `max(16,...)`/`max(1,...)` 人工钳制，按 `canvasW = boxWidth - style.GetHorizontalFrameSize()` 与 `maxContentLines = maxBoxH - style.GetVerticalFrameSize()` 裁剪 ANSI 与硬折行 `UiTree` JSON（`canvasW<=0 || maxContentLines<=0` 返空串由外层省略）；`Wide 120` 在 `canvasW > 0` 按 `120` 生成并按 `canvasW` 水平裁剪。
  - 更新 `studio.go` 与 `wizard.go`：`WizardModel.buildDraftProfile()` 继承已有全局 `Layout` 基线；外层标题、导航/步进条、预览区、编辑区/弹窗与底栏统一按剩余物理空间分配（省略空块不留幽灵空行、移除 `bodyH>=4`/`vpW>=24`/`vpH>=2`/`navW>=20`/`boxW>=36` 硬编码下限、`<24` 列切换单当前分区标签 + 可滚动正文，末尾统一收口保证物理行数 `== H`、底栏 `H-1`、每行宽 `<= W`）；同步迁移 `tui/review_fixes_test.go`（Section 4 索引偏移）。
  - 同步补充 5 语 `locales/{en,zh-CN,zh-TW,ja,ko}.json` 全部新增 TUI 主题/边距/对齐/路径/恢复继承翻译键并更新 `translator_test.go:145` 必需键列表。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n && go vet ./...`
  预期：全部 TUI 与 i18n 测试通过，`go vet` 零告警。

- [x] **步骤 5：还原自查**
  - 运行交互式 `go run ./cmd/agent-hud config`（于临时 `HOME` / 隔离配置）与 `go run ./cmd/agent-hud init` 分别在 `120×36` 与 `90×24` 终端视口检查：Section 4 切换 `inherit` 与 6 套主题实时联动 `PreviewDock`（对照定稿 `final-hud-v2-r5.html` 6 套主题配色）、Section 2 调整边距/路径即时生效、按 `t` 切 `UiTree JSON` 硬折行不撑破底栏、中文/英文标签完整显示无原始键、`Ctrl+S` 无损保存。

- [x] **步骤 6：提交**
  `git commit -m "feat(T11): add TUI Studio theme/layout controls with scoped inherit, Wizard layout baseline, unified viewport guard, and 5-locale keys"`

红转绿记录：先行红绿 | `TestStudioScopedInheritBaseSwitchLongUiTreeJSONAndTinyViewport16x10`, `TestWizardInheritsGlobalLayoutAndTinyViewport16x10WithModal`, `TestFiveLocaleParityForPhase3TUIKeys` | 红：Section 4 缺 `theme.name` 与 `Backspace`/`u` 作用域恢复继承、`WizardModel.buildDraftProfile` 未继承全局 `Layout`、5 语词典缺 23 个新增 Phase 3 TUI 键 | 绿：`feat(T11)`（`tui` 32/32 + `i18n` 11/11 共 43 passed `-race` + `go vet ./...` 零告警 + 实跑 PTY `config` 与 `config --wizard` 120×36 / 90×24 还原自查全通过）

---

### 任务 12：CLI `preview --theme` / `inspect` 语言消费、既有 CLI 测试迁移与全量架构门禁

**交付与验证**：完成 `#3` 最终 CLI 入口总装、全部受影响既有 CLI 测试迁移与全量架构门禁终验：① `cli/root.go` 为 `agent-hud preview` 新增 `--theme <name>`（合法值为 6 套内置主题，非法值退出码 `2`），并让 `inspect` 三入口（`--plain`、非 TTY、交互式 TUI）直接消费 `report.EffectiveLocale` 不再绕过工作区限制重读调用目录语言；② 同步迁移 `cli/render_cli_test.go`（R5 TrueColor `#e0af68` 与顶空行）、`cli/preview_cli_test.go`（`paddingTop=1` 与 `full(80)` 不拆行）、`cli/doctor_cli_test.go:54`（`compact` 含顶空行为 3 行）；③ 核验五语词典全量键对齐、`TestASTArchitectureBoundaries`（含全部 `domain/*_test.go`）与 `TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` 零放宽全绿。对应 MODIFIED Requirement 8 及 Scenario（含 MODIFIED Requirement 4 Scenario ⑤ `inspect` CLI 三入口语言隔离验收）。

**文件**：
- 创建：`internal/adapter/inbound/cli/inspect_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/inbound/cli/preview_cli_test.go`、`internal/adapter/inbound/cli/render_cli_test.go`、`internal/adapter/inbound/cli/doctor_cli_test.go`、`internal/adapter/inbound/cli/inspect_cli_test.go`、`internal/adapter/outbound/i18n/translator_test.go`、`internal/arch_test.go`、`pi_embed_arch_test.go`

**接口**：
- 消费：`port.{PreviewRequest.Theme,InspectReport.EffectiveLocale}`（T01, T08）、全部服务与适配器（T05–T11）
- 产出：
  - CLI `agent-hud preview --theme <default|tokyo-night|catppuccin-mocha|nord|minimal-mono|capsule>`（非法主题退出码 `2`）
  - CLI `agent-hud inspect`（`--plain`/非 TTY/TUI 统一消费 `report.EffectiveLocale`）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/inbound/cli/preview_cli_test.go`（直译 MODIFIED Requirement 8 Scenario CLI `preview --theme`）：`TestPreviewCLIThemeFlagValidAndInvalidExit2` 验证 `preview --theme tokyo-night --width 120` 与 `preview --theme tokyo-night --host codex --format uitree` 均退出 `0` 并输出 `tokyo-night` 对应调色板；`preview --theme invalid` 退出 `2`。
  - `internal/adapter/inbound/cli/doctor_cli_test.go`（直译 MODIFIED Requirement 8 Scenario CLI `doctor`）：`TestDoctorCLIValidEmptyLayoutPassesSmoke` 在隔离临时目录写入合法配置 `layout.rows=[["duration"]]`，运行 `doctor --host all --json` 断言 `SmokeRenderOK==true && report.OK==true`。
  - `internal/adapter/inbound/cli/inspect_cli_test.go`（直译 MODIFIED Requirement 4 Scenario ⑤ `inspect` CLI 三入口语言隔离）：`TestInspectCLILocaleIsolationPlainNonTTYAndTUI` 在全局 `locale="en"`、当前目录 `.agent-hud.jsonc` 设 `locale="ja"`、`PWD="."`、目标快照 `NoWorkspace=true` 下，分别经 `inspect --plain`、非 TTY 与交互式 TUI 入口运行，断言实际配置读取参数为 `""` 且界面语言保持 `en`（非 `ja`）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestPreviewCLIThemeFlagValidAndInvalidExit2|TestDoctorCLIValidEmptyLayoutPassesSmoke|TestInspectCLILocaleIsolationPlainNonTTYAndTUI"`
  预期：断言失败（`preview` 无 `--theme` 标志、`inspect` 仍调用 `resolveConfiguredLocale(cwd, env)` 读出 `ja`）。

- [x] **步骤 3：最小实现**
  - 在 `internal/adapter/inbound/cli/root.go` 为 `preview` 子命令新增 `--theme` 标志（校验 6 套合法主题，非法返回退出码 `2`，透传至 `port.PreviewRequest.Theme`），并在 `inspect` 的 `--plain`/非 TTY/交互式 TUI 三分支改为优先消费 `report.EffectiveLocale`（仅在 `report.EffectiveLocale == ""` 时回退全局无工作区 `resolveConfiguredLocale("", env)`）。
  - 同步迁移 `cli/render_cli_test.go`（`#e0af68` 与顶空行）、`cli/preview_cli_test.go`（`paddingTop=1` 与 `full(80)` 单行）与 `cli/doctor_cli_test.go:54`（`compact` 含顶空行为 3 行）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli ./internal/adapter/outbound/i18n ./internal . -run "TestPreviewCLI|TestRenderCLI|TestDoctorCLI|TestInspectCLI|TestFiveLocale|TestRequiredKeys|TestASTArchitectureBoundaries|TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets" && go vet ./...`
  预期：全部通过，五语键集合 100% 相等，两项架构门禁测试零放宽全绿，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T12): add CLI preview --theme and inspect EffectiveLocale, migrate CLI tests, and verify arch gates"`

红转绿记录：先行红绿 | `TestPreviewCLIThemeFlagValidAndInvalidExit2`, `TestDoctorCLIValidEmptyLayoutPassesSmoke`, `TestInspectCLILocaleIsolationPlainNonTTYAndTUI` | 红：`preview` 无 `--theme` 标志、`inspect` 三入口调用 `LoadEffective` 传入非空 `cwd="."` 读出工作区 `ja` | 绿：`feat(T12)`（`cli` 57/57 + `i18n` + `TestASTArchitectureBoundaries` + `TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` + `app` inspect 4/4 + `tui` inspect 1/1 `-race` 全绿，`go vet ./...` 零告警；同步在 `cli/root.go` 注入 `inspectSvc.SetTranslator(p.tr)`、`app/inspect_service.go` 无 `cfgStore` 时留空 `EffectiveLocale` 交由回退全局解析、`tui/inspect.go` 刷新时同步 `rep.EffectiveLocale`）

---

## 执行记录

- **工作区与分支**：复用隔离工作区 `/Users/maverick/workspace/agent-hud/.worktrees/feature/hud-v2-overhaul`，分支 `feature/hud-v2-overhaul`（起点提交 `565c33a`），保留既有未跟踪的 `#1`/`#2` `acceptance/` 目录不动。
- **收尾预先决定**：做完再问。
- **偏差与任务外发现**：
  - T10：`adapters/pi/index.ts` 同步透传宿主 `visibleWidth` 给 `createPiHudExtension` 以在运行期接入 `safeTruncate` 最终宽度复核护栏。
  - T11：引导向导实际 CLI 入口为 `agent-hud setup` / `agent-hud config --wizard`（非 `init`），还原自查按实际命令 `agent-hud config --wizard` 执行；`StudioModel` 新增 `PreviewState()` 只读访问器供单测校验 `CompactTab`/`Format` 同步。
  - T12：`cli/root.go` 同步将 `p.tr` 注入 `inspectSvc.SetTranslator(p.tr)`；`app/inspect_service.go` 在 `s.cfgStore == nil` 时保持 `EffectiveLocale == ""` 以便未注入 `ConfigStore` 的既有调用方安全回退全局无工作区解析；`tui/inspect.go` 在 `applyReport` 同步消费非空 `rep.EffectiveLocale`。
  - 收尾任务外发现（既有基线缺陷，未越界修改）：`internal/app/v2_review_fixes_test.go:175`（`TestReviewAgyStopOmittedFullyIdleSubagentMutualExclusionAndTasksMerge`）使用硬编码旧时间戳 `time.Unix(1797160000, 0)`（`2026-12-13T11:06:40Z`）调用 `SessionSnapshotStore.LoadLatest`（24h 墙钟 TTL），已于独立 detached worktree 在基线提交 `565c33a` 复现失败（`BASELINE_RC=1`），属既有测试时间漂移缺陷，非 `#3` 回归。
  - 收尾审查修复：派发两位独立只读子代理审查 `565c33a...HEAD`，零高危问题；逐条核实并按先红后绿修复全部 3 项中级与 3 项低级发现（`layout/path.go` `tail` `len(segs)<=depth` 补齐 L1 缩写与去误补锚点、`uitree/limits.go` 单多-span `roleSegment` 省略号扁平化保行宽、`app/phase3_app_test.go` 收紧 `rules:1`/`rules:2` 断言、`layout/builder.go` 纯右侧单段对称保底与跨 span 复测、`app/uitree_validate.go` 大指数 DoS 预检、`adapters/pi/extension.ts` 首次渲染代次被取代不闪烁占位）。
- **界面还原自查记录**：
  - T05：运行 `go run ./cmd/agent-hud preview --width 140` 与 `--width 80` 核对宽/窄屏 ANSI 输出，对照 `final-hud-v2-r5.html` 源码确认：顶留白 1 行、左缩进 2 格、行末零未着色空格、三行右锚点对齐（Row1 `14m │ $0.48`、Row2 `68 tok/s`、Row3 `沙箱/会话`）、全高 `█░` + ` │ ` 与 R5 TrueColor SGR 一致（注：`NO_COLOR` 环境变量贯通与深路径样例按计划在 T08 补齐，当前 `ir.NoColor` 已由单测验证；未启动浏览器，以源码与原始 CLI 输出字节逐项核对）。
  - T06：运行 `go run ./cmd/agent-hud preview --host codex --format uitree --width 120` 与 `--width 80` 核对合法 JSON `UiTree`：根 `col(gap:0)`、左右 `justify:"between"`、`gap:4`、段内 `row(gap:0)` 保空格与双色条、段间 `row(gap:1)` 显式元素无裸字符串、默认 `status-*` 语义色、无 `file://` 与伪造空白节点。
  - T10：实跑真实 Go Companion Daemon + Pi `DaemonClient` 于 `140`/`80` 列 × `footer`/`below`/`above` 打印渲染行，对照 `final-hud-v2-r5.html` Pi 屏确认：`footer` 带 1 行顶留白（`hudNormalHeight=3`）与 2 格左缩进、`below`/`above` 紧贴无顶留白（`hudNormalHeight=2`）、80 列单行保留右锚点 `~68 tok/s` 且零溢出，共享在线 Daemon 下双窗口 `NO_COLOR`/胶囊降级与 `offline` 隔离全部生效。
  - T11：在隔离临时 `HOME`/`XDG_CONFIG_HOME` 真实 PTY 下分别运行 `agent-hud config`（`120×36` `zh-CN` 与 `90×24` `en`）及 `agent-hud config --wizard`（`120×36` 与 `90×24`，注：向导 CLI 子命令实为 `config --wizard`，非 `init`），核验 Section 4 `inherit` + 6 套内置主题实时联动 `PreviewDock` TrueColor/胶囊 SGR、Section 2 边距/路径即时生效、`t`×2 切换 `UiTree JSON` 硬折行不撑破底栏、中/英界面标签零原始键回退，以及 `Ctrl+S` 无损回写保留文件头注释。
