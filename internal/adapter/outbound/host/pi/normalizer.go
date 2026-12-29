package pi

import (
	"encoding/json"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const defaultWidth = 120

// Normalizer adapts Pi session payloads and allowlisted rate-limit headers into CanonicalState.
type Normalizer struct {
	nowFn           func() time.Time
	compactionCache *SettingsCompactionCache
}

// NewNormalizer creates a Pi host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{
		nowFn:           time.Now,
		compactionCache: NewSettingsCompactionCache(),
	}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "pi"
}

type widthProbe struct {
	TerminalWidth int `json:"terminal_width"`
}

// DetectWidth prefers terminal_width from Pi payload, falling back to COLUMNS or 120.
// Known positive widths are never artificially inflated to 20.
func (n *Normalizer) DetectWidth(rawStdin []byte, env map[string]string, horizPadding int) int {
	if len(rawStdin) > 0 {
		var probe widthProbe
		if err := json.Unmarshal(rawStdin, &probe); err == nil && probe.TerminalWidth > 0 {
			w := probe.TerminalWidth - 2*horizPadding
			if w <= 0 {
				return -1
			}
			return w
		}
	}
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

type payload struct {
	SessionID          string `json:"session_id"`
	SessionName        string `json:"session_name"`
	CWD                string `json:"cwd"`
	TerminalWidth      int    `json:"terminal_width"`
	TerminalHeight     int    `json:"terminal_height"`
	Surface            string `json:"surface"`
	HasExtensionStatus bool   `json:"has_extension_status"`
	HostVersion        string `json:"host_version"`
	GitBranch          string `json:"git_branch"`
	DurationSec        int64  `json:"duration_sec"`
	Compactions        int    `json:"compactions"`

	Status *struct {
		State                string `json:"state"`
		PendingConfirmations int    `json:"pending_confirmations"`
		ActiveThinking       bool   `json:"active_thinking"`
		VimMode              string `json:"vim_mode"`
	} `json:"status"`

	Model *struct {
		ID            string `json:"id"`
		DisplayName   string `json:"display_name"`
		Name          string `json:"name"`
		Provider      string `json:"provider"`
		ThinkingLevel string `json:"thinking_level"`
		Effort        string `json:"effort"`
		FastMode      bool   `json:"fast_mode"`
		RouteTag      string `json:"route_tag"`
	} `json:"model"`

	Context *struct {
		UsedTokens     *int64   `json:"used_tokens"`
		MaxTokens      int64    `json:"max_tokens"`
		UsedPercentage *float64 `json:"used_percentage"`
	} `json:"context"`

	Usage *struct {
		InputTokens      int64    `json:"input_tokens"`
		OutputTokens     int64    `json:"output_tokens"`
		ReasoningTokens  int64    `json:"reasoning_tokens"`
		CacheReadTokens  int64    `json:"cache_read_tokens"`
		CacheWriteTokens int64    `json:"cache_write_tokens"`
		TotalTokens      int64    `json:"total_tokens"`
		TurnDelta        int64    `json:"turn_delta"`
		TotalCostUSD     *float64 `json:"total_cost_usd"`
		SpeedTokSec      float64  `json:"speed_tok_sec"`
	} `json:"usage"`

	Tools []struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Target        string `json:"target"`
		Running       bool   `json:"running"`
		StartedAtMs   int64  `json:"started_at_ms"`
		CompletedAtMs int64  `json:"completed_at_ms"`
		DurationMs    int64  `json:"duration_ms"`
		Count         int    `json:"count"`
		HasError      bool   `json:"has_error"`
		IsMCP         bool   `json:"is_mcp"`
		Category      string `json:"category"`
	} `json:"tools"`

	Activity *struct {
		ToolsCompleted  int `json:"tools_completed"`
		MCPCompleted    int `json:"mcp_completed"`
		MCPErrors       int `json:"mcp_errors"`
		AgentsCompleted int `json:"agents_completed"`
	} `json:"activity"`

	MCP *struct {
		ServerCount int      `json:"server_count"`
		ErrorCount  int      `json:"error_count"`
		ServerNames []string `json:"server_names"`
		UsedServers []string `json:"used_servers"`
	} `json:"mcp"`

	RateLimitStatus       int               `json:"rate_limit_status"`
	RateLimitHeaders      map[string]string `json:"rate_limit_headers"`
	RateLimitObservedAtMs int64             `json:"rate_limit_observed_at_ms"`
	GatewayHost           string            `json:"gateway_host"`

	Speed                  *piSpeedPayload                `json:"speed"`
	ModelUsage             map[string]piModelUsagePayload `json:"model_usage"`
	ModelUsageIncomplete   bool                           `json:"model_usage_incomplete"`
	SanitizedIdentifiers   bool                           `json:"sanitized_identifiers"`
	BranchProof            *hud.PiBranchProof             `json:"branch_proof"`
	UsageAccountingVersion int                            `json:"usage_accounting_version"`
	PiMigration            *piMigrationPayload            `json:"pi_migration"`
}

