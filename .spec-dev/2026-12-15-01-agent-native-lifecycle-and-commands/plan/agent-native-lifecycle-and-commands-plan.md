# agent-native-lifecycle-and-commands 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：交付 `agent-hud v2` 路线图子项目 `#4 agent-native-lifecycle-and-commands`，落地无头 `--json` 生命周期引擎（`init --detect/--apply`、`config inspect/apply/themes/preview/undo/reset`、`doctor [--fix]`、`uninstall --plan/--apply`、`sync`）、四端统一 `/agent-hud <init|config|doctor|uninstall|sync>` 原生入口（含单源受管 Skill 锁序三态同步、Pi 原始包源快照与 Pi 原生 `ctx.ui` 交互）、带完整退出证明的无条件伴生 Daemon 关停与互斥日志化两阶段可恢复卸载，同时保留独立终端 Bubble Tea v2 TUI 与清晰二进制/`PATH` 指引。

**Spec**：`.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`（归属路线图 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md` 子项目 `#4`，已按第三方 Codex `gpt-6.3-astra max fast` 审查全部 26 项发现修订闭合；配套 [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)）

**非目标与全局约束**：
- **非目标**：不重设计 `#1`–`#3` 渲染排版、主题调色板、计费账本与配额仲裁逻辑；不移除或重写独立终端 Bubble Tea v2 TUI（`setup`/`config`/`inspect`/`-p`）；不自动修改用户 shell 启动脚本（`~/.zshrc`/`~/.bashrc`/`config.fish`/PowerShell Profile）或系统目录（`/usr/local/bin`/`~/.local/bin`）；不在 Claude 另建 `commands/*.md` 或复制多份 `SKILL.md`；不自动删除外部二进制、用户自定义配置副本/`locales/` 或跨仓库工作区 `.agent-hud.jsonc`；不引入外部 npm 运行依赖或 `postinstall` 脚本；完全忽略历史分支 `feature/hud-consistency`。
- **硬约束**：
  - `CGO_ENABLED=0` 六平台（`darwin/linux/windows` × `arm64/amd64`）纯静态单二进制；
  - 严守 `internal/arch_test.go`（`internal/` 零 `func init()`；`internal/domain/...` 含 `_test.go` 禁导 `adapter`/`app`/`charm.land`/`os`/`os/exec`/`net`/`io/fs`/`syscall`；`internal/port` 禁导 `adapter`/`app`/`charm.land`；`internal/app` 非测试禁导 `adapter`/`charm.land`）与 `pi_embed_arch_test.go`（根包 `pi_embed.go` 仅声明嵌入变量与 `embed`/`io/fs`，所有内嵌 TS/SKILL 零遗留死提示）；
  - 保持既有 `port.HostSettingsStore`、`port.ConfigStore`、`port.ConfigUseCase`、`port.DaemonController` 接口签名向后兼容（所有新增能力经非破坏可选端口或新增用例暴露，并配编译期 `var _ port.X = (*Impl)(nil)` 断言）；
  - 既有契约零破坏：`setup`/交互 `config`/`config --wizard`/`config --project --wizard` 在非 TTY 下恒返回退出码 `2` 且零写盘；既有 `HostSettingsStore.Unwire` / `agent-hud unwire` 在主槽位为第三方时保持返回 `port.ErrForeignStatusLine`（退出码 `3`）；`doctor`/`doctor --fix`/`sync` 保留既有退出码与全部既有标志（含 `sync` 的 `--config`/`--host`/`--background`）；
  - 展示脱敏与内部真实值隔离：内部安装/绑定/清理始终消费未脱敏真实值，最终序列化与通知边界统一经 `app.Redact*` 递归展示投影脱敏（路径用 `layout.RedactPathSensitive`，文本/错误/嵌套配置自由串如 `customSegments.*.command`/标签/`hostOverrides`/日志摘要用 `layout.RedactText`），绝不暴露凭据、邮箱、`agy-<12hex>` 或 `AccountEmailHash`；
  - 逐命令退出码矩阵（详见 Spec「关键决策」）：`init`（`0`/`1`/`2`/`3`）、`config inspect/apply/themes/preview/undo/reset`（`0`/`1`/`2`）、`doctor [--fix]`（`0`/`1`/`2`）、`sync`（`0`/`1`/`2`）、`uninstall`（`0`/`1`/`2`）；
  - 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 键对齐；提交时保留既有未跟踪的 `#1`/`#2`/`#3` `acceptance/` 目录不动。

**架构与关键取舍**：
遵循六边形单向依赖与 [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)：先在 `T01` 冻结可直接编译的全部新增端口、扁平 JSON DTO（含非 `omitempty` 布尔诊断字段）、递归输出脱敏投影、统一 CLI `--json` 错误信封与二进制/`PATH` 探测安装器（测试替身走构造选项，生产零测试环境变量），并立即接通 `doctor --json` 闭环；随后并行展开三条独立纵向切片——`T02`（JSONC 原子补丁引擎、双层候选校验、`PreviewDraft` 合并+ANSI 纯文本投影与无头 `config` 子命令）、`T03`（统一锁序受管 Skill 三态同步、分离建模归属/偏好/错误、Pi 原始包源快照、Agy 可注入二阶段回滚、Codex 完整三态决策矩阵与 `UnwireForUninstall`/`InspectHostDependencies`、`doctor --fix` 独立 `host.<h>.skill`）和 `T05`（`<CacheDir>/daemon-live.lock` 完整退场证明无条件 `DaemonShutdownController.Shutdown` 与有限受管白名单+XDG 重合保护 `UninstallCleaner`）；再由 `T04` 汇聚 `InitService` + `init` CLI、`T06` 汇聚互斥日志化 `UninstallService` + `uninstall` CLI；最后在 `T07` 落地 Pi 零外部依赖原生 `ctx.ui` 模块 `adapters/pi/commands.ts`（含 `uninstalling` 独占门禁、严格取消零写盘、冲突重确认、`cwd`/`PWD`/`--cwd` 同步与全隔离真实 E2E），在 `T08` 重写统一 `skills/agent-hud/SKILL.md`、更新四端插件清单并跑齐全部架构/内嵌/版本同步/官方插件校验（详见 Spec「方案设计与关键接口」）。

**界面定稿**：无（本特性交付无头 `--json` CLI、结构化 Agent Skill 与 Pi 原生 `ctx.ui` 对话框，不修改终端 HUD 视觉布局或独立 TUI Studio 页面布局）。

**测试命令**：
- 单个测试：`go test -race -count=1 ./<pkg> -run <TestName>`（TS：`node --test --test-name-pattern "<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./...`
- 受影响范围：`go test -race -count=1 . ./internal ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app ./internal/adapter/outbound/i18n && node --test adapters/pi/__tests__/*.test.ts`
- 全量：`go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 共享生命周期端口/扁平 DTO、递归脱敏投影、统一 `--json` 错误信封与二进制/`PATH` 管理器（含 `doctor --json` 闭环） | — | — | `port.ErrNoUndoBackup`；`port.{BinaryStatus,BinaryInstallResult,BinaryInspector,BinaryInstaller,InitUseCase,ConfigLifecycleUseCase,ConfigPatchStore,UninstallUseCase,UninstallHostStore,HostDependencySnapshot,DaemonShutdownController,UninstallFileCleaner}` 完整字段签名；`app/lifecycle_redact.go`；`paths.NewBinaryManager(opts ...BinaryOption)`；`cli.{hasJSONFlag,writeJSONError}`；`app.DoctorService.SetBinaryInspector` 与 `cli` `doctor [--cwd]` 二进制/`PATH` 输出 |
| T02 原子 JSONC 补丁引擎（双层校验+事务保护）与无头 `agent-hud config inspect/apply/themes/preview/undo/reset` | T01 | `port.{ErrNoUndoBackup,ConfigPatchRequest,ConfigPatchResult,ConfigPatchStore,ConfigLifecycleUseCase,ConfigInspectReport,ThemeCatalogReport,ConfigPreviewRequest,ConfigPreviewReport}`, `app.RedactProfileForOutput`, `cli.{hasJSONFlag,writeJSONError}` | `jsonc.Store.{ApplyPatch,HasUndo,LoadRawSparse}` + `Undo` 包装 `port.ErrNoUndoBackup`；`app.ConfigService.{Inspect,Apply,Themes,PreviewDraft,SetPreviewUseCase}`；`cli` `config inspect/apply/themes/preview` 与 `undo/reset --json`（保留非 TTY `setup`/`config` 退出码 `2`） |
| T03 统一锁序受管 Skill 三态同步、Pi 原始快照、`wire`/`unwire`/`UnwireForUninstall`/`InspectHostDependencies` 与 `doctor --fix` 联动 | T01 | `port.{UninstallHostStore,HostDependencySnapshot,WireStateInfo,HostUninstallResult,SkillSyncResult,WireOptions.SkipSkill,WireResult,HostWireStatus,HostCheck}` | `settings.WireStateRecord`（分离归属/偏好/错误字段 + 锁控 `mergeWireState` + 语义漂移）；`settings.piWireRecord`（原始包源快照）；`settings.JSONSettingsStore.{InspectHostDependencies,InspectWireState,UnwireForUninstall,EnsureManagedSkillOnly}` + `WithWriteAtomicHook` + `WireWithOptions` `--no-skill`/Skill 同步 + `Unwire` Agy 回滚与缺文件清理；`app.DoctorService`；`app.RepairService`（独立 `host.<h>.skill` + 宿主已绑路径优先）；`cli` `wire --no-skill` |
| T04 无头初始化服务与 CLI（`agent-hud init --detect/--apply`） | T01, T02, T03 | `port.{InitUseCase,BinaryInstaller,ConfigLifecycleUseCase,ConfigStore,HostSettingsStore,DoctorUseCase}`, `app.RedactInit*`, `cli.{hasJSONFlag,writeJSONError}` | `app.NewInitService(version string, binInstaller port.BinaryInstaller, cfgStore port.ConfigStore, cfgLifecycle port.ConfigLifecycleUseCase, settingsStore port.HostSettingsStore, doctorSvc port.DoctorUseCase) *InitService`；`cli/init_cmd.go` 与 `cli/root.go` `init` 子命令注册与可注入测试 `Deps` |
| T05 完整退场证明无条件 Daemon 关停与有限白名单/XDG 保护卸载清理器 | T01 | `port.{DaemonShutdownController,DaemonShutdownResult,UninstallFileCleaner,UninstallJournal,PurgeTargetInventory,PurgeOptions,PurgeStepResult}` | `daemon.Server` 持 `<CacheDir>/daemon-live.lock` 覆盖完整 `RunShutdownCoordinator`；`daemon.Controller.Shutdown(ctx)` / `daemon.Shutdown(ctx, socketPath, cacheDir)`；`paths.NewUninstallCleaner(env, opts...)`（含 `AcquireUninstallLock`、精确白名单、XDG 重合保护与平台锁定错误谓词） |
| T06 互斥日志化两阶段可恢复卸载服务与 CLI（`agent-hud uninstall --plan/--apply`） | T01, T03, T05 | `port.{UninstallUseCase,UninstallHostStore,DaemonShutdownController,UninstallFileCleaner,BinaryInspector}`, `app.RedactUninstall*`, `cli.{hasJSONFlag,writeJSONError}` | `app.NewUninstallService(version string, hostStore port.UninstallHostStore, daemonCtrl port.DaemonShutdownController, cleaner port.UninstallFileCleaner, binInspector port.BinaryInspector) *UninstallService`；`cli/uninstall_cmd.go` 与 `cli/root.go` `uninstall` 子命令注册与装配 |
| T07 Pi 扩展原生 `ctx.ui` 生命周期命令（`adapters/pi/commands.ts`）、卸载并发门禁与根包嵌入同步 | T02, T04, T06 | CLI 无头 `--json` 契约（`init`/`config`/`doctor`/`sync`/`uninstall`） | `adapters/pi/commands.ts`（`AGENT_HUD_SUBCOMMANDS`/`defaultExecCli`/`createLifecycleCommandHandler`）；`adapters/pi/extension.ts`（`ExtensionDeps.execCli`、`getArgumentCompletions`、`uninstalling` 并发门禁、`cwd`/`PWD`/`--cwd` 同步）；`pi_embed.go`、`pi_embed_arch_test.go`（含违禁词检查）与 `pi_embed_wire_test.go` 同步 |
| T08 统一结构化 `skills/agent-hud/SKILL.md`、四端插件清单同步与全量门禁收口 | T02, T04, T06, T07 | 全部 CLI 无头命令与 Pi 扩展命令契约 | 重写 `skills/agent-hud/SKILL.md`；更新 `.claude-plugin/{plugin,marketplace}.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`（含 `interface.defaultPrompt`）；同步五语词典（如有新键）；通过 `pi_embed_arch_test`、`codex_manifest_test`、`state_and_manifest.test.ts`、`bump-version.py --verify-sync`、`arch_test` 及 `claude`/`agy plugin validate` |

---

### 任务 1：共享生命周期端口/扁平 DTO、递归脱敏投影、统一 `--json` 错误信封与二进制/`PATH` 管理器（含 `doctor --json` 闭环）

**交付与验证**：冻结 `#4` 全部可直接编译的非破坏性入站/出站端口与完整扁平 JSON DTO（显式序列化布尔诊断字段、新增 `port.ErrNoUndoBackup`），建立 `app/lifecycle_redact.go` 递归外部展示脱敏投影（路径用 `RedactPathSensitive`，文本/配置自由串用 `RedactText`，内部磁盘操作零污染），落地跨平台只读 `BinaryStatus` 探测（含 `pathShadowed` 与空 `DataDir` fail-closed）与排他锁原子二进制安装器 `InstallToStable`（测试替身仅通过构造选项 `WithExecutablePathFn` 注入，绝不引入生产测试环境变量），抽象统一 CLI `--json` 预扫描错误信封，并立即接入 `DoctorService` 与 `agent-hud doctor --json` 打通首条真实端到端 CLI 闭环。对应 MODIFIED Requirement「环境诊断与安全自愈（`binary` 与脱敏部分）」及全特性共享契约底座。

