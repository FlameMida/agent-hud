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
- **两段式解耦求值 + 共享物理窗口解析 + 移除后置兜底**（见 Spec「关键决策 #5」）：先经 `hud.ResolvePhysicalContextWindow` 求得 `PhysicalLimit`（显式分离 `configuredPhysicalLimit`、`hostLimit` 与 Codex `hostLimitIsUsable`，且 Codex 自动压缩与限额钳制共享 `isCodexRawPhysicalSource` 分类），再经无 IO `hud.ReconcileContextBudget` 按四宿主统一优先级投影 `MetricRatio`（`Estimated` 正交于 `BudgetMode`）与 `ContextDiagnostics`（含完整 `ContextSourceEvidence` 与 rollout SHA-256 连续性锚点），移除后置 `applyContextWindowFallback`；`CostResolver`、`RenderFallback` 与 `PreviewService` 统一复用。
- **句柄链式钉住 + 冻结身份缓存 + 存储层前置限流 + 尝试隔离流式全扫 + 条件暂存延迟发布**（见 Spec「关键接口 #4」）：放弃易错的局部行增量跳过，采用冻结字段 `DBVersionIdentity` 校验命中（跳过 B-tree 遍历页 `BTreePagesRead == 0`，WAL 校验读计入 `OperationBudget`）+ 未命中或身份不可验证时在独立尝试 `ScanSink` 中有界流式全扫；`FileCache`/`StagingCacheStore`/`ReadOnlyCacheStore`/锁控句柄实现 `port.BoundedCacheStore.ReadBounded` 在分配前限流 `4 MiB`；`agydb` 使用独立 `ConditionalStagingCacheStore.StageConditional` 与 `SWRCoordinator` `ScopedBudgetCollector` + `DeferPublication` + `ChangeSignatureResult`，普通/预备渲染均在重载复验确认授权后方发布。
- **单一权威隐私策略 + 零计费回归 + Daemon 6 键白名单**（见 `ADR-0014` 第 3–4 条）：`config.ResolveEffectiveAgyLocalDb` 独立裁决并贯穿 `RenderService`/`InspectService`；`extractCanonicalModelUsage` 消费 `HasUncachedInput`/`UncachedInput` 防缓存双计费；Pi `PiUsageAccountingVersion=2` 绑定历史叶 `BaseLeafModelUsage` 保留首次升级分支推进计费并沿账本 v2 Outbox/活跃/归档水位持久化；`adapters/pi/client.ts` 与 `daemon/server.go` 同步放行 `PI_CODING_AGENT_DIR`。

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
| T03 零依赖纯 Go 逐级 `os.Root` 句柄链式钉住 Zero-Mutation 只读 SQLite3/WAL 流式解析器、冻结 `DBVersionIdentity` 与共享 `OperationBudget` | — | — | `port.{ChangeSignatureStatus,ChangeSignatureResult,ChangeSignatureCollector,DomainKeyCollector,BoundedCacheStore,ScopedBudgetCollector,RolloutContinuityVerifier}`, `paths.AgyCLIConfigDir(env map[string]string) string`, `agydb.OperationBudget`, `agydb.DBVersionIdentity`, `agydb.ScanSink`, `agydb.ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() ScanSink) (*ScanSummary, ScanSink, error)`, `agydb.ReadFileVersionTag(budget *OperationBudget, cliDir, convID string) (DBVersionIdentity, error)`, `agydb.FastChangeSignature(budget *OperationBudget, cliDir, convID string) port.ChangeSignatureResult` |
| T04 Agy Protobuf 流式解码器、独立二进制夹具、`agydb` 采集器、存储层前置限流 `ReadBounded`、条件暂存锁控快照缓存与 `managedCacheBuckets` | T02, T03 | `hud.{AgyDBTelemetry,ContextTokenBreakdown,SpeedInfo}`, `port.{ChangeSignatureStatus,ChangeSignatureResult,ChangeSignatureCollector,DomainKeyCollector,BoundedCacheStore,ScopedBudgetCollector}`, `agydb.{OperationBudget,DBVersionIdentity,ScanSink,ScanDatabase,ReadFileVersionTag,FastChangeSignature}` | `agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`（完整实现 6 接口）, `FileCache`/`StagingCacheStore`/`ReadOnlyCacheStore`/锁控句柄实现 `BoundedCacheStore.ReadBounded`, `managedCacheBuckets` 含 `"agydb"` 及锁控剪枝 |
| T05 四宿主 Normalizer（含 Codex `DisklessNormalizer`）、Codex Rollout 压缩/去重/连续性锚点/`CandidateTelemetryMigration` 与 Pi 顶层 `enabled`/去双算/`BaseLeafModelUsage`/Daemon 6 键白名单 | T02, T03 | `hud.{MetricRatio,TokenStats,HostContextHints,WorkspaceInfo}`, `port.RolloutContinuityVerifier`, `paths.AgyCLIConfigDir` | 四宿主输出原始 `HostUsedPct` + `HostContextHints` + 相干 Layer 1 `TokenStats`（`HasUncachedInput`）、Codex `DisklessNormalizer`/压缩 `~total_tokens`/推理水位/`VerifyRolloutContinuity`/`CandidateTelemetryMigration`、`adapters/pi` 修 `cacheWrite1h`+`usage_accounting_version:2`+`base_leaf_model_usage`/清切模型上下文/透传 `PI_CODING_AGENT_DIR` & `reasoning_tokens`、`daemon` 6 键白名单 |
| T06 应用层端到端编排：`EvaluateTelemetryReadOnly`、防聚合双算 & Pi v2 绑定历史叶迁移与账本恢复传播、SWR 隔离/共享预算/强制失效/延迟发布、普通渲染撤权、`RenderFallback`/`PreviewService` 与 `SnapshotPrivacyPolicy` 显式锁存 | T01, T02, T04, T05 | T01 权威配置门控、T02 对账/物理窗函数、T04 `agydb.Collector` & `ChangeSignatureResult` & `ScopedBudgetCollector`、T05 四宿主与 Rollout 输出 | `EvaluateTelemetryReadOnly` 顺序无关合并（含 TTFT-only + Hook 吞吐合并）、`CostResolver` 防双算与 Pi v2 绑定 `BaseLeafModelUsage` 迁移 + 账本 v2 `PiUsageAccountingVersion` 全链路恢复传播、`SWRCoordinator` `"agydb"` 共享预算+会话隔离+强制失效+延迟发布、`RenderService` 统一暂存/IPC/重载 `!valid` 撤权、`PreviewService`/`RenderFallback` 对账、`port.SnapshotPrivacyPolicy` 显式布尔锁存+严格反序列化+5s 去重哈希、`NewDefaultRunner` 挂载 `agydb` |
| T07 `agent-hud -p`（Inspect）完整显式策略门控、无 env 双向重投影、SHA-256 连续性校验 rollout 替换、`--plain` 补齐与 5 语词典对齐 | T01, T06 | T01 `ResolveEffectiveAgyLocalDb`, T06 `SnapshotPrivacyPolicy`/`RolloutContinuityVerifier`/`ScopedBudgetCollector`/`EvaluateTelemetryReadOnly`/`ContextDiagnostics`/`ContextSourceEvidence` | `InspectService` 前置完整显式策略门控（拦截旧版/残缺/含 null/异类型/异根快照）+ 双向无损重投影（物理模式保 `~`）+ 前缀/边界 SHA-256 连续性校验 rollout 替换旧估算、`InspectModel`/`FormatInspectPlain` 展示对账+触发阈值+Pi 超大 reserve 诊断+Layer1/2 Breakdown+MCP、`RedactExternalDTO` 全字段脱敏、5 语词典键同步 |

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

