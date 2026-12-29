# 四宿主上下文有效预算与只读本地遥测增强（four-host-context-accuracy-and-telemetry）设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md` 子项目 `#2 four-host-context-accuracy-and-telemetry`。

统一四个宿主（Antigravity CLI `agy`、Claude Code、Pi、Codex CLI）的上下文预算语义与本地遥测准确度：以「有效自动压缩上限」为默认口径（同时支持配置切回「物理窗口」），消除 Claude Code v2.1.336+ / Agy v1.5.30+ 百分比与物理分母错位、修复 Codex 压缩后上下文归零与可用窗口双重折扣问题、补齐 Pi 预留缓冲上限与 `cacheWrite1h` 重复计数缺陷，并以零新增依赖的纯 Go Zero-Mutation 只读 SQLite3/WAL + Protobuf 解析器采集 Agy 本地对话指标，将四端上下文预算对账、分层 Token Breakdown 与压缩/TTFT 诊断统一呈现在 `agent-hud -p`。

**成功标准**：
1. 默认 `context.budgetMode = "autoCompact"` 下，四宿主 `ctx` 进度条、百分比与容量分母统一对齐各自真实有效预算口径（区分宿主状态栏百分比分母与实际触发阈值），冷启动、切模型或无法对齐时诚实降级为纯 `%`（绝不拿物理窗口或 `pct × limit` 伪造分数，且后续兜底逻辑绝不覆盖已降级的纯 `%` 状态）；配置 `context.budgetMode = "physical"`（支持全局、工作区与 `hostOverrides.<host>`，并在 CLI `preview` / TUI Studio 实时生效）即可切回物理窗口且百分比、分数与估算 `~` 标记保持自洽。
2. Agy 在 `behavior.agyLocalDb = true`（默认，且受全局/工作区/IPC/渲染中途重载/Inspect 非放宽版本化锁存全链路隐私门控）下，通过零新增 `go.mod` 依赖、基于 `<agyCLIDir>` → `conversations` 逐级 `os.Root` 句柄链式钉住的纯 Go 只读 SQLite3 B-tree + WAL-frame + Protobuf 流式解析器读取 `<agyCLIDir>/conversations/<convId>.db`（`gen_metadata` 与 `steps`），在单一共享操作预算（`ctx`/`200ms`/`128 MiB`/分配上限）下准确输出有效 `ctxMax`（含 Orchestrator `planner`/`executor` 双角色取 `min`）、`max(ctxUsed, providerInputTokens)`、压缩后固定开销+摘要 `~` 估算、10 类 `TokenBreakdown` 与原生实测 `ttft`/`stream` 速率；全程不创建/修改宿主目录 `-wal`/`-shm`/`-journal`、不拷贝整库到 `/tmp`、不接触任何凭据；读失败、格式不支持或配置关闭时静默降级至现有 `stdin + transcript.jsonl`。
3. Codex 严格分离原始物理窗口、已缩减 `usable_context_window` 与自动压缩上限（绝不对已缩减窗口二次乘 90%，亦不在物理模式下误将可用窗口覆盖已知原始窗口），压缩后识别 `last_token_usage.total_tokens` 本地估算并带 `~` 前缀展示（在物理模式与后续运行中 Inspect 真实轮次间语义正确），混合 rollout 推理 Token 去重不双算且旧 v3 游标经专用迁移路径补齐遥测而不破坏既有 `SourceGen` 计费水位；Claude Code 独立读取 `settings.json` 与自动压缩环境变量并按模型/通道条件对账区分窗口分母与触发阈值、正确处理压缩后 `null` 与全 0 对象；Pi 严格按精确 `provider/id` 键、字段级继承与工作区信任边界应用 `compaction` 配置、修复 `cacheWrite1h` 重复计数（含旧 `CostState.LockedUsage` 版本化零回算过渡）并透传 `reasoning_tokens`；二进制容量 `1_048_576` 与 `2_097_152` 均精确格式化为 `1M` / `2M`。
4. 状态栏严格维持 `#1 final-hud-v8` 宽/窄/L4/极窄布局与 76/80 列不超宽约束（以及完整上下文+计费关闭下的 Claude 窄屏 `minimal` 与含 stdin effort 宽屏 `minimal` 零 Transcript 扫描门控）；`agent-hud -p`（TUI 弹窗、`--plain` 与 `--json`）完整展示四端上下文预算对账详情、Layer 1 口径自洽的统一 API Token 维度（且绝不导致聚合计费路径重复计费）、Layer 2 Agy 10 类精确分项、压缩态与 MCP，支持无原宿主环境变量下的双向 `budgetMode` 无损重投影，且保持零写盘、全量脱敏与 5 语词典键一致。
5. 全量 Go 测试（含 `-race -shuffle=on`、真实 `sqlite3` CLI 差分测试、SQLite/WAL/Protobuf Fuzz 种子测试、独立构造的非自循环 Protobuf 二进制夹具测试与 `TestASTArchitectureBoundaries`）、Pi 适配器测试及 `CGO_ENABLED=0` 6 平台交叉构建全绿，相对实施前基线无任何 `go.mod`/`go.sum` 新增依赖。

## 非目标

- 不读取任何宿主的 OAuth、Cookie、Token 或账户凭据文件（继续严守零凭据红线）。
- 不引入常驻本地 OTLP 监听端口或修改宿主 OpenTelemetry 配置（Claude Code 与 Codex 的精准 TTFT 仅存在于 OTel，本次保持零监听端口：Pi 原生流式实测、Agy 开启 DB 时原生实测、Claude 沿用多块/thinking 反推估算、Codex 保持 TTFT `unavailable`）。
- 不为 Claude Code 或 Pi 伪造压缩后启发式 Token 估算（两宿主压缩后官方显式返回 `null` 或全 0，维持诚实 `?` 或显式 `0%`）；不为 Pi 或 Codex 伪造类目级 Token Breakdown。
- 不扫描 Agy `conversation_summaries.db`（Agy 子代理继续沿用既有 `.system_generated/subagents/*.json` 采集）。
- 不改动 `#1 final-hud-v8` 既定行骨架、默认模块集合与状态栏无 TTFT 约束（不在状态栏新增 `cmp:N` 徽章或有效/物理双分母文字）。
- 不静默重算历史费用（计费引擎继续沿用 10 维双桶 `CostState` CAS、`SourceGen` 水位、账本 v2 因果 Outbox 与 `cost.enabled` 默认关闭契约；旧 v3 游标遥测升级与 Pi v2 缓存写过渡均严禁回算历史已计费金额）。
- **不可接受的结果（由下方 Scenario 验证）**：
  - 打开 Agy DB/WAL/journal 或执行快速探测时在宿主 `conversations/` 目录生成、修改或触摸 `-shm`/`-wal`/`-journal` 文件，或将整库拷贝至 `/tmp`，或允许符号链接/Windows 重解析点（含目录联接点）逃逸；
  - 将冷启动物理窗口（如 `1M`）伪装为有效压缩上限、在 `!hasUsed` 时用 `used_percentage × limit` 反算虚假 `used`、渲染后置兜底还原已降级的纯 `%` 状态、或在物理模式下抹掉估算数值的 `~` 标记；
  - 工作区 `.agent-hud.jsonc` 放宽全局关闭的 `behavior.agyLocalDb: false`、工作区根 `false` 被全局 `hostOverrides.agy: true` 覆盖、JSONC `null`/非常规大小写别名/重复键静默转为允许、IPC 非默认 `ConfigPath` 绕过全局禁读、旧版未版本化 `SessionSnapshot` / 显式 `--config` 快照 / 未验签脱敏工作区快照 / 根目录不匹配快照触发 `Inspect` 私有 DB 探测、或普通/预备渲染中途配置重载撤权或配置不可读时提前将 DB 遥测写入磁盘缓存/SWR/快照；
  - 新 `TokenStats.Input` 口径导致无 `ModelUsage` 聚合计费路径重复计费缓存 Token，或 Pi `cacheWrite1h` 修正导致已有 `CostState.LockedUsage` 吞掉后续合法 5m 缓存写；
  - Agy DB 摘要正文、`errorText` 或原始未脱敏模型名被写入缓存文件、`SessionSnapshot` 或 `agent-hud -p` 输出；
  - 同 CWD 下不同 Agy 会话在 `SWRCoordinator` 串用缓存、非空 `-journal` 仍返回陈旧 SWR、重试失败尝试的回调观测污染成功尝试结果、或 `agydb` 与 `transcript` 并行调度顺序影响最终渲染结果；
  - 引入任何第三方 SQLite 或 Protobuf 依赖破坏零新依赖与 `CGO_ENABLED=0` 静态体积约束，或违反 `TestASTArchitectureBoundaries` 与 `ADR-0013` 全局两层锁序。

## 关键决策

