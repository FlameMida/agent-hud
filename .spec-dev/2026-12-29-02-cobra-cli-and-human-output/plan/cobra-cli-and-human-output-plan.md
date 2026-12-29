# Cobra CLI 命令治理、人类可读输出与 Agy 上下文模型匹配修复 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：修复 Agy 本地 DB 同模型家族误判（含 Render 与实时 Inspect 全链路强机器身份隔离、分级身份匹配、缓存 v2 升版、脱敏与离线三态重投影保真）以恢复上下文分数默认展示，并引入双层热路径直通的零 `init()` Cobra 命令树与双流多语言 CLI Presenter 治理命令结构、5 语言系统自动识别帮助与人类可读输出。

**Spec**：`.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/cobra-cli-and-human-output-design.md`（架构决策：`.spec-dev/adr/0015-cobra-cli-fast-path-and-unified-presenter.md`）

**非目标与全局约束**：
- 不更改任何既有命令名、子命令名、`--json` JSON Schema 字段或退出码语义（`0`/`1`/`2`/`3`；`doctor` 非阻塞告警保持退出 `0`，`update --force` 保持既有限制覆盖语义，二进制提交后单个附属动作失败或 `post_apply.exec` 失败保持退出 `0`，`update --background` 遇 `uninstall_in_progress` 保留既定退出 `0` 例外，Presenter 绝不反推覆盖服务退出码）；不改动 TUI 布局与非 TTY 退出码 `2` 契约，不改变 `render`/`preview`/`config preview`/`config get`/`config schema` 输出格式；不引入 `spf13/viper`。
- 依赖：`github.com/spf13/cobra v1.10.2` 与直接依赖 `github.com/spf13/pflag v1.1.0`，全仓保持 `CGO_ENABLED=0` 静态单二进制。
- 架构与热路径边界：`internal/` 下严禁 `func init()`（`TestASTArchitectureBoundaries`）；`cmd/agent-hud/main.go` 仅调用 `cli.Run`（`TestMainRoutesThroughPackageLevelRun`）；`cli.Run` 与 `Runner.Run` 双层直通 `render`（兼容 `-host`、恒退出 `0`）、`hook`（100ms、恒退出 `0`）、`daemon`、`mcp`（`cli.Run` 满足 `TestRunDispatchesHotPathToFastRunner`）及精确 1 参 `-v`/`--version`/`version`，热路径零 Cobra 构造且零 OS 语言子进程探测。
- 5 语言词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 键一致；空串与 `"auto"` 在全链路（`shouldProbeOSLocale`/`ResolveLocale`/`resolveCLILocale`/`InspectService`/`RenderService`）统一视为未指定语言；单元测试传入空 `env` 时绝不泄漏宿主机系统语言；`resolveCLILocale` 仅只读全局配置（不碰调用方 CWD，保 `inspect` 的 `NoWorkspace` 隔离）；共享 `hud.CanonicalModelFamily` 与 `layout.SanitizeExternalModelIdentifier` 保持 100% 不变。

**架构与关键取舍**：
- Agy 上下文修复独立作为 T01 交付真实端到端闭环（`domain/hud` + `agydb` + `app/telemetry_eval` + `app/inspect_service`），严守全链路强机器身份隔离、分级身份优先级、脱敏先行、缓存 v2 升版、深拷贝与离线三态重投影保真。
- CLI 改造按「语言探测、全链路 `auto` 对齐与 5 语词典（T02）→ 双层热路径直通 + 显式 Cobra 命令树与兼容/位置/终止式帮助防误写矩阵（T03）→ 双流统一 CLI Presenter、`daemon.recycle` 原因保真与 `update`（T04）→ `doctor`（T05）& 其余生命周期/配置命令（T06）」推进，详见 spec「关键决策」与 ADR-0015。

**界面定稿**：`.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/assets/final-cli-v1.html`（SHA-256 `7ac7a1550734cc1e5b7a1a56c1770ab93a2088a4fd60082fabed3e555a4d9e67`）；界面约定摘要、组件映射表、正向安全折叠白名单与还原要点见 `.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/assets/final-cli-v1-mapping.md`。

**测试命令**（与 `.github/workflows/ci.yml` 对齐）：
- 单个测试：`CGO_ENABLED=1 go test -race -count=1 -v <pkg> -run <TestName>`（静态复验：`CGO_ENABLED=0 go test -count=1 -v <pkg> -run <TestName>`）
- 快检：`CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
- 受影响范围：`CGO_ENABLED=1 go test -race -count=1 ./cmd/agent-hud ./internal/domain/hud ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/i18n ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go test -count=1 ./cmd/agent-hud ./internal/domain/hud ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/i18n ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/daemon ./internal/adapter/inbound/cli ./internal/app`
- 全量：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./...`

**收尾预先决定**：做完再问

## 权威接口表（唯一定义点，下文各任务直接沿用）

| 模块 | 精确签名 / 字段 |
|---|---|
| `internal/domain/hud` | `func IsRedactedOrEscapedModelID(raw string) bool`、`func CanonicalAgyModelFamily(raw string) string`、`func IsAgyModelCompatible(activeID, activeDisplay, candidateModel string) bool`、`func EvaluateAgyDBModelSwitched(rawActiveID, activeDisplay string, agyDB *AgyDBTelemetry) bool`、包内 `agyMachineAndDisplayCompatible(machineFam, dispFam string) bool`（共享 `CanonicalModelFamily` 保持不变） |
| `internal/domain/hud` | `state.go` 新增 `MetricRatio.UsedSource string`（`json:"-"`）及 `CanonicalState.TranscriptContextUsed int64` / `TranscriptContextModel string` / `TranscriptContextEstimated bool`（均 `json:"-"`）；`context_budget.go` 新增 `ContextSourceEvidence.TranscriptUsed int64` / `ProvenanceVersion int`（均 `json:"-"`）与 `AgyDBTelemetry` `LastResponseModelFamily string`（`json:"lastResponseModelFamily,omitempty"`）/ `LastModelRedacted bool`（`json:"lastModelRedacted,omitempty"`，仅存于私有 `agydb` v2 缓存；`CanonicalState.AgyDB` 为 `json:"-"`）/ `PreEvaluatedSwitched *bool`（`json:"-"`，`CloneAgyDBTelemetry` 深拷贝） |
| `internal/adapter/outbound/storage/cache` | `storedSessionSnapshot`/`rawStoredSessionSnapshot`/`sessionHashPayload` 仅在磁盘信封持久化 `EvidenceProvenanceVersion`（`2`）与 `EvidenceTranscriptUsed`，加载时还原至 `Evidence` 内存字段（零公开 `inspect --json` 变更） |
| `internal/adapter/outbound/collector/agydb` | `agyDBCacheSchemaVersion = 2`（先经 `layout.SanitizeExternalModelIdentifier` 脱敏再派生族与 `LastModelRedacted`） |
| `internal/adapter/outbound/collector/transcript` | `cursorTelemetryFieldsVersion = 2`（触发 `CandidateTelemetryMigration` 重建旧游标 `LatestContextModel`）；`applyAgyPlannerResponse` 记录 `cs.LatestContextModel`；`(*CursorState).applyToState` 独立写入 `state.TranscriptContext*` 并经 `hud.IsAgyModelCompatible` 与宿主显式零守卫门控 |
| `internal/adapter/outbound/i18n` | `(t *EmbedTranslator) ResolveLocale` 与 `memoryOnlyTranslatorView.ResolveLocale`（纯内存索引零磁盘访问；统一跳过空串、`"auto"`、`C`/`POSIX` 变体及无可用词典标签，含 `LANGUAGE` 与 `AGENT_HUD_SYSTEM_LOCALE`；`canonicalizeTag` 增 `zh-hant*`/`zh-hans*`） |
| `internal/port` | `UpdateReport.PostCommitWarnings []string`（`json:"-"`）；`PathConfigReport.MetadataWarning string` 与 `BinaryStatus.MetadataWarning string`（均 `json:"-"`，零 `--json` Schema 变更） |
| `internal/app` | `explicitEnvLocale(env map[string]string) string`；`telemetry_eval.go` 先调 `hud.EvaluateAgyDBModelSwitched` 剔除被拒 Agy 分子后再调 `ResolvePhysicalContextWindow`（覆盖 Render 及 Inspect 两轮对账）；`swr_coordinator.go` `cloneCanonicalState` 复制 `TranscriptContext*`；`render_service.go` `mergeCollectorResult` 对 Agy 跳过整个通用 `src.Context` 复制块，仅在合并边界校验宿主显式零与当前 `dst.Model` 后合并 `src.TranscriptContext*`；`buildRawContextFromEvidence(hostID, ...)` 按四态表精确设置 `HasHostUsed`/`UsedUnknown`；`UpdateService` 保真 daemon 失败（`dErr==nil` 补 `port.ErrUninstallInProgress`）、结构化 PATH 失败前缀与 `PostCommitWarnings`；`DoctorService.Diagnose` 保留 `Probe` 告警；`OrphanSweepReport.IncompleteDomains` 与 `RepairService` 保留不完整清理、结构化 PATH 失败前缀及未绑定宿主 Skill/Wire-State 告警 |
| `cmd/agent-hud` | `func shouldProbeOSLocale(args []string, env map[string]string) bool`（基于内置 5 语支持集的零磁盘 I/O 保守近似）、`func detectOSLocale() string`（Darwin 另含包内 `parseAppleLanguages(raw string) string` 与可注入探测函数） |
| `internal/adapter/inbound/daemon` | `Server.Run` 先经 `paths.ResolveSocketParent` 拒绝歧义/控制字符路径并 `ensurePrivateSocketDir`，再经有界重试 + 只读 `Probe` 收敛获取持久钉牢父目录套接字租约 `SocketEndpointLease`（`sock+".flock"` + 打开的 `parentDir`），启动 stale 清理走 `paths.RemoveStaleSocketWithLease`，`listenLocalLocked` 禁止 `MkdirAll` 并在 `net.Listen` 后任何可失败步骤前立置 `uln.SetUnlinkOnClose(false)`，随后执行 **16 字节随机 nonce 自连自接核验**（100ms 总期限覆盖 `SetDeadline` 与辅助协程，退出前 `doneCh` 等待辅助协程结束，成功后**立即 `uln.SetDeadline(time.Time{})` 清零监听期限**）再记录 `ownedSockID` 并 `Chmod(0o600)`；`ErrSocketOwnershipReplaced` 严禁走末次 `Probe` 收敛而直接返回含清理诊断的包装错误，最终 `cleanupSock()` 复核父目录/套接字身份并记录 `CleanupSockErr`（置回执 `OK=false`，退出 LIFO 释锁不 unlink）；`waitForDaemonExit` 返回类型化 `daemonExitWaitResult{Exited, Reason, Err}`；`removeStaleSocketSafe` 强制捕获并传入 `expectedParentID`/`expectedSockID` 委托 `paths.RemoveStaleSocketWithLease`（`socket_replaced` 经 IPC 与 verified-PID 双链透传，不锁 `daemon-start.lock`，缺端点禁止额外端点级创建）覆盖 `(*Controller).Shutdown`、`ShutdownIfOutdated` 与 `waitForDaemonExit`；`Probe`（归入 T04 落地）与实例/显式注入 seam `shutdownIfOutdatedWithHooks` |
| `internal/adapter/outbound/storage/paths` | `ResolveSocketParent`、平台分治 `FileIdentity` 与 `LstatFileIdentity`（`file_identity_unix.go` `//go:build unix` 抽取全宽 `(dev, ino)`/`Mode`/`UID` 提供 `SameAs`/`SameAsOSInfo`，绝不将 `unix.Stat_t` 包装送入 `os.SameFile`；`file_identity_windows.go` `//go:build windows` 经 `CreateFile(FILE_FLAG_BACKUP_SEMANTICS|FILE_FLAG_OPEN_REPARSE_POINT)` + `f.Stat()` 句柄直采急切固化 `vol`/`idxhi`/`idxlo` 并委托 `os.SameFile`）、`PinnedDir`（`pinned_dir_unix.go` `//go:build unix` 使用 `O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC` 非阻塞原子无跟随目录 fd，零 FIFO 阻塞；`pinned_dir_windows.go` `//go:build windows` 封装 `*os.Root`）与 `openPinnedDir`/`openVerifiedChildDir`、`IsSocketEndpointFlockHeld`（有界只读目录相对 `unix.Openat(..., O_RDONLY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC)` + `fstat.IsRegular` 零建文件零 FIFO 阻塞探测）、`TryAcquireSocketEndpointFlockExistingDir` 与 `AcquireSocketEndpointFlockInPinnedDir`（强制调用方传入非零 `expectedParentID` + 句柄直绑 UID 校验 + Unix 真内核 `openat(O_NOFOLLOW|O_NONBLOCK)` 带 `EEXIST` 重试与显式共享/排他锁模式 `openRegularFlockInDirNoFollow(..., exclusive)` 零 `MkdirAll` 返回 `SocketEndpointLease`）与统一 `RemoveStaleSocketWithLease`（强制调用方先验 `FileIdentity` 绑定 + `ENOENT` 强制父/锁/双观测复核不绕过并区分 `AlreadyGone`/`Removed` + `ECONNREFUSED` 有界探测 + Darwin `/usr/sbin/netstat -f unix -n` / Linux `/proc/net/unix` 同路径/改名父目录/同目录绝对路径改名叶含 `rawParentOfAddr`+`os.Stat` 解析 `symlink/..` 及 `..` 绝对路径兜底与原地址空置/非活跃/直接重绑定、试连后内核表重拍核验 + 探测后复核 + `lease.ParentDir().RemoveFile`）；`UninstallCleaner.AcquirePurgeDomainLocks` 经 `tryAcquireFlockInPinnedDir` 先经 `openPinnedDir` 非阻塞钉牢 `cacheDir` 再相对获 `L2 EX` 并保活 `(cacheDir, dirID, lockFile, lockID)`（部分失败关闭已钉牢目录并逆序释锁，零 `port` 变更），`purgeCache` Pass 1 入口、Pass 2 首部及每阶段破坏性边界经 `verifyCacheL2Authority()` 复核目录与 `lifecycle-cache.flock` 身份，Pass 1 经 `openVerifiedChildDir` 验证并跨 Pass 1→Pass 2 继承保活全部受管子目录句柄/身份，Pass 2 首部先执行只读全量 `verifyAllPass1ChildrenUnchanged` 拦截漂移（零误删顶层或前置子目录文件），随后全链经已保活 `PinnedDir` + `cleanWhitelistedDirInPinnedDir`/`removeDeadLockInPinnedDir`/`cleanStubDirLeavesInPinnedDir`/`removeDirIfEmptyInPinnedDir` 完成变更（`daemon.sock.flock` 视为 `actionPreserve`、`daemon.sock` 经 `actionRemoveManagedSocket` 委托 `RemoveStaleSocketWithLease`，仅 `Removed==true` 记入 `RemovedPaths`，漂移时以 `Status="failed"` 及 `"socket_replaced: ..."`/`"cache_dir_replaced: ..."`/`"cache_lock_replaced: ..."`/`"child_dir_replaced: ..."` 写入 `PurgeStepResult.Message`）；`SweepOrphans` 永久跳过 `path-home.lock`/`path-user.lock` 并新增 `SweepReport.IncompleteDomains`；`repairManagedSymlink` 保留 Windows `not_applicable` 早退与尾随空格兼容，POSIX 经权威 `cleanDD` 对齐 `LifecycleDataLockPath` + 锁前非阻塞 `openPinnedDir`/`openVerifiedChildDir` 阻断根内相对符号链接与 FIFO + 初始句柄保活的全程非阻塞 `PinnedDir`/`FileIdentity`（含 `ensurePOSIXSymlink` 与 `rollbackSymlinkChecked`）钉牢双目录与四锁身份（`L1a/L1b` 显式走 `exclusive=false` 即 `LOCK_SH|LOCK_NB`；第四锁在独立与重叠/嵌套布局下均保活 `(sharedLockDirPinned, sharedLockDirID, sharedLockFile, sharedLockID)`，重叠/嵌套于 `cleanDD`/`binDir` 时经 `openVerifiedChildDir` 走钉牢无 `MkdirAll` 无 FIFO 阻塞路径；获锁后、变更软链接前及落盘元数据前均经 `verifyAllRepairLocksIntact()` 复核目录与四锁文件身份连续性）完成校验、`readLiveBinaryPublishGenIDInPinnedDir` 与 `writeManagedPathMetadataInPinnedDir` 落盘；`InspectPath`/`InspectBinary` 填充 `MetadataWarning`；`export_test.go` 导出测试钩子 setter 供 `package paths_test` 零循环依赖调用 |
| `internal/adapter/outbound/storage/settings` | `EnsureManagedSkillForUpdate` 保持 ADR-0013 锁与二进制身份校验顺序后在 `os.Lstat(sp)` 缺失早退前先只读分类独立 Skill；`enrichInspectStatus` 保留 `readWireStateReadOnly` 损坏/不可读错误（`WireStatePresent=true, WireStateDrift=true`） |
| `internal/adapter/inbound/cli` | `type cobraRunConfig struct { Ctx context.Context; Stdin io.Reader; Stdout, Stderr io.Writer; Env map[string]string; Locale string; Verbose *bool; ExitCode *int; GOOS string }`；穷举根级前置参数语法守卫；`strictHelpValue`（`Type()=="bool"`, `String()` 初始 `"false"`, `IsBoolFlag()==true`, `NoOptDefVal="true"`, `Set()` 拒收畸形与 `false`）；预检拦截 flag 位 `-test.*`；包内 `withRootCmdBuildObserver(ctx, fn)`（并发安全，覆盖 `cli.Run` 与 `Runner.Run` 双入口） |
| `internal/adapter/inbound/cli` | `func newRootCmd(r *Runner, cfg cobraRunConfig) *cobra.Command` |
| `internal/adapter/inbound/cli` | `func normalizeRootArgs(args []string) ([]string, error)`、`func normalizeCompatFlags(args []string) []string`、`func wantsJSONEnvelope(args []string) bool` |
| `internal/adapter/inbound/cli` | `func newCLIPresenter(tr port.Translator, locale string, env map[string]string, stdout, stderr io.Writer, verbose bool) *cliPresenter` |
| `internal/adapter/inbound/cli` | `func (p *cliPresenter) RenderUpdate(rep port.UpdateReport, err error, goos string)` |
| `internal/adapter/inbound/cli` | `func (p *cliPresenter) RenderDoctor(rep port.DoctorReport)`、`func (p *cliPresenter) RenderRepair(rep port.RepairReport)` |
| `internal/adapter/inbound/cli` | `func (p *cliPresenter) RenderPath(rep port.PathConfigReport, err error)`、`func (p *cliPresenter) RenderInitDetect(rep port.InitDetectReport)`、`func (p *cliPresenter) RenderInitApply(rep port.InitApplyReport, err error)`、`func (p *cliPresenter) RenderWire(res port.WireResult)`、`func (p *cliPresenter) RenderUnwire(res port.UnwireResult)`、`func (p *cliPresenter) RenderSync(rep port.SyncReport, target string)`、`func (p *cliPresenter) RenderUninstallPlan(plan port.UninstallPlan)`、`func (p *cliPresenter) RenderUninstallApply(rep port.UninstallReport, err error)`、`func (p *cliPresenter) RenderConfigInspect(rep port.ConfigInspectReport)`、`func (p *cliPresenter) RenderConfigApply(rep port.ConfigPatchResult)`、`func (p *cliPresenter) RenderConfigThemes(rep port.ThemeCatalogReport)`、`func (p *cliPresenter) RenderConfigUndoReset(action, scope string)` |

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 修复 Agy 分级模型匹配、缓存升版、脱敏与全链路/离线三态保真 | — | — | `IsRedactedOrEscapedModelID`/`CanonicalAgyModelFamily`、`AgyDBTelemetry` 3 新字段与 `CloneAgyDBTelemetry` 深拷贝、`agyDBCacheSchemaVersion=2`、`telemetry_eval`/`inspect_service` 全链路强 ID 隔离与离线三态 |
| T02 扩展系统语言自动探测、全链路 `auto` 对齐与 5 语言 CLI 词典 | — | — | `ResolveLocale`（跳过 `"auto"`、`LANGUAGE`、`AGENT_HUD_SYSTEM_LOCALE`）、`explicitEnvLocale`（`InspectService`/`RenderService`）、`shouldProbeOSLocale`/`detectOSLocale`、全量 5 语 `cli.*` 词典 |
| T03 引入 Cobra v1.10.2 命令树、双层热路径直通与补全 | T02 | `ResolveLocale`、`cli.help.*`/`cli.flag.*`/`cli.err.*` | `cobraRunConfig`、`newRootCmd`、`normalizeRootArgs`/`normalizeCompatFlags`/`wantsJSONEnvelope`、`completion` |
| T04 构建双流统一 CLI Presenter、服务层真值保真与 `update` 输出 | T02, T03 | `newRootCmd`、`cobraRunConfig.Verbose`、`cli.out.update.*` | `daemon.Probe`/`ShutdownIfOutdated`/`waitForDaemonExit`、`repairManagedSymlink` 五步算法、`UpdateReport.PostCommitWarnings`、`UpdateService`、`EnsureManagedSkillForUpdate`、`cliPresenter`、`RenderUpdate` |
| T05 接入 `doctor` 与 `doctor --fix` 人类输出及探测/PATH/Skill 保真 | T04 | `cliPresenter`、`daemon.Probe`、`repairManagedSymlink`、`cli.out.doctor.*` | `InspectPath`/`InspectBinary` `MetadataWarning`、`SweepReport`/`OrphanSweepReport.IncompleteDomains`、`enrichInspectStatus`、`DoctorService.Diagnose`、`RepairService`、`RenderDoctor`、`RenderRepair` |
| T06 接入生命周期与配置子命令人类输出 | T04 | `cliPresenter`、`cli.out.{path,init,wire,sync,uninstall,config}.*` | 剩余 12 个 `Render*` 方法与全链路 5 语/`NO_COLOR`/脱敏验证 |

