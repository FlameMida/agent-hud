<p align="right">
  <a href="./README.md">English</a> · <strong>简体中文</strong> · <a href="./README.zh-TW.md">繁體中文</a> · <a href="./README.ja.md">日本語</a> · <a href="./README.ko.md">한국어</a>
</p>

<p align="center">
  <img src="./assets/readme/zh-CN/hero.svg" width="100%" alt="agent-hud — 不同的编程助手，同一套终端状态栏。支持扩展宿主适配器。">
</p>

**`agent-hud`** 为你常用的终端 AI 编程助手提供一套统一、极速、高度可定制的模块化 HUD 状态栏——基于**单文件零外部依赖静态 Go 二进制**（约 `7.4 MB`，`CGO_ENABLED=0`，覆盖 6 大平台），**渲染热路径零同步网络**（后台异步价格目录/配额刷新默认开启，可通过 `behavior.offline` 或 `AGENT_HUD_OFFLINE` 一键离线关闭）、**零额外刷新 Token 消耗**。

无需再为 **Claude Code**、**Antigravity CLI (`agy`)**、**Pi** 与 **Codex CLI** 分别维护四套互不兼容的状态栏脚本：通过交互式全屏 TUI（`agent-hud config`）或保留注释的 JSONC（`~/.config/agent-hud/config.jsonc`）配置一次，即可在全部宿主端获得一致的分层版面、正交进度条、跨端配额/费用共享与五语界面体验。

---

<p align="center">
  <img src="./assets/readme/zh-CN/section-01.svg" width="100%" alt="01 — 多宿主演示，含 full 预设实机截图、配置工作室和会话检查器。">
</p>

以下全部为本机 iTerm2 实机启动 **`full`** 默认预设的真实界面截图，覆盖当前支持的全部 4 个 Agent CLI 及交互式 TUI 工具。

### Claude Code

<p align="center">
  <img src="./assets/readme/screenshots/zh-CN/claude-full.png" width="100%" alt="Claude Code 实机启动 agent-hud full 预设效果，展示模型、上下文进度条、可点击项目链接、Git 状态、耗时与会话/当日费用。">
</p>

基于短进程 ANSI 管道（`stdin -> stdout`），实时呈现当前模型、上下文进度条与精确分数、可点击项目目录链接、只读无锁 Git 状态，以及右对齐的会话耗时与本地离线日费用账本。

### Antigravity CLI (`agy`)

<p align="center">
  <img src="./assets/readme/screenshots/zh-CN/agy-full.png" width="100%" alt="Antigravity CLI 实机启动 agent-hud full 预设效果，展示运行模式、模型、上下文进度条以及按系列成组显示的 Gemini 5h/7d 与 3P 5h/7d 配额。">
</p>

自动归一化 Agy 的剩余比例（`remaining_fraction`）配额语义，将 **`Gemini 5h / 7d`** 与 **`3P 5h / 7d`** 分别成组并排展示，附带精确重置倒计时，并自动消除模型名称中的重复思考等级后缀。

### Pi Coding Agent

<p align="center">
  <img src="./assets/readme/screenshots/zh-CN/pi-full.png" width="100%" alt="Pi Coding Agent 实机启动 agent-hud full 预设效果，通过零依赖 TS 薄桥接与随会话启停的本地伴生 Socket Daemon 渲染。">
</p>

零外部依赖的轻量 TypeScript 扩展通过本地伴生 Socket Daemon 异步通信（随 Pi 会话自动拉起、关窗空闲后自动退出，无常驻残留），并对输出行做严格列宽裁剪防止终端折行崩溃。

### Codex CLI (`v0.174+`)

<p align="center">
  <img src="./assets/readme/screenshots/zh-CN/codex-full.png" width="100%" alt="Codex CLI v0.174+ 实机启动 agent-hud full 预设效果，以原生 MCP UiTree 多行状态栏渲染且零刷新 Token。">
</p>

