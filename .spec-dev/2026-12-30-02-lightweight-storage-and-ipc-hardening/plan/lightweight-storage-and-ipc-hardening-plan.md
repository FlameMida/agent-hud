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
- 保留 `ADR-0013` 已批准并落地的全部锁序、发布恢复、`os.Root` 固定读取（`sweeper.go`/`uninstall_cleaner.go` 绝不退回未固定路径读取）、归属校验与可信关停收据契约。
- 对称读写容量上限（以最终落盘字节含缩进与尾换行为准）：`4 MiB`（`MaxConfigFileBytes`：JSONC/undo、pricing 目录、宿主 settings/hooks/`package.json`、工作区只读配置、固定宿主备份、Pi 单受管资产）、`2 MiB`（`MaxLocaleFileBytes`：自定义 i18n）、`1 MiB`（`MaxStateFileBytes`：sync/update/quota 状态、`wire-state`、受管 `SKILL.md`、Pi `.manifest.json`、卸载日志、关停收据）。
- 短 `XDG_RUNTIME_DIR` 默认 POSIX Socket 采用方案 B `<trim(rt)>/agent-hud/d-<hash[:12]>.sock`（`len >= 96` UTF-8 字节回退 `/tmp/ahud-<uid>/d-<hash[:8]>.sock`），其余 3 条默认分支（Windows 管道、无 `XDG_RUNTIME_DIR` 的 `<cacheDir>/daemon.sock`、长路径回退）不变；`uninstall_cleaner.go` 仅清理 `CacheDir` 内旧 `daemon.sock`，不通配删除 runtime 目录 `d-*.sock`。
- `paths/paths.go` 中超龄 `LockUnknown` 通用锁历史回收分支不在本计划范围内。

