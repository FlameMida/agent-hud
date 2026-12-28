package layout_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

type t03StubTranslator struct{}

func (t03StubTranslator) ResolveLocale(requested string, _ map[string]string) string {
	if requested == "" || requested == "auto" {
		return "en"
	}
	return requested
}

func (t03StubTranslator) Text(locale, key string, _ map[string]any) string {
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
	}
	if tbl, ok := dict[locale]; ok {
		if v, ok := tbl[key]; ok {
			return v
		}
	}
	return key
}

func (t t03StubTranslator) HUD(locale, hudLocale, key string, data map[string]any) string {
	eff := locale
	if hudLocale != "" && hudLocale != "inherit" {
		eff = hudLocale
	}
	return t.Text(eff, key, data)
}

func boolPtrT03(v bool) *bool { return &v }
func intPtrT03(v int) *int    { return &v }

func renderRowWithInterSep(row layout.RowNode, mainSep, alignMode string, ascii bool) string {
	joinSide := func(segs []layout.SegmentNode) string {
		if len(segs) == 0 {
			return ""
		}
		var sb strings.Builder
		for i, seg := range segs {
			if i > 0 {
				sb.WriteString(layout.InterSegmentSeparator(segs[i-1], seg, mainSep, ascii))
			}
			for _, sp := range seg.Spans {
				if sp.Capsule && sp.Text != "" {
					sb.WriteByte('[')
					sb.WriteString(sp.Text)
					sb.WriteByte(']')
				} else {
					sb.WriteString(sp.Text)
				}
			}
		}
		return sb.String()
	}
	l := joinSide(row.Left)
	r := joinSide(row.Right)
	if l != "" && r != "" {
		if alignMode == "flow" {
			return l + mainSep + r
		}
		gap := row.MinGap
		if gap < 1 {
			gap = 1
		}
		return l + strings.Repeat(" ", gap) + r
	}
	return l + r
}

func rowSegmentIDs(row layout.RowNode) (leftIDs, rightIDs []string) {
	for _, s := range row.Left {
		leftIDs = append(leftIDs, s.ID)
	}
	for _, s := range row.Right {
		rightIDs = append(rightIDs, s.ID)
	}
	return leftIDs, rightIDs
}

func makeMatrixState(billing, mode string) hud.CanonicalState {
	busy := mode != "idle"
	st := hud.CanonicalState{
		HostID:    "claude",
		NowUnixMs: 1_700_000_000_000,
		Status: hud.AgentStatus{
			State:     "working",
			CycleMode: "AUTO",
		},
		Model: hud.ModelInfo{
			DisplayName: "Opus 4.6",
			Effort:      "high",
		},
		Context: hud.MetricRatio{
			Used: 420_000, Limit: 1_000_000, HasLimit: true, UsedPct: 42, HasPct: true,
		},
		Workspace: hud.WorkspaceInfo{
			HomeDir:    "/Users/dev",
			ProjectDir: "/Users/dev/workspace/agent-hud",
		},
		Git: &hud.GitInfo{
			Branch:   "feat/layout-v3",
			Staged:   2,
			Modified: 3,
			Ahead:    1,
			Dirty:    true,
		},
		DurationSec: 840,
		MCP:         &hud.MCPInfo{ServerCount: 2},
		Env:         &hud.EnvInfo{SandboxKnown: false, RuleFiles: 2, HookCount: 1},
	}

	if billing == "sub_dual" {
		st.HostID = "agy"
		st.Model = hud.ModelInfo{DisplayName: "Gemini 3 Pro", Effort: "xhigh"}
		st.Env = &hud.EnvInfo{SandboxKnown: true, SandboxOn: true, RuleFiles: 2, HookCount: 1}
		st.Quotas = []hud.QuotaBucket{
			{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetText: "1h47m"},
			{ID: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetText: "4d"},
			{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 12, HasPct: true}, ResetText: "3h15m"},
			{ID: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 24, HasPct: true}, ResetText: "5d"},
		}
	} else if billing == "sub_single" {
		st.Quotas = []hud.QuotaBucket{
			{ID: "5h", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetText: "1h42m"},
			{ID: "7d", Ratio: hud.MetricRatio{UsedPct: 31, HasPct: true}, ResetText: "4d"},
		}
	}

	if busy {
		st.Tokens = &hud.TokenStats{
			Total:      142_500,
			Input:      118_000,
			Output:     24_500,
			CacheRatio: &hud.MetricRatio{UsedPct: 88, HasPct: true},
		}
		st.Speed = &hud.SpeedInfo{
			CurrentTokSec:     68,
			CurrentProvenance: hud.SpeedProvenanceMeasured,
			SessionAvgTokSec:  54,
			SampleCount:       4,
			TTFTMs:            310,
			TTFTProvenance:    hud.SpeedProvenanceMeasured,
		}
		st.Cost = &hud.CostInfo{
			SessionUSD: 0.48, HasSession: true,
			TodayUSD: 3.20, HasToday: true,
		}
		st.Tools = []hud.ToolChip{
			{ID: "t1", Name: "Bash", Target: "go test ./...", Running: true, DurationMs: 1200},
		}
		st.Activity = &hud.ActivitySummary{ToolsCompleted: 4}
		st.Agents = &hud.AgentCounts{Running: 2, Total: 3, Roles: []string{"researcher", "reviewer"}}
		st.Tasks = &hud.TaskCounts{Done: 3, Total: 5}
	} else {
		st.Status.State = "ready"
		st.Git = &hud.GitInfo{Branch: "main"}
		st.DurationSec = 60
	}

	if mode == "confirm" {
		st.Status.State = "confirm"
		st.Status.PendingCount = 1
	}
	return st
}

