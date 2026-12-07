# Acceptance Report: codex-mcp-adapter

> Time: 2026-12-07 | Trigger: 询问门 | Scope: A1（6 平台静态构建 + 四端插件清单共存校验）、A2（真实编译二进制 `agent-hud mcp` stdio / `preview` / `wire` / `unwire` / `doctor` 冒烟）、A3（隔离 `CODEX_HOME` 下本机 `codex-cli 0.174.0` 插件市场安装、`config.toml` 解析与特性开关联动实测）
> Spec: `.spec-dev/2026-12-07-04-codex-mcp-adapter/spec/codex-mcp-adapter-design.md`（及 `ADR-0005`）
> Prototype: 不适用（Codex 端输出结构化 `UiTree` JSON，沿用 `#1` 视觉体系）
> Runtime: macOS arm64 · Go `1.27.4` · Node `v26.8.2` · `codex-cli 0.174.0` · 候选提交 `b19d21b`（分支 `plan/2026-12-07-04-codex-mcp-adapter`）

## Result

**通过（已选范围 A1–A3 全部 `pass`，无 `fail` / `warn`；交互式 Codex TUI 终端肉眼观感检查记入 Not Covered）**。

- **全量回归**：
  - `CGO_ENABLED=0 go test -race -count=1 ./...`：**`105 passed in 28 packages`**（`pass`，含 `TestASTArchitectureBoundaries` 零反向依赖与零竞态）
  - `node --test adapters/pi/__tests__/*.test.ts`：**`9 passed, 0 failed`**（`pass`）

## Checklist

| 编号 / 行为 | 怎么看 | 预期 | 实际 | 状态 | 证据 |
|---|---|---|---|---|---|
| A1：6 平台 `CGO_ENABLED=0` 静态构建与校验和 | `make build-all && make checksums` | 产出 `darwin/linux/windows` × `arm64/amd64` 6 个静态二进制（含 `BurntSushi/toml` 与 `go-winio`）及 `checksums.txt` | 6 个二进制全部退出码 `0`（4.4M–4.9M），`checksums.txt` 542B 含全部 6 条 SHA-256 摘要 | `pass` | `make build-all && make checksums` 原始输出 |
| A1：四端清单零冲突校验（Claude / Agy / Pi / Codex） | `make validate-plugins` + `TestCodexPluginManifestsAndMultiHostCoexistence` + Pi 清单测试 | Claude/Agy 插件校验通过且 Agy `mcpServers 0`（无根 `.mcp.json` 污染）；Pi 清单零宿主依赖告警；Codex 清单字段完整 | 三项 `plugin validate` 均输出 `✔ Validation passed`（Agy `mcpServers 0`）；Go/TS 清单测试全绿 | `pass` | `make validate-plugins` 与回归原始输出 |
| A2：真实二进制 `preview --host codex`（ANSI 与 `UiTree`） | `agent-hud preview --host codex --width 120` 与 `--format uitree` | 默认输出终端 ANSI 含 `GPT-5.4`；`--format uitree` 输出根 `col(gap=0)` 合法 JSON | ANSI 正常渲染 3 行全景；`--format uitree` 输出 `{"type":"col","props":{"gap":0},...}` | `pass` | A2.1 沙箱实测输出 |
| A2：真实二进制 `agent-hud mcp` stdio 握手、单工具发现、多 Git 工作区与版本门控 | 向编译二进制 `agent-hud mcp` 管道输入 `initialize`、`notifications/initialized`、`tools/list` 及两份分别带 `0.174.0`/`repo-alpha(feat/alpha)` 与 `0.173.9`/`repo-beta(feat/beta)` 的 `resources/read` | 通知无回包（共 4 帧合法 JSON-RPC）；`tools/list` 仅 1 个 `statusline` 工具指向 `ui://agent-hud/footer`；`0.174.0` 输出 `col` 含 `feat/alpha`/`GPT-5.4`/`42%`，`0.173.9` 降级 `row` 含 `feat/beta`/`o4-mini` 且不含 `col` | `MCP_STDIO_VERIFIED: { replies: 4, tAType: 'col', tBType: 'row', tABytes: 1504, tBBytes: 1343 }`，逐项断言通过 | `pass` | A2.2 沙箱实测输出 |
| A2：`wire`/`unwire --host codex` 保注释、第三方冲突保护与四宿主 `doctor` | 隔离 `CODEX_HOME` 预置含注释与第三方 `other-hud` 的 `config.toml`，依次测无 `--replace` `wire` → `--replace` `wire` → `doctor --host all --json` → `unwire` | 首次冲突退出码 `3`；`--replace` 写入三处配置；`doctor --host all` 含 `claude/agy/pi/codex` 且 `ok: true, smokeRenderOk: true`；`unwire` 恢复 `other-hud/statusline`、删 `[mcp_servers.agent-hud]` 并完整保留两处 `#` 注释 | `FOREIGN_CONFLICT_EXIT=3`；`doctor` 4 宿主 `ok: true, smokeRenderOk: true, codex.wired: true`；`unwire` 输出 `restored previous statusLine: other-hud/statusline` 且两处 `#` 注释与 `[profiles.work]` 完好 | `pass` | A2.3 沙箱实测输出 |
| A3：本机 `codex-cli 0.174.0` 插件市场安装与 `wire` 叠加实测 | 在隔离 `CODEX_HOME` 执行 `codex plugin marketplace add <worktree>` → `codex plugin add agent-hud@agent-hud --json` → `codex mcp list --json` → `agent-hud wire --host codex` → `codex features list` → `codex mcp list --json` → `agent-hud doctor --host codex --json` | 插件安装成功且 `codex mcp list` 自动发现 `agent-hud`；叠加 `wire` 后 `codex features list` 显示 `tui_extensions_statusline experimental true`，`codex mcp list` 无重复且切换为绝对路径，`doctor` 返回 `ok: true, wired: true` | `pluginId: "agent-hud@agent-hud"` 安装成功；叠加后 `tui_extensions_statusline experimental true`、`codex mcp list` 仅 1 条且 `command` 指向绝对路径、`doctor` 返回 `ok: true, wired: true` | `pass` | A3 `codex-cli 0.174.0` 沙箱实测输出 |

## Gaps / Findings

- 验收全过程无产品缺陷、无残留后台进程，且未改动宿主真实 `~/.codex` / `~/.pi` / `~/.claude` / `~/.gemini` 配置。

## Not Covered

- 在真实交互式 TTY 中启动 `codex` TUI 并进入 `/statusline` 选择器的肉眼视觉核验（底层 MCP 协议帧、UiTree 合法性与四上限、插件安装、TOML 解析及 `tui_extensions_statusline` 启用均已由本机 `codex-cli 0.174.0` 与编译产物实测闭环）。
- Windows 平台下 `codex` `config.toml` 实机路径运行（`GOOS=windows GOARCH=amd64/arm64` `CGO_ENABLED=0` 静态构建已在 A1 验证）。
