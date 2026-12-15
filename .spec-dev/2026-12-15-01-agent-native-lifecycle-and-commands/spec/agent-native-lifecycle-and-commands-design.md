# agent-hud 原生生命周期与四端统一命令（agent-native-lifecycle-and-commands）设计

## 目标与成功标准

> 原始需求：路线图子项目 `#4` — `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md`（覆盖原始需求 `#1`：「agent-hud 配置、初始化、诊断、卸载命令流程需要重做，整合到agent内」）。

将 `agent-hud` 的初始化（`init`）、配置（`config`）、诊断自愈（`doctor`）、数据同步（`sync`）与多步可恢复卸载（`uninstall`）重构为确定性无头 `--json` 生命周期引擎，并在 Claude Code、Antigravity CLI（`agy`）、Codex CLI 与 Pi 四端统一收敛到 `/agent-hud <init|config|doctor|uninstall|sync>` 原生交互入口（Pi 同时保留既有表面控制命令并通过 `ctx.ui` 实现零跳出交互），同时完整保留独立终端 Bubble Tea v2 Config Studio / Setup Wizard 作为可选高级模式并提供清晰的二进制稳定路径与 `PATH` 指引。

**成功标准**：
1. 无头 `--json` 引擎：`init --detect/--apply`、`config inspect/apply/themes/preview`（及 `config undo/reset --json`）、`doctor [--fix]`、`uninstall --plan/--apply`、`sync` 在无 TTY 环境下均提供确定性、经统一输出投影脱敏的机读 JSON 契约（含 `RepairReport.Actions[].Message` 与 `config preview` 保格式脱敏）；既有交互式 `agent-hud setup`、`agent-hud config`、`agent-hud config --wizard` 在非 TTY 下的退出码 `2` 与全部现有测试零回归。
2. 四端原生命令与受管 Skill：`init --apply` / `wire` 在统一宿主锁序下将根包单源内嵌的 `skills/agent-hud/SKILL.md` 以保守三态归属同步至已绑定 Claude/Agy/Codex 用户 `skills/` 目录（绝不覆写或删除用户/插件既有文件与符号链接，支持 `--no-skill` 持久化跳过，写 `wire-state` 失败回滚新建或升级后的 `SKILL.md`），各端插件清单复用同一份 `SKILL.md` 并通过 `claude plugin validate .`、`agy plugin validate . --strict`、版本同步检查与 Codex/Pi 清单及提取测试；Pi 扩展 `/agent-hud` 保留全部 6 个既有命令并新增 5 个原生 `ctx.ui` 生命周期命令与自动补全，任意取消零写盘、冲突禁自动提交、卸载全程阻断重连。
3. 稳定二进制与 `PATH` 指引：`init --apply` 默认将当前运行的独立二进制原子安装/更新至 `<DataDir>/bin/agent-hud[.exe]`（支持 `--no-install-binary` 跳过并在可识别文件名下回退绑定，绝不自动改写 shell rc 文件）；`init`/`doctor` 明确返回当前路径、稳定路径、`PATH` 命中/遮蔽状态与对应 Shell 可复制配置命令。
4. 多步可恢复安全卸载：复用并补全 `#1` 的 `<DataDir>/wire-state/<host>.json` 与全宿主原始备份（含 Pi 多项原始包源快照与 Codex 显式 `"default"` 备份），基于结构化只读 `HostDependencySnapshot` 执行跨宿主依赖预检（含 Pi 对稳定二进制的隐式依赖）；先纯只读无锁预检，通过后持共享 `<DataDir>/uninstall.lock`（非热路径写入者无阻塞屏障检查防并发重接/重启）并冻结首次解析的全部目标规范路径于 `<DataDir>/uninstall-journal.json`；无条件伴生 Daemon 关停经 `RunShutdownCoordinatorWithResult` + `<CacheDir>/daemon-last-shutdown.json` 令牌收据 + `<CacheDir>/daemon-live.lock` 证明刷盘成功并完整退场；Phase B 按精确锚定白名单、逐级父目录非 symlink 校验、活锁/在用 `.flock` 保护与 XDG 重合/包含校验在 `--confirm-purge` 下执行，Phase A/B 任一硬失败或日志落盘失败立即阻断后续不可逆步骤，托管二进制最后删除。
5. 架构与构建门禁：`internal/arch_test.go`、`pi_embed_arch_test.go`、`CGO_ENABLED=0` 六平台交叉编译、五语词典键集对齐及全部既有测试保持通过。

## 非目标

- **不重设计 HUD 渲染排版、主题调色板、计费账本或配额仲裁逻辑**：这些已由 `#1`/`#2`/`#3` 交付，本特性仅复用其既有服务与契约。
- **不移除或重写独立终端 Bubble Tea v2 TUI**：`agent-hud setup`、`agent-hud config [--project] [--wizard]`、`agent-hud inspect` / `-p` 原样保留，非 TTY 退出码 `2` 契约不可破坏。
- **不自动修改用户 shell 启动脚本（`~/.zshrc`、`~/.bashrc`、`config.fish`、PowerShell Profile）或系统目录（`/usr/local/bin`、`~/.local/bin`）**：仅输出对应 Shell 可复制的 `PATH` 指引。
- **不在 Claude Code 单独维护第二套 `commands/*.md` 子斜杠命令或复制多份 `SKILL.md`**：四端统一 `/agent-hud <subcmd>`，全部渠道共用仓库唯一 `skills/agent-hud/SKILL.md`。
- **不自动删除外部二进制、用户自定义 `locales/`、非受管配置/缓存副本或跨仓库工作区配置**：卸载仅可按精确锚定白名单清理，严禁删除 `PATH`/包管理器/源码仓/npm 二进制，严禁扫描或删除用户项目中的 `.agent-hud.jsonc`（仅检测当前 `cwd` 并在报告中提醒）。
- **不引入外部 npm 运行依赖或 `postinstall` 脚本**，完全忽略历史分支 `feature/hud-consistency`。

## 关键决策

- **[决策] 四端入口、受管 Skill 锁序状态机与 Pi 多项原始包源快照**（用户明确决定 + 代理细化）：
  - 四端统一 `/agent-hud <init|config|doctor|uninstall|sync>`；`init --apply` / `wire` 将根包 `pi_embed.go` 已内嵌的唯一 `skills/agent-hud/SKILL.md` 同步至 Claude（`${CLAUDE_CONFIG_DIR:-~/.claude}/skills/agent-hud/SKILL.md`）、Agy（`${ANTIGRAVITY_SKILLS_DIR:-${AGY_SKILLS_DIR:-~/.gemini/config/skills}}/agent-hud/SKILL.md`）、Codex（`${CODEX_HOME:-~/.codex}/skills/agent-hud/SKILL.md`）；Pi 固定为 `bundled_pi`。
  - **无锁只读与统一宿主事务锁序分离**：`doctor`、`init --detect`、`uninstall --plan` 与预检阶段调用纯只读 `readWireStateReadOnly(host)`（零目录/零锁创建）；所有写路径严格按「主配置文件锁 →（Agy `hooks.json.lock`）→ Skill 目录锁（先确认父目录链非 symlink 后获取 `<skillsRoot>/agent-hud.lock`）→ 归属记录锁（`<DataDir>/wire-state/<host>.lock`）」执行。严禁吞掉 `writeWireState` / `removeWireState` 错误；**无论是首次创建还是升级覆盖受管 `SKILL.md`，写入 `SKILL.md` 后若提交 `wire-state` 失败，必须将 `SKILL.md` 回滚恢复为写前原始字节（或删除新建文件）**，杜绝文件与指纹失步误判为 `foreign_preserved`。
  - **分离建模归属、偏好与诊断结果**：`WireStateRecord` 分别记录归属（`skillPath`/`skillManaged`/`skillSha256`）、用户偏好（`skillOptOut`）与最近一次同步诊断（`skillLastStatus`/`skillLastError`）。锁定 7 值 `SkillStatus` 枚举：`"bundled_pi"` | `"installed_managed"` | `"outdated_managed"` | `"missing"` | `"skipped_opt_out"` | `"foreign_preserved"` | `"error"`。
    - 目标文件或父目录为 symlink、非普通文件，或虽为普通文件但 `wire-state` 未以 `skillManaged=true && skillPath==resolvedPath && skillSha256==liveSha` 登记的，一律判 `"foreign_preserved"`（不覆写、不阻断主绑定、卸载不删）。
    - 已登记的受管 Skill 升级写入遇权限/I/O 错时，**保留原有 `skillManaged=true` 与旧 `skillSha256`**，仅置 `skillLastStatus="error"` / `skillLastError` 并在 `wire` 文本模式向 stderr 输出脱敏非致命告警；首次安装遇权限错则 `skillManaged=false`、`skillLastStatus="error"` 且不回滚主绑定。
    - 传 `--no-skill` 持久化 `skillOptOut=true`（不删除已有受管文件，`doctor` 报 `skipped_opt_out`，`doctor --fix` 跳过）；后续不带 `--no-skill` 再次执行 `wire` / `init --apply` 时清零 `skillOptOut=false` 并恢复同步。
  - **语义化 `WireStateDrift` 完整判定矩阵**（当 `wire-state/<host>.json` 存在时，以下任一成立则 `wireStateDrift=true`，仅修改宿主无关配置项如默认模型或审批策略恒为 `false`）：
    1. `!live.Wired || live.Ownership != "owned"`；
    2. `rec.HooksInstalled && !live.HooksWired`；
    3. `rec.SkillManaged && live.SkillStatus != "installed_managed"`；
    4. `rec.StatusLineCmd != "" && live.Command != "" && rec.StatusLineCmd != live.Command`；
    5. Pi：`rec.PiPackageSource != ""` 且当前 `packages[]` 不再包含该受管源。
  - **Pi 多项原始包源快照与幂等重放（补齐 `#1` 前置前提）**：`backups/pi-wire.json`（`piWireRecord`）记录 `action`（`"added"|"migrated_legacy_npm"|"replaced_source"|"reused_existing"`）及逐项原始条目 `originalEntries []piOriginalEntry{index int, raw json.RawMessage}`。
    - 重复执行 `wire --host pi` 时，若既有 `pi-wire.json` 已存在非空 `action` 与 `originalEntries`，**继承首次替换前的原始快照不被第二次 `wire` 覆盖**。
    - `unwire` / `UnwireForUninstall` 在 `action=="replaced_source"` 时移除当前 `agent-hud` 项并按原始 `index` 升序原位恢复每一条 `originalEntries`（完整保对象过滤字段 `skills`/`extensions`）；在 `added`、`migrated_legacy_npm`（绝不恢复已失效 404 的 `npm:agent-hud`）、`reused_existing` 或旧版无 `action` 记录时安全移除匹配 `agent-hud` 项并保留其余全部包。
    - `InspectHostDependencies("pi")` 同步返回规范化 JSON 条目的无 PII SHA-256 摘要：`pendingRestoreDigests`（来自 `piWireRecord.OriginalEntries`）与 `observedPackageDigests`（来自当前 Pi `packages[]`）。卸载日志 `host.pi` 的 `in_progress` 检查点冻结 `expectedRestoredSources = pendingRestoreDigests`（保留至 `done`）：若恢复写盘成功但终态日志写入失败，后续 `--resume` 发现 `pi-wire.json` 与 `wire-state/pi.json` 已移除且当前 `observedPackageDigests` 包含全部 `expectedRestoredSources`（按多重集计）时，幂等识别为已完成（`skipped`），绝不误删刚恢复的用户包源；同样地，`--resume` 重检已 `done` 的 `host.pi` 时，仅当 `wire-state/pi.json` 或 `pi-wire.json` 重新出现或存在 `expectedRestoredSources` 之外的新受管项时才重新解绑。
