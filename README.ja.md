<p align="right">
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <a href="./README.zh-TW.md">繁體中文</a> · <strong>日本語</strong> · <a href="./README.ko.md">한국어</a>
</p>

<p align="center">
  <img src="./assets/readme/ja/hero.svg" width="100%" alt="agent-hud — Claude Code・Antigravity CLI・Pi・Codex CLI を一つの設定で統合するモジュール式 HUD と TUI スタジオ。">
</p>

**`agent-hud`** は、複数のターミナル向け AI コーディングエージェントに共通の高速・モジュール式 HUD ステータスラインを提供する **単一ゼロ依存・静的 Go バイナリ**（約 `7.4 MB`、`CGO_ENABLED=0`、6 プラットフォーム対応）です。**ネットワーク通信ゼロ**・**追加 LLM トークン消費ゼロ** で動作します。

**Claude Code**・**Antigravity CLI (`agy`)**・**Pi**・**Codex CLI** ごとに別々のスクリプトを管理する必要はもうありません。対話型 TUI（`agent-hud config`）またはコメントを保持する JSONC（`~/.config/agent-hud/config.jsonc`）で一度設定するだけで、統一レイアウト・直交メトリクスバー・ホスト横断のクォータ／コスト共有・5 言語 UI をすべての環境で利用できます。

---

<p align="center">
  <img src="./assets/readme/ja/section-01.svg" width="100%" alt="01 — 実機起動ショーケース（full プリセット）：全 4 エージェント実機画面・Config Studio・セッションインスペクタ。">
</p>

以下はすべて iTerm2 上でデフォルトの **`full`** プリセットを実機起動したスクリーンショットです。対応する全 4 エージェントと TUI ツールを収録しています。

### Claude Code

<p align="center">
  <img src="./assets/readme/screenshots/ja/claude-full.png" width="100%" alt="Claude Code で agent-hud full プリセットを起動した実機画面。モデル名、コンテキストバー、プロジェクトリンク、Git 状態、経過時間、セッション／本日コストを表示。">
</p>

サブプロセス ANSI パイプライン（`stdin -> stdout`）により、モデル名・コンテキストバー＋トークン比率・クリック可能なプロジェクトリンク・読み取り専用ロックレス Git 状態・右揃えの経過時間とオフライン日次コスト台帳を表示します。

### Antigravity CLI (`agy`)

<p align="center">
  <img src="./assets/readme/screenshots/ja/agy-full.png" width="100%" alt="Antigravity CLI で agent-hud full プリセットを起動した実機画面。Gemini 5h/7d と 3P 5h/7d のクォータを系統別にペア表示。">
</p>

Agy の残量比率（`remaining_fraction`）クォータを自動正規化し、**`Gemini 5h / 7d`** と **`3P 5h / 7d`** を系統ごとのペアで見やすくグループ表示。リセットまでのカウントダウン表示と重複 effort 表記の抑制にも対応します。

### Pi Coding Agent

<p align="center">
  <img src="./assets/readme/screenshots/ja/pi-full.png" width="100%" alt="Pi Coding Agent で agent-hud full プリセットを起動した実機画面。ゼロ依存 TypeScript ブリッジとセッション連動ソケットデーモンで描画。">
</p>

ゼロ依存の薄い TypeScript 拡張からローカルの伴走ソケットデーモンへ非同期通信（Pi セッションに合わせて自動起動し、終了後はアイドルタイムアウトで自動停止）。厳格な列幅トリミングで折り返し崩れを防ぎます。

### Codex CLI (`v0.174+`)

<p align="center">
  <img src="./assets/readme/screenshots/ja/codex-full.png" width="100%" alt="Codex CLI v0.174+ で agent-hud full プリセットを起動した実機画面。ネイティブ MCP UiTree によるマルチライン表示。">
</p>

内蔵の `agent-hud mcp` stdio サーバーが Codex バージョンに応じたマルチライン **`UiTree` JSON** を配信（`resources/read` により LLM を経由せずリフレッシュ時トークン消費ゼロ）。ネイティブテーマ色と快適な余白（`gap: 1`）で描画します。

