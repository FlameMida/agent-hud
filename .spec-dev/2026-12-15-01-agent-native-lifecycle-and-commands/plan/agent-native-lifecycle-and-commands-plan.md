# agent-native-lifecycle-and-commands 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：交付 `agent-hud v2` 路线图子项目 `#4 agent-native-lifecycle-and-commands`，落地无头 `--json` 生命周期引擎（`init --detect/--apply`、`config inspect/apply/themes/preview/undo/reset`、`doctor [--fix]`、`uninstall --plan/--apply`、`sync`）、四端统一 `/agent-hud <init|config|doctor|uninstall|sync>` 原生入口（含单源受管 Skill 三态同步与 Pi 原生 `ctx.ui` 交互）、无条件 OS peer-verified 伴生 Daemon 关停与两阶段日志化可恢复安全卸载，同时保留独立终端 Bubble Tea v2 TUI 与清晰二进制/`PATH` 指引。

**Spec**：`.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`（归属路线图 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md` 子项目 `#4`，经独立只读子代理二轮复核 `Approved`；配套 [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)）

**非目标与全局约束**：
- **非目标**：不重设计 `#1`–`#3` 渲染排版、主题调色板、计费账本与配额仲裁逻辑；不移除或重写独立终端 Bubble Tea v2 TUI（`setup`/`config`/`inspect`/`-p`）；不自动修改用户 shell 启动脚本（`~/.zshrc`/`~/.bashrc`/`config.fish`/PowerShell Profile）或系统目录（`/usr/local/bin`/`~/.local/bin`）；不在 Claude 另建 `commands/*.md` 或复制多份 `SKILL.md`；不自动删除外部二进制或跨仓库工作区 `.agent-hud.jsonc`；不引入外部 npm 运行依赖或 `postinstall` 脚本；完全忽略历史分支 `feature/hud-consistency`。
- **硬约束**：
  - `CGO_ENABLED=0` 六平台（`darwin/linux/windows` × `arm64/amd64`）纯静态单二进制；
  - 严守 `internal/arch_test.go`（`internal/` 零 `func init()`；`internal/domain/...` 含 `_test.go` 禁导 `adapter`/`app`/`charm.land`/`os`/`os/exec`/`net`/`io/fs`/`syscall`；`internal/port` 禁导 `adapter`/`app`/`charm.land`；`internal/app` 非测试禁导 `adapter`/`charm.land`）与 `pi_embed_arch_test.go`（根包 `pi_embed.go` 仅声明嵌入变量与 `embed`/`io/fs`，无遗留死提示）；
  - 保持既有 `port.HostSettingsStore`、`port.ConfigStore`、`port.ConfigUseCase`、`port.DaemonController` 接口签名向后兼容（所有新增能力经非破坏可选端口或新增用例暴露）；
  - 既有非 TTY 契约零破坏：`setup`、无子命令交互 `config`、`config --wizard` 与互斥 `config --project --wizard` 在非 TTY 下保持退出码 `2` 且零写盘；既有 `HostSettingsStore.Unwire` / `agent-hud unwire` 在主槽位为第三方时保持返回 `port.ErrForeignStatusLine`（退出码 `3`）；
  - 统一脱敏分级：路径字段一律经 `layout.RedactPathSensitive`（保留完整合法本地路径，绝不 48 列截断），错误与提示文本经 `layout.RedactText`（剥离凭据/令牌/邮箱/`agy-<12hex>`），绝不暴露 `AccountEmailHash`；
  - 统一退出码：`0` 成功/只读/离线跳过/仅剩 `manual_required`；`1` 运行期错/`config_conflict`/`partial_failure`/修复失败；`2` 非法参数/校验失败/配置损坏/缺 `--confirm-purge`/`no_undo_backup`/日志冲突/跨宿主依赖阻断/非 TTY TUI；`3` 未授权第三方宿主冲突（`foreign_conflict`）；
  - 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 键对齐；提交时保留既有未跟踪的 `#1`/`#2`/`#3` `acceptance/` 目录不动。

**架构与关键取舍**：
遵循六边形单向依赖与 [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)：先在 `T01` 冻结全部新增端口与 DTO、统一 CLI `--json` 错误信封与二进制/`PATH` 探测安装器，并立即接通 `doctor --json` 二进制/`PATH` 诊断闭环；随后并行展开三条独立纵向切片——`T02`（JSONC 原子补丁引擎与无头 `config inspect/apply/themes/preview/undo/reset`）、`T03`（单源受管 Skill 保守三态同步、语义化 `wire-state` 读写、`wire`/`unwire`/`UnwireForUninstall` 与 `doctor --fix` 独立 `host.<h>.skill` 修复）和 `T05`（无条件 OS peer-verified 伴生 Daemon 关停与受管卸载路径清理器/日志存储）；再由 `T04` 汇聚 `InitService` + CLI `init --detect/--apply`，`T06` 汇聚 `UninstallService` + CLI `uninstall --plan/--apply`；最后在 `T07` 落地 Pi 零外部依赖原生 `ctx.ui` 模块 `adapters/pi/commands.ts`（同步登记 `pi_embed.go`），在 `T08` 重写统一 `skills/agent-hud/SKILL.md`、更新四端插件清单并验证五语/架构/官方插件门禁（详见 Spec「方案设计与关键接口」）。

**界面定稿**：无（本特性交付无头 `--json` CLI、结构化 Agent Skill 与 Pi 原生 `ctx.ui` 对话框，不修改终端 HUD 视觉布局或独立 TUI Studio 页面布局）。

