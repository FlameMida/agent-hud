---
spec_dev_roadmap:
  version: 1
  project: agent-hud-v2-polish-and-distribution
  status: active
---

# agent-hud 体验打磨与跨平台分发自动更新 Roadmap

## 目标

围绕用户实机使用反馈，系统解决 `agent-hud` 的显示精度/Agy 对齐问题（#3 首行留白过多、#4 阈值取整未变色、#5 Agy 上下文百分比与宿主不一致）以及跨平台分发体验短板（#1 Linux/macOS/Windows 安装路径与终端直启 `PATH` 配置、#2 静默自动更新与版本检查机制）。由于前 3 项属于局部渲染与 Agy 归一化修复（`light` 档），后 2 项属于跨平台安装架构与静默自更新子系统且需修订 `ADR-0012`（`deep` 档），按风险与依赖拆为 2 个独立子项目顺序推进。

## 分解边界

按**独立子系统与变更风险半径**切分为 2 个顺序子项目：
1. `#1 agy-display-and-threshold-accuracy`：先快速解决实机高感知显示缺陷（#3 全局默认顶部留白归零以消除 Agy 首行空行并修正单/双行零跳高软上限保护 `Notice`、#4 百分比取整与阈值变色对齐；#5 经实机排查与用户裁决保持现行物理窗口口径不变），改动聚焦在 `domain/config`、`domain/layout`、`schemas` 与 `adapters/pi/extension.ts`；
2. `#2 cross-platform-install-path-and-silent-update`：统一设计跨 Linux/macOS/Windows 的二进制安装位置、终端可直启 `PATH` 配置（显式修订 `ADR-0012`）与静默自动更新/检查机制（复用现有 `BackgroundTrigger`、`SyncService`、`EffectiveNetworkPolicy`、Release `checksums.txt` 与三锁原子发布协议），两者强耦合于二进制落盘目录、权限、锁协议与 Windows 运行中文件替换语义。

## 子项目

| # | 子项目 | 范围（一句话） | 依赖 | 状态 | 特性目录 |
|---|--------|--------------|------|------|---------|
| 1 | agy-display-and-threshold-accuracy | 统一全局默认顶部留白归零消除 Agy 首行空行并保护单/双行 `Notice`（#3）、修复指标取整与阈值变色错位（#4）；#5 经核实保持现行物理窗口口径不变 | — | delivered | `.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy` |
| 2 | cross-platform-install-path-and-silent-update | 设计并落地 Linux/macOS/Windows 终端可直启的二进制安装位置与 `PATH` 接入（#1）及静默自动更新与检查机制（#2） | #1 | in-progress | `.spec-dev/2026-12-25-03-cross-platform-install-path-and-silent-update` |

## 原始需求

> 1.二进制文件安装位置和环境变量(安装后需要能直接通过命令行/终端启动二进制，需要关注linux/mac/windows的情况)
> 2.自动更新、更新检查机制，做到静默更新
> 3.agy首行空的太多了,其他agent不会
> 4.到90%还没有变色
> 5.上下文与agy提供的上下文对不上，看看是什么问题

## 上下文胶囊

### #1 agy-display-and-threshold-accuracy

- **关键裁决**：
  - 覆盖原始需求 `#3`、`#4`、`#5`，判定为 `light` 档。
  - `#3` 已查明根因：`DefaultPaddingTop = 1` 在 `ansi.Emitter` 输出前导 `\n`；Codex（`uitree`）忽略之、Pi（`below`/`above`）经 `applyPiSlotPaddingPolicy` 置 `0`、Claude Code 裁剪前导空行，仅 Agy 原样保留前导 `\n` 且自身分割线下已有间距（实测图 4 空约 32px，多出一整行）。
  - `#4` 已查明根因：`layout/metric.go:79` 用 `math.Round(pct)` 渲染整数百分比与进位进度条（如 `89.6%` 显示为 `90%` 且 5 格全满），但 `layout/segments.go:1063` 的 `thresholdColor` 拿未取整浮点比较 `pct >= 90` 导致仍呈 `RoleWarn`（橙黄）；同类错位也波及 `context`/`memory` 与 `warn` 边界。
  - `#5` 已查明根因并形成最终裁决：Agy 官方文档（`antigravity.google/docs/cli/statusline.md`）明确内置 `ctx` 与 stdin `context_window.used_percentage` 对齐**自动压缩上限（auto-compaction ceiling）**（本机 338 次 `CHECKPOINT` 实测触发于 ~500k–512k / BYOM ~256k tokens，且确认压缩后 HUD 的 `ctx` 会立即重计），而 `agent-hud` 按物理窗口 `1,048,576` 重算；经用户明确裁决**保持现行物理窗口口径，不改动 `host/agy` 上下文逻辑**。
