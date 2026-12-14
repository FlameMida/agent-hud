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

	// Explicit user overrides via Profile.EffectiveTheme() -> #RRGGBB passthrough & bright_*/256 conversion to valid #RRGGBB.
	customProf, _ := config.PresetProfile("full")
	customProf.Theme.Colors.Model = "#FF5500"
	customProf.Theme.Colors.Git = "bright_green"
	customProf.Theme.Colors.Muted = "245"
	customTheme := customProf.EffectiveTheme()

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

func TestUiTreeExplicitColorMaskSameHexOverrideAndCapsulePlainLink(t *testing.T) {
	e := uitree.NewEmitter()
	ir := layout.LayoutIR{
		HostVersion: "0.174.0",
		Separator:   " │ ",
		Rows: []layout.RowNode{{
			Left: []layout.SegmentNode{
				{ID: "model", Spans: []layout.Span{{Kind: layout.SpanText, Text: "Opus 4.6", Role: layout.RoleModel, Bold: true, Capsule: true}}},
				{ID: "project", Spans: []layout.Span{{Kind: layout.SpanLink, Text: "~/w/MDM", URL: "file:///Users/maverick/w/MDM", Role: layout.RoleProject}}},
				{ID: "git", Spans: []layout.Span{{Kind: layout.SpanText, Text: "main", Role: layout.RoleGit}}},
			},
		}},
	}

	// 1. Default unset theme -> semantic Codex colors + capsule degrades to bold "[Opus 4.6]" + file:// plain text.
	fullProf, _ := config.PresetProfile("full")
	rawDef, err := e.Emit(ir, fullProf.EffectiveTheme(), 120)
	if err != nil {
		t.Fatalf("default Emit: %v", err)
	}
	sDef := string(rawDef)
	if !strings.Contains(sDef, `"status-model"`) || !strings.Contains(sDef, `"status-path"`) || !strings.Contains(sDef, `"status-branch"`) {
		t.Fatalf("unset theme must emit Codex semantic colors, got: %s", sDef)
	}
	if !strings.Contains(sDef, `"[Opus 4.6]"`) || !strings.Contains(sDef, `"weight":"bold"`) {
		t.Fatalf("capsule span must degrade to bold [text], got: %s", sDef)
	}
	if strings.Contains(sDef, "file://") || strings.Contains(sDef, `"background"`) {
		t.Fatalf("Codex UiTree must never emit file:// or background: %s", sDef)
	}

	// 2. Explicit theme.name="default" -> emits R5 TrueColor #RRGGBB (not semantic status-*).
	expDefProf := config.CloneProfile(fullProf)
	expDefProf.Theme.Name = "default"
	rawExpDef, err := e.Emit(ir, expDefProf.EffectiveTheme(), 120)
	if err != nil {
		t.Fatalf("explicit default Emit: %v", err)
	}
	sExpDef := string(rawExpDef)
	if !strings.Contains(sExpDef, `"#7AA2F7"`) || !strings.Contains(sExpDef, `"#73DACA"`) {
		t.Fatalf("explicit theme.name=default must emit R5 #RRGGBB hexes, got: %s", sExpDef)
	}

	// 3. Explicit same-hex single-slot override theme.colors.model="#7aa2f7": ONLY model emits #7AA2F7, others stay semantic!
	sameHexProf := config.CloneProfile(fullProf)
	sameHexProf.Theme.Colors.Model = "#7aa2f7"
	rawSameHex, err := e.Emit(ir, sameHexProf.EffectiveTheme(), 120)
	if err != nil {
		t.Fatalf("same-hex Emit: %v", err)
	}
	sSameHex := string(rawSameHex)
	if !strings.Contains(sSameHex, `"#7AA2F7"`) {
		t.Fatalf("same-hex model override must emit #7AA2F7, got: %s", sSameHex)
	}
	if !strings.Contains(sSameHex, `"status-path"`) || !strings.Contains(sSameHex, `"status-branch"`) {
		t.Fatalf("non-overridden slots must remain semantic colors, got: %s", sSameHex)
	}

	// 4. Negative widthBudget -> "null".
	rawNeg, err := e.Emit(ir, fullProf.EffectiveTheme(), -1)
	if err != nil || string(rawNeg) != "null" {
		t.Fatalf("widthBudget=-1 expected null, got %q err=%v", string(rawNeg), err)
	}
}

