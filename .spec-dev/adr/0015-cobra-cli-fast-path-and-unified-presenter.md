# ADR-0015: 热路径直通的零 `init()` Cobra 命令树与统一多语言 CLI Presenter

**Status**: Accepted (2026-12-29)

*本 ADR 增补 [ADR-0001](0001-go-hexagonal-core-with-host-shims.md)（Go 六边形核心与 AST 边界）、[ADR-0006](0006-charm-v2-tui-optimistic-jsonc-and-session-snapshots.md)（Charm v2 视觉令牌与非 TTY 契约）及 [ADR-0013](0013-cross-platform-managed-path-and-silent-self-update.md)（无头 `--json` 生命周期与退出码契约），完整保留 `CGO_ENABLED=0` 静态单二进制、零 `func init()` 边界、热路径 `newFastRenderRunner` 隔离、全部既有命令名/`--json` 单行错误信封与 `0/1/2/3` 退出码契约。*

随着 `agent-hud` 扩展到 18 个一级命令及多级 `config`/`path` 子命令，继续以手写 `switch` + 零散 `flag.FlagSet` 维护 CLI 导致 `cli/root.go` 膨胀超 1,700 行、缺失根级 `--help`、usage 文案与实现漂移、内部命令/参数向普通用户裸露，且各命令直接打印 logfmt 调试字段造成输出晦涩难懂。若将全部命令无差别交给标准全局 `init()` Cobra 树，则会违反 `internal/arch_test.go`、破坏 `render`/`hook`/`daemon`/`mcp` 热路径零开销隔离与单横杠 `-host` 兼容性，且 Cobra 本身无法改善人类可读输出。决定：

1. **采用双层热路径直通 + 显式构造 Cobra 命令树**：引入纯 Go 的 `github.com/spf13/cobra v1.10.2` 与直接依赖 `github.com/spf13/pflag v1.1.0`（不引入 `viper`），所有命令通过 `newRootCmd` 与独立子命令构造函数装配（零包级可变全局命令、零 `func init()`）。`cli.Run` 与 `Runner.Run` 双层入口均在进入 Cobra 之前直接分派 `render`（保留既有 stdlib `flag` 解析、兼容 `-host` 单横杠、恒退出 `0`）、`hook`（100ms 预算、恒退出 `0`）、`daemon`、`mcp`（维持 `newFastRenderRunner` AST 守卫与运行时零 Cobra 构造）及精确 1 参 `-v`/`--version`/`version`；这 4 个内部命令不注册为 Cobra 可执行子命令，从而天然不在 `--help` 与 `__complete` 中暴露，亦杜绝 `--verbose render` 绕过热路径。进入 Cobra 前执行 token 感知的规范化与位置守卫：将根级 `-p`/`--popup`（含前置 `--verbose`）转发为 `inspect` 并保留其后续子参数；对既有单横杠长参数做遇 `--` 即停且跳过取值型参数值的精确兼容；对 `config`（首参数为非帮助 flag 时仅允许合法交互参数且禁止后接任何子命令/位置参数）与 `path`（首参数须为 `status`/`install`/`uninstall` 或帮助）实施严格位置守卫，杜绝 `config --cwd ... reset`、`config --json=true undo`、`path --json=true uninstall` 等触发误写。公开命令按 `core` 与 `lifecycle` 分组并隐藏内部 flag，通过 `SetHelpCommand` 与 `SilenceUsage: true` + `SilenceErrors: true` 严格区分业务 handler 自处理错误与框架层错误（含前置规范化/位置守卫错误、Cobra 解析错与 `Args` 错，统一经 `strconv.ParseBool` 驱动的 `wantsJSONEnvelope` 守护 `--json` 单行错误信封与退出码），并内置 `completion`。
2. **建立双流统一多语言 CLI Presenter 与非热路径系统语言自动探测**：在 `internal/adapter/inbound/cli/` 新增统一 `cliPresenter` 复用 `lipgloss/v2`、`tui/theme.go` Tokyo Night 色盘与 5 语言 `i18n`，接收独立 `stdout`/`stderr` 并按目标流分别探测 TTY 与 `NO_COLOR != ""` / `TERM=dumb` 降级（不复用 TUI 双端 `isInteractiveTTY`，不影响 `render`/`preview`/`config preview`），按正向安全折叠白名单仅折叠确认良性无动作项（未知/异常/第三方保护项默认展开），提供全局持久 `--verbose` 展开明细；将空串与 `"auto"` 统一视为未指定语言，扩展 `i18n.ResolveLocale` 支持 `LANGUAGE` 冒号列表（跳过 `C`/`POSIX` 变体）、`zh-hant*`/`zh-hans*` 规范化与 `AGENT_HUD_SYSTEM_LOCALE` 兜底（由 `cmd/agent-hud/main.go` 仅对非热路径、非版本快捷入口且有效语言变量全空时探测，隔离单元测试），且 CLI 帮助语言解析仅只读加载全局配置（不碰调用方工作区 CWD，保留 `inspect` 的 `NoWorkspace` 隔离）。

被否方案：
- **继续沿用标准库 `flag` 手写帮助与路由**：18 个命令与嵌套子命令的分组帮助、隐藏项与 Shell 补全需持续手写维护且极易漂移。
- **使用 Cobra 官方包级全局变量 + `func init()` 模板，或让 `Runner.Run` 将热路径经由 Cobra 路由**：前者违反 `internal/arch_test.go` 禁止 `init()` 红线并破坏并发测试隔离；后者会令 `render`/`daemon`/`mcp` 在热路径上构造 Cobra 树破坏性能隔离。
- **引入 `spf13/viper` 接管配置**：会破坏 `ADR-0003` 依赖 `hujson` 的无损注释 JSONC 读写与 SHA-256 乐观锁契约。
