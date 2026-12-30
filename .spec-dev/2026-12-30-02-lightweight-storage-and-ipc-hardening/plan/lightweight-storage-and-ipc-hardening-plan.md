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
- 分域容量上限硬约束：`4 MiB`（`MaxConfigFileBytes`：JSONC、pricing 目录、宿主 settings/hooks/`package.json`、工作区 `.mcp.json`/`.claude/settings.json`）、`2 MiB`（`MaxLocaleFileBytes`：自定义 i18n）、`1 MiB`（`MaxStateFileBytes`：sync/update/quota 状态、`wire-state`、卸载日志、关停收据）。
- 短 `XDG_RUNTIME_DIR` 默认 POSIX Socket 采用方案 B `<trim(rt)>/agent-hud/d-<hash[:12]>.sock`（超 96B 回退 `/tmp/ahud-<uid>/d-<hash[:8]>.sock`），其余 3 条默认分支（Windows 管道、无 `XDG_RUNTIME_DIR` 的 `<cacheDir>/daemon.sock`、长路径回退）不变。
- `paths/paths.go` 中超龄 `LockUnknown` 通用锁历史回收分支不在本计划范围内。

**架构与关键取舍**：
- T01 交付 `paths` 统一有界读取原语（含 `os.Root` 版本）并立即打通 `jsonc` 有界读写/undo 错误处理与 `i18n` 有界读取的完整用户闭环；T02、T03、T05 按真实消费关系依赖 T01，T06 依赖 T01 与 T05，T04 完全独立（无假依赖、无环）。
- T05 复用既有最内层叶锁 `wire-state/<host>.json.lock` 覆盖“读验备份 → 写备份 → 写主配置 → 更新 wire-state → 失败回滚”（并在 `syncManagedSkillLocked` 之前释放），因该锁在全部宿主锁图中严格为汇点，数学上无死锁环且零新增锁层。详见 Spec「关键决策」。

**界面定稿**：无

