# Acceptance Report: agent-hud 本机 4 端真 CLI + iTerm2 `cua-driver` 实机验收

> Time: 2026-12-08 08:35 +08:00 | Trigger: 直接调用（`/acceptance-qa` + `cua-driver`） | Scope: C-01~C-06 全覆盖（3 大 TUI 界面 + 本机 `claude 2.1.337`、`agy 1.5.25`、`pi 1.8.0`、`codex 0.174.0` 全 4 端真机，会话级零污染隔离）
> Spec: `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`（及 `#1`/`#2`/`#3` 现行宿主契约）
> Prototype: `assets/final-config-studio-v5/index.html`、`assets/final-setup-wizard-v5/index.html`、`assets/final-inspect-popup-v5/index.html`、`assets/final-tui-v5-mapping.md`
> Runtime: `main @ aaf915c` 编译的 `/tmp/agent-hud-qa/bin/agent-hud`，运行于 macOS arm64 独立 `iTerm2` 窗口（`1332×823`，`cua-driver 0.73.3` 前台驱动与截图），使用隔离 `XDG_{CONFIG,CACHE,DATA}_HOME=/tmp/agent-hud-qa/*` 与会话级隔离参数

## Result

**功能核心全通，因 `C-02` 存在 1 项真实终端视觉轻微折行（`warn`），按 `acceptance-qa` 规则整体标为「未完成（5 pass / 1 warn / 0 fail）」**，请用户据此判断是否接受或针对下述真实终端细节做微调。

## Checklist

