# 四宿主上下文有效预算与只读本地遥测增强（four-host-context-accuracy-and-telemetry）设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md` 子项目 `#2 four-host-context-accuracy-and-telemetry`。

统一四个宿主（Antigravity CLI `agy`、Claude Code、Pi、Codex CLI）的上下文预算语义与本地遥测准确度：以「有效自动压缩上限」为默认口径（同时支持配置切回「物理窗口」），消除 Claude Code v2.1.336+ / Agy v1.5.30+ 百分比与物理分母错位、修复 Codex 压缩后上下文归零与可用窗口双重折扣问题、补齐 Pi 预留缓冲上限与 `cacheWrite1h` 重复计数缺陷，并以零新增依赖的纯 Go Zero-Mutation 只读 SQLite3/WAL + Protobuf 解析器采集 Agy 本地对话指标，将四端上下文预算对账、分层 Token Breakdown 与压缩/TTFT 诊断统一呈现在 `agent-hud -p`。

**成功标准**：
1. 默认 `context.budgetMode = "autoCompact"` 下，四宿主 `ctx` 进度条、百分比与容量分母统一对齐各自真实有效预算口径（区分宿主状态栏百分比分母与实际触发阈值），冷启动、切模型或无法对齐时诚实降级为纯 `%`（绝不拿物理窗口或 `pct × limit` 伪造分数，且后续兜底逻辑绝不覆盖已降级的纯 `%` 状态）；配置 `context.budgetMode = "physical"`（支持全局、工作区与 `hostOverrides.<host>`，并在 CLI `preview` / TUI Studio 实时生效）即可切回物理窗口且百分比、分数与估算 `~` 标记保持自洽。
2. Agy 在 `behavior.agyLocalDb = true`（默认，且受全局/工作区/IPC/渲染中途重载/Inspect 非放宽版本化锁存全链路隐私门控）下，通过零新增 `go.mod` 依赖、基于 `<agyCLIDir>` → `conversations` 逐级 `os.Root` 句柄链式钉住的纯 Go 只读 SQLite3 B-tree + WAL-frame + Protobuf 流式解析器读取 `<agyCLIDir>/conversations/<convId>.db`（`gen_metadata` 与 `steps`），在单一共享操作预算（`ctx`/`200ms`/`128 MiB`/分配上限）下准确输出有效 `ctxMax`（含 Orchestrator `planner`/`executor` 双角色取 `min`）、`max(ctxUsed, providerInputTokens)`、压缩后固定开销+摘要 `~` 估算、10 类 `TokenBreakdown` 与原生实测 `ttft`/`stream` 速率；全程不创建/修改宿主目录 `-wal`/`-shm`/`-journal`、不拷贝整库到 `/tmp`、不接触任何凭据；读失败、格式不支持或配置关闭时静默降级至现有 `stdin + transcript.jsonl`。
3. Codex 严格分离原始物理窗口、已缩减 `usable_context_window` 与自动压缩上限（绝不对已缩减窗口二次乘 90%，亦不在物理模式下误将可用窗口覆盖已知原始窗口，且 `builtin` 等物理窗口源在自动压缩与限额钳制间共享单一分类谓词），压缩后识别 `last_token_usage.total_tokens` 本地估算并带 `~` 前缀展示（在物理模式与后续运行中 Inspect 真实轮次间语义正确，且 Inspect 通过持久化前缀/边界 SHA-256 锚点防止游标淘汰后伪造更长 rollout 冒充新鲜），混合 rollout 推理 Token 去重不双算且旧 v3 游标（含 `SourceGen > 0` 与 `SourceGen == 0`，覆盖等偏移与前进偏移）经专用 `CandidateTelemetryMigration` 补齐遥测而不破坏既有 `SourceGen` 计费水位；Claude Code 独立读取 `settings.json` 与自动压缩环境变量，将原生 1M 400K 模型资格与 3P 网关检测分离，对低百分比歧义与未验证会话诚实降级、对已超 400k 的恢复会话采用 1M、区分窗口分母与触发阈值并正确处理压缩后 `null` 与全 0 对象；Pi 严格遵循 Pi 1.12.0 仅顶层 `compaction.enabled`（完整复现 JS `?? true`/真值语义）与精确 `provider/id` `reserveTokens` 继承、区分超大 `reserveTokens >= PhysicalLimit` 与抛错非法设置的显示回退、在无测量分子的压缩后 `null` 态保留已解析分母诊断并诚实输出未知 `?`、修复 `cacheWrite1h` 重复计数（结合 Daemon `"pi_usage_v2"` 能力协商与按需精确已付前缀校验实现无损迁移，并将 `PiUsageAccountingVersion` 贯穿账本 v2 Outbox 与活跃/归档恢复水位）并透传 `reasoning_tokens`；二进制容量 `1_048_576` 与 `2_097_152` 均精确格式化为 `1M` / `2M`。
4. 状态栏严格维持 `#1 final-hud-v8` 宽/窄/L4/极窄布局与 76/80 列不超宽约束（以及完整上下文+计费关闭下的 Claude 窄屏 `minimal`、含 stdin effort 宽屏 `minimal` 及开计费官方宿主费用无覆写下的零 Transcript 扫描门控）；`agent-hud -p`（TUI 弹窗、`--plain` 与 `--json`）完整展示四端上下文预算对账详情、Layer 1 口径自洽的统一 API Token 维度（且绝不导致聚合计费路径重复计费）、Layer 2 Agy 10 类精确分项、压缩态与 MCP，支持无原宿主环境变量下的双向 `budgetMode` 无损重投影，且保持零写盘、全量脱敏与 5 语词典键一致。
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
  - 工作区 `.agent-hud.jsonc` 放宽全局关闭的 `behavior.agyLocalDb: false`、工作区根 `false` 被全局 `hostOverrides.agy: true` 覆盖、JSONC `null`/ASCII 大小写或 Unicode 简单折叠（如 `U+017F` `ſ`）别名/转义重复键/重复 host 键静默转为允许、IPC 非默认 `ConfigPath` 绕过全局禁读、缺失/残缺/含 `null` 或非布尔字段的 `PrivacyPolicy` / 旧版未版本化快照 / 显式 `--config` 快照 / 未验签脱敏工作区快照 / 根目录不匹配快照触发 `Inspect` 私有 DB 探测、或普通/预备渲染中途配置重载撤权或配置不可读时提前将 DB 遥测写入磁盘缓存/SWR/快照；
  - 新 `TokenStats.Input` 口径导致无 `ModelUsage` 聚合计费路径重复计费缓存 Token，或 Pi `cacheWrite1h` 修正吞掉首次升级分支推进的新增计费、在截断向量上错误迁移，或在 `CostState` 淘汰恢复后丢失 `PiUsageAccountingVersion` 重触发零增量校准；
  - Agy DB 摘要正文、`errorText` 或原始未脱敏模型名被写入缓存文件、`SessionSnapshot` 或 `agent-hud -p` 输出；
  - 同 CWD 下不同 Agy 会话在 `SWRCoordinator` 串用缓存、非空 `-journal` 仍返回陈旧 SWR、重试失败尝试的回调观测污染成功尝试结果、或 `agydb` 与 `transcript` 并行调度顺序影响最终渲染结果；
  - 引入任何第三方 SQLite 或 Protobuf 依赖破坏零新依赖与 `CGO_ENABLED=0` 静态体积约束，或违反 `TestASTArchitectureBoundaries` 与 `ADR-0013` 全局两层锁序。

## 关键决策

- **上下文默认口径修订（用户明确决定，取代 `2026-12-25-02` Agy 仅物理窗口决定）**：新增配置项 `context.budgetMode`（枚举 `"autoCompact" | "physical"`，默认 `"autoCompact"`，支持全局、工作区 `.agent-hud.jsonc` 与 `hostOverrides.<host>`，接入 `jsonc/store.go` 基于 `strings.EqualFold`（与 Go `encoding/json` `bytes.EqualFold` Unicode 简单折叠语义完全等价）的原始 AST 校验拒绝 `null`/空串/非法值/非规范大小写及 Unicode 折叠别名/重复键/重复 host 键，接入 `schemas/config.schema.json` 根级与 `hostOverrideProfile` 双层级，以及 CLI `preview` 与 TUI Studio 实时预览）。取代 `.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/spec/agy-display-and-threshold-accuracy-design.md` 中“Agy 仅维持物理窗口口径”的旧决定；用户随时可设为 `"physical"` 切回物理窗口。
- **有条件放行 Agy 私有对话指标只读采集、全链路隐私权限门控与 Daemon 环境白名单扩展（用户明确决定，新建 [ADR-0014](../../adr/0014-four-host-effective-context-and-readonly-agy-db.md) 取代 `ADR-0010` 并增补修订 `ADR-0011`）**：
  - 新增配置项 `behavior.agyLocalDb`（`*bool`，默认 `true`）；`jsonc/store.go` 原始 AST 递归校验所有层级的 `hostOverrides`/`context`/`budgetMode`/`behavior`/`agyLocalDb`（含 `hostOverrides.<host>`），使用与 `encoding/json` 一致的 `strings.EqualFold` 匹配后强制精确规范拼写校验（同时拒绝 ASCII 大小写别名如 `"AgyLocalDb"` 与 Unicode 简单折叠别名如 `"hoſtOverrides"` / `"ho\u017ftOverrides"`），拒绝同对象重复有效键（含 `\u` 转义重复键）、拒绝 `hostOverrides` 重复 host 键（精确或 `strings.EqualFold` 冲突）及 JSON `null`，杜绝 `encoding/json.Unmarshal` 折叠匹配覆写或清零策略指针。
  - **独立于显示展平的单一权威隐私裁决函数** `config.ResolveEffectiveAgyLocalDb(global, workspace Profile, hostID string, loadErr error) bool`：凡 `loadErr != nil` 或全局根/全局 `hostOverrides[hostID]`/工作区根/工作区 `hostOverrides[hostID]` 任一显式为 `false` 一律返回 `false`；`MergeWorkspaceOverlay` 同时执行单调收紧（阻止工作区放宽并记 `config.SecurityWarning`，且工作区根为 `false` 时同步收紧合并态 `HostOverrides[*].Behavior.AgyLocalDb = false` 使展平结果与原始双参调用等价）。
  - **IPC 信任边界**：与 `netPolicy` 对称，当 `strings.TrimSpace(req.ConfigPath) != "" && !req.IsCLIExplicitConfig` 时强制 `agyLocalDbAllowed = false`。
  - **普通与预备渲染统一延迟发布直至重载复验**：在**普通 `renderCore(..., false)` 与 `PrepareRender(..., true)` 两条路径中**，`agydb` 采集器一律使用独立的请求级 `ConditionalStagingCacheStore`（与 `transcript` 暂存隔离，冲突或撤权互不牵连），且 `SWRCoordinator` 对 `"agydb"` 一律以 `DeferPublication: true` + `DeferBackground: true` 返回延迟发布闭包；采集后复验配置摘要时，**凡 `!valid`（配置不可读）或重载出错（`rErr != nil`）或重载后裁决为 `false`**，一律清空 `state.AgyDB = nil` 并丢弃全部 `agydb` 暂存缓存、SWR 发布与后台刷新闭包（仅在重载复验确认 `agyLocalDbAllowed == true` 后才执行或挂入 `deferredCommits`）。
  - **`InspectService` 完整显式布尔锁存、六边形根目录签发/只读验签与去重哈希**：`port.SessionSnapshot` 新增结构化 `PrivacyPolicy *port.SnapshotPrivacyPolicy`（内部 5 字段**均禁用 `omitempty`**：`Version int`（`= 1`）、`AgyLocalDbDenied *bool`、`ExplicitConfigUsed *bool`、`WorkspaceConfigMayApply *bool`、`AgyConvRootDigest string`，落盘时 3 个布尔指针必须显式序列化为 `true`/`false`）与临时非序列化输入字段 `AgyConvRoot string`（`json:"-"`，由组合根注入的 `port.AgyConvRootResolver` 解析，确保 `internal/app` 零导入 `paths`/`cache`），并整体写入 `sessionHashPayload` 参与 5 秒去重内容哈希（确保权限单独变化在 5s 内与异步存储中绝不被去重吞掉）。HMAC 签发（域分离前缀 `"agy-conv-root\x00"`）严格延迟至 `SessionSnapshotStore.SaveIfChanged` 持有 L2 共享租约时执行（`AsyncSessionSnapshotStore` 克隆 `AgyConvRoot` 并由后台写入者签发；`PrepareRender` 与 `Inspect` 零创建 `.hmac.key`；密钥不可用时置空串 fail-closed）。`SessionSnapshotStore` 与 `AsyncSessionSnapshotStore` 同步实现严格只读 `port.SnapshotAgyConvRootVerifier`（仅用 `loadExistingHMACKey()` 常量时间验签）。`SessionSnapshotStore.readAllSorted` 对 `privacyPolicy` 执行存在性与 JSON 类型严格校验（经 `json.RawMessage` 解析，凡缺失任一字段、为 `null`、非布尔/非整数/非字符串或 `version != 1` 时仅将 `snap.PrivacyPolicy` 置 `nil` 而不丢弃快照正文，保留历史展示兼容的同时强制阻断实时 DB 探测）。`InspectService` 仅当 `snap.PrivacyPolicy != nil && snap.PrivacyPolicy.IsCompleteV1() && !*snap.PrivacyPolicy.AgyLocalDbDenied && !*snap.PrivacyPolicy.ExplicitConfigUsed && (!*snap.PrivacyPolicy.WorkspaceConfigMayApply || cwdVerified) && convRootVerified && ResolveEffectiveAgyLocalDb(...) == true` 时允许实时 `agydb` 采集与签名探测；旧版（无 `privacyPolicy`）、缺失/含 `null`/非法类型字段、未知版本、显式 `--config`、未验签脱敏工作区或根目录不匹配快照一律零接触 `conversations/`。
  - 新建 `ADR-0014` 规范性吸纳并延续 `ADR-0010` 全部其余有效条款并对齐 `ADR-0013` 的 `agent-hud update --background` 独立联网通道；同时增补修订 `ADR-0011` 第 1 条的 Daemon 5 键环境白名单为 6 键白名单（`adapters/pi/client.ts` 与 `daemon/server.go` 同步放行 `PI_CODING_AGENT_DIR`）。
- **零依赖纯 Go 句柄链式钉住只读 SQLite3/WAL + Protobuf 流式解码器与内容校验身份缓存（用户明确决定，记入 `ADR-0014`）**：
  - 放弃 `ncruces/go-sqlite3` 与 `modernc.org/sqlite`（详见 `ADR-0014` 被否方案），自研纯 Go 只读解析器（锁定参考 `ifelseboyxx/agy-hud@399a32189b0e0f57a9f0c22b83bf5bae2833c31a`，面向 Agy `v1.5.15–v1.5.30+`）。
  - **逐级 `os.Root` 句柄链式包含**：先校验 `<agyCLIDir>` 非符号链接/非 Windows 重解析点并打开 `cliRoot := paths.OpenPinnedRoot(agyCLIDir)`，再通过 **`cliRoot.OpenRoot("conversations")`** 相对父句柄打开并验证 `convRoot`（彻底消除 `OpenPinnedRoot(convDir)` 全路径检查-打开竞态及 Windows 目录联接点逃逸），随后全部 `.db`/`-wal`/`-journal` 检查与只读打开均绑定至同一 `convRoot` 并在接受扫描结果前复验 `cliRoot` 与 `convRoot` 身份一致。
  - **分离缓存复用谓词 `EqualForCache` 与扫描一致性谓词 `EqualForScanConsistency`**：经反例验证（`INT PRIMARY KEY` 稀疏插入改变 interior 页而保持历史叶页不变，且两个等长同头 SQLite 镜像可仅在数据页不同），放弃局部行增量跳过与纯元数据主库缓存命中——当 `DBSize <= 16 MiB` 且平台稳定文件标识有效时，`ReadFileVersionTag` 使用固定 32 KiB 复用缓冲区计算精确 `DBContentSHA256` 并完成 WAL 帧校验（全部读字节计入共享 `OperationBudget`），`EqualForCache` 命中后直接复用缓存并跳过全部 B-tree 遍历页与 Protobuf 解码（`BTreePagesRead == 0`）；`DBSize > 16 MiB` 或缺稳定 inode 时禁止缓存复用（`EqualForCache == false`），但仍允许经 `EqualForScanConsistency`（当双方均已计算 `DBContentSHA256` 时**无论 `StableFileID` 真假一律要求内容摘要一致**，无摘要的 `> 16 MiB` 大库回退至 100B 头 + 元数据 + `os.SameFile` + 完整 WAL 校验和）在**尝试局部隔离汇聚器（attempt-local sink）**中执行有界流式全扫（线格式 O(1) 跳过 `1.1/1.2/1.8/1.10/1.16` 重载荷），重试被拒的尝试结果整体丢弃零污染；缓存读取先按剩余预算预留 1B 溢出哨兵计算动态上限 `effCap = min(4 MiB, RemainingRead-1, RemainingAlloc)` 再经 `port.BoundedCacheStore.ReadBounded`（精确单次分配，禁 `io.ReadAll`）执行并记账成功与失败路径，写入经 `StageConditional` + `LockedCacheStore.WithEntryLock("agydb", ...)` 校验水位单调后原子发布并在 `FileCache.PruneOlderThan` 启用锁内复验。
