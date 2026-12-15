# agent-native-lifecycle-and-commands 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：交付 `agent-hud v2` 路线图子项目 `#4 agent-native-lifecycle-and-commands`，落地无头 `--json` 生命周期引擎（`init --detect/--apply`、`config inspect/apply/themes/preview`、`config undo/reset --json`、`doctor [--fix]`、`uninstall --plan/--apply`、`sync`）、四端统一 `/agent-hud <init|config|doctor|uninstall|sync>` 原生入口（含单源受管 Skill 锁序三态同步、Pi 首次动作/多项快照留存恢复、Codex 行内表原文备份、绑定 `--expected-run-id` 的未完成卸载 `--resume` 交互恢复与 Pi 原生 `ctx.ui` 交互）、按请求隔离收据的同实例端到端刷盘可验证无条件伴生 Daemon 关停，以及四锁无环 OS 内核互斥、目录句柄钉住、1:1 逐文件生产者白名单的两阶段可恢复卸载，同时保留独立终端 Bubble Tea v2 TUI 与清晰二进制/`PATH` 指引。

**Spec**：`.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`（归属路线图 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md` 子项目 `#4`，已按第三方 Codex `gpt-6.3-astra max fast` R1（26 项）、R2（21 项）、R3（20 项）、R4（17 项）及 R5（15 项）全部核验发现修订对齐；配套 [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)）

**非目标与全局约束**：
- **非目标**：不重设计 `#1`–`#3` 渲染排版、主题调色板、计费账本与配额仲裁逻辑；不移除或重写独立终端 Bubble Tea v2 TUI（`setup`/`config`/`inspect`/`-p`）；不自动修改用户 shell 启动脚本（`~/.zshrc`/`~/.bashrc`/`config.fish`/PowerShell Profile）或系统目录（`/usr/local/bin`/`~/.local/bin`）；不在 Claude 另建 `commands/*.md` 或复制多份 `SKILL.md`；不自动删除外部二进制、源码仓 `bin/agent-hud`、用户自定义配置/缓存副本、`locales/` 或跨仓库工作区 `.agent-hud.jsonc`；不引入外部 npm 运行依赖或 `postinstall` 脚本；完全忽略历史分支 `feature/hud-consistency`。
- **硬约束**：
  - `CGO_ENABLED=0` 六平台（`darwin/linux/windows` × `arm64/amd64`）纯静态单二进制（`make build-all` 作为发布前与收尾全量门禁）；
  - 严守 `internal/arch_test.go`（`internal/` 零 `func init()`；`internal/domain/...` 含 `_test.go` 禁导 `adapter`/`app`/`charm.land`/`os`/`os/exec`/`net`/`io/fs`/`syscall`；`internal/port` 禁导 `adapter`/`app`/`charm.land`；`internal/app` 非测试禁导 `adapter`/`charm.land`）与 `pi_embed_arch_test.go`（根包 `pi_embed.go` 仅声明嵌入变量与 `embed`/`io/fs`，所有内嵌 TS/SKILL 零遗留死提示）；
  - 保持既有 `port.HostSettingsStore`、`port.ConfigStore`、`port.ConfigUseCase`、`port.DaemonController`、`app.RunShutdownCoordinator` 接口签名向后兼容（所有新增能力经非破坏可选端口或新增函数暴露，并配编译期 `var _ port.X = (*Impl)(nil)` 断言）；
  - 既有契约零破坏：`setup`/交互 `config`/`config --wizard`/`config --project --wizard` 在非 TTY 下恒返回退出码 `2` 且零写盘；既有 `HostSettingsStore.Unwire` / `agent-hud unwire` 在主槽位为第三方时保持返回 `port.ErrForeignStatusLine`（退出码 `3`）；`doctor`/`doctor --fix`/`sync` 保留既有退出码与全部既有标志；MCP 保持 450ms 退出预算；日常 `SweepOrphans` 与 `FileCache.PruneOlderThan` 永久排除 `*.flock` 红线不变且四份内核 `lifecycle-*.flock` 永不 unlink；
  - TDD 门禁红线：涉及新增类型/方法/CLI 入口的任务（T01–T07）在步骤 1 先落最小可编译声明/桩实现（确保编译零错、无测试包导入环），使步骤 2 运行到真实目标断言失败（**有效红**）；T08 为既有资产契约测试直接对既有文件命中有效红；任务内步骤 4 仅跑精确筛选的目标测试与 `go vet`，全量回归与真实编译 E2E 统一留待收尾询问门授权后执行；
  - 展示脱敏与内部真实值隔离：内部安装/绑定/清理始终消费未脱敏真实值，最终序列化与通知边界统一经 `app.Redact*` 递归展示投影脱敏（涵盖 `DoctorReport`、`RepairReport` 含外层 `Actions[].Message`、`Init*`、`Config*`、`Uninstall*`、`SyncReport` 与错误信封；路径用 `layout.RedactPathSensitive`，普通自由文本用 `layout.RedactText`，格式敏感配置字段如 `theme.separator`/`barFilled`/`barEmpty`/自定义段标签与最终预览渲染采用保空白 SGR 感知 `layout.MaskSecretsPreserveWhitespace` 同时兜底外部 `locales/`），所有公开报告数组均无 `omitempty` 且空时序列化为 `[]`，所有布尔诊断字段无 `omitempty`；
  - 逐命令退出码矩阵（详见 Spec「关键决策」）：`init`（`0`/`1`/`2`/`3`）、`config inspect/apply/themes/preview/undo/reset`（`0`/`1`/`2`）、`doctor [--fix]`（`0`/`1`/`2`）、`sync`（`0`/`1`/`2`）、`uninstall`（`0`/`1`/`2`）；
  - 五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 键对齐；提交时保留既有未跟踪的 `#1`/`#2`/`#3` `acceptance/` 目录不动。

**架构与关键取舍**：
遵循六边形单向依赖与 [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)：先在 `T01` 冻结可直接编译的全部新增端口、完整显式 JSON tag 扁平 DTO（使用真实 `config.ColorPalette`、补齐 `ConfigMutationReport`/`UninstallRequest.ExpectedRunID`/`HostUninstallOptions` 含 `DataLease` & `DeferBackupRemoval`/`UninstallHostStore.FinalizeHostUninstall`/`DaemonTargetInfo`/`DaemonShutdownReceipt` 含 `InstanceID` & `PersistenceErrors`/`DaemonShutdownController.{RemoveShutdownReceipt,IsPIDDead}`/`DataExclusiveLease`/`CacheLeaseAcquirer`/`PersistenceErrorRecorder`、全公开报告数组与 `DoctorReport.SecurityWarnings` 无 `omitempty` 并经输出投影规范化为 `[]`、全诊断布尔与 `WireResult.Replaced` 无 `omitempty`）、领域保空白脱敏 `layout.MaskSecretsPreserveWhitespace`、四锁无环永不 unlink 内核锁原语（`L1a lifecycle-data.flock → L1b bin/lifecycle-binary.flock → L2 lifecycle-cache.flock → L3 lifecycle-config.flock`：`paths.TryAcquireSharedLock`/`AcquireDataExclusiveLease`/`ProbePIDLiveness`/`IsRepoOverlapDir`/`AcquireFileLock` 写错修复）、递归输出脱敏投影（含 `RedactRepairReport` 并归一化全部空切片）、将 `cli/sync.go` 既有 `hasJSONFlag` 移入 `cli/json_error.go`、以及统一遵守同一可互操作二进制发布协议（无条件源码仓拒绝 + 强制 `<DataDir>/bin/agent-hud.lock` + 原子 `.agent-hud-managed.json`）的 `BinaryManager` 与 `scripts/ensure-binary.{sh,ps1}`；随后并行推进三条纵向切片——`T02`（跨作用域固定锁序 JSONC 原子补丁、独立全局 4 宿主校验、初始 `60/85` 真实并发串行化、原生 JSON 类型转换与 `256 KiB` 精确上下界、保空白/保 SGR 预览与 `config undo/reset --json`）、`T03`（普通写持 `L1a LOCK_SH` 而卸载专用 `UnwireForUninstall` 校验 `opts.DataLease` 防自冲突、锁前规范路径碰撞检测防非重入锁自冲突、无锁只读 `readWireStateReadOnly` 与锁序受管 Skill 同步及回滚、Pi 先写 `pi-wire.json` 再写 `settings.json` + 不丢弃既有并存用户源 + 全周期留存备份至 `FinalizeHostUninstall` + 未满足保护计数 fail-closed + 全链路保尾随空格、Codex 真实结构体 `codexProviderBackup` 行内父表嵌套编辑与语义回读校验、独立 `ResolvedSettingsTarget`/`ResolvedHooksTarget` 区分缺失叶与断链 symlink + `os.OpenRoot`/`root.Stat(".")`/`os.SameFile` 钉住目录句柄、共享归属叶清理给 `EnsureEmbeddedPiPackage` 防重装误删保留文件、`ConflictDigest`、5 规则无误漂移与 `doctor --fix` 独立 `host.<h>.skill`）和 `T05`（`daemon/protocol.go` 补 `InstanceID`/`RequestID`、全生命周期 `PersistenceErrorTracker` 覆盖 `RenderService` 行内与延迟闭包、`AckOutbox` 非 `ENOENT`/损坏错、`CommitMatchedInvocations`、`AsyncCommitQueue`、`AsyncSessionSnapshotStore` 与 `CostLedger` 周期刷盘且停服前先 stop/join 周期刷盘、按请求隔离的 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json`、`daemon`/`mcp` 按 `L1b → L2` 持锁防异 `XDG_CACHE_HOME` 活跃 MCP 逃逸、`Shutdown` 与 `ShutdownIfOutdated` 均持 `L2 LOCK_SH`、`app/sync_service.go` 独立映射 `ErrUninstallInProgress` 为 `uninstall_in_progress`、`paths.SweepOrphans` 重叠去重与域专属/归属叶清扫、全部真实热路径缓存方法 `FileCache.{WriteAtomic,maybePrune,PruneOlderThan}`（严格限定 5 个 bucket 顶层 64-hex JSON 且永不删 `.flock`）/`HookEventStore.{Apply,CommitMatchedInvocations}`/`CostStateStore.{Save,AppendOutbox,AckOutbox,Prune}`/`CostLedger.flushReturningSummary`/`SessionSnapshotStore`/`QuotaSnapshotStore.SaveArbitrated`/`PricingCatalogStore` 与复合成本事务、以及 1:1 生产者白名单 + 保守四态二进制归属的 `UninstallCleaner`）；再由 `T04` 汇聚事务级 `AcquireDataSharedLock` + `ConflictDigest` 预检的 `InitService` + `init` CLI、`T06` 汇聚 `--expected-run-id` 防替换、真实 `DataExclusiveLease`、`onBeforeIPC` 发前锁存与按请求隔离收据同实例恢复、四锁 Phase B（`L1b → L2 → L3`）与收尾清理 `FinalizeHostUninstall`/`RemoveShutdownReceipt` 的 `UninstallService` + `uninstall` CLI；最后在 `T07` 落地 Pi 零外部依赖原生 `ctx.ui` 模块 `adapters/pi/commands.ts`（强制传 `--expected-run-id` 与双目录 `ws`/`ws ` 全生命周期 E2E），在 `T08` 重写统一 `skills/agent-hud/SKILL.md`、更新四端插件清单并跑齐全部门禁。

**界面定稿**：无（本特性交付无头 `--json` CLI、结构化 Agent Skill 与 Pi 原生 `ctx.ui` 对话框，不修改终端 HUD 视觉布局或独立 TUI Studio 页面布局）。

**测试命令**：
- 单个测试：`go test -race -count=1 ./<pkg> -run <TestName>`（TS：`node --test --test-name-pattern "<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./...`
- 受影响范围（收尾门）：`go test -race -count=1 . ./internal ./internal/domain/layout ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/pricing ./internal/adapter/outbound/storage/settings ./internal/adapter/outbound/sync ./internal/adapter/inbound/daemon ./internal/adapter/inbound/mcp ./internal/adapter/inbound/cli ./internal/app ./internal/adapter/outbound/i18n && node --test adapters/pi/__tests__/*.test.ts`
- 全量与发布前门禁（收尾门）：`go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 共享生命周期端口/完整 JSON DTO、保空白脱敏、四锁 OS 内核原语、统一 `--json` 错误信封与可互操作二进制发布 | — | — | `port.{ErrNoUndoBackup,ErrUninstallInProgress,DataExclusiveLease,CacheLeaseAcquirer,PersistenceErrorRecorder,DaemonTargetInfo}`；全部完整 Go 结构体与零 `omitempty` 数组/布尔 JSON tag（含 `UninstallRequest.ExpectedRunID`/`HostUninstallOptions.DeferBackupRemoval`/`UninstallHostStore.FinalizeHostUninstall`/`DaemonShutdownController.{RemoveShutdownReceipt,IsPIDDead}`/`DoctorReport.SecurityWarnings`/`WireResult.Replaced`）；`layout.MaskSecretsPreserveWhitespace`；`paths.{TryAcquireSharedLock,AcquireDataExclusiveLease,ProbePIDLiveness,IsRepoOverlapDir,LifecycleDataLockPath,LifecycleBinaryLockPath,LifecycleCacheLockPath,LifecycleConfigLockPath}` + `AcquireFileLock` 写错修复；`app/lifecycle_redact.go`（含 `RedactRepairReport` 与全空切片规范化）；`paths.NewBinaryManager` + `scripts/ensure-binary.{sh,ps1}` 统一发布协议（含 `.agent-hud-managed.json` 与无条件源码仓拒绝）；`cli/json_error.go`；`doctor [--fix] --json` 闭环 |
| T02 跨作用域固定锁序原子 JSONC 补丁引擎、CLI 原生转换、保空白 SGR 预览与无头 `config` 子命令 | T01 | `port.{ErrNoUndoBackup,ErrUninstallInProgress,ConfigPatchRequest,ConfigPatchResult,ConfigMutationReport,ConfigPatchStore,ConfigLifecycleUseCase,...}`, `paths.{TryAcquireSharedLock,LifecycleConfigLockPath}`, `layout.MaskSecretsPreserveWhitespace`, `app.RedactProfileForOutput`, `cli.{hasJSONFlag,writeJSONError}` | `jsonc.Store.{ApplyPatch,HasUndo,LoadRawSparse}` + 全写操作及 `RestoreCorruptFromUndo` 持 `lifecycle-config.flock` (`LOCK_SH`) + 跨作用域总序锁 + 独立全局 4 宿主校验 + `Undo` 包装 `ErrNoUndoBackup`；`app.ConfigService.{Inspect,Apply,Themes,PreviewDraft,SetPreviewUseCase}`；`cli` `config inspect/apply/themes/preview` 与 `undo/reset --json`（输出 `ConfigMutationReport`） |
| T03 `lifecycle-data.flock` 与 `DataExclusiveLease`、规范碰撞检测、受管 Skill 同步、Pi 留存备份多重集恢复、Codex 行内表原文备份与 `doctor --fix` | T01 | `port.{ErrUninstallInProgress,DataExclusiveLease,UninstallHostStore,HostUninstallOptions,HostDependencySnapshot,WireStateInfo,HostUninstallResult,SkillSyncResult,WireOptions,WireResult,HostWireStatus,HostCheck}`, `paths.{TryAcquireSharedLock,AcquireDataExclusiveLease,LifecycleDataLockPath}`, `app.RedactRepairReport` | `settings.WireStateRecord`（分离归属/偏好/错误 + 无锁 `readWireStateReadOnly` + 锁控 `mergeWireState` + 5 规则无误漂移）；锁前规范路径碰撞拒绝；`settings.piWireRecord`（先写 `pi-wire.json`、保留并存非受管源、全周期留存备份至 `FinalizeHostUninstall`、未满足受保护计数 fail-closed、全链路保尾随空格）；`codex_settings.go`（`codexProviderBackup` + `PreviousProviderRaw` + 独立消费 + 行内父表嵌套编辑 + 语义回读校验 + 已启用插件依赖）；独立 `ResolvedSettingsTarget`/`ResolvedHooksTarget`（区分缺失叶与断链 symlink）+ `os.OpenRoot`/`root.Stat(".")`/`os.SameFile` 钉住目录句柄；`pi_extract.go` 共享归属叶清理；`ConflictDigest`；`settings.JSONSettingsStore.{InspectHostDependencies,InspectWireState,UnwireForUninstall,FinalizeHostUninstall,EnsureManagedSkillOnly}` + `WithWriteAtomicHook`；`app.DoctorService`/`app.RepairService`；`cli` `wire --no-skill` |
| T04 事务级数据租约无头初始化服务与 CLI（`agent-hud init --detect/--apply`） | T01, T02, T03 | `port.{InitUseCase,BinaryInstaller,ConfigLifecycleUseCase,ConfigStore,HostSettingsStore,DoctorUseCase,ErrUninstallInProgress}`, `app.RedactInit*`, `cli.{hasJSONFlag,writeJSONError}` | `app.NewInitService(version string, binInstaller port.BinaryInstaller, cfgStore port.ConfigStore, cfgLifecycle port.ConfigLifecycleUseCase, settingsStore port.HostSettingsStore, doctorSvc port.DoctorUseCase) *InitService`（预检后持单次事务级 `AcquireDataSharedLock` 贯穿安装至最终宿主接线，含 `--no-install-binary`）；`cli/init_cmd.go` 与 `cli/root.go` `init` 子命令注册与可注入测试 `Deps` |
| T05 按请求隔离收据 Daemon 关停、全真实缓存写与剪枝屏障、重叠去重域清扫、`SyncService` 冲突映射与 1:1 生产者白名单清理器 | T01 | `port.{ErrUninstallInProgress,DataExclusiveLease,CacheLeaseAcquirer,PersistenceErrorRecorder,DaemonTargetInfo,DaemonShutdownController,DaemonShutdownResult,DaemonShutdownReceipt,UninstallFileCleaner,UninstallJournal,UninstallJournalTargets,PurgeTargetInventory,PurgeOptions,PurgeStepResult}`, `paths.{TryAcquireSharedLock,TryAcquireFileLock,AcquireDataExclusiveLease,ProbePIDLiveness,IsRepoOverlapDir,Lifecycle*LockPath}` | `daemon/protocol.go`（`HelloResponse.InstanceID`/`Request.RequestID`）；`app.{PersistenceErrorTracker,ShutdownStageReport,ShutdownReport,RunShutdownCoordinatorWithResult}`；`RenderService` 行内+延迟闭包、`AckOutbox` 错、`CommitMatchedInvocations`、`CostLedger` 周期刷盘错与停服前 stop/join；`daemon.Server` 按 `L1b → L2 → daemon-start → daemon-live` 持锁并写 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json` 顺序退场；`daemon.Controller.{ShutdownIfOutdated,Shutdown,InspectLastShutdownReceipt,RemoveShutdownReceipt,IsPIDDead}`；`mcp.Server`（`L1b → L2`）/`sync.StateStore` + `app/sync_service.go`（`uninstall_in_progress`）/`SweepOrphans` 重叠去重与域专属归属叶清扫/全部真实缓存写与剪枝（`FileCache.{WriteAtomic,maybePrune,PruneOlderThan}` 限定 5 bucket 64-hex JSON、`HookEventStore.{Apply,CommitMatchedInvocations}`、`CostStateStore.{Save,AppendOutbox,AckOutbox,Prune}`、`CostLedger.flushReturningSummary`、`SessionSnapshotStore`、`QuotaSnapshotStore.SaveArbitrated`、`PricingCatalogStore`）；`paths.NewUninstallCleaner`（1:1 白名单、`pi-package` 逐文件 manifest 校验、保守四态二进制归属、`os.OpenRoot` + `os.SameFile`） |
| T06 四锁无环互斥、`--expected-run-id`、`DataExclusiveLease`、发前锁存隔离收据恢复与收尾清理卸载服务与 CLI（`agent-hud uninstall --plan/--apply`） | T01, T03, T05 | `port.{UninstallUseCase,DataExclusiveLease,UninstallHostStore,HostUninstallOptions,DaemonTargetInfo,DaemonShutdownController,UninstallFileCleaner,BinaryInspector}`, `app.RedactUninstall*`, `cli.{hasJSONFlag,writeJSONError}` | `app.NewUninstallService(version string, hostStore port.UninstallHostStore, daemonCtrl port.DaemonShutdownController, cleaner port.UninstallFileCleaner, binInspector port.BinaryInspector) *UninstallService`（`--expected-run-id` 防替换、传真实 `DataLease` 与 `DeferBackupRemoval`、`onBeforeIPC` 发前锁存与按请求隔离收据同实例恢复、四锁 Phase B `L1b → L2 → L3` 防异 `CacheDir` 活跃 MCP、最终收尾 `FinalizeHostUninstall` + `RemoveShutdownReceipt`）；`cli/uninstall_cmd.go` 与 `cli/root.go` `uninstall` 子命令注册与装配 |
| T07 Pi 扩展原生 `ctx.ui` 生命周期命令（`adapters/pi/commands.ts`）、绑定 `--expected-run-id` 的未完成日志恢复、卸载门禁与根包嵌入同步 | T02, T04, T06 | CLI 无头 `--json` 契约（`init`/`config`/`doctor`/`sync`/`uninstall`） | `adapters/pi/commands.ts`（`AGENT_HUD_SUBCOMMANDS`/`defaultExecCli`/`createLifecycleCommandHandler`，5 大分组、白名单 `--cwd` + `env.PWD`、`hasUnfinishedJournal` → `--resume --expected-run-id <runId>` 流、失败指引 `/agent-hud footer\|below\|above`）；`adapters/pi/extension.ts`；`pi_embed.go`、`pi_embed_arch_test.go`、`pi_embed_wire_test.go`；独立 `adapters/pi/__tests__/lifecycle_commands_e2e.test.ts`（收尾授权门运行） |
| T08 统一结构化 `skills/agent-hud/SKILL.md`（含 `--expected-run-id` 恢复流）、四端插件清单同步与全量静态门禁收口 | T02, T04, T06, T07 | 全部 CLI 无头命令与 Pi 扩展命令契约 | 重写 `skills/agent-hud/SKILL.md`；更新 `.claude-plugin/{plugin,marketplace}.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`（含 `interface.defaultPrompt`）；同步五语词典（如有新键）；通过 `pi_embed_arch_test`、`pi_embed_wire_test`、`codex_manifest_test`、`state_and_manifest.test.ts`、`bump-version.py --verify-sync`、`arch_test` 及 `claude`/`agy plugin validate` |

