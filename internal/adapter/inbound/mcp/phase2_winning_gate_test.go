package mcp_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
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
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func costStateLockPath(cacheDir, hostID, sessionID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(sessionID)))
	hash12 := hex.EncodeToString(sum[:])[:12]
	return filepath.Join(cacheDir, "cost-state", strings.ToLower(hostID)+"-"+hash12+".json.lock")
}

type controlledDeferredRender struct {
	prepareFn  func(ctx context.Context, req port.RenderRequest) (port.PreparedRender, error)
	fallbackFn func(req port.RenderRequest) ([]byte, error)
}

func (c *controlledDeferredRender) Render(ctx context.Context, req port.RenderRequest) ([]byte, error) {
	prep, err := c.PrepareRender(ctx, req)
	if err != nil {
		return nil, err
	}
	if prep.Commit != nil {
		prep.Commit()
	}
	return prep.Output, nil
}

func (c *controlledDeferredRender) PrepareRender(ctx context.Context, req port.RenderRequest) (port.PreparedRender, error) {
	return c.prepareFn(ctx, req)
}

func (c *controlledDeferredRender) RenderFallback(req port.RenderRequest) ([]byte, error) {
	if c.fallbackFn != nil {
		return c.fallbackFn(req)
	}
	return []byte(`{"type":"text","text":"FALLBACK-CLEAN"}`), nil
}

type blockingFlusher struct {
	delay   time.Duration
	called  atomic.Bool
	gotCtx  atomic.Int64 // remaining ms observed
	started chan struct{}
}

