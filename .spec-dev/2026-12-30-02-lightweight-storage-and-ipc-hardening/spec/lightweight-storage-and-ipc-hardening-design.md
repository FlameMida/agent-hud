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
- **对称文件类型 — 上限 — 读/写入口 — 严格/symlink 矩阵**（自产文件均在原子发布前以最终字节含缩进与尾换行校验上限；先完成可提前序列化的写前校验再做首次破坏性修改）：

| 文件类型 | 上限 | 读入口 | 写入口 | 严格快照 | RejectSymlink |
|---|---|---|---|---|---|
| JSONC 配置与 undo | `4 MiB` | `jsonc/store.go` | `jsonc/{store,patch}.go` | 是 | 否（沿用规范化用户路径） |
| 自定义 i18n 词典 | `2 MiB` | `i18n/translator.go` | 只读外部文件 | 否 | 否 |
| 定价目录 `pricing-catalog.json` | `4 MiB`（以含全可选字段与长 ID 的真实格式样本测试验证） | `pricing/catalog_store.go` | `pricing/catalog_store.go` | 写前/非热路径是；热路径 `Load` 否 | 是 |
| 同步/更新状态 `sync-state/*.json`、`update.json` | `1 MiB` | `sync/state_store.go`、`update/state_store.go`、`paths/sweeper.go`（`os.Root`） | `sync/state_store.go`、`update/state_store.go` | 写决策/清扫保护是；只读 `LoadState` 否 | 是 |
| 配额快照 `quota-snapshot*.json` | `1 MiB` | `cache/quota_snapshot.go` | `cache/quota_snapshot.go` | `SaveArbitrated` 是；只读 `Load*` 否 | 是 |
| 宿主 settings/hooks/`package.json` 与工作区只读配置 | `4 MiB` | `settings/{json,codex,pi,hooks,skills,uninstall_host}.go`、`host/{pi,claude}/*`、`collector/workspace/collector.go` | `settings/{json,codex,pi,hooks}.go`（最终 `MarshalIndent`+`\n`） | 写/恢复/归属判定是；只读采集否 | 否（保留用户合法配置 symlink 规范化） |
| 固定宿主备份 `backups/<host>-*.json` | `4 MiB`（与源宿主配置对称，防止合法配置备份自拒） | `settings/{pi,codex,json,hooks,uninstall_host}.go` | `settings/{pi,codex,json,hooks}.go` | 是 | 是 |
| `wire-state/<host>.json` | `1 MiB` | `settings/wire_state.go` | `settings/wire_state.go`（`writeWireStateUnlocked`） | 是 | 是 |
| 受管 `SKILL.md` / Pi `.manifest.json` / Pi 受管包资产 | `SKILL.md` 与 `.manifest.json` `1 MiB`；Pi 单资产文件 `4 MiB` | `settings/skills_settings.go`、`settings/pi_extract.go` | 内嵌源写盘（校验尺寸） | 是 | 是 |
| 卸载日志 `uninstall-journal.json` | `1 MiB` | `paths/uninstall_cleaner.go`、`paths/sweeper.go`（均保持 `os.Root`） | `paths/uninstall_cleaner.go`（`SaveJournal` 写前校验，超限保留旧有效日志） | 是 | 是 |
| 关停收据 `daemon-shutdown-receipt-*.json` / `daemon-last-shutdown.json` | `1 MiB` | `daemon/shutdown.go` | `daemon/server.go`（`writeShutdownReceiptAtomic`，返回写错不再静默 `_ =`） | 是 | 是 |

- **错误感知状态读与写决策闭环**：
  - `port.SyncStateStore` 新增 `LoadStateChecked(stateKey string) (SyncState, bool, error)`，`port.UpdateStateStore` 新增 `LoadStateChecked() (UpdateState, bool, error)`（保留既有 `LoadState` 供只读路径）；`port.ArchiveDownloadRequest.OnMirrorAttempt` 签名修订为 `func() error` 使租约续期失败立即可中止下载。
  - `app/sync_service.go`（`syncPricing`、`syncAgyQuota`）在锁内对本次实际涉及的全部去重写入键（如 `quota-agy-last` + `quota-<scope>`，以及 fetch 后新确定的 `quota-<resolvedScope>`）均先执行 `LoadStateChecked`；同时捕获并处理 `arb.SaveArbitrated`、`quotaStore.Save`、`catalogStore.Save` 与关键 `stateStore.SaveState` 失败，持久化失败时返回 `Status: "failed"`，**禁止写入成功时间戳或虚报 `updated`**。
  - `app/update_service.go` 在 Stage 1 初始加载、首次写 `PendingAttempt`、下载前/各镜像 `OnMirrorAttempt` 续租、Stage 2 `VerifyAttempt`/`OnCommitted` 及失败清理均使用 `LoadStateChecked` 并对关键租约写错经 `failStage1` 中止（不让 `failStage1` 内部 `SaveState` 掩盖原始持久化错误）。
  - `cache/quota_snapshot.go` 内部 `loadV2OrSeedV1Checked` 在 V2 读错/超限/JSON 损坏时返回非空错误，使 `SaveArbitrated` 拒绝覆盖且不回落 V1 迁移种子或空快照；只读 `Load*` 继续允许降级。
  - `paths/sweeper.go` 的 `loadActivePendingAttemptStageFiles` 与 `loadActiveJournalReceipts` 均保留 `os.Root` 并返回 `(map[string]struct{}, error)`：遇不可读/超限/损坏或数据域锁未获时跳过对应保护范围的清理（如 `update-stage/`）并递增 `IncompleteDomains`（不新增收据删除规则）。
