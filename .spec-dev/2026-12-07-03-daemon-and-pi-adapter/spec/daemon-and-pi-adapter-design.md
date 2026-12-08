# 伴生 IPC Daemon 与 Pi 原生适配（daemon-and-pi-adapter）设计

## 目标与成功标准

> 原始需求：见总路线图 [.spec-dev/roadmaps/2026-12-07-01-agent-hud.md](../../roadmaps/2026-12-07-01-agent-hud.md)（子项目 `#2 daemon-and-pi-adapter`）

在 `#1 core-and-subproc-hosts` 六边形 Go 渲染内核之上，新增跨平台单用户按需共享的伴生本地 IPC Daemon（POSIX Unix Domain Socket / Windows Named Pipe），并构建零外部运行依赖的 Pi 原生包与进程内 TypeScript 薄桥接扩展，打通 Pi 的 16ms 高频差分渲染与防超宽崩溃保护，同时保障多窗口、多会话及 `claude`/`agy`/`pi` 跨 Agent 并发安全与 Provider 级配额/日费用快照共享。

**成功标准**：
1. `agent-hud daemon` 以 `CGO_ENABLED=0` 静态单二进制支持 POSIX Unix Domain Socket（`0700` 目录 + `0600` Socket + macOS `<96B` `sun_path` 安全回退）与 Windows Named Pipe（`github.com/Microsoft/go-winio` + `FILE_PIPE_REJECT_REMOTE_CLIENTS` + 当前用户 SID SDDL）；多窗口并发拉起时通过启动锁收敛为单一实例，从启动即受空闲计时保护，全部连接断开后经可配空闲宽限期（默认 `15s`）自动刷新账本、清理自身 Socket 并以退出码 `0` 退出。
2. 多窗口、多会话、跨 Agent 并发下通过 `go test -race ./...` 无数据竞争：单 Daemon 有界并发服务多连接、TS 端单连接 latest-wins 合并防积压、共享 Git 探针按 `cwd` 执行 in-flight singleflight 去重、`config.jsonc` 变更（含全局 `customSegments`）热生效、`CostLedger` 按 `host:sessionID` 隔离且退出前 `Flush` 不丢费、Provider 级 5 分钟配额快照在同 Provider 宿主间互通且切换模型 Provider 时不串用。
3. 根目录 `package.json` 符合 Pi 原生包规范（`"pi": { "extensions": ["./adapters/pi/index.ts"], "skills": ["./skills"] }`、`"keywords": ["pi-package"]`、`files` 含 `adapters`、`peerDependencies` 声明 `@earendil-works/pi-*` 与 `@mariozechner/pi-*` 为 `"*"` 且 `optional: true`，零外部运行 `dependencies`）；`adapters/pi/` 薄 TS 扩展默认以 `ctx.ui.setFooter` 替换原生底栏（支持 `/agent-hud` 切换 `footer`/`below`/`above`/`off`/`status`/`reload`），同步 `Component.render(width)` 零阻塞 I/O 且逐行经 `truncateToWidth(line, width, "")` 强制限宽，永不触发 Pi `visibleWidth > width` 停机崩溃。
4. `agent-hud render/preview/doctor/wire/unwire` 完整支持 `--host pi`：`wire/unwire --host pi` 在文件锁与 `0600`/软链保护下幂等增删 `${PI_CODING_AGENT_DIR:-~/.pi/agent}/settings.json` 的 `packages` 条目并完整保留其他已装包（含字符串与对象条目）；`doctor --host pi|all` 只读探测三宿主绑定、逐宿主冒烟渲染与 Daemon 健康度（绝不主动拉起 Daemon）。

## 非目标

