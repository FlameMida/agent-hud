<p align="right">
  <a href="./README.md">English</a> · <a href="./README.zh-CN.md">简体中文</a> · <a href="./README.zh-TW.md">繁體中文</a> · <a href="./README.ja.md">日本語</a> · <strong>한국어</strong>
</p>

<p align="center">
  <img src="./assets/readme/ko/hero.svg" width="100%" alt="agent-hud — Claude Code, Antigravity CLI, Pi, Codex CLI를 하나로 통합하는 모듈형 상태줄 엔진 & TUI 스튜디오.">
</p>

**`agent-hud`** 는 여러 터미널 AI 코딩 에이전트에 일관되고 빠른 모듈형 HUD 상태줄을 제공하는 **단일 제로-의존성 정적 Go 바이너리**(`~7.4 MB`, `CGO_ENABLED=0`, 6개 플랫폼 지원)입니다. **네트워크 호출 0회**, **추가 LLM 토큰 소모 0**으로 동작합니다.

**Claude Code**, **Antigravity CLI (`agy`)**, **Pi**, **Codex CLI**마다 서로 다른 상태줄 스크립트를 관리할 필요가 없습니다. 대화형 전체 화면 TUI(`agent-hud config`) 또는 주석을 보존하는 JSONC(`~/.config/agent-hud/config.jsonc`)로 한 번만 설정하면 모든 호스트에서 동일한 계층형 레이아웃, 직교 프로그레스 바, 호스트 간 쿼터/비용 공유, 5개 언어 UI를 그대로 누릴 수 있습니다.

---

<p align="center">
  <img src="./assets/readme/ko/section-01.svg" width="100%" alt="01 — 실제 실행 화면 (full 프리셋): 지원 Agent 4종 실기기 캡처, Config Studio, 세션 인스펙터.">
</p>

아래 스크린샷은 모두 iTerm2에서 기본 **`full`** 프리셋으로 실제 실행한 지원 Agent CLI 4종과 TUI 도구 화면입니다.

### Claude Code

<p align="center">
  <img src="./assets/readme/screenshots/ko/claude-full.png" width="100%" alt="Claude Code에서 agent-hud full 프리셋을 실행한 실제 화면. 모델명, 컨텍스트 바, 프로젝트 링크, Git 상태, 경과 시간 및 세션/일일 비용을 표시.">
</p>

서브프로세스 ANSI 파이프라인(`stdin -> stdout`)으로 모델명, 컨텍스트 진행률 바 및 토큰 분수, 클릭 가능한 프로젝트 링크, 읽기 전용 락리스 Git 상태, 우측 정렬 경과 시간과 오프라인 일일 비용 원장을 표시합니다.

### Antigravity CLI (`agy`)

<p align="center">
  <img src="./assets/readme/screenshots/ko/agy-full.png" width="100%" alt="Antigravity CLI에서 agent-hud full 프리셋을 실행한 실제 화면. Gemini 5h/7d와 3P 5h/7d 쿼터를 패밀리별로 묶어 표시.">
</p>

Agy의 잔여 비율(`remaining_fraction`) 쿼터를 자동 정규화하여 **`Gemini 5h / 7d`** 와 **`3P 5h / 7d`** 를 패밀리별 쌍으로 나란히 묶어 보여 주며, 정확한 리셋 카운트다운과 중복 effort 접미사 제거를 지원합니다.

### Pi Coding Agent

<p align="center">
  <img src="./assets/readme/screenshots/ko/pi-full.png" width="100%" alt="Pi Coding Agent에서 agent-hud full 프리셋을 실행한 실제 화면. 제로-의존성 TypeScript 브리지와 세션 연동 소켓 데몬으로 렌더링.">
</p>

외부 의존성이 없는 경량 TypeScript 확장이 로컬 동반 소켓 데몬과 비동기 통신합니다(Pi 세션 시작 시 자동 기동, 창을 닫고 유휴 상태가 되면 자동 종료). 엄격한 너비 클램핑으로 터미널 줄바꿈 깨짐을 방지합니다.

