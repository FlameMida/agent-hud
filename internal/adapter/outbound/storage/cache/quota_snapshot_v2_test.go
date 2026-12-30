package cache_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func permuteIndices(n int) [][]int {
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

func passiveObs(resetAt int64, pct float64, savedAt int64) hud.QuotaObservation {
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

func TestQuotaV2BridgePermutationsDiskReload100PercentConvergent(t *testing.T) {
	t.Run("3-point bridge 6 permutations disk reload converge to 90%", func(t *testing.T) {
		base := []hud.QuotaObservation{
			passiveObs(1000, 90, 600),
			passiveObs(1090, 60, 600),
			passiveObs(1180, 20, 600),
		}
		now := time.Unix(600, 0).UTC()
		for _, p := range permuteIndices(len(base)) {
			dir := t.TempDir()
			store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
			for _, idx := range p {
				if _, err := store.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{base[idx]}, now); err != nil {
					t.Fatalf("SaveArbitrated perm %v: %v", p, err)
				}
			}
			// Reload through a fresh store instance from disk (v2 file).
			v2Path := filepath.Join(dir, "quota-snapshot-v2-provider-anthropic.json")
			if _, err := os.Stat(v2Path); err != nil {
				t.Fatalf("expected version-isolated v2 file %s: %v", v2Path, err)
			}
			reloaded := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
			buckets, ok := reloaded.LoadFresh("provider-anthropic", now)
			if !ok || len(buckets) != 1 || buckets[0].Ratio.UsedPct != 90 {
				t.Fatalf("perm %v reload: got (%+v, ok=%v), want 90%%", p, buckets, ok)
			}
		}
	})

	t.Run("4-point bridge 24 permutations disk reload converge to 90%", func(t *testing.T) {
		base := []hud.QuotaObservation{
			passiveObs(1000, 90, 600),
			passiveObs(1090, 60, 600),
			passiveObs(1180, 20, 600),
			passiveObs(1270, 10, 600),
		}
		now := time.Unix(600, 0).UTC()
		for _, p := range permuteIndices(len(base)) {
			dir := t.TempDir()
			store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
			for _, idx := range p {
				if _, err := store.SaveArbitrated("provider-openai", []hud.QuotaObservation{base[idx]}, now); err != nil {
					t.Fatalf("SaveArbitrated perm %v: %v", p, err)
				}
			}
			buckets, ok := cache.NewQuotaSnapshotStore(dir, 5*time.Minute).LoadFresh("provider-openai", now)
			if !ok || len(buckets) != 1 || buckets[0].Ratio.UsedPct != 90 {
				t.Fatalf("perm %v reload: got (%+v, ok=%v), want 90%%", p, buckets, ok)
			}
		}
	})

	t.Run("5-point auth+passive 120 permutations disk reload converge to 25%", func(t *testing.T) {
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
			passiveObs(1100, 35, 600),
			passiveObs(1200, 35, 600),
			passiveObs(1300, 35, 600),
			passiveObs(1400, 35, 600),
		}
		now := time.Unix(600, 0).UTC()
		for _, p := range permuteIndices(len(base)) {
			dir := t.TempDir()
			store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
			for _, idx := range p {
				if _, err := store.SaveArbitrated("agy-111111111111", []hud.QuotaObservation{base[idx]}, now); err != nil {
					t.Fatalf("SaveArbitrated perm %v: %v", p, err)
				}
			}
			buckets, ok := cache.NewQuotaSnapshotStore(dir, 5*time.Minute).LoadFresh("agy-111111111111", now)
			if !ok || len(buckets) != 1 || buckets[0].Ratio.UsedPct != 25 || !buckets[0].Authoritative {
				t.Fatalf("perm %v reload: got (%+v, ok=%v), want 25%% authoritative", p, buckets, ok)
			}
		}
	})

	t.Run("boundary 18149 vs 18151 2 permutations disk reload converge to 90%", func(t *testing.T) {
		base := []hud.QuotaObservation{
			passiveObs(18149, 90, 18000),
			passiveObs(18151, 20, 18000),
		}
		now := time.Unix(18000, 0).UTC()
		for _, p := range permuteIndices(2) {
			dir := t.TempDir()
			store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
			for _, idx := range p {
				if _, err := store.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{base[idx]}, now); err != nil {
					t.Fatalf("SaveArbitrated: %v", err)
				}
			}
			buckets, ok := cache.NewQuotaSnapshotStore(dir, 5*time.Minute).LoadFresh("provider-anthropic", now)
			if !ok || len(buckets) != 1 || buckets[0].Ratio.UsedPct != 90 {
				t.Fatalf("perm %v reload: got (%+v, ok=%v), want 90%%", p, buckets, ok)
			}
		}
	})
}

