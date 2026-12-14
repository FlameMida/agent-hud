# quota-speed-and-pricing-intelligence 设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md`（子项目 `#2 quota-speed-and-pricing-intelligence`，覆盖原始问题 `#4`、`#8`、`#10`，承接 `#1 stability-self-heal-and-host-fidelity` 的作用域隔离、时间契约与轻量 Hooks 底座，并补齐 `#1` 在 `PrepareRender` 零磁盘副作用与 `RenderFallback` 零阻塞路径上的实际实现缺口）。

为四端（Claude Code、Antigravity CLI `agy`、Pi、Codex CLI）交付全自动实时遥测与成本智能层：消除多窗口配额互相覆盖与不同步、补齐高实时性四端统一生成速度统计（TTFT / `tok/s` / 会话均速），并建立三层实时模型计费、动态上下文窗口目录与可向下校正的跨午夜费用账本，同时显式修订旧版“绝对零网络”契约为“渲染热路径严格零同步网络，后台异步目录/配额刷新默认开启且可一键离线关闭”。

**成功标准**：
1. **跨窗口配额无损集合并仲裁与 Agy 单飞同步（`#4`）**：保留 `#1` 四宿主访问矩阵与 `(providerScope, billingMode, accountScope)` 隔离；升级配额存储至版本隔离文件 `quota-snapshot-v2-<scope>.json`（SchemaVersion=2），在 5 分钟新鲜窗内对**每桶 ≤ 64 条去重原始新鲜观测不执行任何有损剪枝**（天然满足严格交换律、结合律与幂等律，完整保全部桥接点、全部独立簇与全部未来时刻 TTL 替补投影；超 64 条病理突发先锁定最新簇投影获胜者，再按确定性全序填满剩余 63 槽），结合排序连通分量聚类（可信相对时间绝对化入簇、无时间戳被动相对不烘焙 `now`）与三层投影（`Authoritative / 更新的 Explicit > Passive`），所有非隔离 Render 帧即时采用投影结果并修复 Codex `ResetAtUnix`；Agy 订阅同步在同缓存根目录内使用**内核级 `quota-agy.flock`（`flock`/`LockFileEx`，永久排除出 `.lock` 清扫器）先锁后查冷却再认证**（已知作用域查 `quota-<scope>.json`、未知作用域查 `quota-agy-last.json`，均在 `agy login --status` 前检之前完成）+ 官方非交互前后 5s 双检（总超时 45s、冷却 `[60, 120]`s 默认 90s、所有失败锁内更新退避，诚实披露互斥域与无主机原子账号字段边界），且全部 Agy 订阅写入/同步门禁与布局激活状态解耦并要求覆盖核验时磁盘已存在的全部完整行；提供完整决策表与脱敏 JSON 的 `agent-hud sync` CLI 与显示配置/网络许可解耦的 Fail-Closed 离线安全锁。
2. **高实时性四端统一速度遥测与共享只读评估（`#8`）**：领域层新增 `hud.SpeedInfo`（同步镜像 `TokenStats.SpeedTokSec`），冻结数学公式与状态机（全内部毫秒、500ms 有效分母下限、15m 单响应上限、实测流式/显式字符估算 → 300s 内近 3 响应加权投影 → 末次实测优先级、同源分子分母会话均速）；四端零私有 DB（Claude 首个有效内容块 + 共享 ID 别名桥接 + 迟到块差量修正 + 诚实 `estimated` TTFT；Codex `thread_token_usage` 权威仲裁 + `Union(gen)\Union(tool)` 有效区间集合差 + 持有至探测退出的 SWR 单飞前台穿透与按 `SourceGen` 单调提交游标；Pi `refreshUsageFromBranch` 单一权威逐条消息分类 + 真实水位/显式字符估算区分；Agy 按真实官方 `PreInvocation`/`PostInvocation` 字段 `invocationNum` + `initialNumSteps` 确定性步区间匹配并加开放上界时间护栏、丢弃歧义样本，经可选扩展接口 `port.InvocationMatchHookStore` 锁内先按序处理本批匹配再封闭永久缺口、初值 `-1` 保护调用 0、诚实省略 TTFT）；`RenderService` 与 `InspectService`（注入 `ReadOnlyCacheStore` 零写入）复用只读遥测评估，`speed` 激活时宽屏合显、`rc.narrow || rc.compact` 降级仅显速率。
3. **三层实时模型定价、独立窗口覆写与链式 Outbox 整数定点账本（`#10`）**：统一四端 10 维双桶 Token 向量（Codex 扣除 `cached_input_tokens`/`cache_write_input_tokens`，四端不双算思考输出，请求在首次解析/Pi 分支扫描时固化分类，`buckets/transcript/` 游标保留对齐 14 天）；将 `overrides[m].contextWindow` 与价格覆写完全解耦（窗口优先级 `override > host > model_tag > catalog > builtin > unknown`）；四级价格链 + `16 MiB + 1` 字节超限校验匿名合并 LiteLLM+OpenRouter 精简目录；`CostResolver` 持久化双桶 10 维水位 + **区分增量/全量候选且绑定扫描起始范围 `scanEnd` 与起始尾窗复验的 O(1) 头尾锚点与 `SourceGen`**（扫描以 `io.LimitReader` 锁定 `scanEnd`，中途缩容/提前 EOF/起始尾窗变化即废弃整轮扫描，增量必复验继承 `baseOffset` 锚点且绝不推进 `SourceGen`；Pi 采用 `stateRevision` + `recentAncestorIds` + 正/反向完整分支前缀证明 `{baseLeafFoundAtDepth, baseLeafPrefixHash, branchScanComplete, targetIsBaseAncestor, reverseScanComplete}` 精确区分同分支任意深度前进、旧祖先回退与真实分叉）+ **`PrevCommitID` 因果链式 FIFO Outbox**（先幂等确认已应用连续前缀再校验前驱）；版本隔离 `daily-cost-v2.json` 全部内部金额统一采用 **定点整数 `int64` nanoUSD（`1 USD = 1e9 nanoUSD`）**精确加减（彻底消除浮点结合律误差导致的一美分排列分歧），配纯磁盘 `ConfigFileHash` + 账本全局单调 `NextConfigSeq` + 锁内实时重验、`DayContribution{Nano, Overflowed}`、`PrunedHistoricalNano` 精确整数守恒、每会话稀疏 `RetainedDaysNano` 自身抵扣 + `UnappliedCreditNano` 负余额守恒的 `ArchivedSessionWatermarks`（16384 上限）、`memVersion`/`flushedVersion` 无锁刷盘与诚实 v1 导入；MCP `PrepareRender` 全组件暂存视图 + `Before(absDeadline)` 严格分线程获胜门 + 零盘 `RenderFallback` + 明确持久化前置的退出可靠性边界；同步更新完整配置管线、五语词典/README、全 8 处既有回归测试、脱敏 fixture、排列不变量/`-race` 门禁与 `ADR-0010`，六边形架构与 6 平台 `CGO_ENABLED=0` 构建全通过。

## 非目标

- **不做视觉间距重排、6 套内置主题、4 级路径智能压缩与 `final-hud-v2-r5` 排版改造**（归属 `#3`；本期仅更新激活状态下 `speed` 单段内容与 `cost` 估算 `~` 前缀，不修改现有预设行编排与全局边距/配色）。
- **不做 Agent 内置 `/agent-hud <init|config|doctor|uninstall|sync>` 交互引导与 TUI Studio 新配置表单**（归属 `#4`；本期交付无头 `agent-hud sync [--json]` 与完整配置校验/CLI 链路，同时保证既有 TUI 保存其他字段时不丢失新增配置与注释）。
- **严禁读取任何宿主未公开私有 SQLite/Protobuf 数据库或窃取宿主 OAuth/Cookie 凭证**（不效仿 `agent-speed` 读取 Antigravity 私有 `conversations/*.db`）。
- **严禁将自定义 HTTP URL 暴露到工作区 `.agent-hud.jsonc` 或允许工作区配置（根层或 `hostOverrides`）放宽全局离线/关闭刷新开关，亦禁止任何配置解析/读取异常（含显式 `--config P` 缺失）导致 fail-open 联网**。
- **不可接受的结果**：`render`/`hook`/`mcp` 热路径发起同步 HTTP、同步等待 `agy`、在 MCP `Commit()` 中同步阻塞文件锁或由 `RenderFallback` 读取磁盘击穿 250ms 硬截止；被超时/取消的 `PrepareRender` 写入游标/缓存/`.last-prune`/`CostState`/`Quota`/`Ledger` 或执行未缓存自定义 shell 命令；配额仲裁在每桶 5 分钟 `<= 64` 条去重原始新鲜观测内依赖到达顺序、删除桥接点、破坏未来 TTL 投影、续期未变化旧桶、或用无可信时间的被动回声压过新鲜权威/显式观测；Agy 未通过登录态/账号匹配门控或未覆盖核验时全部完整行确认非 BYOM 时写入/同步具名订阅配额；以文件 mtime 或进程局部环境变量授权跨进程配置代次；正常增量期间历史已定价请求因 24h 目录刷新或阈值变化被静默回算；继承了失效游标的混合增量候选推进 `SourceGen`、过时探测在正常追加或截断分支污染磁盘、Pi 跨越 >64 节点正常同分支前进被误判分叉重算、后续高 `ConfigSeq` 越过未应用历史 Outbox 错记日期、或归档负差量跨会话串扣破坏 Today/Week 排列收敛；`InspectService` 补采时写盘；`internal/domain` 引入 IO/网络/`net/url`/`io/fs`、`internal/app` 导入 `adapter`/`paths`、出现业务 `func init()`；任意对外展示/JSON/错误文本泄露明文邮箱、凭据、原始 stderr、完整 `AccountEmailHash` 或未脱敏 `agy-<12hex>`（后台子进程 argv 严禁出现明文邮箱、凭据或完整哈希，仅允许传不可逆截断作用域令牌 `agy-<12hex>`）。