type piMigrationPaidPayload struct {
	H string   `json:"h"`
	M bool     `json:"m"`
	V *[]int64 `json:"v,omitempty"`
}

type piMigrationEntryPayload struct {
	V2   *[]int64                `json:"v2,omitempty"`
	V0   *[]int64                `json:"v0,omitempty"`
	Paid *piMigrationPaidPayload `json:"paid,omitempty"`
}

type piMigrationPayload struct {
	BaseLeafSameAsCurrent bool                               `json:"base_leaf_same_as_current,omitempty"`
	Incomplete            bool                               `json:"incomplete,omitempty"`
	BudgetExceeded        bool                               `json:"budget_exceeded,omitempty"`
	Entries               map[string]piMigrationEntryPayload `json:"entries,omitempty"`
}

type piSpeedPayload struct {
	CurrentTokSec     float64             `json:"currentTokSec"`
	CurrentProvenance hud.SpeedProvenance `json:"currentProvenance"`
	SessionAvgTokSec  float64             `json:"sessionAvgTokSec"`
	SampleCount       int                 `json:"sampleCount"`
	TTFTMs            int64               `json:"ttftMs"`
	TTFTProvenance    hud.SpeedProvenance `json:"ttftProvenance"`
	InFlight          bool                `json:"inFlight"`
	InFlightStartMs   int64               `json:"inFlightStartMs"`
}

type piTokenVectorPayload struct {
	UncachedInput int64 `json:"uncachedInput"`
	Output        int64 `json:"output"`
	CacheRead     int64 `json:"cacheRead"`
	CacheWrite5m  int64 `json:"cacheWrite5m"`
	CacheWrite1h  int64 `json:"cacheWrite1h"`
	// Snake-case fallbacks for forward/external compatibility.
	UncachedInputSn int64 `json:"uncached_input"`
	CacheReadSn     int64 `json:"cache_read"`
	CacheWrite5mSn  int64 `json:"cache_write_5m"`
	CacheWrite1hSn  int64 `json:"cache_write_1h"`
}

func (v piTokenVectorPayload) toDomain() hud.TokenPricingVector {
	uncached := v.UncachedInput
	if uncached == 0 {
		uncached = v.UncachedInputSn
	}
	cacheRead := v.CacheRead
	if cacheRead == 0 {
		cacheRead = v.CacheReadSn
	}
	cw5m := v.CacheWrite5m
	if cw5m == 0 {
		cw5m = v.CacheWrite5mSn
	}
	cw1h := v.CacheWrite1h
	if cw1h == 0 {
		cw1h = v.CacheWrite1hSn
	}
	return hud.TokenPricingVector{
		UncachedInput: maxInt64(0, uncached),
		Output:        maxInt64(0, v.Output),
		CacheRead:     maxInt64(0, cacheRead),
		CacheWrite5m:  maxInt64(0, cw5m),
		CacheWrite1h:  maxInt64(0, cw1h),
	}
}

type piModelUsagePayload struct {
	Normal        piTokenVectorPayload `json:"normal"`
	LongContext   piTokenVectorPayload `json:"longContext"`
	LongContextSn piTokenVectorPayload `json:"long_context"`
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// Normalize translates Pi JSON payload and allowlisted rate-limit headers into CanonicalState.
func (n *Normalizer) Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	return n.normalize(rawStdin, env, true)
}

// NormalizeDiskless translates Pi JSON payload strictly in memory without reading global Pi settings.json.
func (n *Normalizer) NormalizeDiskless(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	return n.normalize(rawStdin, env, false)
}

var _ port.DisklessNormalizer = (*Normalizer)(nil)

