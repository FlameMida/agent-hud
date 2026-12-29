# Cobra CLI 命令治理、人类可读输出与 Agy 上下文模型匹配修复 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：修复 Agy 本地 DB 同模型家族误判（含分级身份匹配、缓存升版、脱敏与离线重投影保留）以恢复上下文分数默认展示，并引入双层热路径直通的零 `init()` Cobra 命令树与双流多语言 CLI Presenter 治理命令结构、5 语言系统自动识别帮助与人类可读输出。

**Spec**：`.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/cobra-cli-and-human-output-design.md`（架构决策：`.spec-dev/adr/0015-cobra-cli-fast-path-and-unified-presenter.md`）

**非目标与全局约束**：
- 不更改任何既有命令名、子命令名、`--json` JSON Schema 字段或退出码语义（`0`/`1`/`2`/`3`；`doctor` 非阻塞告警保持退出 `0`，`update --force` 保持既有限制覆盖语义）；不改动 TUI 布局与非 TTY 退出码 `2` 契约，不改变 `render`/`preview`/`config preview`/`config get`/`config schema` 输出格式；不引入 `spf13/viper`。
- 依赖：`github.com/spf13/cobra v1.10.2` 与直接依赖 `github.com/spf13/pflag v1.1.0`，全仓保持 `CGO_ENABLED=0` 静态单二进制。
- 架构与热路径边界：`internal/` 下严禁 `func init()`（`TestASTArchitectureBoundaries`）；`cmd/agent-hud/main.go` 仅调用 `cli.Run`（`TestMainRoutesThroughPackageLevelRun`）；`cli.Run` 与 `Runner.Run` 双层直通 `render`（兼容 `-host`、恒退出 `0`）、`hook`（100ms、恒退出 `0`）、`daemon`、`mcp`（`cli.Run` 满足 `TestRunDispatchesHotPathToFastRunner`）及精确 1 参 `-v`/`--version`/`version`，热路径零 Cobra 构造且零 OS 语言子进程探测。
- 5 语言词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）100% 键一致；单元测试传入空 `env` 时绝不泄漏宿主机系统语言；`resolveCLILocale` 仅只读全局配置（不碰调用方 CWD，保 `inspect` 的 `NoWorkspace` 隔离）；共享 `hud.CanonicalModelFamily` 保持 100% 不变。

**架构与关键取舍**：
- Agy 上下文修复独立作为 T01 交付真实端到端闭环（`domain/hud` + `agydb` + `app/inspect_service`），严守分级身份优先级、脱敏先行、缓存 v2 升版与离线重投影结论保留。
- CLI 改造按「语言探测与 5 语词典（T02）→ 双层热路径直通 + 显式 Cobra 命令树与兼容矩阵（T03）→ 双流统一 CLI Presenter 与 `update`（T04）→ `doctor`（T05）& 其余生命周期/配置命令（T06）」推进，详见 spec「关键决策」与 ADR-0015。

**界面定稿**：`.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/assets/final-cli-v1.html`（SHA-256 `ef2a434d0558839e331985a2878e6db4b7e9189ae27cd43cd6f281fd43dc1b47`）；界面约定摘要、组件映射表、安全折叠白名单与还原要点见 `.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/assets/final-cli-v1-mapping.md`。

**测试命令**（与 `.github/workflows/ci.yml` 对齐）：
- 单个测试：`CGO_ENABLED=1 go test -race -count=1 -v <pkg> -run <TestName>`（静态复验：`CGO_ENABLED=0 go test -count=1 -v <pkg> -run <TestName>`）
- 快检：`CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
- 受影响范围：`CGO_ENABLED=1 go test -race -count=1 ./cmd/agent-hud ./internal/domain/hud ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/i18n ./internal/adapter/inbound/cli ./internal/app && CGO_ENABLED=0 go test -count=1 ./cmd/agent-hud ./internal/domain/hud ./internal/adapter/outbound/collector/agydb ./internal/adapter/outbound/host/claude ./internal/adapter/outbound/i18n ./internal/adapter/inbound/cli ./internal/app`
- 全量：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./...`

**收尾预先决定**：做完再问

## 权威接口表（唯一定义点，下文各任务直接沿用）

