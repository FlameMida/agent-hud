# stability-self-heal-and-host-fidelity 设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md`（子项目 `#1 stability-self-heal-and-host-fidelity`，覆盖原始问题 `#2`、`#5`、`#6`、`#9`、`#11` 及用户确认的 CC/Agy 官方轻量 Hooks 增强，并前置冻结全宿主安装归属/备份与配额账户作用域契约）。

一次性消除 `agent-hud` 阻碍四端日常使用的五类核心稳定性与状态保真度缺陷：Pi 独立安装回落不存在的 `npm:agent-hud` 报 404、Codex MCP 同步阻塞触发 1s 超时且缺乏安全自愈、`agy` 遗漏官方 stdin 字段且 API/BYOM 模式下串入订阅配额并丢失上下文长度、Claude 第三方 API 缺失思考强度（及数字 `resets_at` 导致整帧失败），以及四端工具/MCP/子代理完成后永久滞留不清除。

**成功标准**：
1. **分宿主三态所有权与 Pi 离线分发（#2）**：四宿主（Claude/Agy/Codex/Pi）统一执行分宿主严格三态所有权校验与完整原始备份（覆盖 Codex 同名 `[mcp_servers.agent-hud]` 与 `tui_extensions_statusline` 三态、Agy 原 `"agent-hud"` Hook）；独立二进制安装路径下执行 `wire --host pi`、`setup` 向导或 `doctor --fix --host pi`，自动分段校验释放内嵌 Pi 包至 `<DataDir>/pi-package/`、迁移清理失效 `npm:agent-hud*` 并离线绑定成功（同步清理内嵌 `SKILL.md` 与 `adapters/pi/extension.ts:29` 的失效提示）；只读 `Inspect("pi")` 对仅含失效 `npm:agent-hud*` 报告 `Wired: false`。
2. **MCP 计算/提交解耦真 250ms 硬截止、SWR 与安全自愈（#5）**：MCP 入站层以有界池（≤2，满池即降级）+ 220ms 内部竞争截止确保响应生成 <= 250ms，且超时/被放弃任务**绝对不提交**帧、快照、游标、账本或缓存；长驻 `CostLedger` 热路径纯内存更新、EOF 后在 500ms 内带 150ms 有界锁完成最终 flush；数据域 SWR（冷首采保 `HOT_DAEMON_OK`，可选 `StatusCollector` 3 次失败 30s 熔断）与带活动过期上限的降级帧；`SessionSnapshotStore` 注入可控时钟（修复固定日期测试）、单写者单调序号队列、新会话即 prune 守上限 20；跨平台统一 PID+token 3 态锁存活与安全清扫；配置 `Set`/`Unset` 写前整体语义校验、工作区先剥离命令留告警再校验、仅全局 `config.jsonc` 回退全局 `config.undo.jsonc`；Daemon 协商 `shutdown` 且旧版 PID 回退须经 OS 连接对端同 PID/UID + 校验真实 `agent-hud daemon` 进程 + 协调 `daemon-start.lock`/`daemon-upgrade.lock`；真只读 `doctor` 零副作用，`doctor --fix` 逐项验证后置条件。
3. **Agy 完整官方 stdin、四宿主配额访问矩阵、`ObservedAt` 跨 IPC 与上下文补采（#6）**：修正 `task_count → Tasks.Background` 并支持 `quota.<id>.remaining_amount`；字段级合并 `context`/`context_window`，缺 `Used` 或缺 `Limit` 分别补齐；Agy 强 API/BYOM 信号同时清除内存订阅桶且禁读写快照，`unknown` 不借用，非 Agy 宿主完整保留既有 `CanonicalProvider` 跨宿主共享（显式 API/三方网关除外）；前置 `(providerScope, billingMode, accountScope)`，Pi 跨 IPC 传递 `rate_limit_observed_at_ms` 彻底区分重绘回声与真实二次响应。
4. **Claude 3 态 5 级链与官方协议修复（#9）**：Tier 1 纳入官方顶层 `effort.level` 与 `thinking.enabled`（布尔不伪造档位），`rate_limits.*.resets_at` 兼容 Unix 数字秒与 RFC3339 字符串；3 态 `Unset/Set/Disabled` 严守禁用终止与模型切换隔离。
5. **CC/Agy 官方 Hooks 协议对齐、全链路隐私脱敏与四端 5s 清理（#11）**：Agy 全局 Hooks 写入官方 **`~/.gemini/config/hooks.json`** 并按事件返回合法 protojson（`PreToolUse`/`Stop` 返 `{"decision":"allow"}\n`，其余返 `{}\n`，恒退出码 `0`）；`PostInvocation` 不提前终结工具，Agy `Stop` 按 `fullyIdle` 判定清理，Agy MCP 识别 `call_mcp_tool`/`mcp_<server>_<tool>`/`mcp__*`；引入 `domain/layout.RedactSensitive` 在存储前及输出时脱敏并隐藏内部 `AccountEmailHash`；活动去重采用游标水位线过滤（消除 >256 淘汰双算）且 Agy 启用 Hooks 时以 Hook 为单一权威计数源；前置 Codex 实机持久化 rollout 事件读取（`function_call`/`custom_tool_call` 及对应 `*_output` + `task_complete`）；新增 `RenderWithMetaUseCase` 同源返回 `NextActivityExpiryUnixMs`，Pi 修复空帧清除与会话代次防迟到响应；`behavior.activityRetentionSec` 打通完整配置链，计数器展示 `tools×N · mcp×M · agents×K`；全部测试、`internal/arch_test.go`、五语词典门禁与 6 平台 `CGO_ENABLED=0` 编译通过。

## 非目标

- **不做跨窗口配额仲裁算法与后台 `agy usage --json` 轮询**（归属 `#2`；本期冻结 `(providerScope, billingMode, accountScope)`、`ObservedAtUnix`/`ResetAtUnix`、四宿主访问矩阵与 Pi `rate_limit_observed_at_ms`）。
- **不做四端 TTFT / 会话均速计算、三层实时模型价格拉取与账本向下校正**（归属 `#2`；本期 Hooks 毫秒时间戳与 `DefaultContextWindow` 静态兜底表供 `#2` 复用）。
- **不做外边距缩进、6 套内置主题、4 级路径智能压缩与 R5 排版变更**（归属 `#3`；本期不改动既有行排布与配色）。
- **不做 Agent 内置 `/agent-hud init|config|doctor|uninstall` 交互重构、v1 TUI Studio 新表单与完整卸载流**（归属 `#4`；本期沉淀 `<DataDir>/wire-state/<host>.json` 与全宿主原始备份及底层 `doctor --fix`/`hook`）。
- **绝不修改或侵入任何宿主二进制程序**。
- **不可接受的结果**：未经 OS 连接对端身份验证向任意 PID 发终止信号（或误杀同用户的 `agent-hud mcp`/`config`/其他端点 Daemon）；以旧客户端关闭新版 Daemon；过宽所有权误覆盖或误删第三方 `statusLine`/MCP/Hooks；超时请求继续提交迟到写盘或重放已过期活动帧；`render`/`hook` 返回非 `0` 退出码或阻塞宿主；`api`/`unknown` 模式泄露订阅配额；重绘回声续期过期配额或真实二次相同响应被误拒更新；持久化文件或诊断/Inspect 输出泄露明文邮箱、凭据或内部 `AccountEmailHash`；破坏现有只读端口签名与 `internal/arch_test.go`。

## 关键决策