- **HUD 状态栏与 `agent-hud -p` 分工（用户明确决定）**：状态栏严守 `#1 final-hud-v8` 布局与降级契约（普通 76–109 列窄屏空间允许时保留分数，仅 L4 `stripDetails` 与 `<76` 列 `tiny` 剥离分数；`Estimated` 的 `~` 前缀正交于 `BudgetMode`，物理模式下对估算分子仍保留 `~`）；所有预算对账、触发阈值、Layer 1/2 Token Breakdown 及 `--plain` 补齐的 `Tokens`/`MCP` 统一落入 `agent-hud -p`。
- **两段式解耦上下文求值、相干 Layer 1 核算与零计费回归（代理设计选择）**：
  - 提取共享纯领域 `hud.ResolvePhysicalContextWindow`（显式分离 `configuredPhysicalLimit`、`hostLimit` 与 `hostLimitIsUsable`，确保 `CostResolver` 与无 `CostResolver` 路径共享同一优先级 `override > configuredPhysical > non-usable host > model_tag > exact catalog > hostLimitIsUsable ("host_usable") > builtin`，并严格保留 `cost_resolver.go:229-237` 的来源敏感 `provisional` 512k 防误缩守卫），并移除后置 `applyContextWindowFallback(&state)`。
  - `RenderFallback`（无盘应急路径）与 `PreviewService`（含 CLI `preview` 与 TUI Studio）均调用无 IO 的 `ResolvePhysicalContextWindow` + `ReconcileContextBudget`；Codex 补齐 `port.DisklessNormalizer`（`NormalizeDiskless` 跳过 `config.toml` 读盘与缓存锁）。
  - `TokenStats` 新增 `HasUncachedInput bool` 与 `UncachedInput`/`Reasoning`，保证 `Total >= UncachedInput + Output + CacheRead + CacheWrite`（低报 `total_tokens` 向上归一化至维度和，保留 `CacheRead == 0 && CacheWrite > 0`），并在 **T05 同一提交内原子更新** `render_service.go` 的 `mergeCollectorResult`（整组相干复制获胜源全量会计维度，绝不保留失利源陈旧 `UncachedInput`）与 `cost_resolver.go` 的 `extractCanonicalModelUsage`（优先消费 `UncachedInput`，兼容旧快照 `HasUncachedInput == false` 时回退 `Input`），杜绝混合缓存双算或陈旧未缓存输入少算；对 Pi 修复 `cacheWrite1h` 重复计数同步引入 Daemon `"pi_usage_v2"` 握手能力协商（旧 Daemon 自动重启升级或 fail-closed 拒发 v2 载荷）与基于紧凑单键编码 `pi_migration`（24 位 hex 模型键摘要 + 10 整数定长元组 + 16 位 hex 目标摘要，配合四阶段全信封 `<= 60 KiB` / `< 64 KiB` 无条件字节硬守卫与发送前 fail-closed 闸门）及按需精确已付前缀查询（`SessionMigrationPrefixTargets` / `PiMigration.EntriesByKeyHash`）的 `PiUsageAccountingVersion`（`= 2`）完整权威迁移——显式要求 `hasAuthoritativeModelUsage == true`、保留 `disk.LockedBaselineNano`（含合法 `$0` 基线）并与 `disk.AccumulatedNano` 单调下限分离防 `$2→$4` 双算、在完全覆盖或零膨胀时 O(1) 精确迁移、在部分覆盖且伴随膨胀或阈值重分类时按精确已付分支前缀重建（无法匹配有效前缀、校验失败或超 `60 KiB` 线格式预算时一律 fail-closed 非循环延迟迁移而不猜测或跨桶错算）、延迟迁移时完整冻结计费锚点不推进叶/版本、拒收迁移后的旧版 v0 客户端降级写入，且将 `PiUsageAccountingVersion` 贯穿 Outbox 与账本 v2 活跃/归档恢复水位。
  - `ContextDiagnostics.Evidence`（`ContextSourceEvidence`）补齐 `CatalogRawLimit`、`RolloutLimit`/`RolloutUsed`/`RolloutEstimated`/`RolloutModel`/`RolloutCompactions`/`RolloutOffset`/`RolloutSourceGen`、完整前缀 `[0, RolloutOffset)` 精确 SHA-256 摘要 `RolloutPrefixFullSHA256`（游标仅在 64 字节 SHA-256 块边界持久化零原始输入残余的 `AlignedPrefixHashState` + `AlignedPrefixOffset`，增量扫描时从已验证活文件回读 `<= 63` 字节尾部并核验全前缀摘要，杜绝 Go `sha256.MarshalBinary` 泄漏原始文本）与 `ModelID`，确保独立 `agent-hud -p` 无原环境变量与目录变动下双向无损重投影，且经 `port.RolloutContinuityVerifier.CollectWithContinuityCheck` 在**同一次打开文件描述符**上同时验证完整 `[0, snapOffset)` SHA-256 与读取最新测量（彻底防御 `>4 KiB` 中段改写、游标淘汰后更长替换文件与采集/校验间路径替换 TOCTOU）。
  - Codex 旧 v3 游标升级新遥测引入显式 `CandidateTelemetryMigration` 与 `verifyTelemetryMigration`（同时覆盖等偏移与前进偏移、从 byte 0 完整重建遥测、按 3 条确定性规则锚定非零 `SourceGen` 且绝不推进既有已锚定正 `SourceGen`、按生成代/锚定态/计费观测一致性校验并发胜者；文件连续性破坏时在 `CandidateFullRebuild` 中严格区分缺失/旧版 v1–v2 schema 重建与真正发生替换的零代 v3 游标，杜绝旧 v1/v2 未变更文件误重算）。
  - 统一冻结 `paths.AgyCLIConfigDir(env)` 精确根目录解析优先级（`ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > HomeDir/.gemini/antigravity-cli`，相对路径与缺失主目录一律 fail-closed 返回空串不回落），由 `transcript/agy.go`、`settings/json_settings.go`、`agydb.Collector` 与组合根 `AgyConvRootResolver` 四处严格共用。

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
- 失败结果：非法枚举、`null`、空字符串、非布尔值、ASCII 大小写或 Unicode 简单折叠别名（如 `"AgyLocalDb"`/`"BudgetMode"`/`"hoſtOverrides"`）、同对象重复有效键（含 `\u` 转义重复）或 `hostOverrides` 重复 host 键，均在 `jsonc/store.go` 原始 AST 校验阶段返回错误（fail-closed）；工作区 `.agent-hud.jsonc` 试图放宽全局 `behavior.agyLocalDb: false` 时被忽略并记录 `config.SecurityWarning`。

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

// PiPaidPrefixResolution carries the exact branch-prefix match for a partially covered
// Pi v0->v2 model returned on demand in response to SessionMigrationPrefixTargets.
type PiPaidPrefixResolution struct {
    TargetLegacyV0Hash string          // 16-hex SHA-256 of canonical 10-int legacy v0 vector
    Matched            bool
    PaidV2             ModelTokenUsage
}

type PiMigrationEntry struct {
    V2Base              ModelTokenUsage
    LegacyV0            ModelTokenUsage
    HasExplicitLegacyV0 bool // true when wire "v0" was explicitly supplied; false => LegacyV0 equals V2Base (or curUsage[m] when BaseLeafSameAsCurrent)
    PaidPrefix          *PiPaidPrefixResolution
}

// PiMigrationEvidence holds compact key-hash-indexed Pi v0->v2 historical evidence decoded from
// the wire `pi_migration` object (bounded jointly with `model_usage` and full envelope at <= 60 KiB / < 64 KiB).
type PiMigrationEvidence struct {
    BaseLeafSameAsCurrent bool
    Incomplete            bool
    BudgetExceeded        bool
    EntriesByKeyHash      map[string]PiMigrationEntry // keyed by 24-hex sha256(canonicalModelID)[:12]
}

// CanonicalState adds:
// ContextDiagnostics            *ContextDiagnostics        `json:"contextDiagnostics,omitempty"`
// HostContextHints              *HostContextHints          `json:"-"`
// AgyDB                         *AgyDBTelemetry            `json:"-"`
// RolloutContextUsed            int64                      `json:"-"`
// RolloutContextLimit           int64                      `json:"-"`
// RolloutContextEstimated       bool                       `json:"-"`
// RolloutContextModel           string                     `json:"-"`
// RolloutContextCompactions     int                        `json:"-"`
// RolloutContextOffset          int64                      `json:"-"`
// RolloutPrefixFullSHA256       string                     `json:"-"` // exact SHA-256 of bytes [0, RolloutContextOffset)
// HasRolloutContext             bool                       `json:"-"`
// PiUsageAccountingVersion      int                        `json:"-"` // 2 for fixed cacheWrite1h split
// PiMigration                   *PiMigrationEvidence       `json:"-"` // nil when absent or already migrated (sessionAccountingVersion>=2)

// port.SnapshotPrivacyPolicy (persisted on port.SessionSnapshot as `PrivacyPolicy *SnapshotPrivacyPolicy`
// AND included in sessionHashPayload for 5s dedupe; NO omitempty on inner fields so false is always written!):
// port.SessionSnapshot also carries ephemeral `AgyConvRoot string` (`json:"-"`) populated in-memory by
// RenderService via port.AgyConvRootResolver and HMAC-signed ONLY inside SaveIfChanged under L2.
type SnapshotPrivacyPolicy struct {
    Version                 int    `json:"version"`                 // must be == 1
    AgyLocalDbDenied        *bool  `json:"agyLocalDbDenied"`        // required non-nil JSON boolean
    ExplicitConfigUsed      *bool  `json:"explicitConfigUsed"`      // required non-nil JSON boolean
    WorkspaceConfigMayApply *bool  `json:"workspaceConfigMayApply"` // required non-nil JSON boolean
    AgyConvRootDigest       string `json:"agyConvRootDigest"`       // domain-separated HMAC-SHA256("agy-conv-root\x00"+canonicalConvRoot)
}
func (p *SnapshotPrivacyPolicy) IsCompleteV1() bool // p != nil && p.Version == 1 && all 3 *bool != nil

// Optional non-breaking port extensions in internal/port/outbound.go:
// type BoundedReadResult struct { Data []byte; ModTime time.Time; BytesRead int64; AllocBytes int64; Found bool; Oversized bool }
// type BoundedCacheStore interface { CacheStore; ReadBounded(bucket, key string, maxBytes int64) BoundedReadResult }
// type ScopedBudgetCollector interface { WithOperationBudget(ctx context.Context) context.Context }
// type AgyConvRootResolver func(env map[string]string) (canonicalConvRoot string, ok bool)
// type SnapshotAgyConvRootVerifier interface { VerifyAgyConvRootDigest(canonicalConvRoot, digest string) bool }
// type RolloutContinuityCheck struct { ExpectedOffset int64; ExpectedFullPrefixSHA string }
// type RolloutContinuityVerifier interface { CollectWithContinuityCheck(ctx context.Context, state *hud.CanonicalState, check RolloutContinuityCheck) (CollectStatus, bool, error) }
// type ChangeSignatureCollector interface { ChangeSignature(ctx context.Context, state *hud.CanonicalState) ChangeSignatureResult }

