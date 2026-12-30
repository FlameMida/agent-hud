package app_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pricingadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	syncadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/sync"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

type mockAgyFetcher struct {
	installed  bool
	authCalls  atomic.Int32
	usageCalls atomic.Int32
	onFetch    func(ctx context.Context, expectedScope string, now time.Time) (port.QuotaFetchResult, error)
}

func (m *mockAgyFetcher) IsInstalled() bool { return m.installed }

func (m *mockAgyFetcher) FetchAgyQuota(ctx context.Context, expectedScope string, now time.Time) (port.QuotaFetchResult, error) {
	if m.onFetch != nil {
		return m.onFetch(ctx, expectedScope, now)
	}
	m.authCalls.Add(1) // pre-check
	time.Sleep(25 * time.Millisecond)
	m.usageCalls.Add(1)
	m.authCalls.Add(1) // post-check
	return port.QuotaFetchResult{
		ScopeKey:       "agy-aabbccddeeff",
		ScopeLabel:     "agy-***",
		ObservedAtUnix: now.UTC().Unix(),
		Buckets: []hud.QuotaBucket{
			{ID: "gemini-5h", Label: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 25, HasPct: true}, Authoritative: true, ResetAtUnix: now.Unix() + 3600, ResetSource: "absolute"},
		},
	}, nil
}

func TestSyncAgyMixedConcurrentBothLockOrdersInvokeExactly2Auth1Usage(t *testing.T) {
	for _, knownFirst := range []bool{true, false} {
		name := "unknown_first"
		if knownFirst {
			name = "known_first"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			cfgDir := filepath.Join(root, "cfg")
			cacheDir := filepath.Join(root, "cache")
			now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

			cfgStore := jsonc.NewStore(cfgDir)
			catStore := pricingadapter.NewCatalogStore(cacheDir)
			stateStore := syncadapter.NewStateStore(cacheDir)
			quotaStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
			fetcher := &mockAgyFetcher{installed: true}

			svc := app.NewSyncService(cfgStore, catStore, nil, stateStore, quotaStore, fetcher, func() time.Time { return now })

			// Launch first leader explicitly to pin scheduling order (known vs unknown first),
			// then immediately launch 9 concurrent mixed requests + a post-unlock follow-up of the opposite kind!
			started := make(chan struct{})
			fetcher.onFetch = func(ctx context.Context, expectedScope string, ts time.Time) (port.QuotaFetchResult, error) {
				fetcher.authCalls.Add(1)
				select {
				case <-started:
				default:
					close(started)
				}
				time.Sleep(40 * time.Millisecond)
				fetcher.usageCalls.Add(1)
				fetcher.authCalls.Add(1)
				return port.QuotaFetchResult{
					ScopeKey:       "agy-aabbccddeeff",
					ScopeLabel:     "agy-***",
					ObservedAtUnix: ts.UTC().Unix(),
					Buckets: []hud.QuotaBucket{
						{ID: "gemini-5h", Label: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 25, HasPct: true}, Authoritative: true, ResetAtUnix: ts.Unix() + 3600, ResetSource: "absolute"},
					},
				}, nil
			}

			firstReq := port.SyncRequest{Target: "quota", HostID: "agy"}
			if knownFirst {
				firstReq.Scope = "agy-aabbccddeeff"
				firstReq.Background = true
			}

			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _, _ = svc.Sync(context.Background(), firstReq)
			}()
			<-started

			for i := 0; i < 9; i++ {
				wg.Add(1)
				isKnown := i%2 == 0
				go func(known bool) {
					defer wg.Done()
					req := port.SyncRequest{Target: "quota", HostID: "agy"}
					if known {
						req.Scope = "agy-aabbccddeeff"
						req.Background = true
					}
					_, _, _ = svc.Sync(context.Background(), req)
				}(isKnown)
			}
			wg.Wait()

			// Follow-up request of the opposite scope form 5s later (still within 90s cooldown) MUST hit cooldown before auth!
			followUp := port.SyncRequest{Target: "quota", HostID: "agy"}
			if !knownFirst {
				followUp.Scope = "agy-aabbccddeeff"
				followUp.Background = true
			}
			svcLater := app.NewSyncService(cfgStore, catStore, nil, stateStore, quotaStore, fetcher, func() time.Time { return now.Add(5 * time.Second) })
			repLater, codeLater, _ := svcLater.Sync(context.Background(), followUp)
			if codeLater != 0 || repLater.Quota.Status != "cached" {
				t.Fatalf("follow-up inside cooldown: code=%d rep=%+v, want cached exit 0", codeLater, repLater)
			}

			if gotAuth, gotUsage := fetcher.authCalls.Load(), fetcher.usageCalls.Load(); gotAuth != 2 || gotUsage != 1 {
				t.Fatalf("expected exactly 2 auth + 1 usage, got auth=%d usage=%d", gotAuth, gotUsage)
			}

			// Verify SweepOrphans preserves quota-agy.flock!
			flockPath := filepath.Join(cacheDir, "sync-state", "quota-agy.flock")
			_ = os.Chtimes(flockPath, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
			_ = paths.SweepOrphans(paths.SweepDirs{CacheDir: cacheDir}, now)
			if _, err := os.Stat(flockPath); err != nil {
				t.Fatalf("SweepOrphans deleted quota-agy.flock: %v", err)
			}
		})
	}
}