---

### 任务 1：修复 Agy 分级模型匹配、缓存升版、脱敏与全链路/离线三态保真

**交付与验证**：保留共享 `hud.CanonicalModelFamily` 与 `layout.SanitizeExternalModelIdentifier` 零变更；所有新增出处字段（`state.go` 中 `MetricRatio.UsedSource`、`CanonicalState.TranscriptContext*`，`context_budget.go` 中 `ContextSourceEvidence.TranscriptUsed`/`ProvenanceVersion`）均用 `json:"-"` 保持 `inspect --json` 公开 Schema 100% 兼容（零新增内部字段，按真实出处规范保留或省略既有 `omitempty` 字段，含实测 `0` token 时 `hasHostUsed=true` 与省略 `0` 值 `hostUsed` 共存），仅由磁盘缓存信封 `storedSessionSnapshot` 持久化；升版 `cursorTelemetryFieldsVersion = 2` 自动迁移旧游标补齐 `LatestContextModel`；在 `telemetry_eval.go` 提取并先行执行 `hud.EvaluateAgyDBModelSwitched`（先于 `ResolvePhysicalContextWindow`，覆盖 Render 与 Inspect 两轮对账）剔除被拒 transcript/legacy 分子；在 `render_service.go` `mergeCollectorResult` 对 Agy 跳过整个通用 `src.Context` 复制块，仅校验宿主显式零与当前 `dst.Model` 后合并 `src.TranscriptContext*`；升级 `agydb` 缓存至 `schemaVersion = 2` 并先脱敏后派生族；同步更新 `CloneAgyDBTelemetry` 深拷贝三态 `PreEvaluatedSwitched *bool`；`InspectService` 离线重投影对 `true`/`false` 两种快照均保真。对应 spec `MODIFIED Requirements / Agy 本地 DB 分级模型身份匹配、缓存升版、脱敏与全链路三源分子隔离（零公开 JSON 漂移）` 全部 2 个 Scenario。

**文件**：
- 修改：`internal/domain/hud/state.go`（`MetricRatio.UsedSource`、`CanonicalState.TranscriptContextUsed`/`TranscriptContextModel`/`TranscriptContextEstimated`，均 `json:"-"`）
- 修改：`internal/domain/hud/context_budget.go`（`ContextSourceEvidence.TranscriptUsed`/`ProvenanceVersion` 均 `json:"-"`、`IsRedactedOrEscapedModelID`、`CanonicalAgyModelFamily`、`agyMachineAndDisplayCompatible`、`IsAgyModelCompatible`、`EvaluateAgyDBModelSwitched`、`AgyDBTelemetry`、`CloneAgyDBTelemetry`、`ReconcileContextBudget`）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（磁盘信封 `storedSessionSnapshot`/`rawStoredSessionSnapshot`/`sessionHashPayload` 持久化与还原 `EvidenceProvenanceVersion`/`EvidenceTranscriptUsed`）
- 修改：`internal/adapter/outbound/collector/transcript/cursor.go`（`cursorTelemetryFieldsVersion = 2`、`applyAgyPlannerResponse` 记录 `LatestContextModel`，`(*CursorState).applyToState` 独立写入 `TranscriptContext*` 并按 `hud.IsAgyModelCompatible` 与宿主显式零守卫门控，保持直调 collector 与 `transcript/context_accuracy_test.go:26-52` 兼容）
- 修改：`internal/app/swr_coordinator.go`、`internal/app/export_test.go`（`cloneCanonicalState` 复制 `TranscriptContext*`；新增并发安全测试观测钩子 `onFreshHit`/`onStaleHit` 并在 `internal/app/export_test.go` 导出 `SetSWRHitObserverForTest` 供 `package app_test` 调用）
- 修改：`internal/app/render_service.go`（`mergeCollectorResult` 对 Agy 跳过整个通用 `src.Context` 复制块，严禁透传缓存 `Used`/`Limit`/`UsedPct`/`HasPct`/`PctSource`/`LimitSource`，仅校验宿主显式零与当前 `dst.Model` 后合并 `src.TranscriptContext*`）
- 修改：`internal/app/telemetry_eval.go`（分离 `rawMachineID` 与 `lookupModelID`，向 `ActiveModelID` 仅传 `rawMachineID`；在调用 `ResolvePhysicalContextWindow` 之前先用 `hud.EvaluateAgyDBModelSwitched` 清除被拒 transcript/legacy 分子，覆盖 Render 及 Inspect 两轮对账）
- 修改：`internal/adapter/outbound/collector/agydb/collector.go`（`agyDBCacheSchemaVersion = 2`、先脱敏后填充模型族与 `LastModelRedacted`）
- 修改：`internal/app/inspect_service.go`（Agy 禁止从 `ev.ModelID` 回填 `state.Model.ID`；`buildRawContextFromEvidence` 两处调用区分 `ProvenanceVersion >= 2` / `< 2`（`legacy_unverified`）与 `TranscriptUsed`，禁止提升 `ObservedUsed`；离线重投影对 `true`/`false` 均写入三态 `PreEvaluatedSwitched *bool`）
- 测试：`internal/domain/hud/context_budget_test.go`、`internal/adapter/outbound/collector/agydb/collector_test.go`、`internal/adapter/outbound/collector/transcript/context_accuracy_test.go`、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`、`internal/adapter/outbound/host/claude/context_accuracy_t05_test.go`、`internal/app/agydb_integration_test.go`、`internal/app/inspect_context_diagnostics_test.go`

**接口**：
- 消费：无
- 产出：权威接口表中 `internal/domain/hud`、`internal/adapter/outbound/storage/cache`、`internal/adapter/outbound/collector/agydb` 与 `internal/adapter/outbound/collector/transcript` 全部条目

- [ ] **步骤 1：准备最小可编译接口骨架并编写失败测试**

  先在 `internal/domain/hud/state.go` 添加 `MetricRatio.UsedSource` 与 `CanonicalState.TranscriptContext*`（均 `json:"-"`），在 `internal/domain/hud/context_budget.go` 添加 `ContextSourceEvidence.TranscriptUsed`/`ProvenanceVersion`（均 `json:"-"`）、`AgyDBTelemetry` 的 3 个新字段（`LastResponseModelFamily` 与 `LastModelRedacted` 带 `omitempty` 供私有 v2 缓存往返，`PreEvaluatedSwitched *bool` 标 `json:"-"`）及沿用旧行为的最小桩函数（`IsRedactedOrEscapedModelID` 暂返 `false`、`CanonicalAgyModelFamily` 暂转发 `CanonicalModelFamily`、`IsAgyModelCompatible` 暂返 `true`、`EvaluateAgyDBModelSwitched` 暂返 `false`），并在 `internal/app/swr_coordinator.go` 与 `internal/app/export_test.go` 添加并发安全的测试观测钩子（`onFreshHit`/`onStaleHit` 及 `SetSWRHitObserverForTest`），使 `package app_test` 全部新增测试直接编译并通过断言验证真实行为红态：
  1. `internal/domain/hud/context_budget_test.go` 新增 `TestAgyTieredModelMatchSuffixNormalizationAndClone`：
     - 表驱动测试 `CanonicalAgyModelFamily`：`gemini-4-neon-xhigh` → `gemini-4-neon`、`model-20261229-xhigh` → `model`、`model-xhigh-20261229` → `model`、`claude-sonnet-4-5` → `claude-sonnet-4-5`、`gemini-2.5-flash` → `gemini-2-5-flash`、`custom-fast` → `custom-fast`、`custom-none` → `custom-none`、`redacted-model-0123456789ab` → `""`、`redacted-model-0123456789ab/gemini-2.5-pro` → `""`、`ext-model-0123456789ab/gemini-2.5-pro` → `""`；断言共享 `CanonicalModelFamily("custom-model-fast") != CanonicalModelFamily("custom-model")`；验证 `CloneAgyDBTelemetry` 对 `PreEvaluatedSwitched` 的 `nil`/`true`/`false` 三态深拷贝且修改副本不影响原对象。
     - 正例 4 变体（含 `ActiveModelID="gemini-4-neon-xhigh"` + `LastResponseModelFamily="gemini-4-neon"`、`LastResponseModelFamily=""`、`model-20261229-xhigh`、`ActiveModelID=""` + `ActiveModelDisplay="Gemini Neon (XHigh)"`）→ 均得 `AgyDBModelSwitched=false, ReconcileState="authoritative", HasLimit=true, Limit=512000, Used=479601`，且 `ActiveModelID=""` 时 `d.Evidence.ModelID == ""`。
     - 反例 **8 场景完整矩阵**（同展示名不同版本 ID：`ActiveModelID="gemini-5-neon-xhigh"`, `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `LastResponseModelFamily="gemini-4-neon"`, `LastModelFamily="gemini-neon"`），逐条显式指定全部输入与诊断断言：
       1. `autoCompact` + 无 override + `HasHostUsedPct=true, HostUsedPct=61, UsedUnknown=true` → `AgyDBModelSwitched=true, ReconcileState="stdin_pct_only", HasLimit=false`；
       2. `autoCompact` + 无 override + `HasHostUsedPct=false, UsedUnknown=true` → `AgyDBModelSwitched=true, ReconcileState="degraded", HasLimit=false`；
       3. `autoCompact` + pricing override（`PhysicalLimit=300000, PhysicalLimitSource="override"`）+ 可信宿主分子（`HasHostUsed=true, Used=120000, UsedUnknown=false`）→ `AgyDBModelSwitched=true, ReconcileState="override", EffectiveLimitSource="override", Limit=300000`；
       4. `autoCompact` + pricing override（`PhysicalLimit=300000, PhysicalLimitSource="override"`）+ 无可信分子（`HasHostUsed=false, UsedUnknown=true, HasHostUsedPct=true, HostUsedPct=30`）→ `AgyDBModelSwitched=true, ReconcileState="stdin_pct_only", EffectiveLimitSource="override"`；
       5. `autoCompact` + `AgyOverrideRaw="400000"` + 可信宿主分子（`HasHostUsed=true, Used=120000, UsedUnknown=false`）→ `AgyDBModelSwitched=true, ReconcileState="authoritative", EffectiveLimitSource="agy_override", Limit=400000`；
       6. `autoCompact` + `AgyOverrideRaw="400000"` + 无可信分子（`HasHostUsed=false, UsedUnknown=true, HasHostUsedPct=true, HostUsedPct=30`）→ `AgyDBModelSwitched=true, ReconcileState="stdin_pct_only", EffectiveLimitSource="agy_override"`；
       7. `physical` + `PhysicalLimit=1048576, PhysicalLimitSource="host"` + 可信宿主分子（`HasHostUsed=true, Used=200000, UsedUnknown=false`）→ `AgyDBModelSwitched=true, ReconcileState="physical_mode", Limit=1048576`；
       8. `physical` + `PhysicalLimit=1048576, PhysicalLimitSource="host"` + 无可信分子（`HasHostUsed=false, UsedUnknown=true, HasHostUsedPct=true`）→ `AgyDBModelSwitched=true, ReconcileState="degraded", Limit=1048576, HasPct=false`。
     - 反例 `@v` 版本截尾冲突、普通模型滞后展示名跨族反例与 Orchestrator 展示名滞后：`ActiveModelID="redacted-model-aaaaaaaaaaaa/gemini-2.5-pro"` vs `LastModelRedacted=true` → `AgyDBModelSwitched=true`；**普通模型滞后展示名跨族反例**（`IsOrchestrator=false`）：(i) `ActiveModelID="claude-opus-4-6"`, `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `LastResponseModelFamily=""`, `LastModelFamily="gemini-neon"` → `AgyDBModelSwitched=true`；(ii) `ActiveModelID="gemini-4-carbon-high"`, `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `LastResponseModelFamily=""`, `LastModelFamily="gemini-neon"` → `AgyDBModelSwitched=true`；(iii) 对称 DB 滞后展示名：`ActiveModelID=""`, `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `LastResponseModelFamily="claude-opus-4-6"`, `LastModelFamily="gemini-neon"` → `AgyDBModelSwitched=true`；同时验证 Tier 2 正例（`ActiveModelID="gemini-4-neon-xhigh"`, `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `LastResponseModelFamily=""`, `LastModelFamily="gemini-neon"`，以及 `ActiveModelID=""`, `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `LastResponseModelFamily="gemini-4-neon"`, `LastModelFamily=""`）保持 `AgyDBModelSwitched=false`；`IsOrchestrator=true, ActiveModelID="claude-opus-4-6", ActiveModelDisplay="Orchestrator (stale)"` → `AgyDBModelSwitched=true`。
  2. `internal/adapter/outbound/collector/agydb/collector_test.go` 新增 `TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields`：
     - 预置 `schemaVersion: 1` 缓存 → 触发重扫并落盘 `schemaVersion: 2`，并分设**两组独立 v2 缓存二次命中往返夹具**（均断言零 B-tree 读页与 `PreEvaluatedSwitched == nil`）：(i) 正常模型夹具断言非空 `LastResponseModelFamily == "gemini-4-neon"` 与 `LastModelRedacted == false` 往返保留；(ii) 脱敏模型夹具断言 `LastModelRedacted == true` 与 `LastResponseModelFamily == ""` 往返保留；
     - 注入 `DisplayName="sk-secret123456"`、`ResponseModel="https://user:pass@host/sk-secret123456"` 与 `ResponseModel="gemini-2.5-pro@v1.2"` → 断言落盘缓存 JSON 与 `Telemetry` 零含敏感串且 `LastModelRedacted == true`、`LastResponseModelFamily == ""`。
  3. `internal/adapter/outbound/host/claude/context_accuracy_t05_test.go` 新增 `TestClaudeAutoCompactLookupDoesNotMergeFastSuffixModel`：在完整 Claude normalizer 路径下验证 `modelSettings["custom-model"]` 绝不误命中 `"custom-model-fast"`。
  4. `internal/app/agydb_integration_test.go` 新增 `TestAgyRenderAndLiveInspectEndToEndModelMatching`：
     - (a) 完整 `RenderService.Render`：`model={"id":"gemini-4-neon-xhigh","display_name":"Gemini Neon (XHigh)"}` 与缺失 ID `model={"id":"","display_name":"Gemini Neon (XHigh)"}` 配合 DB `DisplayName="Gemini Neon (XHigh)"`、`ResponseModel="gemini-4-neon"`、`CtxUsed=479601`、`CtxMax=512000`，均输出 `94%` 与 `479.6k/512k`；
     - (b) **缺失 ID Render → 持久化 `SessionSnapshot`（`479601/512000`，同时覆盖干净快照与旧快照 `ev.ModelID="Gemini Neon (XHigh)"` 变体）→ 修改实时 DB 分子为 `491234/512000` → 实时 `InspectService.Inspect`**：断言实时采集器被精确调用 1 次、`AgyDBModelSwitched == false`、`State.Context.Used == 491234`（证明采用实时 DB 读数而非离线回放 `479601`）、`State.Context.Limit == 512000`、`ReconcileState == "authoritative"`；
     - (c) **实时 Inspect 三源分子出处隔离、旧快照/旧游标升级、SWR 全量上下文隔离与公开 JSON Schema 兼容回归**：
       - (c1)–(c3)：Render 仅提供 `used_percentage=93.8` 无 `used_tokens`，分别构造仅匹配 DB、含旧模型 transcript `250283`（另附预置 `telemetryFieldsVersion=1` 缺 `latestContextModel` 的真实旧磁盘游标验证自动迁移重扫）+ 匹配 DB、含同模型 transcript `250283` + 匹配 DB；随后实时 DB 切为 `ResponseModel="claude-opus-4-6"`，验证 pricing override / Agy override / **`provisional 512000` vs 更小 `catalog 200000` 物理窗口收敛（`PhysicalLimit==200000, PhysicalLimitSource=="catalog"`、`physical` 模式 `Limit==200000`、`50%` Agy 百分比覆写 `EffectiveLimit==100000`）** / `physical` 及 `CatalogRawLimit` 二次对账均输出 `stdin_pct_only` / `degraded`、`Used == 0`、`ObservedUsed == 0`；**公开 JSON Schema 校验**：递归核对 `json.Marshal(inspectReport)` 仅含既定允许公开字段（禁止 `usedSource`/`transcriptUsed`/`provenanceVersion`/`transcriptContext*`），并按出处分别断言可选 `omitempty` 字段（transcript 支撑快照不再误写 `hostUsed`/`hasHostUsed`，真实 stdin 非零快照保留二者，实测 `0` token 场景保留 `hasHostUsed=true` 同时省略 `0` 值 `hostUsed`），同时磁盘快照文件持久化 `evidenceProvenanceVersion=2`；
       - (c4) **旧版未验证快照升级回归**：直接写入升级前序列化 JSON 快照（附完整合法 `PrivacyPolicy` 与经校验的 `AgyConvRootDigest` 以真实穿过 `inspect_service.go:230-249` 实时隐私门控，无 `evidenceProvenanceVersion`，含 `schemaVersion=1, hasHostUsed=true, hostUsed=250283, hostLimit=512000, hostLimitSource="provisional", catalogRawLimit=200000, observedUsed=479601`），验证实时 Inspect 遇 DB 切为 `claude-opus-4-6` 时保守 fail-closed（`PhysicalLimit==200000, PhysicalLimitSource=="catalog"`、`50%` Agy 覆写 `EffectiveLimit==100000`、输出 `stdin_pct_only` / `degraded`、`Used == 0`、`ObservedUsed == 0`），而无 DB 切换时仍兼容旧版 `agy-repro`；
       - (c5) **真实 `SWRCoordinator` 连续渲染全量上下文隔离回归（保持不变的 domain key、文件 mtime/size 与签名及兼容 `sourceGen` 锚点；确定性时钟推进 `< 1s` + 并发安全 `SWRCoordinator` 新鲜/陈旧命中观测器 + 采集器计数器，断言每组 `collectCalls == 1 && freshHits["transcript"] == 1 && staleHits["transcript"] == 0` 确凿证明真命中新鲜缓存且零后台刷新，并同时断言展示比例、`ContextDiagnostics` 与落盘 `Evidence`）**：① 模型 A（带 `used_percentage=93.8`、物理窗口 `512000` 与匹配 transcript `250283`）渲染命中 SWR 后，同会话切换模型 B（无百分比、无物理窗口、无分子、无 DB）立刻再次渲染 → 命中新鲜缓存且绝不泄漏旧 `93.8%`（`PctSource="host"`）、旧物理窗口 `512000` 或旧 `250283`；② 第一次含显式 stdin `used_tokens=120000`（无 transcript 分子）渲染后，第二次缺失 stdin 分子立刻再次渲染 → 命中新鲜缓存且绝不泄漏 `120000`；③ 当前显式宿主零（`used_tokens=0` 或 `used_percentage=0`）对抗缓存 transcript `250283` → 命中新鲜缓存且显式零胜出（实测 `used_tokens=0` 时 `Evidence.HasHostUsed == true`）；④ 当前显式非零 stdin `used_tokens=120000` 对抗缓存 transcript `250283` → 命中新鲜缓存且当前 stdin `120000`（`Evidence.HasHostUsed == true`）胜出；
     - (d) 同展示名不同版本 ID（`gemini-5-neon-xhigh` vs DB `gemini-4-neon`）与 `@v` 冲突（`gemini-2.5-pro@v1.2` vs DB `gemini-2.5-pro@v2.0`）均降级为纯 `%`（不含 `/512k`）。
  5. `internal/app/inspect_context_diagnostics_test.go` 新增 `TestInspectOfflineReprojectionPreservesBothAgySwitchedStatesAndCodexBoundary`：
     - 经公开 `InspectService.Inspect` 验证普通模型离线快照（DB 不可访问，显式固定物理窗口 `1_048_576`）：
       - `AgyDBModelSwitched=false` 快照在 `autoCompact` 下得 `Used=479601, Limit=512000, ReconcileState="authoritative", AgyDBModelSwitched=false`；切 `physical` 得 `Used=479601, Limit=1048576, ReconcileState="physical_mode", AgyDBModelSwitched=false`；切回 `autoCompact` 恢复 `Used=479601, Limit=512000, ReconcileState="authoritative", AgyDBModelSwitched=false`；
       - `AgyDBModelSwitched=true` 快照在 `autoCompact ↔ physical` 重投影后全程保留 `AgyDBAvailable=true` 与 `AgyDBModelSwitched=true`；
     - 经公开 `InspectService.Inspect` 验证 Codex 快照 `custom-model` 遇实时 rollout `custom-model-fast` 时拒绝替换。

- [ ] **步骤 2：确认有效红**

  先确认 `command -v sqlite3` 可用，再分别独立运行三包目标测试并确认均为行为断言失败（零编译错误、零 `--- SKIP:`）：
  1. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/domain/hud -run TestAgyTieredModelMatchSuffixNormalizationAndClone`
  2. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields`
  3. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestAgyRenderAndLiveInspectEndToEndModelMatching|TestInspectOfflineReprojectionPreservesBothAgySwitchedStatesAndCodexBoundary"`
  预期：三包均顺利编译并分别在目标行为断言失败（Agy 正例误判切换、v1 缓存未失效、实时/离线 Inspect 丢失切换状态）。