- **[决策] 稳定二进制原子安装、回退约束与只读 `PATH` 指引**（用户明确决定 + 代理细化）：
  - `init --apply` 默认将当前运行的独立二进制（测试替身通过 `paths.NewBinaryManager(paths.WithExecutablePathFn(...))` 构造注入，**生产代码零测试环境变量**）经排他锁 + 兄弟临时文件 + SHA-256 核验原子安装/更新至 `<DataDir>/bin/agent-hud[.exe]`，绝不改写 shell rc；若 `paths.DataDir(env)` 为空则 fail-closed 拒绝安装与删除（绝不操作相对路径 `"agent-hud"`）。
  - `BinaryStatus` 独立输出 `currentPath`、`stablePath`、`stableExists`、`currentIsStable`、`needsInstall`、`inPath`、`pathResolved`、`stableDirInPath`、`pathShadowed`（`inPath && stableDirInPath && pathResolved != stablePath`）、`shell` 与 `pathGuidance`。
  - 传入 `--no-install-binary` 时跳过复制（`action="skipped"`）：若 `stablePath` 已存在且可执行则绑定 `stablePath`；若 `stablePath` 不存在，仅当 `currentPath` 基名符合 `isAgentHUDBinaryToken`（`agent-hud` / `agent-hud.exe`）时回退绑定 `currentPath`（发行包名如 `agent-hud-darwin-arm64` 且稳定路径缺失时退 `2` `validation_error`）；Go `.test` 二进制未注入替身时静默 `action="skipped"`（`reason="test_binary"`）并沿用 `stablePath`。`doctor --fix` 的 `EnsureHooksOnly` 优先从该宿主当前已拥有 `statusLine` 提取有效绑定路径再回落至 `stablePath`。
- **[决策] `init --apply` 零锁预检快照与并发提交一致性**（代理细化）：
  - 省略 `--hosts` 默认 `"detected"`（仅选中 `recommendedSelect = detected && !wired && !foreignOwner`，安全跳过第三方宿主）；显式 `--hosts all` 或 `<h1,h2>` 时，若目标集中任一宿主为 `ForeignOwner=true` 且不在 `--replace-hosts`，在**零锁只读预检阶段（零写盘）**直接退 `3`（`errorCode="foreign_conflict"`）；`--replace-hosts` 含非目标宿主退 `2`（`invalid_args`）。
  - 预检同时捕获 `preCheckConfigSHA`（即使用户未传 `--expected-sha256`，正式提交全局配置时也以 `CheckSHA256=true, ExpectedSHA256=preCheckConfigSHA` 拦截预检后并发修改）及每个授权 `--replace-hosts` 宿主的 `expectedForeignCommand`（经 `WireOptions.ExpectedForeignCommand` 在宿主锁内核验：若预检后被另一未确认第三方接管，拒覆写并返 `ErrForeignStatusLine` 退出码 `3`）。
  - 执行阶段按「二进制安装 → 全局 `config.jsonc`（持锁复检 SHA）→ 逐宿主绑定（持宿主锁复检三态与授权目标）→ 只读后检」分步幂等提交（不承诺跨资源回滚）；并发冲突或 I/O 失败时中止后续宿主，未执行宿主在 `hosts[]` 中明确标 `status="not_executed"`，返回对应退出码（配置冲突 `1` `config_conflict` / 并发第三方冲突 `3` `foreign_conflict` / 卸载进行中或 I/O 错 `1` `partial_failure`）。全局 `config.jsonc` 不存在时创建含 `$schema` 的默认配置，已存在且无显式配置标志时零写盘（`configAction="unchanged"`）。
- **[决策] Agent 内 `/agent-hud config` 5 大分组、原生补丁转换、跨宿主有效校验与保格式预览**（用户明确决定 + 代理细化）：
  - **5 大高频配置分组**（Agent 问答与 Pi 原生 `ctx.ui` 统一覆盖）：
    1. **Preset / 主题 / 图标**：`preset`（`full|compact|minimal|zen`）、`theme.name`（6 套内置主题）、`theme.icons`（`unicode|nerd|ascii`）；
    2. **布局 / 间距 / 路径压缩**：`layout.paddingLeft`/`paddingRight`/`paddingTop`/`rowGap`/`alignMode`/`minGap`、`layout.path.{style,depth,maxLength}`；
    3. **语言 / 指标样式 / 货币**：`locale`、`hudLocale`、`metrics.default.{valueFormat,barStyle}`、`cost.currency`；
    4. **定价 / 配额同步 / 行为**：`behavior.{offline,activityRetentionSec}`、`pricing.autoRefresh`、`quota.agyAutoSync`、`cost.source`；
    5. **作用域 / 单宿主覆写 / 恢复**：`global` vs `--project`、`hostOverrides.<claude|agy|pi|codex>.*`、`undo` / `reset`。
    高级逐行模块编排、10 色槽十六进制与 `customSegments` 通过自然语言驱动无头 `config apply` 或引导至独立终端 `agent-hud config` TUI Config Studio。
  - **原生 JSON 补丁解析与类型转换**：`--expected-sha256` 可选（`flag.Visit` 区分未传与显式空串 `""`）；`--patch-json` / `--patch-stdin`（严格 256 KiB 上限，超限退 `2`）互斥且与 `--set`/`--unset` 互斥；基于 `hujson.Parse` 原始 AST 校验拒绝重复键、未知顶层键（仅 `set`/`unset`）、经 `config.ParseConfigPath` 规范化后的路径别名与父子路径重叠、递归 `null` 及 JSON 对象值；原生值按目标字段类型转换：`string` 原样传入、`bool` → `"true"|"false"`、`json.Number` 保留精度（整数字段按精确有理数规范化 `1.0`/`1e0`/`2.4e1` → `"1"`/`"24"` 并拒 `3.5`，浮点字段拒 NaN/Inf）、`array` 校验无 `null` 元素后序列化为紧凑 JSON 数组串交由 `ValidateAndCoerceSet`。
  - **双层与跨宿主继承校验及事务保护**：`--dry-run` 与正式提交共用候选配置构建——先做目标作用域稀疏 `ValidateProfile`，再安全合并全局+工作区对照层，并**对全部 4 宿主分别执行 `config.ResolveForHost(merged, host)` 校验合并继承后的跨字段阈值（如基础 `warn=70` + `hostOverrides.codex.critical=65` 必须拒绝并退 `2`）**；无变化零写盘不覆写 `.undo.jsonc`；首次创建文件不写空 `.undo.jsonc`（`undoAvailable=false`）；正式写入目标失败时恢复原 `.undo.jsonc`；`jsonc.Store.Undo` 无备份包装哨兵 `port.ErrNoUndoBackup`。
  - **`config preview` 合并候选与保格式脱敏**：先对安全合并后的候选 `DraftProfile` 执行 `RedactProfileForOutput` 再送入 `PreviewUseCase`（既彻底脱敏草稿中的凭据/邮箱，又**绝不对最终 ANSI 渲染串调用会破坏换行与空格对齐的 `layout.RedactText`**）；当 `--format uitree` 时同源额外渲染一份 ANSI，仅剥离 SGR/OSC-8 控制序列（不压缩连续对齐空格）并对每行运行保空格脱敏 `RedactPathSensitive` 生成真实 HUD `plainLines`（合法空帧 `"null"` 返 `[]`）。
