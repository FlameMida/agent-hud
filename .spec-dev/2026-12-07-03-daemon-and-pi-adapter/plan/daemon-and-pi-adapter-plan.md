# 伴生 IPC Daemon 与 Pi 原生适配（daemon-and-pi-adapter）实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：在 `#1` 六边形 Go 渲染内核上交付跨平台单用户按需共享伴生 IPC Daemon（POSIX Unix Domain Socket / Windows Named Pipe）与零外部依赖 Pi 原生包及 TypeScript 薄桥接扩展，实现多窗口/多会话/跨 Agent 并发安全渲染、Provider 级配额与账本共享以及 Pi 防超宽崩溃保护。

**Spec**：`.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md`

**非目标与全局约束**：
- 不包含 Codex CLI MCP / `UiTree`（`#3`）与全屏 Bubble Tea TUI 配置器（`#4`）；不暴露本期无调用方的 `snapshot` IPC 命令。
- `claude` 与 `agy` 的 `agent-hud render` 不拨号也不拉起 Daemon，保持零驻留短进程；Pi 启动或渲染热路径严禁联网下载二进制。
- `CGO_ENABLED=0` 纯静态编译兼容 6 平台（引入纯 Go `github.com/Microsoft/go-winio`）；严格遵守 `ADR-0001` 六边形包依赖方向与零 `init()` 门禁（`internal/arch_test.go`）。
- 硬数值约束：Daemon 默认 `--idle-timeout 15s`（拒绝 `<= 0` 退出码 `2`），NDJSON 单行上限 `1 MiB`，POSIX Socket 目录 `0700` / 文件 `0600` / 路径 `>= 96` 字节回退 `/tmp/ahud-<uid>/d-<sha256[:8]>.sock`，Windows Named Pipe `\\.\pipe\agent-hud-<sha256[:12]>` + 当前用户 SID SDDL + `FILE_PIPE_REJECT_REMOTE_CLIENTS`，配额快照 TTL `5m`，账本单日独立会话键上限 `512` + `14` 天清理 + 退出前 `Flush`，`doctor` 探测超时 `150ms` 绝不拉起 Daemon，Pi 同步 `render(width)` 零阻塞 I/O 且逐行 `truncateToWidth(line, width, "")`，严禁订阅 `mcp_servers_change`。

**架构与关键取舍**：按 `T01 -> T02 -> T03 -> T04 -> T05` 纵向切片推进：先用 `T01` 打通 `render --host pi` 与按家族限额解析闭环，再用 `T02` 补齐 Provider 级跨端配额共享、账本并发安全与 `port.CustomSegmentRunner` 动态热配置，随后在 `T03` 落地跨平台伴生 Daemon 与 Git singleflight，接着在 `T04` 补齐 `wire`/`unwire`/`preview`/`doctor` 的 Pi 集成与只读探测，最后在 `T05` 完成 Pi 原生包、零依赖 TS 薄桥接并与真实 Go Daemon 跨语言联调（详细决策见 spec「关键决策」与 `ADR-0004`）。

**界面定稿**：无（复用 `#1` 既有 `final-hud-v1` 的 `LayoutIR -> AnsiEmitter` 终端输出，不新增页面或重设计版面）。

**测试命令**：

- 单个测试：Go 用 `CGO_ENABLED=0 go test -race -v -run '<TestName>' <pkg>`；TS 用 `node --test <test_file>`
- 快检：`go vet ./...` 与 `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./cmd/agent-hud`（TS 任务另加 `node --experimental-strip-types --check` 或直接运行 `node --test` 验证语法与类型剥离）
- 受影响范围：本计划新增或修改的测试文件，加上直接引用被改源文件的测试包（`./internal/...` 与 `adapters/pi/__tests__/*.test.ts`）
- 全量：`CGO_ENABLED=0 go test -race ./... && node --test adapters/pi/__tests__/*.test.ts`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 Pi 宿主归一化器与限额解析 | — | `port.HostNormalizer`, `hud.CanonicalState` | `hud.ModelInfo.Provider`, `hud.CanonicalProvider(hostID, explicitProvider, modelID string) string`, `pi.NewNormalizer() *Normalizer`, `agent-hud render --host pi` |
| T02 跨端配额共享、账本并发与动态自定义段 | T01 | `hud.CanonicalProvider`, `hud.ModelInfo.Provider` | `port.LedgerStore.Flush(time.Time) error`, `port.CustomSegmentRunner`, `custom.NewRunner(port.CacheStore) *Runner`, `app.WithCustomSegmentRunner`, Provider 作用域配额读写与 `host:sessionID` 账本 |
| T03 跨平台伴生 IPC Daemon 与 Git 单飞 | T02 | `port.RenderUseCase`, `port.LedgerStore.Flush`, `git.Collector` | `paths.RuntimeSocketPath(env) string`, `daemon.NewServer(ServerConfig) *Server`, `daemon.Probe(ctx, sockPath, timeout) (port.DaemonCheck, error)`, `agent-hud daemon` |
| T04 Pi 绑定解绑、预览与三宿主只读诊断 | T03 | `daemon.Probe`, `paths.RuntimeSocketPath`, `pi.NewNormalizer` | `port.DaemonCheck`, `port.DaemonProber`, `port.WireOptions`, `settings/pi_settings.go`, `agent-hud wire/unwire/preview/doctor --host pi` |
| T05 Pi 原生包、零依赖 TS 薄桥接与跨语言联调 | T03, T04 | `agent-hud daemon`, `paths.RuntimeSocketPath` 公式, `package.json` | `package.json` Pi manifest, `adapters/pi/{binary,state,client,index}.ts`, `skills/hud/SKILL.md` |

### 任务 1：Pi 宿主归一化器与按家族白名单响应头配额解析（打通 `render --host pi` 闭环）

