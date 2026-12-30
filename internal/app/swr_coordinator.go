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
	swrMinPenetrateBudget  = 25 * time.Millisecond
)

// SWRCollectOptions controls per-request SWR caching, deferred background refreshes, and file-change penetration.
type SWRCollectOptions struct {
	ReadOnly            bool
	DeferBackground     bool           // When true (PrepareRender/agydb), never spawns bgCtx refresh; returns deferred callback instead.
	DeferPublication    bool           // When true (agydb), foreground probe does not publish into shared SWR until returned callback runs.
	BypassStaleOnChange bool           // When true and fileChanged/sigChanged && remaining ctx >= 25ms, penetrates to singleflight foreground probe.
	BgCollector         port.Collector // Optional real-cache collector used for deferred/background refreshes (never request-scoped staging).
}

type swrActiveProbe struct {
	doneCh              chan struct{}
	state               hud.CanonicalState
	status              port.CollectStatus
	ok                  bool
	failureRecorded     bool
	costEnabled         bool
	persistedSourceGen  uint64
	sourceGenUnanchored bool
}

type swrEntry struct {
	domain              string
	key                 string
	hasData             bool
	state               hud.CanonicalState
	updatedAt           time.Time
	lastAccess          time.Time
	resolvedFilePath    string
	fileMtimeNano       int64
	fileSize            int64
	changeSig           string
	costEnabled         bool
	persistedSourceGen  uint64
	sourceGenUnanchored bool

	storedVersion uint64

	consecutiveFailures int
	openUntil           time.Time
	halfOpenInFlight    bool

	// activeProbe is held strictly until the executing probe goroutine exits, guaranteeing
	// singleflight across both foreground and background probes on the same file/domain key.
	activeProbe *swrActiveProbe
}

func swrTranscriptAnchorCompatible(entCostEnabled bool, entPersistedGen uint64, entUnanchored bool, input hud.CanonicalState) bool {
	if !input.CostEnabled {
		return true
	}
	return entCostEnabled && !entUnanchored && entPersistedGen == input.PersistedSourceGen
}

// SWRCoordinator provides data-domain-scoped stale-while-revalidate caching and per-key
// circuit breaking (3 consecutive CollectStatusFailedOrTimeout -> 30s cooldown with single
// half-open recovery probe) for long-lived MCP and Daemon processes.
type SWRCoordinator struct {
	nowFn    func() time.Time
	bgCtx    context.Context
	bgCancel context.CancelFunc

	mu           sync.Mutex
	closed       bool
	nextProbeSeq uint64
	domains      map[string]map[string]*swrEntry
	activeBg     int
	bgIdleCh     chan struct{}
	onFreshHit   func(domain string)
	onStaleHit   func(domain string)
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
	st, _, hit := c.CollectWithOptions(ctx, col, input, SWRCollectOptions{
		ReadOnly:            readOnly,
		DeferBackground:     false,
		BypassStaleOnChange: false,
	})
	return st, hit
}

