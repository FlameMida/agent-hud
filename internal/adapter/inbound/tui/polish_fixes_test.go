package tui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func footerLineIdx(view string, needle string) (idx int, total int) {
	lines := strings.Split(view, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], needle) {
			return i, len(lines)
		}
	}
	return -1, len(lines)
}

func TestTUIPinnedFooterStabilityAndHumanReadableMemory(t *testing.T) {
	t.Run("StudioModel pins footer at exact bottom row across all 7 sections, toast, and modals", func(t *testing.T) {
		orig := "{\n  \"preset\": \"full\",\n  \"locale\": \"zh-CN\"\n}\n"
		deps, cfgPath, cwd := setupStudioDeps(t, orig)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		const H = 38
		m.Update(tea.WindowSizeMsg{Width: 120, Height: H})

		for sec := '1'; sec <= '7'; sec++ {
			m.Update(pressRune(sec))
			idx, total := footerLineIdx(plainView(m), "[Ctrl+S]")
			if idx != H-1 || total != H {
				t.Fatalf("Studio sec %c: footer at line %d (total=%d), want pinned at bottom line %d", sec, idx, total, H-1)
			}
		}

		// Save toast must keep footer pinned at exact H-1.
		m.Update(pressRune('1'))
		m.Update(pressCode(tea.KeyRight))
		m.Update(pressCtrl('s'))
		idxToast, totalToast := footerLineIdx(plainView(m), "[Ctrl+S]")
		if idxToast != H-1 || totalToast != H {
			t.Fatalf("Studio with toast: footer at line %d (total=%d), want %d", idxToast, totalToast, H-1)
		}

		// Conflict modal must keep footer pinned at exact H-1.
		m.Update(pressCode(tea.KeyRight))
		_ = os.WriteFile(cfgPath, []byte("{\"preset\":\"zen\"}\n"), 0o600)
		m.Update(pressCtrl('s'))
		idxModal, totalModal := footerLineIdx(plainView(m), "[Ctrl+S]")
		if idxModal != H-1 || totalModal != H {
			t.Fatalf("Studio with modal: footer at line %d (total=%d), want %d", idxModal, totalModal, H-1)
		}
		// Narrow viewport (<90 cols) must also pin footer at exact H-1.
		const HNarrow = 28
		m.Update(tea.WindowSizeMsg{Width: 80, Height: HNarrow})
		m.Update(pressCode(tea.KeyEsc)) // dismiss modal
		idxN, totN := footerLineIdx(plainView(m), "[1-7]")
		if idxN != HNarrow-1 || totN != HNarrow {
			t.Fatalf("Studio narrow 80x28: footer at line %d (total=%d), want %d", idxN, totN, HNarrow-1)
		}
	})

	t.Run("WizardModel pins footer at exact bottom row across Step 1, Step 5, and ForeignConfirm modal", func(t *testing.T) {
		tmp := t.TempDir()
		cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
		tr, _ := i18n.NewEmbedTranslator("")
		prevSvc := app.NewPreviewService(cfgStore, layout.NewBuilder(tr), ansi.NewEmitter(), tr)

		m := tui.NewWizardModel(tui.Deps{
			Config:  app.NewConfigService(cfgStore),
			Preview: prevSvc,
			Doctor: stubDoctor{report: port.DoctorReport{Hosts: []port.HostCheck{
				{Host: "claude", Detected: true, ForeignOwner: true},
				{Host: "pi", Detected: true},
			}}},
			Wire:       &spyWire{},
			Translator: tr,
		}, tui.WizardOptions{CWD: tmp, Locale: "zh-CN", ReducedMotion: true, Env: map[string]string{}})

		const H = 36
		pumpWizardCmd(m, m.Init())
		m.Update(tea.WindowSizeMsg{Width: 120, Height: H})

		idx1, tot1 := footerLineIdx(plainView(m), "[Esc]")
		if idx1 != H-1 || tot1 != H {
			t.Fatalf("Wizard Step 1: footer at line %d (total=%d), want pinned at %d", idx1, tot1, H-1)
		}

		// Trigger ForeignConfirm modal -> footer MUST NOT jump up!
		m.SetSelectedHosts([]string{"claude", "pi"})
		m.SubmitStep5ForTest()
		idxMod, totMod := footerLineIdx(plainView(m), "[Esc]")
		if idxMod != H-1 || totMod != H {
			t.Fatalf("Wizard ForeignConfirm modal: footer jumped to line %d (total=%d), want pinned at %d", idxMod, totMod, H-1)
		}
	})

	t.Run("InspectModel pins footer at exact bottom row and formats byte memory into GB", func(t *testing.T) {
		tr, _ := i18n.NewEmbedTranslator("")
		stub := &stubInspectUseCase{
			sessions: []port.SessionSummary{
				{HostID: "codex", SessionID: "s1", AgeSec: 2},
				{HostID: "pi", SessionID: "s2", AgeSec: 10},
				{HostID: "agy", SessionID: "default", AgeSec: 20},
				{HostID: "claude", SessionID: "s4", AgeSec: 30},
			},
			reports: map[string]port.InspectReport{
				"codex:s1": {
					HostID:    "codex",
					SessionID: "s1",
					AgeSec:    2,
					State: hud.CanonicalState{
						HostID: "codex",
						Model:  hud.ModelInfo{DisplayName: "GPT-6.2"},
						Memory: &hud.MetricRatio{Used: 13369720832, Limit: 17179869184, HasLimit: true, UsedPct: 77.8, HasPct: true, Unit: "bytes"},
					},
				},
			},
		}

		const H = 34
		m := tui.NewInspectModel(tui.Deps{Inspect: stub, Translator: tr}, tui.InspectOptions{
			CWD: "/repo", Locale: "zh-CN", ReducedMotion: true,
		})
		m.Update(tea.WindowSizeMsg{Width: 120, Height: H})

		v := plainView(m)
		idx, tot := footerLineIdx(v, "[q/Esc/Enter]")
		if idx != H-1 || tot != H {
			t.Fatalf("InspectModel: footer at line %d (total=%d), want pinned at %d", idx, tot, H-1)
		}
		if strings.Contains(v, "13369720832") || !strings.Contains(v, "GB") {
			t.Fatalf("expected human-readable GB memory instead of raw bytes, got:\n%s", v)
		}

		// Narrow viewport (80 cols) where session pills wrap onto 2 lines must STILL pin footer at exact H-1.
		m.Update(tea.WindowSizeMsg{Width: 80, Height: H})
		idxN, totN := footerLineIdx(plainView(m), "[0-5]")
		if idxN != H-1 || totN != H {
			t.Fatalf("InspectModel narrow 80x34: footer at line %d (total=%d), want pinned at %d", idxN, totN, H-1)
		}

		plain := tui.FormatInspectPlain(stub.reports["codex:s1"], tr, "zh-CN")
		if strings.Contains(plain, "13369720832") || !strings.Contains(plain, "GB") {
			t.Fatalf("expected FormatInspectPlain to format bytes as GB, got:\n%s", plain)
		}
	})
}
