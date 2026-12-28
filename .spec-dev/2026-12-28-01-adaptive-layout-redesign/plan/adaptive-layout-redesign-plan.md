# 自适应宽/窄双布局与四端统一视觉重设计 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：按 `final-hud-v8` 定稿落地材质 3 默认视觉、宽/窄/极窄三档独立内置预设（断点 `110` 列）、四宿主（Agy/Claude/Pi/Codex）× 官方订阅/第三方 API 自适应统一四锚点布局、Agy 双行共享降级右对齐配额、全链路具名 MCP、独立 `sandbox` 段、静默状态（仅待确认亮起）、默认关闭计费开关（`cost.enabled: false`）、优先级垂直预算与无 HUD TTFT 统一速率格式。

**Spec**：`.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/adaptive-layout-redesign-design.md`

**非目标与全局约束**：
- **非目标**：不改动 `ADR-0011` 单次宽度扣减、确定性边距收缩、5 级单行降级、10 色槽、零盘零锁 `RenderFallback` 与路径合法尾随空格语义；不新增第 11 颜色槽；不改动 4 层定价公式或配额仲裁算法；不在 `agent-hud -p` 移除 TTFT；不含借鉴 `agy-hud` 的 SQLite/Protobuf 上下文增强（已登记至 `.spec-dev/roadmaps/2026-12-28-02-adaptive-layout-and-four-host-context.md` 子项目 `#2`）。
- **全局约束**：Go 1.27 `CGO_ENABLED=0` 静态单二进制；六边形单向依赖 `cmd -> adapter -> app -> port -> domain`（`TestASTArchitectureBoundaries` 必须通过，`internal/domain/...` 含 `_test.go` 严禁导入 `internal/adapter`/`internal/app`/`os`/`net`，`internal/` 零 `func init()`）；`render`/`hook` 热路径零同步网络且恒返回退出码 `0`；5 语词典（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）键集合 100% 一致；任意支持 `col` 的渲染行以 Go `uniseg` 测宽严格 `<= HostWidth`、零折行、零悬空分隔符、布局零尾随空格；Codex `UiTree` 守四项硬上限与版本门控（`<0.174.0` 走 `row(wrap)`）；严格向后兼容既有 `config.jsonc`（单显式 `layout.rows`、`hostOverrides.<host>.preset`、旧 `hideSegments: ["quota"]`、显式 `theme.separator`/`paddingLeft`、单槽 `quota` 与合并 `environment`）。

**架构与关键取舍**：
- 经七轮第三方独立审查（Codex `gpt-6.3-astra`）解耦并收口全部契约与既有测试迁移：① T01 打牢稀疏/已解析来源区分（`ProvenanceResolved`）、与原型对齐的预设能力并集（内置 `minimal` 分离 `duration` 展示与无条件 Transcript 触发）、CLI 原生 JSON Patch 布尔分类、基础槽位兼容分派、能力委托，并一次性前移全部受 `ExplicitWideRows`/新预设/双空格主题影响的 `layout`/`ansi`/`app`/`tui`/`cli`/`pi` 旧测试迁移（六主题分隔符用例固定显式同侧双段 `[model, context]` 防 T03 后失去相邻段）；② T02 收口应用层能力门控、v2 仲裁门控、`cost.enabled` 全链路、Inspect 可信校验后显式关态、分宿主存储锁内 CAS（Pi 拒绝重同步、非 Pi 有界 3 次重算 + 长驻账本前驱失配有界重载磁盘）、`ledger`/`ledger_v2` 刷盘后按实际落盘 `persistedCommitIDs` 重算连续确认前缀 + 本会话谱系防跨日错账 + 超 64 条因果连续窗口恢复、全量 render 回包统一代际守卫与独立执行的 Go/TS 红测（显式传 `sessionId`），并按真实 JSONC/Store 配置夹具迁移全仓计费旧测试；③ T03–T06 按层分治统一分隔符与静态样例前置、Agy Normalizer 精确窗口匹配与共享配额收敛、Hook（含 `AgentID`/`ActiveAgents`）/Cursor（`__hud_anon:<seq>` + `k-<12hex>` 无损关联 + `port.LockedCacheStore` 跨实例 `.lock` 互斥 + `port.ConditionalStagingCacheStore` 最终落盘复验 + 未提交 `PrepareRender` 不污染 SWR）/Pi 全持久化边界零 ID 泄露与满载错态保活、Codex `limits.go` 全 4 路径底行保护与 4/5 行精确垂直预算；④ T07 统一 Studio 稀疏编辑与双切预设入口、`ConfigService.PreviewDraft` 跨层同输入一致性，并执行完整核心套件与拆解正确的本地 CI 对齐检查。每个任务步骤 2 的多条红测命令均**独立执行不短路**，步骤 4 均运行受影响包的**无过滤完整包测试**，确保每步独立转绿。
- 关键取舍详见 Spec「关键决策」：`ActiveSegmentCapabilitiesForProfile` 严格与 `final-hud-v8/index.html` 逐预设能力一致；`hook_service`/`hook_store`/`transcript/cursor`/`Pi state` 在落盘前即阻断敏感 ID；导出函数 `layout.ApplyVerticalBudgetWithCapacity` 与 Pi `HudLineRoles` 按冻结的 4/5 行角色真值表保护底行 `mcp`/`sandbox`/`speed`。

**界面定稿**：`.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html`（来源 `final-hud-v8.html` SHA-256 `8278d758d84df5c61f2462727f1028d2ea3abb20399df1213b378a8635e9a795`，归档 SHA-256 `97a80dd37532be32c59e865c5314d802b2075ff14291c4f4a0f9dbc6323e2c70`）；界面约定摘要、组件映射表与还原要点见 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8-mapping.md`。

**测试命令**：
- 单个测试（仅用于红阶段定向确认）：`go test -v -count=1 -run <TestName> ./<pkg>`（Pi 适配器：`node --test --test-name-pattern="<pattern>" adapters/pi/__tests__/<file>.test.ts`）
- 快检：`go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
- Go/TS 核心测试套件：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`
- 本地 CI 对齐检查（对应 `.github/workflows/ci.yml`）：
  1. 格式与模块：`test -z "$(gofmt -l .)" && go mod tidy && git diff --exit-code go.mod go.sum && go vet ./...`
  2. Go/TS 核心测试套件（含 race 与 `CGO_ENABLED=0`，本地按当前 Node 版本运行，CI 固定 Node 24 与多 OS 矩阵及 `-coverprofile` step-summary）
  3. 脚本、Manifest 与 5 语 README 审计：`sh -n scripts/ensure-binary.sh && sh -n scripts/install.sh && python3 -m unittest discover -s scripts -p '*_test.py' -v && python3 scripts/bump-version.py --verify-sync` + 校验 `package.json`/`.claude-plugin/{plugin,marketplace}.json`/`.antigravity-plugin/plugin.json`/`.codex-plugin/plugin.json`/`.agents/plugins/marketplace.json` 合法 JSON 与 5 语 `README*.md` 本地图片链接存在
  4. 可选工具（若本机已安装则运行，未安装须在验收记录标明跳过原因）：`golangci-lint run`、`govulncheck ./...`、`make build-all && make checksums`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 配置来源区分、宽/窄兼容、原型对齐预设能力并集、`cost.enabled` 与基础兼容 | — | — | `Profile.{ProvenanceResolved,ExplicitWideRows,ExplicitNarrowRows,ExplicitHideSegments}`; `CostSpec.Enabled *bool`; `CostEnabled()`; `EffectivePaddingForWidth(int)`; `EffectiveMinGapForWidth(int)`; `ActiveSegmentCapabilities` & `ActiveSegmentCapabilitiesForProfile`（`minimal` 零 transcript 依赖）; `ExpandHiddenSegments`; `config_lifecycle_cmd.go` JSON Patch 布尔分类; `port.ConfigPreviewRequest.StateOverride` 与 `ConfigService.PreviewDraft` 透传; `preview_service.go` `applyDraftProfile`/`--preset` 来源保留与重置; `segments.go` 兼容分派 + `render_service.go` `collectActiveSegments` 委托; T01 受影响既有测试迁移 |
| T02 应用层能力门控、`cost.enabled` 全链路、Inspect 显式关态与分宿主 CAS / 跨域与超窗 Outbox 恢复 / 权威重同步 | T01 | `CostEnabled()`, `ActiveSegmentCapabilitiesForProfile`, 基础 `quota:primary` 分派 | `port.ConditionalCostStateStore`（`SaveIfBaselineMatches` 锁内 CAS：Pi 冲突重同步、非 Pi 有界 3 次重算）; `cache/{ledger,ledger_v2}.go`（刷盘后按实际落盘 `persistedCommitIDs` 重算连续确认前缀、长驻前驱失配有界重载磁盘、`isHistoricalOutboxSuperseded` 本会话谱系、超 64 条因果连续窗口恢复）; `RenderService` 能力驱动配额回填与严格落盘后修订发布; `CostResolver`（跨摘要单条 pending 零增量因果提交、缺 `BranchProof` fail-closed、`sameLeaf` 领先及同修订异叶回正）; `InspectService`（可信 CWD 校验后解析开关 + `port.InspectReport.CostEnabled` + TUI/`--plain` 显式关态 + 5 语键）; `daemon/server.go` `hello` 去 `CostState` + `SessionRevisionResyncNeeded`; `adapters/pi/{state,client,extension}.ts`（删 `prewarm` 坏调用、全量 render 回包统一代际校验后更新双缓存、独立非短路 Go/TS 红测）; 全仓真实 JSONC/Store 计费旧测试迁移 |
| T03 自适应状态排版核心、材质 3、静态样例前置、静默状态、独立 `sandbox` 与统一分隔符 | T01 | `ProvenanceResolved`/`Explicit*`, `CostEnabled()`, `EffectivePaddingForWidth`, `EffectiveMinGapForWidth`, `ExpandHiddenSegments` | `SegmentNode.CompactGroup`; `layout.InterSegmentSeparator`; `layoutStateFacts`（严格对齐 `final-hud-v8/index.html` 4 预设逐状态真值表）; `preview_service.go` 基础四宿主静态样例前置更新; `renderStatus`/`renderSandbox`/`renderEnvironment`/`renderCache`/`renderTokens`/`renderSpeed`/`renderCost`/`renderQuotaSlot`; 5 语紧凑 HUD 短标签; T03 受影响布局/精度/ANSI 旧测试迁移 |
| T04 Agy 精确窗口匹配、双族配额共享降级收敛、L5b 能力化、缺桶/非标准窗口与 `formatQuotaReset` | T03 | `layoutStateFacts`, `Builder.Build`, `renderQuotaSlot` | `host/agy/normalizer.go` 与 `layout/segments.go` 精确窗口标识匹配（防 `gemini-15h`/`3p-25h`/`gemini-17d` 误合并）; 共享双族配额降级单元 `quotaAlignSpec`（二次复测 `<=3` 步收敛、缺末桶零尾空自然右齐平、保留 Pi/Codex/Agy 非标准窗口）; L5b 槽位能力识别 `hasQuotaSegmentNode`; `formatQuotaReset(int64) string`（保留 `2d4h`） |
| T05 全四端具名 MCP、Hook/Cursor/Pi 防 ID 旁路、嵌入式密钥修复与 Pi 满载错态保活 | T02, T03 | `ActiveSegmentCapabilitiesForProfile`, `Builder.Build`, `layout.RedactSensitive` | `hud.MCPInfo.{UsedServers,ConfiguredServers []string}` + `CloneMCPInfo`; 修复 Go/TS 下划线内嵌密钥正则; `layout.SanitizeToolCallID` 覆盖 `hook_service`/`hook_store`（`Apply`/`LoadFresh`/`CommitMatchedInvocations` 含 `AgentID`/`ActiveAgents`）与 `activity_merge`; `port.{LockedCacheStore,ConditionalStagingCacheStore}` + `file_cache.go` 跨进程 `.lock` 文件锁 + Transcript `anchor.go`/`cursor.go`/`collector.go` + `staging_cache.go` + `swr_coordinator.go`（`__hud_anon:<seq>` + `k-<12hex>` 无损关联 + 跨实例原子读验写 + 未提交 `PrepareRender` 不污染 SWR）; 保留旧 Pi 权威 `ServerCount`; Pi 60s 有界错态保活 + 满载预留 2 槽 + 3 场景 `resetForSession`; `preview_service.go` 具名 MCP 样例; `renderMCP` 四级优先级动态派生 + `v2_render_activity_quota_test.go` 迁移 |
| T06 双发射器零漂移、Codex 全 4 路径底行保护、冻结 4/5 行垂直预算与 Pi `HudLineRoles` | T03, T04 | `LayoutIR`, `SegmentNode.CompactGroup`, `InterSegmentSeparator`, `Builder.Build` | 同步 `"  "` 与组内 `" · "` 的 `ansi.Emitter` & `uitree.Emitter`; `uitree/limits.go` 全 4 路径（`pruneExcessNodes`/`capLeafBytes`/`dropLastLeafOrRow`/`applyWidthAwareEllipsis`）非序列化 `prunePriority` 保底行与速率数值; 冻结 4/5 行 `RowNode.Role` + 导出纯领域函数 `layout.ApplyVerticalBudgetWithCapacity`; `HudLineRoles []string` 贯通 `port`/`daemon`/`adapters/pi/{client,extension}.ts` + 旧 Daemon 兼容 + 合法空帧保护 |
| T07 配置入口（CLI/TUI/Wizard/Pi）、Studio 稀疏编辑、跨层 `PreviewDraft` 一致性与全仓 CI 验收 | T01, T02, T03, T04, T05, T06 | 全部新配置、来源追踪、`StateOverride`、具名 MCP 与双发射器契约 | `tui.BuiltInModules`（含 `quota` 互斥）/ `SeparatorPresets` / `studio_layout`（合法性校验先于 `ensureEditableMatrix`）/ `studio_forms`（三态 `cost.enabled` + 两处切预设同步重置）/ `motion.go` 语义一致性 / `ConfigService.PreviewDraft` 跨路径规范化同输入一致性 / `wizard.go` / `adapters/pi/commands.ts` / 5 语词典同步 + 核心套件与本地 CI 对齐验收 |

---

### 任务 1：配置来源区分、宽/窄兼容、预设能力并集、`cost.enabled` 与基础槽位兼容

**交付与验证**：打牢配置、兼容性与可独立转绿地基 —— 引入非序列化 `ProvenanceResolved`/`ExplicitWideRows`/`ExplicitNarrowRows`/`ExplicitHideSegments` 严格区分稀疏配置与已解析 `Profile`（防旧 `layout.rows` 被内置 `Narrow.Rows` 覆盖、防 `config preview` 二次合并误标内置预设为显式行、确保 `--preset` 与 `hostOverrides.<host>.preset` 同步切换宽/窄行并重置显式标记）；落地 `ActiveSegmentCapabilities` + `ActiveSegmentCapabilitiesForProfile`（内置预设按全状态分支并集计算）与 `ExpandHiddenSegments`；落地 `cost.enabled`（默认 `false`、`isEmptyProfile`/`cleanupHostOverride` 保留显式 `false`、`ValidateAndCoerceSet`/`ValidateUnsetPath`/`ConfigService.Get`/Schema，并补齐 `config_lifecycle_cmd.go` 原生 JSON Patch 布尔分类）；更新材质 3 默认值（`barWidth=8`/`narrowBarWidth=5`、`path.style="full"`/`maxLength=32`、`breakpoint=110`、默认分隔符 `"  "`、窄屏默认边距 `1/1` 与 `EffectiveMinGapForWidth` 窄屏 `2`/宽屏 `4`）、4 套内置预设宽/窄双行，并同步在 `segments.go` 放入 10 行基础槽位兼容分派（`quota:primary` → `renderQuota(rc)`，`quota:secondary`/`sandbox` 暂返空），确保 T01 与 T02 均无断层独立转绿。对应 Spec Requirements：`独立窄屏预设布局、显式行来源追踪与自适应默认边距`、`计费默认关闭开关（cost.enabled）`、`独立 sandbox 段`（隐藏别名部分）、`默认视觉材质`（配置层）。

**文件**：
- 修改：`internal/domain/config/profile.go`（`CostSpec.Enabled *bool`, `CostEnabled()`, `ProvenanceResolved`/`ExplicitWideRows`/`ExplicitNarrowRows`/`ExplicitHideSegments`, `DefaultMetricDisplaySpec()` 8/5, `DefaultPathStyle="full"`, `DefaultPathMaxLength=32`, `NarrowBreakpoint()` 110, `EffectivePaddingForWidth(int)`, `EffectiveMinGapForWidth(int)`, `ActiveSegmentCapabilities([]RowSpec)`, `ActiveSegmentCapabilitiesForProfile(Profile, string, int)`, `ExpandHiddenSegments([]string)`, `EffectiveRows` 兼容矩阵）
- 修改：`internal/domain/config/presets.go`（4 套预设宽/窄双行定义，含 `sandbox`/`quota:primary`/`quota:secondary`、移出默认 `session`，`PresetProfile` 置 `ProvenanceResolved = true` 且三个 `Explicit* = false`）
- 修改：`internal/domain/config/themes.go`（6 套内置主题默认分隔符改为 `"  "`）
- 修改：`internal/domain/config/merge.go`（`ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`overlayProfileFields`、`cloneProfile` 正确传播 `Cost.Enabled`，区分稀疏输入 vs `ProvenanceResolved == true` 已解析 `Profile` 保留来源标记，并在 `preset` 切换时同步替换 `Narrow.Rows`/`HideSegments` 并重置三个 `Explicit*`）
- 修改：`internal/domain/config/diff.go`（`DiffProfile`、`isEmptyProfile` 处理 `Cost.Enabled` 保留显式 `false`）
- 修改：`internal/domain/config/validate.go`（`isKnownPath`、`validatePartsAndCoerce` 支持 `cost.enabled` 布尔校验与 `unset`）
- 修改：`internal/port/inbound.go`（`ConfigPreviewRequest` 新增可选 `StateOverride *hud.CanonicalState` 供跨层同输入测试使用）
- 修改：`internal/app/config_service.go`（`ConfigService.Get` 展示副本补齐有效 `Cost.Enabled`；`ConfigService.PreviewDraft` 将非空 `req.StateOverride` 透传至 `port.PreviewRequest.StateOverride`）
- 修改：`internal/app/preview_service.go`（`applyDraftProfile` 保留已解析 `DraftProfile` 的 `Explicit*` 来源标记不被二次合并污染；`--preset` 覆盖时重置三个 `Explicit*` 并置 `ProvenanceResolved = true`）
- 修改：`internal/adapter/inbound/cli/config_lifecycle_cmd.go`（`classifyConfigFieldKind` 在 `case "cost":` 下将 `"enabled"` 归为 `kindBool`，自动覆盖 `hostOverrides.<host>.cost.enabled`）
- 修改：`internal/domain/layout/segments.go`（最小兼容分派：`case "quota:primary": return renderQuota(rc)`、`case "quota:secondary", "sandbox": return SegmentNode{}, false`）与 `internal/app/render_service.go`（`collectActiveSegments` 委托 `config.ActiveSegmentCapabilities(rows)` 并在内置 `minimal` 预设下分离 `duration` 展示与无条件 Transcript 触发，确保 T01 切换预设后全仓现有 `internal/app` 配额、渲染与 `minimal` 零采集测试即刻转绿，T02 再升级至 `ActiveSegmentCapabilitiesForProfile` 并补 v2 仲裁门控）
- 修改：`schemas/config.schema.json`（新增 `cost.enabled` 默认 `false`，更新 `breakpoint: 110`、`path.style: "full"`、`path.maxLength: 32`、`barWidth: 8`）
- 测试：`internal/domain/config/adaptive_layout_config_test.go`（新建），`internal/adapter/outbound/storage/jsonc/` 真实 JSONC 加载测试，`internal/adapter/inbound/cli/config_cost_enabled_cli_test.go`（新建，真实 CLI `set`/`unset`/`--patch-json`/`--patch-stdin`/`--dry-run` 与 `hostOverrides.pi.cost.enabled=false` 往返测试）；**T01 既有测试迁移矩阵**（覆盖所有首次受新预设、双空格主题默认与 `ExplicitWideRows` 影响的旧夹具，彻底避免 T01–T04 阶段倒置）：
  - `internal/adapter/inbound/cli/preview_cli_test.go:22-26,47-50`（更新 `full` 宽/窄行数，保留 `maxWidth` 与非空校验）；
  - `internal/adapter/inbound/tui/studio_test.go:121-143`（按新 `full` 预设更新 `context` 所在行索引，保留单实例唯一性与移除/重添断言）；
  - `internal/adapter/inbound/tui/phase3_tui_test.go:138-163,196-220`（关闭 R9-07：因 T01 将默认 `layout.path.style` 从 `"fish"` 升级为 `"full"`，先断言生效默认值为 `"full"`，再经 `KeyLeft`（`"fish"`）+ `KeyRight`（`"full"`）验证显式 `"style": "full"` 写入草稿与保存文件，完整保留原有作用域继承、注释保留及 16×10 极小视口断言）；
  - `internal/app/phase3_app_test.go:193-232,967-1031`（新 `full` 预设将 `model` 与 `context` 分行，同步更新默认与显式 `paddingTop=1` 行数：193–232 Pi below `1->2` / 显式 `2->3`；967–1031 Agy `2->3`、Pi footer `2->3`、Pi below `1->2`、Pi below 显式 `2->3`，完整保留全部 `prefixNL` 与 `surface=below` 抑制/恢复断言）；
  - `adapters/pi/__tests__/daemon_ipc_e2e.test.ts:213-234,250-301`（同步新宽屏默认 `hudNormalHeight` 基线，保留全部 IPC 与表面高度断言）；
  - **受 T01 新预设/主题双空格与显式行来源首次影响的 layout/ansi/app 夹具**（全部前移至 T01，确保 T01–T04 零时序倒置）：
    - `internal/domain/layout/phase3_layout_test.go:119-134,178-212,269-289,292-312,365-430,551-585,590-624`：
      - `119-134,178-212`（L1/L2 回归夹具）：T01 先显式置 `ExplicitWideRows = true` 与 `Theme.Separator = " │ "` 守住 104/93（T03 静默 `ready` 时再同步调整宽度 `140/102/88` 与 `94/83`）；
      - `269-289`（1–45 列单行不拆分用例）：T01 即改为显式单行配置（`ExplicitWideRows = true`），保留 45 列 model+context 核心分配不变量；
      - `292-312`（VS16）、`551-585`（时长/配额自定义行）、`590-624`（单右段/跨 Span 截断行）：统一显式置 `ExplicitWideRows = true`；
      - `365-430`（覆盖前后两半，含 `388-430`）：同步新 `full` 窄屏预设排布，并通过独立显式行夹具保留原 76 列 cache/L5b 边界保护；
    - `internal/domain/layout/polish_fixes_test.go:86-99,141-145`（同步 T01 主题双空格与新预设窄屏行排布，保留 effort 去重、弱色及待 T03/T04 演进的格式断言）；
    - `internal/domain/layout/builder_test.go:73-90,115-139,151-158`（含 `151-158` 的 `makeProf`）、`internal/domain/layout/threshold_color_test.go:94-103,126-127,159-177`、`internal/app/v2_render_activity_quota_test.go:579-587`、`internal/app/phase2_render_integration_test.go:118-129,194-215`（所有从 `PresetProfile(...)` 克隆后手工覆写 `.Layout.Rows` 的夹具统一显式置 `ExplicitWideRows = true`，确保 `v2_render_activity_quota_test:694-695` 保持 `trCalls == 0` 且 `custom:probe` 保留在激活集中）；
    - `internal/adapter/outbound/emitter/ansi/emitter_test.go:94-132,244-361`（**94–132 六主题分隔符用例（R7-05 / R8-10）**：固定显式同侧双段 `Rows: [{Left: ["model", "context"]}]`、`ExplicitWideRows = true`，**按主题区分 `capsule` 自带 1 格模型外层填充**（非 capsule：`Opus 4.6  ctx` / `Opus 4.6 │ ctx`；`capsule`：`Opus 4.6   ctx` / `Opus 4.6  │ ctx`，并直接校验模型 SGR 结束 `\x1b[0m` 与下一个 Span 之间实际发射的原始分隔符子串，不误命中外边距空格），完整保留 `capsule` 背景色 `48;2;`、1–4 列边界与 `assertSGRClosed`，确保 T01 与 T03 静默 `ready` 后均真实生效，默认预设行数另设独立用例；`244-361` 中自定义单行边距夹具置 `ExplicitWideRows = true`、默认宽窄行对齐新 `full` 预设，100 列窄屏 1 空格边距调整留待 T03）；
  - 注：内置 `minimal` 预设分离 `duration` 展示与无条件 Transcript 触发（仅消费宿主已有时长 `state.DurationSec`，不含 `speed`/`tokens`/`tools`/`mcp`），确保 `internal/app/phase2_render_integration_test.go:310-354` 保持 0 次 Transcript 调用原样通过。