内置 `agent-hud mcp` stdio 服务，按 Codex 版本自动门控输出多行原生 **`UiTree` JSON**（通过 `resources/read` 绕开大模型，刷新过程零 Token 消耗），默认自适应终端语义配色并保持清晰留白间距。

### 全屏 TUI 配置工作室（`agent-hud config`）与会话详情检查器（`agent-hud -p`）

<details open>
<summary><strong>Config Studio — 顶部双宽度实时预览（Wide 120 + Narrow 80）与五语即时切换</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/zh-CN/studio-tui.png" width="100%" alt="agent-hud Config Studio 全屏 TUI 截图，展示 Wide 120 与 Narrow 80 双宽度实时预览、7 分区设置、五种语言切换与底部固定快捷键栏。">
</p>
</details>

<details>
<summary><strong>Session Inspector（<code>agent-hud -p</code>）— 跨宿主会话切换、去重配额快照与系统内存</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/zh-CN/inspect-popup.png" width="100%" alt="agent-hud Session Inspector 详情检查弹窗截图，展示 4 个宿主会话切换、去重后的 provider 与 Agy 配额快照、费用账本与可读 GB 系统内存。">
</p>
</details>

---

<p align="center">
  <img src="./assets/readme/zh-CN/section-02.svg" width="100%" alt="02 — 各 Agent 安装方式，优先原生插件安装并提供独立二进制兜底方案。">
</p>

全部 4 个宿主均支持通过**各自原生插件/包机制**直接安装，也支持通过独立静态二进制一键绑定。`agent-hud` **绝不静默覆盖**你原有的第三方 `statusLine` / `status_line_provider` 配置——替换前会要求显式确认并自动备份，`unwire` 时可无损还原。

> **跨平台独立安装与自动 `PATH` 接入**：
> - **Linux / macOS**：`./scripts/install.sh`（传入 `--no-modify-path` 或设置 `AGENT_HUD_NO_MODIFY_PATH=1` 可跳过 `PATH` 接入；附加 `--wire <host>` 可顺带绑定宿主）
> - **Windows（PowerShell）**：`.\scripts\install.ps1`（传入 `-NoModifyPath` 或设置 `AGENT_HUD_NO_MODIFY_PATH=1` 可跳过用户级 `PATH` 接入；附加 `-Wire <host>` 可顺带绑定宿主）
> - 两个脚本都会将二进制稳定落盘至 `${XDG_DATA_HOME:-~/.local/share}/agent-hud/bin/agent-hud`（Windows：`%LOCALAPPDATA%\agent-hud\data\bin\agent-hud.exe`），并自动调用 `agent-hud path install` 接入用户级 `PATH`，后续可通过 `agent-hud path uninstall` 或 `agent-hud uninstall --apply --purge-binary --confirm-purge` 可逆撤销。

### 1. Claude Code

```sh
# 方式 A：通过 Claude Code 原生插件市场安装（推荐）
/plugin install agent-hud --marketplace FlameMida/agent-hud

# 方式 B：独立安装二进制并安全绑定
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host claude
```

> 若 `~/.claude/settings.json` 中已存在第三方 `statusLine`，`wire` 默认返回退出码 `3` 以保护现有配置；追加 `--replace`（或使用 `agent-hud setup`）可在自动备份后安全切换。

### 2. Antigravity CLI (`agy`)

```sh
# 方式 A：通过 Agy 原生插件安装（推荐）
agy plugin install https://github.com/FlameMida/agent-hud

# 方式 B：独立安装二进制并安全绑定
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host agy
```

### 3. Pi Coding Agent

```sh
# 方式 A：通过 Pi 原生包安装（推荐）
pi install npm:agent-hud
# 或直接从 GitHub 仓库安装：
pi install git:github.com/FlameMida/agent-hud

# 方式 B：将本地克隆目录安全绑定到 ~/.pi/agent/settings.json
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host pi --package-dir "$(pwd)"
```

### 4. Codex CLI (`v0.174+`)

```sh
# 方式 A：通过 Codex 原生插件市场安装（推荐）
codex plugin marketplace add https://github.com/FlameMida/agent-hud
codex plugin add agent-hud@agent-hud

# 方式 B：独立安装二进制并安全写入 ~/.codex/config.toml
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host codex
```

