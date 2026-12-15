# agent-hud 原生生命周期与四端统一命令（agent-native-lifecycle-and-commands）设计

## 目标与成功标准

> 原始需求：路线图子项目 `#4` — `.spec-dev/roadmaps/2026-12-13-01-agent-hud-v2.md`（覆盖原始需求 `#1`：「agent-hud 配置、初始化、诊断、卸载命令流程需要重做，整合到agent内」）。

将 `agent-hud` 的初始化（`init`）、配置（`config`）、诊断自愈（`doctor`）、数据同步（`sync`）与多步可恢复卸载（`uninstall`）重构为确定性无头 `--json` 生命周期引擎，并在 Claude Code、Antigravity CLI（`agy`）、Codex CLI 与 Pi 四端统一收敛到 `/agent-hud <init|config|doctor|uninstall|sync>` 原生交互入口（Pi 同时保留既有表面控制命令并通过 `ctx.ui` 实现零跳出交互），同时完整保留独立终端 Bubble Tea v2 Config Studio / Setup Wizard 作为可选高级模式并提供清晰的二进制稳定路径与 `PATH` 指引。

**成功标准**：
1. 无头 `--json` 引擎：`init --detect/--apply`、`config inspect/apply/themes/preview`、`config undo/reset --json`（冻结 `ConfigMutationReport`）、`doctor [--fix]`、`uninstall --plan/--apply`、`sync` 在无 TTY 环境下均提供确定性、经统一输出投影脱敏的机读 JSON 契约（含 `RepairReport.Actions[].Message` 与 `config preview` 保空白/保 SGR 脱敏覆盖外部 `locales/`）；所有公开报告数组字段空时显式序列化为 `[]`、布尔诊断字段无 `omitempty`；既有交互式 `agent-hud setup`、`agent-hud config`、`agent-hud config --wizard` 在非 TTY 下的退出码 `2` 与全部现有测试零回归。
2. 四端原生命令、受管 Skill 与未完成卸载恢复：`init --apply` / `wire` 在统一宿主锁序（先检测规范路径碰撞防非重入锁自冲突）下将根包单源内嵌的 `skills/agent-hud/SKILL.md` 以保守三态归属同步至已绑定 Claude/Agy/Codex 用户 `skills/` 目录（绝不覆写或删除用户/插件既有文件与符号链接，支持 `--no-skill` 持久化跳过且不误报语义漂移，新建或升级写 `wire-state` 失败均回滚 `SKILL.md`），各端插件清单复用同一份 `SKILL.md` 并通过 `claude plugin validate .`、`agy plugin validate . --strict`、版本同步检查与 Codex/Pi 清单及提取测试；Pi 扩展 `/agent-hud` 与统一 `SKILL.md` 均支持检测 `hasUnfinishedJournal` 并携 `--expected-run-id <runId>` 引导 `--resume` 恢复（防用户确认日志 A 后被并发替换为日志 B）；Pi 保留全部 6 个既有命令并新增 5 个原生 `ctx.ui` 生命周期命令与自动补全，任意取消零写盘、冲突禁自动提交、卸载全程阻断重连。
3. 稳定二进制归属与 `PATH` 指引：`init --apply` 在只读预检通过后持事务级 `<DataDir>/lifecycle-data.flock`（`LOCK_SH`）覆盖二进制安装至最终宿主接线；`BinaryManager` 与 `scripts/ensure-binary.{sh,ps1}` 统一遵守同一可互操作发布协议（安装前与删除前均无条件拒绝含 `.git`/`go.mod`/`Makefile` 的源码仓重叠目录，按严格锁序持 `<DataDir>/bin/agent-hud.lock` 原子安装/更新至 `<DataDir>/bin/agent-hud[.exe]` 并写入 `<DataDir>/bin/.agent-hud-managed.json`，绝不自动改写 shell rc 文件；支持 `--no-install-binary` 跳过并在可识别文件名下回退绑定）；`init`/`doctor` 明确返回当前路径、稳定路径、`PATH` 命中/遮蔽状态与对应 Shell 可复制配置命令。
4. 四锁无环 OS 内核互斥、按请求隔离的同实例刷盘可验证关停与冻结目标可恢复卸载：复用并补全 `#1` 的 `<DataDir>/wire-state/<host>.json` 与全宿主原始备份（含 Pi 先写 `pi-wire.json` 再写 `settings.json`、保留多条既有非受管源不丢弃、逐项 `(index, raw)` 首次快照冻结并保留至整份卸载日志收尾方删、全链路保尾随空格本地路径与幂等多重集恢复，以及 Codex `codexProviderBackup` 原文 `PreviousProviderRaw` 与行内父表嵌套编辑）；基于结构化只读 `HostDependencySnapshot`（独立冻结 `ResolvedSettingsTarget` 与 `ResolvedHooksTarget`）执行跨宿主依赖预检（含 Pi 隐式与 Codex 已启用插件隐式稳定二进制依赖）；先纯只读无锁加载日志、核验 `--expected-run-id`、有效请求、目标与依赖，通过后沿严格无环四锁顺序（`lifecycle-data.flock` → `bin/lifecycle-binary.flock` → `lifecycle-cache.flock` → `lifecycle-config.flock`）实现零 TOCTOU、零自冲突、跨 `CacheDir` 活跃 MCP 真互斥（卸载经显式 `port.DataExclusiveLease` 传入 `UnwireForUninstall`；覆盖 `InitService`/`BinaryManager`/`settings`/`jsonc`/`RestoreCorruptFromUndo`/`SweepOrphans` 去重与域专属清扫/`ShutdownIfOutdated`/卸载 `Shutdown`/`daemon`/`mcp`/`sync` 及全部真实缓存写与剪枝边界 `FileCache.{WriteAtomic,maybePrune,PruneOlderThan}`/`HookEventStore.{Apply,CommitMatchedInvocations}`/`CostStateStore.{Save,AppendOutbox,AckOutbox,Prune}`/`CostLedger.flushReturningSummary`/`SessionSnapshotStore.SaveIfChanged`/`QuotaSnapshotStore.SaveArbitrated`/`PricingCatalogStore.Save` 与复合成本事务）；无条件伴生 Daemon 关停通过唯一 `InstanceID` + 服务全生命周期 `PersistenceErrorTracker`（覆盖 `RenderService` 行内/延迟回调、`CostStateStore.AckOutbox` 非 `ENOENT`/损坏错、`AsyncCommitQueue` 拒收/错误/panic、`AsyncSessionSnapshotStore` 与 `CostLedger` 周期/最终刷盘错，退出前先停止并等待周期刷盘退出再采最终快照）写出按请求隔离的 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json`，发 IPC 前经 `onBeforeIPC` 持久化待验证锁存，`--resume` 绝不用新拉起的替换 Daemon 或 `not_running` 消除旧实例未解决刷盘失败；Phase B 在 `--confirm-purge` 下持对应排他内核锁（含 `lifecycle-binary.flock` 防异 `XDG_CACHE_HOME` 活跃 MCP），按与真实生产者 1:1 对齐的逐目录逐文件锚定白名单（`pi-package/` 逐文件 `.manifest.json` 校验且与 `EnsureEmbeddedPiPackage`/`SweepOrphans` 共用归属叶清理策略，打开 `os.OpenRoot` 后立即 `root.Stat(".")` + `os.SameFile` 钉住目录身份）、活锁保护与未知文件默认保留规则执行，空目录自底向上方删，托管二进制仅在非源码仓且归属摘要精确匹配时最后删除（缺归属或摘要失配均保守返 `manual_required`）。
5. 架构与构建门禁：`internal/arch_test.go`、`pi_embed_arch_test.go`、`CGO_ENABLED=0` 六平台交叉编译（发布前门禁）、MCP 450ms 退出预算、日常 `SweepOrphans` 永久排除 `*.flock`、五语词典键集对齐及全部既有测试保持通过。

## 非目标

- **不重设计 HUD 渲染排版、主题调色板、计费账本或配额仲裁逻辑**：这些已由 `#1`/`#2`/`#3` 交付，本特性仅复用其既有服务与契约。
- **不移除或重写独立终端 Bubble Tea v2 TUI**：`agent-hud setup`、`agent-hud config [--project] [--wizard]`、`agent-hud inspect` / `-p` 原样保留，非 TTY 退出码 `2` 契约不可破坏。
- **不自动修改用户 shell 启动脚本（`~/.zshrc`、`~/.bashrc`、`config.fish`、PowerShell Profile）或系统目录（`/usr/local/bin`、`~/.local/bin`）**：仅输出对应 Shell 可复制的 `PATH` 指引。
- **不在 Claude Code 单独维护第二套 `commands/*.md` 子斜杠命令或复制多份 `SKILL.md`**：四端统一 `/agent-hud <subcmd>`，全部渠道共用仓库唯一 `skills/agent-hud/SKILL.md`。
- **不自动删除外部二进制、用户自定义 `locales/`、非受管配置/缓存副本、源码仓 `bin/agent-hud` 或跨仓库工作区配置**：卸载仅可按逐目录逐文件生产者白名单清理，未知文件默认保留，目录仅在确认为空后删除，严禁扫描或删除用户项目中的 `.agent-hud.jsonc`（仅检测当前 `cwd` 并在报告中提醒）。
- **不引入外部 npm 运行依赖或 `postinstall` 脚本**，完全忽略历史分支 `feature/hud-consistency`。

## 关键决策

- **[决策] 四端入口、受管 Skill 锁序状态机与 Pi 首次快照冻结/恢复状态机**（用户明确决定 + 代理细化）：
  - 四端统一 `/agent-hud <init|config|doctor|uninstall|sync>`；`init --apply` / `wire` 将根包 `pi_embed.go` 已内嵌的唯一 `skills/agent-hud/SKILL.md` 同步至 Claude（`${CLAUDE_CONFIG_DIR:-~/.claude}/skills/agent-hud/SKILL.md`）、Agy（`${ANTIGRAVITY_SKILLS_DIR:-${AGY_SKILLS_DIR:-~/.gemini/config/skills}}/agent-hud/SKILL.md`）、Codex（`${CODEX_HOME:-~/.codex}/skills/agent-hud/SKILL.md`）；Pi 固定为 `bundled_pi`。
  - **无锁只读、规范路径碰撞检测与统一宿主事务锁序分离**：`doctor`、`init --detect`、`uninstall --plan` 与预检阶段调用纯只读 `readWireStateReadOnly(host)`（零目录/零锁创建）；所有普通写路径（`Wire`/`WireWithOptions`/`Unwire`/`EnsureHooksOnly`/`EnsureManagedSkillOnly`/`EnsureEmbeddedPiPackage`）持 `<DataDir>/lifecycle-data.flock`（`LOCK_SH`），而卸载专用 `UnwireForUninstall(host, opts)` 接收并校验调用方已持有的排他租约 `opts.DataLease`（非 nil 且 `DataDir()` 匹配，**绝不重取 `LOCK_SH` 避免自冲突**）；**在获取任何宿主文件锁之前，必先经 `resolveCanonicalTarget` 解析所有涉及宿主工件（主配置、`hooks.json`、`SKILL.md`、`wire-state/<host>.json`）的规范路径并拒绝任意规范路径碰撞**（例如 `ANTIGRAVITY_HOOKS_PATH` 或符号链接解析到与 Agy `settings.json` 同一物理文件时立即 fail-closed 报错，杜绝同一非重入 PID 锁二次获取超时或架构冲突）；随后均严格按「主配置文件锁 →（Agy `hooks.json.lock`）→ Skill 目录锁（先确认父目录链非 symlink 后获取 `<skillsRoot>/agent-hud.lock`）→ 归属记录锁（`<DataDir>/wire-state/<host>.lock`）」执行。严禁吞掉 `writeWireState` / `removeWireState` 错误；**无论是首次创建还是升级覆盖受管 `SKILL.md`，写入 `SKILL.md` 后若提交 `wire-state` 失败，必须将 `SKILL.md` 回滚恢复为写前原始字节（或删除新建文件）**，杜绝文件与指纹失步误判为 `foreign_preserved`。
  - **分离建模归属、偏好与诊断结果**：`WireStateRecord`（持久化于 `wire-state/<host>.json`）分别记录归属（`skillPath`/`skillManaged`/`skillSha256`）、用户偏好（`skillOptOut`）与最近一次同步诊断（`skillLastStatus`/`skillLastError`）；`WireResult` 与 `HostCheck` 展示 `skillPath`/`skillStatus`/`skillError`。锁定 7 值 `SkillStatus` 枚举：`"bundled_pi"` | `"installed_managed"` | `"outdated_managed"` | `"missing"` | `"skipped_opt_out"` | `"foreign_preserved"` | `"error"`。
    - 目标文件或父目录为 symlink、非普通文件，或虽为普通文件但 `wire-state` 未以 `skillManaged=true && skillPath==resolvedPath && skillSha256==liveSha` 登记的，一律判 `"foreign_preserved"`（不覆写、不阻断主绑定、卸载不删）。
    - 已登记的受管 Skill 升级写入遇权限/I/O 错时，**保留原有 `skillManaged=true` 与旧 `skillSha256`**，仅置 `skillLastStatus="error"` / `skillLastError` 并在 `wire` 文本模式向 stderr 输出脱敏非致命告警；首次安装遇权限错则 `skillManaged=false`、`skillLastStatus="error"` 且不回滚主绑定。
    - 传 `--no-skill` 持久化 `skillOptOut=true`（不删除已有受管文件，`doctor` 报 `skipped_opt_out`，`doctor --fix` 跳过）；后续不带 `--no-skill` 再次执行 `wire` / `init --apply` 时清零 `skillOptOut=false` 并恢复同步。
  - **语义化 `WireStateDrift` 完整 5 规则判定矩阵**（当 `wire-state/<host>.json` 存在时，以下任一成立则 `wireStateDrift=true`，仅修改宿主无关配置项如默认模型或审批策略恒为 `false`，主动 `--no-skill` 跳过不触发误报）：
    1. `!live.Wired || live.Ownership != "owned"`；
    2. `rec.HooksInstalled && !live.HooksWired`；
    3. `rec.SkillManaged && !rec.SkillOptOut && live.SkillStatus != "installed_managed"`；
    4. `rec.StatusLineCmd != "" && live.Command != "" && rec.StatusLineCmd != live.Command`；
    5. Pi：`rec.PiPackageSource != ""` 且当前 `packages[]` 不再包含该受管源。
  - **Pi 首次动作/快照先持久化冻结、全周期备份留存、全链路原始尾随空格本地路径与幂等多重集恢复状态机（补齐 `#1` 前置前提）**：
    - `settings/pi_settings.go` 在解析 `opts.CWD`/`PWD`、读取 `readPiWireRecord`、分类 `matchAgentHUDPiEntry`/`isAgentHUDPiSource`、比较、规范化及恢复全链路中，仅以 `strings.TrimSpace(...) == ""` 判空，**绝不对本地包源路径执行 `strings.TrimSpace`**，完整保留含尾随空格目录（如 `/real/ws ` 与 `/real/ws` 严格区分，绝不混淆）；且普通 `wirePi` 在未传显式 `--package-dir`/`AGENT_HUD_PACKAGE_DIR` 并复用既有有效非受管用户源时，**保留全部并存的有效非受管用户条目而不将其折叠丢弃**。
    - `backups/pi-wire.json`（`piWireRecord`）记录 `action`（`"added"|"migrated_legacy_npm"|"replaced_source"|"reused_existing"`）及逐项原始条目 `originalEntries []piOriginalEntry{index int, raw json.RawMessage}`。**`wirePi` 必须先原子写出 `backups/pi-wire.json`，再原子写出 `settings.json`，最后写 `wire-state/pi.json`**（`settings.json` 或 `wire-state/pi.json` 写错时回滚已改动的 `backups/pi-wire.json` 与 `settings.json`），消除写完配置但尚未落盘首次备份的崩溃窗口。**重复执行 `wire --host pi` 时，只要既有 `pi-wire.json` 已有非空 `action`（无论 `originalEntries` 是否为空，包括 `added` 与 `migrated_legacy_npm`），一律无条件继承首次动作与原始快照**，杜绝二次换源将首次受管项误当用户自定义源覆写。
    - `InspectHostDependencies("pi")` 同步输出 `piRestoreAction` 与规范化 JSON 条目（保留原始本地路径字符串不 trim）的无 PII SHA-256 摘要列表：`pendingRestoreDigests`（仅 `action=="replaced_source"` 时取自 `piWireRecord.OriginalEntries`）与 `observedPackageDigests`（取自当前 Pi `packages[]`）。卸载日志 `host.pi` 的 `in_progress` 检查点（并保留至 `done`）冻结 `piRestoreAction` 与 `expectedRestoredSources = pendingRestoreDigests`，并通过 `port.HostUninstallOptions{DataLease, FrozenTargets, PiRestoreAction, ExpectedRestoredDigests, DeferBackupRemoval}` 显式传入 `UnwireForUninstall("pi", opts)`，执行**备份留存至日志收尾 + 单次幂等多重集对齐算法**：
      1. **确定受保护多重集 `protectedCounts`（日志优先，且 `backups/pi-wire.json` 保留至整份卸载日志完成方删）**：卸载 Phase A 期间设置 `DeferBackupRemoval: true`，`UnwireForUninstall("pi", opts)` 恢复 `settings.json` 并删除 `wire-state/pi.json`，但**暂保留 `backups/pi-wire.json` 直至全部步骤完成、即将清除 `uninstall-journal.json` 前再由 `FinalizeHostUninstall("pi", lease)`（或 Phase B `purge.data_residuals`）删除**。由此即便中断期间外部执行了普通 `wire --host pi`（包括显式 `--package-dir` 替换），`wirePi` 仍无条件继承原 `backups/pi-wire.json` 中完整的 `action="replaced_source"` 与全量 `(index, raw)` 条目（如 `[A, unrelated, B, A]`），不会丢失任意一条受保护用户源。
      2. **单遍扫描现有 `packages[]`**：若 `opts.PiRestoreAction == "replaced_source"` 且 `len(opts.ExpectedRestoredDigests) > 0`，`protectedCounts` 取自 `opts.ExpectedRestoredDigests`（优先于任何新建记录）；否则若 `pi-wire.json` 存在且 `action=="replaced_source"`，取自 `piWireRecord.OriginalEntries`；否则为空集。令 `remaining = copy(protectedCounts)`，对每条实时条目计算摘要 `d`——若 `remaining[d] > 0` 则原位保留并递减 `remaining[d]--`；否则若匹配 `agent-hud` 则移除（清理多余受管项）；否则为无关第三方包原样保留。
      3. **仅补插缺失原始条目并做完备性校验（防重复插入与防无备份假完成）**：当 `remaining` 仍有计数 `> 0` 且 `pi-wire.json` 存在 `action=="replaced_source"` 时，按原始 `index` 升序遍历 `OriginalEntries`，仅对 `remaining[digest(orig.Raw)] > 0` 的条目按 `min(orig.Index, len(out))` 原位插入并递减 `remaining`（已存在条目绝不重复插入）。**插补后若仍有任意 `remaining[d] > 0`（例如外部手工删掉了 `backups/pi-wire.json` 且实时列表缺受保护条目），必须 fail-closed 返回 `status="failed"`（错误 `"pi protected original entries unsatisfied"`），绝不宣称解绑完成**。
      4. 仅当内容变化时写回 `settings.json` → 删 `wire-state/pi.json`（当 `!DeferBackupRemoval` 时同步删 `pi-wire.json`；当 `DeferBackupRemoval` 时留待日志最终收尾由 `FinalizeHostUninstall` 删除）；非 `replaced_source`（含 `added`、`migrated_legacy_npm` 绝不恢复 404 的 `npm:agent-hud`、`reused_existing` 或旧版无 `action`）在 `protectedCounts` 为空时移除全部匹配项，且**空的 `ExpectedRestoredDigests` 绝不能单独证明解绑已完成**（须由实时 `packages[]` 无匹配项且 `wire-state/pi.json` 不存在确认）。