- **不包含 Codex CLI MCP 状态栏服务与 `UiTree` 发射器**：归属 `#3 codex-mcp-adapter`。
- **不包含全屏 Bubble Tea / Huh v2 TUI 配置器与溢出弹窗**：归属 `#4 tui-configurator`。
- **不改变 `claude` / `agy` 短进程零驻留渲染路径**：`claude` 与 `agy` 的 `agent-hud render` 不拨号也不拉起伴生 Daemon，继续严格遵循 `#1` 画完即退契约，仅通过本地快照与账本文件与 Daemon/Pi 跨端共享数据。
- **不在 Pi 启动或渲染热路径自动联网下载二进制**：二进制仍按 `#1` 双通道策略（`optionalDependencies` / `scripts/ensure-binary.{sh,ps1}` / `/hud` Skill）落地，缺失二进制时 Pi 扩展仅显示非阻塞离线引导提示。
- **不暴露本期无调用方的 `snapshot` IPC 命令**：Pi 全量经 `render` 读写配额与费用，避免引入未使用的公开协议面。
- **不可接受的结果**：在同步 `Component.render(width)` 中执行文件/网络/子进程阻塞调用；向 Pi 返回任何 `visibleWidth(line) > width` 的行导致 Pi 崩溃；订阅 Pi 的 `mcp_servers_change` 事件劫持 MCP 连接权；将 `authorization`/`cookie` 等非白名单 Provider 响应头缓存或经 IPC 发送；关闭全部 Pi 窗口后 Daemon 永久常驻或残留无法自愈的僵尸 Socket；多窗口同时启动拉起多个长期 Daemon 进程；`wire/unwire --host pi` 覆盖或删除用户其他已装 Pi 包（含对象形式条目）；或在 `internal/domain`、`internal/app` 违反 `ADR-0001` 架构边界。

## 关键决策

- **单用户按需共享伴生 Daemon 与零常驻退场**：采用单用户按需共享 1 个本地伴生 Daemon（多 Pi 窗口复用同一用户级端点；启动监听即开启空闲倒计时，连接数为 `0` 且无在途请求达空闲宽限期默认 `15s` 自动退出并清理自身 Socket；`--idle-timeout <= 0` 作为非法参数返回退出码 `2` 拒绝永久常驻） —— **来源：用户明确决定（`0` 连接倒计时与非法超时校验为代理安全选择）**，详见 [ADR-0004](../../adr/0004-companion-ipc-daemon-and-pi-async-bridge.md)。
- **多窗口、多会话、跨 Agent 并发架构**：
  - 启动竞态：Daemon 启动前获取 `<cacheDir>/daemon-start.lock` 文件锁并探测现有端点（`150ms` 超时）；若已有存活 Daemon 则释放锁直接退出 `0`，若为残留僵尸 POSIX Socket 则在锁内安全删除后重建监听。
  - 请求并发：Daemon 为每条连接独立协程读取 NDJSON，经全局有界信号量（`max(8, NumCPU*2)`）调用无状态 `app.RenderService.Render`，单连接写回加互斥锁防帧交错；`git.Collector` 按 `cwd` 执行 in-flight singleflight 去重，防止多窗口同仓并发重复派生 `git` 子进程；通过新增出站端口 `port.CustomSegmentRunner` 由 `RenderService` 按次仅对当前活跃 `custom:<id>` 段执行已加载全局 `Profile.CustomSegments`（实时热感知 `config.jsonc` 变更且保持 `internal/app` 零依赖 `internal/adapter`，工作区 `.agent-hud.jsonc` 命令继续被合并守卫剥离）。
  - 跨 Agent 账本并发与防膨胀：`CostLedger` 按 `<host>:<sessionID>` 命名空间隔离会话键（空 `sessionID` 回退 `<host>:_anonymous`），单日独立会话键上限 `512`（超出折叠进 `_overflow`），保持 `14` 天滚动裁剪，并在 Daemon 空闲或信号退出前调用 `Flush(now)` 在文件锁下强制合并落盘 30s 节流窗内的内存增量。
  —— **来源：用户明确要求并发安全 + 代理架构选择**。
- **Provider 级配额快照共享与严格隔离边界**：新增纯领域函数 `hud.CanonicalProvider(hostID, explicitProvider, modelID)`：
  - `hostID == "agy"` 恒返回 `""`（走独立宿主文件 `quota-snapshot-agy.json`，不与其他宿主串扰）；
  - `hostID == "claude"` 恒返回 `"anthropic"`；
  - 其他宿主（如 `pi`）若提供 `explicitProvider`，严格规范化为小写清洗后的 Provider 名（如 `anthropic`、`openai`、`openai-codex`、`google`、`openrouter`、`amazon-bedrock`，不把第三方云代理/网关强行并入 `anthropic`）；仅当 `explicitProvider` 为空且 `modelID` 以 `claude-` 开头时推导为 `"anthropic"`。
  - **写路径**：本次渲染含新鲜配额且 `prov != ""` 时写入 `provider-<prov>`（`claude` 同时兼容双写 `claude` 保留 `#1` 文件契约，`pi` 已知 `prov` 时不写 `pi` 宿主文件）；`prov == ""` 时写入 `hostID`。
  - **读路径**：本次渲染无配额且 `quota` 段激活时，若 `prov != ""` **仅读取** `provider-<prov>`（仅 `hostID == "claude"` 保留对旧 `claude` 键回退以兼容 `#1` 测试，`pi` 绝不回退 `hostID` 以防切模型 Provider 后串用旧配额）；若 `prov == ""` 读取 `hostID`。
  —— **来源：用户明确决定（精确映射表与严格隔离读路径为代理选择）**。
