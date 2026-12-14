# agent-hud 核心引擎与 Claude/Agy 原生插件（core-and-subproc-hosts）设计

## 目标与成功标准

> 原始需求：见总路线图 [.spec-dev/roadmaps/2026-12-07-01-agent-hud.md](../../roadmaps/2026-12-07-01-agent-hud.md)

作为 `agent-hud` 路线图的第 1 个基础子项目，采用 **DDD 六边形端口适配器架构（Ports & Adapters）** 构建零外部运行时依赖的 Go 单文件静态二进制内核，统一采集与归一化多 Agent 会话状态、提供高度可定制的多行/窄屏排版与正交数值/柱状图呈现、支持 JSONC 结构化配置与五语运行时国际化，并通过原生插件与 GitHub 安装兜底率先打通 **Claude Code** 与 **Antigravity CLI (`agy`)** 双端自动拉起渲染。

**成功标准**：
1. `CGO_ENABLED=0` 编译的单一 `agent-hud` 二进制按 `cmd/agent-hud` + `internal/{domain,port,app,adapter}` 六边形分层组织（`domain` 层通过 AST 架构测试门禁保证零外部 IO 与适配器反向依赖），在无 Node/Python/jq 依赖下处理 `claude` 与 `agy` 的 `stdin` JSON，热缓存命中单次渲染耗时 `< 30ms`，且在任意异常输入或探针超时下均以退出码 `0` 返回。
2. 支持 4 套内置布局预设（默认 `full` 三行分层全景式，及 `compact`、`minimal`、`zen`）、18 个内置可插拔模块与全局受控 `customSegments`、二维左右对齐行编排（`layout.rows`）、可配列宽断点的 `narrow` 覆盖、语义颜色槽（16/256/`#RRGGBB`）、图标风格（`nerd`/`unicode`/`ascii`）及比例指标的正交 `valueFormat × barStyle` 呈现（`percent`/`fraction` 如 `100k/1M`/`both`/`none` × `none`/`bar`/`blocks`）。
3. 支持全局 `config.jsonc` 与项目级 `.agent-hud.jsonc` 叠加（随附 JSON Schema），CLI 修改配置时 100% 保留手写注释与空行，支持 `undo` 一键回滚，并拦截项目级配置中的可执行命令定义。
4. 内置 `en`、`zh-CN`、`zh-TW`、`ja`、`ko` 五语词条并支持外部 `locales/*.json` 扩展，支持全局语言（`locale`）与状态栏短标签语言（`hudLocale`）独立配置，且中日韩与 Emoji 双宽字符在对齐与截断时绝不超出宿主可用列宽。
5. 同一仓库同时通过 `claude plugin validate`（`.claude-plugin/`）与 `agy plugin validate`（`.antigravity-plugin/`），支持双端原生插件安装与 `git clone` 兜底安装，提供带所有权备份保护的 `wire` / `unwire` 及配套 `/hud` Skill。

## 非目标

- **不包含 Pi 进程内扩展与本地 Socket 伴生守护进程**：归属路线图子项目 `#2 daemon-and-pi-adapter`（届时仅在 `internal/adapter/inbound/daemon` 与 `adapters/pi/` 新增适配器）。
- **不包含 Codex CLI MCP 状态栏服务与 `UiTree` JSON 发射器**：归属路线图子项目 `#3 codex-mcp-adapter`（届时仅在 `internal/adapter/inbound/mcp` 与 `internal/adapter/outbound/emitter/uitree` 新增适配器，直接消费本子项目的 `domain/layout.LayoutIR`）。
- **不包含交互式全屏引导向导、图形化实时预览 TUI 配置器与溢出弹窗**：归属路线图子项目 `#4 tui-configurator`（届时仅在 `internal/adapter/inbound/tui` 新增入站适配器；本子项目提供确定性 CLI 配置命令与 `/hud` Skill 对话配置）。
- **不可接受的结果**：`internal/domain` 引入文件/网络/子进程 IO 或依赖 `internal/adapter`；`render` 热路径发起任何网络请求或读取宿主未公开私有 SQLite/Protobuf；`render` 返回非 `0` 退出码或残留 `.git/index.lock`；执行项目级 `.agent-hud.jsonc` 中的外部命令；向终端透传未消毒控制序列；未经 `--replace` 覆盖第三方 `statusLine`；或修改 `config.jsonc` 洗掉用户注释。

## 关键决策

