package pricing

import (
	"math"
	"strings"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

// LookupRequest holds all pure inputs for the 4-tier pricing lookup.
type LookupRequest struct {
	ModelID            string
	Provider           string
	GatewayHost        string
	Overrides          map[string]PriceOverride
	ChannelMultipliers map[string]float64
	Catalog            *Catalog
}

// LookupResult reports the resolved pricing vector, provenance, trust tier, and applied multiplier.
type LookupResult struct {
	Price      ModelPrice
	TrustTier  int    // 4 = override / channel_multiplier, 3 = live catalog, 2 = builtin, 0 = unknown
	Source     string // "override" | "channel_multiplier" | "catalog" | "builtin" | "unknown"
	Estimated  bool
	Multiplier float64
	Found      bool
}

// NormalizeModelCandidates returns ordered lookup candidate keys from most specific to most normalized.
// Gateway prefix stripping is strictly for lookup and never mutates the caller's original key.
func NormalizeModelCandidates(modelID string) []string {
	raw := strings.ToLower(strings.TrimSpace(modelID))
	if raw == "" {
		return nil
	}

	seen := make(map[string]struct{}, 8)
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}

	add(raw)

	// Strip bracket tags like "[1m]" or "(1m)".
	noBracket := stripBracketSuffix(raw)
	add(noBracket)

	// Strip routing suffix after ":" or "@".
	noRoute := stripRouteSuffix(noBracket)
	add(noRoute)

	// Progressively strip gateway/provider path prefixes (e.g. "openrouter/anthropic/claude-sonnet-4-5"
	// -> "anthropic/claude-sonnet-4-5" -> "claude-sonnet-4-5").
	cur := noRoute
	for {
		idx := strings.Index(cur, "/")
		if idx < 0 || idx+1 >= len(cur) {
			break
		}
		cur = cur[idx+1:]
		add(cur)
	}

	// Normalize underscores and display-name whitespace to hyphens (e.g. "Gemini 4 Neon (XHigh)" -> "gemini-4-neon")
	// and strip trailing date snapshots (e.g. -20250929, -2025-09-29).
	base := cur
	if strings.Contains(base, "_") {
		add(strings.ReplaceAll(base, "_", "-"))
	}
	if strings.ContainsAny(base, " \t") {
		slug := strings.Join(strings.Fields(strings.ReplaceAll(base, "_", "-")), "-")
		add(slug)
		if stripped := stripDateSuffix(slug); stripped != slug {
			add(stripped)
		}
	}
	if stripped := stripDateSuffix(base); stripped != base {
		add(stripped)
	}
	if strings.Contains(noRoute, "/") {
		if stripped := stripDateSuffix(noRoute); stripped != noRoute {
			add(stripped)
		}
	}

	return out
}