- **Pi 端 UI 挂载、命令与防崩溃契约**：默认通过 `ctx.ui.setFooter((tui, theme, footerData) => Component)` 替换 Pi 内置底栏（监听 `footerData.onBranchChange` 并对 `footerData.getExtensionStatuses()` 做单行拼接、去换行、限宽透传）；注册 `/agent-hud [footer|below|above|off|status|reload]` 命令支持切换至 `setWidget(..., { placement: "belowEditor" | "aboveEditor" })`（同时恢复内置底栏）或关闭（`off` 立即断开与 Daemon 的 IPC 连接，释放活跃连接计数）；非 TUI 模式（`ctx.mode !== "tui"`）直接跳过不挂 UI、不拉起 Daemon。同步 `Component.render(width)` 严格零阻塞 I/O 且逐行调用 `@mariozechner/pi-tui` 的 `truncateToWidth(line, width, "")`（Pi 1.8.0 已双生态别名映射 `@mariozechner/pi-tui` 与 `@earendil-works/pi-tui`）；宽度变化仅触发异步防抖重绘并经 `tui.requestRender()` 刷新 —— **来源：用户明确决定 + Pi 1.8.0 一手源码核实**。
- **Pi 响应头白名单解析、切模型清缓存与只读 MCP 采集**：
  - TS `adapters/pi/state.ts` 在 `after_provider_response` 中仅按白名单（`anthropic-ratelimit-*`、`x-codex-*`、`x-ratelimit-*`、`retry-after`，不区分大小写）提取响应头并记录 `rate_limit_status`，其余敏感头立即丢弃；在 `model_select`（模型或 Provider 变更）与 `session_start` 时立即清空内存缓存的 `rate_limit_headers` 与 `rate_limit_status`。
  - Go `host/pi` 按响应头家族优先级确定性解析（不使用数值大小启发式）：① Anthropic 统一窗口头（`anthropic-ratelimit-unified-{5h,7d}-utilization` 严格按 `0..1` 比例 × `100`）；② Codex 窗口头（`x-codex-{primary,secondary}-used-percent` 严格按 `0..100` 百分数）；③ 仅前两者无命中时解析通用 `x-ratelimit-{limit,remaining}-{requests,tokens}` / Anthropic 旧请求与 Token 限额头；④ `retry-after`（秒数或 HTTP-date）补充缺失重置时间，且仅在 `status == 429` 且无其他桶时合成 `100%` `limit` 桶。
  - MCP 采集：严禁订阅 `mcp_servers_change`；仅在 `session_start`/`turn_start`/`agent_start` 安全只读调用 `pi.getMcpServers?.().length` 上报 `mcp.server_count`，且 `RenderService.mergeCollectorResult` 保留宿主已上报的非零 `MCP.ServerCount` 不被工作区 `.mcp.json` 覆盖 —— **来源：Pi 1.8.0 契约约束 + 代理选择**。
