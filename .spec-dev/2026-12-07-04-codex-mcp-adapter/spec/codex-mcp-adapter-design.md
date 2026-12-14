# codex-mcp-adapter 设计

## 目标与成功标准

> 原始需求：见 `.spec-dev/roadmaps/2026-12-07-01-agent-hud.md`（子项目 `#3 codex-mcp-adapter`）。

为 `agent-hud` 单二进制内核补齐 Codex CLI 原生状态栏适配：内置零外部 MCP SDK 依赖的 `agent-hud mcp` stdio 服务，新增 `LayoutIR -> UiTree JSON` 版本门控发射器，提供多宿主零冲突的 `.codex-plugin` 插件与市场清单，并支持对 `${CODEX_HOME:-~/.codex}/config.toml` 做 100% 保留注释的事务性 `wire`/`unwire` 与 `doctor`/`preview`/`render` 全流程覆盖。

**成功标准**：
1. `agent-hud mcp` 完整实现 Codex CLI 自定义状态栏所需的 stdio NDJSON JSON-RPC 2.0 协议（`initialize`/`ping`/`tools/list`/`tools/call`/`resources/list`/`resources/templates/list`/`resources/read`），`tools/list` 仅暴露 1 个空参发现入口（零刷新 Token），`resources/read` 在 `<= 650ms` 内完成渲染并严格保证 stdout 零杂音、损坏快照/慢采集不返回 JSON-RPC error、进程退出前 `Flush` 日费用账本。
2. `UiTreeEmitter` 输出严格满足 Codex 四项硬上限（JSON `<= 64 KiB`、非空节点 `<= 256`、深度 `<= 16`、叶子 UTF-8 `<= 16 KiB`）、`link.href` 仅放行 `http(s)`（`file://` 降级为文本）、默认色跟随 Codex `/theme` 语义色且用户显式改色透传、按 `app.cli_version >= 0.174.0` 自动门控 `col` 多行堆叠与旧版 `row(wrap="wrap")` 降级，并输出 `LayoutIR.Notice` 末行警告。
3. `codex` `HostNormalizer` 完整归一化 `com.openai/codex-statusline-state` 快照，按提供方作用域共享 5 分钟配额快照（`provider-<prov>`，默认 `openai` 且隔离自定义提供方）并以 `codex:<thread.id>` 接入统一日/周费用账本。
4. 仓库新增 `.codex-plugin/plugin.json`、`.mcp.codex.json` 与 `.agents/plugins/marketplace.json`（同步纳入根目录 `package.json` `files`），可被本机 `codex plugin marketplace add` + `codex plugin add` 自动识别并注册 MCP server，且不影响 `claude`/`agy` 插件校验与 Pi 包清单。
5. `wire`/`unwire --host codex` 对 `${CODEX_HOME:-~/.codex}/config.toml` 实现保留手写注释与格式的原子编辑（一键写 `[mcp_servers.agent-hud]`、`[features] tui_extensions_statusline = true` 与 `[tui] status_line_provider = { server = "agent-hud", tool = "statusline" }`，带第三方 provider 冲突保护退出码 `3` 与 `--replace` 备份/恢复），且 `render`/`preview`/`doctor` 均支持 `--host codex`（`doctor --host all` 覆盖全部 4 宿主）。

## 非目标

- 不实现 Codex 侧边栏（sidebar entrypoint）或 ChatGPT 远程 OAuth/HTTPS 插件托管，仅聚焦本地 stdio 自定义状态栏。
- 不读取 Codex 未公开私有 SQLite 数据库（如 `state_5.sqlite`、`thread_history_1.sqlite`、`logs_2.sqlite`），严格基于官方 `com.openai/codex-statusline-state` 快照与既有本地只读采集器（`git`/`workspace`/`sysmem`/全局 `customSegments`/共享缓存）。
- 不改动 `#1`/`#2` 既有宿主契约（`claude`/`agy` 短进程零 IPC、`pi` 伴生 Daemon）；不包含 `#4 tui-configurator` 全屏交互配置器。
- **不可接受的结果（对应下方 Scenario 验证）**：
  - `agent-hud mcp` 向 `stdout` 输出任何非 JSON-RPC 帧内容导致 Codex stdio 协议错位；
  - 有效 `resources/read` 因慢采集超时（超过 Codex 1 秒硬限）或返回 JSON-RPC 错误导致 Codex 永久停止状态栏轮询；
  - 向 `< 0.174.0`（或 `0.174.0-*` 预发布版）发射 `col` 节点、向 `link.href` 发射 `file://` URL、或输出超过 Codex 四项硬上限导致整树被拒收；
  - `wire`/`unwire --host codex` 破坏用户 `~/.codex/config.toml` 手写注释/格式，或在未传 `--replace` 时覆盖第三方 `tui.status_line_provider`。

