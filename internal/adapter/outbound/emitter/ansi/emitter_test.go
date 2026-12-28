package ansi_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func intPtr(v int) *int { return &v }

func splitLinesNoTrailingNewline(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	s := strings.TrimSuffix(string(b), "\n")
	return strings.Split(s, "\n")
}

func assertSGRClosed(t *testing.T, s string) {
	t.Helper()
	// If any SGR sequence appears, the last SGR in the string must be a reset \x1b[0m.
	lastESC := strings.LastIndex(s, "\x1b[")
	if lastESC >= 0 {
		if !strings.HasPrefix(s[lastESC:], "\x1b[0m") {
			t.Errorf("unclosed SGR sequence in %q", s)
		}
	}
}

func TestANSISanitizeURLCrossPlatformPercentEncodingAndPrivacyGuard(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"POSIX raw path with double spaces, #, ?, %", "/tmp/a  b/#x?y/100%done", "file:///tmp/a%20%20b/%23x%3Fy/100%25done"},
		{"POSIX file:// URL with specials", "file:///tmp/a  b/#x?y/100%done", "file:///tmp/a%20%20b/%23x%3Fy/100%25done"},
		{"Windows drive path", `D:\work\apps\MDM`, "file:///D:/work/apps/MDM"},
		{"Windows file:// URL", "file:///D:/work/apps/MDM", "file:///D:/work/apps/MDM"},
		{"UNC backslash path", `\\server\share\apps\MDM`, "file://server/share/apps/MDM"},
		{"UNC file:// URL", "file://server/share/apps/MDM", "file://server/share/apps/MDM"},
		{"Windows drive-relative rejected", `D:rel\repo`, ""},
		{"Control char BEL rejected", "/tmp/bad\x07path", ""},
		{"Control char LF rejected", "file:///tmp/bad\npath", ""},
		{"Relative path rejected", "workspace/repo", ""},
		{"HTTPS allowed", "https://example.com/docs", "https://example.com/docs"},
		{"HTTP rejected", "http://example.com/docs", ""},
	}
	for _, tc := range cases {
		if got := ansi.SanitizeURL(tc.in); got != tc.want {
			t.Errorf("%s: SanitizeURL(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}

	// Real Builder -> ANSI integration: normal special path emits encoded OSC-8; sensitive email path suppresses OSC-8.
	em := ansi.NewEmitter()
	b := layout.NewBuilder(nil)
	prof, _ := config.PresetProfile("full")
	prof.Layout.Rows = []config.RowSpec{{Left: []string{"project"}}}
	prof.ExplicitWideRows = true
	prof.Layout.Path = config.PathSpec{Style: "full", MaxLength: intPtr(60)}

	stSpecial := hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{ProjectDir: "/tmp/a  b/#x?y/100%done"},
	}
	irSpecial := b.Build(stSpecial, prof, 100)
	outSpecial, err := em.Emit(irSpecial, prof.EffectiveTheme(), 100)
	if err != nil {
		t.Fatalf("Emit special: %v", err)
	}
	if !strings.Contains(string(outSpecial), "\x1b]8;;file:///tmp/a%20%20b/%23x%3Fy/100%25done\x07") {
		t.Errorf("expected encoded OSC-8 hyperlink in %q", string(outSpecial))
	}

	stEmail := hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{ProjectDir: "/tmp/dev@example.com/repo"},
	}
	irEmail := b.Build(stEmail, prof, 100)
	outEmail, err := em.Emit(irEmail, prof.EffectiveTheme(), 100)
	if err != nil {
		t.Fatalf("Emit email: %v", err)
	}
	if strings.Contains(string(outEmail), "\x1b]8;;") || strings.Contains(string(outEmail), "dev@example.com") {
		t.Errorf("sensitive path leaked OSC-8 or email: %q", string(outEmail))
	}
}