- **[决策] 刷盘可验证无条件 Daemon 关停（仅限显式卸载）**（用户明确决定 + 代理细化）：
  - 版本仲裁例外**严格限定于显式卸载**（`port.DaemonShutdownController.Shutdown`），普通升级与 `doctor --fix` 继续沿用 `ADR-0009` 的 `ShutdownIfOutdated`。
  - 新增 `app.RunShutdownCoordinatorWithResult(...) ShutdownReport`（保留既有 `RunShutdownCoordinator` 签名兼容），返回各阶段 `OK`/`TimedOut`/`Panicked`/`StageErrors`。
  - `daemon.Server.Run` 在 `Listen()` 成功后至 `RunShutdownCoordinatorWithResult` + `cleanupSock()` + 原子写出 `<CacheDir>/daemon-last-shutdown.json`（含 `pid`/`requestId`/`ok`/`timedOut`/`stageErrors`）全部结束后方释放 `<CacheDir>/daemon-live.lock`。
  - `Shutdown(ctx)` 持 `daemon-upgrade.lock`（不锁 `daemon-start.lock`），显式区分 4 类结果：`"not_running"`（确认端点不存在且无活 `daemon-live.lock`）、`"shutdown"`（IPC `shutdown` 携带唯一 `requestId` 收到 `ok` 后等待 `!Probe.Running` + `daemon-live.lock` 释放/死亡 + 当 `peerPID != os.Getpid()` 时 OS 核验进程退出 + 校验 `daemon-last-shutdown.json` 的 `requestId` 匹配且 `ok==true && !timedOut`；或 POSIX 四重 OS peer-cred 校验 legacy v1 退出）、`"removed_stale_socket"`（死 socket 已删且无活 `daemon-live.lock`）、`"failed"`（刷盘失败/超时/panic/无收据、拨号权限/超时错、Windows 旧版 v1 `errPeerCredUnsupported` fail-closed、或非 daemon 进程）。仅前三者放行 Phase B，`"failed"` 阻断 Phase B。
- **[决策] 跨进程屏障、冻结目标日志、精确白名单与完整 Codex/Agy 恢复矩阵**（用户明确决定 + 代理细化）：
  - **结构化跨宿主依赖快照（替代健康指标 `Wired`）**：`UninstallHostStore.InspectHostDependencies(host)` 返回 `HostDependencySnapshot{Host, ProbeComplete, ProbeError, SettingsPath, HooksPath, SkillPath, PrimarySlotOwnership, PrimarySlotCommand, HooksOwned, MCPOwned, SkillStatus, BackupAvailable, ReferencesManagedBinary, ReferencesCurrentBinary, ReferencesManagedPiPackage, BoundBinaryPaths, ActiveArtifacts, PendingRestoreDigests, ObservedPackageDigests}`（独立检查主槽位/Hooks/MCP/Pi `packages[]`；Pi 存在任意活跃 `agent-hud` 包条目时因 `adapters/pi/binary.ts:61-64` 隐式解析稳定路径，必置 `ReferencesManagedBinary=true`；任一解析失败置 `ProbeComplete=false` fail-closed 阻断依赖 purge）。`UninstallService` 合并 `cleaner.ResolveBaseTargets()` 与各宿主 `InspectHostDependencies` 的 `SettingsPath`/`HooksPath`/`SkillPath` 组装冻结 `ResolvedTargets`，确保 `paths` 与 `settings` 零重复逻辑与零循环依赖。
  - **先纯只读预检，后持共享屏障锁复检**：`UninstallService.Apply` 先无锁完成全部参数/`--confirm-purge`/只读日志/目标路径漂移/依赖快照校验（零目录、零锁创建）；通过后再获取最外层 `<DataDir>/uninstall.lock` 并于锁内复检。非热路径生命周期写入者（`wire`/`init --apply`/`doctor --fix`/`config` 写操作/`EnsureEmbeddedPiPackage`/`daemon` 启动/`sync` 获取 flock 前）执行无阻塞 `paths.IsLockHeldAlive(uninstall.lock)` 检查，检测到活跃卸载立即快速失败（`port.ErrUninstallInProgress`），与 `uninstall` 的外→内锁序严格无环。
  - **冻结目标路径的卸载日志（`UninstallJournal`）**：`UninstallJournalRequest` 冻结首次解析的全部 `ResolvedTargets`（`ConfigDir`/`CacheDir`/`DataDir`/`StableBinaryPath`/`SocketPath`/`PiPackageDir`/各宿主 `HostSettings`/`HostHooks`/`HostSkills`）；每步写 `in_progress` 检查点（含 Pi `ExpectedRestoredSources`）与终态，任意日志写盘失败立即中止后续操作并退 `1`。`--resume` 校验：`no_uninstall_journal`（退 `2`）、`unfinished_uninstall_journal`（退 `2`）、`resume_plan_mismatch`（退 `2`）、`resume_target_drift`（当前环境解析路径与日志 `ResolvedTargets` 不一致，退 `2`），继承原请求后仍强制核验 `--confirm-purge`，并重检已 `done` 宿主实时后置条件（期间被重新接线则自动重新解绑）。
  - **Agy 与 Codex 完整恢复矩阵**：
    - Agy：`settings.json.lock → hooks.json.lock` 先读双文件与双备份再提交；`unwireAgyHooks` 非 `os.ErrNotExist` 读错一律报错；二阶段提交失败回滚首文件与备份并上报回滚错；`statusLine` 第三方时保留不动，独立剥离自有 `hooks.json["agent-hud"]`（保 `"orca-status"`）与受管 Skill。
    - Codex：`wireCodex` 对显式 `status_line_provider = "default"` 亦在 `codex-statusline.json` 记录 `HadPrevious=true, Literal="default"`（不触发冲突）；`UnwireForUninstall` 独立按 `(providerOwnership, mcpOwnership, featurePrevious)` 处理：`provider` 自有时恢复原 provider（含 `"default"`）并按三态恢复 `features.tui_extensions_statusline`（用户绑定后已改写为非 `true` 时不覆盖）；`provider` 为第三方或 `unknown` 时保留 `status_line_provider` 与 `features.tui_extensions_statusline` 不动；`mcp` 自有时删除并按需恢复 `replacedMcpTableRaw`（保留远程 `url` MCP）；**部分消费时更新保留 `codex-statusline.json` 中未消费字段而非删除整份备份**；写前必过 `BurntSushi/toml` 双校验。既有 `HostSettingsStore.Unwire` 维持第三方退出码 `3` 契约。
  - **精确锚定 Phase B 白名单、父目录非 symlink 与活锁/`.flock` 保护**：
    - Phase A 或 Phase B 任一步 `"failed"` 立即阻断后续全部 Phase B 步骤（严禁继续删二进制），保留日志退 `1`。
    - 所有目标先逐级 `Lstat` 校验受管根目录及父目录（如 `<DataDir>` 与 `<DataDir>/bin`）均非 symlink 且规范路径不越界，并检测 `ConfigDir`/`CacheDir`/`DataDir` 重合/包含关系：
      - `purge.cache`：仅删 `<CacheDir>` 下精确受管子目录（非 symlink：`buckets/{git,transcript,workspace,sysmem,custom}` + `buckets/.last-prune`、`hooks/`、`sessions/` 含 `.hmac-[0-9]+\.tmp`、`cost-state/`、`sync-state/` 中精确 `pricing.json`/`quota-agy-last.json`/`^quota-[A-Za-z0-9_-]+\.json$`/`^\.stub-[0-9a-f]{8}$` 及仅在非阻塞 `TryLock` 确认无活跃 `sync` 后移除的 `pricing.flock`/`quota-agy.flock`）与精确受管顶层文件（`daily-cost-v2.json`、`daily-cost-v2.json.lock`、`daily-cost.json`、`daily-cost.json.lock`、`pricing-catalog.json`、`pricing-catalog.json.lock`、`^quota-snapshot(-v2)?-[A-Za-z0-9_-]+\.json(\.lock)?$`、`daemon.sock`、`daemon-last-shutdown.json`、`daemon-start.lock`、`daemon-upgrade.lock`、`daemon-live.lock`、`^\.tmp-[0-9]+$`）。任何 `.lock` 经 `CheckLockLiveness` 检为 `LockAlive` 或 `.flock` 检为活跃即**直接失败并阻断后续步骤**，绝不删除活锁；日常 `SweepOrphans` 永久排除 `*.flock` 的既有契约不变。
      - `purge.pi_package`：持 `pi-package.lock` 仅删 `pi-package/`、`pi-package.prev/`、`^pi-package\.stage-[0-9]+$`，释放锁后清理。
      - `purge.config`：持 `config.jsonc.lock` 仅删 `config.jsonc`、`config.undo.jsonc`、`^\.agent-hud-cfg-[0-9]+$`、`^config\.corrupt-\d+-[0-9a-f]{4}\.jsonc$`（保留用户自建副本与 `locales/` 并报告），释放锁后清理。
      - `purge.data_residuals`（仅 `--purge all`）：仅当全部 4 宿主无依赖且无保留备份时清理 `wire-state/`、`backups/`。
      - `purge.binary`（最后一步）：校验 `<DataDir>`、`<DataDir>/bin` 及 `<DataDir>/bin/agent-hud[.exe]` 均非 symlink 后删除托管二进制与空 `bin/`；**仅对确认的 Windows 正在运行二进制文件占用错误**（独立平台谓词判定）标 `"manual_required"`（退出码 `0`、`manualActionRequired=true`），普通权限/I/O 错标 `"failed"`（退出码 `1`，保留日志）。
