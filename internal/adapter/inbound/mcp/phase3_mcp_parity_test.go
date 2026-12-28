package mcp_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/mcp"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func buildCodexReadJSONRPCWithAgentState(t *testing.T, id int, threadID string, hasCWD bool, cwd string, model string, agentState string) []byte {
	t.Helper()
	thread := map[string]any{
		"agent": map[string]any{"state": agentState},
		"model": map[string]any{"id": model, "display_name": model, "provider": "openai"},
		"usage": map[string]any{"context": map[string]any{"context_window_size": 200000, "used_tokens": 10000, "used_percentage": 5}},
	}
	if threadID != "" {
		thread["id"] = threadID
	}
	if hasCWD {
		thread["workspace"] = map[string]any{"cwd": cwd}
	}
	envelope := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "resources/read",
		"params": map[string]any{
			"uri": mcp.ResourceURI,
			"_meta": map[string]any{
				mcp.CodexStateMetaKey: map[string]any{
					"app":     map[string]any{"cli_version": "0.174.0", "display_mode": "standard"},
					"account": map[string]any{"rate_limits": []any{}},
					"config":  map[string]any{"statusline_items": []any{}},
					"thread":  thread,
				},
			},
		},
	}
	b, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("marshal rpc: %v", err)
	}
	return b
}

func buildCodexReadJSONRPC(t *testing.T, id int, threadID string, hasCWD bool, cwd string, model string) []byte {
	return buildCodexReadJSONRPCWithAgentState(t, id, threadID, hasCWD, cwd, model, "working")
}

