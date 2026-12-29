package app_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/agydb"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

func seedSQLiteAgyDB(t *testing.T, dbPath string, genFixtures []string, extraSQL string) {
	t.Helper()
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("sqlite3 CLI not available")
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	var sql strings.Builder
	sql.WriteString("PRAGMA journal_mode=WAL;\nPRAGMA wal_autocheckpoint=0;\n")
	sql.WriteString("CREATE TABLE IF NOT EXISTS gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);\n")
	sql.WriteString("CREATE TABLE IF NOT EXISTS steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);\n")
	const hexChars = "0123456789ABCDEF"
	for i, name := range genFixtures {
		fp := filepath.Join("..", "adapter", "outbound", "collector", "agydb", "testdata", name)
		raw, rErr := os.ReadFile(fp)
		if rErr != nil {
			t.Fatalf("read fixture %s: %v", name, rErr)
		}
		var hb strings.Builder
		for _, b := range raw {
			hb.WriteByte(hexChars[b>>4])
			hb.WriteByte(hexChars[b&0x0f])
		}
		sql.WriteString("INSERT OR REPLACE INTO gen_metadata(idx, data) VALUES(")
		sql.WriteString(string(rune('1' + i)))
		sql.WriteString(", X'")
		sql.WriteString(hb.String())
		sql.WriteString("');\n")
	}
	if extraSQL != "" {
		sql.WriteString(extraSQL)
		sql.WriteString("\n")
	}
	cmd := exec.Command(sqliteBin, dbPath)
	cmd.Stdin = strings.NewReader(sql.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sqlite3 seed failed: %v\n%s", err, string(out))
	}
}

type delayedCollectorWrapper struct {
	inner port.Collector
	delay time.Duration
	calls atomic.Int32
}

func (d *delayedCollectorWrapper) Name() string         { return d.inner.Name() }
func (d *delayedCollectorWrapper) RequiredBy() []string { return d.inner.RequiredBy() }
func (d *delayedCollectorWrapper) Collect(ctx context.Context, state *hud.CanonicalState) error {
	d.calls.Add(1)
	if d.delay > 0 {
		time.Sleep(d.delay)
	}
	return d.inner.Collect(ctx, state)
}
func (d *delayedCollectorWrapper) CollectWithStatus(ctx context.Context, state *hud.CanonicalState) (port.CollectStatus, error) {
	d.calls.Add(1)
	if d.delay > 0 {
		time.Sleep(d.delay)
	}
	if sc, ok := d.inner.(port.StatusCollector); ok {
		return sc.CollectWithStatus(ctx, state)
	}
	if err := d.inner.Collect(ctx, state); err != nil {
		return port.CollectStatusFailedOrTimeout, err
	}
	return port.CollectStatusOK, nil
}
func (d *delayedCollectorWrapper) WithCacheStore(store port.CacheStore) port.Collector {
	if sc, ok := d.inner.(port.CacheScopedCollector); ok {
		return &delayedCollectorWrapper{inner: sc.WithCacheStore(store), delay: d.delay}
	}
	return d
}
func (d *delayedCollectorWrapper) ChangeSignature(ctx context.Context, state *hud.CanonicalState) port.ChangeSignatureResult {
	if cs, ok := d.inner.(port.ChangeSignatureCollector); ok {
		return cs.ChangeSignature(ctx, state)
	}
	return port.ChangeSignatureResult{Status: port.ChangeSigAbsent}
}
func (d *delayedCollectorWrapper) SWRDomainKey(state *hud.CanonicalState) string {
	if dk, ok := d.inner.(port.DomainKeyCollector); ok {
		return dk.SWRDomainKey(state)
	}
	return ""
}
func (d *delayedCollectorWrapper) WithOperationBudget(ctx context.Context) context.Context {
	if sb, ok := d.inner.(port.ScopedBudgetCollector); ok {
		return sb.WithOperationBudget(ctx)
	}
	return ctx
}

type failingAgyStagingStore struct {
	port.StagingCacheStore
	failBucket string
}

func (f *failingAgyStagingStore) Commit(ctx context.Context) error {
	if f.failBucket == "agydb" {
		return port.ErrStagedCommitConflict
	}
	return f.StagingCacheStore.Commit(ctx)
}