---

### 任务 1：共享生命周期端口/完整 JSON DTO、保空白脱敏、四锁 OS 内核原语、统一 `--json` 错误信封与可互操作二进制发布

**交付与验证**：冻结 `#4` 全部可直接编译的非破坏性入站/出站端口与完整显式 JSON tag 扁平 DTO（使用真实 `config.ColorPalette`；补齐 `ConfigMutationReport`/`UninstallRequest.ExpectedRunID`/`HostUninstallOptions` 含 `DataLease` & `DeferBackupRemoval`/`UninstallHostStore.FinalizeHostUninstall`/`DaemonTargetInfo`/`DaemonShutdownReceipt` 含 `InstanceID` & `PersistenceErrors`/`DaemonShutdownController.{RemoveShutdownReceipt,IsPIDDead}`/`DataExclusiveLease`/`CacheLeaseAcquirer`/`PersistenceErrorRecorder`；全公开报告数组含 `DoctorReport.SecurityWarnings` 无 `omitempty` 并经输出投影规范化为 `[]`；移除 `HostCheck`/`DaemonCheck`/`WireResult.Replaced` 既有布尔诊断字段 `omitempty`；新增 `port.ErrNoUndoBackup` 与 `port.ErrUninstallInProgress`）；在领域层新增保空白敏感掩码 `layout.MaskSecretsPreserveWhitespace`；在 `paths` 新增跨平台非阻塞 OS 内核共享锁 `TryAcquireSharedLock`、`AcquireDataExclusiveLease`、公开 `ProbePIDLiveness`、`IsRepoOverlapDir`、四锁永不 unlink 锁路径助手（`LifecycleDataLockPath`/`LifecycleBinaryLockPath`/`LifecycleCacheLockPath`/`LifecycleConfigLockPath`），并修复 `AcquireFileLock` 忽略 token 写错问题；建立 `app/lifecycle_redact.go` 递归脱敏投影（含 `RedactDoctorReport` 与 `RedactRepairReport`，覆盖 `Actions[].Message` 与 `PostReport`，统一归一化 `nil` 切片为 `[]`，对格式敏感字段采用保空白掩码）；落地跨平台只读 `BinaryStatus` 探测与统一可互操作二进制发布协议（`BinaryManager` 按 `L1a → L1b → bin/agent-hud.lock` 原子复制并写入 `.agent-hud-managed.json`，`scripts/ensure-binary.{sh,ps1}` 全 3 条分支同步接入，安装前无条件拒绝源码仓重叠目录）；将 `cli/sync.go` 既有 `hasJSONFlag` 迁移至共享 `cli/json_error.go`（零重定义）；立即接入 `DoctorService`/`RepairService` 与 `agent-hud doctor [--fix] --json` 打通首条端到端 CLI 闭环。对应 MODIFIED Requirement「环境诊断与安全自愈（`binary` 与全量脱敏部分）」及全特性共享契约底座。

