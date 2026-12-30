package jsonc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/hujson"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
	"github.com/FlameMida/agent-hud/schemas"
)

const (
	defaultSchemaURL      = "https://github.com/FlameMida/agent-hud/schemas/config.schema.json"
	defaultConfigHeader   = "// agent-hud configuration (JSONC — comments are preserved on edits)\n"
	defaultConfigTemplate = `// agent-hud configuration (JSONC — comments are preserved on CLI edits)
{
  "preset": "full",
  "locale": "en",
  "hudLocale": "inherit"
}
`
)

// LoadStats exposes parse and memory-cache hit counts for diagnostics and tests.
type LoadStats struct {
	CacheHits  int64
	ParseCount int64
}

type fileFingerprint struct {
	exists bool
	size   int64
	sha256 [32]byte
}

type readFileSnap struct {
	fp  fileFingerprint
	raw []byte
	err error
}

type effectiveCacheKey struct {
	globalPath string
	undoPath   string
	wsPath     string
	globalFP   fileFingerprint
	undoFP     fileFingerprint
	wsFP       fileFingerprint
}

type effectiveCacheEntry struct {
	profile     config.Profile
	warnings    []config.SecurityWarning
	domainKey   string
	fileHash    string
	digestValid bool
	err         error
}

const maxEffectiveCacheEntries = 32

// Store reads and losslessly edits global config.jsonc and workspace .agent-hud.jsonc.
type Store struct {
	configDir      string
	mu             sync.Mutex
	cache          map[effectiveCacheKey]effectiveCacheEntry
	cacheHits      int64
	parseCount     int64
	writeFileHook  func(path string, data []byte) error
	beforeLockHook func(project bool)
}

// NewStore creates a JSONC config store rooted at configDir.
func NewStore(configDir string) *Store {
	return &Store{
		configDir: configDir,
		cache:     make(map[effectiveCacheKey]effectiveCacheEntry),
	}
}

// LoadStats returns cumulative LoadEffective parse and cache-hit statistics.
func (s *Store) LoadStats() LoadStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return LoadStats{
		CacheHits:  s.cacheHits,
		ParseCount: s.parseCount,
	}
}

func (s *Store) invalidateCache() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.cache)
}

func readFingerprint(path string) readFileSnap {
	if strings.TrimSpace(path) == "" {
		return readFileSnap{}
	}
	raw, err := paths.ReadBoundedRegularFile(path, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxConfigFileBytes,
		StrictSnapshot: true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return readFileSnap{err: err}
		}
		return readFileSnap{err: err}
	}
	return readFileSnap{
		fp: fileFingerprint{
			exists: true,
			size:   int64(len(raw)),
			sha256: sha256.Sum256(raw),
		},
		raw: raw,
	}
}

func cloneWarnings(in []config.SecurityWarning) []config.SecurityWarning {
	if len(in) == 0 {
		return nil
	}
	out := make([]config.SecurityWarning, len(in))
	copy(out, in)
	return out
}

func (s *Store) globalPaths() (cfgPath, undoPath string) {
	return filepath.Join(s.configDir, "config.jsonc"), filepath.Join(s.configDir, "config.undo.jsonc")
}

func (s *Store) projectPaths(cwd string) (cfgPath, undoPath string) {
	return filepath.Join(cwd, ".agent-hud.jsonc"), filepath.Join(cwd, ".agent-hud.undo.jsonc")
}

func (s *Store) targetPaths(targetProject bool, cwd string) (cfgPath, undoPath string, err error) {
	if targetProject {
		if strings.TrimSpace(cwd) == "" {
			return "", "", fmt.Errorf("workspace cwd is required for --project config")
		}
		p, u := s.projectPaths(cwd)
		return p, u, nil
	}
	if strings.TrimSpace(s.configDir) == "" {
		return "", "", fmt.Errorf("config directory is not configured")
	}
	p, u := s.globalPaths()
	return p, u, nil
}

// LoadEffective reads global config (or overridePath) and merges workspace .agent-hud.jsonc safely.
// Results are cached in memory keyed by the three-file content SHA-256 fingerprint (global, undo, workspace)
// to prevent same-second equal-length stale cache hits.
// - Explicit overridePath != "" missing returns an error wrapping os.ErrNotExist (fail-closed).
// - Corrupt workspace .agent-hud.jsonc returns (globalEffective, warnings, ErrWorkspaceConfigInvalid).
// - Corrupt global config.jsonc with valid sibling undo recovers and wraps ErrConfigRecoveredFromUndo.
func (s *Store) LoadEffective(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, error) {
	prof, warnings, _, _, _, err := s.LoadEffectiveWithDigest(cwd, overridePath)
	return prof, warnings, err
}