**测试命令**：
- 单个测试：`CGO_ENABLED=1 go test -race -count=1 -v <pkg> -run <TestName>`（静态复验：`CGO_ENABLED=0 go test -count=1 -v <pkg> -run <TestName>`；Pi TS 单个：`node --test --test-name-pattern="<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
- 受影响范围：`CGO_ENABLED=1 go test -race -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/i18n ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/adapter/outbound/update ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/settings ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/collector/workspace ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go test -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/i18n ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/adapter/outbound/update ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/settings ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/collector/workspace ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app && node --test adapters/pi/__tests__/*.test.ts`
- 全量：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`

**收尾预先决定**：做完再问

## 权威接口表

| 模块 | 精确签名 / 字段 |
|---|---|
| `internal/adapter/outbound/storage/paths` | `const (MaxConfigFileBytes int64 = 4 << 20; MaxLocaleFileBytes int64 = 2 << 20; MaxStateFileBytes int64 = 1 << 20)`；`var (ErrFileTooLarge, ErrNotRegularFile, ErrFileChangedDuringRead, ErrInvalidSocketPath error)`；`func ReadBoundedRegularFile(path string, maxBytes int64, strictSnapshot bool) ([]byte, error)`；`func ReadBoundedRegularFileInRoot(root *os.Root, rel string, maxBytes int64, strictSnapshot bool) ([]byte, error)` |
| `internal/adapter/outbound/storage/paths` | `func ValidateSocketPath(raw string) (string, error)`；`func ResolveRuntimeSocketPath(env map[string]string) (string, error)`；`func ResolveRuntimeSocketPathForOS(goos string, uid int, env map[string]string) (string, error)`；`func CacheDirForOS(goos string, env map[string]string) string`；`func NormalizeCacheDirForHash(goos, cacheDir string) string`；`func CacheDirHashFromDir(goos, cacheDir, cwd string) string`；`func CacheDirHashForOS(goos string, env map[string]string, cwd string) string`；`func IsCacheIsolatedSocketPath(goos, sockPath string, env map[string]string, cwd string) bool` |
| `internal/port` | `SyncStateStore.LoadStateChecked(stateKey string) (SyncState, bool, error)`；`UpdateStateStore.LoadStateChecked() (UpdateState, bool, error)`；`DaemonCheck.CacheDirHash string`（`json:"-"`）；`DaemonTargetInfo.CacheDirHash string`（`json:"-"`）；`func ValidateUninstallJournal(j UninstallJournal, requireDaemonStep bool) error` |
| `internal/adapter/outbound/storage/cache` | `var ErrPeriodicFlushStopTimeout error`；`func (l *CostLedger) StartPeriodicFlushBounded(ctx context.Context, interval time.Duration) func(timeout time.Duration) error`；`QuotaSnapshotStore.loadV2OrSeedV1Checked(scopeKey string) (snap quotaSnapshotV2, existedV2 bool, futureSchema bool, err error)` |
| `internal/adapter/inbound/daemon` | `HelloResponse.CacheDirHash string`（`json:"cacheDirHash,omitempty"`）；`PongResponse.CacheDirHash string`（`json:"cacheDirHash,omitempty"`）；`ServerConfig.StopPeriodicFlushBounded func(time.Duration) error`；`func ProbeWithExpectedCacheDir(ctx context.Context, socketPath, expectedCacheDirHash string, timeout time.Duration) (port.DaemonCheck, error)` |
| `adapters/pi/client.ts` | `export function validateSocketPath(raw: string): string`；`export function resolveSocketPath(env?, platform?, uid?): string`（短 `XDG_RUNTIME_DIR` 产 `d-<hash[:12]>.sock`，非法控制字符抛错）；`export function normalizeCacheDirForHash(platform: NodeJS.Platform, cacheDir: string): string`；`export function resolveCacheDirHash(env?, platform?, cwd?): string`；`export function isCacheIsolatedSocketPath(platform, sockPath, env?, cwd?): boolean` |
| `internal/adapter/outbound/storage/settings` | `piWireRecord.SettingsPath string`、`codexProviderBackup.SettingsPath string`、`statusLineBackup.SettingsPath string`、`agyHooksBackup.TargetPath string`（均 `omitempty`）；`mergeWireStateUnlocked` / `removeWireStateUnlocked` |

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 `paths` 有界读取原语、`jsonc` undo 显式错误处理与 `i18n` 有界读取 | — | — | `ReadBoundedRegularFile`、`ReadBoundedRegularFileInRoot`、`ErrFileTooLarge`/`ErrNotRegularFile`/`ErrFileChangedDuringRead`、域上限常量、`jsonc` `writeWithUndoRollback`、`i18n` 2 MiB 读取 |
| T02 定价/同步/更新/配额/清扫与宿主只读器的对称容量边界与错误感知读 | T01 | `ReadBoundedRegularFile`、`ReadBoundedRegularFileInRoot`、`Max*FileBytes` | `port.SyncStateStore.LoadStateChecked`、`port.UpdateStateStore.LoadStateChecked`、`QuotaSnapshotStore.loadV2OrSeedV1Checked`、`Sweeper` 受保护日志错误保真、写侧字节上限 |
| T03 跨平台 Socket 隔离、4 入口控制字符拒绝与跨语言 `CacheDirHash` 全路径兼容 | T01 | `ReadBoundedRegularFile`、`MaxStateFileBytes` | `ValidateSocketPath`、`ResolveRuntimeSocketPath*`、`CacheDirHashFromDir`/`CacheDirHashForOS`、`HelloResponse`/`PongResponse.CacheDirHash`、5 类操作 `matched/missing/mismatched` 兼容矩阵、TS 镜像与共享向量 |
| T04 Daemon 周期刷盘幂等有界停止与可信失败收据 | — | — | `CostLedger.StartPeriodicFlushBounded`、`ErrPeriodicFlushStopTimeout`、`ServerConfig.StopPeriodicFlushBounded`、CLI 外层有界 `defer`、超时强制收据 `OK=false` |
| T05 宿主共享备份跨目标并发防覆盖与目标归属、损坏备份拒覆写与 Pi 交换歧义拒绝 | T01 | `ReadBoundedRegularFile`、`MaxConfigFileBytes`、`MaxStateFileBytes` | 4 类备份 `SettingsPath`/`TargetPath`、叶锁 `wire-state/<host>.json.lock` 全事务互斥、`wire-state` 消费目标核验、`FinalizeHostUninstall` 目标校验、`pi_extract` 多 `.prev*` 歧义拒绝 |
| T06 卸载日志纯函数语义一致性校验与 `PreservedPaths` 全路径校正 | T01, T05 | `ReadBoundedRegularFileInRoot`、`MaxStateFileBytes`、目标受验 `FinalizeHostUninstall` | `port.ValidateUninstallJournal`、`UninstallCleaner.LoadJournal` 1 MiB + 语义校验、`UninstallService.reconcilePreservedPaths`（成功/失败/`--resume`） |

---

### 任务 1：`paths` 有界读取原语、`jsonc` undo 显式错误处理与 `i18n` 有界读取

**交付与验证**：在 `paths` 提供常规文件 + `maxBytes+1` + 可选完整快照（短读/增长）的有界读取原语（含 `os.Root` 固定版本），打通 `jsonc` `4 MiB` 读写与 `writeWithUndoRollback` 错误透传以及 `i18n` `2 MiB` 自定义词典有界读取。对应 Spec「统一有界读取与写侧容量守卫」（JSONC Scenario）与「`jsonc` undo 备份读错与回滚错误处理」。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/bounded_read.go`
- 创建：`internal/adapter/outbound/storage/paths/bounded_read_test.go`
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`readFingerprint`、`LoadEffective`、`Undo`、`writeWithUndoRollback`、`readFileOrEmpty`、写前 `4 MiB` 上限检查）
- 修改：`internal/adapter/outbound/storage/jsonc/patch.go`（`Patch` 统一改调 `writeWithUndoRollback` 并校验 `4 MiB` 写上限）
- 修改：`internal/adapter/outbound/i18n/translator.go`（`NewEmbedTranslator`、`NewEmbedTranslatorWithReadFile` 默认读函数改用 `paths.ReadBoundedRegularFile(..., MaxLocaleFileBytes, false)`）
- 测试：`internal/adapter/outbound/storage/jsonc/store_test.go`、`internal/adapter/outbound/i18n/translator_test.go`

**接口**：
- 消费：无
- 产出：`paths.MaxConfigFileBytes`、`paths.MaxLocaleFileBytes`、`paths.MaxStateFileBytes`、`paths.ErrFileTooLarge`、`paths.ErrNotRegularFile`、`paths.ErrFileChangedDuringRead`、`paths.ReadBoundedRegularFile(path string, maxBytes int64, strictSnapshot bool) ([]byte, error)`、`paths.ReadBoundedRegularFileInRoot(root *os.Root, rel string, maxBytes int64, strictSnapshot bool) ([]byte, error)`

- [ ] **步骤 1：写失败测试**
  - `paths/bounded_read_test.go`：`TestReadBoundedRegularFileExactCapOversizedNonRegularAndRoot`——验证精确等于 `maxBytes` 成功、`maxBytes+1` 返回 `ErrFileTooLarge`（不返回前缀）、目录返回 `ErrNotRegularFile`、不存在返回 `os.ErrNotExist`、`ReadBoundedRegularFileInRoot` 在 `os.Root` 内表现一致且不逃逸、`strictSnapshot=true` 经 test hook 模拟短读/读取期增长返回 `ErrFileChangedDuringRead`。
  - `jsonc/store_test.go`：
    - `TestOversizedJSONCConfigRejectedWithoutTruncationOrEmptyRebuild`（对应 Scenario：合法 JSON 对象开头 + 尾随空白/注释达 `4 MiB + 1` 字节，验证 `LoadEffective` 与 `Patch` 均返回含 `ErrFileTooLarge` 错误、不截断解析、不覆盖原文件）。
    - `TestJSONCUndoReadErrorRejectsWriteAndPreservesBackup`（对应 Scenario：`config.jsonc` 与 `config.jsonc.undo` 均存在，通过不可读权限或目录/超限使 `undo` 读错，验证 `Save` 与 `Patch` 均返回错误且不改 `config.jsonc`、不删 `config.jsonc.undo`；另测 `!exists` 首次建配置不因旧 undo 目录而误读，以及主写失败且 undo 回滚写失败时错误经 `errors.Join` 透传）。
  - `i18n/translator_test.go`：`TestCustomLocaleExceeding2MiBIgnoredWithoutOOM`——构造 `2 MiB + 1` 自定义 locale 文件，验证不解析截断前缀并安全回退内置词典。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths -run TestReadBoundedRegularFile && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/jsonc -run "TestOversizedJSONCConfig|TestJSONCUndoReadError" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/i18n -run TestCustomLocaleExceeding2MiB`
  预期：编译失败或断言失败（当前 `ReadBoundedRegularFile` 不存在、`jsonc` 允许读取超 `4 MiB` 并吞掉 `prevUndoErr`）。

- [ ] **步骤 3：最小实现**
  - 实现 `paths/bounded_read.go`：打开文件句柄（普通路径 `os.Open`、`os.Root` 路径 `root.Open`），对句柄执行 `f.Stat()` 拒绝非普通文件（`ErrNotRegularFile`）与 `sz > maxBytes`（`ErrFileTooLarge`）；`strictSnapshot=true` 使用 `io.ReadFull(f, make([]byte, sz))` + 1 字节哨兵检测短读与读取期增长（超 `maxBytes` 返 `ErrFileTooLarge`，否则返 `ErrFileChangedDuringRead`）；`strictSnapshot=false` 使用 `io.ReadAll(io.LimitReader(f, maxBytes+1))` 并在 `len > maxBytes` 时返 `ErrFileTooLarge`（绝不返回截断字节）。
  - 改造 `jsonc/store.go` 与 `jsonc/patch.go`：所有配置/undo 读取改用 `paths.ReadBoundedRegularFile(..., paths.MaxConfigFileBytes, true)`；写入 `cfgPath` 前校验 `int64(len(newBytes)) <= paths.MaxConfigFileBytes`；`Patch` 复用 `writeWithUndoRollback`；`writeWithUndoRollback` 仅当 `exists` 时读旧 undo，非 `os.ErrNotExist` 立即返错，回滚写/删失败用 `errors.Join(writeErr, rollbackErr)` 返回。
  - 改造 `i18n/translator.go`：默认读函数使用 `paths.ReadBoundedRegularFile(p, paths.MaxLocaleFileBytes, false)`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，无 race 与架构边界告警。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): add bounded regular file readers, harden jsonc undo error handling and i18n cap"`

红转绿记录：[执行时填写]

---

### 任务 2：定价/同步/更新/配额/清扫与宿主只读器的对称容量边界与错误感知读

**交付与验证**：为定价、同步、更新、配额、孤立清扫器及宿主/工作区只读器接入有界读写（保留 `os.Root` 固定读取），为关键写决策路径接入轻量错误感知读取，使超限/损坏状态不再被折叠为不存在或回退为旧版迁移种子。对应 Spec「统一有界读取与写侧容量守卫」（同步/更新/配额 Scenario 与 `sweeper` Scenario）。

**文件**：
- 修改：`internal/port/outbound.go`（`SyncStateStore.LoadStateChecked`、`UpdateStateStore.LoadStateChecked`）
- 修改：`internal/adapter/outbound/pricing/catalog_store.go`（`4 MiB` 读写上限）
- 修改：`internal/adapter/outbound/sync/state_store.go`（`1 MiB` 读写上限 + `LoadStateChecked`）
- 修改：`internal/adapter/outbound/update/state_store.go`（`1 MiB` 读写上限 + `LoadStateChecked`）
- 修改：`internal/app/sync_service.go`、`internal/app/update_service.go`（写决策路径改调 `LoadStateChecked`，遇错 fail-closed；`UpdateService` 关键租约 `SaveState` 失败中止 Stage 1）
- 修改：`internal/app/sync_service_test.go`、`internal/app/render_update_test.go`（补齐 2 个测试 stub 的 `LoadStateChecked` 方法）
- 修改：`internal/adapter/outbound/storage/cache/quota_snapshot.go`（`1 MiB` 读写上限 + `loadV2OrSeedV1Checked` 保护 `SaveArbitrated` 不将损坏/超限 V2 回退为 V1 或空快照）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（`readPendingUpdateAttempt` 与 `loadActiveJournalReceipts` 改用 `ReadBoundedRegularFileInRoot(..., MaxStateFileBytes, false)`；日志读取/超限/解析失败返回错误，保守保留收据并递增 `IncompleteDomains`）
- 修改：`internal/adapter/outbound/host/pi/settings_compaction.go`、`internal/adapter/outbound/host/claude/effort_settings.go`、`internal/adapter/outbound/collector/workspace/collector.go`（替换为 `ReadBoundedRegularFile(..., MaxConfigFileBytes, false)`）
- 测试：`internal/adapter/outbound/pricing/catalog_store_test.go`、`internal/adapter/outbound/sync/state_store_test.go`、`internal/adapter/outbound/update/state_store_test.go`、`internal/adapter/outbound/storage/cache/quota_snapshot_v2_test.go`、`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/app/update_service_test.go`、`internal/app/sync_service_test.go`

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.ReadBoundedRegularFileInRoot`、`paths.MaxConfigFileBytes`、`paths.MaxStateFileBytes`、`paths.ErrFileTooLarge`
- 产出：`port.SyncStateStore.LoadStateChecked(stateKey string) (port.SyncState, bool, error)`、`port.UpdateStateStore.LoadStateChecked() (port.UpdateState, bool, error)`、`cache.QuotaSnapshotStore.loadV2OrSeedV1Checked`

- [ ] **步骤 1：写失败测试**
  - `sync/state_store_test.go` & `app/sync_service_test.go`：`TestSyncStateOversizedOrCorruptFailsClosedOnWriteDecision`——写入 `1 MiB + 1` 或损坏 JSON 的 `sync-state/*.json`，验证 `LoadStateChecked` 返错、写决策不覆写原文件、超 `1 MiB` 写入被拒。
  - `update/state_store_test.go` & `app/update_service_test.go`：`TestUpdateStateOversizedOrCorruptFailsClosedAndLeaseSaveFailureAbortsStage1`——验证 `update.json` 超 `1 MiB` 或损坏时 `UpdateService` 拒绝继续下载与覆盖；注入租约 `SaveState` 失败时 Stage 1 中止不进入下载/Stage 2。
  - `cache/quota_snapshot_v2_test.go`：`TestQuotaSnapshotCorruptOrOversizedV2DoesNotFallbackToV1OnSave`——同时存在损坏或超 `1 MiB` 的 V2 文件与有效 V1 文件，验证 `SaveArbitrated` 返回错误且不覆写 V2，而只读 `Load*` 可按既有契约降级。
  - `pricing/catalog_store_test.go`：`TestPricingCatalog4MiBSymmetricReadWriteBoundary`——验证真实模型结构样本（如 10,000 模型）可正常读写且远低于 `4 MiB`，而超 `4 MiB` 的落盘文件与序列化输出均被拒绝。
  - `paths/sweeper_test.go`：`TestSweeperPreservesReceiptsAndIncrementsIncompleteDomainsWhenJournalUnreadableOrOversized`（对应 Scenario：`<DataDir>/uninstall-journal.json` 超 `1 MiB` 或损坏 JSON，验证 `SweepOrphans` 保留孤立关停收据并使 `IncompleteDomains > 0`）。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/adapter/outbound/update ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths ./internal/app -run "TestSyncStateOversized|TestUpdateStateOversized|TestQuotaSnapshotCorruptOrOversized|TestPricingCatalog4MiB|TestSweeperPreservesReceipts"`
  预期：测试失败（现有实现将错误折叠为 `false`/V1 种子/`nil`，且无写侧容量守卫）。

- [ ] **步骤 3：最小实现**
  - 在 `port/outbound.go` 扩展 `SyncStateStore` 与 `UpdateStateStore` 增加 `LoadStateChecked`，并在 `sync`/`update` 状态存储实现 `1 MiB` 有界读写与错误感知读；在 `app/sync_service.go` 与 `app/update_service.go` 的写决策路径使用 `LoadStateChecked` 并在 `renewLease`/`SaveState` 失败时经 `failStage1` 中止。
  - 在 `cache/quota_snapshot.go` 实现 `1 MiB` 读写上限与 `loadV2OrSeedV1Checked`：`SaveArbitrated` 遇 V2 非 `ENOENT` 读错/超限/JSON 损坏直接返错不覆写；`Load*` 只读接口继续降级。
  - 在 `pricing/catalog_store.go` 接入 `4 MiB` 读写上限。
  - 在 `paths/sweeper.go` 保持 `os.Root` 固定读取改调 `ReadBoundedRegularFileInRoot`，使 `loadActiveJournalReceipts` 返回 `(map[string]struct{}, error)`，遇错时跳过收据清理并递增 `IncompleteDomains`。
  - 在 `host/pi/settings_compaction.go`、`host/claude/effort_settings.go`、`collector/workspace/collector.go` 改用 `ReadBoundedRegularFile(..., MaxConfigFileBytes, false)`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T02): enforce symmetric size caps and error-aware state reads across stores and sweeper"`

红转绿记录：[执行时填写]

---

### 任务 3：跨平台 Socket 隔离、4 入口控制字符拒绝与跨语言 `CacheDirHash` 全路径兼容

**交付与验证**：短 `XDG_RUNTIME_DIR` 默认 POSIX Socket 改为 `d-<hash[:12]>.sock`，全部 4 处覆盖入口在 trim 前拒绝 ASCII 控制字符，冻结 Go/TS 字节级一致的 `CacheDirHash` 规范，扩展 `HelloResponse`/`PongResponse` 携带 `cacheDirHash`，落地 5 类操作的完整 `matched/missing/mismatched` 兼容矩阵与共享端点陈旧 Socket 归属校验，并为关停收据读取接入 `1 MiB` 上限。对应 Spec「跨平台默认 Socket 路径与控制字符拒绝」与「跨语言 `CacheDirHash` 握手校验与全路径兼容控制」全部 Scenarios。

**文件**：
- 修改：`internal/adapter/outbound/storage/paths/socket.go`（短 `XDG_RUNTIME_DIR` 改为 `d-<hash[:12]>.sock`；新增 `ValidateSocketPath`、`ResolveRuntimeSocketPath*`、`CacheDirForOS`、`NormalizeCacheDirForHash`、`CacheDirHashFromDir`、`CacheDirHashForOS`、`IsCacheIsolatedSocketPath`）
- 修改：`internal/port/outbound.go`（`DaemonCheck.CacheDirHash`、`DaemonTargetInfo.CacheDirHash`）
- 修改：`internal/adapter/inbound/daemon/protocol.go`（`HelloResponse.CacheDirHash`、`PongResponse.CacheDirHash`）
- 修改：`internal/adapter/inbound/daemon/server.go`（`hello`/`ping` 按 `CacheDirHashFromDir` 填充 `CacheDirHash`；启动收敛与 `ProbeWithExpectedCacheDir` 核验 `CacheDirHash`；不可证明归属的共享陈旧 Socket 拒绝自动删除）
- 修改：`internal/adapter/inbound/daemon/shutdown.go`（`Shutdown` 与 `ShutdownIfOutdated` 直接由 `cacheDir` 计算 `CacheDirHashFromDir` 并按 5 类矩阵执行 `matched/missing/mismatched` 与共享陈旧 Socket 拒绝；`InspectLastShutdownReceipt` 改用 `ReadBoundedRegularFile(..., MaxStateFileBytes, false)`）
- 修改：`internal/adapter/inbound/cli/root.go`（`daemon --socket` 与 `AGENT_HUD_SOCKET` 校验控制字符并显式报错）
- 修改：`internal/app/uninstall_service.go`（`resolveLatchedDaemonStep` 保持通过 `port.DaemonShutdownController.Shutdown` 保留同实例 `matched` 生成新 `retryReqID` 重试契约，并在控制器拒绝 `missing`/`mismatched` 时保持未解决失败状态，零 `paths` 导入）
- 修改：`adapters/pi/client.ts`（`validateSocketPath`、`resolveSocketPath` 改 `d-<hash[:12]>.sock`、`normalizeCacheDirForHash`、`resolveCacheDirHash`、`isCacheIsolatedSocketPath`、`opts.socketPath` 校验控制字符、Pi 自动升级与普通连接 `matched/missing/mismatched` 规则）
- 测试：`internal/adapter/outbound/storage/paths/socket_test.go`、`internal/adapter/inbound/daemon/shutdown_test.go`、`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/inbound/cli/cli_test.go`、`adapters/pi/__tests__/daemon_ipc_e2e.test.ts`（更新既有 `XDG_RUNTIME_DIR` 断言并新增共享 Go/TS 测试向量与全部 Scenario 用例）

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.MaxStateFileBytes`
- 产出：`paths.ValidateSocketPath`、`paths.ResolveRuntimeSocketPath`、`paths.ResolveRuntimeSocketPathForOS`、`paths.CacheDirHashFromDir`、`paths.CacheDirHashForOS`、`paths.IsCacheIsolatedSocketPath`、`daemon.HelloResponse.CacheDirHash`、`daemon.PongResponse.CacheDirHash`、`daemon.ProbeWithExpectedCacheDir`、TS 镜像导出函数

- [ ] **步骤 1：写失败测试**
  - `paths/socket_test.go` & `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`：
    - `TestShortXDGRuntimeDirUsesPerCacheDirSocketAndMatchesTS`（对应 Scenario：同 `XDG_RUNTIME_DIR` 不同 `XDG_CACHE_HOME` 生成不同 `d-<hash[:12]>.sock`，与 TS 输出逐字节一致）。
    - `TestSocketControlCharRejectedBeforeTrimAcrossAllEntries`（对应 Scenario：`AGENT_HUD_SOCKET`、`daemon --socket`、Pi `opts.socketPath` 含 `\n`/`\r`/`\t`/`\x00` 均显式报错不回落默认端点）。
    - `TestCacheDirHashCrossLanguageVectors`（覆盖相对路径、首尾空白保留、多余分隔符清理、Windows `/` 与大小写规范化、空值/HOME 回退、控制字符返空，Go/TS 使用同一组硬编码期望向量）。
  - `daemon/unconditional_shutdown_test.go` & `daemon/shutdown_test.go`：
    - `TestFreshUninstallRejectsMissingOrMismatchedCacheDirHashBeforeLatch`（对应 Scenario：验证 `onBeforeIPC` 未被调用，不污染日志、不关停异缓存 Daemon）。
    - `TestLatchedResumeAllowsMatchedRetryAndRejectsMissingOrMismatched`（对应 Scenario：同 `(InstanceID, PID)` + `matched` 先持久化新 `retryReqID` 并成功验证；`missing`/`mismatched` 拒绝发新关停 IPC）。
    - `TestShutdownIfOutdatedRejectsMissingOrMismatchedCacheDirHash`（对应 Scenario：IPC 与旧版 PID fallback 均拒绝自动关停）。
    - `TestSharedEndpointStaleSocketNotAutoRemovedWhenOwnershipUnproven`（对应 Scenario：显式 `AGENT_HUD_SOCKET` 指向陈旧 Socket，验证启动与关停均拒绝 `unlink`）。
  - `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`：
    - `Pi auto-upgrade rejects missing or mismatched cacheDirHash` 与 `Pi normal connect allows missing only on isolated non-shared endpoint with pi_usage_v2 and rejects mismatched`。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths ./internal/adapter/inbound/daemon -run "TestShortXDGRuntimeDir|TestSocketControlChar|TestCacheDirHash|TestFreshUninstallRejects|TestLatchedResume|TestShutdownIfOutdatedRejects|TestSharedEndpointStaleSocket" && node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts`
  预期：断言失败（当前短 `XDG_RUNTIME_DIR` 为固定 `daemon.sock`、无 `CacheDirHash`、未拒绝控制字符与共享陈旧 Socket）。

- [ ] **步骤 3：最小实现**
  - 更新 `paths/socket.go` 与 `adapters/pi/client.ts` 实现方案 B、4 入口控制字符拒绝、`CacheDirHash` 双端规范与 `IsCacheIsolatedSocketPath`。
  - 更新 `daemon/{protocol,server,shutdown}.go`、`cli/root.go`、`port/outbound.go`、`app/uninstall_service.go` 实现 `CacheDirHash` 握手/探测、5 类操作矩阵、共享陈旧 Socket 保守报错与 `1 MiB` 收据读取；同步更新旧测试 `socket_test.go` 中原 `daemon.sock` 的短 `XDG_RUNTIME_DIR` 期望值。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：Go 与 Pi TS 测试及快检全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T03): isolate runtime socket per cache dir, reject socket control chars, and enforce cross-language CacheDirHash"`

红转绿记录：[执行时填写]

---

### 任务 4：Daemon 周期刷盘幂等有界停止与可信失败收据

**交付与验证**：为 `CostLedger` 提供幂等有界周期刷盘停止函数，贯通 `daemon.Server` 停机第 1 步与 `cli/root.go` 外层 `defer`；预算内未确认退出时强制将超时纳入 `ShutdownReport` 与持久化 `DaemonShutdownReceipt`（`OK=false`、`TimedOut=true`），使显式卸载返回 `daemon_flush_unverified` 阻断 Phase B 且不可被替代实例清除。对应 Spec「Daemon 周期刷盘有界停止与可信关停收据」。

**文件**：
- 修改：`internal/adapter/outbound/storage/cache/ledger.go`（新增 `ErrPeriodicFlushStopTimeout` 与 `StartPeriodicFlushBounded`；保留 `StartPeriodicFlush` 包装兼容）
- 修改：`internal/adapter/inbound/daemon/server.go`（`ServerConfig.StopPeriodicFlushBounded`；停机第 1 步分配有界预算 `min(250ms, budget/3)`；超时记入 `StageErrors`、置 `TimedOut=true` 与 `OK=false`，确保最终收据与 `flushMu`/总预算一致）
- 修改：`internal/adapter/inbound/cli/root.go`（`startLedgerPeriodicFlushBounded` + Server 注入 `StopPeriodicFlushBounded` + 外层 `defer` 有界 `250ms` 调用，消除 `sync.Once.Do` 二次阻塞）
- 测试：`internal/adapter/outbound/storage/cache/ledger_test.go`、`internal/adapter/inbound/daemon/unconditional_shutdown_test.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`

**接口**：
- 消费：无
- 产出：`cache.ErrPeriodicFlushStopTimeout`、`(*cache.CostLedger).StartPeriodicFlushBounded(ctx context.Context, interval time.Duration) func(timeout time.Duration) error`、`daemon.ServerConfig.StopPeriodicFlushBounded func(time.Duration) error`

- [ ] **步骤 1：写失败测试**
  - `cache/ledger_test.go`：`TestStartPeriodicFlushBoundedIdempotentAndReturnsTimeoutWithoutDoubleBlock`——阻塞周期 flush，验证连续调用两次 `stop(50ms)` 均在 ~50ms 内返回 `ErrPeriodicFlushStopTimeout`，释放阻塞后再次调用立即返回 `nil`。
  - `daemon/unconditional_shutdown_test.go`：`TestBlockedPeriodicFlushProducesFailedReceiptAndBlocksUninstallPhaseB`（对应 Scenario：注入阻塞的 `StopPeriodicFlushBounded`，触发显式卸载关停，验证 Server 有界退出、持久化收据 `OK=false` & `TimedOut=true` & `StageErrors` 非空、控制器返回 `daemon_flush_unverified`、`UninstallService` 阻断 Phase B 且后续 `--resume` 换新实例无法清除旧失败）。
  - `cli/uninstall_cli_test.go`（或 `daemon/review_shutdown_test.go`）：验证外层 CLI `defer` 在周期刷盘阻塞时同样有界返回不卡死进程退出。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/cache -run TestStartPeriodicFlushBounded && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/daemon -run TestBlockedPeriodicFlush`
  预期：编译失败或阻塞超时（当前无 `StartPeriodicFlushBounded`，`server.go:265` 无界阻塞）。

- [ ] **步骤 3：最小实现**
  - 在 `cache/ledger.go` 实现 `StartPeriodicFlushBounded`：内部 `cancelOnce.Do(cancel)` 触发取消，每次调用独立通过 `time.NewTimer(timeout)` 等待 `<-done`，超时返回 `ErrPeriodicFlushStopTimeout`（零泄漏 `defer timer.Stop()`）。
  - 在 `daemon/server.go` 停机第 1 步优先调用 `StopPeriodicFlushBounded(periodicBudget)`，若返回非 nil 错误则设 `periodicFlushTimedOut = true` 并追加 `StageErrors`，在计算 `receipt.OK` 与 `receipt.TimedOut` 时纳入 `!periodicFlushTimedOut` / `periodicFlushTimedOut`，并扣减协调器剩余预算确保总耗时受控在 3s 控制端窗口内。
  - 在 `cli/root.go` 改用 `StartPeriodicFlushBounded` 并在 `defer` 中执行 `_ = stopPeriodicFlush(250 * time.Millisecond)`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，无 goroutine 竞态或超时挂起。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T04): make periodic ledger flush stop idempotent and bounded with fail-closed shutdown receipt"`

红转绿记录：[执行时填写]

---

### 任务 5：宿主共享备份跨目标并发防覆盖与目标归属、损坏备份拒覆写与 Pi 交换歧义拒绝

**交付与验证**：为 `settings` 全部读取入口接入 `4 MiB`/`1 MiB` 严格快照有界读取；为 4 类宿主备份增补 `SettingsPath`/`TargetPath` 目标归属并复用既有最内层叶锁 `wire-state/<host>.json.lock` 实现跨目标并发互斥与失败回滚保护，修复 `wire-state` 消费目标匹配、损坏旧备份吞错与 `FinalizeHostUninstall` 目标校验；修复 `pi_extract.go` 多 `.prev*` 交换中断恢复歧义与回滚错误吞并。对应 Spec「宿主共享备份跨目标并发互斥与目标归属校验」与「Pi 内嵌包交换中断歧义拒绝与错误可见性」全部 Scenarios。

**文件**：
- 修改：`internal/adapter/outbound/storage/settings/wire_state.go`（`readWireStateReadOnly` 改用 `ReadBoundedRegularFile(..., MaxStateFileBytes, true)`；拆分 `mergeWireStateUnlocked`/`removeWireStateUnlocked` 供已持有 `acquireWireStateLock` 的调用方使用）
- 修改：`internal/adapter/outbound/storage/settings/pi_settings.go`、`codex_settings.go`、`json_settings.go`、`hooks_settings.go`、`skills_settings.go`、`uninstall_host.go`（4 类备份结构补 `SettingsPath`/`TargetPath`；所有 settings/hooks/backup/`package.json` 读改用 `ReadBoundedRegularFile`；`wire*`/`unwire*` 在 `realTarget.lock`（及 Agy `hooks.lock`）之后、`syncManagedSkillLocked` 之前持既有叶锁 `acquireWireStateLock(host)` 覆盖备份读写→配置写→`wire-state` 更新→失败回滚；目标失配/损坏备份/历史无归属备份 fail-closed 保留备份并输出人工恢复指引；`pi_settings.go` 消费 `wsRec.PiPackageSource` 与 `FinalizeHostUninstall` 删备份前核验目标路径匹配）
- 修改：`internal/adapter/outbound/storage/settings/pi_extract.go`（缺失活动 `pi-package` 时扫描全部 `pi-package.prev` 与 `pi-package.prev-*`：多于 1 个候选 fail-closed 列路径给人工指引，仅 1 个候选先校验有效受管包；回滚重命名与清理错误显式返回）
- 测试：`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`pi_settings_test.go`、`codex_settings_test.go`、`pi_embed_wire_test.go`

**接口**：
- 消费：`paths.ReadBoundedRegularFile`、`paths.MaxConfigFileBytes`、`paths.MaxStateFileBytes`
- 产出：带 `SettingsPath`/`TargetPath` 归属校验的 4 类备份与 `FinalizeHostUninstall`、`mergeWireStateUnlocked`/`removeWireStateUnlocked`、`EnsureEmbeddedPiPackage` 歧义拒绝行为

- [ ] **步骤 1：写失败测试**
  - `settings/pi_settings_test.go` & `codex_settings_test.go`：
    - `TestConcurrentCrossTargetFirstWireAndRollbackDoesNotOverwriteOtherBackup`（对应 Scenario：同 `DataDir` 下并发 `PI_CODING_AGENT_DIR=A` 与 `B` 首次 `wire("pi")`，以及 `CODEX_HOME=A` 与 `B` 首次 `wire("codex")`，含一方写主配置注入失败触发回滚的变体，验证串行化后后方 fail-closed 且失败方回滚绝不删/覆写另一方已发布备份）。
    - `TestCrossTargetUnwireAndFinalizeRejectMismatchAndPreserveBackup`（对应 Scenario：目录 A 接线留备份后切换 `PI_CODING_AGENT_DIR=B` 执行 `unwire`/`UnwireForUninstall`/`FinalizeHostUninstall`，验证不将 A 原始条目恢复到 B、不消费不匹配 `wire-state`、不删 A 备份并返回人工指引）。
    - `TestCorruptOrLegacyUnattributedBackupFailsClosedWithoutOverwrite`（验证 `pi-wire.json`/`codex-statusline.json` JSON 损坏或缺少 `settingsPath` 历史记录时拒绝覆写/误删并保留原备份）。
  - `settings/pi_embed_wire_test.go`：
    - `TestEnsureEmbeddedPiPackageRejectsAmbiguousMultiplePrevDirsAndReportsRollbackError`（对应 Scenario：活动 `pi-package` 缺失且同时存在 `pi-package.prev` 与 `pi-package.prev-1700000000` 时返回错误列出候选路径且两目录均原样保留；单 `.prev` 无效时拒恢复；激活失败回滚重命名出错时错误显式上报）。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run "TestConcurrentCrossTarget|TestCrossTargetUnwireAndFinalize|TestCorruptOrLegacyUnattributed|TestEnsureEmbeddedPiPackageRejectsAmbiguous"`
  预期：断言失败（当前异目标并发会互相覆盖备份、跨目标卸载会误恢复/误删、`pi_extract` 会盲目恢复固定 `.prev`）。

- [ ] **步骤 3：最小实现**
  - 在 `wire_state.go` 抽出 `mergeWireStateUnlocked`/`removeWireStateUnlocked`，改用 `1 MiB` 严格有界读取。
  - 在 `pi_settings.go`/`codex_settings.go`/`json_settings.go`/`hooks_settings.go`/`skills_settings.go`/`uninstall_host.go`：补 `SettingsPath`/`TargetPath`；将 `acquireWireStateLock(h)` 上提为 `realTarget.lock`（与 Agy `hooks.lock`）之后的叶锁事务（在调用 `syncManagedSkillLocked` 前释放），覆盖读备份→核归属→写备份→写主配置→`mergeWireStateUnlocked`→失败回滚；全部 `os.ReadFile` 替换为 `ReadBoundedRegularFile`；`pi_settings.go` 与 `FinalizeHostUninstall` 增加规范路径匹配校验（不匹配/损坏/无归属历史备份 fail-closed 保留原备份与给出人工恢复提示）。
  - 在 `pi_extract.go` 扫描 `filepath.Join(dataDir, piPackageDirName+".prev")` 及 `pi-package.prev-*` 全部候选，实现多候选拒绝、单候选有效受管包验证及回滚错误显式上报。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=1 go test -race -count=1 ./internal/adapter/outbound/storage/settings` + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，无死锁或竞态。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T05): add cross-target host backup attribution/serialization, bounded settings reads, and pi swap ambiguity guard"`

红转绿记录：[执行时填写]

---

### 任务 6：卸载日志纯函数语义一致性校验与 `PreservedPaths` 全路径校正

**交付与验证**：为 `LoadJournal` 接入 `os.Root` 固定 `1 MiB` 有界读取与纯函数语义一致性校验（核验 `(ID, Phase, Target)`、完整步骤集、必需 `daemon.shutdown`、检查点与锁存关停字段不变量），并在 `UninstallService` 合并二次 `data_residuals` 与删收据结果、于成功/失败/`--resume` 全路径统一校正 `PreservedPaths`。对应 Spec「卸载日志纯函数语义一致性校验」与「卸载报告 `PreservedPaths` 成功、失败与恢复全路径一致性」。

**文件**：
- 创建：`internal/port/uninstall_journal_validate.go`（纯函数 `ValidateUninstallJournal(j UninstallJournal, requireDaemonStep bool) error`，零 OS/IO 依赖，严守 `TestASTArchitectureBoundaries`）
- 修改：`internal/adapter/outbound/storage/paths/uninstall_cleaner.go`（`LoadJournal` 保留 `os.Root` 改调 `ReadBoundedRegularFileInRoot(..., MaxStateFileBytes, true)` 并调用 `port.ValidateUninstallJournal(j, false)`）
- 修改：`internal/app/uninstall_service.go`（`Plan`/`runPreCheck` 调用 `port.ValidateUninstallJournal(journal, s.daemonCtrl != nil)` 校验必需 `daemon.shutdown` 步骤与语义不变量；Finalize 合并二次 `data_residuals` 返回值与 `RemoveShutdownReceipt` 错误；新增 `reconcilePreservedPaths` 覆盖成功、Finalize/删日志失败与 `--resume` 已追踪暂保路径复验）
- 测试：`internal/port/uninstall_journal_validate_test.go`、`internal/adapter/outbound/storage/paths/uninstall_cleaner_test.go`、`internal/app/phase3_app_test.go`、`internal/adapter/inbound/cli/uninstall_cli_test.go`

**接口**：
- 消费：`paths.ReadBoundedRegularFileInRoot`、`paths.MaxStateFileBytes`、目标受验的 `FinalizeHostUninstall`（T05）
- 产出：`port.ValidateUninstallJournal(j port.UninstallJournal, requireDaemonStep bool) error`、`UninstallService.reconcilePreservedPaths`

- [ ] **步骤 1：写失败测试**
  - `port/uninstall_journal_validate_test.go`、`paths/uninstall_cleaner_test.go` & `app/phase3_app_test.go`：`TestUninstallJournalSemanticValidationRejectsSpoofedMissingOrInconsistentSteps`（对应 Scenario：表驱动覆盖 6 种异常——超 `1 MiB` 日志、空步骤集、重复步骤、`daemon.shutdown` 改名/缺失、`BinaryRemoved=true && !BinaryDeleteAttempted`、`UnresolvedFlushFailure=true` 缺有效 hex `ShutdownRequestID`/`DaemonInstanceID`/`DaemonInstancePID<=0`——验证 `Plan` 与 `Apply(Resume: true)` 均拒绝执行并保留磁盘原样）。
  - `app/phase3_app_test.go` & `cli/uninstall_cli_test.go`：`TestUninstallPreservedPathsReconciledAcrossSuccessFailureAndResume`（对应 Scenario：验证 ① Finalize 成功删除延迟 `pi-wire.json` 与关停收据后最终报告 `PreservedPaths` 不再含已删路径；② 二次 `data_residuals` 失败或 `RemoveShutdownReceipt` 失败时，未删路径仍留在 `PreservedPaths` 且错误不被吞掉；③ 删日志失败后执行 `--resume` 跳过已完成 Phase B 步骤时，仍复验已追踪的暂时保护路径并输出与磁盘一致的 `PreservedPaths`）。

- [ ] **步骤 2：确认有效红**
  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/port ./internal/adapter/outbound/storage/paths ./internal/app -run "TestUninstallJournalSemanticValidation|TestUninstallPreservedPathsReconciled"`
  预期：断言失败（当前 `LoadJournal` 放行语义损坏日志，且 Finalize 忽略二次清理/删收据结果并保留陈旧 `PreservedPaths`）。

- [ ] **步骤 3：最小实现**
  - 在 `internal/port/uninstall_journal_validate.go` 实现 `ValidateUninstallJournal(j UninstallJournal, requireDaemonStep bool) error`（纯函数：核对 `SchemaVersion==1`、`RunID` 非空、规范宿主集合无重、与预期 `(ID, Phase, Target)` 步骤表精确匹配、无重复/缺失/伪装步骤、`requireDaemonStep=true` 时必需 `daemon.shutdown`、合法 `Status`、`BinaryRemoved => BinaryDeleteAttempted`、锁存关停字段格式与组合约束），并在 `paths/uninstall_cleaner.go` 的 `LoadJournal` 中保留 `os.Root` 改用 `ReadBoundedRegularFileInRoot(..., MaxStateFileBytes, true)` 并调用 `port.ValidateUninstallJournal(j, false)`。
  - 在 `app/uninstall_service.go`：`Plan` 与 `runPreCheck` 调用 `port.ValidateUninstallJournal(journal, s.daemonCtrl != nil)`；Finalize 捕获并合并二次 `data_residuals` 返回值与 `RemoveShutdownReceipt` 错误；实现 `reconcilePreservedPaths`（仅核验本次卸载已追踪的延迟备份与收据路径，确认已删或确认不存在才剔除，失败保留并报错），统一应用于成功报告、Finalize/删日志失败报告与 `--resume`。

- [ ] **步骤 4：确认绿并跑快检**
  运行：同步骤 2 测试命令 + `CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T06): validate uninstall journal semantics and reconcile PreservedPaths across success, failure, and resume"`

红转绿记录：[执行时填写]

---

## 执行记录

[执行时填写：工作区与分支、偏差、任务外发现、Requirement 对账、交付方式]