- **`jsonc` undo 统一错误处理（`#2`）**：`Store.Save` 与 `Store.Patch` 统一走 `writeWithUndoRollback`；仅 `exists == true` 时读取旧 undo，非 `os.ErrNotExist` 立即中止写入；主写失败回滚 undo（含 `!hadPrevUndo` 删除新 undo 失败）的错误经 `errors.Join` 透传；全局配置超限时若存在合法 undo 并触发 `ErrConfigRecoveredFromUndo`，使用 `%w` 保留 `ErrFileTooLarge` 可检测错误链。

### 2. Socket 路径隔离、错误贯通、跨语言 `CacheDirHash` 与 5 类兼容策略（`#3`）

- **明确区分两套哈希与 `< 96` 字节精确阈值**：
  1. **端点路径哈希（Endpoint Hash）**：延续既有 `socket.go` `cacheDirForOS` 公式——Windows 命名管道 `\\.\pipe\agent-hud-<hash[:12]>`、无 `XDG_RUNTIME_DIR` 时的 `<cacheDir>/daemon.sock`、及 POSIX 候选路径 **达到或超过 96 UTF-8 字节（`>= 96`）** 时的 `/tmp/ahud-<uid>/d-<hash[:8]>.sock` **100% 不变**；仅短 `XDG_RUNTIME_DIR`（用户裁决方案 B）改为 `<trim(rt)>/agent-hud/d-<hash[:12]>.sock`（同样在 `len(candidate) >= 96` UTF-8 字节时回退）。
  2. **握手身份哈希（`CacheDirHash`）**：严格以实际运行缓存目录（`paths.CacheDirForOS(goos, env)`：原始非空 `XDG_CACHE_HOME` 保尾随空格 → Windows `LOCALAPPDATA` → `HOME`/`USERPROFILE` → 仅当 `env==nil` 回退 OS home；缺省返 `""`）为输入；含控制字符返 `""`；相对路径按 `cwd` 转绝对路径（`cwd` 不可解析或 Windows 盘符相对路径如 `C:foo` 返 `""`）；POSIX `path.Clean`（保大小写与尾随空格），Windows 将 `/` 转 `\`、保留 UNC `\\server\share` 前缀并清理 `.`/`..`/多余 `\`（仅保留盘符根尾 `\`）且 ASCII 小写化；最终输出 UTF-8 的 64 位小写十六进制 `sha256`（Go `paths.CacheDirHashFromDir` / `CacheDirHashForOS` 与 TS `normalizeCacheDirForHash` / `resolveCacheDirHash` 字节级一致，附含 95/96/97B、多字节 UTF-8、相对路径、尾随空格、Windows 大小写/UNC/盘符相对、空值的共享测试向量）。
- **控制字符校验与全链路错误贯通（杜绝非法端点被折成 `not_running`）**：
  - `paths.ValidateSocketPath(raw string) (string, error)`、`paths.ResolveRuntimeSocketTarget(env)` / `ResolveRuntimeSocketTargetForOS(goos, uid, env, cwd) (ResolvedSocketTarget, error)`（`type ResolvedSocketTarget struct { Path string; Explicit bool; Isolated bool }`）与 TS `validateSocketPath` / `resolveSocketPath` 在 trim 前拒绝 `\x00`–`\x1f` 与 `\x7f`，覆盖全部 4 入口（Go/TS `AGENT_HUD_SOCKET`、CLI `daemon --socket`、Pi `opts.socketPath`）。
  - `cli/root.go` 装配依赖时保留 `sockTarget, sockErr := paths.ResolveRuntimeSocketTarget(env)`（`render`/`hook` 热路径不受影响、恒退 `0`）：
    - `daemon.NewControllerWithTarget(target, cacheDir, sockErr)` 在 `sockErr != nil` 时使 `Shutdown` 与 `ShutdownIfOutdated` 立即返 `Action: "failed", Reason: "invalid_socket_path"`（绝不返 `not_running`/`skipped`）；
    - `DoctorService` prober 返 `DaemonCheck{Warning: sockErr.Error()}, sockErr`；`daemon` 子命令校验 `--socket` 与 `AGENT_HUD_SOCKET` 错退 `2`；
    - `UninstallCleaner.ResolveBaseTargets()` 调用 `paths.ResolveRuntimeSocketTarget(c.env)` 并将解析错误写入 `port.UninstallJournalTargets.SocketPathError`（`json:"-"`，保持 `internal/app` 零 `paths` 依赖）；`UninstallService.Plan` & `Apply` 在建日志和任何宿主变更前检查 `baseTargets.SocketPathError != ""`，非法即 fail-closed 拒执行（`Plan` 写入 `BlockingReasons`，`Apply` 退 `2`、`invalid_socket_path`）。
- **来源贯通与共享陈旧 Socket 策略**：`ResolvedSocketTarget.Isolated` 规则——① 默认生成路径（Windows 管道、无 `XDG_RUNTIME_DIR` 的 `<cacheDir>/daemon.sock`、短 `XDG_RUNTIME_DIR` 的 `d-<hash[:12]>.sock`、长路径 `/tmp/ahud-<uid>/d-<hash[:8]>.sock`）均为 `Isolated=true`；② 显式路径仅当其规范父目录位于当前规范 `CacheDir` 之内时为 `Isolated=true`（兼容既有缓存内 `stale.sock` 测试），位于 `CacheDir` 之外的显式共享端点一律 `Isolated=false`。Server（首次 Probe + listen 重试 Probe）、`Controller.Shutdown` 与 `ShutdownIfOutdated` 共用同一 `Isolated` 判定，`Isolated=false` 时禁止自动 `unlink` 陈旧 Socket 并提示人工清理。
- **方案 B 旧端点与历史卸载日志过渡策略**：新启动只用新默认端点；升级前旧日志冻结 `<rt>/agent-hud/daemon.sock` 时，保留 `diffUninstallTargets` 的 `socketPath` 漂移检查（fail-closed）并输出可执行指引（传 `AGENT_HUD_SOCKET=<frozen legacy path>` 沿原环境恢复或手动停止旧 daemon）；`uninstall_cleaner.go` 继续仅清理 `CacheDir` 内旧 `daemon.sock`，绝不通配删除 `XDG_RUNTIME_DIR` 中的 `d-*.sock`。
- **5 类操作 `matched / missing / mismatched` 兼容矩阵**（`HelloResponse` 与 `PongResponse` 均增可选 `cacheDirHash`，`port.DaemonCheck` 与 `port.DaemonTargetInfo` 增 `CacheDirHash` `json:"-"`；Pi 端将校验统一置入 `performHandshake` 覆盖首次连接与 spawn 后连接）：
  1. **全新显式卸载**：仅 `matched` 放行；`missing`/`mismatched` 均在 `onBeforeIPC` 之前拒绝并提示手动停止旧 daemon。
  2. **已锁存 `--resume`**：先按原 `(RequestID, InstanceID, PID)` 核验本 `CacheDir` 既有可信收据（匹配且原 PID 已死即放行）；原实例仍存活需重试时，仅同实例 `(InstanceID, PID)` 且 `matched` 允许按 `uninstall_service.go:796-842` 生成并先持久化新 `retryReqID` 后重试；`missing`/`mismatched` 均拒绝发新关停请求（绝不以替代实例清除旧失败）。
  3. **Go 升级 / `doctor`（`ShutdownIfOutdated`，含 IPC 与旧版 PID fallback）**：仅 `matched` 且满足版本仲裁/对端校验后放行；`missing`/`mismatched` 均拒绝自动关停并提示手动停止旧 daemon。
  4. **Pi 自动升级（`restartOutdatedDaemon`）**：仅 `matched` 且满足版本/能力条件后放行；`missing`/`mismatched` 均拒绝自动关停并提示手动升级。
  5. **Pi 普通连接（含首次连接与 spawn 后连接）**：`matched` 放行（保留 `pi_usage_v2` 门禁）；`mismatched` 立即拒绝；`missing` 仅在非显式且可证明隔离端点（`!explicitSocket && isCacheIsolatedSocketPath(...)`）且具备 `pi_usage_v2` 能力时允许兼容连接（不执行自动关停升级，明确属于旧版正常渲染兼容而非零持久化只读模式），否则拒绝。

### 3. 周期刷盘幂等有界停止与可信失败收据（`#4`）

