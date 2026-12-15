package ansi_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

var sgrRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)
var osc8Re = regexp.MustCompile(`\x1b\]8;;[^\x07]*\x07`)

// plain strips SGR and OSC-8 sequences so tests can assert on visible text.
func plain(s string) string {
	return osc8Re.ReplaceAllString(sgrRe.ReplaceAllString(s, ""), "")
}

func theme(palette config.ColorPalette) config.ThemeSpec {
	th := config.DefaultTheme()
	th.Colors = palette
	return th
}

func seg(id string, sp ...layout.Span) layout.SegmentNode {
	return layout.SegmentNode{ID: id, Spans: sp}
}

func txt(s string, role layout.ColorRole) layout.Span {
	return layout.Span{Kind: layout.SpanText, Text: s, Role: role}
}

func TestEmitBasicRowSeparatorAndColorRoles(t *testing.T) {
	e := ansi.NewEmitter()
	th := theme(config.ColorPalette{Model: "#ff0000", Muted: "blue", Number: "42"})
	ir := layout.LayoutIR{
		Rows: []layout.RowNode{{
			Left:  []layout.SegmentNode{seg("model", txt("Opus", layout.RoleModel))},
			Right: []layout.SegmentNode{seg("cost", txt("$0.35", layout.RoleNumber))},
		}},
	}
	out, err := e.Emit(ir, th, 40)
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	s := string(out)
	if !strings.HasSuffix(s, "\n") {
		t.Errorf("output must end with newline, got %q", s)
	}
	if got := plain(strings.TrimSuffix(s, "\n")); got != "Opus"+strings.Repeat(" ", 40-len("Opus")-len("$0.35"))+"$0.35" {
		t.Errorf("right-aligned row mismatch:\n got %q\nwant %q", got, "Opus"+strings.Repeat(" ", 40-len("Opus")-len("$0.35"))+"$0.35")
	}
	for want, code := range map[string]string{
		"truecolor #ff0000": "\x1b[38;2;255;0;0m",
		"256-color 42":      "\x1b[38;5;42m",
	} {
		if !strings.Contains(s, code) {
			t.Errorf("expected %s code %q in %q", want, code, s)
		}
	}
	// Every opened SGR must be reset: count opens (SGR sequences that are not
	// a reset) against resets. renderSpans may add one trailing reset after the
	// last span, hence the tolerance of one.
	opens := strings.Count(s, "\x1b[") - strings.Count(s, "\x1b[0m")
	resets := strings.Count(s, "\x1b[0m")
	if resets < opens || resets > opens+1 {
		t.Errorf("unbalanced SGR: %d colour opens but %d resets in %q", opens, resets, s)
	}
}

func TestEmitSeparatorBetweenSegmentsAndDefaultSeparator(t *testing.T) {
	e := ansi.NewEmitter()
	th := config.DefaultTheme()
	ir := layout.LayoutIR{
		Rows: []layout.RowNode{{
			Left: []layout.SegmentNode{
				seg("a", txt("A", layout.RoleDefault)),
				seg("b", txt("B", layout.RoleDefault)),
			},
		}},
	}
	out, _ := e.Emit(ir, th, 40)
	got := plain(string(out))
	// Default (non-ascii icons) separator is the box-drawing vertical bar.
	if !strings.Contains(got, "A │ B") && !strings.Contains(got, th.Separator) {
		t.Errorf("expected default separator between segments, got %q", got)
	}

	// An explicit IR separator wins over the theme default.
	ir.Separator = " / "
	out, _ = e.Emit(ir, th, 40)
	if got := plain(string(out)); !strings.Contains(got, "A / B") {
		t.Errorf("IR.Separator must take precedence, got %q", got)
	}
}

