# agent-hud 原生生命周期与四端统一命令（agent-native-lifecycle-and-commands）设计

## 目标与成功标准

> 原始需求：路线图子项目 `#4` — `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md`（覆盖原始需求 `#1`：「agent-hud 配置、初始化、诊断、卸载命令流程需要重做，整合到agent内」）。

将 `agent-hud` 的初始化（`init`）、配置（`config`）、诊断自愈（`doctor`）、数据同步（`sync`）与多步可恢复卸载（`uninstall`）重构为确定性无头 `--json` 生命周期引擎，并在 Claude Code、Antigravity CLI（`agy`）、Codex CLI 与 Pi 四端统一收敛到 `/agent-hud <init|config|doctor|uninstall|sync>` 原生交互入口（Pi 同时保留既有表面控制命令并通过 `ctx.ui` 实现零跳出交互），同时完整保留独立终端 Bubble Tea v2 Config Studio / Setup Wizard 作为可选高级模式并提供清晰的二进制稳定路径与 `PATH` 指引。

**成功标准**：
1. 无头 `--json` 引擎：`init --detect/--apply`、`config inspect/apply/themes/preview`（及 `config undo/reset --json`）、`doctor [--fix]`、`uninstall --plan/--apply`、`sync` 在无 TTY 环境下均提供确定性、经递归输出投影脱敏的机读 JSON 契约；既有交互式 `agent-hud setup`、`agent-hud config`、`agent-hud config --wizard` 在非 TTY 下的退出码 `2` 与全部现有测试零回归。
2. 四端原生命令与受管 Skill：`init --apply` / `wire` 在统一宿主锁序下将根包单源内嵌的 `skills/agent-hud/SKILL.md` 以保守三态归属同步至已绑定 Claude/Agy/Codex 用户 `skills/` 目录（绝不覆写或删除用户/插件既有文件与符号链接，支持 `--no-skill` 持久化跳过），各端插件清单复用同一份 `SKILL.md` 并通过 `claude plugin validate .`、`agy plugin validate . --strict`、版本同步检查与 Codex/Pi 清单测试；Pi 扩展 `/agent-hud` 保留全部 6 个既有命令并新增 5 个原生 `ctx.ui` 生命周期命令与自动补全，任意取消零写盘、冲突禁自动提交、卸载全程阻断重连。
3. 稳定二进制与 `PATH` 指引：`init --apply` 默认将当前运行的独立二进制原子安装/更新至 `<DataDir>/bin/agent-hud[.exe]`（支持 `--no-install-binary` 跳过并在可识别文件名下回退绑定，绝不自动改写 shell rc 文件）；`init`/`doctor` 明确返回当前路径、稳定路径、`PATH` 命中/遮蔽状态与对应 Shell 可复制配置命令。
4. 多步可恢复安全卸载：复用并补全 `#1` 的 `<DataDir>/wire-state/<host>.json` 与全宿主原始备份（含 Pi 原始包源快照），基于独立只读 `HostDependencySnapshot` 执行跨宿主依赖预检，受 `<DataDir>/uninstall.lock` 互斥与 `<DataDir>/uninstall-journal.json`（含步骤执行前 `in_progress` 检查点）保护；主槽位被第三方接管时保留第三方配置（含 Codex `tui_extensions_statusline` 与未消费备份字段）并仍精准剥离自有 Hooks/MCP/受管 Skill；无条件伴生 Daemon 关停通过 `<CacheDir>/daemon-live.lock` 确认完整退出与刷盘结束；Phase B 按有限精确白名单且校验 XDG 目录重合/包含后在 `--confirm-purge` 下执行，Phase A/B 任一硬失败或日志落盘失败立即阻断后续不可逆步骤，托管二进制最后删除。
5. 架构与构建门禁：`internal/arch_test.go`、`pi_embed_arch_test.go`、`CGO_ENABLED=0` 六平台交叉编译、五语词典键集对齐及全部既有测试保持通过。

## 非目标

- **不重设计 HUD 渲染排版、主题调色板、计费账本或配额仲裁逻辑**：这些已由 `#1`/`#2`/`#3` 交付，本特性仅复用其既有服务与契约。
- **不移除或重写独立终端 Bubble Tea v2 TUI**：`agent-hud setup`、`agent-hud config [--project] [--wizard]`、`agent-hud inspect` / `-p` 原样保留，非 TTY 退出码 `2` 契约不可破坏。
- **不自动修改用户 shell 启动脚本（`~/.zshrc`、`~/.bashrc`、`config.fish`、PowerShell Profile）或系统目录（`/usr/local/bin`、`~/.local/bin`）**：仅输出对应 Shell 可复制的 `PATH` 指引。
- **不在 Claude Code 单独维护第二套 `commands/*.md` 子斜杠命令或复制多份 `SKILL.md`**：四端统一 `/agent-hud <subcmd>`，全部渠道共用仓库唯一 `skills/agent-hud/SKILL.md`。
- **不自动删除外部二进制、用户自定义 `locales/` 或跨仓库工作区配置**：卸载仅可按有限受管白名单清理，严禁删除 `PATH`/包管理器/源码仓/npm 二进制，严禁扫描或删除用户项目中的 `.agent-hud.jsonc`（仅检测当前 `cwd` 并在报告中提醒）。
- **不引入外部 npm 运行依赖或 `postinstall` 脚本**，完全忽略历史分支 `feature/hud-consistency`。

## 关键决策

- **[决策] 四端入口、受管 Skill 锁序状态机与 Pi 原始包源快照**（用户明确决定 + 代理细化）：
  - 四端统一 `/agent-hud <init|config|doctor|uninstall|sync>`；`init --apply` / `wire` 将根包 `pi_embed.go` 已内嵌的唯一 `skills/agent-hud/SKILL.md` 同步至 Claude（`${CLAUDE_CONFIG_DIR:-~/.claude}/skills/agent-hud/SKILL.md`）、Agy（`${ANTIGRAVITY_SKILLS_DIR:-${AGY_SKILLS_DIR:-~/.gemini/config/skills}}/agent-hud/SKILL.md`）、Codex（`${CODEX_HOME:-~/.codex}/skills/agent-hud/SKILL.md`）；Pi 固定为 `bundled_pi`。
  - **统一宿主事务锁序**：主配置文件锁 →（Agy `hooks.json.lock`）→ Skill 目录锁（仅确认父目录非 symlink 后获取 `<skillsRoot>/agent-hud.lock`）→ 归属记录锁（`<DataDir>/wire-state/<host>.lock`）。严禁吞掉 `writeWireState` / `removeWireState` 错误；新建 Skill 后若写 `wire-state` 失败须回滚删除该新建 Skill 文件。
  - **分离建模归属、偏好与诊断结果**：`WireStateRecord` 分别记录归属（`skillPath`/`skillManaged`/`skillSha256`）、用户偏好（`skillOptOut`）与最近一次同步诊断（`skillLastStatus`/`skillLastError`）。锁定 7 值 `SkillStatus` 枚举：`"bundled_pi"` | `"installed_managed"` | `"outdated_managed"` | `"missing"` | `"skipped_opt_out"` | `"foreign_preserved"` | `"error"`。
    - 目标文件或父目录为 symlink、非普通文件，或虽为普通文件但 `wire-state` 未以 `skillManaged=true && skillPath==resolvedPath && skillSha256==liveSha` 登记的，一律判 `"foreign_preserved"`（不覆写、不阻断主绑定、卸载不删）。
    - 已登记的受管 Skill 升级写入遇权限/I/O 错时，**保留原有 `skillManaged=true` 与旧 `skillSha256` 不丢失归属依据**，仅置 `skillLastStatus="error"` / `skillLastError` 并在 `wire` 文本模式向 stderr 输出非致命告警；首次安装遇权限错则 `skillManaged=false`、`skillLastStatus="error"` 且不回滚主绑定。
    - 传 `--no-skill` 持久化 `skillOptOut=true`（不删除已有受管文件，`doctor` 报 `skipped_opt_out`，`doctor --fix` 跳过）；后续不带 `--no-skill` 再次执行 `wire` / `init --apply` 时清零 `skillOptOut=false` 并恢复同步。
  - **Pi 原始包源快照（补齐 `#1` 前置前提）**：`backups/pi-wire.json`（`piWireRecord`）增量记录 `action`（`"added"|"migrated_legacy_npm"|"replaced_source"|"reused_existing"`）、`originalEntries []json.RawMessage` 与 `originalIndex int`。`unwire` / `UnwireForUninstall` 在 `action=="replaced_source"` 时原位恢复 `originalEntries`（完整保对象过滤字段 `skills`/`extensions`）；在 `added`、`migrated_legacy_npm`（绝不恢复已失效 404 的 `npm:agent-hud`）、`reused_existing` 或旧版无 `action` 记录时安全移除匹配 `agent-hud` 项并保留其余全部包。
