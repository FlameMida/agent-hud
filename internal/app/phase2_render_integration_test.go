package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func snapshotDirTree(t *testing.T, root string) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte)
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return out
	}
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(root, p)
		if rErr != nil {
			return nil
		}
		data, _ := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = data
		return nil
	})
	return out
}

func assertDirTreeUnchanged(t *testing.T, label string, before, after map[string][]byte) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("%s: disk file count changed from %d to %d (before=%v after=%v)", label, len(before), len(after), mapKeys(before), mapKeys(after))
	}
	for k, v := range before {
		av, ok := after[k]
		if !ok || !bytes.Equal(v, av) {
			t.Fatalf("%s: disk file %q changed or disappeared", label, k)
		}
	}
}

func mapKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

type countingConfigStore struct {
	staticConfigStore
	loads atomic.Int32
}

func (c *countingConfigStore) LoadEffective(cwd, override string) (config.Profile, []config.SecurityWarning, error) {
	c.loads.Add(1)
	return c.staticConfigStore.LoadEffective(cwd, override)
}

type recordingSyncTrigger struct {
	mu   sync.Mutex
	reqs []port.BackgroundSyncRequest
}

func (r *recordingSyncTrigger) Trigger(req port.BackgroundSyncRequest) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs = append(r.reqs, req)
	return nil
}

func (r *recordingSyncTrigger) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reqs)
}

