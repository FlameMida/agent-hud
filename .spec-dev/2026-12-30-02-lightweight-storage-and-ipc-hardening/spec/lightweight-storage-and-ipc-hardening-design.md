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

### 1. 统一有界读写原语、symlink 语义与全文件容量矩阵（`#1`）

- **原语与哨兵错（`internal/adapter/outbound/storage/paths/bounded_read.go`）**：
  - `type BoundedReadOptions struct { MaxBytes int64; StrictSnapshot bool; RejectSymlink bool }`
  - `func ReadBoundedRegularFile(path string, opts BoundedReadOptions) ([]byte, error)`
  - `func ReadBoundedRegularFileInRoot(root *os.Root, rel string, opts BoundedReadOptions) ([]byte, error)`
  - 哨兵错：`ErrFileTooLarge`、`ErrNotRegularFile`、`ErrFileChangedDuringRead`、`ErrSymlinkRejected`；上限常量：`MaxConfigFileBytes = 4 << 20`、`MaxLocaleFileBytes = 2 << 20`、`MaxStateFileBytes = 1 << 20`。
  - 语义：`RejectSymlink=true` 时先做 `Lstat`（或 `root.Lstat`）拒绝符号链接；打开句柄后 `f.Stat()` 拒绝非普通文件（`ErrNotRegularFile`）与 `sz > MaxBytes`（`ErrFileTooLarge`，含空文件 + `MaxBytes==0` 合法返回空切片）；`StrictSnapshot=true` 使用 `io.ReadFull(f, make([]byte, sz))` + 1 字节哨兵检测短读、读取期增长（超上限返 `ErrFileTooLarge`，否则返 `ErrFileChangedDuringRead`）及哨兵非 EOF 读错；`StrictSnapshot=false` 使用 `io.ReadAll(io.LimitReader(f, MaxBytes+1))`，超限时返 `ErrFileTooLarge`；**绝不将截断前缀交给解析器**。
- **对称文件类型 — 上限 — 读/写入口 — 严格/symlink 矩阵**（自产文件均在原子发布前以最终序列化字节含缩进与尾换行校验上限；先完成可提前序列化的写前校验再做首次破坏性修改）：

| 文件类型 | 上限 | 读入口 | 写入口 | 严格快照 | RejectSymlink |
|---|---|---|---|---|---|
| JSONC 配置与 undo（`config.jsonc`/`config.undo.jsonc`/`.agent-hud.jsonc`/`.agent-hud.undo.jsonc`） | `4 MiB` | `jsonc/store.go`（含 `RestoreCorruptFromUndo`） | `jsonc/{store,patch}.go`（`SaveDraft`/`Set`/`Unset`/`Reset`/`ApplyPatch`） | 是 | 否（沿用规范化用户路径） |
| 自定义 i18n 词典 | `2 MiB` | `i18n/translator.go` | 只读外部文件 | 否 | 否 |
| 定价目录 `pricing-catalog.json` | `4 MiB`（以 `json.Marshal(cat)` 实测：2,000 个 80 字节长 ID 且填满全部 13 个 `ModelPrice` 字段的样本实测约 0.8–1.0 MiB，距 `4 MiB` 留足 >3× 余量，测试记录实际字节数并验精确上限与 `+1B`） | `pricing/catalog_store.go` | `pricing/catalog_store.go` | 写前/非热路径是；热路径 `Load` 否 | 是 |
| 同步/更新状态 `sync-state/*.json`、`update.json` | `1 MiB` | `sync/state_store.go`、`update/state_store.go`、`paths/sweeper.go`（`os.Root`） | `sync/state_store.go`、`update/state_store.go` | 写决策/清扫保护是；只读 `LoadState` 否 | 是 |
| 配额快照 `quota-snapshot*.json` | `1 MiB` | `cache/quota_snapshot.go` | `cache/quota_snapshot.go` | `SaveArbitrated` 是；只读 `Load*` 否 | 是 |
| 用户宿主 settings/hooks、用户非受管 `package.json` 与工作区只读配置 | `4 MiB` | `settings/{json,codex,pi,hooks,skills,uninstall_host}.go`、`host/{pi,claude}/*`、`collector/workspace/collector.go` | `settings/{json,codex,pi,hooks}.go`（最终 `MarshalIndent`+`\n`） | 写/恢复/归属判定是；只读采集否 | 否（保留用户合法配置 symlink 规范化） |
| 固定宿主备份 `backups/<host>-*.json` | `4 MiB`（与源宿主配置对称，防合法备份自拒） | `settings/{pi,codex,json,hooks,uninstall_host}.go` | `settings/{pi,codex,json,hooks}.go` | 是 | 是 |
| `wire-state/<host>.json` | `1 MiB` | `settings/wire_state.go` | `settings/wire_state.go`（`writeWireStateUnlocked`） | 是 | 是 |
| 受管 `SKILL.md`（独立受管与 Pi 内嵌统一）与 Pi `.manifest.json` | `1 MiB` | `settings/skills_settings.go`、`settings/pi_extract.go`、`paths/manifest_leaf.go`（`os.Root`） | 内嵌源写盘（校验尺寸） | 是 | 是 |
| 受管 Pi 包内其他资产文件（含受管 `pi-package/package.json`） | `4 MiB`（其中 `skills/agent-hud/SKILL.md` 统一按上行 `1 MiB`） | `settings/pi_extract.go`、`paths/manifest_leaf.go`（`os.Root`） | 内嵌源写盘（校验尺寸） | 是 | 是 |
| 卸载日志 `uninstall-journal.json` | `1 MiB` | `paths/uninstall_cleaner.go`、`paths/sweeper.go`（均保持 `os.Root`） | `paths/uninstall_cleaner.go`（`SaveJournal` 写前校验，超限保留旧有效日志） | 是 | 是 |
| 关停收据 `daemon-shutdown-receipt-*.json` / `daemon-last-shutdown.json` | `1 MiB` | `daemon/shutdown.go` | `daemon/server.go`（`writeShutdownReceiptAtomic` 写前校验） | 是 | 是 |

