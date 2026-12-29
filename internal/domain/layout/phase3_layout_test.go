package layout_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

type multiLocaleStubTranslator struct{}

func (multiLocaleStubTranslator) ResolveLocale(requested string, _ map[string]string) string {
	if requested == "" || requested == "auto" {
		return "en"
	}
	return requested
}

func (m multiLocaleStubTranslator) Text(locale, key string, _ map[string]any) string {
	dict := map[string]map[string]string{
		"en": {
			"hud.status.ready": "READY", "hud.status.working": "WORKING", "hud.status.confirm": "CONFIRM",
			"hud.ctx": "ctx", "hud.q5h": "5h", "hud.q7d": "7d", "hud.cache": "cache", "hud.tok": "tok",
			"hud.agents": "agents", "hud.tasks": "tasks", "hud.sandbox": "sandbox", "hud.today": "Today", "hud.week": "Week",
		},
		"zh-CN": {
			"hud.status.ready": "就绪", "hud.status.working": "运行中", "hud.status.confirm": "待确认",
			"hud.ctx": "ctx", "hud.q5h": "5h", "hud.q7d": "7d", "hud.cache": "缓存", "hud.tok": "令牌",
			"hud.agents": "子代理", "hud.tasks": "任务", "hud.sandbox": "沙箱", "hud.today": "今日", "hud.week": "本周",
		},
		"zh-TW": {
			"hud.status.ready": "就緒", "hud.status.working": "執行中", "hud.status.confirm": "待確認",
			"hud.ctx": "ctx", "hud.q5h": "5h", "hud.q7d": "7d", "hud.cache": "快取", "hud.tok": "權杖",
			"hud.agents": "子代理", "hud.tasks": "任務", "hud.sandbox": "沙箱", "hud.today": "今日", "hud.week": "本週",
		},
		"ja": {
			"hud.status.ready": "待機", "hud.status.working": "実行中", "hud.status.confirm": "承認待ち",
			"hud.ctx": "ctx", "hud.q5h": "5h", "hud.q7d": "7d", "hud.cache": "キャッシュ", "hud.tok": "トークン",
			"hud.agents": "サブ", "hud.tasks": "タスク", "hud.sandbox": "隔離", "hud.today": "今日", "hud.week": "今週",
		},
		"ko": {
			"hud.status.ready": "대기", "hud.status.working": "실행중", "hud.status.confirm": "승인대기",
			"hud.ctx": "ctx", "hud.q5h": "5h", "hud.q7d": "7d", "hud.cache": "캐시", "hud.tok": "토큰",
			"hud.agents": "에이전트", "hud.tasks": "작업", "hud.sandbox": "샌드박스", "hud.today": "오늘", "hud.week": "이번주",
		},
	}
	if tbl, ok := dict[locale]; ok {
		if v, ok := tbl[key]; ok {
			return v
		}
	}
	return key
}

func (m multiLocaleStubTranslator) HUD(locale, hudLocale, key string, data map[string]any) string {
	eff := locale
	if hudLocale != "" && hudLocale != "inherit" {
		eff = hudLocale
	}
	return m.Text(eff, key, data)
}

func renderIRRowPlain(row layout.RowNode, sep, alignMode string) string {
	joinSegs := func(segs []layout.SegmentNode) string {
		var sb strings.Builder
		for i, s := range segs {
			if i > 0 {
				sb.WriteString(layout.InterSegmentSeparator(segs[i-1], s, sep, false))
			}
			for _, sp := range s.Spans {
				if sp.Capsule && sp.Text != "" {
					sb.WriteString("[" + sp.Text + "]")
				} else {
					sb.WriteString(sp.Text)
				}
			}
		}
		return sb.String()
	}
	l := joinSegs(row.Left)
	r := joinSegs(row.Right)
	if l != "" && r != "" {
		if alignMode == "flow" {
			return l + sep + r
		}
		gap := row.MinGap
		if gap < 1 {
			gap = 1
		}
		return l + strings.Repeat(" ", gap) + r
	}
	return l + r
}

func findSeg(row layout.RowNode, id string) (layout.SegmentNode, bool) {
	for _, s := range row.Left {
		if s.ID == id {
			return s, true
		}
	}
	for _, s := range row.Right {
		if s.ID == id {
			return s, true
		}
	}
	return layout.SegmentNode{}, false
}

func segText(seg layout.SegmentNode) string {
	var sb strings.Builder
	for _, sp := range seg.Spans {
		sb.WriteString(sp.Text)
	}
	return sb.String()
}

