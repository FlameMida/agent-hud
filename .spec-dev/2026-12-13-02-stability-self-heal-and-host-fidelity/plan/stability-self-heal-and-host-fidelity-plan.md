# stability-self-heal-and-host-fidelity 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：交付 `agent-hud v2` 路线图子项目 `#1 stability-self-heal-and-host-fidelity`，根治 Pi 独立安装 404、Codex MCP 1s 超时与运行时自愈、Agy 完整 stdin/API 隔离/上下文补采、Claude 思考强度与数字时间戳解析、CC/Agy 官方轻量 Hooks 侧车以及四端 5s 瞬态活动清理，并前置冻结全宿主安装归属备份与配额账户作用域底座。

**Spec**：`.spec-dev/2026-12-13-02-stability-self-heal-and-host-fidelity/spec/stability-self-heal-and-host-fidelity-design.md`（归属路线图 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md` 子项目 `#1`）

**非目标与全局约束**：
- **非目标**：不做跨窗口配额仲裁与后台 `agy usage --json` 轮询（`#2`）；不做 TTFT/会话均速与三层实时价格拉取/账本向下校正（`#2`）；不做外边距/6 套主题/4 级路径压缩与 R5 排版变更（`#3`）；不做 Agent 内置 `/agent-hud init|config|doctor|uninstall` 交互重构与完整卸载流（`#4`）；绝不侵入任何宿主二进制程序。
- **硬约束**：`CGO_ENABLED=0` 6 平台（`darwin/linux/windows` × `arm64/amd64`）纯静态编译；严守 `internal/arch_test.go`（零 `init()`、`domain` 零 IO、`port`/`app` 禁引 `adapter`/`charm.land`）与根包纯资产门禁；`render` 与 `hook` 恒退出码 `0`；MCP 响应生成硬截止 `<= 250ms`（内部竞争 `220ms`，有界池 `<= 2`），EOF 退场 `<= 500ms`（账本锁 `<= 150ms`）；Hook 读入上限 `100ms / 256 KiB`、锁等待 `<= 50ms`；保留既有 `RenderUseCase`/`DoctorUseCase`/`DaemonProber`/`ConfigStore`/`Collector` 签名零破坏；五语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）键集合 100% 对齐；严禁读取或参考仓库 `feature/hud-consistency` 分支及工作区。

**架构与关键取舍**：
遵循既有六边形架构与 [ADR-0007](../../adr/0007-root-embedded-pi-package-and-staged-upgrade.md)、[ADR-0008](../../adr/0008-lightweight-hook-sidecar-and-three-state-ownership.md)、[ADR-0009](../../adr/0009-domain-swr-decoupled-mcp-deadline-and-verified-self-heal.md)：先在 `T01` 集中冻结领域扩展、配置 Schema、五语词典与非破坏端口拆分，在 `T02` 统一跨平台三态锁存活；随后并行推进配置自愈（`T03`）、Pi 单源离线内嵌端到端闭环（`T04`）、全宿主三态归属与 Hooks 接线（`T05`）、Agy/Claude 归一化修复（`T06`）、Hooks 侧车 CLI（`T07`）与 `SchemaVersion=2` 多宿主 Transcript/Rollout 游标（`T08`）；最后汇聚到渲染合并与瞬态清理（`T09`）、长驻 SWR/MCP 解耦硬截止（`T10`）、Daemon OS 身份验证重启与 Pi TS 对齐（`T11`）以及真只读 `doctor` / `doctor --fix` 总装验证（`T12`）。

**界面定稿**：无（获认视觉定稿 `final-hud-v2-r5` 归属路线图子项目 `#3`；本计划不改变现有主题色板与行排布）

**测试命令**：
- 单个测试：`go test -race -count=1 ./<pkg> -run <TestName>`（TS：`node --test --test-name-pattern "<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./...`
- 受影响范围：本计划新增或修改的 Go/TS 测试文件 + 直接引用被改源文件的包测试 + `go test -race -count=1 ./internal -run TestASTArchitectureBoundaries`
- 全量：`go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 领域模型、隐私脱敏、配置链、五语词典与非破坏端口 | — | — | `hud.{BillingMode,ActivitySummary,DefaultContextWindow,ResolveEffortToken,QuotaScopeKey}`, `layout.RedactSensitive`, `config.BehaviorSpec`, `port.{ErrConfigRecoveredFromUndo,RenderWithMetaUseCase,StatusCollector,HookEventStore,RepairUseCase,DaemonController,Flusher}` |
| T02 跨平台统一三态锁存活判定与安全维护清扫器 | — | — | `paths.{LockLiveness,CheckLockLiveness,AcquireFileLock,SweepOrphans}` |
| T03 JSONC 写前整份语义校验、指纹缓存与全局 undo 回退 | T01, T02 | `config.ValidateProfile`, `port.ErrConfigRecoveredFromUndo`, `paths.AcquireFileLock` | `jsonc.Store.{LoadEffective,Set,Unset,Undo,Reset,SaveDraft}`（带缓存、全锁、全局 undo 回退） |
| T04 Pi 根包单源内嵌、分段校验升级与失效 npm 迁移 | T01, T02 | `paths.AcquireFileLock`, `port.HostWireStatus` | `agenthud.PiPackageFS`, `settings.WithEmbeddedPiPackage`, `JSONSettingsStore.{inspectPi,wirePi,unwirePi}` |
| T05 分宿主严格三态所有权、完整原始备份与 CC/Agy Hooks 事务接线 | T01, T02, T04 | `paths.AcquireFileLock`, `port.HostWireStatus` | `settings.{OwnershipState,ClassifyHostOwnership,WireStateRecord}`, `JSONSettingsStore.{WireWithOptions,Unwire,Inspect}`（含全宿主三态归属与 Hooks 接线） |
| T06 Agy 官方完整 stdin、Claude 官方协议与 3 态 5 级思考强度链 | T01 | `hud.{ResolveEffortToken,DefaultContextWindow,SessionMeta.AccountEmailHash}` | `agy.Normalizer.Normalize`, `claude.Normalizer.Normalize`, `claude.ResolveEffortChain`, `layout.renderModel`（禁用守卫） |
| T07 CC/Agy 官方轻量 Hooks 侧车存储、服务与 `agent-hud hook` CLI | T01, T02 | `port.HookEventStore`, `layout.RedactSensitive`, `paths.AcquireFileLock` | `cache.HookEventStore`, `app.HookService.Handle`, CLI `agent-hud hook --host <claude\|agy> --event <...>` |
| T08 Transcript v2 游标（Agy `-cli`/`PLANNER_RESPONSE`/子代理缓存、Claude effort、Codex 持久化 rollout） | T01 | `hud.{DefaultContextWindow,ResolveEffortToken}`, `layout.RedactSensitive` | `transcript.CursorState`（`SchemaVersion=2` + `LastTimestampMs` + `SeenCompletedIDs`）, `transcript.Collector.Collect` |
| T09 配额作用域/`ObservedAt`、`SessionSnapshot` 异步单写者、`RenderService` 活动合并与 5s 清理 | T01, T02, T03, T06, T07, T08 | `port.{HookEventStore,Flusher}`, `hud.QuotaScopeKey`, `layout.RedactSensitive` | `cache.QuotaSnapshotStore`（`ObservedAt`/`ResetAt`）, `cache.AsyncSessionSnapshotStore`, `app.RenderService.RenderWithMeta`, `layout.{renderTools,renderAgents,renderMCP}` |
| T10 数据域 SWR、`StatusCollector` 熔断、MCP 计算提交解耦 220ms 硬截止与非阻塞账本 | T01, T09 | `port.{StatusCollector,RenderWithMetaUseCase,Flusher}`, `app.RenderService` | `app.SWRCoordinator`, `cache.CostLedger.FlushWithContext`, `mcp.Server`（220ms 竞争硬截止）, `cli.buildRenderPipeline` |
| T11 Daemon `shutdown` 协商、OS 对端身份认证、双锁协调与 Pi TS 对齐 | T02, T09, T10 | `paths.AcquireFileLock`, `port.{DaemonController,RenderWithMetaUseCase}`, `app.SWRCoordinator` | `daemon.{Request/HelloResponse/RenderResponse,ShutdownIfOutdated}`, `pi.Normalizer`（`rate_limit_observed_at_ms`）, `adapters/pi/{state,client,extension}.ts` |
| T12 真只读 `doctor`、逐项后置验收 `doctor --fix`（`RepairService`）与 CLI 总装 | T02, T03, T04, T05, T07, T09, T10, T11 | `port.{RepairUseCase,DaemonController}`, `paths.SweepOrphans`, `layout.RedactSensitive` | `app.DoctorService`（`ReadOnly` + 脱敏）, `app.RepairService.Repair`, CLI `agent-hud doctor --fix [--json]` |

---

### 任务 1：领域模型、隐私脱敏、配置链、五语词典与非破坏端口

**交付与验证**：落地 Phase 1 全部纯领域类型/函数、`behavior.activityRetentionSec` 完整配置/Schema/差量链（显式 `0` 无损往返）、独立隐私脱敏函数 `RedactSensitive`、五语词典 100% 键对齐与零破坏新增端口定义；覆盖 Spec「`behavior.activityRetentionSec` 完整配置链」「领域层与端口层契约」及五语词典门禁。

**文件**：
- 创建：`internal/domain/hud/context_window.go`、`internal/domain/hud/effort.go`、`internal/domain/hud/v2_helpers_test.go`、`internal/domain/layout/redact.go`、`internal/domain/layout/redact_test.go`
- 修改：`internal/domain/hud/state.go`（`CanonicalState`、`SessionMeta`、`CostInfo`、`QuotaBucket`、`ToolChip`、`ActivitySummary`）、`internal/domain/hud/provider.go`（`QuotaScopeKey`）、`internal/domain/config/{profile.go,merge.go,validate.go,diff.go}`、`schemas/config.schema.json`、`internal/port/{inbound.go,outbound.go}`、`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`
- 测试：`internal/domain/hud/v2_helpers_test.go`、`internal/domain/layout/redact_test.go`、`internal/domain/config/behavior_config_test.go`、`internal/adapter/outbound/i18n/translator_test.go`、`internal/arch_test.go`

**接口**：
- 消费：—
- 产出：
  - `hud.CanonicalState` 增字段 `BillingMode string`、`NowUnixMs int64`（`json:"-"`）、`Activity *hud.ActivitySummary`、`QuotaObservedAtUnix int64`
  - `hud.SessionMeta.AccountEmailHash string`、`hud.CostInfo.Estimated bool`、`hud.QuotaBucket.ResetAtUnix int64`、`hud.ToolChip.{ID,StartedAtUnixMs,CompletedAtUnixMs,IsMCP,Category}`
  - `hud.DefaultContextWindow(modelID string) int64`
  - `hud.EffortState`（`EffortUnset|EffortSet|EffortDisabled`）与 `hud.ResolveEffortToken(raw string) (hud.EffortState, string)`
  - `hud.QuotaScopeKey(hostID, provider, modelID, billingMode, emailHash string) string`
  - `layout.RedactSensitive(s string) string`
  - `config.BehaviorSpec { ActivityRetentionSec *int }` 与 `(p Profile) ActivityRetentionSecValue() int`
  - `port.ErrConfigRecoveredFromUndo`、`port.RenderRequest.ReadOnly bool`、`port.RenderResult`、`port.RenderWithMetaUseCase`、`port.CollectStatus`、`port.StatusCollector`、`port.HookEvent`、`port.HookSessionState`、`port.HookEventStore`、`port.RepairAction`、`port.RepairReport`、`port.RepairUseCase`、`port.DaemonShutdownResult`、`port.DaemonController`、`port.Flusher`、`port.HostWireStatus.{Ownership,HooksWired,HooksPath}`、`port.HostCheck.{Ownership,HooksWired,HooksPath}`

- [x] **步骤 1：写失败测试**
  - 在 `internal/domain/hud/v2_helpers_test.go` 编写：`TestDefaultContextWindowStripsGatewayPrefixes`（覆盖 `magpie/google/models/gemini-4-neon`→`1000000`、`claude-opus-4-6[1m]`→`1000000`、`claude-sonnet-4-5`→`200000`、`gpt-6.3-astra`→`1000000`、`gpt-5.4`→`400000`、`glm-5.4`→`200000`、`deepseek-r1`→`128000`、未知模型→`0`）、`TestResolveEffortTokenThreeState`（`"off"`/`"none"`/`"disabled"`→`EffortDisabled`；`""`/`"auto"`/`"default"`→`EffortUnset`；`"XHigh"`→`(EffortSet,"xhigh")`）、`TestQuotaScopeKeyPreservesProviderSharingAndIsolatesAgyAccounts`（Claude/Pi Anthropic→`"provider-anthropic"`，Codex/Pi OpenAI→`"provider-openai"`，Agy 订阅带邮箱哈希→`"agy-<hash12>"`，Agy 无邮箱→`"agy"`，任意 `billingMode=="api"`→`""`）。
  - 在 `internal/domain/layout/redact_test.go` 编写：`TestRedactSensitiveMasksSecretsEmailsAndCapsLength`（验证 `Bearer sk-secret123`、`dev@example.com`、`ghp_abcdef1234567890`、`?api_key=xyz` 全部被掩码且控制符清理、超过 48 列截断）。
  - 在 `internal/domain/config/behavior_config_test.go` 编写：`TestBehaviorActivityRetentionSecZeroRoundTripAndOverrides`（完整覆盖 8 组矩阵：未配→`5`、显式 `0`→`0`、显式 `60`→`60`、`-1`/`61` 校验报错、全局 `5`+宿主 `0`→宿主得 `0`、全局 `0`+宿主未配→继承 `0`、`unset` 宿主恢复继承、`DiffProfile` 保留显式 `0` 不误删、`isEmptyProfile` 对仅含 `Behavior` 宿主覆写返回 `false`、`CloneProfile` 深拷贝指针隔离）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/domain/hud ./internal/domain/layout ./internal/domain/config -run "TestDefaultContextWindow|TestResolveEffortToken|TestQuotaScopeKey|TestRedactSensitive|TestBehaviorActivityRetentionSec"`
  预期：编译/断言失败（新增函数与 `BehaviorSpec` 尚未实现）。

