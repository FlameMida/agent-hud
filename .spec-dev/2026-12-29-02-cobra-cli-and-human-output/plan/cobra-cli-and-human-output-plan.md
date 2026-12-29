# Cobra CLI 命令治理、人类可读输出与 Agy 上下文模型匹配修复 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：修复 Agy 本地 DB 同模型家族误判以恢复上下文分数默认展示，并引入零 `init()` Cobra 命令树与统一多语言 CLI Presenter 治理命令结构、5 语言系统自动识别帮助与人类可读输出。

**Spec**：`.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/cobra-cli-and-human-output-design.md`（架构决策：`.spec-dev/adr/0015-cobra-cli-fast-path-and-unified-presenter.md`）

**非目标与全局约束**：
- 不更改任何既有命令名、子命令名、`--json` JSON Schema 字段或退出码语义（`0`/`1`/`2`/`3`）；不改动 TUI（`setup`/`config` Studio/`inspect` 弹窗）布局与非 TTY 退出码 `2` 契约；不引入 `spf13/viper`。
- 依赖：`github.com/spf13/cobra v1.10.2`（直接依赖 `github.com/spf13/pflag v1.1.0`），全仓保持 `CGO_ENABLED=0` 静态单二进制。
- 架构边界：`internal/` 下严禁 `func init()`（`TestASTArchitectureBoundaries` 守护）；`cmd/agent-hud/main.go` 仅调用 `cli.Run`（`TestMainRoutesThroughPackageLevelRun`）；`cli.Run` 对 `render`（兼容单横杠 `-host`、恒返回 `0`）、`hook`（100ms 预算、恒返回 `0`）、`-v`/`--version` 保持极速直通，对 `daemon`/`mcp` 维持 `newFastRenderRunner` 路由（`TestRunDispatchesHotPathToFastRunner`）。
- 5 语言词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 键一致；单元测试传入空 `env` 时绝不泄漏宿主机系统语言。

**架构与关键取舍**：
- Agy 上下文修复独立于 CLI 改造，先作为 T01 交付真实端到端修复（`domain/hud` + `agydb`）。
- CLI 改造按「语言探测与 5 语词典（T02）→ 显式构造 Cobra 命令树与热路径直通（T03）→ 统一 CLI Presenter 与 `update`（T04）→ `doctor`（T05）& 其余生命周期/配置命令（T06）」分层推进，详见 spec「关键决策」与 ADR-0015。

**界面定稿**：`.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/assets/final-cli-v1.html`（SHA-256 `6747d4905c1b35d868908c1f62159e5e6e30037b4ac2a76642c26c965bc2b96e`）；界面约定摘要、组件映射表与还原要点见 `.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/assets/final-cli-v1-mapping.md`。

