package daemon_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

type errSnapStore struct {
	port.SessionSnapshotStore
}

func (errSnapStore) SaveIfChanged(port.SessionSnapshot, time.Time) error {
	return errors.New("injected async snap write failure")
}
func (errSnapStore) LoadLatest(string, string) (port.SessionSnapshot, bool) {
	return port.SessionSnapshot{}, false
}
func (errSnapStore) List(time.Time) []port.SessionSnapshot { return nil }

type errCostState struct {
	port.CostStateStore
}

func (errCostState) Load(string, string) (port.CostState, bool) { return port.CostState{}, false }
func (errCostState) Save(port.CostState, time.Time) error {
	return errors.New("injected cost-state save err")
}
func (errCostState) AppendOutbox(string, string, port.LedgerOutboxEntry, time.Time) error {
	return nil
}
func (errCostState) AckOutbox(string, string, []string, time.Time) error {
	return errors.New("injected ack-outbox corrupt json")
}
func (errCostState) Prune(time.Time) error { return nil }

type errCatalog struct{}

func (errCatalog) Load() (pricing.Catalog, bool) { return pricing.Catalog{}, false }
func (errCatalog) Save(pricing.Catalog) error    { return nil }
func (errCatalog) IsStale(time.Time, int) bool   { return false }

type errHookStore struct{}

func (errHookStore) Apply(port.HookEvent, time.Time) error { return nil }
func (errHookStore) LoadFresh(string, string, time.Time) (port.HookSessionState, bool) {
	return port.HookSessionState{}, false
}
func (errHookStore) CommitMatchedInvocations(string, string, []port.InvocationMatchCandidate, int, time.Time) (port.HookSessionState, error) {
	return port.HookSessionState{}, errors.New("injected commit-matched-invocations err")
}

type noopLedger struct{}

func (noopLedger) RecordAndSummarize(string, float64, time.Time) (float64, float64, error) {
	return 0, 0, nil
}
func (noopLedger) Flush(time.Time) error                       { return nil }
func (noopLedger) Summarize(time.Time) (float64, float64, int) { return 0, 0, 0 }

type errAgyNormalizer struct{ port.HostNormalizer }

func (e errAgyNormalizer) Normalize(raw []byte, env map[string]string) (hud.CanonicalState, error) {
	return e.HostNormalizer.Normalize(raw, env)
}

// TestHelperDaemonProcess runs an isolated daemon.Server subprocess when AGENT_HUD_TEST_HELPER_DAEMON=1.
func TestHelperDaemonProcess(t *testing.T) {
	if os.Getenv("AGENT_HUD_TEST_HELPER_DAEMON") != "1" {
		return
	}
	mode := os.Getenv("AGENT_HUD_HELPER_MODE")
	sock := os.Getenv("AGENT_HUD_HELPER_SOCK")
	cacheDir := os.Getenv("AGENT_HUD_HELPER_CACHE")
	dataDir := os.Getenv("AGENT_HUD_HELPER_DATA")
	version := os.Getenv("AGENT_HUD_HELPER_VERSION")
	if version == "" {
		version = "2.0.0"
	}

	tracker := app.NewPersistenceErrorTracker(32)
	cfg := daemon.ServerConfig{
		SocketPath:        sock,
		CacheDir:          cacheDir,
		DataDir:           dataDir,
		IdleTimeout:       10 * time.Second,
		Version:           version,
		PersistenceErrors: tracker,
	}

	switch mode {
	case "normal", "dev":
		cfg.QueueFlushers = []port.Flusher{app.FlusherFunc(func(context.Context) error {
			time.Sleep(150 * time.Millisecond)
			return nil
		})}
	case "render_err":
		cfgDir := filepath.Join(cacheDir, "cfg")
		_ = os.MkdirAll(cfgDir, 0o755)
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600)
		cfgStore := jsonc.NewStore(cfgDir)
		tr, _ := i18n.NewEmbedTranslator("")
		resolver := app.NewCostResolver(errCatalog{}, errCostState{}, noopLedger{})
		resolver.SetPersistenceErrorRecorder(tracker)
		rs := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer(), "agy": errAgyNormalizer{agy.NewNormalizer()}},
			cfgStore, nil, noopLedger{}, cache.NewQuotaSnapshotStore(cacheDir, time.Minute),
			layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		rs.SetCostResolver(resolver)
		rs.SetHookEventStore(errHookStore{})
		rs.SetPersistenceErrorRecorder(tracker)
		cfg.Render = rs
	case "periodic_err":
		// Put a directory at daily-cost-v2.json so periodic flush fails, and verify StopPeriodicFlush runs before receipt.
		_ = os.MkdirAll(filepath.Join(cacheDir, "daily-cost-v2.json"), 0o700)
		ledger := cache.NewCostLedger(cacheDir)
		ledger.SetInMemoryHotPath(true)
		ledger.SetPersistenceErrorRecorder(tracker)
		_, _, _ = ledger.RecordAndSummarize("claude:s1", 1.0, time.Now())
		stopFn := ledger.StartPeriodicFlush(context.Background(), 20*time.Millisecond)
		time.Sleep(60 * time.Millisecond)
		// Also attach a StopPeriodicFlush hook that records a deterministic marker before returning.
		cfg.StopPeriodicFlush = func() {
			stopFn()
			tracker.RecordPersistenceError("periodic_flush_stop_joined", errors.New("stopped-before-receipt"))
		}
		cfg.Ledger = noopLedger{}
	case "queue_err":
		q := app.NewAsyncCommitQueue(context.Background(), 1)
		q.SetPersistenceErrorRecorder(tracker)
		q.Enqueue("panic", func(context.Context) { panic("boom-daemon-queue") })
		time.Sleep(30 * time.Millisecond)
		cfg.QueueFlushers = []port.Flusher{q}
	case "snap_err":
		asyncSnap := cache.NewAsyncSessionSnapshotStore(errSnapStore{}, time.Now)
		asyncSnap.SetPersistenceErrorRecorder(tracker)
		_ = asyncSnap.SaveIfChanged(port.SessionSnapshot{HostID: "claude", SessionID: "s1"}, time.Now())
		time.Sleep(30 * time.Millisecond)
		cfg.QueueFlushers = []port.Flusher{asyncSnap}
	case "cleanup_err":
		cfg.CleanupSockHook = func() error { return errors.New("injected cleanupSock failure") }
	case "drain_timeout":
		cfg.ShutdownDrainWait = 60 * time.Millisecond
		cfg.Render = renderFunc(func(context.Context, port.RenderRequest) ([]byte, error) {
			time.Sleep(400 * time.Millisecond)
			return []byte("slow"), nil
		})
	}

	srv := daemon.NewServer(cfg)
	if err := srv.Run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
	os.Exit(0)
}