- **[决策] 稳定二进制可互操作发布协议、归属标记、无条件源码仓保护与只读 `PATH` 指引**（用户明确决定 + 代理细化）：
  - `init --apply` 在只读预检通过后即获取并贯穿整个事务的 `<DataDir>/lifecycle-data.flock`（`LOCK_SH`）租约（即使 `--no-install-binary` 跳过复制亦全程持有，防止二进制安装后、宿主接线前被并发卸载删掉目标二进制）。
  - **唯一可互操作二进制发布协议（`BinaryManager` 与 `scripts/ensure-binary.{sh,ps1}` 统一遵守）**：
    1. 安装前与删除前均**无条件检查** `paths.IsRepoOverlapDir(dataDir)`（`<DataDir>` 含 `.git`/`go.mod`/`Makefile` 时绝不安装、绝不写归属记录、绝不删除，不因存在 `.agent-hud-managed.json` 放行；空 `DataDir` 同理 fail-closed）；
    2. 严格锁序发布：`BinaryManager.InstallToStable` 依次持 `lifecycle-data.flock (LOCK_SH)` → `bin/lifecycle-binary.flock (LOCK_SH)` → 原子 PID 排他锁 `<DataDir>/bin/agent-hud.lock` → 兄弟临时文件 + SHA-256 核验 + 原子替换至 `<DataDir>/bin/agent-hud[.exe]` + 原子写出归属记录 `<DataDir>/bin/.agent-hud-managed.json`（`{schemaVersion:1, binaryName, sha256, installedAtUnix}`），绝不改写 shell rc（测试替身通过 `paths.NewBinaryManager(paths.WithExecutablePathFn(...))` 构造注入，**生产代码零测试环境变量**）；
    3. `scripts/ensure-binary.sh`（全部 3 条发布分支：npm 内置、压缩包、直链）与 `scripts/ensure-binary.ps1`（全部 3 条发布分支）同样先拒绝源码仓重叠目录，在最终发布前**强制获取同一份原子排他 PID 锁 `<DataDir>/bin/agent-hud.lock`**（POSIX `noclobber`/`O_EXCL` 写 `pid=$$`，Windows `FileMode.CreateNew` 写 `pid=$PID` 并额外以 .NET `FileShare.Read` 持 `lifecycle-data.flock` 与 `bin/lifecycle-binary.flock` 共享锁），并在发布后原子写出同格式 `<DataDir>/bin/.agent-hud-managed.json`；卸载 `purge.binary` 在持 `lifecycle-data.flock (LOCK_EX)` → `bin/lifecycle-binary.flock (LOCK_EX)` 后检查 `<DataDir>/bin/agent-hud.lock` 活性（`LockAlive`/`LockUnknown` 立阻）与活跃暂存文件 `^\.agent-hud\.(tmp|dl|extract)\.[0-9]+(\.exe)?$`，实现无条件跨语言/跨平台互斥。
  - `BinaryStatus` 独立输出 `currentPath`、`stablePath`、`stableExists`、`currentIsStable`、`needsInstall`、`inPath`、`pathResolved`、`stableDirInPath`、`pathShadowed`（`inPath && stableDirInPath && pathResolved != stablePath`）、`shell` 与 `pathGuidance`。
  - 传入 `--no-install-binary` 时跳过复制（`action="skipped"`）：若 `stablePath` 已存在且可执行则绑定 `stablePath`；若 `stablePath` 不存在，仅当 `currentPath` 基名符合 `isAgentHUDBinaryToken`（`agent-hud` / `agent-hud.exe`）时回退绑定 `currentPath`（发行包名如 `agent-hud-darwin-arm64` 且稳定路径缺失时退 `2` `validation_error`）；Go `.test` 二进制未注入替身时静默 `action="skipped"`（`reason="test_binary"`）并沿用 `stablePath`。`doctor --fix` 的 `EnsureHooksOnly` 优先从该宿主当前已拥有 `statusLine` 提取有效绑定路径再回落至 `stablePath`。
- **[决策] `init --apply` 零锁原始槽位摘要预检与并发提交一致性**（代理细化）：
  - 省略 `--hosts` 默认 `"detected"`（仅选中 `recommendedSelect = detected && !wired && !foreignOwner`，安全跳过第三方宿主）；显式 `--hosts all` 或 `<h1,h2>` 时，若目标集中任一宿主为 `ForeignOwner=true` 且不在 `--replace-hosts`，在**零锁只读预检阶段（零写盘）**直接退 `3`（`errorCode="foreign_conflict"`）；`--replace-hosts` 含非目标宿主退 `2`（`invalid_args`）。
  - 预检直接调用未脱敏的 `settingsStore.Inspect(h)`（绝不消费已脱敏截断的 `DoctorService` 字段），捕获：
    1. 每个授权 `--replace-hosts` 宿主的内部未导出 JSON 字段 `HostWireStatus.ConflictDigest`（`json:"-"`，由全部实际冲突槽位原始结构规范化计算的 SHA-256：Claude `statusLine`；Agy `statusLine` + `hooks.json["agent-hud"]`；Codex `tui.status_line_provider` + `mcp_servers.agent-hud`；Pi 匹配 `packages[]`），通过 `WireOptions.ExpectedConflictDigest` + `RequireConflictDigestMatch: true` 在宿主锁内逐槽核验：任何第三方槽位在预检后被未知对象或另一第三方篡改均拒覆写并返 `ErrForeignStatusLine` 退出码 `3`；
    2. 全局 `config.jsonc` 的 `preCheckConfigSHA`：当用户显式传 `--expected-sha256` 时，即使 `!ExplicitConfigFlags` 且文件已存在，也仍核验磁盘 SHA（不匹配退 `1` `config_conflict`）；当需要写全局配置（`!exists || ExplicitConfigFlags`）时，无论用户是否显式传 `--expected-sha256`，始终传 `CheckSHA256: true, ExpectedSHA256: preCheckConfigSHA` 拦截预检后并发修改；当全局文件已存在且 `!ExplicitConfigFlags` 且无显式 SHA 冲突时零写盘（`configAction="unchanged"`）。
  - 执行阶段按「二进制安装 → 全局 `config.jsonc` → 逐宿主绑定 → 只读后检」分步幂等提交（不承诺跨资源回滚）；并发冲突或 I/O 失败时中止后续宿主，未执行宿主在 `hosts[]` 中明确标 `status="not_executed"`，返回对应退出码（`config_conflict` `1` / 并发第三方冲突 `3` / `uninstall_in_progress` 或 I/O 错 `1`）。
- **[决策] Agent 内 `/agent-hud config` 5 大分组、原生补丁转换、跨作用域总序锁校验与保空白 SGR 感知预览**（用户明确决定 + 代理细化）：
  - **5 大高频配置分组**（Agent 问答与 Pi 原生 `ctx.ui` 统一覆盖）：
    1. **Preset / 主题 / 图标**：`preset`（`full|compact|minimal|zen`）、`theme.name`（6 套内置主题）、`theme.icons`（`unicode|nerd|ascii`）；
    2. **布局 / 间距 / 路径压缩**：`layout.paddingLeft`/`paddingRight`/`paddingTop`/`rowGap`/`alignMode`/`minGap`、`layout.path.{style,depth,maxLength}`；
    3. **语言 / 指标样式 / 货币**：`locale`、`hudLocale`、`metrics.default.{valueFormat,barStyle}`、`cost.currency`；
    4. **定价 / 配额同步 / 行为**：`behavior.{offline,activityRetentionSec}`、`pricing.autoRefresh`、`quota.agyAutoSync`、`cost.source`；
    5. **作用域 / 单宿主覆写 / 恢复**：`global` vs `--project`、`hostOverrides.<claude|agy|pi|codex>.*`、`undo` / `reset`。
    高级逐行模块编排、10 色槽十六进制与 `customSegments` 通过自然语言驱动无头 `config apply` 或引导至独立终端 `agent-hud config` TUI Config Studio。
  - **原生 JSON 补丁解析与类型转换（CLI/解析层边界）**：`--expected-sha256` 可选（`flag.Visit` 区分未传与显式空串 `""`）；`--patch-json` / `--patch-stdin`（严格 `256 KiB` = `262144` 字节上限：恰好 `256 KiB` 接受、`256 KiB + 1` 退 `2`）互斥且与 `--set`/`--unset` 互斥；基于 `hujson.Parse` 原始 AST 校验拒绝重复键、未知顶层键（仅 `set`/`unset`）、经 `config.ParseConfigPath` 规范化后的路径别名（如 `layout.paddingLeft` vs `/layout/paddingLeft`）与合法父子路径重叠（如 `layout.path` vs `layout.path.style`）、递归 `null` 及 JSON 对象值；原生值按目标字段类型转换：`string` 原样、`bool` → `"true"|"false"`、`json.Number` 保留精度（整数字段精确有理数规范化 `1.0`/`1e0`/`2.4e1` → `"1"`/`"24"` 并拒 `3.5`，浮点字段拒 NaN/Inf）、`array` 校验无 `null` 元素后序列化为紧凑 JSON 数组串交由 `ValidateAndCoerceSet`。
  - **跨作用域固定锁序、四宿主 `ResolveForHost` 校验与事务保护**：
    - `--dry-run` 严格无锁零写盘；
    - 正式提交（`ApplyPatch`/`Set`/`Unset`/`Undo`/`Reset`/`SaveDraft`/`RestoreCorruptFromUndo`）按固定锁序持锁：`<ConfigDir>/lifecycle-config.flock`（`LOCK_SH`）→ `<ConfigDir>/config.jsonc.lock` →（若为 `--project`）`<cwd>/.agent-hud.jsonc.lock`，消除全局与工作区并发修改同一阈值对的交叉竞态；
    - 先做目标作用域稀疏 `ValidateProfile`，再于双锁内读取最新对照层：**若提交全局作用域则先独立对全局候选配置执行 4 宿主 `config.ResolveForHost(globalCandidate, host)` 校验（防止工作区覆写掩盖非法全局宿主组合）**，再对安全合并后的最终配置执行 4 宿主 `config.ResolveForHost(merged, host)` 校验（如基础 `warn=70` + `hostOverrides.codex.critical=65` 必拒退 `2`）；无变化零写盘不覆写 `.undo.jsonc`；首创建不写空 `.undo.jsonc`（`undoAvailable=false`）；正式写入目标失败时恢复原 `.undo.jsonc`；`jsonc.Store.Undo` 无备份包装哨兵 `port.ErrNoUndoBackup`；`config undo --json` 与 `config reset --json` 成功时输出冻结 DTO `ConfigMutationReport`。
  - **`config preview` 保空白 SGR 感知脱敏（含外部 `locales/` 覆盖）**：
    - 在 `internal/domain/layout/redact.go` 新增保空白敏感掩码 `MaskSecretsPreserveWhitespace(s string) string`（复用同套凭据/邮箱/`agy-<12hex>` 正则、剥离非 SGR 控制序列，**绝不执行 `TrimSpace` 或连续空格压缩**）；
    - `RedactProfileForOutput` 对格式敏感字段（`theme.separator` 如 `" | "`、`metrics.*.barFilled`/`barEmpty`、`customSegments.*.label`）采用 `MaskSecretsPreserveWhitespace`，其余自由串用 `RedactText`；
    - `PreviewDraft` 先对安全合并候选 `DraftProfile` 执行 `RedactProfileForOutput` 再送入 `PreviewUseCase`，随后对最终渲染输出再做一层 **SGR 感知保空白脱敏**（保留 `\x1b[...m` 与对齐空格，同时兜底脱敏外部自定义 `locales/` 引入的敏感文本）；`--format uitree` 时同源额外渲染 ANSI 并仅剥离 SGR/OSC-8 生成真实 HUD `plainLines`（合法空帧 `"null"` 返 `[]`）。