**文件**：
- 创建：`internal/app/lifecycle_redact.go`、`internal/app/lifecycle_redact_test.go`、`internal/adapter/outbound/storage/paths/binary.go`、`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/json_error.go`、`internal/adapter/inbound/cli/doctor_binary_cli_test.go`
- 修改：`internal/port/inbound.go`、`internal/port/outbound.go`、`internal/app/doctor_service.go`、`internal/adapter/inbound/cli/root.go`、`internal/adapter/inbound/cli/sync.go`
- 测试：`internal/app/lifecycle_redact_test.go`、`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/doctor_binary_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：—
- 产出（全部精确签名与完整 JSON tag 在本任务冻结，后续任务直接消费）：
  - `internal/port/inbound.go`：
    - `var ErrNoUndoBackup = errors.New("no undo backup found")`
    - `BinaryStatus`：
      ```go
      type BinaryStatus struct {
          Version         string `json:"version"`
          CurrentPath     string `json:"currentPath,omitempty"`
          StablePath      string `json:"stablePath"`
          StableExists    bool   `json:"stableExists"`
          CurrentIsStable bool   `json:"currentIsStable"`
          NeedsInstall    bool   `json:"needsInstall"`
          InPath          bool   `json:"inPath"`
          PathResolved    string `json:"pathResolved,omitempty"`
          StableDirInPath bool   `json:"stableDirInPath"`
          PathShadowed    bool   `json:"pathShadowed"`
          Shell           string `json:"shell"`
          PathGuidance    string `json:"pathGuidance,omitempty"`
      }
      ```
    - `BinaryInstallResult`（匿名内嵌 `BinaryStatus`，保证 `binary.pathGuidance` / `binary.wiredBinaryPath` 扁平不嵌套第二层）：
      ```go
      type BinaryInstallResult struct {
          Action          string `json:"action"` // "installed"|"updated"|"up_to_date"|"skipped"|"failed"
          Reason          string `json:"reason,omitempty"`
          SourcePath      string `json:"sourcePath,omitempty"`
          TargetPath      string `json:"targetPath,omitempty"`
          WiredBinaryPath string `json:"wiredBinaryPath,omitempty"`
          BinaryStatus
      }
      ```
    - `DoctorReport.Binary *BinaryStatus`（`json:"binary,omitempty"`）；`HostCheck` 增 `SkillPath string` (`omitempty`)、`SkillStatus string` (`omitempty`)、`SkillError string` (`omitempty`)、`WireStatePresent bool`（**无 `omitempty`**）、`WireStateDrift bool`（**无 `omitempty`**）；`WireOptions.SkipSkill bool`；`WireResult` 增 `SkillPath string`、`SkillStatus string`、`SkillError string`（均 `omitempty`）。
    - `InitUseCase`：
      - `InitDetectRequest{HostFilter string; CWD string; Env map[string]string}`
      - `InitConfigStatus{GlobalPath string; GlobalExists bool; GlobalValid bool; GlobalError string; RawSHA256 string; EffectiveLocale string; EffectivePreset string; EffectiveTheme string}`
      - `InitHostCheck{HostCheck; RecommendedSelect bool; BackupExists bool}`
      - `InitDetectReport{OK bool; Binary BinaryStatus; Config InitConfigStatus; Hosts []InitHostCheck; Themes []string; Presets []string; Locales []string; PathStyles []string}`
      - `InitApplyRequest{Hosts []string; HostSelector string; ReplaceHosts []string; Preset, Theme, PathStyle, Locale, HUDLocale, Icons, ValueFormat, BarStyle, Currency, PackageDir string; NoInstallBinary, NoSkill, CheckSHA256 bool; ExpectedSHA256, CWD string; Env map[string]string; ExplicitConfigFlags bool}`
      - `InitHostResult{Host, Status, SettingsPath, Command, BackupPath, SkillPath, SkillStatus, SkillError, Message string; Replaced bool}`
      - `InitPostCheck{OK, ConfigValid, SmokeRenderOK bool}`
      - `InitApplyReport{OK bool; ErrorCode, Error string; ConflictHosts []string; Binary BinaryInstallResult; ConfigAction, ConfigPath, NewSHA256 string; Hosts []InitHostResult; PostCheck *InitPostCheck}`
      - `InitUseCase interface { Detect(ctx context.Context, req InitDetectRequest) (InitDetectReport, error); Apply(ctx context.Context, req InitApplyRequest) (InitApplyReport, int, error) }`
    - `ConfigLifecycleUseCase`：
      - `ConfigInspectReport{OK bool; Scope, Path string; Exists, Valid bool; ErrorCode, Error, RawSHA256 string; HasUndo bool; EditableRaw map[string]any; EditableProfile, EffectiveProfile config.Profile; HostOverrideKeys []string; SecurityWarnings []config.SecurityWarning}`
      - `ConfigPatchRequest{Project bool; CWD string; Set map[string]string; Unset []string; CheckSHA256 bool; ExpectedSHA256 string; DryRun bool}`
      - `ConfigPatchResult{OK, DryRun, Changed bool; Scope, Path, PreviousSHA256, NewSHA256 string; ChangedKeys, RemovedKeys []string; UndoAvailable bool; EffectiveProfile *config.Profile; SecurityWarnings []config.SecurityWarning}`
      - `ThemeCatalogItem{Name, Separator string; Capsule bool; Colors config.ThemeColors}`
      - `ThemeCatalogReport{OK bool; Themes []ThemeCatalogItem; Presets, PathStyles, Locales, ValueFormats, BarStyles, Icons, AlignModes []string}`
      - `ConfigPreviewRequest{HostID string; Width int; Format, Preset, Theme, PathStyle, Locale, HUDLocale, Icons string; Set map[string]string; Unset []string; Project bool; CWD string; Env map[string]string}`
      - `ConfigPreviewReport{OK bool; Host string; Width int; Format, Output string; Lines, PlainLines []string}`
      - `ConfigLifecycleUseCase interface { Inspect(cwd string, project bool) (ConfigInspectReport, error); Apply(req ConfigPatchRequest) (ConfigPatchResult, error); Themes() ThemeCatalogReport; PreviewDraft(ctx context.Context, req ConfigPreviewRequest) (ConfigPreviewReport, error) }`
    - `UninstallUseCase`：
      - `HostDependencySnapshot{Host string; ProbeComplete bool; ProbeError string; ReferencesManagedBinary, ReferencesCurrentBinary, ReferencesManagedPiPackage bool; BoundBinaryPaths, ActiveArtifacts []string}`
      - `UninstallRequest{Hosts []string; HostsExplicit, PurgeCache, PurgeConfig, PurgePiPackage, PurgeBinary, PurgeAll, PurgeExplicit, ConfirmPurge, Resume bool; CWD string; Env map[string]string}`
      - `UninstallStepPlan{ID, Phase, Target, Action string; Reversible, BackupAvailable bool; AffectedPaths []string; ForeignWarning, ManualNote string}`
      - `UninstallStepResult{ID, Phase, Target, Status, Message string; RestoredBackup bool; AffectedPaths []string}`
      - `UninstallJournalRequest{Hosts []string; PurgeCache, PurgeConfig, PurgePiPackage, PurgeBinary, PurgeAll bool}`
      - `UninstallJournalStep{ID, Phase, Target, Status, Message string; RestoredBackup bool; AffectedPaths []string; UpdatedAtUnix int64}`
      - `UninstallJournal{SchemaVersion int; RunID string; StartedAtUnix, UpdatedAtUnix int64; Request UninstallJournalRequest; Steps []UninstallJournalStep}`
      - `UninstallPlan{OK, HasUnfinishedJournal, RequiresConfirmPurge bool; JournalSummary *UninstallJournal; BlockingReasons []string; Dependencies []HostDependencySnapshot; Steps []UninstallStepPlan; ManualFollowups []string}`
      - `UninstallReport{OK bool; ErrorCode, Error, RunID string; Resumed bool; JournalPath string; ManualActionRequired bool; Steps []UninstallStepResult; ManualFollowups []string}`
      - `UninstallUseCase interface { Plan(ctx context.Context, req UninstallRequest) (UninstallPlan, error); Apply(ctx context.Context, req UninstallRequest) (UninstallReport, int, error) }`
  - `internal/port/outbound.go`：
    - `HostWireStatus` 增 `SkillPath, SkillStatus, SkillError string`、`WireStatePresent, WireStateDrift bool`
    - `BinaryInspector interface { InspectBinary(version string, env map[string]string) BinaryStatus }`
    - `BinaryInstaller interface { BinaryInspector; InstallToStable(ctx context.Context, version string, env map[string]string) (BinaryInstallResult, error) }`
    - `ConfigPatchStore interface { ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error); HasUndo(targetProject bool, cwd string) bool; LoadRawSparse(targetProject bool, cwd string) (map[string]any, error) }`
    - `WireStateInfo{Present, Drift, HooksInstalled, SkillManaged, SkillOptOut bool; BinaryPath, SettingsPath, StatusLineCmd, HooksPath, PiPackageSource, SkillPath, SkillSHA256, SkillLastStatus, SkillLastError string; WiredAtUnix int64}`
    - `SkillSyncResult{Host, Path, Status, Error string; Updated bool}`
    - `HostUninstallResult{Host, Status, SettingsPath, Message string; RestoredBackup bool; PreservedForeignSlots, RemovedArtifacts, RemainingBackups, AffectedPaths []string}`
    - `UninstallHostStore interface { InspectHostDependencies(host string) (HostDependencySnapshot, error); InspectWireState(host string) (WireStateInfo, error); UnwireForUninstall(host string) (HostUninstallResult, error); EnsureManagedSkillOnly(host string) (SkillSyncResult, error) }`
    - `DaemonShutdownController interface { Shutdown(ctx context.Context) (DaemonShutdownResult, error) }`
    - `PurgeTargetInventory{CacheDir, ConfigDir, DataDir, PiPackageDir, StableBinaryPath, WorkspaceConfigPath string; CacheExists, ConfigExists, PiPackageExists, StableBinaryExists, WorkspaceConfigExists, HasCustomLocales, HasUnrelatedConfigCopies, DirsOverlap bool; ExternalPathBinaries, CustomConfigFiles []string}`
    - `PurgeOptions{PreserveBackups, PreserveWireState bool; ProtectedPaths []string}`
    - `PurgeStepResult{Target, Status, Message string; RemovedPaths, PreservedPaths, ManualFollowups []string}`
    - `UninstallFileCleaner interface { AcquireUninstallLock() (func(), error); LoadJournal() (UninstallJournal, bool, error); SaveJournal(UninstallJournal) error; RemoveJournal() error; InspectPurgeTargets(cwd string) PurgeTargetInventory; PurgeTarget(target string, opts PurgeOptions) PurgeStepResult }`
  - `paths.NewBinaryManager(opts ...BinaryOption) *BinaryManager`（提供 `WithExecutablePathFn(fn func() (string, error))`、`WithGOOS(goos string)`；实现 `port.BinaryInstaller`，加 `var _ port.BinaryInstaller = (*BinaryManager)(nil)`）
  - `app/lifecycle_redact.go`：`RedactProfileForOutput(p config.Profile) config.Profile`、`RedactRawMapForOutput(m map[string]any) map[string]any`、`RedactDoctorReport(r port.DoctorReport) port.DoctorReport`、`RedactBinaryStatus(b port.BinaryStatus) port.BinaryStatus`、`RedactInitDetectReport`/`RedactInitApplyReport`/`RedactUninstallPlan`/`RedactUninstallReport`
  - `cli/json_error.go`：`hasJSONFlag(args []string) bool`、`writeJSONError(stdout io.Writer, code, msg string)`
  - `app.DoctorService.SetBinaryInspector(inspector port.BinaryInspector, env map[string]string)`

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/paths/binary_test.go`：
    - `TestInspectBinaryPathShadowingShellGuidanceAndEmptyDataDir`：覆盖 `SHELL=/bin/zsh`、`/bin/bash`、`/usr/local/bin/fish` 与 Windows `powershell`；验证(1) 稳定路径缺失不在 `PATH`：`StableExists=false, InPath=false, StableDirInPath=false, PathShadowed=false, PathGuidance!=""`；(2) **真正遮蔽场景**：同时把外部目录与 `<DataDir>/bin` 放入 `PATH` 且外部目录在前 → `InPath=true, StableDirInPath=true, PathShadowed=true, PathResolved=<external>`；(3) 空 `HOME`+空 `XDG_DATA_HOME` 时 `DataDir==""` → `InstallToStable` 返回 `Action="failed"`（绝不操作相对路径 `"agent-hud"`）。
    - `TestInstallToStableAtomicCopyUpToDateAndTestBinarySkip`：通过 `WithExecutablePathFn` 注入模拟独立可执行文件（不依赖生产环境变量），验证首次 `Action="installed"` + SHA-256 一致 + `0755`、二次 `Action="up_to_date"` 零写盘、变更后 `Action="updated"`、默认 `.test` 路径返 `Action="skipped"` (`Reason="test_binary"`) 零写盘。
  - `internal/app/lifecycle_redact_test.go`：
    - `TestLifecycleOutputRedactionMasksProfileSecretsAndPreservesLongLocalPaths`：构造含 `customSegments.probe.command="curl -H 'Authorization: Bearer sk-secret999999' https://a.test?token=abc user@example.com agy-0123456789ab"`、嵌套 `hostOverrides.codex.customSegments` 与超 60 字符合法路径的报告，验证输出投影彻底清除全部凭据/邮箱/`agy-0123456789ab` 且超 60 字符路径未被截断至 48 列，同时原对象未被原地修改。
  - `internal/adapter/inbound/cli/doctor_binary_cli_test.go`：
    - `TestDoctorJSONReportsBinaryPathGuidanceRedactionAndExplicitBooleans`：隔离运行 `cli.Run(ctx, []string{"doctor", "--host", "all", "--json"}, ...)`，**解析原始 `map[string]any`** 断言 `binary` 存在且含 `stableExists=false`、`inPath=false`、`stableDirInPath=false`、`pathShadowed=false`、`pathGuidance != ""`，每项 `hosts[i]` 显式包含 `wireStatePresent` 与 `wireStateDrift` 键；运行 `doctor --bad-flag --json` 断言退出码 `2`、stdout 单行 JSON `{"ok":false,"errorCode":"invalid_args",...}` 且 stderr 为空。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli -run "TestInspectBinary|TestInstallToStable|TestLifecycleOutputRedaction|TestDoctorJSONReportsBinary"`
  预期：编译/断言失败（新增端口类型、`BinaryManager`、`lifecycle_redact.go` 与 `DoctorReport.Binary` 尚未实现）。

- [ ] **步骤 3：最小实现**
  - 在 `internal/port/inbound.go` 与 `internal/port/outbound.go` 写入上述全部精确类型、哨兵错误与端口接口（保持 `port` 零 `adapter`/`app` 导入）。
  - 新建 `internal/app/lifecycle_redact.go` 实现递归输出脱敏投影（路径用 `layout.RedactPathSensitive`，其余字符串用 `layout.RedactText`）。
  - 新建 `internal/adapter/outbound/storage/paths/binary.go` 实现 `BinaryManager`（含跨平台 `PATH`/`Path` 查找、遮蔽检测、Shell 指引、空 `DataDir` fail-closed 与排他锁原子复制，**零生产测试环境变量**）。
  - 新建 `internal/adapter/inbound/cli/json_error.go`，让 `cli/sync.go` 复用；在 `app/doctor_service.go` 接入 `SetBinaryInspector` 并在返回前经 `RedactDoctorReport` 投影；在 `cli/root.go` 装配 `BinaryManager`（支持 `cli.Deps.BinaryInstaller` 供测试注入）、为 `runDoctor` 增加 `--cwd`、预扫描 `--json` 错误信封与文本模式二进制/`PATH` 展示。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli ./internal -run "TestInspectBinary|TestInstallToStable|TestLifecycleOutputRedaction|TestDoctorJSONReportsBinary|TestDoctor|TestSync|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，`TestASTArchitectureBoundaries` 零违规，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): freeze lifecycle ports/DTOs, recursive redaction, JSON error envelope, and binary/PATH inspector"`

