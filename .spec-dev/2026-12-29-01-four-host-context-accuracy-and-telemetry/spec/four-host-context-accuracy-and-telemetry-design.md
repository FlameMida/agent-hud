# 四宿主上下文有效预算与只读本地遥测增强（four-host-context-accuracy-and-telemetry）设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md` 子项目 `#2 four-host-context-accuracy-and-telemetry`。

统一四个宿主（Antigravity CLI `agy`、Claude Code、Pi、Codex CLI）的上下文预算语义与本地遥测准确度：以「有效自动压缩上限」为默认口径（同时支持配置切回「物理窗口」），消除 Claude Code v2.1.336+ / Agy v1.5.30+ 百分比与物理分母错位、修复 Codex 压缩后上下文归零问题、补齐 Pi 预留缓冲上限，并以零新增依赖的纯 Go Zero-Mutation 只读 SQLite3/WAL + Protobuf 解析器采集 Agy 本地对话指标，将四端上下文预算对账、分层 Token Breakdown 与压缩/TTFT 诊断统一呈现在 `agent-hud -p`。

**成功标准**：
1. 默认 `context.budgetMode = "autoCompact"` 下，四宿主 `ctx` 进度条、百分比与容量分母统一对齐各自真实自动压缩上限，冷启动、切模型或无法对齐时诚实降级为纯 `%`（绝不拿物理窗口或 `pct × limit` 伪造分数）；配置 `context.budgetMode = "physical"`（支持全局、工作区与 `hostOverrides.<host>`）即可切回物理窗口且百分比与分数自洽。
2. Agy 在 `behavior.agyLocalDb = true`（默认）下，通过零新增 `go.mod` 依赖的纯 Go 只读 SQLite3 B-tree + WAL-frame + Protobuf 解析器读取 `<agyCLIDir>/conversations/<convId>.db`（`gen_metadata` 与 `steps`），准确输出有效 `ctxMax`（含 Orchestrator `planner`/`executor` 双角色取 `min`）、`max(ctxUsed, providerInputTokens)`、压缩后固定开销+摘要 `~` 估算、10 类 `TokenBreakdown` 与原生实测 `ttft`/`stream` 速率；全程不创建/修改宿主目录 `-wal`/`-shm`、不拷贝整库到 `/tmp`、不接触任何凭据；读失败、格式不支持或配置关闭时静默降级至现有 `stdin + transcript.jsonl`。
3. Codex 压缩后识别 `last_token_usage.total_tokens` 本地估算并带 `~` 前缀展示（不再归零）；Claude Code 解析自动压缩环境变量与 `settings.json` 并与宿主 `used_percentage` 对账消除错位；Pi 解析全局与工作区 `compaction` 配置（含 `reserveTokens` 与 `modelOverrides`）并维持压缩后诚实 `?`；二进制容量 `1_048_576` 与 `2_097_152` 均精确格式化为 `1M` / `2M`。
4. 状态栏严格维持 `#1 final-hud-v8` 宽/窄布局与 76/80 列不超宽约束（以及 Claude `minimal` 预设零 Transcript 扫描门控）；`agent-hud -p`（TUI 弹窗、`--plain` 与 `--json`）完整展示四端上下文预算对账详情、Layer 1 统一 API Token 维度（含 `uncachedInput` 与 `reasoning` 子集）、Layer 2 Agy 10 类精确分项、压缩态与 MCP，且保持零写盘、全量脱敏与 5 语词典键一致。
5. 全量 Go 测试（含 `-race`、真实 `sqlite3` CLI 差分测试、SQLite/WAL/Protobuf Fuzz 种子测试与 `TestASTArchitectureBoundaries`）、Pi 适配器测试及 `CGO_ENABLED=0` 6 平台交叉构建全绿，无新增 `go.mod` 第三方依赖。

## 非目标

- 不读取任何宿主的 OAuth、Cookie、Token 或账户凭据文件（继续严守零凭据红线）。
- 不引入常驻本地 OTLP 监听端口或修改宿主 OpenTelemetry 配置（Claude Code 与 Codex 的精准 TTFT 仅存在于 OTel，本次保持零监听端口：Pi 原生流式实测、Agy 开启 DB 时原生实测、Claude 沿用多块/thinking 反推估算、Codex 保持 TTFT `unavailable`）。
- 不为 Claude Code 或 Pi 伪造压缩后启发式 Token 估算（两宿主压缩后官方显式返回 `null`，维持诚实 `?`）；不为 Pi 或 Codex 伪造类目级 Token Breakdown。
- 不扫描 Agy `conversation_summaries.db`（Agy 子代理继续沿用既有 `.system_generated/subagents/*.json` 采集）。
- 不改动 `#1 final-hud-v8` 既定行骨架、默认模块集合与状态栏无 TTFT 约束（不在状态栏新增 `cmp:N` 徽章或有效/物理双分母文字）。
- 不改动计费引擎 10 维双桶 `CostState` CAS、`SourceGen` 水位、账本 v2 因果 Outbox 或 `cost.enabled` 默认关闭契约（上下文窗口解析继续与 `cost.enabled` 完全解耦）。
- **不可接受的结果（由下方 Scenario 验证）**：
  - 打开 Agy DB 时在宿主 `conversations/` 目录生成、修改或触摸 `-shm`/`-wal`/`-journal` 文件，或将整库拷贝至 `/tmp`；
  - 将冷启动物理窗口（如 `1M`）伪装为有效压缩上限，或在 `!hasUsed` 时用 `used_percentage × physical_window` 反算虚假 `used`；
  - 工作区 `.agent-hud.jsonc` 放宽全局关闭的 `behavior.agyLocalDb: false`，或配置加载异常（`loadErr != nil`）时 fail-open 读取私有 DB；
  - Agy DB 摘要正文、`errorText` 或原始未脱敏模型名被写入缓存文件、`SessionSnapshot` 或 `agent-hud -p` 输出；
  - `agydb` 与 `transcript` 并行采集调度顺序影响最终渲染结果，或导致 Claude `minimal` 预设触发 Transcript 扫描；
  - 引入任何第三方 SQLite 或 Protobuf 依赖破坏零新依赖与 `CGO_ENABLED=0` 静态体积约束，或违反 `TestASTArchitectureBoundaries` 与 `ADR-0013` 全局两层锁序。

## 关键决策