**测试命令**：
- 单个测试：`CGO_ENABLED=0 go test -race -count=1 -v <pkg> -run <TestName>`
- 快检：`CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
- 受影响范围：`CGO_ENABLED=0 go test -race -count=1 ./cmd/agent-hud ./internal/domain/hud ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/i18n ./internal/adapter/inbound/cli ./internal/app`
- 全量：`CGO_ENABLED=0 go test -race -shuffle=on -count=1 ./...`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 修复 Agy 本地 DB 同模型家族匹配 | — | — | `hud.CanonicalModelFamily(raw string) string`、`hud.AgyDBTelemetry.LastResponseModelFamily`、候选族交集校验 |
| T02 扩展系统语言自动探测与 5 语言 CLI 词典 | — | — | `i18n.EmbedTranslator.ResolveLocale(configured string, env map[string]string) string`（含 `LANGUAGE`/`AGENT_HUD_SYSTEM_LOCALE`）、`detectOSLocale() string`、全量 `cli.*` 5 语键 |
| T03 引入 Cobra v1.10.2 命令树、热路径直通与补全 | T02 | `port.Translator.ResolveLocale`、`cli.help.*`/`cli.flag.*`/`cli.err.*` | `cli.Run` 热路径分派、`newRootCmd(r *Runner, env map[string]string, locale string, stdout, stderr io.Writer) *cobra.Command`、持久 `--verbose`、`completion` |
| T04 构建统一 CLI Presenter 与 `update` 人类输出 | T02, T03 | `newRootCmd`、`--verbose`、`cli.out.update.*` | `cliPresenter`（`newCLIPresenter(tr, locale, env, out, verbose)`）与 `renderUpdateReport(rep port.UpdateReport, err error)` |
| T05 接入 `doctor` 与 `doctor --fix` 人类输出 | T04 | `cliPresenter`、`cli.out.doctor.*` | `renderDoctorReport(rep port.DoctorReport)`、`renderRepairReport(rep port.RepairReport)` |
| T06 接入生命周期与配置子命令人类输出 | T04 | `cliPresenter`、`cli.out.{path,init,wire,sync,uninstall,config}.*` | 全部剩余非 TUI 命令人类输出渲染与全链路 5 语/`NO_COLOR` 集成验证 |

---

### 任务 1：修复 Agy 本地 DB 同模型家族匹配（恢复默认上下文长度分数）

**交付与验证**：修复 Agy 同模型因 `model.id` 含尾部思考档位后缀（如 `gemini-4-neon-xhigh`）而 DB 展示名省略版本号（`Gemini Neon (XHigh)`）被误判 `agyDbModelSwitched=true` 的缺陷，恢复 `authoritative` 状态与状态栏 `used/limit` 分数展示，同时保持真实跨模型切换与切出 Orchestrator 降级为 `stdin_pct_only`。对应 spec `MODIFIED Requirements / Agy 本地 DB 模型家族匹配` 全部 2 个 Scenario。

**文件**：
- 修改：`internal/domain/hud/context_budget.go`（`CanonicalModelFamily`、`AgyDBTelemetry`、`ReconcileContextBudget`）
- 修改：`internal/adapter/outbound/collector/agydb/collector.go`（`Collect` / 模型家族填充）
- 测试：`internal/domain/hud/context_budget_test.go`、`internal/app/agydb_integration_test.go`

**接口**：
- 消费：无
- 产出：
  - `hud.CanonicalModelFamily(raw string) string`（新增剥离尾部思考/速度档位后缀：`-xhigh`/`-high`/`-medium`/`-low`/`-minimal`/`-none`/`-thinking`/`-fast`）
  - `hud.AgyDBTelemetry.LastResponseModelFamily string`（由 `agydb.Collector` 独立依据 `latest.ResponseModel` 填充，与 `LastModelFamily` 共同参与匹配）

- [ ] **步骤 1：写失败测试**

  1. 在 `internal/domain/hud/context_budget_test.go` 新增测试 `TestAgySameModelEffortSuffixAndDisplayNameNoFalseSwitch`（对应 Scenario「Agy 同模型含思考档位后缀与省略版本号展示名时不误判切换」）：
     - 构造 `ContextReconcileInput{HostID: "agy", BudgetMode: "autoCompact", ActiveModelID: "gemini-4-neon-xhigh", ActiveModelDisplay: "Gemini Neon (XHigh)", Current: MetricRatio{Used: 464404, HasHostUsed: true, HostUsedPct: 93.8, HasHostUsedPct: true}, PhysicalLimit: 1048576, PhysicalLimitSource: "host", AgyLocalDbEnabled: true, AgyDB: &AgyDBTelemetry{Available: true, UsableGenCount: 199, CtxUsed: 479601, CtxMax: 512000, ProviderInputTokens: 463705, LastModelName: "Gemini Neon (XHigh)", LastModelFamily: "gemini-neon", LastResponseModelFamily: "gemini-4-neon"}}`（并测 `LastResponseModelFamily: ""` 仅含 `DisplayName` 变体，以及仅提供 `ActiveModelID: "gemini-4-neon-xhigh"` + `LastResponseModelFamily: "gemini-4-neon"` 变体）。
     - 断言 `d.Evidence.Hints.AgyDBModelSwitched == false`、`d.ReconcileState == "authoritative"`、`m.HasLimit == true`、`m.Limit == 512000`、`m.Used == 479601`。
  2. 在 `internal/domain/hud/context_budget_test.go` 新增测试 `TestAgyRealModelSwitchStillDegradesToStdinPctOnly`（对应 Scenario「Agy 真实切换至不同模型族或切出 Orchestrator 仍诚实降级」）：
     - 活跃模型 `ActiveModelID: "claude-opus-4-6"`, `ActiveModelDisplay: "Claude Opus 4.6"`，DB 为 `LastModelFamily: "gemini-neon"`, `LastResponseModelFamily: "gemini-4-neon"`（及 `IsOrchestrator: true` 变体）。
     - 断言 `d.Evidence.Hints.AgyDBModelSwitched == true`、`d.ReconcileState == "stdin_pct_only"`、`m.HasLimit == false`、`m.UsedUnknown == true`。
  3. 在 `internal/app/agydb_integration_test.go` 新增端到端渲染测试 `TestAgyRenderShowsContextFractionForEffortTaggedModel`：stdin 传入 `model: {"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"}`，DB 生成记录 `DisplayName="Gemini Neon (XHigh)"`、`ResponseModel="gemini-4-neon"`、`CtxUsed=479601`、`CtxMax=512000`，调用 `RenderService.Render` 断言最终 ANSI 状态栏包含 `94%` 与 `479.6k/512k`。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/domain/hud -run "TestAgySameModelEffortSuffixAndDisplayNameNoFalseSwitch|TestAgyRealModelSwitchStillDegradesToStdinPctOnly"`
  预期：新增字段编译补齐后，断言 `AgyDBModelSwitched == false` 失败（实际返回 `true`、`reconcileState="stdin_pct_only"`、`HasLimit=false`）。

