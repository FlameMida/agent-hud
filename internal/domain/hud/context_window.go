package hud

import "strings"

// DefaultContextWindow returns the conservative static fallback context window limit (in tokens)
// for known model families after stripping gateway prefixes (e.g. "magpie/google/models/...").
// Returns 0 for unknown models so callers never fabricate limits for unrecognized models.
func DefaultContextWindow(modelID string) int64 {
	raw := strings.ToLower(strings.TrimSpace(modelID))
	if raw == "" {
		return 0
	}

	// Check explicit [1m] or (1m) suffix before stripping brackets/prefixes.
	has1M := strings.Contains(raw, "[1m]") || strings.HasSuffix(raw, "-1m") || strings.HasSuffix(raw, ":1m")

	// Strip gateway path prefixes like "magpie/google/models/gemini-4-neon" or "openrouter/anthropic/claude-sonnet-4-5".
	if idx := strings.LastIndex(raw, "/"); idx >= 0 && idx+1 < len(raw) {
		raw = raw[idx+1:]
	}

	// Strip bracketed suffixes like "[1m]" after capturing has1M.
	if idx := strings.Index(raw, "["); idx >= 0 {
		raw = raw[:idx]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}

	// Handle internal Antigravity / Vertex enum style identifiers like "MODEL_GOOGLE_GEMINI_INTERNAL_BYOM".
	normalized := strings.ReplaceAll(raw, "_", "-")

	// Claude family.
	if strings.Contains(normalized, "claude-") || strings.HasPrefix(normalized, "claude") {
		if has1M {
			return 1_000_000
		}
		return 200_000
	}

	// Gemini family (all modern Gemini 2/2.5/3/4 and internal Gemini models default to 1M).
	if strings.Contains(normalized, "gemini") {
		return 1_000_000
	}

	// OpenAI GPT / o-series family.
	if strings.HasPrefix(normalized, "gpt-6") || strings.HasPrefix(normalized, "gpt-4.1") {
		return 1_000_000
	}
	if strings.HasPrefix(normalized, "gpt-5") {
		return 400_000
	}
	if strings.HasPrefix(normalized, "gpt-4o") || strings.HasPrefix(normalized, "gpt-4-turbo") {
		return 128_000
	}
	if strings.HasPrefix(normalized, "o1") || strings.HasPrefix(normalized, "o3") || strings.HasPrefix(normalized, "o4") {
		return 200_000
	}

	// GLM family.
	if strings.HasPrefix(normalized, "glm-5") || strings.HasPrefix(normalized, "glm-4.5") || strings.HasPrefix(normalized, "glm-4.7") {
		return 200_000
	}
	if strings.HasPrefix(normalized, "glm-4") {
		return 128_000
	}

	// DeepSeek family.
	if strings.HasPrefix(normalized, "deepseek") {
		return 128_000
	}

	return 0
}
