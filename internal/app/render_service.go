package app

import (
	"context"
	"errors"
	"math"
	"strings"
	"sync/atomic"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const collectorBudget = 700 * time.Millisecond

type observedQuotaSnapshotStore interface {
	SaveObserved(scopeKey string, quotas []hud.QuotaBucket, observedAt, now time.Time) error
}

type quotaSnapshotTTLProvider interface {
	TTL() time.Duration
}

type sequencedSessionSnapshotStore interface {
	NextSeq() uint64
	SaveWithSeq(seq uint64, snap port.SessionSnapshot, now time.Time) error
}

type ledgerSummaryPreviewer interface {
	PreviewSummary(sessionID string, sessionUSD float64, now time.Time) (todayUSD, weekUSD float64)
}

type cacheOnlyCustomRunner interface {
	RunCacheOnly(cwd string, specs map[string]config.CustomSegmentSpec, activeSet map[string]struct{}, store port.CacheStore) (results map[string]string, missed []string)
}

type agyStepProvider interface {
	LoadAgySteps(path string) []hud.AgyStepObservation
}

type agyCompleteNonBYOMVerifier interface {
	VerifyAgyCompleteNonBYOM(ctx context.Context, state *hud.CanonicalState) (verifiedNonBYOM bool, sawBYOM bool)
}

type configDomainDigester interface {
	ConfigDomainDigest(cwd, overridePath string) (domainKey, fileHash string, valid bool)
}

// RenderService orchestrates host normalization, lazy collector scheduling, layout building, and emission.
type RenderService struct {
	hosts            map[string]port.HostNormalizer
	cfgStore         port.ConfigStore
	collectors       []port.Collector
	customRunner     port.CustomSegmentRunner
	ledger           port.LedgerStore
	quotaSnap        port.QuotaSnapshotStore
	sessionSnap      port.SessionSnapshotStore
	hookStore        port.HookEventStore
	swr              *SWRCoordinator
	costResolver     *CostResolver
	syncTrigger      port.BackgroundSyncTrigger
	commitQueue      port.AsyncCommitQueue
	stagingFactory   func() port.StagingCacheStore
	builder          *layout.Builder
	emitter          port.TargetEmitter
	namedEmitters    map[string]port.TargetEmitter
	tr               port.Translator
	nowFn            func() time.Time
	lastKnownProfile atomic.Pointer[config.Profile]
}

// NewRenderService constructs a RenderService with explicit port dependencies.
func NewRenderService(
	hosts map[string]port.HostNormalizer,
	cfgStore port.ConfigStore,
	collectors []port.Collector,
	ledger port.LedgerStore,
	quotaSnap port.QuotaSnapshotStore,
	builder *layout.Builder,
	emitter port.TargetEmitter,
	tr port.Translator,
) *RenderService {
	if builder == nil {
		builder = layout.NewBuilder(tr)
	}
	return &RenderService{
		hosts:      hosts,
		cfgStore:   cfgStore,
		collectors: collectors,
		ledger:     ledger,
		quotaSnap:  quotaSnap,
		builder:    builder,
		emitter:    emitter,
		tr:         tr,
		nowFn:      time.Now,
	}
}

// SetCustomSegmentRunner configures a dynamic global custom segment runner.
func (s *RenderService) SetCustomSegmentRunner(r port.CustomSegmentRunner) {
	s.customRunner = r
}

// SetSessionSnapshotStore configures optional lightweight render snapshot persistence.
func (s *RenderService) SetSessionSnapshotStore(store port.SessionSnapshotStore) {
	s.sessionSnap = store
}

// SetHookEventStore configures optional lightweight per-session CC/Agy hook sidecar reads.
func (s *RenderService) SetHookEventStore(store port.HookEventStore) {
	s.hookStore = store
}

// SetSWRCoordinator enables domain-scoped SWR caching and circuit breaking for long-lived processes.
func (s *RenderService) SetSWRCoordinator(swr *SWRCoordinator) {
	s.swr = swr
}

// SetCostResolver injects the tiered pricing, decoupled context window, and causal Outbox resolver.
func (s *RenderService) SetCostResolver(r *CostResolver) {
	s.costResolver = r
}

// SetSyncTrigger injects the non-blocking detached background sync launcher.
func (s *RenderService) SetSyncTrigger(t port.BackgroundSyncTrigger) {
	s.syncTrigger = t
}

// SetCommitQueue injects the serialized non-blocking post-render persistence queue.
func (s *RenderService) SetCommitQueue(q port.AsyncCommitQueue) {
	s.commitQueue = q
}

// SetStagingFactory injects a request-scoped StagingCacheStore constructor used during PrepareRender
// to guarantee zero disk writes, zero .last-prune touches, and zero uncached shell execs until Commit().
func (s *RenderService) SetStagingFactory(fn func() port.StagingCacheStore) {
	s.stagingFactory = fn
}

// SetNowFn overrides the clock source (primarily for deterministic testing).
func (s *RenderService) SetNowFn(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// SetNamedEmitter registers an additional named TargetEmitter (e.g., "uitree", "ansi").
func (s *RenderService) SetNamedEmitter(format string, e port.TargetEmitter) {
	key := strings.ToLower(strings.TrimSpace(format))
	if key == "" || e == nil {
		return
	}
	if s.namedEmitters == nil {
		s.namedEmitters = make(map[string]port.TargetEmitter)
	}
	s.namedEmitters[key] = e
}

func (s *RenderService) selectEmitter(hostID, requestedFormat string) port.TargetEmitter {
	fmtKey := strings.ToLower(strings.TrimSpace(requestedFormat))
	if fmtKey == "" {
		if hostID == "codex" {
			fmtKey = "uitree"
		} else {
			fmtKey = "ansi"
		}
	}
	if e, ok := s.namedEmitters[fmtKey]; ok && e != nil {
		return e
	}
	if fmtKey == "ansi" {
		return s.emitter
	}
	if hostID == "codex" {
		if e, ok := s.namedEmitters["uitree"]; ok && e != nil {
			return e
		}
	}
	return s.emitter
}

// Render executes a single HUD render pass with narrow-aware lazy collector pruning and zero-failure fallback.
func (s *RenderService) Render(ctx context.Context, req port.RenderRequest) ([]byte, error) {
	res, err := s.RenderWithMeta(ctx, req)
	return res.Output, err
}

// RenderWithMeta executes a single HUD render pass and returns both emitted bytes and
// render-derived scheduling / session revision metadata.
func (s *RenderService) RenderWithMeta(ctx context.Context, req port.RenderRequest) (port.RenderResult, error) {
	prep, err := s.renderCore(ctx, req, false)
	if err != nil {
		return port.RenderResult{}, err
	}
	return port.RenderResult{
		Output:                   prep.Output,
		NextActivityExpiryUnixMs: prep.NextActivityExpiryUnixMs,
		SessionStateRevision:     prep.SessionStateRevision,
		SessionSourceGen:         prep.SessionSourceGen,
		SessionLeafEntryID:       prep.SessionLeafEntryID,
	}, nil
}

// PrepareRender computes a HUD frame without performing persistence writes (StagingCacheStore,
// SessionSnapshot, QuotaSnapshot, CostState/Outbox, CostLedger, SyncTrigger) and returns a Commit
// callback that the caller invokes ONLY if the request wins within its hard deadline.
func (s *RenderService) PrepareRender(ctx context.Context, req port.RenderRequest) (port.PreparedRender, error) {
	return s.renderCore(ctx, req, true)
}

// RenderFallback synchronously builds a 100% diskless stdin-only fallback frame using only
// raw stdin and the in-memory atomic lastKnownProfile (cold fallback: in-memory PresetProfile("full")).
// Performs ZERO config reads, ZERO cache/snapshot/ledger reads, ZERO locks, and ZERO subprocesses.
func (s *RenderService) RenderFallback(req port.RenderRequest) ([]byte, error) {
	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	norm := s.hosts[hostID]

	state := hud.CanonicalState{HostID: hostID}
	if norm != nil {
		state, _ = norm.Normalize(req.RawStdin, req.Env)
	}
	if state.Workspace.CWD == "" {
		if req.CWD != "" {
			state.Workspace.CWD = req.CWD
		} else if req.Env != nil {
			state.Workspace.CWD = req.Env["PWD"]
		}
	}
	if state.GatewayHost == "" && strings.TrimSpace(req.GatewayHost) != "" {
		state.GatewayHost = strings.ToLower(strings.TrimSpace(req.GatewayHost))
	}

	var profile config.Profile
	if cached := s.lastKnownProfile.Load(); cached != nil {
		profile = config.CloneProfile(*cached)
	} else {
		profile, _ = config.PresetProfile("full")
	}
	if s.tr != nil {
		if req.Env != nil && req.Env["AGENT_HUD_LOCALE"] != "" {
			profile.Locale = s.tr.ResolveLocale(req.Env["AGENT_HUD_LOCALE"], req.Env)
		} else {
			profile.Locale = s.tr.ResolveLocale(profile.Locale, req.Env)
		}
	}

	effProfile := profile.WithHostOverride(hostID)
	widthBudget := req.WidthOverride
	if widthBudget <= 0 {
		if norm != nil {
			widthBudget = norm.DetectWidth(req.RawStdin, req.Env, effProfile.Layout.HorizontalPadding)
		} else {
			widthBudget = 120
		}
	}
	state.WidthBudget = widthBudget
	applyContextWindowFallback(&state)
	state.NowUnixMs = s.nowFn().UnixMilli()

	ir := s.builder.Build(state, effProfile, widthBudget)
	targetEmitter := s.selectEmitter(hostID, req.Format)
	if targetEmitter == nil {
		return nil, nil
	}
	out, err := targetEmitter.Emit(ir, effProfile.EffectiveTheme(), widthBudget)
	if err != nil {
		return nil, nil
	}
	return out, nil
}

func (s *RenderService) findTranscriptCollector() port.Collector {
	for _, col := range s.collectors {
		if col != nil && strings.EqualFold(col.Name(), "transcript") {
			return col
		}
	}
	return nil
}

func (s *RenderService) renderCore(ctx context.Context, req port.RenderRequest, deferCommit bool) (port.PreparedRender, error) {
	var intakeSnapSeq uint64
	if seqStore, ok := s.sessionSnap.(sequencedSessionSnapshotStore); ok {
		intakeSnapSeq = seqStore.NextSeq()
	}

	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	norm := s.hosts[hostID]

	// 1. Normalize stdin first (tolerating malformed input) to discover workspace CWD.
	cwd := req.CWD
	if cwd == "" && req.Env != nil {
		cwd = req.Env["PWD"]
	}

	prelimState := hud.CanonicalState{HostID: hostID}
	if norm != nil {
		prelimState, _ = norm.Normalize(req.RawStdin, req.Env)
	}
	if prelimState.Workspace.CWD != "" {
		cwd = prelimState.Workspace.CWD
	} else if cwd != "" {
		prelimState.Workspace.CWD = cwd
	}
	if prelimState.GatewayHost == "" && strings.TrimSpace(req.GatewayHost) != "" {
		prelimState.GatewayHost = strings.ToLower(strings.TrimSpace(req.GatewayHost))
	}

	// 2. Load effective config; decouple visual display profile from fail-closed EffectiveNetworkPolicy.
	profile, _ := config.PresetProfile("full")
	configCorrupted := false
	configRecoveredFromUndo := false
	var cfgLoadErr error
	if s.cfgStore != nil {
		loaded, _, err := s.cfgStore.LoadEffective(cwd, req.ConfigPath)
		cfgLoadErr = err
		switch {
		case err == nil:
			profile = loaded
			cp := config.CloneProfile(loaded)
			s.lastKnownProfile.Store(&cp)
		case errors.Is(err, port.ErrWorkspaceConfigInvalid):
			// Preserve valid global display profile while forcing fail-closed offline policy.
			profile = loaded
			configCorrupted = true
		case errors.Is(err, port.ErrConfigRecoveredFromUndo):
			profile = loaded
			configRecoveredFromUndo = true
		default:
			profile, _ = config.PresetProfile("full")
			configCorrupted = true
		}
	}

	netPolicy := config.ResolveEffectiveNetworkPolicy(profile, config.Profile{}, hostID, req.Env, req.Offline, cfgLoadErr)
	// IPC-supplied non-default ConfigPath never elevates to automatic background network sync.
	if strings.TrimSpace(req.ConfigPath) != "" && !req.IsCLIExplicitConfig {
		netPolicy.PricingAutoRefresh = false
		netPolicy.AgyAutoSync = false
	}

	if s.tr != nil {
		if req.Env != nil && req.Env["AGENT_HUD_LOCALE"] != "" {
			profile.Locale = s.tr.ResolveLocale(req.Env["AGENT_HUD_LOCALE"], req.Env)
		} else {
			profile.Locale = s.tr.ResolveLocale(profile.Locale, req.Env)
		}
	}

	// 3. Compute effective width budget using horizontal padding from profile.
	effProfile := profile.WithHostOverride(hostID)
	widthBudget := req.WidthOverride
	if widthBudget <= 0 {
		if norm != nil {
			widthBudget = norm.DetectWidth(req.RawStdin, req.Env, effProfile.Layout.HorizontalPadding)
		} else {
			widthBudget = 120
		}
	}
	state := prelimState
	state.WidthBudget = widthBudget

	// 4. Pre-prune: compute active segment IDs for this host and width BEFORE running any collector.
	effectiveRows := effProfile.EffectiveRows(hostID, widthBudget)
	activeSet := collectActiveSegments(effectiveRows)

	// In PrepareRender mode, create ONE request-scoped StagingCacheStore to intercept all collector/custom writes.
	var staging port.StagingCacheStore
	if deferCommit && s.stagingFactory != nil && !req.ReadOnly {
		staging = s.stagingFactory()
	}

	// 5. Select ONLY active collectors + conditional transcript backfill (including layout-independent Agy !SawBYOM gate).
	var activeCollectors []port.Collector
	var baseCollectors []port.Collector
	hasDynamicCustom := false
	if !req.ReadOnly {
		for _, col := range s.collectors {
			if col == nil {
				continue
			}
			isTr := strings.EqualFold(col.Name(), "transcript")
			if hasSegmentOverlap(col.RequiredBy(), activeSet) ||
				(isTr && shouldConditionallyRunTranscript(hostID, state, effProfile, activeSet, widthBudget, s.costResolver)) {
				runCol := col
				if staging != nil {
					if scoped, ok := col.(port.CacheScopedCollector); ok {
						runCol = scoped.WithCacheStore(staging)
					}
				}
				activeCollectors = append(activeCollectors, runCol)
				baseCollectors = append(baseCollectors, col)
			}
		}
		hasDynamicCustom = s.customRunner != nil && len(effProfile.CustomSegments) > 0 && hasAnyCustomActive(effProfile.CustomSegments, activeSet)
	}

	var deferredSWRRefreshes []func()
	var missedCustomIDs []string
	var deferredCommits []func()

	if len(activeCollectors) > 0 || hasDynamicCustom {
		budget := collectorBudget
		if dl, ok := ctx.Deadline(); ok {
			rem := time.Until(dl) - 120*time.Millisecond
			if rem < 50*time.Millisecond {
				rem = 50 * time.Millisecond
			}
			if rem < budget {
				budget = rem
			}
		}
		colCtx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()

		type collectorDone struct {
			idx       int
			state     hud.CanonicalState
			deferBgFn func()
			ok        bool
			timedOut  bool
		}
		resCh := make(chan collectorDone, len(activeCollectors))
		var customCh chan map[string]string
		remaining := len(activeCollectors)

		// In PrepareRender mode, run custom segments strictly cache-only (ZERO uncached shell execs!).
		var cachedCustomOut map[string]string
		if hasDynamicCustom {
			if deferCommit {
				if coRunner, ok := s.customRunner.(cacheOnlyCustomRunner); ok {
					cachedCustomOut, missedCustomIDs = coRunner.RunCacheOnly(state.Workspace.CWD, effProfile.CustomSegments, activeSet, staging)
				}
			} else {
				customCh = make(chan map[string]string, 1)
				remaining++
			}
		}

		for i, col := range activeCollectors {
			local := cloneStateForCollector(state)
			bgCol := baseCollectors[i]
			go func(idx int, c, bgC port.Collector, st hud.CanonicalState) {
				ok := true
				timedOut := false
				var deferBg func()
				defer func() {
					if recover() != nil {
						ok = false
					}
					resCh <- collectorDone{idx: idx, state: st, deferBgFn: deferBg, ok: ok, timedOut: timedOut}
				}()
				if s.swr != nil {
					swrOpts := SWRCollectOptions{
						ReadOnly:            req.ReadOnly,
						DeferBackground:     deferCommit,
						BypassStaleOnChange: strings.EqualFold(c.Name(), "transcript"),
						BgCollector:         bgC,
					}
					if swrState, bgFn, hit := s.swr.CollectWithOptions(colCtx, c, st, swrOpts); hit {
						st = swrState
						deferBg = bgFn
					} else if colCtx.Err() != nil {
						timedOut = true
						ok = false
					}
					return
				}
				if cErr := c.Collect(colCtx, &st); cErr != nil && colCtx.Err() != nil {
					timedOut = true
					ok = false
				}
			}(i, col, bgCol, local)
		}
		if customCh != nil {
			cwdSnap := state.Workspace.CWD
			specsSnap := effProfile.CustomSegments
			go func() {
				var out map[string]string
				defer func() {
					if recover() != nil {
						out = nil
					}
					customCh <- out
				}()
				out = s.customRunner.Run(colCtx, cwdSnap, specsSnap, activeSet)
			}()
		}

		results := make([]hud.CanonicalState, len(activeCollectors))
		collected := make([]bool, len(activeCollectors))
		var customOut map[string]string
		if len(cachedCustomOut) > 0 {
			customOut = cachedCustomOut
		}
		collectorTimedOut := false

	waitLoop:
		for remaining > 0 {
			select {
			case done := <-resCh:
				if done.timedOut {
					collectorTimedOut = true
				}
				if done.ok {
					results[done.idx] = done.state
					collected[done.idx] = true
				}
				if done.deferBgFn != nil {
					deferredSWRRefreshes = append(deferredSWRRefreshes, done.deferBgFn)
				}
				remaining--
			case out := <-customCh:
				customOut = out
				customCh = nil
				remaining--
			case <-colCtx.Done():
				for {
					select {
					case done := <-resCh:
						if done.timedOut {
							collectorTimedOut = true
						}
						if done.ok {
							results[done.idx] = done.state
							collected[done.idx] = true
						}
						if done.deferBgFn != nil {
							deferredSWRRefreshes = append(deferredSWRRefreshes, done.deferBgFn)
						}
						remaining--
					case out := <-customCh:
						customOut = out
						customCh = nil
						remaining--
					default:
						if remaining > 0 {
							collectorTimedOut = true
						}
						break waitLoop
					}
				}
			}
		}

		if deferCommit && collectorTimedOut {
			// Abandoned PrepareRender: staging is discarded untouched, missed custom shells & SWR refreshes never fire!
			return port.PreparedRender{}, context.DeadlineExceeded
		}

		for i := range activeCollectors {
			if collected[i] {
				mergeCollectorResult(&state, &results[i])
			}
		}
		if len(customOut) > 0 {
			if state.Custom == nil {
				state.Custom = make(map[string]string, len(customOut))
			}
			for k, v := range customOut {
				state.Custom[k] = v
			}
		}
	}

	// Stage commit of StagingCacheStore first inside deferredCommits (runs ONLY if PrepareRender wins!).
	if staging != nil {
		stSnap := staging
		deferredCommits = append(deferredCommits, func() {
			commitCtx, cCancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
			defer cCancel()
			_ = stSnap.Commit(commitCtx)
		})
	}
	// Deferred SWR background refreshes run ONLY on Commit().
	if len(deferredSWRRefreshes) > 0 {
		refreshes := deferredSWRRefreshes
		deferredCommits = append(deferredCommits, func() {
			for _, fn := range refreshes {
				fn()
			}
		})
	}
	// Deferred uncached custom segment shells run ONLY after Commit() wins!
	if len(missedCustomIDs) > 0 && s.customRunner != nil {
		missedActive := make(map[string]struct{}, len(missedCustomIDs))
		for _, id := range missedCustomIDs {
			missedActive["custom:"+id] = struct{}{}
		}
		cwdSnap := state.Workspace.CWD
		specsSnap := effProfile.CustomSegments
		runner := s.customRunner
		deferredCommits = append(deferredCommits, func() {
			bgCtx, cCancel := context.WithTimeout(context.Background(), collectorBudget)
			defer cCancel()
			_ = runner.Run(bgCtx, cwdSnap, specsSnap, missedActive)
		})
	}

	now := s.nowFn()
	nowMs := now.UnixMilli()
	state.NowUnixMs = nowMs

	// 6. Merge Hook sidecar & run shared read-only telemetry evaluator (Agy speed, CostResolver, context window).
	if s.hookStore != nil && !req.ReadOnly && hostID != "" && strings.TrimSpace(state.Workspace.SessionID) != "" {
		if hs, ok := s.hookStore.LoadFresh(hostID, state.Workspace.SessionID, now); ok {
			mergeHookActivity(&state, &hs)
		}
	}

	trCol := s.findTranscriptCollector()
	var agySteps []hud.AgyStepObservation
	if hostID == "agy" && trCol != nil && state.Workspace.TranscriptPath != "" {
		stepSrc := trCol
		if staging != nil {
			if scoped, ok := trCol.(port.CacheScopedCollector); ok {
				stepSrc = scoped.WithCacheStore(staging)
			}
		}
		if sp, ok := stepSrc.(agyStepProvider); ok {
			agySteps = sp.LoadAgySteps(state.Workspace.TranscriptPath)
		}
	}

	var cfgDomainKey, cfgFileHash string
	if digester, ok := s.cfgStore.(configDomainDigester); ok {
		if dk, fh, valid := digester.ConfigDomainDigest(cwd, req.ConfigPath); valid {
			cfgDomainKey, cfgFileHash = dk, fh
		}
	}

	var evalRes TelemetryEvalResult
	if s.costResolver != nil || (hostID == "agy" && s.hookStore != nil && len(agySteps) > 0) {
		evalRes = EvaluateTelemetryReadOnly(&state, effProfile, TelemetryReadOnlyDeps{
			CostResolver:    s.costResolver,
			QuotaSnap:       s.quotaSnap,
			HookStore:       s.hookStore,
			AgySteps:        agySteps,
			ConfigDomainKey: cfgDomainKey,
			ConfigFileHash:  cfgFileHash,
		}, now)
	}

	// Fill missing Context.Limit from static model table when Used > 0 and Limit == 0.
	applyContextWindowFallback(&state)

	nextExpiryMs := computeNextActivityExpiry(&state, activeSet, nowMs, effProfile.ActivityRetentionSecValue())

	skipWrites := req.ReadOnly || ctx.Err() != nil

	// 7. Layout-independent Agy !SawBYOM full-line gate & unified Quota v2 arbitration.
	agyVerifiedNonBYOM := false
	var agyVerifier agyCompleteNonBYOMVerifier
	if hostID == "agy" {
		if trCol != nil {
			checkCol := trCol
			if staging != nil {
				if scoped, ok := trCol.(port.CacheScopedCollector); ok {
					checkCol = scoped.WithCacheStore(staging)
				}
			}
			if v, ok := checkCol.(agyCompleteNonBYOMVerifier); ok {
				agyVerifier = v
				if !strings.EqualFold(state.BillingMode, "api") {
					vCtx, vCancel := context.WithTimeout(ctx, 150*time.Millisecond)
					okNonBYOM, sawBYOM := v.VerifyAgyCompleteNonBYOM(vCtx, &state)
					vCancel()
					if sawBYOM {
						state.BillingMode = "api"
						state.Quotas = nil
						agyVerifiedNonBYOM = false
					} else {
						agyVerifiedNonBYOM = okNonBYOM
					}
				}
			}
		}
		if strings.EqualFold(state.BillingMode, "api") {
			state.Quotas = nil
			agyVerifiedNonBYOM = false
		}
	}

	quotaCommit, agyScopeKey := s.applyQuotaAccessMatrix(
		&state,
		hostID,
		activeSet,
		now,
		skipWrites,
		deferCommit,
		agyVerifiedNonBYOM,
		agyVerifier,
	)
	if quotaCommit != nil {
		deferredCommits = append(deferredCommits, quotaCommit)
	}

	// 8. Commit Agy matched speed invocations (if any).
	if !skipWrites && evalRes.HasAgySpeedCommit && s.hookStore != nil {
		if imStore, ok := s.hookStore.(port.InvocationMatchHookStore); ok {
			sid := strings.TrimSpace(state.Workspace.SessionID)
			cands := append([]port.InvocationMatchCandidate(nil), evalRes.AgyMatchedSpeed...)
			latestInv := evalRes.AgyLatestInvNum
			commitSpeed := func() {
				_, _ = imStore.CommitMatchedInvocations("agy", sid, cands, latestInv, now)
			}
			if deferCommit {
				deferredCommits = append(deferredCommits, commitSpeed)
			} else {
				commitSpeed()
			}
		}
	}

	// 9. Cost commit: CostResolver (v2 Outbox + CostState + CostLedger v2) or legacy direct LedgerStore fallback.
	if s.costResolver != nil {
		if !skipWrites && evalRes.CostCandidate.ShouldCommit && !evalRes.CostCandidate.RejectedByAncestry {
			candCopy := evalRes.CostCandidate
			commitCost := func() {
				_, _, _ = s.costResolver.CommitCandidate(candCopy, now)
			}
			if deferCommit {
				deferredCommits = append(deferredCommits, commitCost)
			} else {
				todayUSD, weekUSD, cErr := s.costResolver.CommitCandidate(candCopy, now)
				if cErr == nil && state.Cost != nil {
					state.Cost.TodayUSD = todayUSD
					state.Cost.HasToday = true
					state.Cost.WeekUSD = weekUSD
					state.Cost.HasWeek = true
				}
			}
		}
	} else if s.ledger != nil && !skipWrites && state.Cost != nil && state.Cost.HasSession {
		if _, wantCost := activeSet["cost"]; wantCost && (effProfile.ShowDailyEnabled() || effProfile.ShowWeeklyEnabled()) {
			sid := strings.TrimSpace(state.Workspace.SessionID)
			if sid == "" {
				sid = "_anonymous"
			}
			ledgerKey := sid
			if hostID != "" {
				ledgerKey = hostID + ":" + sid
			}
			sessionUSD := state.Cost.SessionUSD
			if deferCommit {
				var todayUSD, weekUSD float64
				if prev, ok := s.ledger.(ledgerSummaryPreviewer); ok {
					todayUSD, weekUSD = prev.PreviewSummary(ledgerKey, sessionUSD, now)
				} else {
					todayUSD, weekUSD, _ = s.ledger.Summarize(now)
					if todayUSD < sessionUSD {
						todayUSD = sessionUSD
					}
					if weekUSD < todayUSD {
						weekUSD = todayUSD
					}
				}
				state.Cost.TodayUSD = todayUSD
				state.Cost.HasToday = true
				state.Cost.WeekUSD = weekUSD
				state.Cost.HasWeek = true
				deferredCommits = append(deferredCommits, func() {
					_, _, _ = s.ledger.RecordAndSummarize(ledgerKey, sessionUSD, now)
				})
			} else if todayUSD, weekUSD, err := s.ledger.RecordAndSummarize(ledgerKey, sessionUSD, now); err == nil {
				state.Cost.TodayUSD = todayUSD
				state.Cost.HasToday = true
				state.Cost.WeekUSD = weekUSD
				state.Cost.HasWeek = true
			}
		}
	}

	// 10. Background sync triggers (strictly gated by Fail-Closed EffectiveNetworkPolicy & Agy !SawBYOM full-line gate).
	if !skipWrites && !netPolicy.Offline && s.syncTrigger != nil {
		// 10a. Pricing catalog auto-refresh when stale.
		if netPolicy.PricingAutoRefresh && s.costResolver != nil && s.costResolver.catalogStore != nil {
			refreshHours := effProfile.PricingRefreshHoursValue()
			if s.costResolver.catalogStore.IsStale(now, refreshHours) {
				pReq := port.BackgroundSyncRequest{
					Target:              "pricing",
					ConfigPath:          req.ConfigPath,
					IsCLIExplicitConfig: req.IsCLIExplicitConfig,
					CWD:                 cwd,
					HostID:              hostID,
				}
				triggerPricing := func() { _ = s.syncTrigger.Trigger(pReq) }
				if deferCommit {
					deferredCommits = append(deferredCommits, triggerPricing)
				} else {
					triggerPricing()
				}
			}
		}
		// 10b. Agy subscription quota auto-sync (strictly requires verified !SawBYOM full-line proof!).
		if hostID == "agy" && netPolicy.AgyAutoSync && agyVerifiedNonBYOM && !strings.EqualFold(state.BillingMode, "api") {
			qReq := port.BackgroundSyncRequest{
				Target:              "quota",
				Scope:               agyScopeKey,
				ConfigPath:          req.ConfigPath,
				IsCLIExplicitConfig: req.IsCLIExplicitConfig,
				CWD:                 cwd,
				HostID:              "agy",
			}
			stateCheck := cloneCanonicalState(state)
			verifier := agyVerifier
			triggerQuota := func() {
				// Re-verify live complete lines right before spawning Agy sync in case a BYOM line was appended!
				if verifier != nil {
					vCtx, vCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
					okNonBYOM, sawBYOM := verifier.VerifyAgyCompleteNonBYOM(vCtx, &stateCheck)
					vCancel()
					if sawBYOM || !okNonBYOM {
						return
					}
				}
				_ = s.syncTrigger.Trigger(qReq)
			}
			if deferCommit {
				deferredCommits = append(deferredCommits, triggerQuota)
			} else {
				triggerQuota()
			}
		}
	}

	// 11. Persist lightweight session snapshot for `agent-hud inspect` on non-smoke, writable renders.
	if s.sessionSnap != nil && !req.SkipSnapshot && !skipWrites {
		snap := port.SessionSnapshot{
			SchemaVersion:  1,
			CapturedAtUnix: now.UTC().Unix(),
			HostID:         hostID,
			SessionID:      state.Workspace.SessionID,
			CWD:            state.Workspace.CWD,
			State:          cloneCanonicalState(state),
		}
		saveSnap := func() {
			if seqStore, ok := s.sessionSnap.(sequencedSessionSnapshotStore); ok && intakeSnapSeq > 0 {
				_ = seqStore.SaveWithSeq(intakeSnapSeq, snap, now)
				return
			}
			_ = s.sessionSnap.SaveIfChanged(snap, now)
		}
		if deferCommit {
			deferredCommits = append(deferredCommits, saveSnap)
		} else {
			saveSnap()
		}
	}

	// 12. Build LayoutIR and attach config recovery notice if global/workspace JSONC was invalid.
	ir := s.builder.Build(state, effProfile, widthBudget)
	if configRecoveredFromUndo {
		notice := "Config error, recovered from undo backup. Run `agent-hud doctor --fix` to restore."
		if s.tr != nil {
			if localized := s.tr.HUD(effProfile.Locale, effProfile.HUDLocale, "hud.config_undo_recovered_notice", nil); localized != "" && localized != "hud.config_undo_recovered_notice" {
				notice = localized
			}
		}
		ir.Notice = notice
	} else if configCorrupted {
		notice := "Config error, using defaults. Type /agent-hud to fix config."
		if s.tr != nil {
			if localized := s.tr.HUD(effProfile.Locale, effProfile.HUDLocale, "hud.config_error_notice", nil); localized != "" && localized != "hud.config_error_notice" {
				notice = localized
			}
		}
		ir.Notice = notice
	}

	// Build Commit callback: dispatches non-blockingly through AsyncCommitQueue when configured,
	// or executes inline when no queue is attached (e.g. direct unit tests).
	commitKey := hostID + ":" + state.Workspace.SessionID
	commitFn := func() {
		if len(deferredCommits) == 0 {
			return
		}
		runAll := func() {
			for _, fn := range deferredCommits {
				fn()
			}
		}
		if s.commitQueue != nil {
			s.commitQueue.Enqueue(commitKey, func(_ context.Context) {
				runAll()
			})
			return
		}
		runAll()
	}

	prep := port.PreparedRender{
		NextActivityExpiryUnixMs: nextExpiryMs,
		SessionStateRevision:     evalRes.CostCandidate.SessionStateRevision,
		SessionSourceGen:         evalRes.CostCandidate.SessionSourceGen,
		SessionLeafEntryID:       evalRes.CostCandidate.SessionLeafEntryID,
		Commit:                   commitFn,
	}

	targetEmitter := s.selectEmitter(hostID, req.Format)
	if targetEmitter == nil {
		return prep, nil
	}
	out, err := targetEmitter.Emit(ir, effProfile.EffectiveTheme(), widthBudget)
	if err != nil {
		return prep, nil
	}
	prep.Output = out
	return prep, nil
}

func (s *RenderService) applyQuotaAccessMatrix(
	state *hud.CanonicalState,
	hostID string,
	activeSet map[string]struct{},
	now time.Time,
	skipWrites bool,
	deferCommit bool,
	agyVerifiedNonBYOM bool,
	agyVerifier agyCompleteNonBYOMVerifier,
) (func(), string) {
	// Agy strong/weak API/BYOM mode clears inline subscription buckets and forbids snapshot read/write.
	if hostID == "agy" && strings.EqualFold(strings.TrimSpace(state.BillingMode), "api") {
		state.Quotas = nil
		return nil, ""
	}

	ttl := 5 * time.Minute
	if tp, ok := s.quotaSnap.(quotaSnapshotTTLProvider); ok && tp.TTL() > 0 {
		ttl = tp.TTL()
	}

	nowUTC := now.UTC()
	nowUnix := nowUTC.Unix()

	// Capture raw quota observations BEFORE mutating state.Quotas[*].ResetInSec for display countdowns,
	// so anchored relative/absolute observations never suffer countdown drift or fingerprint churn.
	var preCountdownObs []hud.QuotaObservation
	if len(state.Quotas) > 0 {
		if state.QuotaObservedAtUnix > 0 {
			age := nowUTC.Sub(time.Unix(state.QuotaObservedAtUnix, 0).UTC())
			if age > ttl {
				state.Quotas = nil
			}
		}
		if len(state.Quotas) > 0 {
			preCountdownObs = quotaBucketsToObservations(state.Quotas, state.QuotaObservedAtUnix, nowUnix)
		}
		for i := range state.Quotas {
			if state.Quotas[i].ResetAtUnix > 0 {
				rem := state.Quotas[i].ResetAtUnix - nowUnix
				if rem < 0 {
					rem = 0
				}
				state.Quotas[i].ResetInSec = rem
				state.Quotas[i].ResetText = ""
			}
		}
	}

	if s.quotaSnap == nil {
		return nil, ""
	}

	emailHash := ""
	if state.Session != nil {
		emailHash = state.Session.AccountEmailHash
	}
	scopeKey := hud.QuotaScopeKey(hostID, state.Model.Provider, state.Model.ID, state.BillingMode, emailHash)
	if scopeKey == "" {
		return nil, ""
	}

	// Agy named subscription snapshot write strictly requires verified !SawBYOM full-line transcript proof.
	allowWrite := !skipWrites
	if hostID == "agy" && !agyVerifiedNonBYOM {
		allowWrite = false
	}

	// Preferred v2 lossless set-union arbitration path when QuotaSnapshotStore implements ArbitratedQuotaSnapshotStore.
	if arbStore, ok := s.quotaSnap.(port.ArbitratedQuotaSnapshotStore); ok {
		incomingObs := preCountdownObs

		// Load existing v2 bucket state and merge incoming observations in memory so EVERY non-isolated
		// render frame immediately adopts the arbitrated winning buckets.
		existingBuckets, hasExisting := arbStore.LoadArbitratedState(scopeKey, nowUTC)
		if !hasExisting && hostID == "claude" && scopeKey == "provider-anthropic" {
			existingBuckets, hasExisting = arbStore.LoadArbitratedState("claude", nowUTC)
		}

		if len(incomingObs) > 0 {
			projected := projectMergedQuotaBuckets(existingBuckets, incomingObs, nowUnix, int64(ttl.Seconds()))
			if len(projected) > 0 {
				state.Quotas = projected
			}
			if allowWrite {
				obsCopy := append([]hud.QuotaObservation(nil), incomingObs...)
				stateCheck := cloneCanonicalState(*state)
				commit := func() {
					// Re-verify Agy live complete lines right before writing named subscription snapshot!
					if hostID == "agy" && agyVerifier != nil {
						vCtx, vCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
						okNonBYOM, sawBYOM := agyVerifier.VerifyAgyCompleteNonBYOM(vCtx, &stateCheck)
						vCancel()
						if sawBYOM || !okNonBYOM {
							return
						}
					}
					_, _ = arbStore.SaveArbitrated(scopeKey, obsCopy, nowUTC)
				}
				if deferCommit {
					return commit, scopeKey
				}
				commit()
			}
			return nil, scopeKey
		}

		if _, wantQuota := activeSet["quota"]; wantQuota {
			if fresh, ok := s.quotaSnap.LoadFresh(scopeKey, nowUTC); ok {
				state.Quotas = fresh
			} else if hostID == "claude" && scopeKey == "provider-anthropic" {
				if fresh, ok := s.quotaSnap.LoadFresh("claude", nowUTC); ok {
					state.Quotas = fresh
				}
			}
		}
		return nil, scopeKey
	}

	// Fallback legacy QuotaSnapshotStore path.
	if len(state.Quotas) > 0 {
		if allowWrite {
			obsAt := nowUTC
			if state.QuotaObservedAtUnix > 0 {
				obsAt = time.Unix(state.QuotaObservedAtUnix, 0).UTC()
			}
			quotasCopy := append([]hud.QuotaBucket(nil), state.Quotas...)
			commit := func() {
				saveQuotaWithObserved(s.quotaSnap, scopeKey, quotasCopy, obsAt, nowUTC)
				if hostID == "claude" && scopeKey == "provider-anthropic" {
					saveQuotaWithObserved(s.quotaSnap, "claude", quotasCopy, obsAt, nowUTC)
				}
			}
			if deferCommit {
				return commit, scopeKey
			}
			commit()
		}
		return nil, scopeKey
	}

	if _, wantQuota := activeSet["quota"]; wantQuota {
		if fresh, ok := s.quotaSnap.LoadFresh(scopeKey, nowUTC); ok {
			state.Quotas = fresh
		} else if hostID == "claude" && scopeKey == "provider-anthropic" {
			if fresh, ok := s.quotaSnap.LoadFresh("claude", nowUTC); ok {
				state.Quotas = fresh
			}
		}
	}
	return nil, scopeKey
}

func quotaBucketsToObservations(buckets []hud.QuotaBucket, observedAtUnix, nowUnix int64) []hud.QuotaObservation {
	if len(buckets) == 0 {
		return nil
	}
	out := make([]hud.QuotaObservation, 0, len(buckets))
	for _, b := range buckets {
		id := strings.TrimSpace(b.ID)
		if id == "" {
			continue
		}
		srcKind := hud.QuotaSourcePassive
		if b.Authoritative {
			srcKind = hud.QuotaSourceAuthoritative
		} else if observedAtUnix > 0 {
			srcKind = hud.QuotaSourceExplicit
		}
		resetSrc := b.ResetSource
		effResetAt := b.ResetAtUnix
		if resetSrc == "" {
			if effResetAt > 0 {
				resetSrc = "absolute"
			} else if b.ResetInSec > 0 {
				resetSrc = "relative"
			}
		}
		if resetSrc == "relative" && observedAtUnix > 0 && b.ResetInSec > 0 && effResetAt == 0 {
			effResetAt = observedAtUnix + b.ResetInSec
		}
		obs := hud.NormalizeQuotaObservation(hud.QuotaObservation{
			BucketID:         id,
			Label:            b.Label,
			SourceKind:       srcKind,
			ObservedAtUnix:   observedAtUnix,
			SavedAtUnix:      nowUnix,
			ResetSource:      resetSrc,
			ResetAtUnix:      b.ResetAtUnix,
			EffectiveResetAt: effResetAt,
			UsedPct:          b.Ratio.UsedPct,
			HasPct:           b.Ratio.HasPct,
			Used:             b.Ratio.Used,
			Limit:            b.Ratio.Limit,
			HasLimit:         b.Ratio.HasLimit,
			LeftText:         b.Ratio.LeftText,
			Unit:             b.Ratio.Unit,
			ResetInSec:       b.ResetInSec,
			ResetText:        b.ResetText,
		})
		out = append(out, obs)
	}
	return out
}

func projectMergedQuotaBuckets(
	existing map[string]hud.QuotaBucketState,
	incoming []hud.QuotaObservation,
	nowUnix int64,
	ttlSec int64,
) []hud.QuotaBucket {
	byID := make(map[string]hud.QuotaBucketState, len(existing)+len(incoming))
	for id, st := range existing {
		stCopy := st
		stCopy.Observations = append([]hud.QuotaObservation(nil), st.Observations...)
		if st.ExpiredPassiveHashes != nil {
			stCopy.ExpiredPassiveHashes = make(map[string]int64, len(st.ExpiredPassiveHashes))
			for k, v := range st.ExpiredPassiveHashes {
				stCopy.ExpiredPassiveHashes[k] = v
			}
		}
		byID[id] = stCopy
	}
	for _, obs := range incoming {
		st := byID[obs.BucketID]
		// Reject replayed expired timeless passive observations recorded in ExpiredPassiveHashes.
		if obs.SourceKind == hud.QuotaSourcePassive && obs.ObservedAtUnix == 0 && len(st.ExpiredPassiveHashes) > 0 {
			pf := hud.QuotaObservationPassiveFingerprint(obs)
			if expAt, blocked := st.ExpiredPassiveHashes[pf]; blocked && nowUnix-expAt <= hud.QuotaExpiredPassiveRetention {
				continue
			}
		}
		st.Observations = append(st.Observations, obs)
		byID[obs.BucketID] = st
	}

	var projected []hud.QuotaBucket
	for id, st := range byID {
		tolSec := hud.QuotaClusterToleranceSec(id)
		bounded := hud.BoundQuotaObservations(st.Observations, nowUnix, ttlSec, tolSec)
		if b, ok := hud.ProjectQuotaBucket(bounded, nowUnix, ttlSec, tolSec); ok {
			projected = append(projected, b)
		}
	}
	// Deterministic bucket order.
	for i := 1; i < len(projected); i++ {
		for j := i; j > 0; j-- {
			oi, oj := hud.QuotaBucketOrder(projected[j-1].ID), hud.QuotaBucketOrder(projected[j].ID)
			if oj < oi || (oj == oi && projected[j].ID < projected[j-1].ID) {
				projected[j-1], projected[j] = projected[j], projected[j-1]
			} else {
				break
			}
		}
	}
	return projected
}

func saveQuotaWithObserved(store port.QuotaSnapshotStore, scopeKey string, quotas []hud.QuotaBucket, observedAt, now time.Time) {
	if obsStore, ok := store.(observedQuotaSnapshotStore); ok {
		_ = obsStore.SaveObserved(scopeKey, quotas, observedAt, now)
		return
	}
	_ = store.Save(scopeKey, quotas, now)
}

func needsTranscriptForCost(hostID string, state hud.CanonicalState, effProfile config.Profile, costResolver *CostResolver) bool {
	costMode := strings.ToLower(strings.TrimSpace(effProfile.Cost.Source))
	if costMode == "catalog" {
		return true
	}
	if state.Cost == nil || !state.Cost.HasSession {
		return true
	}
	if len(effProfile.Pricing.ChannelMultipliers) > 0 {
		return true
	}
	for _, ov := range effProfile.Pricing.Overrides {
		if ov.Input != nil || ov.Output != nil || ov.CacheRead != nil || ov.CacheWrite5m != nil || ov.CacheWrite1h != nil {
			return true
		}
	}
	// Third-party gateway host requires per-model breakdown.
	if gw := strings.ToLower(strings.TrimSpace(state.GatewayHost)); gw != "" && !isOfficialGatewayHost(gw) {
		return true
	}
	// Model ID with explicit gateway prefix (e.g. openrouter/..., bedrock/...) requires per-model breakdown.
	modelID := strings.ToLower(strings.TrimSpace(state.Model.ID))
	if strings.Contains(modelID, "/") {
		return true
	}
	// Non-known official Claude model requires transcript breakdown on Claude host.
	if hostID == "claude" && modelID != "" && !strings.HasPrefix(modelID, "claude-") {
		return true
	}
	// Persisted CostState with unknown model requires transcript breakdown to retry pricing.
	if costResolver != nil && costResolver.HasUnknownModel(hostID, state.Workspace.SessionID) {
		return true
	}
	return false
}

func isOfficialGatewayHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "", "api.anthropic.com", "api.openai.com", "generativelanguage.googleapis.com":
		return true
	default:
		return false
	}
}

