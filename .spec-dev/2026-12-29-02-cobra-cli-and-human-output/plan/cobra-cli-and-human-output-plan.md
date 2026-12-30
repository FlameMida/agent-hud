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
- 底层文件系统 TOCTOU/崩溃恢复/多目标卸载隔离加固已独立拆分至 `.spec-dev/roadmaps/2026-12-30-01-deferred-storage-toctou-and-crash-recovery-hardening.md`，不在本计划修改范围。

**架构与关键取舍**：
- Agy 上下文修复独立作为 T01 交付真实端到端闭环（`domain/hud` + `agydb` + `transcript` + `cache/session_snapshot` + `app/{telemetry_eval,render_service,inspect_service}`），严守全链路强机器身份隔离、分级身份优先级、脱敏先行、缓存 v2 升版、深拷贝与离线三态重投影保真。
- CLI 改造按「语言探测、全链路 `auto` 对齐与 5 语词典（T02）→ 双层热路径直通 + 显式 Cobra 命令树与兼容/位置/终止式帮助防误写矩阵（T03）→ 双流统一 CLI Presenter、轻量 `update`/daemon/PATH/Skill 真值保真与 `update` 输出（T04）→ `doctor`/`doctor --fix`（T05）→ 其余生命周期/配置命令（T06）」推进，详见 spec「关键决策」与 ADR-0015。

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
| `internal/domain/hud` | `func IsRedactedOrEscapedModelID(raw string) bool`、`func CanonicalAgyModelFamily(raw string) string`、`func IsAgyModelCompatible(activeID, activeDisplay, candidateModel string) bool`、`func EvaluateAgyDBModelSwitched(rawActiveID, activeDisplay string, agyDB *AgyDBTelemetry) bool`、`func TranscriptConflictsWithAgyDB(rawActiveID, transcriptModel, dbRespModel string, dbRedacted bool) bool`、包内 `agyMachineAndDisplayCompatible(machineFam, dispFam string) bool`（共享 `CanonicalModelFamily` 保持不变） |
| `internal/domain/hud` | `state.go` 新增 `MetricRatio.UsedSource string` / `MetricRatio.TranscriptModelFamily string`（均 `json:"-"`）及 `CanonicalState.TranscriptContextUsed int64` / `TranscriptContextModel string` / `TranscriptContextEstimated bool`（均 `json:"-"`）；`context_budget.go` 新增 `ContextSourceEvidence.TranscriptUsed int64` / `TranscriptModelFamily string` / `ProvenanceVersion int`（均 `json:"-"`）与 `AgyDBTelemetry` `LastResponseModelFamily string`（`json:"lastResponseModelFamily,omitempty"`）/ `LastModelRedacted bool`（`json:"lastModelRedacted,omitempty"`，仅存于私有 `agydb` v2 缓存；`CanonicalState.AgyDB` 为 `json:"-"`）/ `PreEvaluatedSwitched *bool`（`json:"-"`，`CloneAgyDBTelemetry` 深拷贝） |
| `internal/adapter/outbound/storage/cache` | `storedSessionSnapshot`/`rawStoredSessionSnapshot`/`sessionHashPayload` 仅在磁盘信封持久化 `EvidenceProvenanceVersion`（`2`）、`EvidenceTranscriptUsed` 与脱敏规范后的 `EvidenceTranscriptModelFamily`，加载时还原至 `Evidence` 内存字段（零公开 `inspect --json` 变更） |
| `internal/adapter/outbound/collector/agydb` | `agyDBCacheSchemaVersion = 2`（先经 `layout.SanitizeExternalModelIdentifier` 脱敏再派生族与 `LastModelRedacted`） |
| `internal/adapter/outbound/collector/transcript` | `cursorTelemetryFieldsVersion = 2`（触发 `CandidateTelemetryMigration` 重建旧游标 `LatestContextModel`）；`applyAgyPlannerResponse` 在 `ctxUsed > 0` 时严格仅从当次 `rec.Model` 写 `cs.LatestContextModel`（无模型响应置 `""` 不继承 `cs.LatestModel`）；`(*CursorState).applyToState` 独立写入 `state.TranscriptContext*` 并经 `hud.IsAgyModelCompatible` 完整裁决表与宿主显式零守卫门控 |
| `internal/adapter/outbound/i18n` | `(t *EmbedTranslator) ResolveLocale`、`HasLocaleCatalog(tag string) bool` 与 `memoryOnlyTranslatorView.{ResolveLocale,HasLocaleCatalog}`（纯内存索引零磁盘访问；统一跳过空串、`"auto"`、`C`/`POSIX` 变体及无可用词典标签，含 `LANGUAGE` 与 `AGENT_HUD_SYSTEM_LOCALE`；`canonicalizeTag` 增 `zh-hant*`/`zh-hans*`） |
| `cmd/agent-hud` | `func shouldProbeOSLocale(args []string, env map[string]string) bool`（基于内置 5 语支持集的零磁盘 I/O 保守近似）、`func detectOSLocale() string`（Darwin 另含包内 `parseAppleLanguages(raw string) string` 与可注入探测函数） |
| `internal/port` | `UpdateReport.PostCommitWarnings []string`（`json:"-"`）；`PathConfigReport.MetadataWarning string`、`BinaryStatus.MetadataWarning string` 与 `HostWireStatus.WireStateError string`（均 `json:"-"`，零 `--json` Schema 变更） |
| `internal/adapter/inbound/daemon` | `Probe` 区分确认缺失（`ctx` 未取消且 `isEndpointMissing` 返 `(res, nil)`）、`StaleSocket` 与真实探测故障（填充 `res.Warning` 返 `(res, err)`）；`ShutdownIfOutdated` 为 5 类 `Action="skipped"` 补齐 `Reason`（`empty_socket_path`/`not_running`/`incomparable_version`/`up_to_date`/`newer_daemon_running`）并在 `dialErr != nil` 分支校验 `isEndpointMissing` 与 `daemon-live.lock`（非确认缺失或活跃/不可判定锁返 `Action="failed"`）；`waitForDaemonExit` 对 `daemon-start.lock` 与 `daemon-live.lock` 统一采用非活跃判定（缺失或 `LockDead` 为非活跃，`LockAlive` 与 `LockUnknown` 如畸形/不可读现存锁均保持未确认退出）并核验 `Probe` 无错（`pErr == nil && !chk.Running && !chk.StaleSocket`） |
| `internal/adapter/outbound/storage/paths` | `SweepReport.IncompleteDomains int`（锁争用/不可读/非法非缺失目录/删除失败递增，正常不存在目录不计入）；`InspectPath`/`InspectBinary` 填充 `MetadataWarning`；`repairManagedSymlink`（POSIX）先校验 `expected != nil` `isHex64(SHA256)`，再经 `os.Lstat(binDir)` 分离缺失（`not_managed`/`superseded`）与 `invalid_bin_dir`，紧接前置目录可访问性校验（`os.Open(binDir)` + `os.Lstat(binDir + string(os.PathSeparator) + ".")`）分离 `bin_dir_inaccessible`，预检与持锁两处分离 `corrupt_metadata`（`expected != nil` 持锁后保留 `VerifyStableBinaryIdentityLocked` `superseded` 短路） |
| `internal/adapter/outbound/storage/settings` | `enrichInspectStatus` 保留 `readWireStateReadOnly` 错误至 `WireStatePresent=true, WireStateDrift=true, WireStateError=err.Error()` 与 `StatusMessage`；`EnsureManagedSkillForUpdate` 在 `settingsPath`/`codexConfigPath` 与 `os.Lstat(sp)` 早退前只读分类 wire-state 与独立 Skill（返 `failed (corrupt_wire_state: ...)` 或 `skipped (foreign_preserved)`，零写盘）；`EnsureManagedPiPackageForUpdate` 在 `not_installed` 早退前校验 `readWireStateReadOnly("pi")` 返 `failed (corrupt_wire_state: ...)` |
| `internal/app` | `explicitEnvLocale(env map[string]string, tr port.Translator) string`（跳过空、`"auto"`、`C`/`POSIX` 占位及无可用词典标签）；`telemetry_eval.go` 提取 `filterRejectedAgyContext` 并同时先于 `CostResolver.EvaluateReadOnlyWithPolicy` 及全部 `ResolvePhysicalContextWindow` 调用剔除被拒 Agy 分子；`swr_coordinator.go` `cloneCanonicalState` 复制 `TranscriptContext*`；`render_service.go` `mergeCollectorResult` 对 Agy 跳过通用 `src.Context` 复制块仅合并校验后的 `src.TranscriptContext*`；`inspect_service.go` `buildRawContextFromEvidence` 四态表与离线双向 `PreEvaluatedSwitched`；`UpdateService` 保真 `PostCommitWarnings`、`runPostApply` Step 2/5 失败前缀与 `uninstall_in_progress`；`DoctorService.Diagnose` 保留 `Probe` 错误为脱敏 `DaemonCheck.Warning`；`OrphanSweepReport.IncompleteDomains` 与 `RepairService` 保留不完整清理、结构化 PATH 失败前缀、`st.WireStateError != ""` 损坏 wire-state 及未绑定/部分启用已绑定宿主 Skill 告警；`lifecycle_redact.go` 脱敏 `PostCommitWarnings` 与 `MetadataWarning` |
| `internal/adapter/inbound/cli` | `cobraRunConfig`、`newRootCmd`、`normalizeRootArgs`、`normalizeCompatFlags`、`strictHelpValue`、`wantsJSONEnvelope`、`resolveCLILocale`、`cliPresenter` 及全套 `Render*` 方法（`RenderUpdate`、`RenderDoctor`、`RenderRepair`、`RenderPath`、`RenderInitDetect`、`RenderInitApply`、`RenderWire`、`RenderUnwire`、`RenderSync`、`RenderUninstallPlan`、`RenderUninstallApply`、`RenderConfigInspect`、`RenderConfigApply`、`RenderConfigThemes`、`RenderConfigUndo`、`RenderConfigReset`） |

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 修复 Agy 分级模型匹配、缓存升版、脱敏与全链路/离线三态保真 | — | — | `IsRedactedOrEscapedModelID`/`CanonicalAgyModelFamily`/`IsAgyModelCompatible`/`EvaluateAgyDBModelSwitched`/`TranscriptConflictsWithAgyDB`、`AgyDBTelemetry` 3 新字段与 `CloneAgyDBTelemetry` 深拷贝、`agyDBCacheSchemaVersion=2`、`cursorTelemetryFieldsVersion=2`、`telemetry_eval`/`render_service`/`inspect_service` 全链路隔离与离线三态 |
| T02 扩展系统语言自动探测、全链路 `auto` 对齐与 5 语言 CLI 词典 | — | — | `ResolveLocale`（跳过 `"auto"`、`LANGUAGE`、`AGENT_HUD_SYSTEM_LOCALE`）、`explicitEnvLocale`（`InspectService`/`RenderService`）、`shouldProbeOSLocale`/`detectOSLocale`、全量 5 语 `cli.*` 词典 |
| T03 引入 Cobra v1.10.2 命令树、双层热路径直通与补全 | T02 | `ResolveLocale`、`cli.help.*`/`cli.flag.*`/`cli.err.*` | `cobraRunConfig`、`newRootCmd`、`normalizeRootArgs`/`normalizeCompatFlags`/`strictHelpValue`/`wantsJSONEnvelope`/`resolveCLILocale`、`completion` |
| T04 构建双流统一 CLI Presenter、轻量 `update`/daemon/PATH/Skill 真值保真与 `update` 输出 | T02, T03 | `newRootCmd`、`cobraRunConfig.Verbose`、`cli.out.update.*` | `daemon.Probe`/`ShutdownIfOutdated`/`waitForDaemonExit`、`repairManagedSymlink` 失败分类、`UpdateReport.PostCommitWarnings`、`UpdateService`、`EnsureManagedSkillForUpdate`/`EnsureManagedPiPackageForUpdate`、`cliPresenter`、`RenderUpdate` |
| T05 接入 `doctor` 与 `doctor --fix` 人类输出及探测/PATH/Sweeper/Skill 保真 | T04 | `cliPresenter`、`daemon.Probe`、`repairManagedSymlink`、`cli.out.doctor.*` | `InspectPath`/`InspectBinary` `MetadataWarning`、`SweepReport`/`OrphanSweepReport.IncompleteDomains`、`enrichInspectStatus`、`DoctorService.Diagnose`、`RepairService`、`RenderDoctor`、`RenderRepair` |
| T06 接入生命周期与配置子命令人类输出 | T04, T05 | `cliPresenter`、`cli.out.{path,init,wire,sync,uninstall,config}.*`、`PathConfigReport`/`BinaryStatus.MetadataWarning`、`enrichInspectStatus`、`RenderDoctor`/`RenderRepair` | 剩余 13 个 `Render*` 方法与全链路 5 语/`NO_COLOR`/脱敏验证 |

---

### 任务 1：修复 Agy 分级模型匹配、缓存升版、脱敏与全链路/离线三态保真