- [ ] **步骤 1：写失败测试**

  1. `internal/domain/config/context_budget_config_test.go`（`TestContextBudgetModeAndAgyLocalDbPolicyTruthTable`）：纯领域测试，覆盖默认值、全局 `false` 阻断工作区放宽并产 `config.SecurityWarning`、工作区根 `false` + 全局 `hostOverrides.agy.behavior.agyLocalDb = true` 均返 `false`、`errors.New("corrupt")` fail-closed、`ValidateAndCoerceSet`/`ValidateUnsetPath`/`DiffProfile` 保显式 `false`；
  2. `internal/adapter/outbound/storage/jsonc/context_budget_jsonc_test.go`（`TestJSONCAgyLocalDbAndBudgetModeNullAliasDuplicateAndSentinels`）：覆盖全局/工作区/`hostOverrides` 含 `{"behavior":{"agyLocalDb":null}}`、`{"context":{"budgetMode":null}}`、`{"context":{"budgetMode":""}}`、ASCII 大小写别名 `{"behavior":{"AgyLocalDb":false}}`、Unicode 简单折叠别名 `{"ho\u017ftOverrides":{"agy":{"behavior":{"agyLocalDb":true}}},"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}}}}`（含原字面 `hoſtOverrides`）、转义重复键 `{"behavior":{"agyLocalDb":false,"\u0061gyLocalDb":true}}` 及重复 host map 键 `{"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}},"AGY":{"behavior":{"agyLocalDb":true}}}}` 均报错拒绝；覆盖真实 `port.ErrWorkspaceConfigInvalid`、`port.ErrConfigRecoveredFromUndo` 与缺失 `--config` (`os.ErrNotExist`) 传入 `ResolveEffectiveAgyLocalDb` 均返 `false`；覆盖全新 JSONC 文件落盘显式 `false`；
  3. `internal/adapter/inbound/cli/config_context_telemetry_cli_test.go`（`TestCLIConfigContextBudgetModeAndAgyLocalDbRoundTrip`）：覆盖默认 `config get`、`set`/`unset`/`apply --patch-json`/`--patch-stdin` 往返与非法值非零退出；
  4. `internal/adapter/inbound/tui/studio_context_budget_test.go`（`TestStudioCleanupHostOverridePreservesExplicitAgyLocalDbFalse`）：在 `tui` 包内直测 `StudioModel.cleanupHostOverride("agy")` 保留显式 `hostOverrides.agy.behavior.agyLocalDb = false`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/domain/config -run TestContextBudgetModeAndAgyLocalDbPolicyTruthTable && go test -race -v ./internal/adapter/outbound/storage/jsonc -run TestJSONCAgyLocalDbAndBudgetModeNullAliasDuplicateAndSentinels`
  预期：编译/断言失败。

- [ ] **步骤 3：最小实现**

  按文件列表完成配置结构体、单调合并、`ResolveEffectiveAgyLocalDb`、`DiffProfile`、`jsonc` 原始 AST 防空/防别名/防重复键校验、`ConfigService.Get` 默认补填、`classifyConfigFieldKind` 与 `schemas/config.schema.json` 双层注册。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui -run 'TestContextBudgetMode|TestJSONCAgyLocalDb|TestCLIConfigContextBudgetMode|TestStudioCleanupHostOverridePreservesExplicitAgyLocalDbFalse' && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，AST 守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T01): add context.budgetMode, monotonic behavior.agyLocalDb policy, and case/null-safe JSONC AST validation"`

红转绿记录：

---

### 任务 2：领域冻结模型、`ResolvePhysicalContextWindow`、`IsClaudeNative400kEligibleModel`、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~`

**交付与验证**：冻结 Spec「关键接口 #2」定义的全部共享领域结构与 JSON 标签（确保内部字段全为 `json:"-"`、`ContextDiagnostics`/`ContextSourceEvidence` 完整可序列化并含 rollout 连续性 SHA-256 锚点与深拷贝助手），实现无 IO 的 `hud.ResolvePhysicalContextWindow`（显式分离 `configuredPhysicalLimit`、`hostLimit` 与 `hostLimitIsUsable`）、`hud.IsClaudeNative400kEligibleModel`、`hud.ParseAgyAutoCompactOverride`、`hud.CanonicalModelFamily`、`hud.ReconcileContextBudget`（覆盖四宿主 × 双模式统一优先级、物理模式保留分子 `Estimated` `~`、Claude 原生 1M 400K 资格与低百分比双命中歧义降级及已超 400k 恢复会话和诊断 `CompactTriggerTokens`、Pi 顶层 `enabled=false` 切 `physical_mode`+`"disabled"` 及超大 reserve `display_fallback`+`EffectiveLimit=0`、Codex 共享 `isCodexRawPhysicalSource` 处理 `builtin`/未知窗口及 `host_usable` 不双扣 90%），以及 `layout.FormatCompactCount` (`1M`/`2M`) 与 `formatMetricEx` (`~` 前缀，普通窄屏留分数、仅 L4/极窄剥离)；领域层 `metric_test.go` 仅测纯领域 `LayoutIR`，双发射器集成测试置于 `internal/adapter/outbound/emitter/uitree/` 严守六边形边界。对应 Spec **ADDED Requirement 4** 与 **MODIFIED Requirements 1 & 2**（领域与排版部分）。

**文件**：
- 修改：`internal/domain/hud/state.go`（扩展 `MetricRatio`、`WorkspaceInfo.ConversationID`、`TokenStats.{UncachedInput,HasUncachedInput,Reasoning}`、`CanonicalState.{ContextDiagnostics,HostContextHints,AgyDB,RolloutContext*,Rollout*SHA256,PiUsageAccountingVersion,BaseLeafModelUsage,HasBaseLeafModelUsage,BaseLeafModelUsageIncomplete}` 及深拷贝助手）
- 创建：`internal/domain/hud/context_budget.go`（冻结全部 Spec「关键接口 #2」结构；实现 `ResolvePhysicalContextWindow`、`IsClaudeNative400kEligibleModel`、`ParseAgyAutoCompactOverride`、`CanonicalModelFamily`、`ReconcileContextBudget`、`CloneContextDiagnostics`、`CloneHostContextHints`、`CloneAgyDBTelemetry`）
- 修改：`internal/domain/layout/metric.go`（`FormatCompactCount` 精确映射 `1_048_576 → "1M"` 与 `2_097_152 → "2M"`；`formatMetricEx` 对 `m.Estimated && !unknownState` 输出 `"~"` 前缀）
- 测试：`internal/domain/hud/context_budget_test.go`（创建）、`internal/domain/layout/metric_test.go`（纯领域 `FormatCompactCount` + `Builder.Build` `LayoutIR` 测试，零 adapter 导入）、`internal/adapter/outbound/emitter/uitree/context_estimate_parity_test.go`（创建，ANSI + Codex `UiTree` 双发射器宽/窄/L4/极窄 0 超宽测试）

**接口**：
- 消费：无
- 产出：
  - Spec「关键接口 #2」冻结的全部结构体与标签
  - `func hud.ResolvePhysicalContextWindow(overrideLimit, configuredPhysicalLimit, hostLimit int64, hostLimitSource string, hostLimitIsUsable bool, modelID string, catalogLimit, usedTokens int64) (int64, string)`
  - `func hud.IsClaudeNative400kEligibleModel(modelID string) bool`
  - `func hud.ParseAgyAutoCompactOverride(raw string, nominalWindow int64) (tokens int64, normalizedLabel string, ok bool)`
  - `func hud.CanonicalModelFamily(raw string) string`
  - `func hud.ReconcileContextBudget(in hud.ContextReconcileInput) (hud.MetricRatio, hud.ContextDiagnostics)`
  - `func hud.CloneContextDiagnostics(in *hud.ContextDiagnostics) *hud.ContextDiagnostics`

- [ ] **步骤 1：写失败测试**

  1. `internal/domain/hud/context_budget_test.go`：
     - `TestParseAgyAutoCompactOverrideExactBigIntAndRejectOutOfRange`：覆盖 `"75.5%"`/`"0.5m"`/`" 800K "`/`"700000"` 及全部非法/越界输入；
     - `TestReconcileContextBudgetUnifiedPrecedenceAllFourHosts`：覆盖四宿主 × 双模式全矩阵（含物理模式保留 `Estimated=true` 标 `~`、全部 4 宿主 `pricing.overrides.*.contextWindow`、Agy 切出 Orchestrator、Claude 官方原生 1M vs 3P 网关 vs 未知模型 `custom-1m-model` vs 已超 400k 恢复会话 `450k/45%` vs 定时 1M 例外 `320k/32%` vs 低百分比歧义 `8k/1%` 降级 `stdin_pct_only` 及 `CompactTriggerTokens`/`CompactTriggerEstimated`、Pi 顶层 `enabled=false` 切 `physical_mode`+`"disabled"` / 仅 `enabled=true` 继承 `16384` / 显式 `0` / 超大 `250k >= 200k` 输出 `MetricRatio.Limit=200k` 但 `Diagnostics.EffectiveLimit=0, EffectiveLimitSource="pi_oversized_reserve", ReconcileState="display_fallback", CompactTriggerTokens=0`、Codex 同时存在 `CodexConfigWindow=400k` 与 `host_usable=380k` 时物理模式选 `400k` 且 `258.4k` `host_usable` 不双扣 90%、仅 `builtin` 窗口无/有 `model_auto_compact_token_limit` 共享 `isCodexRawPhysicalSource`、以及未知模型 `PhysicalLimit=0` 无/有 compact limit），并验证内部字段全部 `json:"-"`；
  2. `internal/domain/layout/metric_test.go`（`TestFormatCompactCountBinaryMAndEstimatedIR`）：纯领域验证 `1_048_576 → "1M"`、`2_097_152 → "2M"`、`2_100_000 → "2.1M"` 与 `Builder.Build` 在宽/普通窄/L4/极窄生成的 `LayoutIR` 文本与宽度；
  3. `internal/adapter/outbound/emitter/uitree/context_estimate_parity_test.go`（`TestDualEmittersEstimatedContextZeroOverflow`）：经 ANSI 与 Codex `UiTree` 双发射器验证 120 列、80 列普通窄屏（保留 `~12% ~61.4k/512k`）、L4 `stripDetails`（`~12%`）与 64 列极窄屏（`~12%`）在 4 套内置预设下 0 超宽、0 折行、0 尾随空格且阈值色一致。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/domain/hud -run 'TestParseAgyAutoCompactOverride|TestReconcileContextBudget' && go test -race -v ./internal/domain/layout -run TestFormatCompactCountBinaryMAndEstimatedIR && go test -race -v ./internal/adapter/outbound/emitter/uitree -run TestDualEmittersEstimatedContextZeroOverflow`
  预期：编译/断言失败。

- [ ] **步骤 3：最小实现**

  完成 `state.go`、`context_budget.go`（零 IO 纯函数）与 `layout/metric.go`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/domain/hud ./internal/domain/layout ./internal/adapter/outbound/emitter/... && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，AST 守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T02): freeze domain context models, physical/effective reconciler, and 1M/2M ~ formatting"`

