<p align="right">
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <strong>繁體中文</strong> · <a href="./README.ja.md">日本語</a> · <a href="./README.ko.md">한국어</a>
</p>

<p align="center">
  <img src="./assets/readme/zh-TW/hero.svg" width="100%" alt="agent-hud — 一套引擎統一驅動 Claude Code、Antigravity CLI、Pi 與 Codex CLI 的模組化終端狀態列與 TUI 設定工作室。">
</p>

**`agent-hud`** 為你常用的終端 AI 程式設計助手提供統一、極速、高度可自訂的模組化 HUD 狀態列——採用**單檔零外部相依靜態 Go 執行檔**（約 `7.4 MB`，`CGO_ENABLED=0`，涵蓋 6 大平台），**全程零網路請求**、**零額外重新整理 Token 消耗**。

不必再為 **Claude Code**、**Antigravity CLI (`agy`)**、**Pi** 與 **Codex CLI** 分別維護四套狀態列腳本：透過互動式全螢幕 TUI（`agent-hud config`）或保留註解的 JSONC（`~/.config/agent-hud/config.jsonc`）設定一次，即可在所有宿主獲得一致的分層版面、正交進度條、跨端配額／費用共享與五語介面。

---

<p align="center">
  <img src="./assets/readme/zh-TW/section-01.svg" width="100%" alt="01 — 實際啟動效果展示（full 預設），涵蓋 4 大 Agent 實機截圖、Config Studio 與詳情檢視器。">
</p>

以下皆為本機 iTerm2 實機啟動 **`full`** 預設版面的真實截圖，涵蓋目前支援的全部 4 個 Agent CLI 及互動式 TUI 工具。

### Claude Code

<p align="center">
  <img src="./assets/readme/screenshots/zh-TW/claude-full.png" width="100%" alt="Claude Code 實機啟動 agent-hud full 預設效果，顯示模型、上下文進度條、可點擊專案連結、Git 狀態、耗時與會話／當日費用。">
</p>

透過短行程 ANSI 管線（`stdin -> stdout`）即時呈現模型、上下文進度條與精確分數、可點擊專案目錄連結、唯讀無鎖 Git 狀態，以及靠右對齊的耗時與本機離線日費用帳本。

### Antigravity CLI (`agy`)

<p align="center">
  <img src="./assets/readme/screenshots/zh-TW/agy-full.png" width="100%" alt="Antigravity CLI 實機啟動 agent-hud full 預設效果，顯示模式、模型、上下文進度條，以及依系列分組顯示的 Gemini 5h/7d 與 3P 5h/7d 配額。">
</p>

自動正規化 Agy 的剩餘比例（`remaining_fraction`）配額語意，將 **`Gemini 5h / 7d`** 與 **`3P 5h / 7d`** 各自成組並列呈現，附帶精確重置倒數，並自動去除模型名稱中的重複思考等級後綴。

### Pi Coding Agent

<p align="center">
  <img src="./assets/readme/screenshots/zh-TW/pi-full.png" width="100%" alt="Pi Coding Agent 實機啟動 agent-hud full 預設效果，透過零相依 TS 薄橋接與隨會話啟停的本機伴生 Socket Daemon 渲染。">
</p>

零外部相依的輕量 TypeScript 擴充套件透過本機伴生 Socket Daemon 非同步通訊（隨 Pi 會話自動啟動、關窗閒置即自動退出，無常駐殘留），並對每行輸出嚴格裁切列寬。

### Codex CLI (`v0.174+`)

<p align="center">
  <img src="./assets/readme/screenshots/zh-TW/codex-full.png" width="100%" alt="Codex CLI v0.174+ 實機啟動 agent-hud full 預設效果，以原生 MCP UiTree 多行狀態列呈現且零重新整理 Token。">
</p>

內建 `agent-hud mcp` stdio 服務，依 Codex 版本自動門控輸出多行原生 **`UiTree` JSON**（透過 `resources/read` 繞開大型語言模型，零重新整理 Token），自動適配終端語意配色與清晰間距。