红转绿记录：[执行时填写]

---

### 任务 2：原子 JSONC 补丁引擎（双层校验+事务保护）与无头 `agent-hud config inspect/apply/themes/preview/undo/reset`

**交付与验证**：落地单次文件锁事务内原子组合 `set + unset` 的 `jsonc.Store.ApplyPatch`，实现原始 JSON 补丁词法扫描（检重复键、未知顶层键、路径别名/父子重叠、递归 `null`、保留 `json.Number` 精度兼容 `1.0`/`2.4e1` 拒 `3.5`）、稀疏+合并后双层阈值校验、显式 `CheckSHA256` 乐观锁、无变化零写盘/首创建不写空 undo/正式写盘失败恢复原 undo、以及 `Undo` 包装 `port.ErrNoUndoBackup`；扩展 `app.ConfigService`（`Inspect`/`Apply`/`Themes`/`PreviewDraft`，其中 `PreviewDraft` 基于完整安全合并候选配置并同源渲染 ANSI 剥离生成真实 HUD `PlainLines`）；落地 CLI `config inspect/apply/themes/preview` 与 `undo/reset --json`，并保持非 TTY `setup`/`config`/`config --wizard` 退出码 `2` 零回归。对应 ADDED Requirement「无头配置检查、原子补丁、主题目录与零写盘预览」（4 个 Scenario）与 MODIFIED Requirement「独立终端 TUI 与非 TTY 兼容性保留」（1 个 Scenario）。

