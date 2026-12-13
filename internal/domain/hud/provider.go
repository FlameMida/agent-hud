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

// QuotaScopeKey computes the isolated subscription quota storage scope key according to the
// four-host quota access matrix:
//   - Any host with billingMode == "api" returns "" (isolated; never reads/writes shared subscription snapshots).
//   - "agy" with billingMode == "subscription" returns "agy-<emailHash[:12]>" when emailHash is set, or "agy" otherwise.
//   - "agy" with unknown billingMode ("") returns "" (never borrows subscription snapshots).
//   - Official providers ("anthropic", "openai", "google") on Claude/Codex/Pi return "provider-<prov>"
//     preserving cross-host subscription sharing, while third-party gateways (e.g. openrouter, amazon-bedrock) return "".
func QuotaScopeKey(hostID, provider, modelID, billingMode, emailHash string) string {
	mode := strings.ToLower(strings.TrimSpace(billingMode))
	if mode == "api" {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(hostID))
	if host == "agy" {
		if mode != "subscription" {
			return ""
		}
		if h := sanitizeHashPrefix(emailHash, 12); h != "" {
			return "agy-" + h
		}
		return "agy"
	}

	prov := CanonicalProvider(host, provider, modelID)
	switch prov {
	case "anthropic", "openai", "google":
		return "provider-" + prov
	default:
		return ""
	}
}

func sanitizeHashPrefix(raw string, maxLen int) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || maxLen <= 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(maxLen)
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() >= maxLen {
				break
			}
		}
	}
	return b.String()
}