- **上下文默认口径修订（用户明确决定，取代 `2026-12-25-02` Agy 仅物理窗口决定）**：新增配置项 `context.budgetMode`（枚举 `"autoCompact" | "physical"`，默认 `"autoCompact"`，支持全局、工作区 `.agent-hud.jsonc` 与 `hostOverrides.<host>`，接入 `jsonc/store.go` 大小写无关+防重复键原始 AST 校验拒绝 `null`/空串/非法值/非规范大小写别名，接入 `schemas/config.schema.json` 根级与 `hostOverrideProfile` 双层级，以及 CLI `preview` 与 TUI Studio 实时预览）。取代 `.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/spec/agy-display-and-threshold-accuracy-design.md` 中“Agy 仅维持物理窗口口径”的旧决定；用户随时可设为 `"physical"` 切回物理窗口。
- **有条件放行 Agy 私有对话指标只读采集、全链路隐私权限门控与 Daemon 环境白名单扩展（用户明确决定，新建 [ADR-0014](../../adr/0014-four-host-effective-context-and-readonly-agy-db.md) 取代 `ADR-0010` 并增补修订 `ADR-0011`）**：
  - 新增配置项 `behavior.agyLocalDb`（`*bool`，默认 `true`）；`jsonc/store.go` 原始 AST 递归校验所有层级的 `context`/`budgetMode`/`behavior`/`agyLocalDb`（含 `hostOverrides.<host>`），按小写归一化检测并拒绝非常规大小写别名、同对象重复有效隐私键及 JSON `null`，杜绝 `encoding/json.Unmarshal` 大小写匹配清零指针。
  - **独立于显示展平的单一权威隐私裁决函数** `config.ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool`：凡 `loadErr != nil` 或全局根/全局 `hostOverrides[hostID]`/工作区根/工作区 `hostOverrides[hostID]` 任一显式为 `false` 一律返回 `false`；`MergeWorkspaceOverlay` 同时执行单调收紧（阻止工作区放宽并记 `config.SecurityWarning`，且工作区根为 `false` 时同步收紧合并态 `HostOverrides[*].Behavior.AgyLocalDb = false` 使展平结果与原始双参调用等价）。
  - **IPC 信任边界**：与 `netPolicy` 对称，当 `strings.TrimSpace(req.ConfigPath) != "" && !req.IsCLIExplicitConfig` 时强制 `agyLocalDbAllowed = false`。
  - **普通与预备渲染统一延迟发布直至重载复验**：在**普通 `renderCore(..., false)` 与 `PrepareRender(..., true)` 两条路径中**，`agydb` 采集器一律使用独立的请求级 `ConditionalStagingCacheStore`（与 `transcript` 暂存隔离，冲突或撤权互不牵连），且 `SWRCoordinator` 对 `"agydb"` 一律以 `DeferPublication: true` + `DeferBackground: true` 返回延迟发布闭包；采集后复验配置摘要时，**凡 `!valid`（配置不可读）或重载出错（`rErr != nil`）或重载后裁决为 `false`**，一律清空 `state.AgyDB = nil` 并丢弃全部 `agydb` 暂存缓存、SWR 发布与后台刷新闭包（仅在重载复验确认 `agyLocalDbAllowed == true` 后才执行或挂入 `deferredCommits`）。
  - **`InspectService` 版本化非放宽隐私门控与去重哈希**：`port.SessionSnapshot` 新增 `PrivacyPolicyVersion int`（当前 `= 1`，旧版 v1 快照反序列化为 `0`）、`AgyLocalDbDenied bool`、`ExplicitConfigUsed bool`、`WorkspaceConfigMayApply bool` 与 `AgyConvRootDigest string`（经本地 `.hmac.key` 对规范 `<agyCLIDir>/conversations` 签 HMAC-SHA256），且**全部 5 个授权字段均写入 `sessionHashPayload` 参与 5 秒去重内容哈希**（确保权限单独变化在 5s 内与异步存储中绝不被去重吞掉）。`InspectService` 仅当 `snap.PrivacyPolicyVersion == 1 && !snap.AgyLocalDbDenied && !snap.ExplicitConfigUsed && (!snap.WorkspaceConfigMayApply || cwdVerified) && convRootVerified && ResolveEffectiveAgyLocalDb(...) == true` 时允许实时 `agydb` 采集与签名探测；旧版（`PrivacyPolicyVersion == 0`）、未知版本、显式 `--config`、未验签脱敏工作区或根目录不匹配快照一律零接触 `conversations/`（仍兼容展示历史快照正文）。
  - 新建 `ADR-0014` 规范性吸纳并延续 `ADR-0010` 全部其余有效条款并对齐 `ADR-0013` 的 `agent-hud update --background` 独立联网通道；同时增补修订 `ADR-0011` 第 1 条的 Daemon 5 键环境白名单为 6 键白名单（`adapters/pi/client.ts` 与 `daemon/server.go` 同步放行 `PI_CODING_AGENT_DIR`）。
- **零依赖纯 Go 句柄链式钉住只读 SQLite3/WAL + Protobuf 流式解码器与确定性全扫快照缓存（用户明确决定，记入 `ADR-0014`）**：
  - 放弃 `ncruces/go-sqlite3` 与 `modernc.org/sqlite`（详见 `ADR-0014` 被否方案），自研纯 Go 只读解析器（锁定参考 `ifelseboyxx/agy-hud@399a32189b0e0f57a9f0c22b83bf5bae2833c31a`，面向 Agy `v1.5.15–v1.5.30+`）。
  - **逐级 `os.Root` 句柄链式包含**：先校验 `<agyCLIDir>` 非符号链接/非 Windows 重解析点并打开 `cliRoot := paths.OpenPinnedRoot(agyCLIDir)`，再通过 **`cliRoot.OpenRoot("conversations")`** 相对父句柄打开并验证 `convRoot`（彻底消除 `OpenPinnedRoot(convDir)` 全路径检查-打开竞态及 Windows 目录联接点逃逸），随后全部 `.db`/`-wal`/`-journal` 检查与只读打开均绑定至同一 `convRoot` 并在接受扫描结果前复验 `cliRoot` 与 `convRoot` 身份一致。
  - **简化为 100% 数学精确的 `DBVersionIdentity` 缓存命中 + 有界流式全扫**：经反例验证（`INT PRIMARY KEY` 稀疏插入改变 interior 页而保持历史叶页与 `MinIdx` 不变），放弃易错的 `idx >= maxCachedIdx` 局部行增量跳过——当 `DBVersionIdentity` 命中时直接返回缓存（0 页读取、亚毫秒响应）；未命中时在单次**尝试局部隔离汇聚器（attempt-local sink）**中执行有界流式全扫（线格式 O(1) 跳过 `1.1/1.2/1.8/1.10/1.16` 重载荷，仅对最近可用尾行解码 `TokenBreakdown` 与 `PlannerConfig`），重试被拒的尝试结果整体丢弃零污染；缓存经 `StageConditional` + `LockedCacheStore.WithEntryLock("agydb", ...)` 校验水位单调后原子发布并在 `FileCache.PruneOlderThan` 启用锁内复验。
- **HUD 状态栏与 `agent-hud -p` 分工（用户明确决定）**：状态栏严守 `#1 final-hud-v8` 布局与降级契约（普通 76–109 列窄屏空间允许时保留分数，仅 L4 `stripDetails` 与 `<76` 列 `tiny` 剥离分数；`Estimated` 的 `~` 前缀正交于 `BudgetMode`，物理模式下对估算分子仍保留 `~`）；所有预算对账、触发阈值、Layer 1/2 Token Breakdown 及 `--plain` 补齐的 `Tokens`/`MCP` 统一落入 `agent-hud -p`。
- **两段式解耦上下文求值、相干 Layer 1 核算与零计费回归（代理设计选择）**：
  - 提取共享纯领域 `hud.ResolvePhysicalContextWindow`（显式分离 `configuredPhysicalLimit`、`hostLimit` 与 `hostLimitIsUsable`，确保 `CostResolver` 与无 `CostResolver` 路径共享同一优先级 `override > configuredPhysical > non-usable host > model_tag > exact catalog > hostLimitIsUsable ("host_usable") > builtin`），并移除后置 `applyContextWindowFallback(&state)`。
  - `RenderFallback`（无盘应急路径）与 `PreviewService`（含 CLI `preview` 与 TUI Studio）均调用无 IO 的 `ResolvePhysicalContextWindow` + `ReconcileContextBudget`；Codex 补齐 `port.DisklessNormalizer`（`NormalizeDiskless` 跳过 `config.toml` 读盘与缓存锁）。
  - `TokenStats` 新增 `HasUncachedInput bool` 与 `UncachedInput`/`Reasoning`，保证 `Total >= UncachedInput + Output + CacheRead + CacheWrite`（低报 `total_tokens` 向上归一化至维度和，保留 `CacheRead == 0 && CacheWrite > 0`），并同步更新 `cost_resolver.go` 的 `extractCanonicalModelUsage` 聚合计费路径优先消费 `UncachedInput`（兼容旧快照 `HasUncachedInput == false` 时回退 `Input`），杜绝缓存 Token 重复计费；对 Pi 修复 `cacheWrite1h` 重复计数同步引入 `CostState.PiUsageAccountingVersion`（`= 2`）一次性零回算基线重校准，防止旧锁定水位吞掉后续合法 5m 缓存写。
  - `ContextDiagnostics.Evidence`（`ContextSourceEvidence`）补齐 `CatalogRawLimit`、`RolloutLimit`/`RolloutUsed`/`RolloutEstimated`/`RolloutModel`/`RolloutCompactions`/`RolloutOffset`/`RolloutSourceGen` 与 `ModelID`，确保独立 `agent-hud -p` 无原环境变量与目录变动下双向无损重投影，且仅在证明 rollout 更新鲜（`RolloutOffset` 前进且同代/压缩单调及模型一致）时替换快照旧估算。
  - Codex 旧 v3 游标升级新遥测引入显式 `NeedsTelemetryMigration` 与 `verifyZeroDeltaTelemetryMigration`（排除出 `NoChange`、支持等偏移原地校准、保持已存在 `SourceGen > 0` 不推进、安全处理 `SourceGen == 0` 连续游标并保留既有未锚定重校准回归）。

## 术语

