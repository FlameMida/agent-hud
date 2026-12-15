# agent-hud 原生生命周期与四端统一命令（agent-native-lifecycle-and-commands）设计

## 目标与成功标准

> 原始需求：路线图子项目 `#4` — `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md`（覆盖原始需求 `#1`：「agent-hud 配置、初始化、诊断、卸载命令流程需要重做，整合到agent内」）。

将 `agent-hud` 的初始化（`init`）、配置（`config`）、诊断自愈（`doctor`）、数据同步（`sync`）与多步可恢复卸载（`uninstall`）重构为确定性无头 `--json` 生命周期引擎，并在 Claude Code、Antigravity CLI（`agy`）、Codex CLI 与 Pi 四端统一收敛到 `/agent-hud <init|config|doctor|uninstall|sync>` 原生交互入口（Pi 同时保留既有表面控制命令并通过 `ctx.ui` 实现零跳出交互），同时完整保留独立终端 Bubble Tea v2 Config Studio / Setup Wizard 作为可选高级模式并提供清晰的二进制稳定路径与 `PATH` 指引。

**成功标准**：
1. 无头 `--json` 引擎：`init --detect/--apply`、`config inspect/apply/themes/preview`（及 `config undo/reset --json`）、`doctor [--fix]`、`uninstall --plan/--apply`、`sync` 在无 TTY 环境下均提供确定性、脱敏、可机读 JSON 契约；既有交互式 `agent-hud setup`、`agent-hud config`、`agent-hud config --wizard` 在非 TTY 下的退出码 `2` 与全部现有测试零回归。
2. 四端原生命令与受管 Skill：`init --apply` / `wire` 将根包单源内嵌的 `skills/agent-hud/SKILL.md` 以三态归属保护同步至已绑定 Claude/Agy/Codex 用户 `skills/` 目录（绝不覆写或删除用户/插件既有文件与符号链接，支持 `--no-skill` 持久化跳过），各端插件清单复用同一份 `SKILL.md` 并通过 `claude plugin validate .`、`agy plugin validate . --strict` 与 Codex 清单测试；Pi 扩展 `/agent-hud` 保留全部 6 个既有命令并新增 5 个原生 `ctx.ui` 生命周期命令与自动补全。
3. 稳定二进制与 `PATH` 指引：`init --apply` 默认将当前运行的独立二进制原子安装/更新至 `<DataDir>/bin/agent-hud[.exe]`（支持 `--no-install-binary` 跳过，绝不自动改写 shell rc 文件）；`init`/`doctor` 明确返回当前路径、稳定路径、`PATH` 命中/遮蔽状态与对应 Shell 可复制配置命令。
4. 多步可恢复安全卸载：复用 `#1` 的 `<DataDir>/wire-state/<host>.json` 与全宿主原始备份，严格实时重检磁盘归属，主槽位被第三方接管时保留第三方配置（含 Codex `tui_extensions_statusline`）并仍精准剥离自有 Hooks/MCP/受管 Skill；新增无条件 OS peer-verified 伴生 Daemon 关停；不可逆清理（cache/config/pi-package/binary 及 `--purge all` 下的 `data_residuals`）按独立开关选择且强制 `--confirm-purge` 二次确认，Phase A 任一步失败严格阻断 Phase B 并保留日志与备份供 `--resume` 恢复，托管二进制仅在最后一步删除。
5. 架构与构建门禁：`internal/arch_test.go`、`pi_embed_arch_test.go`、`CGO_ENABLED=0` 六平台交叉编译、五语词典键集对齐及全部既有测试保持通过。

## 非目标

- **不重设计 HUD 渲染排版、主题调色板、计费账本或配额仲裁逻辑**：这些已由 `#1`/`#2`/`#3` 交付，本特性仅复用其既有服务与契约。
- **不移除或重写独立终端 Bubble Tea v2 TUI**：`agent-hud setup`、`agent-hud config [--project] [--wizard]`、`agent-hud inspect` / `-p` 原样保留，非 TTY 退出码 `2` 契约不可破坏。
- **不自动修改用户 shell 启动脚本（`~/.zshrc`、`~/.bashrc`、`config.fish`、PowerShell Profile）或系统目录（`/usr/local/bin`、`~/.local/bin`）**：仅输出对应 Shell 可复制的 `PATH` 指引。
- **不在 Claude Code 单独维护第二套 `commands/*.md` 子斜杠命令或复制多份 `SKILL.md`**：四端统一 `/agent-hud <subcmd>`，全部渠道共用仓库唯一 `skills/agent-hud/SKILL.md`。
- **不自动删除外部二进制或跨仓库工作区配置**：卸载仅可删除托管 `<DataDir>/bin/agent-hud[.exe]`，严禁删除 `PATH`/包管理器/源码仓/npm 二进制，严禁扫描或删除用户项目中的 `.agent-hud.jsonc`（仅检测当前 `cwd` 并在报告中提醒）。
- **不引入外部 npm 运行依赖或 `postinstall` 脚本**，完全忽略历史分支 `feature/hud-consistency`。

## 关键决策

- **[决策] 四端入口与受管 Skill 同步策略**（用户明确决定 + 代理细化状态枚举与保护口径）：
  - 四端统一 `/agent-hud <init|config|doctor|uninstall|sync>`；`init --apply` / `wire` 在绑定 Claude Code / Agy CLI / Codex CLI 时，将根包 `pi_embed.go` 已内嵌的唯一 `skills/agent-hud/SKILL.md` 同步至对应宿主用户 Skill 目录（`${CLAUDE_CONFIG_DIR:-~/.claude}/skills/agent-hud/SKILL.md`、`${ANTIGRAVITY_SKILLS_DIR:-${AGY_SKILLS_DIR:-~/.gemini/config/skills}}/agent-hud/SKILL.md`、`${CODEX_HOME:-~/.codex}/skills/agent-hud/SKILL.md`），记录于 `wire-state/<host>.json`（`skillPath`/`skillManaged`/`skillSha256`/`skillOptOut`）；Pi 通过离线包 `package.json` 自带 `"skills": ["./skills"]`，状态固定为 `bundled_pi`。
  - **锁定 `SkillStatus` 枚举**（代理选择）：`"bundled_pi"` | `"installed_managed"` | `"outdated_managed"` | `"missing"` | `"skipped_opt_out"` | `"foreign_preserved"` | `"error"`。
  - **保守归属与 `--no-skill` 持久化**（代理选择）：目标路径或父目录为 symlink、非普通文件，或虽为普通文件但 `wire-state/<host>.json` 未以 `skillManaged=true && skillPath==resolvedPath && skillSha256==liveSha` 登记的（即使内容碰巧相同），一律判 `"foreign_preserved"`——绝不覆写也不阻断主绑定，卸载绝不删除；显式传 `--no-skill` 时持久化 `skillOptOut=true`（`doctor` 报 `"skipped_opt_out"`，`doctor --fix` 尊重跳过不强写）；写入 Skill 遇文件系统权限/I/O 错误时不回滚主 `statusLine`/Hooks/MCP 绑定，而是记录 `skillStatus="error"`、`skillError` 与 `skillManaged=false` 供诊断。
