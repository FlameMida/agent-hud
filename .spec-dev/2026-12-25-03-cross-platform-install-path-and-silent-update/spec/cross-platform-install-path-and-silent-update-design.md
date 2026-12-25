# 跨平台安装路径接入与静默自动更新（cross-platform-install-path-and-silent-update）设计

## 目标与成功标准

> 原始需求：路线图子项目 `#2` — `.spec-dev/roadmaps/2026-12-25-01-agent-hud-v2-polish-and-distribution.md`（覆盖原始需求 `#1`「二进制文件安装位置和环境变量(安装后需要能直接通过命令行/终端启动二进制，需要关注linux/mac/windows的情况)」与 `#2`「自动更新、更新检查机制，做到静默更新」）。

在保留 `<DataDir>/bin/agent-hud[.exe]` 作为唯一权威二进制与锁目录的前提下，为 Linux、macOS 与 Windows 提供统一、安全、可逆的终端直启 `PATH` 接入机制（显式以 `ADR-0013` 取代 `ADR-0012` 中「永不修改 shell rc 或 `~/.local/bin`」的旧限制），并建立热路径零同步网络、Fail-Closed 离线优先、官方 `checksums.txt` 锚定校验、带完整状态机持久化崩溃恢复的 Windows 运行中文件替换，以及带写锁内代际校验保守联动的静默自动更新子系统。

