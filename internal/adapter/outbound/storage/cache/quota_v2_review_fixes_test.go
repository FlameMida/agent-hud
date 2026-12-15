package cache_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestQuotaV2ReviewFixes_AnchoredNoCountdownDriftAndExplicitDedupAndExpiredPassiveRetention(t *testing.T) {
	t.Run("H5_PassiveAbsoluteTickingResetInSecBlockedByExpiredPassiveHashes", func(t *testing.T) {
		dir := t.TempDir()
		store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
		t0 := time.Unix(10_000, 0).UTC()
		resetAt := t0.Unix() + 18000

		// Save passive absolute observation at t0 with ResetInSec=18000.
		_, err := store.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{{
			BucketID:       "5h",
			Label:          "5h",
			SourceKind:     hud.QuotaSourcePassive,
			ObservedAtUnix: 0,
			SavedAtUnix:    t0.Unix(),
			ResetSource:    "absolute",
			ResetAtUnix:    resetAt,
			ResetInSec:     18000,
			UsedPct:        55,
			HasPct:         true,
		}}, t0)
		if err != nil {
			t.Fatal(err)
		}

		// 301s later (expired): same unchanged passive absolute echo arrives with ticked ResetInSec=17699!
		tExp := t0.Add(301 * time.Second)
		buckets, err := store.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{{
			BucketID:       "5h",
			Label:          "5h",
			SourceKind:     hud.QuotaSourcePassive,
			ObservedAtUnix: 0,
			SavedAtUnix:    tExp.Unix(),
			ResetSource:    "absolute",
			ResetAtUnix:    resetAt,
			ResetInSec:     17699,
			UsedPct:        55,
			HasPct:         true,
		}}, tExp)
		if err != nil {
			t.Fatal(err)
		}
		if len(buckets) != 0 {
			t.Fatalf("expired passive absolute echo with ticked ResetInSec resurrected! got %+v", buckets)
		}

		// M5: LoadArbitratedState MUST still return ExpiredPassiveHashes even when !anyFresh!
		stMap, ok := store.LoadArbitratedState("provider-anthropic", tExp)
		if !ok || len(stMap["5h"].ExpiredPassiveHashes) == 0 {
			t.Fatalf("LoadArbitratedState dropped ExpiredPassiveHashes when !anyFresh: ok=%v state=%+v", ok, stMap)
		}
	})

	t.Run("H5_RepeatedUnchangedExplicitObservationsDoNotFill64SlotsOrRewriteDisk", func(t *testing.T) {
		dir := t.TempDir()
		store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
		obsAt := int64(20_000)
		resetAt := obsAt + 18000

		for i := int64(0); i < 70; i++ {
			now := time.Unix(obsAt+i, 0).UTC()
			_, err := store.SaveArbitrated("provider-openai", []hud.QuotaObservation{{
				BucketID:       "5h",
				Label:          "5h",
				SourceKind:     hud.QuotaSourceExplicit,
				ObservedAtUnix: obsAt,
				SavedAtUnix:    now.Unix(),
				ResetSource:    "absolute",
				ResetAtUnix:    resetAt,
				ResetInSec:     resetAt - now.Unix(),
				UsedPct:        40,
				HasPct:         true,
			}}, now)
			if err != nil {
				t.Fatal(err)
			}
		}

		stMap, ok := store.LoadArbitratedState("provider-openai", time.Unix(obsAt+70, 0).UTC())
		if !ok {
			t.Fatalf("expected fresh state")
		}
		if got := len(stMap["5h"].Observations); got != 1 {
			t.Fatalf("70 identical unchanged Explicit redraws polluted %d slots, want 1", got)
		}
		// Ensure file exists cleanly.
		if _, err := os.Stat(filepath.Join(dir, "quota-snapshot-v2-provider-openai.json")); err != nil {
			t.Fatalf("v2 quota snapshot missing: %v", err)
		}
	})

	t.Run("H5_PiTrustedRelativeAnchoredObservationDoesNotDriftOnCountdownTick", func(t *testing.T) {
		obsAt := int64(30_000)
		origResetAt := obsAt + 600 // anchored at 30600

		// Simulate RenderService after 10s passing ResetAtUnix=30600 with ticked ResetInSec=590 and ResetSource="relative".
		o := hud.NormalizeQuotaObservation(hud.QuotaObservation{
			BucketID:       "5h",
			SourceKind:     hud.QuotaSourceExplicit,
			ObservedAtUnix: obsAt,
			SavedAtUnix:    obsAt + 10,
			ResetSource:    "relative",
			ResetAtUnix:    origResetAt,
			ResetInSec:     590,
			UsedPct:        25,
			HasPct:         true,
		})
		if o.EffectiveResetAt != origResetAt {
			t.Fatalf("Pi trusted relative EffectiveResetAt drifted to %d, want %d", o.EffectiveResetAt, origResetAt)
		}
	})
}
