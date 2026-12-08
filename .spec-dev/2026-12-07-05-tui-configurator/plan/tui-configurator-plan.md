# tui-configurator 实施计划

> **执行方式**：用 executing-plans skill 逐任务执行；没有该 skill 的环境从任务 1 起按序执行。进度只看本文件的复选框，完成一步勾一步。
>
> **偏差处理**：小偏差（路径笔误、意图明确的遗漏）就地修正并记入执行记录；接口、数据结构等契约级偏差停下问计划作者，不猜着改。
>
> **计划格式**：9.3

**目标**：为 `agent-hud` Go 单二进制交付路线图子项目 `#4 tui-configurator`——包含独立的 `agent-hud setup` 5 步 `Huh v2` 引导向导、全屏图形化 `agent-hud config` 配置工作室（顶部双宽实时预览 + 7 分区全量 Schema 编辑 + `hujson` SHA-256 乐观锁保注释回写）、以及 `agent-hud inspect` / `-p` 溢出详情检查弹窗（含去重会话快照与 1s 自动轮询）。

**Spec**：`.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`

**非目标与全局约束**：
- 不发起外部网络请求、不读宿主私有凭据/数据库；不破坏 `#1`/`#2`/`#3` 既有非交互子命令与退出码（`render` 恒为 `0`，`config get/set/unset/undo/reset/schema`、`preview`、`wire`/`unwire`、`doctor`、`daemon`、`mcp` 全量兼容）。
- 严格遵守 `CGO_ENABLED=0` 6 平台交叉编译（`darwin/linux/windows` × `arm64/amd64`）与 `internal/arch_test.go` 单向六边形依赖（禁 `init()`；`domain`/`port`/`app` 禁止依赖 `adapter` 与 `charm.land/`）。
- 全量配置保存必须 100% 保留 `config.jsonc` 手写注释与空行、保存前备份 `.undo.jsonc`、`--project` 严禁写 `customSegments`；`doctor` 冒烟渲染禁止覆盖真实会话快照；模块编排全局唯一不可重复添加；所有表单遵守双列稳定对齐与双行「本地化名称 + 属性路径」规范。

**架构与关键取舍**：采用纯 Go Charm v2 生态（`charm.land/bubbletea/v2 v2.2.0`、`lipgloss/v2 v2.1.1`、`bubbles/v2 v2.2.2`、`huh/v2 v2.0.3`）收口于 `internal/adapter/inbound/tui`（详见 `ADR-0006`）；非破坏扩展 `PreviewRequest`、`RenderRequest`、`ConfigStore`、`LedgerStore`、`QuotaSnapshotStore`、`HostSettingsStore` 与 `domain/hud`，新增 `SessionSnapshotStore` 与 `InspectUseCase`，使 TUI 与 CLI 共享同一应用层契约且可用纯状态机测试驱动零 PTY 抖动。

**界面定稿**：`.spec-dev/2026-12-07-05-tui-configurator/spec/assets/{final-config-studio-v5,final-setup-wizard-v5,final-inspect-popup-v5}/index.html`（v5 已归档并离线验证），界面约定摘要、组件映射表与还原要点见 `.spec-dev/2026-12-07-05-tui-configurator/spec/assets/final-tui-v5-mapping.md`。

**测试命令**：

- 单个测试：`CGO_ENABLED=0 go test -race -v ./<pkg> -run '<TestName>'`
- 快检：`go vet ./...`
- 受影响范围：`CGO_ENABLED=0 go test -race ./internal ./internal/domain/... ./internal/app/... ./internal/adapter/outbound/storage/... ./internal/adapter/outbound/collector/transcript/... ./internal/adapter/outbound/i18n/... ./internal/adapter/inbound/tui/... ./internal/adapter/inbound/cli/...`
- 全量：`CGO_ENABLED=0 go test -race ./... && make build-all`

**收尾预先决定**：做完再问

## 任务导航

| 任务 | 依赖 | 消费接口 | 产出接口 |
|---|---|---|---|
| T01 稀疏配置校验、差量补丁、乐观锁无损回写与空 hideSegments 语义 | — | 既有 `jsonc.Store`、`paths.AcquireFileLock`、`domain/config` | `config.ValidateProfile`、`config.DiffProfile`、`port.EditableConfig`、`port.ErrConfigConflict`、`ConfigStore.{LoadEditable,SaveDraft}`、`ConfigUseCase.{LoadEditable,SaveDraft}` |
| T02 内存草稿预览、会话快照持久化、`Detected` 宿主检测与 `InspectService` | T01 | T01 扩展后的 `internal/port`、既有 `RenderService`/`PreviewService`/`DoctorService`/`transcript.Collector` | `PreviewRequest.{DraftProfile,StateOverride}`、`RenderRequest.SkipSnapshot`、`HostWireStatus.Detected`、`hud.{TaskItem,AgentItem}`、`port.SessionSnapshotStore`、`LedgerStore.Summarize`、`QuotaSnapshotStore.ListAll`、`port.InspectUseCase` / `app.InspectService` |
| T03 引入 Charm v2 依赖、全量五语词条与 AST 架构守卫升级 | — | 既有 `i18n.EmbedTranslator`、`internal/arch_test.go` | `go.mod` Charm v2 依赖、5 语完整 `tui.*`/`wizard.*`/`inspect.*`/`module.*`/`color.*` 词典、`arch_test.go` `charm.land/` 边界门禁 |
| T04 全屏配置工作室（`StudioModel` + `PreviewDock` + `RowComposer` + 7 分区表单与弹窗） | T01, T02, T03 | `ConfigUseCase.{LoadEditable,SaveDraft,Undo}`、`PreviewUseCase.Preview`、`Translator` | `tui.NewStudioModel`、`tui.RunStudio`、`tui.PreviewDock`、`tui.ThemeStyles`、`tui.ReducedMotion` |
| T05 引导向导（`WizardModel` 嵌入 `Huh v2`）与溢出详情检查弹窗（`InspectModel`） | T01, T02, T03, T04 | `ConfigUseCase.{LoadEditable,SaveDraft}`、`DoctorUseCase.Diagnose`、`WireUseCase.WireWithOptions`、`InspectUseCase.{Inspect,ListSessions}`、`tui.PreviewDock` | `tui.NewWizardModel`、`tui.RunWizard`、`tui.NewInspectModel`、`tui.RunInspect`、`tui.FormatInspectPlain` |
| T06 CLI 全量装配（`setup` / 交互 `config` / `inspect` / `-p`）、文档与 6 平台构建验证 | T04, T05 | `tui.{RunStudio,RunWizard,RunInspect,FormatInspectPlain}`、`app.InspectService`、`cache.SessionSnapshotStore` | `cli.Runner` 完整分发（`setup`/`config [--project] [--wizard]`/`inspect`/`-p`）、更新 `skills/hud/SKILL.md` 与 `README.md` |