- **上下文默认口径修订（用户明确决定，取代 `2026-12-25-02` Agy 仅物理窗口决定）**：新增配置项 `context.budgetMode`（枚举 `"autoCompact" | "physical"`，默认 `"autoCompact"`，支持全局、工作区 `.agent-hud.jsonc` 与 `hostOverrides.<host>`）。默认对齐各宿主真实自动压缩上限并复刻 `agy-hud` 的对账与诚实降级原则，取代 `.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/spec/agy-display-and-threshold-accuracy-design.md` 中“Agy 仅维持物理窗口口径”的旧决定；用户随时可设为 `"physical"` 切回物理窗口。
- **有条件放行 Agy 私有对话指标只读采集并同步修订 Daemon 环境白名单（用户明确决定，新建 [ADR-0014](../../adr/0014-four-host-effective-context-and-readonly-agy-db.md) 取代 `ADR-0010` 并增补修订 `ADR-0011`）**：新增配置项 `behavior.agyLocalDb`（`*bool`，默认 `true`，支持全局与 `hostOverrides.<host>`，工作区 `.agent-hud.jsonc` 仅允许单调收紧 `true → false`、禁止放宽全局 `false` 并记录 `config.SecurityWarning`；凡 `loadErr != nil` 均与 `ResolveEffectiveNetworkPolicy` 对称 fail-closed 关闭，含 `ErrWorkspaceConfigInvalid`、`ErrConfigRecoveredFromUndo` 及显式 `--config` 缺失 `os.ErrNotExist`）。新建 `ADR-0014` 完整重述并延续 `ADR-0010` 其余全部有效决策，仅将“一律禁止读取 Agy `conversations/*.db`”修订为允许在零凭据与 Zero-Mutation 红线下只读采集 `gen_metadata`/`steps`；同时在 `ADR-0014` 中显式修订 `ADR-0011` 第 1 条的 Daemon 5 键环境白名单为 6 键白名单（`adapters/pi/client.ts` 的 `DISPLAY_ENV_ALLOWLIST` 与 `internal/adapter/inbound/daemon/server.go` 的 `allowedDaemonEnvKeys` 同步加入非敏感路径键 `PI_CODING_AGENT_DIR`）。
- **零依赖纯 Go 只读 SQLite3 B-tree + WAL 与 Protobuf wire 解码器（用户明确决定，记入 `ADR-0014`）**：放弃 `github.com/ncruces/go-sqlite3`（v0.39.1 `wasm2go` 需嵌入 ~4.9 MB 生成代码并整库拷贝 `/tmp`）与 `modernc.org/sqlite`（依赖重且同样需 `/tmp` 拷贝），采用纯 Go 自研只读 SQLite3 B-tree + WAL-frame 解析器（仅依赖 Go 标准库与既有 `golang.org/x/sys`）配合零依赖 Protobuf wire 解码器（复用 `encoding/binary.Uvarint`，严格以 `agy-hud` `src/collectors/proto.ts` 源码字段为准，修正其文档中 `ChatModel.18` 与 `PlannerConfig` 字符串两处漂移）。遇到 `WITHOUT ROWID`、虚拟表、非 UTF-8 编码或非空 `-journal` 热日志一律 fail-closed 降级；以真实 `sqlite3` CLI 夹具差分测试与 Go Fuzz 保障解析正确性。
- **HUD 状态栏与 `agent-hud -p` 分工（用户明确决定）**：状态栏严格保持 `#1 final-hud-v8` 布局与模块不变，仅升级 `ctx` 有效预算口径、纯 `%` 诚实降级、压缩估算 `~` 前缀（仅 Agy 与 Codex 官方估算）、`1M`/`2M` 二进制友好格式化与 Agy DB 实测速率；所有预算对账明细、分层 Token Breakdown（Layer 1 四端 API 维度 + Layer 2 Agy 10 类精确分项）及补齐 `--plain` 缺失的 `Tokens`/`MCP` 统一在 `agent-hud -p`（TUI / `--plain` / `--json`）呈现。
- **两段式解耦求值、原始宿主百分比保留与 `RenderFallback` 一致性（代理设计选择）**：
  - 在 `hud.MetricRatio` 增加非序列化内部字段 `HostUsedPct float64`、`HasHostUsedPct bool`、`HasHostUsed bool`；各宿主 normalizer 保留原始 `HostUsedPct` 不做破坏性覆盖，同时将宿主预算输入（环境变量/配置文件解析出的自动压缩配置）挂载在 `CanonicalState.HostContextHints`（非序列化内部结构体）。
  - `RenderService` 解除 `s.costResolver != nil` 对上下文对账的门控，始终在 `EvaluateTelemetryReadOnly` 内执行两段求值：**Step A** 经 `cost.enabled`-解耦的 `ResolveContextWindow`（或无 `CostResolver` 时的 `DefaultContextWindow` 兜底）求得 `PhysicalLimit`；**Step B** 调用纯领域无 IO 函数 `hud.ReconcileContextBudget` 结合 `HostContextHints` 与 `AgyDBTelemetry` 一次性投影最终 `state.Context` 与 `state.ContextDiagnostics`。`RenderFallback` 无盘路径同样调用无 IO 的 `hud.ReconcileContextBudget` 保证口径一致。
  - `pricing.overrides.<model>.contextWindow`（`PhysicalLimitSource == "override"`）规则：恒覆写 `PhysicalLimit`（与 `cost.enabled` 解耦）；在 `physical` 模式下直接作分母并重算百分比；在 `autoCompact` 模式下，当宿主未配置显式自动压缩覆盖且无权威 Agy DB `ctxMax` 时，显式 `pricing.overrides.<model>.contextWindow` 优先作 `EffectiveLimit`（`EffectiveLimitSource = "override"`）并重算百分比，保护既有用户显式窗口覆写与 `TestContextWindowOverrideRecalculatesHostPercentage`；当宿主存在显式自动压缩覆写时以该覆写物理窗口作为 `nominalWindow` 参与换算与封顶。
- **独立 `agydb` 采集器、双文件 WAL 穿透 SWR 与 `InspectService` 前置配置门控（代理设计选择）**：
  - `agydb` 缓存写入 `FileCache` 新增受管 bucket `"agydb"`（同步加入 `internal/adapter/outbound/storage/cache/file_cache.go` 与 `internal/adapter/outbound/storage/paths/sweeper.go` 的 `managedCacheBuckets`，维持 `ADR-0013` 1:1 生产者白名单与 `L2 → 条纹锁 → 条目 .lock` 锁序）。
  - `SWRCoordinator` 的 `"agydb"` 域（1s TTL、64 项上限、3 失败/30s 熔断）通过联合快速探测 `<convId>.db`（size/mtimeNs + DB 头 24..28 字节 file change counter）与 `<convId>.db-wal`（存在性/size/mtimeNs + WAL 头 32 字节）实现 WAL 追加即时穿透，避免主 `.db` mtime 未变导致命中陈旧缓存。
  - `InspectService` 在完成可信 host/CWD 身份与 `CWDDigest` 验签后、调用 `supplementState` **之前**统一加载 `effProfile` 并执行 `behavior.agyLocalDb` / `loadErr != nil` 门控；`SessionSnapshot` 序列化并脱敏持久化 `ContextDiagnostics`；`Inspect` 重算时以快照中保存的 `OverrideRaw`/`AutoCompactDisabled`/`TokenBreakdown`/`Orchestrator` 为基底（本次只读补采有更新数据时优先采用新值），确保独立终端缺少原会话环境变量时不抹除快照已捕获诊断。
- **四宿主配置路径与无盘边界（代理设计选择）**：
  - **Claude Code**：扩展现有 `claude.SettingsEffortCache` 为 `SettingsCache`，单次 mtime+size 缓存读取 `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json` 的 `effortLevel`、`autoCompactWindow` 与 `modelSettings[modelID].autoCompactWindow`（`NormalizeDiskless` 跳过）。
  - **Pi**：在 `host/pi/normalizer.go` 新增 mtime+size 缓存的 `SettingsCompactionCache`，读取全局 `${PI_CODING_AGENT_DIR:-~/.pi/agent}/settings.json` 并按字段级合并工作区 `<cwd>/.pi/settings.json`（含 `compaction.enabled`、`compaction.reserveTokens` 支持显式 `0`、及 `compaction.modelOverrides` 按键合并，查找优先级为精确 `provider/id` → 小写 `provider/id` → 精确 `id` → 小写 `id` → 字典序最小 `EqualFold`；`NormalizeDiskless` 跳过）；`adapters/pi/state.ts` 汇总 Pi SDK 原生 `entry.message.usage.reasoning`（output 子集）并通过 IPC 字段 `usage.reasoning_tokens` 透传（Go 端优先读 `reasoning_tokens` 并兼容 `reasoning`）。
  - **Codex CLI**：在 `host/codex/normalizer.go` 新增 mtime+size 缓存的 `ConfigCache`（复用 `github.com/BurntSushi/toml`）读取 `${CODEX_HOME:-~/.codex}/config.toml` 顶层及当前活动 `[profiles.<profile>]` 的 `model_context_window` 与 `model_auto_compact_token_limit`（`NormalizeDiskless` 跳过）。
  - **Agy CLI**：统一 `agyCLIDir` 优先级为 `ANTIGRAVITY_CLI_CONFIG_DIR` > `AGY_CONFIG_DIR` > `GEMINI_CLI_HOME/.gemini/antigravity-cli` > `<HOME>/.gemini/antigravity-cli`。

