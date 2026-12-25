# ADR-0013: 跨平台受管 `PATH` 接入、三阶段无环锁静默自更新与完整延续无头生命周期引擎

**Status**: Accepted (2026-12-25)
**Supersedes**: ADR-0012

*本 ADR 整体取代 [ADR-0012](0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md)（完整重述并延续其中无头 `--json` 生命周期引擎、单源受管 `SKILL.md`、四锁无环屏障、刷盘可验证关停与两阶段可恢复卸载契约，仅修订并取代其中「稳定二进制仅靠只读 `PATH` 指引、永不修改 `~/.local/bin` 或 shell rc」的条款），同时增补 [ADR-0006](0006-charm-v2-tui-optimistic-jsonc-and-session-snapshots.md)、[ADR-0007](0007-root-embedded-pi-package-and-staged-upgrade.md)、[ADR-0008](0008-lightweight-hook-sidecar-and-three-state-ownership.md)、[ADR-0009](0009-domain-swr-decoupled-mcp-deadline-and-verified-self-heal.md) 与 [ADR-0010](0010-async-background-sync-tiered-pricing-and-reversible-ledger.md)，完整保留六边形单向依赖（`internal/arch_test.go`）、`CGO_ENABLED=0` 静态单二进制、零新增第三方依赖、热路径零同步网络与 `render`/`hook` 恒返回退出码 `0` 红线。*

在保留 `<DataDir>/bin/agent-hud[.exe]` 作为四宿主绑定与 `L1b` 锁隔离权威槽位的前提下，仅输出只读 `PATH` 指引使 Linux、macOS、Windows 用户在安装后仍无法于终端直接运行 `agent-hud`（且 Codex 原生插件 `.mcp.codex.json` 强依赖 `PATH`）；同时缺乏版本检查与静默自动更新机制，使独立二进制与内嵌资产易随发布长期漂移。若迁移权威二进制本体或允许未锚定镜像自更新，则会破坏既有宿主绑定与 [SECURITY.md](../../SECURITY.md) 防篡改边界；若在慢速下载期持有 `L1a`/`L1b` 锁或反向加锁，则会阻塞卸载或破坏四锁无环顺序。决定：

1. **完整延续 `ADR-0012` 仍有效的全部核心契约**：
   - 保留无头 `--json` 生命周期引擎（`init`、`config inspect/apply/themes/preview/undo/reset`、`uninstall --plan/--apply` 含 `--expected-run-id`、统一递归输出脱敏投影与非 `nil` 空数组 `[]`）、独立 Bubble Tea v2 终端 TUI（非 TTY 退出码 `2`）、既有 `unwire` 第三方退出码 `3`、普通升级/`doctor --fix` 严格 SemVer Daemon 仲裁、MCP 450ms 退出预算与日常 `SweepOrphans` 永久排除 `*.flock` 红线。
   - 保留单源内嵌 `skills/agent-hud/SKILL.md` 锁序受控三态同步、Pi `backups/pi-wire.json` 先写备份与全周期留存多重集恢复、Codex `codexProviderBackup` 原文嵌套编辑及 Pi 原生 `ctx.ui` 零外部依赖 `commands.ts`。
   - 保留四锁无环 OS 内核屏障（`L1a <DataDir>/lifecycle-data.flock` → `L1b <DataDir>/bin/lifecycle-binary.flock` → `L2 <CacheDir>/lifecycle-cache.flock` → `L3 <ConfigDir>/lifecycle-config.flock`）、按请求隔离的同实例端到端刷盘可验证 Daemon 关停、目录句柄钉住（`os.OpenRoot` + `os.SameFile`）与两阶段可恢复卸载。
2. **以单一 Go `PathManager` 提供跨 Linux/macOS/Windows 受管 `PATH` 接入与可逆清理（取代 `ADR-0012` 只读 `PATH` 限制）**：
   - 权威二进制继续驻留 `<DataDir>/bin/agent-hud[.exe]`（统一对齐 `AGENT_HUD_DATA_DIR` > `XDG_DATA_HOME/agent-hud` > 平台默认目录），`.agent-hud-managed.json`（Schema v1）保持与 `scripts/ensure-binary.{sh,ps1}` 100% 互操作。
   - 新增 `port.PathConfigurator` 与 `agent-hud path <status|install|uninstall> [--no-modify-path] [--json]`：POSIX 在 `~/.local/bin/agent-hud` 维护受管软链（三态保护绝不覆盖第三方），仅在 `~/.local/bin` 不在 `PATH` 时向对应 shell rc（`zsh`/`bash`/`fish conf.d`/`sh`）原子写入配对 `# >>> agent-hud >>>` ... `# <<< agent-hud <<<` 标记块（拒写符号链接 rc 与损坏标记）；Windows 经 `golang.org/x/sys/windows/registry` 将 `<DataDir>\bin` 写入用户级 `HKCU\Environment\Path`（保留 `REG_EXPAND_SZ`、去重并记录 `addedByAgentHUD`、无需管理员权限）并经 `SendMessageTimeoutW` 广播 `WM_SETTINGCHANGE`；全部归属持久化于 `<DataDir>/bin/.agent-hud-path-managed.json`（`0600`）。
   - `scripts/ensure-binary.{sh,ps1}` 保持纯 stdout 获取原语；`scripts/install.sh`、对称新增的 `scripts/install.ps1`、`init --apply`、`setup`、`config --wizard` 均默认接入并支持 `--no-modify-path` / `AGENT_HUD_NO_MODIFY_PATH=1` 跳过（仅抑制正向接入与修复，绝不阻断卸载）。卸载 Phase B `purge.binary` 在已持排他锁内经 `UninstallPathForUninstall(DataLease, FrozenTargets)` 零自冲突可逆清理，`--resume` 不重读元数据防止假漂移。
