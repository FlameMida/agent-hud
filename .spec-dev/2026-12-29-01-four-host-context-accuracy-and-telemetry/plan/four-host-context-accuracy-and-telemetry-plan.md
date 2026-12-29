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
  - `CGO_ENABLED=0` 静态单二进制、**零新增 `go.mod` 第三方依赖**（相对开工前记录的 `pre-T01` 基线提交，`git diff <pre-T01>..HEAD -- go.mod go.sum` 必须为空）；
  - 严守 `internal/arch_test.go` 六边形单向边界（`internal/domain` 含 `_test.go` 零 `os`/`io/fs`/`os/exec`/`net*`/`syscall`/`app`/`adapter`/`charm.land` 导入；全 `internal/` 非测试包禁 `func init()`；`port`/`app` 禁导 `adapter`）；
  - 严守 `ADR-0013` 全局两层无环锁序（`L1a → L1b → L2 → L3`，`FileCache` 遵循 `L2 → 条纹锁 → 条目 .lock`，受管 bucket `"agydb"` 同步登记在 `file_cache.go` 与 `paths/sweeper.go` 并在 `PruneOlderThan` 执行锁内身份+过期复验）；
  - 严守 `ADR-0014` Zero-Mutation 与全链路隐私门控（逐级 `paths.OpenPinnedRoot(agyCLIDir)` → `cliRoot.OpenRoot("conversations")` 链式打开；单一 `OperationBudget` 限 `200ms`/`128 MiB` 读/`32 MiB` 分配/`32_768` 页/`100_000` 行/`16 MiB` 单 BLOB/`4 MiB` 缓存；普通渲染与 `PrepareRender` 一律延迟 `agydb` 缓存与 SWR 发布直至重载复验通过；`SessionSnapshot` 含 `PrivacyPolicyVersion=1` 与 5s 去重哈希全量覆盖）；
  - `render`/`hook` 恒返回退出码 `0` 且热路径零同步网络；5 语词典（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）键集合完全一致。

**架构与关键取舍**：
- **两段式解耦求值 + 共享物理窗口解析 + 移除后置兜底**（见 Spec「关键决策 #5」）：先经 `hud.ResolvePhysicalContextWindow` 求得 `PhysicalLimit`（显式分离 `configuredPhysicalLimit`、`hostLimit` 与 Codex `hostLimitIsUsable`），再经无 IO `hud.ReconcileContextBudget` 按四宿主统一优先级投影 `MetricRatio`（`Estimated` 正交于 `BudgetMode`）与 `ContextDiagnostics`（含完整 `ContextSourceEvidence`），移除后置 `applyContextWindowFallback`；`CostResolver`、`RenderFallback` 与 `PreviewService` 统一复用。
- **句柄链式钉住 + 尝试隔离流式全扫 + 条件暂存延迟发布**（见 Spec「关键接口 #4」）：放弃易错的局部行增量跳过，采用 `DBVersionIdentity` 零页命中 + 未命中时在独立尝试 `ScanSink` 中有界流式全扫（100% 数学等价）；`agydb` 使用独立 `ConditionalStagingCacheStore.StageConditional` 与 `SWRCoordinator` `DeferPublication` + `ChangeSignatureResult`，普通/预备渲染均在重载复验确认授权后方发布。
- **单一权威隐私策略 + 零计费回归 + Daemon 6 键白名单**（见 `ADR-0014` 第 3–4 条）：`config.ResolveEffectiveAgyLocalDb` 独立裁决并贯穿 `RenderService`/`InspectService`；`extractCanonicalModelUsage` 消费 `HasUncachedInput`/`UncachedInput` 防缓存双计费；Pi `PiUsageAccountingVersion=2` 做一次性零回算基线校准；`adapters/pi/client.ts` 与 `daemon/server.go` 同步放行 `PI_CODING_AGENT_DIR`。

**界面定稿**：无（严格保留 `#1 final-hud-v8` 宽/窄/L4/极窄降级契约与既有 `agent-hud -p` 弹窗结构）。

