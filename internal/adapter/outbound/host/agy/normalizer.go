package agy

import (
	"encoding/json"
	"math"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

const defaultWidth = 120

// Normalizer adapts Antigravity CLI (agy) stdin JSON and width rules to CanonicalState.
type Normalizer struct{}

// NewNormalizer creates an Antigravity CLI host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "agy"
}

type widthProbe struct {
	TerminalWidth int `json:"terminal_width"`
}

// DetectWidth prefers terminal_width from Agy stdin JSON, falling back to COLUMNS or 120.
func (n *Normalizer) DetectWidth(rawStdin []byte, env map[string]string, horizPadding int) int {
	if len(rawStdin) > 0 {
		var probe widthProbe
		if err := json.Unmarshal(rawStdin, &probe); err == nil && probe.TerminalWidth > 0 {
			w := probe.TerminalWidth - 2*horizPadding
			if w < 20 {
				return 20
			}
			return w
		}
	}
	if env != nil {
		if raw, ok := env["COLUMNS"]; ok && strings.TrimSpace(raw) != "" {
			if cols, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && cols > 0 {
				w := cols - 2*horizPadding
				if w < 20 {
					return 20
				}
				return w
			}
		}
	}
	w := defaultWidth - 2*horizPadding
	if w < 20 {
		return 20
	}
	return w
}

type payload struct {
	SessionID      string `json:"session_id"`
	ConversationID string `json:"conversation_id"`
	TranscriptPath string `json:"transcript_path"`
	CWD            string `json:"cwd"`
	TerminalWidth  int    `json:"terminal_width"`
	Status         string `json:"status"`
	AgentState     string `json:"agent_state"`
	CycleMode      string `json:"cycle_mode"`
	VimMode        string `json:"vim_mode"`
	SandboxEnabled *bool  `json:"sandbox_enabled"`
	Version        string `json:"version"`
	SessionTitle   string `json:"session_title"`
	Title          string `json:"title"`
	GitBranch      string `json:"git_branch"`
	DurationSec    int64  `json:"duration_sec"`
	AgentStatus    *struct {
		State                string `json:"state"`
		PendingConfirmations int    `json:"pending_confirmations"`
	} `json:"agent_status"`
	Model struct {
		ID            string `json:"id"`
		DisplayName   string `json:"display_name"`
		Name          string `json:"name"`
		Effort        string `json:"effort"`
		ThinkingLevel string `json:"thinking_level"`
		FastMode      bool   `json:"fast_mode"`
		RouteTag      string `json:"route_tag"`
	} `json:"model"`
	Workspace struct {
		CurrentDir string   `json:"current_dir"`
		ProjectDir string   `json:"project_dir"`
		Name       string   `json:"name"`
		AddedDirs  []string `json:"added_dirs"`
	} `json:"workspace"`
	Context *struct {
		UsedTokens     int64    `json:"used_tokens"`
		MaxTokens      int64    `json:"max_tokens"`
		UsedPercentage *float64 `json:"used_percentage"`
	} `json:"context"`
	ContextWindow *struct {
		ContextWindowSize int64    `json:"context_window_size"`
		UsedTokens        int64    `json:"used_tokens"`
		UsedPercentage    *float64 `json:"used_percentage"`
	} `json:"context_window"`
	Quota map[string]agyQuotaBucket `json:"quota"`
	Cost  *struct {
		TotalCostUSD    *float64 `json:"total_cost_usd"`
		TotalDurationMs int64    `json:"total_duration_ms"`
	} `json:"cost"`
	Agents *struct {
		Running int      `json:"running"`
		Total   int      `json:"total"`
		Roles   []string `json:"roles"`
	} `json:"agents"`
	Tasks *struct {
		Done          int `json:"done"`
		Total         int `json:"total"`
		Background    int `json:"background"`
		ArtifactCount int `json:"artifact_count"`
	} `json:"tasks"`
	Git *struct {
		Branch string `json:"branch"`
	} `json:"git"`
}

type agyQuotaBucket struct {
	RemainingFraction *float64 `json:"remaining_fraction"`
	UsedPercentage    *float64 `json:"used_percentage"`
	ResetTime         string   `json:"reset_time"`
	ResetInSec        int64    `json:"reset_in_sec"`
	ResetInSeconds    int64    `json:"reset_in_seconds"`
	LeftText          string   `json:"left_text"`
}

