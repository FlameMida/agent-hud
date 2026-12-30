# 轻量存储与 IPC 边界加固设计

## 目标与成功标准

> 原始需求：见 Roadmap [2026-12-30-01-deferred-storage-toctou-and-crash-recovery-hardening.md](../../roadmaps/2026-12-30-01-deferred-storage-toctou-and-crash-recovery-hardening.md)（按 [ADR-0016](../../adr/0016-local-single-user-threat-model-and-fail-closed-storage-boundary.md) 收口并经四轮独立源码复核通过的 7 项轻量加固；用户确认一次性交付全量 7 项，且短 `XDG_RUNTIME_DIR` 默认 POSIX Socket 采用方案 B `d-<hash[:12]>.sock`）。

在零新增持久化事务文件、零新增嵌套锁层级、不削弱 [ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 既有安全下限的前提下，系统性修复单用户本地场景下 7 类真实数据完整性与 IPC 边界缺陷：跨缓存目录 Daemon 串连与陈旧 Socket 误删、周期刷盘停机阻塞或虚报成功收据、宿主共享备份跨目标串用/并发覆盖、卸载日志语义缺失与 `PreservedPaths` 报告偏差、无界读写与状态读错折叠、`jsonc` undo 读错吞并、以及 Pi 包交换崩溃恢复歧义。

**成功标准**：
1. 全部 7 项 Roadmap 需求对应的 Go（`-race` 与 `CGO_ENABLED=0`）及 Pi TS 回归测试 100% 通过，`TestASTArchitectureBoundaries` 与 `go vet ./...` 零告警。
2. 零新增第三方依赖、零新增持久化事务文件、零新增嵌套锁层级、零公开 CLI `--json` Schema 或退出码破坏性变更。
3. 普通用户切换配置目录、多终端并发接线、多 `XDG_CACHE_HOME` 并发启动/升级/卸载、周期刷盘慢盘阻塞、异常超大/损坏文件及 Pi 升级中断时，均满足不误覆盖、不误删除、不误恢复、不虚报成功。

## 非目标

- 不防御同 UID 实时恶意对抗文件系统调包（symlink/硬链接微秒级竞态替换、FIFO 阻塞注入、锁目录篡改），不恢复 `deb7726` 中已裁撤的 `PinnedDir`/`FileIdentity`/`openChildRelativeNoFollowWindows`、`ReceiptRootPin`、`netstat`/`/proc/net/unix`/nonce、三检查点 symlink 自动回滚、`.cleanup-meta.json`/`pi-package.tx.json`/`dep-watch`/`LegacyResumeJournalSaver`。
- 不改动 [ADR-0013](../../adr/0013-cross-platform-managed-path-and-silent-self-update.md) 已批准并落地的锁序、发布事务、卸载四锁与 `os.Root` 固定边界；不改变 `render`/`hook` 恒退 `0` 与热路径零阻塞网络/零 Cobra 约束。
- 不修改 `paths/paths.go` 中超龄 `LockUnknown` 通用令牌锁历史回收逻辑（保留为独立后续项，不扩大本次范围）。

## 关键决策

- **单用户本地威胁模型与 Fail-Closed 边界**：遵循 [ADR-0016](../../adr/0016-local-single-user-threat-model-and-fail-closed-storage-boundary.md)（只读 HUD 展示允许降级；写入覆盖、资产归属、恢复、删除授权、更新提交与关停成功判定遇不可验证状态一律 fail-closed 并保留既有资产与人工恢复指引）。
- **统一有界读取原语（`internal/adapter/outbound/storage/paths`）**：新增 `ReadBoundedRegularFile(path string, maxBytes int64, strictSnapshot bool) ([]byte, error)` 与 `ReadBoundedRegularFileInRoot(root *os.Root, rel string, maxBytes int64, strictSnapshot bool) ([]byte, error)`，哨兵错 `ErrFileTooLarge`、`ErrNotRegularFile`、`ErrFileChangedDuringRead`，域上限常量 `MaxConfigFileBytes = 4 << 20`、`MaxLocaleFileBytes = 2 << 20`、`MaxStateFileBytes = 1 << 20`。打开句柄后 `f.Stat()` 验常规文件与大小，用 `maxBytes+1` 验真实超限；`strictSnapshot=true`（用于写入/备份/恢复与所有权判定入口）额外用 `io.ReadFull` + 1 字节哨兵检测短读与读取期增长，绝不把截断前缀交给解析器。分域上限：`4 MiB`（JSONC、pricing 目录、宿主 settings/hooks/package.json、工作区 `.mcp.json`/`.claude/settings.json`）、`2 MiB`（自定义 i18n）、`1 MiB`（sync/update/quota 状态、`wire-state`、卸载日志、关停收据）。自产文件发布前校验最终序列化字节数不超对应上限（pricing 紧凑目录每模型约 200B，4 MiB 可容纳 >15,000 模型并附边界测试）。
- **轻量错误感知状态读**：`port.SyncStateStore` 新增 `LoadStateChecked(stateKey string) (SyncState, bool, error)`、`port.UpdateStateStore` 新增 `LoadStateChecked() (UpdateState, bool, error)`（保持既有 `LoadState` 供只读路径兼容，写/决策路径改用 `LoadStateChecked`）；`cache.QuotaSnapshotStore` 内部 `loadV2OrSeedV1Checked` 区分 `ENOENT` 与读错/超限/损坏（写路径 `SaveArbitrated` 遇 V2 读错/超限/损坏拒绝覆盖，只读 `Load*` 允许降级）；`paths.Sweeper` 的 `loadActiveJournalReceipts` 读/解析/超限失败时保守保留收据并递增 `IncompleteDomains`；`UpdateService` 关键租约 `SaveState` 失败即中止 Stage 1。
- **`jsonc` undo 统一错误处理**：`Store.Patch` 与 `Store.Save` 统一走 `writeWithUndoRollback`；仅在 `exists == true` 时读取旧 undo，非 `os.ErrNotExist` 错误立即中止写入；主配置写失败回滚 undo 时的写/删错误经 `errors.Join` 一并透传返回。
- **Socket 路径隔离与跨语言 `CacheDirHash` 规范**：
  - 控制字符校验：`paths.ValidateSocketPath(raw string) (string, error)`、`paths.ResolveRuntimeSocketPath(env)` / `ResolveRuntimeSocketPathForOS(goos, uid, env)` 与 TS `validateSocketPath` / `resolveSocketPath` 在 trim 前拒绝 `\x00`–`\x1f` 与 `\x7f`，覆盖全部 4 个入口（Go/TS `AGENT_HUD_SOCKET`、CLI `daemon --socket`、Pi `opts.socketPath`），非法值显式报错绝不静默回落（既有 `paths.RuntimeSocketPath*` 遇非法控制字符返回 `""` fail-closed）。
  - 默认短 `XDG_RUNTIME_DIR` 路径（用户裁决方案 B）：Go `socket.go` 与 TS `client.ts` 在 `XDG_RUNTIME_DIR` 非空时生成 `<trim(rt)>/agent-hud/d-<hash[:12]>.sock`（超 `<96B` 仍回退 `/tmp/ahud-<uid>/d-<hash[:8]>.sock`）；其余 3 条分支（Windows 管道、无 `XDG_RUNTIME_DIR` 时的 `<cacheDir>/daemon.sock`、长路径回退）完全不变。
  - `CacheDirHash` 冻结定义（Go `paths.CacheDirHashForOS(goos, env, cwd)` / `paths.CacheDirHashFromDir(goos, cacheDir, cwd)` 与 TS `resolveCacheDirHash(env, platform, cwd)` 字节级一致并附共享测试向量）：以实际运行缓存目录（`paths.CacheDir` 语义：原始非空 `XDG_CACHE_HOME` 不 `TrimSpace` → Windows `LOCALAPPDATA` → `HOME`/`USERPROFILE` → 仅当 `env==nil` 回退 OS home；缺省为空则返回 `""`）为输入，含控制字符返回 `""`；相对路径按 `cwd` 转为绝对路径；POSIX 执行 `path.Clean`（保留大小写及路径段尾随空格），Windows 将 `/` 转为 `\`、清理 `.`/`..`/多余 `\`（仅保留盘符根尾 `\`）并 ASCII 小写化；最终输出 UTF-8 字节的 64 位小写十六进制 `sha256`。`daemon.Server` 与 `daemon.Controller` 直接对所持 `cacheDir` 计算 `CacheDirHashFromDir`，无需 `internal/app` 依赖 `paths`。
  - 协议与探测扩展：`HelloResponse` 与 `PongResponse` 均新增向后兼容可选字段 `CacheDirHash string`（`json:"cacheDirHash,omitempty"`），`port.DaemonCheck` 新增 `CacheDirHash string`（`json:"-"`）；`Server` 启动收敛与 `Probe` 核对目标 `CacheDirHash`；共享端点（显式 `AGENT_HUD_SOCKET` 或无法证明归属当前 `CacheDir`）的陈旧 Socket 禁止自动删除，改为报错并提示人工清理。
  - 5 类操作 `matched / missing / mismatched` 兼容矩阵：
    1. **全新显式卸载**：仅 `matched` 放行；`missing`/`mismatched` 均在 `onBeforeIPC` 前拒绝并提示手动停止旧 daemon。
    2. **已锁存 `--resume`**：先按原 `(RequestID, InstanceID, PID)` 校验本 `CacheDir` 既有收据（匹配且原 PID 已死即放行）；原实例仍存活需重试时，仅同实例 `(InstanceID, PID)` 且 `matched` 允许生成并先持久化新 `retryReqID` 后重试；`missing`/`mismatched` 均拒绝发新关停 IPC（禁止用替代实例清除旧失败）。
    3. **Go 升级 / `doctor`（`ShutdownIfOutdated`，含 IPC 与旧版 PID fallback）**：仅 `matched` 且满足版本仲裁/对端校验后放行；`missing`/`mismatched` 均拒绝自动关停并提示手动停止旧 daemon。
    4. **Pi 自动升级（`restartOutdatedDaemon`）**：仅 `matched` 且满足版本/能力条件后放行；`missing`/`mismatched` 均拒绝自动关停并提示手动升级。
    5. **Pi 普通连接**：`matched` 放行（保留 `pi_usage_v2` 门禁）；`mismatched` 立即拒绝；`missing` 仅在可证明归属的非共享端点（非显式 `AGENT_HUD_SOCKET`/`opts.socketPath` 且路径隔离于当前 `CacheDir` 或含当前 `CacheDir` 哈希）且满足 `pi_usage_v2` 时允许旧版只读连接，否则拒绝。
- **周期刷盘幂等有界停止**：`CostLedger.StartPeriodicFlush` 保持向后兼容同时新增 `StartPeriodicFlushBounded(ctx, interval) func(timeout time.Duration) error` 与 `ErrPeriodicFlushStopTimeout`（内部 `sync.Once` 仅负责 `cancel()`，每次调用独立以 `select { case <-done: return nil; case <-timer: return ErrPeriodicFlushStopTimeout }` 幂等等待，不因外层 `defer` 二次阻塞）；`daemon.ServerConfig` 新增 `StopPeriodicFlushBounded func(time.Duration) error`（预算 `min(250ms, budget/3)`，纳入总停机窗口，兼容旧 `StopPeriodicFlush` 注入）；`cli/root.go` 外层 `defer` 使用 `250ms` 有界超时；若周期刷盘未在预算内确认退出，写入 `StageErrors` 并将 `DaemonShutdownReceipt` 强制置为 `TimedOut=true`、`OK=false`，同时 `FlushWithContext` 受 `flushMu` 与 `budget` 限制，卸载据此返回 `daemon_flush_unverified` 阻断 Phase B。
- **宿主备份跨目标防覆盖与目标归属（零新锁层、零新事务文件）**：
  - 4 个备份结构（`piWireRecord`、`codexProviderBackup`、`statusLineBackup`、`agyHooksBackup`）新增 `SettingsPath string`（`json:"settingsPath,omitempty"`，`agyHooksBackup` 增 `TargetPath string` `json:"targetPath,omitempty"`），写入规范化目标路径。
  - 在 `wirePi`/`wireCodex`/`wireJSON` 与普通 `unwire*` 中，沿既有锁序在取得 `realTarget.lock`（及 Agy `hooks.lock`）之后、读备份之前，统一获取既有叶锁 `wire-state/<host>.json.lock`（在 `syncManagedSkillLocked` 之前释放），于该叶锁内以 `mergeWireStateUnlocked`/`removeWireStateUnlocked` 原子覆盖“读验旧备份 → 写备份 → 写主配置 → 更新 `wire-state` → 失败回滚”，彻底消除异目标并发首次接线与回滚互相覆盖（`wire-state/<host>.json.lock` 始终为锁图汇点，数学上无死锁环）。
  - 接线继承、恢复、消费 `wire-state`（含 `pi_settings.go` 消费 `wsRec.PiPackageSource`）及 `FinalizeHostUninstall` 删除固定备份前，核对记录路径与当前规范目标一致；遇目标失配、旧备份不可读/JSON 损坏或缺少目标路径且无法证明归属的历史备份时，fail-closed 中止破坏性操作、原样保留备份并输出可执行人工恢复指引。
- **卸载日志纯函数语义校验与 `PreservedPaths` 全路径校正**：
  - `port.ValidateUninstallJournal(j port.UninstallJournal, requireDaemonStep bool) error`（位于 `internal/port`，严守六边形边界供 `paths/uninstall_cleaner.go` 与 `app/uninstall_service.go` 共同调用；`LoadJournal` 传 `requireDaemonStep=false`，`UninstallService.Plan`/`runPreCheck` 传 `s.daemonCtrl != nil`）校验：`SchemaVersion == 1`、`RunID` 非空、宿主集合法无重、步骤集合与 `buildInitialJournalSteps` 的 `(ID, Phase, Target)` 精确一一对应（无缺失/重复/伪装步骤，且 `requireDaemonStep=true` 时必需 `daemon.shutdown` 步骤）、各步骤 `Status` 合法、`BinaryRemoved => BinaryDeleteAttempted`、`UnresolvedFlushFailure` 与有效 16–64 hex `ShutdownRequestID` / 非空 `DaemonInstanceID` / `DaemonInstancePID > 0` 组合合法。
  - `UninstallService` Finalize 阶段合并而非丢弃二次 `data_residuals` 返回值与 `RemoveShutdownReceipt` 错误；维护已追踪的暂时保护路径列表（延迟备份 + 关停收据），仅在确认已删或确认不存在后从 `PreservedPaths` 剔除，删除失败则保留路径并记录异常；成功报告、Finalize/删日志失败报告与 `--resume` 复验已完成步骤的已追踪保护路径共用同一校正函数 `reconcilePreservedPaths`。
- **Pi 内嵌包交换中断歧义拒绝**：`settings/pi_extract.go` 在活动 `pi-package` 缺失时扫描全部 `pi-package.prev` 与 `pi-package.prev-*` 候选目录：多于 1 个候选时 fail-closed 保留全部目录并返回含路径的人工恢复指引；仅 1 个候选时须先校验其包含有效受管 `.manifest.json` 与核心文件摘要（或合法受管目录结构）方可自动恢复；激活失败回滚重命名与清理错误显式拼接返回，不再静默忽略。

## ADDED Requirements

### Requirement: 统一有界读取与写侧容量守卫
存储与配置适配层读取受管配置文件、状态文件、宿主配置、词典、卸载日志与关停收据时 SHALL 使用带常规文件校验与 `maxBytes+1` 溢出检测的有界读取原语（并在写入/备份/恢复入口额外检测短读与读取期增长），超限或非普通文件时 SHALL 返回明确错误且绝不将截断内容交给解析器；自产状态文件发布前 SHALL 校验最终序列化字节数不超对应上限。

#### Scenario: 超过上限的 JSONC 配置不被截断解析或按空配置重建
- **GIVEN** 全局 `config.jsonc` 以合法 JSON 对象开头，尾部填充空白/注释使文件总大小为 `4 MiB + 1` 字节
- **WHEN** 调用 `jsonc.Store.LoadEffective` 或 `Patch`
- **THEN** 返回包含超限原因的错误，不解析前缀，也不覆盖或按空配置重建原文件

#### Scenario: 同步与更新与配额状态文件超限或损坏时写决策拒绝覆盖
- **GIVEN** `update.json`、`sync-state/*.json` 或 `quota-snapshot-v2-*.json` 超过 `1 MiB` 或 JSON 损坏（且可能存在旧版 `quota-snapshot-v1` 文件）
- **WHEN** 执行 `UpdateService`、`SyncService` 或 `QuotaSnapshotStore.SaveArbitrated` 的写决策路径
- **THEN** `LoadStateChecked` / V2 检查返回非空错误，写路径 fail-closed 拒绝覆写既有状态，且配额写路径不将损坏 V2 回退为 V1 迁移种子或空快照覆盖；而只读 HUD 展示路径可按既有契约降级

#### Scenario: `sweeper` 读卸载日志失败不误删受保护收据
- **GIVEN** `<DataDir>/uninstall-journal.json` 超出 `1 MiB` 或不可读，且 `<CacheDir>` 存在孤立关停收据
- **WHEN** 运行 `paths.SweepOrphans`
- **THEN** `loadActiveJournalReceipts` 返回错误并使本次清理保守保留收据文件且递增 `IncompleteDomains`，绝不按“无受保护收据”直接删除

### Requirement: 跨语言 `CacheDirHash` 握手校验与全路径兼容控制
伴生 Daemon 在 `hello_ok` 与 `pong` 中 SHALL 携带按实际 `CacheDir` 规范化计算的 64 位小写十六进制 `cacheDirHash`，Go 与 Pi TS 客户端 SHALL 按五类操作矩阵严格执行 `matched / missing / mismatched` 策略，并在共享端点无法证明归属时拒绝自动删除陈旧 Socket。

#### Scenario: 全新显式卸载拒绝缺失或失配 `CacheDirHash` 的旧版或异缓存 Daemon
- **GIVEN** 显式 `AGENT_HUD_SOCKET` 指向一个运行在 CacheDir A 的 Daemon（无论返回不同 `cacheDirHash` 还是旧版缺失该字段）
- **WHEN** 用户在 CacheDir B 执行首次 `uninstall --apply`
- **THEN** 在调用 `onBeforeIPC` 写入锁存日志之前即拒绝关停并返回手动停止提示，不污染 CacheDir B 的卸载日志，也不关停 CacheDir A 的 Daemon

#### Scenario: 已锁存 `--resume` 允许同实例匹配重试并拒绝失配或缺失归属的二次关停
- **GIVEN** 卸载日志已锁存 `(RequestID, InstanceID, PID)` 且原实例仍在运行
- **WHEN** 执行 `uninstall --apply --resume` 时，对端为同 `(InstanceID, PID)` 且 `cacheDirHash` 匹配，对比对端 `cacheDirHash` 缺失或失配
- **THEN** 匹配时按既有契约先持久化新 `retryReqID` 再完成关停收据验证；缺失或失配时拒绝发送新关停 IPC 且保留未解决失败状态

#### Scenario: 升级、doctor 与 Pi 自动升级拒绝关停缺失或失配 `CacheDirHash` 的 Daemon
- **GIVEN** 共享端点运行着更旧版本但 `cacheDirHash` 缺失或属于另一 `CacheDir` 的 Daemon
- **WHEN** 执行 `ShutdownIfOutdated`（含 IPC 与旧版 PID fallback）或 Pi `restartOutdatedDaemon`
- **THEN** 拒绝发送 `shutdown` IPC 或系统信号，返回明确的手动升级/停止指引

#### Scenario: 共享端点陈旧 Socket 归属不可证明时禁止自动删除
- **GIVEN** 显式 `AGENT_HUD_SOCKET` 指向一个连接被拒的陈旧 Unix Socket（路径不在当前 `CacheDir` 内且不含当前 `CacheDir` 哈希）
- **WHEN** Daemon 启动或执行 `Shutdown` / `ShutdownIfOutdated`
- **THEN** 拒绝自动 `unlink` 该 Socket 并返回需要人工清理的错误

### Requirement: 宿主共享备份跨目标并发互斥与目标归属校验
宿主备份记录（Pi/Codex/Claude/Agy）SHALL 持久化规范化目标路径，并在既有最内层叶锁 `wire-state/<host>.json.lock` 内完成“备份校验→写备份→写宿主配置→更新 `wire-state`→失败回滚”，遇目标失配、损坏旧备份或历史无归属备份时 SHALL fail-closed 保留备份并输出人工恢复指引。

#### Scenario: 同 `DataDir` 异目标并发首次接线不互相覆盖或误删对方备份
- **GIVEN** 两个并发进程共享同一 `DataDir`，分别设置 `PI_CODING_AGENT_DIR=A` 与 `PI_CODING_AGENT_DIR=B` 首次执行 `wire("pi")`（含其中一方写配置失败触发回滚的变体）
- **WHEN** 两者同时竞争接线
- **THEN** 经 `wire-state/pi.json.lock` 串行化：先完成方发布绑定其路径的备份；后进入方检测到目标失配立即 fail-closed 保留先完成方备份；且若先进入方写配置失败回滚，绝不删除另一方已发布的有效备份

#### Scenario: 切换配置目录后卸载或 Finalize 不误用或误删他目标备份
- **GIVEN** 目录 A 已在 `<DataDir>/backups/pi-wire.json` 与 `<DataDir>/wire-state/pi.json` 留下绑定 A 的记录
- **WHEN** 用户切换至 `PI_CODING_AGENT_DIR=B` 执行 `unwire`/`UnwireForUninstall`/`FinalizeHostUninstall`
- **THEN** 因目标路径不匹配（或消费 `wire-state` 目标不匹配）而拒绝将 A 的原始条目恢复到 B，并原样保留 A 的备份文件与输出人工指引

### Requirement: 卸载日志纯函数语义一致性校验
加载与恢复 `<DataDir>/uninstall-journal.json` 时 SHALL 执行纯函数语义校验，核验 `ID / Phase / Target` 精确映射、`buildInitialJournalSteps` 完整步骤集合、必需的 `daemon.shutdown` 步骤、状态与检查点不变量及锁存关停字段组合合法性，任一项不满足即拒绝恢复。

#### Scenario: 伪装或缺失步骤与损坏检查点的卸载日志在恢复前被拒绝
- **GIVEN** `uninstall-journal.json` JSON 合法且 `schemaVersion=1`、`runId` 非空，但存在以下任一异常：步骤集为空、`daemon.shutdown` 步骤被改名或缺失、`BinaryRemoved=true` 但 `BinaryDeleteAttempted=false`、或 `UnresolvedFlushFailure=true` 却缺少合法 `ShutdownRequestID`/`DaemonInstanceID`/`DaemonInstancePID`
- **WHEN** 调用 `UninstallService.Plan` 或 `Apply(..., Resume: true)`
- **THEN** 拒绝进入执行或 Finalize，保留磁盘原样并返回明确日志不一致错误与人工恢复指引

### Requirement: Pi 内嵌包交换中断歧义拒绝与错误可见性
`EnsureEmbeddedPiPackage` 在活动 `pi-package` 目录缺失时 SHALL 扫描全部 `pi-package.prev` 与 `pi-package.prev-*` 候选备份目录，存在多个候选时 SHALL 拒绝自动选择并保留全部目录输出人工恢复指引；单一候选恢复前 SHALL 校验其为有效受管包；激活失败后的回滚重命名错 SHALL 显式上报。

#### Scenario: 活动目录缺失且存在多个 `.prev*` 候选时不盲目恢复旧目录
- **GIVEN** `<DataDir>/pi-package` 不存在，同时存在留有用户文件的 `pi-package.prev` 与上次中断交换生成的 `pi-package.prev-1700000000`
- **WHEN** 调用 `EnsureEmbeddedPiPackage`
- **THEN** 返回错误并列出待人工确认的候选目录路径，不重命名也不删除任何候选目录

## MODIFIED Requirements

### Requirement: 跨平台默认 Socket 路径与控制字符拒绝（修订短 `XDG_RUNTIME_DIR` 命名与 4 入口原始值校验）
POSIX 在 `XDG_RUNTIME_DIR` 非空时 SHALL 生成 `<XDG_RUNTIME_DIR>/agent-hud/d-<hash[:12]>.sock`（超 96 字节仍回退 `/tmp/ahud-<uid>/d-<hash[:8]>.sock`），使全部 4 条默认路径分支均按 `CacheDir` 隔离；全部 4 处显式 Socket 路径入口（Go/TS `AGENT_HUD_SOCKET`、CLI `daemon --socket`、Pi `opts.socketPath`）在 trim 前 SHALL 拒绝 ASCII 控制字符（`\x00`–`\x1f`、`\x7f`）并显式报错而非静默回落默认端点。

#### Scenario: 同 `XDG_RUNTIME_DIR` 不同 `XDG_CACHE_HOME` 生成独立 Socket 路径且 Go/TS 字节一致
- **GIVEN** `XDG_RUNTIME_DIR=/run/user/1000`，两组环境分别设置 `XDG_CACHE_HOME=/tmp/c1` 与 `XDG_CACHE_HOME=/tmp/c2`
- **WHEN** 分别调用 Go `paths.ResolveRuntimeSocketPathForOS` 与 Pi TS `resolveSocketPath`
- **THEN** 两者均生成不同的 `/run/user/1000/agent-hud/d-<hash[:12]>.sock`，且 Go 与 TS 输出逐字节一致

#### Scenario: 任意入口含原始 ASCII 控制字符时显式报错且不回落默认端点
- **GIVEN** `AGENT_HUD_SOCKET`、`daemon --socket` 或 Pi `opts.socketPath` 包含 `\n`、`\r`、`\t` 或 `\x00`
- **WHEN** 解析或构造 Socket 路径
- **THEN** 返回显式非法路径错误（CLI 退出非 0，Pi 拒绝连接），绝不静默回退到默认 Socket

### Requirement: Daemon 周期刷盘有界停止与可信关停收据（修订停机第 1 步与 CLI 外层 `defer`）
`daemon.Server` 停机第 1 步与 CLI 外层 `defer` 调用周期刷盘停止时 SHALL 采用幂等、有界等待（纳入整体关停预算）；若周期刷盘未能在预算内确认退出，SHALL 将超时纳入 `ShutdownReport` 与持久化 `DaemonShutdownReceipt` 并强制 `OK=false`，使显式卸载返回 `daemon_flush_unverified` 并阻断破坏性 Phase B 清理。

#### Scenario: 周期刷盘在慢盘上阻塞时 Server 与 CLI 均有界退出且收据强制 `OK=false`
- **GIVEN** 注入阻塞超过停止预算的周期刷盘操作并触发显式卸载关停
- **WHEN** `daemon.Server.Run` 执行停机并退回到 `cli/root.go` 外层 `defer`
- **THEN** Server 与 CLI 均在总预算内返回（外层 `defer` 不二次阻塞），落盘收据为 `OK=false`、`TimedOut=true`，卸载返回 `daemon_flush_unverified` 阻断 Phase B 且后续 `--resume` 不能以替代实例清除失败

### Requirement: `jsonc` undo 备份读错与回滚错误处理（修订 `Store.Save` 与 `Store.Patch`）
`jsonc.Store` 仅在目标配置已存在时读取旧 undo 备份，读取遇非 `os.ErrNotExist` 错误时 SHALL 中止本次写入；若主配置写入失败触发 undo 回滚，回滚写/删失败 SHALL 一并透传返回。

#### Scenario: 旧 undo 备份不可读时拒绝覆盖配置且不误删原备份
- **GIVEN** `config.jsonc` 与 `config.jsonc.undo` 均已存在，但 `config.jsonc.undo` 不可读（或超限）
- **WHEN** 调用 `Store.Save` 或 `Store.Patch` 修改配置
- **THEN** 操作立即返回包含 undo 读错的错误，不修改 `config.jsonc` 且不删除原有 `config.jsonc.undo`

### Requirement: 卸载报告 `PreservedPaths` 成功、失败与恢复全路径一致性（修订 `UninstallService` Finalize 与 `--resume`）
`UninstallReport.Steps[].PreservedPaths` SHALL 反映报告生成时刻仍真实保留的已知追踪路径（含延迟宿主备份与关停收据），仅在确认已删或确认不存在后剔除；Finalize 阶段 SHALL 合并二次 `data_residuals` 返回值与 `RemoveShutdownReceipt` 错误，成功、失败与 `--resume` 报告均执行一致的路径校正。

#### Scenario: 延迟备份与关停收据成功删除后不残留在最终 `PreservedPaths` 且删除失败时保留并报异常
- **GIVEN** Phase B 暂保 `backups/pi-wire.json` 与 `daemon-shutdown-receipt-<rid>.json`
- **WHEN** Finalize 成功删除两者（对比 Finalize 中途删除失败或移除日志失败后执行 `--resume`）
- **THEN** 成功时最终报告 `PreservedPaths` 不包含已删文件；删除失败时未删路径仍保留在 `PreservedPaths` 且错误不被吞掉；`--resume` 跳过已完成 Phase B 步骤后仍复验并校正已追踪的暂时保护路径