**交付与验证**：保留共享 `hud.CanonicalModelFamily` 与 `layout.SanitizeExternalModelIdentifier` 零变更；所有新增出处字段（`state.go` 中 `MetricRatio.UsedSource`/`TranscriptModelFamily`、`CanonicalState.TranscriptContext*`，`context_budget.go` 中 `ContextSourceEvidence.TranscriptUsed`/`TranscriptModelFamily`/`ProvenanceVersion`）均用 `json:"-"` 保持 `inspect --json` 公开 Schema 100% 兼容（零新增内部字段，按真实出处规范保留或省略既有 `omitempty` 字段，含实测 `0` token 时 `hasHostUsed=true` 与省略 `0` 值 `hostUsed` 共存），仅由磁盘缓存信封 `storedSessionSnapshot` 持久化；升版 `cursorTelemetryFieldsVersion = 2` 自动迁移旧游标补齐 `LatestContextModel`；在 `telemetry_eval.go` 提取并先行执行 `hud.EvaluateAgyDBModelSwitched` 与 `hud.TranscriptConflictsWithAgyDB`（先于 `ResolvePhysicalContextWindow`，覆盖 Render 与 Inspect 两轮对账）剔除被拒 transcript/legacy 分子；在 `render_service.go` `mergeCollectorResult` 对 Agy 跳过整个通用 `src.Context` 复制块，仅校验宿主显式零与当前 `dst.Model` 后合并 `src.TranscriptContext*`；升级 `agydb` 缓存至 `schemaVersion = 2` 并先脱敏后派生族；同步更新 `CloneAgyDBTelemetry` 深拷贝三态 `PreEvaluatedSwitched *bool`；`InspectService` 离线重投影对 `true`/`false` 两种快照均保真。对应 spec `MODIFIED Requirements / Agy 本地 DB 分级模型身份匹配、缓存升版、脱敏与全链路三源分子隔离（零公开 JSON 漂移）` 全部 2 个 Scenario。

**文件**：
- 修改：`internal/domain/hud/state.go`（`MetricRatio.UsedSource`/`TranscriptModelFamily`、`CanonicalState.TranscriptContextUsed`/`TranscriptContextModel`/`TranscriptContextEstimated`，均 `json:"-"`）
- 修改：`internal/domain/hud/context_budget.go`（`ContextSourceEvidence.TranscriptUsed`/`TranscriptModelFamily`/`ProvenanceVersion` 均 `json:"-"`、`IsRedactedOrEscapedModelID`、`CanonicalAgyModelFamily`、`agyMachineAndDisplayCompatible`、`IsAgyModelCompatible`、`EvaluateAgyDBModelSwitched`、`TranscriptConflictsWithAgyDB`、`AgyDBTelemetry`、`CloneAgyDBTelemetry`、`ReconcileContextBudget`）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（磁盘信封 `storedSessionSnapshot`/`rawStoredSessionSnapshot`/`sessionHashPayload` 持久化与还原 `EvidenceProvenanceVersion`/`EvidenceTranscriptUsed`/`EvidenceTranscriptModelFamily`）
- 修改：`internal/adapter/outbound/collector/transcript/cursor.go`（`cursorTelemetryFieldsVersion = 2`、`applyAgyPlannerResponse` 仅从当次 `rec.Model` 写 `LatestContextModel`，`(*CursorState).applyToState` 独立写入 `TranscriptContext*` 并按 `hud.IsAgyModelCompatible` 与宿主显式零守卫门控，保持直调 collector 与 `transcript/context_accuracy_test.go:26-52` 兼容）
- 修改：`internal/app/swr_coordinator.go`、`internal/app/export_test.go`（`cloneCanonicalState` 复制 `TranscriptContext*`；新增并发安全测试观测钩子 `onFreshHit`/`onStaleHit` 并在 `internal/app/export_test.go` 导出 `SetSWRHitObserverForTest` 供 `package app_test` 调用）
- 修改：`internal/app/render_service.go`（`mergeCollectorResult` 对 Agy 跳过整个通用 `src.Context` 复制块，严禁透传缓存 `Used`/`Limit`/`UsedPct`/`HasPct`/`PctSource`/`LimitSource`，仅校验宿主显式零与当前 `dst.Model` 后合并 `src.TranscriptContext*`）
- 修改：`internal/app/telemetry_eval.go`（提取 `filterRejectedAgyContext`，在 `EvaluateTelemetryReadOnly` 调用 `CostResolver.EvaluateReadOnlyWithPolicy` 之前及 `reconcileStateContextPure` 调用 `ResolvePhysicalContextWindow` 之前均先过滤被拒 transcript/legacy 分子；分离 `rawMachineID` 与 `lookupModelID`，向 `ActiveModelID` 仅传 `rawMachineID`，覆盖 Render 及 Inspect 两轮对账）
- 修改：`internal/adapter/outbound/collector/agydb/collector.go`（`agyDBCacheSchemaVersion = 2`、先脱敏后填充模型族与 `LastModelRedacted`）
- 修改：`internal/app/inspect_service.go`（Agy 禁止从 `ev.ModelID` 回填 `state.Model.ID`；`buildRawContextFromEvidence` 两处调用区分 `ProvenanceVersion >= 2` / `< 2`（`legacy_unverified`）与 `TranscriptUsed`，还原 `TranscriptModelFamily`，禁止提升 `ObservedUsed`；离线重投影对 `true`/`false` 均写入三态 `PreEvaluatedSwitched *bool`）
- 测试：`internal/domain/hud/context_budget_test.go`、`internal/adapter/outbound/collector/agydb/collector_test.go`、`internal/adapter/outbound/collector/transcript/context_accuracy_test.go`、`internal/adapter/outbound/collector/transcript/v2_transcript_test.go`、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`、`internal/adapter/outbound/host/claude/context_accuracy_t05_test.go`、`internal/app/agydb_integration_test.go`、`internal/app/inspect_context_diagnostics_test.go`

**接口**：
- 消费：无
- 产出：权威接口表中 `internal/domain/hud`、`internal/adapter/outbound/storage/cache`、`internal/adapter/outbound/collector/agydb` 与 `internal/adapter/outbound/collector/transcript` 全部条目

- [x] **步骤 1：准备最小可编译接口骨架并编写失败测试**

  先在 `internal/domain/hud/state.go` 添加 `MetricRatio.UsedSource`/`TranscriptModelFamily` 与 `CanonicalState.TranscriptContext*`（均 `json:"-"`），在 `internal/domain/hud/context_budget.go` 添加 `ContextSourceEvidence.TranscriptUsed`/`TranscriptModelFamily`/`ProvenanceVersion`（均 `json:"-"`）、`AgyDBTelemetry` 的 3 个新字段（`LastResponseModelFamily` 与 `LastModelRedacted` 带 `omitempty` 供私有 v2 缓存往返，`PreEvaluatedSwitched *bool` 标 `json:"-"`）及沿用旧行为的最小桩函数（`IsRedactedOrEscapedModelID` 暂返 `false`、`CanonicalAgyModelFamily` 暂转发 `CanonicalModelFamily`、`IsAgyModelCompatible` 暂返 `true`、`EvaluateAgyDBModelSwitched` 暂返 `false`、`TranscriptConflictsWithAgyDB` 暂返 `false`），并在 `internal/app/swr_coordinator.go` 与 `internal/app/export_test.go` 添加并发安全的测试观测钩子（`onFreshHit`/`onStaleHit` 及 `SetSWRHitObserverForTest`），使 `package app_test` 全部新增测试直接编译并通过断言验证真实行为红态：
  1. `internal/domain/hud/context_budget_test.go` 新增 `TestAgyTieredModelMatchSuffixNormalizationAndClone`：
     - 表驱动测试 `CanonicalAgyModelFamily`：`gemini-4-neon-xhigh` → `gemini-4-neon`、`model-20261229-xhigh` → `model`、`model-xhigh-20261229` → `model`、`claude-sonnet-4-5` → `claude-sonnet-4-5`、`gemini-2.5-flash` → `gemini-2-5-flash`、`custom-fast` → `custom-fast`、`custom-none` → `custom-none`、`redacted-model-0123456789ab` → `""`、`redacted-model-0123456789ab/gemini-2.5-pro` → `""`、`ext-model-0123456789ab/gemini-2.5-pro` → `""`；断言共享 `CanonicalModelFamily("custom-model-fast") != CanonicalModelFamily("custom-model")`；验证 `CloneAgyDBTelemetry` 对 `PreEvaluatedSwitched` 的 `nil`/`true`/`false` 三态深拷贝且修改副本不影响原对象。
     - 正例 4 变体（① `ActiveModelID="gemini-4-neon-xhigh"` + `LastResponseModelFamily="gemini-4-neon"`；② `ActiveModelID="gemini-4-neon-xhigh"` + `LastResponseModelFamily=""` + `LastModelFamily="gemini-neon"`；③ `ActiveModelID="model-20261229-xhigh"` + `LastResponseModelFamily="model"`；④ `ActiveModelID=""` + `ActiveModelDisplay="Gemini Neon (XHigh)"` + `LastModelFamily="gemini-neon"`）→ 均得 `AgyDBModelSwitched=false, ReconcileState="authoritative", HasLimit=true, Limit=512000, Used=479601`，且 `ActiveModelID=""` 时 `d.Evidence.ModelID == ""`。
     - 反例 **8 场景完整矩阵**（同展示名不同版本 ID：`ActiveModelID="gemini-5-neon-xhigh"`, `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `LastResponseModelFamily="gemini-4-neon"`, `LastModelFamily="gemini-neon"`）：
       1. `autoCompact` + 无 override + `HasHostUsedPct=true, HostUsedPct=61, UsedUnknown=true` → `AgyDBModelSwitched=true, ReconcileState="stdin_pct_only", HasLimit=false`；
       2. `autoCompact` + 无 override + `HasHostUsedPct=false, UsedUnknown=true` → `AgyDBModelSwitched=true, ReconcileState="degraded", HasLimit=false`；
       3. `autoCompact` + pricing override（`PhysicalLimit=300000, PhysicalLimitSource="override"`）+ 可信宿主分子（`HasHostUsed=true, Used=120000, UsedUnknown=false`）→ `AgyDBModelSwitched=true, ReconcileState="override", EffectiveLimitSource="override", Limit=300000`；
       4. `autoCompact` + pricing override（`PhysicalLimit=300000, PhysicalLimitSource="override"`）+ 无可信分子（`HasHostUsed=false, UsedUnknown=true, HasHostUsedPct=true, HostUsedPct=30`）→ `AgyDBModelSwitched=true, ReconcileState="stdin_pct_only", EffectiveLimitSource="override"`；
       5. `autoCompact` + `AgyOverrideRaw="400000"` + 可信宿主分子（`HasHostUsed=true, Used=120000, UsedUnknown=false`）→ `AgyDBModelSwitched=true, ReconcileState="authoritative", EffectiveLimitSource="agy_override", Limit=400000`；
       6. `autoCompact` + `AgyOverrideRaw="400000"` + 无可信分子（`HasHostUsed=false, UsedUnknown=true, HasHostUsedPct=true, HostUsedPct=30`）→ `AgyDBModelSwitched=true, ReconcileState="stdin_pct_only", EffectiveLimitSource="agy_override"`；
       7. `physical` + `PhysicalLimit=1048576, PhysicalLimitSource="host"` + 可信宿主分子（`HasHostUsed=true, Used=200000, UsedUnknown=false`）→ `AgyDBModelSwitched=true, ReconcileState="physical_mode", Limit=1048576`；
       8. `physical` + `PhysicalLimit=1048576, PhysicalLimitSource="host"` + 无可信分子（`HasHostUsed=false, UsedUnknown=true, HasHostUsedPct=true`）→ `AgyDBModelSwitched=true, ReconcileState="degraded", Limit=1048576, HasPct=false`。
     - 反例 `@v` 版本截尾冲突、普通模型滞后展示名跨族反例、Orchestrator 展示名滞后与 `IsAgyModelCompatible` 完整五类裁决表（空 `candidateModel`、脱敏 ID、Tier 1 精确匹配、Tier 2 展示名回退、全空 fail-closed）。
  2. `internal/adapter/outbound/collector/agydb/collector_test.go` 新增 `TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields`：
     - 预置 `schemaVersion: 1` 缓存 → 触发重扫并落盘 `schemaVersion: 2`，并分设两组独立 v2 缓存二次命中往返夹具（均断言零 B-tree 读页与 `PreEvaluatedSwitched == nil`）：(i) 正常模型夹具断言 `LastResponseModelFamily == "gemini-4-neon"` 与 `LastModelRedacted == false` 往返保留；(ii) 脱敏模型夹具断言 `LastModelRedacted == true` 与 `LastResponseModelFamily == ""` 往返保留；
     - 注入 `DisplayName="sk-secret123456"`、`ResponseModel="https://user:pass@host/sk-secret123456"` 与 `ResponseModel="gemini-2.5-pro@v1.2"` → 断言落盘缓存 JSON 与 `Telemetry` 零含敏感串且 `LastModelRedacted == true`、`LastResponseModelFamily == ""`。
  3. `internal/adapter/outbound/collector/transcript/v2_transcript_test.go` 迁移 `TestAgyTranscriptCliPathCorrectionPlannerResponseAndTraversalGuard`：① 将既有 BYOM 正例活跃机器身份对齐为匹配 planner 响应的 `st.Model.ID = "MODEL_GOOGLE_GEMINI_INTERNAL_BYOM"`（`hud.DefaultContextWindow` 映射 `1_000_000`），保留 `-cli` 路径修正、`Context.Used == 40201`、`Limit == 1_000_000`、`UsedPct == 4.0`、`BillingMode == "api"` 与 `session_id="../../etc/passwd"` 路径穿越守卫断言；② 新增跨模型族不匹配子用例（活跃 `st.Model.ID = "magpie/google/models/gemini-4-neon"` 对比 planner `"MODEL_GOOGLE_GEMINI_INTERNAL_BYOM"`），断言拒绝回填上下文（`Context.Used == 0, HasPct == false`）且独立保留 BYOM 计费检测（`BillingMode == "api", Quotas == nil`）；`internal/adapter/outbound/host/claude/context_accuracy_t05_test.go` 新增 `TestClaudeAutoCompactLookupDoesNotMergeFastSuffixModel`：在完整 Claude normalizer 路径下验证 `modelSettings["custom-model"]` 绝不误命中 `"custom-model-fast"`。
  4. `internal/app/agydb_integration_test.go` 新增 `TestAgyRenderAndLiveInspectEndToEndModelMatching`：
     - (a) 完整 `RenderService.Render`：`model={"id":"gemini-4-neon-xhigh","display_name":"Gemini Neon (XHigh)"}` 与缺失 ID `model={"id":"","display_name":"Gemini Neon (XHigh)"}` 配合 DB `DisplayName="Gemini Neon (XHigh)"`、`ResponseModel="gemini-4-neon"`、`CtxUsed=479601`、`CtxMax=512000`，均输出 `94%` 与 `479.6k/512k`；
     - (b) 缺失 ID Render → 持久化 `SessionSnapshot`（`479601/512000`，含旧快照 `ev.ModelID="Gemini Neon (XHigh)"` 变体）→ 修改实时 DB 分子为 `491234/512000` → 实时 `InspectService.Inspect`：断言实时采集器被精确调用 1 次、`AgyDBModelSwitched == false`、`State.Context.Used == 491234`、`State.Context.Limit == 512000`、`ReconcileState == "authoritative"`；
     - (c) 实时 Inspect 三源分子出处隔离、旧快照/旧游标升级、SWR 全量上下文隔离与公开 JSON Schema 兼容回归：
       - (c1)–(c3)：Render 仅提供 `used_percentage=93.8` 无 `used_tokens`，分别构造仅匹配 DB、含旧模型 transcript `250283`（另附 `telemetryFieldsVersion=1` 缺 `latestContextModel` 的真实旧磁盘游标验证自动迁移重扫）+ 匹配 DB、含同模型 transcript `250283` + 匹配 DB；随后实时 DB 切为 `ResponseModel="claude-opus-4-6"`，验证 pricing override / Agy override / `provisional 512000` vs 更小 `catalog 200000` 物理窗口收敛与 `50%` Agy 百分比覆写 `100000` / `physical` 及 `CatalogRawLimit` 二次对账均输出 `stdin_pct_only` / `degraded`、`Used == 0`、`ObservedUsed == 0`，并同步断言 `EvaluateTelemetryReadOnly` 返回的 `res.CostCandidate.ContextLimit` / `ResolvedContextPct` 与最终 `ContextDiagnostics` 一致未受被拒旧分子污染；递归校验 `json.Marshal(inspectReport)` 仅含既定允许公开字段（零暴露内部出处字段）并按出处分别断言可选键，同时磁盘快照文件持久化 `evidenceProvenanceVersion=2`；
       - (c4) 旧版未验证快照升级回归（附合法 `PrivacyPolicy` 与 `AgyConvRootDigest` 真实穿过实时隐私门控，无 `evidenceProvenanceVersion`）：遇 DB 切为 `claude-opus-4-6` 时 fail-closed（`PhysicalLimit==200000, PhysicalLimitSource=="catalog"`、`50%` Agy 覆写 `EffectiveLimit==100000`、`Used == 0`、`ObservedUsed == 0`），无 DB 切换时仍兼容旧版 `agy-repro`；
       - (c5) 真实 `SWRCoordinator` 连续渲染全量上下文隔离回归（确定性时钟推进 `< 1s` + 并发安全 `SWRCoordinator` 新鲜/陈旧命中观测器 + 采集器计数器，断言每组 `collectCalls == 1 && freshHits["transcript"] == 1 && staleHits["transcript"] == 0`）：覆盖 ① 模型 A → 模型 B 不泄漏旧百分比/物理窗口/transcript；② 显式 stdin → 缺失 stdin 不泄漏旧分子；③ 当前显式宿主零对抗缓存 transcript；④ 当前显式非零 stdin 对抗缓存 transcript；
       - (c5b) 无 DB 下模型切换后紧接无模型 planner 响应回归（Turn 1 `claude-opus-4-6` → Turn 2 `rec.Model=""` `250283`）：验证 `cs.LatestContextModel == ""` 且 `applyToState`/`mergeCollectorResult` 均拒收该未归属分子；
       - (c5c)–(c5d) 缺失活跃机器 ID 时 transcript `gemini-4-neon` vs DB `gemini-5-neon` 强机器版本冲突全链路与磁盘还原跃迁回归（先经匹配 v4 实时 Inspect 正向对照确认实时 DB 采集且消费兼容还原分子 `Used == 250283`，再仅将实时 DB 切为 `gemini-5-neon` 叠加 `dbUsed==0` 与 `dbUsed==100000` 及不同实时目录上限触发二次 `CatalogRawLimit` 对账，验证 `TranscriptConflictsWithAgyDB` 独立拒收 `250283` 且不阻断 `provisional 512k → catalog 200k` 收敛）；
     - (d) 同展示名不同版本 ID（`gemini-5-neon-xhigh` vs DB `gemini-4-neon`）与 `@v` 冲突均降级为纯 `%`（不含 `/512k`）。
  5. `internal/app/inspect_context_diagnostics_test.go` 新增 `TestInspectOfflineReprojectionPreservesBothAgySwitchedStatesAndCodexBoundary`：
     - 经公开 `InspectService.Inspect` 验证普通模型离线快照在 `autoCompact ↔ physical` 重投影下同时保真 `AgyDBModelSwitched=false`（`479601/512000 ↔ 479601/1048576`）与 `AgyDBModelSwitched=true`（全程保留 `AgyDBAvailable=true, AgyDBModelSwitched=true`）；
     - 验证 Codex 快照 `custom-model` 遇实时 rollout `custom-model-fast` 时拒绝替换。

