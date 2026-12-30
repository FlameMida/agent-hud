# 轻量存储与 IPC 边界加固 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：在不新增持久化事务文件与嵌套锁层级、不削弱 ADR-0013 既有保护下限的前提下，落地 ADR-0016 与瘦身 Roadmap 审定的全部 7 项轻量存储与 IPC 边界加固。

**Spec**：`.spec-dev/2026-12-30-02-lightweight-storage-and-ipc-hardening/spec/lightweight-storage-and-ipc-hardening-design.md`（架构决策：`.spec-dev/adr/0016-local-single-user-threat-model-and-fail-closed-storage-boundary.md`；Roadmap：`.spec-dev/roadmaps/2026-12-30-01-deferred-storage-toctou-and-crash-recovery-hardening.md`）

**非目标与全局约束**：
- 严格遵循 ADR-0016：不防御同 UID 实时恶意对抗文件系统调包，不恢复 `deb7726` 已裁撤的重型设施（`PinnedDir`/`FileIdentity`/`openChildRelativeNoFollowWindows`、`ReceiptRootPin`、`netstat`/`/proc/net/unix`/nonce、三检查点 symlink 自动回滚、`.cleanup-meta.json`/`pi-package.tx.json`/`dep-watch`/`LegacyResumeJournalSaver`）。
- 零新增第三方依赖、零新增持久化事务文件、零新增嵌套锁层级（允许在既有锁层级内调整锁保护范围）、零公开 CLI `--json` Schema 或退出码（`0`/`1`/`2`/`3`）破坏性变更；`CGO_ENABLED=0` 静态单二进制；`internal/` 下严禁 `func init()`（`TestASTArchitectureBoundaries`）；保留 `render`/`hook` 恒退出 `0` 与热路径零阻塞网络/零 Cobra 约束。
- 保留 `ADR-0013` 已批准并落地的全部锁序、发布恢复、`os.Root` 固定读取（`sweeper.go`/`uninstall_cleaner.go`/`manifest_leaf.go` 绝不退回未固定路径读取）、归属校验与可信关停收据契约。
- 对称读写容量上限（以最终序列化落盘字节含缩进与尾换行为准）：`4 MiB`（`MaxConfigFileBytes`：JSONC/undo、pricing 目录、宿主 settings/hooks/`package.json`、工作区只读配置、固定宿主备份、受管 Pi 包除 `SKILL.md` 外的单资产）、`2 MiB`（`MaxLocaleFileBytes`：自定义 i18n）、`1 MiB`（`MaxStateFileBytes`：sync/update/quota 状态、`wire-state`、独立与 Pi 内嵌统一的受管 `SKILL.md`、Pi `.manifest.json`、卸载日志、关停收据）。
- 短 `XDG_RUNTIME_DIR` 默认 POSIX Socket 采用方案 B `<trim(rt)>/agent-hud/d-<hash[:12]>.sock`（`len >= 96` UTF-8 字节回退 `/tmp/ahud-<uid>/d-<hash[:8]>.sock`），其余 3 条默认分支不变；`uninstall_cleaner.go` 仅清理 `CacheDir` 内旧 `daemon.sock`，不通配删除 runtime 目录 `d-*.sock`。
- `paths/paths.go` 中超龄 `LockUnknown` 通用锁历史回收分支不在本计划范围内。

**架构与关键取舍**：
- T01 交付 `paths` 统一有界读取原语（含 `os.Root` 与 `RejectSymlink` 选项）并立即打通 `jsonc`（真实方法 `SaveDraft`/`Set`/`Unset`/`Reset`/`ApplyPatch`/`RestoreCorruptFromUndo` 与 `config.undo.jsonc`/`.agent-hud.undo.jsonc`）及 `i18n` 闭环；T02、T03、T05 按真实消费依赖 T01；T04 依赖 T03（消费 T03 对 `writeShutdownReceiptAtomic` 的 `1 MiB` 写侧上限并避免同改 `daemon/server.go`/`cli/root.go` 冲突）；T06 依赖 T01 与 T05。
- T05 严守完整全局无环偏序 `L1a` < `L1b` < `publishLock` < `settings.lock` < `hooks.lock` < `{pi-package.lock, skill.lock}` < `wire-state/<host>.json.lock`（涵盖 `EnsureManagedSkillForUpdate`、`EnsureManagedPiPackageForUpdate`、复用既有 `ensureEmbeddedPiPackageLocked` 与 `UnwireForUninstall` 内部资产锁），并将 `paths/manifest_leaf.go` 共享清理器纳入有界读取与错误分类。详见 Spec「关键决策」。

**界面定稿**：无