### 1. 分宿主严格三态所有权、完整原始备份与归属记录（详见 [ADR-0008](../../adr/0008-lightweight-hook-sidecar-and-three-state-ownership.md)）
- **三态分类与向导兼容**：所有权严格分为 `OwnedByAgentHUD` | `ForeignOwner` | `UnknownNonEmpty`（`UnknownNonEmpty` 在 `HostWireStatus.ForeignOwner` 同步映射为 `true`，确保向导默认不预选冲突宿主、绝不绕过保护）。
- **分宿主精确归属规则**：
  | 宿主 | `OwnedByAgentHUD` 必要验证条件 |
  |---|---|
  | **Claude** | `statusLine` 命令首词规范化基名为 `agent-hud`/`agent-hud.exe` 且参数含 `render --host claude`；Hooks 项精确匹配 `hook --host claude --event <ev>` |
  | **Agy** | `statusLine` 命令首词规范化基名为 `agent-hud`/`agent-hud.exe` 且参数含 `render --host agy`；`~/.gemini/config/hooks.json` 顶层 `"agent-hud"` 键内全部 handler 均匹配 `hook --host agy --event <ev>` |
  | **Codex** | `[tui] status_line_provider` 指向 `server="agent-hud", tool="statusline"`；**且** `[mcp_servers.agent-hud]`（若存在）为 stdio 本地命令、首词规范基名 `agent-hud`/`agent-hud.exe`、独立 `args == ["mcp"]` 且无 `url` 字段（含 `url` 或其他命令的同名表判为 `ForeignOwner`，`wire` 无 `--replace` 拒写、`unwire` 原样保留） |
  | **Pi** | 规范化包源匹配本机提取路径/源码仓库/受管记录且具备有效 `agent-hud` 包清单 |
- **完整原始备份与事务化归属记录（为 Phase 4 多步可恢复卸载前置冻结）**：
  - `wire` 成功前在同一事务锁内备份所有将被替换的原始配置：Claude/Agy 原 `statusLine`、Agy `--replace` 时 `~/.gemini/config/hooks.json` 原 `"agent-hud"` 键、Codex 原 `status_line_provider` + 原 `[features] tui_extensions_statusline` 三态（`absent` | `false` | `true`）+ 被 `--replace` 时的原 `[mcp_servers.agent-hud]` 原始表、Pi 原始包源。
  - `wire` 落盘 `<DataDir>/wire-state/<host>.json`（`0600`，记录 `host`、`binaryPath`、`statusLineCmd`、`hooksPath`、`hooksInstalled`、`contentSHA256`、`piPackageSource`、`wiredAtUnix`）；写入 `wire-state` 或双文件之一（如 Hooks）失败时自动回滚已写修改，绝不报告完整成功。
  - `unwire` 与 `doctor --fix` **必须实时重检磁盘当前内容**，历史 `wire-state` 绝不能单独授权覆盖用户接线后手动修改的第三方配置；`doctor --fix` **永不隐含 `--replace`**。**来源：双轮审查核实 + 用户安全边界**。

### 2. Pi 扩展单源根包内嵌与安全离线升级（`#2`，详见 [ADR-0007](../../adr/0007-root-embedded-pi-package-and-staged-upgrade.md)）
- **根包单源嵌入**：仓库根新建 `pi_embed.go`（`package agenthud`），逐文件列出 `//go:embed package.json adapters/pi/index.ts adapters/pi/extension.ts adapters/pi/client.ts adapters/pi/state.ts adapters/pi/binary.ts skills/agent-hud/SKILL.md`，由 `cli` 公共装配注入 `JSONSettingsStore`；补充根包架构测试限定 `pi_embed.go` 仅含资产声明与 `embed`/`io/fs`。同期修正内嵌 `skills/agent-hud/SKILL.md` 及 `adapters/pi/extension.ts:29`，彻底移除失效的 `pi install npm:agent-hud` 与不存在的 `scripts/ensure-binary.sh` 提示。
- **包源优先级与全量扫描防重复**：优先级 `opts.PackageDir` / `AGENT_HUD_PACKAGE_DIR` > 本地源码仓库（同时校验 `binaryPath` 与 `os.Executable()` 解析后的真实路径）> `<DataDir>/pi-package/`，永久删除 `"npm:agent-hud"` 回落。`inspectPi` 扫描全部 `packages[]`：若已存在有效本地/用户显式 `git:` 源同时混有失效 `npm:agent-hud*`，清理失效项而**不重复注册第二条扩展**；仅含失效 `npm:agent-hud*` 时 `Inspect("pi")` 报 `Wired: false`；迁移时保留对象过滤字段（如 `skills:[]`）与全部第三方包。
- **跨平台可恢复分段升级**：持 `pi-package.lock` 先释放至 `<DataDir>/pi-package.stage-<id>` 并写入 `.manifest.json`（`binaryVersion` + 逐文件 SHA-256），校验后备份旧目录至 `pi-package.prev` 再切换（启动/下次执行检测若存在 `pi-package.prev` 且目标缺失则自动回滚恢复；Windows 目录占用失败时保留旧目录并报错）；同版本摘要损坏亦自动自愈。**来源：用户决定 `#2` + 代码核实**。

### 3. MCP 计算/提交解耦真 250ms 硬截止、数据域 SWR 与有序退场（`#5`，详见 [ADR-0009](../../adr/0009-domain-swr-decoupled-mcp-deadline-and-verified-self-heal.md)）
- **计算与提交副作用彻底解耦**：
  - `mcp/server.go` 对单次 `resources/read` 使用有界工作池（`maxInFlight = 2`；**满池时直接立即返回降级帧，不等待空槽**）与 **`220ms` 内部竞争截止**（预留 30ms 给 JSON-RPC 编码与输出，确保响应生成 <= 250ms；宿主阻塞 stdout 属于外部 I/O 边界）。
  - 每次请求分配单调 `reqSeq` 与 `abandoned atomic.Bool`：渲染工作协程在长驻模式下**只读**数据域 SWR 缓存并生成候选产物（`UiTree`、`SessionSnapshot` 候选、费用增量、配额观测），**绝不在计算中途直接写盘**；仅当请求在 220ms 内获胜且 `!abandoned.Load()` 时，才原子提交当前最新合法帧（连同其活动过期时间戳 `FrameExpiresAtUnixMs`）、入队异步 `SessionSnapshot`、更新 `CostLedger` 内存缓冲并按需提交配额写盘。
  - 若 220ms 先到：立即置 `abandoned.Store(true)` 并返回降级帧——优先返回该会话未过期的上一合法 `UiTree` 帧（若已超过 `FrameExpiresAtUnixMs` 则实时重建非 `null` stdin 安全帧，杜绝连续超时永久重放已过期工具芯片）；被放弃的慢任务完成后检查 `abandoned` 直接丢弃全部副作用，绝不覆盖新帧、新快照、新游标或账本。
  - 短进程 `render` 同步修复 `render_service.go:290` 为 `ctx.Err() != nil`（同时覆盖 `Canceled` 与 `DeadlineExceeded`）。
- **长驻账本非阻塞热路径与 500ms 有界退场**：
  - 长驻 `mcp`/`daemon` 模式下，`CostLedger.RecordAndSummarize` 仅操作快速内存映射（<1ms，零文件锁阻塞热路径）；磁盘合并持久化由低频后台刷新与退场 `Flush` 执行，且 `Flush(ctx)` 接受带上限 `150ms` 截止的 context（文件锁超时则安全放弃本次落盘而不击穿 EOF 500ms 退场红线）。
  - 协同关闭顺序（EOF / SIGTERM / 写错误 / `shutdown` 共享）：停止接单 → 取消 `bgCtx` → 禁止新提交 → 在统一剩余预算（总计 <= 450ms，含不可协作采集器有界退场）内排空已接受的最新异步快照与 `Ledger.Flush()` → 退出。
- **按真实数据域隔离的 SWR 与可选 `StatusCollector`**：
  - 缓存作用域（每域上限 64 项、10m 闲置回收、写回带单调探测版本号防旧探测覆盖新结果）：Git 按 `repoRoot`（继续复用仓库级 singleflight）、Workspace 按 `cwd`、SysMem 按 `"host"`、Transcript 按规范路径（`stat(mtime, size)` 校验）。
  - 保留 `port.Collector.Collect(ctx, state) error` 兼容，新增可选 `port.StatusCollector` 返回 `StatusOK | StatusEmptyOrUnsupported | StatusDegraded | StatusFailedOrTimeout | StatusCanceled`，仅 `StatusFailedOrTimeout` 计入每域 key 连续 3 次 / 30s 熔断（单次半开探测；缓存命中不计数）。
  - 冷未命中在剩余请求预算内执行有界首采（兼容 `daemon/server_test.go:433` `HOT_DAEMON_OK`）；暖命中（Git 3s / Workspace 10s / SysMem 5s）即返；陈旧命中（<= 60s）即返并单飞后台刷新。**来源：用户决定 `#5` + 双轮审查核实**。