**测试命令**：
- 单个测试：`go test -race -count=1 ./<pkg> -run <TestName>`（TS：`node --test --test-name-pattern "<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./...`
- 受影响范围：本计划新增或修改的 Go/TS 测试文件 + 直接引用被改源文件的包测试（`./internal/adapter/outbound/storage/{paths,jsonc,settings}`、`./internal/adapter/inbound/{cli,daemon}`、`./internal/app`、`./internal/adapter/outbound/i18n`）+ `go test -race -count=1 ./internal -run TestASTArchitectureBoundaries` + `go test -race -count=1 . -run TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` + `node --test adapters/pi/__tests__/*.test.ts`
- 全量：`go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 共享生命周期端口、统一 `--json` 错误信封与二进制/`PATH` 探测安装（含 `doctor --json` 闭环） | — | — | `port.{BinaryStatus,BinaryInstallResult,BinaryInspector,BinaryInstaller,InitUseCase,ConfigLifecycleUseCase,ConfigPatchStore,UninstallUseCase,UninstallHostStore,DaemonShutdownController,UninstallFileCleaner}` 与全部增量 DTO 字段；`paths.{InspectBinary,InstallToStable,NewBinaryManager}`；`cli.{hasJSONFlag,writeJSONError}`；`app.DoctorService.SetBinaryInspector` 与 `cli` `doctor [--cwd]` 二进制/`PATH` 输出 |
| T02 原子 JSONC 补丁引擎与无头 `agent-hud config inspect/apply/themes/preview/undo/reset` | T01 | `port.{ConfigPatchRequest,ConfigPatchResult,ConfigPatchStore,ConfigLifecycleUseCase,ConfigInspectReport,ThemeCatalogReport,ConfigPreviewRequest,ConfigPreviewReport}`, `cli.{hasJSONFlag,writeJSONError}` | `jsonc.Store.{ApplyPatch,HasUndo}`；`app.ConfigService.{Inspect,Apply,Themes,PreviewDraft,SetPreviewUseCase}`；`cli` `config inspect/apply/themes/preview` 及 `undo/reset --json`（保留非 TTY `setup`/`config` 退出码 `2`） |
| T03 单源受管 Skill 三态同步、语义化 `wire-state` 读写、`wire`/`unwire`/`UnwireForUninstall` 与 `doctor --fix` 联动 | T01 | `port.{UninstallHostStore,WireStateInfo,HostUninstallResult,SkillSyncResult,WireOptions.SkipSkill,WireResult,HostWireStatus,HostCheck}` | `settings.WireStateRecord`（增 `SkillPath`/`SkillManaged`/`SkillSHA256`/`SkillOptOut` 与 `readWireState`/`mergeWireState`/语义漂移）；`settings.JSONSettingsStore.{InspectWireState,UnwireForUninstall,EnsureManagedSkillOnly}` + `WireWithOptions` `--no-skill`/Skill 同步 + `Unwire` Agy 回滚与缺文件清理；`app.DoctorService`（填充 `HostCheck` 4 新字段）；`app.RepairService`（独立 `host.<h>.skill` 修复与后检）；`cli` `wire --no-skill` |
| T04 无头初始化服务与 CLI（`agent-hud init --detect/--apply`） | T01, T02, T03 | `port.{InitUseCase,BinaryInspector,BinaryInstaller,ConfigLifecycleUseCase,ConfigStore,HostSettingsStore,DoctorUseCase}`, `cli.{hasJSONFlag,writeJSONError}` | `app.InitService`（`Detect`/`Apply`）；`cli/init_cmd.go` 与 `cli/root.go` `init` 子命令注册与装配 |
| T05 无条件安全伴生 Daemon 关停与受管卸载文件清理器/日志存储 | T01 | `port.{DaemonShutdownController,DaemonShutdownResult,UninstallFileCleaner,UninstallJournal,PurgeTargetInventory,PurgeOptions,PurgeStepResult}` | `daemon.Controller.Shutdown(ctx)` / `daemon.Shutdown(ctx, sockPath, cacheDir)`；`paths.UninstallCleaner`（`LoadJournal`/`SaveJournal`/`RemoveJournal`/`InspectPurgeTargets`/`PurgeTarget`） |
| T06 两阶段日志化可恢复安全卸载服务与 CLI（`agent-hud uninstall --plan/--apply`） | T01, T03, T05 | `port.{UninstallUseCase,UninstallHostStore,DaemonShutdownController,UninstallFileCleaner,DoctorUseCase}`, `cli.{hasJSONFlag,writeJSONError}` | `app.UninstallService`（`Plan`/`Apply` 含 Phase A 尽力执行 + Phase B 门控 + 跨宿主依赖预检 + 4 态 `--resume`）；`cli/uninstall_cmd.go` 与 `cli/root.go` `uninstall` 子命令注册与装配 |
| T07 Pi 扩展原生 `ctx.ui` 生命周期命令（`adapters/pi/commands.ts`）与根包嵌入同步 | T02, T04, T06 | CLI 无头 `--json` 契约（`init`/`config`/`doctor`/`sync`/`uninstall`） | `adapters/pi/commands.ts`（`createLifecycleCommandHandler`/`COMMAND_COMPLETIONS`/`defaultExecCli`）；`adapters/pi/extension.ts`（`ExtensionDeps.execCli`、`getArgumentCompletions`、11 子命令路由与卸载前 `off` 断连）；`pi_embed.go` & `pi_embed_arch_test.go` 同步内嵌 `adapters/pi/commands.ts` |
| T08 统一结构化 `skills/agent-hud/SKILL.md`、四端插件清单同步与全量门禁收口 | T02, T04, T06, T07 | 全部 CLI 无头命令与 Pi 扩展命令契约 | 重写 `skills/agent-hud/SKILL.md`；更新 `.claude-plugin/{plugin,marketplace}.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`；同步五语词典（如有新键）；通过 `pi_embed_arch_test`、`codex_manifest_test`、`state_and_manifest.test.ts`、`arch_test` 及 `claude`/`agy plugin validate` |

---

### 任务 1：共享生命周期端口、统一 `--json` 错误信封与二进制/`PATH` 探测安装（含 `doctor --json` 闭环）

**交付与验证**：冻结 `#4` 全部非破坏性入站/出站端口与 DTO，落地跨平台只读 `BinaryStatus` 探测（`currentPath`/`stablePath`/`stableExists`/`currentIsStable`/`needsInstall`/`inPath`/`pathResolved`/`stableDirInPath`/`shell`/`pathGuidance`）与排他锁原子二进制安装器 `InstallToStable`（跳过 Go `.test` 产物、绝不修改 shell rc），抽象统一 CLI `--json` 预扫描错误信封，并立即接入 `DoctorService` 与 `agent-hud doctor --json` 打通首条真实端到端 CLI 闭环。对应 MODIFIED Requirement「环境诊断与安全自愈（`binary` 与 `PATH` 指引部分）」及后续全部任务的共享契约底座。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/binary.go`、`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/json_error.go`、`internal/adapter/inbound/cli/doctor_binary_cli_test.go`
- 修改：`internal/port/inbound.go`、`internal/port/outbound.go`、`internal/app/doctor_service.go`、`internal/adapter/inbound/cli/root.go`、`internal/adapter/inbound/cli/sync.go`
- 测试：`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/doctor_binary_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：—
- 产出：
  - `internal/port/inbound.go`：
    - `BinaryStatus{Version, CurrentPath, StablePath, StableExists, CurrentIsStable, NeedsInstall, InPath, PathResolved, StableDirInPath, Shell, PathGuidance}`
    - `BinaryInstallResult{Action, Reason, SourcePath, TargetPath, WiredBinaryPath, Binary BinaryStatus}`（`Action`: `"installed"|"updated"|"up_to_date"|"skipped"|"failed"`）
    - `DoctorReport.Binary *BinaryStatus`（`json:"binary,omitempty"`）
    - `HostCheck` 增量字段：`SkillPath string`, `SkillStatus string`, `WireStatePresent bool`, `WireStateDrift bool`（均 `omitempty`）
    - `WireOptions.SkipSkill bool`；`WireResult` 增量字段：`SkillPath string`, `SkillStatus string`, `SkillError string`
    - `InitUseCase`（`Detect(ctx, InitDetectRequest) (InitDetectReport, error)`、`Apply(ctx, InitApplyRequest) (InitApplyReport, int, error)`）及配套 DTO（`InitDetectRequest`/`InitDetectReport`/`InitHostCheck`/`InitConfigStatus`/`InitApplyRequest`/`InitApplyReport`/`InitHostResult`/`InitPostCheck`）
    - `ConfigLifecycleUseCase`（`Inspect(cwd string, project bool) (ConfigInspectReport, error)`、`Apply(req ConfigPatchRequest) (ConfigPatchResult, error)`、`Themes() ThemeCatalogReport`、`PreviewDraft(ctx, ConfigPreviewRequest) (ConfigPreviewReport, error)`）及配套 DTO（`ConfigInspectReport`/`ConfigPatchRequest{Project, CWD, Set, Unset, CheckSHA256, ExpectedSHA256, DryRun}`/`ConfigPatchResult`/`ThemeCatalogItem`/`ThemeCatalogReport`/`ConfigPreviewRequest`/`ConfigPreviewReport`）
    - `UninstallUseCase`（`Plan(ctx, UninstallRequest) (UninstallPlan, error)`、`Apply(ctx, UninstallRequest) (UninstallReport, int, error)`）及配套 DTO（`UninstallRequest`/`UninstallPlan`/`UninstallStepPlan`/`UninstallReport`/`UninstallStepResult`/`UninstallJournal`/`UninstallJournalRequest`/`UninstallJournalStep`）
  - `internal/port/outbound.go`：
    - `HostWireStatus` 增量字段：`SkillPath string`, `SkillStatus string`, `WireStatePresent bool`, `WireStateDrift bool`
    - `BinaryInspector`：`InspectBinary(version string, env map[string]string) BinaryStatus`
    - `BinaryInstaller`：`BinaryInspector` + `InstallToStable(ctx context.Context, version string, env map[string]string) (BinaryInstallResult, error)`
    - `ConfigPatchStore`：`ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error)`、`HasUndo(targetProject bool, cwd string) bool`
    - `WireStateInfo`、`SkillSyncResult`、`HostUninstallResult` 与 `UninstallHostStore`：`InspectWireState(host string) (WireStateInfo, error)`、`UnwireForUninstall(host string) (HostUninstallResult, error)`、`EnsureManagedSkillOnly(host string) (SkillSyncResult, error)`
    - `DaemonShutdownController`：`Shutdown(ctx context.Context) (DaemonShutdownResult, error)`
    - `PurgeTargetInventory`、`PurgeOptions`、`PurgeStepResult` 与 `UninstallFileCleaner`：`LoadJournal() (UninstallJournal, bool, error)`、`SaveJournal(UninstallJournal) error`、`RemoveJournal() error`、`InspectPurgeTargets(cwd string) PurgeTargetInventory`、`PurgeTarget(target string, opts PurgeOptions) PurgeStepResult`
  - `paths.NewBinaryManager(opts ...BinaryOption) *BinaryManager`（支持注入 `exePathFn` 与测试 env，实现 `port.BinaryInstaller`；生产默认读 `os.Executable()` + `AGENT_HUD_TEST_SELF_BINARY` 覆盖并自动跳过 `.test`/`.test.exe`）
  - `cli/json_error.go`：`hasJSONFlag(args []string) bool`、`writeJSONError(stdout io.Writer, code, msg string)`（经 `layout.RedactText` 脱敏，供 `sync`/`init`/`config`/`doctor`/`uninstall` 复用）
  - `app.DoctorService.SetBinaryInspector(inspector port.BinaryInspector, env map[string]string)`

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/paths/binary_test.go`：
    - `TestInspectBinaryPathDetectionAndShellGuidance`：分别构造 `SHELL=/bin/zsh`、`/bin/bash`、`/usr/local/bin/fish` 与 Windows/empty `SHELL` 的隔离 `env`；验证 `<DataDir>/bin/agent-hud` 不存在时 `StableExists=false`、`InPath=false`、`StableDirInPath=false`、`PathGuidance` 包含对应 Shell 命令且未修改 `~/.zshrc`/`~/.bashrc`；放入外部 `PATH` 二进制遮蔽时验证 `InPath=true`、`StableDirInPath=false`、`PathResolved` 指向外部路径；验证路径经 `layout.RedactPathSensitive` 保留完整合法路径（不截断至 48 列）但脱敏查询令牌。
    - `TestInstallToStableAtomicCopyUpToDateAndTestBinarySkip`：将模拟独立可执行文件安装至 `<DataDir>/bin/agent-hud`，验证首次返回 `Action="installed"` 且 SHA-256 与源文件一致、权限可执行；二次运行返回 `Action="up_to_date"` 且文件 mtime 零变更；源文件变更后返回 `Action="updated"`；普通 `.test` 路径返回 `Action="skipped"`（`Reason="test_binary"`）且零写盘。
  - `internal/adapter/inbound/cli/doctor_binary_cli_test.go`：
    - `TestDoctorJSONReportsBinaryPathGuidanceAndReadOnly`：在隔离 `HOME`/`XDG_*` 运行 `cli.Run(ctx, []string{"doctor", "--host", "all", "--json"}, ...)`，断言退出码 `0`、`DoctorReport.Binary != nil`、`Binary.StablePath` 等于 `<DataDir>/bin/agent-hud`、`Binary.StableExists == false`、`Binary.InPath == false`、`Binary.PathGuidance != ""`，且磁盘未创建配置文件/锁/socket；运行 `doctor --bad-flag --json` 断言退出码 `2`、stdout 输出 `{"ok":false,"errorCode":"invalid_args",...}` 且 stderr 为空。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli -run "TestInspectBinaryPathDetection|TestInstallToStableAtomic|TestDoctorJSONReportsBinary"`
  预期：编译/断言失败（`BinaryManager`、`DoctorReport.Binary` 及 `doctor` 预扫描 JSON 错误信封尚未实现）。

- [ ] **步骤 3：最小实现**
  - 在 `internal/port/inbound.go` 与 `internal/port/outbound.go` 定义全部新增接口、DTO 与 `omitempty` 增量字段（严守零 `adapter`/`app` 导入）。
  - 新建 `internal/adapter/outbound/storage/paths/binary.go` 实现 `BinaryManager`（`InspectBinary`、`InstallToStable`，使用 `AcquireFileLock` + 兄弟临时文件 `Sync` + SHA-256 核验 + `Rename`，对路径调用 `layout.RedactPathSensitive`）。
  - 新建 `internal/adapter/inbound/cli/json_error.go` 统一 `hasJSONFlag`/`writeJSONError` 并让 `cli/sync.go` 复用；在 `app/doctor_service.go` 新增 `SetBinaryInspector` 填充 `DoctorReport.Binary`；在 `cli/root.go` 装配 `paths.NewBinaryManager()`、为 `runDoctor` 增加 `--cwd` 与预扫描 `--json` 参数错误信封，并在文本模式展示二进制路径与 `PATH` 指引。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli ./internal -run "TestInspectBinaryPathDetection|TestInstallToStableAtomic|TestDoctorJSONReportsBinary|TestDoctor|TestSync|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，`TestASTArchitectureBoundaries` 零违规，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): define lifecycle ports, unified JSON error envelope, and binary/PATH inspector"`

