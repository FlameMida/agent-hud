package uitree_test

import (
	"encoding/json"
	"strings"
	"testing"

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
	if gap, _ := leftProps["gap"].(float64); gap < 1 {
		t.Fatalf("expected leftRow gap >= 1 for Codex UiTree breathing room, got %v (json=%s)", leftProps["gap"], string(raw))
	}
	if strings.Contains(string(raw), `" "`) {
		t.Fatalf("expected standalone whitespace-only text children pruned when gap=1, got: %s", string(raw))
	}
	if strings.Contains(string(raw), `" │ "`) {
		t.Fatalf("expected separator spaces trimmed so gap=1 adds exact single space, got: %s", string(raw))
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
	// Expected children: [text("7d"), row(gap=0, [text("████"), text("██████")]), text("40%")]
	if len(kids) != 3 {
		t.Fatalf("expected 3 children (label, barRow, pct), got %d: %s", len(kids), string(raw))
	}
	barRow := kids[1].(map[string]any)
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
