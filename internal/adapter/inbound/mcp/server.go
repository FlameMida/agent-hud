package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	// DefaultRenderTimeout is the 220ms internal competition deadline leaving >=30ms headroom
	// for JSON-RPC serialization and framing so resources/read always generates <=250ms.
	DefaultRenderTimeout = 220 * time.Millisecond
	defaultMaxInFlight   = 2
	maxCachedFrames      = 64
	shutdownBudget       = app.DefaultShutdownBudget
	maxFrameBytes        = 4 << 20 // 4 MiB per NDJSON request line
)

var errFrameTooLarge = errors.New("frame exceeds maximum size")

type contextLedgerFlusher interface {
	FlushWithContext(ctx context.Context, now time.Time) error
}

// Options configures the stdio MCP server.
type Options struct {
	Version         string
	Render          port.RenderUseCase
	Ledger          port.LedgerStore
	SWRFlusher      port.Flusher
	QueueFlushers   []port.Flusher
	Flushers        []port.Flusher
	BaseEnv         map[string]string
	RenderTimeout   time.Duration
	MaxInFlight     int
	MaxCachedFrames int
	NowFn           func() time.Time
}

type cachedFrame struct {
	text                 string
	seq                  uint64
	scopeKey             string
	isValidEmpty         bool
	frameExpiresAtUnixMs int64
	updatedAt            time.Time
}

// Server serves Codex custom statusline MCP JSON-RPC 2.0 requests over newline-delimited stdio
// with bounded concurrency, decoupled compute/commit 220ms hard deadlines, activity-expiry-aware
// fallback frames, and bounded <=450ms shutdown flushing.
type Server struct {
	opts      Options
	wmu       sync.Mutex
	nowFn     func() time.Time
	sem       chan struct{}
	seq       atomic.Uint64
	closing   atomic.Bool
	maxCached int

	frameMu    sync.Mutex
	frames     map[string]cachedFrame
	winningSeq map[string]uint64
	activeRefs map[string]int
}

// NewServer constructs a stdio MCP server.
func NewServer(opts Options) *Server {
	if opts.Version == "" {
		opts.Version = "2.0.2"
	}
	if opts.RenderTimeout <= 0 {
		opts.RenderTimeout = DefaultRenderTimeout
	}
	maxInFlight := opts.MaxInFlight
	if maxInFlight <= 0 {
		maxInFlight = defaultMaxInFlight
	}
	maxCached := opts.MaxCachedFrames
	if maxCached <= 0 {
		maxCached = maxCachedFrames
	}
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Server{
		opts:       opts,
		nowFn:      nowFn,
		sem:        make(chan struct{}, maxInFlight),
		maxCached:  maxCached,
		frames:     make(map[string]cachedFrame),
		winningSeq: make(map[string]uint64),
		activeRefs: make(map[string]int),
	}
}

