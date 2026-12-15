# agent-native-lifecycle-and-commands 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：交付 `agent-hud v2` 路线图子项目 `#4 agent-native-lifecycle-and-commands`，落地无头 `--json` 生命周期引擎（`init --detect/--apply`、`config inspect/apply/themes/preview/undo/reset`、`doctor [--fix]`、`uninstall --plan/--apply`、`sync`）、四端统一 `/agent-hud <init|config|doctor|uninstall|sync>` 原生入口（含单源受管 Skill 锁序三态同步、Pi 多项原始包源快照、Codex `"default"` 备份与 Pi 原生 `ctx.ui` 交互）、带刷盘收据与完整退出证明的无条件伴生 Daemon 关停，以及跨进程共享屏障、冻结目标日志、精确白名单的两阶段可恢复卸载，同时保留独立终端 Bubble Tea v2 TUI 与清晰二进制/`PATH` 指引。

**Spec**：`.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`（归属路线图 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md` 子项目 `#4`，已按第三方 Codex `gpt-6.3-astra max fast` R1 全部 26 项与 R2 全部 21 项发现修订对齐；配套 [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)）

**非目标与全局约束**：
- **非目标**：不重设计 `#1`–`#3` 渲染排版、主题调色板、计费账本与配额仲裁逻辑；不移除或重写独立终端 Bubble Tea v2 TUI（`setup`/`config`/`inspect`/`-p`）；不自动修改用户 shell 启动脚本（`~/.zshrc`/`~/.bashrc`/`config.fish`/PowerShell Profile）或系统目录（`/usr/local/bin`/`~/.local/bin`）；不在 Claude 另建 `commands/*.md` 或复制多份 `SKILL.md`；不自动删除外部二进制、用户自定义配置/缓存副本、`locales/` 或跨仓库工作区 `.agent-hud.jsonc`；不引入外部 npm 运行依赖或 `postinstall` 脚本；完全忽略历史分支 `feature/hud-consistency`。
- **硬约束**：
  - `CGO_ENABLED=0` 六平台（`darwin/linux/windows` × `arm64/amd64`）纯静态单二进制；
  - 严守 `internal/arch_test.go`（`internal/` 零 `func init()`；`internal/domain/...` 含 `_test.go` 禁导 `adapter`/`app`/`charm.land`/`os`/`os/exec`/`net`/`io/fs`/`syscall`；`internal/port` 禁导 `adapter`/`app`/`charm.land`；`internal/app` 非测试禁导 `adapter`/`charm.land`）与 `pi_embed_arch_test.go`（根包 `pi_embed.go` 仅声明嵌入变量与 `embed`/`io/fs`，所有内嵌 TS/SKILL 零遗留死提示）；
  - 保持既有 `port.HostSettingsStore`、`port.ConfigStore`、`port.ConfigUseCase`、`port.DaemonController` 接口签名及 `app.RunShutdownCoordinator` 签名向后兼容（所有新增能力经非破坏可选端口或新增函数暴露，并配编译期 `var _ port.X = (*Impl)(nil)` 断言）；
  - 既有契约零破坏：`setup`/交互 `config`/`config --wizard`/`config --project --wizard` 在非 TTY 下恒返回退出码 `2` 且零写盘；既有 `HostSettingsStore.Unwire` / `agent-hud unwire` 在主槽位为第三方时保持返回 `port.ErrForeignStatusLine`（退出码 `3`）；`doctor`/`doctor --fix`/`sync` 保留既有退出码与全部既有标志（含 `sync` 的 `--config`/`--host`/`--background`）；日常 `SweepOrphans` 永久排除 `*.flock` 红线不变；
  - TDD 门禁红线：每个任务步骤 1 须同时包含最小可编译声明/桩实现，确保步骤 2 运行到真实目标断言失败（**有效红**），绝不把编译错误或缺失导入当作有效红；
  - 展示脱敏与内部真实值隔离：内部安装/绑定/清理始终消费未脱敏真实值，最终序列化与通知边界统一经 `app.Redact*` 递归展示投影脱敏（涵盖 `DoctorReport`、**`RepairReport`（含外层 `Actions[].Message` 与 `PostReport`）**、`Init*`、`Config*`、`Uninstall*`、`SyncReport` 与错误信封；路径用 `layout.RedactPathSensitive`，文本/错误/嵌套配置自由串用 `layout.RedactText`；`config preview` 先对草稿配置执行 `RedactProfileForOutput` 再渲染以保全 ANSI SGR 与列宽对齐，绝不将 `layout.RedactText` 直接施于最终 ANSI 输出），绝不暴露凭据、邮箱、`agy-<12hex>` 或 `AccountEmailHash`；
  - 逐命令退出码矩阵（详见 Spec「关键决策」）：`init`（`0`/`1`/`2`/`3`）、`config inspect/apply/themes/preview/undo/reset`（`0`/`1`/`2`）、`doctor [--fix]`（`0`/`1`/`2`）、`sync`（`0`/`1`/`2`）、`uninstall`（`0`/`1`/`2`）；
  - 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 键对齐；提交时保留既有未跟踪的 `#1`/`#2`/`#3` `acceptance/` 目录不动。

**架构与关键取舍**：
遵循六边形单向依赖与 [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)：先在 `T01` 冻结可直接编译的全部新增端口、完整显式 JSON tag 扁平 DTO（使用真实 `config.ColorPalette`，全部布尔诊断字段无 `omitempty`，空数组序列化为 `[]`）、哨兵错误 `port.ErrNoUndoBackup`/`port.ErrUninstallInProgress`、只读无锁 `paths.IsLockHeldAlive` 屏障原语、递归输出脱敏投影（含 `RedactRepairReport`）、统一 CLI `--json` 错误信封与二进制/`PATH` 探测安装器（构造选项注入测试替身，生产零测试环境变量），并立即接通 `doctor [--fix] --json` 闭环；随后并行展开三条独立纵向切片——`T02`（JSONC 原子补丁引擎、原生 JSON 类型转换与 `256 KiB` stdin 上限、稀疏+4 宿主 `ResolveForHost` 跨宿主继承校验、`PreviewDraft` 先脱敏草稿再渲染与保空格纯文本投影、活跃卸载屏障检查与无头 `config` 子命令）、`T03`（无锁只读 `readWireStateReadOnly` 与统一锁序受管 Skill 三态同步、升级/新建写 `wire-state` 失败均回滚 `SKILL.md`、Pi `(index, raw)` 多项原始快照及首次快照继承、Codex 显式 `"default"` 备份与完整决策矩阵、Agy 可注入二阶段回滚、结构化 `InspectHostDependencies` 含 Pi 隐式稳定二进制依赖、5 规则 `WireStateDrift` 与 `doctor --fix` 独立 `host.<h>.skill`）和 `T05`（`RunShutdownCoordinatorWithResult` + `<CacheDir>/daemon-last-shutdown.json` 令牌收据 + `<CacheDir>/daemon-live.lock` 刷盘可验证无条件 `DaemonShutdownController.Shutdown`、活跃卸载屏障接入 `daemon.Server.Run`/`sync.StateStore.TryLock`，以及精确锚定白名单/逐级父目录非 symlink/活锁与 `.flock` 保护/XDG 重合保护的 `UninstallCleaner`）；再由 `T04` 汇聚零锁快照预检+并发保护 `InitService` + `init` CLI、`T06` 汇聚先只读无锁预检再持共享屏障锁、冻结 `ResolvedTargets` 与 Pi `ExpectedRestoredSources` 幂等重放的 `UninstallService` + `uninstall` CLI；最后在 `T07` 落地 Pi 零外部依赖原生 `ctx.ui` 模块 `adapters/pi/commands.ts`（5 大高频分组、`uninstalling` 独占门禁、严格取消零写盘、冲突重确认、`env.PWD` 与按命令白名单 `--cwd` 同步、卸载失败指引 `/agent-hud footer|below|above` 及 14 变量全隔离真实 E2E），在 `T08` 重写统一 `skills/agent-hud/SKILL.md`、更新四端插件清单并跑齐全部架构/内嵌/提取/版本同步/官方插件校验（详见 Spec「方案设计与关键接口」）。

**界面定稿**：无（本特性交付无头 `--json` CLI、结构化 Agent Skill 与 Pi 原生 `ctx.ui` 对话框，不修改终端 HUD 视觉布局或独立 TUI Studio 页面布局）。

**测试命令**：
- 单个测试：`go test -race -count=1 ./<pkg> -run <TestName>`（TS：`node --test --test-name-pattern "<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./...`
- 受影响范围：`go test -race -count=1 . ./internal ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/storage/settings ./internal/adapter/outbound/sync ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app ./internal/adapter/outbound/i18n && node --test adapters/pi/__tests__/*.test.ts`
- 全量：`go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 共享生命周期端口/完整 JSON DTO、递归脱敏投影（含 `RepairReport`）、共享卸载屏障原语、统一 `--json` 错误信封与二进制/`PATH` 管理器 | — | — | `port.{ErrNoUndoBackup,ErrUninstallInProgress}`；`port.{BinaryStatus,BinaryInstallResult,BinaryInspector,BinaryInstaller,InitUseCase,ConfigLifecycleUseCase,ConfigPatchStore,UninstallUseCase,UninstallHostStore,HostDependencySnapshot,DaemonShutdownController,UninstallFileCleaner,UninstallJournalTargets}` 完整 Go 结构体与 JSON tag（`config.ColorPalette`）；`paths.IsLockHeldAlive`；`app/lifecycle_redact.go`（含 `RedactRepairReport`）；`paths.NewBinaryManager(opts ...BinaryOption)`；`cli.{hasJSONFlag,writeJSONError}`；`app.DoctorService.SetBinaryInspector` 与 `cli` `doctor [--fix] [--cwd]` 脱敏闭环 |
| T02 原子 JSONC 补丁引擎（原生转换+跨宿主继承校验+事务与屏障保护）、保格式预览与无头 `config` 子命令 | T01 | `port.{ErrNoUndoBackup,ErrUninstallInProgress,ConfigPatchRequest,ConfigPatchResult,ConfigPatchStore,ConfigLifecycleUseCase,ConfigInspectReport,ThemeCatalogReport,ConfigPreviewRequest,ConfigPreviewReport}`, `paths.IsLockHeldAlive`, `app.RedactProfileForOutput`, `cli.{hasJSONFlag,writeJSONError}` | `jsonc.Store.{WithUninstallLockPath,ApplyPatch,HasUndo,LoadRawSparse}` + `Undo` 包装 `port.ErrNoUndoBackup`；`app.ConfigService.{Inspect,Apply,Themes,PreviewDraft,SetPreviewUseCase}`；`cli` `config inspect/apply/themes/preview` 与 `undo/reset --json`（保留非 TTY `setup`/`config` 退出码 `2`） |
| T03 无锁/锁序分离受管 Skill 三态同步、Pi 多项原始快照、Codex `"default"` 备份、`wire`/`unwire`/`UnwireForUninstall`/`InspectHostDependencies` 与 `doctor --fix` 联动 | T01 | `port.{ErrUninstallInProgress,UninstallHostStore,HostDependencySnapshot,WireStateInfo,HostUninstallResult,SkillSyncResult,WireOptions,WireResult,HostWireStatus,HostCheck}`, `paths.IsLockHeldAlive` | `settings.WireStateRecord`（分离归属/偏好/错误 + 无锁 `readWireStateReadOnly` + 锁控 `mergeWireState` + 5 规则语义漂移）；`settings.piWireRecord`（`OriginalEntries []piOriginalEntry{Index, Raw}` + 首次快照继承）；`codex_settings.go` 显式 `"default"` 备份；`settings.JSONSettingsStore.{InspectHostDependencies,InspectWireState,UnwireForUninstall,EnsureManagedSkillOnly}` + `WithWriteAtomicHook` + 卸载屏障检查；`app.DoctorService`；`app.RepairService`（独立 `host.<h>.skill` + `RedactRepairReport`）；`cli` `wire --no-skill` |
| T04 无头初始化服务与 CLI（`agent-hud init --detect/--apply`） | T01, T02, T03 | `port.{InitUseCase,BinaryInstaller,ConfigLifecycleUseCase,ConfigStore,HostSettingsStore,DoctorUseCase,ErrUninstallInProgress}`, `app.RedactInit*`, `cli.{hasJSONFlag,writeJSONError}` | `app.NewInitService(version string, binInstaller port.BinaryInstaller, cfgStore port.ConfigStore, cfgLifecycle port.ConfigLifecycleUseCase, settingsStore port.HostSettingsStore, doctorSvc port.DoctorUseCase) *InitService`；`cli/init_cmd.go` 与 `cli/root.go` `init` 子命令注册与可注入测试 `Deps` |
| T05 刷盘可验证无条件 Daemon 关停、共享卸载屏障接线与精确白名单/XDG 保护卸载清理器 | T01 | `port.{ErrUninstallInProgress,DaemonShutdownController,DaemonShutdownResult,UninstallFileCleaner,UninstallJournal,UninstallJournalTargets,PurgeTargetInventory,PurgeOptions,PurgeStepResult}`, `paths.IsLockHeldAlive` | `app.{ShutdownStageReport,ShutdownReport,RunShutdownCoordinatorWithResult}`；`daemon.Server` 持 `<CacheDir>/daemon-live.lock` + 写 `<CacheDir>/daemon-last-shutdown.json` + 卸载屏障；`daemon.Controller.Shutdown(ctx)` / `daemon.Shutdown`；`sync.StateStore.WithUninstallLockPath`；`paths.NewUninstallCleaner(env, opts...)`（冻结目标解析、精确锚定白名单、逐级父目录非 symlink、活锁/`.flock` 保护、XDG 重合保护与平台锁定谓词） |
| T06 跨进程互斥、冻结目标日志化两阶段可恢复卸载服务与 CLI（`agent-hud uninstall --plan/--apply`） | T01, T03, T05 | `port.{UninstallUseCase,UninstallHostStore,DaemonShutdownController,UninstallFileCleaner,BinaryInspector}`, `app.RedactUninstall*`, `cli.{hasJSONFlag,writeJSONError}` | `app.NewUninstallService(version string, hostStore port.UninstallHostStore, daemonCtrl port.DaemonShutdownController, cleaner port.UninstallFileCleaner, binInspector port.BinaryInspector) *UninstallService`；`cli/uninstall_cmd.go` 与 `cli/root.go` `uninstall` 子命令注册与装配 |
| T07 Pi 扩展原生 `ctx.ui` 生命周期命令（`adapters/pi/commands.ts`）、卸载并发门禁与根包嵌入同步 | T02, T04, T06 | CLI 无头 `--json` 契约（`init`/`config`/`doctor`/`sync`/`uninstall`） | `adapters/pi/commands.ts`（`AGENT_HUD_SUBCOMMANDS`/`defaultExecCli`/`createLifecycleCommandHandler`，5 大配置分组、按命令白名单 `--cwd` + `env.PWD`、卸载失败指引 `/agent-hud footer\|below\|above`）；`adapters/pi/extension.ts`（`ExtensionDeps.execCli`、`getArgumentCompletions`、`uninstalling` 并发门禁）；`pi_embed.go`、`pi_embed_arch_test.go` 与 `pi_embed_wire_test.go` 同步 |
| T08 统一结构化 `skills/agent-hud/SKILL.md`、四端插件清单同步与全量门禁收口 | T02, T04, T06, T07 | 全部 CLI 无头命令与 Pi 扩展命令契约 | 重写 `skills/agent-hud/SKILL.md`；更新 `.claude-plugin/{plugin,marketplace}.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`（含 `interface.defaultPrompt`）；同步五语词典（如有新键）；通过 `pi_embed_arch_test`、`pi_embed_wire_test`、`codex_manifest_test`、`state_and_manifest.test.ts`、`bump-version.py --verify-sync`、`arch_test` 及 `claude`/`agy plugin validate` |

---

### 任务 1：共享生命周期端口/完整 JSON DTO、递归脱敏投影（含 `RepairReport`）、共享卸载屏障原语、统一 `--json` 错误信封与二进制/`PATH` 管理器

**交付与验证**：冻结 `#4` 全部可直接编译的非破坏性入站/出站端口与完整显式 JSON tag 扁平 DTO（修正 `ThemeCatalogItem.Colors` 为真实 `config.ColorPalette`；补齐全部外部 DTO 的精确 JSON tag，去掉 `HostCheck`/`DaemonCheck` 与所有新增诊断布尔字段的 `omitempty`，空列表统一非 `nil` 序列化为 `[]`；新增 `port.ErrNoUndoBackup` 与 `port.ErrUninstallInProgress`），落地纯只读 `paths.IsLockHeldAlive(lockPath)` 跨进程卸载屏障原语，建立 `app/lifecycle_redact.go` 递归外部展示脱敏投影（含 `RedactDoctorReport` 与 **`RedactRepairReport`**，覆盖 `RepairReport.Actions[].Message` 与 `PostReport`，内部磁盘操作零污染），落地跨平台只读 `BinaryStatus` 探测（含 `pathShadowed` 与空 `DataDir` fail-closed）与排他锁原子二进制安装器 `InstallToStable`（含活跃卸载屏障检查；测试替身仅通过构造选项 `WithExecutablePathFn` 注入，生产零测试环境变量），抽象统一 CLI `--json` 预扫描错误信封，并立即接入 `DoctorService`/`RepairService` 与 `agent-hud doctor [--fix] --json` 打通首条真实端到端 CLI 闭环。对应 MODIFIED Requirement「环境诊断与安全自愈（`binary` 与全量脱敏部分）」及全特性共享契约底座。

