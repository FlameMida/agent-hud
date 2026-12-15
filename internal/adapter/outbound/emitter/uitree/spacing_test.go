package uitree_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestUiTreeSpacingUsesGap1AndTrimsOuterSpaces(t *testing.T) {
	e := uitree.NewEmitter()
	ir := layout.LayoutIR{
		HostVersion: "0.174.0",
		Separator:   " │ ",
		Rows: []layout.RowNode{
			{
				Left: []layout.SegmentNode{
					{ID: "context", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "上下文 ", Role: layout.RoleMuted},
						{Kind: layout.SpanBar, Text: "░░░░░░░░░░", Role: layout.RoleOK},
						{Kind: layout.SpanText, Text: " ", Role: layout.RoleDefault},
						{Kind: layout.SpanText, Text: "0%", Role: layout.RoleOK, Bold: true},
					}},
					{ID: "project", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "agent-hud", Role: layout.RoleProject},
					}},
				},
				Right: []layout.SegmentNode{
					{ID: "duration", Spans: []layout.Span{{Kind: layout.SpanText, Text: "0m", Role: layout.RoleMuted}}},
				},
			},
		},
	}

	raw, err := e.Emit(ir, config.DefaultTheme(), 120)
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	kids := root["children"].([]any)
	leftRow := kids[0].(map[string]any)
	leftProps := leftRow["props"].(map[string]any)
	if gap, _ := leftProps["gap"].(float64); gap != 1 {
		t.Fatalf("expected leftRow gap == 1 for ' │ ' inter-segment breathing room, got %v (json=%s)", leftProps["gap"], string(raw))
	}
	// Segment 0 ("context") has multiple runs wrapped in a gap=0 segment row preserving exact intra-segment spaces ("上下文 ", " ").
	leftKids := leftRow["children"].([]any)
	ctxSeg := leftKids[0].(map[string]any)
	ctxProps := ctxSeg["props"].(map[string]any)
	if ctxSeg["type"] != "row" || ctxProps["gap"].(float64) != 0 {
		t.Fatalf("expected multi-run context segment wrapped in row(gap=0), got %+v", ctxSeg)
	}
	if strings.Contains(string(raw), `" │ "`) {
		t.Fatalf("expected separator spaces trimmed to '│' so gap=1 adds exact single space, got: %s", string(raw))
	}
}

func TestUiTreeTwoToneBarGroupsFilledAndEmptyWithZeroGap(t *testing.T) {
	e := uitree.NewEmitter()
	ir := layout.LayoutIR{
		HostVersion: "0.174.0",
		Separator:   " │ ",
		Rows: []layout.RowNode{
			{
				Left: []layout.SegmentNode{
					{ID: "quota", Spans: []layout.Span{
						{Kind: layout.SpanText, Text: "7d ", Role: layout.RoleMuted},
						{Kind: layout.SpanBar, Text: "████", Role: layout.RoleOK},
						{Kind: layout.SpanBar, Text: "██████", Role: layout.RoleSeparator},
						{Kind: layout.SpanText, Text: " ", Role: layout.RoleDefault},
						{Kind: layout.SpanText, Text: "40%", Role: layout.RoleOK},
					}},
				},
			},
		},
	}

	raw, err := e.Emit(ir, config.DefaultTheme(), 120)
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	kids := root["children"].([]any)
	// Single-segment row: root is row(gap=1) containing [segmentRow(gap=0, [text("7d "), barRow(gap=0, [filled, empty]), text(" "), text("40%")])].
	if len(kids) != 1 {
		t.Fatalf("expected 1 segment child in row, got %d: %s", len(kids), string(raw))
	}
	segRow := kids[0].(map[string]any)
	segProps := segRow["props"].(map[string]any)
	if segRow["type"] != "row" || segProps["gap"].(float64) != 0 {
		t.Fatalf("expected segment wrapper row(gap=0), got %+v", segRow)
	}
	segKids := segRow["children"].([]any)
	barRow := segKids[1].(map[string]any)
	if barRow["type"] != "row" {
		t.Fatalf("expected bar child to be a gap=0 row, got %+v", barRow)
	}
	props, _ := barRow["props"].(map[string]any)
	if gap, _ := props["gap"].(float64); gap != 0 {
		t.Fatalf("expected two-tone bar row gap=0, got %v (json=%s)", props["gap"], string(raw))
	}
	barKids := barRow["children"].([]any)
	if len(barKids) != 2 {
		t.Fatalf("expected 2 children inside two-tone bar row (filled + empty), got %d", len(barKids))
	}
}