**文件**：
- 创建：`internal/app/lifecycle_redact.go`、`internal/app/lifecycle_redact_test.go`、`internal/adapter/outbound/storage/paths/binary.go`、`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/json_error.go`、`internal/adapter/inbound/cli/doctor_binary_cli_test.go`
- 修改：`internal/port/inbound.go`、`internal/port/outbound.go`、`internal/domain/layout/redact.go`、`internal/adapter/outbound/storage/paths/paths.go`、`internal/adapter/outbound/storage/paths/flock_unix.go`、`internal/adapter/outbound/storage/paths/flock_windows.go`、`internal/adapter/outbound/storage/paths/lock_unix.go`、`internal/adapter/outbound/storage/paths/lock_windows.go`、`internal/app/doctor_service.go`、`internal/app/repair_service.go`、`internal/adapter/inbound/cli/root.go`、`internal/adapter/inbound/cli/sync.go`、`scripts/ensure-binary.sh`、`scripts/ensure-binary.ps1`
- 测试：`internal/app/lifecycle_redact_test.go`、`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/doctor_binary_cli_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：—
- 产出（全部精确 Go 结构体签名与完整 JSON tag 在本任务冻结，后续任务直接消费）：
  - `internal/domain/layout/redact.go`：`MaskSecretsPreserveWhitespace(s string) string`（复用凭据/邮箱/`agy-<12hex>` 正则、剥离非 SGR 控制字符，不执行 `TrimSpace` 或连续空格压缩）
  - `internal/adapter/outbound/storage/paths/`：
    - `TryAcquireSharedLock(lockPath string) (unlock func(), acquired bool, err error)`（Unix `flock(LOCK_SH|LOCK_NB)` / Windows 共享 `LockFileEx(LOCKFILE_FAIL_IMMEDIATELY)`；与 `TryAcquireFileLock` 互斥，多共享句柄互不冲突，永不 unlink）
    - `AcquireDataExclusiveLease(env map[string]string) (port.DataExclusiveLease, error)`（持 `<DataDir>/lifecycle-data.flock` `LOCK_EX` 并封装 `DataDir()` + 幂等 `Release()`，供卸载与 T03/T06 复用防自冲突）
    - `ProbePIDLiveness(pid int) LockLiveness`（公开 `lock_unix.go:10` / `lock_windows.go:13` 既有 `probePIDLiveness`）
    - `IsRepoOverlapDir(dir string) bool`（检测目录是否含 `.git`/`go.mod`/`Makefile`，用于安装与删除前无条件保护源码仓 `bin/agent-hud`）
    - `LifecycleDataLockPath(env map[string]string) string`（`<DataDir>/lifecycle-data.flock`，空 `DataDir` 返 `""`）
    - `LifecycleBinaryLockPath(env map[string]string) string`（`<DataDir>/bin/lifecycle-binary.flock`，空 `DataDir` 返 `""`，按稳定二进制目录隔离防异 `XDG_CACHE_HOME` 活跃 MCP 逃逸）
    - `LifecycleCacheLockPath(cacheDir string) string`（`<CacheDir>/lifecycle-cache.flock`）
    - `LifecycleConfigLockPath(configDir string) string`（`<ConfigDir>/lifecycle-config.flock`）
    - `AcquireFileLock` 检查 `f.WriteString(token)` 写入错误，失败时关闭并删除空锁文件
  - `scripts/ensure-binary.{sh,ps1}`：全 3 条发布分支（npm 内置、压缩包、直链）统一先拒源码仓重叠目录，强制获取原子排他 PID 锁 `<DataDir>/bin/agent-hud.lock`（Windows 另以 .NET `FileShare.Read` 持 `lifecycle-data.flock` 与 `bin/lifecycle-binary.flock`），发布后原子写出同格式 `<DataDir>/bin/.agent-hud-managed.json` 归属记录
  - `internal/port/inbound.go`：
    - 哨兵错误：`var ErrNoUndoBackup = errors.New("no undo backup found")`、`var ErrUninstallInProgress = errors.New("uninstall is already in progress")`
    - 既有结构体增量/规范化：
      - `HostCheck`：移除 `ForeignOwner`/`HooksWired` 的 `omitempty`，新增 `SkillPath string \`json:"skillPath,omitempty"\``、`SkillStatus string \`json:"skillStatus,omitempty"\``、`SkillError string \`json:"skillError,omitempty"\``、`WireStatePresent bool \`json:"wireStatePresent"\``、`WireStateDrift bool \`json:"wireStateDrift"\``。
      - `DaemonCheck`：移除 `StaleSocket`/`VersionMismatch` 的 `omitempty`。
      - `DoctorReport`：移除 `SecurityWarnings` 的 `omitempty`（空时初始化为 `[]config.SecurityWarning{}`），新增 `Binary *BinaryStatus \`json:"binary,omitempty"\``。
      - `WireOptions`：新增 `SkipSkill bool`、`ExpectedConflictDigest string`、`RequireConflictDigestMatch bool`。
      - `WireResult`：移除 `Replaced` 的 `omitempty`，新增 `SkillPath string \`json:"skillPath,omitempty"\``、`SkillStatus string \`json:"skillStatus,omitempty"\``、`SkillError string \`json:"skillError,omitempty"\``。
    - 全部新增外部 JSON DTO 与用例端口（零简写、显式 JSON tag、**所有公开报告切片无 `omitempty` 且初始化为非 `nil` 空切片 `[]`**）：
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
          ConflictHosts []string            `json:"conflictHosts"`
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

      type ConfigMutationReport struct {
          OK            bool   `json:"ok"`
          Action        string `json:"action"` // "undo"|"reset"
          Scope         string `json:"scope"`  // "global"|"project"
          Path          string `json:"path"`
          NewSHA256     string `json:"newSha256"`
          UndoAvailable bool   `json:"undoAvailable"`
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
          ResolvedSettingsTarget     string   `json:"resolvedSettingsTarget,omitempty"`
          HooksPath                  string   `json:"hooksPath,omitempty"`
          ResolvedHooksTarget        string   `json:"resolvedHooksTarget,omitempty"`
          SkillPath                  string   `json:"skillPath,omitempty"`
          PrimarySlotOwnership       string   `json:"primarySlotOwnership"` // "none"|"owned"|"foreign"|"unknown"
          PrimarySlotCommand         string   `json:"primarySlotCommand,omitempty"`
          HooksOwned                 bool     `json:"hooksOwned"`
          MCPOwned                   bool     `json:"mcpOwned"`
          PluginEnabled              bool     `json:"pluginEnabled"`
          SkillStatus                string   `json:"skillStatus,omitempty"`
          BackupAvailable            bool     `json:"backupAvailable"`
          PiRestoreAction            string   `json:"piRestoreAction,omitempty"`
          ReferencesManagedBinary    bool     `json:"referencesManagedBinary"`
          ReferencesCurrentBinary    bool     `json:"referencesCurrentBinary"`
          ReferencesManagedPiPackage bool     `json:"referencesManagedPiPackage"`
          BoundBinaryPaths           []string `json:"boundBinaryPaths"`
          ActiveArtifacts            []string `json:"activeArtifacts"`
          PendingRestoreDigests      []string `json:"pendingRestoreDigests"`
          ObservedPackageDigests     []string `json:"observedPackageDigests"`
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
          ExpectedRunID  string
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
          ConfigDir                   string            `json:"configDir"`
          CacheDir                    string            `json:"cacheDir"`
          DataDir                     string            `json:"dataDir"`
          StableBinaryPath            string            `json:"stableBinaryPath"`
          SocketPath                  string            `json:"socketPath"`
          PiPackageDir                string            `json:"piPackageDir"`
          HostSettings                map[string]string `json:"hostSettings"`
          ResolvedHostSettingsTargets map[string]string `json:"resolvedHostSettingsTargets"`
          HostHooks                   map[string]string `json:"hostHooks"`
          ResolvedHostHooksTargets    map[string]string `json:"resolvedHostHooksTargets"`
          HostSkills                  map[string]string `json:"hostSkills"`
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
          PiRestoreAction         string   `json:"piRestoreAction,omitempty"`
          ExpectedRestoredSources []string `json:"expectedRestoredSources"`
          ShutdownRequestID       string   `json:"shutdownRequestId,omitempty"`
          DaemonInstanceID        string   `json:"daemonInstanceId,omitempty"`
          DaemonInstancePID       int      `json:"daemonInstancePid,omitempty"`
          UnresolvedFlushFailure  bool     `json:"unresolvedFlushFailure"`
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
    - `HostWireStatus`：移除 `HooksWired` 的 `omitempty`，新增 `SkillPath string \`json:"skillPath,omitempty"\``、`SkillStatus string \`json:"skillStatus,omitempty"\``、`SkillError string \`json:"skillError,omitempty"\``、`WireStatePresent bool \`json:"wireStatePresent"\``、`WireStateDrift bool \`json:"wireStateDrift"\``、`ConflictDigest string \`json:"-"\``（内部未脱敏全槽位冲突摘要，绝不序列化至 JSON）。
    - `DaemonShutdownResult`：扩展 `Action` 语义涵盖 `"not_running"`，新增 `Reason string \`json:"reason,omitempty"\``（如 `"legacy_v1_no_flush_receipt"`/`"flush_failed"`/`"dial_error"`）与 `RequestID string \`json:"requestId,omitempty"\``（保持既有字段完全兼容）。
    - 新增出站端口与 DTO：
      ```go
      type BinaryInspector interface {
          InspectBinary(version string, env map[string]string) BinaryStatus
      }

      type BinaryInstaller interface {
          BinaryInspector
          InstallToStable(ctx context.Context, version string, env map[string]string) (BinaryInstallResult, error)
          AcquireDataSharedLock(env map[string]string) (func(), error)
      }

      type DataExclusiveLease interface {
          Release()
          DataDir() string
      }

      type CacheLeaseAcquirer interface {
          TryAcquireCacheSharedLease() (unlock func(), acquired bool, err error)
      }

      type PersistenceErrorRecorder interface {
          RecordPersistenceError(stage string, err error)
          SnapshotErrors() []string
          HasErrors() bool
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

      type HostUninstallOptions struct {
          DataLease               DataExclusiveLease
          FrozenTargets           *UninstallJournalTargets
          PiRestoreAction         string
          ExpectedRestoredDigests []string
          DeferBackupRemoval      bool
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
          UnwireForUninstall(host string, opts HostUninstallOptions) (HostUninstallResult, error)
          FinalizeHostUninstall(host string, lease DataExclusiveLease) error
          EnsureManagedSkillOnly(host string) (SkillSyncResult, error)
      }

      type DaemonTargetInfo struct {
          Running        bool   `json:"running"`
          Stale          bool   `json:"stale"`
          PID            int    `json:"pid,omitempty"`
          InstanceID     string `json:"instanceId,omitempty"`
          Version        string `json:"version,omitempty"`
          HasShutdownCap bool   `json:"hasShutdownCap"`
      }

      type DaemonShutdownReceipt struct {
          InstanceID        string   `json:"instanceId"`
          PID               int      `json:"pid"`
          RequestID         string   `json:"requestId"`
          OK                bool     `json:"ok"`
          TimedOut          bool     `json:"timedOut"`
          Panicked          bool     `json:"panicked"`
          ConnDrainTimedOut bool     `json:"connDrainTimedOut"`
          CleanupSockErr    string   `json:"cleanupSockErr,omitempty"`
          StageErrors       []string `json:"stageErrors"`
          PersistenceErrors []string `json:"persistenceErrors"`
          CompletedAtUnixMs int64    `json:"completedAtUnixMs"`
      }

      type DaemonShutdownController interface {
          Shutdown(ctx context.Context, requestID string, onBeforeIPC func(DaemonTargetInfo) error) (DaemonShutdownResult, error)
          InspectLastShutdownReceipt(requestID string, expectedInstanceID string) (DaemonShutdownReceipt, bool, error)
          RemoveShutdownReceipt(requestID string) error
          IsPIDDead(pid int) bool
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
          DataLease         DataExclusiveLease
          FrozenTargets     *UninstallJournalTargets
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
          AcquireDataExclusiveLock() (DataExclusiveLease, error)
          AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive bool) (func(), error)
          ResolveBaseTargets() UninstallJournalTargets
          LoadJournal() (UninstallJournal, bool, error)
          SaveJournal(UninstallJournal) error
          RemoveJournal() error
          InspectPurgeTargets(cwd string) PurgeTargetInventory
          PurgeTarget(target string, opts PurgeOptions) PurgeStepResult
      }
      ```
  - `paths.NewBinaryManager(opts ...BinaryOption) *BinaryManager`（提供 `WithExecutablePathFn`、`WithGOOS`；按 `L1a lifecycle-data.flock (LOCK_SH)` → `L1b bin/lifecycle-binary.flock (LOCK_SH)` → `bin/agent-hud.lock` 顺序安装并原子写 `<DataDir>/bin/.agent-hud-managed.json`；安装前无条件拒绝 `IsRepoOverlapDir(dataDir)`；实现 `AcquireDataSharedLock`；加 `var _ port.BinaryInstaller = (*BinaryManager)(nil)`）
  - `app/lifecycle_redact.go`：`RedactProfileForOutput`（格式敏感字段走 `layout.MaskSecretsPreserveWhitespace`）、`RedactRawMapForOutput`、`RedactDoctorReport`、`RedactRepairReport`、`RedactBinaryStatus`、`RedactInitDetectReport`/`RedactInitApplyReport`/`RedactUninstallPlan`/`RedactUninstallReport`
  - `cli/json_error.go`：从 `cli/sync.go` 迁入 `hasJSONFlag(args []string) bool` 并新增 `writeJSONError(stdout io.Writer, code, msg string)`
  - `app.DoctorService.SetBinaryInspector(inspector port.BinaryInspector, env map[string]string)`

- [x] **步骤 1：写入可编译契约桩与失败测试**
  - 在 `internal/port/{inbound,outbound}.go` 写入上述精确端口与完整 JSON tag DTO；在 `internal/domain/layout/redact.go`、`paths/{paths,flock_unix,flock_windows,binary}.go`、`app/lifecycle_redact.go`、`app/doctor_service.go` 写入最小可编译方法桩；将 `cli/sync.go:15-22` 的 `hasJSONFlag` 迁入 `cli/json_error.go` 并补 `writeJSONError` 桩（避免同名函数重定义），确保测试编译通过并命中目标断言失败（**有效红**）。
  - 编写测试：
    - `internal/adapter/outbound/storage/paths/binary_test.go`：
      - `TestInspectBinaryPathShadowingShellGuidanceAndSharedFlock`：覆盖 `SHELL=/bin/zsh`、`/bin/bash`、`/usr/local/bin/fish` 与 Windows `powershell`；验证 (1) 缺失不在 `PATH`：`StableExists=false, InPath=false, StableDirInPath=false, PathShadowed=false, PathGuidance!=""`；(2) **真正遮蔽**：外部目录排在 `<DataDir>/bin` 之前 → `InPath=true, StableDirInPath=true, PathShadowed=true, PathResolved=<external>`；(3) 空 `DataDir` → `InstallToStable` 返 `Action="failed"`；(4) `TryAcquireSharedLock` 允许多持有者并发 `LOCK_SH`、与 `TryAcquireFileLock`（`LOCK_EX`）严格双向互斥，且锁文件永不 unlink；(5) `ProbePIDLiveness(os.Getpid()) == LockAlive` 且不存在 PID 返 `LockDead`。
      - `TestInstallToStableAtomicCopyProvenanceRepoOverlapBootstrapAndTestBinarySkip`：通过 `WithExecutablePathFn` 注入模拟独立可执行文件（零生产环境变量），验证首次 `Action="installed"` + SHA-256 与 `<DataDir>/bin/.agent-hud-managed.json` 一致 + 跨平台可执行（POSIX `0755` 检查用 `runtime.GOOS != "windows"` 保护）、二次 `Action="up_to_date"` 零写盘、变更后 `Action="updated"` 同步更新归属记录、默认 `.test` 路径返 `Action="skipped"` (`Reason="test_binary"`) 零写盘、**`<DataDir>` 含 `go.mod`/`.git`/`Makefile` 时即便已有 `.agent-hud-managed.json` 亦无条件拒绝安装（`Action="failed"`）**、当 `<DataDir>/lifecycle-data.flock` 或 `<DataDir>/bin/lifecycle-binary.flock` 被排他持有时 `InstallToStable` 均返 `port.ErrUninstallInProgress` 且零写盘；另在 `runtime.GOOS != "windows"` 下覆盖 `scripts/ensure-binary.sh` 全部 3 条发布分支（npm 内置、本地 mock HTTP 压缩包与直链）均产出匹配 `.agent-hud-managed.json`、遵守 `bin/agent-hud.lock` 互斥且拒绝源码仓重叠目录。
    - `internal/app/lifecycle_redact_test.go`：
      - `TestLifecycleOutputRedactionWhitespacePreservationDTOAndRepairMasking`：(1) 验证 `RedactProfileForOutput` 清除 `customSegments.probe.command` 与嵌套 `hostOverrides.codex.customSegments` 中的全部凭据/邮箱/`agy-0123456789ab`，同时**保留 `theme.separator=" | "` 前后空格及超 60 字符合法路径**且不原地修改原对象；(2) 验证 `RedactRepairReport` 彻底脱敏 `Actions[].Message`（含凭据错误、邮箱与 Pi 包路径）及 `PostReport`；(3) 经对应输出投影函数（`RedactDoctorReport(port.DoctorReport{})`、`RedactInitApplyReport(port.InitApplyReport{})`、`RedactUninstallReport(port.UninstallReport{})` 等，将所有 `nil` 切片规范化为非 `nil` 空切片 `[]`）序列化 `ThemeCatalogItem`（`config.ColorPalette`）、`ConfigMutationReport`、`InitConfigStatus`（`rawSha256`）、`InitApplyReport`（`conflictHosts=[]`）、`InitPostCheck`（`smokeRenderOk`）、`HostDependencySnapshot`（`resolvedHooksTarget`/`pendingRestoreDigests=[]`/`observedPackageDigests=[]`）、`UninstallJournalStep`（`daemonInstanceId`/`expectedRestoredSources=[]`）、`UninstallReport`（`runId`）、`DaemonShutdownReceipt`（`instanceId`/`persistenceErrors=[]`）、规范化后 `DoctorReport`（**显式含 `securityWarnings=[]`**）、`WireResult`（**显式含 `replaced=false`**）及 `HostCheck`/`DaemonCheck` 为原始 `map[string]any`，断言键名精确且 `false`/`[]`/`""` 均显式出现（绝不输出 `null`）。
    - `internal/adapter/inbound/cli/doctor_binary_cli_test.go`：
      - `TestDoctorAndDoctorFixJSONRedactionExplicitBooleansAndErrorEnvelope`：隔离运行 `doctor --host all --json` 断言 `binary`、显式布尔键（`foreignOwner`/`hooksWired`/`wireStatePresent`/`wireStateDrift`）；隔离运行 `doctor --fix --json`（注入带敏感令牌/邮箱的修复失败消息与 Pi 包路径），断言原始 JSON 输出（含外层 `actions[].message`）零凭据泄露；运行 `doctor --bad-flag --json` 断言退出码 `2`、stdout 单行 JSON `{"ok":false,"errorCode":"invalid_args",...}` 且 stderr 为空。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli -run "TestInspectBinary|TestInstallToStable|TestLifecycleOutputRedaction|TestDoctorAndDoctorFixJSON"`
  预期：编译通过，全部新增测试在目标断言处失败（**有效红**，零编译/导入错误）。

- [x] **步骤 3：最小实现**
  - 实现 `layout.MaskSecretsPreserveWhitespace`；实现 `paths.TryAcquireSharedLock`（Unix/Windows）、`AcquireDataExclusiveLease`、公开 `ProbePIDLiveness`、`IsRepoOverlapDir`、四锁路径助手（含 `LifecycleBinaryLockPath`）及 `AcquireFileLock` token 写错处理；更新 `scripts/ensure-binary.{sh,ps1}` 全部 3 条发布分支实现同一可互操作协议（拒源码仓重叠、强制 `<DataDir>/bin/agent-hud.lock` + Windows 共享锁、原子写出 `.agent-hud-managed.json`）。
  - 实现 `app/lifecycle_redact.go`（`RedactProfileForOutput` 对格式敏感字段使用 `MaskSecretsPreserveWhitespace`、`RedactDoctorReport`/`RedactRepairReport` 等全部报告投影统一归一化 `nil` 切片为非 `nil` 空切片 `[]`）。
  - 实现 `paths/binary.go` 中 `BinaryManager`（含 `AcquireDataSharedLock`、`L1a → L1b → bin/agent-hud.lock` 事务持有、无条件 `IsRepoOverlapDir` 拒绝与 `.agent-hud-managed.json` 原子写入）。
  - 实现 `cli/json_error.go`，让 `cli/sync.go` 复用；在 `app/doctor_service.go` 接入 `SetBinaryInspector`、空 `SecurityWarnings` 初始化与 `RedactDoctorReport`；在 `app/repair_service.go` 返回前经 `RedactRepairReport` 投影；在 `cli/root.go` 装配 `BinaryManager`、为 `runDoctor` 增加 `--cwd`、预扫描 `--json` 错误信封与文本模式二进制/`PATH` 展示。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/domain/layout ./internal/app ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli ./internal -run "TestInspectBinary|TestInstallToStable|TestLifecycleOutputRedaction|TestDoctorAndDoctorFixJSON|TestDoctor|TestCLIDoctorFixJSONExitCodes|TestRepair|TestSync|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部目标测试（含既有 `TestCLIDoctorFixJSONExitCodes` 与架构边界门禁）全绿，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T01): freeze lifecycle ports/DTOs, 4-lock shared flocks, whitespace-safe redaction, and interoperable binary manager"`

红转绿记录：先行红绿 | `TestInspectBinaryPathShadowingShellGuidanceAndSharedFlock`, `TestInstallToStableAtomicCopyProvenanceRepoOverlapBootstrapAndTestBinarySkip`, `TestLifecycleOutputRedactionWhitespacePreservationDTOAndRepairMasking`, `TestDoctorAndDoctorFixJSONRedactionExplicitBooleansAndErrorEnvelope` | 红：3 包编译通过，0 passed / 8 failed（`NeedsInstall=false`、shadowing/lock 失败、`MaskSecretsPreserveWhitespace` 透传泄密、`doctor` 缺 `--cwd`） | 绿：58 passed in 5 packages（`-race`）+ `go vet ./...` + `GOOS=windows GOARCH=amd64 go vet ./internal/adapter/outbound/storage/paths/...` + `sh -n scripts/ensure-binary.sh` 全绿

---

### 任务 2：跨作用域固定锁序原子 JSONC 补丁引擎、CLI 原生转换、保空白 SGR 预览与无头 `agent-hud config` 子命令

**交付与验证**：在 `jsonc.Store` 全部写操作及 `RestoreCorruptFromUndo` 入口接入 `<ConfigDir>/lifecycle-config.flock`（`LOCK_SH`）事务保护，并对 `--project` 正式提交实施跨作用域固定锁序（`lifecycle-config.flock` → 全局 `config.jsonc.lock` → 工作区 `.agent-hud.jsonc.lock`）消除全局/工作区并发阈值竞态；落地单次事务原子组合 `set + unset` 的 `ApplyPatch`，完成稀疏+合并+4 宿主 `config.ResolveForHost` 继承校验、显式 `CheckSHA256` 乐观锁、无变化零写盘、首创建不写空 undo、写盘失败恢复原 undo 及 `Undo` 包装 `port.ErrNoUndoBackup`；在 CLI 解析边界冻结原生 JSON 类型转换规则（`string`/`bool`/精确 `json.Number` 归一化 `1.0`/`2.4e1` 并拒 `3.5` 及 NaN/Inf/`array` 禁 `null`/拒对象）与 `--patch-stdin` 精确 `256 KiB` 上限；扩展 `app.ConfigService`（`Inspect`/`Apply`/`Themes`/`PreviewDraft`，其中 `PreviewDraft` 先对候选配置做保空白脱敏再渲染，并对渲染输出施加 SGR 感知保空白脱敏兜底覆盖外部自定义 `locales/`）；落地 CLI `config inspect/apply/themes/preview` 与 `undo/reset --json`（输出冻结 `ConfigMutationReport`），保留非 TTY `setup`/`config`/`config --wizard` 退出码 `2` 零回归。对应 ADDED Requirement「无头配置检查、原子补丁、主题目录与保格式零写盘预览」（4 个 Scenario）与 MODIFIED Requirement「独立终端 TUI 与非 TTY 兼容性保留」（1 个 Scenario）。

**文件**：
- 创建：`internal/adapter/outbound/storage/jsonc/patch.go`、`internal/adapter/outbound/storage/jsonc/patch_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cmd.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`、`internal/app/config_service.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/outbound/storage/jsonc/patch_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`、`internal/adapter/inbound/cli/tui_cli_test.go`

**接口**：
- 消费：T01 的 `port.{ErrNoUndoBackup,ErrUninstallInProgress,ConfigPatchRequest,ConfigPatchResult,ConfigMutationReport,ConfigPatchStore,ConfigLifecycleUseCase,ConfigInspectReport,ThemeCatalogReport,ConfigPreviewRequest,ConfigPreviewReport}`、`paths.{TryAcquireSharedLock,LifecycleConfigLockPath}`、`layout.MaskSecretsPreserveWhitespace`、`app.{RedactProfileForOutput,RedactRawMapForOutput}`、`cli.{hasJSONFlag,writeJSONError}`
- 产出：
  - `jsonc.Store` 写操作（`ApplyPatch`/`Set`/`Unset`/`Undo`/`Reset`/`SaveDraft`/`RestoreCorruptFromUndo`）事务全程持 `<ConfigDir>/lifecycle-config.flock`（`LOCK_SH`），冲突返 `port.ErrUninstallInProgress`；`--project` 正式提交按 `lifecycle-config.flock → config.jsonc.lock → .agent-hud.jsonc.lock` 持锁；`DryRun=true` 严格无锁零写盘
  - `jsonc.Store` 实现 `port.ConfigPatchStore`（加 `var _ port.ConfigPatchStore = (*Store)(nil)`）：`ApplyPatch`、`HasUndo`、`LoadRawSparse`；`Undo` 包装 `port.ErrNoUndoBackup`
  - `app.ConfigService.SetPreviewUseCase(p port.PreviewUseCase)` 及实现 `port.ConfigLifecycleUseCase`
  - CLI `agent-hud config inspect|apply|themes|preview` 与 `undo|reset [--project] [--cwd <dir>] [--json]`（成功返回 `ConfigMutationReport`）

- [x] **步骤 1：写入可编译桩与失败测试**
  - 先在 `jsonc/patch.go`、`app/config_service.go` 写入最小可编译方法桩，并在 `cli/config_lifecycle_cmd.go` + `cli/root.go` 注册返回 `{"ok":false,"errorCode":"not_implemented"}`（退出码 `1`）的子命令入口桩，确保测试编译通过并命中目标断言失败（**有效红**）。
  - 编写测试：
    - `internal/adapter/outbound/storage/jsonc/patch_test.go`：
      - `TestApplyPatchAtomicSetUnsetOptimisticLockCrossScopeConcurrencyAndUndoSafety`：验证单次事务原子 `set+unset` 保注释与单 `.undo.jsonc`；`CheckSHA256=true` 冲突返 `port.ErrConfigConflict` 零写盘；`CheckSHA256=true, ExpectedSHA256=""` 断言未创建；无变化 `Changed=false` 不覆盖 `.undo.jsonc`；首创建 `UndoAvailable=false`；跨层合并与 **独立全局 4 宿主 + 合并 4 宿主 `ResolveForHost` 继承非法阈值**（(a) 基础 `warn=70` + `hostOverrides.codex.critical=65` 拒绝；(b) 工作区存在合法覆写 `critical=90` 时尝试写入非法全局宿主组合 `global.warn=70 + global.hostOverrides.codex.critical=65` 仍被独立全局校验拒绝）；**真实串行化并发测试**：从初始默认 `warn=60, critical=85` 出发，用同步屏障令全局设 `thresholds.context.warn=70`（单看合法）与工作区设 `thresholds.context.critical=65`（单看合法）并发执行 `ApplyPatch`，断言二者均通过各自预检读，经锁序串行化后必有且仅有一方被拒且最终合并配置恒满足 `warn <= critical`；写盘失败原 `.undo.jsonc` 完好；排他持有 `<ConfigDir>/lifecycle-config.flock` 时 `ApplyPatch`/`Set`/`Undo`/`Reset`/`RestoreCorruptFromUndo` 均返 `port.ErrUninstallInProgress` 零写盘。
      - `TestApplyPatchRejectsProjectCustomSegmentsAliasesValidParentChildAndDryRunZeroWrite`：独立子测试验证：(a) `--project customSegments`；(b) 规范化路径别名（`layout.paddingLeft` vs `/layout/paddingLeft`）与 **两个各自合法路径的父子重叠（`layout.path` vs `layout.path.style`）**；(c) `DryRun=true` 空白目录零文件/零锁创建并返回安全合并后 `EffectiveProfile`。
    - `internal/adapter/inbound/cli/config_lifecycle_cli_test.go`：
      - `TestCLIConfigApplyAtomicOptimisticLockCrossHostRedactionAndConflict`：Scenario 1（含敏感令牌 `customSegments` 与 `thresholds.context.warn=70`，验证零凭据泄露、`newSha256 != S1`、旧 `S1` 退 `1` `config_conflict`、无变化不动 undo、`hostOverrides.codex.thresholds.context.critical=65` 退 `2` 零写盘）。
      - `TestCLIConfigApplyNativeJSONCoercionStdinExactBoundsAndInvalidCases`：Scenario 2（**在 CLI/解析边界拆分为独立 `t.Run`**，单点负例：(1) `--project customSegments`、(2) 非精确浮点 `layout.paddingLeft: 3.5`、(3) 未知顶层字段 `"extra":1`、(4) 重复 JSON 键、(5) 别名 `layout.paddingLeft` vs `/layout/paddingLeft`、(6) 合法父子重叠 `layout.path` vs `layout.path.style`、(7) 递归 `null` 与含 `null` 元素的数组、(8) JSON 对象值、(9) `--patch-json` 混用 `--set`、(10) `--patch-stdin` **`262145` 字节（`256 KiB + 1`）** 均独立退 `2` 校验 `errorCode` 且零写盘；正例：原生 `bool`/数组/`1.0`/`layout.path.maxLength: 2.4e1`（写入 `1` 和 `24`）、`--patch-stdin` **恰好 `262144` 字节（`256 KiB`）**退 `0`、`--dry-run` 退 `0` 零文件/零锁）。
      - `TestCLIConfigInspectCorruptAndUndoResetJSONReports`：Scenario 3（有效配置 `undo --json` 与 `reset --json` 退 `0` 并按原始 `map[string]any` 断言 `ConfigMutationReport` 全键；损坏配置 `inspect --json` 退 `2` 显式含 `ok=false, valid=false, errorCode="corrupt_config", hasUndo=false, rawSha256 != nil, hostOverrideKeys=[]`；无备份 `undo --json` 退 `2` `no_undo_backup`）。
      - `TestCLIConfigThemesAndPreviewPreservesSeparatorWhitespaceANSIAndMasksExternalLocale`：Scenario 4（全局设 `locale="zh-CN"`、`theme.separator=" | "`、启用带敏感令牌的自定义段，并在 `<ConfigDir>/locales/zh-CN.json` 写入带敏感令牌的自定义翻译：(a) `config themes --json` 返 6 套主题与合法 `colors`；(b) `config preview --project --host claude --format ansi --set theme.name=tokyo-night --width 120 --json` 退 `0`，验证 `output` 含真实 `\x1b[` SGR、**保留 `" | "` 两侧空格**与可见列宽对齐、彻底清除配置与外部语言包中的凭据、`plainLines` 无 SGR 且保对齐；(c) `config preview --project --host codex --format uitree` 退 `0`，验证保留 `zh-CN` 基线、`output` 为合法 `UiTree` JSON、`plainLines` 为真实 HUD 可读文本；(d) 合法空帧 `"null"` 时 `plainLines` 序列化为 `[]`；磁盘零修改）。
      - `TestCLINonTTYSetupConfigPreservedWithHeadlessInspect`：MODIFIED Scenario（非 TTY `setup`/`config`/`config --wizard` 均退 `2` 零写盘，提示含 `init`/`config inspect`；`config inspect --json` 退 `0`）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli -run "TestApplyPatch|TestCLIConfig|TestCLINonTTYSetupConfigPreserved"`
  预期：编译通过，全部新增测试在目标断言（含 `errorCode` 与返回字段）处失败（**有效红**）。

- [x] **步骤 3：最小实现**
  - 在 `internal/adapter/outbound/storage/jsonc/store.go` 为所有写操作及 `RestoreCorruptFromUndo` 接入 `<ConfigDir>/lifecycle-config.flock`（`LOCK_SH`）事务持有（冲突返 `port.ErrUninstallInProgress`），让 `Undo` 包装 `port.ErrNoUndoBackup`。
  - 在 `internal/adapter/outbound/storage/jsonc/patch.go` 实现 `ApplyPatch`、`HasUndo`、`LoadRawSparse`（`--project` 正式提交按 `lifecycle-config.flock → config.jsonc.lock → .agent-hud.jsonc.lock` 总序持锁，锁内读最新对照层先独立对全局候选执行 4 宿主 `ResolveForHost` 校验、再做合并后 4 宿主 `ResolveForHost` 校验，写盘失败回滚 `.undo.jsonc`）。
  - 在 `internal/app/config_service.go` 实现 `Inspect`/`Apply`/`Themes`/`PreviewDraft`（`PreviewDraft` 先对安全合并候选配置执行保空白 `RedactProfileForOutput` 再渲染，再对渲染结果执行 SGR 感知保空白脱敏覆盖外部 `locales/`；`uitree` 同源渲染 ANSI 并剥离 SGR/OSC-8 生成 `PlainLines`，空帧返 `[]string{}`）。
  - 在 `internal/adapter/inbound/cli/config_lifecycle_cmd.go` 实现 `hujson.Parse` 原生补丁扫描、按目标类型值转换与精确 `256 KiB` stdin 限制、`flag.Visit` 判定 `--expected-sha256`；更新 `cli/root.go` 挂载子命令、`undo`/`reset --json` 输出 `ConfigMutationReport`、装配 `configSvc.SetPreviewUseCase(previewSvc)` 并更新非 TTY 提示。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/app ./internal/adapter/inbound/cli -run "TestApplyPatch|TestCLIConfig|TestCLINonTTYSetupConfigPreserved|TestCLISetupConfig|TestCLIInspect|TestConfigService" && go vet ./...`
  预期：全部目标测试全绿，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T02): add cross-scope locked JSONC patch engine, whitespace-safe preview, and headless config CLI"`

