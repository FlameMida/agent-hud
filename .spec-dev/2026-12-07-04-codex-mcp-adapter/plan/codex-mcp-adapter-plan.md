# codex-mcp-adapter 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：为 `agent-hud` Go 单二进制内核实现 Codex CLI 原生适配——包括 `codex` 状态归一化器与跨端配额/费用共享、版本门控 `UiTreeEmitter`（严格满足 Codex 四项硬上限与主题语义色/覆写透传）、内置零外部 SDK 的 `agent-hud mcp` stdio JSON-RPC 服务、保注释手术式 `~/.codex/config.toml` 绑定/解绑、`doctor`/`preview`/`render` 四宿主扩展以及 `.codex-plugin` 多宿主零冲突插件清单。

**Spec**：`.spec-dev/2026-12-07-04-codex-mcp-adapter/spec/codex-mcp-adapter-design.md`（及 `.spec-dev/adr/0005-codex-mcp-uitree-and-surgical-toml.md`）

**非目标与全局约束**：
- 非目标：不实现 Codex 侧边栏（sidebar entrypoint）、不托管远程 OAuth/HTTPS MCP、不读取 Codex 未公开私有 SQLite 数据库、不破坏 `#1`/`#2` 既有宿主契约、不包含 `#4 tui-configurator`。
- 硬约束：
  1. `CGO_ENABLED=0` 静态构建，`internal/arch_test.go`（零 `init()`、`domain` 零 IO、`port`/`app` 单向依赖）始终通过；
  2. `UiTree` 硬上限：`JSON <= 65536B`、非空节点 `<= 256`、深度 `<= 16`（根为 `0`）、叶子 UTF-8 `<= 16384B`、`link.href` 仅 `http://`/`https://` 且 `<= 8192B`；
  3. 多行 `col` 严格门控正式 semver `>= 0.174.0`（排除 `0.174.0-*` 预发布版与空/未知版本）；
  4. `agent-hud mcp` 严禁向 `stdout` 写任何非 JSON-RPC 字节；`resources/read` 单次渲染预算 `<= 550ms`（非阻塞采集超时保护，不向有效 URI 返回 JSON-RPC error）；退出前 `Flush` 账本；
  5. `wire`/`unwire --host codex` 使用 `github.com/BurntSushi/toml` 做前后解析校验配合词法感知手术编辑，100% 保留手写注释与权限，遇第三方 `status_line_provider` 未传 `--replace` 返回退出码 `3`；
  6. 仓库根目录严禁创建 `.mcp.json`（使用 `.mcp.codex.json` 防止 Claude Code / Agy 误加载）。

**架构与关键取舍**：复用 `#1`/`#2` 六边形架构与 `LayoutIR` 管线，在 `domain/layout` 新增 `LayoutIR.HostVersion` 与零 IO `SanitizeText` 供 `ansi`/`uitree` 共用；入站新增纯标准库 `adapter/inbound/mcp`；出站新增 `host/codex`、`emitter/uitree` 与 `settings/codex_settings.go`。详见 Spec「关键决策」与 `ADR-0005`。

**界面定稿**：无（沿用 `#1` 视觉体系，Codex 端由 `UiTreeEmitter` 输出结构化 JSON 供 Codex 原生 TUI 渲染）。

