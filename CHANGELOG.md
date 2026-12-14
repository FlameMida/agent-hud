# Changelog / 更新日志

All notable changes to **Agent HUD** are documented in this file. / 本文档记录 **Agent HUD** 的所有重要版本变更。

This project adheres to [Semantic Versioning](https://semver.org/) and [Conventional Commits](https://www.conventionalcommits.org/).

## [Unreleased]

### English

#### Added

- **Five new statusline hosts** wired through the same safe `wire`/`unwire` pipeline as the built-in ones (third-party status lines are never overwritten silently; exit code `3` without `--replace`, byte-exact backup and restore with it):
  - **Kimi Code (`kimi`)** — `[status_line]` in `~/.kimi-code/tui.toml` (or `$KIMI_CODE_HOME`), comment-preserving TOML editing that leaves sibling keys such as `items` untouched.
  - **Qwen Code (`qwen`)** — `ui.statusLine` in `~/.qwen/settings.json` (or `$QWEN_HOME`) with `respectUserColors: true`; a file that already holds the top-level `statusLine` read by the next-generation CLI is managed there (see Fixed).
  - **Cursor CLI (`cursor`)** — `statusLine` in `$XDG_CONFIG_HOME/cursor`/`~/.cursor/cli-config.json` (or `$CURSOR_CONFIG_DIR`); honors the payload's `render_width_chars`.
  - **Grok Build (`grok`)** — `[ui.status_line]` in `~/.grok/config.toml` (or `$GROK_HOME`); always emits at least one line because Grok hides an empty status row.
  - **GitHub Copilot CLI (`copilot`)** — `statusLine` in `~/.copilot/settings.json` (or `$COPILOT_HOME`), edited losslessly as JSONC so comments and trailing commas survive.
- `wire --host kimi` prints a localized hint on stderr that Kimi Code renders only the first stdout line, together with the `hostOverrides.kimi.preset=minimal` command that keeps the layout single-row.
- All five hosts work in `render`, `preview`, `doctor` (per-host smoke render), `setup`, `config` host overrides, and the Session Inspector; `--host` flags and error messages list every host.
- Added a comment-preserving JSONC document editor used by the Copilot wiring; it never mutates the caller's input buffer.
- Added tolerant payload decoding for the new hosts: a number the payload struct cannot represent (a float where an int was documented, an `int64`/`float64` overflow such as `1e400`) now degrades to a missing field instead of blanking the whole status line, while malformed JSON still fails loudly in tests. A whole-number literal in an integer field (`50000.0`) is kept as that integer.
- Context ratios reported by the new hosts are sanitized (negative limits/usage dropped, usage capped at the window size), non-finite or negative costs are ignored, and unknown third-party models routed through Kimi Code or Qwen Code are no longer attributed to Moonshot/Alibaba (which would mis-scope cross-host quota snapshots).

#### Fixed

- Settings files that fail to parse are now reported as an error by `doctor`/`inspect` for the new TOML hosts instead of being silently treated as "not wired".
- Unwiring a TOML host removes only agent-hud's own `command`/`type` keys and drops the table header only when it is empty, so user settings placed in the same table are preserved; inline-table forms (`status_line = { command = "..." }`) are edited in place without duplicating keys.
- `unwire` after `wire --replace` restores the third-party status line without discarding unrelated changes made to the settings file in between: the byte-exact backup is replayed only when nothing else changed, otherwise only the status-line entry is transplanted into the current file (comments included).
- `unwire` on a 0-byte settings file is now a no-op instead of failing for the JSON/JSONC hosts.
- An empty `worktree.branch` from Grok Build no longer hides a valid `workspace.branch`.
- The width budget is now capped at 1000 columns for every source, not only Cursor's `render_width_chars`: an exported `COLUMNS=1000000` used to make the emitter pad right-aligned rows to a 1,000,247-byte line on every refresh for Kimi Code, Qwen Code, Grok Build and Copilot CLI.
- `render -host <id>` and `-host=<id>` (single dash), as well as mixed-case host names, now reach the right normalizer. The render fast path used to pre-scan only `--host`, so those spellings built a Claude-only normalizer map and every other host's payload was silently discarded (`model:--`, exit code 0).
- Grok Build's "always emits at least one line" guarantee is now enforced in code: a layout that collapses to zero segments (for example a `[git]`-only row outside a repository) falls back to a model+context row, and finally to a single space, instead of letting Grok remove the status row. Other hosts keep rendering nothing in that case.
- Grok Build reports the WORKING badge on every refresh during a turn: a non-empty `prompt_id` marks the agent as working regardless of whether the trigger was `state` or `refresh_interval`, so the badge no longer disappears for most of a long turn.
- A Claude-shaped `context_window.current_usage` object in a Qwen Code payload no longer fails the whole decode and blanks the HUD; the classic numeric form is still accepted as the last-resort fallback.
- `unwire` after `wire --replace` no longer replays a stale backup when the only change made in between was whitespace or a blank line inside a TOML multi-line string (`"""…"""` / `'''…'''`) — TOML settings now get a value-level confirmation before a byte-exact replay, otherwise only the status-line entry is transplanted into the current file.
- A status line written as an array of tables (`[[status_line]]` for Kimi Code, `[[ui.status_line]]` for Grok Build) is now refused cleanly with exit code `2` for both `wire` and `unwire`. Previously the shape was reported as "not wired" while `unwire` still deleted the `command` key inside the array.
- `unwire` no longer transplants the backed-up third-party status line into a settings file that no longer contains agent-hud's own entry (for example after the file was deleted and recreated): without our entry `unwire` is a no-op.
- A backup that is valid JSON but unusable for the host (wrong format, truncated payload, unsupported array-of-tables shape) no longer blocks `unwire` forever: agent-hud's entry is removed anyway, the backup is moved aside with a `.corrupt` suffix and the reason is reported.
- `wire` into a TOML file whose target section exists only as a subtable (`[status_line.extra]`, `[ui.status_line.theme]`) now creates the proper `[status_line]` / `[ui.status_line]` header instead of failing with an internal error after placing the key inside the subtable.
- The Copilot JSONC editor no longer loses or misplaces comments around a `wire`/`unwire` cycle, and `unwire` returns the user's `settings.json` byte for byte, apart from the layout changes listed below (a file that does not end with a line break is given one): an end-of-line comment on the last setting stays on that setting's line (it used to be re-emitted after agent-hud's entry and deleted with it), a comment written right behind the opening `{` stays on the brace line and returns in front of `}` (it used to label agent-hud's entry and leave with it), footer comments in front of the closing brace survive, comments written in front of the closing brace are no longer overwritten by the restore path, and a restore that finds the entry in the file swaps only its value: the comments in front of it stay as they are — a note on the opening brace line, a comment the user rewrote or added while agent-hud was wired — instead of being rewritten from the backup, and no blank lines are injected.
- A Copilot `settings.json` whose hand-made duplicate of agent-hud's `statusLine` carries a comment inside it no longer survives `unwire`: every copy was read as plain JSON to find agent-hud's command, and a copy with a comment read as "no command", so `unwire` reported success while leaving agent-hud in the file. Each copy is now read as the JSONC it is, and the whole document is still refused before it is written if any copy of agent-hud's command would remain.
- A comment written behind a lone `"\r"` (which very old Mac editors wrote, and which a file patched by hand can hold) is now kept when the setting in front of it is removed, when the file is wired and unwired, and when `config unset` runs. The editors measured lines by `"\n"` and `"\r\n"` only, while a JSON reader takes a lone `"\r"` for a line break too: a footer note in front of `}`, a comment behind the document's trailing comma or the next setting's own introduction counted as written on the removed setting's line and went with it, and a wire/unwire cycle could write a line comment over the closing brace. Every editor now measures a line break as a reader does — except inside a `//` comment, which runs to the next `"\n"` for the reader and for the editors alike.
- `unwire` after `wire --replace` replays the byte-exact backup only while the settings file is still what `wire` wrote (whitespace aside). A comment edited on the status-line entry's own lines while agent-hud was wired — the comment in front of it, one on its line — used to pass unnoticed (the two files were compared with the entry, comments included, removed from both) and the edit was reverted; now only the entry is put back and the edit stays.
- For the TOML hosts (Kimi Code, Grok Build) `wire` replaces the status-line command on its own line and keeps that line's indentation and the comment at its end. Both used to be dropped, and the comment only came back through the byte-exact backup replay — it was lost for good as soon as anything else in the file changed. `unwire` now puts the backed-up values back into those same lines: the table keeps its place in the file with its header and the comments around and inside it (it used to be taken out and re-created at the end of the file, which left the comments inside it orphaned and dropped a note on the header line), a key agent-hud added goes, and the value keeps the quoting the user wrote.
- A trailing comma in a Copilot `settings.json` is kept for as long as agent-hud's entry is in, wherever it was written — behind the last setting, behind its comment or on a line of its own — and is back where it was after `unwire`; a comment written behind such a comma is written back behind it. The round trip is pinned by a generated corpus of 24,864 document layouts (prologue, brace-line comment, member layout, footer; LF and CRLF, with and without a BOM), each edited through `wire`, through both restore layouts and through the config editors (given the document without its byte-order mark, as a `config.jsonc` is read), then unwired or unset again and compared with what the rules say, byte for byte. A few layouts settle instead of coming back unchanged, and none of them loses a comment: a comment written between a value and its trailing comma (`"preset": "full" /* c */, // keep`) gets the comma in front of its first comment once an entry has been appended; a compact one-line document gains the line breaks and the comma the appended entry needs (`{"a": 1 /* c */}`); and a block comment on the brace line of an object that is empty again gets its closing brace written behind it on that line (an indented brace that was written on a line of its own keeps that line). Two more layout changes are by design: a document that does not end with a line break gets one, and a space written between the last member and the closing brace goes when `wire` splits that line. A second round trip changes nothing in any of these cases.
- `config set`, `config unset` and a Config Studio save now apply the same comment rules to `config.jsonc` and `.agent-hud.jsonc`: a setting that is added and removed again leaves the file byte for byte as it was, trailing commas included; an end-of-line comment of the last setting stays on that setting's line instead of drifting onto the setting added below it; a note on the `{` line of a comment-only file survives the file being emptied again (`config unset` used to destroy it); and an existing setting is edited in place with the file's line ending, so a multi-line array written into a CRLF file no longer mixes LF lines into it.
- Removing a setting takes along the comment written on its own line — its end-of-line comment or the comment that introduces it — exactly as deleting that line would; every other comment stays. By design: before, such a comment stayed behind and labeled whichever setting had been appended last.
- `config unset` of a setting the file does not contain no longer rewrites the file or refreshes the undo backup, so `config undo` has nothing to restore that the user never changed.
- `config set` of a value a setting already has leaves it exactly as it is written (it used to be re-encoded, which dropped the comments inside an array or an object and normalized its layout), and a command that changes nothing writes nothing, so the undo backup still holds what the last real change replaced.
- A `config.jsonc` with duplicated names follows the same rule everywhere as Copilot's `settings.json`: `config set` edits the last duplicate, the one a reader honors, and `config unset` removes every copy, instead of changing the first one and leaving the setting in effect.
- `wire`/`unwire` on a `settings.json` saved with a UTF-8 BOM (for example `Out-File -Encoding UTF8` in Windows PowerShell 5.1) now work for GitHub Copilot CLI — inspect, wire and unwire all used to fail with `invalid character` — and the BOM is written back so the host keeps reading the file; the byte-exact backup written by `wire --replace` is restored just the same.
- A Copilot `settings.json` with duplicated `statusLine` keys is handled by one rule everywhere: the last duplicate is the one in effect (as any JSON reader treats it), so `wire` replaces it and `unwire` removes every copy instead of deleting the first one and reporting success while agent-hud's command stayed.
- Files written with CRLF line endings stay CRLF after `wire`/`unwire` (inserted lines used to be LF-only, and an intermediate build doubled carriage returns in a restored status line).
- Tolerant payload decoding for the new hosts now converges: a payload with several unrepresentable numbers degrades on every one of them instead of failing on the second and blanking the HUD, and the error — when nothing can be repaired — names the problem that is still unsolved.
- An integral float in an integer field (`"contextTokens": 50000.0`, `5e4`) is now kept as that integer (exactly, no float rounding) instead of being silently dropped to zero; non-integral and out-of-range values still become a missing field.
- Only the numeric leaf that actually failed is dropped: the old path-suffix matching also discarded healthy fields whose path ended with the failing field's name (a top-level `used_percentage` next to `context_window.used_percentage`), and map keys containing dots, slashes or tildes now resolve to the exact leaf.
- A number sent where a non-numeric type is expected (`"model": 12345`, `"planMode": 1`) is a contract break again and surfaces as the decoder's error instead of being silently replaced by the zero value.
- Tolerant decoding replaces only the bytes of the offending literal and leaves every other byte of the payload as it was. An object key is never cut out: a map key the payload's map cannot take (`map[int64]string` keyed by `"lots"`), or a key spelled exactly like the failing value beside it (`{"m":{"lots":"lots"}}`), fails the decode with the decoder's own error, since a key cannot become `null`.
- An out-of-range number in a free-form field (`any`, `map[string]any`, `[]any`) is tolerated like one in a typed field: the field becomes `null` and its siblings are kept.
- Tolerant decoding now reaches a numeric leaf behind a member with its own `UnmarshalJSON` or `UnmarshalText`: when that method returns the decoder's error for it, the leaf is located on the document's bytes below the member, whatever offsets the method reports, and repaired like any other (several such members, repeated ones included, are told apart by where they lie, and a string that is not valid UTF-8 in front of the leaf is no reason to stop looking). Everything the method reports for other reasons comes back unchanged: a value of the wrong kind, an object key the destination cannot take, or a refusal of `null`, which the repair reports instead of pretending the leaf was repaired.
- Leaves that merely read like the failing one are left alone and cost no repair pass. Under a member with its own `UnmarshalJSON` the error's path is relative to that member, so a flat key spelled like the path (`"a.b": 1.5` in front of `"a": {"b": 1.5}`) was taken for the offender; with 64 of them in front of the real one every pass was spent and the payload stayed unrepaired.
- An escaped quoted number written for a `,string` field (`"1.5"`) is compared by its decoded text and the token's own bytes are replaced. A leaf behind a member with its own method is found by a path spelled the way the plain decoder spells it in an error, where a slash in a key is `~1` and a tilde is `~0`.
- The repair's reading is bounded and charged for what each step really reads: the engine's passes over a document cost one read of it whatever the number of bad leaves, so a 2 MB payload with 31 of them is repaired for about one engine read and one plain decode instead of one full read per leaf (0.4 s before). A document whose repair would read past the bound, far beyond what a status-line payload costs, is cut off and reported with the decoder's own error.
- A repaired payload is decoded into a destination that holds nothing, and the caller's value is written by at most two decodes: a type that is not idempotent under a repeated decode (a map keyed by NaN, an `UnmarshalJSON` that appends) no longer accumulates what the attempts in between left there. What the destination held before the call is therefore not merged into a repaired result, while one that needs no repair is still merged as `json.Unmarshal` merges it.
- A status line whose command merely contains `agent-hud` as part of a longer name — a plug-in under `/opt/agent-hud-plugins/`, a script called `agent-hud-statusline.js`, a program that lives in a directory named `agent-hud`, an `agent-hudify` — is treated as the third party's line it is, on every host that takes a status-line command: `doctor` reports `foreign statusLine configured`, `wire` refuses it without `--replace` and backs it up with it, and `unwire` brings it back. It used to be taken for agent-hud's own: `wire` overwrote it without a backup and `unwire` deleted it. `[mcp_servers.agent-hud]` in Codex CLI's `config.toml` is likewise removed by `unwire` only when its command runs the agent-hud program.
- Ownership of a status-line command is decided by the program it runs, not by a substring: the command is split the way a shell splits it (quotes, escapes, environment assignments, `&&`/`;`/`|` operators, launchers such as `env`, `nohup`, `nice`, `time`, `xargs`, `command` and a `sh -c` body), and `agent-hud` counts as the owner only when it is the program name itself. A command that merely mentions it — `$(agent-hud …)` inside a command substitution, `alias agent-hud="…"`, `echo agent-hud`, a path under a directory of that name — is a third-party line: `wire` exits `3` without `--replace`, and `unwire` restores it after `--replace`. The plain `agent` and `agent-host` spellings are no longer taken for agent-hud.
- The status-line backup is keyed by the settings file it was taken from (`<host>-statusline-<12 hex of the normalized path>.json`), on every host whose status line lives in a settings file. Two configuration directories of the same host (for example two `CODEX_HOME`s, or `~/.copilot` and `$COPILOT_HOME`) used to share one `<host>-statusline.json`, so `wire --replace` in the second directory overwrote the first directory's backup, and an `unwire` in a directory that had never been wired by agent-hud could transplant the other directory's status line into it and delete the only copy. A backup record now names its settings file; one written by an earlier build (no path in it) is honored only while the current file still shows agent-hud's own entry, and a record that names a different file is never touched. `doctor` reports a backup only for the file it belongs to, and the setup wizard names the settings file next to the backup directory instead of a file name it cannot know.
- A status line that is configured without a command — a host preset (`{"type": "preset", …}`), an explicit `null` (`"statusLine": null`), `type = "disabled"` for Grok Build, a Kimi Code `[status_line]` table holding only the user's keys — is an existing choice, no longer "not wired": `doctor` reports `foreignOwner: true` and the kind it found, `wire` exits `3` and leaves the file byte-identical without `--replace`, `wire --replace` backs it up, `unwire` restores it byte for byte (the literal `null` and `type = "disabled"` included) and itself exits `3` while it is in place. `wire` and the setup wizard no longer overwrite it silently, and `unwire` no longer deletes it. When a restored value is not a command, `unwire` prints the settings file that got it back instead of a line ending in an empty `: `.
- Qwen Code's two status-line slots are both managed. The next-generation CLI (`@qwen-code/cli` 1.0) reads the top-level `statusLine` of `settings.json`; the classic CLI (0.x) reads `ui.statusLine`; both share the file. `wire`/`doctor`/`unwire` were hard-wired to the nested key, so a next-generation install's third-party status line was invisible (`doctor`: not wired) and `wire` added a nested entry that the host never reads while claiming success. The slot the installed generation reads is now managed: a fresh file still gets the nested `ui.statusLine` with `respectUserColors: true`; a file that holds a top-level `statusLine` is managed there. A file that holds both is refused with an explanation that names both keys (exit `2`, nothing written, no backup), because agent-hud cannot know which one the installed Qwen version reads.
- A Config Studio save that changes one setting and removes another whose parent object becomes empty is no longer refused with `internal error: removing … would change what the document means`: the "this save only removes" test in `SaveDraft` compared the number of removed pointers with the number of operations, and a removal that prunes an emptied parent counts twice, so the common case (change any field and take `layout.horizontalPadding` from 1 to 0) matched and the meaning check then saw the changed field and failed. The test also passed the other way round, skipping the meaning check for a pure removal that prunes nothing. Whether a save only removes is now decided per operation, and the meaning check runs for every such save with the pointers it really removed.
- Grok Build and Cursor CLI are detected by their own program names only. `doctor`/`setup` took any executable called `agent` as a sign that Grok Build was installed and any called `agent-host` as Cursor CLI, so a machine with an unrelated launcher of either name on `PATH` listed the host as "Detected" and the setup wizard pre-selected it, which wrote the host a settings file it never asked for. Only `grok` and `cursor-agent` count now (the settings file and its directory still count as before).
- Qwen Code's token figures are the session total. `metrics.models` holds one cumulative counter per model, and a session that switched models showed only one model's share (the largest one), depending on Go's randomized map iteration order. `context_window.total_input_tokens`/`total_output_tokens` — Qwen's own session counters — are used when present, otherwise every model is summed; the cache hit rate is measured against the same population as the input it is a share of, and an output-only session counter no longer erases the input the models still report.
- Grok Build's fallback row (model and context, emitted because Grok hides an empty status row) is no longer emptied by the very configuration that collapsed the layout: `hostOverrides.grok.layout.rows`, `layout.narrow.rows` or `layout.narrow.hideSegments` used to replace the fallback again, leaving a bare space where the model name should be. The fallback row is now built from the effective profile with the host override and the narrow rules set aside.
- Tolerant payload decoding now charges its reading budget for what it really reads. Every repair pass re-decodes the document from its first byte, because the JSON engine has no resume position, but the budget was charged only for the bytes from the previous pass's error to this one's: a 4 MiB payload with 64 bad leaves really read about 272 MiB and was charged 16 MiB, so the bound could never stop the loop. Each engine pass is now charged a full read of the document, and a document whose repair would read past the bound is cut off and reported with the decoder's own error.
- The render fast path takes the last `--host` on the command line, as the `flag` package does: with `--host claude --host qwen` it used to preload a single normalizer for `claude`, taken from the first occurrence, while the render itself looked up `qwen`, so Qwen's payload was discarded (`model:--`, exit code 0). A value that names no registered host now preloads every normalizer instead of guessing, so `render` keeps its contract for it.

### 简体中文

#### 新增

- **新增五个状态栏宿主**，与内置宿主走同一套安全的 `wire`/`unwire` 流程（绝不静默覆盖第三方状态栏；无 `--replace` 时退出码 `3`，带 `--replace` 时按字节备份并原样恢复）：
  - **Kimi Code（`kimi`）** — 写入 `~/.kimi-code/tui.toml`（或 `$KIMI_CODE_HOME`）的 `[status_line]`，注释保留式 TOML 编辑，不触碰 `items` 等同表内的其他键。
  - **Qwen Code（`qwen`）** — 写入 `~/.qwen/settings.json`（或 `$QWEN_HOME`）的 `ui.statusLine`，并设置 `respectUserColors: true`；已含有下一代 CLI 所读取的顶层 `statusLine` 的文件在该位置管理（见「修复」）。
  - **Cursor CLI（`cursor`）** — 写入 `$XDG_CONFIG_HOME/cursor`/`~/.cursor/cli-config.json`（或 `$CURSOR_CONFIG_DIR`）的 `statusLine`；优先采用 payload 中的 `render_width_chars`。
  - **Grok Build（`grok`）** — 写入 `~/.grok/config.toml`（或 `$GROK_HOME`）的 `[ui.status_line]`；因 Grok 会隐藏空输出的状态行，`render` 始终至少输出一行。
  - **GitHub Copilot CLI（`copilot`）** — 写入 `~/.copilot/settings.json`（或 `$COPILOT_HOME`）的 `statusLine`，按 JSONC 无损编辑，注释与尾随逗号全部保留。
- `wire --host kimi` 会在 stderr 输出一条本地化提示，说明 Kimi Code 只渲染 stdout 第一行，并给出保持单行布局的 `hostOverrides.kimi.preset=minimal` 命令。
- 五个宿主均可在 `render`、`preview`、`doctor`（逐宿主冒烟渲染）、`setup`、`config` 宿主覆写以及会话详情检查器中使用；所有 `--host` 参数与错误提示均已列出全部宿主。
- 新增注释保留式 JSONC 文档编辑器（供 Copilot 绑定使用），且绝不修改调用方的输入缓冲区。
- 新增宿主的宽容 payload 解码：当某个数值字段无法用目标类型表示（文档写 int 却收到浮点、`int64`/`float64` 溢出如 `1e400`）时，只丢弃该字段而不是让整条状态栏消失；非法 JSON 仍会在测试中明确报错。整数字段中的整数值字面量（`50000.0`）会按该整数保留。
- 对新宿主上报的上下文比例做一致性清洗（丢弃负的窗口/用量、用量不超过窗口大小），忽略非有限或负的费用；经 Kimi Code / Qwen Code 接入的未知第三方模型不再被归为 Moonshot/Alibaba（否则会错误划分跨宿主配额快照）。

#### 修复

- 对新增的 TOML 宿主，解析失败的配置文件现在会在 `doctor`/`inspect` 中作为错误报告，而不是被静默当作"未绑定"。
- 解除 TOML 宿主绑定时只删除 agent-hud 自己的 `command`/`type` 键，并仅在表为空时移除表头，从而保留用户放在同一张表里的其他设置；内联表形式（`status_line = { command = "..." }`）会被原地编辑而不产生重复键。
- `wire --replace` 之后的 `unwire` 会在恢复第三方状态栏的同时，保留期间对配置文件所做的无关修改：仅当文件其余部分未变时才按字节回放备份，否则只把状态栏条目（含注释）移植回当前文件。
- Copilot `settings.json` 中手工复制出的、内部带注释的 agent-hud `statusLine` 副本不再在 `unwire` 后残留：此前副本被当作纯 JSON 解析以查找 agent-hud 的命令，带注释的副本读出的命令为空，`unwire` 报告成功却把 agent-hud 留在了文件里。现在每个副本都按其 JSONC 内容读取；若写入前发现仍会残留任何一份 agent-hud 命令，整份文档会被拒绝。
- 写在孤立 `"\r"`（很老的 Mac 编辑器会写，手工修改的文件也可能包含）之后的注释，现在会在移除其前面的设置、`wire`/`unwire` 往返以及 `config unset` 时保留。编辑器此前只把 `"\n"` 与 `"\r\n"` 当作换行，而 JSON 读取器同样把孤立 `"\r"` 当作换行：位于 `}` 前的页脚注释、写在文档尾随逗号之后的注释或下一条设置自己的引言注释，会被当作写在被移除设置那一行上而一并删除，`wire`/`unwire` 还可能把行注释写到闭括号之上。现在所有编辑器都按读取器的方式度量换行——唯一例外是 `//` 注释内部，读取器与编辑器都把行注释读到下一个 `"\n"`。
- 对 0 字节配置文件执行 `unwire` 现在是无操作，而不再对 JSON/JSONC 宿主报错。
- Grok Build 返回空的 `worktree.branch` 时不再覆盖有效的 `workspace.branch`。
- 宽度预算现在对所有来源统一上限为 1000 列，而不再只限 Cursor 的 `render_width_chars`：此前导出的 `COLUMNS=1000000` 会让 emitter 在每次刷新时把右对齐行填充成一条 1,000,247 字节的状态行（Kimi Code、Qwen Code、Grok Build、Copilot CLI 均受影响）。
- `render -host <id>`、`-host=<id>`（单横线）以及大小写混写的宿主名现在都能正确路由到对应 normalizer。此前 render 快速路径只预扫描 `--host`，这些写法会构建出仅含 Claude 的 normalizer 映射，其他宿主的 payload 被静默丢弃（显示 `model:--`，退出码 0）。
- Grok Build 的「始终至少输出一行」承诺现在由代码保证：折叠为零段的布局（例如在非仓库目录下只有 `[git]` 一行）会回退到 model+context 行，再不行则输出单个空格，不再让 Grok 移除状态行；其他宿主在此情况下行为不变（仍不输出）。
- Grok Build 在回合进行中的每次刷新都会显示 WORKING 标记：只要 `prompt_id` 非空即视为工作中，无论是 `state` 还是 `refresh_interval` 触发，标记不会再在长回合的大部分时间里消失。
- Qwen Code payload 中 Claude 形态的 `context_window.current_usage` 对象不再导致整个解码失败、状态栏空白；经典数值形式仍作为兜底被接受。
- `wire --replace` 之后，如果期间唯一的改动只是 TOML 多行字符串（`"""…"""` / `'''…'''`）内的空白或空行，`unwire` 不再回放过期备份——TOML 配置在按字节回放前会先做值级别的确认，否则只把状态栏条目移植回当前文件。
- 以 array-of-tables 形式写入的状态栏（Kimi Code 的 `[[status_line]]`、Grok Build 的 `[[ui.status_line]]`）现在在 `wire` 和 `unwire` 时都会干净地拒绝（退出码 `2`）。此前该形态会被报告为「未绑定」，而 `unwire` 仍会删掉 array 内的 `command` 键。
- 当配置文件中已不存在 agent-hud 自己的条目时（例如文件被删除后重建），`unwire` 不再把备份的第三方状态栏移植进去：没有自己的条目时 `unwire` 为无操作。
- 对宿主而言不可用的备份（格式不符、payload 被截断、不支持的 array-of-tables 形态）即使本身是合法 JSON，也不再永久阻塞 `unwire`：agent-hud 的条目照常移除，备份被挪开并加 `.corrupt` 后缀，同时报告原因。
- 当目标 section 仅以子表形式存在（`[status_line.extra]`、`[ui.status_line.theme]`）时，`wire` 现在会创建正确的 `[status_line]` / `[ui.status_line]` 表头，而不是把键放进子表后以 internal error 失败。
- Copilot 的 JSONC 编辑器不再在 `wire`/`unwire` 循环中丢失或错置注释，且 `unwire` 会逐字节还原用户的 `settings.json`，下文列出的布局变化除外（不以换行结尾的文件会被补上一个换行）：最后一个设置的行尾注释留在该设置所在行（此前会被重新输出到 agent-hud 条目之后，并随之一起被删除）；紧写在开头的 `{` 之后的注释留在括号所在行，并在解除绑定后回到 `}` 之前（此前会被挂到 agent-hud 的条目上并随之一起删除）；闭合括号前的页脚注释得以保留；恢复路径不再覆盖闭合括号前的注释；恢复时若文件中已有该条目，只替换它的值：条目前的注释保持原样——括号行上的备注、用户在 agent-hud 绑定期间改写或新增的注释——不会再被备份里的内容覆盖，也不会注入多余的空行。
- `wire --replace` 之后的 `unwire`，只在配置文件仍是 `wire` 写出的样子（忽略空白）时才按字节回放备份。agent-hud 绑定期间在状态栏条目自己那几行上改过的注释——条目前面的注释、条目所在行的注释——此前不会被察觉（比较时把条目连同其注释一起从两份文件里移除了），改动会被还原；现在只把条目放回，改动保留。
- 对 TOML 宿主（Kimi Code、Grok Build），`wire` 在命令自己所在的那一行替换状态栏命令，并保留该行的缩进与行尾注释。此前两者都会被丢掉，而注释只能靠按字节回放备份找回来——只要文件里别的任何内容变了，它就永久丢失。`unwire` 现在把备份中的值放回原来那几行：表留在文件中的原位，表头以及表内、表外的注释都在（此前整张表会被删掉并在文件末尾重建，导致表内注释变成孤儿、表头行上的备注丢失），agent-hud 添加的键被移除，值的写法保持用户原有的引号形式。
- Copilot `settings.json` 中的尾随逗号在 agent-hud 条目存续期间始终保留——无论它写在上一个设置之后、注释之后，还是独占一行——并在 `unwire` 之后回到原位；写在这种逗号后面的注释也会写回逗号之后。整个往返过程由一个自动生成的语料库固定：24,864 种文档布局（文件头、括号行注释、成员布局、页脚；LF 与 CRLF，带与不带 BOM），每一种都经过 `wire`、两种 restore 布局以及配置编辑器（配置编辑器拿到的是去掉 BOM 的文档，与 `config.jsonc` 的读取方式一致）写入，再解除绑定或移除，并按规则逐字节比对。少数布局会「落定」而非原样返回，但都不会丢注释：写在值与其尾随逗号之间的注释（`"preset": "full" /* c */, // keep`）在追加过条目之后，逗号会排到第一个注释之前；单行紧凑文档会多出追加条目所需的换行与逗号（`{"a": 1 /* c */}`）；对象再次变空时，写在括号行的块注释后面会把闭合括号写在同一行上（原本独占一行且有缩进的括号则保留那一行）。另有两处布局变化是有意为之：不以换行结尾的文件会被补上一个换行；最后一个成员与闭合括号之间的空格在 `wire` 拆分该行时消失。所有这些情况下第二次往返都不再改变任何内容。
- `config set`、`config unset` 与 Config Studio 保存现在对 `config.jsonc` 和 `.agent-hud.jsonc` 采用同一套注释规则：先添加再移除某个设置，文件会逐字节回到原样（包括尾随逗号）；最后一个设置的行尾注释留在该设置所在行，而不会漂移到随后添加的设置上；只有注释的文件中写在 `{` 同行的备注，在文件再次被清空后依然保留（此前 `config unset` 会把它删掉）；已存在的设置会按文件自身的换行符原地修改，因此写入 CRLF 文件的多行数组不再混入 LF 行。
- 移除某个设置时，写在它自己那一行上的注释——行尾注释或介绍它的注释——会随它一起移除，与手动删除这一行完全一致；其余注释全部保留。这是有意为之：此前这类注释会留在原处，挂到最后追加的那个设置上。
- 对文件中并不存在的设置执行 `config unset`，不再重写文件或刷新 undo 备份，`config undo` 也就不会还原出用户从未做过的改动。
- `config set` 给某个设置赋它已有的值时，会原样保留它的写法（此前会被重新编码，从而丢掉数组或对象内部的注释并改写布局），且不产生任何改动的命令什么都不写，undo 备份里仍是上一次真实改动所替换掉的内容。
- 含有重复键名的 `config.jsonc` 在所有路径上遵循与 Copilot `settings.json` 相同的规则：`config set` 修改最后一个重复项（即读取器实际生效的那一个），`config unset` 移除全部副本，而不是只改第一个却让设置依然生效。
- 对以 UTF-8 BOM 保存的 `settings.json`（例如 Windows PowerShell 5.1 的 `Out-File -Encoding UTF8`），GitHub Copilot CLI 的 `wire`/`unwire` 现在可以正常工作——此前 inspect、wire、unwire 都会报 `invalid character`——并会把 BOM 写回以保持宿主可读；`wire --replace` 写下的按字节备份也能同样恢复。
- 带有重复 `statusLine` 键的 Copilot `settings.json` 在所有路径上遵循同一规则：以最后一个重复项为准（与任何 JSON 读取器一致），因此 `wire` 替换它，`unwire` 删除全部副本，而不是只删第一个却报告成功、让 agent-hud 的命令留在文件里。
- 以 CRLF 换行写成的文件在 `wire`/`unwire` 之后保持 CRLF（此前插入的行只有 LF，且某个中间版本会让恢复的状态栏中出现重复的回车符）。
- 新宿主的宽容 payload 解码现在会收敛：含有多个无法表示的数字的 payload 会在每一个这样的字段上降级，而不是在第二个处失败并让整个 HUD 空白；当确实无法修复时，错误指向尚未解决的问题。
- 整数字段中的整数值浮点数（`"contextTokens": 50000.0`、`5e4`）现在按该整数保留（精确值，不经 float 舍入），不再被静默丢弃为零；非整数值与越界值仍视为缺失字段。
- 只丢弃真正出错的那一个数值字段：旧的路径后缀匹配会连带丢弃路径以出错字段名结尾的健康字段（顶层 `used_percentage` 与 `context_window.used_percentage` 并存时），而含点号、斜杠或波浪号的 map key 现在能精确定位到对应字段。
- 在期望非数值类型的位置收到数字（`"model": 12345`、`"planMode": 1`）重新被视为契约破坏并抛出解码器错误，而不是被静默替换为零值。
- 宽容解码只替换出错字面量的字节，payload 的其余字节保持原样。对象 key 永远不会被切掉：payload 的 map 无法接受的 key（如 `map[int64]string` 收到 `"lots"`），或与旁边出错的值拼写完全相同的 key（`{"m":{"lots":"lots"}}`），会以解码器自身的错误失败，因为 key 不能变成 `null`。
- 自由形态字段（`any`、`map[string]any`、`[]any`）中的越界数字与类型化字段一样被宽容处理：该字段变为 `null`，同级字段保留。
- 宽容解码现在能定位到带自定义 `UnmarshalJSON`/`UnmarshalText` 的成员内部的数值叶子：当该方法为该叶子返回解码器的错误时，叶子在该成员之下的文档字节上被定位并照常修复，无论该方法报告的偏移量是多少（多个这样的成员——包括重复成员——按各自的位置区分；叶子前面有一段不是合法 UTF-8 的字符串也不会中止查找）。该方法因其他原因报告的内容原样返回：类型不符的值、目标无法接受的对象 key，以及对 `null` 的拒绝——此时修复会如实报告该错误，而不是假装叶子已被修复。
- 只是「看起来像」出错叶子的叶子不会被改动，也不消耗修复轮次。在带自定义 `UnmarshalJSON` 的成员之下，错误路径是相对于该成员的，因此一个拼写得像路径的扁平 key（`"a": {"b": 1.5}` 前面的 `"a.b": 1.5`）曾被当作出错者；真正的出错叶子前面有 64 个这样的 key 时，所有轮次被耗尽，payload 得不到修复。
- 为 `,string` 字段写入的带转义的带引号数字（`"1.5"`）按解码后的文本比较，被替换的是该 token 自身的字节。带自定义方法的成员之下的叶子，按 plain decoder 在错误中的拼写方式匹配路径：key 中的斜杠写作 `~1`，波浪号写作 `~0`。
- 修复的读取量有上限，并按每一步实际读取的字节计费：引擎对一份文档的多轮扫描合计只算一次通读，与坏叶子的个数无关，因此一个含 31 个坏叶子的 2 MB payload 的代价约为一轮引擎读取加一次 plain decode，而不是每个叶子各通读一遍（此前耗时 0.4 秒）。修复过程将超过读取上限的文档——远超状态栏 payload 的正常开销——会被截断，并以解码器自身的错误报告。
- 修复后的 payload 被解码进一个空目标，调用方的值至多被两次解码写入：对重复解码不满足幂等性的类型（以 NaN 为 key 的 map、会追加内容的 `UnmarshalJSON`）不再累积中间尝试留下的内容。因此调用前目标中已有的内容不会被合并进修复后的结果；无需修复时仍按 `json.Unmarshal` 的方式合并。
- 命令里只是把 `agent-hud` 作为更长名字的一部分包含进去的状态栏——例如 `/opt/agent-hud-plugins/` 下的插件、名为 `agent-hud-statusline.js` 的脚本、位于名为 `agent-hud` 的目录中的程序、`agent-hudify`——在每一个接收状态栏命令的宿主上都被如实视为第三方的状态栏：`doctor` 报告 `foreign statusLine configured`，`wire` 不带 `--replace` 时拒绝执行，带 `--replace` 时先备份再替换，`unwire` 把它恢复回来。此前它会被当成本项目自己的状态栏：`wire` 不经备份直接覆盖，`unwire` 直接删除。Codex CLI `config.toml` 中的 `[mcp_servers.agent-hud]` 同理：只有当其 command 运行的是 agent-hud 程序时，`unwire` 才会移除它。
- 状态栏命令的归属由它运行的程序决定，而不是由子串决定：命令按 shell 的方式切分（引号、转义、环境变量赋值、`&&`/`;`/`|` 运算符、`env`/`nohup`/`nice`/`time`/`xargs`/`command` 等启动器，以及 `sh -c` 的命令体），只有当 `agent-hud` 本身就是程序名时才算作归属者。只是提到它的命令——命令替换里的 `$(agent-hud …)`、`alias agent-hud="…"`、`echo agent-hud`、位于同名目录下的路径——都是第三方状态栏：`wire` 不带 `--replace` 时退出码 `3`，`--replace` 之后由 `unwire` 原样恢复。`agent` 与 `agent-host` 这两种拼法不再被当成本项目。
- 状态栏备份按它所来自的设置文件区分（`<host>-statusline-<规范化路径的 12 位十六进制>.json`），适用于所有状态栏位于设置文件中的宿主。此前同一宿主的两个配置目录（例如两个 `CODEX_HOME`，或 `~/.copilot` 与 `$COPILOT_HOME`）共用一个 `<host>-statusline.json`：在第二个目录执行 `wire --replace` 会覆盖第一个目录的备份；在一个从未被 agent-hud 绑定过的目录里执行 `unwire`，可能把另一个目录的状态栏移植进去并删掉唯一的一份备份。备份记录现在记下自己的设置文件；由更早版本写下的记录（不含路径）只在当前文件仍带有 agent-hud 自己的条目时才被采用；指向其他文件的记录绝不会被触碰。`doctor` 只报告属于当前文件的备份；安装向导在备份目录旁列出设置文件路径，而不是一个它无从得知的文件名。
- 不以命令形式配置的状态栏——宿主内置预设（`{"type": "preset", …}`）、显式的 `null`（`"statusLine": null`）、Grok Build 的 `type = "disabled"`、只含用户自己键的 Kimi Code `[status_line]` 表——是一个既有的选择，不再被当作「未绑定」：`doctor` 报告 `foreignOwner: true` 及其识别到的类型，`wire` 不带 `--replace` 时退出码 `3` 且文件逐字节不变，`wire --replace` 先备份，`unwire` 逐字节恢复（包括字面的 `null` 与 `type = "disabled"`），并且在它仍在原位时 `unwire` 自身也退出 `3`。`wire` 与安装向导不再静默覆盖它，`unwire` 也不再把它删除。恢复的值不是命令时，`unwire` 输出得到该值的设置文件，而不是以一个空的 `: ` 结尾的行。
- Qwen Code 的两个状态栏槽位均纳入管理。下一代 CLI（`@qwen-code/cli` 1.0）读取 `settings.json` 顶层的 `statusLine`；经典 CLI（0.x）读取 `ui.statusLine`；两者共用同一个文件。此前 `wire`/`doctor`/`unwire` 被写死在嵌套键上，于是下一代安装的第三方状态栏不可见（`doctor`：未绑定），`wire` 添加了一个宿主根本不读的嵌套条目却报告成功。现在管理的是所安装版本实际读取的槽位：全新的文件仍然写入嵌套的 `ui.statusLine` 并带 `respectUserColors: true`；已含有顶层 `statusLine` 的文件在该位置管理。同时含有两者的文件会被拒绝，并以一条点名两个键的说明退出（退出码 `2`，不写入、不备份），因为 agent-hud 无法得知所安装的 Qwen 版本读取的是哪一个。
- Config Studio 一次保存中既修改一个设置又移除另一个、且被移除设置的父对象随之变空的情况，不再被 `internal error: removing … would change what the document means` 拒绝：`SaveDraft` 中「本次保存只有删除」的判断拿被移除的指针数量与操作数量作比较，而一次移除若顺带清空了父对象会被计两次，于是最常见的情形（修改任意字段并把 `layout.horizontalPadding` 从 1 改为 0）恰好命中，意义检查随即看到被修改的字段并失败。这个判断反过来也会出错：对一次没有清空任何父对象的纯删除，意义检查被整个跳过。现在「是否只有删除」逐个操作判断，意义检查对每一次这样的保存都会运行，并使用它真正移除的指针。
- Grok Build 与 Cursor CLI 只凭各自的程序名被检测到。此前 `doctor`/`setup` 把任何名为 `agent` 的可执行文件当作 Grok Build 已安装、把任何名为 `agent-host` 的当作 Cursor CLI，于是一台 `PATH` 上恰好有无关同名启动器的机器会把该宿主列为「已检测到」，安装向导会预选它，并给它写出一个用户从未要求的设置文件。现在只有 `grok` 与 `cursor-agent` 算数（设置文件及其目录仍然算，与之前一致）。
- Qwen Code 的 token 数字是会话总量。`metrics.models` 为每个模型各保存一份累计计数，切换过模型的会话此前只显示其中一个模型的份额（最大的那个），且取决于 Go 随机化的 map 迭代顺序。现在优先采用 `context_window.total_input_tokens`/`total_output_tokens`——Qwen 自己的会话计数器——缺失时对所有模型求和；缓存命中率以它所占用的那部分输入为分母；只有输出没有输入的会话计数器不再抹掉模型仍在报告的输入。
- Grok Build 的兜底行（模型与上下文，因 Grok 会隐藏空的状态行而输出）不再被那个让布局塌缩的配置本身清空：此前 `hostOverrides.grok.layout.rows`、`layout.narrow.rows` 或 `layout.narrow.hideSegments` 会再次替换兜底行，在应显示模型名的位置只留下一个空格。兜底行现在由去掉宿主覆写与窄屏规则的有效配置构建。
- 宽容的 payload 解码现在按它实际读取的字节计入读取预算。每一轮修复都会从文档的第一个字节重新解码（JSON 引擎没有续读位置），但预算只计入从上一轮错误位置到这一轮错误位置之间的字节：一个带有 64 个坏叶子的 4 MiB payload 实际读取约 272 MiB，却只被计了 16 MiB，因此上限永远无法终止这个循环。现在每一轮引擎解码都按一次完整读取计入，修复读取量将超过上限的文档会被截断并以解码器自身的错误报告。
- 渲染快速路径采用命令行上最后一个 `--host`，与 `flag` 包的行为一致：此前 `--host claude --host qwen` 会按第一次出现预加载 `claude` 的单个 normalizer，而渲染本身查找的是 `qwen`，于是 Qwen 的 payload 被丢弃（`model:--`，退出码 0）。未注册的宿主名现在会预加载全部 normalizer 而不是猜测，`render` 对它的契约得以保持。

## [v1.0.0] - 2026-12-08

### English

First stable release of **Agent HUD** — a single zero-dependency static Go binary providing one unified, modular statusline engine and interactive TUI studio across **Claude Code**, **Antigravity CLI (`agy`)**, **Pi**, and **Codex CLI (`v0.174+`)**.

#### Highlights

- **Unified 4-Host Statusline Engine**:
  - **Claude Code & Antigravity CLI (`agy`)**: Fast ANSI subprocess rendering (`stdin -> stdout`) with normalized quota semantics (`used_percentage` and `remaining_fraction`), grouped Agy `Gemini 5h / 7d` and `3P 5h / 7d` buckets, and live reset countdowns.
  - **Pi Coding Agent**: Zero-dependency TypeScript bridge communicating asynchronously over a session-scoped companion IPC daemon with strict width clamping.
  - **Codex CLI (`v0.174+`)**: Built-in pure-Go stdio MCP server (`agent-hud mcp`) emitting version-gated multi-line `UiTree` JSON with zero refresh tokens.
- **18 Pluggable Modules, 4 Presets & Orthogonal Metric Bars**:
  - Presets `full` (3 rows), `compact` (2 rows), `minimal` (1 row), and `zen` (1 row) with automatic narrow-terminal degradation (`<100` cols) and empty-row collapsing.
  - Independently combine `valueFormat` (`percent`, `fraction`, `both`, `none`) with `barStyle` (`bar` `█░`, `blocks` `▰▱`, `squares` `■`, `none`), plus global `customSegments`, clickable project links, and a read-only 200ms-bounded Git collector.
- **Interactive TUI Suite**:
  - `agent-hud setup`: 5-step guided Huh v2 setup wizard with automatic host detection and safe wiring.
  - `agent-hud config`: Full-screen Bubble Tea v2 Config Studio with Wide 120 + Narrow 80 live preview across all 4 hosts.
  - `agent-hud -p` / `agent-hud inspect`: Auto-polling Session Inspector showing active cross-host sessions, deduped quotas, spend ledger, and system memory (`--json` / `--plain` supported).
- **Cross-Host Quotas, Offline Spend Ledger & Fast Startup**:
  - Provider-scoped quota sharing, incremental byte-offset transcript cursor, offline session/daily cost ledger, and streaming `json/v2` `jsontext` encoding to cut cold-start latency and eliminate row flash-in.
- **Lossless JSONC Config & 5-Language i18n**:
  - Comment-preserving JSONC storage with optimistic concurrency checks, automatic `.undo.jsonc` rollback, IDE JSON Schema, and workspace security guard blocking project-level executable `customSegments`.
  - Embedded `en`, `zh-CN`, `zh-TW`, `ja`, and `ko` catalogs with custom locale pack overrides and accurate CJK grapheme width alignment.
- **Safe Installation & 6-Platform Verified Distribution**:
  - Native plugins/packages for Claude Code, Agy, Pi, and Codex, plus transactional `wire`/`unwire` that backs up and restores existing third-party statuslines without silent overwrites.
  - Static `CGO_ENABLED=0` binaries and compressed archives for macOS, Linux, and Windows (`arm64` & `amd64`) with retry/mirror downloads and fail-closed SHA-256 verification.

---

### 简体中文

**Agent HUD** 首个正式稳定版 —— 基于单文件零外部依赖静态 Go 二进制，一套引擎统一驱动 **Claude Code**、**Antigravity CLI (`agy`)**、**Pi** 与 **Codex CLI (`v0.174+`)** 的模块化终端状态栏与全屏 TUI 配置工作室。

#### 核心亮点

- **四端统一状态栏引擎**：
  - **Claude Code 与 Antigravity CLI (`agy`)**：极速 ANSI 子进程渲染（`stdin -> stdout`），统一归一化相反的配额语义（`used_percentage` 与 `remaining_fraction`），Agy 端按系列成组展示 `Gemini 5h / 7d` 与 `3P 5h / 7d` 配额及精确重置倒计时。
  - **Pi Coding Agent**：零外部依赖 TypeScript 薄桥接，通过随会话启停的本地伴生 Socket Daemon 异步通信，并做严格列宽裁剪防止折行。
  - **Codex CLI (`v0.174+`)**：内置纯 Go stdio MCP 服务（`agent-hud mcp`），按版本自动门控输出多行原生 `UiTree` JSON，刷新过程零 Token 消耗。
- **18 个可插拔模块、4 套预设与正交进度条**：
  - 内置 `full`（3 行）、`compact`（2 行）、`minimal`（1 行）与 `zen`（1 行）四套预设，支持 `<100` 列窄屏自动降级与空行折叠。
  - 数值格式 `valueFormat`（`percent`、`fraction`、`both`、`none`）与进度条样式 `barStyle`（`bar` `█░`、`blocks` `▰▱`、`squares` `■`、`none`）自由正交组合，并支持全局自定义命令模块 `customSegments`、可点击项目链接及 200ms 超时封顶的只读无锁 Git 采集器。
- **全套交互式 TUI 工具链**：
  - `agent-hud setup`：5 步 Huh v2 引导向导，自动探测已安装宿主并安全绑定。
  - `agent-hud config`：Bubble Tea v2 全屏配置工作室（Config Studio），支持 Wide 120 + Narrow 80 双宽度四宿主实时预览。
  - `agent-hud -p` / `agent-hud inspect`：自动轮询的会话详情检查器（Session Inspector），一站查看跨宿主活跃会话、去重配额快照、费用账本与系统内存（支持 `--json` / `--plain` 导出）。
- **跨宿主配额共享、离线费用账本与极速冷启动**：
  - 按 provider 维度的跨宿主配额共享、字节偏移增量 JSONL 游标、本地离线会话/当日费用账本，以及基于 `json/v2` `jsontext` 的流式热路径，大幅降低冷启动延迟并消除首屏行闪烁。
- **无损 JSONC 配置与五语内置（东亚宽字符对齐）**：
  - 保留注释的 JSONC 无损回写，具备乐观锁并发检测、写入前自动 `.undo.jsonc` 回滚备份、IDE JSON Schema 补全，并严格拦截项目级 `.agent-hud.jsonc` 中的可执行 `customSegments`。
  - 内置 `en`、`zh-CN`、`zh-TW`、`ja`、`ko` 五种完整词条，支持外部自定义语言包覆盖及精确的中日韩与 Emoji 终端列宽对齐。
- **安全绑定安装与 6 平台强制校验分发**：
  - 支持四端原生插件/包渠道安装，事务式 `wire`/`unwire` 自动备份与还原既有第三方状态栏，绝不静默覆盖。
  - 提供 macOS / Linux / Windows（`arm64` & `amd64`）全静态 `CGO_ENABLED=0` 二进制与压缩包，支持下载重试、镜像源与强制失败关闭的 SHA-256 校验。

---

### Quick Install / 快速安装

```bash
# Claude Code (native plugin / 原生插件)
/plugin install agent-hud --marketplace FlameMida/agent-hud

# Antigravity CLI (native plugin / 原生插件)
agy plugin install https://github.com/FlameMida/agent-hud

# Pi Coding Agent (native package / 原生包)
pi install npm:agent-hud

# Codex CLI (native plugin marketplace / 原生插件市场)
codex plugin marketplace add https://github.com/FlameMida/agent-hud
codex plugin add agent-hud@agent-hud

# Standalone binary (fail-closed SHA-256 verified / 独立二进制安装，强制 SHA-256 校验)
AGENT_HUD_VERSION=1.0.0 ./scripts/install.sh
```

**Full Changelog**: [v1.0.0](https://github.com/FlameMida/agent-hud/commits/v1.0.0)
