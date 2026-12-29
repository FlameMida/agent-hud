package claude

import (
	"encoding/json"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const defaultWidth = 120

// Normalizer adapts Claude Code stdin JSON and width rules to CanonicalState.
type Normalizer struct {
	effortCache *SettingsEffortCache
}

// NewNormalizer creates a Claude Code host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{
		effortCache: NewSettingsEffortCache(),
	}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "claude"
}

// DetectWidth computes the available terminal columns for Claude Code.
// Formula: COLUMNS - 4 - 2*horizPadding (defaults to 120 when COLUMNS is unset).
// Known positive widths are never artificially inflated to 20; <= 0 returns -1 sentinel.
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
		if w <= 0 {
			return -1
		}
		return w
	}
	w := cols - 4 - 2*horizPadding
	if w <= 0 {
		return -1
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
	Effort    *effortField   `json:"effort"`
	Thinking  *thinkingField `json:"thinking"`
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

type effortField struct {
	Level string
}

func (e *effortField) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(data, &s) == nil {
		e.Level = strings.TrimSpace(s)
		return nil
	}
	var obj struct {
		Level string `json:"level"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	e.Level = strings.TrimSpace(obj.Level)
	return nil
}

type thinkingField struct {
	Enabled *bool  `json:"enabled"`
	Level   string `json:"level"`
}

type flexibleTime struct {
	UnixSec int64
}

func (ft *flexibleTime) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	// Numeric Unix timestamp (seconds or milliseconds).
	var num float64
	if json.Unmarshal(data, &num) == nil {
		sec := int64(num)
		if sec > 1_000_000_000_000 {
			sec /= 1000
		}
		if sec > 0 {
			ft.UnixSec = sec
		}
		return nil
	}
	// RFC3339 / RFC3339Nano / numeric string.
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if ts, err := time.ParseInLocation(time.RFC3339Nano, s, time.UTC); err == nil {
		ft.UnixSec = ts.Unix()
		return nil
	}
	if ts, err := time.ParseInLocation(time.RFC3339, s, time.UTC); err == nil {
		ft.UnixSec = ts.Unix()
		return nil
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil && v > 0 {
		if v > 1_000_000_000_000 {
			v /= 1000
		}
		ft.UnixSec = v
	}
	return nil
}

type rateLimitBucket struct {
	UsedPercentage *float64     `json:"used_percentage"`
	ResetsAt       flexibleTime `json:"resets_at"`
	ResetInSec     int64        `json:"reset_in_sec"`
}

// Normalize parses Claude Code stdin payload into CanonicalState.
func (n *Normalizer) Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	return n.normalize(rawStdin, env, true)
}

// NormalizeDiskless parses Claude Code stdin payload strictly in memory without reading ~/.claude/settings.json.
func (n *Normalizer) NormalizeDiskless(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	return n.normalize(rawStdin, env, false)
}

var _ port.DisklessNormalizer = (*Normalizer)(nil)

func (n *Normalizer) normalize(rawStdin []byte, env map[string]string, allowDisk bool) (hud.CanonicalState, error) {
	state := hud.CanonicalState{
		HostID:      n.ID(),
		WidthBudget: n.DetectWidth(rawStdin, env, 0),
	}
	if env != nil && strings.TrimSpace(env["PWD"]) != "" {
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

	// Workspace (preserve raw non-empty CWD including legal trailing spaces).
	cwd := ""
	if strings.TrimSpace(p.Workspace.CurrentDir) != "" {
		cwd = p.Workspace.CurrentDir
	} else if strings.TrimSpace(p.CWD) != "" {
		cwd = p.CWD
	} else if env != nil && strings.TrimSpace(env["PWD"]) != "" {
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

	// Model + 3-state 5-tier effort chain (Tier 1/3/4/5 resolved here; Tier 2 transcript may fill when still Unset).
	displayName := p.Model.DisplayName
	if displayName == "" {
		displayName = p.Model.Name
	}
	if displayName == "" {
		displayName = p.Model.ID
	}
	stdinEffort := ""
	if p.Effort != nil && p.Effort.Level != "" {
		stdinEffort = p.Effort.Level
	} else {
		stdinEffort = p.Model.Effort
	}
	stdinThinking := p.Model.Thinking
	var thinkingEnabled *bool
	if p.Thinking != nil {
		thinkingEnabled = p.Thinking.Enabled
		if stdinThinking == "" && p.Thinking.Level != "" {
			stdinThinking = p.Thinking.Level
		}
	}

	var settingsCache *SettingsEffortCache
	if allowDisk && env != nil {
		settingsCache = n.effortCache
	}
	t1State, t1Tok := ResolveEffortChain(stdinEffort, stdinThinking, thinkingEnabled, "", nil, "", nil)
	effortVal := ""
	explicitDisabled := false
	effortSource := ""
	switch t1State {
	case hud.EffortDisabled:
		explicitDisabled = true
		effortSource = "stdin"
	case hud.EffortSet:
		effortVal = t1Tok
		effortSource = "stdin"
	default:
		effState, effTok := ResolveEffortChain(stdinEffort, stdinThinking, thinkingEnabled, "", env, p.Model.ID, settingsCache)
		switch effState {
		case hud.EffortDisabled:
			explicitDisabled = true
			effortSource = "fallback"
		case hud.EffortSet:
			effortVal = effTok
			effortSource = "fallback"
		}
	}

	state.Model = hud.ModelInfo{
		ID:                     p.Model.ID,
		DisplayName:            displayName,
		Provider:               "anthropic",
		Effort:                 effortVal,
		Thinking:               stdinThinking,
		FastMode:               p.Model.FastMode,
		ExplicitEffortDisabled: explicitDisabled,
		EffortSource:           effortSource,
	}

	// Detect custom third-party ANTHROPIC_BASE_URL gateway -> mark billingMode="api" to isolate official subscription snapshots.
	if env != nil {
		if baseURL := strings.TrimSpace(env["ANTHROPIC_BASE_URL"]); baseURL != "" {
			if gw := extractGatewayHost(baseURL); gw != "" {
				state.GatewayHost = gw
			}
			if !isOfficialAnthropicBaseURL(baseURL) {
				state.BillingMode = "api"
			}
		}
	}

	// HostContextHints: read settings.json compaction settings independently of stdin effort
	// (skipped under NormalizeDiskless), plus auto-compact env overrides and official API/version metadata.
	hints := &hud.HostContextHints{
		ClaudeIsOfficialAPI: state.BillingMode != "api" && !strings.Contains(strings.TrimSpace(p.Model.ID), "/"),
		ClaudeVersion:       strings.TrimSpace(p.Version),
	}
	if settingsCache != nil {
		if enabledPtr, win := settingsCache.LookupCompaction(env, p.Model.ID); enabledPtr != nil || win > 0 {
			if enabledPtr != nil && !*enabledPtr {
				hints.AutoCompactDisabled = true
			}
			hints.ClaudeSettingsWindow = win
		}
	}
	if env != nil {
		if isTruthyEnv(env["DISABLE_AUTO_COMPACT"]) || isTruthyEnv(env["DISABLE_COMPACT"]) {
			hints.AutoCompactDisabled = true
		}
		if rawWin := strings.TrimSpace(env["CLAUDE_CODE_AUTO_COMPACT_WINDOW"]); rawWin != "" {
			hints.ClaudeOverrideRaw = rawWin
			if tok, isAuto, ok := parseClaudeAutoCompactWindowString(rawWin); ok && !isAuto {
				hints.ClaudeEnvWindow = tok
			}
		}
		if rawPct := strings.TrimSpace(env["CLAUDE_AUTOCOMPACT_PCT_OVERRIDE"]); rawPct != "" {
			if hints.ClaudeOverrideRaw == "" {
				hints.ClaudeOverrideRaw = rawPct
			}
			if pctVal, err := strconv.Atoi(rawPct); err == nil && pctVal >= 1 && pctVal <= 100 {
				hints.ClaudePctOverride = pctVal
			}
		}
	}
	state.HostContextHints = hints

	// Context window: treat all-zero current_usage identically to null; NEVER back-calc used from pct * limit.
	cw := p.ContextWindow
	var usedTokens int64
	var hasUsed bool
	allZeroCurrentUsage := cw.CurrentUsage != nil &&
		cw.CurrentUsage.InputTokens <= 0 &&
		cw.CurrentUsage.OutputTokens <= 0 &&
		cw.CurrentUsage.CacheCreationInputTokens <= 0 &&
		cw.CurrentUsage.CacheReadInputTokens <= 0
	if cw.CurrentUsage != nil && !allZeroCurrentUsage {
		usedTokens = max(int64(0), cw.CurrentUsage.InputTokens) +
			max(int64(0), cw.CurrentUsage.CacheCreationInputTokens) +
			max(int64(0), cw.CurrentUsage.CacheReadInputTokens)
		hasUsed = true
	}
	var usedPct, hostUsedPct float64
	var hasPct, hasHostUsedPct bool
	pctSource := ""
	if cw.UsedPercentage != nil {
		usedPct = clampPct(*cw.UsedPercentage)
		hostUsedPct = usedPct
		hasPct = true
		hasHostUsedPct = true
		pctSource = "host"
	} else if cw.RemainingPercentage != nil {
		usedPct = clampPct(100 - *cw.RemainingPercentage)
		hostUsedPct = usedPct
		hasPct = true
		hasHostUsedPct = true
		pctSource = "host"
	} else if cw.ContextWindowSize > 0 && hasUsed {
		usedPct = clampPct(float64(usedTokens) * 100 / float64(cw.ContextWindowSize))
		hasPct = true
		pctSource = "derived"
	}
	usedUnknown := !hasUsed && (hasPct || cw.ContextWindowSize > 0)
	limitSource := ""
	if cw.ContextWindowSize > 0 {
		limitSource = "host"
	}
	state.Context = hud.MetricRatio{
		Used:           usedTokens,
		Limit:          cw.ContextWindowSize,
		HasLimit:       cw.ContextWindowSize > 0,
		UsedPct:        usedPct,
		HasPct:         hasPct,
		UsedUnknown:    usedUnknown,
		Unit:           "tokens",
		LimitSource:    limitSource,
		PctSource:      pctSource,
		HostUsedPct:    hostUsedPct,
		HasHostUsedPct: hasHostUsedPct,
		HasHostUsed:    hasUsed,
	}

	// Tokens & Cache (coherent Layer 1 accounting, preserving write-only cache).
	if cw.TotalInputTokens > 0 || cw.TotalOutputTokens > 0 || (cw.CurrentUsage != nil && !allZeroCurrentUsage) {
		uncached := max(int64(0), cw.TotalInputTokens)
		out := max(int64(0), cw.TotalOutputTokens)
		var cr, cwTok int64
		if cw.CurrentUsage != nil && !allZeroCurrentUsage {
			cu := cw.CurrentUsage
			if uncached == 0 && cu.InputTokens > 0 {
				uncached = cu.InputTokens
			}
			if out == 0 && cu.OutputTokens > 0 {
				out = cu.OutputTokens
			}
			cr = max(int64(0), cu.CacheReadInputTokens)
			cwTok = max(int64(0), cu.CacheCreationInputTokens)
		}
		inTotal := uncached + cr + cwTok
		reportedTot := max(int64(0), cw.TotalInputTokens) + max(int64(0), cw.TotalOutputTokens)
		total := max(reportedTot, inTotal+out)
		if total > 0 || cr > 0 || cwTok > 0 {
			ts := &hud.TokenStats{
				UncachedInput:    uncached,
				HasUncachedInput: true,
				Input:            inTotal,
				Output:           out,
				CacheRead:        cr,
				CacheWrite:       cwTok,
				Total:            total,
			}
			if cr > 0 && inTotal > 0 {
				pct := clampPct(float64(cr) * 100 / float64(inTotal))
				ts.CacheHot = true
				ts.CacheRatio = &hud.MetricRatio{
					Used:     cr,
					Limit:    inTotal,
					HasLimit: false,
					UsedPct:  pct,
					HasPct:   true,
				}
			}
			state.Tokens = ts
		}
	}

	// Quotas (rate_limits)
	if len(p.RateLimits) > 0 {
		now := time.Now()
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
			resetAtUnix := b.ResetsAt.UnixSec
			resetSec := b.ResetInSec
			resetSource := ""
			if resetAtUnix > 0 {
				resetSource = "absolute"
				if resetSec <= 0 {
					if d := resetAtUnix - now.Unix(); d > 0 {
						resetSec = d
					}
				}
			} else if resetSec > 0 {
				// Timeless passive relative input: NEVER bake now.Unix()+resetSec into ResetAtUnix.
				resetSource = "relative"
			}
			state.Quotas = append(state.Quotas, hud.QuotaBucket{
				ID:    normalizeQuotaID(k),
				Label: normalizeQuotaID(k),
				Ratio: hud.MetricRatio{
					UsedPct: pct,
					HasPct:  true,
				},
				ResetInSec:  resetSec,
				ResetAtUnix: resetAtUnix,
				ResetSource: resetSource,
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
	if strings.TrimSpace(p) == "" {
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

func isTruthyEnv(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func isOfficialAnthropicBaseURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return true
	}
	return strings.EqualFold(extractGatewayHost(s), "api.anthropic.com")
}

func extractGatewayHost(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(u.Hostname()))
}