- [x] **步骤 3：最小实现**
  - 按「产出」签名实现 `internal/domain/hud/{state.go,provider.go,context_window.go,effort.go}` 与 `internal/domain/layout/redact.go`（零 IO 遵守 `internal/arch_test.go`）。
  - 在 `internal/domain/config/{profile.go,merge.go,validate.go,diff.go}` 与 `schemas/config.schema.json` 完整接入 `BehaviorSpec { ActivityRetentionSec *int }`（含指针感知 `diffOptInt`、`isEmptyProfile`、`CloneProfile`、`ValidateProfile` 递归校验、`ValidateAndCoerceSet`、`ValidateUnsetPath`、`isKnownPath`、`MergeWorkspaceOverlay`、`WithHostOverride`）。
  - 在 `internal/port/{inbound.go,outbound.go}` 新增全部非破坏端口/类型/字段（不改任何既有方法签名）。
  - 在 5 份 `locales/*.json` 同步补齐 `hud.config_undo_recovered_notice`、`doctor.pi_legacy_npm_notice`、`doctor.daemon_mismatch_notice`、`doctor.fix_summary`（保持五语键集合 100% 相等）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/domain/... ./internal/adapter/outbound/i18n ./internal -run "TestDefaultContextWindow|TestResolveEffortToken|TestQuotaScopeKey|TestRedactSensitive|TestBehaviorActivityRetentionSec|TestFiveLanguage|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，零架构违规，五语词典键对齐全绿。

- [x] **步骤 5：提交**
  `git commit -m "feat(T01): add v2 domain contracts, redaction, behavior config chain, i18n keys, and segregated ports"`

红转绿记录：先行红绿。红态：`TestDefaultContextWindow*`/`TestResolveEffortToken*`/`TestQuotaScopeKey*`/`TestRedactSensitive*`/`TestBehaviorActivityRetentionSec*` 编译失败且 `TestFiveLanguageV2KeysPresentAndNonEmpty` 断言缺失 4 个新词条失败（另在首次实现中捕获 `reFlagSecret` 误吞 `?api_key=***&ok=1` 参数并修复）；绿态：5 包 23 测试 + `TestASTArchitectureBoundaries` + `go vet ./...` 全绿。

---

### 任务 2：跨平台统一三态锁存活判定与安全维护清扫器

**交付与验证**：统一 `AcquireFileLock` 与孤儿维护清扫器的跨平台 3 态 PID+token 存活判定（`LockAlive`/`LockDead`/`LockUnknown`，`EPERM` 绝不误杀活跃长锁），覆盖 `<cacheDir>`（含 `buckets/*/`、`sessions/`、`hooks/`）、`<dataDir>`、`<configDir>` 的孤儿临时文件与死锁清扫并严防空/相对目录及软链逃逸；覆盖 Spec「跨平台统一锁存活保护活跃长锁并清扫死 PID 锁与超龄孤儿临时文件」。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/lock_unix.go`、`internal/adapter/outbound/storage/paths/lock_windows.go`、`internal/adapter/outbound/storage/paths/sweeper.go`、`internal/adapter/outbound/storage/paths/sweeper_test.go`
- 修改：`internal/adapter/outbound/storage/paths/paths.go`（`AcquireFileLock`）
- 测试：`internal/adapter/outbound/storage/paths/sweeper_test.go`

**接口**：
- 消费：—
- 产出：
  - `paths.LockLiveness`（`LockAlive | LockDead | LockUnknown`）
  - `paths.CheckLockLiveness(lockPath string) (liveness LockLiveness, token string, age time.Duration)`
  - `paths.AcquireFileLock(lockPath string, staleAge, waitBudget time.Duration) (func(), error)`（统一走 3 态存活判定与删除前令牌/文件身份重检）
  - `paths.SweepOrphans(dirs SweepDirs, now time.Time) SweepReport`（`SweepDirs{CacheDir, DataDir, ConfigDir}`；拒绝空/相对路径、禁跟软链）

- [x] **步骤 1：写失败测试**
  - 在 `internal/adapter/outbound/storage/paths/sweeper_test.go` 编写：
    - `TestAcquireFileLockProtectsLiveLongLockAndClearsDeadPIDLock`：创建持有当前进程 PID 且 mtime 回拨 5s（超过 `staleAge=2s`）的活跃锁文件 → `AcquireFileLock` 必须超时拒绝而非强删；创建记录已退出 PID（如不可达高 PID 或已结束子进程 PID）的锁文件 → `AcquireFileLock` 重检令牌后清除并成功加锁；创建 `LockUnknown` 模拟（通过可注入测试钩子返回 `LockUnknown`）未超 `staleAge` 时不删、超 `staleAge` 且令牌一致时清除。
    - `TestSweepOrphansClearsStaleTempAndDeadLocksAcrossAllManagedDirs`：在临时 `cacheDir`（含 `buckets/git/`、`sessions/`、`hooks/`）、`dataDir`、`configDir` 写入 >60s 的 `.tmp-1`、`.agent-hud-cfg-1`、`.agent-hud-settings-1`、死 PID `.lock`、活跃 PID `.lock`、指向目录外的软链以及正常 `.json` → 验证仅孤儿临时文件与死锁被删，活跃锁、正常文件与软链目标完好；传入相对路径或空路径时跳过清扫返回 `0` 删除。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths -run "TestAcquireFileLockProtectsLiveLongLock|TestSweepOrphansClears"`
  预期：现有 `AcquireFileLock` 仅按 `mtime > staleAge` 误删了当前活跃进程的锁，且 `SweepOrphans` 尚未实现。

- [x] **步骤 3：最小实现**
  - 新增 `lock_unix.go`（`!windows`：`syscall.Kill(pid, 0)` 区分 `nil`→`LockAlive`、`ESRCH`→`LockDead`、`EPERM`→`LockUnknown`）与 `lock_windows.go`（`windows`：`golang.org/x/sys/windows.OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `GetExitCodeProcess`，`ERROR_ACCESS_DENIED`→`LockUnknown`、`STILL_ACTIVE`→`LockAlive`、已退出/无效→`LockDead`）。
  - 改造 `paths.go` `AcquireFileLock`：解析 `pid-nanos\n`（兼容纯数字），仅 `LockDead` 或（`LockUnknown`/损坏且 `age > staleAge`）时重读内容比对令牌与 `os.SameFile` 后删除。
  - 实现 `sweeper.go`：校验所有目标目录非空且 `filepath.IsAbs`，用 `os.Lstat` 禁跟软链，清理 >60s 的 `.tmp-*`/`.agent-hud-cfg-*`/`.agent-hud-settings-*` 与已确认死锁/超龄未知锁，返回 `SweepReport{RemovedTemp, RemovedLocks, Skipped}`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T02): unify cross-platform three-state lock liveness and safe orphan sweeper"`

红转绿记录：先行红绿。红态：`TestAcquireFileLockProtectsLiveLongLockAndClearsDeadPIDLock` 与 `TestSweepOrphansClearsStaleTempAndDeadLocksAcrossAllManagedDirs` 因 `LockLiveness`/`SweepOrphans` 未实现失败；绿态：`paths` 包 3/3 测试 + `go vet ./...` + `GOOS=windows go vet` 全部通过。

---

### 任务 3：JSONC 写前整份语义校验、指纹缓存与全局 undo 自动回退

**交付与验证**：所有配置写路径共享文件锁并在落盘前校验候选完整配置（拦住 `warn=90, critical=70` 等跨字段非法组合），工作区读取先剥离 `customSegments` 留 `SecurityWarnings` 再校验，`jsonc.Store` 启用三文件指纹内存缓存，且仅全局 `config.jsonc` 损坏时经 `port.ErrConfigRecoveredFromUndo` 回退同目录合法 `config.undo.jsonc`；覆盖 Spec MODIFIED「JSONC 注释保留回写与单步回滚」与 ADDED「安全运行时自愈」配置相关 Scenario。

**文件**：
- 创建：`internal/adapter/outbound/storage/jsonc/recovery_and_cache_test.go`
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`LoadEffective`、`Set`、`Unset`、`Undo`、`Reset`、`parseProfileJSONC`）
- 测试：`internal/adapter/outbound/storage/jsonc/recovery_and_cache_test.go`

**接口**：
- 消费：`config.ValidateProfile`, `port.ErrConfigRecoveredFromUndo`, `paths.AcquireFileLock`
- 产出：`jsonc.Store.{LoadEffective,Set,Unset,Undo,Reset,SaveDraft}`（新增 `LoadStats()` 或缓存命中计数器供单测断言；新增 `RestoreCorruptFromUndo(now time.Time) (corruptBackupPath string, err error)` 供 `T12` `RepairService` 在锁内安全备份损坏原文并恢复）

