# Acceptance Report: #4 tui-configurator

> Time: 2026-12-08 | Trigger: 询问门（用户选择全量回归 + 代验 + 本地合并交付） | Scope: 全量回归（29 包 167 项 `-race` 测试 + 6 平台 `CGO_ENABLED=0` 静态构建）+ 5 项端到端验收清单（真实二进制 + 真实 PTY）
> Spec: `.spec-dev/2026-12-07-05-tui-configurator/spec/tui-configurator-design.md`
> Prototype: `assets/final-config-studio-v5/index.html`、`assets/final-setup-wizard-v5/index.html`、`assets/final-inspect-popup-v5/index.html`、`assets/final-tui-v5-mapping.md`（用户对话确认 `OK，定稿`）
> Runtime: `dist/agent-hud-darwin-arm64`（构建自候选提交 `1f78848`，macOS arm64，真实 `pty.openpty()` 120×38 / 120×34 视口 + 隔离 `$HOME`/`$XDG_*` 沙箱）

## Result

**通过（pass）**。所选全量回归（29 个包共 167 项 `-race` 测试与 6 平台 `CGO_ENABLED=0` 静态构建）及 5 项端到端验收清单全部为 `pass`，无 `fail` 或 `warn` 项。跨 OS 真机终端运行时（Linux / Windows PTY）因本机环境为 macOS arm64 列入 `Not Covered`（已验证静态二进制产物格式）。

## Checklist