- `CostLedger.StartPeriodicFlushBounded(ctx, interval) func(timeout time.Duration) error`（哨兵错 `ErrPeriodicFlushStopTimeout`，原 `StartPeriodicFlush` 保持向后兼容）：内部 `cancelOnce.Do(cancel)` 触发取消，每次调用以 `timeout` 独立等待 `<-done`（`timeout <= 0` 时做非阻塞 `select` 轮询）。
- `daemon.Server.Run` 停机预算与顺序（**在 Step 1 之前读取 `shutdownRequestID` 并确定 `totalBudget`**，空闲/信号 `450ms`、显式卸载 `1500ms`，记录 `teardownStart := time.Now()`）：
  - **Step 1（周期刷盘停止）**：优先调用 `StopPeriodicFlushBounded(periodicBudget)`（`periodicBudget = min(250ms, totalBudget/3)`）；若仅注入旧回调 `StopPeriodicFlush func()`，则经单次有界包装 goroutine 在 `periodicBudget` 内执行（两者皆设时仅执行前者一次）。超时时置 `periodicFlushTimedOut = true`、`stageErrs = append(..., "stopPeriodicFlush: ...")`。
  - **Step 2（连接排空）**：预算受 `min(drainWait, remaining)` 约束。
  - **Step 3（关闭协调器）**：计算 `remaining := totalBudget - time.Since(teardownStart)`；若 `remaining <= 0`（避免传 `<=0` 触发 `RunShutdownCoordinatorWithResult` 重置为 `450ms`！），直接生成 `ShutdownReport{OK: false, TimedOut: true, Errors: [...]}`；若 Step 1 已超时，将超时错误合入 `ShutdownReport.Errors`、置 `ShutdownReport.TimedOut = true` 与 `OK = false`（即使 `flushMu` 仍被阻塞，协调器与总停机也在 `totalBudget` 内返回）。
  - **Step 5（收据落盘）**：`receipt.OK` 要求 `!periodicFlushTimedOut && sdReport.OK && ...`，`receipt.TimedOut` 包含 `periodicFlushTimedOut || sdReport.TimedOut`；`writeShutdownReceiptAtomic` 校验 `<= 1 MiB` 并返回错误（若落盘失败，记录并返回诊断错误而非静默忽略；无论写入失败收据还是无收据，卸载均返 `daemon_flush_unverified` 阻断 Phase B）。