- **内核语言与标准目录约定**：采用 Go（`CGO_ENABLED=0`）跨 6 平台（`darwin/linux/windows` × `arm64/x64`）编译单二进制 —— **来源：用户明确决定**。统一使用平台标准目录（不依赖宿主子进程未必注入的插件环境变量）：配置 `${XDG_CONFIG_HOME:-~/.config}/agent-hud/`、缓存与跨端快照 `${XDG_CACHE_HOME:-~/.cache}/agent-hud/`、稳定二进制与备份 `${XDG_DATA_HOME:-~/.local/share}/agent-hud/`（Windows 统一位于 `%LOCALAPPDATA%\agent-hud\` 对应子目录，目录 `0700` / 文件 `0600`） —— **来源：授权范围内的代理选择**。
- **DDD 六边形端口适配器分层与手工构造函数注入**：采用 `cmd/agent-hud`（唯一组合根）+ `internal/domain`（纯领域聚合、值对象与排版规则，零 IO）+ `internal/port`（入站用例契约与消费方拥有的出站端口接口）+ `internal/app`（用例编排与超时/降级协调）+ `internal/adapter/{inbound,outbound}`（CLI、宿主归一化、采集器、缓存、JSONC 存储、i18n 与 ANSI 发射器）；在 `cmd/agent-hud` 采用手工构造函数显式依赖注入（禁用 `init()` 隐式全局状态、零第三方 DI 容器反射或代码生成开销） —— **来源：用户明确决定**，详见 [ADR-0001](../../adr/0001-go-hexagonal-core-with-host-shims.md)。
- **运行生命周期**：宿主启动/刷新时自动拉起 `agent-hud render`，“画完即退、后台零驻留”，跨轮状态走本地原子缓存与跨端快照文件 —— **来源：用户明确决定**。
- **两阶段渲染管线（`LayoutIR` 领域值对象解耦）**：`internal/domain/layout` 先产出不含终端转义码的抽象排版树 `LayoutIR`（`Col` / `Row{Left,Right}` / `Segment` / `MetricBar` / `Badge` / `Text` / `Link`），再交由出站端口 `port.TargetEmitter` 的 `AnsiEmitter` 实现输出 SGR/OSC-8 文本 —— **来源：代理选择**，详见 [ADR-0002](../../adr/0002-two-stage-layout-ir-pipeline.md)。
- **无歧义二维行编排模型（`layout.rows`）**：采用二维行结构 `rows: Array<{ left: string[], right?: string[] }>`（单数组元素简写等价于仅 `left`）统一表达行序、多模块同行拼合与同行左右两端对齐；窄屏配置 `narrow: { breakpoint: 100, rows?: [...], hideSegments?: [...] }` 支持直接按 ID 裁剪或整套替换窄屏行矩阵 —— **来源：代理选择**。
- **JSONC 注释保留回写与安全隔离**：采用 `config.jsonc` + `.agent-hud.jsonc`（附 `schemas/config.schema.json`），出站存储适配器使用 `github.com/tailscale/hujson` 做 CST 保留注释修改并写前备份 `config.undo.jsonc`；领域规则在合并项目级 `.agent-hud.jsonc` 时强制剥离并报告任何 `customSegments` 命令定义 —— **来源：用户明确决定**，详见 [ADR-0003](../../adr/0003-jsonc-lossless-config-and-project-command-guard.md)。
- **正交数值与柱状图呈现（`MetricDisplaySpec`）**：比例/容量模块（`context`、`quota`、`cache`、`memory`）统一支持 `valueFormat`（`"percent"` | `"fraction"` 如 `100k/1M` | `"both"` | `"none"`）× `barStyle`（`"none"` | `"bar"` 连续进度条 `█░` | `"blocks"` 分格阶梯柱 `▰▱`；`theme.icons="ascii"` 时退化为 `#-`）；当模块缺失总容量分母（如仅含百分比的 `quota` 或 `cache`）被设为 `fraction`/`both` 时，领域格式化规则自动回退为 `percent`（或剩余次数 `N left`） —— **来源：用户明确决定**（缺失分母回退与 ASCII 字符为代理选择）。
- **数据源与跨会话费用账本**：严格只读宿主 `stdin`、增量 `transcript.jsonl`、安全只读 `git`/`jj`（`-c core.fsmonitor=false -c protocol.allow=never --no-optional-locks` + `diff-index`）及本地配额/费用快照，零网络请求、不读宿主私有 DB —— **来源：用户明确决定**。`cost` 模块支持 `showDaily`（默认 `true`）与 `showWeekly`（默认 `false`），基于内存中已解析的 `stdin` 费用字段以 30s 节流原子更新本地 `daily-cost.json` 账本 —— **来源：参照 `claude-hud` 范本的代理选择**。
- **五语 i18n 与东亚字宽对齐**：`internal/adapter/outbound/i18n` 通过 `//go:embed` + `nicksnyder/go-i18n/v2` 内嵌 `en`、`zh-CN`、`zh-TW`、`ja`、`ko` 并支持 `locales/*.json` 外部扩展；拆分 `locale` 与 `hudLocale`（默认 `"inherit"`）；采用纯计算库 `rivo/uniseg` 按字素簇与东亚字符列宽计算排版 —— **来源：用户明确决定**。
- **双通道二进制落地、直绑与版本同步**：提供 `package.json` `optionalDependencies` 6 平台预编译包 + `scripts/ensure-binary.{sh,ps1}`（GitHub Releases 下载 + 内置 SHA-256 强校验 + 离线 `go build ./cmd/agent-hud` 兜底）复制到稳定数据目录 `bin/agent-hud`；`wire` 将该原生二进制绝对路径（含空格安全引号）直接写入宿主 `settings.json`；插件升级后通过 `/hud`、`doctor` 及轻量 `SessionStart` 钩子比对版本号自动同步更新 —— **来源：宿主契约约束 + 代理选择**。
  > **延后说明（2026-12-07 用户确认）**：插件 `SessionStart` 自动版本同步钩子及 `doctor` 主动下载更新暂不补做、延后至后续迭代；现阶段版本安装与升级同步由 `scripts/ensure-binary.{sh,ps1}` 与 `/hud` Skill 承担。
