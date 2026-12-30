package daemon_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

type spyShutdownLedger struct {
	flushes atomic.Int32
}

func (s *spyShutdownLedger) RecordAndSummarize(_ string, usd float64, _ time.Time) (float64, float64, error) {
	return usd, usd, nil
}
func (s *spyShutdownLedger) Flush(_ time.Time) error {
	s.flushes.Add(1)
	return nil
}
func (s *spyShutdownLedger) Summarize(_ time.Time) (float64, float64, int) { return 0, 0, 0 }

type metaStubRenderer struct {
	expiryMs int64
	out      []byte
}

func (m *metaStubRenderer) Render(_ context.Context, _ port.RenderRequest) ([]byte, error) {
	return m.out, nil
}
func (m *metaStubRenderer) RenderWithMeta(_ context.Context, _ port.RenderRequest) (port.RenderResult, error) {
	return port.RenderResult{
		Output:                   m.out,
		NextActivityExpiryUnixMs: m.expiryMs,
	}, nil
}

func startTestDaemonServer(t *testing.T, sockPath, cacheDir, version string, ledger port.LedgerStore, rend port.RenderUseCase) (cancel context.CancelFunc, done chan error) {
	t.Helper()
	ctx, cancelFn := context.WithCancel(context.Background())
	srv := daemon.NewServer(daemon.ServerConfig{
		SocketPath:  sockPath,
		CacheDir:    cacheDir,
		IdleTimeout: 5 * time.Second,
		Version:     version,
		Render:      rend,
		Ledger:      ledger,
	})
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- srv.Run(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if check, _ := daemon.Probe(context.Background(), sockPath, 100*time.Millisecond); check.Running {
			return cancelFn, doneCh
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancelFn()
	t.Fatalf("test daemon v%s did not start on %s", version, sockPath)
	return nil, nil
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return t.TempDir()
	}
	dir, err := os.MkdirTemp("/tmp", "ahud-sd-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func testShutdownEndpoint(tmp, name string) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\ahud-sd-%s-%d-%d`, name, os.Getpid(), time.Now().UnixNano())
	}
	return filepath.Join(tmp, name+".sock")
}

func TestDaemonShutdownCapabilityACKBeforeExitAndSemverArbitration(t *testing.T) {
	tmp := shortTempDir(t)

	// 1. Old daemon 1.5.0 with "shutdown" capability + client 2.0.0 -> graceful shutdown, ACK before exit, Ledger.Flush called!
	sock1 := testShutdownEndpoint(tmp, "d1")
	cache1 := filepath.Join(tmp, "c1")
	ledger1 := &spyShutdownLedger{}
	rend1 := &metaStubRenderer{out: []byte("OK\n"), expiryMs: 105000}
	cancel1, done1 := startTestDaemonServer(t, sock1, cache1, "1.5.0", ledger1, rend1)
	defer cancel1()

	// Also verify RenderResponse propagates NextActivityExpiryUnixMs and hello advertises "shutdown".
	conn, err := daemon.Dial(context.Background(), sock1, 500*time.Millisecond)
	if err != nil {
		t.Fatalf("Dial d1 failed: %v", err)
	}
	r := bufio.NewReader(conn)
	helloBytes, _ := json.Marshal(daemon.Request{ID: "h1", Type: "hello", Protocol: 1, Host: "pi"})
	_, _ = conn.Write(append(helloBytes, '\n'))
	hLine, _ := r.ReadBytes('\n')
	var hResp daemon.HelloResponse
	if err := json.Unmarshal(hLine, &hResp); err != nil {
		t.Fatalf("unmarshal hello: %v", err)
	}
	hasShutdown := false
	for _, capName := range hResp.Capabilities {
		if capName == "shutdown" {
			hasShutdown = true
		}
	}
	if !hasShutdown {
		t.Fatalf("hello.capabilities = %v, expected to contain \"shutdown\"", hResp.Capabilities)
	}
	renBytes, _ := json.Marshal(daemon.Request{ID: "r1", Type: "render", Host: "pi", Width: 100, Payload: json.RawMessage(`{}`)})
	_, _ = conn.Write(append(renBytes, '\n'))
	rLine, _ := r.ReadBytes('\n')
	var rResp daemon.RenderResponse
	if err := json.Unmarshal(rLine, &rResp); err != nil {
		t.Fatalf("unmarshal render: %v", err)
	}
	if rResp.NextActivityExpiryUnixMs != 105000 {
		t.Fatalf("RenderResponse.NextActivityExpiryUnixMs = %d, want 105000", rResp.NextActivityExpiryUnixMs)
	}
	_ = conn.Close()

	res1, err := daemon.ShutdownIfOutdated(context.Background(), sock1, cache1, "2.0.0")
	if err != nil {
		t.Fatalf("ShutdownIfOutdated(1.5.0 -> 2.0.0) error: %v", err)
	}
	if res1.Action != "shutdown" || res1.Method != "ipc_shutdown" {
		t.Fatalf("ShutdownIfOutdated(1.5.0 -> 2.0.0) = %+v, want Action=shutdown Method=ipc_shutdown", res1)
	}
	select {
	case <-done1:
	case <-time.After(2 * time.Second):
		t.Fatalf("old daemon 1.5.0 did not exit after IPC shutdown")
	}
	if ledger1.flushes.Load() < 1 {
		t.Fatalf("expected Ledger.Flush to run on IPC shutdown, got %d", ledger1.flushes.Load())
	}

	// Verify dual-lock coordination: new daemon 2.0.0 starts cleanly on the exact same socket & cacheDir without deadlock!
	cancelNew, doneNew := startTestDaemonServer(t, sock1, cache1, "2.0.0", &spyShutdownLedger{}, rend1)
	defer func() {
		cancelNew()
		<-doneNew
	}()
	if chk, _ := daemon.Probe(context.Background(), sock1, 200*time.Millisecond); !chk.Running || chk.Version != "2.0.0" {
		t.Fatalf("new daemon 2.0.0 failed to take over endpoint: %+v", chk)
	}

	// 2. Newer daemon 2.1.0 + older client 2.0.0 -> MUST skip and leave 2.1.0 running!
	sock2 := testShutdownEndpoint(tmp, "d2")
	cache2 := filepath.Join(tmp, "c2")
	cancel2, done2 := startTestDaemonServer(t, sock2, cache2, "2.1.0", nil, rend1)
	defer func() {
		cancel2()
		<-done2
	}()
	res2, err := daemon.ShutdownIfOutdated(context.Background(), sock2, cache2, "2.0.0")
	if err != nil {
		t.Fatalf("ShutdownIfOutdated(2.1.0 -> 2.0.0) error: %v", err)
	}
	if res2.Action != "skipped" {
		t.Fatalf("older client MUST NOT shut down newer daemon 2.1.0; got %+v", res2)
	}
	if chk, _ := daemon.Probe(context.Background(), sock2, 200*time.Millisecond); !chk.Running || chk.Version != "2.1.0" {
		t.Fatalf("newer daemon 2.1.0 should still be running, got %+v", chk)
	}

	// 3. Incomparable version ("dev") -> MUST skip without killing!
	sock3 := testShutdownEndpoint(tmp, "d3")
	cache3 := filepath.Join(tmp, "c3")
	cancel3, done3 := startTestDaemonServer(t, sock3, cache3, "dev", nil, rend1)
	defer func() {
		cancel3()
		<-done3
	}()
	res3, err := daemon.ShutdownIfOutdated(context.Background(), sock3, cache3, "2.0.0")
	if err != nil {
		t.Fatalf("ShutdownIfOutdated(dev -> 2.0.0) error: %v", err)
	}
	if res3.Action != "skipped" {
		t.Fatalf("incomparable version dev MUST default to skipped, got %+v", res3)
	}
	if chk, _ := daemon.Probe(context.Background(), sock3, 200*time.Millisecond); !chk.Running {
		t.Fatalf("dev daemon should still be running after skip")
	}
}

func TestDaemonLegacyFallbackRejectsSpoofedPIDAndNonDaemonProcesses(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket peer test runs on POSIX")
	}
	tmp := shortTempDir(t)

	// Launch a harmless bystander subprocess owned by the same user (simulating e.g. agent-hud mcp).
	bystander := exec.Command("sleep", "30")
	if err := bystander.Start(); err != nil {
		t.Fatalf("start bystander process: %v", err)
	}
	bystanderDone := make(chan error, 1)
	go func() {
		bystanderDone <- bystander.Wait()
	}()
	defer func() {
		_ = bystander.Process.Kill()
		<-bystanderDone
	}()

	// Case A: Fake legacy v1 daemon reporting spoofed PID = bystander.Process.Pid.
	sockSpoof := filepath.Join(tmp, "spoof.sock")
	lnSpoof, err := net.Listen("unix", sockSpoof)
	if err != nil {
		t.Fatalf("listen spoof.sock: %v", err)
	}
	defer func() { _ = lnSpoof.Close() }()
	_ = os.Chmod(sockSpoof, 0o600)

	go func() {
		for {
			c, aErr := lnSpoof.Accept()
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
					switch req.Type {
					case "hello":
						resp, _ := json.Marshal(daemon.HelloResponse{
							ID:           req.ID,
							Type:         "hello_ok",
							Protocol:     1,
							Version:      "1.0.0",
							PID:          bystander.Process.Pid, // SPOOFED PID!
							Capabilities: []string{"render", "ping"},
						})
						_, _ = conn.Write(append(resp, '\n'))
					case "shutdown":
						resp, _ := json.Marshal(daemon.ErrorResponse{
							ID:      req.ID,
							Type:    "error",
							Code:    "invalid_request",
							Message: "unknown request type shutdown",
						})
						_, _ = conn.Write(append(resp, '\n'))
					}
				}
			}(c)
		}
	}()

	resSpoof, err := daemon.ShutdownIfOutdated(context.Background(), sockSpoof, filepath.Join(tmp, "c-spoof"), "2.0.0")
	if err != nil {
		t.Fatalf("ShutdownIfOutdated spoof returned error: %v", err)
	}
	if resSpoof.Action != "failed" {
		t.Fatalf("spoofed PID fallback MUST fail closed without signaling, got %+v", resSpoof)
	}
	// Verify bystander process is STILL ALIVE!
	select {
	case exitErr := <-bystanderDone:
		t.Fatalf("SECURITY VIOLATION: bystander process was killed! exitErr=%v", exitErr)
	case <-time.After(100 * time.Millisecond):
	}

	// Case B: Fake legacy daemon reporting real current test PID (matching OS peer cred!)
	//         but process executable/args are NOT "agent-hud daemon" -> MUST reject termination!
	sockNonDaemon := filepath.Join(tmp, "nondaemon.sock")
	lnND, err := net.Listen("unix", sockNonDaemon)
	if err != nil {
		t.Fatalf("listen nondaemon.sock: %v", err)
	}
	defer func() { _ = lnND.Close() }()
	_ = os.Chmod(sockNonDaemon, 0o600)

	go func() {
		for {
			c, aErr := lnND.Accept()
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
					switch req.Type {
					case "hello":
						resp, _ := json.Marshal(daemon.HelloResponse{
							ID:           req.ID,
							Type:         "hello_ok",
							Protocol:     1,
							Version:      "1.0.0",
							PID:          os.Getpid(), // real peer PID, but process is `go test`, NOT `agent-hud daemon`!
							Capabilities: []string{"render", "ping"},
						})
						_, _ = conn.Write(append(resp, '\n'))
					case "shutdown":
						resp, _ := json.Marshal(daemon.ErrorResponse{
							ID:      req.ID,
							Type:    "error",
							Code:    "invalid_request",
							Message: "unknown request type shutdown",
						})
						_, _ = conn.Write(append(resp, '\n'))
					}
				}
			}(c)
		}
	}()

	resND, err := daemon.ShutdownIfOutdated(context.Background(), sockNonDaemon, filepath.Join(tmp, "c-nd"), "2.0.0")
	if err != nil {
		t.Fatalf("ShutdownIfOutdated non-daemon returned error: %v", err)
	}
	if resND.Action != "failed" {
		t.Fatalf("non-daemon peer process MUST be rejected without signaling, got %+v", resND)
	}

	// Case C: Listener that hangs/times out on shutdown request -> MUST NOT treat timeout as legacy v1!
	sockTimeout := filepath.Join(tmp, "timeout.sock")
	lnTO, err := net.Listen("unix", sockTimeout)
	if err != nil {
		t.Fatalf("listen timeout.sock: %v", err)
	}
	defer func() { _ = lnTO.Close() }()
	_ = os.Chmod(sockTimeout, 0o600)

	go func() {
		for {
			c, aErr := lnTO.Accept()
			if aErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				line, rErr := r.ReadBytes('\n')
				if rErr != nil {
					return
				}
				var req daemon.Request
				if json.Unmarshal(line, &req) == nil && req.Type == "hello" {
					resp, _ := json.Marshal(daemon.HelloResponse{
						ID:           req.ID,
						Type:         "hello_ok",
						Protocol:     1,
						Version:      "1.0.0",
						PID:          os.Getpid(),
						Capabilities: []string{"render", "ping"},
					})
					_, _ = conn.Write(append(resp, '\n'))
				}
				// Intentionally stall without replying to shutdown.
				time.Sleep(2 * time.Second)
			}(c)
		}
	}()

	resTO, err := daemon.ShutdownIfOutdated(context.Background(), sockTimeout, filepath.Join(tmp, "c-to"), "2.0.0")
	if err != nil {
		t.Fatalf("ShutdownIfOutdated timeout returned error: %v", err)
	}
	if resTO.Action != "failed" {
		t.Fatalf("shutdown request timeout MUST NOT trigger PID termination, got %+v", resTO)
	}
}