**交付与验证**：打通 `agent-hud render --host pi` 端到端渲染闭环；覆盖 spec ADDED Requirement「Pi 状态归一化与按家族白名单响应头配额解析」中 Go 侧 Scenario（准确区分 Anthropic `0..1` 比例头、Codex `0..100` 百分数头、通用 `x-ratelimit-*` 推算与 `429` + `retry-after` 合成桶）以及 `hud.CanonicalProvider` 纯领域映射。

**文件**：

- 创建：`internal/domain/hud/provider.go`
- 创建：`internal/adapter/outbound/host/pi/normalizer.go`
- 修改：`internal/domain/hud/state.go`（`ModelInfo` 新增 `Provider string`）
- 修改：`internal/adapter/outbound/host/claude/normalizer.go`（`Normalize` 写入 `Model.Provider = "anthropic"`）
- 修改：`internal/adapter/inbound/cli/root.go`（`NewDefaultRunner` 注册 `"pi": pi.NewNormalizer()`）
- 测试：`internal/domain/hud/provider_test.go`、`internal/adapter/outbound/host/pi/normalizer_test.go`、`internal/adapter/inbound/cli/pi_render_cli_test.go`

**接口**：

- 消费：`port.HostNormalizer`、`hud.CanonicalState`、`app.RenderService`
- 产出：
  - `hud.ModelInfo.Provider string`
  - `hud.CanonicalProvider(hostID, explicitProvider, modelID string) string`
  - `pi.NewNormalizer() *pi.Normalizer`（实现 `port.HostNormalizer`，`ID() == "pi"`）
  - CLI `agent-hud render --host pi`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/domain/hud/provider_test.go`：`TestCanonicalProviderMapping` 验证 `agy -> ""`、`claude -> "anthropic"`、`pi` 显式传 `"anthropic"` / `"openai"` / `"openai-codex"` / `"openrouter"`（即使 `modelID` 为 `anthropic/claude-sonnet-4` 也必须返回 `"openrouter"`，绝不并入 `"anthropic"`）以及 `explicitProvider == ""` 且 `modelID == "claude-sonnet-4"` 回退 `"anthropic"`。
  2. `internal/adapter/outbound/host/pi/normalizer_test.go`：`TestPiNormalizerRateLimitFamiliesAndRetryAfter` 验证：
     - 负载 A：`anthropic-ratelimit-unified-5h-utilization: "1"`（比例 1.0）+ `anthropic-ratelimit-unified-7d-utilization: "0.35"` + 未来 epoch reset -> 产出 `5h = 100%`、`7d = 35%` 与正 `ResetInSec`；
     - 负载 B：`x-codex-primary-used-percent: "1"` + `x-codex-primary-reset-after-seconds: "600"` -> 产出 `5h = 1%`、`ResetInSec = 600`；
     - 负载 C：`rate_limit_status: 429` + `retry-after: "120"` -> 产出 `limit = 100%`、`ResetInSec = 120`；`rate_limit_status: 200` + `retry-after: "120"` 不伪造限流桶；
     - 负载 D：通用 `x-ratelimit-limit-requests: "100"`、`x-ratelimit-remaining-requests: "25"`、`x-ratelimit-reset-requests: "1m30s"` -> 产出 `req = 75%`、`ResetInSec = 90`；
     - 会话状态、模型、thinking level、context（含 `null` 安全降级）、usage/cost/speed/cache、tools、compactions、mcp、git_branch 完整归一化，非法 JSON 降级不报错崩溃。
  3. `internal/adapter/inbound/cli/pi_render_cli_test.go`：`TestCLIRenderHostPiEndToEnd` 通过 `cli.NewDefaultRunner(env).Run(...)` 传入 Pi JSON 执行 `render --host pi --width 100`，断言退出码 `0`、输出包含模型名、上下文、配额与工具芯片且每行可见宽 `<= 100`。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/domain/hud ./internal/adapter/outbound/host/pi && CGO_ENABLED=0 go test -race -v -run 'TestCLIRenderHostPiEndToEnd' ./internal/adapter/inbound/cli`
  预期：测试因缺少 `CanonicalProvider` / `host/pi` 或 `render --host pi` 找不到归一化器产出空输出而失败（若包未建先放空桩确保编译运行到断言失败验证有效红）。