func TestFourPresetsWideNarrowTinyMatrixAndUnisegWidth(t *testing.T) {
	b := layout.NewBuilder(t03StubTranslator{})
	widths := []int{1, 2, 4, 8, 12, 16, 19, 20, 21, 22, 23, 24, 45, 60, 64, 75, 76, 79, 80, 81, 99, 100, 109, 110, 111, 120}
	presets := []string{"full", "compact", "minimal", "zen"}
	billings := []string{"sub_single", "sub_dual", "api_3p"}
	modes := []string{"busy", "idle", "confirm"}
	locales := []string{"en", "zh-CN"}

	// 1. Universal width & zero-dangling-separator matrix across all 4 presets x 3 billings x 3 modes x 2 locales x 26 widths.
	for _, presetName := range presets {
		for _, billing := range billings {
			for _, mode := range modes {
				st := makeMatrixState(billing, mode)
				for _, loc := range locales {
					prof, err := config.PresetProfile(presetName)
					if err != nil {
						t.Fatalf("PresetProfile(%s): %v", presetName, err)
					}
					prof.Locale = loc
					for _, w := range widths {
						ir := b.Build(st, prof, w)
						if ir.HostWidth != w {
							t.Fatalf("%s/%s/%s/%s w=%d: HostWidth=%d", presetName, billing, mode, loc, w, ir.HostWidth)
						}
						if w >= 110 {
							if ir.PaddingLeft != 2 || ir.PaddingRight != 2 || ir.MinGap != 4 {
								t.Fatalf("wide w=%d: pad=%d/%d minGap=%d, want 2/2/4", w, ir.PaddingLeft, ir.PaddingRight, ir.MinGap)
							}
						} else if w >= 22 {
							if ir.PaddingLeft != 1 || ir.PaddingRight != 1 || ir.MinGap != 2 {
								t.Fatalf("narrow w=%d: pad=%d/%d minGap=%d, want 1/1/2", w, ir.PaddingLeft, ir.PaddingRight, ir.MinGap)
							}
						} else if w <= 20 {
							if ir.PaddingLeft != 0 || ir.PaddingRight != 0 {
								t.Fatalf("tiny w=%d: pad=%d/%d, want 0/0", w, ir.PaddingLeft, ir.PaddingRight)
							}
						}

						for rowIdx, row := range ir.Rows {
							plain := renderRowWithInterSep(row, ir.Separator, ir.AlignMode, false)
							pw := layout.MeasureVisibleWidth(plain)
							if pw == 0 {
								t.Errorf("%s/%s/%s/%s w=%d row=%d rendered empty", presetName, billing, mode, loc, w, rowIdx)
							}
							if pw > ir.ContentWidth || pw+ir.PaddingLeft+ir.PaddingRight > w {
								t.Errorf("%s/%s/%s/%s w=%d row=%d overflow: pw=%d contentW=%d pad=%d/%d plain=%q",
									presetName, billing, mode, loc, w, rowIdx, pw, ir.ContentWidth, ir.PaddingLeft, ir.PaddingRight, plain)
							}
							trimmed := strings.TrimSpace(plain)
							if strings.HasPrefix(trimmed, "·") || strings.HasSuffix(trimmed, "·") || strings.Contains(plain, " ·  · ") {
								t.Errorf("%s/%s/%s/%s w=%d row=%d dangling compact separator: %q",
									presetName, billing, mode, loc, w, rowIdx, plain)
							}
						}
					}
				}
			}
		}
	}

	// 2. Claude HostWidth=76 standard sample (full, sub_single, busy, zh-CN & en):
	//    keeps effort, uncompressed ~/workspace/agent-hud, Git [+2 !3 ↑1], 420k/1M, quota reset, and speed avg.
	for _, loc := range locales {
		prof, _ := config.PresetProfile("full")
		prof.Locale = loc
		st := makeMatrixState("sub_single", "busy")
		ir := b.Build(st, prof, 76)
		if len(ir.Rows) != 5 {
			t.Fatalf("Claude 76 full sub_single busy (%s): rows=%d, want 5", loc, len(ir.Rows))
		}
		r1 := renderRowWithInterSep(ir.Rows[0], ir.Separator, ir.AlignMode, false)
		r2 := renderRowWithInterSep(ir.Rows[1], ir.Separator, ir.AlignMode, false)
		r3 := renderRowWithInterSep(ir.Rows[2], ir.Separator, ir.AlignMode, false)
		r5 := renderRowWithInterSep(ir.Rows[4], ir.Separator, ir.AlignMode, false)
		if !strings.Contains(r1, "Opus 4.6 (high)") {
			t.Errorf("Claude 76 (%s) Row 1 lost effort: %q", loc, r1)
		}
		if !strings.Contains(r2, "~/workspace/agent-hud") {
			t.Errorf("Claude 76 (%s) Row 2 compressed path prematurely: %q", loc, r2)
		}
		if !strings.Contains(r2, "[+2 !3 ↑1]") {
			t.Errorf("Claude 76 (%s) Row 2 compacted git prematurely: %q", loc, r2)
		}
		if !strings.Contains(r2, "42% 420k/1M") {
			t.Errorf("Claude 76 (%s) Row 2 lost fraction 420k/1M: %q", loc, r2)
		}
		if !strings.Contains(r3, "1h42m") || !strings.Contains(r3, "4d") {
			t.Errorf("Claude 76 (%s) Row 3 lost quota reset: %q", loc, r3)
		}
		if !strings.Contains(r5, "⚡ 68 tok/s · avg 54") {
			t.Errorf("Claude 76 (%s) Row 5 lost speed avg: %q", loc, r5)
		}
	}

	// 3. Full preset narrow 80 truth table:
	//    - api_3p idle -> 3 rows; api_3p busy -> 4-5 rows; sub_dual busy -> 5 rows with percent-only Agy quotas.
	fullProf, _ := config.PresetProfile("full")
	fullProf.Locale = "zh-CN"

	irFull3PIdle := b.Build(makeMatrixState("api_3p", "idle"), fullProf, 80)
	if len(irFull3PIdle.Rows) != 3 {
		t.Fatalf("full 80 api_3p idle rows=%d, want 3", len(irFull3PIdle.Rows))
	}
	irFull3PBusy := b.Build(makeMatrixState("api_3p", "busy"), fullProf, 80)
	if len(irFull3PBusy.Rows) != 5 {
		t.Fatalf("full 80 api_3p busy rows=%d, want 5", len(irFull3PBusy.Rows))
	}
	irFullDual := b.Build(makeMatrixState("sub_dual", "busy"), fullProf, 80)
	if len(irFullDual.Rows) != 5 {
		t.Fatalf("full 80 sub_dual busy rows=%d, want 5", len(irFullDual.Rows))
	}
	q1, okQ1 := findSeg(irFullDual.Rows[2], "quota:primary")
	q2, okQ2 := findSeg(irFullDual.Rows[3], "quota:secondary")
	if !okQ1 || !okQ2 {
		t.Fatalf("full 80 sub_dual expected quota:primary on Row 3 and quota:secondary on Row 4")
	}
	if strings.Contains(segText(q1), "█") || strings.Contains(segText(q2), "█") {
		t.Errorf("full 80 sub_dual Agy quotas should be percent-only without bars: q1=%q q2=%q", segText(q1), segText(q2))
	}

	// 4. Compact preset narrow 80 truth table:
	compactProf, _ := config.PresetProfile("compact")
	compactProf.Locale = "zh-CN"

	irCompDual := b.Build(makeMatrixState("sub_dual", "busy"), compactProf, 80)
	if len(irCompDual.Rows) != 4 {
		t.Fatalf("compact 80 sub_dual busy rows=%d, want 4", len(irCompDual.Rows))
	}
	r3L, r3R := rowSegmentIDs(irCompDual.Rows[2])
	if strings.Join(r3L, ",") != "cache,speed" || strings.Join(r3R, ",") != "quota:primary" {
		t.Errorf("compact 80 sub_dual Row 3 = %v | %v, want [cache speed] | [quota:primary]", r3L, r3R)
	}
	if spSeg, ok := findSeg(irCompDual.Rows[2], "speed"); !ok || !strings.Contains(segText(spSeg), "⚡ 68/s") {
		t.Errorf("compact 80 sub_dual Row 3 speed = %q, want short ⚡ 68/s", segText(spSeg))
	}
	r4L, r4R := rowSegmentIDs(irCompDual.Rows[3])
	if strings.Join(r4L, ",") != "tools,agents,tasks" || strings.Join(r4R, ",") != "quota:secondary" {
		t.Errorf("compact 80 sub_dual Row 4 = %v | %v, want [tools agents tasks] | [quota:secondary]", r4L, r4R)
	}

	irCompSingle := b.Build(makeMatrixState("sub_single", "busy"), compactProf, 80)
	if len(irCompSingle.Rows) != 3 {
		t.Fatalf("compact 80 sub_single busy rows=%d, want 3", len(irCompSingle.Rows))
	}
	cs3L, cs3R := rowSegmentIDs(irCompSingle.Rows[2])
	if strings.Join(cs3L, ",") != "quota:primary" || strings.Join(cs3R, ",") != "speed" {
		t.Errorf("compact 80 sub_single Row 3 = %v | %v, want [quota:primary] | [speed]", cs3L, cs3R)
	}

	irComp3PBusy := b.Build(makeMatrixState("api_3p", "busy"), compactProf, 80)
	if len(irComp3PBusy.Rows) != 3 {
		t.Fatalf("compact 80 api_3p busy rows=%d, want 3", len(irComp3PBusy.Rows))
	}
	c3pL, c3pR := rowSegmentIDs(irComp3PBusy.Rows[2])
	if strings.Join(c3pL, ",") != "cache,tokens" || strings.Join(c3pR, ",") != "speed" {
		t.Errorf("compact 80 api_3p busy Row 3 = %v | %v, want [cache tokens] | [speed]", c3pL, c3pR)
	}

	irComp3PIdle := b.Build(makeMatrixState("api_3p", "idle"), compactProf, 80)
	if len(irComp3PIdle.Rows) != 2 {
		t.Fatalf("compact 80 api_3p idle rows=%d, want 2", len(irComp3PIdle.Rows))
	}

	// 5. Minimal preset narrow 80: Row 1 [model | ctx], Row 2 [path, git | quota:primary no reset OR cost/duration].
	minProf, _ := config.PresetProfile("minimal")
	minProf.Locale = "en"
	irMinSub := b.Build(makeMatrixState("sub_single", "busy"), minProf, 80)
	if len(irMinSub.Rows) != 2 {
		t.Fatalf("minimal 80 sub_single rows=%d, want 2", len(irMinSub.Rows))
	}
	minR2 := renderRowWithInterSep(irMinSub.Rows[1], irMinSub.Separator, irMinSub.AlignMode, false)
	if !strings.Contains(minR2, "5h 75%") || strings.Contains(minR2, "1h42m") {
		t.Errorf("minimal 80 sub_single Row 2 should show percent-only quota without reset: %q", minR2)
	}
	irMinAPI := b.Build(makeMatrixState("api_3p", "busy"), minProf, 80)
	if len(irMinAPI.Rows) != 2 {
		t.Fatalf("minimal 80 api_3p rows=%d, want 2", len(irMinAPI.Rows))
	}
	if _, hasDur := findSeg(irMinAPI.Rows[1], "duration"); !hasDur {
		t.Errorf("minimal 80 api_3p (cost disabled) Row 2 right should show duration")
	}

	// 6. Zen preset: wide [model, ctx] left-only; narrow [model | ctx].
	zenProf, _ := config.PresetProfile("zen")
	irZenWide := b.Build(makeMatrixState("sub_single", "busy"), zenProf, 120)
	if len(irZenWide.Rows) != 1 || len(irZenWide.Rows[0].Right) != 0 {
		t.Fatalf("zen 120 expected 1 left-only row, got rows=%d right=%d", len(irZenWide.Rows), len(irZenWide.Rows[0].Right))
	}
	irZenNarrow := b.Build(makeMatrixState("sub_single", "busy"), zenProf, 80)
	if len(irZenNarrow.Rows) != 1 || len(irZenNarrow.Rows[0].Right) != 1 || irZenNarrow.Rows[0].Right[0].ID != "context" {
		t.Fatalf("zen 80 expected 1 row with context on right, got %+v", irZenNarrow.Rows)
	}

	// 7. Tiny tier (<76 cols, e.g. 64 cols): drops effort, drops 420k/1M, compacts git, uses ⚡ N/s, omits Agy bottom agents/tasks.
	irTinyDual := b.Build(makeMatrixState("sub_dual", "busy"), fullProf, 64)
	tinyAll := make([]string, len(irTinyDual.Rows))
	for i, r := range irTinyDual.Rows {
		tinyAll[i] = renderRowWithInterSep(r, irTinyDual.Separator, irTinyDual.AlignMode, false)
	}
	tinyJoined := strings.Join(tinyAll, "\n")
	if strings.Contains(tinyJoined, "(xhigh)") {
		t.Errorf("tiny 64 should omit model effort: %s", tinyJoined)
	}
	if strings.Contains(tinyJoined, "420k/1M") {
		t.Errorf("tiny 64 should omit context fraction 420k/1M: %s", tinyJoined)
	}
	if !strings.Contains(tinyJoined, "⚡ 68/s") || strings.Contains(tinyJoined, "avg 54") {
		t.Errorf("tiny 64 should render compact ⚡ 68/s without avg: %s", tinyJoined)
	}
	if strings.Contains(tinyJoined, "子代理") || strings.Contains(tinyJoined, "任务") {
		t.Errorf("tiny 64 Agy bottom row should omit agents/tasks: %s", tinyJoined)
	}
}

