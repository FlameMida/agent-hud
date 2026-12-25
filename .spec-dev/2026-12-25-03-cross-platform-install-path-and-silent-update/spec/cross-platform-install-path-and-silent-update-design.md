# 跨平台安装路径接入与静默自动更新（cross-platform-install-path-and-silent-update）设计

## 目标与成功标准

> 原始需求：路线图子项目 `#2` — `.spec-dev/roadmaps/2026-12-25-01-agent-hud-v2-polish-and-distribution.md`（覆盖原始需求 `#1`「二进制文件安装位置和环境变量(安装后需要能直接通过命令行/终端启动二进制，需要关注linux/mac/windows的情况)」与 `#2`「自动更新、更新检查机制，做到静默更新」）。

在保留 `<DataDir>/bin/agent-hud[.exe]` 作为唯一权威二进制与锁目录的前提下，为 Linux、macOS 与 Windows 提供统一、安全、可逆的终端直启 `PATH` 接入机制（显式以 `ADR-0013` 取代 `ADR-0012` 中「永不修改 shell rc 或 `~/.local/bin`」的旧限制），并建立热路径零同步网络、Fail-Closed 离线优先、官方 `checksums.txt` 锚定校验、带持久化崩溃恢复的 Windows 运行中文件替换，以及带受管资产代际校验保守联动的静默自动更新子系统。