- **[决策] 稳定二进制原子安装与只读 `PATH` 指引**（用户明确决定 + 代理细化 `--no-install-binary` 与测试二进制边界）：
  - `init --apply` 默认将当前运行的独立二进制经排他锁 + 临时文件 + SHA-256 校验原子安装/更新至 `<DataDir>/bin/agent-hud[.exe]`，绝不改写 shell rc；`init`/`doctor` 统一输出 `BinaryStatus`（`currentPath`/`stablePath`/`stableExists`/`currentIsStable`/`needsInstall`/`inPath`/`pathResolved`/`stableDirInPath`/`shell`/`pathGuidance`）。
  - 传入 `--no-install-binary` 时跳过复制（`action="skipped"`），宿主绑定优先选用已存在的 `stablePath`，若 `stablePath` 不存在且 `currentPath` 为有效非测试可执行文件则直接绑定 `currentPath` 并在报告中给出 `wiredBinaryPath`；Go `.test` 测试产物在未设置 `AGENT_HUD_TEST_SELF_BINARY` 时静默记 `action="skipped"`（`reason="test_binary"`）并沿用 `stablePath` 保障测试确定性。
- **[决策] Agent 内 `/agent-hud config` 交互深度**（用户明确决定）：四端 Agent 问答与 Pi 原生 `ctx.ui` 菜单覆盖 5 大高频分组（① Preset/主题/图标；② 边距/对齐/路径压缩；③ 语言/指标样式/货币；④ 定价/配额同步/离线与活动保留；⑤ 作用域全局/项目、单宿主覆写与 Undo/Reset）并配零写盘预览；高级逐行模块编排、10 色槽十六进制与 `customSegments` 通过自然语言驱动无头 `config apply` 或引导使用独立终端 `agent-hud config` TUI Config Studio。
- **[决策] `init --apply` 默认宿主集、预检阻断与分步幂等执行**（代理选择）：
  - `--hosts` 省略时默认 `"detected"`，仅选中 `recommendedSelect`（沿用 `wizard.go:130` 口径：`detected && !wired && !foreignOwner`），避免默认初始化因未选中的第三方宿主崩溃；显式指定 `--hosts all` 或 `--hosts <h1,h2>` 时，若目标集中任一宿主为 `ForeignOwner=true` 且不在 `--replace-hosts`，在**任何磁盘写入之前**直接以退出码 `3`（`errorCode="foreign_conflict"`）中止；`--replace-hosts` 包含非目标宿主时退 `2`（`invalid_args`）。
  - 预检通过后按「二进制安装 → 全局 `config.jsonc` → 逐宿主原子绑定 → 只读后检」分步幂等执行（单宿主内部保事务回滚，不承诺跨宿主回滚；中途遇 I/O 错返回退出码 `1`、`errorCode="partial_failure"` 并详报各步结果）；全局 `config.jsonc` 不存在时自动创建含 `$schema` 的默认配置，已存在且未传任何配置项标志时保持零写入（`configAction="unchanged"`）。
- **[决策] `config apply` 乐观锁与补丁 Schema 规则**（代理选择）：
  - `--expected-sha256` 为可选标志（`init --apply` 与 `config apply` 同口径），通过 `flag.Visit` 判定是否显式传入：未传时仅在文件锁内写入；显式传入（含 `--expected-sha256=""` 断言文件尚未创建）时强制比对实时磁盘 SHA-256，不匹配返回退出码 `1`（`errorCode="config_conflict"`）且零写盘。`SKILL.md` 与 Pi 扩展始终先 `config inspect --json` 再传 `--expected-sha256`。
  - `--patch-json` / `--patch-stdin` 互斥，且与 `--set`/`--unset` 互斥（混用退 `2`）；JSON 顶层严格仅允许 `{"set": {...}, "unset": [...]}`（拒未知字段）；`"set"` 键为扁平 dot-path 或 RFC 6901 路径（复用 `config.ParseConfigPath`/`ValidateAndCoerceSet`），值原生支持 JSON 字符串/布尔/精确数字与数组，严格拒绝显式或嵌套 `null` 及整数字段的非精确浮点；拒绝重复键或 `set`/`unset` 重叠键（退 `2`）。
- **[决策] 两阶段日志化可恢复卸载与第三方接管残留清理**（用户明确决定 + 代理细化恢复协议、跨宿主安全护栏与 `data_residuals`）：
  - **Phase A（安全可逆，默认执行，尽力完成全部目标宿主 + Daemon 后统一判定）**：按序执行目标宿主 `UnwireForUninstall` → 无条件 `DaemonShutdownController.Shutdown`。主槽位已被第三方接管时保留第三方 `statusLine`/`status_line_provider` 与 Codex `features.tui_extensions_statusline`，仅严格按三态归属剥离自有 Hooks/MCP/受管 Skill 与失效 `wire-state`。若 Phase A 任一步为 `"failed"`，**严格阻断全部 Phase B 步骤**（标 `"blocked_by_prior_failure"`），保留 `<DataDir>/uninstall-journal.json` 与备份，返回退出码 `1`（`errorCode="partial_failure"`）。
  - **Phase B（显式不可逆，须 `--confirm-purge`）**：4 项独立开关 `--purge-cache` / `--purge-config` / `--purge-pi-package` / `--purge-binary` 及唯一允许值 `--purge all`（等价全选 4 项并开启 `data_residuals`）。执行顺序：`purge.cache` → `purge.pi_package` → `purge.config` → `purge.data_residuals`（仅 `--purge all` 且无遗留需保留第三方备份时移除空 `wire-state/`、`backups/`）→ `purge.binary`（最后一步删除托管 `<DataDir>/bin/agent-hud[.exe]` 及空 `bin/`；Windows 占用标 `"manual_required"` 给删除命令不回滚前序步骤）→ 清理 `uninstall-journal.json` 及空 `<DataDir>`。
  - **跨宿主依赖预检**：当 `--hosts` 为真子集且请求 `--purge-binary`/`--purge all` 时，若其他未选宿主当前仍处于 `Wired=true`，提前以退出码 `2`（`errorCode="active_hosts_depend_on_target"`）阻断；请求 `--purge-pi-package` 而 `pi` 不在 `--hosts` 且仍绑定 `<DataDir>/pi-package/` 时同理阻断。
  - **`--resume` 状态机**：`UninstallJournal` 持久保存原始 `request`（`hosts` 与全部 `purge*` 标志）及步骤状态。无日志时传 `--resume` → 退 `2`（`no_uninstall_journal`）；存在未完成日志时未传 `--resume` 再跑 `--apply` → 退 `2`（`unfinished_uninstall_journal`）；传 `--resume` 且省略 `--hosts`/`--purge*` 时自动继承日志原请求（仍强制 `--confirm-purge`），若显式传入与日志不一致的 `--hosts`/`--purge*` → 退 `2`（`resume_plan_mismatch`）。
