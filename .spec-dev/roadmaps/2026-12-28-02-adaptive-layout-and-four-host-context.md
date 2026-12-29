---
spec_dev_roadmap:
  version: 1
  project: adaptive-layout-and-four-host-context
  status: active
---

# 自适应宽/窄双布局与四端上下文精准化 Roadmap

## 目标

先通过统一四锚点骨架与宽/窄双套独立预设彻底重设计 `agent-hud` 的状态栏视觉与窄屏防缺失体验，随后借鉴 [`ifelseboyxx/agy-hud`](https://github.com/ifelseboyxx/agy-hud) 的上下文预算对账与只读本地遥测思路，系统性调研并统一增强四个宿主（Antigravity CLI `agy`、Claude Code、Pi、Codex CLI）的真实有效上下文预算、压缩后估算、分项 Token 剖析与精准吞吐/TTFT 契约。

## 分解边界

按**独立子系统（展示排版层 vs 底层宿主数据采集/上下文语义层）**切分为 2 个顺序子项目：
1. `#1 adaptive-layout-redesign`：聚焦展示与配置契约（宽/窄双套独立预设、材质 3 精修实心条、四端统一四角锚点、Agy 双行右对齐配额、具名 MCP、独立 `sandbox`、静默状态与 `cost.enabled` 默认关闭），零新依赖、立即可交付；
2. `#2 four-host-context-accuracy-and-telemetry`：聚焦四宿主上下文与底层遥测数据准确度（包括借鉴 `agy-hud` 的有效自动压缩上限 vs 名义窗口对账、`AGY_CLI_AUTO_COMPACT_OVERRIDE`、压缩后固定开销+摘要估算、Orchestrator 双角色瓶颈、`CGO_ENABLED=0` 下纯 Go 只读 SQLite/Protobuf 方案评估，以及对照 Claude/Pi/Codex 各自宿主上下文与压缩语义实现四端对齐）。

## 子项目

| # | 子项目 | 范围（一句话） | 依赖 | 状态 | 特性目录 |
|---|--------|--------------|------|------|---------|
| 1 | adaptive-layout-redesign | 重设计材质 3 视觉、宽/窄双套独立预设与四宿主/3P API 自适应布局（定稿 `final-hud-v8`） | — | delivered | `.spec-dev/2026-12-28-01-adaptive-layout-redesign` |
| 2 | four-host-context-accuracy-and-telemetry | 借鉴 `agy-hud` 并面向 4 个 Agent（Agy/Claude/Pi/Codex）统一设计有效上下文预算、压缩后估算、分项 Token Breakdown 与本地遥测准确度增强 | #1 | in-progress | `.spec-dev/2026-12-29-01-four-host-context-accuracy-and-telemetry` |

## 原始需求

> 重新设计一下布局，现在太拥挤、太丑（需要考虑4个agent各自的特性和实际的情况与接入第三方api时的情况），窄屏和宽屏情况需要有2套不同的布局以避免窄屏情况下超宽导致部分内容缺失
>
> （后续追加）等等，先看看 https://github.com/ifelseboyxx/agy-hud 这个项目是怎么处理agy上下文问题的，看看有没什么能学习的 -> 1 记入roadmap看看后续怎么同时支持4个agent

## 上下文胶囊

### #1 adaptive-layout-redesign

- **关键裁决**：
  - 已完成视觉澄清与定稿审查（`final-hud-v8`，已离线归档至 `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8/index.html`）并获批完整设计。
  - 保留 `ADR-0011` 单行不折行、全域垂直预算、10 色槽与六边形架构守卫。
- **探索指针**：
  - `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/adaptive-layout-redesign-design.md` — 本子项目获批完整 spec。
  - `.spec-dev/2026-12-28-01-adaptive-layout-redesign/spec/assets/final-hud-v8-mapping.md` — 组件映射表与还原要点。
- **已扫范围**：已通读 `internal/domain/{hud,config,layout}`、`internal/app/{render_service,cost_resolver,telemetry_eval,activity_merge,preview_service,config_service}`、四宿主 normalizer、workspace/transcript 采集器、`adapters/pi/state.ts`、双发射器、TUI 配置工作室、Schema 与 5 语词典。
- **留给后继的注意事项**：
  - `cost.enabled` 默认 `false` 但上下文窗口解析 `ResolveContextWindow` 已完全解耦，`#2` 增强四宿主上下文预算与自动压缩阈值时请保持该解耦契约，不得重新绑定计费开关。
  - `ActiveSegmentCapabilitiesForProfile` 与 `ProvenanceResolved`/`Explicit*` 负责采集剪枝与宽/窄行来源追踪；若 `#2` 在 `agent-hud -p` 或状态栏增加新上下文/遥测字段，需同步评估对 76/80 列窄屏与 `minimal` 零 Transcript 采集门控的影响。
  - `CostStateBaseline` 已收敛为 Spec 6 字段 CAS，`layout.SanitizeExternalModelIdentifier` 与 `adapters/pi/state.ts` 保持双端对称防凭据泄露规则；`#2` 新增只读 SQLite/Protobuf 采集时须继续严守 `CGO_ENABLED=0` 与零敏感明文持久化红线。

### #2 four-host-context-accuracy-and-telemetry

- **关键裁决**：
  - 本子项目不阻塞 `#1` 交付；启动设计时须同时审视 4 个 Agent（Agy、Claude Code、Pi、Codex CLI）的上下文预算模型与数据来源，避免仅针对 Agy 做特化而割裂四端体验。
  - 需明确评估两层能力：
    1. **轻量零依赖层**：`AGY_CLI_AUTO_COMPACT_OVERRIDE` 精确解析、有效压缩上限 vs 名义窗口对账（冷启动/切模型诚实降级纯 `%`）、`max(ctxUsed, providerInputTokens)`、二进制窗口 `1_048_576 -> 1M` / `2_097_152 -> 2M` 友好格式化，以及复审 Claude/Pi/Codex 在压缩后与 `/model` 切换后的上下文边界。
    2. **深度本地遥测层**：在遵守 `CGO_ENABLED=0` 静态单二进制前提下，评估读取 Agy `<cliHome>/conversations/<convId>.db`（`gen_metadata.data` + `steps.step_payload` protobuf：`ctxMax`/`ctxUsed`/`TokenBreakdown`/`ttft`/`stream`/`CortexStepCheckpoint` 压缩摘要字节估算、Orchestrator `planner`/`executor` 双角色 `min(ctxMax)`、Zero-Mutation WAL 只读临时快照与增量缓存）的实现方案（`modernc.org/sqlite` 体积权衡 vs 极简只读 SQLite page/B-tree 解析器），并规划如何在 `agent-hud -p` 统一呈现四端上下文分项与压缩诊断。
- **探索指针**：
  - `https://github.com/ifelseboyxx/agy-hud`（已通读 `docs/host-contracts.md`、`src/core/context-budget.ts`、`src/core/context-breakdown.ts`、`src/collectors/telemetry-context.ts`、`src/collectors/compaction.ts`、`src/collectors/telemetry.ts`、`src/render/telemetry-format.ts`）— Agy SQLite/Protobuf 契约、Zero-Mutation WAL 只读复制策略、有效压缩预算对账状态机与压缩后固定开销估算参考。
  - `.spec-dev/2026-12-25-02-agy-display-and-threshold-accuracy/spec/agy-display-and-threshold-accuracy-design.md` — 历史针对 Agy 物理窗口 vs 压缩上限的排查记录与既有测试基线（续接时需显式确认是否调整该口径或以可配置模式并存）。
  - `internal/adapter/outbound/host/{agy,claude,pi,codex}/normalizer.go` — 四宿主当前 stdin 上下文归一化入口。
  - `internal/adapter/outbound/collector/transcript/{cursor,claude_speed,codex_speed}.go` — 四宿主当前 transcript/rollout 上下文回填与 `CHECKPOINT`/`compact_boundary` 处理。
  - `internal/app/{cost_resolver,telemetry_eval,inspect_service}.go` — 上下文窗口解耦解析与 `agent-hud -p` 会话检视渲染入口。
- **已扫范围**：已完成 `agy-hud` 上下文与只读 SQLite 核心源码调研，以及 `agent-hud` 现行 Agy/Claude/Codex 上下文归一化与 transcript 处理现状盘点；续接时需补查 Pi 压缩事件与 Claude/Codex 真实 auto-compact 阈值/分项数据来源，以及 `CGO_ENABLED=0` 纯 Go SQLite 选型实测。
- **留给后继的注意事项**：

## 备注

- 全局架构硬约束：`CGO_ENABLED=0` 静态单二进制、六边形单向依赖（`internal/arch_test.go`）、`render`/`hook` 恒返回退出码 `0` 且热路径零同步网络、5 语词典键完全一致。
