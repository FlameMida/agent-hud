package app_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/grok"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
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
// declare RequiresNonEmptyOutput, and must stay empty for every other host (unchanged behavior).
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

// grokFallbackState carries a model name and a context ratio, i.e. everything the fallback row
// renders. The model name is what every assertion below looks for: a byte-count or non-empty check
// passes on the single-space last resort (" \n") and would let this defect through again.
func grokFallbackState() hud.CanonicalState {
	return hud.CanonicalState{
		HostID:  "grok",
		Model:   hud.ModelInfo{ID: "grok-4", DisplayName: "Grok 4"},
		Context: hud.MetricRatio{Used: 25600, Limit: 256000, HasLimit: true, UsedPct: 10, HasPct: true},
	}
}

// grokFallbackPlain strips ANSI styling (via stripAnsiRe from the quota tests) so assertions can
// read the text the user would see.
func grokFallbackPlain(out []byte) string {
	return stripAnsiRe.ReplaceAllString(string(out), "")
}

// TestRenderNonEmptyFallbackKeepsItsRowUnderOverridesAndNarrowLayout pins the fix for the blank
// Grok status row: layout.Builder.Build re-applies hostOverrides[state.HostID] and the narrow rules
// to whatever profile it is handed, so a fallback profile that merely overwrote Layout.Rows had its
// row replaced or filtered again and the host received " \n". Each case is a layout that collapses
// to zero segments (the only row is [git], there is no git state) through a different mechanism.
func TestRenderNonEmptyFallbackKeepsItsRowUnderOverridesAndNarrowLayout(t *testing.T) {
	gitOnly := config.RowSpec{Left: []string{"git"}}
	rows := func(r ...config.RowSpec) []config.RowSpec { return append([]config.RowSpec(nil), r...) }
	profile := func(l config.LayoutSpec) config.Profile {
		return config.Profile{Preset: "full", Layout: l, Metrics: config.MetricsConfig{Default: config.DefaultMetricDisplaySpec()}}
	}
	hostOverrideRows := func() map[string]*config.Profile {
		return map[string]*config.Profile{"grok": {Layout: config.LayoutSpec{Rows: rows(gitOnly)}}}
	}

	cases := []struct {
		name    string
		profile config.Profile
		width   int
		narrow  bool // whether the fallback row itself is expected to render in narrow mode
	}{
		{
			// The one path that always worked: a global rows override. Guards the fix.
			name:    "plain layout.rows at 80",
			profile: profile(config.LayoutSpec{Rows: rows(gitOnly)}),
			width:   80, narrow: true,
		},
		{
			name:    "plain layout.rows at 120",
			profile: profile(config.LayoutSpec{Rows: rows(gitOnly)}),
			width:   120,
		},
		{
			// WithHostOverride is unconditional in Build, so this trigger fires at every width.
			name: "hostOverrides.grok.layout.rows at 80",
			profile: func() config.Profile {
				p := profile(config.LayoutSpec{})
				p.HostOverrides = hostOverrideRows()
				return p
			}(),
			width: 80, narrow: true,
		},
		{
			name: "hostOverrides.grok.layout.rows at 120",
			profile: func() config.Profile {
				p := profile(config.LayoutSpec{})
				p.HostOverrides = hostOverrideRows()
				return p
			}(),
			width: 120,
		},
		{
			// Below the breakpoint (100) narrow.rows substitutes the wide rows.
			name:    "layout.narrow.rows at 80",
			profile: profile(config.LayoutSpec{Narrow: config.NarrowSpec{Rows: rows(gitOnly)}}),
			width:   80, narrow: true,
		},
		{
			// Above the breakpoint the trigger is inert: the default wide layout renders, so no
			// fallback runs at all and the model appears through the ordinary rows.
			name:    "layout.narrow.rows at 120 is not narrow",
			profile: profile(config.LayoutSpec{Narrow: config.NarrowSpec{Rows: rows(gitOnly)}}),
			width:   120,
		},
		{
			// Product decision: the host removes the whole status row on empty output, so one
			// visible model+context line wins over the user's request to hide both segments.
			name:    "layout.narrow.hideSegments model and context at 80",
			profile: profile(config.LayoutSpec{Rows: rows(gitOnly), Narrow: config.NarrowSpec{HideSegments: []string{"model", "context"}}}),
			width:   80, narrow: true,
		},
		{
			name: "hostOverride rows plus narrow.hideSegments at 80",
			profile: func() config.Profile {
				p := profile(config.LayoutSpec{Narrow: config.NarrowSpec{HideSegments: []string{"model", "context"}}})
				p.HostOverrides = hostOverrideRows()
				return p
			}(),
			width: 80, narrow: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			norm := nonEmptyNormalizer{stubNormalizer: stubNormalizer{id: "grok", width: tc.width, state: grokFallbackState()}, requires: true}
			svc := app.NewRenderService(map[string]port.HostNormalizer{"grok": norm}, staticConfigStore{profile: tc.profile}, nil, nil, nil, nil, ansi.NewEmitter(), nil)

			out, err := svc.Render(context.Background(), port.RenderRequest{HostID: "grok", WidthOverride: tc.width})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			plain := grokFallbackPlain(out)
			if !strings.Contains(plain, "Grok 4") {
				t.Fatalf("fallback output must contain the model name, got %q", plain)
			}
			if !strings.Contains(plain, "10%") {
				t.Fatalf("fallback output must contain the context percentage, got %q", plain)
			}
			if n := strings.Count(strings.TrimRight(plain, "\n"), "\n") + 1; plain == "" || n != 1 {
				t.Fatalf("fallback must be a single line, got %d: %q", n, plain)
			}
			// Narrow mode swaps the 10-cell bar for a 5-cell one: proves the fallback still honors
			// the effective width rather than rendering with a stale budget.
			bar := "█" + strings.Repeat("░", 9)
			if tc.narrow {
				bar = "█" + strings.Repeat("░", 4)
			}
			if !strings.Contains(plain, bar) {
				t.Fatalf("fallback context bar must reflect width %d, got %q", tc.width, plain)
			}
		})
	}
}