func TestShutdownIfOutdatedPopulatesReasonsAndFailsOnDialOrLiveLockErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket shutdown matrix runs on POSIX")
	}
	tmp := shortTempDir(t)

	// 1. Empty socket path -> skipped (empty_socket_path)
	resEmpty, err := daemon.ShutdownIfOutdated(context.Background(), "", tmp, "2.0.0")
	if err != nil || resEmpty.Action != "skipped" || resEmpty.Reason != "empty_socket_path" {
		t.Fatalf("empty socket = (%+v, %v), want skipped/empty_socket_path", resEmpty, err)
	}

	// 2. Confirmed missing socket -> skipped (not_running)
	resMiss, err := daemon.ShutdownIfOutdated(context.Background(), filepath.Join(tmp, "absent.sock"), filepath.Join(tmp, "c-miss"), "2.0.0")
	if err != nil || resMiss.Action != "skipped" || resMiss.Reason != "not_running" {
		t.Fatalf("missing socket = (%+v, %v), want skipped/not_running", resMiss, err)
	}

	// 3. Same-version, newer-version, and incomparable-version daemons -> exact skipped Reasons.
	sockSame := testShutdownEndpoint(tmp, "same")
	cSame := filepath.Join(tmp, "c-same")
	cancelSame, doneSame := startTestDaemonServer(t, sockSame, cSame, "2.0.0", &spyShutdownLedger{}, &metaStubRenderer{out: []byte("OK\n")})
	defer func() { cancelSame(); <-doneSame }()

	resSame, err := daemon.ShutdownIfOutdated(context.Background(), sockSame, cSame, "2.0.0")
	if err != nil || resSame.Action != "skipped" || resSame.Reason != "up_to_date" {
		t.Fatalf("same version = (%+v, %v), want skipped/up_to_date", resSame, err)
	}

	resNewer, err := daemon.ShutdownIfOutdated(context.Background(), sockSame, cSame, "1.5.0")
	if err != nil || resNewer.Action != "skipped" || resNewer.Reason != "newer_daemon_running" {
		t.Fatalf("newer daemon = (%+v, %v), want skipped/newer_daemon_running", resNewer, err)
	}

	resIncomp, err := daemon.ShutdownIfOutdated(context.Background(), sockSame, cSame, "dev")
	if err != nil || resIncomp.Action != "skipped" || resIncomp.Reason != "incomparable_version" {
		t.Fatalf("incomparable version = (%+v, %v), want skipped/incomparable_version", resIncomp, err)
	}

	// 4. Non-missing dial failures: canceled ctx, regular file, active/corrupt daemon-live.lock.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	resCancel, _ := daemon.ShutdownIfOutdated(cancelCtx, filepath.Join(tmp, "absent2.sock"), filepath.Join(tmp, "c-cancel"), "2.0.0")
	if resCancel.Action != "failed" {
		t.Fatalf("canceled ctx dial = %+v, want Action=failed", resCancel)
	}

	regFile := filepath.Join(tmp, "not-a-sock")
	_ = os.WriteFile(regFile, []byte("x"), 0o600)
	resReg, _ := daemon.ShutdownIfOutdated(context.Background(), regFile, filepath.Join(tmp, "c-reg"), "2.0.0")
	if resReg.Action != "failed" {
		t.Fatalf("regular file dial = %+v, want Action=failed", resReg)
	}

	// Active daemon-live.lock + missing socket -> failed (daemon_live_lock_active)
	cLive := filepath.Join(tmp, "c-live")
	_ = os.MkdirAll(cLive, 0o700)
	unlockLive, lockErr := paths.AcquireFileLock(filepath.Join(cLive, "daemon-live.lock"), time.Hour, time.Second)
	if lockErr != nil {
		t.Fatal(lockErr)
	}
	resLive, _ := daemon.ShutdownIfOutdated(context.Background(), filepath.Join(tmp, "no-sock-live.sock"), cLive, "2.0.0")
	unlockLive()
	if resLive.Action != "failed" || resLive.Reason != "daemon_live_lock_active" {
		t.Fatalf("active daemon-live.lock + missing sock = %+v, want failed/daemon_live_lock_active", resLive)
	}

	// Malformed daemon-live.lock (LockUnknown) + missing socket -> failed (daemon_live_lock_active)
	cMalLive := filepath.Join(tmp, "c-mallive")
	_ = os.MkdirAll(cMalLive, 0o700)
	_ = os.WriteFile(filepath.Join(cMalLive, "daemon-live.lock"), []byte("corrupt-not-json"), 0o600)
	resMalLive, _ := daemon.ShutdownIfOutdated(context.Background(), filepath.Join(tmp, "no-sock-mal.sock"), cMalLive, "2.0.0")
	if resMalLive.Action != "failed" || resMalLive.Reason != "daemon_live_lock_active" {
		t.Fatalf("corrupt daemon-live.lock + missing sock = %+v, want failed/daemon_live_lock_active", resMalLive)
	}

	// Malformed daemon-live.lock (LockUnknown) + stale socket -> failed (daemon_live_lock_active)
	staleSock := filepath.Join(tmp, "stale-mallive.sock")
	lnStale, err := net.Listen("unix", staleSock)
	if err != nil {
		t.Fatal(err)
	}
	// Close raw listener without unlinking by using syscall/FileListener trick? Actually net.UnixListener.SetUnlinkOnClose(false)!
	lnStale.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = lnStale.Close()
	resStaleLive, _ := daemon.ShutdownIfOutdated(context.Background(), staleSock, cMalLive, "2.0.0")
	if resStaleLive.Action != "failed" || resStaleLive.Reason != "daemon_live_lock_active" {
		t.Fatalf("corrupt daemon-live.lock + stale sock = %+v, want failed/daemon_live_lock_active", resStaleLive)
	}

	// 5. waitForDaemonExit verification via fake IPC listener that ACKs shutdown and closes.
	startFakeAckListener := func(t *testing.T, sock, cacheDir string, replaceWithFile bool) {
		t.Helper()
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		cwd, _ := os.Getwd()
		hash := paths.CacheDirHashFromDir(runtime.GOOS, cacheDir, cwd)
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
				switch req.Type {
				case "hello":
					resp, _ := json.Marshal(daemon.HelloResponse{
						ID:           req.ID,
						Type:         "hello_ok",
						Protocol:     1,
						Version:      "1.0.0",
						PID:          os.Getpid(),
						CacheDirHash: hash,
						Capabilities: []string{"render", "ping", "shutdown"},
					})
					_, _ = c.Write(append(resp, '\n'))
				case "shutdown":
					if replaceWithFile {
						ln.(*net.UnixListener).SetUnlinkOnClose(false)
						tmpFile := sock + ".reg"
						_ = os.WriteFile(tmpFile, []byte("not-a-socket"), 0o600)
						_ = os.Rename(tmpFile, sock)
					}
					_, _ = c.Write([]byte("{\"id\":\"sd-stop\",\"type\":\"ok\"}\n"))
					_ = c.Close()
					_ = ln.Close()
					return
				}
			}
			_ = c.Close()
		}()
	}

	t.Run("waitForDaemonExit_blocks_on_corrupt_start_lock", func(t *testing.T) {
		t.Parallel()
		d := shortTempDir(t)
		sock := testShutdownEndpoint(d, "w-start")
		cdir := filepath.Join(d, "cache")
		_ = os.MkdirAll(cdir, 0o700)
		_ = os.WriteFile(filepath.Join(cdir, "daemon-start.lock"), []byte("corrupt-start-lock"), 0o600)
		startFakeAckListener(t, sock, cdir, false)
		res, _ := daemon.ShutdownIfOutdated(context.Background(), sock, cdir, "2.0.0")
		if res.Action != "failed" {
			t.Fatalf("corrupt daemon-start.lock (LockUnknown) must not confirm exit, got %+v", res)
		}
	})

	t.Run("waitForDaemonExit_blocks_on_corrupt_live_lock", func(t *testing.T) {
		t.Parallel()
		d := shortTempDir(t)
		sock := testShutdownEndpoint(d, "w-live-corrupt")
		cdir := filepath.Join(d, "cache")
		_ = os.MkdirAll(cdir, 0o700)
		_ = os.WriteFile(filepath.Join(cdir, "daemon-live.lock"), []byte("corrupt-live-lock"), 0o600)
		startFakeAckListener(t, sock, cdir, false)
		res, _ := daemon.ShutdownIfOutdated(context.Background(), sock, cdir, "2.0.0")
		if res.Action != "failed" {
			t.Fatalf("corrupt daemon-live.lock (LockUnknown) must not confirm exit, got %+v", res)
		}
	})

	t.Run("waitForDaemonExit_blocks_on_active_live_lock", func(t *testing.T) {
		t.Parallel()
		d := shortTempDir(t)
		sock := testShutdownEndpoint(d, "w-live-active")
		cdir := filepath.Join(d, "cache")
		_ = os.MkdirAll(cdir, 0o700)
		u, err := paths.AcquireFileLock(filepath.Join(cdir, "daemon-live.lock"), time.Hour, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer u()
		startFakeAckListener(t, sock, cdir, false)
		res, _ := daemon.ShutdownIfOutdated(context.Background(), sock, cdir, "2.0.0")
		if res.Action != "failed" {
			t.Fatalf("active daemon-live.lock must not confirm exit, got %+v", res)
		}
	})

	t.Run("waitForDaemonExit_blocks_on_probe_error", func(t *testing.T) {
		t.Parallel()
		d := shortTempDir(t)
		sock := testShutdownEndpoint(d, "w-probe-err")
		cdir := filepath.Join(d, "cache")
		_ = os.MkdirAll(cdir, 0o700)
		startFakeAckListener(t, sock, cdir, true)
		res, _ := daemon.ShutdownIfOutdated(context.Background(), sock, cdir, "2.0.0")
		if res.Action != "failed" {
			t.Fatalf("Probe failure (non-socket file) must not confirm exit, got %+v", res)
		}
	})

	t.Run("waitForDaemonExit_confirms_on_dead_dual_locks", func(t *testing.T) {
		t.Parallel()
		d := shortTempDir(t)
		sock := testShutdownEndpoint(d, "w-dead")
		cdir := filepath.Join(d, "cache")
		_ = os.MkdirAll(cdir, 0o700)
		deadLock := []byte("pid=99999999-1000\n")
		_ = os.WriteFile(filepath.Join(cdir, "daemon-start.lock"), deadLock, 0o600)
		_ = os.WriteFile(filepath.Join(cdir, "daemon-live.lock"), deadLock, 0o600)
		startFakeAckListener(t, sock, cdir, false)
		res, _ := daemon.ShutdownIfOutdated(context.Background(), sock, cdir, "2.0.0")
		if res.Action != "shutdown" {
			t.Fatalf("dead dual locks + missing socket expected Action=shutdown, got %+v", res)
		}
	})
}

