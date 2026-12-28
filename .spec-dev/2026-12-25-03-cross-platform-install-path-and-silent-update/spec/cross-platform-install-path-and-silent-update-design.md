# 跨平台安装路径接入与静默自动更新（cross-platform-install-path-and-silent-update）设计

## 目标与成功标准

> 原始需求：路线图子项目 `#2` — `.spec-dev/roadmaps/2026-12-25-01-agent-hud-v2-polish-and-distribution.md`（覆盖原始需求 `#1`「二进制文件安装位置和环境变量(安装后需要能直接通过命令行/终端启动二进制，需要关注linux/mac/windows的情况)」与 `#2`「自动更新、更新检查机制，做到静默更新」）。

在保留 `<DataDir>/bin/agent-hud[.exe]` 作为唯一权威二进制与锁目录的前提下，为 Linux、macOS 与 Windows 提供统一、安全、可逆的终端直启 `PATH` 接入机制（显式以 `ADR-0013` 取代 `ADR-0012` 中「永不修改 shell rc 或 `~/.local/bin`」的旧限制），并建立热路径零同步网络、Fail-Closed 离线优先、官方 `checksums.txt` 锚定校验、带完整状态机持久化崩溃恢复的 Windows 运行中文件替换，以及带写锁内代际校验保守联动的静默自动更新子系统。