**测试命令**：
- **单个测试**：`go test -race -v ./<pkg> -run <TestName>`（Pi 侧：`node --test adapters/pi/__tests__/<file>.test.ts`）
- **快检**：`go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
- **受影响范围**：本计划新增或修改的 Go 测试包（`./internal/domain/config`、`./internal/domain/hud`、`./internal/domain/layout`、`./internal/adapter/outbound/emitter/uitree`、`./internal/adapter/outbound/storage/jsonc`、`./internal/adapter/outbound/storage/paths`、`./internal/adapter/outbound/storage/cache`、`./internal/adapter/outbound/storage/settings`、`./internal/adapter/outbound/collector/agydb`、`./internal/adapter/outbound/collector/transcript`、`./internal/adapter/outbound/host/...`、`./internal/adapter/outbound/i18n`、`./internal/adapter/inbound/daemon`、`./internal/adapter/inbound/cli`、`./internal/adapter/inbound/tui`、`./internal/app`）加上 `node --test adapters/pi/__tests__/*.test.ts`
- **全量**：`go test -race -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**最终交付门禁检查单（executing-plans 收尾阶段必跑，开工时在「执行记录」记录 `pre-T01` 提交号 `BASE_SHA`）**：
1. 全量测试与 6 平台交叉构建全绿：`go test -race -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`；
2. 零新增依赖检查（对照开工前提交，防逐任务提交漏检）：`test -z "$(git diff <BASE_SHA>..HEAD -- go.mod go.sum)"`；
3. 真实 `sqlite3` CLI 差分测试**非 SKIP 强制执行通过**：`go test -v -count=1 ./internal/adapter/outbound/collector/agydb -run TestSQLiteWALDiff` 输出必须包含 `--- PASS:` 且不含 `--- SKIP:`；
4. 跨平台打开器运行时验证：POSIX 本地运行 `go test -race -v ./internal/adapter/outbound/collector/agydb -run TestSQLiteReaderFailClosed`，且 Windows 运行时重解析点/目录替换测试须在 Windows CI（`.github/workflows/ci.yml` `windows-latest`）执行通过（本地 `make build-all` 仅验证编译）；
5. 全集成回归通过：覆盖 `PrepareRender` 放弃提交、普通渲染中途撤权零发布、SWR 熔断/短预算下非空 `-journal` 强制失效、`"agydb"` 缓存剪枝锁交错、5s 权限变更新快照不去重、旧版 v0 快照拒探 DB、真实 CLI `agent-hud -p` / `preview` / `config` 与 Zero-Mutation 目录零改动。

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 配置契约 `context.budgetMode` / `behavior.agyLocalDb`、防大小写/空值 JSONC AST、权威隐私裁决与 CLI/Studio/Schema | — | — | `config.ContextSpec`, `Profile.ContextBudgetMode() string`, `Profile.AgyLocalDbEnabled() bool`, `config.ResolveEffectiveAgyLocalDb(global, ws Profile, hostID string, loadErr error) bool`, JSONC AST 防空/防别名/防重复键校验 |
| T02 领域冻结模型、`ResolvePhysicalContextWindow`、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~` | — | — | Spec 冻结结构 `hud.{ContextDiagnostics,ContextSourceEvidence,SanitizedHostBudgetHints,ContextTokenBreakdown,OrchestratorContextInfo,HostContextHints,AgyDBTelemetry,ContextReconcileInput}`, `hud.ResolvePhysicalContextWindow`, `hud.ParseAgyAutoCompactOverride`, `hud.CanonicalModelFamily`, `hud.ReconcileContextBudget`, `layout.FormatCompactCount` (`1M`/`2M`), `layout.formatMetricEx` (`~`) |
| T03 零依赖纯 Go 逐级 `os.Root` 句柄链式钉住 Zero-Mutation 只读 SQLite3/WAL 流式解析器与共享 `OperationBudget` | — | — | `port.{ChangeSignatureStatus,ChangeSignatureResult,ChangeSignatureCollector,DomainKeyCollector}`, `paths.AgyCLIConfigDir(env map[string]string) string`, `agydb.OperationBudget`, `agydb.ScanSink`, `agydb.ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() ScanSink) (*ScanSummary, ScanSink, error)`, `agydb.ReadFileVersionTag(budget *OperationBudget, cliDir, convID string) (DBVersionIdentity, error)`, `agydb.FastChangeSignature(budget *OperationBudget, cliDir, convID string) port.ChangeSignatureResult` |
| T04 Agy Protobuf 流式解码器、独立二进制夹具、`agydb` 采集器、条件暂存锁控快照缓存与 `managedCacheBuckets` | T02, T03 | `hud.{AgyDBTelemetry,ContextTokenBreakdown,SpeedInfo}`, `port.{ChangeSignatureStatus,ChangeSignatureResult,ChangeSignatureCollector,DomainKeyCollector}`, `agydb.{OperationBudget,ScanSink,ScanDatabase,ReadFileVersionTag,FastChangeSignature}` | `agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`（完整实现 5 接口）, `managedCacheBuckets` 含 `"agydb"` 及锁控剪枝 |
| T05 四宿主 Normalizer（含 Codex `DisklessNormalizer`）、Codex Rollout 压缩/去重/v3 迁移与 Pi 信任/去双算/Daemon 6 键白名单 | T02, T03 | `hud.{MetricRatio,TokenStats,HostContextHints,WorkspaceInfo}`, `paths.AgyCLIConfigDir` | 四宿主输出原始 `HostUsedPct` + `HostContextHints` + 相干 Layer 1 `TokenStats`（`HasUncachedInput`）、Codex `DisklessNormalizer`/压缩 `~total_tokens`/推理水位/`verifyZeroDeltaTelemetryMigration`、`adapters/pi` 修 `cacheWrite1h`+`usage_accounting_version:2`/清切模型上下文/透传 `PI_CODING_AGENT_DIR` & `reasoning_tokens`、`daemon` 6 键白名单 |
| T06 应用层端到端编排：`EvaluateTelemetryReadOnly`、防聚合双算 & Pi v2 过渡、SWR 隔离/强制失效/延迟发布、普通渲染撤权、`RenderFallback`/`PreviewService` 与 `SessionSnapshot` 版本化锁存 | T01, T02, T04, T05 | T01 权威配置门控、T02 对账/物理窗函数、T04 `agydb.Collector` & `ChangeSignatureResult`、T05 四宿主与 Rollout 输出 | `EvaluateTelemetryReadOnly` 顺序无关合并（含 TTFT-only + Hook 吞吐合并）、`CostResolver` 防双算与 Pi v2 过渡、`SWRCoordinator` `"agydb"` 会话隔离+强制失效+延迟发布、`RenderService` 统一暂存/IPC/重载 `!valid` 撤权、`PreviewService`/`RenderFallback` 对账、`port.SessionSnapshot` 版本化锁存+`AgyConvRootDigest`+5s 去重哈希、`NewDefaultRunner` 挂载 `agydb` |
| T07 `agent-hud -p`（Inspect）版本化非放宽隐私门控、无 env 双向重投影、新鲜 rollout 替换、`--plain` 补齐与 5 语词典对齐 | T01, T06 | T01 `ResolveEffectiveAgyLocalDb`, T06 `SessionSnapshot`/`EvaluateTelemetryReadOnly`/`ContextDiagnostics`/`ContextSourceEvidence` | `InspectService` 前置版本化非放宽门控（含旧版 v0 与 `AgyConvRootDigest` 拦截）+ 双向无损重投影（物理模式保 `~`）+ 证明新鲜的 rollout 替换旧估算、`InspectModel`/`FormatInspectPlain` 展示对账+触发阈值+Layer1/2 Breakdown+MCP、`RedactExternalDTO` 全字段脱敏、5 语词典键同步 |

---

### 任务 1：配置契约 `context.budgetMode` / `behavior.agyLocalDb`、防大小写/空值 JSONC AST、权威隐私裁决与 CLI/Studio/Schema

**交付与验证**：端到端打通 `context.budgetMode`（默认 `"autoCompact"` | `"physical"`）与 `behavior.agyLocalDb`（默认 `true`），包含 `jsonc/store.go` 递归原始 AST 校验（拒绝 `null`、空串、非布尔、非规范大小写别名如 `"AgyLocalDb"`/`"BudgetMode"` 及同对象重复有效隐私键）、单一权威裁决 `config.ResolveEffectiveAgyLocalDb`（含工作区根 `false` 压制全局 `hostOverrides.agy: true`、防放宽 `config.SecurityWarning` 与全 `loadErr != nil` fail-closed）、`ConfigService.Get` 默认值、`config get/set/unset/apply`、TUI `StudioModel.cleanupHostOverride` 保显式 `false`（测试置于 `tui` 包）以及 `schemas/config.schema.json` 根/`hostOverrideProfile` 双层注册。对应 Spec **ADDED Requirement 1**。

**文件**：
- 修改：`internal/domain/config/profile.go`（`ContextSpec`、`DefaultContextBudgetMode = "autoCompact"`、`BehaviorSpec.AgyLocalDb`、`Profile.Context`、`ContextBudgetMode()`、`AgyLocalDbEnabled()`、`ResolveForHost`、`CloneProfile`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`、`MergeWorkspaceOverlay` 单调收紧根与 `HostOverrides`——工作区根为 `false` 时同步收紧合并态 `HostOverrides[*].Behavior.AgyLocalDb = false`——并记 `config.SecurityWarning`、`overlayProfileFields`）
- 修改：`internal/domain/config/network_policy.go`（新增 `ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool`）
- 修改：`internal/domain/config/validate.go` & `internal/domain/config/diff.go`（校验、`ValidateAndCoerceSet`、`ValidateUnsetPath`、`isEmptyProfile` 保留显式 `false`、`DiffProfile` 产出新字段补丁）
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`validateAndNormalizeProfileAST` 按小写归一化检测并拒绝非规范大小写别名、重复有效隐私键与 `null`/空串/非法值，覆盖根与 `hostOverrides.<host>`）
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
  2. `internal/adapter/outbound/storage/jsonc/context_budget_jsonc_test.go`（`TestJSONCAgyLocalDbAndBudgetModeNullAliasDuplicateAndSentinels`）：覆盖全局/工作区/`hostOverrides` 含 `{"behavior":{"agyLocalDb":null}}`、`{"context":{"budgetMode":null}}`、`{"context":{"budgetMode":""}}`、非常规大小写别名 `{"behavior":{"AgyLocalDb":false}}`、`{"behavior":{"agyLocalDb":false,"AgyLocalDb":null}}` 重复键均报错拒绝；覆盖真实 `port.ErrWorkspaceConfigInvalid`、`port.ErrConfigRecoveredFromUndo` 与缺失 `--config` (`os.ErrNotExist`) 传入 `ResolveEffectiveAgyLocalDb` 均返 `false`；覆盖全新 JSONC 文件落盘显式 `false`；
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

### 任务 2：领域冻结模型、`ResolvePhysicalContextWindow`、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~`

**交付与验证**：冻结 Spec「关键接口 #2」定义的全部共享领域结构与 JSON 标签（确保内部字段全为 `json:"-"`、`ContextDiagnostics`/`ContextSourceEvidence` 完整可序列化并含深拷贝助手），实现无 IO 的 `hud.ResolvePhysicalContextWindow`（显式分离 `configuredPhysicalLimit`、`hostLimit` 与 `hostLimitIsUsable`）、`hud.ParseAgyAutoCompactOverride`、`hud.CanonicalModelFamily`、`hud.ReconcileContextBudget`（覆盖四宿主 × 双模式统一优先级、物理模式保留分子 `Estimated` `~`、Claude 官方 1M 400K 资格与诊断 `CompactTriggerTokens`、Pi 字段级继承与 oversized reserve 回退、Codex `host_usable` 不双扣 90%），以及 `layout.FormatCompactCount` (`1M`/`2M`) 与 `formatMetricEx` (`~` 前缀，普通窄屏留分数、仅 L4/极窄剥离)；领域层 `metric_test.go` 仅测纯领域 `LayoutIR`，双发射器集成测试置于 `internal/adapter/outbound/emitter/uitree/` 严守六边形边界。对应 Spec **ADDED Requirement 4** 与 **MODIFIED Requirements 1 & 2**（领域与排版部分）。

**文件**：
- 修改：`internal/domain/hud/state.go`（扩展 `MetricRatio`、`WorkspaceInfo.ConversationID`、`TokenStats.{UncachedInput,HasUncachedInput,Reasoning}`、`CanonicalState.{ContextDiagnostics,HostContextHints,AgyDB,RolloutContext*,PiUsageAccountingVersion}` 及深拷贝助手）
- 创建：`internal/domain/hud/context_budget.go`（冻结全部 Spec「关键接口 #2」结构；实现 `ResolvePhysicalContextWindow`、`ParseAgyAutoCompactOverride`、`CanonicalModelFamily`、`ReconcileContextBudget`、`CloneContextDiagnostics`、`CloneHostContextHints`、`CloneAgyDBTelemetry`）
- 修改：`internal/domain/layout/metric.go`（`FormatCompactCount` 精确映射 `1_048_576 → "1M"` 与 `2_097_152 → "2M"`；`formatMetricEx` 对 `m.Estimated && !unknownState` 输出 `"~"` 前缀）
- 测试：`internal/domain/hud/context_budget_test.go`（创建）、`internal/domain/layout/metric_test.go`（纯领域 `FormatCompactCount` + `Builder.Build` `LayoutIR` 测试，零 adapter 导入）、`internal/adapter/outbound/emitter/uitree/context_estimate_parity_test.go`（创建，ANSI + Codex `UiTree` 双发射器宽/窄/L4/极窄 0 超宽测试）

**接口**：
- 消费：无
- 产出：
  - Spec「关键接口 #2」冻结的全部结构体与标签
  - `func hud.ResolvePhysicalContextWindow(overrideLimit, configuredPhysicalLimit, hostLimit int64, hostLimitSource string, hostLimitIsUsable bool, modelID string, catalogLimit, usedTokens int64) (int64, string)`
  - `func hud.ParseAgyAutoCompactOverride(raw string, nominalWindow int64) (tokens int64, normalizedLabel string, ok bool)`
  - `func hud.CanonicalModelFamily(raw string) string`
  - `func hud.ReconcileContextBudget(in hud.ContextReconcileInput) (hud.MetricRatio, hud.ContextDiagnostics)`
  - `func hud.CloneContextDiagnostics(in *hud.ContextDiagnostics) *hud.ContextDiagnostics`

- [ ] **步骤 1：写失败测试**

  1. `internal/domain/hud/context_budget_test.go`：
     - `TestParseAgyAutoCompactOverrideExactBigIntAndRejectOutOfRange`：覆盖 `"75.5%"`/`"0.5m"`/`" 800K "`/`"700000"` 及全部非法/越界输入；
     - `TestReconcileContextBudgetUnifiedPrecedenceAllFourHosts`：覆盖四宿主 × 双模式全矩阵（含物理模式保留 `Estimated=true` 标 `~`、全部 4 宿主 `pricing.overrides.*.contextWindow`、Agy 切出 Orchestrator、Claude 官方 1M vs 3P 网关与 `CompactTriggerTokens` / `CompactTriggerEstimated`、Pi 仅 `enabled=true` 继承 `16384` / 显式 `0` / oversized `250k >= 200k` 安全回退 `200k`、Codex 同时存在 `CodexConfigWindow=400k` 与 `host_usable=380k` 时物理模式选 `400k` 且 `258.4k` `host_usable` 不双扣 90%），并验证内部字段全部 `json:"-"`；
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

### 任务 3：零依赖纯 Go 逐级 `os.Root` 句柄链式钉住 Zero-Mutation 只读 SQLite3/WAL 流式解析器与共享 `OperationBudget`

**交付与验证**：提取共享 `paths.AgyCLIConfigDir(env)`，定义 `port.ChangeSignatureStatus`/`port.ChangeSignatureResult` 与单一共享 `agydb.OperationBudget`，实现逐级句柄链式钉住打开器（先 `paths.OpenPinnedRoot(agyCLIDir)` 再相对打开 `cliRoot.OpenRoot("conversations")` 并在读后复验双级目录身份；Windows 校验 `FILE_ATTRIBUTE_REPARSE_POINT == 0`），以及采用尝试局部隔离 `ScanSink`（拒绝的尝试零污染）的纯 Go 流式 SQLite3 B-tree + WAL 解析器（非空 `-journal` 返 `ChangeSigInvalidate` 且拒读、WAL `0x377f0682`/`0x377f0683` 大小端校验和、事务级缩容清除过期页、已提交 Page 1 重解析、精确 4 种主键 rowid 别名与缺失尾列字面量 `DEFAULT`）。对应 Spec **ADDED Requirement 2** 及其全部 Scenarios。

**文件**：
- 修改：`internal/port/outbound.go`（新增 `ChangeSignatureStatus`、`ChangeSignatureResult`、`ChangeSignatureCollector` 与 `DomainKeyCollector`）
- 修改：`internal/adapter/outbound/storage/paths/paths.go`（新增共享 `AgyCLIConfigDir(env map[string]string) string`）
- 创建：`internal/adapter/outbound/collector/agydb/budget.go`（`OperationBudget` 统一追踪 `Ctx`、`Deadline`、`MaxReadBytes`、`MaxAllocBytes`、`MaxPages`、`MaxRows`、`MaxProtoFields` 与 `Check()` / `ChargeRead()` / `ChargeAlloc()` 及 checked 整数加法助手）
- 创建：`internal/adapter/outbound/collector/agydb/open_pinned.go`、`open_reparse_unix.go`（`//go:build !windows`）、`open_reparse_windows.go`（`//go:build windows`，校验 `FILE_ATTRIBUTE_REPARSE_POINT == 0`）（逐级 `cliRoot := paths.OpenPinnedRoot(cliDir)` → `convRoot := cliRoot.OpenRoot("conversations")`、读后复验双级目录身份、单段 `convID` 校验、叶 `Lstat`+`OpenFile(O_RDONLY)`+`SameFile` 与非空 `-journal` 检测，带测试替换注入钩子）
- 创建：`internal/adapter/outbound/collector/agydb/version_tag.go`（`DBVersionIdentity` 逻辑提交水位结构体、`FastChangeSignature(budget, cliDir, convID) port.ChangeSignatureResult`、`ReadFileVersionTag(budget, cliDir, convID) (DBVersionIdentity, error)`）
- 创建：`internal/adapter/outbound/collector/agydb/wal.go`（WAL 32B 头校验、`0x377f0682`/`0x377f0683` 双端序校验和、事务级提交、`dbSize` 缩容清除 `pgno > logicalDBPages`、逻辑提交水位返回与 `budget` 检查）
- 创建：`internal/adapter/outbound/collector/agydb/ddl.go`（词法 `CREATE TABLE` 解析器：引号/反引号/方括号、嵌套括号、注释、换行、拒绝 `WITHOUT ROWID`/虚拟表/生成列/非常量默认值、精确 4 种主键 rowid 别名与缺失尾列常量 `DEFAULT`）
- 创建：`internal/adapter/outbound/collector/agydb/sqlite_reader.go`（100B DB 头、`pageSize==1→65536`、`U>=480`、`cellContentOffset==0→65536`、9B varint、3 条本地/overflow 分支与防环、尝试局部 `ScanSink` 与 4 次重试）
- 测试：`internal/adapter/outbound/collector/agydb/sqlite_reader_test.go`（创建，含受控活跃 `sqlite3` 连接差分测试、稀疏 `INT PRIMARY KEY`、recycled WAL、缩容防复活、缺失默认值、4 种主键、尝试失败零泄漏、目录替换注入钩子、预算/取消测试与 `FuzzSQLiteWALReader`）

**接口**：
- 消费：无
- 产出：
  - `port.{ChangeSignatureStatus, ChangeSignatureResult, ChangeSignatureCollector, DomainKeyCollector}`
  - `func paths.AgyCLIConfigDir(env map[string]string) string`
  - `type agydb.OperationBudget struct { ... }`
  - `type agydb.ScanSink interface { OnGen(GenMetadataRow) error; OnStep(StepRow) error }`
  - `type agydb.GenMetadataRow struct { Idx int64; Data []byte; Oversized bool }`
  - `type agydb.StepRow struct { Idx, StepType, Status int64; Payload []byte; Oversized bool }`
  - `type agydb.ScanSummary struct { Identity DBVersionIdentity; PhysicalGenCount, MaxGenIdx int64; PagesRead int }`
  - `func agydb.FastChangeSignature(budget *OperationBudget, cliDir, convID string) port.ChangeSignatureResult`
  - `func agydb.ReadFileVersionTag(budget *OperationBudget, cliDir, convID string) (agydb.DBVersionIdentity, error)`
  - `func agydb.ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() agydb.ScanSink) (*agydb.ScanSummary, agydb.ScanSink, error)`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/outbound/collector/agydb/sqlite_reader_test.go` 编写：
  1. `TestSQLiteWALDiffLiveConnectionResetShrinkRecycleDefaultsPrimaryKeysAndRetryIsolation`：保持受控活跃 `sqlite3` 连接（`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0`），独立测试：(a) Page 1 100B 位移、reserved 字节、9B varint、3 条本地/overflow 分支、`>64 KiB` BLOB、`pageSize=65536`、`cellContentOffset=0`；(b) 独立测试有效未提交尾帧、旧 salt 残留尾帧、校验和损坏帧、`0x377f0682`/`0x377f0683` 双端序与物理大小/尾字节不变的 recycled WAL 复写；(c) 缩容后再增长及 WAL-only Page 1 建表；(d) `ALTER TABLE steps ADD COLUMN status INTEGER DEFAULT 3`；(e) 4 种主键（含 `INT PRIMARY KEY` 稀疏插入 `1,2,5` 后插 `3`）；(f) 模拟第 1 次尝试扫到后续消失的 `gen_metadata`+`CHECKPOINT` 后撕裂重来、验证被拒尝试 1 零泄漏进最终 sink；严格校验生产扫描前后目录零变化与 `/tmp` 零副本；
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

### 任务 4：Agy Protobuf 流式解码器、独立二进制夹具、`agydb` 采集器、条件暂存锁控快照缓存与 `managedCacheBuckets`

**交付与验证**：基于 `encoding/binary.Uvarint` 实现完整规范的零依赖 Protobuf 解码器（遵循 `OperationBudget` 字段/分配上限、字段号 `1..(1<<29-1)`、fixed32/64、checked `uint64→int64`、重复标量 last-wins、重复内嵌消息合并、有符号 `Duration` 校验、`<= 32` 深度、拒绝 wire type `3/4`），使用预置在 `testdata/` 的独立非自循环脱敏二进制夹具验证；实现严格符合 5 个 `port` 接口（`Collector`/`StatusCollector`/`CacheScopedCollector`/`ChangeSignatureCollector`/`DomainKeyCollector`）的 `agydb.Collector`，采用 **`DBVersionIdentity` 命中零页读 + 未命中确定性有界流式全扫**（`4 MiB` 限流读缓存文件），通过 `ConditionalStagingCacheStore.StageConditional` + `commitStore.WithEntryLock("agydb", ...)` 实现单调安全发布，独立分离 `HasMeasuredThroughput` 与 `HasMeasuredTTFT`（支持 `out==0` TTFT-only 行与 Hook 吞吐合并），并同步在 `file_cache.go` 与 `paths/sweeper.go` 注册 `"agydb"` 且扩展 `PruneOlderThan` 锁内复验。对应 Spec **ADDED Requirement 3** 及其全部 Scenarios。

**文件**：
- 修改：`internal/adapter/outbound/storage/cache/file_cache.go`（`managedCacheBuckets` 加入 `"agydb"`，`PruneOlderThan` 锁内身份+过期复验扩展至 `bucket == "transcript" || bucket == "agydb"`）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（`managedCacheBuckets` 同步加入 `"agydb"`）
- 创建：`internal/adapter/outbound/collector/agydb/proto_decoder.go`（受 `OperationBudget` 约束的完整 wire 解码器：`DecodeGenMetadataBlob`、`DecodeTokenBreakdown`、`DecodeCheckpointPayloadBytes`）
- 创建：`internal/adapter/outbound/collector/agydb/testdata/`（`README.md` 标明对齐 `ifelseboyxx/agy-hud@399a32189b` 与 Agy `v1.5.15–v1.5.30+`，独立构造并脱敏的原始二进制 `.bin` 夹具及黄金期望向量，覆盖 normal、Orchestrator、MCP child split、isBurst、isTailFlush、RetryInfo、canceled、TTFT-only `out=0`、checkpoint `30.5`(6000B)+`30.30.1`(2000B)+`30.31.1`(1000B)）
- 创建：`internal/adapter/outbound/collector/agydb/collector.go`（`Collector` 完整实现 5 接口及编译期断言；保留真实 `commitStore` 支持 `WithCacheStore` 注入 `ReadOnlyCacheStore`/`ConditionalStagingCacheStore`；`DBVersionIdentity` 缓存命中零页读 + 未命中流式全扫；`StageConditional` + `WithEntryLock("agydb", ...)` 单调发布；`4 MiB` 缓存读取上限；零摘要/错误明文落盘）
- 测试：`internal/adapter/outbound/collector/agydb/collector_test.go`（创建，含 `FuzzProtoDecoder`）、`internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`（新增 `"agydb"` 剪枝锁交错回归）

**接口**：
- 消费：
  - T02: `hud.{AgyDBTelemetry, ContextTokenBreakdown, OrchestratorContextInfo, SpeedInfo}`
  - T03: `port.{ChangeSignatureStatus, ChangeSignatureResult, ChangeSignatureCollector, DomainKeyCollector}`, `paths.AgyCLIConfigDir`, `agydb.{OperationBudget, ScanSink, ScanDatabase, ReadFileVersionTag, FastChangeSignature}`
- 产出：
  - `func agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`（完整实现 `port.Collector`、`port.StatusCollector`、`port.CacheScopedCollector`、`port.ChangeSignatureCollector`、`port.DomainKeyCollector`）
  - `file_cache.go` 与 `paths/sweeper.go` 的 `"agydb"` 受管白名单与锁控剪枝

- [ ] **步骤 1：写失败测试**

  1. `internal/adapter/outbound/collector/agydb/collector_test.go`：
     - `TestAgyDBCollectorIndependentFixturesOrchestratorBreakdownAndTailSkip`：加载 `testdata/` 独立二进制夹具写入真实 `sqlite3` DB，断言 `PlannerLimit==512_000, ExecutorLimit==480_000, CtxUsed==200_000, ProviderInputTokens==225_000, CumulativeReasoning==500, TokenBreakdown.Tools==18_000, TokenBreakdown.MCP==12_000, HasMeasuredThroughput==true, HasMeasuredTTFT==true, MeasuredTTFTMs==800, Speed.CurrentTokSec==300`；追加超 `16 MiB` 或空 `ChatModel` 的更大 `idx` 尾行，断言正确回退最近可用行；
     - `TestAgyDBCollectorCheckpointSumClearFullScanEquivalenceAndStagedCommit`：验证 `6000+2000+1000=9000B → SummaryEstimate==3000`；验证仅 `steps` 追加完成 `PLANNER` 步即清除 `CompactionActive==false` 且忽略取消态 `CHECKPOINT`；验证未改 DB 二次采集命中缓存（`PagesRead==0`）、缓存 JSON 零摘要/错误明文、超 `4 MiB` 损坏缓存安全忽略；验证经 `StagingCacheStore` 采集时未 `Commit()` 磁盘零写入、`Commit()` 后走 `WithEntryLock("agydb", ...)` 单调写入且旧扫描不覆写新扫描；验证稀疏 `INT PRIMARY KEY` 插入 `idx=3` 与原位改写 row 1 与全新全扫结果逐字段一致；
     - `TestAgyDBCollectorBurstTailFlushRetryQuarantineCanceledAndTTFTOnly`：验证 `isBurst`、`isTailFlush`、`RetryInfo` 双非零重试、`canceled` 尾行排除出 `CurrentTokSec`/TTFT/`SessionAvgTokSec`/`CumulativeReasoning`，以及 `out=0, ttft=0.9s` 产出 `HasMeasuredThroughput==false, HasMeasuredTTFT==true, MeasuredTTFTMs==900`；验证 `ReadOnlyCacheStore` 零写盘；
     - `FuzzProtoDecoder`：确保非法字段号/截断 fixed32/64/重复消息合并/负 `Duration`/超 `OperationBudget` 零 panic。
  2. `internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`：`TestFileCachePruneAgyDBHoldsEntryLock`。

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

### 任务 5：四宿主 Normalizer（含 Codex `DisklessNormalizer`）、Codex Rollout 压缩/去重/v3 迁移与 Pi 信任/去双算/Daemon 6 键白名单

**交付与验证**：升级四宿主原生采集入口与协议边界：(1) 全宿主保留原始 `HostUsedPct`/`HasHostUsedPct`/`HasHostUsed`，禁 `!hasUsed` 反推 `used`，按相干 Layer 1 核算填 `UncachedInput`/`HasUncachedInput`/`Input`/`Total`（向上归一化低报 `total_tokens` 并保留 `CacheRead==0 && CacheWrite>0`）；(2) Claude 独立于 stdin effort 读取 `SettingsCache`（`NormalizeDiskless` 跳过）、解析支持 `K`/`M` 后缀的 `CLAUDE_CODE_AUTO_COMPACT_WINDOW`（正值 `<100k` 钳至 `100k`）与 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE ∈ [1,100]`、标 `ClaudeIsOfficialAPI`、将全 0 `current_usage` 视同 `null`、显式宿主 `0%` 阻断旧 transcript 回填；(3) Pi 两端放行 `PI_CODING_AGENT_DIR`（`adapters/pi/client.ts` 与 `daemon/server.go`），按精确 `provider/id`、字段级继承与工作区信任边界读全局 `compaction` 配置（区分缺省 reserve 与显式 `0`），在 `adapters/pi/state.ts` 修复 `cacheWrite1h` 双算、缺 `totalTokens` 补缓存和、切模型 `getContextUsage()` 失败清空旧上下文、透传 `usage.reasoning_tokens` 与 `usage_accounting_version: 2`；(4) Codex 实现 `port.DisklessNormalizer`（`NormalizeDiskless` 跳过 `config.toml` 读盘与锁），读取 `config.toml` 顶层与活动 `[profiles.<profile>]`、`codex_speed.go` 仅由累计/去重记录推进 `AppliedReasoning`/`AuthoritativeReasoning`（`last_token_usage` 仅诊断不重复累加）、`turn_context` 切模型清旧上下文、写独立 `RolloutContext*` 字段（含 `RolloutOffset`/`RolloutModel`/`RolloutCompactions`），新增 `NeedsTelemetryMigration` + `verifyZeroDeltaTelemetryMigration` 在不推进正 `SourceGen` 前提下升级旧 v3 游标（安全处理 `SourceGen==0` 并保留 `mcp_named_e2e_test.go:617-634`）；(5) Agy Normalizer 保留 `ConversationID`、原始 `HostUsedPct` 与 `AGY_CLI_AUTO_COMPACT_OVERRIDE`，三处共用 `paths.AgyCLIConfigDir(env)`。对应 Spec **MODIFIED Requirement 1**。

**文件**：
- 修改：`internal/adapter/outbound/host/claude/effort_settings.go` & `internal/adapter/outbound/host/claude/normalizer.go`
- 修改：`internal/adapter/outbound/collector/transcript/{cursor.go,anchor.go,collector.go,agy.go,codex_speed.go}`（`cursor.go` 显式 `0%` 守卫、独立 `RolloutContext*`、保留仅缓存写与相干 `Total`、`TelemetryFieldsVersion`；`anchor.go`/`collector.go` 新增 `NeedsTelemetryMigration` 与 `verifyZeroDeltaTelemetryMigration`；`agy.go` 改调 `paths.AgyCLIConfigDir`；`codex_speed.go` 推理去重水位、切模型清上下文与压缩 `Estimated=true`）
- 修改：`internal/adapter/outbound/storage/settings/json_settings.go`（Agy 路径改调 `paths.AgyCLIConfigDir`）
- 修改：`adapters/pi/client.ts`（`DISPLAY_ENV_ALLOWLIST` 加 `"PI_CODING_AGENT_DIR"`）& `adapters/pi/state.ts`（修 `cacheWrite1h`、补缺 `totalTokens` 缓存和、切模型清空旧上下文、透传 `usage.reasoning_tokens` 与 `usage_accounting_version: 2`）
- 修改：`internal/adapter/inbound/daemon/server.go`（`allowedDaemonEnvKeys` 加 `"PI_CODING_AGENT_DIR"`）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（`SettingsCompactionCache` 精确 `provider/id`、字段级继承、受信任全局默认、`NormalizeDiskless` 跳过、低报 `total_tokens` 归一化、`reasoning_tokens` 与 `usage_accounting_version`）
- 修改：`internal/adapter/outbound/host/codex/normalizer.go`（实现 `port.DisklessNormalizer` 及编译期断言、`ConfigCache` 读 `config.toml` 顶层与活动 profile、`CodexWindowIsUsable`、禁反推 `used`、相干 `UncachedInput`）
- 修改：`internal/adapter/outbound/host/agy/normalizer.go`（保留 `ConversationID`、原始 `HostUsedPct`、`AGY_CLI_AUTO_COMPACT_OVERRIDE`、相干 `UncachedInput`）
- 测试：更新/新增 `internal/adapter/outbound/host/{agy,claude,pi,codex}/normalizer_test.go`、`internal/adapter/outbound/collector/transcript/{context_accuracy_test,phase2_transcript_test}.go`、`internal/adapter/outbound/storage/settings/` 测试、`internal/adapter/inbound/daemon/server_test.go`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`

**接口**：
- 消费：T02 `hud.{MetricRatio, TokenStats, HostContextHints, WorkspaceInfo}`、T03 `paths.AgyCLIConfigDir`
- 产出：四宿主 `Normalizer`（全部实现 `DisklessNormalizer`）完整输出原始 `HostUsedPct` + `HostContextHints` + 相干 Layer 1 `TokenStats`（`HasUncachedInput`）；`transcript.Collector` 输出带新鲜度元数据的 `RolloutContext*`、去重 `Reasoning` 与等偏移 `verifyZeroDeltaTelemetryMigration`；Daemon 6 键白名单与修复后的 Pi TS 扩展。

- [ ] **步骤 1：写失败测试**

  1. Claude (`host/claude/` + `transcript/context_accuracy_test.go`)：stdin 含 `effort="high"` 时仍读 `settings.json` `autoCompactWindow`；`CLAUDE_CODE_AUTO_COMPACT_WINDOW="80k"` 钳至 `100k`、`"0.6M"` 得 `600k`；`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` 边界 `0/1/100/101`；全 0 `current_usage` 判 `UsedUnknown=true`；`current_usage==null && used_percentage==50` 不反推 `used`；`current_usage==null && used_percentage==0` 阻断旧 150k transcript 回填；
  2. Pi (`host/pi/` + `daemon/` + `adapters/pi/__tests__/phase2_telemetry_branch.test.ts`)：精确 `provider/id`、字段级继承（仅 `enabled=true` 不算显式 reserve、显式 `0`、oversized `250k`）、忽略未信任 `<cwd>/.pi/settings.json`、`cacheWrite=1000 & cacheWrite1h=600` 得 `cacheWrite5m=400, cacheWrite1h=600, CacheWrite=1000, Total=2900`、混合含/缺 `totalTokens` 分支与低报 `total_tokens=100k` 归一化至 `170k`（更新 `pi/normalizer_test.go:171`）、切模型 `getContextUsage()` 返 `undefined` 清空旧上下文、Daemon 6 键白名单透传 `PI_CODING_AGENT_DIR` 且拦截 API Key；
  3. Codex (`host/codex/` + `transcript/{context_accuracy_test,phase2_transcript_test}.go`)：编译期断言 `port.DisklessNormalizer` 与阻塞 `config.toml` 读者验证 `NormalizeDiskless` 零 IO；`config.toml` `[profiles.work]` 解析；`testdata/codex_rollout_hybrid.jsonl` 全量/增量/逆序 + 重复 `token_count` + 仅 `last_token_usage` 断言累计 `Reasoning == 200`；旧 v3 游标（`SourceGen=3` 与 `SourceGen=0`）并发与原地迁移补齐新遥测且不推进 `SourceGen=3`（保留真文件替换推进 `SourceGen` 与未锚定重校准回归）；`turn_context` 切模型清旧上下文；压缩 `last_token_usage.total_tokens=42_000` 写 `RolloutContext*`；仅缓存写（`CacheRead==0, CacheWrite>0`）保留；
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

### 任务 6：应用层端到端编排：`EvaluateTelemetryReadOnly`、防聚合双算 & Pi v2 过渡、SWR 隔离/强制失效/延迟发布、普通渲染撤权、`RenderFallback`/`PreviewService` 与 `SessionSnapshot` 版本化锁存

**交付与验证**：打通完整渲染、计费兼容、预览、SWR 与持久化闭环：(1) `CostResolver` 物理窗口解析委托给共享 `hud.ResolvePhysicalContextWindow`，`extractCanonicalModelUsage` 消费 `HasUncachedInput`/`UncachedInput` 杜绝聚合计费双算缓存 Token，并对 Pi `PiUsageAccountingVersion < 2 → 2` 做一次性零历史回算基线校准；(2) `EvaluateTelemetryReadOnly` 解除 `s.costResolver != nil` 门控并顺序无关合并 `agydb`/Hook/`transcript`（支持 `HasMeasuredTTFT` 与 Hook 吞吐合并，相干合并 Layer 1 `Tokens`，`Compactions` 取 `max`）；(3) 移除后置 `applyContextWindowFallback(&state)`；(4) `RenderService` 对 `agydb` 在**普通渲染与 `PrepareRender`** 一律启用独立 `ConditionalStagingCacheStore` 与 SWR `DeferPublication`/`DeferBackground`，在采集后复验配置摘要时将 `!valid`/重载出错/撤权统一判为 `agyLocalDbAllowed = false` 并彻底丢弃 `state.AgyDB` 与所有延迟发布闭包，IPC 非默认 `ConfigPath` 强制禁读，Codex `Used==0` 触发 rollout 补采，维持 Claude `minimal` 条件零 transcript 门控；(5) `RenderFallback`（延伸 `phase3_app_test.go` 测真实 Codex 无盘回退）与 `PreviewService`/TUI Studio 接入共享纯对账；(6) `SWRCoordinator` 按 `DomainKeyCollector`（`convRoot + convID`）隔离 `"agydb"`、不替换 `TranscriptPath`、消费 `ChangeSignatureResult` 强制失效（穿透熔断与 `<25ms` 预算）并仅发布验证扫描绑定的 `ScanChangeSig`；(7) `port.SessionSnapshot` 与 `session_snapshot.go` 持久化 `PrivacyPolicyVersion=1`、`AgyLocalDbDenied`、`ExplicitConfigUsed`、`WorkspaceConfigMayApply`、`AgyConvRootDigest`（全部纳入 `sessionHashPayload` 5s 去重哈希）与脱敏 `ContextDiagnostics`/`ContextSourceEvidence`；(8) `cli/root.go` 在正常/长驻/Inspect 组合根挂载 `agydb.NewCollector`。对应 Spec **ADDED Requirements 1–4** 与 **MODIFIED Requirement 1** 端到端集成。

**文件**：
- 修改：`internal/port/outbound.go`（`SessionSnapshot` 增加 5 个版本化隐私锁存字段）
- 修改：`internal/app/cost_resolver.go` & `internal/adapter/outbound/storage/cache/cost_state.go`（委托 `hud.ResolvePhysicalContextWindow`、`extractCanonicalModelUsage` 消费 `HasUncachedInput`/`UncachedInput`、`CostState.PiUsageAccountingVersion` 一次性零回算基线校准）
- 修改：`internal/app/telemetry_eval.go`（无 `CostResolver` 走共享物理窗+对账、顺序无关合并 `AgyDB`/Hook/`transcript` 含 TTFT-only+Hook 吞吐合并、相干 Layer 1 `Tokens`）
- 修改：`internal/app/render_service.go`（`ResolveEffectiveAgyLocalDb`、IPC 门控、普通/预备渲染统一 `agydb` 独立暂存与 SWR 延迟发布、重载 `!valid`/错误/撤权清空与丢弃、移除后置 `applyContextWindowFallback`、`BypassStaleOnChange` 对 `"agydb"` 开启、Codex `Used==0` 触发 rollout、相干合并、`RenderFallback` 调共享纯函数、写入 `SessionSnapshot` 版本化隐私锁存与 `AgyConvRootDigest`）
- 修改：`internal/app/swr_coordinator.go`（`swrFreshTTLForDomain("agydb")=1s`、消费 `DomainKeyCollector` 与 `ChangeSignatureResult` 强制失效、`DeferPublication` 与 `ScanChangeSig` 发布、`cloneCanonicalState` 深拷贝新字段）
- 修改：`internal/app/preview_service.go` & `internal/adapter/inbound/tui/{preview_dock.go,motion.go}`（合成样本经共享纯对账函数投影，零写盘）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（`sessionHashPayload` 纳入全部 5 个隐私锁存字段、签发 `AgyConvRootDigest`、深拷贝并脱敏 `ContextDiagnostics`/`ContextSourceEvidence` 全部字符串）
- 修改：`internal/adapter/inbound/cli/root.go`（组合根挂载 `agydb.NewCollector`）
- 测试：`internal/app/agydb_integration_test.go`（创建）、`internal/app/context_accuracy_test.go`、`internal/app/cost_resolver_test.go`（新增聚合防双算与 Pi v2 零回算过渡测试）、`internal/app/phase3_app_test.go`（加入真实 Codex `RenderFallback` 零盘测试）、`internal/app/{v2_render_activity_quota_test,cost_and_quota_capabilities_test,preview_draft_and_inspect_test}.go`、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`（覆盖 5s 权限变化不去重含异步存储）

**接口**：
- 消费：T01 权威配置门控、T02 对账/物理窗函数、T04 `agydb.Collector` & `ChangeSignatureResult`、T05 四宿主与 Rollout 输出
- 产出：完整端到端渲染/计费保护/预览/SWR/版本化快照管线。

- [ ] **步骤 1：写失败测试**

  1. `internal/app/agydb_integration_test.go`：
     - `TestRenderServiceAgyDBOrderIndependenceDisabledZeroIOAndTTFTOnlyHookMerge`：两种并行完成顺序逐字节一致；`behavior.agyLocalDb=false` 零 DB I/O；全取消 DB 读库后回退 Hook；TTFT-only DB 行与 Hook 吞吐合并保留 `MeasuredTTFTMs`；`agydb` 暂存冲突不阻断同请求 `transcript` 计费提交；
     - `TestRenderServiceOrdinaryMidRenderReloadRevokesAndUnreadableDeniesAllAgyDBPublication`：在**普通渲染**（非 `PrepareRender`）下通过 `SetTestAfterCollectHook` 模拟 `true → false` 重载与配置不可读（`!valid`），断言 `state.AgyDB == nil`、磁盘 `"agydb"` 缓存零写入、SWR 零条目、零后台刷新、快照 `AgyLocalDbDenied == true`；另测 Daemon IPC 非默认 `ConfigPath` 强制禁读；
     - `TestSWRCoordinatorAgyDBSessionIsolationJournalMandatoryInvalidationAndAbandonedPrepare`：同 CWD `conv-A`/`conv-B` 隔离；WAL 追加穿透；扫描与发布间再追加 WAL 不绑定错签名；熔断开启或剩余 `< 25ms` 时 `ChangeSigInvalidate`（非空 `-journal`）严格禁返陈旧缓存；`PrepareRender` 放弃零 SWR 发布；
  2. `internal/app/cost_resolver_test.go`：`TestCostResolverAggregateUncachedNoDoubleChargeAndPiV2Transition`：验证 cache-only（`UncachedInput=0, HasUncachedInput=true, CacheRead=5000`）、mixed-cache（`UncachedInput=1000, CacheRead=400, CacheWrite=1000`）与旧快照兼容均精准计价不双算；验证 Pi 旧 `CostState`（`LockedUsage.CacheWrite5m=1000, PiUsageAccountingVersion=0`）升级到 v2 后历史费用零回算且后续 `+100` 5m 写正常计增；
  3. `internal/app/context_accuracy_test.go`、`phase3_app_test.go` & `preview_draft_and_inspect_test.go`：覆盖四宿主 `autoCompact`/`physical` 矩阵、`TestContextWindowOverrideRecalculatesHostPercentage` 及 Agy/Pi/Codex 显式覆写、Claude `minimal` 条件零 transcript 与缺上下文/宽屏缺 effort/开计费正例、真实 Codex `RenderFallback` 零读盘、以及 `PreviewService`/Studio 双模式零写盘；
  4. `internal/adapter/outbound/storage/cache/session_snapshot_test.go`：`TestSessionSnapshotVersionedLatches5sPermissionTransitionNotDedupedAndRedacted`（同步与异步 `AsyncSessionSnapshotStore` 均覆盖）。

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

### 任务 7：`agent-hud -p`（Inspect）版本化非放宽隐私门控、无 env 双向重投影、新鲜 rollout 替换、`--plain` 补齐与 5 语词典对齐

**交付与验证**：升级 `agent-hud -p` / `inspect` 全链路：(1) `InspectService` 在可信 host/CWD + `CWDDigest` 验签后、调用 `supplementState` 或任何 `ChangeSignature` 探测**之前**加载配置并执行严格版本化非放宽隐私门控（`snap.PrivacyPolicyVersion == 1 && !snap.AgyLocalDbDenied && !snap.ExplicitConfigUsed && (!snap.WorkspaceConfigMayApply || cwdVerified) && convRootVerified && ResolveEffectiveAgyLocalDb(...) == true`，对旧版 v0、未知版本、显式 `--config`、未验签脱敏工作区与异 CLI 根目录快照一律零接触 `conversations/`，同时兼容展示历史快照正文）；(2) 基于 `ContextSourceEvidence` 在无原宿主环境变量与目录变化下实现 `autoCompact ↔ physical` 双向无损重投影（物理模式下保留估算 `~` 标记）；(3) 实时只读补采仅在 rollout 证明更新鲜（`RolloutOffset` 前进、兼容代际/压缩数且模型匹配）时用最新实测替换快照旧非零估算（拒收旧/替换/异模型 rollout）；(4) `InspectModel`（TUI）与 `FormatInspectPlain`（`--plain`）统一展示上下文预算对账、可选 `CompactTriggerTokens`、Orchestrator 双角色、压缩态、相干 Layer 1 `Tokens`、Layer 2 Agy 10 类 `TokenBreakdown`，并补齐 `--plain` 缺失的 `Tokens` 与 `MCP`；(5) `RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 及 `ContextSourceEvidence` 全部字符串；(6) 5 语词典（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）键集合完全一致。对应 Spec **ADDED Requirement 5** 及其 Scenario。

**文件**：
- 修改：`internal/app/inspect_service.go`（前置配置加载与版本化非放宽隐私门控、`AgyConvRootDigest` 校验、基于 `ContextSourceEvidence` 的双向无损重投影与历史快照兼容、证明新鲜度的 rollout 替换旧估算）
- 修改：`internal/app/inspect_redact.go`（`RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 与 `ContextSourceEvidence` 全部字符串字段）
- 修改：`internal/adapter/inbound/tui/inspect.go`（Card 1 Summary 与 `FormatInspectPlain` 展示对账/触发阈值/Orchestrator/压缩态、相干 Layer 1 `Tokens`、Layer 2 `TokenBreakdown`；`FormatInspectPlain` 补齐 `Tokens` 与 `MCP`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（新增 Inspect 诊断/触发阈值/分项/MCP 文案键，5 语严格对齐）
- 测试：`internal/app/inspect_context_diagnostics_test.go`（创建）、`internal/adapter/inbound/tui/inspect_test.go`（新增 TUI 与 `--plain` 全字段断言）、`internal/adapter/outbound/i18n/translator_test.go`（核验 5 语键一致）

**接口**：
- 消费：T01 `ResolveEffectiveAgyLocalDb`、T06 `SessionSnapshot` 版本化锁存/`ContextDiagnostics`/`ContextSourceEvidence`/`EvaluateTelemetryReadOnly`
- 产出：`agent-hud -p`（TUI / `--plain` / `--json`）完整上下文与分层遥测诊断视图、版本化非放宽隐私保证、零写盘、全量脱敏与 5 语词典一致。

- [ ] **步骤 1：写失败测试**

  1. `internal/app/inspect_context_diagnostics_test.go`：
     - `TestInspectVersionedPrivacyGatesLegacyExplicitUnverifiedAndMismatchedRoot`：分别构造旧版 v0（`PrivacyPolicyVersion=0`）、显式 `--config`（`ExplicitConfigUsed=true`）、CWD 脱敏 HMAC 验签失败、`AgyLocalDbDenied=true` 与 `AgyConvRootDigest` 不匹配 5 类快照，在全局默认 `agyLocalDb=true` 下运行 `Inspect`，断言 `agydb` 采集与 `ChangeSignature` 探测调用均为 `0` 且零写盘，同时旧版 v0 快照正文正常展示；
     - `TestInspectBidirectionalReprojectionCatalogDriftFreshnessGuardAndRedaction`：在无原宿主环境变量且离线/目录变动下，(a) 对含 `ContextSourceEvidence` 的 Agy（10 类 + Orchestrator + 敏感 `OverrideRaw="sk-ant-secret123456"`）、Pi（自定义 `reserveTokens=30000`）与 Codex（`Estimated=true, Used=42_000, RolloutOffset=1200`）快照分别以 `autoCompact` 与 `physical` 双向重投影，断言分母/百分比/诊断准确、物理模式保留 Codex `~` 估算、`OverrideRaw` 已脱敏；(b) 旧 rollout（`Offset=800`）或异模型 rollout 不覆盖快照，更新鲜真实 rollout（`Offset=2400, input_tokens=55_000`）成功替换旧估算为 `Used==55_000, Estimated==false`；
  2. `internal/adapter/inbound/tui/inspect_test.go`（`TestInspectTUIAndPlainRenderContextBudgetTriggerBreakdownTokensAndMCP`）：断言 TUI `InspectModel` 与 `FormatInspectPlain` 均完整渲染有效/物理对账、触发阈值、Orchestrator 双角色、压缩态、相干 Layer 1 `Tokens`（含 `uncached` 与 `reasoning` 子集）、Layer 2 Agy 10 类 `TokenBreakdown` 与 `MCP`；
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