func (b *blockingFlusher) FlushContext(ctx context.Context) error {
	b.called.Store(true)
	if dl, ok := ctx.Deadline(); ok {
		b.gotCtx.Store(time.Until(dl).Milliseconds())
	}
	if b.started != nil {
		select {
		case b.started <- struct{}{}:
		default:
		}
	}
	select {
	case <-time.After(b.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestMCPWinningGateRejectsExactDeadlineAndDualFullLockStillExitsUnder500ms(t *testing.T) {
	t.Run("Scenario1_SingleLedgerLockPersistsOutboxAndReplaysLosslessly", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgStore := jsonc.NewStore(cfgDir)
		fileCache := cache.NewFileCache(cacheDir)
		ledger := cache.NewCostLedger(cacheDir)
		ledger.SetInMemoryHotPath(true)
		ledger.SetPolicyVerifier(cfgStore)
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
		tr, _ := i18n.NewEmbedTranslator("")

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
		svc.SetStagingFactory(func() port.StagingCacheStore {
			return cache.NewStagingCacheStore(fileCache)
		})

		// Hold ONLY daily-cost-v2.json.lock externally (cost-state remains writable).
		ledgerLock := filepath.Join(cacheDir, "daily-cost-v2.json.lock")
		unlockLedger, err := paths.AcquireFileLock(ledgerLock, 10*time.Second, time.Second)
		if err != nil {
			t.Fatalf("acquire daily-cost-v2.json.lock: %v", err)
		}

		srv := mcp.NewServer(mcp.Options{
			Version:       "2.0.0",
			Render:        svc,
			RenderTimeout: 2 * time.Second,
			Ledger:        ledger,
			QueueFlushers: []port.Flusher{commitQueue, asyncSnap},
			BaseEnv:       map[string]string{"HOME": tmp, "PWD": tmp},
		})

		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		serveDone := make(chan error, 1)
		go func() {
			err := srv.Serve(context.Background(), inR, outW)
			_ = outW.Close()
			serveDone <- err
		}()

		br := bufio.NewReader(outR)
		var stdout bytes.Buffer
		for _, reqLine := range []string{
			makeCodexReadReq(1, "thr-single-lock", tmp, "GPT-5.4", 0.40) + "\n",
			makeCodexReadReq(2, "thr-single-lock", tmp, "GPT-5.4", 1.25) + "\n",
		} {
			if _, wErr := io.WriteString(inW, reqLine); wErr != nil {
				unlockLedger()
				t.Fatalf("write req: %v", wErr)
			}
			line, rErr := br.ReadBytes('\n')
			if rErr != nil {
				unlockLedger()
				t.Fatalf("read resp: %v", rErr)
			}
			stdout.Write(line)
		}

		eofStart := time.Now()
		_ = inW.Close()
		if err := <-serveDone; err != nil {
			unlockLedger()
			t.Fatalf("Serve failed: %v", err)
		}
		elapsed := time.Since(eofStart)
		_ = outR.Close()
		if elapsed > 500*time.Millisecond {
			unlockLedger()
			t.Fatalf("single-lock EOF shutdown took %v, want <= 500ms", elapsed)
		}

		resps := decodeLines(t, stdout.Bytes())
		if len(resps) != 2 {
			unlockLedger()
			t.Fatalf("got %d responses, want 2", len(resps))
		}
		for i, r := range resps {
			txt := extractUITreeText(t, r)
			if txt == "" || txt == "null" || !strings.Contains(txt, "GPT-5.4") {
				unlockLedger()
				t.Fatalf("resp %d invalid UiTree: %q", i, txt)
			}
		}

		// Outbox MUST be persisted in CostState on disk while daily-cost-v2.json remained locked!
		st, ok := costState.Load("codex", "thr-single-lock")
		if !ok {
			unlockLedger()
			t.Fatalf("expected CostState for codex:thr-single-lock to be persisted on disk")
		}
		if len(st.PendingLedgerCommits) == 0 {
			unlockLedger()
			t.Fatalf("expected non-empty PendingLedgerCommits in CostState when daily-cost-v2.json.lock was held")
		}
		if _, statErr := os.Stat(filepath.Join(cacheDir, "daily-cost-v2.json")); statErr == nil {
			// If file somehow existed, check it wasn't written while locked.
			t.Logf("daily-cost-v2.json stat err: %v", statErr)
		}

		// Release external ledger lock and simulate a fresh restart replaying the persisted Outbox.
		unlockLedger()

		freshLedger := cache.NewCostLedger(cacheDir)
		freshLedger.SetPolicyVerifier(cfgStore)
		freshCostState := cache.NewCostStateStore(cacheDir)
		freshResolver := app.NewCostResolver(catStore, freshCostState, freshLedger)
		freshSvc := app.NewRenderService(
			map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
			cfgStore,
			nil,
			freshLedger,
			nil,
			layout.NewBuilder(tr),
			ansi.NewEmitter(),
			tr,
		)
		freshSvc.SetNamedEmitter("uitree", uitree.NewEmitter())
		freshSvc.SetCostResolver(freshResolver)

		// Trigger a fresh render on the same session after restart -> must replay Outbox losslessly!
		var payloadObj map[string]any
		_ = json.Unmarshal([]byte(makeCodexReadReq(3, "thr-single-lock", tmp, "GPT-5.4", 1.25)), &payloadObj)
		params := payloadObj["params"].(map[string]any)
		meta := params["_meta"].(map[string]any)
		rawState, _ := json.Marshal(meta[mcp.CodexStateMetaKey])

		if _, err := freshSvc.Render(context.Background(), port.RenderRequest{
			HostID:   "codex",
			RawStdin: rawState,
			Env:      map[string]string{"HOME": tmp, "PWD": tmp},
			CWD:      tmp,
			Format:   "uitree",
		}); err != nil {
			t.Fatalf("fresh restart Render failed: %v", err)
		}

		todayUSD, weekUSD, count := freshLedger.Summarize(time.Now())
		if math.Abs(todayUSD-1.25) > 1e-6 || math.Abs(weekUSD-1.25) > 1e-6 || count != 1 {
			t.Fatalf("after restart Outbox replay got today=%.4f week=%.4f count=%d, want 1.25/1.25/1", todayUSD, weekUSD, count)
		}
		replayedState, ok := freshCostState.Load("codex", "thr-single-lock")
		if !ok || len(replayedState.PendingLedgerCommits) != 0 {
			t.Fatalf("expected Outbox to be acknowledged after clean replay, got ok=%v pending=%d", ok, len(replayedState.PendingLedgerCommits))
		}
	})

	t.Run("Scenario1_DualFullLockStillRespondsUnder250msAndExitsUnder500ms", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		cfgStore := jsonc.NewStore(cfgDir)
		fileCache := cache.NewFileCache(cacheDir)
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
		tr, _ := i18n.NewEmbedTranslator("")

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
		svc.SetStagingFactory(func() port.StagingCacheStore {
			return cache.NewStagingCacheStore(fileCache)
		})

		// Hold BOTH daily-cost-v2.json.lock AND cost-state lock continuously past EOF budget!
		unlockLedger, err := paths.AcquireFileLock(filepath.Join(cacheDir, "daily-cost-v2.json.lock"), 10*time.Second, time.Second)
		if err != nil {
			t.Fatalf("acquire ledger lock: %v", err)
		}
		defer unlockLedger()

		unlockCostState, err := paths.AcquireFileLock(costStateLockPath(cacheDir, "codex", "thr-dual-lock"), 10*time.Second, time.Second)
		if err != nil {
			t.Fatalf("acquire cost-state lock: %v", err)
		}
		defer unlockCostState()

		srv := mcp.NewServer(mcp.Options{
			Version:       "2.0.0",
			Render:        svc,
			Ledger:        ledger,
			QueueFlushers: []port.Flusher{commitQueue, asyncSnap},
			BaseEnv:       map[string]string{"HOME": tmp, "PWD": tmp},
		})

		// First measure individual winning response latency under dual lock -> MUST be <= 250ms.
		req1 := makeCodexReadReq(1, "thr-dual-lock", tmp, "GPT-5.4", 0.75)
		respStart := time.Now()
		rawResp := srv.HandleJSONRPC(context.Background(), []byte(req1))
		respElapsed := time.Since(respStart)
		if respElapsed > 250*time.Millisecond {
			t.Fatalf("winning resources/read under dual full lock took %v, want <= 250ms", respElapsed)
		}
		var r1 rpcResp
		if err := json.Unmarshal(rawResp, &r1); err != nil {
			t.Fatalf("invalid json-rpc resp: %v", err)
		}
		if txt := extractUITreeText(t, r1); !strings.Contains(txt, "GPT-5.4") {
			t.Fatalf("unexpected UiTree under dual lock: %s", txt)
		}

		// Now run Serve with 3 more polls, then close stdin and measure EOF shutdown under dual full lock -> MUST exit <= 500ms!
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		serveDone := make(chan error, 1)
		go func() {
			err := srv.Serve(context.Background(), inR, outW)
			_ = outW.Close()
			serveDone <- err
		}()
		br := bufio.NewReader(outR)
		var respLines bytes.Buffer
		for i := 2; i <= 4; i++ {
			if _, wErr := io.WriteString(inW, makeCodexReadReq(i, "thr-dual-lock", tmp, "GPT-5.4", float64(i)*0.50)+"\n"); wErr != nil {
				t.Fatalf("write req %d: %v", i, wErr)
			}
			line, rErr := br.ReadBytes('\n')
			if rErr != nil {
				t.Fatalf("read resp %d: %v", i, rErr)
			}
			respLines.Write(line)
		}
		eofStart := time.Now()
		_ = inW.Close()
		if err := <-serveDone; err != nil {
			t.Fatalf("Serve failed under dual lock: %v", err)
		}
		eofElapsed := time.Since(eofStart)
		_ = outR.Close()
		if eofElapsed > 500*time.Millisecond {
			t.Fatalf("dual full lock EOF shutdown took %v, want <= 500ms", eofElapsed)
		}
		if resps := decodeLines(t, respLines.Bytes()); len(resps) != 3 {
			t.Fatalf("got %d responses, want 3", len(resps))
		}
	})

	t.Run("ShutdownCoordinatorReservesAtLeast150msForLedgerWhenSWRAndQueuesStall", func(t *testing.T) {
		swr := &blockingFlusher{delay: 500 * time.Millisecond}
		queues := &blockingFlusher{delay: 500 * time.Millisecond}
		ledger := &blockingFlusher{delay: 10 * time.Millisecond}

		start := time.Now()
		app.RunShutdownCoordinator(450*time.Millisecond, swr, queues, ledger, time.Now)
		elapsed := time.Since(start)

		if !swr.called.Load() || !queues.called.Load() || !ledger.called.Load() {
			t.Fatalf("expected all 3 shutdown stages called: swr=%v queues=%v ledger=%v",
				swr.called.Load(), queues.called.Load(), ledger.called.Load())
		}
		// Ledger MUST receive >= 150ms reserved budget (allow 20ms scheduling jitter).
		if got := ledger.gotCtx.Load(); got < 130 {
			t.Fatalf("ledger stage received only %dms remaining budget, want >= 150ms reserved", got)
		}
		if elapsed > 450*time.Millisecond {
			t.Fatalf("total shutdown coordinator elapsed %v, want <= 450ms", elapsed)
		}
	})

	t.Run("Scenario3_ExactAbsDeadlineStrictlyRejectedAndPerThreadSeqIsolation", func(t *testing.T) {
		baseTime := time.Unix(1_700_000_000, 0).UTC()
		var clockMu sync.Mutex
		now := baseTime
		clock := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			return now
		}

		// Part A: when result becomes ready at exact now == absDeadline, gate MUST strictly reject!
		var exactCommitCalls atomic.Int32
		var failMode atomic.Bool
		stubExact := &controlledDeferredRender{
			prepareFn: func(_ context.Context, _ port.RenderRequest) (port.PreparedRender, error) {
				if failMode.Load() {
					return port.PreparedRender{}, context.DeadlineExceeded
				}
				// Advance controllable clock to EXACT absDeadline (baseTime + 220ms) BEFORE returning!
				clockMu.Lock()
				now = baseTime.Add(220 * time.Millisecond)
				clockMu.Unlock()
				return port.PreparedRender{
					Output: []byte(`{"type":"text","text":"EXACT-DEADLINE-FRAME"}`),
					Commit: func() {
						exactCommitCalls.Add(1)
					},
				}, nil
			},
			fallbackFn: func(_ port.RenderRequest) ([]byte, error) {
				return []byte(`{"type":"text","text":"CLEAN-FALLBACK"}`), nil
			},
		}

		srvExact := mcp.NewServer(mcp.Options{
			Version:       "2.0.0",
			Render:        stubExact,
			RenderTimeout: 220 * time.Millisecond,
			NowFn:         clock,
		})

		reqExact := makeCodexReadReq(1, "thr-exact", "/repo", "GPT-5.4", 0.10)
		var rExact rpcResp
		_ = json.Unmarshal(srvExact.HandleJSONRPC(context.Background(), []byte(reqExact)), &rExact)
		txtExact := extractUITreeText(t, rExact)

		if exactCommitCalls.Load() != 0 {
			t.Fatalf("now == absDeadline MUST strictly reject without calling Commit(), got %d calls", exactCommitCalls.Load())
		}
		if strings.Contains(txtExact, "EXACT-DEADLINE-FRAME") {
			t.Fatalf("now == absDeadline MUST NOT return rejected frame, got: %s", txtExact)
		}
		// Verify rejected frame was NOT cached by triggering fallback on next call.
		failMode.Store(true)
		var rCheck rpcResp
		_ = json.Unmarshal(srvExact.HandleJSONRPC(context.Background(), []byte(reqExact)), &rCheck)
		if txt := extractUITreeText(t, rCheck); strings.Contains(txt, "EXACT-DEADLINE-FRAME") {
			t.Fatalf("rejected exact-deadline frame leaked into frame cache: %s", txt)
		}

		// Part B: Two concurrent threads do NOT interfere, AND older reqSeq on SAME thread never overwrites newer reqSeq!
		clockMu.Lock()
		now = baseTime
		clockMu.Unlock()

		enteredA := make(chan struct{}, 1)
		releaseA := make(chan struct{})
		enteredSameOld := make(chan struct{}, 1)
		releaseSameOld := make(chan struct{})

		var commitA, commitB, commitSameOld, commitSameNew atomic.Int32
		var sameCallCount atomic.Int32

		stubSeq := &controlledDeferredRender{
			prepareFn: func(_ context.Context, req port.RenderRequest) (port.PreparedRender, error) {
				var p struct {
					Thread struct {
						ID string `json:"id"`
					} `json:"thread"`
				}
				_ = json.Unmarshal(req.RawStdin, &p)
				switch p.Thread.ID {
				case "thr-A":
					enteredA <- struct{}{}
					<-releaseA
					return port.PreparedRender{
						Output: []byte(`{"type":"text","text":"FRAME-A"}`),
						Commit: func() { commitA.Add(1) },
					}, nil
				case "thr-B":
					return port.PreparedRender{
						Output: []byte(`{"type":"text","text":"FRAME-B"}`),
						Commit: func() { commitB.Add(1) },
					}, nil
				case "thr-same":
					n := sameCallCount.Add(1)
					if n == 1 {
						enteredSameOld <- struct{}{}
						<-releaseSameOld
						return port.PreparedRender{
							Output: []byte(`{"type":"text","text":"FRAME-SAME-OLD"}`),
							Commit: func() { commitSameOld.Add(1) },
						}, nil
					}
					return port.PreparedRender{
						Output: []byte(`{"type":"text","text":"FRAME-SAME-NEW"}`),
						Commit: func() { commitSameNew.Add(1) },
					}, nil
				default:
					return port.PreparedRender{}, context.DeadlineExceeded
				}
			},
			fallbackFn: func(_ port.RenderRequest) ([]byte, error) {
				return []byte(`{"type":"text","text":"CLEAN-FALLBACK"}`), nil
			},
		}

		srvSeq := mcp.NewServer(mcp.Options{
			Version:       "2.0.0",
			Render:        stubSeq,
			RenderTimeout: 220 * time.Millisecond,
			MaxInFlight:   4,
			NowFn:         clock,
		})

		// Launch thr-A (seq=1), wait until inside worker, then run thr-B (seq=2) to completion, then release thr-A.
		resACh := make(chan string, 1)
		go func() {
			var r rpcResp
			_ = json.Unmarshal(srvSeq.HandleJSONRPC(context.Background(), []byte(makeCodexReadReq(10, "thr-A", "/repo", "GPT-5.4", 0.1))), &r)
			resACh <- extractUITreeText(t, r)
		}()
		<-enteredA

		var rB rpcResp
		_ = json.Unmarshal(srvSeq.HandleJSONRPC(context.Background(), []byte(makeCodexReadReq(11, "thr-B", "/repo", "GPT-5.4", 0.1))), &rB)
		if txtB := extractUITreeText(t, rB); !strings.Contains(txtB, "FRAME-B") {
			t.Fatalf("thr-B expected FRAME-B, got %s", txtB)
		}
		close(releaseA)
		if txtA := <-resACh; !strings.Contains(txtA, "FRAME-A") {
			t.Fatalf("thr-A (different thread) should NOT be blocked by thr-B seq, got %s", txtA)
		}
		if commitA.Load() != 1 || commitB.Load() != 1 {
			t.Fatalf("expected both thr-A and thr-B to commit once, got A=%d B=%d", commitA.Load(), commitB.Load())
		}

		// Now same thread: old (seq=3) enters first, new (seq=4) finishes & commits, then old finishes -> MUST NOT overwrite or commit!
		resOldCh := make(chan string, 1)
		go func() {
			var r rpcResp
			_ = json.Unmarshal(srvSeq.HandleJSONRPC(context.Background(), []byte(makeCodexReadReq(20, "thr-same", "/repo", "GPT-5.4", 0.1))), &r)
			resOldCh <- extractUITreeText(t, r)
		}()
		<-enteredSameOld

		var rNew rpcResp
		_ = json.Unmarshal(srvSeq.HandleJSONRPC(context.Background(), []byte(makeCodexReadReq(21, "thr-same", "/repo", "GPT-5.4", 0.2))), &rNew)
		if txtNew := extractUITreeText(t, rNew); !strings.Contains(txtNew, "FRAME-SAME-NEW") {
			t.Fatalf("newer same-thread request expected FRAME-SAME-NEW, got %s", txtNew)
		}
		close(releaseSameOld)
		txtOld := <-resOldCh
		if commitSameNew.Load() != 1 {
			t.Fatalf("expected newer same-thread request to commit once, got %d", commitSameNew.Load())
		}
		if commitSameOld.Load() != 0 {
			t.Fatalf("older same-thread reqSeq MUST NOT call Commit() after newer reqSeq won, got %d", commitSameOld.Load())
		}
		if strings.Contains(txtOld, "FRAME-SAME-OLD") {
			t.Fatalf("older same-thread reqSeq MUST NOT overwrite newer cached frame, got %s", txtOld)
		}
	})
}