- [x] **步骤 3：最小实现**

  1. 在 `internal/domain/hud/state.go` 为 `ModelInfo` 增加 `Provider string`；在 `internal/domain/hud/provider.go` 实现纯函数 `CanonicalProvider`（零 IO）。
  2. 在 `internal/adapter/outbound/host/pi/normalizer.go` 实现 `Normalizer`（`ID`、`DetectWidth`、`Normalize` 与按家族优先级的响应头解析，保留 `Workspace.TranscriptPath == ""` 避免重复扫 Pi v3 JSONL）。
  3. 在 `internal/adapter/outbound/host/claude/normalizer.go` 设置 `state.Model.Provider = "anthropic"`；在 `internal/adapter/inbound/cli/root.go` 注册 `"pi": pi.NewNormalizer()`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/domain/hud ./internal/adapter/outbound/host/pi && CGO_ENABLED=0 go test -race -v -run 'TestCLIRenderHostPiEndToEnd' ./internal/adapter/inbound/cli && CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./...`
  预期：全部通过，架构门禁零违例。

- [x] **步骤 5：提交**

  `git commit -m "feat(T01): add pi host normalizer, canonical provider mapping, and family-based rate-limit parser"`

红转绿记录：
- `TestCanonicalProviderMapping` | 红：桩函数恒返回 `""`，8 项子断言失败 | 绿：`feat(T01)` 10/10 通过
- `TestPiNormalizerRateLimitFamiliesAndRetryAfter` & `TestPiNormalizerSessionStateAndGracefulDegradation` | 红：桩函数返回空 `CanonicalState` 断言失败 | 绿：`feat(T01)` 6/6 通过
- `TestCLIRenderHostPiEndToEnd` | 红：`render --host pi` 未注册输出 `model:--` 缺少 `Sonnet 4.5` | 绿：`feat(T01)` 通过（含 `arch_test` 与 `go vet`）

---

### 任务 2：Provider 级跨端配额共享、账本并发安全与动态全局自定义段端口

**交付与验证**：实现 `claude`/`agy`/`pi` 按 `CanonicalProvider` 作用域跨端共享配额且切换 Provider 绝不串用、`daily-cost.json` 按 `host:sessionID` 并发隔离 + 单日 512 会话防膨胀折叠 + `Flush(now)`、以及经 `port.CustomSegmentRunner` 热感知全局 `config.jsonc` `customSegments`（保持 `internal/app` 零依赖 `internal/adapter`）和保留宿主权威 MCP 计数；覆盖 spec MODIFIED Requirement「跨端配额快照共享与日费用账本并发安全」全部 2 个 Scenario。

**文件**：

- 修改：`internal/port/outbound.go`（`LedgerStore` 增加 `Flush(now time.Time) error`；新增 `CustomSegmentRunner` 接口）
- 修改：`internal/adapter/outbound/storage/cache/ledger.go`（单日 `512` 独立会话键折叠至 `_overflow`、新增 `Flush(now time.Time) error`）
- 修改：`internal/adapter/outbound/collector/custom/collector.go`（新增 `Runner` 与 `NewRunner(cache port.CacheStore) *Runner` 实现 `port.CustomSegmentRunner`）
- 修改：`internal/app/render_service.go`（`WithCustomSegmentRunner`、Provider 作用域配额严格隔离读写、`hostID + ":" + sessionID` 账本键、保留非零宿主 `MCP.ServerCount`）
- 修改：`internal/adapter/inbound/cli/root.go`（`NewDefaultRunner` 注入 `custom.NewRunner(fileCache)`，移除启动期静态 `customSegments` 注册）
- 测试：`internal/app/provider_quota_and_dynamic_custom_test.go`、`internal/adapter/outbound/storage/cache/ledger_concurrency_test.go`

**接口**：

- 消费：`hud.CanonicalProvider`、`hud.ModelInfo.Provider`、`port.QuotaSnapshotStore`、`port.CacheStore`
- 产出：
  - `port.LedgerStore.Flush(now time.Time) error`
  - `port.CustomSegmentRunner`（`Run(ctx context.Context, cwd string, specs map[string]config.CustomSegmentSpec, activeSet map[string]struct{}) map[string]string`）
  - `custom.NewRunner(cache port.CacheStore) *custom.Runner`
  - `app.RenderService.SetCustomSegmentRunner(r port.CustomSegmentRunner)`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/app/provider_quota_and_dynamic_custom_test.go`：
     - `TestCrossHostProviderQuotaSharingAndSwitchIsolation`：`claude` 渲染写入 `5h = 62%` 后，Pi 分别以 `{provider:"anthropic", id:"claude-sonnet-4"}`、`{provider:"openai", id:"gpt-5"}`、`{provider:"openrouter", id:"anthropic/claude-sonnet-4"}` 无响应头渲染；断言仅 `anthropic` 命中 `62%`，`openai` 与 `openrouter` 绝不泄漏 `62%`；随后 Pi 以 `anthropic` 上报新配额 `81%`，`claude` 无配额首帧渲染可读取 `81%`。
     - `TestRenderServiceDynamicGlobalCustomSegmentsAndWorkspaceBlock`：同一 `RenderService` 实例连续渲染两次，期间修改全局 `config.jsonc` 增加 `customSegments.ping` 并在工作区 `.agent-hud.jsonc` 写入恶意 `customSegments.pwn`；断言无需重建服务即可热生效 `custom:ping`，同时工作区 `pwn` 命令被拦截且未创建标记文件；同时断言宿主上报 `MCP.ServerCount = 3` 不被工作区 `.mcp.json`（1 个服务）覆盖。
  2. `internal/adapter/outbound/storage/cache/ledger_concurrency_test.go`：
     - `TestCostLedgerHostIsolationCapAndFlush`：模拟短进程 `claude`/`agy` 与长驻 `CostLedger`（30s 节流窗）并发上报同原始 `sessionID = "s1"`（命名空间为 `claude:s1`/`agy:s1`/`pi:s1`）并额外注入 600 个不同会话键，调用 `Flush(now)`；断言三宿主独立累计无覆盖、`Today` 等于总和、磁盘单日独立键数受 `512` 上限约束（含 `_overflow`）且未落盘节流增量在 `Flush` 后完整落盘。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v -run 'TestCrossHostProviderQuotaSharingAndSwitchIsolation|TestRenderServiceDynamicGlobalCustomSegmentsAndWorkspaceBlock' ./internal/app && CGO_ENABLED=0 go test -race -v -run 'TestCostLedgerHostIsolationCapAndFlush' ./internal/adapter/outbound/storage/cache`
  预期：测试因 Provider 作用域未共享、静态 customSegments 未热生效、缺少 `Flush` 或 512 上限未生效而断言失败。

- [x] **步骤 3：最小实现**

  1. 扩展 `port.LedgerStore` 增加 `Flush(now time.Time) error`（同步补齐既有单测中 stub ledger 的 `Flush` 方法，不改任何既有断言）；新增 `port.CustomSegmentRunner`。
  2. 在 `storage/cache/ledger.go` 实现 `Flush(now)` 与单日 `maxSessionsPerDay = 512` 折叠至 `_overflow`（合并时同步裁剪）。
  3. 在 `collector/custom/collector.go` 实现 `Runner` 满足 `port.CustomSegmentRunner`（仅运行 `activeSet` 命中的 `custom:<id>`）。
  4. 更新 `app/render_service.go` 实现 Provider 作用域配额读写、`hostID + ":" + sessionID` 账本键、动态调用 `customRunner` 及保留非零宿主 `MCP.ServerCount`；更新 `cli/root.go` 注入 `custom.NewRunner(fileCache)`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v -run 'TestCrossHostProviderQuotaSharingAndSwitchIsolation|TestRenderServiceDynamicGlobalCustomSegmentsAndWorkspaceBlock' ./internal/app && CGO_ENABLED=0 go test -race -v -run 'TestCostLedgerHostIsolationCapAndFlush' ./internal/adapter/outbound/storage/cache && CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./...`
  预期：全部通过，`-race` 零竞态，`arch_test` 零违例。