**文件**：
- 创建：`internal/app/lifecycle_redact.go`、`internal/app/lifecycle_redact_test.go`、`internal/adapter/outbound/storage/paths/binary.go`、`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/json_error.go`、`internal/adapter/inbound/cli/doctor_binary_cli_test.go`
- 修改：`internal/port/inbound.go`、`internal/port/outbound.go`、`internal/adapter/outbound/storage/paths/paths.go`、`internal/app/doctor_service.go`、`internal/app/repair_service.go`、`internal/adapter/inbound/cli/root.go`、`internal/adapter/inbound/cli/sync.go`
- 测试：`internal/app/lifecycle_redact_test.go`、`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/doctor_binary_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：—
- 产出（全部精确 Go 结构体签名与完整 JSON tag 在本任务冻结，后续任务直接消费）：
  - `internal/port/inbound.go`：
    - 哨兵错误：
      ```go
      var ErrNoUndoBackup = errors.New("no undo backup found")
      var ErrUninstallInProgress = errors.New("uninstall is already in progress")
      ```
    - 既有诊断与接线结构体的增量/规范化字段：
      - `HostCheck`：移除 `ForeignOwner`/`HooksWired` 的 `omitempty`，新增 `SkillPath string \`json:"skillPath,omitempty"\``、`SkillStatus string \`json:"skillStatus,omitempty"\``、`SkillError string \`json:"skillError,omitempty"\``、`WireStatePresent bool \`json:"wireStatePresent"\``、`WireStateDrift bool \`json:"wireStateDrift"\``。
      - `DaemonCheck`：移除 `StaleSocket`/`VersionMismatch` 的 `omitempty`。
      - `DoctorReport`：新增 `Binary *BinaryStatus \`json:"binary,omitempty"\``（保留既有 `SmokeRenderOK bool \`json:"smokeRenderOk"\``）。
      - `WireOptions`：新增 `SkipSkill bool`、`ExpectedForeignCommand string`、`RequireForeignMatch bool`。
      - `WireResult`：新增 `SkillPath string \`json:"skillPath,omitempty"\``、`SkillStatus string \`json:"skillStatus,omitempty"\``、`SkillError string \`json:"skillError,omitempty"\``。
    - 全部新增外部 JSON DTO 与用例端口（零简写、显式 JSON tag、所有列表字段空时返回非 `nil` 空切片 `[]`）：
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

      type BinaryInstallResult struct {
          Action          string `json:"action"` // "installed"|"updated"|"up_to_date"|"skipped"|"failed"
          Reason          string `json:"reason,omitempty"`
          SourcePath      string `json:"sourcePath,omitempty"`
          TargetPath      string `json:"targetPath,omitempty"`
          WiredBinaryPath string `json:"wiredBinaryPath,omitempty"`
          BinaryStatus
      }

      type InitDetectRequest struct {
          HostFilter string
          CWD        string
          Env        map[string]string
      }

      type InitConfigStatus struct {
          GlobalPath      string `json:"globalPath"`
          GlobalExists    bool   `json:"globalExists"`
          GlobalValid     bool   `json:"globalValid"`
          GlobalError     string `json:"globalError,omitempty"`
          RawSHA256       string `json:"rawSha256"`
          EffectiveLocale string `json:"effectiveLocale,omitempty"`
          EffectivePreset string `json:"effectivePreset,omitempty"`
          EffectiveTheme  string `json:"effectiveTheme,omitempty"`
      }

      type InitHostCheck struct {
          HostCheck
          RecommendedSelect bool `json:"recommendedSelect"`
          BackupExists      bool `json:"backupExists"`
      }

      type InitDetectReport struct {
          OK         bool             `json:"ok"`
          Binary     BinaryStatus     `json:"binary"`
          Config     InitConfigStatus `json:"config"`
          Hosts      []InitHostCheck  `json:"hosts"`
          Themes     []string         `json:"themes"`
          Presets    []string         `json:"presets"`
          Locales    []string         `json:"locales"`
          PathStyles []string         `json:"pathStyles"`
      }

      type InitApplyRequest struct {
          Hosts               []string
          HostSelector        string
          ReplaceHosts        []string
          Preset              string
          Theme               string
          PathStyle           string
          Locale              string
          HUDLocale           string
          Icons               string
          ValueFormat         string
          BarStyle            string
          Currency            string
          PackageDir          string
          NoInstallBinary     bool
          NoSkill             bool
          CheckSHA256         bool
          ExpectedSHA256      string
          CWD                 string
          Env                 map[string]string
          ExplicitConfigFlags bool
      }

      type InitHostResult struct {
          Host         string `json:"host"`
          Status       string `json:"status"` // "wired"|"skipped_foreign"|"skipped_not_detected"|"conflict"|"failed"|"not_executed"
          SettingsPath string `json:"settingsPath,omitempty"`
          Command      string `json:"command,omitempty"`
          BackupPath   string `json:"backupPath,omitempty"`
          SkillPath    string `json:"skillPath,omitempty"`
          SkillStatus  string `json:"skillStatus,omitempty"`
          SkillError   string `json:"skillError,omitempty"`
          Message      string `json:"message,omitempty"`
          Replaced     bool   `json:"replaced"`
      }

      type InitPostCheck struct {
          OK            bool `json:"ok"`
          ConfigValid   bool `json:"configValid"`
          SmokeRenderOK bool `json:"smokeRenderOk"`
      }

      type InitApplyReport struct {
          OK            bool                `json:"ok"`
          ErrorCode     string              `json:"errorCode,omitempty"`
          Error         string              `json:"error,omitempty"`
          ConflictHosts []string            `json:"conflictHosts,omitempty"`
          Binary        BinaryInstallResult `json:"binary"`
          ConfigAction  string              `json:"configAction"` // "created"|"updated"|"unchanged"|"skipped"|"failed"
          ConfigPath    string              `json:"configPath"`
          NewSHA256     string              `json:"newSha256,omitempty"`
          Hosts         []InitHostResult    `json:"hosts"`
          PostCheck     *InitPostCheck      `json:"postCheck,omitempty"`
      }

      type InitUseCase interface {
          Detect(ctx context.Context, req InitDetectRequest) (InitDetectReport, error)
          Apply(ctx context.Context, req InitApplyRequest) (InitApplyReport, int, error)
      }

      type ConfigInspectReport struct {
          OK               bool                     `json:"ok"`
          Scope            string                   `json:"scope"`
          Path             string                   `json:"path"`
          Exists           bool                     `json:"exists"`
          Valid            bool                     `json:"valid"`
          ErrorCode        string                   `json:"errorCode,omitempty"`
          Error            string                   `json:"error,omitempty"`
          RawSHA256        string                   `json:"rawSha256"`
          HasUndo          bool                     `json:"hasUndo"`
          EditableRaw      map[string]any           `json:"editableRaw,omitempty"`
          EditableProfile  config.Profile           `json:"editableProfile"`
          EffectiveProfile config.Profile           `json:"effectiveProfile"`
          HostOverrideKeys []string                 `json:"hostOverrideKeys"`
          SecurityWarnings []config.SecurityWarning `json:"securityWarnings"`
      }

      type ConfigPatchRequest struct {
          Project        bool
          CWD            string
          Set            map[string]string
          Unset          []string
          CheckSHA256    bool
          ExpectedSHA256 string
          DryRun         bool
      }

      type ConfigPatchResult struct {
          OK               bool                     `json:"ok"`
          DryRun           bool                     `json:"dryRun"`
          Changed          bool                     `json:"changed"`
          Scope            string                   `json:"scope"`
          Path             string                   `json:"path"`
          PreviousSHA256   string                   `json:"previousSha256"`
          NewSHA256        string                   `json:"newSha256"`
          ChangedKeys      []string                 `json:"changedKeys"`
          RemovedKeys      []string                 `json:"removedKeys"`
          UndoAvailable    bool                     `json:"undoAvailable"`
          EffectiveProfile *config.Profile          `json:"effectiveProfile,omitempty"`
          SecurityWarnings []config.SecurityWarning `json:"securityWarnings"`
      }

      type ThemeCatalogItem struct {
          Name      string              `json:"name"`
          Separator string              `json:"separator"`
          Capsule   bool                `json:"capsule"`
          Colors    config.ColorPalette `json:"colors"`
      }

      type ThemeCatalogReport struct {
          OK           bool               `json:"ok"`
          Themes       []ThemeCatalogItem `json:"themes"`
          Presets      []string           `json:"presets"`
          PathStyles   []string           `json:"pathStyles"`
          Locales      []string           `json:"locales"`
          ValueFormats []string           `json:"valueFormats"`
          BarStyles    []string           `json:"barStyles"`
          Icons        []string           `json:"icons"`
          AlignModes   []string           `json:"alignModes"`
      }

      type ConfigPreviewRequest struct {
          HostID    string
          Width     int
          Format    string
          Preset    string
          Theme     string
          PathStyle string
          Locale    string
          HUDLocale string
          Icons     string
          Set       map[string]string
          Unset     []string
          Project   bool
          CWD       string
          Env       map[string]string
      }

      type ConfigPreviewReport struct {
          OK         bool     `json:"ok"`
          Host       string   `json:"host"`
          Width      int      `json:"width"`
          Format     string   `json:"format"`
          Output     string   `json:"output"`
          Lines      []string `json:"lines"`
          PlainLines []string `json:"plainLines"`
      }

      type ConfigLifecycleUseCase interface {
          Inspect(cwd string, project bool) (ConfigInspectReport, error)
          Apply(req ConfigPatchRequest) (ConfigPatchResult, error)
          Themes() ThemeCatalogReport
          PreviewDraft(ctx context.Context, req ConfigPreviewRequest) (ConfigPreviewReport, error)
      }

      type HostDependencySnapshot struct {
          Host                       string   `json:"host"`
          ProbeComplete              bool     `json:"probeComplete"`
          ProbeError                 string   `json:"probeError,omitempty"`
          SettingsPath               string   `json:"settingsPath,omitempty"`
          HooksPath                  string   `json:"hooksPath,omitempty"`
          SkillPath                  string   `json:"skillPath,omitempty"`
          PrimarySlotOwnership       string   `json:"primarySlotOwnership"` // "none"|"owned"|"foreign"|"unknown"
          PrimarySlotCommand         string   `json:"primarySlotCommand,omitempty"`
          HooksOwned                 bool     `json:"hooksOwned"`
          MCPOwned                   bool     `json:"mcpOwned"`
          SkillStatus                string   `json:"skillStatus,omitempty"`
          BackupAvailable            bool     `json:"backupAvailable"`
          ReferencesManagedBinary    bool     `json:"referencesManagedBinary"`
          ReferencesCurrentBinary    bool     `json:"referencesCurrentBinary"`
          ReferencesManagedPiPackage bool     `json:"referencesManagedPiPackage"`
          BoundBinaryPaths           []string `json:"boundBinaryPaths"`
          ActiveArtifacts            []string `json:"activeArtifacts"`
          PendingRestoreDigests      []string `json:"pendingRestoreDigests,omitempty"`
          ObservedPackageDigests     []string `json:"observedPackageDigests,omitempty"`
      }

      type UninstallRequest struct {
          Hosts          []string
          HostsExplicit  bool
          PurgeCache     bool
          PurgeConfig    bool
          PurgePiPackage bool
          PurgeBinary    bool
          PurgeAll       bool
          PurgeExplicit  bool
          ConfirmPurge   bool
          Resume         bool
          CWD            string
          Env            map[string]string
      }

      type UninstallStepPlan struct {
          ID              string   `json:"id"`
          Phase           string   `json:"phase"`  // "phase_a"|"phase_b"
          Target          string   `json:"target"`
          Action          string   `json:"action"`
          Reversible      bool     `json:"reversible"`
          BackupAvailable bool     `json:"backupAvailable"`
          AffectedPaths   []string `json:"affectedPaths"`
          ForeignWarning  string   `json:"foreignWarning,omitempty"`
          ManualNote      string   `json:"manualNote,omitempty"`
      }

      type UninstallStepResult struct {
          ID             string   `json:"id"`
          Phase          string   `json:"phase"`
          Target         string   `json:"target"`
          Status         string   `json:"status"` // "done"|"skipped"|"partial_foreign_preserved"|"blocked_by_prior_failure"|"manual_required"|"failed"
          Message        string   `json:"message,omitempty"`
          RestoredBackup bool     `json:"restoredBackup"`
          AffectedPaths  []string `json:"affectedPaths"`
      }

      type UninstallJournalTargets struct {
          ConfigDir        string            `json:"configDir"`
          CacheDir         string            `json:"cacheDir"`
          DataDir          string            `json:"dataDir"`
          StableBinaryPath string            `json:"stableBinaryPath"`
          SocketPath       string            `json:"socketPath"`
          PiPackageDir     string            `json:"piPackageDir"`
          HostSettings     map[string]string `json:"hostSettings"`
          HostHooks        map[string]string `json:"hostHooks"`
          HostSkills       map[string]string `json:"hostSkills"`
      }

      type UninstallJournalRequest struct {
          Hosts           []string                `json:"hosts"`
          PurgeCache      bool                    `json:"purgeCache"`
          PurgeConfig     bool                    `json:"purgeConfig"`
          PurgePiPackage  bool                    `json:"purgePiPackage"`
          PurgeBinary     bool                    `json:"purgeBinary"`
          PurgeAll        bool                    `json:"purgeAll"`
          ResolvedTargets UninstallJournalTargets `json:"resolvedTargets"`
      }

      type UninstallJournalStep struct {
          ID                      string   `json:"id"`
          Phase                   string   `json:"phase"`
          Target                  string   `json:"target"`
          Status                  string   `json:"status"` // "pending"|"in_progress"|"done"|"skipped"|"partial_foreign_preserved"|"blocked_by_prior_failure"|"manual_required"|"failed"
          Message                 string   `json:"message,omitempty"`
          RestoredBackup          bool     `json:"restoredBackup"`
          AffectedPaths           []string `json:"affectedPaths"`
          ExpectedRestoredSources []string `json:"expectedRestoredSources,omitempty"`
          UpdatedAtUnix           int64    `json:"updatedAtUnix"`
      }

      type UninstallJournal struct {
          SchemaVersion int                     `json:"schemaVersion"`
          RunID         string                  `json:"runId"`
          StartedAtUnix int64                   `json:"startedAtUnix"`
          UpdatedAtUnix int64                   `json:"updatedAtUnix"`
          Request       UninstallJournalRequest `json:"request"`
          Steps         []UninstallJournalStep  `json:"steps"`
      }

      type UninstallPlan struct {
          OK                   bool                     `json:"ok"`
          HasUnfinishedJournal bool                     `json:"hasUnfinishedJournal"`
          RequiresConfirmPurge bool                     `json:"requiresConfirmPurge"`
          JournalSummary       *UninstallJournal        `json:"journalSummary,omitempty"`
          BlockingReasons      []string                 `json:"blockingReasons"`
          Dependencies         []HostDependencySnapshot `json:"dependencies"`
          Steps                []UninstallStepPlan      `json:"steps"`
          ManualFollowups      []string                 `json:"manualFollowups"`
      }

      type UninstallReport struct {
          OK                   bool                  `json:"ok"`
          ErrorCode            string                `json:"errorCode,omitempty"`
          Error                string                `json:"error,omitempty"`
          RunID                string                `json:"runId"`
          Resumed              bool                  `json:"resumed"`
          JournalPath          string                `json:"journalPath,omitempty"`
          ManualActionRequired bool                  `json:"manualActionRequired"`
          Steps                []UninstallStepResult `json:"steps"`
          ManualFollowups      []string              `json:"manualFollowups"`
      }

      type UninstallUseCase interface {
          Plan(ctx context.Context, req UninstallRequest) (UninstallPlan, error)
          Apply(ctx context.Context, req UninstallRequest) (UninstallReport, int, error)
      }
      ```
  - `internal/port/outbound.go`：
    - `HostWireStatus`：移除 `HooksWired` 的 `omitempty`，新增 `SkillPath string \`json:"skillPath,omitempty"\``、`SkillStatus string \`json:"skillStatus,omitempty"\``、`SkillError string \`json:"skillError,omitempty"\``、`WireStatePresent bool \`json:"wireStatePresent"\``、`WireStateDrift bool \`json:"wireStateDrift"\``。
    - 新增出站端口与 DTO：
      ```go
      type BinaryInspector interface {
          InspectBinary(version string, env map[string]string) BinaryStatus
      }

      type BinaryInstaller interface {
          BinaryInspector
          InstallToStable(ctx context.Context, version string, env map[string]string) (BinaryInstallResult, error)
      }

      type ConfigPatchStore interface {
          ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error)
          HasUndo(targetProject bool, cwd string) bool
          LoadRawSparse(targetProject bool, cwd string) (map[string]any, error)
      }

      type WireStateInfo struct {
          Present         bool   `json:"present"`
          Drift           bool   `json:"drift"`
          HooksInstalled  bool   `json:"hooksInstalled"`
          SkillManaged    bool   `json:"skillManaged"`
          SkillOptOut     bool   `json:"skillOptOut"`
          BinaryPath      string `json:"binaryPath,omitempty"`
          SettingsPath    string `json:"settingsPath,omitempty"`
          StatusLineCmd   string `json:"statusLineCmd,omitempty"`
          HooksPath       string `json:"hooksPath,omitempty"`
          PiPackageSource string `json:"piPackageSource,omitempty"`
          SkillPath       string `json:"skillPath,omitempty"`
          SkillSHA256     string `json:"skillSha256,omitempty"`
          SkillLastStatus string `json:"skillLastStatus,omitempty"`
          SkillLastError  string `json:"skillLastError,omitempty"`
          WiredAtUnix     int64  `json:"wiredAtUnix,omitempty"`
      }

      type SkillSyncResult struct {
          Host    string `json:"host"`
          Path    string `json:"path,omitempty"`
          Status  string `json:"status"`
          Error   string `json:"error,omitempty"`
          Updated bool   `json:"updated"`
      }

      type HostUninstallResult struct {
          Host                  string   `json:"host"`
          Status                string   `json:"status"` // "done"|"skipped"|"partial_foreign_preserved"|"failed"
          SettingsPath          string   `json:"settingsPath,omitempty"`
          Message               string   `json:"message,omitempty"`
          RestoredBackup        bool     `json:"restoredBackup"`
          PreservedForeignSlots []string `json:"preservedForeignSlots"`
          RemovedArtifacts      []string `json:"removedArtifacts"`
          RemainingBackups      []string `json:"remainingBackups"`
          AffectedPaths         []string `json:"affectedPaths"`
      }

      type UninstallHostStore interface {
          InspectHostDependencies(host string) (HostDependencySnapshot, error)
          InspectWireState(host string) (WireStateInfo, error)
          UnwireForUninstall(host string) (HostUninstallResult, error)
          EnsureManagedSkillOnly(host string) (SkillSyncResult, error)
      }

      type DaemonShutdownController interface {
          Shutdown(ctx context.Context) (DaemonShutdownResult, error)
      }

      type PurgeTargetInventory struct {
          CacheDir                 string   `json:"cacheDir"`
          ConfigDir                string   `json:"configDir"`
          DataDir                  string   `json:"dataDir"`
          PiPackageDir             string   `json:"piPackageDir"`
          StableBinaryPath         string   `json:"stableBinaryPath"`
          WorkspaceConfigPath      string   `json:"workspaceConfigPath,omitempty"`
          CacheExists              bool     `json:"cacheExists"`
          ConfigExists             bool     `json:"configExists"`
          PiPackageExists          bool     `json:"piPackageExists"`
          StableBinaryExists       bool     `json:"stableBinaryExists"`
          WorkspaceConfigExists    bool     `json:"workspaceConfigExists"`
          HasCustomLocales         bool     `json:"hasCustomLocales"`
          HasUnrelatedConfigCopies bool     `json:"hasUnrelatedConfigCopies"`
          DirsOverlap              bool     `json:"dirsOverlap"`
          ExternalPathBinaries     []string `json:"externalPathBinaries"`
          CustomConfigFiles        []string `json:"customConfigFiles"`
      }

      type PurgeOptions struct {
          PreserveBackups   bool
          PreserveWireState bool
          ProtectedPaths    []string
      }

      type PurgeStepResult struct {
          Target          string   `json:"target"`
          Status          string   `json:"status"` // "done"|"skipped"|"manual_required"|"failed"
          Message         string   `json:"message,omitempty"`
          RemovedPaths    []string `json:"removedPaths"`
          PreservedPaths  []string `json:"preservedPaths"`
          ManualFollowups []string `json:"manualFollowups"`
      }

      type UninstallFileCleaner interface {
          AcquireUninstallLock() (func(), error)
          ResolveBaseTargets() UninstallJournalTargets
          LoadJournal() (UninstallJournal, bool, error)
          SaveJournal(UninstallJournal) error
          RemoveJournal() error
          InspectPurgeTargets(cwd string) PurgeTargetInventory
          PurgeTarget(target string, opts PurgeOptions) PurgeStepResult
      }
      ```
  - `paths.IsLockHeldAlive(lockPath string) bool`（纯只读无目录创建，检查锁文件是否由存活进程持有）
  - `paths.NewBinaryManager(opts ...BinaryOption) *BinaryManager`（提供 `WithExecutablePathFn(fn func() (string, error))`、`WithGOOS(goos string)`；实现 `port.BinaryInstaller`，加 `var _ port.BinaryInstaller = (*BinaryManager)(nil)`）
  - `app/lifecycle_redact.go`：`RedactProfileForOutput(p config.Profile) config.Profile`、`RedactRawMapForOutput(m map[string]any) map[string]any`、`RedactDoctorReport(r port.DoctorReport) port.DoctorReport`、`RedactRepairReport(r port.RepairReport) port.RepairReport`、`RedactBinaryStatus(b port.BinaryStatus) port.BinaryStatus`、`RedactInitDetectReport`/`RedactInitApplyReport`/`RedactUninstallPlan`/`RedactUninstallReport`
  - `cli/json_error.go`：`hasJSONFlag(args []string) bool`、`writeJSONError(stdout io.Writer, code, msg string)`
  - `app.DoctorService.SetBinaryInspector(inspector port.BinaryInspector, env map[string]string)`