func TestSandboxBeforeSpeedAndHideResurrectionGuard(t *testing.T) {
	b := layout.NewBuilder(t03StubTranslator{})
	fullProf, _ := config.PresetProfile("full")
	fullProf.Locale = "zh-CN"

	// 1. Default full: Agy SandboxOn=true -> bottom right ["sandbox", "speed"] and bottom left environment has NO duplicate sandbox.
	for _, w := range []int{120, 80} {
		agyState := makeMatrixState("sub_dual", "busy")
		irAgy := b.Build(agyState, fullProf, w)
		bottom := irAgy.Rows[len(irAgy.Rows)-1]
		_, rIDs := rowSegmentIDs(bottom)
		if strings.Join(rIDs, ",") != "sandbox,speed" {
			t.Errorf("Agy w=%d bottom right IDs = %v, want [sandbox speed]", w, rIDs)
		}
		sbSeg, _ := findSeg(bottom, "sandbox")
		if segText(sbSeg) != "沙箱 ON" {
			t.Errorf("Agy w=%d sandbox = %q, want '沙箱 ON'", w, segText(sbSeg))
		}
		if envSeg, ok := findSeg(bottom, "environment"); ok && strings.Contains(segText(envSeg), "沙箱") {
			t.Errorf("Agy w=%d environment duplicated sandbox: %q", w, segText(envSeg))
		}

		// Codex SandboxOn=false -> bottom right sandbox OFF before speed.
		codexState := makeMatrixState("sub_single", "busy")
		codexState.HostID = "codex"
		codexState.Env = &hud.EnvInfo{SandboxKnown: true, SandboxOn: false, RuleFiles: 2, HookCount: 1}
		irCodex := b.Build(codexState, fullProf, w)
		cBottom := irCodex.Rows[len(irCodex.Rows)-1]
		_, crIDs := rowSegmentIDs(cBottom)
		if strings.Join(crIDs, ",") != "sandbox,speed" {
			t.Errorf("Codex w=%d bottom right IDs = %v, want [sandbox speed]", w, crIDs)
		}
		if sb, _ := findSeg(cBottom, "sandbox"); segText(sb) != "沙箱 OFF" {
			t.Errorf("Codex w=%d sandbox = %q, want '沙箱 OFF'", w, segText(sb))
		}

		// Claude SandboxKnown=false -> bottom right speed only.
		claudeState := makeMatrixState("sub_single", "busy")
		irClaude := b.Build(claudeState, fullProf, w)
		clBottom := irClaude.Rows[len(irClaude.Rows)-1]
		_, clrIDs := rowSegmentIDs(clBottom)
		if strings.Join(clrIDs, ",") != "speed" {
			t.Errorf("Claude w=%d bottom right IDs = %v, want [speed]", w, clrIDs)
		}
	}

	// 2. Explicit rows with BOTH environment + sandbox and narrow hideSegments:["sandbox"] -> sandbox MUST NOT resurrect in environment!
	hideProf, _ := config.PresetProfile("full")
	hideProf.Locale = "zh-CN"
	hideProf.Layout.Rows = []config.RowSpec{
		{Left: []string{"model", "environment"}, Right: []string{"sandbox", "speed"}},
	}
	hideProf.ExplicitWideRows = true
	hideProf.Layout.Narrow.HideSegments = []string{"sandbox"}
	hideProf.ExplicitHideSegments = true
	agySt := makeMatrixState("sub_dual", "busy")
	irHidden := b.Build(agySt, hideProf, 80)
	if len(irHidden.Rows) != 1 {
		t.Fatalf("hide sandbox expected 1 row, got %d", len(irHidden.Rows))
	}
	if _, hasSB := findSeg(irHidden.Rows[0], "sandbox"); hasSB {
		t.Errorf("hidden sandbox still rendered")
	}
	envHidden, okEnv := findSeg(irHidden.Rows[0], "environment")
	if !okEnv || strings.Contains(segText(envHidden), "沙箱") || !strings.Contains(segText(envHidden), "rules:2") {
		t.Errorf("environment resurrected hidden sandbox or dropped rules: ok=%v text=%q", okEnv, segText(envHidden))
	}

	// 3. Legacy custom rows with ONLY environment (no sandbox declared/hidden) -> environment STILL outputs sandbox ON!
	legacyProf, _ := config.PresetProfile("full")
	legacyProf.Locale = "zh-CN"
	legacyProf.Layout.Rows = []config.RowSpec{
		{Left: []string{"model", "environment"}, Right: []string{"speed"}},
	}
	legacyProf.ExplicitWideRows = true
	legacyProf.Layout.Narrow.HideSegments = []string{}
	legacyProf.ExplicitHideSegments = true
	for _, w := range []int{120, 80} {
		irLeg := b.Build(agySt, legacyProf, w)
		envLeg, ok := findSeg(irLeg.Rows[0], "environment")
		if !ok || !strings.Contains(segText(envLeg), "沙箱 ON") {
			t.Errorf("legacy env-only w=%d lost backward-compatible sandbox: ok=%v text=%q", w, ok, segText(envLeg))
		}
	}

	// 4. Legacy hideSegments:["quota"] hides BOTH quota:primary and quota:secondary.
	hideQProf, _ := config.PresetProfile("full")
	hideQProf.Layout.Narrow.HideSegments = []string{"quota"}
	hideQProf.ExplicitHideSegments = true
	irHideQ := b.Build(agySt, hideQProf, 80)
	for _, r := range irHideQ.Rows {
		for _, s := range append(append([]layout.SegmentNode(nil), r.Left...), r.Right...) {
			if s.ID == "quota" || s.ID == "quota:primary" || s.ID == "quota:secondary" {
				t.Errorf("hideSegments:[quota] leaked %s at 80 cols", s.ID)
			}
		}
	}
}

