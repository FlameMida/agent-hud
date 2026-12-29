# 四宿主上下文有效预算与只读本地遥测增强 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：面向 Agy、Claude Code、Pi、Codex CLI 四个宿主统一落地「有效自动压缩上限（默认）+ 可配物理窗口」上下文预算对账、零新增依赖且基于目录身份钉住的纯 Go Zero-Mutation 只读 SQLite3/WAL + Protobuf Agy 对话指标采集、四端压缩估算/诚实降级/相干 Layer 1 核算修复，以及 `agent-hud -p` 统一上下文诊断与分层 Token Breakdown 呈现。

**Spec**：`.spec-dev/2026-12-29-01-four-host-context-accuracy-and-telemetry/spec/four-host-context-accuracy-and-telemetry-design.md`

**非目标与全局约束**：
- **非目标**：不读取任何宿主的 OAuth/Cookie/Token/账户凭据；不引入本地 OTLP 监听端口或修改宿主 OTel 配置；不为 Claude Code 或 Pi 伪造压缩后估算或类目级 Breakdown；不扫描 Agy `conversation_summaries.db`；不改动 `#1 final-hud-v8` 既定行骨架/默认模块集合/状态栏无 TTFT 约束；不改动计费引擎 10 维双桶 `CostState` CAS、`SourceGen` 水位、账本 v2 因果 Outbox 或 `cost.enabled` 默认关闭契约（旧 v3 游标升级新遥测绝不推进 `SourceGen`）。
- **硬约束**：
  - `CGO_ENABLED=0` 静态单二进制、**零新增 `go.mod` 第三方依赖**（`agydb` SQLite/WAL 与 Protobuf 解码仅使用 Go 标准库与既有 `golang.org/x/sys`）；
  - 严守 `internal/arch_test.go` 六边形单向边界（`internal/domain` 含 `_test.go` 零 `os`/`io/fs`/`os/exec`/`net*`/`syscall`/`app`/`adapter`/`charm.land` 导入；全 `internal/` 非测试包禁 `func init()`；`port`/`app` 禁导 `adapter`）；
  - 严守 `ADR-0013` 全局两层无环锁序（`L1a → L1b → L2 → L3`，`FileCache` 遵循 `L2 → 条纹锁 → 条目 .lock`，受管 bucket `"agydb"` 同步登记在 `file_cache.go` 与 `paths/sweeper.go` 并在 `PruneOlderThan` 执行锁内身份+过期复验）；
  - 严守 `ADR-0014` Zero-Mutation 与全链路隐私门控（所有 DB/WAL/journal/快速探测均经 `paths.OpenPinnedRoot` 打开，永不创建/修改宿主 `-shm`/`-wal`/`-journal` 或拷贝 `/tmp`；共享 `ctx`/`200ms`/`128 MiB`/`32_768` 页/`100_000` 行/`16 MiB` BLOB 有界流式读取；工作区/IPC/中途重载/Inspect 非放宽门控一律 fail-closed）；
  - `render`/`hook` 恒返回退出码 `0` 且热路径零同步网络；5 语词典（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）键集合完全一致。

**架构与关键取舍**：
- **两段式解耦求值 + 共享物理窗口解析 + 移除后置兜底**（见 Spec「关键决策 #5」）：先经 `hud.ResolvePhysicalContextWindow` 求得 `PhysicalLimit`（`override > host > model_tag > catalog > builtin`，无 `CostResolver` 时同样完整支持 `pricing.overrides.<m>.contextWindow`），再经无 IO `hud.ReconcileContextBudget` 按统一四宿主优先级投影 `MetricRatio` 与 `ContextDiagnostics`（嵌入版本化脱敏 `ContextSourceEvidence`），移除评估后 `applyContextWindowFallback` 防破坏纯 `%` 降级；`RenderFallback` 与 `PreviewService` 共用同一纯对账函数。
- **正交 `agydb` 采集 + `(convRoot, convId)` 会话级 SWR + 锁控连续缓存**（见 Spec「关键接口 #4」）：`agydb` 实现 `Collector`/`StatusCollector`/`CacheScopedCollector`/`ChangeSignatureCollector`/`DomainKeyCollector`，经 `LockedCacheStore.WithEntryLock("agydb", ...)` 与可证明连续性重算缓存，在 `EvaluateTelemetryReadOnly` 按顺序无关优先级与 `transcript`/Hook 合并。
- **单一权威隐私策略 + Daemon 6 键环境白名单**（见 `ADR-0014` 第 3–4 条）：`config.ResolveEffectiveAgyLocalDb` 独立于显示展平裁决权限并贯穿 `RenderService`（含 IPC 与中途重载）与 `InspectService`（含 `SessionSnapshot` 非放宽锁存）；`adapters/pi/client.ts` 与 `daemon/server.go` 同步放行 `PI_CODING_AGENT_DIR`。

**界面定稿**：无（严格保留 `#1 final-hud-v8` 宽/窄/L4/极窄降级契约与既有 `agent-hud -p` 弹窗结构）。

