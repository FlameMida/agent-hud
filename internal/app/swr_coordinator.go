package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	swrMaxEntriesPerDomain = 64
	swrIdleEvictAfter      = 10 * time.Minute
	swrMaxStaleAge         = 60 * time.Second
	swrBreakerThreshold    = 3
	swrBreakerCooldown     = 30 * time.Second
	swrBgProbeTimeout      = 700 * time.Millisecond
)

type swrEntry struct {
	domain        string
	key           string
	hasData       bool
	state         hud.CanonicalState
	updatedAt     time.Time
	lastAccess    time.Time
	fileMtimeNano int64
	fileSize      int64

	nextProbeVersion uint64
	storedVersion    uint64

	consecutiveFailures int
	openUntil           time.Time
	halfOpenInFlight    bool

	inflightCh chan struct{}
	refreshing bool
}

// SWRCoordinator provides data-domain-scoped stale-while-revalidate caching and per-key
// circuit breaking (3 consecutive CollectStatusFailedOrTimeout -> 30s cooldown with single
// half-open recovery probe) for long-lived MCP and Daemon processes.
type SWRCoordinator struct {
	nowFn    func() time.Time
	bgCtx    context.Context
	bgCancel context.CancelFunc

	mu       sync.Mutex
	closed   bool
	domains  map[string]map[string]*swrEntry
	activeBg int
	bgIdleCh chan struct{}
}

// NewSWRCoordinator constructs a domain-scoped SWRCoordinator with an injectable clock.
func NewSWRCoordinator(_ []port.Collector, nowFn func() time.Time) *SWRCoordinator {
	if nowFn == nil {
		nowFn = time.Now
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &SWRCoordinator{
		nowFn:    nowFn,
		bgCtx:    bgCtx,
		bgCancel: bgCancel,
		domains:  make(map[string]map[string]*swrEntry),
	}
}

// Collect retrieves cached telemetry for col's real data domain or executes a bounded
// cold-first probe / background singleflight refresh with 3x/30s circuit breaking.
func (c *SWRCoordinator) Collect(ctx context.Context, col port.Collector, input hud.CanonicalState, readOnly bool) (hud.CanonicalState, bool) {
	if c == nil || col == nil {
		return hud.CanonicalState{}, false
	}
	domain := strings.ToLower(strings.TrimSpace(col.Name()))
	if domain == "" {
		domain = "default"
	}
	key, filePath := resolveSWRDomainKey(domain, input)
	if key == "" {
		return hud.CanonicalState{}, false
	}

	var curMtime, curSize int64
	if filePath != "" {
		if fi, err := os.Stat(filePath); err == nil && !fi.IsDir() {
			curMtime = fi.ModTime().UnixNano()
			curSize = fi.Size()
		}
	}

	now := c.nowFn()
	freshTTL := swrFreshTTLForDomain(domain)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return hud.CanonicalState{}, false
	}
	ent := c.getOrCreateEntryLocked(domain, key, now)
	ent.lastAccess = now

	fileChanged := filePath != "" && ent.hasData && (ent.fileMtimeNano != curMtime || ent.fileSize != curSize)
	age := now.Sub(ent.updatedAt)

	// 1. Fresh hit (does not touch circuit breaker counters).
	if ent.hasData && !fileChanged && age >= 0 && age <= freshTTL {
		out := cloneCanonicalState(ent.state)
		c.mu.Unlock()
		return out, true
	}

	// 2. Stale hit (<= maxStale): return stale immediately and trigger singleflight background refresh if allowed.
	if ent.hasData && age >= 0 && age <= swrMaxStaleAge {
		out := cloneCanonicalState(ent.state)
		if !readOnly && !ent.refreshing && ent.inflightCh == nil && c.canStartProbeLocked(ent, now) {
			ent.refreshing = true
			ent.nextProbeVersion++
			ver := ent.nextProbeVersion
			c.trackBgStartLocked()
			probeInput := cloneCanonicalState(input)
			c.mu.Unlock()
			go c.runBackgroundRefresh(col, ent, probeInput, ver, filePath)
			return out, true
		}
		c.mu.Unlock()
		return out, true
	}

	// 3. Cold miss (or expired > maxStale): readOnly cannot probe.
	if readOnly {
		c.mu.Unlock()
		return hud.CanonicalState{}, false
	}

	// If another foreground probe for this exact key is already running, join it (singleflight).
	if ent.inflightCh != nil {
		waitCh := ent.inflightCh
		c.mu.Unlock()
		select {
		case <-waitCh:
			c.mu.Lock()
			defer c.mu.Unlock()
			if ent.hasData {
				return cloneCanonicalState(ent.state), true
			}
			return hud.CanonicalState{}, false
		case <-ctx.Done():
			return hud.CanonicalState{}, false
		}
	}

	// Check circuit breaker before starting a foreground probe.
	if !c.canStartProbeLocked(ent, now) {
		c.mu.Unlock()
		return hud.CanonicalState{}, false
	}

	ent.nextProbeVersion++
	ver := ent.nextProbeVersion
	waitCh := make(chan struct{})
	ent.inflightCh = waitCh
	probeInput := cloneCanonicalState(input)
	c.mu.Unlock()

	type probeOutcome struct {
		state  hud.CanonicalState
		status port.CollectStatus
		err    error
		ok     bool
	}
	doneCh := make(chan probeOutcome, 1)

	go func() {
		st := cloneCanonicalState(probeInput)
		var status port.CollectStatus
		var pErr error
		ok := true
		defer func() {
			if recover() != nil {
				ok = false
				status = port.CollectStatusFailedOrTimeout
			}
			doneCh <- probeOutcome{state: st, status: status, err: pErr, ok: ok}
		}()
		status, pErr = runCollectorWithStatus(ctx, col, &st)
	}()

	select {
	case res := <-doneCh:
		c.mu.Lock()
		c.finishProbeLocked(ent, ver, res.state, res.status, res.ok, filePath, c.nowFn())
		if ent.inflightCh == waitCh {
			ent.inflightCh = nil
			close(waitCh)
		}
		hasData := res.ok && (res.status == port.CollectStatusOK || res.status == port.CollectStatusDegraded)
		var out hud.CanonicalState
		if hasData {
			out = cloneCanonicalState(res.state)
		}
		c.mu.Unlock()
		return out, hasData

	case <-ctx.Done():
		// Caller deadline/cancel hit before probe completed: record timeout failure if DeadlineExceeded
		// and release waiter slot so subsequent callers aren't blocked by a rogue goroutine.
		isTimeout := errors.Is(ctx.Err(), context.DeadlineExceeded)
		c.mu.Lock()
		if isTimeout {
			c.recordFailureLocked(ent, c.nowFn())
		} else {
			ent.halfOpenInFlight = false
		}
		if ent.inflightCh == waitCh {
			ent.inflightCh = nil
			close(waitCh)
		}
		c.mu.Unlock()
		return hud.CanonicalState{}, false
	}
}