## 关键决策

### 1. 修订“零网络”契约、Fail-Closed 策略解耦、MCP 原子获胜与无盘降级（详见拟登记 [ADR-0010](../../adr/0010-async-background-sync-tiered-pricing-and-reversible-ledger.md)）
- **显示配置与网络许可解耦 + 原显式配置缺失 Fail-Closed**：**来源：用户决定（澄清第 1 题）+ 第三方审查修正**。
  - 修订旧版“绝对零网络”口径，同步更新 Spec、五语 `inspect.quota.note`、CLI 帮助、Schema 描述与五语 `README*.md`。
  - 拆分可信全局配置应用（`config.ApplyGlobalProfile`）与受限工作区叠加（`config.MergeWorkspaceOverlay`）。分别裁决显示配置与网络许可（`EffectiveNetworkPolicy`）：
    - **显示配置**：全局有效而工作区 `.agent-hud.jsonc` 损坏时，`LoadEffective` 返回 `(globalEffective, warnings, port.ErrWorkspaceConfigInvalid)`，渲染保留 `globalEffective` 视觉设置并附提示；全局损坏且有有效 undo 时使用 undo 恢复；全局损坏无 undo 时回落 `"full"` 预设。
    - **网络许可（单调收紧 + 任意异常强制离线）**：配置正常时，`offline = envOffline || reqOffline || globalOffline || globalHostOffline || wsOffline || wsHostOffline`，`pricingAutoRefresh = !offline && globalAllow && globalHostAllow && wsAllow && wsHostAllow`，`agyAutoSync = !offline && globalAllow && globalHostAllow && wsAllow && wsHostAllow`（工作区在根层或 `hostOverrides.<host>` 试图放宽全局限制一律忽略并产出带完整路径的 `SecurityWarning`）；**任何全局或工作区配置读取/解析/校验异常（含 `ErrWorkspaceConfigInvalid` 与 `ErrConfigRecoveredFromUndo`）均强制 `EffectiveNetworkPolicy.Offline = true`（零 HTTP 请求、零后台 `agy` 同步）**。
    - **显式配置来源绑定与缺失 Fail-Closed**：CLI `render --config <path>` 触发后台同步时，`BackgroundSyncTrigger` 显式透传 `--config <path>`（与 `--cwd`/`--host` 一并绑定），`agent-hud sync` 在持锁后重读同一来源；若显式 `--config <path>` 返回 `os.ErrNotExist` 或读取失败，严禁沿用 `jsonc/store.go` 默认配置放行逻辑，必须 Fail-Closed 禁止联网；Pi Daemon IPC（`adapters/pi/client.ts` → `daemon/server.go`）只接受白名单 `offline?: boolean` 与脱敏 `gatewayHost?: string`，IPC 传入的非默认 `ConfigPath` 永不提升为 CLI 显式信任且不触发后台自动联网。
- **全组件暂存视图、MCP 严格原子获胜门、零盘 `RenderFallback` 与明确退出可靠性边界**：
  - **单次探测不可变暂存集**：`PrepareRender` 为整次请求建立单一请求级 `StagingCacheStore`（读透底层 `FileCache`，拦截所有 `WriteAtomic` 与 `.last-prune` 存入内存暂存写集），**统一注入所有采集器与 `CustomSegmentRunner`**；在 `PrepareRender` 模式下：`CustomSegmentRunner` **仅读命中新鲜缓存，未命中时不执行 shell 命令**（延后至获胜 `Commit()` 后台刷新）；`SWRCoordinator` 遇 Stale 命中**不在 `PrepareRender` 内派生 `bgCtx` 刷新协程**，挂入 `PreparedRender.Commit()` 触发；`CostResolver` 仅只读计算产出不可变候选。被超时/取消丢弃的请求绝对零磁盘写、零未缓存 custom shell、零后台泄漏。
  - **MCP 严格原子分线程获胜门与非阻塞 `Commit()`**：`mcp/server.go` 收到 `resCh` 后，**在调用 `cancel()` 之前**原子复核 `ctx.Err() == nil && !s.closing.Load() && s.nowFn().Before(absDeadline)`（严格早于 `absDeadline`）及分线程单调序号 `reqSeq > frames[threadKey].seq`，全部通过才更新缓存帧并将候选非阻塞投入 `AsyncCommitQueue`（独立服务生命周期 `ctx`、不跨 `UTCDay`/`ConfigSeq`/`SourceGen` 误合并）。
  - **100% 零磁盘 `RenderFallback`**：`RenderService` 以原子指针 `lastKnownProfile` 缓存最近成功加载的有效配置；`RenderFallback` 仅读 stdin 与内存 `lastKnownProfile`（冷态回落内存 `PresetProfile("full")`），**零配置读盘、零快照读盘、零目录/锁/进程 IO**，确保 220ms 超时降级在 <2ms 内完成不突破 250ms。
  - **统一关闭协调、版本化无锁刷盘与明确退出可靠性边界**：MCP 与 Daemon 共用关闭协调器按序执行：① 拒收新提交并取消 SWR 后台探测（≤50ms）→ ② 排空 `AsyncCommitQueue` 与 `AsyncSessionSnapshotStore`（≤150ms）→ ③ **固定预留 ≥150ms** 执行 `CostLedger.FlushWithContext`（永不等待脱离的 `agent-hud sync` 子进程）。`CostLedger` 维护单调 `memVersion` 与 `flushedVersion`：刷盘前持 `l.mu` 拷贝 `(snapMem, snapPending, snapVer)` 后即释放 `l.mu`，在无进程内互斥锁下持文件锁原子写盘，回持 `l.mu` 时将磁盘合并进当前 `l.mem`（绝不覆盖期间写入的 `V2`），更新 `flushedVersion = max(flushedVersion, snapVer)` 与 `dirty = (memVersion > flushedVersion)`。**明确可靠性边界**：① `CostState` 与其 `PendingLedgerCommits` Outbox 原子落盘后，崩溃、跨午夜或仅 `daily-cost-v2` 锁超时均保证下次启动无损重放；② 持久化之前若遭遇队列满载或外部持续同时霸占 `cost-state` 与 `daily-cost-v2` 锁超过 450ms 退出预算，`<= 250ms` MCP 响应与 `<= 500ms` EOF 退出优先，允许有界放弃该未持久化内存增量。
  - **七模式副作用矩阵（强制门禁）**：

| 操作 | 普通短进程 Render | MCP PrepareRender | MCP/Daemon 获胜 Commit | ReadOnly / Doctor | Inspect | Preview | RenderFallback |
|---|---|---|---|---|---|---|---|
| 读本地价格目录 | 允许（内存缓存） | 允许（有界内存读） | 按需 | 只读（不刷新） | 只读（不刷新） | 只读（不刷新） | **禁止** |
| 写采集器游标/缓存/`.last-prune` | 允许（按 `SourceGen` 单调提交） | **禁止（仅暂存写集）** | 异步队列单调刷盘 | **禁止** | **禁止（`ReadOnlyCacheStore`）** | **禁止** | **禁止** |
| 执行未缓存 custom shell | 允许 | **禁止（仅读命中缓存）** | 异步后台刷新 | **禁止** | **禁止** | **禁止** | **禁止** |
| 写 CostState / Hook 匹配 / Quota / Ledger | 允许（关键校正即刷） | **禁止（仅候选/预览）** | 内存更新+异步队列 | **禁止** | **禁止** | **禁止** | **禁止** |
| 写 SyncState / 派发 sync | 受离线策略控制 | **禁止** | 异步队列按策略派发 | **禁止** | **禁止** | **禁止** | **禁止** |

