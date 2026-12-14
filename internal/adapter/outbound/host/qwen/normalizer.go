package qwen

import (
	"encoding/json"
	"math"
	"path"
	"strings"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/hostjson"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// Normalizer adapts Qwen Code status-line stdin JSON and width rules to CanonicalState.
type Normalizer struct{}

// NewNormalizer creates a Qwen Code host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "qwen"
}

// DetectWidth computes the available terminal columns for Qwen Code.
// Qwen Code injects neither a width field nor COLUMNS; the TUI truncates over-long command output itself,
// so COLUMNS (when exported by the user's shell) minus horizontal padding is the best estimate.
// The COLUMNS value is clamped to [MinColumns, MaxColumns] because the emitter pads right-aligned
// rows out to the full budget; an unbounded COLUMNS would allocate a multi-megabyte line.
func (n *Normalizer) DetectWidth(_ []byte, env map[string]string, horizPadding int) int {
	return hostjson.WidthFromEnv(env, horizPadding)
}

// payload is the union of the classic Qwen Code (0.x) snake_case document and the next-generation
// (@qwen-code/cli 1.0) Claude-shaped document so one normalizer covers both harness generations.
type payload struct {
	// Classic 0.x schema
	SessionID string `json:"session_id"`
	Version   string `json:"version"`
	Model     struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"model"`
	ContextWindow *struct {
		ContextWindowSize   int64    `json:"context_window_size"`
		UsedPercentage      *float64 `json:"used_percentage"`
		RemainingPercentage *float64 `json:"remaining_percentage"`
		// current_usage is a number in classic Qwen (the LAST prompt token count) but an object in
		// Claude-shaped payloads; accept both so neither shape fails the whole decode.
		CurrentUsageRaw   json.RawMessage `json:"current_usage"`
		TotalInputTokens  int64           `json:"total_input_tokens"`
		TotalOutputTokens int64           `json:"total_output_tokens"`
	} `json:"context_window"`
	Workspace struct {
		CurrentDir string `json:"current_dir"`
	} `json:"workspace"`
	Git *struct {
		Branch string `json:"branch"`
	} `json:"git"`
	Vim *struct {
		Mode string `json:"mode"`
	} `json:"vim"`
	Metrics *struct {
		Models map[string]struct {
			API struct {
				TotalRequests  int64 `json:"total_requests"`
				TotalErrors    int64 `json:"total_errors"`
				TotalLatencyMS int64 `json:"total_latency_ms"`
			} `json:"api"`
			Tokens struct {
				Prompt     int64 `json:"prompt"`
				Completion int64 `json:"completion"`
				Total      int64 `json:"total"`
				Cached     int64 `json:"cached"`
				Thoughts   int64 `json:"thoughts"`
			} `json:"tokens"`
		} `json:"models"`
		Files *struct {
			TotalLinesAdded   int64 `json:"total_lines_added"`
			TotalLinesRemoved int64 `json:"total_lines_removed"`
		} `json:"files"`
	} `json:"metrics"`

	// Next-gen (@qwen-code/cli 1.0) Claude-shaped fallback keys
	CWD            string `json:"cwd"`
	TranscriptPath string `json:"transcript_path"`
	PermissionMode string `json:"permission_mode"`
	OutputStyle    struct {
		Name string `json:"name"`
	} `json:"output_style"`
	Cost struct {
		TotalCostUSD    *float64 `json:"total_cost_usd"`
		TotalDurationMS int64    `json:"total_duration_ms"`
	} `json:"cost"`
}

// Normalize parses Qwen Code stdin payload into CanonicalState.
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

	// Workspace: prefer classic workspace.current_dir, then next-gen cwd, then $PWD.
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

	// Status
	state.Status.OutputStyle = strings.TrimSpace(p.OutputStyle.Name)
	state.Status.VimMode = shortVimMode(p.Vim)
	switch strings.ToLower(strings.TrimSpace(p.PermissionMode)) {
	case "yolo", "auto":
		state.Status.CycleMode = "AUTO"
	case "plan":
		state.Status.CycleMode = "PLAN"
	case "default", "manual":
		state.Status.CycleMode = ""
	}

	// Model: classic reports only model.display_name; next-gen adds model.id.
	displayName := strings.TrimSpace(p.Model.DisplayName)
	modelID := strings.TrimSpace(p.Model.ID)
	if displayName == "" {
		displayName = modelID
	}
	state.Model = hud.ModelInfo{
		ID:          modelID,
		DisplayName: displayName,
		Provider:    qwenProvider(modelID, displayName),
	}

	// Context window
	cw := p.ContextWindow
	if cw != nil {
		var usedPct float64
		var hasPct bool
		if cw.UsedPercentage != nil {
			usedPct = clampPct(*cw.UsedPercentage)
			hasPct = true
		} else if cw.RemainingPercentage != nil {
			usedPct = clampPct(100 - *cw.RemainingPercentage)
			hasPct = true
		}
		if cur := currentUsageNumber(cw.CurrentUsageRaw); cur > 0 && !hasPct && cw.ContextWindowSize > 0 {
			// Classic Qwen sends the LAST PROMPT token count here (a number), which is not the
			// live context size; only use it as a fallback when no percentage was reported.
			usedPct = clampPct(cur / float64(cw.ContextWindowSize) * 100)
			hasPct = true
		}
		state.Context = sanitizeContext(hud.MetricRatio{
			Limit:    cw.ContextWindowSize,
			HasLimit: cw.ContextWindowSize > 0,
			UsedPct:  usedPct,
			HasPct:   hasPct,
			Unit:     "tokens",
		})
		if hasPct && cw.ContextWindowSize > 0 {
			state.Context.Used = int64(math.Round(usedPct / 100.0 * float64(cw.ContextWindowSize)))
		}
	}

	// Tokens are the SESSION total, in one scope for the whole TokenStats: context_window.total_*
	// are Qwen's own session counters (its status line sums every model into them), so they win.
	// metrics.<model>.tokens are per-model cumulative counts and serve as the fallback: every model
	// is summed, never one picked, so the figure neither depends on Go's randomized map iteration
	// nor shrinks to the largest model's share when a session switched models. A per-model "total"
	// is not trusted: it is derived from prompt+completion, and a host that disagrees with its own
	// parts must not have the disagreement shown. Negatives are clamped before summing (the tolerant
	// decoder keeps them).
	var in, out, cached int64
	if p.Metrics != nil {
		for _, m := range p.Metrics.Models {
			in += max(m.Tokens.Prompt, 0)
			out += max(m.Tokens.Completion, 0)
			cached += max(m.Tokens.Cached, 0)
		}
	}
	// The session pair is adopted only when its input counter is present: input is the primary
	// figure (and the cache ratio's denominator), so an output-only session counter must not erase
	// the input the model metrics still report.
	sessionScoped := cw != nil && cw.TotalInputTokens > 0
	if sessionScoped {
		in = cw.TotalInputTokens
		out = max(cw.TotalOutputTokens, 0)
	}
	if in > 0 || out > 0 {
		ts := &hud.TokenStats{Input: in, Output: out, Total: in + out}
		// Cache is a share of the INPUT tokens over the same population as ts.Input (session input
		// when the session counters are used, otherwise the summed model input), as on claude and
		// copilot; a per-model numerator over a session denominator would overstate the hit rate.
		if cached > 0 && in > 0 {
			ts.CacheRead = min(cached, in)
			ts.CacheRatio = &hud.MetricRatio{
				Used:     ts.CacheRead,
				Limit:    in,
				HasLimit: false, // cache hit rate renders as percentage
				UsedPct:  clampPct(float64(ts.CacheRead) * 100 / float64(in)),
				HasPct:   true,
			}
			ts.CacheHot = ts.CacheRatio.UsedPct >= 50
		} else if cached > 0 {
			// Cached tokens without any input to measure them against (output-only session):
			// report the count, but no ratio can be derived from a zero denominator.
			ts.CacheRead = cached
		}
		state.Tokens = ts
	}

	// Cost & Duration (next-gen only)
	if c := p.Cost.TotalCostUSD; c != nil && !math.IsNaN(*c) && !math.IsInf(*c, 0) && *c >= 0 {
		state.Cost = &hud.CostInfo{SessionUSD: *c, HasSession: true}
	}
	if p.Cost.TotalDurationMS > 0 {
		state.DurationSec = p.Cost.TotalDurationMS / 1000
	}

	// Git branch (object is absent outside a repository)
	if p.Git != nil && strings.TrimSpace(p.Git.Branch) != "" {
		state.Git = &hud.GitInfo{Branch: strings.TrimSpace(p.Git.Branch)}
	}

	// Session metadata
	if v := strings.TrimSpace(p.Version); v != "" {
		state.Session = &hud.SessionMeta{HostVersion: v}
	}

	return state, nil
}

func shortVimMode(v *struct {
	Mode string `json:"mode"`
}) string {
	if v == nil {
		return ""
	}
	switch strings.ToUpper(strings.TrimSpace(v.Mode)) {
	case "NORMAL", "N":
		return "N"
	case "INSERT", "I":
		return "I"
	case "VISUAL", "V":
		return "V"
	default:
		return strings.TrimSpace(v.Mode)
	}
}

// qwenProvider maps a Qwen model identifier to its vendor.
func qwenProvider(modelID, displayName string) string {
	low := strings.ToLower(modelID + " " + displayName)
	switch {
	case strings.TrimSpace(low) == "":
		return ""
	case strings.Contains(low, "deepseek"):
		return "deepseek"
	case strings.Contains(low, "claude"):
		return "anthropic"
	case strings.Contains(low, "qwen") || strings.Contains(low, "qwq") || strings.Contains(low, "qvq"):
		return "alibaba"
	default:
		// Qwen Code can be pointed at third-party models; an unknown name must not be attributed
		// to Alibaba, or quota snapshots would be filed under the wrong provider.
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

// currentUsageNumber returns the numeric form of context_window.current_usage (a plain number in
// classic Qwen), or 0 when it is absent, null, or an object (Claude-shaped payloads).
func currentUsageNumber(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return 0
	}
	var n float64
	// json.Unmarshal reports "cannot unmarshal object into value of type float64" for an object,
	// which is exactly the Claude-shaped case; anything non-numeric is simply "no number".
	if err := json.Unmarshal(raw, &n); err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return 0
	}
	return n
}