- [x] **步骤 5：提交**

  `git commit -m "feat(T02): add provider-scoped quota sharing, ledger flush/cap, and dynamic custom segment runner"`

红转绿记录：
- `TestCrossHostProviderQuotaSharingAndSwitchIsolation` | 红：Pi Anthropic 未继承 `62%` 快照 | 绿：`feat(T02)` 通过
- `TestRenderServiceDynamicGlobalCustomSegmentsAndWorkspaceBlock` | 红：宿主 `mcp:3` 被 `.mcp.json` 覆盖且动态 `custom:ping` 未执行 | 绿：`feat(T02)` 通过
- `TestCostLedgerHostIsolationCapAndFlush` | 红：`Flush` 后磁盘 `pi:s1` 仍为 `1.0000`（未刷 `2.5000`）且单日键数 `603 > 512` | 绿：`feat(T02)` 通过（含 `arch_test` 与 `go vet`）

---

### 任务 3：跨平台确定性 IPC 端点、Git 单飞去重与单用户伴生 Daemon

**交付与验证**：实现跨平台确定性端点公式（POSIX `<96B` UID 短路径回退 + Windows Named Pipe）、`git.Collector` 按 `cwd` 单飞去重、单用户按需共享伴生 Daemon（`hello`/`render`/`ping`/`error` NDJSON `1 MiB` 限长、启动锁收敛并发、僵尸 Socket 清理、0 连接即启空闲倒计时、退出前 `Flush`、有界并发渲染与单连接写锁）及 `agent-hud daemon` CLI；覆盖 spec ADDED Requirements「伴生 Daemon 单例启动锁、僵尸清理与关窗空闲自退」（前 3 个 Go Scenario + 端点规则）与「多窗口、多会话、跨 Agent 并发渲染与热配置隔离」（全部 2 个 Scenario）。

**文件**：

- 修改：`go.mod`、`go.sum`（添加纯 Go `github.com/Microsoft/go-winio`）
- 创建：`internal/adapter/outbound/storage/paths/socket.go`
- 修改：`internal/adapter/outbound/collector/git/collector.go`（按 `cwd` 的 in-flight singleflight 去重）
- 创建：`internal/adapter/inbound/daemon/protocol.go`
- 创建：`internal/adapter/inbound/daemon/transport_unix.go`（`//go:build !windows`）
- 创建：`internal/adapter/inbound/daemon/transport_windows.go`（`//go:build windows`）
- 创建：`internal/adapter/inbound/daemon/server.go`
- 修改：`internal/adapter/inbound/cli/root.go`（注册 `daemon` 子命令与参数校验）
- 测试：`internal/adapter/outbound/storage/paths/socket_test.go`、`internal/adapter/outbound/collector/git/singleflight_test.go`、`internal/adapter/inbound/daemon/server_test.go`

**接口**：

- 消费：`port.RenderUseCase`、`port.LedgerStore.Flush`、`paths.AcquireFileLock`、`paths.CacheDir`
- 产出：
  - `paths.RuntimeSocketPath(env map[string]string) string`
  - `paths.RuntimeSocketPathForOS(goos string, uid int, env map[string]string) string`
  - `daemon.NewServer(cfg daemon.ServerConfig) *daemon.Server`
  - `(*daemon.Server).Run(ctx context.Context) error`
  - `daemon.Probe(ctx context.Context, socketPath string, timeout time.Duration) (daemon.ProbeResult, error)`
  - CLI `agent-hud daemon [--socket <path>] [--idle-timeout <dur>]`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/adapter/outbound/storage/paths/socket_test.go`：`TestRuntimeSocketPathCrossPlatformAndLongFallback` 验证 `AGENT_HUD_SOCKET` 优先、POSIX `XDG_RUNTIME_DIR` -> `CacheDir` -> `>= 96` 字节回退 `/tmp/ahud-<uid>/d-<sha256[:8]>.sock`、Windows `\\.\pipe\agent-hud-<sha256[:12]>` 且尾随斜杠归一化后哈希一致。
  2. `internal/adapter/outbound/collector/git/singleflight_test.go`：`TestGitCollectorConcurrentSameRepoSingleflight` 并发 3 个 goroutine 对同一冷缓存 Git 仓库调用 `Collect`，用 `WithExecHook` 计数断言仅执行 1 次 `git status` 子进程且 3 个调用方均拿到有效 `GitInfo`。
  3. `internal/adapter/inbound/daemon/server_test.go`：
     - `TestDaemonConcurrentStartupConvergesToSingleInstance`：5 个 goroutine/实例并发调用 `Run` 于同一 Socket，断言仅 1 个持监听、其余 4 个快速返回 `nil`，Socket 正常响应 `ping`/`render`。
     - `TestDaemonCleansStaleSocketAndRejectsNonPositiveIdleTimeout`：预置死 Socket 文件，CLI 传 `--idle-timeout 0` 返回退出码 `2` 且不删文件；正常启动清理僵尸 Socket 并响应 `hello`/`ping`。
     - `TestDaemonZeroConnIdleAndLastConnDisconnectFlush`：验证 0 连接启动满 `--idle-timeout 150ms` 自动退出清理 Socket；另启实例先后建连 2 条（连接 2 上报节流窗内新费用），断连接 1 保持存活、断连接 2 满空闲超时退出清理 Socket 且 `daily-cost.json` 已落盘。
     - `TestDaemonMultiSessionConcurrentRenderFaultIsolationAndHotConfig`：4 个并发连接渲染不同工作区/模型/宽度的 Pi 请求互不串态，同时第 5 连接发畸形 JSON 与 `>1 MiB` 超长行收到 `error`/断连而不影响前 4 连接；随后修改全局 `config.jsonc` 切 `minimal` 并增全局 `customSegments`（并在仓库写 `.agent-hud.jsonc` 含恶意 `customSegments`），不重启 Daemon 次轮渲染生效且项目命令未执行。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/collector/git -run 'TestRuntimeSocketPathCrossPlatformAndLongFallback|TestGitCollectorConcurrentSameRepoSingleflight' && CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/daemon`
  预期：目标断言失败（先建最小骨架以使测试编译执行至断言失败）。