func extractReadResultText(t *testing.T, rawResp []byte) string {
	t.Helper()
	var doc struct {
		Result struct {
			Contents []struct {
				Text string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(rawResp, &doc); err != nil {
		t.Fatalf("unmarshal rpc resp %q: %v", string(rawResp), err)
	}
	if doc.Error != nil {
		t.Fatalf("unexpected rpc error: %+v", doc.Error)
	}
	if len(doc.Result.Contents) == 0 {
		t.Fatalf("empty contents in resp: %s", string(rawResp))
	}
	return doc.Result.Contents[0].Text
}

func TestMCPValidEmptyNullWinsAndSurvivesControlledEvictionAndScopeSwitch(t *testing.T) {
	// Case 1: MaxCachedFrames=2; A(seq=1, WORKING) in flight, B(seq=2, "null") wins & commits,
	// then U & V evict T from frames (explicitly asserted!), then A completes -> 0 Commit(), returns "null".
	t.Run("1_valid_null_wins_commits_and_survives_controlled_eviction", func(t *testing.T) {
		aEntered := make(chan struct{})
		releaseA := make(chan struct{})
		uHoldEntered := make(chan struct{})
		releaseUHold := make(chan struct{})
		var aCommits, bCommits atomic.Int32

		render := &controlledDeferredRender{
			prepareFn: func(_ context.Context, req port.RenderRequest) (port.PreparedRender, error) {
				if strings.Contains(string(req.RawStdin), `"REQ-A"`) {
					close(aEntered)
					<-releaseA
					return port.PreparedRender{
						Output:        []byte(`{"type":"text","children":["WORKING"]}`),
						EmitSucceeded: true,
						Commit:        func() { aCommits.Add(1) },
					}, nil
				}
				if strings.Contains(string(req.RawStdin), `"REQ-B"`) {
					return port.PreparedRender{
						Output:        []byte("null"),
						EmitSucceeded: true,
						Commit:        func() { bCommits.Add(1) },
					}, nil
				}
				if strings.Contains(string(req.RawStdin), `"REQ-U-HOLD"`) {
					close(uHoldEntered)
					<-releaseUHold
					return port.PreparedRender{
						Output:        []byte(`{"type":"text","children":["U-HOLD"]}`),
						EmitSucceeded: true,
					}, nil
				}
				return port.PreparedRender{
					Output:        []byte(`{"type":"text","children":["OTHER"]}`),
					EmitSucceeded: true,
				}, nil
			},
			fallbackFn: func(_ port.RenderRequest) ([]byte, error) {
				return []byte(`{"type":"text","children":["FALLBACK-WORKING"]}`), nil
			},
		}

		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		var clockMu sync.Mutex
		nextClock := func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			now = now.Add(time.Millisecond)
			return now
		}

		srv := mcp.NewServer(mcp.Options{
			Render:          render,
			MaxInFlight:     4,
			MaxCachedFrames: 2,
			RenderTimeout:   2 * time.Second,
			NowFn:           nextClock,
		})

		aDone := make(chan string, 1)
		go func() {
			resp := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 1, "thr-T", true, "/ws/X", "REQ-A"))
			aDone <- extractReadResultText(t, resp)
		}()
		<-aEntered

		// B wins with legal "null" and MUST call Commit().
		respB := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 2, "thr-T", true, "/ws/X", "REQ-B"))
		if gotB := extractReadResultText(t, respB); gotB != "null" {
			close(releaseA)
			t.Fatalf("B got %q, want null", gotB)
		}
		if bCommits.Load() != 1 {
			close(releaseA)
			t.Fatalf("legal null winner B commits = %d, want 1", bCommits.Load())
		}

		// Fill MaxCachedFrames=2 with thr-U (pinned active) then thr-V so oldest thr-T is forced out of frames.
		_ = srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 3, "thr-U", true, "/ws/U", "REQ-U"))
		uHoldDone := make(chan struct{})
		go func() {
			_ = srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 30, "thr-U", true, "/ws/U", "REQ-U-HOLD"))
			close(uHoldDone)
		}()
		<-uHoldEntered

		_ = srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 4, "thr-V", true, "/ws/V", "REQ-V"))
		if mcp.HasCachedFrameForTest(srv, "thr-T") {
			close(releaseUHold)
			close(releaseA)
			t.Fatal("expected thr-T to be evicted from frames after thr-U and thr-V filled MaxCachedFrames=2")
		}
		close(releaseUHold)
		<-uHoldDone

		// Now release stale A(seq=1): MUST NOT commit and MUST return "null" (not WORKING / FALLBACK-WORKING).
		close(releaseA)
		gotA := <-aDone
		if gotA != "null" {
			t.Fatalf("stale A after eviction returned %q, want null", gotA)
		}
		if aCommits.Load() != 0 {
			t.Fatalf("stale A commits = %d, want 0", aCommits.Load())
		}
	})

	// Case 2: Same thread A(X, seq=1) in flight, B(X, seq=2, "null") wins, C(Y, seq=3) overwrites cache,
	// then A completes -> 0 Commit(), returns "null" (never reuses C's workspace Y frame or revives WORKING).
	t.Run("2_same_thread_scope_switch_X_to_Y_never_crosses_cache_or_revives_A", func(t *testing.T) {
		aEntered := make(chan struct{})
		releaseA := make(chan struct{})
		var aCommits atomic.Int32

		render := &controlledDeferredRender{
			prepareFn: func(_ context.Context, req port.RenderRequest) (port.PreparedRender, error) {
				if strings.Contains(string(req.RawStdin), `"REQ-A"`) {
					close(aEntered)
					<-releaseA
					return port.PreparedRender{
						Output:        []byte(`{"type":"text","children":["WORKING-X"]}`),
						EmitSucceeded: true,
						Commit:        func() { aCommits.Add(1) },
					}, nil
				}
				if strings.Contains(string(req.RawStdin), `"REQ-B"`) {
					return port.PreparedRender{Output: []byte("null"), EmitSucceeded: true}, nil
				}
				return port.PreparedRender{Output: []byte(`{"type":"text","children":["FRAME-Y"]}`), EmitSucceeded: true}, nil
			},
			fallbackFn: func(_ port.RenderRequest) ([]byte, error) {
				return []byte(`{"type":"text","children":["FALLBACK-X"]}`), nil
			},
		}

		srv := mcp.NewServer(mcp.Options{
			Render:          render,
			MaxInFlight:     4,
			MaxCachedFrames: 8,
			RenderTimeout:   2 * time.Second,
		})

		aDone := make(chan string, 1)
		go func() {
			resp := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 1, "thr-T", true, "/ws/X", "REQ-A"))
			aDone <- extractReadResultText(t, resp)
		}()
		<-aEntered

		respB := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 2, "thr-T", true, "/ws/X", "REQ-B"))
		if got := extractReadResultText(t, respB); got != "null" {
			close(releaseA)
			t.Fatalf("B got %q, want null", got)
		}
		respC := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 3, "thr-T", true, "/ws/Y", "REQ-C"))
		if got := extractReadResultText(t, respC); !strings.Contains(got, "FRAME-Y") {
			close(releaseA)
			t.Fatalf("C got %q, want FRAME-Y", got)
		}

		close(releaseA)
		gotA := <-aDone
		if gotA != "null" {
			t.Fatalf("stale A after scope switch X->Y returned %q, want null", gotA)
		}
		if aCommits.Load() != 0 {
			t.Fatalf("stale A commits = %d, want 0", aCommits.Load())
		}
	})
}