**测试命令**：
- 单个测试：`CGO_ENABLED=0 go test -race -v -run '<TestPattern>' <pkg>`
- 快检：`CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./... && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agent-hud`
- 受影响范围：本计划新增或修改的测试文件，加上直接引用 `domain/hud`、`domain/layout`、`app`、`settings`、`cli` 的测试包
- 全量：`CGO_ENABLED=0 go test -race -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 Codex 归一化器、共享消毒器与跨端配额/费用 | — | `port.HostNormalizer`、`hud.CanonicalProvider`、`app.RenderService` | `layout.SanitizeText`、`layout.LayoutIR.HostVersion`、`codex.NewNormalizer()`、`CanonicalProvider("codex", ...)` |
| T02 版本门控 UiTreeEmitter、四上限裁剪与 render/preview 接入 | T01 | `layout.LayoutIR.HostVersion`、`layout.SanitizeText`、`port.TargetEmitter` | `uitree.NewEmitter()`、`uitree.SupportsCol(v)`、`RenderService.SetNamedEmitter`、`PreviewService.SetNamedEmitter`、`render/preview --format` |
| T03 内置零外部 SDK `agent-hud mcp` stdio 服务与防断连超时 | T02 | `port.RenderUseCase`、`port.LedgerStore`、`uitree` 格式渲染 | `mcp.NewServer(...)`、`agent-hud mcp` 子命令、`RenderService` 非阻塞采集超时 |
| T04 Codex `config.toml` 保注释手术绑定/解绑与四宿主 `doctor` | T02 | `port.HostSettingsStore`、`port.ErrForeignStatusLine`、`uitree` 冒烟渲染 | `settings` `codex` `Wire/Unwire/Inspect`、`wire/unwire/doctor --host codex`、`doctor --host all`（4 宿主） |
| T05 Codex 原生插件清单、多宿主共存校验与 `/hud` Skill 文档 | T03, T04 | `agent-hud mcp`、`wire --host codex` | `.codex-plugin/plugin.json`、`.mcp.codex.json`、`.agents/plugins/marketplace.json`、`package.json` `files`、`skills/hud/SKILL.md` |

---

### 任务 1：Codex 状态归一化器、共享消毒器与跨端配额/费用共享

**交付与验证**：打通首条端到端 `codex` 归一化与跨端共享路径——完成 `layout.SanitizeText` 与 `LayoutIR.HostVersion`、`hud.CanonicalProvider` 的 `codex` 分支、`codex.Normalizer` 及 CLI 宿主注册；覆盖 Spec ADDED Requirement「Codex 状态快照归一化与跨端配额/费用共享」的 2 个 Scenario。

**文件**：
- 创建：`internal/domain/layout/sanitize.go`
- 修改：`internal/adapter/outbound/emitter/ansi/sanitizer.go`（委托 `layout.SanitizeText` 保留导出签名）
- 修改：`internal/domain/layout/ir.go`（`LayoutIR` 新增 `HostVersion string`）
- 修改：`internal/domain/layout/builder.go`（`Build` 填充 `HostVersion`）
- 修改：`internal/domain/hud/provider.go`（`CanonicalProvider` 支持 `"codex"` 默认 `"openai"` 且原样保留显式提供方）
- 创建：`internal/adapter/outbound/host/codex/normalizer.go`
- 修改：`internal/adapter/inbound/cli/root.go`（在 `NewDefaultRunner` 注册 `"codex": codex.NewNormalizer()`）
- 测试：`internal/domain/hud/provider_test.go`、`internal/adapter/outbound/host/codex/normalizer_test.go`、`internal/app/codex_quota_and_ledger_test.go`

**接口**：
- 消费：`port.HostNormalizer`、`hud.CanonicalState`、`port.QuotaSnapshotStore`、`port.LedgerStore`
- 产出：
  - `layout.SanitizeText(s string) string`
  - `layout.LayoutIR.HostVersion string`
  - `codex.NewNormalizer() *codex.Normalizer`（实现 `port.HostNormalizer`）
  - `hud.CanonicalProvider("codex", explicitProvider, modelID) string`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/domain/hud/provider_test.go`：追加断言 `CanonicalProvider("codex", "openai", "gpt-5.4") == "openai"`、`CanonicalProvider("codex", "", "gpt-5.4") == "openai"`、`CanonicalProvider("codex", "openrouter", "openai/gpt-5") == "openrouter"`。
  2. `internal/adapter/outbound/host/codex/normalizer_test.go`：
     - `TestCodexFullSnapshotNormalization`：验证 `agent.state` 四种映射（含 `thinking -> working + ActiveThinking`、`waiting -> confirm`）、`model`（`display_name`/`id`/`provider`/`reasoning_level`/`service_tier=fast`）、`workspace`、`app.cli_version -> HostVersion`、`usage.{context,total,cost}`（含 `CacheRatio`）、`permissions`（`managed+restricted -> SandboxOn=true`、`unrestricted/disabled -> false`）、`account.rate_limits`（5h/7d 标签与剩余重置时长）与 `DetectWidth`（`COLUMNS` 优先，缺省 `120`）。
     - `TestCodexMissingOptionalFieldsAndMalformedJSON`：验证缺失 `total`/`cost`/`rate_limits` 与损坏截断 JSON 安全降级且无 panic。
  3. `internal/app/codex_quota_and_ledger_test.go`：
     - `TestCodexFullSnapshotAndFiveMinuteProviderQuotaSharing`：用 `RenderService` 渲染含 `rate_limits` 与 `cost` 的 `codex` 快照后，在同一缓存目录渲染缺配额的 `pi`（`provider="openai"`）请求，断言 `codex:thr-1` 记入日费用且 Pi 命中 `provider-openai` 42%/18% 新鲜配额；另测试 `codex` + `provider="openrouter"` 绝不回退读取 `provider-openai`。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/domain/hud ./internal/adapter/outbound/host/codex ./internal/app -run 'TestCanonicalProvider|TestCodex'`
  预期：`provider_test` 对 `codex` 默认 `"openai"` 失败，且 `codex` 包与跨端共享断言失败。

- [x] **步骤 3：最小实现**

  1. 抽取零 IO `layout.SanitizeText` 并让 `ansi.SanitizeText` 委托调用；在 `LayoutIR` 增补 `HostVersion` 并在 `Builder.Build` 从 `state.Session.HostVersion` 赋值。
  2. 更新 `hud.CanonicalProvider` 处理 `hostID == "codex"`（显式 `explicitProvider` 非空则原样归一化，否则返回 `"openai"`）。
  3. 实现 `internal/adapter/outbound/host/codex/normalizer.go`（可注入 `nowFn` 便于确定性测试重置时间），并在 `cli/root.go` `NewDefaultRunner` 注册 `"codex"`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/domain/hud ./internal/adapter/outbound/host/codex ./internal/app ./internal/adapter/outbound/emitter/ansi -run 'TestCanonicalProvider|TestCodex|TestSanitize' && CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./... && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agent-hud`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T01): add codex host normalizer, shared text sanitizer, and provider quota scope"`