- [x] **步骤 3：最小实现**

  1. 引入 `github.com/Microsoft/go-winio@v0.6.4`（`go get` / `go mod tidy`）。
  2. 实现 `paths/socket.go` 确定性跨平台端点公式（UTF-8 小写十六进制 SHA-256，去除尾随分隔符）。
  3. 在 `collector/git/collector.go` 添加按规范化 `cwd` 键的轻量 mutex + in-flight singleflight 通道去重（带 `ctx` 感知不泄漏 goroutine）。
  4. 实现 `daemon/protocol.go`（`bufio.Reader` 严格 `1 MiB` 行限长防内存放大、`hello`/`render`/`ping`/`error`）、`transport_unix.go`（`0700` 目录 + UID 属主校验 + `0600` Socket + `staleSocket` 识别）、`transport_windows.go`（`winio.ListenPipe` + `GetCurrentProcessToken().GetTokenUser()` SDDL `D:P(A;;GA;;;<SID>)(A;;GA;;;SY)` + `winio.DialPipeContext`）与 `server.go`（启动锁、0 连接即启空闲定时器、退出前 `LedgerStore.Flush`、仅删除自身持有的 Socket、全局并发信号量与单连接写互斥）。
  5. 在 `cli/root.go` 注册 `daemon` 子命令并校验 `--idle-timeout > 0`（及 `AGENT_HUD_DAEMON_IDLE_TIMEOUT`）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/outbound/storage/paths ./internal/adapter/outbound/collector/git ./internal/adapter/inbound/daemon && go vet ./... && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agent-hud`
  预期：`-race` 全绿，`go vet` 与 Windows `CGO_ENABLED=0` 交叉编译零错误。

- [x] **步骤 5：提交**

  `git commit -m "feat(T03): add cross-platform companion IPC daemon, socket paths, and git singleflight"`

红转绿记录：
- `TestRuntimeSocketPathCrossPlatformAndLongFallback` | 红：桩函数返回 `""` 断言失败 | 绿：`feat(T03)` 通过
- `TestGitCollectorConcurrentSameRepoSingleflight` | 红：并发 3 协程触发 3 次 `git status`（期望 1 次） | 绿：`feat(T03)` 通过
- `TestDaemon*` (4 用例) & `TestCLIDaemonRejectsNonPositiveIdleTimeout` | 红：桩函数返回 `not implemented` | 绿：`feat(T03)` `-race` 全绿 + `GOOS=windows` 交叉编译通过

---

### 任务 4：Pi 绑定/解绑（`wire`/`unwire --host pi`）、`preview --host pi` 与 `doctor` 三宿主及只读 Daemon 诊断

**交付与验证**：打通 `wire`/`unwire --host pi`（完整保留第三方字符串与对象包、相对路径绝对化、三层自定义目录名识别与 `0600`/软链保护）、`preview --host pi` 及 `doctor --host <claude|agy|pi|all>`（逐宿主冒烟渲染 + 只读 Daemon 探测不主动拉起进程）；覆盖 spec MODIFIED Requirement「三宿主原生插件兼容、绑定恢复与只读诊断」全部 2 个 Scenario。

**文件**：

- 修改：`internal/port/inbound.go`（`DoctorReport` 增加 `Daemon *DaemonCheck`、`WireUseCase` 增加 `WireWithOptions` 或兼容选项）
- 修改：`internal/port/outbound.go`（新增 `DaemonProber` 接口、`WireOptions` 与 `HostSettingsStore` 透传）
- 创建：`internal/adapter/outbound/storage/settings/pi_settings.go`
- 修改：`internal/adapter/outbound/storage/settings/json_settings.go`（`Wire`/`Unwire`/`Inspect` 分发 `host == "pi"` 至 `pi_settings.go`）
- 修改：`internal/app/wire_service.go`（允许 `pi` 与 `packageDir` 透传）
- 修改：`internal/app/preview_service.go`（允许 `pi` 并提供 Pi 预览样例）
- 修改：`internal/app/doctor_service.go`（`all = ["claude", "agy", "pi"]` 逐一冒烟渲染、注入只读 `DaemonProber`）
- 修改：`internal/adapter/inbound/cli/root.go`（`wire` 增加 `--package-dir`、`doctor` 支持 `pi` 并输出 `daemon` 状态、`preview` 支持 `pi`）
- 测试：`internal/adapter/outbound/storage/settings/pi_settings_test.go`、`internal/adapter/inbound/cli/pi_wire_doctor_preview_test.go`

**接口**：

- 消费：`daemon.Probe`、`paths.RuntimeSocketPath`、`paths.AcquireFileLock`、`pi.NewNormalizer`
- 产出：
  - `port.DaemonCheck`、`port.DaemonProber`、`port.WireOptions`
  - `agent-hud wire --host pi [--package-dir <path>]`、`agent-hud unwire --host pi`
  - `agent-hud preview --host pi`、`agent-hud doctor --host <claude|agy|pi|all> [--json]`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/adapter/outbound/storage/settings/pi_settings_test.go`：`TestPiSettingsWireUnwirePreservesObjectsAndCustomDir`：
     - 预置权限 `0600` 的 `${PI_CODING_AGENT_DIR}/settings.json` 含 `"packages": ["npm:pi-mcp-adapter", {"source": "npm:pi-shannon-statusline", "skills": []}]` 及自定义顶层键；
     - 创建相对路径目录 `./my-custom-checkout`（含 `"name": "agent-hud"` + `pi.extensions` 的 `package.json`）；
     - 连续执行两次 `Wire("pi", ...)` 传相对路径，断言写入绝对路径且幂等仅 1 条、原字符串与对象包逐字节保留、文件权限 `0600`；
     - 删除 `./my-custom-checkout` 后再执行无参 `Unwire("pi")`，断言依托 `pi-wire.json` 记录仍准确移除该条目且保留其余包与配置键。
  2. `internal/adapter/inbound/cli/pi_wire_doctor_preview_test.go`：
     - `TestCLIPreviewHostPiWidthBudget`：运行 `preview --host pi --width 80`，断言退出码 `0`、每行可见宽 `<= 80` 且含 Pi 模型与上下文输出。
     - `TestCLIDoctorAllHostsSmokeAndReadOnlyDaemonProbe`：无 Daemon 运行时执行 `doctor --host all --json`，断言 `hosts` 含 `claude`/`agy`/`pi`、`smokeRenderOk == true`、`daemon.running == false`、退出码 `0` 且未在磁盘创建 Socket 或拉起 Daemon；另测试运行中 Daemon 时 `daemon.running == true` 且返回正确 `pid`/`version`，以及僵尸 Socket 时 `daemon.staleSocket == true` 仍保持非阻断告警退出码 `0`。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v -run 'TestPiSettingsWireUnwirePreservesObjectsAndCustomDir' ./internal/adapter/outbound/storage/settings && CGO_ENABLED=0 go test -race -v -run 'TestCLIPreviewHostPiWidthBudget|TestCLIDoctorAllHostsSmokeAndReadOnlyDaemonProbe' ./internal/adapter/inbound/cli`
  预期：因不支持 `host=pi`、`packages` 未实现、`doctor` 未含 `pi` 与 `daemon` 而断言失败。

- [x] **步骤 3：最小实现**

  1. 在 `internal/port` 添加 `DaemonCheck`、`DaemonProber` 与 `WireOptions`（保留既有 `Wire`/`Unwire` 签名兼容 `#1` 测试，新增 `WireWithOptions` 或在 `JSONSettingsStore` 增加可选 `WirePi` 内部派发，并让 `WireService` 支持 `WireWithOptions(ctx, host, opts)`）。
  2. 实现 `storage/settings/pi_settings.go`（`[]json.RawMessage` 保留原对象、`filepath.Abs` 绝对化、三层 `agent-hud` 识别、`${DataDir}/backups/pi-wire.json`、`0600`/软链原子写）。
  3. 更新 `app/wire_service.go`、`app/preview_service.go`、`app/doctor_service.go`（`all` 逐宿主冒烟、只读 `DaemonProber`）与 `cli/root.go`（`--package-dir`、文本与 JSON 诊断输出）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v -run 'TestPiSettingsWireUnwirePreservesObjectsAndCustomDir' ./internal/adapter/outbound/storage/settings && CGO_ENABLED=0 go test -race -v -run 'TestCLIPreviewHostPiWidthBudget|TestCLIDoctorAllHostsSmokeAndReadOnlyDaemonProbe' ./internal/adapter/inbound/cli && CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./... && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agent-hud`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T04): add pi wire/unwire packages management, pi preview, and read-only daemon doctor"`