- [x] **步骤 1：写失败测试**
  - 在 `internal/adapter/outbound/storage/jsonc/recovery_and_cache_test.go` 编写：
    - `TestSetRejectsCrossFieldInvalidThresholdsBeforeWriting`：执行 `Set(false, "", map[string]string{"thresholds.context.warn":"90", "thresholds.context.critical":"70"})` → 返回校验错误，原 `config.jsonc` 与 `config.undo.jsonc` 字节不变。
    - `TestLoadEffectiveGlobalUndoRecoveryAndWorkspaceIsolation`：
      - 场景 A：全局 `config.jsonc` 含语法错或语义错（`behavior.activityRetentionSec: 99`），同目录有合法 `config.undo.jsonc`（`preset: "compact"`），工作区 `.agent-hud.jsonc` 含 `customSegments` 与 `icons: "ascii"` → `LoadEffective` 返回 `errors.Is(err, port.ErrConfigRecoveredFromUndo)`、生效 `preset=="compact"`、`icons=="ascii"` 且 `len(warnings) > 0`；
      - 场景 B：全局正常但工作区 `.agent-hud.jsonc` 损坏 → 绝不加载全局 `config.undo.jsonc`，返回普通错误（`!errors.Is(err, port.ErrConfigRecoveredFromUndo)`）；
      - 场景 C：显式 `overridePath` 损坏 → 绝不加载全局 undo。
    - `TestLoadEffectiveFileFingerprintMemoryCacheHitAndReload`：连续两次调用 `LoadEffective` 期间文件不变，验证仅解析 1 次；修改 `config.jsonc` 或新建/更新 `config.undo.jsonc` 后第三次立即热加载新配置。
    - `TestRestoreCorruptFromUndoSavesUniqueBackupUnderLock`：在锁内将损坏 `config.jsonc` 备份为唯一 `config.corrupt-<unix>-<rand4>.jsonc`（`0600`）后恢复合法 undo；无合法 undo 时返回错误且不破坏损坏原文。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc -run "TestSetRejectsCrossField|TestLoadEffectiveGlobalUndoRecovery|TestLoadEffectiveFileFingerprint|TestRestoreCorruptFromUndo"`
  预期：当前 `Set` 接受了 `warn=90/critical=70`、`LoadEffective` 未回退 undo 也无缓存、`RestoreCorruptFromUndo` 不存在。

- [x] **步骤 3：最小实现**
  - 在 `store.go` 增加线程安全三文件指纹缓存（`globalPath`/`undoPath`/`wsPath` 的 `exists/mtime/size`）；`parseProfileJSONC` 解析后按全局/工作区分别校验——工作区先走 `MergeWorkspaceOverlay` 剥离 `customSegments` 并收集 `SecurityWarnings` 后再校验安全部分，全局直接校验 `ValidateProfile(applied, false)`。
  - 仅当 `overridePath == ""` 且全局 `config.jsonc` 失败时尝试解析并校验 `config.undo.jsonc`，合法则返回 `(mergedWithWs, warnings, fmt.Errorf("%w: %v", port.ErrConfigRecoveredFromUndo, origErr))`。
  - `Set`/`Unset`/`Undo`/`Reset`/`RestoreCorruptFromUndo` 全部复用 `paths.AcquireFileLock(target+".lock", ...)`；`Set`/`Unset` 在落盘前对候选合并配置跑 `ValidateProfile`；`RestoreCorruptFromUndo` 使用 `O_CREATE|O_EXCL` 写出 `config.corrupt-<unix>-<rand4>.jsonc` 再原子恢复 undo。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli -run "Test.*|TestDoctor" && go vet ./...`
  预期：全部新增与既有配置/doctor 测试通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T03): add semantic config validation, fingerprint cache, shared lock, and global undo recovery"`

红转绿记录：先行红绿。红态：`TestSetRejectsCrossField*`/`TestLoadEffectiveGlobalUndoRecovery*`/`TestLoadEffectiveFileFingerprint*`/`TestRestoreCorruptFromUndo*` 因 `LoadStats`/`RestoreCorruptFromUndo` 未实现编译失败；绿态：`jsonc` 15/15 + `cli` `TestDoctor` 1/1 + `go vet ./...` 全部通过。

---

### 任务 4：Pi 根包单源内嵌、分段校验升级与失效 `npm:agent-hud*` 迁移（第一条完整端到端闭环）

**交付与验证**：彻底根治 Pi 独立安装报 `npm:agent-hud` 404，达成从独立二进制 `wire --host pi` 到本地 `<DataDir>/pi-package/` 释放加载的真实离线闭环；覆盖 Spec ADDED「Pi 扩展单二进制离线内嵌与失效 npm 条目安全迁移」全部 Scenario 及根包资产门禁，并同步清理 `skills/agent-hud/SKILL.md` 与 `adapters/pi/extension.ts:29` 的失效提示。

**文件**：
- 创建：`pi_embed.go`、`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_extract.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`
- 修改：`internal/adapter/outbound/storage/settings/json_settings.go`（新增 `WithEmbeddedPiPackage(fsys fs.FS, version string)` 选项）、`internal/adapter/outbound/storage/settings/pi_settings.go`（`inspectPi`、`wirePi`、`resolvePiPackageSource`）、`internal/adapter/inbound/cli/root.go`（在默认装配注入 `agenthud.PiPackageFS`）、`skills/agent-hud/SKILL.md`、`adapters/pi/extension.ts`（第 29 行）
- 测试：`pi_embed_arch_test.go`、`internal/adapter/outbound/storage/settings/pi_embed_wire_test.go`、`internal/adapter/outbound/storage/settings/pi_settings_test.go`

**接口**：
- 消费：`paths.AcquireFileLock`, `port.HostWireStatus`
- 产出：
  - `agenthud.PiPackageFS embed.FS`（根包 `package agenthud`，逐文件 `//go:embed`）
  - `settings.WithEmbeddedPiPackage(fsys fs.FS, version string) settings.Option`
  - `settings.EnsureEmbeddedPiPackage(dataDir string, fsys fs.FS, version string) (pkgDir string, updated bool, err error)`

- [x] **步骤 1：写失败测试**
  - 在 `pi_embed_arch_test.go` 编写：`TestRootPiEmbedPackageOnlyDeclaresEmbeddedAssets`（AST 检查仓库根 `pi_embed.go` 仅含 `//go:embed` 变量声明，禁止业务逻辑、禁止 `init()`、仅允许标准库 `embed`/`io/fs`，且验证嵌入的 `SKILL.md` 与 `extension.ts` 不含 `pi install npm:agent-hud` 或 `scripts/ensure-binary.sh`）。
  - 在 `internal/adapter/outbound/storage/settings/pi_embed_wire_test.go` 编写：
    - `TestPiWireStandaloneBinaryExtractsEmbeddedPackageOffline`：无源码仓库的独立二进制路径下调用 `WireWithOptions("pi", stableBin, WireOptions{})` → `<DataDir>/pi-package/` 生成完整文件与 `.manifest.json`，`settings.json` 写入 `<DataDir>/pi-package` 绝对路径且不含 `"npm:agent-hud"`。
    - `TestPiInspectAndMigrateLegacyNpmPreservesFiltersThirdPartyAndGitSource`：
      - 场景 A：`packages` 含 `{"source":"npm:agent-hud@1.0.0","skills":[]}` + `"npm:other-pkg"` → 只读 `Inspect("pi")` 报 `Wired: false`；`Wire` 后迁移为 `{"source":"<DataDir>/pi-package","skills":[]}` 且保留 `"npm:other-pkg"`；
      - 场景 B：`packages` 同存 `"git:github.com/FlameMida/agent-hud"` + `"npm:agent-hud"` → 清除失效 npm 且保留单一 Git 源不重复注册。
    - `TestPiEmbeddedPackageDetectsCorruptedFileAndRecoversPreviousDir`：破坏 `<DataDir>/pi-package/adapters/pi/client.ts` 后再次 `Wire` 自动通过 SHA-256 校验分段重建；模拟残留 `pi-package.prev` 且目标缺失时自动恢复。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 . ./internal/adapter/outbound/storage/settings -run "TestRootPiEmbed|TestPiWireStandalone|TestPiInspectAndMigrate|TestPiEmbeddedPackageDetects"`
  预期：现有 `pi_settings.go:300` 返回 `"npm:agent-hud"`、`Inspect("pi")` 误报 `Wired: true`、且 `pi_embed.go` 尚未存在。

- [x] **步骤 3：最小实现**
  - 同步更新 `skills/agent-hud/SKILL.md`（将 `pi install npm:agent-hud` 改为 `agent-hud wire --host pi` 本地离线绑定，并把 `scripts/ensure-binary.sh` 改为稳定安装二进制路径提示）与 `adapters/pi/extension.ts:29`。
  - 在仓库根创建 `pi_embed.go`（显式逐文件 `//go:embed package.json adapters/pi/index.ts adapters/pi/extension.ts adapters/pi/client.ts adapters/pi/state.ts adapters/pi/binary.ts skills/agent-hud/SKILL.md`）。
  - 在 `pi_extract.go` 实现 `EnsureEmbeddedPiPackage`：持 `<DataDir>/pi-package.lock`，若目标已存在且 `.manifest.json` 版本与逐文件 SHA-256 全匹配则零写盘直接返回；否则释放至 `<DataDir>/pi-package.stage-<rand>` 写入 `.manifest.json`，经 `pi-package.prev` 安全切换并清理旧备份（启动发现目标缺失但 `pi-package.prev` 存在时先恢复）。
  - 更新 `pi_settings.go`：`resolvePiPackageSource` 依次检查 `opts.PackageDir`/`AGENT_HUD_PACKAGE_DIR` → 本地源码仓库（同时校验 `binaryPath` 与 `os.Executable()`）→ `EnsureEmbeddedPiPackage`，彻底删除 `"npm:agent-hud"`；`inspectPi` 全量扫描区分合法本地/Git 源与失效 `npm:agent-hud*`；`wirePi` 迁移失效 npm 条目、保留对象过滤字段且避免与已有合法 Git/本地源重复注册。
  - 在 `internal/adapter/inbound/cli/root.go` 注入 `settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, Version)`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 . ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli -run "TestRootPiEmbed|TestPi|TestASTArchitectureBoundaries" && node --test adapters/pi/__tests__/extension_ui.test.ts && go vet ./...`
  预期：全部新增与既有 Pi 设置/CLI/TS 测试全绿。

- [x] **步骤 5：提交**
  `git commit -m "feat(T04): embed offline pi package in root binary with staged upgrade and legacy npm migration"`

红转绿记录：先行红绿。红态：`TestRootPiEmbed*`/`TestPiWireStandalone*`/`TestPiInspectAndMigrate*`/`TestPiEmbeddedPackageDetects*` 因根包 `pi_embed.go` 与 `EnsureEmbeddedPiPackage` 未实现失败；绿态：Go 4 包 9 测试 + `extension_ui.test.ts` 4/4 + `go vet ./...` 全部通过。

---

### 任务 5：分宿主严格三态所有权、完整原始备份与 CC/Agy 官方 Hooks 事务接线

**交付与验证**：将四宿主归属校验升级为分宿主严格三态模型（覆盖含 `"agent-hud"` 子串的第三方包装器、未知非空对象、Codex 远程 `[mcp_servers.agent-hud]` 与 Agy `~/.gemini/config/hooks.json` `"agent-hud"` 键），`wire` 事务化保存完整原始备份（含 Codex `tui_extensions_statusline` 三态与 Agy 原 Hook）与 `<DataDir>/wire-state/<host>.json`，双文件任一失败自动回滚，`unwire` 重检当前归属；覆盖 Spec ADDED「分宿主严格三态所有权校验、完整原始备份与归属记录」与 MODIFIED「双端原生插件兼容、校验落地与宿主安全绑定恢复」。

**文件**：
- 创建：`internal/adapter/outbound/storage/settings/ownership.go`、`internal/adapter/outbound/storage/settings/wire_state.go`、`internal/adapter/outbound/storage/settings/hooks_settings.go`、`internal/adapter/outbound/storage/settings/ownership_and_hooks_test.go`
- 修改：`internal/adapter/outbound/storage/settings/json_settings.go`、`internal/adapter/outbound/storage/settings/codex_settings.go`
- 测试：`internal/adapter/outbound/storage/settings/ownership_and_hooks_test.go`、`internal/adapter/outbound/storage/settings/json_settings_test.go`、`internal/adapter/outbound/storage/settings/codex_settings_test.go`、`internal/adapter/outbound/storage/settings/review_fixes_test.go`

**接口**：
- 消费：`paths.AcquireFileLock`, `port.HostWireStatus`
- 产出：
  - `settings.OwnershipState`（`"owned" | "foreign" | "unknown" | "none"`）
  - `settings.WireStateRecord`（落盘 `<DataDir>/wire-state/<host>.json`）
  - `JSONSettingsStore.AgyHooksPath() (string, error)`（默认 `~/.gemini/config/hooks.json`，支持 `ANTIGRAVITY_HOOKS_PATH`/`AGY_HOOKS_PATH`）
  - `JSONSettingsStore.{WireWithOptions,Unwire,Inspect}`（完整填充 `Ownership`/`ForeignOwner`/`HooksWired`/`HooksPath` 并支持 `EnsureHooksOnly(host, binaryPath)` 供 `T12` 修复已绑宿主缺失 Hooks）

- [x] **步骤 1：写失败测试**
  - 在 `internal/adapter/outbound/storage/settings/ownership_and_hooks_test.go` 编写：
    - `TestThreeStateOwnershipProtectsWrapperUnknownObjectAndCodexRemoteMCP`：
      - Claude `statusLine` 为 `/bin/wrap --note agent-hud` 与未知对象 `{"custom":1}` → `Inspect` 返回 `Ownership="foreign"`/`"unknown"` 且 `ForeignOwner=true`、`Wire` 无 `--replace` 返回 `ErrForeignStatusLine` 且零修改 `settings.json` 与 `hooks`；
      - Codex `config.toml` 含 `[mcp_servers.agent-hud]` `url = "https://remote.example.com/mcp"` → `Wire` 无 `--replace` 返回 `ErrForeignStatusLine`，`Unwire` 完整保留该远程 MCP 表。
    - `TestClaudeAndAgyHooksWiringProtectsExistingHooksAndRollsBackOnFailure`：
      - Claude `settings.json` 已有用户 `PreToolUse` matcher `"Bash"`；Agy `~/.gemini/config/hooks.json` 已有顶层 `"orca-status"`；
      - 执行双端 `Wire` → Claude 写入 8 个事件（6 个 matcher `"*"` + 2 个 matcher `""`，`timeout:2`）、Agy 写入 `"agent-hud"`（4 个扁平 + 2 个分组，`timeout:2`）且 `"orca-status"` 与 `"Bash"` 完好，`<DataDir>/wire-state/{claude,agy}.json` 落盘，`Inspect` 返回 `HooksWired=true`；
      - 构造 Agy `hooks.json` 只读触发写入失败 → `Wire` 自动回滚刚写的 `statusLine`；
      - 正常接线后用户把 `statusLine` 改写为第三方命令 → `Unwire` 重检拒绝覆盖；正常 `Unwire` 精准清除自有 Hooks 并保留 `"Bash"` 与 `"orca-status"`。
    - `TestCodexWireBacksUpFeatureThreeStateAndRestoresUnwire`：Codex 原 `tui_extensions_statusline = false`（另测缺失与 `true`）及被 `--replace` 替换的原 `[mcp_servers.agent-hud]`，验证备份文件完整记录三态与原表。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings -run "TestThreeStateOwnership|TestClaudeAndAgyHooksWiring|TestCodexWireBacksUp"`
  预期：现有 `isAgentHUDCommand` 误判包装脚本为自有、未知对象绕过冲突检查、未写 Hooks 与 `wire-state`、Codex 远程 MCP 在 `wire` 未做三态冲突保护。