func TestBuilderWideRow1DynamicPathBudgetAndL2GitTrigger(t *testing.T) {
	prof, err := config.PresetProfile("full")
	if err != nil {
		t.Fatal(err)
	}
	prof.Layout.Rows = []config.RowSpec{
		{
			Left:  []string{"status", "model", "context", "project", "git"},
			Right: []string{"duration", "cost"},
		},
	}
	prof.ExplicitWideRows = true
	prof.Theme.Separator = " │ "
	prof.Layout.Narrow.Breakpoint = 80
	prof.Layout.PaddingLeft = intP(2)
	prof.Layout.PaddingRight = intP(2)
	prof.Layout.MinGap = intP(4)
	prof.Cost.Enabled = boolPtrT03(true)
	prof.Layout.Path = config.PathSpec{Style: "full", MaxLength: intP(40)}
	prof.Metrics.Modules = map[string]config.MetricDisplaySpec{
		"context": {ValueFormat: "percent", BarStyle: "bar", BarWidth: 10},
	}

	state := hud.CanonicalState{
		HostID: "claude",
		Status: hud.AgentStatus{State: "ready"},
		Model:  hud.ModelInfo{DisplayName: "Opus 4.6"},
		Context: hud.MetricRatio{
			UsedPct: 40, HasPct: true,
		},
		Workspace: hud.WorkspaceInfo{
			HomeDir:       "/Users/maverick",
			ProjectDir:    "/Users/maverick/workspace/company/apps/MDM",
			ExtraDirCount: 2,
		},
		Git: &hud.GitInfo{
			Branch:     "feat/layout",
			Modified:   4,
			AddedLines: 12,
			DelLines:   3,
			Dirty:      true,
		},
		DurationSec: 840, // 14m
		Cost:        &hud.CostInfo{SessionUSD: 0.48, HasSession: true},
	}

	b := layout.NewBuilder(multiLocaleStubTranslator{})

	// 140 cols (contentW=136): full 28-col path preserved + full Git.
	ir140 := b.Build(state, prof, 140)
	if ir140.HostWidth != 140 || ir140.ContentWidth != 136 || len(ir140.Rows) != 1 {
		t.Fatalf("140 cols IR geometry = host:%d content:%d rows:%d", ir140.HostWidth, ir140.ContentWidth, len(ir140.Rows))
	}
	proj140, _ := findSeg(ir140.Rows[0], "project")
	if proj140.Spans[0].Text != "~/workspace/company/apps/MDM" {
		t.Errorf("140 cols path = %q, want ~/workspace/company/apps/MDM", proj140.Spans[0].Text)
	}
	git140, _ := findSeg(ir140.Rows[0], "git")
	if !strings.Contains(segText(git140), "[!4]") || !strings.Contains(segText(git140), "+12") {
		t.Errorf("140 cols git = %q, want full git badges/diff", segText(git140))
	}

	// 102 cols (contentW=98, minus 10 cols from silent ready): availPathCols=18 -> left-to-right stop at "~/w/c/apps/MDM" (14 cols), full Git preserved.
	ir102 := b.Build(state, prof, 102)
	if ir102.ContentWidth != 98 || len(ir102.Rows) != 1 {
		t.Fatalf("102 cols IR geometry = content:%d rows:%d", ir102.ContentWidth, len(ir102.Rows))
	}
	proj102, _ := findSeg(ir102.Rows[0], "project")
	if proj102.Spans[0].Text != "~/w/c/apps/MDM" {
		t.Errorf("102 cols path = %q, want ~/w/c/apps/MDM", proj102.Spans[0].Text)
	}
	git102, _ := findSeg(ir102.Rows[0], "git")
	if !strings.Contains(segText(git102), "[!4]") || !strings.Contains(segText(git102), "+12") {
		t.Errorf("102 cols git = %q, want full git preserved", segText(git102))
	}
	w102 := layout.MeasureVisibleWidth(renderIRRowPlain(ir102.Rows[0], ir102.Separator, ir102.AlignMode))
	if w102 != 94 || w102 > 98 {
		t.Errorf("102 cols row width = %d, want 94 <= 98", w102)
	}

	// 88 cols (contentW=84): availPathCols=4 < 8 -> guards 8-col floor, escalates L2 Git -> "⎇ feat/layout*", re-runs L1 -> "~/w/c/apps/MDM" (83 <= 84).
	ir88 := b.Build(state, prof, 88)
	if ir88.ContentWidth != 84 || len(ir88.Rows) != 1 {
		t.Fatalf("88 cols IR geometry = content:%d rows:%d", ir88.ContentWidth, len(ir88.Rows))
	}
	proj88, _ := findSeg(ir88.Rows[0], "project")
	if proj88.Spans[0].Text != "~/w/c/apps/MDM" {
		t.Errorf("88 cols path = %q, want ~/w/c/apps/MDM", proj88.Spans[0].Text)
	}
	git88, _ := findSeg(ir88.Rows[0], "git")
	if segText(git88) != "⎇ feat/layout*" {
		t.Errorf("88 cols git = %q, want '⎇ feat/layout*'", segText(git88))
	}
	w88 := layout.MeasureVisibleWidth(renderIRRowPlain(ir88.Rows[0], ir88.Separator, ir88.AlignMode))
	if w88 != 83 || w88 > 84 {
		t.Errorf("88 cols row width = %d, want 83 <= 84", w88)
	}
}