红转绿记录：

---

### 任务 3：零依赖纯 Go 逐级 `os.Root` 句柄链式钉住 Zero-Mutation 只读 SQLite3/WAL 流式解析器、冻结 `DBVersionIdentity` 与共享 `OperationBudget`

**交付与验证**：提取共享 `paths.AgyCLIConfigDir(env)`，定义 `port.{ChangeSignatureStatus,ChangeSignatureResult,ChangeSignatureCollector,DomainKeyCollector,BoundedCacheStore,ScopedBudgetCollector,RolloutContinuityVerifier}` 与单一共享 `agydb.OperationBudget`，冻结 `DBVersionIdentity` 全部字段与 `Equal` 谓词（`ReadFileVersionTag` 将 100B 主库头与 WAL 校验读全部计入 `OperationBudget`，身份不可验证即 `Verifiable==false` 判未命中/失效），实现逐级句柄链式钉住打开器（先 `paths.OpenPinnedRoot(agyCLIDir)` 再相对打开 `cliRoot.OpenRoot("conversations")` 并在读后复验双级目录身份；Windows 校验 `FILE_ATTRIBUTE_REPARSE_POINT == 0`），以及采用尝试局部隔离 `ScanSink`（拒绝的尝试零污染）的纯 Go 流式 SQLite3 B-tree + WAL 解析器（非空 `-journal` 返 `ChangeSigInvalidate` 且拒读、WAL `0x377f0682`/`0x377f0683` 大小端校验和、事务级缩容清除过期页、已提交 Page 1 重解析、精确 4 种主键 rowid 别名与缺失尾列字面量 `DEFAULT`）。对应 Spec **ADDED Requirement 2** 及其全部 Scenarios。

**文件**：
- 修改：`internal/port/outbound.go`（新增 `ChangeSignatureStatus`、`ChangeSignatureResult`、`ChangeSignatureCollector`（带 `ctx`）、`DomainKeyCollector`、`BoundedCacheStore`、`ScopedBudgetCollector` 与 `RolloutContinuityVerifier`）
- 修改：`internal/adapter/outbound/storage/paths/paths.go`（新增共享 `AgyCLIConfigDir(env map[string]string) string`）
- 创建：`internal/adapter/outbound/collector/agydb/budget.go`（`OperationBudget` 统一追踪 `Ctx`、`Deadline`、`MaxReadBytes`、`MaxAllocBytes`、`MaxPages`、`MaxRows`、`MaxProtoFields` 与 `Check()` / `ChargeRead()` / `ChargeAlloc()`、context 存取与 checked 整数加法助手）
- 创建：`internal/adapter/outbound/collector/agydb/open_pinned.go`、`open_reparse_unix.go`（`//go:build !windows`）、`open_reparse_windows.go`（`//go:build windows`，校验 `FILE_ATTRIBUTE_REPARSE_POINT == 0`）（逐级 `cliRoot := paths.OpenPinnedRoot(cliDir)` → `convRoot := cliRoot.OpenRoot("conversations")`、读后复验双级目录身份、单段 `convID` 校验、叶 `Lstat`+`OpenFile(O_RDONLY)`+`SameFile` 与非空 `-journal` 检测，带测试替换注入钩子）
- 创建：`internal/adapter/outbound/collector/agydb/version_tag.go`（冻结 Spec「关键接口 #4.3」的 `DBVersionIdentity` 结构体与 `Equal` 谓词、`FastChangeSignature(budget, cliDir, convID) port.ChangeSignatureResult`、`ReadFileVersionTag(budget, cliDir, convID) (DBVersionIdentity, error)`——所有主库头与 WAL 帧校验读字节计入 `budget`）
- 创建：`internal/adapter/outbound/collector/agydb/wal.go`（WAL 32B 头校验、`0x377f0682`/`0x377f0683` 双端序校验和、计算 `CommittedWALHash`、事务级提交、`dbSize` 缩容清除 `pgno > logicalDBPages`、逻辑提交水位返回与 `budget` 检查）
- 创建：`internal/adapter/outbound/collector/agydb/ddl.go`（词法 `CREATE TABLE` 解析器：引号/反引号/方括号、嵌套括号、注释、换行、拒绝 `WITHOUT ROWID`/虚拟表/生成列/非常量默认值、精确 4 种主键 rowid 别名与缺失尾列常量 `DEFAULT`）
- 创建：`internal/adapter/outbound/collector/agydb/sqlite_reader.go`（100B DB 头、`pageSize==1→65536`、`U>=480`、`cellContentOffset==0→65536`、9B varint、3 条本地/overflow 分支与防环、记录 `BTreePagesRead`、尝试局部 `ScanSink` 与 4 次重试）
- 测试：`internal/adapter/outbound/collector/agydb/sqlite_reader_test.go`（创建，含受控活跃 `sqlite3` 连接差分测试、等长主库文件替换与 recycled WAL 的 `DBVersionIdentity` 失效测试、稀疏 `INT PRIMARY KEY`、缩容防复活、缺失默认值、4 种主键、尝试失败零泄漏、目录替换注入钩子、预算/取消测试与 `FuzzSQLiteWALReader`）

**接口**：
- 消费：无
- 产出：
  - `port.{ChangeSignatureStatus, ChangeSignatureResult, ChangeSignatureCollector, DomainKeyCollector, BoundedCacheStore, ScopedBudgetCollector, RolloutContinuityVerifier}`
  - `func paths.AgyCLIConfigDir(env map[string]string) string`
  - `type agydb.OperationBudget struct { ... }`
  - `type agydb.DBVersionIdentity struct { ... }` + `func (a DBVersionIdentity) Equal(b DBVersionIdentity) bool`
  - `type agydb.ScanSink interface { OnGen(GenMetadataRow) error; OnStep(StepRow) error }`
  - `type agydb.GenMetadataRow struct { Idx int64; Data []byte; Oversized bool }`
  - `type agydb.StepRow struct { Idx, StepType, Status int64; Payload []byte; Oversized bool }`
  - `type agydb.ScanSummary struct { Identity DBVersionIdentity; PhysicalGenCount, MaxGenIdx int64; BTreePagesRead int }`
  - `func agydb.FastChangeSignature(budget *OperationBudget, cliDir, convID string) port.ChangeSignatureResult`
  - `func agydb.ReadFileVersionTag(budget *OperationBudget, cliDir, convID string) (agydb.DBVersionIdentity, error)`
  - `func agydb.ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() agydb.ScanSink) (*agydb.ScanSummary, agydb.ScanSink, error)`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/outbound/collector/agydb/sqlite_reader_test.go` 编写：
  1. `TestSQLiteWALDiffLiveConnectionResetShrinkRecycleDefaultsPrimaryKeysAndRetryIsolation`：保持受控活跃 `sqlite3` 连接（`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0`），独立测试：(a) Page 1 100B 位移、reserved 字节、9B varint、3 条本地/overflow 分支、`>64 KiB` BLOB、`pageSize=65536`、`cellContentOffset=0`；(b) 独立测试有效未提交尾帧、旧 salt 残留尾帧、校验和损坏帧、`0x377f0682`/`0x377f0683` 双端序与物理大小/尾字节不变的 recycled WAL 复写（断言 `DBVersionIdentity.Equal == false`）；(c) **等长主库文件替换**（相同字节数，分别测换 inode 替换与原地改写+保持 mtime）断言 `DBVersionIdentity.Equal == false`，以及不可验证身份（`Verifiable == false`）永不命中缓存；(d) 缩容后再增长及 WAL-only Page 1 建表；(e) `ALTER TABLE steps ADD COLUMN status INTEGER DEFAULT 3`；(f) 4 种主键（含 `INT PRIMARY KEY` 稀疏插入 `1,2,5` 后插 `3`）；(g) 模拟第 1 次尝试扫到后续消失的 `gen_metadata`+`CHECKPOINT` 后撕裂重来、验证被拒尝试 1 零泄漏进最终 sink；严格校验生产扫描前后目录零变化与 `/tmp` 零副本；
  2. `TestSQLiteReaderFailClosedParentSwapJournalBudgetAndCancel`：测试校验 `<agyCLIDir>` 后经钩子替换 `conversations` 为外部符号链接（目录替换竞态）、叶符号链接、`WITHOUT ROWID`/生成列/非常量默认值、非空 `-journal`（断言 `FastChangeSignature` 返回 `ChangeSigInvalidate`）、恶意页环路、`OperationBudget` 读字节/分配字节/页数/取消限制；
  3. `FuzzSQLiteWALReader`：确保任意畸形/截断/环路输入零 panic 且严格受 `OperationBudget` 约束。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb -run TestSQLite`
  预期：编译/断言失败。