红转绿记录：
- `TestCanonicalProviderMapping/codex_empty_explicit_provider_defaults_to_openai` | 红：返回 `""` 而非 `"openai"` | 绿：`feat(T01)` 通过
- `TestCodexFullSnapshotNormalization` | 红：桩返回 `0`/空状态 | 绿：`feat(T01)` 通过
- `TestCodexMissingOptionalFieldsAndMalformedJSON` | 红：桩未归一化字段 | 绿：`feat(T01)` 通过
- `TestCodexFullSnapshotAndFiveMinuteProviderQuotaSharing` | 红：输出缺 `GPT-5.4`/配额 | 绿：`feat(T01)` 通过（含 `arch_test`/`go vet`/Windows 交叉编译）

---

### 任务 2：版本门控 `UiTreeEmitter`、四项硬上限裁剪与 `render`/`preview` 接入

**交付与验证**：实现符合 Codex `statusline.d.ts` 与 `0.174.0` 运行时契约的 `uitree.Emitter`（版本门控 `col`/`row`、主题自适应配色 + 显式覆写转换、`http(s)` 链接守卫、相邻同样式合并、`Notice` 警告行、四项硬上限确定性裁剪），扩展 `RenderService`/`PreviewService` 命名发射器与 `render`/`preview` `--format ansi|uitree`；覆盖 Spec ADDED Requirement「LayoutIR 到 Codex UiTree 发射与四项硬上限保障」的 3 个 Scenario 与 MODIFIED Requirement 中 `render`/`preview` Scenario。

**文件**：
- 创建：`internal/adapter/outbound/emitter/uitree/color.go`（默认槽位语义色映射 + 显式覆盖 ANSI/xterm256/`bright_*`/`#RRGGBB` 转换）
- 创建：`internal/adapter/outbound/emitter/uitree/limits.go`（`SupportsCol`、`ValidateLimits`、`EnforceLimits` 四项硬上限统计与确定性裁剪）
- 创建：`internal/adapter/outbound/emitter/uitree/emitter.go`（实现 `port.TargetEmitter`）
- 修改：`internal/port/inbound.go`（`RenderRequest` 与 `PreviewRequest` 新增 `Format string`）
- 修改：`internal/app/render_service.go`（`SetNamedEmitter(format string, e port.TargetEmitter)`、默认格式解析：`codex -> uitree` 其余 `ansi`）
- 修改：`internal/app/preview_service.go`（支持 `host="codex"` 及 `HostVersion="0.174.0"` 样例状态、`SetNamedEmitter`、`Format` 校验）
- 修改：`internal/adapter/inbound/cli/root.go`（注入 `uitree.NewEmitter()`，为 `render`/`preview` 添加 `--format` 参数）
- 测试：`internal/adapter/outbound/emitter/uitree/emitter_test.go`、`internal/adapter/inbound/cli/codex_render_preview_test.go`

