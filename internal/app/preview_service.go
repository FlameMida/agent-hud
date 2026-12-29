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
			if effProf.Theme.Icons == "ascii" && effProf.Theme.Separator == "" {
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
	reconcileStateContextPure(&state, state.Context, effProf, 0, effProf.AgyLocalDbEnabled())
	ir := s.builder.Build(state, effProf, width)
	if req.HeightBudget > 0 {
		layout.ApplyVerticalBudgetWithCapacity(&ir, req.HeightBudget)
	}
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
	modelID := "claude-opus-4-6"
	modelName := "Opus 4.6"
	provider := "anthropic"
	effort := "high"
	fastMode := false
	hostVersion := ""
	switch hostID {
	case "agy":
		modelID = "gemini-3-pro"
		modelName = "Gemini 3 Pro"
		provider = ""
		effort = "xhigh"
	case "pi":
		modelID = "claude-sonnet-4-5"
		modelName = "Sonnet 4.5"
		provider = "anthropic"
		effort = "high"
	case "codex":
		modelID = "gpt-5.4"
		modelName = "GPT-5.4"
		provider = "openai"
		effort = "xhigh"
		fastMode = true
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
				Ratio:     hud.MetricRatio{UsedPct: 62, HasPct: true},
				ResetText: "1h47m",
			},
			{
				ID:        "gemini-weekly",
				Label:     "gemini-weekly",
				Ratio:     hud.MetricRatio{UsedPct: 75, HasPct: true},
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
	} else if hostID == "pi" {
		quotas = []hud.QuotaBucket{
			{
				ID:        "5h",
				Label:     "5h",
				Ratio:     hud.MetricRatio{UsedPct: 34, HasPct: true},
				ResetText: "2h45m",
			},
			{
				ID:        "7d",
				Label:     "7d",
				Ratio:     hud.MetricRatio{UsedPct: 19, HasPct: true},
				ResetText: "5d",
			},
		}
	} else if hostID == "codex" {
		quotas = []hud.QuotaBucket{
			{
				ID:        "5h",
				Label:     "5h",
				Ratio:     hud.MetricRatio{UsedPct: 48, HasPct: true},
				ResetText: "3h10m",
			},
			{
				ID:        "7d",
				Label:     "7d",
				Ratio:     hud.MetricRatio{UsedPct: 55, HasPct: true},
				ResetText: "2d4h",
			},
		}
	}
	speedSample := &hud.SpeedInfo{
		CurrentTokSec:     68,
		CurrentProvenance: hud.SpeedProvenanceMeasured,
		SessionAvgTokSec:  54,
		SampleCount:       4,
		TTFTMs:            420,
		TTFTProvenance:    hud.SpeedProvenanceEstimated,
	}
	switch hostID {
	case "agy":
		speedSample.CurrentTokSec = 92
		speedSample.SessionAvgTokSec = 78
		speedSample.TTFTMs = 0
		speedSample.TTFTProvenance = hud.SpeedProvenanceUnavailable
	case "pi":
		speedSample.CurrentTokSec = 74
		speedSample.SessionAvgTokSec = 62
		speedSample.TTFTMs = 310
		speedSample.TTFTProvenance = hud.SpeedProvenanceMeasured
	case "codex":
		speedSample.CurrentTokSec = 84
		speedSample.SessionAvgTokSec = 71
		speedSample.TTFTMs = 0
		speedSample.TTFTProvenance = hud.SpeedProvenanceUnavailable
	}

	envInfo := &hud.EnvInfo{
		SandboxKnown: false,
		SandboxOn:    false,
		RuleFiles:    2,
		HookCount:    1,
	}
	switch hostID {
	case "agy":
		envInfo.SandboxKnown = true
		envInfo.SandboxOn = true
	case "codex":
		envInfo.SandboxKnown = true
		envInfo.SandboxOn = false
	}

	var tools []hud.ToolChip
	var activity *hud.ActivitySummary
	var agents *hud.AgentCounts
	var tasks *hud.TaskCounts
	mcpInfo := &hud.MCPInfo{
		ServerCount: 2,
		ErrorCount:  0,
	}
	switch hostID {
	case "agy":
		tools = []hud.ToolChip{
			{ID: "preview-read", Name: "read_file", Target: "builder.go", Running: true, DurationMs: 400, StartedAtUnixMs: previewNow.Add(-400 * time.Millisecond).UnixMilli(), Category: "tool"},
		}
		activity = &hud.ActivitySummary{ToolsCompleted: 6}
		agents = &hud.AgentCounts{
			Running: 2,
			Total:   3,
			Items: []hud.AgentItem{
				{Role: "researcher", Running: true},
				{Role: "reviewer", Running: true},
				{Role: "planner", Running: false},
			},
		}
		tasks = &hud.TaskCounts{Done: 3, Total: 5}
		mcpInfo.UsedServers = []string{"codegraph", "blender"}
		mcpInfo.ConfiguredServers = []string{"blender", "context7"}
	case "claude":
		tools = []hud.ToolChip{
			{ID: "preview-bash", Name: "Bash", Target: "go test ./...", Running: true, DurationMs: 1200, StartedAtUnixMs: previewNow.Add(-1200 * time.Millisecond).UnixMilli(), Category: "tool"},
		}
		activity = &hud.ActivitySummary{ToolsCompleted: 4}
		agents = &hud.AgentCounts{
			Running: 2,
			Total:   3,
			Items: []hud.AgentItem{
				{Role: "researcher", Running: true},
				{Role: "reviewer", Running: true},
				{Role: "planner", Running: false},
			},
		}
		tasks = &hud.TaskCounts{Done: 3, Total: 5}
		mcpInfo.UsedServers = []string{"context7", "blender"}
		mcpInfo.ConfiguredServers = []string{"context7", "blender"}
	case "pi":
		tools = []hud.ToolChip{
			{ID: "preview-edit", Name: "edit", Target: "presets.go", Running: true, DurationMs: 600, StartedAtUnixMs: previewNow.Add(-600 * time.Millisecond).UnixMilli(), Category: "tool"},
			{ID: "preview-mcp-cg", Name: "mcp:codegraph", Running: true, StartedAtUnixMs: previewNow.Add(-300 * time.Millisecond).UnixMilli(), IsMCP: true, Category: "mcp"},
		}
		activity = &hud.ActivitySummary{ToolsCompleted: 5}
		mcpInfo.UsedServers = []string{"codegraph"}
		mcpInfo.ConfiguredServers = []string{"codegraph", "context7"}
	case "codex":
		// Codex sample has no active tool/agent/task row (matching final-hud-v8).
		mcpInfo.ServerCount = 1
		mcpInfo.UsedServers = []string{"blender"}
		mcpInfo.ConfiguredServers = []string{"blender"}
	}

	var agyDBSample *hud.AgyDBTelemetry
	if hostID == "agy" {
		agyDBSample = &hud.AgyDBTelemetry{
			Available:       true,
			UsableGenCount:  1,
			CtxUsed:         420_000,
			CtxMax:          1_000_000,
			LastModelName:   modelID,
			LastModelFamily: hud.CanonicalModelFamily(modelID),
		}
	}

	return hud.CanonicalState{
		HostID:      hostID,
		WidthBudget: width,
		NowUnixMs:   previewNow.UnixMilli(),
		Status: hud.AgentStatus{
			State: "working",
		},
		Model: hud.ModelInfo{
			ID:          modelID,
			DisplayName: modelName,
			Provider:    provider,
			Effort:      effort,
			FastMode:    fastMode,
		},
		Context: hud.MetricRatio{
			Used:           420_000,
			Limit:          1_000_000,
			HasLimit:       true,
			UsedPct:        42,
			HasPct:         true,
			LimitSource:    "host",
			HasHostUsed:    true,
			HostUsedPct:    42,
			HasHostUsedPct: true,
		},
		AgyDB: agyDBSample,
		Workspace: hud.WorkspaceInfo{
			CWD:         "/Users/dev/workspace/agent-hud",
			ProjectDir:  "/Users/dev/workspace/agent-hud",
			ProjectName: "agent-hud",
			HomeDir:     "/Users/dev",
		},
		Git: &hud.GitInfo{
			Branch:   "feat/layout-v3",
			Staged:   2,
			Modified: 3,
			Ahead:    1,
			Dirty:    true,
		},
		Quotas: quotas,
		Tokens: &hud.TokenStats{
			Total:       142_500,
			Input:       118_000,
			Output:      24_500,
			SpeedTokSec: speedSample.CurrentTokSec,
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
		Tools:       tools,
		Activity:    activity,
		Agents:      agents,
		Tasks:       tasks,
		MCP:         mcpInfo,
		Env:         envInfo,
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