| 模块 | 精确签名 / 字段 |
|---|---|
| `internal/domain/hud` | `func CanonicalAgyModelFamily(raw string) string`（共享 `CanonicalModelFamily` 保持不变） |
| `internal/domain/hud` | `AgyDBTelemetry` 新增：`LastResponseModelFamily string`、`LastModelRedacted bool`、`PreEvaluatedSwitched bool`（`json:"-"`） |
| `internal/adapter/outbound/collector/agydb` | `agyDBCacheSchemaVersion = 2`（先经 `layout.SanitizeExternalModelIdentifier` 脱敏再派生族） |
| `internal/adapter/outbound/i18n` | `(t *EmbedTranslator) ResolveLocale(configured string, env map[string]string) string`（含 `LANGUAGE` 与 `AGENT_HUD_SYSTEM_LOCALE`；`canonicalizeTag` 增 `zh-hant*`/`zh-hans*`） |
| `cmd/agent-hud` | `func shouldProbeOSLocale(args []string, env map[string]string) bool`、`func detectOSLocale() string`（Darwin 另导出包内 `parseAppleLanguages(raw string) string` 与可注入探测函数） |
| `internal/adapter/inbound/cli` | `type cobraRunConfig struct { Ctx context.Context; Stdin io.Reader; Stdout, Stderr io.Writer; Env map[string]string; Locale string; Verbose *bool; ExitCode *int; GOOS string }` |
| `internal/adapter/inbound/cli` | `func newRootCmd(r *Runner, cfg cobraRunConfig) *cobra.Command` |
| `internal/adapter/inbound/cli` | `func normalizeRootArgs(args []string) ([]string, error)`、`func normalizeCompatFlags(args []string) []string`、`func wantsJSONEnvelope(args []string) bool` |
| `internal/adapter/inbound/cli` | `func newCLIPresenter(tr port.Translator, locale string, env map[string]string, stdout, stderr io.Writer, verbose bool) *cliPresenter` |
| `internal/adapter/inbound/cli` | `func (p *cliPresenter) RenderUpdate(rep port.UpdateReport, err error, goos string)` |
| `internal/adapter/inbound/cli` | `func (p *cliPresenter) RenderDoctor(rep port.DoctorReport)`、`func (p *cliPresenter) RenderRepair(rep port.RepairReport)` |
| `internal/adapter/inbound/cli` | `func (p *cliPresenter) RenderPath(rep port.PathConfigReport, err error)`、`func (p *cliPresenter) RenderInitDetect(rep port.InitDetectReport)`、`func (p *cliPresenter) RenderInitApply(rep port.InitApplyReport, err error)`、`func (p *cliPresenter) RenderWire(res port.WireResult)`、`func (p *cliPresenter) RenderUnwire(res port.UnwireResult)`、`func (p *cliPresenter) RenderSync(rep port.SyncReport, target string)`、`func (p *cliPresenter) RenderUninstallPlan(plan port.UninstallPlan)`、`func (p *cliPresenter) RenderUninstallApply(rep port.UninstallReport, err error)`、`func (p *cliPresenter) RenderConfigInspect(rep port.ConfigInspectReport)`、`func (p *cliPresenter) RenderConfigApply(rep port.ConfigPatchResult)`、`func (p *cliPresenter) RenderConfigThemes(rep port.ThemeCatalogReport)`、`func (p *cliPresenter) RenderConfigUndoReset(action, scope string)` |

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 修复 Agy 分级模型匹配、缓存升版、脱敏与离线重投影 | — | — | `hud.CanonicalAgyModelFamily`、`AgyDBTelemetry` 3 新字段、`agyDBCacheSchemaVersion=2`、离线 `PreEvaluatedSwitched` 保留 |
| T02 扩展系统语言自动探测与 5 语言 CLI 词典 | — | — | `ResolveLocale`（`LANGUAGE` + `AGENT_HUD_SYSTEM_LOCALE`）、`shouldProbeOSLocale`/`detectOSLocale`、全量 5 语 `cli.*` 词典 |
| T03 引入 Cobra v1.10.2 命令树、双层热路径直通与补全 | T02 | `ResolveLocale`、`cli.help.*`/`cli.flag.*`/`cli.err.*` | `cobraRunConfig`、`newRootCmd`、`normalizeRootArgs`/`normalizeCompatFlags`/`wantsJSONEnvelope`、`completion` |
| T04 构建双流统一 CLI Presenter 与 `update` 人类输出 | T02, T03 | `newRootCmd`、`cobraRunConfig.Verbose`、`cli.out.update.*` | `cliPresenter`（`newCLIPresenter`）、`RenderUpdate` |
| T05 接入 `doctor` 与 `doctor --fix` 人类输出 | T04 | `cliPresenter`、`cli.out.doctor.*` | `RenderDoctor`、`RenderRepair` |
| T06 接入生命周期与配置子命令人类输出 | T04 | `cliPresenter`、`cli.out.{path,init,wire,sync,uninstall,config}.*` | 剩余 12 个 `Render*` 方法与全链路 5 语/`NO_COLOR`/脱敏验证 |

---

### 任务 1：修复 Agy 分级模型匹配、缓存升版、脱敏与离线重投影

**交付与验证**：保留共享 `hud.CanonicalModelFamily` 对 Claude/Codex 零变更；新增 Agy 专属 `CanonicalAgyModelFamily` 与分级身份匹配（Tier 0 Orchestrator 主 ID 优先 → 不透明脱敏 fail-closed → Tier 1 强机器 ID 对比冲突必拒 → Tier 2 缺强 ID 展示名回退）；升级 `agydb` 磁盘缓存至 `schemaVersion = 2` 且先脱敏再派生族；修复离线 `InspectService` 重投影保留已冻结 `AgyDBModelSwitched` 结论。对应 spec `MODIFIED Requirements / Agy 本地 DB 分级模型身份匹配、缓存升版、脱敏与离线重投影` 全部 2 个 Scenario。

**文件**：
- 修改：`internal/domain/hud/context_budget.go`（`CanonicalAgyModelFamily`、`AgyDBTelemetry`、`ReconcileContextBudget`）
- 修改：`internal/adapter/outbound/collector/agydb/collector.go`（`agyDBCacheSchemaVersion = 2`、先脱敏后填充模型族与 `LastModelRedacted`）
- 修改：`internal/app/inspect_service.go`（离线重投影保留 `PreEvaluatedSwitched`）
- 测试：`internal/domain/hud/context_budget_test.go`、`internal/adapter/outbound/collector/agydb/collector_test.go`、`internal/app/agydb_integration_test.go`、`internal/app/inspect_context_diagnostics_test.go`

**接口**：
- 消费：无
- 产出：权威接口表中 `internal/domain/hud` 与 `internal/adapter/outbound/collector/agydb` 全部条目