func (c *SWRCoordinator) runBackgroundRefresh(col port.Collector, ent *swrEntry, input hud.CanonicalState, ver uint64, filePath string) {
	defer func() {
		c.mu.Lock()
		ent.refreshing = false
		c.trackBgDoneLocked()
		c.mu.Unlock()
	}()

	probeCtx, cancel := context.WithTimeout(c.bgCtx, swrBgProbeTimeout)
	defer cancel()

	st := cloneCanonicalState(input)
	var status port.CollectStatus
	ok := true
	func() {
		defer func() {
			if recover() != nil {
				ok = false
				status = port.CollectStatusFailedOrTimeout
			}
		}()
		status, _ = runCollectorWithStatus(probeCtx, col, &st)
	}()

	c.mu.Lock()
	if !c.closed {
		c.finishProbeLocked(ent, ver, st, status, ok, filePath, c.nowFn())
	} else {
		ent.halfOpenInFlight = false
	}
	c.mu.Unlock()
}

func runCollectorWithStatus(ctx context.Context, col port.Collector, st *hud.CanonicalState) (port.CollectStatus, error) {
	if sc, ok := col.(port.StatusCollector); ok {
		return sc.CollectWithStatus(ctx, st)
	}
	err := col.Collect(ctx, st)
	if err != nil {
		if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
			return port.CollectStatusCanceled, nil
		}
		return port.CollectStatusFailedOrTimeout, err
	}
	if ctx != nil && ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return port.CollectStatusCanceled, nil
		}
		return port.CollectStatusFailedOrTimeout, ctx.Err()
	}
	return port.CollectStatusOK, nil
}

func (c *SWRCoordinator) canStartProbeLocked(ent *swrEntry, now time.Time) bool {
	if ent.openUntil.IsZero() {
		return true
	}
	if now.Before(ent.openUntil) {
		return false
	}
	// Cooldown elapsed: allow strictly ONE half-open probe.
	if ent.halfOpenInFlight {
		return false
	}
	ent.halfOpenInFlight = true
	return true
}

