package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/mcp"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type spyWriteLedger struct {
	records atomic.Int32
	flushes atomic.Int32
}

func (s *spyWriteLedger) RecordAndSummarize(_ string, usd float64, _ time.Time) (float64, float64, error) {
	s.records.Add(1)
	return usd, usd, nil
}
func (s *spyWriteLedger) Flush(_ time.Time) error {
	s.flushes.Add(1)
	return nil
}
func (s *spyWriteLedger) Summarize(_ time.Time) (float64, float64, int) {
	return 0, 0, 0
}

type spyQuotaStore struct {
	saves atomic.Int32
}

func (s *spyQuotaStore) Save(_ string, _ []hud.QuotaBucket, _ time.Time) error {
	s.saves.Add(1)
	return nil
}
func (s *spyQuotaStore) LoadFresh(_ string, _ time.Time) ([]hud.QuotaBucket, bool) { return nil, false }
func (s *spyQuotaStore) ListAll(_ time.Time) []port.ScopedQuotaSnapshot            { return nil }

type toggleBlockingCollector struct {
	block   atomic.Bool
	delay   time.Duration
	onEmit  func(st *hud.CanonicalState)
	started atomic.Int32
}

func (c *toggleBlockingCollector) Name() string         { return "git" }
func (c *toggleBlockingCollector) RequiredBy() []string { return []string{"git", "tools"} }
func (c *toggleBlockingCollector) Collect(_ context.Context, st *hud.CanonicalState) error {
	c.started.Add(1)
	if c.block.Load() {
		time.Sleep(c.delay)
	}
	if c.onEmit != nil {
		c.onEmit(st)
	} else {
		st.Git = &hud.GitInfo{Branch: "late-branch"}
	}
	return nil
}

func makeCodexReadReq(id any, threadID, cwd, model string, costUSD float64) string {
	stateObj := map[string]any{
		"app": map[string]any{"cli_version": "0.174.0", "display_mode": "standard"},
		"account": map[string]any{
			"rate_limits": []map[string]any{{
				"limit_id":      "codex",
				"primary_limit": map[string]any{"used_percent": 33, "window_minutes": 300},
			}},
		},
		"config": map[string]any{"statusline_items": []any{}},
		"thread": map[string]any{
			"id":    threadID,
			"agent": map[string]any{"state": "working"},
			"model": map[string]any{"id": "gpt-5.4", "display_name": model, "provider": "openai"},
			"workspace": map[string]any{
				"cwd": filepath.ToSlash(cwd),
			},
			"usage": map[string]any{
				"context": map[string]any{"used_tokens": 10000, "context_window_size": 100000, "used_percentage": 10},
				"cost":    map[string]any{"total_cost_usd": costUSD},
			},
		},
	}
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "resources/read",
		"params": map[string]any{
			"uri": mcp.ResourceURI,
			"_meta": map[string]any{
				mcp.CodexStateMetaKey: stateObj,
			},
		},
	}
	b, _ := json.Marshal(req)
	return string(b)
}

