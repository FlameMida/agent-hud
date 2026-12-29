# 四宿主上下文有效预算与只读本地遥测增强 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：面向 Agy、Claude Code、Pi、Codex CLI 四个宿主统一落地「有效自动压缩上限（默认）+ 可配物理窗口」上下文预算对账、零新增依赖且基于逐级 `os.Root` 句柄链式钉住的纯 Go Zero-Mutation 只读 SQLite3/WAL + Protobuf Agy 对话指标采集、四端压缩估算/诚实降级/相干 Layer 1 核算（防聚合计费双算与 Pi 旧水位过渡），以及 `agent-hud -p` 版本化非放宽隐私门控与统一上下文诊断/分层 Token Breakdown 呈现。

**Spec**：`.spec-dev/2026-12-29-01-four-host-context-accuracy-and-telemetry/spec/four-host-context-accuracy-and-telemetry-design.md`

**非目标与全局约束**：
- **非目标**：不读取任何宿主的 OAuth/Cookie/Token/账户凭据；不引入本地 OTLP 监听端口或修改宿主 OTel 配置；不为 Claude Code 或 Pi 伪造压缩后估算或类目级 Breakdown；不扫描 Agy `conversation_summaries.db`；不改动 `#1 final-hud-v8` 既定行骨架/默认模块集合/状态栏无 TTFT 约束；不静默重算历史费用（旧 v3 游标遥测迁移与 Pi `cacheWrite1h` v2 过渡均严禁回算历史金额）。
- **硬约束**：
  - `CGO_ENABLED=0` 静态单二进制、**零新增 `go.mod` 第三方依赖**（相对开工前记录的 `pre-T01` 基线提交 `BASE_SHA`，直接校验 Git 退出码：`git rev-parse --verify "${BASE_SHA}^{commit}" && git diff --exit-code "$BASE_SHA" HEAD -- go.mod go.sum && git diff --exit-code HEAD -- go.mod go.sum`）；
  - 严守 `internal/arch_test.go` 六边形单向边界（`internal/domain` 含 `_test.go` 零 `os`/`io/fs`/`os/exec`/`net*`/`syscall`/`app`/`adapter`/`charm.land` 导入；全 `internal/` 非测试包禁 `func init()`；`port`/`app` 禁导 `adapter`）；
  - 严守 `ADR-0013` 全局两层无环锁序（`L1a → L1b → L2 → L3`，`FileCache` 遵循 `L2 → 条纹锁 → 条目 .lock`，受管 bucket `"agydb"` 同步登记在 `file_cache.go` 与 `paths/sweeper.go` 并在 `PruneOlderThan` 执行锁内身份+过期复验）；
  - 严守 `ADR-0014` Zero-Mutation 与全链路隐私门控（逐级 `paths.OpenPinnedRoot(agyCLIDir)` → `cliRoot.OpenRoot("conversations")` 链式打开；经 `port.ScopedBudgetCollector` 在签名探测、存储层前置限流读 `port.BoundedCacheStore.ReadBounded(4 MiB)`、WAL 校验、B-tree 扫描与 Protobuf 解码共享单一 `OperationBudget` 限 `200ms`/`128 MiB` 读/`32 MiB` 分配/`32_768` 页/`100_000` 行/`16 MiB` 单 BLOB；普通渲染与 `PrepareRender` 一律延迟 `agydb` 缓存与 SWR 发布直至重载复验通过；`SessionSnapshot.PrivacyPolicy` 显式落盘无 `omitempty` 的 3 个非空布尔指针与 `version=1` 并全量纳入 5s 去重哈希）；
  - `render`/`hook` 恒返回退出码 `0` 且热路径零同步网络；5 语词典（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）键集合完全一致。

**架构与关键取舍**：
- **两段式解耦求值 + 共享物理窗口解析 + 移除后置兜底**（见 Spec「关键决策 #5」）：先经 `hud.ResolvePhysicalContextWindow` 求得 `PhysicalLimit`（显式分离 `configuredPhysicalLimit`、`hostLimit` 与 Codex `hostLimitIsUsable`，保留 Agy 512k `provisional` 来源敏感防误缩守卫，且 Codex 自动压缩与限额钳制共享 `isCodexRawPhysicalSource` 分类），再经无 IO `hud.ReconcileContextBudget` 按四宿主统一优先级投影 `MetricRatio`（`Estimated` 正交于 `BudgetMode`）与 `ContextDiagnostics`（含完整 `ContextSourceEvidence` 与 rollout 完整前缀 `[0, offset)` SHA-256 连续性锚点），移除后置 `applyContextWindowFallback`；`CostResolver`、`RenderFallback` 与 `PreviewService` 统一复用。
- **句柄链式钉住 + 双谓词 `DBVersionIdentity` + 预留哨兵动态限流读 + 尝试隔离流式全扫 + 条件暂存延迟发布**（见 Spec「关键接口 #4」）：放弃易错的局部行增量跳过，分离缓存复用谓词 `EqualForCache`（`DBSize <= 16 MiB` 经固定 32 KiB 缓冲校验 `DBContentSHA256` + WAL 校验和，命中后跳过全部 B-tree 遍历页 `BTreePagesRead == 0`）与扫描一致性谓词 `EqualForScanConsistency`（当双方均已计算 `DBContentSHA256` 时**无论 `StableFileID` 真假一律校验内容摘要一致**，无摘要的 `> 16 MiB` 大库回退 100B 头 + 元数据 + `os.SameFile` + 完整 WAL 校验和完成有界流式全扫而不复用缓存）；`FileCache`/`StagingCacheStore`/`ReadOnlyCacheStore`/锁控句柄实现 `port.BoundedCacheStore.ReadBounded`（动态有效上限 `min(4 MiB, RemainingRead-1, RemainingAlloc)` 预留 1B 溢出哨兵、单次精确分配禁 `io.ReadAll`、返回 `BytesRead`/`AllocBytes`）；`agydb` 使用独立 `ConditionalStagingCacheStore.StageConditional` 与 `SWRCoordinator` `ScopedBudgetCollector` + `DeferPublication` + `ChangeSignatureResult`，普通/预备渲染均在重载复验确认授权后方发布。
- **单一权威隐私策略 + 六边形根目录签发/验签（T06→T07 安全递进）+ T05 原子计费保护与紧凑有界 Pi 迁移 + Daemon `"pi_usage_v2"` 能力协商/6 键白名单**（见 `ADR-0014` 第 3–4 条）：`config.ResolveEffectiveAgyLocalDb` 独立裁决并贯穿 `RenderService`/`InspectService`；冻结 `paths.AgyCLIConfigDir(env)` 优先级（`ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > HomeDir/.gemini/antigravity-cli`，相对路径/缺主目录 fail-closed `""`）；`port.AgyConvRootResolver` 由组合根注入，HMAC 仅在 L2 持锁 `SaveIfChanged` 时签发，验签走严格只读 `port.SnapshotAgyConvRootVerifier`；T06 在 `NewDefaultRunnerWithOptions` 显式过滤 `"agydb"` 出 `InspectService` 只读采集器，直至 T07 落地完整前置门控再同步启用；**T05 在切换包容式 `TokenStats.Input` 与 Pi v2 载荷的同一提交内原子落地全部计费与相干合并保护**——`render_service.go` 的 `mergeCollectorResult` 整组相干复制获胜源全量会计维度（防陈旧 `UncachedInput` 少算）、`extractCanonicalModelUsage` 消费 `HasUncachedInput`/`UncachedInput` 防缓存双计费且对 `ModelUsageIncomplete && len(ModelUsage)==0`（`cap=0` 被丢弃归属，覆盖已迁移 v2/迁移中 v0/新会话）严禁进入活跃模型聚合重算并只读冻结既有水位/锁定/基线/锚点（`ShouldCommit=false, NeedAuthoritativeResync=false`，允许有界展示且零循环）、`daemon/server.go` 广播 `"pi_usage_v2"` 能力且 `adapters/pi/client.ts` 对缺能力旧 Daemon 自动重启或 fail-closed 断连、Pi 历史迁移采用 24 位 hex 模型键摘要 + 10 整数定长元组紧凑单对象 `pi_migration`（配合四阶段全信封 `<= 60 KiB` = `<= 61,440 B < 64 KiB` 无条件硬上限：32 × 400 字符满模型 Case C 总载荷约 `28.9 KiB` 正常迁移，超限时依次降级 `pi_migration` 标 `budget_exceeded: true` → 裁剪 `model_usage` → 裁剪/省略纯展示可选信封元数据 → 必选身份/祖先字段仍超 `61,440 B` 时发送前 fail-closed 拒发零循环）、Pi `PiUsageAccountingVersion=2` 显式要求权威当前观测、保留独立 `LockedBaselineNano` 防聚合双算、对 Case A/B O(1) 精确迁移、对 Case C 部分覆盖+膨胀/重分类通过按需 `SessionMigrationPrefixTargets` (`map[keyHash][10]int64`) / `pi_migration.entries[kh].paid` 精确重建已付分支前缀（无匹配前缀或不变式失配时 fail-closed 非循环延迟）、延迟迁移冻结完整锚点、拒收旧版 v0 客户端降级并沿账本 v2 Outbox/活跃/归档水位持久化；`adapters/pi/client.ts` 与 `daemon/server.go` 同步放行 `PI_CODING_AGENT_DIR`。

**界面定稿**：无（严格保留 `#1 final-hud-v8` 宽/窄/L4/极窄降级契约与既有 `agent-hud -p` 弹窗结构）。