**成功标准**：
1. 跨平台终端直启 `PATH` 接入：在 Linux、macOS 与 Windows 上通过 `scripts/install.sh`、`scripts/install.ps1`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard` 或 `agent-hud path install` 安装后，终端可直接执行 `agent-hud`（Linux `~/.local/bin` 已在 `PATH` 时零改 rc 且当前终端即生效；macOS/其余 Shell 按实际启动文件优先级写入唯一配对受管标记块；Windows 写入用户级 `HKCU\Environment\Path` 保 `REG_EXPAND_SZ` 并于锁外有界广播 `WM_SETTINGCHANGE`，无需管理员权限）；全部正向接入入口支持 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 跳过，严格三态保护第三方文件、符号链接 rc 与并发编辑器修改，并在 `agent-hud uninstall --apply --purge-binary` 或 `agent-hud path uninstall` 时按冻结归属代际可逆清理且不留悬空软链、不误删中断后重装的新版本。
2. 静默自动更新与检查机制：热路径（`render`/`daemon`/`mcp`）保持严格零同步网络与既有退出码/截止红线，由已知可信的当前运行二进制（经 `os.Executable()` 解析，绝不盲目执行未校验稳定槽位或裸文件名）按 `update.mode`（默认 `"auto"`，支持 `"notify"`/`"off"`）与 `update.checkIntervalHours`（默认 `24`）脱离拉起 `update --background --host <h>`（长驻进程带内存短时防抖，Stage 1 持锁即刻写入在途租约杜绝拉起风暴）；官方 GitHub `releases/latest` 302 与 `checksums.txt`（精确 5 主机 HTTPS 白名单）作信任锚点，大体积归档支持 `AGENT_HUD_MIRRORS` 镜像回退并强制归档 SHA-256 + 解压安全校验 + 二进制 SHA-256 + 暂存 `--version` 四重门禁；严格沿统一两层无环偏序（`L1a → L1b → L2 → L3 → sync-state/update.flock → bin/agent-hud.lock`）同目录复制重验并经持久化 `.agent-hud-publish-tx.json` 事务完成原子发布（Windows rename-aside `.agent-hud.old.<ts>.<pid>.<seq>.exe` 与崩溃自愈，`InstallToStable` 同步复用且默认不降级更高稳定版）。
3. 后置联动与静默体验：新二进制原子落盘释放全部锁后，经可替换出站端口 `PostApplyRunner`（执行前先核验目标非符号链接且活摘要精确匹配 `committedSHA256`）调用**新二进制**执行有界（10s）保守后置同步（携带 `--expected-version` 与 `--expected-sha256` 校验代际，防旧版回写新版资产；仅对已受管项刷新 `SKILL.md`、`<DataDir>/pi-package/`、已登记 POSIX 软链、清理未锁定 `.old` 并经 `ShutdownIfOutdated` 严禁降级地优雅停旧 Daemon）；`auto` 模式 HUD 彻底零提示，仅 `notify` 模式且无高优配置警告时在 `LayoutIR.Notice` 展示低优先级更新提示；提供 `agent-hud update` 与 `doctor` 只读更新/PATH 诊断。
4. 契约、文档与测试完整性：严格满足 `CGO_ENABLED=0` 零新增第三方依赖、`internal/arch_test.go` 六边形单向依赖与无 `func init()`、`config apply` 原生 JSON Patch 类型分类、`internal/adapter/outbound/i18n/locales/*.json`（5 语）与 5 语 `README*.md`、`skills/agent-hud/SKILL.md`、`SECURITY.md` 与 `schemas/config.schema.json` 同步更新，所有 Windows 测试强制内存隔离注册表且三平台静态交叉构建全绿。

## 非目标

- 不引入包管理器分发（如 Homebrew formula、Winget/Scoop manifest、npm publish）或在线 `curl | sh` 拉取未校验动态脚本。
- 不在 Release 流水线引入 GPG/cosign/Ed25519 发布签名密钥运维（按已确认信任模型，以官方 GitHub HTTPS `checksums.txt` 为校验锚点）。
- 不修改系统级目录（如 `/usr/local/bin`、`/etc/profile`、Windows `HKLM`）或要求 root/Administrator 提权。
- 不在热路径发起同步网络请求，不引入常驻后台更新守护进程，不自动强制杀掉运行中的 Codex MCP stdio 子进程或终端内活跃 Agent CLI。
- 不支持自动降级或跟踪 pre-release 预发布渠道（仅跟踪稳定正式版，且绝不覆盖源码仓或无归属第三方二进制）。
- **本地威胁边界声明**：本地 `.agent-hud-managed.json` 与 `.agent-hud-path-managed.json` 用于证明受管归属、防意外或第三方工具覆盖，不能抵御已获得当前用户目录写权限并能同时改写二进制与元数据的同权限本地攻击者；POSIX 标准 `rename(2)` 对非协作外部文本编辑器无内核级原子 CAS，采用内容快照+提交前重验将竞态窗收窄至微秒级并拒盲覆盖。
- **不可接受结果**：后台触发不得执行未验证身份的目标二进制或裸文件名；Windows 更新中途崩溃不得导致唯一可恢复 `.old` 被清扫误删；`uninstall --resume` 不得误删中断后重装的新版本或归属记录；PATH 接入不得覆盖第三方二进制/软链/符号链接 rc/用户已改动受管块或降级 Windows `REG_EXPAND_SZ`；更新与卸载不得违反全局无环锁偏序或阻断 `render`/`hook` 恒返回退出码 `0`。

## 关键决策

- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md)（取代 ADR-0012）权威二进制留守 `<DataDir>/bin` + 分平台受管 `PATH` 接入与代际可逆清理**（用户明确决定）：完整延续 `ADR-0012` 中无头 `--json` 生命周期引擎、单源受管 `SKILL.md`、Pi 首次快照多重集恢复、四锁无环屏障、按请求隔离刷盘可验证关停与两阶段可恢复卸载的全部关键不变量，**显式取代**其中「稳定二进制仅靠只读 `PATH` 指引、永不修改 `~/.local/bin` 或 shell rc」的条款。Linux/macOS 在 `~/.local/bin/agent-hud` 维护受管软链（新建直调 `os.Symlink` 借内核 `EEXIST` 拒覆盖；仅当 `~/.local/bin` 不在 `PATH` 时按启动文件优先级向用户 shell rc 写入唯一配对标记块），Windows 经 `golang.org/x/sys/windows/registry` 写入用户级 `HKCU\Environment\Path`（保留 `REG_EXPAND_SZ`、幂等继承 `addedByAgentHUD`、锁外有界广播 `WM_SETTINGCHANGE`）。全部 PATH 变更由唯一 Go `PathManager` 实现（`internal/port.PathConfigurator`），写入 `<DataDir>/bin/.agent-hud-path-managed.json`（`0600`，带随机 `installGenId` 与每 rc 块 `blockSha256`）并在元数据落盘失败时对仍匹配本次写入的改动执行补偿回滚；不改动既有 `.agent-hud-managed.json`（Schema v1）。
- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 默认 `update.mode = "auto"` 三阶段静默自更新、可信执行身份与官方 `checksums.txt` 信任锚点**（用户明确决定 + 安全收口）：配置新增全局顶层 `update` 节（`mode`: `"auto"|"notify"|"off"` 默认 `"auto"`，`checkIntervalHours`: `1..168` 默认 `24`；禁止置于 `hostOverrides` 并同步接入 `cli/config_lifecycle_cmd.go` 原生 JSON Patch 类型分类；工作区仅允许单调收紧 `mode` 且不可缩短全局生效基线间隔，全局 `behavior.offline = true` 时工作区放宽亦剥离并产出 `SecurityWarning`；接入 Fail-Closed `EffectiveNetworkPolicy`，IPC 非默认 `ConfigPath` 强制置 `UpdateCheck = false; UpdateAutoApply = false`）。热路径由已知可信的当前运行二进制（`os.Executable()` 绝对非空路径）脱离拉起 `update --background --host <h>`（绝不盲目执行未校验 `StableBinaryPath` 或裸文件名）；版本发现走官方 `https://github.com/FlameMida/agent-hud/releases/latest` 无自动跳转 HTTPS 探测严格 `^v[0-9]+\.[0-9]+\.[0-9]+$`，`checksums.txt` 严格限 5 个官方 HTTPS 主机白名单；大体积归档经 `ReleaseFetcher.DownloadArchive` 支持 `AGENT_HUD_MIRRORS` 逐源校验回退，经 `ArchiveVerifier` 完成归档安全解压、二进制 SHA-256 与暂存 `--version` 验证。
- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 两层无环锁偏序、持久化发布事务崩溃恢复与代际绑定后置联动**（用户明确决定 + 架构细化）：
  - **全局严格无环偏序（全仓唯一顺序）**：
    - **第一层（生命周期域锁）**：`L1a (<DataDir>/lifecycle-data.flock) → L1b (<DataDir>/bin/lifecycle-binary.flock) → L2 (<CacheDir>/lifecycle-cache.flock) → L3 (<ConfigDir>/lifecycle-config.flock)`
    - **第二层（子系统内部锁，恒在全部所需第一层锁之后获取）**：`sync-state/update.flock` → `bin/agent-hud.lock`（配置锁 `config.jsonc.lock` 独立位于 `L3` 之后，绝不与上述两把锁交叉）。
  - **三阶段解耦与代际绑定**：① Stage 1 持 `L2 (LOCK_SH) → update.flock (LOCK_EX)`，持锁即刻写入 `lastAttemptUnix` 与 60s 在途租约防拉起风暴，完成检查/下载/验证暂存并在解锁前写入 `pendingAttempt{attemptId, pid, targetVersion, stagedBinPath, expectedBinSha256, createdAtUnix}`（注意 Stage 1 不持 `L1a`/`L1b`，故不阻塞 Phase A 宿主解绑与 `init`/`wire`，但按 `L2` 互斥会阻断 Phase B `purge.cache` 并保留可恢复日志）；② Stage 2 由 `BinaryManager.CommitStagedBinary` 按严格无环序一次性持 `L1a (LOCK_SH) → L1b (LOCK_SH) → L2 (LOCK_SH) → update.flock (LOCK_EX) → bin/agent-hud.lock`，校验 `pendingAttempt.attemptId` 与 `<stableBin> --version < targetVer`，流式复制至同目录独立命名暂存 `.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]`（不冲突 `reBootstrapStage`、消 `EXDEV`）重验 SHA-256，写持久化事务 `<DataDir>/bin/.agent-hud-publish-tx.json`（状态机 `prepared → old_moved → new_activated → provenance_committed`）执行原子替换（Windows rename-aside `.agent-hud.old.<ts>.<pid>.<4hex>.exe`，崩溃或归属写失败均可自愈或回滚），写 `.agent-hud-managed.json` 后写 `update.json` 并逆序解锁；③ Stage 3 解锁后由 `PostApplyRunner` 先验证 `<stableBin>` 非符号链接且活 SHA-256 == `committedSHA256` 再拉起新二进制 `update --post-apply --from-version <old> --expected-version <new> --expected-sha256 <sha> --json`（10s 有界），各资产在自身写锁内复核当前稳定摘要/代际，已被更新版本接管时返 `superseded` 绝不回写旧资产。
- **[代理选择] `AGENT_HUD_DATA_DIR` 严格绝对路径与跨语言防降级一致**：Go `paths.DataDir(env)`、`adapters/pi/binary.ts` 与 `scripts/ensure-binary.{sh,ps1}` 统一要求 `AGENT_HUD_DATA_DIR` 必须为有效绝对路径（拒绝相对路径与 Windows 盘符相对形式如 `C:foo`，保留合法尾随空格，非法值在 `BinaryManager`/`PathManager` fail-closed）；`BinaryManager.InstallToStable` 与 `ensure-binary.{sh,ps1}`（非 `AGENT_HUD_FORCE=1` 时）默认不降级已存在、归属有效且 SemVer 严格更高的稳定二进制（返回 `up_to_date` / `newer_stable_preserved`）。
- **[代理选择] `ensure-binary.{sh,ps1}` 维持纯获取原语，用户入口统一委托 Go `PathManager`**：升级 `scripts/install.sh`（支持 `--no-modify-path` 与 `--wire <host>` 任意顺序）并新增对称 `scripts/install.ps1`（支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`）；`agent-hud setup [--no-modify-path]` 与 `agent-hud config --wizard [--no-modify-path]` 复用既有 `WizardOptions.Env`，完成保存时持 `L1a (LOCK_SH)` 事务锁依次执行 `InstallToStable` → `PathConfigurator.InstallPath`（硬 I/O 错误作非致命告警，退出 `AltScreen` 后输出摘要与 `pathGuidance`）→ 保存配置 → 绑定所选宿主。`AGENT_HUD_NO_MODIFY_PATH=1` 仅抑制正向接入与自动修复，绝不阻断显式 `path uninstall` 或 `uninstall --purge-binary`。
- **[代理选择] 共享纯领域 SemVer 模块与 `bump-version.py --verify-sync` 补齐**：在 `internal/domain/semver` 提供纯 Go 零依赖 SemVer 2.0.0 严格解析与比较器（供 `update` 与 `daemon/shutdown.go` 复用），并将 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go` 纳入 `scripts/bump-version.py` 的 `verify_manifest_sync()` 校验；更新失败退避阶梯采用 `[300, 900, 3600, 14400]` 秒（5m/15m/1h/4h）。

## 冻结接口与 JSON 契约

### 1. JSON 公共契约

所有新增与扩展 DTO 均经既有递归输出脱敏投影处理（路径 `RedactPathSensitive`，自由文本 `RedactText`）；全部切片字段空时显式序列化为 `[]`（无 `null`）；诊断布尔字段无 `omitempty`；参数错（退出码 `2`）且传 `--json` 时仅向 stdout 输出单行 `{"ok":false,"errorCode":"invalid_args","error":"..."}` 且 stderr 为空。

### 2. CLI 命令与优先级决策表

- **`agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`**
  - 参数校验（退出码 `2`）：缺子动作、未知子动作、未知 flag、多余位置参数，或 `--no-modify-path` 与 `status`/`uninstall` 并传。
  - `status`：纯只读无锁，返回 `port.PathConfigReport`（`action` 为 `"configured"|"already_in_path"|"missing"`，退出码 `0`）。
  - `install`：未跳过时若稳定二进制缺失或 `DataDir` 非法，fail-closed 返回 `ok=false, action="failed", reason="stable_binary_missing|invalid_data_dir"`（退出码 `1`）；已就位时幂等接入，返回退出码 `0`（`installed`/`up_to_date`/`already_in_path`/`skipped`[含 `opt_out`/`skipped_foreign`/`skipped_symlink`/`skipped_corrupt_marker`/`skipped_concurrent_modification`]）或 `1`（硬 I/O 错误、`partial_failure` 回滚不完整或 `ErrUninstallInProgress`）。
  - `uninstall`：不受 `AGENT_HUD_NO_MODIFY_PATH=1` 阻断，按归属可逆清理，返回退出码 `0`（`removed`/`skipped`/`manual_required`）或 `1`（硬 I/O 错误或 `ErrUninstallInProgress`）。
- **`agent-hud update [--check] [--force] [--background] [--post-apply] [--from-version <v>] [--expected-version <v>] [--expected-sha256 <hex>] [--host <h>] [--offline] [--config <path>] [--cwd <dir>] [--json]`**
  - **参数互斥（退出码 `2`）**：`--post-apply` 与 `--check`/`--background`/`--force`/`--offline` 互斥；`--from-version`/`--expected-version`/`--expected-sha256` 脱离 `--post-apply` 单独传入非法；`--background` 与 `--force`/`--check` 互斥；非法 `--host`、未知 flag 或多余位置参数非法。
  - **统一冷却判定公式**（热路径 `RenderService` 与 `UpdateService` 规则 4 共用）：
    - 退避期（`failureCount > 0`）：冷却中 ⇔ `now < nextAllowedUnix`。
    - 正常期（`failureCount == 0`）：令 `anchor = max(lastCheckUnix, lastAttemptUnix)`；若 `anchor > 0` 且 `nextAllowedUnix > 0`，冷却中 ⇔ `now < min(nextAllowedUnix, anchor + interval)`；若 `anchor > 0` 且 `nextAllowedUnix == 0`，冷却中 ⇔ `now < anchor + interval`；若 `anchor == 0 && nextAllowedUnix > 0`，冷却中 ⇔ `now < nextAllowedUnix`；若 `anchor == 0 && nextAllowedUnix == 0`，立即到期。
  - **严格优先级决策表**：
    - **规则 0（最高优先，`--post-apply` 本地分流，零网络）**：直接跳过离线策略与 `update.flock`。先核验当前运行版本及稳定二进制非符号链接且活 SHA-256 精确匹配 `--expected-sha256`（若显式传入）且稳定二进制版本未高于自身版本（否则返 `ok=true, action="skipped", reason="superseded"` 退出码 `0` 零写盘）；随后依次执行 5 项本地受控保守联动（每项在自身写锁内复核稳定摘要未漂移），返回 `action="post_applied"`、`postApplyActions`（非致命告警项记 `status="failed"|"skipped"` 仍返 `ok=true` 退出码 `0`；仅遇 `ErrUninstallInProgress` 返 `ok=false, action="failed", reason="uninstall_in_progress"` 退出码 `1`）。
    - **规则 1（离线与配置异常 Fail-Closed，零网络，`--force` 不可绕过）**：含 `--host <h>` 对应的 `hostOverrides.<h>.behavior.offline = true`、`--offline`、`AGENT_HUD_OFFLINE=1`、`behavior.offline=true` 或配置加载校验失败 → 返回 `ok=true, offline=true, action="skipped", reason="offline"`，退出码 `0`。
    - **规则 2（卸载锁占用）**：获取 `L2` 或 Stage 2 获取 `L1a`/`L1b` 遇 `ErrUninstallInProgress` → 返回 `action="failed", reason="uninstall_in_progress"`（前台返 `ok=false` 退出码 `1`，`--background` 下静默退出码 `0`）。
    - **规则 3（同缓存域单飞锁忙或活跃在途事务）**：`<CacheDir>/sync-state/update.flock` 忙，或 `update.json` 存在 `pendingAttempt` 且 `ProbePIDLiveness(pid) == LockAlive && now - createdAtUnix < 300` → 非阻塞返回 `ok=true, action="skipped", reason="already_running"`，退出码 `0`。
    - **规则 4（`--background` 后台模式，持 `update.flock` 后锁内重评含 `--host` 的 `EffectiveNetworkPolicy`）**：
      1. `update.mode == "off"` → 零网络，保留既有 `lastCheckUnix`/`lastSuccessUnix`/`nextAllowedUnix`/`latestVersion`，仅更新 `lastAttemptUnix`/`lastAction`/`lastReason`，返 `skipped (disabled)` 退出码 `0`；
      2. 命中上述统一冷却/退避公式 → 零网络，返 `ok=true, action="skipped", reason="cooldown|backoff"` 退出码 `0`；
      3. `dev`/非 SemVer 构建，或 `BinaryInstaller.CheckUpdateEligibility(env)` 返回 `repo_overlap`/`unmanaged_binary`/`invalid_data_dir` → 零网络，写入 `lastAttemptUnix = now`、`nextAllowedUnix = now + interval`、`failureCount = 0`（保持 `lastCheckUnix` 不变防误报已联网检查且彻底杜绝拉起风暴），返 `ok=true, action="skipped", reason=...` 退出码 `0`；
      4. **立即写入在途租约**：将 `lastAttemptUnix = now`、`nextAllowedUnix = now + 60` 原子落盘至 `update.json`（阻断慢速下载期间短进程热路径重复拉起）；
      5. `update.mode == "notify"` → 仅探测官方 `releases/latest`：成功写 `lastCheckUnix = lastAttemptUnix = lastSuccessUnix = now`、`failureCount = 0`、`nextAllowedUnix = now + interval` 并返 `update_available`/`up_to_date` 退出码 `0`；失败按 `[300, 900, 3600, 14400]`s 写退避并返 `ok=false, action="failed"` 退出码 `1`；
      6. `update.mode == "auto"` → 执行完整三阶段升级，成功/最新返 `updated`/`up_to_date` 退出码 `0`，失败按 `[300, 900, 3600, 14400]`s 写退避并返 `ok=false, action="failed"` 退出码 `1`。
    - **规则 5（前台显式 `--check`）**：无视 `update.mode` 与冷却/退避，直接探测官方 `releases/latest`：
      - 成功：更新 `update.json`（刷新 `latestVersion`/`lastCheckUnix`/`lastAttemptUnix`/`lastSuccessUnix`/`nextAllowedUnix=now+interval`、`failureCount=0`）；若当前版本为非 SemVer/`dev`，返回 `ok=true, action="skipped", reason="dev_build", latestVersion=<latest>, updateAvailable=false` 退出码 `0`；否则按 SemVer 返回 `update_available` 或 `up_to_date` 退出码 `0`；
      - 失败：返 `ok=false, action="failed"` 退出码 `1`，**不递增 `failureCount` 亦不污染后台退避窗口**。
    - **规则 6（前台显式 `agent-hud update`，无 `--background`/`--check`/`--post-apply`）**：
      - `update.mode == "off"` 且未传 `--force` → 零网络，返 `ok=true, action="skipped", reason="disabled"`（提示传 `--force` 显式升级）退出码 `0`；传 `--force` 时越过 `mode="off"` 继续；
      - `update.mode == "notify"` 或 `"auto"` → 用户显式请求升级，直接越过 `notify` 限制与冷却/退避执行升级；
      - `dev`/非 SemVer 构建，或 `BinaryInstaller.CheckUpdateEligibility(env)` 失败 → 零网络 fail-closed 拒覆盖，返 `ok=false, action="failed", reason="dev_build|repo_overlap|unmanaged_binary|invalid_data_dir"` 退出码 `1`（`--force` 不可绕过）；
      - 成功升级或已是最新返 `updated`/`up_to_date` 退出码 `0`，网络/白名单/校验/提交失败返 `ok=false, action="failed"` 退出码 `1`。

### 3. 冻结 DTO 结构定义（`internal/port/inbound.go` & `internal/port/outbound.go`）

- **`port.BinaryStatus` 新增字段**（保留全部既有字段）：
  - `PathEffective bool` (`json:"pathEffective"`)
  - `ManagedSymlinkPath string` (`json:"managedSymlinkPath,omitempty"`)
  - `ManagedSymlinkStatus string` (`json:"managedSymlinkStatus,omitempty"`) — `"ok"|"missing"|"broken"|"foreign"|"not_applicable"`
  - `PathConfigManaged bool` (`json:"pathConfigManaged"`)
  - `PathConfigStatus string` (`json:"pathConfigStatus,omitempty"`) — `"configured"|"already_in_path"|"missing"|"skipped_foreign"|"skipped_symlink"|"skipped_corrupt_marker"|"skipped_concurrent_modification"|"opt_out"`
  - `PathConfigTargets []string` (`json:"pathConfigTargets"`)
- **`port.BinaryInstallResult` 新增字段**：
  - `PathResult *PathConfigReport` (`json:"pathResult,omitempty"`)
- **`port.PathConfigReport`**：
  `{ok, operation ("status"|"install"|"uninstall"), action ("configured"|"missing"|"installed"|"up_to_date"|"already_in_path"|"removed"|"skipped"|"manual_required"|"partial_failure"|"failed"), reason?, error?, goos, shell, stablePath, symlinkPath?, symlinkAction?, rcAction?, rcFiles[], windowsPathAction?, windowsUserPath?, broadcastSent, reloadRequired, pathGuidance?, preservedPaths[], manualFollowups[]}`。
- **`port.FrozenRCEntry` & `port.FrozenPathManifest`**（同时供 `.agent-hud-path-managed.json` 与 `UninstallJournalTargets` 复用）：
  - `FrozenRCEntry`: `{path, shell, dirEntry, dedicatedFile, blockSha256, addedLeadingNewline}`
  - `FrozenWindowsPath`: `{entry, addedByAgentHUD}`
  - `FrozenPathManifest`: `{installGenId, goos, symlinkPath?, symlinkTarget?, rcFiles[], windowsUserPath?}`
- **`port.UninstallJournalTargets` 新增向后兼容字段**（经 `redactUninstallJournal` 脱敏，兼容旧版无此字段的 v1 日志）：
  `FrozenBinarySHA256 string`, `FrozenPath *FrozenPathManifest`, `UpdateStageDir string`。
- **`port.UninstallJournalStep` & `port.UninstallStepResult` 新增向后兼容字段**：
  - `UninstallJournalStep` 追加：`PreservedPaths []string`, `BinaryRemoved bool`（用于 `purge.binary` 细分持久化，防止中断后重装被 `--resume` 误删）。
  - `UninstallStepResult` 追加：`PreservedPaths []string` (`json:"preservedPaths"`，空序列化 `[]`，经 `redactStringSlicePath` 脱敏，并跨 `--resume` 合并保留已删 `AffectedPaths`）。
- **`port.PendingUpdateAttempt` & `port.UpdateState`（`<CacheDir>/sync-state/update.json`，`0600`）**：
  - `PendingUpdateAttempt`: `{attemptId, pid, targetVersion, stagedArchivePath?, stagedBinPath, expectedBinSha256, createdAtUnix}`
  - `UpdateState`: `{schemaVersion (1), lastCheckUnix, lastAttemptUnix, lastSuccessUnix, nextAllowedUnix, failureCount, currentVersion, latestVersion?, lastInstalledVersion?, lastAction?, lastReason?, lastError?, pendingAttempt?, postApplyWarnings[]}`。
- **`port.UpdateCheck`（新增至 `port.DoctorReport` 字段 `Update *UpdateCheck` `json:"update,omitempty"`）**：
  `{mode, offline, currentVersion, latestVersion?, updateAvailable, lastCheckUnix, nextAllowedUnix, lastAction?, lastReason?, lastError?}`。
- **`port.PostApplyAction`（对齐 `RepairAction`）**：
  `{id ("windows.old_cleanup"|"path.symlink"|"pi.package"|"host.<h>.skill"|"daemon.recycle"|"post_apply.exec"), target?, status ("fixed"|"skipped"|"failed"), message?}`。
- **`port.UpdateReport`**：
  `{ok, offline, mode, action ("updated"|"up_to_date"|"update_available"|"post_applied"|"skipped"|"failed"), reason?, errorCode?, error?, currentVersion, previousVersion?, latestVersion?, updateAvailable, binaryPath?, downloadSource? ("official"|"mirror"), nextAllowedUnix, postApplyActions[]}`。

### 4. 冻结出站与入站端口签名（严守 `internal/arch_test.go`）

- `port.PathConfigurator`：
  - `InspectPath(env map[string]string) PathConfigReport`
  - `InstallPath(ctx context.Context, env map[string]string, opts PathInstallOptions) (PathConfigReport, error)`（`PathInstallOptions{NoModifyPath bool}`）
  - `RepairManagedSymlinkIfOwned(ctx context.Context, env map[string]string) (PathConfigReport, error)`
  - `UninstallPath(ctx context.Context, env map[string]string) (PathConfigReport, error)`
  - `UninstallPathForUninstall(env map[string]string, opts PathUninstallOptions) (PathConfigReport, error)`（`PathUninstallOptions{DataLease DataExclusiveLease, FrozenPath *FrozenPathManifest, FrozenStableBinaryPath string}`，校验租约且绝不重取锁）
  - `SnapshotManagedPath(env map[string]string) (*FrozenPathManifest, bool, error)`（供卸载首次 `Plan`/`Apply` 冻结，区分不存在/损坏/权限错误；`--resume` 绝不重调）
- `port.BinaryInstaller` 扩展：
  - `CheckUpdateEligibility(env map[string]string) (reason string, ok bool)`（只读零网络检查绝对 `DataDir`、非源码仓、非符号链接常规稳定二进制且 `.agent-hud-managed.json` SHA-256 一致，否则返 `"invalid_data_dir"|"repo_overlap"|"unmanaged_binary"`）
  - `CommitStagedBinary(ctx context.Context, req BinaryCommitRequest) (BinaryCommitResult, error)`（`BinaryCommitRequest{AttemptID, StagedPath, ExpectedSHA256, TargetVersion string, Env map[string]string, AcquireUpdateLock func() (unlock func(), acquired bool, err error), VerifyAttempt func() (bool, error), OnCommitted func() error}`；`BinaryCommitResult{Action, Reason, PreviousVersion, StablePath, CommittedSHA256 string, StateSaveErr error}`）
  - `CleanupStaleOldBinaries(env map[string]string) ([]string, error)`
- `port.ReleaseFetcher`：
  - `ResolveLatestTag(ctx context.Context) (string, error)`
  - `FetchChecksums(ctx context.Context, tag string) (map[string]string, error)`
  - `DownloadArchive(ctx context.Context, req ArchiveDownloadRequest) (downloadSource string, sha256Hex string, err error)`（`ArchiveDownloadRequest{Tag, Version, GOOS, GOARCH, AssetName, ExpectedSHA256 string, Mirrors []string, MirrorFirst bool, DstPath string}`）
- `port.ArchiveVerifier`（独立出站端口，满足 `internal/arch_test.go`）：
  - `ExtractAndVerify(ctx context.Context, req ArchiveVerifyRequest) (stagedBinPath string, err error)`（`ArchiveVerifyRequest{ArchivePath, GOOS, ExpectedBinSHA256, ExpectedVersion, StageDir string}`）
- `port.PostApplyRunner`（独立出站端口，执行前核验目标非符号链接与活摘要匹配）：
  - `RunPostApply(ctx context.Context, req PostApplyRunRequest) ([]PostApplyAction, error)`（`PostApplyRunRequest{BinaryPath, FromVersion, ExpectedVersion, ExpectedSHA256 string, Env map[string]string}`）
- `port.UpdateStateStore`：`TryLock() (unlock func(), acquired bool, err error)`、`LoadState() (UpdateState, bool)`、`SaveState(state UpdateState) error`、`StageDir() string`。
- `port.BackgroundUpdateTrigger`：`TriggerUpdate(req BackgroundUpdateRequest) error`（`BackgroundUpdateRequest{ConfigPath string, IsCLIExplicitConfig bool, CWD string, NoWorkspace bool, HostID string}`，绑定**当前可信可执行文件** `os.Executable()`，绝不盲目执行未校验 `StableBinaryPath` 或裸文件名）。
- `port.ManagedAssetReconciler`：`EnsureManagedPiPackageIfOwned(expectedVersion string) (PostApplyAction, error)`（校验已安装 `.manifest.json` 版本绝不降级）。
- `port.PathUseCase` 与 `port.UpdateUseCase` 入站端口分别服务 `agent-hud path` 与 `agent-hud update`。

## 参与者与适用行为

| 参与者 | 入口 | 核心行为 | 失败/保护路径 |
|---|---|---|---|
| 终端用户（Linux/macOS/Windows） | `scripts/install.sh`、`scripts/install.ps1`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard`、`agent-hud path`、`agent-hud update` | 安装二进制（不降级更高受管版）、自动接入 `PATH` 直启、手动检查/执行更新、按需 `--no-modify-path` 跳过或卸载撤销 | 第三方/编辑器并发冲突保守跳过给指引；元数据写失败补偿回滚；源码仓/非受管/缺失二进制拒写；卸载按冻结代际可逆清理 |
| 热路径宿主进程（Claude/Agy `render`、Pi `daemon`、Codex `mcp`） | `RenderService` Step 10（`mcp` 经 220ms Winning Gate 延迟提交） | 无锁读 `<CacheDir>/sync-state/update.json`，经长驻内存 60s 防抖与统一冷却公式到期时，由**当前可信运行二进制**非阻塞脱离拉起 `update --background --host <h>`；`notify` 模式无高优告警时挂载低优 `Notice` | 零同步网络、`render`/`hook` 恒返 `0`；配置异常或 IPC 非默认 `ConfigPath` 禁触发；Stage 1 即刻写 60s 在途租约防风暴 |
| 后台脱离更新短进程 | `<currentExe> update --background --host <h>` → `PostApplyRunner`（验证摘要后拉起新二进制 `--post-apply --expected-version ... --expected-sha256 ... --json`） | 单飞锁内检查/下载/四重安全校验/两层无环锁 + 持久化事务提交（Windows rename-aside）→ 新二进制代际核验后保守联动 | 遇 `uninstall` 排他锁立即退出清理暂存；崩溃可自愈 `.old` 与归属；旧版 Stage 3 见更新版返 `superseded` 零回写 |
| 卸载引擎 | `agent-hud uninstall --plan/--apply` | 首次冻结 `FrozenBinarySHA256` + `FrozenPathManifest` + `UpdateStageDir`；Phase B 按两层无环序持排他锁，先持久化 `BinaryRemoved` 再经 `UninstallPathForUninstall` 清 PATH，并按映射表输出 `PreservedPaths` | `--resume` 检出重装新版本或代际变化返 `target_reinstalled` 保新资产；旧版 v1 日志不推断未冻结 PATH 删除；第三方与锁定 `.old` 保守保留入 `PreservedPaths` |

## 方案设计

### 1. 跨平台 `PATH` 接入、并发保护与故障补偿（`PathManager`）

- **跨 DataDir 同 `$HOME` 互斥**：在持 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud.lock` 之后、改写 `$HOME` 目标（软链/rc）前，额外获取按规范 `HomeDir` 哈希隔离的临时锁 `filepath.Join(os.TempDir(), "agent-hud-home-"+sha256(canonHome)[:16]+".lock")`（30s 过期、2s 等待，不污染 `$HOME` 或 `~/.local/bin`），避免多 `DataDir` 并发竞写同一 `$HOME`。
- **POSIX（Linux / macOS）**：
  - 受管软链位于 `${HOME}/.local/bin/agent-hud`（校验 `HOME` 与 `DataDir` 为有效绝对路径且非源码仓、非同目录）。
  - **新建软链**：直接调用 `os.Symlink(stablePath, linkPath)`（借助 OS 内核 `EEXIST` 原子拒覆盖，绝不用 `Rename` 覆盖并发出现的第三方文件！）；遇 `os.ErrExist` 转三态判定：指向 `stablePath` → `up_to_date`；指向 `stablePath` 的断链 → 核验 `Lstat`+`Readlink` 后同目录临时软链 + `Rename` 修复（`repaired`）；常规文件或其他目标软链 → `skipped_foreign`（绝不覆写）。
  - **Shell 启动文件精确优先级**（避免新建文件遮蔽用户既有启动脚本）：
    - `zsh` → `${ZDOTDIR:-$HOME}/.zshrc`
    - `bash`（`darwin`）：按 Bash 登录 shell 优先序选**首个已存在**文件：`~/.bash_profile` → `~/.bash_login` → `~/.profile`；三者均不存在时方新建 `~/.bash_profile`。
    - `bash`（`linux`）：`~/.bashrc`（交互式非登录 shell 默认加载）。
    - `fish` → `${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/agent-hud.fish`（`dedicatedFile: true`）。
    - 其余 POSIX shell → `~/.profile`。
  - **严格逐行标记块语法、编辑器并发保护与内容漂移保护**：
    - 拒绝含换行/NUL/控制符的目录路径；拒绝符号链接 rc 文件（`os.Lstat` → `skipped_symlink`）；拒绝含 UTF-8 BOM 或无法安全逐行识别的二进制文件。
    - 精确逐行匹配完整独立行 `# >>> agent-hud >>>` 与 `# <<< agent-hud <<<`（允许 CRLF/LF 并保持原换行风格）：出现多组、嵌套或单边缺失一律 fail-closed 返回 `skipped_corrupt_marker`。
    - 若原文件末尾无换行符，插入前补前置换行并记录 `addedLeadingNewline: true`。
    - 写入前保存原文件 `(SHA-256, FileInfo/SameFile, Mode)` 快照，写入经 `WriteFilePinned` 前再次核验 `os.Lstat` 非符号链接、同文件身份且实时 SHA-256 未变（若被外部编辑器并发改动则保守放弃返 `skipped_concurrent_modification` 绝不静默覆写用户编辑！）。
    - 块内精确模板（非 `$HOME/.local/bin` 时按单引号严格转义）：
      - `sh`/`bash`/`zsh`：`case ":$PATH:" in *:"$HOME/.local/bin":*) ;; *) export PATH="$HOME/.local/bin:$PATH" ;; esac`
      - `fish`：`fish_add_path --path --prepend "$HOME/.local/bin"`（若 `agent-hud.fish` 已存在且不含受管标记 → `skipped_foreign`）。
    - 持久化 `blockSha256`：卸载时若用户手工编辑了标记块内部导致实时块 SHA-256 与登记值失配，保守保留该文件返 `skipped_foreign` + `manualFollowups`；匹配时精准剥离该块（`dedicatedFile == true` 且剩余为空白时删除该文件，非独立文件始终保留）。
    - 跨 Shell 多次运行 `path install` 时按规范路径合并去重 `rcFiles[]`。
- **Windows**：
  - 拒绝含分号 `;` 或控制字符的 `<DataDir>\bin` 路径。
  - 通过 `golang.org/x/sys/windows/registry` 经 `winEnvPathStore` 接口读写 `HKCU\Environment\Path`（所有 Windows 单元/CLI 测试强制注入内存替身，绝不修改真实开发者注册表！）。
  - 类型感知比较（仅对 `REG_EXPAND_SZ` 展开环境变量如 `%LOCALAPPDATA%`/`%USERPROFILE%`/`%HOMEDRIVE%%HOMEPATH%`，`REG_SZ` 按字面量忽略大小写与末尾 `\` 比较；严格保留全部无关原始条目、首尾分号与原值类型，写后回读验证）。
  - **幂等归属继承**：先读现有 `.agent-hud-path-managed.json`——若 `<DataDir>\bin` 不在注册表且本次追加成功 → `addedByAgentHUD = true`；若已在注册表且原归属记录明确拥有同一规范条目且 `addedByAgentHUD == true` → **保持 `addedByAgentHUD = true`**；若已在注册表且无原归属记录 → `addedByAgentHUD = false`；若原记录指向不同条目 → 保守保留原记录并报漂移。
  - `SendMessageTimeoutW(HWND_BROADCAST, WM_SETTINGCHANGE, 0, "Environment", SMTO_ABORTIFHUNG, 1000ms)` 在**释放 `bin/agent-hud.lock` 之后**执行，并加外层独立 `2s` 总墙钟超时（防多顶层窗口累计卡死，超时仅置 `broadcastSent = false`）。
- **元数据落盘故障补偿**：安装期间记录本次实际执行的改动集合（新建软链、改写 rc 原字节与新字节、新增 Windows Path 条目）；若原子写 `.agent-hud-path-managed.json`（含新生成或继承的 `installGenId`）失败，逐项核对当前落盘仍与本次写入一致后自动补偿回滚；无法安全回滚时返回 `action = "partial_failure"` 并列出精确残留路径。
- **`InspectBinary` 与 `pathGuidance` 分态规则**：
  - `pathEffective = stableExists && inPath && stablePath != "" && samePathOrFile(pathResolved, stablePath)`
  - `pathShadowed = stableExists && inPath && (stableDirInPath || managedBinDirInPath || managedSymlinkOK) && !pathEffective`
  - `pathGuidance`：① `pathEffective && !pathShadowed` → 空串；② `pathConfigStatus == "configured"`（`reloadRequired == true`）→ 按**实际写入的真实文件路径**（如 `${ZDOTDIR}/.zshrc`、`${XDG_CONFIG_HOME}/fish/conf.d/agent-hud.fish`、实际选中的 `.bash_login`/`.bash_profile`）输出安全转义的重载命令（Windows 提示重开终端或 `$env:Path = ...`），绝不重复提示追加 `>>`；③ 其余未配置/跳过/遮蔽态 → 输出对应目录的手工配置指引。

### 2. 两层无环锁、持久化发布事务、安全下载校验与清扫互斥

- **全局两层严格无环锁偏序（全仓唯一规范）**：
  ```text
  Tier 1 (Lifecycle Domain Locks):  L1a (Data) → L1b (Binary) → L2 (Cache) → L3 (Config)
  Tier 2 (Subsystem Internal Locks): sync-state/update.flock → bin/agent-hud.lock
                                     (config.jsonc.lock 独立位于 L3 之后)
  ```
  - 全部调用方严守此偏序（禁止已持 `LOCK_EX` 重取同锁 `LOCK_SH`、禁止 `SH` 隐式升 `EX`、禁止持 Tier 2 反向取 Tier 1）。
- **官方 HTTPS 域名白名单与四重安全门禁**：
  - `releases/latest` 探测：`GET https://github.com/FlameMida/agent-hud/releases/latest`（`CheckRedirect` 返回 `http.ErrUseLastResponse`，超时 `10s`，拒非 3xx/userinfo/非默认端口），仅接受 `Location` 解析为 `https://github.com/FlameMida/agent-hud/releases/tag/(v[0-9]+\.[0-9]+\.[0-9]+)$`。
  - `checksums.txt` 拉取：`GET https://github.com/FlameMida/agent-hud/releases/download/<tag>/checksums.txt`（超时 `15s`，`io.LimitReader(..., 1<<20+1)` 命中 `N+1` 字节明确拒收），重定向最多 `5` 跳、每跳强制 `https://`、剥离跨域敏感头（`Authorization`/`Cookie`/`Proxy-Authorization`）、拒 userinfo/非默认端口，主机严格属于 5 域集合：`github.com`、`objects.githubusercontent.com`、`release-assets.githubusercontent.com`、`github-releases.githubusercontent.com`、`raw.githubusercontent.com`；解析时拒绝重复冲突摘要，且必须同时包含目标平台归档摘要与裸二进制摘要。
  - 平台归档下载（`ReleaseFetcher.DownloadArchive`）：候选源解析与 `ensure-binary.{sh,ps1}` 100% 对齐（空格/逗号分隔、`{url}`/`{asset}`/`{version}`/`{os}`/`{arch}` 模板、区分 `AGENT_HUD_MIRRORS` 未设 vs 显式空串/`none`/`off`、`AGENT_HUD_MIRROR_FIRST=1`）；仅接受 `200 OK`，每跳强制 `https://`（最多 `5` 跳，剥离敏感头，单源超时 `45s`，`64 MiB + 1` 哨兵字节超限明确拒收）；在源循环内逐源流式比对官方 `ExpectedSHA256`，失配即删 `DstPath` 切下一源。
  - 归档解压与版本验证（`ArchiveVerifier.ExtractAndVerify`）：扫描真实发布归档（允许 `LICENSE`/`README.md` 等旁路文件但限制总条目 `<= 128` 且总展开字节 `<= 64 MiB + 1`）；拒绝任何路径穿越、硬链接（`TypeLink`）、符号链接、设备文件与重复目标二进制条目；唯一匹配常规二进制（POSIX `agent-hud` / Windows `agent-hud.exe`）提取至 `.stage-<pid>-<ts>-<rand8hex>.bin|.exe`（`0700`）并校验二次官方二进制 SHA-256；**仅在全部前置校验通过后**以 `5s` 超时、极简环境与 1 KiB stdout 上限执行暂存二进制 `--version`（任何前置校验失败时 `--version` 调用次数严格为 `0`）。
- **持久化发布事务与崩溃自愈（`.agent-hud-publish-tx.json`）**：
  - 统一用于 `CommitStagedBinary` 与 `InstallToStable`（均在 `bin/agent-hud.lock` 内先执行 `recoverInterruptedPublishTx(binDir)`）：
    - `prepared`：将源/暂存二进制流式复制至同目录 `.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]`（不匹配 `reBootstrapStage`、消 `EXDEV`）重验 SHA-256，写 `.agent-hud-publish-tx.json`（`state: "prepared"`）。
    - `old_moved`（Windows）：将当前 `agent-hud.exe` 重命名为同目录 `.agent-hud.old.<ts>.<pid>.<4hex>.exe`，更新 tx 为 `old_moved`。
    - `new_activated`：将 `.agent-hud.upd.*` 重命名为 `agent-hud[.exe]`（失败时 Windows 立刻将 `.old` 迁回 `agent-hud.exe` 并清 tx；若回滚亦失败则保留 tx 与 `.old` 供恢复），更新 tx 为 `new_activated`。
    - `provenance_committed`：原子写出 `.agent-hud-managed.json`（若写失败：优先尝试回滚旧二进制；若无法回滚则保留 `state: "new_activated"` 的 tx 供下次入口自动补齐归属元数据，绝不遗留失管二进制），最后删除 `.agent-hud-publish-tx.json`！
  - **恢复规则**：下次任意入口（`InstallToStable`/`CommitStagedBinary`/`CleanupStaleOldBinaries`/`SweepOrphans`/`doctor --fix`/Windows `ensure-binary.ps1`）检测到 `.agent-hud-publish-tx.json` 时：若稳定文件缺失且 `tx.oldName` 存在 → 自动迁回 `agent-hud.exe`；若稳定文件匹配 `tx.newSha256` 且归属缺失/旧摘要 → 自动补写 `.agent-hud-managed.json` 并清 tx；**稳定二进制缺失、归属不完整或 tx 未闭合时，绝对禁止清扫任何 `.agent-hud.old.*.exe` 或 `.agent-hud.upd.*`！**
- **Stage 1→2→3 与热路径防风暴闭环**：
  - 长驻进程（`daemon`/`mcp`）维护进程内按缓存域的 60s 短时触发防抖；Stage 1 获 `update.flock` 后即刻写 `lastAttemptUnix = now, nextAllowedUnix = now + 60`（防短进程热路径重复拉起）。
  - Stage 1 解锁前将 `pendingAttempt`（含随机 `attemptId`、PID、目标版本、暂存路径与预期摘要）写入 `update.json`；Stage 2 重取 `update.flock` 后先验 `pendingAttempt.attemptId == myAttemptID`（失配即清理自身暂存退出，绝不覆盖新尝试状态）；`OnCommitted` 清除 `pendingAttempt` 并写入最终状态。
  - Stage 3 由 `PostApplyRunner` 执行前校验 `<stableBin>` 非符号链接且活 SHA-256 == `committedSHA256`，以 `10s` 超时调用 `--post-apply --from-version <old> --expected-version <new> --expected-sha256 <sha> --json`；`--post-apply` 每一子项在自身写锁内复核代际，已被更新版本接管时返回 `superseded` 零回写。
- **并发清扫零竞态（`SweepOrphans` 与 `CleanupStaleOldBinaries`）**：
  - `SweepOrphans` 按 `L1a → L1b（仅 <DataDir>/bin 为已存在真实目录时取锁）→ L2 → L3` 获取全部所需 Tier 1 共享锁，随后按需获取 Tier 2 锁。
  - 清扫 `<CacheDir>/update-stage/`（正则 `^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$`）：先非阻塞试取 `sync-state/update.flock (LOCK_EX|LOCK_NB)`（忙则跳过）；获锁后读取 `update.json` 排除活跃 `pendingAttempt` 引用文件，仅当创建 `<pid>` 为 `LockDead` 或（`LockUnknown && age > 600s`）时删除（活 PID 绝不误删），随即释放 `update.flock`。
  - 清扫 `<DataDir>/bin/`（`.agent-hud.old.<ts>.<pid>.<4hex>.exe` 与孤儿 `.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]`）：以 `50ms` 试取 `bin/agent-hud.lock`（忙则跳过）；先执行 `recoverInterruptedPublishTx` 并确认无未闭合 tx、稳定二进制存在且与 `.agent-hud-managed.json` 匹配，再按文件名 `<ts>`/`<pid>` 仅删 `LockDead || (LockUnknown && now-ts >= 60s)` 文件（遇 Windows 锁定静默跳过）。

### 3. `uninstall --apply --purge-binary` 冻结代际、`--resume` 防重装误删与映射表

1. 首次 `Plan`/`Apply` 调用 `ResolveBaseTargets()`（纯目录解析）+ `SnapshotManagedPath(env)` + 现役稳定二进制 SHA-256，将 `FrozenBinarySHA256`、`FrozenPath`（含 `installGenId`、全量 `RCFiles[]{path, shell, dirEntry, dedicatedFile, blockSha256, addedLeadingNewline}`、`WindowsUserPath`）与 `UpdateStageDir` 冻结进 `UninstallJournalTargets`；`--resume` 绝不再调用 `SnapshotManagedPath`，仅校验核心目录与已冻结 PATH 父目录未漂移或被替换成非预期符号链接，且兼容旧版无此字段的 v1 日志（旧版日志不推断删除未冻结 PATH）。
2. **`purge.binary` 严格分支与代际保护**：
   - **未闭合发布事务保护**：若存在未闭合 `.agent-hud-publish-tx.json` 且关联活跃 PID，fail-closed 返 `failed`。
   - **中断重装保护（`--resume`）**：
     - 若 `step.BinaryRemoved == true` 且磁盘重新出现稳定二进制，或 `.agent-hud-path-managed.json` 的 `installGenId != FrozenPath.InstallGenID` → 保留全部新安装资产，返 `manual_required`（`reason/message` 含 `target_reinstalled`，入 `PreservedPaths` + `ManualFollowups`），**绝不删除新版本**！
     - 若 `step.BinaryRemoved == false` 且现役稳定二进制存在但实时 SHA-256 != `FrozenBinarySHA256` → 同样保留返 `manual_required`（`target_reinstalled`）。
   - **分支 1（稳定二进制存在且因源码仓/无归属/Windows 运行锁定保留）**：返 `manual_required`（退 `0`），同步保留受管 PATH 与 `.agent-hud-path-managed.json`。
   - **分支 2（稳定二进制存在、归属与代际匹配）**：先 `root.Remove(binName)`（遇 Windows 锁定回落分支 1）→ **立即将 `step.BinaryRemoved = true` 持久化进 `uninstall-journal.json`** → 调用 `UninstallPathForUninstall(env, {DataLease, FrozenPath, FrozenStableBinaryPath})` → 按下表处置并输出 `PreservedPaths`。
   - **分支 3（稳定二进制已不存在，如外部已删或上次 `BinaryRemoved == true` 后 `--resume`）**：核验未重装（无新 `installGenId`）后，继续对冻结 PATH 产物与 `.old` 按下表执行清理；全部为空方返回 `skipped`。

| `UninstallPathForUninstall` 结果 | `purge.binary` `Status` | 退出码 | `.agent-hud-path-managed.json` | `.agent-hud-managed.json` / `.old` | `uninstall-journal.json` |
|---|---|---|---|---|---|
| 全部清理或已无残留 | `"done"`（Branch 3 无任何清理项时 `"skipped"`） | `0` | 删除 | 删除（若仅 `.old` 锁定则转下末行） | 正常收尾删除 |
| 第三方占坑 / 软链 rc / 用户改动受管块 / Windows 既有条目保守跳过 | `"done"`（保留路径入 `PreservedPaths` + `ManualFollowups`） | `0` | 删除 | 删除 | 正常收尾删除 |
| rc 标记块损坏（`skipped_corrupt_marker`）或重装代际冲突（`target_reinstalled`） | `"manual_required"`（保留路径入 `PreservedPaths` + `ManualFollowups`） | `0` | 损坏块时删；重装冲突时保留新记录 | 重装冲突时保留新记录 | 正常收尾删除 |
| 文件系统/注册表硬 I/O 失败（`failed`） | `"failed"`（`BinaryRemoved=true` 与已删二进制入 `AffectedPaths`） | `1` | **保留** | **延后至 `--resume` 分支 3 删除** | **保留（供 `--resume` 续接）** |
| PATH 清理完毕但仅残余 `.agent-hud.old.*.exe` 被 Windows 锁定 | `"manual_required"`（锁定 `.old` 入 `PreservedPaths` + `ManualFollowups`） | `0` | 已删除 | 删 `.agent-hud-managed.json`，保留锁定 `.old` | 正常收尾删除 |

## ADDED Requirements

### Requirement: 跨平台受管 `PATH` 自动接入与独立控制（`agent-hud path`）

系统 SHALL 通过单一 Go `PathConfigurator` 在 Linux、macOS 与 Windows 上提供幂等、三态保护、元数据失败可补偿回滚且可逆的用户级 `PATH` 接入（POSIX 经内核 `os.Symlink` 建 `~/.local/bin/agent-hud` 软链并按实际启动文件优先级写入带摘要与并发快照校验的唯一配对 shell rc 标记块，Windows 维护保留 `REG_EXPAND_SZ` 且幂等继承 `addedByAgentHUD` 的用户级 `HKCU\Environment\Path` 并于锁外有界广播 `WM_SETTINGCHANGE`），经 `agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`、安装脚本及生命周期命令调用，且 SHALL 在正向接入遇到 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 时跳过、在稳定二进制缺失或 `AGENT_HUD_DATA_DIR` 非绝对路径时 fail-closed。

#### Scenario: Linux 已有 `~/.local/bin` 在 `PATH` 中时零修改 shell rc
- **GIVEN** Linux 环境且 `~/.local/bin` 已包含在 `PATH` 中，`<DataDir>/bin/agent-hud` 已安装且 `~/.local/bin/agent-hud` 不存在
- **WHEN** 执行 `agent-hud path install --json`
- **THEN** 系统经直接 `os.Symlink` 创建 `~/.local/bin/agent-hud` 指向 `<DataDir>/bin/agent-hud`，不创建或修改任何 shell rc 文件（`rcAction == "already_in_path"`、`reloadRequired == false`），写入带 `installGenId` 的 `<DataDir>/bin/.agent-hud-path-managed.json`，且退出码为 `0`

#### Scenario: macOS `zsh`/`.bash_login` 优先级、跨 Shell 增量写入、无末尾换行补齐与真实路径重载指引
- **GIVEN** macOS 环境、`ZDOTDIR` 指向自定义目录、`~/.local/bin` 不在 `PATH` 中，且 `$ZDOTDIR/.zshrc` 末尾无换行符；另有 macOS `bash` 环境已存在 `~/.bash_login`（无 `~/.bash_profile`）
- **WHEN** 连续两次在 `zsh` 下执行 `agent-hud path install --json`，随后切 `SHELL=/bin/bash` 再执行一次
- **THEN** 首次在 `$ZDOTDIR/.zshrc` 补前置换行后追加受管块、返回 `reloadRequired == true` 与基于真实 `$ZDOTDIR/.zshrc` 的安全转义 `source` 指引；第二次返回 `up_to_date` 且字节不变；第三次修改既有 `~/.bash_login`（不新建遮蔽性的 `~/.bash_profile`）并在 `rcFiles[]` 中合并保留两份记录与各自 `blockSha256`

#### Scenario: POSIX 竞态与三态保护拒绝覆写第三方文件、第三方软链、符号链接 rc、并发编辑器保存及已改动受管块
- **GIVEN** 情形 A：`~/.local/bin/agent-hud` 为非受管常规文件或指向别处的软链（含并发创建的第三方文件）；情形 B：`~/.zshrc` 为符号链接或在写前被外部编辑器并发改写；情形 C：`conf.d/agent-hud.fish` 无受管标记；情形 D：用户手工修改了受管标记块内部后执行卸载
- **WHEN** 情形 A–C 执行 `agent-hud path install --json`，情形 D 执行 `agent-hud path uninstall --json`
- **THEN** 所有第三方与用户修改文件保持原样零覆写，分别返回 `skipped_foreign`/`skipped_symlink`/`skipped_concurrent_modification` 与可读指引；若元数据落盘失败则回滚本次已写入且未漂移的改动

#### Scenario: POSIX shell rc 标记块损坏、稳定二进制缺失或相对 `AGENT_HUD_DATA_DIR` 时 fail-closed 保护
- **GIVEN** 情形 A：`~/.bashrc` 仅含开始标记或含重复标记块；情形 B：`<DataDir>/bin/agent-hud[.exe]` 不存在；情形 C：`AGENT_HUD_DATA_DIR=relative/dir`
- **WHEN** 执行 `agent-hud path install --json`（情形 A 亦测 `path uninstall --json`）
- **THEN** 情形 A 不改 `~/.bashrc` 返 `skipped_corrupt_marker`；情形 B/C 不建软链不写注册表，返回 `ok == false`、`action == "failed"`、`reason == "stable_binary_missing"|"invalid_data_dir"` 与退出码 `1`

#### Scenario: Windows `HKCU\Environment\Path` 保留 `REG_EXPAND_SZ`、重复安装幂等继承 `addedByAgentHUD` 且不误删用户既有条目
- **GIVEN** Windows 环境下（测试强制内存 `winEnvPathStore`）用户级 `HKCU\Environment\Path` 为 `REG_EXPAND_SZ` 且包含 `%USERPROFILE%\bin`
- **WHEN** 连续两次执行 `agent-hud path install --json`，随后执行 `agent-hud path uninstall --json`
- **THEN** 首次追加 `<DataDir>\bin` 保留 `REG_EXPAND_SZ`、写后回读验证、记录 `addedByAgentHUD: true` 并于锁外有界广播 `WM_SETTINGCHANGE`；第二次幂等识别已有归属**保持 `addedByAgentHUD: true`**；卸载时仅移除 `<DataDir>\bin` 并保留 `%USERPROFILE%\bin` 与 `REG_EXPAND_SZ`；若安装前 `<DataDir>\bin` 已存在且无既有归属，记录 `addedByAgentHUD: false` 且卸载不移除

#### Scenario: `--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1` 仅跳过正向接入而不阻断显式卸载
- **GIVEN** 设置 `AGENT_HUD_NO_MODIFY_PATH=1` 或传入 `--no-modify-path`
- **WHEN** 分别执行 `agent-hud init --apply`、`agent-hud setup --no-modify-path`、`scripts/install.sh`、`scripts/install.ps1`、`agent-hud path install`，以及在设置 `AGENT_HUD_NO_MODIFY_PATH=1` 下执行 `agent-hud path uninstall`
- **THEN** 所有正向接入路径均不改软链/rc/注册表并返回 `opt_out` 与只读 `pathGuidance`；显式 `agent-hud path uninstall` 仍正常按归属移除此前创建的受管 PATH 产物

---

### Requirement: 静默更新检查、官方锚定四重校验下载与 `agent-hud update` CLI

系统 SHALL 提供 `agent-hud update [--check] [--force] [--background] [--post-apply] [--from-version <v>] [--expected-version <v>] [--expected-sha256 <hex>] [--host <h>] [--offline] [--config <path>] [--cwd <dir>] [--json]`，按冻结优先级决策表、含 `--host` 的 Fail-Closed `EffectiveNetworkPolicy` 与 `<CacheDir>/sync-state/update.flock` 单飞退避执行更新：仅从官方 `github.com` 解析最新稳定版 tag（严格 `vX.Y.Z`）并从精确 5 主机官方白名单拉取严格无冲突 `checksums.txt`，经 `ReleaseFetcher.DownloadArchive` 支持 `AGENT_HUD_MIRRORS` HTTPS 镜像逐源校验回退，经 `ArchiveVerifier` 完成防穿越/防硬软链/防重复条目/防膨胀解压、二次二进制 SHA-256 校验，且仅在全部前置校验通过后执行暂存二进制 `--version` 验证。

#### Scenario: 官方 `checksums.txt` 拦截篡改镜像并回退可用源，前置失败时零执行 `--version`
- **GIVEN** 本地受管稳定二进制为 `2.0.2`，官方 `releases/latest` 重定向至 `v2.0.3` 且官方白名单 `checksums.txt` 返回有效归档+裸二进制双摘要，首个镜像返回篡改归档、次选源返回真实含 `LICENSE`/`README.md` 的合法归档；另构造含硬链接/重复二进制项/冲突摘要的恶意样本
- **WHEN** 执行 `agent-hud update --json` 与 `ArchiveVerifier.ExtractAndVerify`
- **THEN** 正常路径拒绝首个篡改镜像并清理暂存，切次选源通过四重门禁升级至 `2.0.3`（退出码 `0`）；恶意样本在执行 `--version` 前即 fail-closed 拒收（版本探测调用次数严格为 `0`）

#### Scenario: 全部源校验失败或 `checksums.txt` 重定向至非白名单域名/超 `N+1` 哨兵字节时 fail-closed 中止并退避
- **GIVEN** 官方 `checksums.txt` 重定向至非白名单第三方主机、降级 `http://`、超 `1 MiB + 1` 字节，或所有候选归档均未通过 SHA-256 校验
- **WHEN** 执行 `agent-hud update --json`
- **THEN** 系统立即中止并返回退出码 `1`，写入退避状态（`failureCount++`、`nextAllowedUnix` 按 `[300, 900, 3600, 14400]` 秒递增），`<DataDir>/bin/agent-hud[.exe]` 与 `.agent-hud-managed.json` 字节完全不变，且 `<CacheDir>/update-stage/` 无残留文件

#### Scenario: `update.mode`、前台显式执行、`--force`、冷却、退避、宿主离线与参数互斥严格按决策表执行
- **GIVEN** 本地受管二进制为 `2.0.2` 且官方最新稳定版为 `2.0.3`
- **WHEN** 依次测试：① `mode="notify"` 下前台运行 `agent-hud update`；② `mode="off"` 下前台运行 `agent-hud update` 与 `agent-hud update --force`；③ 冷却期内分别运行 `agent-hud update --background` 与前台 `agent-hud update --check`（含失败不污染后台 `failureCount`）；④ `mode="notify"` 后台探测失败写退避；⑤ `hostOverrides.claude.behavior.offline = true` 下运行 `agent-hud update --background --host claude`；⑥ `dev` 构建前台 `--check`；⑦ 互斥参数组合（`--background --force`、`--post-apply --check`、单独 `--expected-sha256`）
- **THEN** ① 前台升级至 `2.0.3`（退 `0`）；② 未带 `--force` 返 `skipped (disabled)` 退 `0`，带 `--force` 升级至 `2.0.3` 退 `0`；③ `--background` 零网络返 `skipped (cooldown)` 退 `0`，前台 `--check` 越过冷却且失败不污染退避；④ `notify` 后台失败按阶梯写退避返 `1`；⑤ Claude 宿主离线零网络返 `skipped (offline)` 退 `0`；⑥ `dev` 前台 `--check` 返 `ok=true, action="skipped", reason="dev_build", latestVersion="2.0.3"` 退 `0`；⑦ 互斥参数均输出单行 JSON 错误信封（stderr 为空）并退 `2`

#### Scenario: Fail-Closed 离线、配置异常、`dev` 构建与非受管/源码仓二进制严格阻止更新且防拉起风暴
- **GIVEN** 满足以下任一条件：`AGENT_HUD_OFFLINE=1`、`behavior.offline = true`、配置异常、当前版本为 `"dev"`、`<DataDir>` 重叠源码仓、非绝对 `AGENT_HUD_DATA_DIR` 或 `.agent-hud-managed.json` 缺失/摘要失配
- **WHEN** 分别以 `--background` 与前台显式 `agent-hud update`（含 `--force`）执行，随后再次触发热路径 `render`，以及在离线配置下执行 `--post-apply`
- **THEN** 离线/配置错零网络返 `skipped (offline)` 退 `0`；`dev`/源码仓/非受管在 `--background` 下写入 `lastAttemptUnix = now` + `nextAllowedUnix = now + interval`（保 `lastCheckUnix == 0`）使后续 `render` 命中冷却零风暴，前台显式升级返 `1`；`--post-apply` 零网络执行不受离线策略阻断

---

### Requirement: 两层无环锁原子提交、持久化发布事务崩溃自愈、清扫互斥与代际绑定后置联动

系统 SHALL 严守全局两层无环锁偏序（`L1a → L1b → L2 → L3 → update.flock → bin/agent-hud.lock`），经 `BinaryManager.CommitStagedBinary` 同目录复制至独立命名 `.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]` 重验 SHA-256 并经持久化 `.agent-hud-publish-tx.json` 事务完成原子发布与崩溃/归属失败自愈（Windows rename-aside `.agent-hud.old.<ts>.<pid>.<4hex>.exe`，`InstallToStable` 同步复用且默认不降级更高稳定版），保证 `SweepOrphans` 与 Stage 1/2 零竞态，并在解锁后经 `PostApplyRunner` 核验稳定摘要拉起新二进制执行代际绑定 `--post-apply --json`。

#### Scenario: 慢速下载期间并发 `SweepOrphans`、重复更新或启动 `uninstall` 时零误删且锁序零反转
- **GIVEN** 更新 A 处于 Stage 1（持 `L2 SH → update.flock EX`，写入 60s 在途租约与 `pendingAttempt`）向 `<CacheDir>/update-stage/` 写入超 600s 的暂存文件（PID 仍存活），并发触发 `SweepOrphans` 与更新 B，随后 Stage 1 解锁后 `uninstall --apply` 抢先取得 `L1a (LOCK_EX)`
- **WHEN** 并发 `SweepOrphans` 扫描、更新 B 进入 Stage 1、更新 A 进入 Stage 2
- **THEN** `SweepOrphans` 按 `L1a → L1b → L2 → L3 → Tier 2` 顺序运行且遇 `update.flock` 忙或活 PID/`pendingAttempt` 引用时绝不删除暂存文件；更新 B 见活跃 `pendingAttempt` 返回 `already_running` 零重复下载；更新 A 在 Stage 2 检出 `ErrUninstallInProgress`，删除自身暂存且零改 `<DataDir>/bin`

#### Scenario: Windows rename-aside 替换、中途崩溃与归属写失败均可经 `.agent-hud-publish-tx.json` 恢复且 `.old` 不被误清扫
- **GIVEN** Windows 环境下 `<DataDir>\bin\agent-hud.exe` 正在运行（原 `ModTime` 为 30 天前）
- **WHEN** 分别模拟：① 正常 rename-aside 替换；② 第一次 rename 后移入新 `.exe` 失败（含自动迁回）；③ 第一次 rename 后进程直接崩溃导致 `agent-hud.exe` 缺失且 `.agent-hud-publish-tx.json` 停留在 `old_moved`，随后触发 `SweepOrphans` 与下次启动恢复；④ 激活新 `.exe` 后 `.agent-hud-managed.json` 写失败随后触发恢复
- **THEN** ① 正常完成且不冲突 `reBootstrapStage`；② 自动将 `.old` 迁回 `agent-hud.exe`；③ `SweepOrphans` 见稳定文件缺失/未闭合 tx 绝不删除 `.old`，恢复流程将 `.old` 迁回 `agent-hud.exe`；④ 恢复流程自动补齐新摘要的 `.agent-hud-managed.json` 并清理 tx，绝不遗留失管二进制

#### Scenario: 阶段 3 经 `PostApplyRunner` 校验身份后执行代际绑定联动，旧版延迟到达返 `superseded` 零回写
- **GIVEN** 情形 A：新二进制（`2.0.3`）已提交落盘，Claude 持有受管且未 `skillOptOut` 的 `SKILL.md`、Agy 的 `SKILL.md` 已被用户改动（`foreign`）、Pi 绑定受管 `<DataDir>/pi-package/`、无 `.agent-hud-path-managed.json`，且本地正运行 `2.0.2` Daemon；情形 B：`2.0.3` 的 Stage 3 尚未执行前，并发升级已将稳定槽位更新至 `2.0.4`
- **WHEN** 分别执行 `PostApplyRunner.RunPostApply` 与 `--post-apply --expected-version 2.0.3 --expected-sha256 <sha203> --json`
- **THEN** 情形 A 更新 Claude `SKILL.md` 与 `<DataDir>/pi-package/`、保留 Agy 用户改动、不新建未登记软链/rc、停机旧版 `2.0.2` Daemon（`2.1.0` 不停机）；情形 B 检出稳定摘要/版本已被 `2.0.4` 取代，返回 `skipped (superseded)` 且零回写任何 `2.0.3` 资产

---

### Requirement: 跨平台对称安装脚本（`scripts/install.sh` 与新增 `scripts/install.ps1`）

系统 SHALL 保持 `scripts/ensure-binary.{sh,ps1}` 作为仅向 stdout 输出安装路径的纯二进制获取原语（且非 `AGENT_HUD_FORCE=1` 时不降级已存在归属有效且 SemVer 更高的稳定二进制，并统一校验绝对 `AGENT_HUD_DATA_DIR`），并在 `scripts/install.sh`（POSIX，支持 `--no-modify-path` 与 `--wire <host>` 任意顺序）与新增的对称 `scripts/install.ps1`（Windows，支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`）中在获取二进制后默认调用 `"$BIN_PATH" path install` 完成终端直启接入并输出生效提示。

#### Scenario: `scripts/install.sh` 与 `scripts/install.ps1` 默认完成安装与 PATH 接入，且不降级更高受管版本
- **GIVEN** 隔离的临时用户主目录与有效二进制源，以及已存在归属有效 `2.0.3` 二进制运行 `2.0.2` 引导脚本的场景
- **WHEN** 分别运行 `scripts/install.sh`（及 `--no-modify-path`）、`scripts/install.ps1`（及 `-NoModifyPath`）与旧版 `ensure-binary.{sh,ps1}`
- **THEN** 默认安装后落盘并经 `"$BIN_PATH" path install` 接入 PATH，跳过参数时不改 PATH；非 `AGENT_HUD_FORCE=1` 时旧版脚本保留 `2.0.3` 不降级

## MODIFIED Requirements

### Requirement: 无头初始化探测与分步幂等应用（`agent-hud init`）（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；默认接入受管 `PATH`、新增 `--no-modify-path`、`.test` 跳过、不降级更高稳定版、非致命 PATH 告警与修正 `InspectBinary` 判定）

`agent-hud init --apply` SHALL 在稳定二进制落盘或确认就位后（`InstallToStable` 复用持久化事务/rename-aside 且不降级更高受管稳定版；排除 `--no-install-binary`、`binRes.Action == "skipped"` 如 Go `.test` 二进制、以及 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1`）调用 `PathConfigurator.InstallPath` 配置终端直启 `PATH`（硬 I/O 错作非致命告警记录至 `Binary.PathResult`，不阻断配置保存与宿主接线），并在 `BinaryStatus` 中报告受管软链与 `PATH` 配置状态（`pathShadowed` 仅在 `stableExists` 为真时触发）；`init --detect` 保持纯只读无锁。

#### Scenario: `init --apply` 默认安装二进制并配置受管 PATH，支持 `--no-modify-path`、`.test` 跳过、防降级与非致命 I/O 降级
- **GIVEN** 隔离环境下的首次无头初始化（含注入正常可执行文件、已有更高版本 `2.0.3` 受管稳定二进制、默认 `.test` 二进制与只读 `$HOME` 四种情形；Windows 均注入内存 `winEnvPathStore`）
- **WHEN** 执行 `agent-hud init --apply --hosts none --json`（及附加 `--no-modify-path`）
- **THEN** 正常可执行文件落盘并接入 PATH；已有更高受管 `2.0.3` 时不被旧二进制降级；附加 `--no-modify-path` 时跳过接入并记录 `Binary.PathConfigStatus == "opt_out"`；默认 `.test` 跳过 `InstallPath`；只读 `$HOME` 遇 I/O 错时记录非致命 `Binary.PathResult` 告警且 `init --apply` 仍正常完成

---

### Requirement: 独立终端 TUI 与非 TTY 兼容性保留（`agent-hud setup` / `agent-hud config`）— 明确与无头引擎共存边界（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；补齐 `setup` 与 `config --wizard` 保存时的事务锁稳定二进制安装、受管 `PATH` 接入与 `--no-modify-path` 支持）

`agent-hud setup [--no-modify-path]` 与 `agent-hud config --wizard [--no-modify-path]` 复用既有 `WizardOptions.Env`，完成向导保存时 SHALL 持 `L1a (LOCK_SH)` 事务锁依次调用 `InstallToStable`（即便未勾选宿主也执行，`.test` 静默跳过、不降级更高稳定版）与 `PathConfigurator.InstallPath`（尊重 `--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1`，硬 I/O 错误作非致命告警，退出 `AltScreen` 后向 stdout 输出摘要与 `pathGuidance`），再保存全局配置并绑定所选宿主，同时完整保留既有非 TTY 退出码 `2` 契约。

#### Scenario: `setup` 向导保存时同步落盘稳定二进制并接入 PATH
- **GIVEN** 用户在交互终端完成 `agent-hud setup` 第 5 步确认保存且未设 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1`（Windows 注入内存 `winEnvPathStore`）
- **WHEN** `finalizeAndSave` 执行
- **THEN** 在 `L1a (LOCK_SH)` 下将稳定二进制安装至 `<DataDir>/bin/agent-hud[.exe]` 并完成受管 PATH 接入，宿主配置绑定至稳定路径；若非 TTY 启动则仍直接返回退出码 `2`

---

### Requirement: 两阶段四锁无环内核互斥、目录句柄钉住与 `--expected-run-id` 可恢复安全卸载（`agent-hud uninstall --plan/--apply`）（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；扩展冻结代际与完整 `FrozenPathManifest`、`BinaryRemoved` 防重装误删、`PreservedPaths` 公开 DTO、`UninstallPathForUninstall` 零自冲突清理及 `update.flock`/`update-stage`/`.agent-hud.old.*.exe` 白名单）

`agent-hud uninstall --plan/--apply` SHALL 在首次 `Apply` 将 `FrozenBinarySHA256`、完整 `FrozenPathManifest`（含 `installGenId`、全量 `RCFiles` 与 `blockSha256`、`WindowsUserPath`）与 `UpdateStageDir` 冻结进 `UninstallJournalTargets`（`--resume` 绝不重读 `.agent-hud-path-managed.json` 或校验 `$SHELL`，仅验证冻结父目录未漂移，且兼容旧版 v1 日志），在 Phase B 严格沿 `L1a → L1b → L2 → L3 → Tier 2` 顺序执行 `purge.cache`（检测 `sync-state/update.flock` 并清理 `update.json` 与 `update-stage/`）与 `purge.binary`（删除二进制后立即持久化 `BinaryRemoved = true` 防 `--resume` 误删重装新版本，经 `UninstallPathForUninstall` 零锁自冲突清理并按映射表输出 `UninstallStepResult.PreservedPaths`）。

#### Scenario: `uninstall --apply --purge-binary --confirm-purge` 无自冲突清理、输出 `preservedPaths`，且中断重装后 `--resume` 绝不误删新版本
- **GIVEN** 情形 A：稳定二进制、受管软链与 `~/.zshrc` 标记块均存在（另测软链已被第三方替换）；情形 B：首次卸载删完二进制（持久化 `BinaryRemoved=true`）后因 PATH 硬 I/O 失败保留日志，用户切 `$SHELL` 执行 `--resume`；情形 C：情形 B 中断后用户重装了新版本 B（新二进制与新 `installGenId`），随后仍执行原日志 `--resume --expected-run-id <A>`；情形 D：Windows 稳定二进制运行锁定
- **WHEN** 执行 `agent-hud uninstall --apply --purge-binary --confirm-purge --json`（B/C 带 `--resume --expected-run-id`）
- **THEN** 情形 A 零锁自冲突移除全部受管产物，第三方替换软链保留并出现在 `steps[].preservedPaths`；情形 B 不报 `resume_target_drift` 续接清完残留软链与 rc 块并合并保留原 `affectedPaths`；情形 C 识别重装代际变化返回 `manual_required`（`target_reinstalled`）且**完整保留新版本 B 与新 PATH**；情形 D 返回 `manual_required` 同步保留二进制与 PATH

#### Scenario: 活跃更新与异常孤立 `update.flock` 两层防护下的 `uninstall --apply --purge-cache`
- **GIVEN** 情形 A：真实 Stage 1 活跃更新持有 `L2 (LOCK_SH) → update.flock (LOCK_EX)`；情形 B：异常进程仅持有 `update.flock (LOCK_EX)` 而未持 `L2`；情形 C：`update.flock` 空闲且存在 `update.json` 与 `update-stage/.stage-*`
- **WHEN** 执行 `agent-hud uninstall --apply --purge-cache --confirm-purge --json`
- **THEN** 情形 A 在 Phase B 域锁阶段立即 fail-closed 返回 `uninstall_in_progress`（退 `1`）并保留日志供 `--resume`；情形 B 在 `purge.cache` Pass 1 检出活跃 `update.flock` fail-closed 返 `failed`（退 `1`）；情形 C 白名单清理 `update.json` 与 `update-stage/.stage-*` 并保留 `update.flock`

---

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`；新增全局 `update` 配置块、`cli/config_lifecycle_cmd.go` 原生 JSON Patch 类型分类、`EffectiveNetworkPolicy` 门控与工作区防放宽约束）

配置模型、Schema（`schemas/config.schema.json`）、`cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind`）、`DiffProfile`、`ValidateProfile` 与 `EffectiveNetworkPolicy` SHALL 支持顶层 `update.mode`（`"auto"|"notify"|"off"`，默认 `"auto"`）与 `update.checkIntervalHours`（`1..168`，默认 `24`，支持 `config apply` 原生 JSON 整数），在全路径（`set`/`unset`/JSON Patch/JSONC 读盘）禁止 `hostOverrides.<h>.update`，且工作区 `.agent-hud.jsonc` 不得放宽全局 `update.mode`（含全局 `behavior.offline = true`）或缩短全局生效基线 `update.checkIntervalHours`（含默认基线 `24`，违者剥离并产出 `SecurityWarning`）。

#### Scenario: `config apply` 原生 JSON 整数写入 `update.*`、拒绝 `hostOverrides.*.update` 且拦截工作区放宽
- **GIVEN** 全局 `config.jsonc` 设置 `update.mode = "off"`（或 `behavior.offline = true`）且未显式设置 `update.checkIntervalHours`（基线 `24`），工作区 `.agent-hud.jsonc` 设置 `update.mode = "auto"` 与 `update.checkIntervalHours = 1`
- **WHEN** 通过 `agent-hud config apply` 传入 `{"set":{"update.checkIntervalHours":48}}` 与 `{"set":{"hostOverrides.claude.update.mode":"off"}}`，并加载工作区生效配置
- **THEN** 原生 JSON 整数 `48` 合法写入，`hostOverrides.claude.update.mode` 被拒，工作区两项放宽均被剥离并记录 `SecurityWarning` 且生效间隔仍为 `24`

---

### Requirement: 并发隔离、延迟提交与非阻塞退出（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`；热路径由当前可信运行二进制非阻塞触发后台更新、长驻 60s 防抖与 `notify` 模式低优先级 `Notice`）

`RenderService` SHALL 在热路径严格保持零同步网络与恒退出码 `0`：仅无锁读取 `<CacheDir>/sync-state/update.json`，经长驻进程 60s 内存防抖与统一冷却公式到期且 `EffectiveNetworkPolicy.UpdateCheck == true`（IPC 非默认 `ConfigPath` 强制为 `false`）且非 `dev` 构建时，由**当前可信可执行文件（`os.Executable()` 绝对非空路径，绝不盲目执行未校验稳定槽位或裸文件名）**非阻塞拉起脱离短进程 `update --background --host <h>`（`NoWorkspace` 传 `--cwd=`；MCP 经 220ms Winning Gate 延迟提交，超时/降级与 `ReadOnly` 零触发）；`update.mode == "auto"` 时不在 `LayoutIR.Notice` 展示任何更新提示，仅在 `update.mode == "notify"` 且发现新稳定版且当前无配置告警时展示本地化低优先级单行更新提示。

#### Scenario: 热路径仅拉起当前可信二进制、高频渲染零风暴，`auto` 零 Notice 且 `notify` 低优先级不覆盖配置告警
- **GIVEN** `<CacheDir>/sync-state/update.json` 记录 `latestVersion = "2.0.3"` 且当前版本为 `"2.0.2"`；另测稳定槽位被替换为未验证第三方程序/软链或空 `DataDir`
- **WHEN** 高频并发调用 `render`，并分别在 `update.mode = "auto"`、`update.mode = "notify"`（正常配置）与 `update.mode = "notify"`（配置恢复警告）下观察输出与触发行为
- **THEN** 热路径仅以当前可信 `os.Executable()` 拉起 `--host <h>` 后台进程（绝不启动被替换的稳定槽位或裸名 `agent-hud`），长驻 60s 防抖与 Stage 1 在途租约抑制高频拉起风暴；`auto` 模式无任何 `Notice` 行；`notify` 正常配置展示本地化 `v2.0.3` 提示；存在配置告警时保留配置告警不被覆盖

---

### Requirement: 环境诊断与安全自愈（`agent-hud doctor [--fix]`）— 增量输出二进制/PATH、Skill 状态、5 规则语义漂移与全量 `RepairReport` 脱敏，并以独立 action 安全修复受管 Skill（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；新增只读受管 PATH 与更新状态诊断、中断发布事务自愈及以独立 `path.symlink` action 保守修复已登记断链软链）

`agent-hud doctor` SHALL 在零网络、零写盘前提下输出受管 PATH 接入状态（含精确遮蔽判定）与来自 `<CacheDir>/sync-state/update.json` 的 `update` 缓存摘要；`agent-hud doctor --fix` SHALL 以独立 `RepairAction`（`id = "path.symlink"`）调用 `PathConfigurator.RepairManagedSymlinkIfOwned`（仅在 `.agent-hud-path-managed.json` 明确登记且未设 `AGENT_HUD_NO_MODIFY_PATH=1` 且 `stableExists` 为真时修复缺失/断链软链，绝不写 rc/注册表），并在 `orphans.sweep` 中按全局两层无环锁序（仅 `<DataDir>/bin` 已存在时取 `L1b`）安全恢复中断的 `.agent-hud-publish-tx.json` 并与 `update.flock`/`bin/agent-hud.lock` 互斥清扫过期的 `<CacheDir>/update-stage/` 与未锁定 `<DataDir>/bin/.agent-hud.old.*.exe`。

#### Scenario: `doctor` 零网络报告 PATH 遮蔽与缓存更新状态，`doctor --fix` 仅保守修复已登记断链受管软链并安全清扫
- **GIVEN** `~/.local/bin/agent-hud` 曾在 `.agent-hud-path-managed.json` 中登记为受管软链但被意外删除，且 `<CacheDir>/sync-state/update.json` 记录了最近检查结果
- **WHEN** 先执行 `agent-hud doctor --json` 再执行 `agent-hud doctor --fix --json`
- **THEN** `doctor` 零网络且零写盘报告 `binary.managedSymlinkStatus: "missing"` 与 `update` 缓存摘要；`doctor --fix` 执行 `id: "path.symlink"` 重建指向 `<DataDir>/bin/agent-hud` 的受管软链（若未登记、opt-out 或被第三方占据则保守跳过零改 rc）并安全清扫过期暂存与 `.old` 文件