3. **默认 `update.mode = "auto"` 三阶段无环锁静默自更新、官方 `checksums.txt` 信任锚点与新二进制保守后置联动**：
   - 配置新增全局顶层 `update` 节（`mode`: `"auto"|"notify"|"off"` 默认 `"auto"`，`checkIntervalHours`: `1..168` 默认 `24`，禁止置于 `hostOverrides`，工作区仅允许单调收紧，接入 Fail-Closed `EffectiveNetworkPolicy` 且 IPC 非默认 `ConfigPath` 强制禁更）。共享纯领域 SemVer 2.0.0 比较器置于 `internal/domain/semver`。
   - 热路径（`render`/`daemon`/`mcp`）仅无锁读 `<CacheDir>/sync-state/update.json`，按含 `lastAttemptUnix` 的统一冷却公式到期时非阻塞脱离拉起 `<StableBinaryPath> update --background`（MCP 经 220ms Winning Gate 延迟提交）；`auto` 模式 HUD 零 `Notice` 打扰，仅 `notify` 模式且无高优配置警告时展示低优先级更新提示。
   - **三阶段无环执行与信任锚点**：① Stage 1 持 `L2 (LOCK_SH) → sync-state/update.flock (LOCK_EX)`，仅从官方 `github.com/FlameMida/agent-hud/releases/latest` 302 探测严格 `vX.Y.Z` tag 并从精确官方 HTTPS 主机白名单（`github.com`、`objects.githubusercontent.com`、`release-assets.githubusercontent.com`、`github-releases.githubusercontent.com`、`raw.githubusercontent.com`）拉取 `checksums.txt`；平台归档经 `ReleaseFetcher.DownloadArchive` 支持 `AGENT_HUD_MIRRORS` HTTPS 镜像回退并在源循环内逐源强制比对官方归档 SHA-256、解压后二进制 SHA-256 与暂存二进制 `--version`；② Stage 2 解锁后由 `BinaryManager.CommitStagedBinary` 按严格无环序一次性持 `L1a (LOCK_SH) → L1b (LOCK_SH) → L2 (LOCK_SH) → update.flock (LOCK_EX) → bin/agent-hud.lock`，锁内重验非源码仓、`.agent-hud-managed.json` 归属与 `<stableBin> --version < targetVer`，同目录复制重验后原子替换（Windows 经同目录 rename-aside `.agent-hud.old.<ts>.<pid>.<seq>.exe` 安全替换运行中 `.exe` 并支持移入失败回滚，`InstallToStable` 同步复用）；③ Stage 3 释放全部锁后由**新二进制**执行 10s 有界非致命 `update --post-apply --from-version <old> --json`，保守刷新受管 `SKILL.md`、`<DataDir>/pi-package/`、已登记软链、清理未锁定 `.old` 并经 `ShutdownIfOutdated` 优雅停机旧版 Daemon。`SweepOrphans` 扩展为严格无环四锁序（仅 `<DataDir>/bin` 已存在时取 `L1b`）并与 `update.flock`、`bin/agent-hud.lock` 互斥杜绝清扫竞态。

被否方案：
- **迁移权威二进制至 `~/.local/bin` 与 `%LOCALAPPDATA%\Programs`**：破坏所有已绑定宿主的绝对路径配置，且将锁与元数据暴露进共享 bin 目录。
- **不建 POSIX 软链而全平台直接将 `<DataDir>/bin` 写入用户 `PATH`**：即使 Linux 默认已含 `~/.local/bin` 也强迫改写 shell rc 并堆叠私有目录。
- **引入 Ed25519 发布签名支持全链路镜像回退，或无签名放行镜像 `checksums.txt`**：前者引入长期私钥轮换与 GitHub Secrets 运维负担，后者允许单个被劫持镜像同时伪造校验和与二进制。
- **在慢速下载期间持续持有 `L1a`/`L1b` 或在 `L2` 内直接重取 `L1a`**：前者导致卸载假阻塞，后者直接违反四锁无环序引发死锁风险。
