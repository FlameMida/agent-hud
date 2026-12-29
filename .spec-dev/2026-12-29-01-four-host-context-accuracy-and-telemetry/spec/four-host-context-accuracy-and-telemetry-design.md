# 四宿主上下文有效预算与只读本地遥测增强（four-host-context-accuracy-and-telemetry）设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md` 子项目 `#2 four-host-context-accuracy-and-telemetry`。

统一四个宿主（Antigravity CLI `agy`、Claude Code、Pi、Codex CLI）的上下文预算语义与本地遥测准确度：以「有效自动压缩上限」为默认口径（同时支持配置切回「物理窗口」），消除 Claude Code v2.1.336+ / Agy v1.5.30+ 百分比与物理分母错位、修复 Codex 压缩后上下文归零与可用窗口双重折扣问题、补齐 Pi 预留缓冲上限与 `cacheWrite1h` 重复计数缺陷，并以零新增依赖的纯 Go Zero-Mutation 只读 SQLite3/WAL + Protobuf 解析器采集 Agy 本地对话指标，将四端上下文预算对账、分层 Token Breakdown 与压缩/TTFT 诊断统一呈现在 `agent-hud -p`。

**成功标准**：
1. 默认 `context.budgetMode = "autoCompact"` 下，四宿主 `ctx` 进度条、百分比与容量分母统一对齐各自真实有效预算口径（区分宿主状态栏百分比分母与实际触发阈值），冷启动、切模型或无法对齐时诚实降级为纯 `%`（绝不拿物理窗口或 `pct × limit` 伪造分数，且后续兜底逻辑绝不覆盖已降级的纯 `%` 状态）；配置 `context.budgetMode = "physical"`（支持全局、工作区与 `hostOverrides.<host>`，并在 CLI `preview` / TUI Studio 实时生效）即可切回物理窗口且百分比与分数自洽。
2. Agy 在 `behavior.agyLocalDb = true`（默认，且受全局/工作区/IPC/Inspect 全链路非放宽策略门控）下，通过零新增 `go.mod` 依赖、基于身份钉住目录（`paths.OpenPinnedRoot`）的纯 Go 只读 SQLite3 B-tree + WAL-frame + Protobuf 流式解析器读取 `<agyCLIDir>/conversations/<convId>.db`（`gen_metadata` 与 `steps`），准确输出有效 `ctxMax`（含 Orchestrator `planner`/`executor` 双角色取 `min`）、`max(ctxUsed, providerInputTokens)`、压缩后固定开销+摘要 `~` 估算、10 类 `TokenBreakdown` 与原生实测 `ttft`/`stream` 速率；全程不创建/修改宿主目录 `-wal`/`-shm`/`-journal`、不拷贝整库到 `/tmp`、不接触任何凭据；读失败、格式不支持或配置关闭时静默降级至现有 `stdin + transcript.jsonl`。
3. Codex 正确区分原始物理窗口与宿主已缩减可用窗口（不对 `usable_context_window` 双重乘以 90%），压缩后识别 `last_token_usage.total_tokens` 本地估算并带 `~` 前缀展示（在后续真实轮次与运行中 Inspect 中可被最新实测覆盖），混合 rollout 推理 Token 去重不双算且不破坏既有 v3 游标 `SourceGen`；Claude Code 独立读取 `settings.json` 与自动压缩环境变量并对账区分窗口分母与触发阈值、正确处理压缩后 `null` 与全 0 对象；Pi 严格按精确 `provider/id` 键与工作区信任边界应用 `compaction` 配置、修复 `cacheWrite1h` 重复计数并透传 `reasoning_tokens`；二进制容量 `1_048_576` 与 `2_097_152` 均精确格式化为 `1M` / `2M`。
4. 状态栏严格维持 `#1 final-hud-v8` 宽/窄/L4/极窄布局与 76/80 列不超宽约束（以及既有 Claude 窄屏 `minimal` 与含 stdin effort 宽屏 `minimal` 零 Transcript 扫描门控）；`agent-hud -p`（TUI 弹窗、`--plain` 与 `--json`）完整展示四端上下文预算对账详情、Layer 1 口径自洽的统一 API Token 维度（含 `uncachedInput` 与 `reasoning` 子集）、Layer 2 Agy 10 类精确分项、压缩态与 MCP，支持无原宿主环境变量下的双向 `budgetMode` 无损重投影，且保持零写盘、全量脱敏与 5 语词典键一致。
5. 全量 Go 测试（含 `-race -shuffle=on`、真实 `sqlite3` CLI 差分测试、SQLite/WAL/Protobuf Fuzz 种子测试、独立构造的非自循环 Protobuf 二进制夹具测试与 `TestASTArchitectureBoundaries`）、Pi 适配器测试及 `CGO_ENABLED=0` 6 平台交叉构建全绿，无新增 `go.mod` 第三方依赖。

## 非目标

- 不读取任何宿主的 OAuth、Cookie、Token 或账户凭据文件（继续严守零凭据红线）。
- 不引入常驻本地 OTLP 监听端口或修改宿主 OpenTelemetry 配置（Claude Code 与 Codex 的精准 TTFT 仅存在于 OTel，本次保持零监听端口：Pi 原生流式实测、Agy 开启 DB 时原生实测、Claude 沿用多块/thinking 反推估算、Codex 保持 TTFT `unavailable`）。
- 不为 Claude Code 或 Pi 伪造压缩后启发式 Token 估算（两宿主压缩后官方显式返回 `null` 或全 0，维持诚实 `?` 或显式 `0%`）；不为 Pi 或 Codex 伪造类目级 Token Breakdown。
- 不扫描 Agy `conversation_summaries.db`（Agy 子代理继续沿用既有 `.system_generated/subagents/*.json` 采集）。
- 不改动 `#1 final-hud-v8` 既定行骨架、默认模块集合与状态栏无 TTFT 约束（不在状态栏新增 `cmp:N` 徽章或有效/物理双分母文字）。
- 不改动计费引擎 10 维双桶 `CostState` CAS、`SourceGen` 水位、账本 v2 因果 Outbox 或 `cost.enabled` 默认关闭契约（上下文窗口解析继续与 `cost.enabled` 完全解耦；既有 v3 Transcript 游标升级新遥测字段绝不推进 `SourceGen`）。
- **不可接受的结果（由下方 Scenario 验证）**：
  - 打开 Agy DB/WAL/journal 或执行快速探测时在宿主 `conversations/` 目录生成、修改或触摸 `-shm`/`-wal`/`-journal` 文件，或将整库拷贝至 `/tmp`，或允许符号链接祖先/叶节点逃逸；
  - 将冷启动物理窗口（如 `1M`）伪装为有效压缩上限、在 `!hasUsed` 时用 `used_percentage × limit` 反算虚假 `used`，或渲染后置兜底重新覆写已刻意降级的纯 `%` 状态；
  - 工作区 `.agent-hud.jsonc` 放宽全局关闭的 `behavior.agyLocalDb: false`、工作区根 `false` 被全局 `hostOverrides.agy: true` 覆盖、JSONC `null` 静默转为默认允许、IPC 非默认 `ConfigPath` 绕过全局禁读、独立 `agent-hud -p` 对显式 `--config` 或未通过 HMAC 验签的脱敏工作区快照 fail-open 探测私有 DB、或渲染中途配置重载撤权后仍发布已采集的 DB 遥测；
  - Agy DB 摘要正文、`errorText` 或原始未脱敏模型名被写入缓存文件、`SessionSnapshot` 或 `agent-hud -p` 输出；
  - 同 CWD 下不同 Agy 会话在 `SWRCoordinator` 串用缓存、WAL 复写旧页未穿透、取消的生成行污染 `CurrentTokSec` 阻止 Hook 回退、或 `agydb` 与 `transcript` 并行调度顺序影响最终渲染结果；
  - 引入任何第三方 SQLite 或 Protobuf 依赖破坏零新依赖与 `CGO_ENABLED=0` 静态体积约束，或违反 `TestASTArchitectureBoundaries` 与 `ADR-0013` 全局两层锁序。

## 关键决策