- [ ] **步骤 1：写入可编译契约桩与失败测试**
  - 先在 `internal/port/inbound.go`、`internal/port/outbound.go` 写入上述精确端口与完整 JSON tag DTO（编译即验证 `config.ColorPalette`），并在 `paths/paths.go`、`paths/binary.go`、`app/lifecycle_redact.go`、`cli/json_error.go`、`app/doctor_service.go` 放置最小可编译签名桩（返回空值/`ErrNotImplemented`），确保测试能编译运行并命中目标断言失败（**有效红**）。
  - 编写测试：
    - `internal/adapter/outbound/storage/paths/binary_test.go`：
      - `TestInspectBinaryPathShadowingShellGuidanceAndEmptyDataDir`：覆盖 `SHELL=/bin/zsh`、`/bin/bash`、`/usr/local/bin/fish` 与 Windows `powershell`；验证 (1) 稳定路径缺失不在 `PATH`：`StableExists=false, InPath=false, StableDirInPath=false, PathShadowed=false, PathGuidance!=""`；(2) **真正遮蔽场景**：同时把外部目录与 `<DataDir>/bin` 放入 `PATH` 且外部目录在前 → `InPath=true, StableDirInPath=true, PathShadowed=true, PathResolved=<external>`；(3) 空 `HOME`+空 `XDG_DATA_HOME` 时 `DataDir==""` → `InstallToStable` 返 `Action="failed"`；(4) `IsLockHeldAlive` 持活锁返回 `true`、缺失锁返回 `false` 且零目录创建。
      - `TestInstallToStableAtomicCopyUpToDateBarrierAndTestBinarySkip`：通过 `WithExecutablePathFn` 注入模拟独立可执行文件（零生产环境变量），验证首次 `Action="installed"` + SHA-256 一致 + `0755`、二次 `Action="up_to_date"` 零写盘、变更后 `Action="updated"`、默认 `.test` 路径返 `Action="skipped"` (`Reason="test_binary"`) 零写盘、活跃 `<DataDir>/uninstall.lock` 存在时返回 `port.ErrUninstallInProgress` 且零写盘。
    - `internal/app/lifecycle_redact_test.go`：
      - `TestLifecycleOutputRedactionDTOSerializationAndRepairReportMasking`：(1) 构造含 `customSegments.probe.command="curl -H 'Authorization: Bearer sk-secret999999' https://a.test?token=abc user@example.com agy-0123456789ab"`、嵌套 `hostOverrides.codex.customSegments` 与超 60 字符合法路径的报告，验证投影清除全部凭据/邮箱/`agy-0123456789ab` 且超 60 字符路径未被截断至 48 列、原对象未被原地修改；(2) 验证 `RedactRepairReport` 彻底脱敏 `Actions[].Message`（含凭据错误、邮箱与 Pi 包路径）及 `PostReport`；(3) 序列化 `ThemeCatalogItem`（`config.ColorPalette`）、`InitConfigStatus`（`rawSha256`）、`InitPostCheck`（`smokeRenderOk`）、`UninstallReport`（`runId`）与零值 `HostCheck`/`DaemonCheck` 为原始 `map[string]any`，断言键名精确且 `false`/`[]`/`""` 均显式出现。
    - `internal/adapter/inbound/cli/doctor_binary_cli_test.go`：
      - `TestDoctorAndDoctorFixJSONRedactionExplicitBooleansAndErrorEnvelope`：隔离运行 `cli.Run(ctx, []string{"doctor", "--host", "all", "--json"}, ...)`，解析原始 `map[string]any` 断言 `binary` 存在且含 `stableExists=false`、`inPath=false`、`stableDirInPath=false`、`pathShadowed=false`、`pathGuidance != ""`，每项 `hosts[i]` 显式含 `foreignOwner`、`hooksWired`、`wireStatePresent`、`wireStateDrift` 键；隔离运行 `doctor --fix --json`（注入带敏感令牌/邮箱的修复失败消息与 Pi 包路径），断言原始 JSON 输出（含外层 `actions[].message`）零凭据泄露；运行 `doctor --bad-flag --json` 断言退出码 `2`、stdout 单行 JSON `{"ok":false,"errorCode":"invalid_args",...}` 且 stderr 为空。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli -run "TestInspectBinary|TestInstallToStable|TestLifecycleOutputRedaction|TestDoctorAndDoctorFixJSON"`
  预期：编译通过，全部新增测试在目标断言处失败（**有效红**，零编译/导入错误）。

- [ ] **步骤 3：最小实现**
  - 完善 `internal/adapter/outbound/storage/paths/paths.go` 中 `IsLockHeldAlive(lockPath string) bool`（基于 `checkLockLivenessAt`，零目录创建）。
  - 实现 `internal/app/lifecycle_redact.go`（`RedactProfileForOutput`、`RedactRawMapForOutput`、`RedactDoctorReport`、`RedactRepairReport` 及 `Init*`/`Uninstall*` 投影）。
  - 实现 `internal/adapter/outbound/storage/paths/binary.go` 中 `BinaryManager`（跨平台 `PATH`/`Path` 查找、遮蔽检测、Shell 指引、空 `DataDir` fail-closed、活跃 `uninstall.lock` 屏障检查返回 `port.ErrUninstallInProgress`、排他锁原子复制，零生产测试环境变量）。
  - 实现 `internal/adapter/inbound/cli/json_error.go`，让 `cli/sync.go` 复用；在 `app/doctor_service.go` 接入 `SetBinaryInspector` 并在返回前经 `RedactDoctorReport` 投影；在 `app/repair_service.go` 返回前经 `RedactRepairReport` 投影（兜底 CLI JSON 序列化边界）；在 `cli/root.go` 装配 `BinaryManager`（支持 `cli.Deps.BinaryInstaller`）、为 `runDoctor` 增加 `--cwd`、预扫描 `--json` 错误信封与文本模式二进制/`PATH` 展示。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli ./internal -run "TestInspectBinary|TestInstallToStable|TestLifecycleOutputRedaction|TestDoctorAndDoctorFixJSON|TestDoctor|TestRepair|TestSync|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，`TestASTArchitectureBoundaries` 零违规，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): freeze lifecycle ports/DTOs, repair/doctor redaction, uninstall barrier helper, and binary/PATH manager"`

