package layout_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestAgyDualRowQuotaSharedDegradationConvergenceAndEdgeWindows(t *testing.T) {
	b := layout.NewBuilder(t03StubTranslator{})

	// 1. Wide 120: Gemini on Row 2 right, 3P on Row 3 right, 5h/7d aligned, zero trailing spaces, ResetInSec=2d4h preserved.
	t.Run("wide_120_dual_row_align_zero_trailing_space_and_2d4h", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "zh-CN"
		st := makeMatrixState("sub_dual", "busy")
		st.Quotas = []hud.QuotaBucket{
			{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetInSec: 1*3600 + 47*60},
			{ID: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 4 * 86400},
			{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 8, HasPct: true}, ResetInSec: 3*3600 + 15*60},
			{ID: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 24, HasPct: true}, ResetInSec: 2*86400 + 4*3600},
		}

		ir := b.Build(st, prof, 120)
		if len(ir.Rows) != 4 {
			t.Fatalf("expected 4 rows at 120 cols, got %d", len(ir.Rows))
		}
		q1, ok1 := findSeg(ir.Rows[1], "quota:primary")
		q2, ok2 := findSeg(ir.Rows[2], "quota:secondary")
		if !ok1 || !ok2 {
			t.Fatalf("expected quota:primary on Row 2 and quota:secondary on Row 3")
		}
		t1 := segText(q1)
		t2 := segText(q2)
		if !strings.Contains(t2, "2d4h") {
			t.Errorf("ResetInSec=2d4h was truncated instead of preserving 2d4h: %q", t2)
		}
		if strings.HasSuffix(t1, " ") || strings.HasSuffix(t2, " ") {
			t.Errorf("quota segments must have zero trailing spaces: q1=%q q2=%q", t1, t2)
		}
		w1 := layout.MeasureVisibleWidth(t1)
		w2 := layout.MeasureVisibleWidth(t2)
		if w1 != w2 {
			t.Errorf("wide dual-row quotas not vertically aligned (w1=%d != w2=%d):\n  q1=%q\n  q2=%q", w1, w2, t1, t2)
		}
		// Verify 5h and 7d window start columns match identically across both rows.
		if idx1, idx2 := strings.Index(t1, "5h "), strings.Index(t2, "5h "); idx1 != idx2 || idx1 < 0 {
			t.Errorf("5h column misaligned (%d vs %d):\n  q1=%q\n  q2=%q", idx1, idx2, t1, t2)
		}
		if idx1, idx2 := strings.Index(t1, "7d "), strings.Index(t2, "7d "); idx1 != idx2 || idx1 < 0 {
			t.Errorf("7d column misaligned (%d vs %d):\n  q1=%q\n  q2=%q", idx1, idx2, t1, t2)
		}
	})

	// 2. Narrow 80: Gemini on Row 3 right, 3P on Row 4 right, percent-only + reset, vertically aligned, zero trailing spaces.
	//    Single-family idle Codex: wide 3 rows, narrow 4 rows.
	t.Run("narrow_80_aligned_and_codex_single_family_row_counts", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "zh-CN"
		st := makeMatrixState("sub_dual", "busy")
		st.Quotas = []hud.QuotaBucket{
			{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetInSec: 1*3600 + 47*60},
			{ID: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 4 * 86400},
			{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 8, HasPct: true}, ResetInSec: 3*3600 + 15*60},
			{ID: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 24, HasPct: true}, ResetInSec: 2*86400 + 4*3600},
		}
		ir80 := b.Build(st, prof, 80)
		if len(ir80.Rows) != 5 {
			t.Fatalf("expected 5 rows at 80 cols, got %d", len(ir80.Rows))
		}
		q1, ok1 := findSeg(ir80.Rows[2], "quota:primary")
		q2, ok2 := findSeg(ir80.Rows[3], "quota:secondary")
		if !ok1 || !ok2 {
			t.Fatalf("expected quota:primary on Row 3 and quota:secondary on Row 4")
		}
		t1, t2 := segText(q1), segText(q2)
		if strings.Contains(t1, "█") || strings.Contains(t2, "█") {
			t.Errorf("80-col dual-family quotas should be percent-only without bars: q1=%q q2=%q", t1, t2)
		}
		if strings.HasSuffix(t1, " ") || strings.HasSuffix(t2, " ") {
			t.Errorf("80-col dual-family quotas must have zero trailing spaces: q1=%q q2=%q", t1, t2)
		}
		if w1, w2 := layout.MeasureVisibleWidth(t1), layout.MeasureVisibleWidth(t2); w1 != w2 {
			t.Errorf("80-col dual-family quotas not vertically aligned (w1=%d != w2=%d):\n  q1=%q\n  q2=%q", w1, w2, t1, t2)
		}

		// Codex single-family no-activity: wide 3 rows, narrow 4 rows.
		stCodex := makeMatrixState("sub_single", "busy")
		stCodex.HostID = "codex"
		stCodex.Tools = nil
		stCodex.Activity = nil
		stCodex.Agents = nil
		stCodex.Tasks = nil
		stCodex.Env = &hud.EnvInfo{SandboxKnown: true, SandboxOn: false, RuleFiles: 2, HookCount: 1}
		irCodexWide := b.Build(stCodex, prof, 120)
		if len(irCodexWide.Rows) != 3 {
			t.Errorf("Codex single-family wide rows=%d, want 3", len(irCodexWide.Rows))
		}
		irCodexNarrow := b.Build(stCodex, prof, 80)
		if len(irCodexNarrow.Rows) != 4 {
			t.Errorf("Codex single-family narrow rows=%d, want 4", len(irCodexNarrow.Rows))
		}
	})

	// 3. Asymmetric left pressure + alignment overflow boundary: bounded <=3 step shared degradation convergence.
	t.Run("asymmetric_left_pressure_and_alignment_overflow_bounded_convergence", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "en"
		st := makeMatrixState("sub_dual", "busy")
		st.Tools = []hud.ToolChip{
			{ID: "t1", Name: "run_long_diagnostic_tool", Target: "internal/domain/layout/builder_convergence.go", Running: true, DurationMs: 2400},
		}
		st.Agents = &hud.AgentCounts{Running: 2, Total: 3, Roles: []string{"architect", "verifier"}}
		st.Tasks = &hud.TaskCounts{Done: 3, Total: 5}
		st.Quotas = []hud.QuotaBucket{
			{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetInSec: 1*3600 + 47*60},
			{ID: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 4 * 86400},
			{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 12, HasPct: true}, ResetInSec: 3*3600 + 15*60},
			{ID: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 24, HasPct: true}, ResetInSec: 2*86400 + 4*3600},
		}

		// Sweep wide widths across the exact asymmetric overflow boundary (110..126).
		for w := 110; w <= 126; w++ {
			ir := b.Build(st, prof, w)
			q1, ok1 := findSeg(ir.Rows[1], "quota:primary")
			q2, ok2 := findSeg(ir.Rows[2], "quota:secondary")
			if !ok1 || !ok2 {
				t.Fatalf("w=%d lost quota segments: ok1=%v ok2=%v", w, ok1, ok2)
			}
			t1, t2 := segText(q1), segText(q2)
			hasBar1 := strings.Contains(t1, "█") || strings.Contains(t1, "░")
			hasBar2 := strings.Contains(t2, "█") || strings.Contains(t2, "░")
			if hasBar1 != hasBar2 {
				t.Errorf("w=%d dual-row shared degradation mismatch (bars %v vs %v):\n  q1=%q\n  q2=%q", w, hasBar1, hasBar2, t1, t2)
			}
			hasReset1 := strings.Contains(t1, "1h47m") || strings.Contains(t1, "4d")
			hasReset2 := strings.Contains(t2, "3h15m") || strings.Contains(t2, "2d4h")
			if hasReset1 != hasReset2 {
				t.Errorf("w=%d dual-row shared degradation mismatch (reset %v vs %v):\n  q1=%q\n  q2=%q", w, hasReset1, hasReset2, t1, t2)
			}
			if layout.MeasureVisibleWidth(t1) != layout.MeasureVisibleWidth(t2) {
				t.Errorf("w=%d dual-row quotas misaligned after convergence:\n  q1=%q\n  q2=%q", w, t1, t2)
			}
			for i, r := range ir.Rows {
				plain := renderRowWithInterSep(r, ir.Separator, ir.AlignMode, false)
				if pw := layout.MeasureVisibleWidth(plain); pw > ir.ContentWidth {
					t.Errorf("w=%d row %d overflowed contentW=%d (pw=%d): %q", w, i, ir.ContentWidth, pw, plain)
				}
			}
		}

		// Boundary width where alignment padding (+4 cols on 3P) pushes Row 4 over contentWidth.
		narrowBoundProf, _ := config.PresetProfile("full")
		narrowBoundProf.Locale = "en"
		narrowBoundProf.Layout.PaddingLeft = intPtrT03(0)
		narrowBoundProf.Layout.PaddingRight = intPtrT03(0)
		narrowBoundProf.Layout.Rows = []config.RowSpec{
			{Left: []string{"cache"}, Right: []string{"quota:primary"}},
			{Left: []string{"tools"}, Right: []string{"quota:secondary"}},
		}
		narrowBoundProf.ExplicitWideRows = true
		narrowBoundProf.Layout.Narrow.Breakpoint = 20 // stay in wide-style mode for deterministic width probe
		stBound := hud.CanonicalState{
			HostID: "agy",
			Tokens: &hud.TokenStats{CacheRatio: &hud.MetricRatio{UsedPct: 88, HasPct: true}},
			Tools:  []hud.ToolChip{{ID: "t1", Name: "read", Target: "file_name_abcdefgh.go", Running: true}},
			Quotas: []hud.QuotaBucket{
				{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetInSec: 1*3600 + 47*60},
				{ID: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 4 * 86400},
				{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 8, HasPct: true}, ResetInSec: 3*3600 + 15*60},
				{ID: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 24, HasPct: true}, ResetInSec: 2*86400 + 4*3600},
			},
		}
		for w := 42; w <= 86; w++ {
			irB := b.Build(stBound, narrowBoundProf, w)
			for i, r := range irB.Rows {
				plain := renderRowWithInterSep(r, irB.Separator, irB.AlignMode, false)
				if pw := layout.MeasureVisibleWidth(plain); pw > irB.ContentWidth {
					t.Errorf("align boundary w=%d row %d overflowed contentW=%d (pw=%d): %q", w, i, irB.ContentWidth, pw, plain)
				}
			}
			if len(irB.Rows) == 2 {
				qb1, ok1 := findSeg(irB.Rows[0], "quota:primary")
				qb2, ok2 := findSeg(irB.Rows[1], "quota:secondary")
				if ok1 && ok2 {
					s1, s2 := segText(qb1), segText(qb2)
					if (strings.Contains(s1, "█") || strings.Contains(s1, "░")) != (strings.Contains(s2, "█") || strings.Contains(s2, "░")) {
						t.Errorf("align boundary w=%d bar mismatch: q1=%q q2=%q", w, s1, s2)
					}
				}
			}
		}
	})

	// 4. L5b capability protection: compact narrow row [quota:primary | speed] degrades quota:primary to percent-only to protect speed!
	t.Run("l5b_compact_narrow_quota_primary_protects_speed", func(t *testing.T) {
		prof, _ := config.PresetProfile("compact")
		prof.Locale = "en"
		prof.Metrics.Modules = map[string]config.MetricDisplaySpec{
			"quota": {BarWidth: 28, NarrowBarWidth: 28, BarStyle: "bar"},
		}
		st := makeMatrixState("sub_single", "busy")
		st.Quotas = []hud.QuotaBucket{
			{ID: "5h", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 1*3600 + 42*60},
			{ID: "7d", Ratio: hud.MetricRatio{UsedPct: 31, HasPct: true}, ResetInSec: 4 * 86400},
		}
		// At 76 cols (narrow, !tiny, contentW=74), 28-cell bar + 7d + gap + speed overflows 46 -> test at tight 46 cols (narrow, wait: use Breakpoint=80, custom barWidth=50 at 76 cols!).
		prof.Metrics.Modules["quota"] = config.MetricDisplaySpec{BarWidth: 64, NarrowBarWidth: 64, BarStyle: "bar"}
		ir := b.Build(st, prof, 76)
		if len(ir.Rows) != 3 {
			t.Fatalf("compact 76 rows=%d, want 3", len(ir.Rows))
		}
		r3 := ir.Rows[2]
		if _, hasSpeed := findSeg(r3, "speed"); !hasSpeed {
			t.Fatalf("L5b failed to protect speed on compact narrow Row 3: %q", renderRowWithInterSep(r3, ir.Separator, ir.AlignMode, false))
		}
		qp, hasQ := findSeg(r3, "quota:primary")
		if !hasQ {
			t.Fatalf("L5b dropped quota:primary instead of switching it to percent-only")
		}
		if strings.Contains(segText(qp), "█") || strings.Contains(segText(qp), "░") {
			t.Errorf("L5b should have switched quota:primary to percent-only, got %q", segText(qp))
		}
	})

	// 5. Edge windows: missing reset, missing last bucket (5h-only vs 5h+7d zero trailing spaces), LeftText,
	//    Pi req/tok/limit, Codex/Agy non-standard windows, and legacy single-slot "quota" compatibility.
	t.Run("missing_reset_missing_bucket_lefttext_pi_codex_agy_nonstandard_and_legacy_quota", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "en"

		// (a) Missing reset on 3P + missing 7d bucket on 3P (5h-only vs 5h+7d) -> zero trailing spaces, flush right!
		stMissing := makeMatrixState("sub_dual", "busy")
		stMissing.Quotas = []hud.QuotaBucket{
			{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetInSec: 1*3600 + 47*60},
			{ID: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 4 * 86400},
			{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 8, HasPct: true}, ResetInSec: 0},
		}
		irMiss := b.Build(stMissing, prof, 120)
		qm1, ok1 := findSeg(irMiss.Rows[1], "quota:primary")
		qm2, ok2 := findSeg(irMiss.Rows[2], "quota:secondary")
		if !ok1 || !ok2 {
			t.Fatalf("missing-bucket case lost quota segments: ok1=%v ok2=%v", ok1, ok2)
		}
		if strings.HasSuffix(segText(qm1), " ") || strings.HasSuffix(segText(qm2), " ") {
			t.Errorf("missing-bucket case fabricated trailing space: q1=%q q2=%q", segText(qm1), segText(qm2))
		}

		// (b) LeftText preserved cleanly.
		stLeft := makeMatrixState("sub_dual", "busy")
		stLeft.Quotas = []hud.QuotaBucket{
			{ID: "gemini-5h", Ratio: hud.MetricRatio{LeftText: "420 req"}, ResetInSec: 3600},
			{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 12, HasPct: true}, ResetInSec: 45},
		}
		irLeft := b.Build(stLeft, prof, 120)
		ql1, _ := findSeg(irLeft.Rows[1], "quota:primary")
		ql2, _ := findSeg(irLeft.Rows[2], "quota:secondary")
		if !strings.Contains(segText(ql1), "420 req") {
			t.Errorf("LeftText lost in quota:primary: %q", segText(ql1))
		}
		if !strings.Contains(segText(ql2), "<1m") {
			t.Errorf("ResetInSec=45 should format as <1m, got %q", segText(ql2))
		}

		// (c) Pi req/tok/limit buckets preserved verbatim.
		stPi := makeMatrixState("sub_single", "busy")
		stPi.HostID = "pi"
		stPi.Quotas = []hud.QuotaBucket{
			{ID: "req", Label: "req", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 90},
			{ID: "tok", Label: "tok", Ratio: hud.MetricRatio{UsedPct: 40, HasPct: true}, ResetInSec: 120},
			{ID: "limit", Label: "limit", Ratio: hud.MetricRatio{UsedPct: 100, HasPct: true}, ResetInSec: 45},
		}
		irPi := b.Build(stPi, prof, 120)
		qPi, okPi := findSeg(irPi.Rows[1], "quota:primary")
		if !okPi {
			t.Fatalf("Pi req/tok/limit missing quota:primary")
		}
		piTxt := segText(qPi)
		for _, want := range []string{"req ", "tok ", "limit ", "75%", "40%", "100%", "<1m"} {
			if !strings.Contains(piTxt, want) {
				t.Errorf("Pi non-standard bucket missing %q in %q", want, piTxt)
			}
		}

		// (d) Agy & Codex non-standard windows (gemini-15h, 3p-25h, gemini-17d, codex monthly) NOT misclassified as 5h/7d!
		stNonStd := makeMatrixState("sub_dual", "busy")
		stNonStd.Quotas = []hud.QuotaBucket{
			{ID: "gemini-5h", Label: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 20, HasPct: true}},
			{ID: "gemini-15h", Label: "gemini-15h", Ratio: hud.MetricRatio{UsedPct: 45, HasPct: true}},
			{ID: "gemini-17d", Label: "gemini-17d", Ratio: hud.MetricRatio{UsedPct: 60, HasPct: true}},
			{ID: "3p-25h", Label: "3p-25h", Ratio: hud.MetricRatio{UsedPct: 15, HasPct: true}},
		}
		irNonStd := b.Build(stNonStd, prof, 120)
		qn1, okN1 := findSeg(irNonStd.Rows[1], "quota:primary")
		qn2, okN2 := findSeg(irNonStd.Rows[2], "quota:secondary")
		if !okN1 || !okN2 {
			t.Fatalf("Agy non-standard windows lost quota slots: ok1=%v ok2=%v", okN1, okN2)
		}
		if !strings.Contains(segText(qn1), " 15h ") || !strings.Contains(segText(qn1), " 17d ") || strings.Count(segText(qn1), " 5h ") != 1 {
			t.Errorf("Agy gemini-15h/gemini-17d misclassified as 5h/7d: %q", segText(qn1))
		}
		if !strings.Contains(segText(qn2), " 25h ") || strings.Contains(segText(qn2), " 5h ") {
			t.Errorf("Agy 3p-25h misclassified as 5h: %q", segText(qn2))
		}

		// (e) Legacy single-slot "quota" backward compatibility.
		legProf, _ := config.PresetProfile("full")
		legProf.Layout.Rows = []config.RowSpec{{Left: []string{"model"}, Right: []string{"quota"}}}
		legProf.ExplicitWideRows = true
		irLeg := b.Build(makeMatrixState("sub_dual", "busy"), legProf, 120)
		qLeg, okLeg := findSeg(irLeg.Rows[0], "quota")
		if !okLeg || !strings.Contains(segText(qLeg), "Gemini") || !strings.Contains(segText(qLeg), "3P") {
			t.Errorf("legacy single-slot quota broken: ok=%v text=%q", okLeg, segText(qLeg))
		}
	})
}