func (c *SWRCoordinator) finishProbeLocked(
	ent *swrEntry,
	ver uint64,
	st hud.CanonicalState,
	status port.CollectStatus,
	ok bool,
	filePath string,
	now time.Time,
) {
	if !ok {
		status = port.CollectStatusFailedOrTimeout
	}
	switch status {
	case port.CollectStatusFailedOrTimeout:
		c.recordFailureLocked(ent, now)
		return
	case port.CollectStatusCanceled:
		ent.halfOpenInFlight = false
		return
	case port.CollectStatusEmptyOrUnsupported:
		// Benign empty/non-git result: reset breaker without overwriting valid cached data or tripping failure count.
		ent.consecutiveFailures = 0
		ent.openUntil = time.Time{}
		ent.halfOpenInFlight = false
		return
	case port.CollectStatusOK, port.CollectStatusDegraded:
		ent.consecutiveFailures = 0
		ent.openUntil = time.Time{}
		ent.halfOpenInFlight = false
		if ver < ent.storedVersion {
			// Older slower probe MUST NOT overwrite newer result.
			return
		}
		ent.storedVersion = ver
		ent.state = cloneCanonicalState(st)
		ent.hasData = true
		ent.updatedAt = now
		ent.lastAccess = now
		if filePath != "" {
			if fi, err := os.Stat(filePath); err == nil && !fi.IsDir() {
				ent.fileMtimeNano = fi.ModTime().UnixNano()
				ent.fileSize = fi.Size()
			}
		}
	}
}

func (c *SWRCoordinator) recordFailureLocked(ent *swrEntry, now time.Time) {
	wasHalfOpen := ent.halfOpenInFlight
	ent.halfOpenInFlight = false
	ent.consecutiveFailures++
	if wasHalfOpen || ent.consecutiveFailures >= swrBreakerThreshold {
		ent.openUntil = now.Add(swrBreakerCooldown)
	}
}

func (c *SWRCoordinator) getOrCreateEntryLocked(domain, key string, now time.Time) *swrEntry {
	dm := c.domains[domain]
	if dm == nil {
		dm = make(map[string]*swrEntry)
		c.domains[domain] = dm
	}
	if ent, ok := dm[key]; ok {
		return ent
	}
	if len(dm) >= swrMaxEntriesPerDomain {
		// 1. Evict idle entries > 10m.
		for k, e := range dm {
			if e.refreshing || e.inflightCh != nil {
				continue
			}
			if now.Sub(e.lastAccess) > swrIdleEvictAfter {
				delete(dm, k)
			}
		}
	}
	if len(dm) >= swrMaxEntriesPerDomain {
		// 2. Evict LRU idle entry.
		var lruKey string
		var lruTime time.Time
		for k, e := range dm {
			if e.refreshing || e.inflightCh != nil {
				continue
			}
			if lruKey == "" || e.lastAccess.Before(lruTime) {
				lruKey = k
				lruTime = e.lastAccess
			}
		}
		if lruKey != "" {
			delete(dm, lruKey)
		}
	}
	ent := &swrEntry{
		domain:     domain,
		key:        key,
		lastAccess: now,
	}
	dm[key] = ent
	return ent
}

func (c *SWRCoordinator) trackBgStartLocked() {
	if c.activeBg == 0 {
		c.bgIdleCh = make(chan struct{})
	}
	c.activeBg++
}

func (c *SWRCoordinator) trackBgDoneLocked() {
	c.activeBg--
	if c.activeBg == 0 && c.bgIdleCh != nil {
		close(c.bgIdleCh)
		c.bgIdleCh = nil
	}
}

// Close cancels background refreshes and waits up to ctx for active refreshes to finish.
func (c *SWRCoordinator) Close(ctx context.Context) error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	ch := c.bgIdleCh
	c.mu.Unlock()

	c.bgCancel()
	if ch == nil {
		return nil
	}
	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// FlushContext aliases Close so SWRCoordinator can participate in unified shutdown Flusher lists.
func (c *SWRCoordinator) FlushContext(ctx context.Context) error {
	return c.Close(ctx)
}

func swrFreshTTLForDomain(domain string) time.Duration {
	switch domain {
	case "git":
		return 3 * time.Second
	case "workspace":
		return 10 * time.Second
	case "sysmem":
		return 5 * time.Second
	case "transcript":
		return 1 * time.Second
	default:
		return 3 * time.Second
	}
}

