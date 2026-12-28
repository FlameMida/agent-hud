package app

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

// InspectService implements port.InspectUseCase by loading recent render snapshots,
// supplementing narrow-skipped local probes strictly read-only, evaluating shared speed/cost
// telemetry, and redacting all external DTOs.
type InspectService struct {
	sessionSnap  port.SessionSnapshotStore
	collectors   []port.Collector
	ledger       port.LedgerStore
	quotaSnap    port.QuotaSnapshotStore
	hookStore    port.HookEventStore
	cfgStore     port.ConfigStore
	costResolver *CostResolver
	roCache      port.ReadOnlyCacheStore
	tr           port.Translator
	nowFn        func() time.Time
}

// NewInspectService constructs an InspectService.
func NewInspectService(
	sessionSnap port.SessionSnapshotStore,
	collectors []port.Collector,
	ledger port.LedgerStore,
	quotaSnap port.QuotaSnapshotStore,
) *InspectService {
	return &InspectService{
		sessionSnap: sessionSnap,
		collectors:  collectors,
		ledger:      ledger,
		quotaSnap:   quotaSnap,
		nowFn:       time.Now,
	}
}

// SetHookEventStore configures optional lightweight per-session CC/Agy hook sidecar reads.
func (s *InspectService) SetHookEventStore(store port.HookEventStore) {
	s.hookStore = store
}

// SetConfigStore configures read-only effective config loading for telemetry/pricing evaluation.
func (s *InspectService) SetConfigStore(store port.ConfigStore) {
	s.cfgStore = store
}

// SetCostResolver configures the shared tiered pricing and context-window resolver.
func (s *InspectService) SetCostResolver(r *CostResolver) {
	s.costResolver = r
}

// SetReadOnlyCacheStore enforces strictly zero-disk-write collector supplementation.
func (s *InspectService) SetReadOnlyCacheStore(ro port.ReadOnlyCacheStore) {
	s.roCache = ro
}

// SetTranslator configures locale resolution for InspectReport.EffectiveLocale.
func (s *InspectService) SetTranslator(tr port.Translator) {
	s.tr = tr
}