- **[决策] 稳定二进制原子安装、回退约束与只读 `PATH` 指引**（用户明确决定 + 代理细化）：
  - `init --apply` 默认将当前运行的独立二进制（通过 `paths.NewBinaryManager` 构造选项注入测试替身，**生产代码不读环境变量替身**）经排他锁 + 兄弟临时文件 + SHA-256 核验原子安装/更新至 `<DataDir>/bin/agent-hud[.exe]`，绝不改写 shell rc；若 `paths.DataDir(env)` 为空则 fail-closed 拒绝安装与删除（绝不操作相对路径 `"agent-hud"`）。
  - `BinaryStatus` 独立输出 `currentPath`、`stablePath`、`stableExists`、`currentIsStable`、`needsInstall`、`inPath`、`pathResolved`、`stableDirInPath`、`pathShadowed`（`inPath && stableDirInPath && pathResolved != stablePath`）、`shell` 与 `pathGuidance`。
  - 传入 `--no-install-binary` 时跳过复制（`action="skipped"`）：若 `stablePath` 已存在且可执行则绑定 `stablePath`；若 `stablePath` 不存在，仅当 `currentPath` 基名符合 `isAgentHUDBinaryToken`（`agent-hud` / `agent-hud.exe`）时回退绑定 `currentPath`（若为 `agent-hud-darwin-arm64` 等发行包文件名且稳定路径缺失，返回退出码 `2` `validation_error`，防止绑定后被 `ownership.go:134` 误判为第三方）；Go `.test` 二进制在未注入测试替身时静默 `action="skipped"`（`reason="test_binary"`）并沿用 `stablePath`。`doctor --fix` 的 `EnsureHooksOnly` 优先从该宿主当前已拥有 `statusLine` 提取有效二进制路径再回落至 `stablePath`。
- **[决策] `init --apply` 预检与并发执行一致性边界**（代理细化）：
  - 省略 `--hosts` 默认 `"detected"`（仅选中 `recommendedSelect = detected && !wired && !foreignOwner`，安全跳过第三方宿主）；显式 `--hosts all` 或 `<h1,h2>` 时，若目标集中任一宿主为 `ForeignOwner=true` 且不在 `--replace-hosts`，在**只读预检阶段（零锁、零写盘）**直接返回退出码 `3`（`errorCode="foreign_conflict"`）；`--replace-hosts` 含非目标宿主退 `2`（`invalid_args`）。
  - 执行阶段按「二进制安装 → 全局 `config.jsonc`（持锁复检 `CheckSHA256`）→ 逐宿主绑定（持宿主锁复检三态归属）→ 只读后检」分步幂等提交（单宿主内部保事务回滚，不承诺跨资源回滚）：若预检之后发生并发外部修改导致配置锁冲突或宿主变为第三方，绝不覆写冲突目标，返回对应退出码（配置冲突 `1` `config_conflict` / 并发第三方冲突 `3` `foreign_conflict` / I/O 失败 `1` `partial_failure`）并在报告中精确列出已提交与未提交步骤。全局 `config.jsonc` 不存在时创建含 `$schema` 的默认配置，已存在且未传配置标志时零写盘（`configAction="unchanged"`）。
- **[决策] Agent 内 `/agent-hud config` 深度、`config apply` 候选校验与预览投影**（用户明确决定 + 代理细化）：
  - Agent 问答与 Pi 原生 `ctx.ui` 覆盖 5 大高频分组 + 零写盘预览；高级逐行编排、10 色槽十六进制与 `customSegments` 经自然语言驱动 `config apply` 或引导至独立终端 `agent-hud config` TUI Config Studio。
  - `--expected-sha256` 可选（`flag.Visit` 区分未传与显式空串 `""`）；`--patch-json` / `--patch-stdin`（限 256 KiB）互相互斥且与 `--set`/`--unset` 互斥；使用原始 JSON 词法/AST 扫描拒绝重复键、未知顶层字段（仅允许 `set`/`unset`）、规范化路径别名与父子路径重叠、递归 `null` 及整数字段非精确浮点（兼容 JSONC 既有精确整数如 `1.0`/`1e0`/`2.4e1` 并保留 `json.Number` 精度）。
  - **候选配置双层校验与事务保护**：`--dry-run` 与正式提交共用候选配置构建逻辑——先做目标作用域稀疏 `ValidateProfile`，再安全合并全局/工作区对照层并校验合并后基础与 `hostOverrides` 有效阈值（如 `warn <= critical`）；若打包字节与原文件完全一致则零写盘不覆盖 `.undo.jsonc`；首次创建文件不写空 `.undo.jsonc`（`undoAvailable=false`）；正式写入目标文件失败时回滚恢复先前 `.undo.jsonc` 内容。`jsonc.Store.Undo` 无备份时包装哨兵错误 `port.ErrNoUndoBackup`。
  - **`config preview` 真实合并与跨格式纯文本投影**：基于 `ApplyPatch{DryRun: true}` 生成的**已合并生效候选 Profile**（保留全局基线叠加工作区与草稿补丁）调用 `PreviewUseCase`；当 `--format uitree` 时，以完全相同的候选 Profile 与样例额外渲染一份 ANSI 并剥离 SGR 生成真实 HUD `plainLines`（合法空帧 `"null"` 返回空切片 `[]`），绝不对 UiTree JSON 字符串做 ANSI 剥离。
- **[决策] 无条件安全 Daemon 关停与完整退出证明**（用户明确决定 + 代理细化）：
  - 版本仲裁例外**严格限定于显式卸载路径**（`port.DaemonShutdownController.Shutdown`），普通升级与 `doctor --fix` 继续沿用 `ADR-0009` 的 `ShutdownIfOutdated`。
  - `daemon.Server.Run` 在监听成功后至 `RunShutdownCoordinator` + `cleanupSock()` 全部结束前全程持有 `<CacheDir>/daemon-live.lock`（PID+token）。
  - `Shutdown(ctx)` 持 `daemon-upgrade.lock`（不锁 `daemon-start.lock`），显式返回 4 类语义状态：`"not_running"`（仅当确认端点不存在且无活 `daemon-live.lock`）、`"shutdown"`（IPC `shutdown` 收到 `ok` ACK 或 POSIX 已通过四重 OS peer-cred 校验的 legacy v1 终止后，验证 `!Probe.Running`、**`daemon-live.lock` 已释放/死亡** 且已知对端 PID 已退出，确保刷盘完毕）、`"removed_stale_socket"`（死 socket 已删且无活 `daemon-live.lock`）、`"failed"`（拨号权限/超时错误、Windows 旧版 v1 `errPeerCredUnsupported` fail-closed、非 `agent-hud daemon` 进程、或退出超时/刷盘未结束）。仅前三者允许卸载进入 Phase B，`"failed"` 严格阻断 Phase B 并给出人工指引。