### Config Studio（`agent-hud config`）＆ セッションインスペクタ（`agent-hud -p`）

<details open>
<summary><strong>Config Studio — ワイド 120 ＆ ナロー 80 同時ライブプレビュー・5 言語リアルタイム切替</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/ja/studio-tui.png" width="100%" alt="agent-hud Config Studio の全画面 TUI。Wide 120 と Narrow 80 の同時プレビュー、7 セクション設定、5 言語切替、下部固定ショートカットバーを表示。">
</p>
</details>

<details>
<summary><strong>Session Inspector（<code>agent-hud -p</code>）— 全ホスト横断セッション切替・重複排除クォータ・メモリ表示</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/ja/inspect-popup.png" width="100%" alt="agent-hud Session Inspector ポップアップ画面。4 ホストのセッション切替、重複排除されたクォータスナップショット、コスト台帳、GB 表記のメモリ使用量を表示。">
</p>
</details>

---

<p align="center">
  <img src="./assets/readme/ja/section-02.svg" width="100%" alt="02 — 各 Agent へのインストール方法（ネイティブプラグイン優先・スタンドアロン導入対応）。">
</p>

すべての対応エージェントは**各ネイティブのプラグイン／パッケージ機能**（存在する場合）から導入でき、スタンドアロン Go バイナリによる安全な組み込み（`wire`）も備えています。Claude Code・Agy・Pi・Codex に加え、同じバイナリで **Kimi Code・Qwen Code・Cursor CLI・Grok Build・GitHub Copilot CLI** も利用できます。既存のサードパーティ `statusLine` / `status_line_provider` を**無断上書きすることは決してなく**、置換前に自動バックアップを作成し `unwire` で無損失に復元できます。

### 1. Claude Code

```sh
# 方法 A：Claude Code ネイティブプラグイン（推奨）
/plugin install agent-hud --marketplace FlameMida/agent-hud

# 方法 B：スタンドアロン導入＋安全ワイヤリング
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host claude
```

> `~/.claude/settings.json` に既存のサードパーティ `statusLine` がある場合、`wire` は保護のため終了コード `3` で停止します。バックアップして切り替えるには `--replace`（または `agent-hud setup`）を使用してください。

### 2. Antigravity CLI (`agy`)

```sh
# 方法 A：Agy ネイティブプラグイン（推奨）
agy plugin install https://github.com/FlameMida/agent-hud

# 方法 B：スタンドアロン導入＋安全ワイヤリング
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host agy
```

### 3. Pi Coding Agent

```sh
# 方法 A：Pi ネイティブパッケージ（推奨）
pi install npm:agent-hud
# GitHub リポジトリから直接インストールする場合：
pi install git:github.com/FlameMida/agent-hud

# 方法 B：ローカルチェックアウトを ~/.pi/agent/settings.json に安全登録
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host pi --package-dir "$(pwd)"
```

### 4. Codex CLI (`v0.174+`)

```sh
# 方法 A：Codex ネイティブプラグインマーケットプレイス（推奨）
codex plugin marketplace add https://github.com/FlameMida/agent-hud
codex plugin add agent-hud@agent-hud

# 方法 B：スタンドアロン導入＋ ~/.codex/config.toml への安全登録
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host codex
```

> `wire --host codex` は `~/.codex/config.toml` の読み書き前後で TOML 構文を検証し、`features.tui_extensions_statusline` と `[mcp_servers.agent-hud]` をコメントや書式を保ったまま構成します。

### 5. Kimi Code（`kimi`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host kimi
```

> `wire --host kimi` は `~/.kimi-code/tui.toml`（または `$KIMI_CODE_HOME/tui.toml`）に `[status_line] command = "<バイナリパス> render --host kimi"` を書き込みます。Codex と同じコメント保持型 TOML エディタを使い、`items` など同じテーブル内の他のキーには触れません。
>
> Kimi Code はステータスコマンド出力の **先頭行のみ** を描画するため、複数行プリセット（`full`・`compact`）では 1 行目だけが表示されます。`minimal`/`zen` を使うか、Kimi 専用の上書き（`agent-hud config set hostOverrides.kimi.preset=minimal`）で単一レイアウトにしてください。

### 6. Qwen Code（`qwen`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host qwen
```

