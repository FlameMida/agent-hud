# 跨平台安装路径接入与静默自动更新（cross-platform-install-path-and-silent-update）实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：保留 `<DataDir>/bin/agent-hud[.exe]` 作为权威二进制与锁目录，交付跨 Linux/macOS/Windows 的单源 Go 受管 `PATH` 接入与可逆清理，以及热路径零同步网络、官方 `checksums.txt` 锚定校验、五锁无环原子提交（含 Windows rename-aside）与新二进制保守后置联动的静默自动更新子系统。

**Spec**：`.spec-dev/2026-12-25-03-cross-platform-install-path-and-silent-update/spec/cross-platform-install-path-and-silent-update-design.md`（配套 `.spec-dev/adr/0013-cross-platform-managed-path-and-silent-self-update.md`）

**非目标与全局约束**：
- **非目标**：不引入 Homebrew/Winget/Scoop/npm publish、不引入 GPG/cosign/Ed25519 发布签名、不修改系统级目录（`/usr/local/bin`、`/etc/profile`、`HKLM`）或要求提权、不引入常驻更新守护进程、不自动杀 Codex MCP 子进程、不支持自动降级或跟踪 pre-release。
- **硬约束**：
  - Go `1.27.5`，`CGO_ENABLED=0` 静态单二进制，**零新增第三方 Go 依赖**（复用 stdlib 与已有 `golang.org/x/sys`）。
  - 严守 `internal/arch_test.go`：`internal/` 非测试代码禁止 `func init()`，`domain` 零 IO/OS/网络依赖，`port` 与 `app` 严禁导入 `adapter` 或 `charm.land/*`。
  - 严守 `render`/`hook` 热路径零同步网络与恒返回退出码 `0`；MCP 保持 220ms 硬截止 Winning Gate 与 450ms 退出预算；`doctor` 保持零网络零写盘。
  - 严守四/五锁无环序 `L1a (<DataDir>/lifecycle-data.flock) → L1b (<DataDir>/bin/lifecycle-binary.flock) → L2 (<CacheDir>/lifecycle-cache.flock) → [sync-state/update.flock / bin/agent-hud.lock] → L3 (<ConfigDir>/lifecycle-config.flock)`，`*.flock` 永久不 unlink；所有状态与元数据文件 `0600`、目录 `0700`（`~/.local/bin` 新建 `0755`）。
  - 不改动 `.agent-hud-managed.json`（Schema v1）与 `scripts/ensure-binary.{sh,ps1}` 纯 stdout 原语契约；新增/扩展 JSON 报告均经递归脱敏投影、空切片序列化为 `[]`、诊断布尔无 `omitempty`、参数错退 `2` 时 `--json` 仅向 stdout 输出单行 JSON 错误信封且 stderr 为空。
  - `checksums.txt` 严格限 5 个官方 HTTPS 主机（`github.com`、`objects.githubusercontent.com`、`release-assets.githubusercontent.com`、`github-releases.githubusercontent.com`、`raw.githubusercontent.com`，最多 5 跳、上限 `1 MiB + 1`）；归档下载每跳强 HTTPS（最多 5 跳、超时 45s、上限 `64 MiB + 1`）；退避阶梯 `[300, 900, 3600, 14400]` 秒；Stage 3 `--post-apply` 有界 10s；`.stage-*` 孤儿阈值 600s；`.old` 孤儿阈值 60s。

**架构与关键取舍**：
- 所有跨平台 PATH 接入与撤销收敛至唯一 Go `PathManager`（`internal/adapter/outbound/storage/paths/path_*.go`，实现 `port.PathConfigurator`），独立持久化 `.agent-hud-path-managed.json`，通过 `agent-hud path` 被安装脚本与生命周期命令复用，卸载期通过 `UninstallPathForUninstall(DataLease, FrozenTargets)` 杜绝四锁自冲突（详见 Spec「方案设计 1 & 3」）。
- 自更新按「Stage 1（`L2 → update.flock` 远端锚定与三重校验暂存）→ Stage 2（`BinaryManager.CommitStagedBinary` 五锁无环同目录复制重验与 Windows rename-aside 提交）→ Stage 3（解锁后新二进制 `--post-apply --json` 保守联动）」解耦慢下载与二进制写锁，避免阻塞卸载与违反锁序（详见 Spec「方案设计 2」）。
- 首个任务（T01）直接打通 `agent-hud path status/install/uninstall` 真实跨平台闭环；后续任务沿「生命周期入口 & 脚本 → 卸载 & 四锁清扫」与「SemVer & 配置 → 下载校验存储 → 五锁自更新 CLI → 热路径 & Notice → Doctor 自愈 → 文档与构建门禁」两条清晰链路汇聚。

**界面定稿**：无（本特性聚焦 CLI、跨平台 PATH 接入与后台自更新，不新增或重设计 TUI 页面；仅在既有 `setup` 保存钩子接入二进制/PATH 调用并在 `LayoutIR.Notice` 既有单行槽位挂载 `notify` 文案）。

