package hud

import (
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// HostContextHints carries normalized, host-specific auto-compaction settings and hints
// used by pure-domain ReconcileContextBudget (never serialized directly).
type HostContextHints struct {
	AutoCompactDisabled        bool
	ClaudeEnvWindow            int64 // positive <100k clamped to 100k; supports K/M decimal suffix
	ClaudeSettingsWindow       int64 // modelSettings > top-level in user settings.json ("auto" clears top-level), clamped >=100k
	ClaudePctOverride          int   // 1..100 when valid, 0 = unset
	ClaudeOverrideRaw          string
	ClaudeIsOfficialAPI        bool   // true when BillingMode != "api" and no "/" gateway prefix
	ClaudeVersion              string // from stdin payload.version (used for >= 2.1.334 400K eligibility)
	PiReserveTokens            *int64 // non-nil ONLY when valid non-negative safe int reserveTokens explicitly present (allows explicit 0)
	PiHasExplicitReserve       bool   // false when only compaction.enabled is set without reserveTokens
	PiInvalidCompactionSetting bool   // true ONLY for inputs where Pi 1.12.0 getCompactionSettings throws
	PiProjectTrusted           bool
	CodexConfigWindow          int64 // config.toml model_context_window (raw physical)
	CodexAutoCompactLimit      int64 // config.toml model_auto_compact_token_limit
	CodexWindowIsUsable        bool  // true when host/rollout window is Codex usable_context_window
	AgyOverrideRaw             string
}

// AgyDBTelemetry holds read-only numeric and sanitized conversation metrics extracted from
// Antigravity CLI conversations/<convId>.db (never serialized directly).
type AgyDBTelemetry struct {
	Available               bool
	DBReadFailed            bool
	ScanChangeSig           string // validated pre/post snapshot signature for SWR publication
	PhysicalRowCount        int64
	MaxSQLIdx               int64
	UsableGenCount          int64
	LatestUsableGenIdx      int64
	CtxUsed                 int64
	CtxMax                  int64
	ProviderInputTokens     int64
	LastModelName           string // sanitized via SanitizeExternalModelIdentifier
	LastModelFamily         string
	LastResponseModelFamily string `json:"lastResponseModelFamily,omitempty"`
	LastModelRedacted       bool   `json:"lastModelRedacted,omitempty"`
	PreEvaluatedSwitched    *bool  `json:"-"`
	IsOrchestrator          bool
	PlannerLimit            int64
	ExecutorLimit           int64
	ActiveRole              string // "planner" | "executor" | ""
	CompactionActive        bool
	CompactionCount         int
	CompactionSummaryEst    int64
	PreCompactionIn         int64
	PreCompactionUsed       int64
	TokenBreakdown          *ContextTokenBreakdown
	Speed                   *SpeedInfo // nil if neither throughput nor TTFT is eligible
	HasMeasuredThroughput   bool       // independent of TTFT eligibility
	MeasuredTTFTMs          int64
	HasMeasuredTTFT         bool // allows merging DB TTFT with Hook throughput when output==0
	CumulativeReasoning     int64
	CumulativeUncached      int64
	CumulativeCacheRead     int64
	CumulativeCacheWrite    int64
	CumulativeOutput        int64
}

// SanitizedHostBudgetHints persists redacted host hints inside ContextSourceEvidence for
// lossless bidirectional autoCompact <-> physical reprojection in agent-hud -p without original env.
type SanitizedHostBudgetHints struct {
	AutoCompactDisabled        bool   `json:"autoCompactDisabled,omitempty"`
	ClaudeExplicitWindow       int64  `json:"claudeExplicitWindow,omitempty"`
	ClaudeExplicitSource       string `json:"claudeExplicitSource,omitempty"` // "claude_env" | "claude_settings" | ""
	ClaudePctOverride          int    `json:"claudePctOverride,omitempty"`
	ClaudeIsOfficialAPI        bool   `json:"claudeIsOfficialApi,omitempty"`
	ClaudeVersion              string `json:"claudeVersion,omitempty"`
	PiReserveTokens            *int64 `json:"piReserveTokens,omitempty"`
	PiHasExplicitReserve       bool   `json:"piHasExplicitReserve,omitempty"`
	PiInvalidCompactionSetting bool   `json:"piInvalidCompactionSetting,omitempty"`
	CodexConfigWindow          int64  `json:"codexConfigWindow,omitempty"`
	CodexAutoCompactLimit      int64  `json:"codexAutoCompactLimit,omitempty"`
	CodexWindowIsUsable        bool   `json:"codexWindowIsUsable,omitempty"`
	AgyOverrideRaw             string `json:"agyOverrideRaw,omitempty"`
	AgyDBAvailable             bool   `json:"agyDbAvailable,omitempty"`
	AgyDBUsableGenCount        int64  `json:"agyDbUsableGenCount,omitempty"`
	AgyDBCtxUsed               int64  `json:"agyDbCtxUsed,omitempty"`
	AgyDBCtxMax                int64  `json:"agyDbCtxMax,omitempty"`
	AgyDBProviderInput         int64  `json:"agyDbProviderInput,omitempty"`
	AgyDBModelSwitched         bool   `json:"agyDbModelSwitched,omitempty"`
	AgyDBCompactedActive       bool   `json:"agyDbCompactedActive,omitempty"`
	AgyDBCompactionEst         int64  `json:"agyDbCompactionEst,omitempty"`
	AgyDBIsOrchestrator        bool   `json:"agyDbIsOrchestrator,omitempty"`
}

// ContextSourceEvidence stores versioned raw evidence supporting offline bidirectional reprojection
// and Codex rollout full-prefix continuity checks in InspectService.
type ContextSourceEvidence struct {
	SchemaVersion           int                       `json:"schemaVersion"` // 1
	ModelID                 string                    `json:"modelId,omitempty"`
	HostUsed                int64                     `json:"hostUsed,omitempty"`
	HasHostUsed             bool                      `json:"hasHostUsed,omitempty"`
	TranscriptUsed          int64                     `json:"-"`
	TranscriptModelFamily   string                    `json:"-"`
	ProvenanceVersion       int                       `json:"-"`
	HostLimit               int64                     `json:"hostLimit,omitempty"`
	HostLimitSource         string                    `json:"hostLimitSource,omitempty"`
	HostUsedPct             float64                   `json:"hostUsedPct,omitempty"`
	HasHostUsedPct          bool                      `json:"hasHostUsedPct,omitempty"`
	CatalogRawLimit         int64                     `json:"catalogRawLimit,omitempty"`
	ObservedUsed            int64                     `json:"observedUsed,omitempty"`
	ObservedEstimated       bool                      `json:"observedEstimated,omitempty"`
	RolloutUsed             int64                     `json:"rolloutUsed,omitempty"`
	RolloutLimit            int64                     `json:"rolloutLimit,omitempty"`
	RolloutEstimated        bool                      `json:"rolloutEstimated,omitempty"`
	RolloutModel            string                    `json:"rolloutModel,omitempty"`
	RolloutCompactions      int                       `json:"rolloutCompactions,omitempty"`
	RolloutOffset           int64                     `json:"rolloutOffset,omitempty"`
	RolloutSourceGen        uint64                    `json:"rolloutSourceGen,omitempty"`
	RolloutPrefixFullSHA256 string                    `json:"rolloutPrefixFullSha256,omitempty"`
	Hints                   *SanitizedHostBudgetHints `json:"hints,omitempty"`
}

// OrchestratorContextInfo captures dual-role planner/executor limits for Antigravity Orchestrator.
type OrchestratorContextInfo struct {
	PlannerLimit  int64  `json:"plannerLimit,omitempty"`
	ExecutorLimit int64  `json:"executorLimit,omitempty"`
	ActiveRole    string `json:"activeRole,omitempty"` // "planner" | "executor" | ""
}

// ContextTokenBreakdown holds Layer 2 exact 10-category token breakdown from Agy conversation DB.
type ContextTokenBreakdown struct {
	Source        string `json:"source,omitempty"` // "agy_db"
	System        int64  `json:"system,omitempty"`
	Tools         int64  `json:"tools,omitempty"`
	MCP           int64  `json:"mcp,omitempty"`
	Rules         int64  `json:"rules,omitempty"`
	Skills        int64  `json:"skills,omitempty"`
	Subagents     int64  `json:"subagents,omitempty"`
	Messages      int64  `json:"messages,omitempty"`
	Workflows     int64  `json:"workflows,omitempty"`
	Plugins       int64  `json:"plugins,omitempty"`
	Flows         int64  `json:"flows,omitempty"`
	FixedOverhead int64  `json:"fixedOverhead,omitempty"`
	Total         int64  `json:"total,omitempty"`
}

// ContextDiagnostics holds full context budget reconciliation diagnostics exposed in agent-hud -p.
type ContextDiagnostics struct {
	BudgetMode              string                   `json:"budgetMode,omitempty"` // "autoCompact" | "physical"
	PhysicalLimit           int64                    `json:"physicalLimit,omitempty"`
	PhysicalLimitSource     string                   `json:"physicalLimitSource,omitempty"` // "override" | "host" | "host_usable" | "provisional" | "model_tag" | "catalog" | "builtin" | ""
	EffectiveLimit          int64                    `json:"effectiveLimit,omitempty"`
	EffectiveLimitSource    string                   `json:"effectiveLimitSource,omitempty"` // "override" | "host" | "host_usable" | "agy_db" | "agy_db_orchestrator" | "agy_override" | "claude_env" | "claude_settings" | "claude_default" | "pi_settings" | "pi_default" | "pi_oversized_reserve" | "pi_invalid_settings" | "codex_config" | "codex_default" | "disabled" | "unknown"
	CompactTriggerTokens    int64                    `json:"compactTriggerTokens,omitempty"`
	CompactTriggerEstimated bool                     `json:"compactTriggerEstimated,omitempty"` // true when derived from documented ~33K Claude buffer heuristic
	AutoCompactDisabled     bool                     `json:"autoCompactDisabled,omitempty"`
	OverrideRaw             string                   `json:"overrideRaw,omitempty"`
	ReconcileState          string                   `json:"reconcileState,omitempty"` // "authoritative" | "override" | "compacted_estimated" | "compacted_unknown" | "stdin_pct_only" | "physical_mode" | "display_fallback" | "degraded"
	CompactedActive         bool                     `json:"compactedActive,omitempty"`
	CompactionEstimatedUsed int64                    `json:"compactionEstimatedUsed,omitempty"`
	ObservedUsed            int64                    `json:"observedUsed,omitempty"`
	ProviderInputTokens     int64                    `json:"providerInputTokens,omitempty"`
	Orchestrator            *OrchestratorContextInfo `json:"orchestrator,omitempty"`
	TokenBreakdown          *ContextTokenBreakdown   `json:"tokenBreakdown,omitempty"`
	Evidence                *ContextSourceEvidence   `json:"evidence,omitempty"`
}

// ContextReconcileInput bundles all pure-domain inputs for ReconcileContextBudget.
type ContextReconcileInput struct {
	HostID              string
	BudgetMode          string // "autoCompact" | "physical"
	ActiveModelID       string
	ActiveModelDisplay  string
	Current             MetricRatio
	PhysicalLimit       int64
	PhysicalLimitSource string
	CatalogRawLimit     int64
	AgyLocalDbEnabled   bool
	Hints               *HostContextHints
	AgyDB               *AgyDBTelemetry
}

// CloneHostContextHints returns a deep copy of HostContextHints.
func CloneHostContextHints(in *HostContextHints) *HostContextHints {
	if in == nil {
		return nil
	}
	cp := *in
	if in.PiReserveTokens != nil {
		v := *in.PiReserveTokens
		cp.PiReserveTokens = &v
	}
	return &cp
}

// CloneContextTokenBreakdown returns a deep copy of ContextTokenBreakdown.
func CloneContextTokenBreakdown(in *ContextTokenBreakdown) *ContextTokenBreakdown {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

// CloneOrchestratorContextInfo returns a deep copy of OrchestratorContextInfo.
func CloneOrchestratorContextInfo(in *OrchestratorContextInfo) *OrchestratorContextInfo {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

// CloneAgyDBTelemetry returns a deep copy of AgyDBTelemetry.
func CloneAgyDBTelemetry(in *AgyDBTelemetry) *AgyDBTelemetry {
	if in == nil {
		return nil
	}
	cp := *in
	cp.TokenBreakdown = CloneContextTokenBreakdown(in.TokenBreakdown)
	if in.Speed != nil {
		sp := *in.Speed
		cp.Speed = &sp
	}
	if in.PreEvaluatedSwitched != nil {
		sw := *in.PreEvaluatedSwitched
		cp.PreEvaluatedSwitched = &sw
	}
	return &cp
}

// CloneContextSourceEvidence returns a deep copy of ContextSourceEvidence.
func CloneContextSourceEvidence(in *ContextSourceEvidence) *ContextSourceEvidence {
	if in == nil {
		return nil
	}
	cp := *in
	if in.Hints != nil {
		h := *in.Hints
		if in.Hints.PiReserveTokens != nil {
			v := *in.Hints.PiReserveTokens
			h.PiReserveTokens = &v
		}
		cp.Hints = &h
	}
	return &cp
}

// CloneContextDiagnostics returns a deep copy of ContextDiagnostics.
func CloneContextDiagnostics(in *ContextDiagnostics) *ContextDiagnostics {
	if in == nil {
		return nil
	}
	cp := *in
	cp.Orchestrator = CloneOrchestratorContextInfo(in.Orchestrator)
	cp.TokenBreakdown = CloneContextTokenBreakdown(in.TokenBreakdown)
	cp.Evidence = CloneContextSourceEvidence(in.Evidence)
	return &cp
}

func parseModelTagContextWindow(modelID string) int64 {
	raw := strings.ToLower(strings.TrimSpace(modelID))
	if raw == "" {
		return 0
	}
	switch {
	case strings.Contains(raw, "[2m]") || strings.Contains(raw, "(2m)") || strings.HasSuffix(raw, "-2m") || strings.HasSuffix(raw, ":2m"):
		return 2_000_000
	case strings.Contains(raw, "[1m]") || strings.Contains(raw, "(1m)") || strings.HasSuffix(raw, "-1m") || strings.HasSuffix(raw, ":1m"):
		return 1_000_000
	case strings.Contains(raw, "[200k]") || strings.Contains(raw, "(200k)") || strings.HasSuffix(raw, "-200k") || strings.HasSuffix(raw, ":200k"):
		return 200_000
	case strings.Contains(raw, "[128k]") || strings.Contains(raw, "(128k)") || strings.HasSuffix(raw, "-128k") || strings.HasSuffix(raw, ":128k"):
		return 128_000
	default:
		return 0
	}
}

// ResolvePhysicalContextWindow resolves the physical model context window decoupled from cost.enabled:
// override > configuredPhysical ("host") > non-usable host > model_tag > catalog > host_usable > builtin.
// Preserves the source-sensitive provisional 512k guard so coarse builtin estimates never shrink
// a provisional window even when usedTokens < builtin.
func ResolvePhysicalContextWindow(
	overrideLimit, configuredPhysicalLimit, hostLimit int64,
	hostLimitSource string,
	hostLimitIsUsable bool,
	modelID string,
	catalogLimit, usedTokens int64,
	usedUnknown bool,
) (int64, string) {
	if overrideLimit > 0 {
		return overrideLimit, "override"
	}
	if configuredPhysicalLimit > 0 {
		return configuredPhysicalLimit, "host"
	}

	isUsable := hostLimitIsUsable || hostLimitSource == "host_usable"
	isProvisional := hostLimit > 0 && hostLimitSource == "provisional"

	if !isUsable && !isProvisional && hostLimit > 0 && (hostLimitSource == "" || hostLimitSource == "host") {
		return hostLimit, "host"
	}

	var candLim int64
	var candSrc string
	switch {
	case parseModelTagContextWindow(modelID) > 0:
		candLim = parseModelTagContextWindow(modelID)
		candSrc = "model_tag"
	case catalogLimit > 0:
		candLim = catalogLimit
		candSrc = "catalog"
	case isUsable && hostLimit > 0:
		candLim = hostLimit
		candSrc = "host_usable"
	case DefaultContextWindow(modelID) > 0:
		candLim = DefaultContextWindow(modelID)
		candSrc = "builtin"
	}

	if isProvisional {
		if candLim <= 0 {
			return hostLimit, "provisional"
		}
		if candSrc == "builtin" {
			if candLim > hostLimit {
				return candLim, candSrc
			}
			return hostLimit, "provisional"
		}
		if !usedUnknown && usedTokens > 0 && candLim < usedTokens {
			return hostLimit, "provisional"
		}
		return candLim, candSrc
	}

	if candLim > 0 {
		return candLim, candSrc
	}
	if hostLimit > 0 && hostLimitSource != "" {
		return hostLimit, hostLimitSource
	}
	return 0, ""
}

// IsClaudeNative400kEligibleModel reports whether modelID and claudeVersion qualify for
// Anthropic's documented native 1M -> 400K default auto-compaction window:
//   - Fable series (claude-fable*)
//   - Sonnet 5+ (claude-sonnet-5+, major >= 5)
//   - Haiku 5.5+ (claude-haiku-5-5+, major > 5 or 5.minor >= 5)
//   - Opus 4.7+ (claude-opus-4-7+, major >= 5 or 4.minor >= 7)
//
// Explicitly excludes claude-opus-4-6*, claude-sonnet-4-6*, earlier generations, gateway prefixes
// containing "/", unknown/custom models, and Claude Code versions < 2.1.334.
func IsClaudeNative400kEligibleModel(modelID, claudeVersion string) bool {
	if ver := strings.TrimSpace(claudeVersion); ver != "" {
		if maj, min, pat, ok := parseSemver3(ver); ok {
			if maj < 2 || (maj == 2 && min < 1) || (maj == 2 && min == 1 && pat < 334) {
				return false
			}
		}
	}

	raw := strings.ToLower(strings.TrimSpace(modelID))
	if raw == "" || strings.Contains(raw, "/") {
		return false
	}

	// Strip bracketed/parenthesized suffixes like "[1m]" or "(1m)" and "-1m" / ":1m".
	if idx := strings.IndexAny(raw, "[("); idx >= 0 {
		raw = raw[:idx]
	}
	raw = strings.TrimSpace(raw)
	raw = strings.TrimSuffix(raw, ":1m")
	raw = strings.TrimSuffix(raw, "-1m")
	raw = strings.ReplaceAll(raw, "_", "-")
	raw = strings.Trim(raw, "- ")

	if raw == "claude-fable" || strings.HasPrefix(raw, "claude-fable-") {
		return true
	}

	if rest, ok := strings.CutPrefix(raw, "claude-sonnet-"); ok {
		maj, _, _, hasMaj := parseClaudeModelMajMin(rest)
		return hasMaj && maj >= 5
	}
	if rest, ok := strings.CutPrefix(raw, "claude-haiku-"); ok {
		maj, min, hasMin, hasMaj := parseClaudeModelMajMin(rest)
		if !hasMaj {
			return false
		}
		return maj > 5 || (maj == 5 && hasMin && min >= 5)
	}
	if rest, ok := strings.CutPrefix(raw, "claude-opus-"); ok {
		maj, min, hasMin, hasMaj := parseClaudeModelMajMin(rest)
		if !hasMaj {
			return false
		}
		return maj >= 5 || (maj == 4 && hasMin && min >= 7)
	}

	return false
}

func parseSemver3(raw string) (maj, min, pat int, ok bool) {
	s := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(raw), "v"), "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return 0, 0, 0, false
	}
	a, err := strconv.Atoi(parts[0])
	if err != nil || a < 0 {
		return 0, 0, 0, false
	}
	b, err := strconv.Atoi(parts[1])
	if err != nil || b < 0 {
		return 0, 0, 0, false
	}
	c := 0
	if len(parts) >= 3 && parts[2] != "" {
		c, err = strconv.Atoi(parts[2])
		if err != nil || c < 0 {
			return 0, 0, 0, false
		}
	}
	return a, b, c, true
}

func parseClaudeModelMajMin(rest string) (maj, min int, hasMin, hasMaj bool) {
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 || i > 3 {
		return 0, 0, false, false
	}
	m, err := strconv.Atoi(rest[:i])
	if err != nil {
		return 0, 0, false, false
	}
	if i == len(rest) {
		return m, 0, false, true
	}
	sep := rest[i]
	if sep != '-' && sep != '.' {
		return 0, 0, false, false
	}
	j := i + 1
	k := j
	for k < len(rest) && rest[k] >= '0' && rest[k] <= '9' {
		k++
	}
	// Treat 1-2 digit token as minor version; 8-digit token (YYYYMMDD) is a release date, not a minor version.
	if k > j && k-j <= 2 && (k == len(rest) || rest[k] == '-' || rest[k] == '.' || rest[k] == '@') {
		n, err := strconv.Atoi(rest[j:k])
		if err == nil {
			return m, n, true, true
		}
	}
	return m, 0, false, true
}

// ParseAgyAutoCompactOverride parses AGY_CLI_AUTO_COMPACT_OVERRIDE using exact math/big.Int
// decimal floor arithmetic. Supports percentages ("75.5%"), K/M decimal suffixes ("0.5m", " 800K "),
// and plain positive integers ("700000"). Rejects control characters, lengths > 32, signs,
// exponents, non-positive values, and values exceeding nominalWindow without clamping.
func ParseAgyAutoCompactOverride(raw string, nominalWindow int64) (tokens int64, normalizedLabel string, ok bool) {
	if len(raw) == 0 || len(raw) > 32 {
		return 0, "", false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return 0, "", false
		}
	}
	s := strings.Trim(raw, " ")
	if s == "" {
		return 0, "", false
	}

	last := s[len(s)-1]
	switch last {
	case '%':
		if nominalWindow <= 0 {
			return 0, "", false
		}
		num, scale, valid := parseUnsignedDecimalBig(s[:len(s)-1])
		if !valid || num.Sign() <= 0 {
			return 0, "", false
		}
		// Require value <= 100: num <= 100 * 10^scale.
		scalePow := pow10Big(scale)
		maxNum := new(big.Int).Mul(big.NewInt(100), scalePow)
		if num.Cmp(maxNum) > 0 {
			return 0, "", false
		}
		// Exact floor: (nominalWindow * num) / (100 * 10^scale).
		numer := new(big.Int).Mul(big.NewInt(nominalWindow), num)
		res := new(big.Int).Quo(numer, maxNum)
		if res.Sign() <= 0 || !res.IsInt64() {
			return 0, "", false
		}
		tok := res.Int64()
		if tok <= 0 || tok > nominalWindow {
			return 0, "", false
		}
		return tok, s, true

	case 'k', 'K', 'm', 'M':
		num, scale, valid := parseUnsignedDecimalBig(s[:len(s)-1])
		if !valid || num.Sign() <= 0 {
			return 0, "", false
		}
		mult := int64(1_000)
		unit := "K"
		if last == 'm' || last == 'M' {
			mult = 1_000_000
			unit = "M"
		}
		scalePow := pow10Big(scale)
		numer := new(big.Int).Mul(num, big.NewInt(mult))
		res := new(big.Int).Quo(numer, scalePow)
		if res.Sign() <= 0 || !res.IsInt64() {
			return 0, "", false
		}
		tok := res.Int64()
		if tok <= 0 || (nominalWindow > 0 && tok > nominalWindow) {
			return 0, "", false
		}
		return tok, s[:len(s)-1] + unit, true

	default:
		// Plain unsigned integer tokens (no decimal point).
		for i := 0; i < len(s); i++ {
			if s[i] < '0' || s[i] > '9' {
				return 0, "", false
			}
		}
		num, valid := new(big.Int).SetString(s, 10)
		if !valid || num.Sign() <= 0 || !num.IsInt64() {
			return 0, "", false
		}
		tok := num.Int64()
		if tok <= 0 || (nominalWindow > 0 && tok > nominalWindow) {
			return 0, "", false
		}
		return tok, s, true
	}
}

