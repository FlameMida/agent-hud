package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

type settingsEffortEntry struct {
	modNano       int64
	size          int64
	topLevel      string
	modelSettings map[string]string
}

// SettingsEffortCache caches effortLevel and modelSettings[modelID].effortLevel from
// ${CLAUDE_CONFIG_DIR:-~/.claude}/settings.json keyed by (path, mtime, size).
type SettingsEffortCache struct {
	mu      sync.Mutex
	entries map[string]settingsEffortEntry
}

// NewSettingsEffortCache constructs an empty thread-safe Claude settings effort cache.
func NewSettingsEffortCache() *SettingsEffortCache {
	return &SettingsEffortCache{
		entries: make(map[string]settingsEffortEntry),
	}
}

func resolveClaudeSettingsPath(env map[string]string) string {
	if env != nil {
		if dir := strings.TrimSpace(env["CLAUDE_CONFIG_DIR"]); dir != "" {
			return filepath.Join(dir, "settings.json")
		}
		if h := strings.TrimSpace(env["HOME"]); h != "" {
			return filepath.Join(h, ".claude", "settings.json")
		}
		if h := strings.TrimSpace(env["USERPROFILE"]); h != "" {
			return filepath.Join(h, ".claude", "settings.json")
		}
		return ""
	}
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return filepath.Join(dir, "settings.json")
	}
	if h := paths.HomeDir(nil); h != "" {
		return filepath.Join(h, ".claude", "settings.json")
	}
	return ""
}

// Lookup returns (modelSpecificEffort, topLevelEffort) from Claude's settings.json.
// Missing or malformed settings.json silently returns ("", "").
func (c *SettingsEffortCache) Lookup(env map[string]string, modelID string) (modelEffort, topEffort string) {
	if c == nil {
		return "", ""
	}
	sp := resolveClaudeSettingsPath(env)
	if sp == "" {
		return "", ""
	}
	fi, err := os.Stat(sp)
	if err != nil || fi.IsDir() {
		return "", ""
	}

	c.mu.Lock()
	ent, hit := c.entries[sp]
	c.mu.Unlock()

	if !hit || ent.modNano != fi.ModTime().UnixNano() || ent.size != fi.Size() {
		parsed := readClaudeSettingsEffort(sp)
		parsed.modNano = fi.ModTime().UnixNano()
		parsed.size = fi.Size()
		c.mu.Lock()
		if len(c.entries) >= 16 {
			clear(c.entries)
		}
		c.entries[sp] = parsed
		c.mu.Unlock()
		ent = parsed
	}

	topEffort = ent.topLevel
	mid := strings.TrimSpace(modelID)
	if mid != "" && len(ent.modelSettings) > 0 {
		if v, ok := ent.modelSettings[mid]; ok {
			modelEffort = v
		} else {
			low := strings.ToLower(mid)
			for k, v := range ent.modelSettings {
				if strings.ToLower(k) == low {
					modelEffort = v
					break
				}
			}
		}
	}
	return modelEffort, topEffort
}