func TestANSISixThemesCustomGlyphsAndCapsuleExact1To4ColBoundaries(t *testing.T) {
	em := ansi.NewEmitter()
	b := layout.NewBuilder(nil)

	// 1. All 6 built-in themes emit TrueColor SGR and preserve default █░ + double-space "  " (plus explicit " │ ");
	// use explicit same-side two-segment row [model, context] so the emitted inter-segment separator stays exercised
	// even after status:"ready" becomes silent in T03.
	wantModelSGR := map[string]string{
		"default":          "38;2;122;162;247",
		"tokyo-night":      "38;2;122;162;247",
		"catppuccin-mocha": "38;2;203;166;247",
		"nord":             "38;2;129;161;193",
		"minimal-mono":     "38;2;236;239;244",
		"capsule":          "38;2;154;184;255",
	}
	sampleState := hud.CanonicalState{
		HostID:  "claude",
		Status:  hud.AgentStatus{State: "ready"},
		Model:   hud.ModelInfo{DisplayName: "Opus 4.6"},
		Context: hud.MetricRatio{UsedPct: 40, HasPct: true},
	}
	sameSideRows := []config.RowSpec{{Left: []string{"model", "context"}}}
	for _, name := range config.ThemeNames() {
		for _, expSep := range []string{"", " │ "} {
			prof, _ := config.PresetProfile("full")
			prof.Theme.Name = name
			prof.Theme.Separator = expSep
			prof.Layout.Rows = sameSideRows
			prof.ExplicitWideRows = true
			ir := b.Build(sampleState, prof, 100)
			out, err := em.Emit(ir, prof.EffectiveTheme(), 100)
			if err != nil {
				t.Fatalf("theme %s (sep=%q) Emit: %v", name, expSep, err)
			}
			s := string(out)
			if !strings.Contains(s, wantModelSGR[name]) {
				t.Errorf("theme %s (sep=%q) missing TrueColor model SGR %s in %q", name, expSep, wantModelSGR[name], s)
			}
			plain := layout.SanitizeText(s)
			wantSep := "  "
			if expSep != "" {
				wantSep = expSep
			}
			wantBetween := "Opus 4.6" + wantSep + "ctx"
			if name == "capsule" {
				// Capsule theme adds 1-col trailing pill padding after "Opus 4.6".
				wantBetween = "Opus 4.6 " + wantSep + "ctx"
			}
			if !strings.Contains(plain, "█") || !strings.Contains(plain, "░") || !strings.Contains(plain, wantBetween) {
				t.Errorf("theme %s (sep=%q) should preserve █░ and %q, got plain=%q", name, expSep, wantBetween, plain)
			}
			// Verify raw emitted separator between model SGR reset ("\x1b[0m") and next span (never matching outer margin spaces).
			modelIdx := strings.Index(s, "Opus 4.6")
			resetIdx := -1
			if modelIdx >= 0 {
				if rel := strings.Index(s[modelIdx:], "\x1b[0m"); rel >= 0 {
					resetIdx = modelIdx + rel + len("\x1b[0m")
				}
			}
			ctxIdx := strings.Index(s, "ctx")
			if resetIdx < 0 || ctxIdx <= resetIdx {
				t.Fatalf("theme %s (sep=%q) failed to locate raw inter-segment slice in %q", name, expSep, s)
			}
			rawInterSep := layout.SanitizeText(s[resetIdx:ctxIdx])
			if rawInterSep != wantSep {
				t.Errorf("theme %s (sep=%q) raw inter-segment separator = %q, want %q (raw=%q)", name, expSep, rawInterSep, wantSep, s[resetIdx:ctxIdx])
			}
			if name == "capsule" && !strings.Contains(s, "48;2;") {
				t.Errorf("capsule theme should emit TrueColor background pill 48;2;..., got %q", s)
			}
			assertSGRClosed(t, s)
		}
	}

	// Default preset produces separate wide rows for model & context.
	defProf, _ := config.PresetProfile("full")
	defOut, err := em.Emit(b.Build(sampleState, defProf, 120), defProf.EffectiveTheme(), 120)
	if err != nil {
		t.Fatalf("default preset Emit: %v", err)
	}
	if defLines := splitLinesNoTrailingNewline(defOut); len(defLines) != 2 {
		t.Errorf("default full preset wide with model+context expected 2 lines, got %d (%q)", len(defLines), defLines)
	}

	// Custom blocks, squares, and ascii glyphs.
	for _, tc := range []struct {
		barStyle string
		icons    string
		wantSub  string
	}{
		{"blocks", "unicode", "▰"},
		{"squares", "unicode", "■"},
		{"bar", "ascii", "#"},
	} {
		prof, _ := config.PresetProfile("full")
		prof.Metrics.Default.BarStyle = tc.barStyle
		prof.Theme.Icons = tc.icons
		ir := b.Build(sampleState, prof, 100)
		out, _ := em.Emit(ir, prof.EffectiveTheme(), 100)
		if !strings.Contains(layout.SanitizeText(string(out)), tc.wantSub) {
			t.Errorf("barStyle=%s icons=%s missing %q in %q", tc.barStyle, tc.icons, tc.wantSub, layout.SanitizeText(string(out)))
		}
	}

	// 2. Exact 1..4 col capsule boundaries for "A", "中", "Alpha", and 2-col ZWJ emoji under color ANSI & NO_COLOR.
	capTheme, _ := config.ThemePreset("capsule")
	capCases := []struct {
		text      string
		rem       int
		noColor   bool
		wantPlain string
		wantBg    bool
	}{
		{"A", 3, false, " A ", true},
		{"A", 3, true, "[A]", false},
		{"中", 4, false, " 中 ", true},
		{"中", 4, true, "[中]", false},
		{"Alpha", 4, false, " A… ", true},
		{"Alpha", 4, true, "[A…]", false},
		{"中", 3, false, "中", false},
		{"中", 3, true, "中", false},
		{"Alpha", 2, false, "A…", false},
		{"Alpha", 2, true, "A…", false},
		{"A", 1, false, "A", false},
		{"Alpha", 1, false, "A", false},
		{"中", 1, false, "…", false},
		{"中", 1, true, "…", false},
		{"👨‍👩‍👧‍👦", 1, false, "…", false},
		{"👨‍👩‍👧‍👦", 1, true, "…", false},
		{"Alpha", 100, false, " Alpha ", true},
		{"Alpha", 100, true, "[Alpha]", false},
	}
	for _, tc := range capCases {
		ir := layout.LayoutIR{
			Rows: []layout.RowNode{{
				Left: []layout.SegmentNode{{
					ID:    "model",
					Spans: []layout.Span{{Kind: layout.SpanText, Text: tc.text, Role: layout.RoleModel, Bold: true, Capsule: true}},
				}},
			}},
			HostWidth:    tc.rem,
			ContentWidth: tc.rem,
			NoColor:      tc.noColor,
			AlignMode:    "between",
			MinGap:       4,
		}
		out, err := em.Emit(ir, capTheme, tc.rem)
		if err != nil {
			t.Fatalf("capsule(%q, rem=%d, noColor=%v) error: %v", tc.text, tc.rem, tc.noColor, err)
		}
		rawLine := strings.TrimSuffix(string(out), "\n")
		plain := layout.SanitizeText(rawLine)
		if plain != tc.wantPlain {
			t.Errorf("capsule(%q, rem=%d, noColor=%v) plain=%q, want %q (raw=%q)", tc.text, tc.rem, tc.noColor, plain, tc.wantPlain, rawLine)
		}
		if w := layout.MeasureVisibleWidth(plain); w == 0 || w > tc.rem {
			t.Errorf("capsule(%q, rem=%d) width=%d out of 1..%d", tc.text, tc.rem, w, tc.rem)
		}
		if tc.noColor {
			if strings.Contains(rawLine, "\x1b[") {
				t.Errorf("NO_COLOR emitted SGR: %q", rawLine)
			}
		} else {
			assertSGRClosed(t, rawLine)
			hasBg := strings.Contains(rawLine, "48;2;")
			if hasBg != tc.wantBg {
				t.Errorf("capsule(%q, rem=%d) hasBg=%v, want %v (raw=%q)", tc.text, tc.rem, hasBg, tc.wantBg, rawLine)
			}
		}
	}
}