- **CLI 外层 `defer` 防二次阻塞**：`cli/root.go` 维护 `serverStoppedPeriodic atomic.Bool`——`Server.Run` 已执行过有界停止时，外层 `defer` 仅做 `0ms` 非阻塞确认（绝不额外再等 250ms）；仅当 `Server.Run` 尚未进入停机就提前返回时，外层 `defer` 执行 `250ms` 有界等待。

### 4. 宿主完整锁序、备份归属与 Pi 包交换恢复（`#6 备份部分` + `#7`）

- **完整无环锁序表**（严守全局偏序：`L1a` < `realTarget.lock` < `hooks.lock` < `{pi-package.lock, skill.lock}` < `wire-state/<host>.json.lock`，其中 `pi-package.lock` 仅限 Pi、`skill.lock` 仅限 Claude/Agy/Codex，永不同时持有；`wire-state/<host>.json.lock` 在全部路径上均严格为叶锁）：

| 操作 | 精确锁序与临界区边界 |
|---|---|
| `wireJSON` / `wireCodex` | `L1a (SH)` → `checkHostCanonicalCollisions` → `realTarget.lock` → `[agyHooks.lock]` → **`wire-state/<host>.json.lock`**（读验旧备份 → 写备份 → 写配置 → `mergeWireStateUnlocked` → 失败回滚）→ 释放 `wire-state.lock` → `syncManagedSkillLocked`（`skill.lock` → `wire-state.lock`） |
| `wirePi` | `L1a (SH)` → `checkHostCanonicalCollisions` → `realTarget.lock` → 若需内嵌包，**在叶锁外**调用内部 `ensureEmbeddedPiPackageLocked`（复用已持 `L1a (SH)`，仅取/放 `pi-package.lock`）→ **`wire-state/pi.json.lock`**（重读并核验备份与 `settings.json` → 写备份 → 写 `settings.json` → `mergeWireStateUnlocked` → 失败回滚）→ 释放 `wire-state/pi.json.lock` |
| 普通 `unwireJSON` / `unwireCodex` | 无备份且无 `wire-state` 文件时**不获取 `wire-state.lock`**（不创建空 `wire-state/` 目录）；否则 `L1a (SH)` → `realTarget.lock` → `[hooks.lock]` → **`wire-state/<host>.json.lock`**（核验备份与 `wire-state` 目标归属 → 恢复/写配置 → 删已消费备份）→ 释放 `wire-state.lock` → `removeManagedSkillLocked`（`skill.lock` → `wire-state.lock`）→ 若 `wire-state` 仍存在再取 `wire-state.lock` 核归属并 `removeWireStateUnlocked` |
| 普通 `unwirePi` | `L1a (SH)` → `realTarget.lock` →（存在备份或 `wire-state` 时）`wire-state/pi.json.lock`（核归属 → 恢复/写 `settings.json` → 删备份与 `wire-state`） |
| `hooks-only` (`WireHooksOnly`) | `L1a (SH)` → `settings/hooks.lock` → **`wire-state/<host>.json.lock`**（先核验 `wire-state` 目标归属 → 再写宿主 hooks → `mergeWireStateUnlocked`） |
| `skill-only` / `EnsureManagedSkillForUpdate` | `L1a (SH)` → `settings.lock` → `[hooks.lock]` → `skill.lock` → `wire-state/<host>.json.lock`（先核验目标归属再消费 `SkillManaged`/`SkillOptOut`） |
| `UnwireForUninstall` / `FinalizeHostUninstall` | 调用方已持 `L1a (EX)`（经 `DataExclusiveLease` 验证，绝不重取 `L1a (SH)`，不创建缺失目录），直接核验备份与 `wire-state` 归属后执行 |

- **全入口目标归属与损坏拒覆写**：4 个备份结构（`piWireRecord.SettingsPath`、`codexProviderBackup.SettingsPath`、`statusLineBackup.SettingsPath`、`agyHooksBackup.TargetPath`）记录规范化路径；`codex_settings.go` 不再将备份反序列化失败折为无备份；`isAgentHUDPackageDir` 返回 `(bool, error)` 区分非受管包与超限/不可读错（纯诊断路径提供降级包装）；`InspectHostDependencies`、`pi_settings.go` 消费 `wsRec.PiPackageSource` 与 `FinalizeHostUninstall` 均校验目标匹配；历史无 `SettingsPath`/`TargetPath` 归属字段的备份或目标失配/损坏备份一律 fail-closed 保留原备份并输出可执行人工恢复指引（仅当 `wire-state` 明确缺目标且无任何破坏性备份消费时按纯诊断区分）。
- **Pi 内嵌包交换中断恢复 7 态矩阵（`settings/pi_extract.go`）**：
  1. 活动目录完整 → 保留现有快速验证（`verifyPiPackageDir`）；
  2. 活动目录存在但部分损坏 → 保留现有正常修复能力；
  3. 活动目录缺失，仅 1 个同版本 `.prev*` → 经 `verifyManagedPiPackageSelfConsistent` 验清后恢复；
  4. 活动目录缺失，仅 1 个合法旧版本 `.prev*` → 经 `verifyManagedPiPackageSelfConsistent`（合法 `.manifest.json`、安全相对路径、逐文件常规文件与 SHA-256 自洽、有效 `agent-hud` `package.json`）恢复后进入正常升级；
  5. 唯一候选缺失 `.manifest.json` 或摘要/结构不自洽 → 保留候选并报人工恢复指引；
  6. 存在 `>= 2` 个 `.prev*` 候选（`pi-package.prev` 与 `pi-package.prev-*`）→ 全部保留并拒绝自动选择，返回候选目录列表与人工恢复指引；
  7. 激活重命名失败且回滚重命名失败 → 经 `errors.Join` 同时返回激活错与回滚错并列出仍存在的候选目录；`cleanupPrevPiPackageDir` 改为返回 `error`（明确区分正常保留的用户非清单文件与真实清理/搬迁失败）。