**成功标准**：
1. 跨平台终端直启 `PATH` 接入：在 Linux、macOS 与 Windows 上通过 `scripts/install.sh`、`scripts/install.ps1`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard` 或 `agent-hud path install` 安装后，终端可直接执行 `agent-hud`（Linux `~/.local/bin` 已在 `PATH` 时零改 rc 且当前终端即生效；macOS/其余 Shell 按实际启动文件优先级写入唯一配对受管标记块；Windows 写入用户级 `HKCU\Environment\Path` 保 `REG_EXPAND_SZ` 并于锁外有界广播 `WM_SETTINGCHANGE`，无需管理员权限）；全部正向接入入口支持 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 跳过，严格三态保护第三方文件、符号链接 rc 与提交点前重验的并发编辑器保护，并在 `agent-hud uninstall --apply --purge-binary` 或 `agent-hud path uninstall` 时按冻结归属代际可逆清理且不留悬空软链、不误删中断后重装的新版本。
2. 静默自动更新与检查机制：热路径（`render`/`daemon`/`mcp`）保持严格零同步网络与既有退出码/截止红线，统一由启动时采集并核验文件身份+摘要的**当前可信可执行文件**（同时覆盖既有 `BackgroundTrigger` 与新 `BackgroundUpdateTrigger`，绝不回退裸文件名或未验证稳定槽位）按 `update.mode`（默认 `"auto"`，支持 `"notify"`/`"off"`）与 `update.checkIntervalHours`（默认 `24`）脱离拉起 `update --background --host <h>`（长驻进程带内存 60s 防抖，Stage 1 严格 120s 总预算并持锁即刻写入覆盖全预算的 150s 在途租约且多源切换续租）；官方 GitHub `releases/latest` 302 与 `checksums.txt`（精确 5 主机 HTTPS 白名单）作信任锚点，大体积归档支持 `AGENT_HUD_MIRRORS` 镜像回退并强制归档 SHA-256 + 解压安全校验 + 二进制 SHA-256 + 暂存 `--version` 四重门禁；严格沿全局唯一两层无环偏序（`L1a → L1b → L2 → L3 → sync-state/update.flock → bin/agent-hud.lock → PATH/资产子锁`）同目录复制重验并经完整状态机 `.agent-hud-publish-tx.json` 完成原子发布（Windows rename-aside `.agent-hud.old.<ts>.<pid>.<4hex>.exe` 与全分支崩溃自愈，`InstallToStable` 与 `ensure-binary.{sh,ps1}` 锁内同步复用且默认不降级更高稳定版）。
3. 后置联动与静默体验：新二进制原子落盘释放全部锁后，经可替换出站端口 `PostApplyRunner`（拉起前校验目标非符号链接且活 SHA-256 精确匹配 `committedSHA256`）调用**新二进制**执行有界（10s）保守后置同步；每个受管资产（`SKILL.md`、`<DataDir>/pi-package/`、已登记 POSIX 软链）在 `L1a → L1b → bin/agent-hud.lock → 资产锁` 内复核当前稳定槽位摘要与代际，阻断并发发布并杜绝旧版回写新版资产，同时清理未锁定 `.old` 并经 `ShutdownIfOutdated` 严禁降级地优雅停旧 Daemon；`auto` 模式 HUD 彻底零提示，仅 `notify` 模式且无高优配置警告时在 `LayoutIR.Notice` 展示低优先级更新提示。
4. 契约、文档与测试完整性：严格满足 `CGO_ENABLED=0` 零新增第三方依赖、`internal/arch_test.go` 六边形单向依赖与无 `func init()`、`config apply --patch-json` 原生 JSON 整数分类与字符串拒收、`internal/adapter/outbound/i18n/locales/*.json`（5 语）与 5 语 `README*.md`、`skills/agent-hud/SKILL.md`、`SECURITY.md` 与 `schemas/config.schema.json` 同步更新，全仓统一装配共享内存 `winEnvPathStore` 并设真实注册表访问失败守卫，三平台静态交叉构建全绿。

## 非目标

- 不引入包管理器分发（如 Homebrew formula、Winget/Scoop manifest、npm publish）或在线 `curl | sh` 拉取未校验动态脚本。
- 不在 Release 流水线引入 GPG/cosign/Ed25519 发布签名密钥运维（按已确认信任模型，以官方 GitHub HTTPS `checksums.txt` 为校验锚点）。
- 不修改系统级目录（如 `/usr/local/bin`、`/etc/profile`、Windows `HKLM`）或要求 root/Administrator 提权。
- 不在热路径发起同步网络请求，不引入常驻后台更新守护进程，不自动强制杀掉运行中的 Codex MCP stdio 子进程或终端内活跃 Agent CLI。
- 不支持自动降级或跟踪 pre-release 预发布渠道（仅跟踪稳定正式版，且绝不覆盖源码仓或无归属第三方二进制）。
- **本地与 OS 原语威胁边界声明**：
  - 本地 `.agent-hud-managed.json` 与 `.agent-hud-path-managed.json` 用于证明受管归属、防意外或第三方工具覆盖，不能抵御已获当前用户目录写权限并能同时改写二进制与元数据的同权限本地攻击者；
  - Go 便携式 `os/exec` 按路径执行（macOS/Windows/Linux）在「执行前 `Lstat + SameFile + SHA-256` 校验」与内核 `execve`/`CreateProcess` 之间存在微秒级路径替换窗口（属同 UID 本地攻击面，超出单用户本地工具威胁模型；本设计通过初始化身份绑定 + 执行前实时校验消除未验证槽位、裸文件名与长驻进程映像漂移问题）；
  - 标准 POSIX 文件系统对非协作外部文本编辑器无内核级原子 CAS `rename(2)`，本设计将最终 `Lstat + SameFile + SHA-256` 核验后移至临时文件写完 `Sync+Close` 之后紧邻 `root.Rename` 处（新建文件直用 `O_CREATE|O_EXCL`），属于尽力收窄竞态的并发检测而非对非协作编辑器的绝对零窗口承诺，跨 `DataDir` 的 `agent-hud` 自身进程间则由共享 PATH 资源锁严格串行。
- **不可接受结果**：后台触发（含既有 `sync` 与新 `update`）不得执行未验证身份/已漂移文件或裸文件名；Windows 发布事务在任意合法崩溃点不得导致唯一可恢复 `.old` 被清扫或卸载误删；`uninstall --resume` 不得误删中断后重装的新版本（含同版本同摘要重装）；PATH 接入不得覆写第三方文件/软链/符号链接 rc/用户改动块或降级 Windows `REG_EXPAND_SZ`；更新与卸载不得违反全局无环锁偏序或阻断 `render`/`hook` 恒返回退出码 `0`。

## 关键决策

- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md)（取代 ADR-0012）权威二进制留守 `<DataDir>/bin` + 分平台受管 `PATH` 接入与代际可逆清理**（用户明确决定）：完整延续 `ADR-0012` 中无头 `--json` 生命周期引擎、单源受管 `SKILL.md`、Pi 首次快照多重集恢复、四锁无环屏障、按请求隔离刷盘可验证关停与两阶段可恢复卸载的全部关键不变量，**显式取代**其中「稳定二进制仅靠只读 `PATH` 指引、永不修改 `~/.local/bin` 或 shell rc」的条款。Linux/macOS 在 `~/.local/bin/agent-hud` 维护受管软链（新建直调 `os.Symlink` 借内核 `EEXIST` 拒覆盖；断链修复先验仍为受管软链后按 `unlink+Symlink` 而绝不用覆盖式 `Rename`；仅当 `~/.local/bin` 不在 `PATH` 时按启动文件优先级向用户 shell rc 写入唯一配对标记块），Windows 经 `golang.org/x/sys/windows/registry` 写入用户级 `HKCU\Environment\Path`（保留 `REG_EXPAND_SZ`、幂等继承 `addedByAgentHUD`、锁外有界广播 `WM_SETTINGCHANGE`）。全部 PATH 变更由唯一 Go `PathManager` 实现（`internal/port.PathConfigurator`），写入 `<DataDir>/bin/.agent-hud-path-managed.json`（`0600`，带随机 `installGenId`、关联 `binarySha256` 与每 rc 块 `blockSha256`）并在元数据落盘失败时对仍匹配本次写入的改动执行同等级保护的补偿回滚；不改动既有 `.agent-hud-managed.json`（Schema v1）。
- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 统一可信执行身份、`update.mode = "auto"` 三阶段静默自更新与官方 `checksums.txt` 信任锚点**（用户明确决定 + 安全收口）：配置新增全局顶层 `update` 节（`mode`: `"auto"|"notify"|"off"` 默认 `"auto"`，`checkIntervalHours`: `1..168` 默认 `24`；禁置于 `hostOverrides`，接入 `cli/config_lifecycle_cmd.go` 原生 JSON Patch 类型分类且对 `update.checkIntervalHours` 显式拒绝 JSON 字符串；工作区仅允许单调收紧 `mode` 且不可缩短全局生效基线间隔，全局 `behavior.offline = true` 时工作区放宽亦剥离并产出 `SecurityWarning`；接入 Fail-Closed `EffectiveNetworkPolicy`，IPC 非默认 `ConfigPath` 强制置 `UpdateCheck = false; UpdateAutoApply = false`）。**既有 `BackgroundTrigger`（价格/配额同步）与新 `BackgroundUpdateTrigger` 统一绑定启动时采集的当前可信可执行文件身份（`absPath + FileInfo(SameFile) + SHA-256`）**，每次启动前实时重验身份与摘要（漂移即跳过），彻底杜绝盲目执行未校验稳定槽位或裸文件名。版本发现走官方 `https://github.com/FlameMida/agent-hud/releases/latest` 无自动跳转 HTTPS 探测严格 `^v[0-9]+\.[0-9]+\.[0-9]+$`，`checksums.txt` 严格限 5 个官方 HTTPS 主机白名单；大体积归档经 `ReleaseFetcher.DownloadArchive` 支持 `AGENT_HUD_MIRRORS` 逐源校验回退，经 `ArchiveVerifier` 完成归档安全解压、二进制 SHA-256 与暂存 `--version` 验证。
- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 全局唯一两层无环锁偏序、完整状态机发布事务与写锁内代际后置联动**（用户明确决定 + 架构细化）：
  - **全局唯一严格无环锁偏序（涵盖跨 `DataDir` PATH 共享资源锁与资产锁）**：
    ```text
    Tier 1 (Lifecycle Domain Locks):  L1a (Data) → L1b (Binary) → L2 (Cache) → L3 (Config)
    Tier 2 (Subsystem Internal Locks): sync-state/update.flock → bin/agent-hud.lock → [PATH Shared Lock | Asset Locks (pi-package.lock / host+skill locks)]
                                       (config.jsonc.lock 独立位于 L3 之后，永不交叉)
    ```
    允许跳过本操作不需要的锁；严禁反向取锁、严禁已持 `EX` 重取同锁 `SH`、严禁 `SH` 隐式升 `EX`。
  - **完整持久化发布事务（`.agent-hud-publish-tx.json`）与全分支恢复矩阵**：覆盖 `prepared`、`old_moved`、`new_activated`、`provenance_committed` 四态及全部可达磁盘组合（含首次无旧版安装、崩溃重入恢复与 `ensure-binary.{sh,ps1}` 锁内同步恢复）；`purge.binary` 在任何删除前先持 `bin/agent-hud.lock` 执行恢复，**只要恢复失败或 tx 仍未闭合（不论 PID 存活与否）即 fail-closed 禁删 `.old`/`.upd`/归属/tx**。
  - **三阶段解耦与写锁内代际防回写**：① Stage 1 设定严格 `120s` 总预算，持 `L2 (LOCK_SH) → update.flock (LOCK_EX)` 即刻写入 `150s` 在途租约（且多镜像切换前续租），解锁前写 `pendingAttempt`（进程活性经 `UpdateStateStore.IsPendingAttemptActive` 封装不破六边形边界）；② Stage 2 由 `BinaryManager.CommitStagedBinary` 按严格两层无环序持 `L1a → L1b → L2 → update.flock → bin/agent-hud.lock` 校验 `attemptId` 与 `<stableBin> --version < targetVer`，流式复制至 `.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]` 经发布事务原子提交；③ Stage 3 解锁后由 `PostApplyRunner` 核验稳定摘要后拉起新二进制 `--post-apply --expected-version <new> --expected-sha256 <sha> --json`（10s 有界），每项受管资产在 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud.lock → 资产锁` 内复核稳定摘要与代际，阻断并发发布且已被更新版本取代时返 `superseded` 零回写。
- **[代理选择] `AGENT_HUD_DATA_DIR` 严格绝对路径、空 `DataDir` 零裸名回退与跨语言锁内防降级**：Go `paths.DataDir(env)`、`adapters/pi/binary.ts` 与 `scripts/ensure-binary.{sh,ps1}` 统一要求 `AGENT_HUD_DATA_DIR` 为有效绝对路径（拒相对路径与 Windows `C:foo`，保留合法尾随空格）；`paths.StableBinaryPath(env)` 在 `DataDir == ""` 时返回 `""`（绝不回退裸名 `"agent-hud"`）；`InstallToStable` 与 `ensure-binary.{sh,ps1}` 均在**持 `bin/agent-hud.lock` 后**先恢复 tx、先验非符号链接与 `.agent-hud-managed.json` 活摘要匹配、再执行 `--version` 比较（非 `AGENT_HUD_FORCE=1` 时默认保留严格更高 SemVer 受管稳定版）。
- **[代理选择] 共享 `PathConfigurator` 统一装配、全仓测试内存注册表守卫与 `ensure-binary.{sh,ps1}` 纯原语**：通过 `cli.NewDefaultRunnerWithOptions` / `paths.WithPathConfigurator` 使 `BinaryManager`、`PathService`、`InitService`、`DoctorService`、`RepairService`、`UninstallCleaner` 与 `WizardModel` 共享同一 `PathConfigurator`；所有测试构造默认注入内存 `winEnvPathStore` 并配真实注册表访问即失败守卫；沿用 `Set*` 可选注入与既有 `WizardOptions.Env` 零破坏既有测试签名；`scripts/install.sh` 与新增 `scripts/install.ps1` 委托 `"$BIN_PATH" path install`。
- **[代理选择] 共享纯领域 SemVer 模块前置与 `verify_manifest_sync` 补齐**：在 `internal/domain/semver` 提供纯 Go 零依赖 SemVer 2.0.0 严格解析与比较器（供 `InstallToStable`/`update`/`daemon/shutdown.go` 复用），并将 `internal/adapter/inbound/cli/root.go` 与 `internal/adapter/inbound/mcp/server.go` 纳入 `scripts/bump-version.py` 的 `verify_manifest_sync()` 校验；更新失败退避阶梯采用 `[300, 900, 3600, 14400]` 秒（5m/15m/1h/4h）。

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
    - **规则 0（最高优先，`--post-apply` 本地分流，零网络）**：直接跳过离线策略与 `update.flock`。依次执行 5 项本地受控保守联动，每项受管资产均在 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud.lock → 资产锁` 内复核当前稳定槽位非符号链接且活 SHA-256 精确匹配 `--expected-sha256`（若显式传入）且稳定版未高于自身（若已被更新版本接管即零写盘返 `status="skipped", message="superseded"`；全部均被取代时顶层返 `ok=true, action="skipped", reason="superseded"` 退 `0`），正常完成返 `action="post_applied"` 退 `0`（单非致命项失败不改退出码 `0`；仅遇 `ErrUninstallInProgress` 返 `ok=false, action="failed", reason="uninstall_in_progress"` 退 `1`）。
    - **规则 1（离线与配置异常 Fail-Closed，零网络，`--force` 不可绕过）**：含 `--host <h>` 对应的 `hostOverrides.<h>.behavior.offline = true`、`--offline`、`AGENT_HUD_OFFLINE=1`、`behavior.offline=true` 或配置加载校验失败 → 返回 `ok=true, offline=true, action="skipped", reason="offline"`，退出码 `0`。
    - **规则 2（卸载锁占用）**：获取 `L2` 或 Stage 2 获取 `L1a`/`L1b` 遇 `ErrUninstallInProgress` → 返回 `action="failed", reason="uninstall_in_progress"`（前台返 `ok=false` 退出码 `1`，`--background` 下静默退出码 `0`）。
    - **规则 3（同缓存域单飞锁忙或活跃在途事务）**：`<CacheDir>/sync-state/update.flock` 忙，或 `UpdateStateStore.IsPendingAttemptActive(state.PendingAttempt, now)` 为真（`LockAlive && age < 150s` 或 `LockUnknown && age < 60s`）→ 非阻塞返回 `ok=true, action="skipped", reason="already_running"`，退出码 `0`。
    - **规则 4（`--background` 后台模式，持 `update.flock` 后锁内重评含 `--host` 的 `EffectiveNetworkPolicy`）**：
      1. `update.mode == "off"` → 零网络，保留既有 `lastCheckUnix`/`lastSuccessUnix`/`nextAllowedUnix`/`latestVersion`，仅更新 `lastAttemptUnix`/`lastAction`/`lastReason`，返 `skipped (disabled)` 退出码 `0`；
      2. 命中上述统一冷却/退避公式 → 零网络，返 `ok=true, action="skipped", reason="cooldown|backoff"` 退出码 `0`；
      3. `dev`/非 SemVer 构建，或 `BinaryInstaller.CheckUpdateEligibility(env)` 返回 `repo_overlap`/`unmanaged_binary`/`invalid_data_dir` → 零网络，写入 `lastAttemptUnix = now`、`nextAllowedUnix = now + interval`、`failureCount = 0`（保持 `lastCheckUnix` 不变防误报已联网检查且彻底杜绝拉起风暴），返 `ok=true, action="skipped", reason=...` 退出码 `0`；
      4. **立即写入覆盖 Stage 1 全预算（120s）的在途租约**：将 `lastAttemptUnix = now`、`nextAllowedUnix = now + 150` 原子落盘至 `update.json`（且在多源镜像回退切换前续租 `now + 150`，杜绝多源慢下载超过 60s 时短进程热路径重拉起）；
      5. `update.mode == "notify"` → 仅探测官方 `releases/latest`：成功写 `lastCheckUnix = lastAttemptUnix = lastSuccessUnix = now`、`failureCount = 0`、`nextAllowedUnix = now + interval` 并返 `update_available`/`up_to_date` 退出码 `0`；失败按 `[300, 900, 3600, 14400]`s 写退避并返 `ok=false, action="failed"` 退出码 `1`；
      6. `update.mode == "auto"` → 在 `120s` Stage 1 总预算内执行完整三阶段升级，成功/最新返 `updated`/`up_to_date` 退出码 `0`，失败按 `[300, 900, 3600, 14400]`s 写退避并返 `ok=false, action="failed"` 退出码 `1`。
    - **规则 5（前台显式 `--check`）**：无视 `update.mode` 与冷却/退避，直接探测官方 `releases/latest`：
      - 成功：更新 `update.json`（刷新 `latestVersion`/`lastCheckUnix`/`lastAttemptUnix`/`lastSuccessUnix`/`nextAllowedUnix=now+interval`、`failureCount=0`）；若当前版本为非 SemVer/`dev`，返回 `ok=true, action="skipped", reason="dev_build", latestVersion=<latest>, updateAvailable=false` 退出码 `0`；否则按 SemVer 返回 `update_available` 或 `up_to_date` 退出码 `0`；
      - 失败：返 `ok=false, action="failed"` 退出码 `1`，**不递增 `failureCount` 亦不污染后台退避窗口**。
    - **规则 6（前台显式 `agent-hud update`，无 `--background`/`--check`/`--post-apply`）**：
      - `update.mode == "off"` 且未传 `--force` → 零网络，返 `ok=true, action="skipped", reason="disabled"`（提示传 `--force` 显式升级）退出码 `0`；传 `--force` 时越过 `mode="off"` 继续；
      - `update.mode == "notify"` 或 `"auto"` → 用户显式请求升级，直接越过 `notify` 限制与冷却/退避执行升级；
      - `dev`/非 SemVer 构建，或 `BinaryInstaller.CheckUpdateEligibility(env)` 失败 → 零网络 fail-closed 拒覆盖，返 `ok=false, action="failed", reason="dev_build|repo_overlap|unmanaged_binary|invalid_data_dir"` 退出码 `1`（`--force` 不可绕过）；
      - 成功升级或已是最新返 `updated`/`up_to_date` 退出码 `0`，网络/白名单/校验/提交失败返 `ok=false, action="failed"` 退出码 `1`。

### 3. 冻结 DTO 结构定义（`internal/port/inbound.go` & `internal/port/outbound.go`）

- **`port.ExpectedBinaryIdentity`**：`{Version string, SHA256 string}`（供 Stage 3 写锁内代际复核统一复用）。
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
- **`port.FrozenRCEntry`、`port.FrozenWindowsPath` & `port.FrozenPathManifest`**：
  - `FrozenRCEntry`: `{path, shell, dirEntry, dedicatedFile, blockSha256, addedLeadingNewline}`
  - `FrozenWindowsPath`: `{entry, addedByAgentHUD}`
  - `FrozenPathManifest`: `{installGenId, binarySha256, goos, symlinkPath?, symlinkTarget?, rcFiles[], windowsUserPath?}`
- **`port.UninstallJournalTargets` 新增向后兼容字段**（经 `redactUninstallJournal` 脱敏，兼容旧版无此字段的 v1 日志）：
  `FrozenBinarySHA256 string`, `FrozenPath *FrozenPathManifest`, `UpdateStageDir string`。
- **`port.UninstallJournalStep` & `port.UninstallStepResult` 新增向后兼容字段**：
  - `UninstallJournalStep` 追加：`PreservedPaths []string`、`BinaryDeleteAttempted bool`、`BinaryRemoved bool`。
  - `UninstallStepResult` 追加：`PreservedPaths []string` (`json:"preservedPaths"`，空序列化 `[]`，经 `redactStringSlicePath` 脱敏，并跨 `--resume` 合并保留历史 `AffectedPaths`）。
- **`port.PurgeOptions` 新增字段**：
  - `BinaryDeleteAttempted bool`、`BinaryRemoved bool`、`JournalStartedAtUnix int64`
  - `CheckpointBinaryDeleteAttempted func() error`（删二进制前持久化意图；失败立即中止不触碰二进制）
  - `CheckpointBinaryRemoved func(removedPath string) error`（删二进制后立即持久化完成检查点；失败立即中止不继续清 PATH）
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
  - `RepairManagedSymlinkIfOwned(ctx context.Context, env map[string]string) (PathConfigReport, error)`（供 `doctor --fix` 使用）
  - `RepairManagedSymlinkForUpdate(ctx context.Context, env map[string]string, expected ExpectedBinaryIdentity) (PathConfigReport, error)`（供 Stage 3 `--post-apply` 使用，持 `L1a → L1b → bin/agent-hud.lock → PATH Shared Lock` 复核稳定摘要未漂移再修复）
  - `UninstallPath(ctx context.Context, env map[string]string) (PathConfigReport, error)`
  - `UninstallPathForUninstall(env map[string]string, opts PathUninstallOptions) (PathConfigReport, error)`（`PathUninstallOptions{DataLease DataExclusiveLease, FrozenPath *FrozenPathManifest, FrozenStableBinaryPath string}`，校验调用方已持 `L1a/L1b/bin.lock`，内部仅按偏序末位获取并释放 PATH Shared Lock，绝不重取任何上游锁）
  - `SnapshotManagedPath(env map[string]string) (*FrozenPathManifest, bool, error)`（只读读取 `.agent-hud-path-managed.json`；卸载首次 `Plan`/`Apply` 用于冻结，卸载 Phase B 持排他锁内用于只读核验实时 `installGenId`；`--resume` 预检绝不用它重冻结目标）
- `port.BinaryInstaller` 扩展：
  - `CheckUpdateEligibility(env map[string]string) (reason string, ok bool)`
  - `CommitStagedBinary(ctx context.Context, req BinaryCommitRequest) (BinaryCommitResult, error)`（`BinaryCommitRequest{AttemptID, StagedPath, ExpectedSHA256, TargetVersion string, Env map[string]string, AcquireUpdateLock func() (unlock func(), acquired bool, err error), VerifyAttempt func() (bool, error), OnCommitted func() error}`；`BinaryCommitResult{Action, Reason, PreviousVersion, StablePath, CommittedSHA256 string, StateSaveErr error}`）
  - `CleanupStaleOldBinaries(env map[string]string) ([]string, error)`
- `port.ReleaseFetcher`：
  - `ResolveLatestTag(ctx context.Context) (string, error)`
  - `FetchChecksums(ctx context.Context, tag string) (map[string]string, error)`
  - `DownloadArchive(ctx context.Context, req ArchiveDownloadRequest) (downloadSource string, sha256Hex string, err error)`（`ArchiveDownloadRequest{Tag, Version, GOOS, GOARCH, AssetName, ExpectedSHA256 string, Mirrors []string, MirrorFirst bool, DstPath string, OnMirrorAttempt func()}`，`OnMirrorAttempt` 用于多源切换前续租在途租约）
- `port.ArchiveVerifier`：
  - `ExtractAndVerify(ctx context.Context, req ArchiveVerifyRequest) (stagedBinPath string, err error)`（`ArchiveVerifyRequest{ArchivePath, GOOS, ExpectedBinSHA256, ExpectedVersion, StageDir string}`）
- `port.PostApplyRunner`：
  - `RunPostApply(ctx context.Context, req PostApplyRunRequest) ([]PostApplyAction, error)`（`PostApplyRunRequest{BinaryPath, FromVersion, ExpectedVersion, ExpectedSHA256 string, Env map[string]string}`）
- `port.UpdateStateStore`：`TryLock() (unlock func(), acquired bool, err error)`、`LoadState() (UpdateState, bool)`、`SaveState(state UpdateState) error`、`IsPendingAttemptActive(att *PendingUpdateAttempt, nowUnix int64) bool`、`StageDir() string`。
- `port.BackgroundUpdateTrigger`：`TriggerUpdate(req BackgroundUpdateRequest) error`（`BackgroundUpdateRequest{ConfigPath string, IsCLIExplicitConfig bool, CWD string, NoWorkspace bool, HostID string}`，与既有 `BackgroundSyncTrigger` 共用启动期 `TrustedExecutableIdentity` 并在启动前实时复验 `Lstat + SameFile + SHA-256`）。
- `port.ManagedAssetReconciler`（由 `JSONSettingsStore` 实现，在 `L1a → L1b → bin/agent-hud.lock → 资产锁` 内复核稳定摘要与代际后执行内层已持锁更新）：
  - `EnsureManagedPiPackageForUpdate(expected ExpectedBinaryIdentity) (PostApplyAction, error)`
  - `EnsureManagedSkillForUpdate(host string, expected ExpectedBinaryIdentity) (PostApplyAction, error)`
- `port.PathUseCase` 与 `port.UpdateUseCase` 入站端口分别服务 `agent-hud path` 与 `agent-hud update`。

## 参与者与适用行为

| 参与者 | 入口 | 核心行为 | 失败/保护路径 |
|---|---|---|---|
| 终端用户（Linux/macOS/Windows） | `scripts/install.sh`、`scripts/install.ps1`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard`、`agent-hud path`、`agent-hud update` | 安装二进制（锁内不降级更高受管版）、自动接入 `PATH` 直启、手动检查/执行更新、按需 `--no-modify-path` 跳过或卸载撤销 | 第三方/编辑器并发冲突保守跳过给指引；元数据写失败补偿回滚；源码仓/非受管/缺失二进制拒写；卸载按冻结代际与双检查点可逆清理 |
| 热路径宿主进程（Claude/Agy `render`、Pi `daemon`、Codex `mcp`） | `RenderService` Step 10（`mcp` 经 220ms Winning Gate 延迟提交） | 无锁读 `<CacheDir>/sync-state/update.json`，经长驻内存 60s 防抖与统一冷却公式到期时，由**启动期绑定且发前复验身份+摘要的当前可信运行二进制**（同步与更新触发器统一）非阻塞脱离拉起后台短进程；`notify` 模式无高优告警时挂载低优 `Notice` | 零同步网络、`render`/`hook` 恒返 `0`；映像漂移/空路径即跳过；配置异常或 IPC 非默认 `ConfigPath` 禁触发；Stage 1 即刻写 150s 续租在途租约防风暴 |
| 后台脱离更新短进程 | `<verifiedCurrentExe> update --background --host <h>` → `PostApplyRunner`（核验摘要后拉起新二进制 `--post-apply --expected-version ... --expected-sha256 ... --json`） | 单飞锁内检查/下载/四重安全校验/两层无环锁 + 完整状态机发布事务（Windows rename-aside）→ 新二进制写锁内代际核验后保守联动 | 遇 `uninstall` 排他锁立即退出清理暂存；任意崩溃点均可自愈 `.old` 与归属；旧版 Stage 3 见更新版返 `superseded` 零回写 |
| 卸载引擎 | `agent-hud uninstall --plan/--apply` | 首次冻结 `FrozenBinarySHA256` + 完整 `FrozenPathManifest` + `UpdateStageDir`；Phase B 先执行发布事务恢复，双检查点持久化删除意图与 `BinaryRemoved`，经 `UninstallPathForUninstall` 零锁自冲突清理并公开 `PreservedPaths` | 未闭合/不可恢复发布事务不论 PID 死活一律 fail-closed 禁删；`--resume` 检出重装新版本（含同版同摘要重装）返 `target_reinstalled` 保新资产；旧版 v1 日志不推断未冻结 PATH 删除 |

## 方案设计

### 1. 跨平台 `PATH` 接入、并发保护与故障补偿（`PathManager`）

- **跨 `DataDir` 共享资源互斥（纳入全局偏序最末位，独立于 `TMPDIR`）**：
  - 锁顺序位置：`Tier 1 (L1a → L1b → L2 → L3) → Tier 2 (update.flock → bin/agent-hud.lock → PATH Shared Resource Lock)`。
  - 统一锁路径（不随 `TMPDIR`/`XDG_*`/`AGENT_HUD_DATA_DIR` 变化）：
    - POSIX：`filepath.Join(HomeDir(env), ".local", "state", "agent-hud", "path-home.lock")`（`0700`/`0600`）
    - Windows：`filepath.Join(localAppDataOrProfile(env), "agent-hud", "path-user.lock")`（固定锚定到拥有 `HKCU\Environment\Path` 的 Windows 用户配置目录）
  - 独立 `InstallPath`/`RepairManagedSymlinkIfOwned`/`UninstallPath` 持 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud.lock → PATH Shared Lock`；卸载内 `UninstallPathForUninstall`（调用方已持 `L1a EX`, `L1b EX`, `bin/agent-hud.lock`）仅在末位获取并释放 `PATH Shared Lock`，彻底无环且串行跨 `DataDir` 并发。
- **POSIX（Linux / macOS）**：
  - 受管软链位于 `${HOME}/.local/bin/agent-hud`（校验 `HOME` 与 `DataDir` 为有效绝对路径且非源码仓、非同目录）。
  - **新建与修复软链（零覆盖式 `Rename`）**：
    - 新建直接调用 `os.Symlink(stablePath, linkPath)`（内核 `EEXIST` 原子拒覆盖并发第三方文件）。
    - 遇 `os.ErrExist` 转三态判定：经 `os.Lstat` 确认是软链且 `os.Readlink` 等于 `stablePath` → `up_to_date`（零写盘）；是软链且其目标解析到旧/非规范 `stablePath` 指向但目标不存在/断链 → 仅当 `OpenPinnedRoot` 核验仍为同一受管软链时 `root.Remove` 后立即 `os.Symlink`（若此时第三方抢先创建文件则 `EEXIST` 返 `skipped_foreign`，绝不覆写常规文件！）；常规文件或其他目标软链 → `skipped_foreign`。
  - **Shell 启动文件精确优先级**：
    - `zsh` → `${ZDOTDIR:-$HOME}/.zshrc`
    - `bash`（`darwin`）：按 Bash 登录 shell 优先序选**首个已存在**文件：`~/.bash_profile` → `~/.bash_login` → `~/.profile`；三者均不存在时方新建 `~/.bash_profile`。
    - `bash`（`linux`）：`~/.bashrc`。
    - `fish` → `${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/agent-hud.fish`（`dedicatedFile: true`）。
    - 其余 POSIX shell → `~/.profile`。
  - **专用 rc 安全提交原语（`writeRCFileIfUnchanged`）与内容漂移保护**：
    - 拒绝含换行/NUL/控制符的目录路径；拒绝符号链接 rc 文件（`os.Lstat` → `skipped_symlink`）；拒绝 UTF-8 BOM 或二进制文件。
    - 精确逐行匹配独立行 `# >>> agent-hud >>>` 与 `# <<< agent-hud <<<`（保持 CRLF/LF，无末尾换行补前置换行并记 `addedLeadingNewline: true`）：多组/嵌套/单边缺失一律 fail-closed 返 `skipped_corrupt_marker`。
    - **提交点前重验**：目标不存在时直接用 `root.OpenFile(baseName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)` 原子新建；目标已存在时先将新内容写入同目录临时文件完成 `Write + Sync + Close`，**紧邻 `root.Rename(tmp, baseName)` 之前**再次经 `root.Lstat(baseName)` 核验非符号链接 + `os.SameFile` + 实时读回 SHA-256 == `expectedSHA256`，失配即删临时文件并返 `skipped_concurrent_modification`（零静默覆盖编辑器保存）。
    - 块内精确模板与 `blockSha256` 保护：卸载时若用户改动了块内部（SHA 失配），保守保留返 `skipped_foreign` + `manualFollowups`；匹配时剥离块（`dedicatedFile == true` 且剩余全空白时删文件）。跨 Shell 多次执行按规范路径合并去重 `rcFiles[]`。
- **Windows**：
  - 拒绝含分号 `;` 或控制字符的 `<DataDir>\bin` 路径；经 `winEnvPathStore` 接口封装 `golang.org/x/sys/windows/registry`（所有测试共享内存替身且含真实注册表访问失败守卫）。
  - 类型感知比较（仅对 `REG_EXPAND_SZ` 展开环境变量，`REG_SZ` 按字面量忽略大小写与末尾 `\` 比较；严格保留原值类型与全部无关条目；写后回读验证）。
  - **幂等归属继承与代际轮换**：
    - `addedByAgentHUD` 真值表：不在注册表且追加成功 → `true`；已在注册表且原归属记录拥有同一规范条目且 `addedByAgentHUD == true` → 保持 `true`；已在注册表且无原归属记录 → `false`；原记录指向不同条目 → 保守报漂移。
    - `installGenId` 轮换规则：新建元数据、或当前稳定二进制活 SHA-256 与原 `.agent-hud-path-managed.json` 中 `binarySha256` 不同时，**必须生成新随机 16-hex `installGenId`** 并更新 `binarySha256`；仅当元数据已存在且 `binarySha256` 未变时的幂等重跑保留原 `installGenId`。
  - `SendMessageTimeoutW(HWND_BROADCAST, WM_SETTINGCHANGE, 0, "Environment", SMTO_ABORTIFHUNG, 1000ms)` 严格在释放 `PATH Shared Lock` 与 `bin/agent-hud.lock` **之后**执行，并加独立 `2s` 外层总墙钟超时（超时仅置 `broadcastSent = false`）。
- **元数据落盘故障补偿**：记录本次实际执行的改动集合；写 `.agent-hud-path-managed.json` 失败时，逐项经同等 `writeRCFileIfUnchanged` / 软链目标校验 / Windows 精确条目校验回滚仍匹配本次写入的改动；无法安全回滚时返 `action = "partial_failure"` 与精确残留清单。
- **`InspectBinary` 与 `pathGuidance` 分态规则**：
  - `pathEffective = stableExists && inPath && stablePath != "" && samePathOrFile(pathResolved, stablePath)`
  - `pathShadowed = stableExists && inPath && (stableDirInPath || managedBinDirInPath || managedSymlinkOK) && !pathEffective`
  - `pathGuidance`：① `pathEffective && !pathShadowed` → 空串；② `pathConfigStatus == "configured"`（`reloadRequired == true`）→ 按实际写入的真实路径输出安全转义重载指令（Windows 提示重开终端或 `$env:Path = ...`），绝不重复提示追加 `>>`；③ 其余未配置/跳过/遮蔽态 → 输出对应目录的手工配置指引。

### 2. 两层无环锁、完整发布事务矩阵、安全下载与清扫互斥

- **官方 HTTPS 域名白名单与四重安全门禁**：
  - `releases/latest` 探测：`GET https://github.com/FlameMida/agent-hud/releases/latest`（不跟跳转，超时 `10s`，拒非 3xx/userinfo/非默认端口），仅接受 `https://github.com/FlameMida/agent-hud/releases/tag/(v[0-9]+\.[0-9]+\.[0-9]+)$`。
  - `checksums.txt` 拉取：`GET https://github.com/FlameMida/agent-hud/releases/download/<tag>/checksums.txt`（超时 `15s`，`1 MiB + 1` 哨兵字节超限拒收），最多 `5` 跳、每跳强制 `https://`、剥离跨域敏感头（`Authorization`/`Cookie`/`Proxy-Authorization`）、拒 userinfo/非默认端口、精确 5 主机集合（`github.com`、`objects.githubusercontent.com`、`release-assets.githubusercontent.com`、`github-releases.githubusercontent.com`、`raw.githubusercontent.com`），拒重复冲突摘要且双摘要必须齐全。
  - 归档下载（`ReleaseFetcher.DownloadArchive`）：Stage 1 总预算 `120s`，单源超时 `45s`，镜像规则与 `ensure-binary.{sh,ps1}` 100% 对齐，每切一源前调用 `OnMirrorAttempt()` 续租 150s 在途租约；仅接受 `200 OK`、每跳强 `https://`（<=5 跳）、剥离敏感头、`64 MiB + 1` 哨兵字节超限拒收，逐源核对官方 `ExpectedSHA256`，失配删暂存切下一源。
  - 归档解压验证（`ArchiveVerifier.ExtractAndVerify`）：扫描真实发布归档（允许 `LICENSE`/`README.md`，限制总条目 `<= 128` 且总展开字节 `<= 64 MiB + 1`）；拒路径穿越、硬链（`TypeLink`）、软链、设备文件、重复目标；唯一常规二进制提取至 `.stage-<pid>-<ts>-<rand8hex>.bin|.exe`（`0700`）验二次 SHA-256；**全部前置通过后方以 `5s` 超时 + 1 KiB 上限执行 `--version`**（任一前置失败探测调用数严格为 `0`）。
- **持久化发布事务（`.agent-hud-publish-tx.json`）冻结字段与完整恢复矩阵**：
  - 字段（`0600`）：`{schemaVersion:1, txId, pid, state ("prepared"|"old_moved"|"new_activated"|"provenance_committed"), targetName, oldName, tmpName, oldSha256, newSha256, newVersion, createdAtUnix}`（所有文件名须为合法单段基名，严禁路径分隔符）。
  - **全可达磁盘状态恢复矩阵**（`RecoverInterruptedPublishTx(binDir, goos)`，持 `bin/agent-hud.lock` 下执行，支持重入与恢复中断续接）：

| 事务状态 | 磁盘观察状态 | 确定性恢复动作 |
|---|---|---|
| `prepared` | `target` 匹配 `oldSha256`（或首次安装 `oldSha256==""` 且 `target` 缺失） | 清理 `tmpName`（如有）→ 删除 `tx` |
| `old_moved` | `target` 缺失 且 `oldName` 存在并匹配 `oldSha256` | `Rename(oldName, target)` 恢复旧版 → 清理 `tmpName` → 删除 `tx` |
| `old_moved` | `target` 存在且匹配 `newSha256`（第二次 rename 已完成、状态未写） | 转入 `new_activated` 恢复：补写 `.agent-hud-managed.json(newSha256)` → 删 `tx` |
| `old_moved` | `target` 存在且匹配 `oldSha256`（已回滚但未删 `tx`） | 清理 `tmpName` → 删除 `tx` |
| `new_activated` | `target` 存在且匹配 `newSha256` | 原子写出 `.agent-hud-managed.json(newSha256)` → 更新 `tx` 为 `provenance_committed` → 删除 `tx` |
| `new_activated` | `target` 缺失 且 `oldName` 存在并匹配 `oldSha256` | `Rename(oldName, target)` 恢复旧版 → 删除 `tx` |
| `provenance_committed` | `target` 匹配 `newSha256` 且 `.agent-hud-managed.json` 匹配 `newSha256` | 删除 `tx`（若归属缺失/旧摘要先补写再删 `tx`） |
| 任一状态 | `tx` 损坏、基名非法、或磁盘摘要与上述全部合法组合不符 | **返回 `ErrUnrecoverablePublishTx`（fail-closed，保留全部 `.old`/`.upd`/归属/`tx` 绝不删）** |

  - `ensure-binary.{sh,ps1}` 锁内亦实现等价恢复语义，且严格按「持 `bin/agent-hud.lock` → 事务恢复 → 验非符号链接+`.agent-hud-managed.json` 活摘要 → 验 SemVer 防降级 → 原子替换」顺序执行（绝不在验证归属前执行目标 `--version`）。
- **Stage 3 写锁内代际保护**：
  - `PostApplyRunner` 拉起前验证目标非符号链接且活 SHA-256 == `committedSHA256`。
  - `--post-apply` 中每一受管资产（`EnsureManagedPiPackageForUpdate`、`EnsureManagedSkillForUpdate`、`RepairManagedSymlinkForUpdate`）均按 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud.lock → 资产锁` 加锁，在持有 `bin/agent-hud.lock` 期间复核现役稳定槽位非符号链接且活 SHA-256 == `expected.SHA256`（阻断并发发布），若已被更新版本取代则零写盘返回 `superseded`；内层抽取不重取 `L1a` 的已持锁辅助方法。
- **并发清扫零竞态（`SweepOrphans` 与 `CleanupStaleOldBinaries`）**：
  - `SweepOrphans` 按 `L1a → L1b（仅 <DataDir>/bin 为已存在真实目录时取锁）→ L2 → L3` 取全部 Tier 1 共享锁，随后按需取 Tier 2 锁。
  - Cache 域清扫 `<CacheDir>/update-stage/`（`^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$`）：非阻塞取 `sync-state/update.flock`（忙则跳过），排除活跃 `pendingAttempt` 引用文件，仅删 `LockDead || (LockUnknown && age > 600s)` 文件（活 PID 绝不删）。
  - Binary 域清扫 `.agent-hud.old.*.exe` 与孤儿 `.agent-hud.upd.*`：以 `50ms` 试取 `bin/agent-hud.lock`（忙则跳过），先调 `RecoverInterruptedPublishTx` 并校验**无未闭合 tx 且稳定二进制存在并与 `.agent-hud-managed.json` 匹配**，再按文件名 `<ts>`/`<pid>` 仅删 `LockDead || (LockUnknown && now-ts >= 60s)` 文件（遇 Windows 锁定静默跳过）。

### 3. `uninstall --apply --purge-binary` 双检查点、代际核验与映射表

1. **首次冻结 vs `--resume` 区分**：
   - 首次 `Plan`/`Apply` 调 `ResolveBaseTargets()`（纯目录解析含 `UpdateStageDir`）+ `SnapshotManagedBinaryAndPath()` 冻结 `FrozenBinarySHA256` 与完整 `FrozenPath` 进 `UninstallJournalTargets`（区分 `os.ErrNotExist` vs 损坏/权限错）。
   - `--resume` 预检**绝不重冻结目标**，也不校验 `$SHELL`，仅验证冻结核心目录与 PATH 父目录未漂移或被替换成非预期符号链接，且兼容旧版无此字段的 v1 日志（不推断未冻结 PATH 删除）。
   - Phase B `purge.binary` 在已持 `L1a EX`、`L1b EX`、`bin/agent-hud.lock` 下：
     1. **先执行发布事务恢复**：调 `RecoverInterruptedPublishTx`；若失败或 `.agent-hud-publish-tx.json` 仍存在（**不论 PID 死活**），立即 fail-closed 返 `status = "failed"`（退出码 `1`，保留全部 `.old`/`.upd`/归属/`tx` 与卸载日志）。
     2. **只读核验实时身份与代际（防中断重装误删，含同版本同摘要重装）**：
        - 若 `opts.BinaryRemoved == true` 且磁盘现存稳定二进制 → 重装！返 `manual_required (target_reinstalled)` 完整保留新资产；
        - 若 `opts.BinaryDeleteAttempted == true && !opts.BinaryRemoved`（删除与完成检查点之间崩溃）且稳定二进制存在 → 仅当实时 SHA-256 == `FrozenBinarySHA256`、`.agent-hud-managed.json` 的 `installedAtUnix <= opts.JournalStartedAtUnix`、且实时 `installGenId == FrozenPath.InstallGenID`（若曾冻结）同时成立时方可继续，否则返 `manual_required (target_reinstalled)` 保留；
        - 若 `FrozenPath == nil` 而实时磁盘出现 `.agent-hud-path-managed.json` → 重装！返 `manual_required (target_reinstalled)` 保留；
        - 若 `FrozenPath != nil` 且实时 `.agent-hud-path-managed.json` 存在但损坏/不可读 → fail-closed 返 `failed`；若其 `installGenId != FrozenPath.InstallGenID` → 重装！返 `manual_required (target_reinstalled)` 保留。
     3. **分支 1（二进制因源码仓/无归属/Windows 锁定保留）**：返 `manual_required`（退 `0`），同步保留受管 PATH 与 `.agent-hud-path-managed.json`。
     4. **分支 2（二进制归属与代际匹配）**：先调 `opts.CheckpointBinaryDeleteAttempted()`（失败即中止）→ `root.Remove(binName)`（遇 Windows 锁定回落分支 1）→ 立即调 `opts.CheckpointBinaryRemoved(binPath)`（失败即中止并记 `RemovedPaths`）→ 调用 `UninstallPathForUninstall`（按偏序末位持 `PATH Shared Lock` 清理冻结 PATH 目标）→ 按下表输出 `PreservedPaths` 与日志去留。
     5. **分支 3（二进制已不存在，如外部已删或上次 `BinaryRemoved == true` 后 `--resume`）**：通过上述重装核验后对冻结 PATH 产物与 `.old` 按下表清理；全空时返 `skipped`。

| `UninstallPathForUninstall` 结果 | `purge.binary` `Status` | 退出码 | `.agent-hud-path-managed.json` | `.agent-hud-managed.json` / `.old` | `uninstall-journal.json` |
|---|---|---|---|---|---|
| 全部清理或已无残留 | `"done"`（Branch 3 无任何清理项时 `"skipped"`） | `0` | 删除 | 删除（若仅 `.old` 锁定则转下末行） | 正常收尾删除 |
| 第三方占坑 / 软链 rc / 用户改动受管块 / Windows 既有条目保守跳过 | `"done"`（保留路径入 `PreservedPaths` + `ManualFollowups`） | `0` | 删除 | 删除 | 正常收尾删除 |
| rc 标记块损坏（`skipped_corrupt_marker`）或重装代际冲突（`target_reinstalled`） | `"manual_required"`（保留路径入 `PreservedPaths` + `ManualFollowups`） | `0` | 损坏块时删；重装冲突时保留新记录 | 重装冲突时保留新记录 | 正常收尾删除 |
| 文件系统/注册表硬 I/O 失败（`failed`） | `"failed"`（`BinaryRemoved=true` 与已删二进制合并入 `AffectedPaths`） | `1` | **保留** | **延后至 `--resume` 分支 3 删除** | **保留（供 `--resume` 续接）** |
| PATH 清理完毕但仅残余 `.agent-hud.old.*.exe` 被 Windows 锁定 | `"manual_required"`（锁定 `.old` 入 `PreservedPaths` + `ManualFollowups`） | `0` | 已删除 | 删 `.agent-hud-managed.json`，保留锁定 `.old` | 正常收尾删除 |

## ADDED Requirements

### Requirement: 跨平台受管 `PATH` 自动接入与独立控制（`agent-hud path`）

系统 SHALL 通过单一 Go `PathConfigurator` 在 Linux、macOS 与 Windows 上提供幂等、三态保护、元数据失败可补偿回滚且可逆的用户级 `PATH` 接入（按全局锁偏序末位以独立于 `TMPDIR` 的用户级 PATH 共享锁串行跨 `DataDir` 并发；POSIX 经内核 `os.Symlink` 建 `~/.local/bin/agent-hud` 软链、断链修复禁止覆盖式 `Rename`，按实际启动文件优先级经提交点前重验原语写入带摘要唯一配对标记块；Windows 维护保留 `REG_EXPAND_SZ` 且幂等继承 `addedByAgentHUD` 的用户级 `HKCU\Environment\Path` 并于锁外 2s 预算广播 `WM_SETTINGCHANGE`），经 `agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`、安装脚本及生命周期命令调用，且 SHALL 在正向接入遇到 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 时跳过、在稳定二进制缺失或 `AGENT_HUD_DATA_DIR` 非绝对路径时 fail-closed。

#### Scenario: Linux 已有 `~/.local/bin` 在 `PATH` 中时零修改 shell rc
- **GIVEN** Linux 环境且 `~/.local/bin` 已包含在 `PATH` 中，`<DataDir>/bin/agent-hud` 已安装且 `~/.local/bin/agent-hud` 不存在
- **WHEN** 执行 `agent-hud path install --json`
- **THEN** 系统经直接 `os.Symlink` 创建 `~/.local/bin/agent-hud` 指向 `<DataDir>/bin/agent-hud`，不创建或修改任何 shell rc 文件（`rcAction == "already_in_path"`、`reloadRequired == false`），写入带 `installGenId` 与 `binarySha256` 的 `<DataDir>/bin/.agent-hud-path-managed.json`，且退出码为 `0`

#### Scenario: macOS `zsh`/`.bash_login` 优先级、跨 Shell 增量写入、无末尾换行补齐与真实路径重载指引
- **GIVEN** macOS 环境、`ZDOTDIR` 指向自定义目录、`~/.local/bin` 不在 `PATH` 中，且 `$ZDOTDIR/.zshrc` 末尾无换行符；另有 macOS `bash` 环境已存在 `~/.bash_login`（无 `~/.bash_profile`）
- **WHEN** 连续两次在 `zsh` 下执行 `agent-hud path install --json`，随后切 `SHELL=/bin/bash` 再执行一次
- **THEN** 首次在 `$ZDOTDIR/.zshrc` 补前置换行后追加受管块、返回 `reloadRequired == true` 与基于真实 `$ZDOTDIR/.zshrc` 的安全转义 `source` 指引；第二次返回 `up_to_date` 且字节不变；第三次修改既有 `~/.bash_login`（不新建遮蔽性的 `~/.bash_profile`）并在 `rcFiles[]` 中合并保留两份记录与各自 `blockSha256`

#### Scenario: POSIX 竞态与三态保护拒绝覆写第三方文件、第三方软链、符号链接 rc、最终提交前并发编辑及已改动受管块
- **GIVEN** 情形 A：`~/.local/bin/agent-hud` 为非受管常规文件或第三方软链（含新建与断链修复时并发创建的第三方常规文件）；情形 B：`~/.zshrc` 为符号链接或在临时文件写完紧邻 `root.Rename` 前被外部编辑器并发改写；情形 C：`conf.d/agent-hud.fish` 无受管标记；情形 D：用户手工修改受管标记块内部后执行卸载；情形 E：不同 `DataDir` 与不同 `TMPDIR` 并发操作同一 `$HOME`
- **WHEN** 情形 A–C/E 执行 `agent-hud path install --json`，情形 D 执行 `agent-hud path uninstall --json`
- **THEN** 所有第三方与用户修改文件均保持原样零覆写，分别返回 `skipped_foreign`/`skipped_symlink`/`skipped_concurrent_modification` 与可读指引；跨 `DataDir` 经共享 HOME 锁串行不互相破坏；若元数据落盘失败则经同等级保护回滚本次写入且未漂移的改动

#### Scenario: POSIX shell rc 标记块损坏、稳定二进制缺失或相对/空 `AGENT_HUD_DATA_DIR` 时 fail-closed 保护
- **GIVEN** 情形 A：`~/.bashrc` 仅含开始标记或含重复标记块；情形 B：`<DataDir>/bin/agent-hud[.exe]` 不存在；情形 C：`AGENT_HUD_DATA_DIR=relative/dir` 或 `C:rel` 或空 `DataDir`
- **WHEN** 执行 `agent-hud path install --json`（情形 A 亦测 `path uninstall --json`，情形 C 亦测 `paths.StableBinaryPath(map[string]string{})`）
- **THEN** 情形 A 不改 `~/.bashrc` 返 `skipped_corrupt_marker`；情形 B/C 不建软链不写注册表，返 `ok == false`、`action == "failed"`、`reason == "stable_binary_missing"|"invalid_data_dir"` 与退出码 `1`；空 `DataDir` 时 `StableBinaryPath` 返回 `""` 绝不回退裸文件名

#### Scenario: Windows `HKCU\Environment\Path` 保留 `REG_EXPAND_SZ`、重复安装幂等继承 `addedByAgentHUD` 且锁外广播
- **GIVEN** Windows 环境下（测试强制共享内存 `winEnvPathStore` 与真实注册表访问失败守卫）用户级 `HKCU\Environment\Path` 为 `REG_EXPAND_SZ` 且包含 `%USERPROFILE%\bin`
- **WHEN** 连续两次执行 `agent-hud path install --json`，随后执行 `agent-hud path uninstall --json`
- **THEN** 首次追加 `<DataDir>\bin` 保留 `REG_EXPAND_SZ`、写后回读验证、记录 `addedByAgentHUD: true` 并于释放全部锁后 2s 总预算广播 `WM_SETTINGCHANGE`；第二次幂等识别已有归属**保持 `addedByAgentHUD: true`**；卸载时仅移除 `<DataDir>\bin` 保留 `%USERPROFILE%\bin` 与 `REG_EXPAND_SZ`；若安装前 `<DataDir>\bin` 已存在且无既有归属，记录 `addedByAgentHUD: false` 且卸载不移除

#### Scenario: `--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1` 仅跳过正向接入而不阻断显式卸载
- **GIVEN** 设置 `AGENT_HUD_NO_MODIFY_PATH=1` 或传入 `--no-modify-path`
- **WHEN** 分别执行 `agent-hud init --apply`、`agent-hud setup --no-modify-path`、`scripts/install.sh`、`scripts/install.ps1`、`agent-hud path install`，以及在设置 `AGENT_HUD_NO_MODIFY_PATH=1` 下执行 `agent-hud path uninstall`
- **THEN** 所有正向接入路径均不改软链/rc/注册表并返回 `opt_out` 与只读 `pathGuidance`；显式 `agent-hud path uninstall` 仍正常按归属移除此前创建的受管 PATH 产物

---

### Requirement: 静默更新检查、官方锚定四重校验下载与 `agent-hud update` CLI

系统 SHALL 提供 `agent-hud update [--check] [--force] [--background] [--post-apply] [--from-version <v>] [--expected-version <v>] [--expected-sha256 <hex>] [--host <h>] [--offline] [--config <path>] [--cwd <dir>] [--json]`，按冻结优先级决策表、含 `--host` 的 Fail-Closed `EffectiveNetworkPolicy`、120s Stage 1 总预算与 `<CacheDir>/sync-state/update.flock` 单飞退避（150s 续租在途租约与 `UpdateStateStore.IsPendingAttemptActive` 活性判定）执行更新：仅从官方 `github.com` 解析最新稳定版 tag（严格 `vX.Y.Z`）并从精确 5 主机官方白名单拉取严格无冲突 `checksums.txt`，经 `ReleaseFetcher.DownloadArchive` 支持 `AGENT_HUD_MIRRORS` HTTPS 镜像逐源校验回退，经 `ArchiveVerifier` 完成防穿越/防硬软链/防重复条目/防膨胀解压、二次二进制 SHA-256 校验，且仅在全部前置校验通过后执行暂存二进制 `--version` 验证。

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

#### Scenario: Fail-Closed 离线、配置异常、`dev` 构建与非受管/源码仓二进制严格阻止更新且超 60s 慢下载零风暴
- **GIVEN** 情形 A：离线/配置异常/`dev`/源码仓/非绝对 `AGENT_HUD_DATA_DIR`/非受管二进制；情形 B：多源镜像下载持续超过 60s（在 120s 总预算内）期间多个独立短进程 `render` 触发
- **WHEN** 分别以 `--background` 与前台显式 `agent-hud update`（含 `--force`）执行，以及在离线配置下执行 `--post-apply`
- **THEN** 离线/配置错零网络返 `skipped (offline)` 退 `0`；`dev`/源码仓/非受管在 `--background` 下写入 `lastAttemptUnix = now` + `nextAllowedUnix = now + interval`（保 `lastCheckUnix == 0`）防风暴，前台返 `1`；情形 B 因 150s 续租在途租约覆盖多源下载全程，后续短进程 `render` 零重复拉起；`--post-apply` 零网络执行不受离线策略阻断

---

### Requirement: 两层无环锁原子提交、完整状态机发布事务崩溃自愈、清扫互斥与写锁内代际绑定后置联动

系统 SHALL 严守全局唯一两层无环锁偏序（`L1a → L1b → L2 → L3 → update.flock → bin/agent-hud.lock → PATH/资产子锁`），经 `BinaryManager.CommitStagedBinary` 同目录复制至独立命名 `.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]` 重验 SHA-256 并经完整状态机 `.agent-hud-publish-tx.json` 完成原子发布与全分支崩溃/归属失败自愈（Windows rename-aside `.agent-hud.old.<ts>.<pid>.<4hex>.exe`，`InstallToStable` 同步复用且默认不降级更高稳定版），保证 `SweepOrphans` 与 Stage 1/2 零竞态，并在解锁后经 `PostApplyRunner` 核验稳定摘要拉起新二进制，在 `L1a → L1b → bin/agent-hud.lock → 资产锁` 内复核代际执行保守 `--post-apply --json`。

#### Scenario: 慢速下载期间并发 `SweepOrphans`、重复更新或启动 `uninstall` 时零误删且锁序零反转
- **GIVEN** 更新 A 处于 Stage 1（持 `L2 SH → update.flock EX`，写入 150s 续租在途租约与 `pendingAttempt`）向 `<CacheDir>/update-stage/` 写入超 600s 的暂存文件（PID 仍存活），并发触发 `SweepOrphans` 与更新 B，随后 Stage 1 解锁后 `uninstall --apply` 抢先取得 `L1a (LOCK_EX)`
- **WHEN** 并发 `SweepOrphans` 扫描、更新 B 进入 Stage 1、更新 A 进入 Stage 2
- **THEN** `SweepOrphans` 按 `L1a → L1b → L2 → L3 → Tier 2` 顺序运行且遇 `update.flock` 忙或活 PID/`pendingAttempt` 引用时绝不删除暂存文件；更新 B 经 `IsPendingAttemptActive` 见活跃 `pendingAttempt` 返回 `already_running` 零重复下载；更新 A 在 Stage 2 检出 `ErrUninstallInProgress`，删除自身暂存且零改 `<DataDir>/bin`

#### Scenario: Windows rename-aside 全分支崩溃点（`prepared`/`old_moved`/`new_activated`/`provenance_committed`/首次安装）均可经 `.agent-hud-publish-tx.json` 恢复且 `.old` 绝不被误删
- **GIVEN** Windows 环境下 `<DataDir>\bin\agent-hud.exe` 正在运行（原 `ModTime` 为 30 天前）
- **WHEN** 分别模拟：① 正常 rename-aside 替换；② `prepared` 崩溃（含首次无旧版安装）；③ `old_moved` 后移入新 `.exe` 失败（含自动迁回）；④ `old_moved` 后进程崩溃（PID 已死，稳定文件缺失），随后触发 `SweepOrphans`、`purge.binary` 与下次恢复；⑤ `new_activated` 后 `.agent-hud-managed.json` 写失败；⑥ `provenance_committed` 后删 `tx` 前崩溃；⑦ 损坏 `tx` 文件
- **THEN** ① 正常完成且不冲突 `reBootstrapStage`；②③④⑤⑥ 经 `RecoverInterruptedPublishTx` 完整收敛至一致状态（且 `SweepOrphans` 见稳定文件缺失或未闭合 tx 绝不删 `.old`）；⑦ 损坏 `tx` 在清扫与卸载均 fail-closed 保留全部文件不误删

#### Scenario: 阶段 3 经 `PostApplyRunner` 核验后在资产写锁内复核代际，并发抢先发布新版时旧版返 `superseded` 零回写
- **GIVEN** 情形 A：新二进制（`2.0.3`）已提交落盘，Claude 持有受管且未 `skillOptOut` 的 `SKILL.md`、Agy 的 `SKILL.md` 已被用户改动（`foreign`）、Pi 绑定受管 `<DataDir>/pi-package/`、无 `.agent-hud-path-managed.json`，且本地正运行 `2.0.2` Daemon；情形 B：`2.0.3` 的 `--post-apply` 通过首次进程检查后、尚未获取资产写锁前，并发升级抢先完成 `2.0.4` 发布
- **WHEN** 分别执行 `PostApplyRunner.RunPostApply` 与 `--post-apply --expected-version 2.0.3 --expected-sha256 <sha203> --json`
- **THEN** 情形 A 更新 Claude `SKILL.md` 与 `<DataDir>/pi-package/`、保留 Agy 用户改动、不新建未登记软链/rc、停机旧版 `2.0.2` Daemon（`2.1.0` 不停机）；情形 B 在 `L1a → L1b → bin/agent-hud.lock → 资产锁` 内复核摘要失配，零回写任何 `2.0.3` 资产并返 `skipped (superseded)`

---

### Requirement: 跨平台对称安装脚本（`scripts/install.sh` 与新增 `scripts/install.ps1`）

系统 SHALL 保持 `scripts/ensure-binary.{sh,ps1}` 作为仅向 stdout 输出安装路径的纯二进制获取原语（严格在持 `bin/agent-hud.lock` 内先执行 `.agent-hud-publish-tx.json` 恢复、再验非符号链接与 `.agent-hud-managed.json` 活摘要、最后方执行 `--version` 且非 `AGENT_HUD_FORCE=1` 时不降级更高受管稳定版，并统一校验绝对 `AGENT_HUD_DATA_DIR`），并在 `scripts/install.sh`（POSIX，支持 `--no-modify-path` 与 `--wire <host>` 任意顺序）与新增的对称 `scripts/install.ps1`（Windows，支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`）中在获取二进制后默认调用 `"$BIN_PATH" path install` 完成终端直启接入并输出生效提示。

#### Scenario: `scripts/install.sh` 与 `scripts/install.ps1` 默认完成安装与 PATH 接入，锁内复核防并发降级与归属前置校验
- **GIVEN** 隔离临时主目录与有效二进制源；另构造：① 稳定槽位已被第三方非受管二进制占坑（验证脚本未验归属前不执行其 `--version`）；② 旧版脚本下载期间并发进程升级稳定槽位至 `9.9.9`；③ 存在未闭合 `.agent-hud-publish-tx.json`
- **WHEN** 分别运行 `scripts/install.sh`（及 `--no-modify-path`）、`scripts/install.ps1`（及 `-NoModifyPath`）与 `ensure-binary.{sh,ps1}`
- **THEN** 默认安装后落盘并经 `"$BIN_PATH" path install` 接入 PATH，跳过参数时不改 PATH；锁内复核阻止并发降级（保留 `9.9.9`）、未验归属不执行未知目标，并正确恢复未闭合发布事务

## MODIFIED Requirements

### Requirement: 无头初始化探测与分步幂等应用（`agent-hud init`）（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；默认接入受管 `PATH`、新增 `--no-modify-path`、`.test` 跳过、不降级更高稳定版、非致命 PATH 告警与修正 `InspectBinary` 判定）

`agent-hud init --apply` SHALL 在稳定二进制落盘或确认就位后（`InstallToStable` 复用持久化事务/rename-aside 且锁内不降级更高受管稳定版；排除 `--no-install-binary`、`binRes.Action == "skipped"` 如 Go `.test` 二进制、以及 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1`）调用 `PathConfigurator.InstallPath` 配置终端直启 `PATH`（硬 I/O 错作非致命告警记录至 `Binary.PathResult`，不阻断配置保存与宿主接线），并在 `BinaryStatus` 中报告受管软链与 `PATH` 配置状态（`pathShadowed` 仅在 `stableExists` 为真时触发）；`init --detect` 保持纯只读无锁。

#### Scenario: `init --apply` 默认安装二进制并配置受管 PATH，支持 `--no-modify-path`、`.test` 跳过、防降级与非致命 I/O 降级
- **GIVEN** 隔离环境下的首次无头初始化（含注入正常可执行文件、已有更高版本 `2.0.3` 受管稳定二进制、默认 `.test` 二进制与只读 `$HOME` 四种情形；Windows 均经统一装配共享内存 `winEnvPathStore`）
- **WHEN** 执行 `agent-hud init --apply --hosts none --json`（及附加 `--no-modify-path`）
- **THEN** 正常可执行文件落盘并接入 PATH；已有更高受管 `2.0.3` 时不被旧二进制降级；附加 `--no-modify-path` 时跳过接入并记录 `Binary.PathConfigStatus == "opt_out"`；默认 `.test` 跳过 `InstallPath`；只读 `$HOME` 遇 I/O 错时记录非致命 `Binary.PathResult` 告警且 `init --apply` 仍正常完成

---

### Requirement: 独立终端 TUI 与非 TTY 兼容性保留（`agent-hud setup` / `agent-hud config`）— 明确与无头引擎共存边界（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；补齐 `setup` 与 `config --wizard` 保存时的事务锁稳定二进制安装、受管 `PATH` 接入与 `--no-modify-path` 支持）

`agent-hud setup [--no-modify-path]` 与 `agent-hud config --wizard [--no-modify-path]` 复用既有 `WizardOptions.Env`，完成向导保存时 SHALL 持 `L1a (LOCK_SH)` 事务锁依次调用 `InstallToStable`（即便未勾选宿主也执行，`.test` 静默跳过、不降级更高稳定版）与 `PathConfigurator.InstallPath`（尊重 `--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1`，硬 I/O 错误作非致命告警，退出 `AltScreen` 后向 stdout 输出摘要与 `pathGuidance`），再保存全局配置并绑定所选宿主，同时完整保留既有非 TTY 退出码 `2` 契约。

#### Scenario: `setup` 向导保存时同步落盘稳定二进制并接入 PATH
- **GIVEN** 用户在交互终端完成 `agent-hud setup` 第 5 步确认保存且未设 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1`（Windows 共享内存 `winEnvPathStore`）
- **WHEN** `finalizeAndSave` 执行
- **THEN** 在 `L1a (LOCK_SH)` 下将稳定二进制安装至 `<DataDir>/bin/agent-hud[.exe]` 并完成受管 PATH 接入，宿主配置绑定至稳定路径；若非 TTY 启动则仍直接返回退出码 `2`

---

### Requirement: 两阶段四锁无环内核互斥、目录句柄钉住与 `--expected-run-id` 可恢复安全卸载（`agent-hud uninstall --plan/--apply`）（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；扩展冻结代际与完整 `FrozenPathManifest`、删除意图与 `BinaryRemoved` 双检查点、发布事务前置恢复、`PreservedPaths` 公开 DTO、`UninstallPathForUninstall` 零自冲突清理及更新缓存清理）

`agent-hud uninstall --plan/--apply` SHALL 在首次 `Apply` 冻结 `FrozenBinarySHA256`、完整 `FrozenPathManifest` 与 `UpdateStageDir` 进 `UninstallJournalTargets`（`--resume` 预检绝不重冻结目标亦不校验 `$SHELL`，仅验证冻结父目录未漂移且兼容旧版 v1 日志不推断未冻结 PATH 删除），在 Phase B 严守 `L1a → L1b → L2 → L3 → update.flock → bin/agent-hud.lock → PATH Shared Lock` 执行 `purge.cache` 与 `purge.binary`（删前必先运行发布事务恢复，未闭合/不可恢复事务不论 PID 死活一律 fail-closed；在域锁与发布锁内只读核验实时 `installGenId`、二进制摘要与 `installedAtUnix`；经 `PurgeOptions` 双检查点回调分别在删前持久化 `BinaryDeleteAttempted`、删后持久化 `BinaryRemoved` 防中断后同版/新版重装误删，再经 `UninstallPathForUninstall` 清理冻结 PATH 并公开 `UninstallStepResult.PreservedPaths`）。

#### Scenario: `uninstall --apply --purge-binary --confirm-purge` 无自冲突清理、输出 `preservedPaths`，且中断后重装（含同版同摘要重装）`--resume` 绝不误删
- **GIVEN** 情形 A：稳定二进制、受管软链与 `~/.zshrc` 标记块均存在（另测第三方替换软链）；情形 B：首次卸载经双检查点删完二进制后因 PATH 硬 I/O 失败保留日志，用户切 `$SHELL` 执行 `--resume`；情形 C：情形 B 中断后（含删完二进制但 `BinaryRemoved` 检查点尚未落盘崩溃的极端情况）用户重装了新版本或**同版本同摘要**二进制，随后仍执行原日志 `--resume --expected-run-id <A>`；情形 D：Windows 稳定二进制运行锁定；情形 E：存在损坏/不可恢复的 `.agent-hud-publish-tx.json`（PID 已死）
- **WHEN** 执行 `agent-hud uninstall --apply --purge-binary --confirm-purge --json`（B/C 带 `--resume --expected-run-id`）
- **THEN** 情形 A 零锁自冲突移除全部受管产物，第三方替换软链保留并出现在 `steps[].preservedPaths`；情形 B 不报 `resume_target_drift` 续接清完残留并合并保留历史 `affectedPaths`；情形 C 检出重装代际/时间戳变化返回 `manual_required`（`target_reinstalled`）且**完整保留重装后的新资产**；情形 D 返 `manual_required` 保留二进制与 PATH；情形 E fail-closed 返 `failed` 绝不删 `.old`/`.upd`/tx

#### Scenario: 活跃更新与异常孤立 `update.flock` 两层防护下的 `uninstall --apply --purge-cache`
- **GIVEN** 情形 A：真实 Stage 1 活跃更新持有 `L2 (LOCK_SH) → update.flock (LOCK_EX)`；情形 B：异常进程仅持有 `update.flock (LOCK_EX)` 而未持 `L2`；情形 C：`update.flock` 空闲且存在 `update.json` 与 `update-stage/.stage-*`
- **WHEN** 执行 `agent-hud uninstall --apply --purge-cache --confirm-purge --json`
- **THEN** 情形 A 在 Phase B 域锁阶段立即 fail-closed 返回 `uninstall_in_progress`（退 `1`）并保留日志供 `--resume`；情形 B 在 `purge.cache` Pass 1 检出活跃 `update.flock` fail-closed 返 `failed`（退 `1`）；情形 C 白名单清理 `update.json` 与 `update-stage/.stage-*` 并保留 `update.flock`

---

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`；新增全局 `update` 配置块、`config apply --patch-json` 原生类型与字符串拒收、`EffectiveNetworkPolicy` 门控与工作区防放宽约束）

配置模型、Schema（`schemas/config.schema.json`）、`cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 与字符串分支类型校验）、`DiffProfile`、`ValidateProfile` 与 `EffectiveNetworkPolicy` SHALL 支持顶层 `update.mode`（`"auto"|"notify"|"off"`，默认 `"auto"`）与 `update.checkIntervalHours`（`1..168`，默认 `24`，`config apply --patch-json` 仅接受原生 JSON 整数并拒绝 JSON 字符串 `"48"` 与浮点 `48.5`，保留普通 CLI `--set` 兼容），在全路径（`set`/`unset`/JSON Patch/JSONC 读盘）禁止 `hostOverrides.<h>.update`，且工作区 `.agent-hud.jsonc` 不得放宽全局 `update.mode`（含全局 `behavior.offline = true`）或缩短全局生效基线 `update.checkIntervalHours`（含默认基线 `24` 与显式全局值，违者剥离并产出 `SecurityWarning`）。

#### Scenario: `config apply --patch-json` 原生整数写入与字符串拒收、拒绝 `hostOverrides.*.update` 且分别拦截默认基线 `24` 与显式基线 `48` 的工作区放宽
- **GIVEN** 情形 A（默认基线）：全局仅设 `update.mode = "off"`（未显式设 `checkIntervalHours`，生效基线 `24`），工作区设 `update.mode = "auto"` 与 `update.checkIntervalHours = 1`；情形 B（显式基线）：独立全局配置经 `agent-hud config apply --patch-json '{"set":{"update.checkIntervalHours":48,"update.mode":"notify"}}'` 写入 `48`，工作区设 `update.checkIntervalHours = 1`
- **WHEN** 分别执行上述 `config apply --patch-json`（含非法字符串 `"48"`、浮点 `48.5` 与 `hostOverrides.claude.update.mode`）并加载工作区生效配置
- **THEN** 原生整数 `48` 合法写入，字符串 `"48"`、浮点 `48.5` 与 `hostOverrides.claude.update.mode` 均被拒绝；情形 A 工作区放宽被剥离并产 `SecurityWarning` 且生效间隔保持 `24`；情形 B 工作区 `1` 被剥离并产 `SecurityWarning` 且生效间隔保持 `48`

---

### Requirement: 并发隔离、延迟提交与非阻塞退出（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`；统一既有同步与新更新触发器绑定当前可信可执行文件身份、长驻 60s 防抖与 `notify` 模式低优先级 `Notice`）

`RenderService` SHALL 在热路径严格保持零同步网络与恒退出码 `0`：**既有 `BackgroundTrigger`（价格/配额同步）与新 `BackgroundUpdateTrigger` 统一绑定启动期采集的当前可信可执行文件身份（`absPath + SameFile + SHA-256`）并在每次启动前实时重验身份与摘要（漂移或空路径即跳过，绝不启动被替换文件或裸文件名）**；更新触发仅无锁读取 `<CacheDir>/sync-state/update.json`，经长驻进程 60s 内存防抖与统一冷却公式到期且 `EffectiveNetworkPolicy.UpdateCheck == true`（IPC 非默认 `ConfigPath` 强制为 `false`）且非 `dev` 构建时非阻塞拉起脱离短进程 `update --background --host <h>`（`NoWorkspace` 传 `--cwd=`；MCP 经 220ms Winning Gate 延迟提交，超时/降级与 `ReadOnly` 零触发）；`update.mode == "auto"` 时不在 `LayoutIR.Notice` 展示任何更新提示，仅在 `update.mode == "notify"` 且发现新稳定版且当前无配置告警时展示本地化低优先级单行更新提示。

#### Scenario: 同步与更新触发器在长驻进程映像被替换后均拒绝拉起，高频渲染零风暴，`auto` 零 Notice 且 `notify` 低优先级不覆盖配置告警
- **GIVEN** 长驻 `daemon`/`mcp` 已启动并绑定初始化可执行文件身份，随后同路径稳定槽位被替换为另一文件或软链；另备正常环境且 `<CacheDir>/sync-state/update.json` 记录 `latestVersion = "2.0.3"`、当前 `"2.0.2"`
- **WHEN** 在替换后触发价格/配额同步与后台更新，以及在正常环境高频并发调用 `render` 并分别测试 `mode = "auto"`、`mode = "notify"`（正常配置）与 `mode = "notify"`（配置恢复警告）
- **THEN** 路径被替换后 `BackgroundTrigger` 与 `BackgroundUpdateTrigger` 均因身份/摘要漂移拒绝启动（零执行替换文件）；正常环境长驻 60s 防抖抑制高频风暴；`auto` 模式无任何 `Notice` 行；`notify` 正常配置展示本地化 `v2.0.3` 提示；存在配置告警时保留配置告警不被覆盖

---

### Requirement: 环境诊断与安全自愈（`agent-hud doctor [--fix]`）— 增量输出二进制/PATH、Skill 状态、5 规则语义漂移与全量 `RepairReport` 脱敏，并以独立 action 安全修复受管 Skill（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；新增只读受管 PATH 与更新状态诊断、中断发布事务自愈及以独立 `path.symlink` action 保守修复已登记断链软链）

`agent-hud doctor` SHALL 在零网络、零写盘前提下输出受管 PATH 接入状态（含精确遮蔽判定）与来自 `<CacheDir>/sync-state/update.json` 的 `update` 缓存摘要；`agent-hud doctor --fix` SHALL 以独立 `RepairAction`（`id = "path.symlink"`）调用 `PathConfigurator.RepairManagedSymlinkIfOwned`（仅在 `.agent-hud-path-managed.json` 明确登记且未设 `AGENT_HUD_NO_MODIFY_PATH=1` 且 `stableExists` 为真时修复缺失/断链软链，绝不写 rc/注册表），并在 `orphans.sweep` 中按全局两层无环锁序（仅 `<DataDir>/bin` 已存在时取 `L1b`）安全恢复中断的 `.agent-hud-publish-tx.json` 并与 `update.flock`/`bin/agent-hud.lock` 互斥清扫过期的 `<CacheDir>/update-stage/` 与未锁定 `<DataDir>/bin/.agent-hud.old.*.exe`。

#### Scenario: `doctor` 零网络报告 PATH 遮蔽与缓存更新状态，`doctor --fix` 仅保守修复已登记断链受管软链并安全清扫
- **GIVEN** `~/.local/bin/agent-hud` 曾在 `.agent-hud-path-managed.json` 中登记为受管软链但被意外删除，且 `<CacheDir>/sync-state/update.json` 记录了最近检查结果
- **WHEN** 先执行 `agent-hud doctor --json` 再执行 `agent-hud doctor --fix --json`
- **THEN** `doctor` 零网络且零写盘报告 `binary.managedSymlinkStatus: "missing"` 与 `update` 缓存摘要；`doctor --fix` 执行 `id: "path.symlink"` 重建指向 `<DataDir>/bin/agent-hud` 的受管软链（若未登记、opt-out 或被第三方占据则保守跳过零改 rc）并安全清扫过期暂存与 `.old` 文件
