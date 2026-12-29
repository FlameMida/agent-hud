# Cobra CLI 命令治理、人类可读输出与 Agy 上下文模型匹配修复设计

## 目标与成功标准

> 原始需求：
> 1. 「是否有必要引入cobra 来管理终端命令？现在看起来有点乱且命令输出的东西也很晦涩」→ 选定方案 A（Cobra + 统一 CLI Presenter），「严格遵守现有契约……并且给每个命令加上说明，首次启用没有设置语言时按照系统语言自动识别显示」，选定现代简洁风格与全量 5 语言 `--help`。
> 2. 「btw agy的上下文长度你是默认隐藏了吗？需要调整成默认开启」→ 「不能一起做了吗」

用 Cobra 统一治理 CLI 命令树、分组帮助、参数校验与 Shell 补全，补齐统一的人类可读输出层与 5 语言系统语言自动识别，同时修复 Agy 本地 DB 模型家族误判导致上下文分数（如 `479.6k/512k`）被错误降级隐藏的问题。

**成功标准**：
1. 全部既有公开与内部命令名、受支持参数形式、`--json` 输出结构/单行错误信封、退出码（`0`/`1`/`2`/`3`）、热路径 AST 与运行时零 Cobra 构造守卫、及 `no func init()` 边界 100% 通过。
2. `agent-hud`（无参）、`--help`、任意公开子命令 `--help` 均输出分组清晰、隐藏内部项、随系统语言自动识别的 5 语言本地化帮助（含内置 `help`/`-h` 与全部公开 flag 说明），提供 `completion` 且 `__complete` 不泄漏内部命令或隐藏 flag。
3. `update`、`doctor`、`doctor --fix`、`path`、`init`、`wire`、`unwire`、`sync`、`uninstall`、`config inspect|apply|themes|undo|reset` 的默认人类输出符合定稿 `final-cli-v1`（现代简洁、按正向安全折叠白名单仅折叠确认良性无动作项、绝不吞掉故障/第三方保护/语义不明/人工介入状态、`--verbose` 展开明细、按 `stdout`/`stderr` 独立判断 TTY 与 `NO_COLOR != ""`/`TERM=dumb` 无 ANSI 降级）。
4. Agy 同模型会话（含 `gemini-4-neon-xhigh` / `Gemini Neon (XHigh)`、以及缺失 `ActiveModelID` 但展示名匹配的会话经 Render → 快照 → 实时 Inspect 全链路）不再误置 `agyDbModelSwitched=true`，升级缓存 schema 后默认展示完整上下文比例与分数（`used/limit`），同时保持共享 `CanonicalModelFamily` 与 `SanitizeExternalModelIdentifier` 对非 Agy 零变更、强机器 ID 冲突（含同展示名不同版本 ID 与 `@v` 版本尾段冲突）、普通模型与 Orchestrator 的滞后展示名跨族矛盾以及实时 Inspect 下的 DB 分子来源边界均严格受控，且离线 `inspect` 重投影通过三态指针同时保真 `true` 与 `false` 两种切换结论。

## 非目标

- 不更改任何现行命令名、子命令名、`--json` JSON Schema 字段或退出码语义（严格遵循 ADR-0013；`doctor` 非阻塞告警保持退出 `0`，`update --force` 保持既有限制覆盖语义，二进制提交后单个附属失败或 `post_apply.exec` 失败保持退出 `0`，`update --background` 遇 `uninstall_in_progress` 保持退出 `0`，Presenter 绝不反推覆盖服务退出码）。
- 不改动 TUI（`setup` / `config` Studio / `inspect` 弹窗）的交互布局与非 TTY 退出码 `2` 契约，不改变 `render`、`preview`、`config preview`、`config get`、`config schema` 的既有输出格式。
- 不引入 `spf13/viper`（继续使用现有 lossless JSONC `config.Store`）。
- 绝不在热路径（`render`/`hook`/`daemon`/`mcp`）与精确版本快捷入口（`-v`/`--version`/`version`）构造 Cobra 命令树或执行外部 OS 语言探测；绝不放宽非 Agy（Claude/Codex/Pi）或真实跨模型切换的降级边界。

## 关键决策