func TestSyncAgyAuthFailuresBackoffAndExplicitConfigDeletedFailClosed(t *testing.T) {
	t.Run("auth failure classifications update lock-guarded exponential backoff 60->120->300->600s", func(t *testing.T) {
		reasons := []string{"not_signed_in", "auth_check_timeout", "identity_unverified", "scope_mismatch", "account_switched"}
		wantBackoffs := []int64{60, 120, 300, 600, 600}

		root := t.TempDir()
		cfgDir := filepath.Join(root, "cfg")
		cacheDir := filepath.Join(root, "cache")
		cfgStore := jsonc.NewStore(cfgDir)
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		stateStore := syncadapter.NewStateStore(cacheDir)
		quotaStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)

		curTime := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		for idx, reason := range reasons {
			r := reason
			fetcher := &mockAgyFetcher{
				installed: true,
				onFetch: func(ctx context.Context, expectedScope string, ts time.Time) (port.QuotaFetchResult, error) {
					return port.QuotaFetchResult{Reason: r}, errors.New(r)
				},
			}
			svc := app.NewSyncService(cfgStore, catStore, nil, stateStore, quotaStore, fetcher, func() time.Time { return curTime })
			rep, code, _ := svc.Sync(context.Background(), port.SyncRequest{Target: "quota", Scope: "agy-111122223333", Force: true})
			if code != 1 || rep.OK || rep.Quota.Status != "failed" || rep.Quota.Reason != r {
				t.Fatalf("reason %s: got code=%d rep=%+v", r, code, rep)
			}
			st, ok := stateStore.LoadState("quota-agy-111122223333")
			if !ok {
				t.Fatalf("missing saved backoff sync state for %s", r)
			}
			gotBackoff := st.NextAllowedUnix - curTime.Unix()
			if gotBackoff != wantBackoffs[idx] {
				t.Fatalf("attempt %d (%s): backoff=%ds, want %ds", idx+1, r, gotBackoff, wantBackoffs[idx])
			}
			curTime = curTime.Add(time.Duration(wantBackoffs[idx]+1) * time.Second)
		}
	})

	t.Run("explicit --config changed to offline or deleted fails closed with 0 external calls", func(t *testing.T) {
		root := t.TempDir()
		cfgDir := filepath.Join(root, "cfg")
		cacheDir := filepath.Join(root, "cache")
		explicitCfg := filepath.Join(root, "explicit.jsonc")
		if err := os.WriteFile(explicitCfg, []byte(`{"behavior":{"offline":true}}`), 0o600); err != nil {
			t.Fatal(err)
		}

		cfgStore := jsonc.NewStore(cfgDir)
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		stateStore := syncadapter.NewStateStore(cacheDir)
		quotaStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
		fetcher := &mockAgyFetcher{installed: true}
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		svc := app.NewSyncService(cfgStore, catStore, nil, stateStore, quotaStore, fetcher, func() time.Time { return now })

		// 1. Explicit config set offline:true -> Fail-Closed (0 external calls).
		rep1, code1, _ := svc.Sync(context.Background(), port.SyncRequest{
			Target: "quota", ConfigPath: explicitCfg, IsCLIExplicitConfig: true, Force: true,
		})
		if code1 != 0 || !rep1.Offline || fetcher.authCalls.Load() != 0 || fetcher.usageCalls.Load() != 0 {
			t.Fatalf("offline explicit config did not fail closed: code=%d rep=%+v calls=(%d,%d)", code1, rep1, fetcher.authCalls.Load(), fetcher.usageCalls.Load())
		}

		// 2. Explicit config deleted (os.ErrNotExist) -> Fail-Closed (0 external calls).
		_ = os.Remove(explicitCfg)
		rep2, code2, _ := svc.Sync(context.Background(), port.SyncRequest{
			Target: "quota", ConfigPath: explicitCfg, IsCLIExplicitConfig: true, Force: true,
		})
		if code2 != 0 || !rep2.Offline || fetcher.authCalls.Load() != 0 || fetcher.usageCalls.Load() != 0 {
			t.Fatalf("deleted explicit config did not fail closed: code=%d rep=%+v calls=(%d,%d)", code2, rep2, fetcher.authCalls.Load(), fetcher.usageCalls.Load())
		}
	})
}