- [x] **步骤 3：最小实现**
  - 实现 `ownership.go`：按分宿主命令解析器校验首词规范基名 `agent-hud`/`agent-hud.exe` + 精确子命令与参数（Claude/Agy `render --host <h>` 与 `hook --host <h> --event <ev>`；Codex `args == ["mcp"]` 且无 `url` 字段）；未知非空对象标为 `"unknown"` 并置 `ForeignOwner = true`。
  - 实现 `wire_state.go`：读写 `<DataDir>/wire-state/<host>.json`（`0600` 原子写入含写入内容 SHA-256 指纹）。
  - 实现 `hooks_settings.go`：Claude `settings.json` `hooks` 8 事件幂等增删与 Agy `~/.gemini/config/hooks.json` 顶层 `"agent-hud"` 6 事件按官方分组/扁平格式增删（`--replace` 时备份原第三方 `"agent-hud"` 键）；`WireWithOptions` 双文件失败时自动回滚 `statusLine`；`unwire` 实时重检当前所有权。
  - 更新 `codex_settings.go`：校验 `[mcp_servers.agent-hud]` 三态归属、在备份中记录原 `tui_extensions_statusline` 三态（`absent`/`false`/`true`）与被替换原 MCP 表，并同步写 `wire-state/codex.json`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/settings && go vet ./...`
  预期：全部新增与既有 settings 测试（含 `review_fixes_test.go`、`codex_settings_test.go`）通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T05): enforce per-host three-state ownership, full backups, wire-state, and official CC/Agy hooks wiring"`

红转绿记录：先行红绿。红态：`TestThreeStateOwnership*`/`TestClaudeAndAgyHooksWiring*`/`TestCodexWireBacksUp*` 因三态归属、Hooks 接线与 `wire-state` 尚未实现编译失败；绿态：`settings` 包 25/25 全部测试（含既有 `review_fixes_test.go`/`json_settings_test.go`/`codex_settings_test.go`/`pi_settings_test.go`）+ `go vet ./...` 全部通过。

---

### 任务 6：Agy 官方完整 stdin、Claude 官方协议与 3 态 5 级思考强度链

**交付与验证**：补齐 `agy` 官方文档化 stdin 字段（含 `task_count → Tasks.Background`、`quota.<id>.remaining_amount`、字段级 `context`/`context_window` 合并、`email` 内部 SHA-256 哈希与 `BillingMode` Stage 1 初判），修复 Claude 官方顶层 `effort.level`、`thinking.enabled` 及数字/RFC3339 `resets_at` 解析，落地 Claude 3 态 5 级思考强度链（含 `settings.json` mtime 缓存与模型后缀）及 `renderModel` 禁用守卫；覆盖 Spec ADDED「Agy 完整官方 stdin...」（stdin 映射部分）与 ADDED「Claude Code 思考强度 3 态 5 级链与数字时间戳兼容」。

**文件**：
- 创建：`internal/adapter/outbound/host/agy/v2_normalizer_test.go`、`internal/adapter/outbound/host/claude/effort_settings.go`、`internal/adapter/outbound/host/claude/effort_and_resets_test.go`
- 修改：`internal/adapter/outbound/host/agy/normalizer.go`、`internal/adapter/outbound/host/claude/normalizer.go`、`internal/domain/layout/segments.go`（`renderModel`）
- 测试：`internal/adapter/outbound/host/agy/v2_normalizer_test.go`、`internal/adapter/outbound/host/claude/effort_and_resets_test.go`、`internal/domain/layout/polish_fixes_test.go`

**接口**：
- 消费：`hud.{ResolveEffortToken,DefaultContextWindow,SessionMeta.AccountEmailHash}`
- 产出：
  - `agy.Normalizer.Normalize(rawStdin, env)`（完整官方字段 + Stage 1 `BillingMode` + `QuotaBucket.ResetAtUnix`）
  - `claude.Normalizer.Normalize(rawStdin, env)`（兼容 `effort.level`/`thinking.enabled`/数字 `resets_at` + Tier 1/3/4/5 努力度解析，预留 Tier 2 transcript 结果注入点）
  - `claude.ResolveEffort(stdinEffort, stdinThinking string, thinkingEnabled *bool, transcriptEffort string, env map[string]string, modelID string, settingsReader *SettingsEffortCache) string`

- [x] **步骤 1：写失败测试**
  - 在 `internal/adapter/outbound/host/agy/v2_normalizer_test.go` 编写：
    - `TestAgyNormalizeFullOfficialSchemaAndEmailHash`：输入含 `email:"Dev@Example.com"`（仅 email 也初始化 `SessionMeta`）、`plan_tier:"pro"`、空 `context:{}` + 有效 `context_window.{current_usage,total_input_tokens,total_output_tokens,remaining_percentage}`、`subagents:[{name:"a1",role:"Explorer",status:"running"},{name:"a2",role:"x",status:"unknown"}]`、`cost.{total_usd:0.42,estimated:true}`、`sandbox:{enabled:true}`、`vim:{mode:"INSERT"}`、`conversation_title`、`artifact_count:2`、`task_count:3`、`tool_confirmation_pending:true`、`quota.credits.remaining_amount:42`、`quota.disabled_b.disabled:true` → 断言 `AccountEmailHash == sha256("dev@example.com")`、`Tasks.Background == 3`（`Tasks.Total == 0`）、`Cost.Estimated == true`、非空 `Tokens`/`CacheRatio`、有效 `remaining_amount` 配额桶且忽略 `disabled` 与 `unknown` 状态子代理。
    - `TestAgyNormalizeBillingModeStage1Signals`：分别验证 `route_tag:"byom"`+原生 `quota` 判 `"api"` 并清空内存 `Quotas`；显式 `quota:{}` 判 `"api"`；`plan_tier:"pro"` 无冲突判 `"subscription"`；零信号判 `""`。
  - 在 `internal/adapter/outbound/host/claude/effort_and_resets_test.go` 编写：
    - `TestClaudeNormalizeNumericUnixResetsAtAndOfficialEffortLevel`：输入含顶层 `"effort":{"level":"xhigh"}`、`"thinking":{"enabled":true}` 与数字 `"resets_at":1797160000` → 整帧解析成功、`Model.Effort=="xhigh"`、`Quotas[0].ResetAtUnix==1797160000`；另测 RFC3339 字符串仍兼容。
    - `TestClaudeEffortFiveTierChainAndDisabledStop`：覆盖 5 级优先级（stdin > transcript > `CLAUDE_CODE_EFFORT_LEVEL` > `settings.json` `modelSettings[modelID]` > 顶层 `effortLevel` > 模型后缀），及 `stdin effort="off"`+`thinking="high"`+`settings="max"` 立即终止返回空；验证 `thinking.enabled=false` 终止、`thinking.enabled=true` 不伪造档位；验证 `settings.json` 损坏时退出不报错且回落环境变量。
    - 在 `internal/domain/layout/polish_fixes_test.go` 补充：`TestRenderModelFallbackThinkingIgnoresOff`（Pi `Effort:"", Thinking:"off"` 不展示 `(off)`；`Effort:"", Thinking:"high"` 展示 `(high)`；既有 `(XHigh)` 大小写去重仍通过）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/host/agy ./internal/adapter/outbound/host/claude ./internal/domain/layout -run "TestAgyNormalizeFullOfficial|TestAgyNormalizeBillingMode|TestClaudeNormalizeNumeric|TestClaudeEffortFiveTier|TestRenderModelFallback"`
  预期：数字 `resets_at` 触发 `json.Unmarshal` 失败、Agy `task_count`/`email`/`current_usage`/`remaining_amount` 未解析、Claude 缺 `effort.level` 与 5 级链。

- [x] **步骤 3：最小实现**
  - 重构 `agy/normalizer.go`：字段级合并 `context` 与 `context_window`；完整映射官方字段与 `ResetAtUnix`；实现 Stage 1 `BillingMode` 裁决，强 `api` 立即清空内存 `state.Quotas`。
  - 新增 `claude/effort_settings.go`（按 mtime+size 缓存读取 `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json` 的 `modelSettings` 与 `effortLevel`）并改造 `claude/normalizer.go`（自定义 `flexibleTime` 解析 Unix 秒/RFC3339、支持顶层 `effort.level`/`thinking.enabled` 与 3 态 5 级链，保留 `ExplicitEffortDisabled` 标记防 `RenderService` 再次被 transcript 覆盖）。
  - 更新 `domain/layout/segments.go` `renderModel`：若 `Effort == ""` 仅在 `ResolveEffortToken(m.Thinking) == EffortSet` 时回落显示 `Thinking`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/host/agy ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/host/pi ./internal/domain/layout && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T06): map full agy official stdin, fix claude numeric resets_at, and add 3-state 5-tier effort chain"`