- **命令框架与双层热路径隔离**：详见 [ADR-0015](../../adr/0015-cobra-cli-fast-path-and-unified-presenter.md) —— 显式引入 `github.com/spf13/cobra v1.10.2` 与直接依赖 `github.com/spf13/pflag v1.1.0`，全部命令经显式构造函数装配（零 `func init()`）。`cli.Run` 与 `Runner.Run` 双层均在进入 Cobra 前直接分派 `render`（保留 stdlib `flag`、兼容 `-host`、恒退出 `0`）、`hook`（100ms 预算、恒退出 `0`）、`daemon`、`mcp`（`cli.Run` 保持 `newFastRenderRunner` AST 守卫；均零 Cobra 构造）及精确 1 参 `-v`/`--version`/`version`；这 4 个内部命令不注册为 Cobra 可执行子命令（天然隐藏且杜绝 `--verbose render` 绕过热路径；`render`/`hook` 恒退 `0` 为公开 `--help` 要求的明确例外）。
- **命令与参数兼容优先级矩阵**：
  - **根级 `-p`/`--popup` 快捷入口**：在进入 Cobra `Execute` 前由 `normalizeRootArgs` 将根级 `-p`/`--popup`（及前置 `--verbose -p`、`-p=true`/`--popup=true`）规范化为 `inspect` 并原样保留后续全部子参数（如 `-p --json`、`-p --plain`、`-p --sessions --json`、`-p --help`），对 `--popup=false` 或 `-p` 接其他子命令返回退出码 `2`；根 `--help` 在快捷/全局参数区展示 `-p, --popup` 而不注册吞噬子参数的 Cobra 布尔 flag。
  - **旧单横杠长参数与 `pflag` 差异兼容**：在非 `render`/`hook` 命令进入 Cobra 前由 token 感知的 `normalizeCompatFlags` 精确将受支持的旧单横杠长参数（如 `-json`、`-project`、`-wizard`、`-no-modify-path`、`-host`、`-fix`、`-cwd` 等）规范化为双横杠，**遇到 `--` 立即停止且跳过取值型参数的值**（例如 `inspect --session -json --plain` 与 `sync --cwd -project --offline` 必须逐字保留 `-json` 与 `-project`）；`--set` / `--unset` 使用 `StringArrayVar`（禁止 `StringSliceVar` 按逗号拆分）；所有原依赖 `flag.FlagSet.Visit` 的参数统一改用 `cmd.Flags().Changed(name)` 保留显式空字符串（如 `--cwd=""`、`--expected-sha256=""`）与路径尾随空格。
  - **`config` 与 `path` 子命令位置及终止式帮助防误写守卫**：在进入 Cobra `Find` 前执行严格位置与终止式帮助规则（仅允许最前导全局 `--verbose` 除外）：
    - **终止式帮助前缀**：若 `config` 或 `path` 之后首个参数为 `-h` 或 `--help`，仅允许其余参数全为空或 `--verbose`（并直接收敛为 `["config", "--help"]` / `["path", "--help"]` 退出 `0`）；若后接任意子命令（如 `reset`/`undo`/`uninstall`）、`--help=false` 或其他参数（例如 `config --help --verbose reset --help=false`、`config --help --verbose undo --help=false`、`path --help --verbose uninstall --help=false`），**直接拒绝返回退出 `2`（零业务调用，零配置/备份/PATH 变更）**。
    - **`config` 非帮助前置 flag**：若 `config` 之后首个参数以 `-` 开头且非 `-h`/`--help`，则仅允许合法交互参数（`--project`/`--wizard`/`--no-modify-path`/`--verbose` 及其旧单横杠形式）且禁止出现任何位置参数或非交互 flag，统一拒绝 `config --project reset`、`config --cwd /tmp/project reset`、`config --json=true reset`、`config --json=true undo`（退出 `2`、零业务调用、零配置/备份变更）；保留 `config [交互参数]` 与 `config <subcmd> [参数]`（`config get/set/unset` 仍支持 `--project` 置于子命令后任意位置）。
    - **`path` 非帮助前置 flag**：若 `path` 之后无参数或首个参数非 `status`/`install`/`uninstall`（且未命中上述终止式帮助，例如 `path --json=true uninstall`），直接拒绝返回退出 `2`（经统一框架错误出口支持 `--json` 单行错误信封）且零业务调用。
  - **版本、缺失子命令与 `--verbose` 边界**：仅精确 1 参 `-v`/`--version`/`version` 走极速打印退出 `0`，`version --help` 走 Cobra 帮助退出 `0`，`version --bogus` 退 `2`；全局持久 `--verbose` 对 `--json`、`completion`、`config get`、`config schema`、`preview`、`inspect` 无输出影响；`update` 的 `--background`/`--post-apply`/`--from-version`/`--expected-version`/`--expected-sha256` 与 `sync` 的 `--background` 标记 `MarkHidden` 且保持完整可执行；`agent-hud completion <bash|zsh|fish|powershell>` 输出标准补全脚本退出 `0` 且 `__complete` 不泄漏内部命令或隐藏 flag。
  - **统一框架错误出口与 `--json` 信封边界**：所有业务 handler 自行处理业务报告、业务错误码（如 `validation_error`、`config_conflict`、`no_undo_backup`、`purge_confirmation_required`、`unavailable`、`corrupt_config`、`InitApplyReport` 退出 `3` 等）与退出码并置 `*exitCode` 后返回 `nil`；所有框架层错误（**包括** `normalizeRootArgs` 前置规范化错误、`config`/`path` 位置与帮助守卫错误、Cobra flag 解析错误与 `Args` 数量错误）统一经单一框架错误出口处理：由 `wantsJSONEnvelope(args)`（使用 `strconv.ParseBool` 完整兼容 `true`/`false`/`1`/`0`/`t`/`T`/`TRUE`/`True`/`f`/`F`/`FALSE`/`False`，裸 `--json`/`-json` 视为 `true`，遇 `--` 停、跳过取值型参数值、末次有效赋值胜出）判定需要 JSON 时，向 `stdout` 输出单行 `{"ok":false,"errorCode":"invalid_args","error":"..."}`（`stderr` 为空，退出 `2`，安全容忍 `nil` writer），否则向 `stderr` 输出本地化简洁错误与 `--help` 提示（退出 `2`）。
