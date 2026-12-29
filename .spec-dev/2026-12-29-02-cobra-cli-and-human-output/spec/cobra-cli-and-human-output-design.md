# Cobra CLI 命令治理、人类可读输出与 Agy 上下文模型匹配修复设计

## 目标与成功标准

> 原始需求：
> 1. 「是否有必要引入cobra 来管理终端命令？现在看起来有点乱且命令输出的东西也很晦涩」→ 选定方案 A（Cobra + 统一 CLI Presenter），「严格遵守现有契约……并且给每个命令加上说明，首次启用没有设置语言时按照系统语言自动识别显示」，选定现代简洁风格与全量 5 语言 `--help`。
> 2. 「btw agy的上下文长度你是默认隐藏了吗？需要调整成默认开启」→ 「不能一起做了吗」

用 Cobra 统一治理 CLI 命令树、分组帮助、参数校验与 Shell 补全，补齐统一的人类可读输出层与 5 语言系统语言自动识别，同时修复 Agy 本地 DB 模型家族误判导致上下文分数（如 `479.6k/512k`）被错误降级隐藏的问题。

**成功标准**：
1. 全部既有公开与内部命令名、`--json` 输出格式/单行错误信封、退出码（`0`/`1`/`2`/`3`）、热路径 AST 守卫及 `no func init()` 边界 100% 通过。
2. `agent-hud`（无参）、`--help`、任意子命令 `--help` 均输出分组清晰、隐藏内部项、随系统语言自动识别的 5 语言本地化帮助（含公开 flag 说明），且提供 `completion`。
3. `update`、`doctor`、`doctor --fix`、`path`、`init`、`wire`、`unwire`、`sync`、`uninstall`、`config inspect|apply|themes|undo|reset` 的默认人类输出符合定稿 `final-cli-v1`（现代简洁、过滤无关 OS 项、无复读、折叠跳过项、`--verbose` 展开、非 TTY/`NO_COLOR` 无 ANSI 降级）。
4. Agy 同模型会话（如 `gemini-4-neon-xhigh` / `Gemini Neon (XHigh)`）不再误置 `agyDbModelSwitched=true`，默认展示完整上下文比例与分数（`used/limit`），真实跨模型切换仍诚实降级 `stdin_pct_only`。

## 非目标

- 不更改任何现行命令名、子命令名、`--json` JSON Schema 字段或退出码语义（严格遵循 ADR-0013）。
- 不改动 TUI（`setup` / `config` Studio / `inspect` 弹窗）的交互布局与非 TTY 退出码 `2` 契约。
- 不引入 `spf13/viper`（继续使用现有 lossless JSONC `config.Store`）。
- 绝不在热路径（`render`/`hook`）引入 Cobra 命令树构造或外部子进程探测；绝不在非 Agy 或真实跨模型切换场景放宽降级边界。

## 关键决策

- **命令框架与热路径隔离**：详见 [ADR-0015](../../adr/0015-cobra-cli-fast-path-and-unified-presenter.md) —— 引入 `github.com/spf13/cobra v1.10.2`（`pflag v1.1.0`），全部命令通过显式构造函数装配（零 `func init()`）；`cli.Run` 顶层对 `render`（兼容单横杠 `-host`、恒退出 `0`）、`hook`（100ms 预算、恒退出 `0`）、`-v`/`--version` 直接短路，`daemon` 与 `mcp` 维持 `newFastRenderRunner` 守卫并在 Cobra 树中标记为 `Hidden: true`。
- **公开接口与调用契约**：
  - `agent-hud`（0 参数）或 `agent-hud --help`/`-h`/`help`：向 stdout 输出本地化分组帮助并退出 `0`；未知命令/非法参数向 stderr 输出本地化简洁错误与 `--help` 指引并退出 `2`（`--json` 时 stderr 为空、stdout 输出单行 `{"ok":false,"errorCode":"invalid_args","error":"..."}` 并退出 `2`）。
  - 根级 `-p`/`--popup` 转发至 `inspect`；根级 `-v`/`--version` 打印 `agent-hud <Version>`；全局持久化 `--verbose` 展开人类输出明细（不占用 `-v`）。
  - `update` 的 `--background`/`--post-apply`/`--from-version`/`--expected-version`/`--expected-sha256` 与 `sync` 的 `--background` 标记 `MarkHidden`，保持完整可调用。
  - `agent-hud completion <bash|zsh|fish|powershell>` 输出标准补全脚本并退出 `0`。