// Serve runs the NDJSON JSON-RPC 2.0 loop until stdin EOF, context cancellation, or write error,
// strictly writing only JSON-RPC response lines to w and executing bounded shutdown flushing.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	// Hold L1b (binary) -> L2 (cache) shared lifecycle locks across the full server lifetime
	// including bounded shutdown flushing, so a running MCP server using a different XDG_CACHE_HOME
	// still blocks --purge-binary. Defers release L2 then L1b strictly AFTER s.shutdown().
	if s.opts.BaseEnv != nil {
		if binLock := paths.LifecycleBinaryLockPath(s.opts.BaseEnv); binLock != "" {
			unlockBin, acq, err := paths.TryAcquireSharedLock(binLock)
			if err != nil {
				return err
			}
			if !acq {
				return port.ErrUninstallInProgress
			}
			defer unlockBin()
		}
		if cacheLock := paths.LifecycleCacheLockPath(paths.CacheDir(s.opts.BaseEnv)); cacheLock != "" {
			unlockCache, acq, err := paths.TryAcquireSharedLock(cacheLock)
			if err != nil {
				return err
			}
			if !acq {
				return port.ErrUninstallInProgress
			}
			defer unlockCache()
		}
	}
	defer s.shutdown()

	if r == nil || w == nil {
		return nil
	}

	type lineResult struct {
		line             []byte
		err              error
		eofAfterOversize bool
	}
	serveDone := make(chan struct{})
	defer close(serveDone)

	linesCh := make(chan lineResult, 1)
	go func() {
		defer close(linesCh)
		br := bufio.NewReaderSize(r, 64*1024)
		for {
			line, eofAfter, err := readBoundedLine(br, maxFrameBytes)
			select {
			case linesCh <- lineResult{line: line, err: err, eofAfterOversize: eofAfter}:
			case <-ctx.Done():
				return
			case <-serveDone:
				return
			}
			if err != nil && (!errors.Is(err, errFrameTooLarge) || eofAfter) {
				return
			}
		}
	}()

	for {
		if ctx.Err() != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case res, ok := <-linesCh:
			if !ok {
				return nil
			}
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(res.err, errFrameTooLarge) {
				if wErr := s.writeResp(w, rpcResponse{
					JSONRPC: "2.0",
					ID:      json.RawMessage("null"),
					Error:   &rpcError{Code: codeParseError, Message: "Parse error: frame too large"},
				}); wErr != nil {
					return wErr
				}
				if res.eofAfterOversize {
					return nil
				}
				continue
			}
			if res.err != nil && !errors.Is(res.err, io.EOF) {
				return res.err
			}

			trimmed := bytes.TrimSpace(res.line)
			if len(trimmed) > 0 {
				if resp, shouldReply := s.handleLine(ctx, trimmed); shouldReply {
					if wErr := s.writeResp(w, resp); wErr != nil {
						return wErr
					}
				}
			}

			if errors.Is(res.err, io.EOF) {
				return nil
			}
		}
	}
}

// HandleJSONRPC processes a single JSON-RPC 2.0 request line and returns the serialized response
// (or nil for notifications). Safe for concurrent callers sharing the bounded worker pool.
func (s *Server) HandleJSONRPC(ctx context.Context, raw []byte) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	resp, shouldReply := s.handleLine(ctx, trimmed)
	if !shouldReply {
		return nil
	}
	data, err := json.Marshal(resp)
	if err != nil {
		return nil
	}
	return data
}

func (s *Server) shutdown() {
	s.closing.Store(true)

	var queues app.MultiFlusher
	if len(s.opts.QueueFlushers) > 0 {
		queues = append(queues, s.opts.QueueFlushers...)
	}
	if len(s.opts.Flushers) > 0 {
		queues = append(queues, s.opts.Flushers...)
	}
	var drainQueues port.Flusher
	if len(queues) > 0 {
		drainQueues = queues
	}

	var flushLedger port.Flusher
	if s.opts.Ledger != nil {
		ledger := s.opts.Ledger
		nowFn := s.nowFn
		flushLedger = app.FlusherFunc(func(ctx context.Context) error {
			if cl, ok := ledger.(contextLedgerFlusher); ok {
				return cl.FlushWithContext(ctx, nowFn())
			}
			return ledger.Flush(nowFn())
		})
	}

	app.RunShutdownCoordinator(shutdownBudget, s.opts.SWRFlusher, drainQueues, flushLedger, time.Now)
}

