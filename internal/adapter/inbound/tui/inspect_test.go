package tui_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubInspectUseCase struct {
	reports      map[string]port.InspectReport
	sessions     []port.SessionSummary
	inspectCalls atomic.Int32
}

func (s *stubInspectUseCase) Inspect(_ context.Context, req port.InspectRequest) (port.InspectReport, error) {
	s.inspectCalls.Add(1)
	key := req.HostID + ":" + req.SessionID
	if rep, ok := s.reports[key]; ok {
		rep.Sessions = s.sessions
		return rep, nil
	}
	// Default to first session if present.
	if len(s.sessions) > 0 {
		first := s.sessions[0]
		if rep, ok := s.reports[first.HostID+":"+first.SessionID]; ok {
			rep.Sessions = s.sessions
			return rep, nil
		}
	}
	return port.InspectReport{
		FallbackEmpty: true,
		CostEnabled:   true,
		CWD:           req.CWD,
		State: hud.CanonicalState{
			Workspace: hud.WorkspaceInfo{CWD: req.CWD, ProjectName: "agent-hud"},
			Env:       &hud.EnvInfo{SandboxKnown: true, SandboxOn: true, RuleFiles: 2},
		},
		Quotas: []port.ScopedQuotaSnapshot{
			{ScopeKey: "provider-anthropic", Stale: true, Quotas: []hud.QuotaBucket{{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}}}},
		},
		Ledger: port.CostLedgerSummary{TodayUSD: 2.50, WeekUSD: 12.00, SessionCount: 3},
	}, nil
}

func (s *stubInspectUseCase) ListSessions(_ context.Context) ([]port.SessionSummary, error) {
	return s.sessions, nil
}

func TestInspectPopupSingleKeyFilterSessionSwitchPollingAndQuit(t *testing.T) {
	tr, _ := i18n.NewEmbedTranslator("")

	sessions := []port.SessionSummary{
		{HostID: "claude", SessionID: "sess-claude", Model: "Opus 4.6", AgeSec: 3},
		{HostID: "codex", SessionID: "sess-codex", Model: "GPT-5.4", AgeSec: 42},
	}
	reports := map[string]port.InspectReport{
		"claude:sess-claude": {
			HostID:    "claude",
			SessionID: "sess-claude",
			AgeSec:    3,
			State: hud.CanonicalState{
				HostID: "claude",
				Model:  hud.ModelInfo{DisplayName: "Opus 4.6"},
				Tools: []hud.ToolChip{
					{Name: "Bash", Target: "go test ./...", Running: true},
					{Name: "Read", Target: "inspect.go", Count: 4},
				},
				Tasks:  &hud.TaskCounts{Done: 1, Total: 2, Items: []hud.TaskItem{{Text: "Task A", Done: true}, {Text: "Task B", Done: false}}},
				Agents: &hud.AgentCounts{Running: 1, Total: 1, Items: []hud.AgentItem{{Role: "Reviewer", Running: true}}},
			},
		},
		"codex:sess-codex": {
			HostID:    "codex",
			SessionID: "sess-codex",
			AgeSec:    42,
			State: hud.CanonicalState{
				HostID: "codex",
				Model:  hud.ModelInfo{DisplayName: "GPT-5.4"},
				Tools:  []hud.ToolChip{{Name: "Read", Target: "server.go", Count: 2}},
			},
		},
	}

	t.Run("filter 2, session switch right, pause polling, manual refresh, and single-key quit q/Esc/Enter", func(t *testing.T) {
		stub := &stubInspectUseCase{reports: reports, sessions: sessions}
		m := tui.NewInspectModel(tui.Deps{Inspect: stub, Translator: tr}, tui.InspectOptions{
			CWD: "/repo",
			Env: map[string]string{},
		})
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

		if m.ActiveHost() != "claude" || !m.AutoPolling() {
			t.Fatalf("expected initial host=claude and AutoPolling=true, got host=%q poll=%v", m.ActiveHost(), m.AutoPolling())
		}

		// Key '2': filter to Tools section only.
		m.Update(pressRune('2'))
		if m.ActiveFilter() != 2 {
			t.Fatalf("expected ActiveFilter=2, got %d", m.ActiveFilter())
		}
		vTools := plainView(m)
		if !strings.Contains(vTools, "Bash") || !strings.Contains(vTools, "inspect.go") {
			t.Fatalf("expected Tools filter view to include Bash & inspect.go, got:\n%s", vTools)
		}
		if strings.Contains(vTools, "Task A") {
			t.Fatalf("expected Tasks section hidden when filter=2, got:\n%s", vTools)
		}

		// Key '→': switch to codex session.
		m.Update(pressCode(tea.KeyRight))
		if m.ActiveHost() != "codex" || m.ActiveSessionID() != "sess-codex" {
			t.Fatalf("expected switch to codex:sess-codex, got %s:%s", m.ActiveHost(), m.ActiveSessionID())
		}
		if !strings.Contains(plainView(m), "server.go") {
			t.Fatalf("expected codex tool server.go after session switch")
		}

		// Key 'p': toggle 1s auto-polling OFF.
		m.Update(pressRune('p'))
		if m.AutoPolling() {
			t.Fatalf("expected AutoPolling=false after pressing 'p'")
		}

		// Key 'r': force refresh triggers another Inspect call.
		before := stub.inspectCalls.Load()
		m.Update(pressRune('r'))
		if stub.inspectCalls.Load() <= before {
			t.Fatalf("expected 'r' refresh to invoke InspectUseCase.Inspect")
		}

		// Single-key quit tests for 'q', Esc, and Enter.
		for _, tc := range []struct {
			name string
			msg  tea.KeyPressMsg
		}{
			{"q", pressRune('q')},
			{"esc", pressCode(tea.KeyEscape)},
			{"enter", pressCode(tea.KeyEnter)},
		} {
			t.Run("quit_"+tc.name, func(t *testing.T) {
				qm := tui.NewInspectModel(tui.Deps{Inspect: stub, Translator: tr}, tui.InspectOptions{CWD: "/repo"})
				_, cmd := qm.Update(tc.msg)
				if cmd == nil {
					t.Fatalf("expected %s to return tea.Quit cmd immediately", tc.name)
				}
				if _, isQuit := cmd().(tea.QuitMsg); !isQuit {
					t.Fatalf("expected tea.QuitMsg for %s, got %T", tc.name, cmd())
				}
			})
		}
	})

	t.Run("empty fallback card and FormatInspectPlain non-empty structured output", func(t *testing.T) {
		emptyStub := &stubInspectUseCase{}
		m := tui.NewInspectModel(tui.Deps{Inspect: emptyStub, Translator: tr}, tui.InspectOptions{
			CWD: "/repo",
			Env: map[string]string{},
		})
		m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
		v := plainView(m)
		if !strings.Contains(v, "STALE") || !strings.Contains(v, "2.50") {
			t.Fatalf("expected fallback inspect view to display stale quota and $2.50 ledger, got:\n%s", v)
		}

		rep, _ := emptyStub.Inspect(context.Background(), port.InspectRequest{CWD: "/repo"})
		plain := tui.FormatInspectPlain(rep, tr, "en")
		if plain == "" || strings.Contains(plain, "\x1b[") || !strings.Contains(plain, "STALE") {
			t.Fatalf("expected non-empty ANSI-free FormatInspectPlain output with STALE, got:\n%s", plain)
		}
	})
}