- [ ] **步骤 3：最小实现**

  1. `internal/domain/hud/state.go` 与 `internal/domain/hud/context_budget.go`：保持 `CanonicalModelFamily` 原样不动，所有新增出处字段均标注 `json:"-"`；实现 `IsRedactedOrEscapedModelID`、`CanonicalAgyModelFamily`、`agyMachineAndDisplayCompatible`、`IsAgyModelCompatible`、`EvaluateAgyDBModelSwitched`、`CloneAgyDBTelemetry` 深拷贝 `PreEvaluatedSwitched`；按 spec 五步分级规则更新 `ReconcileContextBudget`（复用 `EvaluateAgyDBModelSwitched`；`diag.Evidence.ProvenanceVersion = 2`；Agy 判 `agyDBSwitched=true` 时拒绝消费 `UsedSource=="transcript"` 或 `"legacy_unverified"` 并清零 `used`/`hasUsed` 且不回填至 `diag.ObservedUsed`）。
  2. `internal/adapter/outbound/storage/cache/session_snapshot.go`：仅在磁盘信封 `storedSessionSnapshot`/`rawStoredSessionSnapshot`/`sessionHashPayload` 持久化与还原 `EvidenceProvenanceVersion`/`EvidenceTranscriptUsed`。
  3. `internal/adapter/outbound/collector/transcript/cursor.go`、`internal/app/swr_coordinator.go` 与 `internal/app/render_service.go`：升 `cursorTelemetryFieldsVersion = 2`、`applyAgyPlannerResponse` 记录 `cs.LatestContextModel`、`(*CursorState).applyToState` 独立写 `state.TranscriptContext*`（直调 collector 保持兼容与显式零守卫）；`cloneCanonicalState` 复制 `TranscriptContext*`；`mergeCollectorResult` 对 Agy 跳过整个通用 `src.Context` 复制块，仅在校验宿主显式零与当前 `dst.Model` 后合并 `src.TranscriptContext*` 设 `UsedSource="transcript"`。
  4. `internal/app/telemetry_eval.go`：分离 `rawMachineID` 与 `lookupModelID`，向 `hud.ContextReconcileInput.ActiveModelID` 仅传 `rawMachineID`；在调用 `ResolvePhysicalContextWindow` 前先执行 `hud.EvaluateAgyDBModelSwitched`，若切换则清除非显式宿主 `transcript`/`legacy_unverified` 分子（覆盖 Render 与 Inspect 两轮对账）。
  5. `internal/adapter/outbound/collector/agydb/collector.go`：升 `agyDBCacheSchemaVersion = 2`；先经 `layout.SanitizeExternalModelIdentifier` 脱敏 `latest.DisplayName` 与 `latest.ResponseModel`，再填充 `LastModelName`、`LastModelFamily`、`LastResponseModelFamily`、`LastModelRedacted`。
  6. `internal/app/inspect_service.go`：`reconstructStateFromEvidence` 对 `strings.EqualFold(state.HostID, "agy")` 跳过 `ev.ModelID → state.Model.ID` 回填；`buildRawContextFromEvidence(hostID, ...)` 两处调用对 Agy 严禁提升 `ev.ObservedUsed` 并按四态表设置 `HasHostUsed`/`UsedUnknown`（显式宿主 `HasHostUsed=true, UsedUnknown=false`；合法 transcript `HasHostUsed=false, UsedUnknown=false, UsedSource="transcript"`；旧未验证正分子 `HasHostUsed=false, UsedUnknown=false, UsedSource="legacy_unverified"`；缺失分子 `HasHostUsed=false, UsedUnknown=(ev.HasHostUsedPct || ev.HostLimit > 0 || snapCtx.UsedUnknown)`）；离线重投影对 `true`/`false` 均写入三态 `PreEvaluatedSwitched *bool`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`command -v sqlite3 && CGO_ENABLED=1 go test -race -count=1 -v ./internal/domain/hud -run "TestAgyTieredModelMatchSuffixNormalizationAndClone|TestReconcileContextBudgetUnifiedPrecedenceAllFourHosts" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/collector/transcript && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/cache -run TestSessionSnapshot && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/host/claude -run TestClaudeAutoCompactLookupDoesNotMergeFastSuffixModel && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestAgyRenderAndLiveInspectEndToEndModelMatching|TestInspectOfflineReprojectionPreservesBothAgySwitchedStatesAndCodexBoundary|TestAgyLiveRealTranscriptOverridesHostCompactionPctAndFallbackShowsPctOnly" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，核对 `-v` 输出中所有目标测试零 `--- SKIP:`。

- [ ] **步骤 5：提交**

  `git commit -m "fix(T01): isolate Agy machine ID end-to-end, add cache v2 sanitization and tri-state offline reprojection"`

红转绿记录：

---

### 任务 2：扩展系统语言自动探测、全链路 `auto` 对齐与 5 语言 CLI 帮助/输出词典

**交付与验证**：将空串与大小写不敏感 `"auto"` 在全链路（`shouldProbeOSLocale`、`ResolveLocale`、`InspectService`、`RenderService` 正常/`RenderFallback`/配置重载）统一视为未指定语言；扩展 `i18n.ResolveLocale` 跳过 env 中的 `"auto"`、支持 `LANGUAGE` 冒号列表（跳过 `C`/`POSIX` 及其 `.UTF-8` 变体，命中首个可用词典）、`zh-hant*`/`zh-hans*` 规范化与 `AGENT_HUD_SYSTEM_LOCALE` 兜底；在 `cmd/agent-hud/` 实现跨平台 OS 语言探测；在 5 份内置词库补齐全部 `cli.*` 键并 100% 键一致。对应 spec `ADDED Requirements / 首次启用按系统语言自动识别全量 5 语言 CLI 文本` 词典、服务与探测层。

**文件**：
- 创建：`cmd/agent-hud/locale_windows.go`（`//go:build windows`）、`cmd/agent-hud/locale_darwin.go`（`//go:build darwin`）、`cmd/agent-hud/locale_other.go`（`//go:build !darwin && !windows`）
- 修改：`cmd/agent-hud/main.go`（经 `shouldProbeOSLocale` 门控按需注入 `AGENT_HUD_SYSTEM_LOCALE`）
- 修改：`internal/adapter/outbound/i18n/translator.go`（`ResolveLocale` 与 `canonicalizeTag`）
- 修改：`internal/app/inspect_service.go`、`internal/app/render_service.go`（共享 `explicitEnvLocale(env)` 跳过 `"auto"`，覆盖 Inspect、正常 Render、`RenderFallback` 与配置重载路径）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（补齐 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 全量 5 语词条）
- 测试：`internal/adapter/outbound/i18n/translator_test.go`、`internal/app/render_service_test.go`、`cmd/agent-hud/main_test.go`、`cmd/agent-hud/locale_darwin_test.go`（`//go:build darwin`）

**接口**：
- 消费：无
- 产出：权威接口表中 `internal/adapter/outbound/i18n`、`internal/app`（`explicitEnvLocale`）与 `cmd/agent-hud` 全部条目

- [ ] **步骤 1：写失败测试**

  1. `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestResolveLocaleAutoEnvLanguageListTraditionalChineseAndSystemFallback`：
     - `AGENT_HUD_LOCALE="auto"` + `LANG="ja_JP.UTF-8"` → `"ja"`；
     - `AGENT_HUD_LOCALE="auto"` + `AGENT_HUD_SYSTEM_LOCALE="zh-CN"`（无 POSIX 变量）→ `"zh-CN"`；
     - `LC_ALL="C.UTF-8"` + `LANG="zz_ZZ.UTF-8"` + `LANGUAGE="ja_JP"` → `"ja"`（穿透 POSIX 占位与无词典标签，不提前退回 `"en"` 或无词典 `"zz-ZZ"`）；
     - `LANGUAGE="zh_TW:zh_CN:en"` → `"zh-TW"`；
     - `LANGUAGE=":auto:C:C.UTF-8:POSIX.UTF-8:ja_JP.UTF-8:en"` → `"ja"`；
     - `LANGUAGE="zz_ZZ:ko_KR.UTF-8"` → `"ko"`（跳过无词典标签，且有自定义 `pt-BR.json` 时 `LANGUAGE="pt_BR:zh_CN"` → `"pt-BR"`）；
     - **无盘 `MemoryOnlyView().ResolveLocale` 验证**：注入在被调用即 `t.Fatal` 的 `readFile` 钩子 + 自定义词典目录，传入 `LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8", LANGUAGE="ja_JP"`，断言返回 `"ja"` 且零磁盘文件读取；
     - `AGENT_HUD_SYSTEM_LOCALE="zh-Hant-HK"` → `"zh-TW"`、`AGENT_HUD_SYSTEM_LOCALE="zh-Hans-SG"` → `"zh-CN"`；
     - `LANG="ja_JP.UTF-8"` + `AGENT_HUD_SYSTEM_LOCALE="zh-CN"` → `"ja"`；
     - 空 `env` → 恒返回 `"en"`。
  2. `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestFiveLanguageCLICatalogKeyParityAndNonEmpty`：验证 5 语 `locales/*.json` 均含全部必需 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 键且非空，并 100% 键一致。
  3. `internal/app/render_service_test.go` 新增 `TestAgentHUDLocaleAutoDoesNotOverrideConfiguredLocaleAcrossServices`（拆 5 个明确子用例）：
     - (a) 正常 `RenderService.Render` + 带 Translator `InspectService.Inspect`：全局配置 `locale="ko"`、env `AGENT_HUD_LOCALE="auto", LANG="ja_JP.UTF-8"` → 均生效 `"ko"`；
     - (b) **无 Translator `InspectService`（`tr == nil`）回退循环**：分别测试 (i) 配置 `locale="ko"` + `AGENT_HUD_LOCALE="auto", LANG="ja_JP.UTF-8"` → `"ko"`，与 (ii) 配置 `locale="auto"` + `AGENT_HUD_LOCALE="auto", LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8", LANGUAGE="ja_JP"` → `"ja"`（验证二级循环不再误选 `"auto"` 或提前停在 `C.UTF-8`/`zz_ZZ`）；
     - (c) 预热 `RenderFallback`：先通过一次正常 `Render` 缓存 `locale="ko"` 至 `lastKnownProfile`，随后以 `AGENT_HUD_LOCALE="auto", LC_ALL="en_US.UTF-8"` 调用 `RenderFallback` → 保持缓存 `"ko"`（不被 `"auto"` 降为 `"en"`）；
     - (d) 冷启动无盘 `RenderFallback`：全新未预热 `RenderService`（无盘默认 `full` preset）、env `AGENT_HUD_LOCALE="auto", LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8", LANGUAGE="ja_JP"` → 零磁盘读取且穿透返回 `"ja"`；
     - (e) 渲染中配置重载：初始磁盘配置 `locale="ja"`，通过 `SetTestAfterCollectHook` 在采集中途将磁盘配置改为 `locale="ko"`，env 含 `AGENT_HUD_LOCALE="auto", LC_ALL="en_US.UTF-8"` → 验证重载分支真实执行且最终渲染帧使用 `"ko"`。
  4. `cmd/agent-hud/main_test.go` 新增 `TestShouldProbeOSLocaleGatesHotPathVersionAndAutoEnv`：验证 `shouldProbeOSLocale` 采用内置 5 语支持集（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`，零磁盘 I/O 保守近似）——`render`/`hook`/`daemon`/`mcp`、精确 1 参 `-v`/`--version`/`version`、以及已存在任意内置非 POSIX 标签（含 `LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8", LANGUAGE="ja_JP"`）时返回 `false`；`AGENT_HUD_LOCALE="auto"` 或仅有 `LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8"` 或仅外部自定义标签（如 `LANG="pt_BR.UTF-8"`）时保守返回 `true`（且在 `translator_test.go` 同步验证 `LANG="pt_BR.UTF-8"` 配自定义 `pt-BR.json` 与 `AGENT_HUD_SYSTEM_LOCALE="zh-CN"` 共存时 `ResolveLocale` 仍优先选中 `"pt-BR"`）；`["--help"]` / `[]` 且 env 为空时返回 `true`。
  5. `cmd/agent-hud/locale_darwin_test.go` 新增 `TestParseAppleLanguagesAndTimeoutFallback`：测试多行 plist 数组 `(\n    "zh-Hans-CN",\n    "en-US"\n)`、带引号/无引号、空串、畸形输出与超时回退 `""`。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/i18n -run "TestResolveLocaleAutoEnvLanguageListTraditionalChineseAndSystemFallback|TestFiveLanguageCLICatalogKeyParityAndNonEmpty" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestAgentHUDLocaleAutoDoesNotOverrideConfiguredLocaleAcrossServices`（分开执行以观察两包均失败）
  预期：`AGENT_HUD_LOCALE=auto` 在 `ResolveLocale` 及 `RenderService`/`InspectService` 均抢占失败，`LANGUAGE`/`zh-Hant-HK`/`cli.*` 断言失败。

- [ ] **步骤 3：最小实现**

  1. `internal/adapter/outbound/i18n/translator.go`：`canonicalizeTag` 新增 `zh-hant*` → `"zh-TW"` 与 `zh-hans*` → `"zh-CN"`；提取纯内存词典判定辅助 `hasAvailableCatalog(tag, allowCustom)`（`EmbedTranslator.ResolveLocale` 仅查构造期内存键表 `embeddedFiles`/`customFiles`，`memoryOnlyTranslatorView.ResolveLocale` 仅查 `embeddedFiles` 与已加载内存快照，零磁盘 I/O）；按统一候选策略遍历 `LC_ALL` → `LC_MESSAGES` → `LANG` → `LANGUAGE`（冒号列表）→ `AGENT_HUD_SYSTEM_LOCALE`，跳过空串、`"auto"`、`C`/`POSIX` 变体及无可用词典的未知标签，最后回退 `"en"`。
  2. `internal/app/inspect_service.go` 与 `internal/app/render_service.go`：共用 `explicitEnvLocale(env)` 跳过 `"auto"`（覆盖有 Translator Inspect、正常 Render、`RenderFallback` 与配置重载路径），并同步更新 `InspectService.resolveLocaleTag` 的无 Translator 回退循环采用同一候选策略（跳过 `"auto"`/`C`/`POSIX`/无词典标签，支持 `LANGUAGE` 与 `AGENT_HUD_SYSTEM_LOCALE`）。
  3. 新建 `cmd/agent-hud/locale_windows.go`（`kernel32.GetUserDefaultLocaleName`，校验返回长度 `n > 1` 解码 `buf[:n-1]`）、`cmd/agent-hud/locale_darwin.go`（可注入 runner + 固定 `/usr/bin/defaults` + 150ms 超时 + `parseAppleLanguages`）、`cmd/agent-hud/locale_other.go`（`//go:build !darwin && !windows` 返回 `""`），在 `main.go` 经 `shouldProbeOSLocale` 门控后按需注入 `env["AGENT_HUD_SYSTEM_LOCALE"]`。
  4. 5 份 `locales/*.json` 补齐全部 `cli.*` 键。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/i18n ./cmd/agent-hud && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestAgentHUDLocaleAutoDoesNotOverrideConfiguredLocaleAcrossServices && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，5 语键 100% 一致，`TestMainRoutesThroughPackageLevelRun` 通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T02): align auto locale across services, add OS detection and 5-language CLI catalogs"`

红转绿记录：

---

### 任务 3：引入 Cobra v1.10.2 命令树、双层热路径直通、兼容/位置/终止式帮助防误写矩阵与补全

**交付与验证**：显式引入 `github.com/spf13/cobra v1.10.2` 与 `github.com/spf13/pflag v1.1.0`，以零 `init()` 显式构造函数搭建分组命令树；`cli.Run` 与 `Runner.Run` 双层直通热路径与精确 1 参版本入口（零 Cobra 构造）；实现 `-p`/`--popup` 预规范化、旧单横杠长参数 token 感知兼容（遇 `--` 停且跳过取值型参数值）、`config`/`path` 严格子命令位置与终止式帮助防误写守卫、`--set`/`--unset` `StringArrayVar`、全量 `cmd.Flags().Changed(...)`、`SetHelpCommand` 全量 5 语言 `--help`、统一框架错误出口（`strconv.ParseBool` 驱动 `wantsJSONEnvelope` 覆盖前置错/解析错/`Args` 错）、以及 `completion` 与 `__complete` 隐藏隔离。对应 spec `ADDED Requirements / 分组帮助、隐藏内部项、参数兼容与 Shell 自动补全` 全部 3 个 Scenario 与 `首次启用按系统语言自动识别全量 5 语言 CLI 文本` CLI 端到端 2 个 Scenario。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 1（`1. 帮助与分组 (--help)`：`help_root`、`help_update`、`help_config`、`help_err`）；对应组件映射表行 1、2、5；还原要点：按 `stdout`/`stderr` 独立判断 TTY 与 `NO_COLOR != ""`/`TERM=dumb`，TTY 下分组标题 `#7aa2f7`、命令/参数名 `#7dcfff`、次要提示 `#7982a9`，非 TTY 零 `\x1b[`；参数错不刷满屏 usage。

**文件**：
- 修改：`go.mod`、`go.sum`（添加实际 import 后执行 `go get github.com/spf13/cobra@v1.10.2 github.com/spf13/pflag@v1.1.0 && go mod tidy`）
- 创建：`internal/adapter/inbound/cli/cobra_root.go`、`internal/adapter/inbound/cli/cobra_help.go`、`internal/adapter/inbound/cli/cobra_commands.go`
- 修改：`internal/adapter/inbound/cli/root.go`（双层热路径直通 + 非热路径调用 `executeCobra` + 精简旧路由）、`internal/adapter/inbound/cli/json_error.go`（`strconv.ParseBool` 驱动的 token 感知 `wantsJSONEnvelope`）、`internal/adapter/inbound/cli/{update,init,uninstall,path,config_lifecycle}_cmd.go` 与 `internal/adapter/inbound/cli/sync.go`（迁移至 `pflag`/`Changed`/`StringArrayVar`，保持既有业务返回与 `--json` 契约零变动）
- 测试：`internal/adapter/inbound/cli/cobra_cli_test.go`（新建）

**接口**：
- 消费：T02 的 `ResolveLocale`、`cli.help.*`/`cli.flag.*`/`cli.err.*`
- 产出：权威接口表中 `cobraRunConfig`、`newRootCmd`、`normalizeRootArgs`、`normalizeCompatFlags`、`wantsJSONEnvelope`