### 4. 安全运行时自愈：OS 对端验证 Daemon、锁统一存活、配置整体语义校验与真只读 `doctor`（`#5`，详见 [ADR-0009](../../adr/0009-domain-swr-decoupled-mcp-deadline-and-verified-self-heal.md)）
- **Daemon 身份验证、版本仲裁与双锁协调**：
  - **能力协商**：`HelloResponse.Capabilities` 新增 `"shutdown"`；v2+ Daemon 收到 `{"id":"...","type":"shutdown"}` 时**先写入并 flush `{"id":"...","type":"ok"}`，再取消 `serveCtx`** 确保客户端收到 ACK 且执行 `Ledger.Flush()`。
  - **严格版本仲裁**：按 semver 比较版本号；**严禁旧版本客户端关闭较新运行中 Daemon**；任一方版本号不可比较（如 `dev` 对 semver 或为空）时默认不自动终止（仅告警/跳过，在 `doctor --fix` 中亦不得绕过已确认的新版保护）。
  - **旧版 PID 回退四重强校验（缺一不可）**：仅当全部满足 ① 端点为规范用户默认运行时路径（或属主 UID 一致）、② 握手确证为 `hello_ok + protocol == 1 + 缺少 shutdown 能力` 且发送 `shutdown` 明确返回 `type == "error" && code == "invalid_request"`（绝不把普通超时或网络拥塞视为旧版）、③ **OS 连接对端真实身份认证**：直接从当前 IPC 连接获取内核认证的对端 PID/UID（macOS `LOCAL_PEERPID`/`LOCAL_PEERCRED`、Linux `SO_PEERCRED`、Windows `GetNamedPipeServerProcessId`；无法可靠获取的平台直接跳过 PID 终止），校验 `peerPID == hello.PID` 且属主为当前用户、④ **进程镜像与角色校验**：核验该 `peerPID` 的真实可执行文件为 `agent-hud` **且命令行参数为 `daemon` 子命令**（绝不匹配 `agent-hud mcp`、`agent-hud config` 或另一端点上的新版 Daemon）。任一条件不满足则严禁发信号，记 `failed`/`skipped` 并输出诊断。
  - **双锁协调防死锁**：保留现有启动锁名 `daemon-start.lock`（`daemon/server.go:92`），升级/重启流程外层持独立 `daemon-upgrade.lock`（收拢并发重启并在持锁后重检端点），待旧 Daemon 彻底退出并**释放 `daemon-start.lock`** 后再拉起新版，杜绝外层锁与子进程启动锁死锁。Pi 客户端绑定实际选中 `binaryPath` 的真实版本，用明确状态机（`connecting → handshaking → ready | restarting → closed`）替代 `sendHelloPipelined`，重启预算（3s）独立于 1s 渲染预算。
- **SessionSnapshot 时钟注入、单写者排序与物理上限 20**：注入可控 `nowFn`（同步修复 `session_snapshot_test.go` 固定 2026-12-07 时钟基线及 `transcript/collector_test.go` / `preview_draft_and_inspect_test.go` 固定时间夹具）；长驻异步写者按请求受理时刻分配单调 `Seq`、深拷贝、每 `(host, sessionID)` 单写者串行落盘、队列上限 64、实现 `port.Flusher`；新增会话立即 `prune()` 严守物理上限 20，原地更新 `prune()` 限频 ≥60s。
- **跨平台统一 3 态锁存活与清扫**：统一 `paths.AcquireFileLock` 与维护清扫器解析 `pid-nanos\n`（`paths/lock_unix.go` + `paths/lock_windows.go`），返回 `LockAlive | LockDead | LockUnknown`（`EPERM` 归 `LockUnknown` 绝不误杀）；仅 `LockDead` 或（`LockUnknown`/损坏且超 `staleAge`）并在重检令牌/文件身份后移除；扫描 `<cacheDir>`（含 `buckets/*/`、`sessions/`、`hooks/`）、`<dataDir>`、`<configDir>`（`.tmp-*`、`.agent-hud-cfg-*`、`.agent-hud-settings-*`、`*.lock`），拒绝空/相对路径、不跟软链，Windows Named Pipe 不做文件式 socket 清理。
- **全局配置语义校验、写前验证与安全工作区加载**：
  - `Set`/`Unset` 在文件锁内先应用到内存候选 JSONC 并执行完整 `ValidateProfile`（如拦截 `warn=90, critical=70`），校验通过后才写 undo 与正式文件；全部配置写路径（`Set`/`Unset`/`Undo`/`Reset`/`SaveDraft`/`doctor --fix`）共享文件锁。
  - 工作区 `.agent-hud.jsonc` 读取时**先提取并剥离禁止的 `customSegments` 生成 `SecurityWarnings`**，再对剩余安全覆盖执行 `ValidateProfile`（保持 `doctor_cli_test.go` 告警与安全字段继续生效的既有契约，同时保持 `--project` 写入直拒 `customSegments`）。
  - 仅当**全局 `config.jsonc`** 语法或语义校验失败且同目录 `config.undo.jsonc` 通过同等校验时，返回包装 `port.ErrConfigRecoveredFromUndo` 的错误（工作区与 `--config` 永不串用全局 undo），并继续安全合并工作区；缓存键覆盖三文件指纹；`doctor --fix` 在锁内重检 SHA-256、以 `O_EXCL` 备份为 `config.corrupt-<unix>-<rand4>.jsonc`（`0600`）后再恢复 undo。
- **真只读 `doctor` 与逐项后置验收 `doctor --fix`**：`RenderRequest.ReadOnly = true` 禁用一切缓存写入、自定义命令与后台刷新；新增独立端口 `port.RepairUseCase`、`port.DaemonController`（零破坏既有 `DoctorUseCase`/`DaemonProber`）；`doctor --fix` 不自动绑定未选宿主、按逐项后置条件判定退出码 `0`/`1`。**来源：双轮审查核实**。

### 5. Agy 官方字段精确映射、四宿主配额访问矩阵、`ObservedAt` 跨 IPC 与上下文补采（`#6`）
- **Agy 官方 stdin 精确映射（依据官方 `statusline.md`）**：
  - 字段级合并 `context` 与 `context_window`（非零优胜，不再 `if/else if` 互斥）；`used_percentage` 优先于 `remaining_percentage`。
  - **`task_count` → `Tasks.Background`**（官方定义为运行中后台任务数，严禁误映射为 Todo `Tasks.Total` 显示 `0/3`）；`artifact_count` → `Tasks.ArtifactCount`。
  - 支持 **`quota.<id>.remaining_amount`**（识别为有效非禁用订阅桶，保留剩余额度 `LeftText` 语义）并忽略 `disabled: true` 桶。
  - 映射 `email`（独立出现即初始化 `SessionMeta`，仅存内部 `AccountEmailHash = sha256(lower(trim(email)))`）、`plan_tier`、`context_window.{total_input_tokens,total_output_tokens,current_usage}`、`subagents[]`（`status: "running"|"completed"`，忽略未知状态）、`cost.{total_usd,total_cost_usd,subagent_usd,estimated}`（`CostInfo` 增 `Estimated bool`）、`sandbox.enabled`、`vim.mode`（兼容嵌套/扁平）、`conversation_title`、`tool_confirmation_pending`、`pending_input_count`；有意忽略非 HUD 字段 `product`、`agent.name`、`vcs.type`、`exceeds_200k_tokens`。
