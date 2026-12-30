package daemon

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

type contextLedgerFlusher interface {
	FlushWithContext(ctx context.Context, now time.Time) error
}

const (
	defaultIdleTimeout       = 15 * time.Second
	defaultProbeTimeout      = 150 * time.Millisecond
	defaultRenderReqTimeout  = 850 * time.Millisecond
	defaultStartupLockStale  = 3 * time.Second
	defaultStartupLockWait   = 2 * time.Second
	defaultShutdownDrainWait = 500 * time.Millisecond
)

// ServerConfig configures the local companion IPC daemon.
type ServerConfig struct {
	SocketPath               string
	SocketIsolated           *bool
	CacheDir                 string
	DataDir                  string
	IdleTimeout              time.Duration
	ShutdownDrainWait        time.Duration
	Version                  string
	Render                   port.RenderUseCase
	Ledger                   port.LedgerStore
	CostState                port.CostStateStore
	SWRFlusher               port.Flusher
	QueueFlushers            []port.Flusher
	PersistenceErrors        port.PersistenceErrorRecorder
	StopPeriodicFlush        func()
	StopPeriodicFlushBounded func(timeout time.Duration) error
	CleanupSockHook          func() error
	NowFn                    func() time.Time
	Env                      map[string]string
	MaxConcurrentRender      int
}

// Server serves concurrent NDJSON render/hello/ping requests over a local IPC socket or Windows Named Pipe.
type Server struct {
	cfg          ServerConfig
	started      time.Time
	instanceID   string
	cacheDirHash string

	stateMu           sync.Mutex
	activeConns       int64
	inFlight          int64
	shuttingDown      bool
	shutdownRequestID string
	idleTimer         *time.Timer

	activeGauge atomic.Int64
	renderSem   chan struct{}
}

// NewServer creates a companion daemon server.
func NewServer(cfg ServerConfig) *Server {
	maxConc := cfg.MaxConcurrentRender
	if maxConc <= 0 {
		maxConc = runtime.NumCPU() * 2
		if maxConc < 8 {
			maxConc = 8
		}
	}
	return &Server{
		cfg:       cfg,
		renderSem: make(chan struct{}, maxConc),
	}
}

