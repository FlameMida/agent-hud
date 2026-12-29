# Cobra CLI 命令治理、人类可读输出与 Agy 上下文模型匹配修复设计

## 目标与成功标准

> 原始需求：
> 1. 「是否有必要引入cobra 来管理终端命令？现在看起来有点乱且命令输出的东西也很晦涩」→ 选定方案 A（Cobra + 统一 CLI Presenter），「严格遵守现有契约……并且给每个命令加上说明，首次启用没有设置语言时按照系统语言自动识别显示」，选定现代简洁风格与全量 5 语言 `--help`。
> 2. 「btw agy的上下文长度你是默认隐藏了吗？需要调整成默认开启」→ 「不能一起做了吗」

用 Cobra 统一治理 CLI 命令树、分组帮助、参数校验与 Shell 补全，补齐统一的人类可读输出层与 5 语言系统语言自动识别，同时修复 Agy 本地 DB 模型家族误判导致上下文分数（如 `479.6k/512k`）被错误降级隐藏的问题。

**成功标准**：
1. 全部既有公开与内部命令名、受支持参数形式、`--json` 输出结构/单行错误信封、退出码（`0`/`1`/`2`/`3`）、热路径 AST 与运行时零 Cobra 构造守卫、及 `no func init()` 边界 100% 通过。
2. `agent-hud`（无参）、`--help`、任意公开子命令 `--help` 均输出分组清晰、隐藏内部项、随系统语言自动识别的 5 语言本地化帮助（含内置 `help`/`-h` 与全部公开 flag 说明），提供 `completion` 且 `__complete` 不泄漏内部命令或隐藏 flag。
3. `update`、`doctor`、`doctor --fix`、`path`、`init`、`wire`、`unwire`、`sync`、`uninstall`、`config inspect|apply|themes|undo|reset` 的默认人类输出符合定稿 `final-cli-v1`（现代简洁、按安全折叠白名单仅折叠无动作正常项、绝不吞掉故障/人工介入状态、`--verbose` 展开明细、按 `stdout`/`stderr` 独立判断 TTY 与 `NO_COLOR != ""`/`TERM=dumb` 无 ANSI 降级）。
4. Agy 同模型会话（如 `gemini-4-neon-xhigh` / `Gemini Neon (XHigh)`）不再误置 `agyDbModelSwitched=true`，升级缓存 schema 后默认展示完整上下文比例与分数（`used/limit`），同时保持共享 `CanonicalModelFamily` 对 Claude/Codex 零变更、强机器 ID 冲突（如同展示名不同版本 ID）与真实切模型/切出 Orchestrator 仍严格拒绝并降级，且离线 `inspect` 重投影完整保留切换结论。

## 非目标

- 不更改任何现行命令名、子命令名、`--json` JSON Schema 字段或退出码语义（严格遵循 ADR-0013；`doctor` 非阻塞告警保持退出 `0`，`update --force` 保持既有限制覆盖语义而不强行改写防降级状态机）。
- 不改动 TUI（`setup` / `config` Studio / `inspect` 弹窗）的交互布局与非 TTY 退出码 `2` 契约，不改变 `render`、`preview`、`config preview`、`config get`、`config schema` 的既有输出格式。
- 不引入 `spf13/viper`（继续使用现有 lossless JSONC `config.Store`）。
- 绝不在热路径（`render`/`hook`/`daemon`/`mcp`）与精确版本快捷入口（`-v`/`--version`/`version`）构造 Cobra 命令树或执行外部 OS 语言探测；绝不放宽非 Agy（Claude/Codex/Pi）或真实跨模型切换的降级边界。

## 关键决策