- **[决策] 保留既有 `HostSettingsStore.Unwire` 契约与语义化 `WireStateDrift`**（项目既有约束 + 代理选择）：
  - 既有 `agent-hud unwire --host <h>` 与 `HostSettingsStore.Unwire` 继续在主槽位为第三方时返回 `port.ErrForeignStatusLine`（退出码 `3`，保障既有测试零改动），同时补齐受管 Skill 清理、缺失主文件残留清理与 Agy 双文件失败回滚；`UninstallService` 通过非破坏性可选端口 `port.UninstallHostStore.UnwireForUninstall` 执行第三方保留+自有残留剥离。
  - `HostCheck.WireStateDrift` 定义为**语义漂移**（存在 `wire-state/<host>.json` 且实时检测出现 `wired=false` / 非 `owned` / `hooksInstalled && !hooksWired` / `skillManaged && skillStatus != "installed_managed"` / `statusLineCmd` 或 `piPackageSource` 变更），修改无关宿主配置不误报漂移；`doctor --fix` 使用独立 action ID `host.<h>.skill` 并在 `EnsureHooksOnly` / `EnsureManagedSkillOnly` 读改合并 `wire-state/<host>.json`，保障既有 `repair_service_test.go` 与 `doctor_fix_cli_test.go` 断言零破坏。
- **[决策] 统一 `--json` 错误信封、脱敏函数分级与退出码规范**（代理选择，延续 `cli/sync.go` 先例）：
  - 所有无头子命令（`init`、`config inspect/apply/themes/preview/undo/reset`、`doctor`、`uninstall`、`sync`）在参数解析前预扫描 `--json`，参数/校验错误静默 stderr 并向 stdout 写单行 JSON `{"ok":false,"errorCode":"...","error":"..."}`；路径字段一律使用 `layout.RedactPathSensitive`（保留完整合法本地路径，不 48 列截断），错误与提示文本使用 `layout.RedactText`（零凭据/邮箱/`agy-<12hex>` 泄露）。
  - 统一退出码：`0` 成功/只读/离线跳过/仅剩 `manual_required`；`1` 运行期错/乐观锁冲突（`config_conflict`）/部分失败（`partial_failure`）/修复失败；`2` 非法参数/校验失败/配置损坏（含 `config inspect` 返回结构化 `valid=false` 报告）/缺 `--confirm-purge`/无 undo 备份（`no_undo_backup`，对齐 `root.go:743`）/未完成日志冲突/跨宿主依赖阻断/非 TTY 交互 TUI；`3` 未授权第三方宿主冲突（`foreign_conflict`）。
- **[决策] Pi 扩展命令模块化与根包嵌入同步**（项目既有约束 + 代理选择）：Pi 新增 `/agent-hud` 交互命令流拆分为零外部依赖模块 `adapters/pi/commands.ts`，在 `ExtensionDeps` 注入可 mock 的 `execCli`（默认 `node:child_process.execFile`，零 shell 注入），同步登记至 `pi_embed.go` 与 `pi_embed_arch_test.go`；执行 `/agent-hud uninstall` 前先切 `off` 断开 Daemon 防竞态重连。
- **[ADR] [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)**：记录无头 `--json` 生命周期引擎、单源受管 Skill 三态同步、独立 `UnwireForUninstall` 契约与两阶段日志化可恢复卸载的长期架构边界，增补 `ADR-0006`/`ADR-0007`/`ADR-0008`/`ADR-0009`。

## 术语（本特性局部术语）

- **受管技能副本（Managed Skill Copy）**：由 `init`/`wire` 从根包 `PiPackageFS` 同步到 Claude/Agy/Codex 用户 `skills/agent-hud/SKILL.md` 并经 `wire-state` `skillManaged=true` + SHA-256 与非 symlink 三态归属保护的指令文件。_Avoid_：CopiedPrompt、GlobalSkill。
- **卸载日志（UninstallJournal）**：落盘于 `<DataDir>/uninstall-journal.json`（`0600`）的多步卸载状态检查点，持久化原始卸载请求快照与各步骤状态，支撑中断后幂等 `--resume` 恢复并在完成后清理。_Avoid_：UninstallLog、RollbackDB。
- **二进制状态快照（BinaryStatus）**：只读探测值对象，描述当前执行路径、托管稳定路径存在性与版本匹配状态、`PATH` 命中/遮蔽状态及对应 Shell 的可复制 `PATH` 配置指引。_Avoid_：PathInfo。

## 参与者与适用行为

| 参与者 | 入口 | 适用行为与错误路径 |
|---|---|---|
| **Claude Code / Agy / Codex 内置 Agent** | `/agent-hud [init\|config\|doctor\|uninstall\|sync]`（经受管或插件 `skills/agent-hud/SKILL.md` 激活） | 通过宿主的原生多选问答向用户采集选择，仅调用确定性 `agent-hud ... --json` 子命令；遇 `foreign_conflict`（退出码 `3`）向用户展示冲突并显式确认后再传 `--replace-hosts`；遇 `purge_confirmation_required` 单独二次确认后再传 `--confirm-purge`；遇 `config_conflict` 重新 `config inspect --json` 后重试。 |
| **Pi 终端用户** | Pi 内输入 `/agent-hud [子命令]` | 直接由 `adapters/pi/extension.ts` + `commands.ts` 响应：既有 `footer\|below\|above\|off\|status\|reload` 零变化；无参或 `init\|config\|doctor\|sync\|uninstall` 通过原生 `ctx.ui.select/confirm/input/notify` 驱动无头 `--json` 引擎；任意对话取消（`ESC`/`undefined`/`false`）安全中止零写盘；非交互模式（`!ctx.hasUI`）优雅降级为通知与 CLI 指引。 |
| **独立终端用户 / 脚本调用方** | 终端直接执行 `agent-hud <子命令>` | 终端 TTY 下 `agent-hud setup` / `agent-hud config` 继续运行 Bubble Tea v2 向导与 Config Studio；脚本/CI 与 Agent 调用无头 `--json` 引擎获得稳定退出码与结构化 JSON；非 TTY 下 `setup`/`config`/`config --wizard` 保持退出码 `2`。 |

## 方案设计与关键接口

### 1. CLI 公共命令契约

