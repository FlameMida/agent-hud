package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const defaultWidth = 120

// Option configures a Codex host Normalizer.
type Option func(*Normalizer)

// WithConfigFileReader overrides config.toml file reads (useful for testing diskless guarantees).
func WithConfigFileReader(fn func(string) ([]byte, error)) Option {
	return func(n *Normalizer) {
		if fn != nil {
			n.configCache = NewConfigCache(fn)
		}
	}
}

// Normalizer adapts Codex CLI com.openai/codex-statusline-state snapshots into CanonicalState.
type Normalizer struct {
	nowFn       func() time.Time
	configCache *ConfigCache
}

// NewNormalizer creates a Codex host normalizer.
func NewNormalizer(opts ...Option) *Normalizer {
	n := &Normalizer{
		nowFn:       time.Now,
		configCache: NewConfigCache(nil),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(n)
		}
	}
	return n
}

// NewNormalizerWithClock creates a Codex host normalizer with an injectable clock for deterministic tests.
func NewNormalizerWithClock(nowFn func() time.Time, opts ...Option) *Normalizer {
	if nowFn == nil {
		nowFn = time.Now
	}
	n := NewNormalizer(opts...)
	n.nowFn = nowFn
	return n
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "codex"
}

// DetectWidth returns terminal width from COLUMNS (minus horizontal padding) or default 120.
// Known positive widths are never artificially inflated to 20.
func (n *Normalizer) DetectWidth(_ []byte, env map[string]string, horizPadding int) int {
	if env != nil {
		if raw, ok := env["COLUMNS"]; ok && strings.TrimSpace(raw) != "" {
			if cols, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && cols > 0 {
				w := cols - 2*horizPadding
				if w <= 0 {
					return -1
				}
				return w
			}
		}
	}
	w := defaultWidth - 2*horizPadding
	if w <= 0 {
		return -1
	}
	return w
}

type statuslineSnapshot struct {
	App     *appInfo     `json:"app"`
	Account *accountInfo `json:"account"`
	Config  *configInfo  `json:"config"`
	Thread  *threadInfo  `json:"thread"`
}

type appInfo struct {
	CLIVersion  string `json:"cli_version"`
	DisplayMode string `json:"display_mode"`
}

type accountInfo struct {
	RateLimits []rateLimitSnapshot `json:"rate_limits"`
	Workspace  *struct {
		Headline string `json:"headline"`
	} `json:"workspace"`
}

type rateLimitSnapshot struct {
	LimitID        string           `json:"limit_id"`
	LimitName      *string          `json:"limit_name"`
	PrimaryLimit   *rateLimitWindow `json:"primary_limit"`
	SecondaryLimit *rateLimitWindow `json:"secondary_limit"`
}

type rateLimitWindow struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes *int64  `json:"window_minutes"`
	ResetsAt      *int64  `json:"resets_at"`
}

type configInfo struct {
	StatuslineItems []string `json:"statusline_items"`
	Profile         string   `json:"profile"`
}

type threadInfo struct {
	ID    string  `json:"id"`
	Name  *string `json:"name"`
	Agent *struct {
		State string `json:"state"`
	} `json:"agent"`
	Model *struct {
		ID                     string `json:"id"`
		DisplayName            string `json:"display_name"`
		Provider               string `json:"provider"`
		ReasoningLevel         string `json:"reasoning_level"`
		ServiceTier            string `json:"service_tier"`
		ServiceTierDisplayName string `json:"service_tier_display_name"`
	} `json:"model"`
	Workspace *struct {
		CWD string `json:"cwd"`
	} `json:"workspace"`
	Usage *struct {
		Context *struct {
			ContextWindowSize *int64   `json:"context_window_size"`
			UsedTokens        *int64   `json:"used_tokens"`
			UsedPercentage    *float64 `json:"used_percentage"`
		} `json:"context"`
		Total *struct {
			TotalInputTokens     int64 `json:"total_input_tokens"`
			CacheReadInputTokens int64 `json:"cache_read_input_tokens"`
			CacheWriteInputToken int64 `json:"cache_write_input_tokens"`
			OtherInputTokens     int64 `json:"other_input_tokens"`
			OutputTokens         int64 `json:"output_tokens"`
		} `json:"total"`
		Cost *struct {
			TotalCostUSD *float64 `json:"total_cost_usd"`
			TotalCredits *float64 `json:"total_credits"`
		} `json:"cost"`
	} `json:"usage"`
	Permissions *struct {
		DisplayName string `json:"display_name"`
		Type        string `json:"type"`
		FileSystem  *struct {
			Type string `json:"type"`
		} `json:"file_system"`
		Network string `json:"network"`
	} `json:"permissions"`
	Approval *struct {
		Policy   string `json:"policy"`
		Reviewer string `json:"reviewer"`
	} `json:"approval"`
}