**接口**：
- 消费：无
- 产出：
  - `Profile.{ProvenanceResolved,ExplicitWideRows,ExplicitNarrowRows,ExplicitHideSegments}`（`json:"-"`）
  - `CostSpec.Enabled *bool`（`json:"enabled,omitempty"`）与 `(p Profile) CostEnabled() bool`
  - `(p Profile) EffectivePaddingForWidth(widthBudget int) (left int, right int)` 与 `(p Profile) EffectiveMinGapForWidth(widthBudget int) int`
  - `ActiveSegmentCapabilities(rows []RowSpec) map[string]struct{}` 与 `ActiveSegmentCapabilitiesForProfile(p Profile, hostID string, widthBudget int) map[string]struct{}`
  - `ExpandHiddenSegments(hide []string) map[string]struct{}`（`"quota"` 自动展开覆盖 `quota:primary`/`quota:secondary`）

- [ ] **步骤 1：写失败测试**
  - 在 `internal/domain/config/adaptive_layout_config_test.go` 编写：
    1. `TestExplicitRowsCompatMatrixAndSecondaryMergeProvenance`（覆盖 A01/A02/A03 + Scenario `旧配置仅设 layout.rows、config preview 二次合并与 hostOverrides 切预设兼容`）：经 `ApplyGlobalProfile`、`MergeWorkspaceOverlay`、`ResolveForHost`、`CloneProfile` 与已解析 `Profile` 二次合并测试 6 种组合（未配置行、仅显式 `layout.rows`、仅显式 `layout.narrow.rows`、两者均显式、全局 `full` + `hostOverrides.pi.preset="zen"`、已解析内置 `full` 再次经过 `MergeWorkspaceOverlay` 保持 `!ExplicitWideRows && !ExplicitNarrowRows`、显式行再叠加 `--preset zen` 重置三个 `Explicit*`）。
    2. `TestNarrowDefaultMarginsMinGapAndExplicitOverride`：未显式设时 `EffectivePaddingForWidth(120)==(2,2)`、`EffectivePaddingForWidth(80)==(1,1)`、`EffectiveMinGapForWidth(120)==4`、`EffectiveMinGapForWidth(80)==2`；显式 `PaddingLeft=3, PaddingRight=3, MinGap=5` 优先返回显式值；`HorizontalPadding=0` 沿既有语义回退默认。
    3. `TestActiveSegmentCapabilitiesUnionAndHideAlias`（覆盖 A04 + P1-R2 + F04）：验证仅含 `quota:primary`/`quota:secondary` 的行映射 `"quota"`；内置 `compact` 预设在 `ActiveSegmentCapabilitiesForProfile(p, "claude", 80)` 返回全状态并集（含 `speed`/`mcp`/`tokens`/`quota`）；内置 `minimal` 预设保留 `duration` 展示但分离无条件 Transcript 触发集（不含 `duration`/`speed`/`tokens`/`tools`/`mcp`，显式自定义含 `duration` 行仍正常触发 Transcript）；`ExpandHiddenSegments([]string{"quota"})` 同时隐藏三者且从能力集中扣除；`hideSegments: []string{}` 仍清除继承隐藏项。
    4. `TestCostEnabledTriStateValidationAndDiff`：验证默认 `CostEnabled()==false`、`ValidateAndCoerceSet("cost.enabled", "true", false)` / `"false"` 通过、`"maybe"` 报错、`ValidateUnsetPath("cost.enabled", false)` 通过、`DiffProfile` 与 `isEmptyProfile` 保留显式 `false`。
    5. `TestMaterial3DefaultsAndExplicitOverrides`：验证 8/5 柱宽、`full/32` 路径、断点 `110`、`"  "` 分隔符、ASCII `" | "`、显式覆写优先与默认不含 `session`。
  - 在 `internal/adapter/outbound/storage/jsonc/` 新增 `TestJSONCLegacyExplicitWideRowsProvenance` 验证真实 JSONC 仅写 `layout.rows` 后加载出的 `ProvenanceResolved && ExplicitWideRows && !ExplicitNarrowRows`。
  - 在 `internal/adapter/inbound/cli/config_cost_enabled_cli_test.go`（新建，从 T07 前移至真正交付该能力的 T01，关闭 R8-11）编写 `TestConfigCostEnabledCLI`：覆盖真实 CLI `agent-hud config set cost.enabled=true`、`hostOverrides.pi.cost.enabled=false`、`config apply --patch-json '{"set":{"cost.enabled":true,"hostOverrides.pi.cost.enabled":false}}'`、`--patch-stdin`、`--dry-run`、`unset`、`undo` 与非法值 `cost.enabled=maybe` 往返校验。

- [ ] **步骤 2：确认有效红**（以下三条红测命令**分别独立执行**，严禁 `&&` 短路，关闭 R8-11）
  - 命令 A：`go test -v -count=1 -run "TestExplicitRowsCompatMatrixAndSecondaryMergeProvenance|TestNarrowDefaultMarginsMinGapAndExplicitOverride|TestActiveSegmentCapabilitiesUnionAndHideAlias|TestCostEnabledTriStateValidationAndDiff|TestMaterial3DefaultsAndExplicitOverrides" ./internal/domain/config`
  - 命令 B：`go test -v -count=1 -run TestJSONCLegacyExplicitWideRowsProvenance ./internal/adapter/outbound/storage/jsonc`
  - 命令 C：`go test -v -count=1 -run TestConfigCostEnabledCLI ./internal/adapter/inbound/cli`
  预期：命令 A、B、C 均独立返回非零失败（缺新字段与方法，旧默认断点 `100`、旧分隔符 `" │ "`、空 `Narrow.Rows`，JSONC 尚无 `ProvenanceResolved`/`ExplicitWideRows`，`config_lifecycle_cmd.go` 拒绝 `cost.enabled` 校验与 JSON 布尔值）。

- [ ] **步骤 3：最小实现**
  - 按文件清单实现配置来源追踪、宽/窄兼容矩阵、预设能力并集与隐藏别名、`CostSpec.Enabled` 全链路、`config_lifecycle_cmd.go` 布尔分类、`preview_service.go` 来源保留与重置、`segments.go` 基础槽位兼容分派、`PresetProfile` 宽/窄 4 套预设、`ThemePreset` 双空格默认值、`ConfigService.Get` 与 `schemas/config.schema.json`。
  - 同步既有配置、`ConfigService` 与 `cli/preview_cli_test.go`（`full` 宽/窄行数，保留宽上限与非空检查）基线断言。

- [ ] **步骤 4：确认绿并跑无过滤受影响包全测与快检**
  运行：`go test -race -count=1 ./internal/domain/config ./internal/domain/layout ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/emitter/ansi ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui ./internal/app && node --test adapters/pi/__tests__/*.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：上述受影响包（含 `internal/domain/layout` 与 `internal/adapter/outbound/emitter/ansi`）**无过滤全量通过**，架构测试真实运行并绿。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T01): add provenance tracking, preset capability union, cost.enabled patch support, and compat dispatch"`

红转绿记录：

---

### 任务 2：应用层能力门控、`cost.enabled` 全链路、Inspect 显式关态与分宿主 CAS / 跨域 Outbox 恢复 / 权威重同步

**交付与验证**：打通应用层关键数据依赖与跨进程并发因果契约（关闭 R01、R02、R04、F01、F03、F05）—— `RenderService` 改用 `ActiveSegmentCapabilitiesForProfile` 驱动采集器剪枝、配额快照读取（无内联配额且无 `"quota"` 能力时同步门控 v2 `LoadArbitratedState` 与旧版 `LoadFresh`）和 Agy `!SawBYOM` transcript 门控；全面落地 `cost.enabled` 门控（`needsTranscriptForCost`、无 resolver 宿主直报路径、计费与账本零读写、解耦上下文窗口仍走目录/覆写解析）；`InspectService` 在完成可信 host/CWD 身份校验（`inspect_service.go:142-165`）之后、首次计费依赖调用之前统一解析 `effProfile` 并在 `port.InspectReport` 增加 `CostEnabled bool`（TUI/`--plain` 明确显示未开启计费而非 `$0.00`，并清掉历史快照旧费用，5 语同步 `inspect.ledger.disabled`）；`port` 新增可选 `ConditionalCostStateStore`（`SaveIfBaselineMatches`），由 `cache/cost_state.go` 在文件锁内校验基线，**明确分宿主冲突策略**：Pi 严格 fail-closed 拒绝覆写并返回最新磁盘锚点触发重同步，非 Pi 宿主（Codex/Claude/Agy）遇到 CAS 冲突时由 `CostResolver` 基于 `latestDisk` 有界重算重试（最多 3 次）确保延迟并发提交不静默丢单；在 `cache/ledger.go` 与 `cache/ledger_v2.go` 修复跨配置域历史归账（`isHistoricalOutboxSuperseded` 仅按本会话自身谱系判断，不受同目录会话 B 更新共享域影响）与防错误 Ack（未实际入账且未推进持久化前驱的过期拒绝返回 `acked: false` 不断裂因果链），配合 `CostResolver` 单条旧摘要 pending 零增量对账提交 `c2(H2)` 闭环跨日恢复；`sameLeaf` 同时覆盖客户端基线领先与同修订异叶回正；`daemon/server.go` `hello` 去 `CostState` 并删 `adapters/pi/client.ts:302-310` 坏调用 `sendHello`，全部 render 回包统一在 `extension.ts` 代际校验后再更新双缓存（拆分独立 Go/TS 红测入口）；按真实 JSONC/Store 配置夹具迁移全部受默认关闭计费影响的既有测试（保留 100% 原有锁竞争/Outbox/回执与 `ledger_v2_test.go:334-382` 保护断言）。对应 Spec Requirements：`计费默认关闭开关（cost.enabled）与暂停恢复因果契约`、`Agy 多族配额`（快照回填与 BYOM 隔离部分）、`四端状态栏速率格式统一`（Inspect TTFT 部分）。

