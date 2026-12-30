package app_test

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

func appendProtoVarintField(dst []byte, fieldNum uint64, val uint64) []byte {
	dst = binary.AppendUvarint(dst, fieldNum<<3) // wire type 0 (varint)
	return binary.AppendUvarint(dst, val)
}

func appendProtoBytesField(dst []byte, fieldNum uint64, payload []byte) []byte {
	dst = binary.AppendUvarint(dst, (fieldNum<<3)|2)
	dst = binary.AppendUvarint(dst, uint64(len(payload)))
	return append(dst, payload...)
}

func makeAgyGenBlob(displayName, responseModel string, ctxUsed, ctxMax int64) []byte {
	var cw []byte
	if ctxUsed > 0 {
		cw = appendProtoVarintField(cw, 1, uint64(ctxUsed))
	}
	if ctxMax > 0 {
		cw = appendProtoVarintField(cw, 4, uint64(ctxMax))
	}
	var cm []byte
	if len(cw) > 0 {
		wrap := appendProtoBytesField(nil, 10, cw)
		cm = appendProtoBytesField(cm, 9, wrap)
	}
	if responseModel != "" {
		cm = appendProtoBytesField(cm, 19, []byte(responseModel))
	}
	if displayName != "" {
		cm = appendProtoBytesField(cm, 21, []byte(displayName))
	}
	return appendProtoBytesField(nil, 1, cm)
}

func seedSQLiteAgyDBBlobs(t *testing.T, dbPath string, blobs [][]byte) {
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
	sql.WriteString("DROP TABLE IF EXISTS gen_metadata;\nDROP TABLE IF EXISTS steps;\n")
	sql.WriteString("CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);\n")
	sql.WriteString("CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);\n")
	for i, blob := range blobs {
		fmt.Fprintf(&sql, "INSERT INTO gen_metadata(idx, data) VALUES(%d, X'%s');\n", i+1, strings.ToUpper(hex.EncodeToString(blob)))
	}
	cmd := exec.Command(sqliteBin, dbPath)
	cmd.Stdin = strings.NewReader(sql.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sqlite3 seed blobs failed: %v\n%s", err, string(out))
	}
}

