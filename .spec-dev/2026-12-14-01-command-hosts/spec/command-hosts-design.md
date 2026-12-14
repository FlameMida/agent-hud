# 主流命令型宿主适配与设置文件安全编辑（command-hosts）设计

## 目标与范围

为 `agent-hud` 补齐五个主流命令型宿主——Kimi Code（`kimi`）、Qwen Code（`qwen`）、Cursor CLI（`cursor`）、Grok Build（`grok`）与 GitHub Copilot CLI（`copilot`）——的状态栏接入：宿主在每次刷新时拉起短进程 `agent-hud render --host <id>` 并从 `stdin` 读取 JSON，agent-hud 通过向宿主的设置文件写入一条状态栏命令完成绑定。五个宿主的设置文件格式与键位各不相同：`kimi` 与 `grok` 是 TOML（`~/.kimi-code/tui.toml` 的 `[status_line]`、`~/.grok/config.toml` 的 `[ui.status_line]`），由保留注释与格式的行编辑器定点修改；`qwen` 与 `cursor` 是严格 JSON（`ui.statusLine` / 顶层 `statusLine`）；`copilot` 的 `settings.json` 允许注释与尾逗号，经 `hujson` 以 JSONC 方式无损编辑。所有宿主沿用与内置宿主相同的 `wire` / `unwire` 安全契约：不是 agent-hud 托管的状态栏绝不静默覆盖（退出码 `3`），`--replace` 先备份再替换，`unwire` 把备份的值恢复回去（命令型宿主在文件自 `wire` 后未被改动时逐字节恢复原文）；备份按设置文件隔离；设置文件的解析、所有权判定与宿主检测都以「不碰用户的文件」为最高优先级。

## 非目标

- **不包含 Codex CLI 的 MCP 状态栏服务**：归属 `.spec-dev/2026-12-07-04-codex-mcp-adapter`（`agent-hud mcp` stdio JSON-RPC 与 `UiTree` 发射器）；本设计只把 codex 的备份按 `CODEX_HOME` 隔离这一条对齐到同一规则。
- **不包含 Pi 进程内扩展与伴生守护进程**：归属 `.spec-dev/2026-12-07-03-daemon-and-pi-adapter`。
- **不在运行时依赖宿主 CLI**：agent-hud 不读取任何宿主的私有数据库，不调用 `kimi` / `qwen` / `cursor-agent` / `grok` / `copilot` 子进程，也不在测试中安装它们；宿主检测只看设置文件、其目录与 `PATH` 上宿主自有的程序名。
- **不定义 Config Studio 的保存语义**：`config.jsonc` 的混合「修改 + 删除」保存与纯删除校验归属 `.spec-dev/2026-12-07-05-tui-configurator`；本设计只保证命令型宿主的 `wire` / `unwire` 不经过那条路径。
- **不改变 `render` 的退出码契约**：渲染快速路径的任何预解析失败都以退出码 `0` 收场，并退回到完整的归一化器集合。

## 关键决策

