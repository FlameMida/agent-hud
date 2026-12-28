package agy_test

import (
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
)

func TestAgyNormalizerQuotaFamilyGroupingAndDistinctIDs(t *testing.T) {
	raw := []byte(`{
		"model": {"display_name": "Gemini 4 Neon (XHigh)", "effort": "xhigh"},
		"quota": {
			"3p-weekly": {"remaining_fraction": 1.0, "reset_in_seconds": 0},
			"3p-5h": {"remaining_fraction": 1.0, "reset_in_seconds": 0},
			"gemini-weekly": {"remaining_fraction": 0.38, "reset_in_seconds": 345600},
			"gemini-5h": {"remaining_fraction": 0.92, "reset_in_seconds": 16860}
		}
	}`)
	st, err := agy.NewNormalizer().Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	wantIDs := []string{"gemini-5h", "gemini-weekly", "3p-5h", "3p-weekly"}
	if len(st.Quotas) != len(wantIDs) {
		t.Fatalf("expected %d quotas, got %d: %+v", len(wantIDs), len(st.Quotas), st.Quotas)
	}
	for i, want := range wantIDs {
		if st.Quotas[i].ID != want {
			t.Fatalf("quota[%d].ID = %q, want %q (all=%+v)", i, st.Quotas[i].ID, want, st.Quotas)
		}
	}
	if st.Quotas[0].ResetInSec != 16860 || st.Quotas[1].ResetInSec != 345600 {
		t.Fatalf("expected reset_in_seconds parsed: got %d, %d", st.Quotas[0].ResetInSec, st.Quotas[1].ResetInSec)
	}
}

func TestAgyDetectWidthAndUTC(t *testing.T) {
	norm := agy.NewNormalizer()

	for _, w := range []int{1, 2, 8, 16} {
		raw := []byte(`{"terminal_width":` + string(rune('0'+w)) + `}`)
		if w >= 10 {
			raw = []byte(`{"terminal_width":16}`)
		}
		if got := norm.DetectWidth(raw, nil, 0); got != w {
			t.Fatalf("DetectWidth(terminal_width=%d) = %d, want %d", w, got, w)
		}
	}
	for _, tc := range []struct {
		cols string
		want int
	}{
		{"1", 1}, {"2", 2}, {"8", 8}, {"16", 16},
	} {
		if got := norm.DetectWidth(nil, map[string]string{"COLUMNS": tc.cols}, 0); got != tc.want {
			t.Fatalf("DetectWidth(COLUMNS=%s) = %d, want %d", tc.cols, got, tc.want)
		}
	}
	if got := norm.DetectWidth(nil, nil, 0); got != 120 {
		t.Fatalf("DetectWidth(default) = %d, want 120", got)
	}

	raw := []byte(`{
		"cwd": "/tmp/repo ",
		"quota": {
			"gemini-5h": {
				"remaining_fraction": 0.6,
				"reset_time": "2026-12-14T20:00:00+08:00"
			}
		}
	}`)
	st, err := norm.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	wantUnix := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC).Unix()
	if len(st.Quotas) != 1 || st.Quotas[0].ResetAtUnix != wantUnix {
		t.Fatalf("ResetAtUnix = %+v, want %d", st.Quotas, wantUnix)
	}
	if st.Workspace.CWD != "/tmp/repo " || st.Workspace.ProjectName != "repo " {
		t.Fatalf("trailing space CWD must be preserved: CWD=%q ProjectName=%q", st.Workspace.CWD, st.Workspace.ProjectName)
	}
}

func TestAgyNonStandardQuotaWindowPreservation(t *testing.T) {
	raw := []byte(`{
		"model": {"display_name": "Gemini 3 Pro"},
		"quota": {
			"gemini-5h": {"remaining_fraction": 0.80, "reset_in_seconds": 3600},
			"gemini-15h": {"remaining_fraction": 0.55, "reset_in_seconds": 7200},
			"3p-25h": {"remaining_fraction": 0.85, "reset_in_seconds": 10800},
			"gemini-17d": {"remaining_fraction": 0.40, "reset_in_seconds": 187200}
		}
	}`)
	st, err := agy.NewNormalizer().Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if len(st.Quotas) != 4 {
		t.Fatalf("expected all 4 distinct quota buckets preserved, got %d: %+v", len(st.Quotas), st.Quotas)
	}
	gotIDs := make(map[string]float64, len(st.Quotas))
	for _, q := range st.Quotas {
		gotIDs[q.ID] = q.Ratio.UsedPct
	}
	for id, wantPct := range map[string]float64{
		"gemini-5h":  20,
		"gemini-15h": 45,
		"3p-25h":     15,
		"gemini-17d": 60,
	} {
		gotPct, ok := gotIDs[id]
		if !ok {
			t.Errorf("non-standard quota ID %q was misnormalized/dropped; got IDs=%v", id, gotIDs)
		} else if gotPct != wantPct {
			t.Errorf("quota %q UsedPct=%v, want %v", id, gotPct, wantPct)
		}
	}
}