红转绿记录：[执行时填写]

---

### 任务 2：原子 JSONC 补丁引擎（原生转换+跨宿主继承校验+事务与屏障保护）、保格式预览与无头 `agent-hud config inspect/apply/themes/preview/undo/reset`

**交付与验证**：落地单次文件锁事务内原子组合 `set + unset` 的 `jsonc.Store.ApplyPatch`，在全部写操作入口接入非阻塞 `paths.IsLockHeldAlive(uninstall.lock)` 屏障检查（遇活跃卸载返 `port.ErrUninstallInProgress`）；冻结原生 JSON 补丁值按目标字段类型转换规则（`string` 原样、`bool` → `"true"|"false"`、`json.Number` 保留精度精确有理数归一化整数如 `1.0`/`2.4e1` 并拒 `3.5` 及 NaN/Inf、`array` 禁 `null` 元素序列化为紧凑 JSON 数组串交由 `ValidateAndCoerceSet`，拒绝 `null`/对象）及 `--patch-stdin` `256 KiB` 上限；词法扫描拒绝重复键、未知顶层键、路径别名/父子重叠；完成稀疏+安全合并后+全部 4 宿主 `config.ResolveForHost` 跨宿主继承阈值校验；保证显式 `CheckSHA256` 乐观锁、无变化零写盘、首创建不写空 undo、正式写盘失败恢复原 undo 及 `Undo` 包装 `port.ErrNoUndoBackup`；扩展 `app.ConfigService`（`Inspect`/`Apply`/`Themes`/`PreviewDraft`，其中 `PreviewDraft` 先对安全合并候选草稿执行 `RedactProfileForOutput` 再渲染以保全 ANSI SGR 与列宽对齐空格，仅剥离 SGR/OSC-8 生成真实 HUD `PlainLines`）；落地 CLI `config inspect/apply/themes/preview` 与 `undo/reset --json`，并保持非 TTY `setup`/`config`/`config --wizard` 退出码 `2` 零回归。对应 ADDED Requirement「无头配置检查、原子补丁、主题目录与零写盘预览」（4 个 Scenario）与 MODIFIED Requirement「独立终端 TUI 与非 TTY 兼容性保留」（1 个 Scenario）。

**文件**：
- 创建：`internal/adapter/outbound/storage/jsonc/patch.go`、`internal/adapter/outbound/storage/jsonc/patch_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cmd.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`、`internal/app/config_service.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/outbound/storage/jsonc/patch_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`、`internal/adapter/inbound/cli/tui_cli_test.go`

**接口**：
- 消费：T01 的 `port.{ErrNoUndoBackup,ErrUninstallInProgress,ConfigPatchRequest,ConfigPatchResult,ConfigPatchStore,ConfigLifecycleUseCase,ConfigInspectReport,ThemeCatalogReport,ConfigPreviewRequest,ConfigPreviewReport}`、`paths.IsLockHeldAlive`、`app.{RedactProfileForOutput,RedactRawMapForOutput}`、`cli.{hasJSONFlag,writeJSONError}`
- 产出：
  - `jsonc.Store.WithUninstallLockPath(lockPath string) *Store`（非破坏方法；`ApplyPatch`/`Set`/`Unset`/`Undo`/`Reset`/`SaveDraft` 入口先查 `paths.IsLockHeldAlive`，活跃卸载返 `port.ErrUninstallInProgress`）
  - `jsonc.Store` 实现 `port.ConfigPatchStore`（加 `var _ port.ConfigPatchStore = (*Store)(nil)`）：`ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error)`、`HasUndo(targetProject bool, cwd string) bool`、`LoadRawSparse(targetProject bool, cwd string) (map[string]any, error)`；`jsonc.Store.Undo` 无备份时返回 `fmt.Errorf("%w: %s", port.ErrNoUndoBackup, undoPath)`
  - `app.ConfigService.SetPreviewUseCase(p port.PreviewUseCase)` 及实现 `port.ConfigLifecycleUseCase`（`Inspect`/`Apply`/`Themes`/`PreviewDraft`）
  - CLI `agent-hud config inspect|apply|themes|preview` 与 `undo|reset [--cwd <dir>] [--json]`

- [ ] **步骤 1：写入可编译桩与失败测试**
  - 先在 `jsonc/patch.go`、`jsonc/store.go`（`WithUninstallLockPath`）与 `app/config_service.go` 写入最小可编译方法桩，并在 `cli/config_lifecycle_cmd.go` + `cli/root.go` 注册空壳子命令入口，确保测试可编译并命中目标断言失败（**有效红**）。
  - 编写测试：
    - `internal/adapter/outbound/storage/jsonc/patch_test.go`：
      - `TestApplyPatchAtomicSetUnsetOptimisticLockCrossHostValidationAndUndoSafety`：验证单次事务原子 `set+unset` 保注释与单 `.undo.jsonc`；验证 `CheckSHA256=true` 冲突返 `port.ErrConfigConflict` 零写盘；验证 `CheckSHA256=true, ExpectedSHA256=""` 断言文件未创建；验证无变化补丁 `Changed=false` 不覆盖 `.undo.jsonc`；验证首次创建不写空 `.undo.jsonc`（`UndoAvailable=false`）；验证跨层合并非法阈值（全局 `warn=70` + 工作区 `critical=50`）与 **跨宿主 `ResolveForHost` 继承非法阈值（基础 `thresholds.context.warn=70` + `hostOverrides.codex.thresholds.context.critical=65`）** 均被拒绝且零写盘；验证写盘失败时原 `.undo.jsonc` 完好；验证活跃 `uninstall.lock` 存在时 `ApplyPatch`/`Set`/`Undo`/`Reset` 均返 `port.ErrUninstallInProgress` 零写盘。
      - `TestApplyPatchRejectsProjectCustomSegmentsAliasesAncestorsNullAndDryRunZeroWrite`：独立子测试验证：(a) `--project customSegments`；(b) 规范化路径别名（`layout.paddingLeft` vs `/layout/paddingLeft`）与父子重叠（`layout.rows` vs `layout.rows.0`）；(c) 原生数组值（如 `layout.rows` 或 `segments` 数组，含 `null` 元素拒绝）、精确整数（`layout.paddingLeft: 1.0`、`layout.path.maxLength: 2.4e1` → `1` 与 `24` 接受；`3.5` 拒绝）与合法小数接受；(d) `DryRun=true` 空白目录零文件/零锁创建并返回安全合并后 `EffectiveProfile`。
    - `internal/adapter/inbound/cli/config_lifecycle_cli_test.go`：
      - `TestCLIConfigApplyAtomicOptimisticLockCrossHostRedactionAndConflict`：Scenario 1（含敏感令牌 `customSegments` 与 `thresholds.context.warn=70`，验证输出零凭据泄露、`newSha256 != S1`、旧 `S1` 退 `1` `config_conflict`、无变化补丁不动 undo、`hostOverrides.codex.thresholds.context.critical=65` 退 `2` 零写盘）。
      - `TestCLIConfigApplyEachInvalidPatchCaseIndependentlyAndDryRun`：Scenario 2（**拆分为独立 `t.Run` 负例**，单点触发：(1) `--project customSegments`、(2) 非精确浮点 `layout.paddingLeft: 3.5`、(3) 未知顶层字段 `"extra":1`、(4) 重复 JSON 键、(5) 路径别名/父子重叠、(6) 递归 `null`、(7) `--patch-json` 混用 `--set theme.icons=ascii`、(8) `--patch-stdin` 超过 `256 KiB` 均独立退 `2` 且零写盘；正例 `layout.paddingLeft: 1.0` 与 `layout.path.maxLength: 2.4e1` 退 `0` 写入 `1` 和 `24`；`--dry-run` 退 `0` 零文件/零锁）。
      - `TestCLIConfigInspectCorruptAndUndoNoBackup`：Scenario 3（`inspect --json` 损坏配置退 `2`，解析原始 `map[string]any` 显式断言 `ok=false, valid=false, errorCode="corrupt_config", hasUndo=false, rawSha256 != nil, hostOverrideKeys=[]`；`undo --json` 无备份退 `2`、`errorCode="no_undo_backup"`；有效配置 `inspect` 验证 `editableRaw` 保留显式空数组且敏感串已脱敏）。
      - `TestCLIConfigThemesAndPreviewPreservesANSIAlignmentAndMasksSecrets`：Scenario 4（全局 `locale="zh-CN"` + 带凭据自定义文本 + 工作区配置：(a) `config themes --json` 返 6 套内置主题及合法 `colors`；(b) `config preview --project --host claude --format ansi --set theme.name=tokyo-night --width 120 --json` 退 `0`，验证 `output` 含真实 `\x1b[` ANSI SGR、保留连续对齐空格、清除凭据、`plainLines` 无 SGR 且保留对齐；(c) `config preview --project --host codex --format uitree --set theme.name=tokyo-night --width 120 --json` 退 `0`，验证保留全局 `zh-CN` 基线、`output` 为合法 `UiTree` JSON、`plainLines` 为真实 HUD 可读文本而非原始 JSON；(d) 合法空帧 `"null"` 时 `plainLines` 序列化为 `[]`；磁盘零修改）。
      - `TestCLINonTTYSetupConfigPreservedWithHeadlessInspect`：MODIFIED Scenario（非 TTY `setup`/`config`/`config --wizard` 均退 `2` 且零写盘，提示包含 `init`/`config inspect`；`config inspect --json` 退 `0`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli -run "TestApplyPatch|TestCLIConfig|TestCLINonTTYSetupConfigPreserved"`
  预期：编译通过，全部新增测试在目标断言处失败（**有效红**，零编译/导入错误）。

- [ ] **步骤 3：最小实现**
  - 在 `internal/adapter/outbound/storage/jsonc/store.go` 增加 `WithUninstallLockPath` 并在所有写方法入口检查 `paths.IsLockHeldAlive`（返回 `port.ErrUninstallInProgress`），让 `Undo` 包装 `port.ErrNoUndoBackup`。
  - 在 `internal/adapter/outbound/storage/jsonc/patch.go` 实现 `ApplyPatch`、`HasUndo`、`LoadRawSparse`（复用 `hujson` + `parseProfileJSONC` + 路径规范化去重与祖先冲突检测 + 稀疏、合并后及 **4 宿主 `config.ResolveForHost` 全量 `ValidateProfile`** + 写盘失败回滚 `.undo.jsonc`）。
  - 在 `internal/app/config_service.go` 实现 `Inspect`/`Apply`/`Themes`/`PreviewDraft`（`PreviewDraft` 先对安全合并候选 `DraftProfile` 执行 `RedactProfileForOutput` 再送入 `PreviewUseCase`，绝不对最终 ANSI 渲染结果调用 `layout.RedactText`；`format=="uitree"` 时同源渲染 ANSI，仅剥离 SGR/OSC-8 控制序列 + 保空格敏感路径掩码生成 `PlainLines`，空帧 `"null"` 返回非 `nil` `[]string{}`）。
  - 在 `internal/adapter/inbound/cli/config_lifecycle_cmd.go` 实现 `hujson.Parse` 原生补丁扫描与按目标类型值转换（`string`/`bool`/精确 `json.Number`/`array` 禁 `null`/拒对象）及 `256 KiB` `--patch-stdin` 限制、`flag.Visit` 判定 `--expected-sha256`；更新 `cli/root.go` 挂载子命令、`undo`/`reset --json`、装配 `WithUninstallLockPath` 与 `configSvc.SetPreviewUseCase(previewSvc)` 并更新非 TTY 提示。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/app ./internal/adapter/inbound/cli -run "TestApplyPatch|TestCLIConfig|TestCLINonTTYSetupConfigPreserved|TestCLISetupConfig|TestCLIInspect|TestConfigService" && go vet ./...`
  预期：全部新增测试及既有 `tui_cli_test.go`、`config_service_test.go` 全绿，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T02): add atomic JSONC patch store, cross-host validation, format-safe preview, and headless config CLI"`