func TestThirdPartyAPIPromotesTokensOnlyOnBuiltinPresets(t *testing.T) {
	b := layout.NewBuilder(t03StubTranslator{})

	// 1. Built-in full without quotas -> Wide Row 2 right has tokens with (in↑ out↓) and NO "tok " prefix; Narrow Row 3 right has tokens with (in↑ out↓).
	prof, _ := config.PresetProfile("full")
	prof.Locale = "zh-CN"
	st := makeMatrixState("api_3p", "busy")

	irWide := b.Build(st, prof, 120)
	if len(irWide.Rows) < 2 {
		t.Fatalf("builtin full 3P wide rows=%d", len(irWide.Rows))
	}
	r2L, r2R := rowSegmentIDs(irWide.Rows[1])
	if strings.Join(r2L, ",") != "context,cache" || strings.Join(r2R, ",") != "tokens" {
		t.Fatalf("builtin full 3P wide Row 2 = %v | %v, want [context cache] | [tokens]", r2L, r2R)
	}
	tokWide, _ := findSeg(irWide.Rows[1], "tokens")
	if got := segText(tokWide); got != "142.5k (118k↑ 24.5k↓)" {
		t.Errorf("builtin full 3P wide tokens = %q, want %q", got, "142.5k (118k↑ 24.5k↓)")
	}

	irNarrow := b.Build(st, prof, 80)
	if len(irNarrow.Rows) < 3 {
		t.Fatalf("builtin full 3P narrow rows=%d", len(irNarrow.Rows))
	}
	nr3L, nr3R := rowSegmentIDs(irNarrow.Rows[2])
	if strings.Join(nr3L, ",") != "cache" || strings.Join(nr3R, ",") != "tokens" {
		t.Fatalf("builtin full 3P narrow Row 3 = %v | %v, want [cache] | [tokens]", nr3L, nr3R)
	}
	tokNarrow, _ := findSeg(irNarrow.Rows[2], "tokens")
	if got := segText(tokNarrow); got != "142.5k (118k↑ 24.5k↓)" {
		t.Errorf("builtin full 3P narrow tokens = %q, want %q", got, "142.5k (118k↑ 24.5k↓)")
	}

	// 2. ExplicitWideRows=true even with rows identical to preset MUST NOT auto-promote tokens to Row 2 right.
	explicitProf, _ := config.PresetProfile("full")
	explicitProf.ExplicitWideRows = true
	irExplicit := b.Build(st, explicitProf, 120)
	er2L, er2R := rowSegmentIDs(irExplicit.Rows[1])
	if strings.Join(er2L, ",") != "context,cache,tokens" || len(er2R) != 0 {
		t.Errorf("ExplicitWideRows=true was unexpectedly rewritten: Row 2 = %v | %v", er2L, er2R)
	}

	// 3. Explicit layout.rows with custom:project renders at 80 cols (never overridden by built-in narrow preset).
	custProf, _ := config.PresetProfile("full")
	custProf.Layout.Rows = []config.RowSpec{
		{Left: []string{"model", "custom:project"}},
	}
	custProf.ExplicitWideRows = true
	stCust := st
	stCust.Custom = map[string]string{"project": "core"}
	irCust := b.Build(stCust, custProf, 80)
	if len(irCust.Rows) != 1 {
		t.Fatalf("explicit custom:project 80 cols rows=%d, want 1", len(irCust.Rows))
	}
	cSeg, ok := findSeg(irCust.Rows[0], "custom:project")
	if !ok || segText(cSeg) != "core" {
		t.Errorf("explicit custom:project missing at 80 cols: ok=%v text=%q", ok, segText(cSeg))
	}
}