- **错误感知状态读与写决策闭环**：
  - `port.SyncStateStore` 新增 `LoadStateChecked(stateKey string) (SyncState, bool, error)`，`port.UpdateStateStore` 新增 `LoadStateChecked() (UpdateState, bool, error)`（保留既有 `LoadState` 供只读路径）；`port.ArchiveDownloadRequest.OnMirrorAttempt` 修订为 `func() error` 使租约续期失败立即可中止下载。
  - `app/sync_service.go`（`syncPricing`、`syncAgyQuota`）：
    - 在锁内对本次涉及的全部去重写入键（`quota-agy-last`、`quota-<scope>`，以及 fetch 成功后 `quota-<resolvedScope>` 与 fetch 失败路径新产生的 `quota-<res.ScopeKey>`）均先执行 `LoadStateChecked`；
    - `pricing/catalog_store.go`、`cache/quota_snapshot.go`、`sync/state_store.go` 在显式同步调用中遇到无法落盘（空目录、L2 卸载排他锁竞争返 `ErrUninstallInProgress` 或磁盘/超限写错）时明确返回非 `nil` 错误（不再静默返回 `nil` 伪装已落盘；热路径非阻塞写继续保持 0ms 降级语义）；
    - `SyncService` 捕获 `arb.SaveArbitrated`、`quotaStore.Save`、`catalogStore.Save` 与每次 `stateStore.SaveState` 错误；若任意关键持久化失败（含多键中第一键已原子落盘、第二键写失败的部分失败），服务层一律立即返回 `Status: "failed"` 并停止写入后续成功状态——**明确不承诺跨文件回滚已完成的单文件原子写入**（ADR-0016 零跨文件事务边界），但服务返回结果绝不虚报 `updated`。
  - `app/update_service.go` 覆盖全部真实状态写入路径（含 `update/state_store.go:177-180` 空目录显式返错不静默 `nil`）并明确阶段语义：
    1. **提交前 Stage 1**（初始加载、后台禁用 `371`、`recordBgIneligible` `400`、`failStage1` `471`、`up_to_date` `500`、`update_available` `521`、首次写 `PendingAttempt`、下载前与各镜像 `OnMirrorAttempt` 续租、提交前续租）：均走 `LoadStateChecked` 并检查 `SaveState` 返回值，提交前关键写失败不得虚报保存成功，租约写失败经 `failStage1` 中止且保留原始持久化错误不被覆盖；
    2. **Stage 2 验证与早退清理**（`VerifyAttempt`、`cleanupEarlyStage2Failure` `802`）：`VerifyAttempt` 读到损坏/超限 `update.json` 必须返回非空 `error`（令 `CommitStagedBinary` 走 `verify_attempt_failed` 而非折成 `false, nil` 的 `attempt_superseded` 跳过）；清理阶段遇损坏不覆写原状态、不掩盖原始提交错误；
    3. **提交后 `OnCommitted`（`623`）与 `persistPostApplyWarnings`（`730-743`）**：二进制已提交不可回滚，保留已提交二进制真实结果，状态读错/写错记录至 `PostCommitWarnings`（不以零值覆盖损坏 `update.json`）；
    4. **前台检查 `runForegroundCheck`（`864-890`）**：走 `LoadStateChecked`，遇 `update.json` 损坏/超限或 `SaveState` 失败不以零值覆写原文件，并显式返回失败/告警。
  - `cache/quota_snapshot.go` 内部 `loadV2OrSeedV1Checked` 在 V2 读错/超限/JSON 损坏时返回非空错误，使 `SaveArbitrated` 拒绝覆盖且不回落 V1 迁移种子或空快照；只读 `Load*` 继续允许降级。
  - `paths/sweeper.go` 的 `loadActivePendingAttemptStageFiles` 与 `loadActiveJournalReceipts` 均保留 `os.Root` 并返回 `(map[string]struct{}, error)`：遇不可读/超限/损坏或数据域锁未获时跳过对应保护范围（如 `update-stage/`）并递增 `IncompleteDomains`（不新增收据删除规则）。
- **`jsonc` undo 统一错误处理（`#2`）**：`Store.SaveDraft`、`Store.Set`、`Store.Unset`、`Store.Reset` 与 `Store.ApplyPatch` 统一走 `writeWithUndoRollback`；仅 `exists == true` 时读取旧 undo（`config.undo.jsonc` / `.agent-hud.undo.jsonc`），非 `os.ErrNotExist` 立即中止写入；主写失败回滚 undo（含 `!hadPrevUndo` 删除新 undo 失败）经 `errors.Join` 透传；`LoadEffective` 在主配置超限且存在合法 undo 触发 `ErrConfigRecoveredFromUndo` 时使用 `%w` 保留 `ErrFileTooLarge` 错误链；`RestoreCorruptFromUndo` 同步使用 `4 MiB` 严格有界读取。

### 2. Socket 路径隔离、全链路错误前置阻断、跨语言 `CacheDirHash` 与 5 类兼容策略（`#3`）