- **探索指针**：
  - `internal/domain/layout/metric.go` — 指标百分比四舍五入与进度条计算。
  - `internal/domain/layout/segments.go` — `thresholdColor` 与 `renderContext`/`renderQuota`/`renderMemory`。
  - `internal/adapter/outbound/host/agy/normalizer.go` — Agy 上下文归一化与 commit `cf7fd9c`/`c100a35` 现行实现。
  - `internal/app/render_service.go` — `applyPiSlotPaddingPolicy`、上下文回填与 `RenderService` 管线。
  - `internal/app/context_accuracy_test.go` — Agy 上下文准确性与冷启动 512k 现有契约测试。
- **已扫范围**：已通读上述全部 Go 源码与测试、本机 `~/.config/agent-hud/config.jsonc`、`~/.cache/agent-hud/sessions/`、`~/.cache/agent-hud/quota-snapshot-v2-agy-*.json`、`~/.gemini/antigravity-cli/brain/*/transcript.jsonl`、`~/.gemini/antigravity-cli/settings.json` 及 Antigravity 官方 `statusline.md` / `context.md` / `compact.md`。
- **留给后继的注意事项**：

### #2 cross-platform-install-path-and-silent-update

- **关键裁决**：
  - 覆盖原始需求 `#1`、`#2`，判定为 `deep` 档；需要显式修订 `ADR-0012` 中「稳定二进制仅驻留 `<DataDir>/bin` 且只读输出 PATH 指引、永不改写 shell rc」的既有契约。
- **探索指针**：
  - `.spec-dev/adr/0012-agent-native-headless-lifecycle-and-recoverable-uninstall.md` — 现行二进制发布协议、四锁屏障与卸载契约（含待修订的 PATH 指引红线）。
  - `.spec-dev/adr/0010-async-background-sync-tiered-pricing-and-reversible-ledger.md` — 现行热路径零同步网络、后台脱离单飞进程与 Fail-Closed `EffectiveNetworkPolicy` 契约。
  - `internal/adapter/outbound/storage/paths/binary.go` — `BinaryManager`、`InspectBinary`、`InstallToStable` 与三锁原子发布协议。
  - `internal/adapter/outbound/storage/paths/uninstall_cleaner.go` — Phase B 卸载白名单与二进制归属清理。
  - `scripts/install.sh`、`scripts/ensure-binary.sh`、`scripts/ensure-binary.ps1` — POSIX/Windows 引导下载、镜像回退与 SHA-256 校验脚本。
  - `internal/adapter/outbound/sync/bg_trigger.go`、`internal/app/sync_service.go`、`.github/workflows/release.yml` — 可复用的后台脱离短进程、内核 `*.flock` 单飞冷却退避与 GitHub Release 产物结构。
  - `adapters/pi/binary.ts`、`.mcp.codex.json`、`skills/agent-hud/SKILL.md` — 各宿主二进制定位与调用入口。
- **已扫范围**：已通读上述全部脚本、Go 模块、CI 发布流程与本机安装状态（确认 `~/.local/share/agent-hud/bin/agent-hud` 存在但不在 `PATH`）。续接时需补查 `internal/adapter/inbound/daemon/`、`internal/adapter/outbound/storage/paths/sweeper.go`、`scripts/bump-version.py` 及 Windows 运行中 `.exe` 替换约束。
- **留给后继的注意事项**：

## 备注

- 严格遵守仓库既有架构红线（`ADR-0001..0012`）：`CGO_ENABLED=0` 静态单二进制、六边形单向依赖（`internal/arch_test.go`）、`render`/`hook` 恒返回退出码 `0` 且热路径零同步网络。