func parseUnsignedDecimalBig(s string) (num *big.Int, scale int, ok bool) {
	if s == "" {
		return nil, 0, false
	}
	dotIdx := -1
	var digits strings.Builder
	digits.Grow(len(s))
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '.' {
			if dotIdx >= 0 {
				return nil, 0, false
			}
			dotIdx = i
			continue
		}
		if ch < '0' || ch > '9' {
			return nil, 0, false
		}
		digits.WriteByte(ch)
	}
	if digits.Len() == 0 {
		return nil, 0, false
	}
	if dotIdx >= 0 {
		scale = len(s) - dotIdx - 1
	}
	n, valid := new(big.Int).SetString(digits.String(), 10)
	if !valid {
		return nil, 0, false
	}
	return n, scale, true
}

func pow10Big(exp int) *big.Int {
	if exp <= 0 {
		return big.NewInt(1)
	}
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exp)), nil)
}

// CanonicalModelFamily normalizes raw model identifiers and display names into a canonical
// family slug for cross-source model-switch detection (e.g., Agy DB vs active stdin model).
func CanonicalModelFamily(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx+1 < len(s) {
		s = s[idx+1:]
	}
	// Strip all parenthesized or bracketed annotations such as "(thinking)", "(xhigh)", "[1m]".
	s = stripDelimited(s, '(', ')')
	s = stripDelimited(s, '[', ']')
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "orchestrator") {
		return "orchestrator"
	}

	var b strings.Builder
	b.Grow(len(s))
	prevDash := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9'):
			b.WriteByte(ch)
			prevDash = false
		case ch == '.' || ch == '_' || ch == '-' || ch == ' ' || ch == ':':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	for _, pfx := range []string{"model-google-", "model-anthropic-", "model-openai-", "model-placeholder-"} {
		out = strings.TrimPrefix(out, pfx)
	}
	// Strip trailing 8-digit release date suffix (-YYYYMMDD).
	if len(out) > 9 && out[len(out)-9] == '-' {
		tail := out[len(out)-8:]
		allDigits := true
		for i := 0; i < len(tail); i++ {
			if tail[i] < '0' || tail[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			out = out[:len(out)-9]
		}
	}
	return out
}