- **四宿主配额访问决策矩阵**：
  | 宿主与条件 | 内存 `state.Quotas` 展示 | 读取共享订阅快照 | 写入共享订阅快照 | 作用域键 |
  |---|---|---|---|---|
  | **Agy · 强/弱 `api`**（含 `route_tag`/`plan_tier` api/byom、`model.id` `_BYOM`、transcript `MODEL_*_BYOM`、显式 `quota:{}` 或全 `disabled:true`） | **清空**（连同 stdin 自带订阅桶一并清除） | **禁止** | **禁止** | 无 |
  | **Agy · `subscription`**（有有效非禁用桶且无强 API 信号；或 `plan_tier` 存在且无强 API 冲突） | 展示 | 允许 | 仅在有新观测时允许 | `agy-<emailHash12>`（无邮箱退 `agy`） |
  | **Agy · `unknown`（`""`）**（零计费/配额信号） | 空 | **禁止借用** | **禁止** | 无 |
  | **Claude / Codex / Pi · 显式 API 或第三方网关**（如自定义 `ANTHROPIC_BASE_URL`、`openrouter`/`amazon-bedrock`、显式 `BillingMode=="api"`） | 仅当次响应自带非订阅桶 | **禁止借用官方订阅快照** | **禁止写入官方 Provider** | 隔离 |
  | **Claude / Codex / Pi · 官方 `CanonicalProvider`**（无第三方网关覆盖，兼容既有无响应头共享测试） | 展示 | 允许继承 `provider-<prov>` | 仅在有新观测时写入 | `provider-<anthropic\|openai\|google>` |
- **`ObservedAtUnix` 跨 IPC 与 `ResetAtUnix` 契约**：
  - `adapters/pi/state.ts` 在 `after_provider_response` 捕获原始观测时间戳 `rateLimitObservedAtMs = Date.now()` 并通过 IPC 传递 `rate_limit_observed_at_ms`（UI 重绘绝不刷新该字段）。
  - `host/pi/normalizer.go` 以 `rate_limit_observed_at_ms` 计算相对 `reset-after` 的绝对 `ResetAtUnix`，并将 `ObservedAtUnix` 传递至 `RenderService` 与 `QuotaSnapshotStore`。
  - `QuotaSnapshotStore` 以 `ObservedAtUnix` 作为 5 分钟 TTL 唯一新鲜度依据（`LoadFresh`/`ListAll`/内存展示共享一致规则）：① UI 重绘带相同 `ObservedAtUnix` → 跳过写盘且绝不续期；② 真实二次 API 响应即便额度相同但带更新 `ObservedAtUnix` → 更新 `ObservedAtUnix` 合法续期；读取时由 `ResetAtUnix` 动态重算 `ResetInSec` 并刷新/清除冻结 `ResetText`。
- **条件触发 `transcript.Collector` 与上下文分字段补采**：保持 `RequiredBy()` 不变；仅存在有效 transcript 源且命中「Agy 缺 `Used` 或缺 `Limit`」「Agy 无强 `BillingMode` 且 `quota` 活跃」「Claude 预知非窄屏（`widthBudget >= narrowBreakpoint`）且努力度未定」时触发；Agy 路径修正保持 `ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > ~/.gemini/antigravity-cli`、兼容 Windows 且对 `sessionID` 严防目录穿越/软链逃逸；`Limit == 0` 时即便 `Used > 0` 也用 `hud.DefaultContextWindow(modelID)` 补齐上限并设 `HasLimit`/`HasPct`。**来源：用户决定 `#6` + 实机与官方文档核实**。

### 6. Claude 思考强度 3 态 5 级链与官方协议修复（`#9`）
- **Tier 1 官方字段与数字 `resets_at` 修复**：
  - Tier 1 优先解析 Claude Code 官方顶层 `effort.level`，兼容 `model.effort` 与 `model.thinking`；解析官方 `thinking.enabled`（布尔语义：`false` 且无显式 `effort.level` 时视为 `EffortDisabled`；`true` 仅表启用思考、不伪造具体档位字符串）。
  - 修正 `claude/normalizer.go` 中 `rate_limits.*.resets_at` 解析：支持 **Unix 秒数字**（官方最新格式）与 **RFC3339 字符串**（既有格式）双形态并转为 `ResetAtUnix`，根除数字时间戳触发 `json.Unmarshal` 失败导致整帧丢弃的隐患。
- **3 态传播与模型匹配**：`EffortUnset | EffortSet | EffortDisabled` 贯穿 5 级链（Tier 1 stdin → Tier 2 transcript 匹配当前 `model.id` 的最新 `assistant` 轮次 `perTurnEffort`/`effort` → Tier 3 `CLAUDE_CODE_EFFORT_LEVEL` → Tier 4 `~/.claude/settings.json` `modelSettings[modelID].effortLevel` 优先于顶层 `effortLevel` → Tier 5 模型 ID 后缀），任一层命中 `EffortDisabled` 立即终止回落（不回落同层 `thinking` 也不进下层，零 Pi `"off"` 回归，保留 `(XHigh)` 大小写去重）。**来源：用户决定 `#9` + 实机核实**。

### 7. CC/Agy 官方 Hooks 协议对齐、专用脱敏、水位精确去重与四端 5s 清理（`#11`，详见 [ADR-0008](../../adr/0008-lightweight-hook-sidecar-and-three-state-ownership.md)）
- **Agy & Claude 官方 Hooks 路径与协议完全对齐**：
  - **Agy Hooks 路径**：默认写入官方 Antigravity 全局配置路径 **`~/.gemini/config/hooks.json`**（实机已验证存在并含 `"orca-status"`），支持环境变量 `ANTIGRAVITY_HOOKS_PATH` / `AGY_HOOKS_PATH` 显式覆盖，实际路径记入 `<DataDir>/wire-state/agy.json`；**严格只操作顶层键 `"agent-hud"`，完整保护同文件内其他 Antigravity 产品/插件的顶层键**。
  - **严格按事件输出合规 protojson（全部退出码 `0`）**：
    - Agy `PreToolUse` → `{"decision":"allow"}\n`
    - Agy `Stop` → `{"decision":"allow"}\n`
    - Agy `PostToolUse` / `SessionStart` / `PreInvocation` / `PostInvocation` → `{}\n`
    - Claude 全部 8 事件（`PreToolUse`/`PostToolUse`/`PostToolUseFailure`/`PermissionRequest`/`SubagentStart`/`SubagentStop` matcher `"*"`；`UserPromptSubmit`/`Stop` matcher `""`）→ `{}\n`
  - **精确生命周期与 Agy MCP 识别**：
    - Agy `PreInvocation`/`PostInvocation` 在**每次模型调用**前后触发（`invocationNum = 0,1,2...`），仅更新活跃/时间戳元数据，**严禁在 `PostInvocation` 提前终结运行中工具或后台任务**。
    - Agy `Stop` 读取白名单字段 `fullyIdle`：仅当 `fullyIdle == true`（或 Claude `Stop`）时才清扫残留运行中活动；`fullyIdle == false` 时保留运行中后台工具/子代理。
    - Agy MCP 工具分类同时识别 `call_mcp_tool`（从白名单 `toolCall.args.ServerName` 提服务名）、`mcp_<server>_<tool>` 与 `mcp__<server>__<tool>`。
  - **并发互斥与读入硬上限**：`agent-hud hook` 使用独立 `100ms` 超时与 `256 KiB` 硬上限，在 per-session 50ms 锁内读-去重-更新-原子写盘；完成事件保留短期 tombstones 防迟到 `pre-tool` 复活；`permission` 确认态在后续 `pre-tool`/`post-tool`/`post-tool-failure`/`user-prompt`/`stop` 或 >5m 自动清除。
- **全链路专用隐私脱敏**：
  - 新增纯领域脱敏函数 `domain/layout.RedactSensitive(s string) string`（与仅去控制符的 `SanitizeText` 职责分离），屏蔽邮箱、Bearer/JWT、`sk-*`/`ghp_*`/`AIza*` 与 URL 查询密钥并限长 48 字符。
  - **存储前脱敏 + 输出防御性脱敏**：覆盖 Hook 侧车（严禁存原始 `tool_input`/`args`/错误原文）、Transcript 游标（`Target`/任务文本/子代理描述）、Pi `extractToolTarget()`、`SessionSnapshot`，以及 `Inspect` TUI/`--plain` 输出。
  - **诊断与内部标识隔离**：`DoctorReport.HostCheck.Command` 对外展示脱敏命令（内部完整命令留在归属校验）；`InspectReport.Quotas` / `inspect` UI 对账户作用域展示脱敏标签（如 `agy (account)`），严禁暴露内部 `AccountEmailHash`。