- [x] **步骤 2：确认有效红**

  先确认 `command -v sqlite3` 可用，再分别独立运行四包目标测试并确认均为行为断言失败（零编译错误、零 `--- SKIP:`）：
  1. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/domain/hud -run TestAgyTieredModelMatchSuffixNormalizationAndClone`
  2. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields`
  3. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/collector/transcript -run TestAgyTranscriptCliPathCorrectionPlannerResponseAndTraversalGuard`
  4. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestAgyRenderAndLiveInspectEndToEndModelMatching|TestInspectOfflineReprojectionPreservesBothAgySwitchedStatesAndCodexBoundary"`
  预期：四包均顺利编译并分别在目标行为断言失败。

- [x] **步骤 3：最小实现**

  1. `internal/domain/hud/state.go` 与 `internal/domain/hud/context_budget.go`：保持 `CanonicalModelFamily` 原样不动，所有新增出处字段（含 `TranscriptModelFamily`）均标注 `json:"-"`；实现 `IsRedactedOrEscapedModelID`、`CanonicalAgyModelFamily`、`agyMachineAndDisplayCompatible`、`IsAgyModelCompatible`、`EvaluateAgyDBModelSwitched`、`TranscriptConflictsWithAgyDB`、`CloneAgyDBTelemetry` 深拷贝 `PreEvaluatedSwitched`；按 spec 五步分级规则更新 `ReconcileContextBudget`（复用 `EvaluateAgyDBModelSwitched` 与 `TranscriptConflictsWithAgyDB`；`diag.Evidence.ProvenanceVersion = 2` 并记录规范 `Evidence.TranscriptModelFamily`；Agy 判切换或跨源强机器族冲突即拒绝消费 `UsedSource=="transcript"` 或 `"legacy_unverified"` 并清零 `used`/`hasUsed` 且不回填至 `diag.ObservedUsed`）。
  2. `internal/adapter/outbound/storage/cache/session_snapshot.go`：仅在磁盘信封 `storedSessionSnapshot`/`rawStoredSessionSnapshot`/`sessionHashPayload` 持久化与还原 `EvidenceProvenanceVersion`/`EvidenceTranscriptUsed`/`EvidenceTranscriptModelFamily`。
  3. `internal/adapter/outbound/collector/transcript/cursor.go`、`internal/app/swr_coordinator.go` 与 `internal/app/render_service.go`：升 `cursorTelemetryFieldsVersion = 2`、`applyAgyPlannerResponse` 在 `ctxUsed > 0` 时严格仅从当次 `rec.Model` 写 `cs.LatestContextModel`（无模型响应显式置 `""` 不继承 `cs.LatestModel`）、`(*CursorState).applyToState` 独立写 `state.TranscriptContext*`（直调 collector 保持兼容与显式零守卫并按 `IsAgyModelCompatible` 门控）；`cloneCanonicalState` 复制 `TranscriptContext*`；`mergeCollectorResult` 对 Agy 跳过整个通用 `src.Context` 复制块，仅在校验宿主显式零与当前 `dst.Model` 经 `IsAgyModelCompatible` 通过后合并 `src.TranscriptContext*` 设 `UsedSource="transcript"` 与规范 `TranscriptModelFamily`。
  4. `internal/app/telemetry_eval.go`：提取共用过滤辅助 `filterRejectedAgyContext`，在 `EvaluateTelemetryReadOnly` 调用 `deps.CostResolver.EvaluateReadOnlyWithPolicy` 之前先过滤被拒 transcript/legacy 分子并写回 `state.Context`；在 `reconcileStateContextPure` 分离 `rawMachineID` 与 `lookupModelID`，向 `hud.ContextReconcileInput.ActiveModelID` 仅传 `rawMachineID`，并在调用 `ResolvePhysicalContextWindow` 前同样执行 `filterRejectedAgyContext`（覆盖 Render、实时 Inspect 与 `CatalogRawLimit` 两轮对账）。
  5. `internal/adapter/outbound/collector/agydb/collector.go`：升 `agyDBCacheSchemaVersion = 2`；先经 `layout.SanitizeExternalModelIdentifier` 脱敏 `latest.DisplayName` 与 `latest.ResponseModel`，再填充 `LastModelName`、`LastModelFamily`、`LastResponseModelFamily`、`LastModelRedacted`。
  6. `internal/app/inspect_service.go`：`reconstructStateFromEvidence` 对 `strings.EqualFold(state.HostID, "agy")` 跳过 `ev.ModelID → state.Model.ID` 回填；`buildRawContextFromEvidence(hostID, ...)` 两处调用对 Agy 严禁提升 `ev.ObservedUsed` 并按四态表设置 `HasHostUsed`/`UsedUnknown` 与 `TranscriptModelFamily`；离线重投影对 `true`/`false` 均写入三态 `PreEvaluatedSwitched *bool`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`command -v sqlite3 && CGO_ENABLED=1 go test -race -count=1 -v ./internal/domain/hud -run "TestAgyTieredModelMatchSuffixNormalizationAndClone|TestReconcileContextBudgetUnifiedPrecedenceAllFourHosts" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/collector/transcript && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/cache -run TestSessionSnapshot && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/host/claude -run TestClaudeAutoCompactLookupDoesNotMergeFastSuffixModel && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestAgyRenderAndLiveInspectEndToEndModelMatching|TestInspectOfflineReprojectionPreservesBothAgySwitchedStatesAndCodexBoundary|TestAgyLiveRealTranscriptOverridesHostCompactionPctAndFallbackShowsPctOnly" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，核对 `-v` 输出中所有目标测试零 `--- SKIP:`。

- [x] **步骤 5：提交**

  `git commit -m "fix(T01): isolate Agy machine ID end-to-end, add cache v2 sanitization and tri-state offline reprojection"`

红转绿记录：
- 路径：先行红绿（`sqlite3` 可用，零 `SKIP`）。
- 有效红：`hud`（`TestAgyTieredModelMatchSuffixNormalizationAndClone` 9 失败：后缀未剥离/脱敏未返回空/`PreEvaluatedSwitched` 指针共享/正例误判切换）、`agydb`（`TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields` 6 失败：v1 缓存未淘汰、敏感与 `@v` 模型未置 `LastModelRedacted`）、`transcript`（`TestAgyTranscriptCliPathCorrectionPlannerResponseAndTraversalGuard` 跨模型族回填未拦截）、`app`（`TestAgyRenderAndLiveInspectEndToEndModelMatching` 与 `TestInspectOfflineReprojectionPreservesBothAgySwitchedStatesAndCodexBoundary` 21 失败：Render 降级纯 `%`、缺 v2 信封、旧快照/SWR/无模型响应/v4-v5 冲突隔离与离线 `switched=true` 保真均断言失败）。
- 转绿：全部 6 包目标测试（134 用例，`-race`）与 `go vet ./...`、`TestASTArchitectureBoundaries` 全通过，`-v` 核验零 `SKIP`。

---

### 任务 2：扩展系统语言自动探测、全链路 `auto` 对齐与 5 语言 CLI 帮助/输出词典

**交付与验证**：将空串与大小写不敏感 `"auto"` 在全链路（`shouldProbeOSLocale`、`ResolveLocale`、`InspectService`、`RenderService` 正常/`RenderFallback`/配置重载）统一视为未指定语言；扩展 `i18n.ResolveLocale` 与 `memoryOnlyTranslatorView.ResolveLocale`（纯内存索引判定，零磁盘读取）跳过 env 中的 `"auto"`、支持 `LANGUAGE` 冒号列表（跳过 `C`/`POSIX` 及其 `.UTF-8` 变体，命中首个可用词典）、`zh-hant*`/`zh-hans*` 规范化与 `AGENT_HUD_SYSTEM_LOCALE` 兜底；在 `cmd/agent-hud/` 实现跨平台 OS 语言探测；在 5 份内置词库补齐全部 `cli.*` 键并 100% 键一致。对应 spec `ADDED Requirements / 首次启用按系统语言自动识别全量 5 语言 CLI 文本` 词典、服务与探测层。

**文件**：
- 创建：`cmd/agent-hud/locale_windows.go`（`//go:build windows`）、`cmd/agent-hud/locale_darwin.go`（`//go:build darwin`）、`cmd/agent-hud/locale_other.go`（`//go:build !darwin && !windows`）
- 修改：`cmd/agent-hud/main.go`（经 `shouldProbeOSLocale` 门控按需注入 `AGENT_HUD_SYSTEM_LOCALE`）
- 修改：`internal/adapter/outbound/i18n/translator.go`（`ResolveLocale`、`HasLocaleCatalog`、`memoryOnlyTranslatorView.{ResolveLocale,HasLocaleCatalog}`、`canonicalizeTag`）
- 修改：`internal/app/inspect_service.go`、`internal/app/render_service.go`（共享 `explicitEnvLocale(env, tr)` 跳过空、`"auto"`、`C`/`POSIX` 占位及无可用词典标签，覆盖 Inspect 含无 Translator 回退循环、正常 Render、`RenderFallback` 与配置重载路径）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（补齐 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 全量 5 语词条）
- 测试：`internal/adapter/outbound/i18n/translator_test.go`、`internal/app/render_service_test.go`、`cmd/agent-hud/main_test.go`、`cmd/agent-hud/locale_darwin_test.go`（`//go:build darwin`）