type renderFunc func(context.Context, port.RenderRequest) ([]byte, error)

func (f renderFunc) Render(ctx context.Context, req port.RenderRequest) ([]byte, error) {
	return f(ctx, req)
}

func uncondShortTempDir(t *testing.T) string {
	t.Helper()
	// Keep Unix socket paths under macOS's 104-byte sun_path limit.
	d, err := os.MkdirTemp("", "ahd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

func spawnHelperDaemon(t *testing.T, mode, version string) (sock, cacheDir, dataDir string, cmd *exec.Cmd, waitCh chan error) {
	t.Helper()
	d := uncondShortTempDir(t)
	cacheDir = filepath.Join(d, "c")
	dataDir = filepath.Join(d, "d")
	_ = os.MkdirAll(cacheDir, 0o700)
	_ = os.MkdirAll(dataDir, 0o700)
	if runtime.GOOS == "windows" {
		sock = `\\.\pipe\ahd-test-` + filepath.Base(d)
	} else {
		sock = filepath.Join(cacheDir, "daemon.sock")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(exe, "-test.run=^TestHelperDaemonProcess$")
	cmd.Env = append(os.Environ(),
		"AGENT_HUD_TEST_HELPER_DAEMON=1",
		"AGENT_HUD_HELPER_MODE="+mode,
		"AGENT_HUD_HELPER_SOCK="+sock,
		"AGENT_HUD_HELPER_CACHE="+cacheDir,
		"AGENT_HUD_HELPER_DATA="+dataDir,
		"AGENT_HUD_HELPER_VERSION="+version,
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Reap subprocess in background goroutine to prevent POSIX zombie PIDs interfering with ProbePIDLiveness.
	waitCh = make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-waitCh:
		case <-time.After(time.Second):
		}
	})

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		chk, _ := daemon.Probe(context.Background(), sock, 100*time.Millisecond)
		if chk.Running {
			return sock, cacheDir, dataDir, cmd, waitCh
		}
		select {
		case wErr := <-waitCh:
			t.Fatalf("helper daemon (%s) exited early: %v", mode, wErr)
		default:
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("helper daemon (%s) did not become ready", mode)
	return
}

func TestUnconditionalShutdownSubprocessEndToEndFlushReceiptAndFailureModes(t *testing.T) {
	ctx := context.Background()

	// (a) Same version and "dev" version -> verified shutdown with per-request receipt & released locks.
	for _, tc := range []struct{ mode, ver, reqID string }{
		{"normal", "2.0.0", "0123456789abcdef0123456789abcdef"},
		{"dev", "dev", "fedcba9876543210fedcba9876543210"},
	} {
		t.Run("ok_"+tc.mode, func(t *testing.T) {
			sock, cacheDir, dataDir, _, waitCh := spawnHelperDaemon(t, tc.mode, tc.ver)
			ctrl := daemon.NewController(sock, cacheDir)
			var seenTarget port.DaemonTargetInfo
			res, err := ctrl.Shutdown(ctx, tc.reqID, func(info port.DaemonTargetInfo) error {
				seenTarget = info
				return nil
			})
			if err != nil || res.Action != "shutdown" || res.Method != "ipc_shutdown" {
				t.Fatalf("Shutdown(%s) = (%+v, %v)", tc.mode, res, err)
			}
			if !seenTarget.Running || seenTarget.PID <= 0 || seenTarget.InstanceID == "" {
				t.Fatalf("invalid onBeforeIPC target: %+v", seenTarget)
			}
			<-waitCh
			if !ctrl.IsPIDDead(seenTarget.PID) {
				t.Fatalf("expected PID %d dead", seenTarget.PID)
			}
			rec, ok, rErr := ctrl.InspectLastShutdownReceipt(tc.reqID, seenTarget.InstanceID)
			if rErr != nil || !ok || !rec.OK || rec.TimedOut || rec.Panicked || len(rec.PersistenceErrors) != 0 || rec.PID != seenTarget.PID || rec.RequestID != tc.reqID {
				t.Fatalf("invalid receipt: ok=%v err=%v rec=%+v", ok, rErr, rec)
			}
			// Verify L2 and L1b released.
			if u, got, _ := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir)); !got {
				t.Fatalf("L2 lifecycle-cache.flock still held after daemon exit")
			} else {
				u()
			}
			if u, got, _ := paths.TryAcquireFileLock(filepath.Join(dataDir, "bin", "lifecycle-binary.flock")); !got {
				t.Fatalf("L1b lifecycle-binary.flock still held after daemon exit")
			} else {
				u()
			}
			if runtime.GOOS != "windows" {
				if _, sErr := os.Lstat(sock); !os.IsNotExist(sErr) {
					t.Fatalf("socket not removed: %v", sErr)
				}
			}
		})
	}

	// (b) Real RenderWithMeta inline persistence error -> receipt ok=false -> Shutdown returns failed.
	t.Run("render_err", func(t *testing.T) {
		sock, cacheDir, _, _, _ := spawnHelperDaemon(t, "render_err", "2.0.0")
		conn, err := daemon.Dial(ctx, sock, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		payload := `{"session_id":"s1","model":{"id":"claude-sonnet-4-5"},"cost":{"total_cost_usd":1.5}}`
		reqBytes, _ := json.Marshal(daemon.Request{ID: "r1", Type: "render", Host: "claude", Width: 100, Payload: json.RawMessage(payload)})
		_, _ = conn.Write(append(reqBytes, '\n'))
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_ = conn.Close()

		reqID := "1111111111111111"
		ctrl := daemon.NewController(sock, cacheDir)
		res, _ := ctrl.Shutdown(ctx, reqID, nil)
		if res.Action != "failed" || res.Reason == "not_implemented" {
			t.Fatalf("expected failed (not stub) on render persistence error, got %+v", res)
		}
		if rec, ok, _ := ctrl.InspectLastShutdownReceipt(reqID, ""); !ok || rec.OK || len(rec.PersistenceErrors) == 0 {
			t.Fatalf("expected receipt ok=false with persistenceErrors, got ok=%v rec=%+v", ok, rec)
		}
	})

	// (c)(d)(e)(g) periodic_err, queue_err, snap_err, cleanup_err -> failed with receipt.
	for i, mode := range []string{"periodic_err", "queue_err", "snap_err", "cleanup_err"} {
		t.Run(mode, func(t *testing.T) {
			sock, cacheDir, _, _, _ := spawnHelperDaemon(t, mode, "2.0.0")
			reqID := fmt.Sprintf("222222222222220%d", i)
			ctrl := daemon.NewController(sock, cacheDir)
			res, _ := ctrl.Shutdown(ctx, reqID, nil)
			if res.Action != "failed" || res.Reason == "not_implemented" {
				t.Fatalf("mode %s expected real failed, got %+v", mode, res)
			}
		})
	}

	// (f) drain_timeout -> failed.
	t.Run("drain_timeout", func(t *testing.T) {
		sock, cacheDir, _, _, _ := spawnHelperDaemon(t, "drain_timeout", "2.0.0")
		conn, err := daemon.Dial(ctx, sock, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		reqBytes, _ := json.Marshal(daemon.Request{ID: "slow", Type: "render", Host: "claude", Width: 80, Payload: json.RawMessage(`{}`)})
		_, _ = conn.Write(append(reqBytes, '\n'))
		time.Sleep(40 * time.Millisecond)
		ctrl := daemon.NewController(sock, cacheDir)
		res, _ := ctrl.Shutdown(ctx, "3333333333333333", nil)
		if res.Action != "failed" || res.Reason == "not_implemented" {
			t.Fatalf("expected real failed on connWG drain timeout, got %+v", res)
		}
	})

	// (h) SIGKILL right after onBeforeIPC -> no receipt -> failed.
	t.Run("sigkill_no_receipt", func(t *testing.T) {
		sock, cacheDir, _, cmd, waitCh := spawnHelperDaemon(t, "normal", "2.0.0")
		ctrl := daemon.NewController(sock, cacheDir)
		res, _ := ctrl.Shutdown(ctx, "3939393939393939", func(port.DaemonTargetInfo) error {
			_ = cmd.Process.Kill()
			<-waitCh
			return nil
		})
		if res.Action != "failed" || res.Reason == "not_implemented" {
			t.Fatalf("expected real failed after SIGKILL, got %+v", res)
		}
	})

	// (i) onBeforeIPC error -> never sends IPC, daemon remains alive.
	t.Run("onBeforeIPC_abort", func(t *testing.T) {
		sock, cacheDir, _, _, _ := spawnHelperDaemon(t, "normal", "2.0.0")
		ctrl := daemon.NewController(sock, cacheDir)
		res, _ := ctrl.Shutdown(ctx, "4444444444444444", func(port.DaemonTargetInfo) error {
			return errors.New("journal write failed")
		})
		if res.Action != "failed" || res.Reason == "not_implemented" {
			t.Fatalf("expected real failed when onBeforeIPC errors, got %+v", res)
		}
		chk, _ := daemon.Probe(ctx, sock, 200*time.Millisecond)
		if !chk.Running {
			t.Fatalf("daemon exited despite onBeforeIPC aborting before IPC")
		}
	})

	// (j) Exclusive L2 blocks Server.Run, ShutdownIfOutdated, and Shutdown without creating daemon-upgrade.lock.
	t.Run("exclusive_L2_blocks_daemon_and_controllers", func(t *testing.T) {
		d := uncondShortTempDir(t)
		cacheDir := filepath.Join(d, "c")
		sock := filepath.Join(cacheDir, "daemon.sock")
		uEx, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
		if err != nil || !acq {
			t.Fatalf("acquire L2 EX: %v", err)
		}
		defer uEx()

		srv := daemon.NewServer(daemon.ServerConfig{SocketPath: sock, CacheDir: cacheDir, IdleTimeout: time.Second, Version: "2.0.0"})
		if err := srv.Run(ctx); err == nil {
			t.Fatalf("expected Server.Run blocked under L2 EX")
		}
		ctrl := daemon.NewController(sock, cacheDir)
		if r, _ := ctrl.ShutdownIfOutdated(ctx, "3.0.0"); r.Action != "failed" {
			t.Fatalf("expected ShutdownIfOutdated failed under L2 EX, got %+v", r)
		}
		if r, _ := ctrl.Shutdown(ctx, "5555555555555555", nil); r.Action != "failed" || r.Reason == "not_implemented" {
			t.Fatalf("expected real Shutdown failed under L2 EX, got %+v", r)
		}
		if _, sErr := os.Stat(filepath.Join(cacheDir, "daemon-upgrade.lock")); !os.IsNotExist(sErr) {
			t.Fatalf("daemon-upgrade.lock must not be created when L2 EX is held")
		}
	})
}

func TestUnconditionalShutdownStaleSocketLegacyV1DialErrorAndNonDaemonFailClosed(t *testing.T) {
	ctx := context.Background()
	d := uncondShortTempDir(t)
	cacheDir := filepath.Join(d, "c")
	_ = os.MkdirAll(cacheDir, 0o700)
	missingSock := filepath.Join(cacheDir, "missing.sock")

	// (b) Missing socket & no live lock -> not_running.
	ctrl := daemon.NewController(missingSock, cacheDir)
	res, err := ctrl.Shutdown(ctx, "6666666666666666", nil)
	if err != nil || res.Action != "not_running" {
		t.Fatalf("missing socket = (%+v, %v), want not_running", res, err)
	}

	if runtime.GOOS != "windows" {
		// (a) Stale Unix socket -> removed_stale_socket.
		staleSock := filepath.Join(cacheDir, "stale.sock")
		ln, err := net.Listen("unix", staleSock)
		if err != nil {
			t.Fatal(err)
		}
		ln.(*net.UnixListener).SetUnlinkOnClose(false)
		_ = ln.Close()
		ctrlStale := daemon.NewController(staleSock, cacheDir)
		rStale, _ := ctrlStale.Shutdown(ctx, "7777777777777777", nil)
		if rStale.Action != "removed_stale_socket" {
			t.Fatalf("stale socket = %+v, want removed_stale_socket", rStale)
		}

		// (d) Legacy v1 daemon (no shutdown capability) -> failed with legacy_v1_no_flush_receipt.
		legSock := filepath.Join(cacheDir, "legacy.sock")
		lln, err := net.Listen("unix", legSock)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lln.Close(); _ = os.Remove(legSock) }()
		go func() {
			for {
				c, aErr := lln.Accept()
				if aErr != nil {
					return
				}
				go func(conn net.Conn) {
					defer func() { _ = conn.Close() }()
					r := bufio.NewReader(conn)
					for {
						line, rErr := r.ReadString('\n')
						if rErr != nil {
							return
						}
						if strings.Contains(line, `"hello"`) {
							_, _ = fmt.Fprintf(conn, `{"type":"hello_ok","protocol":1,"version":"0.9.0","pid":%d,"capabilities":["render","ping"]}`+"\n", os.Getpid())
						} else {
							_, _ = conn.Write([]byte(`{"type":"error","code":"invalid_request","message":"unknown"}` + "\n"))
						}
					}
				}(c)
			}
		}()
		ctrlLeg := daemon.NewController(legSock, cacheDir)
		rLeg, _ := ctrlLeg.Shutdown(ctx, "8888888888888888", nil)
		if rLeg.Action != "failed" || rLeg.Reason != "legacy_v1_no_flush_receipt" {
			t.Fatalf("legacy v1 = %+v, want failed/legacy_v1_no_flush_receipt", rLeg)
		}

		// Non-daemon socket endpoint -> failed.
		badSock := filepath.Join(cacheDir, "nondaemon.sock")
		bln, err := net.Listen("unix", badSock)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = bln.Close(); _ = os.Remove(badSock) }()
		go func() {
			c, aErr := bln.Accept()
			if aErr == nil {
				_, _ = c.Write([]byte("NOT JSON\n"))
				_ = c.Close()
			}
		}()
		ctrlBad := daemon.NewController(badSock, cacheDir)
		rBad, _ := ctrlBad.Shutdown(ctx, "9999999999999999", nil)
		if rBad.Action != "failed" {
			t.Fatalf("non-daemon = %+v, want failed", rBad)
		}
	}
}