**架构与关键取舍**：
- T01 交付 `paths` 统一有界读取原语（含 `os.Root` 与 `RejectSymlink` 选项）并立即打通 `jsonc` 有界读写/undo 错误处理与 `i18n` 有界读取的完整闭环；T02、T03、T05 按真实消费关系依赖 T01，T06 依赖 T01 与 T05，T04 完全独立（无假依赖、无环）。
- T05 严守全局无环锁序 `L1a` < `realTarget.lock` < `hooks.lock` < `{pi-package.lock, skill.lock}` < `wire-state/<host>.json.lock`（Pi 包准备通过内部 `ensureEmbeddedPiPackageLocked` 在叶锁外执行；普通 unwire 的 `removeManagedSkillLocked` 在叶锁外按 `skill.lock → wire-state.lock` 执行；无备份且无 `wire-state` 时普通 unwire 不创建空 `wire-state/` 目录）。详见 Spec「关键决策」。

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
| `internal/adapter/outbound/storage/paths`（`bounded_read.go`） | `const (MaxConfigFileBytes int64 = 4 << 20; MaxLocaleFileBytes int64 = 2 << 20; MaxStateFileBytes int64 = 1 << 20)`；`var (ErrFileTooLarge, ErrNotRegularFile, ErrFileChangedDuringRead, ErrSymlinkRejected, ErrInvalidSocketPath error)`；`type BoundedReadOptions struct { MaxBytes int64; StrictSnapshot bool; RejectSymlink bool }`；`func ReadBoundedRegularFile(path string, opts BoundedReadOptions) ([]byte, error)`；`func ReadBoundedRegularFileInRoot(root *os.Root, rel string, opts BoundedReadOptions) ([]byte, error)` |
| `internal/adapter/outbound/storage/paths`（`socket.go`） | `type ResolvedSocketTarget struct { Path string; Explicit bool; Isolated bool }`；`func ValidateSocketPath(raw string) (string, error)`；`func ResolveRuntimeSocketTarget(env map[string]string) (ResolvedSocketTarget, error)`；`func ResolveRuntimeSocketTargetForOS(goos string, uid int, env map[string]string, cwd string) (ResolvedSocketTarget, error)`；`func ResolveRuntimeSocketPath(env map[string]string) (string, error)`；`func CacheDirForOS(goos string, env map[string]string) string`；`func NormalizeCacheDirForHash(goos, cacheDir, cwd string) string`；`func CacheDirHashFromDir(goos, cacheDir, cwd string) string`；`func CacheDirHashForOS(goos string, env map[string]string, cwd string) string`；`func IsCacheIsolatedSocketPath(goos, sockPath string, env map[string]string, cwd string) bool` |
| `internal/port`（`inbound.go`、`outbound.go`、`uninstall_journal_validate.go`） | `inbound.go`: `DaemonCheck.CacheDirHash string`（`json:"-"`）、`UninstallJournalTargets.SocketPathError string`（`json:"-"`）；`outbound.go`: `DaemonTargetInfo.CacheDirHash string`（`json:"-"`）、`SyncStateStore.LoadStateChecked(stateKey string) (SyncState, bool, error)`、`UpdateStateStore.LoadStateChecked() (UpdateState, bool, error)`、`ArchiveDownloadRequest.OnMirrorAttempt func() error`；`uninstall_journal_validate.go`: `func BuildInitialUninstallJournalSteps(eff UninstallJournalRequest, includeDaemon bool) []UninstallJournalStep`、`func ValidateUninstallJournal(j UninstallJournal, requireDaemonStep bool) error` |
| `internal/adapter/outbound/storage/cache` | `var ErrPeriodicFlushStopTimeout error`；`func (l *CostLedger) StartPeriodicFlushBounded(ctx context.Context, interval time.Duration) func(timeout time.Duration) error`；`func (s *QuotaSnapshotStore) loadV2OrSeedV1Checked(scopeKey string) (snap quotaSnapshotV2, existedV2 bool, futureSchema bool, err error)` |
| `internal/adapter/inbound/daemon` | `HelloResponse.CacheDirHash string`（`json:"cacheDirHash,omitempty"`）；`PongResponse.CacheDirHash string`（`json:"cacheDirHash,omitempty"`）；`ServerConfig.SocketIsolated *bool`、`ServerConfig.StopPeriodicFlushBounded func(time.Duration) error`；`func NewControllerWithTarget(target paths.ResolvedSocketTarget, cacheDir string, socketErr error) *Controller`；`func ProbeWithExpectedCacheDir(ctx context.Context, socketPath, expectedCacheDirHash string, timeout time.Duration) (port.DaemonCheck, error)` |
| `adapters/pi/client.ts` | `export function validateSocketPath(raw: string): string`；`export function resolveSocketPath(env?, platform?, uid?): string`（短 `XDG_RUNTIME_DIR` 产 `d-<hash[:12]>.sock`，非法控制字符抛错）；`export function normalizeCacheDirForHash(platform: NodeJS.Platform, cacheDir: string, cwd?: string): string`；`export function resolveCacheDirHash(env?, platform?, cwd?): string`；`export function isCacheIsolatedSocketPath(platform, sockPath, env?, cwd?): boolean` |
| `internal/adapter/outbound/storage/settings` | `piWireRecord.SettingsPath string`、`codexProviderBackup.SettingsPath string`、`statusLineBackup.SettingsPath string`、`agyHooksBackup.TargetPath string`（均 `omitempty`）；`func (s *JSONSettingsStore) mergeWireStateUnlocked(host string, fn func(*WireStateRecord)) error`（前置：已持 `acquireWireStateLock(host)`）；`func (s *JSONSettingsStore) removeWireStateUnlocked(host string) error`（前置：已持 `acquireWireStateLock(host)`）；`func ensureEmbeddedPiPackageLocked(dataDir string, fsys fs.FS, version string) (string, bool, error)`（前置：已持 `L1a (SH)`，叶锁外调用）；`func verifyManagedPiPackageSelfConsistent(pkgDir string) error`；`func cleanupPrevPiPackageDir(prevDir, activePkgDir string, expectedDigests map[string]string) error`；`func isAgentHUDPackageDir(dir string) (bool, error)` |
| `internal/app` | `func reconcilePreservedPaths(steps []port.UninstallJournalStep, trackedProtected []string, secondResiduals *port.PurgeStepResult, deletedPaths map[string]bool) ([]port.UninstallJournalStep, []string)` |

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 `paths` 有界读取原语、`jsonc` undo 显式错误处理与 `i18n` 有界读取 | — | — | `BoundedReadOptions`、`ReadBoundedRegularFile`、`ReadBoundedRegularFileInRoot`、哨兵错与上限常量、`jsonc` `writeWithUndoRollback`、`i18n` 2 MiB 读取 |
| T02 定价/同步/更新/配额/清扫与宿主只读器的对称容量边界与错误感知读 | T01 | `ReadBoundedRegularFile`、`ReadBoundedRegularFileInRoot`、`Max*FileBytes` | `SyncStateStore.LoadStateChecked`、`UpdateStateStore.LoadStateChecked`、`OnMirrorAttempt func() error`、`loadV2OrSeedV1Checked`、多键校验与持久化失败上报、`Sweeper` 保护读取错误保真 |
| T03 跨平台 Socket 隔离、全链路控制字符错误贯通与跨语言 `CacheDirHash` 全路径兼容 | T01 | `ReadBoundedRegularFile`、`MaxStateFileBytes` | `ResolvedSocketTarget`、`ValidateSocketPath`、`ResolveRuntimeSocketTarget*`、`CacheDirHashFromDir`/`CacheDirHashForOS`、`NewControllerWithTarget`、`HelloResponse`/`PongResponse.CacheDirHash`、5 类操作矩阵、TS 镜像与共享向量 |
| T04 Daemon 周期刷盘幂等有界停止与可信失败收据 | — | — | `CostLedger.StartPeriodicFlushBounded`、`ErrPeriodicFlushStopTimeout`、`ServerConfig.StopPeriodicFlushBounded`、停机前置预算切分与旧回调有界包装、CLI 外层非阻塞 `defer`、收据写错可见性 |
| T05 宿主完整无环锁序、共享备份跨目标互斥与归属、写侧容量守卫与 Pi 交换歧义拒绝 | T01 | `ReadBoundedRegularFile`、`MaxConfigFileBytes`、`MaxStateFileBytes` | 4 类备份 `SettingsPath`/`TargetPath`、完整锁序、`mergeWireStateUnlocked`/`removeWireStateUnlocked`、`ensureEmbeddedPiPackageLocked`、`verifyManagedPiPackageSelfConsistent`、`cleanupPrevPiPackageDir() error`、settings/backup/wire-state 写前容量校验 |
| T06 卸载日志纯函数语义一致性校验、`SaveJournal` 写侧上限与 `PreservedPaths` 全路径校正 | T01, T05 | `ReadBoundedRegularFileInRoot`、`MaxStateFileBytes`、目标受验 `FinalizeHostUninstall` | `port.BuildInitialUninstallJournalSteps`、`port.ValidateUninstallJournal`、`SaveJournal` 1 MiB 写前守卫、`UninstallService.reconcilePreservedPaths` |

---

### 任务 1：`paths` 有界读取原语、`jsonc` undo 显式错误处理与 `i18n` 有界读取