func (s *Server) handleLine(ctx context.Context, raw []byte) (rpcResponse, bool) {
	if !json.Valid(raw) {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: codeParseError, Message: "Parse error"},
		}, true
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope == nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: codeInvalidRequest, Message: "Invalid Request"},
		}, true
	}

	idRaw, hasID := envelope["id"]

	var method string
	if mRaw, ok := envelope["method"]; !ok || json.Unmarshal(mRaw, &method) != nil || method == "" {
		replyID := json.RawMessage("null")
		if hasID && len(bytes.TrimSpace(idRaw)) > 0 {
			replyID = bytes.Clone(bytes.TrimSpace(idRaw))
		}
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      replyID,
			Error:   &rpcError{Code: codeInvalidRequest, Message: "Invalid Request"},
		}, true
	}

	// JSON-RPC 2.0 notifications omit "id" and MUST NOT receive a response.
	if !hasID {
		return rpcResponse{}, false
	}

	replyID := bytes.Clone(bytes.TrimSpace(idRaw))
	if len(replyID) == 0 {
		replyID = json.RawMessage("null")
	}

	result, rErr := s.dispatch(ctx, method, envelope["params"])
	if rErr != nil {
		return rpcResponse{
			JSONRPC: "2.0",
			ID:      replyID,
			Error:   rErr,
		}, true
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      replyID,
		Result:  result,
	}, true
}

func (s *Server) dispatch(ctx context.Context, method string, paramsRaw json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		protoVer := DefaultProtocolVersion
		if len(paramsRaw) > 0 {
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if json.Unmarshal(paramsRaw, &p) == nil && strings.TrimSpace(p.ProtocolVersion) != "" {
				protoVer = strings.TrimSpace(p.ProtocolVersion)
			}
		}
		return map[string]any{
			"protocolVersion": protoVer,
			"capabilities": map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "agent-hud",
				"version": s.opts.Version,
			},
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{
			"tools": []any{statuslineToolDescriptor},
		}, nil

	case "tools/call":
		var p struct {
			Name string `json:"name"`
		}
		if len(paramsRaw) == 0 || json.Unmarshal(paramsRaw, &p) != nil || p.Name != ToolName {
			return nil, &rpcError{Code: codeInvalidParams, Message: "Unknown tool name"}
		}
		return map[string]any{
			"content": []map[string]any{
				{
					"type": "text",
					"text": "The Agent HUD statusline resource is " + ResourceURI + ".",
				},
			},
		}, nil

	case "resources/list":
		return map[string]any{
			"resources": []map[string]any{
				{
					"name":     "footer",
					"uri":      ResourceURI,
					"mimeType": "application/json",
				},
			},
		}, nil

	case "resources/templates/list":
		return map[string]any{
			"resourceTemplates": []any{},
		}, nil

	case "resources/read":
		return s.handleResourceRead(ctx, paramsRaw)

	default:
		return nil, &rpcError{Code: codeMethodNotFound, Message: "Method not found"}
	}
}

func (s *Server) handleResourceRead(ctx context.Context, paramsRaw json.RawMessage) (any, *rpcError) {
	var p struct {
		URI  string          `json:"uri"`
		Meta json.RawMessage `json:"_meta"`
	}
	if len(paramsRaw) == 0 || json.Unmarshal(paramsRaw, &p) != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: "Invalid parameters"}
	}
	if p.URI != ResourceURI {
		return nil, &rpcError{Code: codeInvalidParams, Message: "Unknown resource URI"}
	}

	// Extract Codex StatuslineState snapshot gracefully: malformed/missing _meta MUST degrade
	// to empty state instead of returning a JSON-RPC error (which would stop Codex polling).
	stateJSON := []byte("{}")
	if len(bytes.TrimSpace(p.Meta)) > 0 {
		var metaObj map[string]json.RawMessage
		if json.Unmarshal(p.Meta, &metaObj) == nil && metaObj != nil {
			if rawState, ok := metaObj[CodexStateMetaKey]; ok {
				trimmed := bytes.TrimSpace(rawState)
				if len(trimmed) > 0 && trimmed[0] == '{' {
					stateJSON = trimmed
				}
			}
		}
	}

	text := s.renderSafe(ctx, stateJSON)
	return map[string]any{
		"contents": []map[string]any{
			{
				"uri":      ResourceURI,
				"mimeType": "application/json",
				"text":     text,
			},
		},
	}, nil
}