- **系统语言自动识别与全链路 `"auto"` 一致性**：
  - 将空串与大小写不敏感 `"auto"` 在**全链路**（`shouldProbeOSLocale`、`resolveCLILocale`、`ResolveLocale` 环境变量遍历、以及 **`InspectService`、`RenderService` 的正常渲染 / `RenderFallback` / 配置重载全部调用方**）统一视为“未指定语言”，避免 `AGENT_HUD_LOCALE=auto` 抢占全局有效配置语言（如 `locale="ko"`）。
  - CLI 帮助与命令输出语言由 `resolveCLILocale(env, cfgStore, tr)` 只读加载**全局配置**（`LoadEffective("", "")`，绝不读取调用方 `env["PWD"]` 以保 `inspect` 的 `NoWorkspace` 隔离）并按统一优先级裁决：`AGENT_HUD_LOCALE`（非空且非 `"auto"`）> 全局配置非 `"auto"` 的 `locale` > `LC_ALL` > `LC_MESSAGES` > `LANG` > `LANGUAGE`（按 `:` 拆分，跳过空项、`"auto"` 及 `C`/`POSIX`/`C.*`/`POSIX.*`，取首个命中内置或外部已加载词典的标签）> `AGENT_HUD_SYSTEM_LOCALE`（仅由 `cmd/agent-hud/main.go` 在非热路径、非版本快捷入口且上述有效语言变量与自身均未指定时通过平台探测注入：Windows `GetUserDefaultLocaleName` 验证返回长度 `n > 1` 解码 `buf[:n-1]`、macOS 150ms 超时 `/usr/bin/defaults read -g AppleLanguages` 独立解析、其他平台返回 `""`）> `"en"`。
  - `canonicalizeTag` 补齐 `zh-hant*` → `zh-TW` 与 `zh-hans*` → `zh-CN` 规则；`inspect` 的会话显示语言继续由 `InspectService` 在目录身份核验后独立裁决。
- **界面定稿与组件映射**：

| 原型路径与版本 | 适用角色/视口/状态 | 界面约定与组件映射 | 已采纳决定与契约指针 | 模拟业务边界 | 确认来源 |
| --- | --- | --- | --- | --- | --- |
| [assets/final-cli-v1.html](assets/final-cli-v1.html)（SHA-256 `88ae6dc877620e1250b27cdd608da21c6e79bf62cb4c9703b2253e1adc62047a`） | 终端人类用户；按 `stdout`/`stderr` 独立 TTY 彩色与 `NO_COLOR != ""`/非 TTY 降级；`--help`、各命令成功/告警/失败/`--verbose` 态 | 复用 `lipgloss/v2`、`tui/theme.go` Tokyo Night 色盘与 5 语言 `i18n`；等价演示档；完整约定摘要、组件映射表、正向安全折叠白名单、已知偏差与还原要点见 [assets/final-cli-v1-mapping.md](assets/final-cli-v1-mapping.md) | 方案 A 现代简洁风格 + 全量 5 语言 `--help`；对应下方 ADDED/MODIFIED Requirements | 版本号、路径、PID 与宿主状态均为静态演示数据；日语页签为精简示例 | `cli-output-styles.html`（`binding_verified: true`）选定方案 A + 用户对话确认批准设计（`ok`）+ Codex 第 1/2/3/4 轮独立审查校准 |