- **上下文默认口径修订（用户明确决定，取代 `2026-12-25-02` Agy 仅物理窗口决定）**：新增配置项 `context.budgetMode`（枚举 `"autoCompact" | "physical"`，默认 `"autoCompact"`，支持全局、工作区 `.agent-hud.jsonc` 与 `hostOverrides.<host>`，接入 `jsonc/store.go` 原始 AST 校验拒绝 `null`/空串/非法值，接入 `schemas/config.schema.json` 根级与 `hostOverrideProfile` 双层级，以及 CLI `preview` 与 TUI Studio 实时预览）。取代 `.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/spec/agy-display-and-threshold-accuracy-design.md` 中“Agy 仅维持物理窗口口径”的旧决定；用户随时可设为 `"physical"` 切回物理窗口。
- **有条件放行 Agy 私有对话指标只读采集、全链路隐私权限门控与 Daemon 环境白名单扩展（用户明确决定，新建 [ADR-0014](../../adr/0014-four-host-effective-context-and-readonly-agy-db.md) 取代 `ADR-0010` 并增补修订 `ADR-0011`）**：
  - 新增配置项 `behavior.agyLocalDb`（`*bool`，默认 `true`，接入 `jsonc/store.go` 原始 AST 校验强制真实 JSON 布尔、拒绝 `null`）。
  - **独立于显示展平的单一权威隐私裁决函数** `config.ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool`：
    - 真值表：若 `loadErr != nil`（含 `ErrWorkspaceConfigInvalid`、`ErrConfigRecoveredFromUndo` 与显式 `--config` 缺失 `os.ErrNotExist`）→ `false`；若全局根、全局 `hostOverrides[hostID]`、工作区根、工作区 `hostOverrides[hostID]` 四者中**任一**显式为 `false` → `false`（彻底消除工作区根 `false` 被全局 `hostOverrides.agy: true` 覆盖的隐患）；其余 → `true`。
    - `MergeWorkspaceOverlay` 同时执行单调收紧（阻止工作区根或工作区 host 放宽全局根/全局 host 的 `false` 并记 `config.SecurityWarning`，且当工作区根为 `false` 时同步收紧合并态 `HostOverrides`）。
    - **IPC 信任边界**：与 `netPolicy` 对称，当 `strings.TrimSpace(req.ConfigPath) != "" && !req.IsCLIExplicitConfig`（Daemon IPC 传入非默认 `ConfigPath`）时强制 `agyLocalDbAllowed = false`。
    - **渲染中途配置重载撤权**：`RenderService` 采集后有界重载配置时，无论重载成功或失败均重新计算 `agyLocalDbAllowed`（重载失败 fail-closed 置 `false`）；若变为 `false`，立即清空 `state.AgyDB = nil` 并丢弃对应的延迟 SWR 后台刷新与暂存缓存提交（诚实声明：仅阻断结果发布与后续探测，不追溯中止重载前已开始的只读句柄）。
    - **`InspectService` 非放宽边界**：`port.SessionSnapshot` 新增非放宽持久化标志 `AgyLocalDbDenied bool`、`ExplicitConfigUsed bool`、`WorkspaceConfigMayApply bool`；`InspectService` 仅在 `!snap.AgyLocalDbDenied && !snap.ExplicitConfigUsed && (!snap.WorkspaceConfigMayApply || cwdVerified) && ResolveEffectiveAgyLocalDb(...) == true` 时允许实时 `agydb` 采集与 `ChangeSignature` 探测，否则零接触 `conversations/`。
  - 新建 `ADR-0014` 显式规范性吸纳并完整延续 `ADR-0010` 全部其余有效条款，与 `ADR-0013` 的 `agent-hud update --background` 联网通道保持一致；同时增补修订 `ADR-0011` 第 1 条的 Daemon 5 键环境白名单为 6 键白名单（`adapters/pi/client.ts` 与 `internal/adapter/inbound/daemon/server.go` 同步放行非敏感路径键 `PI_CODING_AGENT_DIR`）。
- **零依赖纯 Go 只读 SQLite3 B-tree + WAL 与 Protobuf 流式解码器（用户明确决定，记入 `ADR-0014`）**：在当前 `CGO_ENABLED=0` 静态二进制 13.4 MB、6 平台交叉构建、零新增 `go.mod` 依赖及无条件 Zero-Mutation 约束下（说明：标准 SQLite 虽在既有可读 `-shm` 等受限条件下支持只读 WAL，但无法在任意 WAL/缺 `-shm` 态提供无 `/tmp` 拷贝的无条件零修改保证，且嵌入式引擎显著增大静态体积与构建成本），采用基于 `paths.OpenPinnedRoot` 目录身份钉住的纯 Go 流式 SQLite3 B-tree + WAL 解析器与零依赖 Protobuf 解码器（锁定参考 `ifelseboyxx/agy-hud@399a32189b0e0f57a9f0c22b83bf5bae2833c31a`，面向 Agy CLI `v1.5.15–v1.5.30+`），遇到 `WITHOUT ROWID`/虚拟表/非 UTF-8/非空 `-journal`/生成列/非常量列默认值一律 fail-closed 静默降级至现有 `stdin + transcript.jsonl`。
- **HUD 状态栏与 `agent-hud -p` 分工（用户明确决定）**：状态栏严守 `#1 final-hud-v8` 布局、模块及宽/窄/L4/极窄降级契约（普通 76–109 列窄屏按 `#1` 既有行为在空间允许时保留分数，仅 L4 `stripDetails` 与 `<76` 列 `tiny` 剥离分数）；所有预算对账明细、触发阈值、Layer 1 统一 API Token 维度、Layer 2 Agy 10 类精确分项及补齐 `--plain` 缺失的 `Tokens`/`MCP` 统一在 `agent-hud -p`（TUI / `--plain` / `--json`）呈现。
- **两段式解耦上下文求值、共享物理窗口解析、无盘回退与快照无损重投影（代理设计选择）**：
  - 提取共享纯领域物理窗口解析函数 `hud.ResolvePhysicalContextWindow(overrideLimit, hostLimit int64, hostLimitSource, modelID string, catalogLimit, usedTokens int64) (limit int64, source string)`（实现 `override > host > model_tag > catalog > builtin`，保留 Agy 512k `provisional` 保护），解除 `EvaluateTelemetryReadOnly` 对 `CostResolver != nil` 的依赖，并**移除**评估后的 `applyContextWindowFallback(&state)` 调用，彻底杜绝后置兜底破坏 `stdin_pct_only`/`degraded` 降级态。
  - `RenderFallback`（无盘应急路径）同样调用无 IO 的 `ResolvePhysicalContextWindow` + `ReconcileContextBudget`（传入 stdin、env 与内存 `lastKnownProfile`），对无法无盘读取的宿主配置文件与 Agy DB 诚实降级（不宣称冷应急路径与有 DB 正常渲染等价）。
  - CLI `preview`（`PreviewService`）与 TUI Studio 预览样本提供确定性原始上下文证据并经 `ReconcileContextBudget` 投影，确保切换 `context.budgetMode` 时实时预览同步反映差异且保持零写盘。
  - `ContextDiagnostics` 嵌入版本化脱敏结构 `Evidence *ContextSourceEvidence`（记录脱敏后的原始宿主百分比/用量/上限与四宿主数值型预算提示），使独立终端运行的 `agent-hud -p` 无需原宿主环境变量即可在 `autoCompact ↔ physical` 间双向无损重投影；历史旧快照（`Evidence == nil`）按保守兼容路径展示而不覆盖原上下文。
- **独立 `agydb` 采集器、会话级 SWR 隔离、带锁缓存连续性与统一 Agy 根目录（代理设计选择）**：
  - `hud.WorkspaceInfo` 新增 `ConversationID string`（保留 `SessionID` 供 Hook/计费使用，`agydb` 优先用 `ConversationID`、缺省回退 `SessionID`）；新增统一函数 `paths.AgyCLIConfigDir(env)`（`ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > <HOME>/.gemini/antigravity-cli`）被 `agydb`、`transcript/agy.go` 与 `storage/settings/json_settings.go` 三处共用。
  - `agydb` 缓存与 `SWRCoordinator` 域键均以 `sha256(canonicalConvRoot + "\x00" + convId)[:16]` 隔离（绝不按 CWD 共享，且禁止 SWR 为 `agydb` 替换 `Workspace.TranscriptPath`）；缓存写入经 `port.LockedCacheStore.WithEntryLock("agydb", key, ...)` 做基线复验防旧写覆盖新写；`FileCache.PruneOlderThan` 对 `"agydb"` 同步启用与 `"transcript"` 同等的锁内身份与过期复验，并同步注册 `"agydb"` 至 `file_cache.go` 与 `paths/sweeper.go` 的 `managedCacheBuckets`。