- **明确区分两套哈希与 `< 96` / `>= 96` 精确阈值**：
  1. **端点路径哈希（Endpoint Hash）**：延续既有 `socket.go` `cacheDirForOS` 公式——Windows 命名管道 `\\.\pipe\agent-hud-<hash[:12]>`、无 `XDG_RUNTIME_DIR` 时的 `<cacheDir>/daemon.sock`、及 POSIX 候选路径 **达到或超过 96 UTF-8 字节（`len >= 96`）** 时的 `/tmp/ahud-<uid>/d-<hash[:8]>.sock` **100% 不变**；仅短 `XDG_RUNTIME_DIR`（方案 B）改为 `<trim(rt)>/agent-hud/d-<hash[:12]>.sock`（同样在 `len >= 96` UTF-8 字节时回退）。
  2. **握手身份哈希（`CacheDirHash`）**：严格以实际运行缓存目录（`paths.CacheDirForOS(goos, env)`：原始非空 `XDG_CACHE_HOME` 保尾随空格 → Windows `LOCALAPPDATA` → `HOME`/`USERPROFILE` → 仅当 `env==nil` 回退 OS home；缺省返 `""`）为输入；含控制字符返 `""`；相对路径按 `cwd` 转绝对路径（`cwd` 不可解析或 Windows 盘符相对路径如 `C:foo` 返 `""`）；POSIX `path.Clean`（保大小写与尾随空格），Windows 将 `/` 转 `\`、保留 UNC `\\server\share` 前缀并清理 `.`/`..`/多余 `\`（仅保留盘符根尾 `\`）且 ASCII 小写化；最终输出 UTF-8 的 64 位小写十六进制 `sha256`（Go `paths.CacheDirHashFromDir`/`CacheDirHashForOS` 与 TS `normalizeCacheDirForHash`/`resolveCacheDirHash` 字节级一致，附 95/96/97B、多字节 UTF-8、相对路径、尾随空格、Windows 大小写/UNC/盘符相对、空值的共享测试向量）。
- **控制字符校验与全破坏性入口前置阻断**：
  - `paths.ValidateSocketPath(raw string) (string, error)`、`paths.ResolveRuntimeSocketTarget(env)` / `ResolveRuntimeSocketTargetForOS(goos, uid, env, cwd) (ResolvedSocketTarget, error)`（`type ResolvedSocketTarget struct { Path string; Explicit bool; Isolated bool }`）与 TS `validateSocketPath` / `resolveSocketPath` 在 trim 前拒绝 `\x00`–`\x1f` 与 `\x7f`，覆盖全部 4 入口（Go/TS `AGENT_HUD_SOCKET`、CLI `daemon --socket`、Pi `opts.socketPath`）。
  - **破坏性入口前置拦截（零副作用）**：
    - **`daemon` 快速入口（`cli.Run` `case "daemon"` 与 `runDaemon`）**：在调用 `newFastRenderRunner(..., true)`（即在启动 `SweepOrphans`）**之前**即校验 `--socket` 与 `AGENT_HUD_SOCKET`，非法立即返回退出码 `2`（零清扫、零锁创建）；
    - **`doctor --fix`（`cli/root.go` / `RepairService`）**：在进入 `RepairService.Repair` 修改孤儿文件、PATH、配置或宿主**之前**即检查 `sockErr != nil`，非法直接返回失败报告与非 0 退出码（零磁盘修改）；
    - **只读 `doctor`**：保持既有非阻断诊断契约（`DaemonCheck.Warning = sockErr.Error()`，不改退出码 `0`）；
    - **`uninstall --plan` / `uninstall --apply`**：`UninstallCleaner.ResolveBaseTargets()` 调用 `ResolveRuntimeSocketTarget(c.env)` 并将错误写入 `port.UninstallJournalTargets.SocketPathError`（`json:"-"`，保持 `internal/app` 零 `paths` 依赖）；`Plan` 写入 `BlockingReasons`，`Apply` 在建日志和任何宿主变更前返 `invalid_socket_path`（退出 `2`）；`daemon.NewControllerWithTarget(target, cacheDir, sockErr)` 遇 `sockErr != nil` 使 `Shutdown` 与 `ShutdownIfOutdated` 立即返 `failed/invalid_socket_path`（绝不返 `not_running`/`skipped`）；
    - **`render` / `hook` 热路径**：保持恒退出 `0` 不受影响。
- **区分“默认生成”与“归属已证明（`Isolated`）”、贯通 Pi `explicitSocket` 与 `waitForDaemonExit`**：
  - `ResolvedSocketTarget.Isolated` 仅在以下两种情况为 `true`：① 默认生成路径 **且** 实际运行 `CacheDir`（规范化后）与端点哈希所用的 `endpointCacheDir` 完全一致（例如 `XDG_CACHE_HOME` 无首尾空白分歧且为绝对路径，避免 `/tmp/cache` 与 `/tmp/cache ` 误判为彼此隔离）；② 显式路径的规范父目录位于当前规范 `CacheDir` 之内（兼容缓存内 `stale.sock`）。其余情形（显式共享端点、或 `CacheDir` 与端点哈希存在空白/相对路径分歧）一律 `Isolated=false`。
  - `Isolated` 与 `CacheDirHash` 贯通全部 5 处探测与控制路径：Server 首次 `Probe`（及随后的陈旧 Socket 清理）、Server listen 失败后的只读重试 `Probe`（仅做同 `CacheDirHash` 并发启动收敛核对，不新增删除动作）、`Controller.Shutdown`、`ShutdownIfOutdated`、以及 `daemon/shutdown.go` 的 `waitForDaemonExit(ctx, sock, lockDir, isolated)`（凡涉及删除陈旧 Socket 的路径在 `!isolated` 时均禁止自动 `unlink` 并提示人工清理）。
  - Pi TS `client.ts` 保留既有字符串字段 `explicitSocket: string | undefined`（来自 `opts.socketPath` 供 `spawnDetachedDaemon` 传递 `--socket`）与最终验证后的 `socketPath: string`，新增独立布尔字段 `hasExplicitSocket = Boolean(this.explicitSocket || env.AGENT_HUD_SOCKET)` 贯通至 `performHandshake`（覆盖构造参数、环境变量及两者并存优先级：`opts.socketPath` 优先于 `AGENT_HUD_SOCKET`）。
- **方案 B 旧端点与历史卸载日志过渡策略**：新启动只用新默认端点；升级前旧日志冻结 `<rt>/agent-hud/daemon.sock` 时，保留 `diffUninstallTargets` 的 `socketPath` 漂移检查（fail-closed）并输出可执行指引（传 `AGENT_HUD_SOCKET=<frozen legacy path>` 沿原环境恢复或手动停止旧 daemon）；`uninstall_cleaner.go` 继续仅清理 `CacheDir` 内旧 `daemon.sock`，绝不通配删除 `XDG_RUNTIME_DIR` 中的 `d-*.sock`。
- **5 类操作 `matched / missing / mismatched` 兼容矩阵**（`HelloResponse` 与 `PongResponse` 增可选 `cacheDirHash`，`port.DaemonCheck` 与 `port.DaemonTargetInfo` 增 `CacheDirHash` `json:"-"`；Pi 端统一在 `performHandshake` 校验覆盖首次连接与 spawn 后连接）：
  1. **全新显式卸载**：仅 `matched` 放行；`missing`/`mismatched` 均在 `onBeforeIPC` 前拒绝并提示手动停止旧 daemon。
  2. **已锁存 `--resume`**：先按原 `(RequestID, InstanceID, PID)` 核验本 `CacheDir` 既有可信收据（匹配且原 PID 已死即放行）；原实例仍存活需重试时，仅同实例 `(InstanceID, PID)` 且 `matched` 允许先持久化新 `retryReqID` 后重试；`missing`/`mismatched` 拒绝发新关停请求（绝不以替代实例清除旧失败）。
  3. **Go 升级 / `doctor`（`ShutdownIfOutdated`，含 IPC 与旧版 PID fallback）**：仅 `matched` 且满足版本仲裁/对端校验后放行；`missing`/`mismatched` 均拒绝自动关停并提示手动停止旧 daemon。
  4. **Pi 自动升级（`restartOutdatedDaemon`）**：仅 `matched` 且满足版本/能力条件后放行；`missing`/`mismatched` 均拒绝自动关停并提示手动升级。
  5. **Pi 普通连接（首次与 spawn 后）**：`matched` 放行（保 `pi_usage_v2` 门禁）；`mismatched` 立即拒绝；`missing` 仅在 `!hasExplicitSocket && isCacheIsolatedSocketPath(...)` 且具备 `pi_usage_v2` 能力时允许旧版渲染兼容连接（不触发自动关停升级），否则拒绝。

### 3. 周期刷盘幂等有界停止与可信失败收据（`#4`）

- `CostLedger.StartPeriodicFlushBounded(ctx, interval) func(timeout time.Duration) error`（哨兵错 `ErrPeriodicFlushStopTimeout`，原 `StartPeriodicFlush` 保持向后兼容）：内部 `cancelOnce.Do(cancel)` 触发取消，每次调用以 `timeout` 独立等待 `<-done`（`timeout <= 0` 非阻塞轮询）。
- `daemon.Server.Run` 停机预算与顺序（**Step 1 前**读取 `shutdownRequestID` 确定 `totalBudget`——空闲/信号 `450ms`、显式卸载 `1500ms`，记录 `teardownStart := time.Now()`）：
  - **Step 1（周期刷盘停止）**：优先调用 `StopPeriodicFlushBounded(min(250ms, totalBudget/3))`；若仅设旧 `StopPeriodicFlush func()` 则经单次有界包装 goroutine 执行（两者皆设仅执行前者一次）。超时置 `periodicFlushTimedOut = true` 并写入 `ShutdownReport.Errors`。
  - **Step 2（连接排空）**：受 `min(drainWait, remaining)` 约束。
  - **Step 3（关闭协调器）**：计算 `remaining := totalBudget - time.Since(teardownStart)`；若 `remaining <= 0` 直接构造 `ShutdownReport{OK: false, TimedOut: true, Errors: [...]}`（不传 `<=0` 给 `RunShutdownCoordinatorWithResult` 以防其重置为 `450ms`）；Step 1 超时一并合入 `ShutdownReport`（`OK=false`、`TimedOut=true`）。
  - **Step 5（收据落盘）**：`receipt.OK` 要求 `!periodicFlushTimedOut && sdReport.OK && ...`，`receipt.TimedOut` 含 `periodicFlushTimedOut || sdReport.TimedOut`；`daemon/server.go:350` 捕获 `writeShutdownReceiptAtomic` 返回错并显式上报诊断（无论落盘失败收据还是收据写失败导致无收据，卸载均返 `daemon_flush_unverified` 阻断 Phase B）。