- **[决策] 按请求隔离的同实例端到端刷盘可验证无条件 Daemon 关停（仅限显式卸载）**（用户明确决定 + 代理细化）：
  - 版本仲裁例外**严格限定于显式卸载**（`port.DaemonShutdownController.Shutdown(ctx, requestID, onBeforeIPC)`），普通升级与 `doctor --fix` 继续沿用 `ADR-0009` 的 `ShutdownIfOutdated`（并先持 `<CacheDir>/lifecycle-cache.flock` `LOCK_SH` 再取 `daemon-upgrade.lock`，保留 POSIX legacy v1 升级行为与 MCP 450ms 退出预算）。
  - **全生命周期行内+异步+周期刷盘持久化错误传播与严格退场序**：
    - `daemon/protocol.go` 扩展向后兼容字段：`HelloResponse.InstanceID`（`json:"instanceId,omitempty"`）与 `Request.RequestID`（`json:"requestId,omitempty"`，兼容回落 `Request.ID`）；
    - `daemon.Server.Run` 启动生成唯一 `InstanceID`（`<pid>-<startUnixNs>-<randHex8>`）并在 IPC `hello` 响应返回；
    - 新增并发安全有界服务期持久化错误记录器 `app.PersistenceErrorTracker`（实现 `port.PersistenceErrorRecorder`），覆盖全部行内、延迟与后台持久化边界：
      1. `RenderService`：无论是行内（`RenderWithMeta`）还是经 `AsyncCommitQueue` 延迟提交（保持既有 `Enqueue(key, fn func(context.Context))` 签名兼容并在每个闭包内插桩上报错误），覆盖 `costResolver.CommitCandidate`（含 `CostStateStore.Save`、`VersionedLedgerStore.ApplyOutboxBatch`、`RecordAndSummarize` 及**修复后不再对非 `ENOENT` 读错与 JSON 损坏错返回 `nil` 的 `CostStateStore.AckOutbox`**）、`HookEventStore.CommitMatchedInvocations`（不再丢弃错误）、`QuotaSnapshotStore.SaveArbitrated` 与 `SessionSnapshotStore.SaveIfChanged`；
      2. `app.AsyncCommitQueue`：记录 `Enqueue` 拒收/丢弃与任务 `panic`（同时从 `FlushContext` 返回错误/超时）；
      3. `cache.AsyncSessionSnapshotStore`：记录后台与 `FlushContext` 的 `SaveIfChanged` 写盘错误与超时；
      4. `cache.CostLedger`：`StartPeriodicFlush` 将周期刷盘错误上报至 `PersistenceErrorRecorder`，且 `daemon.ServerConfig` 接收 `StopPeriodicFlush func()` 钩子——**在 `daemon.Server.Run` 采集最终 `PersistenceErrorTracker.SnapshotErrors()` 与写关停收据之前先显式停止并等待周期刷盘 goroutine 退出**（绝不留到 `srv.Run` 返回后再 `defer` 停止）；
      5. `app.RunShutdownCoordinatorWithResult(...) ShutdownReport`（保留 `RunShutdownCoordinator` 兼容）汇总 `stopSWR`/`drainQueues`/`flushLedger` 全部阶段错；`daemon/server.go` 记录 `connWG` 排空超时（`connDrainTimedOut`）并让 `cleanupSock() error` 返回删除错误（忽略 `os.ErrNotExist`）；
    - `daemon.Server.Run` 严格按顺序持锁与退场：获取 `<DataDir>/bin/lifecycle-binary.flock`（`LOCK_SH`，若 `DataDir != ""`）→ `<CacheDir>/lifecycle-cache.flock`（`LOCK_SH`）→ `daemon-start.lock` → `daemon-live.lock`（监听就绪即释 `daemon-start.lock`）；关停时按序执行：**停止并 join 周期刷盘** → `connWG` 排空 → `RunShutdownCoordinatorWithResult` → `cleanupSock()` → 采集最终 `PersistenceErrorTracker` 快照并原子写出**按请求令牌隔离的收据 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json`**（`requestId` 为规范 16–64 位 hex；非卸载空闲退出写 `<CacheDir>/daemon-last-shutdown.json`；防止后续替换 Daemon B 退出覆盖旧实例 A 的合法收据；`ok = report.OK && !connDrainTimedOut && cleanupSockErr == "" && len(persistenceErrors) == 0`）→ 释放 `daemon-live.lock` → 释放 `lifecycle-cache.flock`（`LOCK_SH`）→ 释放 `bin/lifecycle-binary.flock`（`LOCK_SH`）→ 退出进程。
  - **`Shutdown(ctx, requestID, onBeforeIPC)` 发前锁存与 `--resume` 同实例隔离收据恢复**：
    - 依次持 `<CacheDir>/lifecycle-cache.flock`（`LOCK_SH`）→ `daemon-upgrade.lock`（不锁 `daemon-start.lock`，并在 `Shutdown` 返回前释放两把锁，确保 Phase B 获取 `LOCK_EX` 无自冲突）；先经 `hello` 验证 `peerPID > 0`、`instanceID != ""` 且具备 `shutdown` 能力（无收据 legacy v1 在 POSIX 与 Windows 一律 fail-closed 返 `action="failed", reason="legacy_v1_no_flush_receipt"` 阻断 Phase B）；
    - **在发送 IPC `shutdown` 之前**，调用 `onBeforeIPC(DaemonTargetInfo)` 将卸载日志 `daemon.shutdown` 步骤以 `status="in_progress"`、`shutdownRequestId=requestID`、`daemonInstanceId=target.InstanceID`、`daemonInstancePid=target.PID`、**`unresolvedFlushFailure=true`** 原子落盘（若 `SaveJournal` 失败则直接中止，绝不发 IPC）；
    - 发送带 `requestId` 的 IPC `shutdown` 获 `ok` 后，必须同时证实：(a) 端点确认为 `ENOENT`/pipe missing、(b) `<CacheDir>/daemon-live.lock` 释放或 `LockDead`、(c) 当 `peerPID != os.Getpid()` 时经 `daemon` 适配器内调用 `paths.ProbePIDLiveness(peerPID) == LockDead` 证实进程已退出、(d) `<CacheDir>/daemon-shutdown-receipt-<requestId>.json` 匹配 `requestId && instanceId && pid` 且 `ok==true && !timedOut && !panicked && !connDrainTimedOut && cleanupSockErr=="" && len(persistenceErrors)==0`；全部成立才清零 `unresolvedFlushFailure=false` 并记 `done`；
    - **`--resume` 同实例严格恢复**：若日志中 `daemon.shutdown` 存在 `unresolvedFlushFailure==true`（无论 `status` 为崩溃留下的 `in_progress` 还是 `failed`），仅允许针对**完全相同的 `(daemonInstanceId, daemonInstancePid)`** 通过两种路径解除锁存：(1) `InspectLastShutdownReceipt(shutdownRequestId, daemonInstanceId)` 读取按请求隔离的 `<CacheDir>/daemon-shutdown-receipt-<shutdownRequestId>.json` 命中匹配原 `requestId`/`instanceId`/`pid` 的成功收据，且经适配器证实原 `daemonInstancePid` 已退出（即使期间新拉起并退出过替换 Daemon B，原收据亦完好不被覆盖；若新实例 B 仍在运行则再对 B 执行新一轮关停），或 (2) 当前在线 Daemon 仍为同一 `daemonInstanceId && daemonInstancePid` 则以新 `requestId` 重试关停并获成功收据；**绝不允许用新拉起的替换 Daemon 收据、`not_running` 或 `removed_stale_socket` 覆盖旧实例未解决刷盘失败**（返回 `daemon_flush_unverified` 退出码 `1`）。对应请求收据文件在日志最终清理时同步删除。
- **[决策] 四锁无环 OS 内核真互斥、目录句柄钉住复核、Codex 行内父表原文备份与统一归属叶清理**（用户明确决定 + 代理细化）：
  - **四锁严格无环 OS 内核共享/排他屏障（零 TOCTOU、零自冲突、零异 `CacheDir` 逃逸、零 inode 分裂）**：
    - 在 `paths` 新增跨平台非阻塞 `TryAcquireSharedLock(lockPath)`、`TryAcquireFileLock(lockPath)`、公开 `ProbePIDLiveness(pid int) LockLiveness`、`IsRepoOverlapDir(dir string) bool` 与 `AcquireDataExclusiveLease(env) (port.DataExclusiveLease, error)`；修复 `AcquireFileLock` 忽略 `f.WriteString(token)` 写错的问题；
    - 四份独立、**永不 unlink 的 0 字节内核锁文件**沿严格无环总序：`L1a <DataDir>/lifecycle-data.flock` → `L1b <DataDir>/bin/lifecycle-binary.flock` → `L2 <CacheDir>/lifecycle-cache.flock` → `L3 <ConfigDir>/lifecycle-config.flock`（非阻塞语义保证外层与内层嵌套 `LOCK_SH` 永不自冲突亦永不与 `LOCK_EX|LOCK_NB` 死锁；四份不同文件名即使 XDG 重合亦互不碰撞）：
      - `L1a lifecycle-data.flock`（`LOCK_SH`）：`InitService.Apply` 整个执行事务（含 `--no-install-binary`）、`BinaryManager.InstallToStable`、`settings.JSONSettingsStore` 普通写入口（`Wire`/`WireWithOptions`/`Unwire`/`EnsureHooksOnly`/`EnsureManagedSkillOnly`）及 `EnsureEmbeddedPiPackage`、`paths.SweepOrphans` 数据域清扫；卸载专用 `UnwireForUninstall` 接收并校验 `opts.DataLease`（已持 `LOCK_EX`），绝不重取 `LOCK_SH`；
      - `L1b bin/lifecycle-binary.flock`（`LOCK_SH`）：`mcp.Server`（运行至退出刷盘完成全程，先于 `L2` 获取，确保**共享同一 `DataDir` 但使用不同 `XDG_CACHE_HOME` 的活跃 MCP 仍绝对阻断 `--purge-binary`**）、`daemon.Server.Run`（先于 `L2` 获取、晚于 `L2` 释放）、`BinaryManager.InstallToStable` 与 `scripts/ensure-binary.ps1`；
      - `L2 lifecycle-cache.flock`（`LOCK_SH`）：`daemon.Server.Run`、`daemon.Controller.ShutdownIfOutdated` 与卸载 `Shutdown`（均先于 `daemon-upgrade.lock`）、`mcp.Server`、`sync.StateStore.TryLock`（先于 `pricing.flock`/`quota-agy.flock` 获取并在 `unlock()` 释放，且 `app.SyncService` 独立识别 `port.ErrUninstallInProgress` 映射为 `uninstall_in_progress` 退出码 `1` 而非 `already_running`/`lock_error`）、`paths.SweepOrphans` 缓存域清扫，以及**全部真实热路径缓存写与剪枝入口**——`FileCache.{WriteAtomic,maybePrune,PruneOlderThan}`（**且 `PruneOlderThan` 严格限定为 5 个受管 bucket 顶层下的 64 位 hex JSON 叶文件，永久排除所有 `*.flock`、符号链接与重叠托管根，绝不递归删除落于 `buckets/` 内的 `lifecycle-data.flock`**）、`HookEventStore.{Apply,CommitMatchedInvocations}`、`CostStateStore.{Save,AppendOutbox,AckOutbox,Prune}`、`CostLedger.flushReturningSummary`（位于 `ledger.go`）、`SessionSnapshotStore.SaveIfChanged`、`QuotaSnapshotStore.SaveArbitrated`、`PricingCatalogStore.Save` 以及 `CostResolver.CommitCandidate` 跨步复合成本事务（经 `port.CacheLeaseAcquirer` 持单次外层 `LOCK_SH`；遇 `LOCK_EX` 0ms 非阻塞安全降级跳过落盘，不改变渲染输出与退出码 `0`）；
      - `L3 lifecycle-config.flock`（`LOCK_SH`）：`jsonc.Store` 全部写操作、`RestoreCorruptFromUndo` 及 `paths.SweepOrphans` 配置域清扫（先于 `config.jsonc.lock` 获取，争用返 `port.ErrUninstallInProgress`）；
      - **`paths.SweepOrphans` 重叠去重与域专属清扫**：先按规范路径对 `DataDir`/`CacheDir`/`ConfigDir` 去重，若某物理目录同时归属多个域，必须按 `L1a → L2 → L3` 序成功取得其全部归属域 `LOCK_SH` 方可清扫（任一归属域被 `LOCK_EX` 占用即跳过该目录并 `Skipped++`）；且严格执行**域专属模式**（缓存域仅清 `.tmp-*`/缓存 `.lock`/`.stub-<8hex>` 内 `open`+`xdg-open`；数据域仅清 `.agent-hud-settings-*`/数据 `.lock`；配置域仅清 `.agent-hud-cfg-*`/`config.jsonc.lock`），并排除未完成日志引用的关停收据，绝不跨域误改。
    - `uninstall --apply` 先纯只读无锁完成全预检，通过后持 `DataExclusiveLease`（`L1a LOCK_EX`）覆盖 Phase A+B；Phase A 全部完成且 Daemon 退场后、进入 Phase B 前调用 `AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive)`，其中 **`needBinaryExclusive = purgeBinary || purgeAll`**（持 `L1b LOCK_EX`）、**`needCacheExclusive = purgeCache || purgeBinary || purgePiPackage || purgeAll`**（持 `L2 LOCK_EX`）、**`needConfigExclusive = purgeConfig || purgeAll`**（持 `L3 LOCK_EX`），按 `L1b → L2 → L3` 顺序获取，任一存量写入者或异 `CacheDir` 活跃 MCP 即阻断 Phase B 退 `1`。
  - **结构化跨宿主依赖快照（含 Pi、Codex 插件隐式依赖与独立 Agy Hooks 规范目标）**：
    - `UninstallHostStore.InspectHostDependencies(host)` 返回 `HostDependencySnapshot{Host, ProbeComplete, ProbeError, SettingsPath, ResolvedSettingsTarget, HooksPath, ResolvedHooksTarget, SkillPath, PrimarySlotOwnership, PrimarySlotCommand, HooksOwned, MCPOwned, PluginEnabled, SkillStatus, BackupAvailable, PiRestoreAction, ReferencesManagedBinary, ReferencesCurrentBinary, ReferencesManagedPiPackage, BoundBinaryPaths, ActiveArtifacts, PendingRestoreDigests, ObservedPackageDigests}`；
    - Pi 存在任意活跃 `agent-hud` 包条目（含恢复后的自定义本地/git 包）时置 `ReferencesManagedBinary=true`；
    - **Codex 已启用 `plugins."agent-hud@..."`**（`PluginEnabled=true`，依赖 `.mcp.codex.json` 的裸命令 `agent-hud mcp`）时，若裸命令 `agent-hud` 在 `PATH`/稳定路径下解析到 `<DataDir>/bin/agent-hud` 或解析无法确认（fail-closed），必置 `ReferencesManagedBinary=true` 并阻断依赖 `--purge-binary`；
    - 规范路径解析采用明确区分缺失叶文件的 `resolveCanonicalTarget(path)`：若路径存在（`Lstat` 成功）则 `EvalSymlinks` 失败即 fail-closed（绝不回落原路径，拒绝断链 symlink）；若叶文件真缺失（`Lstat` 返 `os.ErrNotExist`），则沿父链向上找到最深已存在祖先目录经 `EvalSymlinks` 校验无断链/错误后再拼接剩余相对后缀；任一异常均置 `ProbeComplete=false` 阻断依赖 purge。
  - **纯只读预检顺序（含 `--expected-run-id`）与目录句柄钉住复核**：
    - `UninstallService.Apply` 严格按序无锁执行：(1) 校验参数（非 `--resume` 传 `--expected-run-id` 退 `2` `invalid_args`）→ (2) 先只读 `LoadJournal` 确定有效请求（`--resume` 继承 `journal.Request`，核验 `no_uninstall_journal`/`unfinished_uninstall_journal`/`resume_plan_mismatch`；**若传 `--expected-run-id` 且 `journal.RunID != req.ExpectedRunID` 退 `2` `resume_run_id_mismatch`**，防止用户确认日志 A 后并发被替换为更大破坏范围的日志 B）→ (3) 按有效请求复核 `--confirm-purge` → (4) 按有效宿主集合组装 `resolvedTargets`（同时独立冻结 `ResolvedHostSettingsTargets` 与 `ResolvedHostHooksTargets`）并在 `--resume` 对比 `journal.Request.ResolvedTargets`（漂移退 `2` `resume_target_drift`）→ (5) 跨宿主依赖检查；全部通过后再取 `DataExclusiveLease`（`L1a LOCK_EX`）并于锁内复核同一 `RunID`（含 `--expected-run-id`）、有效请求、规范目标与依赖，最后将 `DataLease` 与 `FrozenTargets` 显式传入 `UnwireForUninstall` 与 `PurgeTarget`；每次实际写/删前，先验证规范父目录链无 symlink，打开 `root, err := os.OpenRoot(canonicalParent)` 后立即用 `root.Stat(".")` 与 `os.Lstat(canonicalParent)` 核验 **`!isSymlink && os.SameFile(openedInfo, expectedInfo)` 钉住目录句柄身份**，再相对 `root` 执行读/写/删（彻底消除 `Lstat` 到 `os.OpenRoot` 之间的父目录替换窗口）。
  - **Agy 双文件回滚与 Codex 行内父表原文备份及独立消费矩阵**：
    - Agy：`settings.json.lock → hooks.json.lock`（经规范路径碰撞预检后）先读双文件与双备份再提交；`unwireAgyHooks` 非 `os.ErrNotExist` 读错一律报错；二阶段提交失败回滚首文件与备份并上报回滚错；`statusLine` 第三方时保留不动，独立剥离自有 `hooks.json["agent-hud"]`（保 `"orca-status"`）与受管 Skill。
    - Codex：扩展真实结构体 **`codexProviderBackup`**（`codex_settings.go:28-37`），新增 `PreviousProviderRaw`（verbatim 保存原始 TOML 值/子表，完整支持显式 `"default"`、行内父表如 `tui = { status_line_provider = "default", theme = "dark" }`、带附加字段的第三方表与 `unknown` 非标准结构，同时兼容既有 `Literal`/`Server`/`Tool`）与独立消费字段（`ProviderPending`/`MCPPending`）；`wireCodex` 对显式 `status_line_provider = "default"`（含行内父表形式）亦记录备份（不触发冲突）；实现行内父表嵌套键提取、原位替换与键删除（正确处理嵌套 `{...}`/`[...]` 与引号字符串，绝不重复追加同名键），`applyCodexUnwireEdits` 支持 `removeProvider bool`（第三方/`unknown` 时完全不动 `status_line_provider` 与 `features.tui_extensions_statusline`，仅删/恢复自有 MCP 并在 `codex-statusline.json` 保留未消费 provider 备份）；写前必经 `BurntSushi/toml` 解码做**语法+语义双重回读校验**。既有 `HostSettingsStore.Unwire` 维持第三方退出码 `3` 契约。
  - **与真实生产者 1:1 对齐的逐目录逐文件锚定白名单、全维护链路一致的归属叶清理与保守二进制归属**：
    - 未知文件默认保留，所有子目录仅在确认为空后自底向上经 `os.Remove` 删除；所有目标先核验规范父目录链非 symlink、复核 `FrozenTargets` 与 XDG 重合/包含，并经 `os.OpenRoot` + `os.SameFile` 钉住目录身份后相对删除：
      - `purge.cache`（持 `L2 LOCK_EX`）：
        - `<CacheDir>` 顶层：精确 `daily-cost-v2.json[.lock]`、`daily-cost.json[.lock]`、`pricing-catalog.json[.lock]`、`daemon.sock`、`daemon-last-shutdown.json`、`^daemon-shutdown-receipt-[0-9a-f]{16,64}\.json$`、`daemon-{start,upgrade,live}.lock`（任一 `.lock` 为 `LockAlive` 或 `LockUnknown` 立即失败阻断）、锚定 `^quota-snapshot(-v2)?-(claude|agy(-[0-9a-f]{12})?|provider-(anthropic|openai|google))\.json(\.lock)?$`、`^\.tmp-[0-9]+$`；保留 `lifecycle-cache.flock`。
        - `<CacheDir>/buckets/`：`.last-prune`、`^\.tmp-[0-9]+$` 及 `{git,transcript,workspace,sysmem,custom}` 下 `^[0-9a-f]{64}\.json$` 与 `^\.tmp-[0-9]+$`，空子目录及空 `buckets/` 方删。
        - `<CacheDir>/hooks/` 与 `<CacheDir>/cost-state/`：`^(claude|agy|pi|codex|unknown)-[0-9a-f]{12}\.json(\.lock)?$` 与 `^\.tmp-[0-9]+$`，空目录方删。
        - `<CacheDir>/sessions/`：`.hmac.key`、`^\.hmac-[0-9]+\.tmp$`、`^\.tmp-[0-9]+$`、`^(claude|agy|pi|codex|unknown)-[A-Za-z0-9_-]+-[0-9a-f]{12}\.json$`，空目录方删。
        - `<CacheDir>/sync-state/`：`pricing.json`、`quota-agy-last.json`、`^quota-agy(-[0-9a-f]{12})?\.json$`、`^\.tmp-[0-9]+$`，以及 `^\.stub-[0-9a-f]{8}$` 子目录（仅清理其内普通文件 `open` 与 `xdg-open`，保留任何未知额外文件，空目录方删；**`paths.SweepOrphans` 同样采用此叶清理策略，绝不再对 `.stub-*` 调用 `os.RemoveAll`**）；对存在的 `pricing.flock`/`quota-agy.flock` 以 `TryAcquireFileLock` 检活（在用立即失败阻断，空闲则释放句柄并**保留 0 字节 `.flock` 哨兵**不 unlink），目录为空方删。
      - `purge.pi_package`（持 `L2 LOCK_EX` + `pi-package.lock`）：校验非 symlink 并解析 `.manifest.json`（`{binaryVersion, files: map[string]string}`），对 `pi-package/`、`pi-package.prev/` 与 `^pi-package\.stage-[0-9]+$` **逐文件核验清单内相对路径非逃逸、非 symlink 且摘要匹配后仅删清单登记叶文件与 `.manifest.json`**（保留用户手工放入的额外未知文件），再自底向上删空子目录与空根目录；**`settings.EnsureEmbeddedPiPackage` 升级/重装清理 `pi-package.prev/` 与旧 staging 目录时复用同一归属叶清理策略，绝不再用 `os.RemoveAll` 误删已保留的用户额外文件**。
      - `purge.config`（持 `L3 LOCK_EX` + `config.jsonc.lock`）：精确 `config.jsonc`、`config.undo.jsonc`、`^\.agent-hud-cfg-[0-9]+$`、`^config\.corrupt-\d+-[0-9a-f]{4}\.jsonc$`；保留 `lifecycle-config.flock`、用户副本与 `locales/`。
      - `purge.data_residuals`（仅 `--purge all` 且四宿主零依赖、无保留备份）：逐文件清理 `wire-state/`（`^(claude|agy|pi|codex)\.(json|lock)$`、`^\.agent-hud-settings-[0-9]+$`）与 `backups/`（严格仅含真实生产者 `^(claude|agy|codex)-statusline\.json$`、`^agy-hooks\.json$`、`^pi-wire\.json$`、`^\.agent-hud-settings-[0-9]+$`，不含虚构 `pi-statusline.json`），空目录方删。
      - `purge.binary`（最后一步，持 `L1a LOCK_EX` → `L1b LOCK_EX` → `L2 LOCK_EX` + 检查 `<DataDir>/bin/agent-hud.lock` 活性）：校验 `<DataDir>`、`<DataDir>/bin`、`<DataDir>/bin/agent-hud[.exe]` 非 symlink、无活跃 `<DataDir>/bin/agent-hud.lock` 且无活跃 bootstrap 暂存文件 `^\.agent-hud\.(tmp|dl|extract)\.[0-9]+(\.exe)?$`；**保守归属四态决策**：
        1. `<DataDir>` 含 `.git`/`go.mod`/`Makefile`（源码仓重叠）：**无条件保留并返 `manual_required`**（即便存在 `.agent-hud-managed.json`）；
        2. `.agent-hud-managed.json` **缺失**（旧式未标记安装）或 **JSON 损坏 / `sha256` 与实时二进制不匹配**（被用户或外部工具替换）：**一律保守保留并返 `manual_required`**（在 `manualFollowups` 给出精确手工删除路径与原因）；
        3. 仅当非源码仓且 `.agent-hud-managed.json` 有效且 `sha256` 精确匹配实时二进制时，经 `os.OpenRoot` 删除二进制与 `.agent-hud-managed.json`（保留 `lifecycle-binary.flock` 不 unlink，空 `bin/` 方删）；
        4. Windows 仅对确认的正在运行二进制占用错标 `manual_required`（退出码 `0`、`manualActionRequired=true`），普通权限/I/O 错标 `failed`（退出码 `1`，保留日志）。
- **[决策] 全报告递归脱敏边界、零 `omitempty` 数组契约与逐命令退出码决策表**（代理细化）：
  - 所有公开报告数组字段（含 `DoctorReport.SecurityWarnings`、`ConflictHosts`、`PendingRestoreDigests`、`ObservedPackageDigests`、`ExpectedRestoredSources`、`PersistenceErrors` 及所有列表字段）均**不加 `omitempty`** 并在序列化前初始化为非 `nil` 空切片 `[]`；布尔诊断字段（含 `HostCheck.ForeignOwner`/`HooksWired`、`DaemonCheck.StaleSocket`/`VersionMismatch` 与 `WireResult.Replaced`）均无 `omitempty`。
  - 所有报告（含 `DoctorReport`、`RepairReport`、`InitDetectReport`、`InitApplyReport`、`ConfigInspectReport`、`ConfigPatchResult`、`ConfigMutationReport`、`UninstallPlan`、`UninstallReport`、`SyncReport` 及错误信封）均在最终输出边界经统一展示投影脱敏；内部磁盘操作始终使用未脱敏真实值。
  - **逐命令退出码决策表**：
    - `init`：`0` 成功/只读 `--detect`；`1` `config_conflict`/运行期错/`partial_failure`/`uninstall_in_progress`；`2` `invalid_args`/`validation_error`/`corrupt_config`；`3` `foreign_conflict`。
    - `config inspect/apply/themes/preview/undo/reset`：`0` 成功/`dryRun`；`1` `config_conflict`/运行期错/`uninstall_in_progress`；`2` `invalid_args`/`validation_error`/`corrupt_config`/`no_undo_backup`；非 TTY 交互 `setup`/`config`/`config --wizard` 恒为 `2`。
    - `doctor [--fix]`：保持既有契约（`0` 健康或全修复后检通过；`1` `!OK`/损坏配置无法恢复/任一 action `failed`；`2` 非法标志/非法 `--host`）。
    - `sync`：保持 `#2` 既有契约（`0` 成功/跳过/缓存命中/配置异常 fail-closed 离线；`1` 目标失败/服务不可用/`uninstall_in_progress`；`2` 非法参数/组合；完整保留 `--config`/`--host`/`--background`）。
    - `uninstall`：`0` 成功/`--plan`/仅剩确认的 Windows 锁定或归属存疑/源码仓重叠 `manual_required`；`1` `partial_failure`/锁争用/活跃写入者（如 MCP/`sync`）/日志写错/Daemon 关停失败或 `daemon_flush_unverified`/Phase B 硬失败；`2` `invalid_args`/`purge_confirmation_required`/`active_hosts_depend_on_target`/`no_uninstall_journal`/`unfinished_uninstall_journal`/`resume_plan_mismatch`/`resume_run_id_mismatch`/`resume_target_drift`。
