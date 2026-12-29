# ADR-0010: 热路径零同步网络、后台内核锁单飞同步、三层实时定价与定点整数可逆账本

**Status**: Superseded by [ADR-0014](0014-four-host-effective-context-and-readonly-agy-db.md) (2026-12-29)

*本 ADR 显式修订项目早期“绝对零网络”文档口径，并增补 [ADR-0003](0003-jsonc-lossless-config-and-project-command-guard.md)（工作区安全锁）、[ADR-0004](0004-companion-ipc-daemon-and-pi-async-bridge.md)（零常驻后台进程）、[ADR-0006](0006-charm-v2-tui-optimistic-jsonc-and-session-snapshots.md)（乐观锁 JSONC）与 [ADR-0009](0009-domain-swr-decoupled-mcp-deadline-and-verified-self-heal.md)（MCP 250ms 硬截止、500ms EOF 退出与 SWR），完整保留既有六边形边界、`CGO_ENABLED=0` 静态单二进制、零常驻后台与工作区安全锁红线。*

多窗口配额互踩、Agy 订阅配额被动刷新滞后、模型价格与上下文窗口静态漂移、三方渠道折扣失真以及原 `CostLedger` 单向 `if prev > newVal` 锁死问题，已无法仅靠本地静态表与单次覆盖缓存解决。决定：

1. **修订“零网络”口径为“渲染热路径严格零同步网络，后台异步目录/配额刷新默认开启且可 Fail-Closed 离线关闭”**：
   - `render`、`hook`、`mcp` 与 `inspect` 热路径严禁发起同步 HTTP 请求或同步等待外部 `agy` 进程；所有联网仅经由非阻塞脱离短进程 `agent-hud sync`（单次退出、无常驻进程）完成，且默认可用 `behavior.offline` / `AGENT_HUD_OFFLINE=1` / 分项开关（`pricing.autoRefresh`、`quota.agyAutoSync`）关闭。
   - **显示配置与网络许可解耦（Fail-Closed）**：拆分 `config.ApplyGlobalProfile` 与受限 `config.MergeWorkspaceOverlay`，工作区在根层或 `hostOverrides.<host>` 均不得放宽全局离线或关闭刷新开关；任何全局或工作区配置解析/读取/校验异常（含 `ErrWorkspaceConfigInvalid`、`ErrConfigRecoveredFromUndo` 及显式 `--config <path>` 缺失 `os.ErrNotExist`）一律强制 `EffectiveNetworkPolicy.Offline = true`，绝不 fail-open 联网。
   - **同缓存域内核锁单飞与 Agy 非交互双检**：定价与 Agy 同步在共享同一解析后 `cacheDir` 的进程集合内使用 OS 内核文件锁 `*.flock`（Unix `syscall.Flock` / Windows `LockFileEx`，永久排除出 `paths.SweepOrphans` `.lock` 清扫），持锁后统一在认证前检查冷却/退避（已知作用域查 `quota-<scope>.json`，未知查 `quota-agy-last.json`），确需同步时方执行 `agy login --status`（前检 5s）→ `agy usage --json` → `agy login --status`（后检 5s）（总预算 45s、冷却 `[60, 120]`s、所有失败锁内退避、Unix `Setsid` + 异步 `cmd.Wait()` 回收 / Windows `CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP`）。公开 `agy usage --json` 暂未携带账号 ID，前后双检可可靠拦截未登录、错绑与单向 `A→B` 换号，但不宣称能排除对抗性 `A→B→A` 往返切号或未来 CLI 弹窗变化；高敏感场景可禁用 `quota.agyAutoSync`。