- [ ] **步骤 1：写失败测试**

  1. `internal/domain/hud/context_budget_test.go` 新增 `TestAgyTieredModelMatchAndSuffixNormalization`：
     - 表驱动测试 `CanonicalAgyModelFamily`：`gemini-4-neon-xhigh` → `gemini-4-neon`、`model-20261229-xhigh` → `model`、`model-xhigh-20261229` → `model`、`claude-sonnet-4-5` → `claude-sonnet-4-5`、`gemini-2.5-flash` → `gemini-2-5-flash`、`custom-fast` → `custom-fast`、`custom-none` → `custom-none`、`redacted-model-0123456789ab` → `""`；同时断言共享 `CanonicalModelFamily("custom-model-fast") != CanonicalModelFamily("custom-model")`（Claude/Codex 零放宽）。
     - 正例：`ActiveModelID="gemini-4-neon-xhigh"`, `ActiveModelDisplay="Gemini Neon (XHigh)"`, `HostUsedPct=93.8`，DB `CtxUsed=479601, CtxMax=512000, LastModelName="Gemini Neon (XHigh)", LastModelFamily="gemini-neon", LastResponseModelFamily="gemini-4-neon"`（及 `LastResponseModelFamily=""` 变体）→ `AgyDBModelSwitched=false, ReconcileState="authoritative", HasLimit=true, Limit=512000, Used=479601`。
     - 反例（同展示名不同版本 ID）：`ActiveModelID="gemini-5-neon-xhigh"`, `ActiveModelDisplay="Gemini Neon (XHigh)"` 对比 DB `LastResponseModelFamily="gemini-4-neon"`, `LastModelFamily="gemini-neon"` → 分别在有 `hostPct`（`stdin_pct_only`）、无 `hostPct`（`degraded`）、带有效 override（`override`）与 `physical` 模式（`physical_mode`）验证 `AgyDBModelSwitched=true`。
     - 反例（Orchestrator 显示名滞后）：`IsOrchestrator=true`，`ActiveModelID="claude-opus-4-6"`, `ActiveModelDisplay="Orchestrator (stale)"` → `AgyDBModelSwitched=true`。
     - 反例（不透明脱敏 fail-closed）：`LastModelRedacted=true` 且无安全尾段 → `AgyDBModelSwitched=true`。
  2. `internal/adapter/outbound/collector/agydb/collector_test.go` 新增 `TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields`：
     - 预置 `schemaVersion: 1` 缓存（`LastResponseModelFamily == ""`）→ 触发重扫并落盘 `schemaVersion: 2` 且二次命中零 B-tree 读页；
     - 注入 `DisplayName="sk-secret123456"` / `ResponseModel="https://user:pass@host/sk-secret123456"` → 断言落盘缓存 JSON 与 `Telemetry` 全部字段零含敏感串且 `LastModelRedacted == true`。
  3. `internal/app/agydb_integration_test.go` 新增 `TestAgyRenderShowsContextFractionForEffortTaggedModel`（断言未 `t.Skip`）：stdin `model={"id":"gemini-4-neon-xhigh","display_name":"Gemini Neon (XHigh)"}`，DB `DisplayName="Gemini Neon (XHigh)"`、`ResponseModel="gemini-4-neon"`、`CtxUsed=479601`、`CtxMax=512000`，断言最终状态栏含 `94%` 与 `479.6k/512k`。
  4. `internal/app/inspect_context_diagnostics_test.go` 新增 `TestInspectOfflineReprojectionPreservesAgySwitchedAndCodexClaudeBoundaries`：验证离线 `autoCompact <-> physical` 重投影保留 `AgyDBAvailable=true` + `AgyDBModelSwitched=true`，且 Codex `shouldAcceptLiveCodexRolloutReplacement` 仍拒绝 `custom-model` vs `custom-model-fast`。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/domain/hud -run TestAgyTieredModelMatchAndSuffixNormalization`
  预期：新增符号补齐桩或对照既有行为运行后，正例 `AgyDBModelSwitched` 返回 `true` 断言失败、反例与缓存 v2 测试失败。

- [ ] **步骤 3：最小实现**

  1. `internal/domain/hud/context_budget.go`：保持 `CanonicalModelFamily` 原样不动；新增 `CanonicalAgyModelFamily` 与 `AgyDBTelemetry` 3 字段；按 spec 五步分级规则更新 `ReconcileContextBudget` 的 Agy 匹配与 `sh.AgyDBAvailable`/`sh.AgyDBModelSwitched` 写出。
  2. `internal/adapter/outbound/collector/agydb/collector.go`：升 `agyDBCacheSchemaVersion = 2`；先经 `layout.SanitizeExternalModelIdentifier` 脱敏 `latest.DisplayName` 与 `latest.ResponseModel`，再填充 `LastModelName`、`LastModelFamily`、`LastResponseModelFamily`、`LastModelRedacted`。
  3. `internal/app/inspect_service.go`：在离线重建分支中，当 `!liveAgyReady && configAllowsAgyDB && sh.AgyDBAvailable && sh.AgyDBModelSwitched` 时，构造带 `PreEvaluatedSwitched: true` 的最小 `AgyDBTelemetry` 供 `ReconcileContextBudget` 保留切换结论。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/domain/hud -run "TestAgyTieredModelMatchAndSuffixNormalization|TestReconcileContextBudgetUnifiedPrecedenceAllFourHosts" && CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/collector/agydb -run TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields && CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run "TestAgyRenderShowsContextFractionForEffortTaggedModel|TestInspectOfflineReprojectionPreservesAgySwitchedAndCodexClaudeBoundaries" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过且无任何 `SKIP`。

- [ ] **步骤 5：提交**

  `git commit -m "fix(T01): add tiered Agy model matching, cache v2 sanitization, and offline switched preservation"`

红转绿记录：

---

### 任务 2：扩展系统语言自动探测与 5 语言 CLI 帮助/输出词典

**交付与验证**：扩展 `i18n.ResolveLocale` 支持 `LANGUAGE` 冒号列表（跳过 `C`/`POSIX` 及其 `.UTF-8` 变体，命中首个可用词典）、`zh-hant*`/`zh-hans*` 规范化与 `AGENT_HUD_SYSTEM_LOCALE` 兜底；在 `cmd/agent-hud/` 实现跨平台 OS 语言探测（排除热路径与精确版本快捷入口，不覆盖已有内部系统语言键，保隔离单测零泄漏）；在 5 份内置词库补齐全部 `cli.*` 键并 100% 键一致。对应 spec `ADDED Requirements / 首次启用按系统语言自动识别全量 5 语言 CLI 文本` 词典与探测层。

**文件**：
- 创建：`cmd/agent-hud/locale_windows.go`（`//go:build windows`）、`cmd/agent-hud/locale_darwin.go`（`//go:build darwin`）、`cmd/agent-hud/locale_other.go`（`//go:build !darwin && !windows`）
- 修改：`cmd/agent-hud/main.go`（经 `shouldProbeOSLocale` 门控按需注入 `AGENT_HUD_SYSTEM_LOCALE`）
- 修改：`internal/adapter/outbound/i18n/translator.go`（`ResolveLocale` 与 `canonicalizeTag`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（补齐 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 全量 5 语词条）
- 测试：`internal/adapter/outbound/i18n/translator_test.go`、`cmd/agent-hud/main_test.go`、`cmd/agent-hud/locale_darwin_test.go`（`//go:build darwin`）

