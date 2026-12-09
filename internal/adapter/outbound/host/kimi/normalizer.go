package kimi

import (
	"math"
	"path"
	"strings"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/hostjson"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// Normalizer adapts Kimi Code CLI status-line stdin JSON and width rules to CanonicalState.
type Normalizer struct{}

// NewNormalizer creates a Kimi Code CLI host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "kimi"
}

// DetectWidth computes the available terminal columns for Kimi Code CLI.
// Kimi passes no width in its payload and truncates the rendered line to the footer width itself,
// so COLUMNS (when exported) minus horizontal padding is the best available estimate.
// The COLUMNS value is clamped to [MinColumns, MaxColumns] because the emitter pads right-aligned
// rows out to the full budget; an unbounded COLUMNS would allocate a multi-megabyte line.
func (n *Normalizer) DetectWidth(_ []byte, env map[string]string, horizPadding int) int {
	return hostjson.WidthFromEnv(env, horizPadding)
}

// payload mirrors the flat camelCase JSON document Kimi Code CLI writes to the command's stdin
// (exactly these ten fields; the host caps output at 64KiB and reads the first stdout line only).
type payload struct {
	Model            string  `json:"model"`
	Cwd              string  `json:"cwd"`
	GitBranch        *string `json:"gitBranch"`
	PermissionMode   string  `json:"permissionMode"`
	PlanMode         bool    `json:"planMode"`
	ContextUsage     float64 `json:"contextUsage"`
	ContextTokens    int64   `json:"contextTokens"`
	MaxContextTokens int64   `json:"maxContextTokens"`
	SessionID        string  `json:"sessionId"`
	Version          string  `json:"version"`
}

// Normalize parses Kimi Code CLI stdin payload into CanonicalState.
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
	cwd := strings.TrimSpace(p.Cwd)
	if cwd == "" && env != nil {
		cwd = env["PWD"]
	}
	state.Workspace = hud.WorkspaceInfo{
		CWD:         cwd,
		ProjectName: baseName(cwd),
		SessionID:   strings.TrimSpace(p.SessionID),
	}

	// Status
	switch strings.ToLower(strings.TrimSpace(p.PermissionMode)) {
	case "yolo":
		state.Status.CycleMode = "YOLO"
	case "auto":
		state.Status.CycleMode = "AUTO"
	}
	if p.PlanMode {
		state.Status.CycleMode = "PLAN"
	}

	// Model (Kimi reports only the display name)
	displayName := strings.TrimSpace(p.Model)
	state.Model = hud.ModelInfo{
		ID:          displayName,
		DisplayName: displayName,
		Provider:    kimiProvider(displayName),
	}

	// Context window: absolute tokens are authoritative when a limit is reported,
	// otherwise fall back to the 0..1 contextUsage fraction.
	var usedTokens int64
	var usedPct float64
	var hasPct bool
	if p.MaxContextTokens > 0 {
		if p.ContextTokens > 0 {
			usedTokens = p.ContextTokens
			usedPct = clampPct(float64(usedTokens) * 100 / float64(p.MaxContextTokens))
			hasPct = true
		} else if p.ContextUsage > 0 {
			usedPct = clampPct(p.ContextUsage * 100)
			hasPct = true
			usedTokens = int64(math.Round(usedPct / 100.0 * float64(p.MaxContextTokens)))
		}
	} else {
		// No window size reported: surface whatever absolute count Kimi gave us (Used without
		// Limit), and derive a percentage only from the contextUsage fraction.
		if p.ContextTokens > 0 {
			usedTokens = p.ContextTokens
		}
		if p.ContextUsage > 0 {
			usedPct = clampPct(p.ContextUsage * 100)
			hasPct = true
		}
	}
	state.Context = sanitizeContext(hud.MetricRatio{
		Used:     usedTokens,
		Limit:    p.MaxContextTokens,
		HasLimit: p.MaxContextTokens > 0,
		UsedPct:  usedPct,
		HasPct:   hasPct,
		Unit:     "tokens",
	})

	// Git branch (string or null)
	if p.GitBranch != nil && strings.TrimSpace(*p.GitBranch) > "" {
		state.Git = &hud.GitInfo{Branch: strings.TrimSpace(*p.GitBranch)}
	}

	// Session metadata
	if v := strings.TrimSpace(p.Version); v != "" {
		state.Session = &hud.SessionMeta{HostVersion: v}
	}

	return state, nil
}

// kimiProvider derives the model provider from the display name so ledger/quota lookups key correctly.
// Kimi Code CLI ships Moonshot's Kimi models by default but lets users route to other vendors.
func kimiProvider(displayName string) string {
	low := strings.ToLower(displayName)
	switch {
	case low == "":
		return ""
	case strings.Contains(low, "deepseek"):
		return "deepseek"
	case strings.Contains(low, "claude"):
		return "anthropic"
	case strings.Contains(low, "gpt") || strings.HasPrefix(low, "o1") || strings.HasPrefix(low, "o3") || strings.HasPrefix(low, "o4"):
		return "openai"
	case strings.Contains(low, "qwen"):
		return "alibaba"
	case strings.Contains(low, "glm"):
		return "zhipu"
	case strings.Contains(low, "kimi") || strings.Contains(low, "moonshot") || strings.Contains(low, "k2"):
		return "moonshot"
	default:
		// Kimi Code can front third-party models (Grok, Gemini, Llama, ...). Guessing a provider
		// here would scope cross-host quota snapshots to the wrong vendor, so stay unknown.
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