func TestRenderServiceAgyDBOrderIndependenceDisabledZeroIOAndTTFTOnlyHookMerge(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	// 1. Order independence: agydb finishes first vs transcript finishes first -> byte-identical output & diagnostics!
	t.Run("parallel_completion_order_independence", func(t *testing.T) {
		sharedWS := filepath.Join(t.TempDir(), "ws")
		_ = os.MkdirAll(sharedWS, 0o700)
		runWithDelays := func(agyDelay, trDelay time.Duration) (string, hud.CanonicalState) {
			tmp := t.TempDir()
			cacheDir := filepath.Join(tmp, "cache")
			cliDir := filepath.Join(tmp, "agy-cli")
			convID := "conv-order"
			seedSQLiteAgyDB(t, filepath.Join(cliDir, "conversations", convID+".db"), []string{"gen_orchestrator_planner.bin"}, "")

			txPath := filepath.Join(tmp, "agy.jsonl")
			txLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T14:00:00Z","model":"gemini-4-neon","input_tokens":5000,"cache_read_tokens":10000,"output_tokens":500}` + "\n"
			if err := os.WriteFile(txPath, []byte(txLine), 0o600); err != nil {
				t.Fatal(err)
			}

			fc := cache.NewFileCache(cacheDir)
			snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
			prof, _ := config.PresetProfile("full")
			tr, _ := i18n.NewEmbedTranslator("")

			agyCol := &delayedCollectorWrapper{inner: agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)), delay: agyDelay}
			trCol := &delayedCollectorWrapper{inner: transcript.NewCollector(fc, transcript.WithNowFn(nowFn)), delay: trDelay}

			svc := app.NewRenderService(
				map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
				staticConfigStore{profile: prof},
				[]port.Collector{agyCol, trCol},
				nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
			)
			svc.SetSessionSnapshotStore(snapStore)
			svc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
			svc.SetNowFn(nowFn)

			raw, _ := json.Marshal(map[string]any{
				"conversation_id": convID,
				"transcript_path": txPath,
				"model":           map[string]any{"id": "orchestrator", "display_name": "Orchestrator"},
				"context_window": map[string]any{
					"context_window_size": 1_048_576,
					"used_percentage":     61.0,
					"current_usage":       map[string]any{"input_tokens": 5000, "cache_read_input_tokens": 10000},
				},
			})
			out, err := svc.Render(context.Background(), port.RenderRequest{
				HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: sharedWS,
			})
			if err != nil {
				t.Fatal(err)
			}
			snap, ok := snapStore.LoadLatest("agy", convID)
			if !ok {
				t.Fatal("missing snapshot")
			}
			return string(out), snap.State
		}

		outA, stA := runWithDelays(0, 35*time.Millisecond)
		outB, stB := runWithDelays(35*time.Millisecond, 0)
		if outA != outB {
			t.Fatalf("parallel completion order changed rendered HUD!\nA:\n%s\nB:\n%s", stripTestANSI(outA), stripTestANSI(outB))
		}
		if stA.Context.Limit != stB.Context.Limit || stA.Context.Used != stB.Context.Used || stA.Context.UsedPct != stB.Context.UsedPct {
			t.Fatalf("context differed by order: A=%+v B=%+v", stA.Context, stB.Context)
		}
		if stA.ContextDiagnostics == nil || stA.ContextDiagnostics.EffectiveLimitSource != "agy_db_orchestrator" {
			t.Fatalf("expected agy_db_orchestrator EffectiveLimitSource, got %+v", stA.ContextDiagnostics)
		}
		if stA.Tokens == nil || stB.Tokens == nil || stA.Tokens.Total != stB.Tokens.Total || stA.Tokens.Input != stB.Tokens.Input {
			t.Fatalf("tokens differed by order: A=%+v B=%+v", stA.Tokens, stB.Tokens)
		}
	})

	// 2. behavior.agyLocalDb = false -> ZERO DB I/O & pure % degradation (never overwritten by fallback!).
	t.Run("disabled_zero_db_io_and_pure_pct_degradation", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		cliDir := filepath.Join(tmp, "agy-cli")
		seedSQLiteAgyDB(t, filepath.Join(cliDir, "conversations", "conv-off.db"), []string{"gen_burst.bin"}, "")

		fc := cache.NewFileCache(cacheDir)
		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		prof, _ := config.PresetProfile("zen")
		prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
		off := false
		prof.Behavior.AgyLocalDb = &off

		agyWrapped := &delayedCollectorWrapper{inner: agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))}
		tr, _ := i18n.NewEmbedTranslator("")
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			staticConfigStore{profile: prof},
			[]port.Collector{agyWrapped},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svc.SetSessionSnapshotStore(snapStore)
		svc.SetNowFn(nowFn)

		raw, _ := json.Marshal(map[string]any{
			"conversation_id": "conv-off",
			"model":           map[string]any{"id": "gemini-4-neon", "display_name": "Gemini 4 Neon"},
			"context_window": map[string]any{
				"context_window_size": 1_048_576,
				"used_percentage":     61.0,
				"current_usage":       map[string]any{"input_tokens": 5400, "cache_read_input_tokens": 284000},
			},
		})
		out, err := svc.Render(context.Background(), port.RenderRequest{
			HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: tmp,
		})
		if err != nil {
			t.Fatal(err)
		}
		if agyWrapped.calls.Load() != 0 {
			t.Fatalf("agyLocalDb=false MUST perform 0 agydb collector calls, got %d", agyWrapped.calls.Load())
		}
		plain := stripTestANSI(string(out))
		if !strings.Contains(plain, "61%") || strings.Contains(plain, "/1M") || strings.Contains(plain, "289.4k") {
			t.Fatalf("agyLocalDb=false autoCompact must render pure 61%% without physical fraction, got:\n%s", plain)
		}
		snap, ok := snapStore.LoadLatest("agy", "conv-off")
		if !ok || snap.PrivacyPolicy == nil || !snap.PrivacyPolicy.IsCompleteV1() || !*snap.PrivacyPolicy.AgyLocalDbDenied {
			t.Fatalf("expected explicit PrivacyPolicy.AgyLocalDbDenied=true, got %+v", snap.PrivacyPolicy)
		}
		if snap.State.ContextDiagnostics == nil || snap.State.ContextDiagnostics.ReconcileState != "stdin_pct_only" ||
			snap.State.ContextDiagnostics.ObservedUsed != 289_400 || snap.State.ContextDiagnostics.PhysicalLimit != 1_048_576 {
			t.Fatalf("expected stdin_pct_only diagnostics preserving ObservedUsed & PhysicalLimit, got %+v", snap.State.ContextDiagnostics)
		}
	})

	// 3. TTFT-only DB row merges DB MeasuredTTFTMs with Hook throughput, and canceled-only DB falls back to Hook!
	t.Run("ttft_only_merges_with_hook_throughput_and_canceled_falls_back", func(t *testing.T) {
		runCase := func(fixture string) hud.CanonicalState {
			tmp := t.TempDir()
			cacheDir := filepath.Join(tmp, "cache")
			cliDir := filepath.Join(tmp, "agy-cli")
			convID := "conv-spd"
			seedSQLiteAgyDB(t, filepath.Join(cliDir, "conversations", convID+".db"), []string{fixture}, "")

			txPath := filepath.Join(tmp, "agy-steps.jsonl")
			txData := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T13:59:55Z","model":"gemini-4-neon","input_tokens":1000,"output_tokens":400}` + "\n"
			_ = os.WriteFile(txPath, []byte(txData), 0o600)

			fc := cache.NewFileCache(cacheDir)
			hookStore := cache.NewHookEventStore(cacheDir)
			invNum := 1
			initSteps := 0
			_ = hookStore.Apply(port.HookEvent{
				HostID: "agy", SessionID: convID, Event: "pre-invocation",
				TimestampUnixMs: now.Add(-5 * time.Second).UnixMilli(),
				InvocationNum:   &invNum, InitialNumSteps: &initSteps,
			}, now)
			_ = hookStore.Apply(port.HookEvent{
				HostID: "agy", SessionID: convID, Event: "post-invocation",
				TimestampUnixMs: now.Add(-1 * time.Second).UnixMilli(),
				InvocationNum:   &invNum,
			}, now)

			snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
			prof, _ := config.PresetProfile("full")
			tr, _ := i18n.NewEmbedTranslator("")

			svc := app.NewRenderService(
				map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
				staticConfigStore{profile: prof},
				[]port.Collector{
					agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
					transcript.NewCollector(fc, transcript.WithNowFn(nowFn)),
				},
				nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
			)
			svc.SetHookEventStore(hookStore)
			svc.SetSessionSnapshotStore(snapStore)
			svc.SetNowFn(nowFn)

			raw, _ := json.Marshal(map[string]any{
				"conversation_id": convID,
				"transcript_path": txPath,
				"model":           map[string]any{"id": "orchestrator", "display_name": "Orchestrator"},
			})
			if _, err := svc.Render(context.Background(), port.RenderRequest{
				HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: tmp,
			}); err != nil {
				t.Fatal(err)
			}
			snap, ok := snapStore.LoadLatest("agy", convID)
			if !ok {
				t.Fatal("missing snapshot")
			}
			return snap.State
		}

		// TTFT-only (out=0, ttft=900ms): MUST keep Hook CurrentTokSec (>0) AND DB MeasuredTTFTMs (900ms)!
		stTTFT := runCase("gen_ttft_only.bin")
		if stTTFT.Speed == nil || stTTFT.Speed.CurrentTokSec <= 0 || stTTFT.Speed.TTFTMs != 900 || stTTFT.Speed.TTFTProvenance != hud.SpeedProvenanceMeasured {
			t.Fatalf("TTFT-only DB + Hook merge failed: Speed=%+v", stTTFT.Speed)
		}

		// Canceled-only DB row: DB must NOT overwrite Hook throughput (TTFT remains unavailable).
		stCanc := runCase("gen_canceled.bin")
		if stCanc.Speed == nil || stCanc.Speed.CurrentTokSec <= 0 || stCanc.Speed.TTFTMs != 0 {
			t.Fatalf("canceled DB must fall back cleanly to Hook throughput: Speed=%+v", stCanc.Speed)
		}
	})

	// 4. agydb staging conflict MUST NOT block transcript CostResolver commit in the same PrepareRender!
	t.Run("agydb_staging_conflict_does_not_block_transcript_cost_commit", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		cliDir := filepath.Join(tmp, "agy-cli")
		convID := "conv-iso-stage"
		seedSQLiteAgyDB(t, filepath.Join(cliDir, "conversations", convID+".db"), []string{"gen_burst.bin"}, "")

		txPath := filepath.Join(tmp, "agy-cost.jsonl")
		txLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T14:00:00Z","model":"gemini-4-neon","input_tokens":1000,"output_tokens":0}` + "\n"
		_ = os.WriteFile(txPath, []byte(txLine), 0o600)

		fc := cache.NewFileCache(cacheDir)
		csStore := cache.NewCostStateStore(cacheDir)
		ledger := cache.NewCostLedger(cacheDir)
		catStore := &stubCatalogStore{
			ok: true,
			cat: domainpricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models:        map[string]domainpricing.ModelPrice{"gemini-4-neon": {InputPer1M: 1000.0}},
			},
		}
		resolver := app.NewCostResolver(catStore, csStore, ledger)
		costOn := true
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = &costOn
		prof.Cost.Source = "catalog"
		tr, _ := i18n.NewEmbedTranslator("")

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			staticConfigStore{profile: prof},
			[]port.Collector{
				agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
				transcript.NewCollector(fc, transcript.WithNowFn(nowFn)),
			},
			ledger, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svc.SetCostResolver(resolver)
		svc.SetNowFn(nowFn)
		var stageCount atomic.Int32
		svc.SetStagingFactory(func() port.StagingCacheStore {
			n := stageCount.Add(1)
			st := cache.NewStagingCacheStore(fc)
			if n == 2 {
				// Second staging store is the dedicated agydb staging store -> force conflict!
				return &failingAgyStagingStore{StagingCacheStore: st, failBucket: "agydb"}
			}
			return st
		})

		raw, _ := json.Marshal(map[string]any{
			"conversation_id": convID,
			"transcript_path": txPath,
			"model":           map[string]any{"id": "gemini-4-neon", "display_name": "Gemini 4 Neon"},
		})
		prep, err := svc.PrepareRender(context.Background(), port.RenderRequest{
			HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: tmp,
		})
		if err != nil {
			t.Fatal(err)
		}
		if stageCount.Load() < 2 {
			t.Fatalf("expected dedicated separate StagingCacheStore for agydb, got %d staging stores", stageCount.Load())
		}
		prep.Commit()

		cs, ok := csStore.Load("agy", convID)
		if !ok || cs.AccumulatedNano <= 0 {
			t.Fatalf("agydb staging conflict blocked transcript cost commit! ok=%v cs=%+v", ok, cs)
		}
	})
}