- **[决策] Pi 扩展与四端原生未完成卸载恢复流程（绑定 `--expected-run-id`）、严格取消零写盘与恢复显示指引**（用户明确决定 + 代理细化）：
  - `adapters/pi/commands.ts` 零外部依赖，导出名统一为 `AGENT_HUD_SUBCOMMANDS`，同步纳入 `pi_embed.go`、`pi_embed_arch_test.go`（含违禁旧文案检查）与 `pi_embed_wire_test.go` 提取完整性验证。
  - 每次 `execCli` 均同步子进程 `env.PWD = ctx.cwd`，并对支持 `--cwd` 的命令（`init`、`config inspect/apply/preview/undo/reset`、`doctor`、`sync`、`uninstall`；`config themes` 无 `--cwd`）显式传递 `--cwd <ctx.cwd>`。
  - **四端统一未完成卸载恢复交互流**：Pi `commands.ts` 与统一 `skills/agent-hud/SKILL.md` 执行卸载前先调用 `uninstall --plan --json`；当 `plan.hasUnfinishedJournal === true` 时，展示原未完成日志的 `journalSummary.runId` 与 `journalSummary.request`（宿主与 purge 范围），引导用户确认恢复并**强制携带 `--expected-run-id <journalSummary.runId>`** 调用 `uninstall --apply --resume --expected-run-id <runId> [--confirm-purge] --json`（继承含 purge 请求时必须再次确认 purge，取消零调用；防止用户确认日志 A 期间并发被替换为破坏范围更大的日志 B）；遇 `resume_run_id_mismatch`、`resume_target_drift` 或 `daemon_flush_unverified` 立即停止并展示处理说明，绝不循环盲目重跑触发 `unfinished_uninstall_journal`。
  - **严格取消零写盘与冲突重确认**：任意 `ctx.ui.select`/`confirm`/`input` 取消（`undefined`/`false`）立即中止、保持原 HUD 表面、**零写命令调用**；遇 `config_conflict` 重查并提示差异，**严禁自动重提交**，须由用户再次确认。
  - **卸载期独占门禁与失败后指引**：`extension.ts` 维护 `uninstalling` 门禁，卸载前切 `off` 并阻断 `mountSurface`/`scheduleRender`/`dispatchRender`/`reload`/`session_start`/并发命令；结束后无论成败停留在 `off` 并释放门禁，失败时指引用户再次运行 `/agent-hud uninstall`（自动进入 `--resume` 恢复流）或显式运行 **`/agent-hud footer` / `/agent-hud below` / `/agent-hud above`** 恢复显示（不误导执行保持 `off` 的 `/agent-hud reload`）。
