package pi

import (
	"bytes"
	"encoding/json"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

const jsMaxSafeInteger int64 = 9007199254740991 // (1 << 53) - 1

type piSettingsCacheEntry struct {
	modNano       int64
	size          int64
	hasCompaction bool
	compactionObj map[string]json.RawMessage
}

// SettingsCompactionCache caches trusted global Pi settings.json compaction fields
// keyed by (path, mtime, size), faithfully reproducing Pi 1.12.0 getCompactionEnabled()
// and getCompactionSettings(model) semantics.
type SettingsCompactionCache struct {
	mu      sync.Mutex
	entries map[string]piSettingsCacheEntry
}

// NewSettingsCompactionCache constructs a thread-safe Pi compaction settings cache.
func NewSettingsCompactionCache() *SettingsCompactionCache {
	return &SettingsCompactionCache{
		entries: make(map[string]piSettingsCacheEntry),
	}
}

func resolvePiGlobalSettingsPath(env map[string]string) string {
	if env == nil {
		return ""
	}
	if dir := strings.TrimSpace(env["PI_CODING_AGENT_DIR"]); dir != "" {
		return filepath.Join(filepath.Clean(dir), "settings.json")
	}
	if h := strings.TrimSpace(env["HOME"]); h != "" {
		return filepath.Join(filepath.Clean(h), ".pi", "agent", "settings.json")
	}
	if h := strings.TrimSpace(env["USERPROFILE"]); h != "" {
		return filepath.Join(filepath.Clean(h), ".pi", "agent", "settings.json")
	}
	return ""
}

// Lookup evaluates Pi 1.12.0 compaction settings from trusted global settings.json ONLY
// (untrusted <cwd>/.pi/settings.json is never read).
func (c *SettingsCompactionCache) Lookup(env map[string]string, provider, modelID string) *hud.HostContextHints {
	hints := &hud.HostContextHints{}
	if c == nil || env == nil {
		return hints
	}
	sp := resolvePiGlobalSettingsPath(env)
	if sp == "" {
		return hints
	}
	fi, err := os.Stat(sp)
	if err != nil || fi.IsDir() {
		return hints
	}

	c.mu.Lock()
	ent, hit := c.entries[sp]
	c.mu.Unlock()

	if !hit || ent.modNano != fi.ModTime().UnixNano() || ent.size != fi.Size() {
		parsed := readPiSettingsEntry(sp)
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

	if !ent.hasCompaction || len(ent.compactionObj) == 0 {
		return hints
	}

	evalPiCompactionObject(ent.compactionObj, provider, modelID, hints)
	return hints
}

func readPiSettingsEntry(path string) piSettingsCacheEntry {
	var out piSettingsCacheEntry
	raw, err := paths.ReadBoundedRegularFile(path, paths.BoundedReadOptions{
		MaxBytes: paths.MaxConfigFileBytes,
	})
	if err != nil {
		return out
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(raw, &root) != nil {
		return out
	}
	compRaw, ok := root["compaction"]
	if !ok {
		return out
	}
	compObj, isObj := decodePlainJSONObject(compRaw)
	if !isObj {
		// Pi 1.12.0: non-object top-level compaction (null, 123, [], etc.) falls back to defaults.
		return out
	}
	out.hasCompaction = true
	out.compactionObj = compObj
	return out
}

func evalPiCompactionObject(comp map[string]json.RawMessage, provider, modelID string, hints *hud.HostContextHints) {
	// Step A: Throwing validation (executed strictly BEFORE checking `enabled`, matching Pi 1.12.0!).
	var topReserve *int64
	if rawRes, exists := comp["reserveTokens"]; exists {
		v, valid := parsePiNonNegSafeInt(rawRes)
		if !valid {
			hints.PiInvalidCompactionSetting = true
			return
		}
		topReserve = &v
	}
	if rawKeep, exists := comp["keepRecentTokens"]; exists {
		if _, valid := parsePiNonNegSafeInt(rawKeep); !valid {
			hints.PiInvalidCompactionSetting = true
			return
		}
	}

	var ovReserve *int64
	if rawOverrides, exists := comp["modelOverrides"]; exists {
		if ovMap, isObj := decodePlainJSONObject(rawOverrides); isObj {
			prov := strings.TrimSpace(provider)
			mid := strings.TrimSpace(modelID)
			if prov != "" && mid != "" {
				key := prov + "/" + mid
				if rawModelOv, found := ovMap[key]; found {
					modelOv, isPlainObj := decodePlainJSONObject(rawModelOv)
					if !isPlainObj {
						hints.PiInvalidCompactionSetting = true
						return
					}
					if rawRes, hasRes := modelOv["reserveTokens"]; hasRes {
						v, valid := parsePiNonNegSafeInt(rawRes)
						if !valid {
							hints.PiInvalidCompactionSetting = true
							return
						}
						ovReserve = &v
					}
					if rawKeep, hasKeep := modelOv["keepRecentTokens"]; hasKeep {
						if _, valid := parsePiNonNegSafeInt(rawKeep); !valid {
							hints.PiInvalidCompactionSetting = true
							return
						}
					}
					// modelOverrides[provider/id].enabled is intentionally ignored (Pi 1.12.0).
				}
			}
		}
	}

	// Step B: Top-level `compaction.enabled` using JS `enabled ?? true` + `!settings.enabled` truthiness.
	enabled := true
	if rawEn, exists := comp["enabled"]; exists {
		enabled = evalPiEnabledJS(rawEn)
	}
	hints.AutoCompactDisabled = !enabled

	// Step C: Resolve explicit reserve (override > top-level; explicit 0 is distinct from omitted).
	if ovReserve != nil {
		v := *ovReserve
		hints.PiReserveTokens = &v
		hints.PiHasExplicitReserve = true
	} else if topReserve != nil {
		v := *topReserve
		hints.PiReserveTokens = &v
		hints.PiHasExplicitReserve = true
	}
}

func decodePlainJSONObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// parseBoundedPiRat guards math/big.Rat.SetString against huge-exponent JSON numbers (e.g. 1e999999999).
func parseBoundedPiRat(s string) (*big.Rat, bool) {
	if len(s) == 0 || len(s) > 128 {
		return nil, false
	}
	if idx := strings.IndexAny(s, "eE"); idx >= 0 {
		mantissa := s[:idx]
		allZero := true
		for i := 0; i < len(mantissa); i++ {
			ch := mantissa[i]
			if ch >= '1' && ch <= '9' {
				allZero = false
				break
			}
		}
		exp, err := strconv.ParseInt(s[idx+1:], 10, 64)
		if err != nil {
			if allZero {
				return big.NewRat(0, 1), true
			}
			return nil, false
		}
		if allZero {
			return big.NewRat(0, 1), true
		}
		if exp < -30 || exp > 30 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(s)
}

// parsePiNonNegSafeInt checks whether raw is a JSON number representing a finite integer in [0, 2^53-1].
// Rejects null, booleans, strings, arrays, objects, negative numbers, fractional numbers, and > MAX_SAFE_INTEGER.
func parsePiNonNegSafeInt(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return 0, false
	}
	// Must start with digit or '-' (not '"', 't', 'f', 'n', '[', '{').
	first := trimmed[0]
	if first != '-' && (first < '0' || first > '9') {
		return 0, false
	}
	// Validate strict JSON number syntax via json.Unmarshal into json.Number.
	var num json.Number
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&num); err != nil {
		return 0, false
	}
	rat, ok := parseBoundedPiRat(string(num))
	if !ok || !rat.IsInt() {
		return 0, false
	}
	n := rat.Num()
	if n.Sign() < 0 || !n.IsInt64() {
		return 0, false
	}
	val := n.Int64()
	if val > jsMaxSafeInteger {
		return 0, false
	}
	return val, true
}

// evalPiEnabledJS faithfully reproduces JS `(settings.compaction?.enabled ?? true)` truthiness:
//   - null -> true (due to ?? true)
//   - false, 0, 0.0, -0, "" -> false
//   - true, non-zero numbers, non-empty strings (including "false"), objects {}, arrays [] -> true
func evalPiEnabledJS(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return true
	}
	switch trimmed[0] {
	case 't':
		return true
	case 'f':
		return false
	case '{', '[':
		return true
	case '"':
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s != ""
		}
		return true
	default:
		// JSON number in JS is IEEE-754 float64: falsy iff numerically 0 (or underflows to 0) / NaN.
		f, err := strconv.ParseFloat(string(trimmed), 64)
		if err == nil || err == strconv.ErrRange {
			return f != 0 && !math.IsNaN(f)
		}
		return true
	}
}