- [ ] **步骤 3：最小实现**

  1. 在 `internal/domain/hud/context_budget.go`：
     - `AgyDBTelemetry` 新增 `LastResponseModelFamily string`。
     - `CanonicalModelFamily` 在剥离 `-YYYYMMDD` 后循环剥离尾部 `-xhigh`、`-high`、`-medium`、`-low`、`-minimal`、`-none`、`-thinking`、`-fast`（仅当剥离后主体非空时生效）。
     - `ReconcileContextBudget` 的 Agy DB 匹配处，分别收集活跃候选集（`CanonicalModelFamily(modelID)` 与 `CanonicalModelFamily(in.ActiveModelDisplay)`）与 DB 候选集（`in.AgyDB.LastModelFamily`、`CanonicalModelFamily(in.AgyDB.LastModelName)`、`in.AgyDB.LastResponseModelFamily`）：Orchestrator 分支检查活跃候选集是否含 `"orchestrator"`；非 Orchestrator 分支当两集合均非空且无交集时才置 `agyDBSwitched = true`。
  2. 在 `internal/adapter/outbound/collector/agydb/collector.go`：
     - 填充 `tel.LastModelName` 与 `tel.LastModelFamily` 保持现状的同时，若 `strings.TrimSpace(latest.ResponseModel) != ""`，同步填充 `tel.LastResponseModelFamily = hud.CanonicalModelFamily(latest.ResponseModel)`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/domain/hud -run "TestAgySameModelEffortSuffixAndDisplayNameNoFalseSwitch|TestAgyRealModelSwitchStillDegradesToStdinPctOnly|TestContextBudget" && CGO_ENABLED=0 go test -race -count=1 -v ./internal/app -run TestAgyRenderShowsContextFractionForEffortTaggedModel && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：提交**

  `git commit -m "fix(T01): match Agy DB model family across effort suffixes and display names"`

红转绿记录：

---

### 任务 2：扩展系统语言自动探测与 5 语言 CLI 帮助/输出词典

**交付与验证**：支持 `LANGUAGE` 冒号列表与进程入口非热路径 OS 系统语言兜底（`AGENT_HUD_SYSTEM_LOCALE`），在不污染隔离单测的前提下实现首次启用自动识别系统语言；在 5 份内置词库（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）补齐全部 CLI 帮助（命令说明、分组名、帮助模板、公开 flag 说明）、错误提示与人类输出词条并确保 100% 键一致。对应 spec `ADDED Requirements / 首次启用按系统语言自动识别全量 5 语言 CLI 文本` 的 2 个 Scenario（词典与解析层）。

**文件**：
- 创建：`cmd/agent-hud/locale_windows.go`、`cmd/agent-hud/locale_darwin.go`、`cmd/agent-hud/locale_other.go`
- 修改：`cmd/agent-hud/main.go`（非热路径且 POSIX 语言变量全空时调用 `detectOSLocale()` 写入 `env["AGENT_HUD_SYSTEM_LOCALE"]`）
- 修改：`internal/adapter/outbound/i18n/translator.go`（`ResolveLocale` 新增 `LANGUAGE` 解析与 `AGENT_HUD_SYSTEM_LOCALE` 兜底）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（补齐 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 全量 5 语键）
- 测试：`internal/adapter/outbound/i18n/translator_test.go`、`cmd/agent-hud/main_test.go`

**接口**：
- 消费：无
- 产出：
  - `i18n.EmbedTranslator.ResolveLocale(configured string, env map[string]string) string`：当 `configured` 为空或 `"auto"` 时按 `AGENT_HUD_LOCALE` → `LC_ALL` → `LC_MESSAGES` → `LANG` → `LANGUAGE`（冒号分隔首个合法非 C/POSIX 项）→ `AGENT_HUD_SYSTEM_LOCALE` → `"en"` 解析。
  - `cmd/agent-hud` 包内 `detectOSLocale() string` 与 `shouldProbeOSLocale(args []string, env map[string]string) bool`（对 `render`/`hook`/`daemon`/`mcp` 恒返回 `false`；对已有 `AGENT_HUD_LOCALE`/`LC_ALL`/`LC_MESSAGES`/`LANG`/`LANGUAGE` 恒返回 `false`）。
  - 5 套词库完整 `cli.*` 命名空间键集合（`cli.help.root.*`、`cli.help.group.*`、`cli.help.tpl.*`、`cli.help.cmd.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*`）。

- [ ] **步骤 1：写失败测试**

  1. 在 `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestResolveLocaleLanguageListSystemFallbackAndIsolation`：
     - `LANGUAGE="zh_TW:zh_CN:en"` → `"zh-TW"`；`LANGUAGE=":C:ja_JP.UTF-8:en"` → `"ja"`；
     - 仅有 `AGENT_HUD_SYSTEM_LOCALE="zh-CN"` → `"zh-CN"`；
     - `LANG="ja_JP.UTF-8"` 与 `AGENT_HUD_SYSTEM_LOCALE="zh-CN"` 同时存在 → `"ja"`（POSIX 优先于 OS 兜底）；
     - 空 `env` → 恒返回 `"en"`（验证单测隔离不读宿主机 OS）；
     - 显式 `configured="ko"` 优先于 `LANG="zh_CN.UTF-8"`。
  2. 在 `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestFiveLanguageCLICatalogKeyParityAndNonEmpty`：验证 5 份 `locales/*.json` 均包含所有必需 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 键且非空，并保持 5 语 100% 键一致。
  3. 在 `cmd/agent-hud/main_test.go` 新增 `TestShouldProbeOSLocaleSkipsHotPathAndExplicitEnv`：断言 `render`/`hook`/`daemon`/`mcp` 返回 `false`，含 `LANG`/`LC_ALL`/`LANGUAGE`/`AGENT_HUD_LOCALE` 返回 `false`，`["--help"]` + 空 env 返回 `true`。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/outbound/i18n -run "TestResolveLocaleLanguageListSystemFallbackAndIsolation|TestFiveLanguageCLICatalogKeyParityAndNonEmpty"`
  预期：`LANGUAGE` 与 `AGENT_HUD_SYSTEM_LOCALE` 返回 `"en"` 断言失败，且 `cli.*` 键缺失报错。

- [ ] **步骤 3：最小实现**

  1. 在 `internal/adapter/outbound/i18n/translator.go` 扩展 `ResolveLocale`：在 `LANG` 之后解析 `LANGUAGE`（按 `:` 切分，跳过空与 `C`/`POSIX`，取首个有效 `canonicalizeTag`），最后检查 `AGENT_HUD_SYSTEM_LOCALE`。
  2. 新建 `cmd/agent-hud/locale_windows.go`（通过 `golang.org/x/sys/windows` `NewLazySystemDLL("kernel32.dll").NewProc("GetUserDefaultLocaleName")` 无子进程读取）、`cmd/agent-hud/locale_darwin.go`（150ms 超时 `defaults read -g AppleLanguages` 取首个首选语言，失败静默返回 `""`）、`cmd/agent-hud/locale_other.go`（返回 `""`），并在 `cmd/agent-hud/main.go` 经 `shouldProbeOSLocale(os.Args[1:], env)` 门控后按需注入 `env["AGENT_HUD_SYSTEM_LOCALE"]`。
  3. 在 5 份 `internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json` 完整补充全部 `cli.*` 键（涵盖所有公开命令短/长描述、分组名、帮助模板标签、全部公开 flag 说明、参数错误提示、以及 `update`/`doctor`/`path`/`init`/`wire`/`unwire`/`sync`/`uninstall`/`config` 人类输出模板）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/outbound/i18n ./cmd/agent-hud && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，5 语键完全一致，零 `init()` 违规，`TestMainRoutesThroughPackageLevelRun` 通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T02): add OS locale fallback and 5-language CLI help/output catalogs"`