func TestEmitEmptyRowsAreSkippedAndEmptyIRYieldsNil(t *testing.T) {
	e := ansi.NewEmitter()
	th := config.DefaultTheme()
	out, err := e.Emit(layout.LayoutIR{Rows: []layout.RowNode{{}, {}}}, th, 80)
	if err != nil || out != nil {
		t.Errorf("empty IR must yield (nil, nil), got (%q, %v)", out, err)
	}
	ir := layout.LayoutIR{Rows: []layout.RowNode{
		{},
		{Left: []layout.SegmentNode{seg("x", txt("X", layout.RoleDefault))}},
		// A segment whose only span sanitizes to empty is dropped as well.
		{Left: []layout.SegmentNode{seg("y", txt("\x1b[2J", layout.RoleDefault))}},
	}}
	out, _ = e.Emit(ir, th, 80)
	if got := string(out); got != "X\n" {
		t.Errorf("expected only the non-empty row, got %q", got)
	}
}

func TestEmitNoticeAppendsWarnLineAndIsSanitized(t *testing.T) {
	e := ansi.NewEmitter()
	th := theme(config.ColorPalette{Warn: "#00ff00"})
	ir := layout.LayoutIR{
		Notice: "Config error\x1b]0;pwned\x07, using defaults.",
		Rows:   []layout.RowNode{{Left: []layout.SegmentNode{seg("m", txt("M", layout.RoleDefault))}}},
	}
	out, _ := e.Emit(ir, th, 80)
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines (row + notice), got %d: %q", len(lines), lines)
	}
	if !strings.HasPrefix(plain(lines[1]), "⚠ ") {
		t.Errorf("notice must carry the warning prefix, got %q", plain(lines[1]))
	}
	if strings.Contains(lines[1], "\x1b]0;") {
		t.Errorf("notice must be sanitized of OSC sequences, got %q", lines[1])
	}
	if !strings.Contains(lines[1], "\x1b[38;2;0;255;0m") {
		t.Errorf("notice must use the warn color, got %q", lines[1])
	}

	// ASCII icon mode swaps both the prefix and the separator.
	th.Icons = "ascii"
	out, _ = e.Emit(ir, th, 80)
	lines = strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if !strings.HasPrefix(plain(lines[1]), "! ") {
		t.Errorf("ascii icons must use '!' notice prefix, got %q", plain(lines[1]))
	}
}