**文件**：
- 修改：`internal/port/inbound.go` 与 `internal/port/outbound.go`（`RenderResult`/`PreparedRender` 新增 `SessionRevisionResyncNeeded bool`；`InspectReport` 新增 `CostEnabled bool \`json:"costEnabled"\``；`outbound.go` 新增非破坏性可选接口 `ConditionalCostStateStore`、`CostStateBaseline`（固定 6 字段：`HasDisk`/`StateRevision`/`SourceGen`/`LastLeafEntryID`/`LastOutboxCommitID`/`ConfigSeq` + 恢复路径防 ABA 用的 `ExpectedLedgerCommitID`，关闭 R10-11 / R11-08）、`ConfigSnapshotLoader`（`LoadEffectiveWithDigest(cwd, overridePath string) (config.Profile, []config.SecurityWarning, string, string, bool, error)`）以及只读账本水位端口 `LedgerSessionReader`（`LookupSessionWatermark(ledgerSessionID string) (LedgerSessionWatermark, bool)`，水位及 `LedgerOutboxEntry`/`LedgerOutboxCommit` 均补充 **`RecoveryBaselineVersion int`**（当前 `= 1`）与可选恢复字段 `LockedUsage`、`PricingPolicyHash` 及 Pi 分支锚点 `StateRevision`/`LastLeafEntryID`/`LastBranchDepth`/`LastBranchPathHash`，`CostState` 补充 **`LegacyFloorPending bool`**（防缺盘多次恢复双算，关闭 R12-03）与 **`CausalProtocolVersion int`**（旧版磁盘 `0`、新版写入恒置 `1`，供旧版误 Ack 断链一次性隔离修复，关闭 R12-04），计费关闭时零调用）
- 修改：`internal/domain/layout/redact.go`、`internal/domain/layout/segments.go` 与 `internal/adapter/outbound/host/pi/normalizer.go`（**模型标识与宿主直报全链路防泄露及跨语言一致派生（关闭 R11-01 / R12-02）**：在 T02 即先落地 `layout.SanitizeModelIdentifier(raw, kind)`（含修复 `reAPIKeys` 去除对 `_` 失效的 `\b`；Go 与 Pi TS 共用统一规范化派生：`norm = trim(raw)`，干净保持原值，含敏感模式转 `"redacted-" + kind + "-" + sha256Hex(norm)[:12]` 小写十六进制），并在 `host/pi/normalizer.go`、`renderModel` 及 `CostResolver.extractCanonicalModelUsage()`（覆盖 `ModelUsage` 与无 map 时 `Model.ID`/`DisplayName` 回退）同步应用，确保 `CostState.LockedUsage`、Outbox、活跃及归档账本与 HUD 输出全零明文）
- 修改：`internal/adapter/outbound/storage/jsonc/store.go`（实现 `port.ConfigSnapshotLoader.LoadEffectiveWithDigest`，通过共享 `computeDigestFromSnaps` 从与解析 `Profile` 完全相同的单次 `gSnap`/`wSnap` 文件快照计算 `(domainKey, fileHash, valid)` 并随 `effectiveCacheEntry` 缓存，使配置与摘要严格绑定到同一磁盘快照且与 `ConfigDomainDigest`/`VerifyCurrentFileHash` 比特一致，遇到解析失败或工作区损坏时 `valid=false` fail-closed，关闭 R8-07）
- 修改：`internal/adapter/outbound/storage/cache/cost_state.go`（① **全读写边界 `LockedUsage` 脱敏与合并（关闭 R12-01）**：新增 `sanitizeModelUsageMap`（调用 `layout.SanitizeModelIdentifier(k, "model")`，原键与脱敏键同存时按 10 维取 `max` 合并防重复记账），在 `Load` 读取旧 `CostState` 以及 `Save`、`SaveIfBaselineMatches`、`AppendOutbox`、`AckOutbox` 全部 4 个写入/重写路径序列化前统一规范化 `st.LockedUsage` 与 `st.PendingLedgerCommits[*].LockedUsage`（确保连 Ack-only 重写也零明文残存）；② 新增可选 `SetLedgerReader(port.LedgerSessionReader)`，在 `ConditionalCostStateStore.SaveIfBaselineMatches` 内按 `L2 共享租约 → 同键条带锁 → 条目 .lock` 重读磁盘比对全部 6 项 `CostStateBaseline` 字段，**且当 `expected.HasDisk == false` 且文件仍缺失时在锁内经 `LedgerSessionReader` 复验账本权威因果头 `liveWM.LastAppliedCommitID == expected.ExpectedLedgerCommitID` 及 `ConfigSeq`/`StateRevision` 防 ABA 窗口（关闭 R11-08，严格单向锁序 `L2 → CostState 锁 → CostLedger 读锁`）**：租约未获返 `(false, false, zero, nil)`，基线或 ABA 冲突拒绝覆写返 `(false, true, latestState, nil)`，匹配原子写盘返 `(true, false, nextState, nil)`；③ **修复 `AppendOutbox` 截头断链（R8-04）**：移除 64 条处的静默头部切片，完整保留未确认因果队列，仅在极端防御上限 `4096` 处返回显式错误且不修改原队列与 `LastOutboxCommitID`；④ **锁保护 `CostStateStore.Prune` 与未回填旧状态保护（关闭 R10-05 / R11-02）**：14 天与 256 文件两条淘汰路径在 `os.Remove` 前必须逐文件按同锁序重新读取并校验文件身份、`len(PendingLedgerCommits) == 0`、更新时间未刷新，**且经 `LedgerSessionReader` 确认账本不处于未回填旧版 `RecoveryBaselineVersion < 1` 后才允许删除**，并提供 `SetTestBeforePruneDeleteHook` 供并发交错测试）
- 修改：`internal/adapter/outbound/storage/cache/ledger_v2.go` 与 `internal/adapter/outbound/storage/cache/ledger.go`（① **解耦批次前基线取代判定与配置撤销下调授权（R9-06 / R10-03..04 / R11-02..03 / R11-06..07 / R12-01 / R12-06 / R12-07）**：不引入可变 `HashSeq` map，`configDomainLineageV2` 保持纯值结构；在 `sessionRecordV2` 与 `archivedWatermarkV2` 新增持久化 **`RecoveryBaselineVersion`**、**`LastAppliedConfigHash`** 及可选恢复基线（经 `sanitizeModelUsageMap` 脱敏且深拷贝的 `LockedUsage`、`PricingPolicyHash`、Pi 分支锚点 `StateRevision`/`LastLeafEntryID`/`LastBranchDepth`/`LastBranchPathHash`，于每次合法提交含零金额恢复检查点同步更新并置 `changed=true` 且零 `Days` 增量）；在统一批次重放 `applyOutboxBatchToPayload` 中对每会话**在循环前捕获进入批次前的已持久化基线 `preBatchSessConfigSeq`**，`isHistoricalOutboxSuperseded` 严格仅按 **`c.ConfigSeq > 0 && preBatchSessConfigSeq > c.ConfigSeq`** 判定（彻底避免同批次前项新分配 `ConfigSeq` 误跳后继，关闭 R12-07）；同时将**下调授权**与历史跳过完全解耦 —— 凡实际改变该会话金额/层级的已应用提交均更新 `LastAppliedConfigHash`，当实时磁盘校验通过的当前配置提交（`isCurrentDisk && c.ConfigFileHash != ""`）观察到 `sess.LastAppliedConfigHash != "" && sess.LastAppliedConfigHash != c.ConfigFileHash`（如 `$6(H0,Tier3) → $10(H1,Tier4) → 撤销回 $6(H0,Tier3)`）时递增 `p.NextConfigSeq` 产生 `effSeq > sess.ConfigSeq` 以合法授权价格下调（同配置无切换普通下调仍严拒，关闭 R12-06）；所有 `LockedUsage` 路径（`cloneLedgerV2`、活跃转归档、提交落账、`LookupSessionWatermark` 返回值）均强制深拷贝与脱敏隔离；② 实现 `port.LedgerSessionReader.LookupSessionWatermark` 只读返回本会话活跃/归档完整恢复水位（不写盘不创建文件）；③ 当 `staleRejected && !hasLaterCurrentConfig` 拒绝未入账且未推进 `LastAppliedCommitID` 的提交时返回 `acked: false`；④ **会话隔离持久化前缀确认（R7-01 / R8-02）**：将全局平铺 `l.persistedCommitIDs` 替换为按 `SessionID` 隔离的 `l.lastDiskPersistedBySession`（每次加载或刷盘后按最新 `disk` 载荷的活跃与归档记录全量重建），通过统一 `computePersistedPrefixLocked(commits)` 在短进程 Flush 成功及 `!dirty`/`inMem` 路径下严格按当前 `SessionID` 磁盘证据重算连续已持久化前缀（禁止仅凭 `flushedVersion >= targetVer` 返回刷盘前 `appliedIDs`，兼容超 64 条连续锚定）；⑤ **统一四路径批次重放与超窗旧根防回退（R7-03 / R8-03）**：抽出统一 `applyOutboxBatchToPayload(p, commits, now, verifier)` 同时驱动 `ApplyOutboxBatch`/`replayPendingEntries`/长驻重载合并/`PreviewOutboxBatch`，已有非空因果头时严格拒绝未命中幂等与连续锚点的空前驱提交（`CommitID != "" && PrevCommitID == ""`）；⑥ **长驻账本跨实例前驱失配有界重载（R7-02）**：`inMem == true` 遇首条未应用提交前驱不匹配时执行至多 1 次重载磁盘、经统一批次重放合并本地 `l.pendingCommits` 并重跑；⑦ **归档首次渠道绑定与渠道冲突检查点（R8-05 / R10-07）**：`applyCommitToArchivedSession` 与活跃路径对称，在合法首次非空渠道提交时写入 `arch.BoundChannelHost` 并置 `changed=true`；活跃与归档路径遇渠道冲突 Outbox 提交（`CommitID != ""` 且前驱与配置合法）时，不修改原 `BoundChannelHost`/`TotalNano`/`Days`/`TrustTier`/`ConfigSeq`，但持久化记录 `AppliedCommitIDs`/`LastAppliedCommitID` 并置 `changed=true`、`acked=true`（保留无 `CommitID` 的 `ledger_v2_test.go:334-385` 既有行为））
- 修改：`internal/app/render_service.go`（改用 `config.ActiveSegmentCapabilitiesForProfile` 驱动采集重叠、`computeNextActivityExpiry`、`applyQuotaAccessMatrix`（无内联配额且无 `"quota"` 能力时跳过 v2 `LoadArbitratedState` 与旧版 `LoadFresh`）与 `shouldConditionallyRunTranscript` Agy `!SawBYOM`（并保持内置 `minimal` 的 `duration` 不触发无条件 Transcript 采集）；归一化后即对 `state.Model.{ID,DisplayName,Provider,Effort,Thinking,RouteTag}` 与 `state.ModelUsage` 键执行 `SanitizeModelIdentifier`/`RedactSensitive`；**单快照配置摘要与有界重载（R8-07）**：优先调用 `ConfigSnapshotLoader.LoadEffectiveWithDigest` 在步骤 2 获取同一快照的 `(profile, cfgDomainKey, cfgFileHash, cfgDigestValid)`，采集器完成后、步骤 6 计费评估前若 `PricingPolicyVerifier.VerifyCurrentFileHash` 检测到配置已变更则执行至多 1 次有界重载同步更新 `effProfile` 与 `(cfgDomainKey, cfgFileHash)`，并将 `PricingPolicyVerifier` 注入 `CostResolver`；`needsTranscriptForCost` 首行检查 `effProfile.CostEnabled()`；`!effProfile.CostEnabled()` 时清空 `state.Cost = nil` 并跳过传统账本与快照费用写入；**权威修订发布守卫**：仅在 `CommitCandidate` 明确返回 `CostStatePersisted == true` 时发布新候选修订，其余未落盘或 Pi 并发 CAS 冲突路径仅发布最新磁盘权威锚点（Pi 冲突置 `SessionRevisionResyncNeeded = true`）；透传 `RejectedByAncestry || NeedAuthoritativeResync || CommitConflict` 到 `SessionRevisionResyncNeeded`）
- 修改：`internal/app/cost_resolver.go`（`CostEvalCandidate` 记录 6 字段 `ExpectedBaseline` + `ExpectedLedgerCommitID`、重算所需不可变输入摘要及 `ConfigDomainKey`/`ConfigFileHash`；`extractCanonicalModelUsage` 对全部 `ModelUsage` 键及 `Model.ID`/`DisplayName` 回退调用 `layout.SanitizeModelIdentifier(raw, "model")`（R11-01）；**`configOverridesToDomain` 双索引（关闭 R12-02）**：对 `prof.Pricing.Overrides` 中每个配置键 `k` 同时写入 `out[k]` 与 `out[layout.SanitizeModelIdentifier(k, "model")]`，同步覆盖价格查找与 `ContextWindow` 覆写查找，确保既有敏感覆写 `$110` 测试精确命中；`EvaluateReadOnlyWithPolicy` 当 `!prof.CostEnabled()` 时完成步骤 1–2 目录/覆写 `ResolveContextWindow` 后直接返回零盘结果 `ShouldCommit=false`，不读/写 `CostState`/`CostLedger`（亦不调用 `LedgerSessionReader`）；在合并或计算差额前先经 `sanitizeModelUsageMap` 规范化读取到的旧 `disk.LockedUsage`（R12-01）；**版本化淘汰续接（含 `LegacyFloorPending`）、零金额基线检查点与旧版协议断链隔离迁移（R9-02/03 + R10-03/04/06/07 + R11-02/03/04 + R12-03/04）**：计费开启时经 `LedgerSessionReader.LookupSessionWatermark` 读取本会话账本水位 —— ① 若 `hasDisk == false` 且账本存在非空 `LastAppliedCommitID`：当 `wm.RecoveryBaselineVersion >= 1` 时从账本恢复完整基线（`LastOutboxCommitID`/`BoundChannelHost`/`ConfigSeq`/`SourceGen`/`TotalNano` + 10 维 `LockedUsage` + `PricingPolicyHash` + Pi 分支锚点），无损延续历史锁价与 Pi Rule 3 五态拦截，并经 `SaveIfBaselineMatches(HasDisk: false, ExpectedLedgerCommitID: wm.LastAppliedCommitID)` 防 ABA 并发续接；当 `wm.RecoveryBaselineVersion < 1`（升级前旧盘缺失 `CostState`）时，若 `len(curUsage) == 0 || calcNano < wm.TotalNano`（部分累计用量或宿主费用先于 Transcript）则置 **`LegacyFloorPending = true`** 且账本保持 `RecoveryBaselineVersion = 0`，后续渲染继续按全量去重 `max(wm.TotalNano, calcNano)` 计价，直至收到完整累计用量满足 `len(curUsage) > 0 && calcNano >= wm.TotalNano` 才清除 `LegacyFloorPending` 并升级至版本 `1` 增量锁价（消除 `1M → 0.5M → 1M → 1.5M` 多次恢复双算，关闭 R12-03），Pi 对无证明/祖先回退 fail-closed 绝不落入首次建账分支；② **旧版协议断链隔离迁移（R11-04 / R12-04）**：每次新写入的 `CostState` 恒置 `CausalProtocolVersion = 1`；仅当读取到**旧版磁盘状态（`hasDisk && disk.CausalProtocolVersion == 0`）**且存在与账本权威头 `wm.LastAppliedCommitID` 断裂的遗留 `PendingLedgerCommits`（涵盖混合分裂队列 `[c2(prev=c1, relay-b), c3(prev=c2, relay-a)]`、旧版误 Ack 后直接回到原渠道的 `[c2(prev=c1, relay-a)]`、及旧版配置过期误 Ack 断链）或 `disk.BoundChannelHost != wm.BoundChannelHost` 时，隔离丢弃断裂旧队列并依据账本权威水位 `wm` 重建链至 `wm.LastAppliedCommitID` 的对账提交并升级至 `CausalProtocolVersion = 1`；任何新版状态（`CausalProtocolVersion >= 1`）及直接账本端口传入的同渠道/空渠道孤立 `prev="bogus"` 仍 **100% 严格拒绝**；③ **扩展 `needsNewCommit` 零金额基线检查点（R11-02 / R11-03）**：除金额/`SourceGen`/策略/`TrustTier` 变化外，凡 Pi 四项分支锚点变化、首次非空渠道绑定、`LockedUsage` 扩展或 `hasDisk && !disk.LegacyFloorPending && wm.Exists && wm.RecoveryBaselineVersion < 1` 需回填时，均触发零金额因果提交将最新基线落盘账本；**空渠道继承与前置渠道守卫（R8-05 / R9-04）**：在 `policyChanged` 判断与价格查找**之前**规范化渠道 —— 已存在权威绑定渠道且新请求 `GatewayHost` 为空时**继承原绑定渠道**（严禁以空值擦除绑定或触发无倍率重算）；新请求为另一非空渠道时保留原绑定且不入队冲突提交；**非 Pi 低代际拒绝与单调 10 维 `LockedUsage` 合并（R8-06 / R9-05A）**：普通评估与 CAS 重算均严格拒绝非 Pi 低代际输入（`hasDisk && state.SourceGen > 0 && state.SourceGen < disk.SourceGen`），在 `hasDisk && !isFullRebuild && !policyChanged && !disk.LegacyFloorPending` 下经 `mergeMonotonicLockedUsage(disk.LockedUsage, curUsage)` 逐模型全 10 维取 `max` 并保留迟到快照缺失的既有模型；**`ConfigSeq` 同步回传与异步策略复验（R9-06 / R10-11）**：始终按 `max(disk.ConfigSeq, wm.ConfigSeq)` 同步 `ConfigSeq`；`CommitCandidate` 每次写盘前与每次 CAS 冲突重算前经 `PricingPolicyVerifier.VerifyCurrentFileHash` 复验候选 `ConfigFileHash` —— 若 `!valid || liveHash != cand.ConfigFileHash` 则中止提交绝不覆写更新 `CostState`；若 `cand.ConfigFileHash == liveHash`（同一当前有效配置），即使 `latestDisk.ConfigSeq` 已由并发提交从 `0` 推进至正数仍允许基于 `latestDisk` 与其 `ConfigSeq` 有界重算重试（无 `verifier` 时仅在 `latestDisk.ConfigSeq > expected.ConfigSeq` 且配置哈希不同才中止）；当 `hostID == "pi"` 且有效基线 `StateRevision > 0` 但 `state.BranchProof == nil` 时 fail-closed 走 Rule 3 拒绝并返回权威锚点；在 `sameLeaf` 分支若 `bp.BaseStateRevision != disk.StateRevision || (disk.LastLeafEntryID != "" && bp.BaseLeafEntryID != disk.LastLeafEntryID)` 返回磁盘权威锚点并置 `NeedAuthoritativeResync = true`；当 `len(disk.PendingLedgerCommits) > 0 && !needsNewCommit` 且最新 pending 项 `ConfigFileHash != currentConfigFileHash` 时追加链接至 `disk.LastOutboxCommitID` 的当前配置零增量因果对账提交 `c2(H2)`；`CommitCandidate` 优先调用 `ConditionalCostStateStore.SaveIfBaselineMatches`：**Pi 冲突直接返回 `Conflict=true` + 最新磁盘锚点；非 Pi（Codex/Claude/Agy）冲突时基于 `latestDisk` 有界重算重试最多 3 次**；保留 `cost_resolver_test.go:442-468` 锁竞争无错误降级与普通 `CostStateStore` Spy 兼容，严格保持 Rule 3 优先于 Rule 4）
- 修改：`internal/app/telemetry_eval.go`（当 `!prof.CostEnabled()` 时仅应用 `ContextLimit`/`ResolvedContextPct` 并清空 `state.Cost = nil`）
- 修改：`internal/app/inspect_service.go`（在完成可信 host/CWD 身份校验 `142-165` 之后、首次调用 `BoundChannelHost` 与 `Ledger.Summarize` 之前统一解析 `effProfile` 并写入 `report.CostEnabled = effProfile.CostEnabled()`；当 `!effProfile.CostEnabled()` 时跳过 `BoundChannelHost` 与 `Ledger.Summarize` 读盘并清空 `state.Cost = nil`，仍做上下文窗口解析并完整输出 JSON/`--plain`/TUI 的实测/估算 TTFT 与 provenance）
- 修改：`internal/adapter/inbound/tui/inspect.go`（TUI 与 `--plain` 在 `!rep.CostEnabled` 时展示本地化“未开启计费”提示而非 `$0.00`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（5 语同步新增 `inspect.ledger.disabled` 键）
- 修改：`internal/adapter/inbound/daemon/protocol.go` 与 `internal/adapter/inbound/daemon/server.go`（`hello` 停止读取 `CostState`；`RenderResponse` 新增 `SessionRevisionResyncNeeded bool \`json:"sessionRevisionResyncNeeded,omitempty"\`` 并由 `executeRender` 透传）
- 修改：`adapters/pi/client.ts`、`adapters/pi/state.ts` 与 `adapters/pi/extension.ts`：
  - `client.ts`：删除 `prewarm()` 在已连接状态下调用不存在 `this.sendHello(...)` 的缺陷代码（已连接直接安全返回）；**移除 `render()` 中提前调用 `this.recordSessionRevision(...)` 的逻辑（涵盖普通成功响应与重同步响应）**，改为仅将修订字段与 `sessionRevisionResyncNeeded` 返回给 `extension.ts`，由 `recordSessionRevision(sessionId, rev, gen, leaf, authoritative = false)` 供 `extension.ts` 代际校验通过后调用。
  - `state.ts`：`syncDaemonSessionRevision(rev, gen, leaf, ctx?, authoritative = false)` 在 `authoritative === true` 且 `(rev, leaf)` 与当前不同时无条件采用权威锚点并强制调用 `refreshUsageFromBranch(ctx)` 重算正/反向 `branchProof`；同步落地与 Go 同格式的 `sanitizeModelIdentifier` 脱敏 `toPayload().model.{id,displayName,provider}`、`thinkingLevel` 及 `serializeModelUsage()` 全部模型键（关闭 R11-01，保持常规模型定价与不同敏感模型键独立性）。
  - `extension.ts`：在 `ExtensionClientLike` 补充可选方法 `recordSessionRevision?(sessionId: string, rev: number, gen: number, leaf: string, authoritative?: boolean): void`（关闭 R8-09，完整兼容 `phase2_telemetry_branch.test.ts` 中所有既有 mock client）；所有 `render` 回包均先完成 `reqGen === sessionGeneration && !uninstalling && isTuiActive && surface !== "off"` 及当前 `sessionId` 校验，通过后再统一以安全可选链调用 `activeClient?.recordSessionRevision?.(..., Boolean(res.sessionRevisionResyncNeeded))` 与 `state.syncDaemonSessionRevision(..., Boolean(res.sessionRevisionResyncNeeded))`，且当 `res.sessionRevisionResyncNeeded === true` 时按 `(sessionId, leafEntryId, diskStateRevision)` 触发**至多 1 次**即时重同步 `render`。
- 测试：`internal/app/cost_and_quota_capabilities_test.go`（新建），`internal/adapter/outbound/storage/cache/` 端口测试（会话隔离持久化索引、超窗旧根防回退、64/65 条回放、渠道检查点与 `AppendOutbox` 不断链），`internal/adapter/inbound/daemon/` 与 `adapters/pi/__tests__/` 真实 IPC 重同步与 `prewarm` 复用测试；**T02 既有测试迁移矩阵**（对使用真实 `jsonc.Store` 的测试在其真实 `config.jsonc` 夹具中写入 `{"cost":{"enabled":true}}`，对内存 `staticConfigStore` 设 `Cost.Enabled = boolPtr(true)`，**对无 `ConfigStore` 的 `app/preview_draft_and_inspect_test.go:243-270` `emptyInspect` 显式调用 `emptyInspect.SetConfigStore(...)` 注入开启计费配置并增补默认关闭对照断言**，严格保留全部原有锁竞争、Outbox 回放、故障回执与回滚断言）：
  - `internal/app/{codex_quota_and_ledger,cost_resolver,inspect_phase2,inspect_review_fixes,phase2_permutation_invariants,phase2_render_integration,phase2_review_fixes,preview_draft_and_inspect,v2_render_activity_quota,v2_review_concurrency,v2_review_fixes}_test.go`（其中 `inspect_phase2_test.go:354-403` `InternalPricingKeysUncollidedBeforeExternalDTORedaction` 显式作为脱敏兼容强验收项，完整保留 `$110` 精确计费、2 个独立脱敏键与零外泄断言，并增补敏感模型 `ContextWindow` 覆写命中验证，关闭 R12-02）
  - `internal/adapter/inbound/daemon/{server_test,unconditional_shutdown_test}.go`
  - `internal/adapter/inbound/mcp/{phase2_winning_gate_test,deadline_isolation_test}.go`
  - `internal/adapter/inbound/cli/{inspect_cli_test,host_flag_test,tui_review_fixes_test}.go`
  - `internal/adapter/inbound/tui/{inspect_test,review_fixes_test}.go`

**接口**：
- 消费：`T01` 的 `CostEnabled()`、`ActiveSegmentCapabilitiesForProfile`、`EffectiveRows`、基础 `quota:primary` 兼容分派
- 产出：能力感知的 `RenderService` 配额读取与提交失败锚点保护；零账本读写的 `cost.enabled=false` 全链路；`port.InspectReport.CostEnabled`；`SessionRevisionResyncNeeded` 跨层契约与 Pi `authoritative=true` 权威重同步 + `prewarm` 修复