- [ ] **步骤 3：最小实现**

  按文件列表完成 `port` 签名接口、`paths.AgyCLIConfigDir`、`budget.go`、`open_pinned.go`（含 `_unix.go`/`_windows.go`）、`version_tag.go`、`wal.go`、`ddl.go` 与 `sqlite_reader.go`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/storage/paths && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，真 `sqlite3` 差分测试非 SKIP 绿，AST 守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T03): add chained pinned-root pure-Go SQLite3/WAL streaming reader with OperationBudget and attempt isolation"`

红转绿记录：

---

### 任务 4：Agy Protobuf 流式解码器、独立二进制夹具、`agydb` 采集器、存储层前置限流 `ReadBounded`、条件暂存锁控快照缓存与 `managedCacheBuckets`

**交付与验证**：基于 `encoding/binary.Uvarint` 实现完整规范的零依赖 Protobuf 解码器（遵循 `OperationBudget` 字段/分配上限、字段号 `1..(1<<29-1)`、fixed32/64、checked `uint64→int64`、重复标量 last-wins、重复内嵌消息合并、有符号 `Duration` 校验、`<= 32` 深度、拒绝 wire type `3/4`），使用预置在 `testdata/` 的独立非自循环脱敏二进制夹具验证；在存储层实现 `port.BoundedCacheStore.ReadBounded`（覆盖 `FileCache`、`lockedEntryCacheStore`、`StagingCacheStore`、`ReadOnlyCacheStore`，分配前 `Stat` + `io.LimitReader(f, maxBytes+1)` 硬封顶 `4 MiB`）；实现严格符合 6 个 `port` 接口（`Collector`/`StatusCollector`/`CacheScopedCollector`/`ChangeSignatureCollector`/`DomainKeyCollector`/`ScopedBudgetCollector`）的 `agydb.Collector`，采用 **冻结 `DBVersionIdentity` 命中零 B-tree 遍历页（WAL 校验读计入共享 `OperationBudget`）+ 未命中或不可验证时执行确定性有界流式全扫**，明确落实行级拒收 vs 库级失败策略，通过 `ConditionalStagingCacheStore.StageConditional` + `commitStore.WithEntryLock("agydb", ...)` 实现单调安全发布，独立分离 `HasMeasuredThroughput` 与 `HasMeasuredTTFT`（支持 `out==0` TTFT-only 行与 Hook 吞吐合并），并同步在 `file_cache.go` 与 `paths/sweeper.go` 注册 `"agydb"` 且扩展 `PruneOlderThan` 锁内复验。对应 Spec **ADDED Requirement 3** 及其全部 Scenarios。

**文件**：
- 修改：`internal/adapter/outbound/storage/cache/file_cache.go`（`managedCacheBuckets` 加入 `"agydb"`，`PruneOlderThan` 锁内身份+过期复验扩展至 `bucket == "transcript" || bucket == "agydb"`；`FileCache` 与 `lockedEntryCacheStore` 实现 `port.BoundedCacheStore.ReadBounded`）
- 修改：`internal/adapter/outbound/storage/cache/staging_cache.go`（`StagingCacheStore` 与 `ReadOnlyCacheStore` 实现 `port.BoundedCacheStore.ReadBounded`）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（`managedCacheBuckets` 同步加入 `"agydb"`）
- 创建：`internal/adapter/outbound/collector/agydb/proto_decoder.go`（受 `OperationBudget` 约束的完整 wire 解码器：`DecodeGenMetadataBlob`、`DecodeTokenBreakdown`、`DecodeCheckpointPayloadBytes`）
- 创建：`internal/adapter/outbound/collector/agydb/testdata/`（`README.md` 标明对齐 `ifelseboyxx/agy-hud@399a32189b` 与 Agy `v1.5.15–v1.5.30+`，独立构造并脱敏的原始二进制 `.bin` 夹具及黄金期望向量，覆盖 normal、Orchestrator、MCP child split、isBurst、isTailFlush、RetryInfo、canceled、TTFT-only `out=0`、checkpoint `30.5`(6000B)+`30.30.1`(2000B)+`30.31.1`(1000B)）
- 创建：`internal/adapter/outbound/collector/agydb/collector.go`（`Collector` 完整实现 6 接口及编译期断言；`WithOperationBudget(ctx)` 绑定/共享单次请求 `OperationBudget`；保留真实 `commitStore` 支持 `WithCacheStore` 注入 `ReadOnlyCacheStore`/`ConditionalStagingCacheStore`；仅经 `port.BoundedCacheStore.ReadBounded("agydb", key, 4 MiB)` 读缓存并计入 `budget`；`DBVersionIdentity` 命中零 B-tree 遍历页 + 未命中/不可验证时有界流式全扫；行级拒收 vs 库级失败语义；`StageConditional` + `WithEntryLock("agydb", ...)` 单调发布；零摘要/错误明文落盘）
- 测试：`internal/adapter/outbound/collector/agydb/collector_test.go`（创建，含 `FuzzProtoDecoder`、100 MiB 畸形缓存实测分配测试与探测+扫描组合预算测试）、`internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`（新增 `"agydb"` 剪枝锁交错及 `ReadBounded` 100 MiB 零大分配回归）

**接口**：
- 消费：
  - T02: `hud.{AgyDBTelemetry, ContextTokenBreakdown, OrchestratorContextInfo, SpeedInfo}`
  - T03: `port.{ChangeSignatureStatus, ChangeSignatureResult, ChangeSignatureCollector, DomainKeyCollector, BoundedCacheStore, ScopedBudgetCollector}`, `paths.AgyCLIConfigDir`, `agydb.{OperationBudget, DBVersionIdentity, ScanSink, ScanDatabase, ReadFileVersionTag, FastChangeSignature}`
- 产出：
  - `func agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`（完整实现 `port.Collector`、`port.StatusCollector`、`port.CacheScopedCollector`、`port.ChangeSignatureCollector`、`port.DomainKeyCollector`、`port.ScopedBudgetCollector`）
  - `FileCache`/`lockedEntryCacheStore`/`StagingCacheStore`/`ReadOnlyCacheStore` 实现 `port.BoundedCacheStore`
  - `file_cache.go` 与 `paths/sweeper.go` 的 `"agydb"` 受管白名单与锁控剪枝

