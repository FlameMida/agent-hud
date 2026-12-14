package daemon

import (
	"bufio"
	"context"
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
	SocketPath          string
	CacheDir            string
	IdleTimeout         time.Duration
	Version             string
	Render              port.RenderUseCase
	Ledger              port.LedgerStore
	CostState           port.CostStateStore
	SWRFlusher          port.Flusher
	QueueFlushers       []port.Flusher
	NowFn               func() time.Time
	Env                 map[string]string
	MaxConcurrentRender int
}

// Server serves concurrent NDJSON render/hello/ping requests over a local IPC socket or Windows Named Pipe.
type Server struct {
	cfg     ServerConfig
	started time.Time

	stateMu      sync.Mutex
	activeConns  int64
	inFlight     int64
	shuttingDown bool
	idleTimer    *time.Timer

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
	sockPath := strings.TrimSpace(s.cfg.SocketPath)
	if sockPath == "" {
		sockPath = paths.RuntimeSocketPath(s.cfg.Env)
	}
	if sockPath == "" {
		return errors.New("cannot resolve daemon socket path")
	}

	lockDir := strings.TrimSpace(s.cfg.CacheDir)
	if lockDir == "" {
		lockDir = filepath.Dir(sockPath)
	}
	lockPath := filepath.Join(lockDir, "daemon-start.lock")

	unlock, err := paths.AcquireFileLock(lockPath, defaultStartupLockStale, defaultStartupLockWait)
	if err != nil {
		return fmt.Errorf("acquire daemon startup lock: %w", err)
	}

	// Inside startup lock: probe existing endpoint to converge concurrent startups or clean stale sockets.
	probeRes, _ := Probe(ctx, sockPath, defaultProbeTimeout)
	if probeRes.Running {
		unlock()
		return nil
	}
	if probeRes.StaleSocket {
		if rmErr := removeStaleSocketPath(sockPath); rmErr != nil {
			unlock()
			return fmt.Errorf("clean stale socket %s: %w", sockPath, rmErr)
		}
	}

	ln, cleanupSock, err := listenLocal(sockPath)
	if err != nil {
		// One last race check in case another instance finished binding just before our listen.
		if retryRes, _ := Probe(ctx, sockPath, defaultProbeTimeout); retryRes.Running {
			unlock()
			return nil
		}
		unlock()
		return fmt.Errorf("listen %s: %w", sockPath, err)
	}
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

	// Bounded graceful drain of in-flight connections.
	drainDone := make(chan struct{})
	go func() {
		connWG.Wait()
		close(drainDone)
	}()
	select {
	case <-drainDone:
	case <-time.After(defaultShutdownDrainWait):
	}

	// Unified 450ms bounded shutdown: SWR (<=50ms) -> queues/snapshots (<=150ms) -> reserved >=150ms CostLedger flush.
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
	app.RunShutdownCoordinator(app.DefaultShutdownBudget, s.cfg.SWRFlusher, drainQueues, flushLedger, time.Now)
	cleanupSock()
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
				Capabilities: []string{"render", "ping", "shutdown"},
			}
			if s.cfg.CostState != nil && strings.TrimSpace(req.SessionID) != "" {
				host := strings.TrimSpace(req.Host)
				if host == "" {
					host = "pi"
				}
				if cs, ok := s.cfg.CostState.Load(host, strings.TrimSpace(req.SessionID)); ok {
					helloResp.SessionStateRevision = cs.StateRevision
					helloResp.SessionSourceGen = cs.SourceGen
					helloResp.SessionLeafEntryID = cs.LastLeafEntryID
				}
			}
			if wErr := writeJSON(helloResp); wErr != nil {
				return
			}

		case "shutdown":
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
		resp.NextActivityExpiryUnixMs = res.NextActivityExpiryUnixMs
		resp.SessionStateRevision = res.SessionStateRevision
		resp.SessionSourceGen = res.SessionSourceGen
		resp.SessionLeafEntryID = res.SessionLeafEntryID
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
	"NO_COLOR":    {},
	"TERM":        {},
	"HOME":        {},
	"USERPROFILE": {},
	"LINES":       {},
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
		return res, errors.New("empty socket path")
	}

	conn, err := dialLocal(ctx, socketPath, timeout)
	if err != nil {
		if isStaleSocketPath(socketPath, err) {
			res.StaleSocket = true
		}
		return res, err
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(timeout))
	pingBytes, _ := json.Marshal(Request{ID: "probe", Type: "ping"})
	if _, wErr := conn.Write(append(pingBytes, '\n')); wErr != nil {
		return res, wErr
	}

	r := bufio.NewReaderSize(conn, 8*1024)
	line, oversized, rErr := readBoundedLine(r, 64*1024)
	if oversized {
		return res, errors.New("oversized probe response")
	}
	if rErr != nil {
		return res, rErr
	}

	var pong PongResponse
	if uErr := json.Unmarshal(line, &pong); uErr != nil || pong.Type != "pong" {
		return res, errors.New("invalid pong response")
	}
	res.Running = true
	res.Version = pong.Version
	res.PID = pong.PID
	res.ActiveConnections = int(pong.ActiveConnections)
	return res, nil
}