- **Pi 双通道绑定与对象条目保留**：支持原生 `pi install` 与 `agent-hud wire/unwire --host pi [--package-dir <path>]`。`pi_settings.go` 将 `${PI_CODING_AGENT_DIR:-~/.pi/agent}/settings.json` 的 `packages` 按 `[]json.RawMessage` 解析以原样保留所有字符串与对象形式第三方包；相对本地路径在写入前先基于调用方 `cwd` 转为绝对路径；识别 `agent-hud` 条目按三层匹配（包名/URL/目录尾名 -> 目标目录 `package.json` 的 `"name": "agent-hud"` + `pi.extensions` -> `${DataDir}/backups/pi-wire.json` 已绑记录），保证任意目录名 `wire` 后无参 `unwire` 与 `doctor` 均可精确识别 —— **来源：用户明确决定 + Pi 1.8.0 `docs/packages.md` 核实**。
- **公开 CLI 与 IPC 契约**：
  1. `agent-hud daemon [--socket <path>] [--idle-timeout <duration>]`：默认 `15s`（可由 `AGENT_HUD_DAEMON_IDLE_TIMEOUT` 覆盖）；非法参数或 `--idle-timeout <= 0` 返回退出码 `2`；监听错误返回 `1`；正常退场或同端点已有存活实例返回 `0`。
  2. `agent-hud render --host <claude|agy|pi>` / `preview --host <claude|agy|pi>` / `wire --host <claude|agy|pi> [--package-dir <path>] [--replace]` / `unwire --host <claude|agy|pi>`。
  3. `agent-hud doctor [--host <claude|agy|pi|all>] [--json]`：`all` 检查三宿主并逐一执行冒烟渲染；只读 `ping` 探测 Daemon（`150ms` 超时，永不主动拉起）；Daemon 未运行、残留僵尸 Socket 或版本不一致记入 `report.daemon` 诊断告警而不阻断 `report.OK`（`ConfigValid` 或任一目标宿主冒烟失败返回退出码 `1`）。
  4. **跨平台确定性默认端点公式（Go 与 TS 逐字节一致）**：
     - 若 `AGENT_HUD_SOCKET` 非空则直接使用；
     - `cacheDir` 均按 `XDG_CACHE_HOME/agent-hud` > Windows `%LOCALAPPDATA%\agent-hud\cache` > `<HOME|USERPROFILE>/.cache/agent-hud` 计算并清洗尾随分隔符，取 UTF-8 字节的 SHA-256 小写十六进制；
     - Windows：`\\.\pipe\agent-hud-<sha256[:12]>`；
     - POSIX：首选 `${XDG_RUNTIME_DIR}/agent-hud/daemon.sock`（若 `XDG_RUNTIME_DIR` 非空），否则 `${cacheDir}/daemon.sock`；若 UTF-8 长度 `>= 96` 字节，回退 `/tmp/ahud-<uid>/d-<sha256[:8]>.sock`（`0700` 目录且校验 UID 属主）。
  5. **NDJSON IPC 协议（`\n` 结尾 UTF-8 JSON，单行上限 `1 MiB`）**：
     - `hello` -> `hello_ok`：`{"id":"1","type":"hello","protocol":1,"host":"pi","sessionId":"...","clientPid":123}` -> `{"id":"1","type":"hello_ok","protocol":1,"version":"...","pid":456,"capabilities":["render","ping"]}`
     - `render` -> `render_result`：`{"id":"2","type":"render","host":"pi","sessionId":"...","width":120,"cwd":"/repo","configPath":"","env":{...},"payload":{...}}` -> `{"id":"2","type":"render_result","ok":true,"lines":["..."],"width":120,"elapsedMs":4}`
     - `ping` -> `pong`：`{"id":"3","type":"ping"}` -> `{"id":"3","type":"pong","version":"...","pid":456,"activeConnections":2,"uptimeSec":42}`
     - 错误响应：`{"id":"<reqId>","type":"error","code":"invalid_request|unsupported_protocol|payload_too_large","message":"..."}`（不崩溃 Daemon、不波及其他连接）。

## 方案设计

### 1. 六边形分层变更全景