- [ ] **步骤 1：写失败测试**

  1. `internal/adapter/outbound/collector/agydb/collector_test.go`：
     - `TestAgyDBCollectorIndependentFixturesOrchestratorBreakdownAndRowVsDBFailure`：加载 `testdata/` 独立二进制夹具写入真实 `sqlite3` DB，断言 `PlannerLimit==512_000, ExecutorLimit==480_000, CtxUsed==200_000, ProviderInputTokens==225_000, CumulativeReasoning==500, TokenBreakdown.Tools==18_000, TokenBreakdown.MCP==12_000, HasMeasuredThroughput==true, HasMeasuredTTFT==true, MeasuredTTFTMs==800, Speed.CurrentTokSec==300`；分别验证：(i) 追加单条损坏/超 `16 MiB` 或空 `ChatModel` 的更大 `idx` 尾行回退至更早可用行（`Available==true`）；(ii) 非空 `gen_metadata` 表全部行均损坏升级为库级失败（`Available==false, DBReadFailed==true`）；(iii) 损坏 `<= 16 MiB` `CHECKPOINT` 载荷回退字节长度估算且不中止全库，超 `16 MiB` `CHECKPOINT` 载荷跳过；(iv) 结构损坏或耗尽 `OperationBudget` 触发库级降级；
     - `TestAgyDBCollectorCheckpointSumClearCacheIdentityBoundedAllocAndStagedCommit`：验证 `6000+2000+1000=9000B → SummaryEstimate==3000`；验证仅 `steps` 追加完成 `PLANNER` 步即清除 `CompactionActive==false` 且忽略取消态 `CHECKPOINT`；验证未改 DB 二次采集命中冻结 `DBVersionIdentity`（`BTreePagesRead==0`）且等长主库替换与 recycled WAL 均判未命中并重扫；验证缓存 JSON 零摘要/错误明文；**实测 100 MiB 畸形 `"agydb"` 缓存文件下 `ReadBounded` 拒读且总分配远低于 `4 MiB`（覆 `FileCache`/`ReadOnlyCacheStore`/`StagingCacheStore`/锁控句柄）**，以及**签名探测 + 扫描组合共享 `OperationBudget` 准确扣减并在组合超限时中止**；验证经 `StagingCacheStore` 采集时未 `Commit()` 磁盘零写入、`Commit()` 后走 `WithEntryLock("agydb", ...)` 单调写入且旧扫描不覆写新扫描；验证稀疏 `INT PRIMARY KEY` 插入 `idx=3` 与原位改写 row 1 与全新全扫结果逐字段一致；
     - `TestAgyDBCollectorBurstTailFlushRetryQuarantineCanceledAndTTFTOnly`：验证 `isBurst`、`isTailFlush`、`RetryInfo` 双非零重试、`canceled` 尾行排除出 `CurrentTokSec`/TTFT/`SessionAvgTokSec`/`CumulativeReasoning`，以及 `out=0, ttft=0.9s` 产出 `HasMeasuredThroughput==false, HasMeasuredTTFT==true, MeasuredTTFTMs==900`；验证 `ReadOnlyCacheStore` 零写盘；
     - `FuzzProtoDecoder`：确保非法字段号/截断 fixed32/64/重复消息合并/负 `Duration`/超 `OperationBudget` 零 panic。
  2. `internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`：`TestFileCachePruneAgyDBHoldsEntryLock` 与 `TestBoundedCacheStoreRejects100MiBEntryBeforeAllocation`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCollector && go test -race -v ./internal/adapter/outbound/storage/cache -run TestFileCachePruneAgyDB`
  预期：编译/断言失败。

- [ ] **步骤 3：最小实现**

  完成 `file_cache.go`/`sweeper.go` 更新、`testdata/` 独立夹具、`proto_decoder.go` 与 `collector.go`（含全部 5 接口编译期断言）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T04): add Agy protobuf decoder, independent fixtures, staged-lock agydb collector, and managed bucket"`

红转绿记录：

---

### 任务 5：四宿主 Normalizer（含 Codex `DisklessNormalizer`）、Codex Rollout 压缩/去重/连续性锚点/`CandidateTelemetryMigration` 与 Pi 顶层 `enabled`/去双算/`BaseLeafModelUsage`/Daemon 6 键白名单

**交付与验证**：升级四宿主原生采集入口与协议边界：(1) 全宿主保留原始 `HostUsedPct`/`HasHostUsedPct`/`HasHostUsed`，禁 `!hasUsed` 反推 `used`，按相干 Layer 1 核算填 `UncachedInput`/`HasUncachedInput`/`Input`/`Total`（向上归一化低报 `total_tokens` 并保留 `CacheRead==0 && CacheWrite>0`）；(2) Claude 独立于 stdin effort 读取 `SettingsCache`（`NormalizeDiskless` 跳过）、解析支持 `K`/`M` 后缀的 `CLAUDE_CODE_AUTO_COMPACT_WINDOW`（正值 `<100k` 钳至 `100k`）与 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE ∈ [1,100]`、标 `ClaudeIsOfficialAPI`（独立于原生模型资格）、将全 0 `current_usage` 视同 `null`、显式宿主 `0%` 阻断旧 transcript 回填；(3) Pi 两端放行 `PI_CODING_AGENT_DIR`（`adapters/pi/client.ts` 与 `daemon/server.go`），严格按 Pi 1.12.0 仅顶层 `compaction.enabled`、精确 `provider/id` `reserveTokens` 字段级继承与工作区信任边界读全局 `compaction` 配置（区分缺省 reserve 与显式 `0`），在 `adapters/pi/state.ts` 修复 `cacheWrite1h` 双算、缺 `totalTokens` 补缓存和、切模型 `getContextUsage()` 失败清空旧上下文、透传 `usage.reasoning_tokens`、`usage_accounting_version: 2` 以及截至 `baseLeafEntryId` 的修正累计向量 `base_leaf_model_usage`（含 `base_leaf_model_usage_incomplete`）；(4) Codex 实现 `port.DisklessNormalizer`（`NormalizeDiskless` 跳过 `config.toml` 读盘与锁），读取 `config.toml` 顶层与活动 `[profiles.<profile>]`、`codex_speed.go` 仅由累计/去重记录推进 `AppliedReasoning`/`AuthoritativeReasoning`（`last_token_usage` 仅诊断不重复累加）、`turn_context` 切模型清旧上下文、写独立 `RolloutContext*` 与持久化前缀/边界 SHA-256 连续性锚点（`RolloutFirstLineSHA256`/`RolloutPrefix4KSHA256`/`RolloutBoundaryTailSHA256`）并实现 `port.RolloutContinuityVerifier`，新增完整 `CandidateTelemetryMigration` + `verifyTelemetryMigration` 状态机覆盖等偏移与前进偏移升级旧 v3 游标（按 3 条规则锚定非零 `SourceGen` 且不推进既有正 `SourceGen`、识别并发胜者、连续性破坏回落 `CandidateFullRebuild` 保留未锚定重校准优先）；(5) Agy Normalizer 保留 `ConversationID`、原始 `HostUsedPct` 与 `AGY_CLI_AUTO_COMPACT_OVERRIDE`，三处共用 `paths.AgyCLIConfigDir(env)`。对应 Spec **MODIFIED Requirement 1**。

**文件**：
- 修改：`internal/adapter/outbound/host/claude/effort_settings.go` & `internal/adapter/outbound/host/claude/normalizer.go`
- 修改：`internal/adapter/outbound/collector/transcript/{cursor.go,anchor.go,collector.go,agy.go,codex_speed.go}`（`cursor.go` 显式 `0%` 守卫、独立 `RolloutContext*` 与 `Rollout*SHA256`、保留仅缓存写与相干 `Total`、`TelemetryFieldsVersion`；`anchor.go`/`collector.go` 新增 `CandidateTelemetryMigration`、`verifyTelemetryMigration` 与 `VerifyRolloutContinuity` 实现 `port.RolloutContinuityVerifier`；`agy.go` 改调 `paths.AgyCLIConfigDir`；`codex_speed.go` 推理去重水位、切模型清上下文与压缩 `Estimated=true`）
- 修改：`internal/adapter/outbound/storage/settings/json_settings.go`（Agy 路径改调 `paths.AgyCLIConfigDir`）
- 修改：`adapters/pi/client.ts`（`DISPLAY_ENV_ALLOWLIST` 加 `"PI_CODING_AGENT_DIR"`）& `adapters/pi/state.ts`（修 `cacheWrite1h`、补缺 `totalTokens` 缓存和、切模型清空旧上下文、透传 `usage.reasoning_tokens`、`usage_accounting_version: 2` 与截至 `baseLeafEntryId` 的 `base_leaf_model_usage`/`base_leaf_model_usage_incomplete`）
- 修改：`internal/adapter/inbound/daemon/server.go`（`allowedDaemonEnvKeys` 加 `"PI_CODING_AGENT_DIR"`）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（`SettingsCompactionCache` 仅读顶层 `compaction.enabled`、精确 `provider/id` `reserveTokens` 继承、受信任全局默认、`NormalizeDiskless` 跳过、低报 `total_tokens` 归一化、`reasoning_tokens`、`usage_accounting_version` 与 `BaseLeafModelUsage`/`HasBaseLeafModelUsage`/`BaseLeafModelUsageIncomplete`）
- 修改：`internal/adapter/outbound/host/codex/normalizer.go`（实现 `port.DisklessNormalizer` 及编译期断言、`ConfigCache` 读 `config.toml` 顶层与活动 profile、`CodexWindowIsUsable`、禁反推 `used`、相干 `UncachedInput`）
- 修改：`internal/adapter/outbound/host/agy/normalizer.go`（保留 `ConversationID`、原始 `HostUsedPct`、`AGY_CLI_AUTO_COMPACT_OVERRIDE`、相干 `UncachedInput`）
- 测试：更新/新增 `internal/adapter/outbound/host/{agy,claude,pi,codex}/normalizer_test.go`、`internal/adapter/outbound/collector/transcript/{context_accuracy_test,phase2_transcript_test}.go`、`internal/adapter/outbound/storage/settings/` 测试、`internal/adapter/inbound/daemon/server_test.go`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`

