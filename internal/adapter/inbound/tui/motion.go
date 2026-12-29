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
		{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: quotaPct, HasPct: true}, ResetText: "1h42m"},
		{ID: "7d", Label: "7d", Ratio: hud.MetricRatio{UsedPct: 31 + wave*20, HasPct: true}, ResetText: "4d"},
	}
	if hostID == "agy" {
		quotas = []hud.QuotaBucket{
			{ID: "gemini-5h", Label: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: quotaPct, HasPct: true}, ResetText: "1h47m"},
			{ID: "gemini-weekly", Label: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 55 + wave*35, HasPct: true}, ResetText: "4d"},
			{ID: "3p-5h", Label: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 12 + wave*25, HasPct: true}, ResetText: "3h15m"},
			{ID: "3p-weekly", Label: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 24 + wave*30, HasPct: true}, ResetText: "5d"},
		}
	} else if hostID == "codex" {
		quotas[1].ResetText = "2d4h"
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

	nowAnchor := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC).UnixMilli()
	curTokSec := 55 + wave*35
	avgTokSec := 62.0
	mcpInfo := &hud.MCPInfo{
		ServerCount:       2,
		UsedServers:       []string{"context7", "blender"},
		ConfiguredServers: []string{"context7", "blender"},
	}
	tools := []hud.ToolChip{
		{ID: "motion-bash", Name: "Bash", Target: "go test ./...", Running: true, DurationMs: 1200, StartedAtUnixMs: nowAnchor - 1200, Category: "tool"},
	}
	switch hostID {
	case "agy":
		avgTokSec = 78
		mcpInfo.UsedServers = []string{"codegraph", "blender"}
		mcpInfo.ConfiguredServers = []string{"blender", "context7"}
		tools = []hud.ToolChip{
			{ID: "motion-read", Name: "read_file", Target: "builder.go", Running: true, DurationMs: 400, StartedAtUnixMs: nowAnchor - 400, Category: "tool"},
		}
	case "pi":
		avgTokSec = 62
		mcpInfo.UsedServers = []string{"codegraph"}
		mcpInfo.ConfiguredServers = []string{"codegraph", "context7"}
		tools = []hud.ToolChip{
			{ID: "motion-edit", Name: "edit", Target: "presets.go", Running: true, DurationMs: 600, StartedAtUnixMs: nowAnchor - 600, Category: "tool"},
			{ID: "motion-mcp", Name: "mcp:codegraph", Running: true, StartedAtUnixMs: nowAnchor - 300, IsMCP: true, Category: "mcp"},
		}
	case "codex":
		avgTokSec = 71
		mcpInfo.ServerCount = 1
		mcpInfo.UsedServers = []string{"blender"}
		mcpInfo.ConfiguredServers = []string{"blender"}
		// Retain real Codex tool + MCP capability example in live motion mode.
		tools = []hud.ToolChip{
			{ID: "motion-codex-exec", Name: "exec_command", Target: "go test ./...", Running: true, DurationMs: 800, StartedAtUnixMs: nowAnchor - 800, Category: "tool"},
		}
	}

	usedTok := int64(ctxPct * 10_000)
	var agyDBSample *hud.AgyDBTelemetry
	if hostID == "agy" {
		agyDBSample = &hud.AgyDBTelemetry{
			Available:       true,
			UsableGenCount:  1,
			CtxUsed:         usedTok,
			CtxMax:          1_000_000,
			LastModelName:   modelID,
			LastModelFamily: hud.CanonicalModelFamily(modelID),
		}
	}

	return &hud.CanonicalState{
		HostID:      hostID,
		WidthBudget: width,
		NowUnixMs:   nowAnchor,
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
			Used:           usedTok,
			Limit:          1_000_000,
			HasLimit:       true,
			UsedPct:        ctxPct,
			HasPct:         true,
			LimitSource:    "host",
			HasHostUsed:    true,
			HostUsedPct:    ctxPct,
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
			Total:       142_500 + int64(a.Step*250),
			Input:       118_000,
			Output:      24_500 + int64(a.Step*250),
			SpeedTokSec: curTokSec,
			CacheHot:    true,
			CacheRatio:  &hud.MetricRatio{UsedPct: 88, HasPct: true},
		},
		Speed: &hud.SpeedInfo{
			CurrentTokSec:     curTokSec,
			CurrentProvenance: hud.SpeedProvenanceMeasured,
			SessionAvgTokSec:  avgTokSec,
			SampleCount:       4,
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
		Tools:       tools,
		Activity:    &hud.ActivitySummary{ToolsCompleted: 4},
		Agents: &hud.AgentCounts{
			Running: 2,
			Total:   3,
		},
		Tasks: &hud.TaskCounts{
			Done:  3,
			Total: 5,
		},
		MCP: mcpInfo,
		Env: envInfo,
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