### 5. 卸载日志纯函数校验与 `PreservedPaths` 全路径校正（`#6 日志部分` + `#5`）

- **共享步骤生成与完整合法状态矩阵（`internal/port/uninstall_journal_validate.go`）**：
  - 将 `BuildInitialUninstallJournalSteps(eff UninstallJournalRequest, includeDaemon bool) []UninstallJournalStep` 下沉至 `internal/port`，供 `UninstallService` 与 `port.ValidateUninstallJournal(j UninstallJournal, requireDaemonStep bool) error` 共享同一规则源。
  - 合法状态与字段归属约束：
    - `SchemaVersion == 1`、`RunID != ""`、规范宿主集合法无重；
    - 日志步骤切片**按顺序**与 `BuildInitialUninstallJournalSteps(j.Request, hasDaemonStep)` 的 `(ID, Phase, Target)` 精确一一对应（禁止重排 Phase B、禁止重复/伪装步骤；`requireDaemonStep=true` 时必含 `daemon.shutdown`，`requireDaemonStep=false` 允许合法有或无 `daemon.shutdown` 步骤）；
    - 允许状态：`host.*` 为 `pending|in_progress|done|skipped|failed|partial_foreign_preserved|blocked_by_prior_failure`；`daemon.shutdown` 为 `pending|in_progress|done|skipped|failed|blocked_by_prior_failure`；`purge.*` 为 `pending|in_progress|done|skipped|failed|blocked_by_prior_failure|manual_required`；
    - 字段归属：`BinaryDeleteAttempted`/`BinaryRemoved` 仅允许在 `purge.binary` 为 `true` 且满足 `BinaryRemoved => BinaryDeleteAttempted`（允许在 `in_progress`/`done`/`failed`/`manual_required` 任一状态）；`ShutdownRequestID`/`DaemonInstanceID`/`DaemonInstancePID`/`UnresolvedFlushFailure` 仅允许在 `daemon.shutdown` 出现，且 `UnresolvedFlushFailure=true` 时三元组均须有效（`16-64 hex`、非空、`> 0`），`done` 状态合法保留三元组用于收据清理；兼容省略后期可选字段的历史合法 V1 日志。
  - `UninstallService.Plan` 延续既有契约：日志校验失败写入 `plan.BlockingReasons`（`plan.OK=false`），返回 `nil` Go error；`Apply(..., Resume: true)` 返回非 0 退出码与人工恢复指引。
- **`reconcilePreservedPaths` 签名与规则**：
  - `func reconcilePreservedPaths(steps []port.UninstallJournalStep, trackedProtected []string, secondResiduals *port.PurgeStepResult, deletedPaths map[string]bool) ([]port.UninstallJournalStep, []string)`
  - 从可信来源（冻结目标 `frozenTargets`、当前卸载 `receiptsToRemove`、`postDeps`/各宿主延迟备份路径、以及已完成步骤既有 `PreservedPaths` 与受控范围的交集）重建受限追踪集合——覆盖无 purge 卸载与 `--resume` 跳过已完成 Phase B 步骤的场景，**绝不按日志任意字符串执行删除**；
  - 仅在 `deletedPaths[p]` 确认删除或 `os.Lstat(p)` 返 `os.ErrNotExist` 时从 `PreservedPaths` 剔除；非 `ENOENT` 错误或删除失败保留路径并追加错误；将二次 `data_residuals` 的 `RemovedPaths`/`PreservedPaths`/`ManualFollowups` 去重合并到 `purge.data_residuals` 步骤（保持 `PurgeAll && !preservedHostBackups` 与 `PreserveWireState: true`），成功与失败报告共用同一校正流程。

## ADDED Requirements

### Requirement: 统一有界读取与写侧容量守卫
存储与配置适配层读取受管配置文件、状态文件、宿主配置、词典、卸载日志与关停收据时 SHALL 使用带常规文件校验、`maxBytes+1` 溢出检测及按表区分 `StrictSnapshot`/`RejectSymlink` 的有界读取原语，超限、非普通文件或被拒 symlink 时 SHALL 返回明确错误且绝不将截断内容交给解析器；全部自产受限文件发布前 SHALL 按最终序列化字节校验不超对应上限。