- **公开 CLI 契约（入站适配器 `internal/adapter/inbound/cli`）**：
  1. `agent-hud render --host <claude|agy> [--width <cols>] [--config <path>]`：读 `stdin` JSON，写消毒 ANSI 文本至 `stdout`。`stdin` 超时（`>250ms` 无首字节）/损坏、探针超时或配置语法错误时降级渲染（配置语法损坏在末行附加 `. Type /hud to fix config`），退出码恒为 `0`。
  2. `agent-hud preview [--host <claude|agy>] [--width <cols>] [--preset <name>] [--locale <tag>]`：用内置样例状态输出真实渲染预览；非法参数返回退出码 `2`。
  3. `agent-hud config <get [path] | set path=val... | unset path... | undo | reset | schema> [--project]`：校验 Schema 并无损保留注释更新配置；未知键、类型错误或尝试在 `--project` 写 `customSegments` 时拒绝写入、保持原文件不变并向 `stderr` 报错，退出码 `2`。
  4. `agent-hud wire --host <claude|agy> [--replace]` / `agent-hud unwire --host <claude|agy>`：文件锁下校验所有权、备份原配置并原子更新宿主 `settings.json`（保留软链与 `0600` 权限）；若存在非 `agent-hud` 的 `statusLine` 且无 `--replace`，拒绝修改并返回退出码 `3`。
  5. `agent-hud doctor [--host <claude|agy|all>] [--json]`：检查并同步二进制版本、校验宿主绑定、配置语法、项目级安全告警与渲染冒烟；存在阻塞故障返回退出码 `1`。
- **界面定稿与组件映射契约**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
|---|---|---|---|---|---|
| [assets/final-hud-v1/index.html](assets/final-hud-v1/index.html)（产物 SHA-256: `ce1828902cdf96778fc59404827e90f0c8e21921e18cb99259cf9d7bbd9e97b7`；源屏 `final-hud-v1.html` SHA-256: `982a10ad01cc841875fb48bc78a78aefafd4af8718c721e1c2079ffadaae2442`；[manifest.json](assets/final-hud-v1/manifest.json)） | 终端 Agent CLI 用户；120 列宽屏与 80 列窄屏（`<100` 断点）；活跃 3 行态、临界红告警与待确认态、空闲折叠与配置错误降级态、4 档预设及五语/ASCII 模式 | Go `LayoutIR -> AnsiEmitter` 等价演示，详见 [final-hud-v1-mapping.md](assets/final-hud-v1-mapping.md) | 采纳方案 A（三行分层全景式）作为默认 `full` 预设；对应下方二维行编排、正交指标呈现与五语排版 Requirements | 原型顶部切换按钮与会话数值为静态演示输入；真实数据由 `HostNormalizer` 与各出站 `Collector` 实时提供 | 浏览器绑定确认事件（`01-hud-visual-style-v2.html` `binding_verified: true`, choice `"a"`）及用户对话确认批准 `final-hud-v1` |

## 方案设计

### 1. DDD 六边形架构目录结构与依赖规则

依赖箭头严格单向朝内：`cmd/agent-hud` ──► `internal/adapter` ──► `internal/app` ──► `internal/port` ──► `internal/domain`。

```text
agent-hud/
├── cmd/
│   └── agent-hud/
│       └── main.go                      # 组合根：手工构造函数显式装配 Adapter 与 App UseCase
├── internal/
│   ├── domain/                          # 纯领域层（0 外部 IO/OS/exec/文件依赖，可纯内存微秒级单测）
│   │   ├── hud/                         # CanonicalState 聚合、QuotaBucket/MetricRatio/CostSummary 值对象
│   │   ├── config/                      # Profile 聚合、Preset 定义、Theme/Threshold 值对象、项目级安全合并规则
│   │   └── layout/                      # LayoutIR 值对象树、二维行左右对齐、窄屏裁剪与无分母回退纯函数服务
│   ├── port/                            # 端口契约层（由 domain 值对象签名，无具体基础设施类型泄漏）
│   │   ├── inbound.go                   # RenderUseCase, PreviewUseCase, ConfigUseCase, WireUseCase, DoctorUseCase
│   │   └── outbound.go                  # HostNormalizer, Collector, TargetEmitter, ConfigStore, CacheStore, LedgerStore, HostSettingsStore, Translator
│   ├── app/                             # 应用编排层（协调端口、前置模块裁剪、并发超时控制与零失败回退）
│   │   ├── render_service.go            # 宽度解析 -> 配置激活集裁剪 -> 并发运行 Collector -> LayoutBuilder -> Emitter
│   │   ├── config_service.go            # Get / Set / Unset / Undo / Reset / Schema 编排
│   │   ├── wire_service.go              # Ownership 校验、备份与绑定/解绑事务协调
│   │   └── doctor_service.go            # 环境、版本同步、配置与冒烟诊断编排
│   └── adapter/                         # 内外适配器层（隔离全部系统调用、第三方格式与宿主协议差异）
│       ├── inbound/
│       │   └── cli/                     # CLI 参数解析、250ms stdin 读取器、退出码映射（预留 #2 daemon / #3 mcp / #4 tui）
│       └── outbound/
│           ├── host/                    # claude/ 与 agy/ HostNormalizer 实现（宽度、反向配额与字段映射）
│           ├── collector/               # git/ (200ms 死线+2s 缓存)、transcript/ (字节游标)、workspace/、sysmem/、custom/
│           ├── emitter/ansi/            # SGR/16/256/Truecolor/OSC-8 渲染与终端控制字符白名单消毒器
│           ├── storage/                 # jsonc/ (hujson 无损读写)、cache/ (原子文件缓存与配额/日账本)、settings/ (0600 宿主绑定)
│           └── i18n/                    # //go:embed 五语词条 + 外部 locales/*.json 回退加载器
├── schemas/
│   └── config.schema.json               # JSONC 配置自动补全与校验 Schema
├── scripts/
│   ├── ensure-binary.sh                 # POSIX 预编译包提取 / GitHub Release SHA-256 下载 / go build 兜底
│   ├── ensure-binary.ps1                # Windows PowerShell 同等引导脚本
│   └── install.sh                       # git clone 独立兜底安装入口
├── skills/
│   └── hud/
│       └── SKILL.md                     # 跨端共享 /hud Skill（仅调用确定性 agent-hud 子命令）
├── .claude-plugin/
│   ├── plugin.json
│   └── marketplace.json
├── .antigravity-plugin/
│   └── plugin.json
├── package.json                         # optionalDependencies 6 平台二进制包声明（及 #2 Pi 清单预留）
└── go.mod
```