```text
agent-hud/
├── internal/
│   ├── domain/hud/
│   │   ├── state.go                          # ModelInfo 增加 Provider 字段
│   │   └── provider.go                       # 纯函数 CanonicalProvider(hostID, provider, modelID)
│   ├── port/
│   │   ├── inbound.go                        # DoctorReport 增加 DaemonCheck；WireOptions 增加 PackageDir/CWD
│   │   └── outbound.go                       # LedgerStore 增加 Flush(now)；新增 CustomSegmentRunner、DaemonProber
│   ├── app/
│   │   ├── render_service.go                 # Provider 作用域配额、host:sessionID 账本键、CustomSegmentRunner 动态执行、保留宿主权威 MCP 计数
│   │   ├── preview_service.go                # 新增 pi 预览样例
│   │   ├── doctor_service.go                 # all=[claude,agy,pi] 逐一冒烟渲染 + 只读 DaemonProber
│   │   └── wire_service.go                   # 支持 host=pi 透传 WireOptions
│   └── adapter/
│       ├── inbound/
│       │   ├── cli/root.go                   # 注册 daemon 子命令、host/pi 归一化器、CustomSegmentRunner 与 DaemonProber
│       │   └── daemon/
│       │       ├── server.go                 # 单例启动锁、0连接即启空闲倒计时、有界渲染信号量、连接写锁与优雅退场
│       │       ├── protocol.go               # NDJSON 编解码（1 MiB 限长）、hello/render/ping/error 分发
│       │       ├── transport_unix.go         # Unix Domain Socket 监听/拨号（0700 目录 + 0600 权限 + UID 属主校验）
│       │       └── transport_windows.go      # Microsoft/go-winio Named Pipe 监听/拨号（当前用户 SID SDDL）
│       └── outbound/
│           ├── host/pi/
│           │   └── normalizer.go             # Pi payload 归一化 + 按家族白名单响应头配额解析
│           ├── collector/
│           │   ├── git/collector.go          # 按 cwd 的 in-flight singleflight 去重
│           │   └── custom/collector.go       # 实现 port.CustomSegmentRunner（按次仅跑活跃全局 custom:<id>）
│           └── storage/
│               ├── paths/socket.go           # 跨平台确定性端点公式（含 POSIX <96B UID 短路径回退）
│               ├── cache/ledger.go           # host:sessionID 隔离、单日 512 会话防膨胀折叠、Flush(now)
│               └── settings/
│                   ├── json_settings.go      # claude/agy statusLine 绑定（保持原契约）
│                   └── pi_settings.go        # ${PI_CODING_AGENT_DIR:-~/.pi/agent}/settings.json packages 幂等增删
├── adapters/
│   └── pi/
│       ├── index.ts                          # Pi 扩展入口（setFooter 默认、/agent-hud 槽位切换与 off 断连、truncateToWidth 兜底）
│       ├── client.ts                         # node:net NDJSON 异步客户端、detach 自动拉起、latest-wins 合并与退避重连
│       ├── state.ts                          # 纯内存会话态/吞吐率/有界工具队列、白名单响应头过滤与切模型清缓存
│       ├── binary.ts                         # 零网络二进制定位（AGENT_HUD_BIN -> optionalDeps -> 稳定数据目录 -> PATH）
│       └── __tests__/                        # node --test 单元测试 + 真实 Go Daemon 跨语言 IPC 端到端集成测试
├── package.json                              # 声明 pi manifest、pi-package keyword、files:["adapters",...] 与可选双生态 peerDependencies
└── skills/hud/SKILL.md                       # 补充 Pi 安装/wire/doctor/daemon 与 /agent-hud 命令说明
```

### 2. Pi 高频差分渲染与并发防积压数据流

1. Pi 事件（`session_start`、`agent_start/end/settled`、`turn_start/end`、`message_start/update/end`、`tool_execution_start/end`、`model_select`、`thinking_level_select`、`ui_prompt_start/end`、`after_provider_response`、`footerData.onBranchChange`）仅 `O(1)` 更新内存态 `PiSessionState`（`model_select` 变更时立刻清空旧响应头缓存）。
2. 状态更新按 `16ms`（普通事件/宽度变更）或 `150ms`（流式 `message_update`）防抖调度；单客户端同时最多保留 **1 个在途 `render` 请求**，期间新变更仅置 `dirty = true`，响应返回后立即发出最新帧（latest-wins）。
3. 伴生 Daemon 在全局有界信号量下执行无状态 `RenderService.Render`（`pi.Normalizer -> 前置窄屏裁剪 -> 并发 Collector（Git 带 singleflight + 2s 缓存、CustomSegmentRunner 热读全局配置）-> Provider 配额快照 & 账本 -> LayoutIR -> AnsiEmitter`），按行返回 `lines: string[]`。
4. TS 客户端替换 `cachedLines` 并调用 `tui.requestRender()`；Pi 同步调用 `Component.render(width)` 时零阻塞返回 `cachedLines.map(l => truncateToWidth(l, width, ""))`（`footer` 模式下若存在其他扩展 `setStatus` 再附单行清洗截断后的状态行）。

## ADDED Requirements

### Requirement: 伴生 Daemon 单例启动锁、僵尸清理与关窗空闲自退

`agent-hud daemon` SHALL 在跨平台本地 IPC 端点（POSIX `0700`/`0600` + `<96B` UID 短路径回退；Windows Named Pipe 当前用户 SID SDDL 且拒绝远端连接）上通过启动锁收敛多窗口并发拉起为单一进程，自动清理失效僵尸 Socket，拒绝 `--idle-timeout <= 0`，并在无活跃连接持续满空闲宽限期后刷新账本、清理自身 Socket 并以退出码 `0` 退出。

#### Scenario: 5 个并发启动请求收敛为单一 Daemon 实例
- **GIVEN** 目标 Socket 路径尚不存在
- **WHEN** 同一时刻并发启动 5 个 `agent-hud daemon --socket <path> --idle-timeout 200ms` 进程
- **THEN** 仅有 1 个进程成为活跃监听者响应 `ping`/`render`，其余 4 个进程探测到活跃实例后立即以退出码 `0` 退出，不报错也不破坏活跃 Socket