```text
# 初始化探测与执行
agent-hud init --detect [--host all|claude|agy|pi|codex] [--cwd <dir>] [--json]
agent-hud init --apply [--hosts detected|all|none|<h1,h2>] [--replace-hosts <h1,h2>] \
  [--preset <p>] [--theme <t>] [--path-style <s>] [--locale <l>] [--hud-locale <l>] \
  [--icons <i>] [--value-format <v>] [--bar-style <b>] [--currency <c>] \
  [--package-dir <dir>] [--no-install-binary] [--no-skill] \
  [--expected-sha256 <sha>] [--cwd <dir>] [--json]

# 无头配置引擎（与既有 config get/set/unset/undo/reset/schema 及 TTY Studio/Wizard 共存）
agent-hud config inspect [--project] [--cwd <dir>] [--json]
agent-hud config apply [--project] [--cwd <dir>] \
  ([--set k=v ...] [--unset k ...] | --patch-json '<json>' | --patch-stdin) \
  [--expected-sha256 <sha>] [--dry-run] [--json]
agent-hud config themes [--json]
agent-hud config preview [--host <h>] [--width <n>] [--format ansi|uitree] \
  [--preset <p>] [--theme <t>] [--path-style <s>] [--locale <l>] [--hud-locale <l>] \
  [--icons <i>] [--set k=v ...] [--unset k ...] [--project] [--cwd <dir>] [--json]
agent-hud config undo [--project] [--cwd <dir>] [--json]
agent-hud config reset [--project] [--cwd <dir>] [--json]

# 绑定、诊断与同步（复用并增量增强）
agent-hud wire --host <claude|agy|pi|codex> [--package-dir <path>] [--replace] [--no-skill]
agent-hud unwire --host <claude|agy|pi|codex>
agent-hud doctor [--host all|claude|agy|pi|codex] [--fix] [--cwd <dir>] [--json]
agent-hud sync [--target all|quota|pricing] [--scope <key>] [--force] [--offline] [--cwd <dir>] [--json]

# 多步可恢复卸载
agent-hud uninstall --plan [--hosts all|<h1,h2>] [--purge-cache] [--purge-config] \
  [--purge-pi-package] [--purge-binary] [--purge all] [--cwd <dir>] [--json]
agent-hud uninstall --apply [--hosts all|<h1,h2>] [--purge-cache] [--purge-config] \
  [--purge-pi-package] [--purge-binary] [--purge all] [--confirm-purge] [--resume] \
  [--cwd <dir>] [--json]
```

**关键 JSON 载荷摘要**：
- `config inspect --json`：`{ ok, scope, path, exists, valid, errorCode?, error?, rawSha256, hasUndo, editableProfile, effectiveProfile, hostOverrideKeys, securityWarnings }`。
- `init --detect --json`：`{ ok, binary: BinaryStatus, config: { globalPath, globalExists, globalValid, globalError?, rawSha256, effectiveLocale, effectivePreset, effectiveTheme }, hosts: [InitHostCheck], themes, presets, locales, pathStyles }`。
- `init --apply --json`：`{ ok, errorCode?, error?, conflictHosts?, binary: BinaryInstallResult, configAction: "created"|"updated"|"unchanged", configPath, newSha256?, hosts: [InitHostResult], postCheck?: { ok, configValid, smokeRenderOk } }`。
- `uninstall --plan --json`：`{ ok, hasUnfinishedJournal, journalSummary?, requiresConfirmPurge, blockingReasons?, steps: [UninstallStepPlan], manualFollowups: [string] }`。
- `uninstall --apply --json`：`{ ok, errorCode?, error?, runId, resumed, journalPath?, manualActionRequired, steps: [UninstallStepResult], manualFollowups: [string] }`。

### 2. 六边形端口与模块边界（遵守 `internal/arch_test.go`）

- **`internal/port/inbound.go`**（新增用例与 DTO，既有接口签名零破坏）：
  - `InitUseCase`：`Detect(ctx, InitDetectRequest) (InitDetectReport, error)`、`Apply(ctx, InitApplyRequest) (InitApplyReport, int, error)`
  - `ConfigLifecycleUseCase`：`Inspect(cwd string, project bool) (ConfigInspectReport, error)`、`Apply(req ConfigPatchRequest) (ConfigPatchResult, error)`、`Themes() ThemeCatalogReport`、`PreviewDraft(ctx, ConfigPreviewRequest) (ConfigPreviewReport, error)`
  - `UninstallUseCase`：`Plan(ctx, UninstallRequest) (UninstallPlan, error)`、`Apply(ctx, UninstallRequest) (UninstallReport, int, error)`
  - 既有结构体 `omitempty` 增量字段：`DoctorReport.Binary *BinaryStatus`、`HostCheck`/`HostWireStatus` 增 `SkillPath`/`SkillStatus`/`WireStatePresent`/`WireStateDrift`、`WireOptions.SkipSkill bool`、`WireResult` 增 `SkillPath`/`SkillStatus`/`SkillError`。
- **`internal/port/outbound.go`**（非破坏性可选出站端口）：
  - `ConfigPatchStore`：`ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error)`、`HasUndo(targetProject bool, cwd string) bool`（`jsonc.Store` 实现）
  - `BinaryInspector` / `BinaryInstaller`：`InspectBinary(env) BinaryStatus`、`InstallToStable(ctx, env) (BinaryInstallResult, error)`（`adapter/outbound/storage/paths` 实现）
  - `UninstallHostStore`：`InspectWireState(host) (WireStateInfo, error)`、`UnwireForUninstall(host) (HostUninstallResult, error)`、`EnsureManagedSkillOnly(host) (SkillSyncResult, error)`（`settings.JSONSettingsStore` 实现）
  - `DaemonShutdownController`：`Shutdown(ctx) (DaemonShutdownResult, error)`（`daemon.Controller` 实现）
  - `UninstallFileCleaner`：`LoadJournal() (UninstallJournal, bool, error)`、`SaveJournal(UninstallJournal) error`、`RemoveJournal() error`、`InspectPurgeTargets(cwd) PurgeTargetInventory`、`PurgeTarget(target string, opts PurgeOptions) PurgeStepResult`（`adapter/outbound/storage/paths` 实现）
- **`internal/app/`**：`init_service.go`、`uninstall_service.go`、扩展 `config_service.go`/`doctor_service.go`/`repair_service.go`（零 `adapter` 或 `charm.land` 导入）。
- **`internal/adapter/inbound/cli/`**：`init_cmd.go`、`uninstall_cmd.go`、`config_lifecycle_cmd.go`、`json_error.go`、扩展 `root.go`；热路径 `render`/`hook`/`daemon`/`mcp` 维持 `newFastRenderRunner` 零额外启动开销。
- **`adapters/pi/` & `skills/` & 清单**：新建 `adapters/pi/commands.ts` 接入 `adapters/pi/extension.ts`，同步登记 `pi_embed.go` 与 `pi_embed_arch_test.go`；重写 `skills/agent-hud/SKILL.md` 并更新 `.{claude,antigravity,codex}-plugin/*.json`。

## 行为规范（ADDED / MODIFIED）

## ADDED Requirements

### Requirement: 无头初始化探测与分步幂等应用（`agent-hud init`）

`agent-hud init` SHALL 提供只读探测模式（`--detect`）与预检阻断、分步幂等的应用模式（`--apply`），在无 TTY 环境下支持确定性脱敏 `--json` 输出；`--apply` 必须在任何磁盘写入前完成参数、配置锁与显式目标宿主第三方冲突预检，默认原子安装当前独立二进制至 `<DataDir>/bin/agent-hud[.exe]`（除非 `--no-install-binary`），按需创建/合并全局 `config.jsonc` 并绑定目标宿主，且绝不自动修改用户 shell rc 文件。