## 关键决策

- **Codex `wire` 一键接通边界（用户明确决定）**：`agent-hud wire --host codex` 一次性完成三处配置写入：① `[mcp_servers.agent-hud]`（`command` 指向稳定目录绝对路径，`args = ["mcp"]`）；② `[features]` `tui_extensions_statusline = true`；③ `[tui]` `status_line_provider = { server = "agent-hud", tool = "statusline" }`。既有 `tui.status_line_provider` 为 `"default"` 或缺失时直接接管；若指向第三方 `{server, tool}`，未传 `--replace` 返回退出码 `3`（`ErrForeignStatusLine`），传 `--replace` 时将原值备份至 `${DataDir}/backups/codex-statusline.json` 再覆盖。`unwire --host codex` 先校验 `tui.status_line_provider` 所有权（若已被用户改为第三方则返回退出码 `3`），随后恢复备份的原 `status_line_provider`（无备份则移除该键）、仅在 `[mcp_servers.agent-hud]` 归属 `agent-hud` 时移除该表，并保持 `[features] tui_extensions_statusline` 原样避免误关其他 provider。
- **Codex `UiTree` 配色映射策略（用户明确决定）**：默认主题配色槽（与 `config.DefaultTheme().Colors` 相同）映射为 Codex 原生语义色以随 `/theme` 深浅色自适应：`RoleModel -> "status-model"`、`RoleProject -> "status-path"`、`RoleGit -> "status-branch"`、`RoleMuted`/`RoleSeparator -> "status-metadata"`、`RoleAccent -> "accent"`、`RoleOK -> "green"`、`RoleWarn -> "yellow"`、`RoleCritical -> "red"`、`RoleNumber -> "primary"`；当用户在 `config.jsonc` 显式覆盖某槽位使其偏离默认值时，优先透传用户色值（合法 `#RRGGBB` 或 Codex 支持的 8 个 ANSI 名 / `ThemeColor` / `StatusColor` 直接透传，`bright_*` 与 `0..255` 索引色换算为标准 xterm `#RRGGBB`）。
- **零外部 MCP SDK、版本门控 `UiTree` 与保注释 TOML 手术编辑（代理选择，详见 [ADR-0005](../../adr/0005-codex-mcp-uitree-and-surgical-toml.md)）**：
  - 使用标准库 `encoding/json` + `bufio.Reader`（单帧上限 `4 MiB`、支持 `\r\n`、独立写互斥锁）直接实现 `internal/adapter/inbound/mcp`，确保 `_meta` 无损透传与零 stdout 污染；`resources/read` 以 `550ms` 硬截止执行非阻塞采集等待（即便单采集器忽略 `ctx.Done()` 也不拖慢回包）。
  - 引入零传递依赖纯 Go 库 `github.com/BurntSushi/toml` 仅用于编辑前解析与编辑后二次校验；实际文本修改由 `internal/adapter/outbound/storage/settings/codex_settings.go` 执行词法感知（跳过 `"""`/`'''` 多行字符串、引号表头 `[mcp_servers."agent-hud"]`、子表 `[tui.status_line_provider]`、顶层点分键及 `#` 注释）的定点增删改，100% 保留用户注释、空行与表序。
