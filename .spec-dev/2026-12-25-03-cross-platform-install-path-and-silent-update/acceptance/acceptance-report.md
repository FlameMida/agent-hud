# Acceptance Report: cross-platform-install-path-and-silent-update

> Time: 2026-12-25T18:56:00+08:00 | Trigger: 询问门 | Scope: A1–A8 全量代验 + 全量本地回归套件
> Spec: `.spec-dev/2026-12-25-03-cross-platform-install-path-and-silent-update/spec/cross-platform-install-path-and-silent-update-design.md`
> Prototype: 不适用（CLI、安装脚本、PATH 接入与静默更新子系统，无界面定稿）
> Runtime: 候选分支 `plan/2026-12-25-03-cross-platform-install-path-and-silent-update`（提交 `25e72c4`），`CGO_ENABLED=0` 本地静态编译二进制 `./cmd/agent-hud`（`agent-hud 2.0.2`，`darwin/arm64`）+ 隔离临时 `HOME`/`ZDOTDIR`/`XDG_DATA_HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`；并结合全量 Go / Pi / Python 自动化回归测试套件

## Result

**通过（macOS 本地覆盖范围 A1–A8 全部 `pass`；Windows 原生运行时项记于 Not Covered，交由 PR CI Windows 任务实测）**。
- 全量本地回归：
  - `CGO_ENABLED=0 go test -race -shuffle=on -count=1 ./...`：35 包 **1005 项通过**（0 失败）
  - `CGO_ENABLED=0 go test -shuffle=on -count=1 ./...`：35 包 **1005 项通过**（0 失败）
  - `CGO_ENABLED=0 go vet ./...` 与 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...`：通过
  - `node --test adapters/pi/__tests__/*.test.ts`：**31/31 通过**
  - `python3 scripts/release_scripts_test.py`：**6/6 通过**

## Checklist

| 行为 / 检查项 | 怎么看 | 预期 | 实际 | 状态 | 证据 |
|---|---|---|---|---|---|
| A1 `agent-hud path` 接入、三态保护与 `--no-modify-path` | 隔离 `HOME`/`ZDOTDIR`（`.zshrc` 无末尾换行）先后运行 `path status`、`path install`×2、`path uninstall`、改写受管块后 `path uninstall`、`--no-modify-path`、第三方文件占坑 | 建受管软链与补换行的唯一标记块；重复安装幂等且字节不变；卸载还原原 `.zshrc`；改写块与第三方文件均 `skipped_foreign` 零覆写；`--no-modify-path` 返 `opt_out` | `status exit=0 action=missing`；`install#1 exit=0 action=installed rcAction=updated reloadRequired=True`；`install#2 action=up_to_date rcBytesUnchanged=True`；`uninstall action=removed rcExactRestored=True`；改写块卸载 `rcAction=skipped_foreign preserved=True`；`--no-modify-path action=skipped reason=opt_out`；第三方文件 `symlinkAction=skipped_foreign bytesUnchanged=True` | pass | 本次隔离 CLI 实测 + `path_manager_test.go` / `path_cli_test.go` |
| A2 `scripts/install.sh` 隔离安装、PATH 接入与防覆盖 | 隔离 `HOME` 与本地打包二进制源运行 `scripts/install.sh`、`scripts/install.sh --no-modify-path` 及稳定槽位被无归属第三方文件占坑 | 默认落盘并建软链与 `.zshrc` 标记块；`--no-modify-path` 零改软链/rc；无归属第三方文件 fail-closed 非零退出且字节不变 | 默认 `exit=0 symlink=True zshrcManagedBlock=True`；`--no-modify-path exit=0 symlink=False zshrc=False`；第三方槽位 `exit=1 bytesUnchanged=True stderr='agent-hud: unmanaged_binary: refusing to execute or overwrite existing target without matching .agent-hud-managed.json'` | pass | 本次隔离脚本实测 + `ensure_binary_test.go` |
| A3 `agent-hud init --apply` 联动与非 TTY `setup` | 隔离目录执行 `init --apply --hosts none --json`、`init --apply --hosts none --no-modify-path --json` 及非 TTY `setup` | 默认落盘稳定二进制并接入 PATH；`--no-modify-path` 记录 `opt_out` 零建软链；非 TTY `setup` 退 `2` | 默认 `exit=0 stableExists=True pathConfigManaged=True managedSymlinkStatus=ok`；`--no-modify-path exit=0 pathConfigStatus=opt_out symlink=False`；非 TTY `setup exit=2` | pass | 本次隔离 CLI 实测 + `init_cli_test.go` / `wizard_test.go` |
| A4 `config apply --patch-json` 类型校验与工作区防放宽 | 依次提交整数 `48`、字符串 `"48"`、浮点 `48.5`、`hostOverrides.claude.update.mode`，并放工作区 `.agent-hud.jsonc` 尝试放宽全局 `mode="off"`/`checkIntervalHours=48` | 原生整数 `48` 写入成功；字符串/浮点/`hostOverrides.*.update` 均被拒绝；工作区放宽被剥离并产 2 条 `SecurityWarning` | `patch(int 48) exit=0 configGet='48'`；`patch(str '48') exit=2`（`must be a JSON integer, not a JSON string`）；`patch(float 48.5) exit=2`；`patch(hostOverrides.claude.update.mode) exit=2`；`config inspect --cwd <ws>` 返回 `effectiveUpdate={'mode': 'off', 'checkIntervalHours': 48}` 且 `securityWarningsCount=2` | pass | 本次隔离 CLI 实测 + `config_lifecycle_cmd_test.go` / `config/*_test.go` |
| A5 `agent-hud update` 决策表、互斥参数与零网络 `--post-apply` | 测试 `--background --force`、`--post-apply` 缺 `--expected-sha256`、`--offline --post-apply`、`--offline`、`mode="off"` 及 `AGENT_HUD_OFFLINE=1` + 合法 `--post-apply` | 互斥/缺参仅 stdout 单行 JSON `invalid_args` 且 stderr 空、退 `2`；`--offline` 零网络退 `0`；`mode="off"` 返 `skipped (disabled)`；环境变量离线不阻断合法 `--post-apply` | `mutex(--background --force) exit=2 stderrEmpty=True out={"error":"--background and --force cannot be combined","errorCode":"invalid_args","ok":false}`；缺 sha `exit=2 stderrEmpty=True`；`--offline --post-apply exit=2`；`--offline exit=0 action=skipped reason=offline`；`mode=off exit=0 action=skipped reason=disabled`；`AGENT_HUD_OFFLINE=1 + --post-apply exit=0 action=post_applied actions=7` | pass | 本次隔离 CLI 实测 + `update_cli_test.go` / `update_service_test.go` / `fetcher_test.go` / `verifier_test.go` |
| A6 热路径 `notify` 低优先级 `Notice` 与 `auto` 静默 | 预置 `sync-state/update.json`（`latestVersion="9.9.9"`），在 `mode="auto"`、`mode="notify"` 与 `mode="notify"` + 损坏工作区配置下执行 `render --host claude` | 退出码恒 `0`；`auto` 零更新提示零告警；`notify` 显示低优 `v9.9.9` 提示；存在配置告警时不覆盖高优配置告警 | `auto exit=0 has999=False hasWarn=False`；`notify exit=0 noticeLine='⚠ Update available: v9.9.9 (run \`agent-hud update\`)'`；`notify+corruptWorkspace exit=0 has999=False warnLine='⚠ Config error, using defaults. Type /agent-hud to fix config.'` | pass | 本次隔离 CLI 实测 + `render_update_test.go` / `update_bg_trigger_test.go` |
| A7 `doctor` 零网络诊断与 `doctor --fix` `path.symlink` + 组合故障 | 删除已登记软链并预置 `update.json`，测 `doctor --json` 与 `doctor --fix --json`；再写入 0 字节 `LockUnknown` `bin/agent-hud.lock` + 过期 `update-stage/.stage-*.bin` 测组合故障 | 只读 `doctor` 零写盘报 `managedSymlinkStatus="missing"` 与 `update` 摘要；`doctor --fix` 重建软链零改 rc；组合故障清缓存、保留锁不强拆且 `orphans.sweep` 仍返 `failed` | 只读 `doctor exit=0 managedSymlinkStatus=missing update.latest=9.9.9 updateAvailable=True`；`doctor --fix exit=0 path.symlink=fixed symlinkRestored=True rcUntouched=True`；组合故障 `publishLockWarningPresent=True staleStageRemoved=True lockUnknownPreserved=True orphans.sweep=failed ok=False` | pass | 本次隔离 CLI 实测 + `doctor_binary_cli_test.go` / `doctor_fix_cli_test.go` |
| A8 `uninstall --apply --purge-binary --confirm-purge` 清理、`preservedPaths` 与 `--resume` | 分别测试正常全卸载、第三方替换软链卸载，以及 Phase A 中断后重装再执行 `--resume --expected-run-id` | 正常卸载仅留永久 `.flock`；第三方软链保留并列于 `preservedPaths`；重装后 `--resume` 返 `manual_required (target_reinstalled)` 保留新二进制 | 正常卸载 `exit=0 ok=True binLeftovers=['agent-hud-publish.flock', 'lifecycle-binary.flock']`；第三方软链 `preserved=True` 且出现在 `preservedPaths`；中断重装后 `--resume` 返回 `purge.binary.status=manual_required msg='target_reinstalled: stable binary digest, publish generation, or OS file identity changed'` 且 `reinstalledBinKept=True` | pass | 本次隔离 CLI 实测 + `uninstall_cleaner_test.go` / `uninstall_cli_test.go` |

## Gaps / Findings

无阻塞或功能缺陷。

## Not Covered

- **Windows 原生运行时**（`path_windows.go` 注册表/广播、`scripts/ensure-binary.ps1`、`scripts/install.ps1` 与 `ensure_binary_ps1_test.go`）：当前宿主机为 `darwin/arm64` 且未安装 `pwsh`，已完成 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet ./...` 与交叉静态构建，原生运行时测试交由 PR CI（Windows runner）补齐验证。
- **真实外网 GitHub Release 下载**：隔离验收未向 `github.com` 发起外网下载，官方 5 主机白名单、镜像回退、四重门禁与 120s/150s 租约由 `fetcher_test.go` / `verifier_test.go` / `update_service_test.go` 的本地 mock HTTPS 服务全量覆盖。
- **极简容器环境（同时无 `perl` 与 `python3`）**：`ensure-binary.sh` 在此环境下 fail-closed 提示缺少运行环境，留待后续按需扩展。