- **Agy 分级模型身份匹配、缓存升版、脱敏与全链路隔离规则**：
  - 保留共享 `hud.CanonicalModelFamily` 与 `layout.SanitizeExternalModelIdentifier` 100% 不变（零影响 Claude 配置查找、Codex rollout 拒收及全仓既有脱敏测试）。
  - **强机器身份与分子来源全链路隔离（覆盖 Render 与实时 Inspect 双通道）**：
    1. `internal/app/telemetry_eval.go` 区分原始机器身份 `rawMachineID := EnsureInternalModelSanitized(state.Model.ID, "model")` 与物理窗口查找回填身份 `lookupModelID`（仅在 `rawMachineID == ""` 时回填 `DisplayName`），向 `hud.ContextReconcileInput.ActiveModelID` 严格传入 `rawMachineID`；
    2. `ReconcileContextBudget` 在 `hostID == "agy"` 时：`Tier 1` 仅消费原始 `in.ActiveModelID`（绝不回填 `ActiveModelDisplay`），且写入 `diag.Evidence.ModelID` 时仅写原始 `in.ActiveModelID`（不把 `DisplayName` 存进 `Evidence.ModelID`）；
    3. `InspectService.reconstructStateFromEvidence` 对 `strings.EqualFold(state.HostID, "agy")` **严禁**从来源不明的 `ev.ModelID` 回填 `state.Model.ID`（同时保护旧快照中 `ev.ModelID` 曾存有展示名的实时 Inspect 场景）；
    4. `InspectService.buildRawContextFromEvidence(hostID, ev, ...)`（含 `reconstructStateFromEvidence` 与 `CatalogRawLimit` 漂移二次对账两处调用）在 `hostID == "agy"` 时**严禁**将可能源自历史 Agy DB 的 `ev.ObservedUsed` 提升为 `HasHostUsed = true` 或透传 `ev.ObservedEstimated`：严格保留纯宿主来源 `HasHostUsed = ev.HasHostUsed`、`Used = ev.HostUsed`（`!HasHostUsed` 时置 `0`）、`Estimated = false`，确保实时 Inspect 遇模型切换或禁用 `agyLocalDb` 时，绝不把被拒的旧 DB 分子伪装成可信 stdin 分子破坏 8 场景矩阵。
  - **Agy 专属规范化与脱敏版本冲突防线**：新增 `hud.IsRedactedOrEscapedModelID(raw string) bool`（判定裁剪小写后以 `"redacted-model-"` 或 `"ext-model-"` 开头，无论是否含 `/tail`）与 `hud.CanonicalAgyModelFamily(raw string) string`：遇到空串或 `IsRedactedOrEscapedModelID(raw)` 直接返回 `""`（拒绝忽略脱敏前缀后的 `/tail`，阻断 `@v1.2`/`@v2.0` 截尾碰撞）；其余经网关 `/`、括号与分隔符归一后，循环迭代剥离尾部 `-YYYYMMDD` 与 Agy 思考档位后缀（仅 `-xhigh`/`-high`/`-medium`/`-low`/`-minimal`/`-thinking`，**不剥离** `-fast`/`-none`/`-flash` 或版本数字）。
  - **`agydb.Collector` 缓存升版与先脱敏后落盘**：升版 `agyDBCacheSchemaVersion = 2`（自动淘汰旧 v1 缓存并重扫），先对 `latest.DisplayName` 与 `latest.ResponseModel` 分别执行 `layout.SanitizeExternalModelIdentifier(..., "model")` 脱敏，再派生 `LastModelName`、`LastModelFamily`、`LastResponseModelFamily` 及 `LastModelRedacted`。
  - **`ReconcileContextBudget` Agy 五步分级裁决与深拷贝**：
    1. **三态离线冻结结论**：`AgyDBTelemetry.PreEvaluatedSwitched *bool`（`json:"-"`，由 `CloneAgyDBTelemetry` 深拷贝）非 `nil` 时直接取 `*PreEvaluatedSwitched`（`*false` 保真正常普通模型快照的未切换结论不退化，`*true` 保真已切换快照的切换结论不丢失），`InspectService.reconstructStateFromEvidence` 在 `!liveAgyReady && configAllowsAgyDB && sh.AgyDBAvailable` 时对 `true` 与 `false` 两种快照均写入 `PreEvaluatedSwitched = &sw`；
    2. **Tier 0（Orchestrator）**：`IsOrchestrator == true` 时取 `primary := CanonicalModelFamily(rawActiveID)`（仅当 `rawActiveID == ""` 时回退 `ActiveModelDisplay`），主身份非空且不含 `"orchestrator"` 即判 `agyDBSwitched = true`；
    3. **脱敏/版本失真保护**：若 `IsRedactedOrEscapedModelID(rawActiveID)` 或 `IsRedactedOrEscapedModelID(in.ActiveModelDisplay)` 或 `in.AgyDB.LastModelRedacted` 为真，一律 fail-closed 判 `agyDBSwitched = true`；
    4. **Tier 1（强机器 ID vs 强机器 ID，冲突必拒）**：当 `activeIDFam := CanonicalAgyModelFamily(rawActiveID)` 与 `dbRespFam := CanonicalAgyModelFamily(AgyDB.LastResponseModelFamily)` 均非空时，**仅以 `activeIDFam == dbRespFam` 裁决**；
    5. **Tier 2（缺单侧强机器 ID 时的矛盾校验回退）**：先用同侧一致性辅助函数 `agyMachineAndDisplayCompatible(machineFam, dispFam)`（严格仅允许精确相等，或 `dispFam` 仅省略 `machineFam` 中的纯数字版本段且剩余非数字段长度 ≥ 2 且按序完全一致，如 `gemini-4-neon` ↔ `gemini-neon`，绝不允许跨家族、单通用词或冲突数字版本）校验两侧：若活跃侧同时有 `activeIDFam` 与 `activeDispFam` 且不兼容（如 `claude-opus-4-6` 伴滞后展示名 `Gemini Neon (XHigh)`），丢弃滞后 `activeDispFam`；若 DB 侧同时有 `dbRespFam` 与 `dbDispFam` 且不兼容，丢弃滞后 `dbDispFam`。随后：
       - **2a（活跃侧有 `activeIDFam`、DB 缺 `dbRespFam`）**：仅当 `dbDispFam != ""` 且满足 `activeIDFam == dbDispFam || (activeDispFam != "" && activeDispFam == dbDispFam) || agyMachineAndDisplayCompatible(activeIDFam, dbDispFam)` 时匹配，否则当 `dbDispFam != ""` 判 `agyDBSwitched = true`；
       - **2b（DB 有 `dbRespFam`、活跃侧缺 `activeIDFam`）**：对称，仅当 `activeDispFam != ""` 且满足 `activeDispFam == dbRespFam || (dbDispFam != "" && activeDispFam == dbDispFam) || agyMachineAndDisplayCompatible(dbRespFam, activeDispFam)` 时匹配，否则当 `activeDispFam != ""` 判 `agyDBSwitched = true`；
       - **2c（两侧均无强机器 ID）**：均非空时仅以 `activeDispFam == dbDispFam` 匹配，任一侧全空（且无脱敏）时保持既有 fail-open 行为。