- **CLI 外层 `defer` 防二次阻塞**：`cli/root.go` 经 `serverStoppedPeriodic atomic.Bool` 判断——`Server.Run` 已执行过有界停止时，外层 `defer` 仅 `0ms` 非阻塞确认；仅提前退出未进停机时执行 `250ms` 有界等待。

### 4. 宿主完整无环锁序、备份归属与 Pi 包交换恢复（`#6 备份部分` + `#7`）

- **完整无环全局锁序表**（偏序：`L1a` < `L1b` < `publishLock` < `settings.lock` < `hooks.lock` < `{pi-package.lock, skill.lock}` < `wire-state/<host>.json.lock`；`pi-package.lock` 仅限 Pi、`skill.lock` 仅限 Claude/Agy/Codex，永不同时持有；`wire-state/<host>.json.lock` 严格为汇点叶锁）：

| 操作 | 精确锁序与临界区边界 |
|---|---|
| `wireJSON` / `wireCodex` | `L1a (SH)` → `checkHostCanonicalCollisions` → `settings.lock` → `[agyHooks.lock]` → **`wire-state/<host>.json.lock`**（读验旧备份 → 写前容量校验 → 写备份 → 写配置 → `mergeWireStateUnlocked` → 失败回滚）→ 释放 `wire-state.lock` → `syncManagedSkillLocked`（`skill.lock` → `wire-state.lock`） |
| `wirePi` | `L1a (SH)` → `checkHostCanonicalCollisions` → `settings.lock` → 若需内嵌包，**在叶锁外**复用既有内部 `ensureEmbeddedPiPackageLocked`（`pi_extract.go:61`，不重取 `L1a`，仅取/放 `pi-package.lock`）→ **`wire-state/pi.json.lock`**（重读验备份与 `settings.json` → 写前容量校验 → 写备份 → 写配置 → `mergeWireStateUnlocked` → 失败回滚）→ 释放 `wire-state/pi.json.lock` |
| 普通 `unwireJSON` / `unwireCodex` | 先按 `L1a (SH)` → `settings.lock` → `[agyHooks.lock]` 取得宿主锁，再在宿主锁内检查备份与 `wire-state` 存在性：① **两者皆不存在**：跳过 `wire-state.lock`（不建空 `wire-state/` 目录）且绝不消费后续出现的共享记录，仅检查并移除宿主实际存在的自有 `statusLine`/Claude hooks（若宿主亦无自有条目则无操作返回）；② **任一存在**：获取 **`wire-state/<host>.json.lock`**（锁内复验归属 → 恢复/写配置 → 删已消费备份）→ 释放 `wire-state.lock` → `removeManagedSkillLocked`（`skill.lock` → `wire-state.lock`）→ 若 `wire-state` 仍存在再取 `wire-state.lock` 核归属并 `removeWireStateUnlocked` |
| 普通 `unwirePi` | 先按 `L1a (SH)` → `settings.lock` 取得宿主锁，再在宿主锁内检查备份与 `wire-state`：两者皆不存在时跳过 `wire-state.lock` 仅处理 `settings.json` 自有条目；任一存在时获取 `wire-state/pi.json.lock`（锁内复验归属 → 恢复/写 `settings.json` → 删备份与 `wire-state`） |
| `EnsureHooksOnly`（`hooks_settings.go:381`） | `L1a (SH)` → `settings/hooks.lock` → **`wire-state/<host>.json.lock`**（先核验 `wire-state` 目标归属 → 写前容量校验 → 写宿主 hooks → `mergeWireStateUnlocked`） |
| `EnsureManagedSkillOnly` / `EnsureManagedSkillForUpdate` | 普通 `EnsureManagedSkillOnly`：`L1a (SH)` → `settings.lock` → `[hooks.lock]` → `skill.lock` → `wire-state.lock`；`EnsureManagedSkillForUpdate`：`L1a (SH)` → `L1b (SH)` → `publishLock` → `settings.lock` → `[hooks.lock]` → `skill.lock` → `wire-state.lock`（Agy hooks 锁失败直接返错不继续；先核目标归属再消费 `SkillManaged`/`SkillOptOut`） |
| `EnsureManagedPiPackageForUpdate` | `L1a (SH)` → `L1b (SH)` → `publishLock` → 在单一 `pi-package.lock` 临界区内完成候选恢复、重读活动版本、防降级仲裁与按需交换 |
| `UnwireForUninstall` | 调用方已持 `L1a (EX)`（经 `DataExclusiveLease` 验证，绝不重取 `L1a (SH)`），内部沿既有 `acquireUnwireLock` 获取资产锁（`settings.lock`、`[hooks.lock]`、`[skill.lock]`，不创建缺失父目录），核验备份与 `wire-state` 归属后执行 |
| `FinalizeHostUninstall` | 调用方已持 `L1a (EX)`（`uninstall_host.go:754-786`，验证 `DataExclusiveLease` 且不调用 `acquireUnwireLock`），直接核验固定 Pi 备份目标归属后经 `RemoveRegularFilePinned` 删除 |