**接口**：
- 消费：`layout.LayoutIR`（含 `HostVersion`/`Notice`）、`layout.SanitizeText`、`port.TargetEmitter`
- 产出：
  - `uitree.NewEmitter() *uitree.Emitter`（实现 `port.TargetEmitter`）
  - `uitree.SupportsCol(version string) bool`
  - `uitree.MeasureTree(rawJSON []byte) (TreeStats, error)`（校验/统计 JSON 字节、非空节点数、最大深度、叶子 UTF-8 字节）
  - `RenderService.SetNamedEmitter(format string, e port.TargetEmitter)` / `PreviewService.SetNamedEmitter(format string, e port.TargetEmitter)`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/adapter/outbound/emitter/uitree/emitter_test.go`：
     - `TestUiTreeVersionGatedColAndLegacyWrapFallback`：2 行（首行含 `Left`+`Right`）+ `Notice`，分别用 `"0.174.0"`、`"0.174.0-alpha.1"`、`"0.173.9"`、`""` 断言仅 `"0.174.0"` 输出根 `col(gap=0)`，其余输出根 `row(wrap="wrap")` 且树中不含 `col`，且均含 `Notice` 警告文本与首行 `justify=="between"`。
     - `TestUiTreeThemeAdaptiveAndExplicitColorOverrides`：分别用 `DefaultTheme()` 与覆写 `model="#FF5500"`、`ok="bright_green"`、`muted="245"` 断言默认色输出 `status-model`/`status-path`/`status-branch`/`status-metadata`，覆写色输出 `#FF5500` 及合法 `#RRGGBB`（不含非法颜色）。
     - `TestUiTreeLinkGuardSanitizationAndHardLimits`：输入含 `file:///repo`、`https://example.com/pr/1`、`\x1b[2J\u202e` 与 > 30 KiB / > 300 段超长文本，断言 `file://` 降级 `text`、`https://` 保留 `link`、零控制序列/BiDi 泄露，且 `MeasureTree` 满足 `JSONBytes <= 65536`、`NonNullNodes <= 256`、`MaxDepth <= 16`、`LeafUTF8Bytes <= 16384`。
  2. `internal/adapter/inbound/cli/codex_render_preview_test.go`：
     - `TestCLIRenderAndPreviewHostCodexFormats`：测试 `render --host codex`、`render --host codex --format ansi`、`render --host codex --format bad`（均退出 `0`）与 `preview --host codex --width 120`、`preview --host codex --format uitree`（含 `col` 根）、`preview --host codex --format bad`（退出 `2`）。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/outbound/emitter/uitree ./internal/adapter/inbound/cli -run 'TestUiTree|TestCLIRenderAndPreviewHostCodexFormats'`
  预期：`uitree` 桩返回空 / CLI 拒绝 `codex` 或缺少 `--format` 导致断言失败。

- [x] **步骤 3：最小实现**

  1. 实现 `uitree/color.go`、`uitree/limits.go`、`uitree/emitter.go`（合并相邻同样式 `Span`、处理 `Notice`、`http(s)` 校验 `<= 8192B`、确定性四项硬上限裁剪）。
  2. 在 `port/inbound.go` 为 `RenderRequest`/`PreviewRequest` 加 `Format`；更新 `RenderService` 与 `PreviewService` 支持命名发射器与 `codex` 样例状态（`HostVersion="0.174.0"`）；在 `cli/root.go` 注入 `uitree.NewEmitter()` 与 `--format`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/outbound/emitter/uitree ./internal/adapter/inbound/cli -run 'TestUiTree|TestCLIRenderAndPreviewHostCodexFormats' && CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./... && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agent-hud`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T02): add version-gated UiTreeEmitter, hard-limit guard, and codex render/preview formats"`

红转绿记录：
- `TestUiTreeVersionGatedColAndLegacyWrapFallback` | 红：桩返回 `null` | 绿：`feat(T02)` 通过
- `TestUiTreeThemeAdaptiveAndExplicitColorOverrides` | 红：桩返回 `null` | 绿：`feat(T02)` 通过（测 `Git="bright_green"` 偏离默认值转 `#55FF55`）
- `TestUiTreeLinkGuardSanitizationAndHardLimits` | 红：桩返回 `null` | 绿：`feat(T02)` 通过
- `TestCLIRenderAndPreviewHostCodexFormats` | 红：`render --host codex` 输出 ANSI 非 JSON | 绿：`feat(T02)` 通过（含 `arch_test`/`go vet`/Windows 交叉编译）

---

### 任务 3：内置零外部 SDK `agent-hud mcp` stdio 服务与亚秒防断连超时

**交付与验证**：实现标准库纯 Go stdio NDJSON JSON-RPC 2.0 服务端 `internal/adapter/inbound/mcp`、`RenderService` 非阻塞采集超时保护以及 `agent-hud mcp` CLI 子命令；覆盖 Spec ADDED Requirement「内置 MCP stdio 服务与一秒超时防断连」的 2 个 Scenario。