func TestUiTreeNoticeWidthClipAnd259NodeWidthAwareLimits(t *testing.T) {
	e := uitree.NewEmitter()
	theme := config.DefaultTheme()

	// 1. Notice clipped to <= 8 cols both via ContentWidth=8 and manual IR(ContentWidth=0, widthBudget=8).
	longNotice := "Config error, using defaults. Type /agent-hud to fix config."
	for _, tc := range []struct {
		name string
		ir   layout.LayoutIR
		wb   int
	}{
		{"ContentWidth=8", layout.LayoutIR{HostVersion: "0.174.0", HostWidth: 8, ContentWidth: 8, Notice: longNotice}, 8},
		{"Manual ContentWidth=0 widthBudget=8", layout.LayoutIR{HostVersion: "0.174.0", Notice: longNotice}, 8},
	} {
		raw, err := e.Emit(tc.ir, theme, tc.wb)
		if err != nil {
			t.Fatalf("%s Emit: %v", tc.name, err)
		}
		var tree any
		if err := json.Unmarshal(raw, &tree); err != nil {
			t.Fatalf("%s invalid JSON: %v", tc.name, err)
		}
		w := logicalUiTreeMaxRowWidth(tree)
		if w == 0 || w > 8 {
			t.Fatalf("%s Notice logical width = %d, want 1..8 (json=%s)", tc.name, w, string(raw))
		}
	}

	// 2. 86 rows x exact 8 cols (containing ZWJ family emoji) = 259 nodes > 256:
	// must satisfy all 4 hard limits, zero orphan separators, ellipsis on true last surviving row,
	// intact emoji (valid UTF-8 & no partial ZWJ), and last row logical width <= 8!
	rows := make([]layout.RowNode, 86)
	for i := range rows {
		rows[i] = layout.RowNode{
			Left: []layout.SegmentNode{{
				ID: fmt.Sprintf("r%d", i),
				Spans: []layout.Span{{
					Kind: layout.SpanText,
					Text: "123456👨‍👩‍👧‍👦", // 6 + 2 = 8 cols
					Role: layout.RoleModel,
				}},
			}},
		}
	}
	bigIR := layout.LayoutIR{
		HostVersion:  "0.174.0",
		HostWidth:    8,
		ContentWidth: 8,
		Separator:    " │ ",
		Rows:         rows,
	}
	rawBig, err := e.Emit(bigIR, theme, 8)
	if err != nil {
		t.Fatalf("259-node Emit: %v", err)
	}
	stats, err := uitree.MeasureTree(rawBig)
	if err != nil {
		t.Fatalf("MeasureTree: %v", err)
	}
	if stats.JSONBytes > uitree.MaxJSONBytes || stats.NonNullNodes > uitree.MaxNodes ||
		stats.MaxDepth > uitree.MaxDepth || stats.LeafUTF8Bytes > uitree.MaxLeafUTF8Bytes {
		t.Fatalf("259-node stats exceeded hard limits: %+v", stats)
	}
	var rootObj map[string]any
	if err := json.Unmarshal(rawBig, &rootObj); err != nil {
		t.Fatalf("expected structured UiTree, got: %s", string(rawBig))
	}
	kids, _ := rootObj["children"].([]any)
	if len(kids) == 0 {
		t.Fatalf("expected non-empty surviving rows")
	}
	lastRow := kids[len(kids)-1]
	lastRowText := flattenUiTreeNodeText(lastRow)
	if !strings.HasSuffix(lastRowText, "…") {
		t.Fatalf("expected ellipsis at true end of last surviving row, got %q", lastRowText)
	}
	if strings.Contains(lastRowText, "\u200d") {
		t.Fatalf("ZWJ emoji was torn in last row: %q", lastRowText)
	}
	if w := logicalUiTreeRowWidth(lastRow); w > 8 {
		t.Fatalf("last surviving row with ellipsis exceeded 8 cols: w=%d text=%q (json=%s)", w, lastRowText, string(rawBig))
	}

	// 3. Legacy version <0.174.0 must NEVER emit "col".
	legacyIR := bigIR
	legacyIR.HostVersion = "0.173.9"
	rawLeg, err := e.Emit(legacyIR, theme, 8)
	if err != nil {
		t.Fatalf("legacy Emit: %v", err)
	}
	if strings.Contains(string(rawLeg), `"type":"col"`) {
		t.Fatalf("legacy <0.174.0 must never emit col: %s", string(rawLeg[:min(len(rawLeg), 300)]))
	}
}

