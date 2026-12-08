package tui

import (
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

const animTickInterval = 160 * time.Millisecond

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

type animTickMsg time.Time

func scheduleAnimTick() tea.Cmd {
	return tea.Tick(animTickInterval, func(t time.Time) tea.Msg {
		return animTickMsg(t)
	})
}

// IsReducedMotion reports whether TUI animations should degrade to static frames
// based on NO_COLOR, TERM=dumb, or AGENT_HUD_REDUCED_MOTION=1.
func IsReducedMotion(env map[string]string) bool {
	if env == nil {
		return false
	}
	if strings.TrimSpace(env["NO_COLOR"]) != "" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(env["TERM"]), "dumb") {
		return true
	}
	rm := strings.ToLower(strings.TrimSpace(env["AGENT_HUD_REDUCED_MOTION"]))
	return rm == "1" || rm == "true" || rm == "yes"
}

// LoadAnimator drives gentle 160ms spinner ticks and optional live-load threshold demonstrations.
type LoadAnimator struct {
	Enabled       bool
	ReducedMotion bool
	Step          int
}

// Advance increments the animation frame when motion is allowed.
func (a *LoadAnimator) Advance() {
	if a.ReducedMotion {
		return
	}
	a.Step++
}

// Toggle toggles the live-load animation unless ReducedMotion is active.
func (a *LoadAnimator) Toggle() {
	if a.ReducedMotion {
		a.Enabled = false
		return
	}
	a.Enabled = !a.Enabled
}

// SpinnerGlyph returns the current spinner frame (or static bullet under ReducedMotion).
func (a LoadAnimator) SpinnerGlyph() string {
	if a.ReducedMotion {
		return "●"
	}
	return spinnerFrames[a.Step%len(spinnerFrames)]
}

// BuildStateOverride constructs a smoothly oscillating CanonicalState crossing warn/critical thresholds
// when Enabled && !ReducedMotion; otherwise returns nil so PreviewService uses its static sample state.
func (a LoadAnimator) BuildStateOverride(hostID string, width int) *hud.CanonicalState {
	if !a.Enabled || a.ReducedMotion {
		return nil
	}
	phase := float64(a.Step%60) / 60.0 * 2.0 * math.Pi
	wave := (math.Sin(phase) + 1.0) / 2.0 // 0..1

	ctxPct := 12.0 + wave*80.0   // 12% -> 92% (crosses 60% warn & 85% critical)
	quotaPct := 35.0 + wave*60.0 // 35% -> 95% (crosses 60% warn & 90% critical)
	memPct := 50.0 + wave*44.0   // 50% -> 94% (crosses 75% warn & 90% critical)

	modelName := "Opus 4.6"
	provider := "anthropic"
	hostVersion := ""
	switch hostID {
	case "agy":
		modelName = "Gemini 4 Carbon"
		provider = ""
	case "pi":
		modelName = "Sonnet 4.5"
	case "codex":
		modelName = "GPT-5.4"
		provider = "openai"
		hostVersion = "0.174.0"
	case "kimi":
		modelName = "Kimi K2 Thinking"
		provider = "moonshot"
	case "qwen":
		modelName = "Qwen3-Coder"
		provider = "alibaba"
	case "cursor":
		modelName = "Sonnet 4.5"
		provider = "anthropic"
	case "grok":
		modelName = "Grok 4.20"
		provider = "xai"
	case "copilot":
		modelName = "Claude Sonnet 4.5"
		provider = "anthropic"
	}

	return &hud.CanonicalState{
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
			Used:     int64(ctxPct * 10_000),
			Limit:    1_000_000,
			HasLimit: true,
			UsedPct:  ctxPct,
			HasPct:   true,
		},
		Workspace: hud.WorkspaceInfo{ProjectName: "agent-hud"},
		Git: &hud.GitInfo{
			Branch:     "feat/tui-configurator",
			Staged:     2,
			Modified:   3,
			Ahead:      1,
			AddedLines: 48,
			DelLines:   12,
			Dirty:      true,
		},
		Quotas: []hud.QuotaBucket{
			{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: quotaPct, HasPct: true}, ResetText: "1h42m"},
			{ID: "7d", Label: "7d", Ratio: hud.MetricRatio{UsedPct: 31 + wave*20, HasPct: true}, ResetText: "4d"},
		},
		Tokens: &hud.TokenStats{
			Total:       142_500 + int64(a.Step*250),
			Input:       118_000,
			Output:      24_500 + int64(a.Step*250),
			SpeedTokSec: 55 + wave*35,
			CacheHot:    true,
			CacheRatio:  &hud.MetricRatio{UsedPct: 88, HasPct: true},
		},
		Cost: &hud.CostInfo{
			SessionUSD: 0.48 + wave*0.40,
			HasSession: true,
			TodayUSD:   3.20 + wave*0.40,
			HasToday:   true,
			WeekUSD:    14.80 + wave*0.40,
			HasWeek:    true,
		},
		DurationSec: 840 + int64(a.Step),
		Tools: []hud.ToolChip{
			{Name: "Bash", Target: "go test ./...", Running: true, DurationMs: 1200},
			{Name: "Read", Target: "studio.go", Running: false, Count: 4},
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
		MCP: &hud.MCPInfo{ServerCount: 3},
		Env: &hud.EnvInfo{SandboxKnown: true, SandboxOn: true, RuleFiles: 2, HookCount: 1},
		Memory: &hud.MetricRatio{
			Used:     int64(memPct * 160),
			Limit:    16_000,
			HasLimit: true,
			UsedPct:  memPct,
			HasPct:   true,
			Unit:     "MB",
		},
		Session: &hud.SessionMeta{
			Title:       "TUI Config Studio",
			HostVersion: hostVersion,
		},
	}
}
