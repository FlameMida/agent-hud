package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

var previewNow = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

// PreviewService renders deterministic sample states using effective config.jsonc plus CLI overrides.
type PreviewService struct {
	cfgStore      port.ConfigStore
	builder       *layout.Builder
	emitter       port.TargetEmitter
	namedEmitters map[string]port.TargetEmitter
	tr            port.Translator
}

// NewPreviewService constructs a PreviewService.
func NewPreviewService(cfgStore port.ConfigStore, builder *layout.Builder, emitter port.TargetEmitter, tr port.Translator) *PreviewService {
	return &PreviewService{
		cfgStore: cfgStore,
		builder:  builder,
		emitter:  emitter,
		tr:       tr,
	}
}

// SetNamedEmitter registers an additional named TargetEmitter (e.g., "uitree").
func (s *PreviewService) SetNamedEmitter(format string, e port.TargetEmitter) {
	key := strings.ToLower(strings.TrimSpace(format))
	if key == "" || e == nil {
		return
	}
	if s.namedEmitters == nil {
		s.namedEmitters = make(map[string]port.TargetEmitter)
	}
	s.namedEmitters[key] = e
}

// Preview renders a sample HUD honoring config.jsonc (locale, hudLocale, preset, theme, metrics)
// overridden by any explicitly provided CLI request flags.
func (s *PreviewService) Preview(_ context.Context, req port.PreviewRequest) ([]byte, error) {
	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	if hostID == "" {
		hostID = "claude"
	}
	if hostID != "claude" && hostID != "agy" && hostID != "pi" && hostID != "codex" {
		return nil, fmt.Errorf("invalid host %q (expected claude, agy, pi, or codex)", req.HostID)
	}

	targetEmitter := s.emitter
	if fmtReq := strings.ToLower(strings.TrimSpace(req.Format)); fmtReq != "" && fmtReq != "ansi" {
		if fmtReq == "uitree" {
			if e, ok := s.namedEmitters["uitree"]; ok && e != nil {
				targetEmitter = e
			} else {
				return nil, fmt.Errorf("uitree emitter unavailable")
			}
		} else {
			return nil, fmt.Errorf("invalid format %q (expected ansi or uitree)", req.Format)
		}
	}

	if req.Width < 0 {
		return nil, fmt.Errorf("invalid width %d (must be >= 0)", req.Width)
	}
	width := req.Width
	if width == 0 {
		width = 120
	}

	// Start from DraftProfile (zero disk I/O) or user's effective config.jsonc when available.
	var prof config.Profile
	if req.DraftProfile != nil {
		base, _ := config.PresetProfile("full")
		prof = applyDraftProfile(base, *req.DraftProfile)
	} else {
		prof, _ = config.PresetProfile("full")
		if s.cfgStore != nil {
			if loaded, _, err := s.cfgStore.LoadEffective(req.CWD, ""); err == nil ||
				errors.Is(err, port.ErrConfigRecoveredFromUndo) ||
				errors.Is(err, port.ErrWorkspaceConfigInvalid) {
				prof = loaded
			}
		}
	}

	// Single-entry host resolution first so explicit CLI flags (--preset/--theme/--icons/--locale) always win.
	effProf := config.ResolveForHost(prof, hostID)

	// Apply explicit CLI preset override (replacing preset rows while preserving theme/locale/metrics).
	if strings.TrimSpace(req.Preset) != "" {
		p, err := config.PresetProfile(req.Preset)
		if err != nil {
			return nil, err
		}
		effProf.Preset = p.Preset
		effProf.Layout.Rows = p.Layout.Rows
		effProf.Layout.Narrow = p.Layout.Narrow
		effProf.ProvenanceResolved = true
		effProf.ExplicitWideRows = false
		effProf.ExplicitNarrowRows = false
		effProf.ExplicitHideSegments = false
	}

	// Apply explicit CLI theme override (supersedes hostOverrides.<host>.theme.name while keeping explicit color slots).
	if strings.TrimSpace(req.Theme) != "" {
		themeName := strings.ToLower(strings.TrimSpace(req.Theme))
		if _, ok := config.ThemePreset(themeName); !ok {
			return nil, fmt.Errorf("invalid theme %q (expected one of: %s)", req.Theme, strings.Join(config.ThemeNames(), ", "))
		}
		effProf.Theme.Name = themeName
	}

	if req.Locale != "" {
		effProf.Locale = req.Locale
	}
	if req.HUDLocale != "" {
		effProf.HUDLocale = req.HUDLocale
	}
	if s.tr != nil {
		effProf.Locale = s.tr.ResolveLocale(effProf.Locale, req.Env)
	}

	if req.Icons != "" {
		switch strings.ToLower(req.Icons) {
		case "nerd", "unicode", "ascii":
			effProf.Theme.Icons = strings.ToLower(req.Icons)
			if effProf.Theme.Icons == "ascii" {
				effProf.Theme.Separator = " | "
			}
		default:
			return nil, fmt.Errorf("invalid icons %q (expected nerd, unicode, or ascii)", req.Icons)
		}
	}

	var state hud.CanonicalState
	if req.StateOverride != nil {
		state = *req.StateOverride
		if state.HostID == "" {
			state.HostID = hostID
		}
		if state.WidthBudget <= 0 {
			state.WidthBudget = width
		}
		if state.Workspace.HomeDir == "" {
			state.Workspace.HomeDir = resolveHomeDir(req.Env, true)
		}
	} else {
		state = sampleState(hostID, width)
	}
	if !state.NoColor {
		state.NoColor = resolveNoColor(req.Env)
	}
	if len(effProf.CustomSegments) > 0 {
		clonedCustom := make(map[string]string, len(state.Custom)+len(effProf.CustomSegments))
		for k, v := range state.Custom {
			clonedCustom[k] = v
		}
		for k, spec := range effProf.CustomSegments {
			if strings.TrimSpace(clonedCustom[k]) == "" {
				if strings.TrimSpace(spec.Label) != "" {
					clonedCustom[k] = "ok"
				} else {
					clonedCustom[k] = k
				}
			}
		}
		state.Custom = clonedCustom
	}
	ir := s.builder.Build(state, effProf, width)
	return targetEmitter.Emit(ir, effProf.EffectiveTheme(), width)
}