// Normalize parses Agy CLI stdin payload into CanonicalState, inverting remaining_fraction into used percentage.
func (n *Normalizer) Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	state := hud.CanonicalState{
		HostID:      n.ID(),
		WidthBudget: n.DetectWidth(rawStdin, env, 0),
	}
	if env != nil && env["PWD"] != "" {
		state.Workspace.CWD = env["PWD"]
		state.Workspace.ProjectName = baseName(env["PWD"])
	}
	if len(strings.TrimSpace(string(rawStdin))) == 0 {
		return state, nil
	}

	var p payload
	if err := json.Unmarshal(rawStdin, &p); err != nil {
		return state, err
	}

	// Workspace
	cwd := p.Workspace.CurrentDir
	if cwd == "" {
		cwd = p.CWD
	}
	if cwd == "" && env != nil {
		cwd = env["PWD"]
	}
	projName := p.Workspace.Name
	if projName == "" {
		projName = baseName(cwd)
	}
	sessionID := p.SessionID
	if sessionID == "" {
		sessionID = p.ConversationID
	}
	state.Workspace = hud.WorkspaceInfo{
		CWD:            cwd,
		ProjectDir:     p.Workspace.ProjectDir,
		ProjectName:    projName,
		ExtraDirCount:  len(p.Workspace.AddedDirs),
		TranscriptPath: p.TranscriptPath,
		SessionID:      sessionID,
	}

	// Status
	agentState := strings.ToLower(strings.TrimSpace(p.Status))
	if agentState == "" {
		agentState = strings.ToLower(strings.TrimSpace(p.AgentState))
	}
	pending := 0
	if p.AgentStatus != nil {
		if p.AgentStatus.State != "" {
			agentState = strings.ToLower(strings.TrimSpace(p.AgentStatus.State))
		}
		pending = p.AgentStatus.PendingConfirmations
	}
	state.Status = hud.AgentStatus{
		State:        agentState,
		PendingCount: pending,
		CycleMode:    p.CycleMode,
		VimMode:      shortVimMode(p.VimMode),
	}

	// Model
	displayName := p.Model.DisplayName
	if displayName == "" {
		displayName = p.Model.Name
	}
	if displayName == "" {
		displayName = p.Model.ID
	}
	effort := p.Model.Effort
	if effort == "" {
		effort = p.Model.ThinkingLevel
	}
	state.Model = hud.ModelInfo{
		ID:          p.Model.ID,
		DisplayName: displayName,
		Effort:      effort,
		Thinking:    p.Model.ThinkingLevel,
		FastMode:    p.Model.FastMode,
		RouteTag:    p.Model.RouteTag,
	}

	// Context
	var used, limit int64
	var usedPct float64
	var hasPct bool
	if p.Context != nil {
		used = p.Context.UsedTokens
		limit = p.Context.MaxTokens
		if p.Context.UsedPercentage != nil {
			usedPct = clampPct(*p.Context.UsedPercentage)
			hasPct = true
		}
	} else if p.ContextWindow != nil {
		used = p.ContextWindow.UsedTokens
		limit = p.ContextWindow.ContextWindowSize
		if p.ContextWindow.UsedPercentage != nil {
			usedPct = clampPct(*p.ContextWindow.UsedPercentage)
			hasPct = true
		}
	}
	if !hasPct && limit > 0 && used > 0 {
		usedPct = clampPct(float64(used) * 100 / float64(limit))
		hasPct = true
	}
	if used == 0 && hasPct && limit > 0 {
		used = int64(math.Round(usedPct / 100.0 * float64(limit)))
	}
	state.Context = hud.MetricRatio{
		Used:     used,
		Limit:    limit,
		HasLimit: limit > 0,
		UsedPct:  usedPct,
		HasPct:   hasPct,
		Unit:     "tokens",
	}

	// Quotas: Agy provides remaining_fraction (0..1); invert to used_percentage = 100*(1 - remaining_fraction).
	if len(p.Quota) > 0 {
		keys := make([]string, 0, len(p.Quota))
		for k := range p.Quota {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return quotaOrder(keys[i]) < quotaOrder(keys[j])
		})
		for _, k := range keys {
			b := p.Quota[k]
			var pct float64
			var hasPct bool
			if b.RemainingFraction != nil {
				pct = clampPct((1.0 - *b.RemainingFraction) * 100.0)
				hasPct = true
			} else if b.UsedPercentage != nil {
				pct = clampPct(*b.UsedPercentage)
				hasPct = true
			}
			if !hasPct && strings.TrimSpace(b.LeftText) == "" {
				continue
			}
			resetSec := b.ResetInSeconds
			if resetSec <= 0 {
				resetSec = b.ResetInSec
			}
			if resetSec <= 0 && b.ResetTime != "" {
				if ts, err := time.Parse(time.RFC3339, b.ResetTime); err == nil {
					if d := time.Until(ts); d > 0 {
						resetSec = int64(d.Seconds())
					}
				}
			}
			id := normalizeQuotaID(k)
			state.Quotas = append(state.Quotas, hud.QuotaBucket{
				ID:    id,
				Label: id,
				Ratio: hud.MetricRatio{
					UsedPct:  pct,
					HasPct:   hasPct,
					LeftText: b.LeftText,
				},
				ResetInSec: resetSec,
			})
		}
	}

	// Cost & Duration
	if p.Cost != nil {
		if p.Cost.TotalCostUSD != nil {
			state.Cost = &hud.CostInfo{
				SessionUSD: *p.Cost.TotalCostUSD,
				HasSession: true,
			}
		}
		if p.Cost.TotalDurationMs > 0 {
			state.DurationSec = p.Cost.TotalDurationMs / 1000
		}
	}
	if state.DurationSec == 0 && p.DurationSec > 0 {
		state.DurationSec = p.DurationSec
	}

	// Agents, Tasks, Env
	if p.Agents != nil {
		state.Agents = &hud.AgentCounts{
			Running: p.Agents.Running,
			Total:   p.Agents.Total,
			Roles:   append([]string(nil), p.Agents.Roles...),
		}
	}
	if p.Tasks != nil {
		state.Tasks = &hud.TaskCounts{
			Done:          p.Tasks.Done,
			Total:         p.Tasks.Total,
			Background:    p.Tasks.Background,
			ArtifactCount: p.Tasks.ArtifactCount,
		}
	}
	if p.SandboxEnabled != nil {
		state.Env = &hud.EnvInfo{
			SandboxKnown: true,
			SandboxOn:    *p.SandboxEnabled,
		}
	}

	// Optional inline git branch
	branch := p.GitBranch
	if branch == "" && p.Git != nil {
		branch = p.Git.Branch
	}
	if branch != "" {
		state.Git = &hud.GitInfo{Branch: branch}
	}

	// Session metadata
	title := p.SessionTitle
	if title == "" {
		title = p.Title
	}
	if title != "" || p.Version != "" {
		state.Session = &hud.SessionMeta{
			Title:       title,
			HostVersion: p.Version,
		}
	}

	return state, nil
}

func clampPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v*10) / 10
}

func baseName(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	b := filepath.Base(p)
	if b == "." || b == "/" || b == `\` {
		return path.Base(strings.ReplaceAll(p, `\`, `/`))
	}
	return b
}

func shortVimMode(m string) string {
	switch strings.ToUpper(strings.TrimSpace(m)) {
	case "NORMAL", "N":
		return "N"
	case "INSERT", "I":
		return "I"
	case "VISUAL", "V":
		return "V"
	default:
		return strings.TrimSpace(m)
	}
}

func normalizeQuotaID(k string) string {
	low := strings.ToLower(strings.TrimSpace(k))
	norm := strings.ReplaceAll(low, "_", "-")
	switch {
	case strings.Contains(norm, "gemini") && strings.Contains(norm, "5h"):
		return "gemini-5h"
	case strings.Contains(norm, "gemini") && (strings.Contains(norm, "weekly") || strings.Contains(norm, "7d")):
		return "gemini-weekly"
	case strings.Contains(norm, "3p") && strings.Contains(norm, "5h"):
		return "3p-5h"
	case strings.Contains(norm, "3p") && (strings.Contains(norm, "weekly") || strings.Contains(norm, "7d")):
		return "3p-weekly"
	case low == "five_hour" || low == "5h":
		return "5h"
	case low == "seven_day" || low == "7d" || low == "weekly":
		return "7d"
	default:
		return k
	}
}

func quotaOrder(k string) string {
	id := normalizeQuotaID(k)
	switch id {
	case "gemini-5h":
		return "0_0_" + k
	case "gemini-weekly":
		return "0_1_" + k
	case "3p-5h":
		return "1_0_" + k
	case "3p-weekly":
		return "1_1_" + k
	case "5h":
		return "2_0_" + k
	case "7d":
		return "2_1_" + k
	default:
		return "3_" + k
	}
}