红转绿记录：[执行时填写]

---

### 任务 2：原子 JSONC 补丁引擎与无头 `agent-hud config inspect/apply/themes/preview/undo/reset`

**交付与验证**：落地单次文件锁事务内原子组合 `set + unset`、显式 `--expected-sha256` 乐观锁（通过 `flag.Visit` 区分未传与显式空串 `""`）、零写盘 `--dry-run` 与 `ADR-0003` 工作区安全锁的 `jsonc.Store.ApplyPatch`，扩展 `app.ConfigService`（`Inspect`/`Apply`/`Themes`/`PreviewDraft`）及 CLI `config inspect/apply/themes/preview` 与 `undo/reset --json`，同时保持非 TTY 下 `setup`/`config`/`config --wizard` 退出码 `2` 零回归。对应 ADDED Requirement「无头配置检查、原子补丁、主题目录与零写盘预览」（4 个 Scenario）与 MODIFIED Requirement「独立终端 TUI 与非 TTY 兼容性保留」（1 个 Scenario）。

**文件**：
- 创建：`internal/adapter/outbound/storage/jsonc/patch_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cmd.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`、`internal/app/config_service.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/outbound/storage/jsonc/patch_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`、`internal/adapter/inbound/cli/tui_cli_test.go`

**接口**：
- 消费：T01 的 `port.{ConfigPatchRequest,ConfigPatchResult,ConfigPatchStore,ConfigLifecycleUseCase,ConfigInspectReport,ThemeCatalogReport,ConfigPreviewRequest,ConfigPreviewReport}`、`cli.{hasJSONFlag,writeJSONError}`
- 产出：
  - `jsonc.Store.ApplyPatch(req port.ConfigPatchRequest) (port.ConfigPatchResult, error)`（严格校验键集合无重叠、`--project` 拒 `customSegments`、`CheckSHA256` 乐观锁、单次 `.undo.jsonc` 备份、`DryRun` 零写盘不建目录/锁）
  - `jsonc.Store.HasUndo(targetProject bool, cwd string) bool`
  - `app.ConfigService.SetPreviewUseCase(p port.PreviewUseCase)`
  - `app.ConfigService.{Inspect(cwd string, project bool) (port.ConfigInspectReport, error), Apply(req port.ConfigPatchRequest) (port.ConfigPatchResult, error), Themes() port.ThemeCatalogReport, PreviewDraft(ctx context.Context, req port.ConfigPreviewRequest) (port.ConfigPreviewReport, error)}`
  - CLI：`agent-hud config inspect|apply|themes|preview` 与 `config undo|reset [--cwd <dir>] [--json]`；`--patch-json` / `--patch-stdin`（限 256 KiB）严格解析顶层 `{"set":{...},"unset":[...]}`（`DisallowUnknownFields`、扁平路径、拒显式/嵌套 `null` 与整数字段非精确浮点如 `3.5`、与 `--set`/`--unset` 互斥）

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/jsonc/patch_test.go`：
    - `TestApplyPatchAtomicSetUnsetOptimisticLockAndCommentPreservation`：带注释全局 `config.jsonc` 取得 `S1`，单次 `ApplyPatch` 同时执行 `set`（`theme.name=nord`, `layout.paddingLeft=3`）与 `unset`（`hostOverrides.codex.theme.name`），验证注释保留、仅生成一份 `.undo.jsonc`、`NewSHA256 != S1`；再次传旧 `S1` 返回 `port.ErrConfigConflict` 且文件零修改；验证显式 `CheckSHA256: true, ExpectedSHA256: ""` 在文件已存在时返回冲突、文件不存在时放行。
    - `TestApplyPatchRejectsProjectCustomSegmentsOverlapAndDryRunZeroWrite`：验证 `--project` 下 `customSegments.*` 被拒、`set`/`unset` 同键重叠被拒、`DryRun: true` 在空白 `ws` 目录下不创建 `.agent-hud.jsonc` 或 `.lock` 且返回有效 `EffectiveProfile`。
  - `internal/adapter/inbound/cli/config_lifecycle_cli_test.go`：
    - `TestCLIConfigApplyAtomicOptimisticLockAndConflict`：Scenario「config apply 单次事务原子执行 set+unset 并校验显式 SHA-256 乐观锁」（退出码 `0` → 复用旧 `S1` 退出码 `1`、`errorCode="config_conflict"`）。
    - `TestCLIConfigApplyValidationRejectionsAndDryRunZeroWrite`：Scenario「config apply 拒绝非法补丁、工作区 customSegments、混用标志并保证干跑零写盘」（(1) `--project customSegments`、(2) `layout.paddingLeft: 3.5` + 未知字段 `"extra": 1`、(3) `--patch-json` 混用 `--set theme.icons=ascii`、(4) 显式 `null` 均退 `2` 且零写盘；`--dry-run` 退 `0` 且零文件/锁创建）。
    - `TestCLIConfigInspectCorruptAndUndoNoBackup`：Scenario「config inspect 损坏配置与 config undo 无备份返回确定性结构化错误」（`inspect --json` 退 `2`、`ok=false`、`valid=false`、`errorCode="corrupt_config"`、`hasUndo=false`；`undo --json` 退 `2`、`errorCode="no_undo_backup"`）。
    - `TestCLIConfigThemesAndDraftPreviewZeroWrite`：Scenario「config themes 与 config preview 提供零写盘主题目录与草稿渲染」（6 套主题 + preset/pathStyle/locale/metrics 枚举；`config preview --host codex --format uitree --set theme.name=tokyo-night --width 120 --json` 退 `0`、合法 `UiTree` JSON + `plainLines`、零写盘）。
    - `TestCLINonTTYSetupConfigPreservedWithHeadlessInspect`：Scenario「非 TTY 下交互式 setup/config 保持退出码 2 且不干扰新增无头子命令」（非 TTY `setup`/`config`/`config --wizard` 均退 `2` 且提示包含 `init`/`config inspect`；`config inspect --json` 退 `0`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli -run "TestApplyPatch|TestCLIConfig|TestCLINonTTYSetupConfigPreserved"`
  预期：测试失败（`ApplyPatch`/`HasUndo` 与 `config inspect/apply/themes/preview` 尚未实现）。