红转绿记录：先行红绿 | `TestApplyPatchAtomicSetUnsetOptimisticLockCrossScopeConcurrencyAndUndoSafety`, `TestApplyPatchRejectsProjectCustomSegmentsAliasesValidParentChildAndDryRunZeroWrite`, `TestCLIConfigApplyAtomicOptimisticLockCrossHostRedactionAndConflict`, `TestCLIConfigApplyNativeJSONCoercionStdinExactBoundsAndInvalidCases`, `TestCLIConfigInspectCorruptAndUndoResetJSONReports`, `TestCLIConfigThemesAndPreviewPreservesSeparatorWhitespaceANSIAndMasksExternalLocale`, `TestCLINonTTYSetupConfigPreservedWithHeadlessInspect` | 红：2 包编译通过，21 failed（`not implemented` 桩响应与非 TTY 旧提示） | 绿：36 passed in 3 packages（`-race`，含既有 `TestCLISetupConfig`/`TestCLIInspect`/`TestConfigService`）+ `go vet ./...` 零告警

---

### 任务 3：`lifecycle-data.flock` 与 `DataExclusiveLease`、规范碰撞检测、受管 Skill 同步、Pi 留存备份多重集恢复、Codex 行内表原文备份与 `doctor --fix`

**交付与验证**：为 `settings.JSONSettingsStore` 普通写入口（`Wire`/`WireWithOptions`/`Unwire`/`EnsureHooksOnly`/`EnsureManagedSkillOnly`）及 `EnsureEmbeddedPiPackage` 接入 `<DataDir>/lifecycle-data.flock`（`LOCK_SH`）事务保护，同时令卸载专用 `UnwireForUninstall(host, opts)` 与 `FinalizeHostUninstall(host, lease)` 接收并校验调用方已持有的 `opts.DataLease`（非 nil 且 `DataDir()` 匹配，绝不重取 `LOCK_SH` 彻底消除自冲突）；**获取任何宿主锁前先经 `resolveCanonicalTarget` 检测各宿主工件（主配置、`hooks.json`、`SKILL.md`、`wire-state/<host>.json`）的规范路径碰撞并 fail-closed 拒绝，防止同物理文件非重入 PID 锁自冲突超时**；分离纯只读无锁 `readWireStateReadOnly(host)` 与统一宿主事务锁序下的 `mergeWireState`；落地单源内嵌 `SKILL.md` 保守三态同步（新建或升级写 `wire-state` 失败均回滚 `SKILL.md`；升级写错保留旧归属；5 规则 `WireStateDrift` 矩阵排除主动 `--no-skill` 误报）；升级 `pi_settings.go`（全链路保留原始尾随空格本地路径不 `TrimSpace`、**先写 `backups/pi-wire.json` 再写 `settings.json`**、无条件继承首次 `Action` 与逐项 `OriginalEntries []piOriginalEntry{Index, Raw}`、复用既有非受管用户源时不丢弃多条并存源、`UnwireForUninstall("pi", opts)` 支持 `DeferBackupRemoval: true` 暂保留 `backups/pi-wire.json` 直至日志收尾由 `FinalizeHostUninstall` 删除并按冻结受保护多重集一次对齐——任一受保护计数未满足即 fail-closed 返 `failed`）；升级 `pi_extract.go` 复用与 `UninstallCleaner` 一致的按 `.manifest.json` 归属叶清理策略，重装/升级清理 `pi-package.prev/` 与旧 staging 时不误删用户额外文件；升级 `codex_settings.go`（扩展真实结构体 **`codexProviderBackup`** 增 `PreviousProviderRaw`/`ProviderPending`/`MCPPending` + `removeProvider bool` + **行内父表 `tui = { status_line_provider = ... }` 嵌套提取/原位替换/键删除及语义回读校验** + `InspectHostDependencies("codex")` 检出已启用 `plugins."agent-hud@..."` 隐式二进制依赖）；独立冻结 `ResolvedSettingsTarget` 与 `ResolvedHooksTarget`（区分真缺失叶溯源至最深已存在规范祖先与断链 symlink fail-closed，写入/删除前经 `os.OpenRoot(canonicalParent)` + `root.Stat(".")` + `os.SameFile` 钉住目录句柄身份）；实现全槽位内部 `HostWireStatus.ConflictDigest`（`json:"-"`）与 `WireOptions.ExpectedConflictDigest`/`RequireConflictDigestMatch`；修复 Agy 二阶段写失败回滚与缺文件清理；在 `RepairService` 联动独立 `host.<h>.skill` 并接入 `RedactRepairReport`。对应 ADDED Requirement「受管用户 Skill 锁序三态同步、保护与 Pi 首次快照冻结恢复」（2 个 Scenario）及 MODIFIED Requirements「`wire`」「`doctor [--fix]`」「`unwire`」（3 个 Scenario）。

**文件**：
- 创建：`internal/adapter/outbound/storage/settings/skills_settings.go`、`internal/adapter/outbound/storage/settings/uninstall_host.go`、`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/adapter/inbound/cli/wire_skill_cli_test.go`
- 修改：`internal/adapter/outbound/storage/settings/wire_state.go`、`internal/adapter/outbound/storage/settings/json_settings.go`、`internal/adapter/outbound/storage/settings/hooks_settings.go`、`internal/adapter/outbound/storage/settings/codex_settings.go`、`internal/adapter/outbound/storage/settings/pi_settings.go`、`internal/adapter/outbound/storage/settings/pi_extract.go`、`internal/app/doctor_service.go`、`internal/app/repair_service.go`、`internal/adapter/inbound/cli/root.go`
- 测试：`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/adapter/inbound/cli/wire_skill_cli_test.go`、`internal/app/repair_service_test.go`

**接口**：
- 消费：T01 的 `port.{ErrUninstallInProgress,DataExclusiveLease,UninstallHostStore,HostUninstallOptions,HostDependencySnapshot,WireStateInfo,HostUninstallResult,SkillSyncResult,WireOptions,WireResult,HostWireStatus,HostCheck}`、`paths.{TryAcquireSharedLock,AcquireDataExclusiveLease,LifecycleDataLockPath}`、`app.RedactRepairReport`
- 产出：
  - `settings.WireStateRecord` 增量字段：`SkillPath, SkillSHA256, SkillLastStatus, SkillLastError string`、`SkillManaged, SkillOptOut bool`；无锁 `readWireStateReadOnly`、锁控 `mergeWireState`、`removeWireState(host) error`、5 规则 `computeWireStateDrift`（第 3 规则：`rec.SkillManaged && !rec.SkillOptOut && live.SkillStatus != "installed_managed"`）
  - `settings.piOriginalEntry{Index int \`json:"index"\`; Raw json.RawMessage \`json:"raw"\`}` 与 `settings.piWireRecord` 增量字段：`Action string`、`OriginalEntries []piOriginalEntry`（先写 `pi-wire.json` 再写 `settings.json`；复用既有非受管源时不丢弃多条并存源；重复 `wire` 无论快照是否为空均无条件继承首次动作与快照；全链路保留原始尾随空格本地路径）
  - `settings/pi_extract.go`：升级/清理 `pi-package.prev/` 与旧 staging 改用 `.manifest.json` 归属叶清理与自底向上空目录删除（绝不 `os.RemoveAll` 误删用户额外文件）
  - 真实结构体 `settings.codexProviderBackup`（`codex_settings.go:28-37`）增量字段：`PreviousProviderRaw string`、`ProviderPending bool`、`MCPPending bool`；`applyCodexUnwireEdits` 增 `removeProvider bool` 与行内父表嵌套提取/替换/删除及 `BurntSushi/toml` 语义回读校验
  - `settings.WithWriteAtomicHook(fn func(target string, data []byte) error)`（跨平台确定性注入写错钩子，Windows CI 与 root 环境全执行不依赖 POSIX chmod）
  - `settings.JSONSettingsStore` 实现 `port.UninstallHostStore`（加 `var _ port.UninstallHostStore = (*JSONSettingsStore)(nil)`）：`InspectHostDependencies`（含独立 `ResolvedSettingsTarget`/`ResolvedHooksTarget` 区分缺失叶与断链 symlink、`PluginEnabled`/`PiRestoreAction`/`PendingRestoreDigests`/`ObservedPackageDigests`）、`InspectWireState`、`UnwireForUninstall(host, opts)`（校验 `opts.DataLease`、先检测规范路径碰撞、经 `os.OpenRoot` + `root.Stat(".")` + `os.SameFile` 钉住目录句柄提交、支持 `DeferBackupRemoval`）、`FinalizeHostUninstall(host, lease)`、`EnsureManagedSkillOnly`；普通写入口全程持 `<DataDir>/lifecycle-data.flock`（`LOCK_SH`）
  - `app.RepairService`：独立 action ID `host.<h>.skill` + 后检校验 + 宿主已绑路径优先 + `RedactRepairReport`
  - CLI：`agent-hud wire --host <h> [--package-dir <path>] [--replace] [--no-skill]`（stderr 输出脱敏非致命 Skill 告警）

- [x] **步骤 1：写入可编译桩与失败测试**
  - 先在 `settings/wire_state.go`（新增 6 字段）、`settings/pi_settings.go`（`piOriginalEntry` 与 `piWireRecord` 新字段）、`settings/codex_settings.go`（真实结构体 `codexProviderBackup` 新增 `PreviousProviderRaw`/`ProviderPending`/`MCPPending`）、`settings/skills_settings.go`、`settings/uninstall_host.go` 及 `settings/json_settings.go`（`WithWriteAtomicHook`）写入最小可编译声明与方法桩，并将调用 `cli.NewRunner(deps).Run(...)` 的测试单独置于 `internal/adapter/inbound/cli/wire_skill_cli_test.go`（零测试导入环），确保测试编译通过并命中目标断言失败（**有效红**）。
  - 编写测试：
    - `internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`：
      - `TestManagedSkillProtectsSymlinkParentSymlinkAndUnregisteredSameContent`：Scenario 1（Claude 文件 symlink、Agy 父目录 symlink、Codex 未登记同内容普通文件 → `WireWithOptions` 返 `foreign_preserved`、`EnsureManagedSkillOnly` 跳过、`UnwireForUninstall` 持真实 `paths.AcquireDataExclusiveLease(env)` 无自冲突执行且均原样保留；只读 `Inspect`/`InspectWireState` 零目录/零锁创建）。
      - `TestManagedSkillOptOutNoDriftUpgradeRollbackAndPiRecoveryStateMachine`：Scenario 2（(a) Claude 已装受管 Skill 后 `--no-skill` 记 `skillOptOut=true` 且 **`wireStateDrift==false`**、`doctor --fix` 跳过、再次普通 `wire` 清除 `skillOptOut` 重装；(b) Codex 升级通过跨平台 `WithWriteAtomicHook` 注入 Skill 写错保留 `skillManaged=true` + 旧 `skillSha256`、`WithWriteAtomicHook` 令升级/新建写 `wire-state` 失败精确回滚 `SKILL.md`、解除故障后经真实 `app.RepairService.Repair` 产生 `host.codex.skill=="fixed"` 更新；(c) Pi 六组场景：(1) `[A, unrelated, B, A]` 多条自定义项（含对象过滤、重复项与尾随空格目录 `/real/ws `）经两次 `wire` 仍继承首次快照并按原索引原位恢复，且验证 **`pi-wire.json` 先于 `settings.json` 写盘**（注入 `settings.json` 写错时 `pi-wire.json` 回滚）以及后续 `Inspect`/`UnwireForUninstall` 全链路严格区分 `/real/ws ` 与 `/real/ws`；(2) 首次 `added`/`migrated_legacy_npm`（空快照）经二次 `wire` 换源后仍继承首次动作、卸载清空且绝不恢复失效 `npm:agent-hud`；(3) **混合状态防重复**：`pi-wire.json` 仍在且实时 `packages[]` 已含部分/全部原始项 + 额外受管项时调用 `UnwireForUninstall("pi", opts)`，断言原始项零重复插入且额外受管项被清除；(4) **`[A, unrelated, B, A]` 中途重绑零丢失**：`UnwireForUninstall("pi", opts{DeferBackupRemoval:true})` 恢复 `[A, unrelated, B, A]` 并留存 `backups/pi-wire.json`；随后外部执行普通 `wire --host pi`（既测无 override 保留多条并存源，也测带显式 `--package-dir` 替换），再执行 `--resume` 调用 `UnwireForUninstall("pi", opts)` 断言完整恢复 **`[A, unrelated, B, A]` 零丢失零重复**，调用 `FinalizeHostUninstall("pi", lease)` 后 `backups/pi-wire.json` 被安全删除；(5) **受保护计数未满足 fail-closed**：手工删掉 `backups/pi-wire.json` 且实时 `packages[]` 缺失受保护条目时 `UnwireForUninstall("pi", opts)` 必返 `Status=="failed"` 拒绝完成；(6) 空 `ExpectedRestoredDigests` 绝不误判未清理状态为已完成；(d) **`EnsureEmbeddedPiPackage` 升级保留用户额外文件**：在 `pi-package/` 写入 `user-extra.txt` 后触发版本升级，验证 `pi-package.prev/` 清理后 `user-extra.txt` 未被递归误删；(e) 排他持真实 `paths.AcquireDataExclusiveLease(env)` 时：`WireWithOptions`/`Unwire`/`EnsureManagedSkillOnly`/`EnsureEmbeddedPiPackage` 均返 `port.ErrUninstallInProgress`，而传入该真实 `DataLease` 的 `UnwireForUninstall` 零自冲突成功，传 nil 或错 `DataDir` 的 `DataLease` 立即 fail-closed 拒绝）。
      - `TestAgyUnwireStage2WriteFailureCanonicalAliasCollisionAndRollback`：MODIFIED `unwire` Scenario（(1) `WithWriteAtomicHook` 令 `settings.json` 先成功、`hooks.json` 失败，断言 `Unwire("agy")` 返回错误且 `settings.json` 字节级恢复、备份与 `wire-state` 均保留；另测 `hooks.json` 非 `ENOENT` 读错不吞错；(2) **规范路径别名碰撞自冲突防护**：设置 `ANTIGRAVITY_HOOKS_PATH` 直接或经符号链接解析至 Agy `settings.json`，验证 `WireWithOptions`/`Unwire`/`UnwireForUninstall` 立即 fail-closed 返回碰撞错误而非非重入锁超时）。
      - `TestCodexWireReplaceUninstallFullProviderRoundTripAndInlineParentTable`：真实 `wire [--replace] → unwire/UnwireForUninstall` 往返：(1) 原 `status_line_provider = "default"`；(2) **行内父表 `tui = { status_line_provider = "default", theme = "dark" }` 与 `tui = { status_line_provider = { server = "other", tool = "x", extra = 1 }, theme = "dark" }`**（验证 `wire` 零重复键、`BurntSushi/toml` 语法与语义双重合法、`unwire` 精准恢复/删除嵌套键且保 `theme = "dark"`）；(3) 原 provider 缺失；(4) 带附加字段的第三方 provider 表；(5) `unknown` 非标准 provider 值（经真实结构体 `codexProviderBackup.PreviousProviderRaw` 完整往返）；(6) 绑定后第三方接管 provider 且 `tui_extensions_statusline = true` 时 `UnwireForUninstall` 仅消费自有 MCP 并保留第三方 provider、`feature` 及未消费 provider 备份字段；(7) Agy 第三方 `statusLine` + `"orca-status"` 保留与自有 Hook 剥离；(8) `ConflictDigest` 在 Agy Hooks、Codex provider/远程 MCP、未知非空对象发生变更时精准变化并阻断不匹配的 `RequireConflictDigestMatch`。
      - `TestInspectHostDependenciesSnapshotPiCodexPluginAndCanonicalHooks`：覆盖 Agy/Codex/Pi（`Wired=false` 文件依赖）、**Codex 启用 `plugins."agent-hud@..."` 且裸 `agent-hud` 解析到稳定路径或歧义时 `PluginEnabled=true, ReferencesManagedBinary=true`**、Pi 自定义包隐式 `ReferencesManagedBinary=true`、真缺失宿主文件溯源已存在祖先目录成功（`ProbeComplete=true`）而断链 symlink 解析失败 fail-closed（`ProbeComplete=false`）、以及独立验证 `ResolvedSettingsTarget` 与 **`ResolvedHooksTarget`** 跟随符号链接身份，全程零锁创建。
    - `internal/adapter/inbound/cli/wire_skill_cli_test.go`：
      - `TestCLIWireSkillWriteFailureKeepsPrimaryWireAndWarnsStderr`：MODIFIED `wire` Scenario（跨平台主用例构造注入了 `settings.WithWriteAtomicHook` 的 `cli.Deps`，经 **`cli.NewRunner(injectedDeps).Run(...)`** 执行 `wire --host claude`，断言退出码 `0`、主配置与 Hooks 正常写入、stderr 输出脱敏非致命 Skill 告警、`wire-state` 记 `skillManaged=false, skillLastStatus="error"`；另附 `if runtime.GOOS != "windows" && os.Geteuid() != 0` 保护的 `cli.Run` + POSIX `0500` 只读目录子测试验证真实文件系统权限错）。
    - `internal/app/repair_service_test.go`：
      - `TestDoctorAllFiveSemanticDriftRulesAndIndependentSkillRepair`：MODIFIED `doctor [--fix]` Scenario（逐条独立验证 5 条 `WireStateDrift` 规则的正反例——含修改无关字段 `false`、`--no-skill` `false`、主槽位失配 `true`、缺 Hooks `true`、受管 Skill 被外改 `true`、命令变更 `true`、Pi 源移除 `true`；验证 Agy 自定义有效路径 `/custom/bin/agent-hud` 经首次 `doctor --fix` 同时产生 `host.agy.hooks=="fixed"` 与 `host.agy.skill=="fixed"`、二次全 `skipped`）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli ./internal/app -run "TestManagedSkill|TestAgyUnwireStage2WriteFailure|TestCodexWireReplaceUninstall|TestInspectHostDependencies|TestCLIWireSkillWriteFailure|TestDoctorAllFiveSemanticDriftRules"`
  预期：编译通过（零循环依赖），全部新增测试在目标断言处失败（**有效红**）。

- [x] **步骤 3：最小实现**
  - 更新 `wire_state.go`（6 字段、无锁 `readWireStateReadOnly`、锁控 `mergeWireState`、`removeWireState` 返错、5 规则 `computeWireStateDrift`）。
  - 实现 `skills_settings.go`（锁序 + 规范碰撞检测 + `os.OpenRoot`/`root.Stat(".")`/`os.SameFile` + 三态分类 + 新建/升级写 `wire-state` 失败回滚 `SKILL.md` + `EnsureManagedSkillOnly`）。
  - 实现 `uninstall_host.go`（区分缺失叶与断链 symlink 的 `resolveCanonicalTarget`、规范路径碰撞拒绝、`InspectHostDependencies` 含 Codex 插件/Pi 隐式依赖及独立 `ResolvedSettingsTarget`/`ResolvedHooksTarget`、`UnwireForUninstall(host, opts)` 校验 `opts.DataLease` 绝不重取 `LOCK_SH`、经 `os.OpenRoot` + `os.SameFile` 钉住目录句柄提交、支持 `DeferBackupRemoval` 与 Pi 幂等多重集及未满足计数 fail-closed、`FinalizeHostUninstall(host, lease)`、Agy 双文件读后提交与回滚）。
  - 更新 `json_settings.go`、`hooks_settings.go`、`codex_settings.go`（真实结构体 `codexProviderBackup` + `PreviousProviderRaw` + 独立消费 + `removeProvider bool` + 行内父表嵌套提取/替换/删除及 `BurntSushi/toml` 语义校验）、`pi_settings.go`（全链路保尾随空格本地路径、先写 `pi-wire.json` 再写 `settings.json`、保留并存非受管用户源、无条件首次动作/快照继承、幂等多重集恢复）、`pi_extract.go`（`lifecycle-data.flock` `LOCK_SH` + 归属叶清理替代 `os.RemoveAll`）、`app/doctor_service.go`、`app/repair_service.go`（独立 `host.<h>.skill` + `RedactRepairReport`）、`cli/root.go`（`wire --no-skill` + stderr 告警）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli ./internal/app -run "TestManagedSkill|TestAgyUnwireStage2WriteFailure|TestCodexWireReplaceUninstall|TestInspectHostDependencies|TestCLIWireSkillWriteFailure|TestDoctorAllFiveSemanticDriftRules|TestThreeStateOwnership|TestClaudeAndAgyHooks|TestReview|TestCodex|TestPi|TestDoctor|TestRepairService|TestCLIDoctorFixJSONExitCodes" && go vet ./...`
  预期：全部目标与受影响测试全绿，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T03): add canonical alias guard, Pi deferred backup multiset replay, OpenRoot pinning, and manifest leaf extract"`

