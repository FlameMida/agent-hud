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

func TestInspectTUIAndPlainRenderContextBudgetTriggerBreakdownTokensAndMCP(t *testing.T) {
	tr, _ := i18n.NewEmbedTranslator("")

	// 1. Full Agy Orchestrator + compaction + 10-category TokenBreakdown + coherent Layer 1 Tokens (uncached + reasoning) + MCP.
	agyRep := port.InspectReport{
		HostID:    "agy",
		SessionID: "conv-diag",
		AgeSec:    2,
		CWD:       "/repo",
		State: hud.CanonicalState{
			HostID: "agy",
			Model:  hud.ModelInfo{DisplayName: "Orchestrator"},
			Context: hud.MetricRatio{
				Used: 48_000, Limit: 480_000, HasLimit: true, UsedPct: 10, HasPct: true, Estimated: true,
			},
			ContextDiagnostics: &hud.ContextDiagnostics{
				BudgetMode:              "autoCompact",
				PhysicalLimit:           1_048_576,
				PhysicalLimitSource:     "host",
				EffectiveLimit:          480_000,
				EffectiveLimitSource:    "agy_db_orchestrator",
				CompactTriggerTokens:    447_000,
				CompactTriggerEstimated: true,
				ReconcileState:          "compacted_estimated",
				CompactedActive:         true,
				CompactionEstimatedUsed: 48_000,
				Orchestrator: &hud.OrchestratorContextInfo{
					PlannerLimit:  512_000,
					ExecutorLimit: 480_000,
					ActiveRole:    "executor",
				},
				TokenBreakdown: &hud.ContextTokenBreakdown{
					Source:        "agy_db",
					System:        15_000,
					Tools:         18_000,
					MCP:           12_000,
					Rules:         1_000,
					Skills:        2_000,
					Subagents:     3_000,
					Messages:      75_000,
					Workflows:     4_000,
					Plugins:       5_000,
					Flows:         6_000,
					FixedOverhead: 45_000,
					Total:         141_000,
				},
			},
			Tokens: &hud.TokenStats{
				UncachedInput:    150_000,
				HasUncachedInput: true,
				Input:            225_000,
				Output:           1_500,
				CacheRead:        50_000,
				CacheWrite:       25_000,
				Reasoning:        500,
				Total:            226_500,
				SpeedTokSec:      300,
			},
			MCP: &hud.MCPInfo{
				ServerCount: 2,
				ErrorCount:  1,
				UsedServers: []string{"codegraph", "github"},
			},
		},
	}

	stubAgy := &stubInspectUseCase{
		reports:  map[string]port.InspectReport{"agy:conv-diag": agyRep},
		sessions: []port.SessionSummary{{HostID: "agy", SessionID: "conv-diag", Model: "Orchestrator", AgeSec: 2}},
	}
	m := tui.NewInspectModel(tui.Deps{Inspect: stubAgy, Translator: tr}, tui.InspectOptions{
		Host: "agy", SessionID: "conv-diag", CWD: "/repo", ReducedMotion: true,
	})
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 48})
	tuiOut := plainView(m)
	plainOut := tui.FormatInspectPlain(agyRep, tr, "en")

	for label, rendered := range map[string]string{"TUI": tuiOut, "Plain": plainOut} {
		for _, want := range []string{
			"autoCompact", "480000", "1048576", "agy_db_orchestrator",
			"447000",             // CompactTriggerTokens
			"512000", "executor", // Orchestrator
			"48000",                            // Compaction estimate
			"uncached=150000", "reasoning=500", // Coherent Layer 1 Tokens
			"system=15000", "tools=18000", "mcp=12000", "flows=6000", // Layer 2 10-cat breakdown
			"MCP", "servers=2", // MCP parity in both TUI & Plain
		} {
			if !strings.Contains(rendered, want) {
				t.Errorf("%s inspect output missing %q:\n%s", label, want, rendered)
			}
		}
	}

	// 2. Pi oversized & invalid reserve diagnostics in BOTH TUI and Plain!
	for _, src := range []string{"pi_oversized_reserve", "pi_invalid_settings"} {
		piRep := port.InspectReport{
			HostID: "pi", SessionID: "pi-" + src, AgeSec: 1, CWD: "/repo",
			State: hud.CanonicalState{
				HostID:  "pi",
				Model:   hud.ModelInfo{DisplayName: "Sonnet 4.5"},
				Context: hud.MetricRatio{Used: 100_000, Limit: 200_000, HasLimit: true, UsedPct: 50, HasPct: true},
				ContextDiagnostics: &hud.ContextDiagnostics{
					BudgetMode:           "autoCompact",
					PhysicalLimit:        200_000,
					PhysicalLimitSource:  "host",
					EffectiveLimit:       0,
					EffectiveLimitSource: src,
					ReconcileState:       "display_fallback",
				},
			},
		}
		stubPi := &stubInspectUseCase{
			reports:  map[string]port.InspectReport{"pi:pi-" + src: piRep},
			sessions: []port.SessionSummary{{HostID: "pi", SessionID: "pi-" + src, Model: "Sonnet 4.5", AgeSec: 1}},
		}
		pm := tui.NewInspectModel(tui.Deps{Inspect: stubPi, Translator: tr}, tui.InspectOptions{
			Host: "pi", SessionID: "pi-" + src, CWD: "/repo", ReducedMotion: true,
		})
		pm.Update(tea.WindowSizeMsg{Width: 140, Height: 36})
		for label, rendered := range map[string]string{"TUI": plainView(pm), "Plain": tui.FormatInspectPlain(piRep, tr, "en")} {
			if !strings.Contains(rendered, src) || !strings.Contains(rendered, "display_fallback") {
				t.Errorf("%s (%s) missing diagnostic fallback text:\n%s", label, src, rendered)
			}
		}
	}
}