- [ ] **步骤 3：最小实现**
  - 在 `internal/adapter/outbound/storage/jsonc/store.go` 实现 `ApplyPatch` 与 `HasUndo`（复用既有 `parseProfileJSONC`/`setPointerLossless`/`ValidateAndCoerceSet`/`ValidateUnsetPath`/`ValidateProfile`；`DryRun` 全内存路径零文件/锁创建）。
  - 在 `internal/app/config_service.go` 实现 `Inspect`、`Apply`、`Themes`（遍历 `config.ThemeNames()` + `config.ThemePreset`）、`PreviewDraft`（通过 `ApplyPatch{DryRun: true}` 生成内存 `DraftProfile` 交由 `PreviewUseCase` 渲染，并用 ANSI 正则剥离生成 `PlainLines`）。
  - 新建 `internal/adapter/inbound/cli/config_lifecycle_cmd.go` 实现参数解析（`flag.Visit` 判定 `--expected-sha256`、严格 JSON patch 解析拒绝未知字段/`null`/非精确浮点、重复/混用标志检测）及 JSON/文本输出；在 `cli/root.go` 挂载 `inspect`/`apply`/`themes`/`preview`、为 `undo`/`reset` 增加 `--json`/`--cwd` 支持、并更新非 TTY 提示文本指向 `init --detect/--apply` 与 `config inspect/apply`（保持退出码 `2`）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/app ./internal/adapter/inbound/cli -run "TestApplyPatch|TestCLIConfig|TestCLINonTTYSetupConfigPreserved|TestCLISetupConfig|TestConfigService" && go vet ./...`
  预期：全部新增与既有 `tui_cli_test.go` / `config_service_test.go` 均通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T02): add atomic JSONC patch store and headless config inspect/apply/themes/preview"`

红转绿记录：[执行时填写]

---

### 任务 3：单源受管 Skill 三态同步、语义化 `wire-state` 读写、`wire`/`unwire`/`UnwireForUninstall` 与 `doctor --fix` 联动

**交付与验证**：落地单源内嵌 `skills/agent-hud/SKILL.md` 对 Claude/Agy/Codex 用户 `skills/` 目录的保守三态同步与保护（锁定 7 值 `SkillStatus` 枚举、`--no-skill` 持久化 `skillOptOut=true`、目录只读非致命 `error` 降级）、`wire-state/<host>.json` 读改合并与语义化 `WireStateDrift` 判定；保持 `HostSettingsStore.Unwire` 主槽位第三方返 `ErrForeignStatusLine` 契约并修复 Agy 双文件回滚与缺文件残留清理；实现 `UninstallHostStore.UnwireForUninstall`（第三方接管主槽位时保留第三方槽位及 Codex `tui_extensions_statusline`，精准剥离自有 Hooks/MCP/受管 Skill）；在 `DoctorService` 与 `RepairService` 联动独立 `host.<h>.skill` 幂等修复与后置验证。对应 ADDED Requirement「受管用户 Skill 单源三态同步与保护」（2 个 Scenario）及 MODIFIED Requirements「既有单宿主绑定」「环境诊断与安全自愈」「既有单宿主解绑」（3 个 Scenario）。

**文件**：
- 创建：`internal/adapter/outbound/storage/settings/skills_settings.go`、`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`
- 修改：`internal/adapter/outbound/storage/settings/wire_state.go`、`internal/adapter/outbound/storage/settings/json_settings.go`、`internal/adapter/outbound/storage/settings/hooks_settings.go`、`internal/adapter/outbound/storage/settings/codex_settings.go`、`internal/adapter/outbound/storage/settings/pi_settings.go`、`internal/app/doctor_service.go`、`internal/app/repair_service.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/adapter/outbound/storage/settings/ownership_and_hooks_test.go`、`internal/adapter/outbound/storage/settings/codex_settings_test.go`、`internal/app/repair_service_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`

**接口**：
- 消费：T01 的 `port.{UninstallHostStore,WireStateInfo,HostUninstallResult,SkillSyncResult,WireOptions.SkipSkill,WireResult,HostWireStatus,HostCheck}`
- 产出：
  - `settings.WireStateRecord` 增量字段：`SkillPath string`, `SkillManaged bool`, `SkillSHA256 string`, `SkillOptOut bool`
  - `settings.JSONSettingsStore` 实现 `port.UninstallHostStore`：
    - `InspectWireState(host string) (port.WireStateInfo, error)`
    - `UnwireForUninstall(host string) (port.HostUninstallResult, error)`
    - `EnsureManagedSkillOnly(host string) (port.SkillSyncResult, error)`
  - `settings.JSONSettingsStore.WireWithOptions` 支持 `opts.SkipSkill` 与非致命 Skill 同步，返回 `WireResult.{SkillPath,SkillStatus,SkillError}`
  - `settings.JSONSettingsStore.Inspect` 填充 `HostWireStatus.{SkillPath,SkillStatus,WireStatePresent,WireStateDrift}`（语义漂移口径）
  - `app.RepairService` 新增独立 action ID `host.<h>.skill`（仅 `owned && wired && (missing || outdated_managed)`，跳过 `foreign_preserved`/`skipped_opt_out`，后检校验 `SkillStatus == "installed_managed"`）
  - CLI：`agent-hud wire --host <h> [--package-dir <path>] [--replace] [--no-skill]`

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`：
    - `TestManagedSkillProtectsSymlinkAndUnregisteredSameContentFile`：Scenario「用户自定义、未登记同内容文件或符号链接 Skill 均受保护」（Claude symlink + Codex 未登记同内容普通文件 → `WireWithOptions` 均成功且 `SkillStatus=="foreign_preserved"`、`EnsureManagedSkillOnly` 跳过、`UnwireForUninstall` 均原样保留）。
    - `TestManagedSkillOptOutUpgradeAndCleanDirRemoval`：Scenario「--no-skill 持久化跳过且托管 Skill 支持升级更新与干净卸载」（Claude `SkipSkill: true` 记 `skillOptOut=true`、`Inspect` 报 `skipped_opt_out`；Codex 旧版受管 Skill 经 `Inspect` 报 `outdated_managed`、`EnsureManagedSkillOnly` 更新至新版并刷新指纹、`UnwireForUninstall` 删除 `SKILL.md` 及空 `skills/agent-hud` 目录）。
    - `TestWireReadOnlySkillDirKeepsPrimaryWireAndReportsError`：Scenario「wire 遇受管 Skill 目录只读时保留主绑定并报告 skillStatus="error"」（POSIX 非 root 下 `${CLAUDE_CONFIG_DIR}/skills` 设为 `0500`，验证 `statusLine` 与 Hooks 正常写入、`WireResult.SkillStatus=="error"`、`wire-state.skillManaged==false`）。
    - `TestAgyUnwireDualFileFailureRollsBackSettingsWithoutSwallowingError`：Scenario「Agy unwire 双文件失败时原子回滚 settings.json 且不吞错」（只读 `hooks.json` 目录 → `Unwire("agy")` 返回 error、`settings.json` 恢复调用前内容、`wire-state/agy.json` 仍存在）。
    - `TestUnwireForUninstallPreservesForeignPrimarySlotsAndStripsOwnedArtifacts`：Scenario 底层验证（Agy `statusLine` 第三方但 `hooks.json` 含自有 `"agent-hud"` + `"orca-status"`；Codex `status_line_provider` 第三方 + `tui_extensions_statusline=true` 但 `[mcp_servers.agent-hud]` 自有；以及主配置文件缺失时的残留清理）——验证第三方 `statusLine`/`orca-status`/`status_line_provider`/`tui_extensions_statusline` 100% 保留，自有 Hooks/MCP/受管 Skill/`wire-state` 全部精准剥离且返回 `Status=="partial_foreign_preserved"`。
    - `TestDoctorSemanticWireStateDriftAndIndependentSkillRepair`（或置于 `internal/app/repair_service_test.go` 新用例）：Scenario「doctor 只读报告稳定路径/PATH 与语义漂移，doctor --fix 独立修复缺失受管 Skill 且与既有 Hooks 修复互不干扰」（Claude 仅修改无关配置字段 `wireStateDrift==false`；Agy 缺 Hooks 且缺 Skill 首次 `doctor --fix` 同时产生 `host.agy.hooks=="fixed"` 与 `host.agy.skill=="fixed"` 且合并保留 `wire-state` 双字段；Codex 未绑定保持 `skipped`；二次运行全项 `skipped`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings ./internal/app -run "TestManagedSkill|TestWireReadOnlySkillDir|TestAgyUnwireDualFileFailure|TestUnwireForUninstallPreservesForeign|TestDoctorSemanticWireStateDrift"`
  预期：编译/断言失败（`skills_settings.go`、`UnwireForUninstall`、`EnsureManagedSkillOnly` 与 `host.<h>.skill` 修复动作尚未实现）。