// LoadEffectiveWithDigest implements port.ConfigSnapshotLoader by computing both the effective
// Profile and pure-disk config domain digest from the exact same single file snapshot read.
func (s *Store) LoadEffectiveWithDigest(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, string, string, bool, error) {
	globalPath := overridePath
	undoPath := ""
	wsPath := ""
	if overridePath == "" {
		if s.configDir != "" {
			globalPath, undoPath = s.globalPaths()
		}
		if strings.TrimSpace(cwd) != "" {
			wsPath = filepath.Join(filepath.Clean(cwd), ".agent-hud.jsonc")
		}
	}

	gSnap := readFingerprint(globalPath)
	uSnap := readFingerprint(undoPath)
	wSnap := readFingerprint(wsPath)

	cacheable := (gSnap.err == nil || errors.Is(gSnap.err, os.ErrNotExist)) &&
		(uSnap.err == nil || errors.Is(uSnap.err, os.ErrNotExist)) &&
		(wSnap.err == nil || errors.Is(wSnap.err, os.ErrNotExist))

	key := effectiveCacheKey{
		globalPath: globalPath,
		undoPath:   undoPath,
		wsPath:     wsPath,
		globalFP:   gSnap.fp,
		undoFP:     uSnap.fp,
		wsFP:       wSnap.fp,
	}

	if cacheable {
		s.mu.Lock()
		if entry, ok := s.cache[key]; ok {
			s.cacheHits++
			s.mu.Unlock()
			return config.CloneProfile(entry.profile), cloneWarnings(entry.warnings), entry.domainKey, entry.fileHash, entry.digestValid, entry.err
		}
		s.mu.Unlock()
	}

	prof, warnings, loadErr := s.loadEffectiveFromSnaps(globalPath, gSnap, undoPath, uSnap, wsPath, wSnap, overridePath != "")
	domainKey, fileHash, digestValid := computeDigestFromSnaps(cwd, overridePath, gSnap, wSnap)
	if loadErr != nil {
		digestValid = false
		fileHash = ""
	}

	s.mu.Lock()
	s.parseCount++
	if cacheable {
		if s.cache == nil {
			s.cache = make(map[effectiveCacheKey]effectiveCacheEntry)
		}
		if len(s.cache) >= maxEffectiveCacheEntries {
			clear(s.cache)
		}
		s.cache[key] = effectiveCacheEntry{
			profile:     config.CloneProfile(prof),
			warnings:    cloneWarnings(warnings),
			domainKey:   domainKey,
			fileHash:    fileHash,
			digestValid: digestValid,
			err:         loadErr,
		}
	}
	s.mu.Unlock()

	return prof, warnings, domainKey, fileHash, digestValid, loadErr
}

func computeDigestFromSnaps(cwd string, overridePath string, gSnap, wSnap readFileSnap) (domainKey string, fileHash string, valid bool) {
	if overridePath != "" {
		clean := filepath.Clean(overridePath)
		if abs, err := filepath.Abs(clean); err == nil {
			clean = abs
		}
		if gSnap.err != nil {
			return "explicit:" + clean, "", false
		}
		return "explicit:" + clean, hex.EncodeToString(gSnap.fp.sha256[:]), true
	}
	key := "global"
	if strings.TrimSpace(cwd) != "" {
		key = "ws:" + filepath.Clean(cwd)
	}
	if (gSnap.err != nil && !errors.Is(gSnap.err, os.ErrNotExist)) ||
		(wSnap.err != nil && !errors.Is(wSnap.err, os.ErrNotExist)) {
		return key, "", false
	}
	h := sha256.New()
	h.Write([]byte("g:"))
	if gSnap.fp.exists {
		h.Write(gSnap.raw)
	}
	h.Write([]byte("\nw:"))
	if wSnap.fp.exists {
		h.Write(wSnap.raw)
	}
	return key, hex.EncodeToString(h.Sum(nil)), true
}

// ConfigDomainDigest computes a pure-disk SHA-256 digest identifying the active configuration
// domain and raw file contents (immune to same-second mtime collisions).
func (s *Store) ConfigDomainDigest(cwd string, overridePath string) (domainKey string, fileHash string, valid bool) {
	if overridePath != "" {
		clean := filepath.Clean(overridePath)
		if abs, err := filepath.Abs(clean); err == nil {
			clean = abs
		}
		gSnap := readFingerprint(clean)
		return computeDigestFromSnaps("", clean, gSnap, readFileSnap{})
	}
	globalPath := ""
	if s.configDir != "" {
		globalPath, _ = s.globalPaths()
	}
	wsPath := ""
	if strings.TrimSpace(cwd) != "" {
		wsPath = filepath.Join(filepath.Clean(cwd), ".agent-hud.jsonc")
	}
	gSnap := readFingerprint(globalPath)
	wSnap := readFingerprint(wsPath)
	return computeDigestFromSnaps(cwd, "", gSnap, wSnap)
}

// VerifyCurrentFileHash implements port.PricingPolicyVerifier by re-reading the pure-disk
// configuration digest for configDomainKey without trusting process-local caches or mtime.
func (s *Store) VerifyCurrentFileHash(configDomainKey string) (fileHash string, valid bool) {
	if s == nil {
		return "", false
	}
	switch {
	case strings.HasPrefix(configDomainKey, "explicit:"):
		_, h, v := s.ConfigDomainDigest("", strings.TrimPrefix(configDomainKey, "explicit:"))
		return h, v
	case strings.HasPrefix(configDomainKey, "ws:"):
		_, h, v := s.ConfigDomainDigest(strings.TrimPrefix(configDomainKey, "ws:"), "")
		return h, v
	default:
		_, h, v := s.ConfigDomainDigest("", "")
		return h, v
	}
}

var (
	_ port.PricingPolicyVerifier = (*Store)(nil)
	_ port.ConfigSnapshotLoader  = (*Store)(nil)
)