**接口**：
- 消费：无
- 产出：权威接口表中 `internal/adapter/outbound/i18n`、`internal/app`（`explicitEnvLocale`）与 `cmd/agent-hud` 全部条目

- [x] **步骤 1：写失败测试**

  先放 `cmd/agent-hud` 最小可编译桩（`main.go` 中 `shouldProbeOSLocale` 初始恒返 `false`、`locale_{darwin,windows,other}.go` 中 `detectOSLocale` 与 Darwin `parseAppleLanguages` 初始恒返 `""`，零业务实现），再编写以下行为红测：
  1. `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestResolveLocaleAutoEnvLanguageListTraditionalChineseAndSystemFallback`：
     - `AGENT_HUD_LOCALE="auto"` + `LANG="ja_JP.UTF-8"` → `"ja"`；
     - `AGENT_HUD_LOCALE="auto"` + `AGENT_HUD_SYSTEM_LOCALE="zh-CN"`（无 POSIX 变量）→ `"zh-CN"`；
     - `LC_ALL="C.UTF-8"` + `LANG="zz_ZZ.UTF-8"` + `LANGUAGE="ja_JP"` → `"ja"`（穿透 POSIX 占位与无词典标签，不提前退回 `"en"` 或无词典 `"zz-ZZ"`）；
     - `LANGUAGE="zh_TW:zh_CN:en"` → `"zh-TW"`、`LANGUAGE=":auto:C:C.UTF-8:POSIX.UTF-8:ja_JP.UTF-8:en"` → `"ja"`、`LANGUAGE="zz_ZZ:ko_KR.UTF-8"` → `"ko"`；有自定义 `pt-BR.json` 时 `LANGUAGE="pt_BR:zh_CN"` → `"pt-BR"`，且 `LANG="pt_BR.UTF-8"` + `AGENT_HUD_SYSTEM_LOCALE="zh-CN"` 共存时优先 `"pt-BR"`；
     - 无盘 `MemoryOnlyView().ResolveLocale` 验证：注入被调用即 `t.Fatal` 的 `readFile` 钩子 + 自定义词典目录，传入 `LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8", LANGUAGE="ja_JP"`，断言返回 `"ja"` 且零磁盘文件读取；
     - `AGENT_HUD_SYSTEM_LOCALE="zh-Hant-HK"` → `"zh-TW"`、`AGENT_HUD_SYSTEM_LOCALE="zh-Hans-SG"` → `"zh-CN"`、`LANG="ja_JP.UTF-8"` + `AGENT_HUD_SYSTEM_LOCALE="zh-CN"` → `"ja"`、空 `env` → `"en"`。
  2. `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestFiveLanguageCLICatalogKeyParityAndNonEmpty`：验证 5 语 `locales/*.json` 均含全部必需 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 键且非空，并 100% 键一致。
  3. `internal/app/render_service_test.go` 新增 `TestAgentHUDLocaleAutoDoesNotOverrideConfiguredLocaleAcrossServices`（6 子用例）：
     - (a) 正常 `RenderService.Render` + 带 Translator `InspectService.Inspect`：配置 `locale="ko"` + `AGENT_HUD_LOCALE="auto", LANG="ja_JP.UTF-8"` → 均生效 `"ko"`；
     - (b) 无 Translator `InspectService`（`tr == nil`）回退循环：① 配置 `locale="ko"` + `AGENT_HUD_LOCALE="auto", LANG="ja_JP.UTF-8"` → `"ko"`；② 配置 `locale="auto"` + `AGENT_HUD_LOCALE="auto", LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8", LANGUAGE="ja_JP"` → `"ja"`；
     - (c) 预热 `RenderFallback`：先正常 `Render` 缓存 `locale="ko"`，再以 `AGENT_HUD_LOCALE="auto", LC_ALL="en_US.UTF-8"` 调用 `RenderFallback` → 保持 `"ko"`；
     - (d) 冷启动无盘 `RenderFallback`：`AGENT_HUD_LOCALE="auto", LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8", LANGUAGE="ja_JP"` → 零磁盘读取且穿透返回 `"ja"`；
     - (e) 渲染中配置重载：经 `SetTestAfterCollectHook` 将磁盘配置由 `ja` 改为 `ko`，env 含 `AGENT_HUD_LOCALE="auto", LC_ALL="en_US.UTF-8"` → 验证重载分支真实执行且最终渲染帧使用 `"ko"`；
     - (f) 占位与无词典 `AGENT_HUD_LOCALE` 穿透回归：配置 `locale="ko"` + `LANG="ja_JP.UTF-8"`，分别置 `AGENT_HUD_LOCALE="C.UTF-8"` 与 `AGENT_HUD_LOCALE="zz_ZZ.UTF-8"`，验证正常 Render、预热 `RenderFallback`、带 Translator Inspect 与无 Translator Inspect 回退循环均跳过占位/无词典覆盖并稳定选中 `"ko"`（而自定义外部词典 `pt-BR.json` 配 `AGENT_HUD_LOCALE="pt-BR"` 正常生效 `"pt-BR"`）。
  4. `cmd/agent-hud/main_test.go` 新增 `TestShouldProbeOSLocaleGatesHotPathVersionAndAutoEnv`：验证 `shouldProbeOSLocale` 对 `render`/`hook`/`daemon`/`mcp`、精确 1 参 `-v`/`--version`/`version`、以及已存在任意内置非 POSIX 标签（含 `LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8", LANGUAGE="ja_JP"`）返回 `false`；`AGENT_HUD_LOCALE="auto"`、仅有 `LC_ALL="C.UTF-8", LANG="zz_ZZ.UTF-8"`、仅外部自定义标签（`LANG="pt_BR.UTF-8"`）、或 `["--help"]` / `[]` 且 env 为空时返回 `true`。
  5. `cmd/agent-hud/locale_darwin_test.go` 新增 `TestParseAppleLanguagesAndTimeoutFallback`：测试多行 plist 数组 `(\n    "zh-Hans-CN",\n    "en-US"\n)`、带引号/无引号、空串、畸形输出与超时回退 `""`。

- [x] **步骤 2：确认有效红**

  分别运行三包测试确认行为断言失败（零编译错误）：
  1. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/i18n -run "TestResolveLocaleAutoEnvLanguageListTraditionalChineseAndSystemFallback|TestFiveLanguageCLICatalogKeyParityAndNonEmpty"`
  2. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestAgentHUDLocaleAutoDoesNotOverrideConfiguredLocaleAcrossServices`
  3. `CGO_ENABLED=1 go test -race -count=1 -v ./cmd/agent-hud -run "TestShouldProbeOSLocaleGatesHotPathVersionAndAutoEnv|TestParseAppleLanguagesAndTimeoutFallback"`
  预期：三包均顺利编译并在目标行为断言失败。

- [x] **步骤 3：最小实现**

  1. `internal/adapter/outbound/i18n/translator.go`：`canonicalizeTag` 新增 `zh-hant*` → `"zh-TW"` 与 `zh-hans*` → `"zh-CN"`；新增纯内存零磁盘 I/O 方法 `HasLocaleCatalog(tag string) bool`（`EmbedTranslator` 仅查构造期内存键表 `embeddedFiles`/`customFiles`，`memoryOnlyTranslatorView` 仅查 `embeddedFiles` 与已加载内存快照，均跳过空、`"auto"` 与 `C`/`POSIX` 占位）；按统一候选策略遍历 `LC_ALL` → `LC_MESSAGES` → `LANG` → `LANGUAGE`（冒号列表）→ `AGENT_HUD_SYSTEM_LOCALE`，跳过空串、`"auto"`、`C`/`POSIX` 变体及无可用词典的未知标签，最后回退 `"en"`（保持 `ResolveLocale(configured, env)` 对显式 `configured` 优先顺序不变）。
  2. `internal/app/inspect_service.go` 与 `internal/app/render_service.go`：共用 `explicitEnvLocale(env, tr)` 跳过空串、`"auto"`、`C`/`POSIX` 占位及无可用词典标签（通过可选 `HasLocaleCatalog(string) bool` 或无 Translator 时的内置 5 语支持集判定，覆盖有 Translator Inspect、无 Translator Inspect、正常 Render、`RenderFallback` 与配置重载路径），并同步更新 `InspectService.resolveLocaleTag` 的无 Translator 回退循环采用同一候选策略（跳过 `"auto"`/`C`/`POSIX`/无词典标签，支持 `LANGUAGE` 与 `AGENT_HUD_SYSTEM_LOCALE`）。
  3. 新建 `cmd/agent-hud/locale_windows.go`（`kernel32.GetUserDefaultLocaleName`，校验返回长度 `n > 1` 解码 `buf[:n-1]`）、`cmd/agent-hud/locale_darwin.go`（可注入 runner + 固定 `/usr/bin/defaults` + 150ms 超时 + `parseAppleLanguages`）、`cmd/agent-hud/locale_other.go`（`//go:build !darwin && !windows` 返回 `""`），在 `main.go` 经 `shouldProbeOSLocale` 门控后按需注入 `env["AGENT_HUD_SYSTEM_LOCALE"]`。
  4. 5 份 `locales/*.json` 补齐全部 `cli.*` 键。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/i18n ./cmd/agent-hud && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestAgentHUDLocaleAutoDoesNotOverrideConfiguredLocaleAcrossServices && GOOS=windows CGO_ENABLED=0 go test -c -o /dev/null ./cmd/agent-hud && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T02): align auto locale detection across services, add OS locale fallback and 5-locale CLI catalogs"`

红转绿记录：
- 路径：先行红绿。
- 有效红：`i18n`（12 失败：`AGENT_HUD_LOCALE=auto` 原样返回 `"auto"`、`LANGUAGE`/`AGENT_HUD_SYSTEM_LOCALE`/`zh-Hant-HK` 未支持、缺少全量 `cli.*` 键）、`app`（7 失败：`RenderService`/`RenderFallback`/重载/`InspectService` 被 `AGENT_HUD_LOCALE=auto|C.UTF-8|zz_ZZ.UTF-8` 覆盖）、`cmd/agent-hud`（8 失败：`shouldProbeOSLocale` 与 `parseAppleLanguages`/`detectOSLocale` 桩返假/空）。
- 转绿：`i18n`、`cmd/agent-hud`、`app` 目标竞态测试（53 用例）、`GOOS=windows CGO_ENABLED=0` 交叉编译、`go vet ./...` 与 `TestASTArchitectureBoundaries` 全通过。

---

### 任务 3：引入 Cobra v1.10.2 命令树、双层热路径直通、兼容/位置/终止式帮助防误写矩阵与补全

**交付与验证**：显式引入 `github.com/spf13/cobra v1.10.2` 与 `github.com/spf13/pflag v1.1.0`，以零 `init()` 显式构造函数搭建分组命令树；`cli.Run` 与 `Runner.Run` 双层直通热路径与精确 1 参版本入口（零 Cobra 构造）；实现 `-p`/`--popup` 预规范化、旧单横杠长参数 token 感知兼容（遇 `--` 停且跳过取值型参数值）、穷举根前缀守卫、`config`/`path` 严格子命令位置与终止式帮助防误写守卫、双层帮助取消与 `-test.*` 拦截（含 `strictHelpValue`）、`--set`/`--unset` `StringArrayVar`、全量 `cmd.Flags().Changed(...)`、`SetHelpCommand` 全量 5 语言 `--help`、统一框架错误出口（`strconv.ParseBool` 驱动 `wantsJSONEnvelope` 覆盖前置错/解析错/`Args` 错）、以及 `completion` 与 `__complete` 隐藏隔离。对应 spec `ADDED Requirements / 分组帮助、隐藏内部项、参数兼容与 Shell 自动补全` 全部 3 个 Scenario 与 `首次启用按系统语言自动识别全量 5 语言 CLI 文本` CLI 端到端 2 个 Scenario。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 1（`1. 帮助与分组 (--help)`：`help_root`、`help_update`、`help_config`、`help_err`）；对应组件映射表行 1、2、5；还原要点：按 `stdout`/`stderr` 独立判断 TTY 与 `NO_COLOR != ""`/`TERM=dumb`，TTY 下分组标题 `#7aa2f7`、命令/参数名 `#7dcfff`、次要提示 `#7982a9`，非 TTY 零 `\x1b[`；参数错不刷满屏 usage。

**文件**：
- 修改：`go.mod`、`go.sum`（添加实际 import 后执行 `go get github.com/spf13/cobra@v1.10.2 github.com/spf13/pflag@v1.1.0 && go mod tidy`）
- 创建：`internal/adapter/inbound/cli/cobra_root.go`、`internal/adapter/inbound/cli/cobra_help.go`、`internal/adapter/inbound/cli/cobra_commands.go`
- 修改：`internal/adapter/inbound/cli/root.go`（双层热路径直通 + 非热路径调用 `executeCobra` + 精简旧路由）、`internal/adapter/inbound/cli/json_error.go`（`strconv.ParseBool` 驱动的 token 感知 `wantsJSONEnvelope`）、`internal/adapter/inbound/cli/{update,init,uninstall,path,config_lifecycle}_cmd.go` 与 `internal/adapter/inbound/cli/sync.go`（迁移至 `pflag`/`Changed`/`StringArrayVar`，保持既有业务返回与 `--json` 契约零变动）
- 测试：`internal/adapter/inbound/cli/cobra_cli_test.go`（新建）

