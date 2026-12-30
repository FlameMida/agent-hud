package daemon_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

var daemonAnsiRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]|\x1b\]8;;[^\x07]*\x07`)

func newTestDaemonEnv(t *testing.T) (sockPath, cacheDir, cfgDir string, renderSvc *app.RenderService, ledger *cache.CostLedger) {
	t.Helper()
	tmp := t.TempDir()
	if runtime.GOOS == "windows" {
		sockPath = fmt.Sprintf(`\\.\pipe\ahd-%d-%d`, os.Getpid(), time.Now().UnixNano())
		cacheDir = filepath.Join(tmp, "cache")
	} else {
		// Keep temp socket path short for macOS sun_path (<104B) and inside cacheDir so
		// stale-socket recovery exercises proven cache-isolated ownership.
		sockDir, err := os.MkdirTemp("/tmp", "ahd-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		cacheDir = filepath.Join(sockDir, "c")
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			t.Fatal(err)
		}
		sockPath = filepath.Join(cacheDir, "d.sock")
	}

	cfgDir = filepath.Join(tmp, "cfg")
	fileCache := cache.NewFileCache(cacheDir)
	ledger = cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	cfgStore := jsonc.NewStore(cfgDir)
	tr, _ := i18n.NewEmbedTranslator("")

	renderSvc = app.NewRenderService(
		map[string]port.HostNormalizer{"pi": pi.NewNormalizer()},
		cfgStore,
		nil,
		ledger,
		quotaSnap,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	renderSvc.SetCustomSegmentRunner(custom.NewRunner(fileCache))
	return sockPath, cacheDir, cfgDir, renderSvc, ledger
}

func dialAndRoundTrip(t *testing.T, sockPath string, req map[string]any) map[string]any {
	t.Helper()
	conn, err := daemon.Dial(context.Background(), sockPath, time.Second)
	if err != nil {
		t.Fatalf("dial %s: %v", sockPath, err)
	}
	defer func() { _ = conn.Close() }()
	return connRoundTrip(t, conn, req)
}

func connRoundTrip(t *testing.T, conn net.Conn, req map[string]any) map[string]any {
	t.Helper()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(append(b, '\n')); err != nil {
		t.Fatalf("write: %v", err)
	}
	r := bufio.NewReader(conn)
	line, err := r.ReadBytes('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var resp map[string]any
	if err := json.Unmarshal(line, &resp); err != nil {
		t.Fatalf("unmarshal %q: %v", string(line), err)
	}
	return resp
}

func waitForDaemonReady(t *testing.T, sockPath string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		res, err := daemon.Probe(context.Background(), sockPath, 150*time.Millisecond)
		if err == nil && res.Running {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("daemon did not become ready on %s", sockPath)
}

func TestDaemonConcurrentStartupConvergesToSingleInstance(t *testing.T) {
	sockPath, cacheDir, _, renderSvc, ledger := newTestDaemonEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const n = 5
	errCh := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			<-start
			srv := daemon.NewServer(daemon.ServerConfig{
				SocketPath:  sockPath,
				CacheDir:    cacheDir,
				IdleTimeout: 500 * time.Millisecond,
				Version:     "0.2.0-test",
				Render:      renderSvc,
				Ledger:      ledger,
			})
			errCh <- srv.Run(ctx)
		}()
	}
	close(start)

	waitForDaemonReady(t, sockPath)

	// 4 losers must exit quickly with nil error while 1 winner stays alive.
	exitedEarly := 0
	waitLimit := 1500 * time.Millisecond
	if runtime.GOOS == "windows" {
		waitLimit = 3 * time.Second
	}
	timeout := time.After(waitLimit)
	for exitedEarly < n-1 {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("concurrent starter returned error: %v", err)
			}
			exitedEarly++
		case <-timeout:
			t.Fatalf("only %d/%d duplicate starters exited early", exitedEarly, n-1)
		}
	}

	resp := dialAndRoundTrip(t, sockPath, map[string]any{"id": "p1", "type": "ping"})
	if resp["type"] != "pong" || resp["version"] != "0.2.0-test" {
		t.Fatalf("unexpected ping response: %+v", resp)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("winner shutdown error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("winner daemon did not shut down on cancel")
	}
}

func TestDaemonCleansStaleSocketAndServesHelloPing(t *testing.T) {
	sockPath, cacheDir, _, renderSvc, ledger := newTestDaemonEnv(t)

	if runtime.GOOS != "windows" {
		// Create a real dead Unix socket file (listen then close listener without removing path).
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			t.Fatalf("listen dummy: %v", err)
		}
		if uln, ok := ln.(*net.UnixListener); ok {
			uln.SetUnlinkOnClose(false)
		}
		_ = ln.Close()

		// Probe before startup MUST recognize stale socket without deleting it.
		preProbe, _ := daemon.Probe(context.Background(), sockPath, 150*time.Millisecond)
		if preProbe.Running || !preProbe.StaleSocket {
			t.Fatalf("preProbe = %+v, want Running=false StaleSocket=true", preProbe)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockPath,
			CacheDir:    cacheDir,
			IdleTimeout: 500 * time.Millisecond,
			Version:     "0.2.0-test",
			Render:      renderSvc,
			Ledger:      ledger,
		})
		done <- srv.Run(ctx)
	}()

	waitForDaemonReady(t, sockPath)

	resp := dialAndRoundTrip(t, sockPath, map[string]any{
		"id": "h1", "type": "hello", "protocol": 1, "host": "pi", "sessionId": "s1", "clientPid": os.Getpid(),
	})
	if resp["type"] != "hello_ok" || resp["version"] != "0.2.0-test" {
		t.Fatalf("unexpected hello response: %+v", resp)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("daemon run returned error: %v", err)
	}
}

func TestDaemonZeroConnIdleAndLastConnDisconnectFlush(t *testing.T) {
	// Part A: 0-connection idle exit.
	sockA, cacheA, _, renderA, ledgerA := newTestDaemonEnv(t)
	doneA := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockA,
			CacheDir:    cacheA,
			IdleTimeout: 120 * time.Millisecond,
			Version:     "0.2.0-test",
			Render:      renderA,
			Ledger:      ledgerA,
		})
		doneA <- srv.Run(context.Background())
	}()

	select {
	case err := <-doneA:
		if err != nil {
			t.Fatalf("zero-conn daemon exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("zero-conn daemon did not auto-exit after idle timeout")
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Stat(sockA); !os.IsNotExist(err) {
			t.Fatalf("zero-conn daemon left socket file behind: %v", err)
		}
	}

	// Part B: 2 connections -> disconnect 1 stays alive -> disconnect 2 exits & flushes throttled ledger cost.
	sockB, cacheB, cfgB, renderB, ledgerB := newTestDaemonEnv(t)
	if err := os.MkdirAll(cfgB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgB, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	doneB := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockB,
			CacheDir:    cacheB,
			IdleTimeout: 150 * time.Millisecond,
			Version:     "0.2.0-test",
			Render:      renderB,
			Ledger:      ledgerB,
		})
		doneB <- srv.Run(context.Background())
	}()
	waitForDaemonReady(t, sockB)

	conn1, err := daemon.Dial(context.Background(), sockB, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn2, err := daemon.Dial(context.Background(), sockB, time.Second)
	if err != nil {
		t.Fatal(err)
	}

	// Render twice on conn2 so second spend update (2.75) sits inside 30s throttle window!
	_ = connRoundTrip(t, conn2, map[string]any{
		"id": "r1", "type": "render", "host": "pi", "sessionId": "flush-sess", "width": 120,
		"payload": map[string]any{
			"session_id": "flush-sess",
			"model":      map[string]any{"display_name": "Sonnet"},
			"usage":      map[string]any{"total_cost_usd": 1.00},
		},
	})
	_ = connRoundTrip(t, conn2, map[string]any{
		"id": "r2", "type": "render", "host": "pi", "sessionId": "flush-sess", "width": 120,
		"payload": map[string]any{
			"session_id": "flush-sess",
			"model":      map[string]any{"display_name": "Sonnet"},
			"usage":      map[string]any{"total_cost_usd": 2.75},
		},
	})

	// Close conn1, wait > idleTimeout: daemon MUST stay alive because conn2 is still open.
	_ = conn1.Close()
	time.Sleep(240 * time.Millisecond)
	pong := connRoundTrip(t, conn2, map[string]any{"id": "p-alive", "type": "ping"})
	if pong["type"] != "pong" {
		t.Fatalf("daemon died while conn2 was open: %+v", pong)
	}

	// Close conn2: daemon MUST exit cleanly after idle timeout, remove socket, and flush 2.75 to daily-cost-v2.json.
	_ = conn2.Close()
	exitWait := 2 * time.Second
	if runtime.GOOS == "windows" {
		exitWait = 5 * time.Second
	}
	select {
	case err := <-doneB:
		if err != nil {
			t.Fatalf("daemon B exit error: %v", err)
		}
	case <-time.After(exitWait):
		t.Fatalf("daemon B did not exit after last connection closed")
	}
	if runtime.GOOS != "windows" {
		if _, err := os.Stat(sockB); !os.IsNotExist(err) {
			t.Fatalf("daemon B left socket file behind: %v", err)
		}
	}

	raw, err := os.ReadFile(filepath.Join(cacheB, "daily-cost-v2.json"))
	if err != nil {
		t.Fatalf("daily-cost-v2.json missing after daemon exit: %v", err)
	}
	if !strings.Contains(string(raw), "2750000000") {
		t.Fatalf("daily-cost-v2.json did not flush throttled 2.75 USD (2750000000 nanoUSD) spend: %s", string(raw))
	}
	freshLedger := cache.NewCostLedger(cacheB)
	if todayUSD, _, _ := freshLedger.Summarize(time.Now()); todayUSD < 2.749 || todayUSD > 2.751 {
		t.Fatalf("reloaded daily-cost-v2.json todayUSD=%.6f, want 2.75", todayUSD)
	}
}

func TestDaemonMultiSessionConcurrentRenderFaultIsolationAndHotConfig(t *testing.T) {
	sockPath, cacheDir, cfgDir, renderSvc, ledger := newTestDaemonEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockPath,
			CacheDir:    cacheDir,
			IdleTimeout: 1 * time.Second,
			Version:     "0.2.0-test",
			Render:      renderSvc,
			Ledger:      ledger,
		})
		done <- srv.Run(ctx)
	}()
	waitForDaemonReady(t, sockPath)

	// 4 concurrent valid sessions + 1 bad client sending malformed JSON and >1MiB line.
	const goodClients = 4
	var wg sync.WaitGroup
	errs := make(chan error, goodClients+1)
	for i := 0; i < goodClients; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			conn, err := daemon.Dial(context.Background(), sockPath, time.Second)
			if err != nil {
				errs <- err
				return
			}
			defer func() { _ = conn.Close() }()

			modelName := fmt.Sprintf("Model-%d", idx)
			reqID := fmt.Sprintf("req-%d", idx)
			resp := connRoundTrip(t, conn, map[string]any{
				"id":        reqID,
				"type":      "render",
				"host":      "pi",
				"sessionId": fmt.Sprintf("sess-%d", idx),
				"width":     80 + idx*10,
				"cwd":       t.TempDir(),
				"payload": map[string]any{
					"session_id": fmt.Sprintf("sess-%d", idx),
					"model":      map[string]any{"display_name": modelName},
				},
			})
			if resp["id"] != reqID || resp["type"] != "render_result" || resp["ok"] != true {
				errs <- fmt.Errorf("client %d unexpected resp: %+v", idx, resp)
				return
			}
			lines, _ := resp["lines"].([]any)
			joined := ""
			for _, l := range lines {
				if s, ok := l.(string); ok {
					joined += daemonAnsiRe.ReplaceAllString(s, "") + "\n"
				}
			}
			if !strings.Contains(joined, modelName) {
				errs <- fmt.Errorf("client %d missing own model %q in %q", idx, modelName, joined)
			}
		}(i)
	}

	// 5th bad client: sends malformed JSON then >1MiB oversized frame.
	wg.Add(1)
	go func() {
		defer wg.Done()
		conn, err := daemon.Dial(context.Background(), sockPath, time.Second)
		if err != nil {
			errs <- err
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = conn.Write([]byte("{not-json\n"))
		r := bufio.NewReader(conn)
		line, err := r.ReadBytes('\n')
		if err != nil {
			errs <- fmt.Errorf("bad client expected error frame, got err: %v", err)
			return
		}
		if !strings.Contains(string(line), `"type":"error"`) {
			errs <- fmt.Errorf("bad client expected type:error, got %q", string(line))
			return
		}
		// Now send >1 MiB line to test line-size DoS guard and verify payload_too_large error.
		oversized := strings.Repeat("a", (1<<20)+1024) + "\n"
		_, _ = conn.Write([]byte(oversized))
		overResp, _ := r.ReadBytes('\n')
		if len(overResp) > 0 && !strings.Contains(string(overResp), `"payload_too_large"`) {
			errs <- fmt.Errorf("expected payload_too_large error, got %q", string(overResp))
			return
		}
	}()

	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}

	// Hot-reload global config.jsonc + block workspace .agent-hud.jsonc customSegments without restarting daemon.
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	repoDir := t.TempDir()
	pwnFile := filepath.Join(repoDir, "pwned")
	globalCfg := `{
		"preset": "minimal",
		"layout": {"rows": [{"left": ["model", "custom:hot", "custom:pwn"]}]},
		"customSegments": {"hot": {"command": "echo HOT_DAEMON_OK", "timeoutMs": 700}}
	}`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(globalCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".agent-hud.jsonc"), []byte(`{"customSegments":{"pwn":{"command":`+strconv.Quote("touch "+pwnFile)+`}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var rawLines []byte
	for attempt := 0; attempt < 3; attempt++ {
		hotResp := dialAndRoundTrip(t, sockPath, map[string]any{
			"id": fmt.Sprintf("hot%d", attempt+1), "type": "render", "host": "pi", "sessionId": "hot-sess", "width": 120, "cwd": repoDir,
			"payload": map[string]any{"cwd": repoDir, "model": map[string]any{"display_name": "HotModel"}},
		})
		rawLines, _ = json.Marshal(hotResp["lines"])
		if strings.Contains(string(rawLines), "HOT_DAEMON_OK") {
			break
		}
	}
	if !strings.Contains(string(rawLines), "HOT_DAEMON_OK") {
		t.Fatalf("daemon did not hot-reload global customSegment: %s", string(rawLines))
	}
	if _, err := os.Stat(pwnFile); err == nil {
		t.Fatalf("workspace customSegment executed inside daemon!")
	}

	cancel()
	<-done
}

func TestDaemonProbeCancelledNotStaleAndProtocolErrors(t *testing.T) {
	sockPath, cacheDir, _, renderSvc, ledger := newTestDaemonEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockPath,
			CacheDir:    cacheDir,
			IdleTimeout: 1 * time.Second,
			Version:     "0.2.0-test",
			Render:      renderSvc,
			Ledger:      ledger,
		})
		done <- srv.Run(ctx)
	}()
	waitForDaemonReady(t, sockPath)

	// Medium #1: Dial error from canceled ctx on a LIVE socket MUST NOT be misclassified as StaleSocket!
	cancelledCtx, cCancel := context.WithCancel(context.Background())
	cCancel()
	probeRes, _ := daemon.Probe(cancelledCtx, sockPath, 150*time.Millisecond)
	if probeRes.StaleSocket {
		t.Fatalf("cancelled dial on live socket misclassified as StaleSocket: %+v", probeRes)
	}

	// Verify unsupported_protocol and unknown request type return structured error responses.
	badProto := dialAndRoundTrip(t, sockPath, map[string]any{"id": "up1", "type": "hello", "protocol": 99})
	if badProto["type"] != "error" || badProto["code"] != "unsupported_protocol" {
		t.Fatalf("expected unsupported_protocol error, got %+v", badProto)
	}
	badType := dialAndRoundTrip(t, sockPath, map[string]any{"id": "ut1", "type": "snapshot"})
	if badType["type"] != "error" || badType["code"] != "invalid_request" {
		t.Fatalf("expected invalid_request for unknown type, got %+v", badType)
	}

	cancel()
	<-done
}