- [ ] **步骤 1：写公共入口行为失败测试（零编译错误直接可跑）**

  在 `internal/adapter/inbound/cli/cobra_cli_test.go` 基于现有公开入口（`cli.Run` / `Runner.Run`）编写以下行为红测（**不引用尚未创建的内部符号**，确保在引入 Cobra 前即可直接编译并产出有效行为红态）：
  1. `TestCobraRootHelpGroupsHiddenAndAllCommandsFiveLocales`：
     - 分别在 `en`/`zh-CN`/`zh-TW`/`ja`/`ko` 5 种语言下递归遍历根命令及全部公开子命令执行 `--help`，断言退出 `0`、输出在 stdout、无原始 `cli.help.`/`cli.flag.` 键、非英文下无 Cobra 默认英文样板（`"Available Commands:"`、`"help for "`）、不出现 `render`/`hook`/`daemon`/`mcp`、`update --help` 不出现 5 个隐藏内部 flag、`config --help` 包含全部 10 个子命令与完整本地/继承参数（含 `-h, --help` 与 `--verbose`）、`version --help` 退 `0`、`version --bogus` 退 `2`；
     - **空参 `nil`/空切片不受 `os.Args` 干扰回归（双入口）**：在进程 `os.Args` 临时设为 `[]string{"agent-hud", "uninstall", "--apply"}` 时，分别通过 `cli.Run` 与 `Runner.Run` 传入 `nil` 与 `[]string{}`，断言均输出根帮助至 stdout、stderr 为空、退出 `0` 且零业务调用（注：Cobra `MousetrapHelpText == ""` 白盒断言置于步骤 3 依赖安装后，确保步骤 1 在未引入 Cobra 前零编译错误直跑行为红态，R18-M05）。
  2. `TestCobraShortcutsCompatGuardsAndJSONBool`：
     - 验证 `-p --json`、`-p --plain`、`-p --sessions --json`、`--verbose -p --json`、`-p --help` 正确转发 `inspect`，`--popup=false --json` 经统一框架错误出口返单行 JSON（stderr 空，exit `2`）；
     - 验证旧单横杠兼容（`doctor -host all -json`、`config -project`）以及真正独立的 flag 形状取值不被改写（`inspect --session -json --plain` 捕获 `SessionID == "-json"`、`inspect --session -test.v --plain` 捕获 `SessionID == "-test.v"`、`sync --cwd -project --offline` 捕获 `CWD == "-project"`、`config apply --set a=x,y` 不按逗号拆分）；
     - 验证**穷举根前缀错位叶子参数**（通过 `cli.Run` 与 `Runner.Run` 双入口测试）、`config`/`path` 前置 flag、父级帮助绕过、**独立与分组短参数帮助取消**及 **flag 位 `-test.*`** 全部防误写反例：`--apply=true uninstall`、`--fix=true doctor`、`--project=true config reset`、`--json=true path uninstall`、`-apply=true uninstall`、`-- uninstall`、`--help uninstall --apply`、`config --project reset`、`config --cwd /tmp/project reset`、`config --json=true reset`、`config --json=true undo`、`path --json=true uninstall`、`config --help --verbose reset --help=false`、`config --help --verbose undo --help=false`、`path --help --verbose uninstall --help=false`、`config reset --help --help=false`、`config undo -h --help=false`、`path uninstall --help --help=false`、`config reset --help -hh=false`、`config undo -hh=0`、`path uninstall -hh=f`、`config reset -test.v`、`config undo -test.run=Example`、`path uninstall -test.v --json`、`uninstall --apply -test.v` 均退出 `2`、业务方法调用次数为 `0` 且配置/备份/PATH 原封不动（带 `--json`/`--json=true` 的形式输出单行 JSON 错误信封且 stderr 为空）；
     - 验证 `cmd.Flags().Changed` 显式性：针对已有非空 `config.jsonc` 对照运行 `config apply --set theme.name=nord --expected-sha256= --json`（断言 `config_conflict` 退 `1` 且配置文件与 `.undo.jsonc` 备份内容零变更）与 `config apply --set theme.name=nord --json`（退 `0` 且成功写入）；以及 `sync --cwd=""` 与 `sync --cwd "/tmp/repo "`（捕获 `CWD == ""` 与尾随空格原样保留）；
     - 验证 `wantsJSONEnvelope` 完整 `strconv.ParseBool` 语义：`doctor --json=T extra`、`config apply --json=True extra` 返单行 JSON 错误信封（stderr 空，exit `2`），`doctor --json=False extra` 与 `doctor -- --json` 走人类 stderr 错误，安全容忍 `nil` writer；裸 `path` 与 `path --json` 均退 `2`。
  3. `TestCobraCompletionScriptsAndHiddenIsolation`：
     - `completion bash`/`zsh`/`fish`/`powershell` 均退 `0` 输出有效脚本；
     - `__complete ""` 与 `__complete update --` 均不含 `render`/`hook`/`daemon`/`mcp` 与 `--post-apply`/`--expected-sha256`/`--background`。
  4. `TestCobraLocaleAutoDetectAutoOverrideAndInspectNoWorkspaceIsolation`：
     - 无配置文件下 `LANG=zh_CN.UTF-8`、`LANGUAGE=:C.UTF-8:ja_JP.UTF-8:en`、`AGENT_HUD_SYSTEM_LOCALE=zh-Hant-HK`、`AGENT_HUD_LOCALE=auto` + `LANG=ja_JP.UTF-8`、`AGENT_HUD_LOCALE=auto` + 全局 `locale=ko` + `LANG=ja_JP.UTF-8`、`AGENT_HUD_LOCALE=auto` + `AGENT_HUD_SYSTEM_LOCALE=zh-CN` 均展示预期语言；`AGENT_HUD_LOCALE=ko` 覆盖全局 `zh-CN`；空 `env` 回退英文；带 `PWD` 指向 `ja` 工作区的 `inspect --plain`（`NoWorkspace`）不触发非空 `cwd` 配置读取。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestCobra"`
  预期：零编译错误；当前手写 CLI 对 `--help` 返回 `exit 2 ("unknown command: --help")`，对 `completion`、`__complete`、位置/帮助防误写等行为断言失败。

- [ ] **步骤 3：最小实现并补齐构造计数与全量 Flag 完整性白盒测试**

  1. 编写 `cobra_root.go`、`cobra_help.go`、`cobra_commands.go`（直接导入 `github.com/spf13/cobra` 与 `github.com/spf13/pflag`，零 `func init()`，并在 `cobra_root.go` 提供基于 `context.Context` 的并发安全包内观测器 `withRootCmdBuildObserver(ctx, fn)` 供 `newRootCmd(r, cfg)` 通知，同时覆盖 `cli.Run` 与 `Runner.Run` 双入口），随后运行 `go get github.com/spf13/cobra@v1.10.2 github.com/spf13/pflag@v1.1.0 && go mod tidy && go list -m github.com/spf13/cobra github.com/spf13/pflag` 确认精确版本。
  2. 在 `root.go` 中确保 `cli.Run` 与 `Runner.Run` 双层对 `render`/`hook`/`daemon`/`mcp`/精确 1 参 `-v`/`--version`/`version` 直接分派（保持 `TestRunDispatchesHotPathToFastRunner` AST 字面量 `case` 与 `newFastRenderRunner` 调用）。
  3. 实现 `resolveCLILocale(env, r.deps.ConfigStore, r.deps.Translator)` 仅调用 `LoadEffective("", "")`（跳过 `AGENT_HUD_LOCALE="auto"`，零工作区 CWD 读取）。
  4. 实现 `normalizeRootArgs`（含穷举根级前置参数语法守卫、空参 `len(args)==0` 恒传非 `nil` `[]string{}` 阻断 Cobra 回落 `os.Args[1:]`、`-p`/`--popup` 规范化、flag 位 `-test.*` 拦截、独立及分组短参数假值帮助取消预检守卫及 `config`/`path` 位置与父级终止式帮助守卫）、`executeCobra` 内 `sync.Once` 置 `cobra.MousetrapHelpText = ""`（禁用 Windows Explorer 英文阻塞页，零 `func init()` 零热路径开销）、`strictHelpValue`（实现 `pflag.Value`：`Type()=="bool"`、`String()` 初始 `"false"`、`IsBoolFlag()==true`、`NoOptDefVal="true"`、`Set()` 拒收畸形串与 `b == false` 且不改动原值）、`normalizeCompatFlags`（遇 `--` 停且跳过取值型参数值）、`wantsJSONEnvelope`（`strconv.ParseBool`）、统一框架错误出口、`SetHelpCommand`、全量 5 语言本地化 Usage/Help 模板与 `-h` 说明、`completion` 子命令，以及全部子命令的 `pflag`/`Changed`/`StringArrayVar` 迁移（业务 handler 自管输出与 `*exitCode` 并返回 `nil`）。
  5. 在 `cobra_cli_test.go` 增补四项白盒测试（紧随步骤 3.1 引入 `cobra`/`pflag` 之后，保步骤 1 零依赖红测干净编译，R18-M05）：
     - `TestCobraMousetrapDisabledOnExecute`（R17-m02 / R18-M05）：通过 `cli.Run` 执行任意 Cobra 路由命令（如 `[]string{}` / `help`），断言 `cobra.MousetrapHelpText == ""`（确认 `executeCobra` 已禁用 Windows Explorer 英文阻塞页、5 秒休眠与 `os.Exit(1)`）；
     - `TestCobraHotPathAndVersionZeroConstructCounter`：使用 `ctx := withRootCmdBuildObserver(context.Background(), func() { count.Add(1) })`，分别通过包级 `cli.Run(ctx, ...)` 与实例 `runner.Run(ctx, ...)` **双入口**验证：先执行正对照 `doctor --help` 断言两入口均计为 `1`（证明观测器真实穿透两入口），再执行 `render -host pi`、`hook`、`daemon`、`mcp`、`-v`、`--version`、`version` 断言两入口 `newRootCmd` 调用次数均为 `0`；
     - `TestCobraStrictHelpValueDirectParserBypassingPreflight`：绕过预检直接调用 `cmd.ParseFlags` 与 `cmd.Flags().GetBool("help")` 验证 `strictHelpValue` 的 `Type()=="bool"`、`String()` 初始 `"false"`、`-h`/`--help=true` 返回 `true`、`--help -hh=false` / `-h=0` / `--help=bogus` 返回解析错误且不取消已置 `true` 状态；
     - `TestCobraHelpFlagCompletenessAllCommandsFiveLocales`：递归遍历 `newRootCmd` 全部非隐藏命令与 5 种语言，核对每个命令的 `cmd.LocalFlags()` 与 `cmd.InheritedFlags()` 中每一条非隐藏 flag（含 `-h`/`--help` 与继承的 `--verbose`），断言其 `flag.Usage` 非空、已本地化且完整出现在实际渲染的 `--help` 输出中（杜绝任何公开参数漏渲染或漏翻）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli ./cmd/agent-hud && CGO_ENABLED=0 go test -count=1 ./internal/adapter/inbound/cli ./cmd/agent-hud && GOOS=windows CGO_ENABLED=0 go test -c -o /dev/null ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：新增 `TestCobra*`、31 份既有 CLI 测试、AST 架构守卫与热路径守卫全绿。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照定稿 `final-cli-v1.html` 页签 1 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check --help`、`LANG=en_US.UTF-8 /tmp/agent-hud-check --help`、`LANG=ja_JP.UTF-8 /tmp/agent-hud-check --help`
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check update --help`、`/tmp/agent-hud-check config --help`
  - `NO_COLOR=1 /tmp/agent-hud-check --help`、`/tmp/agent-hud-check update --bogus`、`/tmp/agent-hud-check update --bogus --json`
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T03): adopt zero-init Cobra command tree with dual-layer hot-path bypass and 5-locale help"`

红转绿记录：

---

### 任务 4：构建双流统一 CLI Presenter、服务层真值保真与 `update` 人类可读输出

**交付与验证**：在生产端保真所有关键诊断信号——(1) 将 `daemon.Probe` 分类改造（确认缺失返 `(res, nil)`，失败填 `Warning` 返 `err`）与 `Server.Run`/`(*Controller).Shutdown`/`ShutdownIfOutdated`/`waitForDaemonExit`/`UninstallCleaner.purgeCache` 全部五处共用权威父目录解析、句柄直绑 UID 校验、Unix `openat(O_NOFOLLOW|O_NONBLOCK)` 真无跟随非阻塞读写 `.flock` 原语（带 `EEXIST` 重试与显式共享/排他锁模式）与钉牢父目录 `PinnedDir` 持久 OS 内核套接字锁 `sock+".flock"` 及统一 `paths.RemoveStaleSocketWithLease`（Phase-B 与 PATH 修复共用平台分治 `FileIdentity`——Unix 全宽 `(dev, ino)`、Windows 句柄直采急切固化——及 Unix `O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC` 非阻塞 `PinnedDir`：Phase-B 先钉牢 `cacheDir` 再相对获 `L2 EX` 并保活 `(cacheDir, dirID, lockFile, lockID)`，Pass 1 经 `openVerifiedChildDir` 验证并跨 Pass 1→Pass 2 继承保活全部受管子目录句柄/身份，Pass 2 首部及每阶段破坏性边界经 `verifyCacheL2Authority()` 复核目录与 `lifecycle-cache.flock` 身份及全部子目录与缺失标记再执行删除；`Server.Run` 绑定后执行 16 字节随机 nonce 自连核验并清零监听期限、阻断末次 `Probe` 掩盖归属错且精确界定非协作 ABA/微窗口边界；`ENOENT` 须经身份复核不绕过并区分 `AlreadyGone`/`Removed`；`ECONNREFUSED` + Darwin `/usr/sbin/netstat -f unix -n` / Linux `/proc/net/unix` 正命中与畸形/截断表确定性 fail-closed（覆盖同路径/改名父目录/同目录可解析绝对路径改名叶含 `rawParentOfAddr`+`os.Stat` 解析 `symlink/..` 及试连后内核表重拍），语法有效阴性枚举作纵深佐证不宣称线性化缺席证明，精确界定独立迁入监听者重占/跨 UID/异名相对路径异 cwd/祖先符号链接消失改向叠加异叶名改名/瞬时并发绑定/非原子分页遗漏/同网络命名空间残余混合版本边界；`waitForDaemonExit` 类型化透传 `socket_replaced`；POSIX 永不 unlink、`SweepOrphans` 天然跳过、`purgeCache` 视为 `actionPreserve`；同步清理路径含全量 Phase-B `L1a EX -> L1b EX(可选) -> L2 EX -> L3 EX(可选) -> sock+".flock"` 中 `sock+".flock"` 为叶锁，守护进程运行期仅重入兼容非阻塞 `L2 SH` 与有界持久化锁，全图无永久死锁；跨缓存目录并发启动经有界重试 + 只读 `Probe` 快速收敛）一并落地于 T04，全部 5 类 `Action="skipped"` 返回精确 `Reason`；(2) `repairManagedSymlink`（`paths/path_common.go:1946-2090`）保留 Windows `not_applicable` 早退与尾随空格兼容，在 POSIX 按权威 `cleanDD` 对齐 `LifecycleDataLockPath` + 锁前非阻塞 `openPinnedDir`/`openVerifiedChildDir` 阻断根内相对符号链接与 FIFO + 初始句柄保活的五步有序 + 全程非阻塞 `PinnedDir`/`FileIdentity`（含 `ensurePOSIXSymlink` 与 `rollbackSymlinkChecked`）钉牢双目录与四锁身份连续性（`L1a/L1b` 显式走 `LOCK_SH|LOCK_NB` 兼容运行期守护进程；`SweepOrphans` 永久跳过 `path-home.lock`/`path-user.lock`，第四锁在独立与重叠/嵌套布局下均保活 `(sharedLockDirPinned, sharedLockDirID, sharedLockFile, sharedLockID)` 并于获锁后/变更前/落盘前经 `verifyAllRepairLocksIntact()` 复核，重叠/嵌套于 `cleanDD`/`binDir` 时经 `openVerifiedChildDir` 走钉牢无 `MkdirAll` 无 FIFO 阻塞路径；经 `readLiveBinaryPublishGenIDInPinnedDir`/`writeManagedPathMetadataInPinnedDir` 落盘）兼顾 `doctor --fix`（`expected==nil`）与 `update`（`expected!=nil` 并发升级 `superseded` 短路）；(3) `UpdateService` 在 `runPostApply` Step 5 显式处理 `dRes.Reason == "uninstall_in_progress"`（若 `dErr == nil` 先补全 `dErr = port.ErrUninstallInProgress` 防 panic 后触发 `failUninstall`）、保真 `dRes.Action == "failed"`、Step 2 失败保留 `"<reason>: <detail>"` 前缀并在 `up_to_date` 时填 `"up_to_date"`，并在 `Update` 通过 `UpdateReport.PostCommitWarnings`（`json:"-"`，`RedactUpdateReport` 脱敏）透传 `stage_cleanup`/`state_save` 提交后告警；(4) `EnsureManagedSkillForUpdate` 保持 ADR-0013 锁与二进制身份校验顺序后在 `os.Lstat(sp)` 缺失早退前先只读分类独立 Skill，使独立第三方 Agy `SKILL.md` 返回 `foreign_preserved`（零宿主配置/wire-state/第三方 Skill 写盘）。创建接收独立 `stdout`/`stderr` 的统一 `cliPresenter`；将 `agent-hud update` 非 `--json` 输出迁移至 `RenderUpdate`，按动作 ID 与精确良性值白名单安全折叠、覆盖全部生产 `skipped` 原因与 `PostCommitWarnings`、消除 `skipped (skipped)` 复读并严格透传服务层退出码。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器` 的 `update` Scenario。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 2（`2. update 全状态`：`upd_ok`、`upd_verbose`、`upd_variants`、`upd_fail`）；对应组件映射表行 3 与正向安全折叠白名单 `update` 条目。

**文件**：
- 修改：`internal/adapter/inbound/daemon/server.go`（`Server.Run` POSIX 先 `ResolveSocketParent` + 一次 `ensurePrivateSocketDir`，再以有界重试 + 只读 `Probe` 收敛获取持久钉牢父目录 `SocketEndpointLease`，启动 stale 清理走 `paths.RemoveStaleSocketWithLease`，`listenLocalLocked` 禁止 `MkdirAll` 并在 `net.Listen` 后任何可失败步骤前立置 `SetUnlinkOnClose(false)`，随后经 16 字节随机 nonce 自连自接核验（100ms 总期限 + 辅助协程 `doneCh` 回收 + 成功后立即 `uln.SetDeadline(time.Time{})` 清零监听期限）再记录 `ownedSockID` 并 `Chmod(0o600)`；`ErrSocketOwnershipReplaced` 阻断末次 `Probe` 收敛并直接返回含清理诊断的包装错误，最终 `cleanupSock()` 复核父目录含 UID 与锁/套接字身份并记录 `CleanupSockErr` 置回执 `OK=false`，退出 LIFO 释锁不 unlink；`Probe` 区分确认缺失返回 `(res, nil)` 与真实故障填充 `Warning` 并返回 `err`）
- 修改：`internal/adapter/inbound/daemon/shutdown.go`、`internal/adapter/inbound/daemon/transport_unix.go`（统一受保护清理 `removeStaleSocketSafe` 强制捕获并传入 `expectedParentID`/`expectedSockID` 委托 `paths.RemoveStaleSocketWithLease` 覆盖 `(*Controller).Shutdown`、`ShutdownIfOutdated` 与 `waitForDaemonExit`；`waitForDaemonExit` 返回类型化 `daemonExitWaitResult{Exited, Reason, Err}` 将 `socket_replaced` 透传至 IPC 与 verified-PID 双调用链；不锁 `daemon-start.lock`，缺端点禁止额外端点级创建且保留无条件卸载 `Action="not_running"`，退出循环核验双活跃态；`ShutdownIfOutdated` 结构化 `Reason` 与实例/显式注入 seam `shutdownIfOutdatedWithHooks`）
- 修改：`internal/adapter/outbound/storage/paths/{path_common,binary,flock_unix,flock_windows,publish_tx,sweeper,uninstall_cleaner}.go`、创建 `internal/adapter/outbound/storage/paths/{file_identity_unix,file_identity_windows,pinned_dir_unix,pinned_dir_windows,export_test}.go`（`ResolveSocketParent`、平台分治 `FileIdentity` 与 `LstatFileIdentity`（Unix 全宽 `(dev, ino)` 兼容 `unix.Stat_t`/`*syscall.Stat_t`，Windows 经 `CreateFile(FILE_FLAG_BACKUP_SEMANTICS|FILE_FLAG_OPEN_REPARSE_POINT)` + `f.Stat()` 急切固化并委托 `os.SameFile`）、Unix 非阻塞原子无跟随目录原语 `PinnedDir` `O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC` 及 Windows `*os.Root` 包装与 `openPinnedDir`/`openVerifiedChildDir`、`IsSocketEndpointFlockHeld` 含目录相对 `unix.Openat(..., O_RDONLY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC)` + `fstat.IsRegular`、`TryAcquireSocketEndpointFlockExistingDir`、`AcquireSocketEndpointFlockInPinnedDir` 含强制非零 `expectedParentID` + 句柄直绑 UID 校验、Unix 真内核 `openat(O_NOFOLLOW|O_NONBLOCK)` 带 `EEXIST` 重试与显式共享/排他锁模式 `openRegularFlockInDirNoFollow(..., exclusive)` 与锁前授权父目录校验、`RemoveStaleSocketWithLease` 含强制先验 `FileIdentity` + `ENOENT` 强制父/锁/双观测复核（区分 `AlreadyGone`/`Removed`）+ `ECONNREFUSED` 探测 + Darwin `/usr/sbin/netstat -f unix -n` / Linux `/proc/net/unix` 同路径/改名父目录/同目录绝对路径改名叶（含 `rawParentOfAddr`+`os.Stat` 解析 `symlink/..` 及 `..` 绝对路径兜底）含原地址空置/非活跃/直接重绑定与试连后内核表重拍核验；`UninstallCleaner.AcquirePurgeDomainLocks` 经 `tryAcquireFlockInPinnedDir` 先经 `openPinnedDir` 非阻塞钉牢 `cacheDir` 再相对获 `L2 EX` 并保活 `(cacheDir, dirID, lockFile, lockID)`（部分失败关闭已钉牢目录并逆序释锁），`purgeCache` Pass 1 入口、Pass 2 首部及每阶段破坏性边界经 `verifyCacheL2Authority()` 复核目录与 `lifecycle-cache.flock` 身份，Pass 1 经 `openVerifiedChildDir` 验证并跨 Pass 1→Pass 2 继承保活全部受管子目录句柄/身份，Pass 2 首部先执行只读全量 `verifyAllPass1ChildrenUnchanged` 拦截漂移（零误删顶层或前置子目录），随后全链复用 Pass 1 保活句柄执行 `cleanWhitelistedDirInPinnedDir`/`buckets` 与二级 `buckets/<b>`/`removeDeadLockInPinnedDir`/`cleanStubDirLeavesInPinnedDir`（含 stub 子目录经 `openVerifiedChildDir` 非阻塞验证打开）/`removeDirIfEmptyInPinnedDir` 相对变更（`daemon.sock.flock` 视为 `actionPreserve`、`daemon.sock` 经 `actionRemoveManagedSocket` 委托 `RemoveStaleSocketWithLease`，仅 `Removed==true` 记入 `RemovedPaths`，并将 `"socket_replaced: ..."`/`"cache_dir_replaced: ..."`/`"cache_lock_replaced: ..."`/`"child_dir_replaced: ..."` 写入 `PurgeStepResult.Message`，未持有效 `cacheDir` 时 fail-closed）；`SweepOrphans` 永久跳过 `path-home.lock`/`path-user.lock`；`repairManagedSymlink` 保留 Windows `not_applicable` 早退与尾随空格兼容，POSIX 经权威 `cleanDD` 对齐 `LifecycleDataLockPath` + 锁前非阻塞 `openPinnedDir`/`openVerifiedChildDir` 阻断根内相对符号链接与 FIFO + 初始句柄保活的五步有序 + 全程非阻塞 `PinnedDir`/`FileIdentity`（含 `ensurePOSIXSymlink` 与 `rollbackSymlinkChecked`）钉牢双目录与四锁身份连续性（`L1a/L1b` 显式走 `exclusive=false` 即 `LOCK_SH|LOCK_NB`；第四锁在独立与重叠/嵌套布局下均保活 `(sharedLockDirPinned, sharedLockDirID, sharedLockFile, sharedLockID)` 并于获锁后/变更前/落盘前经 `verifyAllRepairLocksIntact()` 复核，重叠/嵌套于 `cleanDD`/`binDir` 时经 `openVerifiedChildDir` 走钉牢无 `MkdirAll` 无 FIFO 阻塞路径）经 `TryAcquireSharedLockInPinnedDir`/`AcquirePublishLockInPinnedDir`/`verifyStableBinaryIdentityInPinnedDir`/`readLiveBinaryPublishGenIDInPinnedDir`/`readManagedPathMetadataInPinnedDir`/`writeManagedPathMetadataInPinnedDir` 零 `MkdirAll` 完成校验与落盘；`export_test.go` 导出测试钩子 setter 供 `package paths_test` 零循环依赖调用；Unix/Darwin 底层 `syscall`/`unix` 夹具放入带 `//go:build unix` 约束的测试文件，Windows 命名管道回归放入平台无关 `path_metadata_repair_test.go`（及可选 `socket_flock_windows_test.go` `//go:build windows`）确保 Windows 原生与交叉编译均覆盖）
- 修改：`internal/port/inbound.go`（`UpdateReport.PostCommitWarnings []string` `json:"-"`）、`internal/app/lifecycle_redact.go`（`RedactUpdateReport` 脱敏 `PostCommitWarnings`）、`internal/app/update_service.go`（`runPostApply` Step 5 补全 `dErr` 防 panic + 保真 daemon 失败；Step 2 保留结构化 PATH 失败前缀 + `up_to_date`；`Update` 填充 `PostCommitWarnings`）
- 修改：`internal/adapter/outbound/storage/settings/skills_settings.go`（`EnsureManagedSkillForUpdate` 在 ADR-0013 锁与二进制校验后、`os.Lstat(sp)` 缺失早退前先只读分类独立 Skill，保护 `foreign_preserved`/`error` 且零宿主/Skill 写盘）
- 创建：`internal/adapter/inbound/cli/presenter.go`、`internal/adapter/inbound/cli/presenter_update.go`
- 修改：`internal/adapter/inbound/cli/update_cmd.go`（接入 `cliPresenter.RenderUpdate`，直接透传服务层退出码，保留全部 `--json` 契约）
- 测试：`internal/adapter/inbound/daemon/server_test.go`、`internal/adapter/inbound/daemon/shutdown_test.go`（外部 `package daemon_test` 真实 socket 测试）、`internal/adapter/inbound/daemon/shutdown_internal_test.go` 与 `internal/adapter/inbound/daemon/shutdown_unix_test.go`（`//go:build unix`，新建内部 `package daemon` 确定性拨号、`waitForDaemonExit` 与 Unix 并发交错测试）、`internal/adapter/outbound/storage/paths/path_metadata_repair_test.go` 与 `internal/adapter/outbound/storage/paths/socket_flock_unix_test.go`（`//go:build unix`、`package paths_test`，含 Darwin/Linux 底层 socket/FIFO 夹具，保 Windows 编译干净）、`internal/app/update_service_test.go`、`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/adapter/inbound/cli/presenter_update_test.go`（新建）