- **全链路目标归属与错误传播**：4 类备份补 `SettingsPath`/`TargetPath`；`codex_settings.go` 备份反序列化失败不再折为无备份；`isAgentHUDPackageDir(dir) (bool, error)` 沿全部 3 条破坏性调用链透传超限/读错——① `isAgentHUDPiSource` → `matchAgentHUDPiEntry`（含 `piConflictDigest() (string, error)`）、② `isValidNonManagedUserPiSource` → `wirePi`、③ `findLocalAgentHUDRepo` → `resolvePiPackageSource` → `wirePi`（不因读错退回错误包来源；仅纯诊断提供显式降级包装）；`InspectHostDependencies`、`pi_settings.go` 消费 `wsRec.PiPackageSource`、`EnsureHooksOnly`、`EnsureManagedSkillOnly`、`EnsureManagedSkillForUpdate`、`FinalizeHostUninstall` 均在修改前校验目标归属；失配、损坏或无归属历史备份 fail-closed 保留原备份并输出人工指引。
- **Pi 共享清理器（`paths/manifest_leaf.go`）与锁内 7 态恢复/版本仲裁矩阵（`settings/pi_extract.go`）**：
  - `paths/manifest_leaf.go` 新增 `CleanManifestOwnedDirDetailed(dir string) (CleanManifestResult, error)`（`type CleanManifestResult struct { Removed, PreservedUnlisted, PreservedModified, FailedPaths []string }`，原 `CleanManifestOwnedDir` 为薄包装并在 manifest/资产读错/超限/删错时返非 `nil` `error`）：保留 `os.Root`，对 `.manifest.json`（`1 MiB`）、`SKILL.md`（`1 MiB`）与其他清单资产（`4 MiB`）执行 `ReadBoundedRegularFileInRoot`（`StrictSnapshot: true, RejectSymlink: true`），严格区分 **正常未列用户文件（`PreservedUnlisted`）**、**已确认读取成功但摘要失配的受管文件（`PreservedModified`）** 与 **读取/超限/symlink 校验失败（`FailedPaths` + `err`）**；
  - `cleanupPrevPiPackageDir` 改返 `error`：仅删已确认属于 `PreservedModified` 且在 `expectedDigests` 中的损坏受管叶文件、搬迁 `PreservedUnlisted` 用户文件，**绝不对 `FailedPaths` 执行兜底删除**，真实读取/删除/搬迁失败显式返回错误；
  - `ensureEmbeddedPiPackageLocked(dataDir string, fsys fs.FS, version string, preserveNewer bool) (pkgDir string, updated bool, preservedNewer bool, err error)` 在**同一个既有 `pi-package.lock` 临界区内**串行执行：`取得 pi-package.lock → 检查活动目录 → 缺失时扫描并校验/恢复唯一候选 → 重读实际活动 manifest 版本 → （若 preserveNewer=true）执行防降级仲裁 → 用 verifyPiPackageDir 验与当前内嵌目标完全一致 → 决定是否交换 → 释放 pi-package.lock`（零新增锁）。两个公开入口明确契约：
    - `EnsureEmbeddedPiPackage(dataDir, fsys, version)`（`preserveNewer=false`）：面向 `wire`/`init` 对齐当前二进制内嵌包；仅当活动（或刚恢复的）目录与当前内嵌包经 `verifyPiPackageDir`（版本、文件数与逐文件摘要）**完全一致**时返回 `updated=false`，同版本但内容不同的自洽候选恢复后会继续执行正常升级返回 `updated=true`；
    - `EnsureManagedPiPackageForUpdate(expected)`（`preserveNewer=true`）：当活动目录与全部 `.prev*` 候选均不存在时返 `skipped/not_installed`；当活动目录（或刚恢复的唯一合法高版本候选）manifest 版本严格高于 `expected.Version` 时返 `PostApplyAction{Status: "skipped", Message: "newer_version_preserved"}, nil`；其余 7 态：
      1. 活动目录存在且完整匹配当前内嵌包 → `updated=false`（忽略遗留 `.prev*` 不误触发多候选阻断）；
      2. 活动目录存在但摘要失配 → 先做锁内防降级仲裁，再保留正常修复能力（区分真实摘要失配与读取/超限 I/O 失败）；
      3. 活动目录缺失，仅 1 个同版本 `.prev*` → `verifyManagedPiPackageSelfConsistent` 恢复后再走 `verifyPiPackageDir`（与当前内嵌完全一致则 `updated=false`，内容不同则升级 `updated=true`）；
      4. 活动目录缺失，仅 1 个合法旧版本或更高版本 `.prev*` → `verifyManagedPiPackageSelfConsistent` 恢复后锁内执行版本仲裁（`preserveNewer=true` 且高于目标版本则返 `newer_version_preserved` 不降级，否则正常升级）；
      5. 唯一候选缺失 `.manifest.json` 或摘要/结构不自洽 → 保留候选并给人工指引；
      6. 活动目录缺失且存在 `>= 2` 个 `.prev*` 候选 → 全部保留、拒绝自动选择并返回候选路径列表；
      7. 激活重命名失败且回滚重命名失败 → `errors.Join` 同时返回两项错误并列出剩余恢复目录。

### 5. 卸载日志共享步骤校验与 `PreservedPaths` 全路径归属校正（`#6 日志部分` + `#5`）

- **共享步骤生成与从状态转移推导的合法矩阵（`internal/port/uninstall_journal_validate.go`）**：
  - 下沉 `BuildInitialUninstallJournalSteps(eff UninstallJournalRequest, includeDaemon bool) []UninstallJournalStep` 至 `internal/port`，供 `UninstallService` 与 `port.ValidateUninstallJournal(j UninstallJournal, requireDaemonStep bool) error` 共享。
  - **严格状态与字段归属约束**：
    - `SchemaVersion == 1`、`RunID != ""`、规范宿主集合法无重；步骤切片按顺序与 `BuildInitialUninstallJournalSteps(j.Request, hasDaemonStep)` 的 `(ID, Phase, Target)` 精确一一对应（`requireDaemonStep=true` 必含 `daemon.shutdown`，`requireDaemonStep=false` 允许合法有或无 `daemon.shutdown`）；
    - 允许状态：`host.*` 为 `pending|in_progress|done|skipped|failed|partial_foreign_preserved|blocked_by_prior_failure`；`daemon.shutdown` 为 `pending|in_progress|done|skipped|failed|blocked_by_prior_failure`；`purge.*` 为 `pending|in_progress|done|skipped|failed|blocked_by_prior_failure|manual_required`；
    - **`purge.binary` 检查点约束**：`BinaryDeleteAttempted`/`BinaryRemoved` 仅允许在 `purge.binary` 为 `true`，满足 `BinaryRemoved => BinaryDeleteAttempted`，且允许在 `in_progress | done | skipped | failed | manual_required | blocked_by_prior_failure` 任一状态存在（完整兼容 `markPhaseBBlocked` 的 `blocked_by_prior_failure` 与 binary 已删除后 `--resume` 返回 `skipped` 时保留检查点，**严禁清除有效检查点**）；
    - **`daemon.shutdown` 锁存三元组约束**：`ShutdownRequestID`/`DaemonInstanceID`/`DaemonInstancePID`/`UnresolvedFlushFailure` 仅允许出现在 `daemon.shutdown`；当 `UnresolvedFlushFailure == true` 时，`Status` 必为 `in_progress|failed` 且三元组全有效（`16-64 hex`、非空、`> 0`）；当 `UnresolvedFlushFailure == false` 时，三元组要么全空/零，要么全有效（如 `done` 留存收据清理三元组），拒绝半残三元组或非法格式；兼容省略后期可选字段的历史合法 V1 日志。
  - **`Plan` 与 `Apply` 一致性**：`UninstallService.Plan` 与 `runPreCheck` **均**调用 `port.ValidateUninstallJournal(journal, s.daemonCtrl != nil)`——`Plan` 将失败写入 `plan.BlockingReasons`（`plan.OK=false, err==nil`），`Apply(..., Resume: true)` 返回非 0 退出码与人工指引。