---

### 任务 1：稀疏配置校验、最小化差量补丁、SHA-256 乐观锁回写与空 `hideSegments` 语义

**交付与验证**：打通整份 `Profile` 稀疏校验、最小化 RFC 6901 差量补丁生成、文件锁下 SHA-256 乐观锁无损保存（含 `force=true` 对合法/损坏磁盘文件的备份与补丁）以及 `HideSegments: []string{}` 显式清空重载不回退预设默认；对应 spec ADDED Requirement「整份稀疏配置校验、最小化差量与 SHA-256 乐观锁无损回写」及全部 2 个 Scenario。

**文件**：

- 创建：`internal/domain/config/diff.go`
- 修改：`internal/domain/config/validate.go`（`ValidateProfile`、`$schema` 与容器键 `hostOverrides.<h>`/`metrics.modules.<m>` 放行）、`internal/domain/config/merge.go`（`HideSegments != nil`）、`internal/domain/config/profile.go`（`WithHostOverride` `HideSegments != nil`）、`internal/port/inbound.go`（`ErrConfigConflict`、`EditableConfig`、`ConfigUseCase`）、`internal/port/outbound.go`（`ConfigStore`）、`internal/adapter/outbound/storage/jsonc/store.go`（`LoadEditable`、`SaveDraft`、文件锁、局部缩进美化）、`internal/app/config_service.go`（透传 `LoadEditable`/`SaveDraft`）
- 测试：`internal/domain/config/diff_validate_test.go`、`internal/adapter/outbound/storage/jsonc/optimistic_lock_test.go`

**接口**：