## 术语

- **有效上下文预算（Effective Context Budget）**：宿主实际触发自动压缩的 Token 上限，区别于模型原始物理窗口（Physical Context Window）。_Avoid_：HardLimit、NominalBudget。
- **零污染只读 SQLite 扫描（Zero-Mutation Read-Only SQLite Scan）**：以纯 Go 只读方式直接按页解析 SQLite3 B-tree 与 WAL 帧叠加、并经读写前后文件版本签名校验并发一致性的采集机制，永不向宿主目录创建 `-shm`/`-wal` 且不向临时目录拷贝整库。_Avoid_：TempCopySQLite、DirectROOpen。

## 关键接口与数据契约

### 1. 配置项与 CLI 接口

调用方正常用法：
- `agent-hud config get context.budgetMode`（默认返回 `"autoCompact"`）、`agent-hud config get behavior.agyLocalDb`（默认返回 `"true"`，均比照 `cost.enabled` 在 `ConfigService.Get` 补填默认值）
- `agent-hud config set context.budgetMode=physical` / `autoCompact`、`agent-hud config set hostOverrides.claude.context.budgetMode=physical`、`agent-hud config unset context.budgetMode`
- `agent-hud config set behavior.agyLocalDb=false` / `true`、`agent-hud config set hostOverrides.agy.behavior.agyLocalDb=false`、`agent-hud config unset behavior.agyLocalDb`
- `agent-hud config apply --patch-json '{"set":{"context.budgetMode":"physical","behavior.agyLocalDb":false}}' --json`
- 失败结果：非法枚举值或非布尔值返回非零退出码与校验错误；工作区 `.agent-hud.jsonc` 尝试放宽全局 `behavior.agyLocalDb: false` 时被静默忽略并记录 `config.SecurityWarning`（不中断渲染）。

```go
type ContextSpec struct {
    BudgetMode string `json:"budgetMode,omitempty"` // "" (defaults to "autoCompact") | "autoCompact" | "physical"
}
// BehaviorSpec adds:
// AgyLocalDb *bool `json:"agyLocalDb,omitempty"` // nil defaults to true
```

### 2. 领域模型与纯函数契约（`internal/domain/hud/`）

```go
// MetricRatio adds:
// Estimated      bool    `json:"estimated,omitempty"` // true for post-compaction host-aligned estimates (renders "~" prefix)
// HostUsedPct    float64 `json:"-"`                   // raw host-reported used_percentage preserved before reconciliation
// HasHostUsedPct bool    `json:"-"`
// HasHostUsed    bool    `json:"-"`

// TokenStats adds (Layer 1 unified API dimensions):
// UncachedInput int64 `json:"uncachedInput,omitempty"` // prompt input excluding cache read/write
// Reasoning     int64 `json:"reasoning,omitempty"`     // thinking/reasoning tokens (subset of Output, never double-counted in Total)

type OrchestratorContextInfo struct {
    PlannerLimit  int64  `json:"plannerLimit,omitempty"`
    ExecutorLimit int64  `json:"executorLimit,omitempty"`
    ActiveRole    string `json:"activeRole,omitempty"` // "planner" | "executor" | ""
}

type ContextTokenBreakdown struct {
    Source        string `json:"source,omitempty"` // "agy_db"
    System        int64  `json:"system,omitempty"`
    Tools         int64  `json:"tools,omitempty"`
    MCP           int64  `json:"mcp,omitempty"`
    Rules         int64  `json:"rules,omitempty"`
    Skills        int64  `json:"skills,omitempty"`
    Subagents     int64  `json:"subagents,omitempty"`
    Messages      int64  `json:"messages,omitempty"`
    Workflows     int64  `json:"workflows,omitempty"`
    Plugins       int64  `json:"plugins,omitempty"`
    Flows         int64  `json:"flows,omitempty"`
    FixedOverhead int64  `json:"fixedOverhead,omitempty"` // sum of all 9 non-message categories
    Total         int64  `json:"total,omitempty"`
}

type ContextDiagnostics struct {
    BudgetMode              string                   `json:"budgetMode,omitempty"`              // "autoCompact" | "physical"
    PhysicalLimit           int64                    `json:"physicalLimit,omitempty"`
    PhysicalLimitSource     string                   `json:"physicalLimitSource,omitempty"`
    EffectiveLimit          int64                    `json:"effectiveLimit,omitempty"`
    EffectiveLimitSource    string                   `json:"effectiveLimitSource,omitempty"`    // "override" | "host" | "agy_db" | "agy_db_orchestrator" | "agy_override" | "claude_env" | "claude_settings" | "claude_default" | "pi_settings" | "pi_default" | "codex_config" | "codex_default" | "disabled" | "unknown"
    AutoCompactDisabled     bool                     `json:"autoCompactDisabled,omitempty"`
    OverrideRaw             string                   `json:"overrideRaw,omitempty"`
    ReconcileState          string                   `json:"reconcileState,omitempty"`          // "authoritative" | "override" | "compacted_estimated" | "compacted_unknown" | "stdin_pct_only" | "physical_mode" | "degraded"
    CompactedActive         bool                     `json:"compactedActive,omitempty"`
    CompactionEstimatedUsed int64                    `json:"compactionEstimatedUsed,omitempty"`
    ProviderInputTokens     int64                    `json:"providerInputTokens,omitempty"`
    Orchestrator            *OrchestratorContextInfo `json:"orchestrator,omitempty"`
    TokenBreakdown          *ContextTokenBreakdown   `json:"tokenBreakdown,omitempty"`
}
```

纯领域函数契约：
- `ParseAgyAutoCompactOverride(raw string, nominalWindow int64) (tokens int64, normalizedLabel string, ok bool)`：去除首尾 ASCII 空格/制表符后，拒绝任意 ASCII 控制字符（`< 0x20` 或 `0x7f`）、空串或长度 `> 32`；使用 `math/big.Int` 精确十进制向下取整：
  1. 百分比 `^(\d+)(?:\.(\d+))?%$`：严格 `(0, 100]%`（拒 `0%`、`100.1%`、整数段 `> 100`）；须已知 `nominalWindow > 0` 计算 `floor(scaled * nominalWindow / (100 * 10^fracLen))`，否则返 `ok=false`；
  2. 大小写不敏感十进制缩写 `^(\d+)(?:\.(\d+))?([kKmM])$`（`K=1_000`, `M=1_000_000`）；
  3. 纯整数 `^(\d+)$`。
  校验 `1 <= tokens <= 0xffff_ffff` 且已知 `nominalWindow > 0` 时 `tokens <= nominalWindow`，越界直接返 `ok=false`（绝不截断）；`normalizedLabel` 返回规范化无首尾空白且单位大写的表达式（如 `"800K"`、`"0.5M"`、`"75.5%"`、`"700000"`）。
- `ReconcileContextBudget(in ContextReconcileInput) (MetricRatio, ContextDiagnostics)`：四宿主共享的无 IO 纯函数，按 `BudgetMode` 与下方精确规则产出权威 `MetricRatio` 与 `ContextDiagnostics`。

