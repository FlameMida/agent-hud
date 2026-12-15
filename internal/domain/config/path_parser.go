package config

import (
	"fmt"
	"strings"
)

func isPricingOverrideField(s string) bool {
	switch s {
	case "input", "output", "cacheRead", "cacheWrite5m", "cacheWrite1h", "contextWindow":
		return true
	default:
		return false
	}
}

// ParseConfigPath parses either a dot-separated path (e.g. "pricing.overrides.gpt-5.4.input")
// or an RFC 6901 JSON Pointer (e.g. "/pricing/overrides/anthropic~1claude-opus-4-6/input")
// into unescaped path segments.
func ParseConfigPath(raw string) ([]string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return nil, fmt.Errorf("config key path cannot be empty")
	}

	if strings.HasPrefix(path, "/") {
		if path == "/" {
			return nil, fmt.Errorf("invalid RFC 6901 config path %q", raw)
		}
		rawTokens := strings.Split(path[1:], "/")
		parts := make([]string, 0, len(rawTokens))
		for _, tok := range rawTokens {
			if tok == "" {
				return nil, fmt.Errorf("invalid RFC 6901 config path %q: empty segment", raw)
			}
			unescaped, err := unescapeRFC6901Token(tok)
			if err != nil {
				return nil, fmt.Errorf("invalid RFC 6901 config path %q: %w", raw, err)
			}
			parts = append(parts, unescaped)
		}
		return parts, nil
	}

	rawParts := strings.Split(path, ".")
	for _, p := range rawParts {
		if p == "" {
			return nil, fmt.Errorf("invalid config path %q", raw)
		}
	}
	return normalizeDottedMapKeys(rawParts), nil
}

func unescapeRFC6901Token(tok string) (string, error) {
	if !strings.Contains(tok, "~") {
		return tok, nil
	}
	var b strings.Builder
	b.Grow(len(tok))
	for i := 0; i < len(tok); i++ {
		if tok[i] != '~' {
			b.WriteByte(tok[i])
			continue
		}
		if i+1 >= len(tok) {
			return "", fmt.Errorf("dangling '~' escape in token %q", tok)
		}
		switch tok[i+1] {
		case '0':
			b.WriteByte('~')
		case '1':
			b.WriteByte('/')
		default:
			return "", fmt.Errorf("invalid escape '~%c' in token %q", tok[i+1], tok)
		}
		i++
	}
	return b.String(), nil
}

// normalizeDottedMapKeys reassembles dotted model IDs or hostnames inside map keys
// such as pricing.overrides.gpt-5.4.contextWindow or pricing.channelMultipliers.api.relay.com.
func normalizeDottedMapKeys(parts []string) []string {
	offset := 0
	if len(parts) >= 3 && parts[0] == "hostOverrides" {
		offset = 2
	}
	rem := parts[offset:]
	if len(rem) >= 3 && rem[0] == "pricing" && rem[1] == "overrides" {
		tail := rem[2:]
		if len(tail) >= 2 && isPricingOverrideField(tail[len(tail)-1]) {
			modelKey := strings.Join(tail[:len(tail)-1], ".")
			out := make([]string, 0, offset+4)
			out = append(out, parts[:offset+2]...)
			out = append(out, modelKey, tail[len(tail)-1])
			return out
		}
		modelKey := strings.Join(tail, ".")
		out := make([]string, 0, offset+3)
		out = append(out, parts[:offset+2]...)
		out = append(out, modelKey)
		return out
	}
	if len(rem) >= 3 && rem[0] == "pricing" && rem[1] == "channelMultipliers" {
		hostKey := strings.Join(rem[2:], ".")
		out := make([]string, 0, offset+3)
		out = append(out, parts[:offset+2]...)
		out = append(out, hostKey)
		return out
	}
	return parts
}