- [ ] **步骤 1：写失败测试**
  - 新建 `internal/app/cost_and_quota_capabilities_test.go`：
    - `TestQuotaSplitSlotsTriggerLoadFreshAndAgyBYOMGate`（覆盖 A06/A07 + P1-R2）：分别使用旧 `quota`、仅 `quota:primary`、仅 `quota:secondary`、双槽与全隐藏（无内联配额）5 种布局；Agy 无内联配额正例提供有效订阅信号 `plan_tier: "PRO"`；分别断言采集触发、`LoadFresh`/仲裁回填、快照写入、BYOM 验证与后台同步（全隐藏无内联配额时 `LoadArbitratedState` 与 `LoadFresh` 计数均为 0；BYOM 切换时不借用/不写入/不同步旧订阅快照）。
    - `TestDefaultCostDisabledZeroLedgerIOAndThreeContextFixtures`（覆盖 A11/A12 + P1-07 + Scenario `默认配置下四宿主隐藏费用、零账本读写且三类上下文窗口夹具与 Inspect 显式关态成立`）：
      - 严格按真实 `port` 接口构建计数型 Spy（并带 `cost.enabled=true` 正对照验证两侧 Spy 均可捕获调用）：
        - `CostStateStore` Spy 统计：`Load`、`Save`、`AppendOutbox`、`AckOutbox`、`Prune`；
        - `LedgerStore`/`VersionedLedgerStore` + `outboxBatchPreviewer`/`ledgerSummaryPreviewer` Spy 统计：`RecordAndSummarize`、`Flush`、`Summarize`、`ApplyOutboxBatch`、`RecordSessionCost`、`PreviewSessionCost`、`FlushWithContext`、`PreviewOutboxBatch`、`PreviewSummary`（真实文件名 `daily-cost-v2.json`）；
      - **夹具 A（带 resolver + 目录解析）**：合法 Go 赋值 `m := cat.Models["gemini-4-neon"]; m.ContextWindow = 1_048_576; cat.Models["gemini-4-neon"] = m`，验证 `Context.Limit == 1_048_576`、`CostResolver.EvaluateReadOnlyWithPolicy` 返回 `ShouldCommit == false`、`state.Cost == nil`、全部 Spy 计数为 0；
      - **夹具 B（带 resolver + `pricing.overrides` 上下文窗口覆写）**：覆写 `2_097_152`，验证覆写胜出且全部 Spy 计数为 0；
      - **夹具 C（无 resolver `s.costResolver == nil` + 宿主直报 `total_cost_usd`）**：验证 `state.Cost == nil`、`SessionSnapshot.State.Cost == nil`、`daily-cost-v2.json` 未创建且静态窗口回退正常。
    - `TestInspectCostDisabledExplicitDisplayAndTTFTPreservation`（覆盖 P2-R3 + Inspect 可信 CWD 顺序）：分别用含历史费用快照与无快照两类夹具，验证完成可信 host/CWD 校验后 `cost.enabled=false` 时 `InspectReport.CostEnabled == false`、`State.Cost == nil`、`Ledger.Summarize` 与 `BoundChannelHost` 调用次数为 0、TUI 与 `--plain` 输出未开启计费提示而非 `$0.00`，且 Pi 实测与 Claude 估算 TTFT 与 provenance 完整保留。
    - `TestCostEnabledTrueAndPiAuthoritativeRule3ResyncRecovery`（覆盖 P0-01 + P1-01 + F01 + R01 + R02 + F03 + R7-01/02/03 + R8-05/06/07 + R9-02/03/04/05A/06 + R10-03..07/10/11 + R11-01..04/06..08 + R12-01..04/06/07）：真实 Daemon IPC + 真实 JSONC Store/`SetPolicyVerifier` 测试覆盖：① 全局开 + 项目 `hostOverrides.pi.cost.enabled=false` 时 `hello` 与 `render` 均零 `CostState` 读盘；② **分宿主并发 CAS、低代际拒绝、单调 `LockedUsage`、ABA 防护与双 Ledger 实例恢复（R01 + F03 + R7-02 + R8-06 + R9-05A + R10-11 + R11-08）**：Pi 同一会话双请求读 `(5,A)` 交错提交 `(6,C)` 与祖先 `(6,B)` 锁内 CAS 拒绝覆盖且失败候选不发布；Codex 同会话双请求 `$1`/`$2` 延迟异步提交、同有效 `H2` 配置下双 Resolver 初始 `ConfigSeq=0 → Q 提交 $1 (ConfigSeq=1) → P 携带 $2 命中 CAS 冲突` 断言校验 `liveHash==H2` 后有界重算成功入账 `$2`、`HasDisk=false` 恢复 ABA 交错（`P 读缺失(c0) → Q 恢复提交 c1 并 Ack → Prune 再次淘汰 → P 提交`，验证 Pi 拒绝返回重同步锚点 `c1`、非 Pi 基于 `c1` 重算成功）及双独立 `CostLedger` 跨实例重试（孤立 `prev="bogus"` 仍拒）；低代际迟到（P 持 `SourceGen=1` 2M vs Q `SourceGen=2` 1M）与同 `SourceGen` `$2→迟到$1→$2` 防回退；L2 租约竞争、无可计费数据、只读/延迟未提交、`CostState.Save` 失败；③ **配置单快照一致、异步策略过期阻断、撤销下调授权与四类跨日谱系矩阵（R8-07 + R9-06 + R10-10 + R11-06 + R12-06 + R12-07）**：（a）阻塞采集器在 `LoadEffective` 与评估间注入 `$10 (H1) -> $6 (H2)` 断言一致为 `$6 (H2)`；（b）双 Resolver + 异步屏障 `H1($10) 入队 → 改 H2($6) 提交 → 迟到 H1 CAS 重试 → 再次 H2`（含初始 `ConfigSeq=0`）断言迟到 `H1` 中止、Ledger 稳守 `$6`；（c）**四类跨日谱系矩阵（R10-10 + R11-06 + R12-07）**：验证全新三摘要 `H0→H1→H2`、配置撤销 `H0→H1→H0`、历史摘要复用 `H0→旧H1→H2` 及**非零初始 `ConfigSeq=1` 的 3+ 条连续队列 `c0(HX) → [c1(Day1,H0,$1), c2(Day1,H1,$2), c3(Day2,H0,$2)]`**（覆盖活跃/归档与四条重放路径），全部断言 Day 1 记满 `$2`、Day 2 记 `$0`；（d）**配置撤销下调授权（R12-06）**：`$6(H0,Tier3) → 未刷盘 $10(H1,Tier4) → 撤销回 $6(H0,Tier3)`（同 `SourceGen`，覆盖活跃与归档，含未刷盘批量回放与先刷后撤两条路径），断言最终 `TotalNano=$6`、`Days`、恢复基线、Ack 与重启后完全一致；④ **版本化淘汰完整恢复、旧账本缺盘多次增量防双算、零金额锚点、锁保护 Prune、旧版全形态断链恢复与归档绑定（R9-02..04 + R10-03..07 + R11-02..04 + R12-03 + R12-04）**：（a）历史锁价淘汰恢复（`1M/100k @ 2/10 = $3` → 14d/256 文件 `Prune` → 目录翻倍 `4/20` → `1.5M/150k` 强断言 **`$6`**，覆盖活跃与归档）；（b）**旧版无恢复字段账本迁移与 `LegacyFloorPending` 多次增量防双算（R11-02 + R12-03）**：基于当前 HEAD 实际结构生成旧账本 JSON，验证升级后 14d/256 `Prune` 保护未回填旧 `CostState` 不被删（目录翻倍精确 `$6` 并回填版本 `1`）；并验证旧 `CostState` 升级前已缺失时的 **`1M ($2) → 0.5M → 1M → 1.5M` 多次恢复（断言精确 `$2 → $2 → $3` 零双算）** 与 **宿主费用先到、Transcript 后到** 两条路径（覆盖活跃、归档与重启），Pi 严禁绕过 Rule 3；（c）Pi `(4,A,Gen2,$3)` → 零金额前进至 `(5,B,Gen2,$3)` → Flush/Ack → `Prune` 删 `CostState` → 重启验证五态且每日费用零膨胀；（d）`CostStateStore.Prune` 用 `SetTestBeforePruneDeleteHook` 注入 14d/256 并发写 pending `c2` 断言不删；（e）**旧版协议断链全形态恢复（R10-06 + R11-04 + R12-04）**：用真实旧版 `Save → ApplyOutboxBatch → AckOutbox` 构造 `CausalProtocolVersion == 0` 磁盘状态，覆盖 **`disk.BoundChannelHost == wm.BoundChannelHost == "relay-a"` 且 `Pending=[c2(prev=c1, relay-a)]`**（单原渠道残留）、**`Pending=[c2(prev=c1, relay-b), c3(prev=c2, relay-a)]`**（混合残留）、单条误 Ack 与配置过期误 Ack 断链，断言一次性隔离重建至 `c0` 并升级为 `CausalProtocolVersion = 1`；同时断言新版 `CausalProtocolVersion == 1` 下同渠道/空渠道 `prev="bogus"` 仍被严格拒绝；（f）空渠道继承与归档首次绑定：`relay-a → "" → relay-a/relay-b` 与 `空渠道 → 归档 → relay-a(0.5x) → Prune → 空渠道 → relay-b`；⑤ **跨配置域与刷盘锁前变更（F01 + R7-01 + R8-05）**：短进程/长驻进程会话 A Day 1 `c0(H1)=$1` + `c1(H1)=$2` → Day 2 同目录会话 B 推进 `H2` → 会话 A 重开 `[c1(H1), c2(H2)]` 断言 Day 1 `$2` / Day 2 `$0`；`SetTestBeforeDiskWriteHook` 注入 `H1->H2` 断言返回空确认前缀且重启无损入账；⑥ **Pi 宿主直报与旧 `CostState` 敏感模型迁移全链路零明文（R11-01 + R12-01 + R12-02）**：（a）真实 Pi 载荷含正常模型 + 含 `sk-ant-dummy123456` 敏感模型键 + 敏感 `thinkingLevel`，逐字节核验 Pi IPC、`CostState`、pending Outbox、活跃与归档账本及 HUD 输出均零明文；（b）预置当前 HEAD 旧 `CostState` 含明文键 `custom/relay-model?token=sk-livekey999999`，覆盖零增量渲染、仅 `AckOutbox` 重写、版本回填、归档与重启恢复，逐字节验证零明文且零重复记账（同时验证 `configOverridesToDomain` 双索引保 `$110` 与敏感模型 `ContextWindow` 覆写准确命中）。
    - **独立存储端口红测**（`internal/adapter/outbound/storage/cache/`，覆盖 R8-02 / R8-03 / R8-04 / R8-05 / R11-07）：
      1. `TestLedgerSessionScopedPersistedPrefixOldRootAndChannelRejection`：① 跨会话同名提交 ID（会话 B 持久化 `"c1"`，会话 A 预置 `c0` 后提交 `"c1"(H1)` 并在 `SetTestBeforeDiskWriteHook` 注入 `H1->H2`，覆盖活跃与归档）断言会话 A `"c1"` 绝不被误 Ack；② 超窗旧根防回退（R8-03）：P 长驻内存持有旧根 `[c1(prev="")]` 未刷，Q 共享同目录持久化至 `c65`（含合法下调修订使金额低于 `c1`），P 执行 Flush 重放 `[c1]`（覆盖活跃与归档），断言 `TotalNano` 不回升、`LastAppliedCommitID` 保持 `c65`、后续 `c66(prev=c65)` 正常入账；③ 64/65 条超幂等窗口重启回放（R7-03）：`c0` 入账后 `c1..c65` 已刷盘未 Ack 重启回放 `[c1..c65]` + `c66` 零重复入账并全量确认，孤立批次仍被拒；④ 直接端口渠道冲突防死锁（R8-05）：`c0(relay-a) -> [c1(prev=c0, relay-b), c2(prev=c1, relay-a)]` 覆盖活跃与归档；⑤ **账本深拷贝与并发 `-race` 隔离（R11-07）**：断言 `PreviewOutboxBatch`/`PreviewSessionCost` 前后真实内存账本（含 `LockedUsage`）深度相等，并并发执行 `PreviewOutboxBatch`、`PreviewSessionCost`、`ApplyOutboxBatch`、`LookupSessionWatermark` 与 `FlushWithContext` 在 `-race` 下零竞争。
      2. `TestCostStateAppendOutboxOver64NoHeadTruncation`（R8-04）：通过公开 `CostStateStore.AppendOutbox` 在磁盘账本仅含 `c0` 时连续追加 `c1..c65`（未刷盘），断言全部 65 条完整保留无截头，随后一次性 `ApplyOutboxBatch` 全量入账无死锁。
    - **独立 Go 红测** `TestPiSameLeafSameRevDifferentLeafTriggersAuthoritativeResync`（覆盖 R04 边界 B + F05）：直接构造 `disk=(5,B), base=(5,A), target=B` 与 `disk=(5,B), base=(6,B), target=B`，断言 `NeedAuthoritativeResync == true`、`SessionRevisionResyncNeeded == true` 且返回权威锚点 `(5,B)`。
    - **独立 TypeScript 红测**（`adapters/pi/__tests__/phase2_telemetry_branch.test.ts`，覆盖 P1-01 + R04 边界 A + F05 + R7-06 + R8-09）：
      1. `test("DaemonClient prewarm on already-connected socket does not throw sendHello across sessions", ...)`；
      2. `test("real DaemonClient does not pollute revision cache before extension generation check on stale normal or resync render responses", ...)`：使用真实 `DaemonClient`（非 mock client）+ 模拟 IPC socket，在 `session_tree` 后分别注入过期**普通成功**响应与过期**重同步**响应，显式调用带参数的 **`client.getLastSessionRevision(sessionId)`** 与 `state.toPayload().branch_proof` 断言双缓存均未被污染，当前代际有效响应才更新双缓存（同时保留既有无 `recordSessionRevision` 方法的 mock client 用例原样通过）。

- [ ] **步骤 2：确认有效红**（以下三条红测命令**分别独立执行**，严禁用 `&&` 短路，逐条记录预期失败）
  - 命令 A（App 红测）：`go test -v -count=1 -run "TestQuotaSplitSlotsTriggerLoadFreshAndAgyBYOMGate|TestDefaultCostDisabledZeroLedgerIOAndThreeContextFixtures|TestInspectCostDisabledExplicitDisplayAndTTFTPreservation|TestCostEnabledTrueAndPiAuthoritativeRule3ResyncRecovery|TestPiSameLeafSameRevDifferentLeafTriggersAuthoritativeResync" ./internal/app`
  - 命令 B（Storage 端口红测）：`go test -v -count=1 -run "TestLedgerSessionScopedPersistedPrefixOldRootAndChannelRejection|TestCostStateAppendOutboxOver64NoHeadTruncation" ./internal/adapter/outbound/storage/cache`
  - 命令 C（TS 红测）：`node --test --test-name-pattern="DaemonClient prewarm|does not pollute revision cache" adapters/pi/__tests__/phase2_telemetry_branch.test.ts`
  预期：命令 A、B、C 均独立返回非零失败（App 缺新门控/CAS/单调 `LockedUsage`/单快照配置摘要/同叶异叶回正；Storage 缺会话隔离持久化索引、旧根防回退、`AppendOutbox` 不断链与渠道检查点；TS 复现 `prewarm` 抛 `sendHello` 异常与 `client.getLastSessionRevision(sessionId)` 在代际校验前已被污染）。

- [ ] **步骤 3：最小实现**
  - 按文件清单修改 `port/{inbound,outbound}.go`、`layout/{redact,segments}.go`、`host/pi/normalizer.go`、`jsonc/store.go`、`cache/{cost_state,ledger,ledger_v2}.go`、`render_service.go`、`cost_resolver.go`、`telemetry_eval.go`、`inspect_service.go`、`tui/inspect.go`、5 语 JSON、`daemon/{protocol,server}.go` 与 `adapters/pi/{client,state,extension}.ts`。
  - 按 T02 既有测试迁移矩阵在真实配置夹具与 `emptyInspect.SetConfigStore(...)` 中显式开启 `cost.enabled: true`，保留全部锁竞争、Outbox、回执与回滚断言。