- **[决策] 两阶段互斥日志化可恢复卸载、依赖快照、精确白名单与 Codex/Agy 完整恢复矩阵**（用户明确决定 + 代理细化）：
  - **跨宿主依赖快照（替代健康指标 `Wired`）**：`UninstallHostStore.InspectHostDependencies(host)` 返回独立只读 `HostDependencySnapshot{Host, ProbeComplete, ProbeError, ReferencesManagedBinary, ReferencesCurrentBinary, ReferencesManagedPiPackage, BoundBinaryPaths, ActiveArtifacts}`（独立检查主槽位、Hooks、MCP、Pi `packages[]`；任一解析失败置 `ProbeComplete=false` 按 fail-closed 阻断依赖该目标的 purge）。首次执行、Phase B 开始前与 `--resume` 均重新探测。
  - **互斥锁与检查点日志**：`UninstallService.Apply` 全程持有 `<DataDir>/uninstall.lock`（互斥并发卸载）；`<DataDir>/uninstall-journal.json`（`schemaVersion: 1`, `0600`）原位原子保存不可变 `request` 与每步 `pending → in_progress → done|skipped|partial_foreign_preserved|manual_required|failed|blocked_by_prior_failure` 检查点；任意日志写盘失败立即中止后续操作并退 `1`。
  - **Phase A 尽力执行与第三方保留矩阵**：
    - Agy：`settings.json.lock → hooks.json.lock` 先读双文件与双备份再提交；`statusLine` 第三方时保留不动，独立按归属剥离 `hooks.json["agent-hud"]`（保 `"orca-status"`）与受管 Skill；双文件二阶段写失败完整回滚已改首文件与备份并向上报回滚错误；`unwireAgyHooks` 非 `os.ErrNotExist` 读错一律报错不吞错。
    - Codex：独立判定 `providerOwnership`、`mcpOwnership` 与 `featurePrevious`（`absent|false|true`）：`provider` 自有时恢复原 provider（含 `"default"`）并按三态恢复 `features.tui_extensions_statusline`（若用户在绑定后已手改 feature 则仅当现值为 `true` 才按原态恢复）；`provider` 第三方时保留 `status_line_provider` 与 `features.tui_extensions_statusline` 原样不动；`mcp` 自有时删除并按需恢复 `replacedMcpTableRaw`（保留远程 `url` 第三方 MCP）；部分恢复仅消费已恢复字段，**保留 `codex-statusline.json` 中尚未消费的备份字段**而非整份删除；写前必过 `BurntSushi/toml` 二次校验。
    - 既有 `HostSettingsStore.Unwire`（`agent-hud unwire --host <h>`）维持主槽位第三方返 `port.ErrForeignStatusLine`（退出码 `3`）契约不变。
  - **Phase B 门控、有限白名单与 XDG 重合保护**：
    - Phase A 任一步 `"failed"` → 全部 Phase B 标 `"blocked_by_prior_failure"`，退 `1` 保留日志与备份；Phase B 自身任一步 `"failed"` → 立即中止后续 Phase B 步骤（严禁继续删二进制），退 `1` 保留日志供 `--resume`。
    - `--resume` 状态机：无日志退 `2`（`no_uninstall_journal`）；有未完成日志未传 `--resume` 退 `2`（`unfinished_uninstall_journal`）；传 `--resume` 省略标志继承日志原请求（仍强制 `--confirm-purge`），传冲突标志退 `2`（`resume_plan_mismatch`）；恢复执行时对已标 `"done"` 的宿主仍重检实时磁盘后置条件（若期间被用户重新接线则自动重新解绑）。
    - **有限受管白名单（严禁盲删整目录）**：
      - `purge.cache`：仅删 `<CacheDir>` 下受管子项 `buckets/`、`hooks/`、`sessions/`、`cost-state/`、`sync-state/`、`quota-snapshot*.json*`、`pricing-catalog.json*`、`daily-cost*.json*`、`daemon.sock`、`daemon-start.lock`、`daemon-upgrade.lock`、`daemon-live.lock`、`.tmp-*`。
      - `purge.pi_package`：仅删 `<DataDir>` 下 `pi-package/`、`pi-package.prev/`、`pi-package.stage-*`、`pi-package.lock`。
      - `purge.config`：仅删 `<ConfigDir>` 下精确受管项 `config.jsonc`、`config.undo.jsonc`、`config.jsonc.lock`、`.agent-hud-cfg-*` 及严格匹配 `^config\.corrupt-\d+-[0-9a-f]{4}\.jsonc$` 的文件（保留用户自定义配置副本与 `locales/` 并报告）。
      - `purge.data_residuals`（仅 `--purge all`）：仅当全部 4 宿主均无剩余依赖且无保留备份时清理 `wire-state/`、`backups/`。
      - `purge.binary`（最后一步）：仅删非 symlink 的托管 `<DataDir>/bin/agent-hud[.exe]` 及空 `bin/`；**仅对确认的 Windows 正在运行二进制文件占用错误**（通过独立平台谓词判定）标 `"manual_required"` 并给精确删除命令（退出码 `0`、`manualActionRequired=true`），普通权限或 I/O 错误标 `"failed"`（退出码 `1`，保留日志）。
      - **XDG 重合/包含检查**：清理前解析 `ConfigDir`/`CacheDir`/`DataDir` 规范真实路径，若存在重合或父子包含，严格按逐文件白名单执行且仅移除与当前目标对应且非其他受保护目标的文件，目录仅在真正为空且不被未选目标占用时 `os.Remove`。
- **[决策] 统一递归输出脱敏边界与逐命令退出码决策表**（代理细化）：
  - 所有生命周期命令内部操作始终使用未经展示脱敏的真实路径/配置值；**仅在最终序列化/通知输出边界**生成展示副本，递归脱敏全部字符串（路径字段经 `layout.RedactPathSensitive`，文本/错误/配置自由串如 `customSegments.*.command`/标签/`hostOverrides`/告警/日志摘要经 `layout.RedactText` 并清除任何内部 `agy-<12hex>`/`AccountEmailHash`）。
  - **逐命令退出码决策表**（不再以单一宽泛规则覆盖既有命令）：
    - `init`：`0` 成功/只读 `--detect`；`1` `config_conflict`/运行期错/`partial_failure`；`2` `invalid_args`/`validation_error`/`corrupt_config`；`3` `foreign_conflict`。
    - `config inspect/apply/themes/preview/undo/reset`：`0` 成功/`dryRun`；`1` `config_conflict`/运行期错；`2` `invalid_args`/`validation_error`/`corrupt_config`（`inspect` 同时输出 `valid=false, hasUndo` 结构化体）/`no_undo_backup`；非 TTY 交互 `setup`/`config`/`config --wizard` 恒为 `2`。
    - `doctor [--fix]`：保持既有契约（`0` 健康或全部修复且后检通过；`1` `!OK` 或损坏配置无法恢复或任一 action `failed`；`2` 非法标志/非法 `--host`）。
    - `sync`：保持 `#2` 既有契约（`0` 成功/跳过/缓存命中/配置异常 fail-closed 离线；`1` 目标失败或服务不可用；`2` 非法参数/组合；完整保留 `--config`/`--host`/`--background`）。
    - `uninstall`：`0` 成功/`--plan`/仅剩确认的 Windows 锁定 `manual_required`；`1` `partial_failure`/锁争用/日志写错/Daemon 关停失败/Phase B 硬失败；`2` `invalid_args`/`purge_confirmation_required`/`active_hosts_depend_on_target`/`no_uninstall_journal`/`unfinished_uninstall_journal`/`resume_plan_mismatch`。
- **[决策] Pi 扩展并发安全、严格取消零写盘与工作区对齐**（用户明确决定 + 代理细化）：
  - `adapters/pi/commands.ts` 零外部依赖，纳入 `pi_embed.go`、`pi_embed_arch_test.go`（含违禁旧文案检查）与 `pi_embed_wire_test.go` 提取完整性验证；导出名统一为 `AGENT_HUD_SUBCOMMANDS`。
  - 每次调用 CLI 始终显式传 `--cwd <ctx.cwd>` 并同步子进程 `env.PWD = ctx.cwd`（消除继承陈旧 `PWD` 导致的项目配置错读）。
  - **严格取消零写盘与冲突重确认**：任意 `ctx.ui.select`/`confirm`/`input` 取消（`undefined`/`false`）立即中止当前操作、保持原 HUD 表面状态、**零写命令调用**；卸载提供明确选项区分「仅解绑宿主并停服（Phase A）」与「解绑并清理本地数据（Phase A + Phase B）」，后者再经独立二次确认，拒绝二次确认即整体中止；遇 `config_conflict` 时重查最新配置并展示变更提示，**严禁无条件自动重提交**，须由用户再次确认。
  - **卸载期并发独占门禁**：`extension.ts` 维护 `uninstalling` 状态，在卸载执行前切换 `off` 并锁闭 `mountSurface`/`scheduleRender`/`dispatchRender`/`reload`/`session_start`/并发命令，防止卸载期间重新拉起 Daemon；结束后无论成败均停留在 `off` 并释放锁（失败时提示重试或 `/agent-hud reload`）。
- **[ADR] [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)**：记录上述长期架构边界与被否方案。

## 术语（本特性局部术语）

- **受管技能副本（Managed Skill Copy）**：由 `init`/`wire` 从根包 `PiPackageFS` 同步到 Claude/Agy/Codex 用户 `skills/agent-hud/SKILL.md` 并经 `wire-state` `skillManaged=true` + SHA-256 与非 symlink 三态归属保护的指令文件。_Avoid_：CopiedPrompt、GlobalSkill。
- **卸载日志（UninstallJournal）**：落盘于 `<DataDir>/uninstall-journal.json`（`0600`）的多步卸载事务检查点，在 `<DataDir>/uninstall.lock` 保护下持久化不可变请求快照与各步骤 `in_progress`/终态记录，支撑中断后幂等 `--resume` 恢复并在完成后清理。_Avoid_：UninstallLog、RollbackDB。
- **宿主依赖快照（HostDependencySnapshot）**：卸载预检使用的只读逐宿主引用视图，独立报告主槽位、Hooks、MCP、Pi `packages[]` 对受管二进制与托管 Pi 包的实际引用及探测完整性（`ProbeComplete`），区别于健康指标 `Wired`。_Avoid_：WiredFlag。
- **二进制状态快照（BinaryStatus）**：只读探测值对象，描述当前执行路径、托管稳定路径存在性与版本匹配状态、`PATH` 命中与遮蔽（`pathShadowed`）状态及对应 Shell 的可复制 `PATH` 配置指引。_Avoid_：PathInfo。