// IsRedactedOrEscapedModelID reports whether raw is a sanitized redacted/escaped model identifier
// (e.g. "redacted-model-<hash>" or "ext-model-<hash>/...").
func IsRedactedOrEscapedModelID(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(s, "redacted-model-") || strings.HasPrefix(s, "ext-model-")
}

// CanonicalAgyModelFamily normalizes an Agy model identifier or display name into a family slug.
// Returns "" for empty or redacted/escaped identifiers (never strips redacted prefix /tail),
// and iteratively strips trailing -YYYYMMDD dates and Agy thinking-tier suffixes only
// (-xhigh, -high, -medium, -low, -minimal, -thinking). Never strips -fast, -none, or -flash.
func CanonicalAgyModelFamily(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || IsRedactedOrEscapedModelID(trimmed) {
		return ""
	}
	s := strings.ToLower(trimmed)
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx+1 < len(s) {
		s = s[idx+1:]
	}
	s = stripDelimited(s, '(', ')')
	s = stripDelimited(s, '[', ']')
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "orchestrator") {
		return "orchestrator"
	}

	var b strings.Builder
	b.Grow(len(s))
	prevDash := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9'):
			b.WriteByte(ch)
			prevDash = false
		case ch == '.' || ch == '_' || ch == '-' || ch == ' ' || ch == ':':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	for _, pfx := range []string{"model-google-", "model-anthropic-", "model-openai-", "model-placeholder-"} {
		out = strings.TrimPrefix(out, pfx)
	}

	agyEffortSuffixes := []string{"-xhigh", "-high", "-medium", "-low", "-minimal", "-thinking"}
	for {
		changed := false
		// Strip trailing 8-digit release date suffix (-YYYYMMDD).
		if len(out) > 9 && out[len(out)-9] == '-' && isAllASCIIDigits(out[len(out)-8:]) {
			out = out[:len(out)-9]
			changed = true
		}
		for _, sfx := range agyEffortSuffixes {
			if strings.HasSuffix(out, sfx) && len(out) > len(sfx) {
				out = out[:len(out)-len(sfx)]
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	return out
}

func isAllASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func agyMachineAndDisplayCompatible(machineFam, dispFam string) bool {
	if machineFam == "" || dispFam == "" {
		return false
	}
	if machineFam == dispFam {
		return true
	}
	mParts := strings.Split(machineFam, "-")
	mNonDigit := make([]string, 0, len(mParts))
	for _, tok := range mParts {
		if tok != "" && !isAllASCIIDigits(tok) {
			mNonDigit = append(mNonDigit, tok)
		}
	}
	if len(mNonDigit) < 2 {
		return false
	}
	dParts := strings.Split(dispFam, "-")
	return slices.Equal(mNonDigit, dParts)
}

// IsAgyModelCompatible adjudicates whether candidateModel (e.g. from Agy transcript) is compatible
// with the active Agy model identity (strong machine activeID > activeDisplay fallback, fail-closed).
func IsAgyModelCompatible(activeID, activeDisplay, candidateModel string) bool {
	candRaw := strings.TrimSpace(candidateModel)
	if candRaw == "" || IsRedactedOrEscapedModelID(candRaw) || IsRedactedOrEscapedModelID(activeID) {
		return false
	}
	candFam := CanonicalAgyModelFamily(candRaw)
	if candFam == "" {
		return false
	}
	if actRaw := strings.TrimSpace(activeID); actRaw != "" {
		actFam := CanonicalAgyModelFamily(actRaw)
		return actFam != "" && candFam == actFam
	}
	if dispRaw := strings.TrimSpace(activeDisplay); dispRaw != "" {
		if IsRedactedOrEscapedModelID(dispRaw) {
			return false
		}
		dispFam := CanonicalAgyModelFamily(dispRaw)
		return dispFam != "" && (candFam == dispFam || agyMachineAndDisplayCompatible(candFam, dispFam))
	}
	return false
}

// EvaluateAgyDBModelSwitched runs the five-step tiered model-switch adjudication between active Agy
// identity and Agy local DB telemetry.
func EvaluateAgyDBModelSwitched(rawActiveID, activeDisplay string, agyDB *AgyDBTelemetry) bool {
	if agyDB == nil || !agyDB.Available || agyDB.UsableGenCount <= 0 {
		return false
	}
	// Step 1: Tri-state offline frozen conclusion.
	if agyDB.PreEvaluatedSwitched != nil {
		return *agyDB.PreEvaluatedSwitched
	}
	// Step 2: Tier 0 (Orchestrator).
	if agyDB.IsOrchestrator {
		primary := CanonicalModelFamily(rawActiveID)
		if strings.TrimSpace(rawActiveID) == "" {
			primary = CanonicalModelFamily(activeDisplay)
		}
		if primary != "" && !strings.Contains(primary, "orchestrator") {
			return true
		}
		// Still enforce Step 3 redaction guard for Orchestrator.
		return IsRedactedOrEscapedModelID(rawActiveID) || IsRedactedOrEscapedModelID(activeDisplay) || agyDB.LastModelRedacted
	}
	// Step 3: Redaction / version-distortion fail-closed guard.
	if IsRedactedOrEscapedModelID(rawActiveID) || IsRedactedOrEscapedModelID(activeDisplay) || agyDB.LastModelRedacted {
		return true
	}
	// Step 4: Tier 1 (strong machine ID vs strong machine ID).
	activeIDFam := CanonicalAgyModelFamily(rawActiveID)
	activeDispFam := CanonicalAgyModelFamily(activeDisplay)
	dbRespFam := CanonicalAgyModelFamily(agyDB.LastResponseModelFamily)
	dbDispFam := CanonicalAgyModelFamily(agyDB.LastModelFamily)
	if dbDispFam == "" {
		dbDispFam = CanonicalAgyModelFamily(agyDB.LastModelName)
	}
	if activeIDFam != "" && dbRespFam != "" {
		return activeIDFam != dbRespFam
	}
	// Step 5: Tier 2 (missing one side's strong machine ID, with contradiction pruning).
	if activeIDFam != "" && activeDispFam != "" && !agyMachineAndDisplayCompatible(activeIDFam, activeDispFam) {
		activeDispFam = ""
	}
	if dbRespFam != "" && dbDispFam != "" && !agyMachineAndDisplayCompatible(dbRespFam, dbDispFam) {
		dbDispFam = ""
	}
	switch {
	case activeIDFam != "" && dbRespFam == "":
		if dbDispFam == "" {
			return false
		}
		matched := activeIDFam == dbDispFam ||
			(activeDispFam != "" && activeDispFam == dbDispFam) ||
			agyMachineAndDisplayCompatible(activeIDFam, dbDispFam)
		return !matched
	case activeIDFam == "" && dbRespFam != "":
		if activeDispFam == "" {
			return false
		}
		matched := activeDispFam == dbRespFam ||
			(dbDispFam != "" && activeDispFam == dbDispFam) ||
			agyMachineAndDisplayCompatible(dbRespFam, activeDispFam)
		return !matched
	default:
		if activeDispFam != "" && dbDispFam != "" {
			return activeDispFam != dbDispFam
		}
		return false
	}
}

// TranscriptConflictsWithAgyDB reports whether a transcript model family conflicts with Agy DB's
// strong machine model family when rawActiveID is absent.
func TranscriptConflictsWithAgyDB(rawActiveID, transcriptModel, dbRespModel string, dbRedacted bool) bool {
	if strings.TrimSpace(rawActiveID) != "" {
		return false
	}
	if dbRedacted || IsRedactedOrEscapedModelID(transcriptModel) || IsRedactedOrEscapedModelID(dbRespModel) {
		return true
	}
	txFam := CanonicalAgyModelFamily(transcriptModel)
	dbFam := CanonicalAgyModelFamily(dbRespModel)
	return txFam != "" && dbFam != "" && txFam != dbFam
}

func stripDelimited(s string, openCh, closeCh byte) string {
	var b strings.Builder
	b.Grow(len(s))
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case openCh:
			depth++
		case closeCh:
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteByte(s[i])
			}
		}
	}
	return b.String()
}