- [ ] **步骤 3：最小实现**
  - 在 `wire_state.go` 扩展 `WireStateRecord` 4 个 Skill 字段，实现 `readWireState`、`mergeWireState` 与语义漂移判定 `hasSemanticWireStateDrift`。
  - 新建 `skills_settings.go` 实现宿主机用户 Skill 路径解析（`CLAUDE_CONFIG_DIR`、`ANTIGRAVITY_SKILLS_DIR`/`AGY_SKILLS_DIR`、`CODEX_HOME`）、保守三态分类 `classifyManagedSkill`（`Lstat` 拒绝 symlink、要求 `wire-state` `skillManaged && skillPath && skillSha256` 匹配）、`syncManagedSkill`、`removeManagedSkillIfOwned` 与 `EnsureManagedSkillOnly`。
  - 更新 `json_settings.go`、`hooks_settings.go`、`codex_settings.go`、`pi_settings.go`：接入 `SkipSkill`/Skill 同步、`EnsureHooksOnly` 改用 `mergeWireState`、`Inspect` 填充 4 增量字段、修复 `Unwire` 缺失主文件清理与 Agy `unwireAgyHooks` 失败回滚、实现四宿主 `UnwireForUninstall`。
  - 更新 `app/doctor_service.go`（透传 4 新字段）、`app/repair_service.go`（增加独立 `host.<h>.skill` 动作与 `verifyPostConditions` 后检）及 `cli/root.go`（`wire --no-skill`）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings ./internal/app ./internal/adapter/inbound/cli -run "TestManagedSkill|TestWireReadOnlySkillDir|TestAgyUnwireDualFileFailure|TestUnwireForUninstallPreservesForeign|TestDoctorSemanticWireStateDrift|TestCodex|TestOwnership|TestRepairService|TestCLIDoctorFix" && go vet ./...`
  预期：全部新增与既有测试（含 `ownership_and_hooks_test.go`、`codex_settings_test.go`、`repair_service_test.go`、`doctor_fix_cli_test.go`）100% 通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T03): add managed Skill three-state sync, semantic wire-state drift, UnwireForUninstall, and doctor skill repair"`

红转绿记录：[执行时填写]

---

### 任务 4：无头初始化服务与 CLI（`agent-hud init --detect/--apply`）

**交付与验证**：落地 `app.InitService` 与 `agent-hud init --detect/--apply [--json]`，打通无 TTY 下的完整初始化闭环（只读宿主/配置/二进制/`PATH` 探测、显式目标第三方冲突零写入退出码 `3`、默认 `--hosts detected` 仅选推荐宿主跳过第三方、原子安装稳定二进制、`--no-install-binary` 路径回退、全局配置按需创建/合并与只读后置校验）。对应 ADDED Requirement「无头初始化探测与分步幂等应用（`agent-hud init`）」（全部 6 个 Scenario）。

**文件**：
- 创建：`internal/app/init_service.go`、`internal/adapter/inbound/cli/init_cmd.go`、`internal/adapter/inbound/cli/init_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `init` 子命令与 `Deps.Init` 装配）
- 测试：`internal/adapter/inbound/cli/init_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T01 的 `port.{InitUseCase,BinaryInspector,BinaryInstaller}`、`cli.{hasJSONFlag,writeJSONError}`；T02 的 `port.{ConfigLifecycleUseCase,ConfigStore}`；T03 的 `port.HostSettingsStore`（含 `SkipSkill` 与 `SkillStatus`）与 `port.DoctorUseCase`
- 产出：
  - `app.NewInitService(version string, binInstaller port.BinaryInstaller, cfgStore port.ConfigStore, cfgSvc port.ConfigUseCase, settingsStore port.HostSettingsStore, doctorSvc port.DoctorUseCase) *InitService`（实现 `port.InitUseCase`）
  - CLI `agent-hud init --detect|--apply [flags] [--json]`（双入口 `cli.Run` 与 `Runner.Run` 一致）

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/cli/init_cli_test.go`（1:1 映射 Spec 全部 6 个 Scenario）：
    - `TestCLIInitDetectReadOnlyBinaryAndPathGuidance`：Scenario 1（仅存在 Claude/Codex 目录，稳定二进制缺失不在 `PATH`，全局配置不存在 → 退出 `0`、`binary.stableExists=false`、`inPath=false`、`stableDirInPath=false`、`pathGuidance != ""`、Claude/Codex `recommendedSelect=true`、6 主题清单，磁盘零创建）。
    - `TestCLIInitApplyExplicitForeignConflictZeroWriteExit3`：Scenario 2（Claude 第三方、Agy 未接线，`--hosts claude,agy --theme nord --json` 无 `--replace-hosts` → 退出 `3`、`errorCode="foreign_conflict"`、`conflictHosts=["claude"]`，三处配置零改动）。
    - `TestCLIInitApplyDefaultDetectedSkipsForeign`：Scenario 3（Claude 第三方、Agy 推荐，省略 `--hosts` 运行 `--apply --theme tokyo-night --json` → 退出 `0`，仅绑定 Agy，Claude `skipped_foreign` 原样保留，全局配置写 `theme.name="tokyo-night"`）。
    - `TestCLIInitApplyInstallsBinaryMergesConfigAndSyncsManagedSkill`：Scenario 4（通过 `AGENT_HUD_TEST_SELF_BINARY` 指向临时独立可执行文件，执行 `--apply --hosts claude,codex --theme tokyo-night --path-style fish --json` → 退出 `0`，`<DataDir>/bin/agent-hud` SHA-256 一致、全局配置含 `$schema`+注释保留、Claude/Codex 均绑定且生成受管 `SKILL.md` 与 `wire-state`、`postCheck.ok=true`、`~/.zshrc` 零修改）。
    - `TestCLIInitApplyNoInstallBinaryFallsBackToCurrentExecutable`：Scenario 5（稳定路径缺失 + `AGENT_HUD_TEST_SELF_BINARY=/tmp/.../custom/agent-hud` + `--no-install-binary` → 退出 `0`、稳定路径未创建、`binary.action="skipped"`、Claude `settings.json` 绑定路径为 `custom/agent-hud` 且 `wiredBinaryPath` 匹配）。
    - `TestCLIInitInvalidFlagCombinationsJSONErrorExit2`：Scenario 6（缺 `--detect`/`--apply`、同时传 `--detect --apply`、`--replace-hosts` 含非目标宿主、或传损坏配置 / 非法 `--theme` → 退出 `2`、stdout 单行 JSON `{"ok":false,"errorCode":"invalid_args"|"validation_error"|"corrupt_config",...}`、stderr 为空；另覆盖显式 `--expected-sha256` 冲突退出 `1`、`config_conflict`）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestCLIInit"`
  预期：失败（`unknown command: init`，退出码 `2`）。