**接口**：
- 消费：T02 的 `cli.out.update.*`，T03 的 `cobraRunConfig`（`Verbose`、`GOOS`、`Stdout`/`Stderr`）
- 产出：权威接口表中 `daemon.Probe`/`ShutdownIfOutdated`/`waitForDaemonExit`、`repairManagedSymlink`、`UpdateReport.PostCommitWarnings`、`UpdateService`、`EnsureManagedSkillForUpdate`、`newCLIPresenter`、`RenderUpdate` 及公共排版方法

- [ ] **步骤 1：写失败测试**

  1. `internal/adapter/inbound/daemon/server_test.go` 新增 `TestProbeDistinguishesMissingEndpointFromTransportAndProtocolFailures`：确认缺失端点返回 `Running=false, StaleSocket=false, Warning="", err=nil`；权限拒绝（非 root `chmod 0000`）、预取消 `ctx`、非法 pong 响应与空 socket 路径均返回非 `nil` 错误且 `Warning != ""`。
  2. `internal/adapter/inbound/daemon/shutdown_test.go`（`package daemon_test`）与 `internal/adapter/inbound/daemon/shutdown_internal_test.go`（`package daemon`）分别新增：
     - `TestShutdownIfOutdatedRealSocketsAndLiveLocks`（`shutdown_test.go`）：真实确认缺失端点（无活跃 `daemon-live.lock` 与 `sock+".flock"`）→ `ShutdownIfOutdated` 返 `Action="skipped", Reason="not_running"`、`(*Controller).Shutdown` 保 `Action="not_running"`，并在**全部三种目录布局夹具**下明确断言端点级零额外创建：(i) 独立缺失套接字父目录 + 已有 `cacheDir`（绝不创建缺失套接字目录及 `daemon.sock`/`daemon.sock.flock`/`daemon-live.lock`）、(ii) 缺失 `cacheDir` + 独立缺失套接字父目录（绝不创建缺失套接字目录及上述 3 文件）、(iii) 缺失 `cacheDir` 与默认套接字父目录重合（允许既定 `cacheDir` 与 `lifecycle-cache.flock`/`daemon-upgrade.lock`，绝不创建 `daemon.sock`/`daemon.sock.flock`/`daemon-live.lock`）；同版本 → `Reason="up_to_date"`；更新版本 → `Reason="newer_daemon_running"`；不可比较版本 → `Reason="incomparable_version"`；空 socket → `Reason="empty_socket_path"`；真实缺失端点 + 活跃 `daemon-live.lock` / `sock+".flock"` → `Action="failed", Reason="daemon_live_lock_active"`；真实残留 stale socket + 活跃 `daemon-live.lock` / `sock+".flock"` → `Action="failed", Reason="daemon_live_lock_active"`（不删 socket）；非 root 真实 `chmod 0000` Unix 夹具 → `Action="failed", Reason="dial_failed"`；**跨缓存目录并发启动收敛回归**：同一 `sockPath` 配 `cache-a` 与 `cache-b` 同时启动两个 `daemon.Server` → 精确仅一个常驻服务、另一启动者在有界时间内以 `nil` 干净退出且 `Probe` 持续可达；**歧义覆盖与父目录替换/所有权回归**：`AGENT_HUD_SOCKET` 含 `symlink/../daemon.sock`、符号链接父目录、非本 UID 父目录均 fail-closed；
     - `TestShutdownIfOutdatedDialInjectionWaitExitAndConcurrentStartupRace`（`shutdown_internal_test.go` + `shutdown_unix_test.go` `//go:build unix`）：(a) 确定性注入 `context.DeadlineExceeded`、`net.Error(Timeout=true)`、`context.Canceled`、`syscall.EACCES`（即便端点不存在）均返 `Action="failed", Reason="dial_failed"`；(b) IPC 确认关闭后模拟无响应守护进程且持有活跃 `daemon-live.lock` / `sock+".flock"` → `waitForDaemonExit` 返 `Exited=false`、`ShutdownIfOutdated` 返 `Action="failed"` 且不删 socket；当 `waitForDaemonExit` 清理期间检测到替换时返 `Reason="socket_replaced"` 并验证 IPC 与 verified-PID 两条调用链均原样透传 `DaemonShutdownResult.Reason == "socket_replaced"`；(c) **跨缓存目录现代/旧版并发替换（含 Darwin 满队列、已 `bind` 未 `listen`、改名父目录/同目录改名叶及原地址重占）、`ENOENT` 复核、最终临界区持锁验证、独立双态同父目录叶替换、监听期限清零后长时可达、三阶段父目录替换、双无锁首次建锁 `EEXIST` 收敛、崩溃回收竞争与并发 `SweepOrphans` 测试**：① 同一 Unix `sockPath` 配 `cache-a` 与 `cache-b`，利用实例注入无死锁有界屏障钩子 `onBeforeStaleRemove`（获 `sock+".flock"` 前发 `enteredCh` 并带 5s 超时等 `releaseCh`）分别对 `ShutdownIfOutdated` 与无条件卸载 `(*Controller).Shutdown` 注入并发启动新守护进程 → 断言持久 `sock+".flock"` 串行化无死锁、新守护进程套接字完好保留且 `Probe` 可达；② **旧版无锁存活监听者矩阵（R11-M01 / R12-M01 / R13-M01 / R14-M01）**：分别对 `ShutdownIfOutdated`、`(*Controller).Shutdown` 与 `waitForDaemonExit` 构造：(i) 在捕获替代套接字身份前绑定真实不持 `.flock` 的 `net.Listen("unix", sockPath)` → fail-closed 保留监听者；(ii) **Darwin 满队列回归**（`runtime.GOOS == "darwin"`）：创建 `backlog=1` 监听套接字并填满 pending 队列直至额外拨号实测返回 `ECONNREFUSED`，验证清理经 `/usr/sbin/netstat -f unix -n` 内核表核验识别活跃监听者并 fail-closed 保留套接字，排空队列后监听者恢复可达；(iii) **已 `bind` 未 `listen` 套接字（Darwin & Linux）**：仅 `unix.Bind` 尚未 `Listen` → 拨号得 `ECONNREFUSED` 但内核表命中活跃绑定项，fail-closed 保留套接字；(iv) **改名父目录（`/old/daemon.sock` → `/new/daemon.sock`，含同叶名相对路径）与同父目录绝对路径改名叶（含普通 `/dir/old.sock` → `/dir/new.sock` 以及 `symlink/..` 实绑夹具 `/x/link -> /a/sub`、`unix.Bind("/x/link/../old.sock")` 后改名 `/a/old.sock` → `/a/daemon.sock`，R17-M01），同时覆盖原地址空置、原地址被死套接字重占、原地址被直接新绑定活跃监听者重占（含符号链接别名重绑定致快照 #1 活跃条数 `> 1`）、快照 #1 后经 `AfterKernelSnapshot1`（紧接快照 #1 完成、先于原地址 `os.Lstat`）绑定存活替代监听者 C 并经 `OnRuleProbeDiag` 断言全部 6 项诊断（`HookRan==true`、`Snap1Count==1`、`ProbeDialOK==true`、`AddrIdentityUnchanged==true`、`Snap2Count==2`、`RejectReason=="snapshot2_rebound_count"`，R17-M02）及并行无关健康同 UID 守护进程（带活跃已连接客户端）不误报七态**：验证内核表规则（Darwin `Type=="stream" && Inode!="0"` / Linux `Type=="0001" && St=="01"` + `rawParentOfAddr`/`os.Stat` 解析 `symlink/..` + 解析后同 inode 计数 + 试连后二次重拍）均对六类覆盖情形 fail-closed 保留存活监听者，而无关健康带客户端实例不被误拦；③ **`ENOENT` 替换拦截与正向 `AlreadyGone` 回归（R14-M04 / R15-m02 / R16-m01）及最终临界区持锁验证（`onAfterVerifiedBeforeUnlink`）**：(i) 负向替换：经 `BeforeFinalDial` 屏障在探测前身份校验通过后、最终 `net.DialTimeout` 前将 `R1` 移走并置空目录 `R2` 使拨号返回 `ENOENT` → 断言不早退成功，返 `Reason == "socket_replaced"` 且 `R1/daemon.sock` 完好保留；(ii) 正向 `AlreadyGone`：经 `BeforeFinalDial` 保持授权父目录 `R1` 与 `R1/daemon.sock.flock` 完好不变，仅移除 `R1/daemon.sock` 使拨号得 `ENOENT` → 断言 `RemoveStaleSocketWithLease` 复核父/锁及双观测缺失后返 `AlreadyGone == true, Removed == false, err == nil`：`(*Controller).Shutdown` 返 `Action == "not_running"`、`ShutdownIfOutdated` 返 `Action == "skipped" && Reason == "not_running"`，且 `waitForDaemonExit` 在确认 `daemon-start.lock`/`daemon-live.lock`/`IsSocketEndpointFlockHeld` 均非活跃后精确返回 **`daemonExitWaitResult{Exited: true, Reason: "", Err: nil}`**（三者均绝不伪报 `removed_stale_socket`）；(iii) 在最终 `ECONNREFUSED` + 内核表核验及探测后身份复核通过、`ParentDir().RemoveFile(baseName)` 前暂停时，测试协程传入具体授权 `parentID`（经 `LstatFileIdentity(rawParent)` 捕获，绝不传零值/`nil`）发起**非阻塞零等待** `TryAcquireSocketEndpointFlockExistingDir(sock, parentID, 0)` 断言立刻争用失败，放行清理完成删除后再次传入 `parentID` 非阻塞获取断言在**同一持久 `.flock` inode**（`FlockID().SameAs`）上成功并显式释放；④ **独立双态同父目录叶替换（R13-M04 / R14-m02 / R14-m03）与三阶段父目录替换回归（R11-M02 / R12-m03 / R13-m03）**：(i) **同父目录启动失败叶替换（`Server.onAfterListenBeforeOwnershipVerify`）**：`net.Listen` 成功后保持原父目录 `R1` 与 `.flock` 不变，仅将叶节点 `S1` 替换为**协议可响应的替代监听者 `S2`** → 自连 16 字节 nonce 核验失败，`Server.Run` 绝不经末次 `Probe` 静默收敛为 `nil` 而返回包装启动错误、`S2` 权限与 inode 未变且持续可达、原 `R1` `.flock` 租约已释放（`os.SameFile` 核验）；(ii) **同父目录正常关闭叶替换 + 100ms 期限清零回归（R14-m02 / R14-m03）**：成功启动 `S1`，等待超过 100ms 核验期限（如 150ms）后执行 `Probe` 确认监听期限已清零并仍正常响应，随后保持 `R1` 与 `.flock` 不变仅将叶节点 `S1` 替换为 `S2` 并触发优雅关闭 → 断言 `S2` 完好保留且可达、关闭回执记录非空 `CleanupSockErr` 与 `OK == false`、原 `R1` `.flock` 租约已释放；(iii) `Server.onBeforeStartupStaleProbe`：获 `lease` 于 `R1` 后、启动 stale 探测前将父目录替换为 `R2` → fail-closed，**断言 `R1` 与 `R2` 均完整保留各自条目不受误删**；(iv) **绑定后启动失败清理（`onAfterListenBeforeChmod` + 注入 `chmodErr`）**：`net.Listen` 成功后将 `R1` 移至 `r1MovedPath` 并置 `R2`、注入 `Chmod` 失败 → 断言 `SetUnlinkOnClose(false)` 已先置、保留 `R2` 替换套接字、返回含清理诊断的包装错误，并在 **`r1MovedPath`** 零等待重新获取原 `R1` `.flock` 验证 `os.SameFile(origR1Flock, reacquired)` 后显式释放；(v) **启动后正常关闭父目录替换清理**：成功启动 `Server` 并 `Probe` 可达后将 `R1` 移至 `r1MovedPath` 并置 `R2` 再触发优雅关闭 → 断言 `SetUnlinkOnClose(false)` 与 `cleanupSock()` 均不删 `R2` 套接字、关闭回执记录非空 `CleanupSockErr`，并在 **`r1MovedPath`** 零等待重新获取原 `R1` `.flock` 验证 `os.SameFile` 后显式释放；⑤ **双并发首次建锁 `EEXIST` 收敛（R13-m01）、崩溃回收与 `SweepOrphans`**：两个并发启动者同时观测缺失 `.flock`，一者胜出 `O_CREAT|O_EXCL`、另一者经 `EEXIST` 重查常规文件并收敛至同一 `.flock` inode；另测崩溃释锁后双并发回收者与并发 `paths.SweepOrphans` → 任意时刻至多一个持有者且 `SweepOrphans` 绝不删除 `sock+".flock"`；⑥ **平台测试矩阵与注入枚举边界回归（R13-m04 / R19-M01）**：Darwin/Linux 运行全部确认 stale 删除回归（含既有 `TestDaemonCleansStaleSocketAndServesHelloPing` 与 `TestUnconditionalShutdownStaleSocketLegacyV1DialErrorAndNonDaemonFailClosed`），无内核表平台（及经 `KernelTableCheckFn` 注入 `ErrUnsupportedPlatform` 的确定性夹具）断言保守保留并返回 `stale_verification_unsupported`；并经 `KernelTableCheckFn` 注入枚举回归：(a) 截断/畸形表（缺表头/不完整列）遇真实已 `bind` 未 `listen` 套接字 → fail-closed 保留；(b) 语法有效但遗漏该条目的表遇持 `.flock` 现代绑定套接字或已 `listen` 旧版监听者 → 由 `.flock` / `DialTimeout` 确定性保留；(c) 语法有效阴性表遇无 `.flock` 已 `bind` 未 `listen` 套接字 → 按文档化纵深授权规则不误报解析错，显式锚定残余非原子分页遗漏边界。
  3. `internal/adapter/outbound/storage/paths/path_metadata_repair_test.go`（平台无关，含 Windows 命名管道零 `.flock` 回归 `TestWindowsNamedPipeCreatesNoEndpointFlock`，另按需附 `socket_flock_windows_test.go` `//go:build windows`）与 `socket_flock_unix_test.go`（`//go:build unix`、`package paths_test`，通过 `paths/export_test.go` 注入实例钩子，零 `paths -> daemon -> paths` 循环依赖且不跨包调用 `_test.go`）新增 `TestFileIdentityMatchesAndRejectsDriftedTargets`、`TestWindowsFileIdentityEagerCaptureBeforeDirReplace`、`TestRepairManagedSymlinkFiveStepOrderingAndDirIdentityPinning`、`TestRepairManagedSymlinkSharedLockCompatibility`、`TestPathSharedLockSurvivesOverlappingCacheSweepAndOverlapReplacement`、`TestWindowsNamedPipeCreatesNoEndpointFlock`、`TestSocketEndpointFlockVerifyAndNoFollowExistingSwap` 与 `TestPurgeCacheProtectsCrossCacheAndLegacyDaemonSockets`：
     - **平台分治 `FileIdentity` 正反身份单测与 Windows 急切采集回归（`TestFileIdentityMatchesAndRejectsDriftedTargets` + `TestWindowsFileIdentityEagerCaptureBeforeDirReplace`，R17-B01 / R18-M01 / R18-m01）**：按严格合法对比矩阵分别验证：(a) 目录：`LstatFileIdentity(dir)` vs `PinnedDir.StatDot()`；(b) 常规 `.flock` 文件：`LstatFileIdentity(file)` vs 已打开 `f.Stat()`（`SameAsOSInfo`）vs `PinnedDir.Lstat(name)`；(c) Unix 套接字路径名：`LstatFileIdentity(sockPath)` vs 父相对 `PinnedDir.Lstat(baseName)`（**明确不将监听 fd 的 `f.Stat()` 与文件系统套接字节点对比**）——上述正对照恒返回 `true`，替换 inode、符号链接与 FIFO 恒返回 `false`；并在平台无关/Windows 回归 `TestWindowsFileIdentityEagerCaptureBeforeDirReplace`（CI `windows-latest` 原生运行，R18-M01 / R19-m01）中分离验证三层：(i) 纯急切捕获：对 `R1` 调用 `LstatFileIdentity(dir)` 且**在执行任何比较前**即 `os.Rename` + `os.Mkdir` 替换为 `R2`，验证 `r1ID.SameAs(r2ID) == false`；(ii) `openPinnedDir` 内部原语交错（**`AfterOpenPinnedDirPreStat`**，位于 `openPinnedDir` 内部 `preID := LstatFileIdentity(dir)` 与实际目录打开之间）：替换 `R1 -> R2` 断言 `openPinnedDir(dir)` 本身即 fail-closed 拒绝 `R2`；(iii) 外层调用方授权交错（**`BeforeOpenPinnedDir`**，位于调用方外层 `expectedID := LstatFileIdentity(dir)` 与调用 `openPinnedDir` 之间）：替换 `R1 -> R2` 断言调用方拒绝 `R2` 且零建锁；
     - **PATH 修复共享锁并发兼容与排他锁互斥回归（`TestRepairManagedSymlinkSharedLockCompatibility`，R18-M04）**：(a) 预持 `L1b SH`（`lifecycle-binary.flock` 共享锁，模拟运行期守护进程）→ `RepairManagedSymlinkIfOwned` 与 `RepairManagedSymlinkForUpdate` **双入口均成功完成修复**；(b) 预持 `L1b EX`（独占锁，模拟活跃卸载）→ 双入口均 fail-closed 拒收且零改动软链接或元数据；
     - 缺失 `binDir`（或缺失 `dd`）：`RepairManagedSymlinkIfOwned` 返 `skipped (not_managed)`、`RepairManagedSymlinkForUpdate` 返 `skipped (superseded)`，且**两入口均零创建 `dd`/`binDir` 或锁文件**；
     - 符号链接 / 普通文件 `binDir`（或 `dd`）：两入口均返 `failed (invalid_bin_dir)`（或 `invalid_data_dir`）且零建锁；不可访问父目录（非 root `chmod 0000`）：两入口均返 `failed (bin_dir_inaccessible)`；
     - **完整五类目录替换/删除交错测试（均经 `export_test.go` 实例注入无死锁 `enteredCh`/`releaseCh` 屏障，零可变包全局变量）**：
       - ① `BeforeLocks` 删除 `binDir`（或 `dd`）→ 两入口均**不重建目录**，返 `not_managed` / `superseded`；
       - ② `BeforeLocks`（及 `BeforeBinDirOpen`）将 `binDir` 分别替换为**外部符号链接**、**指向原 inode 的根内相对符号链接（`data/bin -> bin.saved`，R12-M03）**、**真实 FIFO（`unix.Mkfifo`，R17-M04）**与**普通文件** → **两入口均在有界时间内（FIFO `< 100ms` 零阻塞）返 `failed (invalid_bin_dir)`、保留 FIFO 且零向 `data/` 或 `data/bin.saved/` 写入任何锁文件**；
       - ③ `BeforeLocks` 将 `dd` 或 `binDir` 替换为**不同实目录 inode** → doctor 返 `failed (data_dir_replaced)`/`failed (bin_dir_replaced)`、update 返 `skipped (superseded)`，且**替换目录内零写入任何锁文件**；
       - ④ `AfterLocks`（四锁全获后、软链接尚未变更前）替换 `binDir` → 零回滚需要，严格按变更前分类表返回（实目录替换：`doctor` 返 `failed (bin_dir_replaced), err!=nil`，`update` 返 `skipped (superseded), err=nil`；符号链接/普通文件替换：两入口均返 `failed (invalid_bin_dir), err!=nil`）；
       - ⑤ `BeforeMetadataWrite`（软链接已 `created`/`repaired` 后、元数据落盘前）删除或替换 `binDir` → 绝不重建目录或向替换目录写入元数据，执行 `rollbackSymlinkBestEffort` 并在**两入口均返明确失败**（`Action="failed"`, `Reason="bin_dir_missing"`/`"bin_dir_replaced"`/`"invalid_bin_dir"`, `err!=nil`, `OK=false`）；
       - ⑥ **`ensurePOSIXSymlink` 与 `rollbackSymlinkChecked` 的 `linkDir` FIFO 替换回归（`BeforeSymlinkDirOpen` 与 `BeforeRollbackDirOpen`，R18-M03）**：在持四锁进入 `ensurePOSIXSymlink` 或 `rollbackSymlinkChecked` 的 `openPinnedDir(linkDir)` 前将 `linkDir` 替换为真实 FIFO（`unix.Mkfifo`）→ 断言两分支均在有界时间内（`< 100ms` 绝不挂死）fail-closed、保留 FIFO，且全部四把 ADR-0013 锁（`L1a`/`L1b`/`publish.flock`+`agent-hud.lock`/`path-home.lock`）经零等待独占重获确认完全释放；
     - **套接字锁验证、真 `O_NOFOLLOW` 与只读 FIFO 非阻塞测试（`TestSocketEndpointFlockVerifyAndNoFollowExistingSwap`，`socket_flock_unix_test.go` `//go:build unix` `package paths_test`）**：
       - (i) 经 `AcquireSocketEndpointFlockWithVerifyHookForTest` 分离验证外层授权钩子（**`BeforeOpenPinnedDir`**，位于外层 `expectedID := LstatFileIdentity(dir)` 与调用 `openPinnedDir` 之间）与内部钉牢钩子（**`AfterOpenPinnedDirPreStat`**，位于 `openPinnedDir` 内部 `preID := LstatFileIdentity(dir)` 与实际 `unix.Open` 之间），分别将父目录替换为 `R2` 及 FIFO → 均在有界时间内 fail-closed 且零向 `R2` 建锁（R19-m01）；
       - (ii) 根内预置悬空相对符号链接 `daemon.sock.flock -> target-should-not-exist` → fail-closed（`EEXIST`/`ELOOP`）且绝不创建 `target-should-not-exist`；
       - (iii) 经 `BeforeExistingFlockOpen` 钩子在已有常规 `daemon.sock.flock` 的 `Lstat` 与 `unix.Openat(..., O_RDWR|O_NOFOLLOW|O_NONBLOCK)` 之间将其替换为指向根内文件的相对符号链接 → 内核原子返回 `ELOOP` fail-closed 且绝不打开符号链接目标；
       - (iv) **只读探测 `Lstat`→`Openat` FIFO 替换回归（R13-M03）**：经 `BeforeReadOnlyFlockOpen` 在 `IsSocketEndpointFlockHeld` 的 `os.Lstat` 与 `unix.Openat(..., O_RDONLY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC)` 之间将常规 `daemon.sock.flock` 替换为真实 FIFO（`unix.Mkfifo`）→ 断言在有界时间内（`< 100ms`）非阻塞失败、保留 FIFO、释放外层锁且零建文件；
     - **跨 `DataDir` 用户级 PATH 共享锁、重叠 `SweepOrphans` 与重叠 `AGENT_HUD_DATA_DIR` 回归（`TestPathSharedLockSurvivesOverlappingCacheSweepAndOverlapReplacement`）**：
       - (a) 单一 `HOME`、两个不同 `DataDir`、预持 `${HOME}/.local/state/agent-hud/path-home.lock` → 两修复入口均不修改共享软链接或管理元数据；
       - (b) 重叠缓存布局 `XDG_CACHE_HOME=${HOME}/.local/state` + 老化（>10min）空 `path-home.lock` 被持有 + 并发 `SweepOrphans` → 断言 `path-home.lock` 保留**同一 inode**（`os.SameFile`）且另一 `DataDir` 修复仍被互斥阻塞；
       - (c) 重叠与真嵌套数据目录双布局回归 + 第四锁获锁后目录/锁文件替换回归（R17-M04 / R18-m02 / R19-M03）：(i) 相等重叠布局 `AGENT_HUD_DATA_DIR=${HOME}/.local/state/agent-hud`，经 `BeforePathSharedLock` 在获发布锁后、获第四锁前移走/替换 `dd` → 断言零重建 `dd`、零向替换目录写入 `path-home.lock` 并释放前三锁；(ii) **真嵌套子目录遍历布局 `AGENT_HUD_DATA_DIR=${HOME}/.local`**（`state/agent-hud` 为真实中间子目录，经 `openVerifiedChildDir` 逐级遍历），经 `BeforePathSharedLock` 将中间子目录 `state`（或 `state/agent-hud`）替换为真实 FIFO（`unix.Mkfifo`）→ 断言有界时间内（`< 100ms` 零阻塞）fail-closed、保留 FIFO、零 `MkdirAll`、零创建 `path-home.lock` 并完整释放前三锁；(iii) **`AfterLocks` 第四锁目录替换与单锁文件替换跨 `DataDir` 竞争回归（R19-M03）**：分别在真嵌套布局（`AGENT_HUD_DATA_DIR=${HOME}/.local`，保持 `$HOME/.local` 与 `$HOME/.local/bin` 身份不变，于 `AfterLocks` 替换 `$HOME/.local/state/agent-hud` 为新实目录）及独立/嵌套双布局（保持全部目录不变，于 `AfterLocks` 仅将 `path-home.lock` 从 F1 替换为新常规文件 F2）中，由第二套不同 `DataDir` 的安装实例获取替换后的 `path-home.lock`（F2）→ 断言第一修复流程在 `verifyAllRepairLocksIntact()` 立即 fail-closed 返 `Action == "failed", Reason == "path_lock_replaced"`、绝不并发修改共享用户软链接或元数据，且四锁句柄干净释放；
       - (d) **符号链接+`..` 歧义 `AGENT_HUD_DATA_DIR` 与 L1a 锁定回归（R11-M03）**：构造 `AGENT_HUD_DATA_DIR=/tmp/.../a/link/../data`（`/a/link -> /b/sub`，`/a/data` 与 `/b/data` 均存在且 `/a/data/lifecycle-data.flock` 已被独占持有）→ 断言修复 fail-closed 返 `failed (invalid_data_dir)`，绝不在错误 L1a inode 上继续或修改受管二进制/软链接；同时验证含尾随空格的合法 `AGENT_HUD_DATA_DIR`（如 `.../data-dir `）保兼容。
     - 畸形 JSON 元数据 + 缺失稳定二进制：`RepairManagedSymlinkIfOwned` 返 `failed (corrupt_metadata)`（先于 `stable_binary_missing`），`RepairManagedSymlinkForUpdate` 返 `skipped (superseded)`（身份不匹配短路）；
     - 畸形 JSON / 不可读（非 root `chmod 0000`）元数据 + 匹配稳定二进制：两入口均返 `failed (corrupt_metadata)`；
     - 被取代的旧二进制摘要（`expected.SHA256` 不匹配）+ 缺失或损坏元数据：`RepairManagedSymlinkForUpdate` 恒返 `skipped (superseded)`（保 `update_service_test.go:573-596`）；
     - 匹配稳定二进制 + 缺失元数据：两入口均返 `skipped (not_managed)`；
     - **Phase-B `UninstallCleaner.purgeCache` 完整套接字与 `L2` 目录授权连续性矩阵回归（`TestPurgeCacheProtectsCrossCacheAndLegacyDaemonSockets`，`socket_flock_unix_test.go` `package paths_test` 零循环依赖）**：
       - (a) 跨缓存现代守护进程：`cache-A` 含旧 `daemon.sock` + `daemon.sock.flock`，经 `SetPurgeSocketHooksForTest` 的 `BeforePurgeSocket` 在 `checkDirLocksDead` 后、`actionRemoveManagedSocket` 前暂停，启动独立 `cache-B` + `AGENT_HUD_SOCKET=<cache-A>/daemon.sock` 的替代 `daemon.Server` B，恢复 `purgeCache` → 断言 fail-closed、不删 B 的 `daemon.sock` 与 `daemon.sock.flock`、且 `Probe` 持续可达；
       - (b) **三阶段顶层前目录替换 + 独立第四阶段子目录前目录替换 + Pass 1→Pass 2 子目录漂移（实目录替换与缺失→出现）+ 子目录 `Lstat`→`Openat` 符号链接与 FIFO 非阻塞替换 + 部分获锁失败清理回归（R12-M02 / R13-M02 / R13-m02 / R14-M02 / R15-M02 / R15-M03 / R16-M02 / R16-M03）**：
         - 顶层套接字删除前 3 组夹具：分别在 ① **`BeforePurgeCacheStart`**（`AcquirePurgeDomainLocks` 刚获 `L2 EX` 之后、`purgeCache` 开始前）、② **`BetweenPass1AndPass2`**（Pass 1 与 Pass 2 之间）、③ **`BeforeEndpointLease`**（`cleanWhitelistedDirInPinnedDir` 分类 `R1/daemon.sock` 之后、获取端点租约之前），将 `R1` 替换为含独立旧 `daemon.sock`、无 `.flock`、受管 `R2/sessions/.hmac.key` 及可删死锁 `R2/hooks/<hash>.json.lock` 的 `R2` → 断言 `PurgeTarget("cache", ...)` 返 `Status=="failed"` 且 `Message` 含 `"cache_dir_replaced:"` 或 `"socket_replaced:"`、**`R1/daemon.sock` 与 `R2/daemon.sock` 均未被删除、`R2` 内零创建 `daemon.sock.flock` 且 `R2/sessions/.hmac.key` 与 `R2/hooks/<hash>.json.lock` 完整保留**；
         - 独立第 4 阶段夹具 ④ **`AfterTopLevelBeforeSubdirs`**（顶层可删旧 `R1/daemon.sock` 已合法移除后、进入 `buckets`/`hooks`/`cost-state`/`sessions`/`sync-state`/`update-stage` 子目录清理前）：此时将 `R1` 移至 `r1Moved` 并置入上述 `R2` → 断言已完成的 `R1/daemon.sock` 删除如实记录于 `res.RemovedPaths`（`R1/daemon.sock` 已不存在且 `r1Moved/daemon.sock.flock` 完好保留）、`PurgeTarget("cache", ...)` 立刻中止返回 `Status=="failed"` 且 `Message` 含 `"cache_dir_replaced:"`、**`R2/daemon.sock`/`R2/sessions/.hmac.key`/`R2/hooks/<hash>.json.lock` 全部完整保留且 `R2` 内零创建 `daemon.sock.flock`、零触发对 `R2` 任何子目录的清理**，且原 `r1Moved/daemon.sock.flock` 租约已释放（零等待重获验证 `FlockID().SameAs` 后显式释放）；
         - **Pass 1→Pass 2 子目录漂移与 `lifecycle-cache.flock` 单锁替换夹具（保持顶层 `R1` 与 `L2 EX` 不变，含顶层与前置子目录哨兵零误删校验，R16-M03 / R17-M03 / R19-M02）**：在 `R1` 预置可删顶层哨兵文件 `daily-cost-v2.json` 与前置子目录哨兵 `sessions/.hmac.key`，在 `BetweenPass1AndPass2` 分别注入三组变更：(i) **实目录替换**：Pass 1 验证原 `R1/sync-state`（无活跃锁）后，将 `R1/sync-state` 替换为含**活跃 `update.flock`** 与 **`update.json`** 的新实目录 inode；(ii) **缺失→出现**：Pass 1 观测 `R1/sync-state` 不存在后，新建含活跃 `update.flock` 与 `update.json` 的 `R1/sync-state`；(iii) **`lifecycle-cache.flock` 单锁文件替换（R19-M02）**：保持 `R1` 与全部受管子目录不变，仅将 `R1/lifecycle-cache.flock`（F1）替换为新常规文件 F2 并在 F2 上实际获取共享锁 `L2 SH`（模拟并发缓存写入者）→ 断言三组均在 Pass 2 首部 `verifyCacheL2Authority()` / `verifyAllPass1ChildrenUnchanged()` 即刻 fail-closed 返 `Status=="failed"`（分别含 `"child_dir_replaced:"` 与 `"cache_lock_replaced:"`）、**`len(res.RemovedPaths) == 0`**，并独立 stat 确认顶层 `daily-cost-v2.json`、前置子目录 `sessions/.hmac.key`、替换/新建的 `sync-state/update.json` + `update.flock` 及替换锁文件 F2 全部完整保留且全部 Pass 1 子句柄与域锁干净释放；
         - 确定性嵌套子目录打开替换夹具（**`BeforeChildRootOpen`**，R15-M02 / R16-M02 / R17-m01）：在 `openVerifiedChildDir` 的 `parentDir.Lstat("sessions")` 与 `unix.Openat(..., O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC)` 之间分别注入三种替换：(i) 指向同根内受保护目录的相对符号链接 `sessions -> user-preserved`（不同 inode，内含 `.hmac.key`）；(ii) 将 `sessions` 移至 `sessions.saved` 并建同根内相对符号链接 `sessions -> sessions.saved`（相同 inode！）；(iii) **真实 FIFO 替换（`unix.Mkfifo`，R16-M02 / R17-m01）**：将 `sessions` 替换为无写入者的 FIFO → 断言三种替换均在有界时间内（FIFO 情形 `< 100ms` 绝不挂死）fail-closed 返 `Status=="failed"`（含 `"child_dir_replaced:"`/`"cache_dir_replaced:"` 或非目录错）、`user-preserved/.hmac.key`/`sessions.saved/.hmac.key` 与 FIFO 均完好保留、已打开句柄已关闭；随后按实际锁归属分步释放验证：先调用 `releaseAll()` 断言 **`L1b`/`L2`/`L3`** 零等待重获均成功而事务级 **`L1a` 仍保持持有**（零等待 `AcquireDataExclusiveLock` 失败），再调用 `lease.Release()` 断言 **`L1a`** 零等待重获成功；
         - 部分获锁失败清理：测 `AcquirePurgeDomainLocks` 获 `L2 EX` 后 `L3 EX` 争用失败 → 断言已钉牢 `cacheDir` 已关闭且 `L2 EX` 已释放；
       - (c) **既有旧版无锁存活监听者、Darwin 满队列 `ECONNREFUSED`、已 `bind` 未 `listen`、改名父目录/同目录绝对路径改名叶（含 `symlink/..` 实绑夹具、原地址空置/死套接字/直接新绑定重占及 `AfterKernelSnapshot1` 替代重绑定 6 项诊断）、`ENOENT` 负向替换与正向 `AlreadyGone` 复核、超时与权限错探测（R10-M01 / R12-M01 / R13-M01 / R14-M01 / R14-M04 / R15-M01 / R15-m02 / R16-M01 / R17-M01 / R17-M02 / R11-m03）**：在 Pass 2 捕获身份前直接以 `net.Listen("unix", <cache-A>/daemon.sock)` 启动不持 `.flock` 的活跃 Unix 监听者 → fail-closed 保留监听者；在 Darwin 上对 `backlog=1` 满队列返回 `ECONNREFUSED` 的活跃监听者运行 `PurgeTarget("cache", ...)` → 断言 fail-closed 保留套接字且排空后恢复可达；覆盖 Darwin/Linux 已 `bind` 未 `listen`、改名父目录、同目录绝对路径改名叶（含 `/x/link -> /a/sub` 实绑 `/x/link/../old.sock` 改名至 `/a/daemon.sock`）、原地址空置/死套接字/直接新绑定活跃监听者重占，以及在快照 #1 后经 `AfterKernelSnapshot1` 注入存活替代监听者 C 并经 `OnRuleProbeDiag` 断言全部 6 项诊断（`HookRan==true`、`Snap1Count==1`、`ProbeDialOK==true`、`AddrIdentityUnchanged==true`、`Snap2Count==2`、`RejectReason=="snapshot2_rebound_count"`）夹具；经 `BeforeFinalDial` 分别测试：(i) 负向目录替换（`R1` 替换为空 `R2` 使拨号得 `ENOENT`）→ 不早退成功而 fail-closed 返 `"socket_replaced:"`/`"cache_dir_replaced:"` 且保留 `R1/daemon.sock`；(ii) 正向 `AlreadyGone`（保持 `R1` 与 `R1/daemon.sock.flock` 不变、仅移除 `R1/daemon.sock` 使拨号得 `ENOENT`）→ 返回 `AlreadyGone==true, Removed==false, err==nil`，Phase-B **不将 `daemon.sock` 写入 `res.RemovedPaths`**（无其他可删文件时返 `Status=="skipped"` 而非伪报 `done`）且保留 `R1/daemon.sock.flock`；另分别测试探测超时、权限拒绝、无内核表平台（`ErrUnsupportedPlatform`）、内核表不可用/截断/畸形输出（遇已 `bind` 未 `listen` 套接字 fail-closed 保留），以及注入语法有效但遗漏条目的内核表边界回归（持 `.flock` 现代套接字与已 `listen` 旧版监听者均保留，无 `.flock` 已 `bind` 未 `listen` 套接字锚定残余非原子分页边界，R19-M01）；
       - (d) **最终临界区持锁与释锁后再获取验证（R11-m03 / R18-m03，Darwin/Linux）**：在 `AfterVerifiedBeforeUnlink`（位于最终 `ECONNREFUSED` + 内核表核验与探测后身份复核之后、紧邻 `ParentDir().RemoveFile` 之前）暂停时传入具体授权 `cacheDirID`（经 `LstatFileIdentity(cacheDir)` 捕获，绝不传零值/`nil`）发起非阻塞零等待 `TryAcquireSocketEndpointFlockExistingDir(..., cacheDirID, 0)` 断言争用失败，放行后 `PurgeTarget` 删除闲置旧 `daemon.sock`（`Status="done"`）且**保留 `daemon.sock.flock` 同一 inode**，随后再次传入 `cacheDirID` 零等待 `TryAcquireSocketEndpointFlockExistingDir(..., cacheDirID, 0)` **断言在同一原始 inode 上成功获取（`FlockID().SameAs`）并显式释放**（证明零租约泄漏）；
       - (e) **Pass 1 预持锁与符号链接/悬空 `.flock`（Unix）+ Windows 命名管道回归（R14-m01 / R15-m01，置于平台无关 `path_metadata_repair_test.go`）**：Pass 1 遇活跃 `daemon.sock.flock` 直接 fail-closed；遇符号链接/非普通文件/悬空相对符号链接 `daemon.sock.flock -> target-should-not-exist` 直接 fail-closed 且绝不创建 `target-should-not-exist`；Windows 命名管道回归 `TestWindowsNamedPipeCreatesNoEndpointFlock` 独立位于非 `//go:build unix` 文件中验证 `\\.\pipe\...` 零创建 `.flock`，本地通过 `GOOS=windows CGO_ENABLED=0 go test -c -o /dev/null` 验证 Windows 测试包编译通过，并由 CI `windows-latest` 执行原生 Windows 运行。
  4. `internal/app/update_service_test.go` 新增 `TestUpdatePostApplyPreservesDaemonFailuresPathReasonAndPostCommitWarnings`：
     - 直接 `--post-apply` 收到 daemon 返回 `DaemonShutdownResult{Action:"failed", Reason:"uninstall_in_progress"}, nil`（**`dErr == nil`**）→ 无 panic、返回 `Action="failed", Reason="uninstall_in_progress", OK=false`, **exit `1`**；
     - 直接 `--post-apply` 收到 daemon 返回 `DaemonShutdownResult{Action:"failed", Reason:"dial_failed", Message:"dial daemon endpoint: permission denied sk-ant-secret123456"}, nil` → `daemon.recycle` 动作记录 `Status="failed"` 且 `Message` 保留脱敏诊断；
     - 真实 `paths.PathManager` 损坏元数据夹具经 `UpdateService.runPostApply` → `path.symlink` 产出 `Status="failed"` 且 `Message` 带 `"corrupt_metadata: ..."` 结构化前缀；
     - 外层 `update` 在 Stage 2 提交新二进制后：(a) 伴随 `CleanupErr`（含敏感串）与 `StateSaveErr` → `rep.PostCommitWarnings` 含脱敏 `stage_cleanup:` 与 `state_save:`、`json.Marshal(rep)` 零新增键、**exit `0`**；(b) 子进程 `--post-apply` 返回 `daemon.recycle: failed` 或因 daemon `uninstall_in_progress` 退 `1`（触发 `post_apply.exec: failed`）→ 外层保持 `Action="updated", OK=true`, **exit `0`**。
  5. `internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go` 新增 `TestEnsureManagedSkillForUpdatePreservesStandaloneForeignAgySkill`：在隔离 `HOME` 下按 `path_cli_test.go:20-49` 模式在 `dataDir/bin` 预置与 `expected.SHA256` 匹配的合法受管二进制（满足 ADR-0013 二进制身份前置校验），但不创建 Agy `settings.json`，仅写入第三方 `~/.gemini/config/skills/agent-hud/SKILL.md` → 验证 `EnsureManagedSkillForUpdate("agy", expected)` 真实到达分类分支并返回 `Status="skipped", Message="foreign_preserved", Target=skillPath, err=nil`，且宿主配置、Agy 目录、wire-state 与第三方 `SKILL.md` 内容/mtime 零变更。
  6. `internal/adapter/inbound/cli/presenter_update_test.go` 编写：
     - `TestUpdateHumanOutputAllStatesPositiveFoldAllowlistAndExitCodes`：
       - macOS/Linux 下 `2.1.0 → 2.2.0` 含良性 `windows.old_cleanup: skipped ("")`、`path.symlink: skipped ("up_to_date")`、`daemon.recycle: skipped ("not_running")` 与其余 4 个良性 skipped 项：默认模式含 `v2.1.0`、`v2.2.0`、折叠计数 `6` 与 `--verbose` 提示，不含 `action=updated`、`windows.old_cleanup`、`skipped (skipped)`；`--verbose` 展开 6 项可读名称；Windows（`goos="windows"`）下保留 `windows.old_cleanup`；
       - 真实存储→服务→Presenter 转换与正向白名单反例：覆盖真实损坏 PATH 元数据（`corrupt_metadata: ...`）、符号链接/普通文件 `binDir`（`invalid_bin_dir: ...`）与不可访问 `binDir`（`bin_dir_inaccessible: ...`）三类原因各自独立经 `PathManager` → `UpdateService` → `RenderUpdate` 验证结构化本地化呈现、真实独立 Agy Skill `foreign_preserved`、以及 `unreadable_settings`/`foreign_statusline`/`skipped_foreign`/`path.symlink ("")`/`newer_version_preserved`/`newer_daemon_running`/`daemon.recycle ("skipped")`/`daemon.recycle: failed`/未知原因与 `PostCommitWarnings`（`stage_cleanup`、`state_save`）→ 断言默认模式下全部显式展示、绝不被折叠（且 `update --json` 不含 `PostCommitWarnings` 键）；
       - 防御性展示：`PreviousVersion == ""` 与 `PreviousVersion == CurrentVersion` 不输出假 `v2.2.0 → v2.2.0`；
       - 全量 `skipped` 生产原因本地化矩阵（均保持 exit `0`）：`up_to_date`、`update_available`、`post_applied`、`skipped`（`offline` / `already_running` / `cooldown` / `backoff` / `in_progress_lease` / `disabled` / `dev_build` / `invalid_data_dir` / `repo_overlap` / `stable_binary_missing` / `unmanaged_binary` / `attempt_superseded` / `superseded` 及未知原因中性回退）；
       - 四类失败退出码严格透传（单个 post-apply 失败 / `PostCommitWarnings` / `post_apply.exec` 失败均退 `0`；前台 Stage 1/2 失败与直接 `--post-apply` 卸载冲突退 `1`；后台 `--background` `uninstall_in_progress` 退 `0`）。
     - `TestPresenterPerStreamColorDetectionAndNoColorSemantics`：验证 `stdout`/`stderr` 独立着色检测、`NO_COLOR="1"`/`TERM="dumb"` 零 `\x1b[`、`NO_COLOR=""` 允许着色，且不影响 `render`/`preview`/`config preview`。