- **系统语言自动识别**：语言优先级为 `AGENT_HUD_LOCALE` > 配置文件非 `"auto"` 的 `locale` > `LC_ALL` > `LC_MESSAGES` > `LANG` > `LANGUAGE`（取首个合法标签）> 进程入口非热路径探测的 OS 系统语言（Windows `GetUserDefaultLocaleName` / macOS 系统首选语言，经内部 env 键 `AGENT_HUD_SYSTEM_LOCALE` 透传以免污染隔离单测）> `"en"`。
- **界面定稿与组件映射**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
| --- | --- | --- | --- | --- | --- |
| [assets/final-cli-v1.html](assets/final-cli-v1.html)（SHA-256 `6747d4905c1b35d868908c1f62159e5e6e30037b4ac2a76642c26c965bc2b96e`） | 终端人类用户；TTY 彩色与 `NO_COLOR`/非 TTY 降级；`--help`、各命令成功/警告/失败/`--verbose` 态 | 复用 `lipgloss/v2`、`tui/theme.go` Tokyo Night 色盘与 5 语言 `i18n`；等价演示档；完整约定摘要、组件映射表、已知偏差与还原要点见 [assets/final-cli-v1-mapping.md](assets/final-cli-v1-mapping.md) | 方案 A 现代简洁风格 + 全量 5 语言 `--help`；对应下方 ADDED/MODIFIED Requirements | 版本号、路径、PID 与宿主状态均为静态演示数据 | `cli-output-styles.html`（`binding_verified: true`）选定方案 A + 用户对话确认批准完整设计（`ok`） |

- **Agy 模型匹配规则**：`CanonicalModelFamily` 剥离尾部思考档位后缀（`-xhigh`/`-high`/`-medium`/`-low`/`-minimal`/`-none`/`-thinking`/`-fast`）；`AgyDBTelemetry` 同时保留 `DisplayName` 与 `ResponseModel` 规范族（`LastModelFamily` 与 `LastResponseModelFamily`）；`ReconcileContextBudget` 在非 Orchestrator 场景仅当“活跃模型候选族集合（`ActiveModelID` ∪ `ActiveModelDisplay`）”与“DB 候选族集合（`LastModelFamily` ∪ `LastResponseModelFamily`）”均非空且无交集时判定 `agyDbModelSwitched = true`（Orchestrator 双角色规则保持不变）。

## ADDED Requirements

### Requirement: 分组帮助、隐藏内部项与 Shell 自动补全
CLI SHALL 通过 Cobra 提供分组根帮助（`core` 常用命令、`lifecycle` 宿主接入与维护、附加命令）、每个公开命令及公开 `--flag` 的说明，隐藏内部命令（`render`/`hook`/`daemon`/`mcp`）与内部 flag（`update` 的 `--background`/`--post-apply`/`--from-version`/`--expected-version`/`--expected-sha256`、`sync` 的 `--background`），并提供 `completion <bash|zsh|fish|powershell>` 子命令。

#### Scenario: 无参或 --help 输出分组帮助且隐藏内部命令与内部 flag
- **GIVEN** 任意未配置或已配置 `locale` 的环境
- **WHEN** 用户执行 `agent-hud`、`agent-hud --help` 与 `agent-hud update --help`
- **THEN** 退出码均为 `0` 且输出写入 stdout；根帮助包含分组标题及全部公开命令说明，且不出现 `render`/`hook`/`daemon`/`mcp`；`update --help` 不出现 `--post-apply`/`--expected-sha256`/`--background`，但直接传入这些隐藏参数仍可正常执行

#### Scenario: 生成 Shell 自动补全脚本
- **GIVEN** 编译后的 CLI 入口
- **WHEN** 执行 `agent-hud completion zsh`（及 `bash`/`fish`/`powershell`）
- **THEN** 退出码为 `0` 且 stdout 输出对应 Shell 的有效补全脚本

### Requirement: 首次启用按系统语言自动识别全量 5 语言 CLI 文本
在未配置 `locale`（或 `locale: "auto"`）且未设置 `AGENT_HUD_LOCALE` 时，CLI SHALL 按 `LC_ALL` → `LC_MESSAGES` → `LANG` → `LANGUAGE` → 非热路径 OS 系统语言兜底 → `en` 自动识别目标语言，并在 `en`/`zh-CN`/`zh-TW`/`ja`/`ko` 全部 5 套词典中对 `--help`（命令说明、分组、模板、公开 flag）与人类可读执行结果保持 100% 键一致本地化。

#### Scenario: 首次无配置文件按系统语言展示中文帮助与结果
- **GIVEN** 全局配置文件不存在，`env` 中 `LANG=zh_CN.UTF-8`（或 `LANGUAGE=zh_CN:en` / `AGENT_HUD_SYSTEM_LOCALE=zh-CN`）
- **WHEN** 执行 `agent-hud --help` 与 `agent-hud update --help`
- **THEN** 退出码为 `0`，分组标题、命令说明与公开参数说明均为简体中文且不出现未翻译的原始 i18n key

#### Scenario: 隔离单测环境不泄漏宿主机系统语言
- **GIVEN** 单测调用 `cli.Run` 时传入不含任何语言环境变量的空 `env`
- **WHEN** 执行 `agent-hud --help` 或 `agent-hud inspect --plain`
- **THEN** 稳定回退为 `en`，不受当前测试机操作系统语言影响