- **多宿主插件清单零冲突布局（代理选择，经本机 Codex `0.174.0` 实测验证）**：仓库新增 `.codex-plugin/plugin.json`（声明 `"skills": "./skills/"`、`"mcpServers": "./.mcp.codex.json"`）、`.mcp.codex.json`（避开根目录 `.mcp.json` 防止 Claude Code / Agy 误加载）与 `.agents/plugins/marketplace.json`（并将三者纳入根 `package.json` `files`）。
- **`LayoutIR` 零破坏扩展与共享消毒器（代理选择）**：在 `domain/layout.LayoutIR` 增加 `HostVersion string`（由 `Builder.Build` 从 `CanonicalState.Session.HostVersion` 填充），保持 `port.TargetEmitter.Emit(ir, theme, widthBudget)` 签名完全兼容；将纯字符串转义/BiDi 消毒抽至零 IO `domain/layout.SanitizeText`，由 `ansi.Emitter` 与 `uitree.Emitter` 共用。
- **接口与 CLI 契约**：
  - `agent-hud mcp`：无必选参数，读取 stdin NDJSON JSON-RPC 2.0，仅向 stdout 输出合法 JSON-RPC 响应行；EOF/信号退出前调用 `LedgerStore.Flush` 返回 `0`，非法参数返回 `2`。
  - `agent-hud render --host codex [--format uitree|ansi] [--width N]`：默认输出 `UiTree` JSON，非法 `--format` 或损坏输入均降级保持退出码 `0`。
  - `agent-hud preview --host codex [--format ansi|uitree] [--width N]`：内置样例含 `HostVersion="0.174.0"`，默认输出 ANSI 供终端查看，`--format uitree` 输出 `UiTree` JSON，非法参数返回 `2`。
  - `agent-hud wire --host codex [--replace]` / `agent-hud unwire --host codex`：遵循 `${CODEX_HOME:-~/.codex}/config.toml`，成功返回 `0`，第三方 provider 冲突返回 `3`，解析或参数错误返回 `2`。
  - `agent-hud doctor --host <claude|agy|pi|codex|all> [--json]`：`all` 覆盖 4 宿主；`codex` 校验 `tui.status_line_provider`、`[mcp_servers.agent-hud]`（含 `enabled != false`）或插件启用态及 `features.tui_extensions_statusline == true`，并冒烟渲染合法 `UiTree` JSON。

## ADDED Requirements

### Requirement: Codex 状态快照归一化与跨端配额/费用共享

`codex` `HostNormalizer` SHALL 将 Codex `com.openai/codex-statusline-state` JSON 归一化为 `CanonicalState`，并在 `RenderService` 中按提供方作用域读写 5 分钟配额快照及以 `codex:<thread.id>` 写入统一日/周费用账本。

- `thread.agent.state` 映射：`"ready" -> "ready"`、`"working"|"starting" -> "working"`、`"thinking" -> "working"` 且 `ActiveThinking=true`、`"waiting" -> "confirm"`。
- `thread.model` 映射：`display_name`（空则回退 `id`）、`id`、`provider`、`reasoning_level -> Effort`、`service_tier` 为 `"fast"` 时 `FastMode=true` 否则填充 `RouteTag`。
- `thread.workspace.cwd`、`thread.id`、`thread.name`、`app.cli_version` 分别映射至 `Workspace.CWD`/`ProjectName`/`SessionID` 与 `Session.Title`/`HostVersion`。
- `thread.usage.context`、`thread.usage.total`（含 `CacheRatio` 计算）与 `thread.usage.cost.total_cost_usd` 映射至 `Context`、`Tokens`、`Cost`。
- `thread.permissions` 映射至 `Env.SandboxKnown`/`SandboxOn`（`type=="managed"` 且 `file_system.type=="restricted"` 为 `true`；`type=="disabled"` 或 `file_system.type=="unrestricted"` 为 `false`）。
- `account.rate_limits` 选取主限流项（优先 `limit_id=="codex"`，否则首个含 `primary_limit`/`secondary_limit` 项），按 `window_minutes` 生成标签（如 `300 -> "5h"`、`10080 -> "7d"`）并计算相对 `resets_at` 的剩余重置时长。
- `hud.CanonicalProvider("codex", explicitProvider, modelID)` 在 `explicitProvider` 非空时原样归一化返回（隔离 `openrouter` 等网关），仅在 `explicitProvider` 为空时默认返回 `"openai"`。
- `DetectWidth` 在 `env["COLUMNS"] > 0` 时减去水平留白，否则返回默认 `120`。