- **有效上下文预算（Effective Context Budget）**：宿主状态栏与上下文容量条所对齐的有效窗口分母（区别于模型原始物理窗口 `Physical Context Window`；当宿主将百分比分母与实际自动压缩触发线分离时，触发阈值另行记录于 `CompactTriggerTokens`）。_Avoid_：HardLimit、NominalBudget。
- **零污染只读 SQLite 扫描（Zero-Mutation Read-Only SQLite Scan）**：以纯 Go 经逐级 `os.Root` 身份钉住目录句柄只读按页流式解析 SQLite3 B-tree 与 WAL 帧叠加、并结合逻辑 WAL 提交水位与读写前后快照有界重试校验（不宣称替代内核级原子快照锁）的采集机制，全程不向宿主目录创建或修改 `-shm`/`-wal`/`-journal` 且不向临时目录拷贝整库。_Avoid_：TempCopySQLite、DirectROOpen。

## 关键接口与数据契约

### 1. 配置项、AST 校验与 CLI 接口

调用方正常用法：
- `agent-hud config get context.budgetMode`（默认 `"autoCompact"`）、`agent-hud config get behavior.agyLocalDb`（默认 `"true"`）
- `agent-hud config set context.budgetMode=physical` / `autoCompact`、`agent-hud config set hostOverrides.claude.context.budgetMode=physical`、`agent-hud config unset context.budgetMode`
- `agent-hud config set behavior.agyLocalDb=false` / `true`、`agent-hud config set hostOverrides.agy.behavior.agyLocalDb=false`、`agent-hud config unset behavior.agyLocalDb`
- `agent-hud config apply --patch-json '{"set":{"context.budgetMode":"physical","behavior.agyLocalDb":false}}' --json`
- 失败结果：非法枚举、`null`、空字符串、非布尔值、非常规大小写别名（如 `"AgyLocalDb"`/`"BudgetMode"`）或同对象重复有效键，均在 `jsonc/store.go` 原始 AST 校验阶段返回错误（fail-closed）；工作区 `.agent-hud.jsonc` 试图放宽全局 `behavior.agyLocalDb: false` 时被忽略并记录 `config.SecurityWarning`。

```go
type ContextSpec struct {
    BudgetMode string `json:"budgetMode,omitempty"` // "" (defaults to "autoCompact") | "autoCompact" | "physical"
}
// BehaviorSpec adds:
// AgyLocalDb *bool `json:"agyLocalDb,omitempty"` // nil defaults to true
func ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool
```

### 2. 领域模型与共享结构冻结契约（`internal/domain/hud/` & `internal/port/`）

```go
// MetricRatio adds:
// Estimated      bool    `json:"estimated,omitempty"` // orthogonal to BudgetMode; renders "~" whenever numerator is estimated
// HostUsedPct    float64 `json:"-"`
// HasHostUsedPct bool    `json:"-"`
// HasHostUsed    bool    `json:"-"`

// WorkspaceInfo adds:
// ConversationID string `json:"conversationId,omitempty"` // Agy conversation_id (preserved alongside SessionID)

// TokenStats adds (Layer 1 unified coherent API dimensions):
// UncachedInput    int64 `json:"uncachedInput,omitempty"`
// HasUncachedInput bool  `json:"hasUncachedInput,omitempty"` // distinguishes genuine 0 uncached (cache-only) from legacy snapshots
// Reasoning        int64 `json:"reasoning,omitempty"`        // subset of Output, never added into Total

// CanonicalState adds:
// ContextDiagnostics       *ContextDiagnostics `json:"contextDiagnostics,omitempty"`
// HostContextHints         *HostContextHints   `json:"-"`
// AgyDB                    *AgyDBTelemetry     `json:"-"`
// RolloutContextUsed       int64               `json:"-"`
// RolloutContextLimit      int64               `json:"-"`
// RolloutContextEstimated  bool                `json:"-"`
// RolloutContextModel      string              `json:"-"`
// RolloutContextCompactions int                `json:"-"`
// RolloutContextOffset     int64               `json:"-"`
// HasRolloutContext        bool                `json:"-"`
// PiUsageAccountingVersion int                 `json:"-"` // 2 for fixed cacheWrite1h split

// port.SessionSnapshot adds (ALL included in sessionHashPayload for 5s dedupe):
// PrivacyPolicyVersion    int    `json:"privacyPolicyVersion,omitempty"` // current = 1; 0 = legacy -> denies fresh DB discovery
// AgyLocalDbDenied        bool   `json:"agyLocalDbDenied,omitempty"`
// ExplicitConfigUsed      bool   `json:"explicitConfigUsed,omitempty"`
// WorkspaceConfigMayApply bool   `json:"workspaceConfigMayApply,omitempty"`
// AgyConvRootDigest       string `json:"agyConvRootDigest,omitempty"`    // HMAC-SHA256 of canonical <agyCLIDir>/conversations

type HostContextHints struct {
    AutoCompactDisabled   bool
    // Claude
    ClaudeEnvWindow       int64  // positive <100k clamped to 100k; supports K/M decimal suffix
    ClaudeSettingsWindow  int64  // modelSettings > top-level, clamped >=100k
    ClaudePctOverride     int    // 1..100 when valid, 0 = unset
    ClaudeOverrideRaw     string
    ClaudeIsOfficialAPI   bool   // true when BillingMode != "api" (no 3P gateway)
    // Pi
    PiReserveTokens       *int64 // non-nil ONLY when reserveTokens explicitly present (allows explicit 0)
    PiHasExplicitReserve  bool   // false when only compaction.enabled is set without reserveTokens
    PiProjectTrusted      bool
    // Codex
    CodexConfigWindow     int64  // config.toml model_context_window (raw physical)
    CodexAutoCompactLimit int64  // config.toml model_auto_compact_token_limit
    CodexWindowIsUsable   bool   // true when host/rollout window is Codex usable_context_window
    // Agy
    AgyOverrideRaw        string
}

type AgyDBTelemetry struct {
    Available             bool
    DBReadFailed          bool
    ScanChangeSig         string // validated pre/post snapshot signature for SWR publication
    PhysicalRowCount      int64
    MaxSQLIdx             int64
    UsableGenCount        int64
    LatestUsableGenIdx    int64
    CtxUsed               int64
    CtxMax                int64
    ProviderInputTokens   int64
    LastModelName         string // sanitized via SanitizeExternalModelIdentifier
    LastModelFamily       string
    IsOrchestrator        bool
    PlannerLimit          int64
    ExecutorLimit         int64
    ActiveRole            string // "planner" | "executor" | ""
    CompactionActive      bool
    CompactionCount       int
    CompactionSummaryEst  int64
    PreCompactionIn       int64
    PreCompactionUsed     int64
    TokenBreakdown        *ContextTokenBreakdown
    Speed                 *SpeedInfo // nil if neither throughput nor TTFT is eligible
    HasMeasuredThroughput bool       // independent of TTFT eligibility
    MeasuredTTFTMs        int64
    HasMeasuredTTFT       bool       // allows merging DB TTFT with Hook throughput when output==0
    CumulativeReasoning   int64
    CumulativeUncached    int64
    CumulativeCacheRead   int64
    CumulativeCacheWrite  int64
    CumulativeOutput      int64
}

type SanitizedHostBudgetHints struct {
    AutoCompactDisabled   bool   `json:"autoCompactDisabled,omitempty"`
    ClaudeExplicitWindow  int64  `json:"claudeExplicitWindow,omitempty"`
    ClaudeExplicitSource  string `json:"claudeExplicitSource,omitempty"` // "claude_env" | "claude_settings" | ""
    ClaudePctOverride     int    `json:"claudePctOverride,omitempty"`
    ClaudeIsOfficialAPI   bool   `json:"claudeIsOfficialApi,omitempty"`
    PiReserveTokens       *int64 `json:"piReserveTokens,omitempty"`
    PiHasExplicitReserve  bool   `json:"piHasExplicitReserve,omitempty"`
    CodexConfigWindow     int64  `json:"codexConfigWindow,omitempty"`
    CodexAutoCompactLimit int64  `json:"codexAutoCompactLimit,omitempty"`
    CodexWindowIsUsable   bool   `json:"codexWindowIsUsable,omitempty"`
    AgyOverrideRaw        string `json:"agyOverrideRaw,omitempty"`
    AgyDBAvailable        bool   `json:"agyDbAvailable,omitempty"`
    AgyDBUsableGenCount   int64  `json:"agyDbUsableGenCount,omitempty"`
    AgyDBCtxUsed          int64  `json:"agyDbCtxUsed,omitempty"`
    AgyDBCtxMax           int64  `json:"agyDbCtxMax,omitempty"`
    AgyDBProviderInput    int64  `json:"agyDbProviderInput,omitempty"`
    AgyDBModelSwitched    bool   `json:"agyDbModelSwitched,omitempty"`
    AgyDBCompactedActive  bool   `json:"agyDbCompactedActive,omitempty"`
    AgyDBCompactionEst    int64  `json:"agyDbCompactionEst,omitempty"`
    AgyDBIsOrchestrator   bool   `json:"agyDbIsOrchestrator,omitempty"`
}

type ContextSourceEvidence struct {
    SchemaVersion      int                       `json:"schemaVersion"` // 1
    ModelID            string                    `json:"modelId,omitempty"`
    HostUsed           int64                     `json:"hostUsed,omitempty"`
    HasHostUsed        bool                      `json:"hasHostUsed,omitempty"`
    HostLimit          int64                     `json:"hostLimit,omitempty"`
    HostLimitSource    string                    `json:"hostLimitSource,omitempty"`
    HostUsedPct        float64                   `json:"hostUsedPct,omitempty"`
    HasHostUsedPct     bool                      `json:"hasHostUsedPct,omitempty"`
    CatalogRawLimit    int64                     `json:"catalogRawLimit,omitempty"`
    ObservedUsed       int64                     `json:"observedUsed,omitempty"`
    ObservedEstimated  bool                      `json:"observedEstimated,omitempty"`
    RolloutUsed        int64                     `json:"rolloutUsed,omitempty"`
    RolloutLimit       int64                     `json:"rolloutLimit,omitempty"`
    RolloutEstimated   bool                      `json:"rolloutEstimated,omitempty"`
    RolloutModel       string                    `json:"rolloutModel,omitempty"`
    RolloutCompactions int                       `json:"rolloutCompactions,omitempty"`
    RolloutOffset      int64                     `json:"rolloutOffset,omitempty"`
    RolloutSourceGen   uint64                    `json:"rolloutSourceGen,omitempty"`
    Hints              *SanitizedHostBudgetHints `json:"hints,omitempty"`
}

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
    FixedOverhead int64  `json:"fixedOverhead,omitempty"`
    Total         int64  `json:"total,omitempty"`
}

type ContextDiagnostics struct {
    BudgetMode              string                   `json:"budgetMode,omitempty"`              // "autoCompact" | "physical"
    PhysicalLimit           int64                    `json:"physicalLimit,omitempty"`
    PhysicalLimitSource     string                   `json:"physicalLimitSource,omitempty"`     // "override" | "host" | "host_usable" | "provisional" | "model_tag" | "catalog" | "builtin" | ""
    EffectiveLimit          int64                    `json:"effectiveLimit,omitempty"`
    EffectiveLimitSource    string                   `json:"effectiveLimitSource,omitempty"`    // "override" | "host" | "host_usable" | "agy_db" | "agy_db_orchestrator" | "agy_override" | "claude_env" | "claude_settings" | "claude_default" | "pi_settings" | "pi_default" | "codex_config" | "codex_default" | "disabled" | "unknown"
    CompactTriggerTokens    int64                    `json:"compactTriggerTokens,omitempty"`
    CompactTriggerEstimated bool                     `json:"compactTriggerEstimated,omitempty"` // true when derived from documented ~33K Claude buffer heuristic
    AutoCompactDisabled     bool                     `json:"autoCompactDisabled,omitempty"`
    OverrideRaw             string                   `json:"overrideRaw,omitempty"`
    ReconcileState          string                   `json:"reconcileState,omitempty"`          // "authoritative" | "override" | "compacted_estimated" | "compacted_unknown" | "stdin_pct_only" | "physical_mode" | "degraded"
    CompactedActive         bool                     `json:"compactedActive,omitempty"`
    CompactionEstimatedUsed int64                    `json:"compactionEstimatedUsed,omitempty"`
    ObservedUsed            int64                    `json:"observedUsed,omitempty"`
    ProviderInputTokens     int64                    `json:"providerInputTokens,omitempty"`
    Orchestrator            *OrchestratorContextInfo `json:"orchestrator,omitempty"`
    TokenBreakdown          *ContextTokenBreakdown   `json:"tokenBreakdown,omitempty"`
    Evidence                *ContextSourceEvidence   `json:"evidence,omitempty"`
}

type ContextReconcileInput struct {
    HostID              string
    BudgetMode          string // "autoCompact" | "physical"
    ActiveModelID       string
    ActiveModelDisplay  string
    Current             MetricRatio
    PhysicalLimit       int64
    PhysicalLimitSource string
    CatalogRawLimit     int64
    AgyLocalDbEnabled   bool
    Hints               *HostContextHints
    AgyDB               *AgyDBTelemetry
}
```