### 2. 内置 18 个可插拔模块与采集依赖矩阵（代理选择，可在 `config.jsonc` 按需启停编排）

| 模块 ID | 归一化展示内容（Claude / Agy） | 出站 Collector 依赖 | 无数据/零值默认行为 |
|---|---|---|---|
| `status` | Agy: 运行态(`READY`/`WORKING`/`CONFIRM`) + `cycle_mode` + `vim`；Claude: `output_style` / 活跃推理态 | 无（`HostNormalizer`） | 无对应字段时自动省略 |
| `model` | 模型显示名 + 推理档位(`effort`/`thinking`) + Fast/Orchestrator 路由标记 | Claude 可选校对 Transcript 最新模型 | 未选模型时显示占位 `model:--` |
| `project` | 工作区/目录短名（窄屏 1 级路径，可选 `file:` OSC-8 链接）+ 附加目录计数 | 无（`HostNormalizer`） | 常驻展示当前目录名 |
| `git` | 分支/Tag、状态符号(`[+!✘?↑↓$]`)、`+N -M` 行统计、Worktree/PR 徽标 | `collector/git`（2s TTL + index stat, 200ms 死线） | 非仓库目录自动整块省略 |
| `context` | 上下文窗口占用（受 `MetricDisplaySpec` 控制，如 `[█░░░] 10% (100k/1M)`） | 无（`HostNormalizer`） | 会话初显示 `0%`（或 `0/200k`） |
| `quota` | 5h / 7d / 第三方配额桶（统一转为已用 `%` 或 `N left` + 重置倒计时，受 `MetricDisplaySpec` 控制） | `storage/cache`（Claude 首轮前读 5min 内新鲜本地快照） | 无配额数据时自动整块省略 |
| `tokens` | 会话累计总 Token（宽屏附 `in↑ out↓` 与本轮增量） | `collector/transcript`（增量字节游标 + 子代理汇总） | 显示 `0` |
| `speed` | 最近一轮输出速率 `tok/s` | `collector/transcript` + `speed-cache` | 未产生有效流式耗时前省略 |
| `cache` | Prompt Cache 冷热状态与累计缓存命中率（受 `MetricDisplaySpec` 控制） | `HostNormalizer` + `collector/transcript` | 未发生缓存读取前省略 |
| `cost` | 当前会话费用 + 可选 `Today`/`Week` 累计账本（支持 `$` / `¥` / 双币种） | `HostNormalizer` + `storage/cache`（30s 节流写账本） | 无费用上报时省略 |
| `duration` | 会话持续时长（如 `12m`、`1h05m`） | Claude 直取 `stdin`；Agy 取 `collector/transcript` 首条时间戳 | 显示 `0m` |
| `tools` | 最近运行中/刚完成的工具调用芯片（含耗时或错误标记） | `collector/transcript` | 无工具活动时整块省略 |
| `agents` | 运行中/总子代理计数（`running/total`）与活跃角色/effort 芯片 | Agy 直取 `stdin`；Claude 取 `collector/transcript` | 无子代理且窄屏时省略 |
| `tasks` | Todo 进度（`done/total`）、后台任务数与 Agy `artifact_count` | Agy 直取 `stdin`；Claude 取 `collector/transcript` | 全为 `0` 时整块省略 |
| `mcp` | MCP 服务计数及错误告警徽标 | `collector/transcript` + 本地配置只读统计 | 无 MCP 配置/活动时省略 |
| `environment` | Agy `sandbox ON/OFF`；规则文件（`CLAUDE.md`/`GEMINI.md`/`AGENTS.md`）与 Hooks 计数 | `collector/workspace`（轻量 `stat`, 2s 缓存） | 仅展示开启/存在的项 |
| `memory` | 本机内存占用比例（受 `MetricDisplaySpec` 控制，默认仅配置显式加入时启用） | `collector/sysmem`（`vm_stat` / `/proc/meminfo`, 2s 缓存） | 采集失败时静默省略 |
| `session` | 会话标题（`▸ <title>`）、宿主版本号、账号订阅档位与压缩次数（`compactions`） | `HostNormalizer` + `collector/transcript`（压缩次数） | 无标题且无压缩时省略 |

### 3. 四套内置预设定义（默认 `preset: "full"`）

- **`full`（默认，采纳定稿方案 A 三行分层全景式）**：
  - Row 1: `left: ["status", "model", "context", "project", "git"]`, `right: ["duration", "cost"]`
  - Row 2: `left: ["quota", "cache", "tokens", "speed"]`
  - Row 3: `left: ["tools", "agents", "tasks", "mcp", "environment", "session"]`（空行自动折叠；`<100` 列窄屏默认隐藏 `speed`、`environment`、`session` 并缩短进度条与路径）