func TestMCPDegradeWindowRaceAndPoolFullWithEviction(t *testing.T) {
	// Case 3: Regular degrade window race: A(seq=1) enters blocked RenderFallback, B(seq=2) wins "null",
	// A's RenderFallback finishes with WORKING -> post-check discards it and returns "null".
	t.Run("3_regular_degrade_window_race_discards_stale_fallback", func(t *testing.T) {
		fbEntered := make(chan struct{})
		releaseFB := make(chan struct{})

		render := &controlledDeferredRender{
			prepareFn: func(_ context.Context, req port.RenderRequest) (port.PreparedRender, error) {
				if strings.Contains(string(req.RawStdin), `"REQ-A"`) {
					// Return invalid/empty to force A into degradeFrame immediately.
					return port.PreparedRender{Output: nil, EmitSucceeded: false}, nil
				}
				return port.PreparedRender{Output: []byte("null"), EmitSucceeded: true}, nil
			},
			fallbackFn: func(_ port.RenderRequest) ([]byte, error) {
				close(fbEntered)
				<-releaseFB
				return []byte(`{"type":"text","children":["WORKING-STALE"]}`), nil
			},
		}

		srv := mcp.NewServer(mcp.Options{
			Render:        render,
			MaxInFlight:   4,
			RenderTimeout: 2 * time.Second,
		})

		aDone := make(chan string, 1)
		go func() {
			resp := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 1, "thr-T", true, "/ws/X", "REQ-A"))
			aDone <- extractReadResultText(t, resp)
		}()
		<-fbEntered

		// B(seq=2) wins "null" while A is inside RenderFallback.
		respB := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 2, "thr-T", true, "/ws/X", "REQ-B"))
		if got := extractReadResultText(t, respB); got != "null" {
			close(releaseFB)
			t.Fatalf("B got %q, want null", got)
		}

		close(releaseFB)
		if gotA := <-aDone; gotA != "null" {
			t.Fatalf("degrade-race A returned %q, want null (must discard stale WORKING fallback)", gotA)
		}
	})

	// Case 4: Pool-full (MaxInFlight=1) + concurrent win + real frame eviction (MaxCachedFrames=1).
	t.Run("4_pool_full_plus_concurrent_null_win_plus_eviction_still_discards_stale_fallback", func(t *testing.T) {
		bEntered := make(chan struct{})
		releaseB := make(chan struct{})
		aFBEntered := make(chan struct{})
		releaseAFB := make(chan struct{})

		render := &controlledDeferredRender{
			prepareFn: func(_ context.Context, req port.RenderRequest) (port.PreparedRender, error) {
				if strings.Contains(string(req.RawStdin), `"REQ-B"`) {
					close(bEntered)
					<-releaseB
					return port.PreparedRender{Output: []byte("null"), EmitSucceeded: true}, nil
				}
				return port.PreparedRender{Output: []byte(`{"type":"text","children":["FRAME-U"]}`), EmitSucceeded: true}, nil
			},
			fallbackFn: func(_ port.RenderRequest) ([]byte, error) {
				close(aFBEntered)
				<-releaseAFB
				return []byte(`{"type":"text","children":["WORKING-POOLFULL"]}`), nil
			},
		}

		srv := mcp.NewServer(mcp.Options{
			Render:          render,
			MaxInFlight:     1,
			MaxCachedFrames: 1,
			RenderTimeout:   2 * time.Second,
		})

		// B occupies the single worker slot on thr-T.
		bDone := make(chan string, 1)
		go func() {
			resp := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 1, "thr-T", true, "/ws/X", "REQ-B"))
			bDone <- extractReadResultText(t, resp)
		}()
		<-bEntered

		// A arrives for thr-T while pool is full -> enters degradeFrame(reqSeq=0) and blocks in RenderFallback.
		aDone := make(chan string, 1)
		go func() {
			resp := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 2, "thr-T", true, "/ws/X", "REQ-A"))
			aDone <- extractReadResultText(t, resp)
		}()
		<-aFBEntered

		// Release B: B wins with "null" and frees the single worker slot.
		close(releaseB)
		if gotB := <-bDone; gotB != "null" {
			close(releaseAFB)
			t.Fatalf("B got %q, want null", gotB)
		}

		// Thread U now acquires the freed slot, wins, and evicts thr-T from MaxCachedFrames=1.
		respU := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 3, "thr-U", true, "/ws/U", "REQ-U"))
		if gotU := extractReadResultText(t, respU); !strings.Contains(gotU, "FRAME-U") {
			close(releaseAFB)
			t.Fatalf("U got %q, want FRAME-U", gotU)
		}
		if mcp.HasCachedFrameForTest(srv, "thr-T") {
			close(releaseAFB)
			t.Fatal("expected thr-T to be evicted from frames by thr-U under MaxCachedFrames=1")
		}

		// Release A's fallback: activeRefs kept winningSeq[thr-T] pinned -> post-check MUST discard WORKING and return "null"!
		close(releaseAFB)
		if gotA := <-aDone; gotA != "null" {
			t.Fatalf("pool-full A after B win + U eviction returned %q, want null", gotA)
		}
	})
}