#### Scenario: Codex 完整快照归一化与五分钟提供方配额共享

- **GIVEN** 包含 `app.cli_version="0.174.0"`、`thread.id="thr-1"`、`thread.model={display_name:"GPT-5.4", id:"gpt-5.4", provider:"openai", reasoning_level:"high"}`、`thread.usage.context={used_tokens:40000, context_window_size:200000, used_percentage:20}`、`thread.usage.cost={total_cost_usd:0.35}`、`thread.permissions={type:"managed", file_system:{type:"restricted"}, network:"restricted"}` 与 `account.rate_limits`（5h 42%、7d 18%）的 Codex 快照
- **WHEN** 通过 `RenderService` 渲染 `host="codex"`，随后在同一缓存目录下渲染缺失配额的 `host="pi"`（`provider="openai"`）请求
- **THEN** Codex 状态包含正确模型、推理等级、沙箱开启、5h/7d 配额与 `codex:thr-1` 日费用累计；且 Pi `openai` 请求能读到 `provider-openai` 的 42%/18% 新鲜配额快照

#### Scenario: Codex 缺失可选字段、自定义提供方隔离与损坏 JSON 容错

- **GIVEN** 缺失 `usage.total`/`usage.cost`/`account.rate_limits` 且 `thread.model.provider="openrouter"` 的最小快照，以及一份截断损坏的 JSON 输入
- **WHEN** 分别调用 `codex` `HostNormalizer.Normalize` 与 `RenderService.Render`
- **THEN** `openrouter` 请求的 `CanonicalProvider` 返回 `"openrouter"` 而绝不回退读取 `provider-openai`；缺失字段安全省略不 panic；损坏 JSON 降级返回合法状态而非错误

### Requirement: LayoutIR 到 Codex UiTree 发射与四项硬上限保障

`uitree.Emitter` SHALL 将 `LayoutIR`（含 `Notice` 末行警告）序列化为符合 Codex `statusline.d.ts` 规范的合法 JSON `UiTree`，并无条件保证所有结构、协议与体量约束。

- **版本门控多行**：`SupportsCol(ir.HostVersion)` 仅在解析为正式 semver `>= 0.174.0`（排除 `0.174.0-*` 预发布版、空串或非 semver）时返回 `true`；多行时 `true` 发射根 `{type:"col", props:{gap:0}, children:[...]}`，`false` 发射 `{type:"row", props:{gap:3, wrap:"wrap"}, children:[...]}`；单行直接发射该 `row`；无内容发射 `null`。
- **左右对齐与节点合并**：同时含 `Left` 与 `Right` 的 `RowNode` 发射 `{type:"row", props:{gap:1, justify:"between", wrap:"wrap"}, children:[leftRow, rightRow]}`；仅含 `Right` 时使用 `justify:"end"`；相邻且样式/链接完全一致的 `Span` 合并为单个文本节点以压缩节点数。
- **颜色映射**：默认配色槽映射 Codex 语义色，用户显式覆写槽位按有效 Codex `Color` 透传，`bright_*`/256 色转标准 xterm `#RRGGBB`。
- **链接与消毒**：所有叶子文本经 `layout.SanitizeText` 剥离 ESC/CSI/OSC/C0/C1/BiDi；`SpanLink` 仅在 URL 为绝对 `http://` 或 `https://`、无控制字符且 UTF-8 `<= 8192` 字节时发射 `type:"link"`，`file://` 或其他协议降级为普通 `text`。
- **四项硬上限裁剪**：输出前严格校验并裁剪至 `JSON <= 65536B`、`非空节点 <= 256`、`深度 <= 16`（根为 `0`）、`叶子 UTF-8 总长 <= 16384B`，保证任何输入下绝不产出超限 `UiTree`。

