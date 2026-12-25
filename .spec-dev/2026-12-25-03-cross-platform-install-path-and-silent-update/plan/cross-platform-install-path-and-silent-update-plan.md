# 跨平台安装路径接入与静默自动更新（cross-platform-install-path-and-silent-update）实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：保留 `<DataDir>/bin/agent-hud[.exe]` 作为权威二进制与锁目录，交付跨 Linux/macOS/Windows 的单源 Go 受管 `PATH` 接入与代际可逆清理，以及可信执行身份、持久化发布事务崩溃自愈、官方 `checksums.txt` 锚定四重校验、两层无环锁提交与代际绑定后置联动的静默自动更新子系统。

**Spec**：`.spec-dev/2026-12-25-03-cross-platform-install-path-and-silent-update/spec/cross-platform-install-path-and-silent-update-design.md`（配套 `.spec-dev/adr/0013-cross-platform-managed-path-and-silent-self-update.md`）

**非目标与全局约束**：
- **非目标**：不引入 Homebrew/Winget/Scoop/npm publish、不引入 GPG/cosign/Ed25519 发布签名、不修改系统级目录（`/usr/local/bin`、`/etc/profile`、`HKLM`）或要求提权、不引入常驻更新守护进程、不自动杀 Codex MCP 子进程、不支持自动降级或跟踪 pre-release。
- **硬约束**：
  - Go `1.27.5`，`CGO_ENABLED=0` 静态单二进制，**零新增第三方 Go 依赖**（复用 stdlib 与已有 `golang.org/x/sys`）。
  - 严守 `internal/arch_test.go`：`internal/` 非测试代码禁止 `func init()`，`domain` 零 IO/OS/网络依赖，`port` 与 `app` 严禁导入 `adapter` 或 `charm.land/*`（解压验证与 Stage 3 子进程执行均通过 `internal/port` 出站端口解耦）。
  - 严守 `render`/`hook` 热路径零同步网络与恒返回退出码 `0`；后台更新触发仅启动当前可信运行二进制（`os.Executable()` 绝对非空路径），绝不盲目执行未校验稳定槽位或裸文件名；MCP 保持 220ms 硬截止 Winning Gate 与 450ms 退出预算；`doctor` 保持零网络零写盘。
  - 严守**两层严格无环锁偏序**：第一层 `L1a (<DataDir>/lifecycle-data.flock) → L1b (<DataDir>/bin/lifecycle-binary.flock) → L2 (<CacheDir>/lifecycle-cache.flock) → L3 (<ConfigDir>/lifecycle-config.flock)` → 第二层 `sync-state/update.flock → bin/agent-hud.lock`（`config.jsonc.lock` 独立位于 `L3` 之后）；`*.flock` 永久不 unlink；所有状态与元数据文件 `0600`、目录 `0700`（`~/.local/bin` 新建 `0755`）。
  - 不改动 `.agent-hud-managed.json`（Schema v1）与 `scripts/ensure-binary.{sh,ps1}` 纯 stdout 原语契约；普通安装默认不降级更高受管稳定版；新增/扩展 JSON 报告均经递归脱敏投影、空切片序列化为 `[]`、诊断布尔无 `omitempty`、参数错退 `2` 时 `--json` 仅向 stdout 输出单行 JSON 错误信封且 stderr 为空。
  - **测试安全隔离**：所有 Windows 涉及 PATH 的单元/CLI/向导/卸载测试必须注入内存 `winEnvPathStore`（严禁访问真实 `HKCU\Environment`）；隔离 env map 显式覆盖 `AGENT_HUD_DATA_DIR`、`AGENT_HUD_NO_MODIFY_PATH`、`ZDOTDIR`，并验证 `envVal` 不回退 `os.Getenv`。
  - `checksums.txt` 严格限 5 个官方 HTTPS 主机（`github.com`、`objects.githubusercontent.com`、`release-assets.githubusercontent.com`、`github-releases.githubusercontent.com`、`raw.githubusercontent.com`，最多 5 跳、上限 `1 MiB + 1`、剥离跨域敏感头）；归档下载每跳强 HTTPS（最多 5 跳、超时 45s、上限 `64 MiB + 1`、解压 `<= 128` 条目且总展开 `<= 64 MiB + 1`）；退避阶梯 `[300, 900, 3600, 14400]` 秒；Stage 3 有界 10s；`.stage-*` 孤儿阈值 600s（活 PID 与活跃 `pendingAttempt` 豁免）；`.old`/`.upd` 孤儿阈值 60s（未闭合 `.agent-hud-publish-tx.json` 或稳定二进制缺失时绝不清扫）。

**架构与关键取舍**：
- 所有跨平台 PATH 接入与撤销收敛至唯一 Go `PathManager`（实现 `port.PathConfigurator`），独立持久化含 `installGenId` 与 `blockSha256` 的 `.agent-hud-path-managed.json`（含写失败补偿回滚、跨 `DataDir` 同 `$HOME` 互斥锁、POSIX `os.Symlink` 原子新建、macOS Bash 启动文件优先序、rc 并发快照重验及 Windows 幂等 `addedByAgentHUD` 与锁外有界广播），并通过 `UninstallPathForUninstall` 与 `SnapshotManagedPath` 支撑代际防重装误删卸载（详见 Spec「方案设计 1 & 3」）。
- 自更新按「Stage 1（`L2 → update.flock` 写 60s 在途租约、官方锚定四重校验暂存与 `pendingAttempt`）→ Stage 2（`CommitStagedBinary` 按两层无环序持 5 锁、`.agent-hud.upd.*` 同目录复制重验与 `.agent-hud-publish-tx.json` 崩溃自愈事务提交）→ Stage 3（`PostApplyRunner` 核验稳定摘要后拉起新二进制执行代际绑定 `--post-apply --json`）」解耦慢下载与二进制写锁（详见 Spec「方案设计 2」）。
- 首个任务（T01）直接打通 `agent-hud path` 真实跨平台闭环并一次定义完整 `FrozenPathManifest` DTO；优先复用既有字段（如 `WizardOptions.Env`）与可选 `Set*` 注入模式避免无关构造签名震荡；门禁测试按包运行且交叉构建输出至独立临时目录避免误删仓库文件。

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
| T01 跨平台 `PathManager`、严格绝对 `AGENT_HUD_DATA_DIR` 对齐与 `agent-hud path` 首条端到端闭环 | — | 既有 `paths.DataDir`/`BinaryManager`/`AcquireFileLock`/`TryAcquireSharedLock`/`WriteFilePinned`、`cli.Runner` | 绝对路径校验 `paths.DataDir`、`port.FrozenPathManifest`/`PathConfigReport`/`PathConfigurator`/`PathUseCase`、`port.BinaryStatus` 扩展字段、`port.UninstallJournalTargets` 完整冻结字段、`app.PathService`、`agent-hud path` CLI |
| T02 持久化发布事务与 Windows rename-aside、`InstallToStable` 防降级、生命周期入口（`init`/`setup`/`config --wizard`）与对称安装脚本（`install.sh`/`install.ps1`） | T01 | `port.PathConfigurator`、`port.PathConfigReport`、`agent-hud path install`、既有 `WizardOptions.Env` | `.agent-hud-publish-tx.json` 事务/自愈原语、`paths.ReplaceBinaryWithTx`、`paths.RecoverInterruptedPublishTx`、`paths.OldBinaryNameRegex`/`UpdateTempNameRegex`、`BinaryInstaller.CleanupStaleOldBinaries`、`InitApplyRequest.NoModifyPath`、`tui.Deps.{Version,Binary,Path}`、`scripts/install.sh`/`scripts/install.ps1` 及 `ensure-binary.{sh,ps1}` 防降级 |
| T03 两层无环 `SweepOrphans` 与 `uninstall --plan/--apply` 代际防重装误删、`PreservedPaths` 及更新缓存清理 | T01, T02 | `port.PathConfigurator.{SnapshotManagedPath,UninstallPathForUninstall}`、`port.UninstallJournalTargets` 冻结字段、`paths.RecoverInterruptedPublishTx`/`.old`/`.upd` 规则 | 两层无环 `paths.SweepOrphans`、`port.UninstallJournalStep.{BinaryRemoved,PreservedPaths}`、`port.UninstallStepResult.PreservedPaths`、`UninstallCleaner` `purge.binary` 代际三分支与映射表、`purge.cache` `update.flock`/`update-stage` 清理 |
| T04 共享纯领域 `semver`、全局 `update` 配置块、`config apply` JSON Patch 分类与 Fail-Closed `EffectiveNetworkPolicy` | — | 既有 `config.Profile`/`MergeWorkspaceOverlay`/`ValidateProfile`/`DiffProfile`/`ResolveEffectiveNetworkPolicy`、`cli/config_lifecycle_cmd.go`、`daemon.CompareSemver` | `semver.Parse`/`semver.Compare`/`semver.IsStableTag`、`config.UpdateSpec`、`config.EffectiveNetworkPolicy.{UpdateCheck,UpdateAutoApply,UpdateMode}`、`cli.classifyConfigFieldKind` 更新项支持、`schemas/config.schema.json` `update` 节 |
| T05 官方锚定 `ReleaseFetcher`、`ArchiveVerifier`、`PostApplyRunner` 与 `update.flock` 状态存储 | T04 | `semver.IsStableTag`、`paths.TryAcquireSharedLock`/`TryAcquireFileLock` | `port.PendingUpdateAttempt`/`UpdateState`/`UpdateCheck`/`PostApplyAction`/`UpdateReport`、`port.ReleaseFetcher`/`ArchiveVerifier`/`PostApplyRunner`/`UpdateStateStore`/`BackgroundUpdateTrigger`/`ManagedAssetReconciler`/`UpdateUseCase`、`app.RedactUpdateCheck`、`update.{HTTPFetcher,ArchiveVerifier,PostApplyRunner,StateStore}` |
| T06 两层无环 5 锁 `CommitStagedBinary`、代际绑定 `UpdateService` 与 `agent-hud update` CLI | T01, T02, T04, T05 | `port.PathConfigurator.RepairManagedSymlinkIfOwned`、`paths.ReplaceBinaryWithTx`/`RecoverInterruptedPublishTx`、`config.EffectiveNetworkPolicy`、`port.{ReleaseFetcher,ArchiveVerifier,PostApplyRunner,UpdateStateStore}`、`daemon.ShutdownIfOutdated` | `port.BinaryInstaller.{CheckUpdateEligibility,CommitStagedBinary}`、`BinaryManager.{CheckUpdateEligibility,CommitStagedBinary}`、`JSONSettingsStore.EnsureManagedPiPackageIfOwned`、`app.UpdateService`（含 `IsUpdateInCooldown` 与 `--post-apply`）、`agent-hud update` CLI |
| T07 热路径可信可执行文件非阻塞更新触发（60s 防抖 + `--host`）、`notify` 低优先级 `Notice` 与 5 语词典 | T04, T05, T06 | `config.EffectiveNetworkPolicy`、`port.UpdateStateStore`、`app.IsUpdateInCooldown`、`agent-hud update --background --host <h>` | `sync.BackgroundUpdateTrigger`（绑定 `os.Executable()` 绝对可信路径）、`RenderService` Step 10 60s 防抖触发与 Step 12 `notify` 低优 `Notice`、5 语 `internal/adapter/outbound/i18n/locales/*.json` 词条 |
| T08 `agent-hud doctor [--fix]` 只读 PATH/更新诊断、中断发布自愈与 `path.symlink` 保守自愈 | T01, T03, T05, T06 | `port.PathConfigurator.{InspectPath,RepairManagedSymlinkIfOwned}`、两层无环 `SweepOrphans`、`port.UpdateStateStore.LoadState`、`app.RedactUpdateCheck` | `DoctorReport.Update` 只读摘要、`RepairService` `id="path.symlink"` 保守修复与 `verifyPostConditions`、`doctor` 文本/JSON 输出扩展 |
| T09 发布同步校验（`verify_manifest_sync`）、`SKILL.md`、`SECURITY.md`、5 语 `README*.md` 与三平台安全构建门禁 | T02, T06, T07, T08 | T01–T08 全部 CLI 契约、脚本与安全红线 | `scripts/bump-version.py` `verify_manifest_sync()`（覆盖 `cli/root.go` 与 `mcp/server.go`）、同步更新的 `SKILL.md` / `SECURITY.md` / 5 语 `README*.md`、临时目录三平台 `CGO_ENABLED=0` 交叉构建验证 |