func resolveSWRDomainKey(domain string, input hud.CanonicalState) (key string, filePath string) {
	switch domain {
	case "git":
		cwd := strings.TrimSpace(input.Workspace.CWD)
		if cwd == "" {
			return "", ""
		}
		return resolveGitRepoRoot(cwd), ""
	case "workspace":
		cwd := strings.TrimSpace(input.Workspace.CWD)
		if cwd == "" {
			return "", ""
		}
		return filepath.Clean(cwd), ""
	case "sysmem":
		return "host", ""
	case "transcript":
		tp := strings.TrimSpace(input.Workspace.TranscriptPath)
		if tp != "" {
			clean := filepath.Clean(tp)
			return clean, clean
		}
		sid := strings.TrimSpace(input.Workspace.SessionID)
		if sid != "" {
			return "session:" + strings.ToLower(strings.TrimSpace(input.HostID)) + ":" + sid, ""
		}
		return "", ""
	default:
		cwd := strings.TrimSpace(input.Workspace.CWD)
		if cwd == "" {
			return domain, ""
		}
		return domain + ":" + filepath.Clean(cwd), ""
	}
}

func resolveGitRepoRoot(start string) string {
	abs, err := filepath.Abs(start)
	if err != nil {
		return filepath.Clean(start)
	}
	dir := abs
	for {
		cand := filepath.Join(dir, ".git")
		if _, sErr := os.Stat(cand); sErr == nil {
			return filepath.Clean(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Clean(abs)
		}
		dir = parent
	}
}

func cloneCanonicalState(st hud.CanonicalState) hud.CanonicalState {
	cp := st
	if st.Quotas != nil {
		cp.Quotas = append([]hud.QuotaBucket(nil), st.Quotas...)
	}
	if st.Git != nil {
		g := *st.Git
		cp.Git = &g
	}
	if st.Tokens != nil {
		t := *st.Tokens
		if t.CacheRatio != nil {
			cr := *t.CacheRatio
			t.CacheRatio = &cr
		}
		cp.Tokens = &t
	}
	if st.Cost != nil {
		c := *st.Cost
		cp.Cost = &c
	}
	if st.Speed != nil {
		sp := *st.Speed
		cp.Speed = &sp
	}
	if st.ModelUsage != nil {
		mu := make(map[string]hud.ModelTokenUsage, len(st.ModelUsage))
		for k, v := range st.ModelUsage {
			mu[k] = v
		}
		cp.ModelUsage = mu
	}
	if st.BranchProof != nil {
		bp := *st.BranchProof
		if st.BranchProof.RecentAncestorIDs != nil {
			bp.RecentAncestorIDs = append([]string(nil), st.BranchProof.RecentAncestorIDs...)
		}
		cp.BranchProof = &bp
	}
	if st.Tools != nil {
		cp.Tools = append([]hud.ToolChip(nil), st.Tools...)
	}
	if st.Activity != nil {
		a := *st.Activity
		if a.TranscriptSeenIDs != nil {
			a.TranscriptSeenIDs = append([]string(nil), st.Activity.TranscriptSeenIDs...)
		}
		cp.Activity = &a
	}
	if st.Agents != nil {
		a := *st.Agents
		if a.Roles != nil {
			a.Roles = append([]string(nil), st.Agents.Roles...)
		}
		if a.Items != nil {
			a.Items = append([]hud.AgentItem(nil), st.Agents.Items...)
		}
		cp.Agents = &a
	}
	if st.Tasks != nil {
		t := *st.Tasks
		if t.Items != nil {
			t.Items = append([]hud.TaskItem(nil), st.Tasks.Items...)
		}
		cp.Tasks = &t
	}
	if st.MCP != nil {
		m := *st.MCP
		cp.MCP = &m
	}
	if st.Env != nil {
		e := *st.Env
		cp.Env = &e
	}
	if st.Memory != nil {
		m := *st.Memory
		cp.Memory = &m
	}
	if st.Session != nil {
		se := *st.Session
		cp.Session = &se
	}
	if st.Custom != nil {
		cm := make(map[string]string, len(st.Custom))
		for k, v := range st.Custom {
			cm[k] = v
		}
		cp.Custom = cm
	}
	return cp
}

var _ port.Flusher = (*SWRCoordinator)(nil)
