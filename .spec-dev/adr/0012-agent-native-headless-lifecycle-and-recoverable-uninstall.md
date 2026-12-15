# ADR-0012: 无头 `--json` 生命周期引擎、单源受管 Skill 三态同步与两阶段日志化可恢复卸载

**Status**: Accepted (2026-12-15)

*本 ADR 增补 [ADR-0006](0006-charm-v2-tui-optimistic-jsonc-and-session-snapshots.md)（独立终端 TUI 与乐观锁 JSONC）、[ADR-0007](0007-root-embedded-pi-package-and-staged-upgrade.md)（根包单源内嵌 Pi 资产）、[ADR-0008](0008-lightweight-hook-sidecar-and-three-state-ownership.md)（三态归属、原始备份与脱敏分级）及 [ADR-0009](0009-domain-swr-decoupled-mcp-deadline-and-verified-self-heal.md)（OS 对端校验 Daemon 关停与安全自愈），保留既有六边形依赖边界、`CGO_ENABLED=0` 静态单二进制、非 TTY TUI 退出码 `2`、既有 `unwire` 第三方退出码 `3` 与普通升级/`doctor --fix` 的严格版本仲裁红线。*

将 `agent-hud` 的初始化、配置、诊断与卸载整合入四端 Agent（Claude Code、Agy CLI、Codex CLI、Pi）时，若直接改造原 TTY 交互命令、仅靠插件市场分发或沿用无日志/无完整退出证明的卸载逻辑，会破坏既有非 TTY 脚本契约、使独立二进制用户缺失 `/agent-hud` 入口，并在第三方接管主槽位、XDG 目录重合、Daemon 正在刷盘或半途出错时造成数据损坏或残留孤儿 Hooks/MCP。决定：

1. **新增无头 `--json` 生命周期引擎与独立 TUI 共存**：新增 `init --detect/--apply`、`config inspect/apply/themes/preview`、`uninstall --plan/--apply`（延续 `sync --json` 预扫描错误信封，但采用逐命令退出码决策表保留 `doctor`/`sync` 既有退出码）；外部输出在最终序列化边界统一经递归展示投影脱敏（路径用 `RedactPathSensitive`，文本与嵌套配置自由串用 `RedactText`，内部磁盘操作始终使用未脱敏真实值）。`init --apply` 默认原子安装当前独立二进制至 `<DataDir>/bin/agent-hud[.exe]` 并只读输出对应 Shell `PATH` 指引（永不改写 shell rc）；完整保留独立终端 `agent-hud setup` / `agent-hud config`（Bubble Tea v2）及非 TTY 退出码 `2` 契约。
2. **单源内嵌 `SKILL.md` 锁序受控三态同步与 Pi 零外部依赖 `commands.ts`**：四端统一 `/agent-hud <init|config|doctor|uninstall|sync>`；`init`/`wire` 将根包 `pi_embed.go` 已内嵌的唯一 `skills/agent-hud/SKILL.md` 同步至已绑定 Claude/Agy/Codex 用户 `skills/agent-hud/` 目录，在统一宿主锁序（主配置锁 → Agy Hooks 锁 → Skill 锁 → `wire-state/<host>.lock`）下分离持久化归属、偏好（`skillOptOut`）与最近错误状态（未登记既有文件与 symlink 一律判 `foreign_preserved` 不覆写也不删，升级失败保留既有 `skillManaged` 归属）；同步补齐 Pi 原始包源快照（`piWireRecord` 记录变更类型与原始 `packages[]` 项）以兑现受控恢复；Pi 将原生 `ctx.ui` 生命周期菜单拆入 `adapters/pi/commands.ts` 同步纳入 `pi_embed.go` 与违禁词门禁，任意对话取消均零写盘，配置冲突禁自动重试提交，卸载全程加独占 `uninstalling` 状态门禁阻断重连/重载。
3. **独立 `UnwireForUninstall`、完整退出证明 Daemon 关停与两阶段日志化可恢复卸载**：
   - 保留 `HostSettingsStore.Unwire` 主槽位第三方返 `ErrForeignStatusLine` 契约；卸载经 `port.UninstallHostStore.UnwireForUninstall` 在第三方主槽位及 Codex `tui_extensions_statusline` 原样保留前提下精准剥离自有 Hooks/MCP/受管 Skill，并保留未消费的备份字段。
   - **版本仲裁例外严格限定于显式卸载**（`DaemonShutdownController.Shutdown`），普通升级与 `doctor --fix` 继续沿用 `ADR-0009` 的 `ShutdownIfOutdated`；伴生 Daemon 增加 `<CacheDir>/daemon-live.lock` 覆盖 `Listen()` 至 `RunShutdownCoordinator` + `cleanupSock()` 结束全周期，`Shutdown(ctx)` 显式区分 `not_running` / `shutdown` / `removed_stale_socket` / `failed`（含 Windows 旧版 v1 无法校验 `argv` 时的 fail-closed 失败），仅前三者放行 Phase B。
   - 卸载受 `<DataDir>/uninstall.lock` 互斥与 `<DataDir>/uninstall-journal.json`（含 `in_progress` 检查点与原始不可变请求）保护；跨宿主依赖预检基于独立只读 `HostDependencySnapshot`（而非健康指标 `Wired`），Phase A 任一步失败或 Phase B 任一步硬失败/日志落盘失败均立即中止后续不可逆步骤；Phase B 仅按有限精确白名单清理受管文件并校验 `ConfigDir`/`CacheDir`/`DataDir` 重合/包含关系，托管二进制放最后一步（仅对确认的 Windows 正在运行二进制占用返回 `manual_required`，普通 I/O 权限错保留失败状态与日志）。

被否方案：
- **直接将 `agent-hud setup`/`config` 改为无头模式或移除独立 TUI**：破坏既有 `tui_cli_test.go` 非 TTY 退出码 `2` 契约，并丧失终端全屏 7 分区实时预览体验。
- **仅靠插件市场分发 `SKILL.md` 或为 Claude 另建第二份 `commands/*.md`**：独立二进制用户无法在 Claude/Agy/Codex 触发 `/agent-hud`，多份命令描述易发生文案与参数漂移。
- **沿用 `Wired` 判跨宿主依赖、以 `os.RemoveAll(CacheDir)` 或 `config*.jsonc` 清理、或仅凭 socket 不可达即放行 Phase B**：Agy/Codex/Pi 存在 `Wired=false` 但仍引用二进制/Pi 包的真实残留；XDG 目录重合或用户自定义副本会遭误删；Daemon 仍在 `RunShutdownCoordinator` 刷盘时清缓存会引发写竞态与数据丢失。