| # | 行为 / 检查项 | 怎么看 | 预期 | 实际 | 状态 | 证据 |
|---|---|---|---|---|---|---|
| C-01 | `agent-hud setup` 5 步向导与本机真实 4 宿主检测 | 在独立 `iTerm2` 窗口启动 `agent-hud setup`，按 `↑` 切英文、`↓` 切回中文，步进至 Step 5 核对本机 4 宿主状态，勾选 `claude`（第三方冲突）按 `Enter` 触发二次确认弹窗，再按 `Esc` + `↓` 核对返回 | 五语实时重译；Step 5 仅预选 `pi`/`codex`（不预选 `claude`/`agy`）；勾选 `claude` 弹出含具体备份路径的二次确认框；`Esc` 平滑返回 Step 5 不死循环且 `Esc` 退出不改盘 | 自动识别 `zh-CN`；按 `↑` 整屏与 HUD 预览即时切换英文；Step 5 精确显示 `claude`/`agy` 第三方冲突未勾选、`pi`/`codex` 已检测到并默认预勾选；勾选 `claude` 弹出双线金框并展示 `/tmp/agent-hud-qa/data/agent-hud/backups/claude-statusline.json`；`Esc`+`↓` 正常回到 Step 5 聚焦 `agy` | `pass` | `screenshots/c01-wizard-step1-init.png`, `c01-wizard-step1-live-en.png`, `c01-wizard-step5-hosts.png`, `c01-wizard-step5-foreign-modal.png`, `c01-wizard-step5-esc-back.png` |
| C-02 | `agent-hud config` 全屏 Config Studio（对照 `v5` 定稿视觉与保注释保存） | 写入含手写中英文注释的隔离 `config.jsonc`，在 `iTerm2` 启动 `agent-hud config`，依次切分区 `1`、`2`、`3`（单模块 `quota` 改 `barStyle="blocks"`）、`5` 并按 `Ctrl+S` 保存，再开 `config --project` 看分区 `7` | 顶部「宽屏 120 + 窄屏 80」双预览无折行错乱；7 分区左导航不折行、右表单双列对齐+双行属性路径；分区 2 芯片零内嵌按钮+顶部单行操作条；分区 3 `quota` 阶梯柱与 `context` 水平条同屏生效；分区 5 区分警告/危急标签；`Ctrl+S` 100% 保留手写注释并生成 `.undo.jsonc`；`--project` 分区 7 显示 `ADR-0003` 锁定 | 所有功能、双列对齐、双行属性路径、单模块 `blocks` 实时预览、6 组独立阈值中文标签、手写注释保留与 `.undo.jsonc` 逐字节备份、`ADR-0003` 锁定均完全符合预期；**唯实机视觉观察发现**：`窄屏 80` 预览框中 Row 1 右对齐的 `14m \| $0.48` 折到了框内第 2 行（主因 `iTerm2` 字体下 CJK/Unicode 图标 `⎇` 渲染宽度超出 1–2 列），且深色背景下 `bright_black` 辅助文字对比度偏低 | `warn` | `screenshots/c02-studio-sec1-zh.png`, `c02-studio-sec2-layout.png`, `c02-studio-sec3-metrics.png`, `c02-studio-sec5-saved.png`, `c02-studio-sec7-project-lock.png` |
| C-03 | `claude 2.1.337` 真机底部状态栏 + `agent-hud -p` 联动 | `claude --settings /tmp/agent-hud-qa/claude-settings.json` 启动真实 Claude Code，信任仓库后截图底栏；随后运行 `agent-hud -p`、按 `p` 暂停 1s 轮询、按 `q` 单键退出 | 真实 Claude Code 底部渲染 `agent-hud` 中文状态栏且不报错；生成 `0600` 会话快照；`agent-hud -p` 显示真实 `claude` 会话（`GLM-5.4 · CPA`）与工作区补采信息、`p` 切换暂停徽标、`q` 单键关闭 | 底栏完整单行呈现 `GLM-5.4 · CPA \| 上下文 0% (0/500k) \| agent-hud \| ⎇ main [?2] ... 0m \| $0.00 (今日 $0.00)`（含 OSC-8 链接下划线）；生成 `0600` 快照 `claude-763babf9...json`；`agent-hud -p` 完整中文展示会话、Git 与实时内存，`p` 切换至「1s 自动刷新：已暂停」，`q` 单键退出 | `pass` | `screenshots/c03-claude-statusline.png`, `c03-inspect-claude-popup.png`, `c03-inspect-paused.png` |
| C-04 | `agy 1.5.25` 真机底部多行状态栏 + `agent-hud -p` 多会话联动 | `agy --settings /tmp/agent-hud-qa/agy-settings.json` 启动真实 Antigravity CLI，截图底栏；退出后运行 `agent-hud -p` 核对 `agy` 与 `claude` 多会话切换及真实配额快照 | 真实 Agy CLI 底部正常渲染并继承 C-02 保存的 `quota.barStyle=blocks`；`agent-hud -p` 同时列出 `agy` 与 `claude` 会话并显示真实本地配额快照 | Agy 底栏两行无错位渲染：`Gemini 4 Neon (XHigh) (xhigh) \| 上下文 0% (0/1M) \| agent-hud \| ⎇ main [?2] ... 0m` 与第 2 行 4 个阶梯柱真实额度（`8% (4h41m)` 绿、`62% (4d)` 黄）；`agent-hud -p` 顶栏同时出现 `agy:default` 与 `claude:763babf9...` 且展示 `agy: 5h 0% \| 5h 9% \| 3p-weekly 0% \| gemini-weekly 63%` | `pass` | `screenshots/c04-agy-statusline.png`, `c04-inspect-agy-multi.png` |
| C-05 | `pi 1.8.0` 真机扩展 + 伴生 Daemon 差分渲染与自动退出 | `AGENT_HUD_BIN=/tmp/agent-hud-qa/bin/agent-hud pi --no-extensions -e ./adapters/pi/index.ts` 启动真实 Pi，运行 `agent-hud doctor --host pi --json` 检查 daemon，退出 Pi 后确认 daemon 进程自动退净 | Pi 全屏模式底部实时渲染状态栏且无超宽崩溃；伴生 `daemon.sock`（`0600`）自动拉起并可被 `doctor` 探测；退出 Pi 后空闲自动退出不留僵尸进程 | Pi 底部清晰渲染 `● 就绪 \| z.ai/glm-5.3 (max) \| 上下文 0% (0/1M) \| agent-hud \| ⎇ main [?2] ... 0m`；`doctor` 证实 `daemon.running=true, pid=71034, activeConnections=2` 且生成 `pi-01a25311...json`；关闭 Pi 后 `pid 71034` 经空闲期自动退出（`DAEMON 71034 EXITED CLEANLY`） | `pass` | `screenshots/c05-pi-statusline.png`；`doctor --host pi --json` |
| C-06 | `codex 0.174.0` 真机 MCP `UiTree` 状态栏 + 4 端联合检查弹窗 | 在隔离 `CODEX_HOME=/tmp/agent-hud-qa/codex-home`（先通过 `agent-hud wire --host codex` 配置，零改动 `~/.codex/config.toml`）启动真实 Codex `0.174.0`，截图 MCP `UiTree` 状态栏；退出后启动 `agent-hud -p` 与 `inspect --sessions` | Codex 底部通过 `agent-hud mcp` 渲染结构化 `UiTree` 状态栏（含右对齐 `spacer` 与真实额度）；`agent-hud -p` 同屏展示全部 4 端真实会话及跨端 `provider-openai` + `agy` 配额快照 | Codex 冷启 MCP 后底部 2 行渲染 `● 就绪 \| GPT-6.2-Astra (max) [FAST] \| 上下文 0% \| agent-hud \| ⎇ main [?2] ... 0m` 与第 2 行阶梯柱 `7天 ▰▰▰▰▱▱▱▱▱▱ 45% (2d7h)`；`agent-hud -p` 顶栏同时显示全部 4 端（`codex` / `pi` / `agy` / `claude`）并合并展示 `provider-openai: 7d 45% (重置 2d7h)` 与 `agy` 额度快照 | `pass` | `screenshots/c06-codex-after-init.png`, `c06-inspect-all-4-hosts.png`；`inspect --sessions` |