- **备份按设置文件隔离**：备份文件名为 `<host>-statusline-<12 位十六进制>.json`，十六进制是规范化后设置文件路径的 SHA-256 前 12 位（解析父目录的符号链接、保留基名原拼写，仅 Windows 折叠大小写）。同一宿主的两个配置目录（`QWEN_HOME`、`KIMI_CODE_HOME`、`CLAUDE_CONFIG_DIR`……）各有一份备份，互不覆盖；备份记录以短键 `settingsPath` 标明所属设置文件（从不写完整路径），记录指向另一个目标时对当前文件而言就是「没有备份」，既不采用也不移动。旧构建留下的按宿主命名的 `<host>-statusline.json` 没有目标键，只在文件仍带有 agent-hud 自己的条目（claude / agy / codex 要求条目与 `wire` 写出的完全一致）时被采用，且只做原样回放、从不移植。
- **「外来」= 任何 agent-hud 不托管的状态栏**：存在但没有 agent-hud 命令的 `statusLine`——第三方命令、宿主内置 preset、显式 `null`、`type = "disabled"`、只含用户自有键的 TOML 表（如 kimi 的 `items`）——都是别人做出的选择：`doctor` 报告 `foreignOwner`，`wire` 无 `--replace` 时退出 `3` 且文件逐字节不变，`--replace` 先备份再替换，`unwire` 在它仍在原处时退出 `3`。只有 TOML 中以子表头（`[status_line.extra]`）形式存在、本身不持有任何键的表不算「已有状态栏」。
- **命令归属以程序名判定**：一条命令是 agent-hud 自己的，当且仅当 `agent-hud` 作为整体程序名出现在命令位置——裸名或路径、任意大小写、带或不带引号、带或不带 `.exe`、允许 npm 版本后缀（`agent-hud@1.2.3`），前面可以隔着 `NAME=value` 赋值、`command` / `exec` / `env` / `nohup` / `xargs` / `time` / `sudo` / `doas` / `nice` / `npx` / `timeout` 及其选项、控制运算符（管道、列表、子 shell、换行）或 `sh -c` / `bash -c` 的命令体。其余一切含这几个字母的行都是第三方的：作为参数或标签（`my-status --label agent-hud`、`echo agent-hud`、`which agent-hud`）、作为重定向目标、函数定义、命令替换与别名体、更长名字的一部分（`agent-hud-statusline.js`、`agent-hudify`、`/opt/agent-hud/bin/starship-statusline`）、目录叫 `agent-hud` 而程序不是它，以及无法可靠切分的行（未闭合引号或 `$(…)`、here-document、算术展开）。存疑时归第三方。
- **Qwen 槽位按代际选择**：经典 Qwen Code 0.x 读取嵌套的 `ui.statusLine`，下一代 `@qwen-code/cli` 1.0 读取顶层 `statusLine`，两者共用同一份 `settings.json`。agent-hud 管理文件已经持有的那个槽位；全新文件写入嵌套槽位并带 `respectUserColors: true`；两个槽位同时持有状态栏且不全是 agent-hud 自己的命令时无法判断宿主读哪一个，一律拒绝（退出码 `2`，点名两个键），什么都不写、不备份。
- **Grok 非空输出契约**：Grok Build 在状态命令输出为空时整行隐藏状态栏，因此 `grok` 归一化器声明 `RequiresNonEmptyOutput`。常规排版塌缩为零段时退回一行「模型 + 上下文」，该行由有效配置（去掉 `hostOverrides` 与 `layout.narrow`）重新构建，不被 `hostOverrides.grok.layout.rows`、`layout.narrow.rows` 或 `layout.narrow.hideSegments` 再次清空；仍为空时输出单个空格。其他宿主保持原样，空排版输出零字节。
- **宿主检测只认宿主自有程序名**：`grok` 凭 `grok`、`cursor` 凭 `cursor-agent` 判定已安装；泛称 `agent` / `agent-host` 同样可能是别家产品的启动器或别名，不算证据。设置文件本身或其父目录存在仍算已检测。误判为已检测会让 `setup` 向导预选一个并未安装的宿主并替它写出设置文件。

## 行为规范

### Requirement: 非 agent-hud 托管的状态栏配置保护

设置文件中存在、但不携带 agent-hud 自己命令的状态栏 SHALL 被视为既有选择：`doctor` / `Inspect` 报告 `Wired=false` 且 `ForeignOwner=true`，状态消息描述实际存在的值而绝不写成「not wired」；`wire` 在没有 `--replace` 时 SHALL 返回 `ErrForeignStatusLine`（CLI 退出码 `3`）且文件逐字节不变、不写备份；`--replace` SHALL 先逐字节备份再替换并报告 `Replaced=true`；`unwire` 在该值仍在原处时 SHALL 返回 `ErrForeignStatusLine`（退出码 `3`）且不触碰文件。该规则 SHALL 覆盖五个命令型宿主与内置的 `claude` / `agy`。

#### Scenario: preset、null、`type = "disabled"` 与 items-only 表的保护与逐字节恢复

- **GIVEN** 某命令型宿主的设置文件持有一种无命令的状态栏：`qwen` 的 `ui.statusLine` 为 `{"type": "preset", "items": [...]}`、`cursor` 的 `statusLine` 为 preset 对象、`grok` 的 `[ui.status_line]` 仅含 `type = "disabled"`、`kimi` 的 `[status_line]` 仅含 `items = ["model"]`、`copilot` 的 JSONC 文档（带注释）中 `statusLine` 为 preset 对象，或 `qwen` / `cursor` / `copilot` 的 `statusLine` 为字面量 `null`
- **WHEN** 依次执行 `doctor --host <id> --json`、不带 `--replace` 的 `wire --host <id>`、`unwire --host <id>`、带 `--replace` 的 `wire --host <id>`，最后再执行 `unwire --host <id>`
- **THEN** `doctor` 报告 `wired=false`、`foreignOwner=true`，`command` 为空，消息含该值的描述（如 `type "preset"`、`null`、`type = "disabled"`，kimi 的 items-only 表则为「no command」）且不含「not wired」；不带 `--replace` 的 `wire` 与 `unwire` 均退出 `3`，文件逐字节不变，备份目录下没有该宿主的备份；`wire --replace` 退出 `0`、留下恰好一份备份并写入 agent-hud 的命令；最后的 `unwire` 退出 `0`、输出「restored the previous statusLine setting in <设置文件>」（无命令可命名），文件逐字节回到原文——字面量 `null` 原样回来而非键被删除——备份随之消失，`doctor` 再次报告该既有选择且 `backupExists=false`