**文件**：
- 创建：`internal/adapter/outbound/storage/jsonc/patch.go`、`internal/adapter/outbound/storage/jsonc/patch_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cmd.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`、`internal/app/config_service.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/outbound/storage/jsonc/patch_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`、`internal/adapter/inbound/cli/tui_cli_test.go`

**接口**：
- 消费：T01 的 `port.{ErrNoUndoBackup,ConfigPatchRequest,ConfigPatchResult,ConfigPatchStore,ConfigLifecycleUseCase,ConfigInspectReport,ThemeCatalogReport,ConfigPreviewRequest,ConfigPreviewReport}`、`app.{RedactProfileForOutput,RedactRawMapForOutput}`、`cli.{hasJSONFlag,writeJSONError}`
- 产出：
  - `jsonc.Store` 实现 `port.ConfigPatchStore`（加 `var _ port.ConfigPatchStore = (*Store)(nil)`）：`ApplyPatch(req port.ConfigPatchRequest) (port.ConfigPatchResult, error)`、`HasUndo(targetProject bool, cwd string) bool`、`LoadRawSparse(targetProject bool, cwd string) (map[string]any, error)`；`jsonc.Store.Undo` 无备份时返回 `fmt.Errorf("%w: %s", port.ErrNoUndoBackup, undoPath)`
  - `app.ConfigService.SetPreviewUseCase(p port.PreviewUseCase)` 及实现 `port.ConfigLifecycleUseCase`（`Inspect`/`Apply`/`Themes`/`PreviewDraft`）
  - CLI `agent-hud config inspect|apply|themes|preview` 与 `undo|reset [--cwd <dir>] [--json]`

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/jsonc/patch_test.go`：
    - `TestApplyPatchAtomicSetUnsetOptimisticLockNoOpAndUndoSafety`：验证单次事务原子 `set+unset` 保注释与单 `.undo.jsonc`；验证 `CheckSHA256=true` 冲突返 `port.ErrConfigConflict` 且零写盘；验证 `CheckSHA256=true, ExpectedSHA256=""` 断言文件未创建；验证无变化补丁返回 `Changed=false` 不覆盖 `.undo.jsonc`；验证首次创建文件不写空 `.undo.jsonc`（`UndoAvailable=false`）；验证跨层合并后非法阈值（如全局 `warn=70` + 工作区 `critical=50`）被双层校验拒绝；验证写入目标文件失败时原 `.undo.jsonc` 未被破坏。
    - `TestApplyPatchRejectsProjectCustomSegmentsAliasesAncestorsNullAndDryRunZeroWrite`：独立子测试逐项验证：(a) `--project customSegments`；(b) 规范化路径别名（`layout.paddingLeft` vs `/layout/paddingLeft`）与父子重叠（`layout.rows` vs `layout.rows.0`）；(c) 精确整数 `1.0`/`2.4e1` 接受与 `3.5` 拒绝；(d) `DryRun=true` 空白目录零文件/零锁创建并返回安全合并后 `EffectiveProfile`。
  - `internal/adapter/inbound/cli/config_lifecycle_cli_test.go`：
    - `TestCLIConfigApplyAtomicOptimisticLockRedactionAndConflict`：Scenario 1（含敏感令牌 `customSegments`，验证输出零凭据泄露、`newSha256 != S1`、旧 `S1` 退 `1` `config_conflict`、无变化补丁不动 undo、非法合并阈值退 `2`）。
    - `TestCLIConfigApplyEachInvalidPatchCaseIndependentlyAndDryRun`：Scenario 2（**拆分为独立 `t.Run` 负例**，分别单点触发：`--project customSegments`、非精确浮点 `3.5`、未知顶层字段 `"extra":1`、重复 JSON 键、路径别名/父子重叠、递归 `null`、`--patch-json` 混用 `--set theme.icons=ascii` 均独立退 `2` 且零写盘；正例精确整数 `1.0`/`2.4e1` 退 `0`；`--dry-run` 退 `0` 零文件/零锁）。
    - `TestCLIConfigInspectCorruptAndUndoNoBackup`：Scenario 3（`inspect --json` 损坏配置退 `2`、原始 JSON 显式含 `ok=false, valid=false, errorCode="corrupt_config", hasUndo=false`；`undo --json` 无备份退 `2`、`errorCode="no_undo_backup"`；`inspect` 有效配置验证 `editableRaw` 保留显式空数组且敏感串已脱敏）。
    - `TestCLIConfigThemesAndPreviewProjectMergeAndUiTreePlainLines`：Scenario 4（全局 `locale="zh-CN"` + 工作区配置 + `config preview --project --host codex --format uitree --set theme.name=tokyo-night --width 120 --json` 退 `0`，验证保留全局 `zh-CN` 基线、`output` 为合法 `UiTree` JSON、`plainLines` 为真实 HUD 可读文本而非原始 JSON；另测合法空帧 `"null"` 时 `plainLines` 为 `[]`，磁盘零修改）。
    - `TestCLINonTTYSetupConfigPreservedWithHeadlessInspect`：MODIFIED Scenario（非 TTY `setup`/`config`/`config --wizard` 均退 `2` 且零写盘，提示包含 `init`/`config inspect`；`config inspect --json` 退 `0`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli -run "TestApplyPatch|TestCLIConfig|TestCLINonTTYSetupConfigPreserved"`
  预期：编译/断言失败（`ApplyPatch`/`HasUndo`/`LoadRawSparse` 与 `config inspect/apply/themes/preview` 尚未实现）。

- [ ] **步骤 3：最小实现**
  - 新建 `internal/adapter/outbound/storage/jsonc/patch.go` 实现 `ApplyPatch`、`HasUndo`、`LoadRawSparse`（复用 `hujson` + `parseProfileJSONC` + 精确整数规范化 + 路径规范化去重与祖先冲突检测 + 稀疏及合并后双层 `ValidateProfile` + 写盘失败回滚 `.undo.jsonc`）；在 `store.go` 让 `Undo` 包装 `port.ErrNoUndoBackup`。
  - 在 `internal/app/config_service.go` 实现 `Inspect`/`Apply`/`Themes`/`PreviewDraft`（输出前经 `RedactProfileForOutput`/`RedactRawMapForOutput` 投影；`PreviewDraft` 传入已合并生效候选 `DraftProfile`，`format=="uitree"` 时同源额外调用 `PreviewUseCase` `format="ansi"` 并剥离 SGR 生成 `PlainLines`，空帧返 `[]`）。
  - 新建 `internal/adapter/inbound/cli/config_lifecycle_cmd.go`（`hujson.Parse` 扫描 `--patch-json`/`--patch-stdin` 拒绝重复键/未知顶层字段/递归 `null`/非精确浮点，`flag.Visit` 判定 `--expected-sha256`）；更新 `cli/root.go` 挂载子命令、`undo`/`reset --json` 与非 TTY 提示更新（并装配 `configSvc.SetPreviewUseCase(previewSvc)`）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/app ./internal/adapter/inbound/cli -run "TestApplyPatch|TestCLIConfig|TestCLINonTTYSetupConfigPreserved|TestCLISetupConfig|TestCLIInspect|TestConfigService" && go vet ./...`
  预期：全部新增测试及 `tui_cli_test.go`（含 `TestCLISetupConfig*` 与 `TestCLIInspectAndShortFlag*`）与 `config_service_test.go` 全绿，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T02): add atomic JSONC patch store with post-merge validation and headless config CLI"`

红转绿记录：[执行时填写]

---

### 任务 3：统一锁序受管 Skill 三态同步、Pi 原始快照、`wire`/`unwire`/`UnwireForUninstall`/`InspectHostDependencies` 与 `doctor --fix` 联动

**交付与验证**：在统一宿主事务锁序（主配置锁 → Agy `hooks.json.lock` → Skill 锁 → `wire-state/<host>.lock`）下落地单源内嵌 `skills/agent-hud/SKILL.md` 保守三态同步（分离建模归属、偏好 `skillOptOut` 与错误诊断 `skillLastStatus`/`skillLastError`，升级失败不丢既有 `skillManaged` 归属，`wire` 文本输出非致命 Skill 告警）；补齐 Pi `backups/pi-wire.json` 原始包源变更快照与受控恢复；实现独立只读 `InspectHostDependencies`（覆盖 `Wired=false` 仍有文件残留的 Agy/Codex/Pi 状态）；修复 `Unwire` 缺失主文件清理与 Agy 二阶段写失败真实回滚（不吞错）；实现 `UnwireForUninstall` 完整第三方保留矩阵（含 Codex 独立 `provider`/`feature`/`mcp` 与部分消费保留 `codex-statusline.json`）；在 `DoctorService` 输出 4 增量字段并在 `RepairService` 联动独立 `host.<h>.skill`（Hooks 修复优先沿用宿主当前有效绑定路径）。对应 ADDED Requirement「受管用户 Skill 锁序三态同步、保护与 Pi 原始包源快照」（2 个 Scenario）及 MODIFIED Requirements「`wire`」「`doctor [--fix]`」「`unwire`」（3 个 Scenario）。

**文件**：
- 创建：`internal/adapter/outbound/storage/settings/skills_settings.go`、`internal/adapter/outbound/storage/settings/uninstall_host.go`、`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`
- 修改：`internal/adapter/outbound/storage/settings/wire_state.go`、`internal/adapter/outbound/storage/settings/json_settings.go`、`internal/adapter/outbound/storage/settings/hooks_settings.go`、`internal/adapter/outbound/storage/settings/codex_settings.go`、`internal/adapter/outbound/storage/settings/pi_settings.go`、`internal/app/doctor_service.go`、`internal/app/repair_service.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/adapter/outbound/storage/settings/ownership_and_hooks_test.go`、`internal/adapter/outbound/storage/settings/codex_settings_test.go`、`internal/adapter/outbound/storage/settings/pi_settings_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`、`internal/app/repair_service_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`