#### Scenario: 清理残留僵尸 Socket 并拒绝零或负空闲超时
- **GIVEN** 目标 POSIX Socket 文件存在于磁盘但无进程监听（模拟 `SIGKILL` 遗留）
- **WHEN** 先执行 `agent-hud daemon --socket <path> --idle-timeout 0`，再以 `--idle-timeout 200ms` 正常启动
- **THEN** `--idle-timeout 0` 以退出码 `2` 拒绝启动且不破坏文件；正常启动时在启动锁内检测到 `ECONNREFUSED` 后删除僵尸 Socket 并成功监听响应 `hello`/`ping`

#### Scenario: 无连接启动超时退场与末连接断开后优雅退出落盘
- **GIVEN** Daemon A 以 `--idle-timeout 150ms` 启动且无任何客户端连接；Daemon B 以 `--idle-timeout 150ms` 运行并先后建立连接 1 与连接 2（连接 2 上报新费用位于 30s 节流窗内）
- **WHEN** Daemon A 等待超过 `150ms`；Daemon B 先关闭连接 1、等待 `250ms` 后再关闭连接 2
- **THEN** Daemon A 在约 `150ms` 后以退出码 `0` 自动退出并清理 Socket；Daemon B 在连接 1 断开后继续服务连接 2，在连接 2 断开约 `150ms` 后退出 `0`、清理 Socket 且未落盘的节流费用增量已写入 `daily-cost.json`

#### Scenario: 超长 POSIX 路径下 Go 与 TypeScript 计算出一致短路径并跨语言互通
- **GIVEN** `XDG_CACHE_HOME` 指向超过 `100` 字节的深层目录且 `XDG_RUNTIME_DIR` 未设置
- **WHEN** Node 端 `adapters/pi/client.ts` 不传 `--socket` 自动拉起真实 Go `agent-hud daemon` 并发起 `hello` + `render`
- **THEN** Go 与 TS 计算出逐字节一致且 `< 96` 字节的 `/tmp/ahud-<uid>/d-<sha256[:8]>.sock`（`0700` 目录），跨语言 IPC 握手与渲染成功

### Requirement: 多窗口、多会话、跨 Agent 并发渲染与热配置隔离

伴生 Daemon SHALL 并发服务多个宿主会话连接，隔离各会话上下文与畸形消息故障，对同仓库并发 Git 探针执行 in-flight 去重，并在不重启的情况下热感知全局 `config.jsonc` 变更（含 `customSegments`）同时拦截工作区可执行命令。

#### Scenario: 多会话并发渲染互不串态且畸形或超长帧不影响其他连接
- **GIVEN** 1 个伴生 Daemon 同时连接 4 个不同工作区与 `sessionId` 的客户端
- **WHEN** 4 个客户端并发发送 `render` 请求，同时第 5 个客户端发送非法 JSON 行与超过 `1 MiB` 的超长行
- **THEN** 前 4 个客户端各自收到匹配自身 `id`、模型、目录与列宽预算的 `render_result` 且互不串态；第 5 个客户端收到 `error` 响应或被断连保护，Daemon 保持存活且 `go test -race` 零数据竞争

#### Scenario: 同仓库多窗口并发复用单次 Git 探测且热感知全局配置与拦截项目命令
- **GIVEN** 3 个 Pi 连接指向同一 Git 仓库且 Git 缓存过期
- **WHEN** 3 个连接同时发起 `render`；随后修改全局 `config.jsonc` 切换 `preset: "minimal"` 并启用全局 `customSegments`，同时在仓库写入含 `customSegments` 的 `.agent-hud.jsonc`，再次发起 `render`
- **THEN** 首轮并发渲染仅派生 1 次 `git status` 子进程；次轮无需重启 Daemon 即生效 `minimal` 与全局自定义段，且工作区 `.agent-hud.jsonc` 中的可执行命令被拦截不执行

### Requirement: Pi 状态归一化与按家族白名单响应头配额解析

`internal/adapter/outbound/host/pi` SHALL 将 Pi 会话负载与白名单响应头按家族确定性归一化为 `CanonicalState`（Anthropic 统一头 `0..1`、Codex 头 `0..100`、通用 `x-ratelimit-*` 剩余比推算、`429` + `retry-after` 合成限流桶），并在缺失或畸形字段下安全降级。