**文件**：
- 修改：`internal/app/render_service.go`（确保 `colCtx.Done()` 到达时即便单采集器忽略上下文阻塞也能及时以已完成子集返回，不拖慢 `resources/read`）
- 创建：`internal/adapter/inbound/mcp/protocol.go`（JSON-RPC 2.0 请求/响应/错误码常量与 MCP 状态栏工具/资源描述符常量）
- 创建：`internal/adapter/inbound/mcp/server.go`（`Server`：4 MiB 行读缓冲、写互斥锁、7 个方法分发、通知忽略、`550ms` 超时 + 每线程隔离 `effEnv["PWD"]`、降级 `null` 永不对有效 URI 返回 JSON-RPC error、EOF/ctx 取消时 `Flush`）
- 修改：`internal/adapter/inbound/cli/root.go`（新增 `mcp` 子命令与信号处理）
- 测试：`internal/adapter/inbound/mcp/server_test.go`、`internal/adapter/inbound/cli/mcp_cli_test.go`

**接口**：
- 消费：`port.RenderUseCase`、`port.LedgerStore`、`uitree` 格式渲染
- 产出：
  - `mcp.NewServer(opts mcp.Options) *mcp.Server`
  - `(*mcp.Server).Serve(ctx context.Context, r io.Reader, w io.Writer) error`
  - CLI：`agent-hud mcp`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/adapter/inbound/mcp/server_test.go`：
     - `TestMCPHandshakeSingleToolDiscoveryAndMultiThreadRender`：用两个不同临时目录/Git 仓库 `cwdA`/`cwdB` 依次写入 `initialize`、`notifications/initialized`（验证无回包）、`ping`、`tools/list`（仅 1 个空参工具 `statusline` 含 `ui://agent-hud/footer`）、`tools/call`、`resources/list`、`resources/templates/list` 与携带 `cwdA`/`cwdB` 的两次 `resources/read`，断言 stdout 逐行合法 JSON-RPC 且两次渲染分别反映对应工作区。
     - `TestMCPSlowCollectorSubSecondDegradeMalformedMetaAndFlushOnEOF`：注入忽略 `ctx.Done()` 阻塞 `2s` 的慢采集器与计数 `Flush` 的 `LedgerStore`，依次发送合法 `resources/read`（断言 `< 800ms` 返回有效 JSON `UiTree` 且无 JSON-RPC error）、非对象 `_meta` 的 `resources/read`（断言返回合法降级 JSON 且无 error）、未知 URI 的 `resources/read`（断言 `-32602`）、未知方法（`-32601`）与非法 JSON（`-32700`），关闭 stdin 后断言返回 `nil` 且 `FlushCount >= 1`。
  2. `internal/adapter/inbound/cli/mcp_cli_test.go`：
     - `TestCLIMCPSubcommandSmokeAndBadArgs`：测试 `cli.Run` 调用 `mcp`（传入 `initialize` + `tools/list` + `resources/read` 后 EOF 返回 `0`，stdout 纯净）与 `mcp --unknown` 返回 `2`。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/mcp ./internal/adapter/inbound/cli -run 'TestMCP|TestCLIMCP'`
  预期：`mcp` 服务桩未响应与 `unknown command: mcp` 导致测试失败。

- [x] **步骤 3：最小实现**

  1. 加固 `app/render_service.go` 的并行采集收尾：每个采集器完成后向带缓冲通道投递自身结果索引，主协程在 `colCtx.Done()` 时立即汇总已完成采集器结果继续排版（不再死等失控阻塞的单个采集器）。
  2. 实现 `internal/adapter/inbound/mcp/{protocol,server}.go`。
  3. 在 `internal/adapter/inbound/cli/root.go` 接入 `mcp` 子命令（监听 `SIGINT`/`SIGTERM`，不向 stdout 打任何杂音）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/mcp ./internal/adapter/inbound/cli -run 'TestMCP|TestCLIMCP' && CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./... && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agent-hud`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T03): add pure-Go stdio MCP statusline server with non-blocking sub-second render guard"`

红转绿记录：
- `TestMCPHandshakeSingleToolDiscoveryAndMultiThreadRender` | 红：桩返回 0 条响应 | 绿：`feat(T03)` 通过
- `TestMCPSlowCollectorSubSecondDegradeMalformedMetaAndFlushOnEOF` | 红：桩返回 0 条响应 | 绿：`feat(T03)` 通过（2s 阻塞采集器下亚秒降级且 `-race` 零竞态）
- `TestCLIMCPSubcommandSmokeAndBadArgs` | 红：`unknown command: mcp` | 绿：`feat(T03)` 通过（含 `arch_test`/`go vet`/Windows 交叉编译）