**接口**：
- 消费：无
- 产出：权威接口表中 `internal/adapter/outbound/i18n` 与 `cmd/agent-hud` 全部条目

- [ ] **步骤 1：写失败测试**

  1. `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestResolveLocaleLanguageListTraditionalChineseAndSystemFallback`：
     - `LANGUAGE="zh_TW:zh_CN:en"` → `"zh-TW"`；
     - `LANGUAGE=":C:C.UTF-8:POSIX.UTF-8:ja_JP.UTF-8:en"` → `"ja"`；
     - `LANGUAGE="zz_ZZ:ko_KR.UTF-8"` → `"ko"`（跳过无词典标签命中首个可用词典，同时有自定义 `pt-BR.json` 时 `LANGUAGE="pt_BR:zh_CN"` → `"pt-BR"`）；
     - `AGENT_HUD_SYSTEM_LOCALE="zh-Hant-HK"` → `"zh-TW"`、`AGENT_HUD_SYSTEM_LOCALE="zh-Hans-SG"` → `"zh-CN"`；
     - `LANG="ja_JP.UTF-8"` + `AGENT_HUD_SYSTEM_LOCALE="zh-CN"` → `"ja"`；
     - 空 `env` → 恒返回 `"en"`。
  2. `internal/adapter/outbound/i18n/translator_test.go` 新增 `TestFiveLanguageCLICatalogKeyParityAndNonEmpty`：验证 5 语 `locales/*.json` 均含全部必需 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 键且非空，并 100% 键一致。
  3. `cmd/agent-hud/main_test.go` 新增 `TestShouldProbeOSLocaleGatesHotPathVersionAndExistingEnv`：验证 `render`/`hook`/`daemon`/`mcp`、精确 1 参 `-v`/`--version`/`version`、以及已存在 `AGENT_HUD_LOCALE`/`LC_ALL`/`LC_MESSAGES`/`LANG`/`LANGUAGE`/`AGENT_HUD_SYSTEM_LOCALE` 时均返回 `false`；`["--help"]` / `[]` 且 env 为空时返回 `true`。
  4. `cmd/agent-hud/locale_darwin_test.go` 新增 `TestParseAppleLanguagesAndTimeoutFallback`：测试多行 plist 数组 `(\n    "zh-Hans-CN",\n    "en-US"\n)`、带引号/无引号、空串、畸形输出与超时回退 `""`。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/i18n -run "TestResolveLocaleLanguageListTraditionalChineseAndSystemFallback|TestFiveLanguageCLICatalogKeyParityAndNonEmpty"`
  预期：`LANGUAGE`、`zh-Hant-HK`、`AGENT_HUD_SYSTEM_LOCALE` 均断言失败，且 `cli.*` 键缺失报错。

- [ ] **步骤 3：最小实现**

  1. `internal/adapter/outbound/i18n/translator.go`：
     - `canonicalizeTag` 新增对 `strings.HasPrefix(low, "zh-hant")` → `"zh-TW"` 与 `strings.HasPrefix(low, "zh-hans")` → `"zh-CN"` 的前缀映射。
     - `ResolveLocale` 在 `LANG` 之后解析 `LANGUAGE`：按 `:` 切分，跳过空与 `C`/`POSIX`（先剥 `.`/`@` 后判 `c`/`posix`），取首个匹配内置或外部已加载词典的规范标签；最后回退 `AGENT_HUD_SYSTEM_LOCALE` → `"en"`。
  2. 新建 `cmd/agent-hud/locale_windows.go`（`kernel32.GetUserDefaultLocaleName`，校验返回长度 `n > 1` 后解码 `buf[:n-1]`）、`cmd/agent-hud/locale_darwin.go`（可注入 runner + 固定 `/usr/bin/defaults` + 150ms 超时 + `parseAppleLanguages`）、`cmd/agent-hud/locale_other.go`（`//go:build !darwin && !windows` 返回 `""`），在 `main.go` 经 `shouldProbeOSLocale` 门控后按需注入 `env["AGENT_HUD_SYSTEM_LOCALE"]`。
  3. 5 份 `locales/*.json` 补齐全部 `cli.*` 键（所有公开命令与子命令说明、分组名、帮助模板标题、内置 `help`/`-h` 与全部公开 flag 说明、参数错误引导、全部命令 Presenter 文案）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/outbound/i18n ./cmd/agent-hud && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过，5 语键 100% 一致，`TestMainRoutesThroughPackageLevelRun` 通过。

- [ ] **步骤 5：提交**

  `git commit -m "feat(T02): add OS locale detection, LANGUAGE fallback, and 5-language CLI catalogs"`

红转绿记录：

---

### 任务 3：引入 Cobra v1.10.2 命令树、双层热路径直通、兼容矩阵与补全