### 2. 全自动跨窗口配额无损集合并仲裁与 Agy 单飞同步（`#4`）
- **版本隔离 `quota-snapshot-v2-<scope>.json` 与 64 条内零剪枝无损集合并（闭合 R6-m01）**：
  - 独立存储于 `quota-snapshot-v2-<scope>.json`（SchemaVersion=2；旧 `quota-snapshot-<scope>.json` 作只读一次性迁移种子，未知来源迁入 `SourceKind="legacy_v1"`）。保留 `provider-anthropic` 为规范键并继续兼容读取旧 `claude`（`ListAll` 按逐桶元数据去重且保留原始 `ObservedAtUnix`）。
  - **混合时间锚点统一规则**：
    - `ResetSource == "absolute"` 且 `ResetAtUnix > 0` → `EffectiveResetAt = ResetAtUnix`（已锚定）；
    - `ResetSource == "relative"` 且有可信显式观测时间（`ObservedAtUnix > 0`）且 `ResetInSec > 0` → 绝对化 `EffectiveResetAt = ObservedAtUnix + ResetInSec`（已锚定，与绝对重置时间同簇聚类）；
    - `ResetSource == "relative"` 且无可信时间（`ObservedAtUnix == 0`，被动输入）→ 严禁烘焙 `now + ResetInSec` 为 `ResetAtUnix`！保持 `EffectiveResetAt = 0`，稳定指纹 `ContentHash` 按 `(ID, UsedPct, LeftText, round60(ResetInSec))` 生成，仅在无新鲜已锚定簇时兜底投影。
  - **严格无损的 64 条原始观测集合并 + 锁定获胜者超限裁剪**：
    1. **逐桶新鲜度过滤与指纹留存**：过滤超过 TTL（`ObservedAtUnix > 0` 按 `ObservedAtUnix`，否则按 `SavedAtUnix`，默认 5m）或已过 `EffectiveResetAt + clusterTolSec` 的观测；未变化保留旧桶原样保持其原始时间戳绝不续期；过期被动观测先将其稳定 `ContentHash` 记入桶级 `ExpiredPassiveHashes`（上限 16、保留 30m）再删除（带更新 `ObservedAtUnix` 的真实 Pi 响应始终允许续期）。
    2. **≤ 64 条去重原始新鲜观测完全原样保留（零剪枝！）**：每桶将去重后的全部新鲜原始观测按 exact tuple `(SourceKind, ObservedAtUnix, SavedAtUnix, ResetSource, EffectiveResetAt, UsedPct, LeftText, ResetInSec)` 并集保存，只要数量 `<= 64` 绝不删除任何观测——天然满足交换律、结合律与幂等律，全部桥接与未来 TTL 推进投影 100% 无损一致。
    3. **超 64 条极端病理突发确定性裁剪（闭合 R6-m01/R7-m01）**：当单桶 5 分钟内超过 `64` 条互异新鲜观测时，先执行聚类算出最新簇及其当前投影获胜原始观测，**首槽优先保留该获胜原始观测**，其余 63 槽按确定性全序 `(InLatestCluster desc, SourcePriority desc, ObservedAtUnix desc, ExpiresAtUnix desc, EffectiveResetAt desc, UsedPct desc, ContentHash asc)` 填满（显式声明全排列/多步未来 TTL 精确无损保证适用于 `<= 64` 条，超过 64 条裁剪后若获胜观测依赖被裁桥接点，重聚类可能重新选胜）。
    4. **连通分量聚类 + 最新周期簇确定性三层投影（`Authoritative / 更新的 Explicit > Passive`）**：读取/渲染时按桶族 `clusterTolSec`（长窗 `5h`/`7d`/`weekly`/`daily` 为 `120s`，Pi 短窗 `req`/`tok`/`limit` 为 `5s`）对全部新鲜已锚定观测按 `EffectiveResetAt` 升序做连通分量聚类，选 `max(EffectiveResetAt)` 最大的最新簇：① 若存在新鲜 `BestAuthoritative`：仅当存在新鲜 `BestExplicit` 且 `BestExplicit.ObservedAtUnix > BestAuthoritative.ObservedAtUnix` 时由更新的 `BestExplicit` 胜出，否则由 `BestAuthoritative` 胜出（无可信时间的 `passive` 严禁覆盖）；② 否则若存在新鲜 `BestExplicit` 则由其胜出；③ 否则取 `BestPassive`（或 `BestLegacyV1`），平局按确定性全序破平。
  - **全路径一致应用**：`RenderService.applyQuotaAccessMatrix` 对所有非隔离 Render 均执行「加载 v2 状态 → 内存并集当前输入 → `hud.ProjectQuotaBucket` 投影渲染 → 仅状态推进时落盘」；`SaveArbitrated` 在锁内执行完整读-并-滤-写；领域层提供纯函数 `hud.QuotaBucketOrder(id)`；修复 `codex/normalizer.go` `buildQuotaBucket` 补填 `ResetAtUnix`。
- **Agy 同缓存域内核锁（`*.flock`）、统一认证前冷却门控与诚实保证边界**：
  - **明确互斥域与内核锁排除清扫**：`TryAcquireFileLock(lockPath)` 使用 Unix `syscall.Flock(fd, LOCK_EX|LOCK_NB)` / Windows `LockFileEx(LOCKFILE_EXCLUSIVE_LOCK|LOCKFILE_FAIL_IMMEDIATELY)`，锁文件命名为 **`*.flock`**（定价 `<cacheDir>/sync-state/pricing.flock`；Agy 配额 `<cacheDir>/sync-state/quota-agy.flock`），互斥域限定为共享同一解析后 `cacheDir`（`XDG_CACHE_HOME`/`LOCALAPPDATA`）的进程集合。`paths.SweepOrphans` **永久排除 `*.flock`**（仅清扫传统 `.lock`、`.tmp-*` 与超龄 `.stub-*` 临时目录；新增受管目录 `<cacheDir>/sync-state/` 与 `<cacheDir>/cost-state/`，拒跟符号链接）。
  - **锁内统一认证前冷却检查**：持 `quota-agy.flock` 并完成原配置策略复核后，无论已知作用域还是未知作用域，均严格在调用 `agy login --status` 之前执行冷却/退避检查（无 `--force` 时）：已知 `--scope` 先查 `quota-<scope>.json`，未知作用域先查 `quota-agy-last.json`，命中均 `0` 次 `login --status`；确需同步时才执行 `agy login --status`（前检 5s）→ `agy usage --json` → `agy login --status`（后检 5s）（总预算 **45s**，同步完成后锁内更新 `quota-agy-last.json` 与 `quota-<scope>.json`）。同 `cacheDir` 同账号混合并发（两种首获锁顺序、无 `--force`）均严格总计 **1 前检 + 1 `usage --json` + 1 后检**。
  - **安全护栏与诚实边界（写入 Spec 与 ADR-0010）**：冷却 `[60, 120]`s 默认 `90s`，所有失败路径锁内统一退避 `60s → 120s → 300s → 600s`；保留 `AGY_CLI_DISABLE_AUTO_UPDATE=true`、`open`/`xdg-open`/`BROWSER` 桩、stdout 256 KiB / stderr 16 KiB（零回显）、Unix `Setsid: true` + 长驻异步 `go cmd.Wait()` 与 Windows `CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP`。诚实披露：公开 `agy usage --json` 暂未携带账号 ID，前后双检能可靠拦截未登录、错绑作用域与单向 `A→B` 换号，但不宣称可排除对抗性 `A→B→A` 往返切号或未来版本 100% 零弹窗；高敏感多账号用户可设 `quota.agyAutoSync: false`。

### 3. 高实时性四端统一速度遥测与共享只读评估（`#8`，闭合 R6-m02）
- **展示契约**：`CanonicalState` 增 `Speed *hud.SpeedInfo`（镜像 `Tokens.SpeedTokSec`；`Speed != nil` 时 JSON 显式输出 `ttftMs` 与 `ttftProvenance`）。仅当 `speed` 在当前有效行配置激活时渲染（不改预设行编排）：宽屏（`!rc.narrow && !rc.compact`）以 ` · `（ASCII ` . `）合显速率、`TTFT`（仅 `TTFTMs > 0 && TTFTProvenance != "unavailable"`）与均速（`SampleCount >= 2` 显 `avg 54`，无实时值补单位）；`rc.narrow || rc.compact` 仅显速率。
- **纯领域统一数学模型（`internal/domain/hud/speed.go`）**：全内部 `int64` 毫秒 + 显式存在标志；拒绝 `output <= 0`、负时长、`NaN`/`Inf`、超 `+5000ms` 未来时间戳及单响应跨度 `> 15m`；`denomMs = max(effectiveGenMs, 500)` 同时用于单样本速率与会话均速分母；三级优先级：① 支持流式事件宿主在 `elapsed >= 500ms` 且真实输出水位推进时用 3s 滑动真实增量（否则用显式标 `estimated` 的字符估算）；② 非流式宿主 `InFlight && nowMs - InFlightStartMs <= 300_000` 取近 ≤3 有效响应时长加权均值（`estimated`，`computeNextActivityExpiry` 纳入 `InFlightStartMs + 300_000` 自动重绘）；③ 空闲取末次有效样本。
- **四端提取契约**：
  - **Claude（Cursor v3）**：取首个有效内容块（`thinking` 或 `text`，跳过空元数据块）；别名桥接仅合并至少共享 1 个非空 ID（`message.id`/`requestRef`/`requestId`/`uuid`）的块；后续块修订以精确 `(deltaOut, deltaDenomMs)` 更新会话分子分母；反推 TTFT 诚实标 `estimated`，单块无 `thinkingDurationMs` 标 `unavailable`；兼容无 ID 旧日志 22k 行测试。
  - **Codex（Cursor v3 + SWR 闭环）**：校验 `session_meta.payload.id == tid`；行序优先 JSON `ordinal` 回退持久化 `LineOrdinal` 过滤复制历史；借助 `token_usage_record` 的 `response_id` 与 `thread_token_usage` 权威核销 `token_count` 累计基线杜绝双算与 `30+30` 歧义；有效生成时长按集合差 **`duration(Union(genIntervals) \ Union(toolIntervals))`** 计算；SWR `activeProbe` 槽保持至探测协程真正退出，等待者指纹落后且 `colCtx >= 25ms` 时补读增量，游标落盘严格遵循下方增量/全量候选与 `SourceGen` 门禁。
  - **Pi（`adapters/pi/{extension,state,client}.ts` + `HOST/pi/normalizer.go`）**：`onTurnStart()` 显式 `hasTurnStart: boolean` 消费一次；`message_update` 仅在 `partial.usage.output` 真实推进时算真实增量，否则显式标 `estimated` 字符估算直到 `message_end` 结算 `measured`；`model_usage` 仅在 `refreshUsageFromBranch(ctx)` 中按逐条 assistant 消息（单消息 `prompt > 200000` 归 `long_context` 桶）重建，上限 32 模型、<64 KiB，向后兼容旧 `usage.speed_tok_sec`。
  - **Agy（零私有 DB，闭合 R6-m02 批量处理与缺口封闭先后顺序）**：
    - 按官方 `PreInvocation`/`PostInvocation` 真实字段解析 `conversationId`、`invocationNum`（`*int`）、`initialNumSteps`（`*int`）、可选 `stepIdx`（`*int`）与 `error`。
    - **确定性步区间匹配 + 开放上界时间护栏**：调用 `k` 的步号区间为 `[S_k, S_{k+1})`；对尚无后继 `S_{k+1}` 的最末调用附加时间窗护栏 `[StartedAtMs - 1000, EndedAtMs + 5000]`；仅当主代理 `PLANNER_RESPONSE` 唯一无歧义归属该调用时配对，歧义样本直接丢弃。
    - 经可选扩展接口 `port.InvocationMatchHookStore`（`CommitMatchedInvocations(...)`）锁内幂等提交：持久化 **`MatchedHighWatermark`（初始值 `-1`，保护合法 `invocationNum == 0`！）** + 有界 64 条乱序已匹配集合 + 纯主代理累计器 `{MatchedOutTokens, MatchedGenMs, MatchedCount}`。**锁内严格顺序（R6-m02）**：① 先将本批可唯一匹配的样本按 `invocationNum` 升序逐条核销并尽可能连续推进 `MatchedHighWatermark`；② 本批全部有效样本处理完毕后，再按 `latestObservedInvNum - 32` 推进 `MatchedHighWatermark` 封闭永久丢失缺口并清理 `<= MatchedHighWatermark` 的旧键（避免批量导入 2–66 时先推进水位跳过本批可用 2–34！）；滞后废弃调用迟到因 `<= MatchedHighWatermark` 永不重复累加。`TTFTProvenance = "unavailable"`、`TTFTMs = 0`。

