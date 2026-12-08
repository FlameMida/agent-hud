package uitree_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestUiTreeVersionGatedColAndLegacyWrapFallback(t *testing.T) {
	e := uitree.NewEmitter()
	theme := config.DefaultTheme()
	baseIR := layout.LayoutIR{
		Separator: " │ ",
		Notice:    "Config error, using defaults.",
		Rows: []layout.RowNode{
			{
				Left: []layout.SegmentNode{
					{ID: "model", Spans: []layout.Span{{Kind: layout.SpanText, Text: "GPT-5.4", Role: layout.RoleModel, Bold: true}}},
				},
				Right: []layout.SegmentNode{
					{ID: "cost", Spans: []layout.Span{{Kind: layout.SpanText, Text: "$0.35", Role: layout.RoleNumber}}},
				},
			},
			{
				Left: []layout.SegmentNode{
					{ID: "quota", Spans: []layout.Span{{Kind: layout.SpanText, Text: "5h 42%", Role: layout.RoleOK}}},
				},
			},
		},
	}

	// 1. Codex 0.174.0 release -> root "col" with gap=0, row 0 has justify="between" with 2 child rows, notice present.
	ir174 := baseIR
	ir174.HostVersion = "0.174.0"
	raw174, err := e.Emit(ir174, theme, 120)
	if err != nil {
		t.Fatalf("Emit 0.174.0 failed: %v", err)
	}
	var root174 map[string]any
	if err := json.Unmarshal(raw174, &root174); err != nil {
		t.Fatalf("invalid json: %v (%s)", err, string(raw174))
	}
	if root174["type"] != "col" {
		t.Fatalf("0.174.0 root type = %v, want col; json=%s", root174["type"], string(raw174))
	}
	props, _ := root174["props"].(map[string]any)
	if gap, ok := props["gap"].(float64); !ok || gap != 0 {
		t.Fatalf("0.174.0 col props.gap = %v, want 0", props)
	}
	children, _ := root174["children"].([]any)
	if len(children) != 3 {
		t.Fatalf("0.174.0 col children len = %d, want 3 (2 rows + notice)", len(children))
	}
	row0, _ := children[0].(map[string]any)
	row0Props, _ := row0["props"].(map[string]any)
	if row0["type"] != "row" || row0Props["justify"] != "between" {
		t.Fatalf("row0 = %+v, want row with justify=between", row0)
	}
	row0Kids, _ := row0["children"].([]any)
	if len(row0Kids) != 2 {
		t.Fatalf("row0 children len = %d, want 2 (leftRow + rightRow)", len(row0Kids))
	}
	if !strings.Contains(string(raw174), "Config error, using defaults.") {
		t.Fatalf("0.174.0 missing Notice text: %s", string(raw174))
	}

	// 2. Legacy / pre-release / empty versions -> root "row" (wrap="wrap"), NEVER emits "col".
	for _, ver := range []string{"0.174.0-alpha.1", "0.173.9", ""} {
		irOld := baseIR
		irOld.HostVersion = ver
		raw, err := e.Emit(irOld, theme, 120)
		if err != nil {
			t.Fatalf("Emit(%q) failed: %v", ver, err)
		}
		var root map[string]any
		if err := json.Unmarshal(raw, &root); err != nil {
			t.Fatalf("Emit(%q) invalid json: %v", ver, err)
		}
		if root["type"] != "row" {
			t.Fatalf("version %q root type = %v, want row; json=%s", ver, root["type"], string(raw))
		}
		p, _ := root["props"].(map[string]any)
		if p["wrap"] != "wrap" {
			t.Fatalf("version %q root wrap = %v, want wrap", ver, p["wrap"])
		}
		if strings.Contains(string(raw), `"type":"col"`) {
			t.Fatalf("version %q must never emit col: %s", ver, string(raw))
		}
		if !strings.Contains(string(raw), "Config error, using defaults.") {
			t.Fatalf("version %q missing Notice text: %s", ver, string(raw))
		}
	}

	// SupportsCol boundary checks.
	for _, okVer := range []string{"0.174.0", "0.174.1", "0.175.0-alpha.1", "1.0.0"} {
		if !uitree.SupportsCol(okVer) {
			t.Fatalf("SupportsCol(%q) = false, want true", okVer)
		}
	}
	for _, badVer := range []string{"", "0.173.9", "0.174.0-rc.1", "dev"} {
		if uitree.SupportsCol(badVer) {
			t.Fatalf("SupportsCol(%q) = true, want false", badVer)
		}
	}
}