func TestBuilderMarginShrinkDeterministicAndExtremeNarrowCoreAllocation(t *testing.T) {
	b := layout.NewBuilder(multiLocaleStubTranslator{})
	prof, _ := config.PresetProfile("full")
	state := hud.CanonicalState{
		HostID: "claude",
		Status: hud.AgentStatus{State: "working"},
		Model:  hud.ModelInfo{DisplayName: "Claude Opus 4.6 Extended Preview Edition"},
		Context: hud.MetricRatio{
			Used: 120_000, Limit: 200_000, HasLimit: true, UsedPct: 60, HasPct: true,
		},
		Workspace:   hud.WorkspaceInfo{HomeDir: "/Users/maverick", ProjectDir: "/Users/maverick/workspace/agent-hud"},
		Git:         &hud.GitInfo{Branch: "feat/hud-v2", Dirty: true},
		DurationSec: 840,
		Cost:        &hud.CostInfo{SessionUSD: 1.25, HasSession: true},
	}

	// Negative widthBudget -> empty IR.
	irNeg := b.Build(state, prof, -1)
	if len(irNeg.Rows) != 0 || irNeg.HostWidth != -1 {
		t.Fatalf("widthBudget=-1 expected empty IR with HostWidth=-1, got %+v", irNeg)
	}

	// Default narrow 1/1 (<110) and wide 2/2 (>=110) convergence at 20, 21, 22, 23, 24, 100, 110.
	symCases := []struct {
		host, padL, padR, content int
	}{
		{20, 0, 0, 20},
		{21, 1, 0, 20},
		{22, 1, 1, 20},
		{23, 1, 1, 21},
		{24, 1, 1, 22},
		{100, 1, 1, 98},
		{110, 2, 2, 106},
	}
	for _, tc := range symCases {
		ir := b.Build(state, prof, tc.host)
		if ir.PaddingLeft != tc.padL || ir.PaddingRight != tc.padR || ir.ContentWidth != tc.content {
			t.Errorf("default adaptive pad @ %d: got pad=%d/%d content=%d, want pad=%d/%d content=%d",
				tc.host, ir.PaddingLeft, ir.PaddingRight, ir.ContentWidth, tc.padL, tc.padR, tc.content)
		}
	}

	// Asymmetric 6/1 convergence at 24 and 100.
	asymProf := config.CloneProfile(prof)
	asymProf.Layout.PaddingLeft = intP(6)
	asymProf.Layout.PaddingRight = intP(1)
	irA24 := b.Build(state, asymProf, 24)
	if irA24.PaddingLeft != 3 || irA24.PaddingRight != 1 || irA24.ContentWidth != 20 {
		t.Errorf("asym 6/1 @ 24: got pad=%d/%d content=%d, want 3/1 content=20", irA24.PaddingLeft, irA24.PaddingRight, irA24.ContentWidth)
	}
	irA100 := b.Build(state, asymProf, 100)
	if irA100.PaddingLeft != 6 || irA100.PaddingRight != 1 || irA100.ContentWidth != 93 {
		t.Errorf("asym 6/1 @ 100: got pad=%d/%d content=%d, want 6/1 content=93", irA100.PaddingLeft, irA100.PaddingRight, irA100.ContentWidth)
	}

	// Extreme narrow 1, 2, 8, 10, 12, 13, 16, and 45 cols: explicit single row has zero overflow and zero row splitting.
	singleRowProf := config.CloneProfile(prof)
	singleRowProf.Layout.Rows = []config.RowSpec{
		{
			Left:  []string{"status", "model", "context", "project", "git"},
			Right: []string{"duration", "cost"},
		},
	}
	singleRowProf.ExplicitWideRows = true
	for _, w := range []int{1, 2, 8, 10, 12, 13, 16, 45} {
		ir := b.Build(state, singleRowProf, w)
		if len(ir.Rows) != 1 {
			t.Errorf("width=%d expected 1 single row (no splitting), got %d rows", w, len(ir.Rows))
		}
		plain := renderIRRowPlain(ir.Rows[0], ir.Separator, ir.AlignMode)
		pw := layout.MeasureVisibleWidth(plain)
		if pw == 0 || pw > ir.ContentWidth || pw+ir.PaddingLeft+ir.PaddingRight > w {
			t.Errorf("width=%d overflow/empty: plain=%q pw=%d contentW=%d pad=%d/%d",
				w, plain, pw, ir.ContentWidth, ir.PaddingLeft, ir.PaddingRight)
		}
		if w == 45 {
			if _, ok := findSeg(ir.Rows[0], "context"); !ok {
				t.Errorf("45 cols should retain context segment")
			}
			if _, ok := findSeg(ir.Rows[0], "model"); !ok {
				t.Errorf("45 cols should retain model segment")
			}
		}
	}

	// Cross-segment VS16 separator guard: ⚠ + "\uFE0F|" + 1s at 4 cols must stay <= 4 cols.
	vsProf := config.CloneProfile(prof)
	vsProf.Layout.Rows = []config.RowSpec{{Left: []string{"custom:a", "duration"}}}
	vsProf.ExplicitWideRows = true
	vsProf.Layout.PaddingLeft = intP(0)
	vsProf.Layout.PaddingRight = intP(0)
	vsProf.Theme.Separator = "\uFE0F|"
	vsState := hud.CanonicalState{
		HostID:      "claude",
		DurationSec: 1,
		Custom:      map[string]string{"a": "⚠"},
	}
	irVS := b.Build(vsState, vsProf, 4)
	if irVS.Separator != "|" {
		t.Fatalf("Builder did not sanitize separator: got %q, want |", irVS.Separator)
	}
	if len(irVS.Rows) != 1 {
		t.Fatalf("expected 1 row for VS16 guard, got %d", len(irVS.Rows))
	}
	vsPlain := renderIRRowPlain(irVS.Rows[0], irVS.Separator, irVS.AlignMode)
	if w := layout.MeasureVisibleWidth(vsPlain); w > 4 {
		t.Fatalf("VS16 cross-segment width = %d > 4 (%q)", w, vsPlain)
	}
}