- **`reconcilePreservedPaths` 归属表与失败契约**：
  - `func reconcilePreservedPaths(steps []port.UninstallJournalStep, trackedByStep map[string][]string, secondResiduals *port.PurgeStepResult, deletedPaths map[string]bool) (reconciled []port.UninstallJournalStep, extraFollowups []string, extraErrs []string)`
  - 受限追踪来源（从冻结目标 `frozenTargets`、`receiptsToRemove`、`postDeps` 与受控步骤范围重建，绝不按日志任意字符串执行删除）及**按目标步骤是否存在决定**的报告归属（统一覆盖无 purge、部分 `--purge-*` 与 `--purge all`，零新增公开 JSON 字段）：
    - 延迟 Pi 备份 → 若日志含 `purge.data_residuals` 步骤则归属 `purge.data_residuals.PreservedPaths`，否则归属 `host.pi.PreservedPaths`；
    - 关停收据 → 若日志含 `purge.cache` 步骤则归属 `purge.cache.PreservedPaths`，否则归属 `daemon.shutdown.PreservedPaths`；
    - 其他已存在 `purge.*` 步骤的受保护路径 → 保持原 `purge.*` 步骤归属；
    - 二次 `data_residuals` 删除路径 → 去重合并进 `purge.data_residuals.AffectedPaths`（保留 `PurgeAll && !preservedHostBackups` 与 `PreserveWireState: true`）；
    - 二次 `data_residuals` 人工指引 → 合并进顶层 `UninstallReport.ManualFollowups`；
    - 仅当 `deletedPaths[p]` 为真或 `os.Lstat(p)` 返 `os.ErrNotExist` 才从对应步骤 `PreservedPaths` 剔除；删除/stat 失败或二次清理失败则保留路径、报告置 `OK=false`（`finalize_failed`）并**保留卸载日志**以便下次 `--resume` 重试；成功与失败报告共用同一校正流程。

## ADDED Requirements

### Requirement: 统一有界读取与写侧容量守卫
存储与配置适配层读取受管配置文件、状态文件、宿主配置、词典、受管资产、卸载日志与关停收据时 SHALL 使用按矩阵配置 `MaxBytes`/`StrictSnapshot`/`RejectSymlink` 的有界读取原语（保留 `os.Root` 固定读取），超限、非普通文件或被拒 symlink 时 SHALL 返回明确错误且绝不将截断内容交给解析器；全部自产受限文件发布前 SHALL 按最终序列化字节校验不超对应上限。

#### Scenario: 超过上限的 JSONC 配置不被截断解析或按空配置重建
- **GIVEN** 全局 `config.jsonc` 以合法 JSON 对象开头，尾部填充空白/注释达 `4 MiB + 1` 字节（分别覆盖无 undo 与存在合法 `config.undo.jsonc`）
- **WHEN** 调用 `jsonc.Store.LoadEffective`、`SaveDraft` 或 `ApplyPatch`
- **THEN** 无合法 undo 时返回 `ErrFileTooLarge` 且不解析前缀、不覆写原文件；有合法 undo 时返 `ErrConfigRecoveredFromUndo` 且错误链经 `errors.Is` 可检出 `ErrFileTooLarge`

#### Scenario: 同步多写入键、更新全写入路径与配额状态超限或损坏时写前拒覆、写中部分失败返 failed 且不虚报成功
- **GIVEN** 分别覆盖：① 写前校验失败：当前读取键有效但其他待写入键（如 `quota-agy-last.json` 或 fetch 失败新 `res.ScopeKey` 键）损坏/超 `1 MiB`；② `SaveArbitrated` 因 V2 损坏返错；③ 写中部分失败：第一键 `quota-agy-last.json` 成功原子落盘后，第二键 `quota-<resolvedScope>.json` 写入失败；④ `update.json` 超 `1 MiB`/损坏或 `OnMirrorAttempt` 续租写失败，以及 `persistPostApplyWarnings`/`runForegroundCheck` 遇损坏 `update.json`
- **WHEN** 执行 `SyncService`、`UpdateService` 或 `QuotaSnapshotStore.SaveArbitrated`
- **THEN** ①② 写前校验失败时相关状态文件全部保持原样不覆写，配额不回落 V1/空快照，`SyncService` 返 `failed` 不虚报 `updated`；③ 第 N 键写盘失败时服务返 `failed`、停止写入后续键，已成功落盘的第一键保持新内容（无跨文件回滚）、失败键保持原有有效内容；④ `UpdateService` 提交前中止 Stage 1、提交后保留已提交二进制并记告警、`runForegroundCheck` 不以零值覆写原文件；只读 HUD 展示允许降级

#### Scenario: `sweeper` 保护清单读取失败时跳过对应清理并递增 `IncompleteDomains`
- **GIVEN** `<CacheDir>/sync-state/update.json` 或 `<DataDir>/uninstall-journal.json` 超出 `1 MiB` 或损坏，且 `update-stage/` 存在可清理暂存文件
- **WHEN** 运行 `paths.SweepOrphans`
- **THEN** `loadActivePendingAttemptStageFiles` / `loadActiveJournalReceipts` 返错，清扫器跳过 `update-stage/` 清理并递增 `IncompleteDomains`

### Requirement: 跨语言 `CacheDirHash` 握手校验与全路径兼容控制
伴生 Daemon 在 `hello_ok` 与 `pong` 中 SHALL 携带按实际 `CacheDir` 规范化计算的 64 位小写十六进制 `cacheDirHash`，Go 与 Pi TS 客户端 SHALL 在统一握手/控制路径执行五类操作 `matched / missing / mismatched` 策略，并在 `Isolated=false` 的端点（含 `waitForDaemonExit`）拒绝自动删除陈旧 Socket。

#### Scenario: 全新显式卸载拒绝缺失或失配 `CacheDirHash` 的旧版或异缓存 Daemon
- **GIVEN** 显式 `AGENT_HUD_SOCKET` 指向 CacheDir A 的 Daemon（不同 `cacheDirHash` 或旧版缺失字段）
- **WHEN** 在 CacheDir B 执行首次 `uninstall --apply`
- **THEN** 在调用 `onBeforeIPC` 写锁存日志前即拒绝关停并提示手动停止，不污染日志、不关停 CacheDir A 的 Daemon

#### Scenario: 已锁存 `--resume` 允许同实例匹配重试并拒绝失配或缺失归属的二次关停
- **GIVEN** 卸载日志已锁存 `(RequestID, InstanceID, PID)` 且原实例存活
- **WHEN** 执行 `uninstall --apply --resume`，对比同 `(InstanceID, PID)` 且 `matched` 与 `missing`/`mismatched`
- **THEN** `matched` 先持久化新 `retryReqID` 再验证收据；`missing`/`mismatched` 拒绝发新关停 IPC 并保留未解决失败状态

#### Scenario: 升级、doctor 与 Pi 自动升级拒绝关停缺失或失配 `CacheDirHash` 的 Daemon
- **GIVEN** 端点运行旧版本但 `cacheDirHash` 缺失或属于异 `CacheDir` 的 Daemon
- **WHEN** 执行 `ShutdownIfOutdated`（含 IPC 与旧版 PID fallback）或 Pi `restartOutdatedDaemon`
- **THEN** 拒绝发 `shutdown` IPC 或系统信号，返回手动升级/停止指引