func assertNoForbiddenEvidenceJSONKeys(t *testing.T, rep port.InspectReport) map[string]any {
	t.Helper()
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("json.Marshal InspectReport: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("json.Unmarshal InspectReport: %v", err)
	}
	forbidden := map[string]bool{
		"usedSource": true, "UsedSource": true,
		"transcriptModelFamily": true, "TranscriptModelFamily": true,
		"transcriptUsed": true, "TranscriptUsed": true,
		"provenanceVersion": true, "ProvenanceVersion": true,
		"transcriptContextUsed": true, "TranscriptContextUsed": true,
		"transcriptContextModel": true, "TranscriptContextModel": true,
		"transcriptContextEstimated": true, "TranscriptContextEstimated": true,
		"preEvaluatedSwitched": true, "PreEvaluatedSwitched": true,
		"lastResponseModelFamily": true, "LastResponseModelFamily": true,
		"lastModelRedacted": true, "LastModelRedacted": true,
	}
	var walk func(v any, path string)
	walk = func(v any, path string) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if forbidden[k] {
					t.Fatalf("public inspect JSON leaked forbidden internal key %q at %s.%s", k, path, k)
				}
				walk(val, path+"."+k)
			}
		case []any:
			for i, val := range x {
				walk(val, fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	walk(doc, "$")

	allowedEvidenceKeys := map[string]bool{
		"schemaVersion": true, "modelId": true, "hostUsed": true, "hasHostUsed": true,
		"hostLimit": true, "hostLimitSource": true, "hostUsedPct": true, "hasHostUsedPct": true,
		"catalogRawLimit": true, "observedUsed": true, "observedEstimated": true,
		"rolloutUsed": true, "rolloutLimit": true, "rolloutEstimated": true,
		"rolloutModel": true, "rolloutCompactions": true, "rolloutOffset": true,
		"rolloutSourceGen": true, "rolloutPrefixFullSha256": true, "hints": true,
	}
	stMap, _ := doc["state"].(map[string]any)
	diagMap, _ := stMap["contextDiagnostics"].(map[string]any)
	evMap, _ := diagMap["evidence"].(map[string]any)
	for k := range evMap {
		if !allowedEvidenceKeys[k] {
			t.Fatalf("public inspect JSON evidence exposed unexpected key %q: %v", k, evMap)
		}
	}
	return evMap
}

type swrCountingTranscriptCollector struct {
	inner port.Collector
	calls *atomic.Int32
}

func (c *swrCountingTranscriptCollector) Name() string         { return c.inner.Name() }
func (c *swrCountingTranscriptCollector) RequiredBy() []string { return c.inner.RequiredBy() }
func (c *swrCountingTranscriptCollector) Collect(ctx context.Context, st *hud.CanonicalState) error {
	c.calls.Add(1)
	return c.inner.Collect(ctx, st)
}
func (c *swrCountingTranscriptCollector) CollectWithStatus(ctx context.Context, st *hud.CanonicalState) (port.CollectStatus, error) {
	c.calls.Add(1)
	if sc, ok := c.inner.(port.StatusCollector); ok {
		return sc.CollectWithStatus(ctx, st)
	}
	if err := c.inner.Collect(ctx, st); err != nil {
		return port.CollectStatusFailedOrTimeout, err
	}
	return port.CollectStatusOK, nil
}
func (c *swrCountingTranscriptCollector) WithCacheStore(store port.CacheStore) port.Collector {
	if sc, ok := c.inner.(port.CacheScopedCollector); ok {
		return &swrCountingTranscriptCollector{inner: sc.WithCacheStore(store), calls: c.calls}
	}
	return c
}

func TestAgyRenderAndLiveInspectEndToEndModelMatching(t *testing.T) {
	now := time.Date(2026, 12, 29, 18, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	tr, _ := i18n.NewEmbedTranslator("")

	// (a) Full RenderService.Render with xhigh ID & missing ID against matching DB -> renders 94% & 479.6k/512k.
	t.Run("a_render_matching_id_and_missing_id_shows_fraction", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			id   string
		}{
			{"with_xhigh_id", "gemini-4-neon-xhigh"},
			{"missing_id", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tmp := t.TempDir()
				cacheDir := filepath.Join(tmp, "cache")
				cliDir := filepath.Join(tmp, "agy-cli")
				convID := "conv-a-" + tc.name
				seedSQLiteAgyDBBlobs(t, filepath.Join(cliDir, "conversations", convID+".db"), [][]byte{
					makeAgyGenBlob("Gemini Neon (XHigh)", "gemini-4-neon", 479_601, 512_000),
				})

				fc := cache.NewFileCache(cacheDir)
				prof, _ := config.PresetProfile("zen")
				prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
				svc := app.NewRenderService(
					map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
					staticConfigStore{profile: prof},
					[]port.Collector{agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))},
					nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
				)
				svc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
				svc.SetNowFn(nowFn)

				raw, _ := json.Marshal(map[string]any{
					"conversation_id": convID,
					"model":           map[string]any{"id": tc.id, "display_name": "Gemini Neon (XHigh)"},
					"context_window":  map[string]any{"context_window_size": 1_048_576, "used_percentage": 93.8},
				})
				out, err := svc.Render(context.Background(), port.RenderRequest{
					HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: tmp,
				})
				if err != nil {
					t.Fatal(err)
				}
				plain := stripTestANSI(string(out))
				if !strings.Contains(plain, "94%") || !strings.Contains(plain, "479.6k/512k") {
					t.Fatalf("%s: expected 94%% and 479.6k/512k, got:\n%s", tc.name, plain)
				}
			})
		}
	})

	// (b) Missing ID Render -> persist snapshot (including legacy ev.ModelID variant) -> update live DB to 491234/512000 -> live Inspect reads 491234/512000.
	t.Run("b_missing_id_render_to_live_inspect_reads_updated_db", func(t *testing.T) {
		for _, legacyModelID := range []bool{false, true} {
			subName := "clean_v2_snapshot"
			if legacyModelID {
				subName = "legacy_ev_model_id_variant"
			}
			t.Run(subName, func(t *testing.T) {
				tmp := t.TempDir()
				cfgDir := filepath.Join(tmp, "cfg")
				cacheDir := filepath.Join(tmp, "cache")
				cliDir := filepath.Join(tmp, "agy-cli")
				wsDir := filepath.Join(tmp, "ws")
				for _, d := range []string{cfgDir, cacheDir, cliDir, wsDir} {
					_ = os.MkdirAll(d, 0o700)
				}
				convDir := filepath.Join(cliDir, "conversations")
				convID := "conv-b-" + subName
				dbPath := filepath.Join(convDir, convID+".db")
				seedSQLiteAgyDBBlobs(t, dbPath, [][]byte{
					makeAgyGenBlob("Gemini Neon (XHigh)", "gemini-4-neon", 479_601, 512_000),
				})

				cfgStore := jsonc.NewStore(cfgDir)
				fc := cache.NewFileCache(cacheDir)
				snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
				resolverFn := func(_ map[string]string) (string, bool) { return convDir, true }

				renderSvc := app.NewRenderService(
					map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
					cfgStore,
					[]port.Collector{agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))},
					nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
				)
				renderSvc.SetSessionSnapshotStore(snapStore)
				renderSvc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
				renderSvc.SetAgyConvRootResolver(resolverFn)
				renderSvc.SetNowFn(nowFn)

				raw, _ := json.Marshal(map[string]any{
					"conversation_id": convID,
					"model":           map[string]any{"id": "", "display_name": "Gemini Neon (XHigh)"},
					"context_window":  map[string]any{"context_window_size": 1_048_576, "used_percentage": 93.8},
				})
				if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
					HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: wsDir,
				}); err != nil {
					t.Fatal(err)
				}

				if legacyModelID {
					// Simulate a legacy persisted snapshot whose ev.ModelID held the DisplayName.
					snap, ok := snapStore.LoadLatest("agy", convID)
					if !ok {
						t.Fatal("missing persisted snapshot")
					}
					snap.State.ContextDiagnostics.Evidence.ModelID = "Gemini Neon (XHigh)"
					snap.AgyConvRoot = convDir
					if err := snapStore.SaveIfChanged(snap, now.Add(10*time.Second)); err != nil {
						t.Fatal(err)
					}
				}

				// Advance live DB to 491234/512000.
				seedSQLiteAgyDBBlobs(t, dbPath, [][]byte{
					makeAgyGenBlob("Gemini Neon (XHigh)", "gemini-4-neon", 491_234, 512_000),
				})

				var colCnt, sigCnt atomic.Int32
				spyCol := &spyAgyDBCollector{
					inner:       agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
					collectCnt:  &colCnt,
					sigProbeCnt: &sigCnt,
				}
				inspectSvc := app.NewInspectService(snapStore, []port.Collector{spyCol}, nil, nil)
				inspectSvc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
				inspectSvc.SetConfigStore(cfgStore)
				inspectSvc.SetAgyConvRootResolver(resolverFn)
				inspectSvc.SetNowFn(nowFn)

				rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{
					HostID: "agy", SessionID: convID, CWD: wsDir,
				})
				if err != nil {
					t.Fatalf("Inspect failed: %v", err)
				}
				if colCnt.Load() != 1 {
					t.Fatalf("expected live agydb collector called 1 time, got %d", colCnt.Load())
				}
				if rep.State.ContextDiagnostics == nil || rep.State.ContextDiagnostics.ReconcileState != "authoritative" ||
					rep.State.ContextDiagnostics.Evidence == nil || rep.State.ContextDiagnostics.Evidence.Hints == nil ||
					rep.State.ContextDiagnostics.Evidence.Hints.AgyDBModelSwitched {
					t.Fatalf("unexpected live Inspect diagnostics: %+v", rep.State.ContextDiagnostics)
				}
				if rep.State.Context.Used != 491_234 || rep.State.Context.Limit != 512_000 {
					t.Fatalf("expected updated live DB 491234/512000, got %+v", rep.State.Context)
				}
			})
		}
	})

	// (c1)-(c3) Live Inspect three-source provenance isolation, v1 cursor migration, CostCandidate consistency,
	//           provisional 512k -> catalog 200k convergence, 50% Agy override, public JSON Schema allowlist, and disk v2 envelope.
	t.Run("c1_c3_live_inspect_provenance_isolation_cursor_migration_and_public_json_schema", func(t *testing.T) {
		for _, modeCase := range []string{"c1_db_only", "c2_old_model_tx_with_v1_cursor", "c3_same_model_tx"} {
			t.Run(modeCase, func(t *testing.T) {
				tmp := t.TempDir()
				cfgDir := filepath.Join(tmp, "cfg")
				cacheDir := filepath.Join(tmp, "cache")
				cliDir := filepath.Join(tmp, "agy-cli")
				wsDir := filepath.Join(tmp, "ws")
				for _, d := range []string{cfgDir, cacheDir, cliDir, wsDir} {
					_ = os.MkdirAll(d, 0o700)
				}
				convDir := filepath.Join(cliDir, "conversations")
				convID := "conv-" + modeCase
				dbPath := filepath.Join(convDir, convID+".db")
				seedSQLiteAgyDBBlobs(t, dbPath, [][]byte{
					makeAgyGenBlob("Gemini Neon (XHigh)", "gemini-4-neon", 479_601, 512_000),
				})

				fc := cache.NewFileCache(cacheDir)
				txPath := ""
				var cols []port.Collector
				cols = append(cols, agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)))
				if modeCase != "c1_db_only" {
					txPath = filepath.Join(tmp, "agy.jsonl")
					txModel := "gemini-4-neon"
					if modeCase == "c2_old_model_tx_with_v1_cursor" {
						txModel = "claude-sonnet-4-5"
					}
					txLine := fmt.Sprintf(`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T18:00:00Z","model":%q,"input_tokens":5762,"cache_read_tokens":244521,"output_tokens":908}`+"\n", txModel)
					if err := os.WriteFile(txPath, []byte(txLine), 0o600); err != nil {
						t.Fatal(err)
					}
					trCol := transcript.NewCollector(fc, transcript.WithNowFn(nowFn))
					if modeCase == "c2_old_model_tx_with_v1_cursor" {
						// Pre-seed a v1 disk cursor (telemetryFieldsVersion=1, lacking latestContextModel) to verify auto-migration!
						seedSt := &hud.CanonicalState{HostID: "agy", Model: hud.ModelInfo{ID: txModel}, Workspace: hud.WorkspaceInfo{TranscriptPath: txPath, SessionID: convID}}
						_ = trCol.Collect(context.Background(), seedSt)
						rawCur, _, hit := fc.Read("transcript", txPath)
						if !hit {
							t.Fatal("failed to seed initial transcript cursor")
						}
						var curMap map[string]any
						if err := json.Unmarshal(rawCur, &curMap); err != nil {
							t.Fatal(err)
						}
						curMap["telemetryFieldsVersion"] = 1
						delete(curMap, "latestContextModel")
						v1CurBytes, _ := json.Marshal(curMap)
						if err := fc.WriteAtomic("transcript", txPath, v1CurBytes); err != nil {
							t.Fatal(err)
						}
					}
					cols = append(cols, trCol)
				}

				cfgStore := jsonc.NewStore(cfgDir)
				snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
				resolverFn := func(_ map[string]string) (string, bool) { return convDir, true }

				renderSvc := app.NewRenderService(
					map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
					cfgStore, cols, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
				)
				renderSvc.SetSessionSnapshotStore(snapStore)
				renderSvc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
				renderSvc.SetAgyConvRootResolver(resolverFn)
				renderSvc.SetNowFn(nowFn)

				payloadMap := map[string]any{
					"conversation_id": convID,
					"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
					"context_window":  map[string]any{"context_window_size": 512_000, "used_percentage": 93.8},
				}
				if txPath != "" {
					payloadMap["transcript_path"] = txPath
				}
				raw, _ := json.Marshal(payloadMap)
				if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
					HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: wsDir,
				}); err != nil {
					t.Fatal(err)
				}

				// Verify disk snapshot persists evidenceProvenanceVersion=2 in envelope.
				ents, _ := os.ReadDir(filepath.Join(cacheDir, "sessions"))
				foundV2 := false
				for _, ent := range ents {
					if strings.HasSuffix(ent.Name(), ".json") {
						b, _ := os.ReadFile(filepath.Join(cacheDir, "sessions", ent.Name()))
						if strings.Contains(string(b), `"evidenceProvenanceVersion":2`) {
							foundV2 = true
						}
					}
				}
				if !foundV2 {
					t.Fatalf("%s: persisted snapshot envelope missing evidenceProvenanceVersion=2", modeCase)
				}
				if modeCase == "c2_old_model_tx_with_v1_cursor" {
					// Verify v1 cursor was migrated to telemetryFieldsVersion=2 with latestContextModel populated!
					rawCur, _, hit := fc.Read("transcript", txPath)
					if !hit || !strings.Contains(string(rawCur), `"telemetryFieldsVersion":2`) || !strings.Contains(string(rawCur), `"latestContextModel":"claude-sonnet-4-5"`) {
						t.Fatalf("v1 cursor did not auto-migrate to v2 with latestContextModel: hit=%v raw=%s", hit, string(rawCur))
					}
				}

				// Switch live DB to claude-opus-4-6!
				seedSQLiteAgyDBBlobs(t, dbPath, [][]byte{
					makeAgyGenBlob("Claude Opus 4.6", "claude-opus-4-6", 180_000, 200_000),
				})

				// Verify live Inspect across: (1) pricing override, (2) Agy 50% override + catalog 200k over provisional 512k, (3) physical mode + CatalogRawLimit 2nd reconcile.
				cat200k := &stubCatalogStore{
					ok: true,
					cat: domainpricing.Catalog{
						SchemaVersion: 1,
						Source:        "catalog",
						Models:        map[string]domainpricing.ModelPrice{"gemini-4-neon-xhigh": {ContextWindow: 200_000}},
					},
				}
				costResolver := app.NewCostResolver(cat200k, nil, nil)

				// Direct EvaluateTelemetryReadOnly check: CostCandidate must NOT be polluted by rejected transcript numerator!
				snapNow, ok := snapStore.LoadLatest("agy", convID)
				if !ok {
					t.Fatal("missing snapshot")
				}
				evalSt := snapNow.State
				evalSt.Context = hud.MetricRatio{
					Used:                  250_283,
					HasHostUsed:           false,
					UsedUnknown:           false,
					UsedSource:            "transcript",
					TranscriptModelFamily: "gemini-4-neon",
					Limit:                 512_000,
					HasLimit:              true,
					LimitSource:           "provisional",
					HostUsedPct:           93.8,
					HasHostUsedPct:        true,
					UsedPct:               48.9,
					HasPct:                true,
					PctSource:             "derived",
				}
				evalSt.AgyDB = &hud.AgyDBTelemetry{
					Available:               true,
					UsableGenCount:          1,
					CtxUsed:                 180_000,
					CtxMax:                  200_000,
					LastModelName:           "Claude Opus 4.6",
					LastModelFamily:         "claude-opus-4-6",
					LastResponseModelFamily: "claude-opus-4-6",
				}
				evalProf, _ := config.PresetProfile("full")
				evalRes := app.EvaluateTelemetryReadOnly(&evalSt, evalProf, app.TelemetryReadOnlyDeps{
					CostResolver:      costResolver,
					AgyLocalDbEnabled: true,
				}, now)
				if evalRes.CostCandidate.ContextLimit != 200_000 || evalRes.CostCandidate.ResolvedContextPct != 93.8 || evalSt.ContextDiagnostics.PhysicalLimit != 200_000 {
					t.Fatalf("EvaluateTelemetryReadOnly CostCandidate polluted by rejected transcript: cand=%+v diag=%+v", evalRes.CostCandidate, evalSt.ContextDiagnostics)
				}

				runInspect := func(prof config.Profile, env map[string]string, withCatalog bool) port.InspectReport {
					var cCnt, sCnt atomic.Int32
					spy := &spyAgyDBCollector{
						inner:       agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
						collectCnt:  &cCnt,
						sigProbeCnt: &sCnt,
					}
					svc := app.NewInspectService(snapStore, []port.Collector{spy}, nil, nil)
					svc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
					svc.SetConfigStore(staticConfigStore{profile: prof})
					svc.SetAgyConvRootResolver(resolverFn)
					if withCatalog {
						svc.SetCostResolver(costResolver)
					}
					svc.SetNowFn(nowFn)
					rep, err := svc.Inspect(context.Background(), port.InspectRequest{
						HostID: "agy", SessionID: convID, CWD: wsDir, Env: env,
					})
					if err != nil {
						t.Fatal(err)
					}
					if cCnt.Load() != 1 {
						t.Fatalf("expected 1 live agydb call, got %d", cCnt.Load())
					}
					evMap := assertNoForbiddenEvidenceJSONKeys(t, rep)
					if _, hasHost := evMap["hasHostUsed"]; hasHost {
						t.Fatalf("non-host render must not expose hasHostUsed=true in public JSON: %v", evMap)
					}
					if _, hasHostUsed := evMap["hostUsed"]; hasHostUsed {
						t.Fatalf("non-host render must omit hostUsed in public JSON: %v", evMap)
					}
					return rep
				}

				// 1. Pricing override (300k) -> stdin_pct_only, Used==0, ObservedUsed==0.
				ovWin := int64(300_000)
				profOv, _ := config.PresetProfile("full")
				profOv.Pricing.Overrides = map[string]config.PricingOverrideSpec{"gemini-4-neon-xhigh": {ContextWindow: &ovWin}}
				repOv := runInspect(profOv, nil, true)
				if repOv.State.ContextDiagnostics.ReconcileState != "stdin_pct_only" || repOv.State.Context.Used != 0 || repOv.State.ContextDiagnostics.ObservedUsed != 0 {
					t.Fatalf("%s pricing override leaked stale numerator: ctx=%+v diag=%+v", modeCase, repOv.State.Context, repOv.State.ContextDiagnostics)
				}

				// 2. Provisional 512k + Catalog 200k + 50% Agy override -> converges PhysicalLimit=200000, EffectiveLimit=100000, stdin_pct_only, Used==0!
				snapMut, _ := snapStore.LoadLatest("agy", convID)
				snapMut.State.ContextDiagnostics.Evidence.CatalogRawLimit = 200_000
				snapMut.State.ContextDiagnostics.Evidence.Hints.AgyOverrideRaw = "50%"
				snapMut.AgyConvRoot = convDir
				_ = snapStore.SaveIfChanged(snapMut, now.Add(15*time.Second))

				profAuto, _ := config.PresetProfile("full")
				repPctOv := runInspect(profAuto, nil, true)
				if repPctOv.State.ContextDiagnostics.PhysicalLimit != 200_000 ||
					repPctOv.State.ContextDiagnostics.PhysicalLimitSource != "catalog" ||
					repPctOv.State.ContextDiagnostics.EffectiveLimit != 100_000 ||
					repPctOv.State.ContextDiagnostics.ReconcileState != "stdin_pct_only" ||
					repPctOv.State.Context.Used != 0 || repPctOv.State.ContextDiagnostics.ObservedUsed != 0 {
					t.Fatalf("%s catalog convergence + 50%% Agy override failed: ctx=%+v diag=%+v", modeCase, repPctOv.State.Context, repPctOv.State.ContextDiagnostics)
				}

				// 3. Physical mode (with CatalogRawLimit=200k and different live catalog=0 triggering 2nd reconcile) -> degraded, Used==0, ObservedUsed==0.
				profPhys, _ := config.PresetProfile("full")
				profPhys.Context.BudgetMode = "physical"
				repPhys := runInspect(profPhys, nil, false)
				if repPhys.State.ContextDiagnostics.ReconcileState != "degraded" || repPhys.State.Context.Used != 0 || repPhys.State.ContextDiagnostics.ObservedUsed != 0 {
					t.Fatalf("%s physical mode leaked stale numerator: ctx=%+v diag=%+v", modeCase, repPhys.State.Context, repPhys.State.ContextDiagnostics)
				}
			})
		}

		// Measured 0 token public JSON check: hasHostUsed=true coexists with omitted 0 hostUsed!
		t.Run("measured_zero_token_public_json_schema", func(t *testing.T) {
			tmp := t.TempDir()
			snapStore := cache.NewSessionSnapshotStoreWithClock(filepath.Join(tmp, "cache"), nowFn)
			prof, _ := config.PresetProfile("full")
			renderSvc := app.NewRenderService(
				map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
				staticConfigStore{profile: prof}, nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
			)
			renderSvc.SetSessionSnapshotStore(snapStore)
			renderSvc.SetNowFn(nowFn)
			raw, _ := json.Marshal(map[string]any{
				"conversation_id": "conv-zero",
				"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
				"context_window":  map[string]any{"context_window_size": 1_048_576, "used_tokens": 0, "used_percentage": 0.0},
			})
			if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
				HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: tmp,
			}); err != nil {
				t.Fatal(err)
			}
			inspectSvc := app.NewInspectService(snapStore, nil, nil, nil)
			inspectSvc.SetConfigStore(staticConfigStore{profile: prof})
			inspectSvc.SetNowFn(nowFn)
			rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "conv-zero", CWD: tmp})
			if err != nil {
				t.Fatal(err)
			}
			evMap := assertNoForbiddenEvidenceJSONKeys(t, rep)
			if v, ok := evMap["hasHostUsed"].(bool); !ok || !v {
				t.Fatalf("measured 0 token must preserve hasHostUsed=true: %v", evMap)
			}
			if _, exists := evMap["hostUsed"]; exists {
				t.Fatalf("measured 0 token must omit 0-value hostUsed (omitempty): %v", evMap)
			}
		})
	})

	// (c4) Legacy unverified snapshot upgrade (valid PrivacyPolicy + AgyConvRootDigest, no evidenceProvenanceVersion).
	t.Run("c4_legacy_unverified_snapshot_fail_closed_on_switch_compatible_without_switch", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		cliDir := filepath.Join(tmp, "agy-cli")
		wsDir := filepath.Join(tmp, "ws")
		for _, d := range []string{cfgDir, cacheDir, cliDir, wsDir} {
			_ = os.MkdirAll(d, 0o700)
		}
		convDir := filepath.Join(cliDir, "conversations")
		convID := "conv-legacy-c4"
		dbPath := filepath.Join(convDir, convID+".db")
		seedSQLiteAgyDBBlobs(t, dbPath, [][]byte{
			makeAgyGenBlob("Claude Opus 4.6", "claude-opus-4-6", 180_000, 200_000),
		})

		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		bFalse := false
		legacySnap := port.SessionSnapshot{
			HostID: "agy", SessionID: convID, CWD: wsDir, AgyConvRoot: convDir,
			PrivacyPolicy: &port.SnapshotPrivacyPolicy{
				Version:                 1,
				AgyLocalDbDenied:        &bFalse,
				ExplicitConfigUsed:      &bFalse,
				WorkspaceConfigMayApply: &bFalse,
			},
			State: hud.CanonicalState{
				HostID:    "agy",
				Model:     hud.ModelInfo{ID: "gemini-4-neon-xhigh", DisplayName: "Gemini Neon (XHigh)"},
				Workspace: hud.WorkspaceInfo{ConversationID: convID, SessionID: convID, CWD: wsDir},
				ContextDiagnostics: &hud.ContextDiagnostics{
					BudgetMode: "autoCompact",
					Evidence: &hud.ContextSourceEvidence{
						SchemaVersion:     1,
						ProvenanceVersion: 0, // legacy pre-upgrade snapshot!
						ModelID:           "gemini-4-neon-xhigh",
						HostUsed:          250_283,
						HasHostUsed:       true,
						HostLimit:         512_000,
						HostLimitSource:   "provisional",
						HostUsedPct:       93.8,
						HasHostUsedPct:    true,
						CatalogRawLimit:   200_000,
						ObservedUsed:      479_601,
						Hints: &hud.SanitizedHostBudgetHints{
							AgyOverrideRaw: "50%",
							AgyDBAvailable: true,
						},
					},
				},
			},
		}
		if err := snapStore.SaveIfChanged(legacySnap, now); err != nil {
			t.Fatal(err)
		}

		fc := cache.NewFileCache(cacheDir)
		var cCnt, sCnt atomic.Int32
		spy := &spyAgyDBCollector{
			inner:       agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
			collectCnt:  &cCnt,
			sigProbeCnt: &sCnt,
		}
		inspectSvc := app.NewInspectService(snapStore, []port.Collector{spy}, nil, nil)
		inspectSvc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
		inspectSvc.SetConfigStore(jsonc.NewStore(cfgDir))
		inspectSvc.SetAgyConvRootResolver(func(_ map[string]string) (string, bool) { return convDir, true })
		inspectSvc.SetNowFn(nowFn)

		rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: convID, CWD: wsDir})
		if err != nil {
			t.Fatal(err)
		}
		if cCnt.Load() != 1 {
			t.Fatalf("legacy snapshot with valid PrivacyPolicy must run live agydb once, got %d", cCnt.Load())
		}
		if rep.State.ContextDiagnostics.PhysicalLimit != 200_000 ||
			rep.State.ContextDiagnostics.PhysicalLimitSource != "catalog" ||
			rep.State.ContextDiagnostics.EffectiveLimit != 100_000 ||
			rep.State.Context.Used != 0 || rep.State.ContextDiagnostics.ObservedUsed != 0 {
			t.Fatalf("legacy unverified snapshot failed to fail-closed on DB switch: ctx=%+v diag=%+v", rep.State.Context, rep.State.ContextDiagnostics)
		}

		// Without DB switch (offline, no live DB): legacy positive numerator remains compatible in physical mode.
		profPhys, _ := config.PresetProfile("full")
		profPhys.Context.BudgetMode = "physical"
		inspectNoSwitch := app.NewInspectService(snapStore, nil, nil, nil)
		inspectNoSwitch.SetConfigStore(staticConfigStore{profile: profPhys})
		inspectNoSwitch.SetNowFn(nowFn)
		repNoSw, err := inspectNoSwitch.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: convID, CWD: wsDir})
		if err != nil {
			t.Fatal(err)
		}
		if repNoSw.State.Context.Used != 250_283 {
			t.Fatalf("legacy unverified snapshot without DB switch should keep Used=250283, got %+v", repNoSw.State.Context)
		}
	})

	// (c5) Real SWRCoordinator consecutive render full-context isolation (4 groups).
	t.Run("c5_swr_coordinator_consecutive_render_full_context_isolation", func(t *testing.T) {
		newSWREnv := func(t *testing.T, txContent string) (
			svc *app.RenderService,
			snapStore *cache.SessionSnapshotStore,
			txPath string,
			advance func(time.Duration),
			calls *atomic.Int32,
			getHits func() (fresh, stale int),
		) {
			t.Helper()
			tmp := t.TempDir()
			cacheDir := filepath.Join(tmp, "cache")
			txPath = filepath.Join(tmp, "agy.jsonl")
			if err := os.WriteFile(txPath, []byte(txContent), 0o600); err != nil {
				t.Fatal(err)
			}
			var clkMu sync.Mutex
			clk := now
			clkFn := func() time.Time {
				clkMu.Lock()
				defer clkMu.Unlock()
				return clk
			}
			advance = func(d time.Duration) {
				clkMu.Lock()
				clk = clk.Add(d)
				clkMu.Unlock()
			}
			fc := cache.NewFileCache(cacheDir)
			calls = new(atomic.Int32)
			trCol := &swrCountingTranscriptCollector{
				inner: transcript.NewCollector(fc, transcript.WithNowFn(clkFn)),
				calls: calls,
			}
			swr := app.NewSWRCoordinator([]port.Collector{trCol}, clkFn)
			t.Cleanup(func() { _ = swr.Close(context.Background()) })

			var hitMu sync.Mutex
			freshHits := map[string]int{}
			staleHits := map[string]int{}
			app.SetSWRHitObserverForTest(swr,
				func(dom string) {
					hitMu.Lock()
					freshHits[dom]++
					hitMu.Unlock()
				},
				func(dom string) {
					hitMu.Lock()
					staleHits[dom]++
					hitMu.Unlock()
				},
			)
			getHits = func() (int, int) {
				hitMu.Lock()
				defer hitMu.Unlock()
				return freshHits["transcript"], staleHits["transcript"]
			}

			snapStore = cache.NewSessionSnapshotStoreWithClock(cacheDir, clkFn)
			prof, _ := config.PresetProfile("full")
			prof.Context.BudgetMode = "physical"
			prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context", "tokens"}}}
			off := false
			prof.Behavior.AgyLocalDb = &off

			svc = app.NewRenderService(
				map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
				staticConfigStore{profile: prof},
				[]port.Collector{trCol},
				nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
			)
			svc.SetSWRCoordinator(swr)
			svc.SetSessionSnapshotStore(snapStore)
			svc.SetNowFn(clkFn)
			return svc, snapStore, txPath, advance, calls, getHits
		}

		// Group 1: Model A (pct=93.8, limit=512000, tx=250283) -> Model B (missing pct, limit, used, no DB).
		t.Run("1_model_a_to_model_b_no_context_leak", func(t *testing.T) {
			tx := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T18:00:00Z","model":"gemini-4-neon","input_tokens":5762,"cache_read_tokens":244521,"output_tokens":908}` + "\n"
			svc, snapStore, txPath, advance, calls, getHits := newSWREnv(t, tx)

			r1, _ := json.Marshal(map[string]any{
				"conversation_id": "swr-g1",
				"transcript_path": txPath,
				"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
				"context_window":  map[string]any{"context_window_size": 512_000, "used_percentage": 93.8},
			})
			if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: r1, WidthOverride: 140, CWD: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			advance(200 * time.Millisecond)

			r2, _ := json.Marshal(map[string]any{
				"conversation_id": "swr-g1",
				"transcript_path": txPath,
				"model":           map[string]any{"id": "claude-opus-4-6", "display_name": "Claude Opus 4.6"},
			})
			if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: r2, WidthOverride: 140, CWD: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			fh, sh := getHits()
			if calls.Load() != 1 || fh != 1 || sh != 0 {
				t.Fatalf("SWR hit assertion failed: calls=%d fresh=%d stale=%d, want 1/1/0", calls.Load(), fh, sh)
			}
			snap, ok := snapStore.LoadLatest("agy", "swr-g1")
			if !ok {
				t.Fatal("missing snapshot")
			}
			if snap.State.Context.Used != 0 || snap.State.Context.HasPct || snap.State.Context.Limit == 512_000 ||
				snap.State.ContextDiagnostics.ObservedUsed != 0 {
				t.Fatalf("Model A context leaked into Model B via SWR: ctx=%+v diag=%+v", snap.State.Context, snap.State.ContextDiagnostics)
			}
		})

		// Group 2: Explicit stdin 120000 -> missing stdin numerator (no transcript ctxUsed).
		t.Run("2_explicit_stdin_to_missing_stdin_no_leak", func(t *testing.T) {
			tx := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T18:00:00Z","model":"gemini-4-neon","input_tokens":0,"output_tokens":50}` + "\n"
			svc, snapStore, txPath, advance, calls, getHits := newSWREnv(t, tx)

			r1, _ := json.Marshal(map[string]any{
				"conversation_id": "swr-g2",
				"transcript_path": txPath,
				"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
				"context_window":  map[string]any{"context_window_size": 1_048_576, "used_tokens": 120_000},
			})
			if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: r1, WidthOverride: 140, CWD: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			advance(200 * time.Millisecond)

			r2, _ := json.Marshal(map[string]any{
				"conversation_id": "swr-g2",
				"transcript_path": txPath,
				"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
				"context_window":  map[string]any{"context_window_size": 1_048_576},
			})
			if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: r2, WidthOverride: 140, CWD: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			fh, sh := getHits()
			if calls.Load() != 1 || fh != 1 || sh != 0 {
				t.Fatalf("SWR hit assertion failed: calls=%d fresh=%d stale=%d, want 1/1/0", calls.Load(), fh, sh)
			}
			snap, _ := snapStore.LoadLatest("agy", "swr-g2")
			if snap.State.Context.Used != 0 || snap.State.ContextDiagnostics.ObservedUsed != 0 {
				t.Fatalf("previous explicit stdin 120000 leaked via SWR: ctx=%+v diag=%+v", snap.State.Context, snap.State.ContextDiagnostics)
			}
		})

		// Group 3: Current explicit host zero (used_tokens=0 and used_percentage=0) vs cached transcript 250283.
		t.Run("3_explicit_host_zero_blocks_cached_transcript", func(t *testing.T) {
			for _, zeroKind := range []string{"used_tokens_zero", "used_pct_zero"} {
				t.Run(zeroKind, func(t *testing.T) {
					tx := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T18:00:00Z","model":"gemini-4-neon","input_tokens":5762,"cache_read_tokens":244521,"output_tokens":908}` + "\n"
					svc, snapStore, txPath, advance, calls, getHits := newSWREnv(t, tx)

					r1, _ := json.Marshal(map[string]any{
						"conversation_id": "swr-g3-" + zeroKind,
						"transcript_path": txPath,
						"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
						"context_window":  map[string]any{"context_window_size": 1_048_576, "used_percentage": 45.0},
					})
					if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: r1, WidthOverride: 140, CWD: t.TempDir()}); err != nil {
						t.Fatal(err)
					}
					advance(200 * time.Millisecond)

					cw2 := map[string]any{"context_window_size": 1_048_576}
					if zeroKind == "used_tokens_zero" {
						cw2["used_tokens"] = 0
					} else {
						cw2["used_percentage"] = 0.0
					}
					r2, _ := json.Marshal(map[string]any{
						"conversation_id": "swr-g3-" + zeroKind,
						"transcript_path": txPath,
						"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
						"context_window":  cw2,
					})
					if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: r2, WidthOverride: 140, CWD: t.TempDir()}); err != nil {
						t.Fatal(err)
					}
					fh, sh := getHits()
					if calls.Load() != 1 || fh != 1 || sh != 0 {
						t.Fatalf("SWR hit assertion failed: calls=%d fresh=%d stale=%d, want 1/1/0", calls.Load(), fh, sh)
					}
					snap, _ := snapStore.LoadLatest("agy", "swr-g3-"+zeroKind)
					if snap.State.Context.Used != 0 || snap.State.ContextDiagnostics.ObservedUsed != 0 {
						t.Fatalf("%s: cached transcript 250283 leaked past explicit host zero: ctx=%+v diag=%+v", zeroKind, snap.State.Context, snap.State.ContextDiagnostics)
					}
				})
			}
		})

		// Group 4: Current explicit non-zero stdin 120000 beats cached transcript 250283 and keeps Evidence.HasHostUsed=true.
		t.Run("4_explicit_nonzero_stdin_beats_cached_transcript", func(t *testing.T) {
			tx := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T18:00:00Z","model":"gemini-4-neon","input_tokens":5762,"cache_read_tokens":244521,"output_tokens":908}` + "\n"
			svc, snapStore, txPath, advance, calls, getHits := newSWREnv(t, tx)

			r1, _ := json.Marshal(map[string]any{
				"conversation_id": "swr-g4",
				"transcript_path": txPath,
				"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
				"context_window":  map[string]any{"context_window_size": 1_048_576, "used_percentage": 45.0},
			})
			if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: r1, WidthOverride: 140, CWD: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			advance(200 * time.Millisecond)

			r2, _ := json.Marshal(map[string]any{
				"conversation_id": "swr-g4",
				"transcript_path": txPath,
				"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
				"context_window":  map[string]any{"context_window_size": 1_048_576, "used_tokens": 120_000},
			})
			if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: r2, WidthOverride: 140, CWD: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			fh, sh := getHits()
			if calls.Load() != 1 || fh != 1 || sh != 0 {
				t.Fatalf("SWR hit assertion failed: calls=%d fresh=%d stale=%d, want 1/1/0", calls.Load(), fh, sh)
			}
			snap, _ := snapStore.LoadLatest("agy", "swr-g4")
			if snap.State.Context.Used != 120_000 || snap.State.ContextDiagnostics == nil || snap.State.ContextDiagnostics.Evidence == nil || !snap.State.ContextDiagnostics.Evidence.HasHostUsed {
				t.Fatalf("explicit stdin 120000 must win with HasHostUsed=true: ctx=%+v diag=%+v", snap.State.Context, snap.State.ContextDiagnostics)
			}
		})
	})

	// (c5b) No-DB model switch followed by modelless planner response: LatestContextModel cleared to "" & rejected.
	t.Run("c5b_modelless_planner_response_rejected_after_model_switch", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		txPath := filepath.Join(tmp, "agy-modelless.jsonl")
		lines := "" +
			`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T18:00:00Z","model":"claude-opus-4-6","input_tokens":100000,"output_tokens":500}` + "\n" +
			`{"step_index":2,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T18:01:00Z","input_tokens":250283,"output_tokens":500}` + "\n"
		if err := os.WriteFile(txPath, []byte(lines), 0o600); err != nil {
			t.Fatal(err)
		}
		fc := cache.NewFileCache(cacheDir)
		trCol := transcript.NewCollector(fc, transcript.WithNowFn(nowFn))

		// Direct applyToState must reject unattributed numerator even if active model matches Turn 1 or new model.
		stDirect := &hud.CanonicalState{
			HostID:    "agy",
			Model:     hud.ModelInfo{ID: "claude-opus-4-6"},
			Workspace: hud.WorkspaceInfo{TranscriptPath: txPath, SessionID: "c5b"},
			Context:   hud.MetricRatio{UsedUnknown: true, Limit: 1_048_576, HasLimit: true, LimitSource: "host"},
		}
		if err := trCol.Collect(context.Background(), stDirect); err != nil {
			t.Fatal(err)
		}
		if stDirect.Context.Used != 0 || stDirect.TranscriptContextModel != "" {
			t.Fatalf("direct applyToState must clear LatestContextModel & reject modelless response: ctx=%+v txModel=%q", stDirect.Context, stDirect.TranscriptContextModel)
		}
		cur, ok := trCol.LoadCachedCursor(txPath)
		if !ok || cur.LatestContextModel != "" {
			t.Fatalf("expected cached cursor LatestContextModel==\"\", got ok=%v model=%q", ok, cur.LatestContextModel)
		}

		// RenderService mergeCollectorResult must also reject.
		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		prof, _ := config.PresetProfile("zen")
		prof.Context.BudgetMode = "physical"
		prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
		off := false
		prof.Behavior.AgyLocalDb = &off
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			staticConfigStore{profile: prof}, []port.Collector{trCol}, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svc.SetSessionSnapshotStore(snapStore)
		svc.SetNowFn(nowFn)
		raw, _ := json.Marshal(map[string]any{
			"conversation_id": "c5b",
			"transcript_path": txPath,
			"model":           map[string]any{"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)"},
			"context_window":  map[string]any{"context_window_size": 1_048_576, "used_percentage": 45.0},
		})
		if _, err := svc.Render(context.Background(), port.RenderRequest{HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: tmp}); err != nil {
			t.Fatal(err)
		}
		snap, _ := snapStore.LoadLatest("agy", "c5b")
		if snap.State.Context.Used != 0 || snap.State.ContextDiagnostics.ObservedUsed != 0 {
			t.Fatalf("RenderService leaked modelless planner response: ctx=%+v diag=%+v", snap.State.Context, snap.State.ContextDiagnostics)
		}
	})

	// (c5c)-(c5d) Missing active machine ID: v4 transcript 250283 persisted -> live v4 Inspect control (Used==250283) ->
	//             switch ONLY live DB to v5 (same display name, dbUsed=0 and dbUsed=100000 + different catalog 2nd reconcile).
	t.Run("c5c_c5d_missing_active_id_v4_transcript_vs_v5_live_db_transition", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		cliDir := filepath.Join(tmp, "agy-cli")
		wsDir := filepath.Join(tmp, "ws")
		for _, d := range []string{cfgDir, cacheDir, cliDir, wsDir} {
			_ = os.MkdirAll(d, 0o700)
		}
		convDir := filepath.Join(cliDir, "conversations")
		convID := "conv-c5cd"
		dbPath := filepath.Join(convDir, convID+".db")
		seedSQLiteAgyDBBlobs(t, dbPath, [][]byte{
			makeAgyGenBlob("Gemini Neon (XHigh)", "gemini-4-neon", 479_601, 512_000),
		})

		txPath := filepath.Join(tmp, "agy-v4.jsonl")
		txLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-29T18:00:00Z","model":"gemini-4-neon","input_tokens":5762,"cache_read_tokens":244521,"output_tokens":908}` + "\n"
		if err := os.WriteFile(txPath, []byte(txLine), 0o600); err != nil {
			t.Fatal(err)
		}

		cfgStore := jsonc.NewStore(cfgDir)
		fc := cache.NewFileCache(cacheDir)
		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		resolverFn := func(_ map[string]string) (string, bool) { return convDir, true }

		// Catalog gives 200k for Gemini Neon during Render -> Evidence.CatalogRawLimit = 200_000.
		catRender := &stubCatalogStore{
			ok: true,
			cat: domainpricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models:        map[string]domainpricing.ModelPrice{"Gemini Neon (XHigh)": {ContextWindow: 200_000}},
			},
		}
		renderResolver := app.NewCostResolver(catRender, nil, nil)

		renderSvc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			cfgStore,
			[]port.Collector{
				agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
				transcript.NewCollector(fc, transcript.WithNowFn(nowFn)),
			},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		renderSvc.SetSessionSnapshotStore(snapStore)
		renderSvc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
		renderSvc.SetAgyConvRootResolver(resolverFn)
		renderSvc.SetCostResolver(renderResolver)
		renderSvc.SetNowFn(nowFn)

		raw, _ := json.Marshal(map[string]any{
			"conversation_id": convID,
			"transcript_path": txPath,
			"model":           map[string]any{"id": "", "display_name": "Gemini Neon (XHigh)"},
			"context_window":  map[string]any{"context_window_size": 512_000, "used_percentage": 93.8},
		})
		if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
			HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: wsDir,
		}); err != nil {
			t.Fatal(err)
		}

		// Confirm disk envelope persisted evidenceTranscriptModelFamily="gemini-4-neon" & restored on new reader.
		freshSnapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		restored, ok := freshSnapStore.LoadLatest("agy", convID)
		if !ok || restored.State.ContextDiagnostics == nil || restored.State.ContextDiagnostics.Evidence == nil ||
			restored.State.ContextDiagnostics.Evidence.TranscriptUsed != 250_283 ||
			restored.State.ContextDiagnostics.Evidence.TranscriptModelFamily != "gemini-4-neon" {
			t.Fatalf("new reader failed to restore TranscriptUsed/TranscriptModelFamily: %+v", restored.State.ContextDiagnostics)
		}

		// Different live catalog (900k != 200k) forces 2nd CatalogRawLimit drift reconciliation!
		catLiveDiff := &stubCatalogStore{
			ok: true,
			cat: domainpricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models:        map[string]domainpricing.ModelPrice{"Gemini Neon (XHigh)": {ContextWindow: 900_000}},
			},
		}
		liveResolver := app.NewCostResolver(catLiveDiff, nil, nil)

		runLive := func(dbResp string, dbUsed int64) port.InspectReport {
			seedSQLiteAgyDBBlobs(t, dbPath, [][]byte{
				makeAgyGenBlob("Gemini Neon (XHigh)", dbResp, dbUsed, 512_000),
			})
			var cCnt, sCnt atomic.Int32
			spy := &spyAgyDBCollector{
				inner:       agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
				collectCnt:  &cCnt,
				sigProbeCnt: &sCnt,
			}
			svc := app.NewInspectService(freshSnapStore, []port.Collector{spy}, nil, nil)
			svc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
			svc.SetConfigStore(cfgStore)
			svc.SetAgyConvRootResolver(resolverFn)
			svc.SetCostResolver(liveResolver)
			svc.SetNowFn(nowFn)
			rep, err := svc.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: convID, CWD: wsDir})
			if err != nil {
				t.Fatal(err)
			}
			if cCnt.Load() != 1 {
				t.Fatalf("expected 1 live agydb call, got %d", cCnt.Load())
			}
			return rep
		}

		// Positive control: matching v4 live DB with dbUsed==0 -> consumes restored compatible transcript Used==250283!
		repV4 := runLive("gemini-4-neon", 0)
		if repV4.State.Context.Used != 250_283 || repV4.State.ContextDiagnostics.ReconcileState != "authoritative" {
			t.Fatalf("v4 positive control expected Used=250283 authoritative, got ctx=%+v diag=%+v", repV4.State.Context, repV4.State.ContextDiagnostics)
		}

		// Switch ONLY live DB to v5 with dbUsed==0 ->普通 agyDBSwitched==false, yet TranscriptConflictsWithAgyDB rejects 250283!
		repV5Zero := runLive("gemini-5-neon", 0)
		if repV5Zero.State.ContextDiagnostics.Evidence.Hints.AgyDBModelSwitched {
			t.Fatalf("v5 display match should have AgyDBModelSwitched=false, got true")
		}
		if repV5Zero.State.Context.Used != 0 || repV5Zero.State.ContextDiagnostics.ObservedUsed != 0 ||
			repV5Zero.State.ContextDiagnostics.ReconcileState == "authoritative" ||
			repV5Zero.State.ContextDiagnostics.PhysicalLimit != 200_000 {
			t.Fatalf("v5 dbUsed=0 must reject v4 transcript 250283 and converge physical limit to 200k: ctx=%+v diag=%+v",
				repV5Zero.State.Context, repV5Zero.State.ContextDiagnostics)
		}

		// Switch ONLY live DB to v5 with dbUsed==100000 -> rejects 250283, emits DB's 100000, AND allows provisional 512k -> catalog 200k convergence!
		repV5Val := runLive("gemini-5-neon", 100_000)
		if repV5Val.State.Context.Used != 100_000 || repV5Val.State.ContextDiagnostics.PhysicalLimit != 200_000 ||
			repV5Val.State.ContextDiagnostics.PhysicalLimitSource != "catalog" {
			t.Fatalf("v5 dbUsed=100000 expected Used=100000 & PhysicalLimit=200000(catalog), got ctx=%+v diag=%+v",
				repV5Val.State.Context, repV5Val.State.ContextDiagnostics)
		}
	})

	// (d) Same display name different version ID & @v conflict both degrade to pure % (no /512k).
	t.Run("d_version_id_and_at_v_conflicts_degrade_to_pure_pct", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			activeID string
			disp     string
			dbResp   string
		}{
			{"v5_id_vs_v4_db", "gemini-5-neon-xhigh", "Gemini Neon (XHigh)", "gemini-4-neon"},
			{"at_v_conflict", "gemini-2.5-pro@v1.2", "Gemini 2.5 Pro", "gemini-2.5-pro@v2.0"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				tmp := t.TempDir()
				cacheDir := filepath.Join(tmp, "cache")
				cliDir := filepath.Join(tmp, "agy-cli")
				convID := "conv-d-" + tc.name
				seedSQLiteAgyDBBlobs(t, filepath.Join(cliDir, "conversations", convID+".db"), [][]byte{
					makeAgyGenBlob(tc.disp, tc.dbResp, 479_601, 512_000),
				})

				fc := cache.NewFileCache(cacheDir)
				prof, _ := config.PresetProfile("zen")
				prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
				svc := app.NewRenderService(
					map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
					staticConfigStore{profile: prof},
					[]port.Collector{agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))},
					nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
				)
				svc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
				svc.SetNowFn(nowFn)

				raw, _ := json.Marshal(map[string]any{
					"conversation_id": convID,
					"model":           map[string]any{"id": tc.activeID, "display_name": tc.disp},
					"context_window":  map[string]any{"context_window_size": 1_048_576, "used_percentage": 61.0},
				})
				out, err := svc.Render(context.Background(), port.RenderRequest{
					HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: tmp,
				})
				if err != nil {
					t.Fatal(err)
				}
				plain := stripTestANSI(string(out))
				if !strings.Contains(plain, "61%") || strings.Contains(plain, "/512k") || strings.Contains(plain, "479.6k") {
					t.Fatalf("%s: expected pure 61%% without /512k, got:\n%s", tc.name, plain)
				}
			})
		}
	})
}