#### Scenario: 内置 claude / agy 宿主的同一契约

- **GIVEN** `~/.claude/settings.json` 或 agy 的 `settings.json` 持有无命令的 `statusLine`：preset 对象、字面量 `null`、`{"type": "command", "command": ""}` 或空对象 `{}`
- **WHEN** 依次执行 `Inspect`、不带 `--replace` 的 `wire`、带 `--replace` 的 `wire`、`unwire`
- **THEN** `Inspect` 报告 `Wired=false` 且 `ForeignOwner=true`；不带 `--replace` 的 `wire` 返回 `ErrForeignStatusLine` 且文件逐字节不变；`--replace` 写出按设置文件命名的备份；`unwire` 恢复之前的值——原文为 `null` 时回来的是 `"statusLine": null` 且不含 `agent-hud`——之后 `Inspect` 报告 `BackupExists=false`

#### Scenario: 只以子表头存在的 TOML 表不算既有状态栏

- **GIVEN** `kimi` 的 `tui.toml` 只含 `[status_line.extra]` 子表头而 `[status_line]` 本身不持有任何键
- **WHEN** 不带 `--replace` 执行 `wire --host kimi`
- **THEN** `wire` 不以退出码 `3` 拒绝，而是在正确的 `[status_line]` 表下写入 `command`；相对地，`status_line = { refresh_ms = 250, }` 这类只含用户自有键的行内表是既有选择，`wire` 需要 `--replace`、留下备份，`unwire` 逐字节恢复

### Requirement: 命令归属以程序名判定

`isAgentHUDCommand` SHALL 以 shell 感知的命令位置切分判定一条状态栏命令是否运行 agent-hud 程序：先按控制运算符（管道、列表、子 shell、换行）把一行切成若干段命令，再对每一段从左读起。`agent-hud` MUST 作为整体程序名出现（大小写不敏感、裸名或路径、带或不带 `.exe`、可带 npm 版本后缀），且 MUST 是跳过重定向、`NAME=value` 赋值与已知启动器（`command`、`exec`、`env`、`nohup`、`xargs`、`time`、`sudo`、`doas`、`nice`、`npx`、`timeout`）及其取值选项后的第一个词，或是 `sh` / `bash` / `zsh` / `dash` / `ksh` 的 `-c` 命令体（命令体本身再按同一规则判定）；一段中第一个既非重定向、赋值、启动器也非 agent-hud 的词 SHALL 终止该段的搜索。判定为「不是 agent-hud」的行 SHALL 在每个宿主上按第三方处理：`ForeignOwner=true`、`wire` 与 `unwire` 拒绝且文件不变、`--replace` 备份、`unwire` 恢复。

#### Scenario: 启动器、赋值、控制运算符与 shell -c 之后的 agent-hud 是自己的

- **GIVEN** 状态栏命令分别为 `nohup agent-hud render --host claude`、`env -i FOO=bar agent-hud render --host claude`、`nice -n 5 agent-hud render --host claude`、`timeout 5 agent-hud render --host claude`、`xargs -I{} agent-hud render --host claude`、`command agent-hud render --host claude`、`exec agent-hud render --host claude`、`sudo -u neo -g staff agent-hud render --host claude`、`doas -u neo agent-hud render --host claude`、`A=1 B=2 agent-hud render --host claude`、`PATH=/opt/agent-hud/bin:$PATH agent-hud render --host claude`、`cat input.json | agent-hud render --host claude`、`cd /tmp && agent-hud render --host claude`、`(agent-hud render --host claude 2>&1) &`、`agent-hud render --host claude > out.txt 2> err.txt`、`2>/dev/null >out agent-hud render --host claude`、`sh -c "agent-hud render --host claude"`、`bash -o pipefail -lc 'agent-hud render --host claude'`、`sh -c 'my-status; agent-hud render --host claude'`、`./agent-hud render --host claude`、`'agent-hud' render --host claude`、`"agent-hud.exe" render --host claude`、`c:\TOOLS\Agent-Hud.EXE render --host claude`、`/data/agent-hud/bin/agent-hud render --host kimi`
- **WHEN** 以 `isAgentHUDCommand` 判定这些命令
- **THEN** 每一条都判定为 agent-hud 自己的命令