- **四宿主边界精确对齐（代理设计选择）**：
  - **Claude Code**：`SettingsCache` 独立于 stdin effort 解析结果始终按需读取 `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json`（`NormalizeDiskless` 跳过）；`CLAUDE_CODE_AUTO_COMPACT_WINDOW` 正值 `< 100_000` 向上钳制至 `100_000`（`<= 0` 或非法忽略）；`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` 严格校验 `[1, 100]`；区分 `EffectiveLimit`（状态栏百分比分母）与 `CompactTriggerTokens`（诊断触发阈值）；将全 0 `current_usage` 对象视同 `null`（避免伪造 `0% 0/400k`），仅在存在后续 `compact_boundary` 或显式宿主 `0%` 时阻断旧 transcript 回填（保留正常无边界场景下的 transcript 回填）。
  - **Pi**：`SettingsCompactionCache` 仅按精确 `provider + "/" + modelID` 匹配 `modelOverrides`、校验非负安全整数；未获 Pi 扩展显式传入项目信任标志时，Go normalizer 仅读取受信任全局 `${PI_CODING_AGENT_DIR:-~/.pi/agent}/settings.json`（不无条件读取未信任 `<cwd>/.pi/settings.json`）；在 `adapters/pi/state.ts` 同步修复 `cacheWrite1h` 重复计入 `cacheWrite5m` 的既有缺陷、补齐缺失 `totalTokens` 时的缓存维度、并在 `getContextUsage()` 返回 `undefined`/异常时清空旧模型上下文。
  - **Codex CLI**：区分已知原始物理窗口与宿主已缩减 `usable_context_window`（不对已缩减可用窗口再乘 90%）；`codex_speed.go` 使用独立 `AppliedReasoning`/`AuthoritativeReasoning` 水位对混合 rollout 去重，并在 `turn_context` 切模型时清除旧上下文观测；以独立 `TelemetryFieldsVersion` 校准旧 v3 游标而不推进 `SourceGen`；rollout 上下文观测独立存储于 `CanonicalState` 内部字段，确保运行中 `Inspect` 可用最新真实观测替换旧非零估算值。

## 术语

- **有效上下文预算（Effective Context Budget）**：宿主状态栏与上下文容量条所对齐的有效窗口分母（区别于模型原始物理窗口 `Physical Context Window`；当宿主将百分比分母与实际自动压缩触发线分离时，触发阈值另行记录于 `CompactTriggerTokens`）。_Avoid_：HardLimit、NominalBudget。
- **零污染只读 SQLite 扫描（Zero-Mutation Read-Only SQLite Scan）**：以纯 Go 经身份钉住目录句柄只读按页流式解析 SQLite3 B-tree 与 WAL 帧叠加、并结合逻辑 WAL 提交水位与读写前后快照校验（有界重试防并发撕裂，不宣称替代内核级原子快照锁）的采集机制，全程不向宿主目录创建或修改 `-shm`/`-wal`/`-journal` 且不向临时目录拷贝整库。_Avoid_：TempCopySQLite、DirectROOpen。

## 关键接口与数据契约

### 1. 配置项与 CLI 接口

调用方正常用法：
- `agent-hud config get context.budgetMode`（默认 `"autoCompact"`）、`agent-hud config get behavior.agyLocalDb`（默认 `"true"`）
- `agent-hud config set context.budgetMode=physical` / `autoCompact`、`agent-hud config set hostOverrides.claude.context.budgetMode=physical`、`agent-hud config unset context.budgetMode`
- `agent-hud config set behavior.agyLocalDb=false` / `true`、`agent-hud config set hostOverrides.agy.behavior.agyLocalDb=false`、`agent-hud config unset behavior.agyLocalDb`
- `agent-hud config apply --patch-json '{"set":{"context.budgetMode":"physical","behavior.agyLocalDb":false}}' --json`
- 失败结果：非法枚举、`null`（如 `{"behavior":{"agyLocalDb":null}}` 或 `{"context":{"budgetMode":null}}`）、空字符串或非布尔值均在 JSONC 原始 AST 校验阶段返回错误（fail-closed）；工作区 `.agent-hud.jsonc` 试图放宽全局 `behavior.agyLocalDb: false` 时被忽略并记录 `config.SecurityWarning`。

```go
type ContextSpec struct {
    BudgetMode string `json:"budgetMode,omitempty"` // "" (defaults to "autoCompact") | "autoCompact" | "physical"
}
// BehaviorSpec adds:
// AgyLocalDb *bool `json:"agyLocalDb,omitempty"` // nil defaults to true
// Policy resolver (domain/config):
func ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool
```

### 2. 领域模型与共享结构冻结契约（`internal/domain/hud/`）

```go
// MetricRatio adds:
// Estimated      bool    `json:"estimated,omitempty"` // true for post-compaction host-aligned estimates (renders "~" prefix)
// HostUsedPct    float64 `json:"-"`                   // raw host-reported used_percentage preserved before reconciliation
// HasHostUsedPct bool    `json:"-"`
// HasHostUsed    bool    `json:"-"`

// WorkspaceInfo adds:
// ConversationID string `json:"conversationId,omitempty"` // Agy conversation_id (preserved alongside SessionID)

// TokenStats adds (Layer 1 unified coherent API dimensions):
// UncachedInput int64 `json:"uncachedInput,omitempty"` // prompt input excluding cache read/write
// Reasoning     int64 `json:"reasoning,omitempty"`     // thinking/reasoning subset of Output (never added into Total)

// CanonicalState adds:
// ContextDiagnostics      *ContextDiagnostics `json:"contextDiagnostics,omitempty"` // persisted & redacted in SessionSnapshot
// HostContextHints        *HostContextHints   `json:"-"` // internal host env/settings inputs, never serialized
// AgyDB                   *AgyDBTelemetry     `json:"-"` // internal agydb collector payload, never serialized
// RolloutContextUsed      int64               `json:"-"` // internal transcript/rollout latest prompt observation
// RolloutContextLimit     int64               `json:"-"` // internal transcript/rollout latest window observation
// RolloutContextEstimated bool                `json:"-"` // true when Codex post-compaction local estimate
// HasRolloutContext       bool                `json:"-"` // distinguishes fresh rollout observation from stale snapshot

type HostContextHints struct {
    AutoCompactDisabled   bool
    // Claude
    ClaudeEnvWindow       int64  // clamped >= 100_000 when positive
    ClaudeSettingsWindow  int64  // modelSettings > top-level, >= 100_000
    ClaudePctOverride     int    // 1..100 when valid, 0 = unset
    ClaudeOverrideRaw     string
    // Pi
    PiReserveTokens       *int64 // non-nil when explicitly set in settings/payload (allows explicit 0)
    PiHasExplicitSetting  bool
    PiProjectTrusted      bool
    // Codex
    CodexConfigWindow     int64  // config.toml model_context_window (raw physical)
    CodexAutoCompactLimit int64  // config.toml model_auto_compact_token_limit
    CodexWindowIsUsable   bool   // true when host/rollout window is Codex usable_context_window
    // Agy
    AgyOverrideRaw        string // raw AGY_CLI_AUTO_COMPACT_OVERRIDE
}

type AgyDBTelemetry struct {
    Available           bool
    DBReadFailed        bool
    ScanChangeSig       string // validated pre/post snapshot signature for SWR publication
    PhysicalRowCount    int64
    MaxSQLIdx           int64
    UsableGenCount      int64
    LatestUsableGenIdx  int64
    CtxUsed             int64
    CtxMax              int64
    ProviderInputTokens int64
    LastModelName       string // sanitized via SanitizeExternalModelIdentifier
    LastModelFamily     string
    IsOrchestrator      bool
    PlannerLimit        int64
    ExecutorLimit       int64
    ActiveRole          string // "planner" | "executor" | ""
    CompactionActive    bool
    CompactionCount     int
    CompactionSummaryEst int64
    PreCompactionIn     int64
    PreCompactionUsed   int64
    TokenBreakdown      *ContextTokenBreakdown
    Speed               *SpeedInfo // nil if no eligible non-canceled speed sample
    CumulativeReasoning int64
    CumulativeUncached  int64
    CumulativeCacheRead int64
    CumulativeCacheWrite int64
    CumulativeOutput    int64
}

type SanitizedHostBudgetHints struct {
    AutoCompactDisabled   bool   `json:"autoCompactDisabled,omitempty"`
    ClaudeExplicitWindow  int64  `json:"claudeExplicitWindow,omitempty"`
    ClaudeExplicitSource  string `json:"claudeExplicitSource,omitempty"` // "claude_env" | "claude_settings" | ""
    ClaudePctOverride     int    `json:"claudePctOverride,omitempty"`
    PiReserveTokens       *int64 `json:"piReserveTokens,omitempty"`
    PiHasExplicitSetting  bool   `json:"piHasExplicitSetting,omitempty"`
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
    SchemaVersion     int                       `json:"schemaVersion"` // 1
    HostUsed          int64                     `json:"hostUsed,omitempty"`
    HasHostUsed       bool                      `json:"hasHostUsed,omitempty"`
    HostLimit         int64                     `json:"hostLimit,omitempty"`
    HostLimitSource   string                    `json:"hostLimitSource,omitempty"`
    HostUsedPct       float64                   `json:"hostUsedPct,omitempty"`
    HasHostUsedPct    bool                      `json:"hasHostUsedPct,omitempty"`
    ObservedUsed      int64                     `json:"observedUsed,omitempty"`
    ObservedEstimated bool                      `json:"observedEstimated,omitempty"`
    Hints             *SanitizedHostBudgetHints `json:"hints,omitempty"`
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
    PhysicalLimitSource     string                   `json:"physicalLimitSource,omitempty"`
    EffectiveLimit          int64                    `json:"effectiveLimit,omitempty"`
    EffectiveLimitSource    string                   `json:"effectiveLimitSource,omitempty"`    // "override" | "host" | "agy_db" | "agy_db_orchestrator" | "agy_override" | "claude_env" | "claude_settings" | "claude_default" | "pi_settings" | "pi_default" | "codex_config" | "codex_default" | "disabled" | "unknown"
    CompactTriggerTokens    int64                    `json:"compactTriggerTokens,omitempty"`    // optional diagnostic trigger threshold when distinct from EffectiveLimit
    AutoCompactDisabled     bool                     `json:"autoCompactDisabled,omitempty"`
    OverrideRaw             string                   `json:"overrideRaw,omitempty"`
    ReconcileState          string                   `json:"reconcileState,omitempty"`          // "authoritative" | "override" | "compacted_estimated" | "compacted_unknown" | "stdin_pct_only" | "physical_mode" | "degraded"
    CompactedActive         bool                     `json:"compactedActive,omitempty"`
    CompactionEstimatedUsed int64                    `json:"compactionEstimatedUsed,omitempty"`
    ObservedUsed            int64                    `json:"observedUsed,omitempty"`            // preserves known raw usage even when display degrades to pure "%"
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
    CatalogRawLimit     int64 // optional catalog/builtin raw window for Codex usable-window disambiguation
    AgyLocalDbEnabled   bool
    Hints               *HostContextHints
    AgyDB               *AgyDBTelemetry
}
```