func TestRenderServiceOrdinaryMidRenderReloadRevokesAndUnreadableDeniesAllAgyDBPublication(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 10, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	runMidRenderMutation := func(t *testing.T, mutate func(cfgPath string)) {
		t.Helper()
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		cliDir := filepath.Join(tmp, "agy-cli")
		wsDir := filepath.Join(tmp, "ws")
		for _, d := range []string{cfgDir, cacheDir, cliDir, wsDir} {
			_ = os.MkdirAll(d, 0o700)
		}
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		if err := os.WriteFile(cfgPath, []byte(`{"preset":"full","behavior":{"agyLocalDb":true}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		convID := "conv-revoke"
		seedSQLiteAgyDB(t, filepath.Join(cliDir, "conversations", convID+".db"), []string{"gen_burst.bin"}, "")

		cfgStore := jsonc.NewStore(cfgDir)
		fc := cache.NewFileCache(cacheDir)
		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		agyCol := agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))
		swr := app.NewSWRCoordinator([]port.Collector{agyCol}, nowFn)
		defer func() { _ = swr.Close(context.Background()) }()

		tr, _ := i18n.NewEmbedTranslator("")
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			cfgStore,
			[]port.Collector{agyCol},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svc.SetSessionSnapshotStore(snapStore)
		svc.SetSWRCoordinator(swr)
		svc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
		svc.SetAgyConvRootResolver(func(_ map[string]string) (string, bool) {
			return filepath.Join(cliDir, "conversations"), true
		})
		svc.SetNowFn(nowFn)
		svc.SetTestAfterCollectHook(func() {
			mutate(cfgPath)
		})

		raw, _ := json.Marshal(map[string]any{
			"conversation_id": convID,
			"model":           map[string]any{"id": "gemini-4-neon", "display_name": "Gemini 4 Neon"},
			"context_window": map[string]any{
				"context_window_size": 1_048_576,
				"used_percentage":     61.0,
				"current_usage":       map[string]any{"input_tokens": 5000, "cache_read_input_tokens": 200000},
			},
		})
		// Ordinary Render (deferCommit == false)!
		out, err := svc.Render(context.Background(), port.RenderRequest{
			HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: wsDir,
		})
		if err != nil {
			t.Fatal(err)
		}
		plain := stripTestANSI(string(out))
		if strings.Contains(plain, "/512k") || !strings.Contains(plain, "61%") {
			t.Fatalf("revoked ordinary render leaked agy_db ceiling instead of degrading to pure 61%%:\n%s", plain)
		}

		// 1. ZERO agydb cache files written on disk!
		agyBucketDir := filepath.Join(cacheDir, "buckets", "agydb")
		if ents, err := os.ReadDir(agyBucketDir); err == nil && len(ents) > 0 {
			t.Fatalf("revoked ordinary render wrote %d files into agydb disk cache!", len(ents))
		}
		// 2. ZERO SWR entries published (read-only lookup MUST miss)!
		if _, hit := swr.Collect(context.Background(), agyCol, hud.CanonicalState{
			HostID:    "agy",
			Workspace: hud.WorkspaceInfo{ConversationID: convID, SessionID: convID, CWD: wsDir},
		}, true); hit {
			t.Fatalf("revoked ordinary render published agydb entry into SWR!")
		}
		// 3. Snapshot explicitly records PrivacyPolicy.AgyLocalDbDenied == true!
		snap, ok := snapStore.LoadLatest("agy", convID)
		if !ok || snap.PrivacyPolicy == nil || !snap.PrivacyPolicy.IsCompleteV1() || !*snap.PrivacyPolicy.AgyLocalDbDenied {
			t.Fatalf("revoked ordinary render missing explicit AgyLocalDbDenied=true: %+v", snap.PrivacyPolicy)
		}
		if snap.State.ContextDiagnostics != nil && snap.State.ContextDiagnostics.TokenBreakdown != nil {
			t.Fatalf("revoked ordinary render persisted agydb TokenBreakdown: %+v", snap.State.ContextDiagnostics)
		}
	}

	t.Run("ordinary_reload_true_to_false", func(t *testing.T) {
		runMidRenderMutation(t, func(cfgPath string) {
			_ = os.WriteFile(cfgPath, []byte(`{"preset":"full","behavior":{"agyLocalDb":false}}`+"\n"), 0o600)
		})
	})

	t.Run("ordinary_reload_corrupt_or_unreadable_not_valid", func(t *testing.T) {
		runMidRenderMutation(t, func(cfgPath string) {
			_ = os.WriteFile(cfgPath, []byte(`{"preset":"full","behavior":{"agyLocalDb":null}}`+"\n"), 0o600)
		})
	})

	t.Run("ordinary_reload_replaced_with_directory_not_valid", func(t *testing.T) {
		runMidRenderMutation(t, func(cfgPath string) {
			_ = os.Remove(cfgPath)
			_ = os.Mkdir(cfgPath, 0o700)
		})
	})

	// 4. PrepareRender without Commit() creates ZERO .hmac.key, ZERO agydb disk cache, ZERO SWR publication!
	t.Run("abandoned_prepare_render_creates_zero_hmac_key_and_zero_agydb_writes", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		cliDir := filepath.Join(tmp, "agy-cli")
		wsDir := filepath.Join(tmp, "ws")
		for _, d := range []string{cfgDir, cacheDir, cliDir, wsDir} {
			_ = os.MkdirAll(d, 0o700)
		}
		convID := "conv-prep-abort"
		seedSQLiteAgyDB(t, filepath.Join(cliDir, "conversations", convID+".db"), []string{"gen_burst.bin"}, "")

		cfgStore := jsonc.NewStore(cfgDir)
		fc := cache.NewFileCache(cacheDir)
		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		agyCol := agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))
		swr := app.NewSWRCoordinator([]port.Collector{agyCol}, nowFn)
		defer func() { _ = swr.Close(context.Background()) }()
		tr, _ := i18n.NewEmbedTranslator("")

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			cfgStore,
			[]port.Collector{agyCol},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svc.SetSessionSnapshotStore(snapStore)
		svc.SetSWRCoordinator(swr)
		svc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
		svc.SetAgyConvRootResolver(func(_ map[string]string) (string, bool) {
			return filepath.Join(cliDir, "conversations"), true
		})
		svc.SetNowFn(nowFn)

		raw, _ := json.Marshal(map[string]any{
			"conversation_id": convID,
			"model":           map[string]any{"id": "gemini-4-neon", "display_name": "Gemini 4 Neon"},
		})
		if _, err := svc.PrepareRender(context.Background(), port.RenderRequest{
			HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: wsDir,
		}); err != nil {
			t.Fatal(err)
		}
		// Do NOT call prep.Commit()!
		if _, err := os.Stat(filepath.Join(cacheDir, "sessions", ".hmac.key")); err == nil {
			t.Fatal("abandoned PrepareRender created .hmac.key on disk!")
		}
		if ents, err := os.ReadDir(filepath.Join(cacheDir, "buckets", "agydb")); err == nil && len(ents) > 0 {
			t.Fatalf("abandoned PrepareRender wrote %d agydb cache files!", len(ents))
		}
		if _, hit := swr.Collect(context.Background(), agyCol, hud.CanonicalState{
			HostID:    "agy",
			Workspace: hud.WorkspaceInfo{ConversationID: convID, SessionID: convID, CWD: wsDir},
		}, true); hit {
			t.Fatal("abandoned PrepareRender published SWR entry!")
		}
	})

	// 5. Daemon IPC non-default ConfigPath forces agyLocalDbAllowed = false (ZERO DB I/O)!
	t.Run("ipc_untrusted_config_path_forces_agy_local_db_denied", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		cliDir := filepath.Join(tmp, "agy-cli")
		for _, d := range []string{cfgDir, cacheDir, cliDir} {
			_ = os.MkdirAll(d, 0o700)
		}
		altCfg := filepath.Join(tmp, "alt.jsonc")
		_ = os.WriteFile(altCfg, []byte(`{"preset":"full","behavior":{"agyLocalDb":true}}`+"\n"), 0o600)
		seedSQLiteAgyDB(t, filepath.Join(cliDir, "conversations", "conv-ipc.db"), []string{"gen_burst.bin"}, "")

		fc := cache.NewFileCache(cacheDir)
		agyWrapped := &delayedCollectorWrapper{inner: agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))}
		tr, _ := i18n.NewEmbedTranslator("")
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			jsonc.NewStore(cfgDir),
			[]port.Collector{agyWrapped},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svc.SetNowFn(nowFn)

		raw, _ := json.Marshal(map[string]any{
			"conversation_id": "conv-ipc",
			"model":           map[string]any{"id": "gemini-4-neon"},
		})
		if _, err := svc.Render(context.Background(), port.RenderRequest{
			HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: tmp,
			ConfigPath: altCfg, IsCLIExplicitConfig: false,
		}); err != nil {
			t.Fatal(err)
		}
		if agyWrapped.calls.Load() != 0 {
			t.Fatalf("IPC untrusted ConfigPath MUST deny agydb (0 calls), got %d", agyWrapped.calls.Load())
		}
	})
}

func TestSWRCoordinatorAgyDBSessionIsolationJournalMandatoryInvalidationAndAbandonedPrepare(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	cliDir := filepath.Join(tmp, "agy-cli")
	wsDir := filepath.Join(tmp, "shared-cwd")
	_ = os.MkdirAll(wsDir, 0o700)

	dbA := filepath.Join(cliDir, "conversations", "conv-A.db")
	dbB := filepath.Join(cliDir, "conversations", "conv-B.db")
	seedSQLiteAgyDB(t, dbA, []string{"gen_burst.bin"}, "")
	seedSQLiteAgyDB(t, dbB, []string{"gen_orchestrator_planner.bin"}, "")

	fc := cache.NewFileCache(cacheDir)
	agyCol := agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))

	var mu sync.Mutex
	curNow := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return curNow
	}

	swr := app.NewSWRCoordinator([]port.Collector{agyCol}, clock)
	defer func() { _ = swr.Close(context.Background()) }()

	inA := hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{CWD: wsDir, SessionID: "conv-A", ConversationID: "conv-A"}}
	inB := hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{CWD: wsDir, SessionID: "conv-B", ConversationID: "conv-B"}}

	// 1. Same CWD: conv-A and conv-B are strictly isolated by DomainKeyCollector!
	stA, pubA, hitA := swr.CollectWithOptions(context.Background(), agyCol, inA, app.SWRCollectOptions{
		DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
	})
	if !hitA || stA.AgyDB == nil || !stA.AgyDB.Available || stA.AgyDB.IsOrchestrator {
		t.Fatalf("conv-A mismatch: hit=%v agy=%+v", hitA, stA.AgyDB)
	}
	// Before invoking pubA, read-only lookup MUST miss (abandoned PrepareRender zero publication!).
	if _, roHit := swr.Collect(context.Background(), agyCol, inA, true); roHit {
		t.Fatal("DeferPublication leaked entry into SWR before publish callback!")
	}
	if pubA != nil {
		pubA()
	}

	stB, pubB, hitB := swr.CollectWithOptions(context.Background(), agyCol, inB, app.SWRCollectOptions{
		DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
	})
	if !hitB || stB.AgyDB == nil || !stB.AgyDB.Available || !stB.AgyDB.IsOrchestrator {
		t.Fatalf("conv-B mismatch (want Orchestrator): hit=%v agy=%+v", hitB, stB.AgyDB)
	}
	if pubB != nil {
		pubB()
	}

	// Re-verify conv-A still returns non-orchestrator from SWR (no cross-contamination!).
	stACached, _, hitA2 := swr.CollectWithOptions(context.Background(), agyCol, inA, app.SWRCollectOptions{ReadOnly: true})
	if !hitA2 || stACached.AgyDB == nil || stACached.AgyDB.IsOrchestrator {
		t.Fatalf("conv-A polluted by conv-B: hit=%v agy=%+v", hitA2, stACached.AgyDB)
	}

	// 2. WAL append between scan and deferred publish: publishing old scan binds OLD ScanChangeSig,
	//    so next call sees sigChanged and penetrates immediately!
	stA3, pubA3, hitA3 := swr.CollectWithOptions(context.Background(), agyCol, inA, app.SWRCollectOptions{
		DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
	})
	if !hitA3 || stA3.AgyDB == nil {
		t.Fatalf("expected conv-A hit")
	}
	// Now mutate conv-A DB via WAL append BEFORE calling pubA3!
	seedSQLiteAgyDB(t, dbA, []string{"gen_burst.bin", "gen_orchestrator_planner.bin"}, "")
	if pubA3 != nil {
		pubA3()
	}
	// Next call within 1s fresh TTL MUST detect sigChanged and pick up the newly appended orchestrator row!
	stA4, pubA4, hitA4 := swr.CollectWithOptions(context.Background(), agyCol, inA, app.SWRCollectOptions{
		DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
	})
	if !hitA4 || stA4.AgyDB == nil || !stA4.AgyDB.IsOrchestrator {
		t.Fatalf("WAL append between scan & publish was masked by wrong signature binding! hit=%v agy=%+v", hitA4, stA4.AgyDB)
	}
	if pubA4 != nil {
		pubA4()
	}

	// 3. Non-empty -journal triggers mandatory ChangeSigInvalidate even under <25ms budget!
	journalPath := dbA + "-journal"
	if err := os.WriteFile(journalPath, []byte("non-empty-rollback-journal"), 0o600); err != nil {
		t.Fatal(err)
	}
	shortCtx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, _, hitJ := swr.CollectWithOptions(shortCtx, agyCol, inA, app.SWRCollectOptions{
		DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
	}); hitJ {
		t.Fatal("non-empty -journal MUST invalidate and forbid stale SWR return even under <25ms budget!")
	}
	_ = os.Remove(journalPath)

	// 4. Shared OperationBudget across ChangeSignature + CollectWithStatus via ScopedBudgetCollector!
	var budgetsCreated atomic.Int32
	budgetCol := agydb.NewCollector(fc,
		agydb.WithCLIDirOverride(cliDir),
		agydb.WithBudgetFactory(func(ctx context.Context) *agydb.OperationBudget {
			budgetsCreated.Add(1)
			b := agydb.NewOperationBudget(ctx)
			return b
		}),
	)
	swr2 := app.NewSWRCoordinator([]port.Collector{budgetCol}, clock)
	defer func() { _ = swr2.Close(context.Background()) }()
	if _, _, hit := swr2.CollectWithOptions(context.Background(), budgetCol, inB, app.SWRCollectOptions{
		DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
	}); !hit {
		t.Fatal("expected hit on budgetCol")
	}
	if budgetsCreated.Load() != 1 {
		t.Fatalf("expected ChangeSignature + CollectWithStatus to share 1 OperationBudget via ScopedBudgetCollector, created %d", budgetsCreated.Load())
	}
}

type failingAgySWRStub struct {
	mu      sync.Mutex
	sig     port.ChangeSignatureResult
	status  port.CollectStatus
	calls   int
	sigHits int
}

func (f *failingAgySWRStub) Name() string         { return "agydb" }
func (f *failingAgySWRStub) RequiredBy() []string { return []string{"context"} }
func (f *failingAgySWRStub) SWRDomainKey(st *hud.CanonicalState) string {
	return "stub:" + st.Workspace.ConversationID
}
func (f *failingAgySWRStub) ChangeSignature(_ context.Context, _ *hud.CanonicalState) port.ChangeSignatureResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sigHits++
	return f.sig
}
func (f *failingAgySWRStub) Collect(ctx context.Context, st *hud.CanonicalState) error {
	_, err := f.CollectWithStatus(ctx, st)
	return err
}
func (f *failingAgySWRStub) CollectWithStatus(_ context.Context, st *hud.CanonicalState) (port.CollectStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.status == port.CollectStatusOK {
		st.AgyDB = &hud.AgyDBTelemetry{
			Available:     true,
			CtxUsed:       123_000,
			CtxMax:        512_000,
			ScanChangeSig: f.sig.Signature,
		}
		return port.CollectStatusOK, nil
	}
	return f.status, nil
}

func TestSWRCoordinatorAgyDBOversized16MiBScanCircuitBreakerAndRevokedZeroSlot(t *testing.T) {
	// 1. >16 MiB DB via SWRCoordinator: MUST succeed foreground scan (Available==true) while NEVER caching in SWR!
	t.Run("oversized_16mib_db_succeeds_via_swr_without_caching", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		cliDir := filepath.Join(tmp, "agy-cli")
		convID := "conv-big16m"
		dbPath := filepath.Join(cliDir, "conversations", convID+".db")
		seedSQLiteAgyDB(t, dbPath, []string{"gen_orchestrator_planner.bin"}, `
			INSERT INTO gen_metadata(idx, data) VALUES(2, zeroblob(17000000));
			PRAGMA wal_checkpoint(TRUNCATE);
		`)
		fi, err := os.Stat(dbPath)
		if err != nil || fi.Size() <= 16<<20 {
			t.Fatalf("expected >16 MiB DB, stat err=%v size=%d", err, fi.Size())
		}

		fc := cache.NewFileCache(cacheDir)
		agyCol := agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))
		now := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
		swr := app.NewSWRCoordinator([]port.Collector{agyCol}, func() time.Time { return now })
		defer func() { _ = swr.Close(context.Background()) }()

		in := hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{ConversationID: convID, SessionID: convID, CWD: tmp}}
		st, pubFn, hit := swr.CollectWithOptions(context.Background(), agyCol, in, app.SWRCollectOptions{
			DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
		})
		if !hit || st.AgyDB == nil || !st.AgyDB.Available || st.AgyDB.CtxUsed != 120_000 {
			t.Fatalf(">16 MiB DB via SWRCoordinator failed: hit=%v agy=%+v", hit, st.AgyDB)
		}
		if pubFn != nil {
			pubFn()
		}
		// Uncacheable >16 MiB DB must NEVER be cached in SWR!
		if _, roHit := swr.Collect(context.Background(), agyCol, in, true); roHit {
			t.Fatalf(">16 MiB DB was cached in SWR despite uncacheable identity")
		}
	})

	// 2. DeferPublication circuit breaker (3 authorized failures -> 30s open),
	//    abandoned/revoked calls create ZERO SWR slots & do NOT evict LRU,
	//    and ChangeSigInvalidate under open circuit still forbids stale reuse!
	t.Run("defer_publication_breaker_revoked_zero_eviction_and_open_circuit_journal_invalidation", func(t *testing.T) {
		var mu sync.Mutex
		now := time.Date(2026, 12, 29, 16, 5, 0, 0, time.UTC)
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}

		stub := &failingAgySWRStub{
			sig:    port.ChangeSignatureResult{Status: port.ChangeSigValid, Signature: "sig-v1"},
			status: port.CollectStatusOK,
		}
		swr := app.NewSWRCoordinator([]port.Collector{stub}, clock)
		defer func() { _ = swr.Close(context.Background()) }()

		// Fill SWR domain to exact 64-entry cap with published entries fill-aa..fill-cl (monotonically advancing clock so fill-aa is strictly LRU).
		for i := 0; i < 64; i++ {
			mu.Lock()
			now = now.Add(time.Millisecond)
			mu.Unlock()
			id := "fill-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
			in := hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{ConversationID: id, SessionID: id}}
			_, pub, hit := swr.CollectWithOptions(context.Background(), stub, in, app.SWRCollectOptions{
				DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
			})
			if !hit || pub == nil {
				t.Fatalf("seed fill %d failed", i)
			}
			pub()
		}

		// Abandoned/revoked DeferPublication on a 65th key MUST NOT create a slot or evict conv-0 ("fill-aa")!
		inRevoked := hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{ConversationID: "revoked-65", SessionID: "revoked-65"}}
		_, _, hitRev := swr.CollectWithOptions(context.Background(), stub, inRevoked, app.SWRCollectOptions{
			DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
		})
		if !hitRev {
			t.Fatal("expected probe hit before revoke")
		}
		// Do NOT call publishFn! Verify fill-aa was NOT evicted!
		inFirst := hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{ConversationID: "fill-aa", SessionID: "fill-aa"}}
		if _, roHit := swr.Collect(context.Background(), stub, inFirst, true); !roHit {
			t.Fatal("abandoned DeferPublication created SWR slot and evicted existing LRU entry fill-aa!")
		}

		// Now switch stub to failing and test 3x/30s circuit breaker on a fresh key:
		// First 3 abandoned failures (callback discarded) MUST NOT trip breaker.
		stub.mu.Lock()
		stub.status = port.CollectStatusFailedOrTimeout
		stub.calls = 0
		stub.mu.Unlock()
		inBreak := hud.CanonicalState{HostID: "agy", Workspace: hud.WorkspaceInfo{ConversationID: "breaker-key", SessionID: "breaker-key"}}
		for i := 0; i < 3; i++ {
			_, _, hit := swr.CollectWithOptions(context.Background(), stub, inBreak, app.SWRCollectOptions{
				DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
			})
			if hit {
				t.Fatalf("unexpected hit on failed probe")
			}
		}
		// 3 authorized failures (invoking returned deferred failure callback) MUST open the circuit!
		for i := 0; i < 3; i++ {
			_, fn, hit := swr.CollectWithOptions(context.Background(), stub, inBreak, app.SWRCollectOptions{
				DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
			})
			if hit {
				t.Fatalf("unexpected hit on failed probe")
			}
			if fn == nil {
				t.Fatalf("DeferPublication failure %d returned nil breaker callback", i+1)
			}
			fn()
		}
		stub.mu.Lock()
		callsBeforeOpen := stub.calls
		stub.mu.Unlock()
		if callsBeforeOpen != 6 {
			t.Fatalf("expected 6 probe calls (3 abandoned + 3 authorized), got %d", callsBeforeOpen)
		}

		// 7th call within 30s cooldown MUST fail fast without calling collector!
		_, _, hitOpen := swr.CollectWithOptions(context.Background(), stub, inBreak, app.SWRCollectOptions{
			DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
		})
		if hitOpen {
			t.Fatal("expected fail-fast miss under open circuit")
		}
		stub.mu.Lock()
		callsWhileOpen := stub.calls
		stub.mu.Unlock()
		if callsWhileOpen != callsBeforeOpen {
			t.Fatalf("open circuit did not fail fast: calls grew %d -> %d", callsBeforeOpen, callsWhileOpen)
		}

		// Open circuit on a cached key + ChangeSigInvalidate (e.g. non-empty -journal):
		// First recover after 31s and cache a fresh value, advance past 1s TTL with changed sig to trip breaker,
		// then verify ChangeSigInvalidate STILL invalidates & forbids stale reuse under open circuit!
		mu.Lock()
		now = now.Add(31 * time.Second)
		mu.Unlock()
		stub.mu.Lock()
		stub.status = port.CollectStatusOK
		stub.sig = port.ChangeSignatureResult{Status: port.ChangeSigValid, Signature: "sig-v2"}
		stub.mu.Unlock()
		_, pubRec, hitRec := swr.CollectWithOptions(context.Background(), stub, inBreak, app.SWRCollectOptions{
			DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
		})
		if !hitRec || pubRec == nil {
			t.Fatal("half-open recovery probe failed")
		}
		pubRec()

		// Now advance past 1s fresh TTL (into stale window), change signature, and fail 3 times to open circuit while stale data exists.
		mu.Lock()
		now = now.Add(2 * time.Second)
		mu.Unlock()
		stub.mu.Lock()
		stub.status = port.CollectStatusFailedOrTimeout
		stub.sig = port.ChangeSignatureResult{Status: port.ChangeSigValid, Signature: "sig-v3"}
		stub.mu.Unlock()
		for i := 0; i < 3; i++ {
			_, fn, _ := swr.CollectWithOptions(context.Background(), stub, inBreak, app.SWRCollectOptions{
				DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
			})
			if fn != nil {
				fn()
			}
		}
		// While circuit is open and stale data exists, non-empty -journal (ChangeSigInvalidate) MUST invalidate and return false!
		stub.mu.Lock()
		stub.sig = port.ChangeSignatureResult{Status: port.ChangeSigInvalidate}
		stub.mu.Unlock()
		if _, _, hitJ := swr.CollectWithOptions(context.Background(), stub, inBreak, app.SWRCollectOptions{
			DeferPublication: true, DeferBackground: true, BypassStaleOnChange: true,
		}); hitJ {
			t.Fatal("ChangeSigInvalidate under open circuit returned stale SWR data!")
		}
		// Even after journal disappears, invalidated entry MUST stay cleared (read-only miss)!
		stub.mu.Lock()
		stub.sig = port.ChangeSignatureResult{Status: port.ChangeSigValid, Signature: "sig-v2"}
		stub.mu.Unlock()
		if _, roHit := swr.Collect(context.Background(), stub, inBreak, true); roHit {
			t.Fatal("invalidated entry survived ChangeSigInvalidate under open circuit!")
		}
	})
}