#### Scenario: 参数、标签、echo、命令替换、别名与名为 agent-hud 的目录是第三方的

- **GIVEN** 状态栏命令分别为 `my-status --label agent-hud`、`ccstatusline --name agent-hud`、`echo "agent-hud" | my-status`、`echo agent-hud`、`which agent-hud`、`command -v agent-hud`、`find . -name agent-hud`、`FOO=agent-hud starship`、`sh -c 'echo agent-hud'`、`sh /opt/agent-hud/run.sh`、`echo hi >agent-hud`、`cat <agent-hud`、`agent-hud() { agent-hud render --host claude; }`、`# agent-hud render --host claude`、`echo $(agent-hud render --host claude)`、`export AGENT_HUD_PATH=$(which agent-hud)`、``echo `agent-hud render` ``、`alias agent-hud='my-status'`、`/opt/agent-hud-plugins/starship-statusline`、`/opt/agent-hud/bin/starship-statusline`、`node /opt/agent-hud/agent-hud.js`、`/opt/agent-hud/`、`ls agent-hud/`
- **WHEN** 以 `isAgentHUDCommand` 判定这些命令
- **THEN** 每一条都判定为第三方；其中 `/opt/agent-hud-plugins/starship-statusline` 在 `claude` / `agy` / `kimi` / `qwen` / `cursor` / `grok` / `copilot` 上，`my-status --label agent-hud`、`ccstatusline --name agent-hud` 与 `echo "agent-hud" | my-status`（含单引号拼写）在 `claude` / `qwen` / `copilot` 上，使 `Inspect` 报告 `ForeignOwner=true` 并以该命令为 `Command`，`wire` 与 `unwire` 返回 `ErrForeignStatusLine` 且文件逐字节不变，`--replace` 备份后 `unwire` 把原命令带回、文件中不再含 agent-hud 自己的命令

### Requirement: 备份按设置文件隔离

`wire --replace` 写出的备份 SHALL 以 `<host>-statusline-<12 位十六进制>.json` 命名，键由 `BackupFileName(host, target)` 从规范化后的设置文件路径派生（清理并绝对化、解析父目录符号链接、保留基名、仅 Windows 折叠大小写），记录 SHALL 以短键 `settingsPath` 标明所属文件而非完整路径。`unwire` 与 `Inspect` SHALL 只认当前设置文件自己的记录：指向另一文件的记录是「无备份」，不采用、不删、不挪到 `.corrupt`；没有目标键记录时才读旧构建的按宿主命名文件，且仅在文件仍带有 agent-hud 自己的条目时采用、只原样回放。`unwire` 在一个 agent-hud 从未 `wire` 过的目录里 SHALL 是无操作：不移植任何条目，文件逐字节不变，记录保留。`Inspect` SHALL 只为当前文件报告 `BackupExists`。`setup` 向导的确认框 SHALL 把备份目录与每个受影响宿主的设置文件并列显示，而不拼出一个可能错误的备份文件名。codex 的 `config.toml` 备份 SHALL 遵循同一规则（按 `CODEX_HOME` 隔离，旧记录只在文件仍带 agent-hud 自己的 provider 时采用）。

#### Scenario: 同一宿主的两个配置目录各有一份备份，按任意顺序解绑都恢复各自的原文

- **GIVEN** 同一 `HOME` 下，`kimi` / `qwen` / `cursor` / `grok` / `copilot` / `claude` / `agy` 之一的宿主通过其配置目录环境变量分别指向目录 A 与目录 B，两处设置文件各持有带不同标记的第三方状态栏命令，且共用同一个数据目录
- **WHEN** 先后对 A、B 各执行 `wire --host <id> --replace`，再按「A 后 B」与「B 后 A」两种顺序分别执行 `unwire`
- **THEN** 两次 `wire` 报告 `Replaced=true` 且 `BackupPath` 互不相同，各自等于 `<DataDir>/backups/<host>-statusline-<12hex>.json`；`Inspect` 在两个目录都报告 `Wired=true` 且 `BackupExists=true`；两种顺序下每个目录的 `unwire` 都恢复自己的命令，文件逐字节等于各自原文（`claude` / `agy` 按解码后的内容相等），两份备份都被消费，之后 `Inspect` 报告 `BackupExists=false` 且第三方状态栏回来