红转绿记录：

---

### 任务 3：引入 Cobra v1.10.2 命令树、热路径直通、分组帮助、隐藏项与补全

**交付与验证**：引入 `github.com/spf13/cobra v1.10.2`，以零 `init()` 显式构造方式搭建完整分组命令树（`core`/`lifecycle`/附加命令），在 `cli.Run` 顶层保住 `render`/`hook`/`-v`/`--version` 极速直通及 `daemon`/`mcp` 的 `newFastRenderRunner` AST 守卫，隐藏内部命令与内部 flag，提供全量 5 语言分组 `--help` 与 `completion`，并通过 `SilenceUsage`+`SilenceErrors` 统一守护人类简洁错误提示和 `--json` 单行错误信封契约。对应 spec `ADDED Requirements / 分组帮助、隐藏内部项与 Shell 自动补全` 全部 2 个 Scenario 与 `首次启用按系统语言自动识别全量 5 语言 CLI 文本` CLI 端到端 Scenario。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 1（`1. 帮助与分组 (--help)`：`help_root`、`help_update`、`help_config`、`help_err`）；对应组件映射表行 1（入口快慢分流）、行 2（Cobra 命令树、分组、隐藏项与本地化 Help）与行 5（`--json` 统一错误信封拦截）；还原要点：TTY 下分组标题 `#7aa2f7`、命令名 `#7dcfff`、次要提示 `#7982a9`，非 TTY/`NO_COLOR` 零 ANSI；0 参数与 `--help` 均退 `0`；参数错不刷满屏 usage，人类模式给本地化错误 + `--help` 提示，`--json` 模式 stderr 为空且 stdout 单行 JSON。

**文件**：
- 修改：`go.mod`、`go.sum`（添加 `github.com/spf13/cobra v1.10.2`）
- 创建：`internal/adapter/inbound/cli/cobra_root.go`、`internal/adapter/inbound/cli/cobra_help.go`、`internal/adapter/inbound/cli/cobra_commands.go`
- 修改：`internal/adapter/inbound/cli/root.go`（保留 DI 装配与热路径分派，将 `Runner.Run` 切至 `executeCobra` 并精简旧手写路由）、`internal/adapter/inbound/cli/{update,init,uninstall,path,sync,config_lifecycle}_cmd.go`（适配 Cobra 子命令/选项结构，保持 `--json` 与全部退出码逻辑不变）
- 测试：`internal/adapter/inbound/cli/cobra_cli_test.go`（新建，覆盖全部 Cobra/Help/Locale/Hidden/Completion/ErrorEnvelope 场景）