func shouldConditionallyRunTranscript(
	hostID string,
	state hud.CanonicalState,
	effProfile config.Profile,
	activeSet map[string]struct{},
	widthBudget int,
	costResolver *CostResolver,
) bool {
	hasSource := strings.TrimSpace(state.Workspace.TranscriptPath) != "" ||
		(hostID == "agy" && strings.TrimSpace(state.Workspace.SessionID) != "") ||
		(hostID == "codex" && strings.TrimSpace(state.Workspace.SessionID) != "")
	if !hasSource {
		return false
	}
	if hostID == "agy" {
		// Layout-independent Agy !SawBYOM gate: whenever quota segment is active OR stdin carries inline quota buckets,
		// transcript MUST run to verify !SawBYOM before allowing subscription display/write/sync!
		_, wantQuota := activeSet["quota"]
		if !strings.EqualFold(strings.TrimSpace(state.BillingMode), "api") && (wantQuota || len(state.Quotas) > 0) {
			return true
		}
		if _, wantCtx := activeSet["context"]; wantCtx && (state.Context.Used == 0 || state.Context.Limit == 0) {
			return true
		}
	}
	if _, wantCost := activeSet["cost"]; wantCost && needsTranscriptForCost(hostID, state, effProfile, costResolver) {
		return true
	}
	if hostID == "claude" && !effProfile.IsNarrow(widthBudget) {
		if _, wantModel := activeSet["model"]; wantModel &&
			state.Model.EffortSource != "stdin" &&
			strings.TrimSpace(state.Workspace.TranscriptPath) != "" {
			return true
		}
	}
	return false
}

