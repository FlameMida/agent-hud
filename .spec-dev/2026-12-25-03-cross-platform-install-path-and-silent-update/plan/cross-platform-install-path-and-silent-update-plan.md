# 跨平台安装路径接入与静默自动更新（cross-platform-install-path-and-silent-update）实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：保留 `<DataDir>/bin/agent-hud[.exe]` 作为权威二进制与锁目录，交付跨 Linux/macOS/Windows 的单源 Go 受管 `PATH` 接入与代际可逆清理，以及统一可信执行身份、完整状态机持久化发布事务崩溃自愈、官方 `checksums.txt` 锚定四重校验、两层无环锁提交与写锁内代际绑定后置联动的静默自动更新子系统。

**Spec**：`.spec-dev/2026-12-25-03-cross-platform-install-path-and-silent-update/spec/cross-platform-install-path-and-silent-update-design.md`（配套 `.spec-dev/adr/0013-cross-platform-managed-path-and-silent-self-update.md`）

**非目标与全局约束**：
- **非目标**：不引入 Homebrew/Winget/Scoop/npm publish、不引入 GPG/cosign/Ed25519 发布签名、不修改系统级目录（`/usr/local/bin`、`/etc/profile`、`HKLM`）或要求提权、不引入常驻更新守护进程、不自动杀 Codex MCP 子进程、不支持自动降级或跟踪 pre-release。
- **硬约束**：
  - Go `1.27.5`，`CGO_ENABLED=0` 静态单二进制，**零新增第三方 Go 依赖**（复用 stdlib 与已有 `golang.org/x/sys`）。
  - 严守 `internal/arch_test.go`：`internal/` 非测试代码禁止 `func init()`，`domain` 零 IO/OS/网络依赖，`port` 与 `app` 严禁导入 `adapter` 或 `charm.land/*`（解压验证、Stage 3 子进程执行与 `pendingAttempt` PID 活性判定均经 `internal/port` 出站端口解耦）。
  - 严守 `render`/`hook` 热路径零同步网络与恒返回退出码 `0`；**既有 `BackgroundTrigger` 与新 `BackgroundUpdateTrigger` 统一绑定启动期采集的当前可信可执行文件身份（`absPath + SameFile + SHA-256`）并在发前实时重验（漂移/空路径即跳过）**；MCP 保持 220ms 硬截止 Winning Gate 与 450ms 退出预算；`doctor` 保持零网络零写盘。
  - 严守**全局唯一两层无环锁偏序**：第一层 `L1a (<DataDir>/lifecycle-data.flock) → L1b (<DataDir>/bin/lifecycle-binary.flock) → L2 (<CacheDir>/lifecycle-cache.flock) → L3 (<ConfigDir>/lifecycle-config.flock)` → 第二层 `sync-state/update.flock → bin/agent-hud-publish.flock → [PATH Shared Lock | Asset Locks]`（`config.jsonc.lock` 独立位于 `L3` 之后）；`*.flock` 永久不 unlink；所有状态与元数据文件 `0600`、目录 `0700`（`~/.local/bin` 新建 `0755`）。
  - 保持 `.agent-hud-managed.json` Schema v1 向后兼容（仅增选填严格 16-hex `publishGenId` 字段 `^[0-9a-f]{16}$`，每次实际发布——含同摘要重装——由 Go 与 `ensure-binary.{sh,ps1}` 统一生成新随机 16-hex 代际）与 `scripts/ensure-binary.{sh,ps1}` 纯 stdout 原语契约；Go（`CommitStagedBinary`/`InstallToStable`）与脚本均在**发布锁内先按同一 5 态 14 行封闭可重入真值表（含持久化 `rollback_pending` 消除同摘要歧义）恢复事务、目标已存在时先验非符号链接常规文件与归属活摘要（任一失配即便 `AGENT_HUD_FORCE=1` 亦 fail-closed 中止、零执行 `--version`、零写 `tx`、零覆盖第三方文件）、再执行 `--version`**，非 `AGENT_HUD_FORCE=1` 时不降级更高受管稳定版；新增/扩展 JSON 报告均经递归脱敏投影、空切片序列化为 `[]`、诊断布尔无 `omitempty`、参数错退 `2` 时 `--json` 仅向 stdout 输出单行 JSON 错误信封且 stderr 为空。
  - **测试安全隔离**：通过统一装配入口让 `BinaryManager`、`PathService`、`InitService`、`DoctorService`、`RepairService`、`UninstallCleaner` 与 `WizardModel` 共享同一 `PathConfigurator`；所有 Windows 涉及 PATH 的单元/CLI/向导/卸载测试强制注入内存 `winEnvPathStore` 并启真实注册表访问即失败守卫；隔离 env map 显式覆盖 `AGENT_HUD_DATA_DIR`、`AGENT_HUD_NO_MODIFY_PATH`、`ZDOTDIR`，并验证 `envVal` 不回退 `os.Getenv`。
  - `checksums.txt` 严格限 5 个官方 HTTPS 主机（`github.com`、`objects.githubusercontent.com`、`release-assets.githubusercontent.com`、`github-releases.githubusercontent.com`、`raw.githubusercontent.com`，最多 5 跳、上限 `1 MiB + 1`、剥离跨域敏感头）；Stage 1 总预算 `120s` + 在途租约 `150s`（多源切换前续租）；归档单源超时 `45s`、上限 `64 MiB + 1`、解压 `<= 128` 条目且总展开 `<= 64 MiB + 1`；退避阶梯 `[300, 900, 3600, 14400]` 秒；Stage 3 有界 10s；`.stage-*` 孤儿阈值 600s（活 PID 与活跃 `pendingAttempt` 豁免）；`.old`/`.upd` 孤儿阈值 60s（未闭合/不可恢复 `.agent-hud-publish-tx.json` 或稳定二进制缺失时不论 PID 死活绝不清扫/绝不删除）。

**架构与关键取舍**：
- 所有跨平台 PATH 接入与撤销收敛至唯一 Go `PathManager`（实现 `port.PathConfigurator`），以独立于 `TMPDIR` 的用户级 PATH 共享锁串行跨 `DataDir` 并发，POSIX 严格按互斥表处理软链并禁用覆盖式 `Rename`（稳定缺失直返 `stable_binary_missing` 零触碰软链、新建直调 `os.Symlink`、有效同指返 `up_to_date`、受管悬空断链修复在 `OpenPinnedRoot` 内将 `Lstat+ModeSymlink+SameFile+Readlink` 复验紧贴 `root.Remove` 前执行再 `os.Symlink` 并声明非协作 POSIX `unlinkat` 边界、rc 新建 `O_CREATE|O_EXCL` 统一 `0600`、rc 修改保留原文件权限 `origInfo.Mode().Perm()` 并将最终 `SameFile+SHA-256` 校验紧邻 `root.Rename` 前执行），持久化含 16-hex `installGenId`/`binarySha256`/`binaryPublishGenId`/`blockSha256` 的 `.agent-hud-path-managed.json`（含写失败补偿回滚），并通过 `UninstallPathForUninstall` 与 `SnapshotManagedPath` 支撑发布代际防全路径重装误删卸载（详见 Spec「方案设计 1 & 3」）。
- 自更新按「Stage 1（`120s` 预算、`L2 → update.flock` 写 `150s` 续租在途租约、官方锚定四重校验暂存与 `pendingAttempt`）→ Stage 2（`CommitStagedBinary` 按冻结锁内顺序：获取五锁〔`L1a → L1b → 0ms L2 + 2s 有界轮询 update.flock → bin/agent-hud-publish.flock`〕→ `RecoverInterruptedPublishTx` → `VerifyAttempt` → `Lstat + 常规文件 + 归属活摘要复验` → `--version` → 防降级 → `.agent-hud.upd.*` 同目录复制重验 → 5 态 14 行含 `rollback_pending` 封闭可重入 `.agent-hud-publish-tx.json` 提交并生成新 16-hex `publishGenId` → 锁内清理 `.stage-*` → `OnCommitted`；提前失败释放全锁后经独立 2s 清理上下文按 `AttemptID` 安全收尾，锁争抢/`L2 EX` 冲突转入 `LockDead` + `SweepOrphans` 延迟清理）→ Stage 3（`PostApplyRunner` 核验稳定摘要后拉起新二进制，`--post-apply` 强制必填 `--expected-version` 与 `--expected-sha256`，在 `L1a → L1b → bin/agent-hud-publish.flock → 资产锁` 内复核代际保守联动，未安装 Pi 或未接线宿主返 `skipped`）」解耦慢下载与二进制写锁（详见 Spec「方案设计 2」）。
- **无前向依赖的任务排序**：`T01` 打通 `agent-hud path` 首条真实端到端闭环（含完整 `FrozenPathManifest` DTO 与共享装配入口），`T02` 交付纯领域 `semver` 与 `update` 配置/`config apply --patch-json`，`T03` 消费 T01+T02 落地持久化发布事务、Windows rename-aside、锁内防降级与全部安装入口；门禁测试按包或完整正则运行且交叉构建输出至 `mktemp -d`。

**界面定稿**：无（本特性聚焦 CLI、跨平台 PATH 接入与后台自更新，不新增或重设计 TUI 页面；仅在既有 `setup` 保存钩子接入二进制/PATH 调用并在 `LayoutIR.Notice` 既有单行槽位挂载 `notify` 文案）。