// CollectWithOptions executes SWR lookup/probe with optional deferred background refresh (for PrepareRender)
// and singleflight foreground penetration when a watched file changed and >=25ms budget remains.
func (c *SWRCoordinator) CollectWithOptions(
	ctx context.Context,
	col port.Collector,
	input hud.CanonicalState,
	opts SWRCollectOptions,
) (hud.CanonicalState, func(), bool) {
	if c == nil || col == nil {
		return hud.CanonicalState{}, nil, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Hand off a single shared OperationBudget across ChangeSignature + CollectWithStatus when supported.
	if sbc, ok := col.(port.ScopedBudgetCollector); ok {
		ctx = sbc.WithOperationBudget(ctx)
	}
	domain := strings.ToLower(strings.TrimSpace(col.Name()))
	if domain == "" {
		domain = "default"
	}
	key, filePath := resolveSWRDomainKeyForCollector(col, domain, input)
	if key == "" {
		return hud.CanonicalState{}, nil, false
	}

	freshTTL := swrFreshTTLForDomain(domain)

	bgCol := opts.BgCollector
	if bgCol == nil {
		bgCol = col
	}

	var sigCol port.ChangeSignatureCollector
	if sc, ok := col.(port.ChangeSignatureCollector); ok {
		sigCol = sc
	} else if sc, ok := bgCol.(port.ChangeSignatureCollector); ok {
		sigCol = sc
	}

	for attempt := 0; attempt < 2; attempt++ {
		effFilePath := filePath
		if effFilePath == "" && domain != "agydb" {
			c.mu.Lock()
			if dm := c.domains[domain]; dm != nil {
				if existing := dm[key]; existing != nil && existing.resolvedFilePath != "" {
					effFilePath = existing.resolvedFilePath
				}
			}
			c.mu.Unlock()
		}

		// Execute fast ChangeSignature probe (outside lock) BEFORE fresh/stale cache decisions.
		hasSigProbe := false
		var sigRes port.ChangeSignatureResult
		if sigCol != nil {
			sigRes = sigCol.ChangeSignature(ctx, &input)
			hasSigProbe = true
		}

		var curMtime, curSize int64
		if effFilePath != "" {
			if fi, err := os.Stat(effFilePath); err == nil && !fi.IsDir() {
				curMtime = fi.ModTime().UnixNano()
				curSize = fi.Size()
			}
		}

		now := c.nowFn()

		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return hud.CanonicalState{}, nil, false
		}
		if hasSigProbe && (sigRes.Status == port.ChangeSigInvalidate || sigRes.Status == port.ChangeSigAbsent) {
			// Mandatory invalidation (e.g. non-empty -journal or absent DB): strictly forbid stale reuse
			// even if circuit breaker is open or remaining ctx budget < 25ms!
			if dm := c.domains[domain]; dm != nil {
				if existing := dm[key]; existing != nil {
					existing.hasData = false
					existing.changeSig = ""
					existing.state = hud.CanonicalState{}
					c.nextProbeSeq++
					existing.storedVersion = c.nextProbeSeq
				}
			}
			c.mu.Unlock()
			return hud.CanonicalState{}, nil, false
		}

		// Read-only lookup first so ReadOnly and DeferPublication/DeferBackground probes NEVER
		// allocate a slot or evict an existing LRU entry until actual publication/failure commit.
		var ent *swrEntry
		if dm := c.domains[domain]; dm != nil {
			ent = dm[key]
		}

		// Consistent but uncacheable DB (>16 MiB or unstable inode): invalidate any stale entry so it
		// is never reused, enforce circuit breaker, run foreground scan, and NEVER cache in SWR.
		if hasSigProbe && sigRes.Status == port.ChangeSigUncacheable {
			if ent != nil {
				ent.hasData = false
				ent.changeSig = ""
				ent.state = hud.CanonicalState{}
				c.nextProbeSeq++
				ent.storedVersion = c.nextProbeSeq
			}
			if opts.ReadOnly {
				c.mu.Unlock()
				return hud.CanonicalState{}, nil, false
			}
			if ent != nil && ((!ent.openUntil.IsZero() && now.Before(ent.openUntil)) || (!ent.openUntil.IsZero() && ent.halfOpenInFlight)) {
				c.mu.Unlock()
				return hud.CanonicalState{}, nil, false
			}
			hadBreakerState := ent != nil && (ent.consecutiveFailures > 0 || !ent.openUntil.IsZero())
			probeInput := cloneCanonicalState(input)
			c.mu.Unlock()

			st := cloneCanonicalState(probeInput)
			var status port.CollectStatus
			ok := true
			func() {
				defer func() {
					if recover() != nil {
						ok = false
						status = port.CollectStatusFailedOrTimeout
					}
				}()
				status, _ = runCollectorWithStatus(ctx, col, &st)
			}()
			if !ok || status == port.CollectStatusFailedOrTimeout {
				if opts.DeferBackground || opts.DeferPublication {
					recordFailFn := func() {
						c.mu.Lock()
						defer c.mu.Unlock()
						if c.closed {
							return
						}
						targetEnt := c.getOrCreateEntryLocked(domain, key, c.nowFn())
						c.recordFailureLocked(targetEnt, c.nowFn())
					}
					return hud.CanonicalState{}, recordFailFn, false
				}
				c.mu.Lock()
				if !c.closed {
					targetEnt := c.getOrCreateEntryLocked(domain, key, c.nowFn())
					c.recordFailureLocked(targetEnt, c.nowFn())
				}
				c.mu.Unlock()
				return hud.CanonicalState{}, nil, false
			}
			if status == port.CollectStatusCanceled {
				return hud.CanonicalState{}, nil, false
			}
			resetBreaker := func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				if c.closed {
					return
				}
				if dm := c.domains[domain]; dm != nil {
					if existing := dm[key]; existing != nil {
						existing.consecutiveFailures = 0
						existing.openUntil = time.Time{}
						existing.halfOpenInFlight = false
					}
				}
			}
			if status == port.CollectStatusEmptyOrUnsupported {
				if opts.DeferBackground || opts.DeferPublication {
					if hadBreakerState {
						return hud.CanonicalState{}, resetBreaker, false
					}
					return hud.CanonicalState{}, nil, false
				}
				resetBreaker()
				return hud.CanonicalState{}, nil, false
			}
			// OK or Degraded: return foreground scan WITHOUT caching in SWR!
			out := cloneCanonicalState(st)
			if opts.DeferBackground || opts.DeferPublication {
				if hadBreakerState {
					return out, resetBreaker, true
				}
				return out, nil, true
			}
			if hadBreakerState {
				resetBreaker()
			}
			return out, nil, true
		}

		if ent != nil {
			ent.lastAccess = now
			if effFilePath == "" && domain != "agydb" && ent.resolvedFilePath != "" {
				effFilePath = ent.resolvedFilePath
				if fi, err := os.Stat(effFilePath); err == nil && !fi.IsDir() {
					curMtime = fi.ModTime().UnixNano()
					curSize = fi.Size()
				}
			}
		}

		hasData := ent != nil && ent.hasData
		fileChanged := effFilePath != "" && hasData && (ent.fileMtimeNano != curMtime || ent.fileSize != curSize)
		sigChanged := hasSigProbe && sigRes.Status == port.ChangeSigValid && hasData && (ent.changeSig == "" || sigRes.Signature == "" || ent.changeSig != sigRes.Signature)
		changed := fileChanged || sigChanged
		var age time.Duration
		anchorCompatible := true
		if ent != nil {
			age = now.Sub(ent.updatedAt)
			anchorCompatible = domain != "transcript" || swrTranscriptAnchorCompatible(ent.costEnabled, ent.persistedSourceGen, ent.sourceGenUnanchored, input)
		}

		// 1. Fresh hit (does not touch circuit breaker counters).
		if hasData && anchorCompatible && !changed && age >= 0 && age <= freshTTL {
			out := cloneCanonicalState(ent.state)
			freshFn := c.onFreshHit
			c.mu.Unlock()
			if freshFn != nil {
				freshFn(domain)
			}
			return out, nil, true
		}

		// 2. Stale hit (<= maxStale): either penetrate foreground singleflight if changed && budget >= 25ms && circuit closed,
		//    or return stale immediately with immediate/deferred singleflight background refresh.
		if hasData && anchorCompatible && age >= 0 && age <= swrMaxStaleAge {
			circuitClosed := ent.openUntil.IsZero() || !now.Before(ent.openUntil)
			penetrate := opts.BypassStaleOnChange && changed && !opts.ReadOnly && circuitClosed && hasRemainingBudget(ctx, swrMinPenetrateBudget)
			if !penetrate {
				out := cloneCanonicalState(ent.state)
				staleFn := c.onStaleHit
				if !opts.ReadOnly && ent.activeProbe == nil {
					if opts.DeferBackground || opts.DeferPublication {
						// Do NOT mutate breaker or spawn bgCtx goroutine yet; defer until validated Commit().
						probeInput := cloneCanonicalState(input)
						watchedPath := effFilePath
						c.mu.Unlock()
						if staleFn != nil {
							staleFn(domain)
						}
						deferFn := func() {
							c.triggerDeferredBackgroundRefresh(bgCol, domain, key, probeInput, watchedPath)
						}
						return out, deferFn, true
					}
					if c.canStartProbeLocked(ent, now) {
						c.nextProbeSeq++
						ver := c.nextProbeSeq
						probe := &swrActiveProbe{
							doneCh:             make(chan struct{}),
							costEnabled:        input.CostEnabled,
							persistedSourceGen: input.PersistedSourceGen,
						}
						ent.activeProbe = probe
						c.trackBgStartLocked()
						probeInput := cloneCanonicalState(input)
						watchedPath := effFilePath
						c.mu.Unlock()
						if staleFn != nil {
							staleFn(domain)
						}
						go c.runBackgroundRefresh(bgCol, ent, probe, probeInput, ver, watchedPath)
						return out, nil, true
					}
				}
				c.mu.Unlock()
				if staleFn != nil {
					staleFn(domain)
				}
				return out, nil, true
			}
		}

		// 3. ReadOnly cannot execute foreground probes.
		if opts.ReadOnly {
			c.mu.Unlock()
			return hud.CanonicalState{}, nil, false
		}

		// 3b. Deferred-publication / uncommitted PrepareRender foreground probe: NEVER creates a slot,
		//     evicts LRU, or mutates shared SWR/breaker state until caller invokes returned callback.
		if opts.DeferBackground || opts.DeferPublication {
			if ent != nil && ((!ent.openUntil.IsZero() && now.Before(ent.openUntil)) || (!ent.openUntil.IsZero() && ent.halfOpenInFlight)) {
				c.mu.Unlock()
				return hud.CanonicalState{}, nil, false
			}
			hadBreakerState := ent != nil && (ent.consecutiveFailures > 0 || !ent.openUntil.IsZero())
			c.nextProbeSeq++
			ver := c.nextProbeSeq
			probeInput := cloneCanonicalState(input)
			watchedPath := effFilePath
			probeSig := ""
			if hasSigProbe && sigRes.Status == port.ChangeSigValid {
				probeSig = sigRes.Signature
			}
			c.mu.Unlock()

			st := cloneCanonicalState(probeInput)
			var status port.CollectStatus
			ok := true
			func() {
				defer func() {
					if recover() != nil {
						ok = false
						status = port.CollectStatusFailedOrTimeout
					}
				}()
				status, _ = runCollectorWithStatus(ctx, col, &st)
			}()
			if !ok || status == port.CollectStatusFailedOrTimeout {
				recordFailFn := func() {
					c.mu.Lock()
					defer c.mu.Unlock()
					if c.closed {
						return
					}
					targetEnt := c.getOrCreateEntryLocked(domain, key, c.nowFn())
					c.recordFailureLocked(targetEnt, c.nowFn())
				}
				return hud.CanonicalState{}, recordFailFn, false
			}
			if status == port.CollectStatusEmptyOrUnsupported {
				if hadBreakerState {
					resetFn := func() {
						c.mu.Lock()
						defer c.mu.Unlock()
						if c.closed {
							return
						}
						if dm := c.domains[domain]; dm != nil {
							if existing := dm[key]; existing != nil {
								existing.consecutiveFailures = 0
								existing.openUntil = time.Time{}
								existing.halfOpenInFlight = false
							}
						}
					}
					return hud.CanonicalState{}, resetFn, false
				}
				return hud.CanonicalState{}, nil, false
			}
			if status != port.CollectStatusOK && status != port.CollectStatusDegraded {
				return hud.CanonicalState{}, nil, false
			}
			out := cloneCanonicalState(st)
			if !opts.DeferPublication {
				return out, nil, true
			}
			pubState := cloneCanonicalState(st)
			pubStatus := status
			pubSig := resolveValidatedScanSig(domain, pubState, probeSig)
			pubCostEn := probeInput.CostEnabled
			pubPersistedGen := probeInput.PersistedSourceGen
			publishFn := func() {
				c.mu.Lock()
				defer c.mu.Unlock()
				if c.closed {
					return
				}
				targetEnt := c.getOrCreateEntryLocked(domain, key, c.nowFn())
				c.finishProbeLockedWithSig(targetEnt, ver, pubState, pubStatus, true, watchedPath, pubSig, pubCostEn, pubPersistedGen, c.nowFn())
			}
			return out, publishFn, true
		}

		// Non-deferred foreground path: materialize entry slot now.
		if ent == nil {
			ent = c.getOrCreateEntryLocked(domain, key, now)
		}

		// 4. Singleflight join: if a compatible probe (foreground or background) is active for this key, wait for it.
		if ent.activeProbe != nil {
			probeCompatible := domain != "transcript" || swrTranscriptAnchorCompatible(ent.activeProbe.costEnabled, ent.activeProbe.persistedSourceGen, ent.activeProbe.sourceGenUnanchored, input)
			if !probeCompatible {
				// Bypass incompatible in-flight unanchored/mismatched probe without letting it overwrite calibrated state.
				probeInput := cloneCanonicalState(input)
				watchedPath := effFilePath
				c.nextProbeSeq++
				ver := c.nextProbeSeq
				c.mu.Unlock()

				st := cloneCanonicalState(probeInput)
				var status port.CollectStatus
				ok := true
				func() {
					defer func() {
						if recover() != nil {
							ok = false
							status = port.CollectStatusFailedOrTimeout
						}
					}()
					status, _ = runCollectorWithStatus(ctx, col, &st)
				}()
				c.mu.Lock()
				if !c.closed {
					c.finishProbeWithGuardLocked(ent, nil, ver, st, status, ok, watchedPath, probeInput.CostEnabled, probeInput.PersistedSourceGen, c.nowFn())
				}
				c.mu.Unlock()
				if !ok || (status != port.CollectStatusOK && status != port.CollectStatusDegraded) {
					return hud.CanonicalState{}, nil, false
				}
				return cloneCanonicalState(st), nil, true
			}
			probe := ent.activeProbe
			c.mu.Unlock()
			select {
			case <-probe.doneCh:
				// Check whether the file advanced again while we were waiting; if >=25ms remains, catch up once.
				c.mu.Lock()
				checkPath := effFilePath
				if checkPath == "" {
					checkPath = ent.resolvedFilePath
				}
				c.mu.Unlock()
				if attempt == 0 && checkPath != "" && opts.BypassStaleOnChange && hasRemainingBudget(ctx, swrMinPenetrateBudget) {
					if fi, err := os.Stat(checkPath); err == nil && !fi.IsDir() {
						c.mu.Lock()
						lagging := !ent.hasData || ent.fileMtimeNano != fi.ModTime().UnixNano() || ent.fileSize != fi.Size()
						c.mu.Unlock()
						if lagging {
							continue
						}
					}
				}
				c.mu.Lock()
				if ent.hasData && (domain != "transcript" || swrTranscriptAnchorCompatible(ent.costEnabled, ent.persistedSourceGen, ent.sourceGenUnanchored, input)) {
					out := cloneCanonicalState(ent.state)
					c.mu.Unlock()
					return out, nil, true
				}
				c.mu.Unlock()
				if attempt == 0 {
					continue
				}
				return hud.CanonicalState{}, nil, false
			case <-ctx.Done():
				return hud.CanonicalState{}, nil, false
			}
		}

		// 5. Check circuit breaker before launching a new foreground singleflight probe.
		if !c.canStartProbeLocked(ent, now) {
			c.mu.Unlock()
			return hud.CanonicalState{}, nil, false
		}

		c.nextProbeSeq++
		ver := c.nextProbeSeq
		probe := &swrActiveProbe{
			doneCh:             make(chan struct{}),
			costEnabled:        input.CostEnabled,
			persistedSourceGen: input.PersistedSourceGen,
		}
		ent.activeProbe = probe
		c.trackBgStartLocked()
		probeInput := cloneCanonicalState(input)
		watchedPath := effFilePath
		c.mu.Unlock()

		// Derive probe context canceled if either caller ctx or coordinator bgCtx cancels.
		probeCtx, probeCancel := context.WithCancel(ctx)
		stopBgWatch := context.AfterFunc(c.bgCtx, probeCancel)

		go func() {
			defer func() {
				stopBgWatch()
				probeCancel()
			}()
			st := cloneCanonicalState(probeInput)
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
			probe.sourceGenUnanchored = st.SourceGenUnanchored
			if !c.closed {
				c.finishProbeWithGuardLocked(ent, probe, ver, st, status, ok, watchedPath, probeInput.CostEnabled, probeInput.PersistedSourceGen, c.nowFn())
			} else {
				ent.halfOpenInFlight = false
			}
			probe.state = cloneCanonicalState(st)
			probe.status = status
			probe.ok = ok
			if ent.activeProbe == probe {
				ent.activeProbe = nil
			}
			close(probe.doneCh)
			c.trackBgDoneLocked()
			c.mu.Unlock()
		}()

		select {
		case <-probe.doneCh:
			hasData := probe.ok && (probe.status == port.CollectStatusOK || probe.status == port.CollectStatusDegraded)
			if !hasData {
				return hud.CanonicalState{}, nil, false
			}
			return cloneCanonicalState(probe.state), nil, true

		case <-ctx.Done():
			// Do NOT clear ent.activeProbe early: the slot remains held until the goroutine truly exits.
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				c.mu.Lock()
				if !probe.failureRecorded {
					probe.failureRecorded = true
					c.recordFailureLocked(ent, c.nowFn())
				}
				c.mu.Unlock()
			}
			return hud.CanonicalState{}, nil, false
		}
	}

	return hud.CanonicalState{}, nil, false
}