#### Scenario: 非隔离端点陈旧 Socket 归属不可证明时在启动、关停与退出轮询中均禁止自动删除
- **GIVEN** 显式 `AGENT_HUD_SOCKET`（`CacheDir` 外）或存在首尾空白分歧的端点指向陈旧 Unix Socket（`Isolated=false`）
- **WHEN** Daemon 启动（含 listen 重试探测）、执行 `Shutdown`/`ShutdownIfOutdated` 或进入 `waitForDaemonExit`
- **THEN** 均拒绝自动 `unlink` 该 Socket 并提示人工清理；位于当前规范 `CacheDir` 内的陈旧 Socket 仍可正常清理

### Requirement: 宿主共享备份跨目标并发互斥与目标归属校验
宿主备份记录（Pi/Codex/Claude/Agy）SHALL 持久化规范化目标路径，并严格按完整无环全局锁序在最内层叶锁 `wire-state/<host>.json.lock` 内完成“备份校验→写前容量校验→写备份→写宿主配置→更新 `wire-state`→失败回滚”（Pi 包准备在叶锁外复用 `ensureEmbeddedPiPackageLocked`，普通 unwire 的 skill 操作在叶锁外执行且无操作不建空 `wire-state/` 目录），全消费入口遇目标失配、损坏旧备份或无归属历史备份时 SHALL fail-closed 保留备份并输出人工恢复指引。

#### Scenario: 同 `DataDir` 异目标并发首次接线及回滚与并发 skill/unwire 无锁序环且不互相覆盖备份
- **GIVEN** 同 `DataDir` 下并发 `PI_CODING_AGENT_DIR=A` 与 `B`（走内嵌包与写失败回滚）、并发 `CODEX_HOME=A` 与 `B` 首次接线，以及 Claude/Agy/Codex 并发 `syncManagedSkill` 与普通 `unwire`
- **WHEN** 两者同时竞争执行
- **THEN** 无锁序死锁/超时环；先完成方发布绑定路径的备份，后进入方 fail-closed 保留先完成方备份，失败方回滚绝不覆写/误删对方有效备份

#### Scenario: 切换配置目录后卸载、`EnsureHooksOnly`、`EnsureManagedSkillOnly`/`ForUpdate` 或 Finalize 不误用或误删他目标备份
- **GIVEN** 目录 A 已在 `<DataDir>/backups/<host>-*.json` 与 `<DataDir>/wire-state/<host>.json` 留下绑定 A 的记录（或存在无归属历史备份、或超限 `package.json`）
- **WHEN** 切换至目标目录 B 执行 `unwire`/`UnwireForUninstall`/`FinalizeHostUninstall`/`EnsureHooksOnly`/`EnsureManagedSkillOnly`/`EnsureManagedSkillForUpdate`
- **THEN** 在修改 B 宿主配置前即检测到目标失配、无归属或归属读取失败而拒绝操作，原样保留原备份并输出人工恢复指引

### Requirement: 卸载日志纯函数语义一致性校验
加载与恢复 `<DataDir>/uninstall-journal.json` 时 SHALL 通过 `port.ValidateUninstallJournal` 共享 `port.BuildInitialUninstallJournalSteps` 校验顺序映射、必需 `daemon.shutdown` 步骤（`Plan` 与 `Apply` 一致）、从状态转移推导的全量合法状态（含保留检查点的 `blocked_by_prior_failure`）与字段/三元组归属约束，兼顾历史合法 V1 日志并确保 `SaveJournal` 写前 `<= 1 MiB`。

#### Scenario: 合法三次恢复及 `skipped` 检查点日志全部放行而伪装、重排、缺失步骤或非法检查点日志在 `Plan` 与 `Apply` 均被拒绝
- **GIVEN** 正向集（含连续恢复 `in_progress`+`BinaryDeleteAttempted`→`failed`→`blocked_by_prior_failure`→成功、以及 `in_progress`+`BinaryRemoved`→`resume skipped`→`finalize_failed`→`resume success`、单/部分/全宿主、各 purge 组合、有无 daemonCtrl、历史 V1 缺可选字段、已完成 daemon 留三元组）与磁盘恢复负向集（磁盘已有超 `1 MiB` 日志、空步骤、重排 Phase B、`daemon.shutdown` 缺失/改名、非 binary 步骤带 binary 检查点、`BinaryRemoved && !BinaryDeleteAttempted`、半残锁存三元组）
- **WHEN** 调用 `UninstallService.Plan` 或 `Apply(..., Resume: true)`（另独立执行 `SaveJournal` 写入超 `1 MiB` 日志测试）
- **THEN** 正向集全部通过（含第 3 次恢复成功）；磁盘恢复负向集在 `Plan`（`plan.OK=false, err==nil`）与 `Apply(..., Resume: true)`（非 0 退出）一致拒绝执行、保留磁盘原样；独立 `SaveJournal` 超限写入返回 `ErrFileTooLarge`、保留磁盘原有有效日志字节不变，且该保留的旧有效日志仍可正常加载与恢复

### Requirement: Pi 内嵌包交换中断歧义拒绝与共享清理器有界错误分类
`EnsureEmbeddedPiPackage` 与 `EnsureManagedPiPackageForUpdate` SHALL 共用 `.prev*` 候选扫描与 7 态恢复矩阵（含单一合法旧版本自洽恢复与恢复后防降级仲裁、激活+回滚双错上报），且 `paths.CleanManifestOwnedDirDetailed` 与 `cleanupPrevPiPackageDir` SHALL 经 `os.Root` 有界严格读取区分未列用户文件、确认摘要失配文件与读取/超限失败，绝不对校验失败项执行兜底删除。

#### Scenario: Pi 多候选拒绝、单旧/高版本分入口恢复与防降级仲裁及共享清理器读错不误删
- **GIVEN** 分别构造：① 活动目录缺失且同时存在 `pi-package.prev` 与 `pi-package.prev-1700000000`；② 活动目录缺失且仅存在合法旧版本（及高于目标版本的合法高版本）自洽 `pi-package.prev-1700000000`；③ 唯一候选缺失 `.manifest.json`；④ 激活与回滚重命名双失败；⑤ `CleanManifestOwnedDirDetailed` 遇到超 `1 MiB` manifest 或不可读/超 `4 MiB` 清单资产
- **WHEN** 分别调用 `EnsureEmbeddedPiPackage`、`EnsureManagedPiPackageForUpdate` 或 `cleanupPrevPiPackageDir`
- **THEN** ①③ 保留全部候选并给人工指引；② 唯一旧版本候选在两入口均恢复后再升级；唯一高版本候选在 `EnsureManagedPiPackageForUpdate`（`preserveNewer=true`）恢复后返 `PostApplyAction{Status: "skipped", Message: "newer_version_preserved"}` 不降级，而在 `EnsureEmbeddedPiPackage`（`preserveNewer=false`）恢复后对齐当前二进制内嵌包并返回 `updated=true`；④ 通过 `errors.Join` 同时返回激活错与回滚错；⑤ 返回明确错误且绝不删除读取失败项

## MODIFIED Requirements

