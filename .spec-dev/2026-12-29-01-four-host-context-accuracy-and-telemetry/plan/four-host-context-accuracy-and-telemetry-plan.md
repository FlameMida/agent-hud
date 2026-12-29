# 四宿主上下文有效预算与只读本地遥测增强 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：面向 Agy、Claude Code、Pi、Codex CLI 四个宿主统一落地「有效自动压缩上限（默认）+ 可配物理窗口」上下文预算对账、零新增依赖的纯 Go Zero-Mutation 只读 SQLite3/WAL + Protobuf Agy 对话指标采集、四端压缩估算/诚实降级修复，以及 `agent-hud -p` 统一上下文诊断与分层 Token Breakdown 呈现。

**Spec**：`.spec-dev/2026-12-29-01-four-host-context-accuracy-and-telemetry/spec/four-host-context-accuracy-and-telemetry-design.md`

**非目标与全局约束**：
- **非目标**：不读取任何宿主的 OAuth/Cookie/Token/账户凭据；不引入本地 OTLP 监听端口或修改宿主 OTel 配置；不为 Claude Code 或 Pi 伪造压缩后估算或类目级 Breakdown；不扫描 Agy `conversation_summaries.db`；不改动 `#1 final-hud-v8` 既定行骨架/默认模块集合/状态栏无 TTFT 约束；不改动计费引擎 10 维双桶 `CostState` CAS、`SourceGen` 水位、账本 v2 因果 Outbox 或 `cost.enabled` 默认关闭契约。
- **硬约束**：
  - `CGO_ENABLED=0` 静态单二进制、**零新增 `go.mod` 第三方依赖**（`agydb` SQLite/WAL 与 Protobuf 解码仅使用 Go 标准库与既有 `golang.org/x/sys`）；
  - 严守 `internal/arch_test.go` 六边形单向边界（`internal/domain` 含 `_test.go` 零 IO/OS/net/adapter 导入；全 `internal/` 非测试包禁 `func init()`；`port`/`app` 禁导 `adapter`）；
  - 严守 `ADR-0013` 全局两层无环锁序（`L1a → L1b → L2 → L3`，`FileCache` 遵循 `L2 → 条纹锁 → 条目 .lock`，受管 bucket `"agydb"` 同步登记在 `file_cache.go` 与 `paths/sweeper.go`）；
  - 严守 `ADR-0014` Zero-Mutation 红线（打开 Agy DB 永不向宿主目录创建/修改 `-shm`/`-wal`/`-journal`，永不向 `/tmp` 拷贝整库；最多重试 4 次、上限 `128 MiB`、`200ms` 预算；单 Protobuf BLOB 上限 `16 MiB`、varint `<= 10` 字节、递归深度 `<= 32`）；
  - `render`/`hook` 恒返回退出码 `0` 且热路径零同步网络；5 语词典（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）键集合完全一致。

**架构与关键取舍**：
- **两段式解耦上下文求值**（见 Spec「关键决策 #5」）：先由 `cost.enabled`-解耦的 `ResolveContextWindow`（或无 `CostResolver` 时的 `DefaultContextWindow`）解析 `PhysicalLimit`，再由纯领域无 IO 函数 `hud.ReconcileContextBudget` 统一结合 `HostContextHints` 与 `AgyDBTelemetry` 投影最终 `state.Context` 与 `state.ContextDiagnostics`，并在 `RenderService`、`RenderFallback` 与 `InspectService` 全链路复用。
- **正交采集与顺序无关合并**（见 Spec「关键接口 #3」）：新增独立采集器 `agydb`（`RequiredBy: ["context", "speed", "tokens", "cache"]`，仅对 `hostID == "agy"` 且 `behavior.agyLocalDb == true` 生效），结果写入专用 `AgyDBTelemetry` 字段并在 `EvaluateTelemetryReadOnly` 中与 `transcript`/Hook 按固定优先级合并，彻底消除并行调度顺序竞态，且保持 Claude `minimal` 预设零 Transcript 扫描门控。
- **Daemon 环境白名单对称扩展**（见 `ADR-0014` 第 4 条）：`adapters/pi/client.ts` 与 `internal/adapter/inbound/daemon/server.go` 同步放行非敏感路径键 `PI_CODING_AGENT_DIR`（5 键 → 6 键），支撑共享 Daemon 下读取 Pi `compaction` 配置。

**界面定稿**：无（严格保留 `#1 final-hud-v8` 布局与模块，仅在既有 `ctx` 模块追加压缩估算 `~` 前缀、纯 `%` 降级与 `1M`/`2M` 格式化，并在既有 `agent-hud -p` TUI/`--plain` 视图中扩展诊断与分项输出）。