### 全螢幕 TUI 設定工作室（`agent-hud config`）與會話詳情檢視器（`agent-hud -p`）

<details open>
<summary><strong>Config Studio — 頂部雙寬度即時預覽（Wide 120 + Narrow 80）與五語即時切換</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/zh-TW/studio-tui.png" width="100%" alt="agent-hud Config Studio 全螢幕 TUI 截圖，展示 Wide 120 與 Narrow 80 雙寬度即時預覽、7 分區設定、五種語言切換與底部固定快捷鍵列。">
</p>
</details>

<details>
<summary><strong>Session Inspector（<code>agent-hud -p</code>）— 跨宿主會話切換、去重配額快照與系統記憶體</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/zh-TW/inspect-popup.png" width="100%" alt="agent-hud Session Inspector 詳情檢視彈窗截圖，顯示 4 個宿主會話切換、去重後的 provider 與 Agy 配額快照、費用帳本與可讀 GB 系統記憶體。">
</p>
</details>

---

<p align="center">
  <img src="./assets/readme/zh-TW/section-02.svg" width="100%" alt="02 — 各 Agent 安裝方式，優先原生外掛安裝並提供獨立執行檔備援。">
</p>

全部宿主皆可透過**各自原生外掛／套件管道**（如有）安裝，亦可透過獨立靜態執行檔安全綁定。除 Claude Code、Agy、Pi、Codex 外，同一二進位現在同時支援 **Kimi Code、Qwen Code、Cursor CLI、Grok Build 與 GitHub Copilot CLI**。`agent-hud` **絕不靜默覆寫**既有第三方 `statusLine`／`status_line_provider` 設定——替換前強制確認並自動備份，`unwire` 時可無損還原。

### 1. Claude Code

```sh
# 方式 A：透過 Claude Code 原生外掛市場安裝（推薦）
/plugin install agent-hud --marketplace FlameMida/agent-hud

# 方式 B：獨立安裝執行檔並安全綁定
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host claude
```

> 若 `~/.claude/settings.json` 已存在第三方 `statusLine`，`wire` 預設回傳退出碼 `3` 以保護原設定；加上 `--replace`（或執行 `agent-hud setup`）可在自動備份後安全切換。

### 2. Antigravity CLI (`agy`)

```sh
# 方式 A：透過 Agy 原生外掛安裝（推薦）
agy plugin install https://github.com/FlameMida/agent-hud

# 方式 B：獨立安裝執行檔並安全綁定
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host agy
```

### 3. Pi Coding Agent

```sh
# 方式 A：透過 Pi 原生套件安裝（推薦）
pi install npm:agent-hud
# 或直接自 GitHub 儲存庫安裝：
pi install git:github.com/FlameMida/agent-hud

# 方式 B：將本機目錄安全綁定至 ~/.pi/agent/settings.json
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host pi --package-dir "$(pwd)"
```

### 4. Codex CLI (`v0.174+`)

```sh
# 方式 A：透過 Codex 原生外掛市場安裝（推薦）
codex plugin marketplace add https://github.com/FlameMida/agent-hud
codex plugin add agent-hud@agent-hud

# 方式 B：獨立安裝執行檔並安全寫入 ~/.codex/config.toml
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host codex
```

> `wire --host codex` 在讀寫 `~/.codex/config.toml` 前後均執行 TOML 語法驗證，自動啟用 `features.tui_extensions_statusline` 與 `[mcp_servers.agent-hud]`，並完整保留原檔註解與格式。

### 5. Kimi Code（`kimi`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host kimi
```

> `wire --host kimi` 會向 `~/.kimi-code/tui.toml`（或 `$KIMI_CODE_HOME/tui.toml`）寫入 `[status_line] command = "<二進位路徑> render --host kimi"`，使用與 Codex 相同的註解保留式 TOML 編輯器，且不會觸碰 `items` 等同資料表內的其他鍵。
>
> Kimi Code **只渲染狀態命令輸出的第一行**，因此多行預設（`full`、`compact`）在 Kimi 中只顯示首行。建議使用 `minimal`/`zen`，或為 Kimi 單獨覆寫（`agent-hud config set hostOverrides.kimi.preset=minimal`）以保持單行版面。

### 6. Qwen Code（`qwen`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host qwen
```