type HostContextHints struct {
    AutoCompactDisabled   bool
    // Claude
    ClaudeEnvWindow       int64  // positive <100k clamped to 100k; supports K/M decimal suffix
    ClaudeSettingsWindow  int64  // modelSettings > top-level in user settings.json ("auto" clears top-level), clamped >=100k
    ClaudePctOverride     int    // 1..100 when valid, 0 = unset
    ClaudeOverrideRaw     string
    ClaudeIsOfficialAPI   bool   // true when BillingMode != "api" and no "/" gateway prefix
    ClaudeVersion         string // from stdin payload.version (used for >= 2.1.334 400K eligibility)
    // Pi
    PiReserveTokens            *int64 // non-nil ONLY when valid non-negative safe int reserveTokens explicitly present (allows explicit 0)
    PiHasExplicitReserve       bool   // false when only compaction.enabled is set without reserveTokens
    PiInvalidCompactionSetting bool   // true ONLY for inputs where Pi 1.12.0 getCompactionSettings throws (negative/fractional/null/non-number/unsafe-int ordinary or override reserveTokens/keepRecentTokens, or null/array/non-object modelOverrides[key]; validated BEFORE checking enabled; non-bool enabled does NOT throw in Pi 1.12.0 and follows JS ?? true / truthiness)
    PiProjectTrusted           bool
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
    ClaudePctOverride          int    `json:"claudePctOverride,omitempty"`
    ClaudeIsOfficialAPI        bool   `json:"claudeIsOfficialApi,omitempty"`
    ClaudeVersion              string `json:"claudeVersion,omitempty"`
    PiReserveTokens            *int64 `json:"piReserveTokens,omitempty"`
    PiHasExplicitReserve       bool   `json:"piHasExplicitReserve,omitempty"`
    PiInvalidCompactionSetting bool   `json:"piInvalidCompactionSetting,omitempty"`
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
    RolloutModel            string                    `json:"rolloutModel,omitempty"`
    RolloutCompactions      int                       `json:"rolloutCompactions,omitempty"`
    RolloutOffset           int64                     `json:"rolloutOffset,omitempty"`
    RolloutSourceGen        uint64                    `json:"rolloutSourceGen,omitempty"`
    RolloutPrefixFullSHA256 string                    `json:"rolloutPrefixFullSha256,omitempty"`
    Hints                   *SanitizedHostBudgetHints `json:"hints,omitempty"`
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
    EffectiveLimitSource    string                   `json:"effectiveLimitSource,omitempty"`    // "override" | "host" | "host_usable" | "agy_db" | "agy_db_orchestrator" | "agy_override" | "claude_env" | "claude_settings" | "claude_default" | "pi_settings" | "pi_default" | "pi_oversized_reserve" | "pi_invalid_settings" | "codex_config" | "codex_default" | "disabled" | "unknown"
    CompactTriggerTokens    int64                    `json:"compactTriggerTokens,omitempty"`
    CompactTriggerEstimated bool                     `json:"compactTriggerEstimated,omitempty"` // true when derived from documented ~33K Claude buffer heuristic
    AutoCompactDisabled     bool                     `json:"autoCompactDisabled,omitempty"`
    OverrideRaw             string                   `json:"overrideRaw,omitempty"`
    ReconcileState          string                   `json:"reconcileState,omitempty"`          // "authoritative" | "override" | "compacted_estimated" | "compacted_unknown" | "stdin_pct_only" | "physical_mode" | "display_fallback" | "degraded"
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
- `ResolvePhysicalContextWindow(overrideLimit, configuredPhysicalLimit, hostLimit int64, hostLimitSource string, hostLimitIsUsable bool, modelID string, catalogLimit, usedTokens int64, usedUnknown bool) (limit int64, source string)`：
  - 优先级：`override` (`overrideLimit > 0`) > `host` (`configuredPhysicalLimit > 0`, 如 Codex `config.toml` `model_context_window`) > 非可用态 `host` (`!hostLimitIsUsable && hostLimit > 0 && hostLimitSource != "provisional"`) > `model_tag` > `catalog` (`catalogLimit > 0`) > `host_usable` (`hostLimitIsUsable && hostLimit > 0`) > `builtin` (`DefaultContextWindow`)；
  - **来源敏感 `provisional` 防误缩守卫（完整继承 `cost_resolver.go:229-237` 与 `render_service.go:2066-2076`）**：当已有 `hostLimit > 0 && hostLimitSource == "provisional"`（如 Agy 512k）且新候选 `src != "override"` 时：若 `src == "builtin"` 则**仅**当 `lim > hostLimit` 时替换（绝不用粗粒度 200k `builtin` 缩小 512k，即使 `usedTokens < 200k`）；若 `src` 为非 `builtin`（如 `model_tag`/`catalog`）则在 `!usedUnknown && usedTokens > 0 && lim < usedTokens` 时拒绝替换，其余情况允许替换；`CostResolver` 与无 `CostResolver` / `RenderFallback` 统一复用此函数。

**各 `ReconcileState` 对应 `MetricRatio` 精确输出真值表**：

| `ReconcileState` | `Used` | `Limit` | `HasLimit` | `HasPct` | `UsedUnknown` | `Estimated` | 宽屏显示示例 |
|---|---|---|---|---|---|---|---|
| `authoritative` / `override`（要求 `hasUsed == true`） | `> 0` 或显式 `0` | `> 0` | `true` | `true` | `false` | `false` | `42% 215k/512k` |
| `physical_mode`（要求 `hasUsed == true`） | `> 0` 或显式 `0` | `> 0` | `true` | `true` | `false` | **保留分子 `Estimated` 标记**（估算分子为 `true`，实测为 `false`） | `32% 320k/1M` 或 `~11% ~42k/400k` |
| `display_fallback`（Pi 超大 reserve `"pi_oversized_reserve"` 或非法配置 `"pi_invalid_settings"` 回退显示物理窗，诊断 `EffectiveLimit == 0`） | `hasUsed ? used : 0` | `PhysicalLimit` | `PhysicalLimit > 0` | `hasUsed` | `!hasUsed` | `false` | `50% 100k/200k` 或 `? ?/200k`（非权威阈值） |
| `compacted_estimated` | `est > 0` | `> 0` | `true` | `true` | `false` | `true` | `~12% ~61.4k/512k` |
| `compacted_unknown` | `0`（估算存于 `CompactionEstimatedUsed`） | `0` | `false` | `false` | `true` | `true` | `?`（隐藏压缩前陈旧 `%`） |
| `stdin_pct_only` | `0`（原始已知用量保留于 `ObservedUsed`） | `0` | `false` | `true` | `true` | `false` | `61%`（纯 `%`） |
| `degraded`（含后置缺分子规则：已知分母但 `!hasUsed && !hasHostPct`，或 `physical` 模式 `!hasUsed`） | `0` | `displayLimit`（`EffectiveLimit > 0` 时保留之，`physical` 模式取 `PhysicalLimit`，否则 `0`） | `Limit > 0` | `false` | `true` | `false` | `?` 或 `? ?/200k` / `? ?/183.6k` |

**后置缺失分子统一规则（Final Missing-Numerator Rule，在下方分母选择完成后、除 `compacted_estimated`/`compacted_unknown` 外对全部四宿主及双模式具最高权威统一生效）**：
- 先完成下述双模式与四宿主分母裁决，确保 `ContextDiagnostics` 完整保留已解析的 `PhysicalLimit`、`PhysicalLimitSource`、`EffectiveLimit`、`EffectiveLimitSource`、`AutoCompactDisabled` 与 `CompactTriggerTokens`；
- **当且仅当 `hasUsed == true`（实测正数或显式测得 `0`，或 Agy/Codex 产生有效压缩估算）时**，才允许产出 `authoritative`、`override` 或 `physical_mode`（`HasPct = true, UsedUnknown = false`）；
- **当 `!hasUsed && !hasHostPct` 时**（如 Pi 1.12.0 压缩后至下一条助手回复前真实返回的 `{ tokens: null, contextWindow, percent: null }`，或 Claude 压缩后/禁用压缩下 `current_usage=null, used_percentage=null`）：若分母已落入 `display_fallback`（`pi_oversized_reserve`/`pi_invalid_settings`）则保持 `display_fallback`（`HasPct = false, UsedUnknown = true, Limit = PhysicalLimit`）；**否则一律产出 `ReconcileState = "degraded"`**，完整保留上述已解析分母诊断字段（含 `"disabled"`/`"override"`/`"pi_default"`/`"host"` 等），并输出 `MetricRatio{Used: 0, Limit: displayLimit, HasLimit: displayLimit > 0, HasPct: false, UsedPct: 0, UsedUnknown: true, Estimated: false}`（其中 `displayLimit = EffectiveLimit` 若 `EffectiveLimit > 0`，否则 `physical` 模式取 `PhysicalLimit`，否则 `0`），绝不伪造 `0%` 或 `0/200k`；
- **当 `!hasUsed && hasHostPct` 时**：严禁反算 `used = pct * limit`；
  - **`autoCompact` 模式下（对全部四宿主均一视同仁，含 Claude/Pi 禁用压缩 `"disabled"`、未验证 400K、Agy 无 DB、Pi 非法/超大设置等）**：一律产出 **`ReconcileState = "stdin_pct_only"`**（`MetricRatio{Used: 0, Limit: 0, HasLimit: false, HasPct: true, UsedPct: hostPct, UsedUnknown: true, Estimated: false}`），同时在 `ContextDiagnostics` 中**完整保留**已解析的分母诊断字段（如 Claude/Pi 禁用压缩时保留 `EffectiveLimit = PhysicalLimit, EffectiveLimitSource = "disabled", AutoCompactDisabled = true`；未验证/歧义/非权威回退时 `EffectiveLimit = 0`）；
  - **`physical` 模式下**：因宿主 `used_percentage` 可能基于有效压缩窗而非物理窗，一律产出 `ReconcileState = "degraded"`（`Limit = PhysicalLimit, HasLimit = PhysicalLimit > 0, HasPct = false, UsedUnknown = true`，保留 `BudgetMode = "physical"` 与 `PhysicalLimit` 诊断）。

**四宿主 × 双模式统一优先级总表（含 `pricing.overrides.<m>.contextWindow`；各宿主仅裁决分母与诊断字段，最终 `ReconcileState` 与 `MetricRatio` 一律受上述后置缺失分子统一规则裁决）**：
- **`physical` 模式（四宿主统一）**：`EffectiveLimit = PhysicalLimit, EffectiveLimitSource = PhysicalLimitSource`；`hasUsed && PhysicalLimit > 0` 时产出 `ReconcileState = "physical_mode"`（`Limit = PhysicalLimit`、`UsedPct` 由 `used / PhysicalLimit` 派生，**保留分子的 `Estimated` 标记**）；`!hasUsed`（或 `PhysicalLimit == 0`）时按后置缺失分子规则输出 `degraded`（保留 `PhysicalLimit` 诊断，绝不反推 `used` 或伪造 `0%`）。
- **`autoCompact` 模式**：
  1. **Agy**：`AGY_CLI_AUTO_COMPACT_OVERRIDE`（无 DB 或 `/resume` 对账命中）> 权威 Agy DB `ctxMax`（Orchestrator 双角色 `min`）> 显式 `pricing.overrides.<m>.contextWindow`（`PhysicalLimitSource == "override"` 且 `hasUsed`）> `stdin_pct_only`（纯 `%`）> `degraded`（`?`）。
  2. **Claude**（严格依据 Anthropic 官方 `code.claude.com/docs/en/model-config.md` 与 `settings-reference.md`）：
     - `DISABLE_AUTO_COMPACT`/`DISABLE_COMPACT` 或用户 `settings.json` `autoCompactEnabled == false` → 裁决分母与诊断 `EffectiveLimit = PhysicalLimit, EffectiveLimitSource = "disabled", AutoCompactDisabled = true, CompactTriggerTokens = 0`；最终状态严格遵循后置缺失分子统一规则（`hasUsed` → `physical_mode`；`!hasUsed && hasHostPct` → `stdin_pct_only` 且保留禁用分母诊断；`!hasUsed && !hasHostPct` → `degraded` 且保留禁用分母诊断与 `Limit = PhysicalLimit`）；
     - 否则依次检查显式窗口：`CLAUDE_CODE_AUTO_COMPACT_WINDOW`（支持整数及大小写不敏感十进制 `K`/`M` 后缀；正值 `<100k` 钳至 `100k`，上限封顶 `PhysicalLimit`）> 用户 `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json`（同文件内 `modelSettings[canonicalModel].autoCompactWindow` 优先于顶层 `autoCompactWindow`；其中 `"auto"` 显式清除该文件顶层 `autoCompactWindow` 回落模型默认；注：托管/项目配置及 `--autocompact` 命令行参数不直接读盘，由下方 `hostPct` 对账识别并在失配时诚实降级 `stdin_pct_only`）> 显式 `pricing.overrides.<m>.contextWindow`（无 Claude 覆写时直接作分母并重算 `%`）；
     - 无显式覆写时的默认候选与文档化版本资格表：分离原生模型资格 `hud.IsClaudeNative400kEligibleModel(modelID, claudeVersion string) bool` 与通道检测 `ClaudeIsOfficialAPI`（`BillingMode != "api"` 且无 `/`）；若 `claudeVersion` 非空且语义版本 `< 2.1.334` 则返回 `false`；先拒绝含 `/` 的网关前缀并剥离 `[1m]`/`(1m)`/日期后缀，**严格仅匹配 Anthropic 官方文档列明的原生 1M 400K 世代**：
       - **Fable 系列**（`claude-fable-*`）
       - **Sonnet 5 及以上**（`claude-sonnet-5*`, `claude-sonnet-6*`, ... 即主版本 `>= 5`）
       - **Haiku 5.5 及以上**（`claude-haiku-5-5*`, `claude-haiku-5-6*`, `claude-haiku-6*`, ... 即主版本 `> 5` 或 `5.minor >= 5`）
       - **Opus 4.7 及以上**（`claude-opus-4-7*`, `claude-opus-4-8*`, `claude-opus-5*`, ... 即主版本 `>= 5` 或 `4.minor >= 7`）
       - **明确排除（保持 1M 默认，返回 `false`）**：`claude-sonnet-4-6*`、`claude-opus-4-6*`、更早世代及任何未知/自定义模型 ID；
       仅当 `PhysicalLimit >= 1_000_000 && ClaudeIsOfficialAPI && IsClaudeNative400kEligibleModel(modelID, claudeVersion) && ClaudePctOverride == 0 && used <= 400_000` 时启用 `400_000` 候选（已超过 400k 的恢复会话、`claude-sonnet-4-6`/`claude-opus-4-6` 或未知模型直接候选 `PhysicalLimit`）；
     - 百分比对账（`used > 0 && HasHostUsedPct && hostPct > 0` 且非 `pricing.overrides`，容差 `tol = max(1.5, hostPct*0.05)`）：同时计算 `matchesCandidate` 与 `matchesPhys`——对**默认 `400_000` 候选**：仅 `matches400k && !matchesPhys` 选 `400_000`（`"claude_default"`, `"authoritative"`）；仅 `!matches400k && matchesPhys` 选 `PhysicalLimit`（`"host"`, `"authoritative"`，覆盖定时/云端等 1M 例外会话）；**双命中 `matches400k && matchesPhys`（如 `used=8k, hostPct=1%` 低百分比歧义）无法无猜测区分，诚实降级 `stdin_pct_only`**（保留 `ObservedUsed`、`EffectiveLimit = 0`）；双失配降级 `stdin_pct_only`；对**显式配置窗口**（`claude_env`/`claude_settings`）：双命中时以显式配置为准，仅命中 `PhysicalLimit` 选 `"host"`，双失配降级 `stdin_pct_only`；无 `hostPct` 或 `used == 0` 时对未验证 400K 候选在有 `hostPct` 时降级 `stdin_pct_only`、双缺时降级 `degraded`（`?`）；
     - 诊断 `CompactTriggerTokens`：自动压缩开启且 `EffectiveLimit > 33_000` 时 `defaultTrigger = EffectiveLimit - 33_000`（标 `CompactTriggerEstimated = true`），设 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE ∈ [1, 100]` 时 `CompactTriggerTokens = min(defaultTrigger, floor(EffectiveLimit * pct / 100))`（`EffectiveLimit <= 33_000` 或未知时置 `0`）。
  3. **Pi**（严格对齐已安装 Pi 1.12.0 `agent-session.js:2582–2584`、`settings-manager.js:664–704` 与 `compaction.js:173–176`——全分支无冲突 3 级优先级）：
     - **精确复现 Pi 1.12.0 `getCompactionEnabled()` 与 `getCompactionSettings(model)`（校验在判断 `enabled` 之前执行）**：
       - `compaction.enabled`（仅顶层，**不支持也不读取** `modelOverrides[provider/id].enabled`）：严格复现 Pi 1.12.0 的 `this.settings.compaction?.enabled ?? true` + `if (!settings.enabled) return false`——省略或 JSON `null` 视为默认 `true`（启用）；JSON `false`、数值 `0`（含 `0.0`/`-0`）或空字符串 `""` 视为 falsy（禁用，`AutoCompactDisabled = true`）；其余任意合法 JSON 值（`true`、非零数值、非空字符串如 `"false"`、对象 `{}`、数组 `[]`）均视为 truthy（启用），且在 Pi 1.12.0 中**不会抛错**，因此**不**置 `PiInvalidCompactionSetting = true`（若顶层 `compaction` 本身非 JSON 对象如 `null`/`123`，亦回落默认 `enabled=true, reserveTokens=16384`）；
       - 抛错校验（以下任一条件成立即置 `PiInvalidCompactionSetting = true`，严格按 Pi 1.12.0 在检查 `enabled` 之前执行）：(i) 顶层 `compaction.reserveTokens` 或 `compaction.keepRecentTokens` 存在（**含 JSON `null`**）且非非负安全整数（负数、小数、非数值、`> 9007199254740991`）；(ii) `compaction.modelOverrides` 为对象且 `modelOverrides[provider/id]` 存在（**含 JSON `null` 或数组 `[]`**）但非普通 JSON 对象；(iii) `modelOverrides[provider/id].reserveTokens` 或 `.keepRecentTokens` 存在（**含 JSON `null`**）且非非负安全整数。
     - **优先级 1 — 非法设置（`PiInvalidCompactionSetting == true`，优先于 `compaction.enabled` 禁用态，与 Pi 先构参再判 `enabled` 一致）**：
       - 若存在显式 `pricing.overrides.<m>.contextWindow`（`PhysicalLimitSource == "override"`）→ 用户在 agent-hud 的显式窗口覆写生效（`EffectiveLimit = PhysicalLimit, EffectiveLimitSource = "override"`；最终状态遵循后置缺失分子统一规则：`hasUsed` → `"override"`，`!hasUsed && hasHostPct` → `"stdin_pct_only"`，`!hasUsed && !hasHostPct` → `"degraded"`）；
       - 否则（**包括同时设 `compaction.enabled == false` 的情形**）→ **严禁标为 `"authoritative"` 或 `"disabled"`**，诊断置 `EffectiveLimit = 0, EffectiveLimitSource = "pi_invalid_settings", CompactTriggerTokens = 0`（`hasUsed` 或 `!hasUsed && !hasHostPct` 产出 `ReconcileState = "display_fallback", MetricRatio.Limit = PhysicalLimit, HasPct = hasUsed, UsedUnknown = !hasUsed`；`!hasUsed && hasHostPct` 遵循后置规则产出 `stdin_pct_only`）。
     - **优先级 2 — 配置合法且 `enabled` 为 falsy（禁用）**：设 `EffectiveLimit = PhysicalLimit, EffectiveLimitSource = "disabled", AutoCompactDisabled = true, CompactTriggerTokens = 0`（最终状态严格遵循后置缺失分子统一规则：`hasUsed` → `"physical_mode"`，`!hasUsed && hasHostPct` → `"stdin_pct_only"`，`!hasUsed && !hasHostPct` → `"degraded"` 且 `Limit = PhysicalLimit`，均完整保留禁用分母诊断）。
     - **优先级 3 — 配置合法且 `enabled` 为 truthy（启用）**：
       - 若 `!PiHasExplicitReserve && PhysicalLimitSource == "override"` → 直接使用显式覆写窗口（`EffectiveLimit = PhysicalLimit, EffectiveLimitSource = "override"`；最终状态遵循后置缺失分子统一规则）；
       - 否则解析 `reserveTokens = modelOverrides[provider/id].reserveTokens ?? compaction.reserveTokens ?? 16384`（仅设 `compaction.enabled` 不视为显式 `PiHasExplicitReserve`；显式 `0` 有效得 `EffectiveLimit = PhysicalLimit, "pi_settings"`）：
         - 若 `reserveTokens >= PhysicalLimit`（Pi 实际触发线 `<= 0`）→ 诊断置 `EffectiveLimit = 0, EffectiveLimitSource = "pi_oversized_reserve", CompactTriggerTokens = 0`（`hasUsed` 或 `!hasUsed && !hasHostPct` 产出 `ReconcileState = "display_fallback", MetricRatio.Limit = PhysicalLimit, HasPct = hasUsed, UsedUnknown = !hasUsed`；`!hasUsed && hasHostPct` 遵循后置规则产出 `stdin_pct_only`）；
         - 否则（`0 <= reserveTokens < PhysicalLimit`）→ `EffectiveLimit = PhysicalLimit - reserveTokens`，`EffectiveLimitSource = PiHasExplicitReserve ? "pi_settings" : "pi_default"`（最终状态严格遵循后置缺失分子统一规则：`hasUsed` → `"authoritative"`，`!hasUsed && hasHostPct` → `"stdin_pct_only"`，`!hasUsed && !hasHostPct` → `"degraded"` 且 `Limit = EffectiveLimit`）。
  4. **Codex**（共享单一物理来源分类谓词 `isCodexRawPhysicalSource(src) := src ∈ {"override", "host", "model_tag", "catalog", "builtin"}`，自动压缩与限额钳制完全一致）：
     - 设 `model_auto_compact_token_limit > 0`（`config.toml`）时：若 `isCodexRawPhysicalSource(PhysicalLimitSource)` 且 `PhysicalLimit > 0` 则钳制 `<= floor(PhysicalLimit * 9 / 10)`；若 `PhysicalLimitSource == "host_usable"` 且 `PhysicalLimit > 0` 则钳制 `<= PhysicalLimit`；若物理窗口未知（`PhysicalLimit == 0`）则直接使用 `model_auto_compact_token_limit`（`EffectiveLimitSource = "codex_config"`）；
     - 否则若 `PhysicalLimitSource == "override"`（显式 `pricing.overrides.<m>.contextWindow`）→ 直接使用 `PhysicalLimit`（`"override"`）；
     - 否则若 `isCodexRawPhysicalSource(PhysicalLimitSource)`（含 `"host"`/`"model_tag"`/`"catalog"`/`"builtin"`）且 `PhysicalLimit > 0` → 取 `floor(PhysicalLimit * 9 / 10)`（`"codex_default"`）；
     - 否则若 `PhysicalLimitSource == "host_usable"` 且 `PhysicalLimit > 0` → 直接使用 `PhysicalLimit`（`"host_usable"`，绝不二次乘 90%）；
     - 否则（窗口未知 `PhysicalLimit == 0` 且无 `config.toml` compact limit）→ `EffectiveLimit = 0, EffectiveLimitSource = "unknown"`，有 `hostPct` 降级 `stdin_pct_only`、双缺降级 `degraded`（`?`）。

### 3. Layer 1 统一 API Token 核算不变式与聚合计费保护

- 相干数据源优先（会话累计维度：transcript/rollout/Pi branch/Agy DB/Codex `total`，缺累计源时才用单轮 stdin）：
  - `UncachedInput`（`>= 0`，置 `HasUncachedInput = true`）、`CacheRead`、`CacheWrite`（保留 `CacheRead == 0 && CacheWrite > 0`）、`Output`（含 `Reasoning` 子集）、`Reasoning`（永不计入 `Total`）；`Input = UncachedInput + CacheRead + CacheWrite`；`Total = max(reportedTotal, UncachedInput + Output + CacheRead + CacheWrite)`（向上归一化低报 `total_tokens`）；`CacheRatio` 由获胜相干源的 `CacheRead / Input` 计算。
- **相干合并、聚合计费防双算与被丢弃归属保护（T05 原子同交）**：
  - `render_service.go` 的 `mergeCollectorResult` 以单一相干会计元组 `(Total, UncachedInput, HasUncachedInput, Input, Output, CacheRead, CacheWrite, Reasoning, CacheHot, CacheRatio)` 执行源选择——当采集器 `src.Tokens` 获胜时（`dst.Tokens == nil`、或 `src.Tokens.Total > dst.Tokens.Total`、或同 `Total` 下缓存总和更高、或同/更大 `Total` 下具备 `HasUncachedInput`），**整组原子复制全部会计维度并按获胜 `CacheRead / Input` 重算 `CacheRatio`**（仅非会计标量 `TurnDelta`/`SpeedTokSec` 独立合并），彻底消除“覆盖 `Total`/`Input`/`Cache*` 却残留失利源陈旧 `UncachedInput`”导致的聚合少算缺陷；
  - `cost_resolver.go` 的 `extractCanonicalModelUsage` 在无 `ModelUsage` 回退 `state.Tokens` 时：若 **`state.ModelUsageIncomplete == true && len(state.ModelUsage) == 0`**（模型归属因字节守卫 `cap=0` 等原因被显式丢弃），**一律返回 `(nil, false)` 严禁进入当前活跃模型聚合重算**；否则当 `state.Tokens.HasUncachedInput` 为真时取 `UncachedInput = max(0, state.Tokens.UncachedInput)`，仅对旧快照（`!HasUncachedInput`）回退 `state.Tokens.Input`；
  - **被丢弃归属全局只读冻结（覆盖已迁移 v2 会话、迁移中 v0 会话及新会话）**：在 `CostResolver.EvaluateCandidate` 中（于 Pi 分支祖先 Rule 1–4 之后），凡遇到 `state.ModelUsageIncomplete == true && len(state.ModelUsage) == 0`：
    - 若存在已提交水位 `hasEffectiveDisk`：完整冻结既有货币水位与计费锚点（保持 `disk.AccumulatedNano`、`disk.LockedUsage`、`disk.LockedBaselineNano`、`disk.StateRevision`、`disk.LastLeafEntryID`、`disk.LastBranchDepth`、`disk.LastBranchPathHash`、`disk.PiUsageAccountingVersion` 原样不变），置 **`ShouldCommit = false, NeedAuthoritativeResync = false`**，产生零账本 Outbox 写入，同时允许本次有界载荷正常只读渲染既有余额（绝不因超长 `session_name` 触发 `cap=0` 而将多模型聚合用量归入高价活跃模型永久抬高 `AccumulatedNano`/账本水位，亦不触发自动重同步死循环）；
    - 若为全新会话 `!hasEffectiveDisk`：严禁按活跃模型聚合重算或锁定未归属锚点，置 `ShouldCommit = false, NeedAuthoritativeResync = false`（仅允许只读展示显式宿主费用或空费用），直至收到权威 `model_usage` 观测。
- **Pi `cacheWrite1h` 修复、Daemon `"pi_usage_v2"` 能力协商、紧凑有界 `<= 60 KiB`（`< 64 KiB`）精确已付前缀迁移、保留 `LockedBaselineNano`、延迟锚点冻结、防旧客户端降级与账本恢复传播**：
  - **Daemon 能力协商（防新版 v2 扩展连接旧版 Daemon 误双算）**：`internal/adapter/inbound/daemon/server.go` 在 `HelloResponse.Capabilities` 中声明 `"pi_usage_v2"`；`adapters/pi/client.ts` 在 `connectStateMachine` 中检测到 `!hello.capabilities.includes("pi_usage_v2")` 时（**即使版本为 `"dev"` 或语义版本相等**），若 `!upgradedOnce && hello.capabilities.includes("shutdown")` 立即触发 `restartOutdatedDaemon` 重启升级；无论直连、重启回退（含 shutdown ACK 失败）还是全新拉起，**凡最终握手能力仍缺失 `"pi_usage_v2"` 一律 fail-closed 断开 socket 并返回 `null`**（绝不向旧版 Daemon 发送 v2 `model_usage` 导致 Long→Normal 双重计费与 `mergeModelUsageMax` 污染，前端平滑回落安全离线 `modelLabel`）。
  - **紧凑有界线格式 `pi_migration` 与四阶段全信封 `<= 60 KiB`（`<= 61,440 B < 64 KiB`）无条件预算守卫**：为严守 Pi IPC 载荷 `<= 60 KiB`（`MAX_PAYLOAD_BYTES = 60 * 1024 = 61_440`，严格 `< 64 KiB`）既有契约并彻底消除 32 × 400 字符长模型 ID 重复序列化膨胀以及超长 `session_name`/模型标识突破上限，`adapters/pi/state.ts` 缺 `cacheWrite5m` 时计算 `uCW1h = min(uCW, max(0, cacheWrite1h))`、`uCW5m = max(0, uCW - uCW1h)`，缺 `totalTokens` 时按 `uIn + uOut + uCR + uCW` 汇总，并携带 `usage_accounting_version: 2`；在遍历 `branch` 构建 `nextModelUsage` 期间同步以旧版 v0 规则累加并行向量，每当命中 `this.baseLeafEntryId`（**覆盖 Rule 1 同叶与 Rule 2 分支推进全部场景**）时仅构建**单个紧凑对象 `pi_migration`**（一旦收到 Daemon 返回 `sessionAccountingVersion >= 2` 立即完全省略 `pi_migration`，占 0 字节）：
    - `entries` 以 **24 位十六进制模型键摘要** `keyHash = sha256(canonicalModelID)[:12]` 索引（杜绝 400 字符模型 ID 跨映射重复），每项以定长 10 整数数组 `[uIn, out, cr, cw5m, cw1h, lIn, lOut, lCr, lCw5m, lCw1h]` 编码 `v2` 与 `v0`（Rule 1 同叶置 `base_leaf_same_as_current: true` 省略 `v2`；`v0 == v2` 时省略 `v0`）；按需 Case C 响应 `paid` 编码为 `{ h: sha256("pi-v0-target\x00"+10ints)[:8], m: true|false, v?: [10 ints] }`（不回显冗余 10 字段 `target_legacy_v0` 对象）；Daemon 回传的 `sessionMigrationPrefixTargets` 同步采用紧凑 `map[keyHash][10]int64`（32 模型约 `2.4 KiB`；32 × 400 字符全 Case C 请求总载荷约 `28.9 KiB <= 60 KiB`！）；
    - **四阶段全信封 `<= 60 KiB`（`<= 61,440 B`）硬守卫与发送前 Fail-Closed 闸门**（所有 `incomplete`/`budget_exceeded` 标记必须在最终 UTF-8 字节复检**之前**写入，绝不在复检后追加字段）：
      1. **Stage 1（优先降级 `pi_migration.entries`）**：若完整 JSON UTF-8 字节数 `> 61_440` 且存在 `pi_migration.entries`，替换为 `pi_migration = { incomplete: true, budget_exceeded: true }` 并复检 UTF-8 字节数（优先保全 `model_usage` 完整不误伤常规展示/计费）；
      2. **Stage 2（裁剪 `model_usage`）**：若仍 `> 61_440` 且存在 `model_usage`，先置 `model_usage_incomplete = true`，再依次按 `cap = 16, 8, 4, 2, 1, 0`（`cap = 0` 删除 `model_usage`）缩减并在每步复检 UTF-8 字节数；
      3. **Stage 3（裁剪/省略纯展示性可选信封元数据，严禁修改任何计费身份或完整性字段）**：若 `cap = 0` 后仍 `> 61_440`，依次有界裁剪或省略纯展示可选字段并在每步复检 UTF-8 字节数：(a) 将 `session_name` 按 UTF-8 安全截断至 `<= 256 B`（仍超则省略），并省略 `git_branch`、`model.display_name`（如与超长 `model.id` 重复的展示副本）、`model.thinking_level`、`model.route_tag`；(b) 省略 `rate_limit_headers`、`tools`、`mcp`、`activity`、`speed`；全程**绝不**截断或篡改计费身份与完整性字段（`session_id`、`model.id`、`model.provider`、`branch_proof`、`usage_accounting_version`、`model_usage_incomplete`、`pi_migration` 标记）；
      4. **Stage 4（最终 UTF-8 字节复检与发送前 Fail-Closed 闸门）**：对携带全部不完整/超预算标记后的最终 JSON 复检 `Buffer.byteLength(JSON.stringify(payload), "utf8") <= 61_440`；若因必选身份/祖先证明字段本身超限仍 `> 61_440`，`toPayload()` 返回 `null`（且 `DaemonClient.render()` 在写 socket 前双重校验 `<= 61_440 B`，超限直接返回 `null` 零发送），`extension.ts` 遇到 `null` 不置 `dirty = true`（零自动重试循环）并安全回落离线 `modelLabel`，无条件保证线上绝不发出 `> 61,440 B`（`60 KiB < 64 KiB`）的 Pi 载荷且绝不破坏计费身份。
  - **已迁移会话拒收旧版 v0 客户端降级**：当 `hostID == "pi" && hasEffectiveDisk && disk.PiUsageAccountingVersion >= 2 && state.PiUsageAccountingVersion < 2` 时，**严格 fail-closed 拒收**（`RejectedByAncestry = true, ShouldCommit = false`，完整冻结 `disk` 余额/水位/叶/版本为 `2` 不变），防止旧版 v0 客户端以双算 5m 写数据污染已迁移会话。
  - `CostResolver` 在既有 Pi 分支祖先裁决（Rule 1–4，Rule 3 严格先于 Rule 4）之后，对非分叉迁移（`!isFullRebuild && !policyChanged && hostID == "pi" && hasEffectiveDisk && !disk.LegacyFloorPending && disk.HasAuthoritativeModelUsage && disk.PiUsageAccountingVersion < 2 && state.PiUsageAccountingVersion >= 2`）执行**数学精确已付前缀无损迁移**：
    - **显式要求权威当前观测 + 完整迁移证据，区分“瞬态重同步”与“永久预算溢出/归属丢弃非循环延迟”**：
      - 若 `(state.ModelUsageIncomplete && len(state.ModelUsage) == 0)` 或 `(state.PiMigration != nil && state.PiMigration.BudgetExceeded)`（或 `curUsage ∪ disk.LockedUsage` 发生 96-bit `keyHash` 碰撞）：完整证据或模型归属无法装入 `60 KiB` 线格式预算 → **显式 fail-closed 非循环延迟**（冻结完整计费锚点，`ShouldCommit = false, NeedAuthoritativeResync = false`，绝不无限重同步循环亦不回退活跃模型聚合重算）；
      - 若 `!hasAuthoritativeModelUsage`（缺省或空 `model_usage` 且 `!state.ModelUsageIncomplete`）或 `state.ModelUsageIncomplete`（部分截断非空 `model_usage`）或 `state.PiMigration == nil || state.PiMigration.Incomplete` 或 `!useCalc || !calcFound`：**立即冻结完整计费锚点**——严禁推进 `StateRevision`/`LastLeafEntryID`/`LastBranchDepth`/`LastBranchPathHash`/`LockedUsage`/`LockedBaselineNano`/`PiUsageAccountingVersion`，置 `ShouldCommit = false, NeedAuthoritativeResync = true` 并回传 `disk.LastLeafEntryID` 与 `disk.StateRevision`，使客户端保持旧锚点直至完整权威重试到达！
    - **三类完备判定与按需 O(1) 精确已付前缀重建（消除聚合向量欠定性与跨桶错算）**：对每个在 `disk.LockedUsage` 中有非零记录的 `modelID`（既往完全未定价模型如 `B` 绝不写入 `recalibratedLockedUsage`，目录补价后全量计收），以 `kh := piModelKeyHash(m)`（24 位 hex）解析 `old := disk.LockedUsage[m]`、`v2Base`（同叶取 `curUsage[m]`，否则取 `entry.V2Base`）与 `legacyBase`（`entry.LegacyV0`，缺省同 `v2Base`）：
      - **Case A（完全覆盖：`old == legacyBase` 全部 10 维相等）**：数学唯一证明 `baseLeafEntryId` 前该模型全部非零消息均已计费锁定 → `recalibratedLockedUsage[m] = v2Base`（O(1) 即刻完成，覆盖 99.99% 真实升级，精确处理 `cacheWrite1h`、显式 `cacheWrite5m` 及 `>200k` 阈值重分类）；
      - **Case B（零膨胀无重分类：`legacyBase == v2Base` 全部 10 维相等且 `old` 逐维 `<= legacyBase`）**：因每条消息均满足 `v0_i.5m >= v2_i.5m`、`v0_i.1h >= v2_i.1h` 且 `prompt_v0_i >= prompt_v2_i`，总和相等数学证明截至 `baseLeafEntryId` 每条消息均满足 `v0_i == v2_i` → `recalibratedLockedUsage[m] = old`（O(1) 即刻完成）；
      - **Case C（部分覆盖且存在 v0→v2 膨胀/重分类，或 `old` 存在非单调越界：`old != legacyBase && (legacyBase != v2Base || !(old <= legacyBase))`）**：因仅凭聚合三元组 `(old, legacyBase, v2Base)` 存在数学欠定（同三元组可对应先付隐式 5m 或先付显式 5m 两种不同历史，亦无法区分已付 LongContext 与未付 Long→Normal 重分类消息），转入**按需精确已付前缀查询**：
        1. 若 `entry.PaidPrefix == nil || entry.PaidPrefix.TargetLegacyV0Hash != piVectorHash(old)`：`CostResolver` 将 `kh: oldTo10Tuple(old)` 收集至 `SessionMigrationPrefixTargets`（连同 `SessionAccountingVersion` 经 `port.RenderResult`/`port.PreparedRender` → `RenderService` → `daemon.RenderResponse` 回传）、完整冻结计费锚点并置 `ShouldCommit = false, NeedAuthoritativeResync = true`；Pi 扩展将 `pendingMigrationPrefixTargets` 绑定至 `(baseLeafEntryId, baseStateRevision)` 保留直至 `sessionAccountingVersion >= 2` 或锚点变更（避免 `matched == false` 延迟会话在后续每轮重复重同步），且 `extension.ts` 将该查询摘要纳入 `resyncKey` 触发单次自动重同步且绝不死循环；
        2. Pi 扩展 `adapters/pi/state.ts` 按规范化模型键摘要 `kh`（不受 `MAX_MODEL_USAGE_ENTRIES` 截断影响）顺序扫描 `branch[0 .. baseLeafIdx]` 维护累积 `(prefixV0[kh], prefixV2[kh])`；由单调性定理（`v0_i >= 0` 且 `v0_i == 0 ⇒ v2_i == 0`），沿同一分支凡满足 `prefixV0[k] == targetOld` 的任意前缀位置均必然对应**数学唯一**的 `prefixV2[k]`；Pi 在 `pi_migration.entries[kh].paid` 中以紧凑定长格式 `{ h: targetHash, m: true|false, v?: [10 ints] }` 回传（含分支中完全未出现的已锁定模型 `m: false`）；
        3. `CostResolver` 收到匹配 `TargetLegacyV0Hash == piVectorHash(old)` 的响应后，仅当 `res.Matched == true` 且 `paidV2` 通过全部数学不变式校验（逐维 `0 <= paidV2 <= v2Base`；两桶合计 `UncachedInput`/`Output`/`CacheRead` 与 `old` 严格相等；合计 `paidV2.CacheWrite1h <= old.CacheWrite1h`；合计 `0 <= old.CacheWrite5m - paidV2.CacheWrite5m <= old.CacheWrite1h`；`paidV2.LongContext` 逐维 `<= old.LongContext`，因消息只能由 Long→Normal 不可反向）时，采用 **`recalibratedLockedUsage[m] = res.PaidV2`** 完成精确迁移（混合留存 100 写、History A vs History B、以及已付 LongContext + 未付 Long→Normal 跨桶不同费率均 100% 精确计费！）；
        4. **显式 Fail-Closed 延迟策略**：若 `res.Matched == false`（分支上经全扫证实不存在与 `old` 相等的前缀，如历史文件被外部篡改）或任意数学不变式校验失败，**一律 fail-closed 延迟迁移**——冻结完整计费锚点（`ShouldCommit = false`, 保持 `disk.AccumulatedNano` 与 `PiUsageAccountingVersion < 2` 不变）并置 **`NeedAuthoritativeResync = false`**（绝不重复重试循环，绝不猜测估算或跨桶错算）。
    - **保留独立货币基线 `LockedBaselineNano` 防聚合水位双算**：构造 `evalDisk` 时，**凡 `disk.HasLockedBaselineNano == true` 一律原样保留 `evalDisk.LockedBaselineNano = disk.LockedBaselineNano`（包含合法 `$0` 基线！）**，仅当 `!disk.HasLockedBaselineNano`（旧版无显式基线）时回退 `disk.AccumulatedNano`；`disk.AccumulatedNano` 仍独立作为单调下限（`effectiveNano = max(rawLockedBasePlusDelta, disk.AccumulatedNano)`），杜绝“权威 `$0` → 聚合 `$2` → 权威 `A+B` 误算为 `$4`”回归！随后锁定 `mergeModelUsageMax(recalibratedLockedUsage, pricedUsage)`、`nextLockedBaseNano = rawLockedBasePlusDelta` 并升级 `PiUsageAccountingVersion = 2`（Rule 4 真分叉仍按既有规则推进 `SourceGen++` 全量重算并标 `PiUsageAccountingVersion = 2`）。
  - **全链路账本恢复传播**：`PiUsageAccountingVersion` 同步加入 `port.CostState`、`port.LedgerOutboxEntry`、`port.LedgerOutboxCommit`、`port.LedgerSessionWatermark`、`cache.sessionRecordV2` 与 `cache.archivedWatermarkV2`（含 `cache/ledger.go` `LookupSessionWatermark`），写入 `buildOutboxCommitID` 并使纯版本迁移触发 `needsRecoveryCheckpoint` 落盘，确保 `CostState` 淘汰后从活跃或归档账本水位恢复时保持 `PiUsageAccountingVersion == 2`（以及独立的 `LockedBaselineNano`）而绝不重触发校准。

### 4. Agy SQLite3/WAL 流式解析、Protobuf 线格式、共享预算与 SWR/缓存契约

1. **统一冻结 `paths.AgyCLIConfigDir(env)` 与逐级 `os.Root` 句柄链式打开器**：
   - `paths.AgyCLIConfigDir(env map[string]string) string` 精确优先级（由 `transcript/agy.go`、`settings/json_settings.go`、`agydb.Collector` 与组合根 `AgyConvRootResolver` 四处严格共用）：
     1. `ANTIGRAVITY_CLI_CONFIG_DIR`（若去空白非空：必须为绝对路径 `filepath.IsAbs`，返回 `filepath.Clean(d)`；若为相对路径一律 fail-closed 返回 `""`，绝不回落低优先级变量或进程 CWD）；
     2. `AGY_CONFIG_DIR`（同上：绝对路径返回 `filepath.Clean(d)`，相对路径 fail-closed 返回 `""`）；
     3. `GEMINI_CLI_HOME`（若去空白非空：必须为绝对路径，返回 `filepath.Join(filepath.Clean(d), ".gemini", "antigravity-cli")`；相对路径 fail-closed 返回 `""`）；
     4. `paths.HomeDir(env)`（若去空白非空且为绝对路径，返回 `filepath.Join(filepath.Clean(home), ".gemini", "antigravity-cli")`；缺失或无效 fail-closed 返回 `""`）。
   - 先校验 `<agyCLIDir>` 非符号链接/非 Windows 重解析点并打开 `cliRoot := paths.OpenPinnedRoot(agyCLIDir)`，再通过 `cliRoot.OpenRoot("conversations")` 相对父句柄打开 `convRoot`（拒绝符号链接与 Windows 目录联接点）；全部 `.db`/`-wal`/`-journal` 探测与打开绑定至 `convRoot` 并在接受扫描前复验 `cliRoot` 与 `convRoot` 身份（Windows 显式校验 `FILE_ATTRIBUTE_REPARSE_POINT == 0`）。任何非空 `-journal` 在快速探测与最终校验一律 fail-closed 拒绝并阻断旧缓存。
2. **单一共享 `OperationBudget` 交接与存储层预留哨兵前置限流读（贯穿签名/版本/缓存/重试/B-tree/Protobuf）**：
   - `type OperationBudget struct { Ctx context.Context; Deadline time.Time; MaxReadBytes, UsedReadBytes int64; MaxAllocBytes, UsedAllocBytes int64; MaxPages, UsedPages int; MaxRows, UsedRows int; MaxProtoFields, UsedProtoFields int }`（默认 `200ms`、`128 MiB` 读、`32 MiB` 分配、`32_768` 页、`100_000` 行、`65_536` Protobuf 字段/BLOB、`16 MiB` 单 BLOB、`4 MiB` 静态缓存上限），提供 `RemainingReadBytes()`、`RemainingAllocBytes()` 与**预留 1 字节溢出哨兵配额**的 `EffectiveCacheReadCap(staticMax) := min(staticMax, RemainingReadBytes()-1, RemainingAllocBytes())`（若 `<= 0` 直接跳过读缓存不进入存储层），每次重试、每页、每 WAL 帧、每字段循环前检查 `budget.Check()`；累计数值使用防溢出 checked 加法。
   - **签名探测与采集预算共享交接**：`agydb.Collector` 实现 `port.ScopedBudgetCollector`（`WithOperationBudget(ctx) context.Context`）；`SWRCoordinator` 与 `InspectService` 在执行 `ChangeSignature(ctx, ...)` 之前调用一次 `WithOperationBudget(ctx)` 并将同一 `ctx` 透传至后续 `CollectWithStatus(ctx, ...)`，确保探测读字节与后续缓存读、WAL 校验、B-tree 扫描、Protobuf 解码严格共用同一 `OperationBudget`。
   - **存储层动态上限前置单次分配限流读（禁 `io.ReadAll` 倍增，零 1B 越界）**：`FileCache`、`lockedEntryCacheStore`、`StagingCacheStore` 与 `ReadOnlyCacheStore` 均实现 `port.BoundedCacheStore`（`ReadBounded(bucket, key string, maxBytes int64) port.BoundedReadResult`）。`agydb.Collector` 进入存储层**之前**先以 `effCap := budget.EffectiveCacheReadCap(4 MiB)` 计算有效负载上限（为 1 字节溢出哨兵预留 `RemainingReadBytes() - 1`，确保总读字节 `<= effCap + 1 <= RemainingReadBytes()` 永不超限）；`FileCache.ReadBounded` 通过 `os.Open` + `f.Stat()`（`info.Size() > maxBytes` 直接返 `Oversized: true, BytesRead: 0, AllocBytes: 0`）+ 单次精确分配 `make([]byte, info.Size())` + `io.ReadFull`（若文件在读期间缩小触发短读，返 `Found: false` 并如实报告 `BytesRead`/`AllocBytes`）+ 1 字节栈数组溢出哨兵读取（杜绝 `io.ReadAll` 2× 放大）；`StagingCacheStore.ReadBounded` 先校验 `int64(len(ent.data)) <= maxBytes` 后方做精确单次防御拷贝（超限零拷贝返 `Oversized: true`）；`agydb.Collector` 无论成功、超限、短读或失败均将 `res.BytesRead` 与 `res.AllocBytes`（按实际 `cap(data)`）实时计入 `OperationBudget`（底层未实现 `BoundedCacheStore` 时 fail-closed 跳过缓存）。
3. **分离缓存复用与扫描一致性的 `DBVersionIdentity` 契约、尝试局部隔离汇聚器与 WAL/DDL 规范**：
   - **冻结 `DBVersionIdentity` 字段与双谓词**：
     ```go
     const MaxContentHashedDBBytes = 16 << 20 // 16 MiB: >16 MiB prohibits cache reuse, still permits bounded scan!
     type DBVersionIdentity struct {
         ScanConsistent      bool   `json:"scanConsistent"`    // readable DB>=100B, no non-empty -journal, valid WAL checksums
         StableFileID        bool   `json:"stableFileId"`      // DBIno != 0 && (!HasWAL || WALIno != 0)
         HasContentDigest    bool   `json:"hasContentDigest"`  // true iff DBSize <= 16 MiB and DBContentSHA256 was computed
         DBDev               uint64 `json:"dbDev"`
         DBIno               uint64 `json:"dbIno"`
         DBSize              int64  `json:"dbSize"`
         DBMtimeNs           int64  `json:"dbMtimeNs"`
         DBHeader100SHA256   string `json:"dbHeader100Sha256"` // SHA-256 of main DB [0..100)
         DBContentSHA256     string `json:"dbContentSha256,omitempty"` // streaming SHA-256 of [0..DBSize) (32 KiB buffer) when <= 16 MiB
         HasWAL              bool   `json:"hasWal"`
         WALDev              uint64 `json:"walDev,omitempty"`
         WALIno              uint64 `json:"walIno,omitempty"`
         WALSize             int64  `json:"walSize,omitempty"`
         WALMtimeNs          int64  `json:"walMtimeNs,omitempty"`
         WALSalt1            uint32 `json:"walSalt1,omitempty"`
         WALSalt2            uint32 `json:"walSalt2,omitempty"`
         MaxCommittedFrame   uint32 `json:"maxCommittedFrame,omitempty"`
         CommittedDBPages    uint32 `json:"committedDbPages,omitempty"`
         LastCommitChecksum0 uint32 `json:"lastCommitChecksum0,omitempty"`
         LastCommitChecksum1 uint32 `json:"lastCommitChecksum1,omitempty"`
         CommittedWALHash    string `json:"committedWalHash,omitempty"` // SHA-256 over WAL 32B header + committed frames [1..MaxCommittedFrame]
     }
     ```
     - **三档明晰语义**：
       1. **允许缓存复用（`EqualForCache(other) bool` → 跳过 B-tree 遍历，`BTreePagesRead == 0`）**：要求双方 `ScanConsistent && StableFileID && HasContentDigest` 且全部冻结字段（含 `DBContentSHA256` 与 `CommittedWALHash`）相等（全部读字节与 32 KiB 缓冲分配计入共享 `OperationBudget`）；
       2. **禁止缓存复用但允许有界扫描（`EqualForScanConsistency(other) bool`）**：用于 `DBSize > 16 MiB`（`HasContentDigest == false`）或平台缺稳定 inode（`StableFileID == false`，额外要求已打开句柄的 `os.SameFile(preInfo, postInfo)` 为真）——比较 `ScanConsistent`、100B 头 `DBHeader100SHA256`、`DBDev`/`DBIno`/`DBSize`/`DBMtimeNs`、完整 WAL 字段（`HasWAL`/`WAL*`/`WALSalt*`/`MaxCommittedFrame`/`CommittedDBPages`/`LastCommitChecksum*`/`CommittedWALHash`）与 `a.HasContentDigest == other.HasContentDigest`；**且凡双方均已计算内容摘要（`a.HasContentDigest && other.HasContentDigest`，即 `DBSize <= 16 MiB`，无论 `StableFileID` 真假！）一律强制要求 `a.DBContentSHA256 != "" && a.DBContentSHA256 == other.DBContentSHA256`**（可检出的内容摘要失配必须使扫描尝试失效！）；仅对无内容摘要的 `> 16 MiB` 大库（`!HasContentDigest`）沿用有界头/元数据/`os.SameFile`/WAL 校验和回退，无需二次全量哈希；
       3. **库级失败**：不可读/路径逃逸/非空 `-journal`/WAL 头损坏/B-tree 或 DDL 结构损坏/4 次前后一致性重试失败/`OperationBudget` 耗尽/非空 `gen_metadata` 零可用行 → `DBReadFailed = true, Available = false`。
   - `ScanDatabase(budget *OperationBudget, cliDir, convID string, newSink func() ScanSink) (*ScanSummary, ScanSink, error)`：最多 4 次重试，每次尝试新建独立 `ScanSink`，读后校验 `pre.EqualForScanConsistency(post)` 与 `cliRoot`/`convRoot` 身份（含无稳定 inode 时的 `os.SameFile`）全部通过即返回获胜 sink，失败尝试结果整体丢弃零泄漏；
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
   - **行级拒收 vs 库级失败、尾行回退、`CompactedActive` 与 Orchestrator 切出**：
     - **行级拒收**：单条空/损坏/`> 16 MiB` 的 `gen_metadata` 行仅跳过该行（仍递增 `PhysicalRowCount`/`MaxSQLIdx`），向前取最近可用行（仅当非空 `gen_metadata` 表全部行均不可用即 `PhysicalRowCount > 0 && UsableGenCount == 0` 时升级为库级失败）；单条 `<= 16 MiB` 损坏 `CHECKPOINT` 载荷回退至 `max(1, floor((len(payload)+2)/3))` 字节估算，超 `16 MiB` 载荷跳过该 `CHECKPOINT` 行；
     - **库级失败**：不可读/路径逃逸/非空 `-journal`/B-tree 或 DDL 结构损坏/预算耗尽/4 次重试失败/非空表零可用行一律置 `DBReadFailed = true, Available = false` 并降级至 `stdin + transcript.jsonl`；
     - `CompactedActive` 仅认 `step_type==23 && status ∈ {0, 3}` 且被后续完成 `PLANNER` 步（`step_type==15 && status==3`）或更高 `last_step_index` 生成行独立清除；从 Orchestrator 切往普通单模型时按模型切换降级 `stdin_pct_only`。
5. **冻结双谓词缓存、存储层预留哨兵限流读、条件暂存与强制失效 SWR**：
   - 缓存键与 SWR 域键统一为 `sha256(canonicalConvRoot + "\x00" + convID)[:16]`；`ReadFileVersionTag` 完成主库校验与 WAL 校验（读字节计入 `OperationBudget`）后，若 `EqualForCache` 命中则直接返回缓存（`BTreePagesRead == 0`）；未命中或 `DBSize > 16 MiB` / `!StableFileID` 时经 `EqualForScanConsistency` 执行确定性有界流式全扫（杜绝稀疏索引/interior 页分裂等局部增量反例）；
   - `agydb.Collector` 保留真实 `commitStore`（`LockedCacheStore`），读缓存经 `budget.EffectiveCacheReadCap(4 MiB)`（预留 1B 哨兵）与 `port.BoundedCacheStore.ReadBounded` 执行，请求态通过独立 `ConditionalStagingCacheStore.StageConditional("agydb", ...)` 延迟至重载复验通过后在 `WithEntryLock("agydb", ...)` 内校验单调水位原子写盘；`FileCache.PruneOlderThan` 对 `"agydb"` 同步启用锁内复验；
   - `port.ChangeSignatureCollector`（`ChangeSignature(ctx, state)`）返回结构化 `ChangeSignatureResult{Status: ChangeSigValid|ChangeSigInvalidate|ChangeSigAbsent, Signature}`，`SWRCoordinator` 先调用 `ScopedBudgetCollector.WithOperationBudget(ctx)` 再执行探测与采集，遇 `ChangeSigInvalidate`/`ChangeSigAbsent` 强制禁返陈旧缓存（即便熔断开启或剩余预算 `< 25ms`），且对 `"agydb"` 使用 `DeferPublication: true` 仅在重载复验后发布验证扫描绑定的 `ScanChangeSig`。

### 5. Codex 旧 v3 游标遥测迁移、零泄漏块对齐哈希与连续性破坏完整状态机

- **零原始输入残余的 64B 块对齐增量全前缀 SHA-256**：`CursorState` 仅持久化 `AlignedPrefixOffset`（严格为 `64` 的整数倍 `<= Offset`）、`AlignedPrefixHashState`（在 `nx == 0` 的 64B 块边界调用 `sha256.MarshalBinary`，持久化前校验并断言内部残余输入区 `[36..100)` 全为 `0x00`，绝不含任何原始 rollout 明文）以及十六进制 `FullPrefixSHA256`（仅内存中回读/喂入 `[AlignedPrefixOffset, Offset)` 最多 63 字节后求得）。增量恢复时反序列化 `AlignedPrefixHashState`、从已验证打开句柄回读 `<= 63` 字节尾部并核验匹配 `disk.FullPrefixSHA256` 后再继续增量追加。
- 当 `disk` 命中且与活文件连续（`isCursorContinuousWithFile` 为真）但 `disk.TelemetryFieldsVersion < 1` 时，扫描器选择专用 `CandidateTelemetryMigration` 并从 byte 0 扫至 `scanEnd`（同时覆盖**等偏移 `ProbeOffset == disk.Offset`** 与**前进偏移 `ProbeOffset > disk.Offset`**，排除出 `NoChange`）。
- **连续性破坏时（`CandidateFullRebuild`）严格按 3 分支顺序处理，杜绝旧 v1/v2 未变更文件误重算**：
  1. **分支 1 — 缺失或旧版非 v3 schema 重建（`!hasDisk || (disk.SchemaVersion != cursorSchemaVersion && disk.SourceGen == 0)`，完整保留既有 `collector.go:548–558`）**：`CostEnabled == true` 锚定 `SourceGen = maxUint64(1, cand.PersistedSourceGen)`（如 `5` 保持 `5`，零历史重算！）、`SourceGenUnanchored = false, UnanchoredSawRebuild = false`；`CostEnabled == false` 置 `SourceGen = 1, SourceGenUnanchored = true, UnanchoredSawRebuild = false`；
  2. **分支 2 — 连续性破坏的零代 v3 游标（`hasDisk && disk.SchemaVersion == cursorSchemaVersion && disk.SourceGen == 0`，独立于缺失的 `SourceGenUnanchored` 标志）**：
     - 若为真实文件替换/截断（`!(disk.Offset == 0 && (disk.Inode == 0 || disk.Inode == liveInode))`）：`CostEnabled == true` 时置 `next.SourceGen = maxUint64(1, cand.PersistedSourceGen) + 1, SourceGenUnanchored = false, UnanchoredSawRebuild = false`；**`CostEnabled == false` 时置 `next.SourceGen = 1, SourceGenUnanchored = true, UnanchoredSawRebuild = true`**（保留停计费期间发生替换的证据，待后续恢复计费时自动校准为 `max(1, PersistedSourceGen) + 1`，杜绝 `1 < 5` 永久停计费）；
     - 若为同 inode 零偏移初始完成：`CostEnabled` 时锚定 `UnanchoredSawRebuild ? max(1, PersistedSourceGen)+1 : max(1, PersistedSourceGen)`；`!CostEnabled` 时置 `SourceGen = 1, SourceGenUnanchored = true`；
  3. **分支 3 — 既有 `disk.SourceGenUnanchored`、零偏移同 inode 正代及默认真替换分支**：保持不变。
- 锁内校验 `verifyTelemetryMigration(disk, hasDisk, cand, liveF, liveSize, liveInode)`：
  1. 先按确定性规则（第 4 步）计算候选期望的迁移后目标 `expected`（含期望 `SourceGen`、`SourceGenUnanchored`、`UnanchoredSawRebuild` 及计费观测向量）；
  2. **严格兼容性校验的并发胜者识别**：若锁内发现 `disk.TelemetryFieldsVersion >= 1`：
     - **仅当** `cand.ProbeOffset == disk.Offset && isCursorContinuousWithFile(disk, liveF, liveSize, liveInode)` **且** `isCompatibleMigrationWinner(disk, expected)`（要求 `SourceGen`、`SourceGenUnanchored`、`UnanchoredSawRebuild` 及计费相关 `Tokens`/`ModelUsage` 完全一致）时，幂等收敛返回并发胜者（零覆写）；
     - 凡并发胜者与候选预期不兼容（如 `!CostEnabled` 胜者写入 `SourceGen=1, SourceGenUnanchored=true` 而 `CostEnabled` 暂存候选预期 `SourceGen=5, SourceGenUnanchored=false`，或盘面偏移已前进）：**严格拒绝（`ok = false`）**——直写路径由有界重试循环切入常规重扫/校准后再计费，暂存 `PrepareRender` 回调立刻返回 **`port.ErrStagedCommitConflict`** 防止提交失配计费！
  3. 校验 `cand.BaseSourceGen == disk.SourceGen`（允许 `0 == 0` 与 `N == N`）、`cand.ProbeOffset >= disk.Offset`、`isCursorContinuousWithFile`、`BaseOffset`/`BaseTailAnchor` 与 `verifyCandidateScanAndProbeAnchors`；
  4. **确定性非零 `SourceGen` 锚定规则（结果恒 `>= 1`）**：
     - 已锚定正代（`disk.SourceGen > 0 && !disk.SourceGenUnanchored`）：保持 `next.SourceGen = disk.SourceGen`（绝不推进，零计费重置）；
     - 未锚定正代（`disk.SourceGen > 0 && disk.SourceGenUnanchored`）：同 `CandidateIncremental`（`CostEnabled` 时按 `UnanchoredSawRebuild ? max(disk.SourceGen, PersistedSourceGen)+1 : max(1, PersistedSourceGen)` 校准并清未锚定标志；`!CostEnabled` 保持）；
     - 零代连续旧游标（`disk.SourceGen == 0`）：`CostEnabled` 时按 `UnanchoredSawRebuild ? max(1, PersistedSourceGen)+1 : max(1, PersistedSourceGen)` 锚定持久化计费水位（`SourceGenUnanchored=false`）；`!CostEnabled` 时置 `next.SourceGen = 1, SourceGenUnanchored = true`（保留 `UnanchoredSawRebuild` 供后续开计费时校准）。

## ADDED Requirements

### Requirement: `context.budgetMode` 与 `behavior.agyLocalDb` 配置契约、防折叠别名/空值 AST 与全链路延迟发布门控

The configuration and policy system SHALL support `context.budgetMode` (`"autoCompact"` default or `"physical"`, reflected in CLI `preview` and TUI Studio) and `behavior.agyLocalDb` (boolean, default `true`), reject JSONC `null`, empty strings, ASCII casing and Unicode simple-folding (`strings.EqualFold`, e.g., U+017F `ſ`) aliases, duplicate effective keys (including `\u`-escaped duplicates), and duplicate `hostOverrides` host map keys in raw AST validation before decoding across root and `hostOverrides`, enforce `config.ResolveEffectiveAgyLocalDb` independently of display flattening (denying on any `false` across global/workspace root/host, `loadErr != nil`, or IPC untrusted `ConfigPath`), defer all `agydb` cache writes, SWR publication, and background refreshes in both ordinary and prepared renders until post-collection policy revalidation succeeds (treating `!valid` digest or reload error as denial), record `config.SecurityWarning` on blocked workspace relaxation, and expose defaults in `ConfigService.Get`, `config get/set/unset/apply`, and both schema levels.

#### Scenario: 配置读写、JSONC `null`/Unicode 折叠别名/重复键/重复 host 键拒绝、工作区压制全局 host、IPC 与普通渲染中途撤权零发布

- **GIVEN** (a) 全局设 `behavior.agyLocalDb = false`；(b) 全局 `hostOverrides.agy.behavior.agyLocalDb = true` 而工作区根设 `behavior.agyLocalDb = false`；(c) 配置文件含 `{"behavior":{"agyLocalDb":null}}`、`{"behavior":{"AgyLocalDb":false}}`、`{"behavior":{"agyLocalDb":false,"\u0061gyLocalDb":true}}`、`{"ho\u017ftOverrides":{"agy":{"behavior":{"agyLocalDb":true}}},"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}}}}`（U+017F `ſ` 折叠别名）或 `{"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}},"AGY":{"behavior":{"agyLocalDb":true}}}}`；(d) Daemon IPC 传入不含 `agyLocalDb` 的非默认 `ConfigPath`；(e) 普通渲染（非 `PrepareRender`）采集后经 `SetTestAfterCollectHook` 将磁盘配置改为 `behavior.agyLocalDb = false` 或改为不可读权限/损坏文件（触发 `!valid`）
- **WHEN** 分别执行配置加载、合并、CLI `config get/set/unset/apply`、Daemon 渲染与普通渲染
- **THEN** (a) 默认 `config get` 返回 `"autoCompact"` / `"true"`，工作区放宽被拒并记 `config.SecurityWarning`；(b) 权威裁决与合并结果均为 `false`；(c) 五类非法 AST 全部报错并 fail-closed 禁读；(d) IPC 强制 `agyLocalDbAllowed = false`；(e) 普通渲染撤权或 `!valid` 后，`state.AgyDB == nil`、磁盘 `"agydb"` 缓存零写入、SWR 零发布、无后台刷新启动且 `SessionSnapshot` 显式持久化 `AgyLocalDbDenied = true`

### Requirement: 零依赖纯 Go 逐级 `os.Root` 句柄链式钉住 Zero-Mutation 只读 SQLite3/WAL 流式解析

When reading Agy `<agyCLIDir>/conversations/<convId>.db`, the pure-Go read-only SQLite reader SHALL pin `<agyCLIDir>` first (rejecting symlinks and Windows reparse points), open `conversations` relative to that handle via `cliRoot.OpenRoot("conversations")`, perform all `.db`/`-wal`/`-journal` checks and reads through that pinned handle with `os.SameFile` and post-scan parent/child directory identity revalidation, enforce one shared `OperationBudget` (`ctx`, `200ms`, `128 MiB` read, `32 MiB` alloc, page/row/field caps) handed off across signature probes (`ScopedBudgetCollector`), pre-allocation bounded cache reads (`BoundedCacheStore.ReadBounded` capped at `4 MiB`), WAL validation, retries, B-tree traversal, and decoding, freeze `DBVersionIdentity` fields and equality (charging WAL validation reads to the shared budget, treating unverifiable identities as miss/invalidation, and skipping B-tree traversal pages only on verified match), isolate each retry inside a fresh attempt-local `ScanSink` (discarding rejected attempts completely), fail closed on any non-empty `-journal` (propagating `ChangeSigInvalidate` to forbid stale SWR reuse even under open circuit or `<25ms` budget), apply committed WAL frames with `0x377f0682`/`0x377f0683` endianness-aware checksums, shrink eviction, and committed Page 1 re-parsing, lexically parse `sqlite_schema` with exact SQLite `INTEGER PRIMARY KEY` alias rules and literal `DEFAULT` values, and NEVER create or modify `-shm`, `-wal`, `-journal`, or `/tmp` copies.

#### Scenario: 真实 `sqlite3` 活跃连接 WAL 叠加、缩容防复活、recycled WAL、同 inode 同头改数据页、`>16 MiB` 大库一致扫描、列默认值、4 种主键与尝试隔离重试

- **GIVEN** 保持受控活跃 `sqlite3` 连接（`PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0`），分别构造：(a) Page 1 100B 偏移、reserved 字节、9B varint、3 条本地/overflow 分支、`>64 KiB` BLOB、`pageSize=65536`、`cellContentOffset=0`；(b) 独立测试有效未提交尾帧、旧 salt 残留尾帧、校验和损坏帧、`0x377f0682`/`0x377f0683` 双端序与物理大小/尾字节不变的 recycled WAL 复写（含缓存命中/失效验证）；(c) **同 inode、同大小（如 8,192B）、同 mtime、100B 主库头完全一致但 Page 2 数据页不同的原地改写**与换 inode 等长替换、**`StableFileID = false` 下同大小（8,192B）/同 mtime/同 100B 头/`os.SameFile == true` 的 Page 2 异内容摘要对及其未变更正例对照**，以及**未变更的 `> 16 MiB` 主库（含 1 条有效早行 + 1 条 `> 16 MiB` 超大尾行）**；(d) 事务缩容后再增长及 WAL-only Page 1 建表；(e) `ALTER TABLE steps ADD COLUMN status INTEGER DEFAULT 3`；(f) 4 种主键声明（含 `INT PRIMARY KEY` 稀疏插入 `1,2,5` 后插 `3`）；(g) 第 1 次尝试扫到后续消失的 `gen_metadata`+`CHECKPOINT` 后撕裂失败、第 2 次尝试成功
- **WHEN** 执行 `ReadFileVersionTag` 与 `ScanDatabase` 差分对照真实 `sqlite3` 输出并监测扫描期目录状态
- **THEN** 全部结果逐字节一致（同 inode 同头改数据页、换 inode 等长替换与 recycled WAL 均精确判 `EqualForCache == false`，`DBSize <= 16 MiB` 未变命中时 `BTreePagesRead == 0`；**`StableFileID = false` 小库异内容摘要精确判 `EqualForScanConsistency == false` 使尝试失效，同条件未变更正例判 `EqualForCache == false && EqualForScanConsistency == true` 成功完成扫描**；**`> 16 MiB` 大库禁止缓存复用 `EqualForCache == false` 但经 `EqualForScanConsistency == true` 成功完成扫描、跳过超大尾行并回退至更早有效行 `Available == true`**；稀疏 `INT PRIMARY KEY` 全扫不漏 `idx=3`，被拒尝试 1 的行零泄漏至最终 sink），宿主目录零新增/修改 `-shm`/`-wal`/`-journal`，`/tmp` 零副本

#### Scenario: 祖先/目录替换逃逸、非空 `-journal` 强制穿透熔断 SWR、100 MiB 畸形缓存与临近耗尽/精确边界哨兵限流及取消 Fail-Closed

- **GIVEN** 分别构造：(a) 校验 `<agyCLIDir>` 后经钩子替换 `conversations` 目录为外部符号链接/联接点，以及叶符号链接；(b) `WITHOUT ROWID`/生成列/非常量默认值；(c) 非空 `-journal` 出现于 SWR 已缓存且熔断开启或剩余预算 `< 25ms` 的会话；(d) `100 MiB` 畸形 `"agydb"` 缓存文件、前置探测/WAL 已耗 31 MiB（仅剩 1 MiB 分配预算）面对有效 3 MiB 缓存文件与暂存防御拷贝、**精确读边界增长（`RemainingRead=524288`, `Stat=524288` 预留 1B 哨兵直接拒读零分配；以及 `Stat=524287` 读后增长至 `524288` 时总读字节恰好 `== 524288` 永不越界至 `524289`）**及读中文件缩容短读，以及探测 + 扫描组合超限或已取消上下文
- **WHEN** 执行 `agydb`、`SWRCoordinator` 与 `RenderService`
- **THEN** 全部 fail-closed 拦截且不复用旧 SWR 缓存、100 MiB 缓存与超剩余预算缓存均在分配前被 `ReadBounded` 拒读（零 `io.ReadAll` 放大，精确边界增长总读字节严格 `<= MaxReadBytes`，短读 fail-closed 且成功/失败路径全程精确记账），`RenderService` 静默降级至现有 `stdin + transcript.jsonl` 并返回退出码 `0`

### Requirement: Agy Protobuf 对话指标、独立夹具、行级 vs 库级降级、独立 TTFT/吞吐合并与条件锁控快照缓存

When `agydb` decodes `gen_metadata.data` and `steps.step_payload` using the zero-dependency Protobuf wire decoder (implementing `Collector`, `StatusCollector`, `CacheScopedCollector`, `ChangeSignatureCollector`, `DomainKeyCollector`, and `ScopedBudgetCollector`), it SHALL enforce full wire/merging/signed-Duration/checked-arithmetic validation, apply consistent row-local vs DB-wide degradation (skipping a single empty/malformed/oversized `gen_metadata` row to fall back to an earlier usable row, upgrading to DB-wide failure when zero usable rows exist in a non-empty table, falling back to byte-length estimate on malformed `<= 16 MiB` `CHECKPOINT` payloads while skipping oversized payloads, and failing closed to `stdin + transcript.jsonl` on any structural/budget failure), independently clear `CompactedActive` on either a completed post-checkpoint `PLANNER` step or advanced generation `stepIdx`, detect Orchestrator-to-ordinary switches, evaluate throughput (`HasMeasuredThroughput`, excluding canceled & guarding `isBurst`/`isTailFlush`/`RetryInfo`) and TTFT (`HasMeasuredTTFT`, allowing valid DB TTFT on zero-output rows to merge with Hook throughput) independently, persist bounded numeric/sanitized snapshots via `BoundedCacheStore.ReadBounded` and isolated `StageConditional` + `LockedCacheStore.WithEntryLock("agydb", ...)` (recomputing via bounded full scan on `DBVersionIdentity` miss or unverifiable identity, with locked pruning in `FileCache`), and never persist summary plaintext or raw error text.

#### Scenario: 独立二进制夹具验证 Orchestrator、MCP 拆分、TTFT-only 合并 Hook 吞吐、行级 vs 全表损坏降级与锁控暂存隔离

- **GIVEN** 预置独立构造并脱敏的 `testdata/` Agy 二进制夹具（对齐 `agy-hud@399a32189b`）：含 `planner(1667, 512k)` + `executor(1669, 480k)`、`Tools=30k` 含 `mcp_github=12k`、`isBurst`/`isTailFlush`、`RetryInfo` 双非零重试、`canceled` 尾行、`out=0 & ttft=0.9s` 的 TTFT-only 行；分别追加：(i) 单条损坏/超 `16 MiB` 最大尾行（保留更早可用行）；(ii) 仅含损坏行的非空 `gen_metadata` 表；(iii) 损坏 `<= 16 MiB` `CHECKPOINT` 载荷与超 `16 MiB` `CHECKPOINT` 载荷
- **WHEN** 经 `agydb.Collector`（配合独立 `ConditionalStagingCacheStore`）、`EvaluateTelemetryReadOnly` 与 `FileCache.PruneOlderThan` 运行并对照全新全扫
- **THEN** 精确产出 `Limit=480_000`、`Used=225_000`、`Tools=18_000`/`MCP=12_000`、`TTFTMs=800`、`CurrentTokSec=300`；TTFT-only 行与 Hook 吞吐正确合并（不丢失实测 `900ms` TTFT）；`canceled` 行不覆盖 Hook 回退；(i) 单条损坏尾行退回最近可用行（`Available==true`）；(ii) 全表零可用行升级库级降级（`Available==false, DBReadFailed==true`）；(iii) 损坏 `<=16 MiB` checkpoint 走字节长度估算且不中止全库，超 `16 MiB` checkpoint 安全跳过；`agydb` 暂存冲突不阻断同请求 `transcript` 计费提交；缓存零摘要/错误明文且 `"agydb"` 剪枝持条目锁复验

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

### Requirement: 四端统一 `agent-hud -p` 完整显式策略门控、无 env 双向重投影、完整前缀 SHA-256 单句柄 rollout 校验与 `--plain` 完整对齐

When `agent-hud -p` / `inspect` renders a session in TUI, `--plain`, or `--json` mode, `InspectService` SHALL resolve configuration and trusted conversations root via injected `port.AgyConvRootResolver`, verify `AgyConvRootDigest` through strictly read-only `port.SnapshotAgyConvRootVerifier` (forwarded by `AsyncSessionSnapshotStore`, never creating `.hmac.key`), and enforce `snap.PrivacyPolicy != nil && snap.PrivacyPolicy.IsCompleteV1() && !*snap.PrivacyPolicy.AgyLocalDbDenied && !*snap.PrivacyPolicy.ExplicitConfigUsed && (!*snap.PrivacyPolicy.WorkspaceConfigMayApply || cwdVerified) && convRootVerified && ResolveEffectiveAgyLocalDb(...) == true` BEFORE running read-only `supplementState` or any `ChangeSignature` probe (denying fresh DB discovery on missing, legacy v0, unknown-version, missing-boolean, null-boolean, wrong-type, explicit-config, unverified-workspace, or mismatched-CLI-root snapshots while enabling fresh discovery on valid authorized snapshots and preserving display compatibility), preserve and reproject `ContextDiagnostics` cleanly in both `autoCompact ↔ physical` directions from `ContextSourceEvidence` (preserving `Estimated` in physical mode and immune to catalog drift), replace stale non-zero Codex estimates ONLY when `port.RolloutContinuityVerifier.CollectWithContinuityCheck` proves exact full-prefix `[0, snap.RolloutOffset)` SHA-256 continuity AND reads the live measurement from the **same validated open file descriptor** (plus `RolloutOffset` advanced, compatible `RolloutSourceGen`/`RolloutCompactions` & model), include the complete `PrivacyPolicy` struct (without `omitempty` on inner fields) in `sessionHashPayload` for 5s deduplication, and display without any disk writes: (1) context budget reconciliation summary (incl. optional `CompactTriggerTokens` & Pi oversized/invalid-settings diagnostics); (2) coherent Layer 1 API token breakdown; (3) Layer 2 Agy 10-category `TokenBreakdown`; and (4) `Tokens` and `MCP` in `--plain` parity with TUI, with all strings redacted via `RedactExternalDTO` and 5-locale keys synchronized.

#### Scenario: `agent-hud -p` 正/反例隐私门控、5s 权限变更不去重、双向重投影、>4 KiB 中段改写与路径替换 TOCTOU 拒收及 5 语对齐

- **GIVEN** (a1) 经 `RenderService` + 同步/异步存储正常落盘且 `AgyConvRootDigest` 验签通过的完整授权快照（正例）；(a2) 旧版无 `privacyPolicy`、含 `version=1` 与有效 `agyConvRootDigest` 但缺失布尔字段或布尔为 `null`/非布尔类型、`--config`、CWD 脱敏 HMAC 验签失败以及 `agyConvRootDigest` 不匹配等受限/残缺快照（反例）；(b) 5s 内同会话仅 `agyLocalDbDenied` 由 `false` 变为 `true` 的两次快照保存（同步与异步存储）；(c) 含完整 `ContextSourceEvidence`（Agy 10 类 + Orchestrator + 敏感 `OverrideRaw="sk-ant-secret123456"`；Pi 自定义 `reserveTokens=30000` 与非法/超大设置；Codex `Estimated=true, Used=42_000, RolloutOffset=102400` + `RolloutPrefixFullSHA256`）的快照；(d) 较短替换 rollout（`Offset=800`）、**游标淘汰后被替换为更长异内容文件（`SourceGen=1, Offset=120000`）**、**保留 `[0..4096)` 与 `[102144..102400)` 不变但篡改 `50 KiB` 中段字节的更长文件**、**采集期间注入路径替换**，以及真追加延续文件（完整 `[0..102400)` SHA-256 匹配且追加至 `Offset=120000, input_tokens=55_000`）
- **WHEN** 在无原宿主环境变量下执行 `SessionSnapshotStore`/`AsyncSessionSnapshotStore` 保存及 `agent-hud -p --plain`/`--json`/TUI 渲染（含 `autoCompact ↔ physical` 切换与目录变动）并校验 5 语词典键
- **THEN** `Inspect` 全程零写盘零创建 `.hmac.key`；(a1) 正例授权快照成功放行实时 `agydb` 采集（调用 `== 1`）并合并最新 DB 指标；(a2) 全部受限及残缺快照零调用 `agydb` 采集与签名探测且正常展示历史正文；(b) 5s 内权限变化不被去重吞掉且 `false` 布尔值显式落盘；(c) 两个方向重投影准确且物理模式下仍保留 Codex `~` 估算标记，`OverrideRaw` 全量脱敏；(d) 较短替换、游标淘汰更长替换、`>4 KiB` 中段篡改及路径替换均被单句柄完整前缀 SHA-256 校验拒收，真追加文件将 Codex 更新为 `Used==55_000, Estimated==false`；`--plain` 与 TUI 均完整展示对账、Layer 1/2 Token 与 `MCP`；5 语键集合一致

## MODIFIED Requirements

### Requirement: 四宿主上下文窗口归一化、自动压缩对齐、相干 Layer 1 核算（含防计费双算）与模型切换清理（取代 `2026-12-25-02` Agy 仅物理窗口约定）

Across all four hosts (`agy`, `claude`, `pi`, `codex`), `RenderFallback`, and `PreviewService`, the context normalization and reconciliation pipeline SHALL compute `PhysicalLimit` decoupled from `cost.enabled` via shared pure `ResolvePhysicalContextWindow` (separating configured physical capacity from Codex `host_usable`), preserve raw `HostUsedPct`, NEVER fabricate `Context.Used` via `used_percentage × limit`, invalidate stale context evidence on model switches, enforce coherent Layer 1 `TokenStats` accounting (normalizing undersized totals, preserving write-only cache, preventing `cost_resolver.go` aggregate pricing double-charge via `HasUncachedInput`, and performing versioned zero-repricing `CostState` transition for Pi `cacheWrite1h`), and reconcile `Context` per the unified precedence table:
- **Claude Code**：独立于 stdin effort 读取用户 `${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json`（`NormalizeDiskless` 跳过；支持 `autoCompactEnabled: false` 与同文件内 `modelSettings[canonicalModel].autoCompactWindow` 优先于顶层 `autoCompactWindow`，含 `"auto"` 恢复默认）；解析 `DISABLE_AUTO_COMPACT`/`DISABLE_COMPACT`（裁决 `EffectiveLimit=PhysicalLimit, EffectiveLimitSource="disabled", AutoCompactDisabled=true, CompactTriggerTokens=0`，最终状态统一服从后置缺失分子规则：`hasUsed`→`"physical_mode"`、`!hasUsed && hasHostPct`→`"stdin_pct_only"` 保留禁用分母诊断、`!hasUsed && !hasHostPct`→`"degraded"` 保留禁用分母诊断与 `Limit=PhysicalLimit`）、`CLAUDE_CODE_AUTO_COMPACT_WINDOW`（支持整数与十进制 `K`/`M`，正值 `<100k` 钳至 `100k`，上限封顶 `PhysicalLimit`）与 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE`（`1..100`）；分离版本化原生 1M 400K 资格 `IsClaudeNative400kEligibleModel(modelID, claudeVersion)`（严格仅覆盖 Fable / Sonnet 5+ / Haiku 5.5+ / Opus 4.7+ 且版本缺失或 `>= 2.1.334`，明确排除 Opus 4.6 与 Sonnet 4.6）与 3P 网关检测 `ClaudeIsOfficialAPI`，已超 400k 的恢复会话与非资格/未知模型不套用 400k，合格模型低百分比双命中歧义（如 `8k/1%`）诚实降级 `stdin_pct_only`；区分 `EffectiveLimit` 分母与诊断 `CompactTriggerTokens`（`CompactTriggerEstimated=true`）；全 0 `current_usage` 视同 `null`；仅在显式宿主 `0%` 或 `compact_boundary` 之后阻断旧 transcript 回填。
- **Pi**：两端白名单（`adapters/pi/client.ts` 与 `daemon/server.go`）同步放行 `PI_CODING_AGENT_DIR`，Daemon 在 `hello_ok` 广播 `"pi_usage_v2"` 能力（`client.ts` 对缺该能力的旧 Daemon 即使版本为 `"dev"`/相等亦重启升级，仍缺失时 fail-closed 断连拒发 v2 载荷）；严格复现已安装 Pi 1.12.0 运行时语义：`enabled` 仅取顶层 `compaction.enabled`（不支持 `modelOverrides[provider/id].enabled`；省略/`null` → `true`，`false`/`0`/`""` → `false`，非零数值/非空字符串如 `"false"`/`{}`/`[]` → `true` 且不抛错），先完整校验会抛错的 `reserveTokens`/`keepRecentTokens`（含 `null`，顶层先于模型覆写）与 `modelOverrides[provider/id]` 普通对象类型（含 `null`/`[]`）再判断 `enabled`——凡校验非法且无显式 `pricing.overrides.<m>.contextWindow` 一律标 `EffectiveLimit=0, EffectiveLimitSource="pi_invalid_settings"`（即使 `compaction.enabled == false` 亦同；存在显式 `pricing.overrides.<m>.contextWindow` 时由 `"override"` 优先生效）；配置合法且 `enabled` 为 falsy 切 `"disabled"`；合法且启用时按精确 `provider/id` 键继承与信任边界（默认仅读全局设置）解析（显式 `0` 有效、`>= PhysicalLimit` 标 `"pi_oversized_reserve"`/`EffectiveLimit=0`、仅 `enabled=true` 不算显式 reserve）；全部 Pi 分支最终状态统一服从后置缺失分子规则（有效分母在 `{tokens: null, percent: null}` 输出 `ReconcileState="degraded", UsedUnknown=true, HasPct=false` 保留分母诊断，而非法/超大设置无覆写时在 `{tokens: null, percent: null}` 保持 `ReconcileState="display_fallback", Limit=PhysicalLimit, EffectiveLimit=0, HasPct=false, UsedUnknown=true`，且任意无分子但有百分比 `{tokens: null, percent: 50}` 在 `autoCompact` 下均输出 `stdin_pct_only` 保留诊断，绝不伪造 `0%`）；切模型 `getContextUsage()` 返回 `undefined`/抛错时清空旧上下文；修复 `cacheWrite1h` 重复计入 `cacheWrite5m`、低报/缺失 `totalTokens` 归一化至维度和，透传 `usage.reasoning_tokens`、`usage_accounting_version: 2` 与紧凑单键 `<= 60 KiB`（`<= 61,440 B < 64 KiB`）四阶段全信封有界 `pi_migration`（含按需精确已付前缀响应；32 × 400 字符全 Case C 载荷 `<= 60 KiB` 正常迁移；超限时依次降级 `pi_migration` 标 `budget_exceeded: true` → 裁剪 `model_usage` → 裁剪/省略纯展示可选信封元数据 → 必选字段仍超 `61,440 B` 时发送前 fail-closed 拒发零循环；显式要求权威当前观测、保留 `LockedBaselineNano` 防聚合双算、Case A/B O(1) 精确迁移、Case C 经精确已付分支前缀重建并在无匹配前缀或不变式失配时 fail-closed 非循环延迟迁移、延迟迁移冻结完整锚点、拒收迁移后旧 v0 客户端降级并经账本 v2 Outbox/活跃/归档水位持久化 `PiUsageAccountingVersion`）。
- **Codex CLI**：实现 `port.DisklessNormalizer`（`NormalizeDiskless` 跳过 `config.toml` 读盘与锁）；读取 `${CODEX_HOME:-~/.codex}/config.toml` 顶层与活动 `[profiles.<profile>]`；严格区分原始物理窗口（含共享分类谓词下的 `"builtin"`）与 `host_usable` 及未知窗口（`0`）；`codex_speed.go` 仅由累计/按 `response_id` 去重记录推进 `AppliedReasoning`/`AuthoritativeReasoning`（`last_token_usage` 仅作单轮诊断不重复累加）、`turn_context` 切模型清除旧上下文、压缩后识别 `last_token_usage.total_tokens` 标 `Estimated=true` 并支持覆盖 stdin `0`（在物理模式亦保留 `~`）并仅在 64 字节块边界持久化零原始残余 `AlignedPrefixHashState` 以维持完整前缀 `[0, offset)` SHA-256（`CollectWithContinuityCheck` 同句柄验证）；旧 v3 游标经 `CandidateTelemetryMigration` + `verifyTelemetryMigration` 同时支持等偏移与前进偏移补齐遥测、按确定性规则锚定非零 `SourceGen` 且不推进既有已锚定正 `SourceGen`（并发胜者校验生成代/锚定/计费兼容性，不兼容暂存返 `ErrStagedCommitConflict`；连续性破坏时 `CandidateFullRebuild` 严格区分旧 v1/v2 重建与零代 v3 真替换）。
- **Antigravity CLI**：四处严格共用冻结优先级的 `paths.AgyCLIConfigDir(env)`（`ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > HomeDir/.gemini/antigravity-cli`，相对路径/缺失主目录 fail-closed 返回 `""`）与 `WorkspaceInfo.ConversationID`；按统一优先级与 Agy DB 契约执行对账与 `physical` 模式渲染（严格保留 512k `provisional` 对粗粒度 `builtin` 估算的来源敏感防误缩守卫，即使 `usedTokens < 200k`）。

#### Scenario: Claude Code 独立输入矩阵（1M/400K 精确世代、Opus/Sonnet 4.6 反例、缺省与 2.1.334 精确版本边界、3P 网关、低百分比歧义、已超 400k 恢复、settings `autoCompactEnabled`/`"auto"`、全 0 对象与覆写）

- **GIVEN** 各子用例使用独立原始输入：
  - (a) 官方原生 `claude-sonnet-5`（分别测 `version=""` 缺失、`version="2.1.334"` 精确边界与 `version="2.1.354"`）, `window=1M`, `used=320k`, `hostPct=80`（默认 `autoCompact`）；
  - (b) 同 (a) 切 `budgetMode="physical"`；
  - (c) 同 (a) 但 `hostPct=53`（未知 `--autocompact 600K`）；
  - (d) 同 (a) 但设 `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE="50"` 且 `hostPct=32`；
  - (e) 官方原生 `claude-sonnet-5`, `window=1M`, `effort="high"`, `used=300k`, `hostPct=50` + `settings.json` `autoCompactWindow=600000`；另测 `settings.json` `autoCompactEnabled=false`（配对三态：`used=100k, hostPct=50` 实测态、`current_usage=null, used_percentage=50` 纯百分比态、以及 `current_usage=null, used_percentage=null` 双缺态）以及 `autoCompactWindow=500000` + `modelSettings["claude-sonnet-5"].autoCompactWindow="auto"`；
  - (f) 设 `ANTHROPIC_BASE_URL=https://gw.example.com`（3P 网关）, `window=1M`, `used=320k`, `hostPct=32`；
  - (g) 压缩后 `current_usage={0,0,0,0}, used_percentage=null`（有 `compact_boundary`）vs 非压缩无 `current_usage`/`used_percentage` 但 transcript 含 80k 有效轮次；以及 `current_usage=null, used_percentage=0` + 旧 transcript 150k；
  - (h) `claude-sonnet-4-6`, `window=200k`, `used=100k`, `hostPct=50` + `pricing.overrides["claude-sonnet-4-6"].contextWindow=1_000_000`（`cost.enabled=false`）；
  - (i) **文档化世代/版本/会话资格边界**：(i1) 合格原生 `claude-sonnet-5` / `claude-opus-4-7` / `claude-haiku-5-5` / `claude-fable-5`（`version=""`、`version="2.1.334"` 与 `version="2.1.354"`）, `window=1M`, `used=8_000, hostPct=1`（低百分比双命中歧义）；(i2) **明确排除的 `claude-sonnet-4-6[1m]` 与 `claude-opus-4-6[1m]`**, `window=1M`, `used=8_000, hostPct=1`；(i3) `claude-sonnet-5` 但 **`version="2.1.333"` (`< 2.1.334`)**, `window=1M`, `used=8_000, hostPct=1`；(i4) `claude-sonnet-5`, `window=1M`, `used=450_000, hostPct=45`（已超 400k 恢复会话）；(i5) `claude-sonnet-5`, `window=1M`, `used=320_000, hostPct=32`（定时/1M 例外）；(i6) 未知模型 `custom-1m-model`, `window=1M`, `used=8_000, hostPct=1`
- **WHEN** 分别执行渲染
- **THEN** (a) 三版本形态均得 `80% 320k/400k`；(b) `32% 320k/1M`；(c) 降级纯 `53%`；(d) `32% 320k/1M` 且 `CompactTriggerTokens==500_000`（`CompactTriggerEstimated==true`）；(e) 独立读 settings 得 `50% 300k/600k`，`autoCompactEnabled=false` 三态均保留 `EffectiveLimit=PhysicalLimit, EffectiveLimitSource="disabled", AutoCompactDisabled=true` 诊断且分别产出 `physical_mode`（`50% 100k/200k`）、`stdin_pct_only`（纯 `50%`, `Limit=0`）与 `degraded`（`? ?/200k`, `HasPct=false, UsedUnknown=true`），`"auto"` 覆盖顶层 500k 回落模型默认；(f) 3P 网关不强套 400K，得 `32% 320k/1M`；(g) 全 0 压缩态输出 `UsedUnknown=true, HasPct=false` 显 `?`（宽屏已知窗可附 `?/200k`，绝不伪造 `0%`）、非压缩无边界态回填 `40% 80k/200k`、显式 `0%` 阻断 150k 泄露；(h) `10% 100k/1M`；(i1) 合格模型低百分比歧义诚实降级纯 `1%`（`stdin_pct_only`, `EffectiveLimit==0`）；(i2) Opus 4.6 与 Sonnet 4.6 保持 `1% 8k/1M`（`host`，不误降级）；(i3) `< 2.1.334` 保持 `1% 8k/1M`（`host`）；(i4) `45% 450k/1M`（`host`）；(i5) `32% 320k/1M`（`host`）；(i6) `1% 8k/1M`

#### Scenario: Pi 顶层 `enabled`（含非布尔运行时等价）、压缩后 `null` 缺分子、精确已付前缀迁移、Daemon 能力协商与旧客户端拒收

- **GIVEN** Pi 会话 `anthropic/claude-sonnet-4-5`（`contextWindow = 200_000`），含 `usage = {input: 1000, output: 500, reasoning: 200, cacheRead: 400, cacheWrite: 1000, cacheWrite1h: 600}`（无 `cacheWrite5m`/`totalTokens`），以及另一份低报 `total_tokens=100_000`（`in=80k, out=20k, cr=60k, cw=10k`）与已有旧 `CostState`（`LockedUsage.CacheWrite5m=1000, PiUsageAccountingVersion=0`）的分支会话
- **WHEN** 分别测试：(a) 裸键 vs 精确 `"anthropic/claude-sonnet-4-5"`、顶层 `compaction.enabled`（`false`/`0`/`""` 禁用、`null`/`"false"`/`1`/`{}` 启用且不抛错，忽略 `modelOverrides[key].enabled`）、仅 `compaction.enabled=true`（无 reserve）、显式 `reserveTokens=0`、`reserveTokens=250_000`（超物理窗）、**抛错非法设置组合（`reserveTokens`/`keepRecentTokens` 为负数/小数/超安全整数/`null`、`modelOverrides[key]` 为非对象/`null`/`[]`、非法顶层 `reserveTokens=-1` + 合法模型覆写、非法 `reserveTokens=-1` + `compaction.enabled=false`、以及非法 `reserveTokens=-1` + 显式 `pricing.overrides.<m>.contextWindow`）**、未信任项目配置，以及**压缩后缺失分子在有效分母（禁用压缩、显式覆写、物理模式、默认压缩）与非权威回退（`pi_invalid_settings` 无覆写、`pi_oversized_reserve`）下配对覆盖双缺 `{tokens: null, percent: null}` 与有百分比 `{tokens: null, percent: 50}`（对照显式实测 `tokens: 0, percent: 0`）**；(b) Daemon IPC 传 `PI_CODING_AGENT_DIR`、`"pi_usage_v2"` 能力握手重启升级旧 Daemon（含 `"dev"` 版本）与对无 `"pi_usage_v2"` 旧 Daemon 的 fail-closed 拒发；(c) 切模型后 `getContextUsage()` 返回 `undefined`；(d) 校验 Layer 1 维度与旧 `CostState` 在**(d1) Case A 同叶迁移、(d2) 首次升级伴随分支推进新增 `+100` 5m 写、(d3) `>200k` 阈值重分类伴随推进、(d4) 多轮延迟迁移（部分不完整 `A→B` 或缺失/空 `model_usage` 且 `ModelUsageIncomplete=false` 冻结锚点在 `A` → 完整权威重试 `B` 精确计收 `+100` → 后续 `B→C` 正常计收）、(d5) 全未定价模型目录恢复、Case C 部分覆盖按需精确已付前缀重建与 `<= 60 KiB`（`<= 61,440 B`）全信封硬边界（覆盖混合留存 `100` 5m + `600` 1h 未计费增量、同三元组不可区分的 History A 先付隐式 5m 得 `1000` vs History B 先付显式 5m 得 `400`、已付 `250k` LongContext + 未付 `199k` Long→Normal 在 `$1/$2` 差异费率下精确按 Normal 计 `$0.199` 而非 Long `$0.398`、32 × 400 字符满模型 Case C 实测总字节 `<= 61,440 B` 成功迁移、32 × 1,900 字符溢出触发 `budget_exceeded: true` 与非循环延迟、65,536 字符 `session_name` 与 33,000 字符 `model.id` 经 Stage 3 缩减可选展示字段后 `<= 61,440 B` 保全计费身份、65,000 字符必选 `model.id` 经 Stage 4 发送前 fail-closed 拒发零循环、精确 `61,440 B` vs `61,441 B` 标记后复检边界、以及无匹配前缀 `matched=false` fail-closed 非循环延迟）、(d6) 合法 `$0` `LockedBaselineNano` 经聚合 `$2` 后 v2 权威 `A+B` 恢复（直读 + 活跃/归档账本淘汰恢复）、(d7) 淘汰 `CostState` 后从活跃/归档账本水位恢复、(d8) 已迁 v2 会话收到旧版 v0 客户端观测、以及 (d9) 已迁 v2 双模型差异定价会话（`cheap` `$1/M` 100k + 活跃 `expensive` `$10/M` 100k，已锁 `$1.10`）遇超长展示元数据迫使 `cap=0` 丢弃 `model_usage`（`ModelUsageIncomplete=true`）后再恢复完整观测（零新增用量）**九种场景；(e) 无 `ModelUsage` 聚合计费路径（含 `mergeCollectorResult` 合并非空 stdin 与更大聚合 rollout 后送入 `CostResolver`）
- **THEN** (a) 裸键、未信任项目配置及 `modelOverrides[key].enabled` 均忽略；`enabled` 为 `false`/`0`/`""` 得 `"disabled"`（有分子时 `physical_mode`），`null`/`"false"`/`1`/`{}` 按启用走 `183_616`（不置非法）；显式 `0` 得 `200_000`（`pi_settings`）；`250_000` 得 `display_fallback`/`"pi_oversized_reserve"`/`EffectiveLimit=0`；无 `pricing.overrides` 时全部抛错非法设置（含 `null`/`[]` 及非法+`enabled=false`）均得 `display_fallback`/`"pi_invalid_settings"`/`EffectiveLimit=0`，而配显式 `pricing.overrides.<m>.contextWindow` 时 `"override"` 优先生效；双缺 `{tokens: null, percent: null}` 在有效分母下输出 `ReconcileState="degraded", UsedUnknown=true, HasPct=false` 保留各自分母诊断，在 `pi_invalid_settings`（无覆写）与 `pi_oversized_reserve` 下保持 `ReconcileState="display_fallback", Limit=PhysicalLimit, EffectiveLimit=0, HasPct=false, UsedUnknown=true`，有百分比 `{tokens: null, percent: 50}` 在 `autoCompact` 下统一输出 `stdin_pct_only` 保留诊断（显式实测 `tokens=0` 仍正常输出 `0%`）；(b) Daemon 透传 `PI_CODING_AGENT_DIR` 且拒收凭据，缺 `"pi_usage_v2"` 能力的旧 Daemon 被重启升级或 fail-closed 断开零发送 v2 载荷；(c) 清除旧上下文；(d) `cacheWrite5m=400, cacheWrite1h=600, CacheWrite=1000, Total=2900, Reasoning=200`、低报总计归一化至 `170_000`、(d1)–(d3) 精确计费零历史回算、(d4) 缺权威或部分截断向量均冻结锚点在 `A` 直至完整权威重试准确计收 `+100`、(d5) 混合留存 `100` 写、History A (`1000`) vs History B (`400`) 与 Long→Normal 差异费率 (`$0.199` 及双桶精确向量) 均 100% 精确，32 × 400 字符满模型 Case C 载荷 `<= 61,440 B` 正常完成迁移，超长 `session_name` 与 33k `model.id` 经 Stage 3 安全落入 `<= 61,440 B` 保全计费身份，65k 必选 `model.id` 发送前 fail-closed 拒发零循环，精确 `61,440 B`/`61,441 B` 标记后复检通过，极端溢出 `budget_exceeded: true` 与无匹配前缀 `matched=false` 均保全 `<= 61,440 B` 并 fail-closed 非循环延迟、(d6) 保留 `$0` 独立基线输出 `$2` 而非 `$4`、(d7) 淘汰恢复保持 `PiUsageAccountingVersion==2` 与独立 `LockedBaselineNano`、(d8) 旧版 v0 客户端 fail-closed 拒收、(d9) `cap=0` 被丢弃归属期间拒绝活跃模型聚合重算、完整冻结 `$1.10` 水位/锁定/基线/锚点且 `ShouldCommit==false, NeedAuthoritativeResync==false`（允许有界展示且零重试循环），恢复完整观测后会话与账本金额均保持精确 `$1.10`（绝不虚增至 `$2.00`）；(e) 相干合并与聚合计费精确按 `UncachedInput=1000` 计价绝不双算或少算

#### Scenario: Codex 分离物理/`builtin`/可用/未知窗口、无盘 `RenderFallback`、重复/last-only 推理去重、v1/v2 vs v3 迁移、零残余 64B 哈希与物理模式保 `~`

- **GIVEN** (a) rollout 报 `model_context_window=258_400`（无 `config.toml`）；(b) `config.toml` `[profiles.work]` 配 `model_context_window=400_000` 与 `model_auto_compact_token_limit=380_000`/`250_000` 同时 rollout 报 `380_000`；(b2) 仅 `builtin` 窗口（`gpt-5 → 400k`）无/有 `model_auto_compact_token_limit` 以及未知模型（`PhysicalLimit=0`）无/有 `model_auto_compact_token_limit`；(c) 压缩后 MCP stdin 报 `used_tokens=0`、rollout 报 `last_token_usage.total_tokens=42_000`，分别在 `autoCompact` 与 `physical` 模式渲染；(d) `codex_rollout_hybrid.jsonl`、重复 `token_count`、仅 `last_token_usage`、非 64B 对齐偏移（如 `102437`，尾部含敏感串 `"sk-ant-secret987654321"`）游标持久化与增量续算、**未变更旧 v1/v2 游标（`SchemaVersion=1/2, Offset>0, SourceGen=0, PersistedSourceGen=5`，双计费态）**、旧 v3 游标（`SourceGen=3` 已锚定正代与 `SourceGen=0` 零代，覆盖连续等偏移/前进偏移、连续性破坏且 `SourceGen=0, SourceGenUnanchored=false` 在停计费期间替换文件后再恢复计费、以及等偏移下 `CostEnabled=true` 与 `CostEnabled=false` 并发迁移竞争含 `PrepareRender` 暂存路径）；(e) `RenderFallback` 配阻塞文件读者与 `turn_context` 切模型
- **WHEN** 执行渲染、回退与解析
- **THEN** (a) 保留 `25% 64.6k/258.4k`（不双扣 90%）；(b) 物理窗口选 `400_000`（非 `380_000`），压缩限额 `380k→360k` / `250k` 保持；(b2) `builtin` 无配置限额取 `360k`（`codex_default`）、配 `380k`/`250k` 钳至 `360k`/`250k`（`codex_config`），未知模型配 `250k` 用 `250k`、无配置限额诚实降级 `stdin_pct_only`/`degraded`；(c) 两种模式下压缩态均保留 `Estimated=true`（`~42k/360k` 与 `~42k/400k`）；(d) 混合夹具与重复事件推理均精确为 `200`；非 64B 对齐持久化游标 JSON 及 Base64 解码后的 `AlignedPrefixHashState` 零含敏感串且 `[36..100)` 全零、增量续算与全量 SHA-256 逐字节一致；未变更旧 v1/v2 游标在开计费时锚定 `SourceGen=5`（零误重算）、停计费后恢复亦校准至 `5`；已锚定正代 `SourceGen=3` 保持 `3`；零代 v3 真替换停计费保留 `UnanchoredSawRebuild=true` 并在恢复计费校准为 `6 > 5`；并发不兼容胜者直写重扫收敛、暂存路径返 `ErrStagedCommitConflict`；(e) `RenderFallback` 零触碰 `config.toml`，切模型清除旧上下文

#### Scenario: Claude `minimal` 条件零 Transcript（含开计费宿主费用反例）、`PreviewService` 双模式与 Agy 并行顺序无关

- **GIVEN** (a) Claude `minimal` 完整上下文（负例：窄屏 80 列 `cost.enabled=false`、含 stdin `effort` 宽屏 120 列 `cost.enabled=false`，以及**官方模型含有效宿主 `total_cost_usd`、无覆写/倍率且 `cost.enabled=true` (`cost.source="auto"`)**；正例：缺上下文、宽屏缺 stdin `effort`、或 **`cost.enabled=true` 且 `cost.source="catalog"` 或缺失宿主费用**）；(b) Agy 并行执行 `agydb` 与 `transcript`；(c) CLI `preview` 与 Studio 分别配置 `autoCompact` 与 `physical`
- **WHEN** 执行渲染与预览
- **THEN** (a) 三类负例下 `transcript.Collector` 调用严格为 `0`、`agydb` 零读盘；三类合格正例均正常触发 transcript；(b) Agy 两种完成顺序输出逐字节一致；(c) `preview` 反映两种 `budgetMode` 差异且零写盘

### Requirement: 二进制容量友好格式化与压缩估算 `~` 渲染（保留 `#1` 窄屏有空留分数、仅 L4/极窄剥离）

When formatting token capacities and `MetricRatio` in the layout engine, `FormatCompactCount` SHALL format exact binary-power capacities `1_048_576` (`1 MiB`) as `"1M"` and `2_097_152` (`2 MiB`) as `"2M"` while preserving existing decimal `B`/`M`/`k` formatting for all other values; AND `formatMetricEx` SHALL prefix `"~"` to the percentage and used-token numerator whenever `MetricRatio.Estimated == true` and `!unknownState`, preserving `#1 final-hud-v8` narrow-viewport behavior (retaining the fraction in ordinary 76–109-column narrow layouts when space permits, stripping to `~12%` under L4 `stripDetails` or `<76`-column `tiny`) across both ANSI and Codex `UiTree` emitters with strict zero-overflow single-line degradation.

#### Scenario: `1_048_576` / `2_097_152` 格式化与 `~` 估算在宽/窄/L4/极窄双发射器零超宽

- **GIVEN** 容量 `1_048_576`、`2_097_152`、`2_100_000`、`512_000`，以及 `Estimated: true, Used: 61_400, Limit: 512_000, UsedPct: 12.0` 的 `Context`
- **WHEN** 在领域层测试 `Builder.Build` 并在发射器测试包经 ANSI / Codex `UiTree` 双发射器在 120 列宽屏、80 列普通窄屏、触发 L4 `stripDetails` 的紧凑行与 64 列极窄屏渲染 4 套内置预设
- **THEN** `FormatCompactCount` 分别输出 `"1M"`、`"2M"`、`"2.1M"`、`"512k"`；120 列与空间充裕的 80 列输出 `~12% ~61.4k/512k`，L4 `stripDetails` 与 64 列极窄屏输出 `~12%`；双发射器所有视口均 0 超宽、0 折行、0 尾随空格且阈值色准确
