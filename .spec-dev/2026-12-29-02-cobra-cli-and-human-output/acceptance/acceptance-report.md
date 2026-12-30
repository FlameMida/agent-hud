# Acceptance Report: 2026-12-29-02-cobra-cli-and-human-output

> Time: 2026-12-30 | Trigger: 询问门（用户选中全量回归 + A1–A5 代验 + 本地合并清理） | Scope: A1–A5 全部 5 项验收场景 + 全量回归
> Spec: `.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/cobra-cli-and-human-output-design.md`
> Prototype: `.spec-dev/2026-12-29-02-cobra-cli-and-human-output/spec/assets/final-cli-v1.html`（SHA-256 `7ac7a1550734cc1e5b7a1a56c1770ab93a2088a4fd60082fabed3e555a4d9e67`，组件映射表 `final-cli-v1-mapping.md`）
> Runtime: `CGO_ENABLED=0` 静态二进制 `/tmp/ah`（候选提交 `537c28a`，macOS 隔离临时 XDG 目录，测试完毕已清理）及 Go 1.27 测试运行器

## Result

通过（A1–A5 全部 `pass`；全量回归 `CGO_ENABLED=1 go test -race -shuffle=on -count=1 ./...` 与 `CGO_ENABLED=0 go test -shuffle=on -count=1 ./...` 全部 36 包 1,613 项测试通过，`CGO_ENABLED=0 go vet ./...` 与 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build` 通过）。

## Checklist

| 行为 / 检查项 | 怎么看 | 预期 | 实际 | 状态 | 证据 |
|---|---|---|---|---|---|
| **A1** 无参 / `--help` 分组帮助、隐藏内部项与 5 语自动识别 | `LANG=zh_CN.UTF-8 /tmp/ah --help`、`LANG=en_US.UTF-8 /tmp/ah update --help`、`LANG=ja_JP.UTF-8 /tmp/ah config --help` | 均退 `0`；分组清晰、全部公开命令/flag 本地化、不含 `render`/`hook`/`daemon`/`mcp`/`--post-apply`/`--background` | 3 条命令均 `EXIT=0`；中文根帮助含“常用命令 / 宿主接入与维护 / 其他命令 / 全局参数”，英文 `update --help` 仅含 7 个公开 flag + `-h`/`--verbose`，日语 `config --help` 含全部 10 个子命令；零内部项泄漏 | `pass` | `steps/715/output.txt` |
| **A2** 防误写守卫、错误信封与 Shell 自动补全 | `LANG=zh_CN.UTF-8 /tmp/ah update --bogus`、`/tmp/ah update --bogus --json`、`/tmp/ah completion zsh`、`/tmp/ah __complete ""`、`/tmp/ah __complete update --` | 非 JSON 退 `2` 输出本地化错误至 stderr；`--json` 退 `2` 输出单行 JSON 至 stdout 且 stderr 空；`completion zsh` 退 `0`；`__complete` 不含内部命令/隐藏 flag | `update --bogus`：`EXIT=2`、`✗ 参数错误：unknown flag: --bogus`；`--json`：`EXIT=2`、`STDOUT={"error":"unknown flag: --bogus","errorCode":"invalid_args","ok":false}`、`STDERR=`；`completion zsh`：`EXIT=0`（212 行 `#compdef agent-hud`）；`__complete ""` 15 项公开命令、`__complete update --` 9 项公开 flag，零内部项 | `pass` | `steps/715/output.txt` |
| **A3** `update` / `doctor` / `doctor --fix` 人类输出与 `NO_COLOR=1` 零 ANSI | `LANG=zh_CN.UTF-8 /tmp/ah update --check --offline`、`LANG=zh_CN.UTF-8 /tmp/ah doctor`、`NO_COLOR=1 LANG=zh_CN.UTF-8 /tmp/ah doctor` | 现代简洁排版、列宽对齐、非阻塞关注汇总、`NO_COLOR=1` 零 `\x1b[` | `update --check --offline`：`EXIT=0`，`– 已跳过更新  当前处于离线模式`；`doctor`：`EXIT=0`，含“运行环境 / 宿主接入”两段与 `! 检测到 1 项需要关注` 汇总；`NO_COLOR=1` 校验 `ANSI_SEQUENCES=0` | `pass` | `steps/715/output.txt` |
| **A4** 生命周期与配置命令人类输出（`path`/`init`/`config`/`uninstall --plan --purge all`） | `LANG=zh_CN.UTF-8 /tmp/ah path status`、`init --detect`、`config inspect`、`config themes`、`uninstall --plan --purge all` | 零旧版 `action=`/`ok=true`/`capsule=true` logfmt；`uninstall --plan --purge all` 动态展示全部 5 类 Phase B 清理目标 | 5 条命令均 `EXIT=0`；零残留 logfmt；`config themes` 输出 6 套主题模型色与胶囊徽章标注；`uninstall --plan --purge all` 动态输出缓存、受管 Pi 扩展包、配置、归属数据残余、受管稳定二进制全部 5 类 Phase B 目标与 `--confirm-purge` 提示 | `pass` | `steps/715/output.txt` |
| **A5** Agy 同模型会话上下文分数默认展示与跨模型降级 | `CGO_ENABLED=1 go test -race -count=1 -v ./internal/app -run TestAgyRenderAndLiveInspectEndToEndModelMatching` | 同模型（含 `gemini-4-neon-xhigh` 与缺失 ID）输出 `94%` 与 `479.6k/512k`，实时 Inspect 读取更新分子 `491234/512000`，跨模型 ID 冲突降级为纯 `%`，零 `SKIP` | 全部 19 个子测试 `PASS`（0.54s，零 `SKIP`），端到端验证 Render、缓存 v2、游标 v2 迁移、SWR 4 组连续渲染隔离、公开 JSON Schema 与跨模型降级 | `pass` | `steps/715/output.txt` |

## Gaps / Findings

无阻塞缺陷。全量回归与 A1–A5 验收全部通过，临时编译产物 `/tmp/ah` 与隔离目录已自动清理。

## Not Covered

- 未在真实外部宿主机（如真实 Windows 终端或登录态 Antigravity GUI）运行交互式实机观察；Windows 逻辑已通过跨平台 `WithPathGOOS("windows")` 单测与 `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build` 静态编译验证，真实 Agy 本地 DB SQLite 采集与渲染链路已通过 `TestAgyRenderAndLiveInspectEndToEndModelMatching`（使用真实 `sqlite3` 数据库与完整 `RenderService`/`InspectService`）验证。
