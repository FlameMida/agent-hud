package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

type testPersistenceErrorRecorder struct {
	mu   sync.Mutex
	errs []string
}

func (r *testPersistenceErrorRecorder) RecordPersistenceError(stage string, err error) {
	if err == nil {
		return
	}
	r.mu.Lock()
	r.errs = append(r.errs, stage+": "+err.Error())
	r.mu.Unlock()
}

func (r *testPersistenceErrorRecorder) SnapshotErrors() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.errs...)
}

func (r *testPersistenceErrorRecorder) HasErrors() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.errs) > 0
}

type failingCacheStore struct {
	port.CacheStore
	failBucket string
	failErr    error
}

func (f *failingCacheStore) WriteAtomic(bucket, key string, data []byte) error {
	if f.failBucket == "" || f.failBucket == bucket {
		return f.failErr
	}
	return f.CacheStore.WriteAtomic(bucket, key, data)
}

func (f *failingCacheStore) WithEntryLock(bucket, key string, fn func(locked port.CacheStore) error) error {
	if f.failBucket == "" || f.failBucket == bucket {
		return f.failErr
	}
	if lcs, ok := f.CacheStore.(port.LockedCacheStore); ok {
		return lcs.WithEntryLock(bucket, key, fn)
	}
	return fn(f.CacheStore)
}

type staticCatalogStore struct {
	mu  sync.RWMutex
	cat pricing.Catalog
}

func (s *staticCatalogStore) Load() (pricing.Catalog, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cat, len(s.cat.Models) > 0
}

func (s *staticCatalogStore) Save(cat pricing.Catalog) error {
	s.mu.Lock()
	s.cat = cat
	s.mu.Unlock()
	return nil
}

func (s *staticCatalogStore) IsStale(time.Time, int) bool { return false }

func assertNoCleartextUnderDir(t *testing.T, root string, secrets []string) {
	t.Helper()
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			return nil
		}
		text := string(raw)
		for _, sec := range secrets {
			if strings.Contains(text, sec) {
				t.Errorf("persisted file %s leaked secret %q:\n%s", p, sec, text)
			}
		}
		return nil
	})
}