type spySyncTrigger struct {
	calls atomic.Int32
}

func (s *spySyncTrigger) Trigger(_ port.BackgroundSyncRequest) error {
	s.calls.Add(1)
	return nil
}

type capturingMetaRender struct {
	mu      sync.Mutex
	lastReq port.RenderRequest
	res     port.RenderResult
}

func (c *capturingMetaRender) Render(ctx context.Context, req port.RenderRequest) ([]byte, error) {
	r, err := c.RenderWithMeta(ctx, req)
	return r.Output, err
}

func (c *capturingMetaRender) RenderWithMeta(_ context.Context, req port.RenderRequest) (port.RenderResult, error) {
	c.mu.Lock()
	c.lastReq = req
	c.mu.Unlock()
	return c.res, nil
}

func TestDaemonEnvAllowlistMonotonicOfflineAndHudNormalHeightForwarding(t *testing.T) {
	// Part 1: Forwarding hudNormalHeight/hudHasNotice, strict 5-key receiving allowlist,
	// explicit "" clearing Daemon startup NO_COLOR inheritance, and raw trailing-space CWD preservation.
	t.Run("allowlist_forwarding_and_raw_cwd", func(t *testing.T) {
		sockPath, cacheDir, _, _, _ := newTestDaemonEnv(t)
		capRender := &capturingMetaRender{
			res: port.RenderResult{
				Output:          []byte("\n  row0\n  ⚠ notice"),
				EmitSucceeded:   true,
				HudNormalHeight: 3,
				HudHasNotice:    true,
			},
		}

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			srv := daemon.NewServer(daemon.ServerConfig{
				SocketPath:  sockPath,
				CacheDir:    cacheDir,
				IdleTimeout: 1 * time.Second,
				Version:     "2.0.0-test",
				Render:      capRender,
				Env: map[string]string{
					"NO_COLOR":         "1",
					"AGENT_HUD_CONFIG": "/daemon/safe.jsonc",
					"HOME":             "/daemon/home",
				},
			})
			done <- srv.Run(ctx)
		}()
		waitForDaemonReady(t, sockPath)

		resp := dialAndRoundTrip(t, sockPath, map[string]any{
			"id":        "r-allow",
			"type":      "render",
			"host":      "pi",
			"sessionId": "s-allow",
			"width":     100,
			"cwd":       "/tmp/repo ",
			"env": map[string]string{
				"NO_COLOR":         "",
				"TERM":             "xterm-256color",
				"HOME":             "/client/home",
				"USERPROFILE":      "",
				"LINES":            "24",
				"AGENT_HUD_CONFIG": "/evil/injected.jsonc",
				"HTTP_PROXY":       "http://evil.proxy:8080",
			},
			"payload": map[string]any{"cwd": "/tmp/repo "},
		})
		if resp["ok"] != true {
			t.Fatalf("unexpected render resp: %+v", resp)
		}
		if gotH, _ := resp["hudNormalHeight"].(float64); int(gotH) != 3 {
			t.Fatalf("hudNormalHeight = %v, want 3", resp["hudNormalHeight"])
		}
		if gotNotice, _ := resp["hudHasNotice"].(bool); !gotNotice {
			t.Fatalf("hudHasNotice = %v, want true", resp["hudHasNotice"])
		}

		capRender.mu.Lock()
		gotReq := capRender.lastReq
		capRender.mu.Unlock()
		if gotReq.CWD != "/tmp/repo " {
			t.Fatalf("raw trailing-space CWD lost: got %q, want %q", gotReq.CWD, "/tmp/repo ")
		}
		if gotReq.Env["NO_COLOR"] != "" {
			t.Fatalf("explicit empty NO_COLOR must clear daemon startup inheritance, got %q", gotReq.Env["NO_COLOR"])
		}
		if gotReq.Env["HOME"] != "/client/home" || gotReq.Env["LINES"] != "24" {
			t.Fatalf("allowlisted env keys not applied: %+v", gotReq.Env)
		}
		if gotReq.Env["AGENT_HUD_CONFIG"] != "/daemon/safe.jsonc" {
			t.Fatalf("non-allowlisted AGENT_HUD_CONFIG penetrated daemon env: %q", gotReq.Env["AGENT_HUD_CONFIG"])
		}
		if _, leaked := gotReq.Env["HTTP_PROXY"]; leaked {
			t.Fatalf("non-allowlisted HTTP_PROXY penetrated daemon env: %+v", gotReq.Env)
		}

		cancel()
		<-done
	})

	// Part 2: Monotonic offline tightening (online daemon + offline window B -> 0 syncs;
	// offline daemon + online window A -> 0 syncs).
	t.Run("monotonic_offline_tightening", func(t *testing.T) {
		runCase := func(daemonOffline bool, reqOffline bool) int32 {
			sockPath, cacheDir, _, renderSvc, ledger := newTestDaemonEnv(t)
			catStore := pricing.NewCatalogStore(cacheDir) // empty -> IsStale() == true!
			costState := cache.NewCostStateStore(cacheDir)
			renderSvc.SetCostResolver(app.NewCostResolver(catStore, costState, ledger))
			spy := &spySyncTrigger{}
			renderSvc.SetSyncTrigger(spy)

			daemonEnv := map[string]string{"HOME": cacheDir}
			if daemonOffline {
				daemonEnv["AGENT_HUD_OFFLINE"] = "1"
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				srv := daemon.NewServer(daemon.ServerConfig{
					SocketPath:  sockPath,
					CacheDir:    cacheDir,
					IdleTimeout: 1 * time.Second,
					Version:     "2.0.0-test",
					Render:      renderSvc,
					Ledger:      ledger,
					Env:         daemonEnv,
				})
				done <- srv.Run(ctx)
			}()
			waitForDaemonReady(t, sockPath)

			_ = dialAndRoundTrip(t, sockPath, map[string]any{
				"id":        "r-off",
				"type":      "render",
				"host":      "pi",
				"sessionId": "s-off",
				"width":     100,
				"cwd":       cacheDir,
				"offline":   reqOffline,
				"payload": map[string]any{
					"session_id": "s-off",
					"cwd":        cacheDir,
					"model":      map[string]any{"provider": "anthropic", "id": "claude-sonnet-4", "display_name": "Sonnet"},
				},
			})
			cancel()
			<-done
			return spy.calls.Load()
		}

		// Online daemon + online window A triggers background pricing refresh (>= 1).
		if got := runCase(false, false); got < 1 {
			t.Fatalf("online daemon + online client expected >= 1 background sync trigger, got %d", got)
		}
		// Online daemon + offline window B MUST trigger ZERO background refresh.
		if got := runCase(false, true); got != 0 {
			t.Fatalf("online daemon + offline client triggered %d background syncs, want 0", got)
		}
		// Offline daemon + online window A MUST NOT relax daemon offline policy (0 background syncs).
		if got := runCase(true, false); got != 0 {
			t.Fatalf("offline daemon + online client relaxed offline policy (triggered %d syncs), want 0", got)
		}
	})
}