### Codex CLI (`v0.174+`)

<p align="center">
  <img src="./assets/readme/screenshots/ko/codex-full.png" width="100%" alt="Codex CLI v0.174+에서 agent-hud full 프리셋을 실행한 실제 화면. 네이티브 MCP UiTree 멀티라인 상태줄을 리프레시 토큰 0으로 렌더링.">
</p>

내장 `agent-hud mcp` stdio 서버가 Codex 버전에 맞춘 멀티라인 네이티브 **`UiTree` JSON**을 제공합니다(`resources/read` 경로로 LLM을 우회하여 리프레시 토큰 소모 0). 네이티브 시맨틱 테마 색상과 쾌적한 `gap: 1` 간격으로 렌더링됩니다.

### Config Studio (`agent-hud config`) & 세션 인스펙터 (`agent-hud -p`)

<details open>
<summary><strong>Config Studio — 듀얼 폭 실시간 미리보기 (Wide 120 + Narrow 80) & 5개 언어 즉시 전환</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/ko/studio-tui.png" width="100%" alt="agent-hud Config Studio 전체 화면 TUI. Wide 120 및 Narrow 80 실시간 미리보기, 7개 섹션 설정, 5개 언어 전환, 하단 고정 단축키 표시.">
</p>
</details>

<details>
<summary><strong>Session Inspector (<code>agent-hud -p</code>) — 호스트 간 세션 전환, 중복 제거 쿼터 스냅샷 및 메모리</strong></summary>
<br>
<p align="center">
  <img src="./assets/readme/screenshots/ko/inspect-popup.png" width="100%" alt="agent-hud Session Inspector 팝업 화면. 4개 호스트 세션 전환, 중복 제거된 provider 및 Agy 쿼터 스냅샷, 비용 원장, GB 단위 시스템 메모리 표시.">
</p>
</details>

---

<p align="center">
  <img src="./assets/readme/ko/section-02.svg" width="100%" alt="02 — Agent별 설치 방법: 네이티브 플러그인 우선 및 독립 바이너리 폴백 지원.">
</p>

지원하는 모든 에이전트는 **각 네이티브 플러그인/패키지 채널**(제공되는 경우)로 설치하거나, 독립 Go 바이너리를 통해 안전하게 연동(`wire`)할 수 있습니다. Claude Code, Agy, Pi, Codex 외에도 동일한 바이너리로 **Kimi Code, Qwen Code, Cursor CLI, Grok Build, GitHub Copilot CLI**를 지원합니다. 기존 서드파티 `statusLine` / `status_line_provider` 설정을 **임의로 덮어쓰지 않으며**, 교체 전 자동 백업하고 `unwire` 시 무손실로 복원합니다.

### 1. Claude Code

```sh
# 방법 A: Claude Code 네이티브 플러그인 (권장)
/plugin install agent-hud --marketplace FlameMida/agent-hud

# 방법 B: 독립 바이너리 설치 + 안전 연동
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host claude
```

> `~/.claude/settings.json`에 기존 서드파티 `statusLine`이 존재하면 보호를 위해 종료 코드 `3`으로 중단됩니다. 자동 백업 후 교체하려면 `--replace`를 붙이거나 `agent-hud setup`을 실행하세요.

### 2. Antigravity CLI (`agy`)

```sh
# 방법 A: Agy 네이티브 플러그인 (권장)
agy plugin install https://github.com/FlameMida/agent-hud

# 방법 B: 독립 바이너리 설치 + 안전 연동
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host agy
```

### 3. Pi Coding Agent

```sh
# 방법 A: Pi 네이티브 패키지 (권장)
pi install npm:agent-hud
# 또는 GitHub 저장소에서 직접 설치:
pi install git:github.com/FlameMida/agent-hud

# 방법 B: 로컬 체크아웃을 ~/.pi/agent/settings.json에 안전 연동
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host pi --package-dir "$(pwd)"
```

