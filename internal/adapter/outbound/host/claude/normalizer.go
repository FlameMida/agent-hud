package claude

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

// Normalizer adapts Claude Code stdin JSON and width rules to CanonicalState.
type Normalizer struct{}

// NewNormalizer creates a Claude Code host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "claude"
}

// DetectWidth computes the available terminal columns for Claude Code.
// Formula: COLUMNS - 4 - 2*horizPadding (defaults to 120 when COLUMNS is unset).
func (n *Normalizer) DetectWidth(_ []byte, env map[string]string, horizPadding int) int {
	cols := 0
	if env != nil {
		if raw, ok := env["COLUMNS"]; ok && strings.TrimSpace(raw) != "" {
			if parsed, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && parsed > 0 {
				cols = parsed
			}
		}
	}
	if cols <= 0 {
		w := defaultWidth - 2*horizPadding
		if w < 20 {
			return 20
		}
		return w
	}
	w := cols - 4 - 2*horizPadding
	if w < 20 {
		return 20
	}
	return w
}

type payload struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	CWD            string `json:"cwd"`
	Version        string `json:"version"`
	SessionTitle   string `json:"session_title"`
	Title          string `json:"title"`
	GitBranch      string `json:"git_branch"`
	PlanTier       string `json:"plan_tier"`
	Model          struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
		Name        string `json:"name"`
		Effort      string `json:"effort"`
		Thinking    string `json:"thinking"`
		FastMode    bool   `json:"fast_mode"`
	} `json:"model"`
	Workspace struct {
		CurrentDir string   `json:"current_dir"`
		ProjectDir string   `json:"project_dir"`
		AddedDirs  []string `json:"added_dirs"`
	} `json:"workspace"`
	OutputStyle struct {
		Name string `json:"name"`
	} `json:"output_style"`
	Vim struct {
		Mode string `json:"mode"`
	} `json:"vim"`
	Cost struct {
		TotalCostUSD      *float64 `json:"total_cost_usd"`
		TotalDurationMs   int64    `json:"total_duration_ms"`
		TotalLinesAdded   int      `json:"total_lines_added"`
		TotalLinesRemoved int      `json:"total_lines_removed"`
	} `json:"cost"`
	ContextWindow struct {
		TotalInputTokens    int64    `json:"total_input_tokens"`
		TotalOutputTokens   int64    `json:"total_output_tokens"`
		ContextWindowSize   int64    `json:"context_window_size"`
		UsedPercentage      *float64 `json:"used_percentage"`
		RemainingPercentage *float64 `json:"remaining_percentage"`
		CurrentUsage        *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		} `json:"current_usage"`
	} `json:"context_window"`
	RateLimits map[string]rateLimitBucket `json:"rate_limits"`
	Git        *struct {
		Branch string `json:"branch"`
	} `json:"git"`
}

type rateLimitBucket struct {
	UsedPercentage *float64 `json:"used_percentage"`
	ResetsAt       string   `json:"resets_at"`
	ResetInSec     int64    `json:"reset_in_sec"`
}