**交付与验证**：在 `paths` 提供带常规文件校验、`maxBytes+1`、可选 `StrictSnapshot` 与 `RejectSymlink` 的有界读取原语（含 `os.Root` 版本），打通 `jsonc` `4 MiB` 对称读写与 `writeWithUndoRollback` 错误透传以及 `i18n` `2 MiB` 自定义词典有界读取。对应 Spec「统一有界读取与写侧容量守卫」（JSONC Scenario）与「`jsonc` undo 备份读错与回滚错误处理」。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/bounded_read.go`
- 创建：`internal/adapter/outbound/storage/paths/bounded_read_test.go`
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`readFingerprint`、`LoadEffective` 保留 `%w` 包装 `ErrFileTooLarge`、`Undo`、`writeWithUndoRollback`、`readFileOrEmpty`、写前 `4 MiB` 校验）
- 修改：`internal/adapter/outbound/storage/jsonc/patch.go`（`Patch` 统一改调 `writeWithUndoRollback` 并校验 `4 MiB` 写前上限）
- 修改：`internal/adapter/outbound/i18n/translator.go`（`NewEmbedTranslator`、`NewEmbedTranslatorWithReadFile` 默认读函数改用 `paths.ReadBoundedRegularFile(p, paths.BoundedReadOptions{MaxBytes: paths.MaxLocaleFileBytes})`）
- 测试：`internal/adapter/outbound/storage/jsonc/store_test.go`、`internal/adapter/outbound/i18n/translator_test.go`

**接口**：
- 消费：无
- 产出：`paths.MaxConfigFileBytes`、`paths.MaxLocaleFileBytes`、`paths.MaxStateFileBytes`、`paths.ErrFileTooLarge`、`paths.ErrNotRegularFile`、`paths.ErrFileChangedDuringRead`、`paths.ErrSymlinkRejected`、`paths.BoundedReadOptions`、`paths.ReadBoundedRegularFile`、`paths.ReadBoundedRegularFileInRoot`

- [ ] **步骤 1：写失败测试**
  - `paths/bounded_read_test.go`：`TestReadBoundedRegularFileMatrixAndRoot`——覆盖：① 空文件且 `MaxBytes==0` 合法返回空切片；② 精确等于 `MaxBytes`（`StrictSnapshot=true` 与 `false`）成功；③ `MaxBytes+1` 返回 `ErrFileTooLarge` 且返回切片为 `nil`；④ 目录返回 `ErrNotRegularFile`；⑤ `RejectSymlink=true` 拒 symlink 返 `ErrSymlinkRejected` 而 `RejectSymlink=false` 允许合法指向普通文件的 symlink；⑥ 不存在返 `os.ErrNotExist`；⑦ `ReadBoundedRegularFileInRoot` 同等表现；⑧ test hook 模拟短读、读取期增长刚好跨上限（返 `ErrFileTooLarge`）、读取期增长未跨上限（返 `ErrFileChangedDuringRead`）及哨兵读遇非 EOF 错。
  - `jsonc/store_test.go`：
    - `TestOversizedJSONCConfigRejectedWithoutTruncationAndPreservesValidUndoErrorChain`（对应 Scenario：合法 JSON 对象前缀 + 尾随空白/注释达 `4 MiB + 1`：① 无合法 undo 时 `LoadEffective`/`Patch` 返 `ErrFileTooLarge` 且不覆写原文件；② 存在合法 undo 时 `LoadEffective` 返 `ErrConfigRecoveredFromUndo` 且 `errors.Is(err, paths.ErrFileTooLarge)` 为 `true`；③ 双向写侧验证超 `4 MiB` 写入被拒）。
    - `TestJSONCUndoReadErrorAndRollbackDeleteErrorPropagated`（对应 Scenario：① `config.jsonc` 与 `config.jsonc.undo` 均存在且 undo 不可读/超限时 `Save`/`Patch` 立即返错且不改配置、不删原 undo；② `!exists` 首次建配置不因旧 undo 目录而误读；③ 无旧 undo 时主写失败且删除新 undo 失败时返回 `errors.Join` 组合错）。
  - `i18n/translator_test.go`：`TestCustomLocaleExceeding2MiBIgnoredWithoutOOM`——构造 `2 MiB + 1` 自定义 locale，验证不解析截断前缀并安全回退内置词典。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/i18n -run "TestReadBoundedRegularFileMatrixAndRoot|TestOversizedJSONCConfigRejected|TestJSONCUndoReadErrorAndRollback|TestCustomLocaleExceeding2MiB"`
  预期：测试失败（原语尚不存在、`jsonc` 未限流且吞掉 undo 读/回滚错）。

- [ ] **步骤 3：最小实现**
  - 实现 `paths/bounded_read.go`：按 `RejectSymlink` 决定前置 `Lstat`/`root.Lstat`；句柄 `f.Stat()` 拒绝非普通文件与 `sz > MaxBytes`；`StrictSnapshot=true` 走 `io.ReadFull` + 1 字节哨兵（区分 `io.EOF`、非 EOF 读错与增长跨上限/未跨上限）；`StrictSnapshot=false` 走 `io.LimitReader(f, MaxBytes+1)`，超限返 `nil, ErrFileTooLarge`。
  - 改造 `jsonc/store.go` 与 `jsonc/patch.go`：全部配置与 undo 读取改用 `ReadBoundedRegularFile(..., {MaxBytes: MaxConfigFileBytes, StrictSnapshot: true})`；写前校验 `int64(len(newBytes)) <= MaxConfigFileBytes`；`Patch` 复用 `writeWithUndoRollback`；仅 `exists` 时读旧 undo，非 `os.ErrNotExist` 返错，回滚写/删失败经 `errors.Join` 返回；`LoadEffective` 恢复错误改为 `%w` 保留原始 `ErrFileTooLarge`。
  - 改造 `i18n/translator.go` 默认读函数使用 `2 MiB` 有界读取。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): add bounded regular file readers, harden jsonc undo errors and i18n cap"`

红转绿记录：[执行时填写]

---

### 任务 2：定价/同步/更新/配额/清扫与宿主只读器的对称容量边界与错误感知读

**交付与验证**：为定价、同步、更新、配额、清扫器（修正真函数名 `loadActivePendingAttemptStageFiles` 与 `loadActiveJournalReceipts`）及宿主/工作区只读器接入对称有界读写；为同步多写入键、配额持久化错误、更新 `OnMirrorAttempt` 续租错误及清扫器保护清单建立 fail-closed 闭环。对应 Spec「统一有界读取与写侧容量守卫」（同步/更新/配额 Scenario 与 `sweeper` Scenario）。