- **[决策] 全报告递归脱敏边界与逐命令退出码决策表**（代理细化）：
  - 所有报告（含 `DoctorReport`、**`RepairReport`（涵盖 `Actions[].Message` 与 `PostReport`）**、`InitDetectReport`、`InitApplyReport`、`ConfigInspectReport`、`ConfigPatchResult`、`UninstallPlan`、`UninstallReport`、`SyncReport` 及错误信封）均在最终输出边界经统一展示投影脱敏；内部磁盘操作始终使用未脱敏真实值。
  - **逐命令退出码决策表**：
    - `init`：`0` 成功/只读 `--detect`；`1` `config_conflict`/运行期错/`partial_failure`/`uninstall_in_progress`；`2` `invalid_args`/`validation_error`/`corrupt_config`；`3` `foreign_conflict`。
    - `config inspect/apply/themes/preview/undo/reset`：`0` 成功/`dryRun`；`1` `config_conflict`/运行期错/`uninstall_in_progress`；`2` `invalid_args`/`validation_error`/`corrupt_config`/`no_undo_backup`；非 TTY 交互 `setup`/`config`/`config --wizard` 恒为 `2`。
    - `doctor [--fix]`：保持既有契约（`0` 健康或全修复后检通过；`1` `!OK`/损坏配置无法恢复/任一 action `failed`；`2` 非法标志/非法 `--host`）。
    - `sync`：保持 `#2` 既有契约（`0` 成功/跳过/缓存命中/配置异常 fail-closed 离线；`1` 目标失败/服务不可用；`2` 非法参数/组合；完整保留 `--config`/`--host`/`--background`）。
    - `uninstall`：`0` 成功/`--plan`/仅剩确认的 Windows 锁定 `manual_required`；`1` `partial_failure`/锁争用/日志写错/Daemon 关停失败/Phase B 硬失败；`2` `invalid_args`/`purge_confirmation_required`/`active_hosts_depend_on_target`/`no_uninstall_journal`/`unfinished_uninstall_journal`/`resume_plan_mismatch`/`resume_target_drift`。
- **[决策] Pi 扩展并发安全、严格取消零写盘与恢复显示指引**（用户明确决定 + 代理细化）：
  - `adapters/pi/commands.ts` 零外部依赖，导出名统一为 `AGENT_HUD_SUBCOMMANDS`，同步纳入 `pi_embed.go`、`pi_embed_arch_test.go`（含违禁旧文案检查）与 `pi_embed_wire_test.go` 提取完整性验证。
  - 每次 `execCli` 均同步子进程 `env.PWD = ctx.cwd`，并对支持 `--cwd` 的命令（`init`、`config inspect/apply/preview/undo/reset`、`doctor`、`sync`、`uninstall`；`config themes` 无 `--cwd`）显式传递 `--cwd <ctx.cwd>`。
  - **严格取消零写盘与冲突重确认**：任意 `ctx.ui.select`/`confirm`/`input` 取消（`undefined`/`false`）立即中止、保持原 HUD 表面、**零写命令调用**；卸载显式区分「仅 Phase A 解绑与停服」和「Phase A + Phase B 清理本地数据」，后者再经独立二次确认，拒绝二次确认整体中止；遇 `config_conflict` 重查并提示差异，**严禁自动重提交**，须由用户再次确认。
  - **卸载期独占门禁与失败后指引**：`extension.ts` 维护 `uninstalling` 门禁，卸载前切 `off` 并阻断 `mountSurface`/`scheduleRender`/`dispatchRender`/`reload`/`session_start`/并发命令；结束后无论成败停留在 `off` 并释放门禁，失败时指引用户重试 `/agent-hud uninstall` 或显式运行 **`/agent-hud footer` / `/agent-hud below` / `/agent-hud above`** 恢复显示（不误导执行保持 `off` 的 `/agent-hud reload`）。
- **[ADR] [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)**：记录上述长期架构边界与被否方案。

## 术语（本特性局部术语）

- **受管技能副本（Managed Skill Copy）**：由 `init`/`wire` 从根包 `PiPackageFS` 同步到 Claude/Agy/Codex 用户 `skills/agent-hud/SKILL.md` 并经 `wire-state` `skillManaged=true` + SHA-256 与非 symlink 三态归属保护的指令文件。_Avoid_：CopiedPrompt、GlobalSkill。
- **卸载日志（UninstallJournal）**：落盘于 `<DataDir>/uninstall-journal.json`（`0600`）的多步卸载事务检查点，在 `<DataDir>/uninstall.lock` 保护下持久化不可变请求快照（含冻结的 `ResolvedTargets`）与各步骤 `in_progress`/终态及预期后置状态，支撑中断后幂等 `--resume` 恢复并在完成后清理。_Avoid_：UninstallLog、RollbackDB。
- **宿主依赖快照（HostDependencySnapshot）**：卸载预检使用的结构化只读逐宿主引用视图，独立报告主槽位归属/备份/Hooks/MCP/Pi `packages[]` 对受管二进制与托管 Pi 包的实际引用（含 Pi 对稳定二进制的隐式引用）及探测完整性（`ProbeComplete`），区别于健康指标 `Wired`。_Avoid_：WiredFlag。
- **二进制状态快照（BinaryStatus）**：只读探测值对象，描述当前执行路径、托管稳定路径存在性与版本匹配状态、`PATH` 命中与遮蔽（`pathShadowed`）状态及对应 Shell 的可复制 `PATH` 配置指引。_Avoid_：PathInfo。

## 参与者与适用行为

| 参与者 | 入口 | 适用行为与错误路径 |
|---|---|---|
| **Claude Code / Agy / Codex 内置 Agent** | `/agent-hud [init\|config\|doctor\|uninstall\|sync]`（经受管或插件 `skills/agent-hud/SKILL.md` 激活） | 通过宿主的原生多选问答向用户采集选择，仅调用确定性 `agent-hud ... --json` 子命令；遇 `foreign_conflict`（退出码 `3`）向用户展示冲突并显式确认后再传 `--replace-hosts`；遇 `purge_confirmation_required` 单独二次确认后再传 `--confirm-purge`；遇 `config_conflict` 重新 `config inspect --json` 并向用户确认差异后再提交。 |
| **Pi 终端用户** | Pi 内输入 `/agent-hud [子命令]` | 直接由 `adapters/pi/extension.ts` + `commands.ts` 响应：既有 `footer\|below\|above\|off\|status\|reload` 零变化；无参或 `init\|config\|doctor\|sync\|uninstall` 通过原生 `ctx.ui.select/confirm/input/notify` 驱动无头 `--json` 引擎（同步 `env.PWD` 与 `--cwd`）；任意对话取消安全中止零写盘；配置冲突禁自动重提交；卸载全程持有 `uninstalling` 独占门禁阻断重连，失败后指引重试或 `/agent-hud footer\|below\|above`；非交互模式（`!ctx.hasUI`）优雅降级为通知与 CLI 指引。 |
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

**关键扁平 JSON 契约摘要**（所有新增布尔诊断字段显式序列化不加 `omitempty`，列表字段空时输出 `[]` 而非 `null`）：
- `config inspect --json`：`{ ok, scope, path, exists, valid, errorCode?, error?, rawSha256, hasUndo, editableRaw?, editableProfile, effectiveProfile, hostOverrideKeys, securityWarnings }`。
- `init --detect --json`：`{ ok, binary: BinaryStatus, config: InitConfigStatus, hosts: [InitHostCheck], themes, presets, locales, pathStyles }`。
- `init --apply --json`：`{ ok, errorCode?, error?, conflictHosts?, binary: BinaryInstallResult(内联扁平含 action/reason/sourcePath/targetPath/wiredBinaryPath 及全部 BinaryStatus 字段), configAction, configPath, newSha256?, hosts: [InitHostResult], postCheck?: InitPostCheck }`。
- `uninstall --plan --json`：`{ ok, hasUnfinishedJournal, journalSummary?, requiresConfirmPurge, blockingReasons, dependencies: [HostDependencySnapshot], steps: [UninstallStepPlan], manualFollowups }`。
- `uninstall --apply --json`：`{ ok, errorCode?, error?, runId, resumed, journalPath?, manualActionRequired, steps: [UninstallStepResult], manualFollowups }`。