func TestEmitWidthTruncationWithCJKAndGraphemes(t *testing.T) {
	e := ansi.NewEmitter()
	th := config.DefaultTheme()

	// Exactly at budget: no ellipsis.
	out, _ := e.Emit(layout.LayoutIR{Rows: []layout.RowNode{{Left: []layout.SegmentNode{seg("p", txt("abcdef", layout.RoleDefault))}}}}, th, 6)
	if got := plain(strings.TrimSuffix(string(out), "\n")); got != "abcdef" {
		t.Errorf("at-budget string must not be truncated, got %q", got)
	}

	// Over budget: truncate to budget-1 visible columns + "…".
	out, _ = e.Emit(layout.LayoutIR{Rows: []layout.RowNode{{Left: []layout.SegmentNode{seg("p", txt("abcdefgh", layout.RoleDefault))}}}}, th, 6)
	if got := plain(strings.TrimSuffix(string(out), "\n")); got != "abcde…" {
		t.Errorf("over-budget string must truncate with ellipsis, got %q", got)
	}

	// CJK: each ideograph is 2 columns, so 6 columns hold 2 ideographs + ellipsis.
	out, _ = e.Emit(layout.LayoutIR{Rows: []layout.RowNode{{Left: []layout.SegmentNode{seg("p", txt("六边形分层架构", layout.RoleDefault))}}}}, th, 6)
	if got := plain(strings.TrimSuffix(string(out), "\n")); got != "六边…" {
		t.Errorf("CJK truncation must respect double width, got %q", got)
	}

	// A multi-codepoint grapheme cluster must not be split. A thumb with a skin
	// tone modifier is one grapheme (2 columns) made of two code points, so a
	// per-rune truncator would keep the base emoji and drop or misplace the
	// modifier; at width 5 (budget 4) exactly two whole clusters fit.
	for _, tc := range []struct{ in, want string }{
		{"👍🏽👍🏽👍🏽👍🏽", "👍🏽👍🏽…"},
		{"🇯🇵🇯🇵🇯🇵", "🇯🇵🇯🇵…"},
		{"e\u0301x", "e\u0301x"},
	} {
		out, _ = e.Emit(layout.LayoutIR{Rows: []layout.RowNode{{Left: []layout.SegmentNode{seg("p", txt(tc.in, layout.RoleDefault))}}}}, th, 5)
		if got := plain(strings.TrimSuffix(string(out), "\n")); got != tc.want {
			t.Errorf("grapheme truncation of %q = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEmitLeftRightStaysSingleLineWhenTooWideAndRightOnlyIsRightAligned(t *testing.T) {
	e := ansi.NewEmitter()
	th := config.DefaultTheme()

	// Single-line invariant: overflowing left + right never split into two lines;
	// they collapse and truncate within the budget.
	ir := layout.LayoutIR{Rows: []layout.RowNode{{
		Left:  []layout.SegmentNode{seg("l", txt("left-left-left", layout.RoleDefault))},
		Right: []layout.SegmentNode{seg("r", txt("right-right", layout.RoleDefault))},
	}}}
	out, _ := e.Emit(ir, th, 10)
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected single truncated line, got %d: %q", len(lines), lines)
	}
	if p := plain(lines[0]); len([]rune(p)) > 10 || !strings.HasSuffix(p, "…") {
		t.Errorf("overflowing line must truncate within 10 cols with ellipsis: %q", p)
	}

	// Right-only row is padded to the right edge.
	ir = layout.LayoutIR{Rows: []layout.RowNode{{Right: []layout.SegmentNode{seg("r", txt("12m", layout.RoleMuted))}}}}
	out, _ = e.Emit(ir, th, 10)
	if got := plain(strings.TrimSuffix(string(out), "\n")); got != strings.Repeat(" ", 7)+"12m" {
		t.Errorf("right-only row must be right-aligned, got %q", got)
	}
}

func TestEmitSanitizesUntrustedTextAndControlChars(t *testing.T) {
	e := ansi.NewEmitter()
	th := config.DefaultTheme()
	hostile := "evil\x1b[31mred\x1b[0m\nINJECTED\x07\b\u202ehoax"
	out, _ := e.Emit(layout.LayoutIR{Rows: []layout.RowNode{{Left: []layout.SegmentNode{seg("p", txt(hostile, layout.RoleDefault))}}}}, th, 80)
	s := string(out)
	if strings.Contains(s, "\x1b[31m") {
		t.Errorf("must strip injected SGR from untrusted text, got %q", s)
	}
	// Control characters are dropped (not escaped) so no extra line, bell or cursor
	// move can be forged; the surrounding text is kept on the single original line.
	if strings.Count(s, "\n") != 1 || !strings.HasSuffix(s, "\n") {
		t.Errorf("untrusted newline must not create a second output line, got %q", s)
	}
	if strings.ContainsAny(s, "\x07\b") {
		t.Errorf("must drop bell/backspace control characters, got %q", s)
	}
	if strings.Contains(s, "\u202e") {
		t.Errorf("must drop BiDi override characters, got %q", s)
	}
	if got := plain(strings.TrimSuffix(s, "\n")); got != "evilredINJECTEDhoax" {
		t.Errorf("remaining visible text mismatch: got %q", got)
	}
}

func TestEmitHyperlinkAllowlistAndInjection(t *testing.T) {
	e := ansi.NewEmitter()
	th := config.DefaultTheme()
	link := func(url string) layout.LayoutIR {
		return layout.LayoutIR{Rows: []layout.RowNode{{Left: []layout.SegmentNode{
			seg("proj", layout.Span{Kind: layout.SpanLink, Text: "proj", Role: layout.RoleProject, URL: url}),
		}}}}
	}

	// file: and https: are allowed and emitted as OSC-8.
	for _, url := range []string{"file:///home/me/proj", "https://github.com/FlameMida/agent-hud"} {
		out, _ := e.Emit(link(url), th, 80)
		if !strings.Contains(string(out), "\x1b]8;;"+url+"\x07") {
			t.Errorf("expected OSC-8 hyperlink for %q, got %q", url, out)
		}
	}

	// Everything else is refused: the label still renders, but as plain text.
	for _, url := range []string{"http://insecure.example", "javascript:alert(1)", "ftp://x", "filex:evil", ""} {
		out, _ := e.Emit(link(url), th, 80)
		if strings.Contains(string(out), "\x1b]8;") {
			t.Errorf("URL %q must not produce a hyperlink, got %q", url, out)
		}
		if got := plain(string(out)); got != "proj\n" {
			t.Errorf("URL %q: label must still render as plain text, got %q", url, got)
		}
	}

	// Scheme smuggling via a control character ("ht\x07tp:") must not become "http:".
	out, _ := e.Emit(link("ht\x07tp://evil.example"), th, 80)
	if strings.Contains(string(out), "\x1b]8;") {
		t.Errorf("control-char scheme smuggling must be refused, got %q", out)
	}
	// An allowed scheme followed by a forged OSC-8 sequence: SanitizeURL fails
	// closed on any control or BiDi character, rejecting the entire URL and
	// emitting only the plain label.
	const smuggled = "https://good.example\x1b]8;;https://evil.example\x07"
	out, _ = e.Emit(link(smuggled), th, 80)
	got := string(out)
	if strings.Contains(got, "\x1b]8;") || strings.Contains(got, "evil") {
		t.Errorf("a URL with control sequences must not produce a hyperlink, got %q", got)
	}
	if p := plain(got); p != "proj\n" {
		t.Errorf("rejected smuggled URL must still render plain label, got %q", p)
	}
	if ansi.SanitizeURL(smuggled) != "" {
		t.Errorf("SanitizeURL must fail closed on control sequences, got %q", ansi.SanitizeURL(smuggled))
	}
}

func TestEmitBoldAndZeroWidthBudget(t *testing.T) {
	e := ansi.NewEmitter()
	th := theme(config.ColorPalette{Model: "#010203"})

	// Bold + color composes into a single SGR: 1;<fg>.
	boldModel := layout.Span{Kind: layout.SpanText, Text: "B", Role: layout.RoleModel, Bold: true}
	out, _ := e.Emit(layout.LayoutIR{Rows: []layout.RowNode{{Left: []layout.SegmentNode{seg("m", boldModel)}}}}, th, 10)
	if !strings.Contains(string(out), "\x1b[1;38;2;1;2;3m") {
		t.Errorf("bold+truecolor must emit combined SGR, got %q", out)
	}

	// Unknown/unparseable color yields no color code; bold alone still emits \x1b[1m.
	th = theme(config.ColorPalette{Model: "not-a-color"})
	out, _ = e.Emit(layout.LayoutIR{Rows: []layout.RowNode{{Left: []layout.SegmentNode{seg("m", boldModel)}}}}, th, 10)
	if !strings.Contains(string(out), "\x1b[1m") || strings.Contains(string(out), "38;") {
		t.Errorf("invalid color must degrade to bold-only, got %q", out)
	}

	// widthBudget <= 0 disables truncation and joins left/right with DefaultMinGap.
	ir := layout.LayoutIR{Rows: []layout.RowNode{{
		Left:  []layout.SegmentNode{seg("l", txt("left", layout.RoleDefault))},
		Right: []layout.SegmentNode{seg("r", txt("right", layout.RoleDefault))},
	}}}
	out, _ = e.Emit(ir, config.DefaultTheme(), 0)
	want := "left" + strings.Repeat(" ", config.DefaultMinGap) + "right"
	if got := plain(strings.TrimSuffix(string(out), "\n")); got != want {
		t.Errorf("zero budget must join left/right with DefaultMinGap spaces and no truncation, got %q want %q", got, want)
	}
}