**文件**：
- 修改：`internal/port/outbound.go`（`SyncStateStore.LoadStateChecked`、`UpdateStateStore.LoadStateChecked`、`ArchiveDownloadRequest.OnMirrorAttempt func() error`）
- 修改：`internal/adapter/outbound/pricing/catalog_store.go`（`4 MiB` 读写上限，`RejectSymlink: true`）
- 修改：`internal/adapter/outbound/sync/state_store.go`（`1 MiB` 读写上限、`RejectSymlink: true`、`LoadStateChecked`）
- 修改：`internal/adapter/outbound/update/state_store.go`（`1 MiB` 读写上限、`RejectSymlink: true`、`LoadStateChecked`）、`internal/adapter/outbound/update/fetcher.go`（检查 `OnMirrorAttempt()` 返回错并立停下载）
- 修改：`internal/app/sync_service.go`（`syncPricing` 与 `syncAgyQuota` 对全部去重写入键与 fetch 后 `resolvedScope` 键先执行 `LoadStateChecked`；处理 `SaveArbitrated`/`Save`/`catalogStore.Save`/`SaveState` 错误，持久化失败返回 `failed` 不虚报 `updated`）
- 修改：`internal/app/update_service.go`（Stage 1 初始加载、首次写 `PendingAttempt`、下载前/镜像 `OnMirrorAttempt` 续租、Stage 2 `VerifyAttempt`/`OnCommitted`/失败清理均使用 `LoadStateChecked` 与显式租约写错中止，不掩盖原始持久化错误）
- 修改：`internal/app/sync_service_test.go`、`internal/app/render_update_test.go`、`internal/app/update_service_test.go`、`internal/adapter/outbound/update/fetcher_test.go`（补齐 `LoadStateChecked` 与 `OnMirrorAttempt func() error` 签名）
- 修改：`internal/adapter/outbound/storage/cache/quota_snapshot.go`（`1 MiB` 读写上限、`RejectSymlink: true`、`loadV2OrSeedV1Checked` 在 `SaveArbitrated` 拒覆损坏/超限 V2，只读 `Load*` 允许降级）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（`loadActivePendingAttemptStageFiles` 与 `loadActiveJournalReceipts` 保留 `os.Root` 改调 `ReadBoundedRegularFileInRoot(..., {MaxBytes: MaxStateFileBytes, StrictSnapshot: true, RejectSymlink: true})` 并返回 `(map[string]struct{}, error)`；遇错或数据域锁未获跳过对应保护范围并递增 `IncompleteDomains`）
- 修改：`internal/adapter/outbound/host/pi/settings_compaction.go`、`internal/adapter/outbound/host/claude/effort_settings.go`、`internal/adapter/outbound/collector/workspace/collector.go`（改调 `ReadBoundedRegularFile(..., {MaxBytes: MaxConfigFileBytes})`）
- 测试：`pricing/catalog_store_test.go`、`sync/state_store_test.go`、`update/state_store_test.go`、`update/fetcher_test.go`、`cache/quota_snapshot_v2_test.go`、`paths/sweeper_test.go`、`app/sync_service_test.go`、`app/update_service_test.go`、`host/pi/*_test.go`、`host/claude/*_test.go`、`collector/workspace/*_test.go`

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.ReadBoundedRegularFileInRoot`、`paths.BoundedReadOptions`、`paths.MaxConfigFileBytes`、`paths.MaxStateFileBytes`
- 产出：`port.SyncStateStore.LoadStateChecked`、`port.UpdateStateStore.LoadStateChecked`、`port.ArchiveDownloadRequest.OnMirrorAttempt func() error`、`cache.QuotaSnapshotStore.loadV2OrSeedV1Checked`

- [ ] **步骤 1：写失败测试**
  - `app/sync_service_test.go` & `sync/state_store_test.go`：
    - `TestSyncQuotaChecksAllWriteKeysAndFailsWhenSecondKeyCorruptOrSaveArbitratedFails`（对应 Scenario：① `quota-<scope>.json` 有效但 `quota-agy-last.json` 损坏/超 `1 MiB` 时拒绝覆盖；② `SaveArbitrated` 因 V2 损坏返错时 `SyncService` 返回 `failed` 而非 `updated` 且不写成功时间戳；③ 写侧超 `1 MiB` 被拒且成功写出的文件可回读）。
  - `app/update_service_test.go` & `update/state_store_test.go` & `update/fetcher_test.go`：
    - `TestUpdateStateOversizedCorruptAndMirrorLeaseRenewalFailureAbortStage1`（验证 `update.json` 超 `1 MiB`/损坏拒写；首次写 `PendingAttempt` 失败、第二镜像 `OnMirrorAttempt` 续租失败、提交前续租失败均中止 Stage 1 且不掩盖原持久化错误）。
  - `cache/quota_snapshot_v2_test.go`：`TestQuotaSnapshotCorruptOrOversizedV2DoesNotFallbackToV1OnSave`（V2 损坏/超 `1 MiB` 且存在有效 V1 时，`SaveArbitrated` 返错且不覆写 V2，只读 `Load*` 允许降级；写侧超 `1 MiB` 被拒）。
  - `pricing/catalog_store_test.go`：`TestPricingCatalog4MiBSymmetricReadWriteWithFullOptionalFields`（用含全部长上下文可选字段与长模型 ID 的真实格式样本验证双向读写，并验超 `4 MiB` 读/写均被拒）。
  - `paths/sweeper_test.go`：`TestSweeperSkipsProtectedUpdateStageAndIncrementsIncompleteDomainsOnCorruptOrOversizedState`（对应 Scenario：`update.json` 超 `1 MiB`/损坏时保留 `update-stage/` 中本可清理的暂存文件并递增 `IncompleteDomains`；`uninstall-journal.json` 超 `1 MiB`/损坏时 `loadActiveJournalReceipts` 返错并递增 `IncompleteDomains`）。
  - `host/pi`、`host/claude`、`collector/workspace` 测试：验证超 `4 MiB` 的宿主/工作区配置文件安全跳过不 OOM。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/adapter/outbound/update ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/collector/workspace ./internal/app -run "TestSyncQuotaChecksAllWriteKeys|TestUpdateStateOversizedCorrupt|TestQuotaSnapshotCorruptOrOversized|TestPricingCatalog4MiBSymmetric|TestSweeperSkipsProtected|TestBoundedHostOrWorkspace"`
  预期：断言或编译失败（当前缺 `LoadStateChecked`、忽略 `SaveArbitrated` 错、`OnMirrorAttempt` 无错误返回、sweeper 吞错返 `nil`）。