## 参与者与适用行为

| 参与者 | 入口 | 适用行为与错误路径 |
|---|---|---|
| **Claude Code / Agy / Codex 内置 Agent** | `/agent-hud [init\|config\|doctor\|uninstall\|sync]`（经受管或插件 `skills/agent-hud/SKILL.md` 激活） | 通过宿主的原生多选问答向用户采集选择，仅调用确定性 `agent-hud ... --json` 子命令；遇 `foreign_conflict`（退出码 `3`）向用户展示冲突并显式确认后再传 `--replace-hosts`；遇 `purge_confirmation_required` 单独二次确认后再传 `--confirm-purge`；遇 `config_conflict` 重新 `config inspect --json` 并向用户确认差异后再提交。 |
| **Pi 终端用户** | Pi 内输入 `/agent-hud [子命令]` | 直接由 `adapters/pi/extension.ts` + `commands.ts` 响应：既有 `footer\|below\|above\|off\|status\|reload` 零变化；无参或 `init\|config\|doctor\|sync\|uninstall` 通过原生 `ctx.ui.select/confirm/input/notify` 驱动无头 `--json` 引擎（同步 `cwd`/`PWD`/`--cwd`）；任意对话取消安全中止零写盘；配置冲突禁自动重提交；卸载全程持有 `uninstalling` 独占门禁阻断重连；非交互模式（`!ctx.hasUI`）优雅降级为通知与 CLI 指引。 |
| **独立终端用户 / 脚本调用方** | 终端直接执行 `agent-hud <子命令>` | 终端 TTY 下 `agent-hud setup` / `agent-hud config` 继续运行 Bubble Tea v2 向导与 Config Studio；脚本/CI 与 Agent 调用无头 `--json` 引擎获得逐命令确定退出码与递归脱敏 JSON；非 TTY 下 `setup`/`config`/`config --wizard` 保持退出码 `2`。 |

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

# 绑定、诊断与同步（复用并增量增强；完整保留既有 sync 标志）
agent-hud wire --host <claude|agy|pi|codex> [--package-dir <path>] [--replace] [--no-skill]
agent-hud unwire --host <claude|agy|pi|codex>
agent-hud doctor [--host all|claude|agy|pi|codex] [--fix] [--cwd <dir>] [--json]
agent-hud sync [--target all|quota|pricing] [--scope <key>] [--config <path>] \
  [--cwd <dir>] [--host <id>] [--force] [--background] [--offline] [--json]

# 多步可恢复卸载
agent-hud uninstall --plan [--hosts all|<h1,h2>] [--purge-cache] [--purge-config] \
  [--purge-pi-package] [--purge-binary] [--purge all] [--cwd <dir>] [--json]
agent-hud uninstall --apply [--hosts all|<h1,h2>] [--purge-cache] [--purge-config] \
  [--purge-pi-package] [--purge-binary] [--purge all] [--confirm-purge] [--resume] \
  [--cwd <dir>] [--json]