func TestUiTreeThemeAdaptiveAndExplicitColorOverrides(t *testing.T) {
	e := uitree.NewEmitter()
	ir := layout.LayoutIR{
		HostVersion: "0.174.0",
		Separator:   " │ ",
		Rows: []layout.RowNode{
			{
				Left: []layout.SegmentNode{
					{ID: "model", Spans: []layout.Span{{Kind: layout.SpanText, Text: "GPT-5.4", Role: layout.RoleModel}}},
					{ID: "project", Spans: []layout.Span{{Kind: layout.SpanText, Text: "agent-hud", Role: layout.RoleProject}}},
					{ID: "git", Spans: []layout.Span{{Kind: layout.SpanText, Text: "main", Role: layout.RoleGit}}},
					{ID: "ok", Spans: []layout.Span{{Kind: layout.SpanText, Text: "READY", Role: layout.RoleOK}}},
					{ID: "muted", Spans: []layout.Span{{Kind: layout.SpanText, Text: "14m", Role: layout.RoleMuted}}},
				},
			},
		},
	}

	// Default theme -> Codex native semantic colors.
	rawDefault, err := e.Emit(ir, config.DefaultTheme(), 120)
	if err != nil {
		t.Fatalf("default Emit err: %v", err)
	}
	sDefault := string(rawDefault)
	for _, want := range []string{`"status-model"`, `"status-path"`, `"status-branch"`, `"status-metadata"`, `"green"`} {
		if !strings.Contains(sDefault, want) {
			t.Fatalf("default theme missing semantic color %s in %s", want, sDefault)
		}
	}

	// Explicit user overrides (deviating from DefaultTheme()) -> #RRGGBB passthrough & bright_*/256 conversion to valid #RRGGBB.
	customTheme := config.DefaultTheme()
	customTheme.Colors.Model = "#FF5500"
	customTheme.Colors.Git = "bright_green" // default Git is "magenta", so this is a real override
	customTheme.Colors.Muted = "245"

	rawCustom, err := e.Emit(ir, customTheme, 120)
	if err != nil {
		t.Fatalf("custom Emit err: %v", err)
	}
	sCustom := string(rawCustom)
	if !strings.Contains(sCustom, `"#FF5500"`) {
		t.Fatalf("custom theme missing #FF5500 in %s", sCustom)
	}
	if !strings.Contains(sCustom, `"status-path"`) {
		t.Fatalf("unmodified Project slot should remain semantic status-path in %s", sCustom)
	}
	if strings.Contains(sCustom, `"bright_green"`) || strings.Contains(sCustom, `"245"`) {
		t.Fatalf("custom theme leaked unsupported Codex color names: %s", sCustom)
	}
	// Verify every color string in the output is a valid Codex color.
	colors := collectAllColors(t, rawCustom)
	for _, c := range colors {
		if !isValidCodexColor(c) {
			t.Fatalf("emitted invalid Codex color %q in %s", c, sCustom)
		}
	}
	// Model (#FF5500), Git (bright_green -> #55FF55), and Muted (245 -> #8A8A8A) yield 3 hex overrides.
	hexCount := 0
	for _, c := range colors {
		if strings.HasPrefix(c, "#") && len(c) == 7 {
			hexCount++
		}
	}
	if hexCount < 3 {
		t.Fatalf("expected >= 3 hex colors for model/git/muted overrides, got %v", colors)
	}
}