红转绿记录：[执行时填写]

---

### 任务 3：无锁/锁序分离受管 Skill 三态同步、Pi 多项原始快照、Codex `"default"` 备份、`wire`/`unwire`/`UnwireForUninstall`/`InspectHostDependencies` 与 `doctor --fix` 联动

**交付与验证**：明确分离纯只读无锁 `readWireStateReadOnly(host)`（供 `doctor`/`init --detect`/`uninstall --plan`/预检，零目录/零锁创建）与统一宿主事务锁序（主配置锁 → Agy `hooks.json.lock` → Skill 锁 → `wire-state/<host>.lock`）下的 `mergeWireState`，并在全部宿主写入口接入 `paths.IsLockHeldAlive(uninstall.lock)` 屏障检查；落地单源内嵌 `skills/agent-hud/SKILL.md` 保守三态同步（分离建模归属/偏好/错误；**无论是新建还是升级受管 `SKILL.md`，写 `wire-state` 失败均回滚 `SKILL.md` 为写前原始字节或删除新建文件**；升级遇权限错保留原有 `skillManaged=true` 与旧 `skillSha256`；`wire` 文本模式 stderr 输出脱敏非致命告警）；升级 `piWireRecord` 为逐项 `OriginalEntries []piOriginalEntry{Index int, Raw json.RawMessage}` 且重复 `wire` 继承首次替换前快照；升级 `codex_settings.go` 对显式 `status_line_provider = "default"` 持久化备份（不触发冲突）；补齐 `WireOptions.ExpectedForeignCommand`/`RequireForeignMatch` 供并发第三方替换校对；实现完整结构化只读 `InspectHostDependencies`（含槽位归属/备份可用性及 Pi 任意活跃包条目对稳定二进制的隐式引用 `ReferencesManagedBinary=true`）；修复 `Unwire` 缺失主文件清理与 Agy 二阶段写失败真实回滚（不吞错）；实现 `UnwireForUninstall` 完整第三方保留矩阵；按 Spec 5 条明确规则计算语义 `WireStateDrift` 并在 `RepairService` 联动独立 `host.<h>.skill`（经真实 `doctor --fix` 覆盖错误恢复与绑定路径优先沿用）。对应 ADDED Requirement「受管用户 Skill 锁序三态同步、保护与 Pi 多项原始包源快照」（2 个 Scenario）及 MODIFIED Requirements「`wire`」「`doctor [--fix]`」「`unwire`」（3 个 Scenario）。

**文件**：
- 创建：`internal/adapter/outbound/storage/settings/skills_settings.go`、`internal/adapter/outbound/storage/settings/uninstall_host.go`、`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`
- 修改：`internal/adapter/outbound/storage/settings/wire_state.go`、`internal/adapter/outbound/storage/settings/json_settings.go`、`internal/adapter/outbound/storage/settings/hooks_settings.go`、`internal/adapter/outbound/storage/settings/codex_settings.go`、`internal/adapter/outbound/storage/settings/pi_settings.go`、`internal/adapter/outbound/storage/settings/pi_extract.go`、`internal/app/doctor_service.go`、`internal/app/repair_service.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/adapter/outbound/storage/settings/ownership_and_hooks_test.go`、`internal/adapter/outbound/storage/settings/codex_settings_test.go`、`internal/adapter/outbound/storage/settings/pi_settings_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`、`internal/app/repair_service_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`

**接口**：
- 消费：T01 的 `port.{ErrUninstallInProgress,UninstallHostStore,HostDependencySnapshot,WireStateInfo,HostUninstallResult,SkillSyncResult,WireOptions,WireResult,HostWireStatus,HostCheck}`、`paths.IsLockHeldAlive`、`app.RedactRepairReport`
- 产出：
  - `settings.WireStateRecord` 增量字段：`SkillPath, SkillSHA256, SkillLastStatus, SkillLastError string`、`SkillManaged, SkillOptOut bool`；无锁 `readWireStateReadOnly(host)`、锁控 `mergeWireState(host, fn)`、`removeWireState(host) error`（仅忽略 `os.ErrNotExist`）与 5 规则 `computeWireStateDrift(host, rec, live)`
  - `settings.piOriginalEntry{Index int \`json:"index"\`; Raw json.RawMessage \`json:"raw"\`}` 与 `settings.piWireRecord` 增量字段：`Action string`、`OriginalEntries []piOriginalEntry`（重复 `wire` 继承首次非空快照）
  - `settings.WithWriteAtomicHook(fn func(target string, data []byte) error)`（测试注入二阶段写失败验证真实回滚）
  - `settings.JSONSettingsStore` 实现 `port.UninstallHostStore`（加 `var _ port.UninstallHostStore = (*JSONSettingsStore)(nil)`）：`InspectHostDependencies`、`InspectWireState`、`UnwireForUninstall`、`EnsureManagedSkillOnly`；在 `WireWithOptions`/`Unwire`/`EnsureHooksOnly`/`EnsureManagedSkillOnly`/`EnsureEmbeddedPiPackage` 入口检查 `paths.IsLockHeldAlive(uninstall.lock)` 返回 `port.ErrUninstallInProgress`
  - `app.RepairService`：独立 action ID `host.<h>.skill` + 后检校验 + `RedactRepairReport`；`EnsureHooksOnly` 优先从该宿主实时 owned `statusLine` 提取绑定二进制路径
  - CLI：`agent-hud wire --host <h> [--package-dir <path>] [--replace] [--no-skill]`（`SkillStatus == "error"` 时 stderr 输出脱敏非致命告警，退出码仍为 `0`）

- [ ] **步骤 1：写入可编译桩与失败测试**
  - 先在 `settings/skills_settings.go`、`settings/uninstall_host.go` 与 `settings/json_settings.go`（`WithWriteAtomicHook`）写入最小可编译方法桩，确保测试编译通过并命中目标断言失败（**有效红**）。
  - 编写测试：
    - `internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`：
      - `TestManagedSkillProtectsSymlinkParentSymlinkAndUnregisteredSameContent`：Scenario 1（Claude 文件 symlink、Agy 父目录 symlink、Codex 未登记同内容普通文件 → `WireWithOptions` 成功且 `SkillStatus=="foreign_preserved"`、`EnsureManagedSkillOnly` 跳过、`UnwireForUninstall` 均原样保留；且只读 `Inspect`/`InspectWireState` 零目录/零锁创建）。
      - `TestManagedSkillOptOutReenableUpgradeRollbackAndPiMultiEntrySnapshot`：Scenario 2（(a) Claude `--no-skill` 记 `skillOptOut=true`、`doctor --fix` 跳过、再次不带 `--no-skill` 的 `wire` 清除 `skillOptOut` 并安装受管 Skill；(b) Codex 旧版受管 Skill 升级遇只读错保留 `skillManaged=true` + 旧 `skillSha256` 并记 `skillLastStatus="error"`；**升级写入新版 `SKILL.md` 后通过 `WithWriteAtomicHook` 令 `wire-state/codex.json` 写失败，验证 `SKILL.md` 被精确回滚为旧版字节**（另测新建时 `wire-state` 写失败删除新建文件）；恢复可写后经 **真实 `app.RepairService.Repair`（`doctor --fix`）** 产生 `host.codex.skill=="fixed"` 更新新版，最终 `UnwireForUninstall` 删文件及空目录；(c) Pi 原有被其他包分隔的两条自定义包源（含对象过滤字段 `{"source":"/opt/custom-agent-hud","skills":["x"]}` 与字符串条目）被 `--package-dir /pkg1` 替换后**再次 `wire --package-dir /pkg2`**，验证 `pi-wire.json` 仍继承首次替换前的两条 `(index, raw)` 快照，卸载按原索引原位精确恢复全部两条与过滤字段，而 `migrated_legacy_npm` 卸载绝不恢复失效 `npm:agent-hud`；(d) 活跃 `uninstall.lock` 阻断 `WireWithOptions`/`EnsureManagedSkillOnly`/`EnsureEmbeddedPiPackage` 返 `port.ErrUninstallInProgress`）。
      - `TestCLIWireReadOnlySkillDirKeepsPrimaryWireAndWarnsStderr`：MODIFIED `wire` Scenario（经真实 `cli.Run` 在 `${CLAUDE_CONFIG_DIR}/skills` `0500` 下执行 `wire --host claude`，断言退出码 `0`、主配置与 Hooks 正常写入、stderr 输出脱敏非致命 Skill 告警、`wire-state` 记 `skillManaged=false, skillLastStatus="error"`）。
      - `TestAgyUnwireStage2WriteFailureRollsBackCommittedSettingsAndReportsError`：MODIFIED `unwire` Scenario（通过 `WithWriteAtomicHook` 令 `settings.json` 先成功写入、随后 `hooks.json` 写入失败，断言 `Unwire("agy")` 返回错误且 `settings.json` 字节级恢复为调用前内容、原备份与 `wire-state` 均保留；另测 `hooks.json` 非 `ENOENT` 读错向上返回错误不吞错）。
      - `TestCodexWireUninstallDefaultAbsentUnknownAndAgyPartialBackupRetention`：覆盖真实 `wire → unwire/UnwireForUninstall` 往返：(1) Codex 原 `status_line_provider = "default"` 被备份并在卸载后准确恢复为 `"default"`；(2) 原 provider 缺失时卸载后删除该键；(3) 原 provider 为 `unknown` 或第三方时原样保留 `status_line_provider` 与 `features.tui_extensions_statusline`；(4) `feature` 原值 `absent|false|true` 及用户绑定后独立改写 `feature`；(5) MCP 自有/远程第三方/缺失，且 `codex-statusline.json` 含 provider+MCP 备份仅消费 MCP 时保留未消费 provider 备份字段；(6) Agy 第三方 `statusLine` 保留 + 自有 Hook 剥离 + `"orca-status"` 保留。
      - `TestInspectHostDependenciesFullSnapshotAndPiImplicitBinaryDependency`：覆盖 Agy（自有 `statusLine` + 第三方 hooks，`Wired=false`）、Codex（第三方 provider + 自有 MCP，`Wired=false`）、Pi（托管包损坏 `Wired=false`、替换后 `pi-wire.json` 返回无 PII 的规范化条目摘要 `PendingRestoreDigests`/`ObservedPackageDigests`，以及 **Pi 使用自定义本地/git 包源时隐式依赖稳定二进制 `ReferencesManagedBinary=true`**）以及配置解析失败 `ProbeComplete=false`，断言 `SettingsPath`/`HooksPath`/`SkillPath`/`PrimarySlotOwnership`/`BackupAvailable`/`HooksOwned`/`MCPOwned`/`ReferencesManagedBinary` 完整准确且零锁创建。
    - `internal/app/repair_service_test.go`（新增独立测试函数）：
      - `TestDoctorPositiveAndNegativeSemanticDriftAndIndependentSkillRepair`：MODIFIED `doctor [--fix]` Scenario（(a) Claude 修改无关 `settings.json` 字段 `wireStateDrift==false`；(b) **Codex 受管 `SKILL.md` 被外改或删掉触发正向 `wireStateDrift==true`**；(c) Agy 绑定至自定义有效路径 `/custom/bin/agent-hud` 且缺 Hooks 与 Skill → 首次 `doctor --fix` 同时产生 `host.agy.hooks=="fixed"`（Hook 使用 `/custom/bin/agent-hud`）与 `host.agy.skill=="fixed"`、合并保留 `wire-state` 双字段、Codex 未绑定保持 `skipped`；二次运行全部 `skipped`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings ./internal/app -run "TestManagedSkill|TestCLIWireReadOnlySkillDir|TestAgyUnwireStage2WriteFailure|TestCodexWireUninstallDefault|TestInspectHostDependencies|TestDoctorPositiveAndNegativeSemanticDrift"`
  预期：编译通过，全部新增测试在目标断言处失败（**有效红**，零编译/导入错误）。

- [ ] **步骤 3：最小实现**
  - 更新 `wire_state.go`（新增 6 字段、纯只读 `readWireStateReadOnly` 与 `<DataDir>/wire-state/<host>.lock` 锁控 `mergeWireState`、`removeWireState` 返回 error、按 Spec 5 条明确规则实现 `computeWireStateDrift`）。
  - 实现 `skills_settings.go`（严格锁序与父目录非 symlink 校验、保守三态分类、分离归属/偏好/错误持久化、**新建与升级后写 `wire-state` 失败均回滚 `SKILL.md`**、升级写入权限错保留旧归属、`EnsureManagedSkillOnly`）。
  - 实现 `uninstall_host.go`（四宿主完整结构化 `InspectHostDependencies` 含 Pi 隐式稳定二进制依赖，以及 `UnwireForUninstall` 完整决策矩阵与部分备份保留、Agy 双文件读后提交与真实回滚）。
  - 更新 `json_settings.go`、`hooks_settings.go`（不吞 `writeWireState` 错与 `unwireAgyHooks` 读错，接入 `WithWriteAtomicHook`、`ExpectedForeignCommand`/`RequireForeignMatch` 核验与活跃 `uninstall.lock` 屏障）、`codex_settings.go`（独立备份显式 `status_line_provider = "default"` 不触发冲突）、`pi_settings.go`（`OriginalEntries []piOriginalEntry{Index, Raw}`、首次快照继承与按原索引恢复）、`pi_extract.go`（活跃 `uninstall.lock` 屏障）、`app/doctor_service.go`、`app/repair_service.go`（独立 `host.<h>.skill` + 从宿主 owned `statusLine` 提取绑定路径 + `RedactRepairReport`）、`cli/root.go`（`wire --no-skill` + stderr 非致命 Skill 告警）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings ./internal/app ./internal/adapter/inbound/cli && go vet ./...`
  预期：`settings`、`app`、`cli` 三个包全量测试（涵盖 `ownership_and_hooks_test.go`、`codex_settings_test.go`、`pi_settings_test.go`、`pi_embed_wire_test.go`、`review_fixes_v2_test.go`、`repair_service_test.go`、`doctor_fix_cli_test.go`）100% 通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T03): add read/write split Skill sync, Pi multi-entry snapshot, Codex default backup, and UnwireForUninstall"`