func TestMCPMissingWorkspaceIsolationUnderNonEmptyBaseEnvPWDAndCustomNoLeak(t *testing.T) {
	// Case 5: BaseEnv["PWD"]="." -> missing thread.id workspaces A/B, missing workspace.cwd vs ".",
	// and "/tmp/repo " vs "/tmp/repo" stay strictly isolated without falling back to BaseEnv["PWD"].
	t.Run("5_missing_workspace_deletes_PWD_and_isolates_scopes", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		wsDot := filepath.Join(tmp, "dot-dir")
		wsSpace := filepath.Join(tmp, "repo ")
		wsNoSpace := filepath.Join(tmp, "repo")
		for _, d := range []string{cfgDir, wsDot, wsSpace, wsNoSpace} {
			_ = os.MkdirAll(d, 0o700)
		}
		// Global locale=en; wsDot locale=ja (must NOT be loaded when workspace.cwd is missing even with BaseEnv["PWD"]="."!).
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"locale":"en"}`), 0o600)
		_ = os.WriteFile(filepath.Join(wsDot, ".agent-hud.jsonc"), []byte(`{"locale":"ja"}`), 0o600)

		origWD, _ := os.Getwd()
		t.Cleanup(func() { _ = os.Chdir(origWD) })
		if err := os.Chdir(wsDot); err != nil {
			t.Fatal(err)
		}

		var mu sync.Mutex
		var seenReqs []port.RenderRequest
		tr, _ := i18n.NewEmbedTranslator("")
		cfgStore := jsonc.NewStore(cfgDir)
		cacheDir := filepath.Join(tmp, "cache")
		snapStore := cache.NewSessionSnapshotStore(cacheDir)
		realRender := app.NewRenderService(
			map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
			cfgStore, nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		realRender.SetNamedEmitter("uitree", uitree.NewEmitter())
		realRender.SetSessionSnapshotStore(snapStore)

		spyRender := &controlledDeferredRender{
			prepareFn: func(ctx context.Context, req port.RenderRequest) (port.PreparedRender, error) {
				mu.Lock()
				seenReqs = append(seenReqs, req)
				mu.Unlock()
				return realRender.PrepareRender(ctx, req)
			},
			fallbackFn: func(req port.RenderRequest) ([]byte, error) {
				mu.Lock()
				seenReqs = append(seenReqs, req)
				mu.Unlock()
				return realRender.RenderFallback(req)
			},
		}

		srv := mcp.NewServer(mcp.Options{
			Render:        spyRender,
			BaseEnv:       map[string]string{"HOME": tmp, "PWD": "."},
			MaxInFlight:   4,
			RenderTimeout: 2 * time.Second,
		})

		// Missing workspace.cwd -> effEnv MUST NOT have PWD, req.CWD == "", snapshot NoWorkspace == true, output English ("CONFIRM", NOT Japanese "承認待ち").
		respMissing := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPCWithAgentState(t, 1, "thr-no-ws", false, "", "GPT-5.4", "waiting"))
		txtMissing := extractReadResultText(t, respMissing)
		if strings.Contains(txtMissing, "承認待ち") {
			t.Fatalf("missing workspace.cwd read local .agent-hud.jsonc (ja): %s", txtMissing)
		}
		if !strings.Contains(txtMissing, "CONFIRM") {
			t.Fatalf("missing workspace.cwd expected global en 'CONFIRM': %s", txtMissing)
		}

		// Explicit workspace.cwd = "." -> DOES read wsDot ja!
		respDot := srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPCWithAgentState(t, 2, "thr-dot", true, ".", "GPT-5.4", "waiting"))
		txtDot := extractReadResultText(t, respDot)
		if !strings.Contains(txtDot, "承認待ち") {
			t.Fatalf("explicit cwd='.' expected wsDot ja '承認待ち': %s", txtDot)
		}

		// Trailing space "/tmp/repo " vs "/tmp/repo" preserved verbatim in RenderRequest.CWD!
		_ = srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 3, "", true, wsSpace, "GPT-5.4"))
		_ = srv.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 4, "", true, wsNoSpace, "GPT-5.4"))

		mu.Lock()
		defer mu.Unlock()
		if len(seenReqs) < 4 {
			t.Fatalf("expected >=4 captured requests, got %d", len(seenReqs))
		}
		if seenReqs[0].CWD != "" {
			t.Fatalf("missing workspace req.CWD = %q, want empty", seenReqs[0].CWD)
		}
		if _, hasPWD := seenReqs[0].Env["PWD"]; hasPWD {
			t.Fatalf("missing workspace must delete effEnv['PWD'], got %q", seenReqs[0].Env["PWD"])
		}
		if seenReqs[2].CWD != wsSpace {
			t.Fatalf("trailing-space req.CWD = %q, want %q", seenReqs[2].CWD, wsSpace)
		}
		if seenReqs[3].CWD != wsNoSpace {
			t.Fatalf("non-space req.CWD = %q, want %q", seenReqs[3].CWD, wsNoSpace)
		}

		snap, ok := snapStore.LoadLatest("codex", "thr-no-ws")
		if !ok || !snap.NoWorkspace {
			t.Fatalf("expected persisted snapshot with NoWorkspace=true, got ok=%v snap=%+v", ok, snap)
		}
	})

	// Case 6: Two MCP instances sharing cacheDir started in /project/A & /project/B with global custom:d (`pwd`)
	// receiving missing workspace.cwd MUST skip execution & cache reuse (zero /project/A leak).
	t.Run("6_missing_workspace_skips_custom_across_shared_cache_instances", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		projA := filepath.Join(tmp, "projectA")
		projB := filepath.Join(tmp, "projectB")
		for _, d := range []string{cfgDir, cacheDir, projA, projB} {
			_ = os.MkdirAll(d, 0o700)
		}
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{
			"layout": {
				"rows": [{"left": ["status", "model", "custom:d"]}]
			},
			"customSegments": {
				"d": {"command": "pwd", "label": "dir", "timeoutMs": 1000, "cacheTtlMs": 5000}
			}
		}`), 0o600)

		makeSrv := func(startDir string) *mcp.Server {
			cfgStore := jsonc.NewStore(cfgDir)
			fc := cache.NewFileCache(cacheDir)
			tr, _ := i18n.NewEmbedTranslator("")
			svc := app.NewRenderService(
				map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
				cfgStore, nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
			)
			svc.SetNamedEmitter("uitree", uitree.NewEmitter())
			svc.SetCustomSegmentRunner(custom.NewRunner(fc))
			return mcp.NewServer(mcp.Options{
				Render:        svc,
				BaseEnv:       map[string]string{"HOME": tmp, "PWD": startDir},
				RenderTimeout: 2 * time.Second,
			})
		}

		origWD, _ := os.Getwd()
		t.Cleanup(func() { _ = os.Chdir(origWD) })

		_ = os.Chdir(projA)
		srvA := makeSrv(projA)
		respA := srvA.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 1, "tA", false, "", "GPT-5.4"))
		txtA := extractReadResultText(t, respA)
		if strings.Contains(txtA, "projectA") {
			t.Fatalf("instance A missing workspace leaked projectA via custom:d: %s", txtA)
		}

		_ = os.Chdir(projB)
		srvB := makeSrv(projB)
		respB := srvB.HandleJSONRPC(context.Background(), buildCodexReadJSONRPC(t, 2, "tB", false, "", "GPT-5.4"))
		txtB := extractReadResultText(t, respB)
		if strings.Contains(txtB, "projectA") || strings.Contains(txtB, "projectB") {
			t.Fatalf("instance B missing workspace leaked project dir via custom:d: %s", txtB)
		}
	})
}