// SetNowFn overrides the clock source (primarily for deterministic testing).
func (s *InspectService) SetNowFn(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// ListSessions returns cached recent sessions sorted newest first, defensively redacted.
func (s *InspectService) ListSessions(_ context.Context) ([]port.SessionSummary, error) {
	if s.sessionSnap == nil {
		return nil, nil
	}
	now := s.nowFn().UTC()
	snaps := s.sessionSnap.List(now)
	out := make([]port.SessionSummary, 0, len(snaps))
	for _, snap := range snaps {
		model := strings.TrimSpace(snap.State.Model.DisplayName)
		if model == "" {
			model = strings.TrimSpace(snap.State.Model.ID)
		}
		age := now.Unix() - snap.CapturedAtUnix
		if age < 0 {
			age = 0
		}
		out = append(out, port.SessionSummary{
			HostID:         snap.HostID,
			SessionID:      snap.SessionID,
			CWD:            snap.CWD,
			Model:          model,
			CapturedAtUnix: snap.CapturedAtUnix,
			AgeSec:         age,
		})
	}
	return RedactSessionSummaries(out), nil
}

// Inspect returns full unclipped session details or an empty-fallback live workspace probe,
// performing strictly zero disk writes and full external DTO redaction.
func (s *InspectService) Inspect(ctx context.Context, req port.InspectRequest) (port.InspectReport, error) {
	now := s.nowFn().UTC()
	sessions, _ := s.ListSessions(ctx)

	rawCallerCWD := ""
	if strings.TrimSpace(req.CWD) != "" {
		rawCallerCWD = req.CWD
	} else if req.Env != nil && strings.TrimSpace(req.Env["PWD"]) != "" {
		rawCallerCWD = req.Env["PWD"]
	}
	callerAbsCWD, callerHasAbs := resolveAbsCWD(rawCallerCWD)

	report := port.InspectReport{
		Sessions: sessions,
	}

	var snap port.SessionSnapshot
	var found bool
	if s.sessionSnap != nil {
		snap, found = s.sessionSnap.LoadLatest(req.HostID, req.SessionID)
	}

	if found {
		state := cloneCanonicalState(snap.State)
		state.NowUnixMs = now.UnixMilli()
		if state.HostID == "" {
			state.HostID = snap.HostID
		}
		if state.Workspace.SessionID == "" && snap.SessionID != "" {
			state.Workspace.SessionID = snap.SessionID
		}

		// Determine verified directory identity (fail-closed for NoWorkspace, redacted-unverified,
		// or legacy relative-path snapshots — NEVER borrow caller directory or trust "***").
		allowDirOps := false
		dirCWD := ""
		switch {
		case snap.NoWorkspace:
			allowDirOps = false
		case snap.CWDWasRedacted:
			if snap.CWDDigest != "" && callerHasAbs {
				if verifier, ok := s.sessionSnap.(port.SnapshotCWDVerifier); ok && verifier.VerifyCWDDigest(callerAbsCWD, snap.CWDDigest) {
					allowDirOps = true
					dirCWD = callerAbsCWD
				}
			}
		default:
			snapCWD := snap.CWD
			if strings.TrimSpace(snapCWD) == "" {
				snapCWD = snap.State.Workspace.CWD
			}
			if strings.TrimSpace(snapCWD) != "" && filepath.IsAbs(snapCWD) {
				allowDirOps = true
				dirCWD = snapCWD
			}
		}

		origDisplayCWD := snap.CWD
		if origDisplayCWD == "" {
			origDisplayCWD = state.Workspace.CWD
		}
		origDisplayWsCWD := state.Workspace.CWD
		origDisplayTranscript := state.Workspace.TranscriptPath

		// Prepare in-memory probe state with strict isolation boundaries.
		if allowDirOps {
			state.Workspace.CWD = dirCWD
		} else {
			state.Workspace.CWD = ""
		}
		if snap.TranscriptPathRedacted {
			state.Workspace.TranscriptPath = ""
		}

		roCols := s.readOnlyCollectorsFiltered(allowDirOps, snap.TranscriptPathRedacted)
		s.supplementState(ctx, &state, roCols)
		if s.hookStore != nil && state.HostID != "" && strings.TrimSpace(state.Workspace.SessionID) != "" {
			if hs, ok := s.hookStore.LoadFresh(state.HostID, state.Workspace.SessionID, now); ok {
				mergeHookActivity(&state, &hs)
			}
		}
		configCWD := ""
		if allowDirOps {
			configCWD = dirCWD
		}
		effLocale, costEnabled := s.evaluateTelemetry(&state, roCols, configCWD, snap.TranscriptPathRedacted, req.Env, now)
		report.EffectiveLocale = effLocale
		report.CostEnabled = costEnabled

		// Restore display paths (never leak unredacted caller path if snapshot was redacted).
		if snap.CWDWasRedacted || !allowDirOps {
			state.Workspace.CWD = origDisplayWsCWD
		}
		if snap.TranscriptPathRedacted {
			state.Workspace.TranscriptPath = origDisplayTranscript
		}

		age := now.Unix() - snap.CapturedAtUnix
		if age < 0 {
			age = 0
		}
		report.FallbackEmpty = false
		report.CapturedAtUnix = snap.CapturedAtUnix
		report.AgeSec = age
		report.HostID = snap.HostID
		report.SessionID = snap.SessionID
		report.CWD = origDisplayCWD
		report.State = state
	} else {
		effCWD := rawCallerCWD
		if callerHasAbs {
			effCWD = callerAbsCWD
		}
		state := hud.CanonicalState{
			HostID:    strings.ToLower(strings.TrimSpace(req.HostID)),
			NowUnixMs: now.UnixMilli(),
			Workspace: hud.WorkspaceInfo{
				CWD: effCWD,
			},
		}
		if strings.TrimSpace(effCWD) != "" {
			state.Workspace.ProjectName = filepath.Base(effCWD)
		}
		roCols := s.readOnlyCollectorsFiltered(strings.TrimSpace(effCWD) != "", false)
		s.supplementState(ctx, &state, roCols)
		effLocale, costEnabled := s.evaluateTelemetry(&state, roCols, effCWD, false, req.Env, now)
		report.EffectiveLocale = effLocale
		report.CostEnabled = costEnabled
		report.FallbackEmpty = true
		report.HostID = state.HostID
		report.CWD = effCWD
		report.State = state
	}

	if report.CostEnabled && s.ledger != nil {
		today, week, count := s.ledger.Summarize(now)
		report.Ledger = port.CostLedgerSummary{
			TodayUSD:     today,
			WeekUSD:      week,
			SessionCount: count,
		}
	}
	if s.quotaSnap != nil {
		report.Quotas = s.quotaSnap.ListAll(now)
	}

	// Redact ALL external DTO fields strictly AFTER internal telemetry/pricing evaluation.
	RedactExternalDTO(&report)
	return report, nil
}

func (s *InspectService) readOnlyCollectorsFiltered(allowDirOps, transcriptRedacted bool) []port.Collector {
	if len(s.collectors) == 0 {
		return nil
	}
	out := make([]port.Collector, 0, len(s.collectors))
	for _, c := range s.collectors {
		if c == nil {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(c.Name()))
		if !allowDirOps && (name == "git" || name == "workspace" || name == "custom") {
			continue
		}
		if transcriptRedacted && name == "transcript" {
			continue
		}
		if s.roCache != nil {
			if sc, ok := c.(port.CacheScopedCollector); ok {
				out = append(out, sc.WithCacheStore(s.roCache))
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func (s *InspectService) resolveLocaleTag(configured string, env map[string]string) string {
	if s.tr != nil {
		if env != nil && strings.TrimSpace(env["AGENT_HUD_LOCALE"]) != "" {
			return s.tr.ResolveLocale(env["AGENT_HUD_LOCALE"], env)
		}
		return s.tr.ResolveLocale(configured, env)
	}
	// Pure fallback when InspectService was constructed without a Translator.
	cand := strings.TrimSpace(configured)
	if env != nil && strings.TrimSpace(env["AGENT_HUD_LOCALE"]) != "" {
		cand = strings.TrimSpace(env["AGENT_HUD_LOCALE"])
	}
	if cand == "" || strings.EqualFold(cand, "auto") {
		if env != nil {
			for _, k := range []string{"AGENT_HUD_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
				if v := strings.TrimSpace(env[k]); v != "" {
					cand = v
					break
				}
			}
		}
	}
	if cand == "" || strings.EqualFold(cand, "auto") {
		return "en"
	}
	if idx := strings.IndexAny(cand, ".@"); idx >= 0 {
		cand = cand[:idx]
	}
	cand = strings.ReplaceAll(cand, "_", "-")
	switch strings.ToLower(cand) {
	case "c", "posix", "en", "en-us", "en-gb":
		return "en"
	case "zh", "zh-cn", "zh-sg", "zh-hans":
		return "zh-CN"
	case "zh-tw", "zh-hk", "zh-mo", "zh-hant":
		return "zh-TW"
	case "ja", "ja-jp":
		return "ja"
	case "ko", "ko-kr":
		return "ko"
	default:
		return cand
	}
}

func (s *InspectService) evaluateTelemetry(
	state *hud.CanonicalState,
	cols []port.Collector,
	configCWD string,
	transcriptRedacted bool,
	env map[string]string,
	now time.Time,
) (string, bool) {
	if state == nil {
		return s.resolveLocaleTag("en", env), false
	}
	// Resolve effProfile FIRST (using already-verified trusted configCWD) BEFORE calling
	// BoundChannelHost or CostResolver so cost.enabled=false performs ZERO CostState/Ledger IO!
	prof, _ := config.PresetProfile("full")
	var cfgDomainKey, cfgFileHash string
	if s.cfgStore != nil {
		if snapLoader, ok := s.cfgStore.(port.ConfigSnapshotLoader); ok {
			if loaded, _, dk, fh, valid, err := snapLoader.LoadEffectiveWithDigest(configCWD, ""); err == nil || loaded.Preset != "" {
				prof = loaded
				if valid {
					cfgDomainKey, cfgFileHash = dk, fh
				}
			}
		} else {
			if loaded, _, err := s.cfgStore.LoadEffective(configCWD, ""); err == nil || loaded.Preset != "" {
				prof = loaded
			}
			if digester, ok := s.cfgStore.(configDomainDigester); ok {
				if dk, fh, valid := digester.ConfigDomainDigest(configCWD, ""); valid {
					cfgDomainKey, cfgFileHash = dk, fh
				}
			}
		}
	}
	effProfile := config.ResolveForHost(prof, state.HostID)
	costEnabled := effProfile.CostEnabled()
	effLocale := ""
	if s.cfgStore != nil {
		effLocale = s.resolveLocaleTag(effProfile.Locale, env)
	}

	// Restore non-persisted GatewayHost read-only ONLY when cost.enabled == true so cost.enabled=false
	// never touches CostStateStore.Load(BoundChannelHost).
	if costEnabled && strings.TrimSpace(state.GatewayHost) == "" {
		if s.costResolver != nil {
			if bh := s.costResolver.BoundChannelHost(state.HostID, state.Workspace.SessionID); bh != "" {
				state.GatewayHost = bh
			}
		}
		if strings.TrimSpace(state.GatewayHost) == "" && len(env) > 0 {
			state.GatewayHost = extractInspectGatewayHost(env)
		}
	}

	var agySteps []hud.AgyStepObservation
	if !transcriptRedacted && strings.EqualFold(strings.TrimSpace(state.HostID), "agy") && strings.TrimSpace(state.Workspace.TranscriptPath) != "" {
		for _, c := range cols {
			if sp, ok := c.(agyStepProvider); ok {
				if steps := sp.LoadAgySteps(state.Workspace.TranscriptPath); len(steps) > 0 {
					agySteps = steps
					break
				}
			}
		}
	}

	_ = EvaluateTelemetryReadOnly(state, effProfile, TelemetryReadOnlyDeps{
		CostResolver:    s.costResolver,
		QuotaSnap:       s.quotaSnap,
		HookStore:       s.hookStore,
		AgySteps:        agySteps,
		ConfigDomainKey: cfgDomainKey,
		ConfigFileHash:  cfgFileHash,
	}, now)
	if !costEnabled {
		state.Cost = nil
	}
	return effLocale, costEnabled
}

func extractInspectGatewayHost(env map[string]string) string {
	for _, key := range []string{"ANTHROPIC_BASE_URL", "OPENAI_BASE_URL", "AGY_BASE_URL", "GEMINI_BASE_URL", "GOOGLE_GEMINI_BASE_URL"} {
		raw := strings.TrimSpace(env[key])
		if raw == "" {
			continue
		}
		if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
			return strings.ToLower(strings.TrimSpace(u.Hostname()))
		}
	}
	return ""
}

func (s *InspectService) supplementState(ctx context.Context, state *hud.CanonicalState, active []port.Collector) {
	if len(active) == 0 || state == nil {
		return
	}

	colCtx, cancel := context.WithTimeout(ctx, collectorBudget)
	defer cancel()

	type colDone struct {
		idx   int
		state hud.CanonicalState
		ok    bool
	}
	ch := make(chan colDone, len(active))
	for i, col := range active {
		local := cloneStateForCollector(*state)
		go func(idx int, c port.Collector, st hud.CanonicalState) {
			ok := true
			defer func() {
				if recover() != nil {
					ok = false
				}
				ch <- colDone{idx: idx, state: st, ok: ok}
			}()
			_ = c.Collect(colCtx, &st)
		}(i, col, local)
	}

	results := make([]hud.CanonicalState, len(active))
	collected := make([]bool, len(active))
	remaining := len(active)

waitLoop:
	for remaining > 0 {
		select {
		case done := <-ch:
			if done.ok {
				results[done.idx] = done.state
				collected[done.idx] = true
			}
			remaining--
		case <-colCtx.Done():
			for {
				select {
				case done := <-ch:
					if done.ok {
						results[done.idx] = done.state
						collected[done.idx] = true
					}
				default:
					break waitLoop
				}
			}
		}
	}

	for i := range active {
		if collected[i] {
			mergeCollectorResult(state, &results[i])
		}
	}
}
