package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	upgradeLockStaleAge   = 5 * time.Second
	upgradeLockWaitBudget = 2 * time.Second
	shutdownIOTimeout     = 400 * time.Millisecond
	shutdownExitWait      = 2 * time.Second
)

var (
	errPeerCredUnsupported   = errors.New("OS peer credential or argv verification unsupported on this platform")
	reValidShutdownRequestID = regexp.MustCompile(`^[0-9a-fA-F]{16,64}$`)
)

func isValidShutdownRequestID(reqID string) bool {
	return reValidShutdownRequestID.MatchString(strings.TrimSpace(reqID))
}

func receiptPathForRequest(lockDir, reqID string) string {
	norm := strings.ToLower(strings.TrimSpace(reqID))
	if isValidShutdownRequestID(norm) {
		return filepath.Join(lockDir, "daemon-shutdown-receipt-"+norm+".json")
	}
	return filepath.Join(lockDir, "daemon-last-shutdown.json")
}

type peerCredentials struct {
	PID     int
	SameUID bool
}

// Controller implements port.DaemonController for a specific socketPath and cacheDir.
type Controller struct {
	socketPath string
	cacheDir   string
	isolated   bool
	socketErr  error
}

// NewController constructs a port.DaemonController bound to socketPath and cacheDir.
func NewController(socketPath, cacheDir string) *Controller {
	var sockErr error
	validSock := socketPath
	if socketPath != "" {
		if v, err := paths.ValidateSocketPath(socketPath); err != nil {
			sockErr = err
		} else {
			validSock = v
		}
	}
	cwd, _ := os.Getwd()
	isolated := sockErr == nil && paths.IsSocketPathInsideCacheDir(runtime.GOOS, validSock, cacheDir, cwd)
	return &Controller{
		socketPath: validSock,
		cacheDir:   cacheDir,
		isolated:   isolated,
		socketErr:  sockErr,
	}
}

// NewControllerWithTarget constructs a port.DaemonController using a resolved socket target and any pre-validation error.
func NewControllerWithTarget(target paths.ResolvedSocketTarget, cacheDir string, socketErr error) *Controller {
	return &Controller{
		socketPath: target.Path,
		cacheDir:   cacheDir,
		isolated:   target.Isolated,
		socketErr:  socketErr,
	}
}

// ShutdownIfOutdated safely shuts down an outdated companion daemon or cleans a stale socket.
func (c *Controller) ShutdownIfOutdated(ctx context.Context, expectedVersion string) (port.DaemonShutdownResult, error) {
	if c.socketErr != nil {
		return port.DaemonShutdownResult{
			Action:  "failed",
			Reason:  "invalid_socket_path",
			Message: c.socketErr.Error(),
		}, nil
	}
	return shutdownIfOutdated(ctx, c.socketPath, c.cacheDir, expectedVersion, c.isolated)
}

func expectedCacheDirHash(cacheDir string) string {
	if cacheDir == "" {
		return ""
	}
	cwd, _ := os.Getwd()
	return paths.CacheDirHashFromDir(runtime.GOOS, cacheDir, cwd)
}

var (
	_ port.DaemonController         = (*Controller)(nil)
	_ port.DaemonShutdownController = (*Controller)(nil)
)

func (c *Controller) effectiveLockDir() string {
	if strings.TrimSpace(c.cacheDir) != "" {
		return c.cacheDir
	}
	return filepath.Dir(c.socketPath)
}