---

### 任务 1：跨平台 `PathManager`、严格绝对 `AGENT_HUD_DATA_DIR` 对齐与 `agent-hud path` 首条端到端闭环

**交付与验证**：打通首条端到端用户闭环 `agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`，并一次定义完整 `FrozenPathManifest` 与 `UninstallJournalTargets` PATH 冻结结构：统一 Go/Pi/脚本严格校验绝对 `AGENT_HUD_DATA_DIR`（保尾随空格、拒相对与盘符相对路径）；POSIX 经直接 `os.Symlink` 建软链、跨 `DataDir` 同 `$HOME` 临时互斥锁、macOS Bash `.bash_profile → .bash_login → .profile` 启动文件优先序、逐行配对标记块/无末尾换行补齐/写前快照并发重验/`blockSha256` 漂移保护与 `fish` 独立文件清理；Windows 类型感知 `HKCU\Environment\Path`（保 `REG_EXPAND_SZ`、幂等继承 `addedByAgentHUD`、写后回读、锁外 2s 总预算广播）；元数据写失败自动补偿回滚；修正 `InspectBinary` 有效/遮蔽与基于真实写入路径的安全转义 `pathGuidance`。覆盖 ADDED Requirement「跨平台受管 `PATH` 自动接入与独立控制（`agent-hud path`）」全部 6 个 Scenario。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/path_common.go`（`PathManager`、`.agent-hud-path-managed.json`（含 `installGenId` 与 `blockSha256`）、同 `$HOME` 哈希互斥锁、POSIX 软链/逐行标记块/并发快照重验/故障补偿回滚、`winEnvPathStore` 抽象、`InspectPath`/`InstallPath`/`RepairManagedSymlinkIfOwned`/`UninstallPath`/`UninstallPathForUninstall`/`SnapshotManagedPath`）
- 创建：`internal/adapter/outbound/storage/paths/path_unix.go`（`//go:build !windows` 平台默认占位）
- 创建：`internal/adapter/outbound/storage/paths/path_windows.go`（`//go:build windows`，基于 `golang.org/x/sys/windows/registry` 与锁外有界 `user32.dll` `SendMessageTimeoutW` 实现真实 `winEnvPathStore`）
- 创建：`internal/app/path_service.go`（`PathService` 编排与脱敏输出）
- 创建：`internal/adapter/inbound/cli/path_cmd.go`（`agent-hud path <status|install|uninstall> [--no-modify-path] [--json]` 解析、参数互斥退出码 `2` 与输出）
- 修改：`internal/port/inbound.go`（扩展 `BinaryStatus` 6 字段、`BinaryInstallResult.PathResult`、新增 `FrozenRCEntry`/`FrozenWindowsPath`/`FrozenPathManifest`/`PathConfigReport`/`PathUseCase`，并在 `UninstallJournalTargets` 一次性新增 `FrozenBinarySHA256`/`FrozenPath`/`UpdateStageDir`）
- 修改：`internal/port/outbound.go`（新增 `PathInstallOptions`、`PathUninstallOptions`、`PathConfigurator`）
- 修改：`internal/adapter/outbound/storage/paths/paths.go`（新增 `IsValidAbsoluteDir` 拒相对与 Windows `C:foo` 盘符相对形式、保留合法尾随空格；`DataDir(env)` 优先支持合法绝对 `AGENT_HUD_DATA_DIR` 且提供 `ValidateDataDirEnv(env)` 供 fail-closed 校验；`StableBinaryPath(env)` 空 `DataDir` 返回 `""` 绝不回退裸文件名——检查并同步现有调用方）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（修正 `InspectBinary` 的 `PathEffective`/`PathShadowed`/`ManagedSymlink*`/`PathConfig*` 与按实际写入路径安全转义的分态 `pathGuidance`）
- 修改：`internal/app/lifecycle_redact.go`（扩展 `RedactBinaryStatus`/`redactBinaryInstallResult`/`redactUninstallJournal`，新增 `RedactPathConfigReport`）
- 修改：`internal/adapter/inbound/cli/root.go`（`Deps.Path`、`NewDefaultRunner` 装配与 `case "path":` 路由及用法行）
- 修改：`adapters/pi/binary.ts`（`AGENT_HUD_DATA_DIR` 绝对路径校验与保留尾随空格对齐）
- 测试：`internal/adapter/outbound/storage/paths/path_manager_test.go`、`internal/adapter/inbound/cli/path_cli_test.go`、`adapters/pi/__tests__/review_fixes.test.ts`

**接口**：
- 消费：既有 `paths.HomeDir`、`paths.IsRepoOverlapDir`、`paths.TryAcquireSharedLock`、`paths.AcquireFileLock`、`paths.OpenPinnedRoot`、`paths.WriteFilePinned`、`cli.Runner`
- 产出：
  - `paths.ValidateDataDirEnv(env map[string]string) (string, error)`
  - `port.FrozenPathManifest`、`port.PathConfigReport`、`port.PathConfigurator`、`port.PathUseCase`
  - `paths.NewPathManager(opts ...PathOption) *PathManager`（含 `WithPathGOOS`、`WithWinEnvPathStore`、`WithBeforeRCWriteHook`、`WithBeforeMetaWriteHook` 测试注入选项）

