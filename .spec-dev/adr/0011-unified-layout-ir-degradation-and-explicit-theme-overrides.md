# ADR-0011: 统一单次扣减 LayoutIR、五级单行渐进降级与显式主题覆写标记

**Status**: Accepted (2026-12-14)

`agent-hud` v2 视觉重构（`#3 visual-layout-themes-and-parity`）在引入真实左右/顶部留白、6 套内置 TrueColor 主题与 4 级路径智能压缩时，暴露出旧架构的三处结构性隐患：① `horizontalPadding` 在 4 个 `HostNormalizer.DetectWidth` 各自扣减，在 `WidthOverride > 0`（Pi Daemon / CLI `--width` / Preview）时漏扣减，且若 `ansi.Emitter` 再扣会产生双倍扣减；② 超宽时 `Builder` 与 `ansi.Emitter` 将单行拆为多行，在窄屏频繁跳高并挤压宿主底部提示栏；③ Codex `uitree/color.go` 通过与 `config.DefaultTheme().Colors` 做值判等决定是否输出原生 `status-*` 语义色，引入多套主题或用户显式设置与默认同值颜色时会失效。决定在保持 `port.HostNormalizer` 与 `port.TargetEmitter` 接口签名的前提下（增补 [ADR-0002](0002-two-stage-layout-ir-pipeline.md) 与 [ADR-0005](0005-codex-mcp-uitree-and-surgical-toml.md)）：

1. **全链路单次宽度扣减与垂直预算收口至纯领域 `domain/layout`**：`RenderService`（含 `RenderFallback`）向 `HostNormalizer.DetectWidth` 恒传 `0` 取宿主容器净宽 `HostWidth`；唯一扣减点收口至 `layout.Builder.Build`（写入 `LayoutIR.{HostWidth,ContentWidth,PaddingLeft,PaddingRight,PaddingTop,RowGap,AlignMode,MinGap,NoColor}`），由 `layout.ApplyVerticalBudget` 在出现配置恢复 `Notice`、Pi 第三方 `setStatus` 或受限终端高度时按 `PaddingTop -> RowGap -> 末行` 确定性收敛；Pi 通过 IPC 透传 `surface`/`terminal_height`/`has_extension_status` 使 `below`/`above` 默认抑制 `paddingTop`，Codex `UiTree` 仅映射原生 `col.gap`/`row.gap`/`justify` 三层间距而不伪造空白外边距节点；家目录 `HomeDir` 与 `NoColor` 由 `app` 从 `Env` 注入 `CanonicalState`（`json:"-"`）守住 `domain` 零 IO 门禁。
2. **以五级单行渐进降级彻底取代超宽拆行**：`Builder` 按「L1 动态路径压缩（`>=8` 列底线，计入 `(+N)`）→ L2 Git 紧缩 → L3 5 格柱 → L4 剥离次要括号 → L5 固定低优优先裁剪与终极字素簇截断」确保每行严格 `<= ContentWidth`，`ansi.Emitter` 同步废除超宽拆行逻辑且行末不输出尾随空格。
3. **以值类型显式覆写标记替代 `DefaultTheme()` 值判等**：`PresetProfile` 保持 `Theme.Name`/`Separator`/`Colors` 为零值，由 `EffectiveTheme()` 填充所选内置主题（6 套 R5 TrueColor 调色板，空轨继续复用 `RoleSeparator` 不增第 11 色槽）并填充非序列化 `ExplicitName bool` 与可比较 10 槽 `ColorOverrideMask`；Codex 仅在 `!ExplicitName && !ExplicitColors.Has(role)` 时映射 `status-*` 语义色；`capsule` 仅对 Row1 `status`/`model` 标 `Span.Capsule=true`（统一计 `+2` 列宽，在 `NO_COLOR`/Codex 降级等宽 `[text]`）。

被否方案：
- **在 `ansi.Emitter` 各自扣减外边距**：导致 `Builder` 与 `Emitter` 预算口径分裂，无法统一驱动 L1 路径预算与 Pi/Preview 一致性。
- **在 Codex `UiTree` 用空白文本节点模拟 `paddingLeft`/`paddingTop`**：浪费 `256` 节点配额，且旧版 `row(wrap)` 换行后次行无法保持缩进。
- **保留超宽拆行或新增第 11 个 `barEmpty` 颜色槽**：超宽拆行破坏底栏防遮挡契约；新增第 11 色槽会无必要膨胀 Schema/TUI/五语词典。