**各 `ReconcileState` 对应 `MetricRatio` 精确输出真值表**：

| `ReconcileState` | `Used` | `Limit` | `HasLimit` | `HasPct` | `UsedUnknown` | `Estimated` | 宽屏显示示例 |
|---|---|---|---|---|---|---|---|
| `authoritative` / `override` / `physical_mode` | `> 0` 或显式 `0` | `> 0` | `true` | `true` | `false` | `false` | `42% 215k/512k` |
| `compacted_estimated` | `est > 0` | `> 0` | `true` | `true` | `false` | `true` | `~12% ~61.4k/512k` |
| `compacted_unknown` | `0`（估算存于 `CompactionEstimatedUsed`） | `0` | `false` | `false` | `true` | `true` | `?`（隐藏压缩前陈旧 `%`） |
| `stdin_pct_only` | `0`（原始已知用量保留于 `ObservedUsed`） | `0` | `false` | `true` | `true` | `false` | `61%`（纯 `%`） |
| `degraded` | `0` | `0` 或 `effLimit`（仅 Pi/Claude 压缩后已知窗） | 按需 | `false` | `true` | `false` | `?` 或 `? ?/183.6k` |

**四宿主 × 双模式统一优先级总表（含 `pricing.overrides.<m>.contextWindow`）**：
- **`physical` 模式（四宿主统一）**：`Limit = PhysicalLimit`（`override > host > model_tag > catalog > builtin`），`UsedPct` 由 `used / PhysicalLimit` 派生；`!hasUsed` 时不反推 `used`。
- **`autoCompact` 模式**：
  1. **Agy**：`AGY_CLI_AUTO_COMPACT_OVERRIDE`（无 DB 或 `/resume` 对账命中）> 权威 Agy DB `ctxMax`（Orchestrator 双角色 `min`）> 显式 `pricing.overrides.<m>.contextWindow`（`PhysicalLimitSource == "override"` 且 `hasUsed`）> `stdin_pct_only`（纯 `%`）> `degraded`（`?`）。
  2. **Claude**：`DISABLE_AUTO_COMPACT`/`DISABLE_COMPACT`（`PhysicalLimit`, `"disabled"`）> `CLAUDE_CODE_AUTO_COMPACT_WINDOW`（`>=100k`，正值 `<100k` 向上钳制至 `100k`，超过 `PhysicalLimit` 时封顶于 `PhysicalLimit`）> `settings.json`（`modelSettings[model].autoCompactWindow` > `autoCompactWindow`）> 显式 `pricing.overrides.<m>.contextWindow`（无 Claude 自动压缩覆写时直接作分母并重算 `%`）> 默认窗口（`PhysicalLimit >= 1_000_000` 且未设 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` 时候选 `400_000`，其余为 `PhysicalLimit`）；有实测 `used > 0 && hostPct > 0` 且非 `pricing.overrides` 强制覆写时，按容差 `max(1.5, pct*0.05)` 依次对账 `candidateWindow` 与 `PhysicalLimit`（命中前者标对应源，命中后者标 `"host"`，双失配降级 `stdin_pct_only`）；`CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`（`1..100`）写入 `CompactTriggerTokens = min(defaultTrigger, floor(window * pct / 100))` 供 `agent-hud -p` 诊断，并在 1M 无显式窗口时将默认基准窗切回 `PhysicalLimit`。
  3. **Pi**：`AutoCompactDisabled`（`PhysicalLimit`）> 显式 Pi `settings.json` `compaction`（`PhysicalLimit - reserveTokens`，支持显式 `0`）> 显式 `pricing.overrides.<m>.contextWindow`（无显式 Pi 配置时）> 默认 `PhysicalLimit - 16384`（若 `PhysicalLimit <= 16384` 则 `PhysicalLimit`）。
  4. **Codex**：`config.toml` `model_auto_compact_token_limit`（有已验证原始物理窗口时钳制 `<= floor(rawPhysical * 9 / 10)`；仅有已缩减 `usable` 窗口时钳制 `<= usable`；无窗口时独立生效）> 显式 `pricing.overrides.<m>.contextWindow`（无 `config.toml` compact limit 时）> 已验证原始物理窗口的 `90%`（当来源为 `config.toml` `model_context_window`、`override` 或与报告窗口一致的原始窗口时）> 宿主已缩减 `usable_context_window`（`"host"`，绝不二次乘以 90%）。

### 3. Layer 1 统一 API Token 核算不变式

- 统一优先采用同一相干数据源（会话累计维度：transcript/rollout/Pi branch/Agy DB/Codex `total`，缺累计源时才用单轮 stdin），严禁拼凑不同时间作用域的独立字段最大值导致 `Total < UncachedInput + CacheRead + CacheWrite + Output`：
  - `UncachedInput` = 不含缓存读写的未缓存输入；`CacheRead` = 缓存读；`CacheWrite` = 缓存写（`CacheRead == 0` 且 `CacheWrite > 0` 时仍须完整保留 `CacheWrite`）；`Output` = 输出（含 `Reasoning` 子集）；`Reasoning` = 推理子集（永不加进 `Total`）；`Input = UncachedInput + CacheRead + CacheWrite`；`Total >= Input + Output`；`CacheRatio` 仅从获胜相干源的 `CacheRead / Input` 计算。

### 4. Agy SQLite3/WAL 流式解析、Protobuf 线格式与 `agydb` 缓存契约

1. **统一目录身份钉住打开器**：对 `<convId>.db`、`-wal`、`-journal` 及 `FastChangeSignature`/`ReadFileVersionTag` 统一经 `paths.OpenPinnedRoot(convDir)` 打开（校验 `convDir` 规范路径在 `<agyCLIDir>` 下且本身非符号链接；校验叶名合法；`root.Lstat` 非符号链接常规文件 → `root.OpenFile(leaf, os.O_RDONLY, 0)` → `f.Stat()` 与 `os.SameFile` 句柄一致校验）。任何非空 `-journal` 在快速探测与最终校验阶段一律 fail-closed 拒绝（包括阻断命中旧缓存）。
2. **WAL 逻辑提交水位、缩容与 Page 1 权威性**：
   - 仅当有效帧的 `dbSize > 0` 时将该事务全部缓冲帧提交至 `pageOverlay`，更新 `logicalDBPages = dbSize`，**删除 `pageOverlay` 中全部 `pgno > logicalDBPages` 的过期页**，并拒绝后续越界页访问；
   - WAL 校验支持 `0x377f0682`（小端输入字）与 `0x377f0683`（大端输入字）两种魔数，存储校验和恒大端；遇到首个 salt/checksum 失配帧立即停止并丢弃末尾未提交帧；
   - WAL 回放完成后从**已提交的 Page 1**（`pageOverlay[1]` 优先于主库 Page 1）读取 100B DB 头与 `sqlite_schema` 根页（处理 `pageSize == 1 → 65536`、`U = pageSize - reserved >= 480`、`cellContentOffset == 0 → 65536`、1–9 字节大端 varint 与 `X/M/K` 全部 3 条本地载荷分支）。
3. **DDL 词法解析、Rowid 别名与缺失尾列默认值**：
   - 词法解析 `CREATE TABLE`（处理引号/反引号/方括号标识符、字符串字面量、嵌套括号、注释、换行与表级约束）；拒绝 `WITHOUT ROWID`、虚拟表、生成列与非常量表达式默认值；
   - 严格区分 SQLite rowid 别名规则：仅精确类型 `"INTEGER"`（非 `"INT"`）配合行内 `PRIMARY KEY`（无 `DESC`）或单列表级 `PRIMARY KEY(col [ASC|DESC])` 为 rowid 别名；
   - 记录尾列缺失时应用解析到的常量 `DEFAULT`（如 `DEFAULT 3`），无默认值时补 `NULL`；解析器通过流式回调直接输出强类型 `GenMetadataRow` / `StepRow`，全程遵守 `ctx` 取消、`200ms` 截止、累计 `128 MiB` 读字节、`32_768` 页、`100_000` 行、`16 MiB` 单 BLOB 与分配前长度校验上限。
4. **Protobuf 线格式精确规范（参考 `ifelseboyxx/agy-hud@399a32189b` `src/collectors/{proto-wire,proto,proto-steps}.ts`，覆盖 Agy `v1.5.15–v1.5.30+`）**：
   - 校验字段号 `1..(1<<29-1)`、varint `<= 10B`、fixed32/fixed64 边界、checked `uint64→int64`、`<= 32` 递归深度、拒绝 wire type `3/4` 或 `>5`；重复标量 last-wins、重复内嵌消息按字段合并；`Duration` 校验有符号 `seconds`/`nanos`（`|nanos| < 1e9` 且同号或零，单次耗时 `[0, 900s]`）。
   - 字段映射：`gen_metadata.data` 外层 `1` (`ChatModel`，跳过 `1.1/1.2/1.8/1.10/1.16`；`1.3=modelEnum`；`1.4` `Usage{2=in, 3=out, 4=cw, 5=cr, 9=think, 10=resp}`；`1.9.10` `CtxWindow{1=ctxUsed, 2=truncationReason, 3=TokenBreakdown, 4=ctxMax}`；`1.11=ttft Duration`；`1.12=stream Duration`；`1.14=retries`；`1.17` repeated `RetryInfo{2.3=out, 3=errorText}` 判 `nonZeroOutAttempts>=2 → quarantinedRate`；`1.19=responseModel`；`1.20` `KeyValue{last_step_index, model_enum}`；`1.21=displayName`)、外层 `2` (`step_indices` packed/repeated varint，非 `1.18`)、外层 `3` (`PlannerConfig{3.1=planModelEnum, 3.60.1=execModelEnum}` varint)、外层 `5` (`generationError` 判 `"cancel"`/`"abort"` → `canceled`)；`TokenBreakdown` (`1.9.10.3`) 10 类枚举 + `Tools(2)` 中 `mcp_` 子组拆入 `MCP(4)`；`steps.step_payload` (`step_type=23`) `30.5` + 全部 `30.30.1` + 全部 `30.31.1` UTF-8 字节数总和 → `max(1, floor((utf8Bytes+2)/3))`（均空回退 `payloadLen`）。
   - **尾行与跳过规则**：区分 `PhysicalRowCount`/`MaxSQLIdx` 与 `UsableGenCount`/`LatestUsableGenIdx`；若最大 SQL 索引行因超 `16 MiB` 或空 `ChatModel` 被跳过，向前取最近一条可用生成行作为尾行解码 `TokenBreakdown` 与 `PlannerConfig`。
   - **`CompactedActive` 精确判定**：仅认非取消/非失败的 `CHECKPOINT`（`step_type == 23 && status ∈ {0, 3}`）；取最大 `idx` 有效 checkpoint `ckpt`，`CompactedActive = (ckpt != nil) && !(lastUsableGen.stepIdx > ckpt.idx) && !hasCompletedPostPlanner(steps, ckpt.idx)`（后续完成 `PLANNER` 步 `step_type==15 && status==3` 或更高 `last_step_index` 的生成行均可独立清除压缩态）。
   - **Orchestrator 切出检测**：仅当当前活动模型仍为 Orchestrator（或与尾行 `planModelEnum`/`execModelEnum` 兼容且活动模型未切往非 Orchestrator 模型家族）时维持 Orchestrator 模式；从 Orchestrator 切往普通单模型时按模型切换降级为 `stdin_pct_only`。
   - **吞吐率与 TTFT 独立准入谓词**：`CurrentTokSec` 仅取最新 `!canceled && out > 0 && (ttft+stream) ∈ (0, 900s]` 行（`isBurst` / `isTailFlush` / `quarantinedRate` 改用 `ttft+stream` 分母，下限 `0.5s`）；`SessionAvgTokSec` 仅聚合 `!canceled && !quarantinedRate` 有效行且需 `>= 2` 行；`TTFTMs` 仅取最新 `!canceled && ttft ∈ (0, 900s]` 行（`"measured"`）；`CumulativeReasoning` 仅累加 `!canceled` 行的 `Usage.think`。
5. **可证明连续性增量缓存、锁控发布与双文件 SWR 穿透**：
   - `DBVersionIdentity` 绑定 `(dbDevIno, dbHeader100, journalAbsentOrEmpty, walDevIno, walSalt1, walSalt2, maxCommittedFrame, committedDBPages, lastCommitChecksumS0, lastCommitChecksumS1)`；
   - `agydbCacheState` 保存 `SchemaCookie`、`DBIdentity`、`MainDBSnap`（主库 dev/ino/size/mtime/header100）、`HistoricalPages`（缓存中 `idx < MaxSQLIdx` 历史行读取过的全部叶页与溢出页号集合）、`PhysicalRowCount`、`MinSQLIdx`、`MaxSQLIdx` 及有界数值行摘要映射 `RowsByIdx`（重读尾行直接替换旧项，汇总指标每次由 `RowsByIdx` 重算零漂移）；**仅当可证明历史行未被原位改写**——即 `MainDBSnap` 与 `SchemaCookie` 不变、当前 WAL `pageOverlay` 页号集合与 `HistoricalPages` 完全不相交、且 `liveCount >= cachedCount && liveMinIdx == cachedMinIdx && liveCount - cachedCount <= 64` 时——允许增量扫 `idx >= maxCachedIdx`（仍始终扫 `steps` 变更）；凡主库变动（如 checkpoint）、任一历史页被 WAL 覆写（如 row 1 原位更新）或行数/最小索引漂移，一律自动执行有界全扫，保证增量结果与全新全扫数学等价；
   - 经 `port.LockedCacheStore.WithEntryLock("agydb", key, ...)` 校验水位单调后原子写盘（防并发旧扫描覆写新扫描）；`FileCache.PruneOlderThan` 对 `"agydb"` 同步执行锁内复验；`SWRCoordinator` 仅发布与验证扫描绑定的 `ScanChangeSig`。

## ADDED Requirements

### Requirement: `context.budgetMode` 与 `behavior.agyLocalDb` 配置契约、AST 防空与全链路单调隐私门控

The configuration and policy system SHALL support `context.budgetMode` (`"autoCompact"` default or `"physical"`, overridable at global, workspace `.agent-hud.jsonc`, and `hostOverrides.<host>`, reflected in CLI `preview` and TUI Studio) and `behavior.agyLocalDb` (boolean, default `true`), reject JSONC `null`/empty/non-matching types in raw AST validation before decoding, enforce a single authoritative `config.ResolveEffectiveAgyLocalDb` policy independent of display flattening (denying whenever any of global root, global host, workspace root, workspace host is `false`, or `loadErr != nil`, or IPC untrusted `ConfigPath`, or mid-render config reload revokes/fails), record `config.SecurityWarning` on blocked workspace relaxation, and expose defaults in `ConfigService.Get`, `config get/set/unset`, `config apply --patch-json/--patch-stdin`, and both profile levels of `schemas/config.schema.json`.

#### Scenario: 配置读写、JSONC `null` 拒绝、工作区根禁读压制全局 host、IPC 与中途撤权 Fail-Closed

- **GIVEN** (a) 全局设 `behavior.agyLocalDb = false`；(b) 全局 `hostOverrides.agy.behavior.agyLocalDb = true` 而工作区根设 `behavior.agyLocalDb = false`；(c) 配置文件含 `{"behavior":{"agyLocalDb":null}}` 或 `{"context":{"budgetMode":null}}`；(d) Daemon IPC 传入不含 `agyLocalDb` 的非默认 `ConfigPath`；(e) 渲染采集后通过 `SetTestAfterCollectHook` 将磁盘配置改为 `behavior.agyLocalDb = false` 或损坏 JSONC
- **WHEN** 分别执行配置加载、合并、CLI `config get/set/unset/apply`、Daemon 渲染与中途重载渲染
- **THEN** (a) `config get` 默认返回 `"autoCompact"` / `"true"`，工作区试图放宽 `false → true` 被忽略并记 `config.SecurityWarning`；(b) 权威裁决返回 `false`（不被全局 host `true` 覆盖）；(c) AST 校验直接报错并 fail-closed 关闭 DB 采集；(d) IPC 强制 `agyLocalDbAllowed = false`；(e) 重载后立即丢弃已采 `state.AgyDB` 且不发布延迟 SWR/缓存

### Requirement: 零依赖纯 Go 身份钉住 Zero-Mutation 只读 SQLite3 B-tree 与 WAL 流式解析

When reading Agy `<agyCLIDir>/conversations/<convId>.db`, the pure-Go read-only SQLite reader SHALL open `.db`, `-wal`, and `-journal` exclusively through a single containment-preserving opener backed by `paths.OpenPinnedRoot` (verifying non-symlink directory ancestry, validated single-segment leaf name, and post-open `os.SameFile` handle identity on POSIX and Windows), fail closed on any non-empty `-journal` (including blocking cache reuse), apply committed WAL frames validated by `0x377f0682`/`0x377f0683` endianness-aware checksum and salt (evicting overlay pages above committed `dbSize` on shrink and re-parsing Page 1 from the committed view), lexically parse `sqlite_schema` DDL with exact SQLite `INTEGER PRIMARY KEY` alias rules and literal `DEFAULT` values for missing trailing columns, stream rows under shared `context.Context` / `200ms` / `128 MiB` / page / allocation bounds, verify pre/post logical WAL commit identity (retrying up to 4 times), and NEVER create or modify `-shm`, `-wal`, `-journal`, or `/tmp` copies.

#### Scenario: 真实 `sqlite3` WAL 叠加、缩容防复活、复写旧帧、列默认值与多主键形式差分一致

- **GIVEN** 保持受控活跃 `sqlite3` 连接（`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0`）创建包含 `gen_metadata` 与 `steps` 的真实数据库，分别覆盖：(a) 多级 B-tree、Page 1 100B 偏移、reserved 字节、9 字节 varint、3 条本地/overflow 分支与 `> 64 KiB` 多页 BLOB；(b) 分别验证有效未提交尾帧（`dbSize==0`）、旧 salt 残留尾帧、校验和损坏帧、以及保持物理大小与物理尾部不变的 WAL 内部页复写（recycled WAL）；(c) 事务缩容后再增长（验证已删页不复活）及仅在 WAL 中建表初始化 Page 1；(d) `ALTER TABLE steps ADD COLUMN status INTEGER DEFAULT 3` 缺失尾列；(e) `INTEGER PRIMARY KEY`、`INT PRIMARY KEY`、`INTEGER PRIMARY KEY DESC` 与 `INTEGER, PRIMARY KEY(idx DESC)` 四种主键定义与重排列顺序
- **WHEN** 在不关闭活跃连接的情况下执行纯 Go 只读流式扫描并与真实 `sqlite3` 查询结果逐行比对，同时检测扫描前后目录文件列表与 mtime/inode
- **THEN** 全部场景结果与真实 `sqlite3` 逐字节一致（recycled WAL 准确识别最新逻辑提交水位、`status` 补默认 `3`、四种主键行号精确匹配），宿主目录零新增/修改 `-shm`/`-wal`/`-journal`，`/tmp` 零副本

#### Scenario: 祖先/叶符号链接逃逸、非空 `-journal`、冷门格式、并发撕裂与上下文取消 Fail-Closed

- **GIVEN** 分别构造：(a) 指向外部的叶符号链接 `.db`/`-wal`、祖先目录符号链接重定向与目录替换；(b) `WITHOUT ROWID` 表、生成列与非常量默认值；(c) 非空 `-journal`（含首次扫描与缓存命中前新出现 `-journal`）；(d) 扫描期间 4 次并发修改撕裂与已取消 `context.Context`
- **WHEN** 执行 `agydb` 扫描与 `RenderService`
- **THEN** 全部 fail-closed 返回受控降级，绝不越界读取、不复用被 `-journal` 污染的旧缓存、不在 `ctx` 取消后继续分配或扫描，`RenderService` 静默降级至现有 `stdin + transcript.jsonl` 并返回退出码 `0`

### Requirement: Agy Protobuf 对话指标、Orchestrator 双角色、压缩估算、10 类 Breakdown、原生 TTFT/吞吐与锁控连续缓存

When `agydb` decodes `gen_metadata.data` and `steps.step_payload` using the zero-dependency Protobuf wire decoder (implementing `port.Collector`, `port.StatusCollector`, `port.CacheScopedCollector`, and `port.ChangeSignatureCollector`), it SHALL enforce full wire/merging/signed-Duration validation, fall back to the latest usable generation row if `MaxSQLIdx` is skipped, independently clear `CompactedActive` on either a subsequent completed `PLANNER` step (`step_type==15 && status==3`) or an advanced generation `stepIdx`, detect Orchestrator-to-ordinary switches, exclude canceled rows from `CurrentTokSec`/`SessionAvgTokSec`/`TTFTMs`/`CumulativeReasoning`, isolate `RetryInfo` (`nonZeroOutAttempts >= 2`) only from throughput, persist only bounded numeric/sanitized summaries via `LockedCacheStore.WithEntryLock("agydb", ...)` with provable continuity and reread replacement (falling back to bounded full rescan on unchanged-count rewrites or schema changes, and locked pruning in `FileCache`), isolate SWR by canonical `(convRoot, convId)` with validated-scan `ScanChangeSig` publication, and fall back to Hook step-range speed whenever DB is disabled or yields no eligible speed sample.

#### Scenario: 独立二进制夹具验证 Agy 正常/Orchestrator/10 类 MCP 拆分/取消隔离/跳过尾行与锁控增量等价

- **GIVEN** 预置独立构造并脱敏的 Agy 二进制 Protobuf 测试夹具（参考 `agy-hud@399a32189b`）：涵盖 `planner(1667, 512k)` + `executor(1669, 480k)`、`Tools=30k` 含 `mcp_github=12k`、`isBurst`/`isTailFlush`、`RetryInfo` 双非零重试、`canceled` 尾行、以及超限被跳过的最大 `idx` 尾行
- **WHEN** 通过 `agydb.Collector` 采集、执行不变行数原位改写/尾行更新/删除重建，并与全新全量扫描结果及 Hook 步匹配回退比对
- **THEN** 产出精确 `Limit=480_000`、`Used=225_000`、`Tools=18_000`/`MCP=12_000`、`TTFTMs=800 ("measured")`、`CurrentTokSec=300`；`canceled` 行不覆盖 Hook 回退；`RetryInfo` 仅隔离吞吐并保留上下文/TTFT；跳过损坏尾行时正确回退最近可用行；增量与全扫结果逐字段等价；`agydb` 缓存无摘要/错误明文且锁内防并发旧写覆盖

#### Scenario: Agy `CHECKPOINT` 独立清除、总字节求和公式与同 CWD 多会话 SWR 隔离

- **GIVEN** DB 含有效 `CHECKPOINT`（`step_type=23, status=3`，`30.5`=6,000B、`30.30.1`=2,000B、`30.31.1`=1,000B，总计 9,000B），前序 9 项固定分项 45,000；同 CWD 下并发运行 `conv-A` 与 `conv-B`（各自仅追加 `-wal`）
- **WHEN** 依次执行：(a) 压缩后首次渲染；(b) 仅在 `steps` 追加已完成 `PLANNER` 步（不新增 `gen_metadata` 行）后二次渲染；(c) 同 CWD 下交替渲染 `conv-A` 与 `conv-B` 并验证 WAL 追加即时穿透
- **THEN** (a) `CompactedActive == true`、`Used == 48_000`（`45_000 + floor((9000+2)/3)`）标 `~`；(b) 仅 `steps` 新增完成 `PLANNER` 步即清除 `CompactedActive == false`；(c) `conv-A` 与 `conv-B` 互不串用 SWR 缓存且 WAL 追加立即生效

### Requirement: `AGY_CLI_AUTO_COMPACT_OVERRIDE` 精确大整数解析与统一上下文预算对账

When reconciling Agy context budget in `autoCompact` mode, the domain reconciler SHALL parse `AGY_CLI_AUTO_COMPACT_OVERRIDE` via exact `math/big.Int` decimal floor arithmetic (rejecting control characters, lengths `> 32`, and out-of-range values without clamping), execute the unified precedence table (including `pricing.overrides.<m>.contextWindow` when no DB/env override exists, `behavior.agyLocalDb = false` -> `stdin_pct_only` pure `%` without post-reconciliation fallback restoring `1M`, cold start, Orchestrator-to-ordinary & ordinary-to-ordinary model switches, `ctxMax > nominalWindow`, `/resume` override adoption and override-lift mismatch), and NEVER substitute `nominalWindow` as `EffectiveLimit` or fabricate `used = pct * limit`.

#### Scenario: `AGY_CLI_AUTO_COMPACT_OVERRIDE` 精确取整、无 DB 降级不被后置兜底破坏、切出 Orchestrator 与显式模型覆写

- **GIVEN** 名义物理窗口 `nominal = 1_048_576`
- **WHEN** 分别测试：(a) `"75.5%"`、`"0.5m"`、`" 800K "` 与非法 `"105%"`/`"2000000"`/`"0%"`/`"80%\n"`；(b) `behavior.agyLocalDb = false` 无 override，stdin 含 `current_usage=289_400, context_window_size=1_048_576, used_percentage=61`；(c) 同 (b) 但设置 `pricing.overrides.*.contextWindow = 256_000`（`cost.enabled = false`）；(d) 从 Orchestrator 切往普通模型 `claude-opus` 且 stdin 给 `used_percentage = 22`
- **THEN** (a) 分别解析为 `791_674`/`500_000`/`800_000` 与全部拒绝；(b) 完整端到端渲染后最终状态栏严格输出纯 `61%`（不被后置兜底还原 `/1M`，`ObservedUsed == 289_400` 与 `PhysicalLimit == 1_048_576` 保留于诊断）；(c) 显式模型覆写生效使用 `256_000`；(d) 识别切出 Orchestrator 降级为纯 `22%`

### Requirement: 四端统一 `agent-hud -p` 上下文诊断、双向无损重投影、非放宽隐私门控与 `--plain` 完整对齐

When `agent-hud -p` / `inspect` renders a session in TUI, `--plain`, or `--json` mode, `InspectService` SHALL resolve configuration and enforce the non-relaxing `SessionSnapshot` privacy latches (`AgyLocalDbDenied`, `ExplicitConfigUsed`, verified-CWD `WorkspaceConfigMayApply`) BEFORE running read-only `supplementState` or any `ChangeSignature` probe, preserve and reproject `ContextDiagnostics` cleanly in both `autoCompact ↔ physical` directions from sanitized `ContextSourceEvidence` without requiring original host env vars, allow newer real rollout observations to replace stale non-zero Codex estimates during live inspect, and display without any disk writes: (1) context budget reconciliation summary (incl. optional `CompactTriggerTokens`); (2) coherent Layer 1 API token breakdown across all 4 hosts (`total`, `uncachedInput`, `cacheRead`, `cacheWrite`, `output`, `reasoning` subset, cache hit rate); (3) Layer 2 Agy DB 10-category `TokenBreakdown`; and (4) `Tokens` and `MCP` in `--plain` parity with TUI, with all strings redacted via `RedactExternalDTO` and all new UI labels synchronized across all 5 locale catalogs (`en`, `zh-CN`, `zh-TW`, `ja`, `ko`).

#### Scenario: `agent-hud -p` 非放宽隐私门控、无 env 双向模式重投影、Codex 估算被新实测替换与 5 语对齐

- **GIVEN** (a) 使用 `--config`（含 `agyLocalDb=false`）生成的快照，以及 CWD 脱敏且 HMAC 验签失败的工作区禁读快照；(b) 含完整 `ContextSourceEvidence`（Agy 10 类 `TokenBreakdown` + Orchestrator + 含敏感样式 `OverrideRaw`）的快照与 Pi `reserveTokens` 快照；(c) 记录了 Codex `Estimated=true, Used=42_000` 的快照，随后 rollout 追加了真实 `input_tokens=55_000` 轮次（中间无新渲染）
- **WHEN** 在无原宿主环境变量的独立终端下分别运行 `agent-hud -p --plain`、`--json` 与 TUI `InspectModel`（含切换 `context.budgetMode` `autoCompact ↔ physical`），并校验 5 语词典键
- **THEN** 全程零写盘；(a) 两种受限快照均零调用 `agydb` 采集与签名探测；(b) 无 env 环境下两个方向重投影均准确恢复有效/物理分母，且 `OverrideRaw` 经 `RedactExternalDTO` 全量脱敏；(c) 实时 Inspect 用真实 `55_000`（`Estimated=false`）替换旧估算 `42_000`；`--plain` 与 TUI 均完整展示对账、Layer 1/2 Token 与 `MCP`；5 语词典键一致

## MODIFIED Requirements

### Requirement: 四宿主上下文窗口归一化、自动压缩对齐、Layer 1 相干核算与模型切换清理（取代 `2026-12-25-02` Agy 仅物理窗口约定并修复四端错位）

Across all four hosts (`agy`, `claude`, `pi`, `codex`), `RenderFallback`, and `PreviewService`, the context normalization and reconciliation pipeline SHALL compute `PhysicalLimit` decoupled from `cost.enabled` via shared pure `ResolvePhysicalContextWindow`, preserve raw `HostUsedPct`, NEVER fabricate `Context.Used` via `used_percentage × limit`, invalidate stale context evidence on model switches, maintain coherent Layer 1 `TokenStats` accounting (never double-counting Pi `cacheWrite1h` or Codex hybrid reasoning, preserving write-only cache activity), and reconcile `Context` per the unified precedence table:
- **Claude Code**：独立于 stdin effort 读取 `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json`（`NormalizeDiskless` 跳过）；解析 `DISABLE_AUTO_COMPACT`/`DISABLE_COMPACT`、`CLAUDE_CODE_AUTO_COMPACT_WINDOW`（正值 `<100k` 钳至 `100k`，上限封顶 `PhysicalLimit`）与 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`（`1..100`）；区分 `EffectiveLimit` 分母与 `CompactTriggerTokens` 诊断阈值；将全 0 `current_usage` 对象视同 `null`；仅在显式宿主 `0%` 或 `compact_boundary` 之后阻断旧 transcript 回填（保留正常无边界 transcript 回填）。
- **Pi**：两端白名单（`adapters/pi/client.ts` 与 `daemon/server.go`）同步放行 `PI_CODING_AGENT_DIR`；按精确 `provider/id` 键与非负安全整数读取受信任全局（及仅获宿主显式信任的项目）`compaction` 设置；切模型后 `getContextUsage()` 返回 `undefined`/异常时清空旧上下文；修复 `cacheWrite1h` 重复计入 `cacheWrite5m` 与缺 `totalTokens` 漏计缓存，透传 `entry.message.usage.reasoning` 至 IPC `usage.reasoning_tokens` → `TokenStats.Reasoning`。
- **Codex CLI**：读取 `${CODEX_HOME:-~/.codex}/config.toml` 顶层及活动 `[profiles.<profile>]`；区分已验证原始物理窗口与宿主已缩减 `usable_context_window`（不对已缩减窗口二次乘以 90%）；`codex_speed.go` 使用独立 `AppliedReasoning`/`AuthoritativeReasoning` 水位对混合 rollout 去重、`turn_context` 切模型清除旧上下文、识别压缩后 `last_token_usage.total_tokens` 标 `Estimated=true` 并支持覆盖 stdin `0` 且在下一轮真实输入时清除；旧 v3 游标经 `TelemetryFieldsVersion` 原位补齐新遥测而不推进 `SourceGen`。
- **Antigravity CLI**：共享 `paths.AgyCLIConfigDir(env)` 与 `WorkspaceInfo.ConversationID`；按上述统一优先级与 Agy DB 契约执行对账与 `physical` 模式渲染（保留 512k `provisional` 防误缩）。