func TestUiTreeFourClassSeparatorsCrossGraphemeAndNoBareStringMerge(t *testing.T) {
	uiEm := uitree.NewEmitter()
	ansiEm := ansi.NewEmitter()
	theme := config.DefaultTheme()

	// 1. All 8 separator classes match ANSI logical column width with zero drift,
	//    and NO row(gap > 0) ever contains bare string children.
	seps := []struct {
		name string
		sep  string
		s1   string
		s2   string
		maxW int
	}{
		{"class3_pipe_spaces", " │ ", "A", "B", 10},
		{"class4_bare_pipe", "|", "A", "B", 10},
		{"class2_two_spaces", "  ", "A", "B", 10},
		{"class4_leading_space", " |", "A", "B", 10},
		{"class4_trailing_space", "| ", "A", "B", 10},
		{"class1_tab_zero_width", "\t", "A", "B", 10},
		{"class4_fullwidth_spaces", "\u3000|\u3000", "A", "B", 10},
		{"cross_grapheme_vs16", "\uFE0F|", "⚠", "1s", 4},
	}

	for _, tc := range seps {
		t.Run(tc.name, func(t *testing.T) {
			ir := layout.LayoutIR{
				HostVersion:  "0.174.0",
				HostWidth:    tc.maxW,
				ContentWidth: tc.maxW,
				Separator:    tc.sep,
				Rows: []layout.RowNode{{
					Left: []layout.SegmentNode{
						{ID: "s1", Spans: []layout.Span{{Kind: layout.SpanText, Text: tc.s1}}},
						{ID: "s2", Spans: []layout.Span{{Kind: layout.SpanText, Text: tc.s2}}},
					},
				}},
			}
			th := theme
			th.Separator = tc.sep
			rawUI, err := uiEm.Emit(ir, th, tc.maxW)
			if err != nil {
				t.Fatalf("UiTree Emit: %v", err)
			}
			rawANSI, err := ansiEm.Emit(ir, th, tc.maxW)
			if err != nil {
				t.Fatalf("ANSI Emit: %v", err)
			}
			ansiW := layout.MeasureVisibleWidth(layout.SanitizeText(strings.TrimSuffix(string(rawANSI), "\n")))

			var root any
			if err := json.Unmarshal(rawUI, &root); err != nil {
				t.Fatalf("invalid JSON: %v", err)
			}
			uiW := logicalUiTreeRowWidth(root)
			if uiW != ansiW {
				t.Fatalf("sep %q width drift: UiTree=%d ANSI=%d (ui=%s)", tc.sep, uiW, ansiW, string(rawUI))
			}
			if uiW > tc.maxW {
				t.Fatalf("sep %q width %d > maxW %d", tc.sep, uiW, tc.maxW)
			}

			// Verify NO row(gap > 0) contains bare string children (prevents Codex bare-string merging).
			assertNoBareStringInPositiveGapRow(t, root, string(rawUI))
		})
	}

	// 2. Intra-segment spaces ("ctx " and " 40%") preserved verbatim inside gap=0 segment row.
	ctxIR := layout.LayoutIR{
		HostVersion: "0.174.0",
		Separator:   " │ ",
		Rows: []layout.RowNode{{
			Left: []layout.SegmentNode{{
				ID: "context",
				Spans: []layout.Span{
					{Kind: layout.SpanText, Text: "ctx ", Role: layout.RoleMuted},
					{Kind: layout.SpanBar, Text: "████", Role: layout.RoleOK},
					{Kind: layout.SpanBar, Text: "░░░░░░", Role: layout.RoleSeparator},
					{Kind: layout.SpanText, Text: " ", Role: layout.RoleDefault},
					{Kind: layout.SpanText, Text: "40%", Role: layout.RoleOK},
				},
			}},
		}},
	}
	rawCtx, err := uiEm.Emit(ctxIR, theme, 80)
	if err != nil {
		t.Fatalf("ctx Emit: %v", err)
	}
	var ctxTree any
	if err := json.Unmarshal(rawCtx, &ctxTree); err != nil {
		t.Fatal(err)
	}
	if gotText := flattenUiTreeNodeText(ctxTree); gotText != "ctx ████░░░░░░ 40%" {
		t.Fatalf("intra-segment spaces altered: got %q, want \"ctx ████░░░░░░ 40%%\" (json=%s)", gotText, string(rawCtx))
	}
}

func assertNoBareStringInPositiveGapRow(t *testing.T, node any, raw string) {
	t.Helper()
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	typ, _ := m["type"].(string)
	kids, _ := m["children"].([]any)
	if typ == "row" {
		gap := 0
		if p, ok := m["props"].(map[string]any); ok {
			if g, ok := p["gap"].(float64); ok {
				gap = int(g)
			}
		}
		if gap > 0 {
			for _, k := range kids {
				if _, isStr := k.(string); isStr {
					t.Fatalf("found bare string child %q inside row(gap=%d) which Codex would merge: %s", k, gap, raw)
				}
			}
		}
	}
	for _, k := range kids {
		assertNoBareStringInPositiveGapRow(t, k, raw)
	}
}