func (c *SWRCoordinator) triggerDeferredBackgroundRefresh(col port.Collector, domain, key string, input hud.CanonicalState, filePath string) {
	if c == nil || col == nil {
		return
	}
	now := c.nowFn()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	ent := c.getOrCreateEntryLocked(domain, key, now)
	if ent.activeProbe != nil || !c.canStartProbeLocked(ent, now) {
		c.mu.Unlock()
		return
	}
	c.nextProbeSeq++
	ver := c.nextProbeSeq
	probe := &swrActiveProbe{
		doneCh:             make(chan struct{}),
		costEnabled:        input.CostEnabled,
		persistedSourceGen: input.PersistedSourceGen,
	}
	ent.activeProbe = probe
	c.trackBgStartLocked()
	c.mu.Unlock()

	go c.runBackgroundRefresh(col, ent, probe, cloneCanonicalState(input), ver, filePath)
}

func (c *SWRCoordinator) runBackgroundRefresh(
	col port.Collector,
	ent *swrEntry,
	probe *swrActiveProbe,
	input hud.CanonicalState,
	ver uint64,
	filePath string,
) {
	probeCtx, cancel := context.WithTimeout(c.bgCtx, swrBgProbeTimeout)
	defer cancel()
	if sbc, ok := col.(port.ScopedBudgetCollector); ok {
		probeCtx = sbc.WithOperationBudget(probeCtx)
	}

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
	probe.sourceGenUnanchored = st.SourceGenUnanchored
	if !c.closed {
		c.finishProbeWithGuardLocked(ent, probe, ver, st, status, ok, filePath, input.CostEnabled, input.PersistedSourceGen, c.nowFn())
	} else {
		ent.halfOpenInFlight = false
	}
	probe.state = cloneCanonicalState(st)
	probe.status = status
	probe.ok = ok
	if ent.activeProbe == probe {
		ent.activeProbe = nil
	}
	close(probe.doneCh)
	c.trackBgDoneLocked()
	c.mu.Unlock()
}

