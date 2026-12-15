# quota-speed-and-pricing-intelligence 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：交付 `agent-hud v2` 路线图子项目 `#2 quota-speed-and-pricing-intelligence`，为 Claude Code、Agy CLI、Pi 与 Codex CLI 交付版本隔离无损集合并跨窗口配额仲裁与同缓存域内核锁单飞 Agy 同步（`#4`）、四端高实时性统一速度遥测与共享只读评估（`#8`）、四级实时定价/独立上下文窗口覆写/定界扫描 `SourceGen` 与定点整数 `int64` nanoUSD 可逆账本 v2（`#10`），并补齐 MCP `PrepareRender` 零磁盘副作用与零盘 `RenderFallback` 缺口。

**Spec**：`.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/spec/quota-speed-and-pricing-intelligence-design.md`（归属路线图 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md` 子项目 `#2`；配套 [ADR-0010](../../adr/0010-async-background-sync-tiered-pricing-and-reversible-ledger.md)）

**非目标与全局约束**：
- **非目标**：不做视觉间距重排、6 套内置主题、4 级路径智能压缩与 `final-hud-v2-r5` 排版改造（`#3`）；不做 Agent 内置 `/agent-hud <init|config|doctor|uninstall|sync>` 交互引导与 TUI Studio 新配置表单（`#4`，仅保既有 TUI 保存无关字段时不丢失新增配置与注释）；严禁读取任何宿主未公开私有 SQLite/Protobuf 数据库或窃取 OAuth/Cookie 凭证；严禁将自定义 HTTP URL 暴露到工作区 `.agent-hud.jsonc` 或允许工作区（根层或 `hostOverrides`）放宽全局离线/关闭刷新开关；完全忽略仓库历史分支 `feature/hud-consistency`。
- **硬约束**：`CGO_ENABLED=0` 6 平台（`darwin/linux/windows` × `arm64/amd64`）纯静态单二进制；严守 `internal/arch_test.go`（零业务 `func init()`，`internal/domain` 零 IO/网络/`net`/`net/url`/`io/fs`/`os`/`os/exec`/`syscall`，`internal/app` 禁引 `adapter`/`paths`/`charm.land`）；`render` 与 `hook` 恒退出码 `0`；渲染热路径零同步 HTTP/零同步等待 `agy`；MCP 响应硬截止 `<= 250ms`（内部竞争 `220ms`，有界池 `<= 2`，`PrepareRender` 零磁盘写/零 `.last-prune`/零未缓存 custom shell，`RenderFallback` 零磁盘读），统一 EOF 退场 `<= 500ms`（关闭协调 `450ms`：SWR `<= 50ms` → 异步队列 `<= 150ms` → 预留 `>= 150ms` 账本无锁刷盘）；配额每桶 5m 内 `<= 64` 条去重原始新鲜观测零剪枝（聚类容差长窗 `120s` / Pi 短窗 `5s`，`ExpiredPassiveHashes` 上限 16/30m）；Agy 同步总预算 `45s`（`agy login --status` 前后检各 `5s`），冷却 `[60, 120]`s 默认 `90s`，失败退避 `60s→120s→300s→600s`，stdout `256 KiB` / stderr `16 KiB` 零回显；价格目录解压后 `16 MiB + 1` 超限校验、白名单 HTTPS 重定向 `<= 3` 跳、`>= 10` 模型门禁、`refreshHours [1, 168]` 默认 `24`；速度有效分母下限 `500ms`、单响应上限 `15m`、在途推算 `300s`；账本 v2 全内部定点整数 `int64` nanoUSD（`1 USD = 1_000_000_000 nanoUSD`），活跃 `8192` / 归档 `16384`，游标与 `cost-state` 保留 `14` 天（`cost-state` 上限 `256` 且保护非空 Outbox）；零破坏既有 `port` 接口签名；对外输出/JSON/日志/子进程 argv 零明文邮箱、凭据、原始 stderr、完整哈希或未脱敏 `agy-<12hex>`（子进程 argv 仅允许不可逆截断令牌 `agy-<12hex>`）；五语词典键 100% 对齐。

**架构与关键取舍**：
遵循六边形单向依赖与 [ADR-0010](../../adr/0010-async-background-sync-tiered-pricing-and-reversible-ledger.md)：先在 `T01` 冻结纯领域值对象/算法（配额无损集合并投影、速度数学模型、四级纯定价域、`agy-<12hex>` 脱敏）与非破坏扩展端口；随后并行推进配置安全管道（`T02`）、内核单飞锁 `*.flock`/暂存与只读缓存（`T03`）、版本隔离配额存储 v2 与四宿主 Normalizer（`T04`）以及定点整数可逆账本 v2 + 因果 Outbox `CostStateStore`（`T05`）；接着构建外部目录/Agy 同步器与 `agent-hud sync` CLI（`T06`）和定界扫描 Transcript Cursor v3（`T07`）→ Agy Hook 步区间匹配与 Pi TS/IPC/Normalizer 对齐（`T08`）；再汇聚至 `CostResolver`/共享只读评估/排版（`T09`）→ `RenderService`/`SWRCoordinator` 全集成（`T10`）→ MCP 原子获胜门/统一 450ms 关闭/真只读脱敏 `InspectService`/CLI 总装（`T11`）→ 五语词典与 README 同步、8 处既有回归测试迁移与全量门禁（`T12`）。

**界面定稿**：无（视觉定稿 `final-hud-v2-r5` 归属路线图子项目 `#3`；本期仅更新激活状态下 `speed` 单段内容、`cost` 估算 `~` 前缀与 `inspect` 详情文本）