func stripBracketSuffix(s string) string {
	if idx := strings.Index(s, "["); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if idx := strings.Index(s, "("); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func stripRouteSuffix(s string) string {
	if idx := strings.Index(s, ":"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	if idx := strings.Index(s, "@"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func stripDateSuffix(s string) string {
	// Match -YYYYMMDD (9 chars)
	if len(s) > 9 && s[len(s)-9] == '-' && isAllDigits(s[len(s)-8:]) {
		return s[:len(s)-9]
	}
	// Match -YYYY-MM-DD (11 chars)
	if len(s) > 11 && s[len(s)-11] == '-' && s[len(s)-6] == '-' && s[len(s)-3] == '-' &&
		isAllDigits(s[len(s)-10:len(s)-6]) && isAllDigits(s[len(s)-5:len(s)-3]) && isAllDigits(s[len(s)-2:]) {
		return s[:len(s)-11]
	}
	// Match -latest
	if strings.HasSuffix(s, "-latest") && len(s) > 7 {
		return s[:len(s)-7]
	}
	return s
}

func isAllDigits(s string) bool {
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

func lookupMapPrice(models map[string]ModelPrice, candidates []string) (ModelPrice, bool) {
	if len(models) == 0 {
		return ModelPrice{}, false
	}
	for _, c := range candidates {
		if p, ok := models[c]; ok && p.IsValid() {
			return p, true
		}
	}
	// Case-insensitive fallback scan when caller provided mixed-case keys.
	for _, c := range candidates {
		for k, p := range models {
			if strings.EqualFold(k, c) && p.IsValid() {
				return p, true
			}
		}
	}
	return ModelPrice{}, false
}

// FindOverride finds the most specific matching PriceOverride for modelID using normalized candidates.
func FindOverride(overrides map[string]PriceOverride, modelID string) (PriceOverride, bool) {
	if len(overrides) == 0 {
		return PriceOverride{}, false
	}
	candidates := NormalizeModelCandidates(modelID)
	for _, c := range candidates {
		if ov, ok := overrides[c]; ok {
			return ov, true
		}
	}
	for _, c := range candidates {
		for k, ov := range overrides {
			if strings.EqualFold(k, c) {
				return ov, true
			}
		}
	}
	return PriceOverride{}, false
}

func lookupChannelMultiplier(multipliers map[string]float64, req LookupRequest) (float64, bool) {
	if len(multipliers) == 0 {
		return 1.0, false
	}
	keys := make([]string, 0, 3)
	if gw := strings.ToLower(strings.TrimSpace(req.GatewayHost)); gw != "" {
		keys = append(keys, gw)
	}
	if prov := strings.ToLower(strings.TrimSpace(req.Provider)); prov != "" {
		keys = append(keys, prov)
	}
	rawModel := strings.ToLower(strings.TrimSpace(req.ModelID))
	if idx := strings.Index(rawModel, "/"); idx > 0 {
		keys = append(keys, rawModel[:idx])
	}

	for _, key := range keys {
		if m, ok := multipliers[key]; ok && !math.IsNaN(m) && !math.IsInf(m, 0) && m >= 0 {
			return m, true
		}
		for mk, m := range multipliers {
			if strings.EqualFold(strings.TrimSpace(mk), key) && !math.IsNaN(m) && !math.IsInf(m, 0) && m >= 0 {
				return m, true
			}
		}
	}
	return 1.0, false
}

// LookupPrice resolves model pricing across the four tiers:
//  1. User price overrides (single-field inherits lower tiers, skips channel multipliers, TrustTier=4).
//     NOTE: A contextWindow-only override does NOT trigger Tier 1.
//  2. Channel multiplier applied to base catalog/builtin price (TrustTier=4).
//  3. Live cached pricing catalog (TrustTier=3).
//  4. Pure Go BuiltinCatalog fallback (TrustTier=2).
func LookupPrice(req LookupRequest) LookupResult {
	candidates := NormalizeModelCandidates(req.ModelID)
	if len(candidates) == 0 {
		return LookupResult{Source: "unknown", Estimated: true, Multiplier: 1.0}
	}

	// Resolve lower-tier base price (Tier 3 live catalog -> Tier 4 builtin).
	var basePrice ModelPrice
	baseTier := 0
	baseSource := "unknown"
	baseFound := false

	if req.Catalog != nil && len(req.Catalog.Models) > 0 {
		if p, ok := lookupMapPrice(req.Catalog.Models, candidates); ok {
			basePrice = p
			baseTier = 3
			baseSource = "catalog"
			baseFound = true
		}
	}
	if !baseFound {
		builtin := BuiltinCatalog()
		if p, ok := lookupMapPrice(builtin.Models, candidates); ok {
			basePrice = p
			baseTier = 2
			baseSource = "builtin"
			baseFound = true
		}
	}

	// Tier 1: Price overrides (ONLY when at least one price field is explicitly non-nil).
	if ov, ok := FindOverride(req.Overrides, req.ModelID); ok && ov.HasPriceFields() {
		p := basePrice
		applyField := func(dst, lcDst *float64, baseVal float64, val *float64) {
			if val == nil || math.IsNaN(*val) || math.IsInf(*val, 0) || *val < 0 {
				return
			}
			*dst = *val
			if *lcDst > 0 {
				if *val == 0 {
					*lcDst = 0
				} else if baseVal > 0 {
					*lcDst = *lcDst * (*val / baseVal)
				} else {
					*lcDst = *val
				}
			}
		}
		applyField(&p.InputPer1M, &p.LongContextInputPer1M, basePrice.InputPer1M, ov.Input)
		applyField(&p.OutputPer1M, &p.LongContextOutputPer1M, basePrice.OutputPer1M, ov.Output)
		applyField(&p.CacheReadPer1M, &p.LongContextCacheReadPer1M, basePrice.CacheReadPer1M, ov.CacheRead)
		applyField(&p.CacheWrite5mPer1M, &p.LongContextCacheWrite5mPer1M, basePrice.CacheWrite5mPer1M, ov.CacheWrite5m)
		applyField(&p.CacheWrite1hPer1M, &p.LongContextCacheWrite1hPer1M, basePrice.CacheWrite1hPer1M, ov.CacheWrite1h)

		return LookupResult{
			Price:      p,
			TrustTier:  4,
			Source:     "override",
			Estimated:  false,
			Multiplier: 1.0,
			Found:      true,
		}
	}

	// Tier 2: Channel multiplier over base price (when base price exists).
	if baseFound {
		if mult, ok := lookupChannelMultiplier(req.ChannelMultipliers, req); ok {
			return LookupResult{
				Price:      basePrice.Scale(mult),
				TrustTier:  4,
				Source:     "channel_multiplier",
				Estimated:  baseSource == "builtin",
				Multiplier: mult,
				Found:      true,
			}
		}
	}

	// Tier 3 (live catalog) or Tier 4 (builtin).
	if baseFound {
		return LookupResult{
			Price:      basePrice,
			TrustTier:  baseTier,
			Source:     baseSource,
			Estimated:  true,
			Multiplier: 1.0,
			Found:      true,
		}
	}

	return LookupResult{
		Source:     "unknown",
		TrustTier:  0,
		Estimated:  true,
		Multiplier: 1.0,
		Found:      false,
	}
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

// ResolveContextWindow resolves the effective context window limit strictly following:
// override(contextWindow) > host > model_tag([1m]) > catalog(max_input_tokens) > builtin(DefaultContextWindow) > unknown("").
func ResolveContextWindow(modelID string, overrideWin int64, hostLimit int64, catalog *Catalog) (limit int64, source string) {
	if overrideWin > 0 {
		return overrideWin, "override"
	}
	if hostLimit > 0 {
		return hostLimit, "host"
	}
	if tagWin := parseModelTagContextWindow(modelID); tagWin > 0 {
		return tagWin, "model_tag"
	}
	candidates := NormalizeModelCandidates(modelID)
	if catalog != nil && len(catalog.Models) > 0 {
		if p, ok := lookupMapPrice(catalog.Models, candidates); ok && p.ContextWindow > 0 {
			return p.ContextWindow, "catalog"
		}
	}
	builtin := BuiltinCatalog()
	if p, ok := lookupMapPrice(builtin.Models, candidates); ok && p.ContextWindow > 0 {
		return p.ContextWindow, "builtin"
	}
	if fallback := hud.DefaultContextWindow(modelID); fallback > 0 {
		return fallback, "builtin"
	}
	return 0, ""
}