// Normalize translates Codex StatuslineState JSON into CanonicalState, tolerating partial or malformed JSON.
func (n *Normalizer) Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	return n.normalize(rawStdin, env, true)
}

// NormalizeDiskless translates Codex StatuslineState JSON strictly in memory without reading config.toml
// or acquiring config cache locks.
func (n *Normalizer) NormalizeDiskless(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	return n.normalize(rawStdin, env, false)
}

var _ port.DisklessNormalizer = (*Normalizer)(nil)

func (n *Normalizer) normalize(rawStdin []byte, env map[string]string, allowDisk bool) (hud.CanonicalState, error) {
	state := hud.CanonicalState{HostID: "codex"}
	if env != nil {
		if gw := extractGatewayHost(env["OPENAI_BASE_URL"], env["OPENAI_API_BASE"]); gw != "" {
			state.GatewayHost = gw
		}
	}

	var snap statuslineSnapshot
	if len(bytes.TrimSpace(rawStdin)) > 0 {
		if err := json.Unmarshal(rawStdin, &snap); err != nil {
			// Degrade cleanly on malformed/truncated JSON while preserving raw PWD fallback.
			if env != nil && strings.TrimSpace(env["PWD"]) != "" {
				state.Workspace.CWD = env["PWD"]
				state.Workspace.ProjectName = projectBaseName(state.Workspace.CWD)
			}
			return state, nil
		}
	}

	hints := &hud.HostContextHints{}
	if allowDisk && env != nil && n.configCache != nil {
		profileName := ""
		if snap.Config != nil {
			profileName = strings.TrimSpace(snap.Config.Profile)
		}
		cfgWin, cfgCompact := n.configCache.Lookup(env, profileName)
		hints.CodexConfigWindow = cfgWin
		hints.CodexAutoCompactLimit = cfgCompact
	}

	if snap.App != nil && strings.TrimSpace(snap.App.CLIVersion) != "" {
		ensureSession(&state).HostVersion = strings.TrimSpace(snap.App.CLIVersion)
	}

	if snap.Thread != nil {
		t := snap.Thread
		state.Workspace.SessionID = strings.TrimSpace(t.ID)

		if t.Name != nil && strings.TrimSpace(*t.Name) != "" {
			ensureSession(&state).Title = strings.TrimSpace(*t.Name)
		}

		if t.Workspace != nil && strings.TrimSpace(t.Workspace.CWD) != "" {
			state.Workspace.CWD = t.Workspace.CWD
		} else if env != nil && strings.TrimSpace(env["PWD"]) != "" {
			state.Workspace.CWD = env["PWD"]
		}
		if state.Workspace.CWD != "" {
			state.Workspace.ProjectName = projectBaseName(state.Workspace.CWD)
			state.Workspace.ProjectDir = state.Workspace.CWD
		}

		if t.Agent != nil {
			switch strings.ToLower(strings.TrimSpace(t.Agent.State)) {
			case "ready":
				state.Status.State = "ready"
			case "working", "starting":
				state.Status.State = "working"
			case "thinking":
				state.Status.State = "working"
				state.Status.ActiveThinking = true
			case "waiting":
				state.Status.State = "confirm"
			}
		}

		if t.Model != nil {
			state.Model.ID = strings.TrimSpace(t.Model.ID)
			state.Model.DisplayName = strings.TrimSpace(t.Model.DisplayName)
			if state.Model.DisplayName == "" {
				state.Model.DisplayName = state.Model.ID
			}
			state.Model.Provider = strings.TrimSpace(t.Model.Provider)
			state.Model.Effort = strings.TrimSpace(t.Model.ReasoningLevel)

			tier := strings.TrimSpace(t.Model.ServiceTier)
			tierDisplay := strings.TrimSpace(t.Model.ServiceTierDisplayName)
			if strings.EqualFold(tier, "fast") || strings.EqualFold(tierDisplay, "fast") {
				state.Model.FastMode = true
			} else if tierDisplay != "" && !strings.EqualFold(tierDisplay, "standard") {
				state.Model.RouteTag = tierDisplay
			} else if tier != "" && !strings.EqualFold(tier, "standard") {
				state.Model.RouteTag = tier
			}
		}

		if t.Usage != nil {
			if c := t.Usage.Context; c != nil {
				hasUsed := false
				if c.UsedTokens != nil && *c.UsedTokens >= 0 {
					state.Context.Used = *c.UsedTokens
					hasUsed = true
				}
				state.Context.HasHostUsed = hasUsed
				if c.ContextWindowSize != nil && *c.ContextWindowSize > 0 {
					state.Context.Limit = *c.ContextWindowSize
					state.Context.HasLimit = true
					state.Context.LimitSource = "host"
					hints.CodexWindowIsUsable = true
				}
				if c.UsedPercentage != nil && !math.IsNaN(*c.UsedPercentage) && !math.IsInf(*c.UsedPercentage, 0) {
					pct := clampPct(*c.UsedPercentage)
					state.Context.UsedPct = pct
					state.Context.HostUsedPct = pct
					state.Context.HasPct = true
					state.Context.HasHostUsedPct = true
					state.Context.PctSource = "host"
				} else if state.Context.HasLimit && state.Context.Limit > 0 && hasUsed {
					state.Context.UsedPct = clampPct(float64(state.Context.Used) * 100.0 / float64(state.Context.Limit))
					state.Context.HasPct = true
					state.Context.PctSource = "derived"
				}
				// NEVER back-calculate Used from used_percentage * limit when !hasUsed.
				if !hasUsed && (state.Context.HasPct || (state.Context.HasLimit && state.Context.Limit > 0)) {
					state.Context.UsedUnknown = true
				}
			}

			if tot := t.Usage.Total; tot != nil {
				cr := max(int64(0), tot.CacheReadInputTokens)
				cw := max(int64(0), tot.CacheWriteInputToken)
				uncached := max(int64(0), tot.OtherInputTokens)
				if tot.OtherInputTokens <= 0 && tot.TotalInputTokens > cr+cw {
					uncached = tot.TotalInputTokens - cr - cw
				}
				inTotal := max(max(int64(0), tot.TotalInputTokens), uncached+cr+cw)
				out := max(int64(0), tot.OutputTokens)
				reportedSum := max(int64(0), tot.TotalInputTokens) + out
				total := max(reportedSum, inTotal+out)
				if total > 0 || cr > 0 || cw > 0 {
					ts := &hud.TokenStats{
						Total:            total,
						UncachedInput:    uncached,
						HasUncachedInput: true,
						Input:            inTotal,
						Output:           out,
						CacheRead:        cr,
						CacheWrite:       cw,
					}
					if inTotal > 0 && cr > 0 {
						pct := clampPct(float64(cr) * 100.0 / float64(inTotal))
						ts.CacheRatio = &hud.MetricRatio{
							Used:     cr,
							Limit:    inTotal,
							HasLimit: false,
							UsedPct:  pct,
							HasPct:   true,
						}
						ts.CacheHot = pct >= 50
					}
					state.Tokens = ts
				}
			}

			if cost := t.Usage.Cost; cost != nil && cost.TotalCostUSD != nil && !math.IsNaN(*cost.TotalCostUSD) && !math.IsInf(*cost.TotalCostUSD, 0) && *cost.TotalCostUSD >= 0 {
				state.Cost = &hud.CostInfo{
					SessionUSD: *cost.TotalCostUSD,
					HasSession: true,
				}
			}
		}

		if p := t.Permissions; p != nil {
			pType := strings.ToLower(strings.TrimSpace(p.Type))
			if pType == "disabled" {
				state.Env = &hud.EnvInfo{SandboxKnown: true, SandboxOn: false}
			} else if p.FileSystem != nil {
				fsType := strings.ToLower(strings.TrimSpace(p.FileSystem.Type))
				if fsType == "unrestricted" {
					state.Env = &hud.EnvInfo{SandboxKnown: true, SandboxOn: false}
				} else if pType == "managed" && fsType == "restricted" {
					state.Env = &hud.EnvInfo{SandboxKnown: true, SandboxOn: true}
				}
			}
		}
	} else if env != nil && strings.TrimSpace(env["PWD"]) != "" {
		state.Workspace.CWD = env["PWD"]
		state.Workspace.ProjectName = projectBaseName(state.Workspace.CWD)
	}

	if hints.CodexConfigWindow > 0 || hints.CodexAutoCompactLimit > 0 || hints.CodexWindowIsUsable {
		state.HostContextHints = hints
	}

	if snap.Account != nil && len(snap.Account.RateLimits) > 0 {
		state.Quotas = normalizeRateLimits(snap.Account.RateLimits, n.nowFn())
	}

	return state, nil
}