- [ ] **步骤 3：最小实现**
  - 更新 `port/outbound.go`、`sync/state_store.go`、`update/state_store.go`、`update/fetcher.go`、`app/sync_service.go`、`app/update_service.go`、`cache/quota_snapshot.go`、`pricing/catalog_store.go`、`paths/sweeper.go` 及 3 处只读采集器。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T02): enforce symmetric size caps, multi-key sync checks, mirror lease errors, and sweeper protection"`

红转绿记录：[执行时填写]

---

### 任务 3：跨平台 Socket 隔离、全链路控制字符错误贯通与跨语言 `CacheDirHash` 全路径兼容

**交付与验证**：落地短 `XDG_RUNTIME_DIR` 方案 B（`d-<hash[:12]>.sock`，`>= 96` UTF-8 字节回退），在全部 4 个入口与 CLI/Controller/Uninstall 依赖装配全链路贯通控制字符错误（杜绝非法端点被折成 `not_running`），严格分离端点哈希与基于实际 `CacheDir` 的跨语言 `CacheDirHash` 规范，落地 5 类操作 `matched/missing/mismatched` 兼容矩阵与共享陈旧 Socket 归属保护，并为关停收据读写接入 `1 MiB` 对称上下限。对应 Spec「跨平台默认 Socket 路径与控制字符全链路拒绝」与「跨语言 `CacheDirHash` 握手校验与全路径兼容控制」。

**文件**：
- 修改：`internal/adapter/outbound/storage/paths/socket.go`（`ResolvedSocketTarget`、`ValidateSocketPath`、`ResolveRuntimeSocketTarget*`、`ResolveRuntimeSocketPath`、短 `XDG_RUNTIME_DIR` 改 `d-<hash[:12]>.sock`、`CacheDirForOS`、`NormalizeCacheDirForHash`、`CacheDirHashFromDir`、`CacheDirHashForOS`、`IsCacheIsolatedSocketPath`）
- 修改：`internal/port/inbound.go`（`DaemonCheck.CacheDirHash`、`UninstallJournalTargets.SocketPathError`）、`internal/port/outbound.go`（`DaemonTargetInfo.CacheDirHash`）
- 修改：`internal/adapter/inbound/daemon/protocol.go`（`HelloResponse.CacheDirHash`、`PongResponse.CacheDirHash`）
- 修改：`internal/adapter/inbound/daemon/server.go`（`ServerConfig.SocketIsolated`；`hello`/`ping` 填 `CacheDirHash`；首次 Probe 与 listen 重试 Probe 校验 `CacheDirHash`；`!isolated` 时禁删陈旧 Socket；`writeShutdownReceiptAtomic` 校验 `<= 1 MiB` 并显式返回写错）
- 修改：`internal/adapter/inbound/daemon/shutdown.go`（`NewControllerWithTarget` 持 `socketErr`/`isolated`；`socketErr != nil` 直接返 `failed/invalid_socket_path`；`Shutdown` 与 `ShutdownIfOutdated` 执行 5 类兼容矩阵与共享陈旧 Socket 拒删；`InspectLastShutdownReceipt` 用 `ReadBoundedRegularFile(..., {MaxBytes: MaxStateFileBytes, StrictSnapshot: true, RejectSymlink: true})`）
- 修改：`internal/adapter/inbound/cli/root.go`（装配期 `ResolveRuntimeSocketTarget(env)` 保留 `sockErr` 传入 `NewControllerWithTarget`、prober 与 `daemon` 子命令；`render`/`hook` 热路径不变）
- 修改：`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`（`ResolveBaseTargets` 调用 `ResolveRuntimeSocketTarget(c.env)` 填充 `SocketPath` 与 `SocketPathError`；`uninstall_cleaner.go` 仅清 `CacheDir` 内旧 `daemon.sock`）
- 修改：`internal/app/uninstall_service.go`（`Plan`/`Apply` 锁前检查 `baseTargets.SocketPathError != ""` 零 `paths` 依赖即 fail-closed 拒建日志与宿主修改；对历史日志冻结旧 `<rt>/agent-hud/daemon.sock` 的 `socketPath` 漂移输出可执行原环境 `AGENT_HUD_SOCKET` 恢复指引；`resolveLatchedDaemonStep` 保留同实例 `matched` 新 `retryReqID` 重试并在 `missing`/`mismatched` 拒绝新关停）
- 修改：`adapters/pi/client.ts`（`validateSocketPath`、`resolveSocketPath` 方案 B、`normalizeCacheDirForHash`、`resolveCacheDirHash`、`isCacheIsolatedSocketPath`、`opts.socketPath` 控制字符抛错；在 `performHandshake` 统一执行 `CacheDirHash` 校验覆盖首次与 spawn 后连接，落实 Pi 自动升级与普通连接规则）
- 测试：`paths/socket_test.go`、`daemon/shutdown_test.go`、`daemon/unconditional_shutdown_test.go`、`cli/daemon_cli_test.go`、`cli/uninstall_cli_test.go`、`adapters/pi/__tests__/daemon_ipc_e2e.test.ts`、`adapters/pi/__tests__/t05_pi_v2_migration_and_capability.test.ts`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`（同步更新既有模拟旧 daemon 夹具以保留原有能力升级/PID fallback/telemetry 覆盖，同时新增 `missing`/`mismatched` 负向测试）

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.BoundedReadOptions`、`paths.MaxStateFileBytes`
- 产出：`paths.ResolvedSocketTarget`、`paths.ValidateSocketPath`、`paths.ResolveRuntimeSocketTarget*`、`paths.CacheDirHashFromDir`/`CacheDirHashForOS`、`daemon.NewControllerWithTarget`、`daemon.ProbeWithExpectedCacheDir`、`HelloResponse`/`PongResponse.CacheDirHash`、TS 镜像导出函数