// Shutdown executes an unconditional, flush-verified daemon shutdown strictly for explicit uninstall.
// Lock order: L2 lifecycle-cache.flock (LOCK_SH) -> daemon-upgrade.lock (never daemon-start.lock),
// both released before returning so Phase B can acquire L2 LOCK_EX without self-conflict.
func (c *Controller) Shutdown(ctx context.Context, requestID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
	if c.socketErr != nil {
		return port.DaemonShutdownResult{
			Action:  "failed",
			Reason:  "invalid_socket_path",
			Message: c.socketErr.Error(),
		}, nil
	}
	sock := c.socketPath
	if strings.TrimSpace(sock) == "" {
		return port.DaemonShutdownResult{Action: "not_running", Message: "empty daemon socket path"}, nil
	}
	reqID := strings.ToLower(strings.TrimSpace(requestID))
	if !isValidShutdownRequestID(reqID) {
		return port.DaemonShutdownResult{
			Action:  "failed",
			Reason:  "invalid_request_id",
			Message: fmt.Sprintf("invalid shutdown requestId %q (expected 16-64 hex chars)", requestID),
		}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	lockDir := c.effectiveLockDir()
	cacheLockPath := paths.LifecycleCacheLockPath(lockDir)
	if cacheLockPath != "" {
		unlockL2, acq, lErr := paths.TryAcquireSharedLock(cacheLockPath)
		if lErr != nil {
			return port.DaemonShutdownResult{
				Action:  "failed",
				Reason:  "lock_error",
				Message: fmt.Sprintf("acquire lifecycle-cache.flock: %v", lErr),
			}, nil
		}
		if !acq {
			return port.DaemonShutdownResult{
				Action:  "failed",
				Reason:  "uninstall_in_progress",
				Message: port.ErrUninstallInProgress.Error(),
			}, nil
		}
		defer unlockL2()
	}

	upgradeLockPath := filepath.Join(lockDir, "daemon-upgrade.lock")
	unlockUpgrade, lockErr := paths.AcquireFileLock(upgradeLockPath, upgradeLockStaleAge, upgradeLockWaitBudget)
	if lockErr != nil {
		return port.DaemonShutdownResult{
			Action:  "failed",
			Reason:  "lock_error",
			Message: fmt.Sprintf("acquire daemon-upgrade.lock: %v", lockErr),
		}, nil
	}
	defer unlockUpgrade()

	liveLockPath := filepath.Join(lockDir, "daemon-live.lock")
	isLiveLockAlive := func() bool {
		if _, err := os.Lstat(liveLockPath); os.IsNotExist(err) {
			return false
		}
		live, _, _ := paths.CheckLockLiveness(liveLockPath)
		return live == paths.LockAlive || live == paths.LockUnknown
	}

	conn, dialErr := dialLocal(ctx, sock, 250*time.Millisecond)
	if dialErr != nil {
		if isStaleSocketPath(sock, dialErr) {
			if isLiveLockAlive() {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Reason:  "daemon_live_lock_active",
					Message: "stale socket detected while daemon-live.lock is still alive",
				}, nil
			}
			if !c.isolated {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Reason:  "stale_socket_not_isolated",
					Method:  "stale_socket",
					Message: fmt.Sprintf("refusing to remove stale socket %s automatically: endpoint isolation to cacheDir is not proven; remove it manually", sock),
				}, nil
			}
			if rmErr := removeStaleSocketPath(sock); rmErr != nil {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Reason:  "remove_stale_socket_failed",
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
		if isEndpointMissing(sock, dialErr) {
			if isLiveLockAlive() {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Reason:  "daemon_live_lock_active",
					Message: "daemon socket missing while daemon-live.lock is still alive",
				}, nil
			}
			return port.DaemonShutdownResult{
				Action:  "not_running",
				Message: "companion daemon not running",
			}, nil
		}
		return port.DaemonShutdownResult{
			Action:  "failed",
			Reason:  "dial_failed",
			Message: fmt.Sprintf("dial daemon endpoint: %v", dialErr),
		}, nil
	}
	defer func() { _ = conn.Close() }()

	reader := bufio.NewReaderSize(conn, 16*1024)
	_ = conn.SetDeadline(time.Now().Add(shutdownIOTimeout))
	helloReq, _ := json.Marshal(Request{
		ID:        "sd-hello",
		RequestID: reqID,
		Type:      "hello",
		Protocol:  ProtocolVersion,
		Host:      "cli",
		ClientPID: os.Getpid(),
	})
	if _, err := conn.Write(append(helloReq, '\n')); err != nil {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			Reason:        "hello_write_failed",
			Message:       fmt.Sprintf("write hello: %v", err),
		}, nil
	}
	helloLine, oversized, rErr := readBoundedLine(reader, 64*1024)
	if rErr != nil || oversized {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			Reason:        "hello_read_failed",
			Message:       fmt.Sprintf("read hello_ok: %v", rErr),
		}, nil
	}
	var hello HelloResponse
	if err := json.Unmarshal(helloLine, &hello); err != nil || hello.Type != "hello_ok" || hello.Protocol != ProtocolVersion {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			Reason:        "invalid_hello",
			Message:       "invalid hello_ok response from endpoint",
		}, nil
	}

	wantHash := expectedCacheDirHash(c.cacheDir)
	gotHash := strings.TrimSpace(hello.CacheDirHash)
	if gotHash != "" && (wantHash == "" || !strings.EqualFold(gotHash, wantHash)) {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Reason:        "cache_dir_hash_mismatch",
			Message:       "running daemon belongs to a different cache directory (cacheDirHash mismatch); stop it manually before uninstalling",
		}, nil
	}

	hasShutdownCap := slices.Contains(hello.Capabilities, "shutdown")
	if !hasShutdownCap || strings.TrimSpace(hello.InstanceID) == "" {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Reason:        "legacy_v1_no_flush_receipt",
			Message:       "daemon lacks flush-verified shutdown capability or instanceId; stop it manually",
		}, nil
	}
	if gotHash == "" || wantHash == "" {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Reason:        "cache_dir_hash_missing",
			Message:       "running daemon did not report cacheDirHash (legacy version); stop it manually before uninstalling",
		}, nil
	}

	peerPID := hello.PID
	if creds, credErr := inspectPeerCredentials(conn); credErr == nil {
		if !creds.SameUID || creds.PID <= 0 || creds.PID != hello.PID {
			return port.DaemonShutdownResult{
				Action:        "failed",
				RunningBefore: true,
				DaemonVersion: hello.Version,
				PID:           hello.PID,
				Reason:        "peer_credential_mismatch",
				Message:       fmt.Sprintf("OS peer credential mismatch (helloPID=%d peerPID=%d sameUID=%v)", hello.PID, creds.PID, creds.SameUID),
			}, nil
		}
		peerPID = creds.PID
	} else if !errors.Is(credErr, errPeerCredUnsupported) {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Reason:        "peer_credential_error",
			Message:       fmt.Sprintf("inspect peer credentials: %v", credErr),
		}, nil
	}
	if peerPID <= 0 {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			Reason:        "invalid_peer_pid",
			Message:       "daemon returned non-positive PID",
		}, nil
	}

	// Latch pending shutdown step in the uninstall journal strictly BEFORE sending IPC shutdown.
	if onBeforeIPC != nil {
		target := port.DaemonTargetInfo{
			Running:        true,
			PID:            peerPID,
			InstanceID:     hello.InstanceID,
			Version:        hello.Version,
			HasShutdownCap: true,
			CacheDirHash:   gotHash,
		}
		if cbErr := onBeforeIPC(target); cbErr != nil {
			return port.DaemonShutdownResult{
				Action:        "failed",
				RunningBefore: true,
				DaemonVersion: hello.Version,
				PID:           peerPID,
				Reason:        "before_ipc_aborted",
				RequestID:     reqID,
				Message:       cbErr.Error(),
			}, cbErr
		}
	}

	_ = conn.SetDeadline(time.Now().Add(shutdownIOTimeout))
	sdReq, _ := json.Marshal(Request{ID: reqID, RequestID: reqID, Type: "shutdown"})
	if _, err := conn.Write(append(sdReq, '\n')); err != nil {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           peerPID,
			Method:        "ipc_shutdown",
			Reason:        "shutdown_ipc_failed",
			RequestID:     reqID,
			Message:       fmt.Sprintf("write shutdown request: %v", err),
		}, nil
	}
	sdLine, sdOversized, sdErr := readBoundedLine(reader, 64*1024)
	if sdErr != nil || sdOversized {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           peerPID,
			Method:        "ipc_shutdown",
			Reason:        "shutdown_ipc_failed",
			RequestID:     reqID,
			Message:       fmt.Sprintf("read shutdown ACK: %v", sdErr),
		}, nil
	}
	var ack struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(sdLine, &ack) != nil || ack.Type != "ok" {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           peerPID,
			Method:        "ipc_shutdown",
			Reason:        "shutdown_ipc_rejected",
			RequestID:     reqID,
			Message:       fmt.Sprintf("unexpected shutdown reply type %q", ack.Type),
		}, nil
	}
	_ = conn.Close()

	// Wait for all 4 exit conditions: endpoint missing, daemon-live.lock dead/absent,
	// PID dead (when peerPID != os.Getpid()), and matching per-request shutdown receipt written.
	deadline := time.Now().Add(3 * time.Second)
	var receipt port.DaemonShutdownReceipt
	var hasReceipt bool
	endpointGone := false
	liveGone := false
	pidGone := false

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			break
		}
		if runtime.GOOS == "windows" {
			c2, dErr := dialLocal(ctx, sock, 50*time.Millisecond)
			if c2 != nil {
				_ = c2.Close()
				endpointGone = false
			} else {
				endpointGone = isEndpointMissing(sock, dErr)
			}
		} else {
			_, sErr := os.Lstat(sock)
			endpointGone = os.IsNotExist(sErr)
		}
		liveGone = !isLiveLockAlive()
		if _, sErr := os.Lstat(liveLockPath); sErr == nil {
			live, _, _ := paths.CheckLockLiveness(liveLockPath)
			liveGone = live == paths.LockDead
		}
		pidGone = peerPID == os.Getpid() || paths.ProbePIDLiveness(peerPID) == paths.LockDead

		rec, ok, _ := c.InspectLastShutdownReceipt(reqID, hello.InstanceID)
		if ok {
			receipt = rec
			hasReceipt = true
		}
		if endpointGone && liveGone && pidGone && hasReceipt {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	if !hasReceipt {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           peerPID,
			Method:        "ipc_shutdown",
			Reason:        "daemon_flush_unverified",
			RequestID:     reqID,
			Message:       "daemon shutdown receipt missing or did not match instanceId/requestId",
		}, nil
	}
	if receipt.PID != peerPID {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           peerPID,
			Method:        "ipc_shutdown",
			Reason:        "daemon_flush_unverified",
			RequestID:     reqID,
			Message:       fmt.Sprintf("shutdown receipt PID %d did not match peer PID %d", receipt.PID, peerPID),
		}, nil
	}
	if !receipt.OK || receipt.TimedOut || receipt.Panicked || receipt.ConnDrainTimedOut || receipt.CleanupSockErr != "" || len(receipt.StageErrors) > 0 || len(receipt.PersistenceErrors) > 0 {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           peerPID,
			Method:        "ipc_shutdown",
			Reason:        "daemon_flush_unverified",
			RequestID:     reqID,
			Message:       fmt.Sprintf("daemon reported shutdown/flush failure (timedOut=%v panicked=%v drainTimedOut=%v cleanupErr=%q stageErrors=%v persistenceErrors=%v)", receipt.TimedOut, receipt.Panicked, receipt.ConnDrainTimedOut, receipt.CleanupSockErr, receipt.StageErrors, receipt.PersistenceErrors),
		}, nil
	}
	if !endpointGone || !liveGone || !pidGone {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           peerPID,
			Method:        "ipc_shutdown",
			Reason:        "daemon_exit_timeout",
			RequestID:     reqID,
			Message:       fmt.Sprintf("daemon exit incomplete (endpointGone=%v liveGone=%v pidGone=%v)", endpointGone, liveGone, pidGone),
		}, nil
	}

	return port.DaemonShutdownResult{
		Action:        "shutdown",
		RunningBefore: true,
		DaemonVersion: hello.Version,
		PID:           peerPID,
		Method:        "ipc_shutdown",
		RequestID:     reqID,
		Message:       fmt.Sprintf("gracefully shut down daemon %s with verified flush receipt", hello.Version),
	}, nil
}