红转绿记录：先行红绿 | `TestManagedSkillProtectsSymlinkParentSymlinkAndUnregisteredSameContent`, `TestManagedSkillOptOutNoDriftUpgradeRollbackAndPiRecoveryStateMachine`, `TestAgyUnwireStage2WriteFailureCanonicalAliasCollisionAndRollback`, `TestCodexWireReplaceUninstallFullProviderRoundTripAndInlineParentTable`, `TestInspectHostDependenciesSnapshotPiCodexPluginAndCanonicalHooks`, `TestCLIWireSkillWriteFailureKeepsPrimaryWireAndWarnsStderr`, `TestDoctorAllFiveSemanticDriftRulesAndIndependentSkillRepair` | 红：3 包编译通过零循环依赖，15 failed（1 passed 为既有 `absent_provider` 子用例），全部新用例命中目标断言 | 绿：85 passed in 3 packages（`-race`，含既有 `TestThreeStateOwnership`/`TestClaudeAndAgyHooks`/`TestReview`/`TestCodex`/`TestPi`/`TestDoctor`/`TestRepairService`/`TestCLIDoctorFixJSONExitCodes`）+ `TestASTArchitectureBoundaries` 通过 + `go vet ./...` 与 `GOOS=windows GOARCH=amd64 go vet` 零告警

---

### 任务 4：事务级数据租约无头初始化服务与 CLI（`agent-hud init --detect/--apply`）

**交付与验证**：落地 `app.InitService` 与 `agent-hud init --detect/--apply [--json]`，打通无 TTY 下的完整初始化闭环（零锁只读探测、显式目标第三方冲突预检零写入退出码 `3`、默认 `--hosts detected` 跳过第三方、**预检通过后即获取单次事务级 `binInstaller.AcquireDataSharedLock(req.Env)` 贯穿 `InstallToStable`（含 `--no-install-binary`）至最终宿主接线防并发卸载趁隙删二进制**、原子安装稳定二进制并写 `.agent-hud-managed.json`、无条件拒绝源码仓重叠目录、`--no-install-binary` 可识别名回退与发行包文件名拒绝、预检直接读未脱敏 `settingsStore.Inspect` 捕获全槽位 `ConflictDigest` 与全局 `preCheckConfigSHA`（显式 `--expected-sha256` 即使无配置标志亦核验）、并发修改或槽位篡改绝不覆写并标剩余宿主 `status="not_executed"`、`lifecycle-data.flock` 排他锁阻断、递归脱敏输出与只读后置校验）。对应 ADDED Requirement「无头初始化探测与分步幂等应用（`agent-hud init`）」（全部 6 个 Scenario）。

**文件**：
- 创建：`internal/app/init_service.go`、`internal/adapter/inbound/cli/init_cmd.go`、`internal/adapter/inbound/cli/init_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `init` 子命令、`Deps.Init` 与 `Deps.BinaryInstaller` 装配）
- 测试：`internal/adapter/inbound/cli/init_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T01 的 `port.{InitUseCase,BinaryInstaller,ErrUninstallInProgress}`（含 `BinaryInstaller.AcquireDataSharedLock`）、`app.{RedactInitDetectReport,RedactInitApplyReport}`、`cli.{hasJSONFlag,writeJSONError}`；T02 的 `port.{ConfigLifecycleUseCase,ConfigStore}`；T03 的 `port.HostSettingsStore`（含 `SkipSkill`/`ConflictDigest`/`ExpectedConflictDigest`/`RequireConflictDigestMatch`）与 `port.DoctorUseCase`
- 产出：
  - `app.NewInitService(version string, binInstaller port.BinaryInstaller, cfgStore port.ConfigStore, cfgLifecycle port.ConfigLifecycleUseCase, settingsStore port.HostSettingsStore, doctorSvc port.DoctorUseCase) *InitService`（加 `var _ port.InitUseCase = (*InitService)(nil)`；从 `req.Env` 透传环境至 `binInstaller`）
  - CLI `agent-hud init --detect|--apply [flags] [--json]`

- [x] **步骤 1：写入可编译桩与失败测试**
  - 先新建 `internal/app/init_service.go`、`internal/adapter/inbound/cli/init_cmd.go` 最小可编译桩并在 `cli/root.go` 注册 `init` 路由（恒输出 `{"ok":false,"errorCode":"not_implemented"}` 并返回退出码 `1`），确保所有测试（含期望退出码 `2`/`3` 的负例）均断言具体 `errorCode`、JSON 键与磁盘结果从而命中真实**有效红**。
  - 编写 `internal/adapter/inbound/cli/init_cli_test.go`（1:1 映射 Spec 全部 6 个 Scenario + 事务级数据租约测试，二进制源通过 `paths.NewBinaryManager(paths.WithExecutablePathFn(...))` + `cli.Deps` 注入）：
    - `TestCLIInitDetectReadOnlyBinaryShadowingAndPathGuidance`：Scenario 1（校验原始 `map[string]any` 扁平键、显式布尔、`rawSha256`、6 主题、推荐选择与磁盘零创建/零锁）。
    - `TestCLIInitApplyExplicitForeignConflictZeroWriteExit3`：Scenario 2（退 `3`、`errorCode="foreign_conflict"`、`conflictHosts=["claude"]`，三处配置零改动零锁）。
    - `TestCLIInitApplyDefaultDetectedSkipsForeign`：Scenario 3（省略 `--hosts` 仅绑 Agy、Claude `skipped_foreign`、`conflictHosts=[]`、全局写 `tokyo-night`；重复幂等 `configAction="unchanged"`）。
    - `TestCLIInitApplyInstallsBinaryProvenanceMergesConfigAndSyncsSkill`：Scenario 4（验证原子复制 SHA-256 与 `.agent-hud-managed.json`、全局 `$schema`+注释保留、受管 Skill + `wire-state`、扁平 `binary.pathGuidance` & `binary.wiredBinaryPath`、`postCheck.smokeRenderOk=true`、`~/.zshrc` 未改）。
    - `TestCLIInitApplyNoInstallBinaryFallbackAndReleaseFilenameRejection`：Scenario 5（场景 A `/custom/bin/agent-hud` 退 `0`；场景 B `/downloads/agent-hud-darwin-arm64` 退 `2` `errorCode="validation_error"` 零写盘）。
    - `TestCLIInitInvalidFlagsExplicitSHAAllSlotTamperAndTransactionWideDataLease`：Scenario 6（(a) 缺/同传 `--detect`/`--apply`、`--replace-hosts` 含非目标宿主、非法 `--theme`、损坏配置均退 `2` 校验 `errorCode` 与单行 JSON 错误信封；(b) 省略 `--expected-sha256` 且有配置写时预检后并发修改触发 `config_conflict` 退 `1`，以及无配置标志但显式传过期 `--expected-sha256` 亦触发 `config_conflict` 退 `1`；(c) 分别测试预检授权 `--replace-hosts` 后 Agy Hooks、Codex provider/远程 MCP、未知非空对象发生篡改（`ConflictDigest` 变化）触发 `foreign_conflict` 退 `3` 不覆写且后续宿主 `status="not_executed"`；(d) 排他持有 `lifecycle-data.flock` 触发 `uninstall_in_progress` 退 `1` 零写盘——含 `--no-install-binary` 路径亦立被拦截；(e) **事务级共享租约验证**：在 `InstallToStable` 完成后、宿主 `WireWithOptions` 执行前（经测试 hook 停顿），并发尝试 `paths.AcquireDataExclusiveLease(env)`，断言被 `InitService` 持有的事务级 `LOCK_SH` 立即阻断，防止卸载趁隙删掉刚安装的二进制）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestCLIInit"`
  预期：编译通过，全部 6 组测试因收到 `not_implemented` 而未命中预期 `errorCode`/退出码/结果失败（**有效红**）。

- [x] **步骤 3：最小实现**
  - 实现 `internal/app/init_service.go`：`Detect` 严格零锁只读；`Apply` 先做零锁只读预检（直接调未脱敏 `settingsStore.Inspect` 捕获各授权宿主全槽位 `ConflictDigest`、捕获 `preCheckConfigSHA`、核验显式 `--expected-sha256` 与 `--no-install-binary` 路径文件名、显式目标未授权第三方退 `3`），预检通过后即调用 `binInstaller.AcquireDataSharedLock(req.Env)` 获取并 `defer` 贯穿整个写事务的 `lifecycle-data.flock`（`LOCK_SH`）租约（冲突返 `uninstall_in_progress` 退 `1`；覆盖 `--no-install-binary`），随后分步执行 `InstallToStable` → 全局配置（需要写盘时始终传 `CheckSHA256: true, ExpectedSHA256: preCheckConfigSHA`；已存在且 `!ExplicitConfigFlags` 时跳过记 `unchanged`）→ 逐宿主 `WireWithOptions`（`--replace-hosts` 传 `ExpectedConflictDigest` + `RequireConflictDigestMatch: true`，失败或冲突时标记剩余宿主 `status="not_executed"`）→ 释放共享租约后只读 `DoctorUseCase.Diagnose`，返回前经 `RedactInitApplyReport` 投影并初始化全部空切片为 `[]`。
  - 实现 `internal/adapter/inbound/cli/init_cmd.go` 并在 `cli/root.go` 完成装配。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal -run "TestCLIInit|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部 `TestCLIInit` 与架构测试全绿，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T04): implement InitService with transaction-wide data lease, ConflictDigest pre-check, and headless init CLI"`

红转绿记录：先行红绿 | `TestCLIInitDetectReadOnlyBinaryShadowingAndPathGuidance`, `TestCLIInitApplyExplicitForeignConflictZeroWriteExit3`, `TestCLIInitApplyDefaultDetectedSkipsForeign`, `TestCLIInitApplyInstallsBinaryProvenanceMergesConfigAndSyncsSkill`, `TestCLIInitApplyNoInstallBinaryFallbackAndReleaseFilenameRejection`, `TestCLIInitInvalidFlagsExplicitSHAAllSlotTamperAndTransactionWideDataLease` | 红：编译通过，0 passed / 6 failed（全部命中 `not_implemented` 桩响应） | 绿：12 passed in 3 packages（`-race`，含 6 组 `TestCLIInit` 及子用例与 `TestASTArchitectureBoundaries`）+ `go vet ./...` 零告警

---

### 任务 5：按请求隔离收据 Daemon 关停、全真实缓存写与剪枝屏障、重叠去重域清扫、`SyncService` 冲突映射与 1:1 生产者白名单清理器

**交付与验证**：建立覆盖行内、延迟与周期刷盘全路径的服务级持久化错误追踪与按请求隔离收据——更新 `daemon/protocol.go` 增向后兼容字段 `HelloResponse.InstanceID` 与 `Request.RequestID`（回落 `Request.ID`）；新增并发安全有界 `app.PersistenceErrorTracker`（实现 `port.PersistenceErrorRecorder`）接入 `RenderService`（覆盖行内与 `AsyncCommitQueue` 延迟闭包中的 `CommitCandidate`/`CommitMatchedInvocations`/`SaveArbitrated`/`SaveIfChanged`）、修复 `CostStateStore.AckOutbox` 非 `ENOENT` 读错与 JSON 损坏错不再返回 `nil`、`AsyncCommitQueue`（拒收/panic 传播）、`AsyncSessionSnapshotStore`（后台与 `FlushContext` 写错/超时传播）及 `CostLedger`（`StartPeriodicFlush` 周期刷盘错误上报，且通过 `daemon.ServerConfig.StopPeriodicFlush` 在写关停收据前先显式停止并 join 周期刷盘 goroutine）；新增 `app.RunShutdownCoordinatorWithResult(...) ShutdownReport`（保留 `RunShutdownCoordinator` 兼容）；`daemon.Server.Run` 生成唯一 `InstanceID`，按 `L1b bin/lifecycle-binary.flock (LOCK_SH)` → `L2 lifecycle-cache.flock (LOCK_SH)` → `daemon-start.lock` → `daemon-live.lock` 持锁，退场按「停并 join 周期刷盘 → `connWG` 排空 → `RunShutdownCoordinatorWithResult` → `cleanupSock() error` → 采最终 `PersistenceErrorTracker` 快照并原子写按请求隔离的 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json`（空闲退出写 `daemon-last-shutdown.json`）→ 释 `daemon-live.lock` → 释 `L2` → 释 `L1b` → 退出」顺序执行；`daemon.Controller.ShutdownIfOutdated` 与卸载专用 `Shutdown(ctx, requestID, onBeforeIPC)` 均先持 `L2 lifecycle-cache.flock (LOCK_SH)` 再取 `daemon-upgrade.lock`（离开即释），`Shutdown` 发 IPC 前经 `onBeforeIPC` 落盘锁存并验证同实例隔离收据、`ENOENT`、`daemon-live.lock` 与 `paths.ProbePIDLiveness(pid) == LockDead`（并暴露 `RemoveShutdownReceipt`/`IsPIDDead`）；`mcp.Server` 按 `L1b → L2` 持共享锁（确保同 `DataDir` 异 `XDG_CACHE_HOME` 的活跃 MCP 仍阻断 `--purge-binary`）；`sync.StateStore.TryLock` 持 `L2` 且 `app/sync_service.go` 独立识别 `port.ErrUninstallInProgress` 映射为 `uninstall_in_progress`（退出码 `1`）；`paths.SweepOrphans` 先按规范路径去重重叠根、对多域重叠目录须按 `L1a → L2 → L3` 取全归属域 `LOCK_SH`、强制按域专属模式清扫且对 `.stub-<8hex>` 改用归属叶清理（保用户额外文件且排除未完成日志引用的收据）；全部真实热路径缓存写与剪枝入口（`FileCache.{WriteAtomic,maybePrune,PruneOlderThan}` 且 `PruneOlderThan` 严格限定于 5 个受管 bucket 顶层下的 64-hex JSON 叶文件、永不删 `.flock` 或重叠根；`HookEventStore.{Apply,CommitMatchedInvocations}`；`CostStateStore.{Save,AppendOutbox,AckOutbox,Prune}`；`CostLedger.flushReturningSummary`；`SessionSnapshotStore.SaveIfChanged`；`QuotaSnapshotStore.SaveArbitrated`；`PricingCatalogStore.Save`；`CostResolver.CommitCandidate` 跨步复合成本事务）全部接入 `L2 (LOCK_SH)` 0ms 非阻塞安全降级；落地 `paths.UninstallCleaner`（返回 `DataExclusiveLease`、三锁 `AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive)`、冻结目标 + `os.OpenRoot`/`root.Stat(".")`/`os.SameFile` 钉住目录句柄、1:1 白名单含 `quota-snapshot-claude.json`/`daemon-shutdown-receipt-*.json`/`.stub-<8hex>/{open,xdg-open}` 且不含虚构 `pi-statusline.json`、`pi-package/` 逐文件 `.manifest.json` 校验自底向上删空目录、保守四态二进制归属——源码仓重叠/缺归属/摘要失配均返 `manual_required`、含 `.exe` bootstrap 暂存文件阻断、永不 unlink `*.flock`、Windows 运行占用专属 `manual_required`）。对应 ADDED Requirement「按请求隔离的同实例端到端刷盘可验证无条件安全伴生 Daemon 关停」（2 个 Scenario）及卸载存储与跨进程真互斥边界。

**文件**：
- 创建：`internal/app/persistence_error_tracker.go`、`internal/app/shutdown_coordinator_test.go`、`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/outbound/storage/cache/lifecycle_barrier_test.go`、`internal/adapter/outbound/pricing/catalog_store_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/adapter/outbound/sync/state_store_test.go`
- 修改：`internal/app/shutdown_coordinator.go`、`internal/app/async_commit_queue.go`、`internal/app/render_service.go`、`internal/app/cost_resolver.go`、`internal/app/cost_resolver_test.go`、`internal/app/sync_service.go`、`internal/app/sync_service_test.go`、`internal/adapter/outbound/storage/cache/session_snapshot_async.go`、`internal/adapter/outbound/storage/cache/file_cache.go`、`internal/adapter/outbound/storage/cache/hook_store.go`、`internal/adapter/outbound/storage/cache/cost_state.go`、`internal/adapter/outbound/storage/cache/session_snapshot.go`、`internal/adapter/outbound/storage/cache/ledger.go`、`internal/adapter/outbound/storage/cache/quota_snapshot.go`、`internal/adapter/outbound/pricing/catalog_store.go`、`internal/adapter/outbound/storage/paths/sweeper.go`、`internal/adapter/outbound/sync/state_store.go`、`internal/adapter/inbound/daemon/protocol.go`、`internal/adapter/inbound/daemon/server.go`、`internal/adapter/inbound/daemon/transport_unix.go`、`internal/adapter/inbound/daemon/transport_windows.go`、`internal/adapter/inbound/daemon/shutdown.go`、`internal/adapter/inbound/mcp/server.go`、`internal/adapter/inbound/cli/root.go`（装配 `PersistenceErrorTracker`、`CacheLeaseAcquirer` 与 `StopPeriodicFlush` 钩子）
- 测试：`internal/app/shutdown_coordinator_test.go`、`internal/app/cost_resolver_test.go`、`internal/app/sync_service_test.go`、`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/inbound/daemon/shutdown_test.go`、`internal/adapter/inbound/mcp/phase2_winning_gate_test.go`、`internal/adapter/outbound/storage/cache/lifecycle_barrier_test.go`、`internal/adapter/outbound/pricing/catalog_store_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/adapter/outbound/sync/state_store_test.go`