---

### 任务 4：Codex `config.toml` 保注释手术绑定/解绑与四宿主 `doctor`

**交付与验证**：引入 `github.com/BurntSushi/toml` 实现 `${CODEX_HOME:-~/.codex}/config.toml` 的保注释手术编辑与前后解析校验（`Wire`/`Unwire`/`Inspect`），并扩展 `WireService`、`DoctorService`（4 宿主 + Codex `UiTree` 冒烟 + 特性开关/禁用诊断）与 CLI；覆盖 Spec ADDED Requirement「Codex config.toml 保注释事务绑定与解绑」的 2 个 Scenario 与 MODIFIED Requirement 中 `doctor` Scenario。

**文件**：
- 修改：`go.mod`、`go.sum`（`go get github.com/BurntSushi/toml@v1.6.0`）
- 创建：`internal/adapter/outbound/storage/settings/codex_settings.go`
- 修改：`internal/adapter/outbound/storage/settings/json_settings.go`（在 `Inspect`/`WireWithOptions`/`Unwire` 分派 `"codex"`）
- 修改：`internal/app/wire_service.go`（放行 `"codex"`）
- 修改：`internal/app/doctor_service.go`（`all` 涵盖 `claude`/`agy`/`pi`/`codex`；保留 `HostWireStatus.StatusMessage` 细分提示；`codex` 冒烟使用 `Format: "uitree"` 并校验合法 JSON）
- 修改：`internal/port/outbound.go`（`HostWireStatus` 增补可选 `StatusMessage string` 供 `codex` 细分诊断透传，不破坏既有字段）
- 修改：`internal/adapter/inbound/cli/root.go`（帮助文案含 `codex`）
- 测试：`internal/adapter/outbound/storage/settings/codex_settings_test.go`、`internal/adapter/inbound/cli/codex_wire_doctor_test.go`

**接口**：
- 消费：`port.HostSettingsStore`、`port.ErrForeignStatusLine`、`paths.AcquireFileLock`、`uitree` 冒烟渲染
- 产出：
  - `settings.JSONSettingsStore` 对 `host="codex"` 的 `Wire`/`WireWithOptions`/`Unwire`/`Inspect`
  - `doctor --host all|codex` 四宿主报告

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/adapter/outbound/storage/settings/codex_settings_test.go`：
     - `TestCodexWireUnwirePreservesCommentsProtectsForeignAndRestoresBackup`：预置 `0600` 带 `#` 注释、空行、`[profiles.work]` 与第三方 `status_line_provider = { server = "other-hud", tool = "statusline" }` 的 `config.toml`；验证首次 `Wire` 返回 `ErrForeignStatusLine` 且原文件逐字节未改；`--replace` 后注释/权限/`[profiles.work]` 完整且 `toml.Decode` 三处配置正确；`Unwire` 恢复 `other-hud` 并删 `[mcp_servers.agent-hud]`；若事后改第三方再 `Unwire` 返回 `ErrForeignStatusLine`；另测 `status_line_provider = "default"` 无冲突直接绑定。
     - `TestCodexTomlMultilineFakeHeaderQuotedTablesSubtablesAndCorruptGuard`：验证 ① 含 `"""\n[tui]\nstatus_line_provider = "fake"\n"""`、`[tui.status_line_provider]` 子表、`[mcp_servers."agent-hud"]`（含 `enabled = false`）与顶层点分键的 `config.toml`，`Inspect` 在 `enabled = false` 时判定 `Wired=false`，`Wire --replace` 后多行字符串逐字不变、子表与引号表头清理更新且二次 `toml.Decode` 全绿；② 语法损坏 TOML 拒绝写入且原文件无损。
  2. `internal/adapter/inbound/cli/codex_wire_doctor_test.go`：
     - `TestCLIDoctorAllHostsAndCodexFeatureFlagDiagnostics`：验证 `wire --host codex` / `unwire --host codex`（含第三方冲突退出码 `3`）、`doctor --host all --json` 含 4 宿主且 `smokeRenderOk == true`，以及 `features.tui_extensions_statusline = false` 或 `enabled = false` 时 `codex.wired == false` 且 `statusMessage` 明确指出原因。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli -run 'TestCodex|TestCLIDoctorAllHostsAndCodex'`
  预期：因不支持 `host="codex"` 而断言失败。

- [x] **步骤 3：最小实现**

  1. 添加依赖 `github.com/BurntSushi/toml v1.6.0`。
  2. 实现 `internal/adapter/outbound/storage/settings/codex_settings.go`（支持 `${CODEX_HOME:-~/.codex}/config.toml`、文件锁、软链/权限保留、词法扫描跳过多行/基本/字面字符串与注释、替换/删除表段与键值、`${DataDir}/backups/codex-statusline.json` 备份与恢复、写前与写后 `toml.Decode` 校验）。
  3. 更新 `port/outbound.go`（`HostWireStatus.StatusMessage`）、`json_settings.go`、`wire_service.go`、`doctor_service.go` 与 `cli/root.go`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/outbound/storage/settings ./internal/adapter/inbound/cli -run 'TestCodex|TestCLIDoctorAllHostsAndCodex' && CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./... && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agent-hud`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T04): add comment-preserving codex config.toml wire/unwire and 4-host doctor"`

