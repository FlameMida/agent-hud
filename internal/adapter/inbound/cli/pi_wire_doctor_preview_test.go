package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func newSafeTestRunner(env map[string]string) *cli.Runner {
	winStore := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
	return cli.NewDefaultRunnerWithOptions(env,
		cli.WithPathOptions(paths.WithWinEnvPathStore(winStore), paths.WithDisallowRealWindowsRegistry()),
	)
}

func TestCLIPreviewHostPiWidthBudget(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
		"PWD":             tmp,
	}

	var out, errBuf bytes.Buffer
	code := newSafeTestRunner(env).Run(
		context.Background(),
		[]string{"preview", "--host", "pi", "--width", "80"},
		nil,
		&out,
		&errBuf,
		env,
	)
	if code != 0 {
		t.Fatalf("preview --host pi exit code = %d, want 0 (stderr=%q)", code, errBuf.String())
	}
	plain := piAnsiRe.ReplaceAllString(out.String(), "")
	if strings.TrimSpace(plain) == "" {
		t.Fatalf("preview --host pi returned empty output")
	}
	for i, line := range strings.Split(strings.TrimRight(plain, "\n"), "\n") {
		if w := uniseg.StringWidth(line); w > 80 {
			t.Fatalf("preview line %d width %d > 80: %q", i, w, line)
		}
	}
}