**测试命令**：
- **单个测试**：`go test -race -v ./<pkg> -run <TestName>`（Pi 侧：`node --test adapters/pi/__tests__/<file>.test.ts`）
- **快检**：`go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
- **受影响范围**：本计划新增或修改的 Go 测试包（`./internal/domain/config`、`./internal/domain/hud`、`./internal/domain/layout`、`./internal/adapter/outbound/collector/agydb`、`./internal/adapter/outbound/collector/transcript`、`./internal/adapter/outbound/host/...`、`./internal/adapter/outbound/storage/cache`、`./internal/adapter/outbound/storage/paths`、`./internal/adapter/outbound/i18n`、`./internal/adapter/inbound/daemon`、`./internal/adapter/inbound/cli`、`./internal/adapter/inbound/tui`、`./internal/app`）加上 `node --test adapters/pi/__tests__/*.test.ts`
- **全量**：`go test -race -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 配置契约 `context.budgetMode` / `behavior.agyLocalDb`、单调安全门控与 CLI/Schema | — | — | `config.ContextSpec`, `Profile.ContextBudgetMode() string`, `Profile.AgyLocalDbEnabled() bool`, `config.ResolveEffectiveAgyLocalDb(global, ws Profile, hostID string, loadErr error) bool` |
| T02 领域上下文诊断模型、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~` 格式化 | — | — | `hud.{ContextDiagnostics,ContextTokenBreakdown,OrchestratorContextInfo,HostContextHints,AgyDBTelemetry}`, `hud.ParseAgyAutoCompactOverride`, `hud.ReconcileContextBudget`, `layout.FormatCompactCount` (`1M`/`2M`), `layout.formatMetricEx` (`~`) |
| T03 零依赖纯 Go Zero-Mutation 只读 SQLite3 B-tree + WAL 解析器 | — | — | `agydb.ReadDatabase(dbPath, convRoot string, opts ReadOptions) (*DBSnapshot, error)`, `agydb.ReadFileVersionTag(dbPath string) (FileVersionTag, error)` |
| T04 Agy Protobuf 线格式解码器、`agydb` 采集器、`versionTag` 增量缓存与 `managedCacheBuckets` | T02, T03 | `hud.{AgyDBTelemetry,ContextTokenBreakdown,SpeedInfo}`, `agydb.{ReadDatabase,ReadFileVersionTag}` | `agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`, `port.ChangeSignatureCollector` (`ChangeSignature(hud.CanonicalState) string`), `managedCacheBuckets` 含 `"agydb"` |
| T05 四宿主 Normalizer、Codex Rollout 压缩估算与 Pi 适配/Daemon 6 键白名单 | T02 | `hud.{MetricRatio,TokenStats,HostContextHints}` | 四宿主 `Normalizer` 输出原始 `HostUsedPct` 与 `HostContextHints`、`codex_speed` 压缩 `~total_tokens`、`adapters/pi` 透传 `PI_CODING_AGENT_DIR` & `reasoning_tokens`、`daemon` 6 键 `allowedDaemonEnvKeys` |
| T06 应用层端到端编排：`EvaluateTelemetryReadOnly`、SWR WAL 穿透、`RenderFallback`、CLI 挂载与 `SessionSnapshot` 脱敏 | T01, T02, T04, T05 | T01 配置门控、T02 对账函数、T04 `agydb.Collector` & `ChangeSignatureCollector`、T05 四宿主输出 | `EvaluateTelemetryReadOnly` 顺序无关合并、`SWRCoordinator` `"agydb"` 双文件穿透、`SessionSnapshot` 持久化脱敏 `ContextDiagnostics`、`NewDefaultRunner` 挂载 `agydb` |
| T07 `agent-hud -p`（Inspect）全量诊断呈现、`--plain` 补齐、零写盘脱敏与 5 语词典对齐 | T01, T06 | T01 `ResolveEffectiveAgyLocalDb`, T06 `SessionSnapshot`/`EvaluateTelemetryReadOnly`/`ContextDiagnostics` | `InspectService` 前置配置门控与快照诊断保留、`InspectModel`/`FormatInspectPlain` 展示对账+Layer1/2 Breakdown+MCP、`RedactExternalDTO` 全字段脱敏、5 语词典键同步 |

---

### 任务 1：配置契约 `context.budgetMode` / `behavior.agyLocalDb`、单调安全门控与 CLI/Schema

**交付与验证**：端到端打通 `context.budgetMode`（默认 `"autoCompact"`，支持 `"physical"`，全局/工作区/`hostOverrides`）与 `behavior.agyLocalDb`（默认 `true`，全局/`hostOverrides`，工作区仅单调收紧并在试图放宽时记录 `config.SecurityWarning`，任何 `loadErr != nil` fail-closed 为 `false`），覆盖 JSON Schema、`ConfigService.Get` 默认展示、`config get/set/unset` 与 `config apply --patch-json/--patch-stdin`。对应 Spec **ADDED Requirement 1** 及 Scenario「配置读写、校验、工作区防放宽与配置损坏 Fail-Closed」。

**文件**：
- 修改：`internal/domain/config/profile.go`（新增 `ContextSpec`、`DefaultContextBudgetMode = "autoCompact"`、`BehaviorSpec.AgyLocalDb`、`Profile.Context`、`ContextBudgetMode()`、`AgyLocalDbEnabled()`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`、`MergeWorkspaceOverlay` 增加 `agyLocalDbDisabled` 单调收紧与 `blockedRelaxAgyLocalDbReason`、`ResolveForHost`、`CloneProfile`、`overlayProfileFields`）
- 修改：`internal/domain/config/network_policy.go`（新增纯函数 `ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool`，与 `ResolveEffectiveNetworkPolicy` 共享完全相同的 `loadErr != nil` fail-closed 契约）
- 修改：`internal/domain/config/validate.go` & `internal/domain/config/diff.go`（校验枚举/布尔、`ValidateAndCoerceSet`、`ValidateUnsetPath`、`isEmptyProfile`、`cleanupHostOverride`、`DiffProfiles`）
- 修改：`internal/app/config_service.go`（`Get` 补填默认 `context.budgetMode="autoCompact"` 与 `behavior.agyLocalDb="true"`）
- 修改：`internal/adapter/inbound/cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 注册 `context.budgetMode` 字符串与 `behavior.agyLocalDb` 布尔）
- 修改：`schemas/config.schema.json`（新增 `#/$defs/contextSpec`、`context` 属性及 `behaviorSpec.properties.agyLocalDb`）
- 测试：`internal/domain/config/context_budget_config_test.go`（创建）、`internal/adapter/inbound/cli/config_context_telemetry_cli_test.go`（创建）

**接口**：
- 消费：无
- 产出：
  - `type ContextSpec struct { BudgetMode string `json:"budgetMode,omitempty"` }`
  - `func (p Profile) ContextBudgetMode() string`（空值返 `"autoCompact"`）
  - `func (p Profile) AgyLocalDbEnabled() bool`（`nil` 返 `true`）
  - `func ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool`

- [ ] **步骤 1：写失败测试**

  在 `internal/domain/config/context_budget_config_test.go` 中按 Scenario 编写 `TestContextBudgetModeAndAgyLocalDbMonotonicAndFailClosed`：
  1. 断言默认 `Profile` 的 `ContextBudgetMode() == "autoCompact"`、`AgyLocalDbEnabled() == true`；
  2. 全局设 `behavior.agyLocalDb = false`、工作区设 `{"context":{"budgetMode":"physical"},"behavior":{"agyLocalDb":true}}`，调 `MergeWorkspaceOverlay` 断言生效 `ContextBudgetMode() == "physical"`、`AgyLocalDbEnabled() == false` 且返回包含 `behavior.agyLocalDb` 的 `config.SecurityWarning`；验证工作区从 `true → false` 收紧正常放行；验证 `hostOverrides.agy.behavior.agyLocalDb` 同样受全局单调约束；
  3. 传入 `ErrWorkspaceConfigInvalid`、`ErrConfigRecoveredFromUndo`、`os.ErrNotExist` 给 `ResolveEffectiveAgyLocalDb` 均断言返回 `false`；
  4. `ValidateAndCoerceSet` 断言 `context.budgetMode=physical/autoCompact`、`hostOverrides.claude.context.budgetMode=physical`、`behavior.agyLocalDb=false/true` 成功，`context.budgetMode=invalid` 与 `behavior.agyLocalDb=maybe` 返回错误；`ValidateUnsetPath` 接受合法路径。
  在 `internal/adapter/inbound/cli/config_context_telemetry_cli_test.go` 编写 `TestCLIConfigContextBudgetModeAndAgyLocalDbRoundTrip`：验证默认 `config get context.budgetMode` 输出 `"autoCompact"`、`config get behavior.agyLocalDb` 输出 `"true"`；`config set/unset` 与 `config apply --patch-json`/`--patch-stdin --json` 往返持久化并拒绝非法值（非零退出码）。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/domain/config -run TestContextBudgetModeAndAgyLocalDbMonotonicAndFailClosed`
  预期：编译/断言失败（`ContextBudgetMode`、`AgyLocalDbEnabled`、`ResolveEffectiveAgyLocalDb` 不存在）。

- [ ] **步骤 3：最小实现**

  按文件列表完成 `ContextSpec`、`BehaviorSpec.AgyLocalDb`、`MergeWorkspaceOverlay` 单调收紧与 `config.SecurityWarning`、`ResolveEffectiveAgyLocalDb`、`ValidateProfile`/`ValidateAndCoerceSet`/`ValidateUnsetPath`/`DiffProfiles`、`ConfigService.Get` 默认值补填、`classifyConfigFieldKind` 注册及 `schemas/config.schema.json` 同步更新（确保 `isEmptyProfile` 保留显式 `false`）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/domain/config -run TestContextBudgetModeAndAgyLocalDbMonotonicAndFailClosed && go test -race -v ./internal/adapter/inbound/cli -run TestCLIConfigContextBudgetModeAndAgyLocalDbRoundTrip && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，AST 架构守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T01): add context.budgetMode and monotonic behavior.agyLocalDb config contract"`

红转绿记录：

---

### 任务 2：领域上下文诊断模型、`ParseAgyAutoCompactOverride`、`ReconcileContextBudget` 与布局 `1M`/`2M` + `~` 格式化

**交付与验证**：落地四宿主共享的无 IO 领域模型、精确 `math/big.Int` `AGY_CLI_AUTO_COMPACT_OVERRIDE` 解析器、四宿主全规则 `ReconcileContextBudget` 状态机（含 `pricing.overrides.<m>.contextWindow` 交互、Agy 6 步对账、Claude `400K`/`1M` 对账与 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`、Pi `reserveTokens`、Codex 90% 钳制），以及 `FormatCompactCount` `1_048_576 → 1M` / `2_097_152 → 2M` 与 `formatMetricEx` 估算态 `~` 前缀渲染（宽/窄/极窄视口 0 超宽）。对应 Spec **ADDED Requirement 4**、**MODIFIED Requirement 1**（领域对账部分）与 **MODIFIED Requirement 2**。

**文件**：
- 修改：`internal/domain/hud/state.go`（扩展 `MetricRatio.{Estimated, HostUsedPct, HasHostUsedPct, HasHostUsed}`、`TokenStats.{UncachedInput, Reasoning}`、`CanonicalState.{ContextDiagnostics, HostContextHints, AgyDB}` 及深拷贝助手）
- 创建：`internal/domain/hud/context_budget.go`（`OrchestratorContextInfo`、`ContextTokenBreakdown`、`ContextDiagnostics`、`HostContextHints`、`AgyDBTelemetry`、`ContextReconcileInput`、`ParseAgyAutoCompactOverride`、`CanonicalModelFamily`、`ReconcileContextBudget`）
- 修改：`internal/domain/layout/metric.go`（`FormatCompactCount` 精确映射 `1_048_576 → "1M"` 与 `2_097_152 → "2M"`；`formatMetricEx` 在 `m.Estimated && !unknownState` 时为百分比和分数分子添加 `"~"` 前缀）
- 测试：`internal/domain/hud/context_budget_test.go`（创建）、`internal/domain/layout/metric_test.go`（新增 `1M`/`2M` 与 `~` 宽/窄/极窄零超宽测试）

**接口**：
- 消费：无
- 产出：
  - `hud.ContextDiagnostics`, `hud.ContextTokenBreakdown`, `hud.OrchestratorContextInfo`, `hud.HostContextHints`, `hud.AgyDBTelemetry`, `hud.ContextReconcileInput`
  - `func hud.ParseAgyAutoCompactOverride(raw string, nominalWindow int64) (tokens int64, normalizedLabel string, ok bool)`
  - `func hud.CanonicalModelFamily(raw string) string`
  - `func hud.ReconcileContextBudget(in ContextReconcileInput) (MetricRatio, ContextDiagnostics)`
  - `layout.FormatCompactCount` 与 `layout.formatMetricEx` 对 `MetricRatio.Estimated` 的渲染语义

- [ ] **步骤 1：写失败测试**

  在 `internal/domain/hud/context_budget_test.go` 编写：
  1. `TestParseAgyAutoCompactOverrideExactBigIntAndRejectOutOfRange`：输入 `nominal=1_048_576`，验证 `"75.5%" → (791_674, "75.5%", true)`、`"0.5m" → (500_000, "0.5M", true)`、`" 800K " → (800_000, "800K", true)`、`"700000" → (700_000, "700000", true)`；验证 `"105%"`、`"2000000"`、`"0%"`、`"100.1%"`、`"80%\n"`、长度 33 字符串及 `nominal=0` 时 `"80%"` 均返 `ok=false`；
  2. `TestReconcileContextBudgetAgySixStepStateMachine`：覆盖 `agyLocalDb=false` 无 override（`61%` 纯 `%` `stdin_pct_only`、`PhysicalLimit=1M`）、无 DB 有 override `"800K"`（`25% 200k/800k`）、冷启动 `genCount==0`、非 Orchestrator 切模型 `gemini-4 → claude-opus`（纯 `22%`）、`ctxMax > nominal`、Orchestrator 双角色 `min(512k, 480k)=480k`、压缩估算有/无 `ctxMax`（`compacted_estimated` vs `compacted_unknown` 隐藏陈旧 `%`）、`/resume` override 采纳（含老主机保护）与 override-lift 失配降级、以及 `physical` 模式；
  3. `TestReconcileContextBudgetClaudePiCodexAndOverridePrecedence`：覆盖 Claude 1M 默认 `400K` 对账（`320k/80% → 400k`）、物理模式（`32% 320k/1M`）、未知 `--autocompact 600K` 失配（纯 `53%`）、`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE="50"`（1M 基准得 `500K` 对齐 `64%`）、显式 `pricing.overrides.*.contextWindow=1M`（无 Claude 覆写得 `10% 100k/1M`）、`current_usage=null, used_percentage=0` 与全 `null`；Pi `reserveTokens=16384`/`30000`/`0`/`enabled=false`/压缩后 `?`；Codex `min(380k, 90%*400k)=360k`、`250k` 保持、压缩 `Estimated=true`。
  在 `internal/domain/layout/metric_test.go` 新增 `TestFormatCompactCountBinaryMAndEstimatedPrefixZeroOverflow`：验证 `1_048_576 → "1M"`、`2_097_152 → "2M"`、`2_100_000 → "2.1M"`、`512_000 → "512k"`；验证 `Estimated: true, Used: 61_400, Limit: 512_000, UsedPct: 12.0` 在 120 列宽屏输出 `~12% ~61.4k/512k`、76/80 列窄屏与 64 列极窄屏渲染 4 套内置预设均满足 0 超宽、0 折行、0 尾随空格。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/domain/hud -run 'TestParseAgyAutoCompactOverride|TestReconcileContextBudget' && go test -race -v ./internal/domain/layout -run TestFormatCompactCountBinaryMAndEstimatedPrefixZeroOverflow`
  预期：编译/断言失败（`hud` 新函数不存在；`FormatCompactCount(2_097_152)` 返回 `"2.1M"` 且无 `~` 前缀）。

- [ ] **步骤 3：最小实现**

  严格按 Spec「关键接口 #2 & #3」实现 `state.go`、`context_budget.go`（严守 `domain` 零 IO，仅用 `math`/`math/big`/`strings`）以及 `layout/metric.go` 的二进制 `1M`/`2M` 精确分支与 `Estimated` `~` 前缀。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/domain/hud -run 'TestParseAgyAutoCompactOverride|TestReconcileContextBudget' && go test -race -v ./internal/domain/layout -run TestFormatCompactCountBinaryMAndEstimatedPrefixZeroOverflow && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T02): add four-host context budget reconciler, BigInt override parser, and 1M/2M ~ formatting"`

红转绿记录：

---

### 任务 3：零依赖纯 Go Zero-Mutation 只读 SQLite3 B-tree + WAL 解析器

**交付与验证**：在零新增 `go.mod` 依赖前提下，实现纯 Go 只读 SQLite3 数据库与 WAL-frame 页解析器（POSIX `O_RDONLY | O_NOFOLLOW` + `fstat` dev/ino 校验；Windows `Lstat` 重解析点 + `EvalSymlinks` 目录约束；Page 1 `sqlite_schema` DDL 列位与 `INTEGER PRIMARY KEY` 解析；Table B-tree `0x05`/`0x0d` + 1–9 字节大端 varint + 精确 `X/M/K` overflow 链防环；WAL header 大小端校验和 + salt + 累积 checksum + 仅 `dbSize > 0` 提交帧叠加 + 首无效帧截断；前后 `.db`+`-wal` 文件版本快照校验最多重试 4 次、200ms / 128 MiB 有界；永不创建/修改 `-shm`/`-wal`/`-journal` 或拷贝 `/tmp`；`WITHOUT ROWID`/虚拟表/非 UTF-8/非空 `-journal` fail-closed 降级）。对应 Spec **ADDED Requirement 2** 及其两个 Scenario（真实 `sqlite3` 差分测试 + 异常格式/撕裂/逃逸测试 + Fuzz）。

**文件**：
- 创建：`internal/adapter/outbound/collector/agydb/open_unix.go`（`//go:build !windows`，`syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK` + `fstat` dev/ino 校验）
- 创建：`internal/adapter/outbound/collector/agydb/open_windows.go`（`//go:build windows`，`Lstat` 重解析点检查 + `EvalSymlinks` 根约束 + `os.Open`）
- 创建：`internal/adapter/outbound/collector/agydb/version_tag.go`（`FileVersionTag`、`.db` 头 100B + `-wal` 头 32B/尾 32B SHA-256 前 24-hex `ReadFileVersionTag`、低开销 `FastChangeSignature` 读 `.db` stat + 24..28B file change counter + `-wal` stat + 32B 头）
- 创建：`internal/adapter/outbound/collector/agydb/wal.go`（WAL 32B header 校验、`0x377f0682`/`0x377f0683` 大小端校验和累积算法、事务缓冲与 `dbSize > 0` 提交至 `pageOverlay`、首无效帧停止与字节上限检查）
- 创建：`internal/adapter/outbound/collector/agydb/sqlite_reader.go`（100B DB header 校验、热 `-journal` 检测、Table B-tree 遍历、overflow 链解码、`sqlite_schema` 常规 rowid 表 DDL 列名/主键解析、`ReadDatabase` 4 次防撕裂重试与测试 mid-read hook）
- 测试：`internal/adapter/outbound/collector/agydb/sqlite_reader_test.go`（创建，含真实 `sqlite3` CLI 差分测试与 `FuzzSQLiteWALReader`）

**接口**：
- 消费：无
- 产出：
  - `type FileVersionTag struct { Tag string; HasWAL bool; DBSize, WALSize int64 }`
  - `type TableRow struct { RowID int64; Values []SQLValue }`（`Values` 含 `Null`/`Int`/`Float`/`Text`/`Blob`）
  - `type ReadOptions struct { MaxBytes int64; Deadline time.Time; MinGenIdx int64; ReadGenRows bool; ReadSteps bool; MidReadHook func(attempt int) }`
  - `type DBSnapshot struct { VersionTag FileVersionTag; GenCount int64; MaxGenIdx int64; GenRows []TableRow; StepRows []TableRow; PagesRead int }`
  - `func ReadFileVersionTag(dbPath, convRoot string) (FileVersionTag, error)`
  - `func FastChangeSignature(dbPath, convRoot string) string`
  - `func ReadDatabase(dbPath, convRoot string, opts ReadOptions) (*DBSnapshot, error)`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/outbound/collector/agydb/sqlite_reader_test.go` 编写：
  1. `TestSQLiteWALDiffAgainstRealCLIResetUncommittedAndOverflow`：调用系统 `sqlite3` CLI（`exec.LookPath("sqlite3")` 在 macOS/Linux CI 均可用，若缺失用预置合法二进制夹具兜底且在有 `sqlite3` 环境必跑真差分）创建 WAL 模式库含 `gen_metadata(idx INTEGER PRIMARY KEY, data BLOB)` 与 `steps(idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB)`，写入 ≥120 行多级 B-tree、含 `> 64 KiB` 跨多页 overflow BLOB、执行 `PRAGMA wal_checkpoint(TRUNCATE)` 后再写入并触发一次 WAL reset（手工追加带旧 salt 的残留尾帧与一条 `dbSize == 0` 的未提交事务帧）。调 `ReadDatabase` 验证行数、rowid 与 BLOB 与 `sqlite3` 输出逐字节一致，且宿主目录未新建/修改任何 `-shm`/`-wal`、`os.TempDir()` 未产生 DB 副本；
  2. `TestSQLiteReaderFailClosedSymlinkWithoutRowidHotJournalAndTearRetry`：分别测试 (a) 越界符号链接 `.db` 与 `-wal`；(b) `WITHOUT ROWID` 表；(c) rollback 模式存在非空 `-journal`；(d) 通过 `MidReadHook` 在 4 次尝试中修改 `.db`/`-wal` 触发并发撕裂失败（第 2 次稳定时则重试成功）；验证四种异常均 fail-closed 返回明确错误且不崩溃；
  3. `FuzzSQLiteWALReader`：基于真实 DB+WAL 字节切片构造内存页源 Fuzz 种子，确保任意畸形/截断/环路 overflow 输入零 panic 与零 OOM。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb -run TestSQLite`
  预期：包/函数不存在导致编译失败（先建最小桩返 `ErrUnsupportedFormat` 后确认断言失败）。

- [ ] **步骤 3：最小实现**

  按文件列表完整实现 `open_unix.go`、`open_windows.go`、`version_tag.go`、`wal.go`、`sqlite_reader.go`，严守 SQLite 官方 `fileformat2.html` 与 `walformat.html` 规范（含 `U = pageSize - reserved`、`pageSize == 1 → 65536`、`X/M/K` overflow 精确公式、overflow 页访问计数上限防环、record 缺失尾列补 `NULL`、`INTEGER PRIMARY KEY` 取 cell `rowid`、`textEncoding == 1` 检查、以及 `MaxBytes`/`Deadline` 全路径预算检查）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部单测与差分测试通过、Fuzz 种子 corpus 通过、AST 守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T03): implement zero-dependency pure-Go read-only SQLite3 B-tree and WAL reader"`

红转绿记录：

---

### 任务 4：Agy Protobuf 线格式解码器、`agydb` 采集器、`versionTag` 增量缓存与 `managedCacheBuckets`

**交付与验证**：基于 `encoding/binary.Uvarint` 实现零依赖 Protobuf 线格式解码器（严格按 Spec「关键接口 #3」源码核实字段号，修正 `step_indices=outer 2` 与 `PlannerConfig 3.1/3.60.1=varint`），并封装 `agydb.Collector`（实现 `port.Collector`、`port.CacheScopedCollector`、`port.StatusCollector` 及 `port.ChangeSignatureCollector`），支持 Orchestrator 双角色、10 类 `TokenBreakdown`（含 `mcp_` 子组拆分）、`CHECKPOINT` 压缩后估算与后续 `PLANNER` 步清除、`isBurst`/`isTailFlush`/`RetryInfo` 隔离吞吐率与原生 TTFT、`versionTag` 增量缓存（含 `COUNT(*) < cachedCount` 回滚全扫、零摘要/原始错误落盘、受管 `FileCache` bucket `"agydb"` 同步注册到 `file_cache.go` 与 `paths/sweeper.go`）。对应 Spec **ADDED Requirement 3** 及其全部 3 个 Scenarios（含审稿补充的 `COUNT(*) < cachedCount` 与 `1.17` RetryInfo 边界）。

**文件**：
- 修改：`internal/port/outbound.go`（新增可选接口 `type ChangeSignatureCollector interface { ChangeSignature(input hud.CanonicalState) string }`）
- 修改：`internal/adapter/outbound/storage/cache/file_cache.go` & `internal/adapter/outbound/storage/paths/sweeper.go`（`managedCacheBuckets` 同步加入 `"agydb"`）
- 创建：`internal/adapter/outbound/collector/agydb/proto_decoder.go`（零依赖 wire reader + `DecodeGenMetadataBlob` + `DecodeTokenBreakdown` + `DecodeCheckpointPayloadBytes`；严守 `16 MiB` 上限、varint `<= 10` 字节、嵌套深度 `<= 32`、拒绝 wire type `3/4`）
- 创建：`internal/adapter/outbound/collector/agydb/collector.go`（`agyCLIDir` 路径解析 `ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > <HOME>/.gemini/antigravity-cli`、convId 正则校验、增量缓存状态机 `agydbCacheState`、Orchestrator/压缩/速度/Reasoning 汇总、脱敏模型标识后落盘至 `"agydb"` bucket、`ChangeSignature`）
- 测试：`internal/adapter/outbound/collector/agydb/collector_test.go`（创建，含 `FuzzProtoDecoder`）、`internal/adapter/outbound/storage/paths/sweeper_test.go`（或新增断言确认 `"agydb"` 在 `managedCacheBuckets` 清扫白名单内）

**接口**：
- 消费：
  - T02: `hud.{AgyDBTelemetry, ContextTokenBreakdown, OrchestratorContextInfo, SpeedInfo}`
  - T03: `agydb.{ReadDatabase, ReadFileVersionTag, FastChangeSignature}`
- 产出：
  - `port.ChangeSignatureCollector`
  - `func agydb.NewCollector(cache port.CacheStore, opts ...Option) *Collector`
  - `func (c *Collector) Name() string`（返回 `"agydb"`）
  - `func (c *Collector) RequiredBy() []string`（返回 `[]string{"context", "speed", "tokens", "cache"}`）
  - `func (c *Collector) CollectWithStatus(ctx context.Context, input hud.CanonicalState) (hud.CanonicalState, port.CollectStatus, error)`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/outbound/collector/agydb/collector_test.go` 用真实 `sqlite3` CLI（或内建测试 DB 构造辅助）写入编码好的 Protobuf BLOB，编写：
  1. `TestAgyDBCollectorOrchestratorDualRoleAndTokenBreakdownMCPSplit`：构造 `planner(1667, ctxMax=512k, out=1200, think=300, ttft=1.2s, stream=4.0s)` + `executor(1669, ctxMax=480k, ctxUsed=200k, in=180k, cr=40k, cw=5k, out=900, think=200, ttft=0.8s, stream=3.0s)` + 尾行 `TokenBreakdown(Tools=30k 含 child mcp_github=12k, System=15k, Messages=155k)` + `3.1=1667, 3.60.1=1669`；断言 `PlannerLimit==512_000, ExecutorLimit==480_000, CtxUsed==200_000, ProviderInputTokens==225_000, CumulativeReasoning==500, TokenBreakdown.Tools==18_000, TokenBreakdown.MCP==12_000, Speed.TTFTMs==800 ("measured"), Speed.CurrentTokSec==300 ("measured")`；
  2. `TestAgyDBCollectorCheckpointEstimateVersionTagCacheHitAndClear`：追加 `step_type=23` 含 `30.5` 9,000 字节摘要（+ `30.30.1`/`30.31.1`），验证首次 `CompactionActive==true, SummaryEstimate==3000`；未改 DB 二次采集断言 `PagesRead == 0`（命中 `versionTag` 缓存）且检查磁盘 `"agydb"` 缓存 JSON 不含任何摘要正文或原始错误明文；再追加 `step_type=15, status=3` 与新 `gen_metadata` 行断言 `CompactionActive == false`；另测删除行触发 `COUNT(*) < cachedCount` 时自动回退全扫；
  3. `TestAgyDBCollectorBurstTailFlushAndRetryQuarantine`：验证 `out=800, ttft=3.0s, stream=0.2s` 触发 `isBurst` 得 `250 tok/s, TTFTMs=3000`；验证 `isTailFlush`（`stream=1.0s, ttft=20s, out=600`）用整轮耗时；验证 `1.17` `RetryInfo` 含 2 次 `out > 0` 置 `quarantinedRate=true` 仅隔离吞吐（改用 `ttft+stream` 且不计入 `avgTps`）但仍完整保留 `ctxMax`/`ctxUsed`/`TTFTMs`；验证非 Agy 宿主与 `ReadOnlyCacheStore` 零写盘；
  4. `FuzzProtoDecoder`：确保任意截断/恶意超长 varint/深嵌套输入零 panic。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCollector`
  预期：编译失败或断言失败（`NewCollector` / `DecodeGenMetadataBlob` 尚未实现）。

- [ ] **步骤 3：最小实现**

  完成 `port.ChangeSignatureCollector`、`file_cache.go` 与 `paths/sweeper.go` 的 `"agydb"` bucket 同步注册、`proto_decoder.go` 全字段解码、以及 `collector.go` 增量缓存、脱敏与指标聚合（所有缓存中的模型名先经 `layout.SanitizeExternalModelIdentifier` 脱敏，绝不落盘 `errorText` 或摘要正文）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/paths && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T04): add zero-dep Agy protobuf decoder, agydb collector, versionTag cache, and managed bucket"`

红转绿记录：

---

### 任务 5：四宿主 Normalizer、Codex Rollout 压缩估算与 Pi 适配/Daemon 6 键白名单

**交付与验证**：升级四宿主原生采集入口与协议契约：(1) 全宿主保留原始 `HostUsedPct` 且严禁 `!hasUsed` 时用 `used_percentage × limit` 反推 `used`；(2) Claude Code 扩展 `SettingsCache` 同时解析 `autoCompactWindow`/`modelSettings` 及 `DISABLE_AUTO_COMPACT`/`DISABLE_COMPACT`/`CLAUDE_CODE_AUTO_COMPACT_WINDOW`/`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`，并对 `current_usage==null && used_percentage==0` 保持纯 `0%` 且阻止旧 transcript 回填；(3) Pi 两端同步放行 `PI_CODING_AGENT_DIR`（`adapters/pi/client.ts` 与 `daemon/server.go`），`adapters/pi/state.ts` 汇总 `entry.message.usage.reasoning` 并以 `usage.reasoning_tokens` 透传，`host/pi/normalizer.go` 字段级合并全局与项目 `compaction` 配置（含显式 `reserveTokens=0` 与确定性 `modelOverrides` 查找）；(4) Codex CLI 新增 `ConfigCache` 读取 `config.toml` 顶层及 `[profiles.<profile>]` 的 `model_context_window`/`model_auto_compact_token_limit`，`codex_speed.go` 识别压缩后 `last_token_usage.total_tokens` 标 `Estimated=true` 并在下一轮清除，同时归一化 `UncachedInput` 与 `Reasoning`；(5) Agy Normalizer 保留原始 `HostUsedPct` 与 `AGY_CLI_AUTO_COMPACT_OVERRIDE` 并统一 `agyCLIDir` 路径解析（含 `GEMINI_CLI_HOME`）。对应 Spec **MODIFIED Requirement 1** 四宿主输入归一化与协议部分。

**文件**：
- 修改：`internal/adapter/outbound/host/claude/effort_settings.go` & `internal/adapter/outbound/host/claude/normalizer.go`（扩展 `SettingsEffortCache` 同次解析 `autoCompactWindow`/`modelSettings.*.autoCompactWindow`，填充 `HostContextHints.Claude`，禁反推 `used`，保留 `HostUsedPct`，填 `UncachedInput`）
- 修改：`internal/adapter/outbound/collector/transcript/cursor.go` & `internal/adapter/outbound/collector/transcript/agy.go` & `internal/adapter/outbound/collector/transcript/codex_speed.go`（`cursor.go` 保护 `HasPct && PctSource=="host" && UsedPct==0` 不被旧 transcript 覆盖 + 同步 `LatestContextEstimated` 与 `ReasoningTokens`/`UncachedInput`；`agy.go` `resolveAgyCLIConfigDir` 增加 `GEMINI_CLI_HOME` 优先级；`codex_speed.go` 增加 `TotalTokens` 字段识别压缩估算并清/置 `LatestContextEstimated`、累加 `ReasoningTokens`）
- 修改：`adapters/pi/client.ts`（`DISPLAY_ENV_ALLOWLIST` 加 `"PI_CODING_AGENT_DIR"`）& `adapters/pi/state.ts`（汇总 `usage.reasoning` 输出 `usage.reasoning_tokens`）
- 修改：`internal/adapter/inbound/daemon/server.go`（`allowedDaemonEnvKeys` 加 `"PI_CODING_AGENT_DIR"`）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（新增 mtime+size 缓存 `SettingsCompactionCache` 读取全局+项目 `settings.json` 并字段级合并、支持 `NormalizeDiskless` 跳过、禁反推 `used`、解析 `usage.reasoning_tokens`/`reasoning` 与 `UncachedInput`）
- 修改：`internal/adapter/outbound/host/codex/normalizer.go`（新增 mtime+size 缓存 `ConfigCache` 读取 `config.toml` 顶层及活动 `[profiles.<profile>]`、禁反推 `used`、填 `UncachedInput`）
- 修改：`internal/adapter/outbound/host/agy/normalizer.go`（保留原始 `HostUsedPct` 不做破坏性覆盖、解析 `AGY_CLI_AUTO_COMPACT_OVERRIDE` 原文至 `HostContextHints`、填 `UncachedInput`）
- 测试：更新/新增 `internal/adapter/outbound/host/{agy,claude,pi,codex}/normalizer_test.go`、`internal/adapter/outbound/collector/transcript/context_accuracy_test.go`、`internal/adapter/inbound/daemon/server_test.go`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`

**接口**：
- 消费：T02 `hud.{MetricRatio, TokenStats, HostContextHints}`
- 产出：四宿主 `Normalizer` 完整输出原始 `HostUsedPct` + `HostContextHints` + `TokenStats.{UncachedInput, Reasoning}`；`transcript.Collector` 输出 Codex 压缩 `Context.Estimated=true` 与 `Tokens.Reasoning`；Daemon 6 键白名单包含 `PI_CODING_AGENT_DIR`。

- [ ] **步骤 1：写失败测试**

  按 Spec Scenarios 分别添加失败单测：
  1. Claude (`host/claude/` + `transcript/context_accuracy_test.go`)：验证 `CLAUDE_CODE_AUTO_COMPACT_WINDOW`、`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`、`DISABLE_AUTO_COMPACT` 与 `settings.json`（`modelSettings` > 顶层）全部写入 `HostContextHints`；验证 `current_usage == nil && used_percentage == 50` 置 `UsedUnknown=true`（不反推 `used`）；验证 `current_usage == nil && used_percentage == 0` 置 `UsedUnknown=true, HasPct=true, UsedPct=0` 且阻止旧 transcript 150k 行回填；
  2. Pi (`host/pi/` + `daemon/` + `adapters/pi/__tests__/phase2_telemetry_branch.test.ts`)：验证全局+工作区 `settings.json` 字段级合并（含显式 `reserveTokens=0`、`modelOverrides` 确定性查找、`compaction.enabled=false`）；验证 `adapters/pi/state.ts` 累加 `entry.message.usage.reasoning` 输出 `reasoning_tokens` 且不重复计入 `total_tokens`；验证 `adapters/pi/client.ts` 与 `daemon/server.go` 端到端透传 `PI_CODING_AGENT_DIR` 且继续拦截 API Key；
  3. Codex (`host/codex/` + `transcript/context_accuracy_test.go`)：验证 `config.toml` 顶层与 `[profiles.work]` 解析 `model_context_window`/`model_auto_compact_token_limit`；验证 `!hasUsed && hasPct` 不反推 `used`；验证 rollout `context_compacted` 后 `last_token_usage = {input_tokens: 0, output_tokens: 0, total_tokens: 42_000}` 回填 `Context.Used == 42_000, Context.Estimated == true`，且下一轮 `input_tokens: 55_000, cached_input_tokens: 10_000, reasoning_output_tokens: 300` 自动清除 `Estimated = false` 并填充 `UncachedInput == 45_000, Reasoning == 300`；
  4. Agy (`host/agy/` + `transcript/agy.go`)：验证 `agy/normalizer.go` 保留 `HostUsedPct`/`HasHostUsedPct` 与 `HostContextHints.AgyOverrideRaw`；验证 `resolveAgyCLIConfigDir` 支持 `GEMINI_CLI_HOME`。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/adapter/outbound/host/... ./internal/adapter/outbound/collector/transcript ./internal/adapter/inbound/daemon && node --test adapters/pi/__tests__/phase2_telemetry_branch.test.ts`
  预期：新增断言失败（Claude/Codex 仍反推 `used`、Codex 压缩后 `Used==0`、Daemon 丢弃 `PI_CODING_AGENT_DIR`、Agy 未保存原始 `HostUsedPct`）。

- [ ] **步骤 3：最小实现**

  按文件列表完成四宿主 Normalizer、Codex Rollout、`cursor.go` 显式 `0%` 守卫、Pi TS 扩展与 Daemon 6 键白名单（同步调整受“禁反推 `used`”直接影响的旧单测断言，如 `codex/normalizer_test.go:166`、`claude/normalizer_test.go:122`、`agy/v2_normalizer_test.go` 等）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/adapter/outbound/host/... ./internal/adapter/outbound/collector/transcript ./internal/adapter/inbound/daemon && node --test adapters/pi/__tests__/*.test.ts && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部 Go 与 Pi 测试通过，AST 架构守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T05): upgrade four-host normalizers, Codex post-compaction estimate, Pi compaction/reasoning, and Daemon 6-key env allowlist"`

红转绿记录：

---

### 任务 6：应用层端到端编排：`EvaluateTelemetryReadOnly`、SWR WAL 穿透、`RenderFallback`、CLI 挂载与 `SessionSnapshot` 脱敏

**交付与验证**：将配置门控（T01）、领域对账（T02）、`agydb` 采集器（T04）与四宿主归一化（T05）组装成完整端到端渲染管线：解除 `EvaluateTelemetryReadOnly` 对 `costResolver != nil` 的门控并实现与并行调度顺序无关的 `agydb`/`transcript`/Hook 合并；`RenderService` 支持 `behavior.agyLocalDb` fail-closed 门控、Codex `Used == 0` 触发 rollout 压缩估算覆盖 stdin `0`、并严格维持 Claude `minimal` 预设零 Transcript 扫描；`RenderFallback` 调用无 IO `ReconcileContextBudget`；`SWRCoordinator` 接入 `ChangeSignatureCollector` 实现 `"agydb"` 域双文件 `.db`+`-wal` 即时穿透；CLI 组合根挂载 `agydb`；`SessionSnapshot` 序列化并全量脱敏持久化 `ContextDiagnostics`。对应 Spec **ADDED Requirements 2–4**（SWR/降级/对账集成）与 **MODIFIED Requirement 1**（全端渲染 Scenarios 与 Claude `minimal`/Agy 顺序无关 Scenario）。

**文件**：
- 修改：`internal/app/telemetry_eval.go`（始终执行两段式上下文求值：Step A 解耦物理窗口 + Step B 顺序无关合并 `AgyDB` 速度/Reasoning/Compactions 与 `hud.ReconcileContextBudget`；当 `AgyDB.Speed` 有效时跳过 Hook 步匹配覆盖，无有效样本或禁用时回退 Hook 步匹配）
- 修改：`internal/app/render_service.go`（引入 `AgyLocalDb` fail-closed 判定传递至采集器过滤、解除 `s.costResolver != nil` 门控、`shouldConditionallyRunTranscript` 对 `hostID == "codex" && state.Context.Used == 0` 放行 rollout 补采、`mergeCollectorResult` 保留 `AgyDB` 独立字段与 Codex `Estimated` 覆盖 stdin `0`、保持 Claude `minimal` 零 transcript、`RenderFallback` 调 `ReconcileContextBudget`）
- 修改：`internal/app/swr_coordinator.go`（`swrFreshTTLForDomain("agydb") = 1s`、消费 `port.ChangeSignatureCollector` 检测 `.db`+`-wal` 变更并穿透陈旧缓存、`cloneCanonicalState` 深拷贝 `ContextDiagnostics`/`HostContextHints`/`AgyDB`）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（`cloneSessionSnapshot` 与 `cloneAndRedactSessionSnapshot` 深拷贝并脱敏 `ContextDiagnostics` 全部字符串字段）
- 修改：`internal/adapter/inbound/cli/root.go`（`buildRenderPipeline` 与 `InspectService` 只读采集器列表挂载 `agydb.NewCollector`）
- 测试：`internal/app/context_accuracy_test.go`（更新并新增四端端到端场景）、`internal/app/agydb_integration_test.go`（创建：SWR WAL 穿透、并行顺序无关、Claude `minimal` 零 transcript、`agyLocalDb=false` 与损坏配置 fail-closed、DB 失败回退退出码 `0`）、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`（新增 `ContextDiagnostics` 持久化与脱敏验证）

**接口**：
- 消费：T01 `ResolveEffectiveAgyLocalDb`/`ContextBudgetMode`、T02 `ReconcileContextBudget`、T04 `agydb.NewCollector`/`ChangeSignatureCollector`、T05 四宿主输出
- 产出：完整端到端 `RenderService`/`RenderFallback`/`SWRCoordinator`/`SessionSnapshot` 上下文预算与 `agydb` 遥测管线。

- [ ] **步骤 1：写失败测试**

  编写端到端失败测试覆盖：
  1. `TestRenderServiceAgyDBParallelOrderIndependenceAndHookFallback`（`internal/app/agydb_integration_test.go`）：分别以 `agydb` 先完成与 `transcript` 先完成两种并行调度顺序渲染 Agy 会话，断言 `Context`/`ContextDiagnostics`/`Speed`/`Tokens`/`Session.Compactions` 与最终 ANSI 输出逐字节一致；验证 `agydb` 无有效速度样本或 `behavior.agyLocalDb=false` 或配置损坏时回退 Hook 步匹配且 `agydb` 零读盘；
  2. `TestSWRCoordinatorAgyDBWALAppendBypassesStaleCache`（`internal/app/agydb_integration_test.go`）：在 `.db` mtime 不变、仅向 `-wal` 追加已提交行后，验证 `SWRCoordinator` 立即穿透陈旧缓存读到最新 `ctxMax`/`TokenBreakdown`；
  3. `TestRenderServiceClaudeMinimalZeroTranscriptAndCodexPostCompactZeroOverride`（`internal/app/context_accuracy_test.go`）：验证 Claude 官方 `minimal` 预设调用 `transcript.Collector` 次数严格为 `0`、`agydb` 零读盘；验证 Codex `minimal`/`full` 在 MCP stdin 报 `used_tokens=0` 且 rollout 含压缩后 `total_tokens=42_000` 时成功触发 rollout 并渲染 `~42k/360k`；验证 `TestContextWindowOverrideRecalculatesHostPercentage` 在新默认 `autoCompact` 下继续渲染 `10% 100k/1M`；验证 `RenderFallback` 与正常渲染口径一致；
  4. `TestSessionSnapshotPersistsAndRedactsContextDiagnostics`（`internal/adapter/outbound/storage/cache/session_snapshot_test.go`）：验证 `ContextDiagnostics`（含 `TokenBreakdown`、`Orchestrator` 与含敏感凭据的 `OverrideRaw`）原子落盘且所有字符串经脱敏。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/app -run 'TestRenderServiceAgyDB|TestSWRCoordinatorAgyDB|TestRenderServiceClaudeMinimal|TestContextAccuracy' && go test -race -v ./internal/adapter/outbound/storage/cache -run TestSessionSnapshotPersistsAndRedactsContextDiagnostics`
  预期：断言失败（`agydb` 未编排、SWR 仅 stat 单路径、`ContextDiagnostics` 未持久化/未投影）。

- [ ] **步骤 3：最小实现**

  按文件列表完成 `telemetry_eval.go`、`render_service.go`、`swr_coordinator.go`、`session_snapshot.go` 与 `cli/root.go` 装配，并同步更新 `internal/app/context_accuracy_test.go` 中受默认 `autoCompact` 口径变更影响的旧 Agy 物理窗口用例（显式测试 `budgetMode="autoCompact"` 与 `budgetMode="physical"` 两条路径）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/app ./internal/adapter/outbound/storage/cache ./internal/adapter/inbound/cli && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T06): wire four-host budget reconciliation, agydb collector, SWR WAL bypass, and snapshot diagnostics"`

红转绿记录：

---

### 任务 7：`agent-hud -p`（Inspect）全量诊断呈现、`--plain` 补齐、零写盘脱敏与 5 语词典对齐

**交付与验证**：升级 `agent-hud -p` / `inspect` 全链路：(1) `InspectService` 在可信 host/CWD + `CWDDigest` 验签后、调用 `supplementState` 之前加载 `effProfile` 并执行 `behavior.agyLocalDb` / `loadErr != nil` fail-closed 门控（保证零写盘）；(2) 独立终端缺少原宿主环境变量时保留 `SessionSnapshot` 捕获的 `ContextDiagnostics`（`OverrideRaw`, `AutoCompactDisabled`, `Orchestrator`, `TokenBreakdown`），在 `context.budgetMode` 切换或实时只读补采更新时合并基底重投影；(3) `InspectModel`（TUI）与 `FormatInspectPlain`（`--plain`）统一展示上下文预算对账详情、Layer 1 统一 API Token 维度（`total`, `uncached`, `cacheRead`, `cacheWrite`, `out`, `reasoning` 子集, `cacheHit%`）、Layer 2 Agy 10 类精确 `TokenBreakdown`（非零类目 + `fixedOverhead`/`messages`），并补齐 `--plain` 缺失的 `Tokens` 与 `MCP`；(4) `RedactExternalDTO` 全字段脱敏 `ContextDiagnostics`；(5) 同步更新 5 语词典键（`en`, `zh-CN`, `zh-TW`, `ja`, `ko`）。对应 Spec **ADDED Requirement 5** 及其 Scenario。

**文件**：
- 修改：`internal/app/inspect_service.go`（前置 `effProfile` 加载与 `ResolveEffectiveAgyLocalDb` 门控、快照 `ContextDiagnostics` 基底保留与重投影、向只读 `supplementState` 传递 `agydb` 启用状态）
- 修改：`internal/app/inspect_redact.go`（`RedactExternalDTO` 深拷贝并脱敏 `ContextDiagnostics` 全部字符串字段）
- 修改：`internal/adapter/inbound/tui/inspect.go`（Card 1 Summary 与 `FormatInspectPlain` 渲染上下文预算对账详情、Layer 1 `Tokens` 含 `uncached`/`reasoning`、Layer 2 `TokenBreakdown`；`FormatInspectPlain` 补齐 `Tokens` 与 `MCP`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（新增 Inspect 诊断/分项/MCP 相关文案键，5 语严格对齐）
- 测试：`internal/app/inspect_context_diagnostics_test.go`（创建）、`internal/adapter/inbound/tui/inspect_test.go`（新增 TUI 与 `--plain` 上下文诊断/Breakdown/`Tokens`/`MCP` 渲染断言）、`internal/adapter/outbound/i18n/translator_test.go`（核验 5 语键集合完全一致）

**接口**：
- 消费：T01 `ResolveEffectiveAgyLocalDb`、T06 `SessionSnapshot`/`EvaluateTelemetryReadOnly`/`ContextDiagnostics`
- 产出：`agent-hud -p`（TUI / `--plain` / `--json`）完整上下文与分项遥测诊断视图、零写盘保证、全字段脱敏与 5 语词典一致。

- [ ] **步骤 1：写失败测试**

  1. 在 `internal/app/inspect_context_diagnostics_test.go` 编写 `TestInspectZeroWritePreservesSnapshotDiagnosticsGatesAgyLocalDbAndRedacts`：构造已落盘 `SessionSnapshot`（含 Agy 10 类 `TokenBreakdown`、Orchestrator 双角色、含凭据样式 `OverrideRaw = "sk-ant-secret123456"`）与 Codex/Pi 快照（含 `Reasoning`、`UncachedInput`、`MCP`）；在无原宿主环境变量的独立环境下分别以 `behavior.agyLocalDb=true`（配 `ReadOnlyCacheStore` 写盘 spy）与 `behavior.agyLocalDb=false`（配 `agydb` 调用计数 spy）运行 `InspectService.Inspect`，断言：(a) 零写盘；(b) `behavior.agyLocalDb=false` 时 `agydb` 调用次数 `== 0`；(c) 快照中 `TokenBreakdown`/`Orchestrator`/`OverrideRaw` 未被无 env 重算抹除且 `OverrideRaw` 已脱敏不含明文密钥；(d) 切换 `context.budgetMode = "physical"` 时正确重投影 `Context.Limit == PhysicalLimit`；
  2. 在 `internal/adapter/inbound/tui/inspect_test.go` 编写 `TestInspectTUIAndPlainRenderContextBudgetBreakdownTokensAndMCP`：断言 TUI `InspectModel` 与 `FormatInspectPlain` 均包含有效/物理预算对账、Orchestrator 双角色、压缩态、Layer 1 `Tokens`（含 `uncached` 与 `reasoning` 子集）、Layer 2 Agy 10 类 `TokenBreakdown` 与 `MCP`；
  3. 跑 `internal/adapter/outbound/i18n/translator_test.go` 校验 5 语词典键完全一致。

- [ ] **步骤 2：确认有效红**

  运行：`go test -race -v ./internal/app -run TestInspectZeroWritePreservesSnapshotDiagnosticsGatesAgyLocalDbAndRedacts && go test -race -v ./internal/adapter/inbound/tui -run TestInspectTUIAndPlainRenderContextBudgetBreakdownTokensAndMCP`
  预期：断言失败（`InspectService` 未前置门控/抹除诊断、`FormatInspectPlain` 缺 `Tokens`/`MCP`/`Breakdown`、`RedactExternalDTO` 未脱敏 `OverrideRaw`）。

- [ ] **步骤 3：最小实现**

  按文件列表完成 `inspect_service.go`、`inspect_redact.go`、`tui/inspect.go` 及全部 5 个 locale JSON 文件的新增文案键。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`go test -race -v ./internal/app -run TestInspect && go test -race -v ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n && go vet ./... && go test ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，5 语键对齐测试绿，AST 架构守卫绿。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T07): add four-host context diagnostics, layered token breakdown, plain parity, and 5-locale keys to agent-hud -p"`

红转绿记录：

---

## 执行记录