**测试命令**：
- **单个测试**：`go test -race -v ./<pkg> -run <TestName>`（Pi 侧：`node --test adapters/pi/__tests__/<file>.test.ts`）
- **快检**：`go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
- **受影响范围**：本计划新增或修改的 Go 测试包（`./internal/domain/config`、`./internal/domain/hud`、`./internal/domain/layout`、`./internal/adapter/outbound/emitter/uitree`、`./internal/adapter/outbound/storage/jsonc`、`./internal/adapter/outbound/storage/paths`、`./internal/adapter/outbound/storage/cache`、`./internal/adapter/outbound/storage/settings`、`./internal/adapter/outbound/collector/agydb`、`./internal/adapter/outbound/collector/transcript`、`./internal/adapter/outbound/host/...`、`./internal/adapter/outbound/i18n`、`./internal/adapter/inbound/daemon`、`./internal/adapter/inbound/cli`、`./internal/adapter/inbound/tui`、`./internal/app`）加上 `node --test adapters/pi/__tests__/*.test.ts`
- **全量**：`go test -race -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**最终交付门禁检查单（executing-plans 收尾阶段必跑，开工时在「执行记录」记录 `pre-T01` 提交号 `BASE_SHA`）**：
1. 全量测试与 6 平台交叉构建全绿：`go test -race -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`；
2. 零新增依赖检查（直接使用 Git 退出码防失败命令假绿，并同时覆盖已提交与未提交变更）：
   `git rev-parse --verify "${BASE_SHA}^{commit}" && git diff --exit-code "$BASE_SHA" HEAD -- go.mod go.sum && git diff --exit-code HEAD -- go.mod go.sum`；
3. 真实 `sqlite3` CLI 差分测试**非 SKIP 强制执行通过**：`go test -v -count=1 ./internal/adapter/outbound/collector/agydb -run TestSQLiteWALDiff` 输出必须包含 `--- PASS:` 且不含 `--- SKIP:`；
4. 跨平台打开器运行时验证：POSIX 本地运行 `go test -race -v ./internal/adapter/outbound/collector/agydb -run TestSQLiteReaderFailClosed`，且 Windows 运行时重解析点/目录替换测试须在 Windows CI（`.github/workflows/ci.yml` `windows-latest`）执行通过（本地 `make build-all` 仅验证编译）；
5. 全集成回归通过：覆盖 `PrepareRender` 放弃提交、普通渲染中途撤权零发布、SWR 熔断/短预算下非空 `-journal` 强制失效、100 MiB 畸形缓存前置限流、`"agydb"` 缓存剪枝锁交错、5s 权限变更新快照不去重、旧版/残缺/含 `null` 策略快照拒探 DB、游标淘汰后更长替换 rollout 拒收、Pi v2 首次升级分支推进与淘汰恢复、真实 CLI `agent-hud -p` / `preview` / `config` 与 Zero-Mutation 目录零改动。

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 配置契约 `context.budgetMode` / `behavior.agyLocalDb`、防 Unicode 折叠别名/空值 JSONC AST、权威隐私裁决与 CLI/Studio/Schema | — | — | `config.ContextSpec`, `Profile.ContextBudgetMode() string`, `Profile.AgyLocalDbEnabled() bool`, `config.ResolveEffectiveAgyLocalDb(global, ws Profile, hostID string, loadErr error) bool`, `strings.EqualFold` JSONC AST 防空/防折叠别名/防重复键/防重复 host 键校验 |
| T02 领域冻结模型、`ResolvePhysicalContextWindow`、`IsClaudeNative400kEligibleModel`、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~` | — | — | Spec 冻结结构 `hud.{ContextDiagnostics,ContextSourceEvidence,SanitizedHostBudgetHints,ContextTokenBreakdown,OrchestratorContextInfo,HostContextHints,AgyDBTelemetry,ContextReconcileInput}`, `hud.ResolvePhysicalContextWindow`, `hud.IsClaudeNative400kEligibleModel`, `hud.ParseAgyAutoCompactOverride`, `hud.CanonicalModelFamily`, `hud.ReconcileContextBudget`, `layout.FormatCompactCount` (`1M`/`2M`), `layout.formatMetricEx` (`~`) |
| T03 零依赖纯 Go 逐级 `os.Root` 句柄链式钉住 Zero-Mutation 只读 SQLite3/WAL 流式解析器、内容校验 `DBVersionIdentity` 与共享 `OperationBudget` | — | — | `port.{ChangeSignatureStatus,ChangeSignatureResult,ChangeSignatureCollector,DomainKeyCollector,BoundedReadResult,BoundedCacheStore,ScopedBudgetCollector,AgyConvRootResolver,SnapshotAgyConvRootVerifier,RolloutContinuityCheck,RolloutContinuityVerifier}`, `paths.AgyCLIConfigDir(env map[string]string) string`, `agydb.OperationBudget`, `agydb.DBVersionIdentity`, `agydb.ScanSink`, `agydb.ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() ScanSink) (*ScanSummary, ScanSink, error)`, `agydb.ReadFileVersionTag(budget *OperationBudget, cliDir, convID string) (DBVersionIdentity, error)`, `agydb.FastChangeSignature(budget *OperationBudget, cliDir, convID string) port.ChangeSignatureResult` |
| T04 Agy Protobuf 流式解码器、独立二进制夹具、`agydb` 采集器、动态预算存储层前置限流 `ReadBounded`、条件暂存锁控快照缓存与 `managedCacheBuckets` | T02, T03 | `hud.{AgyDBTelemetry,ContextTokenBreakdown,SpeedInfo}`, `port.{ChangeSignatureStatus,ChangeSignatureResult,ChangeSignatureCollector,DomainKeyCollector,BoundedReadResult,BoundedCacheStore,ScopedBudgetCollector}`, `agydb.{OperationBudget,DBVersionIdentity,ScanSink,ScanDatabase,ReadFileVersionTag,FastChangeSignature}` | `agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`（完整实现 6 接口）, `FileCache`/`StagingCacheStore`/`ReadOnlyCacheStore`/锁控句柄实现 `BoundedCacheStore.ReadBounded`, `managedCacheBuckets` 含 `"agydb"` 及锁控剪枝 |
| T05 四宿主 Normalizer（含 Codex `DisklessNormalizer`）、Codex Rollout 压缩/去重/完整前缀连续性/`CandidateTelemetryMigration`、Pi 1.12.0 校验/去双算/紧凑有界精确已付前缀迁移、相干合并+聚合防双算与 Daemon `"pi_usage_v2"` 能力协商/6 键白名单 | T02, T03 | `hud.{MetricRatio,TokenStats,HostContextHints,WorkspaceInfo,PiMigrationEvidence,PiMigrationEntry,PiPaidPrefixResolution}`, `port.{RolloutContinuityCheck,RolloutContinuityVerifier}`, `paths.AgyCLIConfigDir` | 四宿主输出原始 `HostUsedPct` + `HostContextHints` + 相干 Layer 1 `TokenStats`（`HasUncachedInput`）、**原子同交 `mergeCollectorResult` 相干会计合并 + `CostResolver` 聚合防双算与 Pi v2 紧凑 `<= 60 KiB` 精确已付前缀迁移/非循环延迟/拒收旧客户端及 `ledger`/`ledger_v2` `PiUsageAccountingVersion` 全链路恢复**、Codex `DisklessNormalizer`/压缩 `~total_tokens`/推理水位/单句柄 `CollectWithContinuityCheck`/`CandidateTelemetryMigration` & 零代 `CandidateFullRebuild`、`adapters/pi` 修 `cacheWrite1h`+`usage_accounting_version:2`+紧凑 `<= 60 KiB` 四阶段全信封有界 `pi_migration`（含按需 `paid` 响应、可选展示字段裁剪与发送前 fail-closed 闸门）/清切模型上下文/透传 `PI_CODING_AGENT_DIR` & `reasoning_tokens`、`daemon` 6 键白名单与 `"pi_usage_v2"` 能力协商 |
| T06 应用层端到端编排：`EvaluateTelemetryReadOnly`、`CostResolver` 物理窗委托、SWR 隔离/共享预算/强制失效/延迟发布、普通渲染撤权、`RenderFallback`/`PreviewService` 与六边形根签发 `SnapshotPrivacyPolicy` | T01, T02, T04, T05 | T01 权威配置门控、T02 对账/物理窗函数、T04 `agydb.Collector` & `ChangeSignatureResult` & `ScopedBudgetCollector`、T05 四宿主/Rollout 与计费保护 | `EvaluateTelemetryReadOnly` 顺序无关合并（含 TTFT-only + Hook 吞吐合并）、`CostResolver` 物理窗委托 `hud.ResolvePhysicalContextWindow`、`SWRCoordinator` `"agydb"` 共享预算+会话隔离+强制失效+延迟发布、`RenderService` 注入 `AgyConvRootResolver`+统一暂存/IPC/重载 `!valid` 撤权、`PreviewService`/`RenderFallback` 对账、`port.SnapshotPrivacyPolicy` L2 签发+只读 `SnapshotAgyConvRootVerifier`（同步/异步转发）+5s 去重哈希、`NewDefaultRunner` 仅向渲染管线挂载 `agydb` |
| T07 `agent-hud -p`（Inspect）六边形根验签与完整显式策略门控、无 env 双向重投影、单句柄完整前缀 SHA-256 rollout 替换、`--plain` 补齐与 5 语词典对齐 | T01, T06 | T01 `ResolveEffectiveAgyLocalDb`, T06 `SnapshotPrivacyPolicy`/`AgyConvRootResolver`/`SnapshotAgyConvRootVerifier`/`RolloutContinuityVerifier`/`ScopedBudgetCollector`/`EvaluateTelemetryReadOnly`/`ContextDiagnostics`/`ContextSourceEvidence` | `InspectService` 前置六边形根验签与完整显式策略门控（正例放行 + 9 类反例拦截）+ 双向无损重投影（物理模式保 `~`）+ 单句柄完整前缀 SHA-256 rollout 替换旧估算、`InspectModel`/`FormatInspectPlain` 展示对账+触发阈值+Pi 超大/非法 reserve 诊断+Layer1/2 Breakdown+MCP、`RedactExternalDTO` 全字段脱敏、5 语词典键同步 |

---

### 任务 1：配置契约 `context.budgetMode` / `behavior.agyLocalDb`、防 Unicode 折叠别名/空值 JSONC AST、权威隐私裁决与 CLI/Studio/Schema

**交付与验证**：端到端打通 `context.budgetMode`（默认 `"autoCompact"` | `"physical"`）与 `behavior.agyLocalDb`（默认 `true`），包含 `jsonc/store.go` 递归原始 AST 校验（按与 Go `encoding/json` 一致的 `strings.EqualFold` 匹配后强制精确规范拼写，拒绝 `null`、空串、非布尔、ASCII 大小写及 Unicode 简单折叠别名如 `"hoſtOverrides"`/`"ho\u017ftOverrides"`/`"AgyLocalDb"`/`"BudgetMode"`、同对象重复有效键含 `\u` 转义重复及 `hostOverrides` 重复 host 键）、单一权威裁决 `config.ResolveEffectiveAgyLocalDb`（含工作区根 `false` 压制全局 `hostOverrides.agy: true`、防放宽 `config.SecurityWarning` 与全 `loadErr != nil` fail-closed）、`ConfigService.Get` 默认值、`config get/set/unset/apply`、TUI `StudioModel.cleanupHostOverride` 保显式 `false`（测试置于 `tui` 包）以及 `schemas/config.schema.json` 根/`hostOverrideProfile` 双层注册。对应 Spec **ADDED Requirement 1**。

**文件**：
- 修改：`internal/domain/config/profile.go`（`ContextSpec`、`DefaultContextBudgetMode = "autoCompact"`、`BehaviorSpec.AgyLocalDb`、`Profile.Context`、`ContextBudgetMode()`、`AgyLocalDbEnabled()`、`ResolveForHost`、`CloneProfile`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`、`MergeWorkspaceOverlay` 单调收紧根与 `HostOverrides`——工作区根为 `false` 时同步收紧合并态 `HostOverrides[*].Behavior.AgyLocalDb = false`——并记 `config.SecurityWarning`、`overlayProfileFields`）
- 修改：`internal/domain/config/network_policy.go`（新增 `ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool`）
- 修改：`internal/domain/config/validate.go` & `internal/domain/config/diff.go`（校验、`ValidateAndCoerceSet`、`ValidateUnsetPath`、`isEmptyProfile` 保留显式 `false`、`DiffProfile` 产出新字段补丁）
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`validateAndNormalizeProfileAST` 使用 `strings.EqualFold` 匹配 `hostOverrides`/`context`/`budgetMode`/`behavior`/`agyLocalDb` 后强制精确规范拼写校验，拒绝 ASCII/Unicode 折叠别名、同对象重复有效键、重复 host map 键与 `null`/空串/非法值，覆盖根与 `hostOverrides.<host>`）
- 修改：`internal/app/config_service.go`（`Get` 补填默认 `context.budgetMode="autoCompact"` 与 `behavior.agyLocalDb="true"`）
- 修改：`internal/adapter/inbound/cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 注册 `context.budgetMode` 与 `behavior.agyLocalDb`）
- 修改：`schemas/config.schema.json`（根级与 `#/$defs/hostOverrideProfile` 同步注册 `context`，`#/$defs/behaviorSpec` 注册 `agyLocalDb`）
- 测试：`internal/domain/config/context_budget_config_test.go`（创建，严禁导入 `os`/`port`，仅用 `errors.New`）、`internal/adapter/outbound/storage/jsonc/context_budget_jsonc_test.go`（创建）、`internal/adapter/inbound/cli/config_context_telemetry_cli_test.go`（创建）、`internal/adapter/inbound/tui/studio_context_budget_test.go`（创建，同包直测 `StudioModel.cleanupHostOverride`）

**接口**：
- 消费：无
- 产出：
  - `type config.ContextSpec struct { BudgetMode string `json:"budgetMode,omitempty"` }`
  - `func (p config.Profile) ContextBudgetMode() string`
  - `func (p config.Profile) AgyLocalDbEnabled() bool`
  - `func config.ResolveEffectiveAgyLocalDb(global, workspace config.Profile, hostID string, loadErr error) bool`

- [x] **步骤 1：写失败测试**

  1. `internal/domain/config/context_budget_config_test.go`（`TestContextBudgetModeAndAgyLocalDbPolicyTruthTable`）：纯领域测试，覆盖默认值、全局 `false` 阻断工作区放宽并产 `config.SecurityWarning`、工作区根 `false` + 全局 `hostOverrides.agy.behavior.agyLocalDb = true` 均返 `false`、`errors.New("corrupt")` fail-closed、`ValidateAndCoerceSet`/`ValidateUnsetPath`/`DiffProfile` 保显式 `false`；
  2. `internal/adapter/outbound/storage/jsonc/context_budget_jsonc_test.go`（`TestJSONCAgyLocalDbAndBudgetModeNullAliasDuplicateAndSentinels`）：覆盖全局/工作区/`hostOverrides` 含 `{"behavior":{"agyLocalDb":null}}`、`{"context":{"budgetMode":null}}`、`{"context":{"budgetMode":""}}`、ASCII 大小写别名 `{"behavior":{"AgyLocalDb":false}}`、Unicode 简单折叠别名 `{"ho\u017ftOverrides":{"agy":{"behavior":{"agyLocalDb":true}}},"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}}}}`（含原字面 `hoſtOverrides`）、转义重复键 `{"behavior":{"agyLocalDb":false,"\u0061gyLocalDb":true}}` 及重复 host map 键 `{"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}},"AGY":{"behavior":{"agyLocalDb":true}}}}` 均报错拒绝；覆盖真实 `port.ErrWorkspaceConfigInvalid`、`port.ErrConfigRecoveredFromUndo` 与缺失 `--config` (`os.ErrNotExist`) 传入 `ResolveEffectiveAgyLocalDb` 均返 `false`；覆盖全新 JSONC 文件落盘显式 `false`；
  3. `internal/adapter/inbound/cli/config_context_telemetry_cli_test.go`（`TestCLIConfigContextBudgetModeAndAgyLocalDbRoundTrip`）：覆盖默认 `config get`、`set`/`unset`/`apply --patch-json`/`--patch-stdin` 往返与非法值非零退出；
  4. `internal/adapter/inbound/tui/studio_context_budget_test.go`（`TestStudioCleanupHostOverridePreservesExplicitAgyLocalDbFalse`）：在 `tui` 包内直测 `StudioModel.cleanupHostOverride("agy")` 保留显式 `hostOverrides.agy.behavior.agyLocalDb = false`。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/domain/config -run TestContextBudgetModeAndAgyLocalDbPolicyTruthTable && go test -race -v ./internal/adapter/outbound/storage/jsonc -run TestJSONCAgyLocalDbAndBudgetModeNullAliasDuplicateAndSentinels`
  预期：编译/断言失败。

- [x] **步骤 3：最小实现**

  按文件列表完成配置结构体、单调合并、`ResolveEffectiveAgyLocalDb`、`DiffProfile`、`jsonc` 原始 AST 防空/防别名/防重复键校验、`ConfigService.Get` 默认补填、`classifyConfigFieldKind` 与 `schemas/config.schema.json` 双层注册。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui -run 'TestContextBudgetMode|TestJSONCAgyLocalDb|TestCLIConfigContextBudgetMode|TestStudioCleanupHostOverridePreservesExplicitAgyLocalDbFalse' && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，AST 守卫绿。

- [x] **步骤 5：提交**

  `git commit -m "feat(T01): add context.budgetMode, monotonic behavior.agyLocalDb policy, and case/null-safe JSONC AST validation"`

红转绿记录：先行红绿——红：`TestContextBudgetModeAndAgyLocalDbPolicyTruthTable` / `TestJSONCAgyLocalDbAndBudgetModeNullAliasDuplicateAndSentinels` 新符号编译失败，`TestCLIConfigContextBudgetModeAndAgyLocalDbRoundTrip` 断言失败（`default config get context.budgetMode = code=2`）；绿：4 包 52 项测试 + `go vet ./...` + `TestASTArchitectureBoundaries` 全绿。

---

### 任务 2：领域冻结模型、`ResolvePhysicalContextWindow`、`IsClaudeNative400kEligibleModel`、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~`

**交付与验证**：冻结 Spec「关键接口 #2」定义的全部共享领域结构与 JSON 标签（确保内部字段全为 `json:"-"`、`ContextDiagnostics`/`ContextSourceEvidence` 完整可序列化并含 rollout 连续性 SHA-256 锚点与深拷贝助手），实现无 IO 的 `hud.ResolvePhysicalContextWindow`（显式分离 `configuredPhysicalLimit`、`hostLimit` 与 `hostLimitIsUsable`）、`hud.IsClaudeNative400kEligibleModel`、`hud.ParseAgyAutoCompactOverride`、`hud.CanonicalModelFamily`、`hud.ReconcileContextBudget`（覆盖四宿主 × 双模式统一优先级、后置缺失分子统一规则保证有效分母在双缺 `{tokens: null, percent: null}` 保留分母诊断输出 `degraded`/`UsedUnknown=true`/`HasPct=false`、Pi 非法/超大设置无覆写时在双缺态保持 `display_fallback`+`Limit=PhysicalLimit`+`EffectiveLimit=0`+`HasPct=false`+`UsedUnknown=true`、任意缺分子有百分比在 `autoCompact` 下输出 `stdin_pct_only` 保留诊断且绝不伪造 `0%`、物理模式保留分子 `Estimated` `~`、Claude 原生 1M 400K 资格与低百分比双命中歧义降级及已超 400k 恢复会话和诊断 `CompactTriggerTokens`、Pi 顶层 `enabled` 复现 Pi 1.12.0 语义、Codex 共享 `isCodexRawPhysicalSource` 处理 `builtin`/未知窗口及 `host_usable` 不双扣 90%），以及 `layout.FormatCompactCount` (`1M`/`2M`) 与 `formatMetricEx` (`~` 前缀，普通窄屏留分数、仅 L4/极窄剥离)；领域层 `metric_test.go` 仅测纯领域 `LayoutIR`，双发射器集成测试置于 `internal/adapter/outbound/emitter/uitree/` 严守六边形边界。对应 Spec **ADDED Requirement 4** 与 **MODIFIED Requirements 1 & 2**（领域与排版部分）。

**文件**：
- 修改：`internal/domain/hud/state.go`（扩展 `MetricRatio`、`WorkspaceInfo.ConversationID`、`TokenStats.{UncachedInput,HasUncachedInput,Reasoning}`、`PiPaidPrefixResolution`、`PiMigrationEntry`、`PiMigrationEvidence`、`CanonicalState.{ContextDiagnostics,HostContextHints,AgyDB,RolloutContext*,RolloutPrefixFullSHA256,PiUsageAccountingVersion,PiMigration}` 及深拷贝助手）
- 创建：`internal/domain/hud/context_budget.go`（冻结全部 Spec「关键接口 #2」结构；实现 `ResolvePhysicalContextWindow`（保留来源敏感 `provisional` 512k 守卫）、`IsClaudeNative400kEligibleModel(modelID, claudeVersion)`、`ParseAgyAutoCompactOverride`、`CanonicalModelFamily`、`ReconcileContextBudget`、`CloneContextDiagnostics`、`CloneHostContextHints`、`CloneAgyDBTelemetry`）
- 修改：`internal/domain/layout/metric.go`（`FormatCompactCount` 精确映射 `1_048_576 → "1M"` 与 `2_097_152 → "2M"`；`formatMetricEx` 对 `m.Estimated && !unknownState` 输出 `"~"` 前缀）
- 测试：`internal/domain/hud/context_budget_test.go`（创建）、`internal/domain/layout/metric_test.go`（纯领域 `FormatCompactCount` + `Builder.Build` `LayoutIR` 测试，零 adapter 导入）、`internal/adapter/outbound/emitter/uitree/context_estimate_parity_test.go`（创建，ANSI + Codex `UiTree` 双发射器宽/窄/L4/极窄 0 超宽测试）

**接口**：
- 消费：无
- 产出：
  - Spec「关键接口 #2」冻结的全部结构体与标签
  - `func hud.ResolvePhysicalContextWindow(overrideLimit, configuredPhysicalLimit, hostLimit int64, hostLimitSource string, hostLimitIsUsable bool, modelID string, catalogLimit, usedTokens int64, usedUnknown bool) (int64, string)`
  - `func hud.IsClaudeNative400kEligibleModel(modelID, claudeVersion string) bool`
  - `func hud.ParseAgyAutoCompactOverride(raw string, nominalWindow int64) (tokens int64, normalizedLabel string, ok bool)`
  - `func hud.CanonicalModelFamily(raw string) string`
  - `func hud.ReconcileContextBudget(in hud.ContextReconcileInput) (hud.MetricRatio, hud.ContextDiagnostics)`
  - `func hud.CloneContextDiagnostics(in *hud.ContextDiagnostics) *hud.ContextDiagnostics`

- [x] **步骤 1：写失败测试**

  1. `internal/domain/hud/context_budget_test.go`：
     - `TestParseAgyAutoCompactOverrideExactBigIntAndRejectOutOfRange`：覆盖 `"75.5%"`/`"0.5m"`/`" 800K "`/`"700000"` 及全部非法/越界输入；
     - `TestReconcileContextBudgetUnifiedPrecedenceAllFourHosts`：覆盖四宿主 × 双模式全矩阵（含物理模式保留 `Estimated=true` 标 `~`、全部 4 宿主 `pricing.overrides.*.contextWindow`、**Agy `provisional` 512k 在 `usedTokens=100k < 200k` 时不被粗粒度 200k `builtin` 缩小**、Agy 切出 Orchestrator、Claude 精确文档世代正例 `claude-sonnet-5`/`claude-opus-4-7`/`claude-haiku-5-5`/`claude-fable-5` 覆盖**缺失版本 `""`、精确边界 `"2.1.334"` 与 `"2.1.354"`** 含 `8k/1%` 歧义降级 `stdin_pct_only`、**显式反例 `claude-opus-4-6[1m]` 与 `claude-sonnet-4-6[1m]` 在 `8k/1%` 保持 `1% 8k/1M` (`host`)**、`version="2.1.333"` `< 2.1.334` 保持 1M、3P 网关、未知模型 `custom-1m-model`、已超 400k 恢复会话 `450k/45%`、定时 1M 例外 `320k/32%`、**Claude 禁用压缩配对三态（`BudgetMode=autoCompact, AutoCompactDisabled=true, PhysicalLimit=200_000`：`used=100k, hostPct=50` → `physical_mode`；`current_usage=null, hostPct=50` → `stdin_pct_only` 保留 `EffectiveLimit=200_000, EffectiveLimitSource="disabled", AutoCompactDisabled=true`；`current_usage=null, hostPct=null` → `degraded` 保留禁用诊断与 `Limit=200_000`）**及 `CompactTriggerTokens`/`CompactTriggerEstimated`、Pi 顶层 `enabled=false`（合法配置且有分子）切 `physical_mode`+`"disabled"` / 仅 `enabled=true` 继承 `16384` / 显式 `0` / 超大 `250k >= 200k` 得 `display_fallback`+`"pi_oversized_reserve"`+`EffectiveLimit=0` / 非法配置 `PiInvalidCompactionSetting=true`（含与 `enabled=false` 组合仍得 `display_fallback`+`"pi_invalid_settings"`+`EffectiveLimit=0`，而与显式 `pricing.overrides.<m>.contextWindow` 组合由 `"override"` 优先生效）、**后置缺失分子规则（Pi 压缩后有效分母 `{tokens: null, contextWindow: 200000, percent: null}` 在禁用压缩 `enabled=false`、显式覆写 `256k`、物理模式 `physical` 与默认压缩 `183.6k` 下均输出 `ReconcileState="degraded", UsedUnknown=true, HasPct=false` 且保留各自 `EffectiveLimit`/`EffectiveLimitSource`/`AutoCompactDisabled` 诊断与 `Limit`，对照显式实测 `tokens=0, percent=0` 正常产出 `0%`；同时覆盖两类非权威回退 `pi_invalid_settings` 无覆写与 `pi_oversized_reserve` 配对交叉夹具：双缺 `{tokens: null, percent: null}` 保持 `ReconcileState="display_fallback", Limit=200_000, HasLimit=true, EffectiveLimit=0, HasPct=false, UsedUnknown=true`，缺分子有百分比 `{tokens: null, percent: 50}` 在 `autoCompact` 下输出 `ReconcileState="stdin_pct_only", Limit=0, HasLimit=false, EffectiveLimit=0, HasPct=true, UsedPct=50, UsedUnknown=true` 并保留各自 `EffectiveLimitSource`）**、Codex 同时存在 `CodexConfigWindow=400k` 与 `host_usable=380k` 时物理模式选 `400k` 且 `258.4k` `host_usable` 不双扣 90%、仅 `builtin` 窗口无/有 `model_auto_compact_token_limit` 共享 `isCodexRawPhysicalSource`、以及未知模型 `PhysicalLimit=0` 无/有 compact limit），并验证内部字段全部 `json:"-"`；
  2. `internal/domain/layout/metric_test.go`（`TestFormatCompactCountBinaryMAndEstimatedIR`）：纯领域验证 `1_048_576 → "1M"`、`2_097_152 → "2M"`、`2_100_000 → "2.1M"` 与 `Builder.Build` 在宽/普通窄/L4/极窄生成的 `LayoutIR` 文本与宽度；
  3. `internal/adapter/outbound/emitter/uitree/context_estimate_parity_test.go`（`TestDualEmittersEstimatedContextZeroOverflow`）：经 ANSI 与 Codex `UiTree` 双发射器验证 120 列、80 列普通窄屏（保留 `~12% ~61.4k/512k`）、L4 `stripDetails`（`~12%`）与 64 列极窄屏（`~12%`）在 4 套内置预设下 0 超宽、0 折行、0 尾随空格且阈值色一致。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/domain/hud -run 'TestParseAgyAutoCompactOverride|TestReconcileContextBudget' && go test -race -v ./internal/domain/layout -run TestFormatCompactCountBinaryMAndEstimatedIR && go test -race -v ./internal/adapter/outbound/emitter/uitree -run TestDualEmittersEstimatedContextZeroOverflow`
  预期：编译/断言失败。

- [x] **步骤 3：最小实现**

  完成 `state.go`、`context_budget.go`（零 IO 纯函数）与 `layout/metric.go`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/domain/hud ./internal/domain/layout ./internal/adapter/outbound/emitter/... && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，AST 守卫绿。

- [x] **步骤 5：提交**

  `git commit -m "feat(T02): freeze domain context models, physical/effective reconciler, and 1M/2M ~ formatting"`

红转绿记录：先行红绿——红：`hud`/`layout`/`uitree` 3 包新领域符号与 `MetricRatio.Estimated` 编译失败；绿：4 包 231 项测试 + `go vet ./...` + `TestASTArchitectureBoundaries` 全绿。

---

### 任务 3：零依赖纯 Go 逐级 `os.Root` 句柄链式钉住 Zero-Mutation 只读 SQLite3/WAL 流式解析器、内容校验 `DBVersionIdentity` 与共享 `OperationBudget`

**交付与验证**：提取共享 `paths.AgyCLIConfigDir(env)`（冻结优先级 `ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > HomeDir/.gemini/antigravity-cli`，相对路径与缺失主目录一律 fail-closed 返回 `""`），定义 `port.{ChangeSignatureStatus,ChangeSignatureResult,ChangeSignatureCollector,DomainKeyCollector,BoundedReadResult,BoundedCacheStore,ScopedBudgetCollector,AgyConvRootResolver,SnapshotAgyConvRootVerifier,RolloutContinuityCheck,RolloutContinuityVerifier}` 与单一共享 `agydb.OperationBudget`（含 `RemainingReadBytes`/`RemainingAllocBytes`/预留 1B 哨兵的 `EffectiveCacheReadCap`），冻结分离缓存复用谓词 `EqualForCache`（`DBSize <= 16 MiB` 经固定 32 KiB 缓冲顺序计算 `DBContentSHA256`）与扫描一致性谓词 `EqualForScanConsistency`（**当双方均已计算 `DBContentSHA256` 时无论 `StableFileID` 真假一律要求内容摘要一致**，无摘要的 `> 16 MiB` 大库回退 100B 头 + 元数据 + `os.SameFile` + WAL 校验和完成有界流式全扫）的 `DBVersionIdentity`，实现逐级句柄链式钉住打开器（先 `paths.OpenPinnedRoot(agyCLIDir)` 再相对打开 `cliRoot.OpenRoot("conversations")` 并在读后复验双级目录身份；Windows 校验 `FILE_ATTRIBUTE_REPARSE_POINT == 0`），以及采用尝试局部隔离 `ScanSink`（拒绝的尝试零污染）的纯 Go 流式 SQLite3 B-tree + WAL 解析器（非空 `-journal` 返 `ChangeSigInvalidate` 且拒读、WAL `0x377f0682`/`0x377f0683` 大小端校验和、事务级缩容清除过期页、已提交 Page 1 重解析、精确 4 种主键 rowid 别名与缺失尾列字面量 `DEFAULT`）。对应 Spec **ADDED Requirement 2** 及其全部 Scenarios。

**文件**：
- 修改：`internal/port/outbound.go`（新增 `ChangeSignatureStatus`、`ChangeSignatureResult`、`ChangeSignatureCollector`（带 `ctx`）、`DomainKeyCollector`、`BoundedReadResult`、`BoundedCacheStore`、`ScopedBudgetCollector`、`AgyConvRootResolver`、`SnapshotAgyConvRootVerifier`、`RolloutContinuityCheck` 与 `RolloutContinuityVerifier`）
- 修改：`internal/adapter/outbound/storage/paths/paths.go`（新增共享 `AgyCLIConfigDir(env map[string]string) string` 按冻结 4 级优先级解析，拒绝相对路径与缺失主目录）
- 创建：`internal/adapter/outbound/collector/agydb/budget.go`（`OperationBudget` 统一追踪 `Ctx`、`Deadline`、`MaxReadBytes`、`MaxAllocBytes`、`MaxPages`、`MaxRows`、`MaxProtoFields` 与 `Check()` / `ChargeRead()` / `ChargeAlloc()` / `RemainingReadBytes()` / `RemainingAllocBytes()` / 预留 1B 哨兵的 `EffectiveCacheReadCap()`、context 存取与 checked 整数加法助手）
- 创建：`internal/adapter/outbound/collector/agydb/open_pinned.go`、`open_reparse_unix.go`（`//go:build !windows`）、`open_reparse_windows.go`（`//go:build windows`，校验 `FILE_ATTRIBUTE_REPARSE_POINT == 0`）（逐级 `cliRoot := paths.OpenPinnedRoot(cliDir)` → `convRoot := cliRoot.OpenRoot("conversations")`、读后复验双级目录身份、单段 `convID` 校验、叶 `Lstat`+`OpenFile(O_RDONLY)`+`SameFile` 与非空 `-journal` 检测，带测试替换注入钩子）
- 创建：`internal/adapter/outbound/collector/agydb/version_tag.go`（冻结 Spec「关键接口 #4.3」含双谓词 `EqualForCache` / `EqualForScanConsistency` 的 `DBVersionIdentity`、`FastChangeSignature(budget, cliDir, convID) port.ChangeSignatureResult`、`ReadFileVersionTag(budget, cliDir, convID) (DBVersionIdentity, error)`——`DBSize <= 16 MiB` 固定 32 KiB 缓冲计算 `DBContentSHA256` + WAL 校验和并全部计入 `budget`，`EqualForScanConsistency` 在双方 `HasContentDigest` 为真时无论 `StableFileID` 真假一律校验 `DBContentSHA256` 相等，`DBSize > 16 MiB` 置 `HasContentDigest = false` 禁缓存复用但保留 `ScanConsistent = true` 允许有界全扫）
- 创建：`internal/adapter/outbound/collector/agydb/wal.go`（WAL 32B 头校验、`0x377f0682`/`0x377f0683` 双端序校验和、计算 `CommittedWALHash`、事务级提交、`dbSize` 缩容清除 `pgno > logicalDBPages`、逻辑提交水位返回与 `budget` 检查）
- 创建：`internal/adapter/outbound/collector/agydb/ddl.go`（词法 `CREATE TABLE` 解析器：引号/反引号/方括号、嵌套括号、注释、换行、拒绝 `WITHOUT ROWID`/虚拟表/生成列/非常量默认值、精确 4 种主键 rowid 别名与缺失尾列常量 `DEFAULT`）
- 创建：`internal/adapter/outbound/collector/agydb/sqlite_reader.go`（100B DB 头、`pageSize==1→65536`、`U>=480`、`cellContentOffset==0→65536`、9B varint、3 条本地/overflow 分支与防环、记录 `BTreePagesRead`、读后按 `EqualForScanConsistency` + `SameFile` 复验、尝试局部 `ScanSink` 与 4 次重试）
- 测试：`internal/adapter/outbound/collector/agydb/sqlite_reader_test.go`（创建，含受控活跃 `sqlite3` 连接差分测试、同 inode/同大小/同 mtime/同 100B 头改 Page 2 数据页、`>16 MiB` 大库一致扫描通过且不复用缓存、recycled WAL、稀疏 `INT PRIMARY KEY`、缩容防复活、缺失默认值、4 种主键、尝试失败零泄漏、目录替换注入钩子、预算/取消测试与 `FuzzSQLiteWALReader`）、`internal/adapter/outbound/storage/paths/agy_paths_test.go`（创建，`AgyCLIConfigDir` 4 级优先级、冲突变量、相对路径拒收与缺失主目录测试）

**接口**：
- 消费：无
- 产出：
  - `port.{ChangeSignatureStatus, ChangeSignatureResult, ChangeSignatureCollector, DomainKeyCollector, BoundedReadResult, BoundedCacheStore, ScopedBudgetCollector, AgyConvRootResolver, SnapshotAgyConvRootVerifier, RolloutContinuityCheck, RolloutContinuityVerifier}`
  - `func paths.AgyCLIConfigDir(env map[string]string) string`
  - `type agydb.OperationBudget struct { ... }`
  - `type agydb.DBVersionIdentity struct { ... }` + `EqualForCache(other) bool` + `EqualForScanConsistency(other) bool`
  - `type agydb.ScanSink interface { OnGen(GenMetadataRow) error; OnStep(StepRow) error }`
  - `type agydb.GenMetadataRow struct { Idx int64; Data []byte; Oversized bool }`
  - `type agydb.StepRow struct { Idx, StepType, Status int64; Payload []byte; Oversized bool }`
  - `type agydb.ScanSummary struct { Identity DBVersionIdentity; PhysicalGenCount, MaxGenIdx int64; BTreePagesRead int }`
  - `func agydb.FastChangeSignature(budget *OperationBudget, cliDir, convID string) port.ChangeSignatureResult`
  - `func agydb.ReadFileVersionTag(budget *OperationBudget, cliDir, convID string) (agydb.DBVersionIdentity, error)`
  - `func agydb.ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() agydb.ScanSink) (*agydb.ScanSummary, agydb.ScanSink, error)`

- [x] **步骤 1：写失败测试**

  在 `internal/adapter/outbound/collector/agydb/sqlite_reader_test.go` 与 `internal/adapter/outbound/storage/paths/agy_paths_test.go` 编写：
  1. `TestSQLiteWALDiffLiveConnectionResetShrinkRecycleDefaultsPrimaryKeysAndRetryIsolation`：保持受控活跃 `sqlite3` 连接（`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0`），独立测试：(a) Page 1 100B 位移、reserved 字节、9B varint、3 条本地/overflow 分支、`>64 KiB` BLOB、`pageSize=65536`、`cellContentOffset=0`；(b) 独立测试有效未提交尾帧、旧 salt 残留尾帧、校验和损坏帧、`0x377f0682`/`0x377f0683` 双端序与物理大小/尾字节不变的 recycled WAL 复写（断言 `EqualForCache == false`）；(c) **同 inode、同大小（8,192B）、同 mtime、100B 头完全一致但 Page 2 数据页不同的原地改写**及换 inode 等长替换均断言 `EqualForCache == false`；**`StableFileID = false` 小库（8,192B）匹配元数据/100B 头/`os.SameFile == true` 但前后 Page 2 内容摘要不同断言 `EqualForScanConsistency == false`（使扫描尝试失效），配对未变更正例对照断言 `EqualForCache == false && EqualForScanConsistency == true`（允许有界扫描通过）**；**未变更的 `> 16 MiB` 主库（含 1 条有效早行 + 1 条 `> 16 MiB` 超大尾行）断言 `EqualForCache == false` 但 `EqualForScanConsistency == true` 且 `ScanDatabase` 成功扫描并产出早行**；(d) 缩容后再增长及 WAL-only Page 1 建表；(e) `ALTER TABLE steps ADD COLUMN status INTEGER DEFAULT 3`；(f) 4 种主键（含 `INT PRIMARY KEY` 稀疏插入 `1,2,5` 后插 `3`）；(g) 模拟第 1 次尝试扫到后续消失的 `gen_metadata`+`CHECKPOINT` 后撕裂重来、验证被拒尝试 1 零泄漏进最终 sink；严格校验生产扫描前后目录零变化与 `/tmp` 零副本；
  2. `TestSQLiteReaderFailClosedParentSwapJournalBudgetAndCancel`：测试校验 `<agyCLIDir>` 后经钩子替换 `conversations` 为外部符号链接（目录替换竞态）、叶符号链接、`WITHOUT ROWID`/生成列/非常量默认值、非空 `-journal`（断言 `FastChangeSignature` 返回 `ChangeSigInvalidate`）、恶意页环路、`OperationBudget` 读字节/分配字节/页数/取消限制；
  3. `TestAgyCLIConfigDirPrecedenceRelativeRejectAndMissingHome`：显式断言 `ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > HomeDir/.gemini/antigravity-cli` 冲突优先级、相对路径 fail-closed 返回 `""`（绝不回落 `HOME`）与缺失主目录返回 `""`；
  4. `FuzzSQLiteWALReader`：确保任意畸形/截断/环路输入零 panic 且严格受 `OperationBudget` 约束。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb -run TestSQLite && go test -race -v ./internal/adapter/outbound/storage/paths -run TestAgyCLIConfigDir`
  预期：编译/断言失败。

- [x] **步骤 3：最小实现**

  按文件列表完成 `port` 签名接口、`paths.AgyCLIConfigDir`、`budget.go`、`open_pinned.go`（含 `_unix.go`/`_windows.go`）、`version_tag.go`、`wal.go`、`ddl.go` 与 `sqlite_reader.go`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/storage/paths && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，真 `sqlite3` 差分测试非 SKIP 绿，AST 守卫绿。

- [x] **步骤 5：提交**

  `git commit -m "feat(T03): add chained pinned-root pure-Go SQLite3/WAL streaming reader with OperationBudget and attempt isolation"`

红转绿记录：先行红绿——红：`agydb` 与 `paths` 新符号编译失败；绿：2 包 144 项测试（含真实 `sqlite3 3.54.0` 非 SKIP 差分测试与 Fuzz 种子）+ `GOOS=windows GOARCH=amd64 CGO_ENABLED=0` 交叉构建 + `go vet ./...` + `TestASTArchitectureBoundaries` 全绿。

---

### 任务 4：Agy Protobuf 流式解码器、独立二进制夹具、`agydb` 采集器、存储层前置限流 `ReadBounded`、条件暂存锁控快照缓存与 `managedCacheBuckets`

**交付与验证**：基于 `encoding/binary.Uvarint` 实现完整规范的零依赖 Protobuf 解码器（遵循 `OperationBudget` 字段/分配上限、字段号 `1..(1<<29-1)`、fixed32/64、checked `uint64→int64`、重复标量 last-wins、重复内嵌消息合并、有符号 `Duration` 校验、`<= 32` 深度、拒绝 wire type `3/4`），使用预置在 `testdata/` 的独立非自循环脱敏二进制夹具验证；在存储层实现 `port.BoundedCacheStore.ReadBounded` 返回 `port.BoundedReadResult`（覆盖 `FileCache`、`lockedEntryCacheStore`、`StagingCacheStore`、`ReadOnlyCacheStore`，分配前 `Stat` + 精确单次分配 + `io.ReadFull` + 1B 栈哨兵，禁 `io.ReadAll` 放大，暂存防御拷贝同样受限）；实现严格符合 6 个 `port` 接口（`Collector`/`StatusCollector`/`CacheScopedCollector`/`ChangeSignatureCollector`/`DomainKeyCollector`/`ScopedBudgetCollector`）的 `agydb.Collector`，进入存储前先按剩余预算计算 `effCap = budget.EffectiveCacheReadCap(4 MiB)` 并记账全部成功与失败读/分配字节，采用**内容校验 `DBVersionIdentity` 命中零 B-tree 遍历页 + 未命中或不可验证时执行确定性有界流式全扫**，明确落实行级拒收 vs 库级失败策略，通过 `ConditionalStagingCacheStore.StageConditional` + `commitStore.WithEntryLock("agydb", ...)` 实现单调安全发布，独立分离 `HasMeasuredThroughput` 与 `HasMeasuredTTFT`（支持 `out==0` TTFT-only 行与 Hook 吞吐合并），并同步在 `file_cache.go` 与 `paths/sweeper.go` 注册 `"agydb"` 且扩展 `PruneOlderThan` 锁内复验。对应 Spec **ADDED Requirement 3** 及其全部 Scenarios。

**文件**：
- 修改：`internal/adapter/outbound/storage/cache/file_cache.go`（`managedCacheBuckets` 加入 `"agydb"`，`PruneOlderThan` 锁内身份+过期复验扩展至 `bucket == "transcript" || bucket == "agydb"`；`FileCache` 与 `lockedEntryCacheStore` 实现 `port.BoundedCacheStore.ReadBounded`，精确单次分配禁 `io.ReadAll`）
- 修改：`internal/adapter/outbound/storage/cache/staging_cache.go`（`StagingCacheStore` 与 `ReadOnlyCacheStore` 实现 `port.BoundedCacheStore.ReadBounded`，暂存防御拷贝受 `maxBytes` 硬限）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（`managedCacheBuckets` 同步加入 `"agydb"`）
- 创建：`internal/adapter/outbound/collector/agydb/proto_decoder.go`（受 `OperationBudget` 约束的完整 wire 解码器：`DecodeGenMetadataBlob`、`DecodeTokenBreakdown`、`DecodeCheckpointPayloadBytes`）
- 创建：`internal/adapter/outbound/collector/agydb/testdata/`（`README.md` 标明对齐 `ifelseboyxx/agy-hud@399a32189b` 与 Agy `v1.5.15–v1.5.30+`，独立构造并脱敏的原始二进制 `.bin` 夹具及黄金期望向量，覆盖 normal、Orchestrator、MCP child split、isBurst、isTailFlush、RetryInfo、canceled、TTFT-only `out=0`、checkpoint `30.5`(6000B)+`30.30.1`(2000B)+`30.31.1`(1000B)）
- 创建：`internal/adapter/outbound/collector/agydb/collector.go`（`Collector` 完整实现 6 接口及全部 6 条编译期断言；`WithOperationBudget(ctx)` 绑定/共享单次请求 `OperationBudget`；保留真实 `commitStore` 支持 `WithCacheStore` 注入 `ReadOnlyCacheStore`/`ConditionalStagingCacheStore`；先计算 `effCap = budget.EffectiveCacheReadCap(4 MiB)` 再经 `port.BoundedCacheStore.ReadBounded` 读缓存并将成功与失败路径的 `BytesRead`/`AllocBytes` 实时计入 `budget`；`DBVersionIdentity` 命中零 B-tree 遍历页 + 未命中/不可验证时有界流式全扫；行级拒收 vs 库级失败语义；`StageConditional` + `WithEntryLock("agydb", ...)` 单调发布；零摘要/错误明文落盘）
- 测试：`internal/adapter/outbound/collector/agydb/collector_test.go`（创建，含 `FuzzProtoDecoder`、100 MiB 畸形缓存及临近耗尽预算面对 3 MiB 有效缓存实测分配测试与探测+扫描组合预算测试）、`internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`（新增 `"agydb"` 剪枝锁交错及 `ReadBounded` 100 MiB 与低剩余预算零超额分配回归）

**接口**：
- 消费：
  - T02: `hud.{AgyDBTelemetry, ContextTokenBreakdown, OrchestratorContextInfo, SpeedInfo}`
  - T03: `port.{ChangeSignatureStatus, ChangeSignatureResult, ChangeSignatureCollector, DomainKeyCollector, BoundedReadResult, BoundedCacheStore, ScopedBudgetCollector}`, `paths.AgyCLIConfigDir`, `agydb.{OperationBudget, DBVersionIdentity, ScanSink, ScanDatabase, ReadFileVersionTag, FastChangeSignature}`
- 产出：
  - `func agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`（完整实现 `port.Collector`、`port.StatusCollector`、`port.CacheScopedCollector`、`port.ChangeSignatureCollector`、`port.DomainKeyCollector`、`port.ScopedBudgetCollector`）
  - `FileCache`/`lockedEntryCacheStore`/`StagingCacheStore`/`ReadOnlyCacheStore` 实现 `port.BoundedCacheStore`
  - `file_cache.go` 与 `paths/sweeper.go` 的 `"agydb"` 受管白名单与锁控剪枝

- [x] **步骤 1：写失败测试**

  1. `internal/adapter/outbound/collector/agydb/collector_test.go`：
     - `TestAgyDBCollectorIndependentFixturesOrchestratorBreakdownAndRowVsDBFailure`：加载 `testdata/` 独立二进制夹具写入真实 `sqlite3` DB，断言 `PlannerLimit==512_000, ExecutorLimit==480_000, CtxUsed==200_000, ProviderInputTokens==225_000, CumulativeReasoning==500, TokenBreakdown.Tools==18_000, TokenBreakdown.MCP==12_000, HasMeasuredThroughput==true, HasMeasuredTTFT==true, MeasuredTTFTMs==800, Speed.CurrentTokSec==300`；分别验证：(i) 追加单条损坏/超 `16 MiB`（使主库总大小 `> 16 MiB`）或空 `ChatModel` 的更大 `idx` 尾行经 `EqualForScanConsistency` 成功完成扫描并回退至更早可用行（`Available==true`）；(ii) 非空 `gen_metadata` 表全部行均损坏升级为库级失败（`Available==false, DBReadFailed==true`）；(iii) 损坏 `<= 16 MiB` `CHECKPOINT` 载荷回退字节长度估算且不中止全库，超 `16 MiB` `CHECKPOINT` 载荷跳过；(iv) 结构损坏或耗尽 `OperationBudget` 触发库级降级；
     - `TestAgyDBCollectorCheckpointSumClearCacheIdentityBoundedAllocAndStagedCommit`：验证 `6000+2000+1000=9000B → SummaryEstimate==3000`；验证仅 `steps` 追加完成 `PLANNER` 步即清除 `CompactionActive==false` 且忽略取消态 `CHECKPOINT`；验证未改 DB（`<= 16 MiB`）二次采集命中 `EqualForCache`（`BTreePagesRead==0`）且同 inode 同头改数据页与 recycled WAL 均判未命中并重扫；验证缓存 JSON 零摘要/错误明文；**实测 100 MiB 畸形 `"agydb"` 缓存文件、仅剩 `1 MiB` 分配预算面对有效 `3 MiB` 缓存与暂存防御拷贝、精确读边界增长（`RemainingRead=524288` 面对 `524288B` 预留 1B 哨兵零分配拒读，以及 `524287B` 读中增长至 `524288B` 总读字节严格 `== 524288` 不越界）、读中缩容短读（`Found==false` 且准确记账）及 `512 KiB` 限内单次精确分配（覆 `FileCache`/`ReadOnlyCacheStore`/`StagingCacheStore`/锁控句柄）**，以及**签名探测 + 扫描组合共享 `OperationBudget` 准确扣减并在组合超限时中止**；验证经 `StagingCacheStore` 采集时未 `Commit()` 磁盘零写入、`Commit()` 后走 `WithEntryLock("agydb", ...)` 单调写入且旧扫描不覆写新扫描；验证稀疏 `INT PRIMARY KEY` 插入 `idx=3` 与原位改写 row 1 与全新全扫结果逐字段一致；
     - `TestAgyDBCollectorBurstTailFlushRetryQuarantineCanceledAndTTFTOnly`：验证 `isBurst`、`isTailFlush`、`RetryInfo` 双非零重试、`canceled` 尾行排除出 `CurrentTokSec`/TTFT/`SessionAvgTokSec`/`CumulativeReasoning`，以及 `out=0, ttft=0.9s` 产出 `HasMeasuredThroughput==false, HasMeasuredTTFT==true, MeasuredTTFTMs==900`；验证 `ReadOnlyCacheStore` 零写盘；
     - `FuzzProtoDecoder`：确保非法字段号/截断 fixed32/64/重复消息合并/负 `Duration`/超 `OperationBudget` 零 panic。
  2. `internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`：`TestFileCachePruneAgyDBHoldsEntryLock` 与 `TestBoundedCacheStoreRejectsOversizedAndNearlyExhaustedBudgetBeforeAllocation`。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCollector && go test -race -v ./internal/adapter/outbound/storage/cache -run 'TestFileCachePruneAgyDB|TestBoundedCacheStore'`
  预期：编译/断言失败。

- [x] **步骤 3：最小实现**

  完成 `file_cache.go`、`staging_cache.go`（`StagingCacheStore` 与 `ReadOnlyCacheStore` 双包装器 `ReadBounded`）、`sweeper.go` 更新、`testdata/` 独立夹具、`proto_decoder.go` 与 `collector.go`（含全部 6 个接口编译期断言，包含 `port.ScopedBudgetCollector`）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T04): add Agy protobuf decoder, independent fixtures, staged-lock agydb collector, and managed bucket"`

红转绿记录：先行红绿——红：`agydb` 采集器与 `cache.ReadBounded` 编译失败；绿：3 包 220 项测试 + `go vet ./...` + `TestASTArchitectureBoundaries` 全绿。

---

### 任务 5：四宿主 Normalizer（含 Codex `DisklessNormalizer`）、Codex Rollout 压缩/去重/连续性锚点/`CandidateTelemetryMigration`、Pi 1.12.0 校验/去双算/紧凑有界精确已付前缀迁移、相干合并+聚合防双算与 Daemon `"pi_usage_v2"` 能力协商/6 键白名单

**交付与验证**：升级四宿主原生采集入口与协议边界，并在**同一提交内原子安装全部相干合并与计费输入保护（消除任何 T05→T06 中间提交计费回归）**：(1) 全宿主保留原始 `HostUsedPct`/`HasHostUsedPct`/`HasHostUsed`，禁 `!hasUsed` 反推 `used`，按相干 Layer 1 核算填 `UncachedInput`/`HasUncachedInput`/`Input`/`Total`（向上归一化低报 `total_tokens` 并保留 `CacheRead==0 && CacheWrite>0`），并**同步原子更新 `render_service.go` 的 `mergeCollectorResult`（以单一相干会计元组整组复制获胜源 `Total`/`UncachedInput`/`HasUncachedInput`/`Input`/`Output`/`CacheRead`/`CacheWrite`/`Reasoning`/`CacheHot`/`CacheRatio`，绝不残留失利源陈旧 `UncachedInput`）与 `cost_resolver.go` 的 `extractCanonicalModelUsage`（优先消费 `HasUncachedInput`/`UncachedInput`，且对 `ModelUsageIncomplete && len(ModelUsage)==0` 一律返回 `(nil, false)` 禁止活跃模型聚合重算并只读冻结既有水位/锁定/基线/锚点、`ShouldCommit=false, NeedAuthoritativeResync=false`，覆盖已迁移 v2、迁移中 v0 与新会话）** 彻底杜绝混合缓存双算、陈旧未缓存少算与 `cap=0` 被丢弃归属导致的跨模型虚增；(2) Claude 独立于 stdin effort 读取用户 `SettingsCache`（`NormalizeDiskless` 跳过；支持 `autoCompactEnabled: false` 与同文件 `modelSettings[canonicalModel].autoCompactWindow` 优先于顶层 `autoCompactWindow`，含 `"auto"` 恢复默认）、解析支持 `K`/`M` 后缀的 `CLAUDE_CODE_AUTO_COMPACT_WINDOW`（正值 `<100k` 钳至 `100k`）与 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE ∈ [1,100]`、透传 `ClaudeVersion`（`payload.version`）、标 `ClaudeIsOfficialAPI`（独立于原生模型资格）、将全 0 `current_usage` 视同 `null`、显式宿主 `0%` 阻断旧 transcript 回填；(3) Pi 两端放行 `PI_CODING_AGENT_DIR`（`adapters/pi/client.ts` 与 `daemon/server.go`）；**Daemon 能力协商**：`daemon/server.go` 在 `HelloResponse.Capabilities` 声明 `"pi_usage_v2"` 并转发紧凑 `SessionMigrationPrefixTargets (map[keyHash][10]int64)` / `SessionAccountingVersion`，`adapters/pi/client.ts` 对缺失 `"pi_usage_v2"` 能力的旧 Daemon 触发重启升级（即使版本为 `"dev"`/相等）且凡最终连接仍缺失该能力一律 fail-closed 断开返回 `null`（零发送 v2 载荷）；严格复现已安装 Pi 1.12.0 `getCompactionEnabled()` + `getCompactionSettings(model)`（顶层 `enabled` 按 JS `?? true`/真值语义，省略/`null`→`true`，`false`/`0`/`""`→`false`，非零数/非空串 `"false"`/`{}`/`[]`→`true` 且不抛错；对会抛错的 `reserveTokens`/`keepRecentTokens`（含 `null`）与非普通对象 `modelOverrides[provider/id]`（含 `null`/`[]`）在判 `enabled` 前标 `PiInvalidCompactionSetting=true`；合法时区分缺省 reserve 与显式 `0`）；`adapters/pi/state.ts` + `extension.ts` 修复 `cacheWrite1h` 双算、缺 `totalTokens` 补缓存和、切模型 `getContextUsage()` 失败清空旧上下文、透传 `usage.reasoning_tokens`、`usage_accounting_version: 2` 与**紧凑单对象 `pi_migration`**（24 位 hex 模型键摘要 + 10 整数定长元组 + `base_leaf_same_as_current` / 同值省略 + 16 位 hex `target_hash` 按需 `paid` 响应，配合**四阶段全信封 `<= 60 KiB` (`<= 61,440 B < 64 KiB`) 无条件硬守卫**：Stage 1 降级 `pi_migration` 为 `{incomplete:true, budget_exceeded:true}` 保全 `model_usage` → Stage 2 裁剪 `model_usage` 至 `cap=0` 标 `model_usage_incomplete:true` → Stage 3 裁剪/省略纯展示可选信封元数据（`session_name`/`git_branch`/`model.display_name`/`thinking_level`/`route_tag`/`rate_limit_headers`/`tools`/`mcp`/`activity`/`speed`，严禁修改 `model.id`/`session_id`/`branch_proof` 计费身份字段）→ Stage 4 标记后最终 UTF-8 复检若仍 `> 61,440 B` 则 `toPayload()` 返 `null` 且 `DaemonClient.render()` 发送前双重校验拒发零循环；`resyncKey` 纳入查询摘要防漏触发且防死循环）；**原子同步落地 `CostResolver` Pi v0→v2 精确已付前缀迁移**（显式要求权威当前观测与完整 `PiMigration`、`BudgetExceeded`/键哈希碰撞/无匹配前缀 `matched=false`/不变式失配一律 fail-closed 非循环延迟 `ShouldCommit=false, NeedAuthoritativeResync=false`、Case A/B O(1) 精确迁移、Case C 按需已付前缀重建与数学不变式校验、保留独立 `LockedBaselineNano` 含 `$0` 基线防聚合双算、延迟迁移冻结完整锚点、拒收旧版 v0 客户端降级、保留 Rule 3/Rule 4 分叉裁决）以及 `port.CostState`/`LedgerOutbox*`/`LedgerSessionWatermark` + `cache/{cost_state,ledger,ledger_v2}.go` 全链路 `PiUsageAccountingVersion` 恢复传播；(4) Codex 实现 `port.DisklessNormalizer`（`NormalizeDiskless` 跳过 `config.toml` 读盘与锁），读取 `config.toml` 顶层与活动 `[profiles.<profile>]`、`codex_speed.go` 仅由累计/去重记录推进 `AppliedReasoning`/`AuthoritativeReasoning`（`last_token_usage` 仅诊断不重复累加）、`turn_context` 切模型清旧上下文、仅在 64 字节 SHA-256 块边界持久化零原始输入残余的 `AlignedPrefixHashState` + `AlignedPrefixOffset`（校验内部残余缓冲 `[36..100)` 全 `0x00`）以 O(delta) 维持 `RolloutPrefixFullSHA256` 并实现 `port.RolloutContinuityVerifier.CollectWithContinuityCheck`（同一打开 `*os.File` 同步验签与读取最新测量，零 TOCTOU），新增完整 `CandidateTelemetryMigration` + `verifyTelemetryMigration`（含并发胜者 `isCompatibleMigrationWinner` 兼容性检查、不兼容暂存返 `ErrStagedCommitConflict`）以及 `CandidateFullRebuild` 严格分离旧 v1/v2 重建与零代 v3 真替换；(5) Agy Normalizer 保留 `ConversationID`、原始 `HostUsedPct` 与 `AGY_CLI_AUTO_COMPACT_OVERRIDE`，`transcript/agy.go`、`settings/json_settings.go`、`agydb` 与组合根四处严格共用冻结优先级的 `paths.AgyCLIConfigDir(env)`。对应 Spec **MODIFIED Requirement 1** 与 **关键接口 #3**。

**文件**：
- 修改：`internal/port/outbound.go`（`CostState`/`LedgerOutboxEntry`/`LedgerOutboxCommit`/`LedgerSessionWatermark` 加入 `PiUsageAccountingVersion`）& `internal/port/inbound.go`（`RenderResult` 与 `PreparedRender` 加入 `SessionMigrationPrefixTargets map[string][10]int64` 与 `SessionAccountingVersion int`）
- 修改：`internal/app/cost_resolver.go`、`internal/app/render_service.go`（**`mergeCollectorResult` 相干会计元组整组复制防陈旧 `UncachedInput` 少算** + 转发 `SessionMigrationPrefixTargets` 与 `SessionAccountingVersion` 至 `PreparedRender`/`RenderResult`）、`internal/adapter/outbound/storage/cache/cost_state.go`、`internal/adapter/outbound/storage/cache/ledger.go` & `internal/adapter/outbound/storage/cache/ledger_v2.go`（`extractCanonicalModelUsage` 消费 `HasUncachedInput`/`UncachedInput` 防混合缓存聚合双算且对 `ModelUsageIncomplete && len(ModelUsage)==0` 禁止活跃模型聚合重算；被丢弃归属全局只读冻结既定水位/锁定/基线/锚点且 `ShouldCommit=false, NeedAuthoritativeResync=false`（覆盖已迁移 v2/迁移中 v0/新会话）；Pi v2 权威校验 + `PiMigration` 紧凑 24-hex 索引解码与碰撞校验 + `BudgetExceeded` 非循环延迟 + Case A/B/C 按需精确已付前缀重建与不变式校验 + `matched=false` fail-closed 延迟不循环 + 保留 `$0` `LockedBaselineNano` 防 `$2→$4` 双算 + 延迟锚点冻结 + 拒收旧版 v0 客户端降级；`PiUsageAccountingVersion` 全链路贯穿 Outbox/活跃与归档水位/`ledger.go` `LookupSessionWatermark`/恢复 `CostState`/`buildOutboxCommitID` 与纯版本切换检查点）
- 修改：`internal/adapter/outbound/host/claude/effort_settings.go` & `internal/adapter/outbound/host/claude/normalizer.go`（透传 `ClaudeVersion`、`autoCompactEnabled: false`、`modelSettings` `"auto"` 与数值窗口）
- 修改：`internal/adapter/outbound/collector/transcript/{cursor.go,anchor.go,collector.go,agy.go,codex_speed.go}`（`cursor.go` 显式 `0%` 守卫、独立 `RolloutContext*`、64B 块对齐零残余 `AlignedPrefixOffset`/`AlignedPrefixHashState` + `RolloutPrefixFullSHA256`、保留仅缓存写与相干 `Total`、`TelemetryFieldsVersion`；`anchor.go`/`collector.go` 新增 `CandidateTelemetryMigration`、`verifyTelemetryMigration`、`isCompatibleMigrationWinner`、`CandidateFullRebuild` 严格区分 v1/v2 vs 零代 v3 分支、以及单句柄 `CollectWithContinuityCheck` 实现 `port.RolloutContinuityVerifier`；`agy.go` 改调 `paths.AgyCLIConfigDir`；`codex_speed.go` 推理去重水位、切模型清上下文与压缩 `Estimated=true`）
- 修改：`internal/adapter/outbound/storage/settings/json_settings.go`（Agy 路径改调 `paths.AgyCLIConfigDir`）
- 修改：`adapters/pi/client.ts`（`DISPLAY_ENV_ALLOWLIST` 加 `"PI_CODING_AGENT_DIR"`；`"pi_usage_v2"` 能力协商自动重启升级及 fail-closed 拒发；发送前双重校验 `<= 61,440 B` 拒发超限载荷；透传紧凑 `sessionMigrationPrefixTargets`/`sessionAccountingVersion`）、`adapters/pi/state.ts`（修 `cacheWrite1h`、补缺 `totalTokens` 缓存和、切模型清空旧上下文、透传 `usage.reasoning_tokens`、`usage_accounting_version: 2`、紧凑 `pi_migration` 单对象含按需 `paid` 响应及四阶段全信封 `<= 61,440 B` 无条件守卫（含可选展示元数据裁剪、标记后 UTF-8 复检与必选字段超限返回 `null`），将 `pendingMigrationPrefixTargets` 绑定至 `(baseLeafEntryId, baseStateRevision)` 保留直至迁移完成或锚点变化）& `adapters/pi/extension.ts`（处理 `toPayload() === null` 安全跳过零重试循环、处理 `sessionMigrationPrefixTargets` 纳入 `resyncKey` 摘要触发单次重同步，收到 `sessionAccountingVersion >= 2` 后清理历史查询）
- 修改：`internal/adapter/inbound/daemon/{protocol.go,server.go}`（`allowedDaemonEnvKeys` 加 `"PI_CODING_AGENT_DIR"`；`HelloResponse.Capabilities` 加入 `"pi_usage_v2"`；`RenderResponse` 透传紧凑 `SessionMigrationPrefixTargets` 与 `SessionAccountingVersion`）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（`SettingsCompactionCache` 严格复现 Pi 1.12.0 `enabled` JS 真值语义与抛错 `reserveTokens`/`keepRecentTokens`/`modelOverrides[provider/id]` 校验、受信任全局默认、`NormalizeDiskless` 跳过、低报 `total_tokens` 归一化、`reasoning_tokens`、`usage_accounting_version` 与紧凑 `pi_migration` 解码校验）
- 修改：`internal/adapter/outbound/host/codex/normalizer.go`（实现 `port.DisklessNormalizer` 及编译期断言、`ConfigCache` 读 `config.toml` 顶层与活动 profile、`CodexWindowIsUsable`、禁反推 `used`、相干 `UncachedInput`）
- 修改：`internal/adapter/outbound/host/agy/normalizer.go`（保留 `ConversationID`、原始 `HostUsedPct`、`AGY_CLI_AUTO_COMPACT_OVERRIDE`、相干 `UncachedInput`）
- 测试：更新/新增 `internal/adapter/outbound/host/{agy,claude,pi,codex}/normalizer_test.go`、`internal/adapter/outbound/collector/transcript/{context_accuracy_test,phase2_transcript_test}.go`、`internal/adapter/outbound/storage/settings/` 测试、`internal/adapter/inbound/daemon/server_test.go`、`internal/app/cost_resolver_test.go`、`internal/app/cost_and_quota_capabilities_test.go`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`

**接口**：
- 消费：T02 `hud.{MetricRatio, TokenStats, HostContextHints, WorkspaceInfo, PiMigrationEvidence, PiMigrationEntry, PiPaidPrefixResolution}`、T03 `port.RolloutContinuityCheck`, `port.RolloutContinuityVerifier`, `paths.AgyCLIConfigDir`
- 产出：四宿主 `Normalizer`（全部实现 `DisklessNormalizer`）完整输出原始 `HostUsedPct` + `HostContextHints` + 相干 Layer 1 `TokenStats`（`HasUncachedInput`）；原子配套的 `mergeCollectorResult` 相干合并、`CostResolver` 聚合防双算、Pi v2 紧凑 `<= 60 KiB`（`<= 61,440 B`）全信封有界精确已付前缀迁移与 `ledger`/`ledger_v2` `PiUsageAccountingVersion` 恢复传播；`transcript.Collector` 实现单句柄 `port.RolloutContinuityVerifier.CollectWithContinuityCheck`、零残余 64B 块对齐全前缀 SHA-256、去重 `Reasoning`、完整 `CandidateTelemetryMigration`（含暂存并发冲突校验）及严格分离 v1/v2 vs 零代 v3 的 `CandidateFullRebuild`；Daemon 6 键白名单与 `"pi_usage_v2"` 能力协商；修复后的 Pi TS 扩展。

- [x] **步骤 1：写失败测试**

  1. Claude (`host/claude/` + `transcript/context_accuracy_test.go`)：stdin 含 `effort="high"` 时仍读 `settings.json` `autoCompactWindow`、`autoCompactEnabled: false`（含实测、纯 `%` `current_usage==null && used_percentage==50` 与双缺 `null` 三态）、以及 `autoCompactWindow=500000` + `modelSettings["claude-sonnet-5"].autoCompactWindow="auto"` 清除顶层设置；透传 `payload.version`（含缺失 `""`、`"2.1.333"`、`"2.1.334"`、`"2.1.354"`）；`CLAUDE_CODE_AUTO_COMPACT_WINDOW="80k"` 钳至 `100k`、`"0.6M"` 得 `600k`；`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` 边界 `0/1/100/101`；全 0 `current_usage` 判 `UsedUnknown=true`；`current_usage==null && used_percentage==50` 不反推 `used`；`current_usage==null && used_percentage==0` 阻断旧 150k transcript 回填；
  2. Pi + 相干合并/计费保护 + Daemon 能力协商 (`host/pi/` + `daemon/` + `internal/app/cost_resolver_test.go` + `internal/app/cost_and_quota_capabilities_test.go` + `adapters/pi/__tests__/phase2_telemetry_branch.test.ts`)：
     - 仅顶层 `compaction.enabled` 生效（忽略 `modelOverrides[provider/id].enabled`）；**Pi 1.12.0 运行时等价 `enabled` 夹具**：`enabled: "false"` / `1` / `{}` / `[]` → truthy（`AutoCompactDisabled=false, PiInvalidCompactionSetting=false`）；`enabled: 0` / `0.0` / `""` / `false` → falsy（`AutoCompactDisabled=true, PiInvalidCompactionSetting=false`）；`enabled: null` → 默认 `true`（`AutoCompactDisabled=false, PiInvalidCompactionSetting=false`）；**抛错非法配置夹具**：`reserveTokens`/`keepRecentTokens` 为负数/小数/超安全整数 `9007199254740992`/`null`、`modelOverrides[key]` 为非对象/`null`/`[]`、非法顶层 `reserveTokens=-1` 配合法 `modelOverrides[key].reserveTokens=20000`、非法 `reserveTokens=-1` 配 `compaction.enabled=false` 均置 `PiInvalidCompactionSetting=true`；压缩后 `{used_tokens: null, max_tokens: 200000, used_percentage: null}` 归一化产出 `HasHostUsed=false, HasHostUsedPct=false, UsedUnknown=true`；合法场景覆盖精确 `provider/id`、仅 `enabled=true` 不算显式 reserve、显式 `0`、oversized `250k`、忽略未信任 `<cwd>/.pi/settings.json`；
     - `cacheWrite=1000 & cacheWrite1h=600` 得 `cacheWrite5m=400, cacheWrite1h=600, CacheWrite=1000, Total=2900`、紧凑 `pi_migration` 导出精确 24-hex 键索引与按需 `paid` 前缀响应（不受 `MAX_MODEL_USAGE_ENTRIES` 截断）、**32 × 400 字符满模型 Case C 载荷回归（实测序列化总字节严格 `<= 61,440 B (< 64 KiB)`、`budget_exceeded == false` 且 1 次重同步成功完成 32 模型迁移）**、**32 × 1,900 字符溢出回归（优先移除 `pi_migration.entries` 置 `budget_exceeded: true`，仍超再裁 `model_usage` 保证 `<= 61,440 B`，Go 端触发非循环 fail-closed 延迟 `ShouldCommit==false, NeedAuthoritativeResync==false`）**、**65,536 字符超长 `session_name` 与 33,000 字符活跃 `model.id` 回归（经 Stage 3 有界裁剪/省略纯展示字段 `session_name`/`model.display_name` 后总字节 `<= 61,440 B` 且 `model.id` 计费身份原样保留）**、**65,000 字符必选 `model.id` 回归（无法在不破坏计费身份下装入 `61,440 B` → Stage 4 `toPayload() === null` 且 `DaemonClient.render()` 发送前拒发，断言零发送 IPC 请求、零自动重试循环）**、**精确边界回归（`61,440 B` 放行 vs `61,441 B` 触发降级/守卫且写入全部 `incomplete`/`budget_exceeded` 标记后复检仍 `<= 61,440 B`）**、混合含/缺 `totalTokens` 分支与低报 `total_tokens=100k` 归一化至 `170k`（更新 `pi/normalizer_test.go:171`）、切模型 `getContextUsage()` 返 `undefined` 清空旧上下文；
     - **Daemon 6 键白名单与 `"pi_usage_v2"` 能力协商**：验证 `hello_ok` 包含 `"pi_usage_v2"`、Daemon 透传 `PI_CODING_AGENT_DIR` 且拦截 API Key；更新 `phase2_telemetry_branch.test.ts:445,507` 模拟服务能力并新增两项测试：(i) 缺失 `"pi_usage_v2"` 但含 `"shutdown"` 的旧 Daemon（含 `"dev"` 与同版本号）被自动重启升级；(ii) 缺失 `"pi_usage_v2"` 且无 `"shutdown"` 或 shutdown ACK 失败/旧二进制的 Daemon 被 `DaemonClient` fail-closed 断连返回 `null`（断言零发送 v2 `render` 请求）；端到端 Case C 重同步测试验证单次 `sessionMigrationPrefixTargets → pi_migration.entries[kh].paid` 往返成功且无死循环；
     - **T05 独立提交期相干合并与计费回归（`TestT05MergeCollectorResultCoherentTokensIntoCostResolver`、`TestCostResolverAggregateUncachedNoDoubleChargeAndPiV2Transition` + `cost_and_quota_capabilities_test.go`）**：(i) **端到端渲染管线采集器→合并→计费器回归（经 `app_test` 公开 `RenderService` 管线触发真实 `mergeCollectorResult` → `CostResolver`）**：Codex 已知模型配非空 stdin `Tokens`（`UncachedInput=100, HasUncachedInput=true, Input=100, Total=100`）与桩 rollout 采集器返回的更大无模型归属聚合 `Tokens`（`UncachedInput=1000, HasUncachedInput=true, CacheRead=400, CacheWrite=1000, Input=2400, Total=2400`）合并后，断言 `CostResolver` 精确按 `1000` 未缓存输入（而非陈旧 `100` 亦非双算 `2400`）计价；另测直接提取器 cache-only、mixed-cache 与旧快照 `!HasUncachedInput` 兼容；(ii) Pi v0→v2 全部路径：(a) Case A 同叶（`base_leaf_same_as_current`）零回算并写版本检查点；(b) Case A 首次升级分支推进新增 `+100` 5m 写；(c) Case A `>200k` 历史消息由 LongContext 重分类为 Normal 零双算且新消息精确计收；(d) Case B 零膨胀部分覆盖精确保留 `old`；(e) **Case C 按需精确已付前缀重建**：(e1) **混合留存 100 写反例**（已付隐式 `(1000,600)→(400,600)` + 未付显式 `(100,600)` → 精确加收 `100` 5m + `600` 1h）；(e2) **同三元组不可区分 History A vs History B 对**（相同 `(old=(1000,600), legacyBase=(2000,1200), v2Base=(1400,1200))`，History A 精确加收 `1000` 5m，History B 精确加收 `400` 5m）；(e3) **已付 LongContext + 未付 Long→Normal 跨桶差异费率反例**（已付 `250k` Long + 未付 `199k` 跨 200k 移至 Normal，在 Normal `$1/M` vs Long `$2/M` 费率下断言两桶锁定向量 `(N:0, L:250k)` 与精确新增金额 `$0.199` 而非 `$0.398`）；(e4) 无匹配前缀 `matched=false`、伪造违背不变式的 `PaidV2`（线格式 `paid.v`）及 `BudgetExceeded=true` 均 fail-closed 非循环延迟迁移（`ShouldCommit==false, NeedAuthoritativeResync==false`）；(f) 缺权威或截断多轮延迟锚点冻结（冻结在 `A` 直至完整权威重试 `B` 精确计收 `+100`）；(g) **合法 `$0` `LockedBaselineNano` 聚合→权威防双算**（直读 + 活跃/归档账本淘汰恢复输出 `$2` 而非 `$4`）；(h) 淘汰 `CostState` 后从活跃/归档账本水位恢复保持 `PiUsageAccountingVersion==2`；(i) 已迁 v2 会话拒收旧版 v0 客户端与 Rule 3/Rule 4 分叉保留不变；**(j) 已迁 v2 双模型差异定价会话 `cap=0` 被丢弃归属与恢复回归**：已迁 v2 会话（`cheap` `$1/M` 100k = `$0.10` + 活跃 `expensive` `$10/M` 100k = `$1.00`，已锁基线与 `daily-cost-v2.json` 账本均为 `$1.10`，`cost.enabled=true`，同分支不变）遭遇 65,536 字符 `session_name` 迫使 Stage 2 `cap=0` 丢弃 `model_usage`（`ModelUsageIncomplete=true`，保留 200k 聚合输入）并经 Stage 3 缩减为合法 `<= 61,440 B` 载荷后送入 `CostResolver` → 断言有界渲染正常展示 `$1.10`、`ShouldCommit==false`、`NeedAuthoritativeResync==false`（零重同步循环）、零 Outbox 写入、水位/锁定/基线/锚点原样不变，随后恢复完整 `model_usage`（零新增用量）→ 断言会话与账本金额均严格保持 `$1.10`（绝不抬高至 `$2.00`）；
  3. Codex (`host/codex/` + `transcript/{context_accuracy_test,phase2_transcript_test}.go`)：编译期断言 `port.DisklessNormalizer` 与阻塞 `config.toml` 读者验证 `NormalizeDiskless` 零 IO；`config.toml` `[profiles.work]` 解析；`testdata/codex_rollout_hybrid.jsonl` 全量/增量/逆序 + 重复 `token_count` + 仅 `last_token_usage` 断言累计 `Reasoning == 200`；**非 64B 对齐敏感尾游标测试**：`offset = 102437` 尾部含 `"sk-ant-secret987654321"` → 断言落盘游标 JSON 与 Base64 解码后的 `AlignedPrefixHashState` 零含该敏感串且 `[36..100)` 全 `0x00`，增量续算至 `102599` 与全量 SHA-256 逐字节一致；**旧游标迁移与断裂回归**：(a) **未变更旧 v1/v2 游标（`SchemaVersion=1/2, Offset>0, SourceGen=0, PersistedSourceGen=5`，双计费态）→ 开计费锚定 `SourceGen=5`（零重算），停计费后恢复亦校准至 `5`**；(b) 已锚定 v3 `SourceGen=3`（等偏移 & 前进偏移 → 保持 `SourceGen=3`）；(c) 连续 v3 `SourceGen=0`（等偏移 & 前进偏移，覆盖 `CostEnabled=true, PersistedSourceGen=5 → 5`、`CostEnabled=false → SourceGen=1, SourceGenUnanchored=true`、`UnanchoredSawRebuild=true → 6`）；(d) 连续性破坏的零代 v3 游标（`SchemaVersion=3, SourceGen=0, SourceGenUnanchored=false, Offset>0`）在 `!CostEnabled` 替换文件 → `SourceGen=1, SourceGenUnanchored=true, UnanchoredSawRebuild=true`，随后恢复计费 (`PersistedSourceGen=5`) 校准至 `6 > 5`；(e) 等偏移并发竞争（`CostEnabled=true` vs `CostEnabled=false`，含 `StagingCacheStore` 暂存提交返 `port.ErrStagedCommitConflict` 与直写重扫收敛）；保留 `mcp_named_e2e_test.go:617-639` 回归；单句柄 `CollectWithContinuityCheck` 测试：`100 KiB` 历史前缀中段 `50 KiB` 篡改拒收、路径替换钩子无 TOCTOU 混用、真追加通过；`turn_context` 切模型清旧上下文；压缩 `last_token_usage.total_tokens=42_000` 写 `RolloutContext*` 与 `RolloutPrefixFullSHA256`；仅缓存写（`CacheRead==0, CacheWrite>0`）保留；
  4. Agy (`host/agy/` + `storage/settings/` + `transcript/` + `agydb/`)：`session_id != conversation_id` 两者均保留；保留 `HostUsedPct` 与 `AgyOverrideRaw`；验证 `ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > HomeDir` 在 `transcript`、`settings`、`agydb` 与组合根解析四处冲突变量输出同一精确规范根目录。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/host/... ./internal/adapter/outbound/collector/transcript ./internal/adapter/inbound/daemon && go test -race -v ./internal/app -run 'TestT05MergeCollectorResult|TestCostResolverAggregateUncached|TestCostLedger' && node --test adapters/pi/__tests__/phase2_telemetry_branch.test.ts`
  预期：新增断言失败。

- [x] **步骤 3：最小实现**

  按文件列表原子完成四宿主 Normalizer、Codex `DisklessNormalizer` & Rollout/游标迁移、`render_service.go` `mergeCollectorResult` 相干会计元组整组合并、`CostResolver` 聚合防双算 + Pi v2 紧凑 `<= 60 KiB`（`<= 61,440 B`）全信封有界精确已付前缀迁移、`cache/{cost_state,ledger,ledger_v2}.go` 账本恢复传播、Daemon 6 键白名单 + `"pi_usage_v2"` 能力协商、Pi TS 扩展与共享 `paths.AgyCLIConfigDir`（同步更新 `codex/normalizer_test.go:166`、`claude/normalizer_test.go:122`、`pi/normalizer_test.go:171`、`agy/v2_normalizer_test.go` 及 `phase2_telemetry_branch.test.ts:445,507`）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/host/... ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/storage/settings ./internal/adapter/outbound/storage/cache ./internal/adapter/inbound/daemon ./internal/app && node --test adapters/pi/__tests__/*.test.ts && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过（验证 T05 中间提交全仓库含 `internal/app` 零计费与上下文回归）。

- [x] **步骤 5：提交**

  `git commit -m "feat(T05): upgrade four-host normalizers, atomic billing safeguards, Pi v2 paid-prefix migration & daemon capability negotiation, and Codex v3 migration"`

红转绿记录：先行红绿——红：9 个新增 T05 Go/TS 测试文件均按目标符号或目标断言失败；绿：9 个 Go 目标包 480 项测试 + Pi TS 46 项测试 + `go vet ./...` + `TestASTArchitectureBoundaries` + `go.mod`/`go.sum` 零改动全部通过。

---

### 任务 6：应用层端到端编排：`EvaluateTelemetryReadOnly`、`CostResolver` 物理窗委托、SWR 隔离/共享预算/强制失效/延迟发布、普通渲染撤权、`RenderFallback`/`PreviewService` 与 `SnapshotPrivacyPolicy` 显式锁存

**交付与验证**：打通完整渲染、上下文对账、预览、SWR 与持久化闭环（并保证 T06 独立提交期对 `InspectService` 严守 fail-closed 零 DB 探测）：(1) `CostResolver` 物理窗口解析委托给共享 `hud.ResolvePhysicalContextWindow`（计费防双算、Pi v2 精确迁移与账本恢复已在 T05 原子完成）；(2) `EvaluateTelemetryReadOnly` 解除 `s.costResolver != nil` 门控并顺序无关合并 `agydb`/Hook/`transcript`（支持 `HasMeasuredTTFT` 与 Hook 吞吐合并，相干合并 Layer 1 `Tokens`，`Compactions` 取 `max`）；(3) 移除后置 `applyContextWindowFallback(&state)`；(4) `RenderService` 对 `agydb` 在**普通渲染与 `PrepareRender`** 一律启用独立 `ConditionalStagingCacheStore` 与 SWR `DeferPublication`/`DeferBackground`，在采集后复验配置摘要时将 `!valid`/重载出错/撤权统一判为 `agyLocalDbAllowed = false` 并彻底丢弃 `state.AgyDB` 与所有延迟发布闭包，IPC 非默认 `ConfigPath` 强制禁读，Codex `Used==0` 触发 rollout 补采，维持 Claude `minimal` 条件零 transcript 门控（含官方宿主费用开计费零调用回归）；(5) `RenderFallback`（延伸 `phase3_app_test.go` 测真实 Codex 无盘回退）与 `PreviewService`/TUI Studio 接入共享纯对账；(6) `SWRCoordinator` 在入口调用 `ScopedBudgetCollector.WithOperationBudget(ctx)` 实现探测+采集共享预算，按 `DomainKeyCollector`（`convRoot + convID`）隔离 `"agydb"`、不替换 `TranscriptPath`、消费 `ChangeSignatureResult` 强制失效（穿透熔断与 `<25ms` 预算）并仅发布验证扫描绑定的 `ScanChangeSig`；(7) **六边形根目录签发/只读验签与安全分阶段挂载**：`cli/root.go` 在 T06 仅向 `buildRenderPipeline`（`RenderService`/`SWRCoordinator`）挂载 `agydb.NewCollector` 与 `port.AgyConvRootResolver`，并在 `NewDefaultRunnerWithOptions` 构造 `InspectService` 的 `roCollectors` 时**显式排除 `col.Name() == "agydb"`**（将 `InspectService` 的 `agydb` 挂载与 `SetAgyConvRootResolver` 注入推迟至 T07 与强制前置门控原子同交！）；`RenderService` 仅填临时非序列化 `SessionSnapshot.AgyConvRoot`（`json:"-"`），HMAC 签发（域分离 `"agy-conv-root\x00"`）严格在 `SessionSnapshotStore.SaveIfChanged` 持 L2 锁时执行（`PrepareRender` 零创建 `.hmac.key`；`AsyncSessionSnapshotStore` 克隆并转发至后台写入者），`SessionSnapshotStore` 与 `AsyncSessionSnapshotStore` 同步实现只读 `port.SnapshotAgyConvRootVerifier`；持久化无 `omitempty` 内部字段的 `PrivacyPolicy *port.SnapshotPrivacyPolicy` 并全量纳入 `sessionHashPayload` 5s 去重哈希，解码严格校验存在性与 JSON 类型，持久化脱敏 `ContextDiagnostics`/`ContextSourceEvidence`（含 `RolloutPrefixFullSHA256`）。对应 Spec **ADDED Requirements 1–4** 与 **MODIFIED Requirement 1** 端到端集成。

**文件**：
- 修改：`internal/port/outbound.go`（新增 `SnapshotPrivacyPolicy` + `IsCompleteV1()`；`SessionSnapshot` 加入 `PrivacyPolicy` 与 `AgyConvRoot` (`json:"-"`)）
- 修改：`internal/app/cost_resolver.go`（物理窗口解析委托 `hud.ResolvePhysicalContextWindow`）
- 修改：`internal/app/telemetry_eval.go`（无 `CostResolver` 走共享物理窗+对账、顺序无关合并 `AgyDB`/Hook/`transcript` 含 TTFT-only+Hook 吞吐合并、相干 Layer 1 `Tokens`）
- 修改：`internal/app/render_service.go`（注入 `port.AgyConvRootResolver`、`ResolveEffectiveAgyLocalDb`、IPC 门控、普通/预备渲染统一 `agydb` 独立暂存与 SWR 延迟发布、重载 `!valid`/错误/撤权清空与丢弃、移除后置 `applyContextWindowFallback`、`BypassStaleOnChange` 对 `"agydb"` 开启、Codex `Used==0` 触发 rollout、`RenderFallback` 调共享纯函数、写入完整显式 `SnapshotPrivacyPolicy` 与临时 `AgyConvRoot`；注：`mergeCollectorResult` 相干 Layer 1 合并已在 T05 原子完成）
- 修改：`internal/app/swr_coordinator.go`（`swrFreshTTLForDomain("agydb")=1s`、入口调用 `ScopedBudgetCollector.WithOperationBudget(ctx)`、消费 `DomainKeyCollector` 与 `ChangeSignatureResult` 强制失效、`DeferPublication` 与 `ScanChangeSig` 发布、`cloneCanonicalState` 深拷贝新字段）
- 修改：`internal/app/preview_service.go` & `internal/adapter/inbound/tui/{preview_dock.go,motion.go}`（合成样本经共享纯对账函数投影，零写盘）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go` & `internal/adapter/outbound/storage/cache/session_snapshot_async.go`（`sessionHashPayload` 纳入完整 `PrivacyPolicy`、L2 持锁下域分离签发 `AgyConvRootDigest` 并清空 `AgyConvRoot`、`cloneSessionSnapshot` 保留 `AgyConvRoot` 供异步写入者签发、双端实现只读 `port.SnapshotAgyConvRootVerifier`、解码严格校验存在性与 JSON 类型且残缺时仅清 `PrivacyPolicy` 保留历史正文、深拷贝并脱敏 `ContextDiagnostics`/`ContextSourceEvidence` 全部字符串）
- 修改：`internal/adapter/inbound/cli/root.go`（`buildRenderPipeline` 挂载 `agydb.NewCollector` 与 `renderSvc.SetAgyConvRootResolver`；`NewDefaultRunnerWithOptions` 构造 `roCollectors` 时显式跳过 `col.Name() == "agydb"` 直至 T07 落地门控）
- 测试：`internal/app/agydb_integration_test.go`（创建）、`internal/app/context_accuracy_test.go`、`internal/app/phase3_app_test.go`（加入真实 Codex `RenderFallback` 零盘测试）、`internal/app/{v2_render_activity_quota_test,preview_draft_and_inspect_test}.go`、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`、`internal/adapter/inbound/cli/inspect_t06_zero_discovery_test.go`（创建，独立验证 T06 提交下 `NewDefaultRunner` `Inspect` 对旧版/拒权/残缺快照零调用 `agydb`）

**接口**：
- 消费：T01 权威配置门控、T02 对账/物理窗函数、T04 `agydb.Collector` & `ChangeSignatureResult` & `ScopedBudgetCollector`、T05 四宿主/Rollout 与计费保护
- 产出：完整端到端渲染/对账/预览/SWR/显式策略与六边形根签发快照管线（且对 `Inspect` 保持默认拒探直至 T07）。

- [x] **步骤 1：写失败测试**

  1. `internal/app/agydb_integration_test.go` & `internal/adapter/inbound/cli/inspect_t06_zero_discovery_test.go`：
     - `TestRenderServiceAgyDBOrderIndependenceDisabledZeroIOAndTTFTOnlyHookMerge`：两种并行完成顺序逐字节一致；`behavior.agyLocalDb=false` 零 DB I/O；全取消 DB 读库后回退 Hook；TTFT-only DB 行与 Hook 吞吐合并保留 `MeasuredTTFTMs`；`agydb` 暂存冲突不阻断同请求 `transcript` 计费提交；
     - `TestRenderServiceOrdinaryMidRenderReloadRevokesAndUnreadableDeniesAllAgyDBPublication`：在**普通渲染**（非 `PrepareRender`）下通过 `SetTestAfterCollectHook` 模拟 `true → false` 重载与配置不可读（`!valid`），断言 `state.AgyDB == nil`、磁盘 `"agydb"` 缓存零写入、SWR 零条目、零后台刷新、快照显式持久化 `PrivacyPolicy.AgyLocalDbDenied == true`；验证 `PrepareRender` 零创建 `.hmac.key`；另测 Daemon IPC 非默认 `ConfigPath` 强制禁读；
     - `TestSWRCoordinatorAgyDBSessionIsolationJournalMandatoryInvalidationAndAbandonedPrepare`：同 CWD `conv-A`/`conv-B` 隔离；WAL 追加穿透；扫描与发布间再追加 WAL 不绑定错签名；熔断开启或剩余 `< 25ms` 时 `ChangeSigInvalidate`（非空 `-journal`）严格禁返陈旧缓存；`PrepareRender` 放弃零 SWR 发布；探测与采集共享单一 `OperationBudget`；
     - `TestT06InspectZeroAgyDBDiscoveryBeforeT07Gate`：在 T06 组合根（`NewDefaultRunner`）下对旧版/拒权/残缺快照执行 `Inspect`，断言零访问 Agy `conversations/*.db`；
  2. `internal/app/context_accuracy_test.go`（`TestContextAccuracyFourHosts`、`TestContextWindowOverrideRecalculatesHostPercentage`）、`phase3_app_test.go` & `preview_draft_and_inspect_test.go`：覆盖四宿主 `autoCompact`/`physical` 矩阵、Agy/Pi/Codex 显式覆写、Pi 压缩后 `{tokens: null, percent: null}` 端到端显示 `?` 零伪造 `0%`、Claude `minimal` 条件零 transcript（含**官方模型有效宿主费用 + `cost.enabled=true` (`cost.source="auto"`) 零调用回归**，以及缺上下文、宽屏缺 effort、**`cost.enabled=true` 且 `cost.source="catalog"` 或缺宿主费用**三个合格正例）、真实 Codex `RenderFallback` 零读盘、以及 `PreviewService`/Studio 双模式零写盘；
  3. `internal/adapter/outbound/storage/cache/session_snapshot_test.go`：`TestSessionSnapshotExplicitPrivacyPolicy5sTransitionNotDedupedAndIncompleteDecode`（同步与异步 `AsyncSessionSnapshotStore` 均覆盖：验证 `false` 布尔显式落盘、L2 签发与只读 `VerifyAgyConvRootDigest` 转发、密钥缺失 fail-closed、5s 内权限变化不去重、以及缺失/`null`/非布尔字段的 `version=1` 快照解码置 `PrivacyPolicy == nil` 同时保留快照正文展示）。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/app -run 'TestRenderServiceAgyDB|TestRenderServiceOrdinaryMidRender|TestSWRCoordinatorAgyDB|TestContextAccuracyFourHosts|TestContextWindowOverrideRecalculatesHostPercentage' && go test -race -v ./internal/adapter/outbound/storage/cache -run TestSessionSnapshotExplicitPrivacyPolicy5sTransitionNotDedupedAndIncompleteDecode && go test -race -v ./internal/adapter/inbound/cli -run TestT06InspectZeroAgyDBDiscoveryBeforeT07Gate`
  预期：断言失败。

- [x] **步骤 3：最小实现**

  按文件列表完成改造，并分类迁移既有测试受新默认 `autoCompact` 影响的断言（旧物理窗口用例显式设 `budgetMode="physical"`，配对新增默认 `autoCompact` 断言）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/app ./internal/adapter/outbound/storage/cache ./internal/adapter/inbound/cli && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T06): wire four-host reconciliation, deferred agydb publication, SWR invalidation, preview parity, and versioned snapshots"`

红转绿记录：先行红绿——红：`agydb_integration_test.go` 与 `session_snapshot_test.go` 因新符号 `SnapshotPrivacyPolicy`/`SetAgyConvRootResolver`/`VerifyAgyConvRootDigest` 编译失败；绿：`app`/`cache`/`cli`/`tui` 4 包 506+ 项测试 + `go vet ./...` + `TestASTArchitectureBoundaries` + `go.mod`/`go.sum` 零改动全绿。

---

### 任务 7：`agent-hud -p`（Inspect）六边形根验签与完整显式策略门控、无 env 双向重投影、单句柄完整前缀 SHA-256 rollout 替换、`--plain` 补齐与 5 语词典对齐

**交付与验证**：升级 `agent-hud -p` / `inspect` 全链路：(1) `InspectService` 经注入 `port.AgyConvRootResolver` 解析受信任 conversations 根目录、经严格只读 `port.SnapshotAgyConvRootVerifier`（透传 `AsyncSessionSnapshotStore`，零创建 `.hmac.key`）验证 `AgyConvRootDigest`，并在调用 `supplementState` 或任何 `ChangeSignature` 探测**之前**加载配置并执行严格完整显式策略门控（`snap.PrivacyPolicy != nil && snap.PrivacyPolicy.IsCompleteV1() && !*snap.PrivacyPolicy.AgyLocalDbDenied && !*snap.PrivacyPolicy.ExplicitConfigUsed && (!*snap.PrivacyPolicy.WorkspaceConfigMayApply || cwdVerified) && convRootVerified && ResolveEffectiveAgyLocalDb(...) == true`，对缺失/旧版 v0、未知版本、缺失布尔/含 `null`/非布尔类型的残缺 `version=1`、显式 `--config`、未验签脱敏工作区与异 CLI 根目录快照一律零接触 `conversations/`，同时对合法授权快照正常放行实时 `agydb` 采集并兼容展示历史快照正文），在允许实时探测时调用 `ScopedBudgetCollector.WithOperationBudget(ctx)` 共享预算；(2) 基于 `ContextSourceEvidence` 在无原宿主环境变量与目录变化下实现 `autoCompact ↔ physical` 双向无损重投影（物理模式下保留估算 `~` 标记）；(3) 实时只读补采通过 `port.RolloutContinuityVerifier.CollectWithContinuityCheck` 在**同一次打开文件描述符**上同时验证完整前缀 `[0, snap.RolloutOffset)` SHA-256 连续性并读取最新测量，仅在 `continuityVerified == true`、`RolloutOffset` 严格前进且兼容代际/压缩数与模型匹配时，才用最新实测替换快照旧非零估算（彻底拒收较短替换文件、游标淘汰后更长替换文件、`>4 KiB` 中段篡改及路径替换 TOCTOU）；(4) `InspectModel`（TUI）与 `FormatInspectPlain`（`--plain`）统一展示上下文预算对账、可选 `CompactTriggerTokens`、Pi 超大/非法 reserve 显示回退诊断、Orchestrator 双角色、压缩态、相干 Layer 1 `Tokens`、Layer 2 Agy 10 类 `TokenBreakdown`，并补齐 `--plain` 缺失的 `Tokens` 与 `MCP`；(5) `RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 及 `ContextSourceEvidence` 全部字符串；(6) 5 语词典（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）键集合完全一致。对应 Spec **ADDED Requirement 5** 及其 Scenario。

**文件**：
- 修改：`internal/app/inspect_service.go`（新增 `SetAgyConvRootResolver(port.AgyConvRootResolver)`、前置配置加载与完整显式策略门控、只读 `port.SnapshotAgyConvRootVerifier`、`ScopedBudgetCollector.WithOperationBudget(ctx)`、基于 `ContextSourceEvidence` 的双向无损重投影与历史快照兼容、`port.RolloutContinuityVerifier.CollectWithContinuityCheck` 单句柄完整前缀连续性校验后再替换旧估算）
- 修改：`internal/adapter/inbound/cli/root.go`（`NewDefaultRunnerWithOptions` 解除对 `InspectService` 的 `"agydb"` 过滤并同步注入 `inspectSvc.SetAgyConvRootResolver(...)`，与 T07 强制前置门控原子同交）
- 修改：`internal/app/inspect_redact.go`（`RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 与 `ContextSourceEvidence` 全部字符串字段）
- 修改：`internal/adapter/inbound/tui/inspect.go`（Card 1 Summary 与 `FormatInspectPlain` 展示对账/触发阈值/Pi 超大与非法 reserve 诊断/Orchestrator/压缩态、相干 Layer 1 `Tokens`、Layer 2 `TokenBreakdown`；`FormatInspectPlain` 补齐 `Tokens` 与 `MCP`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（新增 Inspect 诊断/触发阈值/Pi 超大与非法 reserve/分项/MCP 文案键，5 语严格对齐）
- 测试：`internal/app/inspect_context_diagnostics_test.go`（创建）、`internal/adapter/inbound/cli/inspect_t06_zero_discovery_test.go`（升级验证 T07 启用后正例授权快照放行实时 `agydb` 而 9 类反例仍零探测）、`internal/adapter/inbound/tui/inspect_test.go`（新增 TUI 与 `--plain` 全字段断言）、`internal/adapter/outbound/i18n/translator_test.go`（核验 5 语键一致）

**接口**：
- 消费：T01 `ResolveEffectiveAgyLocalDb`、T06 `SnapshotPrivacyPolicy`/`AgyConvRootResolver`/`SnapshotAgyConvRootVerifier`/`RolloutContinuityVerifier`/`ScopedBudgetCollector`/`EvaluateTelemetryReadOnly`/`ContextDiagnostics`/`ContextSourceEvidence`
- 产出：`agent-hud -p`（TUI / `--plain` / `--json`）完整上下文与分层遥测诊断视图、六边形根验签与完整显式策略隐私保证、单句柄完整前缀连续性校验、零写盘、全量脱敏与 5 语词典一致。

- [x] **步骤 1：写失败测试**

  1. `internal/app/inspect_context_diagnostics_test.go`：
     - `TestInspectAuthorizedAndDeniedPrivacyGatesSyncAndAsync`：(a) **正例端到端夹具**：经 `RenderService` 配合同步 `SessionSnapshotStore` 与异步 `AsyncSessionSnapshotStore`（`FlushContext`）保存合法授权 v1 快照后运行 `Inspect`，断言只读 `VerifyAgyConvRootDigest == true`、实时 `agydb` 采集执行（调用 `== 1`）并合并最新 DB 指标、且 `Inspect` 零写盘零创建 `.hmac.key`；(b) **9 类反例**：旧版无 `privacyPolicy`、`version=1` 含有效 `agyConvRootDigest` 但缺失布尔字段、`version=1` 布尔字段为 `null`、`version=1` 布尔字段为字符串 `"false"`、未知 `version=2`、显式 `--config`（`explicitConfigUsed=true`）、CWD 脱敏 HMAC 验签失败、`agyLocalDbDenied=true` 与 `agyConvRootDigest` 不匹配，在全局默认 `agyLocalDb=true` 下运行 `Inspect`，断言 `agydb` 采集与 `ChangeSignature` 探测调用均为 `0` 且零写盘，同时所有历史/残缺快照正文均正常展示；
     - `TestInspectBidirectionalReprojectionCatalogDriftFullPrefixContinuityAndRedaction`：在无原宿主环境变量且离线/目录变动下，(a) 对含 `ContextSourceEvidence` 的 Agy（10 类 + Orchestrator + 敏感 `OverrideRaw="sk-ant-secret123456"`）、Pi（自定义 `reserveTokens=30000`、超大 `reserveTokens=250000` 与非法配置 `PiInvalidCompactionSetting=true`）与 Codex（`Estimated=true, Used=42_000, RolloutOffset=102400` + 完整前缀 `RolloutPrefixFullSHA256`）快照分别以 `autoCompact` 与 `physical` 双向重投影，断言分母/百分比/诊断准确、物理模式保留 Codex `~` 估算、`OverrideRaw` 已脱敏；(b) 较短替换 rollout（`Offset=800`）、游标淘汰后更长异内容文件（`SourceGen=1, Offset=120000`）、**保留 `[0..4096)` 与 `[102144..102400)` 不变但篡改 `50 KiB` 中段字节的更长文件**、**采集期间路径替换注入**及异模型 rollout 均被单句柄完整前缀连续性校验拒收（保留快照 `42k` 估算），仅真追加文件（完整 `[0..102400)` SHA-256 匹配且追加至 `Offset=120000, input_tokens=55_000`）成功替换旧估算为 `Used==55_000, Estimated==false`；
  2. `internal/adapter/inbound/tui/inspect_test.go`（`TestInspectTUIAndPlainRenderContextBudgetTriggerBreakdownTokensAndMCP`）：断言 TUI `InspectModel` 与 `FormatInspectPlain` 均完整渲染有效/物理对账、触发阈值、Pi 超大与非法 reserve 回退诊断、Orchestrator 双角色、压缩态、相干 Layer 1 `Tokens`（含 `uncached` 与 `reasoning` 子集）、Layer 2 Agy 10 类 `TokenBreakdown` 与 `MCP`；
  3. 跑 `internal/adapter/outbound/i18n/translator_test.go` 校验 5 语词典键完全一致。

- [x] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/app -run 'TestInspectAuthorizedAndDeniedPrivacyGates|TestInspectBidirectionalReprojection' && go test -race -v ./internal/adapter/inbound/tui -run TestInspectTUIAndPlainRenderContextBudgetTriggerBreakdownTokensAndMCP`
  预期：断言失败。

- [x] **步骤 3：最小实现**

  按文件列表完成 `inspect_service.go`、`cli/root.go`（解除 `InspectService` 的 `"agydb"` 过滤并注入 `SetAgyConvRootResolver`）、`inspect_redact.go`、`tui/inspect.go` 及全部 5 个 locale JSON 文件的新增文案键。

- [x] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/app -run TestInspect && go test -race -v ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，5 语键对齐测试绿，AST 架构守卫绿。

- [x] **步骤 5：提交**

  `git commit -m "feat(T07): add versioned inspect privacy gates, bidirectional reprojection, freshness-guarded rollout override, plain parity, and 5-locale keys"`

红转绿记录：先行红绿——红：`inspect_context_diagnostics_test.go` 编译失败（缺 `SetAgyConvRootResolver`）、`tui/inspect_test.go` 与 `cli/inspect_t06_zero_discovery_test.go` 断言失败；绿：`app` `TestInspect` 23 项 + `cli`/`tui`/`i18n` 3 包 245 项 + `go vet ./...` + `TestASTArchitectureBoundaries` + `go.mod`/`go.sum` 零改动全部通过。

---

## 执行记录

- **工作区路径**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-29-01-four-host-context-accuracy-and-telemetry`
- **特性分支**：`plan/2026-12-29-01-four-host-context-accuracy-and-telemetry`
- **开工基线 `BASE_SHA`**：`6446f26760bb1c2f26daa09f44f949c09318f094`
- **环境**：Go `1.27.5` (`darwin/arm64`)，Node `v26.8.2`，`sqlite3 3.54.0`（环境就绪，开工前未运行测试）
- **收尾预先决定**：做完再问
- **独立只读审查与修复（`6446f26...9478740`）**：
  - 派发 2 名独立只读 `research` 子代理分别审查正确性/Spec 符合性与质量/架构规范（返回后核验工作区零改动），共核实 7 项高/中严重性问题与 6 项低严重性/健壮性项，其中 12 项已严格按 TDD（先补复现测试确认有效红→最小修复→目标 7 包 641 项 `-race` + `go vet` + AST 边界守卫 + `go.mod`/`go.sum` 零 diff 全绿）修复提交，零修改任何已提交的既有测试断言：
    1. `[High]` `SWRCoordinator` + `agydb.FastChangeSignature` 对 `> 16 MiB` 或 `!StableFileID` 一致库新增 `port.ChangeSigUncacheable`（失效旧缓存、永不写入 SWR、仍放行有界前台扫描）；
    2. `[Medium]` `SWRCoordinator` Step 3b（`DeferPublication`/`DeferBackground`）接入 `3x/30s` 熔断器与延迟失败回调（授权渲染/提交后记账、撤权/放弃零 SWR 槽位创建与零 LRU 驱逐），并在 `render_service.go` 无论 `hit` 真假均承接 `deferBg` 回调；
    3. `[Medium]` `agydb/proto_decoder.go`：`generationError` 改为零拷贝 `containsASCIIFold` 消除 32 MiB 未计账堆分配；`decodeDuration` 校验 `nanos` `int32` 边界；`decodeRetryInfoOut` 拒绝 `uint64→int64` 溢出；`DecodeCheckpointPayloadBytes` 对标量 `30.5` 与单条 `30.30.1`/`30.31.1` 执行 last-wins、跨重复 `30.30`/`30.31` 求和；
    4. `[Medium]` `agydb/sqlite_reader.go` 先读取并校验 `gen_metadata`/`steps` 的 DDL（使 `CREATE VIRTUAL TABLE` `rootpage==0` 与非法 `rootpage` 立即 fail-closed 报错而非静默跳过）；
    5. `[Medium]` `transcript/anchor.go` `verifyTelemetryMigration` 在并发胜者分支前校验 `restoreAlignedPrefixHasher`，当盘面 `TelemetryFieldsVersion>=1` 但 `AlignedPrefixHashState` 损坏时落入修复路径而非永久卡死；
    6. `[Medium]` `transcript/collector.go` `CollectWithContinuityCheck` 在游标淘汰时将 `cur.SourceGen` 与 `state.SourceGen` 归零（仅在命中连续缓存游标时继承 `cached.SourceGen`），避免误拒 `RolloutSourceGen > 1` 的合法真追加；
    7. `[Low]` `cli/root.go` `agyConvRootResolver` 统一使用与 `agydb.Collector` 相同的启动 `env`（修复 Daemon 6 键裁剪下 `req.Env` 缺 `HOME`/`ANTIGRAVITY_CLI_CONFIG_DIR` 导致 `snap.AgyConvRoot` 为空）；`inspect_service.go` 去除 `reproCatalogRawLimit > 0` 条件使 `CatalogRawLimit == 0` 快照同样免疫离线目录新增漂移；`host/pi` 与 `host/claude` 增加 `big.Rat.SetString` 指数防 DoS 守卫；`agydb/open_pinned.go` 测试钩子加 `sync.RWMutex`；`file_cache.go` 注释同步为 6 个受管桶；补齐真 `!valid`（目录替换 `config.jsonc`）测试并将 `cli/inspect_t06_zero_discovery_test.go` 改为传 `PWD`；
  - **待用户确认的 1 项中严重性测试锁定项（因涉及修改 T04 已提交测试断言 `agydb/collector_test.go:137`）**：Spec 英文（`skipping oversized payloads`）与中文（`超 16 MiB 载荷跳过该 CHECKPOINT 行`）对超 `16 MiB` `CHECKPOINT` 行的语义略有差异——当前实现与 T04 已提交断言 `collector_test.go:137` 跳过载荷解码但保留 `CompactionActive=true, CompactionSummaryEst=0`（会覆盖前一条有效 checkpoint 的 `est=2`）；按测试锁定纪律，等待用户在询问门确认是否改为整行跳过（并同步将 `collector_test.go:137` 更新为保留前一条 `est=2` + 新增仅超限行 `active=false` 断言）。
  - **任务外/环境说明**：Windows `FILE_ATTRIBUTE_REPARSE_POINT` 行为已在 T03 通过 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0` 交叉编译校验，但受限于 macOS 宿主未执行原生 Windows 运行时测试（交由 Windows CI 验证）。