### 2. 六边形端口与模块边界（严格遵守 `internal/arch_test.go`）

- **`internal/port/inbound.go`**（新增用例与完整显式 JSON tag DTO，既有接口零破坏；完整 Go 结构体定义见实施计划 T01）：
  - 哨兵错误：`ErrNoUndoBackup`、`ErrUninstallInProgress`。
  - `InitUseCase`：`Detect(ctx context.Context, req InitDetectRequest) (InitDetectReport, error)`、`Apply(ctx context.Context, req InitApplyRequest) (InitApplyReport, int, error)`。
  - `ConfigLifecycleUseCase`：`Inspect(cwd string, project bool) (ConfigInspectReport, error)`、`Apply(req ConfigPatchRequest) (ConfigPatchResult, error)`、`Themes() ThemeCatalogReport`（`ThemeCatalogItem.Colors` 类型为 `config.ColorPalette`）、`PreviewDraft(ctx context.Context, req ConfigPreviewRequest) (ConfigPreviewReport, error)`。
  - `UninstallUseCase`：`Plan(ctx context.Context, req UninstallRequest) (UninstallPlan, error)`、`Apply(ctx context.Context, req UninstallRequest) (UninstallReport, int, error)`。
  - 既有结构体增量字段：`DoctorReport.Binary *BinaryStatus`、`HostCheck`/`HostWireStatus` 增 `SkillPath`/`SkillStatus`/`SkillError`/`WireStatePresent`/`WireStateDrift`、`WireOptions` 增 `SkipSkill`/`ExpectedForeignCommand`/`RequireForeignMatch`、`WireResult` 增 `SkillPath`/`SkillStatus`/`SkillError`。
- **`internal/port/outbound.go`**（非破坏性可选出站端口）：
  - `ConfigPatchStore`：`ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error)`、`HasUndo(targetProject bool, cwd string) bool`、`LoadRawSparse(targetProject bool, cwd string) (map[string]any, error)`。
  - `BinaryInspector`：`InspectBinary(version string, env map[string]string) BinaryStatus`；`BinaryInstaller` 嵌入 `BinaryInspector` 并增 `InstallToStable(ctx context.Context, version string, env map[string]string) (BinaryInstallResult, error)`。
  - `UninstallHostStore`：`InspectHostDependencies(host string) (HostDependencySnapshot, error)`、`InspectWireState(host string) (WireStateInfo, error)`、`UnwireForUninstall(host string) (HostUninstallResult, error)`、`EnsureManagedSkillOnly(host string) (SkillSyncResult, error)`。
  - `DaemonShutdownController`：`Shutdown(ctx context.Context) (DaemonShutdownResult, error)`。
  - `UninstallFileCleaner`：`AcquireUninstallLock() (func(), error)`、`ResolveBaseTargets() UninstallJournalTargets`、`LoadJournal() (UninstallJournal, bool, error)`、`SaveJournal(UninstallJournal) error`、`RemoveJournal() error`、`InspectPurgeTargets(cwd string) PurgeTargetInventory`、`PurgeTarget(target string, opts PurgeOptions) PurgeStepResult`。
- **`internal/app/`**：`init_service.go`、`uninstall_service.go`、`lifecycle_redact.go`（含 `RedactRepairReport` 及全部报告投影）、扩展 `shutdown_coordinator.go`（`RunShutdownCoordinatorWithResult`）、`config_service.go`/`doctor_service.go`/`repair_service.go`（零 `adapter`/`charm.land` 导入）。
- **`internal/adapter/inbound/cli/`**：`init_cmd.go`、`uninstall_cmd.go`、`config_lifecycle_cmd.go`、`json_error.go`、扩展 `root.go`；热路径 `render`/`hook`/`daemon`/`mcp` 维持 `newFastRenderRunner` 零额外启动开销。
- **`adapters/pi/` & `skills/` & 清单**：新建 `adapters/pi/commands.ts` 接入 `adapters/pi/extension.ts`，同步登记 `pi_embed.go`、`pi_embed_arch_test.go`（含违禁词检查）与 `pi_embed_wire_test.go`；重写 `skills/agent-hud/SKILL.md` 并更新 `.{claude,antigravity,codex}-plugin/*.json`。

## 行为规范（ADDED / MODIFIED）

## ADDED Requirements

### Requirement: 无头初始化探测与分步幂等应用（`agent-hud init`）

`agent-hud init` SHALL 提供只读探测模式（`--detect`）与零锁只读预检阻断、分步幂等的应用模式（`--apply`），在无 TTY 环境下支持确定性脱敏 `--json` 输出；`--apply` 必须在零锁预检阶段完成参数、配置快照与显式目标宿主第三方冲突拦截，默认原子安装当前独立二进制至 `<DataDir>/bin/agent-hud[.exe]`（除非 `--no-install-binary`），按需创建/合并全局 `config.jsonc` 并绑定目标宿主，执行期遇并发外部修改绝不覆写冲突目标（含未确认的新第三方与并发配置改写），且绝不自动修改用户 shell rc 文件。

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

#### Scenario: init 参数错误或执行期并发冲突返回确定退出码、绝不覆写并标明未执行步骤
- **GIVEN** 场景 A 无 `--detect`/`--apply` 或同传两者；场景 B 预检通过后、正式写配置/绑宿主前发生外部并发修改（省略 `--expected-sha256` 时全局配置被改写，或已授权 `--replace-hosts` 的第三方命令被另一第三方替换，或未授权宿主被第三方接管）
- **WHEN** 执行 `agent-hud init ... --json`
- **THEN** 场景 A 退出码 `2`、stdout 单行 `{"ok":false,"errorCode":"invalid_args",...}`、stderr 为空；场景 B 绝不覆写冲突的配置或第三方宿主，返回对应退出码（`config_conflict` 退 `1` / 第三方冲突退 `3`），后续未执行宿主显式标 `status="not_executed"`

---

### Requirement: 受管用户 Skill 锁序三态同步、保护与 Pi 多项原始包源快照

当对 Claude Code、Agy CLI 或 Codex CLI 执行 `init --apply`、`wire`（未传 `--no-skill`）或 `doctor --fix`（宿主 `owned && wired` 且未 `skillOptOut`）时，系统 SHALL 在统一宿主锁序下将根包 `PiPackageFS` 内嵌的唯一 `skills/agent-hud/SKILL.md` 以保守三态归属同步至对应宿主用户 `skills/agent-hud/SKILL.md` 并分离记录归属/偏好/错误于 `wire-state/<host>.json`（新建或升级后写 `wire-state` 失败均回滚 `SKILL.md`），绝不覆写或删除符号链接、非普通文件或未登记的既有文件；对 Pi 绑定时 SHALL 持久化逐项原始包源快照（重复 `wire` 继承首次替换前快照）于 `backups/pi-wire.json` 以支撑幂等恢复。

#### Scenario: 用户自定义、未登记同内容文件或符号链接 Skill 均受保护
- **GIVEN** `${CLAUDE_CONFIG_DIR}/skills/agent-hud/SKILL.md` 为外部符号链接（另含 Agy 父目录为 symlink），且 `${CODEX_HOME}/skills/agent-hud/SKILL.md` 为未在 `wire-state` 登记的既有普通文件（即使内容与内嵌 Skill 相同）
- **WHEN** 依次执行 `agent-hud wire --host claude`、`agent-hud wire --host codex`、`agent-hud doctor --fix` 与 `agent-hud uninstall --apply --hosts claude,codex`
- **THEN** 两次 `wire` 均成功且返回 `skillStatus="foreign_preserved"`；`doctor --fix` 跳过 Skill 写入；`uninstall` 解绑主配置后两处既有 Skill 文件仍原样保留

#### Scenario: --no-skill 持久化跳过、重启用、受管 Skill 升级失败补偿与 Pi 多项快照恢复重放
- **GIVEN** Claude 执行 `wire --host claude --no-skill`；Codex 已写入旧版受管 `SKILL.md` 并登记于 `wire-state/codex.json`；Pi 原有被其他包分隔的两条自定义包源（含对象过滤字段）被 `wire --host pi --package-dir /new/pkg` 替换并再次 `wire` 更换新源（另含旧 `npm:agent-hud` 迁移用例）
- **WHEN** 依次验证 `doctor --fix`、Codex 升级遇 `SKILL.md` 写入错与写 `wire-state` 失败回滚、恢复可写后经真实 `doctor --fix` 升级、Claude 再次普通 `wire` 重新启用、以及 Pi 卸载恢复与恢复后终态日志写失败再 `--resume`
- **THEN** Claude 初次 `doctor` 报 `skipped_opt_out` 且 `doctor --fix` 跳过，再次不带 `--no-skill` 的 `wire` 清除 `skillOptOut` 并安装受管 Skill；Codex 升级遇只读错保留 `skillManaged=true` 与旧 `skillSha256` 并记 `skillLastStatus="error"`，升级写 `wire-state` 失败时回滚旧 `SKILL.md` 内容，恢复后经真实 `doctor --fix` 以 `host.codex.skill="fixed"` 更新并由 `uninstall` 删文件及空目录；Pi 替换场景经重复 `wire` 仍保留首次快照并按原索引原位恢复全部原始项，终态日志写失败后 `--resume` 幂等跳过绝不删刚恢复包源；`migrated_legacy_npm` 绝不恢复失效 `npm:agent-hud`