红转绿记录：[执行时填写]

---

### 任务 4：无头初始化服务与 CLI（`agent-hud init --detect/--apply`）

**交付与验证**：落地 `app.InitService` 与 `agent-hud init --detect/--apply [--json]`，打通无 TTY 下的完整初始化闭环（零锁只读探测、显式目标第三方冲突预检零写入退出码 `3`、默认 `--hosts detected` 跳过第三方、原子安装稳定二进制、`--no-install-binary` 可识别名回退与发行包文件名拒绝、预检自动捕获 `preCheckConfigSHA` 与授权替换宿主 `expectedForeignCommand` 拦截执行期并发配置改写与未确认新第三方接管、未执行宿主显式标 `status="not_executed"`、活跃 `uninstall.lock` 屏障阻断、递归脱敏输出与只读后置校验）。对应 ADDED Requirement「无头初始化探测与分步幂等应用（`agent-hud init`）」（全部 6 个 Scenario）。

**文件**：
- 创建：`internal/app/init_service.go`、`internal/adapter/inbound/cli/init_cmd.go`、`internal/adapter/inbound/cli/init_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `init` 子命令、`Deps.Init` 与 `Deps.BinaryInstaller` 装配）
- 测试：`internal/adapter/inbound/cli/init_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T01 的 `port.{InitUseCase,BinaryInstaller,ErrUninstallInProgress}`、`app.{RedactInitDetectReport,RedactInitApplyReport}`、`cli.{hasJSONFlag,writeJSONError}`；T02 的 `port.{ConfigLifecycleUseCase,ConfigStore}`；T03 的 `port.HostSettingsStore`（含 `SkipSkill`/`ExpectedForeignCommand`/`RequireForeignMatch`/`SkillStatus`）与 `port.DoctorUseCase`
- 产出：
  - `app.NewInitService(version string, binInstaller port.BinaryInstaller, cfgStore port.ConfigStore, cfgLifecycle port.ConfigLifecycleUseCase, settingsStore port.HostSettingsStore, doctorSvc port.DoctorUseCase) *InitService`（加 `var _ port.InitUseCase = (*InitService)(nil)`；从 `req.Env` 透传环境至 `binInstaller`）
  - CLI `agent-hud init --detect|--apply [flags] [--json]`（双入口 `cli.Run` 与 `Runner.Run` 一致）

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/cli/init_cli_test.go`（1:1 映射 Spec 全部 6 个 Scenario，测试二进制源严格通过 `paths.NewBinaryManager(paths.WithExecutablePathFn(...))` + `cli.Deps` 注入）：
    - `TestCLIInitDetectReadOnlyBinaryShadowingAndPathGuidance`：Scenario 1（无稳定二进制 + 遮蔽场景，解析原始 `map[string]any` 校验扁平键、显式布尔、`rawSha256`、6 主题、推荐选择与磁盘零创建/零锁）。
    - `TestCLIInitApplyExplicitForeignConflictZeroWriteExit3`：Scenario 2（Claude 第三方、Agy 未接线，`--hosts claude,agy` 无 `--replace-hosts` → 退 `3`、`foreign_conflict`、`conflictHosts=["claude"]`，三处配置零改动零锁）。
    - `TestCLIInitApplyDefaultDetectedSkipsForeign`：Scenario 3（省略 `--hosts` 默认 `detected` 仅绑 Agy、Claude `skipped_foreign`、全局配置写 `tokyo-night`；重复执行幂等 `configAction="unchanged"`）。
    - `TestCLIInitApplyInstallsBinaryMergesConfigAndSyncsManagedSkill`：Scenario 4（注入临时可执行文件，验证原子复制 SHA-256、全局配置 `$schema`+注释保留、受管 Skill + `wire-state`、扁平 `binary.pathGuidance` & `binary.wiredBinaryPath`、`postCheck.smokeRenderOk=true`、`~/.zshrc` 未改）。
    - `TestCLIInitApplyNoInstallBinaryFallbackAndReleaseFilenameRejection`：Scenario 5（场景 A `/custom/bin/agent-hud` 退 `0` 并绑定该路径；场景 B `/downloads/agent-hud-darwin-arm64` 退 `2` `validation_error` 且零写盘）。
    - `TestCLIInitInvalidFlagsUninstallBarrierAndMidExecutionConcurrentConflict`：Scenario 6（(a) 缺/同传 `--detect`/`--apply`、`--replace-hosts` 含非目标宿主、非法 `--theme`、损坏配置均退 `2` 与单行 JSON 错误信封；(b) **省略 `--expected-sha256`** 时预检后、提交前外部修改全局配置仍触发 `config_conflict` 退 `1` 且零覆写、全部宿主 `status="not_executed"`；(c) 预检已授权 `--replace-hosts claude`（原第三方 `cmd-A`），提交前外部替换为另一未确认第三方 `cmd-B`，触发 `foreign_conflict` 退 `3` 不覆写 `cmd-B` 且后续宿主 `status="not_executed"`；(d) 活跃 `uninstall.lock` 存在时 `init --apply` 返回退出码 `1` `uninstall_in_progress` 且零写盘）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestCLIInit"`
  预期：编译通过，运行时失败（`unknown command: init`，退出码 `2` — **有效红**）。

- [ ] **步骤 3：最小实现**
  - 新建 `internal/app/init_service.go` 实现 `InitService`：
    - `Detect` 严格零锁只读聚合 `BinaryInstaller.InspectBinary(version, req.Env)`、`ConfigLifecycleUseCase.Inspect`、`DoctorUseCase.Diagnose` 与枚举。
    - `Apply` 先做零锁只读预检（标志校验、捕获 `preCheckConfigSHA` 并核验显式 `CheckSHA256`、`--no-install-binary` 路径文件名核验、显式目标第三方冲突零写阻断退 `3`、捕获每个 `--replace-hosts` 宿主的 `expectedForeignCommand`）；通过后按「`InstallToStable` → 持锁写全局配置（**无论用户是否传 `--expected-sha256`，始终传 `CheckSHA256: true, ExpectedSHA256: preCheckConfigSHA` 防止预检后并发修改**；已存在且无显式配置标志时跳过记 `unchanged`）→ 逐宿主 `WireWithOptions`（`--replace-hosts` 宿主传 `ExpectedForeignCommand` + `RequireForeignMatch: true`；遇并发冲突或错误立即停止，将剩余未执行宿主显式标 `status="not_executed"`）→ 只读 `DoctorUseCase.Diagnose`」分步执行，输出经 `RedactInitApplyReport` 投影。
  - 新建 `internal/adapter/inbound/cli/init_cmd.go`（`flag.Visit` 识别 `--expected-sha256` 及显式配置标志）；在 `cli/root.go` 注册 `init` 并完成装配。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal -run "TestCLIInit|TestASTArchitectureBoundaries" && go vet ./...`
  预期：6 组 Scenario 与架构测试全绿，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T04): implement InitService with pre-check snapshots and headless agent-hud init CLI"`

红转绿记录：[执行时填写]

---

### 任务 5：刷盘可验证无条件 Daemon 关停、共享卸载屏障接线与精确白名单/XDG 保护卸载清理器

**交付与验证**：新增 `app.RunShutdownCoordinatorWithResult(...) ShutdownReport` 返回各阶段刷盘成功/错误/超时/panic 结果（保持既有 `RunShutdownCoordinator` 兼容）；在 `daemon.Server.Run` 接入活跃 `uninstall.lock` 屏障（在 `daemon-start.lock` 前后均检），并于 `daemon-start.lock` 内 `Listen()` 成功后持 `<CacheDir>/daemon-live.lock` 直至 `RunShutdownCoordinatorWithResult` + `cleanupSock()` + 原子写入 `<CacheDir>/daemon-last-shutdown.json`（携带请求令牌 `requestId` 与刷盘结果）全部完成后释放；实现仅限显式卸载使用的无条件 `daemon.Controller.Shutdown(ctx)`（验证 `!Probe.Running` + `daemon-live.lock` 释放/死亡 + `peerPID != os.Getpid()` 时跨进程 OS PID 退出 + 收据令牌匹配且 `ok==true && !timedOut && !panicked`，四类失败场景一律 fail-closed 返 `failed`，同时保留普通 `ShutdownIfOutdated` 严格 semver 仲裁零变化）；在 `sync.StateStore` 增加 `WithUninstallLockPath` 使 `TryLock` 遇活跃卸载快速失败（不触碰日常 `SweepOrphans` 永久排除 `*.flock` 红线）；落地 `paths.UninstallCleaner`（`<DataDir>/uninstall.lock`、冻结基础目标路径 `ResolveBaseTargets`、原子 `0600` 日志、严格精确锚定文件名/正则白名单、逐级父目录非 symlink 校验、活 `.lock` 与在用 `.flock` 保护、XDG 重合/包含保护、空 `DataDir` fail-closed 与 Windows 运行占用专属 `manual_required` 分类）。对应 ADDED Requirement「刷盘可验证的无条件安全伴生 Daemon 关停」（2 个 Scenario）及卸载存储与并发安全边界。

**文件**：
- 创建：`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`
- 修改：`internal/app/shutdown_coordinator.go`、`internal/adapter/inbound/daemon/server.go`、`internal/adapter/inbound/daemon/shutdown.go`、`internal/adapter/outbound/sync/state_store.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/app/shutdown_coordinator_test.go`、`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/inbound/daemon/shutdown_test.go`、`internal/adapter/inbound/daemon/review_shutdown_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/adapter/outbound/storage/paths/sweeper_test.go`

**接口**：
- 消费：T01 的 `port.{ErrUninstallInProgress,DaemonShutdownController,DaemonShutdownResult,UninstallFileCleaner,UninstallJournal,UninstallJournalTargets,PurgeTargetInventory,PurgeOptions,PurgeStepResult}`、`paths.IsLockHeldAlive`
- 产出：
  - `internal/app/shutdown_coordinator.go`：
    ```go
    type ShutdownStageReport struct {
        Name     string
        Ran      bool
        OK       bool
        TimedOut bool
        Panicked bool
        Err      error
    }

    type ShutdownReport struct {
        OK          bool
        TimedOut    bool
        Panicked    bool
        Stages      []ShutdownStageReport
        StageErrors []string
    }

    func RunShutdownCoordinatorWithResult(totalBudget time.Duration, stopSWR, drainQueues, flushLedger port.Flusher, nowFn func() time.Time) ShutdownReport
    ```
  - `daemon.Server.Run`：检查 `IsLockHeldAlive(uninstall.lock)`（活跃返 `port.ErrUninstallInProgress`）；`Listen()` 成功后持有 `<CacheDir>/daemon-live.lock` 直至 `RunShutdownCoordinatorWithResult` + `cleanupSock()` + 原子写 `<CacheDir>/daemon-last-shutdown.json`（含 `pid`/`requestId`/`ok`/`timedOut`/`panicked`/`stageErrors`/`completedAtUnixMs`）全部完成后释放
  - `daemon.Controller.Shutdown(ctx context.Context) (port.DaemonShutdownResult, error)` 与 `daemon.Shutdown(ctx context.Context, socketPath, cacheDir string) (port.DaemonShutdownResult, error)`（加 `var _ port.DaemonShutdownController = (*Controller)(nil)`）
  - `sync.StateStore.WithUninstallLockPath(lockPath string) *StateStore`（`TryLock` 在获取 `.flock` 前检查 `paths.IsLockHeldAlive`）
  - `paths.NewUninstallCleaner(env map[string]string, opts ...UninstallCleanerOption) *UninstallCleaner`（支持 `WithRemoveFileFn` 与 `WithRunningExeLockedPredicate`；实现 `port.UninstallFileCleaner`，加 `var _ port.UninstallFileCleaner = (*UninstallCleaner)(nil)`）