func TestUiTreeLinkGuardSanitizationAndHardLimits(t *testing.T) {
	e := uitree.NewEmitter()

	// Build a hostile + huge IR (> 300 segments, > 30 KiB text, file:// link, https:// link, ESC + BiDi injection).
	segs := []layout.SegmentNode{
		{
			ID: "project",
			Spans: []layout.Span{
				{Kind: layout.SpanLink, Text: "agent-hud", URL: "file:///Users/maverick/agent-hud", Role: layout.RoleProject},
			},
		},
		{
			ID: "pr",
			Spans: []layout.Span{
				{Kind: layout.SpanLink, Text: "PR #42", URL: "https://example.com/pr/42", Role: layout.RoleAccent},
			},
		},
		{
			ID: "dirty",
			Spans: []layout.Span{
				{Kind: layout.SpanText, Text: "safe\x1b[2J\x1b]52;c;YQ==\x07\u202ebranch", Role: layout.RoleGit},
			},
		},
	}
	for i := 0; i < 320; i++ {
		segs = append(segs, layout.SegmentNode{
			ID: fmt.Sprintf("custom:c%d", i),
			Spans: []layout.Span{
				{Kind: layout.SpanText, Text: fmt.Sprintf("seg-%03d-%s", i, strings.Repeat("x", 110)), Role: layout.RoleNumber},
			},
		})
	}

	ir := layout.LayoutIR{
		HostVersion: "0.174.0",
		Separator:   " │ ",
		Rows:        []layout.RowNode{{Left: segs}},
	}

	raw, err := e.Emit(ir, config.DefaultTheme(), 120)
	if err != nil {
		t.Fatalf("Emit huge hostile IR failed: %v", err)
	}
	s := string(raw)

	// 1. file:// link downgraded to text; https:// link preserved.
	if strings.Contains(s, "file:///") {
		t.Fatalf("file:// URL must never be emitted as Codex link: %s", s[:min(len(s), 600)])
	}
	if !strings.Contains(s, `"type":"link"`) || !strings.Contains(s, `"https://example.com/pr/42"`) {
		t.Fatalf("https:// link should be preserved: %s", s[:min(len(s), 600)])
	}

	// 2. Sanitization: no ESC, BEL, or BiDi override.
	if strings.ContainsAny(s, "\x1b\x07") || strings.ContainsRune(s, '\u202e') {
		t.Fatalf("control or BiDi characters leaked into UiTree JSON")
	}
	if !strings.Contains(s, "safebranch") {
		t.Fatalf("sanitized benign text missing in %s", s[:min(len(s), 600)])
	}

	// 3. All four Codex hard ceilings mathematically respected.
	stats, err := uitree.MeasureTree(raw)
	if err != nil {
		t.Fatalf("MeasureTree failed: %v", err)
	}
	if stats.JSONBytes == 0 || stats.JSONBytes > uitree.MaxJSONBytes {
		t.Fatalf("JSONBytes = %d, want 1..%d", stats.JSONBytes, uitree.MaxJSONBytes)
	}
	if stats.NonNullNodes == 0 || stats.NonNullNodes > uitree.MaxNodes {
		t.Fatalf("NonNullNodes = %d, want 1..%d", stats.NonNullNodes, uitree.MaxNodes)
	}
	if stats.MaxDepth > uitree.MaxDepth {
		t.Fatalf("MaxDepth = %d, want <= %d", stats.MaxDepth, uitree.MaxDepth)
	}
	if stats.LeafUTF8Bytes > uitree.MaxLeafUTF8Bytes {
		t.Fatalf("LeafUTF8Bytes = %d, want <= %d", stats.LeafUTF8Bytes, uitree.MaxLeafUTF8Bytes)
	}
}

