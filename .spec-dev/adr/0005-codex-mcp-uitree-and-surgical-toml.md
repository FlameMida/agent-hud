# ADR-0005: Codex 原生 stdio MCP 状态栏服务、版本门控 UiTree 发射器与保注释手术 TOML 编辑

**Status**: Accepted (2026-12-07)

Codex CLI 的自定义状态栏并非短进程 ANSI 管道，也非进程内脚本桥接，而是由 Codex 主动轮询 stdio MCP server 的拉取模型（`tools/list` 暴露单空参发现入口零刷新 Token，`resources/read` 在 1 秒硬超时内读取 `ui://agent-hud/footer` 并返回受四项硬上限约束的 `UiTree` JSON；任何错误或超时都会永久停止轮询，且多行 `col` 元素自 `0.174.0` 正式版起才被支持）。决定：
1. **零外部 MCP SDK 的纯 Go stdio 服务端（`internal/adapter/inbound/mcp`）**：直接使用 Go 标准库 `encoding/json` + `bufio.Reader`（4 MiB 帧上限、写互斥锁、严禁非协议输出到 stdout）实现 Codex 状态栏所需的 7 个 JSON-RPC 2.0 方法，完整透传非标准 `_meta["openai/ui"]` 与 `_meta["com.openai/codex-statusline-state"]`，并以 `550ms` 非阻塞采集截止保护避免任何慢采集击穿 1 秒硬超时。
2. **零破坏 `LayoutIR.HostVersion` + 版本门控 `UiTreeEmitter`**：在 `domain/layout.LayoutIR` 增补 `HostVersion` 并抽共享零 IO `layout.SanitizeText`，保持 `port.TargetEmitter` 签名不变；`uitree.Emitter` 依 `SupportsCol(HostVersion)` 切换 `col`/`row(wrap="wrap")`、默认映射 Codex 语义色（显式覆写转有效色/#RRGGBB）、仅放行 `http(s)` 链接，并在输出前强校验裁剪至 `64 KiB` / `256` 节点 / 深度 `16` / `16 KiB` 叶子 UTF-8。
3. **保注释手术 TOML 编辑器 + `BurntSushi/toml` 双端校验**：引入零传递依赖纯 Go 库 `github.com/BurntSushi/toml` 负责编辑前解析与写后二次校验，实际文件修改采用词法感知的定点手术编辑（跳过多行字符串与 `#` 注释），100% 保留用户 `~/.codex/config.toml` 的手写注释与排版。
4. **多宿主插件隔离**：`.codex-plugin/plugin.json` 指向 `./.mcp.codex.json`（避开根目录 `.mcp.json`）并配合 `.agents/plugins/marketplace.json`，确保 Claude Code、Agy CLI、Pi 与 Codex 清单零冲突共存。

被否方案：
- **引入外部 Go MCP SDK**：对 Codex 非标准 `_meta` 扩展透传受限且引入额外依赖树。
- **使用 TOML 库全量反序列化再重编码写回 `config.toml`**：会丢弃用户全部手写注释、空行与字段顺序。
- **在仓库根目录放置 `.mcp.json`**：可能被 Claude Code / Agy 插件加载器自动探测并误启动不需要的 MCP server。