**测试命令**：
- **单个测试**：`go test -race -count=1 -run '<TestRegex>' <pkg>`（如 `go test -race -count=1 -run 'TestPath' ./internal/adapter/outbound/storage/paths`）
- **快检**：`CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
- **受影响范围**：本计划新增或修改的全部测试包及直接引用被改公开接口的包测试（`./`、`./internal`、`./internal/domain/...`、`./internal/adapter/outbound/storage/paths/...`、`./internal/adapter/outbound/storage/settings/...`、`./internal/adapter/outbound/storage/jsonc/...`、`./internal/adapter/outbound/update/...`、`./internal/adapter/outbound/sync/...`、`./internal/adapter/outbound/i18n/...`、`./internal/adapter/inbound/daemon/...`、`./internal/adapter/inbound/tui/...`、`./internal/adapter/inbound/cli/...`、`./internal/app/...`、`./scripts/...` 及 `node --test adapters/pi/__tests__/*.test.ts`）
- **全量**：`go test -race -shuffle=on -count=1 ./... && python3 scripts/release_scripts_test.py && node --test adapters/pi/__tests__/*.test.ts && TMP_BUILD="$(mktemp -d)" && trap 'rm -rf "$TMP_BUILD"' EXIT && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o "$TMP_BUILD/agent-hud-darwin-arm64" ./cmd/agent-hud && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$TMP_BUILD/agent-hud-linux-amd64" ./cmd/agent-hud && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o "$TMP_BUILD/agent-hud-windows-amd64.exe" ./cmd/agent-hud`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 跨平台 `PathManager`、绝对 `AGENT_HUD_DATA_DIR`/空 `DataDir` 安全化、统一装配与 `agent-hud path` 首条端到端闭环 | — | 既有 `paths.{DataDir,HomeDir,AcquireFileLock,TryAcquireSharedLock,OpenPinnedRoot}`、`cli.Runner` | `paths.ValidateDataDirEnv`、`StableBinaryPath("")==""`、`port.{ExpectedBinaryIdentity,FrozenPathManifest,PathConfigReport,PathConfigurator,PathUseCase}`、`port.BinaryStatus` 扩展、`port.UninstallJournalTargets` 冻结字段、`cli.NewDefaultRunnerWithOptions`、`app.PathService`、`agent-hud path` CLI |
| T02 共享纯领域 `semver`、全局 `update` 配置块、`config apply --patch-json` 分类与 Fail-Closed `EffectiveNetworkPolicy` | — | 既有 `config` 包、`jsonc.Store`、`cli/config_lifecycle_cmd.go`、`daemon.CompareSemver` | `semver.{Parse,Compare,IsStableTag}`、`config.UpdateSpec`、`config.EffectiveNetworkPolicy.{UpdateCheck,UpdateAutoApply,UpdateMode}`、`cli.classifyConfigFieldKind`（拒 JSON 字符串整数）、`schemas/config.schema.json` `update` 节 |
| T03 5 态 14 行发布事务与 Windows rename-aside、`InstallToStable` 锁内防降级、生命周期入口（`init`/`setup`/`config --wizard`）与对称安装脚本（`install.sh`/`install.ps1`） | T01, T02 | T01 `port.PathConfigurator`/`cli.NewDefaultRunnerWithOptions`、T02 `semver.Compare`、既有 `WizardOptions.Env` | `.agent-hud-publish-tx.json` 5 态 14 行恢复真值表（含 `rollback_pending`）、`.agent-hud-gen-invalidated.json`、`scripts/testdata/publish_tx_matrix.json`、`paths.{AcquirePublishLock,ErrUnrecoverablePublishTx,ErrPublishLockBusy,ErrPublishLockUnverifiable,ReplaceBinaryWithTx,RecoverInterruptedPublishTx,OldBinaryNameRegex,UpdateTempNameRegex,LockTempNameRegex}`、`BinaryInstaller.CleanupStaleOldBinaries`、`InitApplyRequest.NoModifyPath`、`tui.Deps.{Version,Binary,Path}`、`scripts/install.{sh,ps1}` 与 `ensure-binary.{sh,ps1}` 锁内恢复/防降级（含 Windows 原生 PowerShell 行为测试） |
| T04 两层无环 `SweepOrphans` 与 `uninstall --plan/--apply` 双检查点代际防重装、`PreservedPaths` 及更新缓存清理 | T01, T03 | T01 `port.PathConfigurator.{SnapshotManagedPath,UninstallPathForUninstall}` 与 `UninstallJournalTargets`、T03 `AcquirePublishLock`/`RecoverInterruptedPublishTx`/`.old`/`.upd`/`.agent-hud.lock.tmp.*` | 两层无环 `paths.SweepOrphans`（含 `SweepReport.{BinaryBlockReason,BinaryBlockMessage}`）、`port.PurgeOptions` 双检查点回调、`port.UninstallJournalStep.{BinaryDeleteAttempted,BinaryRemoved,PreservedPaths}`、`port.UninstallStepResult.PreservedPaths`、`UninstallCleaner` `purge.binary` 事务前置恢复+代际三分支映射表、`purge.cache` 两层更新锁防护 |
| T05 官方锚定 `ReleaseFetcher`（含续租回调）、`ArchiveVerifier`、`PostApplyRunner` 与 `update.flock` 状态存储 | T02 | T02 `semver.IsStableTag`、既有 `paths.{TryAcquireSharedLock,TryAcquireFileLock,ProbePIDLiveness}` | `port.{PendingUpdateAttempt,UpdateState,UpdateCheck,PostApplyAction,UpdateReport}`、`port.{ReleaseFetcher,ArchiveVerifier,PostApplyRunner,UpdateStateStore,BackgroundUpdateTrigger,ManagedAssetReconciler,UpdateUseCase}`、`app.{RedactUpdateCheck,RedactUpdateReport}`、`update.{HTTPFetcher,StdlibArchiveVerifier,ExecPostApplyRunner,StateStore}` |
| T06 两层无环 5 锁 `CommitStagedBinary`、写锁内代际联动 `UpdateService` 与 `agent-hud update` CLI | T01, T02, T03, T05 | T01 `port.PathConfigurator.RepairManagedSymlinkForUpdate`、T03 `ReplaceBinaryWithTx`/`RecoverInterruptedPublishTx`、T02 `semver`/`EffectiveNetworkPolicy`、T05 `port.{ReleaseFetcher,ArchiveVerifier,PostApplyRunner,UpdateStateStore}`、`daemon.ShutdownIfOutdated` | `port.BinaryInstaller.{CheckUpdateEligibility,CommitStagedBinary}`、`BinaryManager.{CheckUpdateEligibility,CommitStagedBinary}`、`JSONSettingsStore.{EnsureManagedPiPackageForUpdate,EnsureManagedSkillForUpdate}`、`app.UpdateService`（含 `IsUpdateInCooldown`、120s 预算/150s 续租与 `--post-apply`）、`agent-hud update` CLI |
| T07 统一可信可执行文件身份（`BackgroundTrigger` + `BackgroundUpdateTrigger`）、热路径 60s 防抖、`notify` 低优先级 `Notice` 与 5 语词典 | T02, T05, T06 | T02 `semver`/`EffectiveNetworkPolicy`、T05 `port.{UpdateStateStore,BackgroundUpdateTrigger}`、T06 `app.IsUpdateInCooldown`、`agent-hud update --background --host <h>` | `sync.TrustedExecutableIdentity`（同步与更新触发器统一发前复验）、`sync.BackgroundUpdateTrigger`、`RenderService.SetUpdateSupport` 60s 防抖与 `notify` 低优 `Notice`、5 语 `internal/adapter/outbound/i18n/locales/*.json` 词条 |
| T08 `agent-hud doctor [--fix]` 只读 PATH/更新诊断、中断发布自愈与 `path.symlink` 保守自愈 | T01, T04, T05, T06 | T01 `port.PathConfigurator.{InspectPath,RepairManagedSymlinkIfOwned}`、T04 两层无环 `SweepOrphans`、T05 `UpdateStateStore.LoadState`/`RedactUpdateCheck`、T06 更新状态契约 | `DoctorReport.Update` 只读摘要、`RepairService` `id="path.symlink"` 保守修复与 `verifyPostConditions`、`doctor` 文本/JSON 输出扩展 |
| T09 发布同步校验（`verify_manifest_sync`）、`SKILL.md`、`SECURITY.md`、5 语 `README*.md` 与三平台安全构建门禁 | T03, T06, T07, T08 | T01–T08 全部 CLI 契约、脚本与安全红线 | `scripts/bump-version.py` `verify_manifest_sync()`（覆盖 `cli/root.go` 与 `mcp/server.go`）、同步更新的 `SKILL.md` / `SECURITY.md` / 5 语 `README*.md`、`TestCodex\|TestUnifiedSkill` 与 `mktemp -d` 三平台交叉构建验证 |

---

### 任务 1：跨平台 `PathManager`、绝对 `AGENT_HUD_DATA_DIR`/空 `DataDir` 安全化、统一装配与 `agent-hud path` 首条端到端闭环

**交付与验证**：打通首条端到端用户闭环 `agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`，一次定义完整 `ExpectedBinaryIdentity` / `FrozenPathManifest` / `UninstallJournalTargets`（含 `BinaryFrozen` 与 `FrozenBinaryPublishGenID`）冻结结构及统一 `PathConfigurator` 装配入口（全仓共享同一实例且测试强制内存 `winEnvPathStore` + 真实注册表访问守卫）：统一 Go/Pi 严格 fail-closed 校验非空 `AGENT_HUD_DATA_DIR`（**绝不做 `TrimSpace`/`.trim()`** 保合法尾随空格；POSIX 须 `/` 开头，Windows 须盘符根 `^[A-Za-z]:[\\/]` 或两段 UNC；**非法立即返 `""` 严禁回退 `XDG_DATA_HOME`/`LOCALAPPDATA`/`HOME`**），`StableBinaryPath` 空 `DataDir` 返 `""` 绝不回退裸名；跨 `DataDir` 由独立于 `TMPDIR` 的用户级 PATH 共享锁串行（位于全局锁偏序最末位）；POSIX 新建直调 `os.Symlink`、悬空受管断链修复在 `OpenPinnedRoot` 内紧邻 `root.Remove` 前复验 `Lstat+ModeSymlink+SameFile+Readlink` 再 `os.Symlink`（禁覆盖式 `Rename`）、macOS Bash `.bash_profile → .bash_login → .profile` 优先序、专用 `writeRCFileIfUnchanged`（新文件 `O_CREATE|O_EXCL` 统一 `0600`，已有文件严格保留 `origInfo.Mode().Perm()` 并将 `SameFile+SHA-256` 校验紧邻 `root.Rename` 前执行）、`blockSha256` 漂移保护与元数据写失败补偿回滚；Windows 类型感知 `HKCU\Environment\Path`（保 `REG_EXPAND_SZ`、幂等继承 `addedByAgentHUD`、写后回读、锁外 2s 预算广播）。覆盖 ADDED Requirement 1 全部 6 个 Scenario 与空/非法 `DataDir` 回归。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/path_common.go`（`PathManager`、用户级 PATH 共享锁、`writeRCFileIfUnchanged`〔新建 `0600`、已有保留原权限〕、`installGenId` 随 `binarySha256`/`binaryPublishGenId` 轮换规则、`InspectPath`/`InstallPath`/`RepairManagedSymlinkIfOwned`/`RepairManagedSymlinkForUpdate`/`UninstallPath`/`UninstallPathForUninstall`/`SnapshotManagedPath`）
- 创建：`internal/adapter/outbound/storage/paths/path_unix.go`（`//go:build !windows` 平台默认占位）
- 创建：`internal/adapter/outbound/storage/paths/path_windows.go`（`//go:build windows`，`golang.org/x/sys/windows/registry` 与锁外 2s 总预算 `user32.dll` `SendMessageTimeoutW` 实现真实 `winEnvPathStore`）
- 创建：`internal/app/path_service.go`（`PathService` 编排与脱敏输出）
- 创建：`internal/adapter/inbound/cli/path_cmd.go`（`agent-hud path <status|install|uninstall> [--no-modify-path] [--json]` 解析与退出码 `2` 校验）
- 修改：`internal/port/inbound.go`（扩展 `BinaryStatus` 7 字段〔含 `PublishLockWarning`〕、`BinaryInstallResult.PathResult`、新增 `ExpectedBinaryIdentity`/`FrozenFileIdentity`/`FrozenRCEntry`/`FrozenWindowsPath`/`FrozenPathManifest`（含 `BinaryPublishGenID`）/`PathConfigReport`/`PathUseCase`，并在 `UninstallJournalTargets` 一次性新增 `BinaryFrozen`/`FrozenBinarySHA256`/`FrozenBinaryPublishGenID`/`FrozenBinaryFileIdentity`/`FrozenPath`/`UpdateStageDir`）
- 修改：`internal/port/outbound.go`（新增 `PathInstallOptions`/`PathUninstallOptions`/`PathConfigurator`）
- 修改：`internal/adapter/outbound/storage/paths/paths.go`（新增 `ValidateDataDirEnv` 对非空 `AGENT_HUD_DATA_DIR` 不做 `TrimSpace`、按平台严格校验绝对路径拒相对与 Windows `C:rel`；`DataDir(env)` 遇到非法非空 `AGENT_HUD_DATA_DIR` 立即返 `""` 严禁回退 `XDG_DATA_HOME`/`LOCALAPPDATA`/`HOME`；`StableBinaryPath(env)` 在 `DataDir == ""` 时返回 `""`）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（新增 `WithBinaryPathConfigurator` 选项并修正 `InspectBinary` 的 `PathEffective`/`PathShadowed`/`ManagedSymlink*`/`PathConfig*`/`PublishLockWarning`〔只读探测以下三类人工恢复边界并输出脱敏指引，零写盘零删锁：① `LockUnknown` `bin/agent-hud.lock`；② 旧死锁+未闭合 `tx` 或损坏 `tx`；③ 即使无 `tx` 与无锁时损坏/符号链接/不可读的 `.agent-hud-gen-invalidated.json`〕与基于真实写入路径安全转义的分态 `pathGuidance`）
- 修改：`internal/app/lifecycle_redact.go`（扩展 `RedactBinaryStatus`〔含 `PublishLockWarning` 脱敏〕/`redactBinaryInstallResult`/`redactUninstallJournal`，新增 `RedactPathConfigReport`）
- 修改：`internal/adapter/inbound/cli/root.go`（`Deps.Path`、新增 `NewDefaultRunnerWithOptions(env, ...RunnerOption)` 让 `BinaryManager`/`PathService`/`InitService`/`DoctorService`/`RepairService`/`UninstallCleaner` 共享同一 `PathConfigurator`，注册 `case "path":` 与用法行）
- 修改：`adapters/pi/binary.ts`（非空 `AGENT_HUD_DATA_DIR` 不做 `.trim()` 保留尾随空格、严格绝对路径校验且非法即返 `""` 严禁回退 `$HOME`）
- 测试：`internal/adapter/outbound/storage/paths/path_manager_test.go`、`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/path_cli_test.go`、`adapters/pi/__tests__/review_fixes.test.ts`

**接口**：
- 消费：既有 `paths.{HomeDir,IsRepoOverlapDir,TryAcquireSharedLock,AcquireFileLock,OpenPinnedRoot}`、`cli.Runner`
- 产出：
  - `paths.ValidateDataDirEnv(env map[string]string) (string, error)`、`paths.StableBinaryPath(map[string]string{}) == ""`
  - `port.{ExpectedBinaryIdentity,FrozenPathManifest,PathConfigReport,PathConfigurator,PathUseCase}`
  - `paths.NewPathManager(opts ...PathOption) *PathManager`（含 `WithPathGOOS`、`WithWinEnvPathStore`、`WithDisallowRealWindowsRegistry`、`WithBeforeSymlinkRemoveHook`、`WithBeforeRCCommitHook`、`WithBeforeMetaWriteHook`）
  - `paths.WithBinaryPathConfigurator(pm port.PathConfigurator) BinaryOption`、`cli.NewDefaultRunnerWithOptions(env, ...RunnerOption)`

- [x] **步骤 1：写失败测试**（隔离 env 显式覆盖 `AGENT_HUD_DATA_DIR`/`AGENT_HUD_NO_MODIFY_PATH`/`ZDOTDIR`，Windows 用例强制注入共享内存 `winEnvPathStore` + 真实注册表访问失败守卫）

  1. `TestPathCLI_LinuxUserBinAlreadyInPathSkipsRC`：Linux 模拟环境、`~/.local/bin` 已在 `PATH`、稳定二进制已就位，执行 `agent-hud path install --json` → 断言退 `0`、软链指向稳定路径、`rcAction == "already_in_path"`、`reloadRequired == false`、零 rc 创建、落盘 `0600` `.agent-hud-path-managed.json` 含 `installGenId` 与 `binarySha256`。
  2. `TestPathCLI_DarwinZshZDOTDIRBashLoginPrecedenceAndTrailingNewline`：macOS 环境设自定义 `ZDOTDIR` 且 `$ZDOTDIR/.zshrc`（权限 `0600`）末尾无换行符、另设既有 `~/.bash_login`（无 `~/.bash_profile`、权限 `0644`）→ 连续两次 `zsh` `path install --json` 后切 `bash` 再执行一次，另测新建不存在的 `.profile` → 断言首次补前置换行且 `$ZDOTDIR/.zshrc` 仍保持 `0600` 零放宽、`pathGuidance` 含真实转义 `$ZDOTDIR/.zshrc` 的 `source` 而非 `echo ... >>`；第二次 `up_to_date` 零字节变化且 `installGenId` 不变；第三次写入 `~/.bash_login`（绝不新建遮蔽性的 `~/.bash_profile` 且保留 `0644`）并合并保留两份 `rcFiles[]` 及 `blockSha256`；新建 `.profile` 权限为 `0600`。
  3. `TestPathCLI_POSIXThreeStateFinalCommitRaceCrossDataDirAndMetaRollback`：测试① 严格互斥软链判定——稳定目标缺失时即使已有指向 `stablePath` 的悬空软链也直接返 `stable_binary_missing` 零删除、有效软链返 `up_to_date`、常规文件/第三方（含悬空）软链返 `skipped_foreign`、**无受管元数据但词法等价的悬空软链（如 `/home/u/data/bin/missing/../agent-hud`）返 `skipped_foreign` 零删除**、新建时 `os.Symlink` `EEXIST` 拒覆盖、具备有效 `.agent-hud-path-managed.json` 登记 `symlinkPath` 与精确 `symlinkTarget` 匹配的受管悬空断链修复通过 `WithBeforeSymlinkRemoveHook` 在最终 `Lstat+ModeSymlink+SameFile+Readlink` 复验紧邻 `root.Remove` 前模拟被替换为第三方常规文件 → 断言返 `skipped_foreign`、**零调用 `root.Remove` 且第三方文件原样保留**；② 符号链接 `~/.zshrc` 与 `WithBeforeRCCommitHook`（在临时文件 `Sync+Close` 后紧邻 `root.Rename` 前模拟外部编辑器修改 `~/.zshrc`）返 `skipped_concurrent_modification` 零覆盖；③ 两个不同 `DataDir` 与不同 `TMPDIR` 并发操作同一 `$HOME` 经用户级 PATH 共享锁串行零损坏；④ 无标记 `conf.d/agent-hud.fish` 返 `skipped_foreign`，受管 `agent-hud.fish` 卸载为空删文件；⑤ 用户改动受管块内部（`blockSha256` 失配）时卸载保守保留；⑥ 模拟 `.agent-hud-path-managed.json` 写失败自动回滚本次写入且未漂移的软链与 rc 块。
  4. `TestPathCLI_CorruptMarkerMissingBinaryRelativeAndEmptyDataDir`：测试单边/重复标记块返 `skipped_corrupt_marker`；稳定二进制缺失返 `reason=="stable_binary_missing"` 退 `1`；`AGENT_HUD_DATA_DIR=rel/dir` 或 `C:rel`（即使同时设置了有效 `HOME` 与 `XDG_DATA_HOME`）`paths.DataDir(env)` 立即返 `""`（严禁回退 `$HOME`）且 `path install` 返 `reason=="invalid_data_dir"` 退 `1`；合法尾随空格绝对 `AGENT_HUD_DATA_DIR` 保留原样且显式 `env` 不回退 `os.Getenv`；断言 `paths.StableBinaryPath(map[string]string{}) == ""` 且空 `DataDir` 下卸载/触发不产生裸名或相对目标。
  5. `TestPathManager_WindowsHKCUExpandSZIdempotentOwnershipAndLockFreeBroadcast`：内存 `winEnvPathStore` 模拟 `REG_EXPAND_SZ`（含 `%USERPROFILE%\bin`）与 `REG_SZ` 字面量对比，连续两次 `InstallPath` 断言第二次保持 `addedByAgentHUD == true`（且 `binarySha256` 变化时轮换 `installGenId`）、广播在释放 `PATH Shared Lock` 与 `bin/agent-hud-publish.flock` 之后调用、写后回读验证；再 `UninstallPath` 仅移除 `<DataDir>\bin` 保留 `%USERPROFILE%\bin` 与 `REG_EXPAND_SZ`；测试安装前已存在条目记录 `addedByAgentHUD == false` 且卸载不移除；测试含分号目录拒写。
  6. `TestPathCLI_NoModifyPathOptOutDoesNotBlockExplicitUninstall`：`--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1` 下 `path install` 返 `opt_out`（退 `0` 零写盘），设 `AGENT_HUD_NO_MODIFY_PATH=1` 执行 `path uninstall` 仍正常卸载；非法参数退 `2` 输出单行 JSON 错误信封且 stderr 为空。
  7. `TestInspectBinary_PiAndDataDirAlignment`（`binary_test.go` + `adapters/pi/__tests__/review_fixes.test.ts`）：验证 `InspectBinary` 在 `stableExists == false` 时 `pathShadowed == false`、软链生效时 `pathEffective == true && pathGuidance == ""`、共享同一 `PathConfigurator` 实例；Pi 侧验证 `AGENT_HUD_DATA_DIR` 绝对路径优先、保留尾随空格并拒绝相对路径。
  8. `TestInspectBinary_PublishLockAndInvalidatedGenWarningReadOnly`（`binary_test.go`）：覆盖 `InspectBinary` 只读诊断全部三类人工恢复边界（① 0 字节/截断死 PID/符号链接/目录 `LockUnknown` `bin/agent-hud.lock`；② 旧死锁+未闭合 `tx` 或损坏 `tx`；③ **无锁无 `tx` 时损坏 JSON 与符号链接 `.agent-hud-gen-invalidated.json`**）→ 断言 `PublishLockWarning` 非空且已脱敏、不创建任何锁/目录/事务、原损坏文件与符号链接目标完整保留，且正常合法记录或不存在时 `PublishLockWarning == ""`（零误报）。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestPath|TestInspectBinary' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli`
  预期：编译/断言失败——`PathConfigurator`/`PathManager`/`path` 命令及新增字段尚未实现。

- [x] **步骤 3：最小实现**

  1. 在 `internal/port/inbound.go` 与 `internal/port/outbound.go` 定义全部 PATH 端口、报告、`ExpectedBinaryIdentity` 与 `FrozenPathManifest` / `UninstallJournalTargets` 冻结字段。
  2. 更新 `paths/paths.go`（`ValidateDataDirEnv`、绝对 `AGENT_HUD_DATA_DIR`、`StableBinaryPath` 空 `DataDir` 返 `""`）与 `adapters/pi/binary.ts`。
  3. 实现 `paths/path_{common,unix,windows}.go`（独立于 `TMPDIR` 的用户级 PATH 共享锁、直接 `os.Symlink`、悬空受管断链紧邻 `root.Remove` 前复验+`os.Symlink`、macOS Bash 启动文件优先序、`writeRCFileIfUnchanged`、`blockSha256`、`installGenId` 随 `binarySha256`/`binaryPublishGenId` 轮换规则、Windows 类型感知/幂等 `addedByAgentHUD`/锁外 2s 预算广播、元数据写失败同等级补偿回滚）。
  4. 更新 `paths/binary.go`（`WithBinaryPathConfigurator`、`InspectBinary` 与安全转义分态 `pathGuidance`）、`app/path_service.go`、`app/lifecycle_redact.go`、`cli/path_cmd.go` 与 `cli/root.go`（`NewDefaultRunnerWithOptions` 统一装配）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestPath|TestInspectBinary' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli && node --test adapters/pi/__tests__/review_fixes.test.ts && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T01): add cross-platform PathManager, strict DataDir/StableBinaryPath, unified runner wiring, and agent-hud path CLI"`

红转绿记录：先行红绿。红：Go `TestPath*|TestInspectBinary*` 编译失败缺新端口/实现，Pi `review_fixes.test.ts` 断言失败（回退 HOME 未优先 `AGENT_HUD_DATA_DIR`）。绿：29 个 Go 测试、4 个 Pi 测试、`CGO_ENABLED=0 go vet ./...`、`GOOS=windows go vet` 及 `. ./internal` 架构门禁全绿。

---

### 任务 2：共享纯领域 `semver`、全局 `update` 配置块、`config apply --patch-json` 分类与 Fail-Closed `EffectiveNetworkPolicy`

**交付与验证**：提前落地共享纯领域 SemVer 2.0.0 严格解析与比较器（消除 T03 依赖前向缺口）并由 `daemon.CompareSemver` 复用；在配置领域、`schemas/config.schema.json`、`jsonc/store.go` 与 `cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 及 JSON 字符串分支类型拒绝）全链路支持顶层 `update.mode`（`"auto"|"notify"|"off"` 默认 `"auto"`）与 `update.checkIntervalHours`（`1..168` 默认 `24`，`config apply --patch-json` 仅收原生 JSON 整数并拒收 JSON 字符串 `"48"` 与浮点 `48.5`，保留普通 CLI `--set` 兼容），全路径禁止 `hostOverrides.<h>.update`，并分别验证默认基线 `24` 与显式全局基线 `48` 的工作区单调收紧与 `SecurityWarning`。覆盖 MODIFIED Requirement 4。

**文件**：
- 创建：`internal/domain/semver/semver.go`（`Version`、`Parse(raw string) (Version, bool)`、`Compare(a, b string) (int, bool)`、`IsStableTag(tag string) bool`）
- 创建：`internal/domain/semver/semver_test.go`
- 修改：`internal/adapter/inbound/daemon/shutdown.go`（`CompareSemver` 委托 `semver.Compare`）
- 修改：`internal/domain/config/profile.go`（新增 `UpdateSpec`、`DefaultUpdateMode = "auto"`、`DefaultUpdateCheckIntervalHours = 24`、`Profile.Update`、`UpdateModeValue()`、`UpdateCheckIntervalHoursValue()`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`/`overlayProfileFields`/`cloneProfile` 支持 `Update`；`MergeWorkspaceOverlay` 拦截工作区放宽 `update.mode`（含全局 `behavior.offline = true`）或缩短低于全局生效基线 `24`/显式值的 `update.checkIntervalHours` 并产出 `SecurityWarning`）
- 修改：`internal/domain/config/validate.go`（校验 `update.mode`、`update.checkIntervalHours` `1..168`、递归剥离 `hostOverrides.<h>` 前显式拒绝 `parts[2] == "update"`、`isKnownPath` 与 `validatePartsAndCoerce` 覆盖 `update.*`）
- 修改：`internal/domain/config/diff.go`（`diffProfileAt`、`isEmptyProfile` 覆盖 `Update`）
- 修改：`internal/domain/config/network_policy.go`（`EffectiveNetworkPolicy` 新增 `UpdateCheck bool`、`UpdateAutoApply bool`、`UpdateMode string`，遵守 `loadErr != nil` / `Offline`（含 `hostOverrides.<h>.behavior.offline`）Fail-Closed 与单调收紧）
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`validateAndNormalizeProfileAST` 在 `inHostOverride && key == "update"` 时直接拒绝〔含空对象 `{}`〕，顶层 `update` 校验 Object、`update.mode` 校验 String、`update.checkIntervalHours` 校验严格 JSON 整数）
- 修改：`internal/adapter/inbound/cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 注册 `update.mode` (`kindString`) 与 `update.checkIntervalHours` (`kindInt`)、显式拒绝 `hostOverrides.*.update`，并在 `coercePatchASTValue` 的 JSON 字符串分支对 `update.checkIntervalHours` 拒绝 JSON 字符串）
- 修改：`schemas/config.schema.json`（顶层增加 `update` 引用 `#/$defs/updateSpec`，`hostOverrideProfile` 不含 `update`）
- 测试：`internal/domain/config/update_config_test.go`、`internal/adapter/outbound/storage/jsonc/store_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`

**接口**：
- 消费：既有 `config` 包、`jsonc.Store`、`cli/config_lifecycle_cmd.go` 与 `schemas/config.schema.json`
- 产出：
  - `semver.{Parse, Compare, IsStableTag}`
  - `config.UpdateSpec{Mode string, CheckIntervalHours *int}`
  - `config.EffectiveNetworkPolicy.{UpdateCheck, UpdateAutoApply, UpdateMode}`

- [x] **步骤 1：写失败测试**

  1. `TestSemverParseAndCompare200`（`semver_test.go`）：验证 `v2.0.2 < 2.0.3`、SemVer 2.0.0 数值预发布序（`2.0.3-rc.2 < 2.0.3-rc.10 < 2.0.3`）、剥离 `+build`、拒 `"dev"`/`""`/`"2.0"`、`IsStableTag("v2.0.3") == true` / `IsStableTag("v2.0.3-rc.1") == false`。
  2. `TestUpdateConfigWorkspaceTighteningAndPolicy`（`update_config_test.go`）：
     - 独立子用例 A（默认基线）：全局仅设 `update.mode = "off"`（或 `behavior.offline = true`），未设 `checkIntervalHours`（生效基线 `24`），工作区设 `update.mode = "auto"` 与 `update.checkIntervalHours = 1` → 剥离两项、产 2 条 `SecurityWarning`、生效间隔仍为 `24`；
     - 独立子用例 B（显式基线）：全局显式设 `update.checkIntervalHours = 48`、`update.mode = "notify"`，工作区设 `update.checkIntervalHours = 1` → 剥离并产 `SecurityWarning`、生效间隔保持 `48`；
     - 验证 `hostOverrides.claude.behavior.offline = true` 使 `ResolveEffectiveNetworkPolicy(..., "claude", ...)` 强制 `UpdateCheck == false && UpdateAutoApply == false`；验证 `hostOverrides.claude.update` 在 `ValidateProfile`/`isKnownPath`/`validatePartsAndCoerce` 均被拒；`loadErr != nil` 强制禁更。
  3. `TestCLIConfigApply_UpdatePatchJSONNativeIntStringRejectAndHostOverride`（`config_lifecycle_cli_test.go` + `store_test.go`）：使用真实参数 `agent-hud config apply --patch-json '{"set":{"update.checkIntervalHours":48,"update.mode":"notify"}}'` 验证原生 JSON 整数成功写入且 `config inspect` 读回 `48`；验证 `--patch-json '{"set":{"update.checkIntervalHours":"48"}}'`（JSON 字符串）、`48.5`（浮点）、`0|169`（越界）与 `{"set":{"hostOverrides.claude.update.mode":"off"}}` 均被拒绝；验证普通 `--set update.checkIntervalHours=48` 兼容通过；验证 JSONC 配置文件中 `"hostOverrides":{"claude":{"update":{}}}` 空对象亦被 `jsonc.Store` AST 拒绝。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -count=1 ./internal/domain/semver ./internal/domain/config -run 'TestSemver|TestUpdateConfig' && go test -race -count=1 -run 'TestCLIConfigApply_UpdatePatchJSON' ./internal/adapter/inbound/cli`
  预期：失败——缺少 `semver` 包、`Profile.Update` 及 `classifyConfigFieldKind` `update` 映射。

- [x] **步骤 3：最小实现**

  1. 创建 `internal/domain/semver/semver.go` 并让 `daemon/shutdown.go` 复用 `semver.Compare`。
  2. 同步更新 `profile.go`、`merge.go`、`validate.go`、`diff.go`、`network_policy.go`、`jsonc/store.go`、`cli/config_lifecycle_cmd.go` 与 `schemas/config.schema.json`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/domain/semver ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/daemon && go test -race -count=1 -run 'TestCLIConfig' ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T02): add domain semver, global update config, patch-json type enforcement, and fail-closed policy"`

红转绿记录：先行红绿。红：`semver` 无非测试文件、`Profile.Update`/`UpdateModeValue` 未定义。绿：122 个领域/存储/守护测试 + 18 个 CLI 配置测试 + 2 个架构门禁测试 + `CGO_ENABLED=0 go vet ./...` 全绿。

---

### 任务 3：5 态 14 行发布事务与 Windows rename-aside、`InstallToStable` 锁内防降级、生命周期入口（`init`/`setup`/`config --wizard`）与对称安装脚本（`install.sh`/`install.ps1`）

**交付与验证**：实现 `.agent-hud-publish-tx.json`（5 态含持久化回滚态 `rollback_pending` 与 14 行严格互斥封闭可重入恢复真值表、严格 `txId`/`publishGenId` `^[0-9a-f]{16}$`、精确 `targetName` + 专属 `oldName`/`tmpName` 正则互异校验、删除 `tmpName` 前常规文件+`newSha256` 校验）、`.agent-hud-managed.json` 向后兼容选填 16-hex `publishGenId`（每次实际发布含同摘要重装生成新随机 16-hex 代际）及 Windows rename-aside（`.agent-hud.old.<ts>.<pid>.<4hex>.exe` + 独立命名 `.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]`）；`InstallToStable` 消费 T02 `semver.Compare` 在持 `bin/agent-hud-publish.flock` 内先恢复事务、先验归属活摘要（无归属第三方直接 fail-closed 拒覆盖）再比版本，默认不降级更高受管稳定版；集成受管 PATH 自动接入至 `init --apply`、`setup`、`config --wizard`（复用既有 `WizardOptions.Env` 与 `SetPathConfigurator` 可选注入，零破坏既有测试构造点）、`scripts/install.sh` 与新增 `scripts/install.ps1`；建立共享数据驱动事务 fixture（`scripts/testdata/publish_tx_matrix.json`），同步更新 `ensure-binary.{sh,ps1}` 共用同一 5 态 14 行恢复真值表、写入 16-hex `publishGenId`、无归属拒覆盖与防并发降级，并新增 Windows 原生 PowerShell 运行时行为测试（CI `Go Test (windows-amd64)` 自动执行）与全仓共享内存 `winEnvPathStore`。覆盖 ADDED Requirement 4、ADDED Requirement 3 事务恢复 Scenario 与 MODIFIED Requirements 1 & 2。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/publish_tx.go`（`AcquirePublishLock`〔永久 OS 内核锁 `bin/agent-hud-publish.flock EX` + 锁内先写满完整令牌临时文件 `.agent-hud.lock.tmp.<pid>.<8hex>` 再经 `os.Link` 精确目标硬链原子无覆盖发布并复验非符号链接+`SameFile` 一致的兼容旧版 `bin/agent-hud.lock`（专属严格完整令牌解析器仅接受带 `\n`/`\r\n` 的现代 `^pid=([1-9][0-9]*)-modern-([0-9]+)-([0-9a-zA-Z]+)\r?\n$`、旧版脚本 `^pid=([1-9][0-9]*)\r?\n$`、旧版 Go `^([1-9][0-9]*)-([0-9]+)-([0-9]+)\r?\n$`，截断/空/符号链接/目录一律归 `LockUnknown`；仅文件系统不支持硬链或宿主缺可用精确硬链原语时回退独占创建）；`LockAlive` 返 `ErrPublishLockBusy`，`LockUnknown` 绝不强拆并返可区分 `ErrPublishLockUnverifiable`；回收任意死锁前紧贴删除点复用 `removeLockIfUnchanged` 复验非符号链接+`SameFile`+逐字节令牌防误删旧版替换活锁；回收旧版死锁时**绝不覆写共享 `.agent-hud-managed.json`**，而是复验死锁未变后将收集的旧 `publishGenId` 合并去重、先校验最终序列化 JSON 字节 `<= 64 KiB`（超限禁截断禁淘汰并保留原有效文件与旧死锁立即返 `ErrUnrecoverablePublishTx`）再原子写入仅现代进程读写的独立记录 `.agent-hud-gen-invalidated.json`（写/读错不删锁），若同时存在 `.agent-hud-publish-tx.json` 则禁止删锁/恢复并立即返 `ErrUnrecoverablePublishTx`；退出按令牌+`SameFile` 先释旧锁再释内核锁）〕、`PublishTx` 完整 5 态含 `rollback_pending` 与 `oldPublishGenId`/`newPublishGenId`、严格 `^[0-9a-f]{16}$` 长度校验、精确 `targetName` + 专属 `oldName`/`tmpName` 正则互异与 `tmpName` 类型/摘要校验、`RecoverInterruptedPublishTx`〔**无事务提前返回前先统一校验 `.agent-hud-gen-invalidated.json` 完整性**，损坏/符号链接/非法 Schema 或 hex/读错均返 `ErrUnrecoverablePublishTx`；有事务时前置校验 `.agent-hud-gen-invalidated.json` 与 `.agent-hud-managed.json` 代际一致性绝不重授已失效代际；5 态 14 行封闭可重入恢复真值表〕、`ReplaceBinaryWithTx`〔持内核锁+现代兼容锁下写入新 `prepared` 事务前，复验 `.agent-hud-gen-invalidated.json`；升级路径旧归属代际已失效时先原子将其规范化为 `""` 再以 `oldPublishGenId=""` 建事务；**首次安装路径（`oldSha256==""`）核验遗留 `.agent-hud-managed.json`（合法常规匹配 `targetName` 的受管悬空归属先安全清理再建事务且新代际不碰撞；符号链接/损坏/不匹配则 fail-closed 拒发零写 `tx`）**；且确保 `newPublishGenId ∉ invalidatedPublishGenIds`，严禁创建违反恢复前置不变量的新事务〕、`ErrUnrecoverablePublishTx`/`ErrPublishLockBusy`/`ErrPublishLockUnverifiable`、`OldBinaryNameRegex`、`UpdateTempNameRegex`、`LockTempNameRegex`、`CleanupStaleOldBinaries`）
- 创建：`scripts/install.ps1`（Windows 对称安装脚本：支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`）
- 创建：`scripts/testdata/publish_tx_matrix.json`（Go / `ensure-binary.sh` / `ensure-binary.ps1` 共用的 5 态 14 行、前置元数据代际一致性与非法输入数据驱动恢复测试向量，含同摘要双崩溃与旧版介入清空代际组合用例）
- 创建：`scripts/ensure_binary_ps1_test.go`（Windows 原生运行 `powershell.exe`/`pwsh` 驱动 `scripts/ensure-binary.ps1` 与 `scripts/install.ps1` 的完整行为测试：消费 `publish_tx_matrix.json` 全 Windows 恢复行、移入失败回滚、二次崩溃重入、同摘要 `rollback_pending` 保留 `oldPublishGenId`、损坏 `tx` 零删、第三方占坑默认/`AGENT_HUD_FORCE=1` 均拒执行拒覆盖、截断死 PID 令牌与目录/符号链接 `bin\agent-hud.lock` 均归 `LockUnknown` 零越界写入、以及全部 4 组 Windows 内核锁模式互操作测试〔`Go SH + PS1 SH` 并发共存、`Go EX + PS1 SH` 互斥、`Go SH + PS1 EX` 互斥、`Go EX + PS1 EX` 与 `PS1 EX + PS1 EX` `agent-hud-publish.flock` 互斥最大并发数为 `1`〕；POSIX 宿主辅以静态与 `pwsh` 语法解析守卫）
- 修改：`internal/port/inbound.go`（`InitApplyRequest.NoModifyPath bool`）
- 修改：`internal/port/outbound.go`（`BinaryInstaller` 新增 `CleanupStaleOldBinaries(env map[string]string) ([]string, error)`）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（`ManagedBinaryMetadata` 新增选填 `PublishGenID string` `json:"publishGenId,omitempty"`；`InstallToStable` 切换至永久内核锁 `AcquirePublishLock`、复用 `RecoverInterruptedPublishTx`、若目标已存在先验非符号链接常规文件与 `.agent-hud-managed.json` 活摘要〔失配立即 fail-closed 返 `Action="failed", Reason="unmanaged_binary"` 零执行零写 `tx` 零覆盖〕、再 `semver.Compare` 防降级、`ReplaceBinaryWithTx` 及 `WithRenameFn`/`WithVersionProbeFn`/`WithProvenanceWriteHook`）
- 修改：`internal/app/init_service.go`（新增 `SetPathConfigurator(port.PathConfigurator)`；`Apply` 集成 `InstallPath` 与非致命告警）
- 修改：`internal/adapter/inbound/cli/init_cmd.go`（新增 `--no-modify-path` flag 与文本输出）
- 修改：`internal/adapter/inbound/tui/theme.go`、`internal/adapter/inbound/tui/wizard.go`（`tui.Deps` 增 `Version`/`Binary`/`Path`；复用既有 `WizardOptions.Env`，仅新增 `NoModifyPath bool`；`WizardResult` 增 `BinaryResult`/`PathResult`；`finalizeAndSave` 持 `L1a (LOCK_SH)` 依次执行 `InstallToStable` → `InstallPath` → 保存配置 → 绑定所选宿主）
- 修改：`internal/adapter/inbound/cli/root.go`（`setup` 与 `config --wizard` 接受 `--no-modify-path`、`config` 未带 `--wizard` 时传 `--no-modify-path` 直接退 `2`、共享注入 `PathConfigurator`、退出 `AltScreen` 后输出摘要与 `pathGuidance`）
- 修改：`scripts/install.sh`（支持 `--no-modify-path` 与 `--wire <host>` 任意顺序）
- 修改：`scripts/ensure-binary.sh`、`scripts/ensure-binary.ps1`（严格 fail-closed 校验非空 `AGENT_HUD_DATA_DIR` 绝对路径且绝不回退 `$HOME`；统一升级至永久 OS 内核锁 `L1a SH → L1b SH → bin/agent-hud-publish.flock EX`〔POSIX 按 `flock`→`perl`→`python3` fail-closed；Windows 全部三份锁以 `OpenOrCreate`/`ReadWrite`/`FileShare.ReadWrite` 打开并在 offset `0` len `1` 上分别用共享 `LockFileEx`（仅 `LOCKFILE_FAIL_IMMEDIATELY` `0x1`，不设 `LOCKFILE_EXCLUSIVE_LOCK`）实现 `L1a`/`L1b` SH、用排他 `LockFileEx`（`0x3` 或 `$fs.Lock(0, 1)`）实现 `agent-hud-publish.flock` EX〕，并在 `publish.flock` 内部**先写满临时文件再经精确目标语义硬链（POSIX 优先 `perl` `CORE::link` / `python3` `os.link`，仅无二者且受检支持时用 `ln -T`，严禁普通双操作数 `ln`；Windows 用 `CreateHardLinkW`；仅文件系统不支持硬链或宿主缺可用精确硬链原语时回退独占创建）原子发布并复验非符号链接+文件身份一致的兼容旧版 `bin/agent-hud.lock`**（专属严格完整令牌解析器仅认带换行符的三种精确格式，截断/空/目录/符号链接均归 `LockUnknown` 绝不强拆，回收任意死锁前紧贴删除点复验非符号链接+`dev:ino`/`GetFileInformationByHandle`+逐字节令牌，回收旧版死锁绝不覆写共享 `.agent-hud-managed.json` 而是先将旧 `publishGenId` 合并去重、校验最终序列化字节 `<= 64 KiB`（超限拒写保原记录与旧死锁）再写入独立 `.agent-hud-gen-invalidated.json`〔写/读错不删锁〕且若同时存在 `.agent-hud-publish-tx.json` 则立即 fail-closed 拒删锁拒恢复，退出先释旧锁再释内核锁）；共用同一 5 态 14 行含 `rollback_pending` 与无事务前即校验 `.agent-hud-gen-invalidated.json` 完整性的恢复真值表、并在持现代兼容锁写入新 `prepared` 事务前完成步骤 0 规范化（升级路径已失效旧代际规范化为 `""`；首次安装路径核验遗留 `.agent-hud-managed.json`，合法受管悬空归属先安全清理，符号链接/损坏则 fail-closed 拒发）严禁创建违反恢复前置不变量的新事务；使用 `.agent-hud.upd.*`/`.agent-hud.old.*` 命名、目标已存在时先验非符号链接常规文件+`.agent-hud-managed.json` 活摘要匹配〔失配即便 `AGENT_HUD_FORCE=1` 亦 fail-closed 非零退出、零执行 `--version`、零写 `tx`、零覆盖〕、再调 `--version` 且非 `AGENT_HUD_FORCE=1` 时不降级更高受管稳定版、每次实际发布写出新随机 16-hex `publishGenId`）
- 测试：`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/init_cli_test.go`（迁移 L346–404 旧 `.zshrc` 断言并全部使用共享内存 `winEnvPathStore`）、`internal/adapter/inbound/cli/pi_wire_doctor_preview_test.go`（共享内存 `winEnvPathStore`）、`internal/adapter/inbound/tui/wizard_test.go`、`scripts/ensure_binary_test.go`（同步更新 L228 目录断言允许永久 `agent-hud-publish.flock` 与 `lifecycle-binary.flock` 并新增双回收者/跨进程并发发布互斥测试）、`scripts/ensure_binary_ps1_test.go`

**接口**：
- 消费：T01 `port.PathConfigurator`/`cli.NewDefaultRunnerWithOptions`、T02 `semver.Compare`、既有 `WizardOptions.Env`
- 产出：
  - `paths.{AcquirePublishLock, ErrUnrecoverablePublishTx, ErrPublishLockBusy, ErrPublishLockUnverifiable, RecoverInterruptedPublishTx, ReplaceBinaryWithTx, OldBinaryNameRegex, UpdateTempNameRegex, LockTempNameRegex}`、`ManagedBinaryMetadata.PublishGenID`
  - `BinaryInstaller.CleanupStaleOldBinaries(env map[string]string) ([]string, error)`
  - `InitService.SetPathConfigurator(port.PathConfigurator)`

- [x] **步骤 1：写失败测试**

  1. `TestPublishTx_FullRecoveryMatrixAntiDowngradeAndOldCleanup`（`binary_test.go`，驱动 `scripts/testdata/publish_tx_matrix.json`）：覆盖 POSIX 与 Windows GOOS 完整 5 态 14 行封闭可重入恢复真值表与故障注入：① 正常 rename-aside 且每次实际发布生成新 16-hex `publishGenId`；② `rollback_pending`（Row R0a/R0b/R0c）与 `prepared` 全分支（Row 1a–1e），**专项验证 POSIX `oldSha256 == newSha256` 同摘要场景**：(a) Row 1a 落盘 `rollback_pending` 删 `tmp` 后再崩重入命中 R0c 严格保留 `oldPublishGenId = G1`（绝不前滚写 `G2`），(b) 实际 `Rename(tmp, target)` 后未写 `new_activated` 崩溃命中 Row 1d 前滚写 `G2`；③ `old_moved` 全分支（Row 2a/2b/2c）及同步移入失败先写 `rollback_pending` 自动迁回；④ `new_activated` 全分支（Row 3a/3b），**专项验证 Windows `oldSha256 == newSha256` 同摘要 Row 3b 落盘 `rollback_pending` 迁回旧版后再崩重入命中 R0c 严格恢复 `G1`**（绝不前滚写 `G2`）；⑤ `provenance_committed`（Row 4a 删 `tx` 前崩溃恢复）；⑥ 损坏 `tx`、非 16-hex `txId`/`publishGenId`、非法 `targetName`/`oldName`/`tmpName`（含 `tmpName` 指向目录内其他合法基名）或 `tmpName` 类型/摘要失配均返 `ErrUnrecoverablePublishTx` 且**零删除该无关文件与全部事务文件**；⑦ 稳定槽位已存在无归属第三方文件或符号链接时 `InstallToStable` 立即 fail-closed 返 `Action="failed", Reason="unmanaged_binary"`（零执行 `--version`、零写 `tx`、零覆盖原文件）；⑧ 已有归属有效 `2.0.3` 时 `2.0.2` 调 `InstallToStable` 返 `up_to_date`（`newer_stable_preserved`）；⑨ `CleanupStaleOldBinaries` 在未闭合 tx 或稳定缺失时绝不删 `.old`；⑩ **双回收者、混合版本双向互斥、旧死锁+遗留事务组合、截断令牌与硬链目录目标安全测试**：覆盖 (a) 存在已死亡旧版 `bin/agent-hud.lock`（无 `tx`）时多组现代 `AcquirePublishLock`（Go↔Go 与 Go↔`ensure-binary.sh`）并发最大并发数严格为 `1` 且先将旧 `publishGenId` 持久化写入 `.agent-hud-gen-invalidated.json`；(b) 现代已持锁进入临界区时，旧版 HEAD 协议脚本尝试创建 `bin/agent-hud.lock` 被阻塞拒入；(c) **严格令牌解析与目录/符号链接目标测试**：旧版持活锁返 `ErrPublishLockBusy`；0 字节空锁、**PID 有效且已死亡但令牌截断/非法向量**（`pid=<deadPID>-modern-\n`、`pid=<deadPID>-modern-1700000000\n`、`pid=<deadPID>-invalid\n`、缺换行 `pid=<deadPID>`）、以及 `bin/agent-hud.lock` 为**真实目录**或**指向外部目录的符号链接**（覆盖 Go 与 `ensure-binary.sh`）均归 `LockUnknown`、零进入临界区、零目录外写入、绝不强拆并返 `ErrPublishLockUnverifiable`（另测现代写临时锁后、硬链前崩溃零产生空 `bin/agent-hud.lock` 且死 `.agent-hud.lock.tmp.*` 可被清扫）；(d) **双同步屏障确定性交错测试**：屏障 1 置于现代回收者读取旧死锁 D 与旧归属 `(H1, G1)` 之后、写入 `.agent-hud-gen-invalidated.json` 之前——旧版协议参与者 L 回收 D 并发布新二进制 `H2` 与新归属 `(H2, "")` → 断言现代进程绝不覆写 `.agent-hud-managed.json`（盘上完整保留 `(H2, "")`）且退让；屏障 2 置于紧贴 `removeLockIfUnchanged` 前——L 将 `bin/agent-hud.lock` 替换为活锁 `pid=<livePID>\n` → 断言检出 `SameFile`/令牌失配、**绝不删除 L 的活锁**、释放 `publish.flock EX` 并返 `ErrPublishLockBusy`；(e) **旧死锁/旧版完成 + 遗留事务组合测试**：分别测试「旧死锁 + `rollback_pending`/R0c（含写入 `.agent-hud-gen-invalidated.json` 后再注入崩溃）」、「旧死锁 + `provenance_committed`/4a」及「旧版完整发布（无锁、`liveMeta.PublishGenID == ""`）+ 遗留 R0c/4a 事务」→ 全部返 `ErrUnrecoverablePublishTx`、保留 `tx` 与资产，并**直接断言 `G1` 已记录在 `.agent-hud-gen-invalidated.json`（或 `.agent-hud-managed.json` 保持 `""`）绝不被重新授予 `G1`**；(f) **C8a 失效代际后现代正常升级全阶段崩溃恢复测试**：在 C8a 回收完成（`managed=(H1,G1)`、`G1 ∈ invalidatedPublishGenIds`、无 `tx`）状态下升级至 `(H2,G2)`，依次注入 4 处崩溃：① 归属规范化为 `(H1,"")` 后、写 `tx(prepared)` 前崩溃（断言不恢复 `G1`，后续升级可继续）；② 新事务 `prepared`（`oldPublishGenId=""`）后崩溃（可回滚至 `(H1,"")`，绝不重授 `G1`）；③ 新二进制替换后崩溃（可前滚至 `(H2,G2)`）；④ `provenance_committed` 后崩溃（可完成 Row 4a 落地 `(H2,G2)`）；(g) **无遗留事务、无旧锁时的损坏/符号链接 `.agent-hud-gen-invalidated.json` 统一阻断测试**：断言 `RecoverInterruptedPublishTx`、`ReplaceBinaryWithTx`、`InstallToStable` 与 `ensure-binary.{sh,ps1}` 均立即返 `ErrUnrecoverablePublishTx`（零发布、零覆盖/删除、零改写损坏记录）；(h) **目标缺失但遗留 `.agent-hud-managed.json` 的首次安装步骤 0 与崩溃恢复测试**：① 合法常规受管悬空旧归属 `(H1,G1)`（如卸载删完二进制后因 PATH 失败暂留）→ 步骤 0 先安全清理悬空归属并生成 `G2 != G1`，分别在 `prepared` 后（命中 Row 1b 回滚至空态零 `ErrUnrecoverablePublishTx`）与移入后（命中 Row 1d/3a 前滚至 `(H_new,G2)`）注入崩溃验证均可收敛；② 遗留损坏 JSON 或符号链接 `.agent-hud-managed.json` → 步骤 0 立即 fail-closed 拒发（零写 `tx`、原样保留现场）；(i) **`.agent-hud-gen-invalidated.json` 64 KiB 对称写容量守卫测试**：覆盖临界容量（3,446 唯一 16-hex 代际，`<= 65536` 字节正常读写）、临界容量下重复代际去重不增长、以及超限（再合并 1 个新代际 `> 65536` 字节）→ 立即返 `ErrUnrecoverablePublishTx`、保留原有效记录与旧死锁、零静默截断/淘汰。
  2. `TestCLIInitApplyInstallsPathOptOutAntiDowngradeAndNonFatalIO`（`init_cli_test.go`，迁移 L346–404 旧 `.zshrc` 断言，经 `NewDefaultRunnerWithOptions` 共享内存 `winEnvPathStore` + 真实注册表守卫）：覆盖默认写入受管 `.zshrc` 块、`--no-modify-path` 保原样并记 `opt_out`、已有受管 `2.0.3` 不被降级、默认 `.test` 跳过 `InstallPath`、只读 `$HOME` 遇硬 I/O 错非致命告警且返回 `0`。
  3. `TestWizardFinalizeAndSaveInstallsStableBinaryAndPath`（`wizard_test.go`）：共享内存 `winEnvPathStore`，验证 `setup` 保存（含 `len(selectedHosts) == 0`）在 `L1a (LOCK_SH)` 下执行 `InstallToStable` + `InstallPath`、`NoModifyPath: true` 跳过 PATH、非 TTY `setup --no-modify-path` 与 `config --wizard --no-modify-path`（合法组合）仍退 `2`（因非 TTY），且 `agent-hud config --no-modify-path`（未带 `--wizard` 非法组合）直接报参数错误退 `2`。
  4. `TestInstallScriptsPathOptOutAndLockInternalAntiDowngrade`（`scripts/ensure_binary_test.go` + `scripts/ensure_binary_ps1_test.go`）：
     - POSIX 实测：`scripts/install.sh`（默认接入、`--no-modify-path`、`--no-modify-path --wire` 任意顺序）；`ensure-binary.sh` 驱动 `scripts/testdata/publish_tx_matrix.json` 全部 POSIX 行（含同摘要 Row 1a `rollback_pending` 删 `tmp` 后再崩保 `G1`、同摘要实际替换后崩前滚写 `G2`、非法 `tmpName` 拒删），实测无归属第三方脚本（含 `AGENT_HUD_FORCE=1`）fail-closed 非零退出、零执行、零写 `tx`、零覆盖，实测并发升级到 `9.9.9` 不降级及写出 16-hex `publishGenId`；
     - Windows 原生 PowerShell 行为实测（`scripts/ensure_binary_ps1_test.go`，在 `runtime.GOOS == "windows"` 下由 CI `Go Test (windows-amd64)` 强制执行）：实测 `scripts/install.ps1`（默认、`-NoModifyPath`、`-Wire`）与 `scripts/ensure-binary.ps1` 驱动 `scripts/testdata/publish_tx_matrix.json` 全部 Windows 恢复行（含移入失败回滚、二次崩溃重入、同摘要 Row 3b `rollback_pending` 保 `G1`、损坏 `tx` 零删、无归属第三方默认与 `AGENT_HUD_FORCE=1` 均拒执行拒覆盖），并在 POSIX 宿主保留静态/语法解析快速门禁。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestPublishTx_|TestCLIInitApplyInstallsPath|TestWizardFinalizeAndSaveInstallsStableBinaryAndPath|TestInstallScriptsPathOptOut' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui ./scripts`
  预期：失败——缺少 `publish_tx.go`、`--no-modify-path`、`tui.Deps.Binary`/`Path` 与 `scripts/install.ps1`。

- [x] **步骤 3：最小实现**

  1. 创建 `paths/publish_tx.go` 并更新 `paths/binary.go`、`internal/port/{inbound,outbound}.go`。
  2. 更新 `app/init_service.go`（`SetPathConfigurator`）、`cli/init_cmd.go`、`tui/theme.go`、`tui/wizard.go`、`cli/root.go`，并在 `init_cli_test.go` / `pi_wire_doctor_preview_test.go` 贯通共享内存 `winEnvPathStore`。
  3. 更新 `scripts/install.sh`、`scripts/ensure-binary.{sh,ps1}` 并创建 `scripts/install.ps1`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/tui && go test -race -count=1 -run 'TestCLIInit|TestInstallScripts|TestEnsureBinary|TestPiWire' ./internal/adapter/inbound/cli ./scripts && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T03): add full-matrix publish-tx recovery, lock-internal anti-downgrade, and init/setup/scripts PATH wiring"`

红转绿记录：先行红绿。红：缺少 `publish_tx.go`、`NoModifyPath`、`tui.Deps.{Binary,Path}` 及 `scripts/install.ps1`。绿：`paths`+`tui` 125 用例、`cli`+`scripts` 53 用例（含 `publish_tx_matrix.json` 全 POSIX 行、双回收者并发、Windows PS1 静态守卫）、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`、`CGO_ENABLED=0 go vet ./...` 与 `. ./internal` 架构守卫 2 用例全绿（macOS 宿主无 `powershell.exe`/`pwsh`，PS1 原生运行时测试将在 Windows CI `Go Test (windows-amd64)` 执行）。

---

### 任务 4：两层无环 `SweepOrphans` 与 `uninstall --plan/--apply` 双检查点代际防重装、`PreservedPaths` 及更新缓存清理

**交付与验证**：将 `SweepOrphans` 统一到全局唯一两层无环锁偏序（`L1a → L1b[仅 bin 已存在] → L2 → L3 → Tier 2`），与 `update.flock`/`bin/agent-hud-publish.flock` 互斥且在未闭合/不可恢复 `.agent-hud-publish-tx.json`、稳定二进制缺失、活 PID 或活跃 `pendingAttempt` 下零误删；完善 `UninstallCleaner` 与 `UninstallService` 的首次冻结 vs `--resume` 区分、`purge.binary` 删前强制运行发布事务恢复（未闭合/不可恢复不论 PID 死活一律 fail-closed）、`PurgeOptions` 双检查点回调（`CheckpointBinaryDeleteAttempted` + `CheckpointBinaryRemoved`）叠加绑定发布事务的 `FrozenBinaryPublishGenID` 精确核验（及旧日志缺可靠代际证据时保守返 `manual_required`）防中断后同秒同摘要重装误删、`UninstallStepResult.PreservedPaths` 公开输出、两层 `purge.cache` 防护及跨 `DataDir` PATH 共享锁串行。覆盖 MODIFIED Requirement 3 全部 2 个 Scenario 与 ADDED Requirement 3 清扫互斥要求。

**文件**：
- 修改：`internal/port/inbound.go`（`UninstallJournalStep` 新增 `PreservedPaths []string`、`BinaryDeleteAttempted bool`、`BinaryRemoved bool`；`UninstallStepResult` 新增 `PreservedPaths []string`）
- 修改：`internal/port/outbound.go`（`PurgeOptions` 新增 `IsResume`/`BinaryDeleteAttempted`/`BinaryRemoved`/`CheckpointBinaryDeleteAttempted`/`CheckpointBinaryRemoved`；`UninstallFileCleaner` 新增 `SnapshotManagedBinaryAndPath() (binarySHA string, binaryPublishGenID string, fileID *FrozenFileIdentity, pathMeta *FrozenPathManifest, err error)`）
- 修改：`internal/app/lifecycle_redact.go`（`redactUninstallJournal`/`RedactUninstallReport` 脱敏并规范化 `PreservedPaths` 为非 `nil` `[]`）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（两层无环四锁获取 `L1a → L1b[仅 bin 已存在] → L2 → L3`；扩展 `SweepReport` 新增 `BinaryBlockReason string`〔`""|"publish_lock_unverifiable"|"unrecoverable_publish_tx"`〕与 `BinaryBlockMessage string`；Cache 域非阻塞取 `sync-state/update.flock` 排除活跃 `pendingAttempt` 与活 PID 后按 `^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$` 清扫；Binary 域以 50ms 试取 `AcquirePublishLock`〔含精确硬链发布、独立 `.agent-hud-gen-invalidated.json` 零覆写失效记录、旧死锁+`tx` fail-closed 返 `ErrUnrecoverablePublishTx` 与 `LockUnknown` 绝不强拆返 `ErrPublishLockUnverifiable`〕，遇 `ErrPublishLockUnverifiable`/`ErrUnrecoverablePublishTx` 填入 `BinaryBlockReason`/`BinaryBlockMessage` 且绝不删文件，否则先调 `RecoverInterruptedPublishTx`〔若返 `ErrUnrecoverablePublishTx` 亦填入阻塞原因〕，仅在无未闭合 tx 且稳定二进制完整匹配归属时清扫 `.agent-hud.old.*.exe`、孤儿 `.agent-hud.upd.*` 与死 PID `.agent-hud.lock.tmp.*`）
- 修改：`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`（新增 `WithUninstallPathConfigurator` 默认 `NewPathManager()`；实现 `SnapshotManagedBinaryAndPath`〔含捕获跨平台 `FrozenFileIdentity`〕；`ResolveBaseTargets` 仅解析纯目录含 `UpdateStageDir` 不读元数据；`InspectPurgeTargets` 跳过受管软链；`purgeCache` Pass 1 查 `sync-state/update.flock`、Pass 2 清 `update.json` 与 `update-stage/.stage-*`〔旧版日志 `UpdateStageDir == ""` 时验 `canonCache == frozen.CacheDir` 后回退 `filepath.Join(canonCache, "update-stage")` 并经 `ensureNotSymlinkIfExists` 校验〕；`purgeBinary` 经 `AcquirePublishLock` 持 `bin/agent-hud-publish.flock` + 独占兼容 `bin/agent-hud.lock`〔遇活旧锁 `ErrPublishLockBusy`、不可验证锁 `ErrPublishLockUnverifiable` 或旧死锁+`tx` `ErrUnrecoverablePublishTx` 即 `failed`，遇无 `tx` 旧死锁先将旧 `publishGenId` 写入 `.agent-hud-gen-invalidated.json` 并复验所有权后回收〕先调 `RecoverInterruptedPublishTx` [失败或仍存 tx 不论 PID 死活即 `failed`] → 核验 `UpdateTempNameRegex` 残留活性 [活 PID 即 `failed`] → 读取校验 `.agent-hud-gen-invalidated.json` [损坏/符号链接即 `failed`] → **统一最高优先保护：`opts.IsResume && stableExists && (frozen == nil || !frozen.BinaryFrozen || frozen.FrozenBinaryPublishGenID == "" || !liveMetaValid || liveMeta.PublishGenID == "" || isGenInvalidated(liveMeta.PublishGenID) || isGenInvalidated(frozen.FrozenBinaryPublishGenID))` 立即保守返 `manual_required (target_reinstalled)` 禁止任何无可靠且未失效发布代际授权的恢复删除** → 只读实时 `publishGenId`/摘要/`FrozenBinaryFileIdentity`/`installGenId` 匹配校验 → 删前调 `CheckpointBinaryDeleteAttempted` → 删二进制 → 立即调 `CheckpointBinaryRemoved` → 调 `UninstallPathForUninstall` [末位持 PATH 共享锁] → 清 `.old`、死进程孤儿 `.upd`、死 PID `.agent-hud.lock.tmp.*` 及随元数据一并清理 `.agent-hud-gen-invalidated.json`〔允许 `bin/` 保留永久 `lifecycle-binary.flock` 与 `agent-hud-publish.flock`〕→ 按映射表输出）
- 修改：`internal/app/uninstall_service.go`（首次 `Plan`/`Apply` 调 `SnapshotManagedBinaryAndPath` 冻结 `BinaryFrozen = true`、`FrozenBinarySHA256`、`FrozenBinaryPublishGenID`、`FrozenBinaryFileIdentity` 与 `FrozenPath`；`--resume` 预检不重冻结亦不验 `$SHELL`、`diffUninstallTargets` 仅在 `want.UpdateStageDir != ""` 时比对 `UpdateStageDir` 且当 `want.FrozenPath != nil` 时验证冻结 PATH 父目录非符号链接、兼容旧版 v1 日志不报 `resume_target_drift` 且不推断未冻结 PATH 删除；为 `PurgeTarget` 传入 `IsResume: req.Resume` 与双检查点回调即时 `saveJournal()`；将 `pRes.PreservedPaths` 映射至 `UninstallJournalStep`/`UninstallStepResult` 并跨 `--resume` 合并历史 `AffectedPaths`）
- 测试：`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`（全部共享内存 `winEnvPathStore`；同步更新既有辅助 `uInstallManagedBinary` 填充合法 16-hex `PublishGenID`，另建独立 C6/C7 旧版无代际原始 JSON fixture）

**接口**：
- 消费：T01 `port.PathConfigurator.{SnapshotManagedPath,UninstallPathForUninstall}` 与 `UninstallJournalTargets`、T03 `RecoverInterruptedPublishTx`/`ErrUnrecoverablePublishTx`/`ErrPublishLockBusy`/`ErrPublishLockUnverifiable`/`OldBinaryNameRegex`/`UpdateTempNameRegex`/`LockTempNameRegex`/`ManagedBinaryMetadata.PublishGenID`
- 产出：
  - `paths.UpdateStageFileRegex`（`^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$`）、`paths.SweepReport.{BinaryBlockReason,BinaryBlockMessage}`
  - `paths.WithUninstallPathConfigurator(pm port.PathConfigurator) UninstallCleanerOption`
  - `port.PurgeOptions` 双检查点回调与 `port.UninstallStepResult.PreservedPaths`

- [x] **步骤 1：写失败测试**

  1. `TestSweepOrphans_TwoTierLockOrderTxGuardAndLivePIDProtection`（`sweeper_test.go`）：① 无 `<DataDir>/bin` 时绝不创建 `bin/` 或 `lifecycle-binary.flock`；② 重叠 XDG 目录验证 `L1a → L1b → L2 → L3 → Tier 2`；③ `update.flock` 忙或 `.stage-*` PID 存活或被活跃 `pendingAttempt` 引用时超 600s 也不删，释放且死 PID 后清理；④ `bin/agent-hud-publish.flock` 忙、未闭合/损坏 `.agent-hud-publish-tx.json`（不论 PID 死活）、**无事务无旧锁但 `.agent-hud-gen-invalidated.json` 损坏或为符号链接**（断言填入 `BinaryBlockReason == "unrecoverable_publish_tx"` 且零 Binary 域删除、零改写损坏文件）或稳定缺失时绝不删 `.old`/`.upd`；⑤ 稳定完整且死 PID 时清扫 `.old`/`.upd`/`.agent-hud.lock.tmp.*`。
  2. `TestUninstallPurgeBinary_DualCheckpointReinstallSameSHAGuardAndPreservedPaths`（`uninstall_cleaner_test.go` + `uninstall_cli_test.go`，共享内存 `winEnvPathStore`）：
     - 情形 A：稳定二进制 + 受管软链 + 死进程孤儿 `.agent-hud.upd.*` + `~/.zshrc` 块零锁自冲突清除（断言全部二进制/元数据/`.old`/死进程 `.upd` 均清除，允许 `bin/` 仅保留永久 `lifecycle-binary.flock` 与 `agent-hud-publish.flock` 且仅在目录实际为空时删除；活 PID `.upd` 返 `failed`）；第三方替换软链返 `done` 且出现在 CLI JSON `steps[].preservedPaths`；
     - 情形 B：首次卸载经双检查点删完二进制后模拟 PATH 硬 I/O 错（退 `1`，日志保留且 `BinaryRemoved == true`），切 `SHELL=/bin/bash` 执行 `--resume` → 不报 `resume_target_drift`、续接清完残留并合并保留历史 `affectedPaths`；
     - 情形 C1–C8：覆盖全部中断重装/无可靠代际授权路径——(C1) `BinaryRemoved == true` 后重装新版本 B；(C2) `BinaryDeleteAttempted == true && BinaryRemoved == false` 崩溃后**同一秒内**重装**同版本同摘要**二进制（分别验证**已接入 PATH** 且 `installGenId` 未变与**未接入 PATH** 两种场景）；(C3) 旧版日志/旧版 `.agent-hud-managed.json` 缺失 `FrozenBinaryPublishGenID` 且 `BinaryDeleteAttempted == true && !BinaryRemoved` 时二进制存在；(C4) 首次卸载冻结时无稳定二进制（`BinaryFrozen=true, FrozenBinarySHA256=""`），Phase A 失败后以 `--no-modify-path` 新装二进制；(C5) 旧版无 `publishGenId` 二进制在 Phase A 失败后以新版安装器 `--no-modify-path` 同摘要重装写入新 `publishGenId`（`"" → G_new`）；(C6) **直接使用原始旧版 HEAD Schema JSON fixture 构造的真实 v1 卸载日志**（无任何新增冻结/检查点/阶段目录字段）在中断后以 `--no-modify-path` 重装二进制；(C7) **新版日志冻结旧版无 `publishGenId` 二进制**（`BinaryFrozen=true, FrozenBinarySHA256=H, FrozenBinaryPublishGenID=""`），Phase A 中断后由旧版无代际发布者同摘要重装（`"" → ""`）；(C8a) **旧版非事务发布者在无遗留 `tx` 时于 `mv` 同摘要二进制后、`mv` 元数据前崩溃遗留旧死锁与旧 `G1` 元数据**——先由 `SweepOrphans` 回收该旧死锁（直接断言 `G1` 已持久写入 `.agent-hud-gen-invalidated.json`），随后执行 `--resume` 返 **`manual_required (target_reinstalled)`**（另测 `SIGTERM` 自清锁替换由 `FrozenBinaryFileIdentity` 拦截，以及 `purgeBinary` 持有兼容 `bin/agent-hud.lock` 时阻断旧版脚本并发重装）；(C8b) **旧死锁同时叠加遗留 `rollback_pending`/R0c 或 `provenance_committed`/4a 事务**——先由 `SweepOrphans` 写入 `.agent-hud-gen-invalidated.json` 并因 `ErrUnrecoverablePublishTx` 填入 `BinaryBlockReason` 且保留 `tx`/资产，随后执行 `--resume` 优先返 **`failed (ErrUnrecoverablePublishTx)`**（退 `1`，完整保留资产与日志，直接断言 `G1` 仍在失效集合中绝不被重新授予）→ C1–C7 与 C8a 全部返 `manual_required (target_reinstalled)`、C8b 返 `failed`，所有情形均**完整保留重装后的资产**（C6 同时验证 `purge.cache` 正常续接不报 `resume_target_drift` 且不推断删除未冻结 PATH；另验证非 `--resume` 首次卸载旧版无 `publishGenId` 二进制仍正常通过）；
     - 情形 D：损坏 `.agent-hud-publish-tx.json`（PID 已死）→ `purge.binary` fail-closed 返 `failed` 绝不删 `.old`/`.upd`/tx；Windows 稳定二进制锁定返 `manual_required` 同步保留二进制与 PATH。
  3. `TestUninstallPurgeCache_ActiveUpdateL2AndOrphanedUpdateFlock`（`uninstall_cleaner_test.go` + `uninstall_cli_test.go`）：① 真实活跃 Stage 1（`L2 SH → update.flock EX`）触发 `uninstall --purge-cache` 在 Phase B 域锁阶段立即返 `uninstall_in_progress`（退 `1`）留日志；② 孤立进程仅持 `update.flock EX` 无 `L2` 时 Pass 1 fail-closed 返 `failed`；③ 空闲时清理 `sync-state/update.json` 与 `update-stage/.stage-*` 并保留 `update.flock`。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestSweepOrphans_TwoTierLockOrder|TestUninstallPurgeBinary_DualCheckpoint|TestUninstallPurgeCache_ActiveUpdate' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli`
  预期：失败——缺少 `PurgeOptions` 双检查点、`PreservedPaths`、`SnapshotManagedBinaryAndPath` 及四锁清扫逻辑。

- [x] **步骤 3：最小实现**

  1. 扩展 `port.{UninstallJournalStep,UninstallStepResult,PurgeOptions,UninstallFileCleaner}` 与 `app/lifecycle_redact.go`。
  2. 更新 `paths/sweeper.go`、`paths/uninstall_cleaner.go` 与 `app/uninstall_service.go`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths && go test -race -count=1 -run 'TestUninstall|TestCLIUninstall' ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T04): enforce two-tier lock order in SweepOrphans and dual-checkpoint generation-safe uninstall"`

红转绿记录：先行红绿。红：`SweepReport.BinaryBlockReason`、`WithUninstallPathConfigurator`、`PreservedPaths`、`BinaryDeleteAttempted`/`BinaryRemoved` 未定义。绿：`paths` 106 用例、`cli`+`app` 25 用例（含 C1–C8a/C8b 与真实旧版 v1 日志续接）、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`、`CGO_ENABLED=0 go vet ./...` 与 `. ./internal` 架构守卫 2 用例全绿。

---

### 任务 5：官方锚定 `ReleaseFetcher`（含续租回调）、`ArchiveVerifier`、`PostApplyRunner` 与 `update.flock` 状态存储

**交付与验证**：定义自更新全部独立出站/入站端口与 DTO（**不含**将在 T06 随实现同提交扩展的 `BinaryInstaller` 方法），提前落盘纯 DTO 脱敏 `RedactUpdateCheck`/`RedactUpdateReport`；实现官方 5 主机 HTTPS 白名单 `HTTPFetcher`（含敏感头剥离、非 2xx/userinfo/非默认端口/重复冲突摘要/超 `N+1` 哨兵拒收、逐源 SHA-256 镜像回退与 `OnMirrorAttempt` 续租回调）、纯 stdlib `StdlibArchiveVerifier`（含真实含 `LICENSE`/`README.md` 归档、拒硬软链/设备/重复目标/`>128` 条目/`>64 MiB+1`、前置失败零调用 `--version`）、拉起前验非符号链接与活摘要匹配的 `ExecPostApplyRunner`，以及封装了 `IsPendingAttemptActive`（隔离 `paths.ProbePIDLiveness` 满足 `internal/arch_test.go`）的 `StateStore`。覆盖 ADDED Requirement 2 安全下载与四重校验核心。

**文件**：
- 创建：`internal/adapter/outbound/update/fetcher.go`（`HTTPFetcher` 实现 `port.ReleaseFetcher`，含 `WithBaseURL`、`WithAllowedHosts`、`WithAllowHTTPForTest`、`WithHTTPClient` 选项）
- 创建：`internal/adapter/outbound/update/verifier.go`（`StdlibArchiveVerifier` 实现 `port.ArchiveVerifier`，含 `WithVersionProbeFn` 选项；`ExecPostApplyRunner` 实现 `port.PostApplyRunner`）
- 创建：`internal/adapter/outbound/update/state_store.go`（`StateStore` 实现 `port.UpdateStateStore`：`TryLock` 0ms 非阻塞、`AcquireLockWithWait`〔0ms `L2 LOCK_SH` + 有界短轮询 `update.flock LOCK_EX`〕、原子 `0600` `update.json`、`IsPendingAttemptActive` 封装 3 态 PID 活性语义、`<CacheDir>/update-stage/`）
- 修改：`internal/port/inbound.go`（新增 `UpdateCheck`、`PostApplyAction`、`UpdateReport`、`UpdateUseCase`、`DoctorReport.Update`）
- 修改：`internal/port/outbound.go`（新增 `PendingUpdateAttempt`、`UpdateState`、`ArchiveDownloadRequest`、`ArchiveVerifyRequest`、`PostApplyRunRequest`、`ReleaseFetcher`、`ArchiveVerifier`、`PostApplyRunner`、`UpdateStateStore`、`BackgroundUpdateRequest`、`BackgroundUpdateTrigger`、`ManagedAssetReconciler`；**暂不改动 `BinaryInstaller`**）
- 修改：`internal/app/lifecycle_redact.go`（新增 `RedactUpdateCheck`、`RedactUpdateReport`）
- 测试：`internal/adapter/outbound/update/fetcher_test.go`、`internal/adapter/outbound/update/verifier_test.go`、`internal/adapter/outbound/update/state_store_test.go`

**接口**：
- 消费：T02 `semver.IsStableTag`、既有 `paths.{TryAcquireSharedLock,TryAcquireFileLock,LifecycleCacheLockPath,ProbePIDLiveness}`
- 产出：
  - `update.{NewHTTPFetcher, NewArchiveVerifier, NewPostApplyRunner, NewStateStore}`
  - `port.{ReleaseFetcher, ArchiveVerifier, PostApplyRunner, UpdateStateStore, BackgroundUpdateTrigger, ManagedAssetReconciler, UpdateUseCase}`
  - `app.{RedactUpdateCheck, RedactUpdateReport}`

- [x] **步骤 1：写失败测试**

  1. `TestHTTPFetcher_StrictAllowlistChecksumsConflictMirrorFallbackAndLeaseHook`（`fetcher_test.go`）：① `releases/latest` 302 到 `v2.0.3` 成功、到 `v2.0.3-rc.1`/非 `github.com`/带 userinfo 拒收；② `checksums.txt` 重定向到 `release-assets.githubusercontent.com` 放行且剥离 `Authorization`/`Cookie` 头、重定向到非白名单/`http://`/超 `1 MiB + 1` 哨兵字节/重复冲突摘要均 fail-closed 拒收；③ `DownloadArchive` 首个镜像返回 HTTP 200 篡改字节时删暂存、触发 `OnMirrorAttempt` 回调并自动切次选源通过，覆盖 `AGENT_HUD_MIRRORS=""` 禁用默认镜像与模板替换。
  2. `TestArchiveVerifierAndPostApplyRunner_SecurityGates`（`verifier_test.go`）：① 真实结构 `.tar.gz`/`.zip`（含 `LICENSE`、`README.md` 与 `agent-hud[.exe]`）通过提取与 `--version`；② 含硬链接（`TypeLink`）、符号链接、`../` 穿越、重复目标条目、`>128` 条目、超 `64 MiB + 1`、二次 SHA 失配的恶意归档均 fail-closed 清残留且 `--version` 探测函数调用次数严格为 `0`；③ `ExecPostApplyRunner` 目标为符号链接或活 SHA-256 与 `ExpectedSHA256` 失配时拒绝启动子进程。
  3. `TestUpdateStateStore_FlockSingleflightAndPendingAttemptLiveness`（`state_store_test.go`）：验证 `L2 LOCK_EX` 占用时 `TryLock` 与 `AcquireLockWithWait` 均 0ms 立即返 `port.ErrUninstallInProgress`；`update.flock` 单飞互斥与 `AcquireLockWithWait` 在短暂持有者释放后于 `maxWait` 内成功获取；`IsPendingAttemptActive` 对 `LockAlive`（`<150s` 为真、`>=150s` 为假）、`LockUnknown`（`<60s` 为真、`>=60s` 为假）、`LockDead`（恒假）严格按契约裁决。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -count=1 ./internal/adapter/outbound/update/...`
  预期：失败——`internal/adapter/outbound/update` 包与新增端口尚未存在。

- [x] **步骤 3：最小实现**

  1. 在 `internal/port/inbound.go`、`internal/port/outbound.go` 与 `internal/app/lifecycle_redact.go` 定义全部自更新独立端口、DTO 与脱敏函数（不修改 `BinaryInstaller`）。
  2. 实现 `internal/adapter/outbound/update/{fetcher,verifier,state_store}.go`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/update/... && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T05): add GitHub-anchored ReleaseFetcher, ArchiveVerifier, PostApplyRunner, and update StateStore"`

红转绿记录：先行红绿。红：`internal/adapter/outbound/update` 包无非测试文件。绿：`update` 9 用例（含白名单/头剥离/哨兵/冲突摘要/恶意归档零探测/L2 0ms 退让/活性裁决）、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`、`CGO_ENABLED=0 go vet ./...` 与 `. ./internal` 架构守卫 2 用例全绿。

---

### 任务 6：两层无环 5 锁 `CommitStagedBinary`、写锁内代际联动 `UpdateService` 与 `agent-hud update` CLI

**交付与验证**：在同一提交中扩展 `port.BinaryInstaller`（`CheckUpdateEligibility` + `CommitStagedBinary`）与 `BinaryManager` 实现（复用 T03 5 态 14 行封闭可重入发布事务与 Windows rename-aside，严格按冻结锁内顺序执行：`获取全部五锁 (L1a → L1b → 0ms L2 + 2s 有界轮询 update.flock → bin/agent-hud-publish.flock) → RecoverInterruptedPublishTx → VerifyAttempt → Lstat 非符号链接 + 常规文件 + 非源码仓/绝对路径 + .agent-hud-managed.json 活摘要归属复验 → <stableBin> --version → SemVer 防降级判定 → 同目录流式复制 .agent-hud.upd.* 重验 SHA-256 → ReplaceBinaryWithTx 发布事务提交 → 锁内清理 .stage-* → OnCommitted`；`CommitStagedBinary` 释放全锁后由 `UpdateService` 经独立 2s 清理上下文核对 `AttemptID` 执行提前失败收尾或转入安全延迟清理）；在 `JSONSettingsStore` 实现受 `L1a → L1b → bin/agent-hud-publish.flock → 资产锁` 代际保护的 `EnsureManagedPiPackageForUpdate` 与 `EnsureManagedSkillForUpdate`（将现有 `EnsureManagedSkillOnly`/`EnsureEmbeddedPiPackage` 拆出不重取 `L1a` 的内层已持锁核心，防旧版 Stage 3 覆盖新版资产）；实现 `app.UpdateService`（规则 0–6、统一冷却公式 `IsUpdateInCooldown`、`120s` Stage 1 总预算 + `150s` 续租在途租约、`pendingAttempt` 防重下、Stage 1→2→3）与 `agent-hud update` CLI（含 `--host`、必填 `--post-apply` 身份参数与完整参数互斥退 `2`）。覆盖 ADDED Requirement 2 全部 4 个 Scenario 与 ADDED Requirement 3 全部 3 个 Scenario。

**文件**：
- 创建：`internal/app/update_service.go`（`UpdateService`、`IsUpdateInCooldown`、规则 0–6、Stage 1→2→3、`runPostApply`）
- 创建：`internal/adapter/inbound/cli/update_cmd.go`（`agent-hud update` flag 解析含 `--host`/`--expected-version`/`--expected-sha256`、退出码 `2` 互斥矩阵、文本与 `--json` 输出）
- 修改：`internal/port/outbound.go`（新增 `BinaryCommitRequest`〔含 `StagedArchivePath`〕/`BinaryCommitResult`〔含 `CleanupErr`/`StateSaveErr`〕，同步扩展 `BinaryInstaller` 新增 `CheckUpdateEligibility` 与 `CommitStagedBinary`）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（实现 `CheckUpdateEligibility`、`CommitStagedBinary` [严格冻结五锁内先 `RecoverInterruptedPublishTx` → `VerifyAttempt`（含 `StagedPath`/`StagedArchivePath` 匹配校验）→ `Lstat+常规文件+归属活摘要复验` → `--version` → 防降级 → 发布事务 → 钉住 `<CacheDir>/update-stage/` 根删除 `StagedArchivePath` 与 `StagedPath` → `OnCommitted`] 及导出包内辅助 `VerifyStableBinaryIdentityLocked` 供受保护资产更新使用）
- 修改：`internal/adapter/outbound/storage/settings/pi_extract.go`、`internal/adapter/outbound/storage/settings/skills_settings.go`（在 `JSONSettingsStore` 实现 `EnsureManagedPiPackageForUpdate`〔仅 `<DataDir>/pi-package` 或 `.prev` 已存在时刷新，否则零写盘返 `skipped (not_installed)`，并校验 `.manifest.json` 绝不降级〕与 `EnsureManagedSkillForUpdate`〔持 `L1a → L1b → bin/agent-hud-publish.flock` 复核稳定摘要后再取资产锁，对未安装配置、`ErrForeignStatusLine` 或无受管/foreign/opt-out Skill 零写盘返 `skipped` 且 `err == nil`〕）
- 修改：`internal/adapter/inbound/cli/root.go`（`Deps.Update`、`NewDefaultRunnerWithOptions` 装配 `HTTPFetcher`/`ArchiveVerifier`/`PostApplyRunner`/`StateStore`/`UpdateService`、`case "update":` 路由与用法行）
- 测试：`internal/adapter/outbound/storage/paths/binary_commit_test.go`、`internal/app/update_service_test.go`、`internal/adapter/inbound/cli/update_cli_test.go`

**接口**：
- 消费：T01 `port.PathConfigurator.RepairManagedSymlinkForUpdate`、T02 `semver`/`EffectiveNetworkPolicy`、T03 `ReplaceBinaryWithTx`/`RecoverInterruptedPublishTx`/`CleanupStaleOldBinaries`、T05 `port.{ReleaseFetcher,ArchiveVerifier,PostApplyRunner,UpdateStateStore}`、既有 `DaemonController.ShutdownIfOutdated`
- 产出：
  - `app.IsUpdateInCooldown(state port.UpdateState, nowUnix int64, intervalHours int) (inCooldown bool, reason string)`
  - `app.NewUpdateService(...) *UpdateService`
  - `port.BinaryInstaller.{CheckUpdateEligibility, CommitStagedBinary}`、`JSONSettingsStore.{EnsureManagedPiPackageForUpdate, EnsureManagedSkillForUpdate}`
  - `agent-hud update` CLI 子命令

- [x] **步骤 1：写失败测试**

  1. `TestBinaryManager_CommitStagedBinaryTwoTierLocksAttemptAndTxRecovery`（`binary_commit_test.go`）：验证 `CheckUpdateEligibility` 拒绝非绝对 `DataDir`/源码仓/符号链接槽位/无归属二进制；验证 `CommitStagedBinary` 严格按 `L1a → L1b → AcquireUpdateLock(L2→update.flock) → bin/agent-hud-publish.flock` 加锁、遇 `L1a LOCK_EX` 返 `ErrUninstallInProgress` 零改 `bin/`、锁内先 `RecoverInterruptedPublishTx`、再 `VerifyAttempt` 失配返 `skipped`、再**在 Stage 1 通过资格检查后、Stage 2 提交前将稳定槽位替换为第三方可执行脚本或符号链接，断言 `CommitStagedBinary` 返 `unmanaged_binary` 且零执行该第三方脚本、零覆盖槽位**、`diskVer >= targetVer` 返 `up_to_date`、跨目录复制 `.agent-hud.upd.*` 重验 SHA-256、Windows rename-aside + 完整 tx 恢复与回滚、`OnCommitted` 失败不回滚已替换二进制。
  2. `TestUpdateService_DecisionTableLeaseRenewalAndLockedSupersededPostApply`（`update_service_test.go`）：逐条覆盖规则 0–6 与全部 Scenario：
     - 官方 `checksums.txt` 拦截篡改镜像回退成功；全失败/非白名单写 `[300, 900, 3600, 14400]`s 退避且零残留；
     - `mode="notify"` 前台直更、`mode="off"` 前台默认 `skipped (disabled)` 退 `0` 而 `--force` 升级退 `0`；冷却期 `--background` 退 `0`、前台 `--check` 越冷却且失败不污染 `failureCount`；`notify` 后台失败写退避；`hostOverrides.claude.behavior.offline = true` 下 `--background --host claude` 零网络返 `skipped (offline)` 退 `0`；`dev` 前台 `--check` 返 `ok=true, action="skipped", reason="dev_build", latestVersion="2.0.3"` 退 `0`；
     - Stage 1 即刻写 150s 在途租约（验证超 60s 慢下载与多源切换续租期间多个独立短进程 `IsUpdateInCooldown` 均命中冷却零重拉起）与 `pendingAttempt`（更新 B 见活跃 `pendingAttempt` 返 `already_running` 零重复下载）；Stage 1→2 锁切换窗口与收尾专项测试：① 短暂持有 `update.flock`（<50ms）经 `AcquireLockWithWait` 成功提交；② `update.flock` 持续持有超过两轮等待预算 → 优雅转入延迟清理不死锁；③ Stage 2 请求 `ctx` 取消 → 独立 2s 清理上下文仍成功清 `pendingAttempt` 与 `.stage-*`；④ 卸载并发分流：普通 `uninstall --apply`（仅持 `L1a EX`、`L2` 空闲；另测人工 `L1a+L1b EX` 且 `L2` 空闲）遇提前失败收尾且 `AttemptID` 匹配立即清理，`uninstall --apply --purge-cache --confirm-purge`（`L1a+L2 EX`）与 `--purge-binary --confirm-purge`（`L1a+L1b+L2 EX`）遇 `0ms` `TryLock` 立即退让不触碰 `update-stage/`；⑤ `OnCommitted` 写状态失败（`StateSaveErr`）且归档与二进制使用不同随机基名（`.stage-...-aaaaaaaa.arc` 与 `.stage-...-bbbbbbbb.bin`）→ 已替换二进制不回滚且**两个不同基名暂存文件均已在锁内清除**；⑥ 清理获锁前 `pendingAttempt` 已被新 `AttemptID` 替换 → 零误删新事务状态与暂存；`dev`/源码仓/非受管后台写 `LastAttemptUnix+NextAllowedUnix`（保 `LastCheckUnix==0`）防风暴；
     - 规则 0：在 `AGENT_HUD_OFFLINE=1` 下执行带完整必填参数 `--post-apply --expected-version 2.0.3 --expected-sha256 <sha203> --json` 离线零网络执行 5 步保守联动（更新受管 Claude Skill 与已有 Pi 包、保留用户改动 Agy Skill、未安装 Pi 或未接线 Codex 零新建文件并返 `skipped`、未登记零新建软链/rc、旧 `2.0.2` Daemon 停机而 `2.1.0` 不停机）；交错测试 `2.0.3` `--post-apply` 通过首次检查后、获取资产写锁前并发升级至 `2.0.4` → 在 `bin/agent-hud-publish.flock` 内复核摘要失配，零回写 `2.0.3` 资产并返 `skipped (superseded)`。
  3. `TestCLIUpdate_MutualExclusionAndE2ESilentUpdate`（`update_cli_test.go`）：测试全量互斥与必填参数（`--background --force`、`--post-apply --check`、`--post-apply --offline --expected-version 2.0.3 --expected-sha256 <valid-64-hex>`、单独 `--expected-sha256`、裸 `--post-apply`、`--post-apply` 缺 `--expected-version`、非法 SemVer `--expected-version not-a-semver`、缺/非法 `--expected-sha256`、非法 `--host`）均退 `2` 输出单行 JSON 错误信封且 stderr 为空；并构造本地 `httptest.Server` + 真实可执行替身脚本跑通 Stage 1 → Stage 2 → Stage 3 端到端更新。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestBinaryManager_CommitStagedBinary|TestUpdateService_|TestCLIUpdate_' ./internal/adapter/outbound/storage/paths ./internal/app ./internal/adapter/inbound/cli`
  预期：失败——缺少 `CommitStagedBinary`/`UpdateService`/`update` 命令。

- [x] **步骤 3：最小实现**

  1. 在 `internal/port/outbound.go` 扩展 `BinaryInstaller` 并在 `paths/binary.go` 同步实现 `CheckUpdateEligibility` 与 `CommitStagedBinary`。
  2. 在 `settings/pi_extract.go` 与 `settings/skills_settings.go` 实现受 `L1a → L1b → bin/agent-hud-publish.flock → 资产锁` 保护的 `EnsureManagedPiPackageForUpdate` 与 `EnsureManagedSkillForUpdate`。
  3. 实现 `internal/app/update_service.go`、`internal/adapter/inbound/cli/update_cmd.go` 并在 `cli/root.go` 完成装配注册。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestBinaryManager_CommitStagedBinary|TestUpdateService_|TestCLIUpdate_' ./internal/adapter/outbound/storage/paths ./internal/app ./internal/adapter/inbound/cli && go test -race -count=1 ./internal/adapter/outbound/storage/settings && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T06): implement 5-lock CommitStagedBinary, lock-guarded UpdateService, and update CLI"`

红转绿记录：先行红绿。红：`CheckUpdateEligibility`/`CommitStagedBinary`/`UpdateService`/`WithUpdateFetcherOptions` 未定义。绿：`paths`+`app`+`cli` 14 用例（含 Stage 1→2→3 E2E 与并发抢先 superseded 保护）、`settings` 53 用例、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`、`CGO_ENABLED=0 go vet ./...` 与 `. ./internal` 架构守卫 2 用例全绿。

---

### 任务 7：统一可信可执行文件身份（`BackgroundTrigger` + `BackgroundUpdateTrigger`）、热路径 60s 防抖、`notify` 低优先级 `Notice` 与 5 语词典

**交付与验证**：抽出共享 `TrustedExecutableIdentity`（启动期经 `os.Executable()` 捕获 `absPath + FileInfo(SameFile) + SHA-256`，发前实时复验 `Lstat` 非符号链接 + `SameFile` + `SHA-256`，空路径/相对路径/裸名/漂移一律拒绝启动），**同时接入既有 `BackgroundTrigger`（价格/配额同步）与新 `BackgroundUpdateTrigger`（静默更新）**，彻底闭合 P0-01；在 `RenderService` 热路径零锁零网络读取 `update.json`（长驻进程带 mtime+size 缓存及 60s 内存启动防抖防风暴），到期且非离线非 `dev` 时非阻塞触发（MCP 经 220ms Winning Gate 延迟提交，IPC 非默认 `ConfigPath`/`ReadOnly`/降级零触发）；`auto` 模式 HUD 彻底零 `Notice`，仅 `notify` 模式且无高优配置告警时展示 5 语本地化低优先级单行提示。覆盖 MODIFIED Requirement 5。

**文件**：
- 创建：`internal/adapter/outbound/sync/trusted_exe.go`（`TrustedExecutableIdentity`、`CaptureTrustedExecutable(path)`、`VerifyBeforeExec()`）
- 创建：`internal/adapter/outbound/sync/update_bg_trigger.go`（复用 `configureDetachedProc`/`reapDetachedAsync` 与 `TrustedExecutableIdentity`，实现 `port.BackgroundUpdateTrigger`，传递 `--host <h>`、`--cwd=`/`--cwd` 与显式 `--config`）
- 修改：`internal/adapter/outbound/sync/bg_trigger.go`（统一复用 `TrustedExecutableIdentity` 发前复验，保持 `NewBackgroundTrigger` 兼容构造并在内部捕获与复验身份，拒绝空路径/相对路径/裸名/被替换漂移文件）
- 修改：`internal/app/render_service.go`（新增可选 `SetUpdateSupport(version string, store port.UpdateStateStore, trigger port.BackgroundUpdateTrigger)` 避免破坏既有测试构造点；IPC 非默认 `ConfigPath` 同步置 `UpdateCheck=false; UpdateAutoApply=false`；长驻 60s 内存防抖；Step 10 触发门控含 MCP `deferredCommits`；Step 12 仅 `mode=="notify" && !Offline && ir.Notice=="" && semver.Compare(current, latest)<0` 挂载 `hud.update_available_notice`）
- 修改：`internal/adapter/inbound/cli/root.go`（`buildRenderPipeline` 经 `os.Executable()` 捕获可信当前二进制身份并统一注入 `syncTrigger` 与 `updateTrigger`；当未经 `RunnerOption` 显式注入且命中 `.test`/`.test.exe` 测试二进制时传 `""` 静默禁用后台拉起，避免 `go test` 脱离拉起测试进程）
- 修改：`adapters/pi/__tests__/v2_activity_and_restart.test.ts`（测试 env 显式设 `AGENT_HUD_OFFLINE: "1"`）与 `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`（测试 `config.jsonc` 显式设 `pricing: { autoRefresh: false }, update: { mode: "off" }`，防止真实编译 daemon 在 Pi E2E 中发起外网请求或与 `rmSync` 竞态）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（5 语同步新增 `hud.update_available_notice` 及 `doctor`/`path`/`update` 词条）
- 测试：`internal/adapter/outbound/sync/update_bg_trigger_test.go`、`internal/app/render_update_test.go`

**接口**：
- 消费：T02 `semver.Compare`/`config.EffectiveNetworkPolicy`、T05 `port.{UpdateStateStore,BackgroundUpdateTrigger}`、T06 `app.IsUpdateInCooldown`
- 产出：
  - `sync.CaptureTrustedExecutable(path string) (*TrustedExecutableIdentity, error)`
  - `sync.NewBackgroundUpdateTrigger(trustedExePath string, env map[string]string) *BackgroundUpdateTrigger`
  - `RenderService.SetUpdateSupport(...)` 与统一防漂移后台触发 / `notify` 低优先级 Notice

- [x] **步骤 1：写失败测试**

  1. `TestTrustedTriggers_RejectDriftSymlinkBareNameAndPassHostCWD`（`update_bg_trigger_test.go`）：① 空路径、相对路径或裸名 `"agent-hud"` 在 `BackgroundTrigger`（sync）与 `BackgroundUpdateTrigger`（update）均零启动；② 初始化绑定合法可执行文件后，将同路径替换为另一文件或符号链接 → **sync 与 update 两个触发器均因身份/摘要漂移拒绝启动（零执行替换文件）**；③ 正常情况下脱离拉起并捕获精确 argv：`update --background --host claude --cwd=`（`NoWorkspace=true`）、保留含尾随空格 CWD、仅 `IsCLIExplicitConfig==true` 时传 `--config`；④ 验证 `buildRenderPipeline` 默认在 `.test`/`.test.exe` 测试二进制下向双触发器传 `""` 静默禁用，杜绝 `go test` 脱离拉起测试子进程。
  2. `TestRenderService_TrustedTriggerDebounceAutoSilenceAndNotifyPrecedence`（`render_update_test.go`）：
     - 高频连续调用 20 次 `Render`（`update.json` 尚未写回）→ 长驻 60s 内存防抖保证 `TriggerUpdate` 仅触发 `1` 次（携带 `HostID`），零风暴；
     - `update.json` 含 `latestVersion="2.0.3"`、当前 `"2.0.2"`：① `mode="auto"` → 输出无任何 Notice 行；② `mode="notify"` 正常配置 → `LayoutIR.Notice` 含本地化 `v2.0.3` 与 `agent-hud update` 且 `HudHasNotice == true`；③ `mode="notify"` 且存在 `ErrConfigRecoveredFromUndo` → 保留配置恢复告警不被更新提示覆盖；
     - MCP `PrepareRender` 丢弃未 `Commit` 时零触发、`Commit` 后才触发；`ReadOnly=true`、离线、`hostOverrides.<h>.behavior.offline=true`、`dev` 构建、IPC 非默认 `ConfigPath` 或命中冷却均零触发。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestTrustedTriggers_|TestRenderService_TrustedTriggerDebounce' ./internal/adapter/outbound/sync ./internal/app`
  预期：失败——缺少 `TrustedExecutableIdentity`、`BackgroundUpdateTrigger` 与 `RenderService.SetUpdateSupport`。

- [x] **步骤 3：最小实现**

  1. 创建 `internal/adapter/outbound/sync/trusted_exe.go` 与 `update_bg_trigger.go`，改造 `bg_trigger.go` 统一接入身份复验。
  2. 更新 `internal/app/render_service.go`、`internal/adapter/inbound/cli/root.go`（`buildRenderPipeline` 统一用 `os.Executable()` 装配 `syncTrigger` 与 `updateTrigger`，默认 `.test`/`.test.exe` 传 `""` 禁用）与 `adapters/pi/__tests__/{v2_activity_and_restart,daemon_ipc_e2e}.test.ts`。
  3. 同步更新 5 个 `internal/adapter/outbound/i18n/locales/*.json` 文件并跑完整 `i18n` 语种对齐测试包。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/sync ./internal/adapter/outbound/i18n && go test -race -count=1 -run 'TestRenderService_TrustedTriggerDebounce' ./internal/app && node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts adapters/pi/__tests__/v2_activity_and_restart.test.ts && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T07): unify trusted-exe identity across sync/update triggers, add 60s debounce, notify notice, and 5 locales"`

红转绿记录：先行红绿。红：`syncadapter.NewBackgroundUpdateTrigger`、`syncadapter.ResolveCurrentTrustedExecutable` 与 `RenderService.SetUpdateSupport` 未定义。绿：`sync`+`i18n` 19 用例、`app` 13 用例、`cli` `TestBuildRenderPipeline_DisablesBackgroundTriggersUnderGoTest` 1 用例、Pi E2E 6 用例、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`、`CGO_ENABLED=0 go vet ./...` 与 `. ./internal` 架构守卫 2 用例全绿。

---

### 任务 8：`agent-hud doctor [--fix]` 只读 PATH/更新诊断、中断发布自愈与 `path.symlink` 保守自愈

**交付与验证**：沿用 `DoctorService.SetBinaryInspector` 风格新增可选注入（零破坏既有测试构造点），在 `DoctorService.Diagnose` 零网络零写盘输出精确受管 PATH 状态与 `<CacheDir>/sync-state/update.json` 缓存摘要（`DoctorReport.Update`）；在 `RepairService.Repair` 新增独立 `id = "path.symlink"` 修复动作（经 `PathConfigurator.RepairManagedSymlinkIfOwned` 仅修复已登记缺失/断链软链，绝不改 rc/注册表），并接入 T04 两层无环 `SweepOrphans`（含 `.agent-hud-publish-tx.json` 中断恢复与安全清扫）。覆盖 MODIFIED Requirement 6。

**文件**：
- 修改：`internal/app/doctor_service.go`（新增 `SetUpdateStateStore(port.UpdateStateStore)`，构建脱敏只读 `DoctorReport.Update`）
- 修改：`internal/app/repair_service.go`（扩展 `OrphanSweepReport` 新增 `BinaryBlockReason`/`BinaryBlockMessage` 并冻结 `repairOrphans` 优先级：`BinaryBlockReason != ""` 必返 `failed` 绝不被 Cache 清理掩盖，否则有清理返 `fixed`，否则 `skipped`；新增 `SetPathConfigurator(port.PathConfigurator)`、独立 `RepairAction{ID: "path.symlink"}` 与 `verifyPostConditions` 校验）
- 修改：`internal/app/lifecycle_redact.go`（`RedactDoctorReport` 调用 `RedactUpdateCheck`；确保 `RepairAction.Message` 经 `RedactText` 脱敏）
- 修改：`internal/adapter/inbound/cli/root.go`（在 `SweepOrphans → app.OrphanSweepReport` 装配闭包中透传 `BinaryBlockReason` 与 `BinaryBlockMessage`；装配 `DoctorService`/`RepairService` 新可选依赖，补齐 `doctor` 文本模式的 PATH 软链/配置、`PublishLockWarning` 与更新缓存摘要输出）
- 测试：`internal/adapter/inbound/cli/doctor_binary_cli_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`（共享内存 `winEnvPathStore`）

**接口**：
- 消费：T01 `port.PathConfigurator.{InspectPath,RepairManagedSymlinkIfOwned}`、T04 两层无环 `SweepOrphans`、T05 `port.UpdateStateStore.LoadState`/`port.UpdateCheck`/`app.RedactUpdateCheck`、T06 更新状态契约
- 产出：`DoctorReport.Update` 只读诊断与 `RepairAction` `id="path.symlink"` 契约

- [x] **步骤 1：写失败测试**

  1. `TestCLIDoctor_ZeroNetworkUpdateSummaryAndManagedPathStatus`（`doctor_binary_cli_test.go`）：预置 `<CacheDir>/sync-state/update.json` 与被删除的已登记软链，执行 `agent-hud doctor --json` → 断言零网络零写盘、输出 `binary.managedSymlinkStatus == "missing"`、`update.latestVersion == "2.0.3"`、`update.updateAvailable == true`、无锁文件或目录创建；另测三类人工恢复边界：① 残留 0 字节/截断 `bin/agent-hud.lock`（`LockUnknown`）；② 旧死锁+未闭合 `tx`；③ **无锁无 `tx` 时损坏或符号链接的 `.agent-hud-gen-invalidated.json`** → 均只读输出脱敏 `binary.publishLockWarning` 人工核验恢复指引。
  2. `TestCLIDoctorFix_RepairsRegisteredBrokenSymlinkRecoversTxAndSkipsUnregisteredOrForeign`（`doctor_fix_cli_test.go`）：① 已登记 `.agent-hud-path-managed.json` 且软链缺失时 `doctor --fix --json` 产出 `id == "path.symlink", status == "fixed"` 且 `postReport.binary.managedSymlinkStatus == "ok"`，零改动 `~/.zshrc`；② 未登记、`AGENT_HUD_NO_MODIFY_PATH=1` 或第三方常规文件占坑时返 `status == "skipped"` 保留第三方文件；③ `orphans.sweep` 恢复未闭合 `.agent-hud-publish-tx.json` 并清扫过期 `.stage-*`、死 PID `.agent-hud.lock.tmp.*` 与未锁定 `.agent-hud.old.*.exe`；④ **组合故障测试（0 字节/截断 `LockUnknown` `bin/agent-hud.lock` + 可安全清理的过期缓存临时文件同时存在）**：断言缓存临时文件被正常清扫、`bin/agent-hud.lock` 保留绝不强拆，且 `orphans.sweep` 仍优先返 `status == "failed"`（绝不被 Cache 清理掩盖为 `"fixed"`）并输出脱敏人工恢复指引、`RepairReport.OK == false`；⑤ **无锁无 `tx` 时损坏/符号链接 `.agent-hud-gen-invalidated.json`**：`doctor --fix` 保留损坏文件零改写零 Binary 清扫，且 `orphans.sweep` 返 `status == "failed"` 并附人工恢复指引。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestCLIDoctor_ZeroNetworkUpdateSummary|TestCLIDoctorFix_RepairsRegisteredBrokenSymlink' ./internal/adapter/inbound/cli`
  预期：失败——`DoctorReport.Update` 为空且 `RepairReport.Actions` 无 `path.symlink`。

- [x] **步骤 3：最小实现**

  1. 更新 `internal/app/doctor_service.go`、`internal/app/repair_service.go` 与 `internal/app/lifecycle_redact.go`。
  2. 在 `internal/adapter/inbound/cli/root.go` 完成可选依赖注入与文本输出更新。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestCLIDoctor|TestDoctor|TestRepair' ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T08): add read-only PATH/update doctor diagnostics and path.symlink conservative repair"`

红转绿记录：先行红绿。红：`DoctorReport.Update` 为空、`RepairReport.Actions` 无 `path.symlink` 且组合故障/`gen-invalidated` 损坏未透传 `BinaryBlockReason` 导致 `doctor --fix` 返回退出码 `0`。绿：`cli`+`app` 45 用例、`paths` `TestPathManager|TestSweepOrphans` 全绿、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`、`CGO_ENABLED=0 go vet ./...` 与 `. ./internal` 架构守卫 2 用例全绿。

---

### 任务 9：发布同步校验（`verify_manifest_sync`）、`SKILL.md`、`SECURITY.md`、5 语 `README*.md` 与三平台安全构建门禁

**交付与验证**：补齐 `scripts/bump-version.py` 的 `verify_manifest_sync()` 对 `cli/root.go` 与 `mcp/server.go` 版本号一致性校验；同步更新 `skills/agent-hud/SKILL.md`、`SECURITY.md`（含官方 5 主机 HTTPS 白名单、四重门禁、统一可信执行身份与剩余 POSIX/execve 威胁边界、完整状态机发布事务与三态 PATH 红线）与 5 语 `README*.md`；通过整包架构门禁（`go test -count=1 . ./internal` 覆盖 `TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` 与 `TestASTArchitectureBoundaries`）、完整清单与生命周期一致性测试（`TestCodex|TestUnifiedSkill`）与独立临时目录三平台 `CGO_ENABLED=0` 静态交叉构建。覆盖成功标准 4。

**文件**：
- 修改：`scripts/bump-version.py`（`verify_manifest_sync()` 补齐 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go` 版本一致性校验）
- 修改：`scripts/release_scripts_test.py`（新增 `test_verify_manifest_sync_catches_go_version_drift`）
- 修改：`skills/agent-hud/SKILL.md`（新增 `agent-hud update` 与 `agent-hud path` 指引，严格遵守 `pi_embed_arch_test.go` 违禁词规则）
- 修改：`SECURITY.md`（补充官方 5 主机 HTTPS 白名单 `checksums.txt` 信任锚点、镜像四重校验、统一可信后台执行身份、5 态 14 行封闭可重入持久化发布事务、三态 PATH 保护与本地/OS 原语威胁边界声明〔含 `execve`、`rename(2)`、`unlinkat(2)`、混合版本遗留旧锁兼容边界与跨平台文件身份冻结边界〕）
- 修改：`README.md`、`README.zh-CN.md`、`README.zh-TW.md`、`README.ja.md`、`README.ko.md`（更新 Linux/macOS/Windows 安装指引含 `scripts/install.ps1`、自动 PATH 接入与 `--no-modify-path`、`agent-hud path`、`agent-hud update` 与 `update.mode`/`update.checkIntervalHours`）
- 测试：`scripts/release_scripts_test.py`、`pi_embed_arch_test.go`、`internal/arch_test.go`、`internal/adapter/inbound/cli/codex_manifest_test.go`

**接口**：
- 消费：T01–T08 全部 CLI 契约、脚本入口与安全红线
- 产出：全仓版本同步守卫、5 语文档/安全说明/内嵌 Skill 及三平台 `CGO_ENABLED=0` 交叉构建绿灯

- [x] **步骤 1：写失败测试**

  在 `scripts/release_scripts_test.py` 新增 `test_verify_manifest_sync_catches_go_version_drift`：在临时克隆仓中分别将 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go` 的默认版本改为 `"0.0.1"`，运行 `bump-version.py --verify-sync` → 断言返回非零并指明漂移文件。

- [x] **步骤 2：确认有效红**

  运行：`python3 -m unittest scripts.release_scripts_test -k test_verify_manifest_sync_catches_go_version_drift`
  预期：断言失败——当前 `verify_manifest_sync()` 未校验 `cli/root.go` 与 `mcp/server.go`，返回退出码 `0`。

- [x] **步骤 3：最小实现**

  1. 更新 `scripts/bump-version.py` `verify_manifest_sync()` 纳入 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go`。
  2. 同步更新 `skills/agent-hud/SKILL.md`、`SECURITY.md` 与 5 语 `README*.md`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`python3 scripts/release_scripts_test.py && go test -count=1 . ./internal && go test -count=1 -run 'TestCodex|TestUnifiedSkill' ./internal/adapter/inbound/cli && TMP_BUILD="$(mktemp -d)" && trap 'rm -rf "$TMP_BUILD"' EXIT && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o "$TMP_BUILD/agent-hud-darwin-arm64" ./cmd/agent-hud && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$TMP_BUILD/agent-hud-linux-amd64" ./cmd/agent-hud && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o "$TMP_BUILD/agent-hud-windows-amd64.exe" ./cmd/agent-hud && CGO_ENABLED=0 go vet ./...`
  预期：全部通过，仓库工作区零新增编译产物。

- [x] **步骤 5：提交**

  `git commit -m "docs(T09): sync release verify_manifest_sync, SKILL.md, SECURITY.md, and 5-locale READMEs"`

红转绿记录：先行红绿。红：`test_verify_manifest_sync_catches_go_version_drift` 断言失败（`verify_manifest_sync()` 返回 `0`，未检测 `cli/root.go` 与 `mcp/server.go` 漂移）。绿：`scripts/release_scripts_test.py` 6/6、`bump-version.py --verify-sync` 同步通过、`go test -count=1 . ./internal`（`pi_embed_arch_test.go` + `internal/arch_test.go`）、`TestCodex|TestUnifiedSkill`、`darwin/arm64` + `linux/amd64` + `windows/amd64` 三平台 `CGO_ENABLED=0` 临时目录交叉编译与 `go vet ./...`（native + windows）全绿，仓库零新增编译产物。

## 执行记录

- **隔离工作区**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-25-03-cross-platform-install-path-and-silent-update`
- **分支**：`plan/2026-12-25-03-cross-platform-install-path-and-silent-update`（起点 `407987e66936cc99fc4218b64b80946ed64cc58b`）
- **环境**：`go1.27.5 darwin/arm64`、`node v26.8.2`、`python3 3.9.6`（零新增第三方 Go 依赖）
- **收尾预先决定**：做完再问
- **独立双只读审查与修复记录**：
  - 审查者 #1（正确性与 Spec 符合性）与审查者 #2（代码质量与项目规范）在 `407987e66936cc99fc4218b64b80946ed64cc58b...00bfb98` 上完成只读审查，确认工作区零改动、零新增第三方 Go 依赖、非测试 `internal/` 零 `func init()`、5 语词典 295 key 完整对齐。
  - 逐条核实并按 TDD（先写复现测试确认红再最小修复转绿）关闭全部成立的高/中危发现：
    - `8b6fc5b`：`IsUpdateInCooldown` 严格对齐 Spec 公式（退避到期不被 `LastCheckUnix` 遮蔽、`failureCount==0` 取 `min(nextAllowedUnix, anchor+interval)`、`anchor=max(lastCheck,lastAttempt)`）；`UpdateService` 对齐规则 0（`--post-apply` 全步检查 `ErrUninstallInProgress` 退 `1`、10s 有界超时、严格无空白小写 64-hex）、规则 2（`Action="failed"` 且 `--background` 静默退 `0`）、规则 4（`mode="off"` 锁内重评并仅更新 `lastAttemptUnix`/`lastAction`/`lastReason`、`recordBgIneligible` 清 `FailureCount=0`）、规则 5（前台 `--check` 成功持锁刷新 `update.json`、失败不污染退避）、持久化 `PostApplyWarnings`；`ArchiveVerifier` 锚定预发布后缀拒绝 `2.0.3-rc.1` 冒充 `2.0.3`；隔离 `update_service_test.go` 中 `dev fg --check` 与 `dev bg` 共用的夹具（保留并增强原有断言）。
    - `b9f205b`：`uninstall --resume` 预检阶段在 `diffUninstallTargets` 前置校验 `FrozenPath` 已存在父目录非符号链接（先于二进制删除返 `resume_target_drift` 退 `2`）；`PathManager.acquirePathLocks` 复用 `AcquirePublishLock`、`RepairManagedSymlinkForUpdate` 校验非空摘要并复用 `VerifyStableBinaryIdentityLocked`、`InspectPath` 暴露 `WithDisallowRealWindowsRegistry()` 守卫错误、`installWindowsPath` 检测旧条目漂移并前置生成 `installGenId`、`UninstallCleaner.purgeBinary` 在释放 `publish.flock` 后延迟执行 Windows 广播、相对 `ZDOTDIR`/`XDG_CONFIG_HOME` 安全回退；`binary.go` 去除与 `publish_tx.go` 重复校验逻辑（闭合 `old_moved` 漏报）、`CommitStagedBinary` Step C 在 `--version` 前经 `OpenPinnedRoot` 拒软链元数据、`writeManagedMetadataAtomic` 复用 `WriteFilePinned`；`SnapshotManagedBinaryAndPath` 区分元数据损坏错误；向导退出 `PathGuidance` 脱敏。
    - `25e72c4`：`ensure-binary.sh`（Perl/Python3）与 `ensure-binary.ps1` 修正死锁回收无限循环与非 `ENOENT` 删错 fail-closed、修复 Perl 连续正则覆盖捕获变量及三端预发布版比对（`2.0.3-rc.1 < 2.0.3`）、`ensure-binary.ps1` 补齐 Win32 `OpenProcess`/`GetExitCodeProcess` 精确区分 `alive`/`dead`/`unknown`（防 `AccessDenied` 误拆活锁）、`Get-Item` 识别悬空软链、分离 I/O 与 JSON 异常、校验 `invalidatedPublishGenIds` 为数组、对齐 UNC 控制符与段名校验、`Add-Type` 防重入与 `install.ps1` `try/catch`；补全 `ensure_binary_ps1_test.go` `InvalidatedGens` 落盘、`LockUnknown`、`Go SH + PS1 EX`、`install.ps1` 及强并发断言。
  - 任务外/留待后续迭代的轻微优化（不阻断交付）：`ensure-binary.sh` 在同时缺少 `perl` 与 `python3` 的极简 BusyBox/Alpine 环境（仅具 `flock` CLI + `ln -T`）目前 fail-closed 退出提示需要 `perl`/`python3`（零安全降级）；部分历史旧测试文件（如 `plan4_review_fixes_test.go`、`binary_test.go` 旧用例）尚未补齐 `WithDisallowRealWindowsRegistry()`；`path_common.go` 可后续按 POSIX/Windows 拆文件；`CommitStagedBinary` 复制暂存二进制可在后续改纯流式以降低 64 MiB 内存峰值；脚本崩溃残留 `.agent-hud.atmp.*` 可在后续纳入清扫白名单。
- **回归与验收交付记录（用户询问门全选：全量本地回归 + A1–A8 全量代验 + 推送开 PR）**：
  - 全量本地回归：`CGO_ENABLED=0 go test -race -shuffle=on -count=1 ./...`（35 包 1005 项通过）、`CGO_ENABLED=0 go test -shuffle=on -count=1 ./...`（35 包 1005 项通过）、`CGO_ENABLED=0 go vet ./...` 与 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...` 均通过；`node --test adapters/pi/__tests__/*.test.ts`（31/31 通过）；`python3 scripts/release_scripts_test.py`（6/6 通过）。
  - 隔离真实二进制代验（A1–A8）：8/8 `pass`，完整并排预期与原始输出见 `.spec-dev/2026-12-25-03-cross-platform-install-path-and-silent-update/acceptance/acceptance-report.md`（Windows 原生运行时与 PowerShell 测试交由 PR CI 补齐验证）。
  - 路线图更新：`.spec-dev/roadmaps/2026-12-25-01-agent-hud-v2-polish-and-distribution.md` 子项目 `#2` 已标为 `delivered`。