func TestStatusSilentUnlessConfirmAndEmptyFrame(t *testing.T) {
	b := layout.NewBuilder(t03StubTranslator{})
	prof, _ := config.PresetProfile("full")
	prof.Locale = "zh-CN"

	// 1. working / ready (even with ActiveThinking & CycleMode) MUST NOT emit status segment.
	for _, stateName := range []string{"working", "ready"} {
		st := makeMatrixState("sub_single", "busy")
		st.Status = hud.AgentStatus{
			State:          stateName,
			ActiveThinking: true,
			CycleMode:      "AUTO",
		}
		ir := b.Build(st, prof, 120)
		if _, has := findSeg(ir.Rows[0], "status"); has {
			t.Errorf("state=%q should be silent, but status segment was rendered", stateName)
		}
		if len(ir.Rows[0].Left) == 0 || ir.Rows[0].Left[0].ID != "model" {
			t.Errorf("state=%q Row 1 should start with model, got %+v", stateName, ir.Rows[0].Left)
		}
	}

	// 2. confirm renders ⚠ 待确认 (+1) / ⚠ CONFIRM (+1).
	for _, tc := range []struct {
		loc  string
		want string
	}{
		{"zh-CN", "⚠ 待确认 (+1)"},
		{"en", "⚠ CONFIRM (+1)"},
	} {
		p := config.CloneProfile(prof)
		p.Locale = tc.loc
		st := makeMatrixState("sub_single", "confirm")
		ir := b.Build(st, p, 120)
		stSeg, ok := findSeg(ir.Rows[0], "status")
		if !ok || segText(stSeg) != tc.want {
			t.Errorf("confirm (%s): ok=%v text=%q, want %q", tc.loc, ok, segText(stSeg), tc.want)
		}
		if len(stSeg.Spans) == 0 || stSeg.Spans[0].Role != layout.RoleWarn || !stSeg.Spans[0].Bold {
			t.Errorf("confirm (%s) span styling = %+v, want RoleWarn Bold", tc.loc, stSeg.Spans)
		}
	}

	// 3. Explicit VimMode and non-default OutputStyle still render when present.
	stVim := makeMatrixState("sub_single", "idle")
	stVim.Status = hud.AgentStatus{State: "ready", VimMode: "N"}
	irVim := b.Build(stVim, prof, 120)
	if vimSeg, ok := findSeg(irVim.Rows[0], "status"); !ok || !strings.Contains(segText(vimSeg), "[N]") {
		t.Errorf("explicit VimMode should render [N], got ok=%v text=%q", ok, segText(vimSeg))
	}

	// 4. Pure [["status"]] silent layout produces valid empty LayoutIR (len(ir.Rows) == 0).
	silentProf, _ := config.PresetProfile("full")
	silentProf.Layout.Rows = []config.RowSpec{{Left: []string{"status"}}}
	silentProf.ExplicitWideRows = true
	for _, stateName := range []string{"working", "ready"} {
		st := hud.CanonicalState{
			HostID: "claude",
			Status: hud.AgentStatus{State: stateName, CycleMode: "AUTO"},
		}
		ir := b.Build(st, silentProf, 120)
		if len(ir.Rows) != 0 {
			t.Errorf("pure [[status]] layout state=%q expected 0 rows, got %d (%+v)", stateName, len(ir.Rows), ir.Rows)
		}
	}
}