- 消费：既有 `github.com/tailscale/hujson`、`internal/adapter/outbound/storage/paths.AcquireFileLock`、`internal/domain/config.{Profile,ValidateColor}`
- 产出：
  - `config.PatchOp{Remove bool; Pointer string; Value any}`
  - `config.ValidateProfile(p config.Profile, targetProject bool) error`
  - `config.DiffProfile(base, draft config.Profile) []config.PatchOp`
  - `port.ErrConfigConflict`
  - `port.EditableConfig{Scope string; Path string; Exists bool; RawSHA256 string; Profile config.Profile}`
  - `port.ConfigStore`: 新增 `LoadEditable(targetProject bool, cwd string) (EditableConfig, error)` 与 `SaveDraft(targetProject bool, cwd string, base, draft config.Profile, expectedSHA256 string, force bool) (string, error)`
  - `port.ConfigUseCase`: 新增 `LoadEditable(cwd string, project bool) (EditableConfig, error)` 与 `SaveDraft(cwd string, project bool, base, draft config.Profile, expectedSHA256 string, force bool) (string, error)`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  - 在 `internal/domain/config/diff_validate_test.go` 编写 `TestSparseValidateProjectGuardDeleteHostOverrideAndClearHideSegments`：校验稀疏零值合法、`warn > critical` / 非法颜色 / 嵌套 `hostOverrides` / `targetProject=true` 含 `customSegments` 均报错；校验 `DiffProfile` 删除 `hostOverrides.codex` 仅产出 `/hostOverrides/codex` 的 `Remove` 且不触碰未改动的 `layout.rows`；校验 `MergeWorkspaceOverlay` 与 `WithHostOverride` 传入非 nil 空切片 `HideSegments: []string{}` 时清空预设默认隐藏列表。
  - 在 `internal/adapter/outbound/storage/jsonc/optimistic_lock_test.go` 编写 `TestOptimisticLockConflictForceSaveAndCommentPreservation`：准备含中文头注释、行内注释、空行与简写 `layout.rows` 的 `config.jsonc`，经 `LoadEditable` 取 `sha1`，外部改盘变 `sha2`，验证 `SaveDraft(..., sha1, false)` 返回 `errors.Is(err, port.ErrConfigConflict)` 且文件未改；再以 `force=true` 写入 `metrics.modules.quota.barStyle="blocks"`，验证注释与空行 100% 保留、`.undo.jsonc` 逐字节等于 `sha2`、`Undo` 还原至 `sha2`；另测外部写入损坏 JSONC 后 `force=true` 备份损坏原文并生成合法 JSONC，以及首次无文件时被外部新建触发冲突与工作区拒写 `customSegments`。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/domain/config ./internal/adapter/outbound/storage/jsonc -run 'TestSparseValidateProjectGuardDeleteHostOverrideAndClearHideSegments|TestOptimisticLockConflictForceSaveAndCommentPreservation'`
  预期：先补最小方法签名桩（返回未实现）使测试编译运行到断言失败，观察到目标断言红（校验未报错 / `LoadEditable`/`SaveDraft` 行为断言失败）。

- [x] **步骤 3：最小实现**

  - 实现 `config.ValidateProfile`、`config.DiffProfile`（递归比对顶层标量、`Layout`、`Metrics`、`Theme`、`Thresholds`、`Cost`、`CustomSegments`、`HostOverrides`，支持容器键 `Remove` 与 `$schema`）；将 `merge.go:68` 和 `profile.go:372` 的 `len(HideSegments) > 0` 改为 `HideSegments != nil`。
  - 在 `port` 新增 `ErrConfigConflict`、`EditableConfig` 及接口方法，并在 `app.ConfigService` 透传。
  - 在 `jsonc.Store` 实现 `LoadEditable`（读单作用域原始文件，不合并全局到项目，计算 SHA-256）与 `SaveDraft`（`paths.AcquireFileLock` 独占锁 → 校验当前 SHA-256 → 写 `.undo.jsonc` 备份 → 正常 JSONC 以 `DiffProfile(diskProfile, draft)` 局部美化新增节点应用 `hujson` CST 补丁，损坏 JSONC 在 `force=true` 时备份后生成含 `$schema` 头注释的合法 JSONC → `writeFileAtomic` 返回新 SHA-256）。同步检查 `internal/app/*_test.go` 中手工 `ConfigStore` 桩补齐新增方法。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/domain/config ./internal/adapter/outbound/storage/jsonc -run 'TestSparseValidateProjectGuardDeleteHostOverrideAndClearHideSegments|TestOptimisticLockConflictForceSaveAndCommentPreservation' && go vet ./...`
  预期：全部目标测试通过，`go vet ./...` 零报错。

- [x] **步骤 5：提交**

  `git commit -m "feat(T01): add sparse profile validation, diff patcher, and optimistic-lock JSONC save"`

红转绿记录：
- 红：`TestSparseValidateProjectGuardDeleteHostOverrideAndClearHideSegments` 与 `TestOptimisticLockConflictForceSaveAndCommentPreservation` 19 项失败（校验未拦截、Diff 为空、`HideSegments` 未保留空切片、`LoadEditable`/`SaveDraft` 返回 `not implemented`）。
- 绿：实现 `ValidateProfile`、`DiffProfile`、`HideSegments != nil` 语义及 `jsonc.Store.{LoadEditable,SaveDraft}`（含局部 2 空格 CST 插入缩进），全部 20 项测试通过且 `go vet ./...` 零报错。

---

### 任务 2：内存草稿预览、会话快照持久化、`Detected` 宿主检测与 `InspectService`

**交付与验证**：打通 `PreviewService` 零写盘预览内存草稿与完整 18+ 模块样例、`RenderService` 非冒烟变更去重持久化 `SessionSnapshot`（屏蔽 `doctor` 假负载）、`transcript` 逐条任务/子代理/完成工具目标提取、`HostSettingsStore` 本机 `Detected` 检测，以及 `InspectService` 实时补采与无快照降级；对应 spec ADDED Requirement「渲染会话快照持久化与溢出详情检查弹窗」前半部数据与服务契约、MODIFIED Requirement「离线预览」与 `setup` Step 5 宿主检测前置。

**文件**：

- 创建：`internal/adapter/outbound/storage/cache/session_snapshot.go`、`internal/app/inspect_service.go`
- 修改：`internal/domain/hud/state.go`（`TaskItem`/`AgentItem` 与全结构 camelCase JSON tags）、`internal/adapter/outbound/collector/transcript/cursor.go`（逐条任务、逐代理运行态、最近完成工具目标，上限 32，向后兼容旧游标）、`internal/port/inbound.go`（`PreviewRequest.{DraftProfile,StateOverride}`、`RenderRequest.SkipSnapshot`、`HostCheck.Detected`、`InspectRequest`/`InspectReport`/`SessionSummary`/`InspectUseCase`）、`internal/port/outbound.go`（`HostWireStatus.Detected`、`LedgerStore.Summarize`、`QuotaSnapshotStore.ListAll`/`ScopedQuotaSnapshot`、`SessionSnapshot`/`SessionSnapshotStore`）、`internal/adapter/outbound/storage/cache/{ledger,quota_snapshot}.go`、`internal/adapter/outbound/storage/settings/{json_settings,pi_settings,codex_settings}.go`、`internal/app/{preview_service,render_service,doctor_service}.go`
- 测试：`internal/app/preview_draft_and_inspect_test.go`、`internal/adapter/outbound/storage/cache/session_snapshot_test.go`、`internal/adapter/outbound/storage/settings/detected_test.go`

**接口**：

- 消费：T01 更新后的 `internal/port`、既有 `Collector` / `CacheStore` / `LayoutBuilder` / `TargetEmitter`
- 产出：
  - `port.PreviewRequest`: 新增 `DraftProfile *config.Profile`、`StateOverride *hud.CanonicalState`
  - `port.RenderRequest`: 新增 `SkipSnapshot bool`
  - `port.HostWireStatus` / `port.HostCheck`: 新增 `Detected bool`
  - `port.SessionSnapshot{SchemaVersion int; CapturedAtUnix int64; HostID string; SessionID string; CWD string; State hud.CanonicalState}`
  - `port.SessionSnapshotStore`: `SaveIfChanged(snap SessionSnapshot, now time.Time) error`、`LoadLatest(hostFilter, sessionID string) (SessionSnapshot, bool)`、`List(now time.Time) []SessionSnapshot`
  - `port.LedgerStore`: 新增 `Summarize(now time.Time) (todayUSD, weekUSD float64, sessionCount int)`
  - `port.QuotaSnapshotStore`: 新增 `ListAll(now time.Time) []ScopedQuotaSnapshot`
  - `port.InspectUseCase`: `Inspect(ctx context.Context, req InspectRequest) (InspectReport, error)`、`ListSessions(ctx context.Context) ([]SessionSummary, error)`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  - 在 `internal/app/preview_draft_and_inspect_test.go` 编写：
    - `TestPreviewDraftZeroDiskWriteCoversAll18ModulesAndCustom`：传入启用 `memory`/`mcp`/`custom:k8s`/`cost.showWeekly=true` 的 `DraftProfile`，分别在 `width=120`、`width=80`、`host="codex", format="uitree"` 调用 `PreviewService.Preview`，断言全部内容渲染且磁盘 `config.jsonc` 逐字节未改。
    - `TestSessionSnapshotDedupeDoctorNoPollutionSupplementAndEmptyFallback`：窄屏 `80` 列渲染含 `TodoWrite`/子代理/工具的 `claude` transcript，随后运行 `DoctorService.Diagnose("all", cwd)`，再调用 `InspectService.Inspect` 验证返回的是 `claude` 真实会话（含逐条任务、子代理、完成工具目标及现场补采的 Git/工作区环境）而非 `"SmokeCheck"`；并在空缓存目录调用 `InspectService.Inspect` 验证 `FallbackEmpty == true` 且返回当前目录实时探针与去重配额/费用缓存（带 `Stale` 标记）。
  - 在 `internal/adapter/outbound/storage/cache/session_snapshot_test.go` 编写 `TestSessionSnapshotDedupeCap20AndPrune24h`：验证 5s 内同内容哈希跳过写盘、超过 20 条保留最新 20 条、超 24h 自动清理且不触碰 `buckets/`/`daily-cost.json`。
  - 在 `internal/adapter/outbound/storage/settings/detected_test.go` 编写 `TestHostSettingsInspectDetectedFlag`：隔离 `HOME`/`CODEX_HOME`/`PATH` 下，仅存在 `~/.claude/settings.json` 时验证 `claude` `Detected=true` 而 `agy`/`pi`/`codex` `Detected=false`。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/app ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/settings -run 'TestPreviewDraftZeroDiskWriteCoversAll18ModulesAndCustom|TestSessionSnapshotDedupeDoctorNoPollutionSupplementAndEmptyFallback|TestSessionSnapshotDedupeCap20AndPrune24h|TestHostSettingsInspectDetectedFlag'`
  预期：目标断言失败（缺内存草稿渲染、无快照持久化、`Detected` 为假或误报）。

- [x] **步骤 3：最小实现**

  - 扩展 `domain/hud/state.go` 与 `transcript/cursor.go`；实现 `cache.SessionSnapshotStore`、`CostLedger.Summarize`、`QuotaSnapshotStore.ListAll`（对 `claude`/`provider-anthropic` 去重并附 `Stale`）；在 3 个 settings 存储中实现 `Detected` 只读检测（配置目录/文件存在或二进制在 `PATH`）。
  - 扩展 `PreviewService.Preview`（支持 `DraftProfile`、`StateOverride`、补齐样例 `Cost.HasWeek`/`MCP`/`Memory`/`Custom`）；在 `RenderService` 注入可选 `SetSessionSnapshotStore` 并在 `!req.SkipSnapshot && !ctxCanceled` 时静默原子持久化快照；在 `DoctorService` 对所有冒烟请求置 `SkipSnapshot: true` 并透传 `HostCheck.Detected`。
  - 实现 `app.InspectService`（加载快照 + 并发补采 `git`/`workspace`/`sysmem`/`transcript` + 聚合费用/配额 + 空快照降级）。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/app ./internal/adapter/outbound/storage/cache ./internal/adapter/outbound/storage/settings -run 'TestPreviewDraftZeroDiskWriteCoversAll18ModulesAndCustom|TestSessionSnapshotDedupeDoctorNoPollutionSupplementAndEmptyFallback|TestSessionSnapshotDedupeCap20AndPrune24h|TestHostSettingsInspectDetectedFlag' && go vet ./...`
  预期：全部通过，`go vet ./...` 零报错。

- [x] **步骤 5：提交**

  `git commit -m "feat(T02): add draft preview, deduped session snapshots, host detection, and inspect service"`

红转绿记录：
- 红：4 个目标测试均失败（`Detected=false`、`LoadLatest` 返回空、草稿预览缺 `mem`/`mcp`/`k8s`/`Week`、`Inspect` 未返回真实会话）。
- 绿：完成 `hud` 扩展、`transcript/cursor.go` 逐项提取、`SessionSnapshotStore`、`Ledger.Summarize`、`QuotaSnapshotStore.ListAll` 去重、`Detected` 检测、`PreviewService` 草稿/覆写、`RenderService` 非冒烟落盘、`DoctorService.SkipSnapshot=true` 及 `InspectService`，全部 4 个测试与 `go vet ./...` 通过。

---

### 任务 3：引入 Charm v2 依赖、全量五语词条与 AST 架构守卫升级

**交付与验证**：在 `go.mod` 固定 Charm v2 纯 Go 依赖，补齐 5 语（`en`/`zh-CN`/`zh-TW`/`ja`/`ko`）全部 TUI 7 分区、18 模块名、10 色槽名、5 步向导与检查弹窗词条且保证零缺键，并升级 `internal/arch_test.go` 静态拦截 `domain`/`port`/`app` 导入 `charm.land/`；对应 spec MODIFIED Requirement「五语运行时国际化与六边形架构依赖门禁」。

**文件**：

- 修改：`go.mod`、`go.sum`、`internal/arch_test.go`、`internal/adapter/outbound/i18n/locales/{en,zh-CN,zh-TW,ja,ko}.json`
- 测试：`internal/adapter/outbound/i18n/translator_test.go`

**接口**：

- 消费：既有 `i18n.NewEmbedTranslator`、`internal/arch_test.go`
- 产出：5 份内嵌 JSON 词典中完整一致的 `tui.*`、`wizard.*`、`inspect.*`、`module.*`、`color.*` 键集合、`arch_test.go` 对 `charm.land/` 渗透拦截规则

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  - 在 `internal/adapter/outbound/i18n/translator_test.go` 编写 `TestFiveLanguageTUICatalogKeyParityAndNonEmpty`：解析 5 份嵌入语言 JSON，断言所有必需的 `tui.*`/`wizard.*`/`inspect.*`/`module.*`（18 项）/`color.*`（10 项）键均存在、5 份文件键集合完全一致且无空值。
  - 在 `internal/arch_test.go` 补充 `TestASTArchitectureBoundaries` 规则：检查 `domain/`、`port/`、`app/` 禁止导入 `charm.land` 前缀包。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/outbound/i18n -run 'TestFiveLanguageTUICatalogKeyParityAndNonEmpty'`
  预期：目标断言失败，报告缺少 `tui.*`/`wizard.*`/`inspect.*`/`module.*`/`color.*` 词条。

- [x] **步骤 3：最小实现**

  - 执行 `go get charm.land/bubbletea/v2@v2.2.0 charm.land/lipgloss/v2@v2.1.1 charm.land/bubbles/v2@v2.2.2 charm.land/huh/v2@v2.0.3`（验证纯 Go `CGO_ENABLED=0`）。
  - 完整补齐 `en.json`、`zh-CN.json`、`zh-TW.json`、`ja.json`、`ko.json` 五份词典的全部 TUI / 向导 / 弹窗 / 18 模块名 / 10 色槽名键与地道译文。
  - 更新 `internal/arch_test.go` 增加 `charm.land` 静态禁令。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal ./internal/adapter/outbound/i18n -run 'TestFiveLanguageTUICatalogKeyParityAndNonEmpty|TestASTArchitectureBoundaries' && go vet ./...`
  预期：全部通过，`go vet ./...` 零报错。

- [x] **步骤 5：提交**

  `git commit -m "feat(T03): add Charm v2 deps, complete 5-language TUI catalogs, and tighten AST arch guard"`

红转绿记录：
- 红：`TestFiveLanguageTUICatalogKeyParityAndNonEmpty` 报告 5 份语言词典缺失全部 `tui.*`/`wizard.*`/`inspect.*`/`module.*`/`color.*` 键。
- 绿：`go get` 引入 Charm v2 四件套（`bubbletea/v2 v2.2.0`、`lipgloss/v2 v2.1.1`、`bubbles/v2 v2.2.2`、`huh/v2 v2.0.3`）、补齐 5 语全量词典并升级 `arch_test.go` 拦截 `charm.land/`，目标测试与 `go vet ./...` 全绿。

---

### 任务 4：全屏配置工作室（`StudioModel` + `PreviewDock` + `RowComposer` + 7 分区表单与弹窗）

**交付与验证**：基于 Bubble Tea v2 + Lip Gloss v2 实现采纳定稿 `v5` 方案 A 的全屏 `agent-hud config` 配置工作室，覆盖顶部全宽双宽/4 宿主/`UiTree`/动态负载实时预览、全量 7 分区 Schema 编辑、稳定双列网格对齐与双行属性标签、模块芯片零内嵌按钮 + 单行操作条 + 全局唯一模块库、五语实时切换、`--project` 安全锁定、SHA-256 冲突三选一与脏退出弹窗及动效可访问性降级；对应 spec ADDED Requirement「全屏图形化 TUI 配置工作室（`agent-hud config`）」及全部 2 个 Scenario。

**界面还原**：
- 对照定稿屏：`.spec-dev/2026-12-07-05-tui-configurator/spec/assets/final-config-studio-v5/index.html`（全部 7 分区、Wide 120 + Narrow 80 + UiTree、`--project` 锁定态、SHA-256 冲突框、脏退出框、`<32` 行矮屏折页签态、`REDUCED_MOTION` 态）与映射表 `.spec-dev/2026-12-07-05-tui-configurator/spec/assets/final-tui-v5-mapping.md` 第 1–3 行。
- 还原要点：① 顶部吸顶全宽预览，`<32` 行自动折为 `[Wide 120 | Narrow 80 | UiTree]` 单页签；② 表单固定左标签列 + 右选项列（超长右列内自动续行，`<90` 列统一切上下堆叠）；③ 每项双行显示「本地化名 + 下方 JSONC 属性路径」；④ 版面编排芯片零内嵌按钮 + 上方单行操作条 + 下方模块库单次唯一锁定，并支持切换编辑 `layout.rows` / `layout.narrow.rows`。

**文件**：

- 创建：`internal/adapter/inbound/tui/theme.go`、`internal/adapter/inbound/tui/motion.go`、`internal/adapter/inbound/tui/preview_dock.go`、`internal/adapter/inbound/tui/studio.go`、`internal/adapter/inbound/tui/studio_layout.go`、`internal/adapter/inbound/tui/studio_forms.go`、`internal/adapter/inbound/tui/modals.go`、`internal/adapter/inbound/tui/run.go`
- 测试：`internal/adapter/inbound/tui/studio_test.go`

**接口**：

- 消费：T01 `port.ConfigUseCase.{LoadEditable,SaveDraft,Undo}`、T02 `port.PreviewUseCase.Preview`（`DraftProfile`/`StateOverride`）、T03 `port.Translator`
- 产出：
  - `tui.Deps{Config port.ConfigUseCase; Preview port.PreviewUseCase; Doctor port.DoctorUseCase; Wire port.WireUseCase; Inspect port.InspectUseCase; Translator port.Translator}`
  - `tui.StudioOptions{CWD string; Project bool; Env map[string]string; ReducedMotion bool}`
  - `tui.NewStudioModel(deps Deps, opts StudioOptions) (*StudioModel, error)`
  - `tui.RunStudio(ctx context.Context, deps Deps, opts StudioOptions, in io.Reader, out io.Writer) (openWizard bool, err error)`
  - `tui.PreviewDock`、`tui.IsReducedMotion(env map[string]string) bool`、`tui.ThemeStyles`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  - 在 `internal/adapter/inbound/tui/studio_test.go` 编写：
    - `TestStudioLiveDraftPreviewFiveLangSingleUseLayoutAndPerModuleMetric`：构造 `StudioModel`（130×40 视口），① 切换 `locale="ja"` 断言 `View().Content` 全量切为日文且每字段保留下方属性路径；② 切到分区 2 断言模块芯片无内嵌操作按钮、上方有单行操作提示条、将 `context` 按 `x` 移回模块库后成功重新加入 `Row 2`，尝试对已在 `Row 1` 的 `git` 重复添加被拦截（全矩阵无重复 ID），并测试切换编辑 `layout.narrow.rows`；③ 切到分区 3 为 `quota` 设 `barStyle="blocks"` 而全局保持 `bar`，断言顶部预览同时呈现水平条与 `▰▱` 且磁盘 `config.jsonc` 零修改；④ 测试 130×26 矮屏自动折页签与 80×40 窄屏统一切堆叠。
    - `TestStudioProjectLockConflictModalDirtyQuitAndReducedMotion`：① `Project=true` 时分区 7 渲染 `ADR-0003` 安全锁定横幅并拒绝新增/删除自定义段；② 修改 `preset` 后按 `q` 弹出脏退出确认框；③ 外部改盘后按 `Ctrl+S` 捕获 `port.ErrConfigConflict` 弹出三选一冲突框并验证 `[R]` 重载与 `[F]` 强存；④ `AGENT_HUD_REDUCED_MOTION=1` 与 `NO_COLOR=1` 下动画关闭、tick 不驱动动态负载变化。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/tui -run 'TestStudioLiveDraftPreviewFiveLangSingleUseLayoutAndPerModuleMetric|TestStudioProjectLockConflictModalDirtyQuitAndReducedMotion'`
  预期：目标断言失败（先建最小导出签名桩，确认行为断言红）。

- [x] **步骤 3：最小实现**

  - 实现 `theme.go`、`motion.go`（`IsReducedMotion`、`LoadAnimator` 160ms tick 驱动平滑上下文/配额波动跨越阈值）、`preview_dock.go`（调用 `PreviewUseCase.Preview` 渲染 Wide 120 + Narrow 80 + 4 宿主 + `UiTree`，`<32` 行自动折页签）。
  - 实现 `studio.go`、`studio_layout.go`（`RowComposer` + 单行 `ActionHintBar` + 单次唯一 `ModulePalette` + `layout.rows`/`layout.narrow.rows` 切换 + `horizontalPadding` + 全 18+ `hideSegments`）、`studio_forms.go`（7 分区全量 Schema 字段、稳定双列网格、双行本地化名+属性名、单模块指标覆写+`barFilled`/`barEmpty`、10 色槽实时校验、阈值 `warn <= critical` + 费用、宿主覆写层、全局 `customSegments` CRUD 及 `--project` 锁定）、`modals.go`（`ConflictModal` / `QuitModal` / 帮助框）与 `run.go`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/tui -run 'TestStudioLiveDraftPreviewFiveLangSingleUseLayoutAndPerModuleMetric|TestStudioProjectLockConflictModalDirtyQuitAndReducedMotion' && go vet ./...`
  预期：全部通过，`go vet ./...` 零报错。

- [x] **步骤 5：还原自查**

  通过离线渲染 `StudioModel.View().Content` 在 3 个视口（130×40 标准宽屏、80×36 窄终端、120×26 矮屏）及多语言（`zh-CN`、`en`、`ja`）和弹窗态对照 `.spec-dev/2026-12-07-05-tui-configurator/spec/assets/final-config-studio-v5/index.html` 与 `final-tui-v5-mapping.md` 逐项核查（双列对齐、双行属性路径、单行操作条、单模块唯一性、无超宽截断），记录发现与修正到执行记录。

- [x] **步骤 6：提交**

  `git commit -m "feat(T04): implement full-screen Bubble Tea v2 Config Studio with live dual-width preview"`

红转绿记录：
- 红：5 项子测试均在目标行为断言失败（`locale` 切换、`ADR-0003` 锁定、脏退出/冲突弹窗、`IsReducedMotion` 均为未实现）。
- 绿：实现完整 8 文件 `Config Studio`；首跑捕获长属性路径 `metrics.modules.quota.barStyle` 在 `leftColW=30` 处被截断，扩宽 `leftColW=34..38` 后全部 5 项测试与 `go vet ./...` 通过。

---

### 任务 5：引导向导（`WizardModel` 嵌入 `Huh v2`）与溢出详情检查弹窗（`InspectModel`）

**交付与验证**：实现 `agent-hud setup` 5 步嵌入式 `Huh v2` 引导向导（实时五语切换 + 顶部实时 HUD 预览 + Step 5 `Detected` 宿主检测预选与第三方 `statusLine` 二次确认）以及 `agent-hud inspect` / `-p` 单键退出检查弹窗（多会话切换、单键 `0–5` 分区筛选、`j/k` 滚动、1s 自动轮询、`r` 强制刷新、无快照降级与纯文本格式化）；对应 spec ADDED Requirements「首次运行分步引导向导」与「渲染会话快照持久化与溢出详情检查弹窗」交互部分。

**界面还原**：
- 对照定稿屏：`.spec-dev/2026-12-07-05-tui-configurator/spec/assets/final-setup-wizard-v5/index.html` 与 `final-inspect-popup-v5/index.html`，组件映射见 `final-tui-v5-mapping.md` 第 4–5 行。
- 还原要点：① 向导 5 步进度条 + 顶部实时 HUD 预览 + 每步双行属性路径 + Step 5 仅预选 `Detected && !Wired && !ForeignOwner` 且勾选 `ForeignOwner` 弹二次确认；② 检查弹窗顶部会话切换条 + `0–5` 过滤条 + 无截断卡片明细 + 1s 自动轮询心跳 + 快照年龄/原生下推诚实标注 + 单键 `q`/`Esc`/`Enter` 退出。

**文件**：

- 创建：`internal/adapter/inbound/tui/wizard.go`、`internal/adapter/inbound/tui/inspect.go`
- 测试：`internal/adapter/inbound/tui/wizard_test.go`、`internal/adapter/inbound/tui/inspect_test.go`

**接口**：

- 消费：T01 `ConfigUseCase.{LoadEditable,SaveDraft}`、T02 `DoctorUseCase.Diagnose` / `WireUseCase.WireWithOptions` / `InspectUseCase.{Inspect,ListSessions}`、T03 `Translator`、T04 `PreviewDock` / `ThemeStyles` / `IsReducedMotion`
- 产出：
  - `tui.WizardOptions{CWD string; Env map[string]string; ReducedMotion bool}`
  - `tui.WizardResult{Saved bool; OpenStudio bool; WiredHosts []string}`
  - `tui.NewWizardModel(deps Deps, opts WizardOptions) *WizardModel`
  - `tui.RunWizard(ctx context.Context, deps Deps, opts WizardOptions, in io.Reader, out io.Writer) (WizardResult, error)`
  - `tui.InspectOptions{CWD string; Host string; SessionID string; Env map[string]string; ReducedMotion bool}`
  - `tui.NewInspectModel(deps Deps, opts InspectOptions) *InspectModel`
  - `tui.RunInspect(ctx context.Context, deps Deps, opts InspectOptions, in io.Reader, out io.Writer) error`
  - `tui.FormatInspectPlain(report port.InspectReport, tr port.Translator, locale string) string`

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  - 在 `internal/adapter/inbound/tui/wizard_test.go` 编写 `TestWizardFiveStepFlowDetectedPreselectAndForeignConfirm`：注入隔离 `DoctorUseCase`/`WireUseCase`/`ConfigUseCase`（仅 `claude` `Detected=true, Wired=false`、`agy` `Detected=true, ForeignOwner=true`，`pi`/`codex` `Detected=false`），Step 1 切 `zh-CN` 验证全步骤实时翻译；Step 5 断言默认仅预勾选 `claude`；手动勾选 `agy` 提交触发第三方冲突二次确认，验证“拒绝”分支仅绑定 `claude` 不传 `Replace: true`，“确认”分支对 `agy` 传 `Replace: true` 且落盘含 `$schema`；另测首步跳过直进 Config Studio（`OpenStudio=true`）。
  - 在 `internal/adapter/inbound/tui/inspect_test.go` 编写 `TestInspectPopupSingleKeyFilterSessionSwitchPollingAndQuit`：注入含 `claude` 与 `codex` 两份快照的 `InspectUseCase`，依次发送 `2`（仅工具区）、`→`（切至 `codex`）、`p`（暂停 1s 自动轮询）、`r`（强制刷新）、`q`（及独立子测试 `Esc`、`Enter`）验证立即返回 `tea.Quit`；另测 `FallbackEmpty=true` 降级卡片渲染与 `FormatInspectPlain` 非空结构化输出。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/tui -run 'TestWizardFiveStepFlowDetectedPreselectAndForeignConfirm|TestInspectPopupSingleKeyFilterSessionSwitchPollingAndQuit'`
  预期：目标断言失败。

- [x] **步骤 3：最小实现**

  - 实现 `wizard.go`：使用 `charm.land/huh/v2` 构建嵌入式 5 步表单并在外层 `Bubble Tea v2` 模型组合进度条、顶部实时 HUD 预览与 Step 5 `ForeignOwner` 二次确认弹窗，保存时调用 `SaveDraft` 生成带 `$schema` 的 `config.jsonc` 并按确认结果调用 `WireWithOptions`。
  - 实现 `inspect.go`：实现 `InspectModel`（1s `tea.Tick` 自动轮询、`0-5` 过滤、`←/→` 会话切换、`j/k` viewport 滚动、`p` 启停轮询、`r` 强制重载、`q`/`Esc`/`Enter` 单键退出、空降级视图）及 `FormatInspectPlain`。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/tui -run 'TestWizardFiveStepFlowDetectedPreselectAndForeignConfirm|TestInspectPopupSingleKeyFilterSessionSwitchPollingAndQuit' && go vet ./...`
  预期：全部通过，`go vet ./...` 零报错。

- [x] **步骤 5：还原自查**

  分别渲染 `WizardModel` 5 步 + 第三方冲突框与 `InspectModel` 活跃态/过滤态/空降级态（120×36 与 80×28 视口），逐项对照 `.spec-dev/2026-12-07-05-tui-configurator/spec/assets/final-setup-wizard-v5/index.html` 与 `final-inspect-popup-v5/index.html` 及 `final-tui-v5-mapping.md`，记录核对与修正到执行记录。

- [x] **步骤 6：提交**

  `git commit -m "feat(T05): implement Huh v2 5-step setup wizard and auto-polling inspect popup"`

红转绿记录：
- 红：7 项子测试均在目标行为断言失败（`SelectedHosts` 为空、无二次确认弹窗、`Inspect` 初始宿主为空与无 `FormatInspectPlain` 输出）。
- 绿：实现 `wizard.go`（同步绑定 `Huh v2` 5 步表单避免 `TitleFunc` 首帧空白）与 `inspect.go`（修复顶栏 `MaxWidth` ANSI 截断及 `FallbackEmpty` 优先展示配额/账本/环境卡片），全部 10 项测试与 `go vet ./...` 通过。

---

### 任务 6：CLI 全量装配（`setup` / 交互 `config` / `inspect` / `-p`）、文档与 6 平台构建验证

**交付与验证**：在组合根 `internal/adapter/inbound/cli/root.go` 完成 `SessionSnapshotStore`、`InspectService` 与 TUI 入口的完整装配（含可注入 TTY 探测与启动钩子），补齐 `setup`、交互 `config [--project] [--wizard]`、`inspect` 与顶层 `-p` 路由及非 TTY/互斥参数/损坏配置守卫，并同步更新 `skills/hud/SKILL.md` 与 `README.md`；对应 spec ADDED Requirements 的全部 CLI Scenario 与 MODIFIED Requirements。

**文件**：

- 修改：`internal/adapter/inbound/cli/root.go`、`skills/hud/SKILL.md`、`README.md`
- 测试：`internal/adapter/inbound/cli/tui_cli_test.go`

**接口**：

- 消费：T02 `cache.NewSessionSnapshotStore` / `app.NewInspectService`、T04 `tui.RunStudio`、T05 `tui.{RunWizard,RunInspect,FormatInspectPlain}`
- 产出：完整 `agent-hud <render|preview|setup|config|inspect|-p|wire|unwire|doctor|daemon|mcp>` CLI 契约

- [x] **步骤 1：写失败测试**（测试名对齐 Scenario）

  - 在 `internal/adapter/inbound/cli/tui_cli_test.go` 编写：
    - `TestCLISetupConfigFirstRunNonTTYMutuallyExclusiveAndCorruptGuard`：验证 ① 无 `config.jsonc` 时 TTY 模式运行 `config` 自动触发引导向导钩子；② 已有有效 `config.jsonc` 时 TTY 模式运行 `config` 打开 Config Studio；③ `config --wizard` 与 `setup` 均触发向导；④ 非 TTY 运行 `setup`/`config`/`config --wizard` 返回 `2`；⑤ `config --project --wizard` 互斥返回 `2`；⑥ 磁盘存在语法损坏 `config.jsonc` 时 TTY 运行 `config` 返回 `2` 且提示修复不改盘；⑦ 既有 `config get/set/unset/undo/reset/schema` 回归不变。
    - `TestCLIInspectAndShortFlagPlainJSONSessionsAndEmptyFallback`：端到端通过 `cli.Run` 先执行 `render --host claude --width 80` 再执行 `doctor --host all`，随后验证 ① `inspect --json` 与 `-p --json` 退出 `0` 且包含真实 `claude` 会话（非 `"SmokeCheck"`）；② `inspect --sessions` 列出已缓存会话；③ 空缓存下非 TTY `inspect` 与 `-p --plain` 退出 `0` 且返回有效降级文本；④ 非法 flag 返回 `2`。

- [x] **步骤 2：确认有效红**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/cli -run 'TestCLISetupConfigFirstRunNonTTYMutuallyExclusiveAndCorruptGuard|TestCLIInspectAndShortFlagPlainJSONSessionsAndEmptyFallback'`
  预期：目标断言失败（`unknown command: setup/inspect/-p`、`config` 无参未调用向导/工作室）。

- [x] **步骤 3：最小实现**

  - 在 `cli.NewDefaultRunner` 装配 `cache.NewSessionSnapshotStore(cacheDir)`（注入 `renderSvc.SetSessionSnapshotStore`）与 `app.NewInspectService(...)`，在 `cli.Deps` 增加 `Inspect port.InspectUseCase` 及可测的 `IsTTY` / `RunStudio` / `RunWizard` / `RunInspect` 函数钩子（默认绑定真实 TTY 检测与 `tui.Run*`）。
  - 在 `Runner.Run` 新增 `setup`、`inspect`、`-p` 分发，更新 `runConfig` 支持交互 `config [--project]`、`--wizard`、互斥检查与损坏配置守卫，保持所有既有子命令与退出码 100% 兼容。
  - 更新 `skills/hud/SKILL.md` 与 `README.md` 补充 `setup`、全屏 `config`、`inspect`/`-p` 与 4 宿主（Claude/Agy/Pi/Codex）说明。

- [x] **步骤 4：确认绿并跑快检**

  运行：`CGO_ENABLED=0 go test -race -v ./internal/adapter/inbound/cli -run 'TestCLISetupConfigFirstRunNonTTYMutuallyExclusiveAndCorruptGuard|TestCLIInspectAndShortFlagPlainJSONSessionsAndEmptyFallback' && go vet ./...`
  预期：全部通过，`go vet ./...` 零报错。

- [x] **步骤 5：提交**

  `git commit -m "feat(T06): wire setup, interactive config, and inspect/-p CLI entrypoints with docs"`

红转绿记录：
- 红：5 项子测试均在目标断言失败（`unknown command: setup/inspect`、无参 `config` 返回 usage 退出 `2`）。
- 绿：在 `cli/root.go` 完成 `SessionSnapshotStore` / `InspectService` / TUI 钩子全量装配并更新 `skills/hud/SKILL.md` 与 `README.md`，全部 9 项子测试与 `go vet ./...` 一次通过。

---

## 执行记录

- **隔离工作区**：`/Users/maverick/workspace/agent-hud/.worktrees/plan/2026-12-07-05-tui-configurator`
- **特性分支**：`plan/2026-12-07-05-tui-configurator`（起点提交：`86474b7`）
- **依赖就绪**：Go 模块缓存可用（T03 引入 Charm v2 依赖），开工前未运行测试。
- **T04 还原自查（Config Studio）**：
  - 对照屏：`final-config-studio-v5/index.html` 与 `final-tui-v5-mapping.md`，实测 130×40、80×36、120×26 视口及 `zh-CN`/`en`/`ja` 渲染帧。
  - 发现并修正：① `studio_layout.go` 行标题重复打印行号（`第 1 1` → 修正为 `行 1`）；② 80 列窄终端下 `PreviewDock` 顶部控制栏超宽 7 列（`maxW=87` → 改用 `wrapChips` 后 `overflows=0`）；③ 120×26 矮屏折页签模式 `renderCanvas` 未扣除边框+内边距 4 列导致 HUD 行尾换行 → 扣除 4 列后单行完整显示；④ 同步五语 `tui.layout.action_bar` 快捷键提示与实际按键一致（`[+/-]`、`[[]/[]]`、`[Tab]`）。
  - 剩余差异：浏览器原型与真实终端字体渲染细节差异（已列于映射表已知偏差）。
- **T05 还原自查（Setup Wizard & Inspect Popup）**：
  - 对照屏：`final-setup-wizard-v5/index.html`、`final-inspect-popup-v5/index.html` 与 `final-tui-v5-mapping.md`，实测 120×36 与 80×28 视口下向导 Step 1 / 第三方冲突二次确认框 / Inspect 活跃态 / `2` 过滤态 / 空降级态。
  - 发现并修正：① `wizard.go` 初始使用 `Huh v2` 异步 `TitleFunc`/`OptionsFunc` 导致首帧表单主体出现空白 `┃` → 改为按当前语言同步构造 `Title`/`Description`/`Options` 并在语言切换时同步刷新；② `inspect.go` 顶栏在着色后调用 `truncateVisible` 截断 ANSI 转义序列 → 改为 `lipgloss.Style.MaxWidth(w)` 保持 ANSI 安全；③ `FallbackEmpty` 空降级模式隐藏空占位卡片，首屏直接呈现配额（含 `STALE` 标注）、费用账本与本机工作区探针；全部视口实测 `overflows=0`。
  - 剩余差异：仅终端字体与浏览器原型差异（见映射表已知偏差）。
- **独立双子代理评审与修复（TDD 红转绿）**：
  - 评审范围：`git diff 86474b7...0760fd6`（由独立只读 Correctness & Spec Reviewer 与 Quality & UI Restoration Reviewer 共同评审）。
  - 全部确认的高/中级问题已先补充复现测试（`review_fixes_test.go`、`inspect_review_fixes_test.go`、`tui_review_fixes_test.go`）确认红后修复转绿（41 项定向测试与 `go vet ./...` 通过，未改任何既有提交测试断言）：
    1. **[High] Studio AltScreen 高度越界与弹窗折行**：右侧编辑区接入 `bubbles/v2/viewport` 并将总高度严格限制在 `<= terminal height`，弹窗改为 `lipgloss.Place` 居中叠加且按钮使用 `wrapChips` 自动折行（实测 120×38 / 80×36 / 120×26 全 7 分区零越界、零水平溢出）。
    2. **[High] Studio 完整 Schema 与编排控制**：Section 2 补齐 `J/K`（及 `Shift+Up/Down`）整行上下移动与 `layout.rows[i]`/`layout.narrow.rows[i]` 路径标注；Section 6 实现真实宿主编辑层（`base`/`claude`/`agy`/`pi`/`codex`），顶栏展示 `hostOverrides.<host>` 徽标并将第 1–5 分区编辑路由到对应宿主覆写层，归零覆写自动清除空对象；Section 7 补齐 `command`/`label`/`timeoutMs`/`cacheTTLMs` 全字段编辑与校验，删除自定义分段同步清理 `layout.rows` 与 `layout.narrow.rows` 引用。
    3. **[High] Wizard 错误吞没、`Esc` 死循环与损坏配置守卫**：`finalizeAndSave` 返回错误且失败时不静默退出；`foreignConfirmOpen` 按 `Esc` 重建 Step 5 表单（带 `WithHeight`/`MultiSelect.Height`）彻底消除重复弹窗死循环，并展示具体备份文件路径；`setup` 与 `config --wizard` 均增加损坏 `config.jsonc` 退出 `2` 守卫；语言切换返回重建表单 `Init()`，过滤输入态不劫持 `g`/`esc`，向导预览条隐藏未绑定快捷键。
    4. **[Med] 五语完整补齐与配置语言传递**：拆分 Section 5 六组独立警告/危急阈值文案键并迁移全部剩余硬编码文案至 5 套语言包（100% 键对齐）；`cli` 将 `config.jsonc` 生效 `locale` 透传至 `InspectOptions.Locale` 与 `WizardOptions.Locale`。
    5. **[Med] Inspect 轮询防倍增、异步刷新与补充采集修复**：引入单调 `pollGen` 代际号与异步 `tea.Cmd` 刷新防 `p` 反复切换导致计时器翻倍及阻塞按键；补充 `State.Quotas` 回退、`ResetText` 与 `SessionUSD` 展示；修复 `mergeCollectorResult` 中 `MCP.ErrorCount` 累加翻倍及 `Tasks`/`Agents` 陈旧问题；`SessionSnapshotStore.LoadLatest` 补齐 `>24h` 过期过滤。
    6. **[Med] Studio 导航栏宽度、`--project` 合并阈值与 `go.mod`**：`NavRail` 调宽至 `26`（内文 `navW-4`）杜绝侧栏折行；`saveDraft` 校验 `--project` 合并全局及 `hostOverrides` 阈值、`warn` 下限钳制至 `1`、`fxRateCNY` 拦截 `NaN/Inf`、脏态跳转向导前先弹窗保护；运行 `go mod tidy` 移除 4 个直接 Charm v2 依赖与 `charmbracelet/x/term` 的 `// indirect` 标记，并用 `term.IsTerminal` 替代 `ModeCharDevice`。
- **全量回归与端到端代验**：
  - 全量回归首次运行捕获 `mergeCollectorResult` 对宿主权威 `MCP.ServerCount` 覆盖回归，恢复保护后提交（`1f78848`），复跑 `CGO_ENABLED=0 go test -race ./...`（29 包 167 项全绿）与 `make build-all`（6 平台 7.1M–7.9M 静态构建全绿）。
  - 真实二进制 `dist/agent-hud-darwin-arm64` + 真实 `pty.openpty()` 端到端代验 5 项清单全部 `pass`，完整报告落盘于 `acceptance/acceptance-report.md`。