**共享物理窗口解析签名（`internal/domain/hud/context_budget.go`）**：
- `ResolvePhysicalContextWindow(overrideLimit, configuredPhysicalLimit, hostLimit int64, hostLimitSource string, hostLimitIsUsable bool, modelID string, catalogLimit, usedTokens int64) (limit int64, source string)`：
  - 优先级：`override` (`overrideLimit > 0`) > `host` (`configuredPhysicalLimit > 0`, 如 Codex `config.toml` `model_context_window`) > 非可用态 `host` (`!hostLimitIsUsable && hostLimit > 0 && hostLimitSource != "provisional"`) > `model_tag` > `catalog` (`catalogLimit > 0`) > `host_usable` (`hostLimitIsUsable && hostLimit > 0`) > `builtin` (`DefaultContextWindow`, 保留 Agy 512k `provisional` 防误缩：非 override 时若 `provisional` 仅在新上限 `> 512_000` 或 `>= usedTokens` 时替换)；`CostResolver` 与无 `CostResolver` / `RenderFallback` 统一复用此函数。

**各 `ReconcileState` 对应 `MetricRatio` 精确输出真值表**：

| `ReconcileState` | `Used` | `Limit` | `HasLimit` | `HasPct` | `UsedUnknown` | `Estimated` | 宽屏显示示例 |
|---|---|---|---|---|---|---|---|
| `authoritative` / `override` | `> 0` 或显式 `0` | `> 0` | `true` | `true` | `false` | `false` | `42% 215k/512k` |
| `physical_mode` | `> 0` 或显式 `0` | `> 0` | `true` | `true` | `false` | **保留分子 `Estimated` 标记**（估算分子为 `true`，实测为 `false`） | `32% 320k/1M` 或 `~11% ~42k/400k` |
| `compacted_estimated` | `est > 0` | `> 0` | `true` | `true` | `false` | `true` | `~12% ~61.4k/512k` |
| `compacted_unknown` | `0`（估算存于 `CompactionEstimatedUsed`） | `0` | `false` | `false` | `true` | `true` | `?`（隐藏压缩前陈旧 `%`） |
| `stdin_pct_only` | `0`（原始已知用量保留于 `ObservedUsed`） | `0` | `false` | `true` | `true` | `false` | `61%`（纯 `%`） |
| `degraded` | `0` | `0` 或 `effLimit`（仅 Pi/Claude 压缩后已知窗） | 按需 | `false` | `true` | `false` | `?` 或 `? ?/183.6k` |