func isCodexRawPhysicalSource(src string) bool {
	switch src {
	case "override", "host", "model_tag", "catalog", "builtin":
		return true
	default:
		return false
	}
}

func computeRoundedPct(used, limit int64) float64 {
	if limit <= 0 || used <= 0 {
		return 0
	}
	pct := float64(used) * 100.0 / float64(limit)
	if pct > 100 {
		pct = 100
	}
	if pct < 0 {
		pct = 0
	}
	return math.Round(pct*10) / 10
}

func pctMatches(used, limit int64, hostPct float64) bool {
	if limit <= 0 || used <= 0 || hostPct <= 0 {
		return false
	}
	expected := float64(used) * 100.0 / float64(limit)
	if expected > 100 {
		expected = 100
	}
	tol := math.Max(1.5, hostPct*0.05)
	return math.Abs(expected-hostPct) <= tol
}

// ReconcileContextBudget projects the final MetricRatio and ContextDiagnostics across all four
// hosts and both budget modes ("autoCompact" default and "physical") using zero IO.
func ReconcileContextBudget(in ContextReconcileInput) (MetricRatio, ContextDiagnostics) {
	hostID := strings.ToLower(strings.TrimSpace(in.HostID))
	budgetMode := strings.TrimSpace(in.BudgetMode)
	if budgetMode != "physical" {
		budgetMode = "autoCompact"
	}

	rawActiveID := strings.TrimSpace(in.ActiveModelID)
	modelID := rawActiveID
	if hostID != "agy" && modelID == "" {
		modelID = strings.TrimSpace(in.ActiveModelDisplay)
	}

	var hints HostContextHints
	if in.Hints != nil {
		hints = *in.Hints
	}

	physLimit := in.PhysicalLimit
	physSrc := in.PhysicalLimitSource
	if physLimit <= 0 {
		physLimit = 0
		physSrc = ""
	}

	// Extract raw host numerator and percentage without fabricating used = pct * limit.
	hasUsed := false
	var used int64
	estimated := in.Current.Estimated
	if !in.Current.UsedUnknown {
		if in.Current.HasHostUsed {
			hasUsed = true
			if in.Current.Used > 0 {
				used = in.Current.Used
			}
		} else if in.Current.Used > 0 {
			hasUsed = true
			used = in.Current.Used
		}
	}

	hasHostPct := in.Current.HasHostUsedPct
	hostPct := in.Current.HostUsedPct
	if !hasHostPct && in.Current.HasPct && in.Current.PctSource == "host" {
		hasHostPct = true
		hostPct = in.Current.UsedPct
	}
	if hasHostPct {
		if math.IsNaN(hostPct) || math.IsInf(hostPct, 0) {
			hasHostPct = false
			hostPct = 0
		} else {
			if hostPct < 0 {
				hostPct = 0
			}
			if hostPct > 100 {
				hostPct = 100
			}
		}
	}

	diag := ContextDiagnostics{
		BudgetMode:          budgetMode,
		PhysicalLimit:       physLimit,
		PhysicalLimitSource: physSrc,
	}

	// Evaluate Agy DB eligibility, tiered model-switch detection, and cross-source transcript conflict.
	agyDBUsable := false
	agyDBSwitched := false
	txConflictsWithDB := false
	rejectedNonHostNumerator := false
	agyDBCompactedActive := false
	var agyDBCompactionEst int64
	var agyDBEffLimit int64
	var agyDBEffSrc string

	if hostID == "agy" && in.AgyLocalDbEnabled && in.AgyDB != nil && in.AgyDB.Available {
		if !in.Current.HasHostUsed && in.Current.UsedSource == "transcript" {
			txConflictsWithDB = TranscriptConflictsWithAgyDB(rawActiveID, in.Current.TranscriptModelFamily, in.AgyDB.LastResponseModelFamily, in.AgyDB.LastModelRedacted)
		}
		if in.AgyDB.UsableGenCount > 0 {
			agyDBSwitched = EvaluateAgyDBModelSwitched(rawActiveID, in.ActiveModelDisplay, in.AgyDB)
		}
	}

	if hostID == "agy" && !in.Current.HasHostUsed &&
		(in.Current.UsedSource == "transcript" || in.Current.UsedSource == "legacy_unverified") &&
		(agyDBSwitched || txConflictsWithDB) {
		used = 0
		hasUsed = false
		estimated = false
		rejectedNonHostNumerator = true
	}

	if hostID == "agy" && in.AgyLocalDbEnabled && in.AgyDB != nil && in.AgyDB.Available && in.AgyDB.UsableGenCount > 0 && !agyDBSwitched {
		agyDBUsable = true
		diag.ProviderInputTokens = in.AgyDB.ProviderInputTokens
		diag.TokenBreakdown = CloneContextTokenBreakdown(in.AgyDB.TokenBreakdown)
		if in.AgyDB.IsOrchestrator {
			diag.Orchestrator = &OrchestratorContextInfo{
				PlannerLimit:  in.AgyDB.PlannerLimit,
				ExecutorLimit: in.AgyDB.ExecutorLimit,
				ActiveRole:    in.AgyDB.ActiveRole,
			}
			switch {
			case in.AgyDB.PlannerLimit > 0 && in.AgyDB.ExecutorLimit > 0:
				if in.AgyDB.PlannerLimit < in.AgyDB.ExecutorLimit {
					agyDBEffLimit = in.AgyDB.PlannerLimit
				} else {
					agyDBEffLimit = in.AgyDB.ExecutorLimit
				}
			case in.AgyDB.PlannerLimit > 0:
				agyDBEffLimit = in.AgyDB.PlannerLimit
			case in.AgyDB.ExecutorLimit > 0:
				agyDBEffLimit = in.AgyDB.ExecutorLimit
			default:
				agyDBEffLimit = in.AgyDB.CtxMax
			}
			if agyDBEffLimit > 0 {
				agyDBEffSrc = "agy_db_orchestrator"
			}
		} else if in.AgyDB.CtxMax > 0 {
			agyDBEffLimit = in.AgyDB.CtxMax
			agyDBEffSrc = "agy_db"
		}

		if in.AgyDB.CompactionActive {
			agyDBCompactedActive = true
			diag.CompactedActive = true
			var fixedOverhead int64
			if in.AgyDB.TokenBreakdown != nil && in.AgyDB.TokenBreakdown.FixedOverhead > 0 {
				fixedOverhead = in.AgyDB.TokenBreakdown.FixedOverhead
			}
			estUsed := fixedOverhead + in.AgyDB.CompactionSummaryEst
			agyDBCompactionEst = estUsed
			diag.CompactionEstimatedUsed = estUsed
			if estUsed > 0 {
				used = estUsed
				hasUsed = true
				estimated = true
			} else {
				used = 0
				hasUsed = false
				estimated = true
			}
		} else {
			dbUsed := in.AgyDB.CtxUsed
			if in.AgyDB.ProviderInputTokens > dbUsed {
				dbUsed = in.AgyDB.ProviderInputTokens
			}
			if dbUsed > 0 {
				used = dbUsed
				hasUsed = true
				estimated = false
			}
		}
	}

	if hostID == "codex" && estimated && hasUsed && used > 0 {
		diag.CompactedActive = true
		diag.CompactionEstimatedUsed = used
	}

	if hasUsed {
		diag.ObservedUsed = used
	} else if in.Current.Used > 0 && !rejectedNonHostNumerator {
		diag.ObservedUsed = in.Current.Used
	}

	// Build versioned ContextSourceEvidence for offline bidirectional reprojection.
	sh := &SanitizedHostBudgetHints{
		AutoCompactDisabled:        hints.AutoCompactDisabled,
		ClaudePctOverride:          hints.ClaudePctOverride,
		ClaudeIsOfficialAPI:        hints.ClaudeIsOfficialAPI,
		ClaudeVersion:              hints.ClaudeVersion,
		PiHasExplicitReserve:       hints.PiHasExplicitReserve,
		PiInvalidCompactionSetting: hints.PiInvalidCompactionSetting,
		CodexConfigWindow:          hints.CodexConfigWindow,
		CodexAutoCompactLimit:      hints.CodexAutoCompactLimit,
		CodexWindowIsUsable:        hints.CodexWindowIsUsable,
		AgyOverrideRaw:             hints.AgyOverrideRaw,
	}
	if hints.ClaudeEnvWindow > 0 {
		sh.ClaudeExplicitWindow = hints.ClaudeEnvWindow
		sh.ClaudeExplicitSource = "claude_env"
	} else if hints.ClaudeSettingsWindow > 0 {
		sh.ClaudeExplicitWindow = hints.ClaudeSettingsWindow
		sh.ClaudeExplicitSource = "claude_settings"
	}
	if hints.PiReserveTokens != nil {
		v := *hints.PiReserveTokens
		sh.PiReserveTokens = &v
	}
	if in.AgyDB != nil && in.AgyLocalDbEnabled {
		sh.AgyDBAvailable = in.AgyDB.Available
		sh.AgyDBUsableGenCount = in.AgyDB.UsableGenCount
		sh.AgyDBCtxUsed = in.AgyDB.CtxUsed
		sh.AgyDBCtxMax = in.AgyDB.CtxMax
		sh.AgyDBProviderInput = in.AgyDB.ProviderInputTokens
		sh.AgyDBModelSwitched = agyDBSwitched
		sh.AgyDBCompactedActive = agyDBCompactedActive
		sh.AgyDBCompactionEst = agyDBCompactionEst
		sh.AgyDBIsOrchestrator = in.AgyDB.IsOrchestrator
	}
	evHasHostUsed := false
	var evHostUsed int64
	var evTranscriptUsed int64
	evTranscriptModelFamily := ""
	switch {
	case in.Current.HasHostUsed:
		evHasHostUsed = true
		evHostUsed = in.Current.Used
	case in.Current.UsedSource == "transcript":
		if !rejectedNonHostNumerator && !in.Current.UsedUnknown && in.Current.Used > 0 {
			evTranscriptUsed = in.Current.Used
			evTranscriptModelFamily = CanonicalAgyModelFamily(in.Current.TranscriptModelFamily)
		}
	case in.Current.UsedSource == "legacy_unverified":
		// Preserve HasHostUsed=false so legacy unverified numerators are never promoted as trusted stdin.
	default:
		if !in.Current.UsedUnknown && in.Current.Used > 0 {
			evHasHostUsed = true
			evHostUsed = in.Current.Used
		}
	}
	diag.Evidence = &ContextSourceEvidence{
		SchemaVersion:         1,
		ProvenanceVersion:     2,
		ModelID:               modelID,
		HostUsed:              evHostUsed,
		HasHostUsed:           evHasHostUsed,
		TranscriptUsed:        evTranscriptUsed,
		TranscriptModelFamily: evTranscriptModelFamily,
		HostLimit:             in.Current.Limit,
		HostLimitSource:       in.Current.LimitSource,
		HostUsedPct:           hostPct,
		HasHostUsedPct:        hasHostPct,
		CatalogRawLimit:       in.CatalogRawLimit,
		ObservedUsed:          diag.ObservedUsed,
		ObservedEstimated:     estimated,
		Hints:                 sh,
	}

	// Physical mode: unified across all four hosts; preserves Estimated (~) on compacted numerators.
	if budgetMode == "physical" {
		diag.EffectiveLimit = physLimit
		diag.EffectiveLimitSource = physSrc
		if diag.CompactedActive && !hasUsed {
			diag.ReconcileState = "compacted_unknown"
			return MetricRatio{
				UsedUnknown: true,
				Estimated:   true,
			}, diag
		}
		if hasUsed && physLimit > 0 {
			diag.ReconcileState = "physical_mode"
			return MetricRatio{
				Used:        used,
				Limit:       physLimit,
				HasLimit:    true,
				UsedPct:     computeRoundedPct(used, physLimit),
				HasPct:      true,
				UsedUnknown: false,
				Estimated:   estimated,
				LimitSource: physSrc,
				PctSource:   "derived",
			}, diag
		}
		diag.ReconcileState = "degraded"
		return MetricRatio{
			Limit:       physLimit,
			HasLimit:    physLimit > 0,
			UsedUnknown: true,
			LimitSource: physSrc,
		}, diag
	}

	// AutoCompact mode: host-specific denominator resolution followed by the Final Missing-Numerator Rule.
	isDisplayFallback := false
	switch hostID {
	case "agy":
		reconcileAgyDenominator(&diag, hints, physLimit, physSrc, agyDBUsable, agyDBEffLimit, agyDBEffSrc, used, hasUsed, hostPct, hasHostPct)
	case "claude":
		reconcileClaudeDenominator(&diag, modelID, hints, physLimit, physSrc, used, hasUsed, hostPct, hasHostPct)
	case "pi":
		isDisplayFallback = reconcilePiDenominator(&diag, hints, physLimit, physSrc)
	case "codex":
		reconcileCodexDenominator(&diag, hints, physLimit, physSrc)
	default:
		if physLimit > 0 {
			diag.EffectiveLimit = physLimit
			diag.EffectiveLimitSource = physSrc
		} else {
			diag.EffectiveLimit = 0
			diag.EffectiveLimitSource = "unknown"
		}
	}

	return finalizeAutoCompactRatio(&diag, physLimit, physSrc, used, hasUsed, estimated, hostPct, hasHostPct, isDisplayFallback), diag
}