func ensureSession(state *hud.CanonicalState) *hud.SessionMeta {
	if state.Session == nil {
		state.Session = &hud.SessionMeta{}
	}
	return state.Session
}

func normalizeRateLimits(limits []rateLimitSnapshot, now time.Time) []hud.QuotaBucket {
	var chosen *rateLimitSnapshot
	for i := range limits {
		l := &limits[i]
		if l.PrimaryLimit == nil && l.SecondaryLimit == nil {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(l.LimitID), "codex") {
			chosen = l
			break
		}
		if chosen == nil {
			chosen = l
		}
	}
	if chosen == nil {
		return nil
	}

	var out []hud.QuotaBucket
	if chosen.PrimaryLimit != nil {
		out = append(out, buildQuotaBucket("primary", "5h", chosen.PrimaryLimit, now))
	}
	if chosen.SecondaryLimit != nil {
		out = append(out, buildQuotaBucket("secondary", "7d", chosen.SecondaryLimit, now))
	}
	return out
}

func buildQuotaBucket(fallbackID, fallbackLabel string, win *rateLimitWindow, now time.Time) hud.QuotaBucket {
	label := fallbackLabel
	if win.WindowMinutes != nil && *win.WindowMinutes > 0 {
		label = formatWindowLabel(*win.WindowMinutes)
	}
	pct := win.UsedPercent
	if math.IsNaN(pct) || math.IsInf(pct, 0) {
		pct = 0
	}
	pct = clampPct(pct)
	b := hud.QuotaBucket{
		ID:    label,
		Label: label,
		Ratio: hud.MetricRatio{
			UsedPct: pct,
			HasPct:  true,
		},
	}
	if b.ID == "" {
		b.ID = fallbackID
	}
	if win.ResetsAt != nil && *win.ResetsAt > 0 {
		b.ResetAtUnix = *win.ResetsAt
		b.ResetSource = "absolute"
		rem := *win.ResetsAt - now.Unix()
		if rem > 0 {
			b.ResetInSec = rem
			b.ResetText = formatResetSeconds(rem)
		}
	}
	return b
}