**四宿主 × 双模式统一优先级总表（含 `pricing.overrides.<m>.contextWindow`）**：
- **`physical` 模式（四宿主统一）**：`Limit = PhysicalLimit`，`UsedPct` 由 `used / PhysicalLimit` 派生，**保留分子的 `Estimated` 标记**；`!hasUsed` 时不反推 `used`。
- **`autoCompact` 模式**：
  1. **Agy**：`AGY_CLI_AUTO_COMPACT_OVERRIDE`（无 DB 或 `/resume` 对账命中）> 权威 Agy DB `ctxMax`（Orchestrator 双角色 `min`）> 显式 `pricing.overrides.<m>.contextWindow`（`PhysicalLimitSource == "override"` 且 `hasUsed`）> `stdin_pct_only`（纯 `%`）> `degraded`（`?`）。
  2. **Claude**：`DISABLE_AUTO_COMPACT`/`DISABLE_COMPACT`（`PhysicalLimit`, `"disabled"`）> `CLAUDE_CODE_AUTO_COMPACT_WINDOW`（支持整数及大小写不敏感十进制 `K`/`M` 后缀；正值 `<100k` 钳至 `100k`，上限封顶 `PhysicalLimit`）> `settings.json`（`modelSettings[model].autoCompactWindow` > `autoCompactWindow`）> 显式 `pricing.overrides.<m>.contextWindow`（无 Claude 覆写时直接作分母并重算 `%`）> 默认窗口（仅当 `PhysicalLimit >= 1_000_000 && ClaudeIsOfficialAPI && ClaudePctOverride == 0` 时候选 `400_000`，其余为 `PhysicalLimit`）；当 `used > 0 && HasHostUsedPct && hostPct > 0` 且非 `pricing.overrides` 覆写时，按容差 `max(1.5, pct*0.05)` 依次对账 `candidateWindow` 与 `PhysicalLimit`（命中前者标对应源，命中后者标 `"host"`，双失配降级 `stdin_pct_only`）；无 `hostPct` 或 `used == 0` 时若无法验证 `400K` 则在有 `hostPct` 时降级 `stdin_pct_only`、双缺时降级 `degraded`（`?`）；诊断 `CompactTriggerTokens`：自动压缩开启且 `EffectiveLimit > 33_000` 时 `defaultTrigger = EffectiveLimit - 33_000`（标 `CompactTriggerEstimated = true`），设 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE ∈ [1, 100]` 时 `CompactTriggerTokens = min(defaultTrigger, floor(EffectiveLimit * pct / 100))`（`EffectiveLimit <= 33_000` 或未知时置 `0`）。
  3. **Pi**：字段级继承——`enabled`: `modelOverrides[provider/id].enabled > compaction.enabled > true`；`reserveTokens`: `modelOverrides[provider/id].reserveTokens`（非 nil）`> compaction.reserveTokens`（非 nil）`> 16384`（仅设 `compaction.enabled=true` 不视为显式 `PiHasExplicitReserve`）；显式 `0` 有效（`EffectiveLimit = PhysicalLimit`, `"pi_settings"`）；负数/非整数忽略并回退下一级；`reserveTokens >= PhysicalLimit` 回退 `EffectiveLimit = PhysicalLimit`（`"host"`, `"authoritative"`，永不出负/零分母）；无显式 `PiHasExplicitReserve` 且有 `pricing.overrides.<m>.contextWindow` 时直接使用覆写窗口。
  4. **Codex**：`config.toml` `model_auto_compact_token_limit`（有已验证原始物理窗口即 `PhysicalLimitSource != "host_usable"` 时钳制 `<= floor(PhysicalLimit * 9 / 10)`；仅有 `host_usable` 时钳制 `<= PhysicalLimit`；无窗口时独立生效）> 显式 `pricing.overrides.<m>.contextWindow`（无 `config.toml` compact limit 时）> 已验证原始物理窗口的 `90%`（`PhysicalLimitSource ∈ {"override", "host", "model_tag", "catalog"}`）> 宿主已缩减 `host_usable`（`"host_usable"`，绝不二次乘以 90%）。

### 3. Layer 1 统一 API Token 核算不变式与聚合计费保护

- 相干数据源优先（会话累计维度：transcript/rollout/Pi branch/Agy DB/Codex `total`，缺累计源时才用单轮 stdin）：
  - `UncachedInput`（`>= 0`，置 `HasUncachedInput = true`）、`CacheRead`、`CacheWrite`（保留 `CacheRead == 0 && CacheWrite > 0`）、`Output`（含 `Reasoning` 子集）、`Reasoning`（永不计入 `Total`）；`Input = UncachedInput + CacheRead + CacheWrite`；`Total = max(reportedTotal, UncachedInput + Output + CacheRead + CacheWrite)`（向上归一化低报 `total_tokens`）；`CacheRatio` 由获胜相干源的 `CacheRead / Input` 计算。
- **聚合计费防双算保护（`internal/app/cost_resolver.go` `extractCanonicalModelUsage`）**：无 `ModelUsage` 回退 `state.Tokens` 时，若 `state.Tokens.HasUncachedInput` 为真则取 `UncachedInput = max(0, state.Tokens.UncachedInput)`，仅对旧快照（`!HasUncachedInput`）回退 `state.Tokens.Input`。
- **Pi `cacheWrite1h` 修复与旧 `CostState` 过渡**：`adapters/pi/state.ts` 缺 `cacheWrite5m` 时计算 `uCW1h = min(uCW, max(0, cacheWrite1h))`、`uCW5m = max(0, uCW - uCW1h)`，缺 `totalTokens` 时按 `uIn + uOut + uCR + uCW` 汇总，并携带 `usage_accounting_version: 2`；`CostResolver` 对 `hostID == "pi" && disk.HasAuthoritativeModelUsage && disk.PiUsageAccountingVersion < 2 && state.PiUsageAccountingVersion >= 2` 执行一次性保历史余额重校准（保留 `LockedBaselineNano = disk.AccumulatedNano`，将 `LockedUsage` 重置为修正后当前向量并升级 `PiUsageAccountingVersion = 2`，发射零增量因果检查点，零回算历史且后续合法 5m 写正常计增）。

### 4. Agy SQLite3/WAL 流式解析、Protobuf 线格式、共享预算与 SWR/缓存契约

1. **逐级 `os.Root` 句柄链式打开器**：先校验 `<agyCLIDir>` 非符号链接/非 Windows 重解析点并打开 `cliRoot := paths.OpenPinnedRoot(agyCLIDir)`，再通过 `cliRoot.OpenRoot("conversations")` 相对父句柄打开 `convRoot`（拒绝符号链接与 Windows 目录联接点）；全部 `.db`/`-wal`/`-journal` 探测与打开绑定至 `convRoot` 并在接受扫描前复验 `cliRoot` 与 `convRoot` 身份（Windows 显式校验 `FILE_ATTRIBUTE_REPARSE_POINT == 0`）。任何非空 `-journal` 在快速探测与最终校验一律 fail-closed 拒绝并阻断旧缓存。
2. **单一共享 `OperationBudget`（贯穿签名/版本/重试/B-tree/Protobuf/缓存）**：
   - `type OperationBudget struct { Ctx context.Context; Deadline time.Time; MaxReadBytes, UsedReadBytes int64; MaxAllocBytes, UsedAllocBytes int64; MaxPages, UsedPages int; MaxRows, UsedRows int; MaxProtoFields, UsedProtoFields int }`（默认 `200ms`、`128 MiB` 读、`32 MiB` 分配、`32_768` 页、`100_000` 行、`65_536` Protobuf 字段/BLOB、`16 MiB` 单 BLOB、`4 MiB` 缓存 JSON 限流读），每次重试、每页、每帧、每字段循环前检查 `budget.Check()`；累计数值使用防溢出 checked 加法。
3. **尝试局部隔离汇聚器（Attempt-Local Sink）与 WAL/DDL 规范**：
   - `ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() ScanSink) (*ScanSummary, ScanSink, error)`：最多 4 次重试，每次尝试新建独立 `ScanSink`，仅当读后 `DBVersionIdentity` 与 `cliRoot`/`convRoot` 身份全部复验通过才返回获胜 sink，失败尝试结果整体丢弃零泄漏；
   - WAL 逻辑提交（`0x377f0682`/`0x377f0683` 大小端校验和、事务级提交、`dbSize` 缩容清除 `pgno > logicalDBPages` 防复活、提交后从已提交 Page 1 重解析 100B 头与 `sqlite_schema`、`pageSize==1→65536`、`U>=480`、`cellContentOffset==0→65536`、9 字节 varint、3 条本地/overflow 分支）；
   - DDL 词法解析（精确 4 种主键 rowid 别名规则、缺失尾列常量 `DEFAULT` 值、拒绝 `WITHOUT ROWID`/虚拟表/生成列/非常量默认值）。
4. **Protobuf 线格式精确规范（参考 `ifelseboyxx/agy-hud@399a32189b`，覆盖 Agy `v1.5.15–v1.5.30+`）**：
   - 校验字段号 `1..(1<<29-1)`、varint `<= 10B`、fixed32/64、checked `uint64→int64`、`<= 32` 递归深度、拒绝 wire type `3/4` 或 `>5`；重复标量 last-wins、重复内嵌消息按字段合并；`Duration` 校验有符号 `seconds`/`nanos`（`|nanos| < 1e9` 且同号或零，单次耗时 `[0, 900s]`）。
   - 字段映射：`gen_metadata.data` 外层 `1` (`ChatModel`，跳过 `1.1/1.2/1.8/1.10/1.16`；`1.3=modelEnum`；`1.4` `Usage{2=in, 3=out, 4=cw, 5=cr, 9=think, 10=resp}`；`1.9.10` `CtxWindow{1=ctxUsed, 2=truncationReason, 3=TokenBreakdown, 4=ctxMax}`；`1.11=ttft Duration`；`1.12=stream Duration`；`1.14=retries`；`1.17` repeated `RetryInfo{2.3=out, 3=errorText}` 判 `nonZeroOutAttempts>=2 → quarantinedRate`；`1.19=responseModel`；`1.20` `KeyValue{last_step_index, model_enum}`；`1.21=displayName`)、外层 `2` (`step_indices` packed/repeated varint，非 `1.18`)、外层 `3` (`PlannerConfig{3.1=planModelEnum, 3.60.1=execModelEnum}` varint)、外层 `5` (`generationError` 判 `"cancel"`/`"abort"` → `canceled`)；`TokenBreakdown` (`1.9.10.3`) 10 类枚举 + `Tools(2)` 中 `mcp_` 子组拆入 `MCP(4)`；`steps.step_payload` (`step_type=23`) `30.5` + 全部 `30.30.1` + 全部 `30.31.1` UTF-8 字节数总和 → `max(1, floor((utf8Bytes+2)/3))`（均空回退 `payloadLen`）。
   - **吞吐率与 TTFT 独立准入及公式**：
     - `isBurst := ttftSec > streamSec && (streamSec < 0.5 || float64(out)/streamSec > 400.0)`
     - `isTailFlush := streamSec < 1.5 && (ttftSec+streamSec > 0) && (streamSec/(ttftSec+streamSec) < 0.06) && out >= 500`
     - `effSec := streamSec`；若 `quarantinedRate || streamSec <= 0 || isBurst || isTailFlush` 则 `effSec = ttftSec + streamSec`，下限 `0.5s`。
     - 吞吐与 TTFT 独立判定：`HasMeasuredThroughput` 要求存在 `!canceled && out > 0 && (ttft+stream) ∈ (0, 900s]` 行（`SessionAvgTokSec` 仅聚合 `!canceled && !quarantinedRate` 行且需 `>= 2` 行）；`HasMeasuredTTFT` 要求存在 `!canceled && ttft ∈ (0, 900s]` 行（即使该行 `out == 0` 仍保留实测 TTFT，并可在 `EvaluateTelemetryReadOnly` 中与 Hook 步匹配吞吐合并）；`CumulativeReasoning` 仅累加 `!canceled` 行 `Usage.think`。
   - **尾行回退、`CompactedActive` 与 Orchestrator 切出**：区分 `PhysicalRowCount`/`MaxSQLIdx` 与 `UsableGenCount`/`LatestUsableGenIdx`（最大尾行被跳过时向前取最近可用行）；`CompactedActive` 仅认 `step_type==23 && status ∈ {0, 3}` 且被后续完成 `PLANNER` 步（`step_type==15 && status==3`）或更高 `last_step_index` 生成行独立清除；从 Orchestrator 切往普通单模型时按模型切换降级 `stdin_pct_only`。
5. **精确快照缓存、条件暂存与强制失效 SWR**：
   - 缓存键与 SWR 域键统一为 `sha256(canonicalConvRoot + "\x00" + convID)[:16]`；`DBVersionIdentity` 命中时零页读取直接返回缓存，未命中时执行有界流式全扫（彻底杜绝稀疏索引/interior 页分裂等局部增量反例！）；
   - `agydb.Collector` 保留真实 `commitStore`（`LockedCacheStore`），请求态通过独立 `ConditionalStagingCacheStore.StageConditional("agydb", ...)` 延迟至重载复验通过后在 `WithEntryLock("agydb", ...)` 内校验单调水位原子写盘；`FileCache.PruneOlderThan` 对 `"agydb"` 同步启用锁内复验；
   - `port.ChangeSignatureCollector` 返回结构化 `ChangeSignatureResult{Status: ChangeSigValid|ChangeSigInvalidate|ChangeSigAbsent, Signature}`，`SWRCoordinator` 遇 `ChangeSigInvalidate`/`ChangeSigAbsent` 强制禁返陈旧缓存（即便熔断开启或剩余预算 `< 25ms`），且对 `"agydb"` 使用 `DeferPublication: true` 仅在重载复验后发布验证扫描绑定的 `ScanChangeSig`。

## ADDED Requirements

### Requirement: `context.budgetMode` 与 `behavior.agyLocalDb` 配置契约、防大小写/空值 AST 与全链路延迟发布门控

The configuration and policy system SHALL support `context.budgetMode` (`"autoCompact"` default or `"physical"`, reflected in CLI `preview` and TUI Studio) and `behavior.agyLocalDb` (boolean, default `true`), reject JSONC `null`, empty strings, non-canonical casing aliases, and duplicate effective keys in raw AST validation before decoding across root and `hostOverrides`, enforce `config.ResolveEffectiveAgyLocalDb` independently of display flattening (denying on any `false` across global/workspace root/host, `loadErr != nil`, or IPC untrusted `ConfigPath`), defer all `agydb` cache writes, SWR publication, and background refreshes in both ordinary and prepared renders until post-collection policy revalidation succeeds (treating `!valid` digest or reload error as denial), record `config.SecurityWarning` on blocked workspace relaxation, and expose defaults in `ConfigService.Get`, `config get/set/unset/apply`, and both schema levels.

#### Scenario: 配置读写、JSONC `null`/混写别名/重复键拒绝、工作区压制全局 host、IPC 与普通渲染中途撤权零发布

- **GIVEN** (a) 全局设 `behavior.agyLocalDb = false`；(b) 全局 `hostOverrides.agy.behavior.agyLocalDb = true` 而工作区根设 `behavior.agyLocalDb = false`；(c) 配置文件含 `{"behavior":{"agyLocalDb":null}}`、`{"behavior":{"AgyLocalDb":false}}` 或 `{"behavior":{"agyLocalDb":false,"AgyLocalDb":null}}`；(d) Daemon IPC 传入不含 `agyLocalDb` 的非默认 `ConfigPath`；(e) 普通渲染（非 `PrepareRender`）采集后经 `SetTestAfterCollectHook` 将磁盘配置改为 `behavior.agyLocalDb = false` 或改为不可读权限/损坏文件（触发 `!valid`）
- **WHEN** 分别执行配置加载、合并、CLI `config get/set/unset/apply`、Daemon 渲染与普通渲染
- **THEN** (a) 默认 `config get` 返回 `"autoCompact"` / `"true"`，工作区放宽被拒并记 `config.SecurityWarning`；(b) 权威裁决与合并结果均为 `false`；(c) 三类非法 AST 全部报错并 fail-closed 禁读；(d) IPC 强制 `agyLocalDbAllowed = false`；(e) 普通渲染撤权或 `!valid` 后，`state.AgyDB == nil`、磁盘 `"agydb"` 缓存零写入、SWR 零发布、无后台刷新启动且 `SessionSnapshot` 标记 `AgyLocalDbDenied = true`

### Requirement: 零依赖纯 Go 逐级 `os.Root` 句柄链式钉住 Zero-Mutation 只读 SQLite3/WAL 流式解析

When reading Agy `<agyCLIDir>/conversations/<convId>.db`, the pure-Go read-only SQLite reader SHALL pin `<agyCLIDir>` first (rejecting symlinks and Windows reparse points), open `conversations` relative to that handle via `cliRoot.OpenRoot("conversations")`, perform all `.db`/`-wal`/`-journal` checks and reads through that pinned handle with `os.SameFile` and post-scan parent/child directory identity revalidation, enforce one shared `OperationBudget` (`ctx`, `200ms`, `128 MiB` read, `32 MiB` alloc, page/row/field/4 MiB cache caps) across signature probes, retries, WAL replay, B-tree traversal, and decoding, isolate each retry inside a fresh attempt-local `ScanSink` (discarding rejected attempts completely), fail closed on any non-empty `-journal` (propagating `ChangeSigInvalidate` to forbid stale SWR reuse even under open circuit or `<25ms` budget), apply committed WAL frames with `0x377f0682`/`0x377f0683` endianness-aware checksums, shrink eviction, and committed Page 1 re-parsing, lexically parse `sqlite_schema` with exact SQLite `INTEGER PRIMARY KEY` alias rules and literal `DEFAULT` values, and NEVER create or modify `-shm`, `-wal`, `-journal`, or `/tmp` copies.

#### Scenario: 真实 `sqlite3` 活跃连接 WAL 叠加、缩容防复活、recycled WAL、列默认值、4 种主键与尝试隔离重试

- **GIVEN** 保持受控活跃 `sqlite3` 连接（`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0`），分别构造：(a) Page 1 100B 偏移、reserved 字节、9B varint、3 条本地/overflow 分支、`>64 KiB` BLOB、`pageSize=65536`、`cellContentOffset=0`；(b) 独立测试有效未提交尾帧、旧 salt 残留尾帧、校验和损坏帧、`0x377f0682`/`0x377f0683` 双端序与物理大小/尾字节不变的 recycled WAL 复写；(c) 事务缩容后再增长及 WAL-only Page 1 建表；(d) `ALTER TABLE steps ADD COLUMN status INTEGER DEFAULT 3`；(e) 4 种主键声明（含 `INT PRIMARY KEY` 稀疏插入 `1,2,5` 后插 `3`）；(f) 第 1 次尝试扫到后续消失的 `gen_metadata`+`CHECKPOINT` 后撕裂失败、第 2 次尝试成功
- **WHEN** 执行 `ScanDatabase` 差分对照真实 `sqlite3` 输出并监测扫描期目录状态
- **THEN** 全部结果逐字节一致（稀疏 `INT PRIMARY KEY` 全扫不漏 `idx=3`、被拒尝试 1 的行零泄漏至最终 sink），宿主目录零新增/修改 `-shm`/`-wal`/`-journal`，`/tmp` 零副本

#### Scenario: 祖先/目录替换逃逸、非空 `-journal` 强制穿透熔断 SWR、预算超限与取消 Fail-Closed

- **GIVEN** 分别构造：(a) 校验 `<agyCLIDir>` 后经钩子替换 `conversations` 目录为外部符号链接/联接点，以及叶符号链接；(b) `WITHOUT ROWID`/生成列/非常量默认值；(c) 非空 `-journal` 出现于 SWR 已缓存且熔断开启或剩余预算 `< 25ms` 的会话；(d) 超配额/已取消 `OperationBudget` 与超 `4 MiB` 缓存文件
- **WHEN** 执行 `agydb`、`SWRCoordinator` 与 `RenderService`
- **THEN** 全部 fail-closed 拦截且不复用旧 SWR 缓存、不越界读取、不超分配上限，`RenderService` 静默降级至现有 `stdin + transcript.jsonl` 并返回退出码 `0`

### Requirement: Agy Protobuf 对话指标、独立夹具、独立 TTFT/吞吐合并与条件锁控快照缓存

When `agydb` decodes `gen_metadata.data` and `steps.step_payload` using the zero-dependency Protobuf wire decoder (implementing `Collector`, `StatusCollector`, `CacheScopedCollector`, `ChangeSignatureCollector`, and `DomainKeyCollector`), it SHALL enforce full wire/merging/signed-Duration/checked-arithmetic validation, fall back to the latest usable generation row if `MaxSQLIdx` is skipped, independently clear `CompactedActive` on either a completed post-checkpoint `PLANNER` step or advanced generation `stepIdx`, detect Orchestrator-to-ordinary switches, evaluate throughput (`HasMeasuredThroughput`, excluding canceled & guarding `isBurst`/`isTailFlush`/`RetryInfo`) and TTFT (`HasMeasuredTTFT`, allowing valid DB TTFT on zero-output rows to merge with Hook throughput) independently, persist bounded numeric/sanitized snapshots via isolated `StageConditional` + `LockedCacheStore.WithEntryLock("agydb", ...)` (recomputing via bounded full scan on `DBVersionIdentity` miss for 100% equivalence and supporting locked pruning in `FileCache`), and never persist summary plaintext or raw error text.

#### Scenario: 独立二进制夹具验证 Orchestrator、MCP 拆分、TTFT-only 合并 Hook 吞吐、跳过尾行与锁控暂存隔离

- **GIVEN** 预置独立构造并脱敏的 `testdata/` Agy 二进制夹具（对齐 `agy-hud@399a32189b`）：含 `planner(1667, 512k)` + `executor(1669, 480k)`、`Tools=30k` 含 `mcp_github=12k`、`isBurst`/`isTailFlush`、`RetryInfo` 双非零重试、`canceled` 尾行、`out=0 & ttft=0.9s` 的 TTFT-only 行、以及被跳过的损坏最大尾行
- **WHEN** 经 `agydb.Collector`（配合独立 `ConditionalStagingCacheStore`）、`EvaluateTelemetryReadOnly` 与 `FileCache.PruneOlderThan` 运行并对照全新全扫
- **THEN** 精确产出 `Limit=480_000`、`Used=225_000`、`Tools=18_000`/`MCP=12_000`、`TTFTMs=800`、`CurrentTokSec=300`；TTFT-only 行与 Hook 吞吐正确合并（不丢失实测 `900ms` TTFT）；`canceled` 行不覆盖 Hook 回退；损坏尾行向前退回最近可用行；`agydb` 暂存冲突不阻断同请求 `transcript` 计费提交；缓存零摘要/错误明文且 `"agydb"` 剪枝持条目锁复验

#### Scenario: Agy `CHECKPOINT` 独立清除、总字节求和公式与同 CWD 多会话 SWR 隔离

- **GIVEN** DB 含有效 `CHECKPOINT`（`step_type=23, status=3`，`30.5`=6,000B、`30.30.1`=2,000B、`30.31.1`=1,000B，总计 9,000B），前序 9 项固定分项 45,000；同 CWD 下并发运行 `conv-A` 与 `conv-B`（各自仅追加 `-wal`）
- **WHEN** 依次执行：(a) 压缩后首次渲染；(b) 仅在 `steps` 追加完成 `PLANNER` 步后二次渲染；(c) 同 CWD 交替渲染 `conv-A`/`conv-B` 并验证 WAL 追加即时穿透与 `PrepareRender` 放弃零发布
- **THEN** (a) `CompactedActive==true, Used==48_000` 标 `~`；(b) 仅 `steps` 更新即清除 `CompactedActive==false`；(c) `conv-A`/`conv-B` 互不串用 SWR，WAL 追加穿透，`PrepareRender` 放弃不发布 SWR

### Requirement: `AGY_CLI_AUTO_COMPACT_OVERRIDE` 精确大整数解析与统一上下文预算对账

When reconciling Agy context budget in `autoCompact` mode, the domain reconciler SHALL parse `AGY_CLI_AUTO_COMPACT_OVERRIDE` via exact `math/big.Int` decimal floor arithmetic (rejecting control characters, lengths `> 32`, and out-of-range values without clamping), execute the unified precedence table (without any post-reconciliation `applyContextWindowFallback` overriding pure `%` degradation), and NEVER substitute `nominalWindow` as `EffectiveLimit` or fabricate `used = pct * limit`.

#### Scenario: `AGY_CLI_AUTO_COMPACT_OVERRIDE` 精确取整、无 DB 纯 `%` 不被后置兜底破坏、切出 Orchestrator 与显式模型覆写

- **GIVEN** 名义物理窗口 `nominal = 1_048_576`
- **WHEN** 分别测试：(a) `"75.5%"`、`"0.5m"`、`" 800K "` 与非法 `"105%"`/`"2000000"`/`"0%"`/`"80%\n"`；(b) `behavior.agyLocalDb = false` 无 override，stdin 含 `current_usage=289_400, context_window_size=1_048_576, used_percentage=61`；(c) 同 (b) 设 `pricing.overrides.*.contextWindow = 256_000`（`cost.enabled = false`）；(d) 从 Orchestrator 切往普通模型 `claude-opus` 且 stdin 给 `used_percentage = 22`
- **THEN** (a) 分别解析为 `791_674`/`500_000`/`800_000` 与全部拒绝；(b) 端到端最终输出严格为纯 `61%`（`ObservedUsed==289_400`, `PhysicalLimit==1_048_576` 保留于诊断）；(c) 显式覆写生效 `256_000`；(d) 识别切出 Orchestrator 降级纯 `22%`

### Requirement: 四端统一 `agent-hud -p` 版本化非放宽隐私门控、无 env 双向重投影与 `--plain` 完整对齐

When `agent-hud -p` / `inspect` renders a session in TUI, `--plain`, or `--json` mode, `InspectService` SHALL resolve configuration and enforce `snap.PrivacyPolicyVersion == 1 && !snap.AgyLocalDbDenied && !snap.ExplicitConfigUsed && (!snap.WorkspaceConfigMayApply || cwdVerified) && convRootVerified && ResolveEffectiveAgyLocalDb(...) == true` BEFORE running read-only `supplementState` or any `ChangeSignature` probe (denying fresh DB discovery on legacy v0, unknown-version, explicit-config, unverified-workspace, or mismatched-CLI-root snapshots while preserving display compatibility), preserve and reproject `ContextDiagnostics` cleanly in both `autoCompact ↔ physical` directions from `ContextSourceEvidence` (preserving `Estimated` in physical mode and immune to catalog drift), replace stale non-zero Codex estimates ONLY when live rollout proves freshness (`RolloutOffset` advanced, compatible `RolloutSourceGen`/`RolloutCompactions` & model), include all snapshot authorization fields in `sessionHashPayload` for 5s deduplication, and display without any disk writes: (1) context budget reconciliation summary (incl. optional `CompactTriggerTokens`); (2) coherent Layer 1 API token breakdown; (3) Layer 2 Agy 10-category `TokenBreakdown`; and (4) `Tokens` and `MCP` in `--plain` parity with TUI, with all strings redacted via `RedactExternalDTO` and 5-locale keys synchronized.

#### Scenario: `agent-hud -p` 拦截旧版/显式/未验签/异根快照、5s 权限变更不去重、双向重投影、新鲜 rollout 替换与 5 语对齐

- **GIVEN** (a) 旧版 v0 快照（`PrivacyPolicyVersion=0`）、`--config` 快照（`ExplicitConfigUsed=true`）、CWD 脱敏 HMAC 验签失败快照、以及 `AgyConvRootDigest` 与当前 `ANTIGRAVITY_CLI_CONFIG_DIR` 不匹配的快照；(b) 5s 内同会话仅 `AgyLocalDbDenied` 由 `false` 变为 `true` 的两次快照保存（同步与异步存储）；(c) 含完整 `ContextSourceEvidence`（Agy 10 类 + Orchestrator + 敏感 `OverrideRaw="sk-ant-secret123456"`；Pi 自定义 `reserveTokens=30000`；Codex `Estimated=true, Used=42_000, RolloutOffset=1200`）的快照；(d) 较旧或替换的 rollout（`Offset=800`）vs 更新鲜的真实 rollout（`Offset=2400, input_tokens=55_000`）
- **WHEN** 在无原宿主环境变量下执行 `SessionSnapshotStore`/`AsyncSessionSnapshotStore` 保存及 `agent-hud -p --plain`/`--json`/TUI 渲染（含 `autoCompact ↔ physical` 切换与目录变动）并校验 5 语词典键
- **THEN** 全程零写盘；(a) 四类受限快照均零调用 `agydb` 采集与签名探测；(b) 5s 内权限变化不被去重吞掉；(c) 两个方向重投影准确且物理模式下仍保留 Codex `~` 估算标记，`OverrideRaw` 全量脱敏；(d) 旧 rollout 不覆盖快照，更新鲜 rollout（`Offset=2400`）将 Codex 更新为 `Used==55_000, Estimated==false`；`--plain` 与 TUI 均完整展示对账、Layer 1/2 Token 与 `MCP`；5 语键集合一致

## MODIFIED Requirements

### Requirement: 四宿主上下文窗口归一化、自动压缩对齐、相干 Layer 1 核算（含防计费双算）与模型切换清理（取代 `2026-12-25-02` Agy 仅物理窗口约定）

Across all four hosts (`agy`, `claude`, `pi`, `codex`), `RenderFallback`, and `PreviewService`, the context normalization and reconciliation pipeline SHALL compute `PhysicalLimit` decoupled from `cost.enabled` via shared pure `ResolvePhysicalContextWindow` (separating configured physical capacity from Codex `host_usable`), preserve raw `HostUsedPct`, NEVER fabricate `Context.Used` via `used_percentage × limit`, invalidate stale context evidence on model switches, enforce coherent Layer 1 `TokenStats` accounting (normalizing undersized totals, preserving write-only cache, preventing `cost_resolver.go` aggregate pricing double-charge via `HasUncachedInput`, and performing versioned zero-repricing `CostState` transition for Pi `cacheWrite1h`), and reconcile `Context` per the unified precedence table:
- **Claude Code**：独立于 stdin effort 读取 `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json`（`NormalizeDiskless` 跳过）；解析 `DISABLE_AUTO_COMPACT`/`DISABLE_COMPACT`、`CLAUDE_CODE_AUTO_COMPACT_WINDOW`（支持整数与十进制 `K`/`M`，正值 `<100k` 钳至 `100k`，上限封顶 `PhysicalLimit`）与 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`（`1..100`）；仅官方 Anthropic 1M 路径在无覆写时默认候选 `400_000`；区分 `EffectiveLimit` 分母与诊断 `CompactTriggerTokens`（`CompactTriggerEstimated=true`）；全 0 `current_usage` 视同 `null`；仅在显式宿主 `0%` 或 `compact_boundary` 之后阻断旧 transcript 回填。
- **Pi**：两端白名单（`adapters/pi/client.ts` 与 `daemon/server.go`）同步放行 `PI_CODING_AGENT_DIR`；按精确 `provider/id` 键、字段级继承与信任边界（默认仅读全局设置）解析 `compaction`（显式 `reserveTokens=0` 有效、`>= PhysicalLimit` 回退 `PhysicalLimit`、仅 `enabled=true` 不算显式 reserve）；切模型 `getContextUsage()` 返回 `undefined`/抛错时清空旧上下文；修复 `cacheWrite1h` 重复计入 `cacheWrite5m`、低报/缺失 `totalTokens` 归一化至维度和，透传 `usage.reasoning_tokens` 与 `usage_accounting_version: 2`。
- **Codex CLI**：实现 `port.DisklessNormalizer`（`NormalizeDiskless` 跳过 `config.toml` 读盘与锁）；读取 `${CODEX_HOME:-~/.codex}/config.toml` 顶层与活动 `[profiles.<profile>]`；严格区分原始物理窗口与 `host_usable`；`codex_speed.go` 仅由累计/按 `response_id` 去重记录推进 `AppliedReasoning`/`AuthoritativeReasoning`（`last_token_usage` 仅作单轮诊断不重复累加）、`turn_context` 切模型清除旧上下文、压缩后识别 `last_token_usage.total_tokens` 标 `Estimated=true` 并支持覆盖 stdin `0`（在物理模式亦保留 `~`）；旧 v3 游标经 `NeedsTelemetryMigration` + `verifyZeroDeltaTelemetryMigration` 补齐遥测且不推进既有正 `SourceGen`（安全处理 `SourceGen==0` 并保留未锚定重校准回归）。
- **Antigravity CLI**：共享 `paths.AgyCLIConfigDir(env)` 与 `WorkspaceInfo.ConversationID`；按统一优先级与 Agy DB 契约执行对账与 `physical` 模式渲染（保留 512k `provisional` 防误缩）。

