package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

// InspectService implements port.InspectUseCase by loading recent render snapshots,
// supplementing narrow-skipped local probes, and aggregating local cost/quota caches.
type InspectService struct {
	sessionSnap port.SessionSnapshotStore
	collectors  []port.Collector
	ledger      port.LedgerStore
	quotaSnap   port.QuotaSnapshotStore
	hookStore   port.HookEventStore
	nowFn       func() time.Time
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

// SetNowFn overrides the clock source (primarily for deterministic testing).
func (s *InspectService) SetNowFn(fn func() time.Time) {
	if fn != nil {
		s.nowFn = fn
	}
}

// ListSessions returns cached recent sessions sorted newest first.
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
	return out, nil
}

// Inspect returns full unclipped session details or an empty-fallback live workspace probe.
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
		state := snap.State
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
		s.supplementState(ctx, &state)
		if s.hookStore != nil && state.HostID != "" && strings.TrimSpace(state.Workspace.SessionID) != "" {
			if hs, ok := s.hookStore.LoadFresh(state.HostID, state.Workspace.SessionID, now); ok {
				mergeHookActivity(&state, &hs)
			}
		}
		redactCanonicalState(&state)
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
			HostID: strings.ToLower(strings.TrimSpace(req.HostID)),
			Workspace: hud.WorkspaceInfo{
				CWD: cwd,
			},
		}
		if cwd != "" {
			state.Workspace.ProjectName = filepath.Base(cwd)
		}
		s.supplementState(ctx, &state)
		redactCanonicalState(&state)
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
		report.Quotas = maskScopedQuotaSnapshots(s.quotaSnap.ListAll(now))
	}

	return report, nil
}

func (s *InspectService) supplementState(ctx context.Context, state *hud.CanonicalState) {
	if len(s.collectors) == 0 || state == nil {
		return
	}
	var active []port.Collector
	for _, c := range s.collectors {
		if c != nil {
			active = append(active, c)
		}
	}
	if len(active) == 0 {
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