### 4. 三层实时模型定价、独立窗口覆写、增量/全量候选区分与跨会话收敛账本 v2（`#10`）
- **10 维双桶 Token 向量、解析期固化分类与 14 天游标对齐**：
  - `hud.ModelTokenUsage` 含 `Normal` 与 `LongContext` 两个 5 维 `TokenPricingVector{UncachedInput, Output, CacheRead, CacheWrite5m, CacheWrite1h}`（共 10 维）；Codex 扣除 `cached_input_tokens` + `cache_write_input_tokens`，四端 `Output` 已含思考不双算；`FileCache` 的 `buckets/transcript/` 游标保留期同步对齐为 **14 天**；请求在首次解析/Pi 逐条分支扫描（Pi 固定 `>200000`，transcript 宿主按解析期有效阈值）时固化分类，后续目录阈值变化绝不重分类已结算历史。
- **窗口覆写与价格覆写完全解耦 + 完整目录事务**：
  - `PricingOverrideSpec` 6 字段（全指针三态 `nil/0/非零`）：价格字段 `input`/`output`/`cacheRead`/`cacheWrite5m`/`cacheWrite1h`（`*float64`，USD/1M，`[0, 10000]`）与独立窗口字段 `contextWindow`（`*int64`，`[1024, 100000000]`）；`pricing.channelMultipliers` 值为有限浮点 `[0, 100]`。
  - **独立窗口优先级**：`Context` 增内部 `LimitSource`（`"override"|"host"|"model_tag"|"catalog"|"builtin"|""`）与 `PctSource`（`"host"|"derived"|""`），严格为 **`override(contextWindow) > host > model_tag([1m]) > catalog(max_input_tokens) > builtin(DefaultContextWindow) > unknown`**（仅 `PctSource != "host"` 时重算 `UsedPct`）；仅设 `overrides[m].contextWindow` 绝不触发费用覆写（不升 `TrustTier=4`、不禁用倍率）。
  - **四级价格查找与目录事务**：① 命中 `overrides[m]` 任一价格字段（未设字段继承下层、不叠加倍率、`TrustTier=4`）→ ② `channelMultipliers × 基准价`（`TrustTier=4`）→ ③ 24h 异步匿名合并 LiteLLM+OpenRouter 精简目录（解压后读 `16 MiB + 1` 字节检测超限并校验完整 JSON、白名单 HTTPS `CheckRedirect` ≤3 跳、有限非负校验、`>=10` 模型完整性门禁、测试仅经构造 DI、`refreshHours [1,168]` 默认 `24`）→ ④ `builtin.go` 纯 Go 字面量兜底表（零 IO/`net`/`io/fs`）。
- **扫描起始定界 + 增量/全量候选区分 + Agy 全完整行覆盖 + Pi 正反向分支证明（彻底闭合 R6-B01/R6-M01/R7-B01/R7-m02）**：
  - **文件源扫描起始定界与锁内五重校验（彻底闭合 R7-B01 扫描中途缩容）**：
    - `CursorState`（v3）与 `CostState` 持久化单调 **`SourceGen uint64`**（初值 `1`）及 O(1) 头尾采样锚点：**`FirstLineSHA256`**（首条 `\n` 完整行 ≤4096B）+ **`Prefix4KSHA256`** + **`TailWindowSHA256`**（`offset` 前 256B）+ `Inode`。（诚实边界不变：O(1) 采样锚点覆盖所有缩容截断、文件替换及采样字节/换行变化，显式排除无论总长不变还是增长、但保留完全相同 `inode`、`[0,4096)`、256B 尾窗与换行符的构造覆盖）。
    - **扫描起始范围定界（同时适用于 `incremental` 与 `full_rebuild`，闭合 R7-B01）**：每轮扫描开始前先 `Stat` 并固定 **`scanEnd = fi.Size()`**、记录 `scanInode`、`scanHeadAnchor` 与 **`scanEnd` 处原始 256B `scanEndTailAnchor`**，再以 **`io.LimitReader(f, scanEnd - startOffset)`** 将本轮读取严格限定在 `[startOffset, scanEnd)` 内！若读取途中提前遇到 EOF（未达预定完整行边界）或锁内复验发现实时 `liveSize < scanEnd`、`scanInode`/`scanHeadAnchor` 变化或实时文件在 `scanEnd` 处尾窗已偏离原始 **`scanEndTailAnchor`**，**立即废弃整轮混合扫描结果**（彻底拦截 64 KiB 分块读取中途文件从 `102400B` 缩容重建为 `81920B` 的混合候选！）：若旧 `disk` 基准仍连续则从 `disk` 重新增量扫描保持 `SourceGen` 不变；若旧基准也失效则走从零 `full_rebuild`。
    - **显式区分两类候选（`Kind: "incremental" | "full_rebuild"`）**：
      - **`incremental` 候选**（继承旧游标 `baseOffset > 0`）：必携带 `(baseSourceGen, baseOffset, baseTailAnchor)`、`(scanEnd, scanEndTailAnchor)` 与 `(probeOffset, probeHeadAnchor, probeTailAnchor)`。锁内**仅当以下五条同时满足**才允许落盘，且**绝不允许推进 `SourceGen`**：① `baseSourceGen == disk.SourceGen && probeOffset > disk.Offset`；② 实时文件满足 `disk` 在 `disk.Offset` 处的头尾锚点连续性；③ 实时文件满足该候选继承的 `baseOffset` 处原始 `baseTailAnchor`；④ 实时文件 `liveSize >= scanEnd` 且在 `scanEnd` 处仍匹配扫描开始前捕获的原始 `scanEndTailAnchor`（无中途缩容重写）；⑤ 实时文件在 `probeOffset` 处匹配候选自身 `(probeHeadAnchor, probeTailAnchor)`。若 `disk` 仍连续而仅探测落后（`probeOffset <= disk.Offset`），直接拒收旧探测不重扫；任一锚点失效则立即废弃该增量候选！
      - **`full_rebuild` 候选**（严格从字节 `0` 全量扫描至固定 `scanEnd`，零继承旧累计值）：仅当实时文件确实破坏 `disk` 连续性**且**满足 `liveSize >= scanEnd`、原始 `scanEndTailAnchor` 未变且候选 `(probeOffset, probeHeadAnchor, probeTailAnchor)` 与此刻实时磁盘文件匹配时，才原子递增 `disk.SourceGen++` 并落盘新水位！
    - **Agy `!SawBYOM` 全完整行覆盖门禁**：在允许 Agy 具名订阅写入或后台自动同步前，除须通过上述扫描起始复验与全部锚点校验外，**必须确认核验时刻磁盘实时文件的最末完整 `\n` 行结束偏移等于已扫描 `probeOffset`**；若存在尚未扫描的新增完整行（或扫描中途发生缩容需重扫），先在剩余预算内补读/重扫，无法在预算内完成或检出 `SawBYOM=true` 时一律禁止写入具名订阅快照与触发自动同步！
  - **Pi 每叶单调 `stateRevision` + 正/反向任意深度祖先证明（闭合 R6-M01/R7-m02）**：
    - `daemon/protocol.go` 的 `hello`/`render_result` 透传 `sessionStateRevision`、`sessionSourceGen`、`sessionLeafEntryId`；`adapters/pi/state.ts` 监听 `session_start`（含 `reason: "switch"|"fork"|"resume"`）与 `session_tree` 并维护 `sessionGeneration`。
    - **`refreshUsageFromBranch()` 产出正/反向精确祖先证明**：在已有完整 `getBranch()` 扫描中，除最近 64 个祖先 `recentAncestorIds`（快路径）外，正向检查 `baseLeafEntryId` 是否出现于当前完整分支链产出 `{baseLeafFoundAtDepth int (-1 表示不在分支上), baseLeafPrefixHash string, branchScanComplete bool}`；当 `baseLeafFoundAtDepth == -1` 且 `baseLeafEntryId != ""` 时，进一步调用 Pi 官方 `getBranch(baseLeafEntryId)` 做反向检查，产出 **`{targetIsBaseAncestor bool, reverseScanComplete bool}`** 区分“回退至旧祖先”与“真正分叉”。
    - **Daemon / `CostResolver` 裁决（规则 ③ 严格先于规则 ④）**：每次成功提交叶前进或分支切换递增 **`disk.StateRevision++`**：① 同叶恢复（`leafEntryId == disk.LastLeafEntryId && branchPathHash == disk.LastBranchPathHash`）→ 零 `SourceGen` 递增、零重算；② 同分支任意深度前进（`req.baseStateRevision == disk.StateRevision && req.baseLeafEntryId == disk.LastLeafEntryId && branchDepth > disk.LastBranchDepth`，且满足 `disk.LastLeafEntryId ∈ recentAncestorIds` 或 `(baseLeafFoundAtDepth == disk.LastBranchDepth && baseLeafPrefixHash == disk.LastBranchPathHash)`）→ 正常增量，`StateRevision++`、`SourceGen` 严格不变；③ 过期/延迟兄弟分支或回退旧祖先（`req.baseStateRevision < disk.StateRevision` 或 `req.baseLeafEntryId != disk.LastLeafEntryId` 或 **`targetIsBaseAncestor == true`** 或反向证据不足 `reverseScanComplete == false`）→ 确定性拒收；④ 已授权真实分叉（`req.baseStateRevision == disk.StateRevision && req.baseLeafEntryId == disk.LastLeafEntryId` 且 `branchScanComplete == true && baseLeafFoundAtDepth == -1 && reverseScanComplete == true && !targetIsBaseAncestor`）→ 递增 `SourceGen++` 与 `StateRevision++` 从零重算并授权账本调整！
