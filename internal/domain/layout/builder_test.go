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
	contentW := ir.ContentWidth
	if contentW <= 0 {
		contentW = widthBudget
	}
	indent := ""
	if ir.PaddingLeft > 0 {
		indent = strings.Repeat(" ", ir.PaddingLeft)
	}
	var lines []string
	for _, row := range ir.Rows {
		left := joinPlain(row.Left, sep)
		right := joinPlain(row.Right, sep)
		if left == "" && right == "" {
			continue
		}
		if right == "" {
			lines = append(lines, indent+left)
			continue
		}
		if left == "" {
			lines = append(lines, indent+right)
			continue
		}
		if ir.AlignMode == "flow" {
			lines = append(lines, indent+left+sep+right)
			continue
		}
		leftW := layout.MeasureVisibleWidth(left)
		rightW := layout.MeasureVisibleWidth(right)
		gap := row.MinGap
		if gap < 1 {
			gap = 1
		}
		if contentW > 0 && leftW+rightW+gap <= contentW {
			gap = contentW - leftW - rightW
		}
		lines = append(lines, indent+left+strings.Repeat(" ", gap)+right)
	}
	return lines
}

func joinPlain(segs []layout.SegmentNode, sep string) string {
	var sb strings.Builder
	var prev layout.SegmentNode
	hasPrev := false
	for _, s := range segs {
		var segBuf strings.Builder
		for _, sp := range s.Spans {
			if sp.Capsule && sp.Text != "" {
				segBuf.WriteString("[" + sp.Text + "]")
			} else {
				segBuf.WriteString(sp.Text)
			}
		}
		if segBuf.Len() > 0 {
			if hasPrev {
				sb.WriteString(layout.InterSegmentSeparator(prev, s, sep, false))
			}
			sb.WriteString(segBuf.String())
			prev = s
			hasPrev = true
		}
	}
	return sb.String()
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
	prof.ExplicitWideRows = true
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

	// 1. Wide (120 cols): single row right-aligned inside ContentWidth (116) with left margin (2) -> 118 <= 120, and empty row 2 collapsed.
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
	if gotW := layout.MeasureVisibleWidth(wideLines[0]); gotW != 118 {
		t.Errorf("wide right-aligned line width = %d, want 118 (padL=2 + contentW=116, padR=2) (line=%q)", gotW, wideLines[0])
	}

	// 2. Narrow (75 cols): single-line progressive degradation (NEVER splits into 2 lines), width <= 73 <= 75.
	irNarrow := b.Build(state, prof, 75)
	if len(irNarrow.Rows) != 1 {
		t.Fatalf("expected single-line narrow LayoutIR (zero splitting), got %d rows", len(irNarrow.Rows))
	}
	narrowLines := renderPlainRows(irNarrow, 75)
	if len(narrowLines) != 1 {
		t.Fatalf("expected 1 single line at 75 cols (no wrapping/splitting), got %d: %q", len(narrowLines), narrowLines)
	}
	for i, line := range narrowLines {
		if w := layout.MeasureVisibleWidth(line); w > 75 {
			t.Errorf("narrow line %d width %d exceeds budget 75: %q", i, w, line)
		}
	}
}