#### Scenario: 按 Codex 版本门控多行 col 与旧版 wrap 降级

- **GIVEN** 包含 2 行（第 1 行含 `Left`+`Right`，第 2 行含 `Left`）及 `Notice` 的 `LayoutIR`
- **WHEN** 分别以 `HostVersion="0.174.0"`、`HostVersion="0.174.0-alpha.1"`、`HostVersion="0.173.9"` 与 `HostVersion=""` 调用 `uitree.Emitter.Emit`
- **THEN** 仅 `"0.174.0"` 产出根 `type=="col"`（`props.gap==0`）且首行为 `justify=="between"` 的 2 子 `row`；其余三个版本均降级为根 `type=="row"`（`wrap=="wrap"`）且树中绝不出现 `"type":"col"`；均输出 `Notice` 警告文本

#### Scenario: 主题语义色自适应与显式配色覆写透传

- **GIVEN** 一份使用 `DefaultTheme()` 的配置与一份将 `colors.model="#FF5500"`、`colors.ok="bright_green"`、`colors.muted="245"` 显式覆写的配置
- **WHEN** 分别调用 `uitree.Emitter.Emit`
- **THEN** 默认配置下模型/项目/Git/分隔符分别输出 `"status-model"`/`"status-path"`/`"status-branch"`/`"status-metadata"`；覆写配置下模型输出 `"#FF5500"`、`ok` 与 `muted` 均转换为合法 `#RRGGBB`（不含非法 `bright_green` 或 `"245"`）

#### Scenario: 链接协议限制、控制序列消毒与四项硬上限裁剪

- **GIVEN** 含 `file:///repo` 链接、`https://example.com/pr/1` 链接、ANSI 逃逸注入 `\x1b[2J\u202e` 与 300 段超长自定义文本（> 30 KiB）的 `LayoutIR`
- **WHEN** 调用 `uitree.Emitter.Emit`
- **THEN** `file://` 降级为 `text`、`https://` 保持 `link`、输出不含控制序列与 BiDi 符，且反序列化核验满足 `len(json) <= 65536`、`nonNullNodes <= 256`、`maxDepth <= 16`、`leafUTF8Bytes <= 16384`

### Requirement: 内置 MCP stdio 服务与一秒超时防断连

`agent-hud mcp` SHALL 作为标准 stdio NDJSON JSON-RPC 2.0 服务端运行，向 Codex 暴露单一状态栏发现入口并在每次 `resources/read` 的亚秒级预算内非阻塞返回合法 `UiTree` JSON。

- 支持方法：`initialize`（协商 `protocolVersion` 默认 `"2025-06-18"`，声明 `capabilities: {tools:{}, resources:{}}` 与 `serverInfo: {name:"agent-hud", version}`）、`ping`、`tools/list`（仅 1 个空参工具 `statusline`，`title:"Agent HUD"`，`_meta["openai/ui"].entrypoints=[{type:"statusline", resourceUri:"ui://agent-hud/footer"}]`）、`tools/call`、`resources/list`、`resources/templates/list`、`resources/read`。
- JSON-RPC 通知（不含 `id` 字段，如 `notifications/initialized`）静默忽略且不回包；未知方法返回 `-32601`，非法 JSON 返回 `-32700`，无效参数或未知 `uri`/`tool` 返回 `-32602`。
- `resources/read` 命中 `ui://agent-hud/footer` 时，按请求快照中的 `thread.workspace.cwd` 构造隔离 `effEnv["PWD"]` 并在 `<= 550ms` 超时预算内调用 `RenderUseCase`（`RenderService` 对超时仍未返回的阻塞采集器不阻塞等待）；即使快照缺失/损坏或单采集器超时，也返回 `mimeType: "application/json"` 的有效降级 `UiTree`（最差为 `"null"`），严禁返回 JSON-RPC error 导致 Codex 停轮询。
- 全程严禁向 `stdout` 写入任何非 JSON-RPC 字节；收到 stdin EOF 或 `SIGINT`/`SIGTERM` 时在退出前调用 `LedgerStore.Flush` 落盘未刷新的日费用。