**接口**：
- 消费：T01 的 `port.{ErrUninstallInProgress,DataExclusiveLease,CacheLeaseAcquirer,PersistenceErrorRecorder,DaemonTargetInfo,DaemonShutdownController,DaemonShutdownResult,DaemonShutdownReceipt,UninstallFileCleaner,UninstallJournal,UninstallJournalTargets,PurgeTargetInventory,PurgeOptions,PurgeStepResult}`、`paths.{TryAcquireSharedLock,TryAcquireFileLock,AcquireDataExclusiveLease,ProbePIDLiveness,IsRepoOverlapDir,Lifecycle*LockPath}`
- 产出：
  - `internal/adapter/inbound/daemon/protocol.go`：`HelloResponse.InstanceID string \`json:"instanceId,omitempty"\``、`Request.RequestID string \`json:"requestId,omitempty"\``（向后兼容，回落 `Request.ID`）
  - `internal/app/persistence_error_tracker.go`：`NewPersistenceErrorTracker(maxEntries int) *PersistenceErrorTracker`（实现 `port.PersistenceErrorRecorder`）
  - `internal/app/shutdown_coordinator.go`：`ShutdownStageReport`、`ShutdownReport`、`RunShutdownCoordinatorWithResult(totalBudget time.Duration, stopSWR, drainQueues, flushLedger port.Flusher, nowFn func() time.Time) ShutdownReport`
  - `app.RenderService`、`app.CostResolver`、`cache.CostStateStore.AckOutbox`、`cache.CostLedger.StartPeriodicFlush`：全链路错误传播至 `PersistenceErrorRecorder`（含行内与延迟闭包、`CommitMatchedInvocations`、`AckOutbox` 非 `ENOENT`/损坏错、周期刷盘错）与 `CacheLeaseAcquirer` 跨步复合成本租约；`app.AsyncCommitQueue` 记录拒收/panic 并于 `FlushContext` 返回；`cache.AsyncSessionSnapshotStore` 记录后台与 `FlushContext` `SaveIfChanged` 写错/超时
  - `daemon.Server.Run` 生成 `InstanceID`、接 `StopPeriodicFlush func()` 钩子、按 `L1b bin/lifecycle-binary.flock → L2 lifecycle-cache.flock → daemon-start.lock → daemon-live.lock` 持锁，退场按「停并 join 周期刷盘 → `connWG` 排空 → `RunShutdownCoordinatorWithResult` → `cleanupSock() error` → 原子写 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json`（空闲写 `daemon-last-shutdown.json`）→ 释 `daemon-live.lock` → 释 `L2` → 释 `L1b` → 退出」
  - `daemon.Controller` 实现 `port.DaemonShutdownController`（`Shutdown(ctx, requestID, onBeforeIPC)` 持 `L2 LOCK_SH → daemon-upgrade.lock` 离开即释、`InspectLastShutdownReceipt(requestID, expectedInstanceID)`、`RemoveShutdownReceipt(requestID)`、`IsPIDDead(pid)`；加 `var _ port.DaemonShutdownController = (*Controller)(nil)`）；`ShutdownIfOutdated` 先持 `L2 (LOCK_SH)` 再取 `daemon-upgrade.lock`
  - `mcp.Server` 按 `L1b → L2` 全程持共享锁；`sync.StateStore.TryLock` 持 `L2` 且 `app.SyncService` 独立映射 `ErrUninstallInProgress` 为 `uninstall_in_progress`；`paths.SweepOrphans` 重叠去重 + 多域同持 `L1a → L2 → L3` + 域专属清扫 + `.stub-<8hex>` 叶清理；全部真实热路径缓存写与剪枝方法（`FileCache.{WriteAtomic,maybePrune,PruneOlderThan}` 限 5 bucket 64-hex JSON 且永不删 `.flock`、`HookEventStore.{Apply,CommitMatchedInvocations}`、`CostStateStore.{Save,AppendOutbox,AckOutbox,Prune}`、`CostLedger.flushReturningSummary`、`SessionSnapshotStore.SaveIfChanged`、`QuotaSnapshotStore.SaveArbitrated`、`PricingCatalogStore.Save`）0ms 非阻塞安全降级
  - `paths.NewUninstallCleaner(env map[string]string, opts ...UninstallCleanerOption) *UninstallCleaner`（支持 `WithRemoveFileFn` 与 `WithRunningExeLockedPredicate`；实现 `port.UninstallFileCleaner`，加 `var _ port.UninstallFileCleaner = (*UninstallCleaner)(nil)`）

- [x] **步骤 1：写入可编译桩与失败测试**
  - 先在 `app/persistence_error_tracker.go`、`app/shutdown_coordinator.go`、`daemon/protocol.go`、`daemon/shutdown.go` 与 `paths/uninstall_cleaner.go` 写入最小可编译声明与方法桩；将各缓存写入者的 `lifecycle-cache.flock` 屏障测试放于 `internal/adapter/outbound/storage/cache/lifecycle_barrier_test.go`、`internal/adapter/outbound/pricing/catalog_store_test.go`、`internal/app/cost_resolver_test.go` 与 `internal/adapter/outbound/sync/state_store_test.go`（零测试导入环），确保所有包编译通过并命中目标断言失败（**有效红**）。
  - 编写测试：
    - `internal/app/shutdown_coordinator_test.go`：
      - `TestRunShutdownCoordinatorWithResultAndPersistenceErrorTracker`：验证真实 `AsyncCommitQueue` 拒收/任务 panic、队列超时、阶段错误与 `PersistenceErrorTracker` 并发有界记录均令报告失败，同时保留正常 450ms 内成功语义。
    - `internal/app/cost_resolver_test.go`：
      - `TestCostResolverCompoundCommitHoldsCacheLeaseAndRecordsInlineSaveAckErrors`：验证 `CommitCandidate` 跨越 `CostStateStore.Save → ApplyOutboxBatch → AckOutbox` 持单次 `CacheLeaseAcquirer` 租约（被 `LOCK_EX` 阻断时跳过落盘），并验证 `Save` 写错与 **`AckOutbox` 损坏 JSON / 非 `ENOENT` 读错**均返错并被记入 `PersistenceErrorRecorder`。
    - `internal/app/sync_service_test.go`：
      - `TestSyncServiceMapsErrUninstallInProgressIndependentlyFromAlreadyRunning`：验证 `stateStore.TryLock` 返回 `port.ErrUninstallInProgress` 时 `SyncService` 输出 `Status=="failed"`, `Reason=="uninstall_in_progress"`, `Error=="uninstall_in_progress"`（区别于普通并发 `already_running` 与 `lock_error`）。
    - `internal/adapter/inbound/daemon/unconditional_shutdown_test.go`：
      - 显式创建子进程测试助手 `TestHelperDaemonProcess`（受测试专用 `AGENT_HUD_TEST_HELPER_DAEMON=1` 门控，父测试在独立 goroutine 中**并发调用 `cmd.Wait()` 回收子进程**杜绝 POSIX 僵尸 PID 干扰 `ProbePIDLiveness`）。
      - `TestUnconditionalShutdownSubprocessEndToEndFlushReceiptAndFailureModes`：Scenario 1（运行同版本与 `"dev"` 版本独立子进程 `daemon.Server`，分别验证：(a) 正常延迟 150ms 刷盘 → `onBeforeIPC` 收到有效 `(PID > 0, InstanceID != "")`、返回 `Action=="shutdown"`, `Method=="ipc_shutdown"`、按请求隔离的 `<CacheDir>/daemon-shutdown-receipt-<requestID>.json` 匹配 `requestID && instanceID && pid` 且 `ok==true && !timedOut && !panicked && len(persistenceErrors)==0`、`daemon-live.lock` / `L2` / `L1b` 均已释放、socket `ENOENT`、`IsPIDDead(pid) == true`；(b) **真实 `RenderWithMeta` 行内与延迟闭包路径注入 `CostStateStore.Save` / `AckOutbox` 损坏 JSON / `HookEventStore.CommitMatchedInvocations` 失败** → 收据 `ok==false && len(persistenceErrors) > 0`、`Shutdown` 返 `failed`；(c) **`CostLedger` 周期刷盘错误且退场前 stop/join 周期刷盘后再写收据** → 捕获周期刷盘错误、`Shutdown` 返 `failed`；(d) 真实 `AsyncCommitQueue` 拒收与任务 panic → `failed`；(e) 真实 `AsyncSessionSnapshotStore` `SaveIfChanged` 写错 → `failed`；(f) 挂起连接导致 `connWG` 排空超时 → `failed`；(g) `cleanupSock` 失败 → `failed`；(h) `SIGKILL` 异常退出无收据 → `failed`；(i) `onBeforeIPC` 返错时绝不发送 IPC、Daemon 保持存活；(j) 排他持有 `lifecycle-cache.flock` 阻断 `daemon.Server.Run` 启动、`ShutdownIfOutdated` 与卸载 `Shutdown` 返回失败且不创建 `daemon-upgrade.lock`）。
      - `TestUnconditionalShutdownStaleSocketLegacyV1DialErrorAndNonDaemonFailClosed`：Scenario 2（(a) 死 socket 且无活 `daemon-live.lock` → `removed_stale_socket`；(b) 无 socket 无活锁 → `not_running`；(c) 拨号权限错/超时 → `failed`；(d) 无 `shutdown` 能力的 legacy v1 端点（含 POSIX 与 Windows）与非 daemon 端点 → 返 `failed`, `reason="legacy_v1_no_flush_receipt"` 阻断 Phase B）。
    - `internal/adapter/outbound/storage/cache/lifecycle_barrier_test.go` & `internal/adapter/outbound/pricing/catalog_store_test.go`：
      - `TestAllDirectCacheWritersAndPrunersRespectExclusiveLifecycleCacheFlockAndProtectFlockFiles`：在排他持有 `<CacheDir>/lifecycle-cache.flock`（`LOCK_EX`）下逐一调用全部真实缓存落盘与剪枝入口——**`FileCache.WriteAtomic`、`FileCache.PruneOlderThan`、`HookEventStore.Apply`、`HookEventStore.CommitMatchedInvocations`、`CostStateStore.Save`、`CostStateStore.AppendOutbox`、`CostStateStore.AckOutbox`、`CostStateStore.Prune`、`CostLedger.Flush`/`ApplyOutboxBatch`/`RecordAndSummarize`（`ledger.go`）、`SessionSnapshotStore.SaveIfChanged`（含 `.hmac.key`）、`QuotaSnapshotStore.SaveArbitrated` 与 `PricingCatalogStore.Save`**——断言 0ms 安全跳过落盘/剪枝、磁盘零新建/零修改；释放 `LOCK_EX` 后验证恢复正常落盘，且验证 **`FileCache.PruneOlderThan` 仅清理 5 个受管 bucket 顶层下的过期 64-hex JSON，绝不删除嵌套在 `buckets/` 内的老化 `lifecycle-data.flock` 或非 64-hex 用户文件**。
    - `internal/adapter/outbound/sync/state_store_test.go`：
      - `TestSyncStateStoreSharedLifecycleFlockBlocksConcurrentExclusivePurge`：验证真实跨写入者并发交错（含不同 `DataDir` 共享 `CacheDir` 场景）。
    - `internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`：
      - `TestUninstallCleanerProducerWhitelistManifestConservativeProvenanceAndOverlapSweep`：验证 `AcquireDataExclusiveLock` 返回 `DataExclusiveLease` 与 `AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive)` 四锁互斥（含 **共享 `DataDir` 但不同 `XDG_CACHE_HOME` 下 `L1b bin/lifecycle-binary.flock` 互斥**，以及 **`SweepOrphans` 在 `ConfigDir == CacheDir` 且 `L2` 排他锁定时绝不由配置域误清缓存文件**、并对老化 `.stub-<8hex>` 仅做叶清理保留 `user-extra`）；验证 1:1 真实生产者白名单：清理 `quota-snapshot-claude.json`、`daemon-shutdown-receipt-<hex>.json` 与 `.stub-<8hex>/{open,xdg-open}`（保留 `.stub-<8hex>/user-extra` 不删非空 stub 目录），**完整保留 `backups/pi-statusline.json`**、全部用户同前缀文件（`daily-cost-notes.json.bak`、`pricing-catalog.json.keep`、`quota-notes.json`、`quota-snapshot-notes.json`、`config.mybackup.jsonc`、`buckets/git/user.txt`、`sessions/my.json`、`locales/custom.json`）及 0 字节 `*.flock` 哨兵；验证 `pi-package/` 按 `.manifest.json` 逐文件摘要校验仅删清单登记文件，**保留手工放入的 `pi-package/user-extra.txt` 并仅自底向上删空子目录**；验证 `PurgeTarget` 提交前复核 `FrozenTargets` + `os.OpenRoot`/`root.Stat(".")`/`os.SameFile` 钉住目录身份与逐级父目录 symlink 拒绝；验证活 `.lock`（`LockAlive`/`LockUnknown`）与在用 `.flock` 均返 `Status=="failed"`；验证 **`purge.binary` 保守归属四态**：(1) 有效且 `sha256` 匹配 `.agent-hud-managed.json`（非源码仓）正常删除；(2) `<DataDir>` 含 `go.mod`/`.git`/`Makefile` 时即便有匹配归属亦无条件返 `manual_required`；(3) **缺少 `.agent-hud-managed.json`（未标记旧安装）返 `manual_required` 保留二进制**；(4) **`.agent-hud-managed.json` 损坏或 `sha256` 失配返 `manual_required` 保留二进制**；(5) 遇活跃 `bin/agent-hud.lock`、`.agent-hud.dl.123` 或 Windows `.agent-hud.tmp.123.exe` 均返 `failed`；验证 XDG 完全重合与嵌套保护及空 `DataDir` fail-closed。
      - `TestUninstallCleanerDistinguishesWindowsRunningLockFromGenericPermissionError`：通过 `WithRemoveFileFn` 与 `WithRunningExeLockedPredicate` 跨平台验证确认的 Windows 运行占用返 `Status=="manual_required"`，普通权限错返 `Status=="failed"`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/pricing ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/sync -run "TestRunShutdownCoordinatorWithResult|TestCostResolverCompoundCommit|TestSyncServiceMapsErrUninstallInProgress|TestUnconditionalShutdown|TestAllDirectCacheWriters|TestUninstallCleaner|TestSyncStateStoreSharedLifecycleFlock"`
  预期：编译通过（零循环依赖），全部新增测试在目标断言处失败（**有效红**）。

- [x] **步骤 3：最小实现**
  - 实现 `app/persistence_error_tracker.go`、`app/shutdown_coordinator.go`、`app/async_commit_queue.go`、`app/render_service.go`（行内及延迟闭包含 `CommitMatchedInvocations` 全部上报 `PersistenceErrorTracker`）、`app/cost_resolver.go`（`CacheLeaseAcquirer` 复合租约 + 上报错误）、`app/sync_service.go`（独立映射 `port.ErrUninstallInProgress` → `uninstall_in_progress`）、`cache/cost_state.go`（修复 `AckOutbox` 非 `ENOENT` 读错与 JSON 损坏错返回错误 + `Prune` 持 `L2 LOCK_SH`）、`cache/session_snapshot_async.go`。
  - 更新 `daemon/protocol.go`（`HelloResponse.InstanceID`/`Request.RequestID`）、`daemon/server.go`、`daemon/transport_{unix,windows}.go`（`InstanceID`、`StopPeriodicFlush` 钩子、严格 `L1b → L2 → daemon-start → daemon-live` 持锁、退场先 stop/join 周期刷盘再写按请求隔离的 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json` 后依次释 `daemon-live.lock` → `L2` → `L1b` 再退出）、`daemon/shutdown.go`（`ShutdownIfOutdated` 与卸载 `Shutdown` 均先持 `L2 LOCK_SH` 再取 `daemon-upgrade.lock` 并在离开时释放；实现 `InspectLastShutdownReceipt`/`RemoveShutdownReceipt`/`IsPIDDead`）及 `cli/root.go` 装配。
  - 接入共享锁：`mcp/server.go` 全程按 `L1b → L2` 持锁；`sync/state_store.go` 持 `L2`；`paths/sweeper.go` 重叠根去重 + `L1a → L2 → L3` 全归属域持锁 + 域专属模式 + `.stub-<8hex>` 归属叶清理（永不删 `*.flock` 与未完成日志引用收据）；全部真实热路径缓存写与剪枝（`cache/file_cache.go` `WriteAtomic`/`maybePrune`/`PruneOlderThan` 限定 5 bucket 64-hex JSON 且永不删 `.flock`、`cache/hook_store.go` `Apply`/`CommitMatchedInvocations`、`cache/cost_state.go` `Save`/`AppendOutbox`/`AckOutbox`/`Prune`、`cache/ledger.go` `flushReturningSummary` + `StartPeriodicFlush` 错误上报、`cache/session_snapshot.go` `SaveIfChanged`、`cache/quota_snapshot.go` `SaveArbitrated`、`pricing/catalog_store.go` `Save`）。
  - 实现 `paths/uninstall_cleaner.go`（`AcquireDataExclusiveLock` 返 `DataExclusiveLease`、`AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive)`、1:1 白名单含 `daemon-shutdown-receipt-*.json`、`pi-package` 逐文件 `.manifest.json` 校验与自底向上空目录删除、保守四态二进制归属、`os.OpenRoot`/`root.Stat(".")`/`os.SameFile` 钉住目录身份、含 `.exe` bootstrap 暂存文件检测、活锁/在用 `.flock` 保护与 Windows 锁定谓词）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/daemon ./internal/adapter/inbound/mcp ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/pricing ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/sync -run "TestRunShutdownCoordinatorWithResult|TestCostResolverCompoundCommit|TestSyncServiceMapsErrUninstallInProgress|TestUnconditionalShutdown|TestDaemonShutdown|TestDaemonLegacyFallback|TestReviewVerifyDaemonArgs|TestMCPWinningGateRejectsExactDeadlineAndDualFullLockStillExitsUnder500ms|TestMCPEOFShutdownCompletesWithin500msUnderLedgerLockContention|TestAllDirectCacheWriters|TestUninstallCleaner|TestSweepOrphans|TestTryAcquireFileLock|TestAcquireFileLock|TestSyncStateStoreSharedLifecycleFlock" && go vet ./...`
  预期：全部目标测试（含 MCP 450ms 退出门禁与 `SweepOrphans` 排除 `.flock` 门禁）全绿，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T05): add per-request daemon receipts, full cache/pruner barriers, binary flock, sync contention mapping, and conservative cleaner"`

红转绿记录：先行红绿 | `TestRunShutdownCoordinatorWithResultAndPersistenceErrorTracker`, `TestCostResolverCompoundCommitHoldsCacheLeaseAndRecordsInlineSaveAckErrors`, `TestSyncServiceMapsErrUninstallInProgressIndependentlyFromAlreadyRunning`, `TestUnconditionalShutdownSubprocessEndToEndFlushReceiptAndFailureModes`, `TestUnconditionalShutdownStaleSocketLegacyV1DialErrorAndNonDaemonFailClosed`, `TestAllDirectCacheWritersAndPrunersRespectExclusiveLifecycleCacheFlockAndProtectFlockFiles`, `TestAllDirectCacheWritersPricingCatalogRespectsExclusiveFlock`, `TestSyncStateStoreSharedLifecycleFlockBlocksConcurrentExclusivePurge`, `TestUninstallCleanerProducerWhitelistManifestConservativeProvenanceAndOverlapSweep`, `TestUninstallCleanerDistinguishesWindowsRunningLockFromGenericPermissionError` | 红：编译通过，6 包 0 passed / 21 failed（`app` 3、`cache` 1、`pricing` 1、`paths` 2、`sync` 1、`daemon` 13，全部命中目标断言/桩失败） | 绿：35 passed in 8 packages（`-race`，含全部新增测试、MCP 450ms 退出门禁、`SweepOrphans` 门禁与 `TestASTArchitectureBoundaries`）+ `go vet ./...` 零告警 + `GOOS=windows GOARCH=amd64 go vet`（`daemon`/`mcp`/`paths`/`cache`）零告警

---

### 任务 6：四锁无环互斥、`--expected-run-id`、`DataExclusiveLease`、发前锁存隔离收据恢复与收尾清理卸载服务与 CLI（`agent-hud uninstall --plan/--apply`）

**交付与验证**：落地 `app.UninstallService` 与 `agent-hud uninstall --plan/--apply [--json]`，严守精确只读无锁预检次序——(1) 校验参数（非 `--resume` 传 `--expected-run-id` 退 `2` `invalid_args`）→ (2) 先只读 `LoadJournal` 确定有效请求（`--resume` 继承 `journal.Request`，**传 `--expected-run-id` 时必校验 `journal.RunID == req.ExpectedRunID` 不匹配退 `2` `resume_run_id_mismatch`**）→ (3) 按有效请求核验 `--confirm-purge` → (4) 按有效宿主集合组装规范 `resolvedTargets`（同时独立冻结 `ResolvedHostSettingsTargets` 与 `ResolvedHostHooksTargets`）并核验 `resume_target_drift` → (5) 只读跨宿主依赖快照检查（含 Pi 与 Codex 已启用插件隐式稳定二进制依赖）——全部通过后再获取 `DataExclusiveLease`（`L1a LOCK_EX`，锁内复核同一 `RunID` 含 `--expected-run-id`/请求/规范目标/依赖）覆盖 Phase A+B，并将 `DataLease`、`DeferBackupRemoval: true`、`FrozenTargets` 与 Pi 恢复受保护多重集显式传入 `UnwireForUninstall`（与真实 T03 零自冲突，且保留 `backups/pi-wire.json` 至整份日志最终收尾由 `FinalizeHostUninstall` 删除）；对 `daemon.shutdown` 通过 `onBeforeIPC` **在发 IPC 前将 `status="in_progress"` + `ShutdownRequestID` + `DaemonInstanceID` + `DaemonInstancePID` + `UnresolvedFlushFailure=true` 持久锁存**，`--resume` 通过按请求隔离的 `InspectLastShutdownReceipt(shutdownRequestId, daemonInstanceId)` + `daemonCtrl.IsPIDDead(pid)`（不让 `app` 直导 `adapter`）校验原实例，绝不以新拉起替换 Daemon B 的收据、`not_running` 或 `removed_stale_socket` 消除旧实例 A 失败，亦不因 B 退出覆盖 A 的合法收据；Phase A 零失败且依赖复核通过（含 Pi 恢复自定义包后的依赖重算）后，按 `needBinaryExclusive = eff.PurgeBinary || eff.PurgeAll`、`needCacheExclusive = eff.PurgeCache || eff.PurgeBinary || eff.PurgePiPackage || eff.PurgeAll`、`needConfigExclusive = eff.PurgeConfig || eff.PurgeAll` 获取 `AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive)`（`L1b → L2 → L3`）顺序执行 Phase B（确保同 `DataDir` 异 `XDG_CACHE_HOME` 的活跃 Codex MCP 亦阻断纯 `--purge-binary`），全部完成后调用 `FinalizeHostUninstall` + `RemoveShutdownReceipt` 再清日志，任一日志写错或 Phase B 硬失败立即停止后续步骤。对应 ADDED Requirement「两阶段四锁无环内核互斥、目录句柄钉住与 `--expected-run-id` 可恢复安全卸载（`agent-hud uninstall --plan/--apply`）」（全部 4 个 Scenario）。

