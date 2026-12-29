package uitree

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestAdaptiveUiTreeApplyWidthAwareEllipsisWhiteBoxProtectsBottomRow(t *testing.T) {
	theme := config.DefaultTheme()

	// Build a bottom row containing mcp + sandbox + speed, filling exact effWidth.
	mcpEl, ok := segmentToElement(layout.SegmentNode{
		ID:    "mcp",
		Spans: []layout.Span{{Kind: layout.SpanText, Text: "▸ mcp:codegraph", Role: layout.RoleOK}},
	}, theme)
	if !ok {
		t.Fatal("mcp element nil")
	}
	sandboxEl, ok := segmentToElement(layout.SegmentNode{
		ID:    "sandbox",
		Spans: []layout.Span{{Kind: layout.SpanText, Text: "沙箱 ON", Role: layout.RoleOK}},
	}, theme)
	if !ok {
		t.Fatal("sandbox element nil")
	}
	speedEl, ok := segmentToElement(layout.SegmentNode{
		ID: "speed",
		Spans: []layout.Span{
			{Kind: layout.SpanText, Text: "⚡ ", Role: layout.RoleMuted},
			{Kind: layout.SpanText, Text: "92 tok/s", Role: layout.RoleNumber},
			{Kind: layout.SpanText, Text: " · avg 78", Role: layout.RoleMuted},
		},
	}, theme)
	if !ok {
		t.Fatal("speed element nil")
	}

	leftRow := &element{
		Type:     "row",
		Role:     roleSide,
		RowProps: &rowProps{Gap: 2, Wrap: "wrap"},
		Children: []uiChild{{elem: mcpEl}},
	}
	rightRow := &element{
		Type:     "row",
		Role:     roleSide,
		RowProps: &rowProps{Gap: 2, Wrap: "wrap"},
		Children: []uiChild{{elem: sandboxEl}, {elem: speedEl}},
	}
	bottomRow := &element{
		Type:     "row",
		Role:     roleRow,
		RowProps: &rowProps{Gap: 2, Justify: "between", Wrap: "wrap"},
		Children: []uiChild{{elem: leftRow}, {elem: rightRow}},
	}

	effWidth := logicalElemWidth(bottomRow)
	applyWidthAwareEllipsis(bottomRow, "…", effWidth)

	if w := logicalElemWidth(bottomRow); w > effWidth {
		t.Fatalf("after applyWidthAwareEllipsis, width=%d > effWidth=%d", w, effWidth)
	}
	flat := collectPlainText(bottomRow)
	if !strings.Contains(flat, "沙箱 ON") {
		t.Errorf("applyWidthAwareEllipsis damaged sandbox status: %q", flat)
	}
	if !strings.Contains(flat, "92 tok/s") || !strings.Contains(flat, "avg 78") {
		t.Errorf("applyWidthAwareEllipsis truncated speed numeric rate: %q", flat)
	}
	if !strings.Contains(flat, "…") {
		t.Errorf("expected ellipsis placed on lower-priority non-core segment: %q", flat)
	}
}