// Run starts the companion daemon with startup-lock singleton convergence, stale socket recovery,
// zero-connection idle protection, bounded concurrent rendering, and clean ledger flush + unlink on exit.
func (s *Server) Run(ctx context.Context) error {
	if s.cfg.IdleTimeout <= 0 {
		return fmt.Errorf("idle timeout must be > 0 (got %v)", s.cfg.IdleTimeout)
	}
	cwd, _ := os.Getwd()
	sockPath := s.cfg.SocketPath
	var isolated bool
	if sockPath != "" {
		validSock, vErr := paths.ValidateSocketPath(sockPath)
		if vErr != nil {
			return vErr
		}
		sockPath = validSock
		if s.cfg.SocketIsolated != nil {
			isolated = *s.cfg.SocketIsolated
		} else {
			isolated = paths.IsSocketPathInsideCacheDir(runtime.GOOS, sockPath, s.cfg.CacheDir, cwd)
			if !isolated && s.cfg.Env != nil {
				isolated = paths.IsCacheIsolatedSocketPath(runtime.GOOS, sockPath, s.cfg.Env, cwd)
			}
		}
	} else {
		target, rErr := paths.ResolveRuntimeSocketTarget(s.cfg.Env)
		if rErr != nil {
			return rErr
		}
		sockPath = target.Path
		isolated = target.Isolated
		if s.cfg.SocketIsolated != nil {
			isolated = *s.cfg.SocketIsolated
		}
	}
	if strings.TrimSpace(sockPath) == "" {
		return errors.New("cannot resolve daemon socket path")
	}

	if s.cfg.CacheDir != "" {
		s.cacheDirHash = paths.CacheDirHashFromDir(runtime.GOOS, s.cfg.CacheDir, cwd)
	} else {
		s.cacheDirHash = paths.CacheDirHashForOS(runtime.GOOS, s.cfg.Env, cwd)
	}

	dataDir := s.cfg.DataDir
	if strings.TrimSpace(dataDir) != "" {
		binLockPath := filepath.Join(dataDir, "bin", "lifecycle-binary.flock")
		unlockBin, acq, bErr := paths.TryAcquireSharedLock(binLockPath)
		if bErr != nil {
			return fmt.Errorf("acquire binary lifecycle lock: %w", bErr)
		}
		if !acq {
			return port.ErrUninstallInProgress
		}
		defer unlockBin()
	}

	lockDir := s.cfg.CacheDir
	if strings.TrimSpace(lockDir) == "" {
		lockDir = filepath.Dir(sockPath)
	}
	cacheLockPath := paths.LifecycleCacheLockPath(lockDir)
	if cacheLockPath != "" {
		unlockCache, acq, cErr := paths.TryAcquireSharedLock(cacheLockPath)
		if cErr != nil {
			return fmt.Errorf("acquire cache lifecycle lock: %w", cErr)
		}
		if !acq {
			return port.ErrUninstallInProgress
		}
		defer unlockCache()
	}

	lockPath := filepath.Join(lockDir, "daemon-start.lock")
	unlock, err := paths.AcquireFileLock(lockPath, defaultStartupLockStale, defaultStartupLockWait)
	if err != nil {
		return fmt.Errorf("acquire daemon startup lock: %w", err)
	}

	// Inside startup lock: probe existing endpoint to converge concurrent startups or clean stale sockets.
	probeRes, _ := ProbeWithExpectedCacheDir(ctx, sockPath, s.cacheDirHash, defaultProbeTimeout)
	if probeRes.Running {
		if s.cacheDirHash != "" && strings.EqualFold(probeRes.CacheDirHash, s.cacheDirHash) {
			unlock()
			return nil
		}
		unlock()
		return fmt.Errorf("daemon endpoint %s is already served by a daemon with incompatible cacheDirHash (got %q, want %q); stop it manually or use a distinct socket", sockPath, probeRes.CacheDirHash, s.cacheDirHash)
	}
	liveLockPath := filepath.Join(lockDir, "daemon-live.lock")
	unlockLive, liveErr := paths.AcquireFileLock(liveLockPath, 24*time.Hour, defaultStartupLockWait)
	if liveErr != nil {
		unlock()
		return fmt.Errorf("acquire daemon-live.lock: %w", liveErr)
	}

	if probeRes.StaleSocket {
		if !isolated {
			unlockLive()
			unlock()
			return fmt.Errorf("refusing to remove stale socket %s automatically: endpoint isolation to cacheDir is not proven; remove it manually", sockPath)
		}
		if rmErr := removeStaleSocketPath(sockPath); rmErr != nil {
			unlockLive()
			unlock()
			return fmt.Errorf("clean stale socket %s: %w", sockPath, rmErr)
		}
	}

	ln, cleanupSock, err := listenLocal(sockPath)
	if err != nil {
		unlockLive()
		// One last read-only race check in case another instance for the SAME cacheDir finished binding just before our listen.
		if retryRes, _ := ProbeWithExpectedCacheDir(ctx, sockPath, s.cacheDirHash, defaultProbeTimeout); retryRes.Running {
			if s.cacheDirHash != "" && strings.EqualFold(retryRes.CacheDirHash, s.cacheDirHash) {
				unlock()
				return nil
			}
			unlock()
			return fmt.Errorf("daemon endpoint %s is already served by a daemon with incompatible cacheDirHash (got %q, want %q); stop it manually or use a distinct socket", sockPath, retryRes.CacheDirHash, s.cacheDirHash)
		}
		unlock()
		return fmt.Errorf("listen %s: %w", sockPath, err)
	}
	defer unlockLive()

	s.instanceID = newDaemonInstanceID()
	unlock()

	s.started = time.Now()
	serveCtx, serveCancel := context.WithCancel(ctx)
	defer serveCancel()

	var closeOnce sync.Once
	closeListener := func() {
		closeOnce.Do(func() {
			_ = ln.Close()
		})
	}

	// Arm idle timer immediately upon listen so zero-connection orphaned launches auto-exit too.
	s.stateMu.Lock()
	s.idleTimer = time.AfterFunc(s.cfg.IdleTimeout, func() {
		s.stateMu.Lock()
		if s.activeConns == 0 && s.inFlight == 0 && !s.shuttingDown {
			s.shuttingDown = true
			s.stateMu.Unlock()
			serveCancel()
			closeListener()
			return
		}
		s.stateMu.Unlock()
	})
	s.stateMu.Unlock()

	// Cancel watcher closes listener immediately when parent ctx is canceled (e.g. SIGINT/SIGTERM).
	go func() {
		<-serveCtx.Done()
		s.stateMu.Lock()
		s.shuttingDown = true
		if s.idleTimer != nil {
			s.idleTimer.Stop()
		}
		s.stateMu.Unlock()
		closeListener()
	}()

	var connWG sync.WaitGroup
	for {
		conn, aErr := ln.Accept()
		if aErr != nil {
			if serveCtx.Err() != nil || errors.Is(aErr, net.ErrClosed) {
				break
			}
			// Transient accept error: brief pause unless shutting down.
			select {
			case <-serveCtx.Done():
			case <-time.After(10 * time.Millisecond):
				continue
			}
			break
		}

		s.stateMu.Lock()
		if s.shuttingDown {
			s.stateMu.Unlock()
			_ = conn.Close()
			break
		}
		s.activeConns++
		s.activeGauge.Store(s.activeConns)
		if s.idleTimer != nil {
			s.idleTimer.Stop()
		}
		s.stateMu.Unlock()

		connWG.Add(1)
		go func(c net.Conn) {
			defer connWG.Done()
			defer s.onConnClosed()
			s.handleConn(serveCtx, c, func() {
				s.stateMu.Lock()
				s.shuttingDown = true
				if s.idleTimer != nil {
					s.idleTimer.Stop()
				}
				s.stateMu.Unlock()
				serveCancel()
				closeListener()
			})
		}(conn)
	}

	// Determine total teardown budget BEFORE Step 1 so periodic flush stop, connection drain,
	// and shutdown coordinator all share one strict bounded budget.
	s.stateMu.Lock()
	reqID := s.shutdownRequestID
	s.stateMu.Unlock()
	normReqID := strings.ToLower(strings.TrimSpace(reqID))
	totalBudget := app.DefaultShutdownBudget
	if isValidShutdownRequestID(normReqID) {
		// Explicit uninstall shutdown allows up to 1.5s bounded flush so 150ms+ drains do not race the queue cap.
		totalBudget = 1500 * time.Millisecond
	}
	teardownStart := time.Now()

	// Strict teardown order:
	// 1. Stop and join periodic ledger flusher within a bounded slice of totalBudget.
	periodicBudget := totalBudget / 3
	if periodicBudget > 250*time.Millisecond {
		periodicBudget = 250 * time.Millisecond
	}
	periodicFlushTimedOut := false
	periodicFlushErr := ""
	if s.cfg.StopPeriodicFlushBounded != nil {
		if pErr := s.cfg.StopPeriodicFlushBounded(periodicBudget); pErr != nil {
			periodicFlushTimedOut = true
			periodicFlushErr = "periodic_flush: " + pErr.Error()
		}
	} else if s.cfg.StopPeriodicFlush != nil {
		legacyDone := make(chan struct{})
		go func() {
			defer close(legacyDone)
			s.cfg.StopPeriodicFlush()
		}()
		timer := time.NewTimer(periodicBudget)
		select {
		case <-legacyDone:
			timer.Stop()
		case <-timer.C:
			periodicFlushTimedOut = true
			periodicFlushErr = "periodic_flush: stop timed out"
		}
	}

	// 2. Bounded graceful drain of in-flight connections constrained by remaining totalBudget.
	drainWait := s.cfg.ShutdownDrainWait
	if drainWait <= 0 {
		drainWait = defaultShutdownDrainWait
	}
	if rem := totalBudget - time.Since(teardownStart); rem < drainWait {
		if rem < 0 {
			rem = 0
		}
		drainWait = rem
	}
	connDrainTimedOut := false
	drainDone := make(chan struct{})
	go func() {
		connWG.Wait()
		close(drainDone)
	}()
	if drainWait <= 0 {
		select {
		case <-drainDone:
		default:
			connDrainTimedOut = true
		}
	} else {
		drainTimer := time.NewTimer(drainWait)
		select {
		case <-drainDone:
			drainTimer.Stop()
		case <-drainTimer.C:
			connDrainTimedOut = true
		}
	}

	// 3. Bounded shutdown coordinator: SWR -> queues/snapshots -> CostLedger flush.
	var drainQueues port.Flusher
	if len(s.cfg.QueueFlushers) > 0 {
		drainQueues = app.MultiFlusher(s.cfg.QueueFlushers)
	}
	nowFn := s.cfg.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	var flushLedger port.Flusher
	if s.cfg.Ledger != nil {
		ledger := s.cfg.Ledger
		flushLedger = app.FlusherFunc(func(fctx context.Context) error {
			if cl, ok := ledger.(contextLedgerFlusher); ok {
				return cl.FlushWithContext(fctx, nowFn())
			}
			return ledger.Flush(nowFn())
		})
	}
	remaining := totalBudget - time.Since(teardownStart)
	var sdReport app.ShutdownReport
	if remaining <= 0 {
		// Never pass <= 0 to RunShutdownCoordinatorWithResult, which would reset it to 450ms.
		sdReport = app.ShutdownReport{
			OK:       false,
			TimedOut: true,
			Errors:   []string{"shutdown coordinator budget exhausted"},
		}
	} else {
		sdReport = app.RunShutdownCoordinatorWithResult(remaining, s.cfg.SWRFlusher, drainQueues, flushLedger, time.Now)
	}
	if periodicFlushTimedOut {
		sdReport.OK = false
		sdReport.TimedOut = true
		if periodicFlushErr != "" {
			sdReport.Errors = append(sdReport.Errors, periodicFlushErr)
		}
	}

	// 4. Clean up local socket endpoint and capture any non-ENOENT error.
	cleanupErr := cleanupSock()
	if cleanupErr == nil && s.cfg.CleanupSockHook != nil {
		cleanupErr = s.cfg.CleanupSockHook()
	}
	cleanupErrStr := ""
	if cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
		cleanupErrStr = cleanupErr.Error()
	}

	// 5. Snapshot PersistenceErrorTracker and atomically write per-request isolated receipt
	//    (or daemon-last-shutdown.json for idle/signal exit) BEFORE releasing daemon-live.lock -> L2 -> L1b.
	pErrs := []string{}
	if s.cfg.PersistenceErrors != nil {
		if snap := s.cfg.PersistenceErrors.SnapshotErrors(); len(snap) > 0 {
			pErrs = snap
		}
	}
	stageErrs := sdReport.Errors
	if stageErrs == nil {
		stageErrs = []string{}
	}
	receipt := port.DaemonShutdownReceipt{
		InstanceID:        s.instanceID,
		PID:               os.Getpid(),
		RequestID:         normReqID,
		OK:                !periodicFlushTimedOut && sdReport.OK && !connDrainTimedOut && cleanupErrStr == "" && len(pErrs) == 0,
		TimedOut:          periodicFlushTimedOut || sdReport.TimedOut,
		Panicked:          sdReport.Panicked,
		ConnDrainTimedOut: connDrainTimedOut,
		CleanupSockErr:    cleanupErrStr,
		StageErrors:       stageErrs,
		PersistenceErrors: pErrs,
		CompletedAtUnixMs: time.Now().UTC().UnixMilli(),
	}
	if rErr := writeShutdownReceiptAtomic(receiptPathForRequest(lockDir, normReqID), receipt); rErr != nil {
		return fmt.Errorf("write shutdown receipt: %w", rErr)
	}
	return nil
}

