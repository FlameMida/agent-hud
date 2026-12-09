package grok

import (
	"math"
	"path"
	"strings"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/hostjson"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// Normalizer adapts Grok Build (formerly Cursor CLI) status-line stdin JSON and width rules to CanonicalState.
type Normalizer struct{}

// NewNormalizer creates a Grok Build host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "grok"
}

// RequiresNonEmptyOutput reports that Grok Build removes the status row when the command prints
// nothing, so an empty render would make the whole HUD disappear until the next refresh.
func (n *Normalizer) RequiresNonEmptyOutput() bool {
	return true
}

// DetectWidth computes the available terminal columns for Grok Build.
// Grok Build exports COLUMNS/LINES already reduced by its pane padding and the status-line `padding`
// setting, so the COLUMNS value minus agent-hud's horizontal padding is authoritative.
// The COLUMNS value is clamped to [MinColumns, MaxColumns] because the emitter pads right-aligned
// rows out to the full budget; an unbounded COLUMNS would allocate a multi-megabyte line.
func (n *Normalizer) DetectWidth(_ []byte, env map[string]string, horizPadding int) int {
	return hostjson.WidthFromEnv(env, horizPadding)
}

// payload mirrors the JSON document Grok Build writes to the status-line command's stdin.
// Integer percentages are omitted when the context window size is unknown, and model/cost are
// omitted until known/priced.
type payload struct {
	CWD            string `json:"cwd"`
	SessionID      string `json:"session_id"`
	SessionName    string `json:"session_name"`
	PromptID       string `json:"prompt_id"`
	TranscriptPath string `json:"transcript_path"`
	Version        string `json:"version"`
	SchemaVersion  int    `json:"schema_version"`
	Trigger        string `json:"trigger"`
	Model          *struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"model"`
	Workspace struct {
		CurrentDir  string `json:"current_dir"`
		RepoRoot    string `json:"repo_root"`
		Branch      string `json:"branch"`
		GitWorktree string `json:"git_worktree"`
	} `json:"workspace"`
	ContextWindow *struct {
		ContextWindowSize   int64 `json:"context_window_size"`
		ContextTokens       int64 `json:"context_tokens"`
		SessionInputTokens  int64 `json:"session_input_tokens"`
		SessionOutputTokens int64 `json:"session_output_tokens"`
		// Grok documents integer percentages; hostjson.Unmarshal also tolerates a float here.
		UsedPercentage       *float64 `json:"used_percentage"`
		RemainingPercentage  *float64 `json:"remaining_percentage"`
		AutoCompactThreshold int      `json:"auto_compact_threshold_percent"`
		SessionUsage         *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		} `json:"session_usage"`
	} `json:"context_window"`
	Cost *struct {
		TotalDurationMS    int64    `json:"total_duration_ms"`
		TotalCostUSD       *float64 `json:"total_cost_usd"`
		TotalAPIDurationMS int64    `json:"total_api_duration_ms"`
	} `json:"cost"`
	Effort *struct {
		Level string `json:"level"`
	} `json:"effort"`
	Turn *struct {
		StartedAtMS int64 `json:"started_at_ms"`
	} `json:"turn"`
	Worktree *struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		Branch string `json:"branch"`
	} `json:"worktree"`
}

// Normalize parses Grok Build stdin payload into CanonicalState.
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
	if err := hostjson.Unmarshal(rawStdin, &p); err != nil {
		return state, err
	}

	// Workspace: repo_root is the true project root (unlike Cursor legacy's transcript-dir project_dir).
	cwd := strings.TrimSpace(p.Workspace.CurrentDir)
	if cwd == "" {
		cwd = strings.TrimSpace(p.CWD)
	}
	if cwd == "" && env != nil {
		cwd = env["PWD"]
	}
	repoRoot := strings.TrimSpace(p.Workspace.RepoRoot)
	state.Workspace = hud.WorkspaceInfo{
		CWD:            cwd,
		ProjectDir:     repoRoot,
		ProjectName:    baseName(cwd),
		TranscriptPath: strings.TrimSpace(p.TranscriptPath),
		SessionID:      strings.TrimSpace(p.SessionID),
	}
	if repoRoot != "" {
		state.Workspace.ProjectName = baseName(repoRoot)
	}

	// Status: prompt_id is only present during an active turn, so its presence marks the agent as
	// working regardless of why the command was invoked (a state change or a periodic
	// refresh_interval replay). Dropping the badge on refresh would make it flicker off for most
	// of the turn.
	if strings.TrimSpace(p.PromptID) != "" {
		state.Status.State = "working"
	}

	// Git: worktree.branch is authoritative when present; workspace.branch is absent on detached HEAD.
	isWorktree := p.Worktree != nil && strings.TrimSpace(p.Worktree.Path) != ""
	branch := strings.TrimSpace(p.Workspace.Branch)
	if isWorktree {
		// The worktree entry is authoritative only when it actually names a branch; an empty
		// value (e.g. detached HEAD) must not hide a valid workspace.branch.
		if wb := strings.TrimSpace(p.Worktree.Branch); wb != "" {
			branch = wb
		}
	}
	if branch != "" || isWorktree {
		state.Git = &hud.GitInfo{Branch: branch, IsWorktree: isWorktree}
	}

	// Model (omitted when unknown)
	if p.Model != nil {
		effort := ""
		if p.Effort != nil {
			effort = strings.TrimSpace(p.Effort.Level)
		}
		state.Model = hud.ModelInfo{
			ID:          strings.TrimSpace(p.Model.ID),
			DisplayName: strings.TrimSpace(p.Model.DisplayName),
			Provider:    grokProvider(p.Model.ID),
			Effort:      effort,
		}
		if state.Model.DisplayName == "" {
			state.Model.DisplayName = state.Model.ID
		}
	}

	// Context window
	if cw := p.ContextWindow; cw != nil {
		var usedPct float64
		var hasPct bool
		if cw.UsedPercentage != nil {
			usedPct = clampPct(*cw.UsedPercentage)
			hasPct = true
		} else if cw.RemainingPercentage != nil {
			usedPct = clampPct(100 - *cw.RemainingPercentage)
			hasPct = true
		} else if cw.ContextWindowSize > 0 && cw.ContextTokens > 0 {
			usedPct = clampPct(float64(cw.ContextTokens) * 100 / float64(cw.ContextWindowSize))
			hasPct = true
		}
		used := cw.ContextTokens
		if used <= 0 && hasPct && cw.ContextWindowSize > 0 {
			used = int64(math.Round(usedPct / 100.0 * float64(cw.ContextWindowSize)))
		}
		state.Context = sanitizeContext(hud.MetricRatio{
			Used:     used,
			Limit:    cw.ContextWindowSize,
			HasLimit: cw.ContextWindowSize > 0,
			UsedPct:  usedPct,
			HasPct:   hasPct,
			Unit:     "tokens",
		})

		// Session-cumulative tokens and cache ratio
		if su := cw.SessionUsage; su != nil {
			in := su.InputTokens + su.CacheReadInputTokens + su.CacheCreationInputTokens
			out := su.OutputTokens
			if in > 0 || out > 0 {
				ts := &hud.TokenStats{Input: in, Output: out, Total: in + out, CacheRead: su.CacheReadInputTokens, CacheWrite: su.CacheCreationInputTokens}
				denom := su.InputTokens + su.CacheReadInputTokens + su.CacheCreationInputTokens
				if denom > 0 && su.CacheReadInputTokens > 0 {
					pct := clampPct(float64(su.CacheReadInputTokens) * 100 / float64(denom))
					ts.CacheHot = pct >= 50
					ts.CacheRatio = &hud.MetricRatio{Used: su.CacheReadInputTokens, Limit: denom, UsedPct: pct, HasPct: true}
				}
				state.Tokens = ts
			}
		}
	}

	// Cost & duration (cost is absent until the session has been priced)
	if c := p.Cost; c != nil {
		if c.TotalCostUSD != nil && !math.IsNaN(*c.TotalCostUSD) && !math.IsInf(*c.TotalCostUSD, 0) && *c.TotalCostUSD >= 0 {
			state.Cost = &hud.CostInfo{SessionUSD: *c.TotalCostUSD, HasSession: true}
		}
		if c.TotalDurationMS > 0 {
			state.DurationSec = c.TotalDurationMS / 1000
		}
	}

	// Session metadata
	title := strings.TrimSpace(p.SessionName)
	hostVersion := strings.TrimSpace(p.Version)
	if title != "" || hostVersion != "" {
		state.Session = &hud.SessionMeta{Title: title, HostVersion: hostVersion}
	}

	return state, nil
}

// grokProvider maps a Grok Build model identifier to its vendor.
func grokProvider(modelID string) string {
	low := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case low == "":
		return ""
	case strings.Contains(low, "grok"):
		return "xai"
	case strings.Contains(low, "claude"):
		return "anthropic"
	case strings.Contains(low, "gpt") || strings.HasPrefix(low, "o1") || strings.HasPrefix(low, "o3") || strings.HasPrefix(low, "o4"):
		return "openai"
	case strings.Contains(low, "gemini"):
		return "google"
	default:
		return ""
	}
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

// baseName extracts the final path segment, tolerating Windows-style backslash paths on every platform.
func baseName(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	// Normalize backslashes even in mixed-separator paths (e.g. C:\\Users\\dev\\proj/mix\\x)
	// so the final segment is still isolated on every platform.
	p = strings.ReplaceAll(p, "\\", "/")
	b := path.Base(p)
	if b == "." || b == "/" {
		return ""
	}
	return b
}

// sanitizeContext keeps a host-reported context ratio internally consistent so downstream
// segments never render an impossible fraction: negative limits/usage are dropped, and usage is
// capped at the window size. The percentage stays authoritative when the host supplied one.
func sanitizeContext(r hud.MetricRatio) hud.MetricRatio {
	if r.Limit < 0 {
		r.Limit = 0
		r.HasLimit = false
	}
	if r.Used < 0 {
		r.Used = 0
	}
	if r.HasLimit && r.Used > r.Limit {
		r.Used = r.Limit
	}
	if r.UsedPct < 0 || math.IsNaN(r.UsedPct) || math.IsInf(r.UsedPct, 0) {
		r.UsedPct = 0
	}
	return r
}
