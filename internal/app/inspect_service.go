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

	cwd := strings.TrimSpace(req.CWD)
	if cwd == "" && req.Env != nil {
		cwd = strings.TrimSpace(req.Env["PWD"])
	}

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
		if state.Workspace.CWD == "" {
			if snap.CWD != "" {
				state.Workspace.CWD = snap.CWD
			} else {
				state.Workspace.CWD = cwd
			}
		}
		if state.Workspace.SessionID == "" && snap.SessionID != "" {
			state.Workspace.SessionID = snap.SessionID
		}
		roCols := s.readOnlyCollectors()
		s.supplementState(ctx, &state, roCols)
		if s.hookStore != nil && state.HostID != "" && strings.TrimSpace(state.Workspace.SessionID) != "" {
			if hs, ok := s.hookStore.LoadFresh(state.HostID, state.Workspace.SessionID, now); ok {
				mergeHookActivity(&state, &hs)
			}
		}
		s.evaluateTelemetry(&state, roCols, req.Env, now)
		age := now.Unix() - snap.CapturedAtUnix
		if age < 0 {
			age = 0
		}
		report.FallbackEmpty = false
		report.CapturedAtUnix = snap.CapturedAtUnix
		report.AgeSec = age
		report.HostID = snap.HostID
		report.SessionID = snap.SessionID
		report.CWD = state.Workspace.CWD
		report.State = state
	} else {
		state := hud.CanonicalState{
			HostID:    strings.ToLower(strings.TrimSpace(req.HostID)),
			NowUnixMs: now.UnixMilli(),
			Workspace: hud.WorkspaceInfo{
				CWD: cwd,
			},
		}
		if cwd != "" {
			state.Workspace.ProjectName = filepath.Base(cwd)
		}
		roCols := s.readOnlyCollectors()
		s.supplementState(ctx, &state, roCols)
		s.evaluateTelemetry(&state, roCols, req.Env, now)
		report.FallbackEmpty = true
		report.HostID = state.HostID
		report.CWD = cwd
		report.State = state
	}

	if s.ledger != nil {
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

func (s *InspectService) readOnlyCollectors() []port.Collector {
	if len(s.collectors) == 0 {
		return nil
	}
	out := make([]port.Collector, 0, len(s.collectors))
	for _, c := range s.collectors {
		if c == nil {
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

func (s *InspectService) evaluateTelemetry(state *hud.CanonicalState, cols []port.Collector, env map[string]string, now time.Time) {
	if state == nil {
		return
	}
	// Restore non-persisted GatewayHost read-only from persisted CostState.BoundChannelHost or allowlisted env URLs
	// so channelMultipliers pricing matches Render 100% (cleared immediately afterward by RedactExternalDTO).
	if strings.TrimSpace(state.GatewayHost) == "" {
		if s.costResolver != nil {
			if bh := s.costResolver.BoundChannelHost(state.HostID, state.Workspace.SessionID); bh != "" {
				state.GatewayHost = bh
			}
		}
		if strings.TrimSpace(state.GatewayHost) == "" && len(env) > 0 {
			state.GatewayHost = extractInspectGatewayHost(env)
		}
	}
	prof, _ := config.PresetProfile("full")
	var cfgDomainKey, cfgFileHash string
	if s.cfgStore != nil {
		if loaded, _, err := s.cfgStore.LoadEffective(state.Workspace.CWD, ""); err == nil || loaded.Preset != "" {
			prof = loaded
		}
		if digester, ok := s.cfgStore.(configDomainDigester); ok {
			if dk, fh, valid := digester.ConfigDomainDigest(state.Workspace.CWD, ""); valid {
				cfgDomainKey, cfgFileHash = dk, fh
			}
		}
	}
	effProfile := prof.WithHostOverride(state.HostID)

	var agySteps []hud.AgyStepObservation
	if strings.EqualFold(strings.TrimSpace(state.HostID), "agy") && strings.TrimSpace(state.Workspace.TranscriptPath) != "" {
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