func flattenUiTreeNodeText(node any) string {
	switch v := node.(type) {
	case string:
		return v
	case map[string]any:
		var sb strings.Builder
		if kids, ok := v["children"].([]any); ok {
			for _, k := range kids {
				sb.WriteString(flattenUiTreeNodeText(k))
			}
		}
		return sb.String()
	default:
		return ""
	}
}

func logicalUiTreeRowWidth(node any) int {
	switch v := node.(type) {
	case string:
		return layout.MeasureVisibleWidth(v)
	case map[string]any:
		typ, _ := v["type"].(string)
		kids, _ := v["children"].([]any)
		if typ == "row" {
			gap := 0
			if p, ok := v["props"].(map[string]any); ok {
				if g, ok := p["gap"].(float64); ok {
					gap = int(g)
				}
			}
			total := 0
			for i, k := range kids {
				if i > 0 {
					total += gap
				}
				total += logicalUiTreeRowWidth(k)
			}
			return total
		}
		if typ == "col" {
			best := 0
			for _, k := range kids {
				if w := logicalUiTreeRowWidth(k); w > best {
					best = w
				}
			}
			return best
		}
		// text / link / etc.: concatenate children text without gap.
		return layout.MeasureVisibleWidth(flattenUiTreeNodeText(v))
	default:
		return 0
	}
}

func logicalUiTreeMaxRowWidth(node any) int {
	return logicalUiTreeRowWidth(node)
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
			if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') && (ch < 'A' || ch > 'F') {
				return false
			}
		}
		return true
	}
	return false
}

func TestUiTreeSingleSurvivingMultiSpanSegmentEllipsisFitsEffWidth(t *testing.T) {
	e := uitree.NewEmitter()
	theme := config.DefaultTheme()

	// Construct 90 rows where EVERY row is a legal 8-col single multi-span roleSegment
	// ("12345678" width 8 + "\u200B" width 0 = 8 cols).
	// When >256 nodes triggers pruning, the last surviving row has otherW=8, availForLeaf=0 < ellW=1:
	// dropLastLeafOrRow refuses to enter roleSegment, so fallback must flatten and fit <= 8 cols!
	rows := make([]layout.RowNode, 90)
	for i := range rows {
		rows[i] = layout.RowNode{
			Left: []layout.SegmentNode{{
				ID: fmt.Sprintf("ctx%d", i),
				Spans: []layout.Span{
					{Kind: layout.SpanText, Text: "12345678", Role: layout.RoleModel},
					{Kind: layout.SpanText, Text: "\u200B", Role: layout.RoleNumber},
				},
			}},
		}
	}
	ir := layout.LayoutIR{
		HostVersion:  "0.174.0",
		HostWidth:    8,
		ContentWidth: 8,
		Separator:    " │ ",
		Rows:         rows,
	}
	raw, err := e.Emit(ir, theme, 8)
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	stats, err := uitree.MeasureTree(raw)
	if err != nil {
		t.Fatalf("MeasureTree: %v", err)
	}
	if stats.JSONBytes > uitree.MaxJSONBytes || stats.NonNullNodes > uitree.MaxNodes ||
		stats.MaxDepth > uitree.MaxDepth || stats.LeafUTF8Bytes > uitree.MaxLeafUTF8Bytes {
		t.Fatalf("hard limits exceeded: %+v", stats)
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if maxW := logicalUiTreeMaxRowWidth(tree); maxW > 8 {
		t.Fatalf("single surviving multi-span segment with ellipsis exceeded effWidth 8: maxRowWidth=%d json=%s", maxW, string(raw))
	}
	if !strings.Contains(string(raw), `"1234567…"`) {
		t.Fatalf("expected flattened 8-col ellipsis \"1234567…\" on last surviving row, got: %s", string(raw))
	}
}