- [ ] **步骤 4：确认绿并跑无过滤受影响包全测与快检**
  运行：`go test -race -count=1 ./internal/domain/layout ./internal/adapter/outbound/host/pi ./internal/app ./internal/adapter/outbound/storage/jsonc ./internal/adapter/outbound/storage/cache ./internal/adapter/inbound/daemon ./internal/adapter/inbound/mcp ./internal/adapter/inbound/cli ./internal/adapter/inbound/tui ./internal/adapter/outbound/i18n && node --test adapters/pi/__tests__/*.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部受影响包（含 `internal/domain/layout`、`internal/adapter/outbound/host/pi` 与 `internal/adapter/outbound/storage/{jsonc,cache}`）**无过滤全量通过**，5 语键集合一致。

- [ ] **步骤 5：提交**
  `git commit -m "feat(T02): wire capability loading, cost.enabled gating, Inspect disabled state, and Pi authoritative Rule 3 resync"`

红转绿记录：

---

### 任务 3：自适应状态排版核心、材质 3、静默状态、独立 `sandbox` 与统一组内分隔符

**交付与验证**：在纯领域层打通完整的材质 3 与状态自适应 `LayoutIR` 排版：分离配置解析与状态排版（`layoutStateFacts` 覆盖 4 套预设 × 宽/窄/极窄 `<76` × 1族/2族/无配额/空闲/活动）；接入 `EffectivePaddingForWidth`（断点 `110`，窄屏 `1/1`）与 `EffectiveMinGapForWidth`（窄屏 `2`、宽屏 `4`，保留既有 Git `[+2 !3 ↑1]` 方括号使 Claude `HostWidth=76` 完整显示路径/Git/ctx 不提前压缩）；解除 76–109 列窄屏提前强设 `gitCompact`/`stripDetails` 的限制；在 `LayoutIR` 引入 `SegmentNode.CompactGroup` 与单一权威 `layout.InterSegmentSeparator` 覆盖全部测宽、`rowOverhead`（接收段切片）、`rowPlainText`、整行复测、预算分配、淘汰与截断（`truncateSegmentToBudget` 保留 `CompactGroup`），明确 `flow` 左右边界用主分隔符及 Agy 窄屏 `mcp/agents/tasks` 与 `compact` `cache/speed` 分组；实现静默 `renderStatus`、独立 `renderSandbox`、防复活 `renderEnvironment`、无柱 `renderCache`、无 HUD TTFT 统一 `renderSpeed`、`CostEnabled()` 门控 `renderCost` 与基础 `renderQuotaSlot`；同步 5 语紧凑 HUD 短标签、`translator_test.go` 与受 110 断点影响的 `internal/app/phase3_app_test.go`。对应 Spec Requirements：`独立窄屏预设布局`、`独立 sandbox 段`、`第三方 API / 无配额模式自适应右侧 Token 明细`、`默认视觉材质、组内分隔符、路径与 4 预设骨架`（IR 层）、`状态段静默化`、`四端状态栏速率格式统一`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 第 1–3 区（宽 120 / 窄 80 / 极窄 64 / 4 预设 / 订阅 & 3P API / 计费关 & 开 / 运行中 & 空闲 & 待确认），对应 `final-hud-v8-mapping.md` 组件映射第 1、2、3 行（注：组内淡点 `" · "` 在本任务验证 `LayoutIR` 分组与测宽，双发射器真实输出目视核验安排在 T06）。

**文件**：
- 修改：`internal/domain/layout/ir.go`（`SegmentNode` 新增 `CompactGroup string` 字段；导出 `InterSegmentSeparator(prev, next SegmentNode, mainSep string, ascii bool) string`）
- 修改：`internal/domain/layout/metric.go`（默认 `cells=8`/`narrowCells=5`，`both` 格式去括号输出 `42% 420k/1M`）
- 修改：`internal/domain/layout/segments.go`（`renderStatus` 静默常规态仅 `confirm` + 显式 Vim/OutputStyle；`renderSandbox`；`renderEnvironment` 按过滤前 `rc.hasDeclaredSandbox` 决定是否省略沙箱；`renderCache` 默认 `barStyle="none"`；`renderTokens` 按宽/窄/右侧 3P API 态决定是否带 `(in↑ out↓)`；`renderSpeed` 统一 `⚡ <rate> · avg <avg>` / 极窄 `⚡ <N>/s` 无 HUD TTFT；`renderCost` 受 `CostEnabled()` 门控、宽 `$0.48 · 今日 $3.20` / 窄 `$0.48/$3.20` / 极窄 `$0.48`；完善 `renderQuotaSlot` 分派 `"quota:primary"` / `"quota:secondary"`）
- 修改：`internal/domain/layout/builder.go`（空主题回退分隔符 `builder.go:42` 同步改为 `"  "`；`layoutStateFacts` + `resolveAdaptivePresetRows` 覆盖 4 预设全状态矩阵，并为活动组 `tools/agents/tasks`、底行左 `mcp/environment`、Agy 窄屏 `mcp/agents/tasks`、窄屏 `cache/tokens` 与 `compact` `cache/speed` 标注 `CompactGroup`；接入 `EffectivePaddingForWidth` 与 `EffectiveMinGapForWidth`；窄屏路径上限 `24`、极窄 `<76` 档位；窄屏初始化不再提前强开 `gitCompact`/`stripDetails`；`segmentsVisibleWidth`/`rowOverhead(left, right, ...)`/`rowPlainText`/`rowEffectiveWidth`/预算分配/截断全链路统一走 `InterSegmentSeparator` 且 `truncateSegmentToBudget` 保留 `CompactGroup`，`flow` 模式左右边界始终用 `mainSep`；更新 `l5aDropOrder`/`l5cDropOrder` 含 `sandbox`/`quota:primary`/`quota:secondary`）
- 修改：`internal/app/preview_service.go`（**前移基础静态 `sampleState` 更新至 T03**，解决 T03/T04/T06 视觉自查前置依赖：去除固定 `VimMode: "N"`、更新路径为 `~/workspace/agent-hud`、上下文 `420k/1M`、标准 Git 样例不含额外 `+48 -12`、Claude/Pi `SandboxKnown=false`、Codex 空闲无工具样例；具名 MCP 样例在 T05 补齐，动态预览 `motion.go` 留在 T07）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（更新紧凑 HUD 短标签 `hud.ctx="ctx"`、`hud.q5h="5h"`、`hud.q7d="7d"`）
- 修改：`internal/adapter/outbound/i18n/translator_test.go`（同步新紧凑标签与静默状态断言，保留诊断语、外部语言包回退与 80 列东亚宽校验）
- 测试：`internal/domain/layout/adaptive_layout_ir_test.go`（新建，纯 `LayoutIR` 断言，**绝不导入 `internal/adapter`**），`internal/adapter/inbound/mcp/` 空帧测试与 `internal/app/` `RenderFallback` 空帧测试；**T03 既有测试迁移矩阵**（全部在 T03 同步迁移并保持原核心保护断言，`ExplicitWideRows=true` 夹具已于 T01 前移置位）：
  - `internal/domain/layout/metric_test.go:54-74,134-160`（同步 `10% (100k/1M)` -> `10% 100k/1M`、`? (?/200k)` -> `? ?/200k`、`0% (0/200k)` -> `0% 0/200k`，保留正交格式与缺分母回退检查）；
  - `internal/domain/layout/builder_test.go:148-255`（分隔符辅助函数改用 `InterSegmentSeparator`；更新无 HUD TTFT、显式 `Cost.Enabled=true` 估算费用前缀与新窄屏速率格式；**230–255**：按原型 H:917–929 同步无配额 `compact` 宽屏展示 `speed`，`minimal`/`zen` 仍断言不输出 `speed`）；
  - `internal/domain/layout/polish_fixes_test.go:66-145`（同步去括号倒计时、Agy 分行与窄屏多行，保留 effort 去重与弱色断言）；
  - `internal/domain/layout/phase3_layout_test.go:119-212,215-268,361-430`（分隔符辅助函数改用 `InterSegmentSeparator`；**119–212 L1/L2 回归用例**：因 `status:"ready"` 静默化减 10 列，延续 T01 已锁定的 `ExplicitWideRows=true`/`Separator=" │ "` 并加锁 `PaddingLeft/Right=2`/`Cost.Enabled=true`，将测试宽度同步调至 `140/102/88`、整行宽度断言同步调至 `104->94` 与 `93->83`，精确保持 `availPathCols=18` 与 `4<8` 原触发边界；**215–268 默认边距收缩用例**：同步窄屏默认 `1/1` 几何 `23->1/1/21`、`24->1/1/22`、`100->1/1/98` 并增 `110->2/2/106` 宽屏检查，`269-289` 极窄单行与 `292-312` VS16 已于 T01 显式置 `ExplicitWideRows=true`；361–430 同步窄屏 `MinGap=2` 与新自适应排布）；
  - `internal/app/context_accuracy_test.go`（L90/206/261/286/386/421/447/473/498/553/621/682/702/718：括号 `(used/limit)` 同步为 `used/limit`，保留全部上下文精度与来源断言）；
  - `internal/app/phase3_app_test.go:143-178`（100 列验证窄屏 1 空格缩进 `w<=99`，新增 110+ 宽屏 2 空格缩进检查）；
  - `internal/adapter/outbound/emitter/ansi/emitter_test.go:244-361`（延续 T01 已完成的 `94-132` 主题双空格与单行显式标记，本任务同步 100 列窄屏 1 空格缩进与新窄屏多行位置，保留零超宽与 SGR 不变量）

**接口**：
- 消费：`T01` 全部配置接口
- 产出：
  - `SegmentNode.CompactGroup string` 与 `layout.InterSegmentSeparator(prev, next SegmentNode, mainSep string, ascii bool) string`
  - `layoutStateFacts`（`QuotaFamilyCount`, `HasQuota`, `HasTools`, `HasAgents`, `HasTasks`, `HasSpeed`, `HasSandbox`, `HasCost`, `HasTokens`, `HasCache`）
  - `renderSandbox(rc renderCtx) (SegmentNode, bool)`、`renderQuotaSlot(slot string, rc renderCtx) (SegmentNode, bool)`
  - 更新后的 `(*Builder).Build`（纯 `LayoutIR` 产出，含完整宽度矩阵守卫）与 T03 基础静态 `sampleState`

- [ ] **步骤 1：写失败测试**（新建 `internal/domain/layout/adaptive_layout_ir_test.go`，严格纯领域零 `adapter` 导入）
  - `TestFourPresetsWideNarrowTinyMatrixAndUnisegWidth`（覆盖 A20 + P1-08 + F06 + Scenarios `80 列与 Claude 76 列窄屏切换独立多行布局且按原型逐预设逐状态保必保核心`、`极窄 60..75 列与 1..45 列渐进降级零超宽零悬空`）：遍历 `full`/`compact`/`minimal`/`zen` × 订阅/3P API × 运行中/空闲态 × `1, 2, 4, 8, 12, 16, 19, 20, 21, 22, 23, 24, 45, 60, 64, 75, 76, 79, 80, 81, 99, 100, 109, 110, 111, 120` 列（含 Claude `HostWidth=76` 标准样例、中/英文、运行中/空闲/待确认），严格按 `final-hud-v8/index.html` 逐预设逐状态真值表断言必保核心与行数（含 `full` 无配额空闲态窄屏为 **3 行**、运行中 4–5 行；`full` 80/76 标准样例保努力度、路径不压缩、Git `[+2 !3 ↑1]`、`420k/1M`、倒计时、`avg`；`compact` 窄屏双族保 `cache·speedShort`/`quota:primary` 与 `活动或mcp`/`quota:secondary`，单族保 `quota:primary | speedShort`，无配额运行中保 `cache·tokShort | sandbox+speed`、无配额空闲 2 行；`minimal` 窄屏仅保 Row 1 `[status, model | ctx]` + Row 2 `[path, git | quota:primary 去倒计时 或 cost/duration]`；`zen` 仅保模型与 ctx），`<76` 启用极窄档，所有行按 `uniseg`（`⚡`=2 列）严格 `<= HostWidth`、零悬空分隔符。
  - `TestSandboxBeforeSpeedAndHideResurrectionGuard`（覆盖 A05 + Scenario `Agy 与 Codex 底行右展示沙箱于速率前，隐藏与老配置兼容无回弹`）：验证默认 `full` 底行右 `sandbox + speed`、老自定义仅 `environment` 仍输出沙箱、同时声明 `environment`+`sandbox` 且窄屏 `hideSegments:["sandbox"]` 时沙箱不复活。
  - `TestThirdPartyAPIPromotesTokensOnlyOnBuiltinPresets`（覆盖 A03 + P1-02 + Scenario `Claude 3P API 与 Agy BYOM 自动填充 Row 2 右侧 Token 明细且尊重显式行`）：验证内置 `full` 无配额时宽屏 Row 2 右升 `tokens (in↑ out↓)`；`ExplicitWideRows=true` 即使行内容与预设相同也不改写；显式 `layout.rows` 含 `custom:project` 且提供 `state.Custom["project"] = "core"` 时 80 列正常渲染该自定义段。
  - `TestStatusSilentUnlessConfirmAndEmptyFrame`（覆盖 A18 + Scenario `运行与空闲态静默、待确认态亮起且纯静默布局安全返回空帧`）：验证 `working`/`ready` 无 `status` 段、`confirm` 输出 `⚠ 待确认 (+1)`/`⚠ CONFIRM (+1)`；仅 `[["status"]]` 静默配置返回 `len(ir.Rows)==0`。
  - 跨层合法空帧端到端红测（从 T06 前移至真正交付 `status` 静默化的 T03，关闭 R9-08）：① `internal/adapter/inbound/mcp/` 新增 `TestMCPSilentStatusEmptyFrame`（验证仅 `[["status"]]` 静默布局下 MCP `PrepareRender` 产出合法 `"null"` 获胜帧且不复活旧缓存）；② `internal/app/` 新增 `TestRenderFallbackSilentStatusEmptyFrame`（预热 `lastKnownProfile` 仅 `[["status"]]` 验证 `RenderFallback` 产出合法空帧，并保留冷启动零磁盘读取约束测试）。
  - `TestCompactGroupSeparatorWidthTruncationAndFlowBoundary`（覆盖 P1-R3）：验证 3 个紧凑段精确计 2 个 3 列淡点分隔符（而非 2 个 2 列主分隔符）、`truncateSegmentToBudget` 截断后保留 `CompactGroup`、`flow` 模式左右边界使用 `mainSep`、Agy 窄屏 `mcp/agents/tasks` 与 `compact` `cache/speed` 正确分组、首/中段隐藏无悬空 `" · "`、显式 `theme.separator` 保留。
  - `TestSpeedZeroHUDTTFTAndCostDisabledKeepsGitStashDollar`（覆盖 P2-03 + Scenario `四宿主状态栏速率格式一致` IR 层）：验证 `Speed` 含 `TTFTMs=310` 时 IR 文本不含 `TTFT` 且为 `⚡ 74 tok/s · avg 62`；`CostEnabled()==false` 时 IR 不含 `ID=="cost"` 段但 Git `Stashed:2` 仍输出 `$2`；`CostEnabled()==true` 覆盖 `$`/`¥`/`both`。

- [ ] **步骤 2：确认有效红**（以下三条红测命令**分别独立执行**，严禁 `&&` 短路，关闭 R9-08）
  - 命令 A：`go test -v -count=1 -run "TestFourPresetsWideNarrowTinyMatrixAndUnisegWidth|TestSandboxBeforeSpeedAndHideResurrectionGuard|TestThirdPartyAPIPromotesTokensOnlyOnBuiltinPresets|TestStatusSilentUnlessConfirmAndEmptyFrame|TestCompactGroupSeparatorWidthTruncationAndFlowBoundary|TestSpeedZeroHUDTTFTAndCostDisabledKeepsGitStashDollar" ./internal/domain/layout`
  - 命令 B：`go test -v -count=1 -run TestMCPSilentStatusEmptyFrame ./internal/adapter/inbound/mcp`
  - 命令 C：`go test -v -count=1 -run TestRenderFallbackSilentStatusEmptyFrame ./internal/app`
  预期：命令 A、B、C 均独立返回非零失败（旧窄屏强开 `stripDetails`、仍出 `⚙ WORKING`/`● READY` 致纯 `status` 布局非空、仍出 HUD `TTFT`、`CompactGroup`/`InterSegmentSeparator` 尚未存在）。

- [ ] **步骤 3：最小实现**
  - 按文件清单更新 `ir.go`、`metric.go`、`segments.go`、`builder.go`、`preview_service.go`（基础静态样例）、5 语 JSON，并完成 T03 既有测试迁移矩阵全部 7 处更新。

- [ ] **步骤 4：确认绿并跑无过滤受影响包全测与快检**
  运行：`go test -race -count=1 ./internal/domain/... ./internal/adapter/outbound/i18n ./internal/adapter/outbound/emitter/ansi ./internal/app ./internal/adapter/inbound/mcp ./internal/adapter/inbound/cli` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部受影响包（含 `internal/adapter/inbound/mcp`）**无过滤全量通过**，彻底消除过滤假绿，领域层零违规导入。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host claude --width 120`、`--width 80`、`--host pi`、`--host codex --width 120`、`--width 80`，对照 `spec/assets/final-hud-v8/index.html` 核对材质 3 进度条、无 `⚙ WORKING`、默认关计费、`sandbox` 位置与 76/80 列不超宽（组内淡点 `" · "` 的 ANSI / Codex `UiTree` 真实发射在 T06 闭环并目视核验）。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T03): implement adaptive state layout matrix, unified compact-group separator, silent status, and sandbox"`

红转绿记录：

---

### 任务 4：Agy 精确窗口匹配、双族配额共享降级收敛、L5b 能力化、缺桶/非标准窗口与 `formatQuotaReset`

**交付与验证**：将多族配额（`quota:primary` + `quota:secondary`）升级为共享降级单元与窗口语义对齐器，并消除 Agy Normalizer 非标准窗口提前丢失缺陷（关闭 P1-06）：`host/agy/normalizer.go` 与 `layout/segments.go` 改用精确窗口标识匹配（防止 `strings.Contains` 误将 `gemini-15h`/`3p-25h`/`gemini-17d` 归一化为 `gemini-5h`/`3p-5h`/`gemini-weekly` 并在仲裁阶段被错误合并）；L5b 改按配额能力识别（`quota`/`quota:primary`/`quota:secondary`）使 `compact` 窄屏同行 `quota:primary + speed` 命中保护；双族配额对齐二次渲染后重新测宽并在有限步数（`<=3`）内收敛保证零超宽；按窗口语义（`5h`/`7d`）用 `uniseg` 实宽对齐，缺末桶（如仅 `5h` vs `5h+7d`）不伪造尾随空格而自然右齐平；完整保留 Pi（`req`/`tok`/`limit`）与 Codex/Agy 非标准窗口标签与数据；引入 `formatQuotaReset` 保留 `2d4h` 精度。对应 Spec Requirement：`Agy 多族配额双行共享降级右对齐与行末零尾空（quota:primary / quota:secondary）`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的 Agy 官方订阅（运行中 / 空闲态 / 高水位告警 × 120 列 & 80 列），对应 `final-hud-v8-mapping.md` 组件映射第 4 行；核对宽屏 Row 2/3 右、窄屏 Row 3/4 右 `Gemini` 与 `3P` 垂直齐平、零尾空、80 列无柱零超宽。

**文件**：
- 修改：`internal/adapter/outbound/host/agy/normalizer.go`（`normalizeQuotaID` 改用精确标识/分词匹配，彻底避免 `gemini-15h`/`3p-25h`/`gemini-17d` 被误匹配为 `5h`/`7d`，保留 `host/agy/normalizer_test.go:10-35` 标准窗口兼容性）
- 修改：`internal/domain/layout/segments.go`（新增 `formatQuotaReset(sec int64) string`；同步采用精确窗口标识匹配；完善 `quotaAlignSpec` 按窗口槽位 `5h`/`7d` 与最终 `uniseg` 可见宽对齐，支持缺 reset、缺末桶零尾空自然右齐平、`LeftText`，并原样保留 Pi `req`/`tok`/`limit` 与 Codex/Agy 非标准窗口标签与数值；保留单槽 `quota` 向后兼容）
- 修改：`internal/domain/layout/builder.go`（L5b 改用 `hasQuotaSegmentNode(leftSegs, rightSegs)` 识别全部配额槽；当两行分别承载 `quota:primary` 与 `quota:secondary` 时，在共享降级 `sharedQuotaMode` + `quotaAlignSpec` 二次渲染后重新测宽并执行 `<=3` 步有界降级收敛，保证两行一致且严格 `<= contentWidth`）
- 测试：`internal/domain/layout/quota_split_align_test.go`（新建，纯 `LayoutIR` 断言，零 `adapter` 导入）、`internal/adapter/outbound/host/agy/normalizer_test.go` 与 `internal/app/` 混合窗口（stdin → 仲裁 → IR）集成测试；**T04 既有测试迁移**：`internal/domain/layout/phase3_layout_test.go:548-585`（其自定义行已于 T01 置 `ExplicitWideRows = true`，本任务保留全部会话时长去噪断言 `<=0/1..59/>=60` 并将配额 `ResetInSec=45` 断言由 `"(0m)"` 同步为 `"<1m"`）

**接口**：
- 消费：`T03` 的 `Builder.Build` 与 `renderQuotaSlot`
- 产出：
  - 精确窗口匹配的 `host/agy/normalizer.go` 与 `segments.go`
  - `formatQuotaReset(sec int64) string`（`<60s -> <1m` / `XhYm` / `XdYh` / `Xd`）
  - 共享降级有限收敛与窗口语义对齐的 `quotaAlignSpec`、`hasQuotaSegmentNode` 与 `renderQuotaSlot`

- [ ] **步骤 1：写失败测试**
  - `internal/domain/layout/quota_split_align_test.go`：`TestAgyDualRowQuotaSharedDegradationConvergenceAndEdgeWindows`（覆盖 A08/A09 + P1-R6）：
    - 120 列：断言 `Gemini` 在正文 Row 2 右、`3P` 在正文 Row 3 右，`5h`/`7d` 窗口列宽与末项对齐，布局零尾随空格；`ResetInSec = 2*86400 + 4*3600` 渲染 `2d4h` 而非 `2d`。
    - 80 列：断言 `Gemini` 在正文 Row 3 右、`3P` 在正文 Row 4 右，均为无柱纯百分比 + 倒计时且跨行对齐、零尾空；单族 Codex 宽屏 3 行、窄屏 4 行。
    - 不对称压力与二次复测收敛：Row 3 左挂超长工具触发降级，以及对齐补宽后恰好越过 `contentWidth` 的边界宽度，验证 `<=3` 步内收敛、两行格式一致且严格 `<= HostWidth`。
    - L5b 保护：`compact` 窄屏同行 `quota:primary` + `speed` 紧宽度时命中 L5b，配额优先切纯百分比以保住 `speed`。
    - 缺桶与非标准窗口：一族无 reset（`ResetInSec=0`）、一族仅 `5h` vs 另一族 `5h+7d`（零尾空自然右齐平）、含 `LeftText`、Pi `req`/`tok`/`limit` 桶、Codex/Agy 非标准桶标签均完整保留无错位；老单槽 `quota` 向后兼容。
  - `internal/adapter/outbound/host/agy/normalizer_test.go`（`TestAgyNonStandardQuotaWindowPreservation`）+ `internal/app/` 集成测试（`TestAgyMixedQuotaWindowNormalizerArbitrationToIR`，覆盖 P1-06）：真实 Agy stdin 含混合窗口 `gemini-5h`、`gemini-15h`、`3p-25h`、`gemini-17d`，验证经 `Normalizer -> RenderService 仲裁 -> LayoutIR` 全链路不被错误合并丢失，且标准窗口兼容测试继续全绿。

- [ ] **步骤 2：确认有效红**（以下三条红测命令**分别独立执行**，不短路，关闭 R8-11）
  - 命令 A：`go test -v -count=1 -run TestAgyDualRowQuotaSharedDegradationConvergenceAndEdgeWindows ./internal/domain/layout`
  - 命令 B：`go test -v -count=1 -run TestAgyNonStandardQuotaWindowPreservation ./internal/adapter/outbound/host/agy`
  - 命令 C：`go test -v -count=1 -run TestAgyMixedQuotaWindowNormalizerArbitrationToIR ./internal/app`
  预期：命令 A、B、C 均独立失败（`gemini-15h` 被误归一为 `gemini-5h` 并在仲裁中错合、L5b 仅认字面 `"quota"`、不对称行错位、`2d4h` 被截成 `2d`）。