- **命令框架与双层热路径隔离**：详见 [ADR-0015](../../adr/0015-cobra-cli-fast-path-and-unified-presenter.md) —— 显式引入 `github.com/spf13/cobra v1.10.2` 与直接依赖 `github.com/spf13/pflag v1.1.0`，全部命令经显式构造函数装配（零 `func init()`）。`cli.Run` 与 `Runner.Run` 双层均在进入 Cobra 前直接分派 `render`（保留 stdlib `flag`、兼容 `-host`、恒退出 `0`）、`hook`（100ms 预算、恒退出 `0`）、`daemon`、`mcp`（`cli.Run` 保持 `newFastRenderRunner` AST 守卫；均零 Cobra 构造）及精确 1 参 `-v`/`--version`/`version`；这 4 个内部命令不注册为 Cobra 可执行子命令（天然隐藏且杜绝 `--verbose render` 绕过热路径；`render`/`hook` 恒退 `0` 为公开 `--help` 要求的明确例外）。
- **命令与参数兼容优先级矩阵**：
  - **根级 `-p`/`--popup` 快捷入口**：在进入 Cobra `Execute` 前由 `normalizeRootArgs` 将根级 `-p`/`--popup`（及前置 `--verbose -p`、`-p=true`/`--popup=true`）规范化为 `inspect` 并原样保留后续全部子参数（如 `-p --json`、`-p --plain`、`-p --sessions --json`、`-p --help`），对 `--popup=false` 或 `-p` 接其他子命令返回退出码 `2`；根 `--help` 在快捷/全局参数区展示 `-p, --popup` 而不注册吞噬子参数的 Cobra 布尔 flag。
  - **旧单横杠长参数与 `pflag` 差异兼容**：在非 `render`/`hook` 命令进入 Cobra 前由 token 感知的 `normalizeCompatFlags` 精确将受支持的旧单横杠长参数（如 `-json`、`-project`、`-wizard`、`-no-modify-path`、`-host`、`-fix`、`-cwd` 等）规范化为双横杠，**遇到 `--` 立即停止且跳过取值型参数的值**；`--set` / `--unset` 使用 `StringArrayVar`（禁止 `StringSliceVar` 按逗号拆分）；所有原依赖 `flag.FlagSet.Visit` 的参数统一改用 `cmd.Flags().Changed(name)` 保留显式空字符串（如 `--cwd=""`、`--expected-sha256=""`）与路径尾随空格。
  - **`config` 父命令与子命令边界**：保留 `config [交互参数]` 启动 Studio/Wizard 及 `--project`/`--wizard` 互斥与 `--no-modify-path` 依赖 `--wizard`；显式拒绝旧实现拒绝的交互参数前置子命令形式（如 `config --project reset`），返回退出码 `2` 且零写盘；保留 `config <subcmd> [参数]` 语法（`config get/set/unset` 支持 `--project` 置于子命令后任意位置）。
  - **版本、缺失子命令与 `--verbose` 边界**：仅精确 1 参 `-v`/`--version`/`version` 走极速打印退出 `0`，`version --help` 走 Cobra 帮助退出 `0`，`version --bogus` 退 `2`；裸 `agent-hud path`（无子命令）经 `pathCmd.RunE` 保持退出 `2`（支持 `--json` 单行错误信封），仅 `path --help`/`-h` 退 `0`；全局持久 `--verbose` 对 `--json`、`completion`、`config get`、`config schema`、`preview`、`inspect` 无输出影响；`update` 的 `--background`/`--post-apply`/`--from-version`/`--expected-version`/`--expected-sha256` 与 `sync` 的 `--background` 标记 `MarkHidden` 且保持完整可执行；`agent-hud completion <bash|zsh|fish|powershell>` 输出标准补全脚本退出 `0` 且 `__complete` 不泄漏内部命令或隐藏 flag。
  - **错误拦截与 `--json` 信封边界**：所有业务 handler 自行处理业务报告、业务错误码（如 `validation_error`、`config_conflict`、`no_undo_backup`、`purge_confirmation_required`、`unavailable`、`corrupt_config`、`InitApplyReport` 退出 `3` 等）与退出码并置 `*exitCode` 后返回 `nil`；只有 Cobra 框架级错误（未知命令、未知/非法 flag、缺失参数值、`Args` 数量错误）向上返回并由统一拦截器处理：经 token 感知 `wantsJSONEnvelope(args)`（遇 `--` 停、跳过取值型参数值、以末次 `--json[=true|false|1|0]` 为准）判定需要 JSON 时，向 `stdout` 输出单行 `{"ok":false,"errorCode":"invalid_args","error":"..."}`（`stderr` 为空，退出 `2`，安全容忍 `nil` writer），否则向 `stderr` 输出本地化简洁错误与 `--help` 提示（退出 `2`）。