### 4. Codex CLI (`v0.174+`)

```sh
# 방법 A: Codex 네이티브 플러그인 마켓플레이스 (권장)
codex plugin marketplace add https://github.com/FlameMida/agent-hud
codex plugin add agent-hud@agent-hud

# 방법 B: 독립 바이너리 설치 + ~/.codex/config.toml 안전 연동
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host codex
```

> `wire --host codex`는 `~/.codex/config.toml` 읽기/쓰기 전후로 TOML 구문을 검증하고 `features.tui_extensions_statusline` 및 `[mcp_servers.agent-hud]`를 주석과 서식을 보존한 채 구성합니다.

### 5. Kimi Code (`kimi`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host kimi
```

> `wire --host kimi`은 `~/.kimi-code/tui.toml`(또는 `$KIMI_CODE_HOME/tui.toml`)에 `[status_line] command = "<바이너리 경로> render --host kimi"`를 기록합니다. Codex와 동일한 주석 보존형 TOML 편집기를 사용하며, 같은 테이블 안의 `items` 등 다른 키는 건드리지 않습니다.
>
> Kimi Code는 상태 명령 출력의 **첫 줄만** 렌더링하므로, 다중 행 프리셋(`full`, `compact`)에서는 첫 행만 표시됩니다. `minimal`/`zen`을 사용하거나 Kimi 전용 재정의(`agent-hud config set hostOverrides.kimi.preset=minimal`)로 단일 행 레이아웃을 유지하세요.

### 6. Qwen Code (`qwen`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host qwen
```

> `wire --host qwen`은 `~/.qwen/settings.json`(또는 `$QWEN_HOME/settings.json`)에 `ui.statusLine`을 설정하고 `respectUserColors: true`를 추가해 HUD의 ANSI 색상이 흐려지지 않도록 합니다. 이는 클래식 Qwen Code CLI(0.x)가 읽는 키입니다. 차세대 CLI(`@qwen-code/cli` 1.0)는 대신 최상위 `statusLine`을 읽습니다. 이미 최상위 `statusLine`이 있는 설정 파일은 그 위치에서 관리되며, 둘 다 있는 파일은 추측하지 않고 설명과 함께 거부됩니다.

### 7. Cursor CLI (`cursor`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host cursor
```

> `wire --host cursor`는 `$XDG_CONFIG_HOME/cursor/cli-config.json`(폴백: `~/.cursor/cli-config.json`, `$CURSOR_CONFIG_DIR`도 지원)에 `statusLine`을 설정합니다. Cursor는 셸 없이 명령을 실행하므로 `wire`는 바이너리의 절대 경로를 기록하며, payload에 `render_width_chars`가 있으면 HUD는 이를 폭 예산으로 우선 사용합니다.

### 8. Grok Build (`grok`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host grok
```

> `wire --host grok`은 `~/.grok/config.toml`(또는 `$GROK_HOME/config.toml`)에 `[ui.status_line] type = "command"`와 `command = "<바이너리 경로> render --host grok"`을 설정합니다. Grok은 명령이 아무것도 출력하지 않으면 상태 줄을 제거하므로, `render --host grok`은 비어 있거나 잘못된 payload에서도 항상 한 줄 이상을 출력합니다.

### 9. GitHub Copilot CLI (`copilot`)

```sh
git clone https://github.com/FlameMida/agent-hud.git && cd agent-hud
./scripts/install.sh
agent-hud wire --host copilot
```

> `wire --host copilot`은 `~/.copilot/settings.json`(또는 `$COPILOT_HOME/settings.json`)에 `statusLine`을 설정합니다. 이 파일은 주석과 후행 쉼표를 허용(JSONC)하므로 `wire`/`unwire`는 무손실 편집을 수행하고 agent-hud 자체 키에 속하지 않은 모든 주석을 보존합니다.