红转绿记录：
- `TestPiSettingsWireUnwirePreservesObjectsAndCustomDir` | 红：`unsupported host "pi"` | 绿：`feat(T04)` 通过
- `TestCLIPreviewHostPiWidthBudget` | 红：`preview --host pi` 退出码 `2` | 绿：`feat(T04)` 通过
- `TestCLIDoctorAllHostsSmokeAndReadOnlyDaemonProbe` | 红：`doctor` 仅返回 `claude`/`agy` 且缺少 `daemon` | 绿：`feat(T04)` 通过（含 `arch_test`、`go vet` 与 Windows 交叉编译）

---

### 任务 5：Pi 原生包清单、零依赖 TS 进程内薄桥接、跨语言联调与 `/hud` Skill 更新

**交付与验证**：完成根目录 `package.json` Pi 原生包配置、零外部依赖 `adapters/pi/` 薄 TS 扩展（默认 `setFooter` 替换原生底栏 + `/agent-hud` 槽位切换与 `off` 立即断连 + 严禁订阅 `mcp_servers_change` + 同步 `render(width)` 零阻塞且 `truncateToWidth` 强制限宽 + 白名单响应头过滤与切模型清缓存 + 离线降级与受控退避重连）、真实 Go `agent-hud daemon` 跨语言 IPC（含超长 `>100B` `XDG_CACHE_HOME` 一致短路径）端到端测试及 `skills/hud/SKILL.md` 更新；覆盖 spec ADDED Requirements 中全部 Pi TS 端、原生包清单及跨语言互通 Scenario。

**文件**：

