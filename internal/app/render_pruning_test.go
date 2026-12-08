package app_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type staticConfigStore struct {
	profile config.Profile
}

func (s staticConfigStore) LoadEffective(_, _ string) (config.Profile, []config.SecurityWarning, error) {
	return s.profile, nil, nil
}
func (s staticConfigStore) Set(_ bool, _ string, _ map[string]string) error { return nil }
func (s staticConfigStore) Unset(_ bool, _ string, _ []string) error        { return nil }
func (s staticConfigStore) Undo(_ bool, _ string) error                     { return nil }
func (s staticConfigStore) Reset(_ bool, _ string) error                    { return nil }
func (s staticConfigStore) SchemaJSON() []byte                              { return nil }
func (s staticConfigStore) LoadEditable(_ bool, _ string) (port.EditableConfig, error) {
	return port.EditableConfig{Scope: "global", Profile: s.profile}, nil
}
func (s staticConfigStore) SaveDraft(_ bool, _ string, _, _ config.Profile, _ string, _ bool) (string, error) {
	return "", nil
}

type countingCollector struct {
	name       string
	requiredBy []string
	calls      *atomic.Int32
	onCollect  func(state *hud.CanonicalState)
}

func (c countingCollector) Name() string         { return c.name }
func (c countingCollector) RequiredBy() []string { return c.requiredBy }
func (c countingCollector) Collect(_ context.Context, state *hud.CanonicalState) error {
	c.calls.Add(1)
	if c.onCollect != nil {
		c.onCollect(state)
	}
	return nil
}

type plainCaptureEmitter struct{}

func (plainCaptureEmitter) Emit(ir layout.LayoutIR, _ config.ThemeSpec, _ int) ([]byte, error) {
	var b strings.Builder
	for _, r := range ir.Rows {
		for _, seg := range r.Left {
			for _, sp := range seg.Spans {
				b.WriteString(sp.Text)
			}
			b.WriteString(" | ")
		}
		for _, seg := range r.Right {
			for _, sp := range seg.Spans {
				b.WriteString(sp.Text)
			}
			b.WriteString(" | ")
		}
		b.WriteByte('\n')
	}
	return []byte(b.String()), nil
}

func TestNarrowHiddenSegmentsSkipExternalCollectors(t *testing.T) {
	prof, err := config.PresetProfile("full")
	if err != nil {
		t.Fatalf("PresetProfile: %v", err)
	}
	prof.Layout.Narrow = config.NarrowSpec{
		Breakpoint: 100,
		HideSegments: []string{
			"git", "tools", "tokens", "speed", "cache",
			"duration", "agents", "tasks", "mcp", "session",
		},
	}

	var gitCalls, transcriptCalls atomic.Int32
	gitCol := countingCollector{
		name:       "git",
		requiredBy: []string{"git"},
		calls:      &gitCalls,
		onCollect: func(state *hud.CanonicalState) {
			state.Git = &hud.GitInfo{Branch: "SHOULD-NOT-RUN"}
		},
	}
	transcriptCol := countingCollector{
		name:       "transcript",
		requiredBy: []string{"tokens", "speed", "cache", "duration", "tools", "agents", "tasks", "mcp", "session"},
		calls:      &transcriptCalls,
		onCollect: func(state *hud.CanonicalState) {
			state.Tokens = &hud.TokenStats{Total: 99999}
		},
	}

	agyNorm := stubNormalizer{
		id:    "agy",
		width: 80,
		state: hud.CanonicalState{
			HostID:      "agy",
			WidthBudget: 80,
			Model:       hud.ModelInfo{DisplayName: "Gemini 4"},
			Context:     hud.MetricRatio{UsedPct: 12, HasPct: true},
			Workspace:   hud.WorkspaceInfo{ProjectName: "agent-hud", CWD: "/tmp/repo"},
		},
	}

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agyNorm},
		staticConfigStore{profile: prof},
		[]port.Collector{gitCol, transcriptCol},
		nil,
		nil,
		layout.NewBuilder(nil),
		plainCaptureEmitter{},
		nil,
	)

	out, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:   "agy",
		RawStdin: []byte(`{"terminal_width":80}`),
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if gitCalls.Load() != 0 {
		t.Errorf("expected gitCalls == 0 when git is hidden at narrow width 80, got %d", gitCalls.Load())
	}
	if transcriptCalls.Load() != 0 {
		t.Errorf("expected transcriptCalls == 0 when all transcript segments are hidden at narrow width 80, got %d", transcriptCalls.Load())
	}
	text := string(out)
	if strings.Contains(text, "SHOULD-NOT-RUN") || strings.Contains(text, "99.9k") {
		t.Errorf("hidden segment data leaked into output: %q", text)
	}
	if !strings.Contains(text, "Gemini 4") {
		t.Errorf("expected visible model 'Gemini 4' in output, got %q", text)
	}

	// Sanity check: at wide width 120, BOTH collectors MUST run.
	agyWide := agyNorm
	agyWide.width = 120
	agyWide.state.WidthBudget = 120
	svcWide := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agyWide},
		staticConfigStore{profile: prof},
		[]port.Collector{gitCol, transcriptCol},
		nil,
		nil,
		layout.NewBuilder(nil),
		plainCaptureEmitter{},
		nil,
	)
	outWide, err := svcWide.Render(context.Background(), port.RenderRequest{
		HostID:   "agy",
		RawStdin: []byte(`{"terminal_width":120}`),
	})
	if err != nil {
		t.Fatalf("wide Render failed: %v", err)
	}
	if gitCalls.Load() != 1 || transcriptCalls.Load() != 1 {
		t.Errorf("expected both collectors to run once at wide 120, got git=%d transcript=%d", gitCalls.Load(), transcriptCalls.Load())
	}
	if !strings.Contains(string(outWide), "SHOULD-NOT-RUN") {
		t.Errorf("expected git branch in wide output, got %q", string(outWide))
	}
}