// Normalize parses Claude Code stdin payload into CanonicalState.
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
	state.Workspace = hud.WorkspaceInfo{
		CWD:            cwd,
		ProjectDir:     p.Workspace.ProjectDir,
		ProjectName:    baseName(cwd),
		ExtraDirCount:  len(p.Workspace.AddedDirs),
		TranscriptPath: p.TranscriptPath,
		SessionID:      p.SessionID,
	}

	// Status
	state.Status = hud.AgentStatus{
		OutputStyle: p.OutputStyle.Name,
		VimMode:     shortVimMode(p.Vim.Mode),
	}

	// Model
	displayName := p.Model.DisplayName
	if displayName == "" {
		displayName = p.Model.Name
	}
	if displayName == "" {
		displayName = p.Model.ID
	}
	state.Model = hud.ModelInfo{
		ID:          p.Model.ID,
		DisplayName: displayName,
		Provider:    "anthropic",
		Effort:      p.Model.Effort,
		Thinking:    p.Model.Thinking,
		FastMode:    p.Model.FastMode,
	}

	// Context window
	cw := p.ContextWindow
	var usedTokens int64
	if cw.CurrentUsage != nil {
		usedTokens = cw.CurrentUsage.InputTokens +
			cw.CurrentUsage.CacheCreationInputTokens +
			cw.CurrentUsage.CacheReadInputTokens
	}
	var usedPct float64
	var hasPct bool
	if cw.UsedPercentage != nil {
		usedPct = clampPct(*cw.UsedPercentage)
		hasPct = true
	} else if cw.RemainingPercentage != nil {
		usedPct = clampPct(100 - *cw.RemainingPercentage)
		hasPct = true
	} else if cw.ContextWindowSize > 0 && usedTokens > 0 {
		usedPct = clampPct(float64(usedTokens) * 100 / float64(cw.ContextWindowSize))
		hasPct = true
	}
	if usedTokens == 0 && hasPct && cw.ContextWindowSize > 0 {
		usedTokens = int64(math.Round(usedPct / 100.0 * float64(cw.ContextWindowSize)))
	}
	state.Context = hud.MetricRatio{
		Used:     usedTokens,
		Limit:    cw.ContextWindowSize,
		HasLimit: cw.ContextWindowSize > 0,
		UsedPct:  usedPct,
		HasPct:   hasPct,
		Unit:     "tokens",
	}

	// Tokens & Cache
	if cw.TotalInputTokens > 0 || cw.TotalOutputTokens > 0 || cw.CurrentUsage != nil {
		ts := &hud.TokenStats{
			Input:  cw.TotalInputTokens,
			Output: cw.TotalOutputTokens,
			Total:  cw.TotalInputTokens + cw.TotalOutputTokens,
		}
		if cw.CurrentUsage != nil {
			ts.CacheRead = cw.CurrentUsage.CacheReadInputTokens
			ts.CacheWrite = cw.CurrentUsage.CacheCreationInputTokens
			denom := cw.CurrentUsage.InputTokens + cw.CurrentUsage.CacheReadInputTokens + cw.CurrentUsage.CacheCreationInputTokens
			if denom > 0 && cw.CurrentUsage.CacheReadInputTokens > 0 {
				pct := clampPct(float64(cw.CurrentUsage.CacheReadInputTokens) * 100 / float64(denom))
				ts.CacheHot = true
				ts.CacheRatio = &hud.MetricRatio{
					Used:     cw.CurrentUsage.CacheReadInputTokens,
					Limit:    denom,
					HasLimit: false, // cache hit rate renders as percentage
					UsedPct:  pct,
					HasPct:   true,
				}
			}
		}
		state.Tokens = ts
	}

	// Quotas (rate_limits)
	if len(p.RateLimits) > 0 {
		keys := make([]string, 0, len(p.RateLimits))
		for k := range p.RateLimits {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return quotaOrder(keys[i]) < quotaOrder(keys[j])
		})
		for _, k := range keys {
			b := p.RateLimits[k]
			if b.UsedPercentage == nil {
				continue
			}
			pct := clampPct(*b.UsedPercentage)
			resetSec := b.ResetInSec
			if resetSec <= 0 && b.ResetsAt != "" {
				if ts, err := time.Parse(time.RFC3339, b.ResetsAt); err == nil {
					if d := time.Until(ts); d > 0 {
						resetSec = int64(d.Seconds())
					}
				}
			}
			state.Quotas = append(state.Quotas, hud.QuotaBucket{
				ID:    normalizeQuotaID(k),
				Label: normalizeQuotaID(k),
				Ratio: hud.MetricRatio{
					UsedPct: pct,
					HasPct:  true,
				},
				ResetInSec: resetSec,
			})
		}
	}

	// Cost & Duration
	if p.Cost.TotalCostUSD != nil {
		state.Cost = &hud.CostInfo{
			SessionUSD: *p.Cost.TotalCostUSD,
			HasSession: true,
		}
	}
	if p.Cost.TotalDurationMs > 0 {
		state.DurationSec = p.Cost.TotalDurationMs / 1000
	}

	// Optional inline git branch (overridden later by GitCollector when active)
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
	if title != "" || p.Version != "" || p.PlanTier != "" {
		state.Session = &hud.SessionMeta{
			Title:       title,
			HostVersion: p.Version,
			PlanTier:    p.PlanTier,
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
	low := strings.ToLower(k)
	switch {
	case low == "five_hour" || strings.Contains(low, "5h"):
		return "5h"
	case low == "seven_day" || strings.Contains(low, "7d"):
		return "7d"
	default:
		return k
	}
}

func quotaOrder(k string) string {
	id := normalizeQuotaID(k)
	switch id {
	case "5h":
		return "0_" + k
	case "7d":
		return "1_" + k
	default:
		return "2_" + k
	}
}