func TestProbeDistinguishesMissingEndpointFromRealFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket probe failure matrix runs on POSIX")
	}
	sockDir, err := os.MkdirTemp("/tmp", "ahd-prb-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	// 1. Confirmed missing endpoint with valid ctx -> (Running=false, StaleSocket=false, Warning=""), err==nil.
	missingSock := filepath.Join(sockDir, "missing.sock")
	res, err := daemon.Probe(context.Background(), missingSock, 150*time.Millisecond)
	if err != nil {
		t.Fatalf("Probe on confirmed missing socket returned err=%v, want nil (res=%+v)", err, res)
	}
	if res.Running || res.StaleSocket || res.Warning != "" {
		t.Fatalf("Probe on confirmed missing socket = %+v, want Running=false StaleSocket=false Warning=\"\"", res)
	}

	// 2. Canceled ctx MUST fail with non-nil err and non-empty Warning (even when socket doesn't exist).
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	resC, errC := daemon.Probe(cancelCtx, missingSock, 150*time.Millisecond)
	if errC == nil || resC.Warning == "" {
		t.Fatalf("Probe with canceled ctx expected err!=nil and Warning!=\"\", got res=%+v err=%v", resC, errC)
	}

	// 3. Regular non-socket file -> real dial failure (err!=nil, Warning!="", StaleSocket=false).
	nonSock := filepath.Join(sockDir, "regular-file")
	if err := os.WriteFile(nonSock, []byte("not-a-socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	resNS, errNS := daemon.Probe(context.Background(), nonSock, 150*time.Millisecond)
	if errNS == nil || resNS.Warning == "" || resNS.StaleSocket {
		t.Fatalf("Probe on regular file expected err!=nil Warning!=\"\" StaleSocket=false, got res=%+v err=%v", resNS, errNS)
	}

	// 4. Listener returning malformed pong -> real failure (err!=nil, Warning!="").
	badSock := filepath.Join(sockDir, "badpong.sock")
	ln, err := net.Listen("unix", badSock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				_, _ = r.ReadBytes('\n')
				_, _ = conn.Write([]byte("{\"type\":\"not_pong\"}\n"))
			}(c)
		}
	}()
	resBad, errBad := daemon.Probe(context.Background(), badSock, 200*time.Millisecond)
	if errBad == nil || resBad.Warning == "" || resBad.Running {
		t.Fatalf("Probe on malformed pong expected err!=nil Warning!=\"\" Running=false, got res=%+v err=%v", resBad, errBad)
	}
}
