# ADR-0015: 热路径直通的零 `init()` Cobra 命令树与统一多语言 CLI Presenter

**Status**: Accepted (2026-12-29)

*本 ADR 增补 [ADR-0001](0001-go-hexagonal-core-with-host-shims.md)（Go 六边形核心与 AST 边界）、[ADR-0006](0006-charm-v2-tui-optimistic-jsonc-and-session-snapshots.md)（Charm v2 视觉令牌与非 TTY 契约）及 [ADR-0013](0013-cross-platform-managed-path-and-silent-self-update.md)（无头 `--json` 生命周期与退出码契约），完整保留 `CGO_ENABLED=0` 静态单二进制、零 `func init()` 边界、热路径 `newFastRenderRunner` 隔离、全部既有命令名/`--json` 单行错误信封与 `0/1/2/3` 退出码契约。*

随着 `agent-hud` 扩展到 18 个一级命令及多级 `config`/`path` 子命令，继续以手写 `switch` + 零散 `flag.FlagSet` 维护 CLI 导致 `cli/root.go` 膨胀超 1,700 行、缺失根级 `--help`、usage 文案与实现漂移、内部命令/参数向普通用户裸露，且各命令直接打印 logfmt 调试字段造成输出晦涩难懂。若将全部命令无差别交给标准全局 `init()` Cobra 树，则会违反 `internal/arch_test.go`、破坏 `render`/`hook`/`daemon`/`mcp` 热路径零开销隔离与单横杠 `-host` 兼容性，且 Cobra 本身无法改善人类可读输出。决定：

1. **采用热路径直通 + 显式构造 Cobra 命令树**：引入纯 Go 的 `github.com/spf13/cobra v1.10.2`（`pflag v1.1.0`，不引入 `viper`），所有命令通过 `newRootCmd` 与独立子命令构造函数装配（零包级可变全局命令、零 `func init()`）；`cli.Run` 入口继续对 `render`（兼容 `-host` 单横杠、恒退出 `0`）、`hook`（100ms 预算、恒退出 `0`）与 `-v`/`--version` 直接短路，对 `daemon`/`mcp` 维持 `newFastRenderRunner` 分派并在 Cobra 树中标记为 `Hidden: true`；公开命令按 `core` 与 `lifecycle` 分组并隐藏内部 flag，设 `SilenceUsage: true` + `SilenceErrors: true` 统一守护人类简洁错误提示与 `--json` 单行错误信封，并内置 `completion`。
2. **建立统一多语言 CLI Presenter 与系统语言自动探测**：在 `internal/adapter/inbound/cli/` 新增统一 `cliPresenter` 复用 `lipgloss/v2`、`tui/theme.go` Tokyo Night 色盘与 5 语言 `i18n`（非 TTY 或 `NO_COLOR`/`TERM=dumb` 零 ANSI 降级，默认折叠无动作跳过项与未检测宿主，提供全局 `--verbose` 展开明细）；扩展 `i18n.ResolveLocale` 支持 `LANGUAGE` 与进程入口非热路径 OS 系统语言兜底（通过内部 env 键隔离单元测试），覆盖全部 5 语 `--help`（命令、分组、模板、公开 flag）与执行结果文本。

被否方案：
- **继续沿用标准库 `flag` 手写帮助与路由**：18 个命令与嵌套子命令的分组帮助、参数位置混排、隐藏项与 Shell 补全需持续手写维护且极易漂移。
- **使用 Cobra 官方包级全局变量 + `func init()` 模板**：违反 `internal/arch_test.go` 禁止 `init()` 红线并破坏并发测试隔离。
- **引入 `spf13/viper` 接管配置**：会破坏 `ADR-0003` 依赖 `hujson` 的无损注释 JSONC 读写与 SHA-256 乐观锁契约。