---

### Requirement: 无头配置检查、原子补丁、主题目录与零写盘预览（`agent-hud config inspect/apply/themes/preview`）

`agent-hud config` SHALL 提供无头子命令 `inspect`、`apply`、`themes`、`preview`（及 `undo`/`reset` 的 `--json` 支持），其中 `inspect` 返回递归脱敏后的目标作用域稀疏配置、合并生效配置、`rawSha256`、`hasUndo` 与安全警告，`apply` 在单次文件锁事务内原子组合 `set` 与 `unset`、保留 JSONC 注释、完成稀疏+四宿主 `ResolveForHost` 继承后双层校验、按显式 `--expected-sha256` 执行乐观锁校验、保护 `.undo.jsonc` 一致性、严守 `ADR-0003` 工作区安全锁并支持零写盘 `--dry-run`。

#### Scenario: config apply 单次事务原子执行 set+unset、跨宿主阈值校验并验证显式 SHA-256 乐观锁
- **GIVEN** 全局 `config.jsonc` 含注释、带敏感令牌的 `customSegments` 与 `thresholds.context.warn=70`，经 `agent-hud config inspect --json` 取得 `rawSha256=S1`
- **WHEN** (1) 执行 `config apply --expected-sha256 S1 --set theme.name=nord --set layout.paddingLeft=3 --unset hostOverrides.codex.theme.name --json`；(2) 用旧 `S1` 再调；(3) 传无变化补丁；(4) 设 `hostOverrides.codex.thresholds.context.critical=65`（低于全局 `warn=70`）
- **THEN** (1) 退出码 `0`，单次写盘生成一份 `.undo.jsonc`，原注释保留，JSON 输出零明文凭据且 `newSha256 != S1`；(2) 退出码 `1`、`config_conflict` 零改动；(3) 不覆写 `.undo.jsonc`；(4) 跨宿主 `ResolveForHost` 校验拒绝写盘并退 `2`

#### Scenario: config apply 逐类独立拒绝非法补丁、超大 stdin 与混用标志并保证干跑零写盘
- **GIVEN** 工作区目录 `ws` 下无 `.agent-hud.jsonc`
- **WHEN** 独立执行各负例：(1) `--project --cwd ws --patch-json '{"set":{"customSegments.bad.command":"echo hi"}}'`；(2) 非精确浮点 `layout.paddingLeft: 3.5`；(3) 未知顶层字段 `"extra": 1`；(4) 重复 JSON 键；(5) 路径别名（`layout.paddingLeft` vs `/layout/paddingLeft`）与父子重叠（`layout.rows` vs `layout.rows.0`）；(6) 递归 `null`；(7) `--patch-json` 混用 `--set theme.icons=ascii`；(8) `--patch-stdin` 超过 `256 KiB`；再执行正例：(9) `layout.paddingLeft: 1.0` 与 `layout.path.maxLength: 2.4e1`；(10) `--project --cwd ws --patch-json '{"set":{"theme.name":"capsule"}}' --dry-run --json`
- **THEN** (1)–(8) 每项均独立退出码 `2`（`validation_error` / `invalid_args`）且零写盘；(9) 正常接受（写 `1` 与 `24`）；(10) 退出码 `0`、`dryRun=true` 返回安全合并后有效预览配置且磁盘未创建 `.agent-hud.jsonc` 或锁文件

#### Scenario: config inspect 损坏配置与 config undo 无备份返回确定性结构化错误
- **GIVEN** 全局 `config.jsonc` 含语法损坏且无 `.undo.jsonc`
- **WHEN** 分别执行 `agent-hud config inspect --json` 与 `agent-hud config undo --json`
- **THEN** `config inspect --json` 退出码 `2`，输出 `ok=false`、`valid=false`、`errorCode="corrupt_config"`、`hasUndo=false` 及脱敏错误；`config undo --json` 退出码 `2`，输出 `{"ok":false,"errorCode":"no_undo_backup","error":"..."}`

#### Scenario: config themes 与 config preview 提供零写盘主题目录、全局继承草稿与保格式脱敏投影
- **GIVEN** 全局配置设 `locale="zh-CN"`、`theme.name="nord"`，草稿或配置中含带凭据的自定义文本，工作区存在 `.agent-hud.jsonc`，无 TTY
- **WHEN** 执行 `agent-hud config themes --json`、`agent-hud config preview --project --host claude --format ansi --set theme.name=tokyo-night --width 120 --json` 与 `agent-hud config preview --project --host codex --format uitree --set theme.name=tokyo-night --width 120 --json`（另测合法空帧 `"null"`）
- **THEN** `config themes` 返回全部 6 套内置主题（`colors` 序列化自 `config.ColorPalette`）与枚举；ANSI 预览保留 `\x1b[` SGR 色彩与列宽对齐空格且脱敏凭据；UiTree 预览保留全局 `zh-CN` 基线、`output` 为合法 Codex `UiTree` JSON、`plainLines` 为保留对齐的真实 HUD 纯文本行（空帧返 `[]`），且磁盘配置零修改

---

### Requirement: 刷盘可验证的无条件安全伴生 Daemon 关停

`port.DaemonShutdownController` SHALL 仅用于显式卸载路径提供无版本门控的 `Shutdown(ctx)` 方法，沿用 `ADR-0009` 的 `daemon-upgrade.lock` 锁序、协商式 IPC `shutdown`（先回 `ok` 再退出）及仅对已验证旧版 v1 的四重 OS peer-cred 校验，并通过 `RunShutdownCoordinatorWithResult` + `<CacheDir>/daemon-last-shutdown.json` 请求令牌收据 + `<CacheDir>/daemon-live.lock` 证明刷盘成功与完整退场，显式区分 `not_running` / `shutdown` / `removed_stale_socket` / `failed`，绝不误杀非 `agent-hud daemon` 进程或在刷盘失败/超时/结果不明时放行 Phase B。

#### Scenario: 同版本或 dev 构建独立子进程 Daemon 经 IPC 完整刷盘并写成功收据后才返回 shutdown
- **GIVEN** 以独立子进程运行当前同版本（或 `"dev"` 版本）`agent-hud daemon`，挂接延迟 150ms 刷盘的账本 flusher；另含 flusher 返回错误、超时、panic 及异常强杀无收据四组负例
- **WHEN** 调用 `DaemonShutdownController.Shutdown(ctx)`
- **THEN** 正常组返回 `action="shutdown"` 与 `method="ipc_shutdown"` 时，账本已刷盘、`<CacheDir>/daemon-last-shutdown.json` 令牌匹配且 `ok=true && !timedOut`、`<CacheDir>/daemon-live.lock` 已释放、socket 已清理且子进程 PID 已退出；四组负例均返回 `action="failed"` 阻断 Phase B

#### Scenario: 死 socket 自动清理，拨号权限错、Windows 旧版 v1 与非 daemon 进程均 fail-closed 返回 failed
- **GIVEN** 场景 A 为残留死 Unix socket 且无活 `daemon-live.lock`；场景 B 为非 `agent-hud daemon` 进程监听端点或未通过四重 OS peer-cred 校验（含 Windows `errPeerCredUnsupported`）；场景 C 为拨号权限错/超时
- **WHEN** 分别调用 `DaemonShutdownController.Shutdown(ctx)`
- **THEN** 场景 A 删除死 socket 返回 `action="removed_stale_socket"`；场景 B 不发任何终止信号、进程存活且返回 `action="failed"`；场景 C 返回 `action="failed"`（绝不误判为 `not_running` 放行 Phase B）

---

### Requirement: 两阶段跨进程互斥、冻结目标日志的可恢复安全卸载（`agent-hud uninstall --plan/--apply`）

`agent-hud uninstall` SHALL 提供纯只读无锁的 `--plan` 预览模式与先无锁预检、再持 `<DataDir>/uninstall.lock` 共享屏障锁、由 `<DataDir>/uninstall-journal.json`（冻结首次 `ResolvedTargets` 与每步 `in_progress`/预期后置状态）驱动的两阶段 `--apply` 模式：跨宿主依赖预检基于结构化 `HostDependencySnapshot`（含 Pi 隐式稳定二进制依赖）；Phase A 尽力完成全部目标宿主解绑（保留第三方主槽位、Codex `tui_extensions_statusline` 与未消费备份字段，仍精准剥离自有 Hooks/MCP/受管 Skill）与刷盘可验证 Daemon 关停；Phase B 仅在显式分项 `--purge-*`（或 `--purge all`）+ `--confirm-purge`、通过锁内依赖重检且 Phase A 零失败时按精确锚定白名单（校验父目录非 symlink、活锁/在用 `.flock` 与 XDG 重合/包含）依次执行 `cache → pi_package → config → data_residuals(仅 --purge all) → binary`，任一日志写错或 Phase B 硬失败立即中止后续不可逆步骤，且绝不自动删除外部二进制、非受管副本、自定义 `locales/` 或工作区 `.agent-hud.jsonc`。