- **服务层真值保真（Daemon / Update / Skill 分类，绝不在生产端丢弃故障或第三方保护信号）**：
  1. **`ShutdownIfOutdated` 保守端到端故障分类（`internal/adapter/inbound/daemon/shutdown.go` + `transport_unix.go`）**：参照 `ForceShutdown`，先检查 `ctx.Err() != nil || errors.Is(dialErr, context.Canceled) || errors.Is(dialErr, context.DeadlineExceeded) || os.IsTimeout(dialErr)` 并加固 Unix `isEndpointMissing` 拒绝 `EACCES`/`EPERM`/超时/取消；对 `isStaleSocketPath` 与 `isEndpointMissing` 均核验 `daemon-live.lock` 活跃态——**仅当确认端点缺失且无活跃 `daemon-live.lock` 时**才返回 `Action="skipped", Reason="not_running"`，其余拨号失败（权限拒绝、超时、上下文取消、非套接字文件、活跃锁）一律返回 `Action="failed"` 及明确 `Reason`（`dial_failed`、`daemon_live_lock_active`、`remove_stale_socket_failed` 等），全部 5 类 `skipped` 分支亦填充明确 `Reason`（`not_running`/`up_to_date`/`empty_socket_path`/`incomparable_version`/`newer_daemon_running`）；
  2. **`UpdateService.runPostApply` 保真 Daemon 失败与 `path.symlink` 健康态（`internal/app/update_service.go`）**：Step 5 显式检查 `errors.Is(dErr, port.ErrUninstallInProgress) || dRes.Reason == "uninstall_in_progress"` 触发 `failUninstall`（直接 `--post-apply` 退 `1`；外层 `update` 已提交二进制后仍按既定契约保持退出 `0` 并记录失败告警），并对 `dErr != nil || dRes.Action == "failed"` 记录 `Status="failed"` 与经 `RedactUpdateReport` 脱敏的 `dRes.Message`（不再吞成 `skipped (failed)`）；Step 2 在 `pRep.Action == "up_to_date" && pRep.Reason == ""` 时写入 `act.Message = "up_to_date"`；
  3. **`EnsureManagedSkillForUpdate` 先分类独立 Skill（`internal/adapter/outbound/storage/settings/skills_settings.go`）**：在检查宿主配置文件 `os.Lstat(sp)` 缺失前，先只读执行 `readWireStateReadOnly` + `classifySkillReadOnly`——若独立存在第三方 Skill 文件（如无 Agy `settings.json` 但存在 `~/.gemini/config/skills/agent-hud/SKILL.md`）则直接以零写盘返回 `Status="skipped", Message="foreign_preserved", Target=skillPath`（读取故障返 `Status="failed"`），保证 `doctor`、`init --detect` 与 `update` 对独立第三方 Skill 保持三端一致且永不折叠。

## ADDED Requirements

### Requirement: 分组帮助、隐藏内部项、参数兼容与 Shell 自动补全
CLI SHALL 通过显式构造的零 `init()` Cobra 命令树提供分组根帮助（`core`、`lifecycle`、附加命令）、每个公开命令及公开 `--flag`（含内置 `help`/`-h`）的说明，提供 `completion <bash|zsh|fish|powershell>` 子命令且 `__complete` 不泄漏内部项；同时在 `cli.Run` 与 `Runner.Run` 双层保持 `render`/`hook`/`daemon`/`mcp` 及精确 1 参版本入口的零 Cobra 直通，并完整保留 `-p`/`--popup` 子参数转发、既有单横杠长参数兼容、`config`/`path` 子命令位置及终止式帮助防误写守卫、`cmd.Flags().Changed` 显式语义及 `strconv.ParseBool` 驱动的 `--json` 错误信封边界。

#### Scenario: 无参或 --help 输出分组帮助且隐藏内部命令与内部 flag
- **GIVEN** 任意未配置或已配置 `locale` 的环境
- **WHEN** 用户执行 `agent-hud`、`agent-hud --help`、`agent-hud update --help`、`agent-hud config --help` 与 `agent-hud version --help`
- **THEN** 退出码均为 `0` 且输出写入 stdout；根帮助包含分组标题、`-p, --popup` 快捷说明及全部公开命令，且不出现 `render`/`hook`/`daemon`/`mcp`；`update --help` 不出现 `--post-apply`/`--expected-sha256`/`--expected-version`/`--from-version`/`--background`（但直接传入仍可执行）；`config --help` 包含全部 10 个子命令；`version --bogus` 返回 `2`

#### Scenario: 热路径与精确版本入口双层直通零 Cobra 构造且兼容 -p、单横杠、位置/帮助防误写与完整 JSON 布尔信封
- **GIVEN** 注入运行时 Cobra 构造计数器的测试环境与已有非空配置文件的隔离目录
- **WHEN** 经 `cli.Run` 与 `Runner.Run` 分别执行 `render -host pi`、`hook --host claude --event Stop`、`daemon`/`mcp`、`-v`、`--version`、`version`、`-p --json`、`-p --plain`、`-p --sessions --json`、`--verbose -p --json`、`--popup=false --json`、`inspect --session -json --plain`、`sync --cwd -project --offline`、`config --project reset`、`config --cwd /tmp/project reset`、`config --json=true reset`、`config --json=true undo`、`path --json=true uninstall`、`config --help --verbose reset --help=false`、`config --help --verbose undo --help=false`、`path --help --verbose uninstall --help=false`、`config apply --set k=a,b`、`config apply --set theme.name=nord --expected-sha256= --json`、`doctor --json=T extra`、`path`（无子命令）
- **THEN** 热路径与精确 1 参版本入口调用 `newRootCmd` 次数均为 `0`；`-p` 有效组合正确转发 `inspect` 退 `0`；`--popup=false --json` 与 `doctor --json=T extra` 均经统一框架错误出口返单行 JSON 错误信封（stderr 空，exit `2`）；`-json`/`-project` 作为取值型参数值被逐字保留；全部前置 flag 与帮助绕过反例均退出 `2`、零业务调用且配置/备份/PATH 原封不动；`--set k=a,b` 不按逗号拆分；显式 `--expected-sha256=` 触发 `config_conflict`（exit `1` 且配置文件与 `.undo.jsonc` 备份内容零变更，对照未传时成功写入）

#### Scenario: 生成 Shell 自动补全脚本且补全结果不泄漏内部项
- **GIVEN** 编译后的 CLI 入口
- **WHEN** 执行 `agent-hud completion zsh`（及 `bash`/`fish`/`powershell`）以及 `agent-hud __complete ""`、`agent-hud __complete update --`
- **THEN** 补全脚本命令均退出 `0` 且输出有效脚本；`__complete` 输出不包含 `render`/`hook`/`daemon`/`mcp` 与 `--post-apply`/`--expected-sha256`/`--background`