### Requirement: 统一 CLI 人类可读呈现器（现代简洁 + --verbose + 无色降级）
所有非 TUI、非 `--json` 生命周期与诊断命令（`update`、`doctor`、`doctor --fix`、`path`、`init`、`wire`、`unwire`、`sync`、`uninstall`、`config inspect|apply|themes|undo|reset`）SHALL 通过统一 CLI Presenter 输出人类可读文本：TTY 下使用 `lipgloss/v2` 语义色与符号，非 TTY 或设置 `NO_COLOR`/`TERM=dumb` 时不输出任何 ANSI 转义序列；默认折叠无动作跳过项与未检测宿主，并支持全局 `--verbose` 展开明细；所有输出继续执行凭据与敏感路径脱敏。

#### Scenario: update 人类输出展示真实版本迁移、过滤非当前 OS 项且不复读跳过原因
- **GIVEN** macOS 环境下 `agent-hud` 从 `2.1.0` 更新至 `2.2.0`，post-apply 包含 `windows.old_cleanup: skipped`、`daemon.recycle: skipped (skipped)` 与其余 5 个 skipped 项
- **WHEN** 分别执行 `agent-hud update` 与 `agent-hud update --verbose`
- **THEN** 默认模式展示 `v2.1.0 → v2.2.0` 与单行折叠跳过摘要（不含 `windows.old_cleanup`、不含 `current=2.2.0 latest=2.2.0`、不含 `skipped (skipped)`）；同版重装（`PreviousVersion == CurrentVersion`）显示重装文案而非假升级；`--verbose` 展开当前平台全部步骤的人类可读标签与状态

#### Scenario: 非 TTY 与 NO_COLOR 下零 ANSI 转义且 --json 契约零退化
- **GIVEN** 输出目标为非 TTY buffer 或 `NO_COLOR=1`
- **WHEN** 执行 `agent-hud doctor`、`agent-hud update --bogus` 与 `agent-hud update --bogus --json`
- **THEN** 人类输出不含 `\x1b[` 转义序列；`update --bogus` 退出码 `2` 且 stderr 输出本地化简洁错误与 `--help` 提示（不刷满屏 usage）；`update --bogus --json` 退出码 `2`、stderr 为空、stdout 为单行 `{"ok":false,"errorCode":"invalid_args",...}`

## MODIFIED Requirements

### Requirement: Agy 本地 DB 模型家族匹配（修复同模型因 ID 与展示名差异误判切换）
`CanonicalModelFamily` SHALL 在剥离网关前缀、括号与日期后缀的同时剥离尾部思考档位后缀（`-xhigh`/`-high`/`-medium`/`-low`/`-minimal`/`-none`/`-thinking`/`-fast`）；`agydb.Collector` SHALL 同时保留 `DisplayName` 与 `ResponseModel` 的规范模型族；`ReconcileContextBudget` 在非 Orchestrator 场景 SHALL 仅当活跃模型候选族集合（`ActiveModelID` 与 `ActiveModelDisplay`）与 DB 候选族集合（`LastModelFamily` 与 `LastResponseModelFamily`）均非空且完全无交集时判定 `agyDbModelSwitched = true`。

#### Scenario: Agy 同模型含思考档位后缀与省略版本号展示名时不误判切换
- **GIVEN** Agy stdin 报 `model.id="gemini-4-neon-xhigh"`、`model.display_name="Gemini Neon (XHigh)"`、`used_percentage=93.8`，Agy 本地 DB 报 `ctxUsed=479601`、`ctxMax=512000`、`DisplayName="Gemini Neon (XHigh)"`（无论 `ResponseModel` 为 `"gemini-4-neon"` 或为空）
- **WHEN** 执行 `ReconcileContextBudget` 与完整 `RenderService` 渲染（默认 `valueFormat="both"`）
- **THEN** `agyDbModelSwitched` 为 `false`，`reconcileState` 为 `"authoritative"`，`context.HasLimit` 为 `true`（`479601/512000`），状态栏输出包含百分比与分数（如 `94% 479.6k/512k`）

#### Scenario: Agy 真实切换至不同模型族或切出 Orchestrator 仍诚实降级
- **GIVEN** Agy 本地 DB 最近一次生成记录为 `Gemini Neon (XHigh)` / `gemini-4-neon`（或 `IsOrchestrator=true`），而 stdin 当前模型已切换为 `claude-opus-4-6` / `Claude Opus 4.6`
- **WHEN** 执行 `ReconcileContextBudget`
- **THEN** `agyDbModelSwitched` 为 `true`，`reconcileState` 降级为 `"stdin_pct_only"`，`HasLimit` 为 `false` 且不借用旧模型 DB 分母