**接口**：
- 消费：T02 的 `port.Translator.ResolveLocale`、`cli.help.*`、`cli.flag.*`、`cli.err.*`
- 产出：
  - `cli.Run(ctx, args, stdin, stdout, stderr, env) int`（签名不变，保持 AST 守卫）
  - `(r *Runner) Run(ctx, args, stdin, stdout, stderr, env) int`（签名不变，内部路由至 Cobra）
  - `newRootCmd(r *Runner, ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, env map[string]string, locale string, verbose *bool, exitCode *int) *cobra.Command`
  - 根持久布尔参数 `--verbose`（`verbose *bool` 传入各子命令 handler，不占用 `-v`）

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/cobra_cli_test.go` 编写以下测试：
  1. `TestCobraRootHelpGroupsAndHiddenItems`（对应 Scenario「无参或 --help 输出分组帮助且隐藏内部命令与内部 flag」）：
     - 运行 `[]string{}`、`[]string{"--help"}`、`[]string{"help"}` 均返回 `exit 0`、输出到 stdout、含分组标题与全部公开命令（`setup`/`config`/`inspect`/`preview`/`doctor`/`update`/`init`/`wire`/`unwire`/`path`/`sync`/`uninstall`/`version`/`completion`/`help`）、不含 `render`/`hook`/`daemon`/`mcp`；
     - 运行 `[]string{"update", "--help"}` 返回 `exit 0`、不含 `--post-apply`/`--expected-sha256`/`--expected-version`/`--from-version`/`--background`；
     - 运行 `[]string{"config", "--help"}` 返回 `exit 0`、包含全部 10 个子命令（`inspect`/`apply`/`themes`/`preview`/`get`/`set`/`unset`/`undo`/`reset`/`schema`）。
  2. `TestCobraShellCompletionScripts`（对应 Scenario「生成 Shell 自动补全脚本」）：
     - 运行 `completion bash`/`zsh`/`fish`/`powershell` 均返回 `exit 0` 且 stdout 非空并包含对应 shell 补全特征。
  3. `TestCobraHelpAutoDetectsSystemLocaleAndIsolatesEmptyEnv`（对应 Scenario「首次无配置文件按系统语言展示中文帮助与结果」与「隔离单测环境不泄漏宿主机系统语言」）：
     - 无配置文件时分别传 `LANG=zh_CN.UTF-8`、`LANGUAGE=zh_CN:en`、`AGENT_HUD_SYSTEM_LOCALE=zh-CN`，运行 `--help` 与 `update --help`，断言输出含中文分组/命令/flag 说明且不含 `cli.help.`/`cli.flag.` 原始 key；
     - 传空 `env` 运行 `--help`，断言输出为英文（`"Core Commands"`）不泄漏测试机系统语言；
     - 设 `AGENT_HUD_LOCALE=ja` 覆盖配置文件中的 `zh-CN`，断言输出日文。
  4. `TestCobraRootShortcutsAndErrorEnvelopes`：
     - `-v`/`--version`/`version` 均输出 `agent-hud <Version>\n` 并退 `0`；
     - `-p --sessions --json` 正常转发至 `inspect`；
     - `update --bogus` 退 `2`、stderr 含简洁错误与 `--help` 提示、stdout 为空；
     - `update --bogus --json` 退 `2`、stderr 为空、stdout 为单行 `{"ok":false,"errorCode":"invalid_args",...}`；
     - 非 TTY 下执行 `agent-hud --help` 输出不含 `\x1b[`。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestCobra"`
  预期：当前 `root.go` 对 `--help` 返回 `exit 2 ("unknown command: --help")`，对 `completion` 返回 `exit 2`，断言明确失败。

- [ ] **步骤 3：最小实现**

  1. 执行 `go get github.com/spf13/cobra@v1.10.2 && go mod tidy`。
  2. 实现 `internal/adapter/inbound/cli/cobra_root.go` 与 `cobra_help.go`：
     - `resolveCLILocale(cwd string, env map[string]string) string` 按 `AGENT_HUD_LOCALE` > 配置文件非 `"auto"` `locale` > `ResolveLocale("auto", env)` 顺序只读解析（无配置文件或损坏时安全回退 `"auto"`，零写盘零锁）。
     - `newRootCmd` 创建根命令并设 `SilenceUsage: true`、`SilenceErrors: true`、`DisableFlagParsing: false`，注册 `AddGroup`（`core`、`lifecycle`）、持久化 `--verbose`、本地 `-p`/`--popup`（转发 `inspect`）与 `-v`/`--version`，设置本地化 Usage/Help 模板（TTY 下用 `lipgloss` 着色，非 TTY/`NO_COLOR` 纯文本）；自定义 `help` 与 `completion` 子命令并本地化其 `Short` 描述。
     - 统一错误拦截器在 `cmd.Execute()` 返错时，若 `hasJSONFlag(args)` 则向 stdout 输出单行 `writeJSONError(stdout, "invalid_args", err.Error())` 且不写 stderr；否则向 stderr 输出本地化简洁错误与 `agent-hud <cmd> --help` 引导，返回退出码 `2`。
  3. 实现 `internal/adapter/inbound/cli/cobra_commands.go` 并适配各 `*_cmd.go`：
     - `cli.Run` 顶层保留 `case "--version", "-v", "version":`、`case "render":`、`case "hook":`、`case "daemon":`、`case "mcp":`（满足 `TestRunDispatchesHotPathToFastRunner` 与 `render` 单横杠 `-host` 兼容，且当 `daemon`/`mcp` 携带 `--help`/`-h` 时可安全走轻量化 help 输出）。
     - 在 Cobra 树中为全部公开命令（`setup`、`config` 含 10 个子命令、`inspect`、`preview`、`doctor`、`update`、`init`、`wire`、`unwire`、`path` 含 3 个子命令、`sync`、`uninstall`、`version`、`completion`、`help`）绑定精确 `pflag` 定义、5 语言描述与 `Args` 校验；将 `render`/`hook`/`daemon`/`mcp` 挂为 `Hidden: true`，将 `update` 内部 flag 与 `sync --background` 标记 `MarkHidden`；保留 `config` 交互模式（无子命令 + `--project`/`--wizard`/`--no-modify-path`）与子命令并存，确保全部既有 25+ CLI 单测文件 100% 兼容。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/inbound/cli ./cmd/agent-hud && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：新增 `TestCobra*` 与全部既有 CLI 单测、AST 架构守卫、热路径守卫全绿。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，依次在终端执行并对照定稿 `final-cli-v1.html` 页签 1 核验结构、分组、文案与无色降级：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check --help` 与 `LANG=en_US.UTF-8 /tmp/agent-hud-check --help`
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check update --help` 与 `/tmp/agent-hud-check config --help`
  - `NO_COLOR=1 /tmp/agent-hud-check --help`（确认零 `\x1b[`）与 `/tmp/agent-hud-check update --bogus` / `--bogus --json`
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T03): adopt zero-init Cobra command tree with grouped 5-locale help and completion"`