type stubSyncStateStore struct {
	tryLockErr error
	acquired   bool
}

func (s stubSyncStateStore) TryLock(string) (func(), bool, error) {
	return func() {}, s.acquired, s.tryLockErr
}
func (s stubSyncStateStore) LoadState(string) (port.SyncState, bool) { return port.SyncState{}, false }
func (s stubSyncStateStore) LoadStateChecked(string) (port.SyncState, bool, error) {
	return port.SyncState{}, false, nil
}
func (s stubSyncStateStore) SaveState(string, port.SyncState) error { return nil }

func TestSyncServiceMapsErrUninstallInProgressIndependentlyFromAlreadyRunning(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
	catStore := pricingadapter.NewCatalogStore(filepath.Join(tmp, "cache"))
	quotaStore := cache.NewQuotaSnapshotStore(filepath.Join(tmp, "cache"), 5*time.Minute)
	fetcher := &mockAgyFetcher{installed: true}

	svcUninstall := app.NewSyncService(cfgStore, catStore, pricingadapter.NewFetcher(), stubSyncStateStore{tryLockErr: port.ErrUninstallInProgress}, quotaStore, fetcher, time.Now)
	rep, code, err := svcUninstall.Sync(context.Background(), port.SyncRequest{Target: "all", Force: true})
	if err != nil || code != 1 || rep.OK {
		t.Fatalf("expected exit=1 ok=false, got code=%d rep=%+v err=%v", code, rep, err)
	}
	if rep.Pricing.Status != "failed" || rep.Pricing.Reason != "uninstall_in_progress" || rep.Pricing.Error != "uninstall_in_progress" {
		t.Fatalf("pricing mismatch: %+v", rep.Pricing)
	}
	if rep.Quota.Status != "failed" || rep.Quota.Reason != "uninstall_in_progress" || rep.Quota.Error != "uninstall_in_progress" {
		t.Fatalf("quota mismatch: %+v", rep.Quota)
	}

	svcBusy := app.NewSyncService(cfgStore, catStore, pricingadapter.NewFetcher(), stubSyncStateStore{acquired: false}, quotaStore, fetcher, time.Now)
	repBusy, codeBusy, _ := svcBusy.Sync(context.Background(), port.SyncRequest{Target: "all", Force: true})
	if codeBusy != 0 || repBusy.Pricing.Reason != "already_running" || repBusy.Quota.Reason != "already_running" {
		t.Fatalf("expected already_running skipped exit=0, got code=%d rep=%+v", codeBusy, repBusy)
	}
}

type failingKeySyncStateStore struct {
	inner     *syncadapter.StateStore
	failKey   string
	failErr   error
	saveOrder []string
}

func (f *failingKeySyncStateStore) TryLock(lockName string) (func(), bool, error) {
	return f.inner.TryLock(lockName)
}
func (f *failingKeySyncStateStore) LoadState(stateKey string) (port.SyncState, bool) {
	return f.inner.LoadState(stateKey)
}
func (f *failingKeySyncStateStore) LoadStateChecked(stateKey string) (port.SyncState, bool, error) {
	return f.inner.LoadStateChecked(stateKey)
}
func (f *failingKeySyncStateStore) SaveState(stateKey string, state port.SyncState) error {
	f.saveOrder = append(f.saveOrder, stateKey)
	if stateKey == f.failKey {
		return f.failErr
	}
	return f.inner.SaveState(stateKey, state)
}