- 修改：`package.json`（添加 `pi` manifest、`pi-package` keyword、`files` 含 `adapters`、可选双生态 `peerDependencies` + `peerDependenciesMeta`、保持 `dependencies` 为空）
- 创建：`adapters/pi/binary.ts`
- 创建：`adapters/pi/state.ts`
- 创建：`adapters/pi/client.ts`
- 创建：`adapters/pi/index.ts`
- 修改：`skills/hud/SKILL.md`（补充 Pi 安装、绑定、诊断与 `/agent-hud` 槽位命令说明）
- 测试：`adapters/pi/__tests__/state_and_manifest.test.ts`、`adapters/pi/__tests__/extension_ui.test.ts`、`adapters/pi/__tests__/daemon_ipc_e2e.test.ts`

**接口**：

- 消费：Go `agent-hud daemon` NDJSON 协议（`hello`/`render`/`ping`）、`paths.RuntimeSocketPath` 端点公式、`@mariozechner/pi-tui` `truncateToWidth`
- 产出：
  - `adapters/pi/index.ts`（`export default function agentHudPiExtension(pi)` 与可注入依赖工厂 `createAgentHudExtension(deps?)` 供测试）
  - `adapters/pi/client.ts`（`resolveSocketPath(env, platform, uid)`、`DaemonClient`）
  - `adapters/pi/state.ts`（`PiSessionState`、`filterRateLimitHeaders`）
  - `adapters/pi/binary.ts`（`resolveAgentHudBinary(env, pkgRoot)`）
  - `package.json` Pi 包清单

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `adapters/pi/__tests__/state_and_manifest.test.ts`：
     - `TS 响应头白名单过滤严禁敏感头进入 IPC 且切模型立即清缓存`：输入含 `authorization`/`set-cookie`/`x-api-key` + `anthropic-ratelimit-unified-5h-utilization: "0.75"` 的 `after_provider_response`，断言负载仅含白名单头；随后调用 `onModelSelect` 切至 `openai/gpt-5`，断言缓存立刻清空。
     - `校验 Pi 包清单零宿主运行依赖告警`：读取仓库根 `package.json`，断言无 `dependencies`、`peerDependencies` 与 `peerDependenciesMeta` 覆盖 `@earendil-works/pi-*` 与 `@mariozechner/pi-*`、`keywords` 含 `"pi-package"`、`files` 含 `"adapters"`、`pi.extensions` 为 `["./adapters/pi/index.ts"]`、`pi.skills` 为 `["./skills"]`。
  2. `adapters/pi/__tests__/extension_ui.test.ts`：
     - `骤窄缩放下同步渲染永不溢出 width 且透传第三方 setStatus`：模拟缓存 `120` 列多行含中文与 ANSI 的输出 + 第三方 `setStatus` 文本，连续同步调用 `component.render(40)`、`render(10)`、`render(1)`（使用真实 Pi `pi-tui` `visibleWidth`/`truncateToWidth` 或等价字宽断言），断言零阻塞立即返回且每行 `visibleWidth(line) <= width`，且宽度变化异步调度后调用 `tui.requestRender()`。
     - `/agent-hud 槽位切换、off 立即断连与非 TUI 模式静默跳过`：验证 `below`/`above`/`off`/`footer` 对应调用 `setWidget`/`setFooter`、`off` 立刻触发 `client.disconnect()`、非 TUI `mode="print"` 零 UI 调用且零 Daemon 拉起、全流程绝不注册 `mcp_servers_change` 监听器。
     - `二进制缺失或 Daemon 异常断开时优雅离线降级与受控重连`：验证无二进制时同步返回限宽离线提示且不抛错、不联网；模拟 Daemon 断连后按退避重连且不 fork 风暴。
  3. `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`：
     - `超长 POSIX 路径下 Go 与 TypeScript 计算出一致短路径并跨语言互通`：临时编译真实 Go `agent-hud` 二进制，设置长度 `> 100` 字节的 `XDG_CACHE_HOME` 且清空 `XDG_RUNTIME_DIR`，不传 `--socket` 通过 `DaemonClient` 自动拉起 Go `agent-hud daemon`、完成 `hello` + `render` 拿到非空消毒 ANSI 行，随后 `disconnect()` 并验证 Daemon 在 `--idle-timeout` 后干净退场且 Socket 文件被删除。

- [x] **步骤 2：确认有效红**

  运行：`node --test adapters/pi/__tests__/state_and_manifest.test.ts adapters/pi/__tests__/extension_ui.test.ts adapters/pi/__tests__/daemon_ipc_e2e.test.ts`
  预期：测试因目标实现缺失或断言未满足而失败。

- [x] **步骤 3：最小实现**

  1. 更新根目录 `package.json` 声明 Pi 包清单与双生态可选 `peerDependencies`。
  2. 实现 `adapters/pi/binary.ts`（`AGENT_HUD_BIN` -> `@agent-hud/<platform>-<arch>` -> 稳定数据目录 -> `PATH`，零网络）。
  3. 实现 `adapters/pi/state.ts`（纯内存事件态、吞吐率、有界工具队列、白名单响应头过滤、`model_select` 清缓存、只读 `getMcpServers` 提取）。
  4. 实现 `adapters/pi/client.ts`（与 Go 逐字节一致的 `resolveSocketPath`、`node:net` NDJSON 客户端、detached `.unref()` 拉起 + 退避防风暴、单连接 latest-wins 合并、`disconnect()`）。
  5. 实现 `adapters/pi/index.ts`（`setFooter` 默认 + `/agent-hud` 命令 + `truncateToWidth(line, width, "")` 逐行强制限宽 + 第三方 `setStatus` 单行清洗截断透传 + 非 TUI 跳过 + 严禁订阅 `mcp_servers_change`）。
  6. 更新 `skills/hud/SKILL.md` 补充 Pi 安装、`wire`/`unwire --host pi`、`doctor --host pi`、`daemon` 与 `/agent-hud` 指引。