| 行为 / 检查项 | 怎么看 | 预期 | 实际 | 状态 | 证据 |
|---|---|---|---|---|---|
| A-01 稀疏校验、工作区禁写 `customSegments`、乐观锁无损回写与 `undo` 恢复 | 真实二进制执行 `config set --project customSegments.pwn.command=id`；真实 PTY 在含中文头/行内注释的 `config.jsonc` 下改 `preset` 并按 `Ctrl+S` 保存，再执行 `config undo`；并结合 `go test -race ./internal/domain/config ./internal/adapter/outbound/storage/jsonc` 验证 SHA-256 并发冲突、强存与 `hideSegments: []` | `--project` 写入自定义命令返回退出码 `2`；`Ctrl+S` 保留全部中文注释并生成逐字节一致的 `config.undo.jsonc`，`config undo` 精确恢复原文；乐观锁冲突返回 `port.ErrConfigConflict` 且 `hideSegments: []` 重载不回退 | `rc=2`（`security policy: cannot set "customSegments.pwn.command" in workspace project config (--project)`）；`saved_has_compact=true`、`saved_preserved_comments=true`、`undo_backup_exact=true`、`undo_rc=0`、`undo_restored_exact=true`；`config` 与 `jsonc` 全部单元测试 `pass` | `pass` | `run_acceptance.py` (`A01_project_custom_block`, `A03_studio_pty`)；`go test -race ./...` |
| A-02 首次自动引导向导、`setup` / `config --wizard`、非 TTY / 互斥参数 / 损坏配置守卫 | 非 TTY 依次执行 `setup`、`config`、`config --wizard`、`config --project --wizard`；无 `config.jsonc` 时在真实 120×36 PTY 启动 `agent-hud config` 并按 `Esc` 退出；写入损坏 JSONC 后在真实 PTY 分别运行 `config` 与 `setup`；结合 `TestWizard*` 与 `TestReviewFixesWizard*` 验证 Step 5 `Detected` 预选与第三方冲突二次确认及 `Esc` 返回 | 全部非 TTY 与互斥参数返回退出码 `2`；无 `config.jsonc` 时 PTY 自动启动 `Setup Wizard`（Step 1/5 + 实时预览）且 `Esc` 退出 `0` 不写盘；损坏 JSONC 下 `config` 与 `setup` 均退出 `2` 且原文逐字节不动 | 4 项非 TTY/互斥调用均 `rc=2`；首次 PTY `rc=0`、`has_wizard_title=true`、`has_step1=true`、`has_live_preview=true`、`cfg_exists_after_esc=false`；损坏配置 PTY `config_rc=2`、`setup_rc=2`、`corrupt_untouched=true`；`TestWizard*` 全绿 | `pass` | `run_acceptance.py` (`A02_*`)；`internal/adapter/inbound/tui/wizard_test.go`, `review_fixes_test.go` |
| A-03 全屏 Config Studio（方案 A 双宽预览、五语、单模块唯一、双列双行、`--project` 锁定与动效降级） | 在真实 120×38 PTY 以 `locale="zh-CN"` 启动 `agent-hud config`，依次切分区 `2`、`5`、`1` 修改 `preset` 并保存退出；在 `AGENT_HUD_REDUCED_MOTION=1` 下启动 `agent-hud config --project` 切至分区 `7`；结合 `TestStudio*` 与 `TestReviewFixesStudio*` 核对 120×38 / 80×36 / 120×26 零行宽溢出与零高度越界 | 呈现中文「配置工作室」、顶部「宽屏 120 + 窄屏 80」双预览、分区 2 顶部单行「操作提示」且芯片零内嵌按钮、分区 5 区分「上下文警告阈值 / 上下文危急阈值」；`--project` 分区 7 显示 `ADR-0003` 锁定横幅且动效降级显示「减弱动效」；所有视口零溢出、零越界 | `rc=0`、`has_zh_title=true`、`has_dual_preview=true`、`has_sec2_action_bar=true`、`has_sec5_distinct_labels=true`、`project_rc=0`、`project_has_adr0003=true`、`reduced_motion_badge=true`；全 7 分区 3 视口高度/宽度断言全绿 | `pass` | `run_acceptance.py` (`A03_studio_pty`)；`internal/adapter/inbound/tui/studio_test.go`, `review_fixes_test.go` |
| A-04 `render` 会话快照去重持久化、`doctor` 零污染、`inspect` / `-p` 实时补采、空降级与单键关闭弹窗 | 空缓存执行 `inspect --json` 与 `-p --plain`；写入含 `TodoWrite`/`Task`/`Bash` 的 transcript 后以 `--width 80` 执行 `render --host claude`，紧接执行 `doctor --host all --json`，再查 `inspect --json`、`-p --json`、`inspect --sessions` 与快照文件权限，并在 120×34 PTY 运行 `agent-hud -p` 按 `3` 筛选任务后按 `q` 退出 | 空缓存均退出 `0`、`fallbackEmpty=true` 并回采当前 Git 分支；`render` 退出 `0` 且 `<cacheDir>/sessions/` 生成 `0600` 快照；`doctor` 后 `inspect` / `-p` 返回真实 `claude:accept-s1`（非 `SmokeCheck`），含 2 条任务与 1 条子代理；PTY `-p` 显示中文「会话详情检查器」与真实任务文案并按 `q` 退出 `0` | 空缓存 `empty_json_rc=0`、`empty_fallback_true=true`、`empty_git_branch="main"`、`empty_plain_rc=0`；`render_rc=0`、`doctor_rc=0`、`snap_file_count=1`、`snap_modes=["0o600"]`；`session_host="claude"`、`session_id="accept-s1"`、`not_smokecheck=true`、`p_matches_inspect=true`、`tasks_count=2`、`agents_count=1`；PTY `pty_p_rc=0`、`pty_p_has_zh_title=true`、`pty_p_has_task_item=true` | `pass` | `run_acceptance.py` (`A04_inspect_e2e`)；`internal/app/inspect_review_fixes_test.go` |
| A-05 五语词典零缺键、六边形 AST 守卫、Codex `UiTree` 预览与 6 平台 `CGO_ENABLED=0` 静态构建 | 运行全量 `CGO_ENABLED=0 go test -race ./...`、`make build-all`、`file dist/*`、`otool -L dist/agent-hud-darwin-arm64` 以及 `preview --host codex --format uitree --width 120` | 29 包全绿、`arch_test.go` 确认 `domain`/`port`/`app` 零 `charm.land/` 导入、5 语词典键集合 100% 一致、Codex `UiTree` 为合法 JSON、6 平台纯静态可执行文件全部生成 | `Go test: 167 passed in 29 packages`；`preview codex uitree` `rc=0, valid_json=true`；`dist/` 产出 6 平台（`darwin/linux/windows` × `arm64/amd64`，7.1M–7.9M），Linux 为 `statically linked`，macOS 仅链接系统 `libSystem`/`libresolv` | `pass` | `make build-all`；`file dist/*`；`otool -L`；`run_acceptance.py` (`A05_codex_uitree`) |

## Gaps / Findings

- 全量回归首次运行捕获 1 处审查修复引入的回归：`internal/app/render_service.go` 中 `mergeCollectorResult` 对 `MCP.ServerCount` 放宽了覆盖条件，导致 `TestRenderServiceDynamicGlobalCustomSegmentsAndWorkspaceBlock` 失败。已立即恢复宿主权威优先保护（`dst.MCP.ServerCount == 0 && src.MCP.ServerCount > 0`，保留 `MCP.ErrorCount` 取最大值防翻倍）并提交（`1f78848`），复跑全量 29 包 167 项测试全绿。
- 本次验收未发现剩余产品缺陷。

## Not Covered

- **Linux / Windows 真机终端 PTY 交互运行时**：当前宿主机为 macOS arm64，已验证 Linux (`arm64`/`amd64`, `statically linked`) 与 Windows (`arm64`/`amd64`, `PE32+`) 的 `CGO_ENABLED=0` 交叉编译产物，真机键盘编码与终端渲染需在对应 OS 实机或 CI 中补充验证。
- **宿主真实配置改写验收**：为避免污染本机真实的 `~/.claude/settings.json` 等宿主配置，Step 5 宿主绑定与第三方替换仅在隔离 `$HOME` 测试与状态机单元测试中验证，未触碰本机真实宿主配置目录。