#### Scenario: 未 wire 过的目录里 unwire 是无操作，他方记录不被触碰

- **GIVEN** 目录 B 已 `wire --replace` 且其记录被复制到旧构建的按宿主命名文件 `<host>-statusline.json`，目录 A 的设置文件不含 agent-hud 的条目
- **WHEN** 在 A 执行 `unwire --host <id>`
- **THEN** `unwire` 成功返回但 `RestoredBackup=false` 且 `SkippedBackupReason` 为空，A 的文件逐字节不变，按宿主命名的记录原样保留（未被改名、未挪到 `.corrupt`），`Inspect` 对 A 报告 `BackupExists=false`

#### Scenario: 旧记录只在文件仍带 agent-hud 条目时采用，且只回放不移植

- **GIVEN** 一个由当前构建写出、随后被改名为 `<host>-statusline.json` 并删除 `settingsPath` 字段的旧格式记录（claude / agy / codex / 五个命令型宿主之一）
- **WHEN** 先在文件仍为 `wire` 写出状态时执行 `unwire`，再重新 `wire --replace`、重建旧记录、把文件改写为不含 agent-hud 条目的内容后执行 `unwire`
- **THEN** 第一次 `unwire` 恢复原文并删除旧记录；第二次 `unwire` 不恢复、不移植、文件不变，旧记录保留；随后对原文件 `wire --replace` 写出新的目标键记录而不动旧记录。对 codex，旧记录只在文件带 `status_line_provider = { server = "agent-hud", tool = "statusline" }` 时恢复；一个只带 `[mcp_servers.agent-hud]` 而 provider 为 `"default"` 的文件不被写入另一个目录的 provider，记录保留

#### Scenario: 记录格式与向导的备份提示

- **GIVEN** `cursor` 的设置文件持有第三方命令，`setup` 向导的第 5 步选中了 `ForeignOwner=true` 的宿主并弹出确认框
- **WHEN** 执行 `wire --host cursor --replace` 并读取 `BackupPath` 指向的记录，同时读取确认框的「Backup Path」一行
- **THEN** 记录含 `host: "cursor"`、12 位小写十六进制的 `settingsPath` 键、不包含设置文件路径，且 `previousB64` 解码后逐字节等于原文；确认框显示 `<备份目录> (<host>: <设置文件路径>)` 而非拼出的文件名。`BackupFileName` 对同一路径的不同拼写（`/./`、相对与绝对）返回相同名字，对不同文件或不同宿主返回不同名字，且是单个不含路径分隔符的安全段

### Requirement: Qwen Code 双槽位状态栏管理

`qwen` 的设置文件 SHALL 由 `qwenStatusLineSlots` 统一决定被管理的槽位：顶层 `statusLine`（`@qwen-code/cli` 1.0 读取）存在时管理它——顶层 `null` 也算存在，是显式「关」；否则管理 `ui.statusLine`（经典 0.x 读取），全新文件也写入此处并带 `respectUserColors: true`。`wire` / `unwire` / `Inspect` SHALL 对被管理的槽位保持与单槽位宿主完全相同的所有权、备份与恢复契约。两个槽位同时持有状态栏且不全是 agent-hud 自己的命令时 SHALL 拒绝（`wire`、`wire --replace` 与 `unwire` 均 CLI 退出码 `2`，错误点名 `statusLine` 与 `ui.statusLine` 两个键、提示移除其一、不是「internal error」），文件逐字节不变、不写备份，`Inspect` 既不报 `wired` 也不报裸「not wired」而是解释歧义。两槽位全是 agent-hud 自己的命令时 `unwire` SHALL 清掉每一份副本。

#### Scenario: 按文件已持有的槽位管理，全新文件写嵌套槽位