이 다섯 호스트도 내장 호스트와 동일한 보호를 받습니다. 서드파티 `statusLine`/`status_line` 명령이 이미 있으면 `wire`는 종료 코드 `3`으로 거부하고, `--replace`는 원본 문서를 바이트 단위로 백업하며, `unwire`는 그대로 복원합니다.

### 최초 안내 설정 마법사 및 진단

아래 TUI 명령은 **터미널 셸**에서 직접 실행합니다(앞에 `/`를 붙이지 않습니다):

```sh
# 5단계 대화형 설정 마법사 실행 (설치된 호스트 자동 감지 및 안전 연동)
agent-hud setup

# 언제든 전체 화면 Config Studio에서 레이아웃/색상/모듈 편집
agent-hud config

# 설치된 호스트, 연동 상태, 바이너리 경로 및 설정 진단
agent-hud doctor

# 연동 해제 및 이전 서드파티 상태줄 백업 자동 복원
agent-hud unwire --host <claude|agy|pi|codex|kimi|qwen|cursor|grok|copilot>
```

> **Agent 채팅 안에서 설정하려면?** 모든 호스트에서 통합 슬래시 명령 **`/agent-hud`**를 사용할 수 있습니다(예: `/agent-hud`, `/agent-hud setup`, `/agent-hud preview 80` 또는 자연어로 프리셋·바·언어 변경). **Pi**에서는 `/agent-hud footer|below|above|off|status|reload`로 표시 슬롯도 실시간 전환할 수 있습니다.

---

<p align="center">
  <img src="./assets/readme/ko/section-03.svg" width="100%" alt="03 — agent-hud 주요 기능 및 헥사고날 아키텍처.">
</p>

<p align="center">
  <img src="./assets/readme/ko/architecture.svg" width="100%" alt="각 Agent CLI 호스트가 공용 Go 렌더링 코어(Normalizers, Lazy Collectors, LayoutIR, ANSI/UiTree Emitters)와 대화형 TUI 및 무손실 JSONC 스토리지로 연결되는 헥사고날 아키텍처 다이어그램.">
</p>

### 주요 기능 요약

| 영역 | 제공 기능 |
| :--- | :--- |
| **멀티 호스트 통합 엔진** | 호스트별 상반된 쿼터 의미(`used_percentage` vs `remaining_fraction`), 폭 예산, 3가지 전송 방식(ANSI 서브프로세스, 동반 소켓 데몬, MCP `UiTree`)을 단일 모델로 정규화합니다. `render`는 잘못된 입력이나 타임아웃 상황에서도 항상 종료 코드 `0`으로 안전하게 폴백합니다. |
| **18개 모듈 & 4종 프리셋** | `status`, `model`, `context`, `project`, `git`, `duration`, `cost`, `quota`, `cache`, `tokens`, `speed`, `tools`, `agents`, `tasks`, `mcp`, `environment`, `session`, `memory` + 전역 `customSegments`. `full`(3행), `compact`(2행), `minimal`(1행), `zen` 프리셋과 `<100`컬럼 좁은 화면 자동 축약 및 빈 행 접기를 지원합니다. |
| **직교 메트릭 표시** | 모든 비율형 모듈(`context`, `quota`, `cache`, `memory`)에서 `valueFormat`(`percent` · `100k/1M` 같은 `fraction` · `both` · `none`) × `barStyle`(`bar` `█░` · `blocks` `▰▱` · `squares` `■` · `none`)을 전역 또는 모듈별로 독립 조합할 수 있습니다. |
| **대화형 TUI 도구 모음** | `agent-hud setup`(5단계 Huh v2 마법사), `agent-hud config`(Wide 120 + Narrow 80 + 전체 호스트 + UiTree 실시간 미리보기 및 `[a]` 부하 애니메이션을 갖춘 Bubble Tea v2 Config Studio), `agent-hud -p`(단일 키 종료 세션 인스펙터, 1초 자동 갱신 및 `--json`/`--plain` 출력). |
| **무손실 JSONC & 보안** | `hujson` CST 기반 주석 보존 편집, 배타적 파일 락 + SHA-256 낙관적 락 충돌 감지, 쓰기 전 `.undo.jsonc` 자동 백업, IDE용 JSON Schema(`schemas/config.schema.json`) 제공, 프로젝트 수준 `.agent-hud.jsonc`의 실행형 `customSegments` 원천 차단. |
| **5개 언어 i18n & CJK 폭 정렬** | `en`, `zh-CN`, `zh-TW`, `ja`, `ko` 전체 카탈로그 내장. UI 언어(`locale`)와 HUD 짧은 라벨(`hudLocale`)을 분리 설정할 수 있으며, `~/.config/agent-hud/locales/*.json` 확장과 `rivo/uniseg` 기반의 정확한 동아시아 문자 폭 계산을 지원합니다. |
| **제로-의존성 고성능** | 순수 정적 Go 1.27(`CGO_ENABLED=0`, 6개 플랫폼 약 7.1–7.9 MB). `encoding/json/v2` + `jsontext` 스트리밍 기반 고속 JSONL / `UiTree` 핫패스, 바이트 오프셋 증분 커서, 락리스 읽기 전용 Git 프로브로 외부 런타임이나 네트워크 없이 밀리초 단위로 응답합니다. |

