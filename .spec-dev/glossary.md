# agent-hud 共享领域术语表（Ubiquitous Language）

- **归一化会话状态（CanonicalState）**：抹平不同 Agent CLI 原始输入语义差异（如已用比例 vs 剩余比例、不同宽度来源）后的宿主无关会话快照聚合。_Avoid_：RawPayload、StdinData。适用域：核心领域（`domain/hud`）。来源：`.spec-dev/2026-12-07-02-core-and-subproc-hosts/spec/core-and-subproc-hosts-design.md` 关键决策与方案设计。
- **抽象排版树（LayoutIR）**：由纯领域排版服务生成的、不包含具体终端 ANSI 转义码或宿主特定 JSON 标签的中间排版值对象树（含行、左右对齐槽、指标条、徽标、文本与链接节点）。_Avoid_：AnsiBuffer、RawLines。适用域：排版领域（`domain/layout`）。来源：`ADR-0002` 与 `#1` 获批设计。
- **指标呈现规范（MetricDisplaySpec）**：控制比例或容量型模块如何展示的正交值对象，由数值格式 `valueFormat`（`percent` / `fraction` / `both` / `none`）与图形柱样式 `barStyle`（`none` / `bar` / `blocks`）两个独立维度组成。_Avoid_：ProgressMode。适用域：排版与配置领域（`domain/config`、`domain/layout`）。来源：用户澄清决定与 `#1` 获批设计。
- **宿主归一化器（HostNormalizer）**：将特定 Agent CLI（如 `claude`、`agy`、`pi`、`codex`）的原生状态输入与列宽规则翻译为 `CanonicalState` 的出站端口。_Avoid_：HostParser。适用域：端口与宿主适配（`port`、`adapter/outbound/host`）。来源：`#1` 获批设计。
- **目标发射器（TargetEmitter）**：将 `LayoutIR` 序列化并消毒为特定宿主消费格式（如终端 SGR/OSC-8 ANSI 文本或 Codex `UiTree` JSON）的出站端口。_Avoid_：Printer。适用域：端口与发射适配（`port`、`adapter/outbound/emitter`）。来源：`ADR-0002` 与 `#1` 获批设计。
- **宿主绑定（Wire / Unwire）**：在校验既有 `statusLine` 所有权并建立原配置备份的前提下，将稳定数据目录下的 `agent-hud` 原生二进制绑定至宿主配置文件或从中恢复原配置的操作。_Avoid_：OverwriteSettings。适用域：宿主集成（`app`、`adapter/outbound/storage/settings`）。来源：`#1` 获批设计。
- **伴生守护进程（Companion Daemon）**：单用户按需拉起、由多个活跃宿主连接复用、并在最后一个连接断开且空闲宽限期满后自动退出的本地 IPC 渲染进程（POSIX Unix Domain Socket / Windows Named Pipe）。_Avoid_：BackgroundService、GlobalDaemon。适用域：守护进程与本地 IPC（`adapter/inbound/daemon`）。来源：`.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md` 与 `ADR-0004`。
- **提供方配额作用域（Provider Quota Scope）**：按模型提供方（如 `anthropic`、`openai`、`openai-codex`、`google`）归一化的跨宿主本地配额快照命名空间，使不同 Agent CLI 在使用同一提供方模型时共享 5 分钟内新鲜配额而不跨提供方污染。_Avoid_：GlobalQuota、HostQuota。适用域：核心领域与缓存（`domain/hud`、`app`、`adapter/outbound/storage/cache`）。来源：`.spec-dev/2026-12-07-03-daemon-and-pi-adapter/spec/daemon-and-pi-adapter-design.md`。
