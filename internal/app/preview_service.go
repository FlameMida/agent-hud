package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/hud"
	"github.com/maverick/agent-hud/internal/domain/layout"
	"github.com/maverick/agent-hud/internal/port"
)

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

	// Start from user's effective config.jsonc when available.
	prof, _ := config.PresetProfile("full")
	if s.cfgStore != nil {
		if loaded, _, err := s.cfgStore.LoadEffective(req.CWD, ""); err == nil {
			prof = loaded
		}
	}

	// Apply hostOverrides first so explicit CLI flags (--preset/--icons/--locale) always take precedence.
	effProf := prof.WithHostOverride(hostID)

	// Apply explicit CLI preset override (replacing preset rows while preserving theme/locale/metrics).
	if strings.TrimSpace(req.Preset) != "" {
		p, err := config.PresetProfile(req.Preset)
		if err != nil {
			return nil, err
		}
		effProf.Preset = p.Preset
		effProf.Layout.Rows = p.Layout.Rows
		effProf.Layout.Narrow = p.Layout.Narrow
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

	state := sampleState(hostID, width)
	ir := s.builder.Build(state, effProf, width)
	return targetEmitter.Emit(ir, effProf.EffectiveTheme(), width)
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
	return hud.CanonicalState{
		HostID:      hostID,
		WidthBudget: width,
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
			ProjectName: "agent-hud",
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
		Quotas: []hud.QuotaBucket{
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
		},
		Tokens: &hud.TokenStats{
			Total:       142_500,
			Input:       118_000,
			Output:      24_500,
			SpeedTokSec: 68,
			CacheHot:    true,
			CacheRatio:  &hud.MetricRatio{UsedPct: 88, HasPct: true},
		},
		Cost: &hud.CostInfo{
			SessionUSD: 0.48,
			HasSession: true,
			TodayUSD:   3.20,
			HasToday:   true,
		},
		DurationSec: 840, // 14m
		Tools: []hud.ToolChip{
			{Name: "Bash", Target: "go test ./...", Running: true, DurationMs: 1200},
			{Name: "Read", Running: false, Count: 4},
		},
		Agents: &hud.AgentCounts{
			Running: 2,
			Total:   3,
			Roles:   []string{"researcher", "reviewer"},
		},
		Tasks: &hud.TaskCounts{
			Done:  3,
			Total: 5,
		},
		Env: &hud.EnvInfo{
			SandboxKnown: true,
			SandboxOn:    true,
		},
		Session: &hud.SessionMeta{
			Title:       "六边形分层设计",
			HostVersion: hostVersion,
		},
	}
}