红转绿记录：

---

### 任务 4：构建统一 CLI Presenter 与 `update` 人类可读输出

**交付与验证**：创建复用 `lipgloss/v2` 与 `tui/theme.go` Tokyo Night 色盘的统一 `cliPresenter`（自动感知 TTY/`NO_COLOR`/`TERM=dumb`、按 `uniseg` 东亚宽对齐、统一脱敏），并将 `agent-hud update` 非 `--json` 输出迁移至该 Presenter，彻底修复 `current=2.2.0 latest=2.2.0`、`windows.old_cleanup` 跨平台泄露、`daemon.recycle: skipped (skipped)` 复读与刷屏问题。对应 spec `ADDED Requirements / 统一 CLI 人类可读呈现器` 的 `update` 两个核心 Scenario。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 2（`2. update 全状态`：`upd_ok`、`upd_verbose`、`upd_variants`、`upd_fail`）；对应组件映射表行 3（统一 CLI 人类可读呈现器）；还原要点：TTY 下语义符号 `✓`/`!`/`✗`/`↑`/`–`/`·` 配 Tokyo Night 语义色，非 TTY/`NO_COLOR` 零 `\x1b[`；展示 `vPrev → vCur`（同版重装显式说明）；非 Windows 过滤 skipped 的 `windows.old_cleanup`；`Message == Status` 去复读；默认折叠 skipped 项为单行提示、`--verbose` 展开明细。

**文件**：
- 创建：`internal/adapter/inbound/cli/presenter.go`、`internal/adapter/inbound/cli/presenter_update.go`
- 修改：`internal/adapter/inbound/cli/update_cmd.go`（用 `cliPresenter.RenderUpdate` 替代旧 logfmt 输出，接入 `--verbose` 与 `runtime.GOOS` 过滤，可注入 `goos` 方便跨平台单测）
- 测试：`internal/adapter/inbound/cli/presenter_update_test.go`（新建）

**接口**：
- 消费：T02 的 `cli.out.update.*` 5 语词条，T03 的 `verbose` 全局参数与 `stdout`/`stderr` 注入
- 产出：
  - `type cliPresenter struct` 与 `newCLIPresenter(tr port.Translator, locale string, env map[string]string, out io.Writer, isTTY bool, verbose bool) *cliPresenter`
  - 公共样式与排版方法：`styleOK/Warn/Crit/Accent/Cyan/Muted/Bold/Badge`、`heading(title, badge)`、`section(title)`、`row(icon, label, detail)`、`hint(text)`、`collapsedNote(text)`、`padVisible(s string, width int) string`
  - `(p *cliPresenter) RenderUpdate(rep port.UpdateReport, goos string)`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/presenter_update_test.go` 编写以下测试：
  1. `TestUpdateHumanOutputVersionTransitionOSFilterDedupAndVerbose`（对应 Scenario「update 人类输出展示真实版本迁移、过滤非当前 OS 项且不复读跳过原因」）：
     - 注入模拟 `port.UpdateUseCase` 返回 `Action="updated"`, `PreviousVersion="2.1.0"`, `CurrentVersion="2.2.0"`, `LatestVersion="2.2.0"`, `PostApplyActions=[windows.old_cleanup:skipped, path.symlink:skipped, pi.package:skipped(not_installed), host.claude.skill:skipped(missing), host.agy.skill:skipped(missing), host.codex.skill:skipped(missing), daemon.recycle:skipped(skipped)]`；
     - 在中文与英文下分别运行 `agent-hud update`（默认）与 `agent-hud update --verbose`：
       - 默认模式断言包含 `v2.1.0` 与 `v2.2.0`、包含折叠跳过摘要（计数 `6` 而非 `7`，因 macOS/Linux 过滤了 `windows.old_cleanup`）与 `--verbose` 提示，不包含 `action=updated`、`windows.old_cleanup`、`skipped (skipped)`；
       - `--verbose` 模式断言展开 6 项本地化可读名称且不含 `skipped (skipped)` 复读、不含 `windows.old_cleanup`；
     - 测试同版重装（`Action="updated"`, `PreviousVersion="2.2.0"`, `CurrentVersion="2.2.0"`）显示重装文案而非 `v2.2.0 → v2.2.0`；
     - 测试 `up_to_date`、`update_available`（`--check`）、`skipped`（`offline`）、部分 post-apply `failed` 警告及 `failed` 错误脱敏输出。
  2. `TestUpdatePresenterNoColorAndNonTTYZeroANSI`（对应 Scenario「非 TTY 与 NO_COLOR 下零 ANSI 转义且 --json 契约零退化」）：
     - TTY=true 且无 `NO_COLOR` 时包含 ANSI 样式；TTY=false 或 `NO_COLOR=1` 或 `TERM=dumb` 时输出严格不含 `\x1b[`。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUpdateHumanOutput|TestUpdatePresenter"`
  预期：断言失败，实际仍输出旧版 `update: action=updated current=2.2.0 latest=2.2.0\n  windows.old_cleanup: skipped...`。

- [ ] **步骤 3：最小实现**

  1. 实现 `internal/adapter/inbound/cli/presenter.go`：基于 `charm.land/lipgloss/v2` 与 `rivo/uniseg` 封装 `cliPresenter`，复用 `tui/theme.go` 相同语义色值（`#9ece6a`/`#e0af68`/`#f7768e`/`#7aa2f7`/`#7dcfff`/`#7982a9`/`#e6ebf5`），在 `!isTTY || env["NO_COLOR"] != "" || strings.EqualFold(env["TERM"], "dumb")` 时强制零 ANSI 纯文本，所有外部动态文本经 `layout.RedactText`/`layout.RedactPathSensitive` 脱敏。
  2. 实现 `internal/adapter/inbound/cli/presenter_update.go` 并在 `update_cmd.go` 接入：映射每个 `PostApplyAction.ID` 到 5 语可读标签，在 `goos != "windows"` 时跳过 status=`"skipped"` 的 `windows.old_cleanup`，在 `Message == Status` 时置空冗余原因，默认仅展开 `fixed`/`failed` 项并折叠 `skipped` 项，`--verbose` 展开全明细。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUpdateHumanOutput|TestUpdatePresenter|TestCLIUpdate" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 2 检查视觉与文案：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check update --check`、`--offline`、`--check --verbose`
  - `NO_COLOR=1 /tmp/agent-hud-check update --check`（确认零 `\x1b[`）与 `--check --json`（确认 JSON 结构不变）
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T04): add unified Lip Gloss CLI presenter and redesign update human output"`