> `wire --host qwen` 會在 `~/.qwen/settings.json`（或 `$QWEN_HOME/settings.json`）中設定 `ui.statusLine`，並帶上 `respectUserColors: true`，避免 HUD 的 ANSI 配色被壓暗——這是經典版 Qwen Code CLI（0.x）讀取的鍵。下一代 CLI（`@qwen-code/cli` 1.0）改為讀取頂層的 `statusLine`：設定檔中已有頂層 `statusLine` 時就在該位置管理；兩者兼有的檔案會被拒絕並給出說明，而不是去猜。

### 7. Cursor CLI（`cursor`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host cursor
```

> `wire --host cursor` 會在 `$XDG_CONFIG_HOME/cursor/cli-config.json`（回退到 `~/.cursor/cli-config.json`，亦支援 `$CURSOR_CONFIG_DIR`）中設定 `statusLine`。Cursor 啟動命令時不經過 shell，因此 `wire` 會寫入二進位的絕對路徑；payload 中若帶 `render_width_chars`，HUD 會優先採用它作為寬度預算。

### 8. Grok Build（`grok`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host grok
```

> `wire --host grok` 會在 `~/.grok/config.toml`（或 `$GROK_HOME/config.toml`）中設定 `[ui.status_line] type = "command"` 與 `command = "<二進位路徑> render --host grok"`。Grok 在命令無輸出時會直接移除狀態列，因此 `render --host grok` 即便面對空或非法的 payload 也始終至少輸出一行。

### 9. GitHub Copilot CLI（`copilot`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host copilot
```

> `wire --host copilot` 會在 `~/.copilot/settings.json`（或 `$COPILOT_HOME/settings.json`）中設定 `statusLine`。該檔案允許註解與尾隨逗號（JSONC），`wire`/`unwire` 會無損編輯並保留所有不屬於 agent-hud 自身鍵的註解。

這五個宿主與內建宿主享有同樣的保護：若已存在第三方 `statusLine`/`status_line` 命令，`wire` 會以退出碼 `3` 拒絕；`--replace` 會按位元組備份原文檔，`unwire` 則原樣恢復。

### 首次引導設定與診斷

以下指令直接在**終端機 Shell** 中執行（無需加 `/`）：

```sh
# 啟動 5 步互動式引導精靈（自動偵測已安裝宿主並安全綁定）
agent-hud setup

# 隨時開啟全螢幕 Config Studio 調整版面、配色與模組
agent-hud config

# 檢查宿主偵測狀態、綁定健康度與執行檔路徑
agent-hud doctor