- **因果链式 FIFO Outbox 与定点整数 `int64` nanoUSD 归档账本（彻底闭合 R7-M01）**：
  - **链式 FIFO Outbox 与前缀幂等**：`<cacheDir>/cost-state/<host>-<hash12>.json`（256 文件 / 14 天；清理器严禁淘汰含非空 `PendingLedgerCommits` 的文件）持久化 `LastOutboxCommitID` 与有序 `PendingLedgerCommits`。`CostLedger.ApplyOutboxBatch` 锁内先幂等确认开头连续的 `CommitID ∈ AppliedCommitIDs` 前缀，再对首个未应用条目校验 `PrevCommitID == session.LastAppliedCommitID` 顺序落盘并回清 Outbox。
  - **版本隔离 `daily-cost-v2.json`、定点整数 `int64` nanoUSD 算术与跨会话 100% 位级收敛（闭合 R7-M01）**：
    - 落盘 `daily-cost-v2.json`（旧 `daily-cost.json` 作只读导入种子；遇未来 `schemaVersion > 2` 拒覆盖），维护全局单调 `NextConfigSeq` 与纯磁盘 `ConfigLineage[domainKey]{LastSeq, CurrentFileHash}`（`GatewayHost` 绑定 `BoundChannelHost`）。
    - **全账本定点整数 `int64` nanoUSD（`1 USD = 1_000_000_000 nanoUSD`）**：任何外部 `float64` 费用在进入 `CostLedger` 边界时一次性定点量化为 `nano := int64(math.Round(usd * 1e9))`；所有活跃会话 `TotalNano`、`PrunedHistoricalNano`、`DayContribution.Nano`（多日等比下调余数 1 nano 确定性归入最新保留日，精确守恒 `PrunedHistoricalNano + sum(DayBreakdown[*].Nano) == TotalNano` 零浮点误差！）、归档 `RetainedDaysNano map[string]int64`、`UnappliedCreditNano` 以及共享 `days[d][k]` / `days[d]["_overflow"]` **全部执行精确 `int64` 整数加减**；汇总输出时按精确整数总和转为 `float64(totalNano) / 1e9`（`%.2f` 展示采用确定性定点四舍五入），**彻底消除 IEEE-754 binary64 加法结合律误差导致 `(1.50 - 1.00) + 0.005`（`$0.51`）与 `(1.50 + 0.005) - 1.00`（`$0.50`）的一美分排列分歧**！
    - **归档水位每会话独立 `RetainedDaysNano`**：`maxTrackedSessions = 8192`，超限归档记入 `ArchivedSessionWatermarks`（上限 16384），每条持久化 `{TotalNano, UnappliedCreditNano, UpdatedAtUnix, RetainedDaysNano map[string]int64}`（随 14 天裁剪移除超龄日）：① 达第 16385 条按最旧 `UpdatedAtUnix` 淘汰（失水位会话回归按基线 `0` 记今日，显式披露 >16384 边界）；② 已归档会话 X 向下校正（`deltaNano < 0`）仅倒序扣减 X 自身的 `X.RetainedDaysNano[d]` 并等额整数扣减 `days[d]["_overflow"]`，超出 `sum(X.RetainedDaysNano)` 的剩余负额持久化至 `X.UnappliedCreditNano`，更新 `X.TotalNano = newTotalNano`；③ 后续增长（`deltaNano > 0`）先整数抵消 `UnappliedCreditNano`，净余同步加入 `RetainedDaysNano[today]` 与 `days[today]["_overflow"]`。任意多会话任意排列下，账本原始汇总与 HUD 两位小数展示 100% 位级一致！
- **布局无关的 Agy 非 BYOM 门禁与完整配置/Inspect 管线**：
  - 只要 Agy 存在有效 transcript 源且 stdin 未已标 `api`，凡 `activeSet["quota"]` 为真或 `len(state.Quotas) > 0` 均须先通过上述全分支实时锚点 + 全完整行覆盖的增量 `transcript.Collector` 核验 `!SawBYOM`；无法确认时严禁写入具名订阅配额或触发后台自动同步。同步迁移全部 8 处既有测试（含 `app/v2_render_activity_quota_test.go:85–145`）。
  - `config.ParseConfigPath` 支持点路径与 RFC 6901 `/...`；`ConfigService.Get` 精确整数解码；`LoadEffective` 防同秒等长修改穿透；全链路更新 `CloneProfile`、`WithHostOverride`、`ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`DiffProfile`、`isEmptyProfile`、`Validate*`、`schemas/config.schema.json` 与既有 TUI 往返保留。`InspectService` 注入 `ReadOnlyCacheStore` 零写盘，复用 `app.EvaluateTelemetryReadOnly` 并经 `RedactExternalDTO` 全字段脱敏（含 `agy-<12hex>`，计费始终用原始键）。

## 外部宿主与价格目录格式契约（配脱敏 Fixture 集）

1. **Claude `transcript.jsonl`**：`api-request`（`id`, `timestamp`）；多块 `assistant`（`requestRef`/`requestId`/`uuid`, `apiBlockIndex`, `thinkingDurationMs`, `isApiErrorMessage`, `message.{id,model,stop_reason,content[],usage.*}`，`input_tokens` 不含缓存、`output_tokens` 已含思考）；`cost-state`（`totalCostUSD`, `totalAPIDurationWithoutRetries` ms, `hasUnknownModelCost`, `modelUsage.<model>.*`）。
2. **Codex `rollout-*.jsonl`**：顶层 `{timestamp, ordinal?, type, payload}`；`session_meta`（`id`, `model_provider`, `subagent_history_start_ordinal`）；`turn_context`（`turn_id`, `model`）；`token_usage_record`（`response_id`, `model?`, `usage`, `turn_token_usage`, `thread_token_usage`，`input_tokens` 含缓存、`output_tokens` 含思考）；`event_msg`：`token_count`、`item_completed`、`task_started`、`user_message`、`task_complete`、`turn_aborted`。
3. **Agy 公开 CLI、Hooks 与 Transcript**：`agy login --status`（已登录退 `0` 输出 `Signed in as <email> (...)`，未登录退 `1`）；`agy usage --json`（`status:"SUCCESS"`, `command.data.groups[].buckets[]`）；`transcript.jsonl` `PLANNER_RESPONSE`（`step_index`, `model`, `input_tokens` 不含缓存, `cache_read_tokens`, `cache_write_tokens`, `output_tokens`）；官方 `PreInvocation`/`PostInvocation` Hooks（`conversationId`, `invocationNum`, `initialNumSteps`, `error`, 可选 `stepIdx`）。
4. **公开价格目录（白名单 HTTPS 域名）**：LiteLLM (`https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json`) 与 OpenRouter (`https://openrouter.ai/api/v1/models`)。
5. **脱敏回归 Fixture 集（S01）**：覆盖五类场景（Claude 首个有效块/共享 ID 别名/thinking/cost-state/混合模型；Codex 双序 usage/`thread_token_usage`/复制历史/并行工具区间差/aborted/缺时间戳；Pi 水位推进 vs 字符估算/逐消息 200k 分类/跨越 64/65/80 节点正常前进/同叶恢复与同代次并发兄弟分支拒收/旧 IPC；Agy 70 轮含调用 1 永久丢失缺口与批量核验 2–66/`invocationNum=0`+`initialNumSteps`/开放上界时间护栏与迟到后继 Hook/隐藏 `quota` 含内联桶与新追加完整行 BYOM/换号/未登录；Pricing 单源成功/缺字段/显式 0/非法负值/`16 MiB + 1` 超限/旧缓存）。

## 关键接口与架构契约

- **CLI `agent-hud sync` 完整决策表与退出码**：
  - 命令：`agent-hud sync [--target all|quota|pricing] [--scope <key>] [--config <path>] [--cwd <dir>] [--host <id>] [--force] [--background] [--json]`（双入口注册 `cli.Run` 与 `Runner.Run`）。
  - 严格优先级：`参数校验 (exit 2)` → `硬离线/配置异常（含显式 --config 缺失）Fail-Closed (exit 0, offline:true)` → `目标选择 (未选 target status:"skipped", reason:"not_requested")` → `分项开关 (无 --force 时 skipped)` → `工具检查` → **`同 cacheDir 内核单飞锁 (*.flock, busy → already_running, exit 0)`** → `锁内重读原配置来源 + 策略复核` → **`锁内统一认证前冷却/退避复核（无 --force：已知 --scope 查 quota-<scope>.json；未知作用域查 quota-agy-last.json；命中直接返回 cached/skipped，0 次 login --status！）`** → `确需同步时执行 Agy login --status 前检` → `执行外部命令/HTTP` → `Agy 后检与原子提交（同步更新 quota-agy-last.json 与作用域状态）`。
  - 组合约束：`--target pricing --scope ...` 退 `2`；`--background --force` 退 `2`；后台自动触发必传显式单目标 + `--cwd` + `--host`（CLI 显式配置时一并传 `--config <path>`），绝不传 `all`；非法参数 + `--json` 输出 `{"ok":false,"errorCode":"invalid_args","error":"..."}` 退 `2`；`--target all` 无 `agy` 时 `quota` 记 `skipped(agy_not_installed)`、结果取决于 `pricing`；显式 `--target quota` 遇 `agy_not_installed`/`not_signed_in`/`auth_check_timeout`/`identity_unverified`/`scope_mismatch`/`account_switched` 退 `1`；`--force` 永不绕过离线、配置异常 Fail-Closed 或正在运行的独占锁。
  - `--json` 固定契约：`{"ok":bool,"offline":bool,"pricing":{"status":"updated|cached|skipped|failed","source":string,"models":int,"updatedAtUnix":int64,"reason"?:string,"error"?:string},"quota":{"status":"updated|cached|skipped|failed","host":"agy","scopeLabel":string,"buckets":int,"observedAtUnix":int64,"reason"?:string,"error"?:string}}`（仅白名单安全错误码/说明，零原始 stderr/URL/哈希）。
