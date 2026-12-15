# ADR-0009: 长驻进程数据域 SWR、计算提交解耦硬截止与 OS 身份验证自愈

**Status**: Accepted (2026-12-13)

*本 ADR 增补 [ADR-0004](0004-companion-ipc-daemon-and-pi-async-bridge.md)（伴生 Daemon IPC）、[ADR-0005](0005-codex-mcp-uitree-and-surgical-toml.md)（Codex MCP 1s 超时约束）与 [ADR-0006](0006-charm-v2-tui-optimistic-jsonc-and-session-snapshots.md)（乐观锁 JSONC 与会话快照），保留既有 `ADR-0004` 关窗零常驻与 `ADR-0003` 项目安全锁红线。*

实机运行暴露 Codex CLI 在慢 Git 仓库与并发轮询下频繁触发 1 秒硬超时（`Status line timed out`）、高 CPU 进程驻留与 0 字节 `.tmp-*` 堆积；同时缺少安全的自动恢复与版本漂移重启护栏。决定：

1. **长驻进程采用计算/提交解耦 + 按真实数据域隔离的 SWR**：MCP 入站层设有限工作池（≤2，满池即降级）与 220ms 内部竞争截止（保证响应生成 <= 250ms），工作协程仅读取数据域 SWR 缓存（Git 按 `repoRoot` 复用单飞、Workspace 按 `cwd`、SysMem 按 `"host"`、Transcript 按路径；冷首采兼容 `HOT_DAEMON_OK`，可选 `StatusCollector` 3 次真实失败 30s 熔断），仅未过期获胜请求提交帧/异步单写者快照/纯内存账本，被放弃请求彻底禁写；降级帧携带活动过期上限；退场以统一 500ms 有界预算（账本锁 <= 150ms）有序刷新退出。
2. **安全自愈坚持零误杀与作用域隔离**：
   - 伴生 Daemon 经 `hello.capabilities` 协商 `shutdown`（先发 `ok` ACK 再停服，严禁旧杀新，非可比版本默认不杀）；旧版 PID 回退须满足「旧协议明确 `invalid_request` + OS 连接对端真实身份认证（`LOCAL_PEERPID`/`SO_PEERCRED`/`GetNamedPipeServerProcessId`）+ 核验可执行文件与 `daemon` 子命令」四重校验，外层 `daemon-upgrade.lock` 与现有 `daemon-start.lock` 协调防死锁。
   - `AcquireFileLock` 与维护清扫器共享跨平台 3 态 PID+token 存活判定（`LockAlive | LockDead | LockUnknown`，`EPERM` 绝不误判为死锁）。
   - 全局配置经 `ValidateProfile` 写前校验与 `ErrConfigRecoveredFromUndo` 仅在全局 `config.jsonc` 损坏时回退同目录合法 `config.undo.jsonc`（工作区先剥离 `customSegments` 留告警再校验，永不串用全局 undo）；`DoctorService.Diagnose` 经 `RenderRequest.ReadOnly` 保证真只读零副作用。

被否方案：
- **继续在 MCP 同步 `Render` 内仅靠 `context.WithTimeout` 协作取消**：无法打断同步文件锁、配置重解析与慢外部命令，且超时后旧任务仍可能迟到写盘污染状态。
- **直接按未认证的 `pong.PID` 在任意超时/错误时发送终止信号**：存在 PID 复用或误杀同用户 `agent-hud mcp` / `config` / 他端点新版 Daemon 的严重安全风险。