func extractGatewayHost(rawURLs ...string) string {
	for _, raw := range rawURLs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil {
			continue
		}
		host := strings.ToLower(strings.TrimSpace(u.Hostname()))
		if host != "" {
			return host
		}
	}
	return ""
}

func formatWindowLabel(minutes int64) string {
	switch {
	case minutes == 300:
		return "5h"
	case minutes == 10080:
		return "7d"
	case minutes%(24*60) == 0:
		return fmt.Sprintf("%dd", minutes/(24*60))
	case minutes%60 == 0:
		return fmt.Sprintf("%dh", minutes/60)
	default:
		return fmt.Sprintf("%dm", minutes)
	}
}

func formatResetSeconds(sec int64) string {
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins := sec / 60
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hours := mins / 60
	remMin := mins % 60
	if hours < 24 {
		if remMin == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh%dm", hours, remMin)
	}
	days := hours / 24
	remHours := hours % 24
	if remHours == 0 {
		return fmt.Sprintf("%dd", days)
	}
	return fmt.Sprintf("%dd%dh", days, remHours)
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func projectBaseName(cwd string) string {
	if strings.TrimSpace(cwd) == "" {
		return ""
	}
	cleaned := cwd
	// Handle both POSIX and Windows-style paths safely across platforms.
	if strings.Contains(cleaned, "\\") && !strings.Contains(cleaned, "/") {
		cleaned = strings.ReplaceAll(cleaned, "\\", "/")
	}
	base := path.Base(filepath.ToSlash(cleaned))
	if base == "." || base == "/" {
		return cleaned
	}
	return base
}