- **六边形分层与新增端口（严守 `internal/arch_test.go`、零破坏既有端口）**：
  - `internal/domain/hud`：`SpeedInfo`、`SpeedProvenance`、`TokenPricingVector`、`ModelTokenUsage`、`CostInfo.{Source,TrustTier}`、`QuotaBucket.{Authoritative,ResetSource}`、`QuotaObservation`、`Context.{LimitSource,PctSource}`、`GatewayHost`；纯函数 `ProjectQuotaBucket`、`BoundQuotaObservations`、`QuotaBucketOrder`、`ComputeSpeedSummary`。
  - `internal/domain/pricing`：零 IO/零 `net`（含 `net/url`）定价目录、候选链、公式与 `builtin.go` 纯字面量表。
  - `internal/domain/config`：`ParseConfigPath`、`ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`EffectiveNetworkPolicy`、`BehaviorSpec.Offline`、`CostSpec.Source`、`PricingSpec`、`QuotaSpec` 及完整 Clone/Diff/Validate/Empty 管线。
  - `internal/port`：新增 `PricingCatalogStore`、`CostStateStore`（含链式 Outbox）、`PricingPolicyVerifier`、`SyncStateStore`、`QuotaUsageFetcher`、`BackgroundSyncTrigger`、`AsyncCommitQueue`、`SyncUseCase`、`StagingCacheStore`、`ReadOnlyCacheStore`、`ErrWorkspaceConfigInvalid`；可选扩展 `ArbitratedQuotaSnapshotStore`、`VersionedLedgerStore`（含 `ApplyOutboxBatch`）、`InvocationMatchHookStore`；`HookEvent`/`HookSessionState` 追加 `*int` `InvocationNum`/`InitialNumSteps`/`StepIdx` 及 `MatchedHighWatermark`（初值 `-1`）+ 有界已匹配集合与累计器；`daemon/protocol.go` 扩展 `sessionStateRevision`/`sessionSourceGen`/`sessionLeafEntryId` 握手与响应字段。
  - `internal/app`：共享只读 `EvaluateTelemetryReadOnly`（`RenderService` + `InspectService` 复用；同步更新 `cloneCanonicalState`、`cloneSessionSnapshot`、`mergeCollectorResult`、包级 `sampleState`）；`CostResolver` 仅依赖 `port`。
  - `internal/adapter/outbound/{pricing,sync}` 与 `internal/adapter/inbound/cli/root.go`：`buildRenderPipeline`（长驻/短进程双分支）与 `NewDefaultRunner` 统一注入新依赖；同步迁移全部 **8 处**既有回归测试文件（`mcp/deadline_isolation_test.go`、`app/v2_review_concurrency_test.go`、`daemon/server_test.go`、`cache/ledger_concurrency_test.go`、`app/codex_quota_and_ledger_test.go`、`cache/review_fixes_test.go`、`collector/transcript/v2_transcript_test.go`、`app/v2_render_activity_quota_test.go`）至 v2 账本/配额、Cursor v3 与非 BYOM 门禁契约并断言真实持久化/Outbox 状态。
- **拟登记 ADR**：[ADR-0010](../../adr/0010-async-background-sync-tiered-pricing-and-reversible-ledger.md)。

## ADDED Requirements

### Requirement: 全自动跨窗口配额无损集合并仲裁与版本隔离存储

`RenderService` 与 `QuotaSnapshotStore` SHALL 将配额快照升级至版本隔离文件 `quota-snapshot-v2-<scope>.json`（SchemaVersion=2），统一可信相对时间与绝对时间入簇（无时间戳被动相对不烘焙 `now`），在 5 分钟新鲜窗内对每桶 `<= 64` 条去重原始新鲜观测零剪枝原样保留（超 64 条先锁定最新簇投影获胜者，再按确定性全序填满剩余 63 槽），在所有非隔离渲染路径执行连通分量聚类与三层投影（`Authoritative / 更新的 Explicit > Passive`），并在作用域锁内完成原子写盘，同时修复 Codex `ResetAtUnix` 赋值。

#### Scenario: 三/四/五点桥接全排列经过序列化重加载 100% 收敛、桥接过期区分、6 时刻 TTL 与 65 条超限保高水位全成立
- **GIVEN** 场景 A（序列化重加载排列不变量）：分别对 `{1000:90%, 1090:60%, 1180:20%}`（6 排列）、`{1000:90%, 1090:60%, 1180:20%, 1270:10%}`（24 排列）、`1000(auth:25%) + 1100..1400(passive:35%)`（120 排列）与 `{18149:90%, 18151:20%}`（2 排列）逐次落盘并重新加载；场景 B（桥接过期区分）：两组 `A(1000,90%,Saved=600) + C(1180,20%,Saved=600)` 分别配 `B(1090,60%,Saved=600)` 与 `B(1090,60%,Saved=500)` 在 `T=801` 查询；场景 C（6 时刻 TTL 推进）：6 条 `(90%@500..20%@600)` 在 `T=600,801,821,841,861,881` 查询；场景 D（17 条权威保护、混合绝对/相对与同簇 65 条 `90%@500` vs `1..64%@501..564` 超限）
- **WHEN** 经真实磁盘序列化/反序列化执行 `SaveArbitrated`、`Render` 与 `LoadFresh`
- **THEN** 场景 A 全部排列严格收敛（三/四点 `90%`、五点 `25%`、`18149/18151` `90%`）；场景 B `T=801` 分别返回 `90%` 与 `20%`；场景 C 六时刻依次返回 `90/80/70/60/50/20%`；场景 D 全 17 位置权威稳态 `25%`、混合绝对/相对投影 `25%`、65 条超限锁定当前获胜者 `90%`

### Requirement: 同缓存域内核锁先锁查冷再验 Agy 后台单飞同步与确定性 `agent-hud sync` CLI

`agent-hud` SHALL 在已通过非 BYOM 核验（覆盖核验时刻磁盘已存在全部完整行）的 Agy 订阅模式且未离线/无配置异常时，经非阻塞脱离短进程使用同缓存域唯一内核锁 `quota-agy.flock`（`flock`/`LockFileEx`，永久排除出 `.lock` 清扫器），锁内统一在认证前执行冷却/退避检查（已知查 `quota-<scope>.json`、未知查 `quota-agy-last.json`），仅确需同步时执行 `agy login --status`（前检 5s + 后检 5s）与 `agy usage --json`（总预算 45s、冷却 `[60, 120]`s、所有失败锁内更新退避），并提供支持显式 `--config` 缺失 Fail-Closed 与完整决策表的 `agent-hud sync` 命令。

#### Scenario: 同缓存域已知先获锁与未知先获锁双序混合并发均精确 2 认证 + 1 usage、显式 --config 删除 Fail-Closed
- **GIVEN** 场景 A：同 `cacheDir` 同目标账号 10 并发混合请求（已知作用域后台 + 未知作用域无 `--scope` 无 `--force`），分别测试已知先获锁与未知先获锁两种调度序；场景 B：`login --status` 分别退 `1`、超时、无邮箱文本与后检换号；场景 C：`render --config P` 触发后 `P` 改为 `offline:true` 或被删除（`os.ErrNotExist`）；场景 D：`AGENT_HUD_OFFLINE=1` 执行 `sync --force --json` 及非法参数组合
- **WHEN** 并发执行 `Render` 与 `agent-hud sync`
- **THEN** 场景 A 两种获锁序均严格总计调用 **1 前检 + 1 `usage` + 1 后检**且 `SweepOrphans` 不删 `*.flock`；场景 B 精准分类并锁内更新退避；场景 C 改离线与删文件均 Fail-Closed（0 次外部调用）；场景 D 离线退 `0`、非法参数退 `2` 输出 JSON 错误且零敏感泄露

### Requirement: 四端高实时性统一速度遥测与共享只读评估

`agent-hud` SHALL 在纯领域层实现统一速度数学模型与三级实时优先级，覆盖四端（Claude 首个有效内容块 + 共享 ID 别名桥接 + 迟到块差量；Codex `thread_token_usage` 仲裁 + `Union(gen)\Union(tool)` 有效时长；Pi 水位推进 vs 字符估算 + 逐请求分支分类；Agy 按官方 `invocationNum` + `initialNumSteps` 步区间配对与开放上界时间护栏、丢弃歧义样本，经可选 `InvocationMatchHookStore` 锁内先按序处理本批匹配、再推进初值 `-1` 的 `MatchedHighWatermark` 封闭超 32 轮永久缺口），`RenderService` 与只读 `InspectService` 复用共享评估；激活 `speed` 时宽屏合显、`rc.narrow || rc.compact` 降级仅显速率。

#### Scenario: 四端全覆盖、Agy 批量导入 2–66 永久缺口推进不漏样本、全量与增量等价
- **GIVEN** 场景 A（Claude）：`api-request(10000)` + 块 0 空元数据 + 块 1 `thinking(14000, thinkingDurationMs=2500)` 仅带 `requestRef` + 块 2 共享 `requestRef` 补 `message.id` `text(19000, output=750)`；场景 B（Codex）：`token_count` 与 `token_usage_record(thread_token_usage)` 双序、并行 2 工具 10s + 重叠 `Reasoning`/`AgentMessage`；场景 C（Pi）：`turn_start(10000)` → 空 `thinking_start` → 非空 `thinking_delta(10800)` → `text_delta(11800)` → `message_end(16800, output=600)`；场景 D（Agy）：70 轮会话含 `invocationNum=0` 已结算、调用 1 永久丢失，分别测试逐次与**单批同时提交调用 2–66**（共 65 条）后重放调用 1 与早期已结算调用，另含开放上界时间护栏与子代理
- **WHEN** 全量与逐行增量扫描并渲染宽屏（显式含 `speed`）、`rc.compact` 与 `inspect --json`
- **THEN** 场景 A 别名归并零双算、反推 TTFT 标 `estimated`；场景 B 双序等价且并行工具仅按集合差扣除；场景 C 实测 TTFT=`800ms(measured)`、`100 tok/s(measured)`；场景 D 逐次与单批均精准累计 66 条（不跳过 2–34）、随后封闭调用 1 永久缺口使乱序集合 `<= 64`、迟到调用 1 与重放零重复累加、省略 TTFT 且 `inspect --json` 显式输出 `ttftMs:0, ttftProvenance:"unavailable"`；全量与增量等价

### Requirement: 三层实时模型定价、独立窗口覆写与增量/全量区分 `SourceGen` + 链式 Outbox 防历史回算

`agent-hud` SHALL 统一四端 10 维双桶 Token 向量（Codex 扣缓存输入、解析期固化分类、`buckets/transcript/` 游标对齐 14 天），解耦 `overrides[m].contextWindow` 与价格覆写，按四级价格链 + `16 MiB + 1` 超限校验匿名合并 LiteLLM+OpenRouter 精简目录计费，经 `CostStateStore` 持久化双桶 10 维水位、显式区分 `incremental` 与 `full_rebuild` 候选的 O(1) 头尾锚点与单调 `SourceGen`（增量必复验继承 `baseOffset` 锚点且绝不推进 `SourceGen`；Pi 用 `stateRevision` + `recentAncestorIds` + 完整分支基准叶前缀证明支持跨越任意节点数前进不误分叉）与 `PrevCommitID` 因果链式 FIFO Outbox（先幂等确认已应用前缀再验前驱，清理器保护非空 Outbox）。

#### Scenario: 拦截扫描中途缩容与继承失效混合候选、Pi 正反向证明零误重算与 Outbox 前缀幂等
- **GIVEN** 场景 A：仅设 `overrides["gpt-5.4"].contextWindow=400000` + `channelMultipliers["relay"]=0.5`；场景 B（文件扫描定界与五重校验）：① `1000B→2000B` 正常增长；② `disk=8192B`，文件增至 `102400B`，P 读完首块 64 KiB 后宿主原地缩容重写为 `81920B`（第 9 行含 BYOM）后 P 继续读至 EOF；③ `disk=6000B`，旧探测 P 复用 `6000B` 后暂停，Q 推进 `12000B`，截断至 `5000B` 重追加至 `9000B` 后 P 提交；④ `disk=6000B`，P 读 `12000B` 后实时重写不同内容至 `12000B`；场景 C（Pi）：从已提交叶 L 在同分支前进 64/65/80/1000 节点、回退旧祖先（`R→A→B` 回 `R→A`）、真分叉（`R→C`）与同代次并发兄弟分支；场景 D（Outbox 前缀幂等）：Ledger 已落 `c1` 后崩溃重放 `[c1, c2]`
- **WHEN** 执行定价、目录同步与恢复提交
- **THEN** 场景 A 窗口 400k（`LimitSource="override"`）且费用继续乘 `0.5`；场景 B ① 保持 `SourceGen=1`，② 凭 `scanEnd=102400B` 提前 EOF 及 `scanEndTailAnchor` 变化立即废弃混合扫描并重扫检出精确 6560 tokens 与 `SawBYOM=true`，③④ 分别凭 `baseTailAnchor` 与 `probeTailAnchor` 拒收过时候选并正确重建；场景 C 前进 64–1000 节点均保 `SourceGen` 不变，回退旧祖先按规则 ③ 拒收，仅真实分叉授权换代；场景 D 幂等跳过 `c1` 顺序应用 `c2`（`D1=$1.25, D2=$0.25`）

### Requirement: 版本隔离、纯磁盘全局单调 `ConfigSeq` 与定点整数跨会话收敛账本 v2

`CostLedger` SHALL 持久化至版本隔离文件 `daily-cost-v2.json`（旧 `daily-cost.json` 作只读导入种子），内部全部金额统一采用定点整数 `int64` nanoUSD（`1 USD = 1e9 nanoUSD`）精确加减，以纯磁盘 `ConfigFileHash` + 账本全局单调 `NextConfigSeq` + 锁内实时重验替代 mtime，记录逐日 `DayContribution{Nano, Overflowed}`、`PrunedHistoricalNano`、`LastAppliedCommitID`/`AppliedCommitIDs` 与每会话带稀疏 `RetainedDaysNano` 自身抵扣及 `UnappliedCreditNano` 负余额守恒的 `ArchivedSessionWatermarks`（16384 上限），保持跨会话任意排列下原始账本汇总与 HUD 两位小数展示均位级一致，并支持 `memVersion`/`flushedVersion` 无锁刷盘零丢更新、短进程关键校正即时落盘与 `PreviewSessionCost` 零副作用等价。

#### Scenario: 定点整数消除 `$1.50/$0.005` 浮点一美分分歧，两归档会话双排列原始汇总与 HUD 两位小数 100% 一致
- **GIVEN** 场景 A：同秒改配置、删工作区、undo 或撤销 `override(4)`、跨两个工作区配置域演进，旧进程 P1 先后 `Flush`/`Record`，另测双进程不同 `ANTHROPIC_BASE_URL`；场景 B：周期 `FlushWithContext` 拷贝 V1 释锁后并发写入 V2；场景 C（归档单会话与双排列整数守恒）：① 单会话 X（昨日 `$10`）在今日 `_overflow` 为 `$0/$1/$4` 及昨日裁出下执行 `$10→$6→$10`；② 固定 `2026-12-14`，X（`12-07=$10`）与 Y（`12-07=$1`）按 `X→Y` 与 `Y→X` 执行 X 校正 `$10→$6` 与 Y 增长 `$1→$5`；③ **浮点精度排列用例**：今日 `_overflow=$1.50`，已归档 X 今日 `$1.50→$0.50`（`-$1.00`）与 Y（`12-07=$0.005`→今日 `+$0.005`）分别以 `X→Y` 与 `Y→X` 执行；另测第 16385 条淘汰与 v1 原 `_overflow` 重现；场景 D：短进程间隔 5s 发生高可信校正退出
- **WHEN** 并发执行 `ApplyOutboxBatch`/`RecordSessionCost`、`PreviewSessionCost`、`FlushWithContext` 与 `Summarize` 并按 HUD `%.2f` 格式化
- **THEN** 场景 A 磁盘配置合法切换推进全局 `NextConfigSeq` 生效且拦截 P1，渠道环境零乒乓；场景 B V2 不被 V1 覆盖且 `dirty=true`；场景 C ① 精确整数守恒，② 双排列均得 `12-07=$7`、`12-14=$4`、`Today=$4`、`Week=$4`、净额 `$11`，③ **双排列精确得 `505_000_000 nanoUSD`（`$0.505`），原始汇总与 HUD `%.2f` 展示均为 `$0.51` 零一美分差异**；场景 D 短进程即时落盘无丢失

## MODIFIED Requirements

### Requirement: 并发隔离、延迟提交与非阻塞退出（改自 `.spec-dev/2026-12-13-02-stability-self-heal-and-host-fidelity/spec/stability-self-heal-and-host-fidelity-design.md`；补齐全组件暂存视图、严格分线程原子获胜门、零盘 `RenderFallback`、退出边界与全 8 处回归迁移）

长驻 MCP `PrepareRender` SHALL 向全部采集器与 `CustomSegmentRunner` 注入请求级 `StagingCacheStore`（禁止写盘与 `.last-prune`、未缓存 custom shell 仅获胜后后台执行、Stale 后台刷新延迟至 `Commit()`）；获胜分支 SHALL 在 `cancel()` 前原子复核 `ctx.Err()==nil && !closing && now.Before(absDeadline)` 与分线程 `reqSeq > frames[threadKey].seq` 后仅执行非阻塞内存更新与 `AsyncCommitQueue` 投递；`RenderFallback` SHALL 100% 零磁盘读取；MCP 与 Daemon 共用 450ms 关闭协调器为版本化无锁 `CostLedger.FlushWithContext` 固定预留 ≥150ms（持久化前双满锁/队满按 `<= 500ms` 优先有界放弃；Outbox 落盘后保证下次无损重放）；同步将全部 8 处既有回归测试迁至 v2/v3 与非 BYOM 门禁契约并验证真实持久化/Outbox。

#### Scenario: 满锁竞争、截止时刻相等拦截、冷缓存零盘降级与全 8 处 v2/v3 回归断言通过
- **GIVEN** ① 仅 `daily-cost-v2` 持锁（`cost-state` 可写）vs 两者同时持续持锁至超 EOF 预算；② 真实 `FileCache + Transcript + CustomSegmentRunner + 慢采集器` 触发 `PrepareRender` 超时；③ 结果就绪时 `now == absDeadline`；④ 冷缓存超时进 `RenderFallback`；⑤ 周期 Flush 竞态并发 Record V2
- **WHEN** 执行 MCP `resources/read`、Daemon 退出、EOF 关闭与全套 8 处回归测试
- **THEN** ① 获胜响应 <= 250ms，单锁时 Outbox 落盘可重放，双满锁仍 <= 500ms 干净退出；② 超时前后磁盘字节级零变化且未缓存 custom shell 0 次；③ `now == absDeadline` 严格拒收不提交；④ 冷缓存 `RenderFallback` 零磁盘 IO 且 <= 250ms；⑤ 无锁刷盘保留 V2 且全 8 处回归测试断言真实账本/Outbox/游标 v3/非 BYOM 门禁状态

### Requirement: 可见模块前置裁剪与增量缓存复用（改自 `.spec-dev/2026-12-13-02-stability-self-heal-and-host-fidelity/spec/stability-self-heal-and-host-fidelity-design.md`；补充条件定价与布局无关且覆盖全部完整行的 Agy 非 BYOM 门禁、Codex thread 源识别及完整闭环 SWR 单飞穿透）

`RenderService` 在 `RequiredBy()` 未命中时 SHALL 继续跳过外部采集器，但除 `#1` 既有条件外：① 当 `cost` 激活且存在有效源（含 Codex 有效 thread ID）且需分模型明细（命中价格覆写/倍率、`cost.source=="catalog"`、第三方网关、宿主缺费用、模型带网关前缀、`CostState` 记有未知模型或非已知官方 Claude 模型）；② 当 Agy 存在有效 transcript 源、stdin 未标 `api` 且`activeSet["quota"]` 为真或 `len(state.Quotas) > 0`（布局无关的订阅写入/同步门禁）时 SHALL 条件触发 `transcript.Collector`，并要求核验结果覆盖磁盘此时已存在的全部完整 `\n` 行（发现未扫描追加完整行先补读，无法补读或检出 BYOM 时一律禁写具名订阅快照与禁同步）；长驻 `SWRCoordinator` SHALL 记住 `resolvedFilePath`，保持 `activeProbe` 槽至探测真正退出，对 `fileChanged && colCtx >= 25ms` 且熔断关闭时单飞前台穿透，游标提交严格遵循增量/全量候选区分与 `SourceGen` 单调保护。