- [ ] **步骤 3：最小实现**
  - 新建 `internal/app/init_service.go` 实现 `InitService`：
    - `Detect` 只读聚合 `BinaryInspector`、`ConfigStore`、`DoctorUseCase` 与内置主题/预设/语言/路径枚举。
    - `Apply` 前置全量校验（目标宿主解析、`--replace-hosts` 校验、配置字段校验、乐观锁 SHA-256 与损坏配置检查、显式目标第三方宿主冲突预检零写入退 `3`）；通过后依次执行 `InstallToStable`（或 `--no-install-binary` 路径选择）、按需创建/合并全局 `config.jsonc`（已存在且无配置参数时保持 `unchanged`）、逐宿主调用 `settingsStore.WireWithOptions(h, wiredBinPath, opts)`、最后调用只读 `DoctorUseCase.Diagnose` 填充 `postCheck`。
  - 新建 `internal/adapter/inbound/cli/init_cmd.go` 解析全部标志（用 `flag.Visit` 识别 `--expected-sha256` 及显式配置标志）并格式化 JSON/文本输出；在 `cli/root.go` 注册 `init` 子命令并装配 `InitService`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal -run "TestCLIInit|TestASTArchitectureBoundaries" && go vet ./...`
  预期：6 组 Scenario 测试与架构边界测试全部通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T04): implement InitService and headless agent-hud init --detect/--apply"`

红转绿记录：[执行时填写]

---

### 任务 5：无条件安全伴生 Daemon 关停与受管卸载文件清理器/日志存储

**交付与验证**：在 `internal/adapter/inbound/daemon/shutdown.go` 落地无版本门控的 `Controller.Shutdown(ctx)`（支持关停同版本及 `"dev"` 构建伴生 Daemon、清理死 socket、严守四重 OS peer-cred 校验绝不误杀非 daemon 进程），并在 `internal/adapter/outbound/storage/paths/uninstall_cleaner.go` 落地 `UninstallCleaner`（持久化 `0600` 卸载日志与严格受管白名单清理 `cache`/`pi_package`/`config`/`data_residuals`/`binary`，绝不越界删除外部二进制、自定义 `locales/` 或工作区 `.agent-hud.jsonc`，支持可注入 `removeFn` 模拟 Windows 运行中 `.exe` 锁占用返回 `manual_required`）。对应 ADDED Requirement「无条件安全伴生 Daemon 关停」（2 个 Scenario）及卸载存储边界。

**文件**：
- 创建：`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`
- 修改：`internal/adapter/inbound/daemon/shutdown.go`
- 测试：`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/inbound/daemon/shutdown_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`

**接口**：
- 消费：T01 的 `port.{DaemonShutdownController,DaemonShutdownResult,UninstallFileCleaner,UninstallJournal,PurgeTargetInventory,PurgeOptions,PurgeStepResult}`
- 产出：
  - `daemon.Controller.Shutdown(ctx context.Context) (port.DaemonShutdownResult, error)`（及导出包函数 `daemon.Shutdown(ctx context.Context, socketPath, cacheDir string) (port.DaemonShutdownResult, error)`）
  - `paths.NewUninstallCleaner(env map[string]string, opts ...UninstallCleanerOption) *UninstallCleaner`（实现 `port.UninstallFileCleaner`，支持 `WithRemoveFileFn` 供确定性模拟 Windows 文件占用错误）

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/daemon/unconditional_shutdown_test.go`：
    - `TestUnconditionalShutdownStopsSameVersionAndDevDaemonGracefully`：Scenario 1（分别启动与当前版本相同以及 `Version: "dev"` 的真实 `daemon.Server` + 挂接模拟账本 flusher，调用 `Controller.Shutdown(ctx)`，验证返回 `Action=="shutdown"`、`Method=="ipc_shutdown"`、flusher 被调用、进程退出且 socket 被移除）。
    - `TestUnconditionalShutdownCleansStaleSocketAndRefusesNonDaemonProcess`：Scenario 2（场景 A：残留死 socket 文件 → 删除并返回 `Action=="removed_stale_socket"`；场景 B：在 Unix socket 上监听的伪装进程回异常协议或 legacy v1 响应但未通过 OS peer-cred / `argv[1]=="daemon"` 校验 → 零终止信号、监听协程保持存活且返回 `Action=="failed"`）。
  - `internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`：
    - `TestUninstallCleanerJournalRoundTripAndTargetWhitelist`：验证 `SaveJournal`/`LoadJournal`/`RemoveJournal` `0600` 原子持久化；验证 `PurgeTarget` 清理 `cache`、`pi_package`（含 `.prev`/`.stage-*`/`.lock`）、`config`（仅清 `config*.jsonc`/`config.jsonc.lock` 并保留用户自定义 `locales/custom.json`）、`data_residuals`（保留存在保护标记的 `backups/`）与 `binary`（仅删 `<DataDir>/bin/agent-hud[.exe]`，拒删指向目录外的 symlink 或外部 `PATH` 二进制）；验证 `InspectPurgeTargets(cwd)` 准确发现工作区 `.agent-hud.jsonc` 但永不删除。
    - `TestUninstallCleanerLockedBinaryReturnsManualRequired`：注入返回权限/占用错误的 `removeFn` 模拟 Windows 运行中自删，验证 `PurgeTarget("binary", ...)` 返回 `Status=="manual_required"` 与精确删除命令。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/paths -run "TestUnconditionalShutdown|TestUninstallCleaner"`
  预期：编译/断言失败（`Controller.Shutdown` 与 `paths.UninstallCleaner` 尚未实现）。

- [ ] **步骤 3：最小实现**
  - 重构 `internal/adapter/inbound/daemon/shutdown.go` 提取共享核心 `shutdownDaemon(ctx, socketPath, cacheDir, expectedVersion string, requireOutdated bool)`：`ShutdownIfOutdated` 传 `requireOutdated=true`（零行为变化），新增 `Shutdown` 与 `Controller.Shutdown` 传 `requireOutdated=false`（跳过 semver 拦截但完整保留 `daemon-upgrade.lock`、IPC `shutdown` 协商与四重 OS peer-cred 传统回退校验）。
  - 新建 `internal/adapter/outbound/storage/paths/uninstall_cleaner.go` 实现 `UninstallCleaner`（严格校验目标路径归属受管 `CacheDir`/`ConfigDir`/`DataDir` 且通过 `Lstat` 拒绝 symlink 越界，脱敏路径使用 `layout.RedactPathSensitive`）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/paths -run "TestUnconditionalShutdown|TestShutdown|TestUninstallCleaner" && go vet ./...`
  预期：全部新增与既有 daemon shutdown 测试通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T05): add unconditional peer-verified daemon shutdown and managed uninstall cleaner"`

红转绿记录：[执行时填写]

---

### 任务 6：两阶段日志化可恢复安全卸载服务与 CLI（`agent-hud uninstall --plan/--apply`）

**交付与验证**：落地 `app.UninstallService` 与 `agent-hud uninstall --plan/--apply [--json]`，串通四宿主 `UnwireForUninstall`、无条件 `DaemonShutdownController.Shutdown`、跨宿主依赖预检、`--confirm-purge` 强制门禁、4 态 `--resume` 卸载日志状态机、Phase A 尽力执行与 Phase B 严格阻断、按序 `cache → pi_package → config → data_residuals(仅 --purge all) → binary` 清理与 `manualFollowups` 提示。对应 ADDED Requirement「两阶段日志化可恢复安全卸载（`agent-hud uninstall --plan/--apply`）」（全部 4 个 Scenario）。