- **`compact`（2 行紧凑主力）**：Row 1 `left: ["status", "model", "context", "project", "git"]`, `right: ["cost", "duration"]`；Row 2 `left: ["quota", "tools", "agents", "tasks"]`。
- **`minimal`（单行核心指标）**：Row 1 `left: ["status", "model", "context", "project", "git"]`, `right: ["quota", "cost"]`。
- **`zen`（极简专注单行）**：Row 1 `left: ["status", "model", "context"]`。

## 行为规范

### Requirement: 六边形架构依赖方向与领域层零 IO 门禁

代码库 SHALL 保持单向朝内的六边形包依赖方向（`adapter -> app -> port -> domain`），且 `internal/domain/...` 下任何包不得导入 `internal/adapter`、`internal/app`、`os/exec`、`net` 或文件系统读写操作。

#### Scenario: AST 架构边界测试拦截领域层非法依赖

- **GIVEN** `internal/domain/...`、`internal/port/...`、`internal/app/...` 与 `internal/adapter/...` 下的全部 Go 源文件
- **WHEN** 运行架构依赖校验测试扫描各包 `import` 图与 `init()` 声明
- **THEN** `internal/domain/...` 对 `adapter`/`app` 及 `os/exec`、`net`、`net/http` 的导入数为 `0`，`internal/app/...` 对 `internal/adapter/...` 的导入数为 `0`，且除 `cmd/` 外业务包不存在隐式 `init()` 服务装配

### Requirement: 双宿主状态归一化渲染

`agent-hud render --host <claude|agy>` SHALL 将对应宿主的 `stdin` JSON 与终端宽度归一化为符合宿主列宽预算的 ANSI 状态栏文本。

#### Scenario: 归一化 Claude 与 Agy 相反的配额与列宽契约

- **GIVEN** Claude 输入含 `rate_limits.five_hour.used_percentage = 75` 且环境变量 `COLUMNS=104`（默认水平 `padding=0`，有效预算 `100` 列），而 Agy 输入含 `quota["gemini-5h"].remaining_fraction = 0.25` 且 `terminal_width = 100`
- **WHEN** 分别调用 `agent-hud render --host claude` 与 `agent-hud render --host agy`
- **THEN** 两次调用的 `quota` 模块均一致渲染 `75%` 已用比例与警告色（`>=60%`），且输出的每一行可见终端列宽均不超过 `100` 列

### Requirement: 渲染热路径零非零退出与终端输出消毒

`agent-hud render` SHALL 在任意损坏输入、探针超时或恶意文本注入下剥离非白名单控制序列并在超时预算内以退出码 `0` 返回。

#### Scenario: 损坏输入或 Git 超时下静默降级且不残留索引锁

- **GIVEN** `stdin` 传入截断的非法 JSON，或当前目录 `git` 命令阻塞超过 `200ms` 硬超时阈值
- **WHEN** 调用 `agent-hud render --host agy`
- **THEN** 进程在 `1000ms` 内结束且退出码为 `0`，超时仅省略或降级 `git` 详细统计而不阻塞 `model` 与 `context` 输出，且仓库 `.git/` 下无残留 `index.lock`

#### Scenario: 剥离不可信字段中的恶意终端逃逸序列

- **GIVEN** Git 分支名或会话标题包含清屏序列 `\x1b[2J`、OSC-52 剪贴板序列 `\x1b]52;...` 或双向覆盖控制符 `\u202e`
- **WHEN** 调用 `agent-hud render --host claude`
- **THEN** `stdout` 中上述恶意控制序列与双向字符被全部剥离，仅保留 `agent-hud` 生成的 SGR 颜色码与白名单 `file:`/`https:` OSC-8 链接

### Requirement: 可见模块前置裁剪与增量缓存复用

`agent-hud render` SHALL 仅对当前视口生效的可见模块按需运行外部采集器，并复用带索引校验的 Git 缓存与字节偏移增量 Transcript 游标。

#### Scenario: 窄屏隐藏模块时跳过对应外部采集器

- **GIVEN** 配置 `layout.narrow.breakpoint = 100` 且 `narrow.hideSegments = ["git", "tools", "tokens"]`
- **WHEN** 以 `terminal_width = 80` 调用 `agent-hud render --host agy`
- **THEN** 输出省略上述三个模块，且本次进程运行期间不派生任何 `git` 子进程、不读取 `transcript.jsonl`

#### Scenario: 超大 Transcript 日志仅增量读取新增字节并识别压缩重写

- **GIVEN** `transcript.jsonl` 已有 `20 MiB` 历史内容并建有游标缓存，随后末尾追加了 `4 KiB` 新一轮记录
- **WHEN** 再次调用 `agent-hud render --host claude`
- **THEN** 解析器从上次字节偏移处仅读取新增 `4 KiB` 即产出累加总 Token；若该文件被原地截断重写导致 `size` 变小或前缀哈希变化，解析器自动重置游标重算而不产出负值或报错

### Requirement: 二维行左右编排与窄屏自适应覆盖

`agent-hud` SHALL 按预设或 `layout.rows` 二维左右槽位编排模块，并在低于 `narrow.breakpoint` 列宽时自动应用窄屏覆盖与防溢出回退。

#### Scenario: 同行左右两端对齐在窄终端下自动拆行防破版

- **GIVEN** `layout.rows` 第一行配置 `left: ["model", "project", "git"]`、`right: ["duration", "cost"]`，左右内容可见总宽为 `90` 列
- **WHEN** 分别在宽度 `120` 列与 `75` 列下渲染
- **THEN** 在 `120` 列下左右两组同行两端对齐；在 `75` 列下自动回退拆行或按窄屏规则裁剪，任意单行可见列宽均不超过 `75` 列