func hasRemainingBudget(ctx context.Context, min time.Duration) bool {
	if ctx == nil {
		return true
	}
	if ctx.Err() != nil {
		return false
	}
	if dl, ok := ctx.Deadline(); ok {
		return time.Until(dl) >= min
	}
	return true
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

func (c *SWRCoordinator) finishProbeWithGuardLocked(
	ent *swrEntry,
	probe *swrActiveProbe,
	ver uint64,
	st hud.CanonicalState,
	status port.CollectStatus,
	ok bool,
	filePath string,
	probeCostEnabled bool,
	probePersistedGen uint64,
	now time.Time,
) {
	if !ok || status == port.CollectStatusFailedOrTimeout {
		if probe == nil || !probe.failureRecorded {
			if probe != nil {
				probe.failureRecorded = true
			}
			c.recordFailureLocked(ent, now)
		}
		return
	}
	c.finishProbeLocked(ent, ver, st, status, ok, filePath, probeCostEnabled, probePersistedGen, now)
}

func (c *SWRCoordinator) finishProbeLocked(
	ent *swrEntry,
	ver uint64,
	st hud.CanonicalState,
	status port.CollectStatus,
	ok bool,
	filePath string,
	probeCostEnabled bool,
	probePersistedGen uint64,
	now time.Time,
) {
	sig := resolveValidatedScanSig(ent.domain, st, "")
	c.finishProbeLockedWithSig(ent, ver, st, status, ok, filePath, sig, probeCostEnabled, probePersistedGen, now)
}

func resolveValidatedScanSig(domain string, st hud.CanonicalState, fallbackSig string) string {
	if domain == "agydb" {
		if st.AgyDB != nil && st.AgyDB.ScanChangeSig != "" {
			return st.AgyDB.ScanChangeSig
		}
		return ""
	}
	return fallbackSig
}

func (c *SWRCoordinator) finishProbeLockedWithSig(
	ent *swrEntry,
	ver uint64,
	st hud.CanonicalState,
	status port.CollectStatus,
	ok bool,
	filePath string,
	changeSig string,
	probeCostEnabled bool,
	probePersistedGen uint64,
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
		// Never cache an uncacheable agydb scan (empty validated ScanChangeSig, e.g. >16 MiB or unstable inode).
		if ent.domain == "agydb" && changeSig == "" {
			return
		}
		if ent.domain == "transcript" {
			// When cost is enabled, NEVER publish an unanchored result into SWR.
			if probeCostEnabled && st.SourceGenUnanchored {
				return
			}
			// An off-cost/unanchored probe MUST NEVER overwrite an already-anchored calibrated entry.
			if ent.hasData && ent.costEnabled && !ent.sourceGenUnanchored && (!probeCostEnabled || st.SourceGenUnanchored) {
				return
			}
		}
		if ver < ent.storedVersion {
			// Older slower probe MUST NOT overwrite newer result (unless upgrading unanchored -> anchored).
			upgradingAnchor := ent.domain == "transcript" && probeCostEnabled && !st.SourceGenUnanchored && (!ent.costEnabled || ent.sourceGenUnanchored)
			if !upgradingAnchor {
				return
			}
		}
		ent.storedVersion = ver
		ent.state = cloneCanonicalState(st)
		ent.hasData = true
		ent.updatedAt = now
		ent.lastAccess = now
		ent.costEnabled = probeCostEnabled
		ent.persistedSourceGen = probePersistedGen
		ent.sourceGenUnanchored = st.SourceGenUnanchored
		if changeSig != "" || ent.domain == "agydb" {
			ent.changeSig = changeSig
		}
		if ent.domain != "agydb" {
			resolved := filePath
			if tp := strings.TrimSpace(st.Workspace.TranscriptPath); tp != "" {
				resolved = filepath.Clean(tp)
			}
			if resolved != "" {
				ent.resolvedFilePath = resolved
				if fi, err := os.Stat(resolved); err == nil && !fi.IsDir() {
					ent.fileMtimeNano = fi.ModTime().UnixNano()
					ent.fileSize = fi.Size()
				}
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
			if e.activeProbe != nil {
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
			if e.activeProbe != nil {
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
	case "transcript", "agydb":
		return 1 * time.Second
	default:
		return 3 * time.Second
	}
}

func resolveSWRDomainKeyForCollector(col port.Collector, domain string, input hud.CanonicalState) (key string, filePath string) {
	if col != nil {
		if dkc, ok := col.(port.DomainKeyCollector); ok {
			return dkc.SWRDomainKey(&input), ""
		}
	}
	return resolveSWRDomainKey(domain, input)
}

func resolveSWRDomainKey(domain string, input hud.CanonicalState) (key string, filePath string) {
	switch domain {
	case "git":
		if strings.TrimSpace(input.Workspace.CWD) == "" {
			return "", ""
		}
		return resolveGitRepoRoot(input.Workspace.CWD), ""
	case "workspace":
		if strings.TrimSpace(input.Workspace.CWD) == "" {
			return "", ""
		}
		cwd := input.Workspace.CWD
		if !filepath.IsAbs(cwd) {
			if abs, err := filepath.Abs(cwd); err == nil {
				return abs, ""
			}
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
		if strings.TrimSpace(input.Workspace.CWD) == "" {
			return domain, ""
		}
		cwd := input.Workspace.CWD
		if !filepath.IsAbs(cwd) {
			if abs, err := filepath.Abs(cwd); err == nil {
				return domain + ":" + abs, ""
			}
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
	if st.ContextDiagnostics != nil {
		cp.ContextDiagnostics = hud.CloneContextDiagnostics(st.ContextDiagnostics)
	}
	if st.HostContextHints != nil {
		cp.HostContextHints = hud.CloneHostContextHints(st.HostContextHints)
	}
	if st.AgyDB != nil {
		cp.AgyDB = hud.CloneAgyDBTelemetry(st.AgyDB)
	}
	if st.PiMigration != nil {
		cp.PiMigration = hud.ClonePiMigrationEvidence(st.PiMigration)
	}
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
		cp.MCP = hud.CloneMCPInfo(st.MCP)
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