**测试命令**（与 `.github/workflows/ci.yml` 对齐）：
- 单个测试：`CGO_ENABLED=1 go test -race -count=1 -v <pkg> -run <TestName>`（静态复验：`CGO_ENABLED=0 go test -count=1 -v <pkg> -run <TestName>`；Pi TS：`node --test --test-name-pattern="<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
- 受影响范围：`CGO_ENABLED=1 go test -race -count=1 ./internal/port ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/i18n ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/adapter/outbound/update ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/settings ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/collector/workspace ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go test -count=1 ./internal/port ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/i18n ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/adapter/outbound/update ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/settings ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/collector/workspace ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app && node --test adapters/pi/__tests__/*.test.ts`
- 全量：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`（CI 另含 `gofmt -l .` 与 `go mod tidy` 一致性检查）

**收尾预先决定**：做完再问

## 权威接口表

| 模块 | 精确签名 / 字段 |
|---|---|
| `internal/adapter/outbound/storage/paths`（`bounded_read.go`、`manifest_leaf.go`） | `const (MaxConfigFileBytes int64 = 4 << 20; MaxLocaleFileBytes int64 = 2 << 20; MaxStateFileBytes int64 = 1 << 20)`；`var (ErrFileTooLarge, ErrNotRegularFile, ErrFileChangedDuringRead, ErrSymlinkRejected, ErrInvalidSocketPath error)`；`type BoundedReadOptions struct { MaxBytes int64; StrictSnapshot bool; RejectSymlink bool }`；`func ReadBoundedRegularFile(path string, opts BoundedReadOptions) ([]byte, error)`；`func ReadBoundedRegularFileInRoot(root *os.Root, rel string, opts BoundedReadOptions) ([]byte, error)`；`type CleanManifestResult struct { Removed, PreservedUnlisted, PreservedModified, FailedPaths []string }`；`func CleanManifestOwnedDirDetailed(dir string) (CleanManifestResult, error)` |
| `internal/adapter/outbound/storage/paths`（`socket.go`） | `type ResolvedSocketTarget struct { Path string; Explicit bool; Isolated bool }`；`func ValidateSocketPath(raw string) (string, error)`；`func ResolveRuntimeSocketTarget(env map[string]string) (ResolvedSocketTarget, error)`；`func ResolveRuntimeSocketTargetForOS(goos string, uid int, env map[string]string, cwd string) (ResolvedSocketTarget, error)`；`func ResolveRuntimeSocketPath(env map[string]string) (string, error)`；`func CacheDirForOS(goos string, env map[string]string) string`；`func NormalizeCacheDirForHash(goos, cacheDir, cwd string) string`；`func CacheDirHashFromDir(goos, cacheDir, cwd string) string`；`func CacheDirHashForOS(goos string, env map[string]string, cwd string) string`；`func IsCacheIsolatedSocketPath(goos, sockPath string, env map[string]string, cwd string) bool` |
| `internal/port`（`inbound.go`、`outbound.go`、`uninstall_journal_validate.go`） | `inbound.go`: `DaemonCheck.CacheDirHash string`（`json:"-"`）、`UninstallJournalTargets.SocketPathError string`（`json:"-"`）；`outbound.go`: `DaemonTargetInfo.CacheDirHash string`（`json:"-"`）、`SyncStateStore.LoadStateChecked(stateKey string) (SyncState, bool, error)`、`UpdateStateStore.LoadStateChecked() (UpdateState, bool, error)`、`ArchiveDownloadRequest.OnMirrorAttempt func() error`；`uninstall_journal_validate.go`: `func BuildInitialUninstallJournalSteps(eff UninstallJournalRequest, includeDaemon bool) []UninstallJournalStep`、`func ValidateUninstallJournal(j UninstallJournal, requireDaemonStep bool) error` |
| `internal/adapter/outbound/storage/cache` | `var ErrPeriodicFlushStopTimeout error`；`func (l *CostLedger) StartPeriodicFlushBounded(ctx context.Context, interval time.Duration) func(timeout time.Duration) error`；`func (s *QuotaSnapshotStore) loadV2OrSeedV1Checked(scopeKey string) (snap quotaSnapshotV2, existedV2 bool, futureSchema bool, err error)` |
| `internal/adapter/inbound/daemon` | `HelloResponse.CacheDirHash string`（`json:"cacheDirHash,omitempty"`）；`PongResponse.CacheDirHash string`（`json:"cacheDirHash,omitempty"`）；`ServerConfig.SocketIsolated *bool`、`ServerConfig.StopPeriodicFlushBounded func(time.Duration) error`；`func NewControllerWithTarget(target paths.ResolvedSocketTarget, cacheDir string, socketErr error) *Controller`；`func ProbeWithExpectedCacheDir(ctx context.Context, socketPath, expectedCacheDirHash string, timeout time.Duration) (port.DaemonCheck, error)` |
| `adapters/pi/client.ts` | `export function validateSocketPath(raw: string): string`；`export function resolveSocketPath(env?, platform?, uid?): string`（短 `XDG_RUNTIME_DIR` 产 `d-<hash[:12]>.sock`，非法控制字符抛错）；`export function normalizeCacheDirForHash(platform: NodeJS.Platform, cacheDir: string, cwd?: string): string`；`export function resolveCacheDirHash(env?, platform?, cwd?): string`；`export function isCacheIsolatedSocketPath(platform, sockPath, env?, cwd?): boolean` |
| `internal/adapter/outbound/storage/settings` | `piWireRecord.SettingsPath string`、`codexProviderBackup.SettingsPath string`、`statusLineBackup.SettingsPath string`、`agyHooksBackup.TargetPath string`（均 `omitempty`）；`func (s *JSONSettingsStore) mergeWireStateUnlocked(host string, fn func(*WireStateRecord)) error`（前置：已持 `acquireWireStateLock(host)`）；`func (s *JSONSettingsStore) removeWireStateUnlocked(host string) error`（前置：已持 `acquireWireStateLock(host)`）；`func ensureEmbeddedPiPackageLocked(dataDir string, fsys fs.FS, version string, preserveNewer bool) (pkgDir string, updated bool, preservedNewer bool, err error)`；`func scanPiPackagePrevCandidates(dataDir string) ([]string, error)`；`func verifyManagedPiPackageSelfConsistent(pkgDir string) (piPackageManifest, error)`；`func cleanupPrevPiPackageDir(prevDir, activePkgDir string, expectedDigests map[string]string) error`；`func isAgentHUDPackageDir(dir string) (bool, error)`、`piConflictDigest(...) (string, error)`、`isValidNonManagedUserPiSource(...) (bool, error)`、`findLocalAgentHUDRepo(...) (string, error)`；真实入口 `EnsureHooksOnly`、`EnsureManagedSkillOnly`、`EnsureManagedSkillForUpdate`、`EnsureManagedPiPackageForUpdate` |
| `internal/app` | `func reconcilePreservedPaths(steps []port.UninstallJournalStep, trackedByStep map[string][]string, secondResiduals *port.PurgeStepResult, deletedPaths map[string]bool) (reconciled []port.UninstallJournalStep, extraFollowups []string, extraErrs []string)` |

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 `paths` 有界读取原语、`jsonc` undo 显式错误处理与 `i18n` 有界读取 | — | — | `BoundedReadOptions`、`ReadBoundedRegularFile`、`ReadBoundedRegularFileInRoot`、哨兵错与上限常量、`jsonc` `writeWithUndoRollback`（覆盖 `SaveDraft`/`Set`/`Unset`/`Reset`/`ApplyPatch`；`RestoreCorruptFromUndo` 独立走严格有界读取保留合法 undo）、`i18n` 2 MiB 读取 |
| T02 定价/同步/更新/配额/清扫与宿主只读器的对称容量边界与错误感知读 | T01 | `ReadBoundedRegularFile`、`ReadBoundedRegularFileInRoot`、`Max*FileBytes` | `SyncStateStore.LoadStateChecked`、`UpdateStateStore.LoadStateChecked`、`OnMirrorAttempt func() error`、`loadV2OrSeedV1Checked`、同步多键校验与持久化失败语义、更新全 6 路径语义、`Sweeper` 保护读取错误保真 |
| T03 跨平台 Socket 隔离、全破坏性入口控制字符前置阻断与跨语言 `CacheDirHash` 全路径兼容 | T01 | `ReadBoundedRegularFile`、`MaxStateFileBytes` | `ResolvedSocketTarget`、`ValidateSocketPath`、`ResolveRuntimeSocketTarget*`、`CacheDirHashFromDir`/`CacheDirHashForOS`、`NewControllerWithTarget`、`HelloResponse`/`PongResponse.CacheDirHash`、`waitForDaemonExit` 隔离参数、`writeShutdownReceiptAtomic` `1 MiB` 上限、5 类操作矩阵、TS 镜像与共享向量 |
| T04 Daemon 周期刷盘幂等有界停止、收据写错传播与可信失败收据 | T03 | `writeShutdownReceiptAtomic`（1 MiB 上限） | `CostLedger.StartPeriodicFlushBounded`、`ErrPeriodicFlushStopTimeout`、`ServerConfig.StopPeriodicFlushBounded`、停机前置预算切分与旧回调有界包装、CLI 外层非阻塞 `defer`、`server.go:350` 收据写错可见性 |
| T05 宿主完整无环锁序、共享备份跨目标互斥与归属、写侧容量守卫、`manifest_leaf` 共享清理器与 Pi 7 态恢复 | T01 | `ReadBoundedRegularFile`、`ReadBoundedRegularFileInRoot`、`MaxConfigFileBytes`、`MaxStateFileBytes` | `CleanManifestOwnedDirDetailed`、4 类备份 `SettingsPath`/`TargetPath`、完整全局锁序、`mergeWireStateUnlocked`/`removeWireStateUnlocked`、`scanPiPackagePrevCandidates`、`verifyManagedPiPackageSelfConsistent`、`cleanupPrevPiPackageDir() error`、settings/backup/wire-state 写前容量校验 |
| T06 卸载日志纯函数语义一致性校验、`SaveJournal` 写侧上限与 `PreservedPaths` 全路径归属校正 | T01, T05 | `ReadBoundedRegularFileInRoot`、`MaxStateFileBytes`、目标受验 `FinalizeHostUninstall` | `port.BuildInitialUninstallJournalSteps`、`port.ValidateUninstallJournal`、`SaveJournal` 1 MiB 写前守卫、`UninstallService.reconcilePreservedPaths`（含无 purge 归属与 `finalize_failed` 保留日志） |

---

### 任务 1：`paths` 有界读取原语、`jsonc` undo 显式错误处理与 `i18n` 有界读取

**交付与验证**：在 `paths` 提供带常规文件校验、`maxBytes+1`、可选 `StrictSnapshot` 与 `RejectSymlink` 的有界读取原语（含 `os.Root` 版本），打通 `jsonc` 普通写入口（`SaveDraft`/`Set`/`Unset`/`Reset`/`ApplyPatch`）的 `writeWithUndoRollback` 与 `4 MiB` 对称上下限、`RestoreCorruptFromUndo` 严格有界读取（保留合法 `config.undo.jsonc`/`.agent-hud.undo.jsonc` 不写回损坏主配置），以及 `i18n` `2 MiB` 自定义词典有界读取。对应 Spec「统一有界读取与写侧容量守卫」（JSONC Scenario）与「`jsonc` undo 备份读错与回滚错误处理」。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/bounded_read.go`
- 创建：`internal/adapter/outbound/storage/paths/bounded_read_test.go`
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`readFingerprint`、`LoadEffective` 保留 `%w` 包装 `ErrFileTooLarge`、`Undo`、`RestoreCorruptFromUndo`、`writeWithUndoRollback`、`readFileOrEmpty`、写前 `4 MiB` 校验）
- 修改：`internal/adapter/outbound/storage/jsonc/patch.go`（`ApplyPatch` 统一改调 `writeWithUndoRollback` 并校验 `4 MiB` 写前上限）
- 修改：`internal/adapter/outbound/i18n/translator.go`（`NewEmbedTranslator`、`NewEmbedTranslatorWithReadFile` 默认读函数改用 `paths.ReadBoundedRegularFile(p, paths.BoundedReadOptions{MaxBytes: paths.MaxLocaleFileBytes})`）
- 测试：`internal/adapter/outbound/storage/jsonc/store_test.go`、`internal/adapter/outbound/i18n/translator_test.go`

**接口**：
- 消费：无
- 产出：`paths.MaxConfigFileBytes`、`paths.MaxLocaleFileBytes`、`paths.MaxStateFileBytes`、`paths.ErrFileTooLarge`、`paths.ErrNotRegularFile`、`paths.ErrFileChangedDuringRead`、`paths.ErrSymlinkRejected`、`paths.BoundedReadOptions`、`paths.ReadBoundedRegularFile`、`paths.ReadBoundedRegularFileInRoot`

- [x] **步骤 1：写失败测试**
  - `paths/bounded_read_test.go`：`TestReadBoundedRegularFileMatrixAndRoot`——覆盖：① 空文件且 `MaxBytes==0` 合法返空切片；② 精确等于 `MaxBytes`（`StrictSnapshot=true/false`）成功；③ `MaxBytes+1` 返 `nil, ErrFileTooLarge`；④ 目录返 `ErrNotRegularFile`；⑤ `RejectSymlink=true` 拒 symlink 返 `ErrSymlinkRejected` 而 `false` 允许合法指向普通文件 symlink；⑥ 不存在返 `os.ErrNotExist`；⑦ `ReadBoundedRegularFileInRoot` 同等表现；⑧ test hook 模拟短读、读取期增长跨上限（返 `ErrFileTooLarge`）、增长未跨上限（返 `ErrFileChangedDuringRead`）与哨兵读遇非 EOF 错。
  - `jsonc/store_test.go`：
    - `TestOversizedJSONCConfigRejectedWithoutTruncationAndPreservesValidUndoErrorChain`（对应 Scenario：合法 JSON 对象前缀 + 尾随空白/注释达 `4 MiB + 1`：① 无合法 `config.undo.jsonc` 时 `LoadEffective`/`SaveDraft`/`ApplyPatch`/`RestoreCorruptFromUndo` 返 `ErrFileTooLarge` 不覆写原文件；② 存在合法 `config.undo.jsonc` 时 `LoadEffective` 返 `ErrConfigRecoveredFromUndo` 且 `errors.Is(err, paths.ErrFileTooLarge)` 为 `true`；③ 双向写侧验证超 `4 MiB` 写入被拒）。
    - `TestJSONCUndoReadErrorAndRollbackDeleteErrorPropagated`（对应 Scenario：① `config.jsonc` + `config.undo.jsonc` 及项目级 `.agent-hud.jsonc` + `.agent-hud.undo.jsonc` 均存在且 undo 不可读/超限时 `SaveDraft`/`Set`/`ApplyPatch` 立即返错且不改主配置、不删原 undo；② `!exists` 首次建配置不因旧 undo 目录而误读；③ 无旧 undo 时主写失败且删除新 undo 失败时返 `errors.Join` 组合错）。
  - `i18n/translator_test.go`：`TestCustomLocaleExceeding2MiBIgnoredWithoutOOM`——构造 `2 MiB + 1` 自定义 locale，验证不解析截断前缀并回退内置词典。

- [x] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/i18n -run "TestReadBoundedRegularFileMatrixAndRoot|TestOversizedJSONCConfigRejected|TestJSONCUndoReadErrorAndRollback|TestCustomLocaleExceeding2MiB"`
  预期：编译失败或断言失败。

- [x] **步骤 3：最小实现**
  - 按 Spec 关键决策第 1 节实现 `paths/bounded_read.go`、`jsonc/{store,patch}.go` 与 `i18n/translator.go`。

- [x] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T01): add bounded regular file readers, harden jsonc undo errors and i18n cap"`

红转绿记录：先行红绿。红态：`paths`/`jsonc` 缺失 `ReadBoundedRegularFile`/`ErrFileTooLarge` 等新符号编译失败，`i18n` `TestCustomLocaleExceeding2MiBIgnoredWithoutOOM` 断言失败（`got "OVERSIZED_JA_CTX", want built-in "ctx"`）；最小实现后目标测试（`-race` 24/24 与 `CGO_ENABLED=0`）、`go vet ./...`、`TestASTArchitectureBoundaries` 全部通过。

---

### 任务 2：定价/同步/更新/配额/清扫与宿主只读器的对称容量边界与错误感知读

**交付与验证**：为定价（附真实全可选字段长 ID 样本字节余量实测）、同步（全去重写入键 + fetch 失败新 `res.ScopeKey` + 显式同步拒静默跳过 + 多键部分写失败语义）、更新（全 6 路径区分提交前中止/提交后告警/前台检查不零值覆盖 + `OnMirrorAttempt func() error`）、配额、清扫器（`loadActivePendingAttemptStageFiles` 与 `loadActiveJournalReceipts` 保留 `os.Root`）及 3 处宿主/工作区只读器接入对称有界读写与错误感知读。对应 Spec「统一有界读取与写侧容量守卫」（同步/更新/配额 Scenario 与 `sweeper` Scenario）。

**文件**：
- 修改：`internal/port/outbound.go`（`SyncStateStore.LoadStateChecked`、`UpdateStateStore.LoadStateChecked`、`ArchiveDownloadRequest.OnMirrorAttempt func() error`）
- 修改：`internal/adapter/outbound/pricing/catalog_store.go`（`4 MiB` 读写上限、`RejectSymlink: true`；明确非热路径显式 `Save` 未获得 L2 锁或空目录时返回 `ErrUninstallInProgress`/显式错而非静默 `nil`）
- 修改：`internal/adapter/outbound/sync/state_store.go`（`1 MiB` 读写上限、`RejectSymlink: true`、`LoadStateChecked`；空目录显式返错不静默 `nil`）
- 修改：`internal/adapter/outbound/update/state_store.go`（`1 MiB` 读写上限、`RejectSymlink: true`、`LoadStateChecked`；空目录关键写显式返错不静默 `nil`）、`internal/adapter/outbound/update/fetcher.go`（检查 `OnMirrorAttempt()` 返回错并立停下载）
- 修改：`internal/app/sync_service.go`（`syncPricing` 与 `syncAgyQuota` 对全部去重写入键、fetch 后 `resolvedScope` 键与 fetch 失败新 `res.ScopeKey` 键均先做 `LoadStateChecked`；捕获 `SaveArbitrated`/`Save`/`catalogStore.Save`/`SaveState` 错；任意持久化失败含第二键写失败立即返 `failed` 并停写后续键，不虚报 `updated`，同时不承诺跨文件回滚已落盘的第一键）
- 修改：`internal/app/update_service.go`（覆盖全部真实状态写入口：Stage 1 初始加载、后台禁用 `371`、`recordBgIneligible` `400`、`failStage1` `471`、`up_to_date` `500`、`update_available` `521`、首次写 `PendingAttempt`、下载前/镜像 `OnMirrorAttempt`/提交前续租中止且不掩盖原错；Stage 2 `VerifyAttempt` 遇损坏返非空错走 `verify_attempt_failed` 不折为 `skipped`、`cleanupEarlyStage2Failure` `802` 不覆写损坏状态；提交后 `OnCommitted` `623` 与 `persistPostApplyWarnings` `730-743` 保留已提交二进制并记 `PostCommitWarnings`；`runForegroundCheck` `864-890` 遇错不以零值覆盖）
- 修改：`internal/app/sync_service_test.go`、`internal/app/render_update_test.go`、`internal/app/update_service_test.go`、`internal/adapter/outbound/update/fetcher_test.go`（补齐 `LoadStateChecked` 与 `OnMirrorAttempt func() error`）
- 修改：`internal/adapter/outbound/storage/cache/quota_snapshot.go`（`1 MiB` 读写上限、`RejectSymlink: true`、`loadV2OrSeedV1Checked` 在 `SaveArbitrated` 拒覆损坏/超限 V2 并区分显式同步持久化跳过与热路径降级）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（`loadActivePendingAttemptStageFiles` 与 `loadActiveJournalReceipts` 保留 `os.Root` 改调 `ReadBoundedRegularFileInRoot(..., {MaxBytes: MaxStateFileBytes, StrictSnapshot: true, RejectSymlink: true})` 并返回 `(map[string]struct{}, error)`；遇错或数据域锁未获跳过 `update-stage/` 清理并递增 `IncompleteDomains`）
- 修改：`internal/adapter/outbound/host/pi/settings_compaction.go`、`internal/adapter/outbound/host/claude/effort_settings.go`、`internal/adapter/outbound/collector/workspace/collector.go`（改调 `ReadBoundedRegularFile(..., {MaxBytes: MaxConfigFileBytes})`）
- 测试：`pricing/catalog_store_test.go`、`sync/state_store_test.go`、`update/state_store_test.go`、`update/fetcher_test.go`、`cache/quota_snapshot_v2_test.go`、`paths/sweeper_test.go`、`app/sync_service_test.go`、`app/update_service_test.go`、`host/pi/*_test.go`、`host/claude/*_test.go`、`collector/workspace/*_test.go`

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.ReadBoundedRegularFileInRoot`、`paths.BoundedReadOptions`、`paths.MaxConfigFileBytes`、`paths.MaxStateFileBytes`
- 产出：`port.SyncStateStore.LoadStateChecked`、`port.UpdateStateStore.LoadStateChecked`、`port.ArchiveDownloadRequest.OnMirrorAttempt func() error`、`cache.QuotaSnapshotStore.loadV2OrSeedV1Checked`

- [x] **步骤 1：写失败测试**
  - `app/sync_service_test.go` & `sync/state_store_test.go`：
    - `TestSyncQuotaChecksAllWriteKeysSecondKeyFailureAndSaveArbitratedFailure`（覆盖：① 写前校验：当前读取键有效但其他待写入键 `quota-agy-last.json` 损坏/超 `1 MiB` 时全部原文件保持不变；② fetch 失败新 `res.ScopeKey` 损坏拒写；③ `SaveArbitrated` 因 V2 损坏返错时 `SyncService` 返 `failed` 不虚报 `updated`；④ 写中部分失败：第一键 `quota-agy-last.json` 原子落盘后注入第二键 `quota-<resolvedScope>.json` 写失败，断言返回 `failed`、停止写后续键，第一键保留已落盘新内容、第二键保留原有有效内容；⑤ 写侧超 `1 MiB` 被拒且成功写盘可回读）。
  - `app/update_service_test.go` & `update/state_store_test.go` & `update/fetcher_test.go`：
    - `TestUpdateStateAllWritePathsCorruptStage2VerifyAndMirrorLeaseFailure`（覆盖 Stage 1 初始损坏、空目录关键写失败、首次 `PendingAttempt` 写失败、第 2 镜像 `OnMirrorAttempt` 续租失败、提交前续租失败均中止 Stage 1 且不掩盖原错；Stage 2 `VerifyAttempt` 读到损坏 `update.json` 返非空错走 `verify_attempt_failed` 而非 `skipped`；`OnCommitted` 写错保留已提交结果并记 `PostCommitWarnings`；`persistPostApplyWarnings`、`cleanupEarlyStage2Failure` 与 `runForegroundCheck` 遇损坏不以零值覆盖）。
  - `cache/quota_snapshot_v2_test.go`：`TestQuotaSnapshotCorruptOrOversizedV2DoesNotFallbackToV1OnSave`（V2 损坏/超 `1 MiB` + 有效 V1 时 `SaveArbitrated` 返错不覆写，只读 `Load*` 允许降级；写侧超 `1 MiB` 被拒）。
  - `pricing/catalog_store_test.go`：`TestPricingCatalog4MiBSymmetricReadWriteWithRealisticFullSample`（构造 2,000 个 80 字节长 ID 且填满全部 13 个 `ModelPrice` 字段的目录，经 `json.Marshal(cat)` 断言实际字节数与距 `4 MiB` 的余量，并验证精确 `4 MiB` 成功与 `4 MiB + 1` 读/写均被拒）。
  - `paths/sweeper_test.go`：`TestSweeperSkipsProtectedUpdateStageAndIncrementsIncompleteDomainsOnCorruptOrOversizedState`（`update.json` 超 `1 MiB`/损坏时保留 `update-stage/` 可清理暂存文件并递增 `IncompleteDomains`；`uninstall-journal.json` 超 `1 MiB`/损坏时 `loadActiveJournalReceipts` 返错并递增 `IncompleteDomains`）。
  - `host/pi`、`host/claude`、`collector/workspace` 测试：`TestBoundedHostPiCompactionConfig`、`TestBoundedHostClaudeEffortConfig`、`TestBoundedWorkspaceConfig`（构造 `4 MiB + 1` 配置文件验证安全跳过不 OOM）。

- [x] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/adapter/outbound/update ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/collector/workspace ./internal/app -run "TestSyncQuotaChecksAllWriteKeys|TestUpdateStateAllWritePaths|TestQuotaSnapshotCorruptOrOversized|TestPricingCatalog4MiBSymmetric|TestSweeperSkipsProtected|TestBoundedHostPiCompactionConfig|TestBoundedHostClaudeEffortConfig|TestBoundedWorkspaceConfig"`
  预期：编译或断言失败。

- [x] **步骤 3：最小实现**
  - 按 Spec 关键决策第 1 节完成 `port`、`pricing`、`sync`、`update`、`cache/quota_snapshot`、`paths/sweeper`、`app/{sync,update}_service` 及 3 处只读采集器修改。

- [x] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T02): enforce symmetric caps, multi-key sync checks, update all-path guards, and sweeper protection"`

红转绿记录：先行红绿。红态：`pricing`/`cache`/`host/pi`/`host/claude`/`workspace` 均命中目标断言失败（其中 2,000 模型 13 字段真实定价样本实测 874,087 字节、距 4 MiB 余量 4.80×），`sync`/`update`/`paths`/`app` 因新签名 `LoadStateChecked`/`OnMirrorAttempt func() error`/双返回 `loadActive*` 编译失败；最小实现后 9 包 33/33 目标测试（`-race`）、`go vet ./...`、`TestASTArchitectureBoundaries` 全部通过。

---

### 任务 3：跨平台 Socket 隔离、全破坏性入口控制字符前置阻断与跨语言 `CacheDirHash` 全路径兼容

**交付与验证**：落地短 `XDG_RUNTIME_DIR` 方案 B（`d-<hash[:12]>.sock`，`>= 96` UTF-8 字节回退），在 `daemon` 启动清扫前、`doctor --fix` 修复前与 `uninstall` 建日志/改宿主前全链路前置阻断控制字符错误（只读 `doctor` 保非阻断告警、`render`/`hook` 恒退 `0`），区分端点哈希与 `CacheDirHash` 及默认生成与“归属已证明（`Isolated`）”，贯通 `waitForDaemonExit` 与 Pi `explicitSocket`（含环境变量），落地 5 类操作矩阵与关停收据 `1 MiB` 读写上限。对应 Spec「跨平台默认 Socket 路径与控制字符全破坏性入口前置拒绝」与「跨语言 `CacheDirHash` 握手校验与全路径兼容控制」。

**文件**：
- 修改：`internal/adapter/outbound/storage/paths/socket.go`（`ResolvedSocketTarget`、`ValidateSocketPath`、`ResolveRuntimeSocketTarget*`、`ResolveRuntimeSocketPath`、短 `XDG_RUNTIME_DIR` 改 `d-<hash[:12]>.sock`、`CacheDirForOS`、`NormalizeCacheDirForHash`、`CacheDirHashFromDir`、`CacheDirHashForOS`、`IsCacheIsolatedSocketPath`——含空白/相对路径分歧时置 `Isolated=false`）
- 修改：`internal/port/inbound.go`（`DaemonCheck.CacheDirHash`、`UninstallJournalTargets.SocketPathError`）、`internal/port/outbound.go`（`DaemonTargetInfo.CacheDirHash`）
- 修改：`internal/adapter/inbound/daemon/protocol.go`（`HelloResponse.CacheDirHash`、`PongResponse.CacheDirHash`）
- 修改：`internal/adapter/inbound/daemon/server.go`（`ServerConfig.SocketIsolated`；`hello`/`ping` 填 `CacheDirHash`；首次 Probe 及 listen 失败只读重试 Probe 均核对 `CacheDirHash`，后者仅作启动收敛判断不增删除动作；`!isolated` 禁删陈旧 Socket；`writeShutdownReceiptAtomic` 写前校验 `<= MaxStateFileBytes`）
- 修改：`internal/adapter/inbound/daemon/shutdown.go`（`NewControllerWithTarget` 持 `socketErr`/`isolated`；`socketErr != nil` 直接返 `failed/invalid_socket_path`；`Shutdown`、`ShutdownIfOutdated` 与 `waitForDaemonExit(ctx, sock, lockDir, isolated)` 执行 5 类矩阵与非隔离陈旧 Socket 拒删；`InspectLastShutdownReceipt` 用 `ReadBoundedRegularFile(..., {MaxBytes: MaxStateFileBytes, StrictSnapshot: true, RejectSymlink: true})`）
- 修改：`internal/adapter/inbound/cli/root.go`（`cli.Run` `case "daemon"` 在 `newFastRenderRunner(..., true)` 之前校验 `--socket` 与 `AGENT_HUD_SOCKET` 避免触发启动 `SweepOrphans`；`NewDefaultRunner` 装配期 `ResolveRuntimeSocketTarget(env)` 传 `NewControllerWithTarget` 与 prober；`doctor --fix` 在进入 `RepairService.Repair` 前校验 `sockErr != nil` 零副作用拒执行；只读 `doctor` 保非阻断警告；`render`/`hook` 热路径不变）
- 修改：`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`（`ResolveBaseTargets` 调 `ResolveRuntimeSocketTarget(c.env)` 填 `SocketPath` 与 `SocketPathError`；仅清 `CacheDir` 内旧 `daemon.sock`）
- 修改：`internal/app/uninstall_service.go`（`Plan`/`Apply` 锁前校验 `baseTargets.SocketPathError != ""` 零 `paths` 依赖；对冻结旧 `<rt>/agent-hud/daemon.sock` 日志漂移输出 `AGENT_HUD_SOCKET` 手动恢复指引；`resolveLatchedDaemonStep` 保同实例 `matched` 新 `retryReqID` 重试并在 `missing`/`mismatched` 拒绝）
- 修改：`adapters/pi/client.ts`（`validateSocketPath`、`resolveSocketPath` 方案 B、`normalizeCacheDirForHash`、`resolveCacheDirHash`、`isCacheIsolatedSocketPath`；保留字符串字段 `explicitSocket: string | undefined` 供 spawn 传 `--socket`，新增布尔字段 `hasExplicitSocket = Boolean(this.explicitSocket || env.AGENT_HUD_SOCKET)` 贯通至 `performHandshake`，`opts.socketPath` 优先于环境变量；控制字符抛错）
- 测试：`paths/socket_test.go`、`daemon/shutdown_test.go`、`daemon/unconditional_shutdown_test.go`、`app/phase3_app_test.go`、`cli/daemon_cli_test.go`、`cli/doctor_fix_cli_test.go`、`cli/uninstall_cli_test.go`、`adapters/pi/__tests__/daemon_ipc_e2e.test.ts`、`adapters/pi/__tests__/t05_pi_v2_migration_and_capability.test.ts`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.BoundedReadOptions`、`paths.MaxStateFileBytes`
- 产出：`paths.ResolvedSocketTarget`、`paths.ValidateSocketPath`、`paths.ResolveRuntimeSocketTarget*`、`paths.CacheDirHashFromDir`/`CacheDirHashForOS`、`daemon.NewControllerWithTarget`、`daemon.ProbeWithExpectedCacheDir`、`HelloResponse`/`PongResponse.CacheDirHash`、`writeShutdownReceiptAtomic` `1 MiB` 守卫、TS 镜像导出函数

- [x] **步骤 1：写失败测试**
  - `paths/socket_test.go` & `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`：
    - `TestShortXDGRuntimeDirPerCacheDirAnd95_96_97UTF8BoundaryMatchesTS`（含 95/96/97 UTF-8 字节与多字节字符，及含尾随空格 `XDG_CACHE_HOME` 与相对 `XDG_CACHE_HOME` 直接断言 `Isolated=false`）。
    - `TestCacheDirHashCrossLanguageVectors`（相对路径、尾随空格、路径清理、Windows `/`、大小写、UNC、盘符相对返空、空值/HOME 回退、控制字符返空，Go/TS 同一组期望哈希）。
    - `TestSocketControlCharRejectedAcrossAll4Entries`（`AGENT_HUD_SOCKET`、`daemon --socket`、Pi `opts.socketPath`）。
  - `cli/daemon_cli_test.go`、`cli/doctor_fix_cli_test.go`、`cli/uninstall_cli_test.go` & `app/phase3_app_test.go`：
    - `TestInvalidSocketEnvBlocksDaemonDoctorFixAndUninstallBeforeAnySideEffect`（对应 Scenario：预置可清扫孤儿文件与已接线宿主，验证 `daemon`、`doctor --fix`、`uninstall --apply --purge all --confirm-purge --json` 均返回非 0，卸载精准断言退出码 `2`、错误码 `invalid_socket_path`、零建日志、零宿主修改、零清理，并设合法 Socket 的 `--purge all` 对照组验证进入正常卸载；只读 `doctor` 退 0 带警告；`render`/`hook` 退 0）。
    - `TestLegacyRuntimeSocketJournalDriftEmitsManualResumeHint`
  - `daemon/unconditional_shutdown_test.go` & `daemon/shutdown_test.go`：
    - `TestFreshUninstallRejectsMissingOrMismatchedCacheDirHashBeforeOnBeforeIPC`
    - `TestLatchedResumeAllowsMatchedRetryAndRejectsMissingOrMismatched`
    - `TestShutdownIfOutdatedRejectsMissingOrMismatchedCacheDirHashInIPCAndPIDFallback`
    - `TestSharedEndpointStaleSocketNotAutoRemovedAcrossStartupShutdownAndWaitExit`（含 `waitForDaemonExit` 不删非隔离陈旧 Socket，及缓存目录内 `stale.sock` 仍可清理）。
  - `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`、`t05_pi_v2_migration_and_capability.test.ts` & `phase2_telemetry_branch.test.ts`：
    - 更新既有模拟旧 daemon 夹具注入匹配 `cacheDirHash` 保原覆盖意图，同时新增 `opts.socketPath` / `AGENT_HUD_SOCKET` 优先级与 spawn `--socket` 字符串转发、`hasExplicitSocket=true` 阻止缺失哈希旧版连接、Pi 自动升级拒 `missing`/`mismatched`、以及首次与 spawn 后连接均经 `performHandshake` 校验的用例。

- [x] **步骤 2：确认有效红**
  运行 Go：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app -run "TestShortXDGRuntimeDir|TestCacheDirHashCrossLanguage|TestSocketControlChar|TestInvalidSocketEnvBlocks|TestLegacyRuntimeSocketJournal|TestFreshUninstallRejects|TestLatchedResumeAllows|TestShutdownIfOutdatedRejects|TestSharedEndpointStaleSocket"`
  运行 TS：`node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts adapters/pi/__tests__/t05_pi_v2_migration_and_capability.test.ts adapters/pi/__tests__/phase2_telemetry_branch.test.ts`
  预期：Go 与 TS 均出现目标断言失败。

- [x] **步骤 3：最小实现**
  - 按 Spec 关键决策第 2 节与权威接口表完成 Go 与 TS 侧实现并更新受影响夹具。

- [x] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 Go 与 TS 命令 + `node --test adapters/pi/__tests__/*.test.ts` + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T03): isolate runtime socket, block invalid socket before side effects, and enforce cross-language CacheDirHash"`

红转绿记录：先行红绿。红态：`cli` 目标测试全部命中行为断言失败（`daemon` 退 1 非 2、`doctor --fix` `ok=true`、`doctor` 只读无警告、`uninstall --plan` `OK=true`、旧日志漂移退 0 非 2），`paths`/`daemon`/Pi TS 缺失新导出符号与字段编译/导入失败；最小实现后 Go 4 包 76/76（`-race`）与 42/42（`CGO_ENABLED=0`）、Pi TS 全部 48/48、`go vet ./...`、`TestASTArchitectureBoundaries` 全部通过。

---

### 任务 4：Daemon 周期刷盘幂等有界停止、收据写错传播与可信失败收据

**交付与验证**：为 `CostLedger` 提供幂等有界停止函数，前置 `daemon.Server` 停机总预算切分（防剩余预算 `<=0` 误重置为 `450ms`、兼容旧 `StopPeriodicFlush` 单次有界执行、合并 `ShutdownReport.Errors`/`TimedOut`/`OK` 与持久化收据并显式传播 `server.go:350` 收据写盘失败——含 T03 的 `1 MiB` 超限写错），并消除 `cli/root.go` 外层 `defer` 二次阻塞。对应 Spec「Daemon 周期刷盘有界停止与可信关停收据」。

**文件**：
- 修改：`internal/adapter/outbound/storage/cache/ledger.go`（`ErrPeriodicFlushStopTimeout`、`StartPeriodicFlushBounded`、保留 `StartPeriodicFlush` 包装，补测试写盘阻塞 hook 供真实 `flushMu` 故障注入）
- 修改：`internal/adapter/inbound/daemon/server.go`（`ServerConfig.StopPeriodicFlushBounded`；Step 1 前确定 `shutdownRequestID` 与 `totalBudget`、`teardownStart`；Step 1 执行 `StopPeriodicFlushBounded` 或有界包装旧 `StopPeriodicFlush` 且仅执行一次；剩余预算 `<=0` 直接构造超时 `ShutdownReport`；合并周期超时到 `ShutdownReport` 与 `DaemonShutdownReceipt` 强制 `OK=false`/`TimedOut=true`；捕获并显式返回/记录 `server.go:350` `writeShutdownReceiptAtomic` 失败）
- 修改：`internal/adapter/inbound/cli/root.go`（`startLedgerPeriodicFlushBounded` + `serverStoppedPeriodic atomic.Bool` 使 Server 已等待后外层 `defer` 仅 `0ms` 非阻塞确认，提前退出时有界 `250ms`）
- 测试：`internal/adapter/outbound/storage/cache/ledger_test.go`、`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/inbound/cli/daemon_cli_test.go`

**接口**：
- 消费：`writeShutdownReceiptAtomic`（T03 `1 MiB` 写前上限）
- 产出：`cache.ErrPeriodicFlushStopTimeout`、`(*cache.CostLedger).StartPeriodicFlushBounded`、`daemon.ServerConfig.StopPeriodicFlushBounded`

- [x] **步骤 1：写失败测试**
  - `cache/ledger_test.go`：`TestStartPeriodicFlushBoundedIdempotentZeroWaitAndTimeout`——真实阻塞 `CostLedger` 写盘 hook，验证 `stop(50ms)` 返 `ErrPeriodicFlushStopTimeout`、`stop(0)` 非阻塞立即返回、释放后 `stop(50ms)` 返 `nil`。
  - `daemon/unconditional_shutdown_test.go`：
    - `TestRealBlockedLedgerPeriodicFlushFailsReceiptAndBlocksUninstallPhaseB`（用真实 `CostLedger` 写盘阻塞 hook 触发 `flushMu` 竞争，验证 Server 总预算内返回、`ShutdownReport` 与收据 `OK=false` & `TimedOut=true` & `StageErrors` 含周期超时、卸载返 `daemon_flush_unverified` 阻断 Phase B 且 `--resume` 换新实例无法清除失败）。
    - `TestLegacyStopPeriodicFlushCallbackBoundedAndReceiptWriteFailureBlocksUninstall`（验证仅注入旧 `StopPeriodicFlush func()` 既保留 `periodic_err` 顺序又不无限挂死；只读目录/超 `1 MiB` 致收据写失败返回诊断错误且阻断卸载）。
  - `cli/daemon_cli_test.go`：`TestDaemonCLIOuterDeferDoesNotDoubleBlockAfterBoundedServerStop`（验证 Server 已等待周期刷盘超时后 CLI 外层 `defer` 不再二次阻塞 250ms）。

- [x] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/cache ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli -run "TestStartPeriodicFlushBounded|TestRealBlockedLedgerPeriodicFlush|TestLegacyStopPeriodicFlushCallback|TestDaemonCLIOuterDefer"`
  预期：编译或断言失败。

- [x] **步骤 3：最小实现**
  - 按 Spec 关键决策第 3 节实现 `cache/ledger.go`、`daemon/server.go` 与 `cli/root.go`。

- [x] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T04): add bounded idempotent periodic flush stop with budget-aware fail-closed receipts"`

红转绿记录：先行红绿。红态：`cache`/`daemon`/`cli` 缺失 `ErrPeriodicFlushStopTimeout`/`StartPeriodicFlushBounded`/`StopPeriodicFlushBounded` 编译失败；最小实现后 3 包 22/22（`-race`，含既有 `TestUnconditionalShutdown*` 与 `periodic_err`）、9/9（`CGO_ENABLED=0`）、`go vet ./...`、`TestASTArchitectureBoundaries` 全部通过。

---

### 任务 5：宿主完整无环锁序、共享备份跨目标互斥与归属、写侧容量守卫、`manifest_leaf` 共享清理器与 Pi 7 态恢复

**交付与验证**：落地 Spec 关键决策第 4 节完整全局无环锁序（含 `EnsureManagedSkillForUpdate`、`EnsureManagedPiPackageForUpdate`、`UnwireForUninstall` 资产锁与无操作 `unwire` 不建空 `wire-state/`），补齐 `paths/manifest_leaf.go` `CleanManifestOwnedDirDetailed`（`os.Root` 严格有界读取与错误分类），全量替换 `settings` 读写为对称有界并覆盖 `EnsureHooksOnly`/`EnsureManagedSkillOnly`/`isAgentHUDPackageDir` 全链归属传播，以及 `pi_extract.go` 共用候选扫描与 7 态恢复（含旧/高版本防降级顺序与 `cleanupPrevPiPackageDir() error`）。对应 Spec「宿主共享备份跨目标并发互斥与目标归属校验」与「Pi 内嵌包交换中断歧义拒绝与共享清理器有界错误分类」。

**文件**：
- 修改：`internal/adapter/outbound/storage/paths/manifest_leaf.go`（新增 `CleanManifestResult` 与 `CleanManifestOwnedDirDetailed`，保留 `os.Root` 对 `.manifest.json`/`SKILL.md` 用 `1 MiB`、其余资产用 `4 MiB` 执行 `StrictSnapshot+RejectSymlink` 读取，清晰分离 `PreservedUnlisted`/`PreservedModified`/`FailedPaths` 并返回非 `nil` 错）
- 修改：`internal/adapter/outbound/storage/settings/wire_state.go`（`1 MiB` 严格+拒 symlink 读写；抽出 `mergeWireStateUnlocked`/`removeWireStateUnlocked`）
- 修改：`internal/adapter/outbound/storage/settings/pi_settings.go`（`piWireRecord.SettingsPath`；`wirePi` 叶锁外调 `ensureEmbeddedPiPackageLocked(..., false)`，叶锁内重读验归属并提交/回滚；`4 MiB` 读写；`isAgentHUDPackageDir` 沿全部 3 条链——`isAgentHUDPiSource→matchAgentHUDPiEntry`（含 `piConflictDigest`）、`isValidNonManagedUserPiSource→wirePi`、`findLocalAgentHUDRepo→resolvePiPackageSource→wirePi`——全链透传错误；消费 `wsRec.PiPackageSource` 核目标匹配）
- 修改：`internal/adapter/outbound/storage/settings/codex_settings.go`、`json_settings.go`、`hooks_settings.go`（真实方法 `EnsureHooksOnly`）、`skills_settings.go`（`EnsureManagedSkillOnly`/`EnsureManagedSkillForUpdate`，Agy hooks 锁失败不静默继续，消费 `SkillManaged`/`SkillOptOut` 先核归属，`SKILL.md` 用 `1 MiB`）、`uninstall_host.go`（`InspectHostDependencies`/`UnwireForUninstall`/`FinalizeHostUninstall`——`FinalizeHostUninstall` 在 `DataExclusiveLease` 下不调 `acquireUnwireLock` 直接核归属后 `RemoveRegularFilePinned`；写前校验最终序列化字节不超 `4 MiB`/`1 MiB`；`codex` 损坏旧备份不折为无备份；普通 `unwire` 在取得 `settings.lock`→`[hooks.lock]` 宿主锁**之后**再判定备份与 `wire-state` 是否均不存在，两者皆不存在时跳过 `wire-state.lock` 不建空目录且不消费后续出现的共享记录、仍移除宿主自有 `statusLine`/hooks）
- 修改：`internal/adapter/outbound/storage/settings/pi_extract.go`（扩展 `ensureEmbeddedPiPackageLocked(..., preserveNewer bool) (string, bool, bool, error)` 在单一 `pi-package.lock` 临界区内完成候选恢复、重读活动版本、防降级仲裁与 `verifyPiPackageDir` 完整匹配判断；与 `EnsureManagedPiPackageForUpdate` 共用 `scanPiPackagePrevCandidates`；激活+回滚双错经 `errors.Join` 上报；`cleanupPrevPiPackageDir` 调 `CleanManifestOwnedDirDetailed` 改返 `error` 且绝不删 `FailedPaths`）
- 测试：`paths/manifest_leaf_test.go`（新建或追加至 `paths/uninstall_cleaner_test.go`）、`settings/pi_settings_test.go`、`codex_settings_test.go`、`skill_and_uninstall_test.go`、`pi_embed_wire_test.go`、`cli/uninstall_cli_test.go`（拆分第 323–345 行 Codex 备份测试为绑定目标成功与无归属旧备份拒删两组）

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.ReadBoundedRegularFileInRoot`、`paths.BoundedReadOptions`、`paths.MaxConfigFileBytes`、`paths.MaxStateFileBytes`
- 产出：`paths.CleanManifestResult`、`paths.CleanManifestOwnedDirDetailed`、`mergeWireStateUnlocked`、`removeWireStateUnlocked`、`scanPiPackagePrevCandidates`、`verifyManagedPiPackageSelfConsistent`、`cleanupPrevPiPackageDir() error`、`isAgentHUDPackageDir(dir string) (bool, error)`、带目标归属校验的 4 类备份与 `FinalizeHostUninstall`

- [x] **步骤 1：写失败测试**
  - `paths/uninstall_cleaner_test.go`：`TestCleanManifestOwnedDirDetailedSeparatesUnlistedModifiedAndReadErrors`（分别构造未列用户文件、摘要失配受管文件、超 `1 MiB` manifest、超 `4 MiB` 或不可读清单资产，验证错误返回且绝不误删失败项）。
  - `settings/pi_settings_test.go`、`codex_settings_test.go`、`skill_and_uninstall_test.go`：
    - `TestConcurrentCrossTargetFirstWireRollbackAndLockOrderSafety`（Pi 内嵌包与 Codex 异目标并发首次接线+回滚，普通 `wire` 与 `unwire` 交错并发验证缺失判定在宿主锁内完成、不遗漏新备份亦不绕过叶锁，以及 Claude/Agy/Codex 并发 `EnsureManagedSkillForUpdate`/`syncManagedSkill` 与普通 `unwire` 无锁序环，加“无备份无 `wire-state` 但宿主存在自有 `statusLine`/Claude hooks 时仍成功移除且不建空 `wire-state/` 目录”断言）。
    - `TestCrossTargetUnwireHooksSkillAndFinalizeRejectMismatchAndPreserveBackup`（覆盖目录 A 留备份后切换 B 执行 `unwire`/`UnwireForUninstall`/`FinalizeHostUninstall`/`EnsureHooksOnly`/`EnsureManagedSkillOnly`/`EnsureManagedSkillForUpdate`，以及损坏备份、无归属历史备份、`package.json` 超 `4 MiB` 错误沿 `matchAgentHUDPiEntry`/`piConflictDigest`/`isValidNonManagedUserPiSource`/`findLocalAgentHUDRepo` 全部 3 条链透传、settings/backup/wire-state 双向读写容量校验）。
  - `settings/pi_embed_wire_test.go`：
    - `TestEnsureEmbeddedPiPackage7StateRecoveryAndUpdateAntiDowngrade`（多 `.prev*` 拒选；唯一合法旧版本 `.prev-1700000000` 在两入口均恢复再升级；唯一高于目标版本候选分别验证：① `EnsureManagedPiPackageForUpdate` 锁内恢复后返 `PostApplyAction{Status: "skipped", Message: "newer_version_preserved"}` 不降级，② `EnsureEmbeddedPiPackage` 恢复后对齐当前内嵌包返回 `updated=true` 且最终 manifest 与逐文件摘要匹配当前内嵌包；同版本内容不同自洽候选恢复后升级 `updated=true` 而与当前内嵌完全一致的同版本 `.prev` 保 `updated=false`；缺失 manifest 拒绝；活动目录存在时优先保现有完整/修复路径；激活+回滚双错同时返回；`cleanupPrevPiPackageDir` 遇读错返错不误删）。
  - `cli/uninstall_cli_test.go`：拆分既有第 323–345 行 Codex 测试为 `TestUninstallCodexBackupAttributionMatchedAndLegacyRejected`。

- [x] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli -run "TestCleanManifestOwnedDirDetailed|TestConcurrentCrossTarget|TestCrossTargetUnwireHooksSkill|TestEnsureEmbeddedPiPackage7State|TestUninstallCodexBackupAttribution"`
  预期：编译或断言失败。

- [x] **步骤 3：最小实现**
  - 按 Spec 关键决策第 4 节与权威接口表完成 `paths/manifest_leaf.go` 与 `settings/` 全部改动。

- [x] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=1 go test -race -count=1 ./internal/adapter/outbound/storage/settings` + `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUninstall|TestUninstallCodexBackupAttribution"` + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T05): enforce full acyclic host lock order, bounded manifest cleaner, backup attribution, and pi 7-state recovery"`

红转绿记录：先行红绿。红态：`paths`/`settings` 缺失 T05 新符号编译失败，`cli` `TestUninstallCodexBackupAttributionMatchedAndLegacyRejected/legacy_unattributed_backup_rejected_fail_closed` 断言失败（`legacy unattributed codex backup MUST fail closed, got exit 0`）；最小实现后目标测试 25/25（`-race` 与 `CGO_ENABLED=0`）、`settings` 全包 86/86（`-race`）、`cli` `TestUninstall*` 11/11（`-race`）、`go vet ./...`、`TestASTArchitectureBoundaries` 全部通过。

---

### 任务 6：卸载日志纯函数语义一致性校验、`SaveJournal` 写侧上限与 `PreservedPaths` 全路径归属校正

**交付与验证**：将 `BuildInitialUninstallJournalSteps` 与 `ValidateUninstallJournal` 下沉至 `internal/port` 共享单一规则源（合法状态矩阵完整纳入 `blocked_by_prior_failure` 保留 binary 检查点与全/空三元组约束，`Plan` 与 `runPreCheck` 均校验 `s.daemonCtrl != nil`），落地 `LoadJournal`（`os.Root`）与 `SaveJournal` 对称 `1 MiB` 上限（超限保留旧有效日志），并实现 `reconcilePreservedPaths` 覆盖无 purge 归属（`host.pi`/`daemon.shutdown`）、二次清理合并（`AffectedPaths` 与顶层 `ManualFollowups`）、`finalize_failed` 保留日志与 `--resume`。对应 Spec「卸载日志纯函数语义一致性校验」与「卸载报告 `PreservedPaths` 成功、失败与恢复全路径一致性」。

**文件**：
- 创建：`internal/port/uninstall_journal_validate.go`（`BuildInitialUninstallJournalSteps`、`ValidateUninstallJournal`）
- 创建：`internal/port/uninstall_journal_validate_test.go`
- 修改：`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`（`LoadJournal` 保留 `os.Root` 改用 `ReadBoundedRegularFileInRoot(..., {MaxBytes: MaxStateFileBytes, StrictSnapshot: true, RejectSymlink: true})` 并调 `port.ValidateUninstallJournal(j, false)`；`SaveJournal` 写前校验 `<= MaxStateFileBytes` 超限返错且不破坏旧有效日志）
- 修改：`internal/app/uninstall_service.go`（改调 `port.BuildInitialUninstallJournalSteps`；`Plan` 与 `runPreCheck` 均调用 `port.ValidateUninstallJournal(journal, s.daemonCtrl != nil)`，`Plan` 写入 `BlockingReasons` 保 `plan.OK=false, err==nil`；Finalize 捕获并合并二次 `data_residuals` 返回值与 `RemoveShutdownReceipt` 错，失败置 `OK=false`/`finalize_failed` 且保留日志；实现并统一调用 `reconcilePreservedPaths`）
- 测试：`internal/port/uninstall_journal_validate_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/app/phase3_app_test.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`

**接口**：
- 消费：`paths.ReadBoundedRegularFileInRoot`、`paths.BoundedReadOptions`、`paths.MaxStateFileBytes`、目标受验 `FinalizeHostUninstall`（T05）
- 产出：`port.BuildInitialUninstallJournalSteps`、`port.ValidateUninstallJournal`、`UninstallService.reconcilePreservedPaths`

- [x] **步骤 1：写失败测试**
  - `port/uninstall_journal_validate_test.go`、`paths/uninstall_cleaner_test.go` & `app/phase3_app_test.go`：
    - `TestUninstallJournalValidationPositiveThreeResumeAndNegativeMatrix`（正向覆盖：连续恢复 `in_progress`+`BinaryDeleteAttempted=true`→`failed`→域锁争用 `blocked_by_prior_failure`→成功、以及 `in_progress`+`BinaryRemoved=true`→`resume skipped`→`finalize_failed`→`resume success`、单/部分/全宿主、各 purge 组合、有无 daemonCtrl、历史 V1 缺可选字段、已完成 daemon 留三元组；磁盘恢复负向覆盖：磁盘已有超 `1 MiB` 日志、空步骤、重排 Phase B、重复步骤、`daemon.shutdown` 缺失/改名、非 binary 步骤带 binary 检查点、`BinaryRemoved && !BinaryDeleteAttempted`、半残锁存三元组，并验证 `Plan` 与 `Apply(Resume: true)` 一致拒绝且 `Plan` 返 `plan.OK=false, err==nil`；独立写侧测试 `TestSaveJournalOversizedPreservesPreviousValidJournal`：断言 `SaveJournal` 超 `1 MiB` 返 `ErrFileTooLarge`、磁盘旧有效日志字节不变且仍可被 `LoadJournal`/`Plan`/`Apply(Resume: true)` 正常加载恢复）。
  - `app/phase3_app_test.go` & `cli/uninstall_cli_test.go`：
    - `TestUninstallPreservedPathsReconciledAcrossSuccessNoPurgeFailureAndResume`（验证：① Finalize 全删成功后 `PreservedPaths` 剔除已删路径；② 无 purge 与部分 `--purge-config`（不含 `purge.data_residuals`/`purge.cache`）卸载删 Pi 备份或收据失败时按步骤存在性归属 `host.pi`/`daemon.shutdown`、`OK=false`/`finalize_failed` 且保留日志；③ `--purge all` 二次 `data_residuals` 成功合入 `AffectedPaths` 与顶层 `ManualFollowups`，失败则保留路径与日志；④ 他宿主保留备份跳过二次清理保原备份；⑤ 删日志失败后 `--resume` 从可信来源重建并校正已追踪暂保路径）。

- [x] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/port ./internal/adapter/outbound/storage/paths ./internal/app ./internal/adapter/inbound/cli -run "TestUninstallJournalValidationPositiveThreeResume|TestSaveJournalOversizedPreservesPreviousValidJournal|TestUninstallPreservedPathsReconciled"`
  预期：编译或断言失败。

- [x] **步骤 3：最小实现**
  - 按 Spec 关键决策第 5 节实现 `internal/port/uninstall_journal_validate.go`，更新 `paths/uninstall_cleaner.go` 与 `app/uninstall_service.go`。

- [x] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T06): share journal validation with blocked checkpoints, bound SaveJournal, and reconcile PreservedPaths"`

红转绿记录：先行红绿。红态：`port`/`paths`/`app` 缺失 `port.BuildInitialUninstallJournalSteps`/`port.ValidateUninstallJournal` 与 `reconcilePreservedPaths` 编译失败，`cli` `TestUninstallPreservedPathsReconciledCLI` 断言失败（`deleted pi-wire.json leaked into purge.data_residuals.PreservedPaths`）；最小实现后目标测试 51/51（`-race` 与 `CGO_ENABLED=0`）、`cli` `TestUninstall|TestPlan4Review` 18/18（`-race`）、`go vet ./...`、`TestASTArchitectureBoundaries` 全部通过。

---

## 执行记录

- **隔离工作区**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-30-02-lightweight-storage-and-ipc-hardening`
- **特性分支**：`plan/2026-12-30-02-lightweight-storage-and-ipc-hardening`（起点 `07fe540`）
- **偏差**：
  - T02 小偏差（已获批契约对齐）：① `pricing/catalog_store_test.go:32` 原测试断言 L2 EX 锁下 `CatalogStore.Save` 静默返回 `nil`，按 Spec 与 T02 已获批契约更新为断言返回 `port.ErrUninstallInProgress`；② `internal/app/render_service.go:1931` 增补热路径过滤 `port.ErrUninstallInProgress`，确保 `QuotaSnapshotStore.SaveArbitrated` 对显式同步返 `ErrUninstallInProgress` 的同时保留热路径 0ms 降级不污染 daemon 持久化错误计数。
  - T03 小偏差（已获批契约对齐）：① `paths/socket_test.go:22` 原短 `XDG_RUNTIME_DIR` 断言按方案 B 契约更新为 `/run/user/1000/agent-hud/d-<hash[:12]>.sock`；② `daemon/server_test.go:37` `newTestDaemonEnv` 将测试 `cacheDir` 置入 `sockDir` 内使 `d.sock` 满足缓存目录隔离语义；③ `daemon/shutdown_test.go:494` `startFakeAckListener` 注入匹配 `CacheDirHash` 保留 `waitForDaemonExit` 测试覆盖意图；④ `adapters/pi/__tests__/{t05_pi_v2_migration_and_capability,phase2_telemetry_branch}.test.ts` 按 T03 计划为既有 mock daemon 夹具注入匹配 `cacheDirHash`。
  - T05 小偏差（计划内契约对齐与测试文件落点）：① 按 T05 计划为 `cli/uninstall_cli_test.go:323` 原 Codex 双字段消费夹具补充 `settingsPath: canonCodexCfg` 并新增 `TestUninstallCodexBackupAttributionMatchedAndLegacyRejected` 拆分覆盖绑定成功与无归属旧备份拒删；② `paths` 与 `settings` 新增测试独立建文件（`paths/manifest_leaf_test.go`、`settings/t05_hardening_test.go`、`settings/pi_extract_t05_test.go`），测试函数名与全部覆盖点完全一致。
  - T06 小偏差（已获批契约对齐与测试文件落点）：① `cli/plan4_review_fixes_test.go:108` 原 `resume_reunwires_installed_managed_skill` 夹具在 `cli.NewDefaultRunner`（`daemonCtrl != nil`）下手工构造了缺失 `daemon.shutdown` 步骤的日志，按 T06 契约补齐 `{ID: "daemon.shutdown", Phase: "phase_a", Target: "daemon", Status: "pending"}` 保留原 skill 重卸载断言；② `app` 新增 T06 测试独立建文件 `internal/app/uninstall_t06_test.go`（`package app` 同步覆盖 `UninstallService` 公共入口与 `reconcilePreservedPaths`）。
- **任务外发现**：
  - 独立收尾审查（只读双视角：正确性与 Spec 符合性 + 质量与项目规范）无高严重性发现；已核实并修补 4 项中严重性与 5 项低严重性发现（含 `EnsureManagedPiPackageForUpdate` `not_installed` 移入 `pi-package.lock` 临界区并补复现测试、清理 `settings/` 6 个未导出死方法以兼容 CI `golangci-lint`、修复两处 T05 测试 Windows 二进制名并收紧 `EnsureManagedSkillForUpdate` 跨目标失败断言、`piSwapRenameHook` 读写锁保护、`.manifest.json` 不归入 `PreservedUnlisted`、`wire_state.go` `%w` 错误链、Windows 无权限 symlink 兼容与 Pi `rawEnv` 对齐）。
  - 审查疑点记存：`app/repair_service.go` 仅在 `cli/root.go`（`doctor --fix` 入口）前阻断非法 Socket（符合 T03 计划范围）；若未来有非 CLI 库调用方直接调用 `RepairService.Repair`，可另行评估是否在服务层增补前置探测。
- **Requirement 对账**：
  | Requirement | 对应任务 | 目标测试（已验证） | 状态 |
  |---|---|---|---|
  | 统一有界读取与写侧容量守卫（ADDED） | T01, T02, T03, T05, T06 | `TestReadBoundedRegularFileMatrixAndRoot`、`TestOversizedJSONCConfigRejectedWithoutTruncationAndPreservesValidUndoErrorChain`、`TestCustomLocaleExceeding2MiBIgnoredWithoutOOM`、`TestPricingCatalog4MiBSymmetricReadWriteWithRealisticFullSample`、`TestSyncQuotaChecksAllWriteKeysSecondKeyFailureAndSaveArbitratedFailure`、`TestUpdateStateAllWritePathsCorruptStage2VerifyAndMirrorLeaseFailure`、`TestQuotaSnapshotCorruptOrOversizedV2DoesNotFallbackToV1OnSave`、`TestSweeperSkipsProtectedUpdateStageAndIncrementsIncompleteDomainsOnCorruptOrOversizedState`、`TestBoundedHostPiCompactionConfig`/`ClaudeEffort`/`WorkspaceConfig`、`TestSaveJournalOversizedPreservesPreviousValidJournal` | 已交付 |
  | 跨平台默认 Socket 路径与控制字符全破坏性入口前置拒绝（MODIFIED） | T03 | `TestShortXDGRuntimeDirPerCacheDirAnd95_96_97UTF8BoundaryMatchesTS`、`TestSocketControlCharRejectedAcrossAll4Entries`、`TestInvalidSocketEnvBlocksDaemonDoctorFixAndUninstallBeforeAnySideEffect`、`TestLegacyRuntimeSocketJournalDriftEmitsManualResumeHint`、Pi `daemon_ipc_e2e.test.ts` | 已交付 |
  | 跨语言 `CacheDirHash` 握手校验与全路径兼容控制（ADDED） | T03 | `TestCacheDirHashCrossLanguageVectors`、`TestFreshUninstallRejectsMissingOrMismatchedCacheDirHashBeforeOnBeforeIPC`、`TestLatchedResumeAllowsMatchedRetryAndRejectsMissingOrMismatched`、`TestShutdownIfOutdatedRejectsMissingOrMismatchedCacheDirHashInIPCAndPIDFallback`、`TestSharedEndpointStaleSocketNotAutoRemovedAcrossStartupShutdownAndWaitExit`、Pi `daemon_ipc_e2e.test.ts` / `t05_pi_v2_migration_and_capability.test.ts` / `phase2_telemetry_branch.test.ts` | 已交付 |
  | Daemon 周期刷盘有界停止与可信关停收据（MODIFIED） | T04 | `TestStartPeriodicFlushBoundedIdempotentZeroWaitAndTimeout`、`TestRealBlockedLedgerPeriodicFlushFailsReceiptAndBlocksUninstallPhaseB`、`TestLegacyStopPeriodicFlushCallbackBoundedAndReceiptWriteFailureBlocksUninstall`、`TestDaemonCLIOuterDeferDoesNotDoubleBlockAfterBoundedServerStop` | 已交付 |
  | `jsonc` undo 备份读错与回滚错误处理（MODIFIED） | T01 | `TestJSONCUndoReadErrorAndRollbackDeleteErrorPropagated`、`TestOversizedJSONCConfigRejectedWithoutTruncationAndPreservesValidUndoErrorChain` | 已交付 |
  | 宿主共享备份跨目标并发互斥与目标归属校验（ADDED） | T05 | `TestConcurrentCrossTargetFirstWireRollbackAndLockOrderSafety`、`TestCrossTargetUnwireHooksSkillAndFinalizeRejectMismatchAndPreserveBackup`、`TestCrossTargetUnwireHooksSkillAndFinalizePiPackageDirErrorChains`、`TestUninstallCodexBackupAttributionMatchedAndLegacyRejected` | 已交付 |
  | Pi 内嵌包交换中断歧义拒绝与共享清理器有界错误分类（ADDED） | T05 | `TestCleanManifestOwnedDirDetailedSeparatesUnlistedModifiedAndReadErrors`、`TestEnsureEmbeddedPiPackage7StateRecoveryAndUpdateAntiDowngrade`（含锁内 `not_installed` 复现用例） | 已交付 |
  | 卸载日志纯函数语义一致性校验（ADDED） | T06 | `TestUninstallJournalValidationPositiveThreeResumeAndNegativeMatrix`（`port` & `app`）、`TestSaveJournalOversizedPreservesPreviousValidJournal` | 已交付 |
  | 卸载报告 `PreservedPaths` 成功、失败与恢复全路径一致性（MODIFIED） | T06 | `TestUninstallPreservedPathsReconciledAcrossSuccessNoPurgeFailureAndResume`、`TestUninstallPreservedPathsReconciledCLI` | 已交付 |
- **交付方式**：本地合并至 `main` 并清理隔离工作区与特性分支（受影响范围回归 15 Go 包 1,231/1,231 `-race` & `CGO_ENABLED=0` + Pi TS 48/48 全过；A1–A9 代验 9/9 `pass`，详见 `acceptance/acceptance-report.md`）