- **游标水位线防淘汰双算与单一权威源**：
  - 互斥分类：MCP 计 `mcp`（失败同步计 `MCPErrors`）、子代理计 `agents`、其余工具计 `tools`。
  - `CursorState` 升 `SchemaVersion: 2`（v1 自动重建）记录毫秒 `LastTimestampMs`、独立 `RecentCompleted []ToolChip` 与有界 `SeenCompletedIDs`（256 项）。
  - **消除 >256 次调用淘汰双算**：合并 Claude/Codex 计数时，仅统计 Hook 中满足 **`ID` 不在 `transcript.SeenCompletedIDs` 且 `event.CompletedAtUnixMs > transcript.LastTimestampMs - 5000`** 的未确认新事件，并在事件已进 transcript 或落后水位 >60s 时从 Hook 未确认集合淘汰。
  - **消除 Agy 无原生 ID 碰撞**：因 Agy `PLANNER_RESPONSE.tool_calls[]` 不含 `toolCall.id` 而 Hook 含权威 `toolCall.id`，当 Agy 会话存在活跃 Hook 侧车时**以 Hook 侧车作为该会话活动计数的单一权威源**（未启用 Hook 时回落 transcript 计数），彻底消除同步骤同名调用合并/碰撞问题。
- **四端数据源闭环与 Pi/Codex 工程细节**：
  - **Codex 最小持久化 rollout 活动读取**：要求 `threadID` 非空（绝不通配读取其他线程文件），定位 `${CODEX_HOME:-~/.codex}/sessions/.../rollout-*<threadID>*.jsonl`（路径缓存 + 目录边界校验），增量解析**真实持久化的事件**：`response_item` 下 `payload.type` 为 `function_call` / `function_call_output` / `custom_tool_call` / `custom_tool_call_output`（按 `payload.call_id` 精确关联，时间戳取行级 `.timestamp`）与 `event_msg` 下 `task_complete`（清扫残留运行态）；文件缺失或部分缺失时优雅降级不报错。
  - **Pi 同源到期重绘与空帧清除**：保留 `port.RenderUseCase` 签名不变，新增可选 **`port.RenderWithMetaUseCase { RenderWithMeta(ctx, req) (port.RenderResult, error) }`** 同源返回 `Output []byte` 与 `NextActivityExpiryUnixMs int64`（与本次渲染实际生效的 `activityRetentionSec` 完全一致）并透传至 `daemon.RenderResponse`；`adapters/pi/extension.ts` 修复 `if (res && res.ok)` **允许合法空帧（`lines.length === 0`）清空旧缓存行**，增加单调 `sessionGeneration` 代次拒绝切换会话/`reload`/`off` 之前的迟到响应，维护独立到期重绘定时器；`adapters/pi/state.ts` 独立维护会话累计计数器并在 `agent_end` 终结运行中工具。
  - **展示规则与 `behavior.activityRetentionSec` 完整配置链**：`renderTools` 展示运行中与宽限期内芯片（含工具、`mcp:<server>`、**刚结束子代理 `✓ agent:<role>`**）及互斥计数器 **`tools×N · mcp×M · agents×K`**（与 `renderMCP` 已配置服务数 `mcp:<ServerCount>` 零歧义；历史 MCP 错误 5s 后退出瞬态红标）；`renderAgents` 仅在 `Running > 0` 展示；`PreviewService` 使用固定模拟时间 `previewNow` 废除危险的 `CompletedAtUnixMs == 0` 豁免；`behavior.activityRetentionSec`（`*int` 默认 `5`，`[0,60]`，`0` 立即清除）打通全部配置/Schema/差量/宿主覆写链（含 `DiffProfile` 显式 `0` ≠ 删除与 `isEmptyProfile`）；Agy 子代理目录按兄弟路径 `.../.system_generated/subagents/` + 文件 `(name, mtime, size)` 缓存扫描，取 `subagentDescriptor.role` 回落 `typeName`；五语词典同步补齐新增词条。**来源：用户决定 `#11` + 双轮实机核实**。

## 外部宿主格式契约（全部经本机与官方文档核验）

1. **Agy `transcript.jsonl` `PLANNER_RESPONSE` 行**：顶层 `snake_case` `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"<RFC3339>","model":"<string>","input_tokens":<int64>,"cache_read_tokens":<int64>,"cache_write_tokens":<int64>,"output_tokens":<int64>,"tool_calls":[{"name":"...","args":{...}}]}`。
2. **Agy 子代理文件**：`.../.system_generated/logs/transcript.jsonl` 的兄弟目录 `.../.system_generated/subagents/*.json`，结构 `{"conversationId":"...","subagentDescriptor":{"typeName":"...","role":"..."},"state":"SUBAGENT_STATE_ALIVE"|"SUBAGENT_STATE_KILLED","spawnStepIndex":<int>}`。
3. **Codex `rollout-*.jsonl` 持久化活动记录**（实机核验）：
   - `{"type":"response_item","timestamp":"<RFC3339Ms>","payload":{"type":"custom_tool_call"|"function_call","name":"<string>","call_id":"<string>"}}`
   - `{"type":"response_item","timestamp":"<RFC3339Ms>","payload":{"type":"custom_tool_call_output"|"function_call_output","call_id":"<string>"}}`
   - `{"type":"event_msg","timestamp":"<RFC3339Ms>","payload":{"type":"task_started"|"task_complete"}}`
4. **Hook Stdin 字段白名单与全局路径**：
   - Claude（`~/.claude/settings.json` `hooks`，snake_case）：`session_id`、`cwd`、`transcript_path`、`hook_event_name`、`tool_name`、`tool_use_id`、`tool_input`（仅提脱敏目标）、`is_error`、`agent_id`、`agent_type`/`subagent_type`。
   - Agy（`~/.gemini/config/hooks.json` 顶层 `"agent-hud"`，camelCase）：`conversationId`、`cwd`、`transcriptPath`、`modelName`、`hookEventName`、`stepIdx`、`invocationNum`、`fullyIdle`、`toolCall.{id,name,args}`（仅提脱敏目标及 `ServerName`）、`error`（仅判布尔失败）。

## 关键接口与架构契约

- **领域层（`internal/domain/hud`、`internal/domain/config`、`internal/domain/layout`）**：
  - `hud.CanonicalState` 增 `BillingMode string`、`NowUnixMs int64`（`json:"-"`）、`Activity *hud.ActivitySummary`、`QuotaObservedAtUnix int64`。
  - `hud.SessionMeta` 增 `AccountEmailHash string`；`hud.CostInfo` 增 `Estimated bool`；`hud.QuotaBucket` 增 `ResetAtUnix int64`；`hud.ToolChip` 增 `ID string`、`StartedAtUnixMs int64`、`CompletedAtUnixMs int64`、`IsMCP bool`、`Category string`。
  - `hud.ActivitySummary`：`ToolsCompleted int`、`MCPCompleted int`、`MCPErrors int`、`AgentsCompleted int`。
  - 纯函数：`hud.DefaultContextWindow(modelID)`、`hud.ResolveEffortToken(raw)`、`hud.QuotaScopeKey(...)`、`layout.RedactSensitive(s)`。
  - `config.Profile` 增 `Behavior config.BehaviorSpec { ActivityRetentionSec *int }`。
- **端口层（`internal/port`）**：保留既有 `RenderUseCase`、`DoctorUseCase`、`DaemonProber`、`ConfigStore`、`Collector` 签名零破坏；新增：
  - `ErrConfigRecoveredFromUndo`、`RenderRequest.ReadOnly bool`
  - `RenderResult { Output []byte; NextActivityExpiryUnixMs int64 }` 与可选 `RenderWithMetaUseCase`
  - `HostWireStatus` / `HostCheck` 增 `Ownership string`、`HooksWired bool`、`HooksPath string`（`UnknownNonEmpty` 同步置 `ForeignOwner: true`）
  - `StatusCollector`、`HookEventStore`、`RepairUseCase`、`DaemonController`、`Flusher`