**接口**：
- 消费：T01 的 `port.{UninstallHostStore,HostDependencySnapshot,WireStateInfo,HostUninstallResult,SkillSyncResult,WireOptions.SkipSkill,WireResult,HostWireStatus,HostCheck}`
- 产出：
  - `settings.WireStateRecord` 增量字段：`SkillPath, SkillSHA256, SkillLastStatus, SkillLastError string`、`SkillManaged, SkillOptOut bool`；锁控 `mergeWireState`、`removeWireState(host) error`（仅忽略 `os.ErrNotExist`）与语义漂移判定
  - `settings.piWireRecord` 增量字段：`Action string`、`OriginalEntries []json.RawMessage`、`OriginalIndex int`
  - `settings.WithWriteAtomicHook(fn func(target string, data []byte) error)`（测试注入二阶段写失败验证真实回滚）
  - `settings.JSONSettingsStore` 实现 `port.UninstallHostStore`（加 `var _ port.UninstallHostStore = (*JSONSettingsStore)(nil)`）：`InspectHostDependencies`、`InspectWireState`、`UnwireForUninstall`、`EnsureManagedSkillOnly`
  - `app.RepairService`：独立 action ID `host.<h>.skill` + 后检校验；`EnsureHooksOnly` 优先从该宿主实时 owned `statusLine` 提取绑定二进制路径
  - CLI：`agent-hud wire --host <h> [--package-dir <path>] [--replace] [--no-skill]`（`SkillStatus == "error"` 时 stderr 输出脱敏非致命告警，退出码仍为 `0`）

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`：
    - `TestManagedSkillProtectsSymlinkParentSymlinkAndUnregisteredSameContent`：Scenario 1（Claude 文件 symlink、Agy 父目录 symlink、Codex 未登记同内容普通文件 → `WireWithOptions` 成功且 `SkillStatus=="foreign_preserved"`、`EnsureManagedSkillOnly` 跳过、`UnwireForUninstall` 均原样保留）。
    - `TestManagedSkillOptOutReenableUpgradeFailureRetentionAndPiSnapshotRestore`：Scenario 2（(a) Claude `--no-skill` 记 `skillOptOut=true`、`doctor --fix` 跳过、再次不带 `--no-skill` 的 `wire` 清除 `skillOptOut` 并安装受管 Skill；(b) Codex 旧版受管 Skill 升级遇只读错时保留 `skillManaged=true` + 旧 `skillSha256` 并记 `skillLastStatus="error"`，恢复可写后 `EnsureManagedSkillOnly` 更新新版，`UnwireForUninstall` 删文件及空目录；(c) Pi 原始对象包源 `{"source":"/opt/custom-agent-hud","skills":["x"]}` 被 `--package-dir` 替换后卸载恢复原对象与过滤字段，而 `migrated_legacy_npm` 卸载绝不恢复失效 `npm:agent-hud`；(d) 写 `wire-state` 失败时回滚新建 Skill 文件）。
    - `TestCLIWireReadOnlySkillDirKeepsPrimaryWireAndWarnsStderr`：MODIFIED `wire` Scenario（经真实 `cli.Run` 在 `${CLAUDE_CONFIG_DIR}/skills` `0500` 下执行 `wire --host claude`，断言退出码 `0`、主配置与 Hooks 正常写入、stderr 输出脱敏非致命 Skill 告警、`wire-state` 记 `skillManaged=false, skillLastStatus="error"`）。
    - `TestAgyUnwireStage2WriteFailureRollsBackCommittedSettingsAndReportsError`：MODIFIED `unwire` Scenario（通过 `WithWriteAtomicHook` 令 `settings.json` 先成功写入、随后 `hooks.json` 写入失败，断言 `Unwire("agy")` 返回错误且 `settings.json` 字节级恢复为调用前内容、原备份与 `wire-state` 均保留；另测 `hooks.json` 非 `ENOENT` 读错向上返回错误不吞错）。
    - `TestCodexAndAgyUnwireForUninstallDecisionMatrixAndPartialBackupRetention`：独立验证 Codex 完整矩阵（(1) provider 自有 + feature 原值 `absent|false|true` + 用户独立改 feature；(2) provider 第三方 + feature 三态 + MCP 自有/远程第三方/缺失；(3) 原 provider 为 `"default"`；(4) `codex-statusline.json` 含 provider+MCP 备份且仅消费 MCP 时保留未消费 provider 备份字段）以及 Agy 第三方 `statusLine` 保留 + 自有 Hook 剥离 + `"orca-status"` 保留。
    - `TestInspectHostDependenciesDetectsFilesEvenWhenWiredIsFalse`：覆盖 Agy（自有 `statusLine` + 第三方 hooks，`Wired=false`）、Codex（第三方 provider + 自有 MCP，`Wired=false`）、Pi（托管包损坏但 `packages[]` 仍引用，`Wired=false`）及解析失败 `ProbeComplete=false` 均准确回报文件依赖。
  - `internal/app/repair_service_test.go`（新增独立测试函数）：
    - `TestDoctorSemanticDriftAndIndependentSkillRepairWithBoundBinaryPath`：MODIFIED `doctor [--fix]` Scenario（Claude 修改无关 `settings.json` 字段 `wireStateDrift==false`；Agy 绑定至自定义有效路径 `/custom/bin/agent-hud` 且缺 Hooks 与 Skill → 首次 `doctor --fix` 同时产生 `host.agy.hooks=="fixed"`（Hook 使用 `/custom/bin/agent-hud`）与 `host.agy.skill=="fixed"`、合并保留 `wire-state` 双字段、Codex 未绑定保持 `skipped`；二次运行全部 `skipped`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings ./internal/app -run "TestManagedSkill|TestCLIWireReadOnlySkillDir|TestAgyUnwireStage2WriteFailure|TestCodexAndAgyUnwireForUninstall|TestInspectHostDependencies|TestDoctorSemanticDrift"`
  预期：编译/断言失败（新增文件、端口方法与回滚修复尚未实现）。

- [ ] **步骤 3：最小实现**
  - 更新 `wire_state.go`（新增 6 字段、`<DataDir>/wire-state/<host>.lock` 锁控 `readWireState`/`mergeWireState`、`removeWireState` 返回 error、语义漂移计算）。
  - 新建 `skills_settings.go`（严格锁序与父目录非 symlink 校验、保守三态分类、分离归属/偏好/错误持久化、新建后写 `wire-state` 失败回滚、升级失败保留旧归属、`EnsureManagedSkillOnly`）。
  - 新建 `uninstall_host.go`（四宿主 `InspectHostDependencies` 与 `UnwireForUninstall`，实现 Codex 完整决策矩阵与部分备份保留、Agy 双文件读后提交与真实回滚）。
  - 更新 `json_settings.go`、`hooks_settings.go`（不再吞掉 `writeWireState` 错误与 `unwireAgyHooks` 读错，接入 `WithWriteAtomicHook`）、`codex_settings.go`、`pi_settings.go`（`piWireRecord` 原始包源快照与受控恢复）、`app/doctor_service.go`、`app/repair_service.go`（独立 `host.<h>.skill` + 从宿主 owned `statusLine` 提取绑定二进制路径）、`cli/root.go`（`wire --no-skill` + stderr 非致命 Skill 告警）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings ./internal/app ./internal/adapter/inbound/cli && go vet ./...`
  预期：`settings`、`app`、`cli` 三个包全量测试（涵盖 `ownership_and_hooks_test.go`、`codex_settings_test.go`、`pi_settings_test.go`、`pi_embed_wire_test.go`、`review_fixes_v2_test.go`、`repair_service_test.go`、`doctor_fix_cli_test.go`）100% 通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T03): add locked Skill sync, Pi backup snapshots, dependency probes, UnwireForUninstall, and skill repair"`

红转绿记录：[执行时填写]

---

### 任务 4：无头初始化服务与 CLI（`agent-hud init --detect/--apply`）

**交付与验证**：落地 `app.InitService` 与 `agent-hud init --detect/--apply [--json]`，打通无 TTY 下的完整初始化闭环（零锁只读探测、显式目标第三方冲突预检零写入退出码 `3`、默认 `--hosts detected` 跳过第三方、原子安装稳定二进制、`--no-install-binary` 可识别名回退与发行包文件名拒绝、预检后并发外部修改冲突绝不覆写、递归脱敏输出与只读后置校验）。对应 ADDED Requirement「无头初始化探测与分步幂等应用（`agent-hud init`）」（全部 6 个 Scenario）。

**文件**：
- 创建：`internal/app/init_service.go`、`internal/adapter/inbound/cli/init_cmd.go`、`internal/adapter/inbound/cli/init_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `init` 子命令、`Deps.Init` 与 `Deps.BinaryInstaller` 装配）
- 测试：`internal/adapter/inbound/cli/init_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T01 的 `port.{InitUseCase,BinaryInstaller}`、`app.{RedactInitDetectReport,RedactInitApplyReport}`、`cli.{hasJSONFlag,writeJSONError}`；T02 的 `port.{ConfigLifecycleUseCase,ConfigStore}`；T03 的 `port.HostSettingsStore`（含 `SkipSkill`/`SkillStatus`）与 `port.DoctorUseCase`
- 产出：
  - `app.NewInitService(version string, binInstaller port.BinaryInstaller, cfgStore port.ConfigStore, cfgLifecycle port.ConfigLifecycleUseCase, settingsStore port.HostSettingsStore, doctorSvc port.DoctorUseCase) *InitService`（加 `var _ port.InitUseCase = (*InitService)(nil)`；从 `req.Env` 透传环境至 `binInstaller`）
  - CLI `agent-hud init --detect|--apply [flags] [--json]`（双入口 `cli.Run` 与 `Runner.Run` 一致）

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/cli/init_cli_test.go`（1:1 映射 Spec 全部 6 个 Scenario，测试二进制源严格通过 `paths.NewBinaryManager(paths.WithExecutablePathFn(...))` + `cli.Deps` 注入）：
    - `TestCLIInitDetectReadOnlyBinaryShadowingAndPathGuidance`：Scenario 1（无稳定二进制 + 遮蔽场景，校验原始 JSON 扁平键存在、6 主题、推荐选择与磁盘零创建）。
    - `TestCLIInitApplyExplicitForeignConflictZeroWriteExit3`：Scenario 2（Claude 第三方、Agy 未接线，`--hosts claude,agy` 无 `--replace-hosts` → 退 `3`、`foreign_conflict`、`conflictHosts=["claude"]`，三处配置零改动）。
    - `TestCLIInitApplyDefaultDetectedSkipsForeign`：Scenario 3（省略 `--hosts` 默认 `detected` 仅绑 Agy、Claude `skipped_foreign`、全局配置写 `tokyo-night`；重复执行幂等 `configAction="unchanged"`）。
    - `TestCLIInitApplyInstallsBinaryMergesConfigAndSyncsManagedSkill`：Scenario 4（注入临时可执行文件，验证原子复制 SHA-256、全局配置 `$schema`+注释保留、受管 Skill + `wire-state`、扁平 `binary.pathGuidance` & `binary.wiredBinaryPath`、`postCheck.ok=true`、`~/.zshrc` 未改）。
    - `TestCLIInitApplyNoInstallBinaryFallbackAndReleaseFilenameRejection`：Scenario 5（场景 A `/custom/bin/agent-hud` 退 `0` 并绑定该路径；场景 B `/downloads/agent-hud-darwin-arm64` 退 `2` `validation_error` 且零写盘）。
    - `TestCLIInitInvalidFlagsAndMidExecutionConcurrentConflict`：Scenario 6（(a) 缺/同传 `--detect`/`--apply`、`--replace-hosts` 含非目标宿主、非法 `--theme`、损坏配置均退 `2` 与单行 JSON 错误信封；(b) 注入钩子模拟预检通过后、正式提交前外部修改配置文件触发 `config_conflict` 退 `1` 或外部把宿主改为第三方触发 `foreign_conflict` 退 `3`，断言绝不覆写冲突目标且报告准确列出已完成与冲突步骤）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestCLIInit"`
  预期：失败（`unknown command: init`，退出码 `2`）。