func (s *Server) renderSafe(ctx context.Context, stateJSON []byte) (resultText string) {
	resultText = "null"
	defer func() {
		if recover() != nil {
			resultText = "null"
		}
	}()

	if s.opts.Render == nil {
		return "null"
	}

	threadID, cwd := extractThreadMeta(stateJSON)
	scopeKey := encodeMCPScopeKey(cwd)
	threadKey := threadID
	if threadKey == "" {
		threadKey = "default:" + scopeKey
	}

	effEnv := make(map[string]string, len(s.opts.BaseEnv)+1)
	for k, v := range s.opts.BaseEnv {
		effEnv[k] = v
	}
	if strings.TrimSpace(cwd) != "" {
		effEnv["PWD"] = cwd
	} else {
		// Missing thread.workspace.cwd MUST NOT inherit BaseEnv["PWD"].
		delete(effEnv, "PWD")
		cwd = ""
	}

	req := port.RenderRequest{
		HostID:   "codex",
		RawStdin: stateJSON,
		Env:      effEnv,
		CWD:      cwd,
		Format:   "uitree",
	}

	// Non-blocking acquire on bounded worker pool (maxInFlight=2): when full, degrade IMMEDIATELY!
	select {
	case s.sem <- struct{}{}:
	default:
		return s.degradeFrame(threadKey, scopeKey, 0, req)
	}

	s.frameMu.Lock()
	reqSeq := s.seq.Add(1)
	s.activeRefs[threadKey]++
	s.frameMu.Unlock()
	defer func() {
		s.frameMu.Lock()
		s.activeRefs[threadKey]--
		s.cleanupThreadLocked(threadKey)
		s.frameMu.Unlock()
	}()

	absDeadline := s.nowFn().Add(s.opts.RenderTimeout)
	renderCtx, cancel := context.WithTimeout(ctx, s.opts.RenderTimeout)

	type workerResult struct {
		text         string
		expiryMs     int64
		commitFn     func()
		validFrame   bool
		isValidEmpty bool
	}
	resCh := make(chan workerResult, 1)

	go func() {
		defer func() {
			<-s.sem
		}()
		var out workerResult
		defer func() {
			if recover() != nil {
				out = workerResult{}
			}
			resCh <- out
		}()

		if dec, ok := s.opts.Render.(port.DeferredCommitRenderUseCase); ok {
			prep, err := dec.PrepareRender(renderCtx, req)
			if err != nil {
				return
			}
			trimmed := bytes.TrimSpace(prep.Output)
			if len(trimmed) > 0 && json.Valid(trimmed) {
				isEmpty := bytes.Equal(trimmed, []byte("null"))
				out = workerResult{
					text:         string(trimmed),
					expiryMs:     prep.NextActivityExpiryUnixMs,
					commitFn:     prep.Commit,
					validFrame:   true,
					isValidEmpty: isEmpty,
				}
			}
			return
		}

		// Legacy non-deferred RenderUseCase fallback.
		raw, err := s.opts.Render.Render(renderCtx, req)
		if err != nil {
			return
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 && json.Valid(trimmed) {
			isEmpty := bytes.Equal(trimmed, []byte("null"))
			out = workerResult{
				text:         string(trimmed),
				validFrame:   true,
				isValidEmpty: isEmpty,
			}
		}
	}()

	timer := time.NewTimer(s.opts.RenderTimeout)
	defer timer.Stop()

	select {
	case res := <-resCh:
		if !res.validFrame {
			cancel()
			return s.degradeFrame(threadKey, scopeKey, reqSeq, req)
		}
		// Strict per-thread atomic winning gate checked BEFORE cancel() is invoked:
		// ctx.Err() == nil && !closing && now.Before(absDeadline) && reqSeq > winningSeq[threadKey].
		s.frameMu.Lock()
		now := s.nowFn()
		prevWin := s.winningSeq[threadKey]
		won := ctx.Err() == nil &&
			renderCtx.Err() == nil &&
			!s.closing.Load() &&
			now.Before(absDeadline) &&
			reqSeq > prevWin
		if won {
			s.storeCachedFrameLocked(threadKey, cachedFrame{
				text:                 res.text,
				seq:                  reqSeq,
				scopeKey:             scopeKey,
				isValidEmpty:         res.isValidEmpty,
				frameExpiresAtUnixMs: res.expiryMs,
				updatedAt:            now,
			})
		}
		s.frameMu.Unlock()
		cancel()

		if !won {
			return s.degradeFrame(threadKey, scopeKey, reqSeq, req)
		}
		// Winning branch (including legal "null"): non-blocking Commit() (enqueues onto AsyncCommitQueue when configured).
		if res.commitFn != nil {
			res.commitFn()
		}
		return res.text

	case <-timer.C:
		// Hard deadline hit: abandon slow worker immediately (worker NEVER calls commitFn or storeCachedFrame).
		cancel()
		return s.degradeFrame(threadKey, scopeKey, reqSeq, req)

	case <-ctx.Done():
		cancel()
		return s.degradeFrame(threadKey, scopeKey, reqSeq, req)
	}
}

func (s *Server) cleanupThreadLocked(threadKey string) {
	if s.activeRefs[threadKey] > 0 {
		return
	}
	delete(s.activeRefs, threadKey)
	if _, inFrames := s.frames[threadKey]; !inFrames {
		delete(s.winningSeq, threadKey)
	}
}

func (s *Server) evictOneFrameLocked() {
	// Prefer evicting the oldest idle entry (activeRefs == 0) and clean up its winningSeq immediately.
	var oldestIdleKey string
	var oldestIdleTime time.Time
	for k, f := range s.frames {
		if s.activeRefs[k] > 0 {
			continue
		}
		if oldestIdleKey == "" || f.updatedAt.Before(oldestIdleTime) {
			oldestIdleKey = k
			oldestIdleTime = f.updatedAt
		}
	}
	if oldestIdleKey != "" {
		delete(s.frames, oldestIdleKey)
		s.cleanupThreadLocked(oldestIdleKey)
		return
	}

	// All cached entries have activeRefs > 0: evict oldest frame content ONLY, preserving winningSeq!
	var oldestKey string
	var oldestTime time.Time
	for k, f := range s.frames {
		if oldestKey == "" || f.updatedAt.Before(oldestTime) {
			oldestKey = k
			oldestTime = f.updatedAt
		}
	}
	if oldestKey != "" {
		delete(s.frames, oldestKey)
	}
}

func (s *Server) storeCachedFrameLocked(threadKey string, frame cachedFrame) {
	if frame.seq <= s.winningSeq[threadKey] {
		return
	}
	s.winningSeq[threadKey] = frame.seq
	if _, exists := s.frames[threadKey]; !exists && len(s.frames) >= s.maxCached {
		s.evictOneFrameLocked()
	}
	s.frames[threadKey] = frame
}

func (s *Server) resolveDegradeFromCacheLocked(
	threadKey, reqScopeKey string,
	entryWinSeq uint64,
	checkSuperseded bool,
	nowMs int64,
) (string, bool) {
	if cf, ok := s.frames[threadKey]; ok && cf.scopeKey == reqScopeKey {
		if cf.isValidEmpty {
			return "null", true
		}
		if cf.text != "" && cf.text != "null" && (cf.frameExpiresAtUnixMs == 0 || nowMs < cf.frameExpiresAtUnixMs) {
			return cf.text, true
		}
	}
	if checkSuperseded && s.winningSeq[threadKey] > entryWinSeq {
		return "null", true
	}
	return "", false
}

func (s *Server) degradeFrame(threadKey, reqScopeKey string, reqSeq uint64, req port.RenderRequest) string {
	nowMs := s.nowFn().UnixMilli()

	// 1. Pre-check inside frameMu:
	//    - Pool-full requests (reqSeq == 0) atomically snapshot entryWinSeq and pin activeRefs[threadKey]++.
	//    - Worker-pool requests (reqSeq > 0) already pinned activeRefs[threadKey] in renderSafe.
	s.frameMu.Lock()
	pinnedHere := false
	entryWinSeq := reqSeq
	if reqSeq == 0 {
		entryWinSeq = s.winningSeq[threadKey]
		s.activeRefs[threadKey]++
		pinnedHere = true
	}
	if pinnedHere {
		defer func() {
			s.frameMu.Lock()
			s.activeRefs[threadKey]--
			s.cleanupThreadLocked(threadKey)
			s.frameMu.Unlock()
		}()
	}

	if out, decided := s.resolveDegradeFromCacheLocked(threadKey, reqScopeKey, entryWinSeq, reqSeq > 0, nowMs); decided {
		s.frameMu.Unlock()
		return out
	}
	s.frameMu.Unlock()

	// 2. Lock-free stdin-only fallback outside frameMu (zero collectors, zero disk IO, zero app locks).
	candidate := "null"
	if dec, ok := s.opts.Render.(port.DeferredCommitRenderUseCase); ok {
		if out, err := dec.RenderFallback(req); err == nil {
			trimmed := bytes.TrimSpace(out)
			if len(trimmed) > 0 && json.Valid(trimmed) {
				candidate = string(trimmed)
			}
		}
	}

	// 3. Post-check inside frameMu before returning candidate: discard stale fallback if any newer winner
	//    committed during RenderFallback (including "null", frame eviction, or workspace scope switch).
	nowMs = s.nowFn().UnixMilli()
	s.frameMu.Lock()
	if out, decided := s.resolveDegradeFromCacheLocked(threadKey, reqScopeKey, entryWinSeq, true, nowMs); decided {
		s.frameMu.Unlock()
		return out
	}
	s.frameMu.Unlock()
	return candidate
}

func encodeMCPScopeKey(rawCWD string) string {
	if strings.TrimSpace(rawCWD) == "" {
		return "0:"
	}
	return "1:" + filepath.Clean(rawCWD)
}

func extractThreadMeta(stateJSON []byte) (threadID, cwd string) {
	var probe struct {
		Thread *struct {
			ID        string `json:"id"`
			Workspace *struct {
				CWD string `json:"cwd"`
			} `json:"workspace"`
		} `json:"thread"`
	}
	if json.Unmarshal(stateJSON, &probe) == nil && probe.Thread != nil {
		threadID = strings.TrimSpace(probe.Thread.ID)
		if probe.Thread.Workspace != nil && strings.TrimSpace(probe.Thread.Workspace.CWD) != "" {
			// Preserve raw non-empty CWD verbatim including legal trailing spaces.
			cwd = probe.Thread.Workspace.CWD
		}
	}
	return threadID, cwd
}

func (s *Server) writeResp(w io.Writer, resp rpcResponse) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err = w.Write(data)
	return err
}

func readBoundedLine(br *bufio.Reader, limit int) ([]byte, bool, error) {
	var buf []byte
	for {
		frag, err := br.ReadSlice('\n')
		if len(buf)+len(frag) > limit {
			eofAfter := err != nil && !errors.Is(err, bufio.ErrBufferFull)
			// Discard the remainder of the oversized line cleanly so subsequent requests still parse.
			if errors.Is(err, bufio.ErrBufferFull) {
				for {
					_, dErr := br.ReadSlice('\n')
					if !errors.Is(dErr, bufio.ErrBufferFull) {
						if dErr != nil {
							eofAfter = true
						}
						break
					}
				}
			}
			return nil, eofAfter, errFrameTooLarge
		}
		buf = append(buf, frag...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return buf, false, err
	}
}