func newDaemonInstanceID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%d-%d-%s", os.Getpid(), time.Now().UTC().UnixNano(), hex.EncodeToString(b[:]))
}

func writeShutdownReceiptAtomic(target string, receipt port.DaemonShutdownReceipt) error {
	if strings.TrimSpace(target) == "" {
		return nil
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	if int64(len(encoded)) > paths.MaxStateFileBytes {
		return fmt.Errorf("shutdown receipt exceeds %d bytes: %w", paths.MaxStateFileBytes, paths.ErrFileTooLarge)
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Server) onConnClosed() {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if s.activeConns > 0 {
		s.activeConns--
	}
	s.activeGauge.Store(s.activeConns)
	if s.activeConns == 0 && s.inFlight == 0 && !s.shuttingDown && s.idleTimer != nil {
		s.idleTimer.Reset(s.cfg.IdleTimeout)
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn, triggerShutdown func()) {
	defer func() { _ = conn.Close() }()

	// Close connection proactively when daemon shuts down so blocked readers unblock cleanly.
	stopWatch := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	defer stopWatch()

	reader := bufio.NewReaderSize(conn, 64*1024)
	var writeMu sync.Mutex
	writeJSON := func(v any) error {
		encoded, err := json.Marshal(v)
		if err != nil {
			return err
		}
		encoded = append(encoded, '\n')
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_, err = conn.Write(encoded)
		return err
	}

	for {
		line, oversized, err := readBoundedLine(reader, MaxLineBytes)
		if oversized {
			_ = writeJSON(ErrorResponse{
				Type:    "error",
				Code:    "payload_too_large",
				Message: "NDJSON frame exceeds 1 MiB limit",
			})
			return
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return
			}
			return
		}
		if len(line) == 0 {
			continue
		}

		var req Request
		if uErr := json.Unmarshal(line, &req); uErr != nil {
			if wErr := writeJSON(ErrorResponse{
				Type:    "error",
				Code:    "invalid_request",
				Message: "malformed JSON request",
			}); wErr != nil {
				return
			}
			continue
		}

		switch strings.ToLower(strings.TrimSpace(req.Type)) {
		case "hello":
			if req.Protocol != 0 && req.Protocol != ProtocolVersion {
				if wErr := writeJSON(ErrorResponse{
					ID:      req.ID,
					Type:    "error",
					Code:    "unsupported_protocol",
					Message: fmt.Sprintf("unsupported protocol version %d (supported: %d)", req.Protocol, ProtocolVersion),
				}); wErr != nil {
					return
				}
				continue
			}
			helloResp := HelloResponse{
				ID:           req.ID,
				Type:         "hello_ok",
				Protocol:     ProtocolVersion,
				Version:      s.cfg.Version,
				PID:          os.Getpid(),
				InstanceID:   s.instanceID,
				CacheDirHash: s.cacheDirHash,
				Capabilities: []string{"render", "ping", "shutdown", "pi_usage_v2"},
			}
			if wErr := writeJSON(helloResp); wErr != nil {
				return
			}

		case "shutdown":
			reqID := strings.TrimSpace(req.RequestID)
			if reqID == "" {
				reqID = strings.TrimSpace(req.ID)
			}
			if reqID != "" {
				s.stateMu.Lock()
				if s.shutdownRequestID == "" {
					s.shutdownRequestID = reqID
				}
				s.stateMu.Unlock()
			}
			// Strictly write and flush OK ACK BEFORE triggering serveCtx cancellation so the
			// caller reliably observes confirmation while Run() proceeds to drain & Ledger.Flush().
			_ = writeJSON(OKResponse{
				ID:   req.ID,
				Type: "ok",
			})
			if triggerShutdown != nil {
				triggerShutdown()
			}
			return

		case "ping":
			uptime := int64(time.Since(s.started).Seconds())
			if uptime < 0 {
				uptime = 0
			}
			if wErr := writeJSON(PongResponse{
				ID:                req.ID,
				Type:              "pong",
				Version:           s.cfg.Version,
				PID:               os.Getpid(),
				CacheDirHash:      s.cacheDirHash,
				ActiveConnections: s.activeGauge.Load(),
				UptimeSec:         uptime,
			}); wErr != nil {
				return
			}

		case "render":
			resp := s.executeRender(ctx, req)
			if wErr := writeJSON(resp); wErr != nil {
				return
			}

		default:
			if wErr := writeJSON(ErrorResponse{
				ID:      req.ID,
				Type:    "error",
				Code:    "invalid_request",
				Message: fmt.Sprintf("unknown request type %q", req.Type),
			}); wErr != nil {
				return
			}
		}
	}
}

func (s *Server) executeRender(ctx context.Context, req Request) RenderResponse {
	start := time.Now()
	resp := RenderResponse{
		ID:    req.ID,
		Type:  "render_result",
		OK:    true,
		Lines: []string{},
		Width: req.Width,
	}
	if s.cfg.Render == nil {
		return resp
	}

	// Track in-flight render count and acquire bounded worker concurrency semaphore.
	s.stateMu.Lock()
	s.inFlight++
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.stateMu.Unlock()
	defer func() {
		s.stateMu.Lock()
		if s.inFlight > 0 {
			s.inFlight--
		}
		if s.activeConns == 0 && s.inFlight == 0 && !s.shuttingDown && s.idleTimer != nil {
			s.idleTimer.Reset(s.cfg.IdleTimeout)
		}
		s.stateMu.Unlock()
	}()

	renderCtx, cancel := context.WithTimeout(ctx, defaultRenderReqTimeout)
	defer cancel()

	select {
	case s.renderSem <- struct{}{}:
		defer func() { <-s.renderSem }()
	case <-renderCtx.Done():
		resp.OK = false
		resp.ElapsedMs = time.Since(start).Milliseconds()
		return resp
	}

	hostID := strings.TrimSpace(req.Host)
	if hostID == "" {
		hostID = "pi"
	}
	effEnv := mergeAllowlistedEnv(s.cfg.Env, req.Env)
	cwd := ""
	if strings.TrimSpace(req.CWD) != "" {
		// Preserve raw non-empty CWD verbatim including legal trailing spaces.
		cwd = req.CWD
		if effEnv == nil {
			effEnv = make(map[string]string, 1)
		}
		effEnv["PWD"] = cwd
	} else if effEnv != nil && strings.TrimSpace(effEnv["PWD"]) != "" {
		cwd = effEnv["PWD"]
	}

	// IPC ConfigPath is NEVER elevated to CLI explicit config trust; monotonic offline tightening
	// guarantees online clients cannot relax an offline daemon and offline clients stay strictly offline.
	daemonOffline := isEnvOfflineTruthy(s.cfg.Env)
	reqOffline := daemonOffline || (req.Offline != nil && *req.Offline)
	renderReq := port.RenderRequest{
		HostID:              hostID,
		RawStdin:            req.Payload,
		Env:                 effEnv,
		WidthOverride:       req.Width,
		ConfigPath:          req.ConfigPath,
		IsCLIExplicitConfig: false,
		CWD:                 cwd,
		Offline:             reqOffline,
		GatewayHost:         strings.TrimSpace(req.GatewayHost),
	}
	var out []byte
	var err error
	if rwm, ok := s.cfg.Render.(port.RenderWithMetaUseCase); ok {
		res, rErr := rwm.RenderWithMeta(renderCtx, renderReq)
		out = res.Output
		resp.HudNormalHeight = res.HudNormalHeight
		resp.HudHasNotice = res.HudHasNotice
		resp.HudLineRoles = res.HudLineRoles
		resp.NextActivityExpiryUnixMs = res.NextActivityExpiryUnixMs
		resp.SessionStateRevision = res.SessionStateRevision
		resp.SessionSourceGen = res.SessionSourceGen
		resp.SessionLeafEntryID = res.SessionLeafEntryID
		resp.SessionRevisionResyncNeeded = res.SessionRevisionResyncNeeded
		resp.SessionMigrationPrefixTargets = res.SessionMigrationPrefixTargets
		resp.SessionAccountingVersion = res.SessionAccountingVersion
		err = rErr
	} else {
		out, err = s.cfg.Render.Render(renderCtx, renderReq)
	}
	resp.ElapsedMs = time.Since(start).Milliseconds()
	if err != nil {
		resp.OK = false
		return resp
	}
	trimmed := strings.TrimSuffix(string(out), "\n")
	if trimmed != "" {
		resp.Lines = strings.Split(trimmed, "\n")
	}
	return resp
}

var allowedDaemonEnvKeys = map[string]struct{}{
	"NO_COLOR":            {},
	"TERM":                {},
	"HOME":                {},
	"USERPROFILE":         {},
	"LINES":               {},
	"PI_CODING_AGENT_DIR": {},
}

func mergeAllowlistedEnv(base, overlay map[string]string) map[string]string {
	if len(base) == 0 && len(overlay) == 0 {
		return nil
	}
	merged := make(map[string]string, len(base)+len(allowedDaemonEnvKeys))
	for k, v := range base {
		merged[k] = v
	}
	for k, v := range overlay {
		if _, allowed := allowedDaemonEnvKeys[k]; allowed {
			merged[k] = v
		}
	}
	return merged
}

func isEnvOfflineTruthy(env map[string]string) bool {
	if len(env) == 0 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(env["AGENT_HUD_OFFLINE"])) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// Dial opens a local IPC connection (Unix domain socket on POSIX, Named Pipe on Windows).
func Dial(ctx context.Context, socketPath string, timeout time.Duration) (net.Conn, error) {
	return dialLocal(ctx, socketPath, timeout)
}

// Probe performs a read-only ping check against socketPath without spawning or modifying a daemon.
func Probe(ctx context.Context, socketPath string, timeout time.Duration) (port.DaemonCheck, error) {
	if timeout <= 0 {
		timeout = defaultProbeTimeout
	}
	res := port.DaemonCheck{SocketPath: socketPath}
	if strings.TrimSpace(socketPath) == "" {
		err := errors.New("empty socket path")
		res.Warning = err.Error()
		return res, err
	}

	conn, err := dialLocal(ctx, socketPath, timeout)
	if err != nil {
		if isStaleSocketPath(socketPath, err) {
			res.StaleSocket = true
			return res, err
		}
		if (ctx == nil || ctx.Err() == nil) && isEndpointMissing(socketPath, err) {
			return res, nil
		}
		res.Warning = fmt.Sprintf("daemon probe dial failed: %v", err)
		return res, err
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(timeout))
	pingBytes, _ := json.Marshal(Request{ID: "probe", Type: "ping"})
	if _, wErr := conn.Write(append(pingBytes, '\n')); wErr != nil {
		res.Warning = fmt.Sprintf("daemon probe write failed: %v", wErr)
		return res, wErr
	}

	r := bufio.NewReaderSize(conn, 8*1024)
	line, oversized, rErr := readBoundedLine(r, 64*1024)
	if oversized {
		err := errors.New("oversized probe response")
		res.Warning = err.Error()
		return res, err
	}
	if rErr != nil {
		res.Warning = fmt.Sprintf("daemon probe read failed: %v", rErr)
		return res, rErr
	}

	var pong PongResponse
	if uErr := json.Unmarshal(line, &pong); uErr != nil || pong.Type != "pong" {
		err := errors.New("invalid pong response")
		res.Warning = err.Error()
		return res, err
	}
	res.Running = true
	res.Version = pong.Version
	res.PID = pong.PID
	res.ActiveConnections = int(pong.ActiveConnections)
	res.CacheDirHash = strings.TrimSpace(pong.CacheDirHash)
	return res, nil
}

// ProbeWithExpectedCacheDir performs a read-only probe and records a non-blocking warning
// when a running daemon omits or mismatches expectedCacheDirHash.
func ProbeWithExpectedCacheDir(ctx context.Context, socketPath, expectedCacheDirHash string, timeout time.Duration) (port.DaemonCheck, error) {
	res, err := Probe(ctx, socketPath, timeout)
	if err != nil || !res.Running || expectedCacheDirHash == "" {
		return res, err
	}
	if res.CacheDirHash == "" {
		res.Warning = "running daemon did not report cacheDirHash (legacy version); stop it manually if switching cache directories"
	} else if !strings.EqualFold(res.CacheDirHash, expectedCacheDirHash) {
		res.Warning = "running daemon belongs to a different cache directory (cacheDirHash mismatch)"
	}
	return res, nil
}