> `wire --host qwen` は `~/.qwen/settings.json`（または `$QWEN_HOME/settings.json`）に `ui.statusLine` を設定し、HUD の ANSI 色が薄くなりすぎないよう `respectUserColors: true` を付与します。これはクラシック版 Qwen Code CLI（0.x）が読むキーです。次世代 CLI（`@qwen-code/cli` 1.0）は代わりにトップレベルの `statusLine` を読みます。既にトップレベルの `statusLine` を持つ設定ファイルはそこで管理され、両方を持つファイルは推測せずに説明付きで拒否されます。

### 7. Cursor CLI（`cursor`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host cursor
```

> `wire --host cursor` は `$XDG_CONFIG_HOME/cursor/cli-config.json`（フォールバックは `~/.cursor/cli-config.json`、`$CURSOR_CONFIG_DIR` も対応）に `statusLine` を設定します。Cursor はシェルを介さずコマンドを起動するため、`wire` はバイナリの絶対パスを書き込みます。payload に `render_width_chars` があれば、HUD はそれを幅の上限として優先します。

### 8. Grok Build（`grok`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host grok
```

> `wire --host grok` は `~/.grok/config.toml`（または `$GROK_HOME/config.toml`）に `[ui.status_line] type = "command"` と `command = "<バイナリパス> render --host grok"` を設定します。Grok はコマンドが出力しないとステータス行を削除するため、`render --host grok` は空や不正な payload でも必ず 1 行以上を出力します。

### 9. GitHub Copilot CLI（`copilot`）

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host copilot
```

> `wire --host copilot` は `~/.copilot/settings.json`（または `$COPILOT_HOME/settings.json`）に `statusLine` を設定します。このファイルはコメントと末尾カンマを含められる（JSONC）ため、`wire`/`unwire` はロスレス編集を行い、agent-hud 自身のキーに属さないコメントをすべて保持します。

これら 5 つのホストも、内蔵ホストと同じ保護を備えます。サードパーティの `statusLine`/`status_line` コマンドが既に存在する場合、`wire` は終了コード `3` で拒否し、`--replace` は元のドキュメントをバイト単位でバックアップし、`unwire` はそれをそのまま復元します。

### 初回セットアップウィザードと診断

以下の TUI コマンドは**ターミナルシェル**から直接実行します（先頭の `/` は不要です）：

```sh
# 5 ステップの対話型セットアップウィザード（導入済みホストを自動検出）
agent-hud setup

# いつでも全画面 Config Studio を起動して詳細調整
agent-hud config

# ホスト検出・ワイヤリング状態・バイナリパスを診断
agent-hud doctor