func reconcileAgyDenominator(
	diag *ContextDiagnostics,
	hints HostContextHints,
	physLimit int64,
	physSrc string,
	agyDBUsable bool,
	agyDBEffLimit int64,
	agyDBEffSrc string,
	used int64,
	hasUsed bool,
	hostPct float64,
	hasHostPct bool,
) {
	if raw := hints.AgyOverrideRaw; raw != "" {
		diag.OverrideRaw = raw
		if ovTokens, _, ok := ParseAgyAutoCompactOverride(raw, physLimit); ok && ovTokens > 0 {
			if !agyDBUsable || agyDBEffLimit <= 0 {
				diag.EffectiveLimit = ovTokens
				diag.EffectiveLimitSource = "agy_override"
				return
			}
			// On /resume, if hostPct clearly disagrees with override while matching DB ctxMax, honor DB ctxMax.
			if hasUsed && used > 0 && hasHostPct && hostPct > 0 && !pctMatches(used, ovTokens, hostPct) && pctMatches(used, agyDBEffLimit, hostPct) {
				diag.EffectiveLimit = agyDBEffLimit
				diag.EffectiveLimitSource = agyDBEffSrc
				return
			}
			diag.EffectiveLimit = ovTokens
			diag.EffectiveLimitSource = "agy_override"
			return
		}
	}

	if agyDBUsable && agyDBEffLimit > 0 {
		diag.EffectiveLimit = agyDBEffLimit
		diag.EffectiveLimitSource = agyDBEffSrc
		return
	}

	if physSrc == "override" && physLimit > 0 {
		diag.EffectiveLimit = physLimit
		diag.EffectiveLimitSource = "override"
		return
	}

	diag.EffectiveLimit = 0
	diag.EffectiveLimitSource = "unknown"
}