func TestFreshUninstallRejectsMissingOrMismatchedCacheDirHashBeforeOnBeforeIPC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test runs on POSIX")
	}
	ctx := context.Background()
	d := uncondShortTempDir(t)
	cacheA := filepath.Join(d, "ca")
	cacheB := filepath.Join(d, "cb")
	_ = os.MkdirAll(cacheA, 0o700)
	_ = os.MkdirAll(cacheB, 0o700)
	cwd, _ := os.Getwd()
	hashA := paths.CacheDirHashFromDir(runtime.GOOS, cacheA, cwd)

	for _, tc := range []struct {
		name     string
		hash     string
		wantCode string
	}{
		{"missing_hash", "", "cache_dir_hash_missing"},
		{"mismatched_hash", hashA, "cache_dir_hash_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sock := filepath.Join(d, tc.name+".sock")
			ln, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()

			shutdownCalled := false
			go func() {
				for {
					c, aErr := ln.Accept()
					if aErr != nil {
						return
					}
					go func(conn net.Conn) {
						defer func() { _ = conn.Close() }()
						r := bufio.NewReader(conn)
						for {
							line, rErr := r.ReadBytes('\n')
							if rErr != nil {
								return
							}
							var req daemon.Request
							if json.Unmarshal(line, &req) != nil {
								return
							}
							if req.Type == "hello" {
								resp, _ := json.Marshal(daemon.HelloResponse{
									ID:           req.ID,
									Type:         "hello_ok",
									Protocol:     1,
									Version:      "2.0.0",
									PID:          os.Getpid(),
									InstanceID:   "inst-a",
									CacheDirHash: tc.hash,
									Capabilities: []string{"render", "ping", "shutdown", "pi_usage_v2"},
								})
								_, _ = conn.Write(append(resp, '\n'))
							} else if req.Type == "shutdown" {
								shutdownCalled = true
								_, _ = conn.Write([]byte(`{"type":"ok"}` + "\n"))
							}
						}
					}(c)
				}
			}()

			ctrl := daemon.NewControllerWithTarget(paths.ResolvedSocketTarget{
				Path:     sock,
				Explicit: true,
				Isolated: false,
			}, cacheB, nil)

			onBeforeCalled := false
			res, err := ctrl.Shutdown(ctx, "aaaaaaaaaaaaaaaa", func(port.DaemonTargetInfo) error {
				onBeforeCalled = true
				return nil
			})
			if err != nil {
				t.Fatalf("Shutdown returned err=%v", err)
			}
			if res.Action != "failed" || res.Reason != tc.wantCode {
				t.Fatalf("%s: got %+v, want failed/%s", tc.name, res, tc.wantCode)
			}
			if onBeforeCalled {
				t.Fatalf("%s: onBeforeIPC MUST NOT be invoked when cacheDirHash is rejected", tc.name)
			}
			if shutdownCalled {
				t.Fatalf("%s: shutdown IPC MUST NOT be sent when cacheDirHash is rejected", tc.name)
			}
		})
	}
}