### 3. Agy SQLite 表结构、Protobuf 线格式与吞吐/对账规范（`internal/adapter/outbound/collector/agydb/`）

1. **目标表与列（经 Page 1 `sqlite_schema` 动态解析 `CREATE TABLE` 映射列位，识别 `INTEGER PRIMARY KEY` 绑定至 cell `rowid`）**：
   - `gen_metadata`：`idx`（整型主键）、`data`（BLOB，单行超 `16 MiB` 跳过）；增量扫描时 `COUNT(*) >= cachedCount` 查 `idx >= maxCachedIdx`（重读尾行防原地更新），否则全扫。
   - `steps`：`idx`（整型主键）、`step_type`（`15=PLANNER`, `23=CHECKPOINT`）、`status`（`3=DONE`, `6=CANCELED`）、`step_payload`（BLOB）。
2. **Protobuf 线格式精确字段表（上限 `16 MiB`、varint `<= 10` 字节、递归深度 `<= 32`、拒绝 wire type `3/4` 或 `>5`）**：
   - **`gen_metadata.data` 外层消息**：
     - `1` (`wt=2`, `ChatModel`，缺失或空则整行跳过)：跳过 `1.1/1.2/1.8/1.10/1.16` 重载荷；`1.3` (`wt=0` varint `modelEnum`)；`1.4` (`wt=2` `Usage`：`2=in` 未缓存输入, `3=out` 含推理总输出, `4=cw` 缓存写, `5=cr` 缓存读, `9=think` 推理子集, `10=resp`，全 `wt=0`)；`1.9` (`wt=2`) → `1.9.10` (`wt=2` `CtxWindow`：`1=ctxUsed` `wt=0`, `2=truncationReason` `wt=0`, `3=TokenBreakdown` `wt=2` 仅 `idx==maxIdx` 解码, `4=ctxMax` `wt=0`)；`1.11` (`wt=2` `Duration` `ttft`：`1=seconds` `wt=0`, `2=nanos` `wt=0`)；`1.12` (`wt=2` `Duration` `stream`：同 `1.11`)；`1.14` (`wt=0` `retries`)；`1.17` (`wt=2` repeated `RetryInfo`：`2` `Usage` 读 `3=out`，若 `nonZeroOutAttempts >= 2` 置 `quarantinedRate=true`，仅隔离吞吐率、不排除上下文与 TTFT；`3` UTF-8 `errorText` 仅内存检查不落盘)；`1.19` (`wt=2` UTF-8 `responseModel`)；`1.20` (`wt=2` repeated `KeyValue` `1=key, 2=value`：解析 `last_step_index` 为整型 `stepIdx` 及 `model_enum` 备选)；`1.21` (`wt=2` UTF-8 `displayName`)。
     - 外层 `2`（`wt=2` packed varint 或 `wt=0` repeated varint）：`step_indices` → 取最小值 `minStepIdx`（**不读 `1.18`**）。
     - 外层 `3`（`wt=2` `PlannerConfig`，仅 `idx==maxIdx` 解码）：`3.1` (`wt=0` varint `planModelEnum`)、`3.60` (`wt=2`) → `3.60.1` (`wt=0` varint `execModelEnum`)（**均为 varint 枚举，非字符串**）。
     - 外层 `5`（`wt=2` UTF-8 `generationError`）：非空且包含 `"cancel"` 或 `"abort"`（大小写不敏感）时置 `canceled=true`（不计入 `avgTps`，不落盘原文本）。
   - **`TokenBreakdown`（`1.9.10.3`）**：repeated `1` (`wt=2` `TokenGroup`：`1=name` UTF-8, `2=tokenType` `wt=0` `1=system, 2=tools, 3=rules, 4=mcp, 5=skills, 6=subagents, 7=messages, 8=workflows, 9=plugins, 10=flows`；`0` 按 `name` 映射含 `"Legacy workflows"->"workflows"`，未知归 `system`；`4=numTokens` `wt=0`；`5` repeated `ChildTokenGroup`：`1=childName` UTF-8, `3=childTokens` `wt=0`)。顶层为 `Tools(2)` 时累加 `strings.HasPrefix(childName, "mcp_")` 的 `mcpChildTokens`，执行 `mcpPart = min(numTokens, mcpChildTokens)`，计入 `MCP += mcpPart`、`Tools += max(0, numTokens - mcpPart)`；`FixedOverhead` 为除 `Messages` 外其余 9 项之和。
   - **`steps.step_payload`（`step_type == 23` `CHECKPOINT`）**：外层 `30` (`wt=2`) 内提取 `30.5`（UTF-8 摘要）、全部 repeated `30.30` → `.1`（UTF-8）与全部 repeated `30.31` → `.1`（UTF-8），**将全部解码出的 UTF-8 字节长度累加求和**计算 `max(1, floor((utf8Bytes + 2) / 3))`（若三者均未解出非空文本，回退 `max(1, floor((len(step_payload) + 2) / 3))`）。
   - **`CompactedActive` 判定与清除**：取最大 `idx` 的 `step_type == 23` 行 `ckpt`；若 `lastGenRow.stepIdx >= 0` 则当 `ckpt.idx > lastGenRow.stepIdx` 为真，否则当 `steps` 中不存在 `idx > ckpt.idx && step_type == 15 && status == 3` 的行时为真；出现后续完成 Planner 步或更高 `last_step_index` 的生成行后自动清除。
3. **Orchestrator 双角色与非 Orchestrator 切模型检测**：
   - Orchestrator 判定：`tail.execModelEnum > 0` OR `lastRow.modelEnum ∈ {1667, 1669}` OR `strings.HasPrefix(strings.ToLower(activeModelName), "orchestrator")`。
   - 角色归属：`tail.execModelEnum > 0` 时 `modelEnum == execModelEnum -> "executor"`、`modelEnum == planModelEnum -> "planner"`；否则旧枚举 `1667 -> "planner"`、`1669 -> "executor"`。双角色均有正 `ctxMax` 时 `EffectiveLimit = min(plannerCtxMax, executorCtxMax)`（仅见过单角色取该角色 `ctxMax`，否则 `0`），禁用单角色 override 采纳；`ctxUsed`、`providerInputTokens`、`ActiveRole` 与 `TokenBreakdown` 始终取最新尾行（`maxIdx`）。
   - 非 Orchestrator 切模型检测：`canonicalModelFamily` 剥离渠道前缀与括号/版本变体后缀提取模型家族（未识别时保留 `<= 512` 字节规范小写名）；当 `lastGenRow`（取 `responseModel > displayName`）的规范家族同时不等于当前活动 `state.Model.ID` 与 `state.Model.DisplayName` 的规范家族时判为 `modelSwitched = true`。
4. **Agy DB 吞吐率与 TTFT 精确公式**：
   - `isBurst := ttftSec > streamSec && (streamSec < 0.5 || float64(out)/streamSec > 400.0)`
   - `isTailFlush := streamSec < 1.5 && (ttftSec+streamSec > 0) && (streamSec/(ttftSec+streamSec) < 0.06) && out >= 500`
   - `effSec := streamSec`；若 `quarantinedRate || streamSec <= 0 || isBurst || isTailFlush` 则 `effSec = ttftSec + streamSec`；分母下限 `0.5s`（对齐 `SpeedMinEffectiveDenomMs = 500ms`）；`out <= 0` 或 `ttftSec+streamSec <= 0` 跳过。
   - `CurrentTokSec = float64(out) / effSec`（最新有效行，`CurrentProvenance = "measured"`）；`SessionAvgTokSec` 在所有非 `canceled`、非 `quarantinedRate` 且 `out > 0` 的有效行 `count >= 2` 时取 `sum(out) / sum(effSec)`；`TTFTMs = round(ttftSec * 1000)`（最新有效行 `ttftSec > 0` 标 `"measured"`，否则 `"unavailable"`）。
