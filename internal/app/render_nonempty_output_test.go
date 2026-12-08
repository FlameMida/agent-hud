package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/grok"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

// nonEmptyNormalizer is a stubNormalizer that optionally reports RequiresNonEmptyOutput.
type nonEmptyNormalizer struct {
	stubNormalizer
	requires bool
}

func (s nonEmptyNormalizer) RequiresNonEmptyOutput() bool { return s.requires }

// rowAwareEmitter renders one line per non-empty row, so an IR with no rows yields no bytes. It
// records every IR it was asked to emit so the test can assert whether a fallback pass happened.
type rowAwareEmitter struct {
	irs   []layout.LayoutIR
	empty bool // force every emission to produce nothing
}

func (e *rowAwareEmitter) Emit(ir layout.LayoutIR, _ config.ThemeSpec, _ int) ([]byte, error) {
	e.irs = append(e.irs, ir)
	if e.empty {
		return nil, nil
	}
	var b strings.Builder
	for _, row := range ir.Rows {
		if len(row.Left) == 0 && len(row.Right) == 0 {
			continue
		}
		b.WriteString("row\n")
	}
	if notice := strings.TrimSpace(ir.Notice); notice != "" {
		b.WriteString(notice + "\n")
	}
	if b.Len() == 0 {
		return nil, nil
	}
	return []byte(b.String()), nil
}

// TestRenderGuaranteesNonEmptyOutputOnlyForHostsThatRequireIt pins the "Grok never receives zero
// bytes" contract: a layout that yields no segments must still emit one line for hosts that
// declare RequiresNonEmptyOutput, and must stay empty for every other host (unchanged behaviour).
func TestRenderGuaranteesNonEmptyOutputOnlyForHostsThatRequireIt(t *testing.T) {
	// A layout whose only row is [git]; with no git state it collapses to zero segments.
	gitOnly := config.RowSpec{Left: []string{"git"}}
	emptyProfile := config.Profile{Preset: "full", Layout: config.LayoutSpec{Rows: []config.RowSpec{gitOnly}}}

	cases := []struct {
		name        string
		host        string
		requires    bool
		emitterHits int // emissions expected: 1 = no fallback, 2 = fallback pass ran
		wantEmpty   bool
	}{
		{"requiring host gets a fallback line", "grok", true, 2, false},
		{"ordinary host stays empty", "claude", false, 1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			em := &rowAwareEmitter{}
			norm := nonEmptyNormalizer{stubNormalizer: stubNormalizer{id: tc.host, width: 120, state: hud.CanonicalState{HostID: tc.host}}, requires: tc.requires}
			svc := app.NewRenderService(map[string]port.HostNormalizer{tc.host: norm}, staticConfigStore{profile: emptyProfile}, nil, nil, nil, nil, em, nil)

			out, err := svc.Render(context.Background(), port.RenderRequest{HostID: tc.host})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if tc.wantEmpty {
				if len(out) != 0 {
					t.Fatalf("ordinary host must keep empty output, got %q", out)
				}
				if len(em.irs) != tc.emitterHits {
					t.Fatalf("ordinary host must not trigger a fallback pass, emissions=%d", len(em.irs))
				}
				return
			}
			if strings.Count(string(out), "\n") != 1 {
				t.Fatalf("requiring host must get exactly one line, got %q", out)
			}
			if len(em.irs) != tc.emitterHits {
				t.Fatalf("emissions = %d, want %d (primary + fallback)", len(em.irs), tc.emitterHits)
			}
			// The fallback pass must use a model+context row, not the user's collapsed layout.
			fb := em.irs[len(em.irs)-1]
			if len(fb.Rows) != 1 || len(fb.Rows[0].Left) != 2 {
				t.Fatalf("fallback IR = %+v, want one row with two segments", fb.Rows)
			}
			if got := []string{fb.Rows[0].Left[0].ID, fb.Rows[0].Left[1].ID}; got[0] != "model" || got[1] != "context" {
				t.Fatalf("fallback segments = %v, want [model context]", got)
			}
		})
	}
}

// TestRenderNonEmptyFallbackNeverOverridesANonEmptyLayout ensures the fallback only fires when the
// primary emission is blank, so a user's [git]-only layout still renders just the branch.
func TestRenderNonEmptyFallbackNeverOverridesANonEmptyLayout(t *testing.T) {
	gitOnly := config.RowSpec{Left: []string{"git"}}
	profileWithGit := config.Profile{Preset: "full", Layout: config.LayoutSpec{Rows: []config.RowSpec{gitOnly}}}
	em := &rowAwareEmitter{}
	state := hud.CanonicalState{HostID: "grok", Git: &hud.GitInfo{Branch: "main"}}
	norm := nonEmptyNormalizer{stubNormalizer: stubNormalizer{id: "grok", width: 120, state: state}, requires: true}
	svc := app.NewRenderService(map[string]port.HostNormalizer{"grok": norm}, staticConfigStore{profile: profileWithGit}, nil, nil, nil, nil, em, nil)

	out, err := svc.Render(context.Background(), port.RenderRequest{HostID: "grok"})
	if err != nil || len(out) == 0 {
		t.Fatalf("Render = %q, %v", out, err)
	}
	if len(em.irs) != 1 {
		t.Fatalf("a non-empty primary render must not run a fallback pass, emissions=%d", len(em.irs))
	}
}

// TestRenderNonEmptyLastResortIsASingleSpace: if even the model+context fallback emits nothing
// (e.g. an emitter that refuses), the host still receives one byte so its status row survives.
func TestRenderNonEmptyLastResortIsASingleSpace(t *testing.T) {
	emptyProfile := config.Profile{Preset: "full", Layout: config.LayoutSpec{Rows: []config.RowSpec{{Left: []string{"git"}}}}}
	em := &rowAwareEmitter{empty: true}
	norm := nonEmptyNormalizer{stubNormalizer: stubNormalizer{id: "grok", width: 120, state: hud.CanonicalState{HostID: "grok"}}, requires: true}
	svc := app.NewRenderService(map[string]port.HostNormalizer{"grok": norm}, staticConfigStore{profile: emptyProfile}, nil, nil, nil, nil, em, nil)

	out, err := svc.Render(context.Background(), port.RenderRequest{HostID: "grok"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if string(out) != " \n" {
		t.Fatalf("last resort must be a single space + newline, got %q", out)
	}
}

// TestGrokNormalizerDeclaresNonEmptyOutput keeps the grok normalizer honest about the contract the
// README documents for it ("always emits at least one line").
func TestGrokNormalizerDeclaresNonEmptyOutput(t *testing.T) {
	g := grok.NewNormalizer()
	r, ok := any(g).(port.NonEmptyOutputReporter)
	if !ok || !r.RequiresNonEmptyOutput() {
		t.Fatalf("grok normalizer must implement port.NonEmptyOutputReporter and return true")
	}
}