- [ ] **步骤 3：最小实现**
  - 新建 `internal/app/init_service.go` 实现 `InitService`：
    - `Detect` 严格零锁只读聚合 `BinaryInstaller.InspectBinary(version, req.Env)`、`ConfigLifecycleUseCase.Inspect`、`DoctorUseCase.Diagnose` 与枚举。
    - `Apply` 先做零锁只读预检（标志校验、损坏配置/显式 `CheckSHA256` 预检、`--no-install-binary` 路径文件名核验、显式目标第三方冲突零写阻断退 `3`）；通过后按「`InstallToStable` → 持锁写全局配置（经 `ConfigLifecycleUseCase.Apply` 复检 `CheckSHA256`；已存在且无显式配置标志时跳过记 `unchanged`）→ 逐宿主 `WireWithOptions`（持宿主锁复检三态，遇并发第三方冲突停止覆写返 `3`）→ 只读 `DoctorUseCase.Diagnose`」分步执行，输出经 `RedactInitApplyReport` 投影。
  - 新建 `internal/adapter/inbound/cli/init_cmd.go`（`flag.Visit` 识别 `--expected-sha256` 及显式配置标志）；在 `cli/root.go` 注册 `init` 并完成装配。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal -run "TestCLIInit|TestASTArchitectureBoundaries" && go vet ./...`
  预期：6 组 Scenario 与架构测试全绿，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T04): implement InitService and headless agent-hud init --detect/--apply"`

红转绿记录：[执行时填写]

---

### 任务 5：完整退场证明无条件 Daemon 关停与有限白名单/XDG 保护卸载清理器

**交付与验证**：在 `daemon.Server.Run` 增设 `<CacheDir>/daemon-live.lock` 覆盖 `Listen()` 至 `RunShutdownCoordinator` + `cleanupSock()` 结束全周期，实现仅限卸载路径使用的无条件 `daemon.Controller.Shutdown(ctx)`（显式区分 `not_running`/`shutdown`/`removed_stale_socket`/`failed`，确保延迟刷盘完成后才返回 `shutdown`，拨号权限/超时错与 Windows 旧版 v1 `errPeerCredUnsupported` 一律 fail-closed 返 `failed`，同时保留普通 `ShutdownIfOutdated` 严格 semver 仲裁零变化）；落地 `paths.UninstallCleaner`（`<DataDir>/uninstall.lock` 互斥锁、原子 `0600` 卸载日志、严格有限受管文件白名单、XDG 目录重合/包含保护、空 `DataDir` fail-closed 与 Windows 运行中占用专属 `manual_required` 分类）。对应 ADDED Requirement「无条件安全伴生 Daemon 关停与完整退出证明」（2 个 Scenario）及卸载存储安全边界。

**文件**：
- 创建：`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`
- 修改：`internal/adapter/inbound/daemon/server.go`、`internal/adapter/inbound/daemon/shutdown.go`
- 测试：`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/inbound/daemon/shutdown_test.go`、`internal/adapter/inbound/daemon/review_shutdown_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`

**接口**：
- 消费：T01 的 `port.{DaemonShutdownController,DaemonShutdownResult,UninstallFileCleaner,UninstallJournal,PurgeTargetInventory,PurgeOptions,PurgeStepResult}`
- 产出：
  - `daemon.Server.Run`：持有 `<CacheDir>/daemon-live.lock` 直至 `RunShutdownCoordinator` 与 `cleanupSock()` 全部完成后释放
  - `daemon.Controller.Shutdown(ctx context.Context) (port.DaemonShutdownResult, error)` 与包函数 `daemon.Shutdown(ctx context.Context, socketPath, cacheDir string) (port.DaemonShutdownResult, error)`（加 `var _ port.DaemonShutdownController = (*Controller)(nil)`）
  - `paths.NewUninstallCleaner(env map[string]string, opts ...UninstallCleanerOption) *UninstallCleaner`（支持 `WithRemoveFileFn` 与 `WithRunningExeLockedPredicate` 精准区分 Windows 正在运行二进制占用与普通权限错误；加 `var _ port.UninstallFileCleaner = (*UninstallCleaner)(nil)`）

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/daemon/unconditional_shutdown_test.go`：
    - `TestUnconditionalShutdownWaitsForFullCoordinatorFlushOnSameAndDevVersions`：Scenario 1（分别启动同版本与 `"dev"` 版本真实 `daemon.Server`，挂载延迟 150ms 才置位 `flushed=true` 的 `Flusher`，调用 `Controller.Shutdown(ctx)`，**不在测试里额外 `<-done`**，直接断言返回 `Action=="shutdown"`、`Method=="ipc_shutdown"` 且 `flushed.Load()==true`、`<CacheDir>/daemon-live.lock` 已释放、socket 已移除；另测短超时 `ctx` 返回 `Action=="failed"`）。
    - `TestUnconditionalShutdownStaleSocketDialErrorAndNonDaemonFailClosed`：Scenario 2（(a) 残留死 socket 且无活 `daemon-live.lock` → `removed_stale_socket`；(b) 无 socket 且无活锁 → `not_running`；(c) 拨号权限错/超时 → `failed` 绝不误判为 `not_running`；(d) 非 daemon / 未过四重 OS peer-cred 校验端点 → 不发信号、目标存活且返回 `failed`）。
  - `internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`：
    - `TestUninstallCleanerLockJournalFiniteWhitelistAndXDGOverlapProtection`：验证 `AcquireUninstallLock` 互斥、`SaveJournal`/`LoadJournal`/`RemoveJournal` `0600` 原子读写；验证 `PurgeTarget("config")` 仅删精确白名单（`config.jsonc`/`config.undo.jsonc`/`config.corrupt-<unix>-<hex4>.jsonc`/`config.jsonc.lock`）且**保留** `config.mybackup.jsonc` 与 `locales/custom.json`；验证 **XDG 目录完全重合（`ConfigDir==CacheDir==DataDir`）及嵌套包含**场景下执行 `PurgeTarget("cache")` 绝不误删 `config.jsonc`、`backups/`、`wire-state/`、`uninstall-journal.json` 或 `bin/agent-hud`；验证 `PurgeTarget("binary")` 拒删 symlink 与外部 `PATH` 二进制且空 `DataDir` fail-closed。
    - `TestUninstallCleanerDistinguishesWindowsRunningLockFromGenericPermissionError`：分别注入「确认的运行中占用错」与「普通 `EACCES` 权限错」，验证前者 `PurgeTarget("binary")` 返回 `Status=="manual_required"` 附精确删除命令，后者返回 `Status=="failed"`（绝不误报成功）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/paths -run "TestUnconditionalShutdown|TestUninstallCleaner"`
  预期：编译/断言失败（`daemon-live.lock`、`Controller.Shutdown` 与 `paths.UninstallCleaner` 尚未实现）。

- [ ] **步骤 3：最小实现**
  - 在 `daemon/server.go` 中于 `Listen()` 成功后、`defer` 链最外层（晚于 `RunShutdownCoordinator` 和 `cleanupSock()` 执行释放）持有 `<CacheDir>/daemon-live.lock`（使用现有 `paths.AcquireFileLock` / PID+token 语义）。
  - 在 `daemon/shutdown.go` 提取 `shutdownDaemon(ctx context.Context, socketPath string, cacheDir string, expectedVersion string, requireOutdated bool) (port.DaemonShutdownResult, error)`：`ShutdownIfOutdated` 保持 `requireOutdated=true` 与全部既有语义零变动；新增 `Shutdown` / `Controller.Shutdown` 传 `requireOutdated=false`，区分 `not_running`（仅 `ENOENT`/pipe 缺失且 `daemon-live.lock` 非活）与拨号权限/超时 `failed`，`waitForDaemonFullExit` 同时等待 `!Probe.Running`、**`daemon-live.lock` 释放/非活**及已知 peer PID 退出；Windows 旧版 v1 继续走 `errPeerCredUnsupported` fail-closed 返 `failed`。
  - 新建 `internal/adapter/outbound/storage/paths/uninstall_cleaner.go` 实现 `UninstallCleaner`（`<DataDir>/uninstall.lock`、原子日志、有限白名单正则 `^config\.corrupt-\d+-[0-9a-f]{4}\.jsonc$`、XDG 目录规范路径重合/包含保护、空 `DataDir` 拒操作、平台锁定谓词区分 `manual_required` vs `failed`）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/paths && go vet ./...`
  预期：`daemon` 与 `paths` 两个包全部测试（含 `shutdown_test.go`、`review_shutdown_test.go` 与新增测试）100% 通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T05): add full-drain daemon shutdown and finite-whitelist XDG-safe uninstall cleaner"`

红转绿记录：[执行时填写]