#### Scenario: 无头探测严格只读并输出二进制与 PATH 指引
- **GIVEN** 隔离环境中仅安装了 Claude 与 Codex 配置目录，`<DataDir>/bin/agent-hud` 尚不存在且不在 `PATH` 中，全局 `config.jsonc` 不存在，无 TTY
- **WHEN** 执行 `agent-hud init --detect --json`
- **THEN** 退出码为 `0`，stdout 为合法 JSON，包含 `binary.stableExists=false`、`binary.inPath=false`、`binary.stableDirInPath=false` 及对应 `SHELL` 的 `pathGuidance`、`hosts` 中 `claude` 与 `codex` 的 `recommendedSelect=true`、`themes` 包含 6 套内置主题，且磁盘上未创建任何配置文件、锁文件或 socket

#### Scenario: 显式目标宿主遇未授权第三方时零写入阻断并返回退出码 3
- **GIVEN** Claude `settings.json` 已有第三方 `statusLine`（`ForeignOwner=true`），Agy 未接线
- **WHEN** 执行 `agent-hud init --apply --hosts claude,agy --theme nord --json`（未传 `--replace-hosts claude`）
- **THEN** 退出码为 `3`，JSON 返回 `ok=false`、`errorCode="foreign_conflict"` 及 `conflictHosts=["claude"]`，且全局 `config.jsonc`、Agy 配置与 Claude 配置均零修改

#### Scenario: 默认 --hosts detected 仅选中推荐宿主并跳过既有第三方宿主
- **GIVEN** Claude `settings.json` 已有第三方 `statusLine`（`ForeignOwner=true`），Agy 存在目录且未接线（`recommendedSelect=true`）
- **WHEN** 执行 `agent-hud init --apply --theme tokyo-night --json`（省略 `--hosts`）
- **THEN** 退出码为 `0`；仅绑定 Agy 并保留 Claude 第三方配置不动；全局 `config.jsonc` 写入 `theme.name="tokyo-night"`；返回报告中 Agy 为 `wired`、Claude 为 `skipped_foreign`

#### Scenario: 初始化应用原子安装稳定二进制、绑定宿主并同步受管 Skill
- **GIVEN** 从临时路径独立可执行文件运行，`--hosts claude,codex --theme tokyo-night --path-style fish`
- **WHEN** 执行 `agent-hud init --apply --hosts claude,codex --theme tokyo-night --path-style fish --json`
- **THEN** 退出码为 `0`；当前可执行文件被原子复制到 `<DataDir>/bin/agent-hud[.exe]` 且 SHA-256 一致；全局 `config.jsonc` 写入 `$schema`、`theme.name="tokyo-night"` 与 `layout.path.style="fish"` 并保留已有注释；Claude 与 Codex 完成绑定并写入受管 `SKILL.md` 与 `wire-state/<host>.json`；JSON 返回 `postCheck.ok=true` 与 `binary.pathGuidance`；用户 `~/.zshrc`/`~/.bashrc` 未被修改

#### Scenario: --no-install-binary 跳过复制并在稳定路径缺失时绑定当前可执行文件
- **GIVEN** `<DataDir>/bin/agent-hud` 尚不存在，用户从 `/custom/bin/agent-hud` 运行初始化
- **WHEN** 执行 `agent-hud init --apply --hosts claude --no-install-binary --json`
- **THEN** 退出码为 `0`，`<DataDir>/bin/agent-hud` 未被创建，`binary.action="skipped"`，Claude `settings.json` 绑定路径为 `/custom/bin/agent-hud` 且报告如实返回 `wiredBinaryPath`

#### Scenario: init 参数缺失或冲突时返回统一 JSON 错误与退出码 2
- **GIVEN** 无 TTY 环境
- **WHEN** 执行 `agent-hud init --json`（缺少 `--detect`/`--apply`）或 `agent-hud init --detect --apply --json`
- **THEN** 退出码为 `2`，stdout 输出 `{"ok":false,"errorCode":"invalid_args","error":"..."}`，stderr 为空

---

### Requirement: 受管用户 Skill 单源三态同步与保护

当对 Claude Code、Agy CLI 或 Codex CLI 执行 `init --apply`、`wire`（未传 `--no-skill`）或 `doctor --fix`（宿主 `owned && wired` 且未 `skillOptOut`）时，系统 SHALL 将根包 `PiPackageFS` 内嵌的唯一 `skills/agent-hud/SKILL.md` 以保守三态归属保护同步至对应宿主用户 `skills/agent-hud/SKILL.md` 并登记于 `wire-state/<host>.json`，绝不覆写或删除符号链接、非普通文件或未登记的既有文件。

#### Scenario: 用户自定义、未登记同内容文件或符号链接 Skill 均受保护
- **GIVEN** `${CLAUDE_CONFIG_DIR}/skills/agent-hud/SKILL.md` 为外部符号链接，且 `${CODEX_HOME}/skills/agent-hud/SKILL.md` 为未在 `wire-state` 登记的既有普通文件（即使内容与内嵌 Skill 相同）
- **WHEN** 依次执行 `agent-hud wire --host claude`、`agent-hud wire --host codex`、`agent-hud doctor --fix` 与 `agent-hud uninstall --apply --hosts claude,codex`
- **THEN** 两次 `wire` 均成功且返回 `skillStatus="foreign_preserved"`；`doctor --fix` 跳过 Skill 写入；`uninstall` 解绑主配置后两处既有 Skill 文件仍原样保留

#### Scenario: --no-skill 持久化跳过且托管 Skill 支持升级更新与干净卸载
- **GIVEN** 用户执行 `agent-hud wire --host claude --no-skill`；另一宿主 Codex 经 `wire --host codex` 写入了旧版受管 `SKILL.md` 并登记于 `wire-state/codex.json`
- **WHEN** 分别运行 `agent-hud doctor --fix --host all --json` 与 `agent-hud uninstall --apply --hosts codex --json`
- **THEN** Claude 在 `doctor` 报 `skillStatus="skipped_opt_out"` 且 `doctor --fix` 跳过不强行写入；Codex 经 `wire-state` 哈希核验后由 `doctor --fix` 更新为新版（独立 action `host.codex.skill="fixed"`），随后 `uninstall` 删除 `SKILL.md` 并移除空的 `skills/agent-hud` 目录

---

### Requirement: 无头配置检查、原子补丁、主题目录与零写盘预览（`agent-hud config inspect/apply/themes/preview`）

`agent-hud config` SHALL 提供无头子命令 `inspect`、`apply`、`themes`、`preview`（及 `undo`/`reset` 的 `--json` 支持），其中 `inspect` 返回目标作用域稀疏配置、合并生效配置、`rawSha256`、`hasUndo` 与安全警告，`apply` 在单次文件锁事务内原子组合 `set` 与 `unset`、保留 JSONC 注释、按显式 `--expected-sha256` 执行乐观锁校验、严守 `ADR-0003` 工作区安全锁并支持零写盘 `--dry-run`。