func extractUITreeText(t *testing.T, resp rpcResp) string {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected JSON-RPC error: %+v", resp.Error)
	}
	var readRes struct {
		Contents []struct {
			Text string `json:"text"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(resp.Result, &readRes); err != nil || len(readRes.Contents) != 1 {
		t.Fatalf("unexpected resources/read result: %s", string(resp.Result))
	}
	return readRes.Contents[0].Text
}

func TestMCPHardDeadlineBlocksLateWritesAndFullPoolDegradesImmediately(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
	cacheDir := filepath.Join(tmp, "cache")
	sessionSnap := cache.NewSessionSnapshotStore(cacheDir)
	ledger := &spyWriteLedger{}
	quotaSnap := &spyQuotaStore{}
	tr, _ := i18n.NewEmbedTranslator("")

	slowCol := &toggleBlockingCollector{delay: 1500 * time.Millisecond}
	slowCol.block.Store(true)

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
		cfgStore,
		[]port.Collector{slowCol},
		ledger,
		quotaSnap,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNamedEmitter("uitree", uitree.NewEmitter())
	svc.SetSessionSnapshotStore(sessionSnap)

	srv := mcp.NewServer(mcp.Options{
		Version: "2.0.0",
		Render:  svc,
		Ledger:  ledger,
		BaseEnv: map[string]string{"HOME": tmp, "PWD": tmp},
	})

	if mcp.DefaultRenderTimeout != 220*time.Millisecond {
		t.Fatalf("DefaultRenderTimeout = %v, want 220ms", mcp.DefaultRenderTimeout)
	}

	// Dispatch 3 concurrent resources/read requests:
	// - First 2 occupy bounded pool (maxInFlight=2) and return degraded non-null UiTree in <= 250ms.
	// - 3rd sees full pool and degrades IMMEDIATELY without waiting for a slot!
	type callResult struct {
		idx     int
		elapsed time.Duration
		text    string
	}
	results := make([]callResult, 3)
	var wg sync.WaitGroup
	// Barrier to ensure first 2 acquire pool slots before 3rd hits full pool.
	for i := 0; i < 3; i++ {
		if i == 2 {
			time.Sleep(30 * time.Millisecond)
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			reqLine := makeCodexReadReq(idx+1, fmt.Sprintf("thr-%d", idx+1), tmp, "GPT-5.4", 0.50)
			start := time.Now()
			respBytes := srv.HandleJSONRPC(context.Background(), []byte(reqLine))
			elapsed := time.Since(start)
			var r rpcResp
			if err := json.Unmarshal(respBytes, &r); err != nil {
				t.Errorf("req %d invalid JSON-RPC resp: %v (%s)", idx, err, string(respBytes))
				return
			}
			results[idx] = callResult{
				idx:     idx,
				elapsed: elapsed,
				text:    extractUITreeText(t, r),
			}
		}(i)
	}
	wg.Wait()

	for i, res := range results {
		if res.text == "" || res.text == "null" || !json.Valid([]byte(res.text)) {
			t.Fatalf("req %d returned null/invalid UiTree: %q", i, res.text)
		}
		if !strings.Contains(res.text, "GPT-5.4") {
			t.Fatalf("req %d fallback UiTree missing GPT-5.4: %s", i, res.text)
		}
		if res.elapsed > 280*time.Millisecond {
			t.Fatalf("req %d took %v, expected <= 250ms hard deadline (+30ms scheduling slack)", i, res.elapsed)
		}
	}
	// 3rd request (full pool) MUST degrade immediately (< 80ms, far faster than 220ms deadline).
	if results[2].elapsed > 80*time.Millisecond {
		t.Fatalf("3rd request (full pool) took %v, expected immediate degrade (<80ms)", results[2].elapsed)
	}

	// Wait 1600ms for the abandoned 1500ms slow workers to complete -> MUST produce ZERO late writes!
	time.Sleep(1600 * time.Millisecond)

	if ledger.records.Load() != 0 {
		t.Fatalf("abandoned slow tasks performed %d late ledger RecordAndSummarize writes, want 0", ledger.records.Load())
	}
	if quotaSnap.saves.Load() != 0 {
		t.Fatalf("abandoned slow tasks performed %d late quota snapshot writes, want 0", quotaSnap.saves.Load())
	}
	if snaps := sessionSnap.List(time.Now()); len(snaps) != 0 {
		t.Fatalf("abandoned slow tasks persisted %d late session snapshots, want 0", len(snaps))
	}
}

func TestMCPFallbackFrameRespectsActivityExpiry(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
	tr, _ := i18n.NewEmbedTranslator("")

	now := time.Unix(103, 0).UTC() // T=103s
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	col := &toggleBlockingCollector{
		delay: 1000 * time.Millisecond,
		onEmit: func(st *hud.CanonicalState) {
			st.Tools = []hud.ToolChip{{
				ID:                "t-exp",
				Name:              "Bash",
				Running:           false,
				CompletedAtUnixMs: 100_000, // expires at 105_000ms (retention=5s)
				Category:          "tool",
			}}
			st.Activity = &hud.ActivitySummary{ToolsCompleted: 1}
		},
	}
	col.block.Store(false)

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
		cfgStore,
		[]port.Collector{col},
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNamedEmitter("uitree", uitree.NewEmitter())
	svc.SetNowFn(clock)

	srv := mcp.NewServer(mcp.Options{
		Version: "2.0.0",
		Render:  svc,
		BaseEnv: map[string]string{"HOME": tmp, "PWD": tmp},
		NowFn:   clock,
	})

	reqLine := makeCodexReadReq(1, "thr-exp", tmp, "GPT-5.4", 0.10)

	// 1. T=103s (fast): succeeds and caches valid frame containing "✓ Bash" with FrameExpiresAtUnixMs == 105000.
	var r1 rpcResp
	_ = json.Unmarshal(srv.HandleJSONRPC(context.Background(), []byte(reqLine)), &r1)
	text1 := extractUITreeText(t, r1)
	if !strings.Contains(text1, "Bash") {
		t.Fatalf("T=103s expected Bash chip in cached frame, got: %s", text1)
	}

	// 2. Enable blocking collector, stay at T=104s (< 105000ms) -> timeout returns cached frame (still has Bash).
	col.block.Store(true)
	mu.Lock()
	now = time.Unix(104, 0).UTC()
	mu.Unlock()
	var r2 rpcResp
	_ = json.Unmarshal(srv.HandleJSONRPC(context.Background(), []byte(reqLine)), &r2)
	text2 := extractUITreeText(t, r2)
	if !strings.Contains(text2, "Bash") {
		t.Fatalf("T=104s (before expiry) timeout fallback should reuse valid cached frame with Bash, got: %s", text2)
	}

	// 3. Advance time to T=106s (> 105000ms) -> timeout MUST NOT replay expired Bash chip, rebuilds clean stdin frame!
	mu.Lock()
	now = time.Unix(106, 0).UTC()
	mu.Unlock()
	var r3 rpcResp
	_ = json.Unmarshal(srv.HandleJSONRPC(context.Background(), []byte(reqLine)), &r3)
	text3 := extractUITreeText(t, r3)
	if strings.Contains(text3, "Bash") {
		t.Fatalf("T=106s (past FrameExpiresAtUnixMs) fallback replayed expired Bash chip: %s", text3)
	}
	if !strings.Contains(text3, "GPT-5.4") {
		t.Fatalf("T=106s clean stdin fallback missing GPT-5.4: %s", text3)
	}
}

func TestMCPEOFShutdownCompletesWithin500msUnderLedgerLockContention(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgStore := jsonc.NewStore(cfgDir)
	cacheDir := filepath.Join(tmp, "cache")
	tr, _ := i18n.NewEmbedTranslator("")

	ledger := cache.NewCostLedger(cacheDir)
	ledger.SetInMemoryHotPath(true)
	costState := cache.NewCostStateStore(cacheDir)
	catStore := pricing.NewCatalogStore(cacheDir)
	costResolver := app.NewCostResolver(catStore, costState, ledger)
	diskSnap := cache.NewSessionSnapshotStore(cacheDir)
	asyncSnap := cache.NewAsyncSessionSnapshotStore(diskSnap, time.Now)
	commitQueue := app.NewAsyncCommitQueue(context.Background(), 64)
	t.Cleanup(func() {
		drainCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = commitQueue.FlushContext(drainCtx)
		_ = asyncSnap.Close(drainCtx)
		_ = ledger.FlushContext(drainCtx)
	})

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
		cfgStore,
		nil,
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNamedEmitter("uitree", uitree.NewEmitter())
	svc.SetSessionSnapshotStore(asyncSnap)
	svc.SetCostResolver(costResolver)
	svc.SetCommitQueue(commitQueue)

	// Hold external daily-cost-v2.json.lock for the entire test to simulate severe lock contention.
	lockPath := filepath.Join(cacheDir, "daily-cost-v2.json.lock")
	unlock, err := paths.AcquireFileLock(lockPath, 10*time.Second, time.Second)
	if err != nil {
		t.Fatalf("acquire external ledger lock: %v", err)
	}
	defer unlock()

	srv := mcp.NewServer(mcp.Options{
		Version:       "2.0.0",
		Render:        svc,
		Ledger:        ledger,
		QueueFlushers: []port.Flusher{commitQueue, asyncSnap},
		BaseEnv:       map[string]string{"HOME": tmp, "PWD": tmp},
	})

	var reqs strings.Builder
	for i := 1; i <= 10; i++ {
		reqs.WriteString(makeCodexReadReq(i, "thr-eof", tmp, "GPT-5.4", float64(i)*0.10))
		reqs.WriteByte('\n')
	}

	var stdout bytes.Buffer
	start := time.Now()
	if err := srv.Serve(context.Background(), strings.NewReader(reqs.String()), &stdout); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("10 polls + EOF shutdown under ledger lock contention took %v, want <= 500ms", elapsed)
	}

	resps := decodeLines(t, stdout.Bytes())
	if len(resps) != 10 {
		t.Fatalf("got %d responses, want 10", len(resps))
	}
	// Accepted async session snapshot MUST be flushed to disk on EOF.
	if _, ok := diskSnap.LoadLatest("codex", "thr-eof"); !ok {
		t.Fatalf("expected accepted session snapshot for thr-eof to be flushed on EOF")
	}
	// Outbox MUST be persisted in CostState on disk while daily-cost-v2.json.lock remained contended.
	st, ok := costState.Load("codex", "thr-eof")
	if !ok || len(st.PendingLedgerCommits) == 0 {
		t.Fatalf("expected CostState Outbox persisted under daily-cost-v2 lock contention, got ok=%v pending=%d", ok, len(st.PendingLedgerCommits))
	}
}