---

### 任务 6：互斥日志化两阶段可恢复卸载服务与 CLI（`agent-hud uninstall --plan/--apply`）

**交付与验证**：落地 `app.UninstallService` 与 `agent-hud uninstall --plan/--apply [--json]`，串通独立只读 `HostDependencySnapshot` 跨宿主依赖预检、`<DataDir>/uninstall.lock` 互斥与 `in_progress` 步骤检查点日志、Phase A 尽力执行（四宿主 `UnwireForUninstall` + 完整退场 `DaemonShutdownController.Shutdown`）与 Phase B 严格门控、4 态 `--resume`（含恢复期重检已完宿主后置条件与依赖重检）、按序 `cache → pi_package → config → data_residuals(仅 --purge all) → binary` 清理（任一 Phase B 硬失败或日志写错立即停止后续步骤）、递归输出脱敏与 `manualFollowups` 指引。对应 ADDED Requirement「两阶段互斥日志化可恢复安全卸载（`agent-hud uninstall --plan/--apply`）」（全部 4 个 Scenario）。

**文件**：
- 创建：`internal/app/uninstall_service.go`、`internal/adapter/inbound/cli/uninstall_cmd.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `uninstall` 子命令与 `Deps.Uninstall` 装配）
- 测试：`internal/adapter/inbound/cli/uninstall_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T01 的 `port.{UninstallUseCase,UninstallRequest,UninstallPlan,UninstallReport,BinaryInspector}`、`app.{RedactUninstallPlan,RedactUninstallReport}`、`cli.{hasJSONFlag,writeJSONError}`；T03 的 `port.UninstallHostStore`；T05 的 `port.{DaemonShutdownController,UninstallFileCleaner}`
- 产出：
  - `app.NewUninstallService(version string, hostStore port.UninstallHostStore, daemonCtrl port.DaemonShutdownController, cleaner port.UninstallFileCleaner, binInspector port.BinaryInspector) *UninstallService`（加 `var _ port.UninstallUseCase = (*UninstallService)(nil)`；从 `req.Env` 透传环境至 `binInspector`）
  - CLI `agent-hud uninstall --plan|--apply [--hosts all|<h1,h2>] [--purge-cache] [--purge-config] [--purge-pi-package] [--purge-binary] [--purge all] [--confirm-purge] [--resume] [--cwd <dir>] [--json]`

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/cli/uninstall_cli_test.go`（1:1 映射 Spec 全部 4 个 Scenario + 并发/Phase B 中断边界）：
    - `TestCLIUninstallPlanReadOnlyDependenciesForeignAndWorkspaceNotice`：Scenario 1（Claude 已接线、Codex 主槽位第三方但 MCP 自有、`cwd` 有 `.agent-hud.jsonc` → `--plan --purge all --json` 退 `0`，原始 JSON 显式含 `requiresConfirmPurge=true`、`hasUnfinishedJournal=false`、`dependencies` 快照、`manualFollowups` 含工作区提醒，零磁盘写入且无日志/锁文件）。
    - `TestCLIUninstallApplyBlocksConfirmPurgeAndNonWiredHostFileDependencies`：Scenario 2（(1) 缺 `--confirm-purge` 退 `2` `purge_confirmation_required`；(2) Codex 主槽位第三方但自有 MCP 引用二进制 `Wired=false` → `--hosts claude --purge-binary --confirm-purge` 退 `2` `active_hosts_depend_on_target`；(3) Pi 托管包损坏但 `packages[]` 仍引用 `Wired=false` → `--hosts claude --purge-pi-package --confirm-purge` 退 `2` `active_hosts_depend_on_target`；(4) 无 `--plan`/`--apply`、同传两者或 `--purge bad` 退 `2` `invalid_args`；全部零写盘）。
    - `TestCLIUninstallApplyPreservesForeignPrimarySlotsAndPartialBackups`：Scenario 3（Agy 第三方 `statusLine`+`"orca-status"`+自有 Hook；Codex 第三方 provider+`tui_extensions_statusline=true`+自有 MCP+含双字段 `codex-statusline.json` → 退 `0`，两宿主均 `partial_foreign_preserved`，第三方项、`tui_extensions_statusline=true` 与未消费 provider 备份字段均完好保留，自有残余全部清理）。
    - `TestCLIUninstallApplyPhaseAFailureResumePostConditionXDGOverlapAndPhaseBStop`：Scenario 4（(1) Claude 目录只读 + Agy 已接线 + `config.mybackup.jsonc` + `locales/custom.json` + 外部二进制 → 首次 `--apply --purge all --confirm-purge --json` 退 `1` `partial_failure`，Agy `done`、Claude `failed`、Phase B 全 `blocked_by_prior_failure`、日志与备份保留；(2) 无日志 `--resume` 退 `2` `no_uninstall_journal`；(3) 未完成日志不传 `--resume` 重跑退 `2` `unfinished_uninstall_journal`；(4) `--resume` 传冲突 `--hosts claude` 退 `2` `resume_plan_mismatch`；(5) 恢复 Claude 可写且期间重新接线 Agy 后执行 `--apply --resume --confirm-purge --json` → 退 `0`，重检发现 Agy 重新接线并再次解绑，Claude 解绑，Phase B 精确清理且完好保留 `config.mybackup.jsonc`/`locales/custom.json`/外部二进制，最后清日志；(6) 独立子测试覆盖 XDG 重合（`ConfigDir==CacheDir==DataDir`）、并发持有 `uninstall.lock` 返回退出码 `1`、Phase B `purge.cache` 失败立即阻断 `purge.binary` 并保留日志、以及仅确认的 Windows 锁定二进制返 `manual_required` 退出码 `0` 而普通权限错返 `failed` 退出码 `1`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestCLIUninstall"`
  预期：失败（`unknown command: uninstall`，退出码 `2`）。

- [ ] **步骤 3：最小实现**
  - 新建 `internal/app/uninstall_service.go` 实现 `UninstallService`：
    - `Plan` 严格零锁零写盘，调用 `InspectHostDependencies`、`InspectPurgeTargets`、`LoadJournal` 与 `BinaryInspector` 组装完整计划与依赖阻断提示。
    - `Apply` 前置校验参数、`--confirm-purge`、获取 `AcquireUninstallLock()`、校验 4 态 `--resume` 与不可变请求匹配、前置依赖快照检查；每步执行前写 `in_progress` 检查点、执行后写终态（任意 `SaveJournal` 失败立即中止退 `1`）；Phase A 尽力执行目标宿主（`--resume` 时已 `done` 宿主仍经 `InspectHostDependencies` 重检后置条件，若仍有残留则重新解绑）+ `daemonCtrl.Shutdown(ctx)`（仅 `not_running`/`shutdown`/`removed_stale_socket` 放行 Phase B）；Phase A 零失败且再次复核依赖快照通过后按序执行 Phase B（任一步 `failed` 立即阻断后续步骤）；全步完成后删日志并经 `RedactUninstallReport` 投影返回。
  - 新建 `internal/adapter/inbound/cli/uninstall_cmd.go`（`flag.Visit` 识别 `--resume` 显式覆写标志、校验 `--purge` 仅接受 `"all"`）；在 `cli/root.go` 注册 `uninstall` 并装配 `UninstallService`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal -run "TestCLIUninstall|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部卸载测试与架构测试通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T06): implement locked two-phase journaled UninstallService and uninstall CLI"`

红转绿记录：[执行时填写]

---

### 任务 7：Pi 扩展原生 `ctx.ui` 生命周期命令（`adapters/pi/commands.ts`）、卸载并发门禁与根包嵌入同步

**交付与验证**：新建零外部依赖模块 `adapters/pi/commands.ts` 实现 `/agent-hud` 11 子命令自动补全（导出名统一 `AGENT_HUD_SUBCOMMANDS`）、无参交互总菜单及 `init`/`config`（5 大高频分组 + 预览 + 乐观锁保存 + 冲突重新确认严禁自动重提交 + 刷新 HUD）/`doctor`（诊断 + 可选修复）/`sync`/`uninstall`（显式选择 Phase A 仅解绑 vs Phase A+Phase B 清理 → 二次确认取消整体零调用并保留原表面 → 卸载期间通过 `uninstalling` 独占门禁阻断一切重连/重载/会话重挂载）原生 `ctx.ui` 工作流；所有 CLI 调用统一传 `--cwd <ctx.cwd>` 并同步子进程 `env.PWD = ctx.cwd`；保留既有 6 个表面控制子命令与非 UI/缺二进制优雅降级；同步更新 `pi_embed.go`、`pi_embed_arch_test.go`（含 `commands.ts` 违禁旧提示检查）与 `pi_embed_wire_test.go` 提取完整性验证。对应 ADDED Requirement「Pi 扩展原生 `ctx.ui` 生命周期命令、严格取消与卸载独占门禁」（全部 3 个 Scenario）。

**文件**：
- 创建：`adapters/pi/commands.ts`、`adapters/pi/__tests__/lifecycle_commands.test.ts`
- 修改：`adapters/pi/extension.ts`、`pi_embed.go`、`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`
- 测试：`adapters/pi/__tests__/lifecycle_commands.test.ts`、`adapters/pi/__tests__/extension_ui.test.ts`、`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`

**接口**：
- 消费：T02（`config inspect/apply/themes/preview/undo/reset --json`）、T04（`init --detect/--apply --json`）、T06（`uninstall --plan/--apply --json`）与既有 `doctor [--fix] --json`、`sync --json`
- 产出：
  - `adapters/pi/extension.ts` 扩展 `ExtensionDeps.execCli?: (binaryPath: string, args: string[], opts?: { cwd?: string; env?: NodeJS.ProcessEnv; timeoutMs?: number }) => Promise<{ code: number; stdout: string; stderr: string }>`，新增 `uninstalling` 独占状态门禁
  - `adapters/pi/commands.ts`：`AGENT_HUD_SUBCOMMANDS`（11 子命令补全项）、`defaultExecCli`（`node:child_process.execFile`，无 shell 注入，同步 `env.PWD = opts.cwd`）、`createLifecycleCommandHandler(hooks)`
  - `pi_embed.go` 追加 `adapters/pi/commands.ts`；`pi_embed_arch_test.go` 追加至 `requiredFiles` 与违禁词检查列表；`pi_embed_wire_test.go` 验证提取目录含 `adapters/pi/commands.ts`

- [ ] **步骤 1：写失败测试**
  - `adapters/pi/__tests__/lifecycle_commands.test.ts`：
    - `Pi /agent-hud config applies via 5-category ctx.ui menu with synced cwd/PWD, cancels cleanly, and re-confirms on config_conflict`：Scenario 1（验证(a) 进程继承 `PWD=/stale/dir`、会话 `ctx.cwd="/real/ws "` 含尾随空格时，CLI 参数含 `--cwd /real/ws ` 且子进程 `env.PWD === "/real/ws "`；(b) 正常应用并触发 HUD 重绘；(c) 任意 `select`/`confirm` 取消返回 `undefined`/`false` 时零写命令调用且表面不变；(d) `config_conflict` 时**绝不自动重提交**，重新 `inspect` 通知差异并需用户再次明确确认）。
    - `Pi /agent-hud uninstall aborts with zero calls on cancel and holds uninstalling mutex blocking reconnect/reload during apply`：Scenario 2（验证(a) 用户在二次 `confirm` 返回 `false` 时整体中止、**`execCli` 零次调用 `uninstall --apply`**、原 `footer` 表面和客户端连接保持不变；(b) 确认后先置 `uninstalling=true` 切 `off` 断连，在挂起的 `execCli` 期间并发触发 `/agent-hud reload`、`/agent-hud footer`、`session_start` 与迟到渲染响应均被门禁拦截零重连，完成后停在 `off` 并通知结果与脱敏 `manualFollowups`）。
    - `Pi /agent-hud degrades gracefully without hasUI or missing binary while preserving 6 legacy subcommands and 11 completions`：Scenario 3（`mode="print"` / `hasUI=false` 与 `resolveBinary -> null` 均零异常、不调 `ctx.ui.select`、发出可读通知；校验 `getArgumentCompletions` 覆盖全部 11 子命令、`init`/`doctor --fix`/`sync` 交互路径与既有 `footer|below|above|off|status|reload` 零变化）。
    - `Pi lifecycle commands full-isolation E2E against real compiled agent-hud binary`：在临时目录 `go build` 编译真实二进制并**显式隔离全部 12 项环境变量**（`HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`XDG_DATA_HOME`/`CLAUDE_CONFIG_DIR`/`ANTIGRAVITY_CLI_CONFIG_DIR`/`ANTIGRAVITY_HOOKS_PATH`/`ANTIGRAVITY_SKILLS_DIR`/`CODEX_HOME`/`PI_CODING_AGENT_DIR`/`AGENT_HUD_SOCKET`/`PATH` + 工作区 `PWD` 含尾随空格），真实跑通 `/agent-hud init` → `/agent-hud config` → `/agent-hud doctor` → `/agent-hud uninstall`，断言磁盘真实结果且宿主真实用户目录零触碰。
  - 更新 `pi_embed_arch_test.go`（将 `adapters/pi/commands.ts` 加入 `requiredFiles` 与违禁词检查）与 `internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`（断言提取目录存在 `adapters/pi/commands.ts`）。