#### Scenario: config apply 单次事务原子执行 set+unset 并校验显式 SHA-256 乐观锁
- **GIVEN** 全局 `config.jsonc` 含注释且经 `agent-hud config inspect --json` 取得 `rawSha256=S1`
- **WHEN** 执行 `agent-hud config apply --expected-sha256 S1 --set theme.name=nord --set layout.paddingLeft=3 --unset hostOverrides.codex.theme.name --json`
- **THEN** 退出码为 `0`，单次写盘生成一份 `.undo.jsonc`，原有注释保留，JSON 返回 `newSha256 != S1`、`changedKeys` 与 `removedKeys`；随后用旧 `S1` 再次调用 `config apply` 返回退出码 `1`、`errorCode="config_conflict"` 且磁盘文件零改动

#### Scenario: config apply 拒绝非法补丁、工作区 customSegments、混用标志并保证干跑零写盘
- **GIVEN** 工作区目录 `ws` 下无 `.agent-hud.jsonc`
- **WHEN** 分别执行：(1) `config apply --project --cwd ws --patch-json '{"set":{"customSegments.bad.command":"echo hi"}}' --json`；(2) `config apply --patch-json '{"set":{"layout.paddingLeft":3.5},"extra":1}' --json`；(3) `config apply --patch-json '{"set":{"theme.name":"nord"}}' --set theme.icons=ascii --json`；(4) `config apply --project --cwd ws --patch-json '{"set":{"theme.name":"capsule"}}' --dry-run --json`
- **THEN** 前三次调用均退出码 `2`（`validation_error` / `invalid_args`）且零写盘；第四次退出码 `0`、`dryRun=true` 返回有效预览配置且磁盘上未创建 `.agent-hud.jsonc` 或锁文件

#### Scenario: config inspect 损坏配置与 config undo 无备份返回确定性结构化错误
- **GIVEN** 全局 `config.jsonc` 含语法损坏且无 `.undo.jsonc`
- **WHEN** 分别执行 `agent-hud config inspect --json` 与 `agent-hud config undo --json`
- **THEN** `config inspect --json` 退出码 `2`，输出 `ok=false`、`valid=false`、`errorCode="corrupt_config"`、`hasUndo=false` 及脱敏错误；`config undo --json` 退出码 `2`，输出 `{"ok":false,"errorCode":"no_undo_backup","error":"..."}`

#### Scenario: config themes 与 config preview 提供零写盘主题目录与草稿渲染
- **GIVEN** 全局配置为默认 `default` 主题，无 TTY
- **WHEN** 执行 `agent-hud config themes --json` 与 `agent-hud config preview --host codex --format uitree --set theme.name=tokyo-night --width 120 --json`
- **THEN** `config themes` 返回全部 6 套内置主题（含色值、默认分隔符及 preset/pathStyle/locale/metrics 枚举）；`config preview` 退出码为 `0`，返回合法 Codex `UiTree` JSON 与 `plainLines` 文本预览，且磁盘配置零修改

---

### Requirement: 无条件安全伴生 Daemon 关停

`port.DaemonShutdownController` SHALL 提供无版本门控的 `Shutdown(ctx)` 方法，沿用 `ADR-0009` 的 `daemon-upgrade.lock` 锁序、协商式 IPC `shutdown`（先回 `ok` 再退出）及仅对已验证旧版 v1 的四重 OS peer-cred 校验，确保卸载时可靠停止任意版本的运行中伴生 Daemon（包括同版本与 `dev` 构建）并清理死 socket，且永不误杀非 `agent-hud daemon` 进程。

#### Scenario: 同版本或 dev 构建伴生 Daemon 在卸载时经 IPC 优雅退出并清理套接字
- **GIVEN** 当前同版本（或 `"dev"` 版本）`agent-hud daemon` 正在监听隔离 socket 并有待刷盘账本数据
- **WHEN** 调用 `DaemonShutdownController.Shutdown(ctx)`
- **THEN** Daemon 收到 IPC `shutdown`、先回写 `ok`、在关闭预算内刷盘并退出，socket 文件被清理，返回 `action="shutdown"` 与 `method="ipc_shutdown"`

#### Scenario: 死 socket 自动清理且非 agent-hud daemon 进程严禁误杀
- **GIVEN** 场景 A 为残留死 Unix socket 文件；场景 B 为协议异常或未通过四重 OS peer-cred / `argv[1]=="daemon"` 校验的普通进程监听测试端点
- **WHEN** 分别调用 `DaemonShutdownController.Shutdown(ctx)`
- **THEN** 场景 A 删除死 socket 返回 `action="removed_stale_socket"`；场景 B 不发送任何终止信号、目标进程保持存活并返回 `action="failed"`

---

### Requirement: 两阶段日志化可恢复安全卸载（`agent-hud uninstall --plan/--apply`）

`agent-hud uninstall` SHALL 提供严格只读的 `--plan` 预览模式与持久化日志（`<DataDir>/uninstall-journal.json`）驱动的两阶段 `--apply` 模式：Phase A 尽力完成全部目标宿主解绑（主槽位归第三方时保留第三方槽位与 Codex `tui_extensions_statusline`，仍按三态归属剥离自有 Hooks/MCP/受管 Skill）与无条件停 Daemon；Phase B 仅在通过跨宿主依赖预检、显式指定分项 `--purge-*`（或 `--purge all`）且附加 `--confirm-purge`、且 Phase A 零失败时按 `cache → pi_package → config → data_residuals(仅 --purge all) → binary` 顺序执行，且绝不自动删除外部二进制或工作区 `.agent-hud.jsonc`。

#### Scenario: 卸载计划严格只读并识别第三方保留、外部二进制与工作区配置
- **GIVEN** Claude 已接线、Codex `status_line_provider` 已被用户切换为第三方但 `[mcp_servers.agent-hud]` 仍归属 `agent-hud`、当前 `cwd` 存在 `.agent-hud.jsonc`
- **WHEN** 执行 `agent-hud uninstall --plan --purge all --cwd <cwd> --json`
- **THEN** 退出码为 `0`，stdout 返回完整有序步骤清单、`requiresConfirmPurge=true`、Codex 步骤标注第三方 `status_line_provider` 将被保留而自有 MCP 将被移除、`manualFollowups` 提醒存在工作区 `.agent-hud.jsonc`；磁盘上未写入 `uninstall-journal.json` 或修改任何文件

#### Scenario: 缺少 --confirm-purge 或局部 --hosts 破坏其他在用宿主时零写入阻断
- **GIVEN** Claude 与 Agy 均已绑定至 `<DataDir>/bin/agent-hud`
- **WHEN** 分别执行：(1) `agent-hud uninstall --apply --purge-cache --json`（缺 `--confirm-purge`）；(2) `agent-hud uninstall --apply --hosts claude --purge-binary --confirm-purge --json`（Agy 仍依赖托管二进制）
- **THEN** (1) 退出码 `2`、`errorCode="purge_confirmation_required"`；(2) 退出码 `2`、`errorCode="active_hosts_depend_on_target"`；两次调用均零磁盘修改