### Requirement: 首次启用按系统语言自动识别全量 5 语言 CLI 文本
将空串与大小写不敏感 `"auto"` 在全链路（含 `shouldProbeOSLocale`、`ResolveLocale`、`resolveCLILocale`、`InspectService` 与 `RenderService`）统一视为未指定语言；在未指定 `AGENT_HUD_LOCALE` 且全局配置未设非 `"auto"` 的 `locale` 时，CLI SHALL 按 `LC_ALL` → `LC_MESSAGES` → `LANG` → `LANGUAGE`（跳过空、`"auto"` 与 `C`/`POSIX` 变体，取首个命中可用词典的标签）→ 非热路径 OS 系统语言兜底（`AGENT_HUD_SYSTEM_LOCALE`）→ `en` 自动识别目标语言（且不读取调用方工作区 CWD），并在 `en`/`zh-CN`/`zh-TW`/`ja`/`ko` 全部 5 套词典中对所有公开命令 `--help`（含内置 `help`/`-h`/公开 flag/错误提示）与人类可读执行结果保持 100% 键一致本地化。

#### Scenario: 首次无配置文件按系统语言展示 5 语言帮助、全链路正确处理 AGENT_HUD_LOCALE=auto 且零漏翻
- **GIVEN** 全局配置文件不存在或设 `locale="ko"`，`env` 分别设置 `LANG=zh_CN.UTF-8`、`LANGUAGE=:C.UTF-8:ja_JP.UTF-8:en`、`AGENT_HUD_SYSTEM_LOCALE=zh-Hant-HK`、`AGENT_HUD_LOCALE=auto` + `LANG=ja_JP.UTF-8`、`AGENT_HUD_LOCALE=auto` + 全局 `locale=ko` + `LANG=ja_JP.UTF-8`、`AGENT_HUD_LOCALE=auto` + 无 POSIX 变量 + `AGENT_HUD_SYSTEM_LOCALE=zh-CN`
- **WHEN** 递归遍历全部公开命令与子命令执行 `--help`，并在 `InspectService`、`RenderService`（正常渲染 / 预热 `RenderFallback` / 冷启动无盘 `RenderFallback` / 经 `SetTestAfterCollectHook` 触发配置重载）下验证语言裁决
- **THEN** `--help` 退出码均为 `0`，所有分组标题、命令说明、`-h` 帮助说明及每条可见本地与继承 flag 说明（含 `--verbose` 与 `-h, --help`）均完整呈现且匹配预期目标语言，无未翻译原始 i18n key，非英文下无残留 Cobra 默认英文样板；`AGENT_HUD_LOCALE=auto` + 全局 `locale=ko` + `LANG=ja_JP.UTF-8` 在 CLI、Inspect、正常 Render、预热 `RenderFallback` 与配置重载路径均稳定裁决为 `ko`（冷启动无盘 `RenderFallback` 零磁盘读取并正确穿透 `"auto"` 落入 POSIX 环境变量）

#### Scenario: 隔离单测环境不泄漏宿主机系统语言且 inspect 不读取调用方 CWD
- **GIVEN** 单测传入不含任何语言环境变量的空 `env`（含 `PWD` 指向含 `ja` 配置的工作区），`inspect` 针对 `NoWorkspace` 会话运行
- **WHEN** 执行 `agent-hud --help` 与 `agent-hud inspect --plain`
- **THEN** 均稳定回退为 `en` 不受测试机 OS 语言影响，且 `ConfigStore.LoadEffective` 在该路径下从未以非空 `cwd` 被调用

### Requirement: 统一双流 CLI 人类可读呈现器（现代简洁 + 正向安全折叠白名单 + 独立流无色降级）
所有非 TUI、非 `--json` 生命周期与诊断命令（`update`、`doctor`、`doctor --fix`、`path`、`init`、`wire`、`unwire`、`sync`、`uninstall`、`config inspect|apply|themes|undo|reset`）SHALL 通过接收独立 `stdout`/`stderr` 的统一 CLI Presenter 输出人类可读文本：按目标 writer 独立判定 TTY 与 `NO_COLOR != ""` / `TERM=dumb`（非 TTY 或禁用色彩时该流零 `\x1b[` 转义序列，不干扰 `render`/`preview`/`config preview`）；严格按正向安全折叠白名单仅折叠确认良性无动作项（未知原因、配置不可读、第三方保护、语义不明 `daemon.recycle`、状态接管或人工介入均默认展开），透传服务层既有退出码（绝不按 `Action` 反推），并支持全局 `--verbose` 展开明细；全部输出（含错误与 `stderr` 告警）继续执行凭据与敏感路径脱敏。