func TestNamedMCPEndToEndHookCursorSnapshotInspectZeroLeak(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	cfgDir := filepath.Join(tmp, "cfg")
	cacheDir := filepath.Join(tmp, "cache")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Enable cost so CostState & Ledger persistence are also audited for zero secret leaks.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true},"behavior":{"activityRetentionSec":5}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Configure .mcp.json with safe + sensitive names + self agent-hud.
	if err := os.WriteFile(filepath.Join(wsDir, ".mcp.json"), []byte(`{"mcpServers":{"agent-hud":{"command":"x"},"context7":{"command":"x"},"blender":{"command":"x"},"sk-ant-cfgsecret123":{"command":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var nowNano atomic.Int64
	nowNano.Store(time.Date(2026, 12, 15, 12, 0, 1, 0, time.UTC).UnixNano())
	nowFn := func() time.Time { return time.Unix(0, nowNano.Load()).UTC() }
	advanceNow := func(d time.Duration) { nowNano.Add(int64(d)) }

	fc := cache.NewFileCache(cacheDir)
	hookStore := cache.NewHookEventStore(cacheDir)
	hookSvc := app.NewHookService(hookStore, nowFn)
	snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
	costStateStore := cache.NewCostStateStore(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	cfgStore := jsonc.NewStore(cfgDir)
	tr, _ := i18n.NewEmbedTranslator("")

	catStore := &staticCatalogStore{cat: pricing.Catalog{Models: map[string]pricing.ModelPrice{
		"claude-sonnet-4-5": {InputPer1M: 3.0, OutputPer1M: 15.0},
	}}}
	costResolver := app.NewCostResolver(catStore, costStateStore, ledger)

	txPath := filepath.Join(wsDir, "claude_e2e.jsonl")
	// Transcript has:
	//  - Tool 1: sensitive ToolID = "sk-ant-dummy123456" (also completed in Hook -> MUST deduplicate across Hook+Transcript, NOT double-count!)
	//  - Tool 2: literal "call-external-1" started in Transcript & tombstoned by Hook post-tool (MUST close active tool -> zero double-escaping!)
	//  - Tool 3: literal "ext-external-2" completed in Transcript & Hook (MUST deduplicate!)
	txContent := strings.Join([]string{
		`{"type":"assistant","timestamp":"2026-12-15T12:00:00.000Z","message":{"id":"msg-sk-ant-msg111111","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"tool_use","id":"sk-ant-dummy123456","name":"mcp__blender__render","input":{"query":"q"}},{"type":"tool_use","id":"call-external-1","name":"mcp__codegraph__find","input":{"query":"q2"}},{"type":"tool_use","id":"ext-external-2","name":"Read","input":{"path":"a.go"}}],"usage":{"input_tokens":100000,"output_tokens":10000}}}`,
		`{"type":"user","timestamp":"2026-12-15T12:00:01.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"sk-ant-dummy123456","is_error":true},{"type":"tool_result","tool_use_id":"ext-external-2","is_error":false}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(txPath, []byte(txContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Send matching Hook events at T=now (1797200000s):
	hookSvc.Handle(context.Background(), "claude", "post-tool-failure", []byte(`{"session_id":"sess-e2e","tool_use_id":"sk-ant-dummy123456","tool_name":"mcp__blender__render","is_error":true}`))
	hookSvc.Handle(context.Background(), "claude", "post-tool", []byte(`{"session_id":"sess-e2e","tool_use_id":"call-external-1","tool_name":"mcp__codegraph__find"}`))
	hookSvc.Handle(context.Background(), "claude", "post-tool", []byte(`{"session_id":"sess-e2e","tool_use_id":"ext-external-2","tool_name":"Read"}`))
	hookSvc.Handle(context.Background(), "claude", "subagent-start", []byte(`{"session_id":"sess-e2e","agent_id":"agent-dev@example.com","agent_type":"reviewer"}`))

	swr := app.NewSWRCoordinator(nil, nowFn)
	t.Cleanup(func() { _ = swr.Close(context.Background()) })

	wsCol := workspace.NewCollector(fc)
	trCol := transcript.NewCollector(fc, transcript.WithNowFn(nowFn))

	renderSvc := app.NewRenderService(
		map[string]port.HostNormalizer{
			"claude": claude.NewNormalizer(),
			"pi":     pi.NewNormalizer(),
		},
		cfgStore,
		[]port.Collector{wsCol, trCol},
		ledger,
		quotaStore,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	renderSvc.SetHookEventStore(hookStore)
	renderSvc.SetSessionSnapshotStore(snapStore)
	renderSvc.SetCostResolver(costResolver)
	renderSvc.SetSWRCoordinator(swr)
	renderSvc.SetNowFn(nowFn)

	claudeStdin, _ := json.Marshal(map[string]any{
		"session_id":      "sess-e2e",
		"cwd":             wsDir,
		"transcript_path": txPath,
		"model":           map[string]any{"id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
	})

	// 1. Render at T=now+2s (within 5s retention): blender MCP error MUST be shown and call-external-1 MUST be closed by Hook tombstone!
	advanceNow(2 * time.Second)
	res1, err := renderSvc.RenderWithMeta(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      claudeStdin,
		WidthOverride: 120,
		CWD:           wsDir,
	})
	if err != nil {
		t.Fatalf("RenderWithMeta T+2s: %v", err)
	}
	plain1 := stripAnsiRe.ReplaceAllString(string(res1.Output), "")
	if !strings.Contains(plain1, "⚠ mcp:blender err") {
		t.Fatalf("expected ⚠ mcp:blender err at T+2s, got:\n%s", plain1)
	}
	if res1.NextActivityExpiryUnixMs <= nowFn().UnixMilli() {
		t.Fatalf("expected future NextActivityExpiryUnixMs at T+2s, got %d (now=%d)", res1.NextActivityExpiryUnixMs, nowFn().UnixMilli())
	}

	// Verify cross-source deduplication via SessionSnapshot:
	//  - sk-ant-dummy123456 & ext-external-2 must NOT be double-counted!
	//  - call-external-1 must NOT still be Running (closed by Hook tombstone)!
	snap, ok := snapStore.LoadLatest("claude", "sess-e2e")
	if !ok {
		t.Fatalf("expected persisted claude session snapshot")
	}
	for _, tool := range snap.State.Tools {
		if tool.Running && strings.Contains(tool.Name, "codegraph") {
			t.Fatalf("Hook tombstone failed to close transcript running tool call-external-1 (possible double-escaping!): %+v", snap.State.Tools)
		}
	}
	if snap.State.Activity == nil || snap.State.Activity.MCPCompleted != 2 || snap.State.Activity.ToolsCompleted != 1 {
		t.Fatalf("cross-source dedup broken (double-counted?): activity=%+v, want MCPCompleted=2 ToolsCompleted=1", snap.State.Activity)
	}

	// 2. Render at T+6s (past 5s retention): error expires -> recovers to named used MCP, NextActivityExpiryUnixMs == 0!
	advanceNow(4 * time.Second)
	res2, err := renderSvc.RenderWithMeta(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      claudeStdin,
		WidthOverride: 120,
		CWD:           wsDir,
	})
	if err != nil {
		t.Fatalf("RenderWithMeta T+6s: %v", err)
	}
	plain2 := stripAnsiRe.ReplaceAllString(string(res2.Output), "")
	if strings.Contains(plain2, "err") {
		t.Fatalf("MCP error should have expired at T+6s, got:\n%s", plain2)
	}
	if !strings.Contains(plain2, "mcp:codegraph") && !strings.Contains(plain2, "mcp:blender") {
		t.Fatalf("expected named used MCP after error expiry, got:\n%s", plain2)
	}
	if res2.NextActivityExpiryUnixMs != 0 {
		t.Fatalf("expected NextActivityExpiryUnixMs == 0 after expiry, got %d", res2.NextActivityExpiryUnixMs)
	}

	// 3. Pi host payload with sensitive URL/Bearer/Thinking/reserved-prefix ToolID -> renders, persists snapshot & coststate with ZERO cleartext!
	piPayload := `{
		"session_id": "pi-e2e",
		"cwd": ` + fmt.Sprintf("%q", wsDir) + `,
		"model": {
			"id": "https://alice:secretPW@gw.example/v1/claude-sonnet-4-5",
			"display_name": "//bob:otherPW@10.0.0.8/claude-sonnet-4-5",
			"provider": "vendor__Bearer bearerTok9999/anthropic",
			"thinking_level": "sk-ant-think999999"
		},
		"model_usage": {
			"https://alice:secretPW@gw.example/v1/claude-sonnet-4-5": {
				"normal": {"uncachedInput": 50000, "output": 5000}
			}
		},
		"tools": [
			{
				"id": "call-1",
				"name": "mcp__sk-ant-pitool888888__find",
				"target": "dev@example.com",
				"running": false,
				"completed_at_ms": ` + fmt.Sprintf("%d", nowFn().UnixMilli()) + `,
				"is_mcp": true,
				"has_error": false
			}
		],
		"mcp": {
			"server_count": 2,
			"server_names": ["context7", "sk-ant-pimcp777777"],
			"used_servers": ["codegraph", "dev@example.com"]
		}
	}`
	if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
		HostID:        "pi",
		RawStdin:      []byte(piPayload),
		WidthOverride: 120,
		CWD:           wsDir,
	}); err != nil {
		t.Fatalf("Pi Render: %v", err)
	}

	// 4. InspectService DTO JSON audit for both claude and pi!
	inspectSvc := app.NewInspectService(snapStore, []port.Collector{wsCol, trCol}, ledger, quotaStore)
	inspectSvc.SetHookEventStore(hookStore)
	inspectSvc.SetConfigStore(cfgStore)
	inspectSvc.SetCostResolver(costResolver)
	inspectSvc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
	inspectSvc.SetTranslator(tr)
	inspectSvc.SetNowFn(nowFn)

	secrets := []string{
		"sk-ant-cfgsecret123",
		"sk-ant-dummy123456",
		"sk-ant-msg111111",
		"agent-dev@example.com",
		"dev@example.com",
		"alice:secretPW",
		"bob:otherPW",
		"bearerTok9999",
		"sk-ant-think999999",
		"sk-ant-pitool888888",
		"sk-ant-pimcp777777",
	}

	for _, target := range []struct{ host, sid string }{{"claude", "sess-e2e"}, {"pi", "pi-e2e"}} {
		rep, iErr := inspectSvc.Inspect(context.Background(), port.InspectRequest{
			HostID:    target.host,
			SessionID: target.sid,
			CWD:       wsDir,
		})
		if iErr != nil {
			t.Fatalf("Inspect %s/%s: %v", target.host, target.sid, iErr)
		}
		dtoBytes, _ := json.Marshal(rep)
		for _, sec := range secrets {
			if strings.Contains(string(dtoBytes), sec) {
				t.Errorf("Inspect DTO (%s/%s) leaked secret %q:\n%s", target.host, target.sid, sec, string(dtoBytes))
			}
		}
	}

	// Audit EVERY persisted file under cacheDir (hooks, buckets/transcript, buckets/workspace, cost-state, ledger, sessions).
	assertNoCleartextUnderDir(t, cacheDir, secrets)

	// 5. Concurrent SWR copy isolation under -race: mutating returned MCP slices must never race or corrupt cached SWR state!
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			stOut, ok := swr.Collect(context.Background(), wsCol, hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{CWD: wsDir}}, false)
			if ok && stOut.MCP != nil && len(stOut.MCP.ConfiguredServers) > 0 {
				stOut.MCP.ConfiguredServers[0] = fmt.Sprintf("MUTATED-%d", id)
			}
		}(g)
	}
	wg.Wait()
	stCheck, ok := swr.Collect(context.Background(), wsCol, hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{CWD: wsDir}}, true)
	if !ok || stCheck.MCP == nil || len(stCheck.MCP.ConfiguredServers) == 0 || strings.HasPrefix(stCheck.MCP.ConfiguredServers[0], "MUTATED-") {
		t.Fatalf("SWR MCPInfo clone isolation broken: %+v", stCheck.MCP)
	}
}

func TestCompetingFullRebuildRejectedStagedCursorSkipsCostCommit(t *testing.T) {
	newEnv := func(t *testing.T, costOn bool, inputPrice float64) (
		wsDir, cfgDir, cacheDir, txPath string,
		fc *cache.FileCache,
		cfgStore *jsonc.Store,
		costStateStore *cache.CostStateStore,
		ledger *cache.CostLedger,
		catStore *staticCatalogStore,
		costResolver *app.CostResolver,
		rec *testPersistenceErrorRecorder,
		makeSvc func(baseCache port.CacheStore, swr *app.SWRCoordinator, stagingBase port.CacheStore) *app.RenderService,
	) {
		t.Helper()
		tmp := t.TempDir()
		wsDir = filepath.Join(tmp, "ws")
		cfgDir = filepath.Join(tmp, "cfg")
		cacheDir = filepath.Join(tmp, "cache")
		_ = os.MkdirAll(wsDir, 0o700)
		_ = os.MkdirAll(cfgDir, 0o700)
		cfgJSON := fmt.Sprintf(`{"cost":{"enabled":%v}}`, costOn)
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfgJSON), 0o600)
		txPath = filepath.Join(wsDir, "session.jsonl")

		fc = cache.NewFileCache(cacheDir)
		cfgStore = jsonc.NewStore(cfgDir)
		costStateStore = cache.NewCostStateStore(cacheDir)
		ledger = cache.NewCostLedger(cacheDir)
		catStore = &staticCatalogStore{cat: pricing.Catalog{Models: map[string]pricing.ModelPrice{
			"claude-sonnet-4-5": {InputPer1M: inputPrice, OutputPer1M: 0},
		}}}
		costResolver = app.NewCostResolver(catStore, costStateStore, ledger)
		rec = &testPersistenceErrorRecorder{}
		costResolver.SetPersistenceErrorRecorder(rec)
		tr, _ := i18n.NewEmbedTranslator("")

		makeSvc = func(baseCache port.CacheStore, swr *app.SWRCoordinator, stagingBase port.CacheStore) *app.RenderService {
			if baseCache == nil {
				baseCache = fc
			}
			if stagingBase == nil {
				stagingBase = baseCache
			}
			trCol := transcript.NewCollector(baseCache)
			wsCol := workspace.NewCollector(baseCache)
			svc := app.NewRenderService(
				map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
				cfgStore,
				[]port.Collector{wsCol, trCol},
				ledger,
				nil,
				layout.NewBuilder(tr),
				ansi.NewEmitter(),
				tr,
			)
			svc.SetCostResolver(costResolver)
			svc.SetPersistenceErrorRecorder(rec)
			svc.SetStagingFactory(func() port.StagingCacheStore {
				return cache.NewStagingCacheStore(stagingBase)
			})
			if swr != nil {
				svc.SetSWRCoordinator(swr)
			}
			return svc
		}
		return
	}

	makeLine := func(id string, inTok int64) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-15T10:00:01.000Z","message":{"id":%q,"role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":%d,"output_tokens":0}}}`+"\n", id, inTok)
	}
	makeReq := func(sid, wsDir, txPath string) port.RenderRequest {
		b, _ := json.Marshal(map[string]any{
			"session_id":      sid,
			"cwd":             wsDir,
			"transcript_path": txPath,
			"model":           map[string]any{"id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
		})
		return port.RenderRequest{HostID: "claude", RawStdin: b, WidthOverride: 120, CWD: wsDir}
	}

	t.Run("1_CompetingFullRebuildRejectedStagedCursorSkipsCostCommit", func(t *testing.T) {
		wsDir, _, _, txPath, fc, _, costStateStore, _, _, _, rec, makeSvc := newEnv(t, true, 1.0)
		// Seed Gen1 ($1.00 for 1M input tokens).
		_ = os.WriteFile(txPath, []byte(makeLine("m1", 1_000_000)), 0o600)
		svcSeed := makeSvc(fc, nil, fc)
		if _, err := svcSeed.Render(context.Background(), makeReq("s1", wsDir, txPath)); err != nil {
			t.Fatal(err)
		}

		// Replace file so P PrepareRender estimates Gen2 ($5.00 for 5M tokens) and pauses before Commit.
		_ = os.WriteFile(txPath, []byte(makeLine("m-p", 5_000_000)), 0o600)
		svcP := makeSvc(fc, nil, fc)
		prepP, err := svcP.PrepareRender(context.Background(), makeReq("s1", wsDir, txPath))
		if err != nil {
			t.Fatal(err)
		}

		// Meanwhile Q replaces file with $2.00 (2M tokens), runs PrepareRender and wins Commit first -> disk becomes Gen2 ($2.00)!
		_ = os.WriteFile(txPath, []byte(makeLine("m-q", 2_000_000)), 0o600)
		svcQ := makeSvc(fc, nil, fc)
		prepQ, err := svcQ.PrepareRender(context.Background(), makeReq("s1", wsDir, txPath))
		if err != nil {
			t.Fatal(err)
		}
		prepQ.Commit()

		// Now losing P calls Commit() -> staged cursor hits ErrStagedCommitConflict -> P MUST skip CostResolver commit!
		prepP.Commit()

		cs, ok := costStateStore.Load("claude", "s1")
		if !ok {
			t.Fatal("expected CostState after Q won")
		}
		// Q's $2.00 (2_000_000_000 nanoUSD) MUST remain intact — NOT overwritten by P's losing $5.00!
		if cs.AccumulatedNano != 2_000_000_000 || cs.SourceGen != 2 {
			t.Fatalf("losing P corrupted Q CostState: gen=%d nano=%d, want gen=2 nano=2000000000", cs.SourceGen, cs.AccumulatedNano)
		}
		if rec.HasErrors() {
			t.Fatalf("normal ErrStagedCommitConflict must not record fake I/O error: %v", rec.SnapshotErrors())
		}
	})

	t.Run("2_LockTimeout_3_CursorIOFail_4_PriorNonTranscriptFail", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			failBucket string
			failErr    error
		}{
			{"2_LockTimeout", "transcript", context.DeadlineExceeded},
			{"3_CursorIOFail", "transcript", errors.New("disk full")},
			{"4_PriorNonTranscriptFail", "workspace", errors.New("workspace cache io error")},
		} {
			t.Run(tc.name, func(t *testing.T) {
				wsDir, _, _, txPath, fc, _, costStateStore, _, _, _, rec, makeSvc := newEnv(t, true, 1.0)
				_ = os.WriteFile(filepath.Join(wsDir, "CLAUDE.md"), []byte("# rules\n"), 0o600)
				_ = os.WriteFile(txPath, []byte(makeLine("m1", 1_000_000)), 0o600)

				failBase := &failingCacheStore{CacheStore: fc, failBucket: tc.failBucket, failErr: tc.failErr}
				svc := makeSvc(failBase, nil, failBase)
				prep, err := svc.PrepareRender(context.Background(), makeReq("s-fail", wsDir, txPath))
				if err != nil {
					t.Fatal(err)
				}
				prep.Commit()

				if _, exists := costStateStore.Load("claude", "s-fail"); exists {
					t.Fatalf("%s: cost commit should have been skipped when staged cursor did not commit!", tc.name)
				}
				if !rec.HasErrors() {
					t.Fatalf("%s: expected real failure recorded in PersistenceErrorRecorder", tc.name)
				}
			})
		}
	})

	t.Run("5_EvictedCursorContinuityViaPersistedSourceGenAndLateGen1Rejected", func(t *testing.T) {
		wsDir, _, cacheDir, txPath, fc, _, costStateStore, _, catStore, costResolver, _, makeSvc := newEnv(t, true, 1.0)
		// Seed Gen1 ($1.00), then rewrite to advance to Gen2 ($2.00 for 2M tokens).
		_ = os.WriteFile(txPath, []byte(makeLine("m1", 1_000_000)), 0o600)
		svc := makeSvc(fc, nil, fc)
		_, _ = svc.Render(context.Background(), makeReq("s-evict", wsDir, txPath))
		_ = os.WriteFile(txPath, []byte(makeLine("m2", 2_000_000)), 0o600)
		_, _ = svc.Render(context.Background(), makeReq("s-evict", wsDir, txPath))

		csBefore, ok := costStateStore.Load("claude", "s-evict")
		if !ok || csBefore.SourceGen != 2 || csBefore.AccumulatedNano != 2_000_000_000 {
			t.Fatalf("setup Gen2 failed: ok=%v cs=%+v", ok, csBefore)
		}

		// Independently evict transcript cursor directory while CostState stays at Gen2, then raise catalog price to $10/M and append +1M tokens!
		_ = os.RemoveAll(filepath.Join(cacheDir, "buckets", "transcript"))
		_ = catStore.Save(pricing.Catalog{Models: map[string]pricing.ModelPrice{
			"claude-sonnet-4-5": {InputPer1M: 10.0, OutputPer1M: 0},
		}})
		_ = os.WriteFile(txPath, []byte(makeLine("m2", 2_000_000)+makeLine("m3", 1_000_000)), 0o600)

		if _, err := svc.Render(context.Background(), makeReq("s-evict", wsDir, txPath)); err != nil {
			t.Fatal(err)
		}
		// Must rebuild cursor at PersistedSourceGen=2 and charge ONLY delta (+1M * $10 = $10) on top of locked $2 = $12 (NOT 3M*$10=$30 or rejected)!
		csAfter, _ := costStateStore.Load("claude", "s-evict")
		if csAfter.SourceGen != 2 || csAfter.AccumulatedNano != 12_000_000_000 {
			t.Fatalf("evicted cursor continuity failed: gen=%d nano=%d, want gen=2 nano=12000000000", csAfter.SourceGen, csAfter.AccumulatedNano)
		}

		// Juxtaposed check: a genuinely anchored late Gen1 candidate MUST STILL be rejected by low-gen guard!
		lateCand := costResolver.EvaluateReadOnly(&hud.CanonicalState{
			HostID:     "claude",
			SourceGen:  1,
			Workspace:  hud.WorkspaceInfo{SessionID: "s-evict"},
			ModelUsage: map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 9_000_000}}},
		}, func() (p config.Profile) {
			p, _ = config.PresetProfile("full")
			tVal := true
			p.Cost.Enabled = &tVal
			return p
		}(), time.Now())
		if lateCand.ShouldCommit {
			t.Fatalf("anchored late Gen1 candidate must be rejected when CostState is at Gen2!")
		}
	})

	t.Run("6_OffCostRebuild_7_UnanchoredSawRebuild_8_ZeroOffsetVsReplacement_9_SWR1sTTL", func(t *testing.T) {
		// Scenarios 6 & 8a: Seed Gen2 ($2.00 @ $1/M) -> disable cost -> evict cursor -> write zero-offset incomplete line then complete same-inode -> raise price to $10/M -> re-enable cost within 1s SWR TTL!
		wsDir, cfgDir, cacheDir, txPath, fc, _, costStateStore, _, catStore, _, _, makeSvc := newEnv(t, true, 1.0)
		var clockNano atomic.Int64
		clockNano.Store(time.Unix(1797210000, 0).UTC().UnixNano())
		clockFn := func() time.Time { return time.Unix(0, clockNano.Load()).UTC() }
		swr := app.NewSWRCoordinator(nil, clockFn)
		t.Cleanup(func() { _ = swr.Close(context.Background()) })

		_ = os.WriteFile(txPath, []byte(makeLine("m1", 1_000_000)), 0o600)
		svc := makeSvc(fc, swr, fc)
		svc.SetNowFn(clockFn)
		_, _ = svc.Render(context.Background(), makeReq("s-cal", wsDir, txPath))
		_ = os.WriteFile(txPath, []byte(makeLine("m2", 2_000_000)), 0o600)
		clockNano.Add(int64(65 * time.Second))
		_, _ = svc.Render(context.Background(), makeReq("s-cal", wsDir, txPath))

		// Disable cost, evict cursor, write partial line (offset=0 same inode) then complete line on same inode, and render off-cost!
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":false}}`), 0o600)
		_ = os.RemoveAll(filepath.Join(cacheDir, "buckets", "transcript"))
		f, _ := os.OpenFile(txPath, os.O_WRONLY|os.O_TRUNC, 0o600)
		_, _ = f.WriteString(`{"partial":`)
		_ = f.Close()
		clockNano.Add(int64(65 * time.Second))
		_, _ = svc.Render(context.Background(), makeReq("s-cal", wsDir, txPath))
		// Same inode now completes m2 + m3 (offset 0 -> full complete lines without inode replacement!).
		f2, _ := os.OpenFile(txPath, os.O_WRONLY|os.O_TRUNC, 0o600)
		_, _ = f2.WriteString(makeLine("m2", 2_000_000) + makeLine("m3", 1_000_000))
		_ = f2.Close()
		clockNano.Add(int64(65 * time.Second))
		_, _ = svc.Render(context.Background(), makeReq("s-cal", wsDir, txPath))

		// Raise catalog price to $10/M and re-enable cost ONLY 200ms later (INSIDE 1s SWR TTL, file unchanged!).
		_ = catStore.Save(pricing.Catalog{Models: map[string]pricing.ModelPrice{
			"claude-sonnet-4-5": {InputPer1M: 10.0, OutputPer1M: 0},
		}})
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600)
		clockNano.Add(int64(200 * time.Millisecond))
		if _, err := svc.Render(context.Background(), makeReq("s-cal", wsDir, txPath)); err != nil {
			t.Fatal(err)
		}
		// Zero-offset same-inode completion MUST NOT set UnanchoredSawRebuild -> re-enable calibrates to Gen2 and preserves locked $2 + $10 delta = $12!
		csAfterZeroOff, _ := costStateStore.Load("claude", "s-cal")
		if csAfterZeroOff.SourceGen != 2 || csAfterZeroOff.AccumulatedNano != 12_000_000_000 {
			t.Fatalf("Scenarios 6/8a/9 failed: gen=%d nano=%d, want gen=2 nano=12000000000", csAfterZeroOff.SourceGen, csAfterZeroOff.AccumulatedNano)
		}

		// Scenario 7 & 8b: Disable cost -> evict cursor -> scan offset>0 -> REAL file replacement (UnanchoredSawRebuild=true) -> re-enable within 1s SWR TTL -> promotes to Gen3 full recompute!
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":false}}`), 0o600)
		_ = os.RemoveAll(filepath.Join(cacheDir, "buckets", "transcript"))
		clockNano.Add(int64(65 * time.Second))
		_, _ = svc.Render(context.Background(), makeReq("s-cal", wsDir, txPath))
		// Real file replacement while off-cost (disk.Offset > 0 -> sets UnanchoredSawRebuild = true!).
		_ = os.WriteFile(txPath, []byte(makeLine("m-replaced", 500_000)), 0o600)
		clockNano.Add(int64(65 * time.Second))
		_, _ = svc.Render(context.Background(), makeReq("s-cal", wsDir, txPath))

		// Re-enable cost within 200ms (SWR 1s TTL!) -> MUST bypass unanchored cache, promote SourceGen to Gen3, and authorize full recompute ($5.00 = 500k * $10/M)!
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600)
		clockNano.Add(int64(200 * time.Millisecond))
		if _, err := svc.Render(context.Background(), makeReq("s-cal", wsDir, txPath)); err != nil {
			t.Fatal(err)
		}
		csAfterRep, _ := costStateStore.Load("claude", "s-cal")
		if csAfterRep.SourceGen < 3 || csAfterRep.AccumulatedNano != 5_000_000_000 {
			t.Fatalf("Scenarios 7/8b/9 real replacement failed: gen=%d nano=%d, want gen>=3 nano=5000000000", csAfterRep.SourceGen, csAfterRep.AccumulatedNano)
		}
	})

	t.Run("10_MidCollectionConfigReloadFalseToTrueRecalibratesBothDirectAndStaged", func(t *testing.T) {
		for _, staged := range []bool{false, true} {
			mode := "direct"
			if staged {
				mode = "staged"
			}
			t.Run(mode, func(t *testing.T) {
				wsDir, cfgDir, cacheDir, txPath, fc, _, costStateStore, _, _, _, _, makeSvc := newEnv(t, true, 1.0)
				// Seed Gen2 ($2.00) while cost enabled.
				_ = os.WriteFile(txPath, []byte(makeLine("m1", 1_000_000)), 0o600)
				svc := makeSvc(fc, nil, fc)
				_, _ = svc.Render(context.Background(), makeReq("s-mid", wsDir, txPath))
				_ = os.WriteFile(txPath, []byte(makeLine("m2", 2_000_000)), 0o600)
				_, _ = svc.Render(context.Background(), makeReq("s-mid", wsDir, txPath))

				// Disable cost, evict cursor, scan once off-cost (SourceGenUnanchored=true), then replace file (UnanchoredSawRebuild=true).
				_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":false}}`), 0o600)
				_ = os.RemoveAll(filepath.Join(cacheDir, "buckets", "transcript"))
				_, _ = svc.Render(context.Background(), makeReq("s-mid", wsDir, txPath))
				_ = os.WriteFile(txPath, []byte(makeLine("m-new", 4_000_000)), 0o600)

				// Install mid-collection barrier: Step 5 scans off-cost -> hook flips cost.enabled=true BEFORE Step 6!
				flipped := false
				svc.SetTestAfterCollectHook(func() {
					if !flipped {
						flipped = true
						_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600)
					}
				})
				if staged {
					prep, err := svc.PrepareRender(context.Background(), makeReq("s-mid", wsDir, txPath))
					if err != nil {
						t.Fatal(err)
					}
					prep.Commit()
				} else {
					if _, err := svc.Render(context.Background(), makeReq("s-mid", wsDir, txPath)); err != nil {
						t.Fatal(err)
					}
				}
				cs, ok := costStateStore.Load("claude", "s-mid")
				if !ok || cs.SourceGen < 3 || cs.AccumulatedNano != 4_000_000_000 {
					t.Fatalf("%s mid-collection false->true reload failed to recalibrate to Gen3 ($4): ok=%v gen=%d nano=%d", mode, ok, cs.SourceGen, cs.AccumulatedNano)
				}
			})
		}

		// Fail-closed defense-in-depth: if transcript state remains SourceGenUnanchored, CostResolver MUST refuse to commit.
		t.Run("fail_closed_unanchored", func(t *testing.T) {
			_, _, _, _, _, _, _, _, _, costResolver, _, _ := newEnv(t, true, 1.0)
			prof, _ := config.PresetProfile("full")
			on := true
			prof.Cost.Enabled = &on
			cand := costResolver.EvaluateReadOnly(&hud.CanonicalState{
				HostID:              "claude",
				SourceGen:           1,
				SourceGenUnanchored: true,
				Workspace:           hud.WorkspaceInfo{SessionID: "s-unanch"},
				ModelUsage:          map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}}},
			}, prof, time.Now())
			if cand.ShouldCommit {
				t.Fatalf("CostResolver must fail closed when SourceGenUnanchored == true")
			}
		})
	})
}
