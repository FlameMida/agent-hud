package cursor

import (
	"encoding/json"
	"math"
	"path"
	"strings"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/hostjson"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

const (
	defaultWidth = 120
	// maxColumns is far above any real terminal and only guards against nonsensical host input.
	maxColumns = 1000
	minColumns = 20
)

// Normalizer adapts Cursor CLI (cursor-agent) status-line stdin JSON and width rules to CanonicalState.
type Normalizer struct{}

// NewNormalizer creates a Cursor CLI host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "cursor"
}

// DetectWidth computes the available terminal columns for Cursor CLI.
// Cursor reports render_width_chars in the payload ("usable terminal columns minus built-in padding"),
// which takes precedence; otherwise COLUMNS (minus horizontal padding) or 120 is used.
func (n *Normalizer) DetectWidth(rawStdin []byte, env map[string]string, horizPadding int) int {
	if len(rawStdin) > 0 {
		var probe struct {
			RenderWidthChars int `json:"render_width_chars"`
		}
		if json.Unmarshal(rawStdin, &probe) == nil && probe.RenderWidthChars > 0 {
			w := probe.RenderWidthChars - 2*horizPadding
			if w < minColumns {
				return minColumns
			}
			// The width arrives over stdin from the host, not from the terminal: cap it so a
			// bogus value cannot make the emitter pad out a multi-megabyte line.
			if w > maxColumns {
				return maxColumns
			}
			return w
		}
	}
	return columnsFromEnvOrDefault(env, horizPadding)
}

func columnsFromEnvOrDefault(env map[string]string, horizPadding int) int {
	return hostjson.WidthFromEnv(env, horizPadding)
}

// payload mirrors the JSON document Cursor CLI (cursor-agent) writes to the status-line command's stdin.
// The schema is intentionally aligned with Claude Code's status line; `context_window.current_usage`
// has only ever been observed as null, and `workspace.project_dir` is the transcript directory
// (.cursor/transcripts), NOT the project root, so it must never be mapped to Workspace.ProjectDir.
type payload struct {
	SessionID      string `json:"session_id"`
	SessionName    string `json:"session_name"`
	TranscriptPath string `json:"transcript_path"`
	RenderWidth    int    `json:"render_width_chars"`
	CWD            string `json:"cwd"`
	Version        string `json:"version"`
	Model          struct {
		ID           string `json:"id"`
		DisplayName  string `json:"display_name"`
		ParamSummary string `json:"param_summary"`
		MaxMode      bool   `json:"max_mode"`
	} `json:"model"`
	Workspace struct {
		CurrentDir string   `json:"current_dir"`
		ProjectDir string   `json:"project_dir"`
		AddedDirs  []string `json:"added_dirs"`
	} `json:"workspace"`
	OutputStyle struct {
		Name string `json:"name"`
	} `json:"output_style"`
	Vim *struct {
		Mode string `json:"mode"`
	} `json:"vim"`
	ContextWindow struct {
		TotalInputTokens    int64    `json:"total_input_tokens"`
		TotalOutputTokens   *int64   `json:"total_output_tokens"`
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
	Cost struct {
		TotalDurationMS int64 `json:"total_duration_ms"`
	} `json:"cost"`
	Autorun *bool `json:"autorun"`
}

// Normalize parses Cursor CLI stdin payload into CanonicalState.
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

	// Workspace: project_dir is the transcript directory (.cursor/transcripts), not the project root,
	// so ProjectDir stays empty rather than mis-linking the project segment.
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
		ExtraDirCount:  len(p.Workspace.AddedDirs),
		TranscriptPath: strings.TrimSpace(p.TranscriptPath),
		SessionID:      strings.TrimSpace(p.SessionID),
	}

	// Status
	state.Status.OutputStyle = strings.TrimSpace(p.OutputStyle.Name)
	if p.Vim != nil {
		state.Status.VimMode = shortVimMode(p.Vim.Mode)
	}
	if p.Autorun != nil {
		if *p.Autorun {
			state.Status.CycleMode = "AUTO"
		} else {
			state.Status.CycleMode = ""
		}
	}

	// Model
	displayName := strings.TrimSpace(p.Model.DisplayName)
	if displayName == "" {
		displayName = strings.TrimSpace(p.Model.ID)
	}
	state.Model = hud.ModelInfo{
		ID:          strings.TrimSpace(p.Model.ID),
		DisplayName: displayName,
		Provider:    cursorProvider(p.Model.ID),
	}
	if strings.EqualFold(strings.TrimSpace(p.Model.ParamSummary), "max") || p.Model.MaxMode {
		state.Model.FastMode = false
		state.Model.RouteTag = "MAX"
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
	state.Context = sanitizeContext(hud.MetricRatio{
		Used:     usedTokens,
		Limit:    cw.ContextWindowSize,
		HasLimit: cw.ContextWindowSize > 0,
		UsedPct:  usedPct,
		HasPct:   hasPct,
		Unit:     "tokens",
	})

	// Tokens
	in := cw.TotalInputTokens
	out := int64(0)
	if cw.TotalOutputTokens != nil {
		out = *cw.TotalOutputTokens
	}
	if in > 0 || out > 0 || cw.CurrentUsage != nil {
		ts := &hud.TokenStats{Input: in, Output: out, Total: in + out}
		if cw.CurrentUsage != nil {
			ts.CacheRead = cw.CurrentUsage.CacheReadInputTokens
			ts.CacheWrite = cw.CurrentUsage.CacheCreationInputTokens
			denom := cw.CurrentUsage.InputTokens + cw.CurrentUsage.CacheReadInputTokens + cw.CurrentUsage.CacheCreationInputTokens
			if denom > 0 && cw.CurrentUsage.CacheReadInputTokens > 0 {
				pct := clampPct(float64(cw.CurrentUsage.CacheReadInputTokens) * 100 / float64(denom))
				ts.CacheHot = true
				ts.CacheRatio = &hud.MetricRatio{
					Used:    cw.CurrentUsage.CacheReadInputTokens,
					Limit:   denom,
					UsedPct: pct,
					HasPct:  true,
				}
			}
		}
		state.Tokens = ts
	}

	// Duration
	if p.Cost.TotalDurationMS > 0 {
		state.DurationSec = p.Cost.TotalDurationMS / 1000
	}

	// Session metadata
	title := strings.TrimSpace(p.SessionName)
	if title != "" || strings.TrimSpace(p.Version) != "" {
		state.Session = &hud.SessionMeta{
			Title:       title,
			HostVersion: strings.TrimSpace(p.Version),
		}
	}

	return state, nil
}

func cursorProvider(modelID string) string {
	low := strings.ToLower(strings.TrimSpace(modelID))
	switch {
	case low == "":
		return ""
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
	// Normalise backslashes even in mixed-separator paths (e.g. C:\\Users\\dev\\proj/mix\\x)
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