**交付与验证**：显式引入 `github.com/spf13/cobra v1.10.2` 与 `github.com/spf13/pflag v1.1.0`，以零 `init()` 显式构造函数搭建分组命令树；`cli.Run` 与 `Runner.Run` 双层直通热路径与精确 1 参版本入口（零 Cobra 构造）；实现 `-p`/`--popup` 预规范化、旧单横杠长参数 token 感知兼容、`config` 父子命令防误写守卫、`--set`/`--unset` `StringArrayVar`、全量 `cmd.Flags().Changed(...)`、`SetHelpCommand` 全量 5 语言 `--help`、业务错误与框架错误清晰分离的 `--json` 单行错误信封拦截、以及 `completion` 与 `__complete` 隐藏隔离。对应 spec `ADDED Requirements / 分组帮助、隐藏内部项、参数兼容与 Shell 自动补全` 全部 3 个 Scenario 与 `首次启用按系统语言自动识别全量 5 语言 CLI 文本` CLI 端到端 2 个 Scenario。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 1（`1. 帮助与分组 (--help)`：`help_root`、`help_update`、`help_config`、`help_err`）；对应组件映射表行 1、2、5；还原要点：按 `stdout`/`stderr` 独立判断 TTY 与 `NO_COLOR != ""`/`TERM=dumb`，TTY 下分组标题 `#7aa2f7`、命令/参数名 `#7dcfff`、次要提示 `#7982a9`，非 TTY 零 `\x1b[`；参数错不刷满屏 usage。

**文件**：
- 修改：`go.mod`、`go.sum`（添加实际 import 后执行 `go get github.com/spf13/cobra@v1.10.2 github.com/spf13/pflag@v1.1.0 && go mod tidy`）
- 创建：`internal/adapter/inbound/cli/cobra_root.go`、`internal/adapter/inbound/cli/cobra_help.go`、`internal/adapter/inbound/cli/cobra_commands.go`
- 修改：`internal/adapter/inbound/cli/root.go`（双层热路径直通 + 非热路径调用 `executeCobra` + 精简旧路由）、`internal/adapter/inbound/cli/json_error.go`（token 感知 `wantsJSONEnvelope`）、`internal/adapter/inbound/cli/{update,init,uninstall,path,config_lifecycle}_cmd.go` 与 `internal/adapter/inbound/cli/sync.go`（迁移至 `pflag`/`Changed`/`StringArrayVar`，保持既有业务返回与 `--json` 契约零变动）
- 测试：`internal/adapter/inbound/cli/cobra_cli_test.go`（新建）

**接口**：
- 消费：T02 的 `ResolveLocale`、`cli.help.*`/`cli.flag.*`/`cli.err.*`
- 产出：权威接口表中 `cobraRunConfig`、`newRootCmd`、`normalizeRootArgs`、`normalizeCompatFlags`、`wantsJSONEnvelope`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/cobra_cli_test.go` 编写以下测试：
  1. `TestCobraRootHelpGroupsHiddenAndAllCommandsFiveLocales`：
     - 分别在 `en`/`zh-CN`/`zh-TW`/`ja`/`ko` 5 种语言下递归遍历根命令及全部公开子命令执行 `--help`，断言退出 `0`、输出在 stdout、无原始 `cli.help.`/`cli.flag.` 键、非英文下无 Cobra 默认英文样板（如 `"Available Commands:"`、`"help for "`）、不出现 `render`/`hook`/`daemon`/`mcp`、`update --help` 不出现 5 个隐藏内部 flag、`config --help` 包含全部 10 个子命令、`version --help` 退 `0`、`version --bogus` 退 `2`。
  2. `TestCobraHotPathZeroConstructShortcutsCompatAndConfigGuard`：
     - 挂接测试期 `newRootCmd` 计数器，验证经 `cli.Run` 与 `Runner.Run` 执行 `render -host pi`、`hook`、`daemon`（无效参数快退）、`mcp`（闭合 stdin）、`-v`、`--version`、`version` 时 `newRootCmd` 调用次数均为 `0`；
     - 验证 `-p --json`、`-p --plain`、`-p --sessions --json`、`--verbose -p --json`、`-p --help` 正确转发 `inspect`，`--popup=false` 退 `2`；
     - 验证旧单横杠兼容（如 `doctor -host all -json`、`config -project`）及 `--` 停止与取值型参数值不被改写（`config apply --set theme.separator=-json --dry-run --json`、`config apply --set a=x,y` 不按逗号拆分）；
     - 验证 `config --project reset` 返回 `2` 且零写盘；
     - 验证 `cmd.Flags().Changed` 显式空字符串与尾随空格（`sync --cwd=""`、`sync --cwd "/tmp/repo "`、`config apply --expected-sha256=""`）；
     - 验证裸 `path` 与 `path --json` 退 `2`（后者单行 JSON 且 stderr 为空），`path --help` 退 `0`；
     - 验证 `wantsJSONEnvelope` 覆盖 `--json=false`、重复 `--json`、`-- --json`、`update --bogus --json` 与 `nil` writer。
  3. `TestCobraCompletionScriptsAndHiddenIsolation`：
     - `completion bash`/`zsh`/`fish`/`powershell` 均退 `0` 输出有效脚本；
     - `__complete ""` 与 `__complete update --` 均不含 `render`/`hook`/`daemon`/`mcp` 与 `--post-apply`/`--expected-sha256`/`--background`。
  4. `TestCobraLocaleAutoDetectAndInspectNoWorkspaceIsolation`：
     - 无配置文件下 `LANG=zh_CN.UTF-8`、`LANGUAGE=:C.UTF-8:ja_JP.UTF-8:en`、`AGENT_HUD_SYSTEM_LOCALE=zh-Hant-HK` 展示对应语言帮助；`AGENT_HUD_LOCALE=ko` 覆盖全局配置 `zh-CN`；空 `env` 回退英文且不泄漏测试机语言；带 `PWD` 指向 `ja` 工作区的 `inspect --plain`（`NoWorkspace` 快照）不触发非空 `cwd` 配置读取。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestCobra"`
  预期：当前手写 CLI 对 `--help` 返回 `exit 2 ("unknown command: --help")`，对 `completion`、`__complete` 等断言失败。

