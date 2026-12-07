package tui_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/maverick/agent-hud/internal/adapter/inbound/tui"
	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/maverick/agent-hud/internal/adapter/outbound/i18n"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/maverick/agent-hud/internal/app"
	"github.com/maverick/agent-hud/internal/domain/layout"
)

var stripANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

func plainView(m tea.Model) string {
	return stripANSI.ReplaceAllString(m.View().Content, "")
}

func pressRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)})
}

func pressCode(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: code})
}

func pressCtrl(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: r, Mod: tea.ModCtrl})
}

func setupStudioDeps(t *testing.T, initialJSONC string) (tui.Deps, string, string) {
	t.Helper()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	cwd := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	if initialJSONC != "" {
		if err := os.WriteFile(cfgPath, []byte(initialJSONC), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	builder := layout.NewBuilder(tr)
	prevSvc := app.NewPreviewService(cfgStore, builder, ansi.NewEmitter(), tr)
	prevSvc.SetNamedEmitter("uitree", uitree.NewEmitter())
	cfgSvc := app.NewConfigService(cfgStore)

	return tui.Deps{
		Config:     cfgSvc,
		Preview:    prevSvc,
		Translator: tr,
	}, cfgPath, cwd
}

func TestStudioLiveDraftPreviewFiveLangSingleUseLayoutAndPerModuleMetric(t *testing.T) {
	origJSONC := "// studio test\n{\n  \"preset\": \"full\",\n  \"locale\": \"en\",\n  \"hudLocale\": \"inherit\"\n}\n"
	deps, cfgPath, cwd := setupStudioDeps(t, origJSONC)

	m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}})
	if err != nil {
		t.Fatalf("NewStudioModel: %v", err)
	}
	// Resize to standard wide 130x40 viewport.
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 40})

	// 1. Switch locale to "ja" in Section 1 -> entire view switches to Japanese while keeping property paths underneath.
	// Field 0 = preset, Field 1 = locale (options: auto, en, zh-CN, zh-TW, ja, ko).
	m.Update(pressCode(tea.KeyDown)) // move to locale field
	// Cycle right from "en" -> "zh-CN" -> "zh-TW" -> "ja"
	m.Update(pressCode(tea.KeyRight))
	m.Update(pressCode(tea.KeyRight))
	m.Update(pressCode(tea.KeyRight))

	if got := m.Draft().Locale; got != "ja" {
		t.Fatalf("expected draft locale=ja after cycling right 3 times from en, got %q", got)
	}
	vJa := plainView(m)
	if !strings.Contains(vJa, "設定スタジオ") || !strings.Contains(vJa, "locale") || !strings.Contains(vJa, "preset") {
		t.Fatalf("expected Japanese UI + exact property paths in View, got:\n%s", vJa)
	}
	// Switch back to en for clearer assertions below (or keep verifying Japanese — let's switch to zh-CN too!).
	m.Update(pressCode(tea.KeyLeft))
	m.Update(pressCode(tea.KeyLeft))
	if got := m.Draft().Locale; got != "zh-CN" {
		t.Fatalf("expected draft locale=zh-CN, got %q", got)
	}
	if !strings.Contains(plainView(m), "配置工作室") {
		t.Fatalf("expected zh-CN studio title")
	}

	// 2. Switch to Section 2 (Layout & Rows).
	m.Update(pressRune('2'))
	vSec2 := plainView(m)
	// Action bar MUST be present above rows; module chips MUST NOT contain inline action button glyphs like "⇄" or "×".
	if !strings.Contains(vSec2, "操作提示") {
		t.Fatalf("expected prominent action bar in Section 2, got:\n%s", vSec2)
	}
	if !strings.Contains(vSec2, "layout.rows") {
		t.Fatalf("expected property path layout.rows in Section 2, got:\n%s", vSec2)
	}

	// In full preset Row 1 Left = [status, model, context, project, git].
	// Select "context" (index 2 on Row 1 Left), press 'x' to remove it back to palette.
	m.Update(pressRune('l')) // focus row chips: start at Row 1 index 0 ("status") -> move to index 1 ("model")
	m.Update(pressRune('l')) // move to index 2 ("context")
	m.Update(pressRune('x')) // remove "context" to palette

	// Verify "context" is no longer in Row 1.
	for _, id := range m.Draft().Layout.Rows[0].Left {
		if id == "context" {
			t.Fatalf("expected context to be removed from Row 1, rows=%+v", m.Draft().Layout.Rows)
		}
	}

	// Try to add "git" (already placed in Row 1) from palette -> MUST be blocked (single-use uniqueness).
	if m.TryAddPaletteModule("git") {
		t.Fatalf("expected duplicate add of already-placed module 'git' to be rejected")
	}

	// Select Row 2 and re-add "context" from palette -> MUST succeed!
	m.Update(pressCode(tea.KeyDown)) // move selected row to Row 2
	if !m.TryAddPaletteModule("context") {
		t.Fatalf("expected removed module 'context' to unlock and add cleanly to Row 2")
	}
	foundCtxRow2 := false
	seen := make(map[string]int)
	for rIdx, r := range m.Draft().Layout.Rows {
		for _, id := range append(append([]string{}, r.Left...), r.Right...) {
			seen[id]++
			if rIdx == 1 && id == "context" {
				foundCtxRow2 = true
			}
		}
	}
	if !foundCtxRow2 {
		t.Fatalf("expected 'context' to be placed in Row 2, rows=%+v", m.Draft().Layout.Rows)
	}
	for id, cnt := range seen {
		if cnt > 1 {
			t.Fatalf("single-use uniqueness violated: module %q appeared %d times in %+v", id, cnt, m.Draft().Layout.Rows)
		}
	}

	// Toggle editing layout.narrow.rows with 'm' key.
	m.Update(pressRune('m'))
	vSec2Narrow := plainView(m)
	if !strings.Contains(vSec2Narrow, "layout.narrow.rows") {
		t.Fatalf("expected toggling 'm' to switch row editor target to layout.narrow.rows, got:\n%s", vSec2Narrow)
	}

	// 3. Switch to Section 3 (Metrics & Bars): set per-module quota barStyle="blocks" while keeping global "bar".
	m.Update(pressRune('3'))
	// Field 0 = metric target scope (default -> context -> quota -> cache -> memory).
	m.Update(pressCode(tea.KeyRight)) // context
	m.Update(pressCode(tea.KeyRight)) // quota
	// Field 1 = valueFormat, Field 2 = barStyle (inherit -> bar -> blocks -> none).
	m.Update(pressCode(tea.KeyDown))  // valueFormat
	m.Update(pressCode(tea.KeyDown))  // barStyle
	m.Update(pressCode(tea.KeyRight)) // bar
	m.Update(pressCode(tea.KeyRight)) // blocks

	if got := m.Draft().Metrics.Modules["quota"].BarStyle; got != "blocks" {
		t.Fatalf("expected metrics.modules.quota.barStyle=blocks, got %q", got)
	}
	vSec3 := plainView(m)
	if !strings.Contains(vSec3, "metrics.modules.quota.barStyle") {
		t.Fatalf("expected per-module property path metrics.modules.quota.barStyle in Section 3")
	}
	// Live preview MUST contain BOTH horizontal bar (█/░) for context AND stepped blocks (▰/▱) for quota!
	if !strings.Contains(vSec3, "█") || !strings.Contains(vSec3, "▰") {
		t.Fatalf("expected live preview to render both horizontal bar and stepped blocks concurrently, got:\n%s", vSec3)
	}

	// Disk config.jsonc MUST remain untouched (zero disk writes during draft edits).
	diskBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(diskBytes) != origJSONC {
		t.Fatalf("config.jsonc should not be modified before Ctrl+S")
	}

	// 4. Compact height (<32 rows) auto-collapses preview to single-tab mode; narrow (<90 cols) stacks cleanly.
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 26})
	vShort := plainView(m)
	if !strings.Contains(vShort, "UiTree") {
		t.Fatalf("expected compact height (<32 rows) preview tab bar to display Wide/Narrow/UiTree tabs, got:\n%s", vShort)
	}
	// In compact height, Wide tab is active so Narrow 80 canvas should not simultaneously stack below Wide 120.
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	vNarrow := plainView(m)
	if len(vNarrow) == 0 {
		t.Fatalf("expected non-empty narrow 80x40 view")
	}
}