红转绿记录：

---

### 任务 5：接入 `doctor` 与 `doctor --fix` 统一 CLI Presenter

**交付与验证**：将 `agent-hud doctor` 与 `agent-hud doctor --fix` 的人类可读输出迁至 `cliPresenter`，按「运行环境 / 宿主接入」两段呈现，异常项高亮并紧跟可执行修复命令，默认折叠未检测宿主与 `doctor --fix` 无动作跳过项、`--verbose` 展开全量明细，同时完整保留 `doctor --json` / `doctor --fix --json` 契约与凭据脱敏。对应 spec `ADDED Requirements / 统一 CLI 人类可读呈现器`（`doctor` / `doctor --fix` 视图与无色降级）。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 3（`3. doctor & --fix`：`doc_warn`、`doc_fix`）；对应组件映射表行 3；还原要点：「运行环境」与「宿主接入」两段分区，版本徽标与 `✓`/`!`/`✗`/`–` 对齐，异常项下一行缩进 `→` 可执行命令，未检测宿主合并为一行提示（`--verbose` 展开全部 4 宿主）。

**文件**：
- 创建：`internal/adapter/inbound/cli/presenter_doctor.go`
- 修改：`internal/adapter/inbound/cli/cobra_commands.go`（或 `doctor_cmd.go`，将 `runDoctor` 与 `printRepairReport` 的纯文本输出替换为 `cliPresenter.RenderDoctor` / `RenderRepair`）
- 测试：`internal/adapter/inbound/cli/presenter_doctor_test.go`（新建）

**接口**：
- 消费：T04 的 `cliPresenter`、T02 的 `cli.out.doctor.*` 与既有 `doctor.*` 词条
- 产出：
  - `(p *cliPresenter) RenderDoctor(rep port.DoctorReport)`
  - `(p *cliPresenter) RenderRepair(rep port.RepairReport)`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/presenter_doctor_test.go` 编写：
  1. `TestDoctorHumanOutputSectionsFoldingAndVerbose`：
     - 注入 `DoctorReport`（含 Binary OK、UpdateAvailable v2.2.1、Daemon 版本不一致、Claude/Codex 已绑定、Agy/Pi 未检测到、含敏感 token 的警告）；
     - 默认模式下断言：分为环境与宿主两段、不含 `binary: stable=`/`host[claude]: wired=` 等旧 logfmt、Agy/Pi 折叠为未检测汇总提示（含 `--verbose` 指引）、异常项附 `agent-hud update` / `agent-hud doctor --fix` 建议、凭据已脱敏；
     - `--verbose` 模式下断言展开 Agy/Pi 及详细路径信息；
     - 非 TTY / `NO_COLOR=1` 下断言不含 `\x1b[`。
  2. `TestDoctorFixHumanOutputFoldsSkippedAndShowsFixed`：
     - 注入 `RepairReport`（1 项 `fixed`、4 项 `skipped`、0 项 `failed`），默认模式断言仅显式列出 `fixed` 项 + 1 行折叠跳过提示 + 总结行；`--verbose` 展开全部 5 项；含 `failed` 项时始终显式展示并脱敏。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestDoctorHumanOutput|TestDoctorFixHumanOutput"`
  预期：断言失败，实际仍输出旧版 `binary: stable=... exists=true` 与 `host[claude]: wired=true` 格式。

- [ ] **步骤 3：最小实现**

  实现 `internal/adapter/inbound/cli/presenter_doctor.go` 并在 `doctor` 命令处理中接入 `RenderDoctor` 与 `RenderRepair`（保留所有退出码、`--json` 输出与安全告警脱敏）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestDoctor|TestCLI.*Doctor" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 3 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check doctor`、`--verbose`、`LANG=en_US.UTF-8 /tmp/agent-hud-check doctor`
  - `NO_COLOR=1 /tmp/agent-hud-check doctor`（确认零 `\x1b[`）
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T05): render doctor and doctor --fix through unified CLI presenter"`