// InspectLastShutdownReceipt loads and validates the per-request isolated shutdown receipt (read-only).
func (c *Controller) InspectLastShutdownReceipt(requestID, expectedInstanceID string) (port.DaemonShutdownReceipt, bool, error) {
	reqID := strings.ToLower(strings.TrimSpace(requestID))
	p := receiptPathForRequest(c.effectiveLockDir(), reqID)
	raw, err := paths.ReadBoundedRegularFile(p, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.DaemonShutdownReceipt{}, false, nil
		}
		return port.DaemonShutdownReceipt{}, false, err
	}
	var rec port.DaemonShutdownReceipt
	if err := json.Unmarshal(raw, &rec); err != nil {
		return port.DaemonShutdownReceipt{}, false, err
	}
	if rec.StageErrors == nil {
		rec.StageErrors = []string{}
	}
	if rec.PersistenceErrors == nil {
		rec.PersistenceErrors = []string{}
	}
	if reqID != "" && !strings.EqualFold(rec.RequestID, reqID) {
		return port.DaemonShutdownReceipt{}, false, nil
	}
	if expectedInstanceID != "" && rec.InstanceID != expectedInstanceID {
		return port.DaemonShutdownReceipt{}, false, nil
	}
	return rec, true, nil
}

// RemoveShutdownReceipt deletes the per-request isolated shutdown receipt file if present.
func (c *Controller) RemoveShutdownReceipt(requestID string) error {
	reqID := strings.ToLower(strings.TrimSpace(requestID))
	if !isValidShutdownRequestID(reqID) {
		return nil
	}
	p := receiptPathForRequest(c.effectiveLockDir(), reqID)
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// IsPIDDead reports whether the given OS process ID is confirmed dead.
func (c *Controller) IsPIDDead(pid int) bool {
	if pid <= 0 {
		return false
	}
	return paths.ProbePIDLiveness(pid) == paths.LockDead
}

// isLockInactive reports true strictly when lockPath is confirmed absent (ENOENT)
// or exists and CheckLockLiveness confirms LockDead. Existing LockAlive or LockUnknown
// (corrupt/unparseable/unreadable) locks return false (not confirmed inactive).
func isLockInactive(lockPath string) bool {
	if _, err := os.Lstat(lockPath); os.IsNotExist(err) {
		return true
	}
	live, _, _ := paths.CheckLockLiveness(lockPath)
	return live == paths.LockDead
}

// ShutdownIfOutdated coordinates daemon-upgrade.lock (never locking daemon-start.lock to prevent
// startup deadlocks), verifies strict semver ordering (never letting an older client kill a newer
// daemon or an incomparable "dev" build), prefers capability-negotiated IPC "shutdown", and enforces
// all four OS-peer-verified checks before legacy v1 PID termination.
func ShutdownIfOutdated(ctx context.Context, socketPath, cacheDir, expectedVersion string) (port.DaemonShutdownResult, error) {
	if socketPath != "" {
		validSock, err := paths.ValidateSocketPath(socketPath)
		if err != nil {
			return port.DaemonShutdownResult{
				Action:  "failed",
				Reason:  "invalid_socket_path",
				Message: err.Error(),
			}, nil
		}
		socketPath = validSock
	}
	cwd, _ := os.Getwd()
	isolated := paths.IsSocketPathInsideCacheDir(runtime.GOOS, socketPath, cacheDir, cwd)
	return shutdownIfOutdated(ctx, socketPath, cacheDir, expectedVersion, isolated)
}

func shutdownIfOutdated(ctx context.Context, socketPath, cacheDir, expectedVersion string, isolated bool) (port.DaemonShutdownResult, error) {
	sock := strings.TrimSpace(socketPath)
	if sock == "" {
		return port.DaemonShutdownResult{
			Action:  "skipped",
			Reason:  "empty_socket_path",
			Message: "empty daemon socket path",
		}, nil
	}

	lockDir := strings.TrimSpace(cacheDir)
	if lockDir == "" {
		lockDir = filepath.Dir(sock)
	}
	if cacheLockPath := paths.LifecycleCacheLockPath(lockDir); cacheLockPath != "" {
		unlockL2, acq, lErr := paths.TryAcquireSharedLock(cacheLockPath)
		if lErr != nil {
			return port.DaemonShutdownResult{
				Action:  "failed",
				Reason:  "lock_error",
				Message: fmt.Sprintf("acquire lifecycle-cache.flock: %v", lErr),
			}, nil
		}
		if !acq {
			return port.DaemonShutdownResult{
				Action:  "failed",
				Reason:  "uninstall_in_progress",
				Message: port.ErrUninstallInProgress.Error(),
			}, nil
		}
		defer unlockL2()
	}
	upgradeLockPath := filepath.Join(lockDir, "daemon-upgrade.lock")
	unlockUpgrade, lockErr := paths.AcquireFileLock(upgradeLockPath, upgradeLockStaleAge, upgradeLockWaitBudget)
	if lockErr != nil {
		return port.DaemonShutdownResult{
			Action:  "failed",
			Reason:  "lock_error",
			Message: fmt.Sprintf("acquire daemon-upgrade.lock: %v", lockErr),
		}, nil
	}
	defer unlockUpgrade()

	liveLockPath := filepath.Join(lockDir, "daemon-live.lock")

	// 1. Dial endpoint; clean stale socket if present, or skip cleanly only when endpoint is
	// confirmed missing and daemon-live.lock is inactive.
	conn, dialErr := dialLocal(ctx, sock, 250*time.Millisecond)
	if dialErr != nil {
		if isStaleSocketPath(sock, dialErr) {
			if !isLockInactive(liveLockPath) {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Reason:  "daemon_live_lock_active",
					Message: "stale socket detected while daemon-live.lock is still active",
				}, nil
			}
			if !isolated {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Reason:  "stale_socket_not_isolated",
					Method:  "stale_socket",
					Message: fmt.Sprintf("refusing to remove stale socket %s automatically: endpoint isolation to cacheDir is not proven; remove it manually", sock),
				}, nil
			}
			if rmErr := removeStaleSocketPath(sock); rmErr != nil {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Reason:  "remove_stale_socket_failed",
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
		if (ctx == nil || ctx.Err() == nil) && isEndpointMissing(sock, dialErr) {
			if !isLockInactive(liveLockPath) {
				return port.DaemonShutdownResult{
					Action:  "failed",
					Reason:  "daemon_live_lock_active",
					Message: "daemon socket missing while daemon-live.lock is still active",
				}, nil
			}
			return port.DaemonShutdownResult{
				Action:  "skipped",
				Reason:  "not_running",
				Message: "companion daemon not running",
			}, nil
		}
		return port.DaemonShutdownResult{
			Action:  "failed",
			Reason:  "dial_failed",
			Message: fmt.Sprintf("dial daemon endpoint: %v", dialErr),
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

	// 2b. Verify CacheDirHash ownership before version arbitration, IPC shutdown, or legacy PID fallback.
	wantHash := expectedCacheDirHash(cacheDir)
	gotHash := strings.TrimSpace(hello.CacheDirHash)
	if gotHash == "" {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Reason:        "cache_dir_hash_missing",
			Message:       "running daemon did not report cacheDirHash (legacy version); stop it manually before upgrading",
		}, nil
	}
	if wantHash == "" || !strings.EqualFold(gotHash, wantHash) {
		return port.DaemonShutdownResult{
			Action:        "failed",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Reason:        "cache_dir_hash_mismatch",
			Message:       "running daemon belongs to a different cache directory (cacheDirHash mismatch); stop it manually",
		}, nil
	}

	// 3. Strict semver version arbitration: NEVER kill newer daemon or incomparable version.
	cmp, comparable := CompareSemver(hello.Version, expectedVersion)
	if !comparable {
		return port.DaemonShutdownResult{
			Action:        "skipped",
			Reason:        "incomparable_version",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       fmt.Sprintf("incomparable versions (running=%q expected=%q); skipping shutdown", hello.Version, expectedVersion),
		}, nil
	}
	if cmp == 0 {
		return port.DaemonShutdownResult{
			Action:        "skipped",
			Reason:        "up_to_date",
			RunningBefore: true,
			DaemonVersion: hello.Version,
			PID:           hello.PID,
			Message:       "daemon version matches current binary",
		}, nil
	}
	if cmp > 0 {
		return port.DaemonShutdownResult{
			Action:        "skipped",
			Reason:        "newer_daemon_running",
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
		if !waitForDaemonExit(ctx, sock, lockDir, isolated) {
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

	if !waitForDaemonExit(ctx, sock, lockDir, isolated) {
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

func waitForDaemonExit(ctx context.Context, sock, lockDir string, isolated bool) bool {
	deadline := time.Now().Add(shutdownExitWait)
	startLockPath := filepath.Join(lockDir, "daemon-start.lock")
	liveLockPath := filepath.Join(lockDir, "daemon-live.lock")
	for time.Now().Before(deadline) {
		if ctx != nil && ctx.Err() != nil {
			return false
		}
		chk, pErr := Probe(ctx, sock, 80*time.Millisecond)
		if chk.StaleSocket {
			if isolated {
				_ = removeStaleSocketPath(sock)
			}
			time.Sleep(25 * time.Millisecond)
			continue
		}
		if pErr == nil && !chk.Running && !chk.StaleSocket &&
			isLockInactive(startLockPath) && isLockInactive(liveLockPath) {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	return false
}

// CompareSemver parses strict major.minor.patch[-prerelease] versions (optional leading 'v') via domain semver.
// Returns (-1, true) if a < b, (0, true) if a == b, (1, true) if a > b, or (0, false) if either is non-semver (e.g. "dev").
func CompareSemver(a, b string) (int, bool) {
	return semver.Compare(a, b)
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
	// CLI routing strictly requires argv[1] == "daemon" (no leading global flags).
	subcmd := strings.ToLower(strings.TrimSpace(argv[1]))
	if subcmd != "daemon" {
		return fmt.Errorf("subcommand is %q, want \"daemon\"", subcmd)
	}
	var explicitSock string
	for i := 2; i < len(argv); i++ {
		arg := strings.TrimSpace(argv[i])
		if arg == "--socket" && i+1 < len(argv) {
			explicitSock = strings.TrimSpace(argv[i+1])
			i++
		} else if strings.HasPrefix(arg, "--socket=") {
			explicitSock = strings.TrimSpace(strings.TrimPrefix(arg, "--socket="))
		}
	}
	if explicitSock != "" && strings.TrimSpace(expectedSocketPath) != "" {
		if filepath.Clean(explicitSock) != filepath.Clean(expectedSocketPath) {
			return fmt.Errorf("daemon socket %q does not match target %q", explicitSock, expectedSocketPath)
		}
	}
	return nil
}