func TestCompactGroupSeparatorWidthTruncationAndFlowBoundary(t *testing.T) {
	b := layout.NewBuilder(t03StubTranslator{})

	// 1. InterSegmentSeparator contract: same non-empty CompactGroup -> " · " (or " . " in ASCII), else mainSep.
	sA := layout.SegmentNode{ID: "tools", CompactGroup: "activity"}
	sB := layout.SegmentNode{ID: "agents", CompactGroup: "activity"}
	sC := layout.SegmentNode{ID: "sandbox", CompactGroup: ""}
	if got := layout.InterSegmentSeparator(sA, sB, "  ", false); got != " · " {
		t.Fatalf("InterSegmentSeparator same group unicode = %q, want %q", got, " · ")
	}
	if got := layout.InterSegmentSeparator(sA, sB, " | ", true); got != " . " {
		t.Fatalf("InterSegmentSeparator same group ascii = %q, want %q", got, " . ")
	}
	if got := layout.InterSegmentSeparator(sB, sC, "  ", false); got != "  " {
		t.Fatalf("InterSegmentSeparator different group = %q, want %q", got, "  ")
	}
	if got := layout.InterSegmentSeparator(sC, sC, " │ ", false); got != " │ " {
		t.Fatalf("InterSegmentSeparator empty group must use explicit mainSep, got %q", got)
	}

	// 2. Built-in full wide: Row 3 [tools, agents, tasks] grouped, Row 4 left [mcp, environment] grouped, right [sandbox, speed] ungrouped.
	prof, _ := config.PresetProfile("full")
	prof.Locale = "zh-CN"
	stDual := makeMatrixState("sub_dual", "busy")
	irWide := b.Build(stDual, prof, 120)
	if len(irWide.Rows) != 4 {
		t.Fatalf("full wide dual rows=%d, want 4", len(irWide.Rows))
	}
	if irWide.Separator != "  " {
		t.Fatalf("default separator = %q, want %q", irWide.Separator, "  ")
	}
	// Row 3 activity group
	if len(irWide.Rows[2].Left) != 3 {
		t.Fatalf("Row 3 left len=%d, want 3", len(irWide.Rows[2].Left))
	}
	gAct := irWide.Rows[2].Left[0].CompactGroup
	if gAct == "" || irWide.Rows[2].Left[1].CompactGroup != gAct || irWide.Rows[2].Left[2].CompactGroup != gAct {
		t.Errorf("Row 3 tools/agents/tasks should share non-empty CompactGroup, got %q/%q/%q",
			irWide.Rows[2].Left[0].CompactGroup, irWide.Rows[2].Left[1].CompactGroup, irWide.Rows[2].Left[2].CompactGroup)
	}
	// Row 4 bottom left [mcp, environment] grouped, right [sandbox, speed] NOT compact-grouped.
	if len(irWide.Rows[3].Left) != 2 || irWide.Rows[3].Left[0].CompactGroup == "" || irWide.Rows[3].Left[0].CompactGroup != irWide.Rows[3].Left[1].CompactGroup {
		t.Errorf("Row 4 left mcp/environment should share CompactGroup, got %+v", irWide.Rows[3].Left)
	}
	if len(irWide.Rows[3].Right) != 2 || irWide.Rows[3].Right[0].CompactGroup != "" || irWide.Rows[3].Right[1].CompactGroup != "" {
		t.Errorf("Row 4 right sandbox/speed should use mainSep (empty CompactGroup), got %+v", irWide.Rows[3].Right)
	}

	// 3. Agy narrow 80 bottom left [mcp, agents, tasks] grouped & compact narrow Agy Row 3 [cache, speed] grouped.
	irNarrowDual := b.Build(stDual, prof, 80)
	botLeft := irNarrowDual.Rows[4].Left
	if len(botLeft) != 3 || botLeft[0].CompactGroup == "" || botLeft[0].CompactGroup != botLeft[1].CompactGroup || botLeft[1].CompactGroup != botLeft[2].CompactGroup {
		t.Errorf("Agy narrow 80 Row 5 mcp/agents/tasks should share CompactGroup, got %+v", botLeft)
	}
	compProf, _ := config.PresetProfile("compact")
	compProf.Locale = "zh-CN"
	irCompDual := b.Build(stDual, compProf, 80)
	if len(irCompDual.Rows[2].Left) != 2 || irCompDual.Rows[2].Left[0].CompactGroup == "" || irCompDual.Rows[2].Left[0].CompactGroup != irCompDual.Rows[2].Left[1].CompactGroup {
		t.Errorf("compact narrow 80 Agy Row 3 cache/speed should share CompactGroup, got %+v", irCompDual.Rows[2].Left)
	}

	// 4. Exact 3-segment compact width accounting: 3 segments use 2x3=6 cols (NOT 2x2=4 cols)!
	//    Construct state with only tools+agents+tasks on Row 3 and set exact contentWidth = w1+w2+w3+4 -> MUST NOT overflow!
	stActOnly := hud.CanonicalState{
		HostID:   "claude",
		Activity: &hud.ActivitySummary{ToolsCompleted: 4},
		Agents:   &hud.AgentCounts{Running: 2, Total: 3},
		Tasks:    &hud.TaskCounts{Done: 3, Total: 5},
	}
	actProf, _ := config.PresetProfile("full")
	actProf.Locale = "en"
	actProf.Layout.Rows = []config.RowSpec{{Left: []string{"tools", "agents", "tasks"}}}
	actProf.ExplicitWideRows = true
	actProf.Layout.PaddingLeft = intPtrT03(0)
	actProf.Layout.PaddingRight = intPtrT03(0)
	actProf.Layout.Narrow.Breakpoint = 20 // force wide preset even at small test width
	irActUnbounded := b.Build(stActOnly, actProf, 0)
	if len(irActUnbounded.Rows) != 1 || len(irActUnbounded.Rows[0].Left) != 3 {
		t.Fatalf("unbounded activity row unexpected: %+v", irActUnbounded.Rows)
	}
	sumSegsW := 0
	for _, seg := range irActUnbounded.Rows[0].Left {
		sumSegsW += layout.MeasureVisibleWidth(segText(seg))
	}
	// If builder mistakenly counted 2x2=4 instead of 2x3=6, contentWidth = sumSegsW+4 would NOT degrade and actual width would be sumSegsW+6 > contentWidth!
	tightW := sumSegsW + 4
	irTight := b.Build(stActOnly, actProf, tightW)
	if len(irTight.Rows) != 1 {
		t.Fatalf("tight compact width=%d rows=%d", tightW, len(irTight.Rows))
	}
	plainTight := renderRowWithInterSep(irTight.Rows[0], irTight.Separator, irTight.AlignMode, false)
	if pw := layout.MeasureVisibleWidth(plainTight); pw > tightW {
		t.Errorf("3-segment compact group overflowed tightW=%d (got %d: %q) — compact sep width (3 cols) not accounted!", tightW, pw, plainTight)
	}

	// 5. Truncation preserves CompactGroup & flow mode left/right boundary uses mainSep.
	flowProf, _ := config.PresetProfile("full")
	flowProf.Locale = "en"
	flowProf.Layout.AlignMode = "flow"
	flowProf.Theme.Separator = " │ "
	flowProf.Layout.PaddingLeft = intPtrT03(0)
	flowProf.Layout.PaddingRight = intPtrT03(0)
	irFlow := b.Build(stDual, flowProf, 120)
	if irFlow.Separator != " │ " {
		t.Errorf("explicit theme.separator was not preserved: %q", irFlow.Separator)
	}
	// Row 4 in flow mode: left [mcp · environment] + mainSep (" │ ") + right [sandbox │ speed].
	row4Flow := renderRowWithInterSep(irFlow.Rows[3], irFlow.Separator, irFlow.AlignMode, false)
	if !strings.Contains(row4Flow, " · ") || !strings.Contains(row4Flow, " │ ") {
		t.Errorf("flow mode Row 4 should use ' · ' inside compact group and ' │ ' at flow boundary & non-grouped sides: %q", row4Flow)
	}

	// Truncation under core allocation keeps CompactGroup on surviving truncated segments.
	truncProf, _ := config.PresetProfile("full")
	truncProf.Locale = "en"
	truncProf.Layout.Rows = []config.RowSpec{{Left: []string{"tools", "agents"}}}
	truncProf.ExplicitWideRows = true
	truncProf.Layout.PaddingLeft = intPtrT03(0)
	truncProf.Layout.PaddingRight = intPtrT03(0)
	truncProf.Layout.Narrow.Breakpoint = 10
	stTwoTools := hud.CanonicalState{
		HostID: "claude",
		Tools:  []hud.ToolChip{{ID: "t1", Name: "Read", Target: "very_long_filename_here.go", Running: true}},
		Agents: &hud.AgentCounts{Running: 2, Total: 3},
	}
	irTrunc := b.Build(stTwoTools, truncProf, 15)
	if len(irTrunc.Rows) == 1 && len(irTrunc.Rows[0].Left) > 0 {
		for _, seg := range irTrunc.Rows[0].Left {
			if seg.ID == "tools" || seg.ID == "agents" {
				if seg.CompactGroup == "" {
					t.Errorf("truncated segment %s lost CompactGroup", seg.ID)
				}
			}
		}
		plainT := renderRowWithInterSep(irTrunc.Rows[0], irTrunc.Separator, irTrunc.AlignMode, false)
		if pw := layout.MeasureVisibleWidth(plainT); pw > 15 {
			t.Errorf("truncated compact row overflowed 15 cols: %d (%q)", pw, plainT)
		}
	}

	// 6. First or middle segment absent produces zero dangling " · ".
	stMiddleMissing := hud.CanonicalState{
		HostID:   "claude",
		Activity: &hud.ActivitySummary{ToolsCompleted: 4},
		Tasks:    &hud.TaskCounts{Done: 3, Total: 5},
	}
	irMid := b.Build(stMiddleMissing, prof, 120)
	actRowIdx := len(irMid.Rows) - 1
	plainMid := renderRowWithInterSep(irMid.Rows[actRowIdx], irMid.Separator, irMid.AlignMode, false)
	if !strings.Contains(plainMid, " · ") || strings.HasPrefix(plainMid, " · ") || strings.HasSuffix(plainMid, " · ") || strings.Contains(plainMid, " ·  · ") {
		t.Errorf("middle-missing compact row has malformed separator: %q", plainMid)
	}
}