**测试命令**：
- **单个测试**：`go test -race -v ./<pkg> -run <TestName>`（Pi 侧：`node --test adapters/pi/__tests__/<file>.test.ts`）
- **快检**：`go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
- **受影响范围**：本计划新增或修改的 Go 测试包（`./internal/domain/config`、`./internal/domain/hud`、`./internal/domain/layout`、`./internal/adapter/outbound/storage/jsonc`、`./internal/adapter/outbound/storage/paths`、`./internal/adapter/outbound/storage/cache`、`./internal/adapter/outbound/storage/settings`、`./internal/adapter/outbound/collector/agydb`、`./internal/adapter/outbound/collector/transcript`、`./internal/adapter/outbound/host/...`、`./internal/adapter/outbound/i18n`、`./internal/adapter/inbound/daemon`、`./internal/adapter/inbound/cli`、`./internal/adapter/inbound/tui`、`./internal/app`）加上 `node --test adapters/pi/__tests__/*.test.ts`
- **全量**：`go test -race -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**最终交付门禁检查单（executing-plans 收尾阶段在确认收尾方案后必跑）**：
1. 全量命令通过：`go test -race -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`；
2. 确认 `git diff go.mod go.sum` 为空（零新增第三方依赖）；
3. 确认含真实 `sqlite3` CLI 的差分测试未被跳过（`go test -v ./internal/adapter/outbound/collector/agydb -run TestSQLiteWALDiff` 输出 `PASS` 非 `SKIP`）；
4. 确认跨平台 `CGO_ENABLED=0` 6 平台交叉构建（含 `windows/amd64`、`windows/arm64` 钉住打开器编译）通过；
5. 确认既有 `PrepareRender` 放弃提交、SWR 陈旧发布保护、`agydb` 缓存剪枝锁交错、真实 CLI `agent-hud -p` / `preview` / `config` 与 Zero-Mutation 目录零改动回归全绿。

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 配置契约 `context.budgetMode` / `behavior.agyLocalDb`、JSONC AST 防空、权威隐私裁决与 CLI/Studio/Schema | — | — | `config.ContextSpec`, `Profile.ContextBudgetMode() string`, `Profile.AgyLocalDbEnabled() bool`, `config.ResolveEffectiveAgyLocalDb(global, ws Profile, hostID string, loadErr error) bool`, JSONC AST 校验 |
| T02 领域冻结模型、`ResolvePhysicalContextWindow`、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~` 双发射器验证 | — | — | `hud.{ContextDiagnostics,ContextSourceEvidence,SanitizedHostBudgetHints,ContextTokenBreakdown,OrchestratorContextInfo,HostContextHints,AgyDBTelemetry,ContextReconcileInput}`, `hud.ResolvePhysicalContextWindow`, `hud.ParseAgyAutoCompactOverride`, `hud.CanonicalModelFamily`, `hud.ReconcileContextBudget`, `layout.FormatCompactCount` (`1M`/`2M`), `layout.formatMetricEx` (`~`) |
| T03 零依赖纯 Go 身份钉住 Zero-Mutation 只读 SQLite3 B-tree + WAL 流式解析器 | — | — | `paths.AgyCLIConfigDir(env map[string]string) string`, `agydb.ScanDatabase(ctx context.Context, convRoot, convID string, opts ScanOptions, onGen func(GenMetadataRow) error, onStep func(StepRow) error) (*ScanSummary, error)`, `agydb.ReadFileVersionTag(convRoot, convID string) (DBVersionIdentity, error)`, `agydb.FastChangeSignature(convRoot, convID string) string` |
| T04 Agy Protobuf 流式解码器、独立二进制夹具、`agydb` 采集器、锁控连续缓存与 `managedCacheBuckets` | T02, T03 | `hud.{AgyDBTelemetry,ContextTokenBreakdown,SpeedInfo}`, `agydb.{ScanDatabase,ReadFileVersionTag,FastChangeSignature}` | `port.{ChangeSignatureCollector,DomainKeyCollector}`, `agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`（完整实现 5 接口）, `managedCacheBuckets` 含 `"agydb"` 及锁控剪枝 |
| T05 四宿主 Normalizer、Codex Rollout 压缩/去重/v3 保 `SourceGen` 与 Pi 信任/去双算/Daemon 6 键白名单 | T02, T03 | `hud.{MetricRatio,TokenStats,HostContextHints,WorkspaceInfo}`, `paths.AgyCLIConfigDir` | 四宿主输出原始 `HostUsedPct` + `HostContextHints` + 相干 Layer 1 `TokenStats`、`codex_speed` 压缩 `~total_tokens` & 推理水位去重 & `TelemetryFieldsVersion`、`adapters/pi` 修 `cacheWrite1h`/清切模型上下文/透传 `PI_CODING_AGENT_DIR` & `reasoning_tokens`、`daemon` 6 键白名单 |
| T06 应用层端到端编排：`EvaluateTelemetryReadOnly`、SWR 会话隔离/WAL 穿透、中途撤权、IPC 门控、`RenderFallback`/`PreviewService` 与 `SessionSnapshot` 锁存脱敏 | T01, T02, T04, T05 | T01 权威配置门控、T02 对账/物理窗函数、T04 `agydb.Collector`、T05 四宿主与 Rollout 输出 | `EvaluateTelemetryReadOnly` 顺序无关合并、`SWRCoordinator` `"agydb"` 会话隔离+验证签名发布、`RenderService` IPC/重载撤权、`PreviewService`/`RenderFallback` 对账、`port.SessionSnapshot` 非放宽隐私锁存与 `ContextDiagnostics` 脱敏、`NewDefaultRunner` 挂载 `agydb` |
| T07 `agent-hud -p`（Inspect）非放宽隐私门控、无 env 双向重投影、实时覆盖旧估算、`--plain` 补齐与 5 语词典对齐 | T01, T06 | T01 `ResolveEffectiveAgyLocalDb`, T06 `SessionSnapshot`/`EvaluateTelemetryReadOnly`/`ContextDiagnostics` | `InspectService` 前置非放宽门控 + 双向重投影 + 实时替换旧估算、`InspectModel`/`FormatInspectPlain` 展示对账+Layer1/2 Breakdown+MCP、`RedactExternalDTO` 全字段脱敏、5 语词典键同步 |

---

### 任务 1：配置契约 `context.budgetMode` / `behavior.agyLocalDb`、JSONC AST 防空、权威隐私裁决与 CLI/Studio/Schema

**交付与验证**：端到端打通 `context.budgetMode`（默认 `"autoCompact"` | `"physical"`）与 `behavior.agyLocalDb`（默认 `true`），包含原始 JSONC AST 拒绝 `null`/空串/非法类型、独立于显示展平的单一权威裁决 `config.ResolveEffectiveAgyLocalDb`（含工作区根 `false` 压制全局 `hostOverrides.agy: true`、防放宽 `config.SecurityWarning` 与全 `loadErr != nil` fail-closed）、`ConfigService.Get` 默认值、`config get/set/unset/apply`、TUI Studio `cleanupHostOverride` 保显式 `false` 以及 `schemas/config.schema.json` 根/hostOverride 双层注册。对应 Spec **ADDED Requirement 1**。

**文件**：
- 修改：`internal/domain/config/profile.go`（新增 `ContextSpec`、`DefaultContextBudgetMode = "autoCompact"`、`BehaviorSpec.AgyLocalDb`、`Profile.Context`、`ContextBudgetMode()`、`AgyLocalDbEnabled()`、`ResolveForHost`、`CloneProfile`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`、`MergeWorkspaceOverlay` 单调收紧根与 `HostOverrides`——包括当工作区根为 `false` 时同步将合并态 `HostOverrides[*].Behavior.AgyLocalDb` 收紧为 `false` 使 `ResolveEffectiveAgyLocalDb(merged, Profile{}, hostID, err)` 与原始 `(global, workspace)` 调用完全等价——并记 `config.SecurityWarning`、`overlayProfileFields`）
- 修改：`internal/domain/config/network_policy.go`（新增 `ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool`）
- 修改：`internal/domain/config/validate.go` & `internal/domain/config/diff.go`（校验、`ValidateAndCoerceSet`、`ValidateUnsetPath`、`isEmptyProfile` 保留显式 `false`、`DiffProfile` 正确产出 `context.budgetMode` 与 `behavior.agyLocalDb` 补丁）
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（`validateAndNormalizeProfileAST` 递归校验根与 `hostOverrides.<host>` 下的 `context.budgetMode` 与 `behavior.agyLocalDb`，拒绝 `null`/空串/非布尔；`LoadEffective` 保留权威 `agyLocalDb` 策略一致性）
- 修改：`internal/app/config_service.go`（`Get` 补填默认 `context.budgetMode="autoCompact"` 与 `behavior.agyLocalDb="true"`）
- 修改：`internal/adapter/inbound/cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 注册 `context.budgetMode` 字符串与 `behavior.agyLocalDb` 布尔）
- 修改：`schemas/config.schema.json`（在根级与 `#/$defs/hostOverrideProfile` 同步注册 `context` 引用 `#/$defs/contextSpec`，在 `#/$defs/behaviorSpec` 注册 `agyLocalDb`）
- 测试：`internal/domain/config/context_budget_config_test.go`（创建，严禁导入 `os`/`port`！仅用 `errors.New`）、`internal/adapter/outbound/storage/jsonc/context_budget_jsonc_test.go`（创建，测试真实 `null` AST 拒绝、undo 恢复、显式 `--config` 缺失 `os.ErrNotExist`、`ErrWorkspaceConfigInvalid` 及新文件持久化与 `DiffProfile`）、`internal/adapter/inbound/cli/config_context_telemetry_cli_test.go`（创建，含 `StudioModel.cleanupHostOverride` 保显式 `false` 验证）

**接口**：
- 消费：无
- 产出：
  - `type config.ContextSpec struct { BudgetMode string `json:"budgetMode,omitempty"` }`
  - `func (p config.Profile) ContextBudgetMode() string`
  - `func (p config.Profile) AgyLocalDbEnabled() bool`
  - `func config.ResolveEffectiveAgyLocalDb(global, workspace config.Profile, hostID string, loadErr error) bool`

- [ ] **步骤 1：写失败测试**

  1. `internal/domain/config/context_budget_config_test.go`（`TestContextBudgetModeAndAgyLocalDbPolicyTruthTable`）：纯领域测试（零 `os`/`port` 导入），覆盖：(a) 默认值 `"autoCompact"` / `true`；(b) 全局根 `false` 阻止工作区根/host 放宽并记录 `config.SecurityWarning`；(c) **工作区根 `false` + 全局 `hostOverrides.agy.behavior.agyLocalDb = true`** 时 `ResolveEffectiveAgyLocalDb` 与展平后 `ResolveForHost` 均返回 `false`；(d) 非 nil `errors.New("corrupt")` 使 `ResolveEffectiveAgyLocalDb` 返回 `false`；(e) `ValidateAndCoerceSet`/`ValidateUnsetPath`/`DiffProfile`（保显式 `false`）与非法枚举/布尔拒收；
  2. `internal/adapter/outbound/storage/jsonc/context_budget_jsonc_test.go`（`TestJSONCAgyLocalDbAndBudgetModeNullRejectionAndSentinels`）：覆盖全局/工作区/`hostOverrides` 含 `{"behavior":{"agyLocalDb":null}}`、`{"context":{"budgetMode":null}}`、`{"context":{"budgetMode":""}}` 均返回解析错误；覆盖真实 `port.ErrWorkspaceConfigInvalid`、`port.ErrConfigRecoveredFromUndo` 与缺失显式 `--config` (`os.ErrNotExist`) 传入 `ResolveEffectiveAgyLocalDb` 均返 `false`；覆盖空目录新写 `behavior.agyLocalDb=false` 完整落盘；
  3. `internal/adapter/inbound/cli/config_context_telemetry_cli_test.go`（`TestCLIConfigContextBudgetModeAndAgyLocalDbRoundTrip`）：验证默认 `config get` 输出 `"autoCompact"` / `"true"`，`config set/unset/apply --patch-json/--patch-stdin` 往返及 Studio `cleanupHostOverride` 不删显式 `hostOverrides.agy.behavior.agyLocalDb = false`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/domain/config -run TestContextBudgetModeAndAgyLocalDbPolicyTruthTable && go test -race -v ./internal/adapter/outbound/storage/jsonc -run TestJSONCAgyLocalDbAndBudgetModeNullRejectionAndSentinels`
  预期：编译/断言失败（新字段、AST 校验与策略函数尚未实现）。

- [ ] **步骤 3：最小实现**

  按文件列表完成全部配置结构体、单调合并、`ResolveEffectiveAgyLocalDb`、`DiffProfile`、`jsonc` 原始 AST 防空校验、`ConfigService.Get` 默认补填、`classifyConfigFieldKind` 与 `schemas/config.schema.json` 双层注册。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/adapter/inbound/cli -run 'TestContextBudgetMode|TestJSONCAgyLocalDb|TestCLIConfigContextBudgetMode' && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，AST 架构守卫零违规（确认 `internal/domain/config` 无任何 `os`/`port` 导入）。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T01): add context.budgetMode, monotonic behavior.agyLocalDb policy, and JSONC AST validation"`

红转绿记录：

---

### 任务 2：领域冻结模型、`ResolvePhysicalContextWindow`、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~` 双发射器验证

**交付与验证**：冻结 Spec「关键接口 #2」定义的全部共享领域结构与 JSON 标签（确保 `HostContextHints`/`AgyDB`/`Rollout*` 全为 `json:"-"`、`ContextDiagnostics` 与 `ContextSourceEvidence` 完整可序列化且含深拷贝函数），实现无 IO 的 `hud.ResolvePhysicalContextWindow`、`hud.ParseAgyAutoCompactOverride`、`hud.CanonicalModelFamily`、`hud.ReconcileContextBudget`（覆盖四宿主 × 双模式统一优先级总表、Claude 窗口分母与触发阈值分离、Codex 已缩减 `usable` 窗口不双扣 90%、Agy 切出 Orchestrator 降级与 `pricing.overrides` 兼容），以及 `layout.FormatCompactCount` (`1M`/`2M`) 与 `formatMetricEx` (`~` 估算前缀，保留普通窄屏分数、仅 L4 `stripDetails` 与 `<76` 列 `tiny` 剥离)，经 `Builder.Build` 与 ANSI / Codex `UiTree` 双发射器验证。对应 Spec **ADDED Requirement 4** 与 **MODIFIED Requirements 1 & 2**（领域与排版部分）。

**文件**：
- 修改：`internal/domain/hud/state.go`（扩展 `MetricRatio`、`WorkspaceInfo.ConversationID`、`TokenStats.{UncachedInput,Reasoning}`、`CanonicalState.{ContextDiagnostics,HostContextHints,AgyDB,RolloutContext*}` 及完整深拷贝助手）
- 创建：`internal/domain/hud/context_budget.go`（冻结结构 `HostContextHints`、`AgyDBTelemetry`、`SanitizedHostBudgetHints`、`ContextSourceEvidence`、`OrchestratorContextInfo`、`ContextTokenBreakdown`、`ContextDiagnostics`、`ContextReconcileInput`；实现 `ResolvePhysicalContextWindow`、`ParseAgyAutoCompactOverride`、`CanonicalModelFamily`、`ReconcileContextBudget`、`CloneContextDiagnostics`、`CloneHostContextHints`、`CloneAgyDBTelemetry`）
- 修改：`internal/domain/layout/metric.go`（`FormatCompactCount` 精确映射 `1_048_576 → "1M"` 与 `2_097_152 → "2M"`；`formatMetricEx` 对 `m.Estimated && !unknownState` 输出 `"~"` 前缀）
- 测试：`internal/domain/hud/context_budget_test.go`（创建）、`internal/domain/layout/metric_test.go`（新增 `1M`/`2M` 与 `~` 跨 120/80/L4/64 列及 ANSI+UiTree 双发射器测试）

**接口**：
- 消费：无
- 产出：
  - Spec「关键接口 #2」冻结的全部结构体与标签
  - `func hud.ResolvePhysicalContextWindow(overrideLimit, hostLimit int64, hostLimitSource, modelID string, catalogLimit, usedTokens int64) (int64, string)`
  - `func hud.ParseAgyAutoCompactOverride(raw string, nominalWindow int64) (tokens int64, normalizedLabel string, ok bool)`
  - `func hud.CanonicalModelFamily(raw string) string`
  - `func hud.ReconcileContextBudget(in hud.ContextReconcileInput) (hud.MetricRatio, hud.ContextDiagnostics)`
  - `func hud.CloneContextDiagnostics(in *hud.ContextDiagnostics) *hud.ContextDiagnostics`

- [ ] **步骤 1：写失败测试**

  1. `internal/domain/hud/context_budget_test.go`：
     - `TestParseAgyAutoCompactOverrideExactBigIntAndRejectOutOfRange`：验证 `"75.5%"→791_674`、`"0.5m"→500_000`、`" 800K "→800_000`、`"700000"→700_000`，拒绝 `"105%"`/`"2000000"`/`"0%"`/`"100.1%"`/`"80%\n"`/超长/无 nominal 百分比；
     - `TestReconcileContextBudgetUnifiedPrecedenceAllFourHosts`：覆盖四宿主 × 双模式全优先级表（含全部 4 宿主显式 `pricing.overrides.*.contextWindow` 测试）：
       - Agy：无 DB 无 override（`61%` 纯 `%` + `ObservedUsed=289_400` + `PhysicalLimit=1M`）、无 DB 有 override（`25% 200k/800k`）、无 DB 有 `pricing.overrides`（`256k`）、冷启动、Orchestrator 双角色 `min(512k, 480k)`、**Orchestrator 切往普通模型 `claude-opus`**（`stdin_pct_only`）、压缩有/无 `ctxMax`（`compacted_estimated` vs `compacted_unknown` 隐藏陈旧 `%`）、`/resume` override 采纳与抬升失配、`physical` 模式；
       - Claude：1M 默认 `400k` 对账（`80% 320k/400k`）、`physical` 模式（`32% 320k/1M`）、未知 `--autocompact 600K` 失配（纯 `53%`）、`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE="50"`（分母 `1M` 对齐 `32%` 且 `CompactTriggerTokens == 500_000`）、显式 `pricing.overrides=1M`（`10% 100k/1M`）、`DISABLE_AUTO_COMPACT`、`current_usage=null/all-zero`；
       - Pi：默认 `16384`、显式 `30000`、显式 `0`、`enabled=false`、`reserveTokens >= physical` 兜底、压缩后 `? ?/183.6k`、显式 `pricing.overrides`；
       - Codex：已缩减 `usable=258_400`（不双扣 90% 保留 `25% 64.6k/258.4k`）、已验证原始物理窗 `400_000` + `380k→360k`/`250k→250k`、无窗口但有 `config.toml` compact limit 独立生效、压缩后 `Estimated=true` 标 `~`、显式 `pricing.overrides`；
     - 验证 `json.Marshal(CanonicalState{...})` 绝不序列化 `HostContextHints`/`AgyDB`/`RolloutContext*` 与 `MetricRatio.HostUsedPct`。
  2. `internal/domain/layout/metric_test.go`（`TestFormatCompactCountBinaryMAndEstimatedPrefixDualEmitters`）：验证 `1_048_576 → "1M"`、`2_097_152 → "2M"`、`2_100_000 → "2.1M"`、`512_000 → "512k"`；通过 `Builder.Build` + ANSI 与 Codex `UiTree` 双发射器在 120 列宽屏、80 列普通窄屏（保留 `~12% ~61.4k/512k`）、触发 L4 `stripDetails` 的拥挤行（剥离为 `~12%`）与 64 列极窄屏（`~12%`）测试 4 套内置预设，断言 0 超宽、0 折行、0 尾随空格与阈值着色正确。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/domain/hud -run 'TestParseAgyAutoCompactOverride|TestReconcileContextBudget' && go test -race -v ./internal/domain/layout -run TestFormatCompactCountBinaryMAndEstimatedPrefixDualEmitters`
  预期：编译/断言失败。

- [ ] **步骤 3：最小实现**

  完成 `state.go`、`context_budget.go`（零 IO 纯函数）与 `layout/metric.go`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/domain/hud ./internal/domain/layout ./internal/adapter/outbound/emitter/... && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T02): freeze domain context diagnostics, four-host reconciler, physical resolver, and 1M/2M ~ formatting"`

红转绿记录：

---

### 任务 3：零依赖纯 Go 身份钉住 Zero-Mutation 只读 SQLite3 B-tree + WAL 流式解析器

**交付与验证**：提取共享 `paths.AgyCLIConfigDir(env)`，并在零新增 `go.mod` 依赖下实现纯 Go 身份钉住流式只读 SQLite3 B-tree + WAL 解析器：所有 DB/WAL/journal 与快速签名访问均经 `paths.OpenPinnedRoot` 统一打开器（验证非符号链接目录祖先、单段叶名与打开后 `os.SameFile` 句柄一致）；非空 `-journal` 在扫描与缓存复验前一律 fail-closed 拒绝；WAL 支持 `0x377f0682`/`0x377f0683` 大小端校验和、事务级提交、`dbSize` 缩容清理防旧页复活、逻辑提交水位（准确检测物理大小与尾部不变的 recycled WAL 复写）与已提交 Page 1 权威头/schema 重解析；词法解析 `sqlite_schema` 支持精确 SQLite `INTEGER PRIMARY KEY` 别名规则与缺失尾列常量 `DEFAULT`；流式回调严格受 `ctx`/`200ms`/`128 MiB`/`32_768` 页/`100_000` 行/`16 MiB` 单 BLOB 与分配前校验约束。对应 Spec **ADDED Requirement 2** 及其两个 Scenarios。

**文件**：
- 修改：`internal/adapter/outbound/storage/paths/paths.go`（新增共享 `AgyCLIConfigDir(env map[string]string) string`：`ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > <HOME>/.gemini/antigravity-cli`）
- 创建：`internal/adapter/outbound/collector/agydb/open_pinned.go`（统一身份钉住打开器 `pinnedConvDir`、`validateConvID`、`openRegularPinned`：校验 `convDir` 规范归属 `<agyCLIDir>` + `paths.OpenPinnedRoot` + `root.Lstat` 非符号链接常规文件 + `root.OpenFile(leaf, os.O_RDONLY, 0)` + `os.SameFile` 句柄校验 + 非空 `-journal` 检测；附带平台测试验证 Unix/Windows 行为）
- 创建：`internal/adapter/outbound/collector/agydb/version_tag.go`（`DBVersionIdentity` 逻辑提交水位结构体、`FastChangeSignature(convRoot, convID string) string` 含 `.db`/`-wal`/`-journal` 联合探测、`ReadFileVersionTag(convRoot, convID string) (DBVersionIdentity, error)`）
- 创建：`internal/adapter/outbound/collector/agydb/wal.go`（WAL 32B 头校验、`0x377f0682`/`0x377f0683` 校验和、事务级 `pageOverlay`、缩容 `pgno > logicalDBPages` 删除与越界阻断、逻辑提交水位返回）
- 创建：`internal/adapter/outbound/collector/agydb/ddl.go`（词法 `CREATE TABLE` 解析器：引号/反引号/方括号标识符、嵌套括号、注释、换行、拒绝 `WITHOUT ROWID`/虚拟表/生成列/非常量默认值、精确识别 4 种主键声明的 rowid 别名及缺失尾列字面量 `DEFAULT`）
- 创建：`internal/adapter/outbound/collector/agydb/sqlite_reader.go`（100B DB 头校验、`pageSize==1→65536`、`U=pageSize-reserved >= 480`、`cellContentOffset==0→65536`、1–9 字节大端 varint、3 条本地/overflow 载荷分支与防环、流式 `ScanDatabase` 强类型投影 `GenMetadataRow`/`StepRow`、4 次防撕裂重试与 `ctx`/预算检查）
- 测试：`internal/adapter/outbound/collector/agydb/sqlite_reader_test.go`（创建，含受控活跃 `sqlite3` 连接差分测试、recycled WAL/缩容复活/缺失默认值/4 种主键/页边界与 `FuzzSQLiteWALReader`）

**接口**：
- 消费：无
- 产出：
  - `func paths.AgyCLIConfigDir(env map[string]string) string`
  - `type agydb.DBVersionIdentity struct { ... }`（含 `Tag`, `SchemaCookie`, `MaxCommittedFrame`, `CommittedDBPages`, `LastCommitChecksumS0`, `LastCommitChecksumS1`, `JournalClean`）
  - `type agydb.GenMetadataRow struct { Idx int64; Data []byte; Oversized bool; LeafPage uint32; OverflowPages []uint32 }`
  - `type agydb.StepRow struct { Idx, StepType, Status int64; Payload []byte; Oversized bool }`
  - `type agydb.ScanOptions struct { MaxBytes int64; MaxPages int; MaxRows int; MinGenIdx int64; ReadGenRows bool; ReadSteps bool; MidReadHook func(attempt int) }`
  - `type agydb.ScanSummary struct { Identity DBVersionIdentity; MainDBSnap string; WALModifiedPages []uint32; PhysicalGenCount, MinGenIdx, MaxGenIdx int64; PagesRead int }`
  - `func agydb.FastChangeSignature(convRoot, convID string) string`
  - `func agydb.ReadFileVersionTag(convRoot, convID string) (agydb.DBVersionIdentity, error)`
  - `func agydb.ScanDatabase(ctx context.Context, convRoot, convID string, opts agydb.ScanOptions, onGen func(agydb.GenMetadataRow) error, onStep func(agydb.StepRow) error) (*agydb.ScanSummary, error)`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/outbound/collector/agydb/sqlite_reader_test.go` 编写：
  1. `TestSQLiteWALDiffLiveConnectionResetShrinkRecycleDefaultsAndPrimaryKeys`：保持受控活跃 `sqlite3` 连接（`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0`，避免关闭自动 checkpoint 删 WAL），分别独立测试：
     - (a) 多级 B-tree、Page 1 100B 位移、`reserved` 字节、9 字节大端 varint、3 条本地/overflow 分支（`P<=X`, `P>X && K<=X`, `P>X && K>X`）与 `>64 KiB` 多页 BLOB、`pageSize=65536` 与 `cellContentOffset=0` 边界；
     - (b) 独立测试有效未提交尾帧（`dbSize==0`）、旧 salt 残留尾帧、校验和损坏帧、`0x377f0682` 与 `0x377f0683` 双端序校验和，以及**物理大小与物理尾字节均不变的 recycled WAL 内部页复写**；
     - (c) 事务缩容后再增长（确认旧页不复活）及仅在 WAL 中建表初始化 Page 1；
     - (d) `ALTER TABLE steps ADD COLUMN status INTEGER DEFAULT 3` 缺失尾列返回 `3`（非 `NULL`）；
     - (e) 全部 4 种主键（`INTEGER PRIMARY KEY`、`INT PRIMARY KEY`、`INTEGER PRIMARY KEY DESC`、`INTEGER, PRIMARY KEY(idx DESC)`）与重排列顺序，逐字节对照真实 `sqlite3` 输出；
     - 严格在生产 `ScanDatabase` 执行前后校验目录文件列表与 mtime/inode 零变更、`/tmp` 零副本；
  2. `TestSQLiteReaderFailClosedContainmentJournalBudgetAndCancel`：测试叶符号链接、祖先目录符号链接逃逸、目录替换、`WITHOUT ROWID`/生成列/非常量默认值、非空 `-journal`（含首次读与缓存复用前出现 `-journal` 导致 `FastChangeSignature`/`ReadFileVersionTag` 拒读）、恶意内部页环路、4 次并发撕裂重试、`ctx` 取消立即停止扫描、及超 `16 MiB` BLOB 分配前跳过；
  3. `FuzzSQLiteWALReader`：基于合法 DB+WAL 字节切片构造内存页源 Fuzz，确认任意畸形/截断/环路输入零 panic 与零失控分配。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb -run TestSQLite`
  预期：编译/断言失败。

- [ ] **步骤 3：最小实现**

  按文件列表实现 `paths.AgyCLIConfigDir`、`open_pinned.go`、`version_tag.go`、`wal.go`、`ddl.go`、`sqlite_reader.go`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/storage/paths && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部单测、真 `sqlite3` 差分测试与 Fuzz 种子通过，AST 守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T03): add pinned-root zero-mutation pure-Go SQLite3 B-tree and WAL streaming reader"`

红转绿记录：

---

### 任务 4：Agy Protobuf 流式解码器、独立二进制夹具、`agydb` 采集器、锁控连续缓存与 `managedCacheBuckets`

**交付与验证**：基于 `encoding/binary.Uvarint` 实现完整规范的零依赖 Protobuf 线格式解码器（校验字段号 `1..(1<<29-1)`、fixed32/64、checked `uint64→int64`、重复标量 last-wins、重复内嵌消息合并、有符号 `Duration` 校验、`<= 32` 递归深度、拒绝 wire type `3/4`），使用独立预置脱敏二进制夹具（`testdata/`，参考 `agy-hud@399a32189b`，非自循环构造）验证解码；实现严格符合 `internal/port/outbound.go` 全部 5 接口的 `agydb.Collector`（含跳过损坏最大尾行向前退回最近可用行、`CHECKPOINT` 由后续完成 `PLANNER` 步或更高 `stepIdx` 独立清除、`canceled` 行排除出 `CurrentTokSec`/TTFT/均值/Reasoning、`RetryInfo` 仅隔离吞吐、Orchestrator 切出检测、受管 `FileCache` `"agydb"` 锁控基线发布与可证明连续性重算缓存、以及 `file_cache.go` + `paths/sweeper.go` 锁控剪枝白名单同步）。对应 Spec **ADDED Requirement 3** 及其全部 Scenarios。

**文件**：
- 修改：`internal/port/outbound.go`（新增可选接口 `ChangeSignatureCollector` 与 `DomainKeyCollector`：`type ChangeSignatureCollector interface { ChangeSignature(input hud.CanonicalState) string }`、`type DomainKeyCollector interface { DomainKey(input hud.CanonicalState) string }`）
- 修改：`internal/adapter/outbound/storage/cache/file_cache.go`（`managedCacheBuckets` 加入 `"agydb"`，且 `PruneOlderThan` 锁内身份+过期复验由 `bucket == "transcript"` 扩展为 `bucket == "transcript" || bucket == "agydb"`）
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`（`managedCacheBuckets` 同步加入 `"agydb"`）
- 创建：`internal/adapter/outbound/collector/agydb/proto_decoder.go`（完整 wire 校验解码器：`DecodeGenMetadataBlob`、`DecodeTokenBreakdown`、`DecodeCheckpointPayloadBytes`）
- 创建：`internal/adapter/outbound/collector/agydb/testdata/`（附 `README.md` 标明对齐 `ifelseboyxx/agy-hud@399a32189b` 与 Agy `v1.5.15–v1.5.30+` 及独立构造说明，预置非自循环独立生成的脱敏二进制 Protobuf 夹具与黄金期望向量，涵盖 normal、Orchestrator、MCP child split、isBurst、isTailFlush、RetryInfo、canceled、checkpoint `30.5`+`30.30.1`+`30.31.1`）
- 创建：`internal/adapter/outbound/collector/agydb/collector.go`（`Collector` 完整实现 `Collector` / `StatusCollector` / `CacheScopedCollector` / `ChangeSignatureCollector` / `DomainKeyCollector` 及编译期接口断言；`WithCacheStore` 完整保留配置与状态；经 `LockedCacheStore.WithEntryLock("agydb", key, ...)` 基线校验防并发旧写覆盖；`agydbCacheState` 记录 `MainDBSnap` + `HistoricalPages` 与 WAL `pageOverlay` 不相交证明 + 尾行替换重算，遇主库变更或历史页被 WAL 原位改写自动有界全扫；零摘要/原始错误落盘）
- 测试：`internal/adapter/outbound/collector/agydb/collector_test.go`（创建，含 `FuzzProtoDecoder`）、`internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`（补充 `"agydb"` 剪枝锁交错回归）

**接口**：
- 消费：
  - T02: `hud.{AgyDBTelemetry, ContextTokenBreakdown, OrchestratorContextInfo, SpeedInfo}`
  - T03: `paths.AgyCLIConfigDir`, `agydb.{ScanDatabase, ReadFileVersionTag, FastChangeSignature}`
- 产出：
  - `port.ChangeSignatureCollector`, `port.DomainKeyCollector`
  - `func agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`
  - `func (c *Collector) Name() string`（`"agydb"`）
  - `func (c *Collector) RequiredBy() []string`（`[]string{"context", "speed", "tokens", "cache"}`）
  - `func (c *Collector) Collect(ctx context.Context, state *hud.CanonicalState) error`
  - `func (c *Collector) CollectWithStatus(ctx context.Context, state *hud.CanonicalState) (port.CollectStatus, error)`
  - `func (c *Collector) WithCacheStore(store port.CacheStore) port.Collector`
  - `func (c *Collector) ChangeSignature(input hud.CanonicalState) string`
  - `func (c *Collector) DomainKey(input hud.CanonicalState) string`

- [ ] **步骤 1：写失败测试**

  1. `internal/adapter/outbound/collector/agydb/collector_test.go`：
     - `TestAgyDBCollectorIndependentFixturesOrchestratorBreakdownAndTailSkip`：加载 `testdata/` 独立二进制夹具写入真实 `sqlite3` DB，断言 `PlannerLimit==512_000, ExecutorLimit==480_000, CtxUsed==200_000, ProviderInputTokens==225_000, CumulativeReasoning==500, TokenBreakdown.Tools==18_000, TokenBreakdown.MCP==12_000, Speed.TTFTMs==800 ("measured"), Speed.CurrentTokSec==300 ("measured")`；追加超 `16 MiB` 或空 `ChatModel` 的更大 `idx` 尾行，断言正确回退至最近可用尾行；
     - `TestAgyDBCollectorCheckpointSumClearAndIncrementalEquivalence`：验证 `30.5`(6,000B) + `30.30.1`(2,000B) + `30.31.1`(1,000B) = 9,000B → `SummaryEstimate == 3000`；验证**仅在 `steps` 追加完成 `PLANNER` 步**（无新 `gen_metadata`）即清除 `CompactionActive == false`，且取消态 `CHECKPOINT` 被忽略；验证未改 DB 命中缓存（`PagesRead == 0`）、缓存 JSON 零摘要/错误明文；验证**不变行数原位改写**（删 row 1 + 插 row 4）、尾行原位修改、行数减少与并发旧写竞态下增量与全新全扫结果逐字段一致；
     - `TestAgyDBCollectorBurstTailFlushRetryQuarantineAndCanceledExclusion`：验证 `isBurst`、`isTailFlush`、`RetryInfo` 双非零重试（仅隔离吞吐、保留上下文与 TTFT）、`canceled` 尾行不进入 `CurrentTokSec`/TTFT/`SessionAvgTokSec`/`CumulativeReasoning`（全取消时 `AgyDB.Speed == nil`）；验证 `ReadOnlyCacheStore` 零写盘与 `WithCacheStore` 保留 env 选项；
     - `FuzzProtoDecoder`：覆盖非法字段号 0/越界、截断 fixed32/64、重复消息合并、非法负/超界 `Duration`、深嵌套与恶意长度零 panic。
  2. `internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`：新增 `TestFileCachePruneAgyDBHoldsEntryLock` 验证 `"agydb"` 剪枝持条目锁并复验身份与过期时间。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCollector && go test -race -v ./internal/adapter/outbound/storage/cache -run TestFileCachePruneAgyDB`
  预期：编译/断言失败。

- [ ] **步骤 3：最小实现**

  完成 `port` 可选接口、`file_cache.go`/`sweeper.go` `"agydb"` 注册与锁控剪枝、`testdata/` 独立夹具、`proto_decoder.go` 与 `collector.go`（含全部 5 个编译期接口断言）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T04): add Agy protobuf decoder, independent fixtures, agydb collector, locked continuous cache, and managed bucket"`

红转绿记录：

---

### 任务 5：四宿主 Normalizer、Codex Rollout 压缩/去重/v3 保 `SourceGen` 与 Pi 信任/去双算/Daemon 6 键白名单

**交付与验证**：升级四宿主原生输入与协议边界：(1) 全宿主保留原始 `HostUsedPct`/`HasHostUsedPct`/`HasHostUsed`，严禁 `!hasUsed` 时通过 `used_percentage × limit` 反推 `used`；(2) Claude 独立于 stdin effort 读取 `SettingsCache` 的 `autoCompactWindow`/`modelSettings`（`NormalizeDiskless` 跳过）、钳制正 `CLAUDE_CODE_AUTO_COMPACT_WINDOW < 100k → 100k`、校验 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE ∈ [1,100]`、将全 0 `current_usage` 视同 `null`，并在显式 `0%` 或 `compact_boundary` 时阻断旧 transcript 回填（保留正常无边界回填）；(3) Pi 两端同步放行 `PI_CODING_AGENT_DIR`（`adapters/pi/client.ts` 与 `daemon/server.go`），按精确 `provider/id` 与信任边界读取 `compaction` 配置（未获项目信任标志时仅读全局），在 `adapters/pi/state.ts` 修复 `cacheWrite1h` 重复计入 `cacheWrite5m`、补齐无 `totalTokens` 时的缓存和、切模型 `getContextUsage()` 返 `undefined`/抛错时清空旧上下文、透传 `entry.message.usage.reasoning → usage.reasoning_tokens`；(4) Codex 新增 `ConfigCache` 读取 `config.toml` 顶层与活动 `[profiles.<profile>]`、`codex_speed.go` 使用独立 `AppliedReasoning`/`AuthoritativeReasoning` 水位去重混合 rollout 推理 Token、切模型清除旧上下文、压缩后识别 `last_token_usage.total_tokens` 写独立 `RolloutContext*` 字段、新增 `TelemetryFieldsVersion` 在不推进 `SourceGen` 前提下校准旧 v3 游标；(5) Agy Normalizer 保留 `ConversationID`、原始 `HostUsedPct` 与 `AGY_CLI_AUTO_COMPACT_OVERRIDE`，并在 `transcript/agy.go` 与 `storage/settings/json_settings.go` 共用 `paths.AgyCLIConfigDir(env)`；(6) 统一 `cursor.go` 保留仅缓存写（`CacheRead == 0 && CacheWrite > 0`）与相干 Layer 1 `UncachedInput`/`Total`。对应 Spec **MODIFIED Requirement 1**（四宿主输入、Rollout、Pi 适配器与 Daemon 白名单部分）。

**文件**：
- 修改：`internal/adapter/outbound/host/claude/effort_settings.go` & `internal/adapter/outbound/host/claude/normalizer.go`（独立于 effort 读取 `autoCompactWindow`、`HostContextHints`、全 0 `current_usage` 判未知、禁反推 `used`、相干 `UncachedInput`）
- 修改：`internal/adapter/outbound/collector/transcript/cursor.go`、`agy.go`、`codex_speed.go`、`collector.go`（保护显式宿主 `0%` 不被旧 transcript 覆盖、独立 `RolloutContext*` 回填、`codex_speed.go` 推理去重水位+切模型清上下文+压缩 `Estimated=true`、`TelemetryFieldsVersion` 零 `SourceGen` 增量校准、保留 `CacheWrite > 0` 仅写缓存与相干 `Total`、`agy.go` 改调 `paths.AgyCLIConfigDir`）
- 修改：`internal/adapter/outbound/storage/settings/json_settings.go`（Agy 路径改调共享 `paths.AgyCLIConfigDir`）
- 修改：`adapters/pi/client.ts`（`DISPLAY_ENV_ALLOWLIST` 加 `"PI_CODING_AGENT_DIR"`）& `adapters/pi/state.ts`（修 `cacheWrite1h` 去双算、补缺 `totalTokens` 缓存和、切模型 `getContextUsage()` 失败清空旧上下文、透传 `usage.reasoning_tokens` 与可选项目信任标志）
- 修改：`internal/adapter/inbound/daemon/server.go`（`allowedDaemonEnvKeys` 加 `"PI_CODING_AGENT_DIR"`）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（`SettingsCompactionCache` 精确 `provider/id` 键与非负安全整数、默认仅读受信任全局设置、`NormalizeDiskless` 跳过、禁反推 `used`、解 `reasoning_tokens`/`reasoning` 与 `UncachedInput`）
- 修改：`internal/adapter/outbound/host/codex/normalizer.go`（`ConfigCache` 读 `config.toml` 顶层与 `[profiles.<profile>]`、标 `CodexWindowIsUsable`、禁反推 `used`、相干 `UncachedInput`）
- 修改：`internal/adapter/outbound/host/agy/normalizer.go`（保留 `ConversationID`、原始 `HostUsedPct`、`AGY_CLI_AUTO_COMPACT_OVERRIDE` 与相干 `UncachedInput`）
- 测试：更新/新增 `internal/adapter/outbound/host/{agy,claude,pi,codex}/normalizer_test.go`、`internal/adapter/outbound/collector/transcript/{context_accuracy_test,phase2_transcript_test}.go`、`internal/adapter/outbound/storage/settings/` 测试、`internal/adapter/inbound/daemon/server_test.go`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`

**接口**：
- 消费：T02 `hud.{MetricRatio, TokenStats, HostContextHints, WorkspaceInfo}`、T03 `paths.AgyCLIConfigDir`
- 产出：四宿主 `Normalizer` 完整输出原始 `HostUsedPct` + `HostContextHints` + 相干 Layer 1 `TokenStats`；`transcript.Collector` 输出独立 `RolloutContext*`、去重 `Reasoning` 与保 `SourceGen` 的 v3 游标校准；Daemon 6 键白名单与修复后的 Pi TS 扩展。

- [ ] **步骤 1：写失败测试**

  1. Claude (`host/claude/` + `transcript/context_accuracy_test.go`)：stdin 已带 `effort="high"` 时仍读取 `settings.json` `autoCompactWindow`；正值 `<100k` 钳至 `100k`；`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` 校验 `1..100`；全 0 `current_usage` 判 `UsedUnknown=true`；`current_usage==null && used_percentage==50` 不反推 `used`；`current_usage==null && used_percentage==0` 阻断旧 150k transcript 回填；
  2. Pi (`host/pi/` + `daemon/` + `adapters/pi/__tests__/phase2_telemetry_branch.test.ts`)：精确 `provider/id` 匹配（裸 `modelID` 忽略）、未信任项目配置被忽略、显式 `reserveTokens=0`、`cacheWrite=1000 & cacheWrite1h=600` 得 `cacheWrite5m=400, cacheWrite1h=600, CacheWrite=1000, Total=2900`（无双算）、`usage.reasoning=200` 透传 `reasoning_tokens=200`、切模型 `getContextUsage()` 返 `undefined` 清空旧上下文、Daemon 6 键白名单透传 `PI_CODING_AGENT_DIR` 且拦截 API Key；
  3. Codex (`host/codex/` + `transcript/{context_accuracy_test,phase2_transcript_test}.go`)：`config.toml` `[profiles.work]` 解析；`!hasUsed && hasPct` 不反推 `used`；`testdata/codex_rollout_hybrid.jsonl` 全量/增量/逆序断言 `Reasoning == 200`（不双算）；旧 v3 游标在 `cost.enabled=true/false` 升级补齐新遥测且 `SourceGen` 不推进；`turn_context` 切模型清旧上下文；压缩后 `last_token_usage.total_tokens=42_000` 写 `RolloutContextUsed=42_000, RolloutContextEstimated=true`，下轮实测清除 `Estimated`；仅缓存写（`CacheRead==0, CacheWrite>0`）不丢失；
  4. Agy (`host/agy/` + `storage/settings/`)：`session_id != conversation_id` 时两者完整保留；保留 `HostUsedPct` 与 `AgyOverrideRaw`；`GEMINI_CLI_HOME` 在 `agy`、`transcript` 与 `settings` 三处一致。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/host/... ./internal/adapter/outbound/collector/transcript ./internal/adapter/inbound/daemon && node --test adapters/pi/__tests__/phase2_telemetry_branch.test.ts`
  预期：新增断言失败（含 Pi `cacheWrite1h` 当前返回 `1600`、Codex 压缩归零/推理重复、Claude 跳过 `settings.json` 与反推 `used`、Daemon 丢弃 `PI_CODING_AGENT_DIR`）。

- [ ] **步骤 3：最小实现**

  按文件列表完成四宿主 Normalizer、Rollout、Pi 扩展、Daemon 6 键白名单与共享 `paths.AgyCLIConfigDir`（同步更新受“禁反推 `used`”直接影响的旧单测如 `codex/normalizer_test.go:166`、`claude/normalizer_test.go:122`、`agy/v2_normalizer_test.go`）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/host/... ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/daemon && node --test adapters/pi/__tests__/*.test.ts && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T05): upgrade four-host normalizers, Codex rollout/v3 calibration, Pi cacheWrite1h/trust/reasoning, and Daemon 6-key allowlist"`

红转绿记录：

---

### 任务 6：应用层端到端编排：`EvaluateTelemetryReadOnly`、SWR 会话隔离/WAL 穿透、中途撤权、IPC 门控、`RenderFallback`/`PreviewService` 与 `SessionSnapshot` 锁存脱敏

**交付与验证**：打通全应用层端到端渲染、预览与持久化闭环：(1) `EvaluateTelemetryReadOnly` 解除 `s.costResolver != nil` 门控，使用共享 `hud.ResolvePhysicalContextWindow`（无 `CostResolver` 时仍完整支持 `pricing.overrides.<m>.contextWindow`）+ `hud.ReconcileContextBudget`，顺序无关合并 `agydb`/Hook/`transcript`（`AgyDB.Speed` 有效时跳过 Hook 覆盖，无有效样本或禁读时回退 Hook；相干合并 Layer 1 `Tokens` 保留 `UncachedInput`/`Reasoning`/`CacheWrite`；`Compactions` 取 `max`）；(2) 移除评估后 `applyContextWindowFallback(&state)` 防破坏 `stdin_pct_only`/`degraded`；(3) `RenderService` 以 `ResolveEffectiveAgyLocalDb` 驱动采集门控、IPC 非默认 `ConfigPath` 强制禁读、采集后有界重载配置在撤权或失败时清空 `state.AgyDB` 并取消延迟 SWR/暂存提交、Codex `Used==0` 触发 rollout 补采覆盖 stdin `0`、保持既有 Claude 窄屏 `minimal` 与含 stdin effort 宽屏 `minimal` 零 transcript；(4) `RenderFallback` 与 `PreviewService`（含 CLI `preview` 与 Studio 预览）接入 `ReconcileContextBudget`；(5) `SWRCoordinator` 通过 `DomainKeyCollector` 按 `(convRoot, convId)` 隔离 `"agydb"` 域、不替换 `TranscriptPath`、通过 `ChangeSignatureCollector` 贯穿初查/穿透/等待追赶/后台刷新并仅发布验证扫描绑定的 `ScanChangeSig`（`PrepareRender` 放弃时零发布）；(6) `port.SessionSnapshot` 与 `session_snapshot.go` 持久化非放宽锁存（`AgyLocalDbDenied`, `ExplicitConfigUsed`, `WorkspaceConfigMayApply`）与脱敏 `ContextDiagnostics`/`ContextSourceEvidence`；(7) `cli/root.go` 在正常/长驻/Inspect 组合根挂载 `agydb.NewCollector`。对应 Spec **ADDED Requirements 1–4** 与 **MODIFIED Requirement 1** 端到端集成部分。

**文件**：
- 修改：`internal/port/outbound.go`（`SessionSnapshot` 增加 `AgyLocalDbDenied`, `ExplicitConfigUsed`, `WorkspaceConfigMayApply`）
- 修改：`internal/app/telemetry_eval.go`（两段式求值、无 `CostResolver` 走 `ResolvePhysicalContextWindow` + `ReconcileContextBudget`、顺序无关合并 `AgyDB`/Hook/`transcript` 与相干 Layer 1 `Tokens`）
- 修改：`internal/app/render_service.go`（传递权威 `agyLocalDbAllowed`、IPC 门控、中途重载撤权与延迟任务清理、移除后置 `applyContextWindowFallback`、`BypassStaleOnChange` 对 `"agydb"` 开启、`shouldConditionallyRunTranscript` 覆盖 Codex `Used==0`、`mergeCollectorResult` 相干合并 `RolloutContext*`/`AgyDB`/`Tokens`、`RenderFallback` 调共享纯函数、写入 `SessionSnapshot` 隐私锁存）
- 修改：`internal/app/swr_coordinator.go`（`swrFreshTTLForDomain("agydb")=1s`、消费 `DomainKeyCollector` 与 `ChangeSignatureCollector`、全生命周期 WAL 穿透与 `ScanChangeSig` 发布、`cloneCanonicalState` 深拷贝新字段）
- 修改：`internal/app/preview_service.go` & `internal/adapter/inbound/tui/{preview_dock.go,motion.go}`（为合成预览样例提供确定性原始上下文证据并经 `ReconcileContextBudget` 投影，保持零写盘）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（`cloneSessionSnapshot` 与 `cloneAndRedactSessionSnapshot` 深拷贝并脱敏 `ContextDiagnostics` 与 `ContextSourceEvidence` 全部字符串字段，保隐私锁存字段）
- 修改：`internal/adapter/inbound/cli/root.go`（`buildRenderPipeline` 与 `InspectService` 只读采集器挂载 `agydb.NewCollector`）
- 测试：`internal/app/agydb_integration_test.go`（创建：并行顺序无关、同 CWD 多会话 SWR 隔离、WAL 追加穿透、`PrepareRender` 放弃零 SWR 发布、中途重载撤权/失败 via `SetTestAfterCollectHook`、Daemon IPC 非默认 `ConfigPath` 禁读、全取消 DB 回退 Hook、禁读零 I/O）、`internal/app/context_accuracy_test.go`（迁移并保留旧物理窗口断言至 `budgetMode="physical"`，新增默认 `autoCompact`、Codex `used_tokens=0` 压缩覆盖、4 宿主 `pricing.overrides`、Claude `minimal` 窄屏与含 effort 宽屏零 transcript、以及 `RenderFallback` 冷降级断言）、`internal/app/{v2_render_activity_quota_test,cost_and_quota_capabilities_test,preview_draft_and_inspect_test}.go`（同步物理/默认双模式与 `PreviewService` 双模式验证）、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`（验证锁存与 `ContextDiagnostics` 脱敏持久化）

**接口**：
- 消费：T01 `ResolveEffectiveAgyLocalDb`/`ContextBudgetMode`、T02 `ResolvePhysicalContextWindow`/`ReconcileContextBudget`、T04 `agydb.NewCollector`/`ChangeSignatureCollector`/`DomainKeyCollector`、T05 四宿主输出
- 产出：完整端到端渲染/预览/SWR/快照管线与 `SessionSnapshot` 非放宽隐私锁存契约。

- [ ] **步骤 1：写失败测试**

  1. `internal/app/agydb_integration_test.go`：
     - `TestRenderServiceAgyDBOrderIndependenceDisabledZeroIOAndCanceledHookFallback`：并行两种完成顺序输出逐字节一致；`behavior.agyLocalDb=false` 断言 `agydb` 零调用并回退 Hook；`behavior.agyLocalDb=true` 全取消 DB 读库后回退 Hook；
     - `TestRenderServiceMidRenderConfigReloadRevokesAgyDBAndIPCDeniesUntrustedConfig`：通过 `SetTestAfterCollectHook` 测试 `true → false` 重载与损坏重载均清空 `state.AgyDB` 且取消延迟刷新/暂存；测试 Daemon IPC 传入非默认 `ConfigPath` 强制禁读 DB 且设置 `snap.AgyLocalDbDenied = true, snap.ExplicitConfigUsed = true`；
     - `TestSWRCoordinatorAgyDBSessionIsolationWALBypassAndAbandonedPrepareRender`：同 CWD 并发 `conv-A`/`conv-B` 互不串用；仅追加 `-wal`（`.db` mtime 不变）穿透陈旧缓存；扫描与发布之间再追加 `-wal` 不将旧扫描绑定到新签名；`PrepareRender` 放弃不向 SWR 发布；
  2. `internal/app/context_accuracy_test.go` & `preview_draft_and_inspect_test.go`：
     - `TestContextAccuracyFourHostsAutoCompactPhysicalAndOverrideMatrix`：覆盖 Agy 无 DB `61%` 纯 `%` 不被后置兜底破坏、Codex `258.4k` 不双扣 90% 与压缩 `used_tokens=0` 覆盖渲染 `~42k/360k`、Claude 1M `400k` 对账与 `minimal` 窄屏/含 effort 宽屏零 transcript（保留宽屏缺 effort 既有回填）、`TestContextWindowOverrideRecalculatesHostPercentage` 及 Agy/Pi/Codex 显式 `pricing.overrides`、冷 `RenderFallback` 诚实降级、以及 `PreviewService` 在 `autoCompact` 与 `physical` 下产出不同预期输出且零写盘；
  3. `internal/adapter/outbound/storage/cache/session_snapshot_test.go`：`TestSessionSnapshotPersistsPrivacyLatchesAndRedactsContextDiagnostics`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/app -run 'TestRenderServiceAgyDB|TestRenderServiceMidRenderConfigReload|TestSWRCoordinatorAgyDB|TestContextAccuracyFourHosts|TestContextWindowOverrideRecalculatesHostPercentage' && go test -race -v ./internal/adapter/outbound/storage/cache -run TestSessionSnapshotPersistsPrivacyLatches`
  预期：断言失败。

- [ ] **步骤 3：最小实现**

  按文件列表完成 `port/outbound.go`、`telemetry_eval.go`、`render_service.go`、`swr_coordinator.go`、`preview_service.go`、`tui/{preview_dock,motion}.go`、`session_snapshot.go`、`cli/root.go`，并按 TEST-01 清单分类迁移受新默认 `autoCompact` 影响的既有断言（保留旧物理用例显式设 `budgetMode="physical"` 并配对新增默认 `autoCompact` 断言）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/app ./internal/adapter/outbound/storage/cache ./internal/adapter/inbound/cli && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T06): wire four-host reconciliation, agydb SWR session isolation, reload/IPC gating, preview parity, and snapshot latches"`

红转绿记录：

---

### 任务 7：`agent-hud -p`（Inspect）非放宽隐私门控、无 env 双向重投影、实时覆盖旧估算、`--plain` 补齐与 5 语词典对齐

**交付与验证**：升级 `agent-hud -p` / `inspect` 全链路：(1) `InspectService` 在可信 host/CWD 与 `CWDDigest` 验签后、调用 `supplementState` 或任何 `ChangeSignature` 探测**之前**统一加载配置并执行非放宽隐私门控（`!snap.AgyLocalDbDenied && !snap.ExplicitConfigUsed && (!snap.WorkspaceConfigMayApply || cwdVerified) && ResolveEffectiveAgyLocalDb(...) == true`，否则零接触 `conversations/`）；(2) 基于快照 `ContextSourceEvidence` 在无原宿主环境变量的独立终端下支持 `autoCompact ↔ physical` 双向无损重投影，同时兼容无 `Evidence` 的历史旧快照；(3) 实时只读补采拿到最新真实 rollout 观测时自动替换快照中的旧非零估算（如 Codex `Estimated=true, Used=42_000 → Used=55_000, Estimated=false`）；(4) `InspectModel`（TUI）与 `FormatInspectPlain`（`--plain`）统一展示上下文预算对账（含 `CompactTriggerTokens`、Orchestrator 双角色、压缩态）、相干 Layer 1 `Tokens`（含 `uncached`、`cacheRead`、`cacheWrite`、`out`、`reasoning` 子集与命中率）、Layer 2 Agy 10 类精确 `TokenBreakdown`，并补齐 `--plain` 缺失的 `Tokens` 与 `MCP`；(5) `RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 与 `ContextSourceEvidence` 全部字符串字段；(6) 5 语词典（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）键集合完全一致。对应 Spec **ADDED Requirement 5** 及其 Scenario。

**文件**：
- 修改：`internal/app/inspect_service.go`（前置配置加载与非放宽隐私门控、禁止受限快照触发 `agydb` 采集与签名探测、基于 `ContextSourceEvidence` 的双向无损重投影与历史快照兼容、实时非估算 `RolloutContextUsed` 替换快照旧估算）
- 修改：`internal/app/inspect_redact.go`（`RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 及 `ContextSourceEvidence` 全部字符串字段）
- 修改：`internal/adapter/inbound/tui/inspect.go`（Card 1 Summary 与 `FormatInspectPlain` 展示上下文预算对账/触发阈值/Orchestrator/压缩态、相干 Layer 1 `Tokens`、Layer 2 `TokenBreakdown`；`FormatInspectPlain` 补齐 `Tokens` 与 `MCP`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（新增 Inspect 诊断/分项/MCP 文案键，5 语严格对齐）
- 测试：`internal/app/inspect_context_diagnostics_test.go`（创建）、`internal/adapter/inbound/tui/inspect_test.go`（新增 TUI 与 `--plain` 全字段渲染断言）、`internal/adapter/outbound/i18n/translator_test.go`（核验 5 语键一致）

**接口**：
- 消费：T01 `ResolveEffectiveAgyLocalDb`、T06 `SessionSnapshot` 隐私锁存/`ContextDiagnostics`/`ContextSourceEvidence`/`EvaluateTelemetryReadOnly`
- 产出：`agent-hud -p`（TUI / `--plain` / `--json`）完整上下文与分层遥测诊断视图、非放宽隐私保证、零写盘、全量脱敏与 5 语词典一致。

- [ ] **步骤 1：写失败测试**

  1. `internal/app/inspect_context_diagnostics_test.go`：
     - `TestInspectNonRelaxingPrivacyGatesExplicitConfigAndUnverifiedWorkspaceSnapshots`：分别构造 `--config` 显式配置快照（`ExplicitConfigUsed=true`）、CWD 脱敏且 HMAC 验签失败的工作区快照（`WorkspaceConfigMayApply=true`）与 `AgyLocalDbDenied=true` 快照，在全局默认 `agyLocalDb=true` 下执行 `Inspect`，断言 `agydb` 采集与 `ChangeSignature` 探测调用次数均为 `0` 且零写盘；
     - `TestInspectBidirectionalModeReprojectionWithoutEnvLiveCodexOverrideAndRedaction`：在无原宿主环境变量下，(a) 对含 `ContextSourceEvidence` 的 Agy（10 类 `TokenBreakdown` + Orchestrator + 敏感 `OverrideRaw="sk-ant-secret123456"`）与 Pi（自定义 `reserveTokens=30000`）快照分别以 `autoCompact` 与 `physical` 双向重投影，断言分母/百分比/诊断准确恢复且 `OverrideRaw` 已脱敏；(b) 对无 `Evidence` 的历史旧快照断言兼容不损毁；(c) 对记录了 Codex `Estimated=true, Used=42_000` 的快照在 rollout 新增真实 `input_tokens=55_000` 后直接执行 `Inspect`（无中间渲染），断言输出 `Used==55_000, Estimated==false`；
  2. `internal/adapter/inbound/tui/inspect_test.go`（`TestInspectTUIAndPlainRenderContextBudgetBreakdownTokensAndMCP`）：断言 TUI `InspectModel` 与 `FormatInspectPlain` 均完整渲染有效/物理对账、触发阈值、Orchestrator 双角色、压缩态、相干 Layer 1 `Tokens`（含 `uncached` 与 `reasoning` 子集）、Layer 2 Agy 10 类 `TokenBreakdown` 与 `MCP`；
  3. 跑 `internal/adapter/outbound/i18n/translator_test.go` 校验 5 语词典键完全一致。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/app -run 'TestInspectNonRelaxingPrivacyGates|TestInspectBidirectionalModeReprojection' && go test -race -v ./internal/adapter/inbound/tui -run TestInspectTUIAndPlainRenderContextBudgetBreakdownTokensAndMCP`
  预期：断言失败。

- [ ] **步骤 3：最小实现**

  按文件列表完成 `inspect_service.go`、`inspect_redact.go`、`tui/inspect.go` 及全部 5 个 locale JSON 文件的新增文案键。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/app -run TestInspect && go test -race -v ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，5 语键对齐测试绿，AST 架构守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T07): add non-relaxing inspect privacy gates, bidirectional mode reprojection, layered breakdown, plain parity, and 5-locale keys"`

红转绿记录：

---

## 执行记录