func TestLatchedResumeAllowsMatchedRetryAndRejectsMissingOrMismatched(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test runs on POSIX")
	}
	ctx := context.Background()

	// Case 1: Matched live instance -> retry persists new retryReqID and resolves via verified receipt.
	t.Run("matched_retry_succeeds", func(t *testing.T) {
		sock, cacheDir, _, _, waitCh := spawnHelperDaemon(t, "normal", "2.0.0")
		// Probe hello to get exact live PID and InstanceID.
		conn, err := daemon.Dial(ctx, sock, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		hReq, _ := json.Marshal(daemon.Request{ID: "h", Type: "hello", Protocol: 1})
		_, _ = conn.Write(append(hReq, '\n'))
		hLine, err := bufio.NewReader(conn).ReadBytes('\n')
		_ = conn.Close()
		if err != nil {
			t.Fatal(err)
		}
		var hello daemon.HelloResponse
		if err := json.Unmarshal(hLine, &hello); err != nil {
			t.Fatal(err)
		}
		cwd, _ := os.Getwd()
		wantHash := paths.CacheDirHashFromDir(runtime.GOOS, cacheDir, cwd)
		if hello.CacheDirHash != wantHash {
			t.Fatalf("helper daemon hello.CacheDirHash = %q, want %q", hello.CacheDirHash, wantHash)
		}

		ctrl := daemon.NewControllerWithTarget(paths.ResolvedSocketTarget{
			Path:     sock,
			Explicit: false,
			Isolated: true,
		}, cacheDir, nil)
		retryReqID := "bbbbbbbbbbbbbbbb"
		var seenTarget port.DaemonTargetInfo
		res, err := ctrl.Shutdown(ctx, retryReqID, func(info port.DaemonTargetInfo) error {
			seenTarget = info
			if info.InstanceID != hello.InstanceID || info.PID != hello.PID {
				return fmt.Errorf("instance mismatch")
			}
			return nil
		})
		if err != nil || res.Action != "shutdown" {
			t.Fatalf("matched retry failed: (%+v, %v)", res, err)
		}
		if seenTarget.CacheDirHash != wantHash {
			t.Fatalf("DaemonTargetInfo.CacheDirHash = %q, want %q", seenTarget.CacheDirHash, wantHash)
		}
		<-waitCh
	})

	// Case 2: Latched retry against same PID/InstanceID but missing or mismatched CacheDirHash -> rejected before onBeforeIPC.
	t.Run("missing_or_mismatched_rejected", func(t *testing.T) {
		d := uncondShortTempDir(t)
		cacheDir := filepath.Join(d, "c")
		otherCache := filepath.Join(d, "other")
		_ = os.MkdirAll(cacheDir, 0o700)
		cwd, _ := os.Getwd()
		otherHash := paths.CacheDirHashFromDir(runtime.GOOS, otherCache, cwd)

		for _, tc := range []struct {
			name string
			hash string
		}{
			{"missing", ""},
			{"mismatched", otherHash},
		} {
			sock := filepath.Join(d, "latched-"+tc.name+".sock")
			ln, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			go func() {
				c, aErr := ln.Accept()
				if aErr != nil {
					return
				}
				defer func() { _ = c.Close() }()
				line, _ := bufio.NewReader(c).ReadBytes('\n')
				var req daemon.Request
				_ = json.Unmarshal(line, &req)
				resp, _ := json.Marshal(daemon.HelloResponse{
					ID:           req.ID,
					Type:         "hello_ok",
					Protocol:     1,
					Version:      "2.0.0",
					PID:          os.Getpid(),
					InstanceID:   "latched-inst",
					CacheDirHash: tc.hash,
					Capabilities: []string{"render", "ping", "shutdown"},
				})
				_, _ = c.Write(append(resp, '\n'))
			}()

			ctrl := daemon.NewControllerWithTarget(paths.ResolvedSocketTarget{Path: sock, Explicit: true, Isolated: false}, cacheDir, nil)
			called := false
			res, _ := ctrl.Shutdown(ctx, "cccccccccccccccc", func(port.DaemonTargetInfo) error {
				called = true
				return nil
			})
			if res.Action != "failed" || called {
				t.Fatalf("%s: expected failed without onBeforeIPC, got res=%+v called=%v", tc.name, res, called)
			}
		}
	})
}