func readClaudeSettingsEffort(path string) settingsEffortEntry {
	var out settingsEffortEntry
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var doc struct {
		EffortLevel   string `json:"effortLevel"`
		ModelSettings map[string]struct {
			EffortLevel string `json:"effortLevel"`
		} `json:"modelSettings"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return out
	}
	out.topLevel = strings.TrimSpace(doc.EffortLevel)
	if len(doc.ModelSettings) > 0 {
		out.modelSettings = make(map[string]string, len(doc.ModelSettings))
		for k, v := range doc.ModelSettings {
			if lvl := strings.TrimSpace(v.EffortLevel); lvl != "" {
				out.modelSettings[k] = lvl
			}
		}
	}
	return out
}

// ResolveEffortChain resolves Claude thinking/effort across all 5 tiers using strict 3-state semantics:
//   - Tier 1: stdin effort.level / model.effort -> thinking.enabled (false stops; true does NOT fabricate) -> thinking.level / model.thinking
//   - Tier 2: transcript current-model latest turn effort
//   - Tier 3: CLAUDE_CODE_EFFORT_LEVEL env var
//   - Tier 4: settings.json modelSettings[modelID].effortLevel -> top-level effortLevel
//   - Tier 5: explicit effort suffix on modelID
//
// Any tier returning hud.EffortDisabled halts fallback immediately.
func ResolveEffortChain(
	stdinEffort, stdinThinking string,
	thinkingEnabled *bool,
	transcriptEffort string,
	env map[string]string,
	modelID string,
	settingsReader *SettingsEffortCache,
) (hud.EffortState, string) {
	// Tier 1a: stdin explicit effort
	if st, tok := hud.ResolveEffortToken(stdinEffort); st != hud.EffortUnset {
		return st, tok
	}
	// Tier 1b: stdin thinking.enabled == false explicitly disables thinking/effort
	if thinkingEnabled != nil && !*thinkingEnabled {
		return hud.EffortDisabled, ""
	}
	// Tier 1c: stdin explicit thinking level
	if st, tok := hud.ResolveEffortToken(stdinThinking); st != hud.EffortUnset {
		return st, tok
	}

	// Tier 2: transcript latest turn effort (matching current model)
	if st, tok := hud.ResolveEffortToken(transcriptEffort); st != hud.EffortUnset {
		return st, tok
	}

	// Tier 3: environment variable CLAUDE_CODE_EFFORT_LEVEL
	if env != nil {
		if raw, ok := env["CLAUDE_CODE_EFFORT_LEVEL"]; ok {
			if st, tok := hud.ResolveEffortToken(raw); st != hud.EffortUnset {
				return st, tok
			}
		}
	}

	// Tier 4: settings.json (modelSettings[modelID].effortLevel > top-level effortLevel)
	if settingsReader != nil {
		modEff, topEff := settingsReader.Lookup(env, modelID)
		if st, tok := hud.ResolveEffortToken(modEff); st != hud.EffortUnset {
			return st, tok
		}
		if st, tok := hud.ResolveEffortToken(topEff); st != hud.EffortUnset {
			return st, tok
		}
	}

	// Tier 5: model ID explicit suffix
	if tok := extractModelIDEffortSuffix(modelID); tok != "" {
		return hud.EffortSet, tok
	}

	return hud.EffortUnset, ""
}

// ResolveEffort returns the resolved canonical effort string (or "" when unset or disabled).
func ResolveEffort(
	stdinEffort, stdinThinking string,
	thinkingEnabled *bool,
	transcriptEffort string,
	env map[string]string,
	modelID string,
	settingsReader *SettingsEffortCache,
) string {
	st, tok := ResolveEffortChain(stdinEffort, stdinThinking, thinkingEnabled, transcriptEffort, env, modelID, settingsReader)
	if st == hud.EffortSet {
		return tok
	}
	return ""
}

func extractModelIDEffortSuffix(modelID string) string {
	s := strings.ToLower(strings.TrimSpace(modelID))
	if s == "" {
		return ""
	}
	// Check parenthesized suffix like "claude-opus-4-6 (xhigh)"
	if open := strings.LastIndex(s, "("); open >= 0 && strings.HasSuffix(s, ")") {
		inner := strings.TrimSpace(s[open+1 : len(s)-1])
		if isKnownEffortLevel(inner) {
			return inner
		}
	}
	// Check hyphen/colon/underscore suffixes like "-xhigh", "-high", "-max", "-medium", "-low", "-minimal".
	for _, level := range []string{"xhigh", "minimal", "medium", "high", "low", "max"} {
		if strings.HasSuffix(s, "-"+level) || strings.HasSuffix(s, ":"+level) || strings.HasSuffix(s, "_"+level) {
			return level
		}
	}
	return ""
}

func isKnownEffortLevel(s string) bool {
	switch s {
	case "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}
