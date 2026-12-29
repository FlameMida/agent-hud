# ADR-0014: 四宿主有效上下文预算对账、零依赖只读 SQLite/WAL 遥测与扩展 Daemon 环境白名单

**Status**: Accepted (2026-12-29)
**Supersedes**: ADR-0010

*本 ADR 整体取代 [ADR-0010](0010-async-background-sync-tiered-pricing-and-reversible-ledger.md)（完整重述并正式延续 `ADR-0010` 中全部仍然有效的热路径零同步网络、Fail-Closed 离线解耦、配额 v2 无损集合并、账本 v2 定点整数因果 Outbox、四级实时定价、定界扫描 `SourceGen` 与严禁窃取宿主机密凭据红线，仅将其中「一律禁止读取 Antigravity 私有 `conversations/*.db`」的旧条文收窄修订为「在零凭据与 Zero-Mutation 红线下默认允许通过零依赖纯 Go 解析器只读采集对话指标表 `gen_metadata`/`steps` 并支持单调关闭」），同时增补修订 [ADR-0011](0011-unified-layout-ir-degradation-and-explicit-theme-overrides.md) 第 1 条的 Daemon 5 键环境白名单（增放行非敏感路径键 `PI_CODING_AGENT_DIR`），完整保留 [ADR-0001](0001-go-hexagonal-core-with-host-shims.md) 六边形边界、`CGO_ENABLED=0` 静态单二进制、零新增第三方依赖与 [ADR-0013](0013-cross-platform-managed-path-and-silent-self-update.md) 全局两层无环锁序。*

Antigravity CLI（v1.5.30+）与 Claude Code（v2.1.336+）已将官方 `statusLine` 的 `used_percentage` 对齐至「有效自动压缩上限」而非原始物理窗口，而 Pi（`contextWindow - reserveTokens`）与 Codex CLI（`min(limit, 90% * context_window)` 及压缩后 `last_token_usage.total_tokens` 估算）也各自存在不同的自动压缩语义；同时，Agy 官方 `statusLine` JSON 缺失有效 `ctxMax`、Orchestrator `planner`/`executor` 双角色瓶颈、10 类精确 `TokenBreakdown`、压缩摘要文本与原生 `ttft`/`stream` 耗时，若继续一律禁读 `conversations/<convId>.db`，Agy 在有效预算模式下大多只能退化为纯 `%`。而若引入 `modernc.org/sqlite` 或 `ncruces/go-sqlite3`，不仅明显膨胀 13.4 MB 的静态单二进制体积，还因标准 SQLite 引擎打开 WAL 模式库时会创建 `-shm` 或触发写回而必须整库拷贝至 `/tmp`。决定：

1. **完整延续 `ADR-0010` 仍有效的全部核心契约**：
   - **热路径零同步网络与 Fail-Closed 离线解耦**：`render`/`hook`/`mcp`/`inspect` 严禁同步网络或同步等待外部 `agy` 进程；联网仅由脱离短进程 `agent-hud sync` 在同缓存域内核锁 `*.flock` 内完成；工作区 `.agent-hud.jsonc` 仅允许单调收紧，任何配置加载/解析异常（`loadErr != nil`，含 `ErrWorkspaceConfigInvalid`、`ErrConfigRecoveredFromUndo` 与显式 `--config` 缺失 `os.ErrNotExist`）一律强制 `EffectiveNetworkPolicy.Offline = true`。
   - **配额 v2 无损集合并与账本 v2 定点整数因果 Outbox**：延续 `quota-snapshot-v2-<scope>.json`（5 分钟内每桶 `<= 64` 条无损集合并 + 连通分量聚类投影）与 `daily-cost-v2.json`（定点整数 `int64` nanoUSD、纯磁盘 `ConfigFileHash` + `NextConfigSeq`、`PrevCommitID` 因果 FIFO Outbox、归档每会话稀疏抵扣与无锁刷盘 450ms 关闭协调）。
   - **四级实时定价、解耦窗口覆写、定界扫描 `SourceGen` 与零凭据红线**：延续 10 维双桶 Token 向量、与 `cost.enabled` 完全解耦的 `pricing.overrides.<m>.contextWindow` 物理窗口解析、O(1) 头尾锚点定界扫描 `SourceGen` 与 Pi 分支祖先证明；**严禁读取任何宿主的 OAuth、Cookie、Token 或账户凭据文件**。
