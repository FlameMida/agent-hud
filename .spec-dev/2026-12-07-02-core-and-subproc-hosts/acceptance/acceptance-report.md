# core-and-subproc-hosts 验收报告

- **日期**：2026-12-07
- **候选提交**：`c60d03a`（分支 `plan/2026-12-07-02-core-and-subproc-hosts`）
- **产物**：`CGO_ENABLED=0` 静态单二进制（`3.7 MiB`，`agent-hud 0.1.0`）
- **全量回归**：
  - `CGO_ENABLED=0 go test -count=1 ./...`：`51 passed in 23 packages`（`pass`）
  - `go test -race -count=1 ./...`：`51 passed in 23 packages`（`pass`，零数据竞争）
  - `go vet ./...`（darwin/linux/windows 三平台）：0 告警（`pass`）

## 验收结果（A1–A8）

| 编号 | 检查项 | 预期结果 | 实际原始证据 | 状态 |
|---|---|---|---|---|
| A1 | 六边形边界与零 IO | `TestASTArchitectureBoundaries` 通过，零反向依赖与零 `init()` | `--- PASS: TestASTArchitectureBoundaries (0.02s)` | `pass` |
| A2 | 双宿主相反配额与列宽 | Claude (`COLUMNS=104`, `used_percentage=75`) 与 Agy (`terminal_width=100`, `remaining_fraction=0.25`) 均退出码 `0`、输出 `\x1b[93m` 警告黄 `75%` 且每行 `<=100` 列 | `claude exit=0 has_93m=true`、`agy exit=0 has_93m=true`，双端均输出 `75%` 与 100 列内右对齐 | `pass` |
| A3 | 损坏输入 / Git 超时 / 逃逸消毒 | 剥离 `\x1b[2J`/`\x1b]52;`/`\u202e`，保留良性文本，截断 JSON 退出码 `0`，无 `.git/index.lock` | `leaked_csi=NO leaked_osc52=NO leaked_bidi=NO`，保留 `⎇ feat-branch`，截断输入 `exit=0` | `pass` |
| A4 | 热缓存渲染耗时与增量游标 | 热缓存单次 `<30ms`，20 MiB Transcript 增量仅读新增字节 | 20 次实测：`min=4.65ms median=5.96ms p95=7.11ms max=7.17ms`；`TestTranscriptIncrementalCursorAndRewriteReset` PASS | `pass` |
| A5 | 二维排版、四档预设与正交指标 | `full`/`compact`/`minimal`/`zen` 行数匹配、80 列 5 格条、空行折叠、`fraction+blocks` 输出 `▰▱▱▱▱▱▱▱▱▱ 100k/1M` 且缺分母配额回退 `75%` | 实测输出 3/2/1/1 行、`ctx ▰▱▱▱▱▱▱▱▱▱ 100k/1M`、`5h ▰▰▰▰▰▰▰▰▱▱ 75%` 与定稿 `final-hud-v1` 一致 | `pass` |
| A6 | JSONC 注释保留、Undo 与投毒拦截 | 保留 3 处中文注释、`undo` 逐字节还原、工作区 `pwn` 未执行且 `doctor --json` 报告拦截 | `comments_intact=3`、`undo_exact_byte_match=true`、`pwned_exists=NO`、`blockedKey: "customSegments.pwn"` | `pass` |
| A7 | 五语标签解耦与 80 列 CJK 对齐 | `locale=zh-CN` + `hudLocale=pt-BR` + 外部 `pt-BR.json` 下，`preview --width 80` 输出 `contexto` 与回退 `tok` 无溢出，`doctor` 保持简体中文 | `preview` 输出 `contexto █░░░░ 10%` 与 `tok 142.5k`（`<=80` 列），`doctor` 在 `LANG=C` 下输出 `agent-hud 环境诊断 (0.1.0)` | `pass` |
| A8 | 双端插件校验、`wire`/`unwire` 与 SHA-256 引导 | 双端 `--strict` 校验通过、冲突退出码 `3`、保留 `0600` 与无关字段、`unwire` 精确恢复、缺失/错误 SHA-256 fail-closed 拒绝 | `claude/agy plugin validate . --strict` 均输出 `✔ Validation passed`；`conflict_exit=3 perm_after=600 restored={"statusLine":{"command":"/usr/local/bin/other-hud","type":"command"},"theme":"dark"}`；`ensure_binary_test` PASS | `pass` |

## 总体结论

- **整体结论**：`pass`（A1–A8 全部通过，无 `fail` / `warn` / `unverified`）。
- **延后记录**：插件升级 `SessionStart` 自动版本同步钩子经用户确认延后至后续迭代（已在 Spec 决策处标注）。