func reconcileClaudeDenominator(
	diag *ContextDiagnostics,
	modelID string,
	hints HostContextHints,
	physLimit int64,
	physSrc string,
	used int64,
	hasUsed bool,
	hostPct float64,
	hasHostPct bool,
) {
	if hints.ClaudeOverrideRaw != "" {
		diag.OverrideRaw = hints.ClaudeOverrideRaw
	}

	// 1. Disabled auto-compact.
	if hints.AutoCompactDisabled {
		diag.AutoCompactDisabled = true
		diag.EffectiveLimit = physLimit
		diag.EffectiveLimitSource = "disabled"
		diag.CompactTriggerTokens = 0
		return
	}

	// 2. Explicit Claude window (CLAUDE_CODE_AUTO_COMPACT_WINDOW > settings.json).
	var explicitWin int64
	var explicitSrc string
	if hints.ClaudeEnvWindow > 0 {
		explicitWin = hints.ClaudeEnvWindow
		explicitSrc = "claude_env"
	} else if hints.ClaudeSettingsWindow > 0 {
		explicitWin = hints.ClaudeSettingsWindow
		explicitSrc = "claude_settings"
	}
	if explicitWin > 0 {
		if explicitWin < 100_000 {
			explicitWin = 100_000
		}
		if physLimit > 0 && explicitWin > physLimit {
			explicitWin = physLimit
		}
		if hasUsed && used > 0 && hasHostPct && hostPct > 0 {
			matchesCand := pctMatches(used, explicitWin, hostPct)
			matchesPhys := physLimit > 0 && pctMatches(used, physLimit, hostPct)
			switch {
			case matchesCand:
				diag.EffectiveLimit = explicitWin
				diag.EffectiveLimitSource = explicitSrc
			case matchesPhys:
				diag.EffectiveLimit = physLimit
				diag.EffectiveLimitSource = "host"
			default:
				diag.EffectiveLimit = 0
				diag.EffectiveLimitSource = "unknown"
			}
		} else {
			diag.EffectiveLimit = explicitWin
			diag.EffectiveLimitSource = explicitSrc
		}
		computeClaudeCompactTrigger(diag, hints)
		return
	}

	// 3. Explicit agent-hud pricing.overrides.<m>.contextWindow.
	if physSrc == "override" && physLimit > 0 {
		diag.EffectiveLimit = physLimit
		diag.EffectiveLimitSource = "override"
		computeClaudeCompactTrigger(diag, hints)
		return
	}

	// 4. Native 1M -> 400K eligibility check vs physical default.
	eligible400k := physLimit >= 1_000_000 &&
		hints.ClaudeIsOfficialAPI &&
		IsClaudeNative400kEligibleModel(modelID, hints.ClaudeVersion) &&
		hints.ClaudePctOverride == 0 &&
		(!hasUsed || used <= 400_000)

	if eligible400k {
		if hasUsed && used > 0 && hasHostPct && hostPct > 0 {
			matches400k := pctMatches(used, 400_000, hostPct)
			matchesPhys := pctMatches(used, physLimit, hostPct)
			switch {
			case matches400k && !matchesPhys:
				diag.EffectiveLimit = 400_000
				diag.EffectiveLimitSource = "claude_default"
			case !matches400k && matchesPhys:
				diag.EffectiveLimit = physLimit
				diag.EffectiveLimitSource = "host"
			default:
				// Dual hit (low-percentage ambiguity like 8k/1%) or dual miss (e.g. --autocompact 600K):
				// honestly degrade to stdin_pct_only without guessing.
				diag.EffectiveLimit = 0
				diag.EffectiveLimitSource = "unknown"
			}
		} else {
			// Unverified 400K candidate without positive hostPct or used tokens.
			diag.EffectiveLimit = 0
			diag.EffectiveLimitSource = "unknown"
		}
		computeClaudeCompactTrigger(diag, hints)
		return
	}

	// Non-400K-eligible (200k, Opus/Sonnet 4.6, <2.1.334, 3P gateway, unknown model, >400k resumed, pct override).
	if physLimit > 0 {
		effSrc := physSrc
		if effSrc == "" {
			effSrc = "host"
		}
		if hasUsed && used > 0 && hasHostPct && hostPct > 0 {
			if pctMatches(used, physLimit, hostPct) {
				diag.EffectiveLimit = physLimit
				diag.EffectiveLimitSource = effSrc
			} else {
				diag.EffectiveLimit = 0
				diag.EffectiveLimitSource = "unknown"
			}
		} else {
			diag.EffectiveLimit = physLimit
			diag.EffectiveLimitSource = effSrc
		}
	} else {
		diag.EffectiveLimit = 0
		diag.EffectiveLimitSource = "unknown"
	}
	computeClaudeCompactTrigger(diag, hints)
}