- [ ] **步骤 2：确认有效红**（两条命令独立执行，不以 `&&` 串联）
  运行 1：`node --test adapters/pi/__tests__/lifecycle_commands.test.ts`
  预期 1：TS 测试因缺失 `adapters/pi/commands.ts` 与新命令分支失败。
  运行 2：`go test -race -count=1 . ./internal/adapter/outbound/storage/settings -run "TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets|TestPiEmbedded"`
  预期 2：Go 根包门禁因 `PiPackageFS` 缺 `adapters/pi/commands.ts` 失败。

- [ ] **步骤 3：最小实现**
  - 新建 `adapters/pi/commands.ts`：实现 `AGENT_HUD_SUBCOMMANDS`、`defaultExecCli`（同步 `env.PWD = cwd`、`--cwd <cwd>`、无 shell 注入）、无参交互菜单、`init` / `config`（5 大高频分组 + 预览 + 取消零写盘 + `config_conflict` 重查提醒后由用户手动重选确认）/ `doctor` / `sync` / `uninstall`（明确区分 Phase A 仅解绑与 Phase A+Phase B，二次确认拒绝则整体零调用中止，确认后调用 `beginUninstall()` 锁闭并发再执行）。
  - 更新 `adapters/pi/extension.ts`：添加 `ExtensionDeps.execCli`、`uninstalling` 独占状态门禁（拦截 `mountSurface`/`scheduleRender`/`dispatchRender`/`reload`/表面切换/`session_start` 并发激活）、挂载 `getArgumentCompletions` 与 `createLifecycleCommandHandler`。
  - 更新 `pi_embed.go` `//go:embed` 追加 `adapters/pi/commands.ts`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`node --test adapters/pi/__tests__/*.test.ts && go test -race -count=1 . ./internal/adapter/outbound/storage/settings -run "TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets|TestPiEmbedded" && go vet ./...`
  预期：全部 Pi Node 测试、根包内嵌与提取门禁及 `go vet` 全绿。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T07): add Pi native ctx.ui lifecycle commands with uninstall concurrency guard and embed sync"`

红转绿记录：[执行时填写]

---

### 任务 8：统一结构化 `skills/agent-hud/SKILL.md`、四端插件清单同步与全量门禁收口

**交付与验证**：重写单源 `skills/agent-hud/SKILL.md` 为四端统一 `/agent-hud <init|config|doctor|uninstall|sync>` 结构化原生多选问答与无头 `--json` 引擎手册（含 5 大高频配置分组、第三方冲突确认、配置冲突重确认、两步卸载二次确认、独立终端 TUI Config Studio 入口及二进制/`PATH` 指引，严守既有测试锚点与违禁旧文案红线）；同步更新 `.claude-plugin/{plugin,marketplace}.json`、`.antigravity-plugin/plugin.json`（`suggestedPrompts`）、`.codex-plugin/plugin.json`（`interface.defaultPrompt`，保留 `skills` 与 `mcpServers` 路径）元信息与推荐提示词；运行 `python3 scripts/bump-version.py --verify-sync` 及全部架构、内嵌、五语、清单与官方插件校验器。对应 ADDED Requirement「统一结构化 Agent Skill 与四端插件清单同步」（1 个 Scenario）。

**文件**：
- 修改：`skills/agent-hud/SKILL.md`、`.claude-plugin/plugin.json`、`.claude-plugin/marketplace.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`、`internal/adapter/inbound/cli/codex_manifest_test.go`
- 测试：`pi_embed_arch_test.go`、`internal/adapter/inbound/cli/codex_manifest_test.go`、`adapters/pi/__tests__/state_and_manifest.test.ts`、`internal/adapter/outbound/i18n/translator_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T02/T04/T06 全部 CLI 无头 `--json` 命令签名、T07 Pi `/agent-hud` 11 子命令契约
- 产出：
  - 单源 `skills/agent-hud/SKILL.md`（被 `pi_embed.go`、受管 Skill 同步、Pi 包与三端插件清单共同消费）
  - 更新后的四端插件清单与全量静态门禁断言（含 `scripts/bump-version.py --verify-sync`）

- [ ] **步骤 1：写失败测试**
  - 在 `internal/adapter/inbound/cli/codex_manifest_test.go` 新增 `TestUnifiedSkillAndPluginManifestsV2LifecycleParity`：
    - 断言 `skills/agent-hud/SKILL.md` 包含统一无头子命令契约（`init --detect --json`、`init --apply`、`config inspect --json`、`config apply`、`config themes --json`、`config preview`、`doctor --fix --json`、`sync --json`、`uninstall --plan --json`、`uninstall --apply`、`--confirm-purge`、`--replace-hosts`），继续保留既有必需锚点（`--host codex`、`/statusline`、`agent-hud mcp`），严禁包含 `pi install npm:agent-hud` 与 `scripts/ensure-binary.sh`；
    - 断言 `.antigravity-plugin/plugin.json` 的 `suggestedPrompts` 与 `.codex-plugin/plugin.json` 的 **`interface.defaultPrompt`** 指向 v2 `/agent-hud init` / `/agent-hud config` / `/agent-hud doctor`（不含过时 `/agent-hud setup`），同时断言 `.codex-plugin/plugin.json` 的 `skills == "./skills/"` 与 `mcpServers == "./.mcp.codex.json"` 保持不变；
    - 断言 `.claude-plugin/plugin.json` 与 `.claude-plugin/marketplace.json` 合法 JSON 且描述覆盖全部四宿主（Claude Code / Antigravity / Pi / Codex）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run TestUnifiedSkillAndPluginManifestsV2LifecycleParity`
  预期：断言失败（旧 `SKILL.md` 缺 v2 无头引擎指令，`.antigravity-plugin/plugin.json` 含 `/agent-hud setup`，`.codex-plugin/plugin.json` `interface.defaultPrompt` 未含 v2 入口）。

- [ ] **步骤 3：最小实现**
  - 重写 `skills/agent-hud/SKILL.md`：按 `/agent-hud [init|config|doctor|uninstall|sync]` 编写清晰路由、宿主原生多选问答流程、无头 `--json` 命令对照表、5 大高频配置分组、第三方冲突与配置冲突重确认及卸载二次确认护栏、独立终端 `agent-hud config` TUI 与 `PATH` 指引、Pi 11 子命令与 Codex `/statusline` + `agent-hud mcp` 指南。
  - 更新 `.claude-plugin/plugin.json`、`.claude-plugin/marketplace.json`、`.antigravity-plugin/plugin.json`（`suggestedPrompts`）与 `.codex-plugin/plugin.json`（`interface.defaultPrompt`），版本号保持与其他清单一致，不动 `package.json` 的零运行依赖与可选 peerDependencies。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 . ./internal ./internal/adapter/inbound/cli ./internal/adapter/outbound/i18n -run "TestRootPiEmbed|TestASTArchitectureBoundaries|TestUnifiedSkillAndPluginManifests|TestCodex|TestFiveLanguage|TestFiveLocale" && node --test adapters/pi/__tests__/state_and_manifest.test.ts && python3 scripts/bump-version.py --verify-sync && claude plugin validate . && claude plugin validate .claude-plugin/marketplace.json && agy plugin validate . --strict && go vet ./...`
  预期：全部 Go/TS 门禁、版本同步检查、官方插件校验与 `go vet` 全绿。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T08): update unified SKILL.md and four-host plugin manifests for v2 lifecycle"`

红转绿记录：[执行时填写]

---

## 执行记录

[执行时填写：工作区与分支、偏差、任务外发现、Requirement 对账、交付方式]