- **[ADR] [ADR-0012](../../adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)**：记录上述长期架构边界与被否方案。

## 术语（本特性局部术语）

- **受管技能副本（Managed Skill Copy）**：由 `init`/`wire` 从根包 `PiPackageFS` 同步到 Claude/Agy/Codex 用户 `skills/agent-hud/SKILL.md` 并经 `wire-state` `skillManaged=true` + SHA-256 与非 symlink 三态归属保护的指令文件。_Avoid_：CopiedPrompt、GlobalSkill。
- **卸载日志（UninstallJournal）**：落盘于 `<DataDir>/uninstall-journal.json`（`0600`）的多步卸载事务检查点，在 `<DataDir>/lifecycle-data.flock`（`LOCK_EX`）保护下持久化不可变请求快照（含冻结的 `ResolvedTargets`）、每步 `in_progress`/终态、Pi 恢复受保护摘要与 Daemon 关停请求令牌/未解决刷盘状态，支撑中断后幂等 `--resume` 恢复并在完成后清理。_Avoid_：UninstallLog、RollbackDB。
- **四锁生命周期屏障（Four-Lock Lifecycle Flocks）**：位于 `<DataDir>/lifecycle-data.flock`、`<DataDir>/bin/lifecycle-binary.flock`、`<CacheDir>/lifecycle-cache.flock` 与 `<ConfigDir>/lifecycle-config.flock` 的四份独立、永不 unlink 的 OS 内核共享/排他锁文件，写入者与长驻进程按 `data → binary → cache → config` 持 `LOCK_SH`、卸载按同序持 `LOCK_EX`，彻底消除 TOCTOU、跨 `CacheDir` 活跃 MCP 逃逸与 inode 分裂。_Avoid_：PIDGuard、EntryCheckLock。
- **宿主依赖快照（HostDependencySnapshot）**：卸载预检使用的结构化只读逐宿主引用视图，独立报告主槽位归属/备份/Hooks/MCP/Codex 插件/Pi `packages[]` 对受管二进制与托管 Pi 包的实际引用（含 Pi 与 Codex 插件对稳定二进制的隐式引用）及探测完整性（`ProbeComplete`），区别于健康指标 `Wired`。_Avoid_：WiredFlag。
- **二进制状态快照（BinaryStatus）**：只读探测值对象，描述当前执行路径、托管稳定路径存在性与版本匹配状态、`PATH` 命中与遮蔽（`pathShadowed`）状态及对应 Shell 的可复制 `PATH` 配置指引。_Avoid_：PathInfo。

## 参与者与适用行为

| 参与者 | 入口 | 适用行为与错误路径 |
|---|---|---|
| **Claude Code / Agy / Codex 内置 Agent** | `/agent-hud [init\|config\|doctor\|uninstall\|sync]`（经受管或插件 `skills/agent-hud/SKILL.md` 激活） | 通过宿主的原生多选问答向用户采集选择，仅调用确定性 `agent-hud ... --json` 子命令；遇 `foreign_conflict`（退出码 `3`）向用户展示冲突并显式确认后再传 `--replace-hosts`；遇 `hasUnfinishedJournal=true` 展示原请求并经确认走 `--resume`（遇 `resume_target_drift`/`daemon_flush_unverified` 立即停止提示）；遇 `purge_confirmation_required` 单独二次确认后再传 `--confirm-purge`；遇 `config_conflict` 重新 `config inspect --json` 并向用户确认差异后再提交。 |
| **Pi 终端用户** | Pi 内输入 `/agent-hud [子命令]` | 直接由 `adapters/pi/extension.ts` + `commands.ts` 响应：既有 `footer\|below\|above\|off\|status\|reload` 零变化；无参或 `init\|config\|doctor\|sync\|uninstall` 通过原生 `ctx.ui.select/confirm/input/notify` 驱动无头 `--json` 引擎（同步 `env.PWD` 与按命令白名单传 `--cwd`）；卸载自动检测 `hasUnfinishedJournal` 并进入 `--resume` 恢复确认分支；任意对话取消安全中止零写盘；配置冲突禁自动重提交；卸载全程持有 `uninstalling` 独占门禁阻断重连，失败后指引再跑 `/agent-hud uninstall` 恢复或 `/agent-hud footer\|below\|above`；非交互模式（`!ctx.hasUI`）优雅降级为通知与 CLI 指引。 |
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
  [--purge-pi-package] [--purge-binary] [--purge all] [--confirm-purge] \
  [--resume [--expected-run-id <id>]] [--cwd <dir>] [--json]
```

**关键扁平 JSON 契约摘要**（所有布尔诊断字段显式序列化无 `omitempty`，所有公开报告数组字段无 `omitempty` 且空时输出 `[]` 而非 `null`）：
- `config inspect --json`：`{ ok, scope, path, exists, valid, errorCode?, error?, rawSha256, hasUndo, editableRaw?, editableProfile, effectiveProfile, hostOverrideKeys, securityWarnings }`。
- `config undo --json` / `config reset --json`：`ConfigMutationReport` = `{ ok, action("undo"|"reset"), scope, path, newSha256, undoAvailable }`。
- `init --detect --json`：`{ ok, binary: BinaryStatus, config: InitConfigStatus, hosts: [InitHostCheck], themes, presets, locales, pathStyles }`。
- `init --apply --json`：`{ ok, errorCode?, error?, conflictHosts, binary: BinaryInstallResult(内联扁平含 action/reason/sourcePath/targetPath/wiredBinaryPath 及全部 BinaryStatus 字段), configAction, configPath, newSha256?, hosts: [InitHostResult], postCheck?: InitPostCheck }`。
- `uninstall --plan --json`：`{ ok, hasUnfinishedJournal, journalSummary?, requiresConfirmPurge, blockingReasons, dependencies: [HostDependencySnapshot], steps: [UninstallStepPlan], manualFollowups }`。
- `uninstall --apply --json`：`{ ok, errorCode?, error?, runId, resumed, journalPath?, manualActionRequired, steps: [UninstallStepResult], manualFollowups }`。

### 2. 六边形端口与模块边界（严格遵守 `internal/arch_test.go`）

- **`internal/port/inbound.go`**（新增用例与完整显式 JSON tag DTO，既有接口零破坏；完整 Go 结构体定义见实施计划 T01）：
  - 哨兵错误：`ErrNoUndoBackup`、`ErrUninstallInProgress`。
  - `InitUseCase`：`Detect(ctx context.Context, req InitDetectRequest) (InitDetectReport, error)`、`Apply(ctx context.Context, req InitApplyRequest) (InitApplyReport, int, error)`。
  - `ConfigLifecycleUseCase`：`Inspect(cwd string, project bool) (ConfigInspectReport, error)`、`Apply(req ConfigPatchRequest) (ConfigPatchResult, error)`、`Themes() ThemeCatalogReport`（`ThemeCatalogItem.Colors` 类型为 `config.ColorPalette`）、`PreviewDraft(ctx context.Context, req ConfigPreviewRequest) (ConfigPreviewReport, error)`；并新增 `ConfigMutationReport` 供 `config undo/reset --json` 输出。
  - `UninstallUseCase`：`Plan(ctx context.Context, req UninstallRequest) (UninstallPlan, error)`、`Apply(ctx context.Context, req UninstallRequest) (UninstallReport, int, error)`。
  - 既有结构体增量字段：`DoctorReport.Binary *BinaryStatus`、`HostCheck`/`HostWireStatus` 增 `SkillPath`/`SkillStatus`/`SkillError`/`WireStatePresent`/`WireStateDrift`（`HostWireStatus` 另增内部 `ConflictDigest string \`json:"-"\``）、`WireOptions` 增 `SkipSkill`/`ExpectedConflictDigest`/`RequireConflictDigestMatch`、`WireResult` 增 `SkillPath`/`SkillStatus`/`SkillError`。
- **`internal/port/outbound.go`**（非破坏性可选出站端口）：
  - `ConfigPatchStore`：`ApplyPatch(req ConfigPatchRequest) (ConfigPatchResult, error)`、`HasUndo(targetProject bool, cwd string) bool`、`LoadRawSparse(targetProject bool, cwd string) (map[string]any, error)`。
  - `BinaryInspector`：`InspectBinary(version string, env map[string]string) BinaryStatus`；`BinaryInstaller` 嵌入 `BinaryInspector` 并增 `InstallToStable(ctx context.Context, version string, env map[string]string) (BinaryInstallResult, error)` 与 `AcquireDataSharedLock(env map[string]string) (func(), error)`。
  - `DataExclusiveLease`：`Release()`、`DataDir() string`；`CacheLeaseAcquirer`：`TryAcquireCacheSharedLease() (func(), bool, error)`；`PersistenceErrorRecorder`：`RecordPersistenceError(stage string, err error)`、`SnapshotErrors() []string`、`HasErrors() bool`。
  - `UninstallHostStore`：`InspectHostDependencies(host string) (HostDependencySnapshot, error)`、`InspectWireState(host string) (WireStateInfo, error)`、`UnwireForUninstall(host string, opts HostUninstallOptions) (HostUninstallResult, error)`（要求非 nil 且 `DataDir` 匹配的 `opts.DataLease`）、`FinalizeHostUninstall(host string, lease DataExclusiveLease) error`（日志最终收尾时安全删除留存的 `backups/pi-wire.json`）、`EnsureManagedSkillOnly(host string) (SkillSyncResult, error)`。
  - `DaemonShutdownController`：`Shutdown(ctx context.Context, requestID string, onBeforeIPC func(DaemonTargetInfo) error) (DaemonShutdownResult, error)`、`InspectLastShutdownReceipt(requestID string, expectedInstanceID string) (DaemonShutdownReceipt, bool, error)`、`RemoveShutdownReceipt(requestID string) error`、`IsPIDDead(pid int) bool`（延迟 PID 退出核验收敛于 `daemon` 适配器内，保持 `internal/app` 零 `adapter` 导入）。
  - `UninstallFileCleaner`：`AcquireDataExclusiveLock() (DataExclusiveLease, error)`、`AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive bool) (func(), error)`、`ResolveBaseTargets() UninstallJournalTargets`、`LoadJournal() (UninstallJournal, bool, error)`、`SaveJournal(UninstallJournal) error`、`RemoveJournal() error`、`InspectPurgeTargets(cwd string) PurgeTargetInventory`、`PurgeTarget(target string, opts PurgeOptions) PurgeStepResult`。
- **`internal/domain/layout/`**：新增 `MaskSecretsPreserveWhitespace(s string) string`（纯领域函数，零外部导入）。
- **`internal/app/`**：`init_service.go`、`uninstall_service.go`、`lifecycle_redact.go`（含 `RedactRepairReport` 及保空白预览脱敏）、扩展 `shutdown_coordinator.go`（`RunShutdownCoordinatorWithResult`）与 `async_commit_queue.go`（传播 panic/超时）、`config_service.go`/`doctor_service.go`/`repair_service.go`（零 `adapter`/`charm.land` 导入）。
- **`internal/adapter/inbound/cli/`**：`init_cmd.go`、`uninstall_cmd.go`、`config_lifecycle_cmd.go`、`json_error.go`、扩展 `root.go`；热路径 `render`/`hook`/`daemon`/`mcp` 维持低延迟与原退出码契约。
- **`adapters/pi/` & `skills/` & 清单**：新建 `adapters/pi/commands.ts` 接入 `adapters/pi/extension.ts`，同步登记 `pi_embed.go`、`pi_embed_arch_test.go`（含违禁词检查）与 `pi_embed_wire_test.go`；重写 `skills/agent-hud/SKILL.md` 并更新 `.{claude,antigravity,codex}-plugin/*.json`。

## 行为规范（ADDED / MODIFIED）

## ADDED Requirements

### Requirement: 无头初始化探测与分步幂等应用（`agent-hud init`）

`agent-hud init` SHALL 提供只读探测模式（`--detect`）与零锁原始槽位摘要预检阻断、分步幂等的应用模式（`--apply`），在无 TTY 环境下支持确定性脱敏 `--json` 输出；`--apply` 必须在零锁预检阶段完成参数、配置快照与显式目标宿主第三方冲突拦截（含全槽位原始 `ConflictDigest`），默认原子安装当前独立二进制至 `<DataDir>/bin/agent-hud[.exe]` 并写入 `.agent-hud-managed.json`（除非 `--no-install-binary`），按需创建/合并全局 `config.jsonc` 并绑定目标宿主，执行期遇并发外部修改或未确认的新第三方篡改绝不覆写冲突目标，且绝不自动修改用户 shell rc 文件。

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
- **THEN** 退出码为 `0`；仅绑定 Agy 并保留 Claude 第三方配置不动；全局 `config.jsonc` 写入 `theme.name="tokyo-night"`；返回报告中 Agy 为 `wired`、Claude 为 `skipped_foreign`、`conflictHosts=[]`

#### Scenario: 初始化应用原子安装稳定二进制（含归属标记）、绑定宿主并同步受管 Skill
- **GIVEN** 从独立可执行文件运行，`--hosts claude,codex --theme tokyo-night --path-style fish`
- **WHEN** 执行 `agent-hud init --apply --hosts claude,codex --theme tokyo-night --path-style fish --json`
- **THEN** 退出码为 `0`；当前可执行文件被原子复制到 `<DataDir>/bin/agent-hud[.exe]` 且 SHA-256 与 `<DataDir>/bin/.agent-hud-managed.json` 一致；全局 `config.jsonc` 写入 `$schema`、`theme.name="tokyo-night"` 与 `layout.path.style="fish"` 并保留已有注释；Claude 与 Codex 完成绑定并写入受管 `SKILL.md` 与 `wire-state/<host>.json`；JSON 返回扁平 `binary.pathGuidance`、`binary.wiredBinaryPath` 与 `postCheck.smokeRenderOk=true`；用户 `~/.zshrc`/`~/.bashrc` 未被修改