#### Scenario: 准确区分 Anthropic 0..1 比例头与 Codex 0..100 百分数头及 429 Retry-After
- **GIVEN** 负载 A 含 `anthropic-ratelimit-unified-5h-utilization: "1"`（比例 `1.0`）；负载 B 含 `x-codex-primary-used-percent: "1"`（百分数 `1%`）；负载 C 仅含 `rate_limit_status: 429` 与 `retry-after: "120"`
- **WHEN** 分别经 `host/pi.Normalizer` 归一化
- **THEN** 负载 A 产出 `5h` 已用 `100%`、负载 B 产出 `5h` 已用 `1%`、负载 C 产出 `limit` 已用 `100%` 且 `ResetInSec == 120`；若 `rate_limit_status: 200` 且仅含 `retry-after`，不伪造 `100%` 限流桶

#### Scenario: TS 响应头白名单过滤严禁敏感头进入 IPC 且切模型立即清缓存
- **GIVEN** Pi `after_provider_response` 事件含 `authorization`、`set-cookie`、`x-api-key` 与 `anthropic-ratelimit-unified-5h-utilization: "0.75"`
- **WHEN** TS `PiSessionState` 处理该响应并构造负载，随后触发 `model_select` 将模型从 `anthropic/claude-sonnet-4` 切至 `openai/gpt-5`
- **THEN** 首次负载仅含 `anthropic-ratelimit-unified-5h-utilization`（三个敏感头被丢弃）；`model_select` 后立即清空缓存，切换后的负载不再携带旧 Anthropic 响应头

### Requirement: Pi 零依赖薄扩展、默认 Footer 槽位切换与防超宽崩溃保护

Pi 扩展（`adapters/pi/index.ts`）SHALL 仅依赖 Node 内置模块与宿主映射的 `@mariozechner/pi-tui`，默认以 `ctx.ui.setFooter` 替换原生底栏，支持 `/agent-hud` 切换槽位与断开连接，严禁订阅 `mcp_servers_change`，在同步 `render(width)` 中零阻塞 I/O 并逐行经 `truncateToWidth(line, width, "")` 强制限宽。

#### Scenario: 骤窄缩放下同步渲染永不溢出 width 且透传第三方 setStatus
- **GIVEN** Pi HUD 缓存了 `120` 列宽屏多行渲染结果（含中文、ANSI 颜色码），且其他扩展通过 `setStatus` 注册了状态文本
- **WHEN** 终端骤缩至 `40` 列、`10` 列与 `1` 列并同步调用 `component.render(width)`（Daemon 新宽度结果尚未返回）
- **THEN** `render(width)` 零阻塞立即返回，每一行（含透传扩展状态行）经 `visibleWidth(line)` 测量均 `<= width`，随后新宽度异步结果到达时经 `tui.requestRender()` 刷新

#### Scenario: `/agent-hud` 槽位切换、`off` 立即断连与非 TUI 模式静默跳过
- **GIVEN** TUI 会话与 `mode = "print"` 会话分别加载 `adapters/pi/index.ts`
- **WHEN** TUI 会话依次执行 `/agent-hud below`、`/agent-hud above`、`/agent-hud off`、`/agent-hud footer`
- **THEN** TUI 会话对应切换 `belowEditor`/`aboveEditor` Widget（恢复内置底栏）、`off` 立即关闭 IPC Socket 释放 Daemon 连接并恢复内置底栏、`footer` 重连并恢复 `setFooter`；`print` 模式既不注册 UI 也不拉起 Daemon，且全流程不订阅 `mcp_servers_change`

#### Scenario: 二进制缺失或 Daemon 异常断开时优雅离线降级与受控重连
- **GIVEN** 本机无 `agent-hud` 二进制（用例 A），或运行中 Daemon 被外部杀死（用例 B）
- **WHEN** Pi 触发会话与工具事件
- **THEN** 用例 A 不联网下载、不抛异常，仅输出经 `truncateToWidth` 限宽的单行离线引导提示；用例 B 经退避重拉 Daemon 并恢复渲染且不产生 fork 风暴

### Requirement: Pi 原生包清单与双生态 peerDependencies 兼容

根目录 `package.json` SHALL 声明 Pi 原生包清单（`pi.extensions`、`pi.skills`、`keywords: ["pi-package"]`、`files` 含 `adapters`），将 `@earendil-works/pi-*` 与 `@mariozechner/pi-*` 声明为可选 `peerDependencies: "*"`，且 `dependencies` 为空。

