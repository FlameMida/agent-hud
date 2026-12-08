# Acceptance Report: daemon-and-pi-adapter

> Time: 2026-12-07 | Trigger: 询问门 | Scope: A1（6 平台静态构建 + 双端插件与 Pi 包清单校验）、A2（编译二进制 CLI / `wire` / `unwire` / `doctor` / 伴生 Daemon 冒烟）、A3（本机 Pi `1.8.0` 真实加载器与端到端渲染/自动退场验证）
> Spec: `.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md`（及 `ADR-0004`）
> Prototype: 不适用（本子项目沿用 `#1` 定稿 `final-hud-v1` 视觉体系，无新增独立原型页）
> Runtime: macOS arm64 · Go `1.27.4` · Node `v26.8.2` · Pi `1.8.0`（`@earendil-works/pi-coding-agent` + `@earendil-works/pi-tui`）· 候选提交 `0a07335`（分支 `plan/2026-12-07-03-daemon-and-pi-adapter`）

## Result

**未完成（本机 macOS 可验证范围 A1–A3 全部通过；仅 Windows Named Pipe 真机运行时因宿主为 macOS 标为 `unverified`，Windows `amd64`/`arm64` `CGO_ENABLED=0` 静态交叉编译已通过）**。

- **全量回归**：
  - `CGO_ENABLED=0 go test -race -count=1 ./...`：`85 passed in 25 packages`（`pass`，含 `TestASTArchitectureBoundaries` 零反向依赖与零竞态）
  - `node --test adapters/pi/__tests__/*.test.ts`：`9 passed, 0 failed`（`pass`，含真实 Go Daemon 超长路径跨语言 IPC 联调与双审查回归用例）

## Checklist