- [ ] **步骤 1：写失败测试**（每个 Scenario 独立命名测试，隔离 env 显式覆盖 `AGENT_HUD_DATA_DIR`/`AGENT_HUD_NO_MODIFY_PATH`/`ZDOTDIR`，Windows 用例强制注入内存 `winEnvPathStore`）

  1. `TestPathCLI_LinuxUserBinAlreadyInPathSkipsRC`：Linux 模拟环境、`~/.local/bin` 已在 `PATH`、稳定二进制已就位，执行 `agent-hud path install --json` → 断言退出码 `0`、软链指向稳定路径、`rcAction == "already_in_path"`、`reloadRequired == false`、零 rc 创建、落盘 `0600` `.agent-hud-path-managed.json` 含 `installGenId`。
  2. `TestPathCLI_DarwinZshZDOTDIRBashLoginPrecedenceAndTrailingNewline`：macOS 环境设自定义 `ZDOTDIR` 且 `$ZDOTDIR/.zshrc` 末尾无换行符、另设既有 `~/.bash_login`（无 `~/.bash_profile`）→ 连续两次 `zsh` `path install --json` 后切 `bash` 再执行一次 → 断言首次补前置换行追加受管块、`pathGuidance` 含真实转义 `$ZDOTDIR/.zshrc` 的 `source` 而非 `echo ... >>`；第二次 `up_to_date` 零字节变化；第三次写入 `~/.bash_login`（绝不新建遮蔽性的 `~/.bash_profile`）并合并保留两份 `rcFiles[]` 及 `blockSha256`。
  3. `TestPathCLI_POSIXThreeStateConcurrentEditorAndMetaRollback`：测试① 常规文件/第三方软链占坑与并发创建第三方文件（`os.Symlink` `EEXIST` 不覆盖）；② 符号链接 `~/.zshrc` 与写前钩子模拟外部编辑器并发修改 `~/.zshrc` 返 `skipped_concurrent_modification` 零覆盖；③ 无标记 `conf.d/agent-hud.fish` 返 `skipped_foreign`，受管 `agent-hud.fish` 卸载为空自动删文件；④ 用户修改受管块内部（`blockSha256` 失配）时卸载保守保留；⑤ 模拟 `.agent-hud-path-managed.json` 写失败自动回滚本次写入的软链与 rc 块。
  4. `TestPathCLI_CorruptMarkerMissingBinaryAndRelativeDataDirFailClosed`：测试单边/重复标记块返 `skipped_corrupt_marker`；稳定二进制缺失返 `ok==false, action=="failed", reason=="stable_binary_missing"` 退 `1`；`AGENT_HUD_DATA_DIR=rel/dir` 或 `C:rel` 返 `reason=="invalid_data_dir"` 退 `1`；并验证带合法尾随空格的绝对 `AGENT_HUD_DATA_DIR` 保留原样且显式 `env` 不回退 `os.Getenv`。
  5. `TestPathManager_WindowsHKCUExpandSZIdempotentOwnershipAndLockFreeBroadcast`：内存 `winEnvPathStore` 模拟 `REG_EXPAND_SZ`（含 `%USERPROFILE%\bin`）与 `REG_SZ` 字面量对比，连续两次 `InstallPath` 断言第二次保持 `addedByAgentHUD == true` 且广播在释放 `bin/agent-hud.lock` 之后调用、写后回读验证；再 `UninstallPath` 仅移除 `<DataDir>\bin` 保留 `%USERPROFILE%\bin` 与 `REG_EXPAND_SZ`；测试安装前已存在条目记录 `addedByAgentHUD == false` 且卸载不移除；测试含分号目录拒写。
  6. `TestPathCLI_NoModifyPathOptOutDoesNotBlockExplicitUninstall`：`--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1` 下 `path install` 返 `opt_out`（退 `0` 零写盘），设 `AGENT_HUD_NO_MODIFY_PATH=1` 执行 `path uninstall` 仍正常卸载；互斥/非法参数退 `2` 输出单行 JSON 错误信封且 stderr 为空。
  7. `TestPiBinaryAndInspectBinaryAlignment`：`adapters/pi/__tests__/review_fixes.test.ts` 验证 `AGENT_HUD_DATA_DIR` 绝对路径优先与拒绝相对路径；`binary_test.go` 验证 `InspectBinary` 在 `stableExists == false` 时 `pathShadowed == false`、软链生效时 `pathEffective == true && pathGuidance == ""`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestPath|TestInspectBinary' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli`
  预期：编译/断言失败——`PathConfigurator`/`PathManager`/`path` 命令及新增字段尚未实现。

- [ ] **步骤 3：最小实现**

  1. 在 `internal/port/inbound.go` 与 `internal/port/outbound.go` 定义全部 PATH 端口、报告与 `FrozenPathManifest` / `UninstallJournalTargets` 冻结字段。
  2. 更新 `paths/paths.go`（绝对路径校验 `AGENT_HUD_DATA_DIR`、合法尾随空格保护与空 `DataDir` 安全行为）与 `adapters/pi/binary.ts`。
  3. 实现 `paths/path_{common,unix,windows}.go`（含 `os.Symlink` 原子新建、同 `$HOME` 哈希锁、macOS Bash 启动文件优先级、逐行标记块/快照并发重验/`blockSha256`、Windows 类型感知规范化/幂等 `addedByAgentHUD`/锁外 2s 有界广播、元数据写失败补偿回滚）。
  4. 更新 `paths/binary.go`（`InspectBinary` 与安全转义分态 `pathGuidance`）、`app/path_service.go`、`app/lifecycle_redact.go`、`cli/path_cmd.go` 与 `cli/root.go`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestPath|TestInspectBinary' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli && node --test adapters/pi/__tests__/review_fixes.test.ts && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T01): add cross-platform managed PathManager, strict AGENT_HUD_DATA_DIR, and agent-hud path CLI"`

红转绿记录：[执行时填写]

---

### 任务 2：持久化发布事务与 Windows rename-aside、`InstallToStable` 防降级、生命周期入口（`init`/`setup`/`config --wizard`）与对称安装脚本（`install.sh`/`install.ps1`）

**交付与验证**：在 `BinaryManager` 建立持久化发布事务 `.agent-hud-publish-tx.json`（`prepared → old_moved → new_activated → provenance_committed`）、Windows 同目录 rename-aside（`.agent-hud.old.<ts>.<pid>.<4hex>.exe`）、独立命名更新暂存（`.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]`，不冲突 `reBootstrapStage`）、崩溃/归属失败自愈（`RecoverInterruptedPublishTx`）、`CleanupStaleOldBinaries` 及 `InstallToStable` 默认不降级更高受管稳定版；将受管 PATH 自动接入集成至 `init --apply`、`setup`、`config --wizard`（复用既有 `WizardOptions.Env` 与可选 `Set*` 注入，绝不破坏既有构造测试调用点）、`scripts/install.sh` 与新增 `scripts/install.ps1`；同步更新 `ensure-binary.{sh,ps1}` 绝对 `AGENT_HUD_DATA_DIR` 校验与非 `AGENT_HUD_FORCE=1` 防降级保护，迁移 `init_cli_test.go:346-404` 旧断言并全量注入内存 `winEnvPathStore`。覆盖 ADDED Requirement 4 与 MODIFIED Requirements 1 & 2。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/publish_tx.go`（`.agent-hud-publish-tx.json` 事务结构、`RecoverInterruptedPublishTx`、`ReplaceBinaryWithTx`、`OldBinaryNameRegex`、`UpdateTempNameRegex`、`CleanupStaleOldBinaries`）
- 创建：`scripts/install.ps1`（Windows 对称安装脚本：支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`，调用 `ensure-binary.ps1` 后执行 `"$BinPath" path install`）
- 修改：`internal/port/inbound.go`（`InitApplyRequest.NoModifyPath bool`）
- 修改：`internal/port/outbound.go`（`BinaryInstaller` 新增 `CleanupStaleOldBinaries(env map[string]string) ([]string, error)`）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（`InstallToStable` 先执行 `RecoverInterruptedPublishTx`、检查已有受管稳定二进制版本拒绝默认降级、复用 `ReplaceBinaryWithTx` 及测试注入 `WithRenameFn`/`WithVersionProbeFn`/`WithProvenanceWriteHook`）
- 修改：`internal/app/init_service.go`（新增可选 `SetPathConfigurator(port.PathConfigurator)` 避免破坏既有测试构造调用点；`Apply` 在稳定二进制就位且非 `--no-install-binary`/非 `binRes.Action=="skipped"`/非 opt-out 时调 `InstallPath`，硬 I/O 错作非致命告警记入 `Binary.PathResult`）
- 修改：`internal/adapter/inbound/cli/init_cmd.go`（新增 `--no-modify-path` flag 与文本输出）
- 修改：`internal/adapter/inbound/tui/theme.go`、`internal/adapter/inbound/tui/wizard.go`（`tui.Deps` 增 `Version`/`Binary`/`Path`；复用既有 `WizardOptions.Env`，仅新增 `NoModifyPath bool`；`WizardResult` 增 `BinaryResult`/`PathResult`；`finalizeAndSave` 持 `L1a (LOCK_SH)` 依次执行 `InstallToStable` → `InstallPath` → 保存配置 → 绑定所选宿主）
- 修改：`internal/adapter/inbound/cli/root.go`（`setup` 与 `config --wizard` 接受 `--no-modify-path`、注入 `Binary`/`Path`/`Version` 与 `initSvc.SetPathConfigurator`、退出 `AltScreen` 后向 stdout 输出摘要与 `pathGuidance`）
- 修改：`scripts/install.sh`（支持 `--no-modify-path` 与 `--wire <host>` 任意顺序，默认调用 `"$BIN_PATH" path install`）
- 修改：`scripts/ensure-binary.sh`、`scripts/ensure-binary.ps1`（校验绝对 `AGENT_HUD_DATA_DIR`、非 `AGENT_HUD_FORCE=1` 时已存在归属有效且 SemVer `>= $VERSION` 稳定二进制走快路径不降级；`ensure-binary.ps1` 同步支持检测并恢复中断 `.agent-hud-publish-tx.json`）
- 测试：`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/init_cli_test.go`（迁移 L346–404 旧 `.zshrc` 断言并注入内存 `winEnvPathStore`）、`internal/adapter/inbound/tui/wizard_test.go`、`scripts/ensure_binary_test.go`

**接口**：
- 消费：T01 `port.PathConfigurator`、`port.PathConfigReport`、`agent-hud path install`、既有 `WizardOptions.Env`
- 产出：
  - `paths.OldBinaryNameRegex`（`^\.agent-hud\.old\.[0-9]+\.[0-9]+\.[0-9a-f]{4}\.exe$`）
  - `paths.UpdateTempNameRegex`（`^\.agent-hud\.upd\.[0-9]+\.[0-9]+\.[0-9a-f]{4}(\.exe)?$`）
  - `paths.RecoverInterruptedPublishTx(binDir, goos string) error`
  - `paths.ReplaceBinaryWithTx(...)`（供 T06 `CommitStagedBinary` 复用）
  - `BinaryInstaller.CleanupStaleOldBinaries(env map[string]string) ([]string, error)`
  - `InitService.SetPathConfigurator(port.PathConfigurator)`