### Requirement: 跨平台默认 Socket 路径与控制字符全破坏性入口前置拒绝（修订方案 B 与快速入口/`doctor --fix`/卸载阻断）
POSIX 在 `XDG_RUNTIME_DIR` 非空时 SHALL 生成 `<trim(rt)>/agent-hud/d-<hash[:12]>.sock`（`len >= 96` UTF-8 字节回退 `/tmp/ahud-<uid>/d-<hash[:8]>.sock`），其余 3 条默认分支保持不变；全部 4 处显式 Socket 入口在 trim 前 SHALL 拒绝 ASCII 控制字符，并在 `daemon` 启动清扫前、`doctor --fix` 修复前与 `uninstall` 建日志/改宿主前即阻断执行（只读 `doctor` 保留非阻断警告，`render`/`hook` 恒退 `0`）。

#### Scenario: 同 `XDG_RUNTIME_DIR` 不同 `XDG_CACHE_HOME` 生成独立 Socket 且 95/96/97B 边界 Go/TS 字节一致
- **GIVEN** `XDG_RUNTIME_DIR=/run/user/1000` 搭配不同 `XDG_CACHE_HOME`，以及 95/96/97 UTF-8 字节和多字节路径样本
- **WHEN** 调用 Go `paths.ResolveRuntimeSocketTargetForOS` 与 Pi TS `resolveSocketPath`
- **THEN** 不同缓存目录生成不同 `d-<hash[:12]>.sock`，`len == 95` 保留、`len >= 96` 回退，Go 与 TS 逐字节一致

#### Scenario: 非法 `AGENT_HUD_SOCKET` 或 `daemon --socket` 在 `daemon`/`doctor --fix`/`uninstall` 前零副作用阻断
- **GIVEN** 磁盘存在可清扫孤儿文件与已接线宿主，且 `AGENT_HUD_SOCKET`（或 `daemon --socket`、Pi `opts.socketPath`）含 `\n`/`\r`/`\t`/`\x00`
- **WHEN** 执行 `agent-hud daemon`、`agent-hud doctor --fix`、`agent-hud uninstall --apply --purge all --confirm-purge --json`、只读 `agent-hud doctor` 或构造 Pi `DaemonClient`（并附合法 Socket 的 `--purge all` 对照组）
- **THEN** `daemon`/`doctor --fix`/`uninstall` 均返回非 0（卸载退出码 `2` 且 JSON 错误码精确为 `invalid_socket_path`，孤儿文件与宿主配置零修改、零日志创建，对照组正常进入卸载）；只读 `doctor` 输出非阻断告警并退 `0`；Pi 显式抛错；`render`/`hook` 保持退出 `0`

### Requirement: Daemon 周期刷盘有界停止与可信关停收据（修订预算切分、旧回调兼容、外层 `defer` 与收据写错可见性）
`daemon.Server` 停机 SHALL 在 Step 1 前确定总预算并按有界预算执行 `StopPeriodicFlushBounded`（兼容旧 `StopPeriodicFlush` 单次有界执行，防剩余预算 `<=0` 被重置），`cli/root.go` 外层 `defer` 在 Server 已等待后仅 `0ms` 非阻塞确认；周期刷盘超时或收据写盘失败时 SHALL 使 `ShutdownReport` 与落盘收据强制 `OK=false`/`TimedOut=true`（或显式上报收据写错），确保显式卸载返回 `daemon_flush_unverified` 阻断 Phase B。

#### Scenario: 真实账本写盘阻塞时 Server 与 CLI 均有界退出、不二次阻塞且阻断破坏性卸载
- **GIVEN** 通过 `CostLedger` 写盘 hook 真实阻塞周期刷盘超过停机预算，并触发显式卸载关停
- **WHEN** `daemon.Server.Run` 执行停机并退回到 `cli/root.go` 外层 `defer`
- **THEN** Server 与 CLI 均在总预算内返回且外层 `defer` 不二次阻塞，`ShutdownReport` 与收据反映 `OK=false`/`TimedOut=true`，卸载返回 `daemon_flush_unverified` 阻断 Phase B 且 `--resume` 不能以替代实例清除失败

### Requirement: `jsonc` undo 备份读错与回滚错误处理（修订 `Store.SaveDraft`/`Set`/`Unset`/`Reset`/`ApplyPatch` 与 `RestoreCorruptFromUndo`）
`jsonc.Store` 仅在目标配置已存在时读取旧 undo 备份（`config.undo.jsonc` / `.agent-hud.undo.jsonc`），读取遇非 `os.ErrNotExist` 错误时 SHALL 中止本次写入；若主配置写入失败触发 undo 回滚，回滚写/删失败（含 `!hadPrevUndo` 删除失败）SHALL 经 `errors.Join` 一并透传返回。

#### Scenario: 旧 undo 备份不可读或回滚删除失败时显式报错且不误删原备份
- **GIVEN** ① `config.jsonc` 与 `config.undo.jsonc`（及项目级 `.agent-hud.undo.jsonc`）均存在且 undo 不可读/超限；② 首次有配置无旧 undo，写新 undo 成功但写主配置失败且删除新 undo 亦失败
- **WHEN** 调用 `Store.SaveDraft`、`Set` 或 `ApplyPatch`
- **THEN** ① 立即返回 undo 读错且不改主配置、不删原 undo；② 返回同时包含主写错与回滚删除错的组合错误

### Requirement: 卸载报告 `PreservedPaths` 成功、失败与恢复全路径一致性（修订按步骤存在性归属与失败保留日志契约）
`UninstallReport.Steps[].PreservedPaths` SHALL 经 `reconcilePreservedPaths` 从可信追踪来源按步骤存在性规则（延迟 Pi 备份优先归 `purge.data_residuals`、缺失该步骤时归 `host.pi`；关停收据优先归 `purge.cache`、缺失该步骤时归 `daemon.shutdown`；二次清理删路径合入 `purge.data_residuals.AffectedPaths`、人工指引合入顶层 `ManualFollowups`）重建，仅在确认已删或 `os.Lstat` 返 `os.ErrNotExist` 时剔除；Finalize 任意清理/删收据失败均置 `OK=false`（`finalize_failed`）并保留卸载日志供 `--resume` 重试。

#### Scenario: 延迟备份与关停收据在成功、无 purge、部分 purge 失败、二次残留失败、他宿主跳过与 `--resume` 下均与磁盘状态一致
- **GIVEN** ① Phase B 暂保 `pi-wire.json` 与关停收据后 Finalize 全删成功；② 无 purge 与部分 `--purge-config`（不含 `purge.data_residuals`/`purge.cache`）卸载中删 `pi-wire.json` 或删收据失败；③ `--purge all` 中二次 `data_residuals` 失败；④ 他宿主留存备份跳过二次清理；⑤ 删日志失败后 `--resume` 跳过已完成 Phase B 步骤
- **WHEN** 生成最终成功或失败 `UninstallReport`
- **THEN** ① 已删路径从对应步骤 `PreservedPaths` 剔除；②③ 未删路径准确归属对应步骤 `PreservedPaths`、错误上报 `finalize_failed` 且卸载日志保留磁盘；④ 原备份保留在 `PreservedPaths`；⑤ `--resume` 从可信来源重建并校正已追踪暂保路径