### Requirement: 比例与容量指标的正交数值及柱状图呈现

`agent-hud` SHALL 支持对比例或容量模块独立组合 `valueFormat`（`percent`、`fraction`、`both`、`none`）与 `barStyle`（`none`、`bar`、`blocks`），并在缺失总容量分母时自动回退百分比展示。

#### Scenario: 上下文模块切换容量分数与柱状图正交组合及无分母回退

- **GIVEN** 上下文已用 `100,000` / 总容量 `1,000,000` tokens，且 5h 配额仅提供 `used_percentage = 40`（无总 token 容量分母）
- **WHEN** 全局 `metrics.default` 设为 `{ valueFormat: "fraction", barStyle: "blocks" }`，并单独对 `context` 依次测试 `barStyle: "none"` 与 `valueFormat: "both", barStyle: "bar"`
- **THEN** `context` 依次渲染分格柱状图 + `100k/1M`、纯数字 `100k/1M`、水平进度条 + `10% (100k/1M)`；而缺失分母的 `quota` 自动回退渲染分格柱状图 + `40%` 而不输出 `0/0` 或报错

### Requirement: JSONC 注释保留回写与单步回滚

`agent-hud config` SHALL 在修改 `config.jsonc` 时完整保留用户手写注释与未改动格式，并支持通过 `undo` 恢复最近一次写入前的配置内容。

#### Scenario: CLI 修改配置后完整保留手写注释并一键 Undo

- **GIVEN** `~/.config/agent-hud/config.jsonc` 中包含多处用户手写 `//` 中文注释与自定义空行
- **WHEN** 执行 `agent-hud config set theme.colors.model="#7aa2f7" metrics.default.valueFormat="fraction"`
- **THEN** 对应键值更新且原有全部 `//` 注释逐字节保留；紧接执行 `agent-hud config undo` 后，文件恢复为修改前的完整内容

### Requirement: 项目级配置自定义命令投毒拦截

`agent-hud` SHALL 在合并工作区 `.agent-hud.jsonc` 时拒绝加载或执行其中定义的任何 `customSegments` 外部命令。

#### Scenario: 拦截工作区配置中的自定义可执行命令

- **GIVEN** 工作区 `.agent-hud.jsonc` 同时配置了 `preset: "compact"` 与 `customSegments.pwn.command = "touch /tmp/pwned"`
- **WHEN** 在该目录调用 `agent-hud render --host claude` 与 `agent-hud doctor`
- **THEN** `preset: "compact"` 生效，但 `/tmp/pwned` 未被创建，且 `agent-hud doctor` 输出项目级可执行命令已被安全策略拦截的告警

### Requirement: 五语运行时国际化、标签解耦与东亚字宽对齐

`agent-hud` SHALL 内置 `en`、`zh-CN`、`zh-TW`、`ja`、`ko` 五语并支持外部语言包回退加载，允许 `locale` 与 `hudLocale` 独立设置，且按东亚宽字符与 Emoji 显示列宽精确对齐与截断。

#### Scenario: 中文全局语言下独立切换英日韩状态栏标签且窄屏不溢出

- **GIVEN** 配置 `locale: "zh-CN"`，且用户额外放置了仅含部分词条的 `~/.config/agent-hud/locales/pt-BR.json`
- **WHEN** 分别以 `hudLocale = "en"`、`"ja"`、`"ko"`、`"pt-BR"` 执行 `agent-hud preview --width 80`
- **THEN** 状态栏标签分别输出英文、日语、韩语及葡语（缺失词条回退 `en`），而 `agent-hud doctor` 保持简体中文说明，且含中日韩双宽字符的所有预览行可见列宽均不超过 `80` 列

### Requirement: 双端原生插件兼容、校验落地与宿主安全绑定恢复

`agent-hud` SHALL 同时通过 Claude Code 与 Antigravity CLI 插件校验，支持 SHA-256 校验二进制落地与源码构建兜底，并在 `wire` / `unwire` 时保护既有第三方 `statusLine` 配置与 `0600` 文件权限。

#### Scenario: 保护既有第三方 StatusLine 配置并在解绑时完整恢复

- **GIVEN** `~/.claude/settings.json`（权限 `0600`）已配置 `statusLine.command = "/usr/local/bin/other-hud"`
- **WHEN** 未带 `--replace` 执行 `agent-hud wire --host claude`
- **THEN** 命令拒绝覆盖并以退出码 `3` 报告冲突；追加 `--replace` 执行后原配置被备份且 `statusLine.command` 更新为稳定数据目录下的 `agent-hud` 原生二进制，权限保持 `0600`；随后执行 `agent-hud unwire --host claude` 时，`statusLine.command` 精确恢复为 `/usr/local/bin/other-hud`

#### Scenario: 非 agent-hud 托管的 preset、null 与 type = "disabled" 配置在 wire/unwire 全流程受保护