- [ ] **步骤 1：写失败测试**

  1. `TestPublishTx_WindowsRenameAsideCrashAndProvenanceRecovery`（`binary_test.go`）：模拟 Windows GOOS，验证① 正常 rename-aside 生成 `.agent-hud.old.<ts>.<pid>.<4hex>.exe` 与独立 `.agent-hud.upd.*`（确认不匹配 `reBootstrapStage`）并在成功后删 `.agent-hud-publish-tx.json`；② 移入新 `.exe` 失败自动迁回 `.old`；③ 第一次 rename 后模拟进程崩溃（稳定文件缺失且 tx=`old_moved`）→ `RecoverInterruptedPublishTx` 完整迁回 `.old` 至 `agent-hud.exe`；④ 激活新 `.exe` 后模拟 `.agent-hud-managed.json` 写失败（保留 tx=`new_activated`）→ 下次恢复自动补齐归属元数据并清 tx；⑤ 已有归属有效 `2.0.3` 时用 `2.0.2` 调 `InstallToStable` 返 `up_to_date`（`newer_stable_preserved`）不降级；⑥ `CleanupStaleOldBinaries` 在 tx 未闭合或稳定文件缺失时绝不删除 `.old`。
  2. `TestCLIInitApplyInstallsPathOptOutAntiDowngradeAndNonFatalIO`（`init_cli_test.go`，注入内存 `winEnvPathStore` 与完整隔离 env，迁移 L346–404 旧 `.zshrc` 断言）：覆盖正常二进制默认写受管 `.zshrc` 块、`--no-modify-path` 保原样并记 `Binary.PathConfigStatus == "opt_out"`、已有受管 `2.0.3` 不被旧版降级、默认 `.test` 跳过 `InstallPath`、只读 `$HOME` 遇硬 I/O 错记录非致命 `Binary.PathResult` 且 `init --apply` 返回 `0`。
  3. `TestWizardFinalizeAndSaveInstallsStableBinaryAndPath`（`wizard_test.go`）：注入内存 `winEnvPathStore`，验证 `setup` 第 5 步保存（含 `len(selectedHosts) == 0`）在 `L1a (LOCK_SH)` 下执行 `InstallToStable` + `InstallPath`、`NoModifyPath: true` 跳过 PATH、非 TTY `setup --no-modify-path` 与 `config --wizard --no-modify-path` 仍返退出码 `2`。
  4. `TestInstallScriptsPathOptOutAndEnsureBinaryAntiDowngrade`（`scripts/ensure_binary_test.go`）：隔离 `HOME` 与 `AGENT_HUD_DATA_DIR` 下实测 `scripts/install.sh`（默认接入、`--no-modify-path` 跳过、`--no-modify-path --wire` 顺序无关），实测已有受管更高版本 `9.9.9` 时 `ensure-binary.sh`（非 `AGENT_HUD_FORCE=1`）不降级、`AGENT_HUD_DATA_DIR=rel` 拒绝执行；静态验证 `scripts/install.ps1` 与 `ensure-binary.ps1` 对称支持 `-NoModifyPath`/`--no-modify-path`/`-Wire`/`--wire` 与防降级逻辑。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestPublishTx_|TestCLIInitApplyInstallsPath|TestWizardFinalizeAndSaveInstallsStableBinaryAndPath|TestInstallScriptsPathOptOut' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui ./scripts`
  预期：失败——缺少 `publish_tx.go`、`--no-modify-path`、`tui.Deps.Binary`/`Path` 与 `scripts/install.ps1`。

- [ ] **步骤 3：最小实现**

  1. 创建 `paths/publish_tx.go` 并改造 `paths/binary.go`（`InstallToStable` 复用事务与防降级，新增 `CleanupStaleOldBinaries`），同步更新 `internal/port/{inbound,outbound}.go`。
  2. 更新 `app/init_service.go`（`SetPathConfigurator`）、`cli/init_cmd.go`、`tui/theme.go`、`tui/wizard.go`（复用 `WizardOptions.Env`）、`cli/root.go`，并迁移 `init_cli_test.go` 注入内存 `winEnvPathStore`。
  3. 更新 `scripts/install.sh`、`scripts/ensure-binary.{sh,ps1}` 并创建 `scripts/install.ps1`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/tui && go test -race -count=1 -run 'TestCLIInit|TestInstallScripts|TestEnsureBinary' ./internal/adapter/inbound/cli ./scripts && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T02): add publish-tx Windows rename-aside, anti-downgrade, and PATH setup across init/setup/scripts"`

红转绿记录：[执行时填写]

---

### 任务 3：两层无环 `SweepOrphans` 与 `uninstall --plan/--apply` 代际防重装误删、`PreservedPaths` 及更新缓存清理

**交付与验证**：将 `SweepOrphans` 统一到全局两层无环锁偏序（`L1a → L1b[仅 <DataDir>/bin 已存在] → L2 → L3 → Tier 2`），与 `update.flock`/`bin/agent-hud.lock` 互斥且在未闭合 `.agent-hud-publish-tx.json`、稳定二进制缺失、活 PID 或活跃 `pendingAttempt` 下零误删；完善 `UninstallCleaner` 与 `UninstallService` 的首次 `SnapshotManagedPath` + `FrozenBinarySHA256` 冻结、`BinaryRemoved` 检查点防中断重装误删、`UninstallStepResult.PreservedPaths` 公开 DTO 输出、两层 `purge.cache` 更新锁防护（区分 Phase B `L2` 阻断与 Pass 1 孤立 `update.flock` 防护）以及 `purge.binary` 零锁自冲突映射表。覆盖 MODIFIED Requirement 3 全部 2 个 Scenario 与 ADDED Requirement 3 清扫互斥要求。

**文件**：
- 修改：`internal/port/inbound.go`（`UninstallJournalStep` 新增 `PreservedPaths []string` 与 `BinaryRemoved bool`；`UninstallStepResult` 新增 `PreservedPaths []string`）
- 修改：`internal/port/outbound.go`（`UninstallFileCleaner` 新增 `SnapshotManagedBinaryAndPath() (binarySHA string, pathMeta *FrozenPathManifest, err error)`，避免 `ResolveBaseTargets` 重读元数据）
- 修改：`internal/app/lifecycle_redact.go`（`redactUninstallJournal`/`RedactUninstallReport` 脱敏并规范化 `PreservedPaths` 为非 `nil` `[]`）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（两层无环四锁获取 `L1a → L1b[仅 bin 已存在] → L2 → L3`；Cache 域非阻塞取 `sync-state/update.flock`，排除活跃 `pendingAttempt` 与活 PID 后按 `^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$` 清扫；Binary 域以 50ms 试取 `bin/agent-hud.lock`，先调用 `RecoverInterruptedPublishTx` 并校验无未闭合 tx 且稳定二进制完整匹配归属，再按 `<ts>`/`<pid>` 清扫 `.agent-hud.old.*.exe` 与孤儿 `.agent-hud.upd.*`）
- 修改：`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`（新增 `WithPathConfigurator` 默认 `NewPathManager()`；实现 `SnapshotManagedBinaryAndPath`；`ResolveBaseTargets` 仅解析纯目录含 `UpdateStageDir` 不读元数据；`InspectPurgeTargets` 跳过受管软链免误报外部二进制；`purgeCache` Pass 1 查 `sync-state/update.flock`、Pass 2 清理 `sync-state/update.json` 与 `update-stage/.stage-*`；`purgeBinary` 严格按代际校验、`BinaryRemoved`、三分支与 5 行映射表调 `UninstallPathForUninstall`）
- 修改：`internal/app/uninstall_service.go`（首次 `Plan`/`Apply` 调 `SnapshotManagedBinaryAndPath` 冻结 `FrozenBinarySHA256` 与 `FrozenPath`；`--resume` 仅验证冻结路径规范父目录未漂移、不重读元数据亦不校验 `$SHELL`、兼容旧版 v1 日志不推断未冻结 PATH 删除；`purge.binary` 删完二进制后立即经回调持久化 `step.BinaryRemoved = true`；将 `pRes.PreservedPaths` 映射至 `UninstallJournalStep`/`UninstallStepResult` 并跨 `--resume` 合并历史 `AffectedPaths`）
- 测试：`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`（全部注入内存 `winEnvPathStore`）

**接口**：
- 消费：T01 `port.PathConfigurator.{SnapshotManagedPath,UninstallPathForUninstall}` 与 `UninstallJournalTargets` 冻结字段、T02 `paths.RecoverInterruptedPublishTx`/`OldBinaryNameRegex`/`UpdateTempNameRegex`
- 产出：
  - `paths.UpdateStageFileRegex`（`^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$`）
  - `paths.WithPathConfigurator(pm port.PathConfigurator) UninstallCleanerOption`
  - `port.UninstallStepResult.PreservedPaths` 与 `port.UninstallJournalStep.{BinaryRemoved, PreservedPaths}`