#### Scenario: 卸载计划严格只读无锁并基于结构化依赖快照识别第三方保留、Pi 隐式依赖与工作区配置
- **GIVEN** Claude 已接线、Codex 主槽位为第三方但 `[mcp_servers.agent-hud]` 自有、Pi 通过本地/git 包隐式依赖稳定二进制、`cwd` 存在 `.agent-hud.jsonc`
- **WHEN** 执行 `agent-hud uninstall --plan --purge all --cwd <cwd> --json`
- **THEN** 退出码为 `0`，stdout 返回有序步骤清单、`dependencies` 快照（含 `primarySlotOwnership`/`backupAvailable`/`referencesManagedBinary`）、`requiresConfirmPurge=true`、`manualFollowups` 提醒工作区 `.agent-hud.jsonc`；磁盘零创建任何目录、锁文件或 `uninstall-journal.json`

#### Scenario: 缺少 --confirm-purge 或未选宿主仍存在文件/隐式依赖（即使 Wired=false）时零锁零写入阻断
- **GIVEN** (1) 任意状态；(2) Codex 主槽位为第三方但自有 MCP 引用托管二进制（`Wired=false`）；(3) Pi 托管包损坏但 `packages[]` 仍引用 `<DataDir>/pi-package`（`Wired=false`）；(4) Pi 使用自定义包源隐式依赖稳定二进制
- **WHEN** 分别执行：(1) `uninstall --apply --purge-cache --json`（缺 `--confirm-purge`）；(2) 与 (4) `uninstall --apply --hosts claude --purge-binary --confirm-purge --json`；(3) `uninstall --apply --hosts claude --purge-pi-package --confirm-purge --json`
- **THEN** (1) 退 `2` `purge_confirmation_required`；(2)(3)(4) 均退 `2` `active_hosts_depend_on_target`；全部零目录/零锁/零磁盘写入

#### Scenario: 第三方接管主槽位时保留第三方配置与未消费备份并精准清理自有残留
- **GIVEN** Agy `statusLine` 为第三方但 `hooks.json` 含自有 `"agent-hud"` 与第三方 `"orca-status"`；Codex `status_line_provider` 为第三方、`tui_extensions_statusline = true`、存在自有 `[mcp_servers.agent-hud]` 且 `codex-statusline.json` 同时含原 provider 与原 MCP 备份
- **WHEN** 执行 `agent-hud uninstall --apply --hosts agy,codex --json`
- **THEN** 退出码 `0`；Agy 保留第三方 `statusLine` 与 `"orca-status"`，剥离自有 Hook/受管 Skill/`wire-state`；Codex 保留第三方 `status_line_provider` 与 `tui_extensions_statusline = true`，恢复/清理自有 MCP 且在 `codex-statusline.json` 保留未消费的 provider 备份字段；两宿主均记 `status="partial_foreign_preserved"`

#### Scenario: Phase A/B 阻断、冻结目标防漂移、共享屏障互斥、精确白名单/XDG 保护与 --resume 重检恢复
- **GIVEN** Claude 与 Agy 均接线，存在用户自定义 `config.mybackup.jsonc`、`daily-cost-notes.json.bak`、`locales/custom.json` 与外部二进制（另测 XDG 重合 `ConfigDir==CacheDir==DataDir`、父目录 symlink 与活 `.flock`/`.lock` 场景）；先将 Claude 目录设为只读运行 `--apply --purge all --confirm-purge --json`
- **WHEN** (1) 首次运行失败；(2) 未带 `--resume` 重跑；(3) 切换 `XDG_CONFIG_HOME` 后运行 `--resume --confirm-purge`；(4) 恢复原环境、恢复 Claude 可写且期间重新接线 Agy 后执行 `--apply --resume --confirm-purge --json`；(5) 另测活跃 `uninstall.lock` 阻断并发 `wire`/`config apply`/`daemon` 启动、Phase B `purge.cache` 失败（含活 `.flock`）立即阻断 `purge.binary`、以及仅确认的 Windows 运行占用返 `manual_required` 退出 `0` 而普通权限错返 `failed` 退出 `1`
- **THEN** (1) 退出 `1`、`partial_failure`，Agy `done`、Claude `failed`、Phase B 全 `blocked_by_prior_failure`，日志与备份保留；(2) 退 `2` `unfinished_uninstall_journal`；(3) 退 `2` `resume_target_drift` 拒绝操作新目录；(4) 自动继承日志请求，重检发现 Agy 重新接线并再次解绑，Claude 解绑，Phase B 仅按精确白名单清理（`config.mybackup.jsonc`、`daily-cost-notes.json.bak`、`locales/custom.json` 与外部二进制完好），最终清日志退 `0`；(5) 并发写入均受屏障阻断，Phase B 硬失败绝不执行后续 `purge.binary`

---

### Requirement: Pi 扩展原生 `ctx.ui` 生命周期命令、严格取消与卸载独占门禁

`adapters/pi/extension.ts` 与 `adapters/pi/commands.ts` SHALL 为 `/agent-hud` 注册 11 子命令自动补全（`AGENT_HUD_SUBCOMMANDS`），保留全部 6 个既有表面控制子命令（`footer|below|above|off|status|reload`），新增 `init`、`config`、`doctor`、`sync`、`uninstall` 及无参交互菜单，通过原生 `ctx.ui.select`/`confirm`/`input`/`notify` 驱动无头 `--json` 引擎并同步 `env.PWD = ctx.cwd`（对接受 `--cwd` 的命令显式传 `--cwd`）；任意对话取消零写盘且不改变 HUD 表面，配置冲突禁止自动重提交，卸载期间持独占 `uninstalling` 门禁阻断重连/重载，失败后指引重试或 `/agent-hud footer|below|above`。

#### Scenario: Pi /agent-hud config 分组菜单应用配置、同步工作区、取消零写盘且冲突须重新确认
- **GIVEN** Pi TUI 模式运行且已挂载 `footer`，进程继承 `PWD=/stale/dir`，会话 `ctx.cwd="/real/ws "`（含尾随空格）
- **WHEN** (1) 依次选「Preset & Theme」→ `tokyo-night` →「Apply」；(2) 任意对话返回 `undefined`/`false`；(3) `config apply` 返回 `config_conflict`
- **THEN** (1) 调用 `config inspect --cwd "/real/ws " --json`、`config themes --json`（不传非法 `--cwd`）、`config apply --cwd "/real/ws " --expected-sha256 <sha> --set theme.name=tokyo-night --json`（子进程 `env.PWD==="/real/ws "`），通知成功并刷新 HUD；(2) 零调用写命令且保持表面不变；(3) 绝不自动重提交，重新 `inspect` 提示差异并回到菜单等待用户明确再次确认

#### Scenario: Pi /agent-hud uninstall 二次确认取消零调用，确认后全程门禁阻断重连并在失败时给出有效恢复指引
- **GIVEN** Pi TUI 模式已连接活跃 Daemon，用户执行 `/agent-hud uninstall`
- **WHEN** (1) 用户选清理缓存但在独立二次 `ctx.ui.confirm` 返回 `false`；(2) 用户完整通过确认并在 `uninstall --apply` 执行期间并发触发 `/agent-hud reload`、`/agent-hud footer`、`session_start` 与迟到渲染回调（含失败分支）
- **THEN** (1) 整体中止，**零调用 `uninstall --apply`**，原 `footer` 表面与连接保持不变；(2) 调用 `uninstall --apply --cwd <ctx.cwd> --purge-cache --confirm-purge --json` 前置 `uninstalling=true` 切 `off` 断连，执行期间全部重连/重载/重挂载请求均被阻断，完成后停留在 `off` 并通知脱敏结果（失败分支指引重试 `/agent-hud uninstall` 或显式 `/agent-hud footer|below|above` 恢复显示）

#### Scenario: Pi 无交互 UI 或缺失二进制时优雅降级不抛异常
- **GIVEN** Pi 处于 `mode="print"`（`ctx.hasUI=false`）或二进制路径解析返回 `null`
- **WHEN** 调用 `/agent-hud`、`/agent-hud doctor` 或 `/agent-hud init`
- **THEN** 不抛未捕获异常，不调用不存在的 `ctx.ui.select`，仅通过 `ctx.ui.notify` 输出可读用法或二进制安装路径指引；既有 `/agent-hud footer|below|above|off|status|reload` 全部行为保持不变

---

### Requirement: 统一结构化 Agent Skill 与四端插件清单同步