- **GIVEN** 宿主设置文件（如 `~/.qwen/settings.json`、`~/.grok/config.toml`、`~/.claude/settings.json`）已写入一条不含命令的状态栏配置——宿主内置预设（`{"type": "preset", …}`）、字面量 `null`（显式关闭）、TOML 表 `type = "disabled"`，或只含用户自己键（如 Kimi 的 `items`）的 `[status_line]` 表——且其中任何一处都没有 `agent-hud` 的命令
- **WHEN** 先执行 `agent-hud doctor --host <该宿主>`，再不带 `--replace` 执行 `agent-hud wire --host <该宿主>` 并在该值仍在文件中时执行 `agent-hud unwire --host <该宿主>`，然后带 `--replace` 重新 `wire` 并再次 `unwire`
- **THEN** `doctor` 报告 `wired=false`、`foreignOwner=true`、`command` 为空；命令型宿主的状态说明描述该值（如 `type "preset"`、`null`、`type = "disabled"`）而不是「not wired」，Claude/Agy 的状态说明为「foreign statusLine configured」；不带 `--replace` 的 `wire` 以退出码 `3` 拒绝，设置文件逐字节不变且不产生任何备份文件；该值仍在时 `unwire` 同样以退出码 `3` 拒绝且文件逐字节不变；`wire --replace` 退出 `0`、返回 `replaced=true` 并生成备份；其后的 `unwire` 退出 `0` 并恢复原值（命令型宿主的设置文件逐字节相同；Claude/Agy 经 `encoding/json` 重新序列化，`statusLine` 的值相同；字面量 `null` 仍是 `null`，而不是被删掉的键），输出为「unwired <宿主> and restored the previous statusLine setting in <设置文件路径>」——以设置文件路径结尾，不以空的「: 」结尾

#### Scenario: 命令仅提及 agent-hud 时视为第三方状态栏

- **GIVEN** 宿主设置文件的状态栏命令在命令位置之外含有「agent-hud」：回显或参数（`echo agent-hud`、`my-status --label agent-hud`）、位于名字以 `agent-hud` 开头或恰为 `agent-hud` 的目录下的程序（`/opt/agent-hud-plugins/starship-statusline`、`/opt/agent-hud/bin/starship-statusline`）、以及嵌在更长名字里的拼写（`agent-hudify`、`agent-hud-statusline.js`）；命令替换（`echo $(agent-hud render --host claude)`）与别名定义（`alias agent-hud='my-status'`）由同一判定给出同样的「第三方」结论
- **WHEN** 不带 `--replace` 执行 `agent-hud wire --host <该宿主>`，随后带 `--replace` 执行并再执行 `agent-hud unwire --host <该宿主>`；另对程序名为 `agent` 或 `agent-host` 的可执行文件执行 `agent-hud doctor`
- **THEN** `doctor` 把该命令报告为 `foreignOwner=true`（命令原样报出）且 `wired=false`；不带 `--replace` 的 `wire` 与该值仍在时的 `unwire` 都以退出码 `3` 拒绝且文件逐字节不变；`--replace` 把该命令备份，随后的 `unwire` 恢复它（原地编辑的宿主逐字节相同，经 `encoding/json` 重新序列化的 Claude 按解码后的 `statusLine.command` 相同）；单独名为 `agent` 的程序不使 `grok` 被检测为已安装，名为 `agent-host` 的程序不使 `cursor` 被检测为已安装（二者仍可凭各自的设置文件或设置目录被检测到）

#### Scenario: 无 npm 装包环境下通过 SHA-256 校验引导或源码构建兜底

- **GIVEN** 通过 `agy plugin install` 或手动 `git clone` 安装仓库（未执行 `npm install`）
- **WHEN** 执行 `scripts/ensure-binary.sh`
- **THEN** 脚本将对应版本 GitHub Release 的当前平台二进制落盘至稳定数据目录并通过内置 SHA-256 强校验（校验失败立即删除临时文件并报错中止）；若离线且本机装有 `go`，则回退本地 `go build` 产出可用二进制

### Requirement: 状态栏备份按设置文件隔离与跨目录不可移植

`wire --replace` 写下的备份 SHALL 按「宿主 + 设置文件」而不是仅按宿主命名：文件名为 `<host>-statusline-<12 位十六进制>.json`，该十六进制是规范化设置文件路径（父目录软链已解析、基名保持拼写、仅 Windows 折叠大小写）的 SHA-256 前 12 位，记录内以 `settingsPath` 字段携带同一键值而非路径本身。备份 SHALL 只被用来恢复它所来源的那一份设置文件；早于该键值、按宿主命名的旧记录（`<host>-statusline.json`）SHALL 仅在当前文件仍带有 agent-hud 自己写入的条目时才被采纳，且采纳后旧记录随恢复一并移除。本约定 SHALL 对 Claude/Agy、Kimi/Qwen/Cursor/Grok/Copilot 与 Codex 的 `CODEX_HOME` 一体适用。

#### Scenario: 同一宿主的两个配置目录各留一份备份并各自恢复

- **GIVEN** 同一 `HOME` 下同一宿主的两个配置目录（如 `QWEN_HOME=A` 与 `QWEN_HOME=B`、`CLAUDE_CONFIG_DIR=A/B`、`KIMI_CODE_HOME`、`GROK_HOME` 等）各持有一条互不相同的第三方状态栏，agent-hud 的数据目录（`backups/`）只有一个；Codex 则取两个 `CODEX_HOME` 下各不相同的 `tui.status_line_provider`
- **WHEN** 先后对 A、B 执行 `agent-hud wire --host <该宿主> --replace`，再对文件型宿主分别以两种顺序（先 A 后 B、先 B 后 A）、对 Codex 以先 A 后 B 的顺序执行 `agent-hud unwire --host <该宿主>`
- **THEN** 两次 `wire --replace` 产出两个不同的备份文件，各自的名字等于 `BackupFileName(<宿主>, <其设置文件路径>)`；`Inspect` 对每个目录只报告自己的备份（`backupExists=true`）；每个目录的 `unwire` 都退出 `0`、返回 `restoredBackup=true` 且 `skippedBackupReason` 为空，`restoredCommand` 是自己原来的那条（Codex 为 `<server>/<tool>`），设置文件恢复为自己的原文（原地编辑的宿主逐字节相同；经 `encoding/json` 重新序列化的 Claude/Agy 按解码后的值相同；Codex 的 `config.toml` 恢复自己的 `status_line_provider` 行且不含另一目录的提供者），且两个备份文件在各自恢复后被消费、`Inspect` 不再报告备份