**接口**：
- 消费：T02 `hud.{MetricRatio, TokenStats, HostContextHints, WorkspaceInfo}`、T03 `port.RolloutContinuityVerifier`, `paths.AgyCLIConfigDir`
- 产出：四宿主 `Normalizer`（全部实现 `DisklessNormalizer`）完整输出原始 `HostUsedPct` + `HostContextHints` + 相干 Layer 1 `TokenStats`（`HasUncachedInput`）；`transcript.Collector` 实现 `port.RolloutContinuityVerifier`、输出带 SHA-256 连续性锚点的 `RolloutContext*`、去重 `Reasoning` 与覆盖等偏移+前进偏移的 `CandidateTelemetryMigration`；Daemon 6 键白名单与修复后的 Pi TS 扩展（含 `base_leaf_model_usage`）。

- [ ] **步骤 1：写失败测试**

  1. Claude (`host/claude/` + `transcript/context_accuracy_test.go`)：stdin 含 `effort="high"` 时仍读 `settings.json` `autoCompactWindow`；`CLAUDE_CODE_AUTO_COMPACT_WINDOW="80k"` 钳至 `100k`、`"0.6M"` 得 `600k`；`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` 边界 `0/1/100/101`；全 0 `current_usage` 判 `UsedUnknown=true`；`current_usage==null && used_percentage==50` 不反推 `used`；`current_usage==null && used_percentage==0` 阻断旧 150k transcript 回填；
  2. Pi (`host/pi/` + `daemon/` + `adapters/pi/__tests__/phase2_telemetry_branch.test.ts`)：仅顶层 `compaction.enabled` 生效（忽略 `modelOverrides[provider/id].enabled`）、精确 `provider/id` `reserveTokens` 继承（仅 `enabled=true` 不算显式 reserve、显式 `0`、oversized `250k`）、忽略未信任 `<cwd>/.pi/settings.json`、`cacheWrite=1000 & cacheWrite1h=600` 得 `cacheWrite5m=400, cacheWrite1h=600, CacheWrite=1000, Total=2900`、分支推进时导出精确 `base_leaf_model_usage`（覆盖 `>200k` 阈值重分类与截断标记 `base_leaf_model_usage_incomplete`）、混合含/缺 `totalTokens` 分支与低报 `total_tokens=100k` 归一化至 `170k`（更新 `pi/normalizer_test.go:171`）、切模型 `getContextUsage()` 返 `undefined` 清空旧上下文、Daemon 6 键白名单透传 `PI_CODING_AGENT_DIR` 且拦截 API Key；
  3. Codex (`host/codex/` + `transcript/{context_accuracy_test,phase2_transcript_test}.go`)：编译期断言 `port.DisklessNormalizer` 与阻塞 `config.toml` 读者验证 `NormalizeDiskless` 零 IO；`config.toml` `[profiles.work]` 解析；`testdata/codex_rollout_hybrid.jsonl` 全量/增量/逆序 + 重复 `token_count` + 仅 `last_token_usage` 断言累计 `Reasoning == 200`；**旧 v3 游标 `CandidateTelemetryMigration` 全分支测试**：`SourceGen=3`（等偏移 & 前进偏移 → 保持 `SourceGen=3`）、`SourceGen=0`（等偏移 & 前进偏移，覆盖 `CostEnabled=true, PersistedSourceGen=5 → SourceGen=5`、`CostEnabled=false → SourceGen=1, SourceGenUnanchored=true`、`UnanchoredSawRebuild=true → SourceGen=6`）、并发胜者收敛（等偏移不覆写、前进偏移退回常规增量），全部断言非零 `SourceGen` 与零误重算（同时保留真文件替换走 `CandidateFullRebuild` 与 `mcp_named_e2e_test.go:617-639` 回归）；`VerifyRolloutContinuity` 真追加通过、短/长替换文件拒绝；`turn_context` 切模型清旧上下文；压缩 `last_token_usage.total_tokens=42_000` 写 `RolloutContext*` 与 SHA-256 锚点；仅缓存写（`CacheRead==0, CacheWrite>0`）保留；
  4. Agy (`host/agy/` + `storage/settings/`)：`session_id != conversation_id` 两者均保留；保留 `HostUsedPct` 与 `AgyOverrideRaw`；`GEMINI_CLI_HOME` 三处一致。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/host/... ./internal/adapter/outbound/collector/transcript ./internal/adapter/inbound/daemon && node --test adapters/pi/__tests__/phase2_telemetry_branch.test.ts`
  预期：新增断言失败。

- [ ] **步骤 3：最小实现**

  按文件列表完成四宿主 Normalizer、Codex `DisklessNormalizer` & Rollout/游标迁移、Pi TS 扩展、Daemon 6 键白名单与共享 `paths.AgyCLIConfigDir`（同步更新 `codex/normalizer_test.go:166`、`claude/normalizer_test.go:122`、`pi/normalizer_test.go:171`、`agy/v2_normalizer_test.go`）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/host/... ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/daemon && node --test adapters/pi/__tests__/*.test.ts && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T05): upgrade four-host normalizers, Codex DisklessNormalizer/v3 migration, Pi cacheWrite1h/trust, and Daemon 6-key allowlist"`

红转绿记录：

---

### 任务 6：应用层端到端编排：`EvaluateTelemetryReadOnly`、防聚合双算 & Pi v2 绑定历史叶迁移与账本恢复传播、SWR 隔离/共享预算/强制失效/延迟发布、普通渲染撤权、`RenderFallback`/`PreviewService` 与 `SnapshotPrivacyPolicy` 显式锁存

**交付与验证**：打通完整渲染、计费兼容、预览、SWR 与持久化闭环：(1) `CostResolver` 物理窗口解析委托给共享 `hud.ResolvePhysicalContextWindow`，`extractCanonicalModelUsage` 消费 `HasUncachedInput`/`UncachedInput` 杜绝聚合计费双算缓存 Token；Pi v2 迁移绑定 `disk.LastLeafEntryID` 历史修正向量（同叶用 `curUsage`，首次升级分支推进用 `HasBaseLeafModelUsage` + `BaseLeafModelUsage` 并正常计收推进差额，要求 `!ModelUsageIncomplete && !BaseLeafModelUsageIncomplete && !hasUnknown`，保留既有 Rule 3/Rule 4 分叉裁决），且将 `PiUsageAccountingVersion` 沿 `CostState`/`LedgerOutboxEntry`/`LedgerOutboxCommit`/`LedgerSessionWatermark`/`sessionRecordV2`/`archivedWatermarkV2` 与 `buildOutboxCommitID` 全链路传播，纯版本切换触发检查点写盘以防 `CostState` 淘汰恢复重触发校准；(2) `EvaluateTelemetryReadOnly` 解除 `s.costResolver != nil` 门控并顺序无关合并 `agydb`/Hook/`transcript`（支持 `HasMeasuredTTFT` 与 Hook 吞吐合并，相干合并 Layer 1 `Tokens`，`Compactions` 取 `max`）；(3) 移除后置 `applyContextWindowFallback(&state)`；(4) `RenderService` 对 `agydb` 在**普通渲染与 `PrepareRender`** 一律启用独立 `ConditionalStagingCacheStore` 与 SWR `DeferPublication`/`DeferBackground`，在采集后复验配置摘要时将 `!valid`/重载出错/撤权统一判为 `agyLocalDbAllowed = false` 并彻底丢弃 `state.AgyDB` 与所有延迟发布闭包，IPC 非默认 `ConfigPath` 强制禁读，Codex `Used==0` 触发 rollout 补采，维持 Claude `minimal` 条件零 transcript 门控（含官方宿主费用开计费零调用回归）；(5) `RenderFallback`（延伸 `phase3_app_test.go` 测真实 Codex 无盘回退）与 `PreviewService`/TUI Studio 接入共享纯对账；(6) `SWRCoordinator` 在入口调用 `ScopedBudgetCollector.WithOperationBudget(ctx)` 实现探测+采集共享预算，按 `DomainKeyCollector`（`convRoot + convID`）隔离 `"agydb"`、不替换 `TranscriptPath`、消费 `ChangeSignatureResult` 强制失效（穿透熔断与 `<25ms` 预算）并仅发布验证扫描绑定的 `ScanChangeSig`；(7) `port.SessionSnapshot` 与 `session_snapshot.go` 显式持久化无 `omitempty` 内部字段的 `PrivacyPolicy *port.SnapshotPrivacyPolicy`（`Version=1` + 3 个非 nil `*bool` + `AgyConvRootDigest`），读取时严格校验存在性与 JSON 类型（残缺/含 `null`/异类型仅置 `PrivacyPolicy=nil` 阻断 DB 探测而保留历史正文展示），全量纳入 `sessionHashPayload` 5s 去重哈希，并持久化脱敏 `ContextDiagnostics`/`ContextSourceEvidence`（含 rollout SHA-256 连续性锚点）；(8) `cli/root.go` 在正常/长驻/Inspect 组合根挂载 `agydb.NewCollector`。对应 Spec **ADDED Requirements 1–4** 与 **MODIFIED Requirement 1** 端到端集成。