#### Scenario: Claude Code 1M 窗口与触发阈值分离、全 0 对象、stdin effort 并发读 settings 与正常/压缩回填区分

- **GIVEN** Claude Code stdin 上报 `model.id = "claude-sonnet-5"`, `context_window_size = 1_000_000`, `current_usage = 320_000`, `used_percentage = 80`
- **WHEN** 分别测试：(a) 默认 `autoCompact` 无覆写；(b) `context.budgetMode = "physical"`；(c) `autoCompact` 下 `used_percentage = 53`（未知 `--autocompact 600K`）；(d) `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE="50"` + `used_percentage = 32`；(e) stdin 已含 `effort="high"` 同时 `settings.json` 配 `autoCompactWindow=600000`；(f) 压缩后 `current_usage = {0,0,0,0}, used_percentage = null`（有 `compact_boundary`）vs 非压缩无 `current_usage`/`used_percentage` 但 transcript 含 80k 有效轮次；(g) 压缩后 `current_usage = null, used_percentage = 0` 且旧 transcript 含 150k；(h) `pricing.overrides.*.contextWindow = 1_000_000`（`cost.enabled = false`）
- **THEN** (a) 显示 `80% 320k/400k`；(b) 显示 `32% 320k/1M`；(c) 失配降级纯 `53%`；(d) 1M 基准对齐 `32% 320k/1M` 且诊断 `CompactTriggerTokens == 500_000`；(e) 仍读取 `settings.json` 得到 `600_000`；(f) 压缩态全 0 对象展示 `?`（不伪造 `0% 0/400k`），非压缩无边界态仍回填 `40% 80k/200k`；(g) 渲染纯 `0%` 且阻止 150k 泄露；(h) 显示 `10% 100k/1M`