- **GIVEN** 三份 `~/.qwen/settings.json`：(a) 顶层 `statusLine` 持有第三方命令 `/usr/local/bin/other-hud`；(b) 顶层 `statusLine` 持有 agent-hud 的命令；(c) 文件不存在
- **WHEN** 对 (a) 依次执行 `doctor --host qwen --json`、`wire --host qwen`、`unwire --host qwen`、`wire --host qwen --replace`、`unwire --host qwen`；对 (b) 执行 `wire --host qwen` 再 `unwire --host qwen`；对 (c) 执行 `wire --host qwen`
- **THEN** (a) `doctor` 报告 `foreignOwner=true` 且 `command` 为该第三方命令，`wire` 与 `unwire` 均退出 `3` 且文件不变，`--replace` 后文件顶层槽位是 agent-hud 的命令、不含 `"ui"` 也不含第三方命令，`unwire` 输出「restored previous statusLine: /usr/local/bin/other-hud」且文件逐字节回到原文；(b) `wire` 是无备份的普通更新，文件中 agent-hud 命令恰出现一次且没有新增 `"ui"`，`unwire` 后文件不含 `agent-hud` 也不含 `statusLine`；(c) 文件含 `"ui"` 与 `"respectUserColors": true`，且没有顶层 `"statusLine"`

#### Scenario: 两个槽位同时持有状态栏时拒绝并点名两个键

- **GIVEN** `~/.qwen/settings.json` 同时持有顶层 `statusLine` 与 `ui.statusLine`，其中至少一个不是 agent-hud 的命令（第三方顶层 + agent-hud 嵌套、agent-hud 顶层 + 第三方嵌套、两者均非 agent-hud）
- **WHEN** 分别执行 `wire --host qwen`、`wire --host qwen --replace`、`unwire --host qwen` 与 `doctor --host qwen --json`
- **THEN** 三次写操作都退出 `2`（不是 `3`），`stderr` 同时含 `statusLine`、`ui.statusLine` 与「remove」，不含「internal error」；文件逐字节不变；备份目录下没有 `qwen` 的备份；`doctor` 报告 `wired=false`，状态消息同时提到两个键而不是「not wired」

#### Scenario: 两槽位全是 agent-hud 时 unwire 清掉每一份

- **GIVEN** `~/.qwen/settings.json` 的顶层与嵌套槽位都是 agent-hud 的命令，并带有无关设置 `"theme": "dark"`
- **WHEN** 执行 `Inspect` 再执行 `unwire --host qwen`
- **THEN** `Inspect` 报告 `Wired=true`；`unwire` 成功且无恢复、无跳过原因，文件不再含 `agent-hud` 或 `statusLine`，而 `"theme": "dark"` 保留

### Requirement: 宿主检测仅凭宿主自有程序名

命令型宿主的 `Detected` SHALL 只由三类证据置为 `true`：设置文件存在、设置文件的父目录存在、或 `PATH` 上存在宿主自有的可执行程序名（`grok` 为 `grok`，`cursor` 为 `cursor-agent`，其余为各自的 `kimi` / `qwen` / `copilot`）。泛称 `agent` 与 `agent-host` SHALL NOT 作为任何宿主的检测证据，无论它是独立程序还是指向 `cursor-agent` 的符号链接。`setup` 向导 SHALL 只预选 `Detected=true` 且未绑定、非 `ForeignOwner` 的宿主，并在用户接受默认选择时只为已检测的宿主写设置文件。

#### Scenario: 泛称 agent / agent-host 不使宿主被检测或被预选

- **GIVEN** 隔离的 `HOME` 下没有任何宿主设置文件，`PATH` 目录里只有 `cursor-agent` 以及一个指向它、名为 `agent` 的符号链接（另一组用例里只有 `agent`、只有 `agent-host`、或两者都有）
- **WHEN** 对 `grok` 与 `cursor` 执行 `Inspect`，并在同一环境运行真实的 `DoctorService` 与 `WireService` 驱动 `setup` 向导，读取第 5 步的默认选择后提交
- **THEN** 仅 `cursor` 被检测（凭 `cursor-agent`），`grok` 的 `Detected=false`；只有 `agent` / `agent-host` 时两个宿主都不被检测；向导默认预选恰为 `[cursor]`，提交后只 `wire` 了 `cursor`、写出 `cursor` 的设置文件，`~/.grok/config.toml` 不存在

#### Scenario: 设置文件或其目录仍算已检测

- **GIVEN** `PATH` 为空
- **WHEN** 分别在 `~/.grok` 目录存在但不含 `config.toml`、`~/.grok/config.toml` 存在、`HOME` 为空目录三种情况下对 `grok` 执行 `Inspect`
- **THEN** 前两种 `Detected=true`，第三种 `Detected=false`