```

**关键扁平 JSON 契约摘要**（所有布尔诊断字段均显式序列化不加 `omitempty`）：
- `config inspect --json`：`{ ok, scope, path, exists, valid, errorCode?, error?, rawSha256, hasUndo, editableRaw?, editableProfile, effectiveProfile, hostOverrideKeys, securityWarnings }`（`editableRaw`/`editableProfile`/`effectiveProfile` 均在输出边界递归脱敏）。
- `init --detect --json`：`{ ok, binary: BinaryStatus, config: { globalPath, globalExists, globalValid, globalError?, rawSha256, effectiveLocale, effectivePreset, effectiveTheme }, hosts: [InitHostCheck], themes, presets, locales, pathStyles }`。
- `init --apply --json`：`{ ok, errorCode?, error?, conflictHosts?, binary: BinaryInstallResult(内联扁平含 action/reason/sourcePath/targetPath/wiredBinaryPath 及全部 BinaryStatus 字段如 pathGuidance), configAction: "created"|"updated"|"unchanged", configPath, newSha256?, hosts: [InitHostResult], postCheck?: { ok, configValid, smokeRenderOk } }`。
- `uninstall --plan --json`：`{ ok, hasUnfinishedJournal, journalSummary?, requiresConfirmPurge, blockingReasons?, dependencies: [HostDependencySnapshot], steps: [UninstallStepPlan], manualFollowups: [string] }`。
- `uninstall --apply --json`：`{ ok, errorCode?, error?, runId, resumed, journalPath?, manualActionRequired, steps: [UninstallStepResult], manualFollowups: [string] }`。

### 2. 六边形端口与模块边界（严格遵守 `internal/arch_test.go`）

- **`internal/port/inbound.go`**（新增用例与完整字段 DTO，既有接口签名零破坏）：
  - `ErrNoUndoBackup`（哨兵错误，供 `jsonc.Store.Undo` 包装与 CLI 精准映射 `no_undo_backup`）。
  - `InitUseCase`：`Detect(ctx context.Context, req InitDetectRequest) (InitDetectReport, error)`、`Apply(ctx context.Context, req InitApplyRequest) (InitApplyReport, int, error)`（请求中携带 `Env map[string]string`）。
  - `ConfigLifecycleUseCase`：`Inspect(cwd string, project bool) (ConfigInspectReport, error)`、`Apply(req ConfigPatchRequest) (ConfigPatchResult, error)`、`Themes() ThemeCatalogReport`、`PreviewDraft(ctx context.Context, req ConfigPreviewRequest) (ConfigPreviewReport, error)`。
  - `UninstallUseCase`：`Plan(ctx context.Context, req UninstallRequest) (UninstallPlan, error)`、`Apply(ctx context.Context, req UninstallRequest) (UninstallReport, int, error)`（请求中携带 `Env map[string]string`）。
  - 既有结构体增量字段：`DoctorReport.Binary *BinaryStatus`、`HostCheck`/`HostWireStatus` 增 `SkillPath`/`SkillStatus`/`SkillError`/`WireStatePresent`/`WireStateDrift`、`WireOptions.SkipSkill bool`、`WireResult` 增 `SkillPath`/`SkillStatus`/`SkillError`。
- **`internal/port/outbound.go`**（非破坏性可选出站端口）：
  - `ConfigPatchStore`：`ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error)`、`HasUndo(targetProject bool, cwd string) bool`、`LoadRawSparse(targetProject bool, cwd string) (map[string]any, error)`。
  - `BinaryInspector`：`InspectBinary(version string, env map[string]string) BinaryStatus`；`BinaryInstaller` 嵌入 `BinaryInspector` 并增 `InstallToStable(ctx context.Context, version string, env map[string]string) (BinaryInstallResult, error)`。
  - `UninstallHostStore`：`InspectHostDependencies(host string) (HostDependencySnapshot, error)`、`InspectWireState(host string) (WireStateInfo, error)`、`UnwireForUninstall(host string) (HostUninstallResult, error)`、`EnsureManagedSkillOnly(host string) (SkillSyncResult, error)`。
  - `DaemonShutdownController`：`Shutdown(ctx context.Context) (DaemonShutdownResult, error)`。
  - `UninstallFileCleaner`：`AcquireUninstallLock() (func(), error)`、`LoadJournal() (UninstallJournal, bool, error)`、`SaveJournal(UninstallJournal) error`、`RemoveJournal() error`、`InspectPurgeTargets(cwd string) PurgeTargetInventory`、`PurgeTarget(target string, opts PurgeOptions) PurgeStepResult`。
- **`internal/app/`**：`init_service.go`、`uninstall_service.go`、`lifecycle_redact.go`（递归输出脱敏投影）、扩展 `config_service.go`/`doctor_service.go`/`repair_service.go`（零 `adapter`/`charm.land` 导入）。
- **`internal/adapter/inbound/cli/`**：`init_cmd.go`、`uninstall_cmd.go`、`config_lifecycle_cmd.go`、`json_error.go`、扩展 `root.go`；热路径 `render`/`hook`/`daemon`/`mcp` 维持 `newFastRenderRunner` 零额外启动开销。
- **`adapters/pi/` & `skills/` & 清单**：新建 `adapters/pi/commands.ts` 接入 `adapters/pi/extension.ts`，同步登记 `pi_embed.go`、`pi_embed_arch_test.go`（含违禁旧提示检查）与 `pi_embed_wire_test.go`；重写 `skills/agent-hud/SKILL.md` 并更新 `.{claude,antigravity,codex}-plugin/*.json`。

## 行为规范（ADDED / MODIFIED）

## ADDED Requirements

### Requirement: 无头初始化探测与分步幂等应用（`agent-hud init`）

`agent-hud init` SHALL 提供只读探测模式（`--detect`）与只读预检阻断、分步幂等的应用模式（`--apply`），在无 TTY 环境下支持确定性脱敏 `--json` 输出；`--apply` 必须在零锁只读预检阶段完成参数、配置锁与显式目标宿主第三方冲突拦截，默认原子安装当前独立二进制至 `<DataDir>/bin/agent-hud[.exe]`（除非 `--no-install-binary`），按需创建/合并全局 `config.jsonc` 并绑定目标宿主，执行期遇并发外部修改绝不覆写冲突目标，且绝不自动修改用户 shell rc 文件。

#### Scenario: 无头探测严格只读并输出二进制、PATH 遮蔽与 Shell 指引
- **GIVEN** 隔离环境中仅安装了 Claude 与 Codex 配置目录，`<DataDir>/bin/agent-hud` 尚不存在且不在 `PATH` 中（另含一组 `PATH` 中外部旧二进制排在 `<DataDir>/bin` 之前的遮蔽场景），全局 `config.jsonc` 不存在，无 TTY
- **WHEN** 执行 `agent-hud init --detect --json`
- **THEN** 退出码为 `0`，stdout 为合法 JSON，包含 `binary.stableExists=false`、`binary.inPath=false`、`binary.stableDirInPath=false`、`binary.pathShadowed=false` 及对应 `SHELL` 的 `pathGuidance`（遮蔽场景为 `inPath=true`、`stableDirInPath=true`、`pathShadowed=true`）、`hosts` 中 `claude` 与 `codex` 的 `recommendedSelect=true`、`themes` 包含 6 套内置主题，且磁盘上未创建任何配置文件、锁文件或 socket

#### Scenario: 显式目标宿主遇未授权第三方时预检零写入阻断并返回退出码 3
- **GIVEN** Claude `settings.json` 已有第三方 `statusLine`（`ForeignOwner=true`），Agy 未接线
- **WHEN** 执行 `agent-hud init --apply --hosts claude,agy --theme nord --json`（未传 `--replace-hosts claude`）
- **THEN** 退出码为 `3`，JSON 返回 `ok=false`、`errorCode="foreign_conflict"` 及 `conflictHosts=["claude"]`，且全局 `config.jsonc`、Agy 配置与 Claude 配置均零修改

#### Scenario: 默认 --hosts detected 仅选中推荐宿主并跳过既有第三方宿主
- **GIVEN** Claude `settings.json` 已有第三方 `statusLine`（`ForeignOwner=true`），Agy 存在目录且未接线（`recommendedSelect=true`）
- **WHEN** 执行 `agent-hud init --apply --theme tokyo-night --json`（省略 `--hosts`）
- **THEN** 退出码为 `0`；仅绑定 Agy 并保留 Claude 第三方配置不动；全局 `config.jsonc` 写入 `theme.name="tokyo-night"`；返回报告中 Agy 为 `wired`、Claude 为 `skipped_foreign`

#### Scenario: 初始化应用原子安装稳定二进制、绑定宿主并同步受管 Skill
- **GIVEN** 从独立可执行文件运行，`--hosts claude,codex --theme tokyo-night --path-style fish`
- **WHEN** 执行 `agent-hud init --apply --hosts claude,codex --theme tokyo-night --path-style fish --json`
- **THEN** 退出码为 `0`；当前可执行文件被原子复制到 `<DataDir>/bin/agent-hud[.exe]` 且 SHA-256 一致；全局 `config.jsonc` 写入 `$schema`、`theme.name="tokyo-night"` 与 `layout.path.style="fish"` 并保留已有注释；Claude 与 Codex 完成绑定并写入受管 `SKILL.md` 与 `wire-state/<host>.json`；JSON 返回扁平 `binary.pathGuidance`、`binary.wiredBinaryPath` 与 `postCheck.ok=true`；用户 `~/.zshrc`/`~/.bashrc` 未被修改

#### Scenario: --no-install-binary 在可识别二进制名下回退绑定并拒绝非标准发行包名
- **GIVEN** `<DataDir>/bin/agent-hud` 尚不存在；场景 A 当前可执行文件为 `/custom/bin/agent-hud`；场景 B 当前可执行文件为 `/downloads/agent-hud-darwin-arm64`
- **WHEN** 分别执行 `agent-hud init --apply --hosts claude --no-install-binary --json`
- **THEN** 场景 A 退出码 `0`、`<DataDir>/bin/agent-hud` 未创建、`binary.action="skipped"`、Claude 绑定路径为 `/custom/bin/agent-hud` 且 `binary.wiredBinaryPath` 匹配；场景 B 退出码 `2`、`errorCode="validation_error"` 且零写盘

#### Scenario: init 参数错误或执行期并发冲突返回确定退出码且绝不覆写冲突目标
- **GIVEN** 场景 A 无 `--detect`/`--apply` 或同传两者；场景 B 预检通过后、正式写配置/绑宿主前发生外部修改使配置 SHA-256 失配或目标宿主变为第三方
- **WHEN** 执行 `agent-hud init ... --json`
- **THEN** 场景 A 退出码 `2`、stdout 单行 `{"ok":false,"errorCode":"invalid_args",...}`、stderr 为空；场景 B 绝不覆写冲突的配置或第三方宿主，返回对应退出码（`config_conflict` 退 `1` / 第三方冲突退 `3`）并在报告中如实反映各步状态

---

### Requirement: 受管用户 Skill 锁序三态同步、保护与 Pi 原始包源快照

当对 Claude Code、Agy CLI 或 Codex CLI 执行 `init --apply`、`wire`（未传 `--no-skill`）或 `doctor --fix`（宿主 `owned && wired` 且未 `skillOptOut`）时，系统 SHALL 在统一宿主锁序下将根包 `PiPackageFS` 内嵌的唯一 `skills/agent-hud/SKILL.md` 以保守三态归属同步至对应宿主用户 `skills/agent-hud/SKILL.md` 并分离记录归属/偏好/错误于 `wire-state/<host>.json`，绝不覆写或删除符号链接、非普通文件或未登记的既有文件；对 Pi 绑定时 SHALL 同步持久化原始包源变更快照于 `backups/pi-wire.json` 以支撑受控恢复。

#### Scenario: 用户自定义、未登记同内容文件或符号链接 Skill 均受保护
- **GIVEN** `${CLAUDE_CONFIG_DIR}/skills/agent-hud/SKILL.md` 为外部符号链接（或父目录为 symlink），且 `${CODEX_HOME}/skills/agent-hud/SKILL.md` 为未在 `wire-state` 登记的既有普通文件（即使内容与内嵌 Skill 相同）
- **WHEN** 依次执行 `agent-hud wire --host claude`、`agent-hud wire --host codex`、`agent-hud doctor --fix` 与 `agent-hud uninstall --apply --hosts claude,codex`
- **THEN** 两次 `wire` 均成功且返回 `skillStatus="foreign_preserved"`；`doctor --fix` 跳过 Skill 写入；`uninstall` 解绑主配置后两处既有 Skill 文件仍原样保留

#### Scenario: --no-skill 持久化跳过、重启用与受管 Skill 升级失败不丢归属及 Pi 快照恢复
- **GIVEN** Claude 执行 `wire --host claude --no-skill`；Codex 已写入旧版受管 `SKILL.md` 并登记于 `wire-state/codex.json`；Pi 原有自定义对象包源 `{"source":"/opt/custom-agent-hud","skills":["x"]}` 被 `wire --host pi --package-dir /new/pkg` 替换（另含旧 `npm:agent-hud` 迁移用例）
- **WHEN** 依次验证 `doctor --fix`、Codex Skill 只读升级失败与恢复后升级、Claude 再次普通 `wire` 重新启用、以及 `uninstall --apply`
- **THEN** Claude 初次 `doctor` 报 `skipped_opt_out` 且 `doctor --fix` 跳过，再次不带 `--no-skill` 的 `wire` 清除 `skillOptOut` 并安装受管 Skill；Codex 升级遇只读错时保留 `skillManaged=true` 与旧 `skillSha256` 并记 `skillLastStatus="error"`，恢复可写后 `doctor --fix` 经独立 `host.codex.skill="fixed"` 更新至新版，`uninstall` 删 `SKILL.md` 及空目录；Pi 替换场景卸载恢复原对象包源与过滤字段，而 `migrated_legacy_npm` 场景卸载仅移除 `agent-hud` 绝不恢复失效 `npm:agent-hud`

---

### Requirement: 无头配置检查、原子补丁、主题目录与零写盘预览（`agent-hud config inspect/apply/themes/preview`）

`agent-hud config` SHALL 提供无头子命令 `inspect`、`apply`、`themes`、`preview`（及 `undo`/`reset` 的 `--json` 支持），其中 `inspect` 返回递归脱敏后的目标作用域稀疏配置、合并生效配置、`rawSha256`、`hasUndo` 与安全警告，`apply` 在单次文件锁事务内原子组合 `set` 与 `unset`、保留 JSONC 注释、完成稀疏+合并后双层校验、按显式 `--expected-sha256` 执行乐观锁校验、保护 `.undo.jsonc` 一致性、严守 `ADR-0003` 工作区安全锁并支持零写盘 `--dry-run`。

#### Scenario: config apply 单次事务原子执行 set+unset、双层校验并验证显式 SHA-256 乐观锁
- **GIVEN** 全局 `config.jsonc` 含注释且经 `agent-hud config inspect --json` 取得 `rawSha256=S1`（含带敏感令牌的 `customSegments` 用于验证输出脱敏）
- **WHEN** 执行 `agent-hud config apply --expected-sha256 S1 --set theme.name=nord --set layout.paddingLeft=3 --unset hostOverrides.codex.theme.name --json`，随后分别用旧 `S1` 与无变化补丁再次调用
- **THEN** 首次退出码 `0`，单次写盘生成一份 `.undo.jsonc`，原有注释保留，JSON 输出零明文凭据且返回 `newSha256 != S1`、`changedKeys` 与 `removedKeys`；旧 `S1` 调用返回退出码 `1`、`errorCode="config_conflict"` 且磁盘零改动；无变化补丁不覆写 `.undo.jsonc`；违反跨层合并阈值（如 `warn > critical`）时拒绝写盘并退 `2`

#### Scenario: config apply 逐类独立拒绝非法补丁、工作区 customSegments、混用标志并保证干跑零写盘
- **GIVEN** 工作区目录 `ws` 下无 `.agent-hud.jsonc`
- **WHEN** 独立执行各负例：(1) `--project --cwd ws --patch-json '{"set":{"customSegments.bad.command":"echo hi"}}'`；(2) 非精确浮点 `layout.paddingLeft: 3.5`；(3) 未知顶层字段 `"extra": 1`；(4) 重复 JSON 键或路径别名/父子重叠；(5) 递归 `null`；(6) `--patch-json` 混用 `--set theme.icons=ascii`；再执行正例：(7) 精确整数 `1.0`/`2.4e1` 接受；(8) `--project --cwd ws --patch-json '{"set":{"theme.name":"capsule"}}' --dry-run --json`
- **THEN** (1)–(6) 每项均独立退出码 `2`（`validation_error` / `invalid_args`）且零写盘；(7) 正常接受；(8) 退出码 `0`、`dryRun=true` 返回安全合并后有效预览配置且磁盘未创建 `.agent-hud.jsonc` 或锁文件

#### Scenario: config inspect 损坏配置与 config undo 无备份返回确定性结构化错误
- **GIVEN** 全局 `config.jsonc` 含语法损坏且无 `.undo.jsonc`
- **WHEN** 分别执行 `agent-hud config inspect --json` 与 `agent-hud config undo --json`
- **THEN** `config inspect --json` 退出码 `2`，输出 `ok=false`、`valid=false`、`errorCode="corrupt_config"`、`hasUndo=false` 及脱敏错误；`config undo --json` 退出码 `2`，输出 `{"ok":false,"errorCode":"no_undo_backup","error":"..."}`

#### Scenario: config themes 与 config preview 提供零写盘主题目录、全局继承草稿与真纯文本投影
- **GIVEN** 全局配置设 `locale="zh-CN"`、`theme.name="nord"`，工作区存在 `.agent-hud.jsonc`，无 TTY
- **WHEN** 执行 `agent-hud config themes --json` 与 `agent-hud config preview --project --host codex --format uitree --set theme.name=tokyo-night --width 120 --json`（另测合法空帧 `"null"`）
- **THEN** `config themes` 返回全部 6 套内置主题与枚举；`config preview` 退出码 `0`，保留全局 `locale="zh-CN"` 基线并叠加 `tokyo-night`，`output` 为合法 Codex `UiTree` JSON，`plainLines` 为对应真实 HUD 纯文本行（非原始 JSON 文本，空帧时为 `[]`），且磁盘配置零修改

---

### Requirement: 无条件安全伴生 Daemon 关停与完整退出证明

`port.DaemonShutdownController` SHALL 仅用于显式卸载路径提供无版本门控的 `Shutdown(ctx)` 方法，沿用 `ADR-0009` 的 `daemon-upgrade.lock` 锁序、协商式 IPC `shutdown`（先回 `ok` 再退出）及仅对已验证旧版 v1 的四重 OS peer-cred 校验，并通过 `<CacheDir>/daemon-live.lock` 确认 `RunShutdownCoordinator` 刷盘与退场完全结束，显式区分 `not_running` / `shutdown` / `removed_stale_socket` / `failed`，绝不误杀非 `agent-hud daemon` 进程或在未确认退场时放行 Phase B。

#### Scenario: 同版本或 dev 构建伴生 Daemon 经 IPC 完整刷盘退出后才返回 shutdown
- **GIVEN** 当前同版本（或 `"dev"` 版本）`agent-hud daemon` 正在监听隔离 socket，并挂接延迟 150ms 刷盘的账本 flusher
- **WHEN** 调用 `DaemonShutdownController.Shutdown(ctx)`
- **THEN** 返回 `action="shutdown"` 与 `method="ipc_shutdown"` 时，账本 flusher **已同步确认完成**、`<CacheDir>/daemon-live.lock` 已释放且 socket 文件已清理（无需调用方额外等待）；若退出超时则返 `action="failed"`

#### Scenario: 死 socket 自动清理，拨号权限错、Windows 旧版 v1 与非 daemon 进程均 fail-closed 返回 failed
- **GIVEN** 场景 A 为残留死 Unix socket 且无活 `daemon-live.lock`；场景 B 为非 `agent-hud daemon` 进程监听端点或未通过四重 OS peer-cred 校验（含 Windows `errPeerCredUnsupported`）；场景 C 为拨号权限错/超时
- **WHEN** 分别调用 `DaemonShutdownController.Shutdown(ctx)`
- **THEN** 场景 A 删除死 socket 返回 `action="removed_stale_socket"`；场景 B 不发任何终止信号、进程存活且返回 `action="failed"`；场景 C 返回 `action="failed"`（绝不误判为 `not_running` 放行 Phase B）

---

### Requirement: 两阶段互斥日志化可恢复安全卸载（`agent-hud uninstall --plan/--apply`）

`agent-hud uninstall` SHALL 提供严格只读的 `--plan` 预览模式与受 `<DataDir>/uninstall.lock` 互斥、由 `<DataDir>/uninstall-journal.json`（含 `in_progress` 检查点与不可变请求）驱动的两阶段 `--apply` 模式：跨宿主依赖预检基于独立只读 `HostDependencySnapshot`；Phase A 尽力完成全部目标宿主解绑（保留第三方主槽位、Codex `tui_extensions_statusline` 与未消费备份字段，仍精准剥离自有 Hooks/MCP/受管 Skill）与完整退场 Daemon 关停；Phase B 仅在显式分项 `--purge-*`（或 `--purge all`）+ `--confirm-purge`、通过跨宿主依赖重检且 Phase A 零失败时按有限精确白名单（校验 XDG 目录重合/包含）依次执行 `cache → pi_package → config → data_residuals(仅 --purge all) → binary`，任一日志写入失败或 Phase B 硬失败立即停止后续不可逆步骤，且绝不自动删除外部二进制、自定义 `locales/` 或工作区 `.agent-hud.jsonc`。

#### Scenario: 卸载计划严格只读并基于依赖快照识别第三方保留、XDG 保护与工作区配置
- **GIVEN** Claude 已接线、Codex `status_line_provider` 为第三方但 `[mcp_servers.agent-hud]` 自有、`cwd` 存在 `.agent-hud.jsonc`
- **WHEN** 执行 `agent-hud uninstall --plan --purge all --cwd <cwd> --json`
- **THEN** 退出码为 `0`，stdout 返回有序步骤清单、`dependencies` 快照、`requiresConfirmPurge=true`、Codex 步骤标注保留第三方主槽位与 `tui_extensions_statusline` 仅移自有 MCP、`manualFollowups` 提醒工作区 `.agent-hud.jsonc`；磁盘零写入且无 `uninstall-journal.json`

#### Scenario: 缺少 --confirm-purge 或未选宿主仍存在文件级依赖（即使 Wired=false）时零写入阻断
- **GIVEN** (1) 任意状态；(2) Codex 主槽位为第三方但自有 `[mcp_servers.agent-hud]` 仍引用托管二进制（`Wired=false`）；(3) Pi 托管包损坏但 `packages[]` 仍引用 `<DataDir>/pi-package`（`Wired=false`）
- **WHEN** 分别执行：(1) `uninstall --apply --purge-cache --json`（缺 `--confirm-purge`）；(2) `uninstall --apply --hosts claude --purge-binary --confirm-purge --json`；(3) `uninstall --apply --hosts claude --purge-pi-package --confirm-purge --json`
- **THEN** (1) 退出码 `2`、`purge_confirmation_required`；(2) 与 (3) 均退出码 `2`、`active_hosts_depend_on_target`；全部零磁盘修改

#### Scenario: 第三方接管主槽位时保留第三方配置与未消费备份并精准清理自有残留
- **GIVEN** Agy `statusLine` 为第三方但 `hooks.json` 含自有 `"agent-hud"` 与 `"orca-status"`；Codex `status_line_provider` 为第三方、`tui_extensions_statusline = true`、存在自有 `[mcp_servers.agent-hud]` 且 `codex-statusline.json` 同时含原 provider 与原 MCP 备份
- **WHEN** 执行 `agent-hud uninstall --apply --hosts agy,codex --json`
- **THEN** 退出码 `0`；Agy 保留第三方 `statusLine` 与 `"orca-status"`，剥离自有 Hook/受管 Skill/`wire-state`；Codex 保留第三方 `status_line_provider` 与 `tui_extensions_statusline = true`，恢复/清理自有 MCP 且在 `codex-statusline.json` 保留未消费的 provider 备份字段；两宿主均记 `status="partial_foreign_preserved"`

#### Scenario: Phase A/B 失败阻断、XDG 重合白名单隔离、并发互斥与 --resume 后置重检恢复
- **GIVEN** Claude 与 Agy 均接线，设置用户自定义 `config.mybackup.jsonc` 与自定义 `locales/custom.json`（另测 XDG 重合 `ConfigDir==CacheDir==DataDir` 场景）；先将 Claude 目录设为只读并运行 `--apply --purge all --confirm-purge --json`
- **WHEN** (1) 首次运行失败；(2) 未带 `--resume` 重跑 `--apply`；(3) 恢复 Claude 可写，且期间重新接线 Agy 后执行 `--apply --resume --confirm-purge --json`；(4) 另测 Phase B `purge.cache` 失败阻断 `purge.binary` 与 Windows 锁定二进制仅在确认占用时返 `manual_required`（退出码 `0`）
- **THEN** (1) 退出码 `1`、`partial_failure`，Agy `done`、Claude `failed`、Phase B 全 `blocked_by_prior_failure`，日志与备份保留；(2) 退出码 `2`、`unfinished_uninstall_journal`；(3) 自动继承日志请求，重检发现 Agy 被重新接线并再次解绑，Claude 解绑成功，Phase B 仅按精确白名单清理（`config.mybackup.jsonc`、`locales/custom.json` 与外部二进制完好，XDG 重合下仅删选中目标白名单），最终删日志退 `0`；(4) Phase B 硬失败绝不执行后续 `purge.binary` 并保留日志

---

### Requirement: Pi 扩展原生 `ctx.ui` 生命周期命令、严格取消与卸载独占门禁

`adapters/pi/extension.ts` 与 `adapters/pi/commands.ts` SHALL 为 `/agent-hud` 注册 11 子命令自动补全，保留全部 6 个既有表面控制子命令（`footer|below|above|off|status|reload`），新增 `init`、`config`、`doctor`、`sync`、`uninstall` 及无参交互菜单，通过原生 `ctx.ui.select`/`confirm`/`input`/`notify` 驱动无头 `--json` 引擎并同步 `cwd`/`PWD`/`--cwd`；任意对话取消零写盘且不改变 HUD 表面，配置冲突禁止自动重提交，卸载期间必须持独占 `uninstalling` 状态门禁阻断重连/重载。

#### Scenario: Pi /agent-hud config 分组菜单应用配置、取消零写盘且冲突须重新确认
- **GIVEN** Pi TUI 模式运行且已挂载 `footer`，工作目录 `ctx.cwd` 与进程继承 `PWD` 不同
- **WHEN** (1) 依次选「Preset & Theme」→ `tokyo-night` →「Apply」；(2) 任意对话返回 `undefined`/`false`；(3) `config apply` 返回 `config_conflict`
- **THEN** (1) 调用 `config inspect --cwd <ctx.cwd> --json`、`config themes --json`、`config apply --cwd <ctx.cwd> --expected-sha256 <sha> --set theme.name=tokyo-night --json`（子进程 `env.PWD==ctx.cwd`），通知成功并刷新 HUD；(2) 零调用写命令且保持表面不变；(3) 绝不自动重提交，重新 `inspect` 提示差异并回到菜单等待用户明确再次确认

#### Scenario: Pi /agent-hud uninstall 二次确认取消零调用，确认后全程门禁阻断重连再卸载
- **GIVEN** Pi TUI 模式已连接活跃 Daemon，用户执行 `/agent-hud uninstall`
- **WHEN** (1) 用户选清理缓存但在独立二次 `ctx.ui.confirm` 返回 `false`；(2) 用户完整通过确认并在 `uninstall --apply` 执行期间并发触发 `/agent-hud reload`、`session_start` 与迟到渲染回调
- **THEN** (1) 整体中止，**零调用 `uninstall --apply`**，原 `footer` 表面与连接保持不变；(2) 在调用 `uninstall --apply --purge-cache --confirm-purge --json` 前先置 `uninstalling=true` 并切 `off` 断连，执行期间全部重连/重载/重挂载请求均被阻断，完成后停留在 `off` 并通知结果与 `manualFollowups`

#### Scenario: Pi 无交互 UI 或缺失二进制时优雅降级不抛异常
- **GIVEN** Pi 处于 `mode="print"`（`ctx.hasUI=false`）或二进制路径解析返回 `null`
- **WHEN** 调用 `/agent-hud`、`/agent-hud doctor` 或 `/agent-hud init`
- **THEN** 不抛未捕获异常，不调用不存在的 `ctx.ui.select`，仅通过 `ctx.ui.notify` 输出可读用法或二进制安装路径指引；既有 `/agent-hud footer|below|above|off|status|reload` 全部行为保持不变

---

### Requirement: 统一结构化 Agent Skill 与四端插件清单同步

`skills/agent-hud/SKILL.md` SHALL 定义 Claude Code / Agy / Codex 统一 `/agent-hud <init|config|doctor|uninstall|sync>` 路由与原生多选问答流程，严格基于无头 `--json` 引擎而非手改配置文件，强制第三方冲突确认、配置冲突重确认与卸载二次确认，并明确引导独立终端 `agent-hud config` TUI Config Studio 与 `PATH` 指引；各宿主插件清单同步更新元信息与推荐提示词（含 Codex `interface.defaultPrompt` 与 Agy `suggestedPrompts`）并通过全部官方与仓库校验器。

#### Scenario: 单源 SKILL.md、内嵌 commands.ts 与四端插件清单通过全量自动化与官方校验
- **GIVEN** 已更新 `skills/agent-hud/SKILL.md`、`.claude-plugin/*.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`、`pi_embed.go` 与 `pi_embed_arch_test.go`
- **WHEN** 执行 `pi_embed_arch_test.go`、`pi_embed_wire_test.go`、`codex_manifest_test.go`、`state_and_manifest.test.ts`、`python3 scripts/bump-version.py --verify-sync`、`claude plugin validate .`、`claude plugin validate .claude-plugin/marketplace.json` 与 `agy plugin validate . --strict`
- **THEN** 全部测试与校验均通过，内嵌 `PiPackageFS` 与实际提取目录均包含 `adapters/pi/commands.ts` 与最新版 `skills/agent-hud/SKILL.md`（均通过违禁旧提示检查），保留 `--host codex` / `/statusline` / `agent-hud mcp` 锚点及 Codex `interface.defaultPrompt` / MCP / Skill 路径与 Pi 零运行依赖声明

## MODIFIED Requirements

### Requirement: 既有单宿主绑定（`agent-hud wire`）— 增量支持受管 Skill 同步、`--no-skill` 与非致命 Skill 错误上报

`HostSettingsStore.WireWithOptions` 与 `agent-hud wire --host <h>` SHALL 保持全部既有四宿主绑定、三态冲突退出码 `3`、Hooks 安装、Pi 离线包提取（增量写原始包源快照）与原始备份回滚契约，同时新增可选 `--no-skill`（`WireOptions.SkipSkill`）：对 Claude/Agy/Codex 默认在统一锁序下同步单源受管 `SKILL.md` 并在 `WireResult` 与 `wire-state/<host>.json` 返回 `skillPath`/`skillStatus`/`skillError`（`foreign_preserved` 不覆写也不阻断；遇目录权限错误记 `skillStatus="error"`、不回滚主绑定并在 CLI stderr 输出非致命告警；传 `--no-skill` 持久化 `skillOptOut=true`；不带 `--no-skill` 再次执行清除 `skillOptOut`）。

#### Scenario: wire 遇受管 Skill 目录只读时保留主绑定、返回 skillStatus="error" 并在 CLI 输出非致命告警
- **GIVEN** Claude `settings.json` 可写，但 `${CLAUDE_CONFIG_DIR}/skills` 目录设为只读
- **WHEN** 执行 `agent-hud wire --host claude`
- **THEN** 退出码为 `0`，`statusLine` 与 Claude Hooks 正常写入并保留，stderr 输出脱敏非致命 Skill 告警，`wire-state/claude.json` 中 `skillManaged=false` 且 `skillLastStatus="error"`

---

### Requirement: 环境诊断与安全自愈（`agent-hud doctor [--fix]`）— 增量输出二进制/PATH、Skill 状态与语义漂移，并以独立 action 安全修复受管 Skill

`DoctorService.Diagnose` SHALL 保持严格只读（`ReadOnly: true, SkipSnapshot: true`）与既有 `OK` 判定逻辑（`ConfigValid && SmokeRenderOK`）及退出码 `0`/`1`/`2`，在 `DoctorReport` 中增量输出经脱敏投影的 `binary`（含稳定路径、`pathShadowed` 与对应 Shell `PATH` 指引），在每项 `HostCheck` 中增量输出 `skillPath`、`skillStatus`、`wireStatePresent` 与语义化的 `wireStateDrift`；`RepairService.Repair`（`doctor --fix`）SHALL 保持不隐含 `--replace`、不自动接线未选宿主红线，Hooks 修复优先沿用宿主当前已绑定有效二进制路径，对 `owned && wired` 且 `skillStatus` 为 `missing` 或 `outdated_managed` 的 Claude/Agy/Codex 宿主以独立 action ID `host.<h>.skill` 执行幂等修复与后置验证，在统一锁序下读改合并 `wire-state/<host>.json`，跳过 `foreign_preserved` 与 `skipped_opt_out`。

#### Scenario: doctor 只读报告稳定路径/PATH 与语义漂移，doctor --fix 独立修复缺失受管 Skill 且与既有 Hooks 修复互不干扰
- **GIVEN** Agy 已绑定（含 `--no-install-binary` 指向有效自定义路径的场景）且缺 Hooks 与受管 `SKILL.md`、Claude 绑定正常仅用户改过无关 `settings.json` 字段、Codex 未绑定、`<DataDir>/bin/agent-hud` 不在 `PATH` 中
- **WHEN** 先执行 `agent-hud doctor --host all --json`，再连续两次执行 `agent-hud doctor --fix --host all --json`
- **THEN** `doctor` 退出码 `0` 零写盘，原始 JSON 显式包含 `binary.inPath=false`、`binary.pathGuidance != ""`、Claude `wireStateDrift=false`、Agy `skillStatus="missing"`、Codex `wired=false` 且零凭据泄露；首次 `doctor --fix` 同时产生 `host.agy.hooks="fixed"`（沿用宿主当前有效绑定路径）与 `host.agy.skill="fixed"` 且保留 Codex `skipped`；第二次 `doctor --fix` 全部 action 均为 `skipped`

---

### Requirement: 既有单宿主解绑（`agent-hud unwire`）— 同步清理受管 Skill 与缺失文件残留，并修复 Agy 双文件错误处理与真正回滚

`HostSettingsStore.Unwire`（`agent-hud unwire --host <h>`）SHALL 保持主槽位为第三方时返回 `port.ErrForeignStatusLine`（CLI 退出码 `3`）的既有契约，同时在正常解绑路径中：按保守三态归属清理自有受管 `SKILL.md`；Agy 严格按 `settings.json.lock → hooks.json.lock` 先读双文件与备份再提交，当 `hooks.json` 读取非 `ENOENT` 错误或二阶段提交失败时原子回滚已改动的 `settings.json` 及备份并向上返回错误（含回滚失败错误）绝不吞错；当宿主主配置文件已不存在时清理遗留的 `wire-state/<host>.json`（返回删除错误）、`pi-wire.json` 与自有受管 Skill。

#### Scenario: Agy unwire 在 settings.json 已写入后 hooks.json 阶段性提交失败时真实回滚 settings.json
- **GIVEN** Agy `settings.json` 与 `hooks.json` 均已绑定，通过可注入二阶段写失败钩子令 `settings.json` 先写入成功、随后 `hooks.json` 写入失败
- **WHEN** 执行 `Unwire("agy")`
- **THEN** 返回非空错误，`settings.json` 被真实回滚至调用前完全一致的字节内容，原有备份与 `wire-state/agy.json` 未被误删

---

### Requirement: 独立终端 TUI 与非 TTY 兼容性保留（`agent-hud setup` / `agent-hud config`）— 明确与无头引擎共存边界

`agent-hud setup`、`agent-hud config [--project] [--wizard]` 及 `agent-hud inspect`/`-p` SHALL 完整保留 Bubble Tea v2 / Huh v2 交互体验与既有非 TTY 行为（`setup`、无子命令 `config`、`config --wizard` 在非 TTY 下返回退出码 `2` 且零写盘，`config --project --wizard` 互斥返回 `2`，损坏配置阻断打开返回 `2`），仅在非 TTY 提示信息中同时指向新无头命令 `agent-hud init --detect/--apply` 与 `agent-hud config inspect/apply`。

#### Scenario: 非 TTY 下交互式 setup/config 保持退出码 2 且不干扰新增无头子命令
- **GIVEN** 非 TTY 标准输入输出
- **WHEN** 分别运行 `agent-hud setup`、`agent-hud config`、`agent-hud config --wizard` 与 `agent-hud config inspect --json`
- **THEN** 前三者均返回退出码 `2` 且零次启动 TUI、零写盘；`agent-hud config inspect --json` 返回退出码 `0` 并输出有效 JSON

## 风险与边缘情况

1. **Windows 运行中自删与旧版 Daemon 限制**：Windows 禁止删除正在执行的 `.exe` 文件。`uninstall --apply --purge-binary --confirm-purge` 必须将 `purge.binary` 置于最后一步；**仅当确认为 Windows 正在运行二进制的共享/文件占用错**时将该步标为 `manual_required`、清理 `uninstall-journal.json` 并在 `manualFollowups` 给出精确单行删除命令（返回退出码 `0`、`manualActionRequired: true`），普通权限或 I/O 错误保持 `failed`（退出码 `1` 并保留日志）。Windows 遇到不支持协商 IPC `shutdown` 的旧版 v1 Daemon 时遵循 `peer_windows.go` fail-closed 返 `failed` 并阻断 Phase B。
2. **XDG 目录重合/包含保护**：当用户将 `XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`XDG_DATA_HOME` 设为相同或嵌套目录时，禁止盲目 `os.RemoveAll`；所有 Phase B 清理均按有限精确受管白名单逐项核验路径归属，保护未选目标文件与用户自定义配置副本/`locales/`。
3. **Agy 双路径分离（settings vs skills/hooks）与全量 E2E 隔离**：Agy CLI 配置在 `~/.gemini/antigravity-cli/settings.json`，而全局 Hooks 与全局 Skills 在 `~/.gemini/config/{hooks.json,skills/}`；所有 Go/TS 集成与真实二进制 E2E 必须显式隔离全套环境变量（`HOME`/`XDG_*`/`CLAUDE_CONFIG_DIR`/`ANTIGRAVITY_CLI_CONFIG_DIR`/`ANTIGRAVITY_HOOKS_PATH`/`ANTIGRAVITY_SKILLS_DIR`/`CODEX_HOME`/`PI_CODING_AGENT_DIR`/`AGENT_HUD_SOCKET`/`AGENT_HUD_BIN`/`PATH`/`PWD`）。
4. **Pi 卸载期并发重连与工作区 `PWD` 漂移**：`adapters/pi/commands.ts` 在卸载全程通过 `uninstalling` 门禁阻断重连/重载/会话重挂载，所有 CLI 调用统一同步 `cwd`/`env.PWD`/`--cwd`。
5. **展示脱敏与内部真实值隔离**：所有外部 `--json` 报告、错误信封、卸载日志摘要与 Pi 通知在输出边界统一经递归展示投影脱敏（路径用 `layout.RedactPathSensitive`，文本与嵌套配置自由串用 `layout.RedactText`），内部文件安装、绑定与清理始终消费未脱敏真实值。