#### Scenario: 超过上限的 JSONC 配置不被截断解析或按空配置重建
- **GIVEN** 全局 `config.jsonc` 以合法 JSON 对象开头，尾部填充空白/注释使文件总大小为 `4 MiB + 1` 字节（分别覆盖无 undo 与存在合法 undo 两种情况）
- **WHEN** 调用 `jsonc.Store.LoadEffective` 或 `Patch`
- **THEN** 无合法 undo 时返回包含 `ErrFileTooLarge` 的错误且不解析前缀、不覆写原文件；存在合法 undo 时按既有安全恢复返回 `ErrConfigRecoveredFromUndo` 且错误链可通过 `errors.Is` 检出 `ErrFileTooLarge`

#### Scenario: 同步与更新与配额状态文件超限或损坏时写决策拒绝覆盖且不虚报成功
- **GIVEN** `update.json`、`sync-state/*.json`（含读键有效但第二写入键 `quota-agy-last.json` 损坏）或 `quota-snapshot-v2-*.json`（同时存在有效 V1）超过 `1 MiB` 或 JSON 损坏，或镜像续租 `OnMirrorAttempt` 写盘失败
- **WHEN** 执行 `UpdateService`、`SyncService` 或 `QuotaSnapshotStore.SaveArbitrated`
- **THEN** 写决策 fail-closed 拒绝覆写既有状态，配额不回落 V1/空快照，`SyncService` 不虚报 `updated`，`UpdateService` 立即中止 Stage 1；只读 HUD 展示允许按既有契约降级

#### Scenario: `sweeper` 保护清单读取失败时跳过对应清理并递增 `IncompleteDomains`
- **GIVEN** `<CacheDir>/sync-state/update.json` 或 `<DataDir>/uninstall-journal.json` 超出 `1 MiB` 或 JSON 损坏，且 `update-stage/` 存在可清扫暂存文件
- **WHEN** 运行 `paths.SweepOrphans`
- **THEN** `loadActivePendingAttemptStageFiles` / `loadActiveJournalReceipts` 返回错误，清扫器保守跳过对应保护范围（不删 `update-stage/` 中暂存文件）并递增 `IncompleteDomains`

### Requirement: 跨语言 `CacheDirHash` 握手校验与全路径兼容控制
伴生 Daemon 在 `hello_ok` 与 `pong` 中 SHALL 携带按实际 `CacheDir` 规范化计算的 64 位小写十六进制 `cacheDirHash`，Go 与 Pi TS 客户端 SHALL 在统一握手/控制路径严格执行五类操作 `matched / missing / mismatched` 策略，并在非隔离共享端点拒绝自动删除陈旧 Socket。

#### Scenario: 全新显式卸载拒绝缺失或失配 `CacheDirHash` 的旧版或异缓存 Daemon
- **GIVEN** 显式 `AGENT_HUD_SOCKET` 指向运行在 CacheDir A 的 Daemon（返回不同 `cacheDirHash` 或旧版缺失该字段）
- **WHEN** 在 CacheDir B 执行首次 `uninstall --apply`
- **THEN** 在调用 `onBeforeIPC` 写入锁存日志之前即拒绝关停并返回手动停止提示，不污染 CacheDir B 的卸载日志，也不关停 CacheDir A 的 Daemon

#### Scenario: 已锁存 `--resume` 允许同实例匹配重试并拒绝失配或缺失归属的二次关停
- **GIVEN** 卸载日志已锁存 `(RequestID, InstanceID, PID)` 且原实例仍在运行
- **WHEN** 执行 `uninstall --apply --resume`，分别面对同 `(InstanceID, PID)` 且 `matched` 与 `missing`/`mismatched`
- **THEN** `matched` 时先持久化新 `retryReqID` 再完成关停收据验证；`missing`/`mismatched` 时拒绝发新关停 IPC 且保留未解决失败状态

#### Scenario: 升级、doctor 与 Pi 自动升级拒绝关停缺失或失配 `CacheDirHash` 的 Daemon
- **GIVEN** 端点运行更旧版本但 `cacheDirHash` 缺失或属于另一 `CacheDir` 的 Daemon
- **WHEN** 执行 `ShutdownIfOutdated`（含 IPC 与旧版 PID fallback）或 Pi `restartOutdatedDaemon`
- **THEN** 拒绝发送 `shutdown` IPC 或系统信号，返回明确的手动升级/停止指引

#### Scenario: 共享端点陈旧 Socket 归属不可证明时禁止自动删除
- **GIVEN** 显式 `AGENT_HUD_SOCKET` 指向 `CacheDir` 之外的陈旧 Unix Socket（`Isolated=false`）
- **WHEN** Daemon 启动（含 listen 重试探测）或执行 `Shutdown` / `ShutdownIfOutdated`
- **THEN** 拒绝自动 `unlink` 该 Socket 并返回需要人工清理的错误；而位于当前规范 `CacheDir` 内的陈旧 Socket 仍可按既有契约清理

### Requirement: 宿主共享备份跨目标并发互斥与目标归属校验
宿主备份记录（Pi/Codex/Claude/Agy）SHALL 持久化规范化目标路径，并严格按无环全局锁序在最内层叶锁 `wire-state/<host>.json.lock` 内完成“备份校验→写备份→写宿主配置→更新 `wire-state`→失败回滚”（Pi 内嵌包准备在叶锁外执行，普通 unwire 的 skill 操作在叶锁外按 `skill.lock → wire-state.lock` 执行），遇目标失配、损坏旧备份或无归属历史备份时 SHALL fail-closed 保留备份并输出人工恢复指引。