- [ ] **步骤 3：最小实现**
  - 在 `host/agy/normalizer.go` 与 `segments.go` 实现精确窗口匹配、`formatQuotaReset`、窗口语义对齐、缺末桶零尾空与非标准窗口保真；在 `builder.go` 实现 `hasQuotaSegmentNode` L5b 与 `<=3` 步有界共享降级收敛。

- [ ] **步骤 4：确认绿并跑无过滤受影响包全测与快检**
  运行：`go test -race -count=1 ./internal/domain/layout ./internal/adapter/outbound/host/agy ./internal/app` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部受影响包**无过滤全量通过**。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host agy --width 120` 与 `--width 80`（中/英文），对照 `spec/assets/final-hud-v8/index.html` 的 Agy 宽/窄屏，核对双行右缘齐平、零尾空与行号一致。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T04): fix Agy exact window matching, add bounded dual-family quota convergence, L5b capability, and formatQuotaReset"`

红转绿记录：

---

### 任务 5：全四端具名 MCP、Hook/Cursor/Pi 防 ID 旁路、嵌入式密钥修复与 Pi 满载错态保活

**交付与验证**：打通全四端具名 MCP 端到端数据链路并彻底封堵所有持久化与嵌入式密钥泄露旁路（关闭 P0-02、F02、F05、R05、F04 与 P2-01）：持久化仅存有界 `UsedServers`/`ConfiguredServers`，运行中与报错 MCP 名称结合当前时钟与 `ActivityRetentionSec` 动态派生防永久亮红；修复 Go `redact.go:14` 与 TS `adapters/pi/state.ts:28` 下划线内嵌密钥（如 `mcp__sk-ant-dummy123456__find`）漏脱敏缺陷；在 Hook 入口（`hook_service.go` 含 `ToolID`/`AgentID`）与持久化全部三条路径（`hook_store.go` `Apply`/`LoadFresh`/`CommitMatchedInvocations` 覆盖 `ActiveTools`/`ActiveAgents[].ID`/`CompletedEvents`/`Tombstones`）及 `activity_merge.go` 共用同一幂等规范化调用 `layout.SanitizeToolCallID`；在 `transcript/cursor.go` 用保留前缀 `__hud_anon:<seq>` 彻底隔离外部与内部匿名 ID 命名空间，并通过基于原始工具名派生的无明文 `AnonToolCorrKey`（`k-<12hex>`）持久化关联队列无损配对（支持 Cursor 重载，无名结束仅在唯一运行匿名调用时保守闭合），在 `transcript/anchor.go` + `collector.go` + `port.ConditionalStagingCacheStore` + `cache/staging_cache.go` + `swr_coordinator.go` 落地独立等 Offset 校验 `verifyZeroDeltaSanitize` 与实际落盘时点锁复验（Inspect 只读与未提交 `PrepareRender` 零写盘且不污染 SWR 新鲜缓存）；保留旧 Pi 权威 `ServerCount` 不被不完整 `.mcp.json` 子集覆盖；Pi 独立保活 60s 内 MCP 报错并在 6 条 `tools[]` IPC 满载（含 6 条 `running`）时固定预留至多 2 槽给最新 MCP 报错，最终由 Go 端按生效 `activityRetentionSec`（`0..60s`）权威判定过期；补全 `preview_service.go` 具名 MCP 静态样例与 `v2_render_activity_quota_test.go:514-537` 迁移。对应 Spec Requirement：`具名 MCP 服务器状态全链路采集、动态过期、防 ID 旁路（含 Hook/旧缓存）与双层脱敏`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的「运行中」（Agy/Pi `▸ mcp:codegraph`、Claude `mcp:context7, blender` / 窄 `mcp:context7 +1`、Codex `mcp:blender`）与「待确认 + MCP 错」（`⚠ mcp:blender err`），对应 `final-hud-v8-mapping.md` 组件映射第 5 行。

**文件**：
- 修改：`internal/domain/hud/state.go`（`MCPInfo` 新增有界 `UsedServers`, `ConfiguredServers []string`；新增 `CloneMCPInfo`；`CanonicalState` 新增只读非序列化输入提示 `PersistedSourceGen uint64 \`json:"-"\`` 供 Cursor 淘汰后代际续接使用，关闭 R10-08）
- 修改：`internal/domain/layout/redact.go`（修复 `reAPIKeys` 去除对 `_` 失效的 `\b` 以可靠脱敏 `mcp__sk-ant-dummy123456__find`；新增 `RedactMCPServerName`、`AnonToolCorrKey(rawToolName string) string`（派生无明文 `k-<12hex>` 关联键）、**`EncodeCorrelationID(rawID string) string`**（始终对外部原始关联 ID 派生确定性不透明 `cid-<16hex>`，**严禁按字符串形状跳过编码**，彻底消除 `x` 与 `EncodeCorrelationID(x)` 碰撞，关闭 R10-02）、**`SanitizeModelIdentifier(raw string, kind string) string`**（常规干净模型/提供方原样保留保定价可用性，含敏感模式转确定性不碰撞 `redacted-model-<12hex>` / `redacted-provider-<12hex>` 防两敏感模型合并 `ModelUsage`，关闭 R10-01）与 `SanitizeToolCallID(rawID string) string`：干净非保留前缀 ID 保留原值用于跨源去重，撞内部前缀 `__hud_anon:` 的外部 ID 转 `ext-<12hex>`，含敏感模式 ID 转确定性 `call-<12hex>`）
- 修改：`internal/app/hook_service.go`（`parseClaudeHookAllowlist`/`parseAgyHookAllowlist` 入口即对 `ToolID` **与 `AgentID`** 调用 `layout.SanitizeToolCallID`）
- 修改：`internal/adapter/outbound/storage/cache/hook_store.go`（在 `Apply`（去重/墓碑前）、`LoadFresh`（读旧 sidecar）与 `CommitMatchedInvocations`（重写旧 sidecar，`244-270,377-393`）三条路径共用同一幂等规范化函数，统一覆盖 `ToolID`、`AgentID`、`ActiveTools`、`ActiveAgents[].ID`、`CompletedEvents` 与 `Tombstones` 键，严格保留 `hook_store_test.go:53-85` 乱序防复活语义）
- 修改：`internal/adapter/outbound/collector/workspace/collector.go`（`cachedWorkspaceInfo` 存排序脱敏且过滤 `agent-hud` 的 `MCPServerNames []string`，写入前脱敏并填 `state.MCP.ConfiguredServers`）
- 修改：`internal/port/outbound.go`、`internal/adapter/outbound/storage/cache/file_cache.go`、`internal/adapter/outbound/collector/transcript/anchor.go`、`internal/adapter/outbound/collector/transcript/cursor.go`、`internal/adapter/outbound/collector/transcript/claude_speed.go`、`internal/adapter/outbound/collector/transcript/codex_speed.go`、`internal/adapter/outbound/collector/transcript/collector.go`、`internal/adapter/outbound/storage/cache/staging_cache.go` 与 `internal/app/swr_coordinator.go`：
  - `port/outbound.go`：新增两个非破坏性可选扩展接口与冲突哨兵错误 —— `LockedCacheStore`（`WithEntryLock(bucket, key string, fn func(locked port.CacheStore) error) error`，向临界区传入受限当前条目句柄，提供跨实例/跨进程条目级互斥）、`ConditionalStagingCacheStore`（`StageConditional(bucket, key string, previewBytes []byte, commitFn func(ctx context.Context) error)`，保留 staging 读己之写语义同时将复验落盘延后至 `Commit`）以及 `ErrStagedCommitConflict`（供竞争落败的暂存 Cursor 提交向 `RenderService` 明确回报，关闭 R9-05 路径 B），确保 `transcript` 采集器只依赖 `port` 而不导入 `storage/cache`（守住六边形边界）；
  - `cache/file_cache.go`（关闭 R7-04 / R8-08）：为 `FileCache` 增加分片锁 `[32]sync.Mutex` 并实现 `port.LockedCacheStore.WithEntryLock`，严格执行全局唯一锁序 **`L2 共享租约 → 同键条带互斥锁 → 条目 `.lock` 文件锁`**；临界区内受限句柄直接以 `writeAtomic0600` 写当前条目（不重入条带/文件锁、不在条目临界区内调用 `maybePruneLocked()`），将自动清理 `maybePruneLocked()` 移至释放条目锁之后执行（杜绝多键锁序反转或条带自锁）；同时 `pruneOlderThanLocked` 清理 `transcript` 文件时必须先按同一锁序获取物理条目锁、在锁内重新 `Lstat` 校验文件身份与过期时间后再 `Remove`，彻底阻断 Prune 删除刚提交的新 Cursor；
  - `anchor.go`：`ScanCandidate` 新增 `NeedsSanitizeRewrite bool` 与 `PersistedSourceGen uint64`；新增独立等 Offset 校验 `verifyZeroDeltaSanitize`（`BaseSourceGen == disk.SourceGen && ProbeOffset == disk.Offset && isCursorContinuousWithFile`），完整保留 `verifyFiveWayIncremental` 的 `ProbeOffset > disk.Offset` 严格递增规则与 `phase2_transcript_test.go:155-229` 并发保护；
  - `cursor.go`、`claude_speed.go` 与 `codex_speed.go`（关闭 R8-01 / R9-01 / R10-01 / R10-02 / R11-05 / R12-05）：`CursorState` 增 **`CorrelationEncodingVersion int`**（当前 `= 1`）、**`SourceGenUnanchored bool`** 与 **`UnanchoredSawRebuild bool`**（仅在 `!hasDisk && cand.PersistedSourceGen == 0` 停计费重建时置 `SourceGenUnanchored = true`；停计费期间若再次发生不连续全量重建保持 `SourceGenUnanchored = true` 并置 `UnanchoredSawRebuild = true`，经重开校准后两标记一并清 `false`）、有界 16 项 `MCPUsedServers []string`、单调 `AnonToolSeq uint64` 与持久化有界关联队列 `AnonQueues map[string][]string`、同步更新 `clone()`；非空外部工具 ID 走 `SanitizeToolCallID` 与内部前缀 `__hud_anon:` 严格命名空间隔离（真实外部 ID `anon-1` 绝不碰撞）；空 ID 匿名调用分配 `__hud_anon:<seq>` 并按 `AnonToolCorrKey`（`k-<12hex>`）入队 FIFO（支持 Cursor 重载），无名结束仅在恰有唯一运行 `__hud_anon:*` 调用时保守闭合；**Codex `TurnOpenTools` 共享脱敏（R8-01）**：让 `applyCodexRolloutEvent` 返回本次解析/分配后的脱敏或不透明调用 ID，由 `codex_speed.go` 的 `applyCodexRolloutEventV3` 复用该结果作为 `st.TurnOpenTools` 键（严禁写入原始 `CallID`/`Name`）；**无形状跳过的版本化关联 ID 编码（R9-01 / R10-02）**：外部原始 ID 入口始终走 `layout.EncodeCorrelationID` 覆盖 `ClaudeTrack.{APIRequests,APIRequestOrder,Messages,MessageOrder,Aliases(k+v),Key}` 及 `Codex.{SeenResponseIDs,SessionMetaID,CurrentTurnID}`（仅在 `CorrelationEncodingVersion < 1` 加载旧 Cursor 时一次性迁移并升级版本为 `1`，彻底杜绝 `x` 与 `EncodeCorrelationID(x)` 碰撞）；**全可控文本字段脱敏（R10-01）**：对 `LatestModel`/`LatestEffortModel`/`ModelUsage` 键/`AgyStepResponses[].Model`/`claudeTrackedMsg.Model`/`Codex.CurrentModel` 调用 `SanitizeModelIdentifier(raw, "model")`（Agy 在脱敏前先完成 `SawBYOM` 判定），对 `Codex.ModelProvider` 调用 `SanitizeModelIdentifier(raw, "provider")`，对非白名单敏感 `LatestEffort` 调用 `RedactSensitive`，旧 Cursor 清洗与 `NeedsSanitizeRewrite` 穷尽覆盖上述全部字段与 `CorrelationEncodingVersion < 1`（保留 `phase2_transcript_test.go:255-375` 去重、TTFT 与 `Union(gen) \ Union(tool)` 速率一致性）；
  - `collector.go`、`staging_cache.go`、`swr_coordinator.go` 与 `render_service.go`（关闭 F04/R05/R7-04/R8-08/R9-05B/R10-08/R10-09/R11-05/R12-05）：`swr_coordinator.go` 同步在 `cloneCanonicalState` 深拷贝 `MCPInfo` 切片，且**未提交的 `PrepareRender` 不向 `SWRCoordinator` 提前发布新鲜缓存项**（防 1 秒内后续可写 `Render` 绕过迁移）；Inspect 只读（`ReadOnlyCacheStore`）与未提交 `PrepareRender` 严格零写盘；**Cursor 淘汰代际续接与停计费/二次重建校准（R10-08 / R11-05 / R12-05）**：当 `effProfile.CostEnabled()` 时 `RenderService` 从 `CostState`/`LedgerSessionReader` 读取会话既有代际写入 `state.PersistedSourceGen` **并明确透传至 `cloneStateForCollector`**（计费关闭时零读盘、`PersistedSourceGen=0`）；`Collector.CommitCandidate` 明确覆盖四类未锚定转换 —— ① `!hasDisk` 全量重建：`PersistedSourceGen > 0` 设 `next.SourceGen = max(1, PersistedSourceGen)` + `SourceGenUnanchored=false`，`PersistedSourceGen == 0` 设 `SourceGen=1` + `SourceGenUnanchored=true`；② **`hasDisk && disk.SourceGenUnanchored && CandidateFullRebuild`（关闭 R12-05）**：若仍停计费（`PersistedSourceGen == 0`），正常递增 `disk.SourceGen+1` 且**继续保持 `SourceGenUnanchored=true` 并置 `UnanchoredSawRebuild=true`**；若已重开计费（`PersistedSourceGen > 0`），经 `verifyFullRebuild` 证明文件确已不连续替换后直接设合法重建代际 **`next.SourceGen = max(disk.SourceGen, PersistedSourceGen) + 1`** 并清 `SourceGenUnanchored=false`、`UnanchoredSawRebuild=false`（授权全量重算）；③ 重开计费且 `hasDisk && disk.SourceGenUnanchored` 命中连续增量或 `NoChange`：在 `WithEntryLock` 与文件连续性校验通过后一次性校准，若 `disk.UnanchoredSawRebuild == true` 则提升为 `max(disk.SourceGen, PersistedSourceGen) + 1`（授权全量重算），否则提升为 `PersistedSourceGen`（保持增量锁价），并清除两标记；④ 真正已锚定的迟到 `Gen1`（`SourceGenUnanchored == false`）绝不校准且仍被低代际守卫拒绝，普通增量亦绝不随意自增代际；`StagingCacheStore` 实现 `port.ConditionalStagingCacheStore`，将 `PrepareRender` 下的普通增量、全量重建与零增量清洗全部通过 `StageConditional` 保留读己之写语义（保障 `LoadAgySteps` 与 `staging_cache_test.go:80-113`），并将最终复验与落盘延后至 `StagingCacheStore.Commit` 经底层 `WithEntryLock` 执行；**全错误路径暂存提交门控（R9-05B / R10-09）**：对变更用量的暂存 Cursor 提交跟踪显式结果 `cursorOutcome`（仅在 `commitFn` 于锁内真正持久化成功或确认等价有效状态时置 `committed`），在 `RenderService.deferredCommits` 中，凡 `stSnap.Commit` 因竞争冲突（`port.ErrStagedCommitConflict`）、锁超时、写盘 I/O 失败或前序缓存条目报错提前中止导致 `cursorOutcome != committed` 时，一律跳过依赖该 Cursor 的 `CostResolver.CommitCandidate`（且非冲突错误照常经 `PersistenceErrorRecorder` 记录真实 I/O 故障）；直接可写路径若竞争落败亦以获胜磁盘 Cursor 回填 `state`，严禁落败候选驱动计费。
- 修改：`internal/app/render_service.go`（更新 `mergeCollectorResult` 合并 `ConfiguredServers` 与 `UsedServers`（去重截断至 16）：Pi 宿主 `ConfiguredServers` 优先于 workspace；**若宿主（如旧版仅计数 Pi 载荷）已上报权威 `ServerCount > 0` 且未提供 `ConfiguredServers` 且 `.mcp.json` 数量少于宿主 `ServerCount`，则保留宿主权威计数不被 `.mcp.json` 子集覆盖**，保持 `provider_quota_and_dynamic_custom_test.go:139-173` 原样通过）
- 修改：`internal/app/activity_merge.go`（从 Hook MCP 活跃/已完成记录提取脱敏服务器名更新有界 `UsedServers`，对工具 ID 统一用 `SanitizeToolCallID` 保持跨来源与 tombstone 去重一致；活跃与错误态均保持由最终 `state.Tools` 驱动）
- 修改：`internal/adapter/outbound/storage/cache/session_snapshot.go`（`cloneSessionSnapshot` 深拷贝 + `cloneAndRedactSessionSnapshot` 脱敏 `MCPInfo` 切片、`ToolChip.ID`、`Model.{ID,DisplayName,Provider,Effort,Thinking,RouteTag}` 及 `ModelUsage` map 键，关闭 R10-01 / R11-01）
- 修改：`internal/app/inspect_redact.go`（`RedactExternalDTO` 深拷贝并脱敏 `MCPInfo` 切片、`ToolChip.ID`、`Model.{ID,DisplayName,Provider,Effort,Thinking,RouteTag}` 与 `ModelUsage` 键）
- 修改：`internal/app/preview_service.go`（为静态 `sampleState` 补齐四宿主具名 MCP 样例，供后续预览自查）
- 修改：`adapters/pi/state.ts`（修复 `reAPIKeys` 脱敏下划线内嵌密钥并补齐 `agy-<12hex>`；独立维护有界 16 项 `mcpUsedServers` 与 `mcpServerNames`（单名 `<=64` 字节、过滤 `agent-hud`）；缺失 `toolCallId` 生成不透明 `pi-call-<seq>-<ts>` 并脱敏传入 `toolCallId`，用不外发私有内存字段做起止配对；独立有界保活 60s 内最近 MCP 报错不受 20 条普通历史淘汰影响，`toPayload` 6 条 `tools[]` 满载时固定为最新 MCP 报错预留至多 2 槽（即使 6 条 `running` 占满也不挤掉），由 Go 端按生效 `activityRetentionSec` `0..60s` 权威判过期；`resetForSession()` 在 `hydrateFromContext` 前先全清旧 MCP 状态含 `mcpServerCount=0`；IPC `payload.mcp` 输出 `server_names`/`used_servers` 且守载荷预算）
- 修改：`internal/adapter/outbound/host/pi/normalizer.go`（解析 `mcp.server_names` 与 `mcp.used_servers` 写入 `state.MCP`，并对 `ToolChip.ID` 执行 `layout.SanitizeToolCallID`）
- 修改：`internal/domain/layout/segments.go`（重写 `renderMCP`：动态扫描 `state.Tools` 结合 `NowUnixMs`/`ActivityRetentionSec` 派生错误名与活跃名，回退 `UsedServers` -> `ConfiguredServers` -> `ServerCount`，宽最多 2 个 `+N` / 窄最多 1 个 `+N`，单名 16/12 列截断与脱敏）
- 测试：`internal/domain/layout/mcp_named_render_test.go`（新建）、`internal/adapter/outbound/collector/workspace/collector_test.go`、`internal/adapter/outbound/collector/transcript/` 匿名并发/Codex `TurnOpenTools` 脱敏与重载计时闭合/无名结束/无增量脏 Cursor 安全迁移与只读零写测试、`internal/adapter/outbound/storage/cache/hook_store_test.go` 敏感 ToolID & AgentID 读写与旧 sidecar 脱敏（保留 `53-85` 乱序防复活测试）、`internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`（新建，Prune 与独立 Collector 条目锁交错测试）、`internal/app/activity_merge_test.go`、`internal/app/mcp_named_e2e_test.go`（新建真实 `HookService -> HookStore -> RenderService -> Cursor/SessionSnapshot -> InspectService` 链路）、`adapters/pi/__tests__/v2_activity_and_restart.test.ts`；**T05 既有测试迁移**：`internal/app/v2_render_activity_quota_test.go:514-537`（MCP 报错过期后验证优先显示已用 `mcp:codegraph`，并增补无名称时兜底 `mcp:3` 子用例）