**测试命令**：
- 单个测试：`go test -race -count=1 ./<pkg> -run <TestName>`（TS：`node --test --test-name-pattern "<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./...`
- 受影响范围：本计划新增或修改的 Go/TS 测试文件 + 直接引用被改源文件的包测试 + `go test -race -count=1 ./internal -run TestASTArchitectureBoundaries`
- 全量：`go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 领域契约、四级纯定价域、隐私脱敏扩展与非破坏端口 | — | — | `hud.{SpeedInfo,TokenPricingVector,ModelTokenUsage,QuotaObservation,ProjectQuotaBucket,BoundQuotaObservations,QuotaBucketOrder,ComputeSpeedSummary}`, `pricing.{Catalog,LookupPrice,ResolveContextWindow,BuiltinCatalog}`, `layout.RedactSensitive`（含 `agy-<12hex>`）, `port.{ErrWorkspaceConfigInvalid,PricingCatalogStore,CostStateStore,PricingPolicyVerifier,SyncStateStore,QuotaUsageFetcher,BackgroundSyncTrigger,AsyncCommitQueue,SyncUseCase,StagingCacheStore,ReadOnlyCacheStore,ArbitratedQuotaSnapshotStore,VersionedLedgerStore,InvocationMatchHookStore}` |
| T02 完整配置安全管道、Fail-Closed 生效网络策略与 `jsonc.Store` | T01 | `port.ErrWorkspaceConfigInvalid` | `config.{EffectiveNetworkPolicy,ResolveEffectiveNetworkPolicy,ParseConfigPath,ApplyGlobalProfile,MergeWorkspaceOverlay,PricingSpec,PricingOverrideSpec,QuotaSpec,BehaviorSpec.Offline,CostSpec.Source}`, `jsonc.Store.LoadEffective`（解耦工作区损坏+同秒防穿透+显式缺失 Fail-Closed）, `app.ConfigService.Get`（精确整数+双语法路径） |
| T03 跨平台内核单飞锁 `*.flock`、清扫器隔离、暂存/只读缓存与 14d 游标保留 | T01 | `port.{CacheStore,StagingCacheStore,ReadOnlyCacheStore}` | `paths.TryAcquireFileLock`, `paths.SweepOrphans`（管辖 `sync-state/`/`cost-state/`/`.stub-*`，永久排除 `*.flock`）, `cache.{NewStagingCacheStore,NewReadOnlyCacheStore}`, `cache.FileCache`（`buckets/transcript/` 14d 保留） |
| T04 版本隔离无损集合并配额存储 v2 与四宿主 Normalizer 补全 | T01 | `hud.{QuotaObservation,ProjectQuotaBucket,BoundQuotaObservations,QuotaBucketOrder}`, `port.ArbitratedQuotaSnapshotStore` | `cache.QuotaSnapshotStore`（`quota-snapshot-v2-<scope>.json`, `SaveArbitrated`, `LoadArbitratedState`, v1 `legacy_v1` 迁移）, `{codex,claude,agy,pi}.Normalizer`（`ResetAtUnix`/`ResetSource`/`GatewayHost`/`LimitSource`/`PctSource`） |
| T05 定点整数 `int64` nanoUSD 可逆账本 v2 与因果 Outbox `CostStateStore` | T01 | `hud.ModelTokenUsage`, `port.{CostStateStore,VersionedLedgerStore,PricingPolicyVerifier,Flusher}` | `cache.CostStateStore`（10 维双桶 + `SourceGen` + `PrevCommitID` Outbox + 保护非空 Outbox 裁剪）, `cache.CostLedger`（`daily-cost-v2.json`, `int64` nanoUSD, 纯磁盘 `NextConfigSeq`, `ApplyOutboxBatch`, `ArchivedSessionWatermarks` 稀疏抵扣, `memVersion`/`flushedVersion` 无锁刷盘, `PreviewSessionCost`）；同步迁移 `cache/{ledger_concurrency,review_fixes}_test.go` |
| T06 公开价格目录拉取、Agy 内核锁单飞同步器、`SyncService` 与 `agent-hud sync` CLI | T01, T02, T03, T04 | `pricing.Catalog`, `config.ResolveEffectiveNetworkPolicy`, `paths.TryAcquireFileLock`, `port.{ArbitratedQuotaSnapshotStore,SyncStateStore,PricingCatalogStore,QuotaUsageFetcher,BackgroundSyncTrigger,SyncUseCase}` | `adapter/outbound/pricing.{CatalogStore,Fetcher}`, `adapter/outbound/sync.{StateStore,AgyQuotaFetcher,BackgroundTrigger}`, `app.SyncService`, CLI `agent-hud sync`（双入口 `cli.Run` + `Runner.Run`） |
| T07 Transcript Cursor v3（定界扫描/五重锚点/`SourceGen`、四端 10 维与 Claude/Codex/Agy 速度） | T01, T03 | `hud.{ModelTokenUsage,SpeedInfo,ComputeSpeedSummary}`, `cache.FileCache`（14d 保留） | `transcript.CursorState`（`SchemaVersion=3`, 头尾锚点, `scanEnd`/`scanEndTailAnchor`, `Kind`, `SourceGen`, 10 维双桶, Claude/Codex 速度, Agy `step_index`/BYOM 全完整行 `TranscriptComplete`）+ 5 宿主脱敏 Fixture；同步迁移 `transcript/v2_transcript_test.go` |
| T08 Agy 官方 Hook 步区间匹配与 Pi TS/IPC/Normalizer 全面对齐 | T01, T07 | `port.InvocationMatchHookStore`, `hud.{ModelTokenUsage,SpeedInfo}`, `transcript.CursorState`（Agy `step_index`） | `app.HookService`（`invocationNum`/`initialNumSteps`）, `cache.HookEventStore.CommitMatchedInvocations`（初值 `-1`、先按序核销再封缺口）, `adapters/pi/{extension,state,client}.ts`, `daemon/protocol.go`, `daemon/server.go`, `host/pi.Normalizer` |
| T09 `CostResolver`、共享只读遥测评估 `EvaluateTelemetryReadOnly` 与 `speed`/`cost` 排版 | T01, T02, T04, T05, T07, T08 | `pricing.{LookupPrice,ResolveContextWindow}`, `config.{PricingSpec,CostSpec}`, `port.{ArbitratedQuotaSnapshotStore,CostStateStore,VersionedLedgerStore,InvocationMatchHookStore}`, `transcript` & `pi` 元数据 | `app.CostResolver`, `app.EvaluateTelemetryReadOnly`, `layout.{renderSpeed,renderCost}`, `app.PreviewService`（更新 `sampleState`） |
| T10 `RenderService` 与 `SWRCoordinator` 全集成（暂存隔离、零盘降级、BYOM 全行门禁与单飞穿透） | T02, T03, T04, T06, T07, T09 | `config.ResolveEffectiveNetworkPolicy`, `cache.StagingCacheStore`, `port.{ArbitratedQuotaSnapshotStore,BackgroundSyncTrigger}`, `transcript.TranscriptComplete`, `app.{CostResolver,EvaluateTelemetryReadOnly}` | `app.AsyncCommitQueue`, `app.SWRCoordinator`（`activeProbe` 持至退出+前台单飞穿透+延迟 Stale 刷新）, `custom.Runner`（暂存只读命中）, `app.RenderService`（全暂存 `PrepareRender` + 零盘 `RenderFallback` + 布局无关 BYOM 门禁 + `InFlight` 300s 过期）；同步迁移 `app/{v2_review_concurrency,codex_quota_and_ledger,v2_render_activity_quota}_test.go` |
| T11 MCP 严格分线程原子获胜门、统一 450ms 关闭协调、真只读脱敏 `InspectService` 与 CLI 总装 | T03, T05, T06, T09, T10 | `cache.ReadOnlyCacheStore`, `cache.CostLedger.FlushWithContext`, `app.{SyncService,CostResolver,EvaluateTelemetryReadOnly,RenderService,SWRCoordinator,AsyncCommitQueue}` | `mcp.Server`（`Before(absDeadline)` 获胜门 + 450ms 协调关闭）, `daemon.Server`（共用 450ms 关闭）, `app.InspectService`（零写入+`RedactExternalDTO`）, `tui/inspect.go` & `FormatInspectPlain`, `cli/root.go`（`buildRenderPipeline` 双分支 + `NewDefaultRunner` 总装）；同步迁移 `mcp/deadline_isolation_test.go` 与 `daemon/server_test.go` |
| T12 五语词典/README 同步、跨宿主随机排列不变量与全量架构门禁 | T06, T08, T10, T11 | 全量实现与 CLI/MCP/Daemon/Cache/Transcript 契约 | 更新 5 语 `locales/*.json` 与 5 语 `README*.md`，验证默认语言 `inspect.quota.note` 渲染，补齐跨宿主共享/多账号随机排列 `-race` 回归与全 8 处迁移套件/架构门禁核验 |

---

### 任务 1：领域契约、四级纯定价域、隐私脱敏扩展与非破坏端口

**交付与验证**：冻结 `#2` 全部纯领域类型/算法与非破坏扩展端口，第一时间跑通纯领域端到端链路（配额无损集合并投影、速度数学状态机、四级模型价格与解耦窗口裁决、`agy-<12hex>` 脱敏）及六边形架构 AST 门禁；对应 ADDED Requirements「全自动跨窗口配额无损集合并仲裁」「四端高实时性统一速度遥测」「三层实时模型定价、独立窗口覆写」纯领域内核与 `internal/arch_test.go`。

**文件**：
- 创建：`internal/domain/hud/speed.go`、`internal/domain/hud/quota_arbitrate.go`、`internal/domain/hud/pricing_types.go`、`internal/domain/hud/phase2_domain_test.go`、`internal/domain/pricing/catalog.go`、`internal/domain/pricing/lookup.go`、`internal/domain/pricing/builtin.go`、`internal/domain/pricing/pricing_test.go`
- 修改：`internal/domain/hud/state.go`（`CanonicalState`、`MetricRatio`、`QuotaBucket`、`CostInfo`）、`internal/domain/layout/redact.go`（掩码 `agy-<12hex>`）、`internal/port/inbound.go`、`internal/port/outbound.go`、`internal/arch_test.go`（确保 `internal/domain` 禁止 `net/url` 并校验 `domain/pricing`）
- 测试：`internal/domain/hud/phase2_domain_test.go`、`internal/domain/pricing/pricing_test.go`、`internal/domain/layout/redact_test.go`、`internal/arch_test.go`

**接口**：
- 消费：—
- 产出：
  - `hud.SpeedProvenance`（`"measured"|"estimated"|"unavailable"`）、`hud.SpeedInfo{CurrentTokSec float64, CurrentProvenance SpeedProvenance, SessionAvgTokSec float64, SampleCount int, TTFTMs int64, TTFTProvenance SpeedProvenance, InFlight bool, InFlightStartMs int64}`
  - `hud.TokenPricingVector{UncachedInput, Output, CacheRead, CacheWrite5m, CacheWrite1h int64}`、`hud.ModelTokenUsage{Normal, LongContext TokenPricingVector}`
  - `hud.CanonicalState` 增字段 `Speed *SpeedInfo`、`ModelUsage map[string]ModelTokenUsage`、`GatewayHost string`（`json:"-"`）、`TranscriptComplete bool`（`json:"-"`）；`MetricRatio` 增 `LimitSource string`（`json:"-"`）、`PctSource string`（`json:"-"`）；`CostInfo` 增 `Source string`、`TrustTier int`（`json:"-"`）；`QuotaBucket` 增 `Authoritative bool`（`json:"-"`）、`ResetSource string`（`"absolute"|"relative"|""`）
  - `hud.QuotaObservation`、`hud.QuotaBucketState`、`hud.QuotaBucketOrder(id string) int`、`hud.BoundQuotaObservations(obs []QuotaObservation, nowUnix, ttlSec, tolSec int64) []QuotaObservation`（`<= 64` 零剪枝；`> 64` 锁定最新簇投影获胜观测 + 确定性全序填满 63 槽）、`hud.ProjectQuotaBucket(obs []QuotaObservation, nowUnix, ttlSec, tolSec int64) (QuotaBucket, bool)`
  - `hud.SpeedSample`、`hud.ComputeSpeedSummary(samples []SpeedSample, live *LiveStreamSpeed, inFlightStartMs, nowMs int64) *SpeedInfo`（500ms 下限、15m 上限、3 级优先级、`+5000ms` 未来拒收）
  - `pricing.ModelPrice`、`pricing.Catalog`、`pricing.PriceOverride`、`pricing.LookupRequest`、`pricing.LookupResult{Price ModelPrice, TrustTier int, Source string, Estimated bool, Multiplier float64}`、`pricing.LookupPrice(req LookupRequest) LookupResult`、`pricing.ResolveContextWindow(modelID, overrideWin int64, hostLimit int64, catalog *Catalog) (limit int64, source string)`、`pricing.BuiltinCatalog() Catalog`（纯 Go 字面量）
  - `layout.RedactSensitive(s string) string`（新增掩码 `agy-[0-9a-f]{12}` 为 `agy-***`）
  - `port.ErrWorkspaceConfigInvalid`、`port.RenderRequest.{Offline, IsCLIExplicitConfig}`、`port.PricingCatalogStore`、`port.CostState`、`port.LedgerOutboxEntry`、`port.CostStateStore`、`port.PricingPolicyVerifier`、`port.SyncState`、`port.SyncStateStore`、`port.QuotaUsageFetcher`、`port.BackgroundSyncTrigger`、`port.AsyncCommitQueue`、`port.SyncRequest`、`port.SyncReport`、`port.SyncUseCase`、`port.StagingCacheStore`、`port.ReadOnlyCacheStore`、`port.ArbitratedQuotaSnapshotStore`、`port.LedgerOutboxCommit`、`port.VersionedLedgerStore`、`port.InvocationMatchHookStore`、`port.HookEvent.{InvocationNum, InitialNumSteps, StepIdx}`（均 `*int`）、`port.HookSessionState.{MatchedHighWatermark, MatchedOutOfOrder, MatchedOutTokens, MatchedGenMs, MatchedCount}`

- [x] **步骤 1：写失败测试**
  - `internal/domain/hud/phase2_domain_test.go`：
    - `TestProjectQuotaBucketLossless64PermutationsAnd65Overflow`：验证 `{1000:90%, 1090:60%, 1180:20%}`（6 排列）、`{1000:90%, 1090:60%, 1180:20%, 1270:10%}`（24 排列）、`1000(auth:25%)+1100..1400(passive:35%)`（120 排列）、`{18149:90%, 18151:20%}` 均确定性收敛；6 条 6 时刻 TTL 推进依次返回 `90/80/70/60/50/20%`；混合绝对与可信相对同簇 `25%`；无时间被动相对不烘焙 `now`；65 条超限锁定当前获胜观测 `90%`。
    - `TestComputeSpeedSummaryThreeTierMathAndGuards`：验证 `500ms` 有效分母下限、`> 15m` 拒收、`+5000ms` 未来时间戳拒收、`NaN`/`Inf`/`output <= 0` 拒收、3 级优先级（流式真水位推进 vs 显式 `estimated` 字符估算 → 非流式 `InFlight <= 300s` 近 3 响应加权 → 空闲末次实测）与同源分子分母会话均速。
  - `internal/domain/pricing/pricing_test.go`：
    - `TestLookupPriceFourTierAndDecoupledContextWindow`：验证仅设 `overrides["gpt-5.4"].contextWindow = 400000` + `channelMultipliers["relay"] = 0.5` 时窗口为 `400000`（`source="override"`）且费用继续乘 `0.5`（不升 `TrustTier=4`）；设单字段 `input=0` 仅覆写输入价且未设字段继承下层、不叠加倍率、`TrustTier=4`；网关前缀剥离仅作用于定价/窗口查找；窗口优先级 `override > host > model_tag([1m]) > catalog > builtin > unknown` 全分支成立。
  - `internal/domain/layout/redact_test.go`：补充 `TestRedactSensitiveMasksAgyScopeToken`，断言含 `agy-0123456789ab` 文本被掩码且不含原 12 位十六进制后缀。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/domain/hud ./internal/domain/pricing ./internal/domain/layout -run "TestProjectQuotaBucket|TestComputeSpeedSummary|TestLookupPriceFourTier|TestRedactSensitiveMasksAgy"`
  预期：编译/断言失败（`domain/pricing`、`hud.ProjectQuotaBucket`、`hud.ComputeSpeedSummary` 尚未实现，且 `RedactSensitive` 未掩码 `agy-0123456789ab`）。

- [x] **步骤 3：最小实现**
  - 按「产出」签名实现 `internal/domain/hud/{state.go,speed.go,quota_arbitrate.go,pricing_types.go}` 与 `internal/domain/pricing/{catalog.go,lookup.go,builtin.go}`（严禁导入任何 IO/`net`/`os`/`io/fs`，`builtin.go` 仅含纯 Go 结构体字面量）。
  - 在 `internal/domain/layout/redact.go` 增加 `reAgyScope = regexp.MustCompile("(?i)\\bagy-[0-9a-f]{12}\\b")` 替换为 `agy-***`。
  - 在 `internal/port/{inbound.go,outbound.go}` 新增全部非破坏扩展端口与类型，保持既有接口方法签名零变更。
  - 在 `internal/arch_test.go` 明确检查 `net/url` 禁止规则（`domain` 已禁 `net` 前缀，增补显式验证测试覆盖 `domain/pricing`）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/domain/... ./internal -run "TestProjectQuotaBucket|TestComputeSpeedSummary|TestLookupPriceFourTier|TestRedactSensitive|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，零架构违规，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T01): add phase2 domain contracts, pure pricing engine, agy redaction, and segregated ports"`

红转绿记录：TestProjectQuotaBucketLossless64PermutationsAnd65Overflow / TestComputeSpeedSummaryThreeTierMathAndGuards / TestLookupPriceFourTierAndDecoupledContextWindow / TestRedactSensitiveMasksAgyScopeToken | 红：hud 仲裁/速度与 pricing 包未定义且 RedactSensitive 未掩码 agy-0123456789ab | 绿：T01 提交（28 passed，TestASTArchitectureBoundaries & go vet 零告警）

---

### 任务 2：完整配置安全管道、Fail-Closed 生效网络策略与 `jsonc.Store`

**交付与验证**：打通 `behavior.offline`、`cost.source`、解耦窗口与价格的 6 字段 `pricing.overrides`、`pricing.channelMultipliers`（`[0,100]`）与 `quota.{agyAutoSync,agySyncCooldownSec}`（`[60,120]`）全配置链；实现显示配置与 Fail-Closed `EffectiveNetworkPolicy` 解耦（工作区损坏保全局显示但强制零联网，显式 `--config` 缺失 `os.ErrNotExist` 强制离线，工作区根层与 `hostOverrides` 禁止放宽）；支持点路径与 RFC 6901 `/...`、`ConfigService.Get` 精确整数与 `LoadEffective` 同秒等长修改防穿透；对应 MODIFIED Requirement「整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写」及 Scenario「工作区损坏时保留全局显示且强制零联网、双语法路径与 TUI 保存往返无损」。

**文件**：
- 创建：`internal/domain/config/network_policy.go`、`internal/domain/config/path_parser.go`、`internal/domain/config/phase2_config_test.go`
- 修改：`internal/domain/config/{profile.go,merge.go,validate.go,diff.go}`、`schemas/config.schema.json`、`internal/adapter/outbound/storage/jsonc/store.go`、`internal/app/config_service.go`
- 测试：`internal/domain/config/phase2_config_test.go`、`internal/adapter/outbound/storage/jsonc/store_test.go`、`internal/app/config_service_test.go`

**接口**：
- 消费：`port.ErrWorkspaceConfigInvalid`（T01）
- 产出：
  - `config.BehaviorSpec.Offline *bool`、`config.CostSpec.Source string`（`""|"auto"|"catalog"|"host"`）
  - `config.PricingOverrideSpec{Input, Output, CacheRead, CacheWrite5m, CacheWrite1h *float64; ContextWindow *int64}`
  - `config.PricingSpec{AutoRefresh *bool; RefreshHours *int; Overrides map[string]PricingOverrideSpec; ChannelMultipliers map[string]float64}`
  - `config.QuotaSpec{AgyAutoSync *bool; AgySyncCooldownSec *int}`
  - `config.EffectiveNetworkPolicy{Offline, PricingAutoRefresh, AgyAutoSync bool; Reason string}`
  - `config.ApplyGlobalProfile(base, global Profile) Profile`、`config.MergeWorkspaceOverlay(global, workspace Profile, hasWorkspaceCustomCmds bool) (Profile, []SecurityWarning)`（对根层与 `hostOverrides.<host>` 放宽离线/关闭刷新静默忽略并产出完整路径 `SecurityWarning`）
  - `config.ResolveEffectiveNetworkPolicy(global, workspace Profile, hostID string, env map[string]string, reqOffline bool, loadErr error) EffectiveNetworkPolicy`
  - `config.ParseConfigPath(raw string) ([]string, error)`（同时支持点路径与 RFC 6901 `/...` 转义）
  - `jsonc.Store.LoadEffective(cwd, overridePath string)`：工作区损坏时返回 `(globalEffective, warnings, port.ErrWorkspaceConfigInvalid)`；显式 `overridePath != ""` 且 `os.ErrNotExist` 时返回包装 `os.ErrNotExist` 错误（不再静默返回默认配置）；缓存键纳入文件完整内容摘要防同秒等长穿透。

- [x] **步骤 1：写失败测试**
  - `internal/domain/config/phase2_config_test.go` 编写 Scenario 测试 `TestWorkspaceCorruptKeepsGlobalDisplayButForcesOfflineAndMonotonicTightening`：
    1. 全局允许联网 + 工作区原 `offline=true` 损坏 → 保留全局显示配置且 `EffectiveNetworkPolicy.Offline == true`；
    2. 全局 `offline=true` 或 `pricing.autoRefresh=false` 或 `quota.agyAutoSync=false`，工作区根层及 `hostOverrides.claude` 试图设为 `false`/`true` 放宽 → 一律忽略并产出带完整路径（如 `hostOverrides.claude.behavior.offline`）的 `SecurityWarning`；
    3. `ValidateProfile` 校验边界：`pricing.overrides.*.input` `[0,10000]`（接受显式 `0`，拒 `-0.1`/`10001`/`NaN`）、`contextWindow` `[1024,100000000]`、`channelMultipliers` `[0,100]`、`quota.agySyncCooldownSec` `[60,120]`、`pricing.refreshHours` `[1,168]`、`cost.source` 枚举；
    4. `ParseConfigPath` 覆盖点路径与 RFC 6901 `/pricing/overrides/anthropic~1claude-opus-4-6/input`；`CloneProfile`、`WithHostOverride`、`DiffProfile`、`isEmptyProfile` 覆盖全部新增字段含显式 `0` 免费覆盖往返无损。
  - `internal/adapter/outbound/storage/jsonc/store_test.go` 新增 `TestLoadEffectiveWorkspaceInvalidExplicitMissingAndSameSecondMutation`：
    1. 工作区 `.agent-hud.jsonc` 语法损坏时返回 `(globalProf, warnings, port.ErrWorkspaceConfigInvalid)`；
    2. 显式 `overridePath` 指向不存在文件时返回 `errors.Is(err, os.ErrNotExist)`；
    3. 同一时间戳同字节长度修改配置内容（如 `offline: false` 改为 `offline: true` 等长补空格并 `Chtimes` 固定同秒）后 `LoadEffective` 立即读取新值不命中陈旧缓存；
    4. 模拟既有 TUI 调用 `SaveDraft` 仅修改 `preset` 时，保留已有 `pricing.overrides`、`quota.agyAutoSync`、`behavior.offline` 与 JSONC 注释。
  - `internal/app/config_service_test.go` 新增 `TestConfigServiceGetExactIntAndRFC6901Path`：设置 `contextWindow=100000000` 并通过 `/pricing/overrides/openai~1gpt-5.4/contextWindow` 与点路径查询，断言返回精确 `"100000000"`（非科学计数法 `1e+08`）。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/app -run "TestWorkspaceCorruptKeepsGlobalDisplay|TestLoadEffectiveWorkspaceInvalid|TestConfigServiceGetExactInt"`
  预期：编译/断言失败（新字段、策略函数与同秒摘要键尚未实现，`ConfigService.Get` 将大整数序列化为科学计数法）。

- [x] **步骤 3：最小实现**
  - 在 `internal/domain/config/{profile.go,merge.go,validate.go,diff.go,network_policy.go,path_parser.go}` 完成全配置管道与单调收紧策略；同步更新 `schemas/config.schema.json`。
  - 在 `internal/adapter/outbound/storage/jsonc/store.go`：① 缓存指纹改用读取后内容 SHA-256（小配置文件 <64 KiB 读取即摘要，消除同秒等长穿透）；② 工作区解析/校验失败返回 `(globalEffective, warnings, fmt.Errorf("%w: %v", port.ErrWorkspaceConfigInvalid, err))`；③ `overridePath != ""` 缺失时显式返回 `os.ErrNotExist` 包装错误；④ `Set`/`Unset` 接入 `config.ParseConfigPath`。
  - 在 `internal/app/config_service.go` 使用 `config.ParseConfigPath` + `json.NewDecoder` `UseNumber()` 保持大整数精确输出。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/domain/config ./internal/adapter/outbound/storage/jsonc ./internal/app -run "TestWorkspaceCorruptKeepsGlobalDisplay|TestLoadEffectiveWorkspaceInvalid|TestConfigServiceGetExactInt" && go vet ./...`
  预期：全部通过，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T02): add fail-closed network policy, full pricing/quota config pipeline, and lossless jsonc store"`

红转绿记录：TestWorkspaceCorruptKeepsGlobalDisplayButForcesOfflineAndMonotonicTightening / TestLoadEffectiveWorkspaceInvalidExplicitMissingAndSameSecondMutation / TestConfigServiceGetExactIntAndRFC6901Path | 红：配置新字段与策略未实现，ConfigService.Set 拒绝 RFC 6901 路径 | 绿：T02 提交（16 passed，含已有 jsonc 缓存与 undo 恢复回归，go vet 零告警）

---

### 任务 3：跨平台内核单飞锁 `*.flock`、清扫器隔离、暂存/只读缓存与 14 天游标保留

**交付与验证**：提供 Unix `syscall.Flock` / Windows `LockFileEx` 非阻塞内核单飞文件锁 `*.flock`；扩展 `paths.SweepOrphans` 管辖 `<cacheDir>/sync-state/`、`<cacheDir>/cost-state/` 与超龄 `.stub-*` 临时目录且**永久排除 `*.flock`**；实现 `StagingCacheStore`（读透、内存暂存写集、零 `.last-prune`）与 `ReadOnlyCacheStore`（严格零写盘）；将 `FileCache` 的 `buckets/transcript/` 保留期对齐至 14 天；支撑 ADDED Requirement `#4`（单飞锁）与 MODIFIED Requirements「并发隔离」「Inspect 只读」「14 天游标对齐」。

**文件**：
- 创建：`internal/adapter/outbound/storage/paths/flock_unix.go`、`internal/adapter/outbound/storage/paths/flock_windows.go`、`internal/adapter/outbound/storage/cache/staging_cache.go`、`internal/adapter/outbound/storage/cache/staging_cache_test.go`
- 修改：`internal/adapter/outbound/storage/paths/sweeper.go`、`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/adapter/outbound/storage/cache/file_cache.go`
- 测试：`internal/adapter/outbound/storage/paths/sweeper_test.go`、`internal/adapter/outbound/storage/cache/staging_cache_test.go`

**接口**：
- 消费：`port.CacheStore`、`port.StagingCacheStore`、`port.ReadOnlyCacheStore`（T01）
- 产出：
  - `paths.TryAcquireFileLock(lockPath string) (unlock func(), acquired bool, err error)`
  - `paths.SweepOrphans(dirs SweepDirs, now time.Time) SweepReport`（覆盖 `sync-state/`、`cost-state/`、超龄 `.stub-*` 目录，永久跳过 `*.flock`，拒跟软链）
  - `cache.NewStagingCacheStore(base port.CacheStore) *cache.StagingCacheStore`（实现 `port.StagingCacheStore`，含 `Commit(ctx)`/`StagedCount()`）
  - `cache.NewReadOnlyCacheStore(base port.CacheStore) *cache.ReadOnlyCacheStore`（实现 `port.ReadOnlyCacheStore`）
  - `cache.FileCache.PruneOlderThan(maxAge time.Duration)`（`buckets/transcript/` 保留期至少 `14 * 24 * time.Hour`，其他桶维持 `defaultMaxAge`）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/paths/sweeper_test.go` 新增：
    - `TestTryAcquireFileLockSingleFlightAndRelease`：第一次获取 `quota-agy.flock` 成功；持锁期间同路径二次调用立即非阻塞返回 `acquired=false, err=nil`；调用 `unlock()` 后再次获取返回 `acquired=true`。
    - `TestSweepOrphansExcludesFlockAndCleansSyncStateCostStateAndStubs`：在 `cacheDir/sync-state/`、`cacheDir/cost-state/` 创建超龄 `.tmp-1`、超龄 `.stub-abc/` 临时目录、死 `.lock`、以及回拨 2 小时的 `quota-agy.flock` 与 `pricing.flock` → `SweepOrphans` 仅删除 `.tmp-1`、`.stub-abc/` 与死 `.lock`，`*.flock` 完好保留，软链不跟随。
  - `internal/adapter/outbound/storage/cache/staging_cache_test.go` 新增：
    - `TestStagingCacheStoreIsolatesWritesAndSkipsLastPruneUntilCommit`：向 `StagingCacheStore` 写入多条游标并读回可见，但底层 `cacheDir` 字节级零新增文件且无 `.last-prune`；丢弃不调 `Commit` 磁盘仍零变化；调用 `Commit` 后全部原子落盘。
    - `TestReadOnlyCacheStoreRejectsAllWritesAndFileCacheRetainsTranscript14Days`：`ReadOnlyCacheStore.WriteAtomic` / `PruneOlderThan` 均返回 `nil` 且磁盘零写、零 `.last-prune`；`FileCache` 中 10 天前的 `buckets/transcript/` 条目在 `maybePrune` 后保留，10 天前的 `buckets/git/` 条目被清理，15 天前的 `buckets/transcript/` 条目被清理。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/cache -run "TestTryAcquireFileLock|TestSweepOrphansExcludesFlock|TestStagingCacheStore|TestReadOnlyCacheStore"`
  预期：编译/断言失败（`TryAcquireFileLock`、`StagingCacheStore`、`ReadOnlyCacheStore` 尚未实现，且 `FileCache` 将 10 天前 transcript 游标误删）。

- [x] **步骤 3：最小实现**
  - 实现 `paths/flock_unix.go`（`//go:build unix`，`syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)`）与 `paths/flock_windows.go`（`//go:build windows`，`golang.org/x/sys/windows` 或 `syscall.NewLazyDLL("kernel32.dll")` `LockFileEx` + `UnlockFileEx` 纯 `CGO_ENABLED=0`）。
  - 更新 `paths/sweeper.go` 扫描 `sync-state/`、`cost-state/` 与超龄 `.stub-*` 目录（`os.RemoveAll` 仅限确认非软链的 `.stub-*` 子目录），严格跳过 `strings.HasSuffix(name, ".flock")`。
  - 实现 `cache/staging_cache.go`（并发安全 `sync.RWMutex`，拷贝读写切片防别名）；更新 `cache/file_cache.go` 对 `buckets/transcript/` 执行 `14 * 24 * time.Hour` 保留策略。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/storage/cache -run "TestTryAcquireFileLock|TestSweepOrphansExcludesFlock|TestStagingCacheStore|TestReadOnlyCacheStore" && go vet ./...`
  预期：全部通过，零竞态。

- [x] **步骤 5：提交**
  `git commit -m "feat(T03): add kernel flock singleflight, sweeper isolation, staging/read-only cache, and 14d transcript retention"`

红转绿记录：TestTryAcquireFileLockSingleFlightAndRelease / TestSweepOrphansExcludesFlockAndCleansSyncStateCostStateAndStubs / TestStagingCacheStoreIsolatesWritesAndSkipsLastPruneUntilCommit / TestReadOnlyCacheStoreRejectsAllWritesAndFileCacheRetainsTranscript14Days | 红：TryAcquireFileLock、StagingCacheStore、ReadOnlyCacheStore 均未定义 | 绿：T03 提交（5 passed，Windows CGO_ENABLED=0 交叉编译与 go vet 全通过）

---

### 任务 4：版本隔离无损集合并配额存储 v2 与四宿主 Normalizer 补全

**交付与验证**：将 `QuotaSnapshotStore` 升级至版本隔离 `quota-snapshot-v2-<scope>.json`（SchemaVersion=2，保留 v1 只读一次性 `legacy_v1` 迁移与 `provider-anthropic`/`claude` 去重），锁内执行完整读-并-滤-写、64 条内零剪枝集合并、65 条锁定获胜者裁剪与 `ExpiredPassiveHashes`（上限 16 / 30m）防复活；补齐 Codex `buildQuotaBucket` 的 `ResetAtUnix` 以及四宿主 `ResetSource`、`GatewayHost`、`Context.{LimitSource,PctSource}` 提取；完整覆盖 ADDED Requirement「全自动跨窗口配额无损集合并仲裁与版本隔离存储」及 Scenario「三/四/五点桥接全排列经过序列化重加载 100% 收敛、桥接过期区分、6 时刻 TTL 与 65 条超限保高水位全成立」。

**文件**：
- 创建：`internal/adapter/outbound/storage/cache/quota_snapshot_v2_test.go`
- 修改：`internal/adapter/outbound/storage/cache/quota_snapshot.go`、`internal/adapter/outbound/host/codex/normalizer.go`、`internal/adapter/outbound/host/claude/normalizer.go`、`internal/adapter/outbound/host/agy/normalizer.go`、`internal/adapter/outbound/host/pi/normalizer.go`
- 测试：`internal/adapter/outbound/storage/cache/quota_snapshot_v2_test.go`、`internal/adapter/outbound/host/codex/normalizer_test.go`、`internal/adapter/outbound/host/claude/normalizer_test.go`、`internal/adapter/outbound/host/agy/normalizer_test.go`

**接口**：
- 消费：`hud.{QuotaObservation, QuotaBucketState, ProjectQuotaBucket, BoundQuotaObservations, QuotaBucketOrder}`、`port.ArbitratedQuotaSnapshotStore`（T01）
- 产出：
  - `cache.QuotaSnapshotStore` 实现 `port.ArbitratedQuotaSnapshotStore`：
    - `SaveArbitrated(scopeKey string, obs []hud.QuotaObservation, now time.Time) ([]hud.QuotaBucket, error)`
    - `LoadArbitratedState(scopeKey string, now time.Time) (map[string]hud.QuotaBucketState, bool)`
    - 兼容既有 `Save` / `SaveObserved` / `LoadFresh` / `ListAll`（统一读写 `quota-snapshot-v2-<scope>.json`，首次读缺失时以旧 `quota-snapshot-<scope>.json` 作 `legacy_v1` 种子）
  - 四宿主 Normalizer 产出 `QuotaBucket.{ResetAtUnix, ResetSource}`、`CanonicalState.GatewayHost`（由白名单 `*_BASE_URL` / provider host 解析出纯规范主机名，零路径/凭据）、`Context.{LimitSource, PctSource}`

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/cache/quota_snapshot_v2_test.go` 直接映射 Scenario：
    - `TestQuotaV2BridgePermutationsDiskReload100PercentConvergent`：经真实磁盘序列化/反序列化分别跑 `{1000:90%, 1090:60%, 1180:20%}`（6 排列）、`{1000:90%, 1090:60%, 1180:20%, 1270:10%}`（24 排列）、`1000(auth:25%)+1100..1400(passive:35%)`（120 排列）、`{18149:90%, 18151:20%}`（2 排列）→ 每次落盘重读均 100% 收敛（`90%` / `90%` / `25%` / `90%`）。
    - `TestQuotaV2BridgeExpirySixStepTTLAnd65OverflowAndLegacyV1`：场景 B 桥接过期区分（`T=801` 分别 `90%` 与 `20%`）；场景 C 6 时刻 TTL 推进依次返回 `90/80/70/60/50/20%`；场景 D 17 条权威保护稳态 `25%`、混合绝对/相对投影 `25%`、65 条同簇 `90%@500` vs `1..64%@501..564` 锁定 `90%`；过期被动观测记入 `ExpiredPassiveHashes` 后重放不再复活；旧 `quota-snapshot-<scope>.json` 作为 `legacy_v1` 迁移且不破坏 `ListAll` `provider-anthropic`/`claude` 去重与原 `ObservedAtUnix`。
  - `internal/adapter/outbound/host/codex/normalizer_test.go` 新增 `TestCodexBuildQuotaBucketPopulatesResetAtUnixAndGatewayHost`：断言 Codex `rate_limits.*.resets_at` 正确填充 `ResetAtUnix` 与 `ResetSource="absolute"`，`OPENAI_BASE_URL` 提取脱敏 `GatewayHost` 且 `Context.LimitSource="host"` / `PctSource="host"`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/host/codex -run "TestQuotaV2|TestCodexBuildQuotaBucketPopulatesResetAtUnix"`
  预期：编译/断言失败（`SaveArbitrated` 与 v2 文件格式尚未实现，Codex `buildQuotaBucket` 未赋值 `ResetAtUnix`）。

- [x] **步骤 3：最小实现**
  - 改造 `internal/adapter/outbound/storage/cache/quota_snapshot.go` 实现 `quota-snapshot-v2-<scope>.json`（SchemaVersion=2），在作用域文件锁内执行读取（或迁入 v1 `legacy_v1`）→ 过滤过期并提前记录过期被动观测指纹至 `ExpiredPassiveHashes`（cap 16 / 30m）→ 集合并 → `hud.BoundQuotaObservations` → 仅当状态真实变化时 `writeAtomic0600` → `hud.ProjectQuotaBucket` 返回当前投影与排序（`hud.QuotaBucketOrder`）。
  - 修复 `internal/adapter/outbound/host/codex/normalizer.go` `buildQuotaBucket` 填充 `ResetAtUnix` + `ResetSource`；在 `codex`/`claude`/`agy`/`pi` normalizer 补齐 `ResetSource`、`GatewayHost`（解析纯 `host` 剥离路径与凭据）及 `Context.{LimitSource, PctSource}`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/host/... -run "TestQuotaV2|TestCodexBuildQuotaBucket|TestQuota" && go vet ./...`
  预期：全部通过，零竞态。

- [x] **步骤 5：提交**
  `git commit -m "feat(T04): implement lossless v2 quota snapshot store and host normalizer reset/gateway metadata"`

红转绿记录：TestQuotaV2BridgePermutationsDiskReload100PercentConvergent / TestQuotaV2BridgeExpirySixStepTTLAnd65OverflowAndLegacyV1 / TestCodexBuildQuotaBucketPopulatesResetAtUnixAndGatewayHost | 红：SaveArbitrated 未定义且 Codex ResetAtUnix=0 | 绿：T04 提交（17 passed across 5 packages，go vet 零告警）

---

### 任务 5：定点整数 `int64` nanoUSD 可逆账本 v2 与因果 Outbox `CostStateStore`

**交付与验证**：实现 `<cacheDir>/cost-state/<host>-<hash12>.json` 的 `CostStateStore`（10 维双桶水位、`SourceGen`、`StateRevision`、`BoundChannelHost`、`PrevCommitID` 因果有序 Outbox 与保护非空 Outbox 的 256/14d 清理）；升级 `CostLedger` 至版本隔离 `daily-cost-v2.json`（全内部定点整数 `int64` nanoUSD 彻底消除浮点结合律分歧、纯磁盘 `ConfigFileHash` + 全局单调 `NextConfigSeq` + 锁内重验、逐日 `DayContribution{Nano, Overflowed}`、`PrunedHistoricalNano`、`ApplyOutboxBatch` 先确认连续已应用前缀再校验前驱、每会话稀疏 `RetainedDaysNano` + `UnappliedCreditNano` 的 16384 上限归档水位、`memVersion`/`flushedVersion` 无锁刷盘与短进程关键校正即时落盘）；完整覆盖 ADDED Requirement「版本隔离、纯磁盘全局单调 `ConfigSeq` 与定点整数跨会话收敛账本 v2」及 Scenario「定点整数消除 `$1.50/$0.005` 浮点一美分分歧，两归档会话双排列原始汇总与 HUD 两位小数 100% 一致」。

**文件**：
- 创建：`internal/adapter/outbound/storage/cache/cost_state.go`、`internal/adapter/outbound/storage/cache/cost_state_test.go`、`internal/adapter/outbound/storage/cache/ledger_v2.go`、`internal/adapter/outbound/storage/cache/ledger_v2_test.go`
- 修改：`internal/adapter/outbound/storage/cache/ledger.go`（接入 v2 存储、无锁 `FlushWithContext` 与 `PreviewSessionCost`）、`internal/adapter/outbound/storage/cache/ledger_concurrency_test.go`（迁移至 `daily-cost-v2.json` 断言）、`internal/adapter/outbound/storage/cache/review_fixes_test.go`（迁移至 `daily-cost-v2.json.lock` / `daily-cost-v2.json` 与 `quota-snapshot-v2-*` 保留断言）
- 测试：`internal/adapter/outbound/storage/cache/cost_state_test.go`、`internal/adapter/outbound/storage/cache/ledger_v2_test.go`、`internal/adapter/outbound/storage/cache/ledger_concurrency_test.go`、`internal/adapter/outbound/storage/cache/review_fixes_test.go`

**接口**：
- 消费：`hud.ModelTokenUsage`、`port.{CostStateStore, VersionedLedgerStore, PricingPolicyVerifier, Flusher}`（T01）
- 产出：
  - `cache.NewCostStateStore(cacheDir string) *cache.CostStateStore`（实现 `port.CostStateStore`：`Load`, `Save`, `AppendOutbox`, `AckOutbox`, `Prune`）
  - `cache.CostLedger` 实现 `port.VersionedLedgerStore` + 兼容既有 `port.LedgerStore`：
    - `SetPolicyVerifier(v port.PricingPolicyVerifier)`
    - `ApplyOutboxBatch(commits []port.LedgerOutboxCommit, now time.Time) (ackedIDs []string, todayUSD, weekUSD float64, err error)`
    - `RecordSessionCost(commit port.LedgerOutboxCommit, now time.Time) (todayUSD, weekUSD float64, err error)`
    - `PreviewSessionCost(commit port.LedgerOutboxCommit, now time.Time) (todayUSD, weekUSD float64)`
    - `FlushWithContext(ctx context.Context, now time.Time) error`（锁内拷贝 `(snapMem, snapPending, snapVer)` 后释锁写盘，回锁合并保 V2，更新 `flushedVersion`）
    - `FormatNanoUSD(nano int64) string`（定点两位小数四舍五入，保证 `$0.505` = `505_000_000` 恒定输出 `$0.51`）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/cache/cost_state_test.go` 新增 `TestCostStateOutboxChainAndPruneProtectsNonEmptyOutbox`：
    - 验证 10 维双桶水位、`SourceGen`、`PendingLedgerCommits`（含 `PrevCommitID`）原子往返与 `AckOutbox` 按前缀移除；
    - 写入 260 个会话文件（其中最老 3 个含非空 `PendingLedgerCommits`）并触发 `Prune` → 非空 Outbox 文件绝不被淘汰。
  - `internal/adapter/outbound/storage/cache/ledger_v2_test.go` 直接映射 Scenario：
    - `TestLedgerV2FixedPointEliminatesFloatCentDriftAndArchivedCrossSessionCommutes`：
      - ① 单会话 X（昨日 `$10`）在今日 `_overflow` 为 `$0/$1/$4` 及昨日裁出下执行 `$10→$6→$10` 精确守恒；
      - ② 固定 `2026-12-14`，已归档 X（`12-07=$10`）与 Y（`12-07=$1`）按 `X→Y` 与 `Y→X` 执行 X 校正 `$10→$6` 与 Y 增长 `$1→$5` → 双排列均得 `12-07=$7`、`12-14=$4`、`Today=$4`、`Week=$4`、净额 `$11`；
      - ③ 浮点精度排列用例：今日 `_overflow=$1.50`，已归档 X 今日 `$1.50→$0.50` 与 Y（`12-07=$0.005`→今日 `+$0.005`）按 `X→Y` 与 `Y→X` 执行 → 双排列精确得 `505_000_000 nanoUSD`（`$0.505`），原始汇总与两位小数格式化均恒为 `$0.51`；
      - ④ 第 16385 条淘汰（按最旧 `UpdatedAtUnix`）与旧 `daily-cost.json` v1 导入（含 `_overflow` 重现），遇 `schemaVersion > 2` 拒绝覆盖。
    - `TestLedgerV2PureDiskConfigSeqLockFreeFlushAndOutboxPrefixIdempotency`：
      - 同秒改配置、删工作区、undo、撤销 `override(4)`、跨工作区配置域演进均经纯磁盘 `ConfigFileHash` + 账本全局 `NextConfigSeq` 生效并拦截旧进程 P1；双进程不同 `ANTHROPIC_BASE_URL` 绑定 `BoundChannelHost` 零乒乓；
      - 模拟周期 `FlushWithContext` 拷贝 V1 释锁后并发写入 V2 → V2 不被覆盖且 `dirty == true`；
      - `ApplyOutboxBatch` 重放 `[c1, c2]`（`c1` 已落盘）→ 幂等跳过 `c1` 顺序应用 `c2`（`D1=$1.25, D2=$0.25`）；
      - 短进程模式下 5s 内发生高可信校正 → 不受 30s 节流拦截即时落盘；`PreviewSessionCost` 与真实提交结果一致且磁盘零变更。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache -run "TestCostStateOutbox|TestLedgerV2"`
  预期：编译/断言失败（`CostStateStore` 与 `daily-cost-v2.json` 定点整数账本尚未实现）。

- [x] **步骤 3：最小实现**
  - 实现 `internal/adapter/outbound/storage/cache/cost_state.go`（`0600` 原子写 + per-file 锁 + 非空 Outbox 免疫淘汰）。
  - 实现 `internal/adapter/outbound/storage/cache/ledger_v2.go` 并对接 `ledger.go`：
    - 入口 `usdToNano(usd float64) int64 { return int64(math.Round(usd * 1e9)) }`，全部内部日总额、会话明细、`DayContribution{Nano, Overflowed}`、`PrunedHistoricalNano`、归档 `RetainedDaysNano`/`UnappliedCreditNano` 与多日按比例下调（余数 1 nano 归入最新保留日）全量 `int64` 精确整数运算；
    - 锁内通过 `PricingPolicyVerifier` 复核纯磁盘 `ConfigFileHash`，推进全局单调 `NextConfigSeq`；
    - `ApplyOutboxBatch` 先确认开头连续 `CommitID ∈ AppliedCommitIDs` 前缀，再校验首个未应用条目的 `PrevCommitID == session.LastAppliedCommitID` 顺序落盘；
    - `FlushWithContext` 实现 `memVersion`/`flushedVersion` 释锁写盘与回锁无损合并。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache -run "TestCostStateOutbox|TestLedgerV2|TestCostLedger|TestFileCachePrune" && go vet ./...`
  预期：全部通过（含已迁移至 v2 的 `ledger_concurrency_test.go` 与 `review_fixes_test.go`），零竞态。

- [x] **步骤 5：提交**
  `git commit -m "feat(T05): add fixed-point nanoUSD CostLedger v2 and causal Outbox CostStateStore"`

红转绿记录：TestCostStateOutboxChainAndPruneProtectsNonEmptyOutbox / TestLedgerV2FixedPointEliminatesFloatCentDriftAndArchivedCrossSessionCommutes / TestLedgerV2PureDiskConfigSeqLockFreeFlushAndOutboxPrefixIdempotency | 红：CostStateStore 与 VersionedLedgerStore v2 方法均未定义 | 绿：T05 提交（19 passed，含迁移的 ledger_concurrency_test.go 与 review_fixes_test.go，go vet 零告警）

---

### 任务 6：公开价格目录拉取、Agy 内核锁单飞同步器、`SyncService` 与 `agent-hud sync` CLI

**交付与验证**：实现公开价格目录匿名 HTTPS 拉取与本地精简缓存（LiteLLM + OpenRouter 确定性合并、`16 MiB + 1` 解压后超限检测、白名单 HTTPS 重定向 `<= 3` 跳、`>= 10` 模型完整性门禁）；实现同缓存域 `*.flock` 单飞、锁内统一认证前冷却/退避门控与 Agy `agy login --status` 前后 5s 双检 + `agy usage --json`（45s 总预算、防弹窗 `.stub-*` 桩、Unix `Setsid`+异步回收 / Windows `CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP`）；实现 `SyncService` 与双入口注册的 `agent-hud sync` CLI；完整覆盖 ADDED Requirement「同缓存域内核锁先锁查冷再验 Agy 后台单飞同步与确定性 `agent-hud sync` CLI」及 Scenario「同缓存域已知先获锁与未知先获锁双序混合并发均精确 2 认证 + 1 usage、显式 `--config` 删除 Fail-Closed」。

**文件**：
- 创建：`internal/adapter/outbound/pricing/catalog_store.go`、`internal/adapter/outbound/pricing/fetcher.go`、`internal/adapter/outbound/pricing/fetcher_test.go`、`internal/adapter/outbound/sync/state_store.go`、`internal/adapter/outbound/sync/agy_fetcher.go`、`internal/adapter/outbound/sync/bg_trigger.go`、`internal/adapter/outbound/sync/proc_unix.go`、`internal/adapter/outbound/sync/proc_windows.go`、`internal/adapter/outbound/sync/agy_fetcher_test.go`、`internal/app/sync_service.go`、`internal/app/sync_service_test.go`、`internal/adapter/inbound/cli/sync.go`、`internal/adapter/inbound/cli/sync_cli_test.go`
- 修改：`internal/adapter/inbound/cli/root.go`（在 `Deps`、`cli.Run`、`Runner.Run` 注册 `sync` 子命令与使用说明）
- 测试：`internal/adapter/outbound/pricing/fetcher_test.go`、`internal/adapter/outbound/sync/agy_fetcher_test.go`、`internal/app/sync_service_test.go`、`internal/adapter/inbound/cli/sync_cli_test.go`

**接口**：
- 消费：`pricing.Catalog`（T01）、`config.ResolveEffectiveNetworkPolicy` & `jsonc.Store`（T02）、`paths.TryAcquireFileLock`（T03）、`port.ArbitratedQuotaSnapshotStore`（T04）
- 产出：
  - `adapter/outbound/pricing.NewCatalogStore(cacheDir string) *CatalogStore`（实现 `port.PricingCatalogStore`）
  - `adapter/outbound/pricing.NewFetcher(opts ...FetcherOption) *Fetcher`（仅经构造 DI 注入测试源 URL/HTTP client，生产代码仅固定白名单 LiteLLM & OpenRouter HTTPS URL）
  - `adapter/outbound/sync.NewStateStore(cacheDir string) *StateStore`（管理 `<cacheDir>/sync-state/{pricing,quota-<scope>,quota-agy-last}.json` + `*.flock`）
  - `adapter/outbound/sync.NewAgyQuotaFetcher(opts ...AgyOption) *AgyQuotaFetcher`（实现 `port.QuotaUsageFetcher`）
  - `adapter/outbound/sync.NewBackgroundTrigger(binPath string, env map[string]string) *BackgroundTrigger`（实现 `port.BackgroundSyncTrigger`，必传单目标 + `--cwd` + `--host` + 显式 `--config`，绝不传 `all`/明文邮箱/凭据/完整哈希）
  - `app.NewSyncService(...) *SyncService`（实现 `port.SyncUseCase`）
  - CLI `agent-hud sync [--target all|quota|pricing] [--scope <key>] [--config <path>] [--cwd <dir>] [--host <id>] [--force] [--background] [--json]`

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/pricing/fetcher_test.go`：
    - `TestPricingFetcherMergesSourcesEnforces16MiBPlusOneAndAllowlistedRedirects`：覆盖单源成功+另一源失败、缺失字段/显式 `0`/非法负值校验、`>= 10` 模型门禁、`16 MiB + 1` 解压流超限拒绝并保留旧缓存、重定向至非白名单域名/超 3 跳被拒。
  - `internal/app/sync_service_test.go` 直接映射 Scenario：
    - `TestSyncAgyMixedConcurrentBothLockOrdersInvokeExactly2Auth1Usage`：同 `cacheDir` 同账号 10 并发混合请求（已知 `--scope` 后台 + 未知作用域无 `--scope` 无 `--force`），分别固定已知先获锁与未知先获锁两种调度序 → 均严格总计调用 **1 前检 + 1 `usage` + 1 后检**。
    - `TestSyncAgyAuthFailuresBackoffAndExplicitConfigDeletedFailClosed`：覆盖 `login --status` 退 `1`（`not_signed_in`）、超时（`auth_check_timeout`）、无邮箱文本（`identity_unverified`）、`scope_mismatch` 与后检换号（`account_switched`）均精准分类并锁内更新退避 `60→120→300→600s`；`--config P` 改为 `offline:true` 或被删除（`os.ErrNotExist`）时均 Fail-Closed（0 次外部调用）。
  - `internal/adapter/inbound/cli/sync_cli_test.go`：
    - `TestSyncCLIDecisionTableExitCodesAndRedactedJSON`：验证 `cli.Run` 与 `Runner.Run` 双入口：`--target pricing --scope agy-1234567890ab` 与 `--background --force` 返回退码 `2` 且 `--json` 输出 `{"ok":false,"errorCode":"invalid_args","error":"..."}`；`AGENT_HUD_OFFLINE=1 sync --force --json` 退 `0` 且 `offline:true`；`--target all` 缺 `agy` 时 `quota.status="skipped", reason="agy_not_installed"`；显式 `--target quota` 失败退 `1`；JSON 输出零明文邮箱/原始 stderr/完整哈希/未脱敏 `agy-<12hex>`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/app ./internal/adapter/inbound/cli -run "TestPricingFetcher|TestSyncAgy|TestSyncCLIDecisionTable"`
  预期：编译/断言失败（pricing/sync 适配器、`SyncService` 与 `sync` 子命令尚未实现）。

- [x] **步骤 3：最小实现**
  - 实现 `adapter/outbound/pricing/{catalog_store.go,fetcher.go}`（`io.LimitReader(body, 16<<20+1)` 精确检测超限、完整 JSON 校验、`CheckRedirect` 仅放行白名单 HTTPS 域名且 `<= 3` 跳）。
  - 实现 `adapter/outbound/sync/{state_store.go,agy_fetcher.go,bg_trigger.go,proc_unix.go,proc_windows.go}`：
    - `agy_fetcher.go`：执行前创建 `<cacheDir>/sync-state/.stub-*` 放无操作 `open`/`xdg-open` 桩与 `BROWSER=false`、`AGY_CLI_DISABLE_AUTO_UPDATE=true`，前后 5s `agy login --status` 提取邮箱规范化 SHA-256 前 12 位核验，stdout 上限 `256 KiB` / stderr 上限 `16 KiB`（永不回显），总预算 `45s`；
    - `proc_unix.go`（`Setsid: true` + 独立 goroutine 异步 `go cmd.Wait()` 回收子进程防僵尸）与 `proc_windows.go`（`CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP`）。
  - 实现 `internal/app/sync_service.go` 严格按决策表优先级（参数校验 → 离线/配置异常 Fail-Closed → 目标筛选 → 分项开关 → 工具检查 → `*.flock` 单飞 → 锁内重读原配置源策略复核 → 锁内认证前冷却检查 `quota-<scope>.json` / `quota-agy-last.json` → 外部同步 → 更新 `quota-agy-last.json` 与 `quota-<scope>.json`）；在 `cli/sync.go` 与 `cli/root.go` 完成双入口注册。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/pricing ./internal/adapter/outbound/sync ./internal/app ./internal/adapter/inbound/cli -run "TestPricingFetcher|TestSyncAgy|TestSyncCLIDecisionTable" && go vet ./...`
  预期：全部通过，零竞态。

- [x] **步骤 5：提交**
  `git commit -m "feat(T06): add pricing catalog fetcher, flock-guarded agy sync adapter, SyncService, and agent-hud sync CLI"`

红转绿记录：TestPricingFetcherMergesSourcesEnforces16MiBPlusOneAndAllowlistedRedirects / TestAgyQuotaFetcherPrePostAuthAndRedaction / TestSyncAgyMixedConcurrentBothLockOrdersInvokeExactly2Auth1Usage / TestSyncAgyAuthFailuresBackoffAndExplicitConfigDeletedFailClosed / TestSyncCLIDecisionTableExitCodesAndRedactedJSON | 红：pricing/sync 适配器与 SyncService/CLI 尚未实现（初版 OpenRouter 别名曾放大模型数，已改按 canonical 模型计数修复） | 绿：T06 提交（17 passed across 5 packages，Windows CGO_ENABLED=0 交叉编译、AST 边界与 go vet 全通过）

---

### 任务 7：Transcript Cursor v3（定界扫描/五重锚点/`SourceGen`、四端 10 维与 Claude/Codex/Agy 速度 + 脱敏 Fixture）

**交付与验证**：升级 `transcript` 采集器至 `SchemaVersion=3`：引入扫描起始定界 `scanEnd` + `scanEndTailAnchor` + `io.LimitReader` 严格防中途缩容重写，显式区分 `incremental`（五重锚点复验、绝不推进 `SourceGen`）与 `full_rebuild`（从字节 0 重建并 `SourceGen++`）候选；落地四端 10 维双桶 `ModelUsage`（解析期固化分类，Codex 扣缓存输入、四端不双算思考输出）、Claude 首个有效内容块/共享 ID 别名桥接/迟到块差量/`cost-state`/诚实 `estimated` TTFT、Codex `session_meta.id == tid`/`ordinal` 过滤复制历史/`thread_token_usage` 权威仲裁/`Union(gen)\Union(tool)` 集合差时长，以及 Agy `PLANNER_RESPONSE.step_index` 与全完整 `\n` 行覆盖证明 `TranscriptComplete`；落地 5 宿主脱敏回归 Fixture 集；覆盖 ADDED Requirements `#8` 与 `#10` 文件源核心 Scenario。

**文件**：
- 创建：`internal/adapter/outbound/collector/transcript/anchor.go`、`internal/adapter/outbound/collector/transcript/claude_speed.go`、`internal/adapter/outbound/collector/transcript/codex_speed.go`、`internal/adapter/outbound/collector/transcript/phase2_transcript_test.go`、`internal/adapter/outbound/collector/transcript/testdata/{claude_blocks.jsonl,codex_rollout_hybrid.jsonl,agy_planner_steps.jsonl,agy_byom_appended.jsonl}`
- 修改：`internal/adapter/outbound/collector/transcript/{cursor.go,collector.go,codex_rollout.go,agy.go}`、`internal/adapter/outbound/collector/transcript/v2_transcript_test.go`（迁移断言至 `SchemaVersion=3`）
- 测试：`internal/adapter/outbound/collector/transcript/phase2_transcript_test.go`、`internal/adapter/outbound/collector/transcript/v2_transcript_test.go`

**接口**：
- 消费：`hud.{ModelTokenUsage, TokenPricingVector, SpeedInfo, ComputeSpeedSummary}`（T01）、`cache.FileCache` 14d 保留（T03）
- 产出：
  - `transcript.CursorState`（`SchemaVersion=3`, `SourceGen uint64`, `FirstLineSHA256`, `Prefix4KSHA256`, `TailWindowSHA256`, `ModelUsage map[string]hud.ModelTokenUsage`, `ClaudeCostState`, `SpeedSamples`, `AgyStepResponses`）
  - `transcript.ScanCandidate{Kind string, BaseSourceGen uint64, BaseOffset int64, BaseTailAnchor string, ScanEnd int64, ScanEndTailAnchor string, ProbeOffset int64, ProbeHeadAnchor, ProbeTailAnchor string, TranscriptComplete bool, Cursor CursorState}`
  - `transcript.Collector.WithCache(store port.CacheStore) *Collector`（支持为单次 `PrepareRender`/`Inspect` 注入 `StagingCacheStore`/`ReadOnlyCacheStore` 且复用 `subCache`/`rolloutPaths`）
  - `transcript.Collector.CommitCandidate(path string, cand ScanCandidate) (CursorState, bool, error)`（执行锁内五重校验与 `SourceGen` 单调提交）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/collector/transcript/phase2_transcript_test.go` 直接映射 Scenario：
    - `TestTranscriptV3BoundedScanRejectsMidScanShrinkAndStaleIncrementalCandidates`：
      - ① `1000B→2000B` 正常增量保持 `SourceGen=1`；
      - ② `disk=8192B`，文件增至 `102400B`，探测 P 读完首块 64 KiB 时（借测试钩子）宿主原地缩容重写为 `81920B`（第 9 行含 `MODEL_ALPHA_BYOM`）后 P 继续读至 EOF → 凭 `scanEnd=102400B` 提前 EOF 及 `scanEndTailAnchor` 变化立即废弃混合扫描并重扫，最终检出精确 `6560` tokens、`SawBYOM=true`、`SourceGen=2`；
      - ③ `disk=6000B`，旧探测 P 复用 `6000B` 暂停，Q 推进 `12000B`，文件截断至 `5000B` 重追加至 `9000B` 后 P 提交 → 凭 `baseTailAnchor` 拒收；
      - ④ `disk=6000B`，P 读 `12000B` 后文件实时覆写不同内容至 `12000B` → 凭 `probeTailAnchor` 拒收；
      - ⑤ 磁盘末完整 `\n` 偏移大于已扫描 `probeOffset` 时 `TranscriptComplete == false`。
    - `TestTranscriptV3ClaudeAliasBridgingAndCodexUnionDiffAndFullEqualsIncremental`：
      - Claude：`api-request(10000)` + 块 0 空元数据 + 块 1 `thinking(14000, thinkingDurationMs=2500)` 仅带 `requestRef` + 块 2 共享 `requestRef` 补 `message.id` `text(19000, output=750)` → 别名归并零双算、反推 TTFT 标 `estimated`、兼容 22k 无 ID 旧日志；
      - Codex：`session_meta.id == tid`、`ordinal` 过滤复制历史、`token_count` 与 `token_usage_record(thread_token_usage)` 双序等价且扣除 `cached_input_tokens`、并行 2 工具 10s + 重叠 `Reasoning`/`AgentMessage` 按 `duration(Union(gen)\Union(tool))` 计算；
      - 全部样例验证“一次全量扫描”与“逐行增量扫描”的 `ModelUsage` 与 `SpeedInfo` 100% 等价。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/collector/transcript -run "TestTranscriptV3"`
  预期：编译/断言失败（Cursor v3 定界扫描、五重校验、Claude 别名桥接与 Codex 集合差尚未实现）。

- [x] **步骤 3：最小实现**
  - 实现 `anchor.go`（`computeHeadAnchors`, `computeTailWindowAnchor`, `verifyFiveWayIncremental`, `verifyFullRebuild`），以 `io.LimitReader(f, scanEnd-startOffset)` 严格定界读取并在遭遇提前 EOF 或锚点偏离时废弃混合结果。
  - 实现 `claude_speed.go`（首个有效内容块、共享非空 ID 别名桥接、迟到块 `(deltaOut, deltaDenomMs)` 修正、`cost-state` 解析、10 维双桶累计）与 `codex_speed.go`（`session_meta.id` 校验、`ordinal`/`LineOrdinal`、`thread_token_usage` + `response_id` 权威核销、区间合并与集合差、扣缓存输入）。
  - 更新 `agy.go` 与 `cursor.go` / `collector.go`：解析 `PLANNER_RESPONSE.step_index`、10 维 `ModelUsage`、检测核验时刻磁盘最末完整 `\n` 行结束偏移置 `TranscriptComplete`，添加 `WithCache` 视图方法。
  - 添加脱敏回归 fixture 文件至 `testdata/`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/collector/transcript -run "TestTranscriptV3|TestTranscriptCursorV1AutoRebuilds|TestAgyTranscript|TestClaudeTranscript|TestCodexRollout" && go vet ./...`
  预期：全部通过（含已迁移至 `SchemaVersion=3` 的 `v2_transcript_test.go`），零竞态。

- [x] **步骤 5：提交**
  `git commit -m "feat(T07): upgrade transcript cursor to v3 with bounded-scan anchors, SourceGen, 10-dim tokens, and Claude/Codex/Agy speed"`

红转绿记录：TestTranscriptV3BoundedScanRejectsMidScanShrinkAndStaleIncrementalCandidates / TestTranscriptV3ClaudeAliasBridgingAndCodexUnionDiffAndFullEqualsIncremental | 红：Cursor v3 定界扫描（ScanToCandidate/CommitCandidate/WithMidScanHook/LoadCachedCursor）与五重锚点校验尚未实现 | 绿：T07 提交（14 passed in transcript with -race，含 v2_transcript_test 迁移至 SchemaVersion=3 及 22k 旧日志兼容，go vet 零告警）

---

### 任务 8：Agy 官方 Hook 步区间匹配与 Pi TS/IPC/Normalizer 全面对齐

**交付与验证**：扩展 Agy 官方 `PreInvocation`/`PostInvocation` Hook 解析（`invocationNum`、`initialNumSteps`、可选 `stepIdx`、`error`）及可选扩展接口 `port.InvocationMatchHookStore.CommitMatchedInvocations`（初值 `-1` 保护调用 `0`，步区间 `[S_k, S_{k+1})` + 开放上界时间护栏 `[StartedAtMs-1000, EndedAtMs+5000]`，锁内严格先按升序核销本批再按 `latestObservedInvNum - 32` 封闭永久缺口）；全面升级 Pi TS 扩展与 Go Daemon IPC/Normalizer（`hasTurnStart` 显式标志、`partial.usage.output` 水位推进 vs 显式 `estimated` 字符估算、`refreshUsageFromBranch` 逐条消息 `>200k` 分类、`stateRevision` + `recentAncestorIds` + 正/反向完整分支祖先证明 `{baseLeafFoundAtDepth, baseLeafPrefixHash, branchScanComplete, targetIsBaseAncestor, reverseScanComplete}`、IPC 仅白名单透传 `offline`/`gatewayHost`）；覆盖 ADDED Requirements `#8`（Agy 70 轮批处理 2–66 & Pi 实测 TTFT/速率）与 `#10`（Pi 64/65/80/1000 节点前进、旧祖先回退、真分叉与并发兄弟分支）Scenario。

**文件**：
- 修改：`internal/app/hook_service.go`、`internal/adapter/outbound/storage/cache/hook_store.go`、`adapters/pi/state.ts`、`adapters/pi/extension.ts`、`adapters/pi/client.ts`、`internal/adapter/inbound/daemon/protocol.go`、`internal/adapter/inbound/daemon/server.go`、`internal/adapter/outbound/host/pi/normalizer.go`
- 创建：`internal/adapter/outbound/storage/cache/hook_invocation_match_test.go`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`、`internal/adapter/outbound/host/pi/phase2_normalizer_test.go`
- 测试：`internal/adapter/outbound/storage/cache/hook_invocation_match_test.go`、`internal/app/hook_service_test.go`、`internal/adapter/outbound/host/pi/phase2_normalizer_test.go`、`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`

**接口**：
- 消费：`port.InvocationMatchHookStore`、`hud.{ModelTokenUsage, SpeedInfo}`（T01）、`transcript.CursorState` Agy `step_index`（T07）
- 产出：
  - `app.HookService` 解析 Agy `invocationNum`/`initialNumSteps`/`stepIdx`
  - `cache.HookEventStore.CommitMatchedInvocations(hostID, sessionID string, candidates []port.InvocationMatchCandidate, latestObservedInvNum int, now time.Time) (port.HookSessionState, error)`
  - `daemon.{HelloResponse, RenderResponse}` 新增 `SessionStateRevision uint64`、`SessionSourceGen uint64`、`SessionLeafEntryID string`；`daemon.Request` 允许白名单 `Offline *bool`、`GatewayHost string`（IPC `ConfigPath` 显式标记 `IsCLIExplicitConfig = false`）
  - `adapters/pi/state.ts` 产出 `speed`、`model_usage`（`normal`/`long_context`）、`branch_proof`（`{baseStateRevision, baseLeafEntryId, leafEntryId, branchDepth, branchPathHash, recentAncestorIds, baseLeafFoundAtDepth, baseLeafPrefixHash, branchScanComplete, targetIsBaseAncestor, reverseScanComplete}`）
  - `host/pi.Normalizer` 解析上述扩展字段并向后兼容旧 `usage.speed_tok_sec`

- [x] **步骤 1：写失败测试**
  - `internal/adapter/outbound/storage/cache/hook_invocation_match_test.go` 直接映射 Agy Scenario：
    - `TestHookStoreCommitMatchedInvocationsBatch2To66ProtectsZeroAndSealsPermanentGap`：70 轮会话含 `invocationNum=0` 已结算、调用 1 永久丢失，分别测试逐次提交与**单批同时提交调用 2–66**（65 条）后重放调用 1 与早期已结算调用 → 两种方式均精准累计 66 条（不跳过 2–34）、随后封闭调用 1 永久缺口使乱序集合 `<= 64`、迟到调用 1 与重放零重复累加；开放上界时间护栏 `[StartedAtMs-1000, EndedAtMs+5000]` 拒绝歧义样本与子代理步。
  - `adapters/pi/__tests__/phase2_telemetry_branch.test.ts` 直接映射 Pi Scenarios：
    - `turn_start(10000)` → 空 `thinking_start` → 非空 `thinking_delta(10800)` → `text_delta(11800)` → `message_end(16800, output=600)` → 实测 `ttftMs=800 (measured)`、`100 tok/s (measured)`；流式无 `partial.usage.output` 推进时标 `estimated`；
    - `refreshUsageFromBranch(ctx)` 逐条消息按 `prompt > 200000` 归入 `long_context` 桶、上限 32 模型/<64 KiB；
    - 跨越 64/65/80/1000 节点同分支前进时产出 `baseLeafFoundAtDepth == baseDepth && baseLeafPrefixHash == baseHash && branchScanComplete == true`；回退旧祖先（`R→A→B` 回 `R→A`）通过反向 `getBranch(baseLeafEntryId)` 产出 `targetIsBaseAncestor == true && reverseScanComplete == true`；真分叉（`R→C`）产出 `baseLeafFoundAtDepth == -1 && targetIsBaseAncestor == false && reverseScanComplete == true`；监听 `session_start`/`session_tree` 维护 `sessionGeneration`。
  - `internal/adapter/outbound/host/pi/phase2_normalizer_test.go`：验证 Go Normalizer 完整解析 Pi 新载荷（含 `branch_proof`、`model_usage`、`speed`、`gatewayHost`）并兼容旧 `usage.speed_tok_sec`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/host/pi -run "TestHookStoreCommitMatchedInvocations|TestPiNormalizerPhase2" && node --test adapters/pi/__tests__/phase2_telemetry_branch.test.ts`
  预期：编译/断言失败（`CommitMatchedInvocations`、Pi 分支证明与新载荷解析尚未实现）。

- [x] **步骤 3：最小实现**
  - 更新 `internal/app/hook_service.go` 解析 Agy `invocationNum`/`initialNumSteps`/`stepIdx` 并记录调用起止时间窗口与 `InitialNumSteps`。
  - 在 `internal/adapter/outbound/storage/cache/hook_store.go` 实现 `CommitMatchedInvocations`（新会话 `MatchedHighWatermark = -1`，锁内先将候选按 `invocationNum` 升序逐条匹配并连续推进水位，全部处理完后再用 `latestObservedInvNum - 32` 封永久缺口并清理 `<= MatchedHighWatermark`）。
  - 更新 `adapters/pi/{state.ts,extension.ts,client.ts}`、`internal/adapter/inbound/daemon/{protocol.go,server.go}` 与 `internal/adapter/outbound/host/pi/normalizer.go` 完成全部速度、逐条消息 200k 分类、正/反向分支祖先证明与白名单 IPC 透传（同步验证 `pi_embed.go` 资产同步）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/storage/cache ./internal/app ./internal/adapter/outbound/host/pi ./internal/adapter/inbound/daemon -run "TestHookStoreCommitMatchedInvocations|TestHookService|TestPiNormalizerPhase2" && node --test adapters/pi/__tests__/*.test.ts && go vet ./...`
  预期：Go 与 Node 测试全部通过，`go vet` 零告警。

- [x] **步骤 5：提交**
  `git commit -m "feat(T08): add Agy invocation-range hook matching and Pi branch-proof speed/usage IPC alignment"`

红转绿记录：TestHookStoreCommitMatchedInvocationsBatch2To66ProtectsZeroAndSealsPermanentGap / TestPiNormalizerPhase2SpeedModelUsageBranchProofAndLegacyFallback / phase2_telemetry_branch.test.ts | 红：CommitMatchedInvocations、hud.MatchAgyInvocationSteps、PiBranchProof 及 Pi TS 速度/分支证明尚未实现 | 绿：T08 提交（7 passed across 6 Go packages 含 PiEmbed 与 AST 边界检查，18/18 Node 测试全通过，go vet 零告警）

---

### 任务 9：`CostResolver`、共享只读遥测评估 `EvaluateTelemetryReadOnly` 与 `speed`/`cost` 排版

**交付与验证**：实现严格只依赖 `port` 的 `app.CostResolver`（10 维增量锁定防目录更新静默回算、Pi 规则 ③ 严格先于规则 ④ 裁决、解耦 `contextWindow` 优先级裁决、`cost.source` 三态智能裁决、因果 `PrevCommitID` Outbox 生成与前缀幂等提交）；提取 `RenderService` 与 `InspectService` 复用的共享只读评估函数 `app.EvaluateTelemetryReadOnly`；更新 `layout.{renderSpeed, renderCost}`（宽屏合显 / `rc.narrow || rc.compact` 仅显速率、`~` 估算前缀）及 `PreviewService` 示例数据、`cloneCanonicalState`/`cloneSessionSnapshot`/`mergeCollectorResult`。

**文件**：
- 创建：`internal/app/cost_resolver.go`、`internal/app/cost_resolver_test.go`、`internal/app/telemetry_eval.go`
- 修改：`internal/domain/layout/segments.go`（`renderSpeed`, `renderCost`）、`internal/domain/layout/builder_test.go`、`internal/app/preview_service.go`（`sampleState`）、`internal/app/render_service.go`（`cloneCanonicalState` / `mergeCollectorResult`）
- 测试：`internal/app/cost_resolver_test.go`、`internal/domain/layout/builder_test.go`

**接口**：
- 消费：`pricing.{LookupPrice, ResolveContextWindow}` & `hud.{ComputeSpeedSummary, ProjectQuotaBucket}`（T01）、`config.{PricingSpec, CostSpec}`（T02）、`port.ArbitratedQuotaSnapshotStore`（T04）、`port.{CostStateStore, VersionedLedgerStore}`（T05）、`transcript.ScanCandidate`（T07）、Pi `branch_proof` & `port.InvocationMatchHookStore`（T08）
- 产出：
  - `app.NewCostResolver(catalogStore port.PricingCatalogStore, costState port.CostStateStore, ledger port.LedgerStore) *app.CostResolver`
  - `(r *CostResolver) EvaluateReadOnly(state *hud.CanonicalState, prof config.Profile, now time.Time) CostEvalCandidate`
  - `(r *CostResolver) CommitCandidate(cand CostEvalCandidate, now time.Time) (todayUSD, weekUSD float64, err error)`
  - `app.EvaluateTelemetryReadOnly(state *hud.CanonicalState, prof config.Profile, deps TelemetryReadOnlyDeps, now time.Time) TelemetryEvalResult`
  - `layout.renderSpeed`（宽屏 `68 tok/s · TTFT 1.2s · avg 54`、ASCII ` . `、估算 `~`、省略不可用 TTFT、`SampleCount >= 2` 才显均速、窄/紧凑仅显速率）与 `layout.renderCost`（`Estimated==true` 前缀 `~`）

- [x] **步骤 1：写失败测试**
  - `internal/app/cost_resolver_test.go` 直接映射 Scenario：
    - `TestCostResolverAntiRetroactiveDecoupledWindowAndPiAncestryRules`：
      - 历史已定价请求在 24h 目录价格变化后，新增量仅按新目录定价，历史锁价不动；
      - 仅配 `overrides["gpt-5.4"].contextWindow = 400000` + `channelMultipliers["relay"] = 0.5` → 窗口 400k（`LimitSource="override"`，且 `PctSource != "host"` 时重算 `UsedPct`），费用仍乘 `0.5`；
      - Pi 前进 64/65/80/1000 节点 → `StateRevision++`、`SourceGen` 严格不变；回退旧祖先（`targetIsBaseAncestor=true`）或 `reverseScanComplete=false` 或 `baseStateRevision < disk.StateRevision` → 按规则 ③ 拒收；仅真实分叉（规则 ④）递增 `SourceGen++` 并授权账本调整；
      - Outbox 已落 `c1` 后重放 `[c1, c2]` → 幂等跳过 `c1` 顺序应用 `c2`（`D1=$1.25, D2=$0.25`）。
  - `internal/domain/layout/builder_test.go` 新增 `TestRenderSpeedWideCompactASCIIAndEstimatedCostPrefix`：验证宽屏合显（Unicode ` · ` 与 ASCII ` . `）、无 TTFT（Agy）省略 TTFT、`SampleCount < 2` 省略 `avg`、`rc.narrow || rc.compact` 仅显速率、估算速率/费用带 `~` 前缀，且不改变未激活 `speed` 的既有预设行编排。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app ./internal/domain/layout -run "TestCostResolverAntiRetroactive|TestRenderSpeedWideCompact"`
  预期：编译/断言失败（`CostResolver`、`EvaluateTelemetryReadOnly` 尚未实现，且 `renderSpeed`/`renderCost` 仍为旧实现）。

- [x] **步骤 3：最小实现**
  - 实现 `internal/app/cost_resolver.go` 与 `internal/app/telemetry_eval.go`（零 `adapter`/`paths` 导入，严守 `internal/arch_test.go`）；完整更新 `cloneCanonicalState`、`mergeCollectorResult` 与 `preview_service.go` `sampleState`。
  - 更新 `internal/domain/layout/segments.go` `renderSpeed` 与 `renderCost`（保持既有预设行不动）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/domain/layout ./internal -run "TestCostResolverAntiRetroactive|TestRenderSpeedWideCompact|TestASTArchitectureBoundaries" && go vet ./...`
  预期：全部通过，零架构违规。

- [x] **步骤 5：提交**
  `git commit -m "feat(T09): add CostResolver, shared read-only telemetry evaluator, and speed/cost layout rendering"`

红转绿记录：TestCostResolverAntiRetroactiveDecoupledWindowAndPiAncestryRules / TestRenderSpeedWideCompactASCIIAndEstimatedCostPrefix | 红：CostResolver、EvaluateTelemetryReadOnly 尚未实现，renderSpeed/renderCost 尚未支持宽屏合显/估算前缀 | 绿：T09 提交（7 passed across 3 packages 含 TestASTArchitectureBoundaries 与 -race，go vet 零告警）

---

### 任务 10：`RenderService` 与 `SWRCoordinator` 全集成（暂存隔离、零盘降级、BYOM 全行门禁与单飞穿透）

**交付与验证**：打通渲染热路径全链路集成：`PrepareRender` 向全部采集器与 `CustomSegmentRunner` 注入单一请求级 `StagingCacheStore`（禁止写盘与 `.last-prune`，未缓存 custom shell 仅获胜后后台刷新，Stale 后台刷新延迟至 `Commit()`）；`RenderFallback` 仅读 stdin + 原子 `lastKnownProfile`（100% 零磁盘 IO）；接入 `AsyncCommitQueue`（独立服务生命周期 `ctx`，不跨 `UTCDay`/`ConfigSeq`/`SourceGen` 合并）；接入 Fail-Closed `EffectiveNetworkPolicy`、布局无关且覆盖全部完整行的 Agy `!SawBYOM` 门禁、条件 transcript 触发（含 Codex 有效 thread ID）、配额 v2 全非隔离投影、`computeNextActivityExpiry` 纳入 `InFlightStartMs + 300_000` 以及 `SWRCoordinator` 持至退出的 `activeProbe` 前台单飞增量穿透；覆盖 MODIFIED Requirements「可见模块前置裁剪与增量缓存复用」「跨端配额快照共享与日费用账本并发安全」与 `PrepareRender`/`RenderFallback` 隔离核心。

**文件**：
- 创建：`internal/app/async_commit_queue.go`、`internal/app/phase2_render_integration_test.go`
- 修改：`internal/app/render_service.go`、`internal/app/swr_coordinator.go`、`internal/adapter/outbound/collector/custom/collector.go`、`internal/app/v2_review_concurrency_test.go`（迁移 `daily-cost-v2.json` 与 `quota-snapshot-v2-provider-anthropic.json.lock`）、`internal/app/codex_quota_and_ledger_test.go`（迁移 `daily-cost-v2.json`）、`internal/app/v2_render_activity_quota_test.go`（为 Agy 订阅用例补齐非 BYOM transcript 证明并验证布局无关门禁）
- 测试：`internal/app/phase2_render_integration_test.go`、`internal/app/v2_review_concurrency_test.go`、`internal/app/codex_quota_and_ledger_test.go`、`internal/app/v2_render_activity_quota_test.go`

**接口**：
- 消费：`config.ResolveEffectiveNetworkPolicy`（T02）、`cache.StagingCacheStore`（T03）、`port.ArbitratedQuotaSnapshotStore`（T04）、`port.BackgroundSyncTrigger`（T06）、`transcript.TranscriptComplete`（T07）、`app.{CostResolver, EvaluateTelemetryReadOnly}`（T09）
- 产出：
  - `app.NewAsyncCommitQueue(ctx context.Context, capacity int) *app.AsyncCommitQueue`（实现 `port.AsyncCommitQueue` 与 `port.Flusher`）
  - `custom.Runner.RunCacheOnly(cwd string, specs map[string]config.CustomSegmentSpec, activeSet map[string]struct{}, store port.CacheStore) (results map[string]string, missed []string)`
  - `app.SWRCoordinator.CollectWithOptions(ctx context.Context, col port.Collector, input hud.CanonicalState, opts SWRCollectOptions) (hud.CanonicalState, func(), bool)`（返回可选 deferred bg-refresh 回调供 `PreparedRender.Commit()` 调用，`activeProbe` 持至退出，文件变化且 `colCtx >= 25ms` 单飞前台穿透并补读落后等待者）
  - `app.RenderService` 新增注入方法：`SetCostResolver`、`SetSyncTrigger`、`SetCommitQueue`、`SetStagingFactory`；`PrepareRender` 零磁盘副作用、`RenderFallback` 零磁盘读

- [x] **步骤 1：写失败测试**
  - `internal/app/phase2_render_integration_test.go` 直接映射 Scenarios：
    - `TestPrepareRenderStagingZeroDiskAndDisklessRenderFallback`：真实 `FileCache + Transcript + CustomSegmentRunner + 慢采集器` 触发 `PrepareRender` 超时放弃 → 超时前后磁盘文件与字节级零变化、零 `.last-prune`、未缓存 custom shell 执行 `0` 次、Stale 后台刷新 `0` 次；冷缓存（无配置文件）调用 `RenderFallback` → 零配置读盘/零快照读盘/零锁 IO 且 `< 5ms` 返回合法帧。
    - `TestConditionalTranscriptPruneHiddenQuotaBYOMFullLineGateAndSWRSingleflight`：
      - 场景 A：窄屏已知官方直连 Claude（无覆写/无未知模型/已报确定费用、`RequiredBy()` 未命中）→ `transcript` 调用 `0` 次；
      - 场景 B：① Agy 布局仅激活 `model`（`quota` 隐藏），stdin 含账号、`plan_tier=PRO` 与旧内联桶而 transcript 含 `MODEL_*_BYOM` → 检出 BYOM 清桶、禁写具名订阅快照、禁触发 sync；② 扫至 `12000B` 得 `SawBYOM=false` 后提交前宿主追加完整 `MODEL_ALPHA_BYOM` 行至 `13000B` → 检出未覆盖完整行补读捕获 BYOM（或超时禁写禁同步）；③ 无有效 transcript 证明禁写禁同步；
      - 场景 C：Codex MCP 连续追加 rollout 与后台刷新并发到达 → `activeProbe` 单飞无双协程并发读、落后等待者补读增量、`computeNextActivityExpiry` 返回 `InFlightStartMs + 300_000`。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/app -run "TestPrepareRenderStagingZeroDisk|TestConditionalTranscriptPruneHiddenQuota"`
  预期：编译/断言失败（当前 `PrepareRender` 直接写 `FileCache` 且触发 Stale bg 刷新，`RenderFallback` 调 `RenderWithMeta` 读配置，隐藏 `quota` 时跳过 Agy BYOM 核验）。

- [x] **步骤 3：最小实现**
  - 实现 `internal/app/async_commit_queue.go`（有界非阻塞 `Enqueue`，维护独立服务 `ctx`，`FlushContext` 在预算内排空）。
  - 升级 `internal/adapter/outbound/collector/custom/collector.go` 支持 `RunCacheOnly` 与 `RefreshBackground`。
  - 升级 `internal/app/swr_coordinator.go` 记录 `resolvedFilePath`，保持 `activeProbe` 至探测协程真正退出，支持 `fileChanged && colCtx >= 25ms` 单飞前台穿透及落后等待者补读，并将 `PrepareRender` 下的 Stale 刷新延迟至返回的 deferred 回调。
  - 升级 `internal/app/render_service.go` 整合 `StagingCacheStore`、原子 `lastKnownProfile` 无盘 `RenderFallback`、Fail-Closed `EffectiveNetworkPolicy`、条件 transcript 与布局无关全完整行 Agy BYOM 门禁、配额 v2 投影、`CostResolver`、`InFlightStartMs + 300_000` 过期与非阻塞 `BackgroundSyncTrigger`。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/app ./internal/adapter/outbound/collector/custom -run "TestPrepareRenderStagingZeroDisk|TestConditionalTranscriptPruneHiddenQuota|TestReview|TestCodexFullSnapshot|TestQuotaFourHostMatrix|TestCustom" && go vet ./...`
  预期：全部通过（含已迁移的 3 份 `internal/app` 既有回归测试），零竞态。

- [x] **步骤 5：提交**
  `git commit -m "feat(T10): integrate staging PrepareRender, diskless RenderFallback, Agy BYOM full-line gate, and SWR penetration"`

红转绿记录：TestPrepareRenderStagingZeroDiskAndDisklessRenderFallback / TestConditionalTranscriptPruneHiddenQuotaBYOMFullLineGateAndSWRSingleflight | 红：SetCostResolver/SetStagingFactory/SetSyncTrigger/SWRCoordinator.CollectWithOptions 尚未实现，PrepareRender 尚无暂存隔离与隐藏 quota 下 Agy BYOM 全行门禁 | 绿：T10 提交（19 passed across 3 packages 含全部 3 份已迁移 app 回归测试与 TestASTArchitectureBoundaries，go vet 零告警）

---

### 任务 11：MCP 严格分线程原子获胜门、统一 450ms 关闭协调、真只读脱敏 `InspectService` 与 CLI 总装

**交付与验证**：加固 `mcp/server.go` 在调用 `cancel()` 前原子复核 `ctx.Err()==nil && !s.closing.Load() && s.nowFn().Before(absDeadline)` 与分线程单调序号 `reqSeq > frames[threadKey].seq` 且 `Commit()` 仅做非阻塞内存更新与入队（`< 1ms`）；抽离 MCP 与 Daemon 共用的 450ms 关闭协调器（SWR `<= 50ms` → 队列/快照 `<= 150ms` → 固定预留 `>= 150ms` 给无锁 `CostLedger.FlushWithContext`）；升级 `InspectService`、`tui/inspect.go` 与 `FormatInspectPlain`（注入 `ReadOnlyCacheStore` 零写盘、复用 `app.EvaluateTelemetryReadOnly`、经 `RedactExternalDTO` 全字段脱敏含 `agy-<12hex>`、展示 `SpeedInfo`/`CostInfo` 来源与更新后的 `inspect.quota.note`）；在 `cli/root.go` 完成 `buildRenderPipeline`（长驻/短进程双分支）与 `NewDefaultRunner` 全量装配；覆盖 MODIFIED Requirements「并发隔离、延迟提交与非阻塞退出」「渲染会话快照持久化与溢出详情检查弹窗」。

**文件**：
- 创建：`internal/app/shutdown_coordinator.go`、`internal/app/inspect_redact.go`、`internal/app/inspect_phase2_test.go`、`internal/adapter/inbound/mcp/phase2_winning_gate_test.go`
- 修改：`internal/adapter/inbound/mcp/server.go`、`internal/adapter/inbound/daemon/server.go`、`internal/app/inspect_service.go`、`internal/adapter/inbound/tui/inspect.go`、`internal/adapter/inbound/cli/root.go`、`internal/adapter/inbound/mcp/deadline_isolation_test.go`（迁移锁路径至 `daily-cost-v2.json.lock` 并验证 Outbox 持久化）、`internal/adapter/inbound/daemon/server_test.go`（迁移持久化断言至 `daily-cost-v2.json`）
- 测试：`internal/adapter/inbound/mcp/phase2_winning_gate_test.go`、`internal/adapter/inbound/mcp/deadline_isolation_test.go`、`internal/adapter/inbound/daemon/server_test.go`、`internal/app/inspect_phase2_test.go`、`internal/adapter/inbound/tui/inspect_test.go`

**接口**：
- 消费：`cache.ReadOnlyCacheStore`（T03）、`cache.CostLedger.FlushWithContext`（T05）、`app.{SyncService, CostResolver, EvaluateTelemetryReadOnly, RenderService, SWRCoordinator, AsyncCommitQueue}`（T06, T09, T10）
- 产出：
  - `app.RunShutdownCoordinator(totalBudget time.Duration, stopSWR, drainQueues, flushLedger port.Flusher, nowFn func() time.Time)`（450ms 总预算：50ms SWR → 150ms 队列/快照 → 固定预留 ≥150ms 账本）
  - `mcp.Server`（严格 `Before(absDeadline)` 分线程原子获胜门 + 非阻塞 `Commit()`）
  - `app.RedactExternalDTO`（覆盖 `ListSessions`、`InspectReport`、`ModelUsage` 展示副本及错误字符串，保留内部计费原始键）
  - `cli.buildRenderPipeline`（长驻/短进程双分支注入 `PricingCatalogStore`、`CostStateStore`、`CostResolver`、`BackgroundSyncTrigger`、`AsyncCommitQueue`、`StagingCacheStore` 工厂）与 `cli.NewDefaultRunner`（`InspectService` 注入 `ReadOnlyCacheStore` 补采采集器、`SyncService` 注入）

- [x] **步骤 1：写失败测试**
  - `internal/adapter/inbound/mcp/phase2_winning_gate_test.go` 直接映射 MODIFIED 1 Scenario：
    - `TestMCPWinningGateRejectsExactDeadlineAndDualFullLockStillExitsUnder500ms`：
      - 场景 ①：仅 `daily-cost-v2` 持外部锁（`cost-state` 可写）vs 两者同时持续持锁至超 EOF 预算 → 获胜响应均 `<= 250ms`，单锁时 Outbox 落盘重启后无损重放，双满锁 EOF 仍在 `<= 500ms` 内干净退出；
      - 场景 ③：可控时钟推进至 `now == absDeadline` 时结果就绪 → 严格拒收、不更新帧、不调用 `Commit()`；并发两线程互不干扰且同线程旧序号绝不覆盖新序号。
  - `internal/app/inspect_phase2_test.go` 直接映射 MODIFIED 5 Scenario：
    - `TestInspectZeroDiskWritesParityWithRenderAndZeroSensitiveLeakage`：构造含故意注入邮箱 `user@corp.com`、`Bearer sk-secret123`、`sk-livekey999999` 与 `agy-0123456789ab` 的会话快照、新追加 transcript 与多会话列表 → 运行 `Inspect`、`ListSessions`、`FormatInspectPlain` 与 `tui.NewInspectModel`：
      - 断言磁盘缓存/游标文件与 `.last-prune` 字节级零修改；
      - 断言速度（含 `ttftMs`/`ttftProvenance`）与费用/来源与 `Render` 100% 一致；
      - 断言 `--plain` 与 TUI 均经 `Translator.T(loc, "inspect.quota.note")` 渲染配额说明（注入自定义 translator 校验无硬编码旧文案），且 JSON/`--plain`/TUI 全部输出不含明文邮箱、凭据、原始 `AccountEmailHash` 或未脱敏 `agy-0123456789ab`，同时内部计费模型键未因脱敏发生碰撞。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/inbound/mcp ./internal/app ./internal/adapter/inbound/tui -run "TestMCPWinningGate|TestInspectZeroDiskWrites"`
  预期：编译/断言失败（`mcp/server.go` 未在 `cancel()` 前检查 `now.Before(absDeadline)` 且未预留 150ms 账本配额，`InspectService` 补采会写游标缓存且未掩码 `agy-<12hex>`）。

- [x] **步骤 3：最小实现**
  - 实现 `internal/app/shutdown_coordinator.go` 并在 `mcp/server.go` 与 `daemon/server.go` 共用。
  - 改造 `internal/adapter/inbound/mcp/server.go` 在 `cancel()` 前原子锁内复核 `ctx.Err() == nil && !s.closing.Load() && s.nowFn().Before(absDeadline)` 与 `reqSeq > frames[threadKey].seq`，通过后仅非阻塞更新缓存帧并调用 `prep.Commit()`（仅入队 `AsyncCommitQueue`）。
  - 实现 `internal/app/inspect_redact.go` 并更新 `internal/app/inspect_service.go`、`internal/adapter/inbound/tui/inspect.go`（含 `FormatInspectPlain`）：注入 `ReadOnlyCacheStore`、复用 `app.EvaluateTelemetryReadOnly`、输出 `SpeedInfo`/`CostInfo` 来源与 `inspect.quota.note`、全字段 `RedactExternalDTO`。
  - 在 `internal/adapter/inbound/cli/root.go` 完成 `buildRenderPipeline`（长驻与短进程双分支）和 `NewDefaultRunner` 全依赖注入（`render` 传 `--config` 时置 `IsCLIExplicitConfig = true`）。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/inbound/mcp ./internal/adapter/inbound/daemon ./internal/app ./internal/adapter/inbound/tui ./internal/adapter/inbound/cli -run "TestMCPWinningGate|TestMCPHardDeadline|TestMCPEOFShutdown|TestDaemonZeroConnIdle|TestInspectZeroDiskWrites|TestInspect" && go vet ./...`
  预期：全部通过（含已迁移的 `mcp/deadline_isolation_test.go` 与 `daemon/server_test.go`），零竞态。

- [x] **步骤 5：提交**
  `git commit -m "feat(T11): enforce strict MCP deadline gate, unified 450ms shutdown, read-only redacted inspect, and CLI wiring"`

红转绿记录：`TestMCPWinningGateRejectsExactDeadlineAndDualFullLockStillExitsUnder500ms` / `TestInspectZeroDiskWritesParityWithRenderAndZeroSensitiveLeakage` | 红：缺少 `app.RunShutdownCoordinator`、`mcp.Options.QueueFlushers`、`jsonc.Store.VerifyCurrentFileHash`、`InspectService` 只读缓存/配置/定价注入与全字段脱敏及 `CostLedger` 内存模式过早 Ack Outbox | 绿：`feat(T11)`（25 passed in 6 packages + 44 passed in 4 touched packages under `-race` + `go vet ./...`）

---

### 任务 12：五语词典/README 同步、跨宿主随机排列不变量与全量架构门禁

**交付与验证**：同步更新五语 `locales/*.json`（含修订后的 `inspect.quota.note` 及新增速度/计费/同步词条，确保五语键 100% 一致）与五语 `README*.md`（修订旧版“绝对零网络”表述为“渲染热路径零同步网络，后台异步目录/配额刷新默认开启且可一键离线关闭”并补充 `agent-hud sync`）；验证默认语言下 `Inspect` TUI 与 `--plain` 输出修订后 `inspect.quota.note`；新增端到端跨宿主共享（Claude↔Pi `provider-anthropic`、Codex↔Pi `provider-openai` 含 `ResetAtUnix`、保留 `openai-codex` 独立）与 Agy 账号 A/B（配非 BYOM transcript 证明）随机排列 `-race` 回归，并汇总验证全部 8 处已迁移回归测试文件与 `internal/arch_test.go`；覆盖 MODIFIED Requirements「统一 CLI 渲染、预览、绑定与诊断」「跨端配额快照共享与日费用账本并发安全」。

**文件**：
- 创建：`internal/app/phase2_permutation_invariants_test.go`
- 修改：
  - `internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`
  - `README.md`、`README.zh-CN.md`、`README.zh-TW.md`、`README.ja.md`、`README.ko.md`
  - `internal/adapter/outbound/i18n/translator_test.go`
  - `internal/adapter/inbound/cli/sync_cli_test.go`（追加默认语言 `inspect --plain` 渲染修订后 `inspect.quota.note` 端到端断言）
- 测试：`internal/adapter/outbound/i18n/translator_test.go`、`internal/adapter/inbound/cli/sync_cli_test.go`、`internal/app/phase2_permutation_invariants_test.go`、`internal/arch_test.go` 以及 T05/T07/T10/T11 已迁移的 8 处回归测试文件

**接口**：
- 消费：T01–T11 全部产出接口
- 产出：五语词典/README 完整同步、跨宿主/多账号随机排列并发不变量测试、全 8 处回归与架构门禁绿灯

- [x] **步骤 1：写失败测试**
  - 在 `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestFiveLanguagePhase2KeysAlignedAndQuotaNoteUpdated`：断言 5 份 `locales/*.json` 键集合 100% 相等，且 `inspect.quota.note` 不再宣称旧版“zero network polling”/“零网络轮询”而准确描述热路径零同步网络 + 可关后台同步。
  - 在 `internal/adapter/inbound/cli/sync_cli_test.go` 新增 `TestInspectPlainDefaultLocaleShowsUpdatedQuotaNote`：经 `NewDefaultRunner` 运行 `agent-hud inspect --plain`，断言输出修订后的 `inspect.quota.note` 且不含旧版零网络口径。
  - 在 `internal/app/phase2_permutation_invariants_test.go` 新增 `TestCrossHostQuotaSharingAndAgyAccountIsolationRandomPermutationsRace`：覆盖 Claude↔Pi `provider-anthropic`、Codex↔Pi `provider-openai`（含 `ResetAtUnix`）、`openai-codex` 独立与 Agy 账号 A/B（配已验证非 BYOM transcript）隔离，启用随机多窗口排列与高可信向下校正并发落盘，断言全排列收敛与零回归。

- [x] **步骤 2：确认有效红**
  运行：`go test -race -count=1 ./internal/adapter/outbound/i18n ./internal/adapter/inbound/cli ./internal/app -run "TestFiveLanguagePhase2|TestInspectPlainDefaultLocaleShowsUpdatedQuotaNote|TestCrossHostQuotaSharingAndAgyAccountIsolation"`
  预期：`TestFiveLanguagePhase2KeysAlignedAndQuotaNoteUpdated` 与 `TestInspectPlainDefaultLocaleShowsUpdatedQuotaNote` 断言失败（5 份 `locales/*.json` 仍保留旧 `inspect.quota.note` 文案且缺少新增词条）。

- [x] **步骤 3：最小实现**
  - 同步更新 5 份 `internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（更新 `inspect.quota.note` 及速度/计费/同步词条，保持五语键集合 100% 一致）。
  - 同步更新 5 份 `README.md`、`README.zh-CN.md`、`README.zh-TW.md`、`README.ja.md`、`README.ko.md`（修订“零网络”表述并补充 `agent-hud sync` 与离线开关说明）。
  - 检查并确认全 8 处既有回归测试文件（`mcp/deadline_isolation_test.go`、`app/v2_review_concurrency_test.go`、`daemon/server_test.go`、`cache/ledger_concurrency_test.go`、`app/codex_quota_and_ledger_test.go`、`cache/review_fixes_test.go`、`collector/transcript/v2_transcript_test.go`、`app/v2_render_activity_quota_test.go`）均完整校验真实 v2/v3/Outbox/非 BYOM 状态且零弱化。

- [x] **步骤 4：确认绿并跑快检**
  运行：`go test -race -count=1 ./internal/adapter/outbound/i18n ./internal/adapter/inbound/cli ./internal/app ./internal/adapter/inbound/mcp ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/collector/transcript ./internal -run "TestFiveLanguage|TestInspectPlainDefaultLocaleShowsUpdatedQuotaNote|TestCrossHostQuotaSharingAndAgyAccountIsolation|TestASTArchitectureBoundaries|TestMCPHardDeadline|TestMCPEOFShutdown|TestReview|TestDaemonZeroConnIdle|TestCostLedger|TestCodexFullSnapshot|TestFileCachePrune|TestTranscriptCursorV1AutoRebuilds|TestQuotaFourHostMatrix" && go vet ./...`
  预期：全部通过，零架构违规，五语键 100% 对齐，随机排列与竞态全绿。

- [x] **步骤 5：提交**
  `git commit -m "feat(T12): sync five-language locales/READMEs and verify cross-host permutation invariants"`

红转绿记录：`TestFiveLanguagePhase2KeysAlignedAndQuotaNoteUpdated` / `TestInspectPlainDefaultLocaleShowsUpdatedQuotaNote` / `TestCrossHostQuotaSharingAndAgyAccountIsolationRandomPermutationsRace` | 红：五语词典仍保留旧版零网络文案且缺少 8 个 Phase 2 词条；`inspect --plain` 输出旧文案 | 绿：`feat(T12)`（30 passed in 8 packages under `-race` + `go vet ./...`）

---

## 执行记录

- **工作区与分支**：复用已有隔离工作区 `/Users/maverick/workspace/agent-hud/.worktrees/feature/hud-v2-overhaul`，分支 `feature/hud-v2-overhaul`（起点提交 `382a517`），工具链 Go `1.27.5` / Node `v26.8.2` 就绪。
- **偏差**：
  1. `internal/adapter/outbound/storage/jsonc/store.go` 补充 `VerifyCurrentFileHash`（实现 `port.PricingPolicyVerifier`），`internal/app/render_service.go` 修正 `configDomainDigester` 三返回值签名以闭合纯磁盘 `ConfigSeq` 锁内重验。
  2. `internal/adapter/outbound/storage/cache/ledger.go` 的 `ApplyOutboxBatch` 细化为仅确认已持久化到 `daily-cost-v2.json` 的 `persistedCommitIDs` 前缀，避免长驻内存热路径或账本锁争用时过早 Ack 导致 Outbox 丢失，并增加 `PreviewOutboxBatch`。
  3. `internal/domain/layout/redact.go` 拆分无截断的 `RedactText`（供 `RedactExternalDTO` 与 `tui/inspect.go` 保持长路径/长命令完整同时彻底脱敏）并将 `reAgyScope` 放宽至捕获内嵌 `agy-<12hex>`。
- **任务外发现**：工作区已有未跟踪目录 `.spec-dev/2026-12-13-02-stability-self-heal-and-host-fidelity/acceptance/`，实施期间保持原样不纳入提交。
- **Requirement 对账**：
  - 全自动跨窗口配额无损集合并仲裁与版本隔离存储 → T01 (`3ee7299`)、T04 (`d9fcf16`)、T10 (`7dada45`)、T12 (`5614f71`)（`quota_arbitrate_test.go`, `quota_snapshot_v2_test.go`, `quota_v2_review_fixes_test.go`, `phase2_permutation_invariants_test.go`）
  - 同缓存域内核锁先锁查冷再验 Agy 后台单飞同步与确定性 `agent-hud sync` CLI → T03 (`3041802`)、T06 (`d5ee3e0`)、T10 (`7dada45`)、T11 (`1faffa2`)（`flock_test.go`, `agy_fetcher_test.go`, `sync_service_test.go`, `sync_cli_test.go`）
  - 四端高实时性统一速度遥测与共享只读评估 → T01 (`3ee7299`)、T07 (`6aabd49`)、T08 (`c7022a7`)、T09 (`ce1e8d0`)、T11 (`1faffa2`)（`speed_test.go`, `phase2_transcript_test.go`, `hook_invocation_match_test.go`, `phase2_telemetry_branch.test.ts`, `phase2_normalizer_test.go`, `builder_test.go`, `inspect_phase2_test.go`）
  - 三层实时模型定价、独立窗口覆写与增量/全量区分 `SourceGen` + 链式 Outbox 防历史回算 → T01 (`3ee7299`)、T05 (`4795474`)、T06 (`d5ee3e0`)、T07 (`6aabd49`)、T08 (`c7022a7`)、T09 (`ce1e8d0`)（`lookup_test.go`, `fetcher_test.go`, `cost_state_test.go`, `phase2_transcript_test.go`, `cost_resolver_test.go`, `phase2_review_fixes_test.go`）
  - 版本隔离、纯磁盘全局单调 `ConfigSeq` 与定点整数跨会话收敛账本 v2 → T05 (`4795474`)、T11 (`1faffa2`)（`ledger_v2_test.go`, `ledger_v2_review_fixes_test.go`, `ledger_concurrency_test.go`, `review_fixes_test.go`）
  - MODIFIED 并发隔离、延迟提交与非阻塞退出 → T03 (`3041802`)、T10 (`7dada45`)、T11 (`1faffa2`)（`staging_cache_test.go`, `phase2_render_integration_test.go`, `phase2_winning_gate_test.go`, `deadline_isolation_test.go`, `server_test.go`）
  - MODIFIED 可见模块前置裁剪与增量缓存复用 → T07 (`6aabd49`)、T10 (`7dada45`)（`phase2_render_integration_test.go`, `v2_review_concurrency_test.go`, `v2_transcript_test.go`）
  - MODIFIED 跨端配额快照共享与日费用账本并发安全 → T04 (`d9fcf16`)、T05 (`4795474`)、T10 (`7dada45`)、T12 (`5614f71`)（`codex_quota_and_ledger_test.go`, `v2_render_activity_quota_test.go`, `phase2_permutation_invariants_test.go`）
  - MODIFIED 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写 → T02 (`f2c2f85`)（`phase2_config_test.go`）
  - MODIFIED 渲染会话快照持久化与溢出详情检查弹窗 → T11 (`1faffa2`)、T12 (`5614f71`)（`inspect_phase2_test.go`, `inspect_test.go`, `sync_cli_test.go`）
  - MODIFIED 统一 CLI 渲染、预览、绑定与诊断 → T06 (`d5ee3e0`)、T11 (`1faffa2`)、T12 (`5614f71`)（`sync_cli_test.go`, `translator_test.go`, `arch_test.go`）
- **独立复核与收尾修复（Section 4 Review）**：
  - 派发 2 名独立只读评审子代理分别审阅 T01–T07（核心域/存储/采集/同步）与 T08–T12（应用编排/并发退出/Pi 扩展/安全/五语），共发现并确认 9 个高严重度、9 个中严重度与 3 个低严重度问题；全部先写失败回归测试复现确认红灯，再做最小修复并验证转绿：
    - **高严重度（H1–H9）**：(H1) 修正 `cost.source == "catalog"` 常量名对齐（原误写 `"calculate"`）；(H2) 首条/空前置 Outbox 亦强制校验 `PrevCommitID` 因果连续性；(H3) 零增量/未授权降值与跨日配置变更批次（H1→H2）推进 `LastAppliedCommitID` 时置 `changed=true` 且按 `ConfigLineage` 判断是否过时，避免死锁与跨日错归因；(H4) `CostLedger.FlushWithContext` 引入 `flushMu` + 单调序号 `pendingCommitEntry`，消除并发刷盘截断后继写入与虚假 Ack；(H5) 锚定配额归一化清除易变 `ResetInSec`、显式/权威源变更去重与渲染倒计时前捕获 `preCountdownObs`；(H6) `VerifyAgyCompleteNonBYOM` 在单句柄下校验完整头尾/inode 锚点与末尾换行，避免同长度文件替换漏检；(H7) `SWRCoordinator` 持久化 `resolvedFilePath` 并支持 `BgCollector` 写入真实 `FileCache`，修复 Codex MCP rollout 穿透落盘、熔断器门禁与前台超时重复计错；(H8) `CostResolver` 账本键统一加 `host:sid` 命名空间，防止跨宿主冲突与 v1→v2 重复记账；(H9) `adapters/pi/{client,state,extension}.ts` 按 `sessionId` 隔离 `sessionRevisions`、同步后重基 `branchProof`、切会话发送 `hello` 并在 `session_tree` 递增 `sessionGeneration`。
    - **中/低严重度（M1–M9 + L1–L3）**：`CostState.PricingPolicyHash` 与 `ConfigFileHash` 解耦（编辑 `contextWindow`/`preset`/注释不再误触发历史重算）；补齐 `needsTranscriptForCost` 网关/模型前缀/未知模型条件；`InspectService` 只读恢复 `BoundChannelHost`/环境变量网关并保持脱敏与 Render 100% 一致；`LoadArbitratedState` 无鲜活条目时仍保留 `ExpiredPassiveHashes` 抑制过期被动回灌；`applyCommitToLedgerV2WithContext` 先裁剪 14 天过期日并补齐归档上限裁剪；transcript 扫描未完成时返回失败错误码；`SyncService` 先应用 `WithHostOverride`；`rawTranscriptLine.Ordinal` 改用 `*int64` 保留 0 基序号；`cli/sync.go` 改用无截断 `RedactText`、`jsonc.Store.ConfigDomainDigest` 修正空 CWD/`explicit:` 规范路径、`agy_fetcher.go` 统一配额 ID 归一化。
  - 复核修复验证：62 passed in 9 packages（`-race`）+ 18 migrated legacy tests passed in 2 packages（`-race`）+ 19/19 Pi Node tests passed + `go vet ./...` 零告警。
- **全量回归与代理验收**：
  - 全量回归：`go test -race -count=1 ./...`（420 passed in 33 packages）、`CGO_ENABLED=0 go test -count=1 ./...`（420 passed in 33 packages）、`node --test adapters/pi/__tests__/*.test.ts`（19/19 passed）、`go vet ./...` 与 `make build-all`（6 平台 `CGO_ENABLED=0` 编译产物就绪）全部通过。
  - 代理验收：实跑编译产物 `dist/agent-hud-darwin-arm64` 及对应 `-race -v` / Pi 测试完成全部 5 项验收清单（5/5 `pass`，0 `fail` / 0 `warn` / 0 `unverified`），详见未入库报告 `.spec-dev/2026-12-14-01-quota-speed-and-pricing-intelligence/acceptance/acceptance-report.md`。
- **交付方式**：保留当前隔离分支 `feature/hud-v2-overhaul`（未合并回 `main`，未推送远端）。