#### Scenario: MCP 握手、单工具零刷新发现与多工作区线程切换渲染

- **GIVEN** 启动 `agent-hud mcp`（注入真实 `RenderService` 与两个不同 Git 仓库路径 `cwdA`/`cwdB`）
- **WHEN** 依次写入 `initialize`、`notifications/initialized`、`tools/list`、`resources/list`、以及携带 `cwdA` 与 `cwdB` 快照的两次 `resources/read`
- **THEN** `notifications/initialized` 无回包；`tools/list` 仅返回 1 个空参 `statusline` 工具且含合法 `ui://agent-hud/footer` entrypoint；两次 `resources/read` 分别返回对应各自工作区的合法 `UiTree` JSON；stdout 每行均为合法 JSON-RPC 响应

#### Scenario: 慢采集亚秒超时降级、损坏快照防断连与退出刷盘

- **GIVEN** 注入忽略 `ctx.Done()` 阻塞 `2s` 的慢采集器与可观测 `Flush` 计数的 `LedgerStore`
- **WHEN** 依次发送合法 `resources/read`、携带非对象 `_meta` 的 `resources/read`、未知 URI 的 `resources/read`，随后关闭 stdin
- **THEN** 慢采集请求在 `< 800ms` 内返回有效 JSON `UiTree`（无 JSON-RPC error）；异常 `_meta` 返回合法降级 `UiTree`（无 JSON-RPC error）；未知 URI 返回 `-32602`；进程以 `0` 退出且 `LedgerStore.Flush` 被调用至少 1 次

### Requirement: Codex 原生插件清单与多宿主零冲突共存

仓库根目录 SHALL 提供 `.codex-plugin/plugin.json`、`.mcp.codex.json` 与 `.agents/plugins/marketplace.json`（并纳入根 `package.json` `files`），使 Codex CLI 可原生安装插件并发现 `agent-hud` MCP server 与 `skills/hud`，同时与 Claude Code、Agy CLI 与 Pi 清单零冲突。

- `.codex-plugin/plugin.json` 声明 `name: "agent-hud"`、`version`、`skills: "./skills/"`、`mcpServers: "./.mcp.codex.json"` 及 `interface` 元数据。
- `.mcp.codex.json` 声明 `mcpServers["agent-hud"] = {command: "agent-hud", args: ["mcp"]}`（避免使用根 `.mcp.json` 以防 Claude Code/Agy 误拉起 MCP）。
- `.agents/plugins/marketplace.json` 声明 `agent-hud` 市场及指向 `./` 的本地插件条目。

#### Scenario: Codex 本地市场安装自动发现 MCP 且不破坏既有宿主清单

- **GIVEN** 仓库根目录包含 `.codex-plugin/plugin.json`、`.mcp.codex.json`、`.agents/plugins/marketplace.json` 及既有 `.claude-plugin/`、`.antigravity-plugin/`、`package.json`
- **WHEN** 校验 JSON 结构及所有相对路径存在性，并在隔离 `CODEX_HOME` 下执行 `codex plugin marketplace add <repo>` + `codex plugin add agent-hud@agent-hud` + `codex mcp list --json`
- **THEN** Codex 成功安装插件并自动发现 `agent-hud` stdio MCP server；同时 `claude`/`agy` 插件校验与 Pi `package.json` 清单校验保持全绿

### Requirement: Codex config.toml 保注释事务绑定与解绑

`HostSettingsStore` SHALL 支持 `host="codex"`，在 `${CODEX_HOME:-~/.codex}/config.toml` 上实现带文件锁、权限/软链保留、第三方所有权校验与 `BurntSushi/toml` 前后校验的保注释原子编辑。