#### Scenario: update 人类输出展示真实版本迁移、正向过滤折叠、服务层真值保真与既有退出码契约
- **GIVEN** 模拟与真实 `UpdateReport` 覆盖：(a) macOS 下 `2.1.0 → 2.2.0` 含良性 `windows.old_cleanup: skipped`、`path.symlink: skipped (up_to_date)`、`daemon.recycle: skipped (not_running)` 与其余良性 skipped 项；(b) 非良性或语义不明跳过项（`unreadable_settings`、`foreign_statusline`、独立 Agy Skill 目录经真实 `EnsureManagedSkillForUpdate` 判出的 `foreign_preserved`、`superseded`、`daemon.recycle: skipped (newer_daemon_running)`、`daemon.recycle: skipped (skipped)`）；(c) `ShutdownIfOutdated` 遇权限拒绝/超时/取消上下文/活跃锁返回 `Action="failed"` 且 `UpdateService.runPostApply` 映射为 `daemon.recycle: failed` 并保留脱敏诊断；(d) `PreviousVersion == ""` 或同版报告防御性展示、`up_to_date`、`update_available`、`skipped`（`offline`）、`post_applied`；(e) 二进制已提交但单个 post-apply 动作失败（含 daemon 失败，exit `0`）或子进程 `--post-apply` 因 daemon `uninstall_in_progress` 失败触发 `post_apply.exec` 失败（外层仍 exit `0`）；(f) 前台 Stage 1/2 失败或直接内部 `--post-apply` 遇 daemon `Reason="uninstall_in_progress"` 卸载冲突（exit `1` 伴脱敏 `stderr`），以及后台 `--background` Stage 1/2 遇 `uninstall_in_progress`（保留既定 exit `0` 例外）
- **WHEN** 分别以默认模式与 `--verbose` 执行 `agent-hud update`
- **THEN** (a) 默认模式展示 `v2.1.0 → v2.2.0` 与单行折叠摘要（计数 `6`，不含 `windows.old_cleanup`/`action=updated`/`skipped (skipped)`），`--verbose` 展开 6 项明细；(b)–(c) 非良性、独立第三方 Skill `foreign_preserved`、真实 daemon 拨号失败及语义不明跳过项在默认模式下均显式展示不被折叠（且对 `skipped`/`skipped` 去复读）；(d)–(f) 严格透传服务层退出码、告警层次与脱敏输出

#### Scenario: doctor、生命周期与配置命令按正向折叠白名单渲染并保持独立流无色降级与完整脱敏
- **GIVEN** (a) `doctor` 含非阻塞更新/Daemon 告警、宿主 `Inspect` 报错（`Detected=false` 但含错误消息）、独立 Agy Skill 目录 `Detected=false, SkillStatus="foreign_preserved"` 与正常未检测宿主；(b) `doctor --fix` 经真实 `RepairService` 产出 `daemon.recycle`（分别覆盖真实消息 `"removed stale daemon socket"`、`"gracefully shut down daemon ... via IPC"`、`"terminated OS-verified legacy daemon ..."`、未知 `fixed` 中性降级及 `skipped`/`failed`）、第三方保护 `skipped`（`foreign_preserved` / `protected ... (foreign)`）及 `OK=false` 且 0 项 `failed` 的异常态；(c) `init --detect` 含 `Inspect` 报错及 `SkillStatus="foreign_preserved"` 宿主、`init --apply` 含 `PathResult.OK=false`、`wire` Pi 路径含空格且 `SkillStatus="error"` 带敏感令牌、`unwire` 含 `RestoredBackup=true`、`uninstall` 含 `ManualActionRequired=true`/`PreservedPaths`、`config apply --dry-run`/`Changed=false`/`reset`；(d) `stdout`/`stderr` 分别重定向或设 `NO_COLOR=1`
- **WHEN** 执行对应命令（默认、`--verbose`、`--json` 及参数错）
- **THEN** 非阻塞告警的 `doctor` 退出 `0`；`doctor` 与 `init --detect` 的 `Inspect` 报错、`SkillStatus="foreign_preserved"` 宿主、第三方保护项、`PathResult.OK=false`、`ManualActionRequired`、`!RepairReport.OK` 均显式展示不被折叠；`daemon.recycle` 准确区分清理残留 socket、安全关闭旧进程与中性降级；`wire` 在 `stdout` 保留脱敏 Pi `Command` 路径并在 `stderr` 输出脱敏 skill 告警；`unwire` 不泄漏第三方 `RestoredCommand`；`config apply --dry-run` 标未写盘、`Changed=false` 标无变更；非 TTY writer 或 `NO_COLOR=1` 零 `\x1b[`，且所有 `--json` 契约零退化

## MODIFIED Requirements

### Requirement: Agy 本地 DB 分级模型身份匹配、缓存升版、脱敏与全链路隔离
共享 `hud.CanonicalModelFamily` 与 `layout.SanitizeExternalModelIdentifier` SHALL 保持既有行为不变（不放宽 Claude/Codex 边界）；`telemetry_eval.go`、`ReconcileContextBudget`（Agy Tier 1 与 `Evidence.ModelID`）及 `InspectService`（`reconstructStateFromEvidence` 对 Agy 禁止从 `ev.ModelID` 回填 `state.Model.ID`，`buildRawContextFromEvidence` 两处调用对 Agy 禁止把 `ev.ObservedUsed` 提升为 `HasHostUsed=true` 或透传 `ev.ObservedEstimated`）SHALL 全链路隔离原始机器 ID、展示名与 DB 分子来源；新增 Agy 专属 `hud.IsRedactedOrEscapedModelID`、`hud.CanonicalAgyModelFamily` 与 `agyMachineAndDisplayCompatible`，对任何 `redacted-model-*`/`ext-model-*` 前缀（含带 `/tail` 形式）返回 `""` 并 fail-closed，对合法干净标识循环剥离 `-YYYYMMDD` 与 Agy 思考档位后缀（`-xhigh`/`-high`/`-medium`/`-low`/`-minimal`/`-thinking`，不剥离 `-fast`/`-none`/`-flash` 或版本数字）；`agydb.Collector` SHALL 升级 `agyDBCacheSchemaVersion = 2` 并先脱敏 `DisplayName` 与 `ResponseModel` 再派生模型族与 `LastModelRedacted`；`ReconcileContextBudget` SHALL 按「离线三态 `PreEvaluatedSwitched *bool`（`CloneAgyDBTelemetry` 深拷贝）→ Tier 0 Orchestrator 主 ID 优先 → 脱敏/版本失真 fail-closed → Tier 1 强机器 ID 对比（冲突必拒）→ Tier 2 缺单侧强 ID 矛盾校验回退（丢弃与同侧强机器 ID 跨族矛盾的滞后展示名，保留省略纯数字版本段的正例）」裁决 `agyDbModelSwitched`，且离线 `InspectService` 重投影 SHALL 对 `true` 与 `false` 两种快照均写入 `PreEvaluatedSwitched`。