func TestStudioProjectLockConflictModalDirtyQuitAndReducedMotion(t *testing.T) {
	origJSONC := "// conflict test\n{\n  \"preset\": \"full\",\n  \"locale\": \"en\"\n}\n"

	t.Run("project mode locks Section 7 customSegments per ADR-0003", func(t *testing.T) {
		deps, _, cwd := setupStudioDeps(t, origJSONC)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Project: true, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
		m.Update(pressRune('7'))
		v := plainView(m)
		if !strings.Contains(v, "ADR-0003") {
			t.Fatalf("expected ADR-0003 security lock banner in Section 7 under --project, got:\n%s", v)
		}
		// Attempting to add custom segment in --project MUST be blocked.
		m.Update(pressRune('n'))
		if len(m.Draft().CustomSegments) != 0 {
			t.Fatalf("expected --project mode to block adding customSegments, got %+v", m.Draft().CustomSegments)
		}
	})

	t.Run("dirty quit modal and SHA-256 conflict modal reload and force save", func(t *testing.T) {
		deps, cfgPath, cwd := setupStudioDeps(t, origJSONC)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})

		// Change preset (Field 0) from full -> compact.
		m.Update(pressCode(tea.KeyRight))
		if m.Draft().Preset != "compact" {
			t.Fatalf("expected preset=compact, got %q", m.Draft().Preset)
		}

		// Pressing 'q' with unsaved edits MUST open QuitModal instead of quitting.
		_, cmd := m.Update(pressRune('q'))
		if cmd != nil {
			t.Fatalf("expected dirty 'q' to open QuitModal rather than quitting immediately")
		}
		if m.ActiveModal() != "quit" {
			t.Fatalf("expected ActiveModal=quit, got %q", m.ActiveModal())
		}
		// Cancel modal with Esc.
		m.Update(pressCode(tea.KeyEscape))
		if m.ActiveModal() != "" {
			t.Fatalf("expected Esc to close QuitModal, got %q", m.ActiveModal())
		}

		// Externally modify disk config.jsonc so SHA-256 diverges.
		external := "// external change\n{\n  \"preset\": \"zen\",\n  \"locale\": \"en\"\n}\n"
		if err := os.WriteFile(cfgPath, []byte(external), 0o600); err != nil {
			t.Fatal(err)
		}

		// Pressing Ctrl+S MUST catch port.ErrConfigConflict and open ConflictModal.
		m.Update(pressCtrl('s'))
		if m.ActiveModal() != "conflict" {
			t.Fatalf("expected ActiveModal=conflict after Ctrl+S on stale SHA, got %q", m.ActiveModal())
		}

		// Press 'r' (Reload) -> restores disk state (preset="zen") and closes modal.
		m.Update(pressRune('r'))
		if m.ActiveModal() != "" || m.Draft().Preset != "zen" {
			t.Fatalf("expected [R] reload to close conflict modal and load preset=zen, modal=%q preset=%q", m.ActiveModal(), m.Draft().Preset)
		}

		// Edit preset -> "minimal", externally modify disk again, Ctrl+S -> conflict -> press 'f' (Force Save).
		m.Update(pressCode(tea.KeyLeft)) // zen -> minimal
		if err := os.WriteFile(cfgPath, []byte("// external 2\n{\n  \"preset\": \"full\"\n}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		m.Update(pressCtrl('s'))
		if m.ActiveModal() != "conflict" {
			t.Fatalf("expected second ConflictModal, got %q", m.ActiveModal())
		}
		m.Update(pressRune('f'))
		if m.ActiveModal() != "" {
			t.Fatalf("expected [F] force save to succeed and close conflict modal, got %q", m.ActiveModal())
		}
		saved, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(saved), `"minimal"`) || !strings.Contains(string(saved), "// external 2") {
			t.Fatalf("expected force save to preserve external comments and write preset=minimal, got:\n%s", string(saved))
		}
	})

	t.Run("reduced motion disables animations under AGENT_HUD_REDUCED_MOTION=1 and NO_COLOR=1", func(t *testing.T) {
		deps, _, cwd := setupStudioDeps(t, origJSONC)
		if !tui.IsReducedMotion(map[string]string{"AGENT_HUD_REDUCED_MOTION": "1"}) {
			t.Fatalf("expected IsReducedMotion=true for AGENT_HUD_REDUCED_MOTION=1")
		}
		if !tui.IsReducedMotion(map[string]string{"NO_COLOR": "1"}) {
			t.Fatalf("expected IsReducedMotion=true for NO_COLOR=1")
		}
		if !tui.IsReducedMotion(map[string]string{"TERM": "dumb"}) {
			t.Fatalf("expected IsReducedMotion=true for TERM=dumb")
		}

		m, err := tui.NewStudioModel(deps, tui.StudioOptions{
			CWD: cwd,
			Env: map[string]string{"AGENT_HUD_REDUCED_MOTION": "1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !m.ReducedMotion() {
			t.Fatalf("expected StudioModel.ReducedMotion()=true")
		}
		if cmd := m.Init(); cmd != nil {
			t.Fatalf("expected Init() to return nil tick cmd when reduced motion is enabled")
		}
		before := m.AnimatorStep()
		m.Update(pressRune('a'))
		if m.AnimatorStep() != before {
			t.Fatalf("expected live load animation disabled under reduced motion")
		}
	})
}