2. **版本隔离配额无损集合并（v2）与定点整数可逆账本（v2）**：
   - **配额 `quota-snapshot-v2-<scope>.json`（SchemaVersion=2）**：保留 `#1` 四宿主隔离与跨宿主 Provider 共享，将旧 `quota-snapshot-<scope>.json` 作一次性只读迁移种子（`legacy_v1`）。在 5 分钟新鲜窗内对每桶 `<= 64` 条去重原始新鲜观测执行**零剪枝集合并**（天然满足交换律、结合律与幂等律，完整保全部桥接点与未来多步 TTL 替补投影；超过 64 条病理突发先锁定最新簇当前投影获胜观测，再按确定性全序填满剩余 63 槽），以连通分量聚类与 `Authoritative / 更新的 Explicit > Passive` 投影替代旧覆盖逻辑。
   - **账本 `daily-cost-v2.json`（SchemaVersion=2）**：全部内部金额在入口边界一次性量化为**定点整数 `int64` nanoUSD（`1 USD = 1e9 nanoUSD`）**精确加减（彻底消除 IEEE-754 浮点结合律引起的一美分排列分歧）；以纯磁盘 `ConfigFileHash` + 账本全局单调 `NextConfigSeq` + 锁内实时重验替代文件 mtime 授权高可信向下校正（进程局部渠道 `GatewayHost` 绑定至会话 `BoundChannelHost` 防跨进程乒乓）；引入 `PrevCommitID` 因果链式 FIFO Outbox（`CostStateStore` 持久化 + 账本先幂等确认已应用连续前缀再校验前驱）处理跨午夜与崩溃恢复；归档水位 `ArchivedSessionWatermarks`（16384 上限）按每会话独立稀疏 `RetainedDaysNano` 与 `UnappliedCreditNano` 抵扣，保证多会话任意排列下原始汇总与两位小数 HUD 展示位级一致；`memVersion`/`flushedVersion` 实现无锁刷盘与 MCP/Daemon 450ms 统一关闭协调（保留 `<= 250ms` MCP 响应与 `<= 500ms` EOF 退出优先于未持久化内存增量）。
3. **四级实时定价、解耦窗口覆写与 O(1) 定界扫描 `SourceGen` 防历史回算**：
   - 统一四端 10 维双桶 Token 向量（`Normal`/`LongContext` × 5 维，解析期固化分类，对齐 14 天游标保留）；将 `pricing.overrides[m].contextWindow`（窗口优先级 `override > host > model_tag > catalog > builtin > unknown`）与价格覆写完全解耦；四级价格链（单字段覆写 → 渠道倍率 × 基准价 → 24h 匿名合并 LiteLLM+OpenRouter 精简目录，解压后读 `16 MiB + 1` 字节防内存放大与白名单 HTTPS 重定向 ≤3 跳 → 纯 Go 字面量 `builtin.go`）结合 `CostState` 按增量 10 维 Token 锁定已定价历史，杜绝目录刷新静默回算历史费用。
   - 文件扫描前固定 `scanEnd` 及 `scanEndTailAnchor` 并以 `io.LimitReader` 严格定界，显式区分 `incremental`（五重锚点校验、绝不推进 `SourceGen`）与 `full_rebuild`（从字节 0 重建并递增 `SourceGen++`）候选，Pi 采用 `stateRevision` + 正/反向完整分支祖先证明区分同分支任意深度前进、旧祖先回退与真实分叉（诚实声明：仅覆盖 O(1) 头尾采样可检测改写，与发生破坏性重写时按当前有效目录重算的既有边界）。

被否方案：
- **继续沿用固定 5 分钟网格 `CycleID` 或在 ≤64 条内做 Top-16 / 2-Cluster / Pareto 剪枝**：固定网格存在边界悬崖（`18149` vs `18151` 割裂）；任意有损剪枝都会丢失桥接点、权威样本或未来 TTL 替补投影，破坏集合并交换律与结合律。
- **使用文件 mtime 或进程环境变量驱动 `ConfigSeq`、以 `float64` 维护账本或跨会话共用 `_overflow` 抵扣归档负差量**：同秒编辑/删除/时钟回拨导致 mtime 失效，不同进程 `*_BASE_URL` 引发 `ConfigSeq` 乒乓，`float64` 加法非结合律在 `$1.50/$0.005` 处产生 `$0.50` vs `$0.51` 一美分分歧，共享 `_overflow` 串扣破坏跨会话 Today/Week 排列收敛。
- **使用 `O_EXCL` 传统 `.lock` 做同步单飞或允许 MCP `PrepareRender` 写盘/同步等待 `Commit()`**：`O_EXCL` PID 清扫在高并发清扫器下存在 TOCTOU 竞态；热路径写盘或同步锁争用会直接击穿 `ADR-0009` 的 250ms 硬截止。
- **效仿外部工具读取 Antigravity 私有 `conversations/*.db` 或宿主机密凭据**：违反最小权限与不依赖未公开内部存储的长期可维护性原则。
