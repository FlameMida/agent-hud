# ADR-0008: 官方轻量文件侧车 Hooks、分宿主三态所有权与全链路隐私脱敏

**Status**: Accepted (2026-12-13)

*本 ADR 增补 [ADR-0005](0005-codex-mcp-uitree-and-surgical-toml.md) 与四端宿主绑定/诊断契约，保留既有第三方配置零侵入与 `render` 零非零退出红线。*

Claude Code 与 Antigravity CLI（`agy`）的短进程 `statusLine` 仅被动渲染，难以捕获实时工具/MCP/子代理起止毫秒时间、权限确认态及中断孤儿清理；同时旧版子串匹配 `strings.Contains(cmd, "agent-hud")` 过宽，在自动补齐 Hooks 与后续卸载时存在误改第三方配置的风险。决定：

1. **采用官方零侵入轻量 Hooks 文件侧车（`agent-hud hook`）**：Claude 接线至 `~/.claude/settings.json` `hooks`（8 事件），Agy 接线至官方全局路径 `~/.gemini/config/hooks.json` 顶层 `"agent-hud"` 键（6 事件，严密保护同文件其他产品键如 `"orca-status"`）；按宿主事件返回严格合规 protojson（Agy `PreToolUse`/`Stop` 返回 `{"decision":"allow"}\n`，其余返回 `{}\n`，恒退出码 `0`）；使用独立 100ms / 256 KiB 读入与 per-session 50ms 文件锁原子更新 `<cacheDir>/hooks/`；以游标水位线防 >256 淘汰双算，Agy 启用 Hook 时以 Hook 为活动计数单一权威源。
2. **建立分宿主严格三态所有权与完整原始备份**：所有权分为 `OwnedByAgentHUD` | `ForeignOwner` | `UnknownNonEmpty`（同步映射 `ForeignOwner: true` 保护向导），覆盖 Claude/Agy `statusLine` 与 Hooks、Codex `status_line_provider` 与同名 `[mcp_servers.agent-hud]`（保护远程 `url` 表）及 Pi 包源；`wire` 事务化保存完整原始备份（含 Codex `tui_extensions_statusline` 三态与 Agy 被替换原 `"agent-hud"` Hook）及 `<DataDir>/wire-state/<host>.json` 写入指纹，双文件任一失败自动回滚；`unwire`/`doctor --fix` 必须实时重检磁盘当前内容。
3. **存储前与输出双层隐私脱敏**：新增独立纯函数 `domain/layout.RedactSensitive`（与仅去控制符的 `SanitizeText` 解耦），在 Hook 侧车（严禁存原始 `tool_input`/`args`/错误原文）、Transcript 游标、Pi 目标提取、`SessionSnapshot` 落盘前及 `inspect`/`doctor --json` 输出时脱敏凭据与邮箱，并将 `AccountEmailHash` 严格限定为内部账户作用域键不外泄。

被否方案：
- **二进制 Patch / Mod 修改 Claude Code 或 Agy 可执行文件**：宿主高频自动更新且具代码签名校验，侵入式修改维护成本极高且极易破坏宿主稳定性。
- **沿用 `strings.Contains("agent-hud")` 判定归属**：第三方包装脚本、参数含该字符串的命令及同名远程 Codex MCP 均会被误覆盖或误删。