### 내장 프리셋 레이아웃 비교

<p align="center">
  <img src="./assets/readme/ko/presets.svg" width="100%" alt="full(3줄), compact(2줄), minimal(1줄), zen(1줄) 4종 내장 프리셋의 모듈 행 배치 및 좁은 화면 숨김 규칙 비교표.">
</p>

### CLI 명령어 빠른 참조

| 명령어 | 설명 |
| :--- | :--- |
| `agent-hud setup` | 실시간 미리보기와 안전한 호스트 연동을 제공하는 5단계 설정 마법사 |
| `agent-hud config [--project] [--wizard]` | 전체 화면 Config Studio (`get`/`set`/`unset`/`undo`/`reset`/`schema` 스크립트 제어 포함) |
| `agent-hud inspect` / `agent-hud -p` | 잘림 없는 전체 세션 상세 인스펙터 팝업 (`--sessions`, `--json`, `--plain`) |
| `agent-hud preview [--host <h>] [--width <n>]` | 임의의 호스트, 폭, 프리셋, 언어, `--format uitree` 오프라인 미리보기 |
| `agent-hud wire / unwire --host <h>` | 자동 백업/복원을 포함한 트랜잭션 호스트 연동 및 해제 |
| `agent-hud doctor [--host all] [--json]` | 호스트 감지, 연동 상태, 바이너리 경로 및 설정 유효성 진단 |
| `agent-hud render --host <h>` | Claude Code / Agy가 호출하는 핫패스 상태줄 렌더러 |
| `agent-hud daemon` / `agent-hud mcp` | Pi용 동반 소켓 데몬 및 Codex용 stdio MCP `UiTree` 서버 |

---

<p align="center">
  <img src="./assets/readme/ko/section-04.svg" width="100%" alt="04 — 감사의 글 및 참고 프로젝트.">
</p>

`agent-hud`는 아래의 훌륭한 오픈소스 상태줄 프로젝트와 Go 생태계 라이브러리에서 많은 영감과 도움을 받았습니다. 깊이 감사드립니다.