> `wire --host codex` 在读写 `~/.codex/config.toml` 前后会做双向 TOML 语法校验，自动开启 `features.tui_extensions_statusline` 与 `[mcp_servers.agent-hud]`，同时完整保留文件注释与既有配置。

### 首次引导配置与环境体检

以下命令直接在你的**终端 Shell** 中运行（无需加 `/`）：

```sh
# 启动 5 步交互式引导向导（自动探测已安装宿主并安全绑定）
agent-hud setup

# 随时打开全屏图形化 Config Studio 调整布局、配色与模块
agent-hud config

# 检查全部宿主探测状态、绑定健康度、受管 PATH 与缓存更新状态（零网络）
agent-hud doctor

# 手动检查或立即升级（默认在后台静默自动更新，可通过 update.mode 切换 auto / notify / off）
agent-hud update --check
agent-hud update

# 独立查看、接入或撤销用户级 PATH 配置
agent-hud path status
agent-hud path install    # 或：agent-hud path uninstall

# 一键安全解绑，并自动恢复备份的原第三方状态栏
agent-hud unwire --host <claude|agy|pi|codex>
```

> **想直接在 Agent 对话框内配置？** 全宿主统一支持斜杠命令 **`/agent-hud`**（例如 `/agent-hud`、`/agent-hud setup`、`/agent-hud preview 80`，或直接用自然语言切换预设/进度条样式/语言）；在 **Pi** 中还支持 `/agent-hud footer|below|above|off|status|reload` 实时切换槽位或开关。

---

<p align="center">
  <img src="./assets/readme/zh-CN/section-03.svg" width="100%" alt="03 — agent-hud 核心功能介绍与六边形端口适配器架构。">
</p>

<p align="center">
  <img src="./assets/readme/zh-CN/architecture.svg" width="100%" alt="宿主适配器接入共享渲染内核，经过并发采集与二维布局后，输出 ANSI 真彩色或 Codex UiTree JSON。">
</p>

### 核心功能一览

| 能力维度 | 详细说明 |
| :--- | :--- |
| **四端统一归一化内核** | 统一抹平宿主间相反的配额语义（已用百分比 vs 剩余比例）、终端宽度预算及三种通信范式（ANSI 子进程、伴生 Socket Daemon、MCP `UiTree`）；`render` 在畸形输入或探针超时下始终优雅降级并以 `0` 退出。 |
| **18 个可插拔模块与 4 套预设** | 内置 `status`、`model`、`context`、`project`、`git`、`duration`、`cost`、`quota`、`cache`、`tokens`、`speed`、`tools`、`agents`、`tasks`、`mcp`、`environment`、`session`、`memory` 及全局自定义命令模块 `customSegments`；提供 `full`（3 行）、`compact`（2 行）、`minimal`（1 行）、`zen` 四套预设，支持 `<100` 列窄屏自动裁剪与空行自动折叠。 |
| **数值与进度条正交组合** | 所有比例型模块（`context`、`quota`、`cache`、`memory`）均支持 `valueFormat`（`percent` · `fraction` 如 `100k/1M` · `both` · `none`）× `barStyle`（`bar` `█░` · `blocks` `▰▱` · `squares` `■` · `none`）正交自由组合，支持全局默认与单模块覆写。 |
| **全套交互式 TUI 工具链** | `agent-hud setup`（5 步 Huh v2 引导向导）、`agent-hud config`（Bubble Tea v2 全屏配置工作室，含 Wide 120 + Narrow 80 + 4 宿主 + UiTree 实时预览与 `[a]` 负载动画）、`agent-hud -p`（单键退出的会话详情检查弹窗，支持 1s 自动轮询与 `--json`/`--plain` 导出）。 |
| **无损 JSONC 与供应链安全** | 基于 `hujson` CST 保留注释无损回写，具备独占文件锁 + SHA-256 乐观锁并发冲突检测、每次写入前自动保存 `.undo.jsonc` 一键回滚、配套 IDE 自动补全 Schema（`schemas/config.schema.json`），并严格禁止项目级 `.agent-hud.jsonc` 声明或覆盖可执行 `customSegments` 命令。 |
| **五语内置与东亚宽字符对齐** | 编译期内嵌 `en`、`zh-CN`、`zh-TW`、`ja`、`ko` 完整词条，覆盖 HUD 与全部 TUI 界面；支持界面语言 `locale` 与状态栏短标签 `hudLocale` 解耦；支持 `~/.config/agent-hud/locales/*.json` 外部词条扩展，并采用 `rivo/uniseg` 精确计算中日韩及 Emoji 终端列宽。 |
| **零依赖静态高性能与静默自更新** | 纯静态 Go 1.27（`CGO_ENABLED=0`，6 平台约 7.1–7.9 MB），热点路径基于 `encoding/json/v2` + `jsontext` 流式解码与强类型 `UiTree` 编码，搭配增量 JSONL 游标与只读无锁 Git 探针；渲染热路径零同步网络等待，支持一键离线（`behavior.offline` / `AGENT_HUD_OFFLINE`）与基于官方 GitHub 锚定四重校验的静默自更新（全局 `update.mode`: `auto` \| `notify` \| `off`，`update.checkIntervalHours`: `1..168`，默认 `24`）。 |