**接口**：
- 消费：T02 的 `ResolveLocale`、`cli.help.*`/`cli.flag.*`/`cli.err.*`
- 产出：权威接口表中 `cobraRunConfig`、`newRootCmd`、`normalizeRootArgs`、`normalizeCompatFlags`、`strictHelpValue`、`wantsJSONEnvelope`、`resolveCLILocale`

- [x] **步骤 1：写公共入口行为失败测试（零编译错误直接可跑）**

  在 `internal/adapter/inbound/cli/cobra_cli_test.go` 基于现有公开入口（`cli.Run` / `Runner.Run`）编写以下行为红测（不引用尚未创建的内部符号，确保在引入 Cobra 前即可直接编译并产出有效行为红态）：
  1. `TestCobraRootHelpGroupsHiddenAndAllCommandsFiveLocales`：
     - 分别在 `en`/`zh-CN`/`zh-TW`/`ja`/`ko` 5 种语言下递归遍历根命令及全部公开子命令执行 `--help`，断言退出 `0`、输出在 stdout、无原始 `cli.help.`/`cli.flag.` 键、非英文下无 Cobra 默认英文样板（`"Available Commands:"`、`"help for "`）、不出现 `render`/`hook`/`daemon`/`mcp`、`update --help` 不出现 5 个隐藏内部 flag、`config --help` 包含全部 10 个子命令与完整本地/继承参数（含 `-h, --help` 与 `--verbose`）、`version --help` 退 `0`、`version --bogus` 退 `2`；
     - 空参 `nil`/空切片不受 `os.Args` 干扰回归（双入口）：在进程 `os.Args` 临时设为 `[]string{"agent-hud", "uninstall", "--apply"}` 时，分别通过 `cli.Run` 与 `Runner.Run` 传入 `nil` 与 `[]string{}`，断言均输出根帮助至 stdout、stderr 为空、退出 `0` 且零业务调用。
  2. `TestCobraShortcutsCompatGuardsAndJSONBool`：
     - 验证 `-p --json`、`-p --plain`、`-p --sessions --json`、`--verbose -p --json`、`-p --help` 正确转发 `inspect`，`--popup=false --json` 经统一框架错误出口返单行 JSON（stderr 空，exit `2`）；
     - 验证旧单横杠兼容（`doctor -host all -json`、`config -project`）以及真正独立的 flag 形状取值不被改写（`inspect --session -json --plain` 捕获 `SessionID == "-json"`、`inspect --session -test.v --plain` 捕获 `SessionID == "-test.v"`、`sync --cwd -project --offline` 捕获 `CWD == "-project"`、`config apply --set a=x,y` 不按逗号拆分）；
     - 验证穷举根前缀错位叶子参数（`cli.Run` 与 `Runner.Run` 双入口）、`config`/`path` 前置 flag、父级帮助绕过、独立与分组短参数帮助取消及 flag 位 `-test.*` 全部防误写反例：`--apply=true uninstall`、`--fix=true doctor`、`--project=true config reset`、`--json=true path uninstall`、`-apply=true uninstall`、`-- uninstall`、`--help uninstall --apply`、`config --project reset`、`config --cwd /tmp/project reset`、`config --json=true reset`、`config --json=true undo`、`path --json=true uninstall`、`config --help --verbose reset --help=false`、`config --help --verbose undo --help=false`、`path --help --verbose uninstall --help=false`、`config reset --help --help=false`、`config undo -h --help=false`、`path uninstall --help --help=false`、`config reset --help -hh=false`、`config undo -hh=0`、`path uninstall -hh=f`、`config reset -test.v`、`config undo -test.run=Example`、`path uninstall -test.v --json`、`uninstall --apply -test.v` 均退出 `2`、业务方法调用次数为 `0` 且配置/备份/PATH 原封不动（带 `--json`/`--json=true` 的形式输出单行 JSON 错误信封且 stderr 为空）；
     - 验证 `cmd.Flags().Changed` 显式性：针对已有非空 `config.jsonc` 及已有非空备份文件 `config.undo.jsonc`（另覆盖 `--project` 的 `.agent-hud.jsonc` 与 `.agent-hud.undo.jsonc`）对照运行 `config apply --set theme.name=nord --expected-sha256= --json`（断言 `config_conflict` 退 `1` 且配置文件与既有备份内容零变更）与 `config apply --set theme.name=nord --json`（退 `0` 且成功写入）；以及 `sync --cwd=""` 与 `sync --cwd "/tmp/repo "`（捕获 `CWD == ""` 与尾随空格原样保留）；
     - 验证 `wantsJSONEnvelope` 完整 `strconv.ParseBool` 语义：`doctor --json=T extra`、`config apply --json=True extra` 返单行 JSON 错误信封（stderr 空，exit `2`），`doctor --json=False extra` 与 `doctor -- --json` 走人类 stderr 错误，安全容忍 `nil` writer；裸 `path` 与 `path --json` 均退 `2`。
  3. `TestCobraCompletionScriptsAndHiddenIsolation`：
     - `completion bash`/`zsh`/`fish`/`powershell` 均退 `0` 输出有效脚本；
     - `__complete ""` 与 `__complete update --` 均不含 `render`/`hook`/`daemon`/`mcp` 与 `--post-apply`/`--expected-sha256`/`--background`。
  4. `TestCobraLocaleAutoDetectAutoOverrideAndInspectNoWorkspaceIsolation`：
     - 无配置文件或损坏全局配置文件下 `LANG=zh_CN.UTF-8`、`LANGUAGE=:C.UTF-8:ja_JP.UTF-8:en`、`AGENT_HUD_SYSTEM_LOCALE=zh-Hant-HK`、`AGENT_HUD_LOCALE=auto` + `LANG=ja_JP.UTF-8`、`AGENT_HUD_LOCALE=auto` + 全局 `locale=ko` + `LANG=ja_JP.UTF-8`、`AGENT_HUD_LOCALE=C.UTF-8` + 全局 `locale=ko` + `LANG=ja_JP.UTF-8`、`AGENT_HUD_LOCALE=zz_ZZ.UTF-8` + 全局 `locale=ko` + `LANG=ja_JP.UTF-8`、`AGENT_HUD_LOCALE=auto` + `AGENT_HUD_SYSTEM_LOCALE=zh-CN` 均展示预期语言；`AGENT_HUD_LOCALE=ko` 覆盖全局 `zh-CN`；空 `env` 回退英文；带 `PWD` 指向 `ja` 工作区的 `inspect --plain`（`NoWorkspace`）不触发非空 `cwd` 配置读取。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestCobra"`
  预期：零编译错误；当前手写 CLI 对 `--help` 返回 `exit 2 ("unknown command: --help")`，对 `completion`、`__complete`、位置/帮助防误写等行为断言失败。

- [x] **步骤 3：最小实现并补齐构造计数与全量 Flag 完整性白盒测试**

  1. 编写 `cobra_root.go`、`cobra_help.go`、`cobra_commands.go`（直接导入 `github.com/spf13/cobra` 与 `github.com/spf13/pflag`，零 `func init()`，并在 `cobra_root.go` 提供基于 `context.Context` 的并发安全包内观测器 `withRootCmdBuildObserver(ctx, fn)` 供 `newRootCmd(r, cfg)` 通知，同时覆盖 `cli.Run` 与 `Runner.Run` 双入口），随后运行 `go get github.com/spf13/cobra@v1.10.2 github.com/spf13/pflag@v1.1.0 && go mod tidy && go list -m github.com/spf13/cobra github.com/spf13/pflag` 确认精确版本。
  2. 在 `root.go` 中确保 `cli.Run` 与 `Runner.Run` 双层对 `render`/`hook`/`daemon`/`mcp`/精确 1 参 `-v`/`--version`/`version` 直接分派（保持 `TestRunDispatchesHotPathToFastRunner` AST 字面量 `case` 与 `newFastRenderRunner` 调用）。
  3. 实现 `resolveCLILocale(env, r.deps.ConfigStore, r.deps.Translator)` 仅只读调用 `LoadEffective("", "")`（使用与服务层同源的 `AGENT_HUD_LOCALE` 准入规则跳过空、`"auto"`、`C`/`POSIX` 占位及无可用词典标签，零工作区 CWD 读取；配置缺失或损坏报错时静默安全回退至 `env` 链与 `"en"`，绝不阻断 `--help`/`completion`）。
  4. 实现 `normalizeRootArgs`（含穷举根级前置参数语法守卫、空参 `len(args)==0` 恒传非 `nil` `[]string{}` 阻断 Cobra 回落 `os.Args[1:]`、`-p`/`--popup` 规范化、flag 位 `-test.*` 拦截、独立及分组短参数假值帮助取消预检守卫及 `config`/`path` 位置与父级终止式帮助守卫）、`executeCobra` 内 `sync.Once` 置 `cobra.MousetrapHelpText = ""`（禁用 Windows Explorer 英文阻塞页，零 `func init()` 零热路径开销）、`strictHelpValue`（实现 `pflag.Value`：`Type()=="bool"`、`String()` 初始 `"false"`、`IsBoolFlag()==true`、`NoOptDefVal="true"`、`Set()` 拒收畸形串与 `b == false` 且不改动原值）、`normalizeCompatFlags`（遇 `--` 停且跳过取值型参数值）、`wantsJSONEnvelope`（`strconv.ParseBool`）、统一框架错误出口、`SetHelpCommand`、全量 5 语言本地化 Usage/Help 模板与 `-h` 说明、`completion` 子命令，以及全部子命令的 `pflag`/`Changed`/`StringArrayVar` 迁移（业务 handler 自管输出与 `*exitCode` 并返回 `nil`）。
  5. 在 `cobra_cli_test.go` 增补四项白盒测试（紧随步骤 3.1 引入 `cobra`/`pflag` 之后，保步骤 1 零依赖红测干净编译）：
     - `TestCobraMousetrapDisabledOnExecute`：通过 `cli.Run` 执行任意 Cobra 路由命令，断言 `cobra.MousetrapHelpText == ""`；
     - `TestCobraHotPathAndVersionZeroConstructCounter`：经 `withRootCmdBuildObserver` 在 `cli.Run` 与 `Runner.Run` 双入口验证正对照 `doctor --help` 均计为 `1`，而 `render -host pi`/`hook`/`daemon`/`mcp`/`-v`/`--version`/`version` 均为 `0`；
     - `TestCobraStrictHelpValueDirectParserBypassingPreflight`：绕过预检直接调 `cmd.ParseFlags` 与 `cmd.Flags().GetBool("help")` 验证 `strictHelpValue` 契约；
     - `TestCobraHelpFlagCompletenessAllCommandsFiveLocales`：递归遍历 `newRootCmd` 全部非隐藏命令与 5 语言，核对每个命令 `LocalFlags()` 与 `InheritedFlags()` 中每条非隐藏 flag（含 `-h`/`--help` 与继承 `--verbose`）均非空、已本地化且完整出现在实际渲染的 `--help` 输出中。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli ./cmd/agent-hud && CGO_ENABLED=0 go test -count=1 ./internal/adapter/inbound/cli ./cmd/agent-hud && GOOS=windows CGO_ENABLED=0 go test -c -o /dev/null ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：新增 `TestCobra*`、全部既有 CLI 测试、AST 架构守卫与热路径守卫全绿。

- [x] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照定稿 `final-cli-v1.html` 页签 1 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check --help`、`LANG=en_US.UTF-8 /tmp/agent-hud-check --help`、`LANG=ja_JP.UTF-8 /tmp/agent-hud-check --help`
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check update --help`、`/tmp/agent-hud-check config --help`
  - `NO_COLOR=1 /tmp/agent-hud-check --help`、`/tmp/agent-hud-check update --bogus`、`/tmp/agent-hud-check update --bogus --json`
  验证完毕删除 `/tmp/agent-hud-check`。

- [x] **步骤 6：提交**

  `git commit -m "feat(T03): adopt zero-init Cobra command tree with dual-layer hot-path bypass and 5-locale help"`

红转绿记录：
- 路径：先行红绿（步骤 1 零 Cobra 依赖公共入口测试先红，步骤 3 接入 Cobra v1.10.2 + pflag v1.1.0 后补齐 4 项白盒测试并全绿）。
- 有效红：`TestCobraRootHelpGroupsHiddenAndAllCommandsFiveLocales`（`--help` 退 2 `unknown command: --help`、空参退 2）、`TestCobraShortcutsCompatGuardsAndJSONBool`（`--verbose -p --json` 退 2、错位 `--json=true path uninstall` 未输出纯净 JSON 信封、`doctor -- --json` 误走 JSON）、`TestCobraCompletionScriptsAndHiddenIsolation`（`completion bash` 退 2）、`TestCobraLocaleAutoDetectAutoOverrideAndInspectNoWorkspaceIsolation`（`--help` 退 2）。
- 转绿：`cli` + `cmd/agent-hud` 共 231 项测试在 `-race` 与 `CGO_ENABLED=0` 双模式全通过，`GOOS=windows` 编译检查、`go vet ./...` 与 `TestASTArchitectureBoundaries` 全绿。

---

### 任务 4：构建双流统一 CLI Presenter、轻量 `update`/daemon/PATH/Skill 真值保真与 `update` 人类可读输出