- [ ] **步骤 1：写入可编译桩与失败测试**
  - 先在 `app/shutdown_coordinator.go`（`ShutdownStageReport`/`ShutdownReport`/`RunShutdownCoordinatorWithResult`）、`daemon/shutdown.go`（`Controller.Shutdown`/`Shutdown`）、`sync/state_store.go`（`WithUninstallLockPath`）和 `paths/uninstall_cleaner.go`（`UninstallCleaner`）写入最小可编译方法桩，确保测试编译通过并命中目标断言失败（**有效红**）。
  - 编写测试：
    - `internal/adapter/inbound/daemon/unconditional_shutdown_test.go`：
      - `TestUnconditionalShutdownSubprocessVerifiesFlushReceiptLiveLockAndPIDExit`：Scenario 1（**以真实独立子进程 `os.Args[0] -test.run=TestHelperDaemonProcess` 运行同版本与 `"dev"` 版本 `daemon.Server`**，覆盖 5 组模式：(a) 正常延迟 150ms 刷盘 → 返回 `Action=="shutdown"`, `Method=="ipc_shutdown"` 且账本已刷盘、`<CacheDir>/daemon-last-shutdown.json` 令牌匹配且 `ok==true && !timedOut`、`daemon-live.lock` 已释放、socket 已移除、子进程 PID 已退出；(b) flusher 返回错误 → `Action=="failed"`；(c) flusher 超时阻塞 → `Action=="failed"`；(d) flusher panic → `Action=="failed"`；(e) 子进程被外部 `SIGKILL` 异常退出无有效收据 → `Action=="failed"`；(f) 活跃 `uninstall.lock` 阻断 `daemon.Server.Run` 启动并返 `port.ErrUninstallInProgress`）。
      - `TestUnconditionalShutdownStaleSocketDialErrorAndNonDaemonFailClosed`：Scenario 2（(a) 残留死 socket 且无活 `daemon-live.lock` → `removed_stale_socket`；(b) 无 socket 且无活锁 → `not_running`；(c) 拨号权限错/超时 → `failed` 绝不误判 `not_running`；(d) 非 daemon / 未过四重 OS peer-cred 校验端点 → 不发信号、目标存活且返 `failed`）。
    - `internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`：
      - `TestUninstallCleanerExactWhitelistSymlinkAncestorLiveLocksFlockAndXDGOverlap`：验证 `AcquireUninstallLock` 互斥、`ResolveBaseTargets` 规范路径、`SaveJournal`/`LoadJournal`/`RemoveJournal` `0600` 原子读写；验证精确锚定白名单保护同前缀非受管文件（`daily-cost-notes.json.bak`、`pricing-catalog.json.keep`、`config.mybackup.jsonc`、`locales/custom.json` 全部完好保留，受管文件及 `^\.tmp-[0-9]+$`、`^\.agent-hud-cfg-[0-9]+$`、`^config\.corrupt-\d+-[0-9a-f]{4}\.jsonc$`、`^\.stub-[0-9a-f]{8}$`、`^\.hmac-[0-9]+\.tmp$` 被清理）；验证 **XDG 目录完全重合（`ConfigDir==CacheDir==DataDir`）及嵌套包含**场景下 `PurgeTarget("cache")` 绝不误删 `config.jsonc`/`backups/`/`wire-state/`/`uninstall-journal.json`/`bin/agent-hud`；验证 **逐级父目录 symlink**（`<DataDir>/bin` 为 symlink、`<CacheDir>` 为 symlink、二进制为 symlink）拒绝删除；验证 **活 `.lock`**（`LockAlive`）与 **在用 `pricing.flock`/`quota-agy.flock`** 均导致 `PurgeTarget("cache")` 返回 `Status=="failed"` 且绝不删活锁；验证空 `DataDir` fail-closed；验证 `sync.StateStore.WithUninstallLockPath` 在活跃 `uninstall.lock` 下 `TryLock` 返 `port.ErrUninstallInProgress`。
      - `TestUninstallCleanerDistinguishesWindowsRunningLockFromGenericPermissionError`：分别注入「确认的运行中占用错」与「普通 `EACCES` 权限错」，验证前者 `PurgeTarget("binary")` 返回 `Status=="manual_required"` 附精确删除命令，后者返回 `Status=="failed"`（绝不误报成功）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/paths -run "TestUnconditionalShutdown|TestUninstallCleaner"`
  预期：编译通过，全部新增测试在目标断言处失败（**有效红**，零编译/导入错误）。

- [ ] **步骤 3：最小实现**
  - 在 `internal/app/shutdown_coordinator.go` 实现 `RunShutdownCoordinatorWithResult`（区分 `Err`/`TimedOut`/`Panicked`，`RunShutdownCoordinator` 内部委托之保持签名兼容）。
  - 在 `internal/adapter/inbound/daemon/server.go` 接入 `IsLockHeldAlive(uninstall.lock)` 检查（`daemon-start.lock` 前后），在 `daemon-start.lock` 内 `Listen()` 成功后、`defer` 链最外层持有 `<CacheDir>/daemon-live.lock`，在收到 IPC `shutdown` 时记录请求 `requestId`，退出时先跑 `RunShutdownCoordinatorWithResult` → `cleanupSock()` → 原子写 `<CacheDir>/daemon-last-shutdown.json` → 释放 `daemon-live.lock`。
  - 在 `internal/adapter/inbound/daemon/shutdown.go` 提取 `shutdownDaemon`：`ShutdownIfOutdated` 保持 `requireOutdated=true` 全部既有语义零变动；`Shutdown`/`Controller.Shutdown` 传 `requireOutdated=false`，携带唯一 `requestId` 发送 IPC `shutdown`，等待 `!Probe.Running` + `daemon-live.lock` 释放/死亡 + （仅当 `peerPID > 0 && peerPID != os.Getpid()` 时）OS PID 退出 + 校验 `daemon-last-shutdown.json` 令牌匹配且 `ok==true && !timedOut && !panicked`；拨号权限/超时错、无收据、刷盘失败/超时与 Windows 旧版 v1 `errPeerCredUnsupported` 一律 fail-closed 返 `failed`。
  - 在 `internal/adapter/outbound/sync/state_store.go` 实现 `WithUninstallLockPath`（并在 `cli/root.go` 装配），保持 `sweeper.go` 永久排除 `*.flock` 契约不动。
  - 在 `internal/adapter/outbound/storage/paths/uninstall_cleaner.go` 实现 `UninstallCleaner`（`<DataDir>/uninstall.lock`、`ResolveBaseTargets`、原子日志、Spec 精确锚定白名单、逐级父目录 `Lstat` 非 symlink 校验、`CheckLockLiveness` 活锁保护、对已存在非 symlink `.flock` 以 `TryAcquireFileLock` 检活并在释放句柄后删除、XDG 目录规范路径重合/包含保护、空 `DataDir` 拒操作、平台锁定谓词区分 `manual_required` vs `failed`）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/sync && go vet ./...`
  预期：`app`、`daemon`、`paths`（含 `sweeper_test.go`）、`sync` 全部测试 100% 通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T05): add receipt-verified daemon shutdown, uninstall barrier wiring, and exact-whitelist XDG-safe cleaner"`

红转绿记录：[执行时填写]

---

### 任务 6：跨进程互斥、冻结目标日志化两阶段可恢复卸载服务与 CLI（`agent-hud uninstall --plan/--apply`）

**交付与验证**：落地 `app.UninstallService` 与 `agent-hud uninstall --plan/--apply [--json]`，严守「先纯只读无锁预检（零目录/零锁创建）→ 再持 `<DataDir>/uninstall.lock` 锁内复检」次序；串通结构化只读 `HostDependencySnapshot` 跨宿主依赖预检（含 Pi 自定义/托管包对稳定二进制的隐式引用）、冻结首次 `ResolvedTargets` 与 Pi `ExpectedRestoredSources` 的 `in_progress` 步骤检查点日志、Phase A 尽力执行（四宿主 `UnwireForUninstall` + 刷盘可验证 `DaemonShutdownController.Shutdown`）与 Phase B 严格门控、5 态 `--resume`（含 `resume_target_drift` 拦截、继承请求后重检 `--confirm-purge`、Pi 恢复后终态日志写失败的幂等重放、以及恢复期重检已完宿主后置条件）、按序 `cache → pi_package → config → data_residuals(仅 --purge all) → binary` 清理（任一 Phase B 硬失败或日志写错立即停止后续步骤）、递归输出脱敏与 `manualFollowups` 指引。对应 ADDED Requirement「两阶段跨进程互斥、冻结目标日志的可恢复安全卸载（`agent-hud uninstall --plan/--apply`）」（全部 4 个 Scenario）。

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
  - `internal/adapter/inbound/cli/uninstall_cli_test.go`（1:1 映射 Spec 全部 4 个 Scenario + 目标漂移/Pi 重放/并发屏障边界）：
    - `TestCLIUninstallPlanReadOnlyDependenciesForeignAndWorkspaceNotice`：Scenario 1（Claude 已接线、Codex 主槽位第三方但 MCP 自有、Pi 通过本地包隐式依赖稳定二进制、`cwd` 有 `.agent-hud.jsonc` → `--plan --purge all --json` 退 `0`，解析原始 `map[string]any` 断言 `requiresConfirmPurge=true`、`hasUnfinishedJournal=false`、`dependencies` 含 `primarySlotOwnership`/`backupAvailable`/`referencesManagedBinary=true`、`manualFollowups` 含工作区提醒；**验证磁盘零目录、零锁文件、零日志创建**）。
    - `TestCLIUninstallApplyBlocksPreChecksZeroLockZeroWrite`：Scenario 2（(1) 缺 `--confirm-purge` 退 `2` `purge_confirmation_required`；(2) Codex 主槽位第三方但自有 MCP 引用二进制 `Wired=false` → `--hosts claude --purge-binary --confirm-purge` 退 `2` `active_hosts_depend_on_target`；(3) Pi 托管包损坏但 `packages[]` 仍引用 `Wired=false` → `--hosts claude --purge-pi-package --confirm-purge` 退 `2` `active_hosts_depend_on_target`；(4) **Pi 仅配置自定义本地包源（非托管包）仍隐式依赖稳定二进制** → `--hosts claude --purge-binary --confirm-purge` 退 `2` `active_hosts_depend_on_target`；(5) 无 `--plan`/`--apply`、同传两者或 `--purge bad` 退 `2` `invalid_args`；**全部断言零目录/零 `uninstall.lock`/零磁盘写入**）。
    - `TestCLIUninstallApplyPreservesForeignPrimarySlotsAndPartialBackups`：Scenario 3（Agy 第三方 `statusLine`+`"orca-status"`+自有 Hook；Codex 第三方 provider+`tui_extensions_statusline=true`+自有 MCP+含双字段 `codex-statusline.json` → 退 `0`，两宿主均 `partial_foreign_preserved`，第三方项、`tui_extensions_statusline=true` 与未消费 provider 备份字段均完好保留，自有残余全部清理）。
    - `TestCLIUninstallApplyResumeTargetDriftPiReplayBarrierAndPhaseBStop`：Scenario 4（(1) Claude 目录只读 + Agy 已接线 + `config.mybackup.jsonc` + `daily-cost-notes.json.bak` + `locales/custom.json` + 外部二进制 → 首次 `--apply --purge all --confirm-purge --json` 退 `1` `partial_failure`，Agy `done`、Claude `failed`、Phase B 全 `blocked_by_prior_failure`、日志与备份保留；(2) 无日志 `--resume` 退 `2` `no_uninstall_journal`；(3) 未完成日志不传 `--resume` 重跑退 `2` `unfinished_uninstall_journal`；(4) `--resume` 传冲突 `--hosts claude` 退 `2` `resume_plan_mismatch`；(5) **切换 `XDG_CONFIG_HOME` 后执行 `--resume --confirm-purge` 退 `2` `resume_target_drift` 且零操作新目录**；(6) **继承含 purge 的日志但不传 `--confirm-purge` 退 `2` `purge_confirmation_required`**；(7) 恢复原环境、恢复 Claude 可写且期间重新接线 Agy 后执行 `--apply --resume --confirm-purge --json` → 退 `0`，重检发现 Agy 重新接线并再次解绑，Claude 解绑，Phase B 精确清理且完好保留 `config.mybackup.jsonc`/`daily-cost-notes.json.bak`/`locales/custom.json`/外部二进制，最后清日志；(8) **Pi 恢复原始包源成功但终态日志写入失败后 `--resume` 幂等跳过，绝不删除刚恢复的原始包源**；(9) 独立子测试覆盖 XDG 重合、活跃 `uninstall.lock` 并发阻断退 `1`、Phase B `purge.cache` 失败（含活 `.flock`）立即阻断 `purge.binary` 并保留日志、以及仅确认的 Windows 运行占用返 `manual_required` 退出码 `0` 而普通权限错返 `failed` 退出码 `1`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestCLIUninstall"`
  预期：编译通过，运行时失败（`unknown command: uninstall`，退出码 `2` — **有效红**）。