**文件**：
- 修改：`internal/port/outbound.go`（新增 `SnapshotPrivacyPolicy` + `IsCompleteV1()`；`SessionSnapshot` 加入 `PrivacyPolicy`；`CostState`/`LedgerOutboxEntry`/`LedgerOutboxCommit`/`LedgerSessionWatermark` 加入 `PiUsageAccountingVersion`）
- 修改：`internal/app/cost_resolver.go`、`internal/adapter/outbound/storage/cache/cost_state.go` & `internal/adapter/outbound/storage/cache/ledger_v2.go`（委托 `hud.ResolvePhysicalContextWindow`、`extractCanonicalModelUsage` 消费 `HasUncachedInput`/`UncachedInput`、Pi v2 绑定 `BaseLeafModelUsage` 完整权威迁移、`PiUsageAccountingVersion` 全链路贯穿 Outbox/活跃与归档水位/`LookupSessionWatermark`/恢复 `CostState`/`buildOutboxCommitID` 与纯版本切换检查点）
- 修改：`internal/app/telemetry_eval.go`（无 `CostResolver` 走共享物理窗+对账、顺序无关合并 `AgyDB`/Hook/`transcript` 含 TTFT-only+Hook 吞吐合并、相干 Layer 1 `Tokens`）
- 修改：`internal/app/render_service.go`（`ResolveEffectiveAgyLocalDb`、IPC 门控、普通/预备渲染统一 `agydb` 独立暂存与 SWR 延迟发布、重载 `!valid`/错误/撤权清空与丢弃、移除后置 `applyContextWindowFallback`、`BypassStaleOnChange` 对 `"agydb"` 开启、Codex `Used==0` 触发 rollout、相干合并、`RenderFallback` 调共享纯函数、写入完整显式 `SnapshotPrivacyPolicy` 与 `AgyConvRootDigest`）
- 修改：`internal/app/swr_coordinator.go`（`swrFreshTTLForDomain("agydb")=1s`、入口调用 `ScopedBudgetCollector.WithOperationBudget(ctx)`、消费 `DomainKeyCollector` 与 `ChangeSignatureResult` 强制失效、`DeferPublication` 与 `ScanChangeSig` 发布、`cloneCanonicalState` 深拷贝新字段）
- 修改：`internal/app/preview_service.go` & `internal/adapter/inbound/tui/{preview_dock.go,motion.go}`（合成样本经共享纯对账函数投影，零写盘）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（`sessionHashPayload` 纳入完整 `PrivacyPolicy`、显式无 `omitempty` 写入 3 布尔指针与 `AgyConvRootDigest`、解码严格校验存在性与 JSON 类型且残缺时仅清 `PrivacyPolicy` 保留历史正文、深拷贝并脱敏 `ContextDiagnostics`/`ContextSourceEvidence` 全部字符串）
- 修改：`internal/adapter/inbound/cli/root.go`（组合根挂载 `agydb.NewCollector`）
- 测试：`internal/app/agydb_integration_test.go`（创建）、`internal/app/context_accuracy_test.go`、`internal/app/cost_resolver_test.go`（聚合防双算、Pi v2 同叶/首次升级分支推进/阈值重分类/截断向量与 Rule 3/Rule 4 分叉回归）、`internal/app/cost_and_quota_capabilities_test.go`（延伸 `CostState` 淘汰恢复回归至 Pi v2 活跃与归档水位）、`internal/app/phase3_app_test.go`（加入真实 Codex `RenderFallback` 零盘测试）、`internal/app/{v2_render_activity_quota_test,preview_draft_and_inspect_test}.go`、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`（覆盖显式 `false` 序列化、缺失/`null`/非布尔解码拒权保正文与 5s 权限变化不去重含异步存储）

**接口**：
- 消费：T01 权威配置门控、T02 对账/物理窗函数、T04 `agydb.Collector` & `ChangeSignatureResult` & `ScopedBudgetCollector`、T05 四宿主与 Rollout 输出
- 产出：完整端到端渲染/计费保护与账本恢复/预览/SWR/显式策略快照管线。

- [ ] **步骤 1：写失败测试**

  1. `internal/app/agydb_integration_test.go`：
     - `TestRenderServiceAgyDBOrderIndependenceDisabledZeroIOAndTTFTOnlyHookMerge`：两种并行完成顺序逐字节一致；`behavior.agyLocalDb=false` 零 DB I/O；全取消 DB 读库后回退 Hook；TTFT-only DB 行与 Hook 吞吐合并保留 `MeasuredTTFTMs`；`agydb` 暂存冲突不阻断同请求 `transcript` 计费提交；
     - `TestRenderServiceOrdinaryMidRenderReloadRevokesAndUnreadableDeniesAllAgyDBPublication`：在**普通渲染**（非 `PrepareRender`）下通过 `SetTestAfterCollectHook` 模拟 `true → false` 重载与配置不可读（`!valid`），断言 `state.AgyDB == nil`、磁盘 `"agydb"` 缓存零写入、SWR 零条目、零后台刷新、快照显式持久化 `PrivacyPolicy.AgyLocalDbDenied == true`；另测 Daemon IPC 非默认 `ConfigPath` 强制禁读；
     - `TestSWRCoordinatorAgyDBSessionIsolationJournalMandatoryInvalidationAndAbandonedPrepare`：同 CWD `conv-A`/`conv-B` 隔离；WAL 追加穿透；扫描与发布间再追加 WAL 不绑定错签名；熔断开启或剩余 `< 25ms` 时 `ChangeSigInvalidate`（非空 `-journal`）严格禁返陈旧缓存；`PrepareRender` 放弃零 SWR 发布；探测与采集共享单一 `OperationBudget`；
  2. `internal/app/cost_resolver_test.go` & `internal/app/cost_and_quota_capabilities_test.go`：
     - `TestCostResolverAggregateUncachedNoDoubleChargeAndPiV2Transition`：验证 cache-only（`UncachedInput=0, HasUncachedInput=true, CacheRead=5000`）、mixed-cache（`UncachedInput=1000, CacheRead=400, CacheWrite=1000`）与旧快照兼容均精准计价不双算；验证 Pi v0→v2 全部 5 条路径：(a) 同叶零回算并写版本检查点；(b) **首次升级分支推进**（旧锁 `1000` 5m → `BaseLeafModelUsage` 修正 `400` 5m+`600` 1h + 新增 `100` 5m → 精确计收 `+100` 5m 而非 `0`）；(c) `>200k` 阈值重分类历史消息零双算且新消息精确计收；(d) `model_usage_incomplete=true` 或 `base_leaf_model_usage_incomplete=true` 延迟迁移不重置；(e) Rule 3 拒绝/Rule 4 真分叉保留不变；
     - 延伸 `cost_and_quota_capabilities_test.go` 淘汰恢复回归至 Pi v2（活跃水位与归档水位各一例）：纯版本迁移触发账本落盘 → 淘汰 `CostState` → 恢复 `PiUsageAccountingVersion == 2` → 后续推进绝不重触发校准；
  3. `internal/app/context_accuracy_test.go`、`phase3_app_test.go` & `preview_draft_and_inspect_test.go`：覆盖四宿主 `autoCompact`/`physical` 矩阵、`TestContextWindowOverrideRecalculatesHostPercentage` 及 Agy/Pi/Codex 显式覆写、Claude `minimal` 条件零 transcript（含**官方模型有效宿主费用 + `cost.enabled=true` (`cost.source="auto"`) 零调用回归**，以及缺上下文、宽屏缺 effort、**`cost.enabled=true` 且 `cost.source="catalog"` 或缺宿主费用**三个合格正例）、真实 Codex `RenderFallback` 零读盘、以及 `PreviewService`/Studio 双模式零写盘；
  4. `internal/adapter/outbound/storage/cache/session_snapshot_test.go`：`TestSessionSnapshotExplicitPrivacyPolicy5sTransitionNotDedupedAndIncompleteDecode`（同步与异步 `AsyncSessionSnapshotStore` 均覆盖：验证 `false` 布尔显式落盘、5s 内权限变化不去重、以及缺失/`null`/非布尔字段的 `version=1` 快照解码置 `PrivacyPolicy == nil` 同时保留快照正文展示）。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/app -run 'TestRenderServiceAgyDB|TestRenderServiceOrdinaryMidRender|TestSWRCoordinatorAgyDB|TestCostResolverAggregateUncached|TestContextAccuracyFourHosts|TestContextWindowOverrideRecalculatesHostPercentage' && go test -race -v ./internal/adapter/outbound/storage/cache -run TestSessionSnapshotVersionedLatches`
  预期：断言失败。

