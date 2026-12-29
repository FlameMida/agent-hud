package layout_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func cloneIR(ir layout.LayoutIR) layout.LayoutIR {
	cp := ir
	if len(ir.Rows) > 0 {
		cp.Rows = append([]layout.RowNode(nil), ir.Rows...)
	}
	return cp
}

func rowRoles(ir layout.LayoutIR) []layout.RowRole {
	out := make([]layout.RowRole, len(ir.Rows))
	for i, r := range ir.Rows {
		out[i] = r.Role
	}
	return out
}

func TestVerticalBudgetPriorityTruthTableAndPublicApply(t *testing.T) {
	b := layout.NewBuilder(multiLocaleStubTranslator{})
	prof, _ := config.PresetProfile("full")

	// 1. Real 4-row wide Claude busy state -> [identity, metrics, activity, bottom].
	wideState := hud.CanonicalState{
		HostID:      "claude",
		Status:      hud.AgentStatus{State: "working"},
		Model:       hud.ModelInfo{DisplayName: "Opus 4.6"},
		Context:     hud.MetricRatio{Used: 420_000, Limit: 1_000_000, HasLimit: true, UsedPct: 42, HasPct: true},
		Workspace:   hud.WorkspaceInfo{HomeDir: "/Users/maverick", ProjectDir: "/Users/maverick/workspace/agent-hud"},
		Git:         &hud.GitInfo{Branch: "main", Dirty: true},
		DurationSec: 840,
		Tokens:      &hud.TokenStats{Total: 142500, Input: 118000, Output: 24500, CacheRatio: &hud.MetricRatio{UsedPct: 88, HasPct: true}},
		Quotas:      []hud.QuotaBucket{{ID: "5h", Ratio: hud.MetricRatio{UsedPct: 40, HasPct: true}, ResetInSec: 3600}},
		Tools:       []hud.ToolChip{{ID: "t1", Name: "read_file", Target: "builder.go", Running: true, DurationMs: 400}},
		Activity:    &hud.ActivitySummary{ToolsCompleted: 4},
		MCP:         &hud.MCPInfo{UsedServers: []string{"codegraph"}, ServerCount: 1},
		Speed:       &hud.SpeedInfo{CurrentTokSec: 74, SessionAvgTokSec: 62, SampleCount: 3},
	}
	wideIR := b.Build(wideState, prof, 120)
	wantWideBase := []layout.RowRole{
		layout.RowRoleIdentity,
		layout.RowRoleMetrics,
		layout.RowRoleActivity,
		layout.RowRoleBottom,
	}
	if got := rowRoles(wideIR); !reflect.DeepEqual(got, wantWideBase) {
		t.Fatalf("4-row wide base roles = %v, want %v", got, wantWideBase)
	}

	// 2. Real 5-row Agy narrow busy state -> [identity, metrics, primary_quota, secondary_quota, bottom].
	agyState := wideState
	agyState.HostID = "agy"
	agyState.Quotas = []hud.QuotaBucket{
		{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetInSec: 6420},
		{ID: "gemini-7d", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 4 * 86400},
		{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 12, HasPct: true}, ResetInSec: 11700},
		{ID: "3p-7d", Ratio: hud.MetricRatio{UsedPct: 24, HasPct: true}, ResetInSec: 5 * 86400},
	}
	agyState.Env = &hud.EnvInfo{SandboxKnown: true, SandboxOn: true}
	agyNarrowIR := b.Build(agyState, prof, 80)
	wantAgyBase := []layout.RowRole{
		layout.RowRoleIdentity,
		layout.RowRoleMetrics,
		layout.RowRolePrimaryQuota,
		layout.RowRoleSecondaryQuota,
		layout.RowRoleBottom,
	}
	if got := rowRoles(agyNarrowIR); !reflect.DeepEqual(got, wantAgyBase) {
		t.Fatalf("5-row Agy narrow base roles = %v, want %v", got, wantAgyBase)
	}

	// 3. Full truth table for ApplyVerticalBudgetWithCapacity across hudCapacity = 0..5 x {no Notice, with Notice}.
	type capCase struct {
		cap        int
		withNotice bool
		wantRoles  []layout.RowRole
		wantNotice bool
	}

	wideTable := []capCase{
		{0, false, []layout.RowRole{}, false},
		{1, false, []layout.RowRole{layout.RowRoleIdentity}, false},
		{2, false, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics}, false},
		{3, false, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics, layout.RowRoleBottom}, false},
		{4, false, wantWideBase, false},
		{5, false, wantWideBase, false},
		{0, true, []layout.RowRole{}, false},
		{1, true, []layout.RowRole{layout.RowRoleIdentity}, false},
		{2, true, []layout.RowRole{layout.RowRoleIdentity}, true},
		{3, true, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics}, true},
		{4, true, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics, layout.RowRoleBottom}, true},
		{5, true, wantWideBase, true},
	}
	for _, tc := range wideTable {
		t.Run(fmt.Sprintf("wide4_cap%d_notice%v", tc.cap, tc.withNotice), func(t *testing.T) {
			ir := cloneIR(wideIR)
			if tc.withNotice {
				ir.Notice = "Config error"
			}
			layout.ApplyVerticalBudgetWithCapacity(&ir, tc.cap)
			if got := rowRoles(ir); !reflect.DeepEqual(got, tc.wantRoles) {
				t.Errorf("roles = %v, want %v", got, tc.wantRoles)
			}
			if gotNotice := ir.Notice != ""; gotNotice != tc.wantNotice {
				t.Errorf("hasNotice = %v, want %v", gotNotice, tc.wantNotice)
			}
		})
	}

	agyTable := []capCase{
		{0, false, []layout.RowRole{}, false},
		{1, false, []layout.RowRole{layout.RowRoleIdentity}, false},
		{2, false, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics}, false},
		{3, false, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics, layout.RowRoleBottom}, false},
		{4, false, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics, layout.RowRolePrimaryQuota, layout.RowRoleBottom}, false},
		{5, false, wantAgyBase, false},
		{0, true, []layout.RowRole{}, false},
		{1, true, []layout.RowRole{layout.RowRoleIdentity}, false},
		{2, true, []layout.RowRole{layout.RowRoleIdentity}, true},
		{3, true, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics}, true},
		{4, true, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics, layout.RowRoleBottom}, true},
		{5, true, []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics, layout.RowRolePrimaryQuota, layout.RowRoleBottom}, true},
	}
	for _, tc := range agyTable {
		t.Run(fmt.Sprintf("agy5_cap%d_notice%v", tc.cap, tc.withNotice), func(t *testing.T) {
			ir := cloneIR(agyNarrowIR)
			if tc.withNotice {
				ir.Notice = "Config error"
			}
			layout.ApplyVerticalBudgetWithCapacity(&ir, tc.cap)
			if got := rowRoles(ir); !reflect.DeepEqual(got, tc.wantRoles) {
				t.Errorf("roles = %v, want %v", got, tc.wantRoles)
			}
			if gotNotice := ir.Notice != ""; gotNotice != tc.wantNotice {
				t.Errorf("hasNotice = %v, want %v", gotNotice, tc.wantNotice)
			}
		})
	}

	// 4. Public ApplyVerticalBudget with real reachable (heightBudget, reserved, Notice, ext) combinations.
	t.Run("public_apply_agy5_notice_stable_height_and_ext", func(t *testing.T) {
		// H=24, reserved=6, ext=false, Notice -> normalHeight=5, stableMax=5, hudCap=5 -> bodyCap=4 -> drops R4(secondary_quota)!
		ir1 := cloneIR(agyNarrowIR)
		ir1.Notice = "Config error"
		layout.ApplyVerticalBudget(&ir1, 24, 6, false)
		want1 := []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics, layout.RowRolePrimaryQuota, layout.RowRoleBottom}
		if got := rowRoles(ir1); !reflect.DeepEqual(got, want1) || ir1.Notice == "" {
			t.Errorf("H=24 ext=false Notice: roles=%v notice=%q, want %v + notice", got, ir1.Notice, want1)
		}

		// H=24, reserved=6, ext=true, Notice -> stableMax=5, hudCap=4 -> bodyCap=3 -> drops R4+R3 keeping [R1,R2,R5] + Notice!
		ir2 := cloneIR(agyNarrowIR)
		ir2.Notice = "Config error"
		layout.ApplyVerticalBudget(&ir2, 24, 6, true)
		want2 := []layout.RowRole{layout.RowRoleIdentity, layout.RowRoleMetrics, layout.RowRoleBottom}
		if got := rowRoles(ir2); !reflect.DeepEqual(got, want2) || ir2.Notice == "" {
			t.Errorf("H=24 ext=true Notice: roles=%v notice=%q, want %v + notice", got, ir2.Notice, want2)
		}

		// H=12, reserved=6, ext=false, no Notice -> hardMax=3, hudCap=3 -> bodyCap=3 -> [R1,R2,R5]!
		ir3 := cloneIR(agyNarrowIR)
		layout.ApplyVerticalBudget(&ir3, 12, 6, false)
		if got := rowRoles(ir3); !reflect.DeepEqual(got, want2) {
			t.Errorf("H=12 ext=false no Notice: roles=%v, want %v", got, want2)
		}
	})
}