#### Scenario: --no-install-binary 在可识别二进制名下回退绑定并拒绝非标准发行包名
- **GIVEN** `<DataDir>/bin/agent-hud` 尚不存在；场景 A 当前可执行文件为 `/custom/bin/agent-hud`；场景 B 当前可执行文件为 `/downloads/agent-hud-darwin-arm64`
- **WHEN** 分别执行 `agent-hud init --apply --hosts claude --no-install-binary --json`
- **THEN** 场景 A 退出码 `0`、`<DataDir>/bin/agent-hud` 未创建、`binary.action="skipped"`、Claude 绑定路径为 `/custom/bin/agent-hud` 且 `binary.wiredBinaryPath` 匹配；场景 B 退出码 `2`、`errorCode="validation_error"` 且零写盘

#### Scenario: init 参数错误或执行期并发冲突（含全槽位篡改与显式 SHA）返回确定退出码并标明未执行步骤
- **GIVEN** 场景 A 无 `--detect`/`--apply` 或同传两者；场景 B 预检通过后、正式写配置/绑宿主前发生外部并发修改：(1) 省略 `--expected-sha256` 且有配置写操作时全局配置被改写，或无配置标志但显式传过期 `--expected-sha256`；(2) 已授权 `--replace-hosts` 的宿主（含 Agy Hooks、Codex provider/远程 MCP、未知非空对象）在预检后被篡改为不同结构（`ConflictDigest` 变化）；(3) 活跃卸载持 `lifecycle-data.flock`（`LOCK_EX`）
- **WHEN** 执行 `agent-hud init ... --json`
- **THEN** 场景 A 退出码 `2`、stdout 单行 `{"ok":false,"errorCode":"invalid_args",...}`、stderr 为空；场景 B (1) 退 `1` `config_conflict`、(2) 退 `3` `foreign_conflict` 不覆写被篡改槽位、(3) 退 `1` `uninstall_in_progress`，后续未执行宿主均显式标 `status="not_executed"`

---

### Requirement: 受管用户 Skill 锁序三态同步、保护与 Pi 首次快照冻结恢复

当对 Claude Code、Agy CLI 或 Codex CLI 执行 `init --apply`、`wire`（未传 `--no-skill`）或 `doctor --fix`（宿主 `owned && wired` 且未 `skillOptOut`）时，系统 SHALL 在统一宿主锁序（`lifecycle-data.flock` `LOCK_SH` 为外层）下将根包 `PiPackageFS` 内嵌的唯一 `skills/agent-hud/SKILL.md` 以保守三态归属同步至对应宿主用户 `skills/agent-hud/SKILL.md` 并分离记录归属/偏好/错误于 `wire-state/<host>.json`（新建或升级后写 `wire-state` 失败均回滚 `SKILL.md`），绝不覆写或删除符号链接、非普通文件或未登记的既有文件；对 Pi 绑定时 SHALL 保留原始尾随空格 CWD，持久化逐项 `(index, raw)` 首次动作与快照于 `backups/pi-wire.json`（重复 `wire` 无论快照是否为空均继承首次记录），支撑任意持久化边界中断后的幂等恢复。

#### Scenario: 用户自定义、未登记同内容文件或符号链接 Skill 均受保护
- **GIVEN** `${CLAUDE_CONFIG_DIR}/skills/agent-hud/SKILL.md` 为外部符号链接（另含 Agy 父目录为 symlink），且 `${CODEX_HOME}/skills/agent-hud/SKILL.md` 为未在 `wire-state` 登记的既有普通文件（即使内容与内嵌 Skill 相同）
- **WHEN** 依次执行 `agent-hud wire --host claude`、`agent-hud wire --host codex`、`agent-hud doctor --fix` 与 `agent-hud uninstall --apply --hosts claude,codex`
- **THEN** 两次 `wire` 均成功且返回 `skillStatus="foreign_preserved"`；`doctor --fix` 跳过 Skill 写入；`uninstall` 解绑主配置后两处既有 Skill 文件仍原样保留

#### Scenario: --no-skill 跳过无误漂移、升级写回滚、与 Pi 全周期留存备份及多重集重放
- **GIVEN** Claude 已装受管 Skill 后执行 `wire --host claude --no-skill`；Codex 已写入旧版受管 `SKILL.md` 并登记于 `wire-state/codex.json`；Pi 存在四组用例：(a) 被其他包分隔的多条自定义包源 `[A, unrelated, B, A]`（含对象过滤字段、重复项与尾随空格目录 `/real/ws `）经两次 `wire --package-dir` 替换（验证 `pi-wire.json` 先于 `settings.json` 落盘且失败回滚）；(b) 初次 `action="added"`/`migrated_legacy_npm`（空快照）后再执行第二次 `wire --package-dir`；(c) 混合状态（`pi-wire.json` 仍在且实时 `packages[]` 已含部分/全部原始条目与多余受管项）及各持久化边界中断；(d) Phase A 恢复 `[A, unrelated, B, A]` 后因其他宿主失败保留日志与 `backups/pi-wire.json`，在 `--resume` 前外部又执行一次普通 `wire --host pi`（含显式 `--package-dir` 覆盖）——另测手工删掉 `backups/pi-wire.json` 且缺受保护条目的 fail-closed 负例
- **WHEN** 依次验证 `doctor`/`doctor --fix`、Codex 升级遇写错与写 `wire-state` 失败回滚及经真实 `doctor --fix` 恢复、Claude 再次普通 `wire` 重新启用、以及 Pi 卸载恢复与各中断/中途重绑点 `--resume`
- **THEN** Claude `--no-skill` 后 `doctor` 报 `skillStatus="skipped_opt_out"` 且 **`wireStateDrift=false`**，`doctor --fix` 跳过，再次不带 `--no-skill` 的 `wire` 清除 `skillOptOut` 并安装受管 Skill；Codex 升级遇写错保留 `skillManaged=true` 与旧 `skillSha256` 并记 `skillLastStatus="error"`，写 `wire-state` 失败回滚旧 `SKILL.md`，恢复后经真实 `doctor --fix` 以 `host.codex.skill="fixed"` 更新并由 `uninstall` 删文件及空目录；Pi (a) 继承首次快照按原索引原位恢复全部原始项并全链路区分 `/real/ws ` 与 `/real/ws`，(b) 继承首次 `added`/`migrated_legacy_npm` 卸载清空且绝不恢复失效 `npm:agent-hud`，(c) 混合状态与各中断点 `--resume` 均按多重集一次对齐、零重复插入，(d) 中途重绑后 `--resume` 依托留存的 `backups/pi-wire.json` 完整恢复 `[A, unrelated, B, A]` 零丢失，日志收尾后方删 `backups/pi-wire.json`，而备份被外删且受保护计数未满足时 fail-closed 返 `failed` 绝不假报完成

---

### Requirement: 无头配置检查、原子补丁、主题目录与保格式零写盘预览（`agent-hud config inspect/apply/themes/preview/undo/reset`）

`agent-hud config` SHALL 提供无头子命令 `inspect`、`apply`、`themes`、`preview` 与 `undo`/`reset --json`（输出冻结 `ConfigMutationReport`），其中 `inspect` 返回递归脱敏后的目标作用域稀疏配置、合并生效配置、`rawSha256`、`hasUndo` 与安全警告，`apply` 在跨作用域固定锁序（`lifecycle-config.flock` `LOCK_SH` → `config.jsonc.lock` → `.agent-hud.jsonc.lock`）内原子组合 `set` 与 `unset`、保留 JSONC 注释、完成稀疏+全局工作区合并+四宿主 `ResolveForHost` 继承后校验、按显式 `--expected-sha256` 执行乐观锁校验、保护 `.undo.jsonc` 一致性、严守 `ADR-0003` 工作区安全锁并支持无锁零写盘 `--dry-run`。

#### Scenario: config apply 原子 set+unset、跨作用域真实并发串行化、独立全局+跨宿主阈值校验与显式 SHA-256 乐观锁
- **GIVEN** 全局 `config.jsonc` 含注释、带敏感令牌的 `customSegments` 与初始默认 `thresholds.context={warn:60, critical:85}`，经 `agent-hud config inspect --json` 取得 `rawSha256=S1`
- **WHEN** (1) 执行 `config apply --expected-sha256 S1 --set theme.name=nord --set layout.paddingLeft=3 --unset hostOverrides.codex.theme.name --json`；(2) 用旧 `S1` 再调；(3) 传无变化补丁；(4) 全局已有 `warn=70` 时设 `hostOverrides.codex.thresholds.context.critical=65`（及工作区有效覆写下尝试写入非法全局宿主组合）；(5) 从初始 `60/85` 出发，并发执行全局 `thresholds.context.warn=70`（单看合法）与工作区 `thresholds.context.critical=65`（单看合法）
- **THEN** (1) 退出码 `0`，单次写盘生成一份 `.undo.jsonc`，原注释保留，JSON 输出零明文凭据且 `newSha256 != S1`；(2) 退出码 `1`、`config_conflict` 零改动；(3) 不覆写 `.undo.jsonc`；(4) 独立全局校验与跨宿主 `ResolveForHost` 校验均拒绝写盘退 `2`；(5) 跨作用域固定锁序串行化两条各自单看合法的并发补丁，必有一方被拒且最终合并配置恒满足 `warn <= critical`

#### Scenario: config apply 逐类独立拒绝非法补丁、stdin 精确边界与混用标志并保证干跑零写盘
- **GIVEN** 工作区目录 `ws` 下无 `.agent-hud.jsonc`
- **WHEN** 独立执行各负例：(1) `--project --cwd ws --patch-json '{"set":{"customSegments.bad.command":"echo hi"}}'`；(2) 非精确浮点 `layout.paddingLeft: 3.5`；(3) 未知顶层字段 `"extra": 1`；(4) 重复 JSON 键；(5) 路径别名（`layout.paddingLeft` vs `/layout/paddingLeft`）与各自合法的父子路径重叠（`layout.path` vs `layout.path.style`）；(6) 递归 `null`；(7) `--patch-json` 混用 `--set theme.icons=ascii`；(8) `--patch-stdin` 为 `256 KiB + 1`（`262145` 字节）；再执行正例：(9) `--patch-stdin` 恰好 `256 KiB`（`262144` 字节）与 `layout.paddingLeft: 1.0`、`layout.path.maxLength: 2.4e1`；(10) `--project --cwd ws --patch-json '{"set":{"theme.name":"capsule"}}' --dry-run --json`
- **THEN** (1)–(8) 每项均独立退出码 `2`（`validation_error` / `invalid_args`）且零写盘；(9) 正常接受（写 `1` 与 `24`）；(10) 退出码 `0`、`dryRun=true` 返回安全合并后有效预览配置且磁盘未创建 `.agent-hud.jsonc` 或锁文件

#### Scenario: config inspect 损坏配置、undo/reset --json 成功与无备份返回确定性结构化契约
- **GIVEN** 全局 `config.jsonc` 先存在有效配置并经一次修改产生 `.undo.jsonc`，另设损坏配置且无 `.undo.jsonc` 的对照场景
- **WHEN** 分别执行 `config undo --json`、`config reset --json`、以及对照场景的 `config inspect --json` 与 `config undo --json`
- **THEN** 有效场景 `undo --json` 与 `reset --json` 均退 `0` 并输出完整 `ConfigMutationReport`（显式含 `ok=true`、`action`、`scope`、`path`、`newSha256`、`undoAvailable`）；损坏场景 `inspect --json` 退 `2` 且原始 JSON 显式含 `ok=false`、`valid=false`、`errorCode="corrupt_config"`、`hasUndo=false`、`hostOverrideKeys=[]`；无备份 `undo --json` 退 `2` 且输出 `{"ok":false,"errorCode":"no_undo_backup","error":"..."}`

#### Scenario: config themes 与 config preview 保空白/保 SGR 脱敏（覆盖带空格分隔符、自定义段与外部语言包）
- **GIVEN** 全局配置设 `locale="zh-CN"`、`theme.name="nord"`、`theme.separator=" | "`、启用含敏感令牌的自定义段及包含敏感令牌的外部自定义 `locales/` 文件，工作区存在 `.agent-hud.jsonc`，无 TTY
- **WHEN** 执行 `agent-hud config themes --json`、`agent-hud config preview --project --host claude --format ansi --set theme.name=tokyo-night --width 120 --json` 与 `agent-hud config preview --project --host codex --format uitree --set theme.name=tokyo-night --width 120 --json`（另测合法空帧 `"null"`）
- **THEN** `config themes` 返回全部 6 套内置主题（`colors` 序列化自 `config.ColorPalette`）与枚举；ANSI 预览保留 `\x1b[` SGR 色彩、保留 `" | "` 两侧空格与列宽对齐并彻底脱敏配置及外部语言包中的凭据；UiTree 预览保留全局 `zh-CN` 基线、`output` 为合法 Codex `UiTree` JSON、`plainLines` 为保留对齐的真实 HUD 纯文本行（空帧返 `[]`），且磁盘配置零修改

---

### Requirement: 按请求隔离的同实例端到端刷盘可验证无条件安全伴生 Daemon 关停