func TestShutdownIfOutdatedRejectsMissingOrMismatchedCacheDirHashInIPCAndPIDFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test runs on POSIX")
	}
	tmp := shortTempDir(t)
	cacheDir := filepath.Join(tmp, "cache-b")
	_ = os.MkdirAll(cacheDir, 0o700)
	otherCache := filepath.Join(tmp, "cache-a")
	cwd, _ := os.Getwd()
	otherHash := paths.CacheDirHashFromDir(runtime.GOOS, otherCache, cwd)

	cases := []struct {
		name     string
		hash     string
		caps     []string
		wantCode string
	}{
		{name: "ipc_missing_hash", hash: "", caps: []string{"render", "ping", "shutdown"}, wantCode: "cache_dir_hash_missing"},
		{name: "ipc_mismatched_hash", hash: otherHash, caps: []string{"render", "ping", "shutdown"}, wantCode: "cache_dir_hash_mismatch"},
		{name: "pid_fallback_missing_hash", hash: "", caps: []string{"render", "ping"}, wantCode: "cache_dir_hash_missing"},
		{name: "pid_fallback_mismatched_hash", hash: otherHash, caps: []string{"render", "ping"}, wantCode: "cache_dir_hash_mismatch"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sock := testShutdownEndpoint(tmp, tc.name)
			ln, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()

			var shutdownSent atomic.Bool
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
							switch req.Type {
							case "hello":
								resp, _ := json.Marshal(daemon.HelloResponse{
									ID:           req.ID,
									Type:         "hello_ok",
									Protocol:     1,
									Version:      "1.0.0",
									PID:          os.Getpid(),
									CacheDirHash: tc.hash,
									Capabilities: tc.caps,
								})
								_, _ = conn.Write(append(resp, '\n'))
							case "shutdown":
								shutdownSent.Store(true)
								_, _ = conn.Write([]byte(`{"id":"sd-stop","type":"ok"}` + "\n"))
							}
						}
					}(c)
				}
			}()

			res, err := daemon.ShutdownIfOutdated(context.Background(), sock, cacheDir, "2.0.0")
			if err != nil {
				t.Fatalf("ShutdownIfOutdated returned err=%v", err)
			}
			if res.Action != "failed" || res.Reason != tc.wantCode {
				t.Fatalf("%s: got (%+v), want failed/%s", tc.name, res, tc.wantCode)
			}
			if shutdownSent.Load() {
				t.Fatalf("%s: shutdown IPC MUST NOT be sent when cacheDirHash is %q", tc.name, tc.hash)
			}
		})
	}
}