# ワイヤリングを安全に解除し、以前のステータスラインバックアップを復元
agent-hud unwire --host <claude|agy|pi|codex|kimi|qwen|cursor|grok|copilot>
```

> **Agent チャット内から設定したい場合**：全ホスト共通のスラッシュコマンド **`/agent-hud`** を使用できます（例：`/agent-hud`、`/agent-hud setup`、`/agent-hud preview 80`、または自然言語でのプリセット・バー・言語変更）。**Pi** では `/agent-hud footer|below|above|off|status|reload` で表示位置を即時切替できます。

---

<p align="center">
  <img src="./assets/readme/ja/section-03.svg" width="100%" alt="03 — 主な機能とヘキサゴナルアーキテクチャ。">
</p>

<p align="center">
  <img src="./assets/readme/ja/architecture.svg" width="100%" alt="各 Agent CLI ホストが共通の Go レンダリングコア（Normalizers・Lazy Collectors・LayoutIR・ANSI/UiTree Emitters）および TUI・JSONC ストレージと連携するヘキサゴナルアーキテクチャ図。">
</p>

### 主な機能

| カテゴリ | 内容 |
| :--- | :--- |
| **マルチホスト統合エンジン** | 相反するクォータ仕様（使用率 vs 残量率）、端末幅予算、3 種類の通信方式（ANSI サブプロセス・伴走ソケットデーモン・MCP `UiTree`）を統一正規化。`render` は不正入力やタイムアウト時でも終了コード `0` で安全にフォールバックします。 |
| **18 モジュール ＆ 4 プリセット** | `status`・`model`、`context`、`project`、`git`、`duration`、`cost`、`quota`、`cache`、`tokens`、`speed`、`tools`、`agents`、`tasks`、`mcp`、`environment`、`session`、`memory`＋グローバル `customSegments`。`full`（3 行）・`compact`（2 行）・`minimal`（1 行）・`zen` の各プリセットと `<100` 桁ナロー画面の自動縮退・空行折りたたみに対応。 |
| **直交メトリクス表示** | `valueFormat`（`percent`・`fraction` 例 `100k/1M`・`both`・`none`）× `barStyle`（`bar` `█░`・`blocks` `▰▱`・`squares` `■`・`none`）を全体またはモジュール別（`context`・`quota`・`cache`・`memory`）に独立指定可能。 |
| **対話型 TUI ツール群** | `agent-hud setup`（5 ステップ Huh v2 ウィザード）、`agent-hud config`（Bubble Tea v2 Config Studio：Wide 120＋Narrow 80＋全ホスト＋UiTree ライブプレビュー＆`[a]` 負荷アニメーション）、`agent-hud -p`（ワンキー終了のセッションインスペクタ、1 秒自動更新・`--json`/`--plain` 出力対応）。 |
| **無損失 JSONC ＆ セキュリティ** | `hujson` CST によるコメント保持編集、排他ロック＋SHA-256 楽観ロック、書き込み前の `.undo.jsonc` 自動退避、JSON Schema（`schemas/config.schema.json`）対応。プロジェクト単位の `.agent-hud.jsonc` からは実行コマンドを伴う `customSegments` を厳格にブロックします。 |
| **5 言語 i18n ＆ CJK 幅計算** | `en`・`zh-CN`・`zh-TW`・`ja`・`ko` の全カタログをバイナリ内蔵。UI 言語（`locale`）と HUD 短縮ラベル（`hudLocale`）を独立設定可能で、`~/.config/agent-hud/locales/*.json` による外部上書きと `rivo/uniseg` の正確な東アジア文字幅計算に対応。 |
| **ゼロ依存・高パフォーマンス** | 純静的 Go 1.27（`CGO_ENABLED=0`、6 プラットフォーム約 7.1–7.9 MB）。`encoding/json/v2`＋`jsontext` ストリーミングによる高速 JSONL／`UiTree` 処理、バイトオフセット増分カーソル、ロックレス読み取り専用 Git プローブを備え、外部ランタイムも通信も不要です。 |

### 組み込みプリセット比較

<p align="center">
  <img src="./assets/readme/ja/presets.svg" width="100%" alt="full（3 行）・compact（2 行）・minimal（1 行）・zen（1 行）の 4 種のプリセット構成と狭い端末幅での自動非表示ルール比較図。">
</p>

### CLI リファレンス

| コマンド | 説明 |
| :--- | :--- |
| `agent-hud setup` | ライブプレビュー付き 5 ステップ対話型セットアップウィザード |
| `agent-hud config [--project] [--wizard]` | 全画面 Config Studio（`get`/`set`/`unset`/`undo`/`reset`/`schema` による非対話操作にも対応） |
| `agent-hud inspect` / `agent-hud -p` | 省略なしのセッション詳細ポップアップ（`--sessions`・`--json`・`--plain`） |
| `agent-hud preview [--host <h>] [--width <n>]` | 任意のホスト・幅・プリセット・言語・`--format uitree` のオフラインプレビュー |
| `agent-hud wire / unwire --host <h>` | 自動バックアップ・復元付きの安全なホスト統合／解除 |
| `agent-hud doctor [--host all] [--json]` | 導入済みホスト・ワイヤリング状態・バイナリ・設定の診断 |
| `agent-hud render --host <h>` | Claude Code / Agy から呼び出されるホットパス描画コマンド |
| `agent-hud daemon` / `agent-hud mcp` | Pi 用伴走ソケットデーモンおよび Codex 用 stdio MCP `UiTree` サーバー |

---

<p align="center">
  <img src="./assets/readme/ja/section-04.svg" width="100%" alt="04 — 謝辞・参考プロジェクト。">
</p>

`agent-hud` の設計と実装は、以下の素晴らしいオープンソースプロジェクトおよび Go ライブラリから多くの着想を得ています。心より感謝いたします。

- **[jarrodwatts/claude-hud](https://github.com/jarrodwatts/claude-hud)** — 3 行レイヤー型 HUD の視認性設計、増分トランスクリプト解析、オフライン日次コスト台帳の主要ベンチマーク。
- **[linbo0518/antigravity-hud](https://github.com/linbo0518/antigravity-hud)** ＆ **[ifelseboyxx/agy-hud](https://github.com/ifelseboyxx/agy-hud)** — Antigravity CLI (`agy`) のクォータ仕様（`remaining_fraction`）、リセットカウントダウン、マルチバケット表示の重要な参考元。
- **Pi・Codex ステータスラインエコシステム** — `pi-shannon-statusline`、`@earendil-works/pi-coding-agent` / `@mariozechner/pi-coding-agent` の拡張設計、および OpenAI Codex CLI のネイティブ MCP `UiTree` ステータスライン仕様を参照。
- **主要 Go・TUI ライブラリ** — [Charm Bracelet（`bubbletea`・`lipgloss`・`bubbles`・`huh` v2）](https://charm.sh/)、[tailscale/hujson](https://github.com/tailscale/hujson)、[BurntSushi/toml](https://github.com/BurntSushi/toml)、[rivo/uniseg](https://github.com/rivo/uniseg)、[Microsoft/go-winio](https://github.com/Microsoft/go-winio)。

---

<p align="center">
  <img src="./assets/readme/ja/section-05.svg" width="100%" alt="05 — コントリビュート・フィードバックガイド。">
</p>

バグ報告、機能提案、翻訳改善、新しい Agent CLI ホストアダプターの PR を歓迎します。

### フィードバック・Issue 報告

- **バグ報告**：OS・ターミナル・Agent CLI のバージョンと、機密情報を除いた `agent-hud doctor --json` の出力を添えて GitHub Issue を作成してください。
- **機能要望・新ホスト対応**：対象 Agent CLI のステータスライン連携方式（サブプロセス・拡張 IPC・MCP）とサンプル入力形式を共有いただけると、クリーンな `HostNormalizer` 設計に役立ちます。

### ローカル開発と PR チェックリスト

**Go 1.27 以上** が必要です。すべてのテスト・アーキテクチャ境界検査・6 プラットフォームビルドは `CGO_ENABLED=0` で実行します。

```sh
# 1. レース検出付き全テスト（AST ヘキサゴナル境界チェックを含む）
CGO_ENABLED=0 go test -race ./...

# 2. 静的解析
CGO_ENABLED=0 go vet ./...

# 3. 6 プラットフォーム静的リリースビルド検証（darwin/linux/windows × arm64/amd64）
make build-all

# 4. ホットパス JSON / UiTree マイクロベンチマーク
CGO_ENABLED=0 go test -cpu=1 -run=^$ -bench=. -benchmem -count=5 \
  ./internal/adapter/outbound/collector/transcript \
  ./internal/adapter/outbound/emitter/uitree
```

**アーキテクチャ規約**：
- 単方向のヘキサゴナル依存（`cmd -> adapter -> app -> port -> domain`）を厳守し、`domain` / `port` / `app` から `adapter` や `charm.land/*` をインポートしないでください（`TestASTArchitectureBoundaries` で自動検証）。
- `internal/` 内でのパッケージレベル `init()` は禁止し、コンストラクタ経由で明示的に依存注入します。
- `render` ホットパスはネットワーク通信を行わず、異常入力やタイムアウト時にも必ず終了コード `0` でフォールバックしてください。
- 新言語の追加：`internal/adapter/outbound/i18n/locales/` にカタログを追加できます（ローカルでは `~/.config/agent-hud/locales/<tag>.json` で事前検証可能）。

---

<p align="center">
  <a href="./LICENSE"><strong>GNU General Public License v3.0 (GPLv3)</strong></a> のもとで公開されています。
</p>
