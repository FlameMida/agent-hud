package app

import (
	"context"
	"errors"
	"math"
	"strings"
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

// RenderService orchestrates host normalization, lazy collector scheduling, layout building, and emission.
type RenderService struct {
	hosts         map[string]port.HostNormalizer
	cfgStore      port.ConfigStore
	collectors    []port.Collector
	customRunner  port.CustomSegmentRunner
	ledger        port.LedgerStore
	quotaSnap     port.QuotaSnapshotStore
	sessionSnap   port.SessionSnapshotStore
	hookStore     port.HookEventStore
	swr           *SWRCoordinator
	builder       *layout.Builder
	emitter       port.TargetEmitter
	namedEmitters map[string]port.TargetEmitter
	tr            port.Translator
	nowFn         func() time.Time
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
	// Fallback for unrecognized format on render: prefer host's natural emitter.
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
// render-derived scheduling metadata (such as NextActivityExpiryUnixMs for transient chips).
func (s *RenderService) RenderWithMeta(ctx context.Context, req port.RenderRequest) (port.RenderResult, error) {
	prep, err := s.renderCore(ctx, req, false)
	if err != nil {
		return port.RenderResult{}, err
	}
	return port.RenderResult{
		Output:                   prep.Output,
		NextActivityExpiryUnixMs: prep.NextActivityExpiryUnixMs,
	}, nil
}

// PrepareRender computes a HUD frame without performing persistence writes (SessionSnapshot,
// QuotaSnapshot, CostLedger) and returns a Commit callback that the caller invokes ONLY if
// the request completes within its hard deadline.
func (s *RenderService) PrepareRender(ctx context.Context, req port.RenderRequest) (port.PreparedRender, error) {
	return s.renderCore(ctx, req, true)
}

// RenderFallback synchronously builds a stdin-only fallback frame with zero external collectors,
// zero custom commands, and zero disk writes.
func (s *RenderService) RenderFallback(req port.RenderRequest) ([]byte, error) {
	fbReq := req
	fbReq.ReadOnly = true
	fbReq.SkipSnapshot = true
	res, err := s.RenderWithMeta(context.Background(), fbReq)
	return res.Output, err
}

func (s *RenderService) renderCore(ctx context.Context, req port.RenderRequest, deferCommit bool) (port.PreparedRender, error) {
	// Reserve monotonic snapshot sequence at request intake BEFORE slow collectors run,
	// so concurrent older slow renders can never overwrite newer fast renders.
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

	// 2. Load effective config; honor undo-recovered global profile or fall back to "full" preset on error.
	profile, _ := config.PresetProfile("full")
	configCorrupted := false
	configRecoveredFromUndo := false
	if s.cfgStore != nil {
		loaded, _, err := s.cfgStore.LoadEffective(cwd, req.ConfigPath)
		if errors.Is(err, port.ErrConfigRecoveredFromUndo) {
			configRecoveredFromUndo = true
			profile = loaded
		} else if err != nil {
			configCorrupted = true
			profile, _ = config.PresetProfile("full")
		} else {
			profile = loaded
		}
	}

	// Resolve locale from explicit override, config.jsonc, or environment (LC_ALL/LANG).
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

	// 5. Concurrently execute ONLY collectors whose RequiredBy() intersects activeSet
	//    (plus conditional transcript backfill exceptions), skipping all external collectors
	//    and custom commands when ReadOnly is set (e.g., doctor smoke render).
	var activeCollectors []port.Collector
	hasDynamicCustom := false
	if !req.ReadOnly {
		for _, col := range s.collectors {
			if col == nil {
				continue
			}
			if hasSegmentOverlap(col.RequiredBy(), activeSet) ||
				(col.Name() == "transcript" && shouldConditionallyRunTranscript(hostID, state, effProfile, activeSet, widthBudget)) {
				activeCollectors = append(activeCollectors, col)
			}
		}
		hasDynamicCustom = s.customRunner != nil && len(effProfile.CustomSegments) > 0 && hasAnyCustomActive(effProfile.CustomSegments, activeSet)
	}

	if len(activeCollectors) > 0 || hasDynamicCustom {
		budget := collectorBudget
		if dl, ok := ctx.Deadline(); ok {
			// Reserve 120ms headroom for layout, emission, and snapshot/ledger persistence inside tight caller deadlines.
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
			idx      int
			state    hud.CanonicalState
			ok       bool
			timedOut bool
		}
		resCh := make(chan collectorDone, len(activeCollectors))
		var customCh chan map[string]string
		remaining := len(activeCollectors)
		if hasDynamicCustom {
			customCh = make(chan map[string]string, 1)
			remaining++
		}

		for i, col := range activeCollectors {
			local := cloneStateForCollector(state)
			go func(idx int, c port.Collector, st hud.CanonicalState) {
				ok := true
				timedOut := false
				defer func() {
					if recover() != nil {
						ok = false
					}
					resCh <- collectorDone{idx: idx, state: st, ok: ok, timedOut: timedOut}
				}()
				if s.swr != nil {
					if swrState, hit := s.swr.Collect(colCtx, c, st, req.ReadOnly); hit {
						st = swrState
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
			}(i, col, local)
		}
		if hasDynamicCustom {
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
				remaining--
			case out := <-customCh:
				customOut = out
				customCh = nil
				remaining--
			case <-colCtx.Done():
				// Drain any already-buffered results without blocking on rogue collectors.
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

	// Fill missing Context.Limit from static model table when Used > 0 and Limit == 0.
	applyContextWindowFallback(&state)

	// 6. Merge Hook sidecar, anchor render clock, apply four-host quota access matrix, and update ledger/snapshots.
	now := s.nowFn()
	nowMs := now.UnixMilli()
	state.NowUnixMs = nowMs

	if s.hookStore != nil && !req.ReadOnly && hostID != "" && strings.TrimSpace(state.Workspace.SessionID) != "" {
		if hs, ok := s.hookStore.LoadFresh(hostID, state.Workspace.SessionID, now); ok {
			mergeHookActivity(&state, &hs)
		}
	}

	nextExpiryMs := computeNextActivityExpiry(&state, activeSet, nowMs, effProfile.ActivityRetentionSecValue())

	// Skip ALL disk writes when ReadOnly is set or ctx is canceled/expired (Canceled OR DeadlineExceeded).
	skipWrites := req.ReadOnly || ctx.Err() != nil

	var deferredCommits []func()

	quotaCommit := s.applyQuotaAccessMatrix(&state, hostID, activeSet, now, skipWrites, deferCommit)
	if quotaCommit != nil {
		deferredCommits = append(deferredCommits, quotaCommit)
	}

	if s.ledger != nil && !skipWrites && state.Cost != nil && state.Cost.HasSession {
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

	// Persist lightweight session snapshot for `agent-hud inspect` on non-smoke, writable renders.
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

	// 7. Build LayoutIR and attach config recovery notice if global/workspace JSONC was invalid.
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

	commitFn := func() {
		for _, fn := range deferredCommits {
			fn()
		}
	}

	targetEmitter := s.selectEmitter(hostID, req.Format)
	if targetEmitter == nil {
		return port.PreparedRender{NextActivityExpiryUnixMs: nextExpiryMs, Commit: commitFn}, nil
	}
	out, err := targetEmitter.Emit(ir, effProfile.EffectiveTheme(), widthBudget)
	if err != nil {
		return port.PreparedRender{NextActivityExpiryUnixMs: nextExpiryMs, Commit: commitFn}, nil
	}
	return port.PreparedRender{
		Output:                   out,
		NextActivityExpiryUnixMs: nextExpiryMs,
		Commit:                   commitFn,
	}, nil
}

func (s *RenderService) applyQuotaAccessMatrix(
	state *hud.CanonicalState,
	hostID string,
	activeSet map[string]struct{},
	now time.Time,
	skipWrites bool,
	deferCommit bool,
) func() {
	// Agy strong/weak API/BYOM mode clears inline subscription buckets and forbids snapshot read/write.
	if hostID == "agy" && strings.EqualFold(strings.TrimSpace(state.BillingMode), "api") {
		state.Quotas = nil
		return nil
	}

	ttl := 5 * time.Minute
	if tp, ok := s.quotaSnap.(quotaSnapshotTTLProvider); ok && tp.TTL() > 0 {
		ttl = tp.TTL()
	}

	nowUTC := now.UTC()
	nowUnix := nowUTC.Unix()

	// Enforce consistent ObservedAtUnix TTL and dynamic ResetInSec recalculation on in-memory quotas.
	if len(state.Quotas) > 0 {
		if state.QuotaObservedAtUnix > 0 {
			age := nowUTC.Sub(time.Unix(state.QuotaObservedAtUnix, 0).UTC())
			if age > ttl {
				state.Quotas = nil
			}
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
		return nil
	}

	emailHash := ""
	if state.Session != nil {
		emailHash = state.Session.AccountEmailHash
	}
	scopeKey := hud.QuotaScopeKey(hostID, state.Model.Provider, state.Model.ID, state.BillingMode, emailHash)
	if scopeKey == "" {
		// Isolated API mode, unknown Agy billing mode, or third-party gateway: never read/write shared snapshots.
		return nil
	}

	if len(state.Quotas) > 0 {
		if !skipWrites {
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
				return commit
			}
			commit()
		}
		return nil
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
	return nil
}

func saveQuotaWithObserved(store port.QuotaSnapshotStore, scopeKey string, quotas []hud.QuotaBucket, observedAt, now time.Time) {
	if obsStore, ok := store.(observedQuotaSnapshotStore); ok {
		_ = obsStore.SaveObserved(scopeKey, quotas, observedAt, now)
		return
	}
	_ = store.Save(scopeKey, quotas, now)
}

func shouldConditionallyRunTranscript(
	hostID string,
	state hud.CanonicalState,
	effProfile config.Profile,
	activeSet map[string]struct{},
	widthBudget int,
) bool {
	hasSource := strings.TrimSpace(state.Workspace.TranscriptPath) != "" ||
		(hostID == "agy" && strings.TrimSpace(state.Workspace.SessionID) != "")
	if !hasSource {
		return false
	}
	if hostID == "agy" {
		if _, wantCtx := activeSet["context"]; wantCtx && (state.Context.Used == 0 || state.Context.Limit == 0) {
			return true
		}
		if _, wantQuota := activeSet["quota"]; wantQuota && strings.TrimSpace(state.BillingMode) == "" {
			return true
		}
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
		}
	}
	if state.Context.Limit > 0 && !state.Context.HasPct {
		pct := float64(state.Context.Used) * 100.0 / float64(state.Context.Limit)
		if pct > 100 {
			pct = 100
		}
		state.Context.UsedPct = math.Round(pct*10) / 10
		state.Context.HasPct = true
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

// cloneStateForCollector passes only read-only value input context to each collector goroutine
// so unrelated collectors never carry stale pointer output fields (like Tokens) back into mergeCollectorResult.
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