func TestSpeedZeroHUDTTFTAndCostDisabledKeepsGitStashDollar(t *testing.T) {
	b := layout.NewBuilder(t03StubTranslator{})

	// 1. Speed with TTFTMs=310 MUST NOT render TTFT in HUD (wide/narrow/tiny), and TTFT-only suppresses speed.
	prof, _ := config.PresetProfile("full")
	prof.Locale = "zh-CN"
	st := makeMatrixState("sub_single", "busy")
	st.Speed = &hud.SpeedInfo{
		CurrentTokSec:     74,
		CurrentProvenance: hud.SpeedProvenanceMeasured,
		SessionAvgTokSec:  62,
		SampleCount:       4,
		TTFTMs:            310,
		TTFTProvenance:    hud.SpeedProvenanceMeasured,
	}
	st.Git.Stashed = 2

	for _, w := range []int{120, 80} {
		ir := b.Build(st, prof, w)
		allLines := make([]string, len(ir.Rows))
		for i, r := range ir.Rows {
			allLines[i] = renderRowWithInterSep(r, ir.Separator, ir.AlignMode, false)
			for _, seg := range append(append([]layout.SegmentNode(nil), r.Left...), r.Right...) {
				if seg.ID == "cost" {
					t.Errorf("w=%d default CostEnabled()==false must NOT emit cost segment", w)
				}
			}
		}
		joined := strings.Join(allLines, "\n")
		if strings.Contains(joined, "TTFT") || strings.Contains(joined, "310") {
			t.Errorf("w=%d HUD speed leaked TTFT:\n%s", w, joined)
		}
		if !strings.Contains(joined, "⚡ 74 tok/s · avg 62") {
			t.Errorf("w=%d HUD speed mismatch (want ⚡ 74 tok/s · avg 62):\n%s", w, joined)
		}
		if !strings.Contains(joined, "$2") {
			t.Errorf("w=%d CostEnabled()==false broke Git stash $2:\n%s", w, joined)
		}
	}

	// TTFT-only speed produces no speed segment.
	stTTFTOnly := st
	stTTFTOnly.Speed = &hud.SpeedInfo{TTFTMs: 310, TTFTProvenance: hud.SpeedProvenanceMeasured}
	irTTFTOnly := b.Build(stTTFTOnly, prof, 120)
	for _, r := range irTTFTOnly.Rows {
		if _, has := findSeg(r, "speed"); has {
			t.Errorf("TTFT-only speed must not render in HUD")
		}
	}

	// 2. CostEnabled()==true across "$", "¥", "both" at 120, 80, 64.
	currencies := []struct {
		curr       string
		wantWide   string
		wantNarrow string
		wantTiny   string
	}{
		{"$", "$0.48 · 今日 $3.20", "$0.48/$3.20", "$0.48"},
		{"¥", "¥3.46 · 今日 ¥23.04", "¥3.46/¥23.04", "¥3.46"},
		{"both", "$0.48/¥3.46 · 今日 $3.20/¥23.04", "$0.48/¥3.46/$3.20/¥23.04", "$0.48/¥3.46"},
	}
	for _, tc := range currencies {
		cp := config.CloneProfile(prof)
		cp.Cost.Enabled = boolPtrT03(true)
		cp.Cost.Currency = tc.curr
		cp.Cost.FXRateCNY = 7.2

		ir120 := b.Build(st, cp, 120)
		c120, ok120 := findSeg(ir120.Rows[0], "cost")
		if !ok120 || segText(c120) != tc.wantWide {
			t.Errorf("currency=%s wide cost = %q (ok=%v), want %q", tc.curr, segText(c120), ok120, tc.wantWide)
		}

		ir80 := b.Build(st, cp, 80)
		c80, ok80 := findSeg(ir80.Rows[0], "cost")
		if !ok80 || segText(c80) != tc.wantNarrow {
			t.Errorf("currency=%s narrow cost = %q (ok=%v), want %q", tc.curr, segText(c80), ok80, tc.wantNarrow)
		}

		ir64 := b.Build(st, cp, 64)
		c64, ok64 := findSeg(ir64.Rows[0], "cost")
		if !ok64 || segText(c64) != tc.wantTiny {
			t.Errorf("currency=%s tiny cost = %q (ok=%v), want %q", tc.curr, segText(c64), ok64, tc.wantTiny)
		}
	}

	_ = fmt.Sprintf // keep fmt imported if needed
}
