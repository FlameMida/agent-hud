package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/hud"
	"github.com/maverick/agent-hud/internal/domain/layout"
	"github.com/maverick/agent-hud/internal/port"
)

// RenderService orchestrates host normalization, lazy collector scheduling, layout building, and emission.
type RenderService struct {
	hosts      map[string]port.HostNormalizer
	cfgStore   port.ConfigStore
	collectors []port.Collector
	ledger     port.LedgerStore
	quotaSnap  port.QuotaSnapshotStore
	builder    *layout.Builder
	emitter    port.TargetEmitter
	tr         port.Translator
	nowFn      func() time.Time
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

// Render executes a single HUD render pass with narrow-aware lazy collector pruning and zero-failure fallback.
func (s *RenderService) Render(ctx context.Context, req port.RenderRequest) ([]byte, error) {
	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	norm := s.hosts[hostID]

	// 1. Load effective config; fall back to default "full" preset on syntax error.
	profile, _ := config.PresetProfile("full")
	configCorrupted := false
	cwd := req.CWD
	if cwd == "" && req.Env != nil {
		cwd = req.Env["PWD"]
	}

	// Peek normalized state early if needed to discover workspace CWD from stdin payload.
	prelimState := hud.CanonicalState{HostID: hostID}
	if norm != nil {
		if normalized, err := norm.Normalize(req.RawStdin, req.Env); err == nil {
			prelimState = normalized
		} else {
			prelimState = normalized
		}
	}
	if prelimState.Workspace.CWD != "" {
		cwd = prelimState.Workspace.CWD
	} else if cwd != "" {
		prelimState.Workspace.CWD = cwd
	}

	if s.cfgStore != nil {
		loaded, _, err := s.cfgStore.LoadEffective(cwd, req.ConfigPath)
		if err != nil {
			configCorrupted = true
			profile, _ = config.PresetProfile("full")
		} else {
			profile = loaded
		}
	}

	// Resolve locale from config or environment.
	if s.tr != nil {
		if req.Env != nil && req.Env["AGENT_HUD_LOCALE"] != "" {
			profile.Locale = s.tr.ResolveLocale(req.Env["AGENT_HUD_LOCALE"], req.Env)
		} else {
			profile.Locale = s.tr.ResolveLocale(profile.Locale, req.Env)
		}
	}

	// 2. Compute effective width budget using horizontal padding from profile.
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

	// 3. Pre-prune: compute active segment IDs for this host and width BEFORE running any collector.
	effectiveRows := effProfile.EffectiveRows(hostID, widthBudget)
	activeSet := collectActiveSegments(effectiveRows)

	// 4. Concurrently execute ONLY collectors whose RequiredBy() intersects activeSet.
	var activeCollectors []port.Collector
	for _, col := range s.collectors {
		if col == nil {
			continue
		}
		if hasSegmentOverlap(col.RequiredBy(), activeSet) {
			activeCollectors = append(activeCollectors, col)
		}
	}

	if len(activeCollectors) > 0 {
		results := make([]hud.CanonicalState, len(activeCollectors))
		var wg sync.WaitGroup
		for i, col := range activeCollectors {
			results[i] = cloneStateForCollector(state)
			wg.Add(1)
			go func(idx int, c port.Collector) {
				defer wg.Done()
				_ = c.Collect(ctx, &results[idx])
			}(i, col)
		}
		wg.Wait()

		for i, col := range activeCollectors {
			mergeCollectorResult(&state, &results[i], col.Name())
		}
	}

	// 5. Cross-session quota snapshot & daily/weekly cost ledger.
	now := s.nowFn()
	if s.quotaSnap != nil {
		if len(state.Quotas) > 0 {
			_ = s.quotaSnap.Save(hostID, state.Quotas, now)
		} else if _, wantQuota := activeSet["quota"]; wantQuota {
			if fresh, ok := s.quotaSnap.LoadFresh(hostID, now); ok {
				state.Quotas = fresh
			}
		}
	}

	if s.ledger != nil && state.Cost != nil && state.Cost.HasSession {
		if _, wantCost := activeSet["cost"]; wantCost && (effProfile.ShowDailyEnabled() || effProfile.ShowWeeklyEnabled()) {
			if todayUSD, weekUSD, err := s.ledger.RecordAndSummarize(state.Workspace.SessionID, state.Cost.SessionUSD, now); err == nil {
				state.Cost.TodayUSD = todayUSD
				state.Cost.HasToday = true
				state.Cost.WeekUSD = weekUSD
				state.Cost.HasWeek = true
			}
		}
	}

	// 6. Build LayoutIR and attach config recovery notice if global/workspace JSONC was corrupted.
	ir := s.builder.Build(state, effProfile, widthBudget)
	if configCorrupted {
		notice := "Config error, using defaults. Type /hud to fix config."
		if s.tr != nil {
			if localized := s.tr.HUD(effProfile.Locale, effProfile.HUDLocale, "hud.config_error_notice", nil); localized != "" && localized != "hud.config_error_notice" {
				notice = localized
			}
		}
		ir.Notice = notice
	}

	if s.emitter == nil {
		return nil, nil
	}
	out, err := s.emitter.Emit(ir, effProfile.EffectiveTheme(), widthBudget)
	if err != nil {
		return nil, nil
	}
	return out, nil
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

func cloneStateForCollector(s hud.CanonicalState) hud.CanonicalState {
	cp := hud.CanonicalState{
		HostID:      s.HostID,
		WidthBudget: s.WidthBudget,
		Workspace:   s.Workspace,
		DurationSec: s.DurationSec,
	}
	if s.Tokens != nil {
		t := *s.Tokens
		cp.Tokens = &t
	}
	return cp
}

func mergeCollectorResult(dst, src *hud.CanonicalState, _ string) {
	if src.Git != nil {
		g := *src.Git
		dst.Git = &g
	}
	if src.Tokens != nil {
		if dst.Tokens == nil || src.Tokens.Total > dst.Tokens.Total || src.Tokens.SpeedTokSec > 0 || src.Tokens.CacheRatio != nil {
			t := *src.Tokens
			if dst.Tokens != nil && dst.Tokens.Total > t.Total {
				t.Total = dst.Tokens.Total
				t.Input = dst.Tokens.Input
				t.Output = dst.Tokens.Output
			}
			dst.Tokens = &t
		}
	}
	if dst.DurationSec == 0 && src.DurationSec > 0 {
		dst.DurationSec = src.DurationSec
	}
	if len(src.Tools) > 0 {
		dst.Tools = append([]hud.ToolChip(nil), src.Tools...)
	}
	if dst.Agents == nil && src.Agents != nil {
		a := *src.Agents
		dst.Agents = &a
	}
	if dst.Tasks == nil && src.Tasks != nil {
		t := *src.Tasks
		dst.Tasks = &t
	}
	if src.MCP != nil {
		if dst.MCP == nil {
			dst.MCP = &hud.MCPInfo{}
		}
		if src.MCP.ServerCount > 0 {
			dst.MCP.ServerCount = src.MCP.ServerCount
		}
		if src.MCP.ErrorCount > 0 {
			dst.MCP.ErrorCount += src.MCP.ErrorCount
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