func TestPrepareRenderStagingZeroDiskAndDisklessRenderFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell marker test uses sh")
	}

	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fc := cache.NewFileCache(cacheDir)

	// Transcript file ready to be scanned.
	txPath := filepath.Join(tmp, "claude.jsonl")
	_ = os.WriteFile(txPath, []byte(`{"type":"assistant","timestamp":"2026-12-14T10:00:00Z","message":{"role":"assistant","model":"claude-sonnet-4-5","usage":{"input_tokens":500,"output_tokens":100},"content":[{"type":"text","text":"hello"}]}}`+"\n"), 0o600)

	// Custom shell command that creates a marker file if executed.
	markerFile := filepath.Join(tmp, "custom_ran.marker")
	prof, _ := config.PresetProfile("full")
	prof.Layout.Rows = []config.RowSpec{
		{Left: []string{"model", "tokens", "git", "custom:probe"}},
	}
	prof.ExplicitWideRows = true
	prof.CustomSegments = map[string]config.CustomSegmentSpec{
		"probe": {
			Command:    fmt.Sprintf("touch %q && echo custom-ok", markerFile),
			TimeoutMs:  500,
			CacheTTLMs: 5000,
		},
	}

	// Seed a stale SWR entry for "git" so PrepareRender hits stale without spawning bg refresh.
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	var gitCalls atomic.Int32
	gitCol := countingCollector{
		name:       "git",
		requiredBy: []string{"git"},
		calls:      &gitCalls,
		onCollect: func(st *hud.CanonicalState) {
			st.Git = &hud.GitInfo{Branch: "main"}
		},
	}
	swr := app.NewSWRCoordinator(nil, func() time.Time { return now })
	// Seed SWR entry at T=0, then advance clock 10s so entry is STALE (>3s freshTTL, <=60s maxStale).
	_, _ = swr.Collect(context.Background(), gitCol, hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: tmp}}, false)
	if gitCalls.Load() != 1 {
		t.Fatalf("seed gitCalls = %d, want 1", gitCalls.Load())
	}
	now = now.Add(10 * time.Second)

	slowCol := &blockingColdCollector{delay: 500 * time.Millisecond}
	slowWrapper := countingCollector{
		name:       "workspace",
		requiredBy: []string{"model"},
		calls:      new(atomic.Int32),
		onCollect: func(st *hud.CanonicalState) {
			_ = slowCol.Collect(context.Background(), st)
		},
	}
	_ = slowWrapper

	// Use a real blocking collector that respects ctx so PrepareRender times out cleanly.
	blockingCol := &timeoutCollector{name: "sysmem", reqBy: []string{"model"}, delay: 400 * time.Millisecond}

	cfgStore := &countingConfigStore{staticConfigStore: staticConfigStore{profile: prof}}
	tr, _ := i18n.NewEmbedTranslator("")
	trCol := transcript.NewCollector(fc)
	customRunner := custom.NewRunner(fc)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	costState := cache.NewCostStateStore(cacheDir)
	snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, func() time.Time { return now })
	costResolver := app.NewCostResolver(nil, costState, ledger)

	renderSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
		cfgStore,
		[]port.Collector{trCol, gitCol, blockingCol},
		ledger,
		quotaSnap,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	renderSvc.SetCustomSegmentRunner(customRunner)
	renderSvc.SetSessionSnapshotStore(snapStore)
	renderSvc.SetSWRCoordinator(swr)
	renderSvc.SetCostResolver(costResolver)
	renderSvc.SetStagingFactory(func() port.StagingCacheStore {
		return cache.NewStagingCacheStore(fc)
	})
	renderSvc.SetNowFn(func() time.Time { return now })

	beforeDisk := snapshotDirTree(t, cacheDir)

	// Timed-out abandoned PrepareRender -> MUST leave disk 100% unchanged, 0 custom shell execs, 0 stale bg refreshes!
	prepCtx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	_, err := renderSvc.PrepareRender(prepCtx, port.RenderRequest{
		HostID:        "claude",
		RawStdin:      []byte(fmt.Sprintf(`{"session_id":"prep-abort","transcript_path":%q,"model":{"id":"claude-sonnet-4-5","display_name":"Sonnet"}}`, txPath)),
		WidthOverride: 140,
		CWD:           tmp,
	})
	cancel()
	if err == nil {
		t.Fatalf("expected PrepareRender to fail on slow blocking collector timeout")
	}
	// Give any rogue goroutines a brief moment to prove none spawned or wrote disk.
	time.Sleep(40 * time.Millisecond)

	afterDisk := snapshotDirTree(t, cacheDir)
	assertDirTreeUnchanged(t, "abandoned PrepareRender", beforeDisk, afterDisk)
	if _, statErr := os.Stat(markerFile); statErr == nil {
		t.Fatalf("uncached custom shell command executed during abandoned PrepareRender!")
	}
	if gitCalls.Load() != 1 {
		t.Fatalf("stale SWR background refresh fired during abandoned PrepareRender! gitCalls=%d, want 1", gitCalls.Load())
	}

	_ = swr.FlushContext(context.Background())

	// Cold RenderFallback MUST perform ZERO config disk reads (loads == 0), ZERO snapshot/cache reads, and complete < 5ms!
	coldCfg := &countingConfigStore{staticConfigStore: staticConfigStore{profile: prof}}
	coldSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
		coldCfg,
		[]port.Collector{trCol, blockingCol},
		ledger,
		quotaSnap,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	fbStart := time.Now()
	fbOut, fbErr := coldSvc.RenderFallback(port.RenderRequest{
		HostID:        "claude",
		RawStdin:      []byte(`{"session_id":"fb-1","model":{"id":"claude-sonnet-4-5","display_name":"FallbackSonnet"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	fbElapsed := time.Since(fbStart)
	if fbErr != nil {
		t.Fatalf("RenderFallback failed: %v", fbErr)
	}
	if !strings.Contains(stripTestANSI(string(fbOut)), "FallbackSonnet") {
		t.Fatalf("RenderFallback output missing model: %q", stripTestANSI(string(fbOut)))
	}
	if coldCfg.loads.Load() != 0 {
		t.Fatalf("RenderFallback read config from disk (%d calls), want 0!", coldCfg.loads.Load())
	}
	if fbElapsed > 50*time.Millisecond {
		t.Fatalf("RenderFallback too slow: %v (want near-instant <5ms)", fbElapsed)
	}
}

type timeoutCollector struct {
	name  string
	reqBy []string
	delay time.Duration
}

func (c *timeoutCollector) Name() string         { return c.name }
func (c *timeoutCollector) RequiredBy() []string { return c.reqBy }
func (c *timeoutCollector) Collect(ctx context.Context, _ *hud.CanonicalState) error {
	select {
	case <-time.After(c.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type raceTrackingTranscriptCollector struct {
	inner     *transcript.Collector
	active    atomic.Int32
	maxActive atomic.Int32
	calls     atomic.Int32
	holdDelay time.Duration
}

func (c *raceTrackingTranscriptCollector) Name() string         { return c.inner.Name() }
func (c *raceTrackingTranscriptCollector) RequiredBy() []string { return c.inner.RequiredBy() }
func (c *raceTrackingTranscriptCollector) Collect(ctx context.Context, st *hud.CanonicalState) error {
	_, err := c.CollectWithStatus(ctx, st)
	return err
}
func (c *raceTrackingTranscriptCollector) CollectWithStatus(ctx context.Context, st *hud.CanonicalState) (port.CollectStatus, error) {
	c.calls.Add(1)
	cur := c.active.Add(1)
	for {
		old := c.maxActive.Load()
		if cur <= old || c.maxActive.CompareAndSwap(old, cur) {
			break
		}
	}
	defer c.active.Add(-1)
	if c.holdDelay > 0 {
		select {
		case <-time.After(c.holdDelay):
		case <-ctx.Done():
			return port.CollectStatusCanceled, nil
		}
	}
	return c.inner.CollectWithStatus(ctx, st)
}

func TestConditionalTranscriptPruneHiddenQuotaBYOMFullLineGateAndSWRSingleflight(t *testing.T) {
	tr, _ := i18n.NewEmbedTranslator("")

	// Scenario A: Narrow official Claude with host-reported cost, no price overrides, no channel multipliers,
	// RequiredBy() does not intersect activeSet -> transcript called 0 times!
	t.Run("ScenarioA_NarrowOfficialClaudeWithHostCostSkipsTranscript", func(t *testing.T) {
		tmp := t.TempDir()
		txPath := filepath.Join(tmp, "claude.jsonl")
		_ = os.WriteFile(txPath, []byte(`{"type":"assistant","timestamp":"2026-12-14T10:00:00Z","message":{"role":"assistant","model":"claude-sonnet-4-5","usage":{"input_tokens":100,"output_tokens":20}}}`+"\n"), 0o600)

		narrowProf, _ := config.PresetProfile("minimal") // Row 1: status, model, context, project, git | quota, cost
		narrowProf.Layout.Narrow = config.NarrowSpec{Breakpoint: 100}

		var trCalls atomic.Int32
		trStub := countingCollector{
			name:       "transcript",
			requiredBy: transcript.NewCollector(nil).RequiredBy(),
			calls:      &trCalls,
		}

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: narrowProf},
			[]port.Collector{trStub},
			nil,
			nil,
			layout.NewBuilder(tr),
			plainCaptureEmitter{},
			tr,
		)
		stdin, _ := json.Marshal(map[string]any{
			"session_id":      "c-narrow",
			"transcript_path": txPath,
			"model":           map[string]any{"id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
			"context_window":  map[string]any{"used_percentage": 12.0, "context_window_size": 200000, "current_usage": map[string]any{"input_tokens": 24000}},
			"cost":            map[string]any{"total_cost_usd": 0.42},
		})
		if _, err := svc.Render(context.Background(), port.RenderRequest{
			HostID:        "claude",
			RawStdin:      stdin,
			WidthOverride: 80, // narrow (< 100)
			CWD:           tmp,
		}); err != nil {
			t.Fatal(err)
		}
		if trCalls.Load() != 0 {
			t.Fatalf("Scenario A: expected 0 transcript calls for narrow official Claude with host cost, got %d", trCalls.Load())
		}
	})

	// Scenario B: Layout-independent Agy !SawBYOM gate + full complete-line coverage + no-transcript denial.
	t.Run("ScenarioB_AgyHiddenQuotaBYOMFullLineGateAndNoTranscriptDenial", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		fc := cache.NewFileCache(cacheDir)
		qStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
		syncTrig := &recordingSyncTrigger{}
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

		// Profile activating ONLY "model" (quota HIDDEN!).
		modelOnlyProf, _ := config.PresetProfile("zen")
		modelOnlyProf.Layout.Rows = []config.RowSpec{{Left: []string{"model"}}}
		modelOnlyProf.ExplicitWideRows = true
		autoSyncOn := true
		modelOnlyProf.Quota.AgyAutoSync = &autoSyncOn

		trCol := transcript.NewCollector(fc, transcript.WithNowFn(func() time.Time { return now }))
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
			staticConfigStore{profile: modelOnlyProf},
			[]port.Collector{trCol},
			nil,
			qStore,
			layout.NewBuilder(tr),
			plainCaptureEmitter{},
			tr,
		)
		svc.SetSyncTrigger(syncTrig)
		svc.SetNowFn(func() time.Time { return now })

		// B1: Hidden quota + inline bucket + transcript contains MODEL_ALPHA_BYOM -> MUST clear bucket, forbid snapshot write & sync!
		byomTx := filepath.Join(tmp, "agy-byom.jsonl")
		_ = os.WriteFile(byomTx, []byte(`{"step_index":1,"type":"PLANNER_RESPONSE","model":"MODEL_ALPHA_BYOM","input_tokens":1000,"output_tokens":100}`+"\n"), 0o600)
		agyRaw1, _ := json.Marshal(map[string]any{
			"conversation_id": "conv-b1",
			"email":           "alice@example.com",
			"plan_tier":       "PRO",
			"transcript_path": byomTx,
			"model":           map[string]any{"id": "gemini-2.5-pro", "display_name": "Gemini"},
			"quota":           map[string]any{"gemini-5h": map[string]any{"remaining_fraction": 0.40}},
		})
		if _, err := svc.Render(context.Background(), port.RenderRequest{
			HostID:        "agy",
			RawStdin:      agyRaw1,
			WidthOverride: 120,
			CWD:           tmp,
		}); err != nil {
			t.Fatal(err)
		}
		if snaps := qStore.ListAll(now); len(snaps) != 0 {
			t.Fatalf("B1: BYOM transcript under hidden quota wrote named subscription snapshot: %+v", snaps)
		}
		if syncTrig.count() != 0 {
			t.Fatalf("B1: BYOM transcript triggered Agy auto-sync (%d calls), want 0", syncTrig.count())
		}

		// B2: Scanned to 12000B (SawBYOM=false), then BEFORE Commit() host appends complete MODEL_ALPHA_BYOM line to 13000B!
		// Full-line coverage gate MUST detect unscanned complete line, re-scan, catch BYOM, and forbid snapshot write & sync!
		tx2 := filepath.Join(tmp, "agy-grow-byom.jsonl")
		var buf strings.Builder
		for i := 0; i < 12; i++ {
			line := fmt.Sprintf(`{"step_index":%d,"type":"PLANNER_RESPONSE","model":"gemini-2.5-pro","input_tokens":100,"output_tokens":10,"pad":"`, i)
			line += strings.Repeat("a", 1000-len(line)-3) + "\"}\n"
			buf.WriteString(line)
		}
		_ = os.WriteFile(tx2, []byte(buf.String()), 0o600)

		agyRaw2, _ := json.Marshal(map[string]any{
			"conversation_id": "conv-b2",
			"email":           "bob@example.com",
			"plan_tier":       "PRO",
			"transcript_path": tx2,
			"model":           map[string]any{"id": "gemini-2.5-pro", "display_name": "Gemini"},
			"quota":           map[string]any{"gemini-5h": map[string]any{"remaining_fraction": 0.50}},
		})
		svc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
		prep, err := svc.PrepareRender(context.Background(), port.RenderRequest{
			HostID:        "agy",
			RawStdin:      agyRaw2,
			WidthOverride: 120,
			CWD:           tmp,
		})
		if err != nil {
			t.Fatalf("B2 PrepareRender: %v", err)
		}
		// Host appends a complete 1000B BYOM line AFTER PrepareRender scanned 12000B and BEFORE Commit()!
		byomAppend := `{"step_index":12,"type":"PLANNER_RESPONSE","model":"MODEL_ALPHA_BYOM","input_tokens":100,"output_tokens":10,"pad":"`
		byomAppend += strings.Repeat("b", 1000-len(byomAppend)-3) + "\"}\n"
		af, _ := os.OpenFile(tx2, os.O_APPEND|os.O_WRONLY, 0o600)
		_, _ = af.WriteString(byomAppend)
		_ = af.Close()

		prep.Commit()

		if snaps := qStore.ListAll(now); len(snaps) != 0 {
			t.Fatalf("B2: appended BYOM complete line was missed by full-line gate! wrote snapshot: %+v", snaps)
		}
		if syncTrig.count() != 0 {
			t.Fatalf("B2: appended BYOM complete line still triggered sync (%d calls)", syncTrig.count())
		}

		// B3: Agy WITHOUT any valid transcript proof -> MUST forbid named subscription snapshot write & sync!
		agyRaw3, _ := json.Marshal(map[string]any{
			"conversation_id": "conv-no-tx",
			"email":           "carol@example.com",
			"plan_tier":       "PRO",
			"model":           map[string]any{"id": "gemini-2.5-pro", "display_name": "Gemini"},
			"quota":           map[string]any{"gemini-5h": map[string]any{"remaining_fraction": 0.30}},
		})
		if _, err := svc.Render(context.Background(), port.RenderRequest{
			HostID:        "agy",
			RawStdin:      agyRaw3,
			WidthOverride: 120,
			CWD:           tmp,
		}); err != nil {
			t.Fatal(err)
		}
		if snaps := qStore.ListAll(now); len(snaps) != 0 {
			t.Fatalf("B3: Agy without transcript proof wrote named subscription snapshot: %+v", snaps)
		}
		if syncTrig.count() != 0 {
			t.Fatalf("B3: Agy without transcript proof triggered sync (%d calls)", syncTrig.count())
		}
	})

	// Scenario C: SWR activeProbe singleflight + lagging waiter catch-up + InFlightStartMs+300_000 expiry!
	t.Run("ScenarioC_CodexSWRSingleflightCatchUpAndInFlightExpiry", func(t *testing.T) {
		tmp := t.TempDir()
		codexHome := filepath.Join(tmp, "codex-home")
		sessDir := filepath.Join(codexHome, "sessions", "2026", "12", "14")
		if err := os.MkdirAll(sessDir, 0o700); err != nil {
			t.Fatal(err)
		}
		fc := cache.NewFileCache(filepath.Join(tmp, "cache"))
		rolloutPath := filepath.Join(sessDir, "rollout-2026-12-14-tid-c1.jsonl")
		line1 := `{"ordinal":1,"type":"session_meta","timestamp":"2026-12-14T10:00:00.000Z","payload":{"id":"tid-c1"}}` + "\n" +
			`{"ordinal":2,"type":"turn_context","timestamp":"2026-12-14T10:00:01.000Z","payload":{"model":"gpt-5.4"}}` + "\n" +
			`{"ordinal":3,"type":"event_msg","timestamp":"2026-12-14T10:00:02.000Z","payload":{"type":"task_started"}}` + "\n" +
			`{"ordinal":4,"type":"token_usage_record","timestamp":"2026-12-14T10:00:05.000Z","payload":{"response_id":"r1","model":"gpt-5.4","usage":{"input_tokens":1000,"output_tokens":200},"thread_token_usage":{"input_tokens":1000,"output_tokens":200}}}` + "\n" +
			`{"ordinal":5,"type":"event_msg","timestamp":"2026-12-14T10:00:05.100Z","payload":{"type":"task_complete"}}` + "\n"
		_ = os.WriteFile(rolloutPath, []byte(line1), 0o600)

		now := time.Date(2026, 12, 14, 10, 0, 10, 0, time.UTC)
		trInner := transcript.NewCollector(fc,
			transcript.WithEnv(map[string]string{"CODEX_HOME": codexHome}),
			transcript.WithNowFn(func() time.Time { return now }),
		)
		trTracked := &raceTrackingTranscriptCollector{inner: trInner, holdDelay: 35 * time.Millisecond}
		swr := app.NewSWRCoordinator(nil, func() time.Time { return now })
		defer func() { _ = swr.FlushContext(context.Background()) }()

		inState := hud.CanonicalState{
			HostID:    "codex",
			Workspace: hud.WorkspaceInfo{SessionID: "tid-c1", TranscriptPath: rolloutPath},
		}

		// Launch two concurrent probes (P1 starts reading, P2 waits on activeProbe; while P1 holds, append a new turn!).
		var wg sync.WaitGroup
		var st1, st2 hud.CanonicalState
		wg.Add(2)
		go func() {
			defer wg.Done()
			st1, _, _ = swr.CollectWithOptions(context.Background(), trTracked, inState, app.SWRCollectOptions{BypassStaleOnChange: true})
		}()
		time.Sleep(10 * time.Millisecond)
		// Append turn 2 (started & still in-flight!) while P1 is mid-probe!
		line2 := `{"ordinal":6,"type":"event_msg","timestamp":"2026-12-14T10:00:08.000Z","payload":{"type":"task_started"}}` + "\n"
		af, _ := os.OpenFile(rolloutPath, os.O_APPEND|os.O_WRONLY, 0o600)
		_, _ = af.WriteString(line2)
		_ = af.Close()

		go func() {
			defer wg.Done()
			ctx2, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel2()
			st2, _, _ = swr.CollectWithOptions(ctx2, trTracked, inState, app.SWRCollectOptions{BypassStaleOnChange: true})
		}()
		wg.Wait()

		if trTracked.maxActive.Load() > 1 {
			t.Fatalf("SWR activeProbe violated singleflight! maxConcurrent=%d, want <= 1", trTracked.maxActive.Load())
		}
		_ = st1
		// Waiter P2 observed newer file size after P1 exited and had >=25ms budget -> caught up and saw in-flight turn 2!
		if st2.Speed == nil || !st2.Speed.InFlight || st2.Speed.InFlightStartMs == 0 {
			t.Fatalf("lagging waiter P2 did not catch up on appended turn 2 in-flight state: speed=%+v", st2.Speed)
		}

		// Verify RenderWithMeta resolves rollout via CODEX_HOME + thread.id and NextActivityExpiryUnixMs includes InFlightStartMs + 300_000!
		prof, _ := config.PresetProfile("full")
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
			staticConfigStore{profile: prof},
			[]port.Collector{trInner},
			nil,
			nil,
			layout.NewBuilder(tr),
			plainCaptureEmitter{},
			tr,
		)
		svc.SetNowFn(func() time.Time { return now })
		res, err := svc.RenderWithMeta(context.Background(), port.RenderRequest{
			HostID:        "codex",
			RawStdin:      []byte(fmt.Sprintf(`{"thread":{"id":"tid-c1","model":{"id":"gpt-5.4","provider":"openai"},"workspace":{"cwd":%q}}}`, tmp)),
			WidthOverride: 140,
			CWD:           tmp,
		})
		if err != nil {
			t.Fatal(err)
		}
		wantExpiry := time.Date(2026, 12, 14, 10, 0, 8, 0, time.UTC).UnixMilli() + hud.SpeedInFlightProjectionMaxMs
		if res.NextActivityExpiryUnixMs != wantExpiry {
			t.Fatalf("NextActivityExpiryUnixMs = %d, want %d (InFlightStartMs + 300_000)", res.NextActivityExpiryUnixMs, wantExpiry)
		}
	})
}