- `Wire("codex", binPath, opts)`：① 校验现有 `tui.status_line_provider` 所有权（`"default"` 或缺失视为无冲突；若为第三方 `{server, tool}` 且 `!opts.Replace` 返回 `ErrForeignStatusLine`）；② 若替换第三方，将原 `status_line_provider` 结构备份至 `${DataDir}/backups/codex-statusline.json`；③ 定点写入/更新 `[mcp_servers.agent-hud]`（兼容引号表头 `[mcp_servers."agent-hud"]`，设置 `command = "<absBinPath>"`, `args = ["mcp"]` 并清理 `enabled = false`）、`[features]` 下 `tui_extensions_statusline = true`（兼容顶层点分键）、`[tui]` 下 `status_line_provider = { server = "agent-hud", tool = "statusline" }`（兼容已有 `[tui.status_line_provider]` 子表、行内表或顶层点分键，更新前清理旧形式避免重复键）；④ 用 `BurntSushi/toml` 二次解析校验生成文本合法且键值精准匹配后原子落盘（保持原文件权限与软链目标）。
- `Unwire("codex")`：① 先校验当前 `tui.status_line_provider` 所有权（若为第三方 provider 返回 `ErrForeignStatusLine`，绝不覆盖）；② 若存在备份则恢复原 `status_line_provider` 并删备份，否则删除 `status_line_provider` 键/子表；③ 若 `[mcp_servers.agent-hud]` 归属 `agent-hud` 则移除该表；④ 保持 `[features] tui_extensions_statusline` 与所有无关配置、注释、空行不变。**写盘前以解析结果复核**：若编辑后 `tui.status_line_provider` 仍指向 `agent-hud` 或 `[mcp_servers.agent-hud]` 仍在（该键位于多行结构内，编辑器无法原地删除），返回错误、原文件逐字节不变、备份保留——绝不能删掉 MCP 服务却留下指向它的 provider。若 provider 备份因 `tui` 被用户改为非表形态而无法放回，仍移除 agent-hud 条目、保留备份，并在 `UnwireResult.SkippedBackupReason` 中说明原因与备份路径，CLI 以 `warning:` 输出到 stderr。
- `Inspect("codex")` 解析 `config.toml`，仅当 `tui.status_line_provider` 指向 `server="agent-hud", tool="statusline"`、`[mcp_servers.agent-hud]`（且 `enabled != false`）或已启用插件 `[plugins."agent-hud@..."]` 存在且 `features.tui_extensions_statusline == true` 时判定 `Wired=true`；若为第三方 provider 则 `ForeignOwner=true`；若缺少特性开关、MCP 被禁用或缺少 provider/server 则在 `StatusMessage` 给出明确诊断提示。

#### Scenario: 一键绑定保留注释、支持第三方冲突保护与备份回滚

- **GIVEN** 权限 `0600` 的 `${CODEX_HOME}/config.toml` 包含多处 `#` 注释、空行、`[profiles.work]` 与第三方 `[tui] status_line_provider = { server = "other-hud", tool = "statusline" }`（以及 `"default"` 无冲突用例）
- **WHEN** 依次执行不带 `--replace` 的 `wire --host codex`、带 `--replace` 的 `wire --host codex`、以及 `unwire --host codex`
- **THEN** 首次 `wire` 返回 `ErrForeignStatusLine`（CLI 退出码 `3`）且原文件逐字节未改；`--replace` 后注释/空行/`[profiles.work]`/`0600` 均完好保留且 `BurntSushi/toml` 解析结果包含 `[mcp_servers.agent-hud]`、`features.tui_extensions_statusline=true` 与 `tui.status_line_provider={server="agent-hud", tool="statusline"}`；`unwire` 后精准恢复第三方 `other-hud` provider、删除 `[mcp_servers.agent-hud]` 且注释完好；若用户事后改为第三方 provider 再执行 `unwire` 则返回 `3`；`"default"` 不触发冲突

#### Scenario: 解绑无法删净自有键时拒绝，备份无法放回时提示