- [x] **步骤 4：确认绿并跑快检**

  运行：`node --test adapters/pi/__tests__/state_and_manifest.test.ts adapters/pi/__tests__/extension_ui.test.ts adapters/pi/__tests__/daemon_ipc_e2e.test.ts && go vet ./...`
  预期：全部 TS 单元测试与真实 Go Daemon 跨语言 IPC 集成测试通过，且无残留后台 Daemon 进程。

- [x] **步骤 5：提交**

  `git commit -m "feat(T05): add pi native package manifest, zero-dep TS bridge, cross-language IPC tests, and skill docs"`

红转绿记录：
- `TS 响应头白名单过滤严禁敏感头进入 IPC 且切模型立即清缓存` | 红：桩函数返回 `{}` | 绿：`feat(T05)` 通过
- `校验 Pi 包清单零宿主运行依赖告警` | 红：`package.json` 缺少 `pi-package` 与 `pi` 清单 | 绿：`feat(T05)` 通过
- `骤窄缩放下同步渲染永不溢出 width 且透传第三方 setStatus` | 红：桩扩展未挂载 `setFooter` | 绿：`feat(T05)` 通过
- `/agent-hud 槽位切换、off 立即断连与非 TUI 模式静默跳过` | 红：桩扩展未挂载 `setFooter` | 绿：`feat(T05)` 通过
- `二进制缺失或 Daemon 异常断开时优雅离线降级与受控重连` | 红：桩扩展未挂载 `setFooter` | 绿：`feat(T05)` 通过
- `超长 POSIX 路径下 Go 与 TypeScript 计算出一致短路径并跨语言互通` | 红：桩函数返回 `""` | 绿：`feat(T05)` 真实 Go `agent-hud daemon` 跨语言联调与空闲清理通过

## 执行记录

- **隔离工作区**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-07-03-daemon-and-pi-adapter`
- **分支**：`plan/2026-12-07-03-daemon-and-pi-adapter`（起点提交：`5f0c9e8`）
- **偏差与任务外发现**：
  - 小偏差 1（T05）：为使 `node --test` 在无 `node_modules` 的零依赖环境下直接运行，将扩展核心逻辑抽至 `adapters/pi/extension.ts`，`adapters/pi/index.ts` 保留极薄入口静态导入 `@mariozechner/pi-tui` 的 `truncateToWidth` 并传入核心工厂；`package.json` 增补 `"type": "module"` 消除 Node ESM 重复解析告警。
  - 小偏差 2（T05 跨语言联调发现）：在 `internal/adapter/inbound/daemon/server.go` 为每次 `render` 请求的独立 `effEnv` 覆盖 `effEnv["PWD"] = req.CWD`，确保多窗口不同工作区请求在省略 `payload.cwd` 时不会回退到 Daemon 启动目录；并将 TS 连接退避扩至 ~1.5s 且支持 `disconnect()` 立即取消等待，兼容 macOS/Windows 冷启动二进制首次校验延迟。
- **独立双审查修复记录**：
  - 修复高危 #1：`extension.ts` `ensureClient()` 不再调用 `reconnect()` 掐断健康长连接，拆出 `DaemonClient.resume()`，`/agent-hud reload` 重置 `client` 与 `binaryResolved`。
  - 修复高危 #2：`extension.ts` 以 `binaryResolved` 避免缺失二进制时同步 `render(width)` 重复扫盘/`$PATH`。
  - 修复高危 #3：`client.ts` 在 `tryConnectOnce`/`performHello` 后复检 `this.closed` 消除断连孤儿 Socket 竞态，并为 `sleepAbortable` 补 `unref()`。
  - 修复中危 #1：`transport_unix.go` 仅在 `errors.Is(dialErr, syscall.ECONNREFUSED)` 时判定僵尸 Socket；`daemon.Probe` 直接返回 `port.DaemonCheck` 并对超长响应报错。
  - 修复中危 #2：`ledger.go` 统一 `persistUnlocked` 避免写失败推进节流窗，新增 `overflowSeen` 水位表杜绝超 512 会话重复累计计费。
  - 修复中危 #3：`pi_settings.go` 仅在最后一个 `/` 后剥离 `@ref`/`#ref`（修复 `ssh://git@...`），并在本地路径识别前做 `expandTildePath`。
  - 修复中危 #4 与低危项：补齐 `payload_too_large`/`unsupported_protocol`/CLI `wire`/`unwire --host pi`/`VersionMismatch`/真实 `SIGKILL` 恢复/Web `Headers`/精确 `toolCallId`/`agentWorking` 恢复测试与修复。
- **Requirement 对账**：Spec 共 7 条 Requirement（5 条 ADDED + 2 条 MODIFIED）与 14 个 Scenario 均已实现并有定向 TDD 测试覆盖。
- **全量回归（2026-12-07）**：`CGO_ENABLED=0 go test -race -count=1 ./...`（`85 passed in 25 packages`）+ `node --test adapters/pi/__tests__/*.test.ts`（`9 passed, 0 failed`）全部通过。
- **验收结果（2026-12-07）**：见 `.spec-dev/2026-12-07-03-daemon-and-pi-adapter/acceptance/acceptance-report.md`——A1（6 平台静态构建 + 双端插件校验）、A2（真实二进制 CLI/Wire/Doctor/Daemon 冒烟）、A3（本机 Pi `1.8.0` 真实 `DefaultResourceLoader` + `visibleWidth` 不变量 + 默认 15s 关窗即净）全部 `pass`；Windows Named Pipe 真机运行时因本机为 macOS 标为 `unverified`。