#### Scenario: Claude Code 独立输入矩阵（1M/400K、3P 网关、触发阈值、stdin effort 并发读 settings、全 0 对象与覆写）

- **GIVEN** 各子用例使用独立原始输入：
  - (a) 官方 `claude-sonnet-5`, `window=1M`, `used=320k`, `hostPct=80`（默认 `autoCompact`）；
  - (b) 同 (a) 切 `budgetMode="physical"`；
  - (c) 同 (a) 但 `hostPct=53`（未知 `--autocompact 600K`）；
  - (d) 同 (a) 但设 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE="50"` 且 `hostPct=32`；
  - (e) 官方 `claude-sonnet-5`, `window=1M`, `effort="high"`, `used=300k`, `hostPct=50` + `settings.json` `autoCompactWindow=600000`；
  - (f) 设 `ANTHROPIC_BASE_URL=https://gw.example.com`（3P 网关）, `window=1M`, `used=320k`, `hostPct=32`；
  - (g) 压缩后 `current_usage={0,0,0,0}, used_percentage=null`（有 `compact_boundary`）vs 非压缩无 `current_usage`/`used_percentage` 但 transcript 含 80k 有效轮次；以及 `current_usage=null, used_percentage=0` + 旧 transcript 150k；
  - (h) `claude-sonnet-4-6`, `window=200k`, `used=100k`, `hostPct=50` + `pricing.overrides["claude-sonnet-4-6"].contextWindow=1_000_000`（`cost.enabled=false`）
