# ADR-0012: 无头 `--json` 生命周期引擎、单源受管 Skill 三态同步与两阶段日志化可恢复卸载

**Status**: Accepted (2026-12-15)

*本 ADR 增补 [ADR-0006](0006-charm-v2-tui-optimistic-jsonc-and-session-snapshots.md)（独立终端 TUI 与乐观锁 JSONC）、[ADR-0007](0007-root-embedded-pi-package-and-staged-upgrade.md)（根包单源内嵌 Pi 资产）、[ADR-0008](0008-lightweight-hook-sidecar-and-three-state-ownership.md)（三态归属、原始备份与脱敏分级）及 [ADR-0009](0009-domain-swr-decoupled-mcp-deadline-and-verified-self-heal.md)（OS 对端校验 Daemon 关停与安全自愈），保留既有六边形依赖边界、`CGO_ENABLED=0` 静态单二进制、非 TTY TUI 退出码 `2` 与既有 `unwire` 第三方退出码 `3` 契约。*

将 `agent-hud` 的初始化、配置、诊断与卸载整合入四端 Agent（Claude Code、Agy CLI、Codex CLI、Pi）时，若直接改造原 TTY 交互命令或仅靠插件市场分发，会破坏既有非 TTY 脚本契约、使独立二进制用户缺失 `/agent-hud` 入口，且在主槽位被第三方接管或半途权限出错时易残留孤儿 Hooks/MCP 或陷入不可恢复卸载。决定：

1. **新增无头 `--json` 生命周期引擎与独立 `TUI` 共存**：新增 `init --detect/--apply`、`config inspect/apply/themes/preview`、`uninstall --plan/--apply`（延续 `sync --json` 预扫描错误信封，路径经 `RedactPathSensitive`、消息经 `RedactText`），`init --apply` 默认原子安装当前独立二进制至 `<DataDir>/bin/agent-hud[.exe]` 并只读输出对应 Shell `PATH` 指引（永不改写 shell rc）；完整保留独立终端 `agent-hud setup` / `agent-hud config`（Bubble Tea v2）及非 TTY 退出码 `2` 契约。
2. **单源内嵌 `SKILL.md` 保守三态同步与 Pi 零外部依赖 `commands.ts`**：四端统一 `/agent-hud <init|config|doctor|uninstall|sync>`；`init`/`wire` 将根包 `pi_embed.go` 已内嵌的唯一 `skills/agent-hud/SKILL.md` 同步至已绑定 Claude/Agy/Codex 用户 `skills/agent-hud/` 目录并登记于 `wire-state/<host>.json`（`skillManaged`/`skillSha256`/`skillOptOut`），未登记既有文件与 symlink 一律判 `foreign_preserved` 不覆写也不删；Pi 将原生 `ctx.ui` 生命周期菜单拆入 `adapters/pi/commands.ts` 同步纳入 `pi_embed.go`，卸载前先切 `off` 断开 Daemon。
3. **独立 `UnwireForUninstall` 契约与两阶段日志化可恢复卸载**：保留 `HostSettingsStore.Unwire` 主槽位第三方返 `ErrForeignStatusLine` 契约；卸载经 `port.UninstallHostStore.UnwireForUninstall` 与无条件 `DaemonShutdownController.Shutdown`（保留 `ADR-0009` 锁序、IPC 优先与四重 OS peer-cred 校验）在 Phase A 尽力完成全部目标宿主解绑（第三方主槽位及 Codex `tui_extensions_statusline` 保持原样，仍精准剥离自有 Hooks/MCP/受管 Skill）与停服；Phase B 须显式分项 `--purge-*`（或 `--purge all`）+ `--confirm-purge`、通过跨宿主依赖预检且 Phase A 零失败方可按 `cache → pi_package → config → data_residuals → binary` 执行，全程由 `<DataDir>/uninstall-journal.json` 支撑 `--resume` 恢复，托管二进制最后删除（Windows 占用记 `manual_required`）。

被否方案：
- **直接将 `agent-hud setup`/`config` 改为无头模式或移除独立 TUI**：破坏既有 `tui_cli_test.go` 非 TTY 退出码 `2` 契约，并丧失终端全屏 7 分区实时预览体验。
- **仅靠插件市场分发 `SKILL.md` 或为 Claude 另建第二份 `commands/*.md`**：独立二进制用户无法在 Claude/Agy/Codex 触发 `/agent-hud`，多份命令描述易发生文案与参数漂移。
- **让 `Unwire` 静默跳过第三方冲突、卸载自动改写 `~/.zshrc` 或先删二进制再解绑宿主**：破坏既有 `unwire` 契约，侵入用户 shell 环境，或在解绑半途失败后令用户失去 `agent-hud` 重试恢复能力。