func TestRenderSpeedWideCompactASCIIAndEstimatedCostPrefix(t *testing.T) {
	b := layout.NewBuilder(nil)

	makeProf := func(icons string, breakpoint int) config.Profile {
		prof, _ := config.PresetProfile("full")
		prof.Layout.Rows = []config.RowSpec{
			{Left: []string{"speed", "cost"}},
		}
		prof.ExplicitWideRows = true
		prof.Layout.Narrow = config.NarrowSpec{Breakpoint: breakpoint}
		prof.Theme.Icons = icons
		prof.Cost.Enabled = boolPtrT03(true)
		return prof
	}

	// 1. Wide Unicode: unified rate · avg (zero HUD TTFT) + estimated cost ~ prefix.
	stFull := hud.CanonicalState{
		HostID: "pi",
		Speed: &hud.SpeedInfo{
			CurrentTokSec:     68,
			CurrentProvenance: hud.SpeedProvenanceMeasured,
			SessionAvgTokSec:  54,
			SampleCount:       3,
			TTFTMs:            1200,
			TTFTProvenance:    hud.SpeedProvenanceMeasured,
		},
		Cost: &hud.CostInfo{
			SessionUSD: 0.48,
			HasSession: true,
			Estimated:  true,
		},
	}
	irWide := b.Build(stFull, makeProf("unicode", 80), 120)
	lineWide := strings.Join(renderPlainRows(irWide, 120), "\n")
	if !strings.Contains(lineWide, "⚡ 68 tok/s · avg 54") || strings.Contains(lineWide, "TTFT") {
		t.Errorf("wide Unicode speed mismatch: %q", lineWide)
	}
	if !strings.Contains(lineWide, "~$0.48") {
		t.Errorf("estimated cost missing ~ prefix: %q", lineWide)
	}

	// 2. Wide ASCII with estimated speed (zero HUD TTFT).
	stEst := stFull
	spEst := *stFull.Speed
	spEst.CurrentProvenance = hud.SpeedProvenanceEstimated
	spEst.TTFTProvenance = hud.SpeedProvenanceEstimated
	stEst.Speed = &spEst
	irASCII := b.Build(stEst, makeProf("ascii", 80), 120)
	lineASCII := strings.Join(renderPlainRows(irASCII, 120), "\n")
	if !strings.Contains(lineASCII, "~68 tok/s . avg 54") || strings.Contains(lineASCII, "TTFT") {
		t.Errorf("wide ASCII estimated speed mismatch: %q", lineASCII)
	}

	// 3. Agy (unavailable TTFT) + SampleCount < 2 -> omits both TTFT and avg.
	stAgy := hud.CanonicalState{
		HostID: "agy",
		Speed: &hud.SpeedInfo{
			CurrentTokSec:     68,
			CurrentProvenance: hud.SpeedProvenanceMeasured,
			SessionAvgTokSec:  68,
			SampleCount:       1,
			TTFTMs:            0,
			TTFTProvenance:    hud.SpeedProvenanceUnavailable,
		},
	}
	irAgy := b.Build(stAgy, makeProf("unicode", 80), 120)
	lineAgy := strings.Join(renderPlainRows(irAgy, 120), "\n")
	if strings.Contains(lineAgy, "TTFT") || strings.Contains(lineAgy, "avg") || !strings.Contains(lineAgy, "⚡ 68 tok/s") {
		t.Errorf("Agy/SampleCount<2 speed should omit TTFT & avg: %q", lineAgy)
	}

	// 4. Tiny (<76) OR overflow L4 compact -> shows ONLY short rate (⚡ 68/s).
	irNarrow := b.Build(stFull, makeProf("unicode", 80), 60)
	lineNarrow := strings.Join(renderPlainRows(irNarrow, 60), "\n")
	if strings.Contains(lineNarrow, "TTFT") || strings.Contains(lineNarrow, "avg") || !strings.Contains(lineNarrow, "⚡ 68/s") {
		t.Errorf("tiny speed should show short rate only: %q", lineNarrow)
	}
	irCompact := b.Build(stFull, makeProf("unicode", 20), 25)
	lineCompact := strings.Join(renderPlainRows(irCompact, 25), "\n")
	if strings.Contains(lineCompact, "TTFT") || strings.Contains(lineCompact, "avg") || !strings.Contains(lineCompact, "⚡ 68/s") {
		t.Errorf("compact speed should show short rate only: %q", lineCompact)
	}

	// 5. Built-in minimal/zen NEVER activate speed; no-quota compact wide activates speed on Row 2 right (per final-hud-v8 H:917-929),
	//    while subscription compact wide (with quota) does not; narrow full retains bottom right speed.
	for _, presetName := range []string{"minimal", "zen"} {
		p, _ := config.PresetProfile(presetName)
		irPreset := b.Build(stFull, p, 120)
		for _, r := range irPreset.Rows {
			for _, seg := range append(append([]layout.SegmentNode(nil), r.Left...), r.Right...) {
				if seg.ID == "speed" {
					t.Errorf("preset %q unexpectedly activated speed segment", presetName)
				}
			}
		}
	}
	compProf, _ := config.PresetProfile("compact")
	irCompNoQuota := b.Build(stFull, compProf, 120)
	foundCompSpeed := false
	for _, r := range irCompNoQuota.Rows {
		for _, seg := range r.Right {
			if seg.ID == "speed" {
				foundCompSpeed = true
			}
		}
	}
	if !foundCompSpeed {
		t.Errorf("no-quota compact wide preset should display speed on Row 2 right per prototype")
	}
	stWithQuota := stFull
	stWithQuota.Quotas = []hud.QuotaBucket{{ID: "5h", Ratio: hud.MetricRatio{UsedPct: 40, HasPct: true}}}
	irCompWithQuota := b.Build(stWithQuota, compProf, 120)
	for _, r := range irCompWithQuota.Rows {
		for _, seg := range append(append([]layout.SegmentNode(nil), r.Left...), r.Right...) {
			if seg.ID == "speed" {
				t.Errorf("single-family subscription compact wide preset should not display speed")
			}
		}
	}
	fullProf, _ := config.PresetProfile("full")
	irFullNarrow := b.Build(stFull, fullProf, 80)
	foundSpeed := false
	for _, r := range irFullNarrow.Rows {
		for _, seg := range append(append([]layout.SegmentNode(nil), r.Left...), r.Right...) {
			if seg.ID == "speed" {
				foundSpeed = true
			}
		}
	}
	if !foundSpeed {
		t.Errorf("narrow 'full' preset should retain bottom right-anchored speed")
	}
}
