# ADR-0006: 采用 Charm v2 纯 Go TUI 栈、顶部全宽实时预览、乐观锁 JSONC 差量回写与去重会话快照

**Status**: Accepted (2026-12-08)

`agent-hud` 路线图子项目 `#4 tui-configurator` 需要交付首次引导向导（`setup`）、全屏实时预览配置工作室（`config`）与溢出详情检查弹窗（`inspect` / `-p`），同时严守 `CGO_ENABLED=0` 6 平台交叉编译、六边形单向依赖（`internal/arch_test.go`）、`config.jsonc` 100% 注释保留以及 `render` 热路径零阻塞红线。决定：

1. **采用 Charm v2 纯 Go TUI 栈（`charm.land/bubbletea/v2` + `lipgloss/v2` + `bubbles/v2` + `huh/v2`）并严格隔离在 `internal/adapter/inbound/tui`**：`huh/v2` 原生基于 `bubbletea/v2` 且 `Form.View() string` 可直接嵌入分栏画布，全栈无 CGO，通过 `internal/arch_test.go` 阻断 `charm.land/` 渗透至 `domain`/`port`/`app`。
2. **全屏配置器采用顶部全宽双宽实时预览 + 下方 7 分区左导航 / 右表单（方案 A），并复用单方法 `PreviewRequest` 零写盘预览内存草稿**：保证 120 列宽屏 HUD 在常见 120–140 列终端内 100% 无折行验证 `rightAlign`，矮屏（`<32` 行）自动收折为单页签；配置写回在 `paths.AcquireFileLock` 独占锁下执行 SHA-256 乐观锁校验、`.undo.jsonc` 备份与基于 `domain/config.DiffProfile` 的最小化 `hujson` CST 补丁。
3. **在 `RenderService` 非冒烟路径变更去重持久化轻量 `SessionSnapshot`（`<cacheDir>/sessions/`，`0600`）**：`DoctorService` 冒烟渲染固定设 `SkipSnapshot=true` 避免 `"SmokeCheck"` 覆盖真实会话；`InspectService` 加载快照并对窄屏裁剪跳过的本地探针实时补采，支撑 `inspect`/`-p` 全量展开与 1s 自动轮询。

被否方案：
- **Charm v1（`github.com/charmbracelet/*`）**：已进入维护代际且与 `charm.land/huh/v2` 不兼容。
- **三栏左右分屏或底栏预览**：在标准 120–140 列终端内右栏不足 60 列导致 120 列 HUD 被迫折行/横向滚屏，或 7 分区横向 Tab 易换行拥挤。
- **不持久化会话快照、仅现场采集本地探针**：无法查看被状态栏窄屏截断的上下文精确用量、运行中/已完成工具、子代理与任务明细。