func TestBuilderFiveLanguages80ColFourBucketsL5bAnd76ColCacheBoundary(t *testing.T) {
	b := layout.NewBuilder(multiLocaleStubTranslator{})

	makeLoadedState := func(estimatedSpeed bool) hud.CanonicalState {
		prov := hud.SpeedProvenanceMeasured
		if estimatedSpeed {
			prov = hud.SpeedProvenanceEstimated
		}
		return hud.CanonicalState{
			HostID: "agy",
			Status: hud.AgentStatus{State: "working"},
			Model:  hud.ModelInfo{DisplayName: "Gemini 4 Neon"},
			Context: hud.MetricRatio{
				Used: 400_000, Limit: 1_000_000, HasLimit: true, UsedPct: 40, HasPct: true,
			},
			Workspace: hud.WorkspaceInfo{HomeDir: "/Users/maverick", ProjectDir: "/Users/maverick/workspace/agent-hud"},
			Git:       &hud.GitInfo{Branch: "main", Dirty: true},
			Quotas: []hud.QuotaBucket{
				{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}},
				{ID: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}},
				{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}},
				{ID: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}},
			},
			Tokens: &hud.TokenStats{
				Total: 12345, Input: 10000, Output: 2345,
				CacheRatio: &hud.MetricRatio{UsedPct: 100, HasPct: true},
			},
			Speed: &hud.SpeedInfo{
				CurrentTokSec: 68, CurrentProvenance: prov,
				SessionAvgTokSec: 54, SampleCount: 3,
				TTFTMs: 1200, TTFTProvenance: prov,
			},
			DurationSec: 840,
			Cost:        &hud.CostInfo{SessionUSD: 0.48, HasSession: true},
			Activity:    &hud.ActivitySummary{ToolsCompleted: 4, MCPCompleted: 2, AgentsCompleted: 1},
			Agents:      &hud.AgentCounts{Running: 1, Total: 2},
			Tasks:       &hud.TaskCounts{Done: 2, Total: 4},
			MCP:         &hud.MCPInfo{ServerCount: 3},
			Env:         &hud.EnvInfo{SandboxKnown: true, SandboxOn: true, RuleFiles: 2},
			Session:     &hud.SessionMeta{Title: "Session Title"},
		}
	}

	legacyRows := []config.RowSpec{
		{Left: []string{"status", "model", "context", "project", "git"}, Right: []string{"duration", "cost"}},
		{Left: []string{"quota", "cache", "tokens"}, Right: []string{"speed"}},
		{Left: []string{"tools", "agents", "tasks", "mcp"}, Right: []string{"environment", "session"}},
	}

	locales := []string{"en", "zh-CN", "zh-TW", "ja", "ko"}
	for _, loc := range locales {
		for _, est := range []bool{false, true} {
			// A. Built-in new narrow full preset (5 rows) fits <= 78 cols (narrow pad 1/1, MinGap 2) across all 5 locales and keeps speed on bottom row.
			profNew, _ := config.PresetProfile("full")
			profNew.Locale = loc
			irNew := b.Build(makeLoadedState(est), profNew, 80)
			if len(irNew.Rows) != 5 {
				t.Fatalf("loc=%s est=%v default narrow full 80 cols rows=%d, want 5", loc, est, len(irNew.Rows))
			}
			if irNew.MinGap != 2 || irNew.ContentWidth != 78 {
				t.Fatalf("loc=%s est=%v narrow 80 geometry = minGap:%d contentW:%d, want 2/78", loc, est, irNew.MinGap, irNew.ContentWidth)
			}
			if _, ok := findSeg(irNew.Rows[4], "speed"); !ok {
				t.Fatalf("loc=%s est=%v dropped bottom row speed at 80 cols", loc, est)
			}
			for i, r := range irNew.Rows {
				pw := layout.MeasureVisibleWidth(renderIRRowPlain(r, irNew.Separator, irNew.AlignMode))
				if pw > 78 {
					t.Errorf("loc=%s est=%v narrow full row %d width=%d > 78", loc, est, i, pw)
				}
			}

			// B. Explicit 3-row fixture preserves L5b quota/speed protection and barWidth=2 non-expansion (explicit pad 2/2, minGap 4).
			prof, _ := config.PresetProfile("full")
			prof.Locale = loc
			prof.Layout.Rows = legacyRows
			prof.ExplicitWideRows = true
			prof.Layout.PaddingLeft = intP(2)
			prof.Layout.PaddingRight = intP(2)
			prof.Layout.MinGap = intP(4)
			prof.Theme.Separator = " │ "
			ir := b.Build(makeLoadedState(est), prof, 80)
			if len(ir.Rows) != 3 {
				t.Fatalf("loc=%s est=%v explicit 3-row 80 cols rows=%d, want 3", loc, est, len(ir.Rows))
			}
			row2 := ir.Rows[1]
			if _, ok := findSeg(row2, "speed"); !ok {
				t.Fatalf("loc=%s est=%v dropped Row2 right speed at 80 cols", loc, est)
			}
			if row2.MinGap != 4 {
				t.Errorf("loc=%s est=%v Row2 MinGap=%d, want 4", loc, est, row2.MinGap)
			}
			qSeg, _ := findSeg(row2, "quota")
			if !strings.Contains(segText(qSeg), "█") {
				t.Errorf("loc=%s est=%v quota primary bar missing (quota=%q)", loc, est, segText(qSeg))
			}
			for i, r := range ir.Rows {
				pw := layout.MeasureVisibleWidth(renderIRRowPlain(r, ir.Separator, ir.AlignMode))
				if pw > 76 {
					t.Errorf("loc=%s est=%v row %d width=%d > 76", loc, est, i, pw)
				}
			}

			// C. Global metrics.default.{barWidth: 2, narrowBarWidth: 20} variant: NEVER expands above 2 cells, all 5 locales keep bar!
			prof2 := config.CloneProfile(prof)
			prof2.Metrics.Default.BarWidth = 2
			prof2.Metrics.Default.NarrowBarWidth = 20
			ir2 := b.Build(makeLoadedState(est), prof2, 80)
			if len(ir2.Rows) != 3 {
				t.Fatalf("loc=%s est=%v bar2 80 cols rows=%d, want 3", loc, est, len(ir2.Rows))
			}
			qSeg2, _ := findSeg(ir2.Rows[1], "quota")
			if !strings.Contains(segText(qSeg2), "██") || strings.Contains(segText(qSeg2), "███") {
				t.Errorf("loc=%s est=%v bar2 variant should keep exact 2-cell bar (never expand), got %q", loc, est, segText(qSeg2))
			}
			if _, ok := findSeg(ir2.Rows[1], "speed"); !ok {
				t.Errorf("loc=%s est=%v bar2 variant dropped speed", loc, est)
			}
			pw2 := layout.MeasureVisibleWidth(renderIRRowPlain(ir2.Rows[1], ir2.Separator, ir2.AlignMode))
			if pw2 > 76 {
				t.Errorf("loc=%s est=%v bar2 Row2 width=%d > 76", loc, est, pw2)
			}
		}
	}

	// Boundary case (explicit 3-row): en + barWidth=2, narrowBarWidth=20 + tokens=100 + cache=1% + measured 68 tok/s -> <= 76 keeps cache & speed!
	profBound, _ := config.PresetProfile("full")
	profBound.Locale = "en"
	profBound.Layout.Rows = legacyRows
	profBound.ExplicitWideRows = true
	profBound.Layout.PaddingLeft = intP(2)
	profBound.Layout.PaddingRight = intP(2)
	profBound.Layout.MinGap = intP(4)
	profBound.Theme.Separator = " │ "
	profBound.Metrics.Default.BarWidth = 2
	profBound.Metrics.Default.NarrowBarWidth = 20
	stBound := makeLoadedState(false)
	stBound.Tokens = &hud.TokenStats{
		Total:      100,
		CacheRatio: &hud.MetricRatio{UsedPct: 1, HasPct: true},
	}
	irBound := b.Build(stBound, profBound, 80)
	if _, ok := findSeg(irBound.Rows[1], "cache"); !ok {
		t.Fatalf("76-col boundary should stop after dropping tokens and KEEP cache; row2=%q", renderIRRowPlain(irBound.Rows[1], irBound.Separator, irBound.AlignMode))
	}
	if _, ok := findSeg(irBound.Rows[1], "speed"); !ok {
		t.Fatalf("76-col boundary should KEEP speed")
	}
	wBound := layout.MeasureVisibleWidth(renderIRRowPlain(irBound.Rows[1], irBound.Separator, irBound.AlignMode))
	if wBound > 76 {
		t.Fatalf("76-col boundary Row2 width = %d > 76 (%q)", wBound, renderIRRowPlain(irBound.Rows[1], irBound.Separator, irBound.AlignMode))
	}
}