func TestANSIRealBuilderMarginsSingleLineAndFiveLanguages80Col(t *testing.T) {
	em := ansi.NewEmitter()
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}
	b := layout.NewBuilder(tr)

	state := hud.CanonicalState{
		HostID: "claude",
		Status: hud.AgentStatus{State: "working"},
		Model:  hud.ModelInfo{DisplayName: "Opus 4.6"},
		Context: hud.MetricRatio{
			Used: 400_000, Limit: 1_000_000, HasLimit: true, UsedPct: 40, HasPct: true,
		},
		Workspace:   hud.WorkspaceInfo{HomeDir: "/Users/maverick", ProjectDir: "/Users/maverick/workspace/agent-hud"},
		Git:         &hud.GitInfo{Branch: "feat/layout", Dirty: true},
		DurationSec: 840,
		Cost:        &hud.CostInfo{SessionUSD: 0.48, HasSession: true},
	}

	// 1. Explicit single-row margin fixture at 100 cols (<110 narrow): 0 top blank lines, 1-space left indent, width <= 99 <= 100, no trailing uncolored spaces.
	prof, _ := config.PresetProfile("full")
	singleProf := config.CloneProfile(prof)
	singleProf.Layout.Rows = []config.RowSpec{
		{Left: []string{"status", "model", "context", "project", "git"}, Right: []string{"duration", "cost"}},
	}
	singleProf.ExplicitWideRows = true
	ir100 := b.Build(state, singleProf, 100)
	out100, err := em.Emit(ir100, singleProf.EffectiveTheme(), 100)
	if err != nil {
		t.Fatalf("Emit 100: %v", err)
	}
	lines100 := splitLinesNoTrailingNewline(out100)
	if len(lines100) != 1 || lines100[0] == "" {
		t.Fatalf("100 cols explicit single-row expected 1 content line without leading blank, got %d lines: %q", len(lines100), lines100)
	}
	plain100 := layout.SanitizeText(lines100[0])
	if !strings.HasPrefix(plain100, " ") || strings.HasPrefix(plain100, "  ") {
		t.Errorf("100 cols expected 1-space narrow left margin (<110): %q", plain100)
	}
	if strings.HasSuffix(plain100, " ") {
		t.Errorf("100 cols has uncolored trailing space: %q", plain100)
	}
	if w := layout.MeasureVisibleWidth(plain100); w > 99 {
		t.Errorf("100 cols width %d > 99 (%q)", w, plain100)
	}

	// Wide 120 cols (>=110) retains 2-space left indent and width <= 118.
	ir120 := b.Build(state, singleProf, 120)
	out120, err := em.Emit(ir120, singleProf.EffectiveTheme(), 120)
	if err != nil {
		t.Fatalf("Emit 120: %v", err)
	}
	lines120 := splitLinesNoTrailingNewline(out120)
	if len(lines120) != 1 {
		t.Fatalf("120 cols expected 1 content line, got %d", len(lines120))
	}
	plain120 := layout.SanitizeText(lines120[0])
	if !strings.HasPrefix(plain120, "  ") {
		t.Errorf("120 cols missing 2-space wide left margin: %q", plain120)
	}
	if w := layout.MeasureVisibleWidth(plain120); w > 118 {
		t.Errorf("120 cols width %d > 118 (%q)", w, plain120)
	}

	// Explicit PaddingTop=1 still emits a leading blank line.
	top1Prof := config.CloneProfile(singleProf)
	top1Prof.Layout.PaddingTop = intPtr(1)
	irTop1 := b.Build(state, top1Prof, 100)
	outTop1, err := em.Emit(irTop1, top1Prof.EffectiveTheme(), 100)
	if err != nil {
		t.Fatalf("Emit 100 explicit paddingTop=1: %v", err)
	}
	linesTop1 := splitLinesNoTrailingNewline(outTop1)
	if len(linesTop1) != 2 || linesTop1[0] != "" || layout.SanitizeText(linesTop1[1]) == "" {
		t.Fatalf("100 cols explicit paddingTop=1 expected 1 top blank + 1 content line, got %d lines: %q", len(linesTop1), linesTop1)
	}

	// 2. Asymmetric 6/1 at 100 cols: 6-space left indent, width <= 99 <= 100.
	asymProf := config.CloneProfile(singleProf)
	asymProf.Layout.PaddingLeft = intPtr(6)
	asymProf.Layout.PaddingRight = intPtr(1)
	irAsym := b.Build(state, asymProf, 100)
	outAsym, _ := em.Emit(irAsym, asymProf.EffectiveTheme(), 100)
	linesAsym := splitLinesNoTrailingNewline(outAsym)
	if len(linesAsym) != 1 {
		t.Fatalf("asym 6/1 expected 1 content line, got %d: %q", len(linesAsym), linesAsym)
	}
	plainAsym := layout.SanitizeText(linesAsym[0])
	if !strings.HasPrefix(plainAsym, "      ") {
		t.Errorf("asym 6/1 missing 6-space indent: %q", plainAsym)
	}
	if w := layout.MeasureVisibleWidth(plainAsym); w > 99 {
		t.Errorf("asym 6/1 width %d > 99", w)
	}

	// 3. Extreme narrow 1..16, 21..24, 45 cols (explicit single row): zero splitting, width <= HostWidth.
	for _, w := range []int{1, 2, 8, 10, 12, 13, 16, 21, 22, 23, 24, 45} {
		ir := b.Build(state, singleProf, w)
		out, err := em.Emit(ir, singleProf.EffectiveTheme(), w)
		if err != nil {
			t.Fatalf("Emit(%d): %v", w, err)
		}
		lines := splitLinesNoTrailingNewline(out)
		// 0 top blank + 1 body row = 1 line (ZERO line splitting).
		if len(lines) != 1 {
			t.Fatalf("width=%d expected 1 line (1 row, no split), got %d: %q", w, len(lines), lines)
		}
		pw := layout.MeasureVisibleWidth(layout.SanitizeText(lines[0]))
		if pw == 0 || pw > w {
			t.Errorf("width=%d line width=%d out of 1..%d (%q)", w, pw, w, layout.SanitizeText(lines[0]))
		}
	}

	// 4. HostWidth = -1 emits empty byte stream.
	irNeg := b.Build(state, prof, -1)
	outNeg, err := em.Emit(irNeg, prof.EffectiveTheme(), -1)
	if err != nil || len(outNeg) != 0 {
		t.Fatalf("HostWidth=-1 expected empty bytes, got len=%d err=%v", len(outNeg), err)
	}

	// 5. Real Builder -> ANSI 80-col 5 locales x 4x100% Agy buckets + speed (new 5-row narrow full preset).
	for _, loc := range []string{"en", "zh-CN", "zh-TW", "ja", "ko"} {
		for _, est := range []bool{false, true} {
			p, _ := config.PresetProfile("full")
			p.Locale = loc
			prov := hud.SpeedProvenanceMeasured
			if est {
				prov = hud.SpeedProvenanceEstimated
			}
			st80 := state
			st80.HostID = "agy"
			st80.Quotas = []hud.QuotaBucket{
				{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}},
				{ID: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}},
				{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}},
				{ID: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}},
			}
			st80.Tokens = &hud.TokenStats{
				Total: 12345, Input: 10000, Output: 2345,
				CacheRatio: &hud.MetricRatio{UsedPct: 100, HasPct: true},
			}
			st80.Speed = &hud.SpeedInfo{CurrentTokSec: 68, CurrentProvenance: prov, SessionAvgTokSec: 54, SampleCount: 3, TTFTMs: 1200, TTFTProvenance: prov}
			st80.Activity = &hud.ActivitySummary{ToolsCompleted: 4, MCPCompleted: 2, AgentsCompleted: 1}
			ir80 := b.Build(st80, p, 80)
			out80, err := em.Emit(ir80, p.EffectiveTheme(), 80)
			if err != nil {
				t.Fatalf("80-col loc=%s Emit: %v", loc, err)
			}
			lines80 := splitLinesNoTrailingNewline(out80)
			if len(lines80) != 5 { // 5 narrow body rows, default paddingTop=0
				t.Fatalf("80-col loc=%s est=%v expected 5 lines (5 narrow body rows), got %d", loc, est, len(lines80))
			}
			for i, l := range lines80 {
				pw := layout.MeasureVisibleWidth(layout.SanitizeText(l))
				if pw > 79 {
					t.Errorf("80-col loc=%s est=%v line %d width=%d > 79 (%q)", loc, est, i, pw, layout.SanitizeText(l))
				}
			}
			if !strings.Contains(layout.SanitizeText(lines80[4]), "tok/s") {
				t.Errorf("80-col loc=%s est=%v missing speed on bottom row: %q", loc, est, layout.SanitizeText(lines80[4]))
			}
		}
	}

	// 6. Manual IR(ContentWidth=0, widthBudget=8) clips Notice <= 8 cols.
	manualNoticeIR := layout.LayoutIR{
		Notice: "Config error, using defaults. Type /agent-hud to fix config.",
	}
	outNotice, err := em.Emit(manualNoticeIR, config.DefaultTheme(), 8)
	if err != nil {
		t.Fatalf("manual Notice Emit: %v", err)
	}
	nPlain := layout.SanitizeText(strings.TrimSuffix(string(outNotice), "\n"))
	if nPlain == "" || layout.MeasureVisibleWidth(nPlain) > 8 {
		t.Fatalf("manual Notice at widthBudget=8 got %q (w=%d)", nPlain, layout.MeasureVisibleWidth(nPlain))
	}

	// 7. Cross-segment VS16 whole-line re-measure guard: ⚠ + "\uFE0F|" + 1s at 4 cols <= 4.
	vsIR := layout.LayoutIR{
		Rows: []layout.RowNode{{
			Left: []layout.SegmentNode{
				{ID: "a", Spans: []layout.Span{{Text: "⚠"}}},
				{ID: "b", Spans: []layout.Span{{Text: "1s"}}},
			},
		}},
		Separator:    "\uFE0F|",
		HostWidth:    4,
		ContentWidth: 4,
	}
	outVS, err := em.Emit(vsIR, config.DefaultTheme(), 4)
	if err != nil {
		t.Fatalf("VS16 Emit: %v", err)
	}
	vsPlain := layout.SanitizeText(strings.TrimSuffix(string(outVS), "\n"))
	if w := layout.MeasureVisibleWidth(vsPlain); w > 4 {
		t.Fatalf("VS16 whole-line width = %d > 4 (%q)", w, vsPlain)
	}
}