func (s *Store) loadEffectiveFromSnaps(globalPath string, gSnap readFileSnap, undoPath string, uSnap readFileSnap, wsPath string, wSnap readFileSnap, isOverride bool) (config.Profile, []config.SecurityWarning, error) {
	base, _ := config.PresetProfile("full")
	effective := base
	var recoveryErr error

	if globalPath != "" {
		if gSnap.err != nil {
			if errors.Is(gSnap.err, os.ErrNotExist) {
				if isOverride {
					// Explicit --config <path> missing MUST fail closed with os.ErrNotExist.
					return base, nil, fmt.Errorf("read explicit config %s: %w", globalPath, gSnap.err)
				}
			} else {
				origErr := fmt.Errorf("read config %s: %w", globalPath, gSnap.err)
				if !isOverride {
					if recProf, ok := tryLoadValidUndoSnap(base, undoPath, uSnap); ok {
						effective = recProf
						recoveryErr = fmt.Errorf("%w: %w", port.ErrConfigRecoveredFromUndo, origErr)
					} else {
						return base, nil, origErr
					}
				} else {
					return base, nil, origErr
				}
			}
		} else {
			parsed, _, pErr := parseProfileJSONC(gSnap.raw)
			if pErr == nil {
				pErr = config.ValidateProfile(parsed, false)
			}
			if pErr != nil {
				origErr := fmt.Errorf("parse config %s: %w", globalPath, pErr)
				if !isOverride {
					if recProf, ok := tryLoadValidUndoSnap(base, undoPath, uSnap); ok {
						effective = recProf
						recoveryErr = fmt.Errorf("%w: %w", port.ErrConfigRecoveredFromUndo, origErr)
					} else {
						return base, nil, origErr
					}
				} else {
					return base, nil, origErr
				}
			} else {
				effective = config.ApplyGlobalProfile(base, parsed)
			}
		}
	}

	if isOverride || wsPath == "" {
		return effective, nil, recoveryErr
	}

	if wSnap.err != nil {
		if errors.Is(wSnap.err, os.ErrNotExist) {
			return effective, nil, recoveryErr
		}
		return effective, nil, fmt.Errorf("%w: read workspace config %s: %w", port.ErrWorkspaceConfigInvalid, wsPath, wSnap.err)
	}

	wsProfile, hasCustomKey, pErr := parseProfileJSONC(wSnap.raw)
	if pErr != nil {
		return effective, nil, fmt.Errorf("%w: parse workspace config %s: %v", port.ErrWorkspaceConfigInvalid, wsPath, pErr)
	}
	// Strip forbidden workspace customSegments first to preserve SecurityWarnings, then directly validate the raw safe overlay.
	wsSafe := stripWorkspaceCustomSegments(wsProfile)
	merged, warnings := config.MergeWorkspaceOverlay(effective, wsProfile, hasCustomKey)
	for i := range warnings {
		warnings[i].SourcePath = wsPath
	}
	if vErr := config.ValidateProfile(wsSafe, true); vErr != nil {
		return effective, warnings, fmt.Errorf("%w: validate workspace config %s: %v", port.ErrWorkspaceConfigInvalid, wsPath, vErr)
	}
	if vErr := config.ValidateProfile(merged, false); vErr != nil {
		return effective, warnings, fmt.Errorf("%w: validate merged config %s: %v", port.ErrWorkspaceConfigInvalid, wsPath, vErr)
	}
	return merged, warnings, recoveryErr
}

func stripWorkspaceCustomSegments(ws config.Profile) config.Profile {
	cp := config.CloneProfile(ws)
	cp.CustomSegments = nil
	for _, ov := range cp.HostOverrides {
		if ov != nil {
			ov.CustomSegments = nil
		}
	}
	return cp
}

func tryLoadValidUndoSnap(base config.Profile, undoPath string, uSnap readFileSnap) (config.Profile, bool) {
	if strings.TrimSpace(undoPath) == "" || uSnap.err != nil {
		return config.Profile{}, false
	}
	parsed, _, pErr := parseProfileJSONC(uSnap.raw)
	if pErr != nil {
		return config.Profile{}, false
	}
	if vErr := config.ValidateProfile(parsed, false); vErr != nil {
		return config.Profile{}, false
	}
	return config.ApplyGlobalProfile(base, parsed), true
}

func parseProfileJSONC(raw []byte) (config.Profile, bool, error) {
	v, err := hujson.Parse(raw)
	if err != nil {
		return config.Profile{}, false, err
	}
	hasCustom := v.Find("/customSegments") != nil

	std := v.Clone()
	std.Standardize()
	if err := validateAndNormalizeProfileAST(&std, false, ""); err != nil {
		return config.Profile{}, hasCustom, err
	}

	var p config.Profile
	if err := json.Unmarshal(std.Pack(), &p); err != nil {
		return config.Profile{}, hasCustom, err
	}
	return p, hasCustom, nil
}