- [ ] **步骤 1：写失败测试**

  1. `TestSweepOrphans_TwoTierLockOrderTxGuardAndLivePIDProtection`（`sweeper_test.go`）：① 无 `<DataDir>/bin` 时绝不创建 `bin/` 或 `lifecycle-binary.flock`；② 重叠 XDG 目录验证严格 `L1a → L1b → L2 → L3 → Tier 2` 顺序；③ `update.flock` 忙或 `.stage-*` PID 存活或被活跃 `pendingAttempt` 引用时即使超 600s 也不删，释放且死 PID 后清理；④ `bin/agent-hud.lock` 忙、未闭合 `.agent-hud-publish-tx.json` 或稳定二进制缺失时绝不删 `.agent-hud.old.*.exe` / `.agent-hud.upd.*`；⑤ 正常稳定文件完整且死 PID 时清扫 `.old`/`.upd`。
  2. `TestUninstallPurgeBinary_GenerationGuardPreservedPathsAndResume`（`uninstall_cleaner_test.go` + `uninstall_cli_test.go`，注入内存 `winEnvPathStore`）：
     - 情形 A：稳定二进制 + 受管软链 + `~/.zshrc` 块全部零锁自冲突清除；另测软链被第三方替换返回 `done` 且第三方路径出现在 CLI JSON `steps[].preservedPaths`；
     - 情形 B：首次卸载删完二进制（日志 `BinaryRemoved == true`）后模拟 PATH 硬 I/O 失败（退 `1`，保留日志与 `.agent-hud-path-managed.json`），切 `SHELL=/bin/bash` 执行 `--resume --expected-run-id <id>` → 不报 `resume_target_drift`、续接清完残留软链与 rc 块并合并保留原 `affectedPaths`；
     - 情形 C：情形 B 中断后运行 `init --apply` 重装新版本 B（新二进制 + 新 `installGenId`），再执行旧日志 `--resume --expected-run-id <A>` → 返回 `manual_required`（`target_reinstalled`）且**完整保留新版本 B 与新 PATH**；
     - 情形 D：Windows 稳定二进制锁定返 `manual_required` 同步保留二进制与 PATH；仅残余 `.old` 锁定返 `manual_required` 并删 `.agent-hud-managed.json`；损坏 rc 标记块返 `manual_required` 删日志；旧版无 PATH 字段 v1 日志 `--resume` 不推断删除未冻结 PATH。
  3. `TestUninstallPurgeCache_ActiveUpdateL2AndOrphanedUpdateFlock`（`uninstall_cleaner_test.go` + `uninstall_cli_test.go`）：① 真实活跃 Stage 1（持 `L2 SH → update.flock EX`）触发 `uninstall --purge-cache` 在 Phase B 域锁阶段立即返 `uninstall_in_progress`（退 `1`）并保留可恢复日志；② 孤立进程仅持 `update.flock EX` 无 `L2` 时 `purge.cache` Pass 1 fail-closed 返 `failed`；③ 空闲时清理 `sync-state/update.json` 与 `update-stage/.stage-*` 并保留 `update.flock`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestSweepOrphans_TwoTierLockOrder|TestUninstallPurgeBinary_GenerationGuard|TestUninstallPurgeCache_ActiveUpdate' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli`
  预期：失败——缺少 `PreservedPaths`/`BinaryRemoved`、`SnapshotManagedBinaryAndPath` 及四锁清扫逻辑。

- [ ] **步骤 3：最小实现**

  1. 扩展 `port.UninstallJournalStep`/`UninstallStepResult`/`UninstallFileCleaner` 与 `app/lifecycle_redact.go`。
  2. 更新 `paths/sweeper.go` 为严格两层无环四锁序及安全清扫。
  3. 更新 `paths/uninstall_cleaner.go` 与 `app/uninstall_service.go`（冻结代际、持久化 `BinaryRemoved`、防重装误删、`PreservedPaths` 透传、映射表与旧版日志保守兼容）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths && go test -race -count=1 -run 'TestUninstall|TestCLIUninstall' ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T03): enforce two-tier lock order in SweepOrphans and generation-safe uninstall PATH/cache purge"`

红转绿记录：[执行时填写]

---

### 任务 4：共享纯领域 `semver`、全局 `update` 配置块、`config apply` JSON Patch 分类与 Fail-Closed `EffectiveNetworkPolicy`

**交付与验证**：在 `internal/domain/semver` 实现纯 Go 零外部依赖 SemVer 2.0.0 严格解析与比较器并由 `daemon.CompareSemver` 复用；在配置领域、`schemas/config.schema.json`、`jsonc/store.go` 与 `cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind`）全链路支持顶层 `update.mode`（`"auto"|"notify"|"off"` 默认 `"auto"`）与 `update.checkIntervalHours`（`1..168` 默认 `24`，支持 `config apply` 原生 JSON 整数），在全部读写与递归前缀剥离路径禁止 `hostOverrides.<h>.update`，并强制工作区仅单调收紧（含全局默认基线 `24` 与全局 `behavior.offline = true`）且产出 `SecurityWarning`。覆盖 MODIFIED Requirement 4。

**文件**：
- 创建：`internal/domain/semver/semver.go`（`Version`、`Parse(raw string) (Version, bool)`、`Compare(a, b string) (int, bool)`、`IsStableTag(tag string) bool`）
- 创建：`internal/domain/semver/semver_test.go`
- 修改：`internal/adapter/inbound/daemon/shutdown.go`（`CompareSemver` 委托 `semver.Compare`）
- 修改：`internal/domain/config/profile.go`（新增 `UpdateSpec`、`DefaultUpdateMode = "auto"`、`DefaultUpdateCheckIntervalHours = 24`、`Profile.Update`、`UpdateModeValue()`、`UpdateCheckIntervalHoursValue()`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`/`overlayProfileFields`/`cloneProfile` 支持 `Update`；`MergeWorkspaceOverlay` 拦截工作区放宽 `update.mode`（含全局 `behavior.offline = true`）或缩短低于全局生效基线 `24`/显式值的 `update.checkIntervalHours` 并产出 `SecurityWarning`）
- 修改：`internal/domain/config/validate.go`（校验 `update.mode`、`update.checkIntervalHours` `1..168`、递归剥离 `hostOverrides.<h>` 前显式拒绝 `parts[2] == "update"`、`isKnownPath` 与 `validatePartsAndCoerce` 覆盖 `update.*`）
- 修改：`internal/domain/config/diff.go`（`diffProfileAt`、`isEmptyProfile` 覆盖 `Update`）
- 修改：`internal/domain/config/network_policy.go`（`EffectiveNetworkPolicy` 新增 `UpdateCheck bool`、`UpdateAutoApply bool`、`UpdateMode string`，遵守 `loadErr != nil` / `Offline`（含 `hostOverrides.<h>.behavior.offline`）Fail-Closed 与单调收紧）
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`update.checkIntervalHours` 纳入 JSONC AST 严格整数校验表）
- 修改：`internal/adapter/inbound/cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 注册 `update.mode` (`kindString`) 与 `update.checkIntervalHours` (`kindInt`)，并在 `parts[0] == "hostOverrides"` 分支显式拒绝 `parts[2] == "update"`）
- 修改：`schemas/config.schema.json`（顶层增加 `update` 引用 `#/$defs/updateSpec`，`hostOverrideProfile` 不含 `update`）
- 测试：`internal/domain/config/update_config_test.go`、`internal/adapter/outbound/storage/jsonc/store_test.go`、`internal/adapter/inbound/cli/config_lifecycle_cli_test.go`

**接口**：
- 消费：既有 `config` 包、`jsonc.Store`、`cli/config_lifecycle_cmd.go` 与 `schemas/config.schema.json`
- 产出：
  - `semver.Parse`/`semver.Compare`/`semver.IsStableTag`
  - `config.UpdateSpec{Mode string, CheckIntervalHours *int}`
  - `config.EffectiveNetworkPolicy.{UpdateCheck, UpdateAutoApply, UpdateMode}`

- [ ] **步骤 1：写失败测试**

  1. `TestSemverParseAndCompare200`（`semver_test.go`）：验证 `v2.0.2 < 2.0.3`、SemVer 2.0.0 数值预发布序（`2.0.3-rc.2 < 2.0.3-rc.10 < 2.0.3`）、剥离 `+build`、拒 `"dev"`/`""`/`"2.0"`、`IsStableTag("v2.0.3") == true` / `IsStableTag("v2.0.3-rc.1") == false`。
  2. `TestUpdateConfigWorkspaceTighteningAndPolicy`（`update_config_test.go`）：验证全局 `update.mode = "off"`（或 `behavior.offline = true`）且未设 `checkIntervalHours`（基线 `24`）时，工作区设 `update.mode = "auto"` 与 `update.checkIntervalHours = 1` 两者均被剥离并产 2 条 `SecurityWarning`、生效间隔仍为 `24`；验证 `hostOverrides.claude.behavior.offline = true` 使 `ResolveEffectiveNetworkPolicy(..., "claude", ...)` 强制 `UpdateCheck == false && UpdateAutoApply == false`；验证 `hostOverrides.claude.update` 在 `ValidateProfile`、`isKnownPath`、`validatePartsAndCoerce` 均被拒；验证 `loadErr != nil` 强制禁更。
  3. `TestCLIConfigApply_UpdateNativeIntAndHostOverrideReject`（`config_lifecycle_cli_test.go`）：经 `agent-hud config apply --patch` 传入原生 JSON 整数 `{"set":{"update.checkIntervalHours":48,"update.mode":"notify"}}` 验证成功写入且 `config inspect` 读回准确；传入浮点 `48.5`、字符串 `"48"`、超界 `0|169` 或 `{"set":{"hostOverrides.claude.update.mode":"off"}}` 均被拒绝。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 ./internal/domain/semver ./internal/domain/config -run 'TestSemver|TestUpdateConfig' && go test -race -count=1 -run 'TestCLIConfigApply_UpdateNativeInt' ./internal/adapter/inbound/cli`
  预期：失败——缺少 `semver` 包、`Profile.Update` 及 `classifyConfigFieldKind` `update` 映射。

- [ ] **步骤 3：最小实现**

  1. 创建 `internal/domain/semver/semver.go` 并让 `daemon/shutdown.go` 复用 `semver.Compare`。
  2. 同步更新 `profile.go`、`merge.go`、`validate.go`、`diff.go`、`network_policy.go`、`jsonc/store.go`、`cli/config_lifecycle_cmd.go` 与 `schemas/config.schema.json`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/domain/semver ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/daemon && go test -race -count=1 -run 'TestCLIConfig' ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T04): add domain semver, global update config, JSON patch kind support, and fail-closed policy"`