- **WHEN** 分别执行渲染
- **THEN** (a) `80% 320k/400k`；(b) `32% 320k/1M`；(c) 降级纯 `53%`；(d) `32% 320k/1M` 且 `CompactTriggerTokens==500_000`（`CompactTriggerEstimated==true`）；(e) 独立读 settings 对账得 `50% 300k/600k`；(f) 3P 网关不强套 400K，得 `32% 320k/1M`；(g) 全 0 压缩态显 `?`、非压缩无边界态回填 `40% 80k/200k`、显式 `0%` 阻断 150k 泄露；(h) `10% 100k/1M`

#### Scenario: Pi 精确 `provider/id`、字段级继承、oversized reserve、`cacheWrite1h` 去双算与旧 `CostState` 零回算过渡

- **GIVEN** Pi 会话 `anthropic/claude-sonnet-4-5`（`contextWindow = 200_000`），含 `usage = {input: 1000, output: 500, reasoning: 200, cacheRead: 400, cacheWrite: 1000, cacheWrite1h: 600}`（无 `cacheWrite5m`/`totalTokens`），以及另一份低报 `total_tokens=100_000`（`in=80k, out=20k, cr=60k, cw=10k`）与已有旧 `CostState`（`LockedUsage.CacheWrite5m=1000`）的分支会话
- **WHEN** 分别测试：(a) 裸键 vs 精确 `"anthropic/claude-sonnet-4-5"`、仅 `compaction.enabled=true`（无 reserve）、显式 `reserveTokens=0`、`reserveTokens=250_000`（超物理窗）与未信任项目配置；(b) Daemon IPC 传 `PI_CODING_AGENT_DIR`；(c) 切模型后 `getContextUsage()` 返回 `undefined`；(d) 校验 Layer 1 维度与旧 `CostState` 升级后再新增 `+100` 5m 写；(e) 无 `ModelUsage` 聚合计费路径
- **THEN** (a) 裸键与未信任项目配置均忽略，仅 `enabled=true` 继承默认 `16384` 得 `183_616`，显式 `0` 得 `200_000`（`pi_settings`），`250_000` 安全回退 `200_000`（`host`）；(b) Daemon 透传 `PI_CODING_AGENT_DIR` 且拒收凭据；(c) 清除旧上下文；(d) `cacheWrite5m=400, cacheWrite1h=600, CacheWrite=1000, Total=2900, Reasoning=200`、低报总计归一化至 `170_000`、旧 `CostState` 零历史回算且后续 `+100` 5m 写正常计增；(e) 聚合计费按 `UncachedInput=1000` 计价绝不双算缓存