**文件**：
- 创建：`internal/app/uninstall_service.go`、`internal/adapter/inbound/cli/uninstall_cmd.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `uninstall` 子命令与 `Deps.Uninstall` 装配）
- 测试：`internal/adapter/inbound/cli/uninstall_cli_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T01 的 `port.{UninstallUseCase,UninstallRequest,UninstallPlan,UninstallReport,BinaryInspector,DataExclusiveLease,DaemonTargetInfo}`、`app.{RedactUninstallPlan,RedactUninstallReport}`、`cli.{hasJSONFlag,writeJSONError}`；T03 的 `port.{UninstallHostStore,HostUninstallOptions}`；T05 的 `port.{DaemonShutdownController,UninstallFileCleaner}`
- 产出：
  - `app.NewUninstallService(version string, hostStore port.UninstallHostStore, daemonCtrl port.DaemonShutdownController, cleaner port.UninstallFileCleaner, binInspector port.BinaryInspector) *UninstallService`（加 `var _ port.UninstallUseCase = (*UninstallService)(nil)`；从 `req.Env` 透传环境至 `binInspector`）
  - CLI `agent-hud uninstall --plan|--apply [--hosts all|<h1,h2>] [--purge-cache] [--purge-config] [--purge-pi-package] [--purge-binary] [--purge all] [--confirm-purge] [--resume [--expected-run-id <id>]] [--cwd <dir>] [--json]`

- [x] **步骤 1：写入可编译桩与失败测试**
  - 先新建 `internal/app/uninstall_service.go`、`internal/adapter/inbound/cli/uninstall_cmd.go` 最小可编译桩并在 `cli/root.go` 注册 `uninstall` 路由（恒输出 `{"ok":false,"errorCode":"not_implemented"}` 并返回退出码 `1`），确保所有测试（含期望退出码 `2` 的负例）断言具体 `errorCode`、JSON 键与磁盘零写入从而命中真实**有效红**。
  - 编写 `internal/adapter/inbound/cli/uninstall_cli_test.go`（1:1 映射 Spec 全部 4 个 Scenario + `--expected-run-id`、按请求隔离收据防覆盖、异 `CacheDir` 活跃 MCP 阻断、`[A, unrelated, B, A]` Pi 中途重绑恢复与后续清扫/重装保留）：
    - `TestCLIUninstallPlanReadOnlyDependenciesCodexPluginAndWorkspaceNotice`：Scenario 1（Claude 已接线、Codex 启用 `plugins."agent-hud@..."` 且主槽位第三方、Pi 本地包隐式依赖、`cwd` 有 `.agent-hud.jsonc` → `--plan --purge all --json` 退 `0`，原始 `map[string]any` 断言 `requiresConfirmPurge=true`、`hasUnfinishedJournal=false`、`dependencies` 显式含 `resolvedHooksTarget`/`pluginEnabled=true`/`referencesManagedBinary=true`/`pendingRestoreDigests=[]`、`manualFollowups` 含工作区提醒，磁盘零目录/零锁/零日志）。
    - `TestCLIUninstallApplyBlocksPreChecksCodexPluginAndPiZeroLockZeroWrite`：Scenario 2（(1) 缺 `--confirm-purge` 退 `2` `purge_confirmation_required`；(2) Codex 自有 MCP `Wired=false` 退 `2` `active_hosts_depend_on_target`；(3) Codex 仅启用 `plugins."agent-hud@..."` 裸命令依赖稳定二进制退 `2` `active_hosts_depend_on_target`；(4) Pi 托管包损坏 `Wired=false` 退 `2` `active_hosts_depend_on_target`；(5) Pi 自定义本地包隐式依赖稳定二进制退 `2` `active_hosts_depend_on_target`；(6) 无 `--plan`/`--apply`、同传两者、非 `--resume` 传 `--expected-run-id` 或 `--purge bad` 退 `2` `invalid_args`；全部校验 `errorCode` 且零目录/零 `lifecycle-*.flock`/零日志创建）。
    - `TestCLIUninstallApplyPreservesForeignPrimarySlotsAndPartialBackups`：Scenario 3（使用真实 `JSONSettingsStore` 与真实 `UninstallCleaner` 持真实 `DataExclusiveLease` 零自冲突执行：Agy 第三方 `statusLine`+`"orca-status"`+自有 Hook；Codex 第三方 provider+`tui_extensions_statusline=true`+自有 MCP+含 `PreviousProviderRaw` 双字段 `codex-statusline.json` → 退 `0`，两宿主均 `partial_foreign_preserved`，第三方项、`tui_extensions_statusline=true` 与未消费 provider 备份字段均完好保留）。
    - `TestCLIUninstallApplyResumeRunIDGuardReceiptIsolationCrossCacheMCPAndPreservation`：Scenario 4（全部故障注入优先采用跨平台 `settings.WithWriteAtomicHook` 使 Windows CI 与 root 全量执行，另附 POSIX `chmod` 保护子测试）：(1) Claude 注入写错 + Agy 已接线 + `config.mybackup.jsonc` + `daily-cost-notes.json.bak` + `quota-notes.json` + `backups/pi-statusline.json` + `pi-package/user-extra.txt` + `sync-state/.stub-12345678/user-extra` + `locales/custom.json` + 外部二进制 → 首次退 `1` `partial_failure`，Agy `done`、Claude `failed`、Phase B 全 `blocked_by_prior_failure`；(2) 无日志 `--resume` 退 `2` `no_uninstall_journal`；(3) 未完成日志不传 `--resume` 退 `2` `unfinished_uninstall_journal`；(4) **`--expected-run-id` 防替换**：传旧 `runId` 面对被替换为不同 `runId` 的新日志，预检与锁内复核均退 `2` `resume_run_id_mismatch` 零写盘；(5) 传冲突 `--hosts` 退 `2` `resume_plan_mismatch`；(6) 首次仅 `--hosts claude` 失败后恢复时省略 `--hosts` 正确继承部分宿主请求；(7) 切换 `XDG_CONFIG_HOME`、改变宿主 `settings.json` symlink 或独立改变 Agy `hooks.json` symlink 目标后 `--resume` 均退 `2` `resume_target_drift`；(8) 继承含 purge 日志但不传 `--confirm-purge` 退 `2` `purge_confirmation_required`；(9) **发前锁存、替换实例阻断与按请求收据防覆盖**：(9a) Daemon A 刷盘失败后无 Daemon 运行，`--resume` 拒绝 `not_running` 返 `daemon_flush_unverified` 退 `1`；(9b) 外部拉起替换 Daemon B（`InstanceID=B`）时，`--resume` 拒绝用 B 的收据消除 A 的未解决失败，返 `daemon_flush_unverified` 退 `1`；(9c) **Daemon A 成功写出 `daemon-shutdown-receipt-r1.json` 但卸载崩溃，随后替换 Daemon B 启停退出（写 `daemon-last-shutdown.json` / `daemon-shutdown-receipt-r2.json`），再次 `--resume` 因 `r1` 隔离收据完好且 `p1` 已死合法恢复放行**；(10) 恢复原环境、解除 Claude 故障且期间重新接线 Agy 后 `--apply --resume --expected-run-id <runId> --confirm-purge --json` 退 `0`，重检再次解绑 Agy、解绑 Claude、精准清理且保全部用户文件/`backups/pi-statusline.json`/`pi-package/user-extra.txt`/`.stub-12345678/user-extra`/`*.flock`、最终清日志与收据——并紧接着运行 `SweepOrphans` 与 `EnsureEmbeddedPiPackage` 验证上述保留用户文件全链路存活；(11) **Pi `[A, unrelated, B, A]` 留存备份恢复**：首次卸载 `host.pi` 恢复后 `host.claude` 失败，外部对 Pi 运行普通 `wire`（含显式 `--package-dir`），再次 `--resume` 完整恢复 `[A, unrelated, B, A]` 零丢失，最终 `FinalizeHostUninstall` 清掉 `backups/pi-wire.json`；(12) **共享 `DataDir` 但不同 `XDG_CACHE_HOME`（`/cache1` vs `/cache2`）下真实活跃 `mcp.Server` 持 `bin/lifecycle-binary.flock` 阻断纯 `--purge-binary --confirm-purge` 退 `1`**、XDG 重合、以及 Windows 确认运行占用/源码仓重叠/缺归属/摘要失配返 `manual_required` 退出 `0` 而普通权限错返 `failed` 退出 `1`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run "TestCLIUninstall"`
  预期：编译通过，全部测试因收到 `not_implemented` 未命中目标 `errorCode`/结果失败（**有效红**）。

- [x] **步骤 3：最小实现**
  - 实现 `internal/app/uninstall_service.go`：`Plan` 严格零锁零写盘；`Apply` 按上述 5 步无锁只读预检（含 `--expected-run-id` 校验）→ 持 `lease, err := cleaner.AcquireDataExclusiveLock()` 锁内复核同一 `RunID`（含 `--expected-run-id`）/请求/规范目标/依赖 → 写检查点执行 Phase A（向 `UnwireForUninstall` 传 `DataLease: lease`、`DeferBackupRemoval: true`、`FrozenTargets` 与 Pi 保护多重集；对 `daemon.shutdown` 传 `onBeforeIPC` 发前落盘 `status="in_progress"` + `ShutdownRequestID` + `DaemonInstanceID` + `DaemonInstancePID` + `UnresolvedFlushFailure=true`，`--resume` 通过 `InspectLastShutdownReceipt(shutdownRequestId, daemonInstanceId)` + `daemonCtrl.IsPIDDead(pid)` 仅放行匹配原实例的隔离收据或原实例重试）→ Phase A 零失败且依赖重检通过后按 `needBinaryExclusive`/`needCacheExclusive`/`needConfigExclusive` 取 `AcquirePurgeDomainLocks`（`L1b → L2 → L3`）顺序执行 Phase B → 全部完成后调用 `FinalizeHostUninstall` + `RemoveShutdownReceipt` 再调用 `RemoveJournal` 并经 `RedactUninstallReport` 投影。
  - 实现 `internal/adapter/inbound/cli/uninstall_cmd.go`（含 `--expected-run-id` 解析）并在 `cli/root.go` 完成装配。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal -run "TestCLIUninstall|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部卸载测试与架构测试全绿，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T06): implement 4-lock UninstallService with --expected-run-id, isolated receipt resume, and Pi finalize"`

红转绿记录：先行红绿 | `TestCLIUninstallPlanReadOnlyDependenciesCodexPluginAndWorkspaceNotice`, `TestCLIUninstallApplyBlocksPreChecksCodexPluginAndPiZeroLockZeroWrite`, `TestCLIUninstallApplyPreservesForeignPrimarySlotsAndPartialBackups`, `TestCLIUninstallApplyResumeRunIDGuardReceiptIsolationCrossCacheMCPAndPreservation`（含预检与锁内 `--expected-run-id`、Daemon 9a/9b/9c 隔离收据、Pi `[A, unrelated, B, A]` 重绑恢复与收尾、异 `CacheDir` 活跃 MCP、Phase B 失败级联阻断、XDG 重合、源码仓重叠、Windows 占用与 POSIX `chmod` 只读子测试） | 红：编译通过，0 passed / 16 failed（全部命中 `not_implemented` 桩响应） | 绿：18 passed in 3 packages（`-race`，含全部 4 组 `TestCLIUninstall` 及子测试与 `TestASTArchitectureBoundaries`）+ `go vet ./...` 零告警

---

### 任务 7：Pi 扩展原生 `ctx.ui` 生命周期命令（`adapters/pi/commands.ts`）、绑定 `--expected-run-id` 的未完成日志恢复、卸载门禁与根包嵌入同步

**交付与验证**：新建零外部依赖模块 `adapters/pi/commands.ts` 实现 `/agent-hud` 11 子命令自动补全（导出名统一 `AGENT_HUD_SUBCOMMANDS`）、无参交互总菜单及 `init`/`config`（完整覆盖 5 大高频分组：① Preset/主题/图标；② 布局/间距/路径压缩；③ 语言/指标样式/货币；④ 定价/配额同步/行为；⑤ 作用域/单宿主覆写/Undo-Reset + 实时零写盘预览 + 乐观锁保存 + 冲突重新确认严禁自动重提交 + 刷新 HUD）/`doctor`（诊断 + 可选修复）/`sync`/`uninstall`（先调 `uninstall --plan --json`：**当 `hasUnfinishedJournal === true` 时进入未完成卸载恢复分支**，展示原 `journalSummary.runId` 与请求摘要、若含 purge 要求二次确认后**强制携带 `--expected-run-id <journalSummary.runId>`** 调用 `uninstall --apply --resume --expected-run-id <runId> [--confirm-purge] --cwd <ctx.cwd> --json`，遇 `resume_run_id_mismatch`/`resume_target_drift`/`daemon_flush_unverified` 立即停止说明；否则显式选择 Phase A 仅解绑 vs Phase A+Phase B 清理 → 二次确认取消整体零调用并保留原表面 → 卸载全程通过 `uninstalling` 独占门禁阻断重连/重载/会话重挂载 → 结束停在 `off`，失败时指引再跑 `/agent-hud uninstall` 恢复或显式 `/agent-hud footer|below|above`）；所有 CLI 调用同步子进程 `env.PWD = ctx.cwd`，仅对支持 `--cwd` 的命令（不含 `config themes`）显式传 `--cwd <ctx.cwd>`；保留既有 6 个表面控制子命令与非 UI/缺二进制优雅降级；同步更新 `pi_embed.go`、`pi_embed_arch_test.go` 与 `pi_embed_wire_test.go`。另将重型真实编译 14 变量全隔离 E2E 独立写入 `adapters/pi/__tests__/lifecycle_commands_e2e.test.ts`（同时创建无尾随空格 `ws` 与带尾随空格 `ws ` 双目录，贯穿 `wire → Inspect/doctor → uninstall` 全链路验证 Go 端零截断且绝不混淆两目录），按技能门禁留待收尾授权后运行（任务内 TDD 循环仅运行快速、零编译的 `lifecycle_commands.test.ts` 与嵌入/提取单测）。对应 ADDED Requirement「Pi 扩展原生 `ctx.ui` 生命周期命令、未完成卸载恢复与卸载独占门禁」（全部 3 个 Scenario）。

**文件**：
- 创建：`adapters/pi/commands.ts`、`adapters/pi/__tests__/lifecycle_commands.test.ts`、`adapters/pi/__tests__/lifecycle_commands_e2e.test.ts`
- 修改：`adapters/pi/extension.ts`、`pi_embed.go`、`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`
- 测试：`adapters/pi/__tests__/lifecycle_commands.test.ts`（任务内 TDD）、`adapters/pi/__tests__/lifecycle_commands_e2e.test.ts`（收尾 E2E 门）、`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`

**接口**：
- 消费：T02（`config inspect/apply/themes/preview/undo/reset --json`）、T04（`init --detect/--apply --json`）、T06（`uninstall --plan/--apply [--resume] --json`）与既有 `doctor [--fix] --json`、`sync --json`
- 产出：
  - `adapters/pi/extension.ts` 扩展 `ExtensionDeps.execCli` 与 `uninstalling` 独占状态门禁
  - `adapters/pi/commands.ts`：`AGENT_HUD_SUBCOMMANDS`（11 项）、`defaultExecCli`（`node:child_process.execFile`，无 shell 注入，同步 `env.PWD = opts.cwd`）、`createLifecycleCommandHandler(hooks)`
  - `pi_embed.go`、`pi_embed_arch_test.go`、`pi_embed_wire_test.go` 同步纳入 `adapters/pi/commands.ts`

- [x] **步骤 1：写入可编译桩与失败测试**
  - 先新建最小可导入桩 `adapters/pi/commands.ts`（导出空 `AGENT_HUD_SUBCOMMANDS`、`defaultExecCli` 与空操作 `createLifecycleCommandHandler`），确保 TS 测试导入成功并命中真实行为断言失败（**有效红**）。
  - 编写 `adapters/pi/__tests__/lifecycle_commands.test.ts`（纯快速隔离 mock 测试，无 `go build`）：
    - `Pi /agent-hud config applies via 5-category ctx.ui menu with synced cwd/PWD, cancels cleanly, and re-confirms on config_conflict`：Scenario 1（验证全部 5 大高频分组、进程 `PWD=/stale/dir` 与 `ctx.cwd="/real/ws "` 同步、`config themes --json` 不传 `--cwd`、取消零写盘、`config_conflict` 绝不自动重提交）。
    - `Pi /agent-hud uninstall aborts on cancel, holds uninstalling mutex, guides footer/below/above, and resumes unfinished journal with expected-run-id`：Scenario 2（验证(a) 二次确认取消零调用 `uninstall --apply` 且原表面不变；(b) 确认后 `uninstalling=true` 切 `off` 阻断 `reload`/`footer`/`session_start`/迟到渲染，失败指引再跑 `/agent-hud uninstall` 或 `/agent-hud footer|below|above` 不误导 `reload`；(c) `plan.hasUnfinishedJournal === true` 时展示原 `runId` 与请求摘要、含 purge 要求二次确认后**强制携 `--expected-run-id <runId>`** 调用 `uninstall --apply --resume --expected-run-id <runId> --confirm-purge --cwd <ctx.cwd> --json`，取消零调用；(d) 遇 `resume_run_id_mismatch` / `resume_target_drift` / `daemon_flush_unverified` 立即停止并提示，不再循环盲目重试）。
    - `Pi /agent-hud degrades gracefully without hasUI or missing binary while preserving 6 legacy subcommands and 11 completions`：Scenario 3（`hasUI=false` 与 `resolveBinary -> null` 零异常、11 补全项、`init`/`doctor --fix`/`sync` 交互与既有 6 子命令零变化）。
  - 同步创建独立 `adapters/pi/__tests__/lifecycle_commands_e2e.test.ts`（14 变量全隔离真实二进制 E2E：`HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`XDG_DATA_HOME`/`CLAUDE_CONFIG_DIR`/`ANTIGRAVITY_CLI_CONFIG_DIR`/`ANTIGRAVITY_HOOKS_PATH`/`ANTIGRAVITY_SKILLS_DIR`/`CODEX_HOME`/`PI_CODING_AGENT_DIR`/`AGENT_HUD_SOCKET`/`AGENT_HUD_BIN`/`AGENT_HUD_PACKAGE_DIR=""`/`PATH` + **同时创建 `ws` 与带尾随空格 `ws ` 双目录，贯穿 `wire → Inspect/doctor → uninstall` 全链路验证 Go 端相对包路径解析、记录读取、匹配与恢复均精确定位 `ws ` 而非 `ws`**；本文件在收尾 E2E 门授权后执行，不在任务内 TDD 循环编译运行）。
  - 更新 `pi_embed_arch_test.go`（`requiredFiles` + 违禁词检查）与 `internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`（在 `TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline` 断言提取目录存在 `adapters/pi/commands.ts`）。

- [x] **步骤 2：确认有效红**（两条命令独立执行，不以 `&&` 串联）
  运行 1：`node --test adapters/pi/__tests__/lifecycle_commands.test.ts`
  预期 1：TS 测试成功导入桩文件并在目标行为断言处失败（**有效红**）。
  运行 2：`go test -race -count=1 . ./internal/adapter/outbound/storage/settings -run "TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets|TestPiEmbedded|TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline"`
  预期 2：Go 根包内嵌与提取门禁因 `PiPackageFS` 缺 `adapters/pi/commands.ts` 在断言处失败（**有效红**）。

- [x] **步骤 3：最小实现**
  - 实现 `adapters/pi/commands.ts`：`AGENT_HUD_SUBCOMMANDS`、`defaultExecCli`（始终同步 `env.PWD = cwd`、无 shell 注入；按命令白名单传 `--cwd`，绝不对 `config themes` 传 `--cwd`）、无参菜单、`init` / `config`（5 大高频分组 + 预览 + 取消零写盘 + `config_conflict` 手动重确认）/ `doctor` / `sync` / `uninstall`（支持 `hasUnfinishedJournal` → `--resume --expected-run-id <runId>` 完整交互恢复与 `resume_run_id_mismatch`/`resume_target_drift`/`daemon_flush_unverified` 停机提示；新卸载明确区分 Phase A 与 Phase A+B，二次确认取消零调用，执行期 `beginUninstall()` 独占门禁，失败指引再跑 `/agent-hud uninstall` 或 `/agent-hud footer|below|above`）。
  - 更新 `adapters/pi/extension.ts`：添加 `ExtensionDeps.execCli`、`uninstalling` 独占状态门禁、挂载 `getArgumentCompletions` 与 `createLifecycleCommandHandler`。
  - 更新 `pi_embed.go` `//go:embed` 追加 `adapters/pi/commands.ts`。