func computeClaudeCompactTrigger(diag *ContextDiagnostics, hints HostContextHints) {
	if diag.AutoCompactDisabled || diag.EffectiveLimit <= 33_000 {
		diag.CompactTriggerTokens = 0
		diag.CompactTriggerEstimated = false
		return
	}
	trigger := diag.EffectiveLimit - 33_000
	if hints.ClaudePctOverride >= 1 && hints.ClaudePctOverride <= 100 {
		pctTrigger := (diag.EffectiveLimit * int64(hints.ClaudePctOverride)) / 100
		if pctTrigger < trigger {
			trigger = pctTrigger
		}
	}
	diag.CompactTriggerTokens = trigger
	diag.CompactTriggerEstimated = true
}

func reconcilePiDenominator(diag *ContextDiagnostics, hints HostContextHints, physLimit int64, physSrc string) (isDisplayFallback bool) {
	// Priority 1: Pi 1.12.0 throwing invalid compaction settings (validated BEFORE enabled).
	if hints.PiInvalidCompactionSetting {
		if physSrc == "override" && physLimit > 0 {
			diag.EffectiveLimit = physLimit
			diag.EffectiveLimitSource = "override"
			return false
		}
		diag.EffectiveLimit = 0
		diag.EffectiveLimitSource = "pi_invalid_settings"
		diag.CompactTriggerTokens = 0
		return true
	}

	// Priority 2: Valid settings with falsy top-level compaction.enabled.
	if hints.AutoCompactDisabled {
		diag.AutoCompactDisabled = true
		diag.EffectiveLimit = physLimit
		diag.EffectiveLimitSource = "disabled"
		diag.CompactTriggerTokens = 0
		return false
	}

	// Priority 3: Valid settings with truthy compaction.enabled.
	if !hints.PiHasExplicitReserve && physSrc == "override" && physLimit > 0 {
		diag.EffectiveLimit = physLimit
		diag.EffectiveLimitSource = "override"
		return false
	}
	if physLimit <= 0 {
		diag.EffectiveLimit = 0
		diag.EffectiveLimitSource = "unknown"
		return false
	}

	reserve := int64(16_384)
	src := "pi_default"
	if hints.PiHasExplicitReserve && hints.PiReserveTokens != nil {
		reserve = *hints.PiReserveTokens
		src = "pi_settings"
	}
	if reserve >= physLimit {
		diag.EffectiveLimit = 0
		diag.EffectiveLimitSource = "pi_oversized_reserve"
		diag.CompactTriggerTokens = 0
		return true
	}
	diag.EffectiveLimit = physLimit - reserve
	diag.EffectiveLimitSource = src
	return false
}