红转绿记录：先行红绿。红态：`TestAgyNormalize*` 断言失败、`TestClaude*` 编译失败、`TestRenderModelFallbackThinkingIgnoresOff` 断言失败；绿态：4 包 31 测试 + `go vet ./...` 全部通过。

---

### 任务 7：CC/Agy 官方轻量 Hooks 侧车存储、服务与 `agent-hud hook` CLI

**交付与验证**：交付 `cache.HookEventStore`、`app.HookService` 与 CLI `agent-hud hook --host <claude|agy> --event <...>`，满足 100ms / 256 KiB 独立读入硬限、50ms per-session 锁并发零丢失、tombstones 乱序防护、白名单与 `RedactSensitive` 脱敏、Agy `PreToolUse`/`Stop` 输出 `{"decision":"allow"}\n` 与其余输出 `{}\n` 且全路径恒退出码 `0`、`PostInvocation` 不提前清除运行态、`Stop` 遵循 `fullyIdle`、以及 `call_mcp_tool` 分类；覆盖 Spec ADDED「CC/Agy 官方 Hooks 协议对齐、专用隐私脱敏...」（Hook 侧车与协议部分）。

**文件**：
- 创建：`internal/adapter/outbound/storage/cache/hook_store.go`、`internal/adapter/outbound/storage/cache/hook_store_test.go`、`internal/app/hook_service.go`、`internal/app/hook_service_test.go`、`internal/adapter/inbound/cli/hook_cmd.go`、`internal/adapter/inbound/cli/hook_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `hook` 子命令）
- 测试：`internal/adapter/outbound/storage/cache/hook_store_test.go`、`internal/app/hook_service_test.go`、`internal/adapter/inbound/cli/hook_cli_test.go`

**接口**：
- 消费：`port.HookEventStore`, `layout.RedactSensitive`, `paths.AcquireFileLock`
- 产出：
  - `cache.NewHookEventStore(cacheDir string) *cache.HookEventStore`（实现 `port.HookEventStore`，0600 原子侧车 `<cacheDir>/hooks/<host>-<sha256(sessionID)[:12]>.json`，50 文件 / 24h 清理，30m 新鲜度）
  - `app.NewHookService(store port.HookEventStore, nowFn func() time.Time) *app.HookService`
  - `(*app.HookService).Handle(ctx context.Context, hostID, event string, rawStdin []byte) (stdoutBytes []byte)`（永远返回合法 protojson，永不抛阻断错误）
  - CLI `agent-hud hook --host <claude|agy> --event <...>`

- [x] **步骤 1：写失败测试**
  - 在 `internal/adapter/outbound/storage/cache/hook_store_test.go` 编写：`TestHookStoreConcurrentProcessesNoLostUpdatesAndTombstonePreventsResurrection`（4 并发协程同会话同时写入不同 `post-tool` → 计数准确 +4；先写 `post-tool(id="x1")` 后写迟到 `pre-tool(id="x1")` → `x1` 不复活为运行中；验证侧车内无明文敏感串）。
  - 在 `internal/app/hook_service_test.go` 编写：`TestHookServiceAgyProtojsonFullyIdleAndMCPClassification`（验证 Agy `pre-tool` 与 `stop` 输出 `{"decision":"allow"}\n`、`post-tool`/`post-invocation`/`pre-invocation`/`session-start` 与 Claude 全 8 事件输出 `{}\n`；`call_mcp_tool`+`ServerName:"codegraph"` 归类 `mcp`、`Target` 脱敏 `Bearer sk-secret` 与 `dev@example.com`；`post-invocation` 与 `stop(fullyIdle:false)` 保留运行中工具，`stop(fullyIdle:true)` 清扫残留；`permission` 在后续 `pre-tool`/`stop` 或 >5m 自动清除）。
  - 在 `internal/adapter/inbound/cli/hook_cli_test.go` 编写：`TestHookCLIOversizedMalformedAndBadArgsAlwaysExitZero`（传入 300 KiB 超限 stdin、截断 JSON、未知事件与缺少参数 → 每次调用退出码恒 `0` 且 stdout 恒为 1 行合法 JSON）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache ./internal/app ./internal/adapter/inbound/cli -run "TestHookStore|TestHookService|TestHookCLI"`
  预期：编译/断言失败（`hook_store.go`/`hook_service.go`/`hook_cmd.go` 尚未存在）。

- [x] **步骤 3：最小实现**
  - 实现 `cache/hook_store.go`：per-session `AcquireFileLock(..., staleAge=2s, waitBudget=50ms)` 内完成读-去重-tombstone 校验-更新-0600 原子写盘（锁忙降级忽略），记录 `CompletedEvents`（上限 256 含 `ID/Category/HasError/CompletedAtUnixMs`）与 `ActiveTools`/`ActiveAgents`/`PendingConfirm`。
  - 实现 `app/hook_service.go`：白名单解析 Claude snake_case 与 Agy camelCase（绝不保留原 `tool_input`/`args`/错误原文），调用 `layout.RedactSensitive` 清洗 `Target`，实现 11 事件状态机与按宿主/事件的严格 protojson 响应生成。
  - 实现 `cli/hook_cmd.go` 并在 `cli/root.go` 注册：独立 `100ms` 读取超时 + `256 KiB` 严格拒收超限（不截断继续解析）+ `defer recover()`，所有路径只输出一次合法 JSON 并返回退出码 `0`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache ./internal/app ./internal/adapter/inbound/cli -run "TestHook" && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T07): add lightweight CC/Agy hook sidecar store, service, and non-blocking hook CLI"`

红转绿记录：先行红绿。红态：`cache`/`app` 编译失败，`cli` 报 `unknown command: hook`（退出码 2）；绿态：4 包 9 测试（含 `TestASTArchitectureBoundaries`）+ `go vet ./...` 全部通过。

---

### 任务 8：Transcript `SchemaVersion=2` 游标（Agy `-cli`/`PLANNER_RESPONSE`/子代理缓存、Claude effort、Codex 持久化 rollout）

**交付与验证**：将 `transcript.CursorState` 升至 `SchemaVersion=2`（旧 v1 自动重建），记录毫秒级时间戳、独立 `RecentCompleted`、256 ID 集合及脱敏目标；落地 Agy 缺失 `-cli` 路径修正（防 `sessionID` 目录穿越）、顶层 `PLANNER_RESPONSE` 上下文/BYOM 补采、兄弟目录 `.../.system_generated/subagents/*.json` 缓存扫描与 `SUBAGENT_STATE_ALIVE`/`KILLED` 解析；落地 Claude 匹配当前模型的最新轮次 `effort` 采集；前置落地 Codex 实机持久化 `rollout-*<threadID>*.jsonl` 活动解析（`function_call`/`custom_tool_call` 及 `*_output` + `task_complete`，非空 `threadID` 禁通配）；覆盖 Spec Agy 上下文、Claude Tier 2、Codex rollout 与游标迁移 Scenario。

**文件**：
- 创建：`internal/adapter/outbound/collector/transcript/agy.go`、`internal/adapter/outbound/collector/transcript/codex_rollout.go`、`internal/adapter/outbound/collector/transcript/v2_transcript_test.go`
- 修改：`internal/adapter/outbound/collector/transcript/collector.go`、`internal/adapter/outbound/collector/transcript/cursor.go`、`internal/adapter/outbound/collector/transcript/collector_test.go`（可控时钟保护）
- 测试：`internal/adapter/outbound/collector/transcript/v2_transcript_test.go`、`internal/adapter/outbound/collector/transcript/collector_test.go`

**接口**：
- 消费：`hud.{DefaultContextWindow,ResolveEffortToken}`, `layout.RedactSensitive`
- 产出：
  - `transcript.CursorState`（`SchemaVersion: 2`、`LastTimestampMs int64`、`LatestEffortModel string`、`LatestEffort string`、`LatestContextUsed int64`、`SawBYOM bool`、`RecentCompleted []hud.ToolChip`、`SeenCompletedIDs []string`、`ToolsCompleted/MCPCompleted/MCPErrors/AgentsCompleted`）
  - `transcript.Collector`（新增 `WithEnv(env map[string]string)` 与 `WithNowFn(fn func() time.Time)` 选项，同步兼容既有无参 `NewCollector(cache)`）