- [ ] **步骤 3：最小实现**

  1. 编写 `cobra_root.go`、`cobra_help.go`、`cobra_commands.go`（直接导入 `github.com/spf13/cobra` 与 `github.com/spf13/pflag`，零 `func init()`），随后运行 `go get github.com/spf13/cobra@v1.10.2 github.com/spf13/pflag@v1.1.0 && go mod tidy && go list -m github.com/spf13/cobra github.com/spf13/pflag` 确认精确版本。
  2. 在 `root.go` 中确保 `cli.Run` 与 `Runner.Run` 双层对 `render`/`hook`/`daemon`/`mcp`/精确 1 参 `-v`/`--version`/`version` 直接分派（保持 `TestRunDispatchesHotPathToFastRunner` AST 字面量 `case` 与 `newFastRenderRunner` 调用）。
  3. 实现 `resolveCLILocale(env, r.deps.ConfigStore, r.deps.Translator)` 仅调用 `LoadEffective("", "")`（零工作区 CWD 读取）。
  4. 实现 `normalizeRootArgs`、`normalizeCompatFlags`、`config` 前置交互参数防误写检查、`wantsJSONEnvelope`、`SetHelpCommand`、全量 5 语言本地化 Usage/Help 模板与 `-h` 说明、`completion` 子命令，以及全部子命令的 `pflag`/`Changed`/`StringArrayVar` 迁移（业务 handler 自管输出与 `*exitCode` 并返回 `nil`，框架解析错交统一拦截器）。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli ./cmd/agent-hud && CGO_ENABLED=0 go test -count=1 ./internal/adapter/inbound/cli ./cmd/agent-hud && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：新增 `TestCobra*`、31 份既有 CLI 测试、AST 架构守卫与热路径守卫全绿。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照定稿 `final-cli-v1.html` 页签 1 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check --help`、`LANG=en_US.UTF-8 /tmp/agent-hud-check --help`、`LANG=ja_JP.UTF-8 /tmp/agent-hud-check --help`
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check update --help`、`/tmp/agent-hud-check config --help`
  - `NO_COLOR=1 /tmp/agent-hud-check --help`、`/tmp/agent-hud-check update --bogus`、`/tmp/agent-hud-check update --bogus --json`
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T03): adopt zero-init Cobra command tree with dual-layer hot-path bypass and 5-locale help"`

红转绿记录：

---

### 任务 4：构建双流统一 CLI Presenter 与 `update` 人类可读输出

**交付与验证**：创建接收独立 `stdout`/`stderr` 的统一 `cliPresenter`（按目标流独立判定 TTY 与 `NO_COLOR != ""`/`TERM=dumb`，复用 `lipgloss/v2` + `tui/theme.go` Tokyo Night 色盘、`uniseg` 东亚宽对齐、统一脱敏），并将 `agent-hud update` 非 `--json` 输出迁移至 `RenderUpdate`，修复版本号迁移展示、过滤非当前 OS 的 skipped 项、消除 `skipped (skipped)` 复读，并覆盖 `updated`/`up_to_date`/`update_available`/`skipped`/`post_applied`/`superseded`/`failed` 全状态与 `--verbose` 展开。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器` 的 `update` Scenario。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 2（`2. update 全状态`：`upd_ok`、`upd_verbose`、`upd_variants`、`upd_fail`）；对应组件映射表行 3 与安全折叠白名单 `update` 条目；还原要点：按 `stdout`/`stderr` 独立无色降级，展示 `vPrev → vCur`（防御性处理空/同版 `PreviousVersion`），非 Windows 过滤 skipped 的 `windows.old_cleanup`，`Message == Status` 去复读，默认仅展开 `fixed`/`failed` 并折叠 `skipped` 项（含 `--verbose` 提示），更新成功但附属项失败保持退出 `0` 并标黄警告。

**文件**：
- 创建：`internal/adapter/inbound/cli/presenter.go`、`internal/adapter/inbound/cli/presenter_update.go`
- 修改：`internal/adapter/inbound/cli/update_cmd.go`（接入 `cliPresenter.RenderUpdate`，保留全部 `--json` 契约与退出码）
- 测试：`internal/adapter/inbound/cli/presenter_update_test.go`（新建）

**接口**：
- 消费：T02 的 `cli.out.update.*`，T03 的 `cobraRunConfig`（`Verbose`、`GOOS`、`Stdout`/`Stderr`）
- 产出：权威接口表中 `newCLIPresenter`、`RenderUpdate` 及公共排版方法（`writerSupportsColor`、`heading`、`section`、`row`、`hint`、`collapsedNote`、`warnErr`、`padVisible`）

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/presenter_update_test.go` 编写：
  1. `TestUpdateHumanOutputAllStatesOSFilterDedupAndVerbose`：
     - macOS/Linux 下 `2.1.0 → 2.2.0` 含 7 个 skipped 项（含 `windows.old_cleanup: skipped` 与 `daemon.recycle: skipped (skipped)`）：默认模式含 `v2.1.0`、`v2.2.0`、折叠计数 `6` 与 `--verbose` 提示，不含 `action=updated`、`windows.old_cleanup`、`skipped (skipped)`；`--verbose` 展开 6 项可读名称且无复读；Windows（`goos="windows"`）下保留 `windows.old_cleanup`；
     - 防御性处理：`PreviousVersion == ""` 与 `PreviousVersion == CurrentVersion` 不输出假 `v2.2.0 → v2.2.0`；
     - 全状态：`up_to_date`、`update_available`、`skipped`（`offline`/`cooldown`/`disabled`/`dev_build`/`superseded`）、`post_applied`、二进制已升级但某项 `post_apply` 失败（退出 `0` 显式告警）、`post_apply.exec` 失败与 Stage 1/2 失败（退出 `1`，`stderr` 脱敏）。
  2. `TestPresenterPerStreamColorDetectionAndNoColorSemantics`：
     - 验证 `stdout` 与 `stderr` 独立着色判断（如 `stdout` 重定向时无 `\x1b[`，不依赖 stdin 是否 TTY）；
     - `NO_COLOR="1"` 与 `TERM="dumb"` 零 `\x1b[`，`NO_COLOR=""`（空字符串）遵守 no-color.org 允许着色；
     - 验证 `render`/`preview`/`config preview` 输出不受 Presenter 降级逻辑影响。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUpdateHumanOutput|TestPresenterPerStream"`
  预期：断言失败，实际仍输出旧版 `update: action=updated current=2.2.0 latest=2.2.0`。