红转绿记录：

---

### 任务 6：接入全部生命周期与配置子命令 Presenter 并完成全链路验证

**交付与验证**：将剩余非 TUI、非 `--json` 命令（`path status|install|uninstall`、`init --detect|--apply`、`wire`、`unwire`、`sync`、`uninstall --plan|--apply`、`config inspect|apply|themes|undo|reset`）全部接入 `cliPresenter`，彻底清除残留 logfmt 输出；同时保留 `config get` / `config schema` / `preview` / `inspect` 纯机器或专属格式输出与全部 `--json` 契约。对应 spec `ADDED Requirements / 统一 CLI 人类可读呈现器` 全命令覆盖。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 4（`4. 生命周期与配置命令`：`lc_path_init`、`lc_wire_sync`、`lc_uninstall`、`lc_config`）；对应组件映射表行 3；还原要点：统一图标、简洁主行 + 次要详情缩进、未检测/跳过项默认折叠并由 `--verbose` 展开、所有路径与错误继续经 `RedactPathSensitive`/`RedactText` 脱敏、非 TTY/`NO_COLOR` 零 `\x1b[`。

**文件**：
- 创建：`internal/adapter/inbound/cli/presenter_lifecycle.go`、`internal/adapter/inbound/cli/presenter_config.go`
- 修改：`internal/adapter/inbound/cli/{path_cmd,init_cmd,sync,uninstall_cmd,config_lifecycle_cmd,cobra_commands}.go`（切换非 `--json` 人类输出至 `cliPresenter`）
- 测试：`internal/adapter/inbound/cli/presenter_lifecycle_test.go`（新建）

**接口**：
- 消费：T04 的 `cliPresenter`、T02 的 `cli.out.*` 5 语词条
- 产出：
  - `(p *cliPresenter) RenderPath(rep port.PathConfigReport)`
  - `(p *cliPresenter) RenderInitDetect(rep port.InitDetectReport)` / `RenderInitApply(rep port.InitApplyReport)`
  - `(p *cliPresenter) RenderWire(res port.WireResult)` / `RenderUnwire(res port.UnwireResult)`
  - `(p *cliPresenter) RenderSync(rep port.SyncReport)`
  - `(p *cliPresenter) RenderUninstallPlan(plan port.UninstallPlan)` / `RenderUninstallApply(rep port.UninstallReport)`
  - `(p *cliPresenter) RenderConfigInspect(rep port.ConfigInspectReport)` / `RenderConfigApply(rep port.ConfigPatchReport)` / `RenderConfigThemes(rep port.ThemesReport)` / `RenderConfigUndoReset(action, scope string)`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/presenter_lifecycle_test.go` 编写表驱动与场景测试 `TestLifecycleAndConfigHumanOutputsMatchPresenterContract`：
  - 覆盖 `path status/install/uninstall`、`init --detect/--apply`、`wire`/`unwire`（含还原备份）、`sync`（在线与 `--offline`）、`uninstall --plan`（含 `--confirm-purge` 提示与阻塞原因）/`--apply`（折叠跳过步骤 + `--verbose` 展开）、`config inspect`/`apply`/`themes`/`undo`/`reset`；
  - 断言全部命令在默认人类模式下不再包含 `action=`/`ok=true`/`exists=true`/`in_path=`/`capsule=true` 等旧 logfmt 文本，中英文均正确本地化且不含原始 i18n key，非 TTY/`NO_COLOR=1` 零 `\x1b[`，凭据与敏感路径严格脱敏，且 `config get`/`config schema` 保持原始机器友好输出、`pi_wire_doctor_preview_test.go` 等既有测试继续通过。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/inbound/cli -run TestLifecycleAndConfigHumanOutputsMatchPresenterContract`
  预期：断言失败，实际仍输出 `path status: action=...`、`binary: stable=... exists=...`、`uninstall plan: ok=...` 等旧 logfmt 文本。

- [ ] **步骤 3：最小实现**

  实现 `internal/adapter/inbound/cli/presenter_lifecycle.go` 与 `internal/adapter/inbound/cli/presenter_config.go`，并在 `path_cmd.go`、`init_cmd.go`、`sync.go`、`uninstall_cmd.go`、`config_lifecycle_cmd.go`、`cobra_commands.go` 中替换旧文本 `fmt.Fprintf` 调用，确保 `wire` 输出仍包含目标路径（满足 `pi_wire_doctor_preview_test.go` 等既有测试）且全部 `--json` 分支与退出码零改动。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -count=1 -v ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：整个 `internal/adapter/inbound/cli` 测试包及快检全部通过。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 4 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check path status`、`init --detect`、`config inspect`、`config themes`、`uninstall --plan`
  - `LANG=en_US.UTF-8 /tmp/agent-hud-check path status`、`NO_COLOR=1 /tmp/agent-hud-check init --detect`
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T06): migrate lifecycle and config commands to unified CLI presenter"`

红转绿记录：

---

## 执行记录

（待执行时填写）