#### Scenario: Agy 同模型（含档位后缀、省略版本号展示名、缺失 ActiveModelID 经 Render → 快照 → 实时 Inspect 读取更新分子）不误判切换且缓存升版自动刷新
- **GIVEN** (a) Agy stdin 报 `model.id="gemini-4-neon-xhigh"`、`model.display_name="Gemini Neon (XHigh)"`、`used_percentage=93.8`，Agy 本地 DB 报 `ctxUsed=479601`、`ctxMax=512000`、`DisplayName="Gemini Neon (XHigh)"`、`ResponseModel="gemini-4-neon"`（及 `ResponseModel=""`、`model-20261229-xhigh` 与 **`ActiveModelID=""` + `ActiveModelDisplay="Gemini Neon (XHigh)"`** 四种变体）；(b) 缺失 `model.id` 会话经 Render 写入 `SessionSnapshot`（`479601/512000`）后将实时 DB 分子推进为 `491234/512000`，再由实时 `InspectService.Inspect` 读取实时 DB（含旧快照 `ev.ModelID="Gemini Neon (XHigh)"` 变体）；(c) 磁盘存在旧 `schemaVersion=1` 缓存缺少 `LastResponseModelFamily`
- **WHEN** 执行 `agydb.Collector`、`ReconcileContextBudget`、完整 `RenderService.Render`（默认 `valueFormat="both"`）与实时 `InspectService.Inspect`
- **THEN** 旧 v1 缓存自动失效重扫并写入脱敏 v2 缓存；全部变体均得 `agyDbModelSwitched=false`、`reconcileState="authoritative"`、`context.HasLimit=true`，Render 状态栏输出包含 `94%` 与 `479.6k/512k`；实时 Inspect 确认实时采集器被调用 1 次且返回更新后的 `Used=491234, Limit=512000`（证明非离线重建误过）

#### Scenario: 强机器 ID 冲突（8 场景完整矩阵）、实时 Inspect 分子来源隔离、滞后展示名跨族拒绝、@v 脱敏版本冲突、敏感串防线、非 Agy 边界与双向离线重投影均严格受控
- **GIVEN** (a) 同展示名但不同版本 ID：`ActiveModelID="gemini-5-neon-xhigh"` + `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `ResponseModel="gemini-4-neon"` + `DisplayName="Gemini Neon (XHigh)"`，在全部 8 种独立前提下测试（无 override 有/无 `hostPct`、pricing override 有/无可信分子、`AGY_CLI_AUTO_COMPACT_OVERRIDE` 有/无可信分子、`physical` 模式有/无可信分子）；(b) Render 仅提供 `used_percentage=93.8`（无 `used_tokens`）且匹配 DB 写入 `HasHostUsed=false, ObservedUsed=479601` 后，实时 Inspect 遇 DB 切为 `claude-opus-4-6`（覆盖 pricing override、Agy override、physical 模式及 `CatalogRawLimit` 漂移二次对账）；(c) 普通模型滞后展示名跨族反例：`ActiveModelID="claude-opus-4-6"` + `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `ResponseModel=""` + `DisplayName="Gemini Neon (XHigh)"`（含 `gemini-4-carbon` 与对称 DB 滞后展示名反例）；(d) `@v` 版本尾段冲突：`gemini-2.5-pro@v1.2` vs `gemini-2.5-pro@v2.0`；(e) `IsOrchestrator=true` 且活跃 ID 切为 `"claude-opus-4-6"` 而展示名滞留 `"Orchestrator"`；(f) DB 含敏感串 `"sk-secret123456"`；(g) Claude 完整配置查找链与 Codex `InspectService` 面对 `custom-model` vs `custom-model-fast`；(h) 离线 `InspectService` 对普通模型 `AgyDBModelSwitched=false`（含已知物理窗口）与 `AgyDBModelSwitched=true` 两种快照执行 `autoCompact ↔ physical` 重投影
- **WHEN** 执行对应采集、对账、渲染与重投影
- **THEN** (a)、(c)、(d)、(e) 均判 `agyDbModelSwitched=true` 并严格符合现行状态机 8 场景矩阵；(b) 实时 Inspect 在两轮对账下均严格输出 `stdin_pct_only`（pricing/Agy override）与 `degraded`（physical），绝不把 `479601` 伪装为可信宿主分子；(f) 落盘缓存零含敏感串且 fail-closed；(g) Claude 与 Codex 行为零放宽；(h) 离线重投影对 `false` 快照在 `autoCompact` 下保 `Used=479601, Limit=512000, ReconcileState="authoritative", AgyDBModelSwitched=false`、切 `physical` 切至对应物理窗口（`ReconcileState="physical_mode", AgyDBModelSwitched=false`）、回 `autoCompact` 恢复 `Limit=512000`，对 `true` 快照全程保留 `AgyDBAvailable=true, AgyDBModelSwitched=true`