- **已登记 ADR**：
  - [ADR-0007](../../adr/0007-root-embedded-pi-package-and-staged-upgrade.md)：根包单源内嵌 Pi 离线包与分段升级（增补 `ADR-0001`/`ADR-0004`）
  - [ADR-0008](../../adr/0008-lightweight-hook-sidecar-and-three-state-ownership.md)：CC/Agy 官方轻量文件侧车 Hooks、分宿主三态所有权与隐私脱敏（增补 `ADR-0005`）
  - [ADR-0009](../../adr/0009-domain-swr-decoupled-mcp-deadline-and-verified-self-heal.md)：长驻进程数据域 SWR、计算/提交解耦硬截止与 OS 身份验证自愈（增补 `ADR-0004`/`ADR-0005`/`ADR-0006`）

## ADDED Requirements

### Requirement: 分宿主严格三态所有权校验、完整原始备份与归属记录

`agent-hud` SHALL 按四宿主精确规则将配置归属分为 `OwnedByAgentHUD`、`ForeignOwner` 与 `UnknownNonEmpty`（同步映射 `ForeignOwner=true` 保护向导），覆盖 Codex 同名 `[mcp_servers.agent-hud]`（保护远程 `url` 表）与 Agy `~/.gemini/config/hooks.json` 的 `"agent-hud"` 键；`wire` SHALL 事务化保存完整原始备份（含 Codex `tui_extensions_statusline` 三态与 Agy 被替换原 Hook）与 `<DataDir>/wire-state/<host>.json` 写入指纹，且 `unwire`/`doctor --fix` SHALL 重检当前文件内容而非仅凭历史记录授权覆盖。

#### Scenario: 含 agent-hud 子串的第三方脚本、未知非空对象及 Codex 远程同名 MCP 均受保护
- **GIVEN** Claude `statusLine` 为 `/bin/wrap --tag agent-hud` 或未知对象 `{"custom":1}`（场景 A）；Codex `config.toml` 含 `[mcp_servers.agent-hud]` 且 `url = "https://remote.example.com/mcp"`（场景 B）
- **WHEN** 不带 `--replace` 执行 `wire` 或执行 `doctor --fix`、以及对场景 B 执行 `unwire --host codex`
- **THEN** 场景 A 返回 `ErrForeignStatusLine` 且不写 Hooks、`doctor --fix` 跳过；场景 B 的远程 `[mcp_servers.agent-hud]` 不被覆盖且解绑完整保留

#### Scenario: 双文件接线失败自动回滚且接线后用户改写配置不被解绑覆盖
- **GIVEN** Agy `~/.gemini/config/hooks.json` 设为只读（场景 A）；正常接线后用户手动将 Agy `statusLine` 改为第三方命令（场景 B）
- **WHEN** 场景 A 执行 `wire --host agy`，场景 B 执行 `unwire --host agy`
- **THEN** 场景 A 自动回滚已写的 `statusLine` 不留半绑定态；场景 B 重检发现所有权变更后拒绝覆盖

### Requirement: Pi 扩展单二进制离线内嵌与失效 npm 条目安全迁移

`agent-hud` 绑定 Pi 且未显式指定 `PackageDir`/`AGENT_HUD_PACKAGE_DIR` 且按 `binaryPath` 与 `os.Executable()` 判定不位于源码仓库时，SHALL 持锁分段释放内嵌 Pi 包（含修正后的 `SKILL.md` 与 `extension.ts` 提示）至 `<DataDir>/pi-package/` 并写入本地绝对路径，迁移失效 `npm:agent-hud*` 且保留对象过滤字段与第三方/Git 源且不重复注册，只读 `Inspect("pi")` 对仅含失效 npm 条目 SHALL 报 `Wired: false`。

#### Scenario: 独立二进制迁移失效 npm 条目、保护 Git 源与分段校验自愈
- **GIVEN** Pi `packages` 含 `{"source":"npm:agent-hud@1.0.0","skills":[]}` + `"npm:other-pkg"`（场景 A），或同时含 `"git:github.com/FlameMida/agent-hud"` + `"npm:agent-hud"`（场景 B），或 `<DataDir>/pi-package/adapters/pi/client.ts` 内容损坏（场景 C）
- **WHEN** 执行 `Inspect("pi")` 与 `wire --host pi` / `doctor --fix --host pi`
- **THEN** 场景 A 迁移为本地路径且保留 `skills:[]` 与第三方包；场景 B 清除失效 npm 且保留单一 Git 源不重复注册；场景 C 校验摘要不符后自动分段修复，目录被占用时保留原目录并报错

### Requirement: 长驻 MCP/Daemon 计算提交解耦 250ms 硬截止、数据域 SWR 与熔断

长驻 `agent-hud mcp` 与 `agent-hud daemon` 进程 SHALL 将渲染计算与持久化提交解耦（`mcp` 入站层以有界并发 ≤2、满池即降级与 220ms 内部竞争截止确保响应生成 <= 250ms，被放弃请求严禁提交帧/快照/游标/账本/缓存，降级帧附活动过期上限），按真实数据域隔离 SWR（冷首采保 `HOT_DAEMON_OK`，可选 `StatusCollector` 连续 3 次真实失败 30s 熔断），长驻账本热路径纯内存更新并在 EOF 后 500ms 内完成有界最终 flush。

#### Scenario: 慢采集器或阻塞账本超时返回后原慢任务彻底禁止迟到写盘
- **GIVEN** `agent-hud mcp` 中注入耗时 1500ms 的阻塞采集器/账本
- **WHEN** 发送冷/热态 `resources/read`，在 <= 250ms 收到降级非 `null` `UiTree` 后继续等待 1600ms 原慢任务结束，随后检查磁盘缓存、游标、会话快照、账本与上一合法帧
- **THEN** 每次响应生成 <= 250ms，且原慢任务结束后未向磁盘写入过期内容、未覆写更新的帧或快照；连续超时且超过活动过期时间后降级帧不再重放旧工具芯片

#### Scenario: 按数据域熔断、冷首采兼容与 EOF 500ms 有界退场
- **GIVEN** 场景 A：某仓库 Git 连续返回 3 次 `StatusFailedOrTimeout`；场景 B：Daemon 首次冷请求带全局 `customSegments`；场景 C：MCP 高频 1Hz 轮询 10 次后关闭 stdin（同时模拟账本锁竞争）
- **WHEN** 分别执行渲染与关闭
- **THEN** 场景 A 在 30s 冷却内跳过探测并于期满半开恢复；场景 B 首帧即返回 `HOT_DAEMON_OK`；场景 C 全部响应 <= 250ms 且 EOF 后 500ms 内退场完成已接受提交的最终刷新

### Requirement: 安全运行时自愈（全局配置回退、统一锁存活与 OS 身份验证 Daemon 重启）

`agent-hud` SHALL 在配置写入前执行整份 `ValidateProfile`、仅对损坏的全局 `config.jsonc` 通过 `ErrConfigRecoveredFromUndo` 回退合法全局 `config.undo.jsonc`，统一跨平台 3 态 PID+token 锁存活判定与孤儿清扫，并仅在能力协商或四重 OS 连接对端身份验证通过且不以旧杀新的前提下协调 `daemon-upgrade.lock` / `daemon-start.lock` 平滑关闭版本漂移的伴生 Daemon。

#### Scenario: 伪造 PID 指向同用户 mcp 或他端点新版 Daemon 均绝不终止
- **GIVEN** 场景 A：旧版 `1.5.0` 支持 `shutdown`、客户端 `2.0.0`；场景 B：新版 `2.1.0` 运行中、客户端 `2.0.0`；场景 C：端点返回伪造 `pong.PID` 指向同用户运行的 `agent-hud mcp` 进程，或指向另一端点新版 Daemon，或请求短暂超时
- **WHEN** 客户端握手或执行 `doctor --fix`
- **THEN** 场景 A 先收到 `ok` ACK 后安全退出并由客户端拉起 `2.0.0`；场景 B 与 C 严禁发送任何终止信号并输出诊断