func applyContextWindowFallback(state *hud.CanonicalState) {
	if state == nil || state.Context.Used <= 0 {
		return
	}
	if state.Context.Limit == 0 {
		lim := hud.DefaultContextWindow(state.Model.ID)
		if lim == 0 {
			lim = hud.DefaultContextWindow(state.Model.DisplayName)
		}
		if lim > 0 {
			state.Context.Limit = lim
			state.Context.HasLimit = true
			if state.Context.LimitSource == "" {
				state.Context.LimitSource = "builtin"
			}
		}
	}
	if state.Context.Limit > 0 && !state.Context.HasPct {
		pct := float64(state.Context.Used) * 100.0 / float64(state.Context.Limit)
		if pct > 100 {
			pct = 100
		}
		state.Context.UsedPct = math.Round(pct*10) / 10
		state.Context.HasPct = true
		if state.Context.PctSource == "" {
			state.Context.PctSource = "derived"
		}
	}
	if state.Context.Unit == "" {
		state.Context.Unit = "tokens"
	}
}

func collectActiveSegments(rows []config.RowSpec) map[string]struct{} {
	set := make(map[string]struct{})
	for _, r := range rows {
		for _, id := range r.Left {
			set[id] = struct{}{}
		}
		for _, id := range r.Right {
			set[id] = struct{}{}
		}
	}
	return set
}