- **系统语言自动识别与工作区隔离**：
  - CLI 帮助与命令输出语言由 `resolveCLILocale(env, cfgStore, tr)` 只读加载**全局配置**（`LoadEffective("", "")`，绝不读取调用方 `env["PWD"]` 以保 `inspect` 的 `NoWorkspace` 隔离）并按统一优先级裁决：`AGENT_HUD_LOCALE`（非空且非 `"auto"`）> 全局配置非 `"auto"` 的 `locale` > `LC_ALL` > `LC_MESSAGES` > `LANG` > `LANGUAGE`（按 `:` 拆分，跳过空项及 `C`/`POSIX`/`C.*`/`POSIX.*`，取首个命中内置或外部已加载词典的标签）> `AGENT_HUD_SYSTEM_LOCALE`（仅由 `cmd/agent-hud/main.go` 在非热路径、非版本快捷入口且上述环境变量与自身均为空时通过平台探测注入：Windows `GetUserDefaultLocaleName` 验证返回长度解码 UTF-16、macOS 150ms 超时 `/usr/bin/defaults read -g AppleLanguages` 独立解析、其他平台返回 `""`）> `"en"`。
  - `canonicalizeTag` 补齐 `zh-hant*` → `zh-TW` 与 `zh-hans*` → `zh-CN` 规则；`inspect` 的会话显示语言继续由 `InspectService` 在目录身份核验后独立裁决。
- **界面定稿与组件映射**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
| --- | --- | --- | --- | --- | --- |
| [assets/final-cli-v1.html](assets/final-cli-v1.html)（SHA-256 `ef2a434d0558839e331985a2878e6db4b7e9189ae27cd43cd6f281fd43dc1b47`） | 终端人类用户；按 `stdout`/`stderr` 独立 TTY 彩色与 `NO_COLOR != ""`/非 TTY 降级；`--help`、各命令成功/告警/失败/`--verbose` 态 | 复用 `lipgloss/v2`、`tui/theme.go` Tokyo Night 色盘与 5 语言 `i18n`；等价演示档；完整约定摘要、组件映射表、安全折叠白名单、已知偏差与还原要点见 [assets/final-cli-v1-mapping.md](assets/final-cli-v1-mapping.md) | 方案 A 现代简洁风格 + 全量 5 语言 `--help`；对应下方 ADDED/MODIFIED Requirements | 版本号、路径、PID 与宿主状态均为静态演示数据；日语页签为精简示例 | `cli-output-styles.html`（`binding_verified: true`）选定方案 A + 用户对话确认批准设计（`ok`）+ Codex 第三方审查纠偏校准 |