**文件**：
- 创建：`internal/app/uninstall_service.go`、`internal/adapter/inbound/cli/uninstall_cmd.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `uninstall` 子命令与 `Deps.Uninstall` 装配）
- 测试：`internal/adapter/inbound/cli/uninstall_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T01 的 `port.{UninstallUseCase,UninstallRequest,UninstallPlan,UninstallReport}`、`cli.{hasJSONFlag,writeJSONError}`；T03 的 `port.UninstallHostStore`；T05 的 `port.{DaemonShutdownController,UninstallFileCleaner}`
- 产出：
  - `app.NewUninstallService(hostStore port.UninstallHostStore, daemonCtrl port.DaemonShutdownController, cleaner port.UninstallFileCleaner, binInspector port.BinaryInspector) *UninstallService`（实现 `port.UninstallUseCase`）
  - CLI `agent-hud uninstall --plan|--apply [--hosts all|<h1,h2>] [--purge-cache] [--purge-config] [--purge-pi-package] [--purge-binary] [--purge all] [--confirm-purge] [--resume] [--cwd <dir>] [--json]`

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/cli/uninstall_cli_test.go`（1:1 映射 Spec 全部 4 个 Scenario + 关键边缘）：
    - `TestCLIUninstallPlanReadOnlyDetectsForeignWorkspaceAndExternalBinary`：Scenario 1（Claude 已接线、Codex 主槽位第三方但 MCP 自有、`cwd` 存在 `.agent-hud.jsonc` → `uninstall --plan --purge all --cwd <cwd> --json` 退 `0`、`requiresConfirmPurge=true`、Codex 步骤说明保留第三方主槽位并移除自有 MCP、`manualFollowups` 含工作区 `.agent-hud.jsonc`，磁盘零写入且无 `uninstall-journal.json`）。
    - `TestCLIUninstallApplyBlocksMissingConfirmPurgeAndActiveHostDependencies`：Scenario 2（(1) `--apply --purge-cache --json` 无 `--confirm-purge` → 退 `2`、`purge_confirmation_required`；(2) Claude+Agy 均接线时 `--apply --hosts claude --purge-binary --confirm-purge --json` → 退 `2`、`active_hosts_depend_on_target`；(3) Pi 绑定托管 `pi-package` 时 `--apply --hosts claude --purge-pi-package --confirm-purge --json` → 退 `2`、`active_hosts_depend_on_target`；(4) 无 `--plan`/`--apply`、同时传两者或 `--purge bad` → 退 `2`、`invalid_args`；全部零写盘）。
    - `TestCLIUninstallApplyPreservesForeignPrimarySlotsAndCleansOwnedArtifacts`：Scenario 3（Agy 第三方 `statusLine` + `"orca-status"` + 自有 `"agent-hud"` Hook；Codex 第三方 `status_line_provider` + `tui_extensions_statusline=true` + 自有 `[mcp_servers.agent-hud]` → `--apply --hosts agy,codex --json` 退 `0`，两宿主均为 `partial_foreign_preserved`，第三方项与 `tui_extensions_statusline=true` 100% 保留，自有 Hook/MCP/受管 Skill/`wire-state` 全部清除）。
    - `TestCLIUninstallApplyPhaseAFailureBlocksPhaseBAndResumesCleanly`：Scenario 4（Claude 目录只读 + Agy 已接线 + 存在缓存/配置/`pi-package`/托管二进制 + 外部二进制：(1) `--apply --purge all --confirm-purge --json` → 退 `1`、`partial_failure`、Agy `done`、Claude `failed`、Phase B 全 `blocked_by_prior_failure`、日志与备份保留；(2) 无日志时传 `--resume`（另测）退 `2` `no_uninstall_journal`；(3) 存在未完成日志不传 `--resume` 重跑 `--apply` → 退 `2` `unfinished_uninstall_journal`；(4) 传 `--resume` 但显式传冲突 `--hosts claude` → 退 `2` `resume_plan_mismatch`；(5) 恢复 Claude 可写后 `--apply --resume --confirm-purge --json` → 退 `0`，自动继承日志计划，Agy `skipped`，Claude `done`，Phase B 按序清完 `cache`/`pi_package`/`config`/`data_residuals`/`binary` 且外部二进制完好，`uninstall-journal.json` 已清理）。
    - `TestCLIUninstallApplyLockedBinaryReturnsExit0WithManualFollowup`：通过注入模拟锁定二进制清理器，验证 `purge.binary` 返回 `manual_required` 时整条命令退出码 `0`、`manualActionRequired=true`、`manualFollowups` 包含删除指令且前序解绑与日志清理不回滚。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestCLIUninstall"`
  预期：失败（`unknown command: uninstall`，退出码 `2`）。

- [ ] **步骤 3：最小实现**
  - 新建 `internal/app/uninstall_service.go` 实现 `UninstallService`（完整编排只读 `Plan`、跨宿主依赖检查、4 态 `--resume` 日志校验与请求继承、Phase A 尽力执行与逐步写日志、Phase B 失败门控与严格 5 步顺序、以及完成后移除日志）。
  - 新建 `internal/adapter/inbound/cli/uninstall_cmd.go` 实现标志解析（含 `flag.Visit` 区分 `--resume` 下显式覆写与省略继承、严格校验 `--purge` 仅接受 `"all"`）及 JSON/文本输出；在 `cli/root.go` 注册 `uninstall` 并注入 `UninstallService`（复用 `daemonCtrl`、`settingsStore`、`paths.NewUninstallCleaner`、`binaryMgr`）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal -run "TestCLIUninstall|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部卸载测试与架构测试通过，`go vet` 零告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T06): implement two-phase journaled UninstallService and agent-hud uninstall CLI"`

红转绿记录：[执行时填写]

---

### 任务 7：Pi 扩展原生 `ctx.ui` 生命周期命令（`adapters/pi/commands.ts`）与根包嵌入同步

**交付与验证**：新建零外部依赖模块 `adapters/pi/commands.ts` 实现 `/agent-hud` 参数补全、无参交互总菜单及 `init`/`config`（5 大高频分组 + 预览 + 乐观锁保存 + 刷新 HUD）/`doctor`（诊断 + 可选修复）/`sync`/`uninstall`（计划展示 → Phase A 确认 → 分项清理选择 → 独立二次确认 → 先切 `off` 断连 Daemon → 执行卸载）原生 `ctx.ui` 对话框工作流；保留既有 6 个表面控制子命令（`footer|below|above|off|status|reload`）与非 UI/缺二进制优雅降级；同步更新 `pi_embed.go` 与 `pi_embed_arch_test.go`。对应 ADDED Requirement「Pi 扩展原生 `ctx.ui` 生命周期命令与安全卸载断连」（全部 3 个 Scenario）。

**文件**：
- 创建：`adapters/pi/commands.ts`、`adapters/pi/__tests__/lifecycle_commands.test.ts`
- 修改：`adapters/pi/extension.ts`、`pi_embed.go`、`pi_embed_arch_test.go`
- 测试：`adapters/pi/__tests__/lifecycle_commands.test.ts`、`adapters/pi/__tests__/extension_ui.test.ts`、`pi_embed_arch_test.go`

**接口**：
- 消费：T02（`config inspect/apply/themes/preview/undo/reset --json`）、T04（`init --detect/--apply --json`）、T06（`uninstall --plan/--apply --json`）与既有 `doctor [--fix] --json`、`sync --json`
- 产出：
  - `adapters/pi/extension.ts` 扩展 `ExtensionDeps.execCli?: (binaryPath: string, args: string[], opts?: { cwd?: string; env?: NodeJS.ProcessEnv; timeoutMs?: number }) => Promise<{ code: number; stdout: string; stderr: string }>`
  - `adapters/pi/commands.ts`：`AGENT_HUD_SUBCOMMANDS`（11 子命令补全项）、`defaultExecCli`（`node:child_process.execFile`，无 shell 注入）、`createLifecycleCommandHandler(hooks)`
  - `pi_embed.go` 新增逐文件内嵌 `adapters/pi/commands.ts`（`pi_embed_arch_test.go` 同步纳入 `requiredFiles`）

- [ ] **步骤 1：写失败测试**
  - `adapters/pi/__tests__/lifecycle_commands.test.ts`：
    - `Pi /agent-hud config applies settings via 5-category ctx.ui menu, refreshes HUD, and cancels cleanly without writes`：Scenario 1（脚本化 mock `ctx.ui.{select,confirm,input,notify}` 与 mock `execCli`：依次选分组「Preset & Theme」→ `tokyo-night` →「Apply」，断言按序调用 `config inspect --json`、`config themes --json`、`config apply --expected-sha256 <sha> --set theme.name=tokyo-night --json` 并触发 HUD 重绘；另测预览与任意对话返回 `undefined`/`false` 时零调用 `config apply`）。
    - `Pi /agent-hud uninstall disconnects daemon (off) before applying after secondary confirmation`：Scenario 2（验证顺序：`uninstall --plan --json` → Phase A `confirm` → 选择清理缓存 → 独立二次 `confirm` → **先调 `off`（`disconnectClient()` + 卸载 footer/widget）** → 再调 `uninstall --apply --purge-cache --confirm-purge --json` 并通知结果与 `manualFollowups`；若二次 `confirm` 返回 `false`，不传 `--purge-cache --confirm-purge`）。
    - `Pi /agent-hud degrades gracefully without hasUI or missing binary while preserving legacy subcommands`：Scenario 3（`mode="print"` / `hasUI=false` 与 `resolveBinary -> null` 下执行 `/agent-hud`、`/agent-hud doctor`、`/agent-hud init` 零异常、不调用 `ctx.ui.select`、发出可读通知；同时验证 `getArgumentCompletions` 含全部 11 子命令、`init`/`doctor --fix`/`sync` 正常交互路径及既有 `footer|below|above|off|status|reload` 零变化）。
    - `Pi lifecycle commands E2E against real compiled agent-hud binary`：在临时隔离 `HOME`/`XDG_*` 目录用 `go build` 编译真实 `agent-hud` 二进制，经 `defaultExecCli` 真实驱动 `/agent-hud init` → `/agent-hud config` → `/agent-hud doctor` → `/agent-hud uninstall` 闭环断言真实磁盘效果。
  - `pi_embed_arch_test.go`：向 `requiredFiles` 追加 `"adapters/pi/commands.ts"`，确认未更新 `pi_embed.go` 时先红。

- [ ] **步骤 2：确认有效红**
  运行：`node --test adapters/pi/__tests__/lifecycle_commands.test.ts && go test -race -count=1 . -run TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets`
  预期：TS 测试因缺失 `adapters/pi/commands.ts` 与新命令分支失败；Go 根包门禁因 `PiPackageFS` 缺 `adapters/pi/commands.ts` 失败。

- [ ] **步骤 3：最小实现**
  - 新建 `adapters/pi/commands.ts`：实现 11 子命令 `getArgumentCompletions`、无参菜单路由、`init` / `config`（5 大高频分组 + 作用域/Undo/Reset + 预览 + `config_conflict` 自动重试）/ `doctor`（诊断 + 可选修复 + daemon 回收后重载）/ `sync`（支持 `quota|pricing|force`）/ `uninstall`（Phase A 确认 → 分项清理 → 独立二次确认 → `prepareUninstallDisconnect()` → `uninstall --apply`）完整原生 `ctx.ui` 交互与 JSON 解析兜底。
  - 更新 `adapters/pi/extension.ts`：添加 `ExtensionDeps.execCli`，在 `pi.registerCommand("agent-hud", ...)` 挂载 `getArgumentCompletions` 与组合命令分发器（保留全部既有 6 子命令与 22 事件不变量，向 `commands.ts` 传入 `reload`/`refreshHud`/`prepareUninstallDisconnect` 回调）。
  - 更新 `pi_embed.go` `//go:embed` 追加 `adapters/pi/commands.ts`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`node --test adapters/pi/__tests__/lifecycle_commands.test.ts adapters/pi/__tests__/extension_ui.test.ts && go test -race -count=1 . -run TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets && go vet ./...`
  预期：新增与既有 Pi 测试、根包内嵌门禁与 `go vet` 全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T07): add Pi native ctx.ui lifecycle commands and sync root embedded package"`

