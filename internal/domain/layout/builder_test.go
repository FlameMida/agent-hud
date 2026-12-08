package layout_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func renderPlainRows(ir layout.LayoutIR, widthBudget int) []string {
	sep := ir.Separator
	if sep == "" {
		sep = " │ "
	}
	var lines []string
	for _, row := range ir.Rows {
		left := joinPlain(row.Left, sep)
		right := joinPlain(row.Right, sep)
		if left == "" && right == "" {
			continue
		}
		if right == "" {
			lines = append(lines, layout.TruncateVisible(left, widthBudget, "…"))
			continue
		}
		leftW := layout.MeasureVisibleWidth(left)
		rightW := layout.MeasureVisibleWidth(right)
		if widthBudget > 0 && leftW+1+rightW <= widthBudget {
			lines = append(lines, left+strings.Repeat(" ", widthBudget-leftW-rightW)+right)
		} else {
			lines = append(lines, layout.TruncateVisible(left, widthBudget, "…"))
			lines = append(lines, layout.TruncateVisible(right, widthBudget, "…"))
		}
	}
	return lines
}

func joinPlain(segs []layout.SegmentNode, sep string) string {
	var parts []string
	for _, s := range segs {
		var sb strings.Builder
		for _, sp := range s.Spans {
			sb.WriteString(sp.Text)
		}
		if sb.Len() > 0 {
			parts = append(parts, sb.String())
		}
	}
	return strings.Join(parts, sep)
}

func TestTwoColumnRightAlignFallsBackOnNarrowTerminal(t *testing.T) {
	prof, err := config.PresetProfile("full")
	if err != nil {
		t.Fatalf("PresetProfile(full) failed: %v", err)
	}
	// Configure row 1 left+right (~90 visible columns total) and an empty row 3 (tools/agents/tasks all absent).
	prof.Layout.Rows = []config.RowSpec{
		{
			Left:  []string{"model", "project", "git"},
			Right: []string{"duration", "cost"},
		},
		{
			Left: []string{"tools", "agents", "tasks"},
		},
	}
	prof.Layout.Narrow = config.NarrowSpec{
		Breakpoint: 100,
	}

	state := hud.CanonicalState{
		HostID: "claude",
		Model:  hud.ModelInfo{DisplayName: "Claude Opus 4.6 Extended Preview Edition"},
		Workspace: hud.WorkspaceInfo{
			ProjectName: "agent-hud-core-ws",
		},
		Git: &hud.GitInfo{
			Branch:   "feat/hexagonal-ddd",
			Staged:   2,
			Modified: 3,
			Dirty:    true,
		},
		DurationSec: 840, // 14m
		Cost: &hud.CostInfo{
			SessionUSD: 0.48,
			HasSession: true,
			TodayUSD:   3.20,
			HasToday:   true,
		},
	}

	b := layout.NewBuilder(nil)

	// 1. Wide (120 cols): single row right-aligned to exact 120 columns, and empty row 2 collapsed.
	irWide := b.Build(state, prof, 120)
	if len(irWide.Rows) != 1 {
		t.Fatalf("expected empty row collapsed leaving 1 row at 120 cols, got %d rows", len(irWide.Rows))
	}
	if len(irWide.Rows[0].Left) == 0 || len(irWide.Rows[0].Right) == 0 {
		t.Fatalf("expected both Left and Right slots populated at 120 cols, got Left=%d Right=%d",
			len(irWide.Rows[0].Left), len(irWide.Rows[0].Right))
	}
	wideLines := renderPlainRows(irWide, 120)
	if len(wideLines) != 1 {
		t.Fatalf("expected 1 rendered line at 120 cols, got %d", len(wideLines))
	}
	if gotW := layout.MeasureVisibleWidth(wideLines[0]); gotW != 120 {
		t.Errorf("wide right-aligned line width = %d, want 120 (line=%q)", gotW, wideLines[0])
	}

	// 2. Narrow (75 cols): splits/truncates so every line <= 75 cols and empty row still collapsed.
	irNarrow := b.Build(state, prof, 75)
	if len(irNarrow.Rows) == 0 {
		t.Fatalf("expected non-empty narrow LayoutIR")
	}
	for _, r := range irNarrow.Rows {
		if len(r.Left) == 0 && len(r.Right) == 0 {
			t.Errorf("empty row should never appear in narrow LayoutIR")
		}
	}
	narrowLines := renderPlainRows(irNarrow, 75)
	if len(narrowLines) < 2 {
		t.Fatalf("expected overflowing left+right row to split at 75 cols into >=2 lines, got %d: %q", len(narrowLines), narrowLines)
	}
	for i, line := range narrowLines {
		if w := layout.MeasureVisibleWidth(line); w > 75 {
			t.Errorf("narrow line %d width %d exceeds budget 75: %q", i, w, line)
		}
	}
}