#### Scenario: Pi 精确 `provider/id`、信任边界、`cacheWrite1h` 去双算、切模型清空与 Daemon 6 键白名单

- **GIVEN** Pi 会话 `anthropic/claude-sonnet-4-5`（`contextWindow = 200_000`），某轮 `usage = {input: 1000, output: 500, reasoning: 200, cacheRead: 400, cacheWrite: 1000, cacheWrite1h: 600}`（无 `cacheWrite5m` 与 `totalTokens`）
- **WHEN** 分别测试：(a) `settings.json` 含裸键 `"claude-sonnet-4-5"` vs 精确键 `"anthropic/claude-sonnet-4-5"` 与未信任项目 `<cwd>/.pi/settings.json`；(b) 显式 `reserveTokens = 0` 与 `compaction.enabled = false`；(c) 经 Daemon IPC 传 `PI_CODING_AGENT_DIR`；(d) 切换至 `getContextUsage()` 返回 `undefined` 的模型；(e) 校验 Layer 1 `CacheWrite`、`Total`、`Reasoning` 与 `model_usage` 5m/1h 分桶
- **THEN** (a) 仅精确 `"anthropic/claude-sonnet-4-5"` 生效，未信任项目配置被忽略；(b) 分别输出 `200_000`（`pi_settings`/`disabled`）；(c) Daemon 透传 `PI_CODING_AGENT_DIR` 且拒收 API Key；(d) 清除旧上下文不残留前模型用量；(e) `cacheWrite5m == 400`、`cacheWrite1h == 600`、`CacheWrite == 1000`、`Total == 2900`、`Reasoning == 200`（无双算）