func TestApplyVerticalBudgetSevenBoundariesAndDurationDenoise(t *testing.T) {
	makeIR := func(bodyCount, top, gap int, notice string) layout.LayoutIR {
		rows := make([]layout.RowNode, bodyCount)
		for i := range rows {
			rows[i] = layout.RowNode{Left: []layout.SegmentNode{{ID: fmt.Sprintf("r%d", i), Spans: []layout.Span{{Text: "x"}}}}}
		}
		return layout.LayoutIR{Rows: rows, PaddingTop: top, RowGap: gap, Notice: notice}
	}
	hudHeight := func(ir layout.LayoutIR) int {
		blocks := len(ir.Rows)
		if strings.TrimSpace(layout.SanitizeText(ir.Notice)) != "" {
			blocks++
		}
		if blocks == 0 {
			return 0
		}
		return ir.PaddingTop + blocks + max(0, blocks-1)*ir.RowGap
	}

	// 1. H=24, 3 rows, top=1, gap=1 + Notice -> 4 lines (3 body + Notice, top=0, gap=0).
	ir1 := makeIR(3, 1, 1, "Config error")
	layout.ApplyVerticalBudget(&ir1, 24, 6, false)
	if len(ir1.Rows) != 3 || ir1.Notice == "" || ir1.PaddingTop != 0 || ir1.RowGap != 0 || hudHeight(ir1) != 4 {
		t.Errorf("case 1 failed: rows=%d notice=%q top=%d gap=%d h=%d", len(ir1.Rows), ir1.Notice, ir1.PaddingTop, ir1.RowGap, hudHeight(ir1))
	}

	// 2. H=24, 3 rows, top=1, gap=0 + Notice + ext -> 2 body + Notice + ext = 4 <= 4.
	ir2 := makeIR(3, 1, 0, "Config error")
	layout.ApplyVerticalBudget(&ir2, 24, 6, true)
	if len(ir2.Rows) != 2 || ir2.Notice == "" || ir2.PaddingTop != 0 || hudHeight(ir2)+1 != 4 {
		t.Errorf("case 2 failed: rows=%d notice=%q top=%d h+ext=%d", len(ir2.Rows), ir2.Notice, ir2.PaddingTop, hudHeight(ir2)+1)
	}

	// 3. Pi footer H=24, 1 row minimal, top=0 + ext -> keeps Row 0 + ext (total 2).
	ir3 := makeIR(1, 0, 0, "")
	layout.ApplyVerticalBudget(&ir3, 24, 6, true)
	if len(ir3.Rows) != 1 || hudHeight(ir3)+1 != 2 {
		t.Errorf("case 3 failed: rows=%d h+ext=%d", len(ir3.Rows), hudHeight(ir3)+1)
	}

	// 4. H=7, reserved=6, 3 rows + ext -> hudCapacity=0 clears HUD leaving ext only.
	ir4 := makeIR(3, 1, 0, "Config error")
	layout.ApplyVerticalBudget(&ir4, 7, 6, true)
	if len(ir4.Rows) != 0 || ir4.Notice != "" || ir4.PaddingTop != 0 || ir4.RowGap != 0 {
		t.Errorf("case 4 failed: expected cleared HUD, got %+v", ir4)
	}

	// 5. H=4, reserved=6, pure Notice + ext -> hudCapacity=0 clears HUD leaving ext only.
	ir5 := makeIR(0, 1, 0, "Config error")
	layout.ApplyVerticalBudget(&ir5, 4, 6, true)
	if len(ir5.Rows) != 0 || ir5.Notice != "" || ir5.PaddingTop != 0 {
		t.Errorf("case 5 failed: expected cleared HUD, got %+v", ir5)
	}

	// 6a. H=12, reserved=6, no Notice -> 3 body rows, top=0.
	ir6a := makeIR(3, 1, 0, "")
	layout.ApplyVerticalBudget(&ir6a, 12, 6, false)
	if len(ir6a.Rows) != 3 || ir6a.PaddingTop != 0 || hudHeight(ir6a) != 3 {
		t.Errorf("case 6a failed: rows=%d top=%d h=%d", len(ir6a.Rows), ir6a.PaddingTop, hudHeight(ir6a))
	}
	// 6b. H=12, reserved=6, with Notice -> 2 body rows + Notice = 3.
	ir6b := makeIR(3, 1, 0, "Config error")
	layout.ApplyVerticalBudget(&ir6b, 12, 6, false)
	if len(ir6b.Rows) != 2 || ir6b.Notice == "" || hudHeight(ir6b) != 3 {
		t.Errorf("case 6b failed: rows=%d notice=%q h=%d", len(ir6b.Rows), ir6b.Notice, hudHeight(ir6b))
	}
	// 6c. H=8, reserved=6, with Notice -> Row 0 + Notice = 2.
	ir6c := makeIR(3, 1, 0, "Config error")
	layout.ApplyVerticalBudget(&ir6c, 8, 6, false)
	if len(ir6c.Rows) != 1 || ir6c.Notice == "" || hudHeight(ir6c) != 2 {
		t.Errorf("case 6c failed: rows=%d notice=%q h=%d", len(ir6c.Rows), ir6c.Notice, hudHeight(ir6c))
	}

	// 7. H=24, pure Notice (bodyRows=0, top=1) -> pre-zeros PaddingTop=0, occupies 1 line.
	ir7 := makeIR(0, 1, 1, "Config error")
	layout.ApplyVerticalBudget(&ir7, 24, 6, false)
	if ir7.PaddingTop != 0 || ir7.RowGap != 0 || ir7.Notice == "" || hudHeight(ir7) != 1 {
		t.Errorf("case 7 failed: top=%d gap=%d notice=%q h=%d", ir7.PaddingTop, ir7.RowGap, ir7.Notice, hudHeight(ir7))
	}

	// Parameterized universal feasibility sweep: resultHUDLines + extRows <= targetMax, zero panic.
	for _, H := range []int{0, 1, 4, 7, 8, 12, 19, 20, 24, 40} {
		for _, res := range []int{0, 6, 8} {
			for _, body := range []int{0, 1, 2, 3, 4} {
				for _, top := range []int{0, 1, 4} {
					for _, gap := range []int{0, 1, 2} {
						for _, notice := range []string{"", "warn"} {
							for _, ext := range []bool{false, true} {
								ir := makeIR(body, top, gap, notice)
								layout.ApplyVerticalBudget(&ir, H, res, ext)
								extRows := 0
								if ext {
									extRows = 1
								}
								if H > 0 {
									var hardMax int
									if H >= 20 {
										hardMax = max(1, H-res)
									} else {
										hardMax = max(1, min(max(1, H-res), max(1, H/4)))
									}
									if hudHeight(ir)+extRows > hardMax {
										t.Fatalf("invariant violated H=%d res=%d body=%d top=%d gap=%d notice=%q ext=%v: got %d > hardMax %d",
											H, res, body, top, gap, notice, ext, hudHeight(ir)+extRows, hardMax)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// Session duration denoise: <=0s hidden, 1..59s -> Ns, >=60s -> Nm; quota ResetInSec=45 uses formatQuotaReset ("<1m").
	b := layout.NewBuilder(multiLocaleStubTranslator{})
	prof, _ := config.PresetProfile("full")
	prof.Layout.Rows = []config.RowSpec{{Left: []string{"duration", "quota"}}}
	prof.ExplicitWideRows = true
	durCases := []struct {
		sec      int64
		wantDur  string
		wantHide bool
	}{
		{0, "", true},
		{-5, "", true},
		{1, "1s", false},
		{45, "45s", false},
		{60, "1m", false},
	}
	for _, tc := range durCases {
		st := hud.CanonicalState{
			HostID:      "claude",
			DurationSec: tc.sec,
			Quotas:      []hud.QuotaBucket{{ID: "5h", Ratio: hud.MetricRatio{UsedPct: 10, HasPct: true}, ResetInSec: 45}},
		}
		ir := b.Build(st, prof, 120)
		if len(ir.Rows) != 1 {
			t.Fatalf("sec=%d expected 1 row, got %d", tc.sec, len(ir.Rows))
		}
		durSeg, hasDur := findSeg(ir.Rows[0], "duration")
		if tc.wantHide {
			if hasDur {
				t.Errorf("DurationSec=%d should hide duration segment, got %q", tc.sec, segText(durSeg))
			}
		} else {
			if !hasDur || segText(durSeg) != tc.wantDur {
				t.Errorf("DurationSec=%d got (%q, %v), want (%q, true)", tc.sec, segText(durSeg), hasDur, tc.wantDur)
			}
		}
		qSeg, _ := findSeg(ir.Rows[0], "quota")
		if !strings.Contains(segText(qSeg), " <1m") || strings.Contains(segText(qSeg), "(0m)") {
			t.Errorf("DurationSec=%d altered quota ResetInSec=45 formatting: got %q, want ' <1m'", tc.sec, segText(qSeg))
		}
	}
}

func TestWholeLineGuardSingleRightSegmentAndCrossSpanGrapheme(t *testing.T) {
	b := layout.NewBuilder(multiLocaleStubTranslator{})

	// 1. Single right-only segment on tiny contentWidth=3 must truncate rather than drop the whole row.
	profRight, _ := config.PresetProfile("full")
	profRight.Layout.PaddingLeft = intP(0)
	profRight.Layout.PaddingRight = intP(0)
	profRight.Layout.Rows = []config.RowSpec{{Right: []string{"model"}}}
	profRight.ExplicitWideRows = true
	irRight := b.Build(hud.CanonicalState{
		HostID: "claude",
		Model:  hud.ModelInfo{DisplayName: "Opus 4.6 Extra Long"},
	}, profRight, 3)
	if len(irRight.Rows) != 1 || len(irRight.Rows[0].Right) != 1 {
		t.Fatalf("single right-only segment should be truncated, not dropped: rows=%+v", irRight.Rows)
	}
	if w := layout.MeasureVisibleWidth(renderIRRowPlain(irRight.Rows[0], irRight.Separator, irRight.AlignMode)); w > 3 || w == 0 {
		t.Fatalf("single right-only segment width = %d, want 1..3 (row=%+v)", w, irRight.Rows[0])
	}

	// 2. Cross-span grapheme expansion ("⚠" width 1 + "\uFE0F" width 0 -> joined width 2) on contentWidth=1
	//    must NOT bypass truncateSegmentToBudget early return.
	profCross, _ := config.PresetProfile("full")
	profCross.Layout.PaddingLeft = intP(0)
	profCross.Layout.PaddingRight = intP(0)
	profCross.Layout.Rows = []config.RowSpec{{Left: []string{"context"}}}
	profCross.ExplicitWideRows = true
	profCross.Metrics.Default.ValueFormat = "none"
	profCross.Metrics.Default.BarStyle = "bar"
	profCross.Metrics.Default.BarWidth = 2
	profCross.Metrics.Default.NarrowBarWidth = 2
	profCross.Metrics.Default.BarFilled = "⚠"
	profCross.Metrics.Default.BarEmpty = "\uFE0F"
	irCross := b.Build(hud.CanonicalState{
		HostID:  "claude",
		Context: hud.MetricRatio{UsedPct: 50, HasPct: true},
	}, profCross, 1)
	for i, r := range irCross.Rows {
		plain := renderIRRowPlain(r, irCross.Separator, irCross.AlignMode)
		if w := layout.MeasureVisibleWidth(plain); w > 1 {
			t.Fatalf("cross-span grapheme row %d exceeded contentWidth=1: width=%d plain=%q spans=%+v", i, w, plain, r.Left)
		}
	}
}

func TestApplyVerticalBudgetZeroPaddingTopPreservesNotice(t *testing.T) {
	makeIR := func(bodyCount int) layout.LayoutIR {
		rows := make([]layout.RowNode, bodyCount)
		for i := range rows {
			rows[i] = layout.RowNode{Left: []layout.SegmentNode{{ID: fmt.Sprintf("r%d", i), Spans: []layout.Span{{Text: fmt.Sprintf("row-%d", i)}}}}}
		}
		return layout.LayoutIR{Rows: rows, PaddingTop: 0, RowGap: 0, Notice: "Config error"}
	}
	hudHeight := func(ir layout.LayoutIR) int {
		blocks := len(ir.Rows)
		if strings.TrimSpace(layout.SanitizeText(ir.Notice)) != "" {
			blocks++
		}
		if blocks == 0 {
			return 0
		}
		return ir.PaddingTop + blocks + max(0, blocks-1)*ir.RowGap
	}

	preserveCases := []struct {
		name string
		H    int
		res  int
		body int
		ext  bool
	}{
		{name: "unbounded_1row_no_ext", H: 0, res: 0, body: 1, ext: false},
		{name: "H24_1row_no_ext", H: 24, res: 6, body: 1, ext: false},
		{name: "H24_1row_with_ext", H: 24, res: 6, body: 1, ext: true},
		{name: "H24_2row_with_ext", H: 24, res: 6, body: 2, ext: true},
	}
	for _, tc := range preserveCases {
		t.Run(tc.name, func(t *testing.T) {
			ir := makeIR(tc.body)
			layout.ApplyVerticalBudget(&ir, tc.H, tc.res, tc.ext)
			if ir.Notice == "" {
				t.Errorf("%s: Notice was cleared on zero-paddingTop HUD (rows=%d)", tc.name, len(ir.Rows))
			}
			if len(ir.Rows) < 1 {
				t.Errorf("%s: expected at least 1 body row, got %d", tc.name, len(ir.Rows))
			}
		})
	}

	t.Run("short_terminal_H8_res6_1row_with_ext_respects_hardMax", func(t *testing.T) {
		ir := makeIR(1)
		layout.ApplyVerticalBudget(&ir, 8, 6, true)
		if len(ir.Rows) != 1 || ir.Notice != "" {
			t.Errorf("H=8 res=6 ext=true: got rows=%d notice=%q, want rows=1 notice=\"\"", len(ir.Rows), ir.Notice)
		}
		if got := hudHeight(ir) + 1; got > 2 {
			t.Errorf("H=8 res=6 ext=true: hudHeight+extRows = %d, want <= 2", got)
		}
	})
}