func TestSyncQuotaChecksAllWriteKeysSecondKeyFailureAndSaveArbitratedFailure(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("corrupt_or_oversized_sibling_write_key_aborts_before_fetch_and_preserves_all_files", func(t *testing.T) {
		for _, badKind := range []string{"corrupt", "oversized"} {
			t.Run(badKind, func(t *testing.T) {
				root := t.TempDir()
				cfgStore := jsonc.NewStore(filepath.Join(root, "cfg"))
				cacheDir := filepath.Join(root, "cache")
				catStore := pricingadapter.NewCatalogStore(cacheDir)
				stateStore := syncadapter.NewStateStore(cacheDir)
				quotaStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)

				// Primary read key quota-agy-111122223333.json is valid & expired; sibling key quota-agy-last.json is corrupt/oversized!
				if err := stateStore.SaveState("quota-agy-111122223333", port.SyncState{
					Target:          "quota",
					LastSuccessUnix: now.Unix() - 500,
					NextAllowedUnix: now.Unix() - 10,
					LastStatus:      "updated",
				}); err != nil {
					t.Fatal(err)
				}
				scopePath := filepath.Join(cacheDir, "sync-state", "quota-agy-111122223333.json")
				lastPath := filepath.Join(cacheDir, "sync-state", "quota-agy-last.json")
				origScopeBytes, _ := os.ReadFile(scopePath)
				var badBytes []byte
				if badKind == "corrupt" {
					badBytes = []byte("{corrupt-last-key")
				} else {
					badBytes = []byte(`{"schemaVersion":1}` + strings.Repeat(" ", int(paths.MaxStateFileBytes)))
				}
				if err := os.WriteFile(lastPath, badBytes, 0o600); err != nil {
					t.Fatal(err)
				}

				fetcher := &mockAgyFetcher{installed: true}
				svc := app.NewSyncService(cfgStore, catStore, nil, stateStore, quotaStore, fetcher, func() time.Time { return now })
				rep, code, _ := svc.Sync(context.Background(), port.SyncRequest{Target: "quota", Scope: "agy-111122223333", Force: true})
				if code != 1 || rep.OK || rep.Quota.Status != "failed" {
					t.Fatalf("expected failed exit 1, got code=%d rep=%+v", code, rep)
				}
				if fetcher.authCalls.Load() != 0 || fetcher.usageCalls.Load() != 0 {
					t.Fatalf("expected zero fetch calls when sibling key invalid")
				}
				if got, _ := os.ReadFile(scopePath); !bytes.Equal(got, origScopeBytes) {
					t.Fatalf("valid scope state file mutated")
				}
				if got, _ := os.ReadFile(lastPath); !bytes.Equal(got, badBytes) {
					t.Fatalf("corrupt/oversized last state file overwritten")
				}
			})
		}
	})

	t.Run("fetch_failure_with_corrupt_new_res_ScopeKey_refuses_to_overwrite_any_key", func(t *testing.T) {
		root := t.TempDir()
		cfgStore := jsonc.NewStore(filepath.Join(root, "cfg"))
		cacheDir := filepath.Join(root, "cache")
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		stateStore := syncadapter.NewStateStore(cacheDir)
		quotaStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)

		if err := stateStore.SaveState("quota-agy-last", port.SyncState{Target: "quota", LastStatus: "updated", LastBuckets: 2}); err != nil {
			t.Fatal(err)
		}
		lastPath := filepath.Join(cacheDir, "sync-state", "quota-agy-last.json")
		origLast, _ := os.ReadFile(lastPath)
		newScopePath := filepath.Join(cacheDir, "sync-state", "quota-agy-999988887777.json")
		badNewScope := []byte("{corrupt-new-res-scope")
		if err := os.WriteFile(newScopePath, badNewScope, 0o600); err != nil {
			t.Fatal(err)
		}

		fetcher := &mockAgyFetcher{
			installed: true,
			onFetch: func(context.Context, string, time.Time) (port.QuotaFetchResult, error) {
				return port.QuotaFetchResult{ScopeKey: "agy-999988887777", Reason: "scope_mismatch"}, errors.New("scope mismatch")
			},
		}
		svc := app.NewSyncService(cfgStore, catStore, nil, stateStore, quotaStore, fetcher, func() time.Time { return now })
		rep, code, _ := svc.Sync(context.Background(), port.SyncRequest{Target: "quota", Force: true})
		if code != 1 || rep.OK || rep.Quota.Status != "failed" {
			t.Fatalf("expected failed exit 1, got code=%d rep=%+v", code, rep)
		}
		if got, _ := os.ReadFile(lastPath); !bytes.Equal(got, origLast) {
			t.Fatalf("quota-agy-last.json mutated despite corrupt new res.ScopeKey")
		}
		if got, _ := os.ReadFile(newScopePath); !bytes.Equal(got, badNewScope) {
			t.Fatalf("corrupt quota-agy-999988887777.json overwritten")
		}
	})

	t.Run("SaveArbitrated_error_on_corrupt_V2_returns_failed_not_updated", func(t *testing.T) {
		root := t.TempDir()
		cfgStore := jsonc.NewStore(filepath.Join(root, "cfg"))
		cacheDir := filepath.Join(root, "cache")
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		stateStore := syncadapter.NewStateStore(cacheDir)
		quotaStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)

		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			t.Fatal(err)
		}
		corruptV2Path := filepath.Join(cacheDir, "quota-snapshot-v2-agy-aabbccddeeff.json")
		corruptV2 := []byte("{corrupt-v2")
		if err := os.WriteFile(corruptV2Path, corruptV2, 0o600); err != nil {
			t.Fatal(err)
		}

		fetcher := &mockAgyFetcher{installed: true}
		svc := app.NewSyncService(cfgStore, catStore, nil, stateStore, quotaStore, fetcher, func() time.Time { return now })
		rep, code, _ := svc.Sync(context.Background(), port.SyncRequest{Target: "quota", Force: true})
		if code != 1 || rep.OK || rep.Quota.Status != "failed" {
			t.Fatalf("expected failed exit 1 on SaveArbitrated error, got code=%d rep=%+v", code, rep)
		}
		if got, _ := os.ReadFile(corruptV2Path); !bytes.Equal(got, corruptV2) {
			t.Fatalf("corrupt V2 quota snapshot was overwritten")
		}
	})

	t.Run("second_key_write_failure_returns_failed_stops_later_keys_preserves_first_committed_and_second_original", func(t *testing.T) {
		root := t.TempDir()
		cfgStore := jsonc.NewStore(filepath.Join(root, "cfg"))
		cacheDir := filepath.Join(root, "cache")
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		realState := syncadapter.NewStateStore(cacheDir)
		quotaStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)

		// Pre-populate valid second key so we can prove it retains prior valid bytes.
		origSecond := port.SyncState{Target: "quota", LastStatus: "updated", LastBuckets: 7, LastSuccessUnix: now.Unix() - 300}
		if err := realState.SaveState("quota-agy-aabbccddeeff", origSecond); err != nil {
			t.Fatal(err)
		}
		secondPath := filepath.Join(cacheDir, "sync-state", "quota-agy-aabbccddeeff.json")
		origSecondBytes, _ := os.ReadFile(secondPath)

		wrapped := &failingKeySyncStateStore{
			inner:   realState,
			failKey: "quota-agy-aabbccddeeff",
			failErr: errors.New("simulated disk full on second key"),
		}
		fetcher := &mockAgyFetcher{installed: true}
		svc := app.NewSyncService(cfgStore, catStore, nil, wrapped, quotaStore, fetcher, func() time.Time { return now })
		rep, code, _ := svc.Sync(context.Background(), port.SyncRequest{Target: "quota", Force: true})
		if code != 1 || rep.OK || rep.Quota.Status != "failed" {
			t.Fatalf("expected failed exit 1 on second key failure, got code=%d rep=%+v", code, rep)
		}
		// First key quota-agy-last committed atomically with new content (no cross-file rollback).
		firstAfter, okFirst, errFirst := realState.LoadStateChecked("quota-agy-last")
		if errFirst != nil || !okFirst || firstAfter.LastSuccessUnix != now.Unix() {
			t.Fatalf("expected first key committed with new timestamp %d, got (%+v, ok=%v, err=%v)", now.Unix(), firstAfter, okFirst, errFirst)
		}
		// Second key kept its original valid bytes.
		gotSecondBytes, _ := os.ReadFile(secondPath)
		if !bytes.Equal(gotSecondBytes, origSecondBytes) {
			t.Fatalf("second key content changed despite write failure")
		}
	})
}
