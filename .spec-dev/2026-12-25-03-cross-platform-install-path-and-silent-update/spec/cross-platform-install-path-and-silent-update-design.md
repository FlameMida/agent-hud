# 跨平台安装路径接入与静默自动更新（cross-platform-install-path-and-silent-update）设计

## 目标与成功标准

> 原始需求：路线图子项目 `#2` — `.spec-dev/roadmaps/2026-12-25-01-agent-hud-v2-polish-and-distribution.md`（覆盖原始需求 `#1`「二进制文件安装位置和环境变量(安装后需要能直接通过命令行/终端启动二进制，需要关注linux/mac/windows的情况)」与 `#2`「自动更新、更新检查机制，做到静默更新」）。

在保留 `<DataDir>/bin/agent-hud[.exe]` 作为唯一权威二进制与锁目录的前提下，为 Linux、macOS 与 Windows 提供统一、安全、可逆的终端直启 `PATH` 接入机制（显式以 `ADR-0013` 取代 `ADR-0012` 中「永不修改 shell rc 或 `~/.local/bin`」的旧限制），并建立热路径零同步网络、Fail-Closed 离线优先、官方 `checksums.txt` 锚定校验、Windows 运行中文件可安全替换且带受管资产保守联动的静默自动更新子系统。

**成功标准**：
1. 跨平台终端直启 `PATH` 接入：在 Linux、macOS 与 Windows 上通过 `scripts/install.sh`、`scripts/install.ps1`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard` 或 `agent-hud path install` 安装后，终端可直接执行 `agent-hud`（Linux `~/.local/bin` 已在 `PATH` 时零改 rc 且当前终端即生效；macOS/其余 Shell 自动写入幂等受管标记块；Windows 自动写入用户级 `HKCU\Environment\Path` 并广播 `WM_SETTINGCHANGE`，无需管理员权限）；全部正向安装/接入入口支持 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 跳过，严格三态保护第三方文件与符号链接 rc，并在 `agent-hud uninstall --apply --purge-binary` 或 `agent-hud path uninstall` 时按归属可逆清理且不留悬空软链。
2. 静默自动更新与检查机制：热路径（`render`/`daemon`/`mcp`）保持严格零同步网络与既有退出码/截止红线，按 `update.mode`（默认 `"auto"`，支持 `"notify"`/`"off"`）与 `update.checkIntervalHours`（默认 `24`）通过脱离短进程与 `<CacheDir>/sync-state/update.flock` 单飞退避自动检查更新；官方 GitHub `releases/latest` 302 与 `checksums.txt`（精确官方 HTTPS 主机白名单）作信任锚点，大体积归档支持 `AGENT_HUD_MIRRORS` 镜像回退并强制归档 + 二进制双重 SHA-256 与 `--version` 校验；严格沿五锁无环序（`L1a → L1b → L2 → update.flock → bin/agent-hud.lock`）同目录复制重验后原子提交（Windows 采用同目录 rename-aside `.agent-hud.old.<ts>.<pid>.<seq>.exe` 并支持失败回滚与延迟清理，`InstallToStable` 同步复用该机制）。
3. 后置联动与静默体验：新二进制原子落盘释放全部锁后，由**新二进制**执行有界保守后置同步（仅对已受管项刷新 `SKILL.md`、`<DataDir>/pi-package/`、已登记 POSIX 受管软链、清理未锁定 `.old` 文件，并经 `ShutdownIfOutdated` 严禁降级地优雅停止旧版 Companion Daemon）；`auto` 模式下 HUD 彻底零提示，仅在 `notify` 模式且无高优配置警告时于 `LayoutIR.Notice` 展示低优先级更新提示；提供 `agent-hud update` 与 `doctor` 只读更新/PATH 诊断。
4. 契约、文档与测试完整性：严格满足 `CGO_ENABLED=0` 零新增第三方依赖、`internal/arch_test.go` 六边形单向依赖与无 `func init()`、5 语 `internal/adapter/outbound/i18n/locales/*.json` 与 5 语 `README*.md`、`skills/agent-hud/SKILL.md`、`SECURITY.md` 与 `schemas/config.schema.json` 同步更新，以及跨平台单测与既有契约测试迁移全绿（含 `init_cli_test.go:346-404` 旧 `ADR-0012` 只读 rc 断言迁移）。

## 非目标

- 不引入包管理器分发（如 Homebrew formula、Winget/Scoop manifest、npm publish）或在线 `curl | sh` 拉取未校验动态脚本。
- 不在 Release 流水线引入 GPG/cosign/Ed25519 发布签名密钥运维（按已确认信任模型，以官方 GitHub HTTPS `checksums.txt` 为校验锚点）。
- 不修改系统级目录（如 `/usr/local/bin`、`/etc/profile`、Windows `HKLM`）或要求 root/Administrator 提权。
- 不在热路径发起同步网络请求，不引入常驻后台更新守护进程，不自动强制杀掉运行中的 Codex MCP stdio 子进程或终端内活跃 Agent CLI。
- 不支持自动降级或跟踪 pre-release 预发布渠道（仅跟踪稳定正式版，且绝不覆盖源码仓或无归属第三方二进制）。
- **不可接受结果**：静默更新或 PATH 配置不得覆盖第三方二进制/软链/符号链接 shell rc、不得降低 Windows `HKCU\Environment\Path` 的 `REG_EXPAND_SZ` 类型或误删用户既有条目、不得在镜像篡改或官方不可达时绕过 SHA-256 校验、不得违反四锁无环顺序或产生卸载锁自冲突/恢复漂移死锁、不得引发热路径无限拉起风暴、不得阻断 `render`/`hook` 恒返回退出码 `0`。

## 关键决策

- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md)（取代 ADR-0012）权威二进制留守 `<DataDir>/bin` + 分平台受管 `PATH` 接入与可逆清理**（用户明确决定）：完整保留 `ADR-0012` 中无头 `--json` 引擎、单源受管 `SKILL.md`、四锁无环屏障、刷盘可验证关停与两阶段可恢复卸载契约，**显式取代**其中「稳定二进制仅靠只读 `PATH` 指引、永不修改 `~/.local/bin` 或 shell rc」的条款。Linux/macOS 在 `~/.local/bin/agent-hud` 维护受管软链（仅在 `~/.local/bin` 不在 `PATH` 时以幂等受管标记块写入用户 shell rc），Windows 将 `<DataDir>\bin` 写入用户级 `HKCU\Environment\Path` 并广播 `WM_SETTINGCHANGE`。全部 PATH 变更由唯一 Go `PathManager` 实现（`internal/port.PathConfigurator`），写入 `<DataDir>/bin/.agent-hud-path-managed.json`（`0600`）记录精确归属，不改动既有 `.agent-hud-managed.json`（Schema v1）以保持与 `ensure-binary.{sh,ps1}` 100% 互操作。
- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 默认 `update.mode = "auto"` 三阶段静默自更新与官方 `checksums.txt` 信任锚点**（用户明确决定）：配置新增全局顶层 `update` 节（`mode`: `"auto"` | `"notify"` | `"off"`，默认 `"auto"`；`checkIntervalHours`: `1..168`，默认 `24`；禁止置于 `hostOverrides`，工作区 `.agent-hud.jsonc` 仅允许单调收紧 `mode` 且不可缩短全局生效基线间隔，全局 `behavior.offline = true` 时工作区设 `update.mode = "auto"|"notify"` 亦剥离并产出 `SecurityWarning`；接入 Fail-Closed `EffectiveNetworkPolicy`，IPC 非默认 `ConfigPath` 同步强制置 `UpdateCheck = false; UpdateAutoApply = false`）。版本发现采用官方 `https://github.com/FlameMida/agent-hud/releases/latest` 无自动跳转 HTTPS 探测拿严格 `^v[0-9]+\.[0-9]+\.[0-9]+$` tag，`checksums.txt` 仅允许官方精确白名单 HTTPS 主机；大体积平台归档支持 `AGENT_HUD_MIRRORS` 回退并强制每跳 `https://`，严格通过官方归档 SHA-256 + 解压后二进制 SHA-256 + 暂存二进制 `--version` 三重校验。
- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 三阶段无环锁提交、Windows rename-aside 与新二进制保守后置联动**（用户明确决定 + 架构细化）：① Stage 1 持 `L2 (LOCK_SH) → sync-state/update.flock (LOCK_EX)` 完成版本发现、下载、解压与三重校验至 `<CacheDir>/update-stage/`，释放锁；② Stage 2 由 `BinaryManager.CommitStagedBinary` 按严格无环序一次性持 `L1a (LOCK_SH) → L1b (LOCK_SH) → L2 (LOCK_SH) → sync-state/update.flock (LOCK_EX) → bin/agent-hud.lock`，锁内重验源码仓拒绝、`.agent-hud-managed.json` 摘要归属、`<stableBin> --version` 严格小于目标版与暂存文件 SHA-256，流式复制到同目录 `.agent-hud.tmp.<pid><ns>[.exe]`（消除跨盘 `EXDEV`）重验 SHA-256 后原子替换（Windows rename-aside 至 `.agent-hud.old.<ts>.<pid>.<seq>.exe`，移入失败即回滚 `.old`；`InstallToStable` 同步复用同一 rename-aside 实现），原子写 `.agent-hud-managed.json` 与 `update.json`（写 `update.json` 失败不回滚已替换二进制），删除暂存文件并逆序释放全部 5 锁；③ Stage 3 由**新二进制**执行有界（10s）非致命 `agent-hud update --post-apply --from-version <old> --json`，保守同步受管 `SKILL.md`、`<DataDir>/pi-package/`、已登记 POSIX 受管软链、清理未锁定 `.old` 文件，并经 `ShutdownIfOutdated` 优雅停机旧版 Daemon。`auto` 模式下 HUD 零 `Notice` 打扰；仅 `notify` 模式且无高优配置警告时在 `LayoutIR.Notice` 展示低优先级更新提示。
- **[代理选择] `paths.DataDir(env)` 统一兼容 `AGENT_HUD_DATA_DIR`**：对齐 `scripts/ensure-binary.{sh,ps1}` 既有优先级（`AGENT_HUD_DATA_DIR` > `XDG_DATA_HOME/agent-hud` > Windows `%LOCALAPPDATA%\agent-hud\data` / POSIX `~/.local/share/agent-hud`），并同步至 `adapters/pi/binary.ts`。
- **[代理选择] `ensure-binary.{sh,ps1}` 维持纯获取原语，用户入口统一委托 Go `PathManager`**：保持 `scripts/ensure-binary.{sh,ps1}` 仅向 stdout 输出路径且零 `$HOME` 副作用；升级 `scripts/install.sh`（支持 `--no-modify-path` 与 `--wire <host>` 任意顺序）并新增对称 `scripts/install.ps1`（同时支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`），下载后调用 `"$BIN_PATH" path install`（返回退出码 `1` 属真实 I/O 错误时打印告警与手工指引并退出 `1`；`0` 涵盖成功/幂等/opt-out/三态跳过）；`agent-hud setup [--no-modify-path]` 与 `agent-hud config --wizard [--no-modify-path]` 完成向导保存时持 `L1a (LOCK_SH)` 事务锁依次执行 `InstallToStable`（即便 `len(selectedHosts) == 0` 也执行，`.test` 跳过）→ `PathConfigurator.InstallPath`（硬 I/O 错误作非致命告警记录，不中断配置保存与宿主接线；退出 `AltScreen` 后向 stdout 输出摘要与 `pathGuidance`）→ 保存配置 → 绑定所选宿主。`AGENT_HUD_NO_MODIFY_PATH=1` 仅抑制正向接入与自动修复，绝不阻断显式 `path uninstall` 或 `uninstall --purge-binary`。
- **[代理选择] 共享纯领域 SemVer 模块与 `bump-version.py --verify-sync` 补齐**：在 `internal/domain/semver` 提供纯 Go 零依赖 SemVer 2.0.0 严格解析与比较器（供 `update` 与 `daemon/shutdown.go` 复用），并将 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go` 纳入 `scripts/bump-version.py --verify-sync` 校验清单；更新失败退避阶梯采用 `[300, 900, 3600, 14400]` 秒（5m/15m/1h/4h）。

## 冻结接口与 JSON 契约

### 1. JSON 公共契约

所有新增与扩展 DTO 均经既有递归输出脱敏投影处理（路径 `RedactPathSensitive`，自由文本 `RedactText`）；全部切片字段空时显式序列化为 `[]`（无 `null`）；诊断布尔字段无 `omitempty`；参数错（退出码 `2`）且传 `--json` 时仅向 stdout 输出单行 `{"ok":false,"errorCode":"invalid_args","error":"..."}` 且 stderr 为空。

### 2. CLI 命令与优先级决策表

- **`agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`**
  - 参数校验（退出码 `2`）：缺子动作、未知子动作、未知 flag、多余位置参数，或 `--no-modify-path` 与 `status`/`uninstall` 并传。
  - `status`：纯只读无锁，返回 `port.PathConfigReport`（`action` 为 `"configured"|"already_in_path"|"missing"`，退出码 `0`）。
  - `install`：未跳过时若稳定二进制缺失，fail-closed 返回 `ok=false, action="failed", reason="stable_binary_missing"`（退出码 `1`，不创建软链/不写注册表）；已就位时幂等接入，返回退出码 `0`（`installed`/`up_to_date`/`already_in_path`/`skipped`[含 `opt_out`/`skipped_foreign`/`skipped_symlink`/`skipped_corrupt_marker`]）或 `1`（硬 I/O 错误或 `ErrUninstallInProgress`）。
  - `uninstall`：不受 `AGENT_HUD_NO_MODIFY_PATH=1` 阻断，按归属可逆清理，返回退出码 `0`（`removed`/`skipped`/`manual_required`）或 `1`（硬 I/O 错误或 `ErrUninstallInProgress`）。
- **`agent-hud update [--check] [--force] [--background] [--post-apply] [--from-version <v>] [--offline] [--config <path>] [--cwd <dir>] [--json]`**
  - **参数互斥（退出码 `2`）**：`--post-apply` 与 `--check`/`--background`/`--force`/`--offline` 互斥；`--from-version` 脱离 `--post-apply` 单独传入非法；`--background` 与 `--force`/`--check` 互斥；未知 flag 或多余位置参数非法。
  - **统一冷却判定公式**（热路径 `RenderService` 与 `UpdateService` 规则 4 共用）：
    - 退避期（`failureCount > 0`）：冷却中 ⇔ `now < nextAllowedUnix`。
    - 正常期（`failureCount == 0`）：令 `anchor = max(lastCheckUnix, lastAttemptUnix)`；若 `anchor > 0` 且 `nextAllowedUnix > 0`，冷却中 ⇔ `now < min(nextAllowedUnix, anchor + interval)`；若 `anchor > 0` 且 `nextAllowedUnix == 0`，冷却中 ⇔ `now < anchor + interval`；若 `anchor == 0 && nextAllowedUnix > 0`，冷却中 ⇔ `now < nextAllowedUnix`；若 `anchor == 0 && nextAllowedUnix == 0`，立即到期。
  - **严格优先级决策表**：
    - **规则 0（最高优先，`--post-apply` 本地分流，零网络）**：直接跳过离线策略与 `update.flock`，依次执行 5 项本地受控保守联动（每项自行按既定顺序取 `L1a`/`L1b`/`L2` 共享锁防卸载并发），返回 `action="post_applied"`、`postApplyActions`（非致命告警项记 `status="failed"|"skipped"` 仍返 `ok=true` 与退出码 `0`；仅遇 `ErrUninstallInProgress` 返 `ok=false, action="failed", reason="uninstall_in_progress"` 退出码 `1`）。
    - **规则 1（离线与配置异常 Fail-Closed，零网络，`--force` 不可绕过）**：`--offline` / `AGENT_HUD_OFFLINE=1` / `behavior.offline=true` / 配置加载校验失败 → 返回 `ok=true, offline=true, action="skipped", reason="offline"`，退出码 `0`。
    - **规则 2（卸载锁占用）**：获取 `L2` 或 Stage 2 获取 `L1a`/`L1b` 遇 `ErrUninstallInProgress` → 返回 `action="failed", reason="uninstall_in_progress"`（前台返 `ok=false` 退出码 `1`，`--background` 下静默退出码 `0`）。
    - **规则 3（同缓存域单飞锁忙）**：`<CacheDir>/sync-state/update.flock` 已被他进程持有 → 非阻塞返回 `ok=true, action="skipped", reason="already_running"`，退出码 `0`。
    - **规则 4（`--background` 后台模式，持 `update.flock` 后锁内重评配置）**：
      1. `update.mode == "off"` → 零网络，保留既有 `lastCheckUnix`/`lastSuccessUnix`/`nextAllowedUnix`/`latestVersion`，仅更新 `lastAttemptUnix`/`lastAction`/`lastReason`，返 `skipped (disabled)` 退出码 `0`；
      2. 命中上述统一冷却/退避公式 → 零网络，返 `ok=true, action="skipped", reason="cooldown|backoff"` 退出码 `0`；
      3. `dev`/非 SemVer 构建，或 `BinaryInstaller.CheckUpdateEligibility(env)` 返回 `repo_overlap`/`unmanaged_binary` → 零网络，写入 `lastAttemptUnix = now`、`nextAllowedUnix = now + interval`、`failureCount = 0`（保持 `lastCheckUnix` 不变防误报已联网检查，且彻底杜绝热路径拉起风暴），返 `ok=true, action="skipped", reason="dev_build|repo_overlap|unmanaged_binary"` 退出码 `0`；
      4. `update.mode == "notify"` → 仅探测官方 `releases/latest`：成功写 `lastCheckUnix = lastAttemptUnix = lastSuccessUnix = now`、`failureCount = 0`、`nextAllowedUnix = now + interval` 并返 `update_available`/`up_to_date` 退出码 `0`；失败写 `lastAttemptUnix = now` 并按 `[300, 900, 3600, 14400]`s 写退避并返 `ok=false, action="failed"` 退出码 `1`；
      5. `update.mode == "auto"` → 执行完整三阶段升级，成功/最新返 `updated`/`up_to_date` 退出码 `0`，失败写 `lastAttemptUnix = now` 并按 `[300, 900, 3600, 14400]`s 写退避并返 `ok=false, action="failed"` 退出码 `1`。
    - **规则 5（前台显式 `--check`）**：无视 `update.mode` 与冷却/退避，直接探测官方 `releases/latest`：
      - 成功：更新 `update.json`（刷新 `latestVersion`/`lastCheckUnix`/`lastAttemptUnix`/`lastSuccessUnix`/`nextAllowedUnix=now+interval`、`failureCount=0`）；若当前版本为非 SemVer/`dev`，返回 `ok=true, action="skipped", reason="dev_build", latestVersion=<latest>, updateAvailable=false` 退出码 `0`；否则按 SemVer 返回 `update_available` 或 `up_to_date` 退出码 `0`；
      - 失败：返 `ok=false, action="failed"` 退出码 `1`，**不递增 `failureCount` 亦不污染后台退避窗口**。
    - **规则 6（前台显式 `agent-hud update`，无 `--background`/`--check`/`--post-apply`）**：
      - `update.mode == "off"` 且未传 `--force` → 零网络，返 `ok=true, action="skipped", reason="disabled"`（提示传 `--force` 显式升级）退出码 `0`；传 `--force` 时越过 `mode="off"` 继续；
      - `update.mode == "notify"` 或 `"auto"` → 用户显式请求升级，直接越过 `notify` 限制与冷却/退避执行升级；
      - `dev`/非 SemVer 构建，或 `BinaryInstaller.CheckUpdateEligibility(env)` 返回 `repo_overlap`/`unmanaged_binary` → 零网络 fail-closed 拒覆盖，返 `ok=false, action="failed", reason="dev_build|repo_overlap|unmanaged_binary"` 退出码 `1`（`--force` 不可绕过）；
      - 成功升级或已是最新返 `updated`/`up_to_date` 退出码 `0`，网络/白名单/校验/提交失败返 `ok=false, action="failed"` 退出码 `1`。

### 3. 冻结 DTO 结构定义（`internal/port/inbound.go` & `internal/port/outbound.go`）

- **`port.BinaryStatus` 新增字段**（保留全部既有字段）：
  - `PathEffective bool` (`json:"pathEffective"`)
  - `ManagedSymlinkPath string` (`json:"managedSymlinkPath,omitempty"`)
  - `ManagedSymlinkStatus string` (`json:"managedSymlinkStatus,omitempty"`) — `"ok"|"missing"|"broken"|"foreign"|"not_applicable"`
  - `PathConfigManaged bool` (`json:"pathConfigManaged"`)
  - `PathConfigStatus string` (`json:"pathConfigStatus,omitempty"`) — `"configured"|"already_in_path"|"missing"|"skipped_foreign"|"skipped_symlink"|"skipped_corrupt_marker"|"opt_out"`
  - `PathConfigTargets []string` (`json:"pathConfigTargets"`)
- **`port.BinaryInstallResult` 新增字段**：
  - `PathResult *PathConfigReport` (`json:"pathResult,omitempty"`)
- **`port.PathConfigReport`**：
  `{ok, operation ("status"|"install"|"uninstall"), action ("configured"|"missing"|"installed"|"up_to_date"|"already_in_path"|"removed"|"skipped"|"manual_required"|"failed"), reason?, error?, goos, shell, stablePath, symlinkPath?, symlinkAction?, rcAction?, rcFiles[], windowsPathAction?, windowsUserPath?, broadcastSent, reloadRequired, pathGuidance?, preservedPaths[], manualFollowups[]}`。
- **`port.UpdateState`（`<CacheDir>/sync-state/update.json`，`0600`）**：
  `{schemaVersion (1), lastCheckUnix, lastAttemptUnix, lastSuccessUnix, nextAllowedUnix, failureCount, currentVersion, latestVersion?, lastInstalledVersion?, lastAction?, lastReason?, lastError?, postApplyWarnings[]}`。
- **`port.UpdateCheck`（新增至 `port.DoctorReport` 字段 `Update *UpdateCheck` `json:"update,omitempty"`）**：
  `{mode, offline, currentVersion, latestVersion?, updateAvailable, lastCheckUnix, nextAllowedUnix, lastAction?, lastReason?, lastError?}`。
- **`port.PostApplyAction`（对齐 `RepairAction`）**：
  `{id ("windows.old_cleanup"|"path.symlink"|"pi.package"|"host.<h>.skill"|"daemon.recycle"|"post_apply.exec"), target?, status ("fixed"|"skipped"|"failed"), message?}`。
- **`port.UpdateReport`**：
  `{ok, offline, mode, action ("updated"|"up_to_date"|"update_available"|"post_applied"|"skipped"|"failed"), reason?, errorCode?, error?, currentVersion, previousVersion?, latestVersion?, updateAvailable, binaryPath?, downloadSource? ("official"|"mirror"), nextAllowedUnix, postApplyActions[]}`。
- **`port.UninstallJournalTargets` 新增向后兼容字段**（经 `redactUninstallJournal` 脱敏，兼容旧版无此字段的 v1 日志）：
  `ManagedSymlinkPath string`, `ManagedRCFiles []string`, `ManagedWindowsPathEntry string`, `ManagedWindowsPathOwned bool`, `UpdateStageDir string`。

### 4. 冻结出站与入站端口签名（严守 `internal/arch_test.go`）

- `port.PathConfigurator`：
  - `InspectPath(env map[string]string) PathConfigReport`
  - `InstallPath(ctx context.Context, env map[string]string, opts PathInstallOptions) (PathConfigReport, error)`（`PathInstallOptions{NoModifyPath bool}`）
  - `RepairManagedSymlinkIfOwned(ctx context.Context, env map[string]string) (PathConfigReport, error)`（仅读 `.agent-hud-path-managed.json` 确认已登记受管软链且未设 `AGENT_HUD_NO_MODIFY_PATH=1` 时修复缺失/断链软链，绝不写 rc/注册表/新建未登记接入）
  - `UninstallPath(ctx context.Context, env map[string]string) (PathConfigReport, error)`
  - `UninstallPathForUninstall(env map[string]string, opts PathUninstallOptions) (PathConfigReport, error)`（`PathUninstallOptions{DataLease DataExclusiveLease, FrozenTargets *UninstallJournalTargets}`，校验租约且绝不重取锁）
- `port.BinaryInstaller` 扩展：
  - `CheckUpdateEligibility(env map[string]string) (reason string, ok bool)`（只读零网络检查非源码仓且 `<DataDir>/bin/agent-hud[.exe]` 存在并与 `.agent-hud-managed.json` SHA-256 一致，否则返 `"repo_overlap"` 或 `"unmanaged_binary"`）
  - `CommitStagedBinary(ctx context.Context, req BinaryCommitRequest) (BinaryCommitResult, error)`，其中 `BinaryCommitRequest{StagedPath, ExpectedSHA256, TargetVersion string, Env map[string]string, AcquireUpdateLock func() (unlock func(), acquired bool, err error), OnCommitted func() error}`，`BinaryCommitResult{Action, Reason, PreviousVersion, StablePath string, StateSaveErr error}`。
  - `CleanupStaleOldBinaries(env map[string]string) ([]string, error)`（若 `<DataDir>/bin` 为已存在非符号链接目录，持 `L1a (LOCK_SH) → L1b (LOCK_SH)` → `bin/agent-hud.lock` [50ms 忙则跳过] 清理已满足条件的 `.old` 文件）。
- `port.ReleaseFetcher`：
  - `ResolveLatestTag(ctx context.Context) (string, error)`
  - `FetchChecksums(ctx context.Context, tag string) (map[string]string, error)`
  - `DownloadArchive(ctx context.Context, req ArchiveDownloadRequest) (downloadSource string, sha256Hex string, err error)`，其中 `ArchiveDownloadRequest{Tag, Version, GOOS, GOARCH, AssetName, ExpectedSHA256 string, Mirrors []string, MirrorFirst bool, DstPath string}`（在候选源循环内逐源比对 `ExpectedSHA256`，任一源网络错误或摘要失配即删除 `DstPath` 并自动切下一候选源，仅完全匹配方返回成功）。
- `port.UpdateStateStore`：`TryLock() (unlock func(), acquired bool, err error)`、`LoadState() (UpdateState, bool)`、`SaveState(state UpdateState) error`、`StageDir() string`。
- `port.BackgroundUpdateTrigger`：`TriggerUpdate(req BackgroundUpdateRequest) error`（`BackgroundUpdateRequest{ConfigPath string, IsCLIExplicitConfig bool, CWD string, NoWorkspace bool}`，固定启动 `paths.StableBinaryPath(env)`，`NoWorkspace==true` 时传 `--cwd=`）。
- `port.ManagedAssetReconciler`：`EnsureManagedPiPackageIfOwned() (PostApplyAction, error)`（由 `JSONSettingsStore` 实现并复用既有 `EnsureManagedSkillOnly(host)`）。
- `port.PathUseCase` 与 `port.UpdateUseCase` 入站端口分别服务 `agent-hud path` 与 `agent-hud update`。

## 参与者与适用行为

| 参与者 | 入口 | 核心行为 | 失败/保护路径 |
|---|---|---|---|
| 终端用户（Linux/macOS/Windows） | `scripts/install.sh`、`scripts/install.ps1`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard`、`agent-hud path`、`agent-hud update` | 安装二进制、自动接入 `PATH` 直启、手动检查/执行更新、按需 `--no-modify-path` 跳过或卸载撤销 | 第三方冲突保守跳过给指引；源码仓/非受管/缺失二进制拒写；`init`/`setup` 下 PATH 硬 I/O 错作非致命告警；卸载可逆清理 |
| 热路径宿主进程（Claude/Agy `render`、Pi `daemon`、Codex `mcp`） | `RenderService` Step 10（`mcp` 经 220ms Winning Gate 延迟提交） | 无锁读 `<CacheDir>/sync-state/update.json`，按统一冷却公式到期且 `UpdateCheck==true` 且非 `dev` 构建时非阻塞脱离拉起 `agent-hud update --background`；`notify` 模式无高优告警时挂载低优 `Notice` | 零同步网络、`render`/`hook` 恒返 `0`；配置异常或 IPC 非默认 `ConfigPath` Fail-Closed 禁触发；非受管/源码仓后台写 `LastAttemptUnix`+`NextAllowedUnix` 防风暴 |
| 后台脱离更新短进程 | `agent-hud update --background` → 新二进制 `agent-hud update --post-apply --json` | 单飞锁内检查/下载/三重校验/五锁无环原子提交（Windows rename-aside）→ 新二进制保守联动 Skill/Pi 包/软链/旧 Daemon | 遇 `uninstall` 排他锁立即退出清理暂存；任何校验/网络失败写退避状态且零污染现役二进制 |
| 卸载引擎 | `agent-hud uninstall --plan/--apply` | 冻结受管 PATH 产物与 `update-stage`，Phase B 持四锁排他按分支顺序与映射表清理二进制、受管 PATH、`.old` 与缓存 | 第三方软链/损坏标记块/用户既有 Windows Path 条目/运行中锁定二进制与 `.old` 保守处置；硬 I/O 错保日志续接；`--resume` 绝不触发假漂移 |

## 方案设计

### 1. 跨平台 `PATH` 接入与归属协议（`PathManager`）

- **POSIX（Linux / macOS）**：
  - 受管软链固定位于 `${HOME}/.local/bin/agent-hud`（若 `HOME` 为空、`IsRepoOverlapDir(userBinDir)` 或 `userBinDir` 与 `<DataDir>/bin` 规范路径相同，跳过软链并回落 `pathGuidance`）。
  - 软链创建经同目录临时软链 + `os.Rename` 原子落盘；三态判定：指向 `<DataDir>/bin/agent-hud` → `up_to_date`；指向稳定路径的断链（在稳定二进制已就位后）→ `repaired`；常规文件或其他目标软链 → `skipped_foreign`（绝不覆写）。
  - Shell rc 仅当 `~/.local/bin` 不在当前 `PATH` 且软链已就位时写入：
    - `zsh` → `${ZDOTDIR:-$HOME}/.zshrc`
    - `bash` → `darwin` 优先 `~/.bash_profile`（若不存在且 `~/.profile` 存在用 `~/.profile`，否则新建 `~/.bash_profile`）；`linux` → `~/.bashrc`
    - `fish` → `${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/agent-hud.fish`（`dedicatedFile: true`）
    - 其余 POSIX shell → `~/.profile`
  - **受管标记块精确格式**：
    - `sh`/`bash`/`zsh`（前置并带防重复 guard）：
      ```sh
      # >>> agent-hud >>>
      case ":$PATH:" in
        *:"$HOME/.local/bin":*) ;;
        *) export PATH="$HOME/.local/bin:$PATH" ;;
      esac
      # <<< agent-hud <<<
      ```
      （若目标目录非 `$HOME/.local/bin`，使用单引号安全转义路径）。
    - `fish`（独立文件 `conf.d/agent-hud.fish`）：
      ```fish
      # >>> agent-hud >>>
      fish_add_path --path --prepend "$HOME/.local/bin"
      # <<< agent-hud <<<
      ```
      若 `agent-hud.fish` 已存在且不含配对受管标记，按 `skipped_foreign` 拒绝覆写；卸载移除标记块后若 `dedicatedFile == true` 且文件仅余空白则直接删除该文件（非独立文件 `.zshrc`/`.bashrc`/`.profile` 即使为空也保留）。
  - 写入前经 `os.Lstat` 拒绝符号链接 rc 文件（`skipped_symlink`）；单边损坏标记拒写（`skipped_corrupt_marker`）；保留原文件权限位（新建 `0644`）与换行符风格，同目录临时文件原子替换。跨 Shell 多次执行 `path install` 时，`.agent-hud-path-managed.json` 中的 `rcFiles[]` 按规范路径合并去重，绝不丢失此前写入的另一 Shell rc 记录。
- **Windows**：
  - 通过 `golang.org/x/sys/windows/registry` 经 `winEnvPathStore` 接口封装读写 `HKCU\Environment\Path`（支持非 Windows CI 全单测）。
  - 规范化比较（忽略大小写、裁剪尾随 `\`、展开 `%LOCALAPPDATA%`/`%USERPROFILE%`）去重：已存在则零写注册表并记录 `addedByAgentHUD: false`；不存在则严格保留原值类型（`REG_EXPAND_SZ` 绝不降级为 `REG_SZ`，不存在时新建 `REG_EXPAND_SZ`）追加 `<DataDir>\bin`，记录 `addedByAgentHUD: true`，并经 `user32.dll` `SendMessageTimeoutW(HWND_BROADCAST, WM_SETTINGCHANGE, 0, "Environment", SMTO_ABORTIFHUNG, 2000ms)` 广播刷新（超时仅记 `broadcastSent=false`，非致命）。
- **归属元数据、锁序与 `pathGuidance` 规则**：
  - `<DataDir>/bin/.agent-hud-path-managed.json`（`0600`，`schemaVersion: 1`）记录 `goos`、`symlinkPath`、`symlinkTarget`、`rcFiles[]`（`path`, `shell`, `dirEntry`, `dedicatedFile`）、`windowsUserPath`（`entry`, `addedByAgentHUD`）与 `updatedAtUnix`。独立 `InstallPath`/`RepairManagedSymlinkIfOwned`/`UninstallPath` 持 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud.lock`；卸载内部经 `UninstallPathForUninstall` 校验既有 `DataExclusiveLease` 且绝不重取锁。
  - `InspectBinary` 语义：`pathEffective = stableExists && inPath && stablePath != "" && samePathOrFile(pathResolved, stablePath)`；`pathShadowed = stableExists && inPath && (stableDirInPath || managedBinDirInPath || managedSymlinkOK) && !pathEffective`。
  - `pathGuidance` 分态规则：① `pathEffective && !pathShadowed` → 空串；② `pathConfigStatus == "configured"`（已写受管 rc 块或 Windows 注册表，仅当前终端尚未重载，`reloadRequired == true`）→ 输出重载指令（如 `source ~/.zshrc` / `source ~/.bash_profile` / `source ~/.bashrc` / `source ~/.config/fish/conf.d/agent-hud.fish` / `. ~/.profile` / Windows 提示重开终端或 `$env:Path = ...`），**绝不再输出 `echo 'export PATH=...' >> ~/.zshrc`**；③ 其余未配置/跳过/遮蔽态 → 输出对应目录的手工一次性配置指引（POSIX 软链可用时指 `~/.local/bin`，第三方占坑时指 `<DataDir>/bin`；Windows 指 `<DataDir>\bin`）。

### 2. 三阶段静默自更新管线、HTTPS 白名单与并发清扫互斥

- **官方 HTTPS 域名白名单与镜像规则**：
  - `releases/latest` 探测：`GET https://github.com/FlameMida/agent-hud/releases/latest`（`CheckRedirect` 返回 `http.ErrUseLastResponse`，超时 `10s`），仅接受 `301/302/303/307/308` 且 `Location` 解析为 `https://github.com/FlameMida/agent-hud/releases/tag/(v[0-9]+\.[0-9]+\.[0-9]+)$`。
  - `checksums.txt` 拉取：`GET https://github.com/FlameMida/agent-hud/releases/download/<tag>/checksums.txt`（超时 `15s`，上限 `1 MiB + 1` 字节），重定向最多 `5` 跳且每跳强制 `https://` 与精确官方主机集合：`github.com`、`objects.githubusercontent.com`、`release-assets.githubusercontent.com`、`github-releases.githubusercontent.com`、`raw.githubusercontent.com`（无通配符，违者 fail-closed 拒收）。
  - 平台归档下载：候选源解析与 `ensure-binary.{sh,ps1}` 100% 对齐——支持空格/逗号分隔、`{url}`/`{asset}`/`{version}`/`{os}`/`{arch}` 模板，严格区分环境变量 `AGENT_HUD_MIRRORS` 未设置（用默认 `https://gh-proxy.com https://ghfast.top`）与显式空串/设为 `none`/`off`（禁用镜像），`AGENT_HUD_MIRROR_FIRST=1` 镜像优先；每条候选 URL 与每跳重定向（最多 `5` 跳）强制 `https://`（允许镜像/CDN 重定向至任意 HTTPS 主机，由官方 `checksums.txt` 双重 SHA-256 闭环防篡改），单源超时 `45s`，上限 `64 MiB + 1` 字节；测试经 `WithAllowHTTPForTest` / `WithAllowedHosts` 构造注入，零生产 env 开关。
- **三阶段执行流**：
  1. **Stage 1（网络检查与暂存）**：持 `L2 (LOCK_SH) → sync-state/update.flock (LOCK_EX)`，锁内重评 `EffectiveNetworkPolicy` 与冷却/退避；探测官方最新稳定 tag；拉取官方 `checksums.txt` 解析对应平台归档与裸二进制双 SHA-256；经 `ReleaseFetcher.DownloadArchive`（传入 `ExpectedSHA256`、`GOOS`/`GOARCH`、`Mirrors`、`MirrorFirst`）流式下载至 `<CacheDir>/update-stage/.stage-<pid>-<ts>-<rand8hex>.arc` 并在源循环内逐源核对归档 SHA-256（失配删文件切下一源）；拒绝符号链接与路径穿越，解压常规文件至 `.stage-<pid>-<ts>-<rand8hex>.bin`（POSIX）或 `.stage-<pid>-<ts>-<rand8hex>.exe`（Windows，上限 `64 MiB + 1`）并校验二进制 SHA-256；执行暂存二进制 `--version`（`5s` 超时、极简环境）校验精确等于 `"agent-hud <X.Y.Z>"`；随后释放 `update.flock` 与 `L2`。
  2. **Stage 2（跨设备安全复制与无环 5 锁提交）**：由 `BinaryManager.CommitStagedBinary` 按严格无环序一次性获取 `L1a (LOCK_SH) → L1b (LOCK_SH) → req.AcquireUpdateLock()`（`L2 LOCK_SH → update.flock LOCK_EX`）`→ bin/agent-hud.lock`。锁内重验非源码仓、`.agent-hud-managed.json` 与现役二进制 SHA-256 匹配、执行 `<stableBin> --version` 核验 `semver.Compare(diskVer, targetVer) < 0`（若 `>=` 则清理暂存返 `up_to_date`）、重验暂存文件 SHA-256；流式复制到 `<DataDir>/bin/.agent-hud.tmp.<pid><ns>[.exe]`（同目录彻底消除跨盘 `EXDEV`）并重算 SHA-256；POSIX 直接 `os.Rename` 原子替换；Windows 先将运行中 `agent-hud.exe` 重命名为同目录 `.agent-hud.old.<tsUnixSec>.<pid>.<rand4hex>.exe` 再将新文件移入（移入失败立即将 `.old` 迁回 `agent-hud.exe`）；原子写出 `.agent-hud-managed.json`，调用 `req.OnCommitted()` 原子写出 `update.json`（`OnCommitted` 失败不回滚已替换二进制，记录非致命错误），删除暂存文件，并逆序释放全部 5 锁。`BinaryManager.InstallToStable` 同步复用同一 Windows rename-aside 替换辅助函数。
  3. **Stage 3（新二进制保守后置联动）**：解锁后以 `10s` 超时拉起**新二进制** `<stableBin> update --post-apply --from-version <old> --json`，解析 stdout 的 `postApplyActions` 汇总至 `UpdateReport.PostApplyActions`（超时/非零退出/坏 JSON 降级为单条 `post_apply.exec` `status="failed"` 非致命项，保持外层 `action="updated"` 与退出码 `0`）。`--post-apply` 依次执行：① `CleanupStaleOldBinaries`；② `PathConfigurator.RepairManagedSymlinkIfOwned`；③ `ManagedAssetReconciler.EnsureManagedPiPackageIfOwned`；④ 对已绑定且 `SkillManaged && !SkillOptOut` 的 Claude/Agy/Codex 调用 `EnsureManagedSkillOnly`；⑤ `DaemonController.ShutdownIfOutdated(ctx, newVersion)`。
- **并发清扫零竞态机制（`SweepOrphans` 与 `CleanupStaleOldBinaries`）**：
  - `SweepOrphans` 锁获取扩展为严格无环四锁序 `L1a (Data) → L1b (Binary，仅当 <DataDir>/bin 为已存在非符号链接目录时获取，零新建目录副作用) → L2 (Cache) → L3 (Config)`（遇任意 `LOCK_EX` 即跳过对应目录组）。
  - **清扫 `<CacheDir>/update-stage/`**（精确白名单正则 `^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$`）：在已持 `L2 (LOCK_SH)` 下先非阻塞尝试获取 `<CacheDir>/sync-state/update.flock (LOCK_EX|LOCK_NB)`；忙则跳过整个 `update-stage/`；获锁后仅删年龄 `> 600s` 或创建 `<pid>` 为 `LockDead` 的暂存文件，随即释放 `update.flock`；`update.flock` 永久不删。
  - **清扫 `<DataDir>/bin/.agent-hud.old.<ts>.<pid>.<seq>.exe`**（精确白名单正则 `^\.agent-hud\.old\.[0-9]+\.[0-9]+\.[0-9a-f]{4}\.exe$`）：在已持 `L1a (LOCK_SH) → L1b (LOCK_SH)` 下先以 `50ms` 短超时尝试获取 `bin/agent-hud.lock`（忙则跳过，彻底杜绝 Stage 2 回滚竞态）；获锁后经 `OpenPinnedRoot(binDir)` 校验非符号链接常规文件，解析文件名 `<ts>`（Unix 秒）与 `<pid>`，仅在 `ProbePIDLiveness(pid) == LockDead || now-ts >= 60s` 时尝试删除（遇 Windows 锁定静默跳过）。

### 3. `uninstall --apply --purge-binary` 顺序、`--resume` 漂移规则与映射表

1. `UninstallCleaner` 通过 `WithPathConfigurator(pm)` 组装（默认 `NewPathManager()`）。首次 `Apply` 将 `.agent-hud-path-managed.json` 冻结进 `UninstallJournalTargets`；`--resume` 时 `diffUninstallTargets` 仅核验核心目录与已冻结 PATH 路径的规范父目录/目标未漂移或被替换成非预期符号链接，**不重读 `.agent-hud-path-managed.json` 亦不校验当前 `$SHELL`**（兼容旧版无 PATH 字段的 v1 日志）。
2. **分支 1（稳定二进制存在且因源码仓/无归属/Windows 运行锁定保留）**：返回 `manual_required`（退出码 `0`），**同步保留**受管 PATH 产物与 `.agent-hud-path-managed.json` 并在 `manualFollowups` 提示停进程后手工清理或执行 `agent-hud path uninstall`。
3. **分支 2（稳定二进制存在且归属匹配）**：先 `root.Remove(binName)` 删除稳定二进制（遇 Windows 运行锁定回落分支 1，零半撤）→ 调用 `UninstallPathForUninstall(env, {DataLease, FrozenTargets})` → 按下表决定后续删除、状态与日志去留。
4. **分支 3（稳定二进制已不存在，如外部已删或上次删二进制后 `--resume`）**：继续检查冻结或落盘的受管 PATH 产物与 `.agent-hud.old.*.exe`；有残留则按同一映射表执行 `UninstallPathForUninstall` 与 `.old` 清理消除悬空软链；全部为空方返回 `skipped`。

| `UninstallPathForUninstall` 结果 | `purge.binary` `Status` | 退出码 | `.agent-hud-path-managed.json` | `.agent-hud-managed.json` / `.old` | `uninstall-journal.json` |
|---|---|---|---|---|---|
| 全部清理或已无残留 | `"done"`（Branch 3 无任何清理项时 `"skipped"`） | `0` | 删除 | 删除（若仅 `.old` 锁定则转下末行） | 正常收尾删除 |
| 第三方占坑 / 软链 rc / Windows 既有条目保守跳过（`skipped_foreign` / `skipped_symlink` / `preserved_preexisting`） | `"done"`（保留路径入 `PreservedPaths` + `ManualFollowups`） | `0` | 删除 | 删除 | 正常收尾删除 |
| rc 标记块损坏（`skipped_corrupt_marker`） | `"manual_required"`（受损 rc 路径入 `PreservedPaths` + `ManualFollowups`） | `0` | 删除 | 删除 | 正常收尾删除（按提示手工修复） |
| 文件系统/注册表硬 I/O 失败（`failed`） | `"failed"`（已删二进制入 `RemovedPaths`） | `1` | **保留** | **延后至 `--resume` 分支 3 删除** | **保留（供 `--resume` 续接）** |
| PATH 清理完毕但仅残余 `.agent-hud.old.*.exe` 被 Windows 锁定 | `"manual_required"`（锁定 `.old` 入 `PreservedPaths` + `ManualFollowups`） | `0` | 已删除 | 删 `.agent-hud-managed.json`，保留锁定 `.old` | 正常收尾删除 |

## ADDED Requirements

### Requirement: 跨平台受管 `PATH` 自动接入与独立控制（`agent-hud path`）

系统 SHALL 通过单一 Go `PathConfigurator` 在 Linux、macOS 与 Windows 上提供幂等、三态保护且可逆的用户级 `PATH` 接入（POSIX 维护 `~/.local/bin/agent-hud` 受管软链及按需写入 shell rc 标记块，Windows 维护用户级 `HKCU\Environment\Path` 并广播 `WM_SETTINGCHANGE`），经 `agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`、安装脚本及生命周期命令调用，且 SHALL 在正向接入路径遇到 `--no-modify-path` 或 `AGENT_HUD_NO_MODIFY_PATH=1` 时跳过修改、而在稳定二进制缺失时 fail-closed 拒建悬空接入。

#### Scenario: Linux 已有 `~/.local/bin` 在 `PATH` 中时零修改 shell rc
- **GIVEN** Linux 环境且 `~/.local/bin` 已包含在 `PATH` 中，`<DataDir>/bin/agent-hud` 已安装且 `~/.local/bin/agent-hud` 不存在
- **WHEN** 执行 `agent-hud path install --json`
- **THEN** 系统创建 `~/.local/bin/agent-hud` 指向 `<DataDir>/bin/agent-hud`，不创建或修改任何 shell rc 文件（`rcAction == "already_in_path"`、`reloadRequired == false`），写入 `<DataDir>/bin/.agent-hud-path-managed.json`，且退出码为 `0`

#### Scenario: macOS `zsh` 与跨 Shell 增量写入幂等且不重复生成追加指引
- **GIVEN** macOS 环境、`SHELL=/bin/zsh`、`~/.local/bin` 不在 `PATH` 中，且 `~/.zshrc` 为包含用户既有配置的常规文件
- **WHEN** 连续两次在 `zsh` 下执行 `agent-hud path install --json`，随后切 `SHELL=/bin/bash` 再执行一次
- **THEN** 首次在 `~/.zshrc` 原子追加受管块、返回 `reloadRequired == true` 与 `source ~/.zshrc` 重载指引（绝不再提示 `echo ... >> ~/.zshrc`）；第二次返回 `up_to_date` 且 `~/.zshrc` 字节不变；第三次保留 `rcFiles[]` 中的 `~/.zshrc` 并增量合并 `~/.bash_profile`

#### Scenario: POSIX 三态保护拒绝覆写第三方二进制、第三方软链、第三方 `fish` 文件及符号链接 shell rc
- **GIVEN** `~/.local/bin/agent-hud` 已存在且为非受管常规文件（或指向 Homebrew 路径的软链），或 `~/.zshrc` 为符号链接，或 `conf.d/agent-hud.fish` 为无标记块的第三方文件
- **WHEN** 执行 `agent-hud path install --json`
- **THEN** 第三方文件与符号链接 rc 保持原样零改动，结果分别标记 `skipped_foreign` / `skipped_symlink` 并返回可读 `pathGuidance` 与退出码 `0`

#### Scenario: POSIX shell rc 标记块损坏或稳定二进制缺失时 fail-closed 保护
- **GIVEN** 情形 A：`~/.bashrc` 仅包含 `# >>> agent-hud >>>` 但缺少配对 `# <<< agent-hud <<<`；情形 B：`<DataDir>/bin/agent-hud[.exe]` 不存在
- **WHEN** 执行 `agent-hud path install --json`（情形 A 亦测 `path uninstall --json`）
- **THEN** 情形 A 不修改 `~/.bashrc` 并返回 `skipped_corrupt_marker`；情形 B 不创建软链或写注册表，返回 `ok == false`、`action == "failed"`、`reason == "stable_binary_missing"` 与退出码 `1`

#### Scenario: Windows 写入用户级 `HKCU\Environment\Path` 保留 `REG_EXPAND_SZ` 且不误删用户既有条目
- **GIVEN** Windows 环境下用户级 `HKCU\Environment\Path` 为 `REG_EXPAND_SZ` 且包含 `%USERPROFILE%\bin`
- **WHEN** 执行 `agent-hud path install --json` 随后执行 `agent-hud path uninstall --json`
- **THEN** 安装时保留 `REG_EXPAND_SZ` 类型并追加 `<DataDir>\bin`、记录 `addedByAgentHUD: true` 并触发 `WM_SETTINGCHANGE` 广播；卸载时仅移除 `<DataDir>\bin`、完整保留 `%USERPROFILE%\bin` 与 `REG_EXPAND_SZ`；若安装前 `<DataDir>\bin` 已存在，记录 `addedByAgentHUD: false` 且卸载不移除该条目

#### Scenario: `--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1` 仅跳过正向接入而不阻断显式卸载
- **GIVEN** 设置 `AGENT_HUD_NO_MODIFY_PATH=1` 或传入 `--no-modify-path`
- **WHEN** 分别执行 `agent-hud init --apply`、`agent-hud setup --no-modify-path`、`scripts/install.sh`、`scripts/install.ps1`、`agent-hud path install`，以及在设置 `AGENT_HUD_NO_MODIFY_PATH=1` 下执行 `agent-hud path uninstall`
- **THEN** 所有正向接入路径均不改软链/rc/注册表并返回 `opt_out` 与只读 `pathGuidance`；显式 `agent-hud path uninstall` 仍正常按归属移除此前创建的受管 PATH 产物

---

### Requirement: 静默更新检查、官方锚定双校验下载与 `agent-hud update` CLI

系统 SHALL 提供 `agent-hud update [--check] [--force] [--background] [--post-apply] [--from-version <v>] [--offline] [--config <path>] [--cwd <dir>] [--json]`，按冻结优先级决策表、Fail-Closed `EffectiveNetworkPolicy` 与 `<CacheDir>/sync-state/update.flock` 单飞退避执行更新：仅从官方 `github.com` 解析最新稳定版 tag（严格 `vX.Y.Z`）并从精确官方 GitHub 白名单域名拉取 `checksums.txt`，大体积归档通过 `ReleaseFetcher.DownloadArchive` 支持 `AGENT_HUD_MIRRORS` HTTPS 镜像回退与逐源校验，强制通过官方归档 SHA-256、解压后二进制 SHA-256 与暂存二进制 `--version` 三重校验。

#### Scenario: 官方 `checksums.txt` 拦截篡改镜像并回退可用源
- **GIVEN** 本地受管稳定二进制为 `2.0.2`，官方 `releases/latest` 重定向至 `v2.0.3` 且官方白名单 `checksums.txt` 返回有效摘要，首个镜像返回篡改归档、次选源返回正确归档
- **WHEN** 执行 `agent-hud update --json`
- **THEN** `DownloadArchive` 在候选源循环内拒绝首个镜像并清理其暂存文件，自动切换至次选源通过双重 SHA-256 与 `--version` 校验，成功更新至 `2.0.3` 并返回退出码 `0`

#### Scenario: 全部源校验失败或 `checksums.txt` 重定向至非白名单域名时 fail-closed 中止并退避
- **GIVEN** 官方 `checksums.txt` 重定向至非白名单第三方主机（或降级 `http://`），或所有候选归档均未通过 SHA-256 校验
- **WHEN** 执行 `agent-hud update --json`
- **THEN** 系统立即中止并返回退出码 `1`，写入退避状态（`failureCount++`、`nextAllowedUnix` 按 `[300, 900, 3600, 14400]` 秒递增），`<DataDir>/bin/agent-hud[.exe]` 与 `.agent-hud-managed.json` 字节完全不变，且 `<CacheDir>/update-stage/` 无残留文件

#### Scenario: `update.mode`、前台显式执行、`--force`、冷却、退避与参数互斥严格按决策表执行
- **GIVEN** 本地受管二进制为 `2.0.2` 且官方最新稳定版为 `2.0.3`
- **WHEN** 依次测试：① `mode="notify"` 下前台运行 `agent-hud update`；② `mode="off"` 下前台运行 `agent-hud update` 与 `agent-hud update --force`；③ 冷却期内分别运行 `agent-hud update --background` 与前台 `agent-hud update --check`（含失败时不污染后台 `failureCount`）；④ `mode="notify"` 后台探测失败写退避；⑤ `dev` 构建下执行前台 `--check`；⑥ 互斥参数组合（`--background --force`、`--post-apply --check`、单独 `--from-version 2.0.2`）
- **THEN** ① 前台直接完成更新至 `2.0.3`（退出码 `0`）；② 未带 `--force` 零网络返 `skipped (disabled)` 退出码 `0`，带 `--force` 升级至 `2.0.3` 退出码 `0`；③ `--background` 零网络返 `skipped (cooldown)` 退出码 `0`，前台 `--check` 越过冷却联网检查且失败不污染后台退避；④ `notify` 后台失败按阶梯写退避并返 `1`；⑤ `dev` 前台 `--check` 返回 `ok=true, action="skipped", reason="dev_build", latestVersion="2.0.3"` 退出码 `0`；⑥ 互斥参数全部输出单行 JSON 错误信封（stderr 为空）并返回退出码 `2`

#### Scenario: Fail-Closed 离线、配置异常、`dev` 构建与非受管/源码仓二进制严格阻止更新且防拉起风暴
- **GIVEN** 满足以下任一条件：`AGENT_HUD_OFFLINE=1`、`behavior.offline = true`、配置存在语法/校验错误、当前版本为 `"dev"`、`<DataDir>` 重叠源码仓或 `.agent-hud-managed.json` 缺失/摘要失配
- **WHEN** 分别以 `--background` 与前台显式 `agent-hud update`（含 `--force`）执行，随后再次触发热路径 `render`，以及在离线配置下执行 `--post-apply`
- **THEN** 离线/配置错零网络返 `skipped (offline)` 退出码 `0`；`dev`/源码仓/非受管在 `--background` 下经 `CheckUpdateEligibility` 零网络判定并写入 `lastAttemptUnix = now` + `nextAllowedUnix = now + interval`（保持 `lastCheckUnix == 0`），使后续 `render` 命中冷却零拉起风暴，在前台显式升级时 fail-closed 返退出码 `1`；`--post-apply` 零网络执行不受离线策略阻断

---

### Requirement: 三阶段无环锁原子提交、Windows 运行中 `.exe` 替换、清扫互斥与新二进制保守后置联动

系统 SHALL 通过 `BinaryManager.CommitStagedBinary` 按严格无环序 `L1a → L1b → L2 → update.flock → bin/agent-hud.lock` 将已校验暂存文件同目录复制重验并原子发布（Windows 采用同目录 rename-aside `.agent-hud.old.<ts>.<pid>.<seq>.exe` 替换运行中二进制并在移入失败时回滚，`InstallToStable` 同步复用），保证 `SweepOrphans` 与阶段 1/2 零并发竞态且零空目录副作用，并在释放全部锁后由新二进制执行有界保守 `--post-apply --json` 联动。

#### Scenario: 慢速下载期间启动 `uninstall` 或并发 `SweepOrphans` 时零损坏且零误删
- **GIVEN** 更新处于阶段 1（持有 `L2 LOCK_SH` 与 `update.flock LOCK_EX`）向 `<CacheDir>/update-stage/` 写入超 60s 的大归档，随后另一进程并发触发 `SweepOrphans`，且阶段 1 释放锁后 `uninstall --apply` 抢先取得 `L1a (LOCK_EX)`
- **WHEN** 并发 `SweepOrphans` 扫描 Cache 域，随后更新尝试进入阶段 2 获取 `L1a (LOCK_SH)`
- **THEN** `SweepOrphans` 检测到 `update.flock` 忙碌直接跳过 `update-stage/` 不删进行中文件；更新在阶段 2 检出 `ErrUninstallInProgress`，删除自身暂存文件且零改动 `<DataDir>/bin`

#### Scenario: Windows 运行中 `agent-hud.exe` 经 rename-aside 原子替换、失败回滚且不受并发清扫干扰
- **GIVEN** Windows 环境下 `<DataDir>\bin\agent-hud.exe` 正在运行（原文件 `ModTime` 为 30 天前）
- **WHEN** 阶段 2 持 `bin/agent-hud.lock` 将旧 `.exe` 重命名为 `.agent-hud.old.<ts>.<pid>.<seq>.exe` 并移入新 `.exe`（同时模拟并发 `SweepOrphans` 与移入失败回滚）
- **THEN** 并发 `SweepOrphans` 遇 `bin/agent-hud.lock` 忙碌跳过 `.old` 清理；移入成功时更新 `.agent-hud-managed.json`；移入失败时将 `.old` 完整迁回 `agent-hud.exe` 且现役二进制可用

#### Scenario: 阶段 3 由新二进制保守同步受管 Skill、Pi 包、已登记软链并优雅停机旧版 Daemon
- **GIVEN** 新二进制（`2.0.3`）已提交落盘，Claude 持有受管且未 `skillOptOut` 的 `SKILL.md`、Agy 的 `SKILL.md` 已被用户手工改动（`foreign`）、Pi 绑定至受管 `<DataDir>/pi-package/`、用户此前未登记受管软链（无 `.agent-hud-path-managed.json`），且本地正运行 `2.0.2` Companion Daemon
- **WHEN** 阶段 3 调用新二进制执行 `update --post-apply --from-version 2.0.2 --json`
- **THEN** Claude `SKILL.md` 与 `<DataDir>/pi-package/` 更新为 `2.0.3` 内嵌内容，Agy 用户改动过的 `SKILL.md` 原样保留，未登记的软链与 shell rc 零新建零修改，旧版 `2.0.2` Daemon 经 `ShutdownIfOutdated` 优雅停机（运行 `2.1.0` 时绝不停机），且结果汇总进外层 `UpdateReport.PostApplyActions`

---

### Requirement: 跨平台对称安装脚本（`scripts/install.sh` 与新增 `scripts/install.ps1`）

系统 SHALL 保持 `scripts/ensure-binary.{sh,ps1}` 作为仅向 stdout 输出安装路径的纯二进制获取原语，并在 `scripts/install.sh`（POSIX，支持 `--no-modify-path` 与 `--wire <host>` 任意顺序）与新增的对称 `scripts/install.ps1`（Windows，支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`）中在获取二进制后默认调用 `"$BIN_PATH" path install` 完成终端直启接入，且输出明确的生效提示。

#### Scenario: `scripts/install.sh` 与 `scripts/install.ps1` 默认完成二进制安装与 PATH 接入
- **GIVEN** 隔离的临时用户主目录与有效二进制源
- **WHEN** 分别运行 `scripts/install.sh`（POSIX）或 `scripts/install.ps1`（Windows），以及附加 `--no-modify-path`（或 `-NoModifyPath`）
- **THEN** 默认安装后二进制落盘至 `<DataDir>/bin/agent-hud[.exe]` 并经 `"$BIN_PATH" path install` 完成对应平台 PATH 接入；传入跳过参数时不改 PATH 且二进制安装正常成功

## MODIFIED Requirements

### Requirement: 无头初始化探测与分步幂等应用（`agent-hud init`）（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；默认接入受管 `PATH`、新增 `--no-modify-path`、`.test` 跳过保护、非致命 PATH 告警与修正 `InspectBinary` 判定）

`agent-hud init --apply` SHALL 在稳定二进制成功落盘或确认就位后（排除 `--no-install-binary`、`binRes.Action == "skipped"` 如 Go `.test` 二进制、以及 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1`）调用 `PathConfigurator.InstallPath` 配置终端直启 `PATH`（硬 I/O 错作非致命告警记录至 `Binary.PathResult`，不阻断配置保存与宿主接线），并在 `BinaryStatus` 中报告受管软链与 `PATH` 配置状态（`pathShadowed` 仅在 `stableExists` 为真时触发）；`init --detect` 保持纯只读无锁。

#### Scenario: `init --apply` 默认安装二进制并配置受管 PATH，支持 `--no-modify-path`、`.test` 跳过与非致命 I/O 降级
- **GIVEN** 隔离环境下的首次无头初始化（含注入正常可执行文件、默认 `.test` 二进制与只读 `$HOME` 三种情形）
- **WHEN** 执行 `agent-hud init --apply --hosts none --json`（及附加 `--no-modify-path`）
- **THEN** 正常可执行文件落盘至 `<DataDir>/bin/agent-hud[.exe]` 并完成受管 PATH 接入；附加 `--no-modify-path` 时跳过接入并记录 `Binary.PathConfigStatus == "opt_out"`；默认 `.test` 二进制跳过 `InstallPath` 不因 `stable_binary_missing` 失败；只读 `$HOME` 遇 I/O 错误时记录非致命 `Binary.PathResult` 告警与 `pathGuidance` 且 `init --apply` 仍正常完成

---

### Requirement: 独立终端 TUI 与非 TTY 兼容性保留（`agent-hud setup` / `agent-hud config`）— 明确与无头引擎共存边界（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；补齐 `setup` 与 `config --wizard` 保存时的事务锁稳定二进制安装、受管 `PATH` 接入与 `--no-modify-path` 支持）

`agent-hud setup [--no-modify-path]` 与 `agent-hud config --wizard [--no-modify-path]` 完成向导保存时 SHALL 持 `L1a (LOCK_SH)` 事务锁依次调用 `InstallToStable`（即便未勾选宿主也执行，`.test` 静默跳过）与 `PathConfigurator.InstallPath`（尊重 `--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1`，硬 I/O 错误作非致命告警，退出 `AltScreen` 后向 stdout 输出摘要与 `pathGuidance`），再保存全局配置并绑定所选宿主，同时完整保留既有非 TTY 退出码 `2` 契约。

#### Scenario: `setup` 向导保存时同步落盘稳定二进制并接入 PATH
- **GIVEN** 用户在交互终端完成 `agent-hud setup` 第 5 步确认保存且未设 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1`
- **WHEN** `finalizeAndSave` 执行
- **THEN** 在 `L1a (LOCK_SH)` 下将稳定二进制安装至 `<DataDir>/bin/agent-hud[.exe]` 并完成受管 PATH 接入，宿主配置绑定至稳定路径；若非 TTY 启动则仍直接返回退出码 `2`

---

### Requirement: 两阶段四锁无环内核互斥、目录句柄钉住与 `--expected-run-id` 可恢复安全卸载（`agent-hud uninstall --plan/--apply`）（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；扩展冻结受管 PATH 产物、`--resume` 防假漂移、经 `UninstallPathForUninstall` 零自冲突清理、`update.flock`/`update-stage`/`.agent-hud.old.*.exe` 白名单与按映射表顺序清理）

`agent-hud uninstall --plan/--apply` SHALL 在卸载日志中冻结受管 PATH 产物（`--resume` 仅验证冻结路径规范父目录未漂移、不重读元数据亦不校验当前 `$SHELL` 且兼容旧版 v1 日志），在 Phase B `purge.cache` 校验 `sync-state/update.flock` 空闲并白名单清理 `sync-state/update.json` 与 `update-stage/`，并在 Phase B `purge.binary` 中严格按「校验归属 → 二进制因源码仓/无归属/Windows 锁定保留时连 PATH 一并保守保留 → 二进制删除成功（或已缺失）后经 `UninstallPathForUninstall`（消费 `DataExclusiveLease`，零锁自冲突）按冻结映射表清理受管软链/rc 标记块/Windows 新增条目、归属元数据与未锁定 `.agent-hud.old.*.exe`」执行。

#### Scenario: `uninstall --apply --purge-binary --confirm-purge` 无自冲突可逆移除软链/rc 块、支持中断 `--resume` 且保护第三方与锁定二进制
- **GIVEN** 情形 A：稳定二进制、受管 `~/.local/bin/agent-hud` 软链与 `~/.zshrc` 标记块均存在；情形 B：首次卸载删完二进制后因硬 I/O 失败中断（日志与 `.agent-hud-path-managed.json` 均保留），随后用户切 `$SHELL` 执行 `--resume`；情形 C：Windows 稳定二进制正被运行中进程锁定
- **WHEN** 执行 `agent-hud uninstall --apply --purge-binary --confirm-purge --json`（情形 B 带 `--resume --expected-run-id <id>`）
- **THEN** 情形 A 无锁自冲突地依次移除稳定二进制、指向该路径的软链、`~/.zshrc` 受管块与元数据（若软链已被第三方替换则保留至 `preservedPaths`）；情形 B 不触发假 `resume_target_drift` 亦不提前 `skipped`，继续移除残留受管软链、rc 块与元数据消除悬空链接；情形 C 返回 `manual_required` 并同步保留二进制与受管 PATH 产物

#### Scenario: `uninstall --apply --purge-cache` 在活跃更新持锁时 fail-closed 拒删并正常清理空闲更新缓存
- **GIVEN** `<CacheDir>/sync-state/update.flock` 正被活跃更新进程持有
- **WHEN** 执行 `agent-hud uninstall --apply --purge-cache --confirm-purge --json`
- **THEN** `purge.cache` Pass 1 检出活跃锁并 fail-closed 返回 `failed`；当 `update.flock` 空闲时，`sync-state/update.json` 与 `update-stage/` 下符合正则的暂存文件被白名单清理且保留 `update.flock`

---

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`；新增全局 `update` 配置块、`EffectiveNetworkPolicy` 门控与工作区防放宽约束）

配置模型、Schema（`schemas/config.schema.json`）、`DiffProfile`、`ValidateProfile` 与 `EffectiveNetworkPolicy` SHALL 支持顶层 `update.mode`（`"auto"` | `"notify"` | `"off"`，默认 `"auto"`）与 `update.checkIntervalHours`（`1..168`，默认 `24`），禁止在 `hostOverrides` 中声明 `update`，且工作区 `.agent-hud.jsonc` 不得放宽全局 `update.mode`（含全局 `behavior.offline = true` 时的放宽）或缩短全局生效基线 `update.checkIntervalHours`（含全局未显式设置时的默认基线 `24`，违者剥离并产出 `SecurityWarning`）。

#### Scenario: 工作区试图放宽全局 `update.mode` 或缩短默认 `checkIntervalHours` 时被拦截并产出安全警告
- **GIVEN** 全局 `config.jsonc` 设置 `update.mode = "off"`（或 `behavior.offline = true`）且未显式设置 `update.checkIntervalHours`（生效基线 `24`），工作区 `.agent-hud.jsonc` 设置 `update.mode = "auto"` 与 `update.checkIntervalHours = 1`
- **WHEN** 加载生效配置并求值 `EffectiveNetworkPolicy`
- **THEN** 工作区两项放宽字段均被剥离并记录 `SecurityWarning`，`EffectiveNetworkPolicy` 保持全局收紧后的 `UpdateCheck`/`UpdateAutoApply` 裁决且生效间隔仍为 `24`

---

### Requirement: 并发隔离、延迟提交与非阻塞退出（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`；在热路径挂载非阻塞后台更新触发与 `notify` 模式低优先级 `Notice`）

`RenderService` SHALL 在热路径严格保持零同步网络与恒退出码 `0`：仅无锁读取 `<CacheDir>/sync-state/update.json`，按统一冷却公式到期且 `EffectiveNetworkPolicy.UpdateCheck == true`（IPC 非默认 `ConfigPath` 强制为 `false`）且非 `dev` 构建时非阻塞拉起脱离短进程 `<StableBinaryPath> update --background`（`NoWorkspace` 传 `--cwd=`；MCP 经 220ms Winning Gate 延迟提交，超时/降级与 `ReadOnly` 零触发）；`update.mode == "auto"` 时不在 `LayoutIR.Notice` 展示任何更新提示，仅在 `update.mode == "notify"` 且发现新稳定版且当前无配置告警时展示本地化低优先级单行更新提示。

#### Scenario: `auto` 模式发现新版时 HUD 零 Notice 打扰，`notify` 模式低优先级展示且不覆盖配置告警
- **GIVEN** `<CacheDir>/sync-state/update.json` 记录 `latestVersion = "2.0.3"` 且当前版本为 `"2.0.2"`
- **WHEN** 分别在 `update.mode = "auto"`、`update.mode = "notify"`（配置正常）与 `update.mode = "notify"`（存在配置从 undo 恢复警告）下执行 `render`
- **THEN** `auto` 模式输出无任何 `Notice` 行；`notify` 正常配置下在 `LayoutIR.Notice` 展示本地化 `v2.0.3` 更新提示（引导运行 `agent-hud update`）；存在配置告警时保留配置告警而不被更新提示覆盖

---

### Requirement: 环境诊断与安全自愈（`agent-hud doctor [--fix]`）— 增量输出二进制/PATH、Skill 状态、5 规则语义漂移与全量 `RepairReport` 脱敏，并以独立 action 安全修复受管 Skill（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；新增只读受管 PATH 与更新状态诊断，及以独立 `path.symlink` action 保守修复已登记断链软链与 `.old`/暂存清扫）

`agent-hud doctor` SHALL 在零网络、零写盘前提下输出受管 PATH 接入状态（含精确遮蔽判定）与来自 `<CacheDir>/sync-state/update.json` 的 `update` 缓存摘要；`agent-hud doctor --fix` SHALL 以独立 `RepairAction`（`id = "path.symlink"`）调用 `PathConfigurator.RepairManagedSymlinkIfOwned`（仅在 `.agent-hud-path-managed.json` 明确登记且未设 `AGENT_HUD_NO_MODIFY_PATH=1` 且 `stableExists` 为真时修复缺失/断链软链，绝不写 rc/注册表），并在 `orphans.sweep` 中按无环四锁序（仅 `<DataDir>/bin` 已存在时取 `L1b`）与 `update.flock`/`bin/agent-hud.lock` 互斥同步清扫过期的 `<CacheDir>/update-stage/` 与未锁定 `<DataDir>/bin/.agent-hud.old.*.exe`。

#### Scenario: `doctor` 零网络报告 PATH 遮蔽与缓存更新状态，`doctor --fix` 仅保守修复已登记断链受管软链
- **GIVEN** `~/.local/bin/agent-hud` 曾在 `.agent-hud-path-managed.json` 中登记为受管软链但被意外删除，且 `<CacheDir>/sync-state/update.json` 记录了最近检查结果
- **WHEN** 先执行 `agent-hud doctor --json` 再执行 `agent-hud doctor --fix --json`
- **THEN** `doctor` 零网络且零写盘报告 `binary.managedSymlinkStatus: "missing"` 与 `update` 缓存摘要；`doctor --fix` 执行 `id: "path.symlink"` 重建指向 `<DataDir>/bin/agent-hud` 的受管软链（若未登记、opt-out 或被第三方占据则保守跳过零改 rc）并安全清扫过期暂存与 `.old` 文件