# 一鍵安全解除綁定並還原先前備份的第三方狀態列
agent-hud unwire --host <claude|agy|pi|codex|kimi|qwen|cursor|grok|copilot>
```

> **想直接在 Agent 對話框內設定？** 所有宿主統一提供斜線指令 **`/agent-hud`**（例如 `/agent-hud`、`/agent-hud setup`、`/agent-hud preview 80`，或直接以自然語言調整預設／進度條／語系）；在 **Pi** 中另支援 `/agent-hud footer|below|above|off|status|reload` 即時切換槽位或開關。

---

<p align="center">
  <img src="./assets/readme/zh-TW/section-03.svg" width="100%" alt="03 — agent-hud 核心功能與六邊形架構設計。">
</p>

<p align="center">
  <img src="./assets/readme/zh-TW/architecture.svg" width="100%" alt="agent-hud 六邊形架構圖：各 Agent CLI 宿主透過 3 種傳輸模式接入共享 Go 渲染核心，輸出至 ANSI／UiTree 並共用互動式 TUI 與無損 JSONC 儲存。">
</p>

### 核心功能一覽

| 能力面向 | 說明 |
| :--- | :--- |
| **多端統一正規化核心** | 統一處理各宿主相反的配額語意（已用百分比 vs 剩餘比例）、寬度預算與三種傳輸機制（ANSI 子行程、伴生 Socket Daemon、MCP `UiTree`）；`render` 即使遇到異常輸入或逾時也始終優雅降級並回傳 `0`。 |
| **18 個可插拔模組與 4 種預設** | 內建 `status`、`model`、`context`、`project`、`git`、`duration`、`cost`、`quota`、`cache`、`tokens`、`speed`、`tools`、`agents`、`tasks`、`mcp`、`environment`、`session`、`memory` 與全域 `customSegments`；提供 `full`（3 行）、`compact`（2 行）、`minimal`（1 行）、`zen` 預設，支援 `<100` 欄窄螢幕自動精簡與空行折疊。 |
| **數值與進度條正交組合** | 所有比例型模組（`context`、`quota`、`cache`、`memory`）皆支援 `valueFormat`（`percent` · `fraction` 如 `100k/1M` · `both` · `none`）× `barStyle`（`bar` `█░` · `blocks` `▰▱` · `squares` `■` · `none`）自由搭配，可設全域預設或單模組覆寫。 |
| **完整互動式 TUI 工具組** | `agent-hud setup`（5 步 Huh v2 引導精靈）、`agent-hud config`（Bubble Tea v2 設定工作室，支援 Wide 120 + Narrow 80 + 全部宿主 + UiTree 即時預覽與 `[a]` 負載動畫）、`agent-hud -p`（單鍵關閉的會話詳情檢視器，支援 1 秒輪詢與 `--json`／`--plain` 輸出）。 |
| **無損 JSONC 與安全防護** | 以 `hujson` CST 保留註解無損回寫，搭配獨佔檔案鎖與 SHA-256 樂觀鎖衝突偵測、寫入前自動建立 `.undo.jsonc` 復原點、提供 JSON Schema（`schemas/config.schema.json`），並嚴禁專案級 `.agent-hud.jsonc` 定義或覆寫可執行的 `customSegments`。 |
| **五語內建與東亞寬字元對齊** | 內嵌 `en`、`zh-CN`、`zh-TW`、`ja`、`ko` 完整詞條；介面語言 `locale` 與狀態列短標籤 `hudLocale` 獨立可配；支援 `~/.config/agent-hud/locales/*.json` 外部擴充，並以 `rivo/uniseg` 精準計算 CJK 與 Emoji 欄寬。 |
| **零相依靜態高效能** | 純靜態 Go 1.27（`CGO_ENABLED=0`，6 平台約 7.1–7.9 MB），熱點路徑採用 `encoding/json/v2` + `jsontext` 串流解碼與強型別 `UiTree` 編碼、增量位元組偏移 JSONL 游標與唯讀無鎖 Git 探針，零執行期相依、零網路外聯。 |

### 內建預設版面對照

<p align="center">
  <img src="./assets/readme/zh-TW/presets.svg" width="100%" alt="agent-hud 四套內建預設（full 3 列、compact 2 列、minimal 1 列、zen 1 列）模組列號對照表與窄螢幕自動隱藏說明。">
</p>

### 常用 CLI 指令速查

| 指令 | 用途 |
| :--- | :--- |
| `agent-hud setup` | 5 步互動式引導精靈（即時預覽＋安全宿主綁定） |
| `agent-hud config [--project] [--wizard]` | 全螢幕 Config Studio（亦支援 `get`／`set`／`unset`／`undo`／`reset`／`schema`） |
| `agent-hud inspect` / `agent-hud -p` | 檢視未裁切的完整會話詳情彈窗（支援 `--sessions`、`--json`、`--plain`） |
| `agent-hud preview [--host <h>] [--width <n>]` | 離線預覽任意宿主、寬度、預設、語言或 `--format uitree` |
| `agent-hud wire / unwire --host <h>` | 交易式宿主綁定與解除綁定（自動備份與還原） |
| `agent-hud doctor [--host all] [--json]` | 診斷宿主偵測、綁定健康度、執行檔路徑與設定有效性 |
| `agent-hud render --host <h>` | 由 Claude Code／Agy 呼叫的熱路徑狀態列渲染器 |
| `agent-hud daemon` / `agent-hud mcp` | Pi 伴生 Socket 守護行程與 Codex stdio MCP `UiTree` 服務 |

---

<p align="center">
  <img src="./assets/readme/zh-TW/section-04.svg" width="100%" alt="04 — 鳴謝與參考專案。">
</p>

`agent-hud` 的設計與實作深深受到以下優秀開源狀態列專案與 Go 生態函式庫的啟發，特此致謝：

- **[jarrodwatts/claude-hud](https://github.com/jarrodwatts/claude-hud)** — 核心設計範本，啟發了三行分層全景式排版、增量會話日誌解析與離線日費用帳本機制。
- **[linbo0518/antigravity-hud](https://github.com/linbo0518/antigravity-hud)** 與 **[ifelseboyxx/agy-hud](https://github.com/ifelseboyxx/agy-hud)** — 為 Antigravity CLI (`agy`) 的剩餘比例配額語意（`remaining_fraction`）、重置倒數與多配額桶呈現提供重要參考。
- **Pi 與 Codex 狀態列生態** — 參考 `pi-shannon-statusline`、`@earendil-works/pi-coding-agent`／`@mariozechner/pi-coding-agent` 擴充規範，以及 OpenAI Codex CLI 原生 MCP `UiTree` 狀態列協定。
- **核心 Go 與 TUI 函式庫** — 感謝 [Charm Bracelet（`bubbletea`、`lipgloss`、`bubbles`、`huh` v2）](https://charm.sh/)、[tailscale/hujson](https://github.com/tailscale/hujson)、[BurntSushi/toml](https://github.com/BurntSushi/toml)、[rivo/uniseg](https://github.com/rivo/uniseg) 與 [Microsoft/go-winio](https://github.com/Microsoft/go-winio)。

---

<p align="center">
  <img src="./assets/readme/zh-TW/section-05.svg" width="100%" alt="05 — 貢獻與回饋指南。">
</p>

歡迎提交錯誤回報、功能建議、翻譯潤飾以及新的 Agent CLI 宿主適配器！

### 問題回報與建議

- **Bug 回報**：請在 GitHub Issue 中提供作業系統、終端機、Agent CLI 版本，以及去敏後的 `agent-hud doctor --json` 輸出。
- **新功能／新宿主**：請說明目標 Agent CLI 的狀態列整合方式（子行程管線／擴充 IPC／MCP）並附上範例輸入格式，便於設計乾淨的 `HostNormalizer`。

### 本機開發與 Pull Request

本機開發需 **Go 1.27+**，所有測試、架構邊界檢查與跨平台建置皆於 `CGO_ENABLED=0` 下執行：

```sh
# 1. 執行完整競態測試（含 AST 六邊形架構邊界守門測試）
CGO_ENABLED=0 go test -race ./...

# 2. 執行靜態分析
CGO_ENABLED=0 go vet ./...

# 3. 驗證 6 平台純靜態發行包建置（darwin/linux/windows × arm64/amd64）
make build-all

# 4. 執行核心 JSON／UiTree 熱點微基準測試
CGO_ENABLED=0 go test -cpu=1 -run=^$ -bench=. -benchmem -count=5 \
  ./internal/adapter/outbound/collector/transcript \
  ./internal/adapter/outbound/emitter/uitree
```

**架構開發準則**：
- 嚴守單向六邊形相依（`cmd -> adapter -> app -> port -> domain`）：`domain`、`port`、`app` 不可反向匯入 `adapter` 或 `charm.land/*`（由 `TestASTArchitectureBoundaries` 自動把關）。
- `internal/` 內禁止套件層級 `init()`，所有相依透過建構函式明確注入。
- `render` 熱路徑維持零網路請求與強容錯（異常輸入或逾時須優雅降級並回傳 `0`）。
- 新增語系：可於 `internal/adapter/outbound/i18n/locales/` 新增 JSON 詞條，或先於 `~/.config/agent-hud/locales/<tag>.json` 測試。

---

<p align="center">
  本專案以 <a href="./LICENSE"><strong>GNU General Public License v3.0 (GPLv3)</strong></a> 授權開源。
</p>
