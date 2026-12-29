# final-cli-v1 界面约定摘要、组件映射表与还原要点

## 1. 项目界面约定摘要

- **技术栈与架构**：Go 1.27（`CGO_ENABLED=0` 静态单二进制），DDD 六边形端口适配器架构；CLI 入站适配器位于 `internal/adapter/inbound/cli/`，显式引入 `github.com/spf13/cobra v1.10.2` 与 `github.com/spf13/pflag v1.1.0`（生产代码直接导入两包），严格遵守 `internal/arch_test.go`（`internal/` 下严禁 `func init()`，全显式构造函数装配）。
- **视觉与样式复用**：复用仓库已有的 `charm.land/lipgloss/v2 v2.1.1`、`github.com/charmbracelet/x/term v0.2.2`、`github.com/rivo/uniseg` 及 `internal/adapter/inbound/tui/theme.go` Tokyo Night 语义色盘（`#9ece6a` ok / `#e0af68` warn / `#f7768e` critical / `#7aa2f7` accent / `#7dcfff` cyan / `#7982a9` muted / `#e6ebf5` text）。按目标输出流（`stdout` / `stderr`）独立检测 TTY 色彩能力，任一非 TTY 流或 `env["NO_COLOR"] != ""` / `TERM=dumb` 时对该流强制零 ANSI 转义码纯文本降级；TUI 保持原有双端 `isInteractiveTTY(stdin, stdout)` 不变，且色彩降级逻辑绝不干扰 `render`、`preview`、`config preview` 既有专用输出。
- **5 语言国际化与系统语言探测**：复用 `internal/adapter/outbound/i18n`（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`，单测强制 100% 键一致）；扩展 `ResolveLocale` 支持 `LANGUAGE` 冒号列表（跳过空项及 `C`/`POSIX`/`C.*`/`POSIX.*`，命中首个具备可用词典的标签）与 `AGENT_HUD_SYSTEM_LOCALE` 兜底（由 `cmd/agent-hud/main.go` 仅对非热路径、非版本快捷入口且 POSIX 变量全空时注入，保隔离单测确定性）。
- **渲染档位与已知偏差**：定稿 [final-cli-v1.html](final-cli-v1.html)（SHA-256 `ef2a434d0558839e331985a2878e6db4b7e9189ae27cd43cd6f281fd43dc1b47`，独立内联单文件无外链）采用浏览器等宽终端模拟器**等价演示**。已知偏差：
  1. 浏览器等宽字体与真实终端（iTerm2/Kitty/Windows Terminal）在 CJK 字距与列对齐上存在微小渲染差异；实现按 `rivo/uniseg` 东亚宽做列对齐。
  2. 原型中 `NO_COLOR` 模式以浅灰单色视觉模拟真实终端默认前景色；真实实现在目标流非 TTY 或 `NO_COLOR != ""` / `TERM=dumb` 时不输出任何 `\x1b[` ANSI 转义序列。
  3. 原型语言切换演示 `zh-CN` / `en` / `ja`（其中日语页签为精简示例）；真实实现覆盖全部 5 语（含 `zh-TW` / `ko`），所有公开命令、分组、内置 `help`/`-h` 与公开 flag 说明均全量本地化，并由递归 5 语单测守卫。

## 2. 组件映射表

| 原型区域 | 项目组件与职责 | 源码路径 | 类型 | 说明 |
|---|---|---|---|---|
| 入口快慢分流与系统语言探测 | `main()` + `shouldProbeOSLocale()` + `detectOSLocale()` + `cli.Run()` / `Runner.Run()` | `cmd/agent-hud/main.go`<br>`cmd/agent-hud/locale_{windows,darwin,other}.go`<br>`internal/adapter/inbound/cli/root.go` | 扩展 | `shouldProbeOSLocale` 排除 `render`/`hook`/`daemon`/`mcp`、精确版本快捷入口及已存在 POSIX/系统语言变量；`cli.Run` 与 `Runner.Run` 双层直通热路径与精确 1 参版本入口，零 Cobra 构造（附运行时计数器测试与 AST 守卫）。 |
| Cobra 命令树、分组、隐藏项与本地化 Help | `normalizeRootArgs()` + `newRootCmd(r, cfg)` + 独立子命令构造（零 `init()`） | `internal/adapter/inbound/cli/cobra_root.go`<br>`internal/adapter/inbound/cli/cobra_help.go`<br>`internal/adapter/inbound/cli/cobra_commands.go`<br>`internal/adapter/inbound/cli/{update,init,uninstall,path,config_lifecycle}_cmd.go`<br>`internal/adapter/inbound/cli/sync.go` | 新增/重构 | 注册 `core`/`lifecycle` 分组；`SilenceUsage: true` + `SilenceErrors: true`；进入 Cobra 前规范化根级 `-p`/`--popup` 转发至 `inspect` 并保留子参数、规范化受支持的旧单横杠长参数（遇 `--` 立即停止、跳过取值型参数值）、拦截 `config --project <subcmd>` 非法前置组合；`--set`/`--unset` 使用 `StringArrayVar`；统一 `cmd.Flags().Changed(...)`；全局持久 `--verbose`；隐藏内部 flag；`SetHelpCommand` 定制 5 语帮助与 `-h` 说明；内置 `completion` 且 `__complete` 不泄漏内部项。 |
| 统一 CLI 人类可读呈现器 | `cliPresenter`（独立 `stdout`/`stderr` 着色检测、语义图标、Tokyo Night 样式、严格安全折叠白名单、`--verbose` 展开、凭据/路径脱敏） | `internal/adapter/inbound/cli/presenter.go`<br>`internal/adapter/inbound/cli/presenter_{update,doctor,lifecycle,config}.go` | 新增 | 复用 `tui.ThemeStyles` 同源色值，消费现有端口 DTO（含 `port.ConfigPatchResult`、`port.ThemeCatalogReport` 等），替代全仓旧 logfmt 输出，覆盖全部非 TUI 文本命令。 |
| 5 语言 CLI 帮助与结果词典 | `EmbedTranslator` + 5 份 `locales/*.json` | `internal/adapter/outbound/i18n/translator.go`<br>`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json` | 扩展 | 支持 `LANGUAGE` 冒号列表、`zh-hant*`/`zh-hans*` 规范化与 `AGENT_HUD_SYSTEM_LOCALE`；补齐 `cli.help.*`、`cli.flag.*`、`cli.err.*`、`cli.out.*` 全量 5 语词条并通过 100% 键一致单测。 |
| `--json` 统一错误信封拦截 | `wantsJSONEnvelope(args)` + `executeCobra()` + `writeJSONError()` | `internal/adapter/inbound/cli/json_error.go`<br>`internal/adapter/inbound/cli/cobra_root.go` | 扩展 | 业务 handler 自行写出报告/错误并设置 `*exitCode` 返回 `nil`；仅 Cobra 框架层错误（未知命令/参数/语法/数量错）落入统一拦截器，按 token 感知 `wantsJSONEnvelope` 决定输出单行 `invalid_args` JSON（stderr 为空，exit `2`）或本地化 stderr 简洁错误 + `--help` 提示（exit `2`）。 |

## 3. 还原要点、安全折叠白名单与模拟边界

- **语义符号与独立流着色**：目标流为 TTY 且 `env["NO_COLOR"] == ""` 且 `TERM != "dumb"` 时，使用 `✓`（`#9ece6a`）、`!`（`#e0af68`）、`✗`（`#f7768e`）、`↑`（`#7aa2f7`）、`–` / `·`（`#7982a9`）与版本高亮 `#7dcfff`；否则对该流剥离全部 `\x1b[` 转义序列。
- **严格安全折叠白名单（仅折叠已确认的无动作正常项，绝不隐藏故障/警告/人工跟进）**：
  - `update`：仅折叠 `PostApplyAction.Status == "skipped"`（非 Windows 同时隐藏 `windows.old_cleanup` 的 `skipped` 项，并在 `Message == Status` 时去复读）；始终展示 `fixed`/`failed`、`post_apply.exec` 失败与 `rep.Error`；主行覆盖全部真实状态：`updated`（`PreviousVersion != ""` 且不同时展示 `vPrev → vCur`；防御性处理 `PreviousVersion == ""` 或同版报告；附属项失败时仍按服务退出码 `0` 标黄警告）、`up_to_date`、`update_available`、`skipped`（`offline`/`cooldown`/`backoff`/`disabled`/`dev_build`/`superseded`）、`post_applied`、`failed`。
  - `doctor`：仅当 `!h.Detected && !h.Wired && !h.ForeignOwner && !h.WireStateDrift && h.SkillStatus != "error" && (h.StatusMessage == "" || h.StatusMessage == "not detected" || h.StatusMessage == "not wired")` 时折叠该未检测宿主；任何宿主 `Inspect` 报错、`ForeignOwner`、`WireStateDrift`、`SkillError`、`SecurityWarnings`、`PublishLockWarning`、`PathGuidance`、`Update.UpdateAvailable`、`Daemon.Warning` 均始终展开。非阻塞告警（配置有效且冒烟通过）保持退出 `0`。
  - `doctor --fix`：仅折叠 `RepairAction.Status == "skipped"`；始终展示 `fixed`/`failed`，daemon 修复如实表达为“已安全关闭旧版进程，下次使用时按新版本启动”（不虚称重启），且结论同时检查 `failedCount` 与 `rep.PostReport.OK`（`!rep.OK` 时即使无 `failed` 动作亦渲染失败摘要并返回 `1`）。
  - `init`：仅折叠未检测且无冲突的宿主；始终展示 `PathResult.OK == false` 告警、`ForeignOwner` 冲突、`PathGuidance` 并将 `SkillStatus == "error"` 脱敏写入 `stderr`。
  - `wire` / `unwire`：`wire` 展示 `RedactPathSensitive(res.SettingsPath)`，对 Pi 同时展示 `RedactPathSensitive(res.Command)`（保留未敏感路径完整字符），`SkillStatus == "error"` 脱敏写入 `stderr`；`unwire` 展示解绑与“已还原原有 statusLine”事实，绝不裸打第三方 `RestoredCommand`。
  - `uninstall`：仅折叠纯 `skipped` 步骤；始终展示 `BlockingReasons`、`RequiresConfirmPurge`、`ManualActionRequired`、`ManualFollowups`、`PreservedPaths` 及 `failed`/`partial_foreign_preserved`/`blocked_by_prior_failure`/`manual_required` 等非平凡状态。
  - `sync`：区分 `--target all` vs `--target pricing|quota`，对缺失目标报错或离线跳过准确呈现。
  - `config`：`apply` 明确区分 `DryRun == true`（演练未落盘）、`Changed == false`（无变更）与已写入；`undo`/`reset` 给出简洁本地化确认；`themes` 输出真实主题色值；`get`/`schema`/`preview` 保持既有机器或专用格式输出。
- **模拟边界**：定稿页中的版本号、路径、PID、宿主状态均为静态演示数据；真实实现消费各 Application Service 返回的结构化 Report，并在最终输出前经 `layout.RedactText` / `layout.RedactPathSensitive` 脱敏。