- [ ] **步骤 1：写失败测试**
  - `paths/socket_test.go` & `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`：
    - `TestShortXDGRuntimeDirPerCacheDirAnd95_96_97UTF8BoundaryMatchesTS`（对应 Scenario：短 `XDG_RUNTIME_DIR` 产 `d-<hash[:12]>.sock`、95/96/97 UTF-8 字节与多字节字符边界、保留 Windows 管道与长路径既有公式）。
    - `TestCacheDirHashCrossLanguageVectors`（覆盖相对路径、尾随空格、路径清理、Windows `/`、大小写、UNC、盘符相对返空、空值/HOME 回退、控制字符返空，Go/TS 同一组期望哈希）。
    - `TestSocketControlCharRejectedAcrossAll4Entries`（`AGENT_HUD_SOCKET`、`daemon --socket`、Pi `opts.socketPath` 含 `\n`/`\r`/`\t`/`\x00` 均显式报错）。
  - `cli/daemon_cli_test.go` & `cli/uninstall_cli_test.go`：
    - `TestInvalidSocketEnvBlocksUninstallAndDaemonWithoutMutatingHosts`（对应 Scenario：非法 `AGENT_HUD_SOCKET` 下执行 `uninstall --apply --purge-all --confirm-purge` 返回非 0 与 `invalid_socket_path`，零宿主修改、零日志创建、零清理；`daemon --socket` 退 2；`render`/`hook` 仍退 0）。
    - `TestLegacyRuntimeSocketJournalDriftEmitsManualResumeHint`（冻结旧 `<rt>/agent-hud/daemon.sock` 的历史日志触发漂移阻断并给出 `AGENT_HUD_SOCKET` 手动指引）。
  - `daemon/unconditional_shutdown_test.go` & `daemon/shutdown_test.go`：
    - `TestFreshUninstallRejectsMissingOrMismatchedCacheDirHashBeforeOnBeforeIPC`
    - `TestLatchedResumeAllowsMatchedRetryAndRejectsMissingOrMismatched`
    - `TestShutdownIfOutdatedRejectsMissingOrMismatchedCacheDirHashInIPCAndPIDFallback`
    - `TestSharedEndpointStaleSocketNotAutoRemovedWhileCacheDirLocalStaleSocketRemainsCleanable`
  - `adapters/pi/__tests__/daemon_ipc_e2e.test.ts` & `t05_pi_v2_migration_and_capability.test.ts`：
    - Pi 自动升级拒 `missing`/`mismatched`；Pi 正常连接（含 spawn 后连接）经统一 `performHandshake` 校验 `matched` 放行、`mismatched` 拒绝、`missing` 仅限非显式隔离端点 + `pi_usage_v2`。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli -run "TestShortXDGRuntimeDir|TestCacheDirHashCrossLanguage|TestSocketControlChar|TestInvalidSocketEnvBlocks|TestLegacyRuntimeSocketJournal|TestFreshUninstallRejects|TestLatchedResumeAllows|TestShutdownIfOutdatedRejects|TestSharedEndpointStaleSocket"` 及 `node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts adapters/pi/__tests__/t05_pi_v2_migration_and_capability.test.ts`
  预期：断言失败。

- [ ] **步骤 3：最小实现**
  - 按权威接口表与 Spec 关键决策第 2 节实现 Go 与 TS 侧改动，并同步更新 `t05_pi_v2_migration_and_capability.test.ts`、`phase2_telemetry_branch.test.ts`、`daemon/shutdown_test.go`、`paths/socket_test.go` 中受影响夹具。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `node --test adapters/pi/__tests__/*.test.ts` + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T03): isolate runtime socket per cache dir, propagate socket errors, and enforce cross-language CacheDirHash"`

红转绿记录：[执行时填写]

---

### 任务 4：Daemon 周期刷盘幂等有界停止与可信失败收据

**交付与验证**：为 `CostLedger` 提供幂等有界停止函数，前置 `daemon.Server` 停机总预算切分（防剩余预算 `<=0` 误重置为 `450ms`、兼容旧 `StopPeriodicFlush` 回调的有界执行、正确合并 `ShutdownReport.Errors`/`TimedOut`/`OK` 与持久化收据并处理收据写错可见性），同时消除 `cli/root.go` 外层 `defer` 二次阻塞。对应 Spec「Daemon 周期刷盘有界停止与可信关停收据」。

**文件**：
- 修改：`internal/adapter/outbound/storage/cache/ledger.go`（`ErrPeriodicFlushStopTimeout`、`StartPeriodicFlushBounded`、保留 `StartPeriodicFlush` 包装，补测试写盘阻塞 hook 供真实 `flushMu` 故障注入）
- 修改：`internal/adapter/inbound/daemon/server.go`（`ServerConfig.StopPeriodicFlushBounded`；Step 1 前确定 `shutdownRequestID` 与 `totalBudget`、`teardownStart`；Step 1 执行 `StopPeriodicFlushBounded` 或有界包装的旧 `StopPeriodicFlush` 且仅执行一次；剩余预算 `<=0` 时直接构造超时 `ShutdownReport`；合并周期超时到 `ShutdownReport` 与 `DaemonShutdownReceipt` 强制 `OK=false`/`TimedOut=true`；处理 `writeShutdownReceiptAtomic` 失败错误可见性）
- 修改：`internal/adapter/inbound/cli/root.go`（`startLedgerPeriodicFlushBounded` + `serverStoppedPeriodic atomic.Bool` 使 Server 已等待后外层 `defer` 仅 `0ms` 非阻塞确认，提前退出时有界 `250ms`）
- 测试：`internal/adapter/outbound/storage/cache/ledger_test.go`、`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/inbound/cli/daemon_cli_test.go`

**接口**：
- 消费：无
- 产出：`cache.ErrPeriodicFlushStopTimeout`、`(*cache.CostLedger).StartPeriodicFlushBounded`、`daemon.ServerConfig.StopPeriodicFlushBounded`

- [ ] **步骤 1：写失败测试**
  - `cache/ledger_test.go`：`TestStartPeriodicFlushBoundedIdempotentZeroWaitAndTimeout`——真实阻塞 `CostLedger` 写盘 hook，验证 `stop(50ms)` 返回 `ErrPeriodicFlushStopTimeout`、`stop(0)` 非阻塞立即返回、释放后 `stop(50ms)` 返 `nil`。
  - `daemon/unconditional_shutdown_test.go`：
    - `TestRealBlockedLedgerPeriodicFlushFailsReceiptAndBlocksUninstallPhaseB`（对应 Scenario：用真实 `CostLedger` 写盘阻塞 hook 触发 `flushMu` 竞争，验证 Server 在总预算内返回、`ShutdownReport` 与收据 `OK=false` & `TimedOut=true` & `StageErrors` 含周期超时、卸载返回 `daemon_flush_unverified` 阻断 Phase B 且 `--resume` 换新实例无法清除失败）。
    - `TestLegacyStopPeriodicFlushCallbackBoundedAndReceiptWriteFailureBlocksUninstall`（验证仅注入旧 `StopPeriodicFlush func()` 时既保留原有 `periodic_err` 顺序又不无限挂死；收据写失败返回诊断错误且阻断卸载）。
  - `cli/daemon_cli_test.go`：`TestDaemonCLIOuterDeferDoesNotDoubleBlockAfterBoundedServerStop`（验证 Server 已等待周期刷盘超时后 CLI 外层 `defer` 不再二次阻塞 250ms）。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/cache ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli -run "TestStartPeriodicFlushBounded|TestRealBlockedLedgerPeriodicFlush|TestLegacyStopPeriodicFlushCallback|TestDaemonCLIOuterDefer"`
  预期：编译失败或断言失败。

- [ ] **步骤 3：最小实现**
  - 按 Spec 关键决策第 3 节实现 `cache/ledger.go`、`daemon/server.go` 与 `cli/root.go`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，无竞态与挂起。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T04): add bounded idempotent periodic flush stop with budget-aware fail-closed receipts"`

红转绿记录：[执行时填写]

---

### 任务 5：宿主完整无环锁序、共享备份跨目标互斥与归属、写侧容量守卫与 Pi 交换歧义拒绝

**交付与验证**：落地 Spec 关键决策第 4 节完整无环锁序（分离 Pi 内嵌包准备与普通 unwire 的 skill 操作），全量替换 `settings` 读取为对称有界读取并补齐 settings/hooks/backup/`wire-state` 写前容量校验，为 4 类备份与 `wire-state` 全消费入口补齐目标路径归属与损坏拒覆写，并落实 `pi_extract.go` 7 态恢复矩阵与 `cleanupPrevPiPackageDir() error`。对应 Spec「宿主共享备份跨目标并发互斥与目标归属校验」与「Pi 内嵌包交换中断歧义拒绝与错误可见性」。

**文件**：
- 修改：`internal/adapter/outbound/storage/settings/wire_state.go`（`1 MiB` 严格 + `RejectSymlink` 读写；抽出 `mergeWireStateUnlocked`/`removeWireStateUnlocked`）
- 修改：`internal/adapter/outbound/storage/settings/pi_settings.go`（`piWireRecord.SettingsPath`；`wirePi` 叶锁外调内部 `ensureEmbeddedPiPackageLocked`、叶锁内重读验归属并提交/回滚；`4 MiB` 读写；`isAgentHUDPackageDir` 返 `(bool, error)`；消费 `wsRec.PiPackageSource` 先核目标匹配）
- 修改：`internal/adapter/outbound/storage/settings/codex_settings.go`、`json_settings.go`、`hooks_settings.go`、`skills_settings.go`、`uninstall_host.go`（补 `SettingsPath`/`TargetPath`；按无环锁序在 `wire*`/`unwire*`/`hooks-only`/`skill-only`/`EnsureManagedSkillForUpdate` 中严守叶锁边界且无操作 `unwire` 不建空 `wire-state/`；写前校验最终序列化字节不超 `4 MiB`/`1 MiB`；`codex` 损坏旧备份不再折为无备份；`InspectHostDependencies`/`UnwireForUninstall`/`FinalizeHostUninstall` 全核归属，失配/损坏/无归属历史备份 fail-closed 保留备份并给人工指引）
- 修改：`internal/adapter/outbound/storage/settings/pi_extract.go`（抽出 `ensureEmbeddedPiPackageLocked`；扫描全部 `pi-package.prev` 与 `pi-package.prev-*` 实现 7 态恢复矩阵；`verifyManagedPiPackageSelfConsistent` 校验 `.manifest.json`（`1 MiB`）与单文件（`4 MiB`）摘要自洽支持合法旧版本；激活失败+回滚失败经 `errors.Join` 上报；`cleanupPrevPiPackageDir` 改返 `error`）
- 测试：`settings/pi_settings_test.go`、`codex_settings_test.go`、`skill_and_uninstall_test.go`、`pi_embed_wire_test.go`、`cli/uninstall_cli_test.go`（拆分第 323–345 行 Codex 备份测试为“绑定目标成功部分恢复”与“无归属旧备份 fail-closed 保留”两组）

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.BoundedReadOptions`、`paths.MaxConfigFileBytes`、`paths.MaxStateFileBytes`
- 产出：`mergeWireStateUnlocked`、`removeWireStateUnlocked`、`ensureEmbeddedPiPackageLocked`、`verifyManagedPiPackageSelfConsistent`、`cleanupPrevPiPackageDir() error`、`isAgentHUDPackageDir(dir string) (bool, error)`、带目标归属校验的 4 类备份与 `FinalizeHostUninstall`

- [ ] **步骤 1：写失败测试**
  - `settings/pi_settings_test.go`、`codex_settings_test.go`、`skill_and_uninstall_test.go`：
    - `TestConcurrentCrossTargetFirstWireRollbackAndLockOrderSafety`（对应 Scenario：覆盖 Pi 内嵌包并发异目标首次接线与失败回滚、Codex 并发异目标首次接线与失败回滚、以及 Claude/Agy/Codex 并发 `syncManagedSkill` 与 `unwire` 无死锁/超时环）。
    - `TestCrossTargetUnwireHooksSkillAndFinalizeRejectMismatchAndPreserveBackup`（对应 Scenario：覆盖目录 A 留备份后切换 B 执行 `unwire`/`UnwireForUninstall`/`FinalizeHostUninstall`/`WireHooksOnly`/`EnsureManagedSkillForUpdate`；另覆损坏备份、无归属历史备份及超 `4 MiB` `package.json`/settings 读写双向验证）。
  - `settings/pi_embed_wire_test.go`：
    - `TestEnsureEmbeddedPiPackage7StateRecoveryMatrixAndCleanupErrors`（对应 Scenario：多 `.prev*` 拒绝自动选择；单一合法旧版本自洽 `.prev` 恢复后再升级；缺失 `.manifest.json` 候选拒绝；激活+回滚双失败同时返回两错列候选路径；`cleanupPrevPiPackageDir` 区分保留用户文件与真实清理错）。
  - `cli/uninstall_cli_test.go`：拆分既有第 323–345 行 Codex 备份测试为带 `settingsPath` 成功与无归属旧备份拒删两组。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli -run "TestConcurrentCrossTarget|TestCrossTargetUnwireHooksSkill|TestEnsureEmbeddedPiPackage7State|TestCodexBackupAttribution"`
  预期：断言失败。

- [ ] **步骤 3：最小实现**
  - 按 Spec 关键决策第 4 节与权威接口表完成 `settings/` 全部改动，并核验无操作 `unwire` 不新增空 `wire-state/` 目录副作用。

- [ ] **步骤 4：确认绿并跑快检**
  运行：`CGO_ENABLED=1 go test -race -count=1 ./internal/adapter/outbound/storage/settings && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run TestUninstall && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，无死锁与竞态。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T05): enforce acyclic host lock order, backup attribution, symmetric caps, and pi swap recovery matrix"`

红转绿记录：[执行时填写]

---

### 任务 6：卸载日志纯函数语义一致性校验、`SaveJournal` 写侧上限与 `PreservedPaths` 全路径校正

**交付与验证**：将 `BuildInitialUninstallJournalSteps` 与 `ValidateUninstallJournal` 下沉至 `internal/port` 共享单一规则源，在 `LoadJournal`（保持 `os.Root`）与 `SaveJournal` 落地对称 `1 MiB` 上限（超限保留旧有效日志），并在 `UninstallService` 实现 `reconcilePreservedPaths` 覆盖成功、无 purge、Finalize/删日志失败、他宿主保留备份与 `--resume` 全路径。对应 Spec「卸载日志纯函数语义一致性校验」与「卸载报告 `PreservedPaths` 成功、失败与恢复全路径一致性」。

**文件**：
- 创建：`internal/port/uninstall_journal_validate.go`（`BuildInitialUninstallJournalSteps`、`ValidateUninstallJournal`）
- 创建：`internal/port/uninstall_journal_validate_test.go`
- 修改：`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`（`LoadJournal` 保留 `os.Root` 改用 `ReadBoundedRegularFileInRoot(..., {MaxBytes: MaxStateFileBytes, StrictSnapshot: true, RejectSymlink: true})` 并调 `port.ValidateUninstallJournal(j, false)`；`SaveJournal` 写前校验 `<= MaxStateFileBytes` 超限返错且不破坏旧有效日志）
- 修改：`internal/app/uninstall_service.go`（改调 `port.BuildInitialUninstallJournalSteps`；`Plan` 校验失败写入 `BlockingReasons` 保 `plan.OK=false, err==nil`；`runPreCheck` 调 `port.ValidateUninstallJournal(journal, s.daemonCtrl != nil)`；Finalize 合并二次 `data_residuals` 返回值与 `RemoveShutdownReceipt` 错；实现并统一调用 `reconcilePreservedPaths`）
- 测试：`internal/port/uninstall_journal_validate_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/app/phase3_app_test.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`

**接口**：
- 消费：`paths.ReadBoundedRegularFileInRoot`、`paths.BoundedReadOptions`、`paths.MaxStateFileBytes`、目标受验 `FinalizeHostUninstall`（T05）
- 产出：`port.BuildInitialUninstallJournalSteps`、`port.ValidateUninstallJournal`、`UninstallService.reconcilePreservedPaths`

- [ ] **步骤 1：写失败测试**
  - `port/uninstall_journal_validate_test.go`、`paths/uninstall_cleaner_test.go` & `app/phase3_app_test.go`：
    - `TestUninstallJournalValidationPositiveAndNegativeMatrix`（对应 Scenario：正向覆盖单/部分/全宿主、各 purge 组合、有无 daemonCtrl、历史 V1 缺可选字段、已完成 daemon 保留三元组、binary 双检查点与 `manual_required`；负向覆盖超 `1 MiB` 日志与 `SaveJournal` 超 `1 MiB` 保留旧日志、空步骤、重排 Phase B、重复步骤、`daemon.shutdown` 改名/缺失、非 binary 步骤带 binary 检查点、`BinaryRemoved && !BinaryDeleteAttempted`、`UnresolvedFlushFailure` 缺合法三元组；并验证 `Plan` 返 `plan.OK=false, err==nil` 而 `Apply(Resume: true)` 拒执行）。
  - `app/phase3_app_test.go` & `cli/uninstall_cli_test.go`：
    - `TestUninstallPreservedPathsReconciledAcrossSuccessNoPurgeFailureAndResume`（对应 Scenario：验证 ① Finalize 成功删延迟 `pi-wire.json` 与收据后从 `PreservedPaths` 剔除；② 无 purge 卸载 Finalize 失败、删收据失败、或二次 `data_residuals` 失败时保留未删路径并合并错误；③ 他宿主留存备份跳过二次清理时保留原备份；④ 删日志失败后 `--resume` 跳过已完成 Phase B 步骤仍从可信来源重建追踪集合并校正 `PreservedPaths`）。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/port ./internal/adapter/outbound/storage/paths ./internal/app ./internal/adapter/inbound/cli -run "TestUninstallJournalValidationPositiveAndNegative|TestUninstallPreservedPathsReconciled"`
  预期：断言或编译失败。

- [ ] **步骤 3：最小实现**
  - 实现 `internal/port/uninstall_journal_validate.go`，更新 `paths/uninstall_cleaner.go` 与 `app/uninstall_service.go`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T06): share journal step validation, bound SaveJournal, and reconcile PreservedPaths"`

红转绿记录：[执行时填写]

---

## 执行记录

[执行时填写：工作区与分支、偏差、任务外发现、Requirement 对账、交付方式]