#### Scenario: 同 `DataDir` 异目标并发首次接线及回滚不互相覆盖或误删对方备份
- **GIVEN** 两个并发进程共享同一 `DataDir`，分别设置 `PI_CODING_AGENT_DIR=A` 与 `B`（或 `CODEX_HOME=A` 与 `B`）首次执行接线，含其中一方主配置写失败触发回滚与 Pi 走内嵌包的变体
- **WHEN** 两者同时竞争接线
- **THEN** 无锁序死锁/超时环；先完成方发布绑定其路径的备份；后进入方检测到目标失配立即 fail-closed 保留先完成方备份；且失败方回滚绝不删除或覆写另一方已发布的有效备份

#### Scenario: 切换配置目录后卸载、hooks-only、skill-only 或 Finalize 不误用或误删他目标备份
- **GIVEN** 目录 A 已在 `<DataDir>/backups/<host>-*.json` 与 `<DataDir>/wire-state/<host>.json` 留下绑定 A 的记录（或存在无归属历史备份）
- **WHEN** 切换至目标目录 B 执行 `unwire`/`UnwireForUninstall`/`FinalizeHostUninstall`/`WireHooksOnly`/`EnsureManagedSkillForUpdate`
- **THEN** 在修改 B 宿主配置之前即检测到目标失配或无归属而拒绝恢复/覆盖/删备份，原样保留原备份并输出人工恢复指引

### Requirement: 卸载日志纯函数语义一致性校验
加载与恢复 `<DataDir>/uninstall-journal.json` 时 SHALL 通过 `port.ValidateUninstallJournal` 共享 `BuildInitialUninstallJournalSteps` 校验 `(ID, Phase, Target)` 精确顺序映射、必需 `daemon.shutdown` 步骤、全量合法状态集合、字段归属与检查点/锁存三元组组合不变量，兼顾历史合法 V1 日志同时拒绝语义损坏日志。

#### Scenario: 合法日志全部放行而伪装、重排、缺失步骤或非法检查点日志在恢复前被拒绝
- **GIVEN** 正向集（单/多/全宿主、各 purge 组合、有无 daemonCtrl、历史 V1 缺可选字段、已完成 daemon 保留三元组、binary 双检查点与 `manual_required`）与负向集（超 `1 MiB`、空步骤、重排 Phase B、`daemon.shutdown` 改名/缺失、非 binary 步骤带 binary 检查点、`BinaryRemoved && !BinaryDeleteAttempted`、`UnresolvedFlushFailure` 缺合法三元组）
- **WHEN** 调用 `UninstallService.Plan` 或 `Apply(..., Resume: true)`
- **THEN** 正向集全部通过验证；负向集在 `Plan` 写入 `BlockingReasons`（`plan.OK=false`, `err==nil`）并在 `Apply(..., Resume: true)` 拒绝进入执行或 Finalize、保留磁盘原样

### Requirement: Pi 内嵌包交换中断歧义拒绝与错误可见性
`EnsureEmbeddedPiPackage` 在活动 `pi-package` 缺失时 SHALL 扫描全部 `pi-package.prev` 与 `pi-package.prev-*` 候选目录：多于 1 个候选时 SHALL 拒绝自动选择并保留全部目录输出人工恢复指引；仅 1 个候选时 SHALL 经自洽校验（同时支持合法同版本与合法旧版本）方可恢复；激活失败回滚重命名及 `cleanupPrevPiPackageDir` 真实清理错 SHALL 显式上报。

#### Scenario: 活动目录缺失时多候选拒绝自动恢复、单旧版本候选自洽恢复、回滚失败显式报错
- **GIVEN** 分别构造：① 同时存在 `pi-package.prev` 与 `pi-package.prev-1700000000`；② 仅存在合法旧版本自洽 `pi-package.prev`；③ 唯一候选缺失 `.manifest.json`；④ 激活重命名与回滚重命名均失败
- **WHEN** 调用 `EnsureEmbeddedPiPackage`
- **THEN** ①③ 保留全部目录并返回含路径的人工恢复指引；② 恢复旧版本后再完成正常升级；④ 通过 `errors.Join` 同时返回激活错与回滚错并列出剩余恢复目录

## MODIFIED Requirements

### Requirement: 跨平台默认 Socket 路径与控制字符全链路拒绝（修订短 `XDG_RUNTIME_DIR` 方案 B 与非法端点错误贯通）
POSIX 在 `XDG_RUNTIME_DIR` 非空时 SHALL 生成 `<trim(rt)>/agent-hud/d-<hash[:12]>.sock`（`len >= 96` UTF-8 字节回退 `/tmp/ahud-<uid>/d-<hash[:8]>.sock`），其余 3 条默认路径分支保持不变；全部 4 处显式 Socket 入口在 trim 前 SHALL 拒绝 ASCII 控制字符（`\x00`–`\x1f`、`\x7f`），且 CLI 依赖装配、Controller 与卸载服务 SHALL 贯通该解析错误，绝不将非法端点折为 `not_running` 放行破坏性卸载。