- **Agy 分级模型身份匹配、缓存升版、脱敏与离线重投影规则**：
  - 保留共享 `hud.CanonicalModelFamily` 100% 不变（零影响 Claude 配置查找与 Codex rollout 拒收）。
  - 新增 Agy 专属 `hud.CanonicalAgyModelFamily(raw string) string`：若输入为空或为无安全尾段的不透明脱敏标识（`redacted-model-*`/`ext-model-*` 无 `/` 尾段）返回 `""`；其余经网关 `/`、括号与分隔符归一后，循环迭代剥离尾部 `-YYYYMMDD` 与 Agy 思考档位后缀（仅 `-xhigh`/`-high`/`-medium`/`-low`/`-minimal`/`-thinking`，**不剥离** `-fast`/`-none`/`-flash` 或版本数字）。
  - `agydb.Collector` 升版 `agyDBCacheSchemaVersion = 2`（自动淘汰旧 v1 缓存并重扫），先对 `latest.DisplayName` 与 `latest.ResponseModel` 分别执行 `layout.SanitizeExternalModelIdentifier(..., "model")` 脱敏，再派生 `LastModelName`、`LastModelFamily`、`LastResponseModelFamily` 及 `LastModelRedacted`（杜绝敏感串落盘）。
  - `ReconcileContextBudget` 的 Agy 匹配严格按优先级裁决：
    - **冻结结论**：若 `AgyDB.PreEvaluatedSwitched == true`（非序列化字段 `json:"-"`，仅用于离线 `InspectService` 重投影），直接保持 `agyDBSwitched = true` 并在新生成的 `ContextSourceEvidence.Hints` 中保留 `AgyDBAvailable = true, AgyDBModelSwitched = true`；
    - **Tier 0（Orchestrator）**：`IsOrchestrator == true` 时沿用主身份优先（`CanonicalModelFamily(modelID)`，仅在 `modelID == ""` 时回退 `ActiveModelDisplay`），主身份非空且不含 `"orchestrator"` 即判 `agyDBSwitched = true`（不被滞后显示名绕过）；
    - **脱敏保护**：若活跃模型或 DB 模型为无安全尾段的不透明脱敏标识，一律 fail-closed 判 `agyDBSwitched = true`；
    - **Tier 1（强机器 ID vs 强机器 ID，冲突必拒绝）**：当 `activeIDFam := CanonicalAgyModelFamily(modelID)` 与 `dbRespFam := CanonicalAgyModelFamily(AgyDB.LastResponseModelFamily)` 均非空时，**仅以 `activeIDFam == dbRespFam` 裁决**（如 `gemini-5-neon-xhigh` + `"Gemini Neon (XHigh)"` 对比 DB `gemini-4-neon` + `"Gemini Neon (XHigh)"` 必判 `agyDBSwitched = true`，绝不被同展示名掩盖）；
    - **Tier 2（缺强机器 ID 时降级比对）**：仅当 Tier 1 任一侧为空时，用 `dbDispFam := CanonicalAgyModelFamily(AgyDB.LastModelFamily)`（空则取 `LastModelName`）比对 `activeDispFam := CanonicalAgyModelFamily(ActiveModelDisplay)` 或 `activeIDFam`（任一相等即匹配，否则当活跃侧非空时判 `agyDBSwitched = true`）。

## ADDED Requirements

### Requirement: 分组帮助、隐藏内部项、参数兼容与 Shell 自动补全
CLI SHALL 通过显式构造的零 `init()` Cobra 命令树提供分组根帮助（`core`、`lifecycle`、附加命令）、每个公开命令及公开 `--flag`（含内置 `help`/`-h`）的说明，提供 `completion <bash|zsh|fish|powershell>` 子命令且 `__complete` 不泄漏内部项；同时在 `cli.Run` 与 `Runner.Run` 双层保持 `render`/`hook`/`daemon`/`mcp` 及精确 1 参版本入口的零 Cobra 直通，并完整保留 `-p`/`--popup` 子参数转发、既有单横杠长参数兼容、`config` 父子命令写操作防误触发边界、`cmd.Flags().Changed` 显式语义及 `--json` 错误信封边界。

#### Scenario: 无参或 --help 输出分组帮助且隐藏内部命令与内部 flag
- **GIVEN** 任意未配置或已配置 `locale` 的环境
- **WHEN** 用户执行 `agent-hud`、`agent-hud --help`、`agent-hud update --help`、`agent-hud config --help` 与 `agent-hud version --help`
- **THEN** 退出码均为 `0` 且输出写入 stdout；根帮助包含分组标题、`-p, --popup` 快捷说明及全部公开命令，且不出现 `render`/`hook`/`daemon`/`mcp`；`update --help` 不出现 `--post-apply`/`--expected-sha256`/`--expected-version`/`--from-version`/`--background`（但直接传入仍可执行）；`config --help` 包含全部 10 个子命令；`version --bogus` 返回 `2`

