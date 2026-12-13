package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	upgradeLockStaleAge   = 5 * time.Second
	upgradeLockWaitBudget = 2 * time.Second
	shutdownIOTimeout     = 400 * time.Millisecond
	shutdownExitWait      = 2 * time.Second
)

var errPeerCredUnsupported = errors.New("OS peer credential or argv verification unsupported on this platform")

type peerCredentials struct {
	PID     int
	SameUID bool
}

// Controller implements port.DaemonController for a specific socketPath and cacheDir.
type Controller struct {
	socketPath string
	cacheDir   string
}

// NewController constructs a port.DaemonController bound to socketPath and cacheDir.
func NewController(socketPath, cacheDir string) *Controller {
	return &Controller{
		socketPath: socketPath,
		cacheDir:   cacheDir,
	}
}

// ShutdownIfOutdated safely shuts down an outdated companion daemon or cleans a stale socket.
func (c *Controller) ShutdownIfOutdated(ctx context.Context, expectedVersion string) (port.DaemonShutdownResult, error) {
	return ShutdownIfOutdated(ctx, c.socketPath, c.cacheDir, expectedVersion)
}

var _ port.DaemonController = (*Controller)(nil)

// ShutdownIfOutdated coordinates daemon-upgrade.lock (never locking daemon-start.lock to prevent
// startup deadlocks), verifies strict semver ordering (never letting an older client kill a newer
// daemon or an incomparable "dev" build), prefers capability-negotiated IPC "shutdown", and enforces
// all four OS-peer-verified checks before legacy v1 PID termination.
func ShutdownIfOutdated(ctx context.Context, socketPath, cacheDir, expectedVersion string) (port.DaemonShutdownResult, error) {
	sock := strings.TrimSpace(socketPath)
	if sock == "" {
		return port.DaemonShutdownResult{
			Action:  "skipped",
			Message: "empty daemon socket path",
		}, nil
	}

	lockDir := strings.TrimSpace(cacheDir)
	if lockDir == "" {
		lockDir = filepath.Dir(sock)
	}
	upgradeLockPath := filepath.Join(lockDir, "daemon-upgrade.lock")
	unlockUpgrade, lockErr := paths.AcquireFileLock(upgradeLockPath, upgradeLockStaleAge, upgradeLockWaitBudget)
	if lockErr != nil {
		return port.DaemonShutdownResult{
			Action:  "failed",
			Message: fmt.Sprintf("acquire daemon-upgrade.lock: %v", lockErr),
		}, nil
	}
	defer unlockUpgrade()

	// 1. Dial endpoint; clean stale socket if present, or skip cleanly if no daemon is running.
	conn, dialErr := dialLocal(ctx, sock, 250*time.Millisecond)
	if dialErr != nil {
		if isStaleSocketPath(sock, dialErr) {
			if rmErr := removeStaleSocketPath(sock); rmErr != nil {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Method:  "stale_socket",
					Message: fmt.Sprintf("remove stale socket: %v", rmErr),
				}, nil
			}
			return port.DaemonShutdownResult{
				Action:  "removed_stale_socket",
				Method:  "stale_socket",
				Message: "removed stale daemon socket",
			}, nil
		}
		return port.DaemonShutdownResult{
			Action:  "skipped",
			Message: "companion daemon not running",
		}, nil
	}
	defer func() { _ = conn.Close() }()

	reader := bufio.NewReaderSize(conn, 16*1024)

	// 2. Perform hello handshake to discover protocol version, daemon version, PID, and capabilities.
	_ = conn.SetDeadline(time.Now().Add(shutdownIOTimeout))
	helloReq, _ := json.Marshal(Request{
		ID:        "sd-hello",
		Type:      "hello",
		Protocol:  ProtocolVersion,
		Host:      "cli",
		ClientPID: os.Getpid(),
	})
	if _, err := conn.Write(append(helloReq, '\n')); err != nil {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			Message:       fmt.Sprintf("write hello: %v", err),
		}, nil
	}
	helloLine, oversized, rErr := readBoundedLine(reader, 64*1024)
	if rErr != nil || oversized {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			Message:       fmt.Sprintf("read hello_ok: %v", rErr),
		}, nil
	}
	var hello HelloResponse
	if err := json.Unmarshal(helloLine, &hello); err != nil || hello.Type != "hello_ok" || hello.Protocol != ProtocolVersion {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			Message:       "invalid hello_ok response from daemon",
		}, nil
	}

	// 3. Strict semver version arbitration: NEVER kill newer daemon or incomparable version.
	cmp, comparable := CompareSemver(hello.Version, expectedVersion)
	if !comparable {
		return port.DaemonShutdownResult{
			Action:        "skipped",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       fmt.Sprintf("incomparable versions (running=%q expected=%q); skipping shutdown", hello.Version, expectedVersion),
		}, nil
	}
	if cmp == 0 {
		return port.DaemonShutdownResult{
			Action:        "skipped",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       "daemon version matches current binary",
		}, nil
	}
	if cmp > 0 {
		return port.DaemonShutdownResult{
			Action:        "skipped",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       fmt.Sprintf("running daemon %s is newer than binary %s; refusing downgrade", hello.Version, expectedVersion),
		}, nil
	}

	// 4. Running daemon is strictly older (cmp < 0). Prefer negotiated IPC "shutdown".
	hasShutdownCap := slices.Contains(hello.Capabilities, "shutdown")
	_ = conn.SetDeadline(time.Now().Add(shutdownIOTimeout))
	sdReq, _ := json.Marshal(Request{ID: "sd-stop", Type: "shutdown"})
	if _, err := conn.Write(append(sdReq, '\n')); err != nil {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       fmt.Sprintf("write shutdown request: %v", err),
		}, nil
	}

	sdLine, sdOversized, sdErr := readBoundedLine(reader, 64*1024)
	if sdErr != nil || sdOversized {
		// NEVER treat timeout or I/O error as legacy v1 fallback!
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       fmt.Sprintf("shutdown response failed/timed out: %v", sdErr),
		}, nil
	}

	var rawType struct {
		Type string `json:"type"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(sdLine, &rawType); err != nil {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       "malformed shutdown response",
		}, nil
	}

	if hasShutdownCap && rawType.Type == "ok" {
		_ = conn.Close()
		if !waitForDaemonExit(ctx, sock, lockDir) {
			return port.DaemonShutdownResult{
				Action:        "failed",
				RunningBefore: true,
				DaemonVersion: hello.Version,
				PID:           hello.PID,
				Method:        "ipc_shutdown",
				Message:       "daemon acknowledged shutdown but did not exit within deadline",
			}, nil
		}
		return port.DaemonShutdownResult{
			Action:        "shutdown",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Method:        "ipc_shutdown",
			Message:       fmt.Sprintf("gracefully shut down daemon %s via IPC", hello.Version),
		}, nil
	}

	// 5. Legacy v1 fallback: ALL FOUR checks are mandatory before signaling any PID.
	//    Check 2 (explicit legacy protocol confirmation): missing shutdown cap + explicit invalid_request error.
	if hasShutdownCap || rawType.Type != "error" || rawType.Code != "invalid_request" {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       fmt.Sprintf("unexpected shutdown reply type=%q code=%q; refusing PID fallback", rawType.Type, rawType.Code),
		}, nil
	}

	//    Check 1: Endpoint must be owned by current user.
	if !endpointOwnedByCurrentUser(sock) {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       "endpoint is not owned by current user; refusing PID fallback",
		}, nil
	}

	//    Check 3: OS kernel peer credential verification on the LIVE connection (peerPID == hello.PID && same UID).
	creds, credErr := inspectPeerCredentials(conn)
	if credErr != nil || !creds.SameUID || creds.PID <= 0 || creds.PID != hello.PID {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       fmt.Sprintf("OS peer credential mismatch (helloPID=%d peerPID=%d sameUID=%v err=%v); refusing PID fallback", hello.PID, creds.PID, creds.SameUID, credErr),
		}, nil
	}

	//    Check 4: Verify kernel executable image is agent-hud AND subcommand is strictly "daemon" (never mcp/config).
	if roleErr := verifyDaemonProcessRole(creds.PID, sock); roleErr != nil {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           creds.PID,
			Message:       fmt.Sprintf("peer process role verification failed: %v; refusing PID fallback", roleErr),
		}, nil
	}

	_ = conn.Close()
	if termErr := terminateVerifiedProcess(creds.PID); termErr != nil {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           creds.PID,
			Method:        "verified_pid",
			Message:       fmt.Sprintf("terminate verified legacy daemon pid %d: %v", creds.PID, termErr),
		}, nil
	}

	if !waitForDaemonExit(ctx, sock, lockDir) {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           creds.PID,
			Method:        "verified_pid",
			Message:       "legacy daemon did not exit within deadline",
		}, nil
	}
	return port.DaemonShutdownResult{
		Action:        "shutdown",
		RunningBefore: true,
		DaemonVersion: hello.Version,
		PID:           creds.PID,
		Method:        "verified_pid",
		Message:       fmt.Sprintf("terminated OS-verified legacy daemon %s (pid %d)", hello.Version, creds.PID),
	}, nil
}

func waitForDaemonExit(ctx context.Context, sock, lockDir string) bool {
	deadline := time.Now().Add(shutdownExitWait)
	startLockPath := filepath.Join(lockDir, "daemon-start.lock")
	for time.Now().Before(deadline) {
		if ctx != nil && ctx.Err() != nil {
			return false
		}
		chk, _ := Probe(ctx, sock, 80*time.Millisecond)
		if !chk.Running {
			if chk.StaleSocket {
				_ = removeStaleSocketPath(sock)
			}
			// Also ensure daemon-start.lock is no longer held by the exiting process.
			if _, statErr := os.Stat(startLockPath); os.IsNotExist(statErr) {
				return true
			}
			// If start lock file exists, check whether it's dead/absent on next tick.
			if live, _, _ := paths.CheckLockLiveness(startLockPath); live != paths.LockAlive {
				return true
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

// CompareSemver parses strict major.minor.patch[-prerelease] versions (optional leading 'v').
// Returns (-1, true) if a < b, (0, true) if a == b, (1, true) if a > b, or (0, false) if either is non-semver (e.g. "dev").
func CompareSemver(a, b string) (int, bool) {
	va, okA := parseStrictSemver(a)
	vb, okB := parseStrictSemver(b)
	if !okA || !okB {
		return 0, false
	}
	if va.major != vb.major {
		return cmpInt(va.major, vb.major), true
	}
	if va.minor != vb.minor {
		return cmpInt(va.minor, vb.minor), true
	}
	if va.patch != vb.patch {
		return cmpInt(va.patch, vb.patch), true
	}
	if va.pre == vb.pre {
		return 0, true
	}
	// Release > prerelease per SemVer 2.0.0.
	if va.pre == "" {
		return 1, true
	}
	if vb.pre == "" {
		return -1, true
	}
	if va.pre < vb.pre {
		return -1, true
	}
	return 1, true
}

type semver struct {
	major int
	minor int
	patch int
	pre   string
}

func parseStrictSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return semver{}, false
	}
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	var pre string
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		pre = s[dash+1:]
		s = s[:dash]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || maj < 0 || min < 0 || pat < 0 {
		return semver{}, false
	}
	return semver{major: maj, minor: min, patch: pat, pre: pre}, true
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func isAgentHUDBinaryPath(p string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(p)))
	base = strings.TrimSuffix(base, " (deleted)") // Linux /proc/<pid>/exe after binary replace
	return base == "agent-hud" || base == "agent-hud.exe"
}

func verifyDaemonExecutableAndArgs(execPath string, argv []string, expectedSocketPath string) error {
	if !isAgentHUDBinaryPath(execPath) {
		return fmt.Errorf("executable %q is not agent-hud", execPath)
	}
	if len(argv) < 2 {
		return errors.New("process command line missing subcommand")
	}
	// First non-flag positional argument after argv[0] MUST be strictly "daemon".
	subcmd := ""
	var explicitSock string
	for i := 1; i < len(argv); i++ {
		arg := strings.TrimSpace(argv[i])
		if subcmd == "" {
			if strings.HasPrefix(arg, "-") {
				continue
			}
			subcmd = strings.ToLower(arg)
			continue
		}
		if arg == "--socket" && i+1 < len(argv) {
			explicitSock = strings.TrimSpace(argv[i+1])
			i++
		} else if strings.HasPrefix(arg, "--socket=") {
			explicitSock = strings.TrimSpace(strings.TrimPrefix(arg, "--socket="))
		}
	}
	if subcmd != "daemon" {
		return fmt.Errorf("subcommand is %q, want \"daemon\"", subcmd)
	}
	if explicitSock != "" && strings.TrimSpace(expectedSocketPath) != "" {
		if filepath.Clean(explicitSock) != filepath.Clean(expectedSocketPath) {
			return fmt.Errorf("daemon socket %q does not match target %q", explicitSock, expectedSocketPath)
		}
	}
	return nil
}