5. **Agy 对账状态机精确优先级（`BudgetMode == "autoCompact"`）**：
   - (1) `!agyLocalDbEnabled || dbReadFailed || genCount == 0`：有合法 `AGY_CLI_AUTO_COMPACT_OVERRIDE` 且 `hasUsed` → `override`（`used / overrideTokens`）；否则有 `HasHostUsedPct` → `stdin_pct_only`（纯 `%`，隐藏分母）；否则 → `degraded`（`?`）。
   - (2) `genCount > 0` 且（非 Orchestrator `modelSwitched` OR `nominalWindow > 0 && sqliteCtxMax > nominalWindow`）：有 `HasHostUsedPct` → `stdin_pct_only`，否则 → `degraded`。
   - (3) `CompactedActive == true`：`used = fixedOverhead + max(1, summaryEstimate)`（无 breakdown 时 `fixedOverhead = max(0, preIn - preCtxUsed)`）；`sqliteCtxMax > 0` → `compacted_estimated`（`Estimated=true` 标 `~`）；`sqliteCtxMax == 0` → `compacted_unknown`（`Estimated=true, HasPct=false, UsedUnknown=true`，隐藏压缩前陈旧 `HostUsedPct`）。
   - (4) 非压缩且 `sqliteCtxMax == 0`：有 `HasHostUsedPct` → `stdin_pct_only`，否则 → `degraded`。
   - (5) 非 Orchestrator、非压缩、有 `HasHostUsedPct` 且 `effectiveUsed = max(sqliteCtxUsed, providerInputTokens) > 0` 时执行 `/resume` 对账（`sqlitePct = min(100, effectiveUsed*100/sqliteCtxMax)`、`nominalPct = nominal>0 ? min(100, effectiveUsed*100/nominal) : -1`）：
     - Override 采纳（`overrideTokens > 0 && overrideTokens != sqliteCtxMax`）：令 `overridePct = min(100, effectiveUsed*100/overrideTokens)`、`overrideErr = |hostPct - overridePct|`、`sqliteErr = |hostPct - sqlitePct|`；若非老主机物理窗（`!(nominalPct >= 0 && |hostPct - nominalPct| <= max(1.5, overrideErr*2))`）且 `|overridePct - sqlitePct| >= 2.0` 且 `overrideErr <= max(2.0, overridePct*0.12)` 且 `overrideErr*2.5 < sqliteErr` → `override`（`Limit = overrideTokens`, `EffectiveLimitSource = "agy_override"`）。
     - Override 抬升/取消失配：若非老主机物理窗（`!(nominalPct >= 0 && |hostPct - nominalPct| <= max(1.0, nominalPct*0.25))`）且 `sqlitePct - hostPct >= 4.0` 且 `sqlitePct > 0 && hostPct/sqlitePct <= 0.85` → `stdin_pct_only`。
   - (6) 其余 → `authoritative`（`Used = effectiveUsed`, `Limit = sqliteCtxMax`, `EffectiveLimitSource = "agy_db"` 或 `"agy_db_orchestrator"`, `PctSource = "derived"`）。
6. **`agydb` 与 `transcript`/Hook 并行合并顺序无关优先级（在 `EvaluateTelemetryReadOnly` 执行）**：
   - **Speed/TTFT**：`agydb` 产出有效速度样本（`AgyDB.Speed != nil && CurrentTokSec > 0`）时采用 `AgyDB.Speed` 且跳过 Hook 步匹配覆盖；否则回退既有 Hook 步区间匹配（`TTFTProvenance = "unavailable"`）。
   - **Tokens & Reasoning**：`TokenStats.Reasoning` 为所有非 `canceled` DB 行 `Usage.think` 累加值（取 `max(Tokens.Reasoning, AgyDB.CumulativeReasoning)`，永不计入 `Total`）；`UncachedInput`/`CacheRead`/`CacheWrite`/`Input`/`Output`/`Total` 保留 `transcript`（含子代理）较大值，`agydb` 仅在缺失或更大时补齐。
   - **Compactions**：`Session.Compactions = max(Session.Compactions, AgyDB.CompactionCount)`。

## ADDED Requirements

### Requirement: `context.budgetMode` 与 `behavior.agyLocalDb` 配置契约及单调安全门控

The configuration system SHALL support `context.budgetMode` (`"autoCompact"` default or `"physical"`, overridable at global, workspace `.agent-hud.jsonc`, and `hostOverrides.<host>`) and `behavior.agyLocalDb` (boolean, default `true`, overridable at global and `hostOverrides.<host>`, strictly monotonic-tightening only in workspace `.agent-hud.jsonc` with `config.SecurityWarning` on blocked relaxation, and fail-closed `false` on any config `loadErr != nil`), exposed consistently across JSON Schema, `ConfigService.Get` defaults, `config get/set/unset`, and `config apply --patch-json/--patch-stdin`.

#### Scenario: 配置读写、校验、工作区防放宽与配置损坏 Fail-Closed

- **GIVEN** 全局配置设置了 `behavior.agyLocalDb = false` 且未设置 `context.budgetMode`
- **WHEN** 依次执行：(a) `config get context.budgetMode` 与 `config get behavior.agyLocalDb`；(b) 工作区 `.agent-hud.jsonc` 声明 `{"context":{"budgetMode":"physical"},"behavior":{"agyLocalDb":true}}` 并执行配置合并；(c) 全局或工作区配置解析损坏（触发 `loadErr != nil`）；(d) 执行 `config set context.budgetMode=invalid`
- **THEN** (a) 分别返回 `"autoCompact"` 与 `"false"`；(b) 合并后生效 `context.budgetMode == "physical"`，但 `behavior.agyLocalDb` 保持 `false` 并记录 `config.SecurityWarning`；(c) 加载异常时 fail-closed 强制 `AgyLocalDbEnabled() == false`；(d) 返回非零校验错误

### Requirement: 零依赖纯 Go Zero-Mutation 只读 SQLite3 B-tree 与 WAL 帧解析

When reading Agy `<agyCLIDir>/conversations/<convId>.db`, the pure-Go read-only SQLite reader SHALL verify symlink-free regular-file containment inside `<agyCLIDir>/conversations/` (using `O_RDONLY | O_NOFOLLOW` + `fstat` dev/ino match on POSIX, and `Lstat` reparse-point check + `EvalSymlinks` root containment on Windows), apply committed WAL frames validated by header salt and cumulative checksum (stopping at the first invalid frame and discarding uncommitted trailing frames), traverse standard rowid Table B-trees with overflow chains via Page 1 `sqlite_schema` column mapping to read `gen_metadata` and `steps`, verify pre/post file version snapshots across `.db` and `-wal` (retrying up to 4 times within 200ms and 128 MiB cap), use joint `.db` + `-wal` change signatures for SWR stale bypass, and NEVER create or modify `-shm`, `-wal`, `-journal`, or `/tmp` copies.

#### Scenario: 真实 `sqlite3` WAL 叠加、WAL reset、未提交尾帧、SWR WAL 穿透与大 BLOB Overflow 差分一致