`skills/agent-hud/SKILL.md` SHALL 定义 Claude Code / Agy / Codex 统一 `/agent-hud <init|config|doctor|uninstall|sync>` 路由与原生多选问答流程（含 5 大高频配置分组），严格基于无头 `--json` 引擎而非手改配置文件，强制第三方冲突确认、配置冲突重确认与卸载二次确认，并明确引导独立终端 `agent-hud config` TUI Config Studio 与 `PATH` 指引；各宿主插件清单同步更新元信息与推荐提示词（含 Codex `interface.defaultPrompt` 与 Agy `suggestedPrompts`）并通过全部官方与仓库校验器。

#### Scenario: 单源 SKILL.md、内嵌 commands.ts 与四端插件清单通过全量自动化与官方校验
- **GIVEN** 已更新 `skills/agent-hud/SKILL.md`、`.claude-plugin/*.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`、`pi_embed.go` 与 `pi_embed_arch_test.go`
- **WHEN** 执行 `pi_embed_arch_test.go`、`pi_embed_wire_test.go`、`codex_manifest_test.go`、`state_and_manifest.test.ts`、`python3 scripts/bump-version.py --verify-sync`、`claude plugin validate .`、`claude plugin validate .claude-plugin/marketplace.json` 与 `agy plugin validate . --strict`
- **THEN** 全部测试与校验均通过，内嵌 `PiPackageFS` 与实际提取目录均包含 `adapters/pi/commands.ts` 与最新版 `skills/agent-hud/SKILL.md`（均通过违禁旧提示检查），保留 `--host codex` / `/statusline` / `agent-hud mcp` 锚点及 Codex `interface.defaultPrompt` / `skills` / `mcpServers` 路径与 Pi 零运行依赖声明

## MODIFIED Requirements

### Requirement: 既有单宿主绑定（`agent-hud wire`）— 增量支持受管 Skill 同步、`--no-skill`、Pi 多项原始快照、Codex `"default"` 备份与非致命 Skill 错误上报

`HostSettingsStore.WireWithOptions` 与 `agent-hud wire --host <h>` SHALL 保持全部既有四宿主绑定、三态冲突退出码 `3`、Hooks 安装、Pi 离线包提取与原始备份回滚契约，同时新增可选 `--no-skill`（`WireOptions.SkipSkill`）与活跃卸载屏障检查：对 Claude/Agy/Codex 默认在统一锁序下同步单源受管 `SKILL.md` 并在 `WireResult` 与 `wire-state/<host>.json` 返回 `skillPath`/`skillStatus`/`skillError`（`foreign_preserved` 不覆写也不阻断；遇目录权限错误记 `skillStatus="error"`、不回滚主绑定并在 CLI stderr 输出脱敏非致命告警；传 `--no-skill` 持久化 `skillOptOut=true`；不带 `--no-skill` 再次执行清除 `skillOptOut`）；Pi 持久化多项原始包源快照并继承首次快照；Codex 对显式 `status_line_provider = "default"` 记录原值备份。

#### Scenario: wire 遇受管 Skill 目录只读时保留主绑定、返回 skillStatus="error" 并在 CLI 输出非致命告警
- **GIVEN** Claude `settings.json` 可写，但 `${CLAUDE_CONFIG_DIR}/skills` 目录设为只读
- **WHEN** 执行 `agent-hud wire --host claude`
- **THEN** 退出码为 `0`，`statusLine` 与 Claude Hooks 正常写入并保留，stderr 输出脱敏非致命 Skill 告警，`wire-state/claude.json` 中 `skillManaged=false` 且 `skillLastStatus="error"`

---

### Requirement: 环境诊断与安全自愈（`agent-hud doctor [--fix]`）— 增量输出二进制/PATH、Skill 状态、语义漂移与全量 `RepairReport` 脱敏，并以独立 action 安全修复受管 Skill

`DoctorService.Diagnose` SHALL 保持严格只读无锁（`ReadOnly: true, SkipSnapshot: true`，绝不创建锁文件）与既有 `OK` 判定逻辑及退出码 `0`/`1`/`2`，在 `DoctorReport` 中增量输出经脱敏投影的 `binary`（含稳定路径、`pathShadowed` 与对应 Shell `PATH` 指引），在每项 `HostCheck` 中增量输出 `skillPath`、`skillStatus`、`wireStatePresent` 与按 5 条规则判定的语义化 `wireStateDrift`；`RepairService.Repair`（`doctor --fix`）SHALL 保持不隐含 `--replace`、不自动接线未选宿主红线，返回前经 `RedactRepairReport` 递归脱敏外层 `Actions[].Message` 与 `PostReport`，Hooks 修复优先沿用宿主当前已绑定有效二进制路径，对 `owned && wired` 且 `skillStatus` 为 `missing` 或 `outdated_managed` 的 Claude/Agy/Codex 宿主以独立 action ID `host.<h>.skill` 执行幂等修复与后置验证，在统一锁序下读改合并 `wire-state/<host>.json`，跳过 `foreign_preserved` 与 `skipped_opt_out`。

#### Scenario: doctor 只读报告稳定路径/PATH、正反语义漂移，doctor --fix 全量脱敏并独立修复受管 Skill
- **GIVEN** Agy 已绑定（指向自定义有效路径 `/custom/bin/agent-hud`）且缺 Hooks 与受管 `SKILL.md`（另含一例含凭据错误消息与 Pi 路径供验证 `RepairReport` 脱敏）、Claude 绑定正常仅用户改过无关 `settings.json` 字段、Codex 曾由 `wire` 绑定但受管 `SKILL.md` 被外改触发正向漂移、`<DataDir>/bin/agent-hud` 不在 `PATH` 中
- **WHEN** 先执行 `agent-hud doctor --host all --json`，再连续两次执行 `agent-hud doctor --fix --host all --json`
- **THEN** `doctor` 退出码 `0` 零写盘零锁，原始 JSON 显式包含 `binary.inPath=false`、`binary.pathGuidance != ""`、Claude `wireStateDrift=false`、Codex `wireStateDrift=true`、Agy `skillStatus="missing"` 且零凭据泄露；首次 `doctor --fix` 的完整 `RepairReport`（含 `actions[].message`）零凭据泄露，同时产生 `host.agy.hooks="fixed"`（使用 `/custom/bin/agent-hud`）与 `host.agy.skill="fixed"`；第二次 `doctor --fix` 全部 action 均为 `skipped`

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

1. **Windows 运行中自删与旧版 Daemon 限制**：Windows 禁止删除正在执行的 `.exe` 文件。`uninstall --apply --purge-binary --confirm-purge` 必须将 `purge.binary` 置于最后一步；**仅当确认为 Windows 正在运行二进制的共享/文件占用错**时标 `manual_required`、清理 `uninstall-journal.json` 并在 `manualFollowups` 给出精确单行删除命令（返回退出码 `0`、`manualActionRequired: true`），普通权限或 I/O 错误保持 `failed`（退出码 `1` 并保留日志）。Windows 遇到不支持协商 IPC `shutdown` 的旧版 v1 Daemon 时遵循 `peer_windows.go` fail-closed 返 `failed` 并阻断 Phase B。
2. **XDG 目录重合/包含与活锁保护**：当用户将 `XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`XDG_DATA_HOME` 设为相同或嵌套目录时，禁止盲目 `os.RemoveAll`；所有 Phase B 清理均按精确锚定白名单、逐级父目录非 symlink 核验、活 `.lock` / 在用 `.flock` 保护执行，保留用户自定义副本与 `locales/`。
3. **Agy 双路径分离（settings vs skills/hooks）与全量 E2E 隔离**：Agy CLI 配置在 `~/.gemini/antigravity-cli/settings.json`，而全局 Hooks 与全局 Skills 在 `~/.gemini/config/{hooks.json,skills/}`；所有 Go/TS 集成与真实二进制 E2E 必须显式隔离全套 14 项环境变量（`HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`XDG_DATA_HOME`/`CLAUDE_CONFIG_DIR`/`ANTIGRAVITY_CLI_CONFIG_DIR`/`ANTIGRAVITY_HOOKS_PATH`/`ANTIGRAVITY_SKILLS_DIR`/`CODEX_HOME`/`PI_CODING_AGENT_DIR`/`AGENT_HUD_SOCKET`/`AGENT_HUD_BIN`/`AGENT_HUD_PACKAGE_DIR`/`PATH` + 工作区 `PWD`）。
4. **Pi 卸载期并发重连、工作区 `PWD` 漂移与恢复显示**：`adapters/pi/commands.ts` 在卸载全程通过 `uninstalling` 门禁阻断重连/重载/会话重挂载，所有 CLI 调用统一同步 `env.PWD = ctx.cwd`（并对支持 `--cwd` 的命令显式传 `--cwd`），卸载失败后指引用户重试或执行 `/agent-hud footer|below|above` 恢复显示。
5. **展示脱敏、保格式预览与内部真实值隔离**：所有外部 `--json` 报告（含 `RepairReport.Actions[].Message`）、错误信封、卸载日志摘要与 Pi 通知在输出边界统一经展示投影脱敏（路径用 `layout.RedactPathSensitive`，文本与嵌套配置自由串用 `layout.RedactText`；`config preview` 先脱敏草稿再渲染保 ANSI SGR 与对齐空格），内部文件安装、绑定与清理始终消费未脱敏真实值。