### 内置预设布局对照

<p align="center">
  <img src="./assets/readme/zh-CN/presets.svg" width="100%" alt="agent-hud 四套内置预设（full 3 行、compact 2 行、minimal 1 行、zen 1 行）模块行号对照表与窄屏自动隐藏说明。">
</p>

### 常用 CLI 命令速查

| 命令 | 用途 |
| :--- | :--- |
| `agent-hud setup [--no-modify-path]` | 5 步交互式引导向导（实时预览、自动接入受管 `PATH` 与安全宿主绑定） |
| `agent-hud init --detect\|--apply [--no-modify-path]` | 无头 `--json` 初始化探测、稳定二进制/`PATH` 落盘与幂等宿主绑定 |
| `agent-hud path <status\|install\|uninstall> [--no-modify-path]` | 跨平台用户级 `PATH` 接入与可逆卸载（POSIX 软链 + 标记块，Windows `HKCU\Environment\Path`） |
| `agent-hud update [--check] [--force] [--offline] [--json]` | 基于官方 GitHub `checksums.txt` 四重校验的静默/手动自更新（受 `update.mode` 与 `update.checkIntervalHours` 控制） |
| `agent-hud config [--project] [--wizard]` | 全屏 Config Studio（也支持 `get`/`set`/`unset`/`undo`/`reset`/`schema` 命令行管理） |
| `agent-hud inspect` / `agent-hud -p` | 查看未截断的完整会话详情弹窗（支持 `--sessions`、`--json`、`--plain`） |
| `agent-hud sync [--target all\|pricing\|quota] [--force] [--json]` | 手动或后台同步本地价格目录与 Agy 配额快照（配置 `behavior.offline` 或 `AGENT_HUD_OFFLINE=1` 时一键跳过） |
| `agent-hud preview [--host <h>] [--width <n>]` | 离线预览任意宿主、列宽、预设、语言或 `--format uitree` |
| `agent-hud wire / unwire --host <h>` | 事务式宿主绑定与解绑（自动备份与还原） |
| `agent-hud doctor [--fix] [--host all] [--json]` | 零网络诊断宿主、绑定状态、受管 `PATH` 与缓存更新摘要，并支持安全 `--fix` 自愈 |
| `agent-hud render --host <h>` | 由 Claude Code / Agy 自动调用的热路径状态栏渲染器 |
| `agent-hud daemon` / `agent-hud mcp` | Pi 伴生 Socket 守护进程与 Codex stdio MCP `UiTree` 服务 |

---

<p align="center">
  <img src="./assets/readme/zh-CN/section-04.svg" width="100%" alt="04 — 鸣谢与参考项目。">
</p>