`port.DaemonShutdownController` SHALL 仅用于显式卸载路径提供无版本门控的 `Shutdown(ctx, requestID, onBeforeIPC)`、`InspectLastShutdownReceipt(requestID, expectedInstanceID)`、`RemoveShutdownReceipt(requestID)` 与 `IsPIDDead(pid)` 方法，依次持 `<CacheDir>/lifecycle-cache.flock (LOCK_SH)` → `daemon-upgrade.lock`（离开即释）、协商式 IPC `shutdown`（先回 `ok` 再退出），在发送 IPC 前经 `onBeforeIPC` 将待验证状态与唯一 `(InstanceID, PID, RequestID)` 持久锁存至卸载日志，并通过全生命周期 `PersistenceErrorTracker`（涵盖 `RenderService` 行内/延迟 `CommitCandidate`/`CommitMatchedInvocations`/`SaveArbitrated`/`SaveIfChanged`、`CostStateStore.AckOutbox` 非 `ENOENT`/损坏错、`AsyncCommitQueue` 拒收/错误/panic、`AsyncSessionSnapshotStore` 写错/超时、`CostLedger` 周期/最终刷盘错，且退场前显式停止并 join 周期刷盘 goroutine）+ `RunShutdownCoordinatorWithResult` + `connWG` 排空超时 + `cleanupSock() error` 汇总写入按请求隔离的 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json` 后依次释放 `daemon-live.lock`、`lifecycle-cache.flock` 与 `bin/lifecycle-binary.flock` 再退出，显式区分 `not_running` / `shutdown` / `removed_stale_socket` / `failed`；无收据 legacy v1（含 POSIX 与 Windows）、行内/延迟/周期刷盘失败/超时/panic、异常退出及拨号错误一律 fail-closed 返 `failed` 阻断 Phase B，且未解决的刷盘失败在 `--resume` 时绝不可被新拉起的替换 Daemon、`not_running` 或 `removed_stale_socket` 掩盖。

#### Scenario: 同版本或 dev 构建独立子进程 Daemon 经 IPC 完整刷盘并写按请求隔离收据后才返回 shutdown
- **GIVEN** 以独立子进程运行当前同版本（或 `"dev"` 版本）`agent-hud daemon`（并发 `cmd.Wait()` 回收避免僵尸 PID），分别挂载正常延迟刷盘 flusher、真实 `RenderWithMeta` 行内注入 `CostStateStore.Save` / `AckOutbox`（损坏 JSON/读错） / `CommitMatchedInvocations` 失败负例、`CostLedger` 周期刷盘失败负例（验证先停并 join 周期刷盘再写收据）、真实 `AsyncCommitQueue` 延迟回调报错/拒收/任务 panic 负例、真实 `AsyncSessionSnapshotStore` `SaveIfChanged` 写错负例、`connWG` 排空超时负例、`cleanupSock` 失败负例以及 `SIGKILL` 异常退出负例
- **WHEN** 调用 `DaemonShutdownController.Shutdown(ctx, requestID, onBeforeIPC)`
- **THEN** 正常组在 IPC 前经 `onBeforeIPC` 收到有效 `(PID > 0, InstanceID != "")`，返回 `action="shutdown"` 与 `method="ipc_shutdown"` 时，周期刷盘已停止并回收、队列/快照/账本已刷盘、按请求隔离的 `<CacheDir>/daemon-shutdown-receipt-<requestId>.json` 匹配 `requestId && instanceId && pid` 且 `ok=true && !timedOut && !panicked && len(persistenceErrors)==0`、`<CacheDir>/daemon-live.lock` 与 `lifecycle-cache.flock` / `bin/lifecycle-binary.flock` 已释放、socket 确认 `ENOENT` 且子进程 PID 已退出（`ProbePIDLiveness == LockDead`）；全部 8 组失败负例（含行内 `CommitMatchedInvocations`、`AckOutbox` 损坏与周期刷盘失败）均返回 `action="failed"` 阻断 Phase B，且 `MCP` 450ms 退出预算保持通过

#### Scenario: 死 socket 自动清理，legacy v1 无收据、拨号错、非 daemon、崩溃中继与替换新实例（含收据防覆盖）均 fail-closed
- **GIVEN** 场景 A 为残留死 Unix socket 且无活 `daemon-live.lock`；场景 B 为无 `shutdown` 能力的 legacy v1 端点或非 daemon 端点（含 POSIX 与 Windows）；场景 C 为拨号权限错/超时；场景 D 为首次卸载发 IPC 前落盘 `in_progress` + `UnresolvedFlushFailure=true` + `(InstanceID=A, PID=p1, RequestID=r1)` 后：(D1) Daemon A 刷盘失败后无 Daemon 运行；(D2) Daemon A 刷盘失败后外部新拉起替换 Daemon B（`InstanceID=B`）；(D3) Daemon A 成功写出 `<CacheDir>/daemon-shutdown-receipt-r1.json` 但卸载崩溃未能清锁，随后替换 Daemon B 启停退出（写 `daemon-last-shutdown.json` 或 `daemon-shutdown-receipt-r2.json`）
- **WHEN** 分别调用 `DaemonShutdownController.Shutdown` 与 `UninstallService.Apply(--resume)`
- **THEN** 场景 A 删除死 socket 返回 `action="removed_stale_socket"`；场景 B（`reason="legacy_v1_no_flush_receipt"`）与 C 均返 `action="failed"` 阻断 Phase B；场景 D1 与 D2 均拒绝以 `not_running` 或替换 Daemon B 的收据消除旧实例 A 的未解决失败，稳定返回 `daemon_flush_unverified`（退出码 `1`）；场景 D3 因按请求隔离的 `daemon-shutdown-receipt-r1.json` 未被 B 覆盖且 `p1` 已死，合法解除 A 的旧锁存并继续恢复流程

---

### Requirement: 两阶段四锁无环内核互斥、目录句柄钉住与 `--expected-run-id` 可恢复安全卸载（`agent-hud uninstall --plan/--apply`）

`agent-hud uninstall` SHALL 提供纯只读无锁的 `--plan` 预览模式与「先纯只读无锁加载日志、核验 `--expected-run-id`、有效请求与目标依赖预检 → 再按 `lifecycle-data.flock` → `bin/lifecycle-binary.flock` → `lifecycle-cache.flock` → `lifecycle-config.flock` 持排他内核锁复核并提交」的两阶段 `--apply` 模式：跨宿主依赖预检基于结构化 `HostDependencySnapshot`（含 Pi 与 Codex 已启用插件隐式稳定二进制依赖及独立 `ResolvedSettingsTarget`/`ResolvedHooksTarget`）；日志 `<DataDir>/uninstall-journal.json` 冻结首次 `ResolvedTargets`（同时独立冻结宿主 `settings` 与 `hooks` 的规范目标，缺失叶溯源至已存在祖先并拒断链 symlink）、Pi 恢复受保护多重集（同时留存 `backups/pi-wire.json` 至日志最终收尾由 `FinalizeHostUninstall` 删除）与 Daemon 发前锁存的 `(InstanceID, PID, RequestID, UnresolvedFlushFailure)`，并将 `DataExclusiveLease` 与 `FrozenTargets` 显式传给 `UnwireForUninstall` 与 `PurgeTarget`（打开 `os.OpenRoot` 后立以 `root.Stat(".")` + `os.SameFile` 钉住目录句柄身份，零自冲突）；Phase A 尽力完成全部目标宿主解绑（保留第三方主槽位、Codex `tui_extensions_statusline` 与未消费原值备份，仍精准剥离自有 Hooks/MCP/受管 Skill）与按请求隔离收据的同实例 Daemon 关停；Phase B 仅在显式分项 `--purge-*`（或 `--purge all`）+ `--confirm-purge`、通过锁内 `RunID` 与依赖重检、Phase A 零失败且取得对应排他内核锁（含 `bin/lifecycle-binary.flock` 防同 `DataDir` 异 `XDG_CACHE_HOME` 活跃 MCP 逃逸）时，按与真实生产者 1:1 对齐的逐目录逐文件锚定白名单（`pi-package/` 逐文件 `.manifest.json` 校验且与 `EnsureEmbeddedPiPackage`/`SweepOrphans` 共用归属叶清理策略）、活锁保护与未知文件默认保留规则依次执行 `cache → pi_package → config → data_residuals(仅 --purge all) → binary`（空目录自底向上方删，`.flock` 哨兵永不 unlink），任一日志写错或 Phase B 硬失败立即中止后续不可逆步骤，托管二进制仅在非源码仓且 `.agent-hud-managed.json` 摘要精确匹配时最后删除（缺归属或摘要失配均保守返 `manual_required`）。

#### Scenario: 卸载计划严格只读无锁并识别第三方保留、Pi/Codex 插件隐式依赖与工作区配置
- **GIVEN** Claude 已接线、Codex 启用 `plugins."agent-hud@..."`（无本地 `[mcp_servers.agent-hud]`）且主槽位为第三方、Pi 通过本地包隐式依赖稳定二进制、`cwd` 存在 `.agent-hud.jsonc`
- **WHEN** 执行 `agent-hud uninstall --plan --purge all --cwd <cwd> --json`
- **THEN** 退出码为 `0`，stdout 返回有序步骤清单、`dependencies` 快照（含 `primarySlotOwnership`/`backupAvailable`/`pluginEnabled=true`/`referencesManagedBinary=true`）、`requiresConfirmPurge=true`、`manualFollowups` 提醒工作区 `.agent-hud.jsonc`；磁盘零创建任何目录、锁文件或 `uninstall-journal.json`

#### Scenario: 缺少 --confirm-purge 或未选宿主存在文件/Pi/Codex 插件隐式依赖时零锁零写入阻断
- **GIVEN** (1) 任意状态；(2) Codex 主槽位第三方但自有 MCP 引用托管二进制（`Wired=false`）；(3) Codex 仅启用 `plugins."agent-hud@..."` 且裸 `agent-hud` 解析到稳定路径；(4) Pi 托管包损坏但 `packages[]` 仍引用 `<DataDir>/pi-package`（`Wired=false`）；(5) Pi 使用自定义本地包隐式依赖稳定二进制
- **WHEN** 分别执行：(1) `uninstall --apply --purge-cache --json`（缺 `--confirm-purge`）；(2)(3)(5) `uninstall --apply --hosts claude --purge-binary --confirm-purge --json`；(4) `uninstall --apply --hosts claude --purge-pi-package --confirm-purge --json`
- **THEN** (1) 退 `2` `purge_confirmation_required`；(2)–(5) 均退 `2` `active_hosts_depend_on_target`；全部零目录/零锁/零磁盘写入

#### Scenario: 第三方接管主槽位时保留第三方配置与未消费原文备份并精准清理自有残留
- **GIVEN** Agy `statusLine` 为第三方但 `hooks.json` 含自有 `"agent-hud"` 与第三方 `"orca-status"`；Codex `status_line_provider` 为第三方、`tui_extensions_statusline = true`、存在自有 `[mcp_servers.agent-hud]` 且 `codex-statusline.json` 同时含原 provider（含 `PreviousProviderRaw`）与原 MCP 备份
- **WHEN** 执行 `agent-hud uninstall --apply --hosts agy,codex --json`
- **THEN** 退出码 `0`；Agy 保留第三方 `statusLine` 与 `"orca-status"`，剥离自有 Hook/受管 Skill/`wire-state`；Codex 保留第三方 `status_line_provider` 与 `tui_extensions_statusline = true`，恢复/清理自有 MCP 且在 `codex-statusline.json` 保留未消费的 provider 备份字段；两宿主均记 `status="partial_foreign_preserved"`

#### Scenario: Phase A/B 阻断、--expected-run-id 防替换、冻结目标漂移、四锁真互斥（含异 CacheDir 活跃 MCP）、统一叶保留与 --resume 完整恢复
- **GIVEN** Claude 与 Agy 均接线，存在用户自定义 `config.mybackup.jsonc`、`daily-cost-notes.json.bak`、`quota-notes.json`、`quota-snapshot-notes.json`、`backups/pi-statusline.json`、`pi-package/user-extra.txt`、`sync-state/.stub-12345678/user-extra`、`locales/custom.json` 与外部二进制（另测 XDG 重合、源码仓 `<DataDir>/go.mod` 与带 `.agent-hud-managed.json` 的 `bin/agent-hud` 重叠、无归属标记/摘要失配二进制、父目录 symlink、**同 `DataDir` 但不同 `XDG_CACHE_HOME` 的活跃 Codex MCP 阻断纯 `--purge-binary`**、`sync`/`config` 持共享锁、以及部分宿主 `--resume` 省略 `--hosts` 场景）；先通过跨平台可注入写错令 Claude 失败运行 `--apply --purge all --confirm-purge --json`
- **WHEN** (1) 首次运行失败；(2) 未带 `--resume` 重跑或传错 `--expected-run-id`（模拟确认 A 后日志被替换为 B）；(3) 切换 `XDG_CONFIG_HOME` 或分别改变宿主 `settings.json` / Agy `hooks.json` symlink 目标后运行 `--resume --expected-run-id <runId> --confirm-purge`；(4) 恢复原环境、解除 Claude 故障且期间重新接线 Agy 后执行 `--apply --resume --expected-run-id <runId> --confirm-purge --json`，随后再执行 `SweepOrphans` 与 `EnsureEmbeddedPiPackage` 重装；(5) 另测同 `DataDir` 异 `XDG_CACHE_HOME` 的活跃 Codex MCP 持 `bin/lifecycle-binary.flock` 阻断纯 `--purge-binary --confirm-purge`、Phase B `purge.cache` 失败立即阻断 `purge.binary`、源码仓重叠/无归属/摘要失配 `bin/agent-hud` 返 `manual_required`、Windows 运行占用返 `manual_required` 退出 `0` 而普通权限错返 `failed` 退出 `1`
- **THEN** (1) 退出 `1`、`partial_failure`，Agy `done`（通过真实 `DataExclusiveLease` 无自冲突完成）、Claude `failed`、Phase B 全 `blocked_by_prior_failure`，日志与备份保留；(2) 分别退 `2` `unfinished_uninstall_journal` 与 `resume_run_id_mismatch` 零写入；(3) 退 `2` `resume_target_drift` 拒绝操作新目标；(4) 先继承日志有效请求再核验 `RunID` 与目标，重检发现 Agy 重新接线并再次解绑，Claude 解绑，Phase B 按 1:1 生产者白名单清理（全部用户同前缀文件、`backups/pi-statusline.json`、`pi-package/user-extra.txt`、`.stub-12345678/user-extra`、`locales/custom.json`、`*.flock` 哨兵与外部二进制完好，且**后续 `SweepOrphans` 与 `EnsureEmbeddedPiPackage` 重装仍完好保留上述用户文件**），最终清日志与收据退 `0`；(5) 真互斥杜绝并发落盘损坏且异 `CacheDir` 活跃 MCP 仍阻断 `--purge-binary`，Phase B 硬失败绝不执行后续 `purge.binary`

---

### Requirement: Pi 扩展原生 `ctx.ui` 生命周期命令、未完成卸载恢复与卸载独占门禁

`adapters/pi/extension.ts` 与 `adapters/pi/commands.ts` SHALL 为 `/agent-hud` 注册 11 子命令自动补全（`AGENT_HUD_SUBCOMMANDS`），保留全部 6 个既有表面控制子命令（`footer|below|above|off|status|reload`），新增 `init`、`config`（覆盖 5 大高频分组）、`doctor`、`sync`、`uninstall`（自动识别 `hasUnfinishedJournal` 进入 `--resume` 恢复流）及无参交互菜单，通过原生 `ctx.ui.select`/`confirm`/`input`/`notify` 驱动无头 `--json` 引擎并同步 `env.PWD = ctx.cwd`（仅对接受 `--cwd` 的命令显式传 `--cwd`）；任意对话取消零写盘且不改变 HUD 表面，配置冲突禁止自动重提交，卸载期间持独占 `uninstalling` 门禁阻断重连/重载，失败后指引再运行 `/agent-hud uninstall` 恢复或显式 `/agent-hud footer|below|above`。

#### Scenario: Pi /agent-hud config 分组菜单应用配置、同步工作区、取消零写盘且冲突须重新确认
- **GIVEN** Pi TUI 模式运行且已挂载 `footer`，进程继承 `PWD=/stale/dir`，会话 `ctx.cwd="/real/ws "`（含尾随空格）
- **WHEN** (1) 依次选「Preset & Theme」→ `tokyo-night` →「Apply」；(2) 任意对话返回 `undefined`/`false`；(3) `config apply` 返回 `config_conflict`
- **THEN** (1) 调用 `config inspect --cwd "/real/ws " --json`、`config themes --json`（不传非法 `--cwd`）、`config apply --cwd "/real/ws " --expected-sha256 <sha> --set theme.name=tokyo-night --json`（子进程 `env.PWD==="/real/ws "`），通知成功并刷新 HUD；(2) 零调用写命令且保持表面不变；(3) 绝不自动重提交，重新 `inspect` 提示差异并回到菜单等待用户明确再次确认

#### Scenario: Pi /agent-hud uninstall 取消零调用、卸载门禁阻断重连、并完整支持未完成日志 --resume 恢复流
- **GIVEN** Pi TUI 模式已连接活跃 Daemon，用户执行 `/agent-hud uninstall`
- **WHEN** (1) 用户选清理缓存但在独立二次 `ctx.ui.confirm` 返回 `false`；(2) 用户完整通过确认并在 `uninstall --apply` 执行期间并发触发 `/agent-hud reload`、`/agent-hud footer`、`session_start` 与迟到渲染回调（含失败分支）；(3) 再次运行 `/agent-hud uninstall` 时 `uninstall --plan --json` 返回 `hasUnfinishedJournal=true`（含原 `journalSummary.runId` 与 purge 请求，另测返回 `resume_run_id_mismatch`、`resume_target_drift` 与 `daemon_flush_unverified`）
- **THEN** (1) 整体中止，**零调用 `uninstall --apply`**，原 `footer` 表面与连接保持不变；(2) 置 `uninstalling=true` 切 `off` 断连，执行期间全部重连/重载/重挂载请求均被阻断，完成后停留在 `off` 并通知脱敏结果（失败分支指引再跑 `/agent-hud uninstall` 恢复或显式 `/agent-hud footer|below|above`）；(3) 展示原 `runId` 与请求摘要并要求确认（含 purge 二次确认）后强制携 `--expected-run-id <runId>` 调用 `uninstall --apply --resume --expected-run-id <runId> [--confirm-purge] --cwd <ctx.cwd> --json`，遇 `resume_run_id_mismatch`/`resume_target_drift`/`daemon_flush_unverified` 立即停止并提示用户

#### Scenario: Pi 无交互 UI 或缺失二进制时优雅降级不抛异常
- **GIVEN** Pi 处于 `mode="print"`（`ctx.hasUI=false`）或二进制路径解析返回 `null`
- **WHEN** 调用 `/agent-hud`、`/agent-hud doctor` 或 `/agent-hud init`
- **THEN** 不抛未捕获异常，不调用不存在的 `ctx.ui.select`，仅通过 `ctx.ui.notify` 输出可读用法或二进制安装路径指引；既有 `/agent-hud footer|below|above|off|status|reload` 全部行为保持不变

---

### Requirement: 统一结构化 Agent Skill 与四端插件清单同步

`skills/agent-hud/SKILL.md` SHALL 定义 Claude Code / Agy / Codex 统一 `/agent-hud <init|config|doctor|uninstall|sync>` 路由与原生多选问答流程（含 5 大高频配置分组与 `hasUnfinishedJournal` → `--resume` 未完成卸载恢复流），严格基于无头 `--json` 引擎而非手改配置文件，强制第三方冲突确认、配置冲突重确认与卸载二次确认，并明确引导独立终端 `agent-hud config` TUI Config Studio 与 `PATH` 指引；各宿主插件清单同步更新元信息与推荐提示词（含 Codex `interface.defaultPrompt` 与 Agy `suggestedPrompts`）并通过全部官方与仓库校验器。

#### Scenario: 单源 SKILL.md、内嵌 commands.ts 与四端插件清单通过全量自动化与官方校验
- **GIVEN** 已更新 `skills/agent-hud/SKILL.md`、`.claude-plugin/*.json`、`.antigravity-plugin/plugin.json`、`.codex-plugin/plugin.json`、`pi_embed.go` 与 `pi_embed_arch_test.go`
- **WHEN** 执行 `pi_embed_arch_test.go`、`pi_embed_wire_test.go`、`codex_manifest_test.go`、`state_and_manifest.test.ts`、`python3 scripts/bump-version.py --verify-sync`、`claude plugin validate .`、`claude plugin validate .claude-plugin/marketplace.json` 与 `agy plugin validate . --strict`
- **THEN** 全部测试与校验均通过，内嵌 `PiPackageFS` 与实际提取目录均包含 `adapters/pi/commands.ts` 与最新版 `skills/agent-hud/SKILL.md`（均通过违禁旧提示检查，且 `SKILL.md` 覆盖 `hasUnfinishedJournal` / `--resume` 与 5 大配置分组），保留 `--host codex` / `/statusline` / `agent-hud mcp` 锚点及 Codex `interface.defaultPrompt` / `skills` / `mcpServers` 路径与 Pi 零运行依赖声明

## MODIFIED Requirements

### Requirement: 既有单宿主绑定（`agent-hud wire`）— 增量支持受管 Skill 同步、`--no-skill`、Pi 首次快照与原 CWD、Codex 原文备份与非致命 Skill 错误上报

`HostSettingsStore.WireWithOptions` 与 `agent-hud wire --host <h>` SHALL 保持全部既有四宿主绑定、三态冲突退出码 `3`、Hooks 安装、Pi 离线包提取与原始备份回滚契约，同时在写事务全程持有 `<DataDir>/lifecycle-data.flock`（`LOCK_SH`），新增可选 `--no-skill`（`WireOptions.SkipSkill`）与全槽位并发校对（`ExpectedConflictDigest`/`RequireConflictDigestMatch`）：对 Claude/Agy/Codex 默认在统一锁序下同步单源受管 `SKILL.md` 并在 `WireResult` 返回 `skillPath`/`skillStatus`/`skillError`（且 `replaced` 无 `omitempty`）、在 `wire-state/<host>.json` 持久化 `skillPath`/`skillManaged`/`skillSha256`/`skillOptOut`/`skillLastStatus`/`skillLastError`（`foreign_preserved` 不覆写也不阻断；遇目录权限或写入错误记 `skillLastStatus="error"`、不回滚主绑定并在 CLI stderr 输出脱敏非致命告警；传 `--no-skill` 持久化 `skillOptOut=true`；不带 `--no-skill` 再次执行清除 `skillOptOut`）；Pi 全链路保留原始尾随空格本地路径、先持久化逐项 `(index, raw)` 首次快照于 `backups/pi-wire.json` 再写 `settings.json` 并在重复 `wire` 时无条件继承首次动作与快照；Codex 在真实结构体 `codexProviderBackup`（`codex-statusline.json`）持久化原文 `PreviousProviderRaw`（覆盖显式 `"default"`、行内父表 `tui = { status_line_provider = ... }`、第三方附加字段与未知结构，其中 `"default"` 不触发冲突）。

#### Scenario: wire 遇受管 Skill 目录只读时保留主绑定、返回 skillStatus="error" 并在 CLI 输出非致命告警
- **GIVEN** Claude `settings.json` 可写，但 `${CLAUDE_CONFIG_DIR}/skills` 目录设为只读
- **WHEN** 执行 `agent-hud wire --host claude`
- **THEN** 退出码为 `0`，`statusLine` 与 Claude Hooks 正常写入并保留，stderr 输出脱敏非致命 Skill 告警，`wire-state/claude.json` 中 `skillManaged=false` 且 `skillLastStatus="error"`

---

### Requirement: 环境诊断与安全自愈（`agent-hud doctor [--fix]`）— 增量输出二进制/PATH、Skill 状态、5 规则语义漂移与全量 `RepairReport` 脱敏，并以独立 action 安全修复受管 Skill

`DoctorService.Diagnose` SHALL 保持严格只读无锁（`ReadOnly: true, SkipSnapshot: true`，绝不创建锁文件）与既有 `OK` 判定逻辑及退出码 `0`/`1`/`2`，在 `DoctorReport` 中增量输出经脱敏投影的 `binary`（含稳定路径、`pathShadowed` 与对应 Shell `PATH` 指引），在每项 `HostCheck` 中增量输出 `skillPath`、`skillStatus`、`wireStatePresent` 与按 5 条规则判定的语义化 `wireStateDrift`（主动 `--no-skill` 跳过时恒不误报漂移）；`RepairService.Repair`（`doctor --fix`）SHALL 保持不隐含 `--replace`、不自动接线未选宿主红线，各修复子步骤在对应域 `lifecycle-*.flock`（`LOCK_SH`）保护下执行，返回前经 `RedactRepairReport` 递归脱敏外层 `Actions[].Message` 与 `PostReport`，Hooks 修复优先沿用宿主当前已绑定有效二进制路径，对 `owned && wired` 且 `skillStatus` 为 `missing` 或 `outdated_managed` 的 Claude/Agy/Codex 宿主以独立 action ID `host.<h>.skill` 执行幂等修复与后置验证，在统一锁序下读改合并 `wire-state/<host>.json`，跳过 `foreign_preserved` 与 `skipped_opt_out`。

#### Scenario: doctor 只读报告稳定路径/PATH、5 规则正反语义漂移，doctor --fix 全量脱敏并独立修复受管 Skill
- **GIVEN** Agy 已绑定（指向自定义有效路径 `/custom/bin/agent-hud`）且缺 Hooks 与受管 `SKILL.md`（另含带凭据错误消息与 Pi 路径供验证 `RepairReport` 脱敏）、Claude 绑定正常仅改过无关 `settings.json` 字段或执行过 `--no-skill`、Codex 曾由 `wire` 绑定但受管 `SKILL.md` 被外改触发正向漂移、`<DataDir>/bin/agent-hud` 不在 `PATH` 中
- **WHEN** 先执行 `agent-hud doctor --host all --json`，再连续两次执行 `agent-hud doctor --fix --host all --json`
- **THEN** `doctor` 退出码 `0` 零写盘零锁，原始 JSON 显式包含 `binary.inPath=false`、`binary.pathGuidance != ""`、Claude `wireStateDrift=false`、Codex `wireStateDrift=true`、Agy `skillStatus="missing"` 且零凭据泄露；首次 `doctor --fix` 的完整 `RepairReport`（含 `actions[].message`）零凭据泄露，同时产生 `host.agy.hooks="fixed"`（使用 `/custom/bin/agent-hud`）与 `host.agy.skill="fixed"`；第二次 `doctor --fix` 全部 action 均为 `skipped`

---

### Requirement: 既有单宿主解绑（`agent-hud unwire`）— 同步清理受管 Skill 与缺失文件残留，并修复 Agy 双文件错误处理与真正回滚

`HostSettingsStore.Unwire`（`agent-hud unwire --host <h>`）SHALL 保持主槽位为第三方时返回 `port.ErrForeignStatusLine`（CLI 退出码 `3`）的既有契约，同时在 `<DataDir>/lifecycle-data.flock`（`LOCK_SH`）保护下：按保守三态归属清理自有受管 `SKILL.md`；Agy 严格按 `settings.json.lock → hooks.json.lock` 先读双文件与备份再提交，当 `hooks.json` 读取非 `ENOENT` 错误或二阶段提交失败时原子回滚已改动的 `settings.json` 及备份并向上返回错误（含回滚失败错误）绝不吞错；当宿主主配置文件已不存在时清理遗留的 `wire-state/<host>.json`（返回删除错误）、`pi-wire.json` 与自有受管 Skill。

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

1. **Windows 运行中自删、源码仓重叠、保守二进制归属与旧版 Daemon 限制**：Windows 禁止删除正在执行的 `.exe` 文件。`uninstall --apply --purge-binary --confirm-purge` 必须将 `purge.binary` 置于最后一步；**以下情形一律保守保留二进制并标 `manual_required`（清理 `uninstall-journal.json`、退出码 `0`、`manualActionRequired: true` 并在 `manualFollowups` 给出精确说明）：(a) 确认的 Windows 正在运行二进制占用错；(b) `<DataDir>` 含 `.git`/`go.mod`/`Makefile`（无论是否存在 `.agent-hud-managed.json` 均无条件保护，且 `init` 与 `ensure-binary.{sh,ps1}` 安装阶段亦同样拒绝）；(c) 缺少 `.agent-hud-managed.json` 归属记录、归属 JSON 损坏或 `sha256` 与实时二进制不匹配**。普通权限、活跃 `<DataDir>/bin/agent-hud.lock`、活跃 bootstrap 暂存文件（含 Windows `.agent-hud.tmp.<PID>.exe`）或 I/O 错误保持 `failed`（退出码 `1` 并保留日志）。无刷盘收据的旧版 v1 Daemon（含 POSIX 与 Windows）在显式卸载路径一律 fail-closed 返 `failed` 阻断 Phase B。
2. **XDG 目录重合/包含、异 `CacheDir` 活跃 MCP、维护期保留文件与永不 unlink `.flock`**：四份内核锁使用不同文件名（`lifecycle-data.flock`、`bin/lifecycle-binary.flock`、`lifecycle-cache.flock`、`lifecycle-config.flock`）天然免疫 XDG 重合；`bin/lifecycle-binary.flock` 按稳定二进制目录隔离，确保共享 `DataDir` 但使用不同 `XDG_CACHE_HOME` 的活跃 MCP 仍阻断 `--purge-binary`；`FileCache.PruneOlderThan`、`paths.SweepOrphans` 与 `EnsureEmbeddedPiPackage` 均与 `UninstallCleaner` 遵守同一归属叶清理与重叠根目录去重规则，绝不在卸载后、清扫或重装中删除 `*.flock` 或已保留的用户文件。
3. **Agy 双路径分离（settings vs skills/hooks）与全量 E2E 隔离**：Agy CLI 配置在 `~/.gemini/antigravity-cli/settings.json`，而全局 Hooks 与全局 Skills 在 `~/.gemini/config/{hooks.json,skills/}`；所有 Go/TS 集成与真实二进制 E2E 必须显式隔离全套 14 项环境变量（`HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`/`XDG_DATA_HOME`/`CLAUDE_CONFIG_DIR`/`ANTIGRAVITY_CLI_CONFIG_DIR`/`ANTIGRAVITY_HOOKS_PATH`/`ANTIGRAVITY_SKILLS_DIR`/`CODEX_HOME`/`PI_CODING_AGENT_DIR`/`AGENT_HUD_SOCKET`/`AGENT_HUD_BIN`/`AGENT_HUD_PACKAGE_DIR`/`PATH` + 原始尾随空格工作区 `PWD`）。
4. **Pi 卸载期并发重连、未完成日志恢复、工作区 `PWD` 漂移与恢复显示**：`adapters/pi/commands.ts` 卸载前先检 `hasUnfinishedJournal` 引导 `--resume`，卸载全程通过 `uninstalling` 门禁阻断重连/重载/会话重挂载，所有 CLI 调用统一同步 `env.PWD = ctx.cwd`（仅对支持 `--cwd` 的命令显式传 `--cwd`），卸载失败后指引再跑 `/agent-hud uninstall` 恢复或执行 `/agent-hud footer|below|above` 恢复显示。
5. **展示脱敏、保空白/保 SGR 预览（含外部 `locales/`）与内部真实值隔离**：所有外部 `--json` 报告（含 `RepairReport.Actions[].Message`）、错误信封、卸载日志摘要与 Pi 通知在输出边界统一经展示投影脱敏（路径用 `layout.RedactPathSensitive`，普通自由文本用 `layout.RedactText`，格式敏感配置字段与渲染预览用保空白 SGR 感知 `layout.MaskSecretsPreserveWhitespace` 兜底覆盖外部 `locales/`），内部文件安装、绑定与清理始终消费未脱敏真实值。