- [ ] **步骤 2：确认有效红**

  先放最小可编译接口与跨包测试钩子骨架（**零可变包全局变量、零测试循环依赖、零跨包调用 `_test.go`**）：`port.UpdateReport.PostCommitWarnings`（`json:"-"`）、`daemon` 实例/显式钩子（`Controller.{onBeforeStaleRemove,onBeforeFinalDial,onAfterKernelSnapshot1,onRuleProbeDiag,onAfterVerifiedBeforeUnlink}`、`Server.{onBeforeStartupStaleProbe,onAfterListenBeforeOwnershipVerify,onAfterListenBeforeChmod}` 与 `shutdownIfOutdatedWithHooks`）、`paths/export_test.go` 导出测试 setter（`SetRepairHooksForTest` 含 `BeforeLocks`/`BeforeBinDirOpen`/`BeforePathSharedLock`/`BeforeSymlinkDirOpen`/`BeforeRollbackDirOpen`/`AfterLocks`/`BeforeMetadataWrite`、`SetPurgeSocketHooksForTest` 含 `BeforePurgeCacheStart`/`BetweenPass1AndPass2`/`BeforePurgeSocket`/`BeforeEndpointLease`/`BeforeFinalDial`/`AfterKernelSnapshot1`/`OnRuleProbeDiag`/`AfterVerifiedBeforeUnlink`/`AfterTopLevelBeforeSubdirs`/`BeforeChildRootOpen`/`DialProbeFn`/`KernelTableCheckFn`，以及 `AcquireSocketEndpointFlockWithVerifyHookForTest` 含 `BeforeOpenPinnedDir`/`AfterOpenPinnedDirPreStat`/`BeforeExistingFlockOpen` 与 `IsSocketEndpointFlockHeldWithHookForTest` 含 `BeforeReadOnlyFlockOpen` 仅由 `package paths_test` 调用）及初始沿用旧行为的调用点，再分别运行五包测试确认真实行为红态（零编译错误、零屏障死锁）：
  1. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/daemon -run "TestProbeDistinguishesMissingEndpointFromTransportAndProtocolFailures|TestShutdownIfOutdatedRealSocketsAndLiveLocks|TestShutdownIfOutdatedDialInjectionWaitExitAndConcurrentStartupRace"`
  2. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths -run "TestFileIdentityMatchesAndRejectsDriftedTargets|TestWindowsFileIdentityEagerCaptureBeforeDirReplace|TestRepairManagedSymlinkFiveStepOrderingAndDirIdentityPinning|TestRepairManagedSymlinkSharedLockCompatibility|TestPathSharedLockSurvivesOverlappingCacheSweepAndOverlapReplacement|TestWindowsNamedPipeCreatesNoEndpointFlock|TestSocketEndpointFlockVerifyAndNoFollowExistingSwap|TestPurgeCacheProtectsCrossCacheAndLegacyDaemonSockets"`
  3. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestUpdatePostApplyPreservesDaemonFailuresPathReasonAndPostCommitWarnings`
  4. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run TestEnsureManagedSkillForUpdatePreservesStandaloneForeignAgySkill`
  5. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUpdateHumanOutput|TestPresenterPerStream"`
  预期：五包均在目标行为断言失败。