func TestSharedEndpointStaleSocketNotAutoRemovedAcrossStartupShutdownAndWaitExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test runs on POSIX")
	}
	ctx := context.Background()
	d := uncondShortTempDir(t)
	cacheDir := filepath.Join(d, "c")
	sharedDir := filepath.Join(d, "s")
	_ = os.MkdirAll(cacheDir, 0o700)
	_ = os.MkdirAll(sharedDir, 0o700)

	makeStale := func(p string) {
		ln, err := net.Listen("unix", p)
		if err != nil {
			t.Fatal(err)
		}
		ln.(*net.UnixListener).SetUnlinkOnClose(false)
		_ = ln.Close()
	}

	// 1. Non-isolated stale socket: Server.Run, Controller.Shutdown, ShutdownIfOutdated ALL refuse auto-unlink.
	sharedStale := filepath.Join(sharedDir, "shared.sock")
	makeStale(sharedStale)

	isolatedFalse := false
	srv := daemon.NewServer(daemon.ServerConfig{
		SocketPath:     sharedStale,
		SocketIsolated: &isolatedFalse,
		CacheDir:       cacheDir,
		IdleTimeout:    time.Second,
		Version:        "2.0.0",
	})
	if err := srv.Run(ctx); err == nil {
		t.Fatalf("Server.Run must refuse to auto-remove non-isolated stale socket")
	}
	if _, err := os.Lstat(sharedStale); err != nil {
		t.Fatalf("Server.Run deleted non-isolated stale socket: %v", err)
	}

	ctrl := daemon.NewControllerWithTarget(paths.ResolvedSocketTarget{
		Path:     sharedStale,
		Explicit: true,
		Isolated: false,
	}, cacheDir, nil)
	if r, _ := ctrl.Shutdown(ctx, "dddddddddddddddd", nil); r.Action != "failed" || r.Reason != "stale_socket_not_isolated" {
		t.Fatalf("Controller.Shutdown on non-isolated stale = %+v, want failed/stale_socket_not_isolated", r)
	}
	if _, err := os.Lstat(sharedStale); err != nil {
		t.Fatalf("Controller.Shutdown deleted non-isolated stale socket: %v", err)
	}

	if r, _ := ctrl.ShutdownIfOutdated(ctx, "3.0.0"); r.Action != "failed" || r.Reason != "stale_socket_not_isolated" {
		t.Fatalf("Controller.ShutdownIfOutdated on non-isolated stale = %+v, want failed/stale_socket_not_isolated", r)
	}
	if _, err := os.Lstat(sharedStale); err != nil {
		t.Fatalf("Controller.ShutdownIfOutdated deleted non-isolated stale socket: %v", err)
	}

	// 2. waitForDaemonExit with !isolated: fake daemon ACKs shutdown and closes listener WITHOUT unlinking socket ->
	//    waitForDaemonExit MUST return false and MUST NOT unlink shared socket!
	waitSock := filepath.Join(sharedDir, "wait-stale.sock")
	ln, err := net.Listen("unix", waitSock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(waitSock) })
	cwd, _ := os.Getwd()
	myHash := paths.CacheDirHashFromDir(runtime.GOOS, cacheDir, cwd)
	go func() {
		c, aErr := ln.Accept()
		if aErr != nil {
			return
		}
		r := bufio.NewReader(c)
		for {
			line, rErr := r.ReadBytes('\n')
			if rErr != nil {
				break
			}
			var req daemon.Request
			if json.Unmarshal(line, &req) != nil {
				break
			}
			if req.Type == "hello" {
				resp, _ := json.Marshal(daemon.HelloResponse{
					ID: req.ID, Type: "hello_ok", Protocol: 1, Version: "1.0.0",
					PID: os.Getpid(), CacheDirHash: myHash, Capabilities: []string{"render", "ping", "shutdown"},
				})
				_, _ = c.Write(append(resp, '\n'))
			} else if req.Type == "shutdown" {
				ln.(*net.UnixListener).SetUnlinkOnClose(false)
				_, _ = c.Write([]byte(`{"id":"sd-stop","type":"ok"}` + "\n"))
				_ = c.Close()
				_ = ln.Close()
				return
			}
		}
		_ = c.Close()
	}()

	waitCtrl := daemon.NewControllerWithTarget(paths.ResolvedSocketTarget{
		Path:     waitSock,
		Explicit: true,
		Isolated: false,
	}, cacheDir, nil)
	wCtx, wCancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer wCancel()
	wRes, _ := waitCtrl.ShutdownIfOutdated(wCtx, "2.0.0")
	if wRes.Action != "failed" {
		t.Fatalf("waitForDaemonExit with !isolated stale socket = %+v, want failed", wRes)
	}
	if _, err := os.Lstat(waitSock); err != nil {
		t.Fatalf("waitForDaemonExit auto-removed non-isolated stale socket: %v", err)
	}

	// 3. Stale socket INSIDE cacheDir is still isolated and cleaned cleanly.
	inCacheStale := filepath.Join(cacheDir, "stale.sock")
	makeStale(inCacheStale)
	inCtrl := daemon.NewController(inCacheStale, cacheDir)
	if r, _ := inCtrl.ShutdownIfOutdated(ctx, "2.0.0"); r.Action != "removed_stale_socket" {
		t.Fatalf("cache-internal stale.sock = %+v, want removed_stale_socket", r)
	}
	if _, err := os.Lstat(inCacheStale); !os.IsNotExist(err) {
		t.Fatalf("expected cache-internal stale.sock removed, err=%v", err)
	}

	// 4. InspectLastShutdownReceipt enforces 1 MiB bounded strict read and rejects symlinks.
	oversizedReqID := "eeeeeeeeeeeeeeee"
	oversizedPath := filepath.Join(cacheDir, "daemon-shutdown-receipt-"+oversizedReqID+".json")
	if err := os.WriteFile(oversizedPath, []byte(strings.Repeat(" ", int(paths.MaxStateFileBytes)+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := inCtrl.InspectLastShutdownReceipt(oversizedReqID, ""); ok || !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("oversized receipt inspect = (ok=%v, err=%v), want false + ErrFileTooLarge", ok, err)
	}
}

func TestRealBlockedLedgerPeriodicFlushFailsReceiptAndBlocksUninstallPhaseB(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test runs on POSIX")
	}
	ctx := context.Background()
	d := uncondShortTempDir(t)
	cacheDir := filepath.Join(d, "c")
	dataDir := filepath.Join(d, "d")
	_ = os.MkdirAll(cacheDir, 0o700)
	_ = os.MkdirAll(dataDir, 0o700)
	sock := filepath.Join(cacheDir, "daemon.sock")

	ledger := cache.NewCostLedger(cacheDir)
	ledger.SetInMemoryHotPath(true)
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	ledger.SetTestBeforeDiskWriteHook(func() {
		enterOnce.Do(func() { close(entered) })
		<-release
	})
	defer close(release)

	if _, _, err := ledger.RecordAndSummarize("claude:s-block", 2.50, time.Now()); err != nil {
		t.Fatal(err)
	}

	stopPeriodic := ledger.StartPeriodicFlushBounded(ctx, 10*time.Millisecond)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("periodic flush did not block inside testBeforeDiskWriteHook")
	}

	srv := daemon.NewServer(daemon.ServerConfig{
		SocketPath:               sock,
		CacheDir:                 cacheDir,
		DataDir:                  dataDir,
		IdleTimeout:              10 * time.Second,
		Version:                  "2.0.0",
		Ledger:                   ledger,
		StopPeriodicFlushBounded: stopPeriodic,
	})
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Run(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if chk, _ := daemon.Probe(ctx, sock, 100*time.Millisecond); chk.Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	reqID := "1234567890abcdef1234567890abcdef"
	ctrl := daemon.NewController(sock, cacheDir)
	start := time.Now()
	var latchedTarget port.DaemonTargetInfo
	res, err := ctrl.Shutdown(ctx, reqID, func(info port.DaemonTargetInfo) error {
		latchedTarget = info
		return nil
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("ctrl.Shutdown err=%v", err)
	}
	if res.Action != "failed" || res.Reason != "daemon_flush_unverified" {
		t.Fatalf("blocked ledger Shutdown = %+v, want failed/daemon_flush_unverified", res)
	}

	// Server must return promptly within explicit uninstall total budget (~1.5s, well under 3s).
	select {
	case runErr := <-srvDone:
		if runErr != nil {
			t.Fatalf("Server.Run returned unexpected error: %v", runErr)
		}
	case <-time.After(2500 * time.Millisecond):
		t.Fatalf("Server.Run hung despite bounded periodic flush stop (elapsed=%v)", elapsed)
	}

	rec, ok, rErr := ctrl.InspectLastShutdownReceipt(reqID, latchedTarget.InstanceID)
	if rErr != nil || !ok {
		t.Fatalf("expected persisted failure receipt, ok=%v err=%v", ok, rErr)
	}
	if rec.OK || !rec.TimedOut {
		t.Fatalf("expected receipt OK=false TimedOut=true, got %+v", rec)
	}
	hasPeriodicErr := false
	for _, se := range rec.StageErrors {
		if strings.Contains(se, "periodic_flush") {
			hasPeriodicErr = true
		}
	}
	if !hasPeriodicErr {
		t.Fatalf("expected periodic_flush timeout recorded in receipt.StageErrors, got %v", rec.StageErrors)
	}

	// Verify a replacement daemon instance CANNOT clear the latched failure on --resume!
	replSrv := daemon.NewServer(daemon.ServerConfig{
		SocketPath:  sock,
		CacheDir:    cacheDir,
		DataDir:     dataDir,
		IdleTimeout: 5 * time.Second,
		Version:     "2.0.0",
	})
	replCtx, replCancel := context.WithCancel(ctx)
	defer replCancel()
	replDone := make(chan error, 1)
	go func() { replDone <- replSrv.Run(replCtx) }()
	defer func() { replCancel(); <-replDone }()

	waitRepl := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitRepl) {
		if chk, _ := daemon.Probe(ctx, sock, 100*time.Millisecond); chk.Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	retryRes, retryErr := ctrl.Shutdown(ctx, "fedcba0987654321fedcba0987654321", func(info port.DaemonTargetInfo) error {
		if info.InstanceID != latchedTarget.InstanceID {
			return fmt.Errorf("daemon_flush_unverified: replacement instance %s != latched %s", info.InstanceID, latchedTarget.InstanceID)
		}
		return nil
	})
	if retryErr == nil || retryRes.Action != "failed" {
		t.Fatalf("replacement daemon instance MUST NOT clear latched failure, got res=%+v err=%v", retryRes, retryErr)
	}
}

func TestLegacyStopPeriodicFlushCallbackBoundedAndReceiptWriteFailureBlocksUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test runs on POSIX")
	}
	ctx := context.Background()

	// Part A: Hanging legacy StopPeriodicFlush func() is bounded (never hangs forever) and produces OK=false TimedOut=true receipt.
	t.Run("legacy_callback_bounded", func(t *testing.T) {
		d := uncondShortTempDir(t)
		cacheDir := filepath.Join(d, "c")
		_ = os.MkdirAll(cacheDir, 0o700)
		sock := filepath.Join(cacheDir, "daemon.sock")

		hangCh := make(chan struct{})
		defer close(hangCh)
		var callCount atomic.Int32
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sock,
			CacheDir:    cacheDir,
			IdleTimeout: 10 * time.Second,
			Version:     "2.0.0",
			StopPeriodicFlush: func() {
				callCount.Add(1)
				<-hangCh
			},
		})
		srvDone := make(chan error, 1)
		go func() { srvDone <- srv.Run(ctx) }()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if chk, _ := daemon.Probe(ctx, sock, 100*time.Millisecond); chk.Running {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		reqID := "abcdef1234567890"
		ctrl := daemon.NewController(sock, cacheDir)
		res, _ := ctrl.Shutdown(ctx, reqID, nil)
		if res.Action != "failed" || res.Reason != "daemon_flush_unverified" {
			t.Fatalf("hanging legacy StopPeriodicFlush Shutdown = %+v, want failed/daemon_flush_unverified", res)
		}
		select {
		case err := <-srvDone:
			if err != nil {
				t.Fatalf("Server.Run returned unexpected error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Server.Run hung forever on legacy StopPeriodicFlush callback")
		}
		if got := callCount.Load(); got != 1 {
			t.Fatalf("legacy StopPeriodicFlush called %d times, want 1", got)
		}
		rec, ok, rErr := ctrl.InspectLastShutdownReceipt(reqID, "")
		if rErr != nil || !ok || rec.OK || !rec.TimedOut {
			t.Fatalf("expected OK=false TimedOut=true receipt, got ok=%v err=%v rec=%+v", ok, rErr, rec)
		}
	})

	// Part B: Oversized (> 1 MiB) receipt write fails with ErrFileTooLarge, Server.Run surfaces error, and uninstall blocks!
	t.Run("oversized_receipt_write_error_propagated_and_blocks_uninstall", func(t *testing.T) {
		d := uncondShortTempDir(t)
		cacheDir := filepath.Join(d, "c")
		_ = os.MkdirAll(cacheDir, 0o700)
		sock := filepath.Join(cacheDir, "daemon.sock")

		tracker := app.NewPersistenceErrorTracker(64)
		// Fill PersistenceErrors with > 1 MiB total payload so serialized receipt exceeds MaxStateFileBytes.
		huge := strings.Repeat("E", 300*1024)
		for i := 0; i < 4; i++ {
			tracker.RecordPersistenceError(fmt.Sprintf("stage_%d", i), errors.New(huge))
		}

		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:        sock,
			CacheDir:          cacheDir,
			IdleTimeout:       10 * time.Second,
			Version:           "2.0.0",
			PersistenceErrors: tracker,
		})
		srvDone := make(chan error, 1)
		go func() { srvDone <- srv.Run(ctx) }()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if chk, _ := daemon.Probe(ctx, sock, 100*time.Millisecond); chk.Running {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		reqID := "0011223344556677"
		ctrl := daemon.NewController(sock, cacheDir)
		res, _ := ctrl.Shutdown(ctx, reqID, nil)
		if res.Action != "failed" || res.Reason != "daemon_flush_unverified" {
			t.Fatalf("oversized receipt Shutdown = %+v, want failed/daemon_flush_unverified", res)
		}
		select {
		case runErr := <-srvDone:
			if !errors.Is(runErr, paths.ErrFileTooLarge) {
				t.Fatalf("Server.Run err = %v, want wrapped paths.ErrFileTooLarge", runErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Server.Run did not exit")
		}
	})

	// Part C: Read-only cacheDir during receipt write -> Server.Run surfaces write error and uninstall blocks!
	t.Run("readonly_dir_receipt_write_error_propagated", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("chmod 0500 does not block root")
		}
		d := uncondShortTempDir(t)
		cacheDir := filepath.Join(d, "c")
		_ = os.MkdirAll(cacheDir, 0o700)
		sock := filepath.Join(cacheDir, "daemon.sock")

		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sock,
			CacheDir:    cacheDir,
			IdleTimeout: 10 * time.Second,
			Version:     "2.0.0",
			CleanupSockHook: func() error {
				// Make cacheDir read-only right before Step 5 writes receipt.
				return os.Chmod(cacheDir, 0o500)
			},
		})
		defer func() { _ = os.Chmod(cacheDir, 0o700) }()
		srvDone := make(chan error, 1)
		go func() { srvDone <- srv.Run(ctx) }()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if chk, _ := daemon.Probe(ctx, sock, 100*time.Millisecond); chk.Running {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		reqID := "8899aabbccddeeff"
		ctrl := daemon.NewController(sock, cacheDir)
		res, _ := ctrl.Shutdown(ctx, reqID, nil)
		if res.Action != "failed" || res.Reason != "daemon_flush_unverified" {
			t.Fatalf("readonly receipt Shutdown = %+v, want failed/daemon_flush_unverified", res)
		}
		select {
		case runErr := <-srvDone:
			if runErr == nil {
				t.Fatalf("Server.Run returned nil despite receipt write failure; want non-nil diagnostic error")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Server.Run did not exit")
		}
	})
}
