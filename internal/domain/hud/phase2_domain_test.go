package hud_test

import (
	"math"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func permuteInts(n int) [][]int {
	nums := make([]int, n)
	for i := range nums {
		nums[i] = i
	}
	var res [][]int
	var gen func(k int)
	gen = func(k int) {
		if k == 1 {
			cp := make([]int, n)
			copy(cp, nums)
			res = append(res, cp)
			return
		}
		gen(k - 1)
		for i := 0; i < k-1; i++ {
			if k%2 == 0 {
				nums[i], nums[k-1] = nums[k-1], nums[i]
			} else {
				nums[0], nums[k-1] = nums[k-1], nums[0]
			}
			gen(k - 1)
		}
	}
	gen(n)
	return res
}

func makePassiveObs(resetAt int64, pct float64, savedAt int64) hud.QuotaObservation {
	return hud.QuotaObservation{
		BucketID:    "5h",
		Label:       "5h",
		SourceKind:  hud.QuotaSourcePassive,
		SavedAtUnix: savedAt,
		ResetSource: "absolute",
		ResetAtUnix: resetAt,
		UsedPct:     pct,
		HasPct:      true,
	}
}

func TestProjectQuotaBucketLossless64PermutationsAnd65Overflow(t *testing.T) {
	const ttlSec = 300
	const tolSec = 120

	t.Run("3-point bridge 6 permutations converge to 90%", func(t *testing.T) {
		base := []hud.QuotaObservation{
			makePassiveObs(1000, 90, 600),
			makePassiveObs(1090, 60, 600),
			makePassiveObs(1180, 20, 600),
		}
		for _, p := range permuteInts(len(base)) {
			var acc []hud.QuotaObservation
			for _, idx := range p {
				acc = append(acc, base[idx])
				acc = hud.BoundQuotaObservations(acc, 600, ttlSec, tolSec)
			}
			got, ok := hud.ProjectQuotaBucket(acc, 600, ttlSec, tolSec)
			if !ok || got.Ratio.UsedPct != 90 {
				t.Fatalf("perm %v: got (%v, ok=%v), want 90%%", p, got.Ratio.UsedPct, ok)
			}
		}
	})

	t.Run("4-point bridge 24 permutations converge to 90%", func(t *testing.T) {
		base := []hud.QuotaObservation{
			makePassiveObs(1000, 90, 600),
			makePassiveObs(1090, 60, 600),
			makePassiveObs(1180, 20, 600),
			makePassiveObs(1270, 10, 600),
		}
		for _, p := range permuteInts(len(base)) {
			var acc []hud.QuotaObservation
			for _, idx := range p {
				acc = append(acc, base[idx])
				acc = hud.BoundQuotaObservations(acc, 600, ttlSec, tolSec)
			}
			got, ok := hud.ProjectQuotaBucket(acc, 600, ttlSec, tolSec)
			if !ok || got.Ratio.UsedPct != 90 {
				t.Fatalf("perm %v: got (%v, ok=%v), want 90%%", p, got.Ratio.UsedPct, ok)
			}
		}
	})

	t.Run("5-point auth+passive 120 permutations converge to 25%", func(t *testing.T) {
		base := []hud.QuotaObservation{
			{
				BucketID:       "5h",
				Label:          "5h",
				SourceKind:     hud.QuotaSourceAuthoritative,
				ObservedAtUnix: 600,
				SavedAtUnix:    600,
				ResetSource:    "absolute",
				ResetAtUnix:    1000,
				UsedPct:        25,
				HasPct:         true,
			},
			makePassiveObs(1100, 35, 600),
			makePassiveObs(1200, 35, 600),
			makePassiveObs(1300, 35, 600),
			makePassiveObs(1400, 35, 600),
		}
		for _, p := range permuteInts(len(base)) {
			var acc []hud.QuotaObservation
			for _, idx := range p {
				acc = append(acc, base[idx])
				acc = hud.BoundQuotaObservations(acc, 600, ttlSec, tolSec)
			}
			got, ok := hud.ProjectQuotaBucket(acc, 600, ttlSec, tolSec)
			if !ok || got.Ratio.UsedPct != 25 || !got.Authoritative {
				t.Fatalf("perm %v: got (pct=%v, auth=%v, ok=%v), want 25%% authoritative", p, got.Ratio.UsedPct, got.Authoritative, ok)
			}
		}
	})

	t.Run("grid boundary 18149 vs 18151 converges to 90%", func(t *testing.T) {
		base := []hud.QuotaObservation{
			makePassiveObs(18149, 90, 18000),
			makePassiveObs(18151, 20, 18000),
		}
		for _, p := range permuteInts(2) {
			obs := []hud.QuotaObservation{base[p[0]], base[p[1]]}
			bounded := hud.BoundQuotaObservations(obs, 18000, ttlSec, tolSec)
			got, ok := hud.ProjectQuotaBucket(bounded, 18000, ttlSec, tolSec)
			if !ok || got.Ratio.UsedPct != 90 {
				t.Fatalf("perm %v: got (%v, ok=%v), want 90%%", p, got.Ratio.UsedPct, ok)
			}
		}
	})

	t.Run("6-step TTL progression returns 90/80/70/60/50/20%", func(t *testing.T) {
		obs := []hud.QuotaObservation{
			makePassiveObs(1000, 90, 500),
			makePassiveObs(1000, 80, 520),
			makePassiveObs(1000, 70, 540),
			makePassiveObs(1000, 60, 560),
			makePassiveObs(1000, 50, 580),
			makePassiveObs(1000, 20, 600),
		}
		bounded := hud.BoundQuotaObservations(obs, 600, ttlSec, tolSec)
		if len(bounded) != 6 {
			t.Fatalf("expected lossless 6 observations, got %d", len(bounded))
		}
		steps := []struct {
			now  int64
			want float64
		}{
			{600, 90},
			{801, 80},
			{821, 70},
			{841, 60},
			{861, 50},
			{881, 20},
		}
		for _, st := range steps {
			got, ok := hud.ProjectQuotaBucket(bounded, st.now, ttlSec, tolSec)
			if !ok || got.Ratio.UsedPct != st.want {
				t.Fatalf("at T=%d: got (%v, ok=%v), want %v%%", st.now, got.Ratio.UsedPct, ok, st.want)
			}
		}
	})

	t.Run("mixed absolute and trusted relative cluster together to 25%", func(t *testing.T) {
		obs := []hud.QuotaObservation{
			{
				BucketID:       "5h",
				Label:          "5h",
				SourceKind:     hud.QuotaSourceAuthoritative,
				ObservedAtUnix: 600,
				SavedAtUnix:    600,
				ResetSource:    "relative",
				ResetInSec:     400, // anchors to 1000
				UsedPct:        25,
				HasPct:         true,
			},
			makePassiveObs(1050, 40, 600),
		}
		bounded := hud.BoundQuotaObservations(obs, 600, ttlSec, tolSec)
		got, ok := hud.ProjectQuotaBucket(bounded, 600, ttlSec, tolSec)
		if !ok || got.Ratio.UsedPct != 25 || got.ResetAtUnix != 1000 {
			t.Fatalf("got (pct=%v, resetAt=%d, ok=%v), want 25%% @ 1000", got.Ratio.UsedPct, got.ResetAtUnix, ok)
		}
	})

	t.Run("timeless passive relative never bakes now into ResetAtUnix", func(t *testing.T) {
		obs := []hud.QuotaObservation{
			{
				BucketID:    "5h",
				Label:       "5h",
				SourceKind:  hud.QuotaSourcePassive,
				SavedAtUnix: 600,
				ResetSource: "relative",
				ResetInSec:  3600,
				UsedPct:     42,
				HasPct:      true,
			},
		}
		bounded := hud.BoundQuotaObservations(obs, 600, ttlSec, tolSec)
		if len(bounded) != 1 || bounded[0].EffectiveResetAt != 0 || bounded[0].ResetAtUnix != 0 {
			t.Fatalf("timeless passive relative baked reset timestamp: %+v", bounded)
		}
		got, ok := hud.ProjectQuotaBucket(bounded, 600, ttlSec, tolSec)
		if !ok || got.Ratio.UsedPct != 42 || got.ResetAtUnix != 0 {
			t.Fatalf("got (pct=%v, resetAt=%d, ok=%v), want 42%% with ResetAtUnix=0", got.Ratio.UsedPct, got.ResetAtUnix, ok)
		}
	})

	t.Run("65 overflow locks current winner 90%", func(t *testing.T) {
		obs := make([]hud.QuotaObservation, 0, 65)
		obs = append(obs, makePassiveObs(1000, 90, 500))
		for i := 1; i <= 64; i++ {
			obs = append(obs, makePassiveObs(1000, float64(i), int64(500+i)))
		}
		bounded := hud.BoundQuotaObservations(obs, 600, ttlSec, tolSec)
		if len(bounded) != 64 {
			t.Fatalf("expected bounded len 64, got %d", len(bounded))
		}
		got, ok := hud.ProjectQuotaBucket(bounded, 600, ttlSec, tolSec)
		if !ok || got.Ratio.UsedPct != 90 {
			t.Fatalf("65 overflow failed to preserve winner: got (%v, ok=%v), want 90%%", got.Ratio.UsedPct, ok)
		}
	})

	t.Run("QuotaBucketOrder deterministic ordering", func(t *testing.T) {
		if !(hud.QuotaBucketOrder("5h") < hud.QuotaBucketOrder("7d")) {
			t.Fatalf("expected 5h before 7d")
		}
		if !(hud.QuotaBucketOrder("req") < hud.QuotaBucketOrder("tok")) {
			t.Fatalf("expected req before tok")
		}
	})
}

func TestComputeSpeedSummaryThreeTierMathAndGuards(t *testing.T) {
	const nowMs int64 = 100_000

	t.Run("rejects invalid samples and applies 500ms floor and same-source session avg", func(t *testing.T) {
		samples := []hud.SpeedSample{
			{OutputTokens: 0, EffectiveGenMs: 1000, CompletedAtMs: nowMs - 5000},                                                             // output <= 0 rejected
			{OutputTokens: -10, EffectiveGenMs: 1000, CompletedAtMs: nowMs - 5000},                                                           // output <= 0 rejected
			{OutputTokens: 100, EffectiveGenMs: -1, CompletedAtMs: nowMs - 5000},                                                             // negative duration rejected
			{OutputTokens: 100, EffectiveGenMs: 15*60*1000 + 1, CompletedAtMs: nowMs - 5000},                                                 // > 15m rejected
			{OutputTokens: 100, EffectiveGenMs: 1000, CompletedAtMs: nowMs + 5001},                                                           // > +5000ms future rejected
			{OutputTokens: 100, EffectiveGenMs: 100, CompletedAtMs: nowMs - 3000, TTFTMs: 400, TTFTProvenance: hud.SpeedProvenanceEstimated}, // denom clamped to 500ms -> 200 tok/s
			{OutputTokens: 300, EffectiveGenMs: 1500, CompletedAtMs: nowMs - 1000, TTFTMs: 800, TTFTProvenance: hud.SpeedProvenanceMeasured}, // denom 1500ms -> 200 tok/s
		}
		got := hud.ComputeSpeedSummary(samples, nil, 0, nowMs)
		if got == nil {
			t.Fatalf("expected non-nil SpeedInfo")
		}
		if got.SampleCount != 2 {
			t.Fatalf("SampleCount = %d, want 2", got.SampleCount)
		}
		// Session avg: (100 + 300) * 1000 / (500 + 1500) = 200 tok/s
		if math.Abs(got.SessionAvgTokSec-200.0) > 1e-6 {
			t.Fatalf("SessionAvgTokSec = %v, want 200", got.SessionAvgTokSec)
		}
		// Tier 3 idle: last measured sample -> 300*1000/1500 = 200 tok/s
		if math.Abs(got.CurrentTokSec-200.0) > 1e-6 || got.CurrentProvenance != hud.SpeedProvenanceMeasured {
			t.Fatalf("Current = (%v, %s), want (200, measured)", got.CurrentTokSec, got.CurrentProvenance)
		}
		if got.TTFTMs != 800 || got.TTFTProvenance != hud.SpeedProvenanceMeasured {
			t.Fatalf("TTFT = (%d, %s), want (800, measured)", got.TTFTMs, got.TTFTProvenance)
		}
	})

	t.Run("rejects NaN/Inf live stream and enforces tier1 measured vs estimated", func(t *testing.T) {
		samples := []hud.SpeedSample{
			{OutputTokens: 200, EffectiveGenMs: 2000, CompletedAtMs: nowMs - 2000}, // 100 tok/s
		}
		// NaN/Inf live ignored -> falls back to idle sample
		nanLive := &hud.LiveStreamSpeed{TokSec: math.NaN(), HasTrueDelta: true, ElapsedMs: 1000, Provenance: hud.SpeedProvenanceMeasured, ObservedAtMs: nowMs}
		got := hud.ComputeSpeedSummary(samples, nanLive, 0, nowMs)
		if got == nil || math.Abs(got.CurrentTokSec-100.0) > 1e-6 || got.CurrentProvenance != hud.SpeedProvenanceMeasured {
			t.Fatalf("NaN live not rejected: %+v", got)
		}

		// Live true delta >= 500ms -> measured
		trueLive := &hud.LiveStreamSpeed{TokSec: 150, HasTrueDelta: true, ElapsedMs: 800, Provenance: hud.SpeedProvenanceMeasured, TTFTMs: 350, TTFTProvenance: hud.SpeedProvenanceMeasured, ObservedAtMs: nowMs}
		got = hud.ComputeSpeedSummary(samples, trueLive, nowMs-800, nowMs)
		if got == nil || math.Abs(got.CurrentTokSec-150.0) > 1e-6 || got.CurrentProvenance != hud.SpeedProvenanceMeasured || got.TTFTMs != 350 {
			t.Fatalf("true delta live mismatch: %+v", got)
		}

		// Live without true watermark advance -> must be estimated (never measured)
		charLive := &hud.LiveStreamSpeed{TokSec: 88, HasTrueDelta: false, ElapsedMs: 900, Provenance: hud.SpeedProvenanceMeasured, ObservedAtMs: nowMs}
		got = hud.ComputeSpeedSummary(samples, charLive, nowMs-900, nowMs)
		if got == nil || math.Abs(got.CurrentTokSec-88.0) > 1e-6 || got.CurrentProvenance != hud.SpeedProvenanceEstimated {
			t.Fatalf("char-estimate live must be estimated: %+v", got)
		}
	})

	t.Run("tier2 non-streaming in-flight <= 300s uses weighted last 3 samples, > 300s expires to tier3", func(t *testing.T) {
		samples := []hud.SpeedSample{
			{OutputTokens: 1000, EffectiveGenMs: 1000, CompletedAtMs: nowMs - 10000}, // older 4th sample (excluded from last 3)
			{OutputTokens: 100, EffectiveGenMs: 1000, CompletedAtMs: nowMs - 4000},   // 100 tok/s
			{OutputTokens: 200, EffectiveGenMs: 2000, CompletedAtMs: nowMs - 3000},   // 100 tok/s
			{OutputTokens: 400, EffectiveGenMs: 1000, CompletedAtMs: nowMs - 2000},   // 400 tok/s
		}
		// Last 3 weighted: (100+200+400)*1000 / (1000+2000+1000) = 700000 / 4000 = 175 tok/s
		got := hud.ComputeSpeedSummary(samples, nil, nowMs-5000, nowMs)
		if got == nil || !got.InFlight || got.CurrentProvenance != hud.SpeedProvenanceEstimated || math.Abs(got.CurrentTokSec-175.0) > 1e-6 {
			t.Fatalf("in-flight tier2 mismatch: %+v, want 175 estimated", got)
		}

		// In-flight > 300s expires -> falls back to Tier 3 last measured (400 tok/s)
		expired := hud.ComputeSpeedSummary(samples, nil, nowMs-300_001, nowMs)
		if expired == nil || expired.InFlight || expired.CurrentProvenance != hud.SpeedProvenanceMeasured || math.Abs(expired.CurrentTokSec-400.0) > 1e-6 {
			t.Fatalf("expired in-flight mismatch: %+v, want 400 measured and InFlight=false", expired)
		}
	})
}