func newTestCLISocketPath(t *testing.T, prefix string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return `\\.\pipe\` + prefix + "-" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	sockDir, err := os.MkdirTemp("/tmp", prefix+"-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	return filepath.Join(sockDir, "d.sock")
}

func TestCLIDoctorAllHostsSmokeAndReadOnlyDaemonProbe(t *testing.T) {
	sockPath := newTestCLISocketPath(t, "ahdoc")

	tmp := t.TempDir()
	env := map[string]string{
		"HOME":                tmp,
		"XDG_CONFIG_HOME":     filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":      filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":       filepath.Join(tmp, "data"),
		"PI_CODING_AGENT_DIR": filepath.Join(tmp, "pi-agent"),
		"AGENT_HUD_SOCKET":    sockPath,
		"PWD":                 tmp,
	}

	// 1. No daemon running: doctor --host all --json must inspect claude, agy, pi, pass smoke, report daemon.running=false,
	//    exit 0, and MUST NOT create a socket or spawn a daemon.
	var out, errBuf bytes.Buffer
	code := newSafeTestRunner(env).Run(
		context.Background(),
		[]string{"doctor", "--host", "all", "--json"},
		nil,
		&out,
		&errBuf,
		env,
	)
	if code != 0 {
		t.Fatalf("doctor exit code = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var rep port.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v (%s)", err, out.String())
	}
	if !rep.OK || !rep.SmokeRenderOK {
		t.Fatalf("doctor report not OK: %+v", rep)
	}
	if len(rep.Hosts) != 4 || rep.Hosts[0].Host != "claude" || rep.Hosts[1].Host != "agy" || rep.Hosts[2].Host != "pi" || rep.Hosts[3].Host != "codex" {
		t.Fatalf("doctor hosts = %+v, want [claude agy pi codex]", rep.Hosts)
	}
	if rep.Daemon == nil || rep.Daemon.Running || rep.Daemon.SocketPath != sockPath {
		t.Fatalf("doctor daemon = %+v, want Running=false SocketPath=%q", rep.Daemon, sockPath)
	}
	if runtime.GOOS != "windows" {
		if _, statErr := os.Stat(sockPath); !os.IsNotExist(statErr) {
			t.Fatalf("read-only doctor created socket file at %s", sockPath)
		}

		// 2. Stale socket on disk: doctor reports staleSocket=true warning, remains non-blocking exit 0, and does NOT delete it.
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		if uln, ok := ln.(*net.UnixListener); ok {
			uln.SetUnlinkOnClose(false)
		}
		_ = ln.Close()

		out.Reset()
		errBuf.Reset()
		code = newSafeTestRunner(env).Run(context.Background(), []string{"doctor", "--host", "pi", "--json"}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("doctor with stale socket exit code = %d, want 0", code)
		}
		var staleRep port.DoctorReport
		if err := json.Unmarshal(out.Bytes(), &staleRep); err != nil {
			t.Fatal(err)
		}
		if staleRep.Daemon == nil || staleRep.Daemon.Running || !staleRep.Daemon.StaleSocket {
			t.Fatalf("expected staleSocket=true warning, got %+v", staleRep.Daemon)
		}
		_ = os.Remove(sockPath)
	}

	// 3. Running daemon: doctor reports running=true with PID and version.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srvDone := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockPath,
			CacheDir:    env["XDG_CACHE_HOME"],
			IdleTimeout: 2 * time.Second,
			Version:     cli.Version,
		})
		srvDone <- srv.Run(ctx)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pr, pErr := daemon.Probe(context.Background(), sockPath, 100*time.Millisecond); pErr == nil && pr.Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	out.Reset()
	errBuf.Reset()
	code = newSafeTestRunner(env).Run(context.Background(), []string{"doctor", "--host", "pi", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor with live daemon exit code = %d, want 0", code)
	}
	var liveRep port.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &liveRep); err != nil {
		t.Fatal(err)
	}
	if liveRep.Daemon == nil || !liveRep.Daemon.Running || liveRep.Daemon.PID <= 0 || liveRep.Daemon.Version != cli.Version {
		t.Fatalf("expected live daemon telemetry, got %+v", liveRep.Daemon)
	}

	cancel()
	<-srvDone
}

func TestCLIWireUnwireHostPiAndDoctorVersionMismatch(t *testing.T) {
	sockPath := newTestCLISocketPath(t, "ahcli")

	tmp := t.TempDir()
	piDir := filepath.Join(tmp, "pi-agent")
	pkgDir := filepath.Join(tmp, "custom-pkg")
	if err := os.MkdirAll(filepath.Join(pkgDir, "adapters", "pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "package.json"), []byte(`{"name":"agent-hud","pi":{"extensions":["./adapters/pi/index.ts"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                tmp,
		"XDG_CONFIG_HOME":     filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":      filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":       filepath.Join(tmp, "data"),
		"PI_CODING_AGENT_DIR": piDir,
		"AGENT_HUD_SOCKET":    sockPath,
		"PWD":                 tmp,
	}

	var out, errBuf bytes.Buffer
	code := newSafeTestRunner(env).Run(context.Background(), []string{"wire", "--host", "pi", "--package-dir", "./custom-pkg"}, nil, &out, &errBuf, env)
	if code != 0 || !strings.Contains(out.String(), pkgDir) {
		t.Fatalf("cli wire --host pi failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Start daemon with older version -> doctor reports versionMismatch=true non-blocking exit 0.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srvDone := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockPath,
			CacheDir:    env["XDG_CACHE_HOME"],
			IdleTimeout: 2 * time.Second,
			Version:     "0.0.1-old",
		})
		srvDone <- srv.Run(ctx)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pr, pErr := daemon.Probe(context.Background(), sockPath, 100*time.Millisecond); pErr == nil && pr.Running {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	out.Reset()
	errBuf.Reset()
	code = newSafeTestRunner(env).Run(context.Background(), []string{"doctor", "--host", "pi", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor version mismatch exit code = %d, want 0", code)
	}
	var rep port.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if len(rep.Hosts) != 1 || !rep.Hosts[0].Wired {
		t.Fatalf("expected pi wired=true after cli wire, got %+v", rep.Hosts)
	}
	if rep.Daemon == nil || !rep.Daemon.Running || !rep.Daemon.VersionMismatch || rep.Daemon.Warning == "" {
		t.Fatalf("expected versionMismatch warning, got %+v", rep.Daemon)
	}

	cancel()
	<-srvDone

	out.Reset()
	errBuf.Reset()
	code = newSafeTestRunner(env).Run(context.Background(), []string{"unwire", "--host", "pi"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("cli unwire --host pi failed: code=%d err=%q", code, errBuf.String())
	}
}
