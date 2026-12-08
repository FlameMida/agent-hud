# ADR-0003: 采用 JSONC 无损注释保留配置与工作区自定义命令投毒隔离

**Status**: Accepted (2026-12-07)

用户需要既能通过 CLI / TUI 图形化修改配置，又能手写带注释的结构化配置文件并支持工作区级覆盖。决定采用 `JSONC`（全局 `config.jsonc` + 工作区 `.agent-hud.jsonc`，附标准 `$schema` 零插件自动补全），由 `tailscale/hujson` 执行 100% 保留手写注释与空行的语法树增量回写并保存单步 `.undo` 备份；同时在领域合并规则中硬性禁止工作区 `.agent-hud.jsonc` 定义或覆盖 `customSegments` 可执行命令。

被否方案：
- **纯 JSON 或 TOML**：纯 JSON 不支持注释；TOML 的编辑器 Schema 补全依赖额外插件，且 Go 生态保留注释编辑包（`go-toml/v2/unstable/edit`）仍处于 `unstable` 实验态。
- **允许工作区配置定义自定义命令**：用户克隆不可信第三方仓库并在其中启动 Agent 时，每 300ms 状态栏刷新都会自动触发任意远程代码执行投毒风险。