- [ ] **步骤 3：最小实现**

  1. `internal/adapter/inbound/daemon/{server,shutdown,transport_unix}.go`：`Server.Run` POSIX 先 `paths.ResolveSocketParent` + 一次 `ensurePrivateSocketDir`，再以有界重试 + 只读 `Probe` 收敛获取持久钉牢父目录 `SocketEndpointLease`，启动 stale 清理走 `paths.RemoveStaleSocketWithLease`，`listenLocalLocked` 禁止 `MkdirAll` 并在 `net.Listen` 后任何可失败步骤前立置 `SetUnlinkOnClose(false)`，随后执行 16 字节随机 nonce 自连自接核验（100ms 总期限 + 辅助协程 `doneCh` 回收 + 成功后立即 `uln.SetDeadline(time.Time{})` 清零监听期限）再记录 `ownedSockID` 并 `Chmod(0o600)`；`ErrSocketOwnershipReplaced` 阻断末次 `Probe` 收敛并返回含清理诊断的包装错误，最终 `cleanupSock()` 复核父目录（含 UID）与锁/套接字身份并记录 `CleanupSockErr` 置回执 `OK=false`（退出 LIFO 释锁不 unlink）；`Probe` 区分确认缺失 `(res, nil)` 与真实故障（填充 `Warning` 返回 `err`）；`waitForDaemonExit` 返回类型化 `daemonExitWaitResult{Exited, Reason, Err}`；实现共享 `removeStaleSocketSafe` 强制捕获并传入 `expectedParentID`/`expectedSockID` 委托 `paths.RemoveStaleSocketWithLease`（`socket_replaced` 经 IPC 与 verified-PID 双链透传，不锁 `daemon-start.lock`，缺端点禁止超出既有缓存锁之外的端点级创建并保留无条件卸载 `Action="not_running"`）并统一接入 `(*Controller).Shutdown`、`ShutdownIfOutdated`（经 `shutdownIfOutdatedWithHooks`）与 `waitForDaemonExit`。
  2. `internal/adapter/outbound/storage/paths/{path_common,binary,flock_unix,flock_windows,publish_tx,sweeper,uninstall_cleaner,file_identity_unix,file_identity_windows,pinned_dir_unix,pinned_dir_windows}.go`：实现 `ResolveSocketParent`、平台分治 `FileIdentity` 与 `LstatFileIdentity`（Unix 全宽 `(dev, ino)` 兼容 `unix.Stat_t`/`*syscall.Stat_t`，Windows 经 `CreateFile(FILE_FLAG_BACKUP_SEMANTICS|FILE_FLAG_OPEN_REPARSE_POINT)` + `f.Stat()` 句柄直采急切固化并委托 `os.SameFile`）、Unix 非阻塞原子无跟随目录原语 `PinnedDir`（`O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC`）与 Windows `*os.Root` 包装及 `openPinnedDir`/`openVerifiedChildDir`、`IsSocketEndpointFlockHeld`（目录相对 `unix.Openat(..., O_RDONLY|O_NOFOLLOW|O_NONBLOCK|O_CLOEXEC)` + `fstat.IsRegular`）、`TryAcquireSocketEndpointFlockExistingDir`、`AcquireSocketEndpointFlockInPinnedDir`（强制非零 `expectedParentID` + 句柄直绑 UID 校验 + Unix 真内核 `openat(O_NOFOLLOW|O_NONBLOCK)` 带 `EEXIST` 重试与显式共享/排他锁模式 `openRegularFlockInDirNoFollow(..., exclusive)` + 锁前授权父目录校验零 `MkdirAll` 返回 `SocketEndpointLease`）与统一 `RemoveStaleSocketWithLease`（强制先验 `FileIdentity` + `ENOENT` 强制父/锁/双观测复核区分 `AlreadyGone`/`Removed` + `ECONNREFUSED` 探测 + Darwin `/usr/sbin/netstat -f unix -n` / Linux `/proc/net/unix` 同路径/改名父目录/同目录绝对路径改名叶（含 `rawParentOfAddr`+`os.Stat` 解析 `symlink/..` 及 `..` 绝对路径兜底）含原地址空置/非活跃/直接重绑定与试连后内核表重拍核验）；更新 `UninstallCleaner.AcquirePurgeDomainLocks`（经 `tryAcquireFlockInPinnedDir` 先经 `openPinnedDir` 非阻塞钉牢 `cacheDir` 再相对获 `L2 EX` 并保活 `(cacheDir, dirID, lockFile, lockID)`，部分失败关闭已钉牢目录并逆序释锁）与 `purgeCache`（Pass 1 入口、Pass 2 首部及每阶段破坏性边界经 `verifyCacheL2Authority()` 复核目录与 `lifecycle-cache.flock` 身份，Pass 1 经 `openVerifiedChildDir` 验证并跨 Pass 1→Pass 2 继承保活全部受管子目录句柄/身份，Pass 2 首部先执行只读全量 `verifyAllPass1ChildrenUnchanged` 拦截漂移，随后全链复用 Pass 1 保活句柄执行 `cleanWhitelistedDirInPinnedDir`/`removeDeadLockInPinnedDir`/`cleanStubDirLeavesInPinnedDir`/`removeDirIfEmptyInPinnedDir`，保留 `daemon.sock.flock` 并经 `actionRemoveManagedSocket` 委托 `RemoveStaleSocketWithLease`，仅 `Removed==true` 写入 `RemovedPaths`，将 `"socket_replaced: ..."`/`"cache_dir_replaced: ..."`/`"cache_lock_replaced: ..."`/`"child_dir_replaced: ..."` 写入 `PurgeStepResult.Message`）；`SweepOrphans` 永久跳过 `path-home.lock`/`path-user.lock`；`repairManagedSymlink` 保留 Windows `not_applicable` 早退与尾随空格兼容，POSIX 经权威 `cleanDD` 对齐 `LifecycleDataLockPath` + 锁前非阻塞 `openPinnedDir`/`openVerifiedChildDir` 阻断根内相对符号链接与 FIFO + 初始句柄保活的五步有序 + 全程非阻塞 `PinnedDir`/`FileIdentity`（含 `ensurePOSIXSymlink` 与 `rollbackSymlinkChecked`）钉牢双目录与四锁身份连续性（`L1a/L1b` 显式走 `exclusive=false` 即 `LOCK_SH|LOCK_NB`；第四锁在独立与重叠/嵌套布局下均保活 `(sharedLockDirPinned, sharedLockDirID, sharedLockFile, sharedLockID)` 并于获锁后/变更前/落盘前经 `verifyAllRepairLocksIntact()` 复核，重叠/嵌套于 `cleanDD`/`binDir` 时经 `openVerifiedChildDir` 走钉牢无 `MkdirAll` 无 FIFO 阻塞路径）经 `TryAcquireSharedLockInPinnedDir`/`AcquirePublishLockInPinnedDir`/`verifyStableBinaryIdentityInPinnedDir`/`readLiveBinaryPublishGenIDInPinnedDir`/`readManagedPathMetadataInPinnedDir`/`writeManagedPathMetadataInPinnedDir` 零 `MkdirAll` 完成校验与落盘。
  3. `internal/port/inbound.go`、`internal/app/lifecycle_redact.go`、`internal/app/update_service.go`：`runPostApply` Step 5 在 `dErr == nil` 时补 `port.ErrUninstallInProgress` 后调 `failUninstall`、保真 daemon 失败；Step 2 保留 `"<reason>: <detail>"` 前缀与 `up_to_date`；`Update` 写入脱敏 `PostCommitWarnings`（`json:"-"`）。
  4. `internal/adapter/outbound/storage/settings/skills_settings.go`：`EnsureManagedSkillForUpdate` 在 ADR-0013 锁与二进制校验后、`os.Lstat(sp)` 缺失早退前执行只读分类，零宿主/Skill 写盘。
  5. 实现 `internal/adapter/inbound/cli/presenter.go` 与 `presenter_update.go`，并在 `update_cmd.go` 接入 `RenderUpdate`（渲染 `PostCommitWarnings`、覆盖全量 `skipped` 原因、直接返回服务层 `exitCode`）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 ./internal/adapter/inbound/daemon && CGO_ENABLED=1 go test -race -count=1 ./internal/adapter/outbound/storage/paths && GOOS=windows CGO_ENABLED=0 go test -c -o /dev/null ./internal/adapter/inbound/daemon && GOOS=windows CGO_ENABLED=0 go test -c -o /dev/null ./internal/adapter/outbound/storage/paths && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestUpdatePostApply|TestUpdateService" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run TestEnsureManagedSkillForUpdatePreservesStandaloneForeignAgySkill && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUpdateHumanOutput|TestPresenterPerStream|TestCLIUpdate" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：完整 `internal/adapter/inbound/daemon` 与 `internal/adapter/outbound/storage/paths` 包（含既有卸载/清理/守护进程集成回归与 `GOOS=windows` 测试交叉编译验证，CI `windows-latest` 执行原生 Windows 命名管道回归）及全部目标测试通过。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 2 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check update --offline`、`--check`、`--check --verbose`
  - `NO_COLOR=1 /tmp/agent-hud-check update --offline` 与 `--offline --json`
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T04): add daemon skip reasons, dual-stream CLI presenter, and redesigned update output"`