- [x] **步骤 1：写失败测试**
  - 在 `internal/adapter/outbound/collector/transcript/v2_transcript_test.go` 编写：
    - `TestAgyTranscriptCliPathCorrectionPlannerResponseAndTraversalGuard`：构造不存在的 `~/.gemini/antigravity/brain/<id>/.system_generated/logs/transcript.jsonl` 映射至真实 `~/.gemini/antigravity-cli/...` 且末条 `PLANNER_RESPONSE` 含 `input_tokens:3278, cache_read_tokens:36923, model:"MODEL_GOOGLE_GEMINI_INTERNAL_BYOM"` → 回填 `Context.Used=40201`、`Context.Limit=1000000`、`Context.UsedPct=4.0`、`BillingMode="api"`；构造 `session_id="../../etc/passwd"` → 安全跳过且无错误。
    - `TestAgySubagentsSiblingDirCachingAndStateParsing`：在 `.../.system_generated/subagents/` 放 1 个近期 `SUBAGENT_STATE_ALIVE`（`role:"Explorer"`）与 2 个 `SUBAGENT_STATE_KILLED`（`typeName:"research"`）→ 准确计 `Running=1`、`AgentsCompleted=2`、`Roles=["Explorer"]`，二次 mtime 未变命中文件缓存。
    - `TestClaudeTranscriptEffortMatchesCurrentModelOnly`：旧轮次模型 `model-old` 带 `effort:"xhigh"`，随后切到 `model-new` 无 effort → 不沿用 `"xhigh"`；`model-new` 新轮次带 `perTurnEffort:"max"` → 回填 `"max"`。
    - `TestCodexRolloutPersistedToolCallsAndThreadIDGuard`：在临时 `CODEX_HOME/sessions/2026/12/13/rollout-...-<tid>.jsonl` 写入 `response_item` `custom_tool_call`/`custom_tool_call_output`（`call_id:"c1"`）与 `function_call`/`function_call_output`（`call_id:"c2"`, `name:"mcp__codegraph__find"`）及 `event_msg:task_complete` → 准确解析开始/完成毫秒时间、互斥计数 `ToolsCompleted=1, MCPCompleted=1` 且 `task_complete` 清扫残留孤儿；`SessionID==""` 时绝不通配读取其他线程文件。
    - `TestTranscriptCursorV1AutoRebuildsAndRedactsSensitiveTargets`：缓存里放无 `SchemaVersion` 的旧 v1 游标 → 自动重建 v2 并正确填充毫秒时间戳；命令参数含 `Bearer sk-secret` 与邮箱 → 落盘游标与 `state.Tools` 均已脱敏。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/collector/transcript -run "TestAgyTranscript|TestAgySubagents|TestClaudeTranscriptEffort|TestCodexRollout|TestTranscriptCursorV1"`
  预期：现有游标忽略 `PLANNER_RESPONSE`、路径缺 `-cli` 直接 ENOENT、`summarizeAgySubagents` 拼出双层 `.system_generated/logs/.system_generated/subagents/`、不支持 Codex rollout 且无 `SchemaVersion=2`。

- [x] **步骤 3：最小实现**
  - 实现 `agy.go`：`-cli` 路径修正（尊重 `ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > ~/.gemini/antigravity-cli`，兼容 Windows、`sessionID` 严格单段白名单防目录穿越/软链逃逸）与兄弟目录 `subagents/*.json` 按 `(name, mtime, size)` 缓存扫描（解析 `subagentDescriptor.role` 回落 `typeName`、`SUBAGENT_STATE_ALIVE` mtime<5m 为运行中、`SUBAGENT_STATE_KILLED` 为已完成）。
  - 实现 `codex_rollout.go`：非空 `threadID` 安全查找并缓存 `rollout-*<threadID>*.jsonl`，解析实机 `response_item`（`function_call`/`custom_tool_call` 及 `*_output` 按 `call_id` 关联）与 `event_msg:task_complete`。
  - 升级 `cursor.go` & `collector.go`：`SchemaVersion: 2`（v1 自动全量重扫）、毫秒时间戳 `parseTimestampMs`、互斥分类（`tool`/`mcp`/`agent`）、`SeenCompletedIDs`（256 项）、`RecentCompleted`、`LatestEffort`（按模型匹配）、`PLANNER_RESPONSE` 解析、`layout.RedactSensitive` 脱敏目标/任务/子代理描述，并向 `collector_test.go` 注入可控 `nowFn` 保护既有固定日期用例。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/collector/transcript && go vet ./...`
  预期：全部新增与既有 20MiB/截断重建测试通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T08): upgrade transcript cursor v2 with agy cli path/planner/subagents, claude effort, and codex rollout"`

红转绿记录：先行红绿。红态：5 项新增 v2 transcript 测试因 `WithEnv`/`WithNowFn`/`TranscriptLastTsMs` 未实现编译失败；绿态：`transcript` 包 6/6 测试（含既有 20MiB 增量游标与截断重建测试）+ `go vet ./...` 一次全绿。

---

### 任务 9：配额作用域/`ObservedAt`、`SessionSnapshot` 异步单写者、`RenderService` 活动合并与 5s 瞬态清理

**交付与验证**：完整落地四宿主配额访问矩阵、`(providerScope, billingMode, accountScope)` 存储与 `ObservedAtUnix`/`ResetAtUnix` 防重绘假续期；落地 `SessionSnapshotStore` 可控时钟（修复 `session_snapshot_test.go` 2026-12-07 基线）、新会话立即 prune 守上限 20 与长驻异步单写者包装器；在 `RenderService` 落地条件触发 `transcript.Collector`、水位线事件 ID 合并（解决 >256 双算）与 Agy Hook 单一权威源、以及 `RenderWithMetaUseCase`；更新 `renderTools`/`renderAgents`/`renderMCP` 呈现 `tools×N · mcp×M · agents×K` 与 5s 瞬态清理、用固定时钟更新 `PreviewService` 并在 `Inspect` 全链路脱敏隐藏 `AccountEmailHash`；覆盖 Spec 配额、快照、前置裁剪例外、活动去重与 5s 清理全部 Scenario。

**文件**：
- 创建：`internal/adapter/outbound/storage/cache/session_snapshot_async.go`、`internal/app/activity_merge.go`、`internal/app/v2_render_activity_quota_test.go`
- 修改：`internal/adapter/outbound/storage/cache/quota_snapshot.go`、`internal/adapter/outbound/storage/cache/session_snapshot.go`、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`、`internal/domain/layout/segments.go`（`renderTools`、`renderAgents`、`renderMCP`）、`internal/app/render_service.go`、`internal/app/preview_service.go`、`internal/app/inspect_service.go`、`internal/app/preview_draft_and_inspect_test.go`、`internal/adapter/inbound/tui/inspect.go`
- 测试：`internal/adapter/outbound/storage/cache/session_snapshot_test.go`、`internal/app/v2_render_activity_quota_test.go`、`internal/app/render_pruning_test.go`、`internal/app/provider_quota_and_dynamic_custom_test.go`、`internal/app/codex_quota_and_ledger_test.go`、`internal/app/preview_draft_and_inspect_test.go`

**接口**：
- 消费：`port.{HookEventStore,Flusher}`, `hud.{QuotaScopeKey,DefaultContextWindow}`, `layout.RedactSensitive`, `paths.AcquireFileLock`
- 产出：
  - `cache.QuotaSnapshotStore.SaveObserved(scopeKey string, quotas []hud.QuotaBucket, observedAt, now time.Time) error`（兼容保留 `Save` 转发 `observedAt=now`）
  - `cache.NewSessionSnapshotStoreWithClock(cacheDir string, nowFn func() time.Time)`
  - `cache.NewAsyncSessionSnapshotStore(inner port.SessionSnapshotStore, nowFn func() time.Time)`（实现 `port.SessionSnapshotStore` + `port.Flusher`，每会话单写者+单调 `Seq`+深拷贝+上限 64 键）
  - `(*app.RenderService).RenderWithMeta(ctx context.Context, req port.RenderRequest) (port.RenderResult, error)`（实现 `port.RenderWithMetaUseCase`）
  - `(*app.RenderService).SetHookEventStore(store port.HookEventStore)`

- [x] **步骤 1：写失败测试**
  - 修复并验证 `internal/adapter/outbound/storage/cache/session_snapshot_test.go`：注入 `baseTime` 时钟（解决 2026-12-07 在真实时钟过期问题）并补充 `TestAsyncSessionSnapshotSingleWriterOrderingAndPhysicalCap20`（旧请求晚完成不覆盖新序号、新增第 21 个会话磁盘物理文件立即 `<= 20`、`Flush` 排空最终帧）。
  - 在 `internal/app/v2_render_activity_quota_test.go` 编写：
    - `TestQuotaFourHostMatrixAndObservedAtNoRedrawRenewal`：覆盖 Agy 强 API 清空自带订阅桶且禁读写、Agy `unknown` 禁借用、Agy 账号 A/B 独立 `agy-<hash12>`、Claude↔Pi 与 Codex↔Pi 官方 Provider 共享、以及 Pi 纯重绘 6 分钟后准确过期而真实二次相同响应带更新 `ObservedAtUnix` 合法续期且 `ResetInSec` 动态递减。
    - `TestActivityMergeWatermarkOver256NoDoubleCountAndAgyHookAuthoritative`：Transcript 累计 257（最近 256 ID 为 `2..257`）+ Hook 残留旧 ID `1` → 合并结果精确 `257`；部分重叠 `1..10` 与 `9..12` → `12`；Agy 启用 Hook 时以 Hook 为单一权威源。
    - `TestFiveSecondTransientExpiryCountersAndSubagentChip`：`T=100s` 完成 `Bash`、`mcp__codegraph__find`（含错）与子代理 `research`，`activityRetentionSec=5` → `T=103s` 显示三类芯片（含 `⚠ mcp:codegraph`、`✓ agent:research`）与 `tools×1 · mcp×1 · agents×1`；`T=106s` 瞬态芯片清空，仅留 `tools×1 · mcp×1 · agents×1` 与 `renderMCP` 的 `mcp:3`（无红标），且 `RenderWithMeta` 返回 `NextActivityExpiryUnixMs == 105000`；`activityRetentionSec=0` 时 `T=100s` 立即清除。
    - `TestConditionalTranscriptBackfillRespectsNarrowPruning`：Agy 缺 `Used` 或仅缺 `Limit`（`Used=40201, Limit=0`）时条件触发补齐 `1000000` 与 `4.0%`；Claude 宽屏缺 effort 条件触发补齐；窄屏隐藏明细且上下文完整时仍零调用外部采集器。
    - `TestInspectRedactsTargetsAndHidesInternalAccountEmailHash`：`Inspect` 输出不含 `Bearer`/`dev@example.com` 且 `Quotas` 不暴露原始 `agy-<emailHash12>`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache ./internal/app -run "TestSessionSnapshot|TestAsyncSessionSnapshot|TestQuotaFourHostMatrix|TestActivityMergeWatermark|TestFiveSecondTransient|TestConditionalTranscriptBackfill|TestInspectRedacts"`
  预期：`session_snapshot_test.go` 2026-12-07 失败、其余新增测试编译/断言失败。

- [x] **步骤 3：最小实现**
  - 更新 `cache/quota_snapshot.go`：存储 `ObservedAtUnix` + `SavedAtUnix` + 每桶 `ResetAtUnix`；锁内按归一化内容哈希（基于 `QuotaBucket.Ratio` + 排序键 + 稳定 `ResetAtUnix`）与 `ObservedAtUnix` 判重，读时由 `ResetAtUnix` 动态重算 `ResetInSec` 并清冻结 `ResetText`。
  - 更新 `cache/session_snapshot.go`（注入 `nowFn`、新增文件立即 `prune()`、原地更新 `prune()` 限频 ≥60s）并新增 `session_snapshot_async.go`（深拷贝、单调 `Seq`、每会话单写者、64 键上限、`Flush/Close`）。
  - 实现 `app/activity_merge.go`（水位线事件 ID 合并 + Agy Hook 单一权威源 + 计算 `NextActivityExpiryUnixMs`）与 `app/render_service.go`（接入 `HookEventStore`、四宿主配额矩阵、`ReadOnly` 禁写盘/禁自定义段、`ctx.Err() != nil` 禁写、条件触发 `transcript.Collector`、通过 `ErrConfigRecoveredFromUndo` 渲染 undo 并挂五语恢复提示、`RenderWithMeta`）。
  - 更新 `domain/layout/segments.go`（`renderTools` 渲染运行中+宽限期内工具/MCP/已完成子代理芯片+`tools×N · mcp×M · agents×K`、`renderAgents` 仅 `Running > 0` 展示、`renderMCP` 解除历史错误永久锁红）、`app/preview_service.go`（固定 `previewNow` + 处理 `ErrConfigRecoveredFromUndo`）、`app/inspect_service.go` & `inbound/tui/inspect.go`（复用同一活动合并、脱敏 `Target`/输出、配额作用域展示脱敏标签、同步向 `preview_draft_and_inspect_test.go` 注入可控时钟）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache ./internal/domain/layout ./internal/app ./internal/adapter/inbound/tui && go vet ./...`
  预期：全部新增与既有测试（含 `TestNarrowHiddenSegmentsSkipExternalCollectors`、`TestRenderServiceDynamicGlobalCustomSegmentsAndWorkspaceBlock`、跨宿主配额测试与 `preview_draft_and_inspect_test.go`）全绿。

- [x] **步骤 5：提交**
  `git commit -m "feat(T09): add four-host quota matrix, ObservedAt/ResetAt, async snapshots, watermark activity merge, and 5s expiry"`

红转绿记录：先行红绿。红态：`cache` 与 `app` 新增测试因 `NewSessionSnapshotStoreWithClock`/`NewAsyncSessionSnapshotStore`/`SetHookEventStore`/`SetNowFn`/`RenderWithMeta` 未实现编译失败；实现后初跑发现 `agy/normalizer.go` 在无显式观测时间戳时误用真实墙钟 `time.Now()` 锚定 `QuotaObservedAtUnix` 导致可控时钟校验负龄，已改为留空由 `RenderService` 统一时钟锚定；绿态：`cache`/`layout`/`agy`/`app`/`tui`/`internal` 6 包 78/78 测试（含 `-race` 与架构边界测试）+ `go vet ./...` 全绿。

---

### 任务 10：数据域 SWR、`StatusCollector` 熔断、MCP 计算提交解耦 220ms 硬截止与非阻塞账本

**交付与验证**：为长驻 `mcp`/`daemon` 建立按真实数据域隔离的 SWR 协调器（Git `repoRoot`/Workspace `cwd`/SysMem `"host"`/Transcript 规范路径，冷首采保 `HOT_DAEMON_OK`，3 次真实失败 30s 熔断）；重构 `mcp/server.go` 实现计算与提交彻底解耦、有界并发池（≤2，满池即降级）、220ms 内部竞争硬截止（保证响应生成 ≤250ms，被放弃慢任务彻底禁写，降级帧带活动过期上限）与长驻纯内存账本+150ms 有界 `Flush` 保障 EOF 后 500ms 退场；抽出 `cli` 公共渲染装配器统一 `NewDefaultRunner` 与 `newFastRenderRunner`；覆盖 Spec ADDED「长驻 MCP/Daemon 计算提交解耦 250ms 硬截止、数据域 SWR 与熔断」与 MODIFIED「内置 MCP stdio 服务与一秒超时防断连」。

**文件**：
- 创建：`internal/app/swr_coordinator.go`、`internal/app/swr_coordinator_test.go`、`internal/adapter/inbound/mcp/deadline_isolation_test.go`
- 修改：`internal/adapter/outbound/collector/git/collector.go`、`internal/adapter/outbound/collector/workspace/collector.go`、`internal/adapter/outbound/collector/sysmem/collector.go`、`internal/adapter/outbound/collector/transcript/collector.go`（均实现可选 `port.StatusCollector`，保留原有 `Collect() error` 行为与测试全绿）、`internal/adapter/outbound/storage/cache/ledger.go`（新增 `SetInMemoryHotPath(bool)` 与 `FlushWithContext(ctx, now)`）、`internal/app/render_service.go`（接入可选 `SWRCoordinator` 与只读计算/延迟提交钩子）、`internal/adapter/inbound/mcp/server.go`、`internal/adapter/inbound/cli/root.go`（统一 `buildRenderPipeline(env, singleHost, longLived)`）
- 测试：`internal/app/swr_coordinator_test.go`、`internal/adapter/inbound/mcp/deadline_isolation_test.go`、`internal/adapter/inbound/mcp/server_test.go`、`internal/adapter/outbound/collector/git/collector_test.go`

**接口**：
- 消费：`port.{StatusCollector,RenderWithMetaUseCase,Flusher}`, `app.RenderService`
- 产出：
  - `app.NewSWRCoordinator(collectors []port.Collector, nowFn func() time.Time) *app.SWRCoordinator`（支持 `Close(ctx)`、按域 64 项/10m 淘汰、单调探测版本防旧覆新、3 次 `StatusFailedOrTimeout` → 30s 熔断）
  - `(*cache.CostLedger).SetInMemoryHotPath(enabled bool)` 与 `FlushWithContext(ctx context.Context, now time.Time) error`
  - `mcp.Server`（`DefaultRenderTimeout = 220 * time.Millisecond` 内部竞争截止、满池即降级、计算/提交解耦、500ms 有界退场）
  - `cli.buildRenderPipeline(env map[string]string, singleHost string, longLived bool)`

- [x] **步骤 1：写失败测试**
  - 在 `internal/app/swr_coordinator_test.go` 编写：
    - `TestSWRDomainScopedCircuitBreakerAndColdFirstProbe`：Git 采集器对同一 `repoRoot` 连续 3 次返回 `StatusFailedOrTimeout` → 第 4 次在 30s 内零等待跳过，30s 后单次半开探测恢复；`StatusDegraded`/`StatusEmptyOrUnsupported` 不触发熔断；冷未命中在预算内首采返回真实结果（兼容 `HOT_DAEMON_OK`）；不同会话共享同一 `repoRoot` 缓存。
  - 在 `internal/adapter/inbound/mcp/deadline_isolation_test.go` 编写：
    - `TestMCPHardDeadlineBlocksLateWritesAndFullPoolDegradesImmediately`：注入阻塞 1500ms 的采集器/账本，并发发送 3 个 `resources/read` → 第 3 个立即降级返回非 `null` `UiTree`，前 2 个均在 `<= 250ms` 返回降级帧；继续等待 1600ms 原慢任务结束后验证磁盘快照、配额、账本与上一合法帧**零迟到写盘/零覆写**。
    - `TestMCPFallbackFrameRespectsActivityExpiry`：连续超时场景下推进时间超过 `FrameExpiresAtUnixMs` → 降级帧重建为干净 stdin 帧，不再重放已过期完成工具芯片。
    - `TestMCPEOFShutdownCompletesWithin500msUnderLedgerLockContention`：高频轮询 10 次后（另挂占用外部账本锁），关闭 stdin → `Serve` 在 `<= 500ms` 内返回且已接受提交的快照已 flush。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/mcp -run "TestSWRDomainScoped|TestMCPHardDeadline|TestMCPFallbackFrame|TestMCPEOFShutdown"`
  预期：编译/断言失败（`SWRCoordinator` 未实现、MCP 仍同步阻塞且超时后允许迟到写盘）。

- [x] **步骤 3：最小实现**
  - 在四个采集器上补充 `CollectWithStatus(ctx, state) (port.CollectStatus, error)`，保持原 `Collect` 签名和 `git/collector_test.go` 降级 `err == nil` 行为不变。
  - 实现 `app/swr_coordinator.go`：数据域 key 解析、64 项容量与 10m 闲置回收、freshTTL（Git 3s/Workspace 10s/SysMem 5s）与 maxStale 60s、冷首采、后台单飞刷新（单调版本防旧覆新）与 3 次/30s 熔断。
  - 更新 `cache/ledger.go`：支持长驻纯内存热路径更新与带 context 超时的 `FlushWithContext`（150ms 锁预算）。
  - 重构 `mcp/server.go` 与 `app/render_service.go` 延迟提交模式：入站有界池 `maxInFlight=2`（满池即降级）、`220ms` 竞争、`abandoned atomic.Bool` 严禁迟到提交、缓存帧携带 `FrameExpiresAtUnixMs`、EOF/SIGTERM 统一有序关闭（`<= 450ms` 排空预算）。
  - 在 `cli/root.go` 抽出 `buildRenderPipeline` 统一 `NewDefaultRunner` 与 `newFastRenderRunner`（`mcp`/`daemon` 传 `longLived=true` 挂载 `SWRCoordinator`、异步快照、长驻内存账本与启动孤儿清扫）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/collector/... ./internal/adapter/outbound/storage/cache ./internal/app ./internal/adapter/inbound/mcp && go vet ./...`
  预期：全部新增与既有测试通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T10): add domain-scoped SWR, circuit breaker, decoupled 220ms MCP deadline, and non-blocking ledger flush"`

红转绿记录：先行红绿。红态：`app` 与 `mcp` 新增测试因 `NewSWRCoordinator`/`SetInMemoryHotPath`/`Flushers`/`HandleJSONRPC` 未实现编译失败；实现后初跑由 TDD 捕到一处真实缺陷：`PrepareRender` 在内部采集器超时后仍返回无错结果导致 MCP 误提交并覆写合法缓存帧，已补充 `deferCommit && collectorTimedOut` 返回 `context.DeadlineExceeded` 强制降级与零提交；绿态：11 包（`collector/...`/`cache`/`app`/`mcp`/`daemon`/`cli`/`internal`）87/87 测试（含 `-race` 与 `HOT_DAEMON_OK`）+ `go vet ./...` 全绿。

---

### 任务 11：Daemon `shutdown` 协商、OS 对端身份认证、双锁协调与 Pi TS 对齐

**交付与验证**：为伴生 Daemon 新增 `hello.capabilities["shutdown"]` 与先 ACK 再停服的 `shutdown` 协议，落地 semver 版本仲裁（严禁旧杀新，非可比版本默认不杀）与旧版 PID 四重强校验（含内核连接对端认证 `LOCAL_PEERPID`/`SO_PEERCRED`/`GetNamedPipeServerProcessId` + 验证真实 `agent-hud daemon` 进程）、以及 `daemon-upgrade.lock` / `daemon-start.lock` 双锁防死锁协调；在 Pi Go/TS 两侧打通 `rate_limit_observed_at_ms`、`NextActivityExpiryUnixMs` 独立到期重绘、合法空帧清除、会话代次防护、`agent_end` 终结运行中工具、会话级独立累计计数与显式连接/重启状态机；覆盖 Spec Daemon 自愈、Pi 观测时间与 Pi 5s 到期清理全部 Scenario。

**文件**：
- 创建：`internal/adapter/inbound/daemon/peer_darwin.go`、`internal/adapter/inbound/daemon/peer_linux.go`、`internal/adapter/inbound/daemon/peer_other_unix.go`、`internal/adapter/inbound/daemon/peer_windows.go`、`internal/adapter/inbound/daemon/shutdown.go`、`internal/adapter/inbound/daemon/shutdown_test.go`、`adapters/pi/__tests__/v2_activity_and_restart.test.ts`
- 修改：`internal/adapter/inbound/daemon/protocol.go`、`internal/adapter/inbound/daemon/server.go`、`internal/adapter/outbound/host/pi/normalizer.go`、`adapters/pi/state.ts`、`adapters/pi/client.ts`、`adapters/pi/extension.ts`、`adapters/pi/__tests__/daemon_ipc_e2e.test.ts`
- 测试：`internal/adapter/inbound/daemon/shutdown_test.go`、`internal/adapter/inbound/daemon/server_test.go`、`internal/adapter/outbound/host/pi/...`、`adapters/pi/__tests__/*.test.ts`

**接口**：
- 消费：`paths.AcquireFileLock`, `port.{DaemonController,RenderWithMetaUseCase}`, `app.SWRCoordinator`
- 产出：
  - `daemon.HelloResponse.Capabilities` 含 `"shutdown"`、`daemon.OKResponse { ID, Type: "ok" }`、`daemon.RenderResponse.NextActivityExpiryUnixMs int64`
  - `daemon.ShutdownIfOutdated(ctx, socketPath, cacheDir, expectedVersion) (port.DaemonShutdownResult, error)`（实现 `port.DaemonController`）
  - Pi IPC payload 新增 `rate_limit_observed_at_ms?: number`、`tools[].{id,started_at_ms,completed_at_ms,is_mcp}`、`activity?: {tools_completed,mcp_completed,mcp_errors,agents_completed}`

- [x] **步骤 1：写失败测试**
  - 在 `internal/adapter/inbound/daemon/shutdown_test.go` 编写：
    - `TestDaemonShutdownCapabilityACKBeforeExitAndSemverArbitration`：旧版 `1.5.0` 支持 `shutdown`、客户端 `2.0.0` → 客户端先收到 `{"type":"ok"}` ACK，Daemon 完成 `Ledger.Flush()` 并退出；新版 `2.1.0` 运行中、客户端 `2.0.0` → 返回 `Skipped` 不发送 `shutdown`；非可比版本（`dev`）默认跳过不杀。
    - `TestDaemonLegacyFallbackRejectsSpoofedPIDAndNonDaemonProcesses`：伪造 `pong.PID` 指向同用户另一非 daemon 进程（如测试中拉起的子进程模拟 `agent-hud mcp`）、或模拟网络超时 → 严禁发送任何信号，子进程完好存活且返回诊断失败/跳过；验证 `daemon-upgrade.lock` 与 `daemon-start.lock` 协调无死锁。
  - 在 `adapters/pi/__tests__/v2_activity_and_restart.test.ts` 编写：
    - `Pi captures rate_limit_observed_at_ms once on response and preserves it across redraws`：同一响应头连续 `toPayload()`，时间戳保持原值；再次调用 `onProviderResponse` 后时间戳更新。
    - `Pi clears stale rendered lines on valid empty frame and rejects stale session generation`：`render` 返回 `{ok:true, lines:[]}` 清空缓存行；切换会话/reload 后旧代次响应被丢弃；`agent_end` 终结所有 running 工具且 lifetime 计数器超过 20 条工具后仍准确累计；收到 `nextActivityExpiryUnixMs` 触发独立定时器到期自动重绘。
    - `Pi client state machine upgrades older daemon once without killing newer daemon`：连真 Go Daemon 测试版本升级平滑切换与不杀新版。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon ./internal/adapter/outbound/host/pi -run "TestDaemonShutdown|TestDaemonLegacyFallback|TestPi"` 与 `node --test adapters/pi/__tests__/v2_activity_and_restart.test.ts`
  预期：Daemon 无 `shutdown` 能力与 OS 对端校验，Pi 无 `rate_limit_observed_at_ms`/空帧清除/独立到期定时器与代次检查。

- [x] **步骤 3：最小实现**
  - 更新 `daemon/protocol.go` & `daemon/server.go`：`hello` 广播 `"shutdown"`；处理 `type == "shutdown"` 先写回 `{"id":...,"type":"ok"}\n` 并 flush，再 `serveCancel()`；`executeRender` 优先调用 `port.RenderWithMetaUseCase` 透传 `NextActivityExpiryUnixMs`。
  - 实现 `peer_*.go`（macOS `LOCAL_PEERPID`/`LOCAL_PEERCRED`、Linux `SO_PEERCRED`、Windows `GetNamedPipeServerProcessId`、其他平台安全返回不支持）与 `shutdown.go`（semver 比较、四重校验——验证 peerPID==hello.PID 且真实进程为 `agent-hud` `daemon` 子命令、`daemon-upgrade.lock` 与 `daemon-start.lock` 协调）。
  - 更新 `host/pi/normalizer.go`：解析 `rate_limit_observed_at_ms` 锚定 `ResetAtUnix` 与 `QuotaObservedAtUnix`，映射 `tools[].{id,started_at_ms,completed_at_ms,is_mcp}` 与 `activity`。
  - 更新 `adapters/pi/{state.ts,client.ts,extension.ts}`：捕获 `rateLimitObservedAtMs`、会话级独立计数器、`agent_end` 终结运行中工具、显式连接/握手/重启状态机（绑定实际选中 `binaryPath` 版本、3s 独立重启预算、合并待渲染最新 1 帧）、空帧清除、`sessionGeneration` 防迟到覆盖与独立 `expiryTimer`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/inbound/daemon ./internal/adapter/outbound/host/pi && node --test adapters/pi/__tests__/*.test.ts && go vet ./...`
  预期：全部 Go 与 Node TS 测试（含既有 `daemon_ipc_e2e.test.ts`、`extension_ui.test.ts`、`review_fixes.test.ts`）通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T11): add daemon shutdown capability with OS peer verification and align Pi TS expiry/restart/observedAt"`

红转绿记录：先行红绿。红态：Go `daemon` 因 `NextActivityExpiryUnixMs`/`ShutdownIfOutdated` 未实现编译失败，Go `pi` 断言 `QuotaObservedAtUnix` 失败，TS `v2_activity_and_restart.test.ts` 3/3 断言失败；实现后连带发现 `cmd/agent-hud/main.go` 仍在直接调用 `cli.NewDefaultRunner(env)` 绕过了 `cli.Run` 的快速路由（`--version`/`hook`/`render`/`daemon`/`mcp` 长驻模式），已一并切换至 `cli.Run`；绿态：Go 3 包 15/15 测试 + `GOOS=windows`/`GOOS=linux` `go vet` + Node TS 全部 5 文件 13/13 测试 + `go vet ./...` 全绿。

---

### 任务 12：真只读 `doctor`、逐项后置验收 `doctor --fix`（`RepairService`）与 CLI 总装

**交付与验证**：升级 `DoctorService.Diagnose` 为 100% 真只读模式（`RenderRequest.ReadOnly=true` 零缓存写盘、零执行自定义命令、对外 `HostCheck.Command` 经 `RedactSensitive` 脱敏并透传 `Ownership`/`HooksWired`/`HooksPath`），实现独立 `app.RepairService`（`port.RepairUseCase`）与 CLI `agent-hud doctor [--host <name>] [--fix] [--json]`，幂等修复孤儿文件/死锁、损坏全局配置（锁内备份原文再恢复 undo）、Pi 失效 `npm:agent-hud*`/损坏内嵌包、版本漂移/死 socket 伴生 Daemon（不拉起闲置常驻）与已归属宿主缺失 Hooks，绝不自动绑定未选宿主、绝不隐含 `--replace`，按逐项后置条件返回退出码 `0`/`1`；覆盖 Spec MODIFIED「统一 CLI 渲染、预览、绑定与诊断」全部 Scenario。

**文件**：
- 创建：`internal/app/repair_service.go`、`internal/app/repair_service_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`
- 修改：`internal/app/doctor_service.go`、`internal/adapter/inbound/cli/root.go`（装配 `RepairService` 与 `--fix` 标志处理）
- 测试：`internal/app/repair_service_test.go`、`internal/adapter/inbound/cli/doctor_fix_cli_test.go`、`internal/adapter/inbound/cli/doctor_cli_test.go`

**接口**：
- 消费：`port.{RepairUseCase,DaemonController}`, `paths.SweepOrphans`, `layout.RedactSensitive`, `jsonc.Store.RestoreCorruptFromUndo`, `settings.JSONSettingsStore.EnsureHooksOnly`
- 产出：
  - `app.NewRepairService(...) *app.RepairService`（实现 `port.RepairUseCase`）
  - CLI `agent-hud doctor [--host <name>] [--fix] [--json]`

- [x] **步骤 1：写失败测试**
  - 在 `internal/app/repair_service_test.go` 编写：
    - `TestDoctorReadOnlyZeroDiskSideEffectsAndRedactsCommand`：空 `cacheDir` + 带 `Bearer sk-secret` 参数的第三方 `statusLine` + 全局 `customSegments` 命令（会创建哨兵文件）→ 执行 `DoctorService.Diagnose` 后验证 `cacheDir` 零新建文件、哨兵文件未创建、`HostCheck.Command` 不含 `sk-secret`。
    - `TestRepairServiceIdempotentPostConditionsAndProtectsForeignOwners`：
      - 场景 A：存在孤儿 `.tmp-*`、失效 Pi `"npm:agent-hud"`、已绑 Agy 缺失 Hooks、第三方 Claude `statusLine`、未绑定 Codex → 执行 `Repair`：孤儿清理 `fixed`、Pi 迁移 `fixed`（复检 `Wired==true`）、Agy 补齐 Hooks `fixed`（复检 `HooksWired==true`）、第三方 Claude `skipped`、未绑定 Codex `skipped`（不被擅自绑定）；二次运行所有项为 `skipped`/无多余写盘且退出码 `0`；
      - 场景 B：全局 `config.jsonc` 损坏且无合法 undo → 保留原损坏文件、对应项 `failed`、退出码 `1`；
      - 场景 C：存在有效 undo → 备份损坏原文至 `config.corrupt-*.jsonc` 并恢复、`PostReport.ConfigValid==true`、退出码 `0`；
      - 场景 D：无运行 Daemon 且无死 socket → `skipped` 不拉起常驻；运行中旧版 Daemon → 优雅关闭记 `fixed` 且不额外拉起闲置进程。
  - 在 `internal/adapter/inbound/cli/doctor_fix_cli_test.go` 编写：`TestCLIDoctorFixJSONExitCodes`（验证 CLI 端 `--fix --json` 退出码 `0`/`1` 与 JSON 结构完整性）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli -run "TestDoctorReadOnly|TestRepairService|TestCLIDoctorFix"`
  预期：当前 `doctor` 仍写缓存并执行自定义命令、未脱敏第三方命令且无 `--fix` 实现。

- [x] **步骤 3：最小实现**
  - 更新 `app/doctor_service.go`：冒烟渲染设 `ReadOnly: true, SkipSnapshot: true`；对 `HostCheck.Command` 执行 `layout.RedactSensitive` 并映射 `Ownership`/`HooksWired`/`HooksPath`；不改变现有 `DoctorUseCase` 接口与 v1 告警兼容。
  - 实现 `app/repair_service.go`：按序执行（1）`SweepOrphans`、（2）损坏全局配置恢复、（3）`--host` 范围内的已绑/失效宿主修复（Pi 迁移/校验、已归属 Claude/Agy 缺失 Hooks 补齐；绝不自动绑定未选宿主或替换第三方）、（4）Daemon 死 socket 清理或版本漂移安全关闭；执行复检 `Diagnose` 并校验每项具体后置条件计算 `RepairReport.OK`。
  - 在 `cli/root.go` 装配 `RepairService` 与 `DaemonController`，支持 `doctor --fix [--json]`（无 `failed` 且 `RepairReport.OK` 返回 `0`，否则返回 `1`）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli -run "TestDoctor|TestRepair|TestCLIDoctor" && go vet ./...`
  预期：全部通过。

- [x] **步骤 5：提交**
  `git commit -m "feat(T12): make doctor strictly read-only with redacted output and add idempotent doctor --fix repair service"`

红转绿记录：
- 有效红：`go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli -run "TestDoctorReadOnly|TestRepairService|TestCLIDoctorFix"` 报 `undefined: app.RepairService` / `undefined: app.NewRepairService` / `undefined: app.OrphanSweepReport` 与 CLI `flag provided but not defined: -fix`。
- 最小实现并转绿：更新 `internal/app/doctor_service.go`（`ReadOnly: true` + `layout.RedactSensitive(st.Command)` + 映射 `Ownership`/`HooksWired`/`HooksPath`）、新增 `internal/app/repair_service.go`（零 adapter 依赖，按序执行孤儿清扫/损坏全局配置恢复/已归属宿主修复/Daemon 安全关闭，并在 `Diagnose` 复检中逐项核验后置条件）、在 `internal/adapter/inbound/cli/root.go` 装配 `RepairService` + `daemon.NewController` 与 `doctor --fix [--json]`；运行 `go test -race -count=1 ./internal/app ./internal/adapter/inbound/cli ./internal . && go vet ./...` 全部 67 项测试通过且零架构越界。

---

## 执行记录

- **隔离工作区**：`/Users/maverick/workspace/agent-hud/.worktrees/feature/hud-v2-overhaul`（复用已有独立 worktree）
- **开发分支**：`feature/hud-v2-overhaul`（起点提交：`5855138`）
- **环境就绪**：Go `go1.27.5 darwin/arm64`，Node `v26.8.2`（零外部 TS 依赖），未运行开前测试。
- **偏差与任务外发现**：
  - T11 实测发现 `cmd/agent-hud/main.go` 此前直接调用 `cli.NewDefaultRunner(env).Run(...)` 而非 `cli.Run(...)`，导致编译产出的二进制绕过 `--version`/`hook`/`render`/`daemon`/`mcp` 的快速路由与长驻 SWR/内存账本装配；已一并修复为调用 `cli.Run(...)`。
  - 独立双视角只读审查发现并经 TDD 补测修复的高/中/低优先级缺陷（提交 `e1c189e` 与本提交）：
    - Claude 5 级思考强度链运行期 Tier 3/4/5 抢占 Tier 2（引入 `EffortSource` 并允许 Tier 2 覆盖非 stdin 回落及 `"auto"` 清除旧值）、`claude/normalizer.go` 移除墙钟 `QuotaObservedAtUnix` 与 `ANTHROPIC_BASE_URL` 严格 `Hostname()` 校验；
    - Agy `Stop` Hook 在 protojson 省略 `fullyIdle`（默认 `false`→`nil`）时误清扫、Hook 子代理工具（`Agent`/`Task`/`invoke_subagent`）互斥归类、Agy `Tasks.Background`/`ArtifactCount` 合并保留、`cost.subagent_usd` 兜底映射及 `isRegularFileNoEscape` 软链 fail-closed；
    - Codex/Pi `wire` 写 `wire-state` 失败原子回滚、Claude 混合 matcher group 摘除、Agy `Inspect` hooks 冲突/损坏优先级与持锁预读、Codex 非表/非字符串 `args` 归属与内联表备份恢复位置、Pi 受管目录归属与本地有效源码保留；
    - Pi `extension.ts` `/agent-hud off` / `session_shutdown` 重置 `inFlight` 防重启用死锁与 `client.ts` 失败状态复位；
    - 异步快照请求受理时刻预分配单调 `Seq`、`PrepareRender` + SWR `colCtx` 超时竞态消除、`CostLedger` 长驻纯内存 `Summarize`/`PreviewSummary` 与低频后台刷盘、`QuotaSnapshotStore` 严守文件锁、`daemon` 严格 `argv[1] == "daemon"` 校验、以及修正 `TestDoctorReadOnly` 配置键 `"layout.rows"` 消除假绿。