#### Scenario: 第三方接管主槽位时保留第三方配置并精准清理自有残留
- **GIVEN** Agy `settings.json` 的 `statusLine` 已被用户改为第三方命令，但 `hooks.json` 含自有 `"agent-hud"` 与第三方 `"orca-status"`；Codex `config.toml` 的 `status_line_provider` 为第三方且 `tui_extensions_statusline = true`，同时存在自有 `[mcp_servers.agent-hud]`
- **WHEN** 执行 `agent-hud uninstall --apply --hosts agy,codex --json`
- **THEN** 退出码为 `0`；Agy 第三方 `statusLine` 与 `"orca-status"` 完整保留，仅移除自有 `hooks.json["agent-hud"]`、自有受管 Skill 与 `wire-state/agy.json`；Codex 第三方 `status_line_provider` 与 `tui_extensions_statusline = true` 完整保留，仅移除自有 `[mcp_servers.agent-hud]`、自有受管 Skill 与 `wire-state/codex.json`；两宿主均记 `status="partial_foreign_preserved"`

#### Scenario: Phase A 尽力执行、单步失败阻断 Phase B 并通过 --resume 严格恢复
- **GIVEN** Claude 与 Agy 均已接线，将 Claude `settings.json` 目录临时设为只读，同时请求 `--purge all --confirm-purge`
- **WHEN** (1) 首次运行 `agent-hud uninstall --apply --purge all --confirm-purge --json`；(2) 未带 `--resume` 直接重试 `agent-hud uninstall --apply --json`；(3) 恢复 Claude 目录可写后执行 `agent-hud uninstall --apply --resume --confirm-purge --json`
- **THEN** (1) 退出码 `1`（`partial_failure`），Agy 已解绑、Claude 记 `failed`、Phase B 全步记 `blocked_by_prior_failure`，缓存/配置/`pi-package`/托管二进制与 `uninstall-journal.json` 完好保留；(2) 退出码 `2`（`unfinished_uninstall_journal`）拒绝覆盖未完成日志；(3) 自动继承日志计划，退出码 `0`，Agy 幂等跳过，Claude 解绑成功，随后按序完成 `cache → pi_package → config → data_residuals → binary`（托管二进制最后删除且外部二进制未受影响），最终清除 `uninstall-journal.json`

---

### Requirement: Pi 扩展原生 `ctx.ui` 生命周期命令与安全卸载断连

`adapters/pi/extension.ts` 与 `adapters/pi/commands.ts` SHALL 为 `/agent-hud` 命令注册参数补全，保留全部既有表面控制子命令（`footer|below|above|off|status|reload`），并新增 `init`、`config`、`doctor`、`sync`、`uninstall` 及无参交互菜单，通过原生 `ctx.ui.select`/`confirm`/`input`/`notify` 驱动无头 `--json` 引擎；取消任意对话零写盘，执行 `uninstall --apply` 前必须先将 Pi 表面切为 `off` 断开 Daemon。

#### Scenario: Pi /agent-hud config 通过原生 ctx.ui 分组菜单应用配置并刷新 HUD
- **GIVEN** Pi TUI 模式运行且已挂载 `footer` 表面，用户执行 `/agent-hud config`
- **WHEN** 用户在 `ctx.ui.select` 依次选择「Preset & Theme」→ `tokyo-night` →「Apply」
- **THEN** 扩展调用 `agent-hud config inspect --json`、`config themes --json`、`config apply --expected-sha256 <sha> --set theme.name=tokyo-night --json`，通知成功并立即触发 HUD 重绘；若用户在任意 `select`/`confirm` 按取消返回 `undefined`/`false`，则零写盘直接退出

#### Scenario: Pi /agent-hud uninstall 二次确认后先断连 Daemon 再执行卸载
- **GIVEN** Pi TUI 模式已连接活跃 Daemon，用户执行 `/agent-hud uninstall`
- **WHEN** 用户先确认 Phase A、勾选清理缓存并通过独立二次 `ctx.ui.confirm` 确认不可逆删除
- **THEN** 扩展在调用 `agent-hud uninstall --apply --purge-cache --confirm-purge --json` 之前先执行 `off`（`disconnectClient()`、卸载 footer/widget 并清定时器），随后通知卸载结果与任何手动后续指引；若二次确认返回 `false`，则仅执行用户确认的范围或不执行删除

#### Scenario: Pi 无交互 UI 或缺失二进制时优雅降级不抛异常
- **GIVEN** Pi 处于 `mode="print"`（`ctx.hasUI=false`）或二进制路径解析返回 `null`
- **WHEN** 调用 `/agent-hud` 或 `/agent-hud doctor`
- **THEN** 不抛未捕获异常，不调用不存在的 `ctx.ui.select`，仅通过 `ctx.ui.notify` 输出可读用法或二进制安装路径指引；既有 `/agent-hud footer|below|above|off|status|reload` 全部行为保持不变

---

### Requirement: 统一结构化 Agent Skill 与四端插件清单同步

`skills/agent-hud/SKILL.md` SHALL 定义 Claude Code / Agy / Codex 统一 `/agent-hud <init|config|doctor|uninstall|sync>` 路由与原生多选问答流程，严格基于无头 `--json` 引擎而非手改配置文件，强制第三方冲突确认与卸载二次确认，并明确引导独立终端 `agent-hud config` TUI Config Studio 与 `PATH` 指引；各宿主插件清单同步更新元信息与推荐提示词并通过官方校验器。

#### Scenario: 单源 SKILL.md 与四端插件清单通过自动化与官方校验
- **GIVEN** 已更新 `skills/agent-hud/SKILL.md`、`.claude-plugin/*.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json` 及 `pi_embed.go`
- **WHEN** 执行 `pi_embed_arch_test.go`、`codex_manifest_test.go`、`state_and_manifest.test.ts`、`claude plugin validate .` 与 `agy plugin validate . --strict`
- **THEN** 全部测试与校验均通过，内嵌 `PiPackageFS` 包含 `adapters/pi/commands.ts` 与最新版 `skills/agent-hud/SKILL.md`，保留 `--host codex` / `/statusline` / `agent-hud mcp` 锚点且零违禁旧文案

## MODIFIED Requirements

### Requirement: 既有单宿主绑定（`agent-hud wire`）— 增量支持受管 Skill 同步、`--no-skill` 与非致命 Skill 写入降级

`HostSettingsStore.WireWithOptions` 与 `agent-hud wire --host <h>` SHALL 保持全部既有四宿主绑定、三态冲突退出码 `3`、Hooks 安装、Pi 离线包提取与原始备份回滚契约，同时新增可选 `--no-skill`（`WireOptions.SkipSkill`）：对 Claude/Agy/Codex 默认在主绑定成功后同步单源受管 `SKILL.md` 并在 `WireResult` 与 `wire-state/<host>.json` 返回 `skillPath`/`skillStatus`（遇既有未登记文件或 symlink 记 `foreign_preserved`，遇目录权限错误记 `skillStatus="error"` 且不回滚主绑定，传 `--no-skill` 持久化 `skillOptOut=true`）。