## Gaps / Findings

### 1. 需关注项（导致 C-02 记 `warn`）
- **Config Studio「窄屏 80」预览框 Row 1 换行（[c02-studio-sec1-zh.png](screenshots/c02-studio-sec1-zh.png)）**：在真实 `iTerm2` 字体下，80 列窄屏预览盒（`PreviewNarrow.Width(86)`，扣除边框与左右内边距后实际内容宽 82 列）里 Row 1 右对齐的 `14m | $0.48` 发生了 1 行折行。初步判断与 `⎇` 等 Unicode 符号或宽屏/窄屏宽度计算余量偏紧有关（待修复阶段验证确认）。

### 2. 真机发现的体验优化建议（不影响通过，留给用户决定是否后续打磨）
1. **iTerm2 深色主题下弱化色对比度偏低**：`theme.colors.muted` 默认 `bright_black` 在深灰主题下（如 `上下文`、`5小时`、`14m`、`(100k/1M)`）对比度偏暗，可考虑换用更清晰的灰蓝色或可调对比度默认值。
2. **Inspect 内存原始字节格式（[c03-inspect-claude-popup.png](screenshots/c03-inspect-claude-popup.png)）**：`内存: 77.8% (13369720832/17179869184 bytes)` 直接显示字节整数，换算成 `12.4/16.0 GB` 会更易读。
3. **Agy 真机负载细节（[c04-agy-statusline.png](screenshots/c04-agy-statusline.png)）**：① `Gemini 4 Neon (XHigh) (xhigh)` 因 Agy `display_name` 本身已带 `(XHigh)`，拼接 effort 后出现重复；② 两个 5h 额度桶（如 `claude-5h` 与 `gemini-5h`）在短标签下均显示为 `5小时`，缺少来源区分。
4. **Codex MCP `UiTree` 文本间距（[c06-codex-after-init.png](screenshots/c06-codex-after-init.png)）**：第 1 行与第 2 行中 `|` 与文字、柱状图与 `0%`/`45%` 之间略显紧凑（`0%|agent-hud|⎇main`、`45%(2d7h)`），可在 `UiTreeEmitter` 中适当增加 1 空格呼吸感。

### 3. 零污染核对结果
- `/Users/maverick/.claude/settings.json`：SHA-256 **100% 一致（0 字节变动）**
- `/Users/maverick/.gemini/antigravity-cli/settings.json`：SHA-256 **100% 一致（0 字节变动）**
- `/Users/maverick/.codex/config.toml`：SHA-256 **100% 一致（0 字节变动）**
- `/Users/maverick/.pi/agent/settings.json`：`pi 1.8.0` 首次在本机启动时自身将顶部 `"lastChangelogVersion"` 从 `"1.5.0"` 递增为 `"1.8.0"`，全部 `"packages"`（含 `pi-shannon-statusline`）与其余配置项 **100% 未动**。
- 隔离临时目录 `/tmp/agent-hud-qa`、独立 `iTerm2` QA 窗口、`cua-driver` 会话 `qa-agent-hud` 及隔离 Codex 后台进程均已全部清理完毕。

## Not Covered

- **真实 LLM 对话轮次（含工具调用 / TodoWrite / Subagents 产生）**：本次验收未在 4 个 CLI 中发送真实计费对话请求，因此运行中工具/任务/子代理卡片在真实 CLI 会话下呈现为空状态文案（已在先前单元测试与隔离 transcript 端到端测试中验证有数据渲染）。
- **真实写盘 `wire --replace` + `unwire` 覆盖用户宿主配置**：按用户授权选择 A1（零污染会话隔离），未改写本机真实 `~/.claude` / `~/.gemini` / `~/.pi` / `~/.codex` 配置文件。