// TestRenderNonEmptyFallbackKeepsEffectiveProfileCosmetics ensures dropping hostOverrides from the
// fallback copy does not drop what the override contributed: the icon theme and metric display
// must still come from the effective profile.
func TestRenderNonEmptyFallbackKeepsEffectiveProfileCosmetics(t *testing.T) {
	over := &config.Profile{
		HUDLocale: "ja",
		Layout:    config.LayoutSpec{Rows: []config.RowSpec{{Left: []string{"git"}}}, HorizontalPadding: 3},
		Theme:     config.ThemeSpec{Icons: "ascii"},
		Metrics:   config.MetricsConfig{Modules: map[string]config.MetricDisplaySpec{"context": {BarStyle: "none"}}},
	}
	eff := config.Profile{Preset: "full", HostOverrides: map[string]*config.Profile{"grok": over}}

	norm := nonEmptyNormalizer{stubNormalizer: stubNormalizer{id: "grok", width: 80, state: grokFallbackState()}, requires: true}
	svc := app.NewRenderService(map[string]port.HostNormalizer{"grok": norm}, staticConfigStore{profile: eff}, nil, nil, nil, nil, ansi.NewEmitter(), nil)
	out, err := svc.Render(context.Background(), port.RenderRequest{HostID: "grok", WidthOverride: 80})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	plain := grokFallbackPlain(out)
	if !strings.Contains(plain, "Grok 4") {
		t.Fatalf("fallback output must contain the model name, got %q", plain)
	}
	if strings.Contains(plain, "█") || strings.Contains(plain, "░") || strings.Contains(plain, "#") {
		t.Fatalf("fallback must honor the overridden context barStyle=none, got %q", plain)
	}
	if strings.Contains(plain, "│") {
		t.Fatalf("fallback must honor the overridden ascii icon theme, got %q", plain)
	}
}

// TestRenderNonEmptyFallbackDoesNotMutateEffectiveProfile pins that emitFallbackLine only edits its
// own copy: the caller's profile keeps its hostOverrides and narrow rules.
func TestRenderNonEmptyFallbackDoesNotMutateEffectiveProfile(t *testing.T) {
	gitOnly := config.RowSpec{Left: []string{"git"}}
	eff := config.Profile{
		Preset:        "full",
		Layout:        config.LayoutSpec{Rows: []config.RowSpec{gitOnly}, Narrow: config.NarrowSpec{Rows: []config.RowSpec{gitOnly}, HideSegments: []string{"model"}}},
		HostOverrides: map[string]*config.Profile{"grok": {Layout: config.LayoutSpec{Rows: []config.RowSpec{gitOnly}}}},
	}

	norm := nonEmptyNormalizer{stubNormalizer: stubNormalizer{id: "grok", width: 80, state: grokFallbackState()}, requires: true}
	svc := app.NewRenderService(map[string]port.HostNormalizer{"grok": norm}, staticConfigStore{profile: eff}, nil, nil, nil, nil, ansi.NewEmitter(), nil)
	out, err := svc.Render(context.Background(), port.RenderRequest{HostID: "grok", WidthOverride: 80})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if plain := grokFallbackPlain(out); !strings.Contains(plain, "Grok 4") {
		t.Fatalf("fallback output must contain the model name, got %q", plain)
	}
	if eff.HostOverrides == nil || len(eff.HostOverrides) != 1 || eff.HostOverrides["grok"] == nil {
		t.Fatalf("profile's hostOverrides must survive the fallback: %v", eff.HostOverrides)
	}
	if len(eff.Layout.Narrow.Rows) != 1 || len(eff.Layout.Narrow.HideSegments) != 1 {
		t.Fatalf("profile's narrow rules must survive the fallback: %+v", eff.Layout.Narrow)
	}
}

// TestRenderNonEmptyFallbackSurvivesWorkspaceOverlay covers the workspace file: .agent-hud.jsonc may
// set layout.narrow.rows, and MergeWorkspaceOverlay folds it into the same Layout.Narrow, so the
// fallback must survive a workspace-only trigger as well.
func TestRenderNonEmptyFallbackSurvivesWorkspaceOverlay(t *testing.T) {
	wsDir := t.TempDir()
	wsDoc := `{"layout":{"rows":[["git"]],"narrow":{"rows":[["git"]]}}}`
	if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(wsDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		width  int
		narrow bool
	}{
		{"workspace narrow.rows at 80", 80, true},
		{"workspace narrow.rows at 120 is not narrow", 120, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := grokFallbackState()
			state.Workspace.CWD = wsDir
			norm := nonEmptyNormalizer{stubNormalizer: stubNormalizer{id: "grok", width: tc.width, state: state}, requires: true}
			// No global config.jsonc: the trigger lives only in the workspace overlay.
			svc := app.NewRenderService(map[string]port.HostNormalizer{"grok": norm}, jsonc.NewStore(t.TempDir()), nil, nil, nil, nil, ansi.NewEmitter(), nil)
			out, err := svc.Render(context.Background(), port.RenderRequest{HostID: "grok", WidthOverride: tc.width})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			plain := grokFallbackPlain(out)
			if !strings.Contains(plain, "Grok 4") {
				t.Fatalf("output must contain the model name, got %q", plain)
			}
		})
	}
}