`agent-hud` 的设计与实现深度受益于以下优秀的开源状态栏项目与 Go 生态基础库，在此致以诚挚感谢：

- **[jarrodwatts/claude-hud](https://github.com/jarrodwatts/claude-hud)** — 本项目核心交互范本，启发了三行分层全景式布局、增量会话日志采集与离线日费用账本理念。
- **[linbo0518/antigravity-hud](https://github.com/linbo0518/antigravity-hud)** 与 **[ifelseboyxx/agy-hud](https://github.com/ifelseboyxx/agy-hud)** — 为 Antigravity CLI (`agy`) 的剩余比例配额语义（`remaining_fraction`）、重置倒计时与多桶展示提供了重要参考。
- **Pi 与 Codex 状态栏生态** — 参考了 `pi-shannon-statusline`、`@earendil-works/pi-coding-agent` / `@mariozechner/pi-coding-agent` 扩展机制，以及 OpenAI Codex CLI 原生 MCP `UiTree` 状态栏协议规范。
- **核心 Go 与 TUI 生态库** — 感谢 [Charm Bracelet（`bubbletea`、`lipgloss`、`bubbles`、`huh` v2）](https://charm.sh/)、[tailscale/hujson](https://github.com/tailscale/hujson)、[BurntSushi/toml](https://github.com/BurntSushi/toml)、[rivo/uniseg](https://github.com/rivo/uniseg) 与 [Microsoft/go-winio](https://github.com/Microsoft/go-winio)。

---

<p align="center">
  <img src="./assets/readme/zh-CN/section-05.svg" width="100%" alt="05 — 贡献与反馈指南。">
</p>

非常欢迎提交 Bug 反馈、功能建议、多语言翻译校对以及新的 Agent CLI 宿主适配器！

### 问题反馈与建议

- **提交 Bug**：请在 GitHub Issue 中附上操作系统、终端模拟器、Agent CLI 版本号，以及脱敏后的 `agent-hud doctor --json` 诊断输出。
- **新功能 / 新宿主适配**：建议附上目标 Agent CLI 的状态栏接入方式（子进程管道 / 扩展 IPC / MCP）与脱敏后的示例负载结构，方便设计干净的 `HostNormalizer` 适配器。

### 本地开发与提交 PR

本地构建需要 **Go 1.27+**，全部单测、架构边界检查与跨平台发布构建均在 `CGO_ENABLED=0` 下完成：

```sh
# 1. 运行全量竞态测试（包含 AST 六边形架构边界守护测试）
CGO_ENABLED=0 go test -race ./...

# 2. 运行静态代码检查
CGO_ENABLED=0 go vet ./...

# 3. 校验 6 平台纯静态发布包编译（darwin/linux/windows × arm64/amd64）
make build-all

# 4. 运行核心 JSON / UiTree 热点微基准测试
CGO_ENABLED=0 go test -cpu=1 -run=^$ -bench=. -benchmem -count=5 \
  ./internal/adapter/outbound/collector/transcript \
  ./internal/adapter/outbound/emitter/uitree
```

**代码架构约定**：
- 严格遵循单向六边形依赖（`cmd -> adapter -> app -> port -> domain`）：`domain`、`port`、`app` 禁止反向依赖 `adapter` 或 `charm.land/*`（由 `TestASTArchitectureBoundaries` 自动守卫）。
- `internal/` 下禁止包级 `init()`，所有依赖通过构造函数显式注入。
- `render` 热路径保持零同步网络等待与强容错（畸形输入或探针超时必须优雅降级并以退出码 `0` 返回）；价格目录与配额同步仅在脱离后台进程异步执行并严格遵循 `behavior.offline` / `AGENT_HUD_OFFLINE`。
- 贡献新语言包：在 `internal/adapter/outbound/i18n/locales/` 新增 JSON 词条（本地也可先在 `~/.config/agent-hud/locales/<tag>.json` 实时测试）。

---

<p align="center">
  本项目采用 <a href="./LICENSE"><strong>GNU General Public License v3.0 (GPLv3)</strong></a> 开源。
</p>