**接口**：
- 消费：`T02` 能力集与 `RenderService`、`T03` `Builder.Build` 与 `RedactSensitive`
- 产出：
  - `hud.MCPInfo.{UsedServers,ConfiguredServers []string}`、`hud.CloneMCPInfo`、`layout.SanitizeToolCallID`
  - Hook（含 `AgentID`/`ActiveAgents`）/Cursor（`__hud_anon:<seq>` + `k-<12hex>` 无损关联）/Snapshot/Inspect/Pi 全持久化边界零 ID 泄露、Pi 满载错态保活与 `renderMCP`

- [ ] **步骤 1：写失败测试**
  - `internal/domain/layout/mcp_named_render_test.go`：`TestMCPNamedPriorityExpiryAndRedaction`（覆盖 A14 + P2-01）：覆盖报错/运行中/已用/已配置/仅计数 5 态、下划线内嵌密钥 `mcp__sk-ant-dummy123456__find` 先脱敏再截断，以及 `activityRetentionSec` `0/5/60s` 边界亮红与恢复。
  - `internal/adapter/outbound/collector/workspace/collector_test.go`：`TestWorkspaceCollectorExtractsRedactedMCPNames`（验证 `.mcp.json` 提取、排除 `agent-hud`、落盘缓存字节已脱敏）。
  - `internal/adapter/outbound/storage/cache/hook_store_test.go`、`internal/adapter/outbound/storage/cache/file_cache_prune_lock_test.go`（新建）与 `internal/adapter/outbound/collector/transcript/`（覆盖 P0-02 + F02 + F05 + R05 + F04 + R7-04 + R8-01 + R8-08 + R9-01 + R10-01 + R10-02）：① 经 `HookService -> HookStore` 传入含邮箱/内嵌密钥/`agy-0123456789ab` 的外部 `ToolID` **与 `AgentID`（覆盖 `subagent-start`/`subagent-stop`/乱序启动/Stop 墓碑与 `CommitMatchedInvocations` 重写旧 sidecar）**，断言 Hook sidecar JSON 全字节零明文（含 `activeAgents[].id`）且乱序防复活（`53-85`）全绿；② Transcript 覆盖**四组匿名关联边界**：真实外部 ID 为 `anon-1` 不与 `__hud_anon:1` 碰撞、同服务器不同工具（`mcp__codegraph__find` + `mcp__codegraph__search`）并发逆序完成、两敏感工具脱敏后展示名相同仍精确配对、Cursor 落盘重载后继续完成匿名配对（含无名结束保守规则）；③ **全 Cursor 字段版本化脱敏、无碰撞关联编码与旧 Cursor 清洗（R8-01 + R9-01 + R10-01 + R10-02）**：（a）`TestCodexTurnOpenToolsSanitizationAndReloadSpeedParity` 基于 `testdata/codex_rollout_hybrid.jsonl` 注入缺失 `call_id` + `mcp__dev@example.com__find` 与显式敏感 `call_id`（`mcp__sk-ant-dummy123456__find`），验证 output 前落盘 `codex.turnOpenTools` 全字节零明文、重载后 output + `task_complete` 正确闭合计时区间且与全量扫描一致，另验旧脏 `codex.turnOpenTools` 触发清洗；（b）`TestClaudeAndCodexCorrelationIDsOpaqueSanitizationAndReloadParity` 覆盖三类边界：1）将 `claude_blocks.jsonl` 与 `codex_rollout_hybrid.jsonl` 中关联/去重 ID 替换为敏感明文，验证全量/增量重载/零增量清洗零明文且去重/TTFT/速率与 `phase2_transcript_test.go:255-375` 一致；2）**无碰撞测试（R10-02）**：在同一会话分别输入原始 ID `x` 与 `y = EncodeCorrelationID(x)`，断言全量、增量与重载均保持为两条独立响应/消息绝不合并；3）**全可控文本字段逐项脏污测试（R10-01）**：分别单独脏污 `Codex.ModelProvider`、`Codex.CurrentModel`、`LatestModel`/`LatestEffortModel`/`LatestEffort`、`AgyStepResponses[].Model`、`claudeTrackedMsg.Model` 与两个不同敏感 `ModelUsage` 键，验证落盘 Cursor JSON 与 `SessionSnapshot` 全字节零明文、正常模型保持定价可用性、两敏感模型 `ModelUsage` 不合并且分别单独触发 `NeedsSanitizeRewrite`；④ **无增量脏旧 Cursor 跨实例互斥、Staging 全路径复验与 SWR 边界测试（R05 + F04 + R7-04 + R8-08）**：预置含敏感字段的连续旧 Cursor 且 transcript 零变化，断言（a）Inspect 只读严格零写盘（内存脱敏）；（b）两个独立 `transcript.NewCollector` 实例共享同 `cacheDir` 交错测试（普通增量、全量重建与零增量清洗三种 `PrepareRender` 暂存路径 `P PrepareRender -> Q 推进 Cursor -> P Commit` 及读己之写语义，证明 `WithEntryLock` 跨实例互斥绝不覆盖 Q 新进度）；（c）同一 `SWRCoordinator` 下未提交 `PrepareRender` 后 1 秒内立即执行可写 `Render`，断言前者零写盘且不污染 SWR 新鲜缓存，后者原子脱敏重写且磁盘 Cursor 全字节零明文、`SourceGen`/`Offset`/扫描锚点不变（保留 `phase2_transcript_test.go:155-229` 并发增量保护）；⑤ **Prune 清理与独立 Collector 交错测试（R8-08）**：`TestFileCachePruneAndTranscriptEntryLockInterleaving` 预置 >14 天旧 Cursor，在 `pruneOlderThanLocked` 初判过期后、获取条目锁前注入确定性屏障，并发独立 Collector 在 `WithEntryLock` 内原子提交新 Cursor 后释放 Prune，断言 Prune 在锁内重检身份与过期时间后不删除新文件且后续扫描 `SourceGen` 不重置（另验同键连续写触发 `maybePruneLocked` 无死锁）。
  - `internal/app/mcp_named_e2e_test.go`：`TestNamedMCPEndToEndHookCursorSnapshotInspectZeroLeak`（覆盖 P0-02 + A16 + R10-01 + R11-01 + R12-02）：真实 `HookService` + `.mcp.json` + Transcript + Pi 宿主直报含敏感模型/Thinking + `RenderService` + `InspectService`（含同步回归验证 `inspect_phase2_test.go:354-403` `$110` 敏感覆写测试），校验 Hook sidecar、Cursor、`CostState`/账本、`SessionSnapshot`（含 `Model.Thinking` 与 `ModelUsage` 键）落盘字节与 `Inspect` DTO JSON 字节全零敏感明文、`computeNextActivityExpiry` 在错误过期后归零，以及 `-race` 并发 SWR 副本隔离；另增 **`TestCompetingFullRebuildRejectedStagedCursorSkipsCostCommit`（关闭 R9-05B + R10-08 + R10-09 + R11-05 + R12-05）**：覆盖七组集成场景 —— ① 竞争全量重建（两 `PrepareRender` 同估 `Gen2`，Q 获胜、P 命中 `port.ErrStagedCommitConflict`）；② `StagingCacheStore.Commit` 锁超时；③ Cursor 写盘 I/O 失败；④ 前序非 transcript 缓存条目写盘失败提前中止 —— 全部断言 P 跳过依赖失效 Cursor 的计费提交（真实 I/O 错误照常记入 `PersistenceErrorRecorder`），`Cursor`/`LockedUsage`/`CostState`/`Ledger` 保持一致；⑤ Cursor 独立淘汰代际续接（R10-08）：`Cursor` 被清理但 `CostState` 仍为 `Gen2` 时同一真实 transcript 产生新增用量，验证经 `PersistedSourceGen` 重建保持 `Gen2` 正常增量锁价计费，并与真正迟到的已锚定 `Gen1` 候选被拒并列验证；⑥ 停计费期间重建后重开校准（R11-05）：`Gen2 → 关闭计费 → Prune 删 Cursor → 停计费态运行重建 (Gen1, SourceGenUnanchored=true) 且验证零计费读盘 → 重开计费 → 增量扫描`，断言一次性校准至 `Gen2`；⑦ **停计费未锚定后再次文件不连续替换（R12-05）**：覆盖直接与暂存两条提交路径的 `Gen3 → 停计费 → Gen1 未锚定 → 文件替换 → 重开`（推进至 `Gen4` 授权全量重算）以及 `停计费期间连续两次重建 (UnanchoredSawRebuild=true) → 重开`（推进至 `Gen4` 授权全量重算），并与已锚定迟到 `Gen1` 严拒并列验证。
  - `adapters/pi/__tests__/v2_activity_and_restart.test.ts`（覆盖 P0-02 + P2-01 + A15/A16）：
    1. 固定时钟下验证 `mcp__codegraph__find` 失败后经历：① 6 次 `read`；② **6 条并发 `running` 工具占满容量**；③ **>20 条普通完成历史记录**；④ **多个 MCP 报错** —— 断言 `payload.tools` 仍保活最新 MCP 报错芯片（在 60s 窗口内）且 `mcp.used_servers` 保留 `"codegraph"`，并由 Go 端按 `0/5/60s` 边界准确判过期；
    2. 缺失 `toolCallId` 调用 `mcp__dev@example.com__find`、`mcp__sk-ant-dummy123456__find`、`agy-0123456789ab`，断言完整 `JSON.stringify(toPayload(80))` 全字节零明文（含 `tools[].id`），且后续 `onToolExecutionEnd("", ...)` 仍正确闭合计数；
    3. `resetForSession()` 分别覆盖新宿主 `getMcpServers()` 返回 `[]`、返回 `["new-mcp"]`、抛异常三种场景，均断言零旧会话 MCP 名称/计数残留。

- [ ] **步骤 2：确认有效红**（以下六条红测命令**分别独立执行**，不短路，覆盖 Hook/FileCache Prune/Transcript+Codex `TurnOpenTools`/Layout/Workspace/App/Pi 全部新增红测）
  - 命令 A：`go test -v -count=1 -run TestMCPNamedPriorityExpiryAndRedaction ./internal/domain/layout`
  - 命令 B：`go test -v -count=1 -run TestWorkspaceCollectorExtractsRedactedMCPNames ./internal/adapter/outbound/collector/workspace`
  - 命令 C：`go test -v -count=1 -run "TestHookStoreSanitizesToolAndAgentIDs|TestFileCachePruneAndTranscriptEntryLockInterleaving" ./internal/adapter/outbound/storage/cache`
  - 命令 D：`go test -v -count=1 -run "TestTranscriptAnonCorrKeyAndCrossInstanceSanitizeRewrite|TestCodexTurnOpenToolsSanitizationAndReloadSpeedParity|TestClaudeAndCodexCorrelationIDsOpaqueSanitizationAndReloadParity" ./internal/adapter/outbound/collector/transcript`
  - 命令 E：`go test -v -count=1 -run "TestNamedMCPEndToEndHookCursorSnapshotInspectZeroLeak|TestCompetingFullRebuildRejectedStagedCursorSkipsCostCommit" ./internal/app`
  - 命令 F：`node --test adapters/pi/__tests__/v2_activity_and_restart.test.ts`
  预期：六条红测命令（含 C 覆盖 Hook+Prune 锁、D 覆盖 Transcript+Codex `TurnOpenTools`+Claude/Codex 关联 ID 脱敏、E 覆盖端到端零明文+竞争全量重建落败跳过计费）均独立返回非零失败（Hook sidecar/AgentID、Cursor、Codex `codex.turnOpenTools`/`seenResponseIds` 与 Claude `apiRequests`/`messages`/`aliases` 泄露原始 ID、`_sk-ant-..._` 漏脱敏、跨实例与 Prune 缺 `WithEntryLock`、落败暂存未阻断计费、Pi 6 条 `running`/6 次 `read` 挤掉 MCP 报错芯片）。

- [ ] **步骤 3：最小实现**
  - 按文件清单逐一更新全部 Go 与 Pi TypeScript 文件，并同步迁移 `v2_render_activity_quota_test.go:514-537`。

- [ ] **步骤 4：确认绿并跑无过滤受影响包全测与快检**
  运行：`go test -race -count=1 ./internal/domain/... ./internal/adapter/outbound/collector/workspace ./internal/adapter/outbound/collector/transcript ./internal/adapter/outbound/host/pi ./internal/adapter/outbound/storage/cache ./internal/app && node --test adapters/pi/__tests__/*.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部受影响包**无过滤全量通过**，`-race` 零数据竞争。

- [ ] **步骤 5：还原自查**
  使用真实 `.mcp.json` + Hook/Transcript 集成夹具（经 `RenderService` 渲染）及更新后的 `preview` 输出宽 120 / 窄 80 终端文本，对照 `spec/assets/final-hud-v8/index.html` 的「运行中」与「待确认 + MCP 错」核对具名 MCP 配色、截断与过期恢复。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T05): implement named MCP pipeline, Hook/Cursor/Pi ID sanitization, embedded-secret redaction, and Pi saturated error survival"`

红转绿记录：

---

### 任务 6：双发射器零漂移、Codex 全 4 路径底行保护、冻结 4/5 行垂直预算与 Pi `HudLineRoles`

**交付与验证**：完成 ANSI 与 Codex `UiTree` 双发射器、全 4 条硬限制底行优先裁剪与跨边界垂直预算闭环（关闭 P1-04、P1-05、R12-08 与 P2-R2 发射核验）：同步双发射器空主题默认分隔符为 `"  "` 并复用 `layout.InterSegmentSeparator` 输出组内 `" · "`；在 `uitree/limits.go` 将非序列化 `prunePriority` 统一覆盖全部 4 条超限路径（`pruneExcessNodes`、`capLeafBytes`、`dropLastLeafOrRow`、`applyWidthAwareEllipsis`），确保节点数、16 KiB 叶文本字节、JSON 字节与末行省略号均优先裁活动/次要节点、保护底行 `mcp`/`sandbox`/`speed` 及完整速率数值；冻结 4/5 行全部 `RowNode.Role`（含 Agy 5 行窄屏 R1=`identity`/R2=`metrics`/R3=`primary_quota`/R4=`secondary_quota`/R5=`bottom`）并**导出跨包纯领域函数 `layout.ApplyVerticalBudgetWithCapacity(ir *LayoutIR, hudCapacity int)`**（供 `ApplyVerticalBudget` 与 T07 `PreviewService` 跨包调用，零领域反向依赖）严格执行 `activity -> secondary_quota -> primary_quota -> bottom -> metrics` 淘汰；将可选 `HudLineRoles []string` 贯通 `RenderResult`/`PreparedRender`/`daemon/protocol.go`/`daemon/server.go`/`adapters/pi/{client,extension}.ts`（对接旧 Daemon 无该字段时保留兼容降级）；守住 `RenderFallback`/MCP 纯静默空帧不复活旧帧。对应 Spec Requirements：`默认视觉材质、组内分隔符、路径与 4 预设骨架`（发射器与裁剪层）、`优先级感知垂直预算与 Pi 行角色同步`、`状态段静默化`（合法空帧部分）。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 的全四宿主（含组内 `" · "` 淡点真实发射）、Codex（120/80 列）与 Notice 场景，对应 `final-hud-v8-mapping.md` 组件映射第 3 行；验证 `agent-hud preview --host codex --format uitree` 输出真实 `UiTree` JSON。

**文件**：
- 修改：`internal/domain/layout/ir.go`（`RowNode` 新增语义角色枚举 `Role RowRole`：`RowRoleIdentity` / `RowRoleMetrics` / `RowRolePrimaryQuota` / `RowRoleSecondaryQuota` / `RowRoleActivity` / `RowRoleBottom`）
- 修改：`internal/domain/layout/builder.go`（生成行时为 4/5 行所有行标注唯一 `RowNode.Role`；**导出纯领域函数 `ApplyVerticalBudgetWithCapacity(ir *LayoutIR, hudCapacity int)`**（关闭 R12-08）按 `bodyCap` 精确真值表执行 `activity -> secondary_quota -> primary_quota -> bottom -> metrics` 淘汰，`identity` Row 1 最后保留，并由公开 `ApplyVerticalBudget` 调用）
- 修改：`internal/port/inbound.go`（`RenderResult` 与 `PreparedRender` 新增 `HudLineRoles []string`）
- 修改：`internal/app/render_service.go`（构建 `HudLineRoles` 与渲染输出行一一对应，含 `blank`/`identity`/`metrics`/`primary_quota`/`secondary_quota`/`activity`/`bottom`/`notice`）
- 修改：`internal/adapter/outbound/emitter/ansi/emitter.go`（空主题非 ASCII 回退改为 `"  "`；同行相邻段复用 `layout.InterSegmentSeparator` 输出 `" · "` / ASCII `" . "`；确保布局对齐零尾空同时保留路径合法尾随空格）
- 修改：`internal/adapter/outbound/emitter/uitree/emitter.go`（空主题非 ASCII 回退改为 `"  "`；同行相邻段复用 `layout.InterSegmentSeparator` 经 `classifySeparator(" · ")` 输出 `gap:1, core:"·"` 与 ANSI 零漂移；主段间 `"  "` 保持 `row(gap:2)` 零分隔节点；为内部元素附加非序列化 `prunePriority` 标记）
- 修改：`internal/adapter/outbound/emitter/uitree/limits.go`（将非序列化 `prunePriority` 统一贯穿全部 4 条路径：`pruneExcessNodes`、`capLeafBytes`（优先为高优先级 `identity`/`bottom` 预留叶字节预算，先裁低优先级活动叶文本）、`dropLastLeafOrRow`（先丢低优先级段/行而非盲删末尾）与 `applyWidthAwareEllipsis`（绝不破坏高优先级底行 `speed` 数值与 `sandbox` 状态），同时守住零孤立分隔符与四项硬上限）
- 修改：`internal/adapter/inbound/daemon/protocol.go` 与 `internal/adapter/inbound/daemon/server.go`（`RenderResponse` 新增 `HudLineRoles []string \`json:"hudLineRoles,omitempty"\`` 并由 `executeRender` 透传）
- 修改：`adapters/pi/client.ts` 与 `adapters/pi/extension.ts`（透传并缓存 `hudLineRoles`；`capCachedLinesForSync` 有 `hudLineRoles` 时按与 Go 完全一致的 `bodyCap` 真值表与 `activity -> secondary_quota -> primary_quota -> bottom -> metrics` 顺序裁剪，缺失该字段时保留兼容旧 Daemon 降级路径）
- 测试：`internal/adapter/outbound/emitter/ansi/adaptive_layout_ansi_test.go`（新建）、`internal/adapter/outbound/emitter/uitree/adaptive_layout_uitree_test.go`（新建）、`internal/domain/layout/vertical_budget_priority_test.go`（新建）、`internal/adapter/inbound/daemon/` 与 `adapters/pi/__tests__/daemon_ipc_e2e.test.ts` 真实 `hudLineRoles` 协议透传及旧 Daemon 兼容测试（T03 交付的 MCP 与 `RenderFallback` 静默空帧用例在步骤 4 回归覆盖）