红转绿记录：
- `TestCodexWireUnwirePreservesCommentsProtectsForeignAndRestoresBackup` | 红：`unsupported host "codex"` | 绿：`feat(T04)` 通过
- `TestCodexTomlMultilineFakeHeaderQuotedTablesSubtablesAndCorruptGuard` | 红：`unsupported host "codex"` | 绿：`feat(T04)` 通过
- `TestCLIDoctorAllHostsAndCodexFeatureFlagDiagnostics` | 红：`invalid host "codex"` | 绿：`feat(T04)` 通过（同时更新 `pi_wire_doctor_preview_test.go` 对齐 MODIFIED 4 宿主契约，32/32 通过）

---

### 任务 5：Codex 原生插件清单、多宿主共存校验与 `/hud` Skill 文档

**交付与验证**：落地 `.codex-plugin/plugin.json`、`.mcp.codex.json`、`.agents/plugins/marketplace.json`，更新根 `package.json` `files` 与 `skills/hud/SKILL.md`，补齐清单与共存自动化测试；覆盖 Spec ADDED Requirement「Codex 原生插件清单与多宿主零冲突共存」的 Scenario。

**文件**：
- 创建：`.codex-plugin/plugin.json`
- 创建：`.mcp.codex.json`
- 创建：`.agents/plugins/marketplace.json`
- 修改：`package.json`（`files` 增补 `.codex-plugin`、`.mcp.codex.json`、`.agents`；更新描述覆盖四宿主）
- 修改：`skills/hud/SKILL.md`（补充 Codex 插件市场安装、`wire`/`unwire --host codex`、`doctor --host codex`、`agent-hud mcp` 与 `/statusline` 选择指引）
- 测试：`internal/adapter/inbound/cli/codex_manifest_test.go`

**接口**：
- 消费：`agent-hud mcp`、`skills/hud/SKILL.md`
- 产出：`.codex-plugin/plugin.json`、`.mcp.codex.json`、`.agents/plugins/marketplace.json`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  1. `internal/adapter/inbound/cli/codex_manifest_test.go`：
     - `TestCodexPluginManifestsAndMultiHostCoexistence`：读取仓库根 `.codex-plugin/plugin.json`、`.mcp.codex.json`、`.agents/plugins/marketplace.json` 与 `package.json`，断言：
       - `.codex-plugin/plugin.json` `name == "agent-hud"`、`skills == "./skills/"`、`mcpServers == "./.mcp.codex.json"` 且指向文件均存在；
       - `.mcp.codex.json` 声明 `mcpServers["agent-hud"]` 为 `command: "agent-hud"`, `args: ["mcp"]`，且仓库根不存在 `.mcp.json`；
       - `.agents/plugins/marketplace.json` 含 `agent-hud` 市场及 `source.path == "./"` 的插件条目；
       - 根 `package.json` `files` 含 `.codex-plugin`、`.mcp.codex.json`、`.agents` 且仍零 `dependencies`；
       - `skills/hud/SKILL.md` 包含 `--host codex` 与 `/statusline` 说明。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/cli -run 'TestCodexPluginManifestsAndMultiHostCoexistence'`
  预期：因 `.codex-plugin/plugin.json` 等文件尚未创建而测试失败。

- [x] **步骤 3：最小实现**

  1. 创建 `.codex-plugin/plugin.json`、`.mcp.codex.json`、`.agents/plugins/marketplace.json`。
  2. 更新 `package.json` `files` 与 `skills/hud/SKILL.md`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/cli -run 'TestCodexPluginManifestsAndMultiHostCoexistence' && node --test adapters/pi/__tests__/state_and_manifest.test.ts && CGO_ENABLED=0 go test -race -v ./internal -run TestASTArchitectureBoundaries && go vet ./... && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/agent-hud`
  预期：全部通过。

