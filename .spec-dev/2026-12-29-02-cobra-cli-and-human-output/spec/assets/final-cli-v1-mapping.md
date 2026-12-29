# final-cli-v1 界面约定摘要、组件映射表与还原要点

## 1. 项目界面约定摘要

- **技术栈与架构**：Go 1.27（`CGO_ENABLED=0` 静态单二进制），DDD 六边形端口适配器架构；CLI 入站适配器位于 `internal/adapter/inbound/cli/`，引入 `github.com/spf13/cobra v1.10.2`（及直接依赖 `github.com/spf13/pflag v1.1.0`），遵守 `internal/arch_test.go`（`internal/` 下严禁 `func init()`，全显式构造函数装配）。
- **视觉与样式复用**：复用仓库已有的 `charm.land/lipgloss/v2 v2.1.1`、`github.com/charmbracelet/x/term v0.2.2`、`github.com/rivo/uniseg` 及 `internal/adapter/inbound/tui/theme.go` Tokyo Night 语义色盘（`#9ece6a` ok / `#e0af68` warn / `#f7768e` critical / `#7aa2f7` accent / `#7dcfff` cyan / `#7982a9` muted / `#e6ebf5` text）。非 TTY 管道或 `NO_COLOR` / `TERM=dumb` 时强制零 ANSI 转义码纯文本降级。
- **5 语言国际化与系统语言探测**：复用 `internal/adapter/outbound/i18n`（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`，单测强制 100% 键一致）；扩展 `ResolveLocale` 支持 `LANGUAGE` 冒号列表及进程入口非热路径 OS 兜底（Windows `GetUserDefaultLocaleName` / macOS 系统首选语言，经内部 env 键透传以保隔离单测确定性）。
- **渲染档位与已知偏差**：定稿 [final-cli-v1.html](final-cli-v1.html)（SHA-256 `6747d4905c1b35d868908c1f62159e5e6e30037b4ac2a76642c26c965bc2b96e`，独立内联单文件无外链）采用浏览器等宽终端模拟器**等价演示**。已知偏差：
  1. 浏览器等宽字体与真实终端（iTerm2/Kitty/Windows Terminal）在 CJK 字距与列对齐上存在微小渲染差异；实现按 `rivo/uniseg` 东亚宽做列对齐。
  2. 原型中 `NO_COLOR` 模式以浅灰单色视觉模拟真实终端默认前景色；真实实现在非 TTY 或 `NO_COLOR`/`TERM=dumb` 时不输出任何 `\x1b[` ANSI 转义序列。
  3. 原型语言切换演示 `zh-CN` / `en` / `ja` 三语；真实实现覆盖全部 5 语（含 `zh-TW` / `ko`），且受 5 语言键一致性单测守卫。

## 2. 组件映射表

| 原型区域 | 项目组件与职责 | 源码路径 | 类型 | 说明 |
|---|---|---|---|---|
| 入口快慢分流与系统语言探测 | `main()` + `detectOSLocale()` + `cli.Run()` | `cmd/agent-hud/main.go`<br>`cmd/agent-hud/locale_{windows,darwin,other}.go`<br>`internal/adapter/inbound/cli/root.go` | 扩展 | 仅非热路径且 POSIX 语言变量全空时探测 OS 语言；`render`/`hook`/`-v`/`--version` 极速直通，`daemon`/`mcp` 维持 `newFastRenderRunner` 及 AST 守卫。 |
| Cobra 命令树、分组、隐藏项与本地化 Help | `newRootCmd(r, env, locale, stdout, stderr)` + 拆分各命令构造文件（零 `init()`） | `internal/adapter/inbound/cli/cobra_root.go`<br>`internal/adapter/inbound/cli/{update,init,uninstall,path,sync,config_lifecycle,doctor,wire,misc}_cmd.go` | 新增/重构 | 注册 `core` / `lifecycle` 分组；设 `SilenceUsage: true` + `SilenceErrors: true`；兼容根级 `-p`/`--popup` 与 `-v`/`--version`；全局持久 `--verbose`；隐藏 `render`/`hook`/`daemon`/`mcp` 及内部 flag；全量 5 语 Help/Usage 模板与公开 flag 说明；内置 `completion`。 |
| 统一 CLI 人类可读呈现器 | `cliPresenter`（TTY/`NO_COLOR` 判断、语义图标、Tokyo Night 样式、skipped 折叠、`--verbose` 展开、凭据/路径脱敏） | `internal/adapter/inbound/cli/presenter.go`<br>`internal/adapter/inbound/cli/presenter_{update,doctor,lifecycle,config}.go` | 新增 | 替代全仓散落的 logfmt `fmt.Fprintf`，覆盖 `update`、`doctor`、`doctor --fix`、`path`、`init`、`wire`、`unwire`、`sync`、`uninstall`、`config inspect\|apply\|themes\|undo\|reset`。 |
| 5 语言 CLI 帮助与结果词典 | `EmbedTranslator` + 5 份 `locales/*.json` | `internal/adapter/outbound/i18n/translator.go`<br>`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json` | 扩展 | 支持 `LANGUAGE` 与内部 OS 兜底键；补齐 `cli.help.*`、`cli.flag.*`、`cli.out.*` 全量 5 语词条并通过 100% 键一致单测。 |
| `--json` 统一错误信封拦截 | `executeCobra()` + `writeJSONError()` | `internal/adapter/inbound/cli/json_error.go`<br>`internal/adapter/inbound/cli/cobra_root.go` | 扩展 | `pflag` 解析错或参数校验错在 `--json` 模式下 stderr 保持空、stdout 输出单行 `{"ok":false,"errorCode":"invalid_args","error":"..."}` 并退 `2`；人类模式输出本地化简洁错误 + `--help` 提示并退 `2`。 |

## 3. 还原要点与模拟边界

- **语义符号与着色**：TTY 下使用 `✓`（`#9ece6a`）、`!`（`#e0af68`）、`✗`（`#f7768e`）、`↑`（`#7aa2f7`）、`–` / `·`（`#7982a9`）；版本强调色 `#7dcfff`；非 TTY 或 `NO_COLOR`/`TERM=dumb` 保留符号与结构缩进但剥离全部 ANSI 转义码。
- **`update` 展示规则**：主行根据 `PreviousVersion` 与 `CurrentVersion` 区分升级（`vX → vY`）与同版重装（`vX`）；非 Windows 平台自动过滤状态为 `skipped` 的 `windows.old_cleanup`；当 `Action.Message == Action.Status`（如 `skipped`/`skipped`）时去复读；默认折叠全部 `skipped` 项为单行汇总并提示 `--verbose`，有 `fixed`/`failed` 项时始终显式展开。
- **`doctor` 与生命周期命令规则**：`doctor` 按「运行环境 / 宿主接入」两段呈现，异常项附下一行 `→` 可执行修复命令；未检测宿主默认折叠为单行提示并在 `--verbose` 下全量展开；`doctor --fix` / `uninstall` / `init` 同样优先突出实际变更与告警，折叠无动作跳过项。
- **模拟边界**：定稿页中的版本号、路径、PID、宿主状态均为静态演示数据；真实实现消费各 Application Service 返回的结构化 Report（并在输出前统一经过 `layout.RedactText` / `layout.RedactPathSensitive` 脱敏）。