#### Scenario: 热路径与精确版本入口双层直通零 Cobra 构造且兼容 -p、单横杠及 config 写防线
- **GIVEN** 注入运行时 Cobra 构造计数器的测试环境与隔离配置目录
- **WHEN** 经 `cli.Run` 与 `Runner.Run` 分别执行 `render -host pi`、`hook --host claude --event Stop`、`daemon`/`mcp`、`-v`、`--version`、`version`、`-p --json`、`-p --plain`、`-p --sessions --json`、`--verbose -p --json`、`config --project reset`、`config apply --set k=a,b`、`path`（无子命令）、`path --json`
- **THEN** 热路径与精确 1 参版本入口调用 `newRootCmd` 次数均为 `0`；`-p` 全部组合正确转发 `inspect` 并返回 `0`；`config --project reset` 退出 `2` 且零写盘；`--set k=a,b` 保持单值不被逗号拆分；裸 `path` 与 `path --json` 退出 `2`（后者输出单行 JSON 错误信封且 stderr 为空）

#### Scenario: 生成 Shell 自动补全脚本且补全结果不泄漏内部项
- **GIVEN** 编译后的 CLI 入口
- **WHEN** 执行 `agent-hud completion zsh`（及 `bash`/`fish`/`powershell`）以及 `agent-hud __complete ""`、`agent-hud __complete update --`
- **THEN** 补全脚本命令均退出 `0` 且输出有效脚本；`__complete` 输出不包含 `render`/`hook`/`daemon`/`mcp` 与 `--post-apply`/`--expected-sha256`/`--background`

### Requirement: 首次启用按系统语言自动识别全量 5 语言 CLI 文本
在未设置 `AGENT_HUD_LOCALE` 且全局配置未设非 `"auto"` 的 `locale` 时，CLI SHALL 按 `LC_ALL` → `LC_MESSAGES` → `LANG` → `LANGUAGE`（跳过空与 `C`/`POSIX` 变体，取首个命中可用词典的标签）→ 非热路径 OS 系统语言兜底（`AGENT_HUD_SYSTEM_LOCALE`）→ `en` 自动识别目标语言（且不读取调用方工作区 CWD），并在 `en`/`zh-CN`/`zh-TW`/`ja`/`ko` 全部 5 套词典中对所有公开命令 `--help`（含内置 `help`/`-h`/公开 flag/错误提示）与人类可读执行结果保持 100% 键一致本地化。

#### Scenario: 首次无配置文件按系统语言展示 5 语言帮助并全命令遍历零漏翻
- **GIVEN** 全局配置文件不存在，`env` 分别设置 `LANG=zh_CN.UTF-8`、`LANGUAGE=:C.UTF-8:ja_JP.UTF-8:en`、`AGENT_HUD_SYSTEM_LOCALE=zh-Hant-HK`（以及 `AGENT_HUD_LOCALE=ko` 覆写全局配置 `zh-CN`）
- **WHEN** 递归遍历全部公开命令与子命令执行 `--help`
- **THEN** 退出码均为 `0`，所有分组标题、命令说明、`-h` 帮助说明与公开 flag 说明均匹配目标语言（`zh-CN`/`ja`/`zh-TW`/`ko`），无未翻译原始 i18n key，且非英文环境下无残留 Cobra 默认英文帮助样板

#### Scenario: 隔离单测环境不泄漏宿主机系统语言且 inspect 不读取调用方 CWD
- **GIVEN** 单测传入不含任何语言环境变量的空 `env`（含 `PWD` 指向含 `ja` 配置的工作区），`inspect` 针对 `NoWorkspace` 会话运行
- **WHEN** 执行 `agent-hud --help` 与 `agent-hud inspect --plain`
- **THEN** 均稳定回退为 `en` 不受测试机 OS 语言影响，且 `ConfigStore.LoadEffective` 在该路径下从未以非空 `cwd` 被调用