| 编号 / 行为 | 怎么看 | 预期 | 实际 | 状态 | 证据 |
|---|---|---|---|---|---|
| A1：6 平台 `CGO_ENABLED=0` 静态构建与校验和 | `make build-all && make checksums` | 产出 `darwin/linux/windows` × `arm64/amd64` 6 个静态二进制（含 `go-winio` Windows 目标）与 SHA-256 `checksums.txt` | 6 个二进制全部退出码 `0`（4.1M–4.6M），`checksums.txt` 542B 含全部 6 条 SHA-256 摘要 | `pass` | `make build-all && make checksums` 原始输出 |
| A1：Claude / Agy 插件清单与 Pi 包共存校验 | `make validate-plugins` + `node --test adapters/pi/__tests__/state_and_manifest.test.ts` | `claude plugin validate .`、`marketplace.json`、`agy plugin validate .` 全通过；根 `package.json` 零 `dependencies`、含 `pi-package` 与双生态可选 `peerDependencies` | 三项 CLI 均输出 `✔ Validation passed`；TS 清单测试 `pass` | `pass` | `make validate-plugins` 原始输出 |
| A2：真实二进制 `preview --host pi` 与参数拒绝 | `agent-hud preview --host pi --width 120/80`；`agent-hud daemon --idle-timeout 0s` | 120/80 列渲染退出码 `0` 且窄屏收缩；非正 `--idle-timeout` 拒绝并退出码 `2` | `preview` 120/80 列均正常输出 3 行/4 行折叠排版；`daemon --idle-timeout 0s` 输出报错且 `BAD_IDLE_EXIT=2` | `pass` | A2 沙箱实测输出 |
| A2：`wire/unwire --host pi` 与 `doctor` 只读探测 | 隔离 `PI_CODING_AGENT_DIR` 预置字符串+对象包执行 `wire` → `doctor --host all --json` → 启动 `daemon --idle-timeout 400ms` → 复测 `doctor` → 等待自退 → `unwire` | `wire` 保留第三方字符串与对象包；`doctor` 未运行 Daemon 时 `running: false` 且不拉起/不建 Socket；运行中返回真实 `pid`/`version`；空闲后自退并删 Socket；`unwire` 精确移除 `agent-hud` | `wire` 保留 `npm:other-pkg` 与对象包；运行前 `daemon.running: false` 且 `SOCK_BEFORE_EMPTY=yes`、`hosts` 含 `claude`/`agy`/`pi`、`smokeRenderOk: true`；运行中 `pid: 25595, activeConnections: 1`；自退 `DAEMON_AUTO_EXIT=0` 且复测 `running: false`；`unwire` 完整保留第三方包与 `theme` | `pass` | A2 沙箱实测输出 |
| A3：本机 Pi `1.8.0` 真实加载器、实时渲染、`visibleWidth` 强不变量与默认 15s 关窗即净 | 在隔离 `PI_CODING_AGENT_DIR` 用 `agent-hud wire --host pi --package-dir <worktree>` 绑定，调用本机 Pi `1.8.0` `DefaultResourceLoader.reload()` 加载，触发 `session_start(ctx.mode="tui")`、自动拉起真实 Daemon、以 Pi `1.8.0` `visibleWidth` 核验 `[120,80,40,10,4,1]` 宽度、执行 `/agent-hud below/status/off` 与 `session_shutdown` 后等待默认 15s 自退 | `errors=[]`、`warnings=[]`（零宿主依赖告警）；加载 `adapters/pi/index.ts` 与 `skills/hud/SKILL.md`；不订阅 `mcp_servers_change`；实时渲染含模型/分支/上下文与清洗后第三方 `setStatus`；所有宽度均满足 `visibleWidth(line) <= width`；断连后自动拉起的 Daemon 在 15s 默认宽限期后自退并删 Socket | `PI_EXT_COUNT: 1`、`PI_EXT_ERRORS: []`、`PI_EXT_WARNINGS: []`、加载 `adapters/pi/index.ts` 与 `hud` Skill；实时渲染返回含 `Sonnet 4.5`、`21% (42k/200k)`、`⎇ plan/2026-12-07-03-…` 及 `"ext:ok line2"`；`WIDTH_INVARIANT_VERIFIED: [120, 80, 40, 10, 4, 1]`；`DOCTOR_WHILE_LIVE` `pid: 26752`；`/agent-hud below/status/off` 切换正常；`AUTO_SPAWN_DAEMON_CLEAN_EXIT: { daemonPid: 26752, exited: true, socketExists: false }` | `pass` | A3 Pi `1.8.0` 沙箱实测输出 |
| A4：Windows Named Pipe 真机运行时互联 | 在 Windows 主机启动 `agent-hud daemon` 并通过 Node `node:net` 连接 `\\.\pipe\agent-hud-<sid>-<hash>` | 双向 NDJSON 通信与空闲自退正常 | 当前环境为 macOS arm64，未运行 Windows 实机（仅在 A1 完成 `GOOS=windows GOARCH=amd64/arm64` `CGO_ENABLED=0` 静态编译验证） | `unverified` | 仅编译证据（A1） |

## Gaps / Findings

- **未验证项**：`A4` Windows Named Pipe 运行时互联因本机为 macOS 无法直接执行 Windows 二进制；后续在 Windows CI 或 Windows 开发机补跑 `go test -race ./internal/adapter/inbound/daemon ./internal/adapter/outbound/storage/paths` 与 `node --test adapters/pi/__tests__/daemon_ipc_e2e.test.ts` 即可闭环。
- **验收过程无产品缺陷**：A1–A3 一次通过，无残留后台 `agent-hud daemon` 进程，未改动宿主真实 `~/.pi` / `~/.claude` / `~/.gemini` 配置。

## Not Covered

- Windows 真机 Named Pipe ACL（SDDL）与 Node `net.connect` 联调（见 Gaps）。
- 真实终端交互式 Pi TUI 肉眼观感检查（已通过 Pi `1.8.0` 真实 `DefaultResourceLoader` + 真实 `pi-tui` `truncateToWidth`/`visibleWidth` 程序化核验覆盖核心防崩溃与渲染契约）。
