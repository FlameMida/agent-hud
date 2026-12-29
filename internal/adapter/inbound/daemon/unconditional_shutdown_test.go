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