- **GIVEN** 使用系统 `sqlite3` CLI 创建启用 `PRAGMA journal_mode=WAL` 的真实数据库，包含 `gen_metadata` 与 `steps` 表，写入多级 Table B-tree 记录、`> 64 KiB` 跨多页 overflow BLOB、经历一次 WAL checkpoint + WAL reset（新 salt 覆盖旧帧头部且残留历史帧尾部），以及末尾一组未提交事务帧（`dbSize == 0`）；随后在 `.db` mtime 不变的情况下仅向 `-wal` 追加一条新已提交行
- **WHEN** 先后通过纯 Go 只读解析器及 `SWRCoordinator` 读取该数据库，并比对宿主目录文件列表与 mtime/inode
- **THEN** 首次解析出的 `gen_metadata` 与 `steps` 行数、rowid 与 BLOB 字节与真实 `sqlite3` 查询结果逐字节一致（自动忽略旧 salt 残留与未提交尾帧）；追加 WAL 后 `SWRCoordinator` 立即穿透陈旧缓存读到新增行；全过程宿主目录未新建或修改任何 `-shm`/`-wal` 文件、未在 `/tmp` 生成数据库副本

#### Scenario: 并发撕裂重试与非常规格式及符号链接逃逸 Fail-Closed 降级

- **GIVEN** 分别构造：(a) 指向 `<agyCLIDir>/conversations/` 外部的符号链接 `.db` 或 `-wal`；(b) `WITHOUT ROWID` 表；(c) 存在非空 `-journal` 热日志的 rollback 模式数据库；(d) 扫描期间通过钩子模拟文件 mtime/尾字节连续 4 次变更
- **WHEN** 执行 `agydb` 采集器读取
- **THEN** 四种情况均返回降级/错误而不崩溃、不读取越界或撕裂数据，且 `RenderService` 静默降级至现有 `stdin + transcript.jsonl` 并返回退出码 `0`

### Requirement: Agy Protobuf 对话指标、Orchestrator 双角色、压缩估算、10 类 Breakdown 与原生 TTFT/吞吐采集

When `agydb` decodes `gen_metadata.data` and `steps.step_payload` per Section 3 of Key Interfaces & Data Contracts using the zero-dependency Protobuf wire decoder, it SHALL extract Orchestrator dual-role limits (`min(planner, executor)` with latest tail row for `ctxUsed`/`ActiveRole`/`TokenBreakdown`), post-compaction `~` usage (`fixedOverhead + max(1, floor((utf8Bytes + 2) / 3))`), 10-category `TokenBreakdown` (`mcp_` child splitting from `Tools` into `MCP`), cumulative `Reasoning` (`1.4.9`), and native measured TTFT and buffered/tail-flush/quarantine-guarded throughput; persist only numeric/sanitized metadata into managed `FileCache` bucket `"agydb"` (registered in `managedCacheBuckets`) keyed by `versionTag` without ever persisting summary plaintext or raw error text; and fall back to Hook step-range speed whenever DB yields no valid speed samples or is disabled.

#### Scenario: Agy 正常会话、Orchestrator 双角色与 10 类 TokenBreakdown 拆分

- **GIVEN** 构造合法 Agy SQLite DB：包含 `planner`（`modelEnum=1667`, `ctxMax=512_000`, `ctxUsed=180_000`, `in=190_000, cr=10_000, cw=0, out=1200, think=300`, `ttft=1.2s, stream=4.0s`）与 `executor`（`modelEnum=1669`, `ctxMax=480_000`, `ctxUsed=200_000`, `in=180_000, cr=40_000, cw=5_000, out=900, think=200`, `ttft=0.8s, stream=3.0s`），尾行含 `TokenBreakdown`（`Tools=30_000` 内含子组 `mcp_github=12_000`、`System=15_000`、`Messages=155_000`）且 `3.1=1667, 3.60.1=1669`
- **WHEN** 在默认 `context.budgetMode = "autoCompact"` 下执行渲染与 `agent-hud -p --json`
- **THEN** `Context.Limit == 480_000`（`EffectiveLimitSource == "agy_db_orchestrator"`）、`Context.Used == 225_000`（`max(200_000, 180_000+40_000+5_000)`）、`Tokens.Reasoning == 500`、`TokenBreakdown.Tools == 18_000` 且 `TokenBreakdown.MCP == 12_000`、`Speed.TTFTMs == 800`（`"measured"`）、`Speed.CurrentTokSec == 300`（`"measured"`），且 `agydb` 缓存文件不含任何摘要正文或原始错误明文

#### Scenario: Agy `CHECKPOINT` 压缩后估算、`versionTag` 缓存命中与后续 Planner 清除压缩态

- **GIVEN** 上述 DB 新增 `steps`（`step_type=23`, `idx > lastRow.stepIdx`），`step_payload` `30.5` 含 9,000 字节 UTF-8 摘要（无后续 `step_type=15, status=3`），前序尾行 9 项固定分项合计 `45_000`；随后再追加一条新完成 `PLANNER` 步与新 `gen_metadata` 行
- **WHEN** 压缩后首次渲染、未修改 DB 二次渲染、以及新 `PLANNER` 步后第三次渲染
- **THEN** 首次产出 `CompactedActive == true`、`Context.Estimated == true`、`Context.Used == 48_000` 并带 `~` 前缀；二次命中 `versionTag` 缓存（DB 页读取次数为 `0` 且缓存无摘要明文）；第三次 `CompactedActive == false` 且 `Context.Estimated == false`

#### Scenario: Agy 缓冲突发隔离吞吐率，禁用 DB 或无有效速度样本时回退 Hook 步匹配

- **GIVEN** (a) Agy DB 最新行含 `out=800, ttft=3.0s, stream=0.2s`（触发 `isBurst`）；(b) `behavior.agyLocalDb = false` 或 DB 全为 `canceled`/无输出行，且存在有效 Hook `PreInvocation`/`PostInvocation` 与 `transcript.jsonl` `PLANNER_RESPONSE`
- **WHEN** 分别执行遥测评估
- **THEN** (a) 吞吐率使用整轮耗时 `800 / (3.0 + 0.2) = 250 tok/s`，`TTFTMs == 3000`；(b) 速度回退既有 Hook 步区间匹配且 `TTFTProvenance == "unavailable"`（当 `behavior.agyLocalDb == false` 时 `agydb` 零磁盘读取）

### Requirement: `AGY_CLI_AUTO_COMPACT_OVERRIDE` 精确大整数解析与上下文预算对账状态机

When reconciling Agy context budget in `autoCompact` mode, the domain reconciler SHALL parse `AGY_CLI_AUTO_COMPACT_OVERRIDE` via exact `math/big.Int` decimal floor arithmetic (rejecting control characters, lengths `> 32`, and out-of-range values without clamping), execute the 6-step priority reconciliation table defined in Section 3 (including `behavior.agyLocalDb = false` -> `stdin_pct_only` pure `%`, cold start, non-Orchestrator model family switch, `ctxMax > nominalWindow`, `/resume` override adoption and override-lift mismatch), and NEVER substitute `nominalWindow` as `EffectiveLimit` or fabricate `used = pct * limit`.

#### Scenario: `AGY_CLI_AUTO_COMPACT_OVERRIDE` 精确取整、越界拒绝、无 DB 降级与切模型纯 `%`