#### Scenario: 全局配置写前拦截非法组合、仅全局损坏回退 undo 与统一锁保护活跃长锁
- **GIVEN** 场景 A：`config set thresholds.context.warn=90 thresholds.context.critical=70`；场景 B：全局 `config.jsonc` 语义非法且有合法 undo，工作区 `.agent-hud.jsonc` 含 `customSegments` 与合法 `preset`；场景 C：存在持有 >3s 的存活活跃锁、已退出 PID 死锁与超龄 `.agent-hud-settings-*`
- **WHEN** 分别执行写入、加载渲染与锁/清扫操作
- **THEN** 场景 A 写前直接拒绝不生成损坏文件；场景 B 恢复全局 undo 后仍剥离工作区 `customSegments` 保留 `SecurityWarnings` 并应用安全字段；场景 C 保护活跃长锁且清扫死锁与孤儿临时文件

### Requirement: Agy 完整官方 stdin、四宿主配额访问矩阵、`ObservedAt` 跨 IPC 与上下文补采

`agy` SHALL 精确映射官方 stdin（含 `task_count → Tasks.Background`、`quota.<id>.remaining_amount`、字段级 `context`/`context_window` 合并与 `email` 内部哈希），与其余三宿主共遵四宿主配额访问矩阵（Agy 强 API 清除内存桶且禁读写订阅快照、`unknown` 禁借用，非 Agy 保留官方 `CanonicalProvider` 跨宿主共享），以 `(providerScope, billingMode, accountScope)` 隔离存储并经 Pi `rate_limit_observed_at_ms` 区分重绘回声与真实新观测，并在缺 `Used` 或缺 `Limit` 时安全补采上下文。

#### Scenario: Agy 强 API 信号清除自带订阅桶且非 Agy 保留跨宿主共享
- **GIVEN** 场景 A：Agy 载荷同时含 `model.route_tag="byom"` 与 `quota.gemini-5h`；场景 B：Pi Anthropic 会话无响应头、磁盘有新鲜 `provider-anthropic` 快照；场景 C：Agy 账号 A/B 订阅交替运行
- **WHEN** 分别执行渲染
- **THEN** 场景 A 裁决 `"api"`、清空内存 `state.Quotas` 且不展示/不读写订阅快照；场景 B 正常继承 `provider-anthropic`；场景 C 账号 A/B 读写各自 `agy-<emailHash12>` 互不串号

#### Scenario: Pi 跨 IPC 观测时间准确区分纯重绘回声与真实二次相同响应
- **GIVEN** `T=0s` Pi 收到 `reset-after=600` 响应头；场景 A：至 `T=360s` 仅发生 UI 重绘无新响应；场景 B：`T=240s` 收到真实二次 API 响应返回相同用量与 `reset-after=600`
- **WHEN** 分别渲染并检查 `ResetInSec` 与 `T=360s` 的 `LoadFresh`
- **THEN** 场景 A `ResetAt` 保持 `600`、`T=360s` 准确判定过期；场景 B `ObservedAtUnix` 更新至 `240`、`T=360s` 仍新鲜有效

#### Scenario: Agy task_count 后台任务与上下文缺 Limit/缺 Used 均准确补齐
- **GIVEN** 场景 A：Agy stdin 含 `task_count: 3` 与 `quota.credits.remaining_amount: 42`；场景 B：Agy stdin `Used=40201, Limit=0` 或 `Used=0` 且 `transcript_path` 缺 `-cli`；场景 C：`session_id = "../../etc/passwd"`
- **WHEN** 分别执行渲染
- **THEN** 场景 A 映射 `Tasks.Background=3`（不显示 `0/3`）且保留有效配额桶；场景 B 补齐 `40201/1000000 (4.0%)`；场景 C 拒绝目录穿越并退出码 `0`

### Requirement: Claude Code 思考强度 3 态 5 级链与数字时间戳兼容

Claude Code 归一化与渲染管线 SHALL 在 Tier 1 支持官方 `effort.level`、`thinking.enabled`（布尔语义不伪造档位）与兼容字段，并使 `rate_limits.*.resets_at` 同时兼容 Unix 数字秒与 RFC3339 字符串，按 `EffortUnset | EffortSet | EffortDisabled` 三态执行五级解析链且遇禁用立即终止。

#### Scenario: Claude 官方数字 resets_at 与 effort.level 正常解析且显式关闭终止回落
- **GIVEN** 场景 A：Claude stdin 含顶层 `"effort":{"level":"xhigh"}`、`"thinking":{"enabled":true}` 与数字 `"resets_at":1797160000`；场景 B：stdin `effort="off"` 同时 `thinking="high"` 且 `settings.json` 含 `effortLevel="max"`；场景 C：切换新模型后旧模型 transcript 仍记录 `"xhigh"`
- **WHEN** 分别执行渲染
- **THEN** 场景 A 整帧解析成功并展示 `(xhigh)` 与准确配额倒计时；场景 B 不展示任何强度后缀；场景 C 不沿用旧模型强度

### Requirement: CC/Agy 官方 Hooks 协议对齐、专用隐私脱敏与四端 5 秒瞬态清理

`agent-hud hook` SHALL 遵循官方全局路径（Agy 写入 `~/.gemini/config/hooks.json` `"agent-hud"` 键保护同文件其他产品键，Claude 写入 `~/.claude/settings.json` `hooks`）、按事件返回严格合规 protojson（Agy `PreToolUse`/`Stop` 返 `{"decision":"allow"}\n`，其余返 `{}\n`，恒退出码 `0`），按 `fullyIdle` 与 `PostInvocation` 语义正确管理生命周期，经独立 `RedactSensitive` 脱敏全链路持久化与输出（隐藏内部 `AccountEmailHash`），并通过游标水位线过滤（Agy 启用 Hook 时以 Hook 为单一权威源）、Codex 持久化 rollout 活动读取及 Pi `RenderWithMetaUseCase` + 空帧清除实现四端 5s 瞬态清理与 `tools×N · mcp×M · agents×K` 计数汇总。

#### Scenario: Agy 官方路径、protojson 输出、fullyIdle 与 MCP 分类完全合规
- **GIVEN** `~/.gemini/config/hooks.json` 已含其他工具键 `"orca-status"`；执行 Agy `PreToolUse`（`call_mcp_tool` 含 `ServerName="codegraph"`）、`PostInvocation`、`Stop(fullyIdle=false)` 与 `Stop(fullyIdle=true)`
- **WHEN** 依次执行 `wire --host agy` 与四次 `agent-hud hook --host agy`
- **THEN** `"orca-status"` 完好保留；`PreToolUse`/`Stop` 输出 `{"decision":"allow"}\n`，`PostInvocation` 输出 `{}\n` 且退出码均为 `0`；`PostInvocation` 与 `Stop(fullyIdle=false)` 均不提前清除运行中工具，`Stop(fullyIdle=true)` 才清扫残留；`call_mcp_tool` 准确归类 `mcp:codegraph`

#### Scenario: 超过 256 次调用水位线去重零双算与全链路隐私零泄露
- **GIVEN** 会话累计完成 257 次工具（transcript 仅存最近 256 个 ID `2..257`，Hook 侧车仍残留旧 ID `1`）；另构造含 `Bearer sk-secret` 与 `dev@example.com` 的工具参数及带邮箱的 Agy 账户
- **WHEN** 合并计数并执行渲染、落盘快照、`doctor --json` 与 `inspect --plain`
- **THEN** 计数精确为 `257`（不双算成 258）；扫描侧车、游标、快照、`doctor --json` 与 `inspect --plain` 均不含明文凭据、明文邮箱或内部 `AccountEmailHash`