func TestQuotaV2BridgeExpirySixStepTTLAnd65OverflowAndLegacyV1(t *testing.T) {
	t.Run("Scene B bridge expiry differentiation at T=801", func(t *testing.T) {
		// Group 1: B saved at 600 (fresh at T=801) -> stays bridged -> 90%
		dir1 := t.TempDir()
		s1 := cache.NewQuotaSnapshotStore(dir1, 5*time.Minute)
		_, _ = s1.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{
			passiveObs(1000, 90, 600),
			passiveObs(1090, 60, 600),
			passiveObs(1180, 20, 600),
		}, time.Unix(600, 0).UTC())
		b1, ok := s1.LoadFresh("provider-anthropic", time.Unix(801, 0).UTC())
		if !ok || len(b1) != 1 || b1[0].Ratio.UsedPct != 90 {
			t.Fatalf("fresh bridge at T=801: got (%+v, ok=%v), want 90%%", b1, ok)
		}

		// Group 2: B saved at 500 (expired at T=801) -> bridge gone -> latest cluster 1180 -> 20%
		dir2 := t.TempDir()
		s2 := cache.NewQuotaSnapshotStore(dir2, 5*time.Minute)
		_, _ = s2.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{
			passiveObs(1090, 60, 500),
		}, time.Unix(500, 0).UTC())
		_, _ = s2.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{
			passiveObs(1000, 90, 600),
			passiveObs(1180, 20, 600),
		}, time.Unix(600, 0).UTC())
		b2, ok := s2.LoadFresh("provider-anthropic", time.Unix(801, 0).UTC())
		if !ok || len(b2) != 1 || b2[0].Ratio.UsedPct != 20 {
			t.Fatalf("expired bridge at T=801: got (%+v, ok=%v), want 20%%", b2, ok)
		}
	})

	t.Run("Scene C 6-step TTL progression 90/80/70/60/50/20%", func(t *testing.T) {
		dir := t.TempDir()
		s := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
		inputs := []struct {
			pct     float64
			savedAt int64
		}{
			{90, 500}, {80, 520}, {70, 540}, {60, 560}, {50, 580}, {20, 600},
		}
		for _, in := range inputs {
			if _, err := s.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{
				passiveObs(1000, in.pct, in.savedAt),
			}, time.Unix(in.savedAt, 0).UTC()); err != nil {
				t.Fatal(err)
			}
		}
		checks := []struct {
			now  int64
			want float64
		}{
			{600, 90}, {801, 80}, {821, 70}, {841, 60}, {861, 50}, {881, 20},
		}
		for _, c := range checks {
			got, ok := s.LoadFresh("provider-anthropic", time.Unix(c.now, 0).UTC())
			if !ok || len(got) != 1 || got[0].Ratio.UsedPct != c.want {
				t.Fatalf("T=%d: got (%+v, ok=%v), want %v%%", c.now, got, ok, c.want)
			}
		}
	})

	t.Run("Scene D 17-item auth protection, mixed abs/rel, 65 overflow, and ExpiredPassiveHashes anti-resurrection", func(t *testing.T) {
		now := time.Unix(600, 0).UTC()
		// 17 positions with 1 auth (25%) + 16 passive (35%) -> steady 25%
		for pos := 0; pos < 17; pos++ {
			dir := t.TempDir()
			s := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
			var batch []hud.QuotaObservation
			for i := 0; i < 17; i++ {
				if i == pos {
					batch = append(batch, hud.QuotaObservation{
						BucketID: "5h", Label: "5h", SourceKind: hud.QuotaSourceAuthoritative,
						ObservedAtUnix: 600, SavedAtUnix: 600, ResetSource: "absolute", ResetAtUnix: 1000,
						UsedPct: 25, HasPct: true,
					})
				} else {
					batch = append(batch, passiveObs(1000+int64(i), 35, 600))
				}
			}
			got, err := s.SaveArbitrated("agy-222222222222", batch, now)
			if err != nil || len(got) != 1 || got[0].Ratio.UsedPct != 25 {
				t.Fatalf("pos=%d: got (%+v, err=%v), want 25%%", pos, got, err)
			}
		}

		// Mixed absolute + trusted relative -> 25%
		dirMix := t.TempDir()
		sMix := cache.NewQuotaSnapshotStore(dirMix, 5*time.Minute)
		gotMix, err := sMix.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{
			{
				BucketID: "5h", Label: "5h", SourceKind: hud.QuotaSourceAuthoritative,
				ObservedAtUnix: 600, SavedAtUnix: 600, ResetSource: "relative", ResetInSec: 400,
				UsedPct: 25, HasPct: true,
			},
			passiveObs(1050, 40, 600),
		}, now)
		if err != nil || len(gotMix) != 1 || gotMix[0].Ratio.UsedPct != 25 {
			t.Fatalf("mixed abs/rel: got (%+v, err=%v), want 25%%", gotMix, err)
		}

		// 65 overflow: 90%@500 vs 1..64%@501..564 -> locks 90%
		dir65 := t.TempDir()
		s65 := cache.NewQuotaSnapshotStore(dir65, 5*time.Minute)
		obs65 := make([]hud.QuotaObservation, 0, 65)
		obs65 = append(obs65, passiveObs(1000, 90, 500))
		for i := 1; i <= 64; i++ {
			obs65 = append(obs65, passiveObs(1000, float64(i), int64(500+i)))
		}
		got65, err := s65.SaveArbitrated("provider-anthropic", obs65, now)
		if err != nil || len(got65) != 1 || got65[0].Ratio.UsedPct != 90 {
			t.Fatalf("65 overflow: got (%+v, err=%v), want 90%%", got65, err)
		}
		stateMap, ok := s65.LoadArbitratedState("provider-anthropic", now)
		if !ok || len(stateMap["5h"].Observations) != 64 {
			t.Fatalf("expected 64 bounded observations, got %d (ok=%v)", len(stateMap["5h"].Observations), ok)
		}

		// ExpiredPassiveHashes prevents replayed stale passive observation from resurrecting.
		dirExp := t.TempDir()
		sExp := cache.NewQuotaSnapshotStore(dirExp, 5*time.Minute)
		_, _ = sExp.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{
			passiveObs(2000, 88, 500),
		}, time.Unix(500, 0).UTC())
		// At T=801, 88%@500 expires; save a fresh 22%@801 -> records 88% in ExpiredPassiveHashes.
		gotAfterExp, err := sExp.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{
			passiveObs(2000, 22, 801),
		}, time.Unix(801, 0).UTC())
		if err != nil || len(gotAfterExp) != 1 || gotAfterExp[0].Ratio.UsedPct != 22 {
			t.Fatalf("after expiry expected 22%%, got %+v err=%v", gotAfterExp, err)
		}
		// Replay expired 88% as passive at T=805 -> MUST be ignored by ExpiredPassiveHashes!
		gotReplay, err := sExp.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{
			passiveObs(2000, 88, 805),
		}, time.Unix(805, 0).UTC())
		if err != nil || len(gotReplay) != 1 || gotReplay[0].Ratio.UsedPct != 22 {
			t.Fatalf("expired passive observation resurrected! got %+v err=%v, want 22%%", gotReplay, err)
		}
	})

	t.Run("legacy v1 migration seed and ListAll provider-anthropic/claude dedup preserving ObservedAtUnix", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Unix(1700000100, 0).UTC()
		v1Payload, _ := json.Marshal(map[string]any{
			"observedAtUnix": 1700000050,
			"savedAtUnix":    1700000060,
			"quotas": []hud.QuotaBucket{
				{
					ID:          "5h",
					Label:       "5h",
					Ratio:       hud.MetricRatio{UsedPct: 45, HasPct: true},
					ResetAtUnix: 1700003600,
				},
			},
		})
		if err := os.WriteFile(filepath.Join(dir, "quota-snapshot-claude.json"), v1Payload, 0o600); err != nil {
			t.Fatal(err)
		}
		// Older provider-anthropic v1 file
		v1ProvOld, _ := json.Marshal(map[string]any{
			"observedAtUnix": 1700000010,
			"savedAtUnix":    1700000020,
			"quotas": []hud.QuotaBucket{
				{
					ID:          "5h",
					Label:       "5h",
					Ratio:       hud.MetricRatio{UsedPct: 30, HasPct: true},
					ResetAtUnix: 1700003600,
				},
			},
		})
		if err := os.WriteFile(filepath.Join(dir, "quota-snapshot-provider-anthropic.json"), v1ProvOld, 0o600); err != nil {
			t.Fatal(err)
		}

		store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
		// LoadFresh migrates v1 seed without error.
		got, ok := store.LoadFresh("claude", now)
		if !ok || len(got) != 1 || got[0].Ratio.UsedPct != 45 {
			t.Fatalf("legacy v1 LoadFresh failed: got (%+v, ok=%v)", got, ok)
		}

		// ListAll deduplicates claude & provider-anthropic keeping newer ObservedAtUnix=1700000050.
		all := store.ListAll(now)
		if len(all) != 1 || all[0].ScopeKey != "provider-anthropic" || all[0].ObservedAtUnix != 1700000050 {
			t.Fatalf("ListAll dedup failed: got %+v", all)
		}
	})

	t.Run("high contention same-scope concurrent SaveArbitrated avoids lockfile starvation", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Unix(1700000500, 0).UTC()
		store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)

		const workers = 16
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := 0; i < workers; i++ {
			pct := float64(10 + i*5)
			obsAt := now.Unix() - int64(workers-i)
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := store.SaveArbitrated("provider-anthropic", []hud.QuotaObservation{{
					BucketID:       "5h",
					Label:          "5h",
					SourceKind:     hud.QuotaSourceExplicit,
					ObservedAtUnix: obsAt,
					SavedAtUnix:    now.Unix(),
					ResetSource:    "absolute",
					ResetAtUnix:    now.Unix() + 3600,
					UsedPct:        pct,
					HasPct:         true,
				}}, now)
				if err != nil {
					t.Errorf("concurrent SaveArbitrated failed: %v", err)
				}
			}()
		}
		close(start)
		wg.Wait()

		got, ok := store.LoadFresh("provider-anthropic", now)
		wantPct := float64(10 + (workers-1)*5)
		if !ok || len(got) != 1 || got[0].Ratio.UsedPct != wantPct {
			t.Fatalf("expected deterministic winning %.1f%%, got ok=%v buckets=%+v", wantPct, ok, got)
		}
	})
}