#### Scenario: Codex 已缩减可用窗口不双扣 90%、混合 rollout 推理去重、v3 游标保 `SourceGen` 与切模型清理

- **GIVEN** (a) Codex rollout 报 `model_context_window = 258_400`（已缩减可用窗，无 `config.toml` 原始窗口）；(b) `config.toml` `[profiles.work]` 配 `model_context_window = 400_000` 与 `model_auto_compact_token_limit = 380_000`/`250_000`，压缩时 MCP stdin 报 `used_tokens = 0`、rollout 报 `last_token_usage.total_tokens = 42_000`，下轮报真实 `input=55_000, cached=10_000, output=800, reasoning=300` 及 `total_token_usage`；(c) 既有混合夹具 `codex_rollout_hybrid.jsonl` 与既有 v3 游标（`cost.enabled = true/false`）；(d) `turn_context` 切换模型
- **WHEN** 执行默认 `autoCompact` 渲染与增量/全量/逆序解析
- **THEN** (a) 不对 `258_400` 再乘 90%，保留 `25% 64.6k/258.4k`；(b) `380_000` 钳至 `360_000`、`250_000` 保持，压缩态覆盖 stdin `0` 渲染 `~42k/360k`，下轮清 `Estimated=false` 得 `Used=55_000, UncachedInput=45_000, Reasoning=300`；(c) 混合夹具推理 Token 精确等于 `200` 且 v3 游标升级不推进 `SourceGen`；(d) 切模型后清除旧上下文观测