- **GIVEN** 名义物理窗口 `nominal = 1_048_576`
- **WHEN** 分别测试：(a) `AGY_CLI_AUTO_COMPACT_OVERRIDE="75.5%"`、`"0.5m"`、`"800K"`；(b) `"105%"`、`"2000000"`、`"0%"`、`"80%\n"`；(c) `behavior.agyLocalDb = false` 无 override，stdin 含 `current_usage=289_400, context_window_size=1_048_576, used_percentage=61`；(d) `behavior.agyLocalDb = false` 但设 `AGY_CLI_AUTO_COMPACT_OVERRIDE="800K"` 且 stdin 含 `current_usage=200_000`；(e) DB 上一行为 `gemini-4`（`ctxMax=512_000`）而当前活动模型切换为 `claude-opus` 且 stdin 给 `used_percentage=22`
- **THEN** (a) 分别解析为 `791_674` (`"75.5%"`)、`500_000` (`"0.5M"`)、`800_000` (`"800K"`)；(b) 全部拒绝返回 `ok=false`；(c) 进入 `stdin_pct_only` 渲染纯 `61%`（隐藏 `/1M`，`ContextDiagnostics.PhysicalLimit == 1_048_576`）；(d) 进入 `override` 渲染 `25% 200k/800k`；(e) 进入 `stdin_pct_only` 渲染纯 `22%`

### Requirement: 四端统一 `agent-hud -p` 上下文诊断、分层 Token Breakdown 与 `--plain` 完整对齐

When `agent-hud -p` / `inspect` renders a session in TUI, `--plain`, or `--json` mode, `InspectService` SHALL resolve `effProfile` (with fail-closed `behavior.agyLocalDb` gating) before running read-only `supplementState`, preserve snapshot-captured `ContextDiagnostics` (`OverrideRaw`, `AutoCompactDisabled`, `Orchestrator`, `TokenBreakdown`) when standalone inspect lacks original host env vars while re-projecting if `context.budgetMode` changed or fresh read-only probes arrived, and display without any disk writes: (1) context budget reconciliation summary; (2) Layer 1 unified API token breakdown across all 4 hosts (`total`, `uncachedInput`, `cacheRead`, `cacheWrite`, `output`, `reasoning` subset when `> 0`, cache hit rate); (3) Layer 2 Agy DB 10-category `TokenBreakdown` when present; and (4) `Tokens` and `MCP` sections in `--plain` parity with TUI, with all strings redacted via `RedactExternalDTO` and all new UI labels synchronized across all 5 locale catalogs (`en`, `zh-CN`, `zh-TW`, `ja`, `ko`).

#### Scenario: `agent-hud -p` 零写盘、保留快照诊断、门控 `agyLocalDb=false`、脱敏与 5 语键对齐

- **GIVEN** 存在已落盘且含 `ContextDiagnostics`（Agy 10 类 `TokenBreakdown` + Orchestrator 双角色 + 含凭据样式 `OverrideRaw`）的 `SessionSnapshot`，以及含 `reasoning` 与 `MCP` 的 Codex/Pi 快照；独立终端无原宿主环境变量
- **WHEN** 分别在 `behavior.agyLocalDb = true` 与 `behavior.agyLocalDb = false` 下运行 `agent-hud -p --plain`、`--json` 与 TUI `InspectModel`（底层 `ReadOnlyCacheStore`），并校验 5 语词典键集合
- **THEN** 全程零文件写入；`behavior.agyLocalDb = false` 时 `agydb` 零磁盘读取；快照里的 `TokenBreakdown`、`Orchestrator` 与 `OverrideRaw` 不被无 env 的重算抹除且经 `RedactExternalDTO` 全量脱敏；`--plain` 与 TUI 均完整展示上下文预算对账、`Tokens`（含 `uncached` 与 `reasoning` 子集）、Agy 10 类 `TokenBreakdown` 与 `MCP`；5 语词典键集合完全一致

## MODIFIED Requirements

### Requirement: 四宿主上下文窗口归一化、自动压缩对齐与禁止反推 `used`（取代 `2026-12-25-02` Agy 仅物理窗口约定并修复 Claude/Pi/Codex 语义错位）

Across all four hosts (`agy`, `claude`, `pi`, `codex`) and `RenderFallback`, the context normalization and reconciliation pipeline SHALL preserve `PhysicalLimit` decoupled from `cost.enabled` (`pricing.overrides.<m>.contextWindow > host > model_tag > catalog > builtin`), preserve raw `HostUsedPct`, SHALL NEVER fabricate `Context.Used` via `used_percentage × limit` when the host omits or nulls current usage, and SHALL compute `Context.Limit` and `Context.UsedPct` according to `context.budgetMode`:
- **显式 `pricing.overrides.<model>.contextWindow` 交互**：覆写 `PhysicalLimit`；在 `physical` 模式下直接作分母并重算百分比；在 `autoCompact` 模式下若宿主无显式自动压缩覆写配置且无权威 Agy DB `ctxMax`，优先作 `EffectiveLimit`（`EffectiveLimitSource = "override"`）并重算百分比；若存在显式宿主自动压缩覆写则以该覆写物理窗口作为 `nominalWindow` 参与计算与封顶。
- **Claude Code**：解析 `DISABLE_AUTO_COMPACT`/`DISABLE_COMPACT`、`CLAUDE_CODE_AUTO_COMPACT_WINDOW`（`>= 100_000`，支持整数与十进制 `K`/`M`，钳制至 `<= PhysicalLimit`）> `settings.json`（`modelSettings[model].autoCompactWindow` > 顶层 `autoCompactWindow`）、`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`（`(0, 100]` 仅下调；无显式窗口且 `PhysicalLimit >= 1_000_000` 时基准窗切回 `PhysicalLimit`，否则默认 `auto` 窗在 `PhysicalLimit >= 1_000_000` 为 `400_000`、`< 1_000_000` 为 `PhysicalLimit`）。在 `autoCompact` 模式下当 `hasUsed && used > 0 && HasHostUsedPct && hostPct > 0` 时按容差 `max(1.5, pct*0.05)` 依次对账 `candidateWindow` 与 `PhysicalLimit`（命中前者标 `claude_env`/`claude_settings`/`claude_default`，命中后者标 `host`，均失配降级 `stdin_pct_only` 纯 `%`）；`used == 0` 直接采用 `candidateWindow`；`current_usage == nil && used_percentage == 0` 标 `UsedUnknown=true, HasPct=true, UsedPct=0`（输出纯 `0%` 且阻止旧 transcript 行回填覆盖显式 `0%`）；`current_usage == nil && used_percentage == nil` 维持诚实 `?`；`physical` 模式按 `used / PhysicalLimit` 派生百分比。
- **Pi**：两端环境白名单同步放行 `PI_CODING_AGENT_DIR`；按字段级合并全局 `${PI_CODING_AGENT_DIR:-~/.pi/agent}/settings.json` 与工作区 `<cwd>/.pi/settings.json` 的 `compaction.{enabled, reserveTokens, modelOverrides}`（默认 `enabled=true, reserveTokens=16384`，支持显式 `reserveTokens: 0`）；在 `autoCompact` 模式下且 `enabled && PhysicalLimit > reserveTokens` 时以 `PhysicalLimit - reserveTokens` 为 `EffectiveLimit` 重算百分比（`enabled=false` 时回退 `PhysicalLimit`）；压缩后 `tokens == null && percent == null` 维持诚实 `?`；透传 `entry.message.usage.reasoning` 至 IPC `usage.reasoning_tokens` → `TokenStats.Reasoning`。
- **Codex CLI**：读取 `${CODEX_HOME:-~/.codex}/config.toml` 顶层及活动 `[profiles.<profile>]` 的 `model_context_window`（优先级位于 rollout `info.model_context_window` 之后、`model_tag` 之前）与 `model_auto_compact_token_limit`；在 `autoCompact` 模式下以 `min(model_auto_compact_token_limit, floor(PhysicalLimit * 9 / 10))`（无配置时 `90%`）为 `EffectiveLimit`；rollout `token_count` 当 `last_token_usage` 的 `input_tokens == 0 && output_tokens == 0 && total_tokens > 0` 时识别为压缩后估算，回填 `Context.Used = total_tokens` 并置 `Context.Estimated = true`（可覆盖 stdin 压缩后瞬态 `used_tokens == 0`，并在下一轮 `input_tokens > 0` 时自动清除 `Estimated`）；同步归一化 `UncachedInput` 与 `Reasoning`（不双算入 `Total`）。
- **Antigravity CLI**：按 Section 3 状态机执行 `autoCompact` 对账；`physical` 模式以 `PhysicalLimit` 派生百分比（保留 512k `provisional` 防误缩规则）。

