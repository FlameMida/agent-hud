package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type funcCollector struct {
	name       string
	requiredBy []string
	fn         func(ctx context.Context, state *hud.CanonicalState) error
}

func (f funcCollector) Name() string         { return f.name }
func (f funcCollector) RequiredBy() []string { return f.requiredBy }
func (f funcCollector) Collect(ctx context.Context, state *hud.CanonicalState) error {
	return f.fn(ctx, state)
}

func TestRenderServiceMergesTranscriptAndWorkspaceWithoutClobberingTokens(t *testing.T) {
	prof, _ := config.PresetProfile("full")

	// Claude normalizer pre-populates Tokens with CacheRatio != nil and SpeedTokSec == 0.
	claudeNorm := stubNormalizer{
		id:    "claude",
		width: 140,
		state: hud.CanonicalState{
			HostID:      "claude",
			WidthBudget: 140,
			Model:       hud.ModelInfo{DisplayName: "Opus 4.6"},
			Tokens: &hud.TokenStats{
				Total:      10000,
				Input:      8000,
				Output:     2000,
				CacheRead:  5000,
				CacheHot:   true,
				CacheRatio: &hud.MetricRatio{UsedPct: 80, HasPct: true},
			},
		},
	}

	transcriptCol := funcCollector{
		name:       "transcript",
		requiredBy: []string{"tokens", "speed", "cache"},
		fn: func(_ context.Context, state *hud.CanonicalState) error {
			state.Tokens = &hud.TokenStats{
				Total:       15000,
				Input:       11000,
				Output:      4000,
				SpeedTokSec: 72,
				TurnDelta:   500,
				CacheHot:    true,
				CacheRatio:  &hud.MetricRatio{UsedPct: 85, HasPct: true},
			}
			return nil
		},
	}
	workspaceCol := funcCollector{
		name:       "workspace",
		requiredBy: []string{"environment", "mcp"},
		fn: func(_ context.Context, state *hud.CanonicalState) error {
			// Workspace collector only touches Env, leaving Tokens untouched.
			state.Env = &hud.EnvInfo{RuleFiles: 2}
			return nil
		},
	}

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claudeNorm},
		staticConfigStore{profile: prof},
		[]port.Collector{transcriptCol, workspaceCol},
		nil,
		nil,
		layout.NewBuilder(nil),
		plainCaptureEmitter{},
		nil,
	)

	out, err := svc.Render(context.Background(), port.RenderRequest{
		HostID: "claude",
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	text := string(out)
	if !strings.Contains(text, "72 tok/s") {
		t.Errorf("workspace collector clobbered transcript SpeedTokSec! output:\n%s", text)
	}
	if !strings.Contains(text, "rules:2") {
		t.Errorf("expected workspace rules:2 in output:\n%s", text)
	}
}

func TestRenderServiceRecoversFromPanickingCollector(t *testing.T) {
	prof, _ := config.PresetProfile("full")
	claudeNorm := stubNormalizer{
		id:    "claude",
		width: 120,
		state: hud.CanonicalState{
			HostID: "claude",
			Model:  hud.ModelInfo{DisplayName: "Opus 4.6"},
		},
	}
	panicCol := funcCollector{
		name:       "panicker",
		requiredBy: []string{"git"},
		fn: func(_ context.Context, _ *hud.CanonicalState) error {
			panic("simulated collector panic")
		},
	}

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claudeNorm},
		staticConfigStore{profile: prof},
		[]port.Collector{panicCol},
		nil,
		nil,
		layout.NewBuilder(nil),
		plainCaptureEmitter{},
		nil,
	)

	out, err := svc.Render(context.Background(), port.RenderRequest{HostID: "claude"})
	if err != nil {
		t.Fatalf("Render should survive collector panic, got err: %v", err)
	}
	if !strings.Contains(string(out), "Opus 4.6") {
		t.Errorf("expected fallback output with Opus 4.6, got %q", string(out))
	}
}