func TestQuotaSnapshotCorruptOrOversizedV2DoesNotFallbackToV1OnSave(t *testing.T) {
	now := time.Unix(1700000500, 0).UTC()
	v1Raw, _ := json.Marshal(map[string]any{
		"observedAtUnix": 1700000400,
		"savedAtUnix":    1700000410,
		"quotas": []hud.QuotaBucket{{
			ID:          "5h",
			Label:       "5h",
			Ratio:       hud.MetricRatio{UsedPct: 45, HasPct: true},
			ResetAtUnix: 1700003600,
		}},
	})
	incoming := []hud.QuotaObservation{{
		BucketID:       "5h",
		Label:          "5h",
		SourceKind:     hud.QuotaSourceAuthoritative,
		ObservedAtUnix: now.Unix(),
		SavedAtUnix:    now.Unix(),
		ResetSource:    "absolute",
		ResetAtUnix:    now.Unix() + 3600,
		UsedPct:        60,
		HasPct:         true,
	}}

	for _, kind := range []string{"corrupt", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "quota-snapshot-provider-anthropic.json"), v1Raw, 0o600); err != nil {
				t.Fatal(err)
			}
			v2Path := filepath.Join(dir, "quota-snapshot-v2-provider-anthropic.json")
			var badV2 []byte
			if kind == "corrupt" {
				badV2 = []byte("{corrupt-v2-json")
			} else {
				prefix := `{"schemaVersion":2,"savedAtUnix":1700000410,"buckets":{}}`
				badV2 = append([]byte(prefix), make([]byte, int(paths.MaxStateFileBytes)-len(prefix)+1)...)
				for i := len(prefix); i < len(badV2); i++ {
					badV2[i] = ' '
				}
			}
			if err := os.WriteFile(v2Path, badV2, 0o600); err != nil {
				t.Fatal(err)
			}

			store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
			// SaveArbitrated MUST fail and preserve badV2 byte-for-byte without seeding from V1!
			if _, err := store.SaveArbitrated("provider-anthropic", incoming, now); err == nil {
				t.Fatalf("SaveArbitrated on %s V2 succeeded, want error", kind)
			} else if kind == "oversized" && !errors.Is(err, paths.ErrFileTooLarge) {
				t.Fatalf("SaveArbitrated on oversized V2 err=%v, want paths.ErrFileTooLarge", err)
			}
			gotV2, err := os.ReadFile(v2Path)
			if err != nil || string(gotV2) != string(badV2) {
				t.Fatalf("SaveArbitrated overwrote %s V2 file", kind)
			}

			// Read-only LoadFresh continues to degrade cleanly to V1.
			gotFresh, ok := store.LoadFresh("provider-anthropic", now)
			if !ok || len(gotFresh) != 1 || gotFresh[0].Ratio.UsedPct != 45 {
				t.Fatalf("read-only LoadFresh expected V1 degradation (45%%), got ok=%v buckets=%+v", ok, gotFresh)
			}
		})
	}

	t.Run("write_side_exceeding_1MiB_and_empty_dir_and_l2_ex_rejected", func(t *testing.T) {
		if _, err := cache.NewQuotaSnapshotStore("", 5*time.Minute).SaveArbitrated("provider-anthropic", incoming, now); err == nil {
			t.Fatalf("SaveArbitrated on empty cacheDir returned nil")
		}

		dir := t.TempDir()
		store := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
		hugeObs := []hud.QuotaObservation{{
			BucketID:       "5h",
			Label:          "5h",
			SourceKind:     hud.QuotaSourceAuthoritative,
			ObservedAtUnix: now.Unix(),
			SavedAtUnix:    now.Unix(),
			ResetSource:    "absolute",
			ResetAtUnix:    now.Unix() + 3600,
			UsedPct:        60,
			HasPct:         true,
			LeftText:       strings.Repeat("L", int(paths.MaxStateFileBytes)),
		}}
		if _, err := store.SaveArbitrated("provider-anthropic", hugeObs, now); !errors.Is(err, paths.ErrFileTooLarge) {
			t.Fatalf("SaveArbitrated >1MiB err=%v, want paths.ErrFileTooLarge", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "quota-snapshot-v2-provider-anthropic.json")); !os.IsNotExist(err) {
			t.Fatalf("oversized quota file should not exist on disk: err=%v", err)
		}

		// L2 EX held -> returns port.ErrUninstallInProgress.
		uL2, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(dir))
		if err != nil || !acq {
			t.Fatalf("hold L2 EX: %v", err)
		}
		defer uL2()
		if _, err := store.SaveArbitrated("provider-anthropic", incoming, now); !errors.Is(err, port.ErrUninstallInProgress) {
			t.Fatalf("SaveArbitrated under L2 EX err=%v, want port.ErrUninstallInProgress", err)
		}
	})
}