2. **建立四宿主统一有效上下文预算对账与可配置物理口径**：
   - 新增 `context.budgetMode`（`"autoCompact"` 默认 | `"physical"`，支持全局、工作区与 `hostOverrides.<host>`）。两段式求值先解耦解析 `PhysicalLimit`，再由无 IO 纯领域函数 `hud.ReconcileContextBudget` 按各宿主官方压缩规则与宿主 `used_percentage` 对账投影 `Context` 与 `ContextDiagnostics`（取代 `2026-12-25-02` spec 中 Agy 仅物理窗口口径），冷启动、切模型或失配时诚实降级为纯 `%`，绝不拿物理窗口伪装有效上限或通过 `used_percentage × limit` 反推虚假 `used`。
3. **以零新增依赖的纯 Go Zero-Mutation 只读 SQLite3 B-tree + WAL 与 Protobuf 解析器采集 Agy 对话指标（修订 `ADR-0010` 禁读条文）**：
   - 新增 `behavior.agyLocalDb`（`*bool`，默认 `true`，支持全局与 `hostOverrides.<host>`；工作区 `.agent-hud.jsonc` 仅允许单调收紧 `true → false` 并对放宽记录 `config.SecurityWarning`；任何配置 `loadErr != nil` 均 fail-closed 关闭）。
   - `agydb` 仅只读解析 `<agyCLIDir>/conversations/<convId>.db` 的常规 rowid 表 `gen_metadata` 与 `steps`：POSIX 使用 `O_RDONLY | O_NOFOLLOW` + `fstat` dev/ino 校验（Windows 使用 `Lstat` 重解析点 + `EvalSymlinks` 目录约束），按 SQLite3 官方文件格式与 WAL 规范校验 header salt 与累积 checksum 叠加已提交帧并忽略未提交尾帧，前后校验 `.db`+`-wal` 文件版本快照防撕裂（最多重试 4 次、200ms / 128 MiB 有界）；**永不在宿主目录创建/修改 `-shm`/`-wal`/`-journal`，永不向 `/tmp` 拷贝整库**；遇 `WITHOUT ROWID`/虚拟表/非 UTF-8/非空 `-journal` 或 Protobuf 异常一律 fail-closed 静默降级至现有 `stdin + transcript.jsonl`。
   - 增量缓存仅持久化数值与脱敏元数据（绝不落盘摘要正文或原始错误文本）至受管 `FileCache` bucket `"agydb"`（同步登记于 `file_cache.go` 与 `paths/sweeper.go` 的 `managedCacheBuckets`，严守 `L2 → 条纹锁 → 条目 .lock` 锁序），并在 `SWRCoordinator` 通过联合 `.db` + `-wal` 变更签名实现 WAL 追加即时穿透。
4. **增补修订 `ADR-0011` 第 1 条的 Daemon 环境白名单（5 键 → 6 键）**：
   - `adapters/pi/client.ts`（`DISPLAY_ENV_ALLOWLIST`）与 `internal/adapter/inbound/daemon/server.go`（`allowedDaemonEnvKeys`）同步放行非敏感路径变量 `PI_CODING_AGENT_DIR`，使共享 Daemon 下的 `host/pi/normalizer.go` 可定位 Pi 全局 `settings.json` 中的 `compaction` 配置；其余环境变量（含全部 API Key/凭据）继续严格拒收。

被否方案：
- **引入 `github.com/ncruces/go-sqlite3`（v0.39.1 `wasm2go`）或 `modernc.org/sqlite`**：虽然提供完整 SQLite 引擎，但会显著增大 13.4 MB 静态二进制体积（前者嵌入 ~4.9 MB 生成代码且每连接独立沙箱内存，后者依赖树最重且须锁死 `modernc.org/libc`），且两者直接打开 WAL 库均会写 `-shm`，被迫引入 `/tmp` 整库拷贝与孤儿目录清扫机制。
- **继续全面禁读 Agy `conversations/*.db`**：在四端默认对齐有效自动压缩上限后，Agy 无 DB 时大多退化为纯 `%`，无法获得 Orchestrator 双角色上限、压缩后固定开销+摘要估算、10 类精确分项与原生实测 TTFT/stream 速率。
- **为 Claude Code / Codex 引入本地 OTLP 监听端口以获取精准 TTFT**：违背 `ADR-0004` 零常驻后台服务原则并要求侵入宿主遥测配置，改以按宿主本地只读能力诚实分层。