### Requirement: 统一双流 CLI 人类可读呈现器（现代简洁 + 安全折叠白名单 + 独立流无色降级）
所有非 TUI、非 `--json` 生命周期与诊断命令（`update`、`doctor`、`doctor --fix`、`path`、`init`、`wire`、`unwire`、`sync`、`uninstall`、`config inspect|apply|themes|undo|reset`）SHALL 通过接收独立 `stdout`/`stderr` 的统一 CLI Presenter 输出人类可读文本：按目标 writer 独立判定 TTY 与 `NO_COLOR != ""` / `TERM=dumb`（非 TTY 或禁用色彩时该流零 `\x1b[` 转义序列，不干扰 `render`/`preview`/`config preview`）；严格按安全折叠白名单仅折叠确认无动作的正常项，绝不隐藏检测故障、非致命失败、第三方冲突或人工介入提示，并支持全局 `--verbose` 展开明细；全部输出（含错误与 `stderr` 告警）继续执行凭据与敏感路径脱敏。

#### Scenario: update 人类输出展示真实版本迁移、过滤非当前 OS 项、无复读并覆盖全状态
- **GIVEN** 模拟 `UpdateReport` 覆盖：(a) macOS 下 `2.1.0 → 2.2.0` 含 `windows.old_cleanup: skipped`、`daemon.recycle: skipped (skipped)` 与其余 5 个 skipped 项；(b) `PreviousVersion == ""` 或同版报告的防御性展示；(c) `up_to_date`、`update_available`、`skipped`（`offline`）、`post_applied`、`superseded`；(d) 二进制已升级但某 post-apply 项 `failed`（退出 `0` 伴警告）与 Stage 1/2 失败（退出 `1` 伴脱敏 `stderr`）
- **WHEN** 分别以默认模式与 `--verbose` 执行 `agent-hud update`
- **THEN** (a) 默认模式展示 `v2.1.0 → v2.2.0` 与单行折叠跳过摘要（计数 `6`、不含 `windows.old_cleanup`、`action=updated`、`skipped (skipped)`），`--verbose` 展开 6 项可读明细；(b)–(d) 准确展示对应状态、退出码与脱敏告警

#### Scenario: doctor、生命周期与配置命令按安全折叠白名单渲染并保持独立流无色降级与完整脱敏
- **GIVEN** (a) `doctor` 含非阻塞更新/Daemon 告警、宿主 `Inspect` 报错（`Detected=false` 但含错误消息）与正常未检测宿主；(b) `doctor --fix` 含 `fixed`（daemon 安全关闭）与 `skipped` 项，以及 `OK=false` 且 0 项 `failed` 的异常态；(c) `wire` Pi 路径含空格且 `SkillStatus="error"` 带敏感令牌、`unwire` 含 `RestoredBackup=true`、`init` 含 `PathResult.OK=false`、`uninstall` 含 `ManualActionRequired=true`/`PreservedPaths`、`config apply --dry-run` 与 `Changed=false`；(d) `stdout`/`stderr` 分别重定向或设 `NO_COLOR=1`
- **WHEN** 执行对应命令（默认、`--verbose`、`--json` 及参数错）
- **THEN** 非阻塞告警的 `doctor` 退出 `0`；宿主 `Inspect` 错误、`PathResult.OK=false`、`ManualActionRequired`、`!RepairReport.OK` 均显式展示不被折叠；`wire` 在 `stdout` 保留脱敏后的 Pi `Command` 路径并在 `stderr` 输出脱敏 skill 告警；`unwire` 不泄漏第三方 `RestoredCommand`；`config apply --dry-run` 明确标注未写盘；非 TTY writer 或 `NO_COLOR=1` 零 `\x1b[`，且所有 `--json` 错误与报告契约零退化

## MODIFIED Requirements