### Requirement: 渲染快速路径采用最后一个 --host

`cli.Run` 为 `render` 预选单个归一化器时 SHALL 用与 `runRender` 相同的 flag 定义解析 `--host`（`newRenderFlags`），因此 `-host x`、`--host x`、`-host=x`、`--host=x`、任意 ASCII 大小写与「最后一次出现生效」都与 `flag` 包一致，解析在第一个位置参数、`--` 与第一个未知 flag 处停止。`--host` 的值不是已注册宿主时 SHALL 返回空串，使快速路径构建全部归一化器而不是猜测；没有 `--host` 时为默认的 `claude`。`render` SHALL 在任何情况下退出 `0`。

#### Scenario: 重复 --host 时预加载最后一个，与默认运行器逐字节一致

- **GIVEN** 九个已注册宿主各有一份只能被该宿主归一化器读出唯一模型名的 payload
- **WHEN** 以 `render --host <a> --host <b>`（以及 `--host=<a>`、`-host <b>`、`--host <a> --host` 等形式）分别通过 `cli.Run` 的快速路径与 `NewDefaultRunner` 渲染，并把 `--host` 换成未注册的名字执行 `render`
- **THEN** 两条路径的退出码都是 `0` 且输出逐字节相同；当 `--host` 真正生效时快速路径的输出含该宿主的模型名，而非通用的 `model:--`；`extractHostFlag("--host kimi --host qwen")` 返回 `qwen`，`extractHostFlag("--host deepseek")` 返回空串，`extractHostFlag(nil)` 返回 `claude`；未注册宿主名的 `render` 仍退出 `0`，诊断信息不泄漏到 `stdout`

### Requirement: 宽容解码的读取预算按实际读取计费

`hostjson` 的修复器 SHALL 为每一次引擎遍历按其实际读取量计费：引擎总是停在第一个无法表示的叶子且没有续读位置，每次拼接后都从字节 0 重新解码，因此第 N 个坏叶子花费第 N 次从 0 到该叶子的读取，所有引擎遍历加起来远不止一次全文读取。预算 `maxRepairWork` SHALL 在引擎循环与遍历循环的每次遍历前被检查：计费已达到预算的修复不再开始新的遍历，并返回解码器对未到达叶子的错误。在默认预算（1 GiB）下，走引擎路径的 payload（≤ 4 MiB、坏叶子数在 `maxPasses` 以内）SHALL 永远不会被预算截断——其最坏计费为 `maxPasses` 次全文读取（约 256 MiB），远小于预算；需要遍历路径的文档则可能被预算截断。

#### Scenario: 每个坏叶子一次全文级的引擎遍历，工作量随遍历数增长

- **GIVEN** 一份带填充（数十 KiB 至约 2 MiB）、坏叶子均匀分布（或全部在末尾）的文档，分别含 1 至 64 个坏叶子
- **WHEN** 以修复器修复并统计引擎遍历次数与计费工作量
- **THEN** 引擎遍历次数等于 `min(坏叶子数 + 1, maxPasses)`，每条遍历读取至多一份完整文档、所有遍历平均至少半份，总工作量不少于「遍历数 × 文档长度 / 2」且不多于「(坏叶子数 + 4) × 文档长度」（含一次干净遍历与一次普通解码的 3 倍计费）

#### Scenario: 超出预算的修复被截断并报出解码器的错误

- **GIVEN** 一份带 2000 字节填充与两个坏叶子的文档，预算被压到 2000；以及一份需要遍历路径、预算被压到 150 的文档
- **WHEN** 调用 `hostjson.Unmarshal`
- **THEN** 两次都返回错误且错误文本含「number 2.5」（第二个叶子未被修复到达），恢复默认预算后同一文档被成功修复；坏叶子数超出 `maxPasses` 的文档返回的错误点名第 `maxPasses` 个之后的叶子（被遍历次数上限截断，而非预算），且预算在每次遍历前被检查

### Requirement: Qwen Code 会话级 token 统计

`qwen` 归一化器的 `TokenStats` SHALL 以会话为口径：`context_window.total_input_tokens > 0` 时采用 `total_input_tokens` / `total_output_tokens` 作为输入与输出；否则对 `metrics.models` 中每个模型的 `tokens.prompt` / `completion` / `cached` 求和（负数钳为 0），SHOULD NOT 只取某一个模型，也 SHOULD NOT 信任与分项不一致的每模型 `total`。缓存命中率 SHALL 以与输入相同的人口为分母：会话计数器被采用时分母是会话输入，否则是求和后的模型输入，`CacheRead` 不超过分母；只有输出计数而无输入时不计算比率。