#### Scenario: Codex 分离物理/可用窗口、无盘 `RenderFallback`、重复/last-only 推理去重、v3 零 `SourceGen` 迁移与物理模式保 `~`

- **GIVEN** (a) rollout 报 `model_context_window=258_400`（无 `config.toml`）；(b) `config.toml` `[profiles.work]` 配 `model_context_window=400_000` 与 `model_auto_compact_token_limit=380_000`/`250_000` 同时 rollout 报 `380_000`；(c) 压缩后 MCP stdin 报 `used_tokens=0`、rollout 报 `last_token_usage.total_tokens=42_000`，分别在 `autoCompact` 与 `physical` 模式渲染；(d) `codex_rollout_hybrid.jsonl`、重复 `token_count`、仅 `last_token_usage` 与旧 v3 游标（`SourceGen=3` 与 `SourceGen=0`）；(e) `RenderFallback` 配阻塞文件读者与 `turn_context` 切模型
- **WHEN** 执行渲染、回退与解析
- **THEN** (a) 保留 `25% 64.6k/258.4k`（不双扣 90%）；(b) 物理窗口选 `400_000`（非 `380_000`），压缩限额 `380k→360k` / `250k` 保持；(c) 两种模式下压缩态均保留 `Estimated=true`（`~42k/360k` 与 `~42k/400k`）；(d) 混合夹具与重复事件推理均精确为 `200`（last-only 不累加）、旧 v3 迁移补齐遥测且不推进 `SourceGen=3`；(e) `RenderFallback` 零触碰 `config.toml`，切模型清除旧上下文

#### Scenario: Claude `minimal` 条件零 Transcript、`PreviewService` 双模式与 Agy 并行顺序无关

- **GIVEN** (a) Claude `minimal` 完整上下文且 `cost.enabled=false`（窄屏 80 列与含 stdin `effort` 宽屏 120 列），对比缺上下文、宽屏缺 stdin `effort` 或 `cost.enabled=true` 的正例；(b) Agy 并行执行 `agydb` 与 `transcript`；(c) CLI `preview` 与 Studio 分别配置 `autoCompact` 与 `physical`
- **WHEN** 执行渲染与预览
- **THEN** (a) 满足条件时 `transcript.Collector` 调用严格为 `0`、`agydb` 零读盘；缺上下文/宽屏缺 effort/开计费正例仍正常触发 transcript；(b) Agy 两种完成顺序输出逐字节一致；(c) `preview` 反映两种 `budgetMode` 差异且零写盘

### Requirement: 二进制容量友好格式化与压缩估算 `~` 渲染（保留 `#1` 窄屏有空留分数、仅 L4/极窄剥离）

When formatting token capacities and `MetricRatio` in the layout engine, `FormatCompactCount` SHALL format exact binary-power capacities `1_048_576` (`1 MiB`) as `"1M"` and `2_097_152` (`2 MiB`) as `"2M"` while preserving existing decimal `B`/`M`/`k` formatting for all other values; AND `formatMetricEx` SHALL prefix `"~"` to the percentage and used-token numerator whenever `MetricRatio.Estimated == true` and `!unknownState`, preserving `#1 final-hud-v8` narrow-viewport behavior (retaining the fraction in ordinary 76–109-column narrow layouts when space permits, stripping to `~12%` under L4 `stripDetails` or `<76`-column `tiny`) across both ANSI and Codex `UiTree` emitters with strict zero-overflow single-line degradation.

#### Scenario: `1_048_576` / `2_097_152` 格式化与 `~` 估算在宽/窄/L4/极窄双发射器零超宽

- **GIVEN** 容量 `1_048_576`、`2_097_152`、`2_100_000`、`512_000`，以及 `Estimated: true, Used: 61_400, Limit: 512_000, UsedPct: 12.0` 的 `Context`
- **WHEN** 在领域层测试 `Builder.Build` 并在发射器测试包经 ANSI / Codex `UiTree` 双发射器在 120 列宽屏、80 列普通窄屏、触发 L4 `stripDetails` 的紧凑行与 64 列极窄屏渲染 4 套内置预设
- **THEN** `FormatCompactCount` 分别输出 `"1M"`、`"2M"`、`"2.1M"`、`"512k"`；120 列与空间充裕的 80 列输出 `~12% ~61.4k/512k`，L4 `stripDetails` 与 64 列极窄屏输出 `~12%`；双发射器所有视口均 0 超宽、0 折行、0 尾随空格且阈值色准确