- [ ] **步骤 3：最小实现**

  1. 实现 `internal/adapter/inbound/cli/presenter.go`：双流 `stdout`/`stderr` + 独立 `writerSupportsColor(w, env)`（`os.File` `term.IsTerminal(f.Fd())` 且 `env["NO_COLOR"] == ""` 且 `!strings.EqualFold(env["TERM"], "dumb")`），复用 `tui/theme.go` Tokyo Night 色盘与 `uniseg.StringWidth` 对齐，所有动态文本经 `layout.RedactText`/`layout.RedactPathSensitive` 脱敏。
  2. 实现 `internal/adapter/inbound/cli/presenter_update.go` 并在 `update_cmd.go` 接入 `RenderUpdate`。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestUpdateHumanOutput|TestPresenterPerStream|TestCLIUpdate" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 2 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check update --offline`、`--check`、`--check --verbose`
  - `NO_COLOR=1 /tmp/agent-hud-check update --offline` 与 `--offline --json`
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T04): add dual-stream Lip Gloss CLI presenter and redesign update human output"`

红转绿记录：

---

### 任务 5：接入 `doctor` 与 `doctor --fix` 统一 CLI Presenter

**交付与验证**：将 `agent-hud doctor` 与 `agent-hud doctor --fix` 人类输出迁移至 `cliPresenter`，按「运行环境 / 宿主接入」两段渲染，严格遵守安全折叠白名单（不折叠宿主 `Inspect` 报错、第三方冲突、状态漂移、安全告警与 `!rep.OK` 失败状态），非阻塞告警保持退出 `0`，daemon 修复如实表述为安全关闭而非重启，并完整保留 `--json` 契约与脱敏。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器`（`doctor` / `doctor --fix` 场景）。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 3（`3. doctor & --fix`：`doc_warn`、`doc_fix`）；对应组件映射表行 3 与安全折叠白名单 `doctor`/`doctor --fix` 条目；还原要点：两段分区、异常项下一行 `→` 修复建议、非阻塞告警标 `exit 0`、daemon 修复表达“已安全关闭旧版进程，下次使用时按新版本启动”。

**文件**：
- 创建：`internal/adapter/inbound/cli/presenter_doctor.go`
- 修改：`internal/adapter/inbound/cli/cobra_commands.go`（接入 `RenderDoctor` / `RenderRepair`）
- 测试：`internal/adapter/inbound/cli/presenter_doctor_test.go`（新建）

**接口**：
- 消费：T04 的 `cliPresenter`、T02 的 `cli.out.doctor.*` 与既有 `doctor.*` 词条
- 产出：权威接口表中 `RenderDoctor` 与 `RenderRepair`

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/presenter_doctor_test.go` 编写：
  1. `TestDoctorHumanOutputSectionsSafeFoldingExitCodeAndRedaction`：
     - 注入 `DoctorReport`（`OK=true`、更新可用 + Daemon 版本落后、Claude/Codex 已绑定、Agy 正常未检测、Pi `Detected=false` 但 `StatusMessage="permission denied: sk-secret999"` 报错、安全警告）：
       - 断言退出 `0`（非阻塞告警不翻 `1`）；
       - 断言不含旧 `binary: stable=` / `host[claude]: wired=` logfmt；
       - 断言仅折叠正常未检测宿主 Agy，**绝不折叠**含 `Inspect` 错误的 Pi 且凭据已脱敏；
       - `--verbose` 展开全部 4 宿主与完整路径；非 TTY / `NO_COLOR=1` 零 `\x1b[`。
  2. `TestDoctorFixHumanOutputDaemonWordingSafeFoldingAndPostReportFailure`：
     - 场景 A：1 项 `daemon.shutdown` `fixed` + 4 项 `skipped` + `OK=true` → 退出 `0`，如实显示安全关闭（不宣称已重启），折叠 4 项 skipped；`--verbose` 展开全 5 项；
     - 场景 B：0 项 `failed` 但 `OK=false`（`PostReport.OK=false`）→ 退出 `1` 且明确渲染修复未完全通过（绝不误报成功）。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestDoctorHumanOutput|TestDoctorFixHumanOutput"`
  预期：断言失败，实际仍输出旧版 `binary: stable=...` 与 `host[claude]: wired=...`。

- [ ] **步骤 3：最小实现**

  实现 `internal/adapter/inbound/cli/presenter_doctor.go` 并在 `doctor` 命令中接入 `RenderDoctor` / `RenderRepair`，严格保持原有退出码判定与 `--json` 分支不变。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run "TestDoctor|TestCLI.*Doctor" && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：全部通过。

