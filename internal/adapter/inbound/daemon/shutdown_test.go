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
