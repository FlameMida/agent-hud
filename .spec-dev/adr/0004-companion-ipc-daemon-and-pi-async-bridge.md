# ADR-0004: 单用户按需共享伴生 IPC Daemon 与 Pi 进程内异步薄桥接

**Status**: Accepted (2026-12-07)

Pi 采用进程内 16ms 高频差分渲染模型（且在 `regular` 模式下若组件返回行 `visibleWidth > width` 会直接停机崩溃），无法像 Claude Code / Antigravity CLI 那样每轮阻塞派生短进程，又须避免引入永久常驻的全局后台服务。决定为 Pi 提供**单用户按需共享的伴生本地 IPC Daemon**（POSIX `0700`/`0600` Unix Domain Socket + `<96B` UID 短路径回退，Windows 使用 `Microsoft/go-winio` 当前用户 SID SDDL Named Pipe），通过启动文件锁收敛多窗口并发拉起，从监听起受空闲倒计时保护并在全部连接断开满默认 `15s` 后刷新账本、清理 Socket 并优雅退出；Pi 端则仅以零外部依赖的 TypeScript 薄桥接通过 `node:net` 异步交换 NDJSON，在同步 `Component.render(width)` 中严禁阻塞 I/O 并逐行经 `truncateToWidth(line, width, "")` 兜底，而 `claude`/`agy` 继续保持零 IPC 短进程直出并通过 Provider 级配额快照与 `daily-cost.json` 跨端共享数据。

被否方案：
- **每 Pi 会话独享一个伴生子进程 Daemon**：多开窗口时进程与内存线性增长，且同仓库窗口无法复用 Daemon 内 Git singleflight 与热内存状态。
- **Pi 同步派生 `agent-hud render` 短进程**：会阻塞 16ms 渲染循环造成输入/滚动卡顿。
- **永久常驻系统守护服务（launchd / systemd / Windows Service）**：违背“关窗即净、零常驻”原则并显著增加安装与权限负担。
- **让 `claude`/`agy` 短进程也借道伴生 Daemon IPC**：破坏 `#1` 零常驻承诺并增加热路径探测与版本耦合风险。