func TestUiTreeReviewEdgeCases(t *testing.T) {
	e := uitree.NewEmitter()

	// 1. SemVer build metadata with hyphen ("0.174.0+build-1") MUST return true; empty prerelease ("0.174.0-") MUST return false.
	if !uitree.SupportsCol("0.174.0+build-1") {
		t.Fatalf("SupportsCol(0.174.0+build-1) = false, want true")
	}
	for _, bad := range []string{"0.174.0-", "+0.+174.+0", "0.174.0+"} {
		if uitree.SupportsCol(bad) {
			t.Fatalf("SupportsCol(%q) = true, want false", bad)
		}
	}

	// 2. R2-H4: Single-child wrapper descent when 20 x 4KiB https links exceed 64KiB JSON
	//    must trim links inside the row rather than collapsing the entire styled tree to a plain string!
	var linkSegs []layout.SegmentNode
	for i := 0; i < 20; i++ {
		href := fmt.Sprintf("https://example.com/item/%02d/%s", i, strings.Repeat("a", 4000))
		linkSegs = append(linkSegs, layout.SegmentNode{
			ID: fmt.Sprintf("l%d", i),
			Spans: []layout.Span{
				{Kind: layout.SpanLink, Text: fmt.Sprintf("L%d", i), URL: href, Role: layout.RoleAccent},
			},
		})
	}
	hugeLinksIR := layout.LayoutIR{
		HostVersion: "0.174.0",
		Separator:   " │ ",
		Rows: []layout.RowNode{
			{
				Left:  linkSegs,
				Right: []layout.SegmentNode{{ID: "r", Spans: []layout.Span{{Kind: layout.SpanText, Text: "$1.00"}}}},
			},
			{
				Left: []layout.SegmentNode{{ID: "r2", Spans: []layout.Span{{Kind: layout.SpanText, Text: "row2"}}}},
			},
		},
	}
	rawLinks, err := e.Emit(hugeLinksIR, config.DefaultTheme(), 120)
	if err != nil {
		t.Fatalf("Emit hugeLinksIR failed: %v", err)
	}
	var parsedLinks map[string]any
	if err := json.Unmarshal(rawLinks, &parsedLinks); err != nil {
		t.Fatalf("hugeLinksIR collapsed to plain string instead of trimming structured tree: %s", string(rawLinks[:min(len(rawLinks), 200)]))
	}
	statsLinks, err := uitree.MeasureTree(rawLinks)
	if err != nil || statsLinks.JSONBytes > uitree.MaxJSONBytes || statsLinks.NonNullNodes > uitree.MaxNodes {
		t.Fatalf("hugeLinksIR stats out of bounds: %+v err=%v", statsLinks, err)
	}

	// 3. R2-M4: URL security guard (reject empty hostname https://:8080/x, userinfo https://a@b.com, whitespace; allow http://; strip U+2028/U+2029).
	urlIR := layout.LayoutIR{
		HostVersion: "0.174.0",
		Rows: []layout.RowNode{
			{
				Left: []layout.SegmentNode{
					{ID: "u1", Spans: []layout.Span{{Kind: layout.SpanLink, Text: "emptyhost", URL: "https://:8080/x"}}},
					{ID: "u2", Spans: []layout.Span{{Kind: layout.SpanLink, Text: "userinfo", URL: "https://github.com@evil.com/pr"}}},
					{ID: "u3", Spans: []layout.Span{{Kind: layout.SpanLink, Text: "space", URL: "https://example.com/a b"}}},
					{ID: "u4", Spans: []layout.Span{{Kind: layout.SpanLink, Text: "httpok", URL: "http://localhost:8080/ok"}}},
					{ID: "u5", Spans: []layout.Span{{Kind: layout.SpanText, Text: "line\u2028sep\u2029clean"}}},
				},
			},
		},
	}
	rawURL, _ := e.Emit(urlIR, config.DefaultTheme(), 120)
	sURL := string(rawURL)
	for _, blocked := range []string{"https://:8080/x", "github.com@evil.com", "https://example.com/a b"} {
		if strings.Contains(sURL, blocked) {
			t.Fatalf("unsafe URL %q must not be emitted as link: %s", blocked, sURL)
		}
	}
	if !strings.Contains(sURL, `"http://localhost:8080/ok"`) {
		t.Fatalf("valid http:// link should be preserved: %s", sURL)
	}
	if strings.ContainsRune(sURL, '\u2028') || strings.ContainsRune(sURL, '\u2029') {
		t.Fatalf("Unicode line/paragraph separators leaked: %s", sURL)
	}

	// 4. Empty IR -> null; Right-only row -> justify="end".
	rawEmpty, _ := e.Emit(layout.LayoutIR{}, config.DefaultTheme(), 120)
	if string(rawEmpty) != "null" {
		t.Fatalf("empty IR = %q, want null", string(rawEmpty))
	}
	rawRight, _ := e.Emit(layout.LayoutIR{
		Rows: []layout.RowNode{{Right: []layout.SegmentNode{{ID: "c", Spans: []layout.Span{{Kind: layout.SpanText, Text: "$0.10"}}}}}},
	}, config.DefaultTheme(), 120)
	if !strings.Contains(string(rawRight), `"justify":"end"`) {
		t.Fatalf("Right-only row missing justify=end: %s", string(rawRight))
	}
}

func collectAllColors(t *testing.T, raw []byte) []string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var out []string
	var walk func(any)
	walk = func(node any) {
		m, ok := node.(map[string]any)
		if !ok {
			return
		}
		if p, ok := m["props"].(map[string]any); ok {
			if c, ok := p["color"].(string); ok && c != "" {
				out = append(out, c)
			}
		}
		if kids, ok := m["children"].([]any); ok {
			for _, k := range kids {
				walk(k)
			}
		}
	}
	walk(v)
	return out
}

func isValidCodexColor(c string) bool {
	validNamed := map[string]bool{
		"primary": true, "surface": true, "accent": true,
		"black": true, "red": true, "green": true, "yellow": true,
		"blue": true, "magenta": true, "cyan": true, "white": true,
		"status-model": true, "status-path": true, "status-branch": true,
		"status-state": true, "status-usage": true, "status-limit": true,
		"status-metadata": true, "status-mode": true, "status-thread": true,
		"status-progress": true,
	}
	if validNamed[c] {
		return true
	}
	if len(c) == 7 && c[0] == '#' {
		for _, ch := range c[1:] {
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
				return false
			}
		}
		return true
	}
	return false
}