- [ ] **步骤 3：最小实现**

  按文件列表完成改造，并分类迁移既有测试受新默认 `autoCompact` 影响的断言（旧物理窗口用例显式设 `budgetMode="physical"`，配对新增默认 `autoCompact` 断言）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/app ./internal/adapter/outbound/storage/cache ./internal/adapter/inbound/cli && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T06): wire four-host reconciliation, deferred agydb publication, billing safeguards, SWR invalidation, preview parity, and versioned snapshots"`

红转绿记录：

---

### 任务 7：`agent-hud -p`（Inspect）完整显式策略门控、无 env 双向重投影、SHA-256 连续性校验 rollout 替换、`--plain` 补齐与 5 语词典对齐

**交付与验证**：升级 `agent-hud -p` / `inspect` 全链路：(1) `InspectService` 在可信 host/CWD + `CWDDigest` 验签后、调用 `supplementState` 或任何 `ChangeSignature` 探测**之前**加载配置并执行严格完整显式策略门控（`snap.PrivacyPolicy != nil && snap.PrivacyPolicy.IsCompleteV1() && !*snap.PrivacyPolicy.AgyLocalDbDenied && !*snap.PrivacyPolicy.ExplicitConfigUsed && (!*snap.PrivacyPolicy.WorkspaceConfigMayApply || cwdVerified) && convRootVerified && ResolveEffectiveAgyLocalDb(...) == true`，对缺失/旧版 v0、未知版本、缺失布尔/含 `null`/非布尔类型的残缺 `version=1`、显式 `--config`、未验签脱敏工作区与异 CLI 根目录快照一律零接触 `conversations/`，同时兼容展示历史快照正文），并在允许实时探测时调用 `ScopedBudgetCollector.WithOperationBudget(ctx)` 共享预算；(2) 基于 `ContextSourceEvidence` 在无原宿主环境变量与目录变化下实现 `autoCompact ↔ physical` 双向无损重投影（物理模式下保留估算 `~` 标记）；(3) 实时只读补采仅在活 rollout 通过 `port.RolloutContinuityVerifier` 在 `snap.RolloutOffset` 处的前缀与边界 SHA-256 连续性校验且 `RolloutOffset` 严格前进、兼容代际/压缩数与模型匹配时，才用最新实测替换快照旧非零估算（彻底拒收较短替换文件及**游标淘汰后替换为更长文件**）；(4) `InspectModel`（TUI）与 `FormatInspectPlain`（`--plain`）统一展示上下文预算对账、可选 `CompactTriggerTokens`、Pi 超大 reserve 显示回退诊断、Orchestrator 双角色、压缩态、相干 Layer 1 `Tokens`、Layer 2 Agy 10 类 `TokenBreakdown`，并补齐 `--plain` 缺失的 `Tokens` 与 `MCP`；(5) `RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 及 `ContextSourceEvidence` 全部字符串；(6) 5 语词典（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）键集合完全一致。对应 Spec **ADDED Requirement 5** 及其 Scenario。

**文件**：
- 修改：`internal/app/inspect_service.go`（前置配置加载与完整显式策略门控、`AgyConvRootDigest` 校验、`ScopedBudgetCollector.WithOperationBudget(ctx)`、基于 `ContextSourceEvidence` 的双向无损重投影与历史快照兼容、`port.RolloutContinuityVerifier` 连续性校验后再替换旧估算）
- 修改：`internal/app/inspect_redact.go`（`RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 与 `ContextSourceEvidence` 全部字符串字段）
- 修改：`internal/adapter/inbound/tui/inspect.go`（Card 1 Summary 与 `FormatInspectPlain` 展示对账/触发阈值/Pi 超大 reserve 诊断/Orchestrator/压缩态、相干 Layer 1 `Tokens`、Layer 2 `TokenBreakdown`；`FormatInspectPlain` 补齐 `Tokens` 与 `MCP`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（新增 Inspect 诊断/触发阈值/Pi 超大 reserve/分项/MCP 文案键，5 语严格对齐）
- 测试：`internal/app/inspect_context_diagnostics_test.go`（创建）、`internal/adapter/inbound/tui/inspect_test.go`（新增 TUI 与 `--plain` 全字段断言）、`internal/adapter/outbound/i18n/translator_test.go`（核验 5 语键一致）

**接口**：
- 消费：T01 `ResolveEffectiveAgyLocalDb`、T06 `SnapshotPrivacyPolicy`/`RolloutContinuityVerifier`/`ScopedBudgetCollector`/`EvaluateTelemetryReadOnly`/`ContextDiagnostics`/`ContextSourceEvidence`
- 产出：`agent-hud -p`（TUI / `--plain` / `--json`）完整上下文与分层遥测诊断视图、完整显式策略隐私保证、游标淘汰抗伪造连续性校验、零写盘、全量脱敏与 5 语词典一致。

- [ ] **步骤 1：写失败测试**

  1. `internal/app/inspect_context_diagnostics_test.go`：
     - `TestInspectVersionedPrivacyGatesLegacyIncompleteNullExplicitUnverifiedAndMismatchedRoot`：分别构造旧版无 `privacyPolicy`、`version=1` 含有效 `agyConvRootDigest` 但缺失布尔字段、`version=1` 布尔字段为 `null`、`version=1` 布尔字段为字符串 `"false"`、未知 `version=2`、显式 `--config`（`explicitConfigUsed=true`）、CWD 脱敏 HMAC 验签失败、`agyLocalDbDenied=true` 与 `agyConvRootDigest` 不匹配 9 类快照，在全局默认 `agyLocalDb=true` 下运行 `Inspect`，断言 `agydb` 采集与 `ChangeSignature` 探测调用均为 `0` 且零写盘，同时所有历史/残缺快照正文均正常展示；
     - `TestInspectBidirectionalReprojectionCatalogDriftContinuityGuardAndRedaction`：在无原宿主环境变量且离线/目录变动下，(a) 对含 `ContextSourceEvidence` 的 Agy（10 类 + Orchestrator + 敏感 `OverrideRaw="sk-ant-secret123456"`）、Pi（自定义 `reserveTokens=30000` 与超大 `reserveTokens=250000`）与 Codex（`Estimated=true, Used=42_000, RolloutOffset=1200` + 前缀/边界 SHA-256 锚点）快照分别以 `autoCompact` 与 `physical` 双向重投影，断言分母/百分比/诊断准确、物理模式保留 Codex `~` 估算、`OverrideRaw` 已脱敏；(b) 较短替换 rollout（`Offset=800`）、**游标淘汰后被替换为更长异内容文件（`SourceGen=1, Offset=2400`, 同会话/模型/压缩数）**及异模型 rollout 均被连续性锚点拒收（保留快照 `42k` 估算），仅真追加文件（匹配 `1200` 前缀与边界 SHA-256 且追加至 `Offset=2400, input_tokens=55_000`）成功替换旧估算为 `Used==55_000, Estimated==false`；
  2. `internal/adapter/inbound/tui/inspect_test.go`（`TestInspectTUIAndPlainRenderContextBudgetTriggerBreakdownTokensAndMCP`）：断言 TUI `InspectModel` 与 `FormatInspectPlain` 均完整渲染有效/物理对账、触发阈值、Pi 超大 reserve 回退诊断、Orchestrator 双角色、压缩态、相干 Layer 1 `Tokens`（含 `uncached` 与 `reasoning` 子集）、Layer 2 Agy 10 类 `TokenBreakdown` 与 `MCP`；
  3. 跑 `internal/adapter/outbound/i18n/translator_test.go` 校验 5 语词典键完全一致。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/app -run 'TestInspectVersionedPrivacyGates|TestInspectBidirectionalReprojection' && go test -race -v ./internal/adapter/inbound/tui -run TestInspectTUIAndPlainRenderContextBudgetTriggerBreakdownTokensAndMCP`
  预期：断言失败。

- [ ] **步骤 3：最小实现**

  按文件列表完成 `inspect_service.go`、`inspect_redact.go`、`tui/inspect.go` 及全部 5 个 locale JSON 文件的新增文案键。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/app -run TestInspect && go test -race -v ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，5 语键对齐测试绿，AST 架构守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T07): add versioned inspect privacy gates, bidirectional reprojection, freshness-guarded rollout override, plain parity, and 5-locale keys"`

红转绿记录：

---

## 执行记录