#### Scenario: wire 遇受管 Skill 目录只读时保留主绑定并报告 skillStatus="error"
- **GIVEN** Claude `settings.json` 可写，但 `${CLAUDE_CONFIG_DIR}/skills` 目录设为只读
- **WHEN** 执行 `agent-hud wire --host claude`
- **THEN** `statusLine` 与 Claude Hooks 正常写入并保留，返回 `skillStatus="error"` 与脱敏 `skillError`，`wire-state/claude.json` 中 `skillManaged=false`

---

### Requirement: 环境诊断与安全自愈（`agent-hud doctor [--fix]`）— 增量输出二进制/PATH 状态、Skill 状态与语义漂移，并以独立 action 安全修复受管 Skill

`DoctorService.Diagnose` SHALL 保持严格只读（`ReadOnly: true, SkipSnapshot: true`）与既有 `OK` 判定逻辑（`ConfigValid && SmokeRenderOK`），在 `DoctorReport` 中增量输出 `binary`（路径字段经 `layout.RedactPathSensitive` 处理，含稳定路径与对应 Shell `PATH` 指引），在每项 `HostCheck` 中增量输出 `skillPath`、`skillStatus`、`wireStatePresent` 与语义化的 `wireStateDrift`；`RepairService.Repair`（`doctor --fix`）SHALL 保持不隐含 `--replace`、不自动接线未选宿主红线，对 `owned && wired` 且 `skillStatus` 为 `missing` 或 `outdated_managed` 的 Claude/Agy/Codex 宿主以独立 action ID `host.<h>.skill` 执行幂等修复与后置验证，读改合并 `wire-state/<host>.json`，跳过 `foreign_preserved` 与 `skipped_opt_out`。

#### Scenario: doctor 只读报告稳定路径/PATH 与语义漂移，doctor --fix 独立修复缺失受管 Skill 且与既有 Hooks 修复互不干扰
- **GIVEN** Agy 已绑定但缺 Hooks 且缺受管 `SKILL.md`、Claude 绑定正常仅用户改过无关 `settings.json` 字段、Codex 未绑定、`<DataDir>/bin/agent-hud` 不在 `PATH` 中
- **WHEN** 先执行 `agent-hud doctor --host all --json`，再连续两次执行 `agent-hud doctor --fix --host all --json`
- **THEN** `doctor` 退出码 `0` 零写盘，报告 `binary.inPath=false`、`binary.pathGuidance != ""`、Claude `wireStateDrift=false`、Agy `skillStatus="missing"`、Codex `wired=false`；首次 `doctor --fix` 同时产生 `host.agy.hooks="fixed"` 与 `host.agy.skill="fixed"` 且保留 Codex `skipped`；第二次 `doctor --fix` 全部 action 均为 `skipped`

---

### Requirement: 既有单宿主解绑（`agent-hud unwire`）— 同步清理受管 Skill 与缺失文件残留，并修复 Agy 双文件错误处理

`HostSettingsStore.Unwire`（`agent-hud unwire --host <h>`）SHALL 保持主槽位为第三方时返回 `port.ErrForeignStatusLine`（CLI 退出码 `3`）的既有契约，同时在正常解绑路径中：按三态归属清理自有受管 `SKILL.md`；当 Agy `unwireAgyHooks` 写入失败时回滚已改动的 `settings.json`（及删除的备份）并向上返回错误而非静默忽略；当宿主主配置文件已不存在时清理遗留的 `wire-state/<host>.json`（及 Pi `pi-wire.json`）与自有受管 Skill。

#### Scenario: Agy unwire 双文件失败时原子回滚 settings.json 且不吞错
- **GIVEN** Agy `settings.json` 与 `hooks.json` 均已绑定，随后将 `hooks.json` 所在目录设为只读
- **WHEN** 执行 `Unwire("agy")`
- **THEN** 返回非空错误，`settings.json` 恢复为调用前原始内容且 `wire-state/agy.json` 保持一致未被误删

---

### Requirement: 独立终端 TUI 与非 TTY 兼容性保留（`agent-hud setup` / `agent-hud config`）— 明确与无头引擎共存边界

`agent-hud setup`、`agent-hud config [--project] [--wizard]` 及 `agent-hud inspect`/`-p` SHALL 完整保留 Bubble Tea v2 / Huh v2 交互体验与既有非 TTY 行为（`setup`、无子命令 `config`、`config --wizard` 在非 TTY 下返回退出码 `2` 且零写盘，`config --project --wizard` 互斥返回 `2`，损坏配置阻断打开返回 `2`），仅在非 TTY 提示信息中同时指向新无头命令 `agent-hud init --detect/--apply` 与 `agent-hud config inspect/apply`。

#### Scenario: 非 TTY 下交互式 setup/config 保持退出码 2 且不干扰新增无头子命令
- **GIVEN** 非 TTY 标准输入输出
- **WHEN** 分别运行 `agent-hud setup`、`agent-hud config`、`agent-hud config --wizard` 与 `agent-hud config inspect --json`
- **THEN** 前三者均返回退出码 `2` 且零次启动 TUI、零写盘；`agent-hud config inspect --json` 返回退出码 `0` 并输出有效 JSON

## 风险与边缘情况

1. **Windows 运行中自删限制**：Windows 禁止删除正在执行的 `.exe` 文件。`uninstall --apply --purge-binary --confirm-purge` 必须将 `purge.binary` 置于最后一步；若 `os.Remove` 遇 Windows 文件占用错误，绝不回滚已成功解绑的宿主或清理完的缓存，而是将该步标为 `manual_required`、清理 `uninstall-journal.json` 并在 `manualFollowups` 给出精确单行删除命令（返回退出码 `0` 且 `manualActionRequired: true`）。
2. **Agy 双路径分离（settings vs skills/hooks）**：Agy CLI 配置在 `~/.gemini/antigravity-cli/settings.json`，而全局 Hooks 与全局 Skills 在 `~/.gemini/config/{hooks.json,skills/}`；测试必须同时支持 `HOME` 隔离及 `ANTIGRAVITY_SKILLS_DIR`/`AGY_SKILLS_DIR` 覆盖，绝不污染本机真实 `~/.gemini/config/`。
3. **Pi 并发重连与卸载竞态**：在 Pi 内运行 `/agent-hud uninstall` 前，必须由 `adapters/pi/commands.ts` 同步切至 `off` 停定时器并 `disconnectClient()`，避免卸载停 Daemon 期间被 Pi 自动重连拉起。
4. **外部 `PATH` 二进制遮蔽稳定路径**：`BinaryStatus` 同时报告 `inPath`、`pathResolved` 与 `stableDirInPath`，当外部 `/usr/local/bin/agent-hud` 遮蔽托管稳定路径时清晰提示用户，避免升级假生效。
5. **脱敏函数分级**：所有 `--json` 输出中，路径字段一律经 `layout.RedactPathSensitive` 脱敏（保留完整合法本地路径，绝不 48 列截断），错误与描述文本经 `layout.RedactText` 脱敏（剥离凭据/令牌/邮箱/`agy-<12hex>`），绝不暴露 `AccountEmailHash`。