红转绿记录：[执行时填写]

---

### 任务 5：官方锚定 `ReleaseFetcher`、`ArchiveVerifier`、`PostApplyRunner` 与 `update.flock` 状态存储

**交付与验证**：定义自更新全部独立出站/入站端口与 DTO（**不含**将在 T06 随实现同提交扩展的 `BinaryInstaller` 方法，确保 T05 零破编译），提前落盘纯 DTO 脱敏 `RedactUpdateCheck`/`RedactUpdateReport`；实现官方 5 主机 HTTPS 白名单 `HTTPFetcher`（含敏感头剥离、非 2xx/userinfo/非默认端口/重复冲突摘要/超 `N+1` 哨兵拒收与逐源 SHA-256 镜像回退）、纯 stdlib `ArchiveVerifier`（含真实发布含 `LICENSE`/`README.md` 归档、拒硬软链/设备/重复目标/`>128` 条目/`>64 MiB+1`、前置失败零调用 `--version`）、执行前核验目标非符号链接与活摘要的 `PostApplyRunner`，以及 `L2 → sync-state/update.flock` 状态存储。覆盖 ADDED Requirement 2 安全下载与四重校验核心。

**文件**：
- 创建：`internal/adapter/outbound/update/fetcher.go`（`HTTPFetcher` 实现 `port.ReleaseFetcher`，含 `WithBaseURL`、`WithAllowedHosts`、`WithAllowHTTPForTest`、`WithHTTPClient` 选项）
- 创建：`internal/adapter/outbound/update/verifier.go`（`StdlibArchiveVerifier` 实现 `port.ArchiveVerifier`，含 `WithVersionProbeFn` 选项；`ExecPostApplyRunner` 实现 `port.PostApplyRunner`，拉起前验证目标非符号链接且活 SHA-256 匹配 `ExpectedSHA256`）
- 创建：`internal/adapter/outbound/update/state_store.go`（`StateStore` 实现 `port.UpdateStateStore`：`L2 LOCK_SH → <CacheDir>/sync-state/update.flock LOCK_EX`、原子 `0600` `update.json` 含 `PendingUpdateAttempt`、`<CacheDir>/update-stage/`）
- 修改：`internal/port/inbound.go`（新增 `UpdateCheck`、`PostApplyAction`、`UpdateReport`、`UpdateUseCase`、`DoctorReport.Update`）
- 修改：`internal/port/outbound.go`（新增 `PendingUpdateAttempt`、`UpdateState`、`ArchiveDownloadRequest`、`ArchiveVerifyRequest`、`PostApplyRunRequest`、`ReleaseFetcher`、`ArchiveVerifier`、`PostApplyRunner`、`UpdateStateStore`、`BackgroundUpdateRequest`、`BackgroundUpdateTrigger`、`ManagedAssetReconciler`；**暂不改动 `BinaryInstaller`**）
- 修改：`internal/app/lifecycle_redact.go`（新增 `RedactUpdateCheck`、`RedactUpdateReport`）
- 测试：`internal/adapter/outbound/update/fetcher_test.go`、`internal/adapter/outbound/update/verifier_test.go`、`internal/adapter/outbound/update/state_store_test.go`

**接口**：
- 消费：T04 `semver.IsStableTag`、既有 `paths.TryAcquireSharedLock`/`TryAcquireFileLock`/`LifecycleCacheLockPath`
- 产出：
  - `update.NewHTTPFetcher(version string, opts ...FetcherOption) *HTTPFetcher`
  - `update.NewArchiveVerifier(opts ...VerifierOption) *StdlibArchiveVerifier`
  - `update.NewPostApplyRunner() *ExecPostApplyRunner`
  - `update.NewStateStore(cacheDir string) *StateStore`
  - `app.RedactUpdateCheck`、`app.RedactUpdateReport`

- [ ] **步骤 1：写失败测试**

  1. `TestHTTPFetcher_StrictAllowlistChecksumsConflictAndMirrorFallback`（`fetcher_test.go`）：① `releases/latest` 302 到 `v2.0.3` 成功、到 `v2.0.3-rc.1` / 非 `github.com` / 带 userinfo 拒收；② `checksums.txt` 重定向到 `release-assets.githubusercontent.com` 放行且剥离 `Authorization`/`Cookie` 头、重定向到非白名单/`http://`、超 `1 MiB + 1` 哨兵字节或含重复冲突摘要均 fail-closed 拒收；③ `DownloadArchive` 首个镜像返回 HTTP 200 篡改字节时删暂存并自动切次选源通过，覆盖 `AGENT_HUD_MIRRORS=""` 禁用默认镜像与模板替换。
  2. `TestArchiveVerifierAndPostApplyRunner_SecurityGates`（`verifier_test.go`）：① 用含 `LICENSE`、`README.md` 与 `agent-hud[.exe]` 的真实结构 `.tar.gz`/`.zip` 验证提取与 `--version` 成功；② 分别构造含硬链接（`TypeLink`）、符号链接、`../` 路径穿越、重复目标条目、`>128` 条目、超 `64 MiB + 1`、二次 SHA 失配的恶意归档，断言全部 fail-closed、清理残留且 `--version` 探测函数调用次数严格为 `0`；③ 验证 `ExecPostApplyRunner` 在目标为符号链接或活 SHA-256 与 `ExpectedSHA256` 失配时拒绝启动子进程。
  3. `TestUpdateStateStore_FlockSingleflightPendingAttemptAndUninstallExclusion`（`state_store_test.go`）：验证 `L2 LOCK_EX` 占用时 `TryLock` 返回 `port.ErrUninstallInProgress`；正常时 `update.flock` 单飞互斥，原子读写 `0600` `update.json` 完整保留 `PendingUpdateAttempt`/`LastAttemptUnix`/`LastCheckUnix`/`FailureCount`/`LatestVersion`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 ./internal/adapter/outbound/update/...`
  预期：失败——`internal/adapter/outbound/update` 包与新增端口尚未存在。

- [ ] **步骤 3：最小实现**

  1. 在 `internal/port/inbound.go`、`internal/port/outbound.go` 与 `internal/app/lifecycle_redact.go` 定义全部自更新独立端口、DTO 与脱敏函数（不修改 `BinaryInstaller`）。
  2. 实现 `internal/adapter/outbound/update/{fetcher,verifier,state_store}.go`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/update/... && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T05): add GitHub-anchored ReleaseFetcher, ArchiveVerifier, PostApplyRunner, and update StateStore"`

红转绿记录：[执行时填写]

---

### 任务 6：两层无环 5 锁 `CommitStagedBinary`、代际绑定 `UpdateService` 与 `agent-hud update` CLI

**交付与验证**：在同一提交中扩展 `port.BinaryInstaller`（`CheckUpdateEligibility` + `CommitStagedBinary`）与 `BinaryManager` 实现（复用 T02 持久化事务与 Windows rename-aside，严格按 `L1a → L1b → L2 → update.flock → bin/agent-hud.lock` 加锁提交）；在 `JSONSettingsStore` 实现代际防降级 `EnsureManagedPiPackageIfOwned`；实现 `app.UpdateService`（规则 0–6、统一冷却公式 `IsUpdateInCooldown`、Stage 1 即刻写 60s 在途租约 + `pendingAttempt`、Stage 2 `attemptId` 复核、Stage 3 代际绑定 `--post-apply --expected-version ... --expected-sha256 ... --json`）与 `agent-hud update` CLI（含 `--host` 与完整参数互斥退 `2`）。覆盖 ADDED Requirement 2 全部 4 个 Scenario 与 ADDED Requirement 3 全部 3 个 Scenario。

**文件**：
- 创建：`internal/app/update_service.go`（`UpdateService`、`IsUpdateInCooldown`、规则 0–6、Stage 1→2→3、`runPostApply`）
- 创建：`internal/adapter/inbound/cli/update_cmd.go`（`agent-hud update` flag 解析含 `--host`/`--expected-version`/`--expected-sha256`、退出码 `2` 互斥矩阵、文本与 `--json` 输出）
- 修改：`internal/port/outbound.go`（新增 `BinaryCommitRequest`/`BinaryCommitResult`，扩展 `BinaryInstaller` 新增 `CheckUpdateEligibility` 与 `CommitStagedBinary`）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（实现 `CheckUpdateEligibility` 与 `CommitStagedBinary`）
- 修改：`internal/adapter/outbound/storage/settings/pi_extract.go`（为 `JSONSettingsStore` 实现 `EnsureManagedPiPackageIfOwned(expectedVersion string) (port.PostApplyAction, error)`，校验现有 `.manifest.json` 绝不降级）
- 修改：`internal/adapter/inbound/cli/root.go`（`Deps.Update`、`NewDefaultRunner` 装配 `HTTPFetcher`/`ArchiveVerifier`/`PostApplyRunner`/`StateStore`/`UpdateService`、`case "update":` 路由与用法行）
- 测试：`internal/adapter/outbound/storage/paths/binary_commit_test.go`、`internal/app/update_service_test.go`、`internal/adapter/inbound/cli/update_cli_test.go`