- **[jarrodwatts/claude-hud](https://github.com/jarrodwatts/claude-hud)** — 3행 계층형 HUD 레이아웃, 증분 트랜스크립트 파싱, 오프라인 일일 비용 원장 설계의 핵심 벤치마크.
- **[linbo0518/antigravity-hud](https://github.com/linbo0518/antigravity-hud)** & **[ifelseboyxx/agy-hud](https://github.com/ifelseboyxx/agy-hud)** — Antigravity CLI(`agy`)의 잔여 비율 쿼터(`remaining_fraction`), 리셋 카운트다운 및 다중 버킷 표시 설계의 핵심 참고 자료.
- **Pi & Codex 상태줄 생태계** — `pi-shannon-statusline`, `@earendil-works/pi-coding-agent` / `@mariozechner/pi-coding-agent` 확장 패턴 및 OpenAI Codex CLI 네이티브 MCP `UiTree` 상태줄 규격 참고.
- **핵심 Go & TUI 라이브러리** — [Charm Bracelet (`bubbletea`, `lipgloss`, `bubbles`, `huh` v2)](https://charm.sh/), [tailscale/hujson](https://github.com/tailscale/hujson), [BurntSushi/toml](https://github.com/BurntSushi/toml), [rivo/uniseg](https://github.com/rivo/uniseg), [Microsoft/go-winio](https://github.com/Microsoft/go-winio).

---

<p align="center">
  <img src="./assets/readme/ko/section-05.svg" width="100%" alt="05 — 기여 및 피드백 가이드.">
</p>

버그 제보, 기능 제안, 번역 개선 및 신규 Agent CLI 호스트 어댑터 PR을 언제나 환영합니다.

### 이슈 제보 및 피드백

- **버그 리포트**: OS, 터미널 에뮬레이터, Agent CLI 버전과 민감 정보를 제거한 `agent-hud doctor --json` 출력을 함께 첨부해 GitHub Issue를 열어 주세요.
- **기능 제안 / 신규 호스트**: 대상 Agent CLI의 상태줄 연동 방식(서브프로세스, 확장 IPC, MCP)과 샘플 페이로드 구조를 공유해 주시면 깔끔한 `HostNormalizer` 설계에 큰 도움이 됩니다.

### 로컬 개발 및 Pull Request

**Go 1.27 이상**이 필요합니다. 모든 테스트, 아키텍처 경계 검사 및 6개 플랫폼 크로스 빌드는 `CGO_ENABLED=0`으로 실행됩니다.

```sh
# 1. 레이스 감지기 포함 전체 테스트 실행 (AST 헥사고날 경계 가드 포함)
CGO_ENABLED=0 go test -race ./...

# 2. 정적 분석 실행
CGO_ENABLED=0 go vet ./...

# 3. 6개 플랫폼 정적 릴리스 빌드 검증 (darwin/linux/windows × arm64/amd64)
make build-all

# 4. 핫패스 JSON / UiTree 마이크로벤치마크 실행
CGO_ENABLED=0 go test -cpu=1 -run=^$ -bench=. -benchmem -count=5 \
  ./internal/adapter/outbound/collector/transcript \
  ./internal/adapter/outbound/emitter/uitree
```

**아키텍처 가이드라인**:
- 단방향 헥사고날 의존성(`cmd -> adapter -> app -> port -> domain`)을 엄격히 유지합니다. `domain`, `port`, `app`은 `adapter`나 `charm.land/*`를 임포트할 수 없습니다(`TestASTArchitectureBoundaries`로 자동 검증).
- `internal/` 내 패키지 수준 `init()`을 금지하며, 모든 의존성은 생성자로 명시적으로 주입합니다.
- `render` 핫패스는 네트워크 호출을 금지하며 잘못된 입력이나 타임아웃 시에도 항상 종료 코드 `0`으로 우아하게 폴백해야 합니다.
- 새 언어 추가: `internal/adapter/outbound/i18n/locales/`에 카탈로그를 추가할 수 있습니다(로컬에서는 `~/.config/agent-hud/locales/<tag>.json`으로 바로 테스트 가능).

---

<p align="center">
  본 프로젝트는 <a href="./LICENSE"><strong>GNU General Public License v3.0 (GPLv3)</strong></a>로 배포됩니다.
</p>
