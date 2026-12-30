package claude

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

type parsedAutoCompactWindow struct {
	tokens  int64
	isAuto  bool
	present bool
}

type settingsEffortEntry struct {
	modNano            int64
	size               int64
	topLevel           string
	modelSettings      map[string]string
	autoCompactEnabled *bool
	topAutoCompactWin  parsedAutoCompactWindow
	modelAutoCompact   map[string]parsedAutoCompactWindow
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

func (c *SettingsEffortCache) loadEntry(env map[string]string) (settingsEffortEntry, bool) {
	if c == nil {
		return settingsEffortEntry{}, false
	}
	sp := resolveClaudeSettingsPath(env)
	if sp == "" {
		return settingsEffortEntry{}, false
	}
	fi, err := os.Stat(sp)
	if err != nil || fi.IsDir() {
		return settingsEffortEntry{}, false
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
	return ent, true
}

// Lookup returns (modelSpecificEffort, topLevelEffort) from Claude's settings.json.
// Missing or malformed settings.json silently returns ("", "").
func (c *SettingsEffortCache) Lookup(env map[string]string, modelID string) (modelEffort, topEffort string) {
	ent, ok := c.loadEntry(env)
	if !ok {
		return "", ""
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

// LookupCompaction returns (autoCompactEnabled, effectiveAutoCompactWindow) from Claude's
// user settings.json independently of effort resolution.
// modelSettings[canonicalModel].autoCompactWindow takes precedence over top-level autoCompactWindow;
// setting it to "auto" explicitly clears any top-level autoCompactWindow in the same file.
func (c *SettingsEffortCache) LookupCompaction(env map[string]string, modelID string) (autoCompactEnabled *bool, window int64) {
	ent, ok := c.loadEntry(env)
	if !ok {
		return nil, 0
	}
	if ent.autoCompactEnabled != nil {
		v := *ent.autoCompactEnabled
		autoCompactEnabled = &v
	}

	// Model-specific override takes precedence over top-level autoCompactWindow.
	if mid := strings.TrimSpace(modelID); mid != "" && len(ent.modelAutoCompact) > 0 {
		if mWin, found := lookupClaudeModelAutoCompact(ent.modelAutoCompact, mid); found && mWin.present {
			if mWin.isAuto {
				return autoCompactEnabled, 0
			}
			return autoCompactEnabled, mWin.tokens
		}
	}
	if ent.topAutoCompactWin.present && !ent.topAutoCompactWin.isAuto {
		return autoCompactEnabled, ent.topAutoCompactWin.tokens
	}
	return autoCompactEnabled, 0
}

func canonicalClaudeSettingsModelKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if idx := strings.IndexAny(s, "[("); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(s, ":1m")
	s = strings.TrimSuffix(s, "-1m")
	return strings.TrimSpace(s)
}

func lookupClaudeModelAutoCompact(m map[string]parsedAutoCompactWindow, modelID string) (parsedAutoCompactWindow, bool) {
	if v, ok := m[modelID]; ok {
		return v, true
	}
	low := strings.ToLower(modelID)
	for k, v := range m {
		if strings.ToLower(k) == low {
			return v, true
		}
	}
	canon := canonicalClaudeSettingsModelKey(modelID)
	if canon != "" {
		for k, v := range m {
			if canonicalClaudeSettingsModelKey(k) == canon {
				return v, true
			}
		}
		fam := hud.CanonicalModelFamily(modelID)
		if fam != "" {
			for k, v := range m {
				if hud.CanonicalModelFamily(k) == fam {
					return v, true
				}
			}
		}
	}
	return parsedAutoCompactWindow{}, false
}

func parseClaudeAutoCompactWindowString(raw string) (tokens int64, isAuto bool, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false, false
	}
	if strings.EqualFold(s, "auto") {
		return 0, true, true
	}
	last := s[len(s)-1]
	mult := int64(1)
	numPart := s
	switch last {
	case 'k', 'K':
		mult = 1_000
		numPart = strings.TrimSpace(s[:len(s)-1])
	case 'm', 'M':
		mult = 1_000_000
		numPart = strings.TrimSpace(s[:len(s)-1])
	}
	if numPart == "" || numPart[0] == '-' || numPart[0] == '+' {
		return 0, false, false
	}
	// Reject exponents or non-decimal syntax; allow digits and at most one decimal point.
	dotSeen := false
	hasDigit := false
	for i := 0; i < len(numPart); i++ {
		ch := numPart[i]
		if ch == '.' {
			if dotSeen || mult == 1 {
				return 0, false, false
			}
			dotSeen = true
			continue
		}
		if ch < '0' || ch > '9' {
			return 0, false, false
		}
		hasDigit = true
	}
	if !hasDigit {
		return 0, false, false
	}
	rat, valid := new(big.Rat).SetString(numPart)
	if !valid || rat.Sign() <= 0 {
		return 0, false, false
	}
	scaled := new(big.Rat).Mul(rat, big.NewRat(mult, 1))
	q := new(big.Int).Quo(scaled.Num(), scaled.Denom())
	if q.Sign() <= 0 || !q.IsInt64() {
		return 0, false, false
	}
	val := q.Int64()
	if val < 100_000 {
		val = 100_000
	}
	return val, false, true
}

func parseClaudeAutoCompactWindowRaw(raw json.RawMessage) parsedAutoCompactWindow {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return parsedAutoCompactWindow{}
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		tok, isAuto, ok := parseClaudeAutoCompactWindowString(s)
		if ok {
			return parsedAutoCompactWindow{tokens: tok, isAuto: isAuto, present: true}
		}
		return parsedAutoCompactWindow{}
	}
	// JSON number (guard against huge-exponent DoS before calling big.Rat.SetString)
	if len(trimmed) > 128 {
		return parsedAutoCompactWindow{}
	}
	if idx := strings.IndexAny(trimmed, "eE"); idx >= 0 {
		exp, err := strconv.ParseInt(trimmed[idx+1:], 10, 64)
		if err != nil || exp < -30 || exp > 30 {
			return parsedAutoCompactWindow{}
		}
	}
	rat, ok := new(big.Rat).SetString(trimmed)
	if !ok || rat.Sign() <= 0 {
		return parsedAutoCompactWindow{}
	}
	q := new(big.Int).Quo(rat.Num(), rat.Denom())
	if q.Sign() <= 0 || !q.IsInt64() {
		return parsedAutoCompactWindow{}
	}
	val := q.Int64()
	if val < 100_000 {
		val = 100_000
	}
	return parsedAutoCompactWindow{tokens: val, present: true}
}

func readClaudeSettingsEffort(path string) settingsEffortEntry {
	var out settingsEffortEntry
	raw, err := paths.ReadBoundedRegularFile(path, paths.BoundedReadOptions{
		MaxBytes: paths.MaxConfigFileBytes,
	})
	if err != nil {
		return out
	}
	var doc struct {
		EffortLevel        string          `json:"effortLevel"`
		AutoCompactEnabled *bool           `json:"autoCompactEnabled"`
		AutoCompactWindow  json.RawMessage `json:"autoCompactWindow"`
		ModelSettings      map[string]struct {
			EffortLevel       string          `json:"effortLevel"`
			AutoCompactWindow json.RawMessage `json:"autoCompactWindow"`
		} `json:"modelSettings"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return out
	}
	out.topLevel = strings.TrimSpace(doc.EffortLevel)
	if doc.AutoCompactEnabled != nil {
		v := *doc.AutoCompactEnabled
		out.autoCompactEnabled = &v
	}
	out.topAutoCompactWin = parseClaudeAutoCompactWindowRaw(doc.AutoCompactWindow)
	if len(doc.ModelSettings) > 0 {
		out.modelSettings = make(map[string]string, len(doc.ModelSettings))
		out.modelAutoCompact = make(map[string]parsedAutoCompactWindow, len(doc.ModelSettings))
		for k, v := range doc.ModelSettings {
			if lvl := strings.TrimSpace(v.EffortLevel); lvl != "" {
				out.modelSettings[k] = lvl
			}
			if acw := parseClaudeAutoCompactWindowRaw(v.AutoCompactWindow); acw.present {
				out.modelAutoCompact[k] = acw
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