func validateAndNormalizeProfileAST(val *hujson.Value, inHostOverride bool, prefix string) error {
	obj, ok := val.Value.(*hujson.Object)
	if !ok {
		if prefix == "" {
			return fmt.Errorf("config root must be a JSON object")
		}
		return fmt.Errorf("%s must be a JSON object", strings.TrimSuffix(prefix, "."))
	}
	var seenHostOverrides, seenContext, seenBehavior bool
	for i := range obj.Members {
		nameLit, ok := obj.Members[i].Name.Value.(hujson.Literal)
		if !ok {
			continue
		}
		key := nameLit.String()
		mv := &obj.Members[i].Value
		switch {
		case strings.EqualFold(key, "hostOverrides"):
			if key != "hostOverrides" {
				return fmt.Errorf("non-canonical key %q at %s (expected \"hostOverrides\")", key, prefix)
			}
			if seenHostOverrides {
				return fmt.Errorf("duplicate key %q at %s", key, prefix)
			}
			seenHostOverrides = true
			if inHostOverride {
				return fmt.Errorf("nested hostOverrides is not allowed at %shostOverrides", prefix)
			}
			hoObj, ok := mv.Value.(*hujson.Object)
			if !ok {
				return fmt.Errorf("%shostOverrides must be a JSON object", prefix)
			}
			seenHosts := make([]string, 0, len(hoObj.Members))
			for j := range hoObj.Members {
				hLit, ok := hoObj.Members[j].Name.Value.(hujson.Literal)
				if !ok {
					continue
				}
				hostKey := hLit.String()
				if strings.TrimSpace(hostKey) == "" {
					return fmt.Errorf("hostOverrides host key cannot be empty")
				}
				for _, prev := range seenHosts {
					if strings.EqualFold(prev, hostKey) {
						return fmt.Errorf("duplicate hostOverrides key %q (conflicts with %q)", hostKey, prev)
					}
				}
				seenHosts = append(seenHosts, hostKey)
				if err := validateAndNormalizeProfileAST(&hoObj.Members[j].Value, true, "hostOverrides."+hostKey+"."); err != nil {
					return err
				}
			}
		case strings.EqualFold(key, "context"):
			if key != "context" {
				return fmt.Errorf("non-canonical key %q at %s (expected \"context\")", key, prefix)
			}
			if seenContext {
				return fmt.Errorf("duplicate key %q at %s", key, prefix)
			}
			seenContext = true
			if err := validateContextAST(mv, prefix+"context."); err != nil {
				return err
			}
		case strings.EqualFold(key, "behavior"):
			if key != "behavior" {
				return fmt.Errorf("non-canonical key %q at %s (expected \"behavior\")", key, prefix)
			}
			if seenBehavior {
				return fmt.Errorf("duplicate key %q at %s", key, prefix)
			}
			seenBehavior = true
			if err := validateBehaviorAST(mv, prefix+"behavior."); err != nil {
				return err
			}
		case key == "layout":
			if err := validateLayoutAST(mv, prefix+"layout."); err != nil {
				return err
			}
		case key == "theme":
			if err := validateThemeAST(mv, prefix+"theme."); err != nil {
				return err
			}
		case key == "update":
			if inHostOverride {
				return fmt.Errorf("%supdate is not allowed inside hostOverrides", prefix)
			}
			if err := validateUpdateAST(mv, prefix+"update."); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateContextAST(val *hujson.Value, prefix string) error {
	obj, ok := val.Value.(*hujson.Object)
	if !ok {
		return fmt.Errorf("%s must be a JSON object", strings.TrimSuffix(prefix, "."))
	}
	seenBudgetMode := false
	for i := range obj.Members {
		nameLit, ok := obj.Members[i].Name.Value.(hujson.Literal)
		if !ok {
			continue
		}
		key := nameLit.String()
		mv := &obj.Members[i].Value
		if strings.EqualFold(key, "budgetMode") {
			if key != "budgetMode" {
				return fmt.Errorf("non-canonical key %q at %s (expected \"budgetMode\")", key, prefix)
			}
			if seenBudgetMode {
				return fmt.Errorf("duplicate key %q at %s", key, prefix)
			}
			seenBudgetMode = true
			if err := validateNonEmptyJSONString(mv, prefix+key); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateBehaviorAST(val *hujson.Value, prefix string) error {
	obj, ok := val.Value.(*hujson.Object)
	if !ok {
		return fmt.Errorf("%s must be a JSON object", strings.TrimSuffix(prefix, "."))
	}
	seenAgyLocalDb := false
	for i := range obj.Members {
		nameLit, ok := obj.Members[i].Name.Value.(hujson.Literal)
		if !ok {
			continue
		}
		key := nameLit.String()
		mv := &obj.Members[i].Value
		if strings.EqualFold(key, "agyLocalDb") {
			if key != "agyLocalDb" {
				return fmt.Errorf("non-canonical key %q at %s (expected \"agyLocalDb\")", key, prefix)
			}
			if seenAgyLocalDb {
				return fmt.Errorf("duplicate key %q at %s", key, prefix)
			}
			seenAgyLocalDb = true
			if err := validateJSONBool(mv, prefix+key); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateJSONBool(val *hujson.Value, field string) error {
	lit, ok := val.Value.(hujson.Literal)
	if !ok {
		return fmt.Errorf("%s must be a JSON boolean", field)
	}
	raw := string(lit)
	if raw != "true" && raw != "false" {
		return fmt.Errorf("%s must be a JSON boolean", field)
	}
	return nil
}

func validateUpdateAST(val *hujson.Value, prefix string) error {
	obj, ok := val.Value.(*hujson.Object)
	if !ok {
		return fmt.Errorf("%s must be a JSON object", strings.TrimSuffix(prefix, "."))
	}
	for i := range obj.Members {
		nameLit, ok := obj.Members[i].Name.Value.(hujson.Literal)
		if !ok {
			continue
		}
		key := nameLit.String()
		mv := &obj.Members[i].Value
		switch key {
		case "mode":
			if err := validateNonEmptyJSONString(mv, prefix+key); err != nil {
				return err
			}
		case "checkIntervalHours":
			if err := normalizeExactIntLiteral(mv, prefix+key); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateLayoutAST(val *hujson.Value, prefix string) error {
	obj, ok := val.Value.(*hujson.Object)
	if !ok {
		return fmt.Errorf("%s must be a JSON object", strings.TrimSuffix(prefix, "."))
	}
	for i := range obj.Members {
		nameLit, ok := obj.Members[i].Name.Value.(hujson.Literal)
		if !ok {
			continue
		}
		key := nameLit.String()
		mv := &obj.Members[i].Value
		switch key {
		case "narrow":
			if _, ok := mv.Value.(*hujson.Object); !ok {
				return fmt.Errorf("%snarrow must be a JSON object", prefix)
			}
		case "path":
			if err := validatePathAST(mv, prefix+"path."); err != nil {
				return err
			}
		case "paddingLeft", "paddingRight", "paddingTop", "rowGap", "minGap":
			if err := normalizeExactIntLiteral(mv, prefix+key); err != nil {
				return err
			}
		case "alignMode":
			if err := validateNonEmptyJSONString(mv, prefix+key); err != nil {
				return err
			}
		}
	}
	return nil
}

func validatePathAST(val *hujson.Value, prefix string) error {
	obj, ok := val.Value.(*hujson.Object)
	if !ok {
		return fmt.Errorf("%s must be a JSON object", strings.TrimSuffix(prefix, "."))
	}
	for i := range obj.Members {
		nameLit, ok := obj.Members[i].Name.Value.(hujson.Literal)
		if !ok {
			continue
		}
		key := nameLit.String()
		mv := &obj.Members[i].Value
		switch key {
		case "style":
			if err := validateNonEmptyJSONString(mv, prefix+key); err != nil {
				return err
			}
		case "depth", "maxLength":
			if err := normalizeExactIntLiteral(mv, prefix+key); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateThemeAST(val *hujson.Value, prefix string) error {
	obj, ok := val.Value.(*hujson.Object)
	if !ok {
		return fmt.Errorf("%s must be a JSON object", strings.TrimSuffix(prefix, "."))
	}
	for i := range obj.Members {
		nameLit, ok := obj.Members[i].Name.Value.(hujson.Literal)
		if !ok {
			continue
		}
		key := nameLit.String()
		mv := &obj.Members[i].Value
		switch key {
		case "name":
			if err := validateNonEmptyJSONString(mv, prefix+key); err != nil {
				return err
			}
		case "colors":
			cObj, ok := mv.Value.(*hujson.Object)
			if !ok {
				return fmt.Errorf("%scolors must be a JSON object", prefix)
			}
			for j := range cObj.Members {
				cLit, ok := cObj.Members[j].Name.Value.(hujson.Literal)
				if !ok {
					continue
				}
				if err := validateJSONString(&cObj.Members[j].Value, prefix+"colors."+cLit.String()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateJSONString(val *hujson.Value, field string) error {
	lit, ok := val.Value.(hujson.Literal)
	if !ok || len(lit) == 0 || lit[0] != '"' {
		return fmt.Errorf("%s must be a JSON string", field)
	}
	return nil
}

func validateNonEmptyJSONString(val *hujson.Value, field string) error {
	if err := validateJSONString(val, field); err != nil {
		return err
	}
	lit := val.Value.(hujson.Literal)
	if lit.String() == "" {
		return fmt.Errorf("%s cannot be empty", field)
	}
	return nil
}

// normalizeExactIntLiteral verifies val is an exact mathematical JSON integer (rejecting null,
// non-numbers, non-integral decimals like 1.5, and out-of-range integers) and normalizes schema-valid
// integral literals like 1.0 or 1e0 into plain decimal integer tokens on the standardized decode copy.
func normalizeExactIntLiteral(val *hujson.Value, field string) error {
	lit, ok := val.Value.(hujson.Literal)
	if !ok || len(lit) == 0 {
		return fmt.Errorf("%s must be a JSON integer", field)
	}
	raw := string(lit)
	if raw == "null" || raw == "true" || raw == "false" || raw[0] == '"' {
		return fmt.Errorf("%s must be a JSON integer", field)
	}
	// Guard big.Rat against pathological exponents before arbitrary-precision parsing.
	if idx := strings.IndexAny(raw, "eE"); idx >= 0 {
		mantissa := raw[:idx]
		exp, err := strconv.ParseInt(raw[idx+1:], 10, 64)
		if err != nil {
			return fmt.Errorf("%s has invalid numeric exponent", field)
		}
		if exp > 30 || exp < -30 {
			allZero := true
			for _, ch := range mantissa {
				if ch >= '1' && ch <= '9' {
					allZero = false
					break
				}
			}
			if allZero {
				val.Value = hujson.Literal("0")
				return nil
			}
			return fmt.Errorf("%s must be an exact in-range integer", field)
		}
	}
	r, ok := new(big.Rat).SetString(raw)
	if !ok {
		return fmt.Errorf("%s must be a valid JSON integer", field)
	}
	if !r.IsInt() {
		return fmt.Errorf("%s must be an integer (got %s)", field, raw)
	}
	num := r.Num()
	if !num.IsInt64() {
		return fmt.Errorf("%s integer out of range", field)
	}
	n := num.Int64()
	if n < math.MinInt || n > math.MaxInt {
		return fmt.Errorf("%s integer out of range", field)
	}
	val.Value = hujson.Literal(strconv.FormatInt(n, 10))
	return nil
}

func (s *Store) acquireConfigLifecycleSharedLock() (func(), error) {
	lp := paths.LifecycleConfigLockPath(s.configDir)
	if lp == "" {
		return func() {}, nil
	}
	unlock, acquired, err := paths.TryAcquireSharedLock(lp)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, port.ErrUninstallInProgress
	}
	return unlock, nil
}

func (s *Store) writeFile(path string, data []byte) error {
	if int64(len(data)) > paths.MaxConfigFileBytes {
		return fmt.Errorf("%w: %s (%d > %d)", paths.ErrFileTooLarge, path, len(data), paths.MaxConfigFileBytes)
	}
	s.mu.Lock()
	hook := s.writeFileHook
	s.mu.Unlock()
	if hook != nil {
		if err := hook(path, data); err != nil {
			return err
		}
	}
	return writeFileAtomic(path, data)
}

// Set validates all assignments up front, backs up the prior file for Undo, and updates JSONC in-place
// while preserving comments and blank lines.
func (s *Store) Set(targetProject bool, cwd string, kvs map[string]string) error {
	if len(kvs) == 0 {
		return fmt.Errorf("no config assignments provided")
	}
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}

	keys := make([]string, 0, len(kvs))
	for k := range kvs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	type validatedOp struct {
		ptr string
		val any
	}
	ops := make([]validatedOp, 0, len(keys))
	for _, k := range keys {
		ptr, typed, vErr := config.ValidateAndCoerceSet(k, kvs[k], targetProject)
		if vErr != nil {
			return vErr
		}
		ops = append(ops, validatedOp{ptr: ptr, val: typed})
	}

	unlock, err := s.acquireWriteLocks(targetProject, cfgPath)
	if err != nil {
		return err
	}
	defer unlock()

	origBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return err
	}
	src := origBytes
	if !exists || len(strings.TrimSpace(string(src))) == 0 {
		src = []byte("{\n}\n")
	}

	doc, err := hujson.Parse(src)
	if err != nil {
		return fmt.Errorf("parse %s: %w", cfgPath, err)
	}

	for _, op := range ops {
		if err := setPointerLossless(&doc, op.ptr, op.val); err != nil {
			return fmt.Errorf("apply %s: %w", op.ptr, err)
		}
	}

	candidateBytes := doc.Pack()
	candidate, _, pErr := parseProfileJSONC(candidateBytes)
	if pErr != nil {
		return fmt.Errorf("validate candidate config: %w", pErr)
	}
	if vErr := config.ValidateProfile(candidate, targetProject); vErr != nil {
		return vErr
	}

	if err := s.writeWithUndoRollback(cfgPath, undoPath, exists, origBytes, candidateBytes); err != nil {
		return err
	}
	s.invalidateCache()
	return nil
}

// Unset removes validated keys from JSONC while preserving surrounding comments.
func (s *Store) Unset(targetProject bool, cwd string, keys []string) error {
	if len(keys) == 0 {
		return fmt.Errorf("no config keys provided")
	}
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}

	ptrs := make([]string, 0, len(keys))
	for _, k := range keys {
		ptr, vErr := config.ValidateUnsetPath(k, targetProject)
		if vErr != nil {
			return vErr
		}
		ptrs = append(ptrs, ptr)
	}

	unlock, err := s.acquireWriteLocks(targetProject, cfgPath)
	if err != nil {
		return err
	}
	defer unlock()

	origBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	doc, err := hujson.Parse(origBytes)
	if err != nil {
		return fmt.Errorf("parse %s: %w", cfgPath, err)
	}

	changed := false
	for _, ptr := range ptrs {
		if doc.Find(ptr) == nil {
			continue
		}
		patchBytes, mErr := json.Marshal([]map[string]any{{"op": "remove", "path": ptr}})
		if mErr != nil {
			return mErr
		}
		if pErr := doc.Patch(patchBytes); pErr != nil {
			return fmt.Errorf("remove %s: %w", ptr, pErr)
		}
		changed = true
	}
	if !changed {
		return nil
	}

	candidateBytes := doc.Pack()
	candidate, _, pErr := parseProfileJSONC(candidateBytes)
	if pErr != nil {
		return fmt.Errorf("validate candidate config: %w", pErr)
	}
	if vErr := config.ValidateProfile(candidate, targetProject); vErr != nil {
		return vErr
	}

	if err := s.writeWithUndoRollback(cfgPath, undoPath, true, origBytes, candidateBytes); err != nil {
		return err
	}
	s.invalidateCache()
	return nil
}

// Undo restores the most recent backup captured prior to the last write.
func (s *Store) Undo(targetProject bool, cwd string) error {
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}
	unlock, err := s.acquireWriteLocks(targetProject, cfgPath)
	if err != nil {
		return err
	}
	defer unlock()

	backup, err := paths.ReadBoundedRegularFile(undoPath, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxConfigFileBytes,
		StrictSnapshot: true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w at %s", port.ErrNoUndoBackup, undoPath)
		}
		return err
	}
	if err := s.writeFile(cfgPath, backup); err != nil {
		return err
	}
	s.invalidateCache()
	return nil
}

// Reset backs up the current file and writes a clean default JSONC template.
func (s *Store) Reset(targetProject bool, cwd string) error {
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}
	unlock, err := s.acquireWriteLocks(targetProject, cfgPath)
	if err != nil {
		return err
	}
	defer unlock()

	origBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return err
	}
	if err := s.writeWithUndoRollback(cfgPath, undoPath, exists, origBytes, []byte(defaultConfigTemplate)); err != nil {
		return err
	}
	s.invalidateCache()
	return nil
}

// RestoreCorruptFromUndo acquires the global config file lock, verifies that config.jsonc
// is still invalid and config.undo.jsonc passes syntax & semantic validation, saves a unique
// 0600 O_EXCL backup of the corrupt original (config.corrupt-<unix>-<rand4>.jsonc), and
// atomically restores config.undo.jsonc. If config.jsonc is already valid or missing, returns ("", nil).
func (s *Store) RestoreCorruptFromUndo(now time.Time) (string, error) {
	if strings.TrimSpace(s.configDir) == "" {
		return "", fmt.Errorf("config directory is not configured")
	}
	if now.IsZero() {
		now = time.Now()
	}
	cfgPath, undoPath := s.globalPaths()

	unlock, err := s.acquireWriteLocks(false, cfgPath)
	if err != nil {
		return "", err
	}
	defer unlock()

	corruptRaw, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return "", err
	}
	if !exists {
		return "", nil
	}
	if parsed, _, pErr := parseProfileJSONC(corruptRaw); pErr == nil {
		if vErr := config.ValidateProfile(parsed, false); vErr == nil {
			// Global config is already valid; nothing to restore.
			return "", nil
		}
	}

	undoRaw, err := paths.ReadBoundedRegularFile(undoPath, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxConfigFileBytes,
		StrictSnapshot: true,
	})
	if err != nil {
		return "", fmt.Errorf("no valid undo backup available at %s: %w", undoPath, err)
	}
	undoParsed, _, pErr := parseProfileJSONC(undoRaw)
	if pErr != nil {
		return "", fmt.Errorf("undo backup %s is invalid JSONC: %w", undoPath, pErr)
	}
	if vErr := config.ValidateProfile(undoParsed, false); vErr != nil {
		return "", fmt.Errorf("undo backup %s failed semantic validation: %w", undoPath, vErr)
	}

	backupPath, err := writeUniqueCorruptBackup(s.configDir, now, corruptRaw)
	if err != nil {
		return "", fmt.Errorf("backup corrupt config: %w", err)
	}
	if err := s.writeFile(cfgPath, undoRaw); err != nil {
		return "", fmt.Errorf("restore undo config: %w", err)
	}
	s.invalidateCache()
	return backupPath, nil
}

func writeUniqueCorruptBackup(dir string, now time.Time, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	var lastErr error
	for attempt := 0; attempt < 16; attempt++ {
		var rnd [2]byte
		_, _ = rand.Read(rnd[:])
		name := fmt.Sprintf("config.corrupt-%d-%s.jsonc", now.Unix(), hex.EncodeToString(rnd[:]))
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			lastErr = err
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return "", err
		}
		if _, wErr := f.Write(data); wErr != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return "", wErr
		}
		if sErr := f.Sync(); sErr != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return "", sErr
		}
		if cErr := f.Close(); cErr != nil {
			_ = os.Remove(path)
			return "", cErr
		}
		return path, nil
	}
	return "", fmt.Errorf("failed to allocate unique corrupt backup filename: %w", lastErr)
}

// SchemaJSON returns the embedded JSON Schema document.
func (s *Store) SchemaJSON() []byte {
	return schemas.ConfigSchemaJSON
}

// LoadEditable loads a single-scope sparse JSONC file and its SHA-256 digest without merging scopes.
func (s *Store) LoadEditable(targetProject bool, cwd string) (port.EditableConfig, error) {
	cfgPath, _, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return port.EditableConfig{}, err
	}
	scope := "global"
	if targetProject {
		scope = "project"
	}
	raw, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return port.EditableConfig{}, err
	}
	if !exists {
		return port.EditableConfig{
			Scope:     scope,
			Path:      cfgPath,
			Exists:    false,
			RawSHA256: "",
		}, nil
	}
	digest := sha256Hex(raw)
	parsed, _, pErr := parseProfileJSONC(raw)
	if pErr != nil {
		return port.EditableConfig{
			Scope:     scope,
			Path:      cfgPath,
			Exists:    true,
			RawSHA256: digest,
		}, fmt.Errorf("parse config %s: %w", cfgPath, pErr)
	}
	return port.EditableConfig{
		Scope:     scope,
		Path:      cfgPath,
		Exists:    true,
		RawSHA256: digest,
		Profile:   parsed,
	}, nil
}

// SaveDraft validates and losslessly persists draft changes under exclusive file lock and SHA-256 optimistic lock.
func (s *Store) SaveDraft(targetProject bool, cwd string, base, draft config.Profile, expectedSHA256 string, force bool) (string, error) {
	if err := config.ValidateProfile(draft, targetProject); err != nil {
		return "", err
	}
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return "", err
	}

	unlock, err := s.acquireWriteLocks(targetProject, cfgPath)
	if err != nil {
		return "", err
	}
	defer unlock()

	diskBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return "", err
	}
	diskSHA := ""
	if exists {
		diskSHA = sha256Hex(diskBytes)
	}
	if !force && diskSHA != expectedSHA256 {
		return "", fmt.Errorf("%w: %s", port.ErrConfigConflict, cfgPath)
	}

	var outBytes []byte
	if !exists || len(strings.TrimSpace(string(diskBytes))) == 0 {
		outBytes, err = buildFreshJSONC(draft)
		if err != nil {
			return "", err
		}
	} else {
		doc, parseErr := hujson.Parse(diskBytes)
		var diskProfile config.Profile
		var profErr error
		if parseErr == nil {
			diskProfile, _, profErr = parseProfileJSONC(diskBytes)
		}
		if parseErr != nil || profErr != nil {
			if !force {
				if parseErr != nil {
					return "", fmt.Errorf("parse %s: %w", cfgPath, parseErr)
				}
				return "", fmt.Errorf("parse %s: %w", cfgPath, profErr)
			}
			// Corrupt disk file under force=true: rebuild valid JSONC with $schema after backing up raw corrupt bytes.
			rebuilt := config.CloneProfile(draft)
			if rebuilt.Schema == "" {
				rebuilt.Schema = defaultSchemaURL
			}
			outBytes, err = buildFreshJSONC(rebuilt)
			if err != nil {
				return "", err
			}
		} else {
			// Compute minimal diff against actual disk profile so force=true converges cleanly
			// while preserving 100% of existing comments, blank lines, and shorthand arrays.
			ops := config.DiffProfile(diskProfile, draft)
			for _, op := range ops {
				if op.Remove {
					if doc.Find(op.Pointer) == nil {
						continue
					}
					patchBytes, mErr := json.Marshal([]map[string]any{{"op": "remove", "path": op.Pointer}})
					if mErr != nil {
						return "", mErr
					}
					if pErr := doc.Patch(patchBytes); pErr != nil {
						return "", fmt.Errorf("remove %s: %w", op.Pointer, pErr)
					}
					continue
				}
				if sErr := setPointerLossless(&doc, op.Pointer, op.Value); sErr != nil {
					return "", fmt.Errorf("apply %s: %w", op.Pointer, sErr)
				}
			}
			outBytes = doc.Pack()
		}
	}

	if err := s.writeWithUndoRollback(cfgPath, undoPath, exists, diskBytes, outBytes); err != nil {
		return "", err
	}
	s.invalidateCache()
	return sha256Hex(outBytes), nil
}

// acquireWriteLocks enforces the fixed total lock order across all config mutations:
// L3 lifecycle-config.flock (LOCK_SH) -> global config.jsonc.lock -> (when --project) cfgPath+".lock".
func (s *Store) acquireWriteLocks(targetProject bool, cfgPath string) (func(), error) {
	unlockLifecycle, err := s.acquireConfigLifecycleSharedLock()
	if err != nil {
		return nil, err
	}
	var unlockGlobal func()
	if strings.TrimSpace(s.configDir) != "" {
		globalCfgPath, _ := s.globalPaths()
		if !targetProject || filepath.Clean(globalCfgPath) != filepath.Clean(cfgPath) {
			u, gErr := paths.AcquireFileLock(globalCfgPath+".lock", 30*time.Second, 2*time.Second)
			if gErr != nil {
				unlockLifecycle()
				return nil, fmt.Errorf("acquire global config lock: %w", gErr)
			}
			unlockGlobal = u
		}
	}
	var unlockProj func()
	if targetProject || strings.TrimSpace(s.configDir) == "" {
		u, pErr := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
		if pErr != nil {
			if unlockGlobal != nil {
				unlockGlobal()
			}
			unlockLifecycle()
			return nil, fmt.Errorf("acquire project config lock: %w", pErr)
		}
		unlockProj = u
	}
	return func() {
		if unlockProj != nil {
			unlockProj()
		}
		if unlockGlobal != nil {
			unlockGlobal()
		}
		unlockLifecycle()
	}, nil
}

func (s *Store) writeWithUndoRollback(cfgPath, undoPath string, exists bool, origBytes, newBytes []byte) error {
	if int64(len(newBytes)) > paths.MaxConfigFileBytes {
		return fmt.Errorf("%w: %s (%d > %d)", paths.ErrFileTooLarge, cfgPath, len(newBytes), paths.MaxConfigFileBytes)
	}
	if exists && int64(len(origBytes)) > paths.MaxConfigFileBytes {
		return fmt.Errorf("%w: %s (%d > %d)", paths.ErrFileTooLarge, undoPath, len(origBytes), paths.MaxConfigFileBytes)
	}
	var prevUndo []byte
	var hadPrevUndo bool
	wroteUndo := false
	if exists {
		var uErr error
		prevUndo, hadPrevUndo, uErr = readFileOrEmpty(undoPath)
		if uErr != nil {
			return fmt.Errorf("read undo backup %s: %w", undoPath, uErr)
		}
		if err := s.writeFile(undoPath, origBytes); err != nil {
			return fmt.Errorf("write undo backup: %w", err)
		}
		wroteUndo = true
	}
	if err := s.writeFile(cfgPath, newBytes); err != nil {
		if wroteUndo {
			var rbErr error
			if hadPrevUndo {
				rbErr = writeFileAtomic(undoPath, prevUndo)
			} else {
				rbErr = os.Remove(undoPath)
				if errors.Is(rbErr, os.ErrNotExist) {
					rbErr = nil
				}
			}
			if rbErr != nil {
				return errors.Join(err, fmt.Errorf("rollback undo backup %s: %w", undoPath, rbErr))
			}
		}
		return err
	}
	return nil
}

func buildFreshJSONC(draft config.Profile) ([]byte, error) {
	doc, err := hujson.Parse([]byte(defaultConfigHeader + "{\n}\n"))
	if err != nil {
		return nil, err
	}
	ops := config.DiffProfile(config.Profile{}, draft)
	for _, op := range ops {
		if op.Remove {
			continue
		}
		if err := setPointerLossless(&doc, op.Pointer, op.Value); err != nil {
			return nil, fmt.Errorf("apply %s: %w", op.Pointer, err)
		}
	}
	doc.Format()
	return doc.Pack(), nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func setPointerLossless(doc *hujson.Value, ptr string, val any) error {
	tokens := splitJSONPointer(ptr)
	if len(tokens) == 0 {
		return fmt.Errorf("empty JSON pointer")
	}

	// If the target leaf already exists, swap only its Value in-place so all
	// BeforeExtra and AfterExtra comments (including inline comments on the same line) remain untouched.
	if existing := doc.Find(ptr); existing != nil {
		indent := strings.Repeat("  ", len(tokens))
		parsedVal, pErr := parseIndentedValue(val, indent)
		if pErr != nil {
			return pErr
		}
		existing.Value = parsedVal.Value
		return nil
	}

	// Walk down existing ancestor objects; insert any missing subtree with clean local 2-space indentation
	// without reformatting unrelated sections of the user's JSONC document.
	cur := doc
	for i := 0; i < len(tokens); i++ {
		obj, ok := cur.Value.(*hujson.Object)
		if !ok {
			return fmt.Errorf("ancestor at depth %d is not a JSON object", i)
		}
		key := tokens[i]
		var found *hujson.Value
		for idx := range obj.Members {
			if nameLit, ok := obj.Members[idx].Name.Value.(hujson.Literal); ok && nameLit.String() == key {
				found = &obj.Members[idx].Value
				break
			}
		}
		if found != nil {
			cur = found
			continue
		}

		// Build nested value for remaining tokens[i+1:] -> val.
		nested := val
		for j := len(tokens) - 1; j > i; j-- {
			nested = map[string]any{tokens[j]: nested}
		}

		depth := i + 1
		memberIndent := strings.Repeat("  ", depth)
		parentIndent := strings.Repeat("  ", depth-1)

		quotedKey, err := json.Marshal(key)
		if err != nil {
			return err
		}
		parsedVal, err := parseIndentedValue(nested, memberIndent)
		if err != nil {
			return err
		}

		lead := "\n" + memberIndent
		if len(obj.Members) > 0 {
			prevAfter := string(obj.Members[len(obj.Members)-1].Value.AfterExtra)
			if strings.HasSuffix(prevAfter, "\n") {
				lead = memberIndent
			}
		}
		obj.Members = append(obj.Members, hujson.ObjectMember{
			Name: hujson.Value{
				BeforeExtra: hujson.Extra(lead),
				Value:       hujson.Literal(quotedKey),
			},
			Value: hujson.Value{
				BeforeExtra: hujson.Extra(" "),
				Value:       parsedVal.Value,
			},
		})
		if len(strings.TrimSpace(string(obj.AfterExtra))) == 0 && !strings.Contains(string(obj.AfterExtra), "\n") {
			obj.AfterExtra = hujson.Extra("\n" + parentIndent)
		}
		return nil
	}
	return nil
}

func parseIndentedValue(val any, prefixIndent string) (hujson.Value, error) {
	encoded, err := json.MarshalIndent(val, prefixIndent, "  ")
	if err != nil {
		return hujson.Value{}, err
	}
	return hujson.Parse(encoded)
}

func splitJSONPointer(ptr string) []string {
	trimmed := strings.TrimPrefix(ptr, "/")
	if trimmed == "" {
		return nil
	}
	raw := strings.Split(trimmed, "/")
	out := make([]string, len(raw))
	for i, tok := range raw {
		tok = strings.ReplaceAll(tok, "~1", "/")
		tok = strings.ReplaceAll(tok, "~0", "~")
		out[i] = tok
	}
	return out
}

func readFileOrEmpty(path string) ([]byte, bool, error) {
	b, err := paths.ReadBoundedRegularFile(path, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxConfigFileBytes,
		StrictSnapshot: true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return b, true, nil
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agent-hud-cfg-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