红转绿记录：[执行时填写]

---

### 任务 8：统一结构化 `skills/agent-hud/SKILL.md`、四端插件清单同步与全量门禁收口

**交付与验证**：重写单源 `skills/agent-hud/SKILL.md` 为四端统一 `/agent-hud <init|config|doctor|uninstall|sync>` 结构化原生多选问答与无头 `--json` 引擎手册（含 5 大高频配置分组、第三方冲突确认协议、两步卸载二次确认协议、独立终端 TUI Config Studio 入口及二进制/`PATH` 指引，严守既有测试锚点与违禁旧文案红线）；同步更新 `.claude-plugin/{plugin,marketplace}.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json` 元信息与推荐提示词；同步五语词典（如有新增键）并通过全部架构、内嵌、清单与官方插件校验器。对应 ADDED Requirement「统一结构化 Agent Skill 与四端插件清单同步」（1 个 Scenario）。

**文件**：
- 修改：`skills/agent-hud/SKILL.md`、`.claude-plugin/plugin.json`、`.claude-plugin/marketplace.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`、`internal/adapter/inbound/cli/codex_manifest_test.go`（增量断言 v2 Skill/清单入口）
- 测试：`pi_embed_arch_test.go`、`internal/adapter/inbound/cli/codex_manifest_test.go`、`adapters/pi/__tests__/state_and_manifest.test.ts`、`internal/adapter/outbound/i18n/translator_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T02/T04/T06 全部 CLI 无头 `--json` 命令签名、T07 Pi `/agent-hud` 11 子命令契约
- 产出：
  - 单源 `skills/agent-hud/SKILL.md`（同步被 `pi_embed.go` 内嵌至二进制与 Pi 包，被 Claude/Agy/Codex 插件与受管 Skill 同步共享）
  - 更新后的四端插件清单（全部通过 `claude plugin validate .`、`claude plugin validate .claude-plugin/marketplace.json`、`agy plugin validate . --strict`、`codex_manifest_test.go`、`state_and_manifest.test.ts`）

- [ ] **步骤 1：写失败测试**
  - 在 `internal/adapter/inbound/cli/codex_manifest_test.go` 新增 `TestUnifiedSkillAndPluginManifestsV2LifecycleParity`：
    - 断言 `skills/agent-hud/SKILL.md` 包含统一无头子命令契约（`init --detect --json`、`init --apply`、`config inspect --json`、`config apply`、`config themes --json`、`config preview`、`doctor --fix --json`、`sync --json`、`uninstall --plan --json`、`uninstall --apply`、`--confirm-purge`、`--replace-hosts`），继续保留既有必需锚点（`--host codex`、`/statusline`、`agent-hud mcp`），且严禁包含 `pi install npm:agent-hud` 与 `scripts/ensure-binary.sh`；
    - 断言 `.antigravity-plugin/plugin.json` `suggestedPrompts` 与 `.codex-plugin/plugin.json` `defaultPrompt` 指向 v2 `/agent-hud init` / `/agent-hud config` / `/agent-hud doctor`（不含过时 `/agent-hud setup`）；
    - 断言 `.claude-plugin/plugin.json` 与 `.claude-plugin/marketplace.json` 合法 JSON 且覆盖四端（Claude Code / Antigravity / Pi / Codex）。

- [ ] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run TestUnifiedSkillAndPluginManifestsV2LifecycleParity`
  预期：断言失败（旧 `SKILL.md` 缺少 `init --detect --json`/`uninstall --plan --json` 等 v2 无头引擎指令，且 `.antigravity-plugin/plugin.json` 仍含 `/agent-hud setup`）。

- [ ] **步骤 3：最小实现**
  - 重写 `skills/agent-hud/SKILL.md`：按 `/agent-hud [init|config|doctor|uninstall|sync]` 编写清晰路由、宿主原生多选问答流程、无头 `--json` 命令对照表、5 大高频配置分组、第三方冲突与卸载二次确认护栏、独立终端 `agent-hud config` TUI 与 `PATH` 指引、Pi 11 子命令与 Codex `/statusline` + `agent-hud mcp` 指南。
  - 更新 `.claude-plugin/plugin.json`、`.claude-plugin/marketplace.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json` 描述与 v2 推荐提示词（版本号保持与其他清单同步，不破坏 `bump-version.py --verify-sync`）。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 . ./internal ./internal/adapter/inbound/cli ./internal/adapter/outbound/i18n -run "TestRootPiEmbed|TestASTArchitectureBoundaries|TestUnifiedSkillAndPluginManifests|TestCodex|TestFiveLanguage|TestFiveLocale" && node --test adapters/pi/__tests__/state_and_manifest.test.ts && claude plugin validate . && claude plugin validate .claude-plugin/marketplace.json && agy plugin validate . --strict && go vet ./...`
  预期：全部 Go/TS 门禁测试、官方插件校验与 `go vet` 均通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T08): update unified SKILL.md and four-host plugin manifests for v2 lifecycle"`

红转绿记录：[执行时填写]

---

## 执行记录

[执行时填写：工作区与分支、偏差、任务外发现、Requirement 对账、交付方式]
