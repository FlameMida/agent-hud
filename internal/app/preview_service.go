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

// PreviewService renders deterministic sample states across presets, locales, and widths.
type PreviewService struct {
	builder *layout.Builder
	emitter port.TargetEmitter
	tr      port.Translator
}

// NewPreviewService constructs a PreviewService.
func NewPreviewService(builder *layout.Builder, emitter port.TargetEmitter, tr port.Translator) *PreviewService {
	return &PreviewService{
		builder: builder,
		emitter: emitter,
		tr:      tr,
	}
}

// Preview renders a sample HUD using the requested preset, locale, and width.
func (s *PreviewService) Preview(_ context.Context, req port.PreviewRequest) ([]byte, error) {
	hostID := strings.ToLower(strings.TrimSpace(req.HostID))
	if hostID == "" {
		hostID = "claude"
	}
	if hostID != "claude" && hostID != "agy" {
		return nil, fmt.Errorf("invalid host %q (expected claude or agy)", req.HostID)
	}

	if req.Width < 0 {
		return nil, fmt.Errorf("invalid width %d (must be >= 0)", req.Width)
	}
	width := req.Width
	if width == 0 {
		width = 120
	}

	presetName := req.Preset
	if presetName == "" {
		presetName = "full"
	}
	prof, err := config.PresetProfile(presetName)
	if err != nil {
		return nil, err
	}

	if req.Locale != "" {
		prof.Locale = req.Locale
	}
	if req.HUDLocale != "" {
		prof.HUDLocale = req.HUDLocale
	}
	if req.Icons != "" {
		switch strings.ToLower(req.Icons) {
		case "nerd", "unicode", "ascii":
			prof.Theme.Icons = strings.ToLower(req.Icons)
			if prof.Theme.Icons == "ascii" {
				prof.Theme.Separator = " | "
			}
		default:
			return nil, fmt.Errorf("invalid icons %q (expected nerd, unicode, or ascii)", req.Icons)
		}
	}

	state := sampleState(hostID, width)
	ir := s.builder.Build(state, prof, width)
	return s.emitter.Emit(ir, prof.EffectiveTheme(), width)
}

func sampleState(hostID string, width int) hud.CanonicalState {
	modelName := "Opus 4.6"
	if hostID == "agy" {
		modelName = "Gemini 4 Carbon"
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
			Title: "六边形分层设计",
		},
	}
}
