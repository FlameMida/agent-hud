# 主流命令型宿主适配实施计划

对应 [设计](../spec/command-hosts-design.md)，工作分支为 `feat/mainstream-host-adapters`。五个宿主的接入与设置文件编辑器已随 PR #2 的前三个提交落地，本计划同时记录维护者评审（P1 × 3、P2 × 7）之后的修复轮次。

- [x] 接入 Kimi Code、Qwen Code、Cursor CLI、Grok Build 与 GitHub Copilot CLI：各自的 payload 归一化器、设置文件编辑器（严格 JSON / JSONC / TOML）与 `render`、`preview`、`doctor`、`setup`、`inspect` 的宿主注册。
- [x] TOML 行编辑器保留注释与同级键；Copilot 的 JSONC 编辑器在 `wire` / `unwire` 往返中保留注释、尾随逗号、BOM 与 CRLF。
- [x] 宽容解码：payload 中结构体无法表示的数字降级为缺省字段而不是清空整条状态栏。
- [x] **评审修复（数据保护）**：备份按设置文件隔离（`<host>-statusline-<12 位十六进制>.json`，记录带 `settingsPath`，旧记录只在文件仍带 agent-hud 条目时采用）；非命令形式的既有状态栏（preset / `null` / `type = "disabled"` / 只含用户键的表）按外来配置保护；命令归属改按 shell 式的程序名位置判定。
- [x] **评审修复（正确性）**：Qwen 按代际管理 `ui.statusLine` / 顶层 `statusLine`，两槽位并存时拒绝；Config Studio 混合「修改 + 删除」保存不再误拒；`grok` / `cursor` 只凭自有程序名检测；Qwen token 取会话总量；Grok 回退行不被宿主覆写与窄屏规则清空；宽容解码按每轮真实读取计费；渲染快速路径采用最后一个 `--host`。
- [x] 同步核心 spec 与 TUI spec 的行为要求与验收场景（第三方配置保护、备份跨目录隔离、混合编辑保存）。

## 验证记录

- 2026-12-14，在 rebase 到 `main`（`68726ac`）之后的工作树上：`gofmt -l .` 为空，`go vet ./...` 通过，`CGO_ENABLED=0 go test -race -shuffle=on -count=1 ./...` 与 `CGO_ENABLED=0 go test -shuffle=on -count=1 ./...` 各 27 个包全部通过，`scripts` 的 Python 测试、Pi 扩展的 Node 测试与版本清单同步校验通过。
- 每条评审发现先在评审提交 `dac989d` 上独立复现，再在修复后的工作树上用隔离的 `HOME` / `XDG_*` 重跑同一复现步骤：两个配置目录交错 `wire --replace` / `unwire` 各自恢复自己的原文；preset、`null`、`type = "disabled"` 下 `wire` 退出 `3` 且文件逐字节不变，`--replace` 之后 `unwire` 逐字节恢复；`my-status --label agent-hud`、`$(agent-hud …)`、`alias agent-hud=…` 均判为第三方；Qwen 顶层第三方命令下 `wire` 退出 `3`，两槽位并存时退出 `2` 并点名两个键。