### Requirement: Agy 本地 DB 分级模型身份匹配、缓存升版、脱敏与离线重投影
共享 `hud.CanonicalModelFamily` SHALL 保持既有行为不变（不放宽 Claude/Codex 边界）；新增 Agy 专属 `hud.CanonicalAgyModelFamily` 仅剥离 Agy 思考档位后缀（`-xhigh`/`-high`/`-medium`/`-low`/`-minimal`/`-thinking`）与 `-YYYYMMDD` 日期（循环收敛，不剥离 `-fast`/`-none`/`-flash` 或版本数字，拒绝不透明脱敏占位符）；`agydb.Collector` SHALL 升级 `agyDBCacheSchemaVersion = 2` 并先经 `layout.SanitizeExternalModelIdentifier` 脱敏 `DisplayName` 与 `ResponseModel` 再填充模型族字段；`ReconcileContextBudget` SHALL 按「离线冻结结论 → Tier 0 Orchestrator 主 ID 优先 → 不透明脱敏 fail-closed → Tier 1 强机器 ID 对比（冲突必拒）→ Tier 2 缺强 ID 时展示名回退」分级裁决 `agyDbModelSwitched`，且离线 `InspectService` 重投影 SHALL 保留已冻结的 `AgyDBModelSwitched` 结论。

#### Scenario: Agy 同模型含思考档位后缀与省略版本号展示名时不误判切换且缓存升版自动刷新
- **GIVEN** (a) Agy stdin 报 `model.id="gemini-4-neon-xhigh"`、`model.display_name="Gemini Neon (XHigh)"`、`used_percentage=93.8`，Agy 本地 DB 报 `ctxUsed=479601`、`ctxMax=512000`、`DisplayName="Gemini Neon (XHigh)"`、`ResponseModel="gemini-4-neon"`（及 `ResponseModel=""` 变体、`model-20261229-xhigh` 日期+档位组合变体）；(b) 磁盘存在旧 `schemaVersion=1` 缓存缺少 `LastResponseModelFamily`
- **WHEN** 执行 `agydb.Collector`、`ReconcileContextBudget` 与完整 `RenderService` 渲染（默认 `valueFormat="both"`）
- **THEN** 旧 v1 缓存自动失效重扫并写入脱敏 v2 缓存；`agyDbModelSwitched` 为 `false`，`reconcileState` 为 `"authoritative"`，`context.HasLimit` 为 `true`（`479601/512000`），状态栏输出包含 `94%` 与 `479.6k/512k`

#### Scenario: 强机器 ID 冲突、真实切模型、敏感串落盘防线、非 Agy 边界与离线重投影均严格受控
- **GIVEN** (a) 同展示名但不同版本 ID：`ActiveModelID="gemini-5-neon-xhigh"` + `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `ResponseModel="gemini-4-neon"` + `DisplayName="Gemini Neon (XHigh)"`（分别测试有 `hostPct`、无 `hostPct`、带有效 override 与 `physical` 模式）；(b) `IsOrchestrator=true` 且活跃 ID 切为 `"claude-opus-4-6"` 而展示名滞留 `"Orchestrator"`；(c) DB `DisplayName`/`ResponseModel` 含敏感串 `"sk-secret123456"`；(d) Claude `lookupClaudeModelAutoCompact` 与 Codex `shouldAcceptLiveCodexRolloutReplacement` 面对 `custom-model` vs `custom-model-fast`；(e) 离线 `InspectService` 对已冻结 `AgyDBModelSwitched=true` 快照执行 `autoCompact <-> physical` 重投影
- **WHEN** 执行对应采集、对账与重投影
- **THEN** (a) 与 (b) 均判 `agyDbModelSwitched=true`（有 `hostPct` 无 override 的 `autoCompact` 降级 `stdin_pct_only`，无 `hostPct` 降级 `degraded`，有效 override/physical 保持既有优先级）；(c) 落盘缓存零含 `"sk-secret123456"` 且不透明脱敏标识 fail-closed 不误匹配；(d) Claude 与 Codex 行为零放宽；(e) 离线重投影后仍保留 `AgyDBAvailable=true` 与 `AgyDBModelSwitched=true`