func (n *Normalizer) normalize(rawStdin []byte, env map[string]string, allowDisk bool) (hud.CanonicalState, error) {
	nowFn := n.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()

	state := hud.CanonicalState{
		HostID:       n.ID(),
		WidthBudget:  n.DetectWidth(rawStdin, env, 0),
		HeightBudget: parsePositiveEnvInt(env, "LINES"),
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

	// Composite layout surface, height budget (terminal_height > LINES > 0), and extension status.
	state.Surface = strings.ToLower(strings.TrimSpace(p.Surface))
	if p.TerminalHeight > 0 {
		state.HeightBudget = p.TerminalHeight
	}
	state.HasExtensionStatus = p.HasExtensionStatus

	// Workspace (TranscriptPath intentionally omitted for Pi; live telemetry comes from payload).
	// Preserve raw non-empty CWD including legal trailing spaces.
	cwd := ""
	if strings.TrimSpace(p.CWD) != "" {
		cwd = p.CWD
	} else if env != nil && strings.TrimSpace(env["PWD"]) != "" {
		cwd = env["PWD"]
	}
	state.Workspace = hud.WorkspaceInfo{
		CWD:         cwd,
		ProjectName: baseName(cwd),
		SessionID:   strings.TrimSpace(p.SessionID),
	}

	// Status
	if p.Status != nil {
		state.Status = hud.AgentStatus{
			State:          strings.ToLower(strings.TrimSpace(p.Status.State)),
			PendingCount:   p.Status.PendingConfirmations,
			ActiveThinking: p.Status.ActiveThinking,
			VimMode:        shortVimMode(p.Status.VimMode),
		}
	}

	sanitizeModel := func(raw, kind string) string {
		if p.SanitizedIdentifiers {
			return layout.EnsureInternalModelSanitized(raw, kind)
		}
		return layout.SanitizeExternalModelIdentifier(raw, kind)
	}

	// Model
	var rawModelID, rawModelProvider string
	if p.Model != nil {
		rawModelID = strings.TrimSpace(p.Model.ID)
		rawModelProvider = strings.TrimSpace(p.Model.Provider)
		displayName := strings.TrimSpace(p.Model.DisplayName)
		if displayName == "" {
			displayName = strings.TrimSpace(p.Model.Name)
		}
		if displayName == "" {
			displayName = rawModelID
		}
		effort := strings.TrimSpace(p.Model.Effort)
		if effort == "" {
			effort = strings.TrimSpace(p.Model.ThinkingLevel)
		}
		if strings.EqualFold(effort, "off") {
			effort = ""
		}
		state.Model = hud.ModelInfo{
			ID:          sanitizeModel(rawModelID, "model"),
			DisplayName: sanitizeModel(displayName, "model"),
			Provider:    sanitizeModel(rawModelProvider, "provider"),
			Effort:      layout.RedactText(effort),
			Thinking:    layout.RedactText(strings.TrimSpace(p.Model.ThinkingLevel)),
			FastMode:    p.Model.FastMode,
			RouteTag:    layout.RedactText(strings.TrimSpace(p.Model.RouteTag)),
		}
	}

	if allowDisk && env != nil && n.compactionCache != nil {
		state.HostContextHints = n.compactionCache.Lookup(env, rawModelProvider, rawModelID)
	}

	if env != nil {
		if gw := extractGatewayHost(p.GatewayHost, env["ANTHROPIC_BASE_URL"], env["OPENAI_BASE_URL"], env["GEMINI_BASE_URL"], env["OPENROUTER_BASE_URL"]); gw != "" {
			state.GatewayHost = gw
		}
	} else if gw := extractGatewayHost(p.GatewayHost); gw != "" {
		state.GatewayHost = gw
	}

	// Context window (tolerate null tokens/percent right after compaction; NEVER back-calc used from pct * limit).
	if p.Context != nil {
		var used int64
		var hasUsed bool
		if p.Context.UsedTokens != nil && *p.Context.UsedTokens >= 0 {
			used = *p.Context.UsedTokens
			hasUsed = true
		}
		limit := p.Context.MaxTokens
		var usedPct, hostUsedPct float64
		var hasPct, hasHostUsedPct bool
		pctSource := ""
		if p.Context.UsedPercentage != nil && !math.IsNaN(*p.Context.UsedPercentage) && !math.IsInf(*p.Context.UsedPercentage, 0) {
			usedPct = clampPct(*p.Context.UsedPercentage)
			hostUsedPct = usedPct
			hasPct = true
			hasHostUsedPct = true
			pctSource = "host"
		} else if limit > 0 && hasUsed {
			usedPct = clampPct(float64(used) * 100.0 / float64(limit))
			hasPct = true
			pctSource = "derived"
		}
		usedUnknown := !hasUsed && (hasPct || limit > 0)
		limitSource := ""
		if limit > 0 {
			limitSource = "host"
		}
		state.Context = hud.MetricRatio{
			Used:           used,
			Limit:          limit,
			HasLimit:       limit > 0,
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
	}

	// Usage: coherent Layer 1 tokens (normalizing undersized total_tokens upward, preserving write-only cache & reasoning), cache ratio, speed, and cost.
	if p.Usage != nil {
		uncached := maxInt64(0, p.Usage.InputTokens)
		out := maxInt64(0, p.Usage.OutputTokens)
		cr := maxInt64(0, p.Usage.CacheReadTokens)
		cw := maxInt64(0, p.Usage.CacheWriteTokens)
		reasoning := maxInt64(0, p.Usage.ReasoningTokens)
		inTotal := uncached + cr + cw
		dimSum := inTotal + out
		total := maxInt64(maxInt64(0, p.Usage.TotalTokens), dimSum)
		if total > 0 || cr > 0 || cw > 0 || reasoning > 0 || p.Usage.SpeedTokSec > 0 {
			ts := &hud.TokenStats{
				Total:            total,
				UncachedInput:    uncached,
				HasUncachedInput: true,
				Input:            inTotal,
				Output:           out,
				CacheRead:        cr,
				CacheWrite:       cw,
				Reasoning:        reasoning,
				TurnDelta:        p.Usage.TurnDelta,
				SpeedTokSec:      p.Usage.SpeedTokSec,
			}
			if inTotal > 0 && cr > 0 {
				pct := clampPct(float64(cr) * 100.0 / float64(inTotal))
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
		if p.Usage.TotalCostUSD != nil {
			state.Cost = &hud.CostInfo{
				SessionUSD: *p.Usage.TotalCostUSD,
				HasSession: true,
				Source:     "host",
				TrustTier:  3,
			}
		}
	}

	// Unified SpeedInfo (prefers structured payload.speed, falls back cleanly to legacy usage.speed_tok_sec).
	if p.Speed != nil && (p.Speed.CurrentTokSec > 0 || p.Speed.SessionAvgTokSec > 0 || p.Speed.TTFTMs > 0) {
		ttftProv := p.Speed.TTFTProvenance
		if ttftProv == "" {
			if p.Speed.TTFTMs > 0 {
				ttftProv = hud.SpeedProvenanceMeasured
			} else {
				ttftProv = hud.SpeedProvenanceUnavailable
			}
		}
		curProv := p.Speed.CurrentProvenance
		if curProv == "" && p.Speed.CurrentTokSec > 0 {
			curProv = hud.SpeedProvenanceMeasured
		}
		state.Speed = &hud.SpeedInfo{
			CurrentTokSec:     p.Speed.CurrentTokSec,
			CurrentProvenance: curProv,
			SessionAvgTokSec:  p.Speed.SessionAvgTokSec,
			SampleCount:       p.Speed.SampleCount,
			TTFTMs:            p.Speed.TTFTMs,
			TTFTProvenance:    ttftProv,
			InFlight:          p.Speed.InFlight,
			InFlightStartMs:   p.Speed.InFlightStartMs,
		}
		if p.Speed.CurrentTokSec > 0 {
			if state.Tokens == nil {
				state.Tokens = &hud.TokenStats{}
			}
			state.Tokens.SpeedTokSec = p.Speed.CurrentTokSec
		}
	} else if p.Usage != nil && p.Usage.SpeedTokSec > 0 && !math.IsNaN(p.Usage.SpeedTokSec) && !math.IsInf(p.Usage.SpeedTokSec, 0) {
		state.Speed = &hud.SpeedInfo{
			CurrentTokSec:     p.Usage.SpeedTokSec,
			CurrentProvenance: hud.SpeedProvenanceEstimated,
			TTFTMs:            0,
			TTFTProvenance:    hud.SpeedProvenanceUnavailable,
		}
	}

	// 10-dimensional dual-bucket per-model usage from Pi's refreshUsageFromBranch.
	state.ModelUsageIncomplete = p.ModelUsageIncomplete
	if len(p.ModelUsage) > 0 {
		mu := make(map[string]hud.ModelTokenUsage, len(p.ModelUsage))
		for rawModel, entry := range p.ModelUsage {
			m := sanitizeModel(strings.TrimSpace(rawModel), "model")
			if m == "" {
				continue
			}
			normVec := entry.Normal.toDomain()
			lcVec := entry.LongContext.toDomain()
			if lcVec.IsZero() {
				lcVec = entry.LongContextSn.toDomain()
			}
			combined := hud.ModelTokenUsage{
				Normal:      normVec,
				LongContext: lcVec,
			}
			if !combined.IsZero() {
				if prev, ok := mu[m]; ok {
					mu[m] = prev.Add(combined)
				} else {
					mu[m] = combined
				}
			}
		}
		if len(mu) > 0 {
			state.ModelUsage = mu
		}
	}

	// Pi forward/reverse session-tree ancestry proof for CostResolver revision/fork adjudication.
	if p.BranchProof != nil {
		bp := *p.BranchProof
		if len(p.BranchProof.RecentAncestorIDs) > 0 {
			bp.RecentAncestorIDs = append([]string(nil), p.BranchProof.RecentAncestorIDs...)
		}
		state.BranchProof = &bp
	}

	// Pi v2 accounting version & compact pi_migration evidence.
	if p.UsageAccountingVersion > 0 {
		state.PiUsageAccountingVersion = p.UsageAccountingVersion
	}
	if p.PiMigration != nil {
		state.PiMigration = decodePiMigrationPayload(p.PiMigration)
	}

	// Duration
	if p.DurationSec > 0 {
		state.DurationSec = p.DurationSec
	}

	// Tools
	if len(p.Tools) > 0 {
		state.Tools = make([]hud.ToolChip, 0, len(p.Tools))
		for _, t := range p.Tools {
			name := strings.TrimSpace(t.Name)
			if name == "" {
				continue
			}
			isMCP := t.IsMCP
			cat := strings.ToLower(strings.TrimSpace(t.Category))
			lowName := strings.ToLower(name)
			if !isMCP && (strings.HasPrefix(lowName, "mcp__") || strings.HasPrefix(lowName, "mcp_") || lowName == "call_mcp_tool") {
				isMCP = true
			}
			if cat == "" {
				switch {
				case isMCP:
					cat = "mcp"
				case lowName == "agent" || lowName == "task" || lowName == "invoke_subagent":
					cat = "agent"
				default:
					cat = "tool"
				}
			}
			sanitizeToolID := layout.SanitizeExternalToolCallID
			if p.SanitizedIdentifiers {
				sanitizeToolID = layout.EnsureInternalToolCallIDSanitized
			}
			state.Tools = append(state.Tools, hud.ToolChip{
				ID:                sanitizeToolID(t.ID),
				Name:              layout.RedactSensitive(name),
				Target:            layout.RedactSensitive(t.Target),
				Running:           t.Running,
				DurationMs:        t.DurationMs,
				StartedAtUnixMs:   t.StartedAtMs,
				CompletedAtUnixMs: t.CompletedAtMs,
				Count:             t.Count,
				HasError:          t.HasError,
				IsMCP:             isMCP,
				Category:          cat,
			})
		}
	}

	// Session-lifetime mutually-exclusive activity summary from Pi.
	if p.Activity != nil && (p.Activity.ToolsCompleted > 0 || p.Activity.MCPCompleted > 0 || p.Activity.MCPErrors > 0 || p.Activity.AgentsCompleted > 0) {
		state.Activity = &hud.ActivitySummary{
			ToolsCompleted:  p.Activity.ToolsCompleted,
			MCPCompleted:    p.Activity.MCPCompleted,
			MCPErrors:       p.Activity.MCPErrors,
			AgentsCompleted: p.Activity.AgentsCompleted,
		}
	}

	// MCP (host-authoritative read-only servers/names/used list from pi.getMcpServers() & tool lifecycle)
	if p.MCP != nil {
		cfgNames := sanitizePiMCPServerNames(p.MCP.ServerNames)
		usedNames := sanitizePiMCPServerNames(p.MCP.UsedServers)
		if p.MCP.ServerCount > 0 || p.MCP.ErrorCount > 0 || len(cfgNames) > 0 || len(usedNames) > 0 {
			srvCount := p.MCP.ServerCount
			if srvCount == 0 && len(cfgNames) > 0 {
				srvCount = len(cfgNames)
			}
			state.MCP = &hud.MCPInfo{
				ServerCount:       srvCount,
				ErrorCount:        p.MCP.ErrorCount,
				ConfiguredServers: cfgNames,
				UsedServers:       usedNames,
			}
		}
	}

	// Inline Git branch fallback (overridden by GitCollector when active)
	if branch := strings.TrimSpace(p.GitBranch); branch != "" {
		state.Git = &hud.GitInfo{Branch: branch}
	}

	// Session metadata
	title := strings.TrimSpace(p.SessionName)
	ver := strings.TrimSpace(p.HostVersion)
	if title != "" || ver != "" || p.Compactions > 0 {
		state.Session = &hud.SessionMeta{
			Title:       title,
			HostVersion: ver,
			Compactions: p.Compactions,
		}
	}

	// Rate-limit headers -> normalized Quotas by explicit family precedence, anchored to
	// rate_limit_observed_at_ms when provided so UI redraws never renew TTL or drift ResetAtUnix.
	if len(p.RateLimitHeaders) > 0 || p.RateLimitStatus == 429 {
		obsTime := now
		hasTrustedObs := false
		if p.RateLimitObservedAtMs > 0 {
			obsTime = time.UnixMilli(p.RateLimitObservedAtMs).UTC()
			state.QuotaObservedAtUnix = obsTime.Unix()
			hasTrustedObs = true
		}
		quotas := parseRateLimitHeaders(p.RateLimitHeaders, p.RateLimitStatus, obsTime)
		for i := range quotas {
			if quotas[i].ResetAtUnix == 0 && quotas[i].ResetInSec > 0 && hasTrustedObs {
				quotas[i].ResetAtUnix = obsTime.UTC().Unix() + quotas[i].ResetInSec
			}
		}
		state.Quotas = quotas
	}

	return state, nil
}

// parseRateLimitHeaders parses allowlisted rate-limit headers by explicit family precedence:
//  1. Anthropic unified windows (0..1 fraction scale)
//  2. Codex primary/secondary windows (0..100 percentage scale)
//  3. Generic x-ratelimit-* / legacy anthropic-ratelimit-{requests,tokens}-*
//  4. retry-after supplements missing ResetInSec, or synthesizes a 100% bucket ONLY on HTTP 429.
func parseRateLimitHeaders(rawHeaders map[string]string, status int, now time.Time) []hud.QuotaBucket {
	h := make(map[string]string, len(rawHeaders))
	for k, v := range rawHeaders {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk != "" {
			h[lk] = strings.TrimSpace(v)
		}
	}

	var quotas []hud.QuotaBucket

	// Family 1: Anthropic unified windows (strictly 0..1 fraction).
	if b, ok := parseAnthropicUnifiedBucket(h, "5h", "anthropic-ratelimit-unified-5h-utilization", "anthropic-ratelimit-unified-5h-reset", now); ok {
		quotas = append(quotas, b)
	}
	if b, ok := parseAnthropicUnifiedBucket(h, "7d", "anthropic-ratelimit-unified-7d-utilization", "anthropic-ratelimit-unified-7d-reset", now); ok {
		quotas = append(quotas, b)
	}

	// Family 2: Codex primary/secondary windows (strictly 0..100 percent).
	if len(quotas) == 0 {
		if b, ok := parseCodexBucket(h, "5h", "x-codex-primary-used-percent", "x-codex-primary-reset-after-seconds", "x-codex-primary-reset-at", now); ok {
			quotas = append(quotas, b)
		}
		if b, ok := parseCodexBucket(h, "7d", "x-codex-secondary-used-percent", "x-codex-secondary-reset-after-seconds", "x-codex-secondary-reset-at", now); ok {
			quotas = append(quotas, b)
		}
	}

	// Family 3: Generic x-ratelimit-* / legacy anthropic-ratelimit-{requests,tokens}-*.
	if len(quotas) == 0 {
		if b, ok := parseRemainingLimitBucket(h, "req",
			[]string{"x-ratelimit-limit-requests", "anthropic-ratelimit-requests-limit"},
			[]string{"x-ratelimit-remaining-requests", "anthropic-ratelimit-requests-remaining"},
			[]string{"x-ratelimit-reset-requests", "anthropic-ratelimit-requests-reset"},
			now,
		); ok {
			quotas = append(quotas, b)
		}
		if b, ok := parseRemainingLimitBucket(h, "tok",
			[]string{"x-ratelimit-limit-tokens", "anthropic-ratelimit-tokens-limit"},
			[]string{"x-ratelimit-remaining-tokens", "anthropic-ratelimit-tokens-remaining"},
			[]string{"x-ratelimit-reset-tokens", "anthropic-ratelimit-tokens-reset"},
			now,
		); ok {
			quotas = append(quotas, b)
		}
	}

	// Supplement / 429 fallback: retry-after.
	retrySec, retryAbs, retrySrc := parseRetryAfterMeta(h["retry-after"], now)
	if retrySec > 0 || retryAbs > 0 {
		if len(quotas) > 0 {
			for i := range quotas {
				if quotas[i].ResetInSec <= 0 && quotas[i].ResetAtUnix <= 0 {
					quotas[i].ResetInSec = retrySec
					quotas[i].ResetAtUnix = retryAbs
					quotas[i].ResetSource = retrySrc
				}
			}
		} else if status == 429 {
			quotas = append(quotas, hud.QuotaBucket{
				ID:    "limit",
				Label: "limit",
				Ratio: hud.MetricRatio{
					UsedPct: 100,
					HasPct:  true,
				},
				ResetInSec:  retrySec,
				ResetAtUnix: retryAbs,
				ResetSource: retrySrc,
			})
		}
	}

	return quotas
}

func parseAnthropicUnifiedBucket(h map[string]string, id, utilKey, resetKey string, now time.Time) (hud.QuotaBucket, bool) {
	raw, ok := h[utilKey]
	if !ok || raw == "" {
		return hud.QuotaBucket{}, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return hud.QuotaBucket{}, false
	}
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	resetSec, resetAbs, resetSrc := parseResetValueMeta(h[resetKey], now)
	return hud.QuotaBucket{
		ID:    id,
		Label: id,
		Ratio: hud.MetricRatio{
			UsedPct: clampPct(v * 100.0),
			HasPct:  true,
		},
		ResetInSec:  resetSec,
		ResetAtUnix: resetAbs,
		ResetSource: resetSrc,
	}, true
}

func parseCodexBucket(h map[string]string, id, pctKey, resetAfterKey, resetAtKey string, now time.Time) (hud.QuotaBucket, bool) {
	raw, ok := h[pctKey]
	if !ok || raw == "" {
		return hud.QuotaBucket{}, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return hud.QuotaBucket{}, false
	}
	resetSec, resetAbs, resetSrc := parseResetValueMeta(h[resetAtKey], now)
	if resetAbs == 0 && resetSec <= 0 {
		resetSec, resetAbs, resetSrc = parseResetValueMeta(h[resetAfterKey], now)
	}
	return hud.QuotaBucket{
		ID:    id,
		Label: id,
		Ratio: hud.MetricRatio{
			UsedPct: clampPct(v),
			HasPct:  true,
		},
		ResetInSec:  resetSec,
		ResetAtUnix: resetAbs,
		ResetSource: resetSrc,
	}, true
}

func parseRemainingLimitBucket(h map[string]string, id string, limitKeys, remKeys, resetKeys []string, now time.Time) (hud.QuotaBucket, bool) {
	limitStr := firstHeader(h, limitKeys)
	remStr := firstHeader(h, remKeys)
	if limitStr == "" || remStr == "" {
		return hud.QuotaBucket{}, false
	}
	limit, err1 := strconv.ParseFloat(limitStr, 64)
	rem, err2 := strconv.ParseFloat(remStr, 64)
	if err1 != nil || err2 != nil || limit <= 0 || rem < 0 || math.IsNaN(limit) || math.IsNaN(rem) {
		return hud.QuotaBucket{}, false
	}
	used := limit - rem
	if used < 0 {
		used = 0
	}
	pct := clampPct((used / limit) * 100.0)
	resetSec, resetAbs, resetSrc := parseResetValueMeta(firstHeader(h, resetKeys), now)
	return hud.QuotaBucket{
		ID:    id,
		Label: id,
		Ratio: hud.MetricRatio{
			UsedPct: pct,
			HasPct:  true,
		},
		ResetInSec:  resetSec,
		ResetAtUnix: resetAbs,
		ResetSource: resetSrc,
	}, true
}

func firstHeader(h map[string]string, keys []string) string {
	for _, k := range keys {
		if v := h[k]; v != "" {
			return v
		}
	}
	return ""
}

// parseResetValueMeta parses duration strings ("1m30s"), numeric seconds ("600"),
// Unix epoch timestamps (> 1e9), or RFC3339 timestamps into (resetInSec, resetAtUnix, resetSource).
func parseResetValueMeta(raw string, now time.Time) (resetInSec int64, resetAtUnix int64, resetSource string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, ""
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
		if f <= 0 {
			return 0, 0, ""
		}
		if f > 1_000_000_000 {
			sec := int64(f)
			if f > 1_000_000_000_000 {
				sec = int64(f / 1000)
			}
			var rem int64
			if d := time.Unix(sec, 0).Sub(now); d > 0 {
				rem = int64(math.Round(d.Seconds()))
			}
			return rem, sec, "absolute"
		}
		return int64(math.Round(f)), 0, "relative"
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return int64(math.Round(d.Seconds())), 0, "relative"
	}
	if ts, err := time.ParseInLocation(time.RFC3339, s, time.UTC); err == nil {
		var rem int64
		if d := ts.Sub(now); d > 0 {
			rem = int64(math.Round(d.Seconds()))
		}
		return rem, ts.Unix(), "absolute"
	}
	return 0, 0, ""
}

func parseRetryAfterMeta(raw string, now time.Time) (resetInSec int64, resetAtUnix int64, resetSource string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, ""
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		return n, 0, "relative"
	}
	for _, layout := range []string{time.RFC1123, time.RFC1123Z, time.RFC850, time.ANSIC} {
		if ts, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			var rem int64
			if d := ts.Sub(now); d > 0 {
				rem = int64(math.Round(d.Seconds()))
			}
			return rem, ts.Unix(), "absolute"
		}
	}
	return 0, 0, ""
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

func parsePositiveEnvInt(env map[string]string, key string) int {
	if env == nil {
		return 0
	}
	raw := strings.TrimSpace(env[key])
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return n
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

func isLowerHexLen(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func decode10IntTuple(ptr *[]int64) (hud.ModelTokenUsage, bool) {
	if ptr == nil || len(*ptr) != 10 {
		return hud.ModelTokenUsage{}, false
	}
	t := *ptr
	for i := 0; i < 10; i++ {
		if t[i] < 0 {
			return hud.ModelTokenUsage{}, false
		}
	}
	return hud.ModelTokenUsage{
		Normal: hud.TokenPricingVector{
			UncachedInput: t[0],
			Output:        t[1],
			CacheRead:     t[2],
			CacheWrite5m:  t[3],
			CacheWrite1h:  t[4],
		},
		LongContext: hud.TokenPricingVector{
			UncachedInput: t[5],
			Output:        t[6],
			CacheRead:     t[7],
			CacheWrite5m:  t[8],
			CacheWrite1h:  t[9],
		},
	}, true
}

func decodePiMigrationPayload(p *piMigrationPayload) *hud.PiMigrationEvidence {
	ev := &hud.PiMigrationEvidence{
		BaseLeafSameAsCurrent: p.BaseLeafSameAsCurrent,
		Incomplete:            p.Incomplete,
		BudgetExceeded:        p.BudgetExceeded,
	}
	if len(p.Entries) == 0 {
		return ev
	}
	entries := make(map[string]hud.PiMigrationEntry, len(p.Entries))
	for rawKH, rawEnt := range p.Entries {
		kh := strings.ToLower(strings.TrimSpace(rawKH))
		if !isLowerHexLen(kh, 24) {
			ev.Incomplete = true
			continue
		}
		var ent hud.PiMigrationEntry
		if rawEnt.V2 != nil {
			u, ok := decode10IntTuple(rawEnt.V2)
			if !ok {
				ev.Incomplete = true
				continue
			}
			ent.V2Base = u
		}
		if rawEnt.V0 != nil {
			u, ok := decode10IntTuple(rawEnt.V0)
			if !ok {
				ev.Incomplete = true
				continue
			}
			ent.LegacyV0 = u
			ent.HasExplicitLegacyV0 = true
		} else {
			ent.LegacyV0 = ent.V2Base
		}
		if rawEnt.Paid != nil {
			h := strings.ToLower(strings.TrimSpace(rawEnt.Paid.H))
			if !isLowerHexLen(h, 16) {
				ev.Incomplete = true
				continue
			}
			paid := &hud.PiPaidPrefixResolution{
				TargetLegacyV0Hash: h,
				Matched:            rawEnt.Paid.M,
			}
			if rawEnt.Paid.M {
				u, ok := decode10IntTuple(rawEnt.Paid.V)
				if !ok {
					ev.Incomplete = true
					continue
				}
				paid.PaidV2 = u
			}
			ent.PaidPrefix = paid
		}
		entries[kh] = ent
	}
	if len(entries) > 0 {
		ev.EntriesByKeyHash = entries
	}
	return ev
}

func sanitizePiMCPServerNames(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	const maxNames = 16
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, min(len(raw), maxNames))
	for _, item := range raw {
		s := layout.RedactMCPServerName(item)
		if s == "" || strings.EqualFold(s, "agent-hud") {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
		if len(out) >= maxNames {
			break
		}
	}
	return out
}