func applyDraftProfile(base, draft config.Profile) config.Profile {
	merged, _ := config.MergeWorkspaceOverlay(base, draft, false)
	if len(draft.CustomSegments) > 0 {
		merged.CustomSegments = make(map[string]config.CustomSegmentSpec, len(draft.CustomSegments))
		for k, v := range draft.CustomSegments {
			merged.CustomSegments[k] = v
		}
	}
	if len(draft.HostOverrides) > 0 {
		for h, ov := range draft.HostOverrides {
			if ov != nil && len(ov.CustomSegments) > 0 {
				if merged.HostOverrides == nil {
					merged.HostOverrides = make(map[string]*config.Profile)
				}
				if merged.HostOverrides[h] == nil {
					cp := config.CloneProfile(*ov)
					merged.HostOverrides[h] = &cp
				} else {
					cs := make(map[string]config.CustomSegmentSpec, len(ov.CustomSegments))
					for k, v := range ov.CustomSegments {
						cs[k] = v
					}
					merged.HostOverrides[h].CustomSegments = cs
				}
			}
		}
	}
	return merged
}

func sampleState(hostID string, width int) hud.CanonicalState {
	modelName := "Opus 4.6"
	provider := "anthropic"
	hostVersion := ""
	switch hostID {
	case "agy":
		modelName = "Gemini 4 Carbon"
		provider = ""
	case "pi":
		modelName = "Sonnet 4.5"
		provider = "anthropic"
	case "codex":
		modelName = "GPT-5.4"
		provider = "openai"
		hostVersion = "0.174.0"
	}
	quotas := []hud.QuotaBucket{
		{
			ID:        "5h",
			Label:     "5h",
			Ratio:     hud.MetricRatio{UsedPct: 75, HasPct: true},
			ResetText: "1h42m",
		},
		{
			ID:        "7d",
			Label:     "7d",
			Ratio:     hud.MetricRatio{UsedPct: 31, HasPct: true},
			ResetText: "4d",
		},
	}
	if hostID == "agy" {
		quotas = []hud.QuotaBucket{
			{
				ID:        "gemini-5h",
				Label:     "gemini-5h",
				Ratio:     hud.MetricRatio{UsedPct: 8, HasPct: true},
				ResetText: "4h41m",
			},
			{
				ID:        "gemini-weekly",
				Label:     "gemini-weekly",
				Ratio:     hud.MetricRatio{UsedPct: 62, HasPct: true},
				ResetText: "4d",
			},
			{
				ID:        "3p-5h",
				Label:     "3p-5h",
				Ratio:     hud.MetricRatio{UsedPct: 12, HasPct: true},
				ResetText: "3h15m",
			},
			{
				ID:        "3p-weekly",
				Label:     "3p-weekly",
				Ratio:     hud.MetricRatio{UsedPct: 24, HasPct: true},
				ResetText: "5d",
			},
		}
	}
	speedSample := &hud.SpeedInfo{
		CurrentTokSec:     68,
		CurrentProvenance: hud.SpeedProvenanceMeasured,
		SessionAvgTokSec:  54,
		SampleCount:       4,
		TTFTMs:            1200,
		TTFTProvenance:    hud.SpeedProvenanceMeasured,
	}
	switch hostID {
	case "agy", "codex":
		speedSample.TTFTMs = 0
		speedSample.TTFTProvenance = hud.SpeedProvenanceUnavailable
	case "claude":
		speedSample.TTFTProvenance = hud.SpeedProvenanceEstimated
	}
	return hud.CanonicalState{
		HostID:      hostID,
		WidthBudget: width,
		NowUnixMs:   previewNow.UnixMilli(),
		Status: hud.AgentStatus{
			State:     "working",
			CycleMode: "PLAN",
			VimMode:   "N",
		},
		Model: hud.ModelInfo{
			DisplayName: modelName,
			Provider:    provider,
			Effort:      "high",
		},
		Context: hud.MetricRatio{
			Used:     100_000,
			Limit:    1_000_000,
			HasLimit: true,
			UsedPct:  10,
			HasPct:   true,
		},
		Workspace: hud.WorkspaceInfo{
			CWD:         "/Users/dev/workspace/platform/services/agent-hud",
			ProjectDir:  "/Users/dev/workspace/platform/services/agent-hud",
			ProjectName: "agent-hud",
			HomeDir:     "/Users/dev",
		},
		Git: &hud.GitInfo{
			Branch:     "feat/hexagonal-ddd",
			Staged:     2,
			Modified:   3,
			Ahead:      1,
			AddedLines: 48,
			DelLines:   12,
			Dirty:      true,
		},
		Quotas: quotas,
		Tokens: &hud.TokenStats{
			Total:       142_500,
			Input:       118_000,
			Output:      24_500,
			SpeedTokSec: 68,
			CacheHot:    true,
			CacheRatio:  &hud.MetricRatio{UsedPct: 88, HasPct: true},
		},
		Speed: speedSample,
		Cost: &hud.CostInfo{
			SessionUSD: 0.48,
			HasSession: true,
			TodayUSD:   3.20,
			HasToday:   true,
			WeekUSD:    14.80,
			HasWeek:    true,
		},
		DurationSec: 840, // 14m
		Tools: []hud.ToolChip{
			{ID: "preview-bash", Name: "Bash", Target: "go test ./...", Running: true, DurationMs: 1200, StartedAtUnixMs: previewNow.Add(-1200 * time.Millisecond).UnixMilli(), Category: "tool"},
			{ID: "preview-read", Name: "Read", Target: "builder.go", Running: false, Count: 4, CompletedAtUnixMs: previewNow.Add(-2 * time.Second).UnixMilli(), Category: "tool"},
		},
		Activity: &hud.ActivitySummary{
			ToolsCompleted:  4,
			AgentsCompleted: 1,
		},
		Agents: &hud.AgentCounts{
			Running: 2,
			Total:   3,
			Roles:   []string{"researcher", "reviewer"},
			Items: []hud.AgentItem{
				{Role: "researcher", Running: true},
				{Role: "reviewer", Running: true},
				{Role: "planner", Running: false},
			},
		},
		Tasks: &hud.TaskCounts{
			Done:  3,
			Total: 5,
			Items: []hud.TaskItem{
				{Text: "Design hexagonal ports", Done: true},
				{Text: "Implement JSONC patcher", Done: true},
				{Text: "Verify 5-language catalog", Done: true},
				{Text: "Build Config Studio TUI", Done: false},
				{Text: "Wire CLI entrypoints", Done: false},
			},
		},
		MCP: &hud.MCPInfo{
			ServerCount: 3,
			ErrorCount:  0,
		},
		Env: &hud.EnvInfo{
			SandboxKnown: true,
			SandboxOn:    true,
			RuleFiles:    2,
			HookCount:    1,
		},
		Memory: &hud.MetricRatio{
			Used:     10_000,
			Limit:    16_000,
			HasLimit: true,
			UsedPct:  62.5,
			HasPct:   true,
			Unit:     "MB",
		},
		Session: &hud.SessionMeta{
			Title:       "六边形分层设计",
			HostVersion: hostVersion,
		},
	}
}