红转绿记录：

---

### 任务 5：接入 `doctor` 与 `doctor --fix` 统一 CLI Presenter

**交付与验证**：在生产端补齐四处诊断保真——(1) `DoctorService.Diagnose` 消费 T04 已升级的 `daemon.Probe`，不再丢弃 `Probe` 错误而记为脱敏非阻塞 `DaemonCheck.Warning`；(2) `InspectPath`/`InspectBinary` 经 `PathConfigReport.MetadataWarning` 与 `BinaryStatus.MetadataWarning`（均 `json:"-"`，经 `RedactPathConfigReport`/`RedactBinaryStatus` 脱敏，零 `--json` Schema 变更）透传损坏/不可读 PATH 元数据告警，与 `doctor --fix`、`update` 及 T06 的 `path status` 保持四端一致；(3) `enrichInspectStatus`（`settings/uninstall_host.go`）保留 `readWireStateReadOnly` 损坏/不可读错误（置 `WireStatePresent=true, WireStateDrift=true` 与错误消息）；(4) `paths.SweepOrphans` 与 `app.OrphanSweepReport` 同步新增 `IncompleteDomains`（并在 `root.go` 与 `repair_service_test.go` 夹具转换中透传），`repairOrphans` 仅在 `IncompleteDomains == 0` 时返回可折叠消息 `"no stale temp files or dead locks found"`，`repairPathSymlink` 保留结构化 PATH 失败前缀，`repairHost` 在未绑定宿主分支对 `SkillStatus="foreign_preserved"`/`"error"` 或损坏 wire-state 追加显式非可折叠动作。将 `agent-hud doctor` 与 `agent-hud doctor --fix` 人类输出迁移至 `cliPresenter`，严格遵守 `Status == "skipped"` 前置条件与正向安全折叠白名单，`RenderRepair` 无论 `rep.OK` 真假均独立巡检 `PostReport` 非良性态，非阻塞告警保持退出 `0`，完整保留 `--json` 契约与脱敏。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器`（`doctor` / `doctor --fix` 场景）。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 3（`3. doctor & --fix`：`doc_warn`、`doc_fix`）；对应组件映射表行 3 与正向安全折叠白名单 `doctor`/`doctor --fix` 条目。

**文件**：
- 修改：`internal/port/inbound.go`（`PathConfigReport.MetadataWarning`、`BinaryStatus.MetadataWarning` 均 `json:"-"`）、`internal/app/lifecycle_redact.go`（`RedactPathConfigReport`、`RedactBinaryStatus` 脱敏 `MetadataWarning`）
- 修改：`internal/adapter/outbound/storage/paths/{path_common,binary,sweeper}.go`（`InspectPath`/`InspectBinary` 填充 `MetadataWarning`；`SweepReport.IncompleteDomains` 区分正常不存在目录与锁争用/不可读/非法根/删除失败）
- 修改：`internal/adapter/outbound/storage/settings/uninstall_host.go`（`enrichInspectStatus` 保留 `readWireStateReadOnly` 错误至 `WireStatePresent=true, WireStateDrift=true` 与消息）
- 修改：`internal/adapter/inbound/cli/root.go`（透传 `SweepReport.IncompleteDomains` 至 `app.OrphanSweepReport`）
- 修改：`internal/app/doctor_service.go`（`Diagnose` 保留 `Probe` 非 `nil` 错误为经 `RedactDoctorReport` 脱敏的非阻塞 `DaemonCheck.Warning`）
- 修改：`internal/app/repair_service.go`（`OrphanSweepReport.IncompleteDomains`、`repairOrphans` 检查 `IncompleteDomains > 0`、`repairPathSymlink` 保留 `"<reason>: <detail>"` 前缀、`repairHost` 对未绑定宿主 `foreign_preserved`/`error` Skill 及损坏 wire-state 追加显式动作）
- 创建：`internal/adapter/inbound/cli/presenter_doctor.go`
- 修改：`internal/adapter/inbound/cli/cobra_commands.go`（接入 `RenderDoctor` / `RenderRepair`）
- 测试：`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/adapter/outbound/storage/paths/path_metadata_repair_test.go`、`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/app/repair_service_test.go`（同步更新测试夹具拷贝 `IncompleteDomains`）、`internal/adapter/inbound/cli/presenter_doctor_test.go`（新建）

**接口**：
- 消费：T04 的 `cliPresenter`、`daemon.Probe`、`repairManagedSymlink`、`cli.out.doctor.*` 与既有 `doctor.*` 词条
- 产出：权威接口表中 `PathConfigReport`/`BinaryStatus.MetadataWarning`、`SweepReport`/`OrphanSweepReport.IncompleteDomains`、`enrichInspectStatus`、`DoctorService.Diagnose`、`RepairService`、`RenderDoctor` 与 `RenderRepair`

- [ ] **步骤 1：准备最小可编译字段骨架并写失败测试**

  先仅添加新字段声明（`port.PathConfigReport.MetadataWarning`、`port.BinaryStatus.MetadataWarning`、`paths.SweepReport.IncompleteDomains`、`app.OrphanSweepReport.IncompleteDomains` 并同步更新 `root.go:418-430` 与 `internal/app/repair_service_test.go:137-148` 的字段转发，不改任何业务行为逻辑）使全部新测试可直接编译并验证真实行为红态：
  1. `internal/adapter/outbound/storage/paths/sweeper_test.go` 新增 `TestSweepOrphansReportsIncompleteDomainsOnLockContentionAndUnreadableDir`：验证正常不存在目录 `IncompleteDomains == 0`，而持有排他 `lifecycle-cache.flock`（锁争用）或非 root `chmod 0000` 不可读缓存目录时 `IncompleteDomains > 0`。
  2. `internal/adapter/outbound/storage/paths/path_metadata_repair_test.go` 新增 `TestInspectPathAndBinaryPreserveCorruptMetadataWarning`：合法稳定二进制 + 正常软链接 + 已在 PATH + 畸形 `.agent-hud-path-managed.json` → 验证 `InspectPath` 与 `InspectBinary` 保持有效 PATH 解析状态不变且均填充脱敏 `MetadataWarning`（含 `corrupt_metadata`），且 `json.Marshal` 零新增公开字段。
  3. `internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go` 新增 `TestEnrichInspectStatusPreservesCorruptAndUnreadableWireState`：针对缺失 Agy `settings.json` + 缺失 Skill 但存在畸形 JSON 或不可读（非 root `chmod 0000`）`wire-state/agy.json`，验证 `Inspect("agy")` 置 `WireStatePresent=true, WireStateDrift=true` 并保留错误消息（同时验证 `update` 的 `EnsureManagedSkillForUpdate` 亦返回 `failed`）。
  4. `internal/app/repair_service_test.go` 新增 `TestRepairServiceSurfacesIncompleteSweepCorruptWireStateAndStandaloneSkill`：验证 (a) `IncompleteDomains > 0`（含真实锁争用与直接构造 `app.OrphanSweepReport{IncompleteDomains: 1}`）时 `orphans.sweep` 不输出 `"no stale temp files or dead locks found"`；(b) 真实损坏 PATH 元数据经 `RepairService` 产出带 `"corrupt_metadata: ..."` 前缀的 `path.symlink: failed`；(c) 真实独立第三方 Agy `SKILL.md` / 不可读 Skill / 损坏 `wire-state/agy.json` 均产出显式非可折叠动作。
  5. `internal/adapter/inbound/cli/presenter_doctor_test.go` 编写：
     - `TestDoctorHumanOutputSectionsSafeFoldingForeignSkillCorruptMetaWireStateProbeFailure`：
       - 场景 A：注入 `DoctorReport`（`OK=true`、更新可用 + Daemon 版本落后、Claude/Codex 已绑定、Agy 正常未检测、Pi `Detected=false` 但 `StatusMessage="permission denied: sk-secret999"` 报错、安全警告）→ 断言退出 `0`、不含旧 logfmt、仅折叠正常未检测宿主 Agy、绝不折叠含 `Inspect` 错误的 Pi 且凭据已脱敏、`--verbose` 展开全 4 宿主、非 TTY/`NO_COLOR=1` 零 `\x1b[`。
       - 场景 B（`daemon.Probe` 故障与损坏 PATH 元数据经真实 `DoctorService`）：① stub `DaemonProber` 返回拨号权限/超时错（含敏感串）→ `DoctorReport.Daemon.Warning` 非空已脱敏、`doctor` 保退 `0`、渲染 `!` 告警且绝不报“所有检查项通过”；② 真实损坏 `.agent-hud-path-managed.json`（有效二进制 + 正常软链接 + 已在 PATH）→ `Binary.MetadataWarning` 非空、`doctor` 保退 `0` 且独立展示 PATH 就绪与 `!` 元数据损坏告警（绝不报“所有检查项通过”）。
       - 场景 C（真实存储层独立 Agy Skill、损坏 `wire-state/agy.json` 与正常缺席 Pi 夹具）：经真实 `JSONSettingsStore` 验证独立第三方 Agy Skill 与损坏 `wire-state/agy.json` 均绝不被折叠，而正常缺席 Pi（`SkillStatus="bundled_pi"`）正确归入未检测折叠组。
     - `TestDoctorFixHumanOutputRealRepairServiceMessagesForeignPreservedCorruptMetaSweepAndPostReport`：
       - 场景 A（完整真实健康 `app.RepairService` 报告 + 注入 `DaemonController` 覆盖真实消息）：验证完整健康 `RepairService.Repair` 产出的全部常规跳过消息在 `Status == "skipped"` 前提下按动作 ID 精确匹配全部干净折叠，并分别覆盖 `daemon.recycle` 真实消息（清理残留 socket / IPC 关闭 / 旧版进程关闭 / 未知中性降级），以及 `skipped`/`failed`、`--verbose` 展开全量；
       - 场景 B（精确白名单、状态前置与真实端到端反例）：
         - `Status == "failed"` 或 `Status == "fixed"` 但携带良性消息（如 `"configuration is valid"`、`"companion daemon not running"`）→ 绝不被折叠；
         - 真实锁争用/不可读目录夹具运行 `doctor --fix` → `orphans.sweep` 绝不被折叠；
         - 真实独立第三方 Agy `SKILL.md` 及真实损坏 `wire-state/agy.json` 夹具运行 `doctor --fix`（含 `rep.OK == true` 与仅 `PostReport` 携带告警变体）→ 均显式呈现绝不被折叠；
         - 真实损坏 PATH 元数据（`corrupt_metadata: ...`）、符号链接/普通文件 `binDir`（`invalid_bin_dir: ...`）与不可访问 `binDir`（`bin_dir_inaccessible: ...`）三类原因各自独立经 `PathManager` → `RepairService` → `RenderRepair` 端到端验证 `path.symlink: failed` 分别保真对应结构化原因并本地化呈现绝不折叠；
         - `skipped` 含 `protected claude configuration (foreign); ...`、`skipped managed SKILL.md for agy (foreign_preserved)`、`path.symlink` `skipped_foreign`、`daemon.recycle` `running daemon 2.5.0 is newer...` 及未知跳过消息 → 均绝不被折叠；
       - 场景 C：0 项 `failed` 但 `OK=false`（`PostReport.OK=false`）→ 退出 `1` 且明确渲染修复未完全通过并展示 `PostReport` 残余问题。

- [ ] **步骤 2：确认有效红**

  分别运行四包测试确认真实行为红态（零编译错误）：
  1. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths -run "TestSweepOrphansReportsIncompleteDomainsOnLockContentionAndUnreadableDir|TestInspectPathAndBinaryPreserveCorruptMetadataWarning"`
  2. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run TestEnrichInspectStatusPreservesCorruptAndUnreadableWireState`
  3. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestRepairServiceSurfacesIncompleteSweepCorruptWireStateAndStandaloneSkill`
  4. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestDoctorHumanOutput|TestDoctorFixHumanOutput"`
  预期：四包均在目标行为断言失败。

- [ ] **步骤 3：最小实现**

  1. `internal/adapter/outbound/storage/paths/{path_common,binary,sweeper}.go` 与 `internal/app/lifecycle_redact.go`：`InspectPath`/`InspectBinary` 填充 `MetadataWarning` 并脱敏；`SweepOrphans` 仅对锁争用/不可读/非法根/删除失败递增 `IncompleteDomains`。
  2. `internal/adapter/outbound/storage/settings/uninstall_host.go`：`enrichInspectStatus` 保留 `readWireStateReadOnly` 错误至 `WireStatePresent=true, WireStateDrift=true` 与错误消息。
  3. `internal/app/doctor_service.go` 与 `internal/app/repair_service.go`：`DoctorService.Diagnose` 保留 `Probe` 错误为脱敏非阻塞 `DaemonCheck.Warning`；`repairOrphans` 对 `IncompleteDomains > 0` 返回 `"orphan sweep incomplete (...)"`；`repairPathSymlink` 保留 `"<reason>: <detail>"` 前缀；`repairHost` 在未绑定宿主分支为 `SkillStatus == "foreign_preserved"` / `"error"` 及 `WireStateDrift` 追加显式动作。
  4. 实现 `internal/adapter/inbound/cli/presenter_doctor.go`（`Status == "skipped"` 前置条件 + 正向良性宿主/修复折叠白名单 + 独立渲染 `Binary.MetadataWarning` + 真实 `daemon.recycle` 消息分类 + `RenderRepair` 无论 `rep.OK` 真假均巡检 `PostReport` 非良性态）并在 `doctor` 命令中接入 `RenderDoctor` / `RenderRepair`，严格保持原有退出码判定与 `--json` 分支不变。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths -run "TestSweepOrphans|TestInspectPathAndBinary" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run TestEnrichInspectStatus && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestRepair|TestDoctor" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestDoctor|TestCLI.*Doctor" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 3 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check doctor`、`--verbose`、`LANG=en_US.UTF-8 /tmp/agent-hud-check doctor`、`NO_COLOR=1 /tmp/agent-hud-check doctor`
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T05): render doctor and doctor --fix through unified CLI presenter"`

红转绿记录：

---

### 任务 6：接入全部生命周期与配置子命令 Presenter 并完成全链路验证

**交付与验证**：将剩余非 TUI、非 `--json` 命令（`path status|install|uninstall`、`init --detect|--apply`、`wire`、`unwire`、`sync`、`uninstall --plan|--apply`、`config inspect|apply|themes|undo|reset`）全部接入 `cliPresenter`，彻底清除残留 logfmt 输出，严格遵守双流输出、正向安全折叠白名单（`init --detect` 复用与 `doctor` 完全一致的严格宿主+`SkillStatus` 折叠条件，绝不折叠 `Inspect` 报错或独立 Agy `foreign_preserved` Skill）与脱敏契约（保留 Pi `WireResult.Command` 路径、不泄漏 `unwire` 第三方 `RestoredCommand`、区分 `config apply --dry-run` 与 `Changed=false`），保持 `config get`/`config schema`/`preview`/`inspect` 与全部 `--json` 契约零变动。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器` 全命令覆盖。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 4（`4. 生命周期与配置命令`：`lc_path_init`、`lc_wire_sync`、`lc_uninstall`、`lc_config`）；对应组件映射表行 3 与正向安全折叠白名单全部生命周期条目。

**文件**：
- 创建：`internal/adapter/inbound/cli/presenter_lifecycle.go`、`internal/adapter/inbound/cli/presenter_config.go`
- 修改：`internal/adapter/inbound/cli/{path_cmd,init_cmd,uninstall_cmd,config_lifecycle_cmd,cobra_commands}.go` 与 `internal/adapter/inbound/cli/sync.go`
- 测试：`internal/adapter/inbound/cli/presenter_lifecycle_test.go`（新建）

**接口**：
- 消费：T04 的 `cliPresenter`、T02 的 `cli.out.*`、既有 `port.ConfigPatchResult` / `port.ThemeCatalogReport` 等真实端口类型
- 产出：权威接口表中剩余 12 个 `Render*` 方法

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/presenter_lifecycle_test.go` 编写 `TestLifecycleAndConfigHumanOutputsMatchPresenterContract`：
  - `path status`/`install`/`uninstall`（含 `PathGuidance`、`ManualFollowups`、失败 `stderr` 脱敏，以及**与 `doctor`/`doctor --fix`/`update` 共用同一真实损坏 `.agent-hud-path-managed.json` 夹具的四端一致验证**：明确断言全部四个退出码与展示——`path status` 非阻塞 `MetadataWarning` 退 `0`、`doctor` 非阻塞 `MetadataWarning` 退 `0`、`doctor --fix` `path.symlink` 失败退 `1`、`update` 提交后附属失败告警退 `0`，且 `--json` 零新增键）；
  - `init --detect`（经真实 `JSONSettingsStore` 夹具验证：正常缺席 Pi（`SkillStatus="bundled_pi"`）与正常未检测宿主归入折叠组；**绝不折叠** `Detected=false` 但含 `Inspect` 错误、独立 Agy Skill `SkillStatus="foreign_preserved"`、损坏/不可读 `wire-state/agy.json` 的宿主及 `ForeignOwner` 冲突）与 `init --apply`（含 `PathResult.OK=false` 显式告警与 `SkillStatus="error"` 脱敏写入 `stderr`）；
  - `wire`（Claude 显示配置路径、Pi 显示经 `RedactPathSensitive` 脱敏的 `res.Command` 路径含尾随空格、`SkillStatus="error"` 脱敏写入 `stderr`）与 `unwire`（`RestoredBackup=true` 时仅展示恢复事实、**绝不输出**含敏感串的 `RestoredCommand`）；
  - `sync`（`--target all`、`--target quota` 缺失 Agy 显式状态、`--offline`）；
  - `uninstall --plan`（含 `BlockingReasons`、`RequiresConfirmPurge`、`ManualFollowups`）与 `--apply`（仅按正向白名单折叠良性 `skipped`，**始终展示** `ManualActionRequired=true`、`PreservedPaths`、`partial_foreign_preserved`、`blocked_by_prior_failure`、`manual_required`）；
  - `config inspect`、`config apply --dry-run`（明确标“未写入磁盘”）、`config apply` `Changed=false`（标无变更）、`config apply` `Changed=true`、`config themes`（展示真实 `ThemeCatalogReport` 模型色，不含 `capsule=true` logfmt）、`config undo`/`reset`；
  - 断言全部命令默认输出零残留 `action=`/`ok=true`/`exists=true`/`in_path=`/`capsule=true` logfmt、中英文均零原始 i18n key、非 TTY/`NO_COLOR=1` 零 `\x1b[`，且 `config get`/`config schema` 保持原始输出。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run TestLifecycleAndConfigHumanOutputsMatchPresenterContract`
  预期：断言失败，实际仍输出旧版 `path status: action=...`、`binary: stable=...`、`uninstall plan: ok=...`、`capsule=true` 等 logfmt 文本。

- [ ] **步骤 3：最小实现**

  实现 `internal/adapter/inbound/cli/presenter_lifecycle.go` 与 `internal/adapter/inbound/cli/presenter_config.go`，并在 `path_cmd.go`、`init_cmd.go`、`sync.go`、`uninstall_cmd.go`、`config_lifecycle_cmd.go`、`cobra_commands.go` 接入（使用真实端口类型 `port.ConfigPatchResult` 与 `port.ThemeCatalogReport`），保持全部既有退出码与 `--json` 分支零改动。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli && CGO_ENABLED=0 go test -count=1 ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：整个 `internal/adapter/inbound/cli` 测试包及快检在竞态与静态两种模式下全部通过。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 4 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check path status`、`init --detect`、`config inspect`、`config themes`、`uninstall --plan`
  - `LANG=en_US.UTF-8 /tmp/agent-hud-check path status`、`NO_COLOR=1 /tmp/agent-hud-check init --detect`
  验证完毕删除 `/tmp/agent-hud-check`。（全部任务完成后，由 `executing-plans` 在收尾阶段询问用户后执行头部「全量」回归命令。）

- [ ] **步骤 6：提交**

  `git commit -m "feat(T06): migrate lifecycle and config commands to unified CLI presenter"`

红转绿记录：

---

## 执行记录

（待执行时填写）