- [ ] **步骤 5：还原自查**

  编译 `CGO_ENABLED=0 go build -o /tmp/agent-hud-check ./cmd/agent-hud`，运行并对照 `final-cli-v1.html` 页签 3 核验：
  - `LANG=zh_CN.UTF-8 /tmp/agent-hud-check doctor`、`--verbose`、`LANG=en_US.UTF-8 /tmp/agent-hud-check doctor`、`NO_COLOR=1 /tmp/agent-hud-check doctor`
  验证完毕删除 `/tmp/agent-hud-check`。

- [ ] **步骤 6：提交**

  `git commit -m "feat(T05): render doctor and doctor --fix through unified CLI presenter"`

红转绿记录：

---

### 任务 6：接入全部生命周期与配置子命令 Presenter 并完成全链路验证

**交付与验证**：将剩余非 TUI、非 `--json` 命令（`path status|install|uninstall`、`init --detect|--apply`、`wire`、`unwire`、`sync`、`uninstall --plan|--apply`、`config inspect|apply|themes|undo|reset`）全部接入 `cliPresenter`，彻底清除残留 logfmt 输出，严格遵守双流输出、安全折叠白名单与脱敏契约（保留 Pi `WireResult.Command` 路径、不泄漏 `unwire` 第三方 `RestoredCommand`、区分 `config apply --dry-run` 与 `Changed=false`），保持 `config get`/`config schema`/`preview`/`inspect` 与全部 `--json` 契约零变动。对应 spec `ADDED Requirements / 统一双流 CLI 人类可读呈现器` 全命令覆盖。

**界面还原**：对应定稿 `final-cli-v1.html` 页签 4（`4. 生命周期与配置命令`：`lc_path_init`、`lc_wire_sync`、`lc_uninstall`、`lc_config`）；对应组件映射表行 3 与安全折叠白名单全部生命周期条目。

**文件**：
- 创建：`internal/adapter/inbound/cli/presenter_lifecycle.go`、`internal/adapter/inbound/cli/presenter_config.go`
- 修改：`internal/adapter/inbound/cli/{path_cmd,init_cmd,uninstall_cmd,config_lifecycle_cmd,cobra_commands}.go` 与 `internal/adapter/inbound/cli/sync.go`
- 测试：`internal/adapter/inbound/cli/presenter_lifecycle_test.go`（新建）

**接口**：
- 消费：T04 的 `cliPresenter`、T02 的 `cli.out.*`、既有 `port.ConfigPatchResult` / `port.ThemeCatalogReport` 等真实端口类型
- 产出：权威接口表中剩余 12 个 `Render*` 方法

- [ ] **步骤 1：写失败测试**

  在 `internal/adapter/inbound/cli/presenter_lifecycle_test.go` 编写 `TestLifecycleAndConfigHumanOutputsMatchPresenterContract`：
  - `path status`/`install`/`uninstall`（含 `PathGuidance`、`ManualFollowups` 与失败 `stderr` 脱敏）；
  - `init --detect`（折叠未检测宿主、保留 `ForeignOwner` 冲突）与 `init --apply`（含 `PathResult.OK=false` 显式告警与 `SkillStatus="error"` 脱敏写入 `stderr`）；
  - `wire`（Claude 显示配置路径、Pi 显示经 `RedactPathSensitive` 脱敏的 `res.Command` 路径含尾随空格、`SkillStatus="error"` 脱敏写入 `stderr`）与 `unwire`（`RestoredBackup=true` 时仅展示恢复事实、**绝不输出**含敏感串的 `RestoredCommand`）；
  - `sync`（`--target all`、`--target quota` 缺失 Agy 显式状态、`--offline`）；
  - `uninstall --plan`（含 `BlockingReasons`、`RequiresConfirmPurge`、`ManualFollowups`）与 `--apply`（折叠 `skipped`，**始终展示** `ManualActionRequired=true`、`PreservedPaths`、`partial_foreign_preserved`、`blocked_by_prior_failure`）；
  - `config inspect`、`config apply --dry-run`（明确标“未写入磁盘”）、`config apply` `Changed=false`（标无变更）、`config apply` `Changed=true`、`config themes`（展示真实 `ThemeCatalogReport` 模型色，不含 `capsule=true` logfmt）、`config undo`/`reset`；
  - 断言全部命令默认输出零残留 `action=`/`ok=true`/`exists=true`/`in_path=`/`capsule=true` logfmt、中英文均零原始 i18n key、非 TTY/`NO_COLOR=1` 零 `\x1b[`，且 `config get`/`config schema` 保持原始输出。

- [ ] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli -run TestLifecycleAndConfigHumanOutputsMatchPresenterContract`
  预期：断言失败，实际仍输出旧版 `path status: action=...`、`binary: stable=...`、`uninstall plan: ok=...`、`capsule=true` 等 logfmt 文本。

- [ ] **步骤 3：最小实现**

  实现 `internal/adapter/inbound/cli/presenter_lifecycle.go` 与 `internal/adapter/inbound/cli/presenter_config.go`，并在 `path_cmd.go`、`init_cmd.go`、`sync.go`、`uninstall_cmd.go`、`config_lifecycle_cmd.go`、`cobra_commands.go` 接入（使用真实端口类型 `port.ConfigPatchResult` 与 `port.ThemeCatalogReport`），保持全部既有退出码与 `--json` 分支零改动。

- [ ] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=1 go test -race -count=1 -v ./internal/adapter/inbound/cli && CGO_ENABLED=0 go test -count=1 ./internal/adapter/inbound/cli && CGO_ENABLED=0 go vet ./... && CGO_ENABLED=0 go test -count=1 ./internal -run TestASTArchitectureBoundaries`
  预期：整个 `internal/adapter/inbound/cli` 测试包及快检在竞态与静态两种模式下全部通过。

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