#### Scenario: 同 `XDG_RUNTIME_DIR` 不同 `XDG_CACHE_HOME` 生成独立 Socket 且 95/96/97B 边界 Go/TS 字节一致
- **GIVEN** `XDG_RUNTIME_DIR=/run/user/1000` 搭配不同 `XDG_CACHE_HOME`，以及 95/96/97 UTF-8 字节和多字节字符路径样本
- **WHEN** 分别调用 Go `paths.ResolveRuntimeSocketTargetForOS` 与 Pi TS `resolveSocketPath`
- **THEN** 不同缓存目录生成不同 `d-<hash[:12]>.sock`，`len == 95` 保留该路径、`len >= 96` 统一回退短路径，Go 与 TS 逐字节一致

#### Scenario: 非法 `AGENT_HUD_SOCKET` 阻断 `daemon`/`doctor`/`uninstall` 且绝不触发宿主变更或清理
- **GIVEN** `AGENT_HUD_SOCKET`（或 `daemon --socket`、Pi `opts.socketPath`）含 `\n`/`\r`/`\t`/`\x00`
- **WHEN** 执行 `agent-hud daemon`、`agent-hud uninstall --apply --purge-all --confirm-purge` 或构造 Pi `DaemonClient`
- **THEN** CLI 返回非 0 退出码与 `invalid_socket_path` 错误（卸载零宿主修改、零日志创建、零清理），Pi 显式抛错不回落默认端点；`render`/`hook` 热路径仍保持退出 `0`

### Requirement: Daemon 周期刷盘有界停止与可信关停收据（修订预算切分、旧回调兼容、外层 `defer` 与收据写错可见性）
`daemon.Server` 停机 SHALL 在 Step 1 前确定总预算并按有界预算执行 `StopPeriodicFlushBounded`（兼容旧 `StopPeriodicFlush` 回调的有界执行，防剩余预算 `<=0` 被重置），`cli/root.go` 外层 `defer` 在 Server 已等待后仅做非阻塞确认；周期刷盘未在预算内确认退出或收据写盘失败时 SHALL 使 `ShutdownReport` 与落盘收据强制 `OK=false`/`TimedOut=true`（或记录收据写错），确保显式卸载返回 `daemon_flush_unverified` 阻断 Phase B。

#### Scenario: 真实账本写盘阻塞时 Server 与 CLI 均有界退出、不二次阻塞且阻断破坏性卸载
- **GIVEN** 通过账本写盘 hook 真实阻塞周期刷盘超过停机预算，并触发显式卸载关停
- **WHEN** `daemon.Server.Run` 执行停机并退回到 `cli/root.go` 外层 `defer`
- **THEN** Server 与 CLI 均在总预算内返回且外层 `defer` 不二次阻塞，`ShutdownReport` 与持久化收据均反映 `OK=false`/`TimedOut=true`，卸载返回 `daemon_flush_unverified` 阻断 Phase B 且 `--resume` 不能以替代实例清除失败

### Requirement: `jsonc` undo 备份读错与回滚错误处理（修订 `Store.Save` 与 `Store.Patch`）
`jsonc.Store` 仅在目标配置已存在时读取旧 undo 备份，读取遇非 `os.ErrNotExist` 错误时 SHALL 中止本次写入；若主配置写入失败触发 undo 回滚，回滚写/删失败（含 `!hadPrevUndo` 删除失败）SHALL 经 `errors.Join` 一并透传返回。

#### Scenario: 旧 undo 备份不可读或回滚删除失败时显式报错且不误删原备份
- **GIVEN** ① `config.jsonc` 与 `config.jsonc.undo` 均存在且 `config.jsonc.undo` 不可读/超限；② 首次有配置无旧 undo，写新 undo 成功但写主配置失败且删除新 undo 亦失败
- **WHEN** 调用 `Store.Save` 或 `Store.Patch`
- **THEN** ① 立即返回 undo 读错且不改 `config.jsonc`、不删原 undo；② 返回同时包含主写错与回滚删除错的组合错误

### Requirement: 卸载报告 `PreservedPaths` 成功、失败与恢复全路径一致性（修订 `UninstallService` Finalize 与 `--resume`）
`UninstallReport.Steps[].PreservedPaths` SHALL 经 `reconcilePreservedPaths` 从可信追踪来源重建并反映报告生成时刻仍真实保留的路径（覆盖无 purge 卸载、延迟宿主备份、关停收据与 `--resume`），仅在确认已删或 `os.Lstat` 返 `os.ErrNotExist` 时剔除；Finalize 阶段 SHALL 合并二次 `data_residuals` 返回值与 `RemoveShutdownReceipt` 错误，成功与失败报告共用同一校正流程。

#### Scenario: 延迟备份与关停收据在成功、部分失败、二次残留清理与 `--resume` 下均与磁盘状态一致
- **GIVEN** 分别覆盖：① Phase B 暂保 `pi-wire.json` 与关停收据后 Finalize 全部删除成功；② Finalize 删备份成功但删收据或二次 `data_residuals` 失败；③ 其他宿主存在保留备份跳过二次清理；④ 删日志失败后执行 `--resume` 跳过已完成 Phase B 步骤
- **WHEN** 生成最终成功或失败 `UninstallReport`
- **THEN** 已确认删除或不存在的路径从 `PreservedPaths` 剔除，删除失败或因他宿主跳过而留存的路径保留在 `PreservedPaths` 且相关错误与二次清理结果被完整合并上报