- **GIVEN** ① 已 `wire --replace`（存在 provider 备份），随后用户把 `tui` 改写为含多数组元素的行内表：`tui = { status_line_provider = { server = "agent-hud", tool = "statusline" }, status_line = [\n  "model",\n] }`，并保留 `[mcp_servers.agent-hud]`；② 同样已 `wire --replace`，随后用户把 `tui` 改为标量 `tui = "x"`
- **WHEN** 分别执行 `unwire --host codex`
- **THEN** 用例 ① 返回错误（非 `0`）、`config.toml` 逐字节不变、备份仍在，错误信息点名 `status_line_provider`；用例 ② 返回 `0`，agent-hud 的 provider 与 `[mcp_servers.agent-hud]` 均被移除，`tui = "x"` 原样保留，备份保留且 stderr 以 `warning:` 开头、包含备份路径

#### Scenario: 含多行字符串假表头、引号表头/子表/点分键及损坏 TOML 防护

- **GIVEN** ① 合法 `config.toml` 含 `instructions = """\n[tui]\nstatus_line_provider = "fake"\n"""`、子表 `[tui.status_line_provider]`、`[mcp_servers."agent-hud"]`（含 `enabled = false`）与顶层点分键；② 语法损坏的 `config.toml`
- **WHEN** 分别执行 `Inspect("codex")` 与 `wire --host codex --replace`
- **THEN** ① `enabled = false` 时 `Inspect` 判定 `Wired=false`；`wire` 后多行字符串逐字保留不受干扰，旧子表与引号表头被安全更新且二次解析校验通过；② 损坏 TOML 拒绝写入并返回解析错误，原文件不受损

## MODIFIED Requirements

### Requirement: 统一 CLI 渲染、预览、绑定与诊断（扩展 `--host codex` 与 `--format`）

`render`、`preview`、`wire`/`unwire` 与 `doctor` SHALL 在保留 `claude`/`agy`/`pi` 全部既有行为基础上新增 `codex` 宿主支持，并为 `render`/`preview` 提供 `--format ansi|uitree` 输出切换；`skills/hud/SKILL.md` 同步补充 Codex 安装、绑定与 `/statusline` 启用指引。

- `render --host codex` 默认采用 `uitree` 格式（`claude`/`agy`/`pi` 维持 `ansi`），支持 `--format ansi|uitree` 显式覆盖；非法 `--format` 降级回默认格式并始终保持退出码 `0`。
- `preview --host codex` 内置样例状态包含 `HostVersion="0.174.0"`，默认采用 `ansi` 终端预览，支持 `--format uitree` 输出含 `col` 根的样例 `UiTree` JSON，非法 `--format` 返回退出码 `2`。
- `doctor --host all` 依次诊断 `claude`、`agy`、`pi`、`codex` 四个宿主并对每个目标宿主执行冒烟渲染（`codex` 校验非空合法 `UiTree` JSON）。

#### Scenario: render 与 preview 支持 --host codex 及 ansi/uitree 输出切换

- **GIVEN** 有效 `agent-hud` CLI 运行器
- **WHEN** 分别运行 `render --host codex`、`render --host codex --format ansi`、`render --host codex --format bad`、`preview --host codex --width 120`、`preview --host codex --format uitree` 与 `preview --host codex --format bad`
- **THEN** 三次 `render` 均退出码 `0`（默认与非法 format 输出合法 `UiTree` JSON，`--format ansi` 输出终端 ANSI）；`preview` 默认输出终端 ANSI、`--format uitree` 输出含 `col` 根的合法 `UiTree` JSON、非法 format 退出码 `2`

#### Scenario: doctor --host all 与 --host codex 覆盖四宿主及特性开关状态提示

- **GIVEN** 隔离环境下配置了 `CODEX_HOME/config.toml`（场景 A：已完整 `wire --host codex`；场景 B：仅注册 `[mcp_servers.agent-hud]` 与 `status_line_provider` 但 `features.tui_extensions_statusline = false` 或 `enabled = false`）
- **WHEN** 分别执行 `doctor --host all --json` 与 `doctor --host codex --json`
- **THEN** `hosts` 包含 `claude`/`agy`/`pi`/`codex` 四项且 `smokeRenderOk == true`；场景 A 中 `codex.wired == true`；场景 B 中 `codex.wired == false` 且 `codex.statusMessage` 明确提示缺少 `features.tui_extensions_statusline` 或 MCP server 已禁用
