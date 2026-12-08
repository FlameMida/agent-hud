# ADR-0002: 采用抽象排版树 LayoutIR 与目标发射器两阶段渲染管线

**Status**: Accepted (2026-12-07)

不同宿主对状态栏最终产物的格式要求截然不同：Claude Code、Antigravity CLI 与 Pi 消费多行 ANSI/OSC-8 文本，而 Codex CLI（`0.174.0+`）通过 MCP `resources/read` 消费结构化 `UiTree` JSON 节点树（`row`、`col`、`spacer`、`badge`、`text`、`link`）。决定在纯领域层 `internal/domain/layout` 先将归一化会话状态排版为不含终端转义码的值对象树 `LayoutIR`，再由出站端口 `port.TargetEmitter` 的不同适配器分别发射 ANSI 文本或 `UiTree` JSON。

被否方案：
- **各模块直接拼接 ANSI 字符串**：实现 `#1` 时虽略少一层轻量值对象，但进入路线图 `#3 codex-mcp-adapter` 时必须把 18 个模块的排版、阈值变色与窄屏裁剪逻辑重复实现第二遍。
