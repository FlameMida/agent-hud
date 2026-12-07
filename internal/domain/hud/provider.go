package hud

import "strings"

// CanonicalProvider resolves the normalized cross-host quota snapshot provider scope.
//
// Rules:
//   - "agy" always returns "" (Antigravity quotas remain strictly host-scoped).
//   - "claude" always returns "anthropic".
//   - "codex" honors explicitProvider verbatim (normalized lowercase token) and defaults
//     to "openai" only when explicitProvider is empty.
//   - Other hosts honor explicitProvider verbatim (normalized lowercase token) so cloud
//     gateways like "openrouter" or "amazon-bedrock" never collide with "anthropic".
//   - Only when explicitProvider is empty and modelID starts with "claude-", falls back to "anthropic".
func CanonicalProvider(hostID, explicitProvider, modelID string) string {
	host := strings.ToLower(strings.TrimSpace(hostID))
	switch host {
	case "agy":
		return ""
	case "claude":
		return "anthropic"
	}

	if prov := sanitizeProviderToken(explicitProvider); prov != "" {
		return prov
	}
	if host == "codex" {
		return "openai"
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelID)), "claude-") {
		return "anthropic"
	}
	return ""
}

func sanitizeProviderToken(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
