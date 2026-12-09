package copilot

import (
	"math"
	"path"
	"strings"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/hostjson"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// Normalizer adapts GitHub Copilot CLI status-line stdin JSON and width rules to CanonicalState.
type Normalizer struct{}

// NewNormalizer creates a Copilot CLI host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "copilot"
}

// DetectWidth computes the available terminal columns for Copilot CLI.
// Copilot CLI passes no width in its payload and does not export COLUMNS, so the payload is
// ignored and COLUMNS (when present in the inherited environment) or 120 is used.
// The COLUMNS value is clamped to [MinColumns, MaxColumns] because the emitter pads right-aligned
// rows out to the full budget; an unbounded COLUMNS would allocate a multi-megabyte line.
func (n *Normalizer) DetectWidth(_ []byte, env map[string]string, horizPadding int) int {
	return hostjson.WidthFromEnv(env, horizPadding)
}

// payload mirrors the JSON document GitHub Copilot CLI writes to the status-line command's stdin.
// It is a Claude-shaped superset: version, model, workspace, cost, context_window and remote are all
// optional, and no USD cost, quota buckets, or top-level git branch are reported.
type payload struct {
	CWD            string `json:"cwd"`
	SessionID      string `json:"session_id"`
	SessionName    string `json:"session_name"`
	TranscriptPath string `json:"transcript_path"`
	Version        string `json:"version"`
	Model          *struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"model"`
	Workspace struct {
		CurrentDir string `json:"current_dir"`
	} `json:"workspace"`
	Cost *struct {
		TotalAPIDurationMS   int64 `json:"total_api_duration_ms"`
		TotalLinesAdded      int64 `json:"total_lines_added"`
		TotalLinesRemoved    int64 `json:"total_lines_removed"`
		TotalDurationMS      int64 `json:"total_duration_ms"`
		TotalPremiumRequests int64 `json:"total_premium_requests"`
	} `json:"cost"`
	ContextWindow *struct {
		TotalInputTokens      int64    `json:"total_input_tokens"`
		TotalOutputTokens     int64    `json:"total_output_tokens"`
		TotalCacheReadTokens  int64    `json:"total_cache_read_tokens"`
		TotalCacheWriteTokens int64    `json:"total_cache_write_tokens"`
		TotalReasoningTokens  int64    `json:"total_reasoning_tokens"`
		TotalTokens           int64    `json:"total_tokens"`
		ContextWindowSize     int64    `json:"context_window_size"`
		LastCallInputTokens   int64    `json:"last_call_input_tokens"`
		LastCallOutputTokens  int64    `json:"last_call_output_tokens"`
		UsedPercentage        *float64 `json:"used_percentage"`
		RemainingPercentage   *float64 `json:"remaining_percentage"`
		RemainingTokens       *int64   `json:"remaining_tokens"`
		CurrentContextTokens  *int64   `json:"current_context_tokens"`
		DisplayedContextLimit *int64   `json:"displayed_context_limit"`
		CurrentContextUsedPct *float64 `json:"current_context_used_percentage"`
		CurrentUsage          *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		} `json:"current_usage"`
	} `json:"context_window"`
	Remote *struct {
		Connected bool   `json:"connected"`
		TaskName  string `json:"task_name"`
		TaskURL   string `json:"task_url"`
		TaskType  string `json:"task_type"`
	} `json:"remote"`
}

// Normalize parses Copilot CLI stdin payload into CanonicalState.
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

	// Workspace
	cwd := strings.TrimSpace(p.Workspace.CurrentDir)
	if cwd == "" {
		cwd = strings.TrimSpace(p.CWD)
	}
	if cwd == "" && env != nil {
		cwd = env["PWD"]
	}
	state.Workspace = hud.WorkspaceInfo{
		CWD:            cwd,
		ProjectName:    baseName(cwd),
		TranscriptPath: strings.TrimSpace(p.TranscriptPath),
		SessionID:      strings.TrimSpace(p.SessionID),
	}

	// Status: a connected remote session (e.g. delegated cloud task) is reported as a cycle mode tag
	// so the HUD surfaces it without inventing a working/ready state the payload does not carry.
	if p.Remote != nil && p.Remote.Connected {
		tag := strings.TrimSpace(p.Remote.TaskType)
		if tag == "" {
			tag = "REMOTE"
		}
		state.Status.CycleMode = strings.ToUpper(tag)
	}

	// Model
	if p.Model != nil {
		displayName := strings.TrimSpace(p.Model.DisplayName)
		if displayName == "" {
			displayName = strings.TrimSpace(p.Model.ID)
		}
		state.Model = hud.ModelInfo{
			ID:          strings.TrimSpace(p.Model.ID),
			DisplayName: displayName,
			Provider:    copilotProvider(p.Model.ID, displayName),
		}
	}

	// Context window: prefer the live context fields over the cumulative totals.
	if cw := p.ContextWindow; cw != nil {
		var usedPct float64
		var hasPct bool
		switch {
		case cw.CurrentContextUsedPct != nil:
			usedPct = clampPct(*cw.CurrentContextUsedPct)
			hasPct = true
		case cw.UsedPercentage != nil:
			usedPct = clampPct(*cw.UsedPercentage)
			hasPct = true
		case cw.RemainingPercentage != nil:
			usedPct = clampPct(100 - *cw.RemainingPercentage)
			hasPct = true
		}
		limit := cw.ContextWindowSize
		if limit <= 0 && cw.DisplayedContextLimit != nil {
			limit = *cw.DisplayedContextLimit
		}
		used := int64(0)
		switch {
		case cw.CurrentContextTokens != nil && *cw.CurrentContextTokens > 0:
			used = *cw.CurrentContextTokens
		case cw.RemainingTokens != nil && limit > 0:
			used = limit - *cw.RemainingTokens
			if used < 0 {
				used = 0
			}
		}
		if !hasPct && used > 0 && limit > 0 {
			usedPct = clampPct(float64(used) * 100 / float64(limit))
			hasPct = true
		}
		if used <= 0 && hasPct && limit > 0 {
			used = int64(math.Round(usedPct / 100.0 * float64(limit)))
		}
		state.Context = sanitizeContext(hud.MetricRatio{
			Used:     used,
			Limit:    limit,
			HasLimit: limit > 0,
			UsedPct:  usedPct,
			HasPct:   hasPct,
			Unit:     "tokens",
		})

		// Tokens: cumulative session totals with cache breakdown.
		in := cw.TotalInputTokens
		out := cw.TotalOutputTokens
		if cw.TotalInputTokens == 0 && cw.TotalOutputTokens == 0 && cw.CurrentUsage != nil {
			in = cw.CurrentUsage.InputTokens + cw.CurrentUsage.CacheReadInputTokens + cw.CurrentUsage.CacheCreationInputTokens
			out = cw.CurrentUsage.OutputTokens
		}
		if in > 0 || out > 0 {
			ts := &hud.TokenStats{
				Input:      in,
				Output:     out,
				Total:      in + out,
				CacheRead:  cw.TotalCacheReadTokens,
				CacheWrite: cw.TotalCacheWriteTokens,
			}
			denom := cw.TotalInputTokens + cw.TotalCacheReadTokens + cw.TotalCacheWriteTokens
			if denom > 0 && cw.TotalCacheReadTokens > 0 {
				pct := clampPct(float64(cw.TotalCacheReadTokens) * 100 / float64(denom))
				ts.CacheHot = pct >= 50
				ts.CacheRatio = &hud.MetricRatio{Used: cw.TotalCacheReadTokens, Limit: denom, UsedPct: pct, HasPct: true}
			}
			state.Tokens = ts
		}
	}

	// Cost & duration: Copilot reports no USD cost, only duration and premium request counts.
	if c := p.Cost; c != nil && c.TotalDurationMS > 0 {
		state.DurationSec = c.TotalDurationMS / 1000
	}

	// Session metadata
	title := strings.TrimSpace(p.SessionName)
	hostVersion := strings.TrimSpace(p.Version)
	if title != "" || hostVersion != "" {
		state.Session = &hud.SessionMeta{Title: title, HostVersion: hostVersion}
	}

	return state, nil
}

// copilotProvider maps a Copilot model identifier to its vendor.
func copilotProvider(modelID, displayName string) string {
	low := strings.ToLower(strings.TrimSpace(modelID + " " + displayName))
	switch {
	case strings.TrimSpace(low) == "":
		return ""
	case strings.Contains(low, "claude"):
		return "anthropic"
	case strings.Contains(low, "gpt") || strings.HasPrefix(low, "o1") || strings.HasPrefix(low, "o3") || strings.HasPrefix(low, "o4"):
		return "openai"
	case strings.Contains(low, "gemini"):
		return "google"
	case strings.Contains(low, "grok"):
		return "xai"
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