**测试命令**：
- **单个测试**：`go test -race -count=1 -run '<TestRegex>' <pkg>`（如 `go test -race -count=1 -run 'TestPathManager' ./internal/adapter/outbound/storage/paths`）
- **快检**：`CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
- **受影响范围**：本计划新增或修改的全部 `_test.go` 包，加上直接引用被改公开接口的包测试（`./internal/domain/...`、`./internal/adapter/outbound/storage/paths/...`、`./internal/adapter/outbound/storage/settings/...`、`./internal/adapter/outbound/storage/jsonc/...`、`./internal/adapter/outbound/update/...`、`./internal/adapter/outbound/sync/...`、`./internal/adapter/inbound/daemon/...`、`./internal/adapter/inbound/tui/...`、`./internal/adapter/inbound/cli/...`、`./internal/app/...`、`./scripts/...`、`./` 根包架构测试及 `node --test adapters/pi/__tests__/*.test.ts`）
- **全量**：`go test -race -shuffle=on -count=1 ./... && python3 scripts/release_scripts_test.py && node --test adapters/pi/__tests__/*.test.ts && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/agent-hud && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/agent-hud && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/agent-hud`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 跨平台 `PathManager`、`AGENT_HUD_DATA_DIR` 对齐与 `agent-hud path` 首条端到端闭环 | — | 既有 `paths.DataDir`/`BinaryManager`/`AcquireFileLock`/`TryAcquireSharedLock`、`cli.Runner` | `paths.DataDir`（含 `AGENT_HUD_DATA_DIR`）、`port.PathConfigurator`、`port.PathConfigReport`、`port.PathUseCase`、`port.BinaryStatus` 扩展字段、`app.PathService`、`agent-hud path <status\|install\|uninstall>` |
| T02 Windows rename-aside 替换原语、生命周期入口（`init`/`setup`/`config --wizard`）与对称安装脚本（`install.sh`/`install.ps1`） | T01 | `port.PathConfigurator`、`port.PathConfigReport`、`agent-hud path install` | `paths.BinaryManager` Windows rename-aside 替换与 `CleanupStaleOldBinaries(env)`、`InitApplyRequest.NoModifyPath`、`tui.Deps.{Version,Binary,Path}`、`scripts/install.sh`（支持 `--no-modify-path`）、`scripts/install.ps1` |
| T03 四锁无环 `SweepOrphans` 与 `uninstall --plan/--apply` 冻结 PATH/更新缓存可逆清理 | T01, T02 | `port.PathConfigurator.UninstallPathForUninstall`、`.agent-hud-path-managed.json`、`.agent-hud.old.*.exe` 与 `.stage-*` 白名单约定 | `port.UninstallJournalTargets` PATH/暂存冻结字段、四锁无环 `paths.SweepOrphans`、`UninstallCleaner` `purge.binary` 三分支与映射表、`purge.cache` `update.flock`/`update-stage` 清理 |
| T04 共享纯领域 `semver` 与全局 `update` 配置块 / Fail-Closed `EffectiveNetworkPolicy` | — | 既有 `config.Profile`/`MergeWorkspaceOverlay`/`ValidateProfile`/`DiffProfile`/`ResolveEffectiveNetworkPolicy`、`daemon.CompareSemver` | `semver.Parse`/`semver.Compare`、`config.UpdateSpec`、`config.EffectiveNetworkPolicy.{UpdateCheck,UpdateAutoApply,UpdateMode}`、`schemas/config.schema.json` `update` 节 |
| T05 官方锚定 `ReleaseFetcher`、归档安全解压验证与 `update.flock` 状态存储 | T04 | `semver.Parse`、`paths.TryAcquireSharedLock`/`TryAcquireFileLock` | `port.UpdateState`/`UpdateCheck`/`PostApplyAction`/`UpdateReport`、`port.ReleaseFetcher`/`UpdateStateStore`/`BackgroundUpdateTrigger`/`ManagedAssetReconciler`/`UpdateUseCase`、`update.HTTPFetcher`/`ExtractAndVerify`/`StateStore` |
| T06 五锁无环 `CommitStagedBinary`、三阶段 `UpdateService` 与 `agent-hud update` CLI | T01, T02, T04, T05 | `port.PathConfigurator.RepairManagedSymlinkIfOwned`、`paths` rename-aside 辅助、`config.EffectiveNetworkPolicy`、`port.ReleaseFetcher`/`UpdateStateStore`、`daemon.ShutdownIfOutdated` | `port.BinaryInstaller.{CheckUpdateEligibility,CommitStagedBinary}`、`BinaryManager.{CheckUpdateEligibility,CommitStagedBinary}`、`JSONSettingsStore.EnsureManagedPiPackageIfOwned`、`app.UpdateService`（含 `IsUpdateInCooldown` 与 `--post-apply`）、`agent-hud update` CLI |
| T07 热路径非阻塞后台更新触发、`notify` 低优先级 `Notice` 与 5 语词典 | T04, T05, T06 | `config.EffectiveNetworkPolicy`、`port.UpdateStateStore`、`app.IsUpdateInCooldown`、`agent-hud update --background` | `update.BackgroundTrigger`、`RenderService` Step 10 非阻塞更新触发与 Step 12 `notify` 低优 `Notice`、5 语 `locales/*.json` 更新/PATH 词条 |
| T08 `agent-hud doctor [--fix]` 只读 PATH/更新诊断与 `path.symlink` 保守自愈 | T01, T03, T05 | `port.PathConfigurator.{InspectPath,RepairManagedSymlinkIfOwned}`、四锁 `SweepOrphans`、`port.UpdateStateStore.LoadState`、`port.UpdateCheck` | `DoctorReport.Update` 只读摘要、`RepairService` `id="path.symlink"` 保守修复与 `verifyPostConditions`、`doctor` 文本/JSON 输出扩展 |
| T09 发布同步校验（`bump-version.py`）、`SKILL.md`、`SECURITY.md`、5 语 `README*.md` 与跨平台构建门禁 | T02, T06, T07, T08 | T01–T08 全部 CLI 契约与产物 | `scripts/bump-version.py --verify-sync`（覆盖 `cli/root.go` 与 `mcp/server.go`）、同步更新的 `SKILL.md` / `SECURITY.md` / 5 语 `README*.md`、三平台静态交叉构建验证 |

---

### 任务 1：跨平台 `PathManager`、`AGENT_HUD_DATA_DIR` 对齐与 `agent-hud path` 首条端到端闭环

**交付与验证**：打通首条端到端用户闭环 `agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`，覆盖 Linux/macOS `~/.local/bin/agent-hud` 受管软链 + 配对标记块 shell rc（`zsh`/`bash`/`fish conf.d`/`sh`）、Windows `HKCU\Environment\Path`（保 `REG_EXPAND_SZ` + `WM_SETTINGCHANGE` 广播）、三态保护、损坏标记与缺失稳定二进制 fail-closed、跨 Shell 增量合并、`InspectBinary` 精确有效/遮蔽与重载 `pathGuidance`，以及 `paths.DataDir` 与 `adapters/pi/binary.ts` 对 `AGENT_HUD_DATA_DIR` 对齐。覆盖 ADDED Requirement「跨平台受管 `PATH` 自动接入与独立控制（`agent-hud path`）」全部 6 个 Scenario。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/path_common.go`（`PathManager`、`.agent-hud-path-managed.json` 归属元数据、POSIX 软链/标记块算法、跨平台 `winEnvPathStore` 抽象、`InspectPath`/`InstallPath`/`RepairManagedSymlinkIfOwned`/`UninstallPath`/`UninstallPathForUninstall`）
- 创建：`internal/adapter/outbound/storage/paths/path_unix.go`（`//go:build !windows` 平台适配器占位）
- 创建：`internal/adapter/outbound/storage/paths/path_windows.go`（`//go:build windows`，基于 `golang.org/x/sys/windows/registry` 与 `user32.dll` `SendMessageTimeoutW` 实现真实 `winEnvPathStore`）
- 创建：`internal/app/path_service.go`（`PathService` 编排与脱敏输出）
- 创建：`internal/adapter/inbound/cli/path_cmd.go`（`agent-hud path <status|install|uninstall> [--no-modify-path] [--json]` 解析与输出）
- 修改：`internal/port/inbound.go`（扩展 `BinaryStatus` 6 个字段、`BinaryInstallResult.PathResult`、新增 `PathConfigReport`、`PathUseCase`）
- 修改：`internal/port/outbound.go`（新增 `PathInstallOptions`、`PathUninstallOptions`、`PathConfigurator`）
- 修改：`internal/adapter/outbound/storage/paths/paths.go`（`DataDir(env)` 优先支持 `AGENT_HUD_DATA_DIR`）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（修正 `InspectBinary` 的 `PathEffective`/`PathShadowed`/`ManagedSymlink*`/`PathConfig*` 与分态 `pathGuidance`）
- 修改：`internal/app/lifecycle_redact.go`（扩展 `RedactBinaryStatus`/`redactBinaryInstallResult`，新增 `RedactPathConfigReport`）
- 修改：`internal/adapter/inbound/cli/root.go`（`Deps.Path`、`NewDefaultRunner` 装配与 `case "path":` 路由及用法提示）
- 修改：`adapters/pi/binary.ts`（数据目录优先级对齐 `AGENT_HUD_DATA_DIR`）
- 测试：`internal/adapter/outbound/storage/paths/path_manager_test.go`、`internal/adapter/inbound/cli/path_cli_test.go`、`adapters/pi/__tests__/review_fixes.test.ts`

**接口**：
- 消费：既有 `paths.DataDir`、`paths.HomeDir`、`paths.StableBinaryPath`、`paths.IsRepoOverlapDir`、`paths.TryAcquireSharedLock`、`paths.AcquireFileLock`、`paths.OpenPinnedRoot`、`cli.Runner`
- 产出：
  - `port.PathConfigurator`:
    - `InspectPath(env map[string]string) port.PathConfigReport`
    - `InstallPath(ctx context.Context, env map[string]string, opts port.PathInstallOptions) (port.PathConfigReport, error)`
    - `RepairManagedSymlinkIfOwned(ctx context.Context, env map[string]string) (port.PathConfigReport, error)`
    - `UninstallPath(ctx context.Context, env map[string]string) (port.PathConfigReport, error)`
    - `UninstallPathForUninstall(env map[string]string, opts port.PathUninstallOptions) (port.PathConfigReport, error)`
  - `port.PathUseCase`: `Status(env) PathConfigReport`, `Install(ctx, env, noModifyPath) (PathConfigReport, int, error)`, `Uninstall(ctx, env) (PathConfigReport, int, error)`
  - `port.BinaryStatus` 新增：`PathEffective`, `ManagedSymlinkPath`, `ManagedSymlinkStatus`, `PathConfigManaged`, `PathConfigStatus`, `PathConfigTargets`
  - `paths.NewPathManager(opts ...PathOption) *PathManager`（含 `WithPathGOOS`, `WithWinEnvPathStore` 构造选项）

- [ ] **步骤 1：写失败测试**（每个 Scenario 独立命名测试）

  在 `internal/adapter/outbound/storage/paths/path_manager_test.go`、`internal/adapter/inbound/cli/path_cli_test.go` 与 `adapters/pi/__tests__/review_fixes.test.ts` 编写以下测试（全量隔离环境变量，绝不碰真实 `$HOME`）：
  1. `TestPathCLI_LinuxUserBinAlreadyInPathSkipsRC`：Linux 模拟环境、`~/.local/bin` 已在 `PATH`、稳定二进制已就位，执行 `agent-hud path install --json` → 断言退出码 `0`、创建软链 `~/.local/bin/agent-hud -> <DataDir>/bin/agent-hud`、`rcAction == "already_in_path"`、`reloadRequired == false`、零 rc 文件创建、落盘 `0600` `.agent-hud-path-managed.json`。
  2. `TestPathCLI_DarwinZshAndCrossShellIncrementalMergeAndReloadGuidance`：macOS 模拟环境、`SHELL=/bin/zsh`、`~/.local/bin` 不在 `PATH`、已有 `~/.zshrc`（保留权限与原内容）；连续两次 `path install --json` 后切 `SHELL=/bin/bash` 再跑一次 → 断言首次追加 `# >>> agent-hud >>>`...`# <<< agent-hud <<<`、`reloadRequired == true`、`pathGuidance` 含 `source` 且不含 `echo 'export PATH=`；第二次返回 `up_to_date` 且字节完全不变；第三次 `.agent-hud-path-managed.json` 的 `rcFiles` 同时保留 `.zshrc` 与 `.bash_profile`。
  3. `TestPathCLI_POSIXThreeStateForeignSymlinkAndFishProtection`：分别构造第三方常规文件 `~/.local/bin/agent-hud`、指向 `/opt/homebrew/bin/agent-hud` 的第三方软链、符号链接 `~/.zshrc`、无标记块的 `conf.d/agent-hud.fish` → 执行 `path install --json` 断言全部原样零改动、分别返回 `skipped_foreign`/`skipped_symlink` 与 `pathGuidance`、退出码 `0`；另测受管 `agent-hud.fish` 卸载后为空自动删文件、而 `.zshrc` 卸载后为空仍保留文件。
  4. `TestPathCLI_CorruptMarkerAndMissingStableBinaryFailClosed`：情形 A（`~/.bashrc` 仅含开始标记缺结束标记）在 `install`/`uninstall` 下均不改文件并返回 `skipped_corrupt_marker`；情形 B（稳定二进制缺失）执行 `path install --json` 断言退出码 `1`、`ok == false`、`action == "failed"`、`reason == "stable_binary_missing"` 且未建软链/未写注册表。
  5. `TestPathManager_WindowsHKCUPathPreservesExpandSZAndPreexisting`：注入内存 `winEnvPathStore` 模拟 `REG_EXPAND_SZ`（含 `%USERPROFILE%\bin`），测试 `InstallPath` 追加 `<DataDir>\bin` 保持 `REG_EXPAND_SZ`、`addedByAgentHUD == true`、`broadcastSent == true`，再 `UninstallPath` 仅移除 `<DataDir>\bin` 保留 `%USERPROFILE%\bin` 与 `REG_EXPAND_SZ`；再测安装前 `<DataDir>\bin`（大小写/末尾 `\` 变体）已存在时 `addedByAgentHUD == false` 且卸载不移除。
  6. `TestPathCLI_NoModifyPathOptOutDoesNotBlockExplicitUninstall`：在 `--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1` 下 `path install --json` 返回 `opt_out`（退出码 `0`、零写盘）；在已安装后设 `AGENT_HUD_NO_MODIFY_PATH=1` 执行 `path uninstall --json` 仍正常移除软链与 rc 块；另测非法参数组合（缺子动作、`path status --no-modify-path --json`）返回退出码 `2`、stdout 单行错误信封、stderr 为空。
  7. `TestDataDirAndInspectBinaryAlignment`：验证 `paths.DataDir(env)` 优先 `AGENT_HUD_DATA_DIR`、`InspectBinary` 在 `stableExists == false` 时 `pathShadowed == false`、软链生效时 `pathEffective == true` 且 `pathGuidance == ""`；以及 `adapters/pi/__tests__/review_fixes.test.ts` 验证 `resolveAgentHudBinary` 优先读取 `AGENT_HUD_DATA_DIR`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestPath|TestDataDirAndInspectBinaryAlignment' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli`
  预期：编译/断言失败，缺少 `PathConfigurator`/`PathManager`/`path` 子命令及 `BinaryStatus` 新增字段。

- [ ] **步骤 3：最小实现**

  1. 在 `internal/port/inbound.go` 与 `internal/port/outbound.go` 按 Spec「冻结接口与 JSON 契约 3 & 4」定义 `BinaryStatus` 扩展字段、`BinaryInstallResult.PathResult`、`PathConfigReport`、`PathInstallOptions`、`PathUninstallOptions`、`PathConfigurator`、`PathUseCase`。
  2. 在 `internal/adapter/outbound/storage/paths/paths.go` 更新 `DataDir(env)` 优先读取 `AGENT_HUD_DATA_DIR`；同步更新 `adapters/pi/binary.ts`。
  3. 在 `internal/adapter/outbound/storage/paths/path_{common,unix,windows}.go` 实现 `PathManager`：
     - 持 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud.lock` 读写 `<DataDir>/bin/.agent-hud-path-managed.json`（`0600`）；`UninstallPathForUninstall` 校验 `DataLease` 与 `FrozenTargets` 绝不重取锁；`RepairManagedSymlinkIfOwned` 仅在已登记且未 opt-out 且 `stableExists` 时修复缺失/断链软链。
     - POSIX：`~/.local/bin/agent-hud` 同目录临时软链 + `os.Rename`、三态校验、四类 Shell rc 路径、`os.Lstat` 拒符号链接 rc、配对标记块原子编辑（保留权限位与换行符）、跨 Shell `rcFiles[]` 规范路径合并去重、`fish` `dedicatedFile` 空文件清理。
     - Windows：`winEnvPathStore` 抽象 + `path_windows.go` 真实 `golang.org/x/sys/windows/registry` + `user32.dll` `SendMessageTimeoutW(2000ms)` 广播，严格保持 `REG_EXPAND_SZ`。
  4. 更新 `internal/adapter/outbound/storage/paths/binary.go` 中 `InspectBinary` 集成 `PathManager` 只读状态（`PathEffective`、`PathShadowed` 含 `stableExists` 前置、`ManagedSymlink*`、`PathConfig*`、分态 `pathGuidance`）。
  5. 实现 `internal/app/path_service.go`、扩展 `internal/app/lifecycle_redact.go`（非 `nil` 空切片与路径/文本脱敏）、实现 `internal/adapter/inbound/cli/path_cmd.go` 并在 `internal/adapter/inbound/cli/root.go` 装配注册。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestPath|TestDataDirAndInspectBinaryAlignment|TestInspectBinary' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli && node --test adapters/pi/__tests__/review_fixes.test.ts && CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T01): add cross-platform managed PathManager and agent-hud path CLI"`

红转绿记录：[执行时填写]

---

### 任务 2：Windows rename-aside 替换原语、生命周期入口（`init`/`setup`/`config --wizard`）与对称安装脚本（`install.sh`/`install.ps1`）

**交付与验证**：为 `BinaryManager` 引入 Windows 同目录 rename-aside（`.agent-hud.old.<ts>.<pid>.<seq>.exe`）替换与回滚原语及 `CleanupStaleOldBinaries`；将受管 `PATH` 自动接入（含 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 跳过与非致命 I/O 告警）集成至 `agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard`、`scripts/install.sh` 与新增 `scripts/install.ps1`；保持 `scripts/ensure-binary.{sh,ps1}` 纯 stdout 零 `$HOME` 副作用并迁移 `init_cli_test.go` 旧 `ADR-0012` 断言。覆盖 ADDED Requirement「跨平台对称安装脚本」与 MODIFIED Requirements「`agent-hud init`」「`agent-hud setup` / `agent-hud config`」。

**文件**：
- 创建：`scripts/install.ps1`（Windows 对称安装脚本：调用 `ensure-binary.ps1` → 默认调用 `"$BinPath" path install` → 支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`）
- 修改：`internal/port/inbound.go`（`InitApplyRequest.NoModifyPath bool`）
- 修改：`internal/port/outbound.go`（`BinaryInstaller` 新增 `CleanupStaleOldBinaries(env map[string]string) ([]string, error)`）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（抽 `replaceBinaryFileWithRollback` 支持 Windows rename-aside `.agent-hud.old.<tsUnixSec>.<pid>.<rand4hex>.exe` 与失败迁回、`InstallToStable` 复用、新增 `CleanupStaleOldBinaries` 与可注入 `WithRenameFn` 便于全平台单测）
- 修改：`internal/app/init_service.go`（`NewInitService` 接入 `port.PathConfigurator`；`Apply` 在稳定二进制就位且非 `--no-install-binary`/非 `binRes.Action=="skipped"`/非 opt-out 时调 `InstallPath`，硬 I/O 错作非致命告警记录至 `Binary.PathResult`）
- 修改：`internal/adapter/inbound/cli/init_cmd.go`（新增 `--no-modify-path` flag 与文本摘要输出）
- 修改：`internal/adapter/inbound/tui/theme.go`、`internal/adapter/inbound/tui/wizard.go`（`tui.Deps` 增 `Version`/`Binary`/`Path`；`WizardOptions` 增 `NoModifyPath`/`Env`；`WizardResult` 增 `BinaryResult`/`PathResult`；`finalizeAndSave` 持 `L1a (LOCK_SH)` 执行 `InstallToStable` → `InstallPath` → 保存配置 → 绑定所选宿主）
- 修改：`internal/adapter/inbound/cli/root.go`（`setup` 与 `config --wizard` 接受 `--no-modify-path`、注入 `Binary`/`Path`/`Version`、退出 `AltScreen` 后打印 PATH 摘要与 `pathGuidance`）
- 修改：`scripts/install.sh`（支持 `--no-modify-path` 与 `--wire <host>` 任意顺序组合，默认调用 `"$BIN_PATH" path install`，退出码 `1` 告警并退 `1`）
- 测试：`internal/adapter/outbound/storage/paths/binary_test.go`、`internal/adapter/inbound/cli/init_cli_test.go`（迁移 L346–404 旧 `.zshrc` 断言并补新用例）、`internal/adapter/inbound/tui/wizard_test.go`、`scripts/ensure_binary_test.go`（新增 `install.sh` 集成测试与 `install.ps1` 参数/语法核对）

**接口**：
- 消费：T01 的 `port.PathConfigurator`、`port.PathConfigReport`、`agent-hud path install`
- 产出：
  - `paths.ReplaceBinaryAtomicWithRollback(goos, tmpPath, targetPath string, renameFn func(old, new string) error) (oldPath string, err error)`（包内共享给 T06 `CommitStagedBinary`）
  - `paths.OldBinaryNameRegex`（`^\.agent-hud\.old\.[0-9]+\.[0-9]+\.[0-9a-f]{4}\.exe$`，包内共享给 T03 `SweepOrphans` 与 `UninstallCleaner`）
  - `BinaryManager.CleanupStaleOldBinaries(env map[string]string) ([]string, error)`
  - `InitApplyRequest.NoModifyPath`、`tui.Deps.{Version, Binary, Path}`、`tui.WizardOptions.{NoModifyPath, Env}`

- [ ] **步骤 1：写失败测试**

  1. `TestBinaryManager_WindowsRenameAsideSuccessRollbackAndOldCleanup`（`binary_test.go`）：模拟 Windows GOOS，验证 `InstallToStable` 将旧 `agent-hud.exe` 重命名为 `.agent-hud.old.<ts>.<pid>.<4hex>.exe` 并移入新文件；模拟第二次重命名失败时自动将 `.old` 迁回 `agent-hud.exe` 零丢失；测试 `CleanupStaleOldBinaries` 在 `bin/agent-hud.lock` 忙时跳过、空闲且 PID 死亡或 `now-ts >= 60s` 时清理、锁定时跳过不报错。
  2. `TestCLIInitApplyInstallsPathOptOutTestBinarySkipAndNonFatalIO`（`init_cli_test.go`，并更新原 L346–404 断言为验证受管 `.zshrc` 块写入 + 新增 `--no-modify-path` 保原样）：覆盖正常可执行文件默认接入 PATH、`--no-modify-path` 返回 `Binary.PathConfigStatus == "opt_out"`、未注入替身的 Go `.test` 二进制跳过 `InstallPath` 不报错、只读 `$HOME` 触发硬 I/O 错时 `Binary.PathResult.Action == "failed"` 但 `init --apply` 仍完成配置与宿主接线并返回 `0`。
  3. `TestWizardFinalizeAndSaveInstallsStableBinaryAndPath`（`wizard_test.go`）：验证 `setup` 第 5 步保存（含 `len(selectedHosts) == 0` 情形）持 `L1a (LOCK_SH)` 调用 `InstallToStable` + `InstallPath`，以及 `NoModifyPath: true` 跳过 PATH 修改；另在 CLI 测试验证 `setup --no-modify-path` 非 TTY 仍返退出码 `2`。
  4. `TestInstallScriptDefaultPathAndOptOut`（`scripts/ensure_binary_test.go`）：在隔离临时 `HOME` + `AGENT_HUD_DATA_DIR` 下用真实编译二进制运行 `scripts/install.sh` 与 `scripts/install.sh --no-modify-path`，验证前者建立 `~/.local/bin/agent-hud` 与 rc 块、后者跳过 PATH 且二进制安装成功；静态检查 `scripts/install.ps1` 包含 `-NoModifyPath`/`--no-modify-path`/`-Wire`/`--wire` 与 `path install` 调用。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestBinaryManager_WindowsRenameAside|TestCLIInitApplyInstallsPath|TestWizardFinalizeAndSaveInstallsStableBinaryAndPath|TestInstallScriptDefaultPathAndOptOut' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui ./scripts`
  预期：失败——缺少 rename-aside 辅助、`init --no-modify-path`、`tui.Deps.Binary`/`Path` 与 `scripts/install.ps1`。

- [ ] **步骤 3：最小实现**

  1. 在 `paths/binary.go` 实现 `replaceBinaryAtomicWithRollback` 与 `CleanupStaleOldBinaries`（仅当 `<DataDir>/bin` 为已存在真实目录时取 `L1a → L1b → bin/agent-hud.lock` [50ms]，经 `OpenPinnedRoot` 解析 `<ts>`/`<pid>` 删除过期或死 PID `.old`），令 `InstallToStable` 复用之。
  2. 更新 `InitService` 与 `cli/init_cmd.go` 接入 `PathConfigurator`、`--no-modify-path`、`.test` 跳过与非致命 I/O 告警；同步迁移 `init_cli_test.go:346-404`。
  3. 扩展 `tui.Deps`、`WizardOptions`、`WizardModel.finalizeAndSave` 及 `cli/root.go` 的 `setup` / `config --wizard` 入口。
  4. 更新 `scripts/install.sh`（支持任意顺序 `--no-modify-path` 与 `--wire <host>`）并新增 `scripts/install.ps1`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/tui -run 'TestBinaryManager|TestWizard' && go test -race -count=1 -run 'TestCLIInitApply|TestInstallScriptDefaultPathAndOptOut' ./internal/adapter/inbound/cli ./scripts && CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T02): add Windows rename-aside and wire PATH setup into init, setup, and install scripts"`

红转绿记录：[执行时填写]

---

### 任务 3：四锁无环 `SweepOrphans` 与 `uninstall --plan/--apply` 冻结 PATH/更新缓存可逆清理

**交付与验证**：将 `SweepOrphans` 扩展为严格无环四锁序（仅 `<DataDir>/bin` 已存在时取 `L1b`，零新建目录副作用），并以 `update.flock` 和 `bin/agent-hud.lock` 互斥杜绝清扫竞态；扩展 `UninstallJournalTargets`、`UninstallCleaner` 与 `UninstallService` 完成 `purge.cache` 更新锁/暂存清理与 `purge.binary` 零自冲突三分支 + 5 行映射表清理及 `--resume` 防假漂移。覆盖 MODIFIED Requirement「两阶段四锁无环内核互斥、目录句柄钉住与 `--expected-run-id` 可恢复安全卸载」全部 2 个 Scenario 与 ADDED Requirement 3 的并发清扫互斥要求。

**文件**：
- 修改：`internal/port/inbound.go`（`UninstallJournalTargets` 追加 `ManagedSymlinkPath`、`ManagedRCFiles`、`ManagedWindowsPathEntry`、`ManagedWindowsPathOwned`、`UpdateStageDir`）
- 修改：`internal/app/lifecycle_redact.go`（`redactUninstallJournal` 脱敏新增冻结 PATH 与暂存目录字段）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（新增 `sweepDomainBinary` 仅在 `<DataDir>/bin` 已存在且非符号链接时按 `L1a → L1b → L2 → L3` 取锁；Cache 域先非阻塞试取 `sync-state/update.flock` 忙则跳过 `update-stage/`，空闲则清理年龄 `> 600s` 或死 PID 且匹配 `^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$` 的文件；Binary 域以 50ms 试取 `bin/agent-hud.lock` 并按文件名 `<ts>`/`<pid>` 清理 `.agent-hud.old.*.exe`）
- 修改：`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`（新增 `WithPathConfigurator` 默认 `NewPathManager()`；`ResolveBaseTargets` 冻结 `.agent-hud-path-managed.json` 与 `update-stage`；`InspectPurgeTargets` 跳过受管软链免误报为外部二进制；`purgeCache` Pass 1 查 `sync-state/update.flock` 空闲、Pass 2 白名单清理 `sync-state/update.json` 与 `update-stage/.stage-*`；`purgeBinary` 实现三分支与 5 行映射表，调 `UninstallPathForUninstall` 零重取锁）
- 修改：`internal/app/uninstall_service.go`（`diffUninstallTargets` 核验冻结 PATH 规范父目录不重读已删元数据亦不校验 `$SHELL`，向后兼容旧版 v1 日志；`Plan` 将受管 PATH 路径列入 `purge.binary` `AffectedPaths`）
- 测试：`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`

**接口**：
- 消费：T01 `port.PathConfigurator.UninstallPathForUninstall`、T02 `paths.OldBinaryNameRegex`
- 产出：
  - `paths.UpdateStageFileRegex`（`^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$`）
  - `paths.WithPathConfigurator(pm port.PathConfigurator) UninstallCleanerOption`
  - 四锁无环 `paths.SweepOrphans` 与三分支映射表 `UninstallCleaner.PurgeTarget`

- [ ] **步骤 1：写失败测试**

  1. `TestSweepOrphans_RespectsUpdateFlockBinLockAndNoEmptyBinDir`（`sweeper_test.go`）：① 无 `<DataDir>/bin` 时执行 `SweepOrphans` 绝不创建 `bin/` 或 `lifecycle-binary.flock`；② `sync-state/update.flock` 被持有时跳过超 600s 的 `update-stage/.stage-*` 文件，释放后按死 PID/超 600s 清理并保留 `update.flock`；③ `bin/agent-hud.lock` 被持有时跳过 ModTime 为 30 天前的 `.agent-hud.old.*.exe`，释放后按文件名 `<ts>`/`<pid>` 清理（新 `<ts>` 活 PID 不删）。
  2. `TestUninstallPurgeBinary_BranchesMappingTableAndResumeAcrossShellChange`（`uninstall_cleaner_test.go` + `uninstall_cli_test.go`）：
     - 情形 A：稳定二进制 + 受管软链 + `~/.zshrc` 受管块，执行 `uninstall --apply --purge-binary --confirm-purge --json` 零锁自冲突完整清除且零悬空软链；若软链被第三方替换则返回 `done` 并记录至 `preservedPaths`；
     - 情形 B：首次卸载删完二进制后模拟 PATH 硬 I/O 失败（返回 `failed` 退 `1`，保留 `uninstall-journal.json` 与 `.agent-hud-path-managed.json`），切换 `SHELL=/bin/bash` 后以 `--resume --expected-run-id <id>` 恢复 → 不报 `resume_target_drift`、不提前 `skipped`，完整清除残留软链与 rc 块并删日志；
     - 情形 C：Windows 稳定二进制运行锁定 → 返回 `manual_required`（退 `0`）且同步保留二进制与受管 PATH；
     - 情形 D：rc 标记块损坏 → 返回 `manual_required`（退 `0`）、删除 `.agent-hud-path-managed.json` 与日志并附 `manualFollowups`；仅残余 `.old` 被 Windows 锁定 → 返回 `manual_required`（退 `0`）并删 `.agent-hud-managed.json`；
     - 情形 E：反序列化缺少 PATH 字段的旧版 v1 `uninstall-journal.json` 执行 `--resume` 正常兼容。
  3. `TestUninstallPurgeCache_UpdateFlockBusyAndIdleCleanup`（`uninstall_cleaner_test.go`）：`sync-state/update.flock` 被持有时 `purge.cache` Pass 1 fail-closed 返 `failed`；空闲时清理 `sync-state/update.json` 与 `update-stage/.stage-*` 并保留 `update.flock`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestSweepOrphans_RespectsUpdateFlock|TestUninstallPurgeBinary_Branches|TestUninstallPurgeCache_UpdateFlock' ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/cli`
  预期：失败——`SweepOrphans` 未识别 `update-stage`/`.old` 且 `purgeBinary` 未清理受管 PATH 或触发自冲突/假漂移。

- [ ] **步骤 3：最小实现**

  1. 扩展 `port.UninstallJournalTargets` 与 `redactUninstallJournal`。
  2. 更新 `paths/sweeper.go` 按 `L1a → L1b（仅 bin 已存在）→ L2 → L3` 实现无竞态 `update-stage/` 与 `.agent-hud.old.*.exe` 清扫。
  3. 更新 `paths/uninstall_cleaner.go` 与 `app/uninstall_service.go` 实现 `WithPathConfigurator`、`ResolveBaseTargets` 冻结、`diffUninstallTargets` 防假漂移、`purge.cache` 更新锁/文件白名单及 `purge.binary` 三分支 + 5 行映射表。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths -run 'TestSweepOrphans|TestUninstall' && go test -race -count=1 -run 'TestUninstall|TestCLIUninstall' ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T03): add four-lock safe orphan sweep and reversible PATH/update purge in uninstall"`

红转绿记录：[执行时填写]

---

### 任务 4：共享纯领域 `semver` 与全局 `update` 配置块 / Fail-Closed `EffectiveNetworkPolicy`

**交付与验证**：在 `internal/domain/semver` 建立零外部依赖 SemVer 2.0.0 严格解析与比较器并由 `daemon.CompareSemver` 复用；在配置领域、JSON Schema 与 `EffectiveNetworkPolicy` 中新增全局顶层 `update` 节（`mode`: `"auto"|"notify"|"off"` 默认 `"auto"`，`checkIntervalHours`: `1..168` 默认 `24`），禁止置于 `hostOverrides`，强制工作区仅单调收紧（含全局默认基线 `24` 与全局 `behavior.offline = true` 联动）并产出 `SecurityWarning`。覆盖 MODIFIED Requirement「整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写」。

**文件**：
- 创建：`internal/domain/semver/semver.go`（`Version`、`Parse(raw string) (Version, bool)`、`Compare(a, b string) (int, bool)`、`IsStableTag(tag string) bool`）
- 创建：`internal/domain/semver/semver_test.go`
- 修改：`internal/adapter/inbound/daemon/shutdown.go`（`CompareSemver` 委托 `semver.Compare`）
- 修改：`internal/domain/config/profile.go`（新增 `UpdateSpec`、`DefaultUpdateMode = "auto"`、`DefaultUpdateCheckIntervalHours = 24`、`Profile.Update`、`UpdateModeValue()`、`UpdateCheckIntervalHoursValue()`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`/`overlayProfileFields`/`cloneProfile` 支持 `Update`；`MergeWorkspaceOverlay` 拦截工作区放宽 `update.mode`（含全局 `behavior.offline = true`）或缩短低于全局生效基线 `24`/显式值的 `update.checkIntervalHours` 并生成 `SecurityWarning`）
- 修改：`internal/domain/config/validate.go`（校验 `update.mode` 枚举、`update.checkIntervalHours` `1..168`、禁止 `hostOverrides.<h>.update`、`isKnownPath` 与 `validatePartsAndCoerce` 支持 `update.*`）
- 修改：`internal/domain/config/diff.go`（`diffProfileAt`、`isEmptyProfile` 覆盖 `Update`）
- 修改：`internal/domain/config/network_policy.go`（`EffectiveNetworkPolicy` 新增 `UpdateCheck bool`、`UpdateAutoApply bool`、`UpdateMode string`，遵守 `loadErr != nil` / `Offline` Fail-Closed 与单调收紧）
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（将 `update.checkIntervalHours` 纳入 JSONC AST 严格整数校验表）
- 修改：`schemas/config.schema.json`（顶层增加 `update` 引用 `#/$defs/updateSpec`，`hostOverrideProfile` 不含 `update`）
- 测试：`internal/domain/config/update_config_test.go`、`internal/adapter/outbound/storage/jsonc/store_test.go`

**接口**：
- 消费：既有 `config` 包与 `schemas/config.schema.json`
- 产出：
  - `semver.Parse(raw string) (semver.Version, bool)`、`semver.Compare(a, b string) (int, bool)`、`semver.IsStableTag(tag string) bool`
  - `config.UpdateSpec{Mode string, CheckIntervalHours *int}`
  - `config.EffectiveNetworkPolicy` 新增：`UpdateCheck bool`, `UpdateAutoApply bool`, `UpdateMode string`

- [ ] **步骤 1：写失败测试**

  1. `TestSemverParseAndCompare200`（`semver_test.go`）：覆盖 `v2.0.2` vs `2.0.3`、SemVer 2.0.0 数值预发布序（`2.0.3-rc.2 < 2.0.3-rc.10 < 2.0.3`）、剥离 `+build`、拒绝 `"dev"`/`""`/`"2.0"`、`IsStableTag("v2.0.3") == true` / `IsStableTag("v2.0.3-rc.1") == false`。
  2. `TestUpdateConfigWorkspaceTighteningAndPolicy`（`update_config_test.go`）：
     - 全局 `update.mode = "off"`（或 `behavior.offline = true`）且未设 `checkIntervalHours`（生效基线 `24`），工作区设 `update.mode = "auto"` 与 `update.checkIntervalHours = 1` → 断言两者均被剥离、产出 2 条 `SecurityWarning`、`EffectiveNetworkPolicy.UpdateCheck == false`、`UpdateAutoApply == false`、生效间隔仍为 `24`；
     - 全局 `update.mode = "auto"`、工作区收紧为 `"notify"` → 合法生效（`UpdateCheck == true, UpdateAutoApply == false`）；
     - `hostOverrides.claude.update` 与非法 `update.mode`/`checkIntervalHours=0|169` 被 `ValidateProfile` 拒绝；
     - `DiffProfile` 与 `jsonc.Store` 往返无损读写 `update.mode` / `update.checkIntervalHours`（并拒绝浮点 `1.5`）；
     - `loadErr != nil` 强制 `UpdateCheck == false && UpdateAutoApply == false`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 ./internal/domain/semver ./internal/domain/config -run 'TestSemver|TestUpdateConfig'`
  预期：失败——`semver` 包与 `Profile.Update` / `EffectiveNetworkPolicy.UpdateCheck` 尚未存在。

- [ ] **步骤 3：最小实现**

  1. 创建 `internal/domain/semver/semver.go` 并让 `internal/adapter/inbound/daemon/shutdown.go` 复用 `semver.Compare`。
  2. 按顺序同步更新 `profile.go`、`merge.go`、`validate.go`、`diff.go`、`network_policy.go`、`jsonc/store.go` 与 `schemas/config.schema.json`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/domain/semver ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/daemon -run 'TestSemver|TestUpdateConfig|TestCompareSemver|Test.*Config|Test.*Schema' && CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T04): add domain semver and fail-closed global update config with workspace guard"`

红转绿记录：[执行时填写]

---

### 任务 5：官方锚定 `ReleaseFetcher`、归档安全解压验证与 `update.flock` 状态存储

**交付与验证**：冻结自更新全部端口与 DTO；实现官方 GitHub `releases/latest` 302 探测、精确 5 主机白名单 `checksums.txt` 拉取、与 `ensure-binary.{sh,ps1}` 100% 语法对齐且内置逐源 SHA-256 校验与失败自动回退的 `DownloadArchive`、纯 stdlib `.tar.gz`/`.zip` 防穿越/防软链/防膨胀解压与 `--version` 冒烟验证器，以及 `L2 → sync-state/update.flock` 状态存储。覆盖 ADDED Requirement 2 的安全网络、镜像回退与三重校验核心。

**文件**：
- 创建：`internal/adapter/outbound/update/fetcher.go`（`HTTPFetcher` 实现 `port.ReleaseFetcher`，含 `WithBaseURL`、`WithAllowedHosts`、`WithAllowHTTPForTest`、`WithHTTPClient` 选项；镜像解析 `ParseMirrors`/`ExpandMirrorURL`）
- 创建：`internal/adapter/outbound/update/extract.go`（`ExtractAndVerifyArchive` 支持 `.tar.gz` 与 `.zip`，64 MiB+1 限制、拒 symlink/traversal、二次二进制 SHA-256 与 5s 超时 `--version` 冒烟校验，`WithVersionProbeFn` 可注入）
- 创建：`internal/adapter/outbound/update/state_store.go`（`StateStore` 实现 `port.UpdateStateStore`：`L2 LOCK_SH → <CacheDir>/sync-state/update.flock LOCK_EX`、原子 `0600` `update.json`、`<CacheDir>/update-stage/` 路径）
- 修改：`internal/port/inbound.go`（新增 `UpdateCheck`、`PostApplyAction`、`UpdateReport`、`UpdateUseCase`、`DoctorReport.Update`）
- 修改：`internal/port/outbound.go`（新增 `UpdateState`、`ArchiveDownloadRequest`、`ReleaseFetcher`、`UpdateStateStore`、`BackgroundUpdateRequest`、`BackgroundUpdateTrigger`、`ManagedAssetReconciler`）
- 测试：`internal/adapter/outbound/update/fetcher_test.go`、`internal/adapter/outbound/update/extract_test.go`、`internal/adapter/outbound/update/state_store_test.go`

**接口**：
- 消费：T04 `semver.IsStableTag`、既有 `paths.TryAcquireSharedLock`/`TryAcquireFileLock`/`LifecycleCacheLockPath`
- 产出：
  - `update.NewHTTPFetcher(version string, opts ...FetcherOption) *HTTPFetcher`
  - `update.ExtractAndVerifyArchive(ctx, archivePath, goos, expectedBinSHA, expectedVersion, stageDir string, probeFn VersionProbeFunc) (stagedBinPath string, err error)`
  - `update.NewStateStore(cacheDir string) *StateStore`
  - Spec「冻结接口与 JSON 契约 3 & 4」全部自更新 DTO 与端口

- [ ] **步骤 1：写失败测试**

  1. `TestHTTPFetcher_LatestTagChecksumsAllowlistAndMirrorFallback`（`fetcher_test.go`）：用 `httptest.NewServer` 测试：① `releases/latest` 302 到 `v2.0.3` 成功、重定向到 `v2.0.3-rc.1` 或非 `github.com` 域被拒；② `checksums.txt` 重定向到 `release-assets.githubusercontent.com`（白名单）放行、重定向到 `evil.example.com` 或降级 `http://` 或超过 `1 MiB+1` 立即 fail-closed 拒收；③ `DownloadArchive` 首个镜像返回 HTTP 200 但篡改字节 → 校验 `ExpectedSHA256` 失配后删暂存并自动切次选源通过；④ `AGENT_HUD_MIRRORS=""`（显式空串）禁用默认镜像，未设置时启用默认镜像，`{url}`/`{asset}`/`{version}`/`{os}`/`{arch}` 模板与 `AGENT_HUD_MIRROR_FIRST=1` 顺序正确。
  2. `TestExtractAndVerifyArchive_TarGzZipSecurityAndVersionProbe`（`extract_test.go`）：验证 `.tar.gz` 与 `.zip` 正常提取至 `.stage-<pid>-<ts>-<8hex>.bin/.exe` 并校验二次 SHA-256 + `--version` 输出 `"agent-hud 2.0.3"`；验证含 symlink 条目、`../` 路径穿越、超大小上限、二次 SHA 失配或 `--version` 不匹配时 fail-closed 并清理残留。
  3. `TestUpdateStateStore_FlockSingleflightAndUninstallExclusion`（`state_store_test.go`）：验证 `L2 LOCK_EX` 占用时 `TryLock` 返回 `port.ErrUninstallInProgress`；正常时 `update.flock` 同缓存域单飞互斥，原子读写 `0600` `update.json` 保留 `LastAttemptUnix`/`LastCheckUnix`/`FailureCount`/`LatestVersion`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 ./internal/adapter/outbound/update/...`
  预期：失败——`internal/adapter/outbound/update` 包与新增端口尚未存在。

- [ ] **步骤 3：最小实现**

  1. 在 `internal/port/inbound.go` 与 `internal/port/outbound.go` 添加全部冻结 Update DTO 与端口签名。
  2. 实现 `internal/adapter/outbound/update/fetcher.go`、`extract.go`、`state_store.go`（零新增第三方依赖，严格 `0600`/`0700`）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 ./internal/adapter/outbound/update/... && CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T05): add GitHub-anchored ReleaseFetcher, archive verifier, and update flock state store"`

红转绿记录：[执行时填写]

---

### 任务 6：五锁无环 `CommitStagedBinary`、三阶段 `UpdateService` 与 `agent-hud update` CLI

**交付与验证**：打通完整 `agent-hud update` 前台与后台静默自更新全链路：在 `BinaryManager` 实现零网络 `CheckUpdateEligibility` 与严格 5 锁无环 `CommitStagedBinary`（同目录复制消 `EXDEV` + Windows rename-aside 回滚 + 锁内 `<stableBin> --version < targetVer`）；在 `JSONSettingsStore` 实现 `EnsureManagedPiPackageIfOwned`；在 `app.UpdateService` 实现规则 0–6 优先级决策表、统一冷却公式（防风暴）、`[300, 900, 3600, 14400]`s 退避、Stage 1→2→3（拉起新二进制 `--post-apply --json`）与输出脱敏；注册 `agent-hud update` CLI 及参数互斥矩阵。覆盖 ADDED Requirement 2 全部 4 个 Scenario 与 ADDED Requirement 3 全部 3 个 Scenario。

**文件**：
- 创建：`internal/app/update_service.go`（`UpdateService`、`IsUpdateInCooldown`、`computeUpdateBackoff`、规则 0–6、Stage 1→2→3、`runPostApply`）
- 创建：`internal/adapter/inbound/cli/update_cmd.go`（`agent-hud update` flag 解析、退出码 `2` 互斥矩阵、文本与 `--json` 输出）
- 修改：`internal/port/outbound.go`（新增 `BinaryCommitRequest`、`BinaryCommitResult`，并同步在 `BinaryInstaller` 接口扩展 `CheckUpdateEligibility` 与 `CommitStagedBinary`）
- 修改：`internal/adapter/outbound/storage/paths/binary.go`（实现 `CheckUpdateEligibility`、`CommitStagedBinary` 及可注入 `WithVersionProbeFn`）
- 修改：`internal/adapter/outbound/storage/settings/pi_extract.go`（在 `JSONSettingsStore` 实现 `EnsureManagedPiPackageIfOwned() (port.PostApplyAction, error)`）
- 修改：`internal/app/lifecycle_redact.go`（新增 `RedactUpdateReport`、`RedactUpdateCheck`）
- 修改：`internal/adapter/inbound/cli/root.go`（`Deps.Update`、`NewDefaultRunner` 装配 `HTTPFetcher`/`StateStore`/`UpdateService`、`case "update":` 路由与用法行）
- 测试：`internal/adapter/outbound/storage/paths/binary_commit_test.go`、`internal/app/update_service_test.go`、`internal/adapter/inbound/cli/update_cli_test.go`

**接口**：
- 消费：T01 `port.PathConfigurator.RepairManagedSymlinkIfOwned`、T02 `replaceBinaryAtomicWithRollback`/`CleanupStaleOldBinaries`、T04 `semver`/`config.EffectiveNetworkPolicy`、T05 `port.ReleaseFetcher`/`UpdateStateStore`/`ExtractAndVerifyArchive`、既有 `DaemonController.ShutdownIfOutdated` 与 `UninstallHostStore.EnsureManagedSkillOnly`
- 产出：
  - `app.IsUpdateInCooldown(state port.UpdateState, nowUnix int64, intervalHours int) (inCooldown bool, reason string)`（供 T07 `RenderService` 复用，单一冷却真相源）
  - `app.NewUpdateService(...) *UpdateService`
  - `BinaryManager.CheckUpdateEligibility`、`BinaryManager.CommitStagedBinary`
  - `JSONSettingsStore.EnsureManagedPiPackageIfOwned`
  - `agent-hud update` CLI 子命令

- [ ] **步骤 1：写失败测试**

  1. `TestBinaryManager_CommitStagedBinaryFiveLockOrderExdevAndWindowsRollback`（`binary_commit_test.go`）：验证 `CheckUpdateEligibility` 拒绝源码仓与无归属/SHA 失配二进制；验证 `CommitStagedBinary` 严格按 `L1a → L1b → AcquireUpdateLock → bin/agent-hud.lock` 加锁、遇 `L1a LOCK_EX` 立即返回 `ErrUninstallInProgress` 且零改 `<DataDir>/bin`、锁内 `<stableBin> --version >= targetVer` 返回 `up_to_date` 不降级、跨目录复制重验 SHA-256、Windows rename-aside 成功与移入失败完整迁回 `.old`、`OnCommitted` 写状态失败不回滚已替换二进制。
  2. `TestUpdateService_DecisionTableBackoffStormGuardAndPostApply`（`update_service_test.go`）：逐条测试规则 0–6 与全部 Scenario：
     - 官方 `checksums.txt` 拦截篡改镜像并回退次选源更新成功；全失败/非白名单写 `[300, 900, 3600, 14400]`s 退避且零残留；
     - `mode="notify"` 前台直更、`mode="off"` 前台默认 `skipped (disabled)` 退 `0` 而 `--force` 升级退 `0`；冷却期 `--background` 退 `0` 零网络、前台 `--check` 越过冷却且失败不污染 `failureCount`；`notify` 后台探测失败写退避；`dev` 前台 `--check` 返 `ok=true, action="skipped", reason="dev_build", latestVersion="2.0.3"` 退 `0`；
     - 离线/配置错零网络返 `skipped (offline)` 退 `0`（`--force` 不可绕过）；`dev`/源码仓/非受管在 `--background` 写入 `LastAttemptUnix=now, NextAllowedUnix=now+interval`（`LastCheckUnix` 保持 `0`）防风暴且退 `0`，前台返 `1`；
     - 规则 0：`--post-apply` 在 `behavior.offline=true` 下零网络正常执行 5 步保守联动（更新受管 Claude Skill 与 `<DataDir>/pi-package/`、保留用户改动 Agy Skill、未登记 `.agent-hud-path-managed.json` 零新建软链/rc、旧 `2.0.2` Daemon 停机而 `2.1.0` 不停机）并汇总入外层 `UpdateReport.PostApplyActions`。
  3. `TestCLIUpdate_FlagMutualExclusionAndE2EUpdateWithNewBinaryPostApply`（`update_cli_test.go`）：测试互斥参数（`--background --force`、`--post-apply --check`、单独 `--from-version`）返回退出码 `2`、单行 JSON 错误信封且 stderr 为空；并构造本地 `httptest.Server` + 真实可执行替身脚本跑通 Stage 1 → Stage 2 → Stage 3 端到端静默更新。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestBinaryManager_CommitStagedBinary|TestUpdateService_|TestCLIUpdate_' ./internal/adapter/outbound/storage/paths ./internal/app ./internal/adapter/inbound/cli`
  预期：失败——缺少 `CheckUpdateEligibility`/`CommitStagedBinary`/`UpdateService`/`update` CLI 命令。

- [ ] **步骤 3：最小实现**

  1. 在 `internal/port/outbound.go` 扩展 `BinaryInstaller`（新增 `CheckUpdateEligibility`、`CommitStagedBinary` 及请求/结果结构体）并在 `paths/binary.go` 同步实现（复用 T02 `replaceBinaryAtomicWithRollback`）。
  2. 在 `settings/pi_extract.go` 为 `JSONSettingsStore` 实现 `EnsureManagedPiPackageIfOwned`。
  3. 在 `internal/app/update_service.go` 实现 `IsUpdateInCooldown`、`UpdateService`（规则 0–6、三阶段编排、Stage 3 子进程 `--post-apply --json` 汇总）并在 `lifecycle_redact.go` 增加脱敏函数。
  4. 实现 `internal/adapter/inbound/cli/update_cmd.go` 并在 `cli/root.go` 装配注册。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestBinaryManager_CommitStagedBinary|TestUpdateService_|TestCLIUpdate_' ./internal/adapter/outbound/storage/paths ./internal/app ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T06): implement 5-lock atomic CommitStagedBinary, three-stage UpdateService, and update CLI"`

红转绿记录：[执行时填写]

---

### 任务 7：热路径非阻塞后台更新触发、`notify` 低优先级 `Notice` 与 5 语词典

**交付与验证**：实现 `BackgroundUpdateTrigger` 脱离拉起 `<StableBinaryPath> update --background`；在 `RenderService` 热路径零锁零网络读取 `update.json`（长驻进程带 mtime+size 内存缓存），到期且非离线非 `dev` 时非阻塞触发后台更新（MCP 经 220ms Winning Gate 延迟提交，IPC 非默认 `ConfigPath` / `ReadOnly` / 降级零触发）；`auto` 模式 HUD 彻底零 `Notice`，仅 `notify` 模式且无高优配置告警时展示 5 语本地化低优先级单行提示。覆盖 MODIFIED Requirement「并发隔离、延迟提交与非阻塞退出」。

**文件**：
- 创建：`internal/adapter/outbound/sync/update_bg_trigger.go`（复用同包 `proc_unix.go`/`proc_windows.go` 的 `configureDetachedProc` 与 `reapDetachedAsync`，实现 `port.BackgroundUpdateTrigger`，固定启动 `paths.StableBinaryPath(env)`，`NoWorkspace` 传 `--cwd=`）
- 修改：`internal/app/render_service.go`（接入 `currentVersion`、`updateStateStore`、`updateTrigger`；IPC 非默认 `ConfigPath` 同步置 `UpdateCheck=false; UpdateAutoApply=false`；Step 10 按 `IsUpdateInCooldown` 触发后台更新且 MCP 延后至 `deferredCommits`；Step 12 仅在 `mode=="notify" && !Offline && ir.Notice=="" && semver.Compare(current, latest)<0` 挂载本地化 `hud.update_available_notice`）
- 修改：`internal/adapter/inbound/cli/root.go`（`buildRenderPipeline` 注入 `Version`、`UpdateStateStore` 与 `BackgroundUpdateTrigger`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（新增 `hud.update_available_notice` 及 `doctor`/`path`/`update` 本地化文案）
- 测试：`internal/adapter/outbound/sync/update_bg_trigger_test.go`、`internal/app/render_update_test.go`

**接口**：
- 消费：T04 `semver.Compare`/`config.EffectiveNetworkPolicy`、T05 `port.UpdateStateStore`/`port.BackgroundUpdateTrigger`、T06 `app.IsUpdateInCooldown`
- 产出：
  - `sync.NewBackgroundUpdateTrigger(binPath string, env map[string]string) *BackgroundUpdateTrigger`
  - `RenderService` 完整热路径更新触发与 `notify` 低优先级 `Notice` 行为

- [ ] **步骤 1：写失败测试**

  1. `TestBackgroundUpdateTrigger_DetachedArgvAndNoWorkspaceCWD`（`update_bg_trigger_test.go`）：用临时脚本捕获脱离进程 argv，验证输出 `update --background --cwd=`（`NoWorkspace=true`）、保留含尾随空格 CWD、仅 `IsCLIExplicitConfig==true` 时透传 `--config`。
  2. `TestRenderService_SilentAutoNoNoticeAndNotifyLowPriorityPrecedence`（`render_update_test.go`）：
     - `update.json` 含 `latestVersion="2.0.3"`、当前 `"2.0.2"`：① `mode="auto"` → 输出无任何 Notice 行；② `mode="notify"` 正常配置 → `LayoutIR.Notice` 含本地化 `v2.0.3` 与 `agent-hud update` 且 `HudHasNotice == true`；③ `mode="notify"` 且存在 `ErrConfigRecoveredFromUndo` → 保留配置恢复告警不被更新提示覆盖；
     - 触发门控：到期且在线触发一次（MCP `PrepareRender` 丢弃未 `Commit` 时零触发、`Commit` 后才触发）；`ReadOnly=true`、离线、`dev` 构建、IPC 非默认 `ConfigPath`、或写入了 `LastAttemptUnix+NextAllowedUnix` 冷却（即使 `LastCheckUnix==0`）均零触发；5 语词典键完整非空。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestBackgroundUpdateTrigger|TestRenderService_SilentAutoNoNotice' ./internal/adapter/outbound/sync ./internal/app`
  预期：失败——缺少 `BackgroundUpdateTrigger` 与 `RenderService` 更新触发/Notice 逻辑。

- [ ] **步骤 3：最小实现**

  1. 创建 `internal/adapter/outbound/sync/update_bg_trigger.go`。
  2. 在 `internal/app/render_service.go` 挂载无锁 `update.json` 读取（含 mtime+size 轻量缓存）、Step 10 触发门控与 Step 12 `notify` 低优 Notice；在 `cli/root.go` `buildRenderPipeline` 完成装配。
  3. 同步在 5 个 `internal/adapter/outbound/i18n/locales/*.json` 补齐 `hud.update_available_notice` 等新键。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestBackgroundUpdateTrigger|TestRenderService_SilentAutoNoNotice|TestI18n' ./internal/adapter/outbound/sync ./internal/app ./internal/adapter/outbound/i18n && CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T07): add detached hot-path update trigger, notify-only HUD notice, and 5-locale strings"`

红转绿记录：[执行时填写]

---

### 任务 8：`agent-hud doctor [--fix]` 只读 PATH/更新诊断与 `path.symlink` 保守自愈

**交付与验证**：扩展 `DoctorService.Diagnose` 在严格零网络、零写盘前提下报告精确受管 PATH 状态与 `<CacheDir>/sync-state/update.json` 缓存摘要（`DoctorReport.Update`）；扩展 `RepairService.Repair` 增加独立 `id = "path.symlink"` 修复动作（经 `PathConfigurator.RepairManagedSymlinkIfOwned` 仅在已登记且未 opt-out 且 `stableExists` 时保守重建缺失/断链软链，绝不改 rc/注册表），并接入 T03 的四锁 `SweepOrphans`。覆盖 MODIFIED Requirement「环境诊断与安全自愈（`agent-hud doctor [--fix]`）」。

**文件**：
- 修改：`internal/app/doctor_service.go`（注入可选 `port.UpdateStateStore`，构建脱敏只读 `DoctorReport.Update`）
- 修改：`internal/app/repair_service.go`（注入可选 `port.PathConfigurator`，新增独立 `RepairAction{ID: "path.symlink"}` 与 `verifyPostConditions` 校验）
- 修改：`internal/app/lifecycle_redact.go`（`RedactDoctorReport` 调用 `RedactUpdateCheck`）
- 修改：`internal/adapter/inbound/cli/root.go`（装配 `DoctorService`/`RepairService` 新依赖，补齐 `doctor` 文本模式的 PATH 软链/配置与更新缓存摘要行）
- 测试：`internal/adapter/inbound/cli/doctor_binary_cli_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`

**接口**：
- 消费：T01 `port.PathConfigurator.{InspectPath,RepairManagedSymlinkIfOwned}`、T03 四锁 `SweepOrphans`、T05 `port.UpdateStateStore.LoadState`/`port.UpdateCheck`
- 产出：`DoctorReport.Update` 只读诊断与 `RepairAction` `id="path.symlink"` 契约

- [ ] **步骤 1：写失败测试**

  1. `TestCLIDoctor_ZeroNetworkUpdateSummaryAndManagedPathStatus`（`doctor_binary_cli_test.go`）：预置 `<CacheDir>/sync-state/update.json` 与被删除的已登记软链，执行 `agent-hud doctor --json` → 断言零网络零写盘、输出 `binary.managedSymlinkStatus == "missing"`、`update.latestVersion == "2.0.3"`、`update.updateAvailable == true`、无锁文件或目录创建。
  2. `TestCLIDoctorFix_RepairsRegisteredBrokenSymlinkAndSkipsUnregisteredOrForeign`（`doctor_fix_cli_test.go`）：① 已登记 `.agent-hud-path-managed.json` 且软链缺失时 `doctor --fix --json` 产出 `actions` 含 `id == "path.symlink", status == "fixed"` 且 `postReport.binary.managedSymlinkStatus == "ok"`，同时不改动 `~/.zshrc`；② 未登记（或 `AGENT_HUD_NO_MODIFY_PATH=1`）或软链位置被第三方常规文件占坑时产出 `status == "skipped"` 且第三方文件原样保留；③ 同步清扫过期 `.stage-*` 与未锁定 `.agent-hud.old.*.exe`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -count=1 -run 'TestCLIDoctor_ZeroNetworkUpdateSummary|TestCLIDoctorFix_RepairsRegisteredBrokenSymlink' ./internal/adapter/inbound/cli`
  预期：失败——`DoctorReport.Update` 为空且 `RepairReport.Actions` 无 `path.symlink`。

- [ ] **步骤 3：最小实现**

  1. 更新 `internal/app/doctor_service.go` 与 `internal/app/lifecycle_redact.go` 输出只读脱敏 `DoctorReport.Update`。
  2. 更新 `internal/app/repair_service.go` 新增 `id = "path.symlink"` 动作并补齐 `verifyPostConditions`。
  3. 在 `internal/adapter/inbound/cli/root.go` 完成依赖装配与文本展示输出。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -count=1 -run 'TestCLIDoctor|TestDoctor' ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go vet ./... && go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T08): add read-only PATH/update doctor diagnostics and path.symlink conservative repair"`

红转绿记录：[执行时填写]

---

### 任务 9：发布同步校验（`bump-version.py`）、`SKILL.md`、`SECURITY.md`、5 语 `README*.md` 与跨平台构建门禁

**交付与验证**：补齐 `scripts/bump-version.py --verify-sync` 对 `cli/root.go` 与 `mcp/server.go` 的版本号一致性校验；同步更新 `skills/agent-hud/SKILL.md`、`SECURITY.md` 与 5 语 `README*.md`（覆盖三平台安装/自动 PATH/`--no-modify-path`/`agent-hud path`/`agent-hud update` 与 `update` 配置）；验证根包内嵌违禁词门禁（`pi_embed_arch_test.go`）、插件清单校验与三平台 `CGO_ENABLED=0` 静态构建。覆盖成功标准 4。

**文件**：
- 修改：`scripts/bump-version.py`（`verify_sync` 补齐 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go` 版本一致性校验）
- 修改：`scripts/release_scripts_test.py`（补齐 `cli/root.go` 或 `mcp/server.go` 版本漂移时 `--verify-sync` 失败的回归测试）
- 修改：`skills/agent-hud/SKILL.md`（新增 `/agent-hud` 对应的 `agent-hud update` 与 `agent-hud path` 指引，遵守 `pi_embed_arch_test.go` 违禁词规则）
- 修改：`SECURITY.md`（补充自更新官方 5 主机 HTTPS 白名单 `checksums.txt` 信任锚点、归档镜像双重校验、Windows rename-aside 与三态 PATH 安全红线）
- 修改：`README.md`、`README.zh-CN.md`、`README.zh-TW.md`、`README.ja.md`、`README.ko.md`（更新 Linux/macOS/Windows 安装指引含 `scripts/install.ps1`、自动 PATH 接入与 `--no-modify-path`、`agent-hud path`、`agent-hud update` 与 `update.mode` / `update.checkIntervalHours`）
- 测试：`scripts/release_scripts_test.py`、`pi_embed_arch_test.go`、`internal/adapter/inbound/cli/codex_manifest_test.go`

**接口**：
- 消费：T01–T08 全部 CLI 契约、配置键与脚本入口
- 产出：全仓版本同步守卫、更新后的 5 语文档/安全说明/内嵌 Skill 及三平台 `CGO_ENABLED=0` 构建绿灯

- [ ] **步骤 1：写失败测试**

  在 `scripts/release_scripts_test.py` 新增 `test_verify_sync_catches_go_version_drift`：在临时克隆仓中将 `internal/adapter/inbound/cli/root.go` 或 `internal/adapter/inbound/mcp/server.go` 的默认版本改为 `"0.0.1"`，运行 `bump-version.py --verify-sync` → 断言返回非零并指明漂移文件。

- [ ] **步骤 2：确认有效红**

  运行：`python3 -m unittest scripts.release_scripts_test -k test_verify_sync_catches_go_version_drift`
  预期：断言失败——当前 `--verify-sync` 未校验 `cli/root.go` 与 `mcp/server.go`，返回退出码 `0`。

- [ ] **步骤 3：最小实现**

  1. 更新 `scripts/bump-version.py` `verify_sync()` 纳入 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go`。
  2. 同步更新 `skills/agent-hud/SKILL.md`、`SECURITY.md` 与 5 语 `README*.md`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`python3 scripts/release_scripts_test.py && go test -count=1 . ./internal ./internal/adapter/inbound/cli -run 'TestPiEmbed|TestASTArchitectureBoundaries|TestCodex' && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./cmd/agent-hud && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/agent-hud && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/agent-hud && rm -f agent-hud agent-hud.exe && CGO_ENABLED=0 go vet ./...`
  预期：全部通过，且零新增编译产物残留。

- [ ] **步骤 5：提交**

  `git commit -m "docs(T09): sync release verify-sync, SKILL.md, SECURITY.md, and 5-locale READMEs"`

红转绿记录：[执行时填写]

## 执行记录