func reconcileCodexDenominator(diag *ContextDiagnostics, hints HostContextHints, physLimit int64, physSrc string) {
	if hints.CodexAutoCompactLimit > 0 {
		eff := hints.CodexAutoCompactLimit
		if isCodexRawPhysicalSource(physSrc) && physLimit > 0 {
			cap90 := (physLimit * 9) / 10
			if eff > cap90 {
				eff = cap90
			}
		} else if physSrc == "host_usable" && physLimit > 0 {
			if eff > physLimit {
				eff = physLimit
			}
		}
		diag.EffectiveLimit = eff
		diag.EffectiveLimitSource = "codex_config"
		return
	}

	if physSrc == "override" && physLimit > 0 {
		diag.EffectiveLimit = physLimit
		diag.EffectiveLimitSource = "override"
		return
	}

	if isCodexRawPhysicalSource(physSrc) && physLimit > 0 {
		diag.EffectiveLimit = (physLimit * 9) / 10
		diag.EffectiveLimitSource = "codex_default"
		return
	}

	if physSrc == "host_usable" && physLimit > 0 {
		diag.EffectiveLimit = physLimit
		diag.EffectiveLimitSource = "host_usable"
		return
	}

	diag.EffectiveLimit = 0
	diag.EffectiveLimitSource = "unknown"
}

func finalizeAutoCompactRatio(
	diag *ContextDiagnostics,
	physLimit int64,
	physSrc string,
	used int64,
	hasUsed bool,
	estimated bool,
	hostPct float64,
	hasHostPct bool,
	isDisplayFallback bool,
) MetricRatio {
	// Compaction states take precedence over missing-numerator degradation.
	if diag.CompactedActive {
		if hasUsed && used > 0 && diag.EffectiveLimit > 0 {
			diag.ReconcileState = "compacted_estimated"
			return MetricRatio{
				Used:        used,
				Limit:       diag.EffectiveLimit,
				HasLimit:    true,
				UsedPct:     computeRoundedPct(used, diag.EffectiveLimit),
				HasPct:      true,
				UsedUnknown: false,
				Estimated:   true,
				LimitSource: diag.EffectiveLimitSource,
				PctSource:   "derived",
			}
		}
		diag.ReconcileState = "compacted_unknown"
		return MetricRatio{
			UsedUnknown: true,
			Estimated:   true,
		}
	}

	// Non-authoritative display fallback (Pi oversized reserve / invalid settings without pricing override).
	if isDisplayFallback {
		if !hasUsed && hasHostPct {
			diag.ReconcileState = "stdin_pct_only"
			return MetricRatio{
				UsedPct:     hostPct,
				HasPct:      true,
				UsedUnknown: true,
				PctSource:   "host",
			}
		}
		diag.ReconcileState = "display_fallback"
		if hasUsed && physLimit > 0 {
			return MetricRatio{
				Used:        used,
				Limit:       physLimit,
				HasLimit:    true,
				UsedPct:     computeRoundedPct(used, physLimit),
				HasPct:      true,
				UsedUnknown: false,
				LimitSource: physSrc,
				PctSource:   "derived",
			}
		}
		return MetricRatio{
			Limit:       physLimit,
			HasLimit:    physLimit > 0,
			UsedUnknown: true,
			LimitSource: physSrc,
		}
	}

	// Valid resolved denominator -> apply Final Missing-Numerator Rule.
	if diag.EffectiveLimit > 0 {
		if hasUsed {
			switch {
			case estimated:
				diag.ReconcileState = "compacted_estimated"
			case diag.AutoCompactDisabled:
				diag.ReconcileState = "physical_mode"
			case diag.EffectiveLimitSource == "override":
				diag.ReconcileState = "override"
			default:
				diag.ReconcileState = "authoritative"
			}
			return MetricRatio{
				Used:        used,
				Limit:       diag.EffectiveLimit,
				HasLimit:    true,
				UsedPct:     computeRoundedPct(used, diag.EffectiveLimit),
				HasPct:      true,
				UsedUnknown: false,
				Estimated:   estimated,
				LimitSource: diag.EffectiveLimitSource,
				PctSource:   "derived",
			}
		}
		if hasHostPct {
			diag.ReconcileState = "stdin_pct_only"
			return MetricRatio{
				UsedPct:     hostPct,
				HasPct:      true,
				UsedUnknown: true,
				PctSource:   "host",
			}
		}
		diag.ReconcileState = "degraded"
		return MetricRatio{
			Limit:       diag.EffectiveLimit,
			HasLimit:    true,
			UsedUnknown: true,
			LimitSource: diag.EffectiveLimitSource,
		}
	}

	// No authoritative EffectiveLimit.
	if hasHostPct {
		diag.ReconcileState = "stdin_pct_only"
		return MetricRatio{
			UsedPct:     hostPct,
			HasPct:      true,
			UsedUnknown: true,
			PctSource:   "host",
		}
	}
	diag.ReconcileState = "degraded"
	return MetricRatio{
		UsedUnknown: true,
	}
}