**接口**：
- 消费：T01 `port.PathConfigurator.RepairManagedSymlinkIfOwned`、T02 `ReplaceBinaryWithTx`/`RecoverInterruptedPublishTx`/`CleanupStaleOldBinaries`、T04 `semver`/`config.EffectiveNetworkPolicy`、T05 `port.{ReleaseFetcher,ArchiveVerifier,PostApplyRunner,UpdateStateStore}`、既有 `DaemonController.ShutdownIfOutdated` 与 `UninstallHostStore.EnsureManagedSkillOnly`
- 产出：
  - `app.IsUpdateInCooldown(state port.UpdateState, nowUnix int64, intervalHours int) (inCooldown bool, reason string)`
  - `app.NewUpdateService(...) *UpdateService`
  - `port.BinaryInstaller.{CheckUpdateEligibility, CommitStagedBinary}`、`JSONSettingsStore.EnsureManagedPiPackageIfOwned`
  - `agent-hud update` CLI 子命令

- [ ] **步骤 1：写失败测试**

  1. `TestBinaryManager_CommitStagedBinaryTwoTierLocksAttemptAndTxRecovery`（`binary_commit_test.go`）：验证 `CheckUpdateEligibility` 拒绝非绝对 `DataDir`/源码仓/符号链接槽位/无归属二进制；验证 `CommitStagedBinary` 严格按 `L1a → L1b → AcquireUpdateLock(L2→update.flock) → bin/agent-hud.lock` 加锁、遇 `L1a LOCK_EX` 返 `ErrUninstallInProgress` 零改 `bin/`、锁内 `VerifyAttempt` 失配返 `skipped`、`diskVer >= targetVer` 返 `up_to_date`、跨目录复制 `.agent-hud.upd.*` 重验 SHA-256、Windows rename-aside + 持久化 tx 恢复与回滚、`OnCommitted` 失败不回滚已替换二进制。
  2. `TestUpdateService_DecisionTableHostOfflinePendingAttemptAndSupersededPostApply`（`update_service_test.go`）：逐条覆盖规则 0–6 与全部 Scenario：
     - 官方 `checksums.txt` 拦截篡改镜像回退成功；全失败/非白名单写 `[300, 900, 3600, 14400]`s 退避且零残留；
     - `mode="notify"` 前台直更、`mode="off"` 前台默认 `skipped (disabled)` 退 `0` 而 `--force` 升级退 `0`；冷却期 `--background` 退 `0`、前台 `--check` 越冷却且失败不污染 `failureCount`；`notify` 后台失败写退避；`hostOverrides.claude.behavior.offline = true` 下 `--background --host claude` 零网络返 `skipped (offline)` 退 `0`；`dev` 前台 `--check` 返 `ok=true, action="skipped", reason="dev_build", latestVersion="2.0.3"` 退 `0`；
     - Stage 1 即刻写 60s 在途租约与 `pendingAttempt`（更新 B 见活跃 `pendingAttempt` 返 `already_running` 零重复下载）；`dev`/源码仓/非受管后台写 `LastAttemptUnix+NextAllowedUnix`（保 `LastCheckUnix==0`）防风暴；
     - 规则 0：`--post-apply` 离线零网络执行 5 步保守联动（更新受管 Claude Skill 与 Pi 包、保留用户改动 Agy Skill、未登记零新建软链/rc、旧 `2.0.2` Daemon 停机而 `2.1.0` 不停机）；当稳定槽位已升至 `2.0.4` 时 `2.0.3` 延迟到达的 `--post-apply` 返 `skipped (superseded)` 零回写资产。
  3. `TestCLIUpdate_MutualExclusionAndE2ESilentUpdate`（`update_cli_test.go`）：测试全量互斥参数（`--background --force`、`--post-apply --check`、单独 `--expected-sha256`、非法 `--host`）退 `2` 输出单行 JSON 错误信封且 stderr 为空；并构造本地 `httptest.Server` + 真实可执行替身脚本跑通 Stage 1 → Stage 2 → Stage 3 端到端更新。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestBinaryManager_CommitStagedBinary|TestUpdateService_|TestCLIUpdate_' ./internal/adapter/outbound/storage/paths ./internal/app ./internal/adapter/inbound/cli`
  预期：失败——缺少 `CommitStagedBinary`/`UpdateService`/`update` 命令。

- [ ] **步骤 3：最小实现**

  1. 在 `internal/port/outbound.go` 扩展 `BinaryInstaller` 并在 `paths/binary.go` 同步实现 `CheckUpdateEligibility` 与 `CommitStagedBinary`。
  2. 在 `settings/pi_extract.go` 实现 `EnsureManagedPiPackageIfOwned`。
  3. 实现 `internal/app/update_service.go`、`internal/adapter/inbound/cli/update_cmd.go` 并在 `cli/root.go` 完成装配注册。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestBinaryManager_CommitStagedBinary|TestUpdateService_|TestCLIUpdate_' ./internal/adapter/outbound/storage/paths ./internal/app ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T06): implement 5-lock CommitStagedBinary, generation-guarded UpdateService, and update CLI"`

红转绿记录：[执行时填写]

---

### 任务 7：热路径可信可执行文件非阻塞更新触发（60s 防抖 + `--host`）、`notify` 低优先级 `Notice` 与 5 语词典

**交付与验证**：实现 `BackgroundUpdateTrigger` 固定绑定**当前可信运行二进制**（`os.Executable()` 绝对非空路径，拒相对路径与裸文件名，彻底消除 P0-01 安全边界倒置）脱离拉起 `update --background --host <h>`；在 `RenderService` 热路径零锁零网络读取 `update.json`（长驻进程带 mtime+size 缓存及按缓存域 60s 内存启动防抖防风暴），到期且非离线非 `dev` 时非阻塞触发（MCP 经 220ms Winning Gate 延迟提交，IPC 非默认 `ConfigPath`/`ReadOnly`/降级零触发）；`auto` 模式 HUD 彻底零 `Notice`，仅 `notify` 模式且无高优配置告警时展示 5 语本地化低优先级单行提示。覆盖 MODIFIED Requirement 5。

**文件**：
- 创建：`internal/adapter/outbound/sync/update_bg_trigger.go`（复用 `proc_unix.go`/`proc_windows.go` 的 `configureDetachedProc`/`reapDetachedAsync`，实现 `port.BackgroundUpdateTrigger`；仅接受有效绝对路径的可信当前二进制，传递 `--host <h>`、`--cwd=`/`--cwd` 与显式 `--config`）
- 修改：`internal/app/render_service.go`（接入可选 `SetUpdateSupport(version string, store port.UpdateStateStore, trigger port.BackgroundUpdateTrigger)` 避免破坏既有测试构造点；IPC 非默认 `ConfigPath` 同步置 `UpdateCheck=false; UpdateAutoApply=false`；长驻 60s 内存启动防抖；Step 10 触发门控含 MCP `deferredCommits`；Step 12 仅 `mode=="notify" && !Offline && ir.Notice=="" && semver.Compare(current, latest)<0` 挂载 `hud.update_available_notice`）
- 修改：`internal/adapter/inbound/cli/root.go`（`buildRenderPipeline` 解析当前可信 `os.Executable()` 并注入 `RenderService.SetUpdateSupport`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（5 语同步新增 `hud.update_available_notice` 及 `doctor`/`path`/`update` 词条）
- 测试：`internal/adapter/outbound/sync/update_bg_trigger_test.go`、`internal/app/render_update_test.go`

**接口**：
- 消费：T04 `semver.Compare`/`config.EffectiveNetworkPolicy`、T05 `port.UpdateStateStore`/`port.BackgroundUpdateTrigger`、T06 `app.IsUpdateInCooldown`
- 产出：
  - `sync.NewBackgroundUpdateTrigger(trustedExePath string, env map[string]string) *BackgroundUpdateTrigger`
  - `RenderService.SetUpdateSupport(...)` 与热路径防抖触发 / `notify` 低优先级 Notice

- [ ] **步骤 1：写失败测试**

  1. `TestBackgroundUpdateTrigger_TrustedExeOnlyHostAndNoWorkspace`（`update_bg_trigger_test.go`）：验证空路径、相对路径或裸名 `"agent-hud"` 直接拒绝启动（零进程拉起）；合法绝对路径脱离拉起并捕获精确 argv：`update --background --host claude --cwd=`（`NoWorkspace=true`）、保留含尾随空格 CWD、仅 `IsCLIExplicitConfig==true` 时传 `--config`。
  2. `TestRenderService_TrustedTriggerDebounceAutoSilenceAndNotifyPrecedence`（`render_update_test.go`）：
     - 高频连续调用 20 次 `Render`（`update.json` 尚未写回）→ 长驻 60s 内存防抖保证 `TriggerUpdate` 仅触发 `1` 次（且携带触发 `HostID`），零风暴；
     - `update.json` 含 `latestVersion="2.0.3"`、当前 `"2.0.2"`：① `mode="auto"` → 输出无任何 Notice 行；② `mode="notify"` 正常配置 → `LayoutIR.Notice` 含本地化 `v2.0.3` 与 `agent-hud update` 且 `HudHasNotice == true`；③ `mode="notify"` 且存在 `ErrConfigRecoveredFromUndo` → 保留配置恢复告警不被更新提示覆盖；
     - MCP `PrepareRender` 丢弃未 `Commit` 时零触发、`Commit` 后才触发；`ReadOnly=true`、离线、`hostOverrides.<h>.behavior.offline=true`、`dev` 构建、IPC 非默认 `ConfigPath` 或命中 `LastAttemptUnix+NextAllowedUnix` 冷却均零触发。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestBackgroundUpdateTrigger|TestRenderService_TrustedTriggerDebounce' ./internal/adapter/outbound/sync ./internal/app`
  预期：失败——缺少 `BackgroundUpdateTrigger` 与 `RenderService.SetUpdateSupport`。