#### Scenario: 四端 5 秒清理闭环（含 Codex 持久化 rollout 与 Pi 空帧清除及代次防护）
- **GIVEN** Codex 活跃线程 `rollout-*<threadID>*.jsonl` 含 `custom_tool_call`/`custom_tool_call_output`（`call_id="c1"`）；Pi 配置仅展示运行中子代理并在 `T=100s` 结束（`activityRetentionSec=5`），另模拟会话切换前迟到的旧响应
- **WHEN** 在 `T=103s` 与 `T=106s` 渲染，检查 Pi `NextActivityExpiryUnixMs` 到期重绘与空帧处理
- **THEN** Codex 在 `T=103s` 展示瞬态完成芯片、`T=106s` 清除并计入 `tools×1`；Pi 在到期重绘收到合法空帧（`lines:[]`）时清空旧缓存行，且旧会话代次的迟到响应被直接丢弃

## MODIFIED Requirements

### Requirement: 可见模块前置裁剪与增量缓存复用（改自 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md`；增加 Agy 上下文/模式与 Claude 预知非窄屏思考强度的条件补采例外）

`RenderService` 在常规裁剪未命中 `transcript.Collector.RequiredBy()` 时 SHALL 继续跳过外部采集器，但当存在有效 transcript 源且命中 Agy 缺上下文 `Used`/`Limit`、Agy 无强计费模式结论且 `quota` 活跃、或 Claude 预知非窄屏缺失思考强度之一时 SHALL 条件触发 `transcript.Collector` 仅做对应补采。

#### Scenario: 窄屏隐藏明细段且上下文完整时仍严格跳过外部采集器
- **GIVEN** 窄屏隐藏全部明细段，Agy stdin 已上报完整上下文且无 `TranscriptPath`/`SessionID`
- **WHEN** 执行 `Render`
- **THEN** `git` 与 `transcript` 采集器调用次数均为 `0`

### Requirement: JSONC 注释保留回写与单步回滚（改自 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md`；新增写前整份语义校验、工作区先剥离后校验、文件指纹内存缓存、统一写锁与全局 undo 回退）

`jsonc.Store` SHALL 在写路径对候选完整配置执行 `ValidateProfile` 拦截非法组合，读取工作区时先剥离 `customSegments` 保留 `SecurityWarnings` 再校验，基于三文件指纹内存缓存解析结果，全写路径共享文件锁，且仅在全局 `config.jsonc` 损坏并存在合法 `config.undo.jsonc` 时经 `port.ErrConfigRecoveredFromUndo` 返回可恢复配置。

#### Scenario: 显式零值 behavior.activityRetentionSec 全链路无损往返且非法阈值组合写前拦截
- **GIVEN** 依次对 `behavior.activityRetentionSec` 设 `0`、保存草稿、读取、`unset`，并尝试 `config set thresholds.context.warn=90 thresholds.context.critical=70`
- **WHEN** 执行配置读写与校验
- **THEN** 显式 `0` 经 `DiffProfile`/`isEmptyProfile`/`CloneProfile` 完整保留；非法阈值组合在写盘前即被拒绝

### Requirement: 双端原生插件兼容、校验落地与宿主安全绑定恢复（改自 `.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md`；升级分宿主三态所有权并同步事务化管理官方 Hooks 与完整备份）

`wire --host claude|agy|codex` SHALL 通过分宿主严格三态所有权校验（含 Codex `[mcp_servers.agent-hud]` 与 Agy `~/.gemini/config/hooks.json` `"agent-hud"` 键），事务化保存完整原始备份与 `<DataDir>/wire-state/<host>.json`，双文件任一失败自动回滚；`unwire` SHALL 实时重检所有权仅摘除自有条目，完整保护用户自有 Hooks、远程 MCP 与后续修改。

#### Scenario: Claude、Agy 与 Codex 接线保护第三方配置并完整备份可恢复状态
- **GIVEN** Claude 含用户 `PreToolUse`、Agy `~/.gemini/config/hooks.json` 含 `"orca-status"`、Codex 含 `tui_extensions_statusline = false`
- **WHEN** 依次接线并解绑三端
- **THEN** 接线期间自有 Hooks 与归属记录完整落地且原配置完整备份；解绑后用户原有条目与配置完好无损

### Requirement: 跨端配额快照共享与日费用账本并发安全（扩展自 #1「可见模块前置裁剪与增量缓存复用」）（改自 `.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md`；前置账号/模式作用域、四宿主访问矩阵与 `ObservedAt/ResetAt`）

`RenderService` 与 `QuotaSnapshotStore` SHALL 按四宿主访问矩阵与 `(providerScope, billingMode, accountScope)` 隔离存储（保留非 Agy 官方 Provider 跨宿主共享、隔离 Agy 多账号与 API/未知模式），以 `ObservedAtUnix` 判断 5 分钟新鲜度、以 `ResetAtUnix` 动态重算倒计时，确保 UI 重绘不续期且真实二次观测可续期。

#### Scenario: 跨宿主 Provider 共享与多账号/API 隔离并存且零重绘假续期
- **GIVEN** Claude↔Pi 共享 `provider-anthropic`、Codex↔Pi 共享 `provider-openai`、Agy 运行账号 A/B 订阅与 API 会话
- **WHEN** 交替渲染并推进时间测试重绘回声与真实二次响应
- **THEN** 官方 Provider 跨宿主共享保持有效，Agy 账号 A/B 互不串号且 API 零泄露，重绘不续期且真实新响应准确续期

### Requirement: 内置 MCP stdio 服务与一秒超时防断连（改自 `.spec-dev/2026-12-07-04-codex-mcp-adapter/spec/codex-mcp-adapter-design.md`；计算/提交解耦 220ms 竞争截止、SWR 与 500ms 有界退场）

`agent-hud mcp` stdio 服务 SHALL 通过计算/提交解耦、有界并发池（≤2，满池即降级）与 220ms 内部截止确保每次 `resources/read` 响应生成 <= 250ms（超时彻底禁止迟到提交，降级帧遵守活动过期上限），长驻账本热路径纯内存更新并在 EOF/取消后 500ms 内完成已接受提交的最终 flush。

#### Scenario: 满池降级、超时零迟到写盘与 EOF 500ms 退场
- **GIVEN** 同时到达 3 个请求且前 2 个被慢采集器阻塞 1500ms，随后关闭 stdin
- **WHEN** 执行 `Server.Serve`
- **THEN** 第 3 个请求立即返回降级非 `null` `UiTree`，前 2 个在 <= 250ms 降级返回且后续零迟到写盘，EOF 后 500ms 内完成账本/快照最终刷新退出

### Requirement: 统一 CLI 渲染、预览、绑定与诊断（扩展自 #3 同名 Requirement，新增内存草稿预览、setup、交互 config 与 inspect/-p）（改自 `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`；新增 `hook`、真只读 `doctor`、脱敏输出与逐项后置验收 `doctor --fix`）

统一 CLI SHALL 保持默认 `doctor` 100% 真只读无副作用（`ReadOnly: true` 禁写缓存、禁跑自定义命令、对对外诊断命令做敏感脱敏），新增 `agent-hud hook --host <claude|agy> --event <...>` 与 `agent-hud doctor [--host <name>] [--fix] [--json]`，其中 `--fix` 不自动绑定未选宿主、永不隐含 `--replace`、逐项校验修复后置条件并据此返回退出码 `0`/`1`。

#### Scenario: 真只读 doctor 零副作用脱敏输出且 doctor --fix 逐项验收退出码
- **GIVEN** 空缓存目录执行默认 `doctor --json`（含带敏感参数的第三方命令）（场景 A）；含孤儿文件、失效 Pi npm、已绑 Agy 缺 Hooks 与第三方 Claude `statusLine` 执行 `doctor --fix --json`（场景 B）；全局 `config.jsonc` 损坏且无 undo 执行 `doctor --fix --json`（场景 C）
- **WHEN** 分别运行三次命令
- **THEN** 场景 A 零缓存写盘、零自定义命令执行且对外输出已脱敏；场景 B 逐项修复并二次运行零多余写盘、第三方 Claude 记 `skipped`；场景 C 保留损坏文件、对应项记 `failed` 且退出码 `1`