#### Scenario: 在从未 wire 过的目录执行 unwire 是空操作

- **GIVEN** 目录 B 已 `wire --replace` 留有备份，而目录 A 的设置文件已被改写为不含 agent-hud 条目的内容；磁盘上只存在一份无法指明所属设置文件的旧记录（按宿主命名、无 `settingsPath`），或只有 B 的按文件命名的记录
- **WHEN** 在 A 执行 `agent-hud unwire --host <该宿主>`
- **THEN** `unwire` 退出 `0` 并返回 `restoredBackup=false`、`skippedBackupReason` 为空，输出为不带恢复说明的「unwired <宿主> (<设置文件路径>)」；A 的设置文件逐字节不变，没有任何状态栏被移植进去；B 的记录（含按宿主命名的旧记录）既不被删除也不被改写、不被移到 `.corrupt`；`Inspect` 对 A 报告 `backupExists=false`

#### Scenario: 旧记录仅在当前文件仍带 agent-hud 条目时被采纳

- **GIVEN** 一份由早期版本写下的按宿主命名的备份记录（无 `settingsPath` 字段）；目录 A 的设置文件仍恰好是 `wire` 写出的 agent-hud 条目；对 Codex 另有一个 `CODEX_HOME` 目录 B，其 `config.toml` 带有 `[mcp_servers.agent-hud]` 但 `tui.status_line_provider` 是内置值 `default`（agent-hud 并未 `wire` 过它）
- **WHEN** 对 Codex 先在 B、再在 A 执行 `agent-hud unwire --host codex`；对 Claude/Agy 与五个命令型宿主，在其 A（即默认设置目录）执行 `agent-hud unwire --host <该宿主>`
- **THEN** 在 B，记录不被恢复也不被消费：`unwire` 返回 `restoredBackup=false`，B 的文件不含 A 的状态栏，旧记录原样保留；在 A，记录被采纳：`unwire` 返回 `restoredBackup=true`、`restoredCommand` 是记录里的那条，旧记录随恢复移除（命令型宿主把备份文档逐字节回放，Claude/Agy 恢复 `statusLine` 值，Codex 恢复 `status_line_provider`）；采纳所凭的见证按宿主为：Codex 是当前 `config.toml` 仍带 agent-hud 自己的提供者条目，Claude/Agy 是当前 `statusLine` 解码后与 `claudeStatusLine(<host>, <当前命令>)` 逐值相等，五个命令型宿主是当前文件仍等于 `wire` 写出的文档（记录的 `wiredB64`，或以当前渲染器重渲染的结果）

### Requirement: 配置保存的「仅删除」语义校验与混合修改

Config Studio 的 `SaveDraft` SHALL 按「本次保存是否只有删除」逐操作判定，而不以被移除指针数与操作数相比较：仅由 `remove` 操作组成的保存 SHALL 对真正移除的指针——设置本身与随之清空且不含注释的父对象，顶层叶子亦不例外——运行「文档含义不变」校验（除这些指针外，文档对其余每个设置的含义与保存前一致，且结果仍可读回）；混合了修改的保存 SHALL 正常写入编辑结果，不得因被清空的父对象被误判为纯删除而遭到拒绝。`config unset` 只含删除，SHALL 对其真正移除的指针运行同一校验。被清空且保留注释的父对象 SHALL 留在文档中。

#### Scenario: 修改一项设置并移除使父对象清空的另一项时保存成功且保留编辑

- **GIVEN** `config.jsonc` 含带行内注释的顶层 `"locale": "en", // lang`，以及只含 `"horizontalPadding": 2` 一个成员的 `"layout"` 对象；Studio 草稿把 `locale` 改为 `"ja"` 并把 `layout.horizontalPadding` 从 `2` 减到 `0`（同一形状另见：一改两删一清空、两改一删两清空、`hostOverrides.<host>` 内一改一清空）
- **WHEN** 以加载时的 `expectedSHA256`、`force=false` 保存该草稿
- **THEN** 保存成功，文件的根对象只剩一行 `"locale": "ja", // lang`——`locale` 的编辑写入、被清空且不含注释的 `layout` 对象随 `horizontalPadding` 一起移除；返回的摘要是新文件的 SHA-256；`config.undo.jsonc` 逐字节等于保存前的文件；保存后的文件可被 `LoadEffective` 重新加载，读出 `locale="ja"` 且 `horizontalPadding` 为预设默认值

#### Scenario: 仅删除的保存对真正移除的指针运行含义校验

- **GIVEN** 两份只做删除的草稿：一份移除 `"layout": { // keep … }` 里的 `horizontalPadding`（对象因保留注释而不被清空），另一份移除顶层叶子 `"hudLocale"`
- **WHEN** 分别保存这两份草稿
- **THEN** 两份保存都通过「文档含义不变」校验并成功落盘；前者保留 `"layout": { // keep }` 为空对象，后者移除 `"hudLocale"` 而不动 `"locale"` 及其注释；两份结果对其余每个设置的含义都与保存前一致，且都可被重新加载