**成功标准**：
1. 跨平台终端直启 `PATH` 接入：在 Linux、macOS 与 Windows 上通过 `scripts/install.sh`、`scripts/install.ps1`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard` 或 `agent-hud path install` 安装后，终端可直接执行 `agent-hud`（Linux `~/.local/bin` 已在 `PATH` 时零改 rc 且当前终端即生效；macOS/其余 Shell 按实际启动文件优先级写入唯一配对受管标记块；Windows 写入用户级 `HKCU\Environment\Path` 保 `REG_EXPAND_SZ` 并于锁外有界广播 `WM_SETTINGCHANGE`，无需管理员权限）；全部正向接入入口支持 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 跳过，严格三态保护第三方文件、符号链接 rc 与提交点前重验的并发编辑器保护，并在 `agent-hud uninstall --apply --purge-binary` 或 `agent-hud path uninstall` 时按冻结归属代际可逆清理且不留悬空软链、不误删中断后重装的新版本。
2. 静默自动更新与检查机制：热路径（`render`/`daemon`/`mcp`）保持严格零同步网络与既有退出码/截止红线，统一由启动时采集并核验文件身份+摘要的**当前可信可执行文件**（同时覆盖既有 `BackgroundTrigger` 与新 `BackgroundUpdateTrigger`，绝不回退裸文件名或未验证稳定槽位）按 `update.mode`（默认 `"auto"`，支持 `"notify"`/`"off"`）与 `update.checkIntervalHours`（默认 `24`）脱离拉起 `update --background --host <h>`（长驻进程带内存 60s 防抖，Stage 1 严格 120s 总预算并持锁即刻写入覆盖全预算的 150s 在途租约且多源切换续租）；官方 GitHub `releases/latest` 302 与 `checksums.txt`（精确 5 主机 HTTPS 白名单）作信任锚点，大体积归档支持 `AGENT_HUD_MIRRORS` 镜像回退并强制归档 SHA-256 + 解压安全校验 + 二进制 SHA-256 + 暂存 `--version` 四重门禁；严格沿全局唯一两层无环偏序（`L1a → L1b → L2 → L3 → sync-state/update.flock → bin/agent-hud-publish.flock → PATH/资产子锁`）同目录复制重验并经完整状态机 `.agent-hud-publish-tx.json` 完成原子发布（Windows rename-aside `.agent-hud.old.<ts>.<pid>.<4hex>.exe` 与全分支崩溃自愈，`InstallToStable` 与 `ensure-binary.{sh,ps1}` 锁内同步复用且默认不降级更高稳定版）。
3. 后置联动与静默体验：新二进制原子落盘释放全部锁后，经可替换出站端口 `PostApplyRunner`（拉起前校验目标非符号链接且活 SHA-256 精确匹配 `committedSHA256`）调用**新二进制**执行有界（10s）保守后置同步；每个受管资产（`SKILL.md`、`<DataDir>/pi-package/`、已登记 POSIX 软链）在 `L1a → L1b → bin/agent-hud-publish.flock → 资产锁` 内复核当前稳定槽位摘要与代际，阻断并发发布并杜绝旧版回写新版资产，同时清理未锁定 `.old` 并经 `ShutdownIfOutdated` 严禁降级地优雅停旧 Daemon；`auto` 模式 HUD 彻底零提示，仅 `notify` 模式且无高优配置警告时在 `LayoutIR.Notice` 展示低优先级更新提示。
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
  - 标准 POSIX 文件系统对非协作外部进程既无内核级原子条件 `rename(2)`（shell rc 文件写入），亦无内核级原子条件 `unlinkat(2)`（受管断链修复与受管软链卸载）：本设计将 rc 的最终 `Lstat + SameFile + SHA-256` 核验紧贴 `root.Rename` 前（新建文件直用 `O_CREATE|O_EXCL`），将受管软链的最终 `Lstat + ModeSymlink + SameFile + Readlink` 核验紧贴 `root.Remove` 前（新建直用内核 `os.Symlink` `EEXIST`），属于尽力收窄非协作进程竞态的并发检测而非对同 UID 非协作进程的绝对零窗口承诺；跨 `DataDir` 的 `agent-hud` 自身协作进程间则由共享 PATH 资源锁严格串行；
  - **混合版本遗留旧锁兼容边界**：现代版本（Go / `ensure-binary.{sh,ps1}`）之间由永久 OS 内核锁 `<DataDir>/bin/agent-hud-publish.flock` 严格串行（零陈旧锁回收竞态），且每次进入临界区均在内核锁内通过精确 `link(2)`/`CreateHardLinkW` 完整令牌发布并独占持有兼容旧版的 `bin/agent-hud.lock` 形成与运行中旧版 v2.0.2 发布者的双向互斥；旧版死锁的代际失效严格写入仅现代进程读写的独立记录 `.agent-hud-gen-invalidated.json`（绝不在未持兼容锁前覆写共享 `.agent-hud-managed.json`），且回收任意死亡兼容锁前均紧贴删除点复验非符号链接、文件身份（`SameFile`）与逐字节令牌以主动避免删除已被旧版替换的活锁；未升级旧版 v2.0.2 进程自身仍沿用检查后删除且标准 OS 无原子条件 `unlink`，故混合版本并发回收同一死锁时在最终检查与 `unlink` 之间仍存在极窄微秒级边界（所有发布者升级至新版本后永久消失）；在文件系统支持硬链且当前实现具备可用的精确目标硬链发布原语时，现代协议消除自身产生空/半截锁的窗口，若因旧版崩溃、文件系统不支持硬链或宿主缺少可用精确硬链原语而采用独占创建回退（`O_CREATE|O_EXCL`/`set -C`/`CreateNew` 创建与写入分离）或外部损坏遗留空/截断/不可验证的 `LockUnknown` 锁文件，现代进程绝不按锁龄强拆，而是明确交由人工核验恢复边界并由 `agent-hud doctor` 输出可操作指引；
  - **跨平台文件身份冻结边界**：`UninstallJournalTargets.FrozenBinaryFileIdentity`（Unix `Dev`/`Ino` + `Size` + `ModTimeUnixNano`；Windows `VolumeSerial`/`FileIndexHigh`/`FileIndexLow` + `Size` + `ModTimeUnixNano`）作为 `--resume` 纵深防御补充，文件身份无法获取或失配时一律保守返 `manual_required`；因少数文件系统跨删建存在 inode/FileIndex 复用可能，本设计仍以不可预测的 16-hex `publishGenId` 与旧版死锁回收即时失效机制为主防线。
- **不可接受结果**：后台触发（含既有 `sync` 与新 `update`）不得执行未验证身份/已漂移文件或裸文件名；Stage 2 不得在锁内复验归属活摘要前执行目标 `--version`；发布事务在任意合法崩溃点（含恢复中断重入）不得丢失唯一可恢复 `.old`、误删非预期暂存文件或陷入 `ErrUnrecoverablePublishTx` 死锁；`uninstall --resume` 不得误删中断后重装的新版本（含同秒同版本同摘要重装及无 PATH 场景）；PATH 接入与清理不得静默覆写既有第三方文件/软链/符号链接 rc/用户改动块或降级 Windows `REG_EXPAND_SZ`；更新与卸载不得违反全局无环锁偏序或阻断 `render`/`hook` 恒返回退出码 `0`。

## 关键决策

- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md)（取代 ADR-0012）权威二进制留守 `<DataDir>/bin` + 分平台受管 `PATH` 接入与代际可逆清理**（用户明确决定）：完整延续 `ADR-0012` 中无头 `--json` 生命周期引擎、单源受管 `SKILL.md`、Pi 首次快照多重集恢复、四锁无环屏障、按请求隔离刷盘可验证关停与两阶段可恢复卸载的全部关键不变量，**显式取代**其中「稳定二进制仅靠只读 `PATH` 指引、永不修改 `~/.local/bin` 或 shell rc」的条款。Linux/macOS 在 `~/.local/bin/agent-hud` 维护受管软链（新建直调 `os.Symlink` 借内核 `EEXIST` 拒覆盖；断链修复仅针对明确指向受管目标的悬空软链，在 `OpenPinnedRoot` 内将 `Lstat+ModeSymlink+SameFile+Readlink` 复验紧邻 `root.Remove` 前执行后再 `os.Symlink`，绝不用覆盖式 `Rename` 并诚实声明非协作 POSIX `unlinkat` 剩余微秒级边界；仅当 `~/.local/bin` 不在 `PATH` 时按启动文件优先级向用户 shell rc 写入唯一配对标记块），Windows 经 `golang.org/x/sys/windows/registry` 写入用户级 `HKCU\Environment\Path`（保留 `REG_EXPAND_SZ`、幂等继承 `addedByAgentHUD`、锁外有界广播 `WM_SETTINGCHANGE`）。全部 PATH 变更由唯一 Go `PathManager` 实现（`internal/port.PathConfigurator`），写入 `<DataDir>/bin/.agent-hud-path-managed.json`（`0600`，带随机 `installGenId`、关联 `binarySha256`/`binaryPublishGenId` 与每 rc 块 `blockSha256`）并在元数据落盘失败时对仍匹配本次写入的改动执行同等级保护的补偿回滚；保持 `.agent-hud-managed.json` Schema v1 向后兼容，仅增选填 `publishGenId` 字段（每次实际二进制发布——含同摘要重装——由 Go 与 `ensure-binary.{sh,ps1}` 统一生成新随机 16-hex 代际，旧版无该字段仍可兼容读取）。
- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 统一可信执行身份、`update.mode = "auto"` 三阶段静默自更新与官方 `checksums.txt` 信任锚点**（用户明确决定 + 安全收口）：配置新增全局顶层 `update` 节（`mode`: `"auto"|"notify"|"off"` 默认 `"auto"`，`checkIntervalHours`: `1..168` 默认 `24`；禁置于 `hostOverrides`，接入 `cli/config_lifecycle_cmd.go` 原生 JSON Patch 类型分类且对 `update.checkIntervalHours` 显式拒绝 JSON 字符串；工作区仅允许单调收紧 `mode` 且不可缩短全局生效基线间隔，全局 `behavior.offline = true` 时工作区放宽亦剥离并产出 `SecurityWarning`；接入 Fail-Closed `EffectiveNetworkPolicy`，IPC 非默认 `ConfigPath` 强制置 `UpdateCheck = false; UpdateAutoApply = false`）。**既有 `BackgroundTrigger`（价格/配额同步）与新 `BackgroundUpdateTrigger` 统一绑定启动时采集的当前可信可执行文件身份（`absPath + FileInfo(SameFile) + SHA-256`）**，每次启动前实时重验身份与摘要（漂移即跳过），彻底杜绝盲目执行未校验稳定槽位或裸文件名。版本发现走官方 `https://github.com/FlameMida/agent-hud/releases/latest` 无自动跳转 HTTPS 探测严格 `^v[0-9]+\.[0-9]+\.[0-9]+$`，`checksums.txt` 严格限 5 个官方 HTTPS 主机白名单；大体积归档经 `ReleaseFetcher.DownloadArchive` 支持 `AGENT_HUD_MIRRORS` 逐源校验回退，经 `ArchiveVerifier` 完成归档安全解压、二进制 SHA-256 与暂存 `--version` 验证。
- **[ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 全局唯一两层无环锁偏序、完整状态机发布事务与写锁内代际后置联动**（用户明确决定 + 架构细化）：
  - **全局唯一严格无环锁偏序（涵盖跨 `DataDir` PATH 共享资源锁与资产锁）**：
    ```text
    Tier 1 (Lifecycle Domain Locks):  L1a (Data) → L1b (Binary) → L2 (Cache) → L3 (Config)
    Tier 2 (Subsystem Internal Locks): sync-state/update.flock → bin/agent-hud-publish.flock → [PATH Shared Lock | Asset Locks (pi-package.lock / host+skill locks)]
                                       (config.jsonc.lock 独立位于 L3 之后，永不交叉)
    ```
    允许跳过本操作不需要的锁；严禁反向取锁、严禁已持 `EX` 重取同锁 `SH`、严禁 `SH` 隐式升 `EX`。
  - **完整持久化发布事务（`.agent-hud-publish-tx.json`）与 5 态 14 行封闭可重入恢复真值表**：强制 `targetName` 精确匹配平台二进制名、`oldName`/`tmpName` 匹配各自专属正则且三者互异、`txId`/`publishGenId` 严格统一为 16-hex（`^[0-9a-f]{16}$`），删除 `tmpName` 前强制核验常规文件类型与预期 `newSha256`；引入持久化回滚方向态 `rollback_pending`（任何可能产生同摘要歧义的破坏性恢复动作前必先原子落盘 `tx(rollback_pending)`），完整覆盖 `prepared`、`old_moved`、`new_activated`、`provenance_committed`、`rollback_pending` 五态及全部可达磁盘组合（含 `oldSha256 == newSha256` 强制同摘要重装在 POSIX Row 1a 删 `tmp` 后再崩、Windows Row 3b 迁回后再崩的精确方向与 `publishGenId` 还原），Go、`ensure-binary.sh` 与 `ensure-binary.ps1` 共用同一数据驱动真值表与跨平台行为测试（含 Windows 原生 PowerShell 运行时验证）；`purge.binary` 在任何删除前先持 `bin/agent-hud-publish.flock` 执行恢复，**只要恢复失败或 tx 仍未闭合（不论 PID 存活与否）即 fail-closed 禁删 `.old`/`.upd`/归属/tx**。
  - **三阶段解耦、Stage 2 锁内前置归属复验与写锁内代际防回写**：① Stage 1 设定严格 `120s` 总预算，持 `L2 (LOCK_SH) → update.flock (LOCK_EX)` 即刻写入 `150s` 在途租约（且多镜像切换前续租），解锁前写 `pendingAttempt`（进程活性经 `UpdateStateStore.IsPendingAttemptActive` 封装不破六边形边界）；② Stage 2 由 `BinaryManager.CommitStagedBinary` 按严格冻结顺序执行：`获取全部五锁 (L1a → L1b → L2 → update.flock → bin/agent-hud-publish.flock) → RecoverInterruptedPublishTx → VerifyAttempt → Lstat 非符号链接 + 常规文件 + 非源码仓/绝对路径 + .agent-hud-managed.json 活摘要归属复验 → <stableBin> --version → SemVer 防降级判定 → 同目录流式复制 .agent-hud.upd.* 重验 SHA-256 → ReplaceBinaryWithTx 发布事务提交（生成新 publishGenId）→ OnCommitted`；③ Stage 3 解锁后由 `PostApplyRunner` 核验稳定摘要后拉起新二进制 `--post-apply --expected-version <new> --expected-sha256 <sha> --json`（10s 有界），每项受管资产在 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud-publish.flock → 资产锁` 内复核稳定摘要与代际，阻断并发发布且已被更新版本取代时返 `superseded` 零回写。
- **[代理选择] `AGENT_HUD_DATA_DIR` 严格绝对路径（Fail-Closed 禁回退）、空 `DataDir` 零裸名回退与跨语言锁内归属防覆盖/防降级**：Go `paths.DataDir(env)`、`adapters/pi/binary.ts` 与 `scripts/ensure-binary.{sh,ps1}` 统一要求：只要 `AGENT_HUD_DATA_DIR` 非空（**绝不执行 `TrimSpace`/`.trim()`** 以保留合法尾随空格目录），立即校验其为平台合法绝对路径（POSIX `/` 开头；Windows 盘符根 `^[A-Za-z]:[\\/]` 或合法两段 UNC，拒相对路径与 `C:foo`），**非法时立即返回 `""` 严禁回退 `XDG_DATA_HOME`/`LOCALAPPDATA`/`HOME`**；`paths.StableBinaryPath(env)` 在 `DataDir == ""` 时返回 `""`（绝不回退裸名 `"agent-hud"`）；`InstallToStable` 与 `ensure-binary.{sh,ps1}` 均在**持 `bin/agent-hud-publish.flock` 后**先恢复 tx、若目标已存在则先验非符号链接常规文件与 `.agent-hud-managed.json` 活摘要匹配（任一失配即便设 `AGENT_HUD_FORCE=1` 亦立即 fail-closed 中止、零执行 `--version`、零写 `tx`、零覆盖第三方文件）、再执行 `--version` 比较（非 `AGENT_HUD_FORCE=1` 时默认保留严格更高 SemVer 受管稳定版）。
- **[代理选择] 共享 `PathConfigurator` 统一装配、全仓测试内存注册表守卫与 `ensure-binary.{sh,ps1}` 纯原语**：通过 `cli.NewDefaultRunnerWithOptions` / `paths.WithBinaryPathConfigurator` / `paths.WithUninstallPathConfigurator` 使 `BinaryManager`、`PathService`、`InitService`、`DoctorService`、`RepairService`、`UninstallCleaner` 与 `WizardModel` 共享同一 `PathConfigurator`；所有测试构造默认注入内存 `winEnvPathStore` 并配真实注册表访问即失败守卫；沿用 `Set*` 可选注入与既有 `WizardOptions.Env` 零破坏既有测试签名；`scripts/install.sh` 与新增 `scripts/install.ps1` 委托 `"$BIN_PATH" path install`。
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
  - **参数互斥与必填校验（退出码 `2`）**：`--post-apply` 与 `--check`/`--background`/`--force`/`--offline` 互斥，且 **`--post-apply` 必须同时传入合法 SemVer 的 `--expected-version` 与合法小写 64-hex 的 `--expected-sha256`**（缺失或格式非法一律返退出码 `2` 与单行 JSON 错误信封）；`--from-version`/`--expected-version`/`--expected-sha256` 脱离 `--post-apply` 单独传入非法；`--background` 与 `--force`/`--check` 互斥；非法 `--host`、未知 flag 或多余位置参数非法。
  - **统一冷却判定公式**（热路径 `RenderService` 与 `UpdateService` 规则 4 共用）：
    - 退避期（`failureCount > 0`）：冷却中 ⇔ `now < nextAllowedUnix`。
    - 正常期（`failureCount == 0`）：令 `anchor = max(lastCheckUnix, lastAttemptUnix)`；若 `anchor > 0` 且 `nextAllowedUnix > 0`，冷却中 ⇔ `now < min(nextAllowedUnix, anchor + interval)`；若 `anchor > 0` 且 `nextAllowedUnix == 0`，冷却中 ⇔ `now < anchor + interval`；若 `anchor == 0 && nextAllowedUnix > 0`，冷却中 ⇔ `now < nextAllowedUnix`；若 `anchor == 0 && nextAllowedUnix == 0`，立即到期。
  - **严格优先级决策表**：
    - **规则 0（最高优先，`--post-apply` 本地分流，零网络）**：直接跳过离线策略与 `update.flock`。依次执行 5 项本地受控保守联动，每项受管资产均在 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud-publish.flock → 资产锁` 内复核当前稳定槽位非符号链接且活 SHA-256 精确匹配必填 `--expected-sha256` 且稳定版未高于 `--expected-version`（若已被更新版本接管即零写盘返 `status="skipped", message="superseded"`；全部均被取代时顶层返 `ok=true, action="skipped", reason="superseded"` 退 `0`），正常完成返 `action="post_applied"` 退 `0`（单非致命项失败不改退出码 `0`；仅遇 `ErrUninstallInProgress` 返 `ok=false, action="failed", reason="uninstall_in_progress"` 退 `1`）。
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
  - `PublishLockWarning string` (`json:"publishLockWarning,omitempty"`, 经 `RedactText` 脱敏：仅在只读探测到不可验证 `LockUnknown` `bin/agent-hud.lock`、旧版死锁与未闭合 `.agent-hud-publish-tx.json` 并存或 `.agent-hud-gen-invalidated.json` 损坏等人工恢复边界时输出可操作诊断指引)
- **`port.BinaryInstallResult` 新增字段**：
  - `PathResult *PathConfigReport` (`json:"pathResult,omitempty"`)
- **`port.PathConfigReport`**：
  `{ok, operation ("status"|"install"|"uninstall"), action ("configured"|"missing"|"installed"|"up_to_date"|"already_in_path"|"removed"|"skipped"|"manual_required"|"partial_failure"|"failed"), reason?, error?, goos, shell, stablePath, symlinkPath?, symlinkAction?, rcAction?, rcFiles[], windowsPathAction?, windowsUserPath?, broadcastSent, reloadRequired, pathGuidance?, preservedPaths[], manualFollowups[]}`。
- **`port.FrozenRCEntry`、`port.FrozenWindowsPath` & `port.FrozenPathManifest`**：
  - `FrozenRCEntry`: `{path, shell, dirEntry, dedicatedFile, blockSha256, addedLeadingNewline}`
  - `FrozenWindowsPath`: `{entry, addedByAgentHUD}`
  - `FrozenPathManifest`: `{installGenId, binarySha256, binaryPublishGenId?, goos, symlinkPath?, symlinkTarget?, rcFiles[], windowsUserPath?}`
- **`port.UninstallJournalTargets` 新增向后兼容字段**（经 `redactUninstallJournal` 脱敏，兼容旧版无此字段的 v1 日志）：
  `BinaryFrozen bool` (`json:"binaryFrozen,omitempty"`，首次 `Plan`/`Apply` 完成 `SnapshotManagedBinaryAndPath()` 置 `true`，旧版 v1 日志为 `false`)、`FrozenBinarySHA256 string`、`FrozenBinaryPublishGenID string`、`FrozenBinaryFileIdentity *FrozenFileIdentity`（`{Captured bool, Dev uint64, Ino uint64, VolumeSerial uint32, FileIndexHigh uint32, FileIndexLow uint32, Size int64, ModTimeUnixNano int64}`，纵深防御旧版 `SIGTERM` 清理锁窗口，无法获取或失配时保守拒删）、`FrozenPath *FrozenPathManifest`、`UpdateStageDir string`。
- **`port.UninstallJournalStep` & `port.UninstallStepResult` 新增向后兼容字段**：
  - `UninstallJournalStep` 追加：`PreservedPaths []string`、`BinaryDeleteAttempted bool`、`BinaryRemoved bool`。
  - `UninstallStepResult` 追加：`PreservedPaths []string` (`json:"preservedPaths"`，空序列化 `[]`，经 `redactStringSlicePath` 脱敏，并跨 `--resume` 合并保留历史 `AffectedPaths`）。
- **`port.PurgeOptions` 新增字段**：
  - `IsResume bool`（由 `UninstallService` 传入 `req.Resume`；`true` 时对缺乏 `BinaryFrozen` 冻结证据的旧版 v1 日志强制禁止删除现存稳定二进制）
  - `BinaryDeleteAttempted bool`、`BinaryRemoved bool`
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
  - `RepairManagedSymlinkForUpdate(ctx context.Context, env map[string]string, expected ExpectedBinaryIdentity) (PathConfigReport, error)`（供 Stage 3 `--post-apply` 使用，持 `L1a → L1b → bin/agent-hud-publish.flock → PATH Shared Lock` 复核稳定摘要未漂移再修复）
  - `UninstallPath(ctx context.Context, env map[string]string) (PathConfigReport, error)`
  - `UninstallPathForUninstall(env map[string]string, opts PathUninstallOptions) (PathConfigReport, error)`（`PathUninstallOptions{DataLease DataExclusiveLease, FrozenPath *FrozenPathManifest, FrozenStableBinaryPath string}`，校验调用方已持 `L1a/L1b/agent-hud-publish.flock`，内部仅按偏序末位获取并释放 PATH Shared Lock，绝不重取任何上游锁）
  - `SnapshotManagedPath(env map[string]string) (*FrozenPathManifest, bool, error)`（只读读取 `.agent-hud-path-managed.json`；卸载首次 `Plan`/`Apply` 用于冻结，卸载 Phase B 持排他锁内用于只读核验实时 `installGenId`；`--resume` 预检绝不用它重冻结目标）
- `port.BinaryInstaller` 扩展：
  - `CheckUpdateEligibility(env map[string]string) (reason string, ok bool)`
  - `CommitStagedBinary(ctx context.Context, req BinaryCommitRequest) (BinaryCommitResult, error)`（`BinaryCommitRequest{AttemptID, StagedArchivePath, StagedPath, ExpectedSHA256, TargetVersion string, Env map[string]string, AcquireUpdateLock func() (unlock func(), acquired bool, err error), VerifyAttempt func() (bool, error), OnCommitted func() error}`；`BinaryCommitResult{Action, Reason, PreviousVersion, StablePath, CommittedSHA256 string, CleanupErr, StateSaveErr error}`；**严格冻结锁内顺序**：获取全部五锁 → `RecoverInterruptedPublishTx` → `VerifyAttempt`〔同时核验 `AttemptID` 与 `StagedPath`/`StagedArchivePath` 均属于本次冻结 `pendingAttempt`〕→ `Lstat 非符号链接 + 常规文件 + 非源码仓/绝对路径 + .agent-hud-managed.json 活摘要归属复验` → `<stableBin> --version` → SemVer 防降级判定 → 同目录流式复制重验 → `ReplaceBinaryWithTx` 发布事务提交 → 锁内于钉住 `<CacheDir>/update-stage/` 根目录且通过 `UpdateStageFileRegex` 基名校验后删除 `StagedArchivePath`（若非空）与 `StagedPath`〔删除失败不回滚已提交二进制，经 `CleanupErr` 记入非致命告警并交后续 `SweepOrphans` 延迟清理〕→ `OnCommitted`）
  - `CleanupStaleOldBinaries(env map[string]string) ([]string, error)`
- `port.ReleaseFetcher`：
  - `ResolveLatestTag(ctx context.Context) (string, error)`
  - `FetchChecksums(ctx context.Context, tag string) (map[string]string, error)`
  - `DownloadArchive(ctx context.Context, req ArchiveDownloadRequest) (downloadSource string, sha256Hex string, err error)`（`ArchiveDownloadRequest{Tag, Version, GOOS, GOARCH, AssetName, ExpectedSHA256 string, Mirrors []string, MirrorFirst bool, DstPath string, OnMirrorAttempt func()}`，`OnMirrorAttempt` 用于多源切换前续租在途租约）
- `port.ArchiveVerifier`：
  - `ExtractAndVerify(ctx context.Context, req ArchiveVerifyRequest) (stagedBinPath string, err error)`（`ArchiveVerifyRequest{ArchivePath, GOOS, ExpectedBinSHA256, ExpectedVersion, StageDir string}`）
- `port.PostApplyRunner`：
  - `RunPostApply(ctx context.Context, req PostApplyRunRequest) ([]PostApplyAction, error)`（`PostApplyRunRequest{BinaryPath, FromVersion, ExpectedVersion, ExpectedSHA256 string, Env map[string]string}`）
- `port.UpdateStateStore`：`TryLock() (unlock func(), acquired bool, err error)`（Stage 1 规则 3 0ms 非阻塞探测）、`AcquireLockWithWait(ctx context.Context, maxWait time.Duration) (unlock func(), acquired bool, err error)`（Stage 2 锁切换窗口与收尾清理专用：先 0ms 非阻塞取 `L2 SH` 遇 `ErrUninstallInProgress` 立即失败，再对 `update.flock` 做 `5ms` 步进上限 `maxWait` 有界短轮询，因 `update.flock` 严格位于所有 Tier 1 锁下方而绝对无死锁）、`LoadState() (UpdateState, bool)`、`SaveState(state UpdateState) error`、`IsPendingAttemptActive(att *PendingUpdateAttempt, nowUnix int64) bool`、`StageDir() string`。
- `port.BackgroundUpdateTrigger`：`TriggerUpdate(req BackgroundUpdateRequest) error`（`BackgroundUpdateRequest{ConfigPath string, IsCLIExplicitConfig bool, CWD string, NoWorkspace bool, HostID string}`，与既有 `BackgroundSyncTrigger` 共用启动期 `TrustedExecutableIdentity` 并在启动前实时复验 `Lstat + SameFile + SHA-256`；`buildRenderPipeline` 默认以 `os.Executable()` 采集且当未显式注入测试替身并命中 `.test`/`.test.exe` 测试二进制时传 `""` 静默禁用，杜绝 `go test` 脱离拉起测试子进程）。
- `port.ManagedAssetReconciler`（由 `JSONSettingsStore` 实现，在 `L1a → L1b → bin/agent-hud-publish.flock → 资产锁` 内复核稳定摘要与代际后执行内层已持锁更新）：
  - `EnsureManagedPiPackageForUpdate(expected ExpectedBinaryIdentity) (PostApplyAction, error)`（仅在 `<DataDir>/pi-package` 或 `<DataDir>/pi-package.prev` 已存在时刷新，未安装 Pi 时零写盘返 `Status: "skipped", Message: "not_installed"`）
  - `EnsureManagedSkillForUpdate(host string, expected ExpectedBinaryIdentity) (PostApplyAction, error)`（宿主配置不存在、未接线 `ErrForeignStatusLine` 或受管 `SKILL.md` 不存在/`opt_out`/`foreign` 时零写盘返 `Status: "skipped"` 且 `err == nil`）
- `port.PathUseCase` 与 `port.UpdateUseCase` 入站端口分别服务 `agent-hud path` 与 `agent-hud update`。

## 参与者与适用行为

| 参与者 | 入口 | 核心行为 | 失败/保护路径 |
|---|---|---|---|
| 终端用户（Linux/macOS/Windows） | `scripts/install.sh`、`scripts/install.ps1`、`agent-hud init --apply`、`agent-hud setup`、`agent-hud config --wizard`、`agent-hud path`、`agent-hud update` | 安装二进制（锁内不降级更高受管版）、自动接入 `PATH` 直启、手动检查/执行更新、按需 `--no-modify-path` 跳过或卸载撤销 | 第三方/编辑器并发冲突保守跳过给指引；元数据写失败补偿回滚；源码仓/非受管/缺失二进制拒写；卸载按冻结代际与双检查点可逆清理 |
| 热路径宿主进程（Claude/Agy `render`、Pi `daemon`、Codex `mcp`） | `RenderService` Step 10（`mcp` 经 220ms Winning Gate 延迟提交） | 无锁读 `<CacheDir>/sync-state/update.json`，经长驻内存 60s 防抖与统一冷却公式到期时，由**启动期绑定且发前复验身份+摘要的当前可信运行二进制**（同步与更新触发器统一）非阻塞脱离拉起后台短进程；`notify` 模式无高优告警时挂载低优 `Notice` | 零同步网络、`render`/`hook` 恒返 `0`；映像漂移/空路径即跳过；配置异常或 IPC 非默认 `ConfigPath` 禁触发；Stage 1 即刻写 150s 续租在途租约防风暴 |
| 后台脱离更新短进程 | `<verifiedCurrentExe> update --background --host <h>` → `PostApplyRunner`（核验摘要后拉起新二进制 `--post-apply --expected-version ... --expected-sha256 ... --json`） | 单飞锁内检查/下载/四重安全校验/两层无环锁 + 完整状态机发布事务（Windows rename-aside）→ 新二进制写锁内代际核验后保守联动 | 遇 `uninstall` 排他锁立即退出（仅 `L1a`〔或人工 `L1a/L1b`〕占用且清理锁可用并经重读核验 `AttemptID` 匹配时立即清暂存；`L2 EX` 占用、清理锁忙或 `AttemptID` 已被新事务替换时零无锁触碰并转入 `LockDead` + `SweepOrphans` 延迟清理）；任意崩溃点均可自愈 `.old` 与归属；旧版 Stage 3 见更新版返 `superseded` 零回写 |
| 卸载引擎 | `agent-hud uninstall --plan/--apply` | 首次冻结 `FrozenBinarySHA256` + 完整 `FrozenPathManifest` + `UpdateStageDir`；Phase B 先执行发布事务恢复，双检查点持久化删除意图与 `BinaryRemoved`，经 `UninstallPathForUninstall` 零锁自冲突清理并公开 `PreservedPaths` | 未闭合/不可恢复发布事务不论 PID 死活一律 fail-closed 禁删；`--resume` 检出重装新版本（含同版同摘要重装）返 `target_reinstalled` 保新资产；旧版 v1 日志不推断未冻结 PATH 删除 |

## 方案设计

### 1. 跨平台 `PATH` 接入、并发保护与故障补偿（`PathManager`）

- **跨 `DataDir` 共享资源互斥（纳入全局偏序最末位，独立于 `TMPDIR`）**：
  - 锁顺序位置：`Tier 1 (L1a → L1b → L2 → L3) → Tier 2 (update.flock → bin/agent-hud-publish.flock → PATH Shared Resource Lock)`。
  - 统一锁路径（不随 `TMPDIR`/`XDG_*`/`AGENT_HUD_DATA_DIR` 变化）：
    - POSIX：`filepath.Join(HomeDir(env), ".local", "state", "agent-hud", "path-home.lock")`（`0700`/`0600`）
    - Windows：`filepath.Join(localAppDataOrProfile(env), "agent-hud", "path-user.lock")`（固定锚定到拥有 `HKCU\Environment\Path` 的 Windows 用户配置目录）
  - 独立 `InstallPath`/`RepairManagedSymlinkIfOwned`/`UninstallPath` 持 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud-publish.flock → PATH Shared Lock`；卸载内 `UninstallPathForUninstall`（调用方已持 `L1a EX`, `L1b EX`, `bin/agent-hud-publish.flock`）仅在末位获取并释放 `PATH Shared Lock`，彻底无环且串行跨 `DataDir` 并发。
- **POSIX（Linux / macOS）**：
  - 受管软链位于 `${HOME}/.local/bin/agent-hud`（校验 `HOME` 与 `DataDir` 为有效绝对路径且非源码仓、非同目录）。
  - **新建与断链修复软链（零覆盖式 `Rename` + 严格互斥判定 + 紧贴删除复验）**：
    - **前置守卫**：首先校验 `stablePath` 为已存在的常规可执行文件（`stableExists == true`）；若稳定二进制自身缺失，直接 fail-closed 返回 `action="failed", reason="stable_binary_missing"`，**绝不触碰或删除任何软链**。
    - **新建**：`linkPath` 不存在时直接调用 `os.Symlink(stablePath, linkPath)`（借内核 `EEXIST` 原子拒覆盖并发第三方文件；遇 `os.ErrExist` 转下述互斥判定）。
    - **已存在条目严格互斥判定**（仅检查 `os.Lstat(linkPath)`，四态两两互斥）：
      1. 非常规软链（常规文件/目录等）→ `skipped_foreign`（零删除零覆盖）；
      2. 软链且 `os.Stat(linkPath)` 解析成功，同时指向当前有效 `stablePath`（`os.SameFile` 或 `Readlink == stablePath`）→ `up_to_date`（零写盘）；
      3. 悬空/断链软链（`os.Stat(linkPath)` 返 `os.ErrNotExist`，此时 `stableExists == true`）且**同时具备全部明确受管归属证据**：有效 `.agent-hud-path-managed.json` 存在、登记的 `symlinkPath` 匹配 `linkPath`、且 `os.Readlink(linkPath)` 原始返回值**精确等于**登记的 `symlinkTarget`（**严禁仅凭词法等价如 `missing/../agent-hud` 授权删除，缺受管元数据或目标失配一律返 `skipped_foreign`**）→ 在 `OpenPinnedRoot(linkDir)` 内**紧邻 `root.Remove(linkBase)` 之前**再次复验 `root.Lstat(linkBase)` 为软链 + `os.SameFile` 一致 + `os.Readlink` 未变化（失配即返 `skipped_foreign` 且零删除），复验通过后立即 `root.Remove(linkBase)` + `os.Symlink(stablePath, linkPath)`（若此时 `EEXIST` 则返 `skipped_foreign` 绝不覆写常规文件；非协作同 UID 进程在最终核验与 `unlinkat(2)` 之间的微秒级 OS 边界见「非目标 → 本地与 OS 原语威胁边界声明」）；
      4. 其余软链（指向第三方有效文件或无受管证据的第三方悬空断链）→ `skipped_foreign`（零删除零覆盖）。
  - **Shell 启动文件精确优先级**：
    - `zsh` → `${ZDOTDIR:-$HOME}/.zshrc`
    - `bash`（`darwin`）：按 Bash 登录 shell 优先序选**首个已存在**文件：`~/.bash_profile` → `~/.bash_login` → `~/.profile`；三者均不存在时方新建 `~/.bash_profile`。
    - `bash`（`linux`）：`~/.bashrc`。
    - `fish` → `${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/agent-hud.fish`（`dedicatedFile: true`）。
    - 其余 POSIX shell → `~/.profile`。
  - **专用 rc 安全提交原语（`writeRCFileIfUnchanged`）与内容漂移保护**：
    - 拒绝含换行/NUL/控制符的目录路径；拒绝符号链接 rc 文件（`os.Lstat` → `skipped_symlink`）；拒绝 UTF-8 BOM 或二进制文件。
    - 精确逐行匹配独立行 `# >>> agent-hud >>>` 与 `# <<< agent-hud <<<`（保持 CRLF/LF，无末尾换行补前置换行并记 `addedLeadingNewline: true`）：多组/嵌套/单边缺失一律 fail-closed 返 `skipped_corrupt_marker`。
    - **提交点前重验与权限零放宽**：目标不存在时直接用 `root.OpenFile(baseName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)` 原子新建（严守 `SECURITY.md` 新建文件 `0600`）；目标已存在时记录原文件权限 `origPerm := origInfo.Mode().Perm()`（若为 0 回退 `0o600`），先将新内容写入同目录 `0o600` 临时文件并 `Chmod(origPerm)` 严格保留既有权限（绝不放宽 `0600` 为 `0644`），完成 `Write + Sync + Close` 后**紧邻 `root.Rename(tmp, baseName)` 之前**再次经 `root.Lstat(baseName)` 核验非符号链接 + `os.SameFile` + 实时读回 SHA-256 == `expectedSHA256`，失配即删临时文件并返 `skipped_concurrent_modification`（零静默覆盖编辑器保存）。
    - 块内精确模板与 `blockSha256` 保护：卸载时若用户改动了块内部（SHA 失配），保守保留返 `skipped_foreign` + `manualFollowups`；匹配时剥离块（`dedicatedFile == true` 且剩余全空白时删文件）。跨 Shell 多次执行按规范路径合并去重 `rcFiles[]`。
- **Windows**：
  - 拒绝含分号 `;` 或控制字符的 `<DataDir>\bin` 路径；经 `winEnvPathStore` 接口封装 `golang.org/x/sys/windows/registry`（所有测试共享内存替身且含真实注册表访问失败守卫）。
  - 类型感知比较（仅对 `REG_EXPAND_SZ` 展开环境变量，`REG_SZ` 按字面量忽略大小写与末尾 `\` 比较；严格保留原值类型与全部无关条目；写后回读验证）。
  - **幂等归属继承与代际轮换**：
    - `addedByAgentHUD` 真值表：不在注册表且追加成功 → `true`；已在注册表且原归属记录拥有同一规范条目且 `addedByAgentHUD == true` → 保持 `true`；已在注册表且无原归属记录 → `false`；原记录指向不同条目 → 保守报漂移。
    - `installGenId` 轮换规则：新建元数据、当前稳定二进制活 SHA-256 与原 `.agent-hud-path-managed.json` 中 `binarySha256` 不同、或实时 `.agent-hud-managed.json` 的非空 `publishGenId` 与 `binaryPublishGenId` 不同时，**必须生成新随机 16-hex `installGenId`** 并更新 `binarySha256`/`binaryPublishGenId`；仅当元数据已存在且二进制摘要与 `publishGenId` 均未变时的幂等重跑保留原 `installGenId`。
  - `SendMessageTimeoutW(HWND_BROADCAST, WM_SETTINGCHANGE, 0, "Environment", SMTO_ABORTIFHUNG, 1000ms)` 严格在释放 `PATH Shared Lock` 与 `bin/agent-hud-publish.flock` **之后**执行，并加独立 `2s` 外层总墙钟超时（超时仅置 `broadcastSent = false`）。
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
- **跨三端严格 OS 内核发布互斥锁（`<DataDir>/bin/agent-hud-publish.flock`，永久不 unlink）与混合版本双向兼容锁协议**：
  - 全部现代发布者、清扫与卸载统一以永久 OS 内核排他锁 `<DataDir>/bin/agent-hud-publish.flock`（`0600`，永久不 unlink、进程崩溃/`SIGKILL` 由内核自动释放、`SweepOrphans` 永久豁免 `*.flock`）作为现代进程间零陈旧锁回收竞态的主互斥锁，并在其内部**独占获取并实际持有兼容旧版的 `bin/agent-hud.lock`** 形成与运行中旧版 v2.0.2 发布者的双向互斥：
    ```text
    L1a → L1b → [L2 → L3 → update.flock]
      → bin/agent-hud-publish.flock EX（永久内核锁，永不 unlink）
        → bin/agent-hud.lock（先写满完整令牌再硬链原子发布，令牌 `pid=<PID>-modern-<ts>-<seq>\n`，按令牌与 SameFile 先于 publish.flock 释放）
          → 事务恢复 / 身份核验 / 发布或卸载删除 / [PATH Shared Lock | Asset Locks]
    ```
  - **三端 OS 内核锁精确实现原语**（严格区分生命周期共享锁 SH 与发布排他锁 EX）：
    - **Go（`paths.AcquirePublishLock(binDir, waitBudget)`）**：`L1a`/`L1b` 使用既有 `TryAcquireSharedLock`（Unix `flock(LOCK_SH|LOCK_NB)` / Windows `LockFileEx` 仅 `LOCKFILE_FAIL_IMMEDIATELY` (`0x1`) offset `0` len `1`）；`bin/agent-hud-publish.flock` 以 `5ms` 步进有界轮询 `TryAcquireFileLock`（Unix `flock(LOCK_EX|LOCK_NB)` / Windows `LockFileEx(LOCKFILE_EXCLUSIVE_LOCK|LOCKFILE_FAIL_IMMEDIATELY)` (`0x3`) offset `0` len `1`；发布 `2s`、清扫 `50ms`、`purge.binary` `0ms`）；
    - **POSIX `scripts/ensure-binary.sh`**：在发布临界区严格按全局偏序经 OS 内核 `flock(2)` 依次持有 `L1a (<DataDir>/lifecycle-data.flock SH) → L1b (<DataDir>/bin/lifecycle-binary.flock SH) → bin/agent-hud-publish.flock EX`（优先 `flock` CLI〔Linux/BusyBox〕→ `perl` `Fcntl :flock`〔全系 macOS 内置〕→ `python3` `fcntl.flock`；三者均缺失时 fail-closed 中止，绝不降级回竞态 unlink 锁），随后在 `publish.flock` 内独占持有兼容 `bin/agent-hud.lock`；
    - **Windows `scripts/ensure-binary.ps1`**：全部三个永久锁文件均以 `[System.IO.FileMode]::OpenOrCreate`、`[System.IO.FileAccess]::ReadWrite`、`[System.IO.FileShare]::ReadWrite` 打开并在字节范围 offset `0`、length `1` 上经 Win32 `kernel32.dll` `LockFileEx` 与 Go `flock_windows.go` 逐位对齐——`L1a`/`L1b` **SH 锁**调用 `LockFileEx` 仅传 `LOCKFILE_FAIL_IMMEDIATELY`（`0x1`，**不设 `LOCKFILE_EXCLUSIVE_LOCK`**，保证 Go SH 与 PS1 SH 并发共存且与 EX 严格互斥），`bin/agent-hud-publish.flock` **EX 锁**调用排他 `LockFileEx`（`LOCKFILE_EXCLUSIVE_LOCK | LOCKFILE_FAIL_IMMEDIATELY`，`0x3`，或同句柄 `$fs.Lock(0, 1)`，与 Go `LockFileEx(EXCLUSIVE)` 共享同一内核字节范围锁表，有界轮询、进程终止内核自动释放），随后在 `publish.flock` 内独占持有兼容 `bin/agent-hud.lock`。
  - **旧版 v2.0.2 `bin/agent-hud.lock` 双向互斥、精确 `link(2)` 完整令牌发布、严格令牌解析、死锁所有权复验与零覆写独立代际失效协议**（全部逻辑严格位于 `bin/agent-hud-publish.flock EX` 内部，Go 与 `ensure-binary.{sh,ps1}` 严格一致）：
    1. **精确目标语义硬链原子无覆盖发布（在文件系统支持硬链且当前实现具备可用的精确目标硬链发布原语时，消除现代协议自身产生 0 字节/半截锁的窗口）**：现代进程获取 `bin/agent-hud-publish.flock EX` 后，先在同目录创建私有临时文件 `.agent-hud.lock.tmp.<pid>.<8hex>`（`0600`，`LockTempNameRegex` = `^\.agent-hud\.lock\.tmp\.[0-9]+\.[0-9a-f]{8}$`），写入完整令牌 `pid=<PID>-modern-<ts>-<seq>\n`（严格匹配 `^pid=([1-9][0-9]*)-modern-([0-9]+)-([0-9a-zA-Z]+)\r?\n$`：Go 用纳秒+原子序号，`sh` 用 `$$`+秒级时间戳+十六进制随机/计数，`ps1` 用 `$PID`+毫秒级时间戳+十六进制随机）并 `Sync + Close`；随后通过**具备精确目标路径语义的原子不覆盖硬链系统调用**发布至 `bin/agent-hud.lock`：
       - **Go**：`os.Link(tmpLock, lockPath)`（POSIX `link(2)` / Windows NTFS `CreateHardLinkW`）；
       - **POSIX `ensure-binary.sh`**：**严禁将普通双操作数 `ln "$tmp" "$LOCK_FILE"` 的成功直接视为取得锁**（避免目标为目录或指向目录的符号链接时在目录内建链绕过锁边界）！优先通过 `perl` `CORE::link` 或 `python3` `os.link` 直接调用 `link(2)` 系统调用（目标为目录或符号链接均确定返回 `EEXIST`）；若宿主仅具 `flock` CLI 而无 `perl`/`python3`，仅在探测确认支持 `-T`（`--no-target-directory`）时使用 `ln -T "$tmp" "$LOCK_FILE"`；
       - **Windows `ensure-binary.ps1`**：Win32 `kernel32.dll` `CreateHardLinkW`；
       - **发布后强校验（三端强制）**：硬链返回成功后、移除临时文件前，必经 `Lstat` 核验 `bin/agent-hud.lock` 为**非符号链接常规文件**且其 OS 文件身份（`SameFile` / `dev:ino` / `VolumeSerial+FileIndex`）与临时文件严格一致（失配则 fail-closed 绝不进入临界区）；无论成败均立即移除临时文件（`SIGKILL` 遗留的死 PID `.agent-hud.lock.tmp.*` 由 `SweepOrphans` 与 `purge.binary` 在 `AcquirePublishLock` 内按 `LockDead` 安全清扫）。若因文件系统不支持硬链（`ENOTSUP`/`ENOSYS`/`EPERM`/`EXDEV`/`ERROR_NOT_SUPPORTED` 等，绝不在 `EEXIST`/`ERROR_ALREADY_EXISTS` 时）或宿主缺少可用精确硬链原语（无 `perl`/`python3`/`ln -T`）而回退，则在确认 `[ ! -e "$LOCK_FILE" ] && [ ! -L "$LOCK_FILE" ]` 后采用 `O_CREATE|O_EXCL` / `set -C` / `CreateNew` 单次写满（该回退路径仍保留创建与写入分离的微秒级崩溃边界，由下文 `LockUnknown` 保守处理）。退出临界区前按令牌与 `SameFile` 校验释放 `bin/agent-hud.lock`，再释放 `bin/agent-hud-publish.flock EX`（正常退出后目录中不残留 `bin/agent-hud.lock` 或 `.agent-hud.lock.tmp.*`）。
    2. **发布兼容锁专属严格完整令牌解析器（杜绝截断/半写令牌被误判为 `LockDead`）**：读取 `bin/agent-hud.lock` 原始字节前先经 `Lstat` 拒绝对符号链接或目录判活（一律归 `LockUnknown`），并**仅接受以下三种带完整换行结束符的精确格式**（不复用宽松的 `parseLockPID`）：
       - 现代格式：`^pid=([1-9][0-9]*)-modern-([0-9]+)-([0-9a-zA-Z]+)\r?\n$`（`isModern = true`）；
       - 旧版 Shell/PowerShell 格式（`ensure-binary.sh:345` / `ensure-binary.ps1:89`）：`^pid=([1-9][0-9]*)\r?\n$`（`isModern = false`）；
       - 旧版 Go 格式（`paths.go:213`）：`^([1-9][0-9]*)-([0-9]+)-([0-9]+)\r?\n$`（`isModern = false`）；
       - 凡不满足上述精确完整格式（包括 0 字节空锁、缺换行符、截断如 `pid=12345-modern-` / `pid=12345-modern-1700000000` / `pid=12345-invalid`、多余行或不可解析字节），即便前缀 PID 已死亡亦**一律先分类为 `LockUnknown`（零探测 PID、绝不删除）**。
    3. **遇到已存在 `bin/agent-hud.lock` 的分类处理、零覆写独立代际失效与所有权复验**（首次观察时即冻结保存原始字节令牌 `expectedToken` 与文件身份 `expectedInfo`）：
       - `LockAlive` → 立即释放 `bin/agent-hud-publish.flock EX` 后按 `waitBudget` 重试；超时 fail-closed 返回 `ErrPublishLockBusy`（`reason="publish_lock_busy"`）；
       - `LockUnknown`（空锁、截断/损坏令牌、符号链接、目录或 PID 活性不可验证）→ **绝不按锁龄强拆**；立即释放 `bin/agent-hud-publish.flock EX` 后在 `waitBudget` 内重试（避免误伤健康旧版脚本微秒级写入瞬间），超时仍为 `LockUnknown` 时 fail-closed 返回可区分的 **`ErrPublishLockUnverifiable`（`reason="publish_lock_unverifiable"`）**，明确归入人工核验恢复边界并由 `agent-hud doctor` 输出可操作指引；
       - `LockDead` 且 `isModern == true`（现代事务发布者崩溃残留）→ 紧贴删除点执行所有权复验（Go 复用既有 `removeLockIfUnchanged(lockPath, expectedToken, expectedInfo)` 核验 `Lstat` 非符号链接常规文件 + `SameFile` + 逐字节令牌匹配；`ensure-binary.sh` 核验非符号链接 + `dev:ino` + 逐字节令牌；`ensure-binary.ps1` 核验非 ReparsePoint + `GetFileInformationByHandle` `VolumeSerial`/`FileIndex` + 逐字节令牌）——任一失配（表明锁已被替换）立即**禁止删除**并释放 `publish.flock EX` 按 `waitBudget` 重试；确认未变并删除后重试硬链完整令牌发布（后续由 `RecoverInterruptedPublishTx` 依据 `.agent-hud-publish-tx.json` 确定性恢复）；
       - `LockDead` 且 `isModern == false`（**旧版非事务发布者崩溃残留**，可能在 `mv "$src" "$TARGET_BIN"` 后、`mv "$TMP_META" "$META_FILE"` 前被 `SIGKILL` 留下陈旧 `G1` 元数据，甚至可能覆盖在尚未闭合的现代事务之上）：
         - **步骤 (a) 只读收集代际并持久化写入独立失效记录 `.agent-hud-gen-invalidated.json`（绝不在未持兼容锁前覆写共享 `.agent-hud-managed.json`，彻底消除覆盖并发旧版新归属 `(H2, "")` 的竞态）**：
           - 只读检查 `.agent-hud-managed.json`（及若存在的 `.agent-hud-publish-tx.json`），收集所有非空合法 16-hex `publishGenId`（读取遇权限/I/O 错误立即释放 `publish.flock EX` 报错中止、绝不删锁；缺失、空代际、符号链接或损坏 JSON 均不覆写原文件）；
           - 写入前先复验 `bin/agent-hud.lock` 仍匹配 `(expectedInfo, expectedToken)`（若已被并发旧版替换则立即放弃写入、释放 `publish.flock EX` 并重试）；
           - 仅当收集到非空 `publishGenId` 时，在 `bin/agent-hud-publish.flock EX` 串行保护下合并去重并**在写盘前校验最终序列化 JSON 字节数严格 `<= 65536`（64 KiB，与读取上限完全对称；严禁静默截断或淘汰已有失效代际；超限时保留原有效记录与旧死锁不变并立即释放 `publish.flock EX` fail-closed 返回 `ErrUnrecoverablePublishTx` 附可诊断容量超限提示；重复代际去重不增长字节数）**，随后原子写入仅现代进程读写的独立记录 `<DataDir>/bin/.agent-hud-gen-invalidated.json`（`0600`，`{"schemaVersion":1,"invalidatedPublishGenIds":[...]}`；旧版进程永不读写该文件，现代进程间由永久内核锁严格串行，故**零并发覆写竞争**；写失败立即释放 `publish.flock EX` 报错中止、**绝不删除 `bin/agent-hud.lock`**；若该文件已损坏或为符号链接亦立即 fail-closed 返 `ErrUnrecoverablePublishTx`）；
         - **步骤 (b) 旧版不确定性优先于现代遗留事务**：检查 `Lstat(.agent-hud-publish-tx.json)`——**若 `.agent-hud-publish-tx.json` 存在（或非 `ENOENT` 错误），严禁删除 `bin/agent-hud.lock` 亦严禁进入普通事务恢复，立即释放 `publish.flock EX` 并 fail-closed 返回 `ErrUnrecoverablePublishTx`（人工恢复边界）**，从根源阻断任何遗留事务将已失效的 `publishGenId` 重新授予 `G1`（即便在步骤 (a) 后立即崩溃或由外部清除了旧死锁，`.agent-hud-gen-invalidated.json` 也已持久记录 `G1` 且 `RecoverInterruptedPublishTx` 亦设双重校验）；
         - **步骤 (c) 紧贴删除点复验所有权再删死锁**：仅当 `.agent-hud-publish-tx.json` 确认为 `os.ErrNotExist` 时，紧贴删除点执行与上条完全相同的**所有权复验（`Lstat` 非符号链接常规文件 + `SameFile`/文件身份 + 逐字节 `expectedToken` 比对）**——若期间已被运行中旧版发布者替换为活锁则**禁止删除**，立即释放 `publish.flock EX` 按 `waitBudget` 重试（超时返 `ErrPublishLockBusy`）；仅确认未变并删除后方重试硬链完整令牌发布！由此将旧版发布崩溃导致的代际不确定状态**跨进程持久化**，即使由 `SweepOrphans`/`doctor --fix` 先行回收了旧死锁，后续 `uninstall --resume` 亦必检出 `G1 ∈ .agent-hud-gen-invalidated.json` 而保守拒删，且并发旧版合法发布的新归属 `(H2, "")` 全程毫发无损。
- **持久化发布事务（`.agent-hud-publish-tx.json`）、严格文件名/摘要校验与 5 态 14 行封闭可重入恢复真值表**：
  - `.agent-hud-managed.json`（保持 `schemaVersion: 1` 向后兼容）新增选填字段 `publishGenId`（`json:"publishGenId,omitempty"`，严格小写 **16-hex** `^[0-9a-f]{16}$`，8 字节加密随机数）：每次**实际发布/重新发布**（Go `ReplaceBinaryWithTx` 与 `ensure-binary.{sh,ps1}`，含同摘要强制重装）均生成新随机 16-hex `publishGenId`；未实际替换的幂等 `up_to_date` 保留原 `publishGenId`。
  - `.agent-hud-publish-tx.json`（`0600`）冻结字段：`{schemaVersion:1, txId, pid, state ("prepared"|"old_moved"|"new_activated"|"provenance_committed"|"rollback_pending"), targetName, oldName, tmpName, oldSha256, newSha256, oldPublishGenId?, newPublishGenId, newVersion, createdAtUnix}`。
  - **强前置字段与文件安全校验（任一失配立即返 `ErrUnrecoverablePublishTx`、零删除任何文件）**：
    - `schemaVersion == 1`，`txId` 与 `newPublishGenId` 严格匹配 `^[0-9a-f]{16}$`（与生成长度完全一致，`installGenId` 亦严格为 `^[0-9a-f]{16}$`），`oldPublishGenId` 为空或严格匹配 `^[0-9a-f]{16}$`；
    - `targetName` **精确匹配平台二进制名**（POSIX 为 `agent-hud`，Windows 为 `agent-hud.exe`）；
    - `tmpName` **精确匹配专属暂存正则** `^\.agent-hud\.upd\.[0-9]+\.[0-9]+\.[0-9a-f]{4}(\.exe)?$`（Windows 必带 `.exe`，POSIX 禁带 `.exe`；Go 与 `ensure-binary.{sh,ps1}` 统一采用该格式）；
    - `oldName` 在 POSIX 或首次安装（`oldSha256 == ""`）时必须为空 `""`；在 Windows 升级（`oldSha256 != ""`）时**精确匹配专属旧版正则** `^\.agent-hud\.old\.[0-9]+\.[0-9]+\.[0-9a-f]{4}\.exe$`；
    - `targetName`、`tmpName` 与（非空时）`oldName` 必须**两两互异**；`newSha256` 为合法 64-hex 小写，`oldSha256` 为空或合法 64-hex 小写；`state == "old_moved"` 要求 `oldName != ""` 且 `oldSha256 != ""`；
    - 在 `OpenPinnedRoot(binDir)` 内逐一对存在文件执行 `root.Lstat` 拒绝对符号链接/目录操作；**删除 `tmpName` 前强制验证其为常规文件且活 SHA-256 == `newSha256`**（不匹配即 fail-closed 返 `ErrUnrecoverablePublishTx`，绝不误删其他文件）；
    - **统一前置 `.agent-hud-gen-invalidated.json` 完整性校验（无遗留事务时亦必须执行）**：`RecoverInterruptedPublishTx` 在**判断 `.agent-hud-publish-tx.json` 是否存在而提前返回之前**，必先在 `OpenPinnedRoot(binDir)` 内验证 `.agent-hud-gen-invalidated.json`（不存在即合法空集；若存在则必为非符号链接常规文件 `<= 64 KiB`、合法 JSON、`schemaVersion == 1` 且全部 `invalidatedPublishGenIds` 匹配 `^[0-9a-f]{16}$`）——任何损坏、符号链接、目录、非法 Schema/代际或读失败均立即返 `ErrUnrecoverablePublishTx`（零发布、零 Binary 域清扫、零改写/删除任何文件）；由此统一覆盖 `InstallToStable`、`CommitStagedBinary`、`SweepOrphans`、`CleanupStaleOldBinaries`、`purge.binary` 与 `ensure-binary.{sh,ps1}` 全部入口；
    - **前置 `.agent-hud-managed.json` 与 `.agent-hud-gen-invalidated.json` 代际一致性不变量（防旧版介入或死锁失效后被遗留事务重新授予 `G1`）**：在执行 14 行真值表任何动作前，基于上述已验 `.agent-hud-gen-invalidated.json`（若 `tx.oldPublishGenId` 或 `tx.newPublishGenId` 已在 `invalidatedPublishGenIds` 中，立即返 `ErrUnrecoverablePublishTx` 严禁信任或重授已失效代际）与经 `root.Lstat` 读取的磁盘 `.agent-hud-managed.json`（若为符号链接/目录/损坏 JSON/I/O 错直接返 `ErrUnrecoverablePublishTx`）：
      - 首次安装回滚行（`R0a`、`1b`，`oldSha256 == ""`）：要求 `.agent-hud-managed.json` 必须不存在（否则表明外部已安装 → `ErrUnrecoverablePublishTx`）；
      - 升级回滚行（`R0b`、`R0c`、`1a`、`1c`、`1e`、`2a`、`2c`、`3b`，`oldSha256 != ""`）：要求 `.agent-hud-managed.json` 必须存在且严格匹配 `(tx.oldSha256, tx.oldPublishGenId)`；**若 `tx.oldPublishGenId != ""` 而磁盘 `publishGenId == ""` 或失配（如旧版介入发布或旧死锁失效清空后留下的状态），立即返 `ErrUnrecoverablePublishTx`，严禁重写 `tx.oldPublishGenId`！**
      - 前滚行（`1d`、`2b`、`3a`）：`oldSha256 == ""` 时要求 `.agent-hud-managed.json` 不存在或已匹配 `(tx.newSha256, tx.newPublishGenId)`；`oldSha256 != ""` 时要求其存在且匹配 `(tx.oldSha256, tx.oldPublishGenId)` 或 `(tx.newSha256, tx.newPublishGenId)`；否则（含 `tx.oldPublishGenId != ""` 而磁盘 `publishGenId == ""`）立即返 `ErrUnrecoverablePublishTx`；
      - 已提交归属行（`4a`，`provenance_committed`）：要求 `.agent-hud-managed.json` 必须存在且严格匹配 `(tx.newSha256, tx.newPublishGenId)`；否则（含缺失或 `publishGenId == ""`）立即返 `ErrUnrecoverablePublishTx`，严禁重新写回 `tx.newPublishGenId`！
  - **文件系统变更与事务状态持久化的精确先后顺序**（严格在已同时持有 `bin/agent-hud-publish.flock EX` 与本进程活跃现代 `bin/agent-hud.lock` 且已完成 `RecoverInterruptedPublishTx` 之后执行，Go `ReplaceBinaryWithTx` / `ensure-binary.sh` / `ensure-binary.ps1` 严格一致）：
    0. **发布前置校验与归属状态规范化（覆盖升级与首次安装双分支，确保进入 `prepared` 时严格满足全部恢复前置不变量）**：先复用上述规则验证 `.agent-hud-gen-invalidated.json`（损坏/符号链接/不可读即返 `ErrUnrecoverablePublishTx` 中止）；随后按目标是否存在分流：
       - **升级路径（`oldSha256 != ""`）**：重新核验磁盘 `.agent-hud-managed.json` 与活目标摘要匹配后检查 `oldPublishGenId`——**若 `oldPublishGenId != ""` 且 `oldPublishGenId ∈ invalidatedPublishGenIds`（如 C8a 回收旧死锁后磁盘归属仍带旧 `G1`），在已持有现代兼容锁（与全部现代及旧版发布者严格互斥）的前提下先原子规范化 `.agent-hud-managed.json` 将 `publishGenId` 清空为 `""`**（保留 `schemaVersion: 1`、`binaryName`、`sha256`、`installedAtUnix`，规范化失败立即中止绝不写 `tx`），并将新事务的 `oldPublishGenId` 置为 `""`；
       - **首次安装路径（`oldSha256 == ""`，稳定目标确认缺失）**：在 `OpenPinnedRoot(binDir)` 与双锁保护下经 `root.Lstat` 核验 `.agent-hud-managed.json`：① 若不存在（`os.ErrNotExist`），直接满足首次安装恢复前置条件；② 若存在且为**非符号链接常规文件、合法 Schema v1 且 `binaryName == targetName` 的受管悬空旧归属**（如卸载删完二进制后因 PATH 失败按卸载映射表暂留、或用户手动删除二进制遗留），记录其旧 `danglingPublishGenId` 并在写入 `tx(prepared)` 前先经 `root.Remove(".agent-hud-managed.json")` 安全清理（删除失败立即中止绝不写 `tx`），使进入 `prepared` 时盘面严格满足 Row 1b 与 Row 1d/3a 的归属不存在不变量；③ 若存在但为符号链接、目录、不可读、损坏 JSON 或 `binaryName` 不匹配，立即 fail-closed 返回 `ErrUnrecoverablePublishTx` 拒绝发布（零写 `tx`、原样保留现场）；
       - 生成新随机 16-hex `newPublishGenId` 保证 `newPublishGenId ∉ invalidatedPublishGenIds` 且不等于已清理的 `danglingPublishGenId`——**硬不变量：进入 `tx(prepared)` 时绝不携带任何命中失效集合的代际，且 `oldSha256 == ""` 时磁盘 `.agent-hud-managed.json` 必不存在**；
    1. 将新二进制写入同目录 `tmpName`（`Sync + Close`、POSIX `chmod 0755`），重验活 SHA-256 == `newSha256`；
    2. 原子落盘 `tx(state = "prepared")`；
    3. **Windows 升级路径（`oldName != ""`）**：`Rename(targetName, oldName)` → 原子落盘 `tx(state = "old_moved")` → `Rename(tmpName, targetName)`（若同步失败，**先原子落盘 `tx(state = "rollback_pending")`** → 尝试 `Rename(oldName, targetName)` → 验类型+`newSha256` 删 `tmpName` → 校验保留 `.agent-hud-managed.json(oldSha256, oldPublishGenId)` → 删 `tx`；任一步中断则保留 `tx(rollback_pending)` 交由恢复续接）→ 原子落盘 `tx(state = "new_activated")`；
    4. **POSIX 升级或首次安装路径（`oldName == ""`）**：`Rename(tmpName, targetName)`（若同步失败，**先原子落盘 `tx(state = "rollback_pending")`** → 验类型+`newSha256` 删 `tmpName` → 删 `tx`）→ 原子落盘 `tx(state = "new_activated")`；
    5. **公共收尾**：原子写出 `.agent-hud-managed.json(newSha256, newPublishGenId)` → 原子落盘 `tx(state = "provenance_committed")` → 删除 `tx`。
  - **5 态 14 行封闭可重入恢复真值表**（`RecoverInterruptedPublishTx(binDir, goos)`，持 `bin/agent-hud-publish.flock` 下执行；**任何回滚分支在执行破坏性操作前必先原子持久化 `tx(state = "rollback_pending")`**，彻底消除 `oldSha256 == newSha256` 时的方向歧义；全部 14 行两两严格互斥且任意中途再次崩溃必收敛至确定终态与准确 `publishGenId`）：

| 行号 | 事务状态 | 磁盘观察状态（`target` / `old` / `tmp` 均已过常规文件类型校验） | 确定性恢复动作（含持久化方向） |
|---|---|---|---|
| R0a | `rollback_pending` | `oldSha256 == ""`（首次安装回滚）& `target` 缺失 & (`tmp == newSha256` 或 `tmp` 缺失) | 若 `tmp` 存在验类型+`newSha256` 后删 `tmpName` → 删 `tx` |
| R0b | `rollback_pending` | `oldName != ""` & `oldSha256 != ""` & `target` 缺失 & `old == oldSha256` & (`tmp == newSha256` 或 `tmp` 缺失) | `Rename(oldName, targetName)` → 若 `tmp` 存在验类型+`newSha256` 后删 `tmpName` → 校验磁盘 `.agent-hud-managed.json` 严格匹配 `(oldSha256, oldPublishGenId)`（绝不重写代际）→ 删 `tx` |
| R0c | `rollback_pending` | `oldSha256 != ""` & `target == oldSha256` & (`oldName == ""` 或 `old` 缺失) & (`tmp == newSha256` 或 `tmp` 缺失) | 若 `tmp` 存在验类型+`newSha256` 后删 `tmpName` → 校验磁盘 `.agent-hud-managed.json` 严格匹配 `(oldSha256, oldPublishGenId)`（绝不前滚亦绝不重写已失效代际）→ 删 `tx` |
| 1a | `prepared` | `oldSha256 != ""` & `target == oldSha256` & (`oldName == ""` 或 `old` 缺失) & `tmp == newSha256` | **先写 `tx(rollback_pending)`** → 验类型+`newSha256` 后删 `tmpName` → 校验保留旧归属（绝不重写代际）→ 删 `tx` |
| 1b | `prepared` | `oldSha256 == ""`（首次安装）& `target` 缺失 & (`tmp == newSha256` 或 `tmp` 缺失) | **先写 `tx(rollback_pending)`** → 若 `tmp` 存在验类型+`newSha256` 后删 `tmpName` → 删 `tx` |
| 1c | `prepared` | `oldName != ""` & `oldSha256 != ""` & `target` 缺失 & `old == oldSha256` & (`tmp == newSha256` 或 `tmp` 缺失)（Windows 已移旧至 `.old`、尚未写 `old_moved`） | **先写 `tx(rollback_pending)`** → `Rename(oldName, targetName)` → 若 `tmp` 存在验类型+`newSha256` 后删 `tmpName` → 校验保留旧归属（绝不重写代际）→ 删 `tx` |
| 1d | `prepared` | `oldName == ""` & `target == newSha256` & `tmp` 缺失（因 Row 1a 删 `tmp` 前必先写 `rollback_pending`，此处仅可能为 POSIX 原子替换或首次安装移入已完成、尚未写 `new_activated`） | 前滚：原子写 `.agent-hud-managed.json(newSha256, newPublishGenId)` → 写 `tx(provenance_committed)` → 删 `tx` |
| 1e | `prepared` | `oldName != ""` & `oldSha256 != ""` & `target == oldSha256` & `old` 缺失 & `tmp` 缺失 | **先写 `tx(rollback_pending)`** → 校验保留旧归属（绝不重写代际）→ 删 `tx` |
| 2a | `old_moved` | `target` 缺失 & `old == oldSha256` & (`tmp == newSha256` 或 `tmp` 缺失) | **先写 `tx(rollback_pending)`** → `Rename(oldName, targetName)` → 若 `tmp` 存在验类型+`newSha256` 后删 `tmpName` → 校验保留旧归属（绝不重写代际）→ 删 `tx` |
| 2b | `old_moved` | `target == newSha256` & `old == oldSha256` & `tmp` 缺失（Windows 已移入新版、尚未写 `new_activated`） | 前滚：原子写 `.agent-hud-managed.json(newSha256, newPublishGenId)` → 写 `tx(provenance_committed)` → 删 `tx` |
| 2c | `old_moved` | `target == oldSha256` & `old` 缺失 & (`tmp == newSha256` 或 `tmp` 缺失)（已迁回旧版、尚未写 `rollback_pending`/删 `tx`） | **先写 `tx(rollback_pending)`** → 若 `tmp` 存在验类型+`newSha256` 后删 `tmpName` → 校验保留旧归属（绝不重写代际）→ 删 `tx` |
| 3a | `new_activated` | `target == newSha256` & `tmp` 缺失 & (`oldName == ""` 或 `old == oldSha256` 或 `old` 缺失) | 前滚：原子写 `.agent-hud-managed.json(newSha256, newPublishGenId)` → 写 `tx(provenance_committed)` → 删 `tx` |
| 3b | `new_activated` | `oldName != ""` & `oldSha256 != ""` & `target` 缺失 & `old == oldSha256` & `tmp` 缺失 | **先写 `tx(rollback_pending)`** → `Rename(oldName, targetName)` → 校验保留旧归属（绝不重写代际）→ 删 `tx` |
| 4a | `provenance_committed` | `target == newSha256` & `tmp` 缺失 & (`oldName == ""` 或 `old == oldSha256` 或 `old` 缺失) | 前置已校验 `.agent-hud-managed.json` 严格匹配 `(newSha256, newPublishGenId)`（失配/已清空即走兜底 `ErrUnrecoverablePublishTx` 绝不重写代际）→ 删 `tx` |
| 兜底 | 任一状态 | `tx` 损坏、字段/正则/互异校验失败、任一文件为符号链接/目录、磁盘 `.agent-hud-managed.json` 违背前置代际一致性不变量、或磁盘摘要不落入以上 14 行任一合法组合 | **返回 `ErrUnrecoverablePublishTx`（fail-closed，保留全部 `.old`/`.upd`/目标/归属/`tx` 绝不删）** |

  - **Stage 2（`BinaryManager.CommitStagedBinary`）锁内冻结执行顺序、独立清理上下文与延迟恢复契约**（彻底消除 Stage 1 与 Stage 2 解锁窗口内的槽位替换风险，并区分常规失败立即清理与锁争抢最终清理）：
    ```text
    获取全部五锁（L1a LOCK_SH → L1b LOCK_SH → AcquireUpdateLock[0ms L2 LOCK_SH + 2s 有界轮询 update.flock LOCK_EX] → bin/agent-hud-publish.flock LOCK_EX）
    → RecoverInterruptedPublishTx（失败即 fail-closed 返 failed，零执行、零覆盖）
    → VerifyAttempt（校验 pendingAttempt.AttemptID 且 StagedPath / StagedArchivePath 均精确匹配本次冻结记录）
    → Lstat 非符号链接 + 常规文件 + 绝对 DataDir/非源码仓 + .agent-hud-managed.json 活摘要归属复验（失配即 fail-closed 返 failed (unmanaged_binary|repo_overlap)，零执行 --version、零覆盖）
    → <stableBin> --version（5s 超时、1 KiB 上限）
    → SemVer 防降级判定（diskVer >= targetVer 返 up_to_date，零覆盖）
    → 同目录流式复制暂存二进制至 .agent-hud.upd.<ts>.<pid>.<4hex>[.exe]（0755）并重验活 SHA-256 == req.ExpectedSHA256
    → ReplaceBinaryWithTx（按上述 5 步事务提交并生成新 16-hex publishGenId）
    → 锁内清理本次 StagedArchivePath（若非空）与 StagedPath（仅在钉住 <CacheDir>/update-stage/ 根目录且校验基名符合 UpdateStageFileRegex 后删除；即便后续 OnCommitted 写状态失败，暂存文件亦已在锁内清净；若删文件本身遇非 ENOENT I/O 错不回滚已提交二进制，经 CleanupErr 记入非致命告警并交 SweepOrphans 延迟清理）
    → OnCommitted（锁内清 pendingAttempt 并写 update.json；写状态失败不回滚已提交二进制，经 StateSaveErr 返回，残留 pendingAttempt 在进程退出 LockDead 后由 IsPendingAttemptActive 立即失效）
    ```
    **Stage 2 提前失败（非 `updated` 返回，未走 `OnCommitted`）收尾契约**：
    1. `CommitStagedBinary` 通过 `defer` 在返回前**释放全部已获取锁**，确保调用方收尾绝不重取自身已持锁；
    2. `UpdateService` 使用**独立有界短时清理上下文**（`cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)`，绝不复用可能已取消的请求 `ctx`）：非 `ErrUninstallInProgress` 调 `AcquireLockWithWait(cleanupCtx, 2s)`，遇 `ErrUninstallInProgress` 仅调 `0ms` 非阻塞 `TryLock()`（若 `L2` 正被 `--purge-cache` 占用立即退让不触碰 `update-stage/`）；
    3. 获锁后须**先重读 `update.json` 校验 `state.PendingAttempt != nil && state.PendingAttempt.AttemptID == myAttemptID`**，确认未被更新事务取代后方清除 `pendingAttempt`、按契约写 `up_to_date` 或退避并删除本次 `stagedArchivePath`/`stagedBinPath`（常规失败立即达成 `update-stage/` 零残留）；
    4. 若清理获锁仍失败（如 `update.flock` 持续争抢超过两轮 2s 预算或 `L2 EX` 卸载占用）：显式转入**延迟最终清理路径**——安全返回而不无锁触碰 `update-stage/` 或 `update.json`；本进程退出后 `LockDead` 使 `IsPendingAttemptActive` 立即返 `false`（零阻塞后续更新），残留 `.stage-*` 由下次更新、`SweepOrphans` 或 `uninstall --purge-cache` 清理。
  - `InstallToStable` 与 `ensure-binary.{sh,ps1}` 均共用上述同一 5 态 14 行恢复真值表与命名规范，且与 `CommitStagedBinary` 完全对称：持 `bin/agent-hud-publish.flock` → `RecoverInterruptedPublishTx` → 若目标路径已存在（`Lstat != ENOENT`），必须验明其为非符号链接常规文件且 `.agent-hud-managed.json` 存在有效并匹配目标活 SHA-256，**任一失配（即便设 `AGENT_HUD_FORCE=1`）立即 fail-closed 中止（`InstallToStable` 返 `Action="failed", Reason="unmanaged_binary"`，脚本非零退出；零执行 `--version`、零写 `tx`、零覆盖第三方文件）**；归属通过后方执行 `--version` 比较（非 `AGENT_HUD_FORCE=1` 时不降级更高 SemVer 受管稳定版；同摘要且归属有效时幂等 `up_to_date` 保留原 `publishGenId`）→ 仅当目标缺失（首次安装 `oldSha256==""`）或受管版本需替换时进入 `ReplaceBinaryWithTx`（生成新 16-hex `publishGenId`）。
- **Stage 3 写锁内代际保护**：
  - `PostApplyRunner` 拉起前验证目标非符号链接且活 SHA-256 == `committedSHA256`。
  - `--post-apply` 中每一受管资产（`EnsureManagedPiPackageForUpdate`、`EnsureManagedSkillForUpdate`、`RepairManagedSymlinkForUpdate`）均按 `L1a (LOCK_SH) → L1b (LOCK_SH) → bin/agent-hud-publish.flock → 资产锁` 加锁，在持有 `bin/agent-hud-publish.flock` 期间复核现役稳定槽位非符号链接且活 SHA-256 == `expected.SHA256`（阻断并发发布），若已被更新版本取代则零写盘返回 `superseded`；内层抽取不重取 `L1a` 的已持锁辅助方法。
- **并发清扫零竞态（`SweepOrphans` 与 `CleanupStaleOldBinaries`）**：
  - `SweepOrphans` 按 `L1a → L1b（仅 <DataDir>/bin 为已存在真实目录时取锁）→ L2 → L3` 取全部 Tier 1 共享锁，随后按需取 Tier 2 锁。
  - Cache 域清扫 `<CacheDir>/update-stage/`（`^\.stage-[0-9]+-[0-9]+-[0-9a-f]{8}\.(arc|bin|exe)$`）：非阻塞取 `sync-state/update.flock`（忙则跳过），排除活跃 `pendingAttempt` 引用文件，仅删 `LockDead || (LockUnknown && age > 600s)` 文件（活 PID 绝不删）。
  - Binary 域清扫 `.agent-hud.old.*.exe`、孤儿 `.agent-hud.upd.*` 与死 PID `.agent-hud.lock.tmp.*`：以 `50ms` 试取 `bin/agent-hud-publish.flock`（含精确硬链兼容锁与旧死锁代际失效记录；遇瞬态 `ErrPublishLockBusy` 跳过；遇 `ErrPublishLockUnverifiable` 或 `ErrUnrecoverablePublishTx` 绝不删任何文件，并将结构化 `BinaryBlockReason`〔`"publish_lock_unverifiable"|"unrecoverable_publish_tx"`〕与脱敏 `BinaryBlockMessage` 写入 `paths.SweepReport → app.OrphanSweepReport → RepairService.repairOrphans`），先调 `RecoverInterruptedPublishTx`（若返 `ErrUnrecoverablePublishTx` 同样写入 `BinaryBlockReason`/`BinaryBlockMessage`）并校验**无未闭合 tx 且稳定二进制存在并与 `.agent-hud-managed.json` 匹配**，再按文件名 `<ts>`/`<pid>` 仅删 `LockDead || (LockUnknown && now-ts >= 60s)` 的 `.old`/`.upd` 及 `LockDead` 的 `.agent-hud.lock.tmp.*`（遇 Windows 锁定静默跳过）。`RepairService.repairOrphans` 严守优先级：`BinaryBlockReason != ""` 时必返 `Status = "failed"`（即便 Cache 域有清理项亦绝不被 `"fixed"` 掩盖），否则 `RemovedTemp > 0 || RemovedLocks > 0` 返 `"fixed"`，否则返 `"skipped"`。

### 3. `uninstall --apply --purge-binary` 双检查点、代际核验与映射表

1. **首次冻结 vs `--resume` 区分**：
   - 首次 `Plan`/`Apply` 调 `ResolveBaseTargets()`（纯目录解析含 `UpdateStageDir`）+ `SnapshotManagedBinaryAndPath()` 冻结 `BinaryFrozen = true`、`FrozenBinarySHA256`、`FrozenBinaryPublishGenID`（取自 `.agent-hud-managed.json` 的 `publishGenId`）、`FrozenBinaryFileIdentity`（稳定二进制存在时捕获跨平台 OS 文件身份）与完整 `FrozenPath` 进 `UninstallJournalTargets`（区分 `os.ErrNotExist` vs 损坏/权限错）。
   - `--resume` 预检**绝不重冻结目标**，也不校验 `$SHELL`：`diffUninstallTargets` 仅在 `want.UpdateStageDir != ""` 时比对 `UpdateStageDir`（兼容旧版无此字段的 v1 日志不报 `resume_target_drift`；`purgeCache` 在 `want.UpdateStageDir == ""` 时于验证 `canonCache == frozen.CacheDir` 后回退校验并清理 `filepath.Join(canonCache, "update-stage")`），且当 `want.FrozenPath != nil` 时验证冻结 `SymlinkPath` 与 `rcFiles[].Path` 已存在父目录未漂移或被替换成符号链接，兼容旧版 v1 日志且不推断未冻结 PATH 删除。
   - Phase B `purge.binary` 在已持 `L1a EX`、`L1b EX`、`bin/agent-hud-publish.flock`（及其内部独占持有的兼容 `bin/agent-hud.lock`）下：
     1. **先执行发布事务恢复与孤儿 `.upd` 活性检查**：调 `RecoverInterruptedPublishTx`；若失败或 `.agent-hud-publish-tx.json` 仍存在（**不论 PID 死活**），立即 fail-closed 返 `status = "failed"`（退出码 `1`，保留全部 `.old`/`.upd`/归属/`tx` 与卸载日志）。若无未闭合 `tx` 但目录内存在匹配 `UpdateTempNameRegex`（`.agent-hud.upd.*`）的 Step 1 崩溃残留，先按文件名 `<pid>`/`<ts>` 校验活性：若 `LockAlive`（或 `LockUnknown && now-ts < 60s`）则 fail-closed 返 `status = "failed"`，否则记为死进程孤儿 `.upd` 随本次二进制清理一并移除（允许 `<DataDir>/bin` 保留永久 `lifecycle-binary.flock` 与 `agent-hud-publish.flock`，均记入 `PreservedPaths` 永不 unlink，仅在目录实际为空时尝试 `removeDirIfEmpty`）。
     2. **只读核验实时身份与发布代际（统一 Fail-Closed 恢复删除授权：任何 `--resume` 面对现存稳定二进制均要求可靠 `BinaryFrozen`、非空匹配且未被 `.agent-hud-gen-invalidated.json` 标记失效的发布代际与未漂移文件身份，彻底封堵旧版日志、旧版双空重装及旧版崩溃遗留 `G1 → G1` 误删）**：
        - 若 `.agent-hud-gen-invalidated.json` 存在但损坏/为符号链接/不可读 → fail-closed 返 `status = "failed"`（退出码 `1`，保留全部资产与日志）；
        - **最高优先保护（`--resume` 现存二进制必须具备可靠且未失效的发布代际授权）**：若 `opts.IsResume && stableExists && (frozen == nil || !frozen.BinaryFrozen || frozen.FrozenBinaryPublishGenID == "" || !liveMetaValid || liveMeta.PublishGenID == "" || isGenInvalidated(liveMeta.PublishGenID) || isGenInvalidated(frozen.FrozenBinaryPublishGenID))` → 立即保守返 `manual_required (target_reinstalled)` 完整保留现存稳定二进制（同时覆盖：① 真实旧版 v1 日志缺 `BinaryFrozen`〔C6〕；② 首次卸载时无二进制随后新装〔C4〕；③ 新版日志冻结旧版无 `publishGenId` 二进制中断后被旧版脚本同摘要重装 `"" → ""`〔C7〕或新版重装 `"" → G_new`〔C5〕；④ 删除中间态缺少可靠代际〔C3〕；⑤ **旧版非事务发布者在 `mv` 二进制后、`mv` 元数据前崩溃留死锁并经死锁回收将 `G1` 写入 `.agent-hud-gen-invalidated.json` 持久失效〔C8a〕**；旧版 v1 日志 `purge.cache` 仍可在验证冻结缓存根目录后继续，稳定二进制已不存在时保守续接，绝不推断删除未冻结 PATH；首次非 `--resume` 卸载旧版无 `publishGenId` 二进制仍按既有归属校验正常卸载）；
        - 若 `opts.BinaryRemoved == true` 且磁盘现存稳定二进制 → 重装！返 `manual_required (target_reinstalled)` 完整保留新资产；
        - 若 `opts.IsResume && stableExists` 且以下任一成立：① 实时二进制活 SHA-256 != `frozen.FrozenBinarySHA256`；② 实时 `liveMeta.PublishGenID != frozen.FrozenBinaryPublishGenID`；③ `frozen.FrozenBinaryFileIdentity == nil || !frozen.FrozenBinaryFileIdentity.Captured` 或实时文件身份不可获取或与冻结值不一致（纵深封堵旧版 `SIGTERM` 自清锁后 `G1 → G1` 替换，并与冻结边界声明完全一致）→ 返 `manual_required (target_reinstalled)` 完整保留新资产；
        - 若 `FrozenPath == nil` 而实时磁盘出现 `.agent-hud-path-managed.json` → 重装！返 `manual_required (target_reinstalled)` 保留；
        - 若 `FrozenPath != nil` 且实时 `.agent-hud-path-managed.json` 存在但损坏/不可读 → fail-closed 返 `failed`；若其 `installGenId != FrozenPath.InstallGenID` → 重装！返 `manual_required (target_reinstalled)` 保留。
     3. **分支 1（二进制因源码仓/无归属/Windows 锁定保留）**：返 `manual_required`（退 `0`），同步保留受管 PATH 与 `.agent-hud-path-managed.json`。
     4. **分支 2（二进制归属与代际匹配）**：先调 `opts.CheckpointBinaryDeleteAttempted()`（失败即中止）→ `root.Remove(binName)`（遇 Windows 锁定回落分支 1）→ 立即调 `opts.CheckpointBinaryRemoved(binPath)`（失败即中止并记 `RemovedPaths`）→ 调用 `UninstallPathForUninstall`（按偏序末位持 `PATH Shared Lock` 清理冻结 PATH 目标）→ 清理 `.old`、已验证死进程的孤儿 `.upd` 与死 PID `.agent-hud.lock.tmp.*` → 按下表输出 `PreservedPaths` 与日志去留。
     5. **分支 3（二进制已不存在，如外部已删或上次 `BinaryRemoved == true` 后 `--resume`）**：通过上述重装核验后对冻结 PATH 产物、`.old`、已验证死进程孤儿 `.upd` 与死 PID `.agent-hud.lock.tmp.*` 按下表清理；全空时返 `skipped`。

| `UninstallPathForUninstall` 结果 | `purge.binary` `Status` | 退出码 | `.agent-hud-path-managed.json` | `.agent-hud-managed.json` / `.old` | `uninstall-journal.json` |
|---|---|---|---|---|---|
| 全部清理或已无残留 | `"done"`（Branch 3 无任何清理项时 `"skipped"`） | `0` | 删除 | 删除（若仅 `.old` 锁定则转下末行） | 正常收尾删除 |
| 第三方占坑 / 软链 rc / 用户改动受管块 / Windows 既有条目保守跳过 | `"done"`（保留路径入 `PreservedPaths` + `ManualFollowups`） | `0` | 删除 | 删除 | 正常收尾删除 |
| rc 标记块损坏（`skipped_corrupt_marker`）或重装代际冲突（`target_reinstalled`） | `"manual_required"`（保留路径入 `PreservedPaths` + `ManualFollowups`） | `0` | 损坏块时删；重装冲突时保留新记录 | 重装冲突时保留新记录 | 正常收尾删除 |
| 文件系统/注册表硬 I/O 失败（`failed`） | `"failed"`（`BinaryRemoved=true` 与已删二进制合并入 `AffectedPaths`） | `1` | **保留** | **延后至 `--resume` 分支 3 删除** | **保留（供 `--resume` 续接）** |
| PATH 清理完毕但仅残余 `.agent-hud.old.*.exe` 被 Windows 锁定 | `"manual_required"`（锁定 `.old` 入 `PreservedPaths` + `ManualFollowups`） | `0` | 已删除 | 删 `.agent-hud-managed.json`，保留锁定 `.old` | 正常收尾删除 |

## ADDED Requirements

### Requirement: 跨平台受管 `PATH` 自动接入与独立控制（`agent-hud path`）

系统 SHALL 通过单一 Go `PathConfigurator` 在 Linux、macOS 与 Windows 上提供幂等、三态保护、元数据失败可补偿回滚且可逆的用户级 `PATH` 接入（按全局锁偏序末位以独立于 `TMPDIR` 的用户级 PATH 共享锁串行跨 `DataDir` 并发；POSIX 经内核 `os.Symlink` 建 `~/.local/bin/agent-hud` 软链，悬空受管断链修复在 `OpenPinnedRoot` 内将 `Lstat+ModeSymlink+SameFile+Readlink` 复验紧贴 `root.Remove` 前执行后再 `os.Symlink` 且禁止覆盖式 `Rename`，按实际启动文件优先级经提交点前重验原语写入带摘要唯一配对标记块；Windows 维护保留 `REG_EXPAND_SZ` 且幂等继承 `addedByAgentHUD` 的用户级 `HKCU\Environment\Path` 并于锁外 2s 预算广播 `WM_SETTINGCHANGE`），经 `agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`、安装脚本及生命周期命令调用，且 SHALL 在正向接入遇到 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 时跳过、在稳定二进制缺失或 `AGENT_HUD_DATA_DIR` 非绝对路径时 fail-closed。

#### Scenario: Linux 已有 `~/.local/bin` 在 `PATH` 中时零修改 shell rc
- **GIVEN** Linux 环境且 `~/.local/bin` 已包含在 `PATH` 中，`<DataDir>/bin/agent-hud` 已安装且 `~/.local/bin/agent-hud` 不存在
- **WHEN** 执行 `agent-hud path install --json`
- **THEN** 系统经直接 `os.Symlink` 创建 `~/.local/bin/agent-hud` 指向 `<DataDir>/bin/agent-hud`，不创建或修改任何 shell rc 文件（`rcAction == "already_in_path"`、`reloadRequired == false`），写入带 `installGenId` 与 `binarySha256` 的 `<DataDir>/bin/.agent-hud-path-managed.json`，且退出码为 `0`

#### Scenario: macOS `zsh`/`.bash_login` 优先级、跨 Shell 增量写入、无末尾换行补齐与真实路径重载指引
- **GIVEN** macOS 环境、`ZDOTDIR` 指向自定义目录、`~/.local/bin` 不在 `PATH` 中，且 `$ZDOTDIR/.zshrc` 末尾无换行符；另有 macOS `bash` 环境已存在 `~/.bash_login`（无 `~/.bash_profile`）
- **WHEN** 连续两次在 `zsh` 下执行 `agent-hud path install --json`，随后切 `SHELL=/bin/bash` 再执行一次
- **THEN** 首次在 `$ZDOTDIR/.zshrc` 补前置换行后追加受管块、返回 `reloadRequired == true` 与基于真实 `$ZDOTDIR/.zshrc` 的安全转义 `source` 指引；第二次返回 `up_to_date` 且字节不变；第三次修改既有 `~/.bash_login`（不新建遮蔽性的 `~/.bash_profile`）并在 `rcFiles[]` 中合并保留两份记录与各自 `blockSha256`

#### Scenario: POSIX 竞态与三态保护拒绝覆写第三方文件、第三方软链、符号链接 rc、最终提交/删除前并发替换及已改动受管块
- **GIVEN** 情形 A：`~/.local/bin/agent-hud` 为非受管常规文件、第三方（含悬空）软链，或在新建时由 `os.Symlink` `EEXIST` 检出、或在断链修复进入最终复验紧邻 `root.Remove` 前被替换为第三方常规文件；情形 B：`~/.zshrc` 为符号链接或在临时文件写完紧邻 `root.Rename` 前被外部编辑器并发改写；情形 C：`conf.d/agent-hud.fish` 无受管标记；情形 D：用户手工修改受管标记块内部后执行卸载；情形 E：不同 `DataDir` 与不同 `TMPDIR` 并发操作同一 `$HOME`
- **WHEN** 情形 A–C/E 执行 `agent-hud path install --json`，情形 D 执行 `agent-hud path uninstall --json`
- **THEN** 所有被检测出的第三方与用户修改文件均保持原样零删除零覆写，分别返回 `skipped_foreign`/`skipped_symlink`/`skipped_concurrent_modification` 与可读指引；跨 `DataDir` 经共享 HOME 锁串行不互相破坏；若元数据落盘失败则经同等级保护回滚本次写入且未漂移的改动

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
- **THEN** 系统立即中止并返回退出码 `1`，写入退避状态（`failureCount++`、`nextAllowedUnix` 按 `[300, 900, 3600, 14400]` 秒递增），`<DataDir>/bin/agent-hud[.exe]` 与 `.agent-hud-managed.json` 字节完全不变，且常规失败获锁收尾后 `<CacheDir>/update-stage/` 无残留文件（锁持续争抢或 `L2 EX` 卸载占用时转入安全的 `LockDead` + `SweepOrphans` 延迟清理）

#### Scenario: `update.mode`、前台显式执行、`--force`、冷却、退避、宿主离线与参数互斥严格按决策表执行
- **GIVEN** 本地受管二进制为 `2.0.2` 且官方最新稳定版为 `2.0.3`
- **WHEN** 依次测试：① `mode="notify"` 下前台运行 `agent-hud update`；② `mode="off"` 下前台运行 `agent-hud update` 与 `agent-hud update --force`；③ 冷却期内分别运行 `agent-hud update --background` 与前台 `agent-hud update --check`（含失败不污染后台 `failureCount`）；④ `mode="notify"` 后台探测失败写退避；⑤ `hostOverrides.claude.behavior.offline = true` 下运行 `agent-hud update --background --host claude`；⑥ `dev` 构建前台 `--check`；⑦ 互斥参数组合（`--background --force`、`--post-apply --check`、单独 `--expected-sha256`）
- **THEN** ① 前台升级至 `2.0.3`（退 `0`）；② 未带 `--force` 返 `skipped (disabled)` 退 `0`，带 `--force` 升级至 `2.0.3` 退 `0`；③ `--background` 零网络返 `skipped (cooldown)` 退 `0`，前台 `--check` 越过冷却且失败不污染退避；④ `notify` 后台失败按阶梯写退避返 `1`；⑤ Claude 宿主离线零网络返 `skipped (offline)` 退 `0`；⑥ `dev` 前台 `--check` 返 `ok=true, action="skipped", reason="dev_build", latestVersion="2.0.3"` 退 `0`；⑦ 互斥参数均输出单行 JSON 错误信封（stderr 为空）并退 `2`

#### Scenario: Fail-Closed 离线、配置异常、`dev` 构建与非受管/源码仓二进制严格阻止更新且超 60s 慢下载零风暴
- **GIVEN** 情形 A：离线/配置异常/`dev`/源码仓/非绝对 `AGENT_HUD_DATA_DIR`/非受管二进制；情形 B：多源镜像下载持续超过 60s（在 120s 总预算内）期间多个独立短进程 `render` 触发
- **WHEN** 分别以 `--background` 与前台显式 `agent-hud update`（含 `--force`）执行，以及在环境变量离线配置下执行带必填身份参数的 `AGENT_HUD_OFFLINE=1 agent-hud update --post-apply --expected-version 2.0.3 --expected-sha256 <valid-64-hex> --json`（另测非法互斥 `--offline --post-apply` 与缺/非法 `--expected-version`/`--expected-sha256`）
- **THEN** 离线/配置错零网络返 `skipped (offline)` 退 `0`；`dev`/源码仓/非受管在 `--background` 下写入 `lastAttemptUnix = now` + `nextAllowedUnix = now + interval`（保 `lastCheckUnix == 0`）防风暴，前台返 `1`；情形 B 因 150s 续租在途租约覆盖多源下载全程，后续短进程 `render` 零重复拉起；带完整合法身份参数的 `--post-apply` 在 `AGENT_HUD_OFFLINE=1` 下零网络执行不受离线策略阻断，而 `--offline --post-apply` 或缺/非法身份参数均返退出码 `2`

---

### Requirement: 两层无环锁原子提交、封闭可重入发布事务崩溃自愈、清扫互斥与写锁内代际绑定后置联动

系统 SHALL 严守全局唯一两层无环锁偏序（`L1a → L1b → L2 → L3 → update.flock → bin/agent-hud-publish.flock → PATH/资产子锁`；以永久 OS 内核锁 `bin/agent-hud-publish.flock` 串行三端发布并在其内部独占持有兼容 `bin/agent-hud.lock` 达成与旧版发布者的双向互斥及旧死锁代际即时失效），经 `BinaryManager.CommitStagedBinary` 按冻结锁内顺序（获取五锁 → `RecoverInterruptedPublishTx` → `VerifyAttempt`〔含 `StagedPath`/`StagedArchivePath` 校验〕→ `Lstat + 常规文件 + 归属活摘要复验` → `--version` → SemVer 防降级 → 同目录复制 `.agent-hud.upd.<ts>.<pid>.<4hex>[.exe]` 重验 SHA-256 → `ReplaceBinaryWithTx` 发布事务提交并生成新 16-hex `publishGenId` → 锁内清理 `StagedArchivePath`/`StagedPath` → `OnCommitted`）完成原子发布与全分支封闭可重入崩溃自愈（严格校验 `targetName`/`oldName`/`tmpName` 格式互异与 `tmpName` 类型/摘要；Windows rename-aside `.agent-hud.old.<ts>.<pid>.<4hex>.exe`；`InstallToStable` 与 `ensure-binary.{sh,ps1}` 同步复用同一恢复真值表且默认不降级更高稳定版），保证 `SweepOrphans` 与 Stage 1/2 零竞态，并在解锁后经 `PostApplyRunner` 核验稳定摘要拉起新二进制，在 `L1a → L1b → bin/agent-hud-publish.flock → 资产锁` 内复核代际执行保守 `--post-apply --json`。

#### Scenario: 慢速下载期间并发 `SweepOrphans`、重复更新、Stage 1→2 槽位被替换或启动 `uninstall` 时零误删零执行且锁序零反转
- **GIVEN** 更新 A 处于 Stage 1（持 `L2 SH → update.flock EX`，写入 150s 续租在途租约与 `pendingAttempt`）向 `<CacheDir>/update-stage/` 写入人工回拨旧时间戳（超过 600s 阈值，独立于 Stage 1 120s 预算）的暂存文件 fixture（PID 仍存活），并发触发 `SweepOrphans` 与更新 B；随后测试三条分支：①a Stage 1 解锁后普通 `agent-hud uninstall --apply` 取得 `L1a (LOCK_EX)`（`L2` 空闲；单测另可用人工持锁 fixture 验证 `L1a+L1b (LOCK_EX)` 且 `L2` 空闲）；①b `agent-hud uninstall --apply --purge-cache --confirm-purge` 同时取得 `L1a + L2 (LOCK_EX)`（或 `--purge-binary --confirm-purge` 取得 `L1a + L1b + L2 (LOCK_EX)`，或清理锁持续争抢 / `AttemptID` 已被新事务替换）；② Stage 1 解锁后稳定槽位被替换为非受管第三方脚本或软链
- **WHEN** 并发 `SweepOrphans` 扫描、更新 B 进入 Stage 1、更新 A 进入 Stage 2
- **THEN** `SweepOrphans` 按 `L1a → L1b → L2 → L3 → Tier 2` 顺序运行且遇 `update.flock` 忙或活 PID/`pendingAttempt` 引用时绝不删除暂存文件；更新 B 经 `IsPendingAttemptActive` 见活跃 `pendingAttempt` 返回 `already_running` 零重复下载；分支 ①a 更新 A 检出 `ErrUninstallInProgress`、非阻塞清理锁获锁且 `AttemptID` 匹配后立即删暂存与 `pendingAttempt`、零改 `bin/`；分支 ①b 更新 A 零无锁触碰 `update-stage/`，安全转入 `LockDead` + `SweepOrphans`/`uninstall --purge-cache` 延迟清理；分支 ② 更新 A 在五锁内先复验归属活摘要失败，返 `unmanaged_binary`、**零执行该第三方脚本且零覆盖槽位**

#### Scenario: 全分支 5 态 14 行封闭可重入发布事务恢复（含 `rollback_pending` 消除同摘要歧义、Windows 原生 PowerShell 行为验证）且非法 `tmpName`/`.old` 绝不误删
- **GIVEN** POSIX 与 Windows 环境下（含首次安装、已有旧版运行中 `.exe`、以及 `oldSha256 == newSha256` 强制同摘要重装）
- **WHEN** 分别模拟：① 正常 rename-aside 替换；② `prepared` 崩溃（含移前、POSIX 同摘要 Row 1a 写 `rollback_pending` 删 `tmp` 后再崩、POSIX 同摘要实际替换后未写 `new_activated`、Windows 已移旧至 `.old` 未写 `old_moved`、首次安装移入后未写 `new_activated`）；③ `old_moved` 移入失败写 `rollback_pending` 迁回、移旧崩溃（PID 已死）与已移入未写 `new_activated`；④ `new_activated` 写归属失败、以及 Windows 同摘要 Row 3b 写 `rollback_pending` 迁回旧版后再崩重入；⑤ `provenance_committed` 删 `tx` 前崩溃；⑥ 损坏 `tx`、非法 `tmpName` 指向其他合法基名、或 `tmpName` 摘要不匹配
- **THEN** ①–⑤ 均经 `RecoverInterruptedPublishTx`（Go、`ensure-binary.sh` 与 Windows 原生运行的 `ensure-binary.ps1` 共用数据驱动真值表）完整收敛至唯一确定方向与精确 `publishGenId`（绝不在回滚路径错误前滚 `newPublishGenId`，且 `SweepOrphans` 见稳定缺失或未闭合 tx 绝不删 `.old`）；⑥ 返 `ErrUnrecoverablePublishTx` 且 fail-closed 保留全部文件（零误删非法/篡改 `tmpName`、`.old`、目标或 `tx`）

#### Scenario: 阶段 3 经 `PostApplyRunner` 核验后在资产写锁内复核代际，并发抢先发布新版时旧版返 `superseded` 零回写
- **GIVEN** 情形 A：新二进制（`2.0.3`）已提交落盘，Claude 持有受管且未 `skillOptOut` 的 `SKILL.md`、Agy 的 `SKILL.md` 已被用户改动（`foreign`）、Pi 绑定受管 `<DataDir>/pi-package/`、无 `.agent-hud-path-managed.json`，且本地正运行 `2.0.2` Daemon；情形 B：`2.0.3` 的 `--post-apply` 通过首次进程检查后、尚未获取资产写锁前，并发升级抢先完成 `2.0.4` 发布
- **WHEN** 分别执行 `PostApplyRunner.RunPostApply` 与 `--post-apply --expected-version 2.0.3 --expected-sha256 <sha203> --json`
- **THEN** 情形 A 更新 Claude `SKILL.md` 与 `<DataDir>/pi-package/`、保留 Agy 用户改动、不新建未登记软链/rc、停机旧版 `2.0.2` Daemon（`2.1.0` 不停机）；情形 B 在 `L1a → L1b → bin/agent-hud-publish.flock → 资产锁` 内复核摘要失配，零回写任何 `2.0.3` 资产并返 `skipped (superseded)`

---

### Requirement: 跨平台对称安装脚本（`scripts/install.sh` 与新增 `scripts/install.ps1`）

系统 SHALL 保持 `scripts/ensure-binary.{sh,ps1}` 作为仅向 stdout 输出安装路径的纯二进制获取原语（严格在持 `bin/agent-hud-publish.flock` 内先按同一 5 态 14 行封闭真值表执行 `.agent-hud-publish-tx.json` 恢复、若目标已存在则先验非符号链接常规文件与 `.agent-hud-managed.json` 活摘要匹配〔任一失配即便 `AGENT_HUD_FORCE=1` 亦 fail-closed 非零退出、零执行 `--version`、零写 `tx`、零覆盖第三方文件〕、最后方执行 `--version` 且非 `AGENT_HUD_FORCE=1` 时不降级更高受管稳定版，并严格 fail-closed 校验非空 `AGENT_HUD_DATA_DIR` 为平台绝对路径且绝不回退 `$HOME`），并在 `scripts/install.sh`（POSIX，支持 `--no-modify-path` 与 `--wire <host>` 任意顺序）与新增的对称 `scripts/install.ps1`（Windows，支持 `-NoModifyPath`/`--no-modify-path` 与 `-Wire`/`--wire <host>`）中在获取二进制后默认调用 `"$BIN_PATH" path install` 完成终端直启接入并输出生效提示。

#### Scenario: `scripts/install.sh` 与 `scripts/install.ps1` 默认完成安装与 PATH 接入，锁内复核防并发降级与无归属第三方拒覆盖
- **GIVEN** 隔离临时主目录与有效二进制源；另构造：① 稳定槽位已被第三方非受管二进制占坑（分别测试默认与 `AGENT_HUD_FORCE=1`）；② 旧版脚本下载期间并发进程升级稳定槽位至 `9.9.9`；③ 存在未闭合 `.agent-hud-publish-tx.json`
- **WHEN** 分别运行 `scripts/install.sh`（及 `--no-modify-path`）、`scripts/install.ps1`（及 `-NoModifyPath`）与 `ensure-binary.{sh,ps1}`
- **THEN** 默认安装后落盘并经 `"$BIN_PATH" path install` 接入 PATH，跳过参数时不改 PATH；① 对无归属第三方文件 fail-closed 非零退出、零执行其 `--version`、零写 `tx` 且零覆盖原文件；② 锁内复核阻止并发降级（保留 `9.9.9`）；③ 正确恢复未闭合发布事务

## MODIFIED Requirements

### Requirement: 无头初始化探测与分步幂等应用（`agent-hud init`）（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；默认接入受管 `PATH`、新增 `--no-modify-path`、`.test` 跳过、不降级更高稳定版、非致命 PATH 告警与修正 `InspectBinary` 判定）

`agent-hud init --apply` SHALL 在稳定二进制落盘或确认就位后（`InstallToStable` 复用持久化事务/rename-aside 且锁内不降级更高受管稳定版；排除 `--no-install-binary`、`binRes.Action == "skipped"` 如 Go `.test` 二进制、以及 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1`）调用 `PathConfigurator.InstallPath` 配置终端直启 `PATH`（硬 I/O 错作非致命告警记录至 `Binary.PathResult`，不阻断配置保存与宿主接线），并在 `BinaryStatus` 中报告受管软链与 `PATH` 配置状态（`pathShadowed` 仅在 `stableExists` 为真时触发）；`init --detect` 保持纯只读无锁。

#### Scenario: `init --apply` 默认安装二进制并配置受管 PATH，支持 `--no-modify-path`、`.test` 跳过、防降级与非致命 I/O 降级
- **GIVEN** 隔离环境下的首次无头初始化（含注入正常可执行文件、已有更高版本 `2.0.3` 受管稳定二进制、默认 `.test` 二进制与只读 `$HOME` 四种情形；Windows 均经统一装配共享内存 `winEnvPathStore`）
- **WHEN** 执行 `agent-hud init --apply --hosts none --json`（及附加 `--no-modify-path`）
- **THEN** 正常可执行文件落盘并接入 PATH；已有更高受管 `2.0.3` 时不被旧二进制降级；附加 `--no-modify-path` 时跳过接入并记录 `Binary.PathConfigStatus == "opt_out"`；默认 `.test` 跳过 `InstallPath`；只读 `$HOME` 遇 I/O 错时记录非致命 `Binary.PathResult` 告警且 `init --apply` 仍正常完成

---

### Requirement: 独立终端 TUI 与非 TTY 兼容性保留（`agent-hud setup` / `agent-hud config`）— 明确与无头引擎共存边界（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；补齐 `setup` 与 `config --wizard` 保存时的事务锁稳定二进制安装、受管 `PATH` 接入与 `--no-modify-path` 支持）

`agent-hud setup [--no-modify-path]` 与 `agent-hud config --wizard [--no-modify-path]` 复用既有 `WizardOptions.Env`（在 `agent-hud config` 未传 `--wizard` 时传入 `--no-modify-path` 立即返回参数错误退出码 `2`），完成向导保存时 SHALL 持 `L1a (LOCK_SH)` 事务锁依次调用 `InstallToStable`（即便未勾选宿主也执行，`.test` 静默跳过、不降级更高稳定版、遇无归属第三方文件 fail-closed 拒覆盖）与 `PathConfigurator.InstallPath`（尊重 `--no-modify-path` 与 `AGENT_HUD_NO_MODIFY_PATH=1`，硬 I/O 错误作非致命告警，退出 `AltScreen` 后向 stdout 输出摘要与 `pathGuidance`），再保存全局配置并绑定所选宿主，同时完整保留既有非 TTY 退出码 `2` 契约。

#### Scenario: `setup` 向导保存时同步落盘稳定二进制并接入 PATH
- **GIVEN** 用户在交互终端完成 `agent-hud setup` 第 5 步确认保存且未设 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1`（Windows 共享内存 `winEnvPathStore`）
- **WHEN** `finalizeAndSave` 执行
- **THEN** 在 `L1a (LOCK_SH)` 下将稳定二进制安装至 `<DataDir>/bin/agent-hud[.exe]` 并完成受管 PATH 接入，宿主配置绑定至稳定路径；若非 TTY 启动则仍直接返回退出码 `2`

---

### Requirement: 两阶段四锁无环内核互斥、目录句柄钉住与 `--expected-run-id` 可恢复安全卸载（`agent-hud uninstall --plan/--apply`）（改自 `.spec-dev/2026-12-15-01-agent-native-lifecycle-and-commands/spec/agent-native-lifecycle-and-commands-design.md`；扩展冻结代际与完整 `FrozenPathManifest`、删除意图与 `BinaryRemoved` 双检查点、发布事务前置恢复、`PreservedPaths` 公开 DTO、`UninstallPathForUninstall` 零自冲突清理及更新缓存清理）

`agent-hud uninstall --plan/--apply` SHALL 在首次 `Apply` 冻结 `BinaryFrozen = true`、`FrozenBinarySHA256`、`FrozenBinaryPublishGenID`、`FrozenBinaryFileIdentity`、完整 `FrozenPathManifest` 与 `UpdateStageDir` 进 `UninstallJournalTargets`（`--resume` 预检绝不重冻结目标亦不校验 `$SHELL`，仅当 `want.UpdateStageDir != ""` 时比对 `UpdateStageDir` 并验证冻结 PATH 父目录未漂移，兼容旧版 v1 日志不报 `resume_target_drift` 且不推断未冻结 PATH 删除），在 Phase B 严守 `L1a → L1b → L2 → L3 → update.flock → bin/agent-hud-publish.flock → PATH Shared Lock`（含 `publish.flock` 内独占持有兼容 `bin/agent-hud.lock`）执行 `purge.cache` 与 `purge.binary`（删前必先运行发布事务恢复与 `.agent-hud.upd.*` 活性核验，未闭合/不可恢复事务不论 PID 死活一律 fail-closed；在域锁与发布锁内只读核验实时 `publishGenId`、二进制摘要、`FrozenBinaryFileIdentity` 与 `installGenId`；经 `PurgeOptions` 传入 `IsResume` 与双检查点回调分别在删前持久化 `BinaryDeleteAttempted`、删后持久化 `BinaryRemoved`；**统一要求 `--resume` 面对现存稳定二进制必须具备 `BinaryFrozen == true`、非空精确匹配的 `FrozenBinaryPublishGenID == liveMeta.PublishGenID`、`FrozenBinarySHA256 == liveSHA` 与完整未漂移的 `FrozenBinaryFileIdentity` 授权，凡缺少可靠冻结/代际/文件身份证据（含真实旧版 v1 日志、旧版无代际发布者 `"" → ""` 同摘要重装、旧版发布崩溃遗留 `G1 → G1`、首次无二进制后新装及同秒同摘要重装）一律保守返 `manual_required (target_reinstalled)` 完整保留新资产**，再经 `UninstallPathForUninstall` 清理冻结 PATH、`.old` 与死进程孤儿 `.upd`〔允许 `bin/` 保留永久 `lifecycle-binary.flock` 与 `agent-hud-publish.flock`〕并公开 `UninstallStepResult.PreservedPaths`）。

#### Scenario: `uninstall --apply --purge-binary --confirm-purge` 无自冲突清理、输出 `preservedPaths`，且中断后全路径重装（含真实旧版 v1 日志、旧版双空、旧版崩溃遗留 `G1 → G1`、首次无二进制与同秒重装）`--resume` 绝不误删
- **GIVEN** 情形 A：稳定二进制、受管软链、死进程孤儿 `.agent-hud.upd.*` 与 `~/.zshrc` 标记块均存在（另测第三方替换软链）；情形 B：首次卸载经双检查点删完二进制后因 PATH 硬 I/O 失败保留日志，用户切 `$SHELL` 执行 `--resume`；情形 C：覆盖八种重装/无可靠代际授权边界后执行 `--resume --expected-run-id <A>`——(C1) `BinaryRemoved == true` 后重装新版本；(C2) `BinaryDeleteAttempted && !BinaryRemoved` 崩溃后**同一秒内**重装**同版本同摘要**二进制（分别测已接入 PATH 与未接入 PATH）；(C3) 旧版缺少 `FrozenBinaryPublishGenID` 的日志在 `BinaryDeleteAttempted && !BinaryRemoved` 下二进制存在；(C4) 首次卸载冻结时无稳定二进制（`BinaryFrozen=true, FrozenBinarySHA256=""`），Phase A 失败后以 `--no-modify-path` 新装二进制；(C5) 旧版无 `publishGenId` 二进制在 Phase A 失败后以新版安装器 `--no-modify-path` 同摘要重装写入新 `publishGenId`（`"" → G_new`）；(C6) **直接由旧版 Schema 落盘的真实 v1 日志**（不含 `binaryFrozen`/`frozenBinarySha256`/`frozenBinaryPublishGenId`/`frozenPath`/`binaryDeleteAttempted`/`binaryRemoved`/`updateStageDir`）在中断后以 `--no-modify-path` 重装二进制；(C7) **新版日志已冻结旧版无 `publishGenId` 二进制**（`BinaryFrozen=true, FrozenBinarySHA256=H, FrozenBinaryPublishGenID=""`），Phase A 中断后由旧版无代际脚本（`AGENT_HUD_FORCE=1`）同摘要重装（`"" → ""`）；(C8a) **旧版非事务发布者在无遗留 `tx` 时于 `mv` 同摘要二进制后、`mv` 元数据前崩溃遗留死锁与旧 `G1` 元数据**（并先由另一进程如 `SweepOrphans` 回收该死锁将 `G1` 持久化写入 `.agent-hud-gen-invalidated.json`，再执行 `--resume`；另测 `SIGTERM` 自清锁场景由 `FrozenBinaryFileIdentity` 拦截）；(C8b) **旧版死锁与遗留 `rollback_pending`/R0c 或 `provenance_committed`/4a 事务并存**（先经 `SweepOrphans` 持久化失效 `G1` 并拒删锁/拒恢复，再执行 `--resume`）；情形 D：Windows 稳定二进制运行锁定；情形 E：存在损坏/不可恢复的 `.agent-hud-publish-tx.json`（PID 已死）
- **WHEN** 执行 `agent-hud uninstall --apply --purge-binary --confirm-purge --json`（B/C 带 `--resume --expected-run-id`）
- **THEN** 情形 A 零锁自冲突移除全部受管二进制、元数据（含若存在的 `.agent-hud-gen-invalidated.json`）、可删 `.old`、死进程孤儿 `.upd` 与死 PID `.agent-hud.lock.tmp.*`（允许 `<DataDir>/bin` 仅保留永久 `lifecycle-binary.flock` 与 `agent-hud-publish.flock`，目录实际为空时方尝试删空），第三方替换软链保留并出现在 `steps[].preservedPaths`；情形 B 不报 `resume_target_drift` 续接清完残留并合并保留历史 `affectedPaths`；情形 C1–C7 与 C8a 全部返回 `manual_required`（`target_reinstalled`）且**完整保留重装后的新资产**（C6 同时验证 `purge.cache` 正常续接不报 `resume_target_drift` 且不推断删未冻结 PATH；C8a 直接断言 `.agent-hud-gen-invalidated.json` 已持久记录 `G1` 且绝未覆写并发旧版 `.agent-hud-managed.json`）；情形 C8b 优先返回 `failed`（`ErrUnrecoverablePublishTx`，退 `1`）且完整保留资产、`.old`、`.upd`、`tx` 与卸载日志（直接断言 `G1` 已记录失效且绝未被重新授予）；情形 D 返 `manual_required` 保留二进制与 PATH；情形 E 损坏 `tx` fail-closed 返 `failed` 绝不删 `.old`/`.upd`/tx

#### Scenario: 活跃更新与异常孤立 `update.flock` 两层防护下的 `uninstall --apply --purge-cache`
- **GIVEN** 情形 A：真实 Stage 1 活跃更新持有 `L2 (LOCK_SH) → update.flock (LOCK_EX)`；情形 B：异常进程仅持有 `update.flock (LOCK_EX)` 而未持 `L2`；情形 C：`update.flock` 空闲且存在 `update.json` 与 `update-stage/.stage-*`
- **WHEN** 执行 `agent-hud uninstall --apply --purge-cache --confirm-purge --json`
- **THEN** 情形 A 在 Phase B 域锁阶段立即 fail-closed 返回 `uninstall_in_progress`（退 `1`）并保留日志供 `--resume`；情形 B 在 `purge.cache` Pass 1 检出活跃 `update.flock` fail-closed 返 `failed`（退 `1`）；情形 C 白名单清理 `update.json` 与 `update-stage/.stage-*` 并保留 `update.flock`

---

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`；新增全局 `update` 配置块、`config apply --patch-json` 原生类型与字符串拒收、`EffectiveNetworkPolicy` 门控与工作区防放宽约束）

配置模型、Schema（`schemas/config.schema.json`）、`jsonc/store.go`（`validateAndNormalizeProfileAST` 拦截空对象 `hostOverrides.<h>.update: {}` 与非整数值）、`cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 与字符串分支类型校验）、`DiffProfile`、`ValidateProfile` 与 `EffectiveNetworkPolicy` SHALL 支持顶层 `update.mode`（`"auto"|"notify"|"off"`，默认 `"auto"`）与 `update.checkIntervalHours`（`1..168`，默认 `24`，`config apply --patch-json` 仅接受原生 JSON 整数并拒绝 JSON 字符串 `"48"` 与浮点 `48.5`，保留普通 CLI `--set` 兼容），在全路径（`set`/`unset`/JSON Patch/JSONC 读盘，含空对象 `{}`）禁止 `hostOverrides.<h>.update`，且工作区 `.agent-hud.jsonc` 不得放宽全局 `update.mode`（含全局 `behavior.offline = true`）或缩短全局生效基线 `update.checkIntervalHours`（含默认基线 `24` 与显式全局值，违者剥离并产出 `SecurityWarning`）。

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

`agent-hud doctor` SHALL 在零网络、零写盘前提下输出受管 PATH 接入状态（含精确遮蔽判定、以及存在不可验证 `LockUnknown` `bin/agent-hud.lock`、旧版死锁与未闭合 `.agent-hud-publish-tx.json` 并存或 `.agent-hud-gen-invalidated.json` 损坏时的 `binary.publishLockWarning` 人工恢复指引）与来自 `<CacheDir>/sync-state/update.json` 的 `update` 缓存摘要；`agent-hud doctor --fix` SHALL 以独立 `RepairAction`（`id = "path.symlink"`）调用 `PathConfigurator.RepairManagedSymlinkIfOwned`（仅在 `.agent-hud-path-managed.json` 明确登记且未设 `AGENT_HUD_NO_MODIFY_PATH=1` 且 `stableExists` 为真时修复缺失/断链软链，绝不写 rc/注册表），并在 `orphans.sweep` 中按全局两层无环锁序（仅 `<DataDir>/bin` 已存在时取 `L1b`）经 `paths.SweepReport → app.OrphanSweepReport → RepairService.repairOrphans` 传递 `BinaryBlockReason`/`BinaryBlockMessage` 安全恢复中断的 `.agent-hud-publish-tx.json` 并与 `update.flock`/`bin/agent-hud-publish.flock` 互斥清扫过期的 `<CacheDir>/update-stage/`、死 PID `.agent-hud.lock.tmp.*` 与未锁定 `<DataDir>/bin/.agent-hud.old.*.exe`（遇 `LockUnknown` `bin/agent-hud.lock` 或 `ErrUnrecoverablePublishTx` 绝不强拆，且即便 Cache 域同时清理了过期文件亦优先返回 `status = "failed"` 与脱敏人工核验指引）。

#### Scenario: `doctor` 零网络报告 PATH 遮蔽、不可验证发布锁人工恢复指引与缓存更新状态，`doctor --fix` 仅保守修复已登记断链受管软链、绝不强拆 `LockUnknown` 且不被 Cache 清理掩盖失败
- **GIVEN** 情形 A：`~/.local/bin/agent-hud` 曾在 `.agent-hud-path-managed.json` 中登记为受管软链但被意外删除，且 `<CacheDir>/sync-state/update.json` 记录了最近检查结果；情形 B：`<DataDir>/bin/agent-hud.lock` 残留 0 字节/截断不可解析内容（`LockUnknown`），且同时存在一个可安全清理的过期缓存临时文件
- **WHEN** 先执行 `agent-hud doctor --json` 再执行 `agent-hud doctor --fix --json`
- **THEN** 情形 A 中 `doctor` 零网络且零写盘报告 `binary.managedSymlinkStatus: "missing"` 与 `update` 缓存摘要，`doctor --fix` 执行 `id: "path.symlink"` 重建指向 `<DataDir>/bin/agent-hud` 的受管软链（若未登记、opt-out 或被第三方占据则保守跳过零改 rc）并安全清扫过期暂存与 `.old` 文件；情形 B 中 `doctor` 只读输出 `binary.publishLockWarning` 人工核验恢复指引，`doctor --fix` 安全清扫过期缓存临时文件、保留该锁文件绝不强拆，且 `orphans.sweep` 仍优先返 `status = "failed"`（不被 Cache 清理掩盖为 `"fixed"`）并附脱敏人工恢复指引
