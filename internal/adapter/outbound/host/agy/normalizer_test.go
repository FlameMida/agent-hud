package agy_test

import (
	"testing"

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