**接口**：
- 消费：`T03` `SegmentNode.CompactGroup`/`InterSegmentSeparator`、`T04` 共享配额对齐 `LayoutIR`
- 产出：双发射器零漂移渲染（ANSI + Codex `UiTree` + `limits.go` 全 4 路径底行保护）、冻结 4/5 行 `RowNode.Role` + 导出 `layout.ApplyVerticalBudgetWithCapacity`、`HudLineRoles` 跨 Go↔TS 协议契约

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/outbound/emitter/ansi/adaptive_layout_ansi_test.go`：验证默认 `"  "` + 组内 `" · "`（含首/中段隐藏零悬空点）、Agy 4 桶 120/80 列真实 ANSI 剥离后行末零尾空（但自定义末段含合法尾随空格的路径不被破坏）、单行不折行与显式 `theme.separator` 优先。
  - `internal/adapter/outbound/emitter/uitree/adaptive_layout_uitree_test.go`（覆盖 A17 + P1-04 + F07）：分层检查同侧主段 `gap==2` 无多余分隔节点、段内 `gap==0`、组内 `gap==1` + `"·"`、`SupportsCol==true`（`0.174.0`）多行零折行；构造 **4 类独立真实包含目标底行 `mcp`/`sandbox`/`speed` 的超限夹具**：① 255/256/257 节点边界；② 节点数 `<=256` 但前部活动文本致叶字节 `>16 KiB`；③ JSON 字节超限；④ **前部低优先级节点超限触发真实裁剪（`>256` 节点或 `>MaxJSONBytes`）同时目标底行恰好占满 `effWidth`**（并在 `package uitree` 白盒直接测试 `applyWidthAwareEllipsis` 确认必然进入省略号路径） —— 全部断言完整速率数值与沙箱状态存活、零孤立分隔符、四项硬上限全通过且 JSON 零非协议属性；`SupportsCol==false`（`<0.174.0` 与版本未知）走 `row(wrap:"wrap", gap:3)`；纯静默布局输出 `"null"`。
  - `internal/domain/layout/vertical_budget_priority_test.go`（覆盖 A10 + P1-05 + R12-08）：① 通过导出 `layout.ApplyVerticalBudgetWithCapacity` 测试 4 行宽屏与 5 行 Agy 窄屏（R1=`identity`/R2=`metrics`/R3=`primary_quota`/R4=`secondary_quota`/R5=`bottom`）的完整 `hudCapacity = 0..5` × `{无, 含 Notice}` 真值表（含 `bodyCap=4` 5 行 Agy 删 `R4` 保留 `[R1, R2, R3, R5]`、`bodyCap=3` 删 `R4+R3` 保留 `[R1, R2, R5]`）；② 通过公开 `ApplyVerticalBudget` 测试真实可达的 `heightBudget`/`Notice`/`ExtStatus` 组合。
  - `internal/adapter/inbound/daemon/`（`TestDaemonHudLineRolesPropagation`）与 `adapters/pi/__tests__/daemon_ipc_e2e.test.ts`：真实 Daemon IPC 协议测试验证 `hudLineRoles` 透传，Pi `capCachedLinesForSync` 与 Go 真值表 100% 一致（含 5 行 Agy 与 4 行宽屏），且旧 Daemon 不返 `hudLineRoles` 时优雅降级不崩。
  - 注：`TestMCPSilentStatusEmptyFrame` 与 `TestRenderFallbackSilentStatusEmptyFrame`（覆盖 A18 合法空帧）已前移至真正交付 `status` 静默化的 T03 完成红转绿，本任务步骤 4 作为前置回归绿测执行（关闭 R9-08）。

- [ ] **步骤 2：确认有效红**（以下五条红测命令**分别独立执行**，不短路，覆盖双发射器/垂直预算/Daemon/Pi 全部新增红测，关闭 R8-11 / R9-08）
  - 命令 A：`go test -v -count=1 -run TestAdaptive ./internal/adapter/outbound/emitter/ansi`
  - 命令 B：`go test -v -count=1 -run TestAdaptive ./internal/adapter/outbound/emitter/uitree`
  - 命令 C：`go test -v -count=1 -run TestVerticalBudgetPriority ./internal/domain/layout`
  - 命令 D：`go test -v -count=1 -run TestDaemonHudLineRolesPropagation ./internal/adapter/inbound/daemon`
  - 命令 E：`node --test --test-name-pattern="hudLineRoles|capCachedLinesForSync" adapters/pi/__tests__/daemon_ipc_e2e.test.ts`
  预期：五条红测命令均独立返回非零失败（`ansi`/`uitree` 尚未消费 `InterSegmentSeparator`、`limits.go` 节点/叶字节/JSON 路径裁掉底行或破坏速率值、`ApplyVerticalBudget`/Daemon/Pi 尚无 4/5 行角色语义与 `hudLineRoles`）。

- [ ] **步骤 3：最小实现**
  - 按文件清单修改 `ir.go`、`builder.go`、`port/inbound.go`、`render_service.go`、`ansi/emitter.go`、`uitree/{emitter,limits}.go`、`daemon/{protocol,server}.go` 与 `adapters/pi/{client,extension}.ts`。

- [ ] **步骤 4：确认绿并跑无过滤受影响包全测与快检**
  运行：`go test -race -count=1 ./internal/domain/layout ./internal/app ./internal/adapter/outbound/emitter/... ./internal/adapter/inbound/daemon ./internal/adapter/inbound/mcp && node --test adapters/pi/__tests__/*.test.ts` 和 `go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  预期：全部受影响包**无过滤全量通过**。

- [ ] **步骤 5：还原自查**
  运行 `go run ./cmd/agent-hud preview --host codex --format uitree --width 120`、`--width 80` 与 `go run ./cmd/agent-hud preview --host agy --width 120`、`--width 80`、`--host claude --width 120`、`--width 80`，核对真实 `UiTree` JSON 分层 `gap`、零冗余节点、以及双发射器中组内淡点 `" · "` 与 `spec/assets/final-hud-v8/index.html` 的一致性。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T06): align ANSI/UiTree compact groups, all-limit bottom-row pruning, frozen 4/5-row vertical budget, and Pi HudLineRoles"`

红转绿记录：

---

### 任务 7：配置入口（CLI/TUI/Wizard/Pi）、Studio 稀疏编辑、跨层 `PreviewDraft` 一致性与全仓 CI 验收

**交付与验证**：打通全部用户配置入口与跨层预览一致性（关闭 P1-02、P1-03 与 P2-02）：同步 TUI 模块库（含 `quota` 与分槽互斥）、分隔符预设、Studio 编辑用稀疏 `draft` 与预览用生效 `Profile` 分离（合法性检查先于 `ensureEditableMatrix`，无效/边界移动不生成显式行；Section 1 与 Section 6 两处切预设入口统一清理旧显式行/隐藏列表并重置来源标记）、Section 5 `cost.enabled` 三态（`inherit/true/false`）、`motion.go` 动态预览语义对齐、`PreviewService.Preview` / `ConfigService.PreviewDraft`（经 `StateOverride` 统一状态注入）/ Studio 静态预览 / `RenderService.Render` 同输入规范化一致性（含 `--icons ascii` 不覆盖显式分隔符）、Wizard 与 Pi 交互菜单 `cost.enabled` 入口、5 语词典键同步，并执行 CLI（含 `--patch-json`/`--patch-stdin`）往返、Go/TS 核心测试套件与完整拆解的本地 CI 对齐检查。对应 Spec Requirement：`5 语短标签、Schema、TUI（含动态预览与 Wizard）、Pi 菜单与六边形架构同步`。

**界面还原**：对照 `spec/assets/final-hud-v8/index.html` 全部 4 宿主 × 宽 120 / 窄 80 × 计费关/开，对应 `final-hud-v8-mapping.md` 组件映射第 6 行；验证 TUI 配置工作室（动态负载开/关与 reduced motion）、Wizard 与 `agent-hud preview`。

**文件**：
- 修改：`internal/adapter/inbound/tui/theme.go`（`BuiltInModules` 增 `"sandbox"`, `"quota:primary"`, `"quota:secondary"`；`SeparatorPresets` 首位加入 `"  "`）
- 修改：`internal/adapter/inbound/tui/studio_layout.go`（**统一稀疏/已解析窄屏编辑来源顺序（关闭 R9-09 / R10-12）**：`activeMatrixRows` 在 `editingNarrowRows == true` 时兼容全局稀疏草稿与已解析生效副本，严格按与运行时 `EffectiveRows` 一致的三级优先级选择源矩阵 —— ① 显式窄屏行（`len(target.Layout.Narrow.Rows) > 0` 或 `eff.ExplicitNarrowRows && len(eff.Layout.Narrow.Rows) > 0`）；② 仅显式宽屏行时继承用户宽屏行（`len(target.Layout.Rows) > 0` 或 `eff.ExplicitWideRows && len(eff.Layout.Rows) > 0` 或未解析稀疏草稿的 `len(eff.Layout.Rows) > 0`，确保旧配置仅设 `layout.rows: [["model","custom:project"]]` 首次合法编辑窄屏行时不丢失 `custom:project`）；③ 宽窄均未显式配置时读取内置预设 `Narrow.Rows` 且不置位 `Explicit*`；所有移动/重排/删除操作在合法性校验通过后再调用 `ensureEditableMatrix` 并置位对应 `Explicit*`，边界移动失败或无操作保持原稀疏 `draft` 不变；`HideSegments` 独立路径正确维护 `ExplicitHideSegments`；`ModulePlacement`/`TryAddPaletteModule` 禁止旧 `quota` 与 `quota:primary`/`quota:secondary` 混放）
- 修改：`internal/port/inbound.go` 与 `internal/app/preview_service.go`（`PreviewRequest` 新增可选 `HeightBudget int`（默认 `0` 不限高，100% 兼容既有调用方）；当 `req.HeightBudget > 0` 时 `PreviewService.Preview` 在发射前直接调用 T06 导出的跨包领域函数 `layout.ApplyVerticalBudgetWithCapacity(&ir, req.HeightBudget)`（`HeightBudget == 3` 直接对应 HUD 容量 3 行，避免 `PreviewDock` 从 ANSI 文本猜测行角色，关闭 R11-09 / R12-08）；并修复 `--icons ascii` 仅在 `Theme.Separator == ""` 时设 `" | "` 不覆写显式分隔符）
- 修改：`internal/adapter/inbound/tui/preview_dock.go`（**消除横纵双向二次裁切并分离极小视口契约（关闭 R9-10 / R10-13 / R11-09）**：① 横向：在 `renderBox` 的 ANSI 预览路径按物理内画布宽度收紧逻辑请求宽 `effReqW := minInt(reqWidth, canvasW)`（80 列窄屏画布 `canvasW=76` 以 `Width=76` 排版、120 列宽屏画布 `canvasW=116` 以 `Width=116` 排版，`>=84` / `>=124` 完整渲染 `80` / `120` 列），收紧时在面板标题标注实际逻辑宽如 `Narrow 76 (80)` / `Wide 116 (120)`；② 纵向：双面板展示前先按实际正文行数（含元信息实际占行 + 2 标题 + 2 边框）核验纵向预算，若 `remH < requiredDualH`（例如 `80×32` 下 Agy 5 行需 10 行正文而双面板仅剩 9 行），自动切至单面板 Tab 模式完整展示全部 5 行；当单面板仍受高度限制（`1 <= maxContentLines < hudRows`，如 `80×20` 可用 3 行）时通过 `PreviewRequest.HeightBudget = maxContentLines` 复用领域语义垂直预算保护核心底行（零 ANSI 猜角色）；当极小视口如 `16×10` 致 `maxContentLines <= 0` 时安全返回空预览框不崩溃，完整保留 `phase3_tui_test.go:175-193` 物理边界 `<=16`、总高 `==10` 与 ANSI/OSC-8 闭合不变量）
- 修改：`internal/adapter/inbound/tui/studio_forms.go`（Section 5 增 `cost.enabled` 三态编辑，支持 `backspace`/`u` 恢复 `nil` 继承；同步 Section 2 默认断点 `110` 与路径 `full/32` 展示；**Section 1 `216-223` 与 Section 6 `1053-1059` 两处切预设入口**均统一清理旧 `Layout.Rows`/`Narrow.Rows`/`HideSegments` 并重置三个 `Explicit*`）
- 修改：`internal/adapter/inbound/tui/motion.go`（统一四端动态预览语义特征：Agy 4 桶、Claude/Pi 无沙箱、具名 MCP、完整 `SpeedInfo`、完整路径 `~/workspace/agent-hud`、保留 Codex 真实工具/MCP 能力示例）
- 修改：`internal/adapter/inbound/tui/wizard.go`（在 Step 4 货币步骤同步提供 `cost.enabled` 开关或明确提示，保留既有全局布局基线不丢失）
- 修改：`adapters/pi/commands.ts`（在 Pi 交互配置菜单暴露 `cost.enabled` 开关 `true/false/inherit`）
- 修改：`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`（5 语同步新增 `tui.field.cost_enabled` 及相关三态文案，保证键集合 100% 一致）
- 测试：`internal/adapter/inbound/tui/studio_adaptive_layout_test.go`（新建）、`internal/app/preview_render_parity_test.go`（新建跨层 `PreviewDraft`/`Preview`/`Studio`/`Render` 规范化同输入一致性测试）、`adapters/pi/__tests__/lifecycle_commands.test.ts`（新增 Pi 菜单 `cost.enabled` 三态交互测试）；另在步骤 4 回归复用 T01 已交付的 `internal/adapter/inbound/cli/config_cost_enabled_cli_test.go`（前置绿测，不重复作为 T07 红测）

**接口**：
- 消费：`T01`–`T06` 全部接口
- 产出：完整同步的 CLI / TUI Studio（稀疏编辑 + 动静语义一致预览）/ Wizard / Pi 菜单 / 5 语词典与 Go/TS 核心套件 + 本地 CI 对齐验收结果

- [ ] **步骤 1：写失败测试**
  - `internal/adapter/inbound/tui/studio_adaptive_layout_test.go`（覆盖 A19 + P1-02）：
    1. 验证 `BuiltInModules` 含新段且 `quota` 与分槽互斥；
    2. 验证查看窄屏行及边界无效移动不物化 `Layout.Rows`/`Narrow.Rows` 且不置位 `Explicit*`，合法修改后才置位；**旧配置窄屏编辑继承测试（R9-09 / R10-12）**：加载仅配置 `layout.rows: [["model","custom:project"]]` 的真实 JSONC（覆盖全局稀疏草稿路径）→ 切到窄屏行编辑并执行首次合法移动/添加 → 保存 → 重新加载磁盘配置 → 断言重载后的真实 `Narrow.Rows` 包含 `"custom:project"` → 经 `StateOverride{Custom: map[string]string{"project": "core"}}`（或合法全局 `customSegments`）执行 80 列预览并断言可见结果实际展示 `"core"`；Section 1 与 Section 6 两处切预设入口均重置旧行、隐藏列表与来源标记；
    3. **Studio 预览容器横纵无二次裁切与分级视口验收测试（R9-10 / R10-13 / R11-09）**：构造 `TestPreviewDockNoSecondaryRightClipAcrossWidths`，按三类视口独立断言最终 `StudioModel.View()` —— ① **正常视口（`80×32`、`90×32`、`120×36`、`124×36`）**：分面板独立检验（`80×32`/`90×32` 单面板分别切换检验 Wide Tab 5 行与 Narrow Tab 5 行；`120×36`/`124×36` 双面板拆分校验 Wide 面板全部 **4 行** 与 Narrow 面板全部 **5 行**），断言每个面板按其实际逻辑宽完整保留右侧 `avg`、配额倒计时、上下文分母及底行 MCP/沙箱/速率，零横纵二次裁切；② **受限单面板高度（`80×20`，`maxContentLines == 3`）**：验证通过 `PreviewRequest.HeightBudget` 触发领域语义垂直预算，保留 Row 1 (`identity`)、Row 2 (`metrics`) 与底行（MCP/沙箱/速率 `avg`），而非盲切尾部丢底行；③ **极小视口（`16×10`）**：独立验证 `phase3_tui_test.go:175-193` 物理边界（每行 `<=16`、总高 `==10`、零崩溃、`maxContentLines <= 0` 安全空框与 ANSI/OSC-8 闭合），不与普通视口强加 5 行/`avg` 断言；
    4. Section 5 `cost.enabled` 支持 `inherit -> true -> false -> inherit` 三态且实时驱动预览；
    5. 单独验证 `LoadAnimator`（`motion.go`）动态预览的四宿主能力（Agy 4 桶、Claude/Pi 无沙箱、具名 MCP、Codex 工具/MCP）、锚点位置与阈值语义一致性；
    6. Wizard 保存后不丢既有全局布局。
  - `internal/app/preview_render_parity_test.go`（覆盖 P1-03）：使用统一固定 `(state, clock, host, width, locale, theme, costEnabled)` 经 `StateOverride` 注入，对比 `PreviewService.Preview`、`ConfigService.PreviewDraft`、Studio 静态预览与 `RenderService.Render` 的规范化可见行/IR（考虑 `PreviewDraft` 的保留空白脱敏），同时覆盖内置 `full` 无配额 3P API（Token 升位）与显式 `layout.rows` 两类输入；验证 `--icons ascii` 不覆写用户显式 `theme.separator`。
  - `adapters/pi/__tests__/lifecycle_commands.test.ts`（覆盖 R8-11）：新增 `test("Pi /agent-hud config exposes cost.enabled tri-state true/false/inherit via set/unset", ...)`，通过 `makeHarness` 交互选择 `true`（断言调用 `config apply --set cost.enabled=true`）、`false`（断言 `--set cost.enabled=false`）与 `inherit`（断言 `--unset cost.enabled`）。
  - 注：`TestConfigCostEnabledCLI`（真实 CLI `set`/`unset`/`--patch-json`/`--patch-stdin`/`--dry-run`/`hostOverrides.pi.cost.enabled=false`/非法值校验）已前移至 T01 完成红转绿，本任务步骤 4 作为前置回归绿测执行。

- [ ] **步骤 2：确认有效红**（以下三条红测命令**分别独立执行**，不短路，关闭 R8-11 / R9-09 / R9-10）
  - 命令 A：`go test -v -count=1 -run "TestStudio|TestMotion|TestWizard|TestPreviewDock" ./internal/adapter/inbound/tui`
  - 命令 B：`go test -v -count=1 -run TestPreviewRenderParity ./internal/app`
  - 命令 C：`node --test --test-name-pattern="cost.enabled tri-state" adapters/pi/__tests__/lifecycle_commands.test.ts`
  预期：三条红测命令均独立返回非零失败（缺新段互斥、`studio_layout` 无效移动提前物化行且旧配置窄屏编辑丢 `custom:project`、`preview_dock` 80/120 列二次裁切右侧、缺 `cost.enabled` 控件、`motion.go` 旧双桶/全沙箱、`--icons ascii` 覆写分隔符、Pi 交互菜单尚无 `cost.enabled` 三态项）。

- [ ] **步骤 3：最小实现**
  - 按文件清单更新 `port/inbound.go`、`tui/{theme,studio_layout,studio_forms,preview_dock,motion,wizard}.go`、`preview_service.go`、`adapters/pi/commands.ts` 与 5 语 JSON。

- [ ] **步骤 4：确认绿并跑 Go/TS 核心测试套件与本地 CI 对齐检查**
  运行：
  - 快检：`go vet ./... && go test -count=1 -run '^TestASTArchitectureBoundaries$' ./internal`
  - **Go/TS 核心测试套件**：`CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./... && CGO_ENABLED=0 go test -shuffle=on -count=1 ./... && node --test adapters/pi/__tests__/*.test.ts`
  - **本地 CI 对齐检查（对应 `.github/workflows/ci.yml`）**：
    - `test -z "$(gofmt -l .)" && go mod tidy && git diff --exit-code go.mod go.sum`
    - `sh -n scripts/ensure-binary.sh && sh -n scripts/install.sh`（两条独立语法检查）
    - `python3 -m unittest discover -s scripts -p '*_test.py' -v && python3 scripts/bump-version.py --verify-sync`
    - 运行与 `ci.yml:147-178` 相同的 JSON manifest（6 份清单）解析与 5 语 `README*.md` 本地图片链接存在性校验脚本
    - 可选工具（若本机已安装则运行，否则在验收记录中明确标注跳过项，并注明 GitHub Actions 多 OS 矩阵、Node 24 与 coverage step-summary 差异）：`golangci-lint run`、`govulncheck ./...`、`make build-all && make checksums`
  预期：全部执行项通过，5 语键集合 parity 绿，竞态与 `CGO_ENABLED=0` 静态测试全绿。

- [ ] **步骤 5：还原自查**
  执行 `go run ./cmd/agent-hud preview --host agy --width 120`、`--width 80`、`--host claude`、`--host pi`、`--host codex --format uitree` 并启动 `go run ./cmd/agent-hud config` 检查 Section 2 窄屏行/新模块、Section 5 `cost.enabled` 三态、动态负载开/关与右侧 120/80 实时预览，与 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html` 逐宿主并排比对，确认全部还原要点一致且零超宽。

- [ ] **步骤 6：提交**
  `git commit -m "feat(T07): sync CLI, TUI Studio/motion/Wizard, Pi menu, cross-layer preview parity, and 5-locale catalog"`

红转绿记录：

---

## 执行记录