#### Scenario: 会话计数器优先，缺失时对所有模型求和

- **GIVEN** Qwen payload 的 `metrics.models` 含 modelA（prompt 11000 / completion 1000 / total 12000）与 modelB（prompt 7000 / completion 4000 / total 11000）；变体一额外带 `context_window.total_input_tokens=15000`、`total_output_tokens=3000`，变体二不含会话计数器，变体三两个模型 `total` 相等而分项不同
- **WHEN** 分别调用 `Normalize`
- **THEN** 变体一 `Tokens` 为 input 15000 / output 3000 / total 18000；变体二为 18000 / 5000 / 23000（两模型之和，而非较大的 modelA）；变体三为 12000 / 6000 / 18000；以 200 次随机 map 迭代顺序运行三模型 payload，每次都得到 18000 / 9000 / 27000、cache 4500

#### Scenario: 缓存命中率以与输入相同的人口为分母

- **GIVEN** `metrics.models` 含 big（prompt 30000 / cached 30000）与 tiny（prompt 10000 / cached 0）；变体一带 `total_input_tokens=40000`、`total_output_tokens=5000`，变体二不带会话计数器
- **WHEN** 分别调用 `Normalize`
- **THEN** 两种变体 `Tokens.Input` 都是 40000，`CacheRead` 为 30000，`CacheRatio.UsedPct` 为 75（30000 / 40000），分母是 40000 而非 big 单模型的 30000，`CacheHot=true`；恰好 50% 时 `CacheHot` 仍为 `true`

### Requirement: Grok Build 非空输出契约

`grok` 归一化器 SHALL 实现 `port.NonEmptyOutputReporter` 并返回 `true`；`RenderService` 在该宿主的常规发射结果为空时 SHALL 以有效配置的一份副本重新构建一行「模型 + 上下文」，副本 SHALL 置 `HostOverrides=nil` 并把 `Layout` 缩减为仅含该回退行（保留 `HorizontalPadding`），其余外观（主题、指标、语言、阈值、费用）来自有效配置；回退行仍为空时 SHALL 输出单个空格加换行（有配置错误提示时输出提示）。该回退 SHALL NOT 被用户的 `hostOverrides.grok.layout.rows`、`layout.narrow.rows` 或 `layout.narrow.hideSegments` 再次清空，也 SHALL NOT 改动调用方的配置；其他宿主在空排版下 SHALL 保持输出零字节。

#### Scenario: 回退行在宿主覆写与窄屏规则下仍然可见

- **GIVEN** `grok` 的 payload 带模型名「Grok 4」与 10% 的上下文比例，配置的唯一一行是 `[git]` 且没有 git 状态；分别以下列方式让排版塌缩：全局 `layout.rows`（宽 80 与 120）、`hostOverrides.grok.layout.rows`（宽 80 与 120）、`layout.narrow.rows`（宽 80）、`layout.narrow.hideSegments = ["model", "context"]`（宽 80）、`hostOverrides.grok.layout.rows` 加 `layout.narrow.hideSegments`（宽 80）
- **WHEN** 调用 `RenderService.Render`
- **THEN** 每一种情况输出都是单行、含「Grok 4」与「10%」，而不是单个空格；窄屏下上下文柱是 5 格而非 10 格，证明回退沿用有效宽度；`layout.narrow.rows` 在宽 120 下不触发窄屏，模型经普通行显示

#### Scenario: 回退保留有效配置的外观且不改动原配置，其他宿主保持空输出

- **GIVEN** 有效配置的 `hostOverrides.grok` 带来 `theme.icons="ascii"`、`metrics.modules.context.barStyle="none"`、`HUDLocale="ja"` 与 `HorizontalPadding=3`，其 `layout.rows` 只有 `[git]`
- **WHEN** 调用 `RenderService.Render`，并对 `claude` 以同样塌缩的排版调用 `Render`
- **THEN** `grok` 的回退输出含模型名，不含 `█` / `░` / `#` 柱字符也不含 `│`；调用后原配置的 `hostOverrides` 仍含 `grok`、`layout.narrow.rows` 与 `hideSegments` 长度不变；`claude` 输出零字节且只发射一次（没有回退）；发射器连模型行都拒绝时 `grok` 得到恰好 `" \n"`