#### Scenario: Claude `minimal` 既有零 Transcript 门控、`PreviewService` 双模式与 Agy 并行顺序无关

- **GIVEN** (a) Claude `minimal` 窄屏（80 列）与含 stdin `effort` 宽屏（120 列）；(b) Agy 并行执行 `agydb` 与 `transcript`；(c) CLI `preview` 与 Studio 分别配置 `context.budgetMode = "autoCompact"` 与 `"physical"`
- **WHEN** 执行渲染与预览
- **THEN** (a) `transcript.Collector` 调用次数严格为 `0`、`agydb` 零读盘（保留宽屏缺 stdin effort 时的既有回填）；(b) Agy 两种完成顺序输出逐字节一致；(c) `preview` 清晰反映两种 `budgetMode` 差异且零写盘

### Requirement: 二进制容量友好格式化与压缩估算 `~` 渲染（保留 `#1` 窄屏有空留分数、仅 L4/极窄剥离）

When formatting token capacities and `MetricRatio` in the layout engine, `FormatCompactCount` SHALL format exact binary-power capacities `1_048_576` (`1 MiB`) as `"1M"` and `2_097_152` (`2 MiB`) as `"2M"` while preserving existing decimal `B`/`M`/`k` formatting for all other values; AND `formatMetricEx` SHALL prefix `"~"` to the percentage and used-token numerator whenever `MetricRatio.Estimated == true` and `!unknownState`, preserving `#1 final-hud-v8` narrow-viewport behavior (retaining the fraction in ordinary 76–109-column narrow layouts when space permits, stripping to `~12%` under L4 `stripDetails` or `<76`-column `tiny`) across both ANSI and Codex `UiTree` emitters with strict zero-overflow single-line degradation.

#### Scenario: `1_048_576` / `2_097_152` 格式化与 `~` 估算在宽/窄/L4/极窄双发射器零超宽

- **GIVEN** 容量 `1_048_576`、`2_097_152`、`2_100_000`、`512_000`，以及 `Estimated: true, Used: 61_400, Limit: 512_000, UsedPct: 12.0` 的 `Context`
- **WHEN** 经 `Builder.Build` 与 ANSI / Codex `UiTree` 双发射器在 120 列宽屏、80 列普通窄屏、触发 L4 `stripDetails` 的紧凑行与 64 列极窄屏渲染 4 套内置预设
- **THEN** `FormatCompactCount` 分别输出 `"1M"`、`"2M"`、`"2.1M"`、`"512k"`；120 列与空间充裕的 80 列输出 `~12% ~61.4k/512k`，L4 `stripDetails` 与 64 列极窄屏输出 `~12%`；双发射器所有视口均 0 超宽、0 折行、0 尾随空格且阈值色准确