#### Scenario: 零采集布局跳过 transcript、隐藏 quota 与追加未扫描 BYOM 行均准确隔离、Codex 穿透无竞态
- **GIVEN** 场景 A：`RequiredBy()` 全未命中的窄屏已知官方直连 Claude（`CostState` 无未知模型、已报确定费用、无价格覆写）；场景 B：① Agy 布局仅激活 `model`（`quota` 隐藏），stdin 含账号、`plan_tier=PRO` 与旧内联桶而 transcript 含 `MODEL_*_BYOM`；② P 扫至 `12000B` 得 `SawBYOM=false` 后提交前宿主追加完整 `MODEL_ALPHA_BYOM` 行至 `13000B`；③ 无有效 transcript 证明的 Agy 账户场景；场景 C：Codex MCP 连续追加 rollout 与后台刷新并发到达
- **WHEN** 执行 `Render` 与并发 MCP 轮询
- **THEN** 场景 A `transcript` 调用 `0` 次；场景 B ① 检出 BYOM 清桶禁写禁同步，② 发现 `13000B > 12000B` 未扫描完整行先补读检出 BYOM（或超时无法补读时直接禁写禁同步），③ 无证明禁写；场景 C 单飞无双协程并发读、落后等待者补读、失效增量候选永不污染磁盘