- [ ] **步骤 3：最小实现**
  - 新建 `internal/app/uninstall_service.go` 实现 `UninstallService`：
    - `Plan` 严格零锁零写盘，调用 `InspectHostDependencies`、`InspectPurgeTargets`、`LoadJournal` 与 `BinaryInspector` 组装完整计划（填充 `ForeignWarning`/`BackupAvailable`）与依赖阻断提示。
    - `Apply` **第一阶段零锁只读预检**（参数校验 → 组装当前 `resolvedTargets`（合并 `cleaner.ResolveBaseTargets()` 与目标宿主 `InspectHostDependencies` 的 `SettingsPath`/`HooksPath`/`SkillPath`）→ 只读 `LoadJournal` 核验 `no_uninstall_journal`/`unfinished_uninstall_journal`/`resume_plan_mismatch`/`resume_target_drift` → 继承请求后核验 `--confirm-purge` → 只读 `InspectHostDependencies` 跨宿主依赖检查；任一失败零锁零写盘立即返回）→ **第二阶段持 `AcquireUninstallLock()` 锁内复检**（复核日志、目标漂移、依赖快照，新建日志时冻结 `resolvedTargets`）→ 每步写 `in_progress` 检查点（`host.pi` 同步冻结 `ExpectedRestoredSources = dep.PendingRestoreDigests` 并在完成后保留）与终态（任意 `SaveJournal` 失败立即中止退 `1`）；Phase A 尽力执行目标宿主（`--resume` 对 `in_progress` 的 `host.pi` 若检测到 `!dep.BackupAvailable && !ws.Present` 且 `dep.ObservedPackageDigests` 包含全部 `ExpectedRestoredSources`（按多重集计）则幂等标 `skipped`；已 `done` 宿主重检 `InspectHostDependencies` 后置条件，且对已 `done` 的 `host.pi` 同样豁免已记录的 `ExpectedRestoredSources` 避免误删刚恢复的用户自定义包源）+ `daemonCtrl.Shutdown(ctx)`（仅 `not_running`/`shutdown`/`removed_stale_socket` 放行 Phase B）；Phase A 零失败且再次复核依赖快照通过后按序执行 Phase B（任一步 `failed` 立即阻断后续步骤）；全步完成后删日志并经 `RedactUninstallReport` 投影返回。
  - 新建 `internal/adapter/inbound/cli/uninstall_cmd.go`（`flag.Visit` 识别 `--resume` 显式覆写标志、校验 `--purge` 仅接受 `"all"`）；在 `cli/root.go` 注册 `uninstall` 并装配 `UninstallService`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal -run "TestCLIUninstall|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部卸载测试与架构测试通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T06): implement locked two-phase journaled UninstallService with frozen targets and Pi replay"`

红转绿记录：[执行时填写]

---

### 任务 7：Pi 扩展原生 `ctx.ui` 生命周期命令（`adapters/pi/commands.ts`）、卸载并发门禁与根包嵌入同步

**交付与验证**：新建零外部依赖模块 `adapters/pi/commands.ts` 实现 `/agent-hud` 11 子命令自动补全（导出名统一 `AGENT_HUD_SUBCOMMANDS`）、无参交互总菜单及 `init`/`config`（完整覆盖 5 大高频分组：① Preset/主题/图标；② 布局/间距/路径压缩；③ 语言/指标样式/货币；④ 定价/配额同步/行为；⑤ 作用域/单宿主覆写/Undo-Reset + 实时零写盘预览 + 乐观锁保存 + 冲突重新确认严禁自动重提交 + 刷新 HUD）/`doctor`（诊断 + 可选修复）/`sync`/`uninstall`（显式选择 Phase A 仅解绑 vs Phase A+Phase B 清理 → 二次确认取消整体零调用并保留原表面 → 卸载期间通过 `uninstalling` 独占门禁阻断一切重连/重载/会话重挂载 → 卸载结束无论成败停留 `off`，失败时指引重试 `/agent-hud uninstall` 或显式 `/agent-hud footer|below|above` 恢复显示）原生 `ctx.ui` 工作流；所有 CLI 调用统一同步子进程 `env.PWD = ctx.cwd`，并对支持 `--cwd` 的命令（`init`/`config inspect|apply|preview|undo|reset`/`doctor`/`sync`/`uninstall`，不含 `config themes`）显式传 `--cwd <ctx.cwd>`；保留既有 6 个表面控制子命令与非 UI/缺二进制优雅降级；同步更新 `pi_embed.go`、`pi_embed_arch_test.go`（含 `commands.ts` 违禁旧提示检查）与 `pi_embed_wire_test.go` 提取完整性验证。对应 ADDED Requirement「Pi 扩展原生 `ctx.ui` 生命周期命令、严格取消与卸载独占门禁」（全部 3 个 Scenario）。

**文件**：
- 创建：`adapters/pi/commands.ts`、`adapters/pi/__tests__/lifecycle_commands.test.ts`
- 修改：`adapters/pi/extension.ts`、`pi_embed.go`、`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`
- 测试：`adapters/pi/__tests__/lifecycle_commands.test.ts`、`adapters/pi/__tests__/extension_ui.test.ts`、`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`

**接口**：
- 消费：T02（`config inspect/apply/themes/preview/undo/reset --json`）、T04（`init --detect/--apply --json`）、T06（`uninstall --plan/--apply --json`）与既有 `doctor [--fix] --json`、`sync --json`
- 产出：
  - `adapters/pi/extension.ts` 扩展 `ExtensionDeps.execCli?: (binaryPath: string, args: string[], opts?: { cwd?: string; env?: NodeJS.ProcessEnv; timeoutMs?: number }) => Promise<{ code: number; stdout: string; stderr: string }>`，新增 `uninstalling` 独占状态门禁
  - `adapters/pi/commands.ts`：`AGENT_HUD_SUBCOMMANDS`（11 子命令补全项）、`defaultExecCli`（`node:child_process.execFile`，无 shell 注入，始终同步 `env.PWD = opts.cwd`）、`createLifecycleCommandHandler(hooks)`
  - `pi_embed.go` 追加 `adapters/pi/commands.ts`；`pi_embed_arch_test.go` 追加至 `requiredFiles` 与违禁词检查列表；`pi_embed_wire_test.go` 验证提取目录含 `adapters/pi/commands.ts`

- [ ] **步骤 1：写入可编译桩与失败测试**
  - 先新建最小可导入桩 `adapters/pi/commands.ts`（导出空 `AGENT_HUD_SUBCOMMANDS`、`defaultExecCli` 与空操作 `createLifecycleCommandHandler`），确保 TS 测试编译/导入成功并命中真实行为断言失败（**有效红**）。
  - 编写测试：
    - `adapters/pi/__tests__/lifecycle_commands.test.ts`：
      - `Pi /agent-hud config applies via 5-category ctx.ui menu with synced cwd/PWD, cancels cleanly, and re-confirms on config_conflict`：Scenario 1（验证(a) 菜单覆盖全部 5 大高频分组；(b) 进程继承 `PWD=/stale/dir`、会话 `ctx.cwd="/real/ws "` 含尾随空格时，`config inspect`/`apply`/`preview` 参数含 `--cwd /real/ws `、`config themes --json` **不传 `--cwd`**，且所有子进程 `env.PWD === "/real/ws "`；(c) 正常应用并触发 HUD 重绘；(d) 任意 `select`/`confirm` 取消返回 `undefined`/`false` 时零写命令调用且表面不变；(e) `config_conflict` 时**绝不自动重提交**，重新 `inspect` 通知差异并需用户再次明确确认）。
      - `Pi /agent-hud uninstall aborts with zero calls on cancel, holds uninstalling mutex, and guides footer/below/above on failure`：Scenario 2（验证(a) 用户在二次 `confirm` 返回 `false` 时整体中止、**`execCli` 零次调用 `uninstall --apply`**、原 `footer` 表面和客户端连接保持不变；(b) 确认后先置 `uninstalling=true` 切 `off` 断连，在挂起的 `execCli` 期间并发触发 `/agent-hud reload`、`/agent-hud footer`、`session_start` 与迟到渲染响应均被门禁拦截零重连，完成后停在 `off` 并通知结果与脱敏 `manualFollowups`；(c) 卸载失败分支通知指引重试 `/agent-hud uninstall` 或显式执行 `/agent-hud footer` / `below` / `above`，**不误导执行 `/agent-hud reload`**）。
      - `Pi /agent-hud degrades gracefully without hasUI or missing binary while preserving 6 legacy subcommands and 11 completions`：Scenario 3（`mode="print"` / `hasUI=false` 与 `resolveBinary -> null` 均零异常、不调 `ctx.ui.select`、发出可读通知；校验 `getArgumentCompletions` 覆盖全部 11 子命令、`init`/`doctor --fix`/`sync` 交互路径与既有 `footer|below|above|off|status|reload` 零变化）。
      - `Pi lifecycle commands full-isolation E2E against real compiled agent-hud binary`：在临时目录 `go build` 编译真实二进制并**显式隔离全部 14 项环境变量**（`HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`XDG_DATA_HOME`/`CLAUDE_CONFIG_DIR`/`ANTIGRAVITY_CLI_CONFIG_DIR`/`ANTIGRAVITY_HOOKS_PATH`/`ANTIGRAVITY_SKILLS_DIR`/`CODEX_HOME`/`PI_CODING_AGENT_DIR`/`AGENT_HUD_SOCKET`/`AGENT_HUD_BIN` 固定为临时编译二进制/`AGENT_HUD_PACKAGE_DIR=""` 清空外部覆盖/`PATH` + 工作区 `PWD` 含尾随空格 `"/.../ws "`），真实跑通 `/agent-hud init`（含相对包路径解析验证）→ `/agent-hud config`（覆盖 `config themes --json` 无 `--cwd`）→ `/agent-hud doctor` → `/agent-hud uninstall`，断言磁盘真实结果且宿主真实用户目录零触碰。
    - 更新 `pi_embed_arch_test.go`（将 `adapters/pi/commands.ts` 加入 `requiredFiles` 与违禁词检查）与 `internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`（在 `TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline` 中断言提取目录存在 `adapters/pi/commands.ts`）。

- [ ] **步骤 2：确认有效红**（两条命令独立执行，不以 `&&` 串联）
  运行 1：`node --test adapters/pi/__tests__/lifecycle_commands.test.ts`
  预期 1：TS 测试成功导入桩文件并在目标行为断言处失败（**有效红**）。
  运行 2：`go test -race -count=1 . ./internal/adapter/outbound/storage/settings -run "TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets|TestPiEmbedded|TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline"`
  预期 2：Go 根包内嵌与提取门禁因 `PiPackageFS` 缺 `adapters/pi/commands.ts` 在断言处失败（**有效红**）。

- [ ] **步骤 3：最小实现**
  - 实现 `adapters/pi/commands.ts`：`AGENT_HUD_SUBCOMMANDS`、`defaultExecCli`（始终同步 `env.PWD = cwd`、无 shell 注入；仅对支持 `--cwd` 的命令传 `--cwd <cwd>`，绝不对 `config themes` 传 `--cwd`）、无参交互菜单、`init` / `config`（5 大高频分组 + 实时零写盘预览 + 取消零写盘 + `config_conflict` 重查提醒后由用户手动重选确认）/ `doctor` / `sync` / `uninstall`（明确区分 Phase A 仅解绑与 Phase A+Phase B，二次确认拒绝则整体零调用中止，确认后调用 `beginUninstall()` 锁闭并发再执行；失败时通知指引重试 `/agent-hud uninstall` 或显式 `/agent-hud footer|below|above`）。
  - 更新 `adapters/pi/extension.ts`：添加 `ExtensionDeps.execCli`、`uninstalling` 独占状态门禁（拦截 `mountSurface`/`scheduleRender`/`dispatchRender`/`reload`/表面切换/`session_start` 并发激活）、挂载 `getArgumentCompletions` 与 `createLifecycleCommandHandler`。
  - 更新 `pi_embed.go` `//go:embed` 追加 `adapters/pi/commands.ts`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`node --test adapters/pi/__tests__/*.test.ts && go test -race -count=1 . ./internal/adapter/outbound/storage/settings -run "TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets|TestPiEmbedded|TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline" && go vet ./...`
  预期：全部 Pi Node 测试、根包内嵌与离线提取完整门禁及 `go vet` 全绿。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T07): add Pi native ctx.ui lifecycle commands with uninstall guard, cwd sync, and embed verification"`

红转绿记录：[执行时填写]

---

### 任务 8：统一结构化 `skills/agent-hud/SKILL.md`、四端插件清单同步与全量门禁收口

**交付与验证**：重写单源 `skills/agent-hud/SKILL.md` 为四端统一 `/agent-hud <init|config|doctor|uninstall|sync>` 结构化原生多选问答与无头 `--json` 引擎手册（完整覆盖 5 大高频配置分组、第三方冲突确认、配置冲突重确认、两步卸载二次确认、独立终端 TUI Config Studio 入口及二进制/`PATH` 指引，严守既有测试锚点与违禁旧文案红线）；同步更新 `.claude-plugin/{plugin,marketplace}.json`、`.antigravity-plugin/plugin.json`（`suggestedPrompts`）、`.codex-plugin/plugin.json`（`interface.defaultPrompt`，保留 `skills` 与 `mcpServers` 路径）元信息与推荐提示词；运行 `python3 scripts/bump-version.py --verify-sync` 及全部架构、内嵌、提取、五语、清单与官方插件校验器。对应 ADDED Requirement「统一结构化 Agent Skill 与四端插件清单同步」（1 个 Scenario）。

**文件**：
- 修改：`skills/agent-hud/SKILL.md`、`.claude-plugin/plugin.json`、`.claude-plugin/marketplace.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`、`internal/adapter/inbound/cli/codex_manifest_test.go`
- 测试：`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`、`internal/adapter/inbound/cli/codex_manifest_test.go`、`adapters/pi/__tests__/state_and_manifest.test.ts`、`internal/adapter/outbound/i18n/translator_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T02/T04/T06 全部 CLI 无头 `--json` 命令签名、T07 Pi `/agent-hud` 11 子命令契约
- 产出：
  - 单源 `skills/agent-hud/SKILL.md`（被 `pi_embed.go`、受管 Skill 同步、Pi 包与三端插件清单共同消费）
  - 更新后的四端插件清单与全量静态门禁断言（含 `scripts/bump-version.py --verify-sync`）

- [ ] **步骤 1：写失败测试**
  - 在 `internal/adapter/inbound/cli/codex_manifest_test.go` 新增 `TestUnifiedSkillAndPluginManifestsV2LifecycleParity`：
    - 断言 `skills/agent-hud/SKILL.md` 包含统一无头子命令契约（`init --detect --json`、`init --apply`、`config inspect --json`、`config apply`、`config themes --json`、`config preview`、`doctor --fix --json`、`sync --json`、`uninstall --plan --json`、`uninstall --apply`、`--confirm-purge`、`--replace-hosts`）与 5 大高频配置分组，继续保留既有必需锚点（`--host codex`、`/statusline`、`agent-hud mcp`），严禁包含 `pi install npm:agent-hud` 与 `scripts/ensure-binary.sh`；
    - 断言 `.antigravity-plugin/plugin.json` 的 `suggestedPrompts` 与 `.codex-plugin/plugin.json` 的 **`interface.defaultPrompt`** 指向 v2 `/agent-hud init` / `/agent-hud config` / `/agent-hud doctor`（不含过时 `/agent-hud setup`），同时断言 `.codex-plugin/plugin.json` 的 `skills == "./skills/"` 与 `mcpServers == "./.mcp.codex.json"` 保持不变；
    - 断言 `.claude-plugin/plugin.json` 与 `.claude-plugin/marketplace.json` 合法 JSON 且描述覆盖全部四宿主（Claude Code / Antigravity / Pi / Codex）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run TestUnifiedSkillAndPluginManifestsV2LifecycleParity`
  预期：编译通过，断言失败（旧 `SKILL.md` 缺 v2 无头引擎指令，`.antigravity-plugin/plugin.json` 含 `/agent-hud setup`，`.codex-plugin/plugin.json` `interface.defaultPrompt` 未含 v2 入口 — **有效红**）。

- [ ] **步骤 3：最小实现**
  - 重写 `skills/agent-hud/SKILL.md`：按 `/agent-hud [init|config|doctor|uninstall|sync]` 编写清晰路由、宿主原生多选问答流程、无头 `--json` 命令对照表、5 大高频配置分组（Preset/主题/图标、布局/间距/路径、语言/指标/货币、定价/配额/行为、作用域/单宿主覆写/恢复）、第三方冲突与配置冲突重确认及卸载二次确认护栏、独立终端 `agent-hud config` TUI 与 `PATH` 指引、Pi 11 子命令与 Codex `/statusline` + `agent-hud mcp` 指南。
  - 更新 `.claude-plugin/plugin.json`、`.claude-plugin/marketplace.json`、`.antigravity-plugin/plugin.json`（`suggestedPrompts`）与 `.codex-plugin/plugin.json`（`interface.defaultPrompt`），版本号保持与其他清单一致，不动 `package.json` 的零运行依赖与可选 peerDependencies。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 . ./internal ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli ./internal/adapter/outbound/i18n -run "TestRootPiEmbed|TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline|TestASTArchitectureBoundaries|TestUnifiedSkillAndPluginManifests|TestCodex|TestFiveLanguage|TestFiveLocale" && node --test adapters/pi/__tests__/state_and_manifest.test.ts && python3 scripts/bump-version.py --verify-sync && claude plugin validate . && claude plugin validate .claude-plugin/marketplace.json && agy plugin validate . --strict && go vet ./...`
  预期：全部 Go/TS 门禁、离线提取检查、版本同步检查、官方插件校验与 `go vet` 全绿。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T08): update unified SKILL.md and four-host plugin manifests for v2 lifecycle"`

红转绿记录：[执行时填写]

---

## 执行记录

[执行时填写：工作区与分支、偏差、任务外发现、Requirement 对账、交付方式]