#### Scenario: Claude Code 1M 模型对账、显式窗口覆写、`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` 与空/0% 守卫

- **GIVEN** Claude Code stdin 上报 `model.id = "claude-sonnet-5"`, `context_window_size = 1_000_000`, `current_usage = 320_000`, `used_percentage = 80`
- **WHEN** 分别测试：(a) 默认 `autoCompact` 无覆写；(b) `context.budgetMode = "physical"`；(c) `autoCompact` 下 `used_percentage = 53`（未知 CLI `--autocompact 600K`）；(d) `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE="50"` 且 `used_percentage = 64`；(e) `claude-sonnet-4-6`（`200k/100k/50%`）配置 `pricing.overrides.*.contextWindow = 1_000_000`（无 Claude 自动压缩覆写）；(f) 压缩后 `current_usage = null, used_percentage = 0` 且旧 transcript 含 150k 历史行；(g) 压缩后 `current_usage = null, used_percentage = null`
- **THEN** (a) 命中 `400_000` 显示 `80% 320k/400k`；(b) 物理模式显示 `32% 320k/1M`；(c) 失配诚实降级纯 `53%`；(d) 1M 基准 × 50% = `500_000` 且与 `64%` 对齐，显示 `64% 320k/500k`；(e) 显式模型窗口覆写生效显示 `10% 100k/1M`；(f) 渲染纯 `0%` 且阻止旧 transcript 150k 回填；(g) 维持 `UsedUnknown=true` 展示 `?`

#### Scenario: Pi 全局/工作区字段级合并 `compaction`、Daemon 白名单与 `reasoning_tokens`

- **GIVEN** Pi 会话使用 `anthropic/claude-sonnet-4-5`（`contextWindow = 200_000`），当前 `used_tokens = 91_808`，`entry.message.usage.reasoning = 1_200`；全局 `${PI_CODING_AGENT_DIR}/settings.json` 与工作区 `<cwd>/.pi/settings.json` 分别配置 `compaction`
- **WHEN** 分别测试：(a) 无配置默认 `reserveTokens = 16_384`；(b) 全局设 `reserveTokens = 20_000`、工作区设 `modelOverrides["anthropic/claude-sonnet-4-5"].reserveTokens = 30_000`；(c) 设显式 `reserveTokens = 0`；(d) `compaction.enabled = false`；(e) 经 Daemon IPC 发送含 `PI_CODING_AGENT_DIR` 的请求；(f) `session_compact` 后 `getContextUsage()` 返回 `{tokens: null, contextWindow: 200_000, percent: null}`
- **THEN** (a) `EffectiveLimit == 183_616`、`UsedPct == 50.0%`；(b) `EffectiveLimit == 170_000`；(c) `EffectiveLimit == 200_000`（`pi_settings`）；(d) `EffectiveLimit == 200_000`（`AutoCompactDisabled == true`）；(e) Daemon 完整保留并透传 `PI_CODING_AGENT_DIR` 至 normalizer；(f) 维持 `UsedUnknown=true` 渲染 `? ?/183.6k`（宽屏）/`?`（窄屏）；非压缩态 `TokenStats.Reasoning == 1_200` 且未重复计入 `Tokens.Total`

#### Scenario: Codex CLI `config.toml` profile 90% 钳制、压缩后覆盖 stdin `0` 标 `~` 与下一轮清除

- **GIVEN** Codex rollout 包含 `model_context_window = 400_000`、`config.toml` 活动 `[profiles.work]` 分别设 `model_auto_compact_token_limit = 380_000` 与 `250_000`；压缩发生时 MCP stdin 报 `used_tokens = 0`，rollout 含 `context_compacted` 及随后 `token_count` 的 `last_token_usage = {input_tokens: 0, output_tokens: 0, total_tokens: 42_000}`；下一轮收到 `last_token_usage = {input_tokens: 55_000, cached_input_tokens: 10_000, output_tokens: 800, reasoning_output_tokens: 300, total_tokens: 55_800}`
- **WHEN** 在默认 `autoCompact` 模式下分别渲染压缩态与下一轮
- **THEN** `380_000` 被向下钳制为 `360_000`、`250_000` 保持 `250_000`；压缩态 rollout 估算成功覆盖 stdin `0`，产出 `Context.Used == 42_000, Context.Estimated == true` 渲染 `~42k/360k`（或 `~42k/250k`）；下一轮自动清除 `Estimated = false`，`Context.Used == 55_000`、`Tokens.UncachedInput == 45_000`、`Tokens.Reasoning == 300` 且未重复计入 `Tokens.Total`

#### Scenario: Claude `minimal` 预设零 Transcript 门控与 Agy 并行采集顺序无关

- **GIVEN** (a) Claude Code 官方会话使用内置 `minimal` 预设且 stdin 提供完整 `current_usage`、`used_percentage` 与 `context_window_size`；(b) Agy 会话启用 `agydb` 与 `transcript` 并行采集
- **WHEN** (a) 执行默认 `Render`；(b) 分别以 `agydb` 先完成与 `transcript` 先完成两种调度顺序执行 `Render`
- **THEN** (a) `transcript.Collector` 调用次数严格为 `0`、`agydb` 零磁盘读取；(b) 两种调度顺序产出的 `CanonicalState.Context`、`ContextDiagnostics`、`Speed`、`Tokens`、`Session.Compactions` 与最终渲染文本完全逐字节一致

### Requirement: 二进制容量友好格式化与压缩估算 `~` 渲染（由固定十进制 `2.1M` 与无估算前缀改为精确 `1M`/`2M` 与 `~` 标注）

When formatting token capacities and `MetricRatio` in the layout engine, `FormatCompactCount` SHALL format exact binary-power capacities `1_048_576` (`1 MiB`) as `"1M"` and `2_097_152` (`2 MiB`) as `"2M"` while preserving existing decimal `B`/`M`/`k` formatting for all other values; AND `formatMetricEx` SHALL prefix `"~"` to the percentage and used-token numerator whenever `MetricRatio.Estimated == true` and `!unknownState`, while maintaining strict zero-overflow single-line degradation across 120-column wide, 76/80-column narrow, and `<76`-column tiny viewports.

#### Scenario: `1_048_576` / `2_097_152` 格式化与 `~` 估算在宽/窄/极窄视口零超宽

- **GIVEN** 分别输入容量 `1_048_576`、`2_097_152`、`2_100_000`、`512_000`，以及带有 `Estimated: true, Used: 61_400, Limit: 512_000, UsedPct: 12.0` 的 `Context`
- **WHEN** 在 120 列宽屏、76/80 列窄屏与 64 列极窄屏渲染 `full`/`compact`/`minimal`/`zen` 预设
- **THEN** `FormatCompactCount` 分别输出 `"1M"`、`"2M"`、`"2.1M"`、`"512k"`；估算态宽屏输出 `~12% ~61.4k/512k`、窄屏/L4 降级输出 `~12%`，所有视口均满足 0 超宽、0 折行、0 尾随空格