### Requirement: 跨端配额快照共享与日费用账本并发安全（改自 `.spec-dev/2026-12-13-02-stability-self-heal-and-host-fidelity/spec/stability-self-heal-and-host-fidelity-design.md`；升级为版本隔离无损集合并仲裁、同缓存域 `quota-agy.flock` 同步与跨会话收敛账本 v2）

`RenderService`、`QuotaSnapshotStore` 与 `CostLedger` SHALL 保留 `#1` 四宿主访问矩阵与 `(providerScope, billingMode, accountScope)` 隔离，升级配额至版本隔离 `quota-snapshot-v2-<scope>.json` 64 条内无损集合并半格仲裁与同缓存域 `quota-agy.flock` 先锁查冷再验 Agy 同步，升级账本至版本隔离 `daily-cost-v2.json` 支持纯磁盘全局单调 `ConfigSeq` 校正、链式 Outbox 跨午夜恢复、逐日溢出归属、每会话独立稀疏归档抵扣与历史裁剪守恒。

#### Scenario: 跨宿主共享与多账号隔离零回归，随机排列并发仲裁与账本回归全通过
- **GIVEN** Claude↔Pi 共享 `provider-anthropic`、Codex↔Pi 共享 `provider-openai`（含 Codex `ResetAtUnix`、保留 `openai-codex` 独立）、Agy 账号 A/B（配已验证非 BYOM transcript）隔离；并发多窗口随机排列与高可信校正
- **WHEN** 启用 `-race` 执行随机排列与并发落盘
- **THEN** 既有隔离零回归，配额与账本在所有排列下确定性收敛且零数据竞争

### Requirement: 整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写（改自 `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`；扩展完整定价/配额/离线管道、双语法路径与解耦 Fail-Closed 安全锁）

`domain/config` 与 `jsonc.Store` SHALL 全链路扩展 `CloneProfile`、`WithHostOverride`、`ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`DiffProfile`、`isEmptyProfile`、`Validate*`、`ParseConfigPath`、`ConfigService.Get` 与 `schemas/config.schema.json` 支持 `behavior.offline`、`cost.source`、解耦窗口与价格的 6 字段 `pricing.overrides`、`pricing.channelMultipliers`（`[0, 100]`）与 `quota.{agyAutoSync,agySyncCooldownSec}`（`[60, 120]`），升级 `LoadEffective` 缓存防同秒等长修改穿透；工作区（根层与 `hostOverrides`）严禁放宽全局离线/刷新开关，任何全局或工作区配置异常（含显式 `--config` 缺失）均强制 `EffectiveNetworkPolicy.Offline = true`（保留可用全局显示配置）；既有 TUI 修改无关字段不得丢失新增配置与注释。

#### Scenario: 工作区损坏时保留全局显示且强制零联网、双语法路径与 TUI 保存往返无损
- **GIVEN** ① 全局允许联网、工作区原设 `offline=true` 后损坏；② 全局 `offline=true`、工作区（根层与 `hostOverrides.claude`）试图放宽；③ 全局损坏无 undo；④ 同秒等长修改配置；⑤ 点路径与 RFC 6901 `/pricing/overrides/foo.input`、免费 `0` 值及 TUI 编辑无关字段
- **WHEN** 执行 `LoadEffective`、`Set`/`Unset`、`DiffProfile`、`SaveDraft` 与 `Get`
- **THEN** ① 保留全局显示配置且 `EffectiveNetworkPolicy.Offline == true`（HTTP 与同步调用 0 次）；② 忽略放宽并产出完整路径 `SecurityWarning`；③ 回落预设且强制离线；④ 缓存不陈旧；⑤ 往返无损、保注释与大整数精度

### Requirement: 渲染会话快照持久化与溢出详情检查弹窗（`agent-hud inspect` / `-p`）（改自 `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`；只读采集零写入、共享遥测评估与全链路 DTO 脱敏）

`InspectService`、`tui/inspect.go` 与 `FormatInspectPlain` SHALL 向补采采集器注入 `ReadOnlyCacheStore`（零游标写入/零 `.last-prune`）并复用 `app.EvaluateTelemetryReadOnly` 保持与 Render 一致，在 TUI 与 `--plain` 均展示更新后的五语 `inspect.quota.note`，显式输出 `SpeedInfo`（含 `ttftMs`/`ttftProvenance`）与 `CostInfo` 来源，并经统一 `RedactExternalDTO`（覆盖 `ListSessions`、`InspectReport`、`ModelUsage` 展示副本及错误文本）彻底屏蔽明文邮箱、凭据、原始 stderr、`AccountEmailHash` 与 `agy-<12hex>`。

#### Scenario: inspect 全链路零磁盘写入、与 Render 遥测一致且全字段零敏感泄露
- **GIVEN** 含故意注入邮箱、Bearer、API key 与 `agy-0123456789ab` 的会话快照、新追加 transcript 与多会话列表
- **WHEN** 执行 `agent-hud inspect --plain`、`--json` 与 TUI 渲染
- **THEN** 磁盘缓存/游标文件字节级零修改，速度/费用与 Render 一致，输出更新后的 `inspect.quota.note`，全部输出不含任何敏感信息与 `agy-<12hex>` 且内部计费不因脱敏碰撞

### Requirement: 统一 CLI 渲染、预览、绑定与诊断（改自 `.spec-dev/2026-12-13-02-stability-self-heal-and-host-fidelity/spec/stability-self-heal-and-host-fidelity-design.md`；新增 `sync` 子命令、五语 README/词典同步与完整架构/不变量门禁）

统一 CLI SHALL 在 `cli.Run` 与 `Runner.Run` 双入口注册 `agent-hud sync`（严格遵循先锁查冷再验决策表与 `0`/`1`/`2` 退出码），同步更新五语 `locales/*.json`、五语 `README*.md`、Schema 描述与 CLI 帮助，保持 `render`/`hook` 恒退 `0`、真只读 `doctor`、五语键 100% 对齐、`internal/arch_test.go` 六边形门禁、全 8 处 v2/v3 回归断言更新、脱敏 5 宿主 fixture、排列不变量测试与 `-race` 全部通过。

#### Scenario: sync 双入口、五语 README/词典对齐、架构门禁、排列不变量与 race 测试全通过
- **GIVEN** 合法与非法参数的 `sync` 调用、更新后的五语词典/README、脱敏 fixture 与全量并发/架构测试集
- **WHEN** 运行 `go test -race ./...`、`node --test adapters/pi/__tests__/*.test.ts` 与六平台 `CGO_ENABLED=0` 构建
- **THEN** 全部门禁通过，零架构违规与业务 `init()`，五语词典键完全一致