#### Scenario: 校验 Pi 包清单零宿主运行依赖告警
- **GIVEN** 根目录 `package.json` 与 `adapters/pi/index.ts`
- **WHEN** 按 Pi 1.8.0 `resource-loader` 规则检查依赖与清单路径
- **THEN** `dependencies` 不含任何宿主提供包、`peerDependencies` 与 `peerDependenciesMeta` 覆盖双生态包、`files` 包含 `adapters`、`pi.extensions` 指向 `./adapters/pi/index.ts` 且 `pi.skills` 指向 `./skills`

## MODIFIED Requirements

### Requirement: 跨端配额快照共享与日费用账本并发安全（扩展自 #1「可见模块前置裁剪与增量缓存复用」）

`agent-hud` SHALL 按 `CanonicalProvider` 作用域跨宿主共享 5 分钟内新鲜配额快照并在已知 Provider 未命中时绝不跨 Provider 回退，同时在 `daily-cost.json` 中按 `host:sessionID` 隔离、单日 `512` 会话折叠上限与 `Flush` 保障多进程并发安全。

#### Scenario: Claude Code 与 Pi 互通 Anthropic 快照，切至 OpenAI 或云代理不串用
- **GIVEN** `claude` 刚写入 `5h = 62%` 配额快照
- **WHEN** Pi 依次以 `{ provider: "anthropic", id: "claude-sonnet-4" }`、`{ provider: "openai", id: "gpt-5" }` 与 `{ provider: "openrouter", id: "anthropic/claude-sonnet-4" }` 在无响应头状态下渲染
- **THEN** 仅 `provider: "anthropic"` 命中 `provider-anthropic` 渲染 `62%`；`openai` 与 `openrouter` 均不回退 `provider-anthropic` 或 `pi` 宿主键，干净省略 `quota` 段

#### Scenario: 并发短进程 claude/agy 与长驻 Daemon Pi 共写账本无覆盖与膨胀
- **GIVEN** 短进程 `claude`/`agy` 与伴生 Daemon 服务的 `pi` 会话并发上报相同原始 `sessionId = "s1"` 的费用，并额外注入 `600` 个不同会话键
- **WHEN** 并发写入并在 Daemon 退出前执行 `Flush`
- **THEN** `daily-cost.json` 以 `claude:s1`、`agy:s1`、`pi:s1` 独立累计互不覆盖，`Today` 等于总和，且单日独立键数受 `512` 上限约束（超出折叠进 `_overflow`）并保持 14 天清理

### Requirement: 三宿主原生插件兼容、绑定恢复与只读诊断（扩展自 #1「双端原生插件兼容、校验落地与宿主安全绑定恢复」）

`agent-hud` SHALL 在保留 `claude`/`agy` 既有绑定契约的前提下，新增 `wire`/`unwire --host pi` 幂等管理 Pi `settings.json` 的 `packages` 数组（原样保留第三方字符串与对象条目、绝对化相对路径并支持非标准目录名识别），并使 `preview` 与 `doctor` 覆盖 `pi` 及只读 Daemon 状态检测。

#### Scenario: wire/unwire --host pi 保留第三方对象包并支持自定义目录名与相对路径
- **GIVEN** `${PI_CODING_AGENT_DIR}/settings.json`（权限 `0600`）包含 `"packages": ["npm:pi-mcp-adapter", {"source": "npm:pi-shannon-statusline", "skills": []}]`；存在本地检出目录 `./my-custom-checkout`（内含 `"name": "agent-hud"` 的 `package.json`）
- **WHEN** 连续两次执行 `agent-hud wire --host pi --package-dir ./my-custom-checkout`，再执行无参 `agent-hud unwire --host pi`
- **THEN** `wire` 将相对路径转为绝对路径后仅幂等追加 1 条，原有字符串与对象形式第三方包逐字节保留且权限保持 `0600`；`unwire` 即使不传 `--package-dir`（或目录已被删除）仍准确移除该条目且保留其余包与配置键

#### Scenario: preview --host pi 与 doctor --host all 逐宿主冒烟且只读探测 Daemon
- **GIVEN** 当前无伴生 Daemon 运行
- **WHEN** 执行 `agent-hud preview --host pi --width 80` 与 `agent-hud doctor --host all --json`
- **THEN** `preview` 产出可见列宽均 `<= 80` 的消毒 ANSI 预览；`doctor` 报告含 `claude`/`agy`/`pi` 三项且全部通过冒烟渲染、`daemon.running == false`、退出码 `0` 且磁盘无新增 Socket 或残留 Daemon 进程