- [x] **步骤 5：提交**

  `git commit -m "feat(T05): add codex plugin and marketplace manifests, coexistence tests, and skill docs"`

红转绿记录：
- `TestCodexPluginManifestsAndMultiHostCoexistence` | 红：缺少 `.codex-plugin/plugin.json` | 绿：`feat(T05)` 通过（含 Pi 清单校验、`arch_test`、`go vet` 与 Windows 交叉编译）

---

## 执行记录

- **隔离工作区**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-07-04-codex-mcp-adapter`
- **分支**：`plan/2026-12-07-04-codex-mcp-adapter`（起点提交：`ad43990`）
- **偏差与任务外发现**：
  - T02 测试校准：因 `DefaultTheme().Colors.OK` 本身即为 `"bright_green"`，将配色覆写单测改为覆盖 `Colors.Git = "bright_green"`（默认 `"magenta"`）以真实触发非默认槽位的 `#55FF55` 转换。
  - T04 既有测试同步：`doctor --host all` 按 Spec MODIFIED Requirement 扩至 4 宿主，同步更新 `internal/adapter/inbound/cli/pi_wire_doctor_preview_test.go` 的宿主列表断言。
- **独立双审查修复记录**：
  - 修复 TOML 高危（H1/H2/H3/M1/M2/L3）：`sectionBodyEnd` 剥离归属下一节的尾随注释块防止误删/错位；`deleteSubtable` 改为前缀递归清理嵌套子表（如 `[mcp_servers.agent-hud.env]`）；`setKey` 支持顶层同前缀点分键（`features.*`/`tui.*`）与行内表更新防止 TOML 1.0 重复建表；`scanTomlLexState` 兼容多行字符串末尾 4/5 连续引号；补齐 UTF-8 BOM 保留、TOML v1.0.0 专用转义、写前校验备份回滚、以及 `unwire` 保护无 `command` 远程 HTTP MCP server。
  - 修复 UiTree 高危/中危（H4/M3/M4/L1）：`enforceLimits` 按实际超限维度分别裁剪，`dropLastLeafOrRow` 穿透单子节点容器避免大链接树误降级为纯文本，`appendEllipsis` 定位到非 `between` 叶子行；`sanitizeCodexLinkHref` 拦截空主机名、userinfo 与空白符；`layout.SanitizeText` 过滤 `U+2028`/`U+2029`；修正 `SupportsCol` SemVer `+build-1` 与空 prerelease 边界。
  - 修复 MCP 与应用层高危/中危（H5/M1/M3/M4/M5/L2/L4/L5）：`mcp.Server.Serve` 增加 `serveDone` 防止写错误导致读协程泄漏、有效非对象 JSON 返回 `-32600`、`readBoundedLine` 传递超长帧后 EOF 状态；`RenderService` 丢弃 panic 采集器半残状态并在紧截止内预留 `120ms` 落盘余量；`PreviewService` 透传 `WithHostOverride` 主题；`DoctorService` 移除 Codex 冒烟硬编码 `"cwd":"."` 并拒绝 `"null"`；`codex.Normalizer` 补齐缺失 `used_tokens` 反推、负值守卫与 `CacheRatio.HasLimit=false`；执行 `go mod tidy` 清除 `// indirect`。
- **Requirement 对账**：Spec 共 6 条 Requirement（5 条 ADDED + 1 条 MODIFIED）与 12 个 Scenario 均已实现并通过定向 TDD 测试及双审查回归验证。
- **全量回归（2026-12-07）**：`CGO_ENABLED=0 go test -race -count=1 ./...`（`105 passed in 28 packages`）+ `node --test adapters/pi/__tests__/*.test.ts`（`9 passed, 0 failed`）全部通过。
- **验收结果（2026-12-07）**：见 `.spec-dev/2026-12-07-04-codex-mcp-adapter/acceptance/acceptance-report.md`——A1（6 平台静态构建 + 四端插件校验）、A2（真实二进制 `agent-hud mcp` stdio / `preview` / `wire` / `unwire` / 四宿主 `doctor`）、A3（隔离 `CODEX_HOME` 下本机 `codex-cli 0.174.0` 插件市场安装 + `wire` 叠加实测）全部 `pass`。