- [x] **步骤 4：确认绿并跑快检**（仅跑目标单元测试与内嵌门禁，遵守 TDD 门禁不跑重型全量/E2E）
  运行：`node --test adapters/pi/__tests__/lifecycle_commands.test.ts adapters/pi/__tests__/extension_ui.test.ts && go test -race -count=1 . ./internal/adapter/outbound/storage/settings -run "TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets|TestPiEmbedded|TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline" && go vet ./...`
  预期：目标 TS 测试、根包内嵌与离线提取门禁及 `go vet` 全绿。

- [x] **步骤 5：提交**
  `git commit -m "feat(T07): add Pi native ctx.ui lifecycle commands with unfinished-journal resume, guard, and embed sync"`

红转绿记录：先行红绿 | `lifecycle_commands.test.ts`（3 组）、`TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets`、`TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline` | 红：两条命令独立执行——TS 0 pass / 3 fail（命中 `applyAttempt`、`expected uninstall --apply to start`、`AGENT_HUD_SUBCOMMANDS.length`）；Go 1 passed / 2 failed（`PiPackageFS` 与提取目录均缺 `adapters/pi/commands.ts`） | 绿：TS 8 pass / 0 fail（含 `extension_ui.test.ts`）+ Go 3 passed in 2 packages（`-race`）+ `go vet ./...` 零告警（`lifecycle_commands_e2e.test.ts` 已创建，留待收尾询问门授权运行）

---

### 任务 8：统一结构化 `skills/agent-hud/SKILL.md`（含未完成卸载恢复流）、四端插件清单同步与全量静态门禁收口

**交付与验证**：重写单源 `skills/agent-hud/SKILL.md` 为四端统一 `/agent-hud <init|config|doctor|uninstall|sync>` 结构化原生多选问答与无头 `--json` 引擎手册（完整覆盖 5 大高频配置分组、第三方冲突确认、配置冲突重确认、未完成卸载 `hasUnfinishedJournal` → `--resume --expected-run-id <runId>` 恢复流与 `resume_run_id_mismatch`/`resume_target_drift`/`daemon_flush_unverified` 停机指引、两步卸载二次确认、独立终端 TUI Config Studio 入口及二进制/`PATH` 指引，严守既有测试锚点与违禁旧文案红线）；同步更新 `.claude-plugin/{plugin,marketplace}.json`、`.antigravity-plugin/plugin.json`（`suggestedPrompts`）、`.codex-plugin/plugin.json`（`interface.defaultPrompt`，保留 `skills` 与 `mcpServers` 路径）元信息与推荐提示词；运行 `python3 scripts/bump-version.py --verify-sync` 及全部架构、内嵌、提取、五语、清单与官方插件校验器（全量测试、真实编译 E2E 与 `make build-all` 六平台交叉编译留待全部任务完成后的收尾询问门统一授权执行）。对应 ADDED Requirement「统一结构化 Agent Skill 与四端插件清单同步」（1 个 Scenario）。

**文件**：
- 修改：`skills/agent-hud/SKILL.md`、`.claude-plugin/plugin.json`、`.claude-plugin/marketplace.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`、`internal/adapter/inbound/cli/codex_manifest_test.go`
- 测试：`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`、`internal/adapter/inbound/cli/codex_manifest_test.go`、`adapters/pi/__tests__/state_and_manifest.test.ts`、`internal/adapter/outbound/i18n/translator_test.go`、`internal/arch_test.go`

**接口**：
- 消费：T02/T04/T06 全部 CLI 无头 `--json` 命令签名、T07 Pi `/agent-hud` 11 子命令契约
- 产出：
  - 单源 `skills/agent-hud/SKILL.md`（被 `pi_embed.go`、受管 Skill 同步、Pi 包与三端插件清单共同消费）
  - 更新后的四端插件清单与全量静态门禁断言（含 `scripts/bump-version.py --verify-sync`）

- [x] **步骤 1：写失败测试**（已有资产契约测试，直接针对既有文件命中有效红）
  - 在 `internal/adapter/inbound/cli/codex_manifest_test.go` 新增 `TestUnifiedSkillAndPluginManifestsV2LifecycleParity`：
    - 断言 `skills/agent-hud/SKILL.md` 包含统一无头子命令契约（`init --detect --json`、`init --apply`、`config inspect --json`、`config apply`、`config themes --json`、`config preview`、`config undo --json`、`config reset --json`、`doctor --fix --json`、`sync --json`、`uninstall --plan --json`、`uninstall --apply`、`--resume`、`--expected-run-id`、`hasUnfinishedJournal`、`resume_run_id_mismatch`、`resume_target_drift`、`daemon_flush_unverified`、`--confirm-purge`、`--replace-hosts`）与 5 大高频配置分组，继续保留既有必需锚点（`--host codex`、`/statusline`、`agent-hud mcp`），严禁包含 `pi install npm:agent-hud` 与 `scripts/ensure-binary.sh`；
    - 断言 `.antigravity-plugin/plugin.json` 的 `suggestedPrompts` 与 `.codex-plugin/plugin.json` 的 **`interface.defaultPrompt`** 指向 v2 `/agent-hud init` / `/agent-hud config` / `/agent-hud doctor`（不含过时 `/agent-hud setup`），同时断言 `.codex-plugin/plugin.json` 的 `skills == "./skills/"` 与 `mcpServers == "./.mcp.codex.json"` 保持不变；
    - 断言 `.claude-plugin/plugin.json` 与 `.claude-plugin/marketplace.json` 合法 JSON 且描述覆盖全部四宿主（Claude Code / Antigravity / Pi / Codex）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/cli -run TestUnifiedSkillAndPluginManifestsV2LifecycleParity`
  预期：编译通过，断言失败（旧 `SKILL.md` 缺 v2 无头引擎与 `--resume` 指令，`.antigravity-plugin/plugin.json` 含 `/agent-hud setup`，`.codex-plugin/plugin.json` `interface.defaultPrompt` 未含 v2 入口 — **有效红**）。

- [x] **步骤 3：最小实现**
  - 重写 `skills/agent-hud/SKILL.md`：按 `/agent-hud [init|config|doctor|uninstall|sync]` 编写清晰路由、宿主原生多选问答流程、无头 `--json` 命令对照表、5 大高频配置分组（Preset/主题/图标、布局/间距/路径、语言/指标/货币、定价/配额/行为、作用域/单宿主覆写/恢复）、第三方冲突与配置冲突重确认、未完成卸载 `hasUnfinishedJournal` → `--resume --expected-run-id <runId>` 恢复与 `resume_run_id_mismatch`/`resume_target_drift`/`daemon_flush_unverified` 停机指引、两步卸载二次确认护栏、独立终端 `agent-hud config` TUI 与 `PATH` 指引、Pi 11 子命令与 Codex `/statusline` + `agent-hud mcp` 指南。
  - 更新 `.claude-plugin/plugin.json`、`.claude-plugin/marketplace.json`、`.antigravity-plugin/plugin.json`（`suggestedPrompts`）与 `.codex-plugin/plugin.json`（`interface.defaultPrompt`），版本号保持与其他清单一致，不动 `package.json` 的零运行依赖与可选 peerDependencies。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 . ./internal ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli ./internal/adapter/outbound/i18n -run "TestRootPiEmbed|TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline|TestASTArchitectureBoundaries|TestUnifiedSkillAndPluginManifests|TestCodex|TestFiveLanguage|TestFiveLocale" && node --test adapters/pi/__tests__/state_and_manifest.test.ts && python3 scripts/bump-version.py --verify-sync && claude plugin validate . && claude plugin validate .claude-plugin/marketplace.json && agy plugin validate . --strict && go vet ./...`
  预期：全部 Go/TS 门禁、离线提取检查、版本同步检查、官方插件校验与 `go vet` 全绿（随后进入收尾询问门，经用户确认后再执行全量测试、`lifecycle_commands_e2e.test.ts` 与 `make build-all` 六平台发布前构建门禁）。

- [x] **步骤 5：提交**
  `git commit -m "feat(T08): update unified SKILL.md with resume flow and sync four-host plugin manifests"`

红转绿记录：先行红绿 | `TestUnifiedSkillAndPluginManifestsV2LifecycleParity`（及既有多端契约/五语/内嵌/提取/架构门禁） | 红：编译通过，0 passed / 1 failed（旧 `SKILL.md` 缺 v2 无头引擎与 `--resume` 契约，`.antigravity-plugin`/`.codex-plugin`/`.claude-plugin` 清单未同步） | 绿：Go 26 passed in 5 packages（`-race`）+ TS `state_and_manifest.test.ts` 2 pass / 0 fail + `bump-version.py --verify-sync`（`1.0.0`）+ `claude plugin validate .` + `claude plugin validate .claude-plugin/marketplace.json` + `agy plugin validate . --strict`（仅既有无图标/logo 提示）+ `go vet ./...` 零告警

---

## 执行记录

- **工作区与分支**：复用隔离工作区 `/Users/maverick/workspace/agent-hud/.worktrees/feature/hud-v2-overhaul`，分支 `feature/hud-v2-overhaul`（起点提交 `8226def`），保留既有未跟踪的 `#1`/`#2`/`#3` `acceptance/` 目录不动。
- **收尾预先决定**：做完再问。
- **偏差与任务外发现**：
  - T01（小偏差）：`paths.parseLockPID` 增加可选 `pid=` 前缀剥离以与 `scripts/ensure-binary.{sh,ps1}` 写入的 `pid=<PID>` 锁令牌精确互操作；`ProbePIDLiveness` 直接在 `paths.go` 转发已有包内变量 `pidProbeFn`（无需改动 `lock_unix.go`/`lock_windows.go`）。
  - T03（小偏差）：新增共享辅助文件 `internal/adapter/outbound/storage/paths/manifest_leaf.go`（`ResolveCanonicalTarget`、`OpenPinnedRoot`、`WriteFilePinned`、`RemoveFilePinned`、`IsSafeManifestRelPath`、`CleanManifestOwnedDir`）供 `settings`、`cache`、`paths` 复用，避免重复实现与导入环。
  - T05（小偏差）：`paths.SweepOrphans` 在 `sync-state/` 保留 `.stub-*` 前缀匹配但改为归属叶清理（仅删普通非符号链接 `open`/`xdg-open` 并仅在为空时删目录），以在不修改既有已提交断言 `sweeper_test.go:271`（`.stub-abc`）的前提下满足安全叶清理要求；Windows 运行中二进制占用默认谓词直接在 `paths/uninstall_cleaner.go` 以 `runtime.GOOS == "windows"` + `syscall.Errno(32|33)` 实现，无需新增额外平台文件。
  - T06（小偏差）：`app.UninstallService` 增加可选测试钩子 `SetBeforeLockHook(func())`，用于无竞态抖动地覆盖「无锁预检后、持 `L1a LOCK_EX` 前日志 `runId` 被并发替换」的锁内复核路径。
  - T08（任务外发现）：`claude plugin validate .` 与 `agy plugin validate . --strict` 均报既有可选图标/logo 缺失提示（`ICON_MISSING` / `no logo`），均通过校验且不在本计划范围。
  - 收尾审查（双视角只读独立审查 `8226def...HEAD`，工作区零篡改）：先写复现测试（Go 6 包 0 passed + TS 0 passed）后修复全部成立的 7 项高危与 10 项中危及 2 项顺带低危（`--patch-json` 256 KiB 上限、`onBeforeIPC` 写错还原 `*step`）：
    - `B-H1`：备份/`wire-state`/`FinalizeHostUninstall` 删除改为仅规范化父目录 + 拒绝 symlink + `paths.RemoveRegularFilePinned`；
    - `A-F1/B-M8`：Codex `PreviousProviderRaw` 增 `isCodexProviderTableBlock` 区分 TOML 数组与表头，点分键回退使用 `formatKeyRelative` 剥离前缀；
    - `A-F2`：`--hosts <子集> --purge all` 基于全部 4 宿主 `postDeps` 保护未选中宿主保留备份并保留未选中宿主 `wire-state`；
    - `A-F3/B-H3`：Pi `FALLBACK_THEMES` 对齐 6 个规范主题名，宿主题覆写复用 `config themes` 动态拉取；
    - `A-F4/B-H2`：`hostNeedsReunwire` 修正枚举为 `installed_managed`/`outdated_managed`，补充 `!ProbeComplete` 与非 `replaced_source` Pi `InspectWireState` 检查；
    - `B-H4`：`paths.ReadPinnedDirEntries` 消除 `OpenPinnedRoot` 后路径 `os.ReadDir`；`purgeBinary` 实际获取 `bin/agent-hud.lock`、钉住句柄后复核 `root.Lstat(binName)` 与 fail-closed 暂存扫描、区分权限/I/O 读错（`failed`）与归属缺失/失配（`manual_required`）；
    - `B-H5`：`sanitizeKeepSGR` 将 `\t/\r/\n` 转空格防粘连绕过；`RedactProfileForOutput`/`RedactRawMapForOutput`/`RedactInitDetectReport`/`ConfigService` 补齐 `Locale`/`HUDLocale`/`Layout.Rows`/map key/`HostOverrideKeys`/`ChangedKeys`/`RemovedKeys` 脱敏；Pi `defaultExecCli` 不再回填 `err.message` 并提取 `RepairReport`/`SyncReport` 脱敏摘要；
    - `B-M1`：Windows `errno == 5` 仅在确认 `os.Executable()` 与 `binPath` 同文件时判 `manual_required`；
    - `B-M2`：`ensure-binary.{sh,ps1}` 改 `TMP_META` 为 `.agent-hud.meta.<PID>`（同步更新 `reBootstrapStage`），`ps1` 补 `XDG_DATA_HOME` 与 stale-PID 锁清理；
    - `B-M3`：`defaultExecCli` 增 `inheritEnv?: boolean`，`lifecycle_commands_e2e.test.ts` 设 `inheritEnv: false`、Windows 跳过尾随空格用例、补齐 `piHost.command` 与 `--plan` 零锁断言；
    - `A-F6/B-M4`：`jsonc.Store.{Set,Unset,Undo,Reset,SaveDraft,RestoreCorruptFromUndo}` 统一复用 `acquireWriteLocks`（`L3 → config.jsonc.lock → .agent-hud.jsonc.lock`）与 `writeWithUndoRollback`；
    - `B-M5/A-F13`：Windows `Path` 大小写回退、未落盘路径大小写无关比较与 Pi `ReferencesManagedPiPackage` 规范路径比较；
    - `A-F8/B-M6`：`skills_settings.go` 全面上报 `wire-state` 写错，`json_settings.go` 回滚改用 `rollbackFileBytesMaybePinned` 并上报备份删除错，`checkHostCanonicalCollisions` 对齐 Skill 真实锁 `<skillsRoot>/agent-hud.lock`；
    - `A-F7/B-M7/A-F12`：CLI `stdout == nil` 判空、`stderr` 脱敏、`--patch-json` 256 KiB 上限、`classifyConfigError` 区分运行期错退 `1`、`runConfigUndoReset` 处理 `LoadEditable` 错误、`Config == nil` 支持 JSON 错误信封、`config set/unset` 遇 `ErrUninstallInProgress` 退 `1`、Phase A 后依赖失败返 `partial_failure` 退 `1`；
    - `A-F9`：`CostLedger.ApplyOutboxBatch` 核验 `flushedVersion >= targetVer` 后方确认 `appliedIDs`；
    - `A-F5/B-M9/A-F11`：`--resume` 解锁旧 Daemon 锁存后在无 `--purge` 时仍关停替换实例 B、同实例重试轮换新 `requestId`、`pid <= 0` fail-closed、`onBeforeIPC` 写错还原 `*step`；
    - `A-F10`：`runPreCheck` 校验本次需清理的全部非 `DataDir` 目标非空，`BinaryManager.AcquireDataSharedLock` 先拒源码仓重叠；
    - `B-M10`：`sweeper.go` 保留尾随空格并移 `loadActiveJournalReceipts` 入 `L1a` 锁内、`daemon/{server,shutdown}.go` 保留尾随空格、`pathsOverlapOrNest` 修正根目录边界、`daemon/shutdown.go` 统一 `LockUnknown` 与 `StageErrors` 检查。
  - **收尾回归、修复与验收（2026-12-15）**：
    - 提交 `b98c6e1`（首轮全量回归暴露的 3 处生产缺陷，未改既有测试）：`daemon/server.go` 移除 `DataDir` 为空时从 `Env` 兜底推断并提前 `daemon-live.lock` 至 `listenLocal` 之前；`doctor_service.go` + `lifecycle_redact.go` 移除提前 48 列 `RedactSensitive` 截断并对 Pi `Command` 改用 `RedactPathSensitive`；补齐 `internal/app/plan4_review_fixes_test.go` 脱敏单测。
    - 提交 `24ff5a2`（经用户确认后修复）：`settings/{uninstall_host,json_settings,codex_settings,pi_settings}.go` 新增 `acquireFileLockIfParentExists`/`acquireUnwireLock`，避免卸载路径为未安装宿主创建空目录（含先行红测 `TestPlan4ReviewUnwireForUninstallDoesNotCreateMissingHostDirs` 与并发出现目标 fail-closed）；按获批 spec 第 53 行更新 `scripts/ensure_binary_test.go:223-246` 断言为 `[".agent-hud-managed.json", "agent-hud"]` 并校验归属 JSON；修复 `internal/adapter/inbound/cli/uninstall_cli_test.go:859-886` 的 `TryAcquireFileLock` 就绪轮询竞态为 `io.Pipe` JSON-RPC `ping` 同步写握手（未改任何断言，`-count=20` 全过）。
    - 最终验证：`go vet ./...` 与 `GOOS=windows GOARCH=amd64 go vet` 零告警；合并 29/29 个含测试 Go 包 `-race` 通过（4 个 `[no test files]`）；`node --test adapters/pi/__tests__/*.test.ts` 26/26 通过；`make build-all` 6/6 平台（`CGO_ENABLED=0`）通过；A1–A8 隔离代验 8/8 `pass`（报告位于未提交目录 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/acceptance/acceptance-report.md`）。