func hasSegmentOverlap(required []string, active map[string]struct{}) bool {
	for _, seg := range required {
		if _, ok := active[seg]; ok {
			return true
		}
	}
	return false
}

func hasAnyCustomActive(specs map[string]config.CustomSegmentSpec, active map[string]struct{}) bool {
	for id := range specs {
		if _, ok := active["custom:"+id]; ok {
			return true
		}
	}
	return false
}

func cloneStateForCollector(s hud.CanonicalState) hud.CanonicalState {
	return hud.CanonicalState{
		HostID:      s.HostID,
		WidthBudget: s.WidthBudget,
		BillingMode: s.BillingMode,
		Model:       s.Model,
		Context:     s.Context,
		Workspace:   s.Workspace,
		DurationSec: s.DurationSec,
	}
}

func mergeCollectorResult(dst, src *hud.CanonicalState) {
	if dst.Workspace.TranscriptPath == "" && src.Workspace.TranscriptPath != "" {
		dst.Workspace.TranscriptPath = src.Workspace.TranscriptPath
	}
	if strings.EqualFold(src.BillingMode, "api") && !strings.EqualFold(dst.BillingMode, "api") {
		dst.BillingMode = "api"
		if strings.EqualFold(dst.HostID, "agy") {
			dst.Quotas = nil
		}
	}
	if src.TranscriptComplete {
		dst.TranscriptComplete = true
	}
	if src.SourceGen > dst.SourceGen {
		dst.SourceGen = src.SourceGen
	}
	if dst.Context.Used == 0 && src.Context.Used > 0 {
		dst.Context.Used = src.Context.Used
	}
	if dst.Context.Limit == 0 && src.Context.Limit > 0 {
		dst.Context.Limit = src.Context.Limit
		dst.Context.HasLimit = src.Context.HasLimit
		if dst.Context.LimitSource == "" && src.Context.LimitSource != "" {
			dst.Context.LimitSource = src.Context.LimitSource
		}
	}
	if !dst.Context.HasPct && src.Context.HasPct {
		dst.Context.UsedPct = src.Context.UsedPct
		dst.Context.HasPct = true
		if dst.Context.PctSource == "" && src.Context.PctSource != "" {
			dst.Context.PctSource = src.Context.PctSource
		}
	}
	if dst.Context.Unit == "" && src.Context.Unit != "" {
		dst.Context.Unit = src.Context.Unit
	}
	if src.Model.EffortSource == "transcript" && dst.Model.EffortSource != "stdin" {
		dst.Model.EffortSource = "transcript"
		dst.Model.ExplicitEffortDisabled = src.Model.ExplicitEffortDisabled
		dst.Model.Effort = src.Model.Effort
	} else if src.Model.ExplicitEffortDisabled && !dst.Model.ExplicitEffortDisabled {
		dst.Model.ExplicitEffortDisabled = true
		dst.Model.Effort = ""
	} else if dst.Model.Effort == "" && !dst.Model.ExplicitEffortDisabled && src.Model.Effort != "" {
		dst.Model.Effort = src.Model.Effort
	}

	if src.Git != nil {
		g := *src.Git
		dst.Git = &g
	}
	if src.Tokens != nil {
		if dst.Tokens == nil {
			t := *src.Tokens
			dst.Tokens = &t
		} else {
			if src.Tokens.Total > dst.Tokens.Total {
				dst.Tokens.Total = src.Tokens.Total
				dst.Tokens.Input = src.Tokens.Input
				dst.Tokens.Output = src.Tokens.Output
			}
			if src.Tokens.TurnDelta > 0 {
				dst.Tokens.TurnDelta = src.Tokens.TurnDelta
			}
			if src.Tokens.SpeedTokSec > 0 {
				dst.Tokens.SpeedTokSec = src.Tokens.SpeedTokSec
			}
			if src.Tokens.CacheRead > dst.Tokens.CacheRead {
				dst.Tokens.CacheRead = src.Tokens.CacheRead
				dst.Tokens.CacheWrite = src.Tokens.CacheWrite
			}
			if src.Tokens.CacheHot {
				dst.Tokens.CacheHot = true
			}
			if src.Tokens.CacheRatio != nil {
				cr := *src.Tokens.CacheRatio
				dst.Tokens.CacheRatio = &cr
			}
		}
	}
	if src.Speed != nil {
		sp := *src.Speed
		dst.Speed = &sp
	}
	if len(src.ModelUsage) > 0 {
		if dst.ModelUsage == nil {
			dst.ModelUsage = make(map[string]hud.ModelTokenUsage, len(src.ModelUsage))
		}
		for k, v := range src.ModelUsage {
			dst.ModelUsage[k] = v
		}
	}
	if src.Cost != nil && src.Cost.HasSession && (dst.Cost == nil || !dst.Cost.HasSession) {
		c := *src.Cost
		dst.Cost = &c
	}
	if dst.DurationSec == 0 && src.DurationSec > 0 {
		dst.DurationSec = src.DurationSec
	}
	if len(src.Tools) > 0 {
		dst.Tools = append([]hud.ToolChip(nil), src.Tools...)
	}
	if src.Activity != nil {
		a := *src.Activity
		if a.TranscriptSeenIDs != nil {
			a.TranscriptSeenIDs = append([]string(nil), src.Activity.TranscriptSeenIDs...)
		}
		if dst.Activity == nil {
			dst.Activity = &a
		} else {
			if a.ToolsCompleted > dst.Activity.ToolsCompleted {
				dst.Activity.ToolsCompleted = a.ToolsCompleted
			}
			if a.MCPCompleted > dst.Activity.MCPCompleted {
				dst.Activity.MCPCompleted = a.MCPCompleted
			}
			if a.MCPErrors > dst.Activity.MCPErrors {
				dst.Activity.MCPErrors = a.MCPErrors
			}
			if a.AgentsCompleted > dst.Activity.AgentsCompleted {
				dst.Activity.AgentsCompleted = a.AgentsCompleted
			}
			if a.TranscriptLastTsMs > dst.Activity.TranscriptLastTsMs {
				dst.Activity.TranscriptLastTsMs = a.TranscriptLastTsMs
				dst.Activity.TranscriptSeenIDs = a.TranscriptSeenIDs
			}
		}
	}
	if src.Agents != nil {
		if dst.Agents == nil || len(src.Agents.Items) > 0 || src.Agents.Total > dst.Agents.Total || src.Agents.Running != dst.Agents.Running {
			a := *src.Agents
			a.Roles = append([]string(nil), src.Agents.Roles...)
			a.Items = append([]hud.AgentItem(nil), src.Agents.Items...)
			dst.Agents = &a
		}
	}
	if src.Tasks != nil {
		if dst.Tasks == nil || len(src.Tasks.Items) > 0 || src.Tasks.Total > dst.Tasks.Total || src.Tasks.Done > dst.Tasks.Done {
			t := *src.Tasks
			t.Items = append([]hud.TaskItem(nil), src.Tasks.Items...)
			if dst.Tasks != nil {
				if t.Background == 0 && dst.Tasks.Background > 0 {
					t.Background = dst.Tasks.Background
				}
				if t.ArtifactCount == 0 && dst.Tasks.ArtifactCount > 0 {
					t.ArtifactCount = dst.Tasks.ArtifactCount
				}
			}
			dst.Tasks = &t
		}
	}
	if src.MCP != nil {
		if dst.MCP == nil {
			dst.MCP = &hud.MCPInfo{}
		}
		if dst.MCP.ServerCount == 0 && src.MCP.ServerCount > 0 {
			dst.MCP.ServerCount = src.MCP.ServerCount
		}
		if src.MCP.ErrorCount > dst.MCP.ErrorCount {
			dst.MCP.ErrorCount = src.MCP.ErrorCount
		}
	}
	if src.Env != nil {
		if dst.Env == nil {
			dst.Env = &hud.EnvInfo{}
		}
		if src.Env.SandboxKnown {
			dst.Env.SandboxKnown = true
			dst.Env.SandboxOn = src.Env.SandboxOn
		}
		if src.Env.RuleFiles > 0 {
			dst.Env.RuleFiles = src.Env.RuleFiles
		}
		if src.Env.HookCount > 0 {
			dst.Env.HookCount = src.Env.HookCount
		}
	}
	if src.Memory != nil {
		m := *src.Memory
		dst.Memory = &m
	}
	if src.Session != nil {
		if dst.Session == nil {
			dst.Session = &hud.SessionMeta{}
		}
		if src.Session.Compactions > 0 {
			dst.Session.Compactions = src.Session.Compactions
		}
		if dst.Session.Title == "" && src.Session.Title != "" {
			dst.Session.Title = src.Session.Title
		}
	}
	if len(src.Custom) > 0 {
		if dst.Custom == nil {
			dst.Custom = make(map[string]string, len(src.Custom))
		}
		for k, v := range src.Custom {
			dst.Custom[k] = v
		}
	}
}

var (
	_ port.RenderUseCase               = (*RenderService)(nil)
	_ port.RenderWithMetaUseCase       = (*RenderService)(nil)
	_ port.DeferredCommitRenderUseCase = (*RenderService)(nil)
)