- [ ] **步骤 3：最小实现**

  1. 创建 `internal/adapter/outbound/sync/update_bg_trigger.go`。
  2. 更新 `internal/app/render_service.go` 与 `internal/adapter/inbound/cli/root.go`（`buildRenderPipeline` 经 `os.Executable()` 绑定当前可信二进制，非绝对或 `.test` 跳过触发）。
  3. 同步更新 5 个 `internal/adapter/outbound/i18n/locales/*.json` 文件并验证全语种键对齐测试全绿。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/sync ./internal/adapter/outbound/i18n && go test -race -count=1 -run 'TestRenderService_TrustedTriggerDebounce' ./internal/app && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T07): add trusted-exe debounced update trigger, notify-only HUD notice, and 5-locale strings"`

红转绿记录：[执行时填写]

---

### 任务 8：`agent-hud doctor [--fix]` 只读 PATH/更新诊断、中断发布自愈与 `path.symlink` 保守自愈

**交付与验证**：沿用 `DoctorService.SetBinaryInspector` 风格新增可选注入（零破坏既有测试构造点），在 `DoctorService.Diagnose` 零网络零写盘输出精确受管 PATH 状态与 `<CacheDir>/sync-state/update.json` 缓存摘要（`DoctorReport.Update`）；在 `RepairService.Repair` 新增独立 `id = "path.symlink"` 修复动作（经 `PathConfigurator.RepairManagedSymlinkIfOwned` 仅修复已登记缺失/断链软链，绝不改 rc/注册表），并接入 T03 两层无环 `SweepOrphans`（含 `.agent-hud-publish-tx.json` 中断恢复与安全清扫）。覆盖 MODIFIED Requirement 6。

**文件**：
- 修改：`internal/app/doctor_service.go`（新增 `SetUpdateStateStore(port.UpdateStateStore)`，构建脱敏只读 `DoctorReport.Update`）
- 修改：`internal/app/repair_service.go`（新增 `SetPathConfigurator(port.PathConfigurator)`，新增独立 `RepairAction{ID: "path.symlink"}` 与 `verifyPostConditions` 校验）
- 修改：`internal/app/lifecycle_redact.go`（`RedactDoctorReport` 调用 `RedactUpdateCheck`）
- 修改：`internal/adapter/inbound/cli/root.go`（装配 `DoctorService`/`RepairService` 新可选依赖，补齐 `doctor` 文本模式的 PATH 软链/配置与更新缓存摘要输出）
- 测试：`internal/adapter/inbound/cli/doctor_binary_cli_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`（注入内存 `winEnvPathStore`）

**接口**：
- 消费：T01 `port.PathConfigurator.{InspectPath,RepairManagedSymlinkIfOwned}`、T03 两层无环 `SweepOrphans`、T05 `port.UpdateStateStore.LoadState`/`port.UpdateCheck`/`app.RedactUpdateCheck`、T06 完整更新状态落盘契约
- 产出：`DoctorReport.Update` 只读诊断与 `RepairAction` `id="path.symlink"` 契约

- [ ] **步骤 1：写失败测试**

  1. `TestCLIDoctor_ZeroNetworkUpdateSummaryAndManagedPathStatus`（`doctor_binary_cli_test.go`）：预置 `<CacheDir>/sync-state/update.json` 与被删除的已登记软链，执行 `agent-hud doctor --json` → 断言零网络零写盘、输出 `binary.managedSymlinkStatus == "missing"`、`update.latestVersion == "2.0.3"`、`update.updateAvailable == true`、无锁文件或目录创建。
  2. `TestCLIDoctorFix_RepairsRegisteredBrokenSymlinkRecoversTxAndSkipsUnregisteredOrForeign`（`doctor_fix_cli_test.go`）：① 已登记 `.agent-hud-path-managed.json` 且软链缺失时 `doctor --fix --json` 产出 `id == "path.symlink", status == "fixed"` 且 `postReport.binary.managedSymlinkStatus == "ok"`，零改动 `~/.zshrc`；② 未登记、`AGENT_HUD_NO_MODIFY_PATH=1` 或第三方常规文件占坑时返 `status == "skipped"` 保留第三方文件；③ `orphans.sweep` 恢复未闭合 `.agent-hud-publish-tx.json` 并清扫过期 `.stage-*` 与未锁定 `.agent-hud.old.*.exe`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestCLIDoctor_ZeroNetworkUpdateSummary|TestCLIDoctorFix_RepairsRegisteredBrokenSymlink' ./internal/adapter/inbound/cli`
  预期：失败——`DoctorReport.Update` 为空且 `RepairReport.Actions` 无 `path.symlink`。

- [ ] **步骤 3：最小实现**

  1. 更新 `internal/app/doctor_service.go`、`internal/app/repair_service.go` 与 `internal/app/lifecycle_redact.go`。
  2. 在 `internal/adapter/inbound/cli/root.go` 完成可选依赖注入与文本输出更新。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestCLIDoctor|TestDoctor|TestRepair' ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go vet ./... && go test -count=1 . ./internal`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T08): add read-only PATH/update doctor diagnostics and path.symlink conservative repair"`

红转绿记录：[执行时填写]

---

### 任务 9：发布同步校验（`verify_manifest_sync`）、`SKILL.md`、`SECURITY.md`、5 语 `README*.md` 与三平台安全构建门禁

**交付与验证**：补齐 `scripts/bump-version.py` 的 `verify_manifest_sync()` 对 `cli/root.go` 与 `mcp/server.go` 版本号一致性校验；同步更新 `skills/agent-hud/SKILL.md`、`SECURITY.md`（含本地归属威胁边界、官方 5 主机 HTTPS 白名单、四重门禁与三态 PATH 红线）与 5 语 `README*.md`；通过整包架构门禁（`go test -count=1 . ./internal` 覆盖 `TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets` 与 `TestASTArchitectureBoundaries`）、插件清单校验与独立临时目录三平台 `CGO_ENABLED=0` 静态交叉构建（绝不操作仓库根文件）。覆盖成功标准 4。

**文件**：
- 修改：`scripts/bump-version.py`（`verify_manifest_sync()` 补齐 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go` 版本一致性校验）
- 修改：`scripts/release_scripts_test.py`（新增 `test_verify_manifest_sync_catches_go_version_drift`）
- 修改：`skills/agent-hud/SKILL.md`（新增 `agent-hud update` 与 `agent-hud path` 指引，严格遵守 `pi_embed_arch_test.go` 违禁词规则）
- 修改：`SECURITY.md`（补充官方 5 主机 HTTPS 白名单 `checksums.txt` 信任锚点、镜像四重校验、可信后台执行身份、持久化发布事务、三态 PATH 保护与本地归属边界声明）
- 修改：`README.md`、`README.zh-CN.md`、`README.zh-TW.md`、`README.ja.md`、`README.ko.md`（更新 Linux/macOS/Windows 安装指引含 `scripts/install.ps1`、自动 PATH 接入与 `--no-modify-path`、`agent-hud path`、`agent-hud update` 与 `update.mode`/`update.checkIntervalHours`）
- 测试：`scripts/release_scripts_test.py`、`pi_embed_arch_test.go`、`internal/arch_test.go`、`internal/adapter/inbound/cli/codex_manifest_test.go`

**接口**：
- 消费：T01–T08 全部 CLI 契约、脚本入口与安全红线
- 产出：全仓版本同步守卫、5 语文档/安全说明/内嵌 Skill 及三平台 `CGO_ENABLED=0` 交叉构建绿灯

- [ ] **步骤 1：写失败测试**

  在 `scripts/release_scripts_test.py` 新增 `test_verify_manifest_sync_catches_go_version_drift`：在临时克隆仓中分别将 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go` 的默认版本改为 `"0.0.1"`，运行 `bump-version.py --verify-sync` → 断言返回非零并指明漂移文件。

- [ ] **步骤 2：确认有效红**

  运行：`python3 -m unittest scripts.release_scripts_test -k test_verify_manifest_sync_catches_go_version_drift`
  预期：断言失败——当前 `verify_manifest_sync()` 未校验 `cli/root.go` 与 `mcp/server.go`，返回退出码 `0`。

- [ ] **步骤 3：最小实现**

  1. 更新 `scripts/bump-version.py` `verify_manifest_sync()` 纳入 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go`。
  2. 同步更新 `skills/agent-hud/SKILL.md`、`SECURITY.md` 与 5 语 `README*.md`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`python3 scripts/release_scripts_test.py && go test -count=1 . ./internal && go test -count=1 -run 'TestCodex' ./internal/adapter/inbound/cli && TMP_BUILD="$(mktemp -d)" && trap 'rm -rf "$TMP_BUILD"' EXIT && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o "$TMP_BUILD/agent-hud-darwin-arm64" ./cmd/agent-hud && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o "$TMP_BUILD/agent-hud-linux-amd64" ./cmd/agent-hud && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o "$TMP_BUILD/agent-hud-windows-amd64.exe" ./cmd/agent-hud && CGO_ENABLED=0 go vet ./...`
  预期：全部通过，仓库工作区零新增编译产物。

- [ ] **步骤 5：提交**

  `git commit -m "docs(T09): sync release verify_manifest_sync, SKILL.md, SECURITY.md, and 5-locale READMEs"`

红转绿记录：[执行时填写]

## 执行记录