**交付与验证**：完成轻量服务层真值保真——(1) `daemon.Probe` 区分确认缺失（`ctx` 未取消且 `isEndpointMissing` 返 `(res, nil)`）与真实故障（填充 `Warning` 返 `(res, err)`）；`daemon.ShutdownIfOutdated` 为全部 5 类 `Action="skipped"` 返回精确 `Reason`（消除 `skipped (skipped)` 复读）并在 `dialErr != nil` 分支对齐 `(*Controller).Shutdown` 核验 `isEndpointMissing` 与 `daemon-live.lock`（权限/超时/活跃或不可判定锁返回 `Action="failed"`）；`waitForDaemonExit` 对 `daemon-start.lock` 与 `daemon-live.lock` 双锁统一采用非活跃判定（确认缺失或 `LockDead` 才非活跃，现存 `LockAlive` 或 `LockUnknown` 如畸形/不可读锁均保持未确认退出）并核验 `Probe` 无错（`pErr == nil && !chk.Running && !chk.StaleSocket`）；(2) `paths.PathManager.repairManagedSymlink`（POSIX）先校验 `expected != nil` 时的 64 位小写十六进制 `expected.SHA256`（无效直返 `failed (invalid_expected_sha)`），再经 `os.Lstat(binDir)` 分离 `binDir` 缺失（`expected == nil` 返 `skipped (not_managed)`、`expected != nil` 返 `skipped (superseded)`）与非目录/符号链接（`failed (invalid_bin_dir)`），紧接在 `readManagedPathMetadata` 与 `acquirePathLocks` 前经 `os.Open(binDir)` + `os.Lstat(binDir + string(os.PathSeparator) + ".")` 核验目录读/遍历权限（任一失败即返 `failed (bin_dir_inaccessible)`，精确区分 `0000`/`0100`/`0600` 不可访问目录与可读目录内损坏元数据），并在预检与持锁检查两处将 `metaErr != nil` 映射为 `failed (corrupt_metadata)`（`expected != nil` 持锁后保留先检 `VerifyStableBinaryIdentityLocked` 并发 `superseded` 短路）；(3) `port.UpdateReport.PostCommitWarnings []string`（`json:"-"`，`RedactUpdateReport` 脱敏）透传 `stage_cleanup`/`state_save` 提交后告警，`UpdateService.runPostApply` Step 2 规范填 `"up_to_date"` 并保留失败 `"<reason>: <detail>"` 前缀，Step 5 显式处理 `dRes.Reason == "uninstall_in_progress"`（`dErr == nil` 时补 `port.ErrUninstallInProgress`）与 `dRes.Action == "failed"`；(4) `EnsureManagedSkillForUpdate` 与 `EnsureManagedPiPackageForUpdate` 在 `not_installed` 早退前先只读检查 `wire-state/<host>.json`（损坏/不可读返 `failed (corrupt_wire_state: ...)`），前者在宿主配置缺失时额外分类独立 Skill（独立第三方 Skill 返回 `skipped (foreign_preserved)`、读取错返 `failed`，零写盘）。创建接收独立 `stdout`/`stderr` 的统一 `cliPresenter`；将 `agent-hud update` 非 `--json` 输出迁移至 `RenderUpdate`，按动作 ID 与精确良性值白名单安全折叠、覆盖全部生产 `skipped` 原因与 `PostCommitWarnings`、消除 `skipped (skipped)` 复读并严格透传服务层退出码。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器` 的 `update` Scenario。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 2（`2. update 全状态`：`upd_ok`、`upd_verbose`、`upd_variants`、`upd_fail`）；对应组件映射表行 3 与正向安全折叠白名单 `update` 条目。

**文件**：
- 修改：`internal/port/inbound.go`（`UpdateReport.PostCommitWarnings []string` `json:"-"`）、`internal/app/lifecycle_redact.go`（`RedactUpdateReport` 脱敏 `PostCommitWarnings`）
- 修改：`internal/adapter/inbound/daemon/{server,shutdown}.go`（`Probe` 缺失/故障分类；`ShutdownIfOutdated` 5 类 `Reason` + `isEndpointMissing`/`daemon-live.lock` 校验；`waitForDaemonExit` `pErr == nil` + 双锁核验）
- 修改：`internal/adapter/outbound/storage/paths/path_common.go`（`repairManagedSymlink` 分离 `corrupt_metadata`、`invalid_bin_dir`、`bin_dir_inaccessible` 与 `not_managed`）
- 修改：`internal/adapter/outbound/storage/settings/{skills_settings,pi_extract}.go`（`EnsureManagedSkillForUpdate` 与 `EnsureManagedPiPackageForUpdate` 早退前只读 wire-state 与独立 Skill 分类）
- 修改：`internal/app/update_service.go`（`PostCommitWarnings` 赋值；`runPostApply` Step 2/5 真值保真）
- 创建：`internal/adapter/inbound/cli/presenter.go`、`internal/adapter/inbound/cli/presenter_update.go`
- 修改：`internal/adapter/inbound/cli/update_cmd.go`（接入 `RenderUpdate`，保持 `--json` 与退出码契约零变动）
- 测试：`internal/adapter/inbound/daemon/{server_test,shutdown_test}.go`、`internal/adapter/outbound/storage/paths/path_metadata_repair_test.go`（新建）、`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/app/update_service_test.go`、`internal/adapter/inbound/cli/presenter_update_test.go`（新建）

**接口**：
- 消费：T02 的 `cli.out.update.*`、T03 的 `newRootCmd` / `cobraRunConfig.Verbose`
- 产出：权威接口表中 `UpdateReport.PostCommitWarnings`、`daemon.Probe`/`ShutdownIfOutdated`/`waitForDaemonExit`、`repairManagedSymlink`、`EnsureManagedSkillForUpdate`/`EnsureManagedPiPackageForUpdate`、`cliPresenter`、`RenderUpdate`

- [x] **步骤 1：准备最小可编译字段骨架并编写失败测试**

  先仅在 `internal/port/inbound.go` 为 `UpdateReport` 声明 `PostCommitWarnings []string`（`json:"-"`，零行为改动），使全部新增测试直接编译并在真实行为断言处变红：
  1. `internal/adapter/inbound/daemon/server_test.go` 新增 `TestProbeDistinguishesMissingEndpointFromRealFailures`：验证缺失套接字返 `(Running=false, StaleSocket=false, Warning=""), err==nil`；已取消 `ctx`、无权限/非套接字文件或返回畸形 `pong` 的测试监听端均返 `err != nil` 且 `Warning != ""`。
  2. `internal/adapter/inbound/daemon/shutdown_test.go` 新增 `TestShutdownIfOutdatedPopulatesReasonsAndFailsOnDialOrLiveLockErrors`：验证空套接字路径（`empty_socket_path`）、确认缺失套接字（`not_running`）、同版守护进程（`up_to_date`）、新版守护进程（`newer_daemon_running`）、不可比较版本（`incomparable_version`）均填充精确 `Reason`；非缺失拨号失败（取消 `ctx`、非套接字文件、或活跃/畸形 `daemon-live.lock` 叠加缺失/stale 套接字）返回 `Action="failed"`；验证 `waitForDaemonExit` 在 `Probe` 失败、活跃 `daemon-live.lock`、以及**现存畸形/不可解析 `daemon-start.lock` 或 `daemon-live.lock`（`LockUnknown`）**时均不误判退出，而缺失或 `LockDead` 双锁正常确认退出。
  3. `internal/adapter/outbound/storage/paths/path_metadata_repair_test.go` 新增 `TestRepairManagedSymlinkDistinguishesCorruptMetaInvalidAndInaccessibleBinDir`：在 POSIX 上分别构造 (a) 可访问 `0755` `binDir` 内畸形 JSON 或 `0000` 不可读 `.agent-hud-path-managed.json`（覆盖 `expected == nil` 与 `expected != nil`）；(b) 符号链接或普通文件 `binDir`；(c) `os.Geteuid() != 0` 守卫的不可访问 `binDir`（`0000` 无读写遍历权、`0100` 仅遍历无读权、`0600` 有读无遍历权，均覆盖 `expected == nil` 与 `expected != nil`）；(d) 真实不存在 `binDir`（`expected == nil` 返 `skipped (not_managed)`，`expected != nil` 合法 SHA 返 `skipped (superseded)`，空 SHA 返 `failed (invalid_expected_sha)`）与并发 `expected` SHA 不匹配（`superseded`）→ 断言 (a)–(c) 均返 `Action="failed"` 与精确 `Reason`（`corrupt_metadata`/`invalid_bin_dir`/`bin_dir_inaccessible`），(d) 符合预期；在 `goos == "windows"` 保持 `skipped (not_applicable)`。
  4. `internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go` 新增 `TestEnsureManagedSkillAndPiPackageForUpdateSurfaceForeignSkillAndCorruptWireState`：使用真实受管二进制夹具验证 (a) 宿主配置缺失但独立存在第三方 Agy `SKILL.md` → `EnsureManagedSkillForUpdate("agy", ...)` 返回 `skipped (foreign_preserved)` 且零写盘；(b) 宿主配置缺失但 `wire-state/agy.json` 损坏 → 返回 `failed (corrupt_wire_state: ...)`；(c) `pi-package` 缺失但 `wire-state/pi.json` 损坏 → `EnsureManagedPiPackageForUpdate` 返回 `failed (corrupt_wire_state: ...)`。
  5. `internal/app/update_service_test.go` 新增 `TestUpdatePostApplyPreservesDaemonFailuresPathReasonAndPostCommitWarnings`：验证 (a) `ShutdownIfOutdated` 返回 `Action="failed", err=nil` 时 `daemon.recycle` 映射为 `Status="failed"`；(b) `ShutdownIfOutdated` 返回 `Reason="uninstall_in_progress", err=nil` 时触发 `failUninstall` 退 `1` 且零 panic；(c) `path.symlink` `up_to_date` 空原因填 `"up_to_date"`，失败保留 `"corrupt_metadata: ..."` 前缀；(d) 二进制提交后 `CleanupErr`/`StateSaveErr` 写入脱敏 `rep.PostCommitWarnings`（`json.Marshal(rep)` 零新增键，退出 `0`）。
  6. `internal/adapter/inbound/cli/presenter_update_test.go` 新增 `TestUpdateHumanOutputFoldingTruthAndExitCodes` 与 `TestPresenterPerStreamColorAndNoColorDegradation`：
     - 覆盖 `updated`（`2.1.0 → 2.2.0` 折叠 6 项不含 `windows.old_cleanup`/`action=updated`/`skipped (skipped)`，`--verbose` 展开 6 项；缺失旧版本与同版防御性渲染）、非良性/第三方保护/损坏元数据/语义不明跳过项（默认绝不折叠，对 `skipped`/`skipped` 去复读）、`PostCommitWarnings` 醒目展示、`up_to_date`、`update_available`、全部生产 `skipped` 原因 + 未知中性回退、`post_applied`、`failed` 及前台/后台 `uninstall_in_progress` 退出码透传；
     - 验证独立 `stdout`/`stderr` 着色与 `NO_COLOR=1`、`TERM=dumb`、非 TTY writer 零 `\x1b[`，`NO_COLOR=""` 在模拟 TTY 下允许着色，全部输出与错误经脱敏零泄漏敏感令牌。

- [x] **步骤 2：确认有效红**

  分别运行 5 包测试确认行为断言失败（零编译错误）：
  1. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/daemon -run "TestProbeDistinguishesMissingEndpointFromRealFailures|TestShutdownIfOutdatedPopulatesReasonsAndFailsOnDialOrLiveLockErrors"`
  2. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths -run TestRepairManagedSymlinkDistinguishesCorruptMetaInvalidAndInaccessibleBinDir`
  3. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run TestEnsureManagedSkillAndPiPackageForUpdateSurfaceForeignSkillAndCorruptWireState`
  4. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestUpdatePostApplyPreservesDaemonFailuresPathReasonAndPostCommitWarnings`
  5. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUpdateHumanOutput|TestPresenterPerStream"`
  预期：五包均在目标行为断言失败。

- [x] **步骤 3：最小实现**

  1. `internal/adapter/inbound/daemon/{server,shutdown}.go`：按设计升级 `Probe`、`ShutdownIfOutdated` 与 `waitForDaemonExit`。
  2. `internal/adapter/outbound/storage/paths/path_common.go`：升级 `repairManagedSymlink` 分离 `corrupt_metadata`/`invalid_bin_dir`/`bin_dir_inaccessible` 与 `not_managed`。
  3. `internal/adapter/outbound/storage/settings/{skills_settings,pi_extract}.go`：升级 `EnsureManagedSkillForUpdate` 与 `EnsureManagedPiPackageForUpdate` 早退前只读 wire-state 与独立 Skill 分类。
  4. `internal/app/lifecycle_redact.go` 与 `internal/app/update_service.go`：`RedactUpdateReport` 脱敏 `PostCommitWarnings`；`Update` 填充提交后 `stage_cleanup`/`state_save` 至 `rep.PostCommitWarnings`；`runPostApply` 修复 Step 2 与 Step 5 映射。
  5. 创建 `internal/adapter/inbound/cli/presenter.go` 与 `internal/adapter/inbound/cli/presenter_update.go`，在 `update_cmd.go` 接入 `RenderUpdate`，保持 `--json` 与服务退出码透传不变。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/paths -run "TestProbe|TestShutdownIfOutdated|TestRepairManagedSymlink|TestDaemon" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run TestEnsureManagedSkillAndPiPackageForUpdateSurfaceForeignSkillAndCorruptWireState && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestUpdate" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUpdate|TestPresenterPerStream" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照定稿 `final-cli-v1.html` 页签 2 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check update --check --offline`、`--verbose`、`LANG=en_US.UTF-8 /tmp/agent-hud-check update --check --offline`、`NO_COLOR=1 /tmp/agent-hud-check update --check --offline`
  验证完毕删除 `/tmp/agent-hud-check`。

- [x] **步骤 6：提交**

  `git commit -m "feat(T04): add dual-stream CLI presenter, preserve update/daemon/path/skill truth signals, and render update"`

红转绿记录：
- 路径：先行红绿（五包目标测试先红后绿）。
- 有效红：`daemon`（缺失套接字 `Probe` 误返 `err`、`ShutdownIfOutdated` 空 `Reason` 与未拦截活跃/损坏锁）、`paths`（损坏元数据/非法/不可访问 `binDir` 均误吞入 `not_managed` 或 `stable_binary_missing`）、`settings`（宿主配置缺失早退吞掉独立第三方 Agy Skill 与损坏 wire-state）、`app`（`daemon.recycle` `Action="failed"` 与 `uninstall_in_progress` 落入 `skipped`、`path.symlink` `up_to_date` 原因置空、`PostCommitWarnings` 为空）、`cli`（仍输出旧版 `update: action=...` logfmt 且无 TTY 色彩控制）。
- 转绿：全部 5 包目标测试（含 `cli` `Update|Presenter`）、`go vet ./...` 与 `TestASTArchitectureBoundaries` 在 `-race` 下全绿。

---

### 任务 5：接入 `doctor` 与 `doctor --fix` 统一 CLI Presenter

**交付与验证**：在生产端补齐四处诊断保真——(1) `DoctorService.Diagnose` 消费 T04 已升级的 `daemon.Probe`，不再丢弃 `Probe` 错误而记为脱敏非阻塞 `DaemonCheck.Warning`；(2) `InspectPath`/`InspectBinary` 经 `PathConfigReport.MetadataWarning` 与 `BinaryStatus.MetadataWarning`（均 `json:"-"`，经 `RedactPathConfigReport`/`RedactBinaryStatus` 脱敏，零 `--json` Schema 变更）透传损坏/不可读 PATH 元数据告警，与 `doctor --fix`、`update` 及 T06 的 `path status` 保持按平台区分的一致契约（POSIX 四端：`path status`/`doctor` 退 `0`、`doctor --fix` 退 `1`、`update` 提交后退 `0`；Windows 只读 `path status`/`doctor` 透传 `MetadataWarning` 退 `0`，修复入口保留 `not_applicable`）；(3) `port.HostWireStatus` 新增内部字段 `WireStateError string`（`json:"-"`），`enrichInspectStatus`（`settings/uninstall_host.go`）保留 `readWireStateReadOnly` 损坏/不可读错误（置 `WireStatePresent=true, WireStateDrift=true, WireStateError=err.Error()` 与 `"corrupt_wire_state: ..."` 展示诊断）；(4) 新增 `paths.SweepReport.IncompleteDomains` 与 `app.OrphanSweepReport.IncompleteDomains`（同步在 `root.go` 与 `repair_service_test.go` 夹具转换中透传），`SweepOrphans` 区分正常不存在目录与锁争用/不可读/非法非缺失目录/删除失败，`repairOrphans` 仅在 `IncompleteDomains == 0` 时返回可折叠消息 `"no stale temp files or dead locks found"`，`repairPathSymlink` 保留结构化 PATH 失败前缀，`repairHost` 在未绑定宿主分支对 `SkillStatus="foreign_preserved"`/`"error"` 追加显式非可折叠动作，并在已绑定与未绑定双分支仅以专用字段 `st.WireStateError != ""`（不受第三方字面量碰撞影响，不影响普通语义漂移）追加 `host.<h>.wire_state: failed`，且 `repairHostSkill` 在 `if !st.Wired` 早退前优先处理只读 Skill 诊断（覆盖 `Ownership=="owned" && !Wired && SkillStatus=="error"` 部分启用 Codex 宿主，同时保留 `!st.Wired` 守卫阻断未绑定宿主 Skill 写入安装）。将 `agent-hud doctor` 与 `agent-hud doctor --fix` 人类输出迁移至 `cliPresenter`，严格遵守 `Status == "skipped"` 前置条件与正向安全折叠白名单，`RenderRepair` 无论 `rep.OK` 真假均独立巡检 `PostReport` 非良性态，非阻塞告警保持退出 `0`，完整保留 `--json` 契约与脱敏。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器`（`doctor` / `doctor --fix` 场景）。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 3（`3. doctor & --fix`：`doc_warn`、`doc_fix`）；对应组件映射表行 3 与正向安全折叠白名单 `doctor`/`doctor --fix` 条目。

**文件**：
- 修改：`internal/port/{inbound,outbound}.go`（`PathConfigReport.MetadataWarning`、`BinaryStatus.MetadataWarning`、`HostWireStatus.WireStateError` 均 `json:"-"`）、`internal/app/lifecycle_redact.go`（`RedactPathConfigReport`、`RedactBinaryStatus` 脱敏 `MetadataWarning`）
- 修改：`internal/adapter/outbound/storage/paths/{path_common,binary,sweeper}.go`（`InspectPath`/`InspectBinary` 填充 `MetadataWarning`；`SweepReport.IncompleteDomains` 区分正常不存在目录与锁争用/不可读/非法非缺失目录/删除失败）
- 修改：`internal/adapter/outbound/storage/settings/uninstall_host.go`（`enrichInspectStatus` 保留 `readWireStateReadOnly` 错误至 `WireStatePresent=true, WireStateDrift=true, WireStateError=err.Error()` 与 `StatusMessage`）
- 修改：`internal/adapter/inbound/cli/root.go`（透传 `SweepReport.IncompleteDomains` 至 `app.OrphanSweepReport`）
- 修改：`internal/app/doctor_service.go`（`Diagnose` 保留 `Probe` 非 `nil` 错误为经 `RedactDoctorReport` 脱敏的非阻塞 `DaemonCheck.Warning`）
- 修改：`internal/app/repair_service.go`（`OrphanSweepReport.IncompleteDomains`、`repairOrphans` 检查 `IncompleteDomains > 0`、`repairPathSymlink` 保留 `"<reason>: <detail>"` 前缀、`repairHost` 对未绑定宿主 `foreign_preserved`/`error` Skill 及已绑定/未绑定双分支 `st.WireStateError != ""` 损坏 wire-state 追加显式动作、`repairHostSkill` 在 `if !st.Wired` 早退前优先处理 `SkillStatus == "error"`/`"foreign_preserved"`）
- 创建：`internal/adapter/inbound/cli/presenter_doctor.go`
- 修改：`internal/adapter/inbound/cli/cobra_commands.go`（接入 `RenderDoctor` / `RenderRepair`）
- 测试：`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/adapter/outbound/storage/paths/path_metadata_repair_test.go`、`internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go`、`internal/app/repair_service_test.go`（同步更新测试夹具拷贝 `IncompleteDomains`）、`internal/adapter/inbound/cli/presenter_doctor_test.go`（新建）

**接口**：
- 消费：T04 的 `cliPresenter`、`daemon.Probe`、`repairManagedSymlink`、`cli.out.doctor.*` 与既有 `doctor.*` 词条
- 产出：权威接口表中 `PathConfigReport`/`BinaryStatus.MetadataWarning`、`SweepReport`/`OrphanSweepReport.IncompleteDomains`、`enrichInspectStatus`、`DoctorService.Diagnose`、`RepairService`、`RenderDoctor` 与 `RenderRepair`

- [x] **步骤 1：准备最小可编译字段骨架并写失败测试**

  先仅添加 T05 新增字段声明（`port.PathConfigReport.MetadataWarning`、`port.BinaryStatus.MetadataWarning`、`port.HostWireStatus.WireStateError`、`paths.SweepReport.IncompleteDomains`、`app.OrphanSweepReport.IncompleteDomains` 并同步更新 `root.go` 与 `internal/app/repair_service_test.go` 的字段转发，不改其余业务行为逻辑）使全部新测试可直接编译并验证真实行为红态：
  1. `internal/adapter/outbound/storage/paths/sweeper_test.go` 新增 `TestSweepOrphansReportsIncompleteDomainsOnLockContentionAndUnreadableDir`：验证正常不存在目录 `IncompleteDomains == 0`，而持有排他 `lifecycle-cache.flock`（锁争用）或 `runtime.GOOS != "windows" && os.Geteuid() != 0` 守卫的 `chmod 0000` 不可读缓存目录时 `IncompleteDomains > 0`。
  2. `internal/adapter/outbound/storage/paths/path_metadata_repair_test.go` 新增 `TestInspectPathAndBinaryPreserveCorruptMetadataWarning`：合法稳定二进制 + 正常软链接 + 已在 PATH + 畸形 `.agent-hud-path-managed.json` → 验证 `InspectPath` 与 `InspectBinary` 保持有效 PATH 解析状态不变且均填充脱敏 `MetadataWarning`（含 `corrupt_metadata`），且 `json.Marshal` 零新增公开字段。
  3. `internal/adapter/outbound/storage/settings/skill_and_uninstall_test.go` 新增 `TestEnrichInspectStatusPreservesCorruptAndUnreadableWireState`：针对缺失 Agy `settings.json` + 缺失 Skill 但存在畸形 JSON 或不可读（`runtime.GOOS != "windows" && os.Geteuid() != 0` 守卫的 `chmod 0000`）`wire-state/agy.json`，以及缺失 `pi-package` 但存在畸形/不可读 `wire-state/pi.json`，验证 `Inspect("agy")` 与 `Inspect("pi")` 均置 `WireStatePresent=true, WireStateDrift=true, WireStateError != ""` 并保留 `"corrupt_wire_state:"` 展示消息，且 `json.Marshal` 零新增公开字段。
  4. `internal/app/repair_service_test.go` 新增 `TestRepairServiceSurfacesIncompleteSweepCorruptWireStateAndStandaloneSkill`：验证 (a) `IncompleteDomains > 0`（含真实锁争用与直接构造 `app.OrphanSweepReport{IncompleteDomains: 1}`）时 `orphans.sweep` 不输出 `"no stale temp files or dead locks found"`；(b) 真实损坏 PATH 元数据经 `RepairService` 产出带结构化前缀（`"corrupt_metadata: ..."`）的 `path.symlink: failed`；(c) 真实独立第三方 Agy `SKILL.md` / 不可读 Skill / 损坏 `wire-state/agy.json` 均产出显式非可折叠动作；(d) **部分启用已归属 Codex 夹具（`Ownership == "owned" && !Wired && SkillStatus == "error"`，例如已配置 `mcp_servers.agent-hud` 但禁用 `status_line` 且 Skill 路径异常）** 经 `repairHostSkill` 仍准确产出 `host.codex.skill: failed` 并置 `rep.OK == false`（不因 `!st.Wired` 早退漏报）；(e) **对抗性第三方提供者字面量回归**：真实可读 `wire-state/codex.json` 叠加名称包含 `"corrupt_wire_state:"` 字面量的外部 Codex 提供者（`WireStateDrift == true` 但 `WireStateError == ""`）→ 绝不误报 `host.codex.wire_state: failed`，仅正常保护第三方配置。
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
         - 真实损坏 PATH 元数据（`corrupt_metadata: ...`）、符号链接/普通文件 `binDir`（`invalid_bin_dir: ...`）、不可访问 `binDir`（`bin_dir_inaccessible: ...`）各自经 `PathManager` → `RepairService` → `RenderRepair` 端到端验证 `path.symlink: failed` 保留结构化前缀并本地化呈现绝不折叠（保退 `1`）；
         - `skipped` 含 `protected claude configuration (foreign); ...`、`skipped managed SKILL.md for agy (foreign_preserved)`、`path.symlink` `skipped_foreign`、`daemon.recycle` `running daemon 2.5.0 is newer...` 及未知跳过消息 → 均绝不被折叠；
       - 场景 C：0 项 `failed` 但 `OK=false`（`PostReport.OK=false`）→ 退出 `1` 且明确渲染修复未完全通过并展示 `PostReport` 残余问题。

- [x] **步骤 2：确认有效红**

  分别运行四包测试确认真实行为红态（零编译错误）：
  1. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths -run "TestSweepOrphansReportsIncompleteDomainsOnLockContentionAndUnreadableDir|TestInspectPathAndBinaryPreserveCorruptMetadataWarning"`
  2. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run TestEnrichInspectStatusPreservesCorruptAndUnreadableWireState`
  3. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestRepairServiceSurfacesIncompleteSweepCorruptWireStateAndStandaloneSkill`
  4. `CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestDoctorHumanOutput|TestDoctorFixHumanOutput"`
  预期：四包均在目标行为断言失败。

- [x] **步骤 3：最小实现**

  1. `internal/adapter/outbound/storage/paths/{path_common,binary,sweeper}.go` 与 `internal/app/lifecycle_redact.go`：`InspectPath`/`InspectBinary` 填充 `MetadataWarning` 并脱敏；`SweepOrphans` 仅对锁争用/不可读/非法非缺失目录/删除失败递增 `IncompleteDomains`。
  2. `internal/adapter/outbound/storage/settings/uninstall_host.go`：`enrichInspectStatus` 保留 `readWireStateReadOnly` 错误至 `WireStatePresent=true, WireStateDrift=true, WireStateError=err.Error()` 与 `StatusMessage`。
  3. `internal/app/doctor_service.go` 与 `internal/app/repair_service.go`：`DoctorService.Diagnose` 保留 `Probe` 错误为脱敏非阻塞 `DaemonCheck.Warning`；`repairOrphans` 对 `IncompleteDomains > 0` 返回 `"orphan sweep incomplete (...)"`；`repairPathSymlink` 保留 `"<reason>: <detail>"` 前缀；`repairHost` 在未绑定宿主分支为 `SkillStatus == "foreign_preserved"` / `"error"` 追加显式动作并在已绑定与未绑定双分支仅以 `st.WireStateError != ""` 追加 `host.<h>.wire_state: failed`（不受第三方字面量碰撞影响，不影响普通语义漂移）；`repairHostSkill` 在 `if !st.Wired` 早退之前优先处理 `SkillStatus == "error"` 与 `"foreign_preserved"`（保留 `!st.Wired` 守卫阻断未绑定宿主的 Skill 写入安装）。
  4. 实现 `internal/adapter/inbound/cli/presenter_doctor.go`（`Status == "skipped"` 前置条件 + 正向良性宿主/修复折叠白名单 + 独立渲染 `Binary.MetadataWarning` + 真实 `daemon.recycle` 消息分类 + `RenderRepair` 无论 `rep.OK` 真假均巡检 `PostReport` 非良性态）并在 `doctor` 命令中接入 `RenderDoctor` / `RenderRepair`，严格保持原有退出码判定与 `--json` 分支不变。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/paths -run "TestSweepOrphans|TestInspectPathAndBinary" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/storage/settings -run TestEnrichInspectStatus && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestRepair|TestDoctor" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestDoctor|TestCLI.*Doctor" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 3 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check doctor`、`--verbose`、`LANG=en_US.UTF-8 /tmp/agent-hud-check doctor`、`NO_COLOR=1 /tmp/agent-hud-check doctor`
  验证完毕删除 `/tmp/agent-hud-check`。

- [x] **步骤 6：提交**

  `git commit -m "feat(T05): render doctor and doctor --fix through unified CLI presenter"`

红转绿记录：
- 路径：先行红绿（四包目标测试先红后绿）。
- 有效红：`paths`（锁争用/不可读目录 `IncompleteDomains=0`、`InspectPath`/`InspectBinary` 丢失 `MetadataWarning`）、`settings`（损坏/不可读 `wire-state` 未设 `WireStatePresent`/`WireStateDrift`/`WireStateError`）、`app`（`orphans.sweep` 锁争用仍输出可折叠无错文案、PATH 失败缺前缀、未绑定独立 Skill 与部分启用 Codex `SkillStatus="error"` 及损坏 `wire-state` 漏报）、`cli`（仍输出旧版 logfmt 与 `[skipped]`/`[fixed]`）。
- 转绿：全部 4 包 82 项目标测试、`go vet ./...` 与 `TestASTArchitectureBoundaries` 在 `-race` 下全绿。

---

### 任务 6：接入全部生命周期与配置子命令 Presenter 并完成全链路验证

**交付与验证**：将剩余非 TUI、非 `--json` 命令（`path status|install|uninstall`、`init --detect|--apply`、`wire`、`unwire`、`sync`、`uninstall --plan|--apply`、`config inspect|apply|themes|undo|reset`）全部接入 `cliPresenter`，彻底清除残留 logfmt 输出，严格遵守双流输出、正向安全折叠白名单（`init --detect` 复用与 `doctor` 完全一致的严格宿主+`SkillStatus` 折叠条件，绝不折叠 `Inspect` 报错或独立 Agy `foreign_preserved` Skill）与脱敏契约（保留 Pi `WireResult.Command` 路径、按宿主分类 `unwire` 还原文案且绝不泄漏第三方 `RestoredCommand`、区分 `config apply --dry-run` 与 `Changed=false`），保持 `config get`/`config schema`/`preview`/`inspect` 与全部 `--json` 契约零变动。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器` 全命令覆盖。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 4（`4. 生命周期与配置命令`：`lc_path_init`、`lc_wire_sync`、`lc_uninstall`、`lc_config`）；对应组件映射表行 3 与正向安全折叠白名单全部生命周期条目。

**文件**：
- 创建：`internal/adapter/inbound/cli/presenter_lifecycle.go`、`internal/adapter/inbound/cli/presenter_config.go`
- 修改：`internal/adapter/inbound/cli/{path_cmd,init_cmd,uninstall_cmd,config_lifecycle_cmd,cobra_commands}.go` 与 `internal/adapter/inbound/cli/sync.go`
- 测试：`internal/adapter/inbound/cli/presenter_lifecycle_test.go`（新建）

**接口**：
- 消费：T04 的 `cliPresenter`、T05 的 `PathConfigReport`/`BinaryStatus.MetadataWarning`、`enrichInspectStatus`、`RenderDoctor`/`RenderRepair`、T02 的 `cli.out.*`、既有 `port.ConfigPatchResult` / `port.ThemeCatalogReport` 等真实端口类型
- 产出：权威接口表中剩余 13 个 `Render*` 方法

- [x] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/presenter_lifecycle_test.go` 编写 `TestLifecycleAndConfigHumanOutputsMatchPresenterContract`：
  - `path status`/`install`/`uninstall`（含 `PathGuidance`、`ManualFollowups`、失败 `stderr` 脱敏，以及与 `doctor`/`doctor --fix`/`update` 共用同一真实损坏 `.agent-hud-path-managed.json` 夹具的按平台区分验证：POSIX 上 `path status` 非阻塞 `MetadataWarning` 退 `0`、`doctor` 非阻塞 `MetadataWarning` 退 `0`、`doctor --fix` `path.symlink` 失败退 `1`、`update` 提交后附属失败告警退 `0` 且 `--json` 零新增键；Windows 上只读 `path status` 与 `doctor` 透传非阻塞 `MetadataWarning` 退 `0`，修复入口保留 `skipped (not_applicable)`）；
  - `init --detect`（经真实 `JSONSettingsStore` 夹具验证：正常缺席 Pi（`SkillStatus="bundled_pi"`）与正常未检测宿主归入折叠组；绝不折叠 `Detected=false` 但含 `Inspect` 错误、独立 Agy Skill `SkillStatus="foreign_preserved"`、损坏/不可读 `wire-state/agy.json` 的宿主及 `ForeignOwner` 冲突）与 `init --apply`（含 `PathResult.OK=false` 显式告警与 `SkillStatus="error"` 脱敏写入 `stderr`）；
  - `wire`（Claude 显示配置路径、Pi 显示经 `RedactPathSensitive` 脱敏的 `res.Command` 路径含尾随空格、`SkillStatus="error"` 脱敏写入 `stderr`）与 `unwire`（`RestoredBackup=true` 时按 `res.Host` 分三类展示还原事实——Claude/Agy 展示还原原有 `statusLine` 配置、Pi 展示还原原有 Pi 扩展包配置不含 `"statusLine"` 文案、Codex 展示还原原有 Codex 配置覆盖仅还原 `mcp_servers.agent-hud` 的 MCP-only 夹具且不含 `"statusLine"` 文案，全宿主均绝不输出含敏感串的 `RestoredCommand`）；
  - `sync`（`--target all`、`--target quota` 缺失 Agy 显式状态、`--offline`）；
  - `uninstall --plan`（含 `BlockingReasons`、`RequiresConfirmPurge`、`ManualFollowups`，并经真实 `UninstallService.Plan(--purge all)` 断言 `RenderUninstallPlan` 动态呈现 `plan.Steps` 中全部 5 类适用破坏性清理目标——`cache`、`pi_package`、`config`、`data_residuals` 与 `binary`，对应 `M` 已知偏差说明而非硬编码定稿页精简三项）与 `--apply`（区分两类夹具：① 真实 `UninstallService.Apply` 在空未安装隔离环境执行，核验真实产出消息——`host.<h>` / `daemon.shutdown`（`"companion daemon not running"`）/ `purge.binary`（`"stable binary directory does not exist"`）无 `PreservedPaths` 时干净折叠，而因 `AcquirePurgeDomainLocks` 保留了 `lifecycle-*.flock` 导致 `PreservedPaths` 非空的 `purge.cache`（`"no removable cache files found"`）/ `purge.config`（`"no removable config files found"`）按 `M` 契约强制展开展示保留路径；② 合成 `UninstallReport` 覆盖全部步骤 ID 的目录不存在消息 `"cache directory does not exist"` / `"config directory does not exist"` / `"stable binary does not exist"` 及空 `PreservedPaths` 良性折叠、`--verbose` 展开，以及未知消息、`"stable binary is protected"`、`ManualActionRequired=true`、`PreservedPaths`、`ManualFollowups`、`partial_foreign_preserved`、`blocked_by_prior_failure`、`manual_required` 始终展示不被折叠）；
  - `config inspect`、`config apply --dry-run`（明确标“未写入磁盘”）、`config apply` `Changed=false`（标无变更）、`config apply` `Changed=true`、`config themes`（展示真实 `ThemeCatalogReport` 模型色，不含 `capsule=true` logfmt）、`config undo`/`reset`；
  - 断言全部命令默认输出零残留 `action=`/`ok=true`/`exists=true`/`in_path=`/`capsule=true` logfmt、5 语均零原始 i18n key、非 TTY/`NO_COLOR=1` 零 `\x1b[`，且 `config get`/`config schema` 保持原始输出。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run TestLifecycleAndConfigHumanOutputsMatchPresenterContract`
  预期：断言失败，实际仍输出旧版 `path status: action=...`、`binary: stable=...`、`uninstall plan: ok=...`、`capsule=true` 等 logfmt 文本。

- [x] **步骤 3：最小实现**

  实现 `internal/adapter/inbound/cli/presenter_lifecycle.go`（含 `RenderUninstallPlan` 动态渲染 `plan.Steps` 全部破坏性清理目标覆盖 `cache`/`pi_package`/`config`/`data_residuals`/`binary`，及 `RenderUnwire` 按 `res.Host` 分三类选用 Claude/Agy、Pi、Codex 还原文案且全宿主抑制敏感 `RestoredCommand`）与 `internal/adapter/inbound/cli/presenter_config.go`，并在 `path_cmd.go`、`init_cmd.go`、`sync.go`、`uninstall_cmd.go`、`config_lifecycle_cmd.go`、`cobra_commands.go` 接入（使用真实端口类型 `port.ConfigPatchResult` 与 `port.ThemeCatalogReport`），保持全部既有退出码与 `--json` 分支零改动。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli && CGO_ENABLED=0 go test -count=1 ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：整个 `internal/adapter/inbound/cli` 测试包及快检在竞态与静态两种模式下全部通过。

- [x] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 4 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check path status`、`init --detect`、`config inspect`、`config themes`、`uninstall --plan`
  - `LANG=en_US.UTF-8 /tmp/agent-hud-check path status`、`NO_COLOR=1 /tmp/agent-hud-check init --detect`
  验证完毕删除 `/tmp/agent-hud-check`。（全部任务完成后，由 `executing-plans` 在收尾阶段询问用户后执行头部「全量」回归命令。）

- [x] **步骤 6：提交**

  `git commit -m "feat(T06): migrate lifecycle and config commands to unified CLI presenter"`

红转绿记录：
- 路径：先行红绿（`TestLifecycleAndConfigHumanOutputsMatchPresenterContract` 11 项子测先红后绿）。
- 有效红：全部 11 项子测均命中旧版 `path status: action=...`、`binary: stable=...`、`wired ... -> ...`、`pricing: ... (models=...)`、`uninstall plan: ok=...`、`scope: global`、`capsule=true` 等 logfmt 断言失败。
- 转绿：整个 `internal/adapter/inbound/cli` 包（241 项测试）在 `-race` 与 `CGO_ENABLED=0` 双模式下全绿，`go vet ./...` 与 `TestASTArchitectureBoundaries` 全绿。

---

## 执行记录

- **隔离工作区**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-29-02-cobra-cli-and-human-output`
- **分支**：`plan/2026-12-29-02-cobra-cli-and-human-output`（分支起点：`374b255`）
- **偏差记录**：（暂无）
- **任务外发现**：（暂无）
- **界面还原自查**：
  - T03（定稿 `final-cli-v1.html` 页签 1）：实跑 `zh-CN`/`en`/`ja` 根 `--help`、`update --help`、`config --help`、`NO_COLOR=1 --help`（0 条 ANSI 序列）、`update --bogus`（stderr exit 2）与 `update --bogus --json`（stdout 单行 JSON、stderr 空、exit 2）；自查中修正两处版式细节（共享 `Flags`/`Global Flags` 参数列宽使 `--verbose` 对齐 `-h, --help`，以及中文全角冒号后去除多余空格），已删除 `/tmp/agent-hud-check`。剩余差异：无阻塞差异（用法行占位沿用 Cobra 标准 `[flags]`/`[command]`）。
  - T04（定稿 `final-cli-v1.html` 页签 2）：实跑 `zh-CN`/`en` `update --check --offline`、`--verbose` 与 `NO_COLOR=1`（0 条 ANSI 序列），输出 `– 已跳过更新  当前处于离线模式` / `– Update skipped  offline mode enabled`，与定稿简洁风格一致，已删除 `/tmp/agent-hud-check`。剩余差异：无。
  - T05（定稿 `final-cli-v1.html` 页签 3）：实跑 `zh-CN`/`en` `doctor`、`--verbose` 与 `NO_COLOR=1`（0 条 ANSI 序列），核验“运行环境 / 宿主接入”两段分组、东亚宽度列对齐、状态图标与关注计数摘要均与定稿一致，已删除 `/tmp/agent-hud-check`。剩余差异：无。
  - T06（定稿 `final-cli-v1.html` 页签 4）：实跑 `zh-CN` `path status`、`init --detect`、`config inspect`、`config themes`、`uninstall --plan`（及 `--purge all` 动态展示全部 5 类 Phase B 清理目标）、`en` `path status` 与 `NO_COLOR=1 init --detect`（0 条 ANSI 序列）；自查中修正两处呈现细节（`path status` 未就绪时不展示 `symlink → stable` 假连接箭头，`init --detect` 仅在稳定二进制真实有效入 PATH 且无遮蔽时标注“程序已安装并在 PATH 中”），已删除 `/tmp/agent-hud-check`。剩余差异：无（`uninstall --plan --purge all` 按 `final-cli-v1-mapping.md` 已知偏差 #4 动态呈现全部 5 类清理目标）。
