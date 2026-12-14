package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const collectorBudget = 700 * time.Millisecond

// RenderService orchestrates host normalization, lazy collector scheduling, layout building, and emission.
type RenderService struct {
	hosts         map[string]port.HostNormalizer
	cfgStore      port.ConfigStore
	collectors    []port.Collector
	customRunner  port.CustomSegmentRunner
	ledger        port.LedgerStore
	quotaSnap     port.QuotaSnapshotStore
	sessionSnap   port.SessionSnapshotStore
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

	// 2. Load effective config; fall back to default "full" preset on syntax error.
	profile, _ := config.PresetProfile("full")
	configCorrupted := false
	if s.cfgStore != nil {
		loaded, _, err := s.cfgStore.LoadEffective(cwd, req.ConfigPath)
		if err != nil {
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

	// 5. Concurrently execute ONLY collectors whose RequiredBy() intersects activeSet,
	//    with per-goroutine panic recovery and an overall bounded collector deadline.
	var activeCollectors []port.Collector
	for _, col := range s.collectors {
		if col == nil {
			continue
		}
		if hasSegmentOverlap(col.RequiredBy(), activeSet) {
			activeCollectors = append(activeCollectors, col)
		}
	}

	hasDynamicCustom := s.customRunner != nil && len(effProfile.CustomSegments) > 0 && hasAnyCustomActive(effProfile.CustomSegments, activeSet)

	if len(activeCollectors) > 0 || hasDynamicCustom {
		budget := collectorBudget
		if dl, ok := ctx.Deadline(); ok {
			// Reserve 120ms headroom for layout, emission, and snapshot/ledger persistence inside tight caller deadlines (e.g. MCP 1s limit).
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
			idx   int
			state hud.CanonicalState
			ok    bool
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
				defer func() {
					if recover() != nil {
						ok = false
					}
					resCh <- collectorDone{idx: idx, state: st, ok: ok}
				}()
				_ = c.Collect(colCtx, &st)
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

	waitLoop:
		for remaining > 0 {
			select {
			case done := <-resCh:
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
						if done.ok {
							results[done.idx] = done.state
							collected[done.idx] = true
						}
					case out := <-customCh:
						customOut = out
						customCh = nil
					default:
						break waitLoop
					}
				}
			}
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

	// 6. Cross-host provider-scoped quota snapshot & host-namespaced daily/weekly cost ledger.
	// Skip disk writes if the caller explicitly canceled ctx (e.g. SIGTERM).
	now := s.nowFn()
	ctxCanceled := errors.Is(ctx.Err(), context.Canceled)
	if s.quotaSnap != nil {
		prov := hud.CanonicalProvider(hostID, state.Model.Provider, state.Model.ID)
		if len(state.Quotas) > 0 {
			if !ctxCanceled {
				if prov != "" {
					_ = s.quotaSnap.Save("provider-"+prov, state.Quotas, now)
					if hostID == "claude" {
						_ = s.quotaSnap.Save(hostID, state.Quotas, now)
					}
				} else {
					_ = s.quotaSnap.Save(hostID, state.Quotas, now)
				}
			}
		} else if _, wantQuota := activeSet["quota"]; wantQuota {
			if prov != "" {
				if fresh, ok := s.quotaSnap.LoadFresh("provider-"+prov, now); ok {
					state.Quotas = fresh
				} else if hostID == "claude" {
					if fresh, ok := s.quotaSnap.LoadFresh(hostID, now); ok {
						state.Quotas = fresh
					}
				}
			} else if fresh, ok := s.quotaSnap.LoadFresh(hostID, now); ok {
				state.Quotas = fresh
			}
		}
	}

	if s.ledger != nil && !ctxCanceled && state.Cost != nil && state.Cost.HasSession {
		if _, wantCost := activeSet["cost"]; wantCost && (effProfile.ShowDailyEnabled() || effProfile.ShowWeeklyEnabled()) {
			sid := strings.TrimSpace(state.Workspace.SessionID)
			if sid == "" {
				sid = "_anonymous"
			}
			ledgerKey := sid
			if hostID != "" {
				ledgerKey = hostID + ":" + sid
			}
			if todayUSD, weekUSD, err := s.ledger.RecordAndSummarize(ledgerKey, state.Cost.SessionUSD, now); err == nil {
				state.Cost.TodayUSD = todayUSD
				state.Cost.HasToday = true
				state.Cost.WeekUSD = weekUSD
				state.Cost.HasWeek = true
			}
		}
	}

	// Persist lightweight session snapshot for `agent-hud inspect` on non-smoke renders.
	// Any persistence error is silently ignored so render never fails or blocks.
	if s.sessionSnap != nil && !req.SkipSnapshot && !ctxCanceled {
		_ = s.sessionSnap.SaveIfChanged(port.SessionSnapshot{
			SchemaVersion:  1,
			CapturedAtUnix: now.UTC().Unix(),
			HostID:         hostID,
			SessionID:      state.Workspace.SessionID,
			CWD:            state.Workspace.CWD,
			State:          state,
		}, now)
	}

	// 7. Build LayoutIR and attach config recovery notice if global/workspace JSONC was corrupted.
	ir := s.builder.Build(state, effProfile, widthBudget)
	if configCorrupted {
		notice := "Config error, using defaults. Type /agent-hud to fix config."
		if s.tr != nil {
			if localized := s.tr.HUD(effProfile.Locale, effProfile.HUDLocale, "hud.config_error_notice", nil); localized != "" && localized != "hud.config_error_notice" {
				notice = localized
			}
		}
		ir.Notice = notice
	}

	targetEmitter := s.selectEmitter(hostID, req.Format)
	if targetEmitter == nil {
		return nil, nil
	}
	out, err := targetEmitter.Emit(ir, effProfile.EffectiveTheme(), widthBudget)
	if err != nil {
		return nil, nil
	}
	// 8. Hosts that hide an empty status row (Grok Build) must never receive zero bytes: when the
	//    configured layout yields no segments at all (e.g. a [git]-only row outside a repository),
	//    fall back to a model+context row, which renders from the payload alone and never needs a
	//    collector, and finally to a single space so the row survives. The fallback deliberately
	//    bypasses hostOverrides and the narrow layout rules (see emitFallbackLine): those are what
	//    produced the empty layout, so re-applying them would empty it again.
	if len(strings.TrimSpace(string(out))) == 0 {
		if reporter, ok := norm.(port.NonEmptyOutputReporter); ok && reporter.RequiresNonEmptyOutput() {
			out = s.emitFallbackLine(ir, state, effProfile, widthBudget, targetEmitter)
		}
	}
	return out, nil
}

// fallbackRow is the last-resort layout for hosts that cannot receive empty output. It contains only
// segments derived from the normalized payload (model, context), so it renders even on empty stdin.
var fallbackRow = config.RowSpec{Left: []string{"model", "context"}}

// emitFallbackLine re-renders state with a single model+context row through the service's own
// builder (so segment labels stay localized); when that is still empty it returns one space, which
// keeps the host's status row mounted without painting anything.
//
// The caller passes the already-effective (host-overridden) profile, and layout.Builder.Build
// re-applies hostOverrides[state.HostID] and the narrow rules (narrow.rows substitution,
// narrow.hideSegments filtering) to whatever profile it is handed. Handing it a copy whose
// Layout.Rows was merely overwritten therefore lets the user's rows replace the fallback row again
// and the host receives a blank status row. So the fallback copy keeps everything cosmetic from the
// effective profile (theme, metrics, locales, thresholds, cost, horizontal padding) but drops the
// only two inputs that can substitute or filter the row: HostOverrides and Layout.Narrow.
//
// By design this also overrides a user's narrow.hideSegments = ["model", "context"]: the host
// removes the whole status row on empty output, so one visible model+context line is the lesser
// surprise. Only the copy is changed; the caller's profile and its maps are never mutated.
func (s *RenderService) emitFallbackLine(ir layout.LayoutIR, state hud.CanonicalState, profile config.Profile, widthBudget int, emitter port.TargetEmitter) []byte {
	fallback := profile
	// Build re-applies the host override unconditionally; it is a no-op only while this stays nil,
	// so any future per-host override channel on Profile has to be cleared here too.
	fallback.HostOverrides = nil
	fallback.Layout = config.LayoutSpec{
		Rows:              []config.RowSpec{fallbackRow},
		HorizontalPadding: profile.Layout.HorizontalPadding,
	}
	fallbackIR := s.builder.Build(state, fallback, widthBudget)
	if out, err := emitter.Emit(fallbackIR, fallback.EffectiveTheme(), widthBudget); err == nil && len(strings.TrimSpace(string(out))) > 0 {
		return out
	}
	// Preserve a notice the primary render attached (e.g. a corrupt-config warning).
	if notice := strings.TrimSpace(ir.Notice); notice != "" {
		return []byte(notice + "\n")
	}
	return []byte(" \n")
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

// cloneStateForCollector passes only read-only input context to each collector goroutine
// so unrelated collectors never carry stale output fields (like Tokens) back into mergeCollectorResult.
func cloneStateForCollector(s hud.CanonicalState) hud.CanonicalState {
	return hud.CanonicalState{
		HostID:      s.HostID,
		WidthBudget: s.WidthBudget,
		Workspace:   s.Workspace,
		DurationSec: s.DurationSec,
	}
}

func mergeCollectorResult(dst, src *hud.CanonicalState) {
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
	if dst.DurationSec == 0 && src.DurationSec > 0 {
		dst.DurationSec = src.DurationSec
	}
	if len(src.Tools) > 0 {
		dst.Tools = append([]hud.ToolChip(nil), src.Tools...)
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
