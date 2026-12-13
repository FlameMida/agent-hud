package jsonc

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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
	exists  bool
	modNano int64
	size    int64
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
	profile  config.Profile
	warnings []config.SecurityWarning
	err      error
}

const maxEffectiveCacheEntries = 32

// Store reads and losslessly edits global config.jsonc and workspace .agent-hud.jsonc.
type Store struct {
	configDir  string
	mu         sync.Mutex
	cache      map[effectiveCacheKey]effectiveCacheEntry
	cacheHits  int64
	parseCount int64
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

func statFingerprint(path string) fileFingerprint {
	if strings.TrimSpace(path) == "" {
		return fileFingerprint{}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return fileFingerprint{}
	}
	return fileFingerprint{
		exists:  true,
		modNano: fi.ModTime().UnixNano(),
		size:    fi.Size(),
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
// Results are cached in memory keyed by the three-file fingerprint (global, undo, workspace).
// Only when the global config.jsonc fails syntax or semantic validation and a valid sibling
// config.undo.jsonc exists does LoadEffective recover from undo and return an error wrapping
// port.ErrConfigRecoveredFromUndo.
func (s *Store) LoadEffective(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, error) {
	globalPath := overridePath
	undoPath := ""
	wsPath := ""
	if overridePath == "" {
		if s.configDir != "" {
			globalPath, undoPath = s.globalPaths()
		}
		if strings.TrimSpace(cwd) != "" {
			wsPath = filepath.Join(cwd, ".agent-hud.jsonc")
		}
	}

	key := effectiveCacheKey{
		globalPath: globalPath,
		undoPath:   undoPath,
		wsPath:     wsPath,
		globalFP:   statFingerprint(globalPath),
		undoFP:     statFingerprint(undoPath),
		wsFP:       statFingerprint(wsPath),
	}

	s.mu.Lock()
	if entry, ok := s.cache[key]; ok {
		s.cacheHits++
		s.mu.Unlock()
		return config.CloneProfile(entry.profile), cloneWarnings(entry.warnings), entry.err
	}
	s.mu.Unlock()

	prof, warnings, loadErr := s.loadEffectiveUncached(globalPath, undoPath, wsPath, overridePath != "")

	s.mu.Lock()
	s.parseCount++
	if s.cache == nil {
		s.cache = make(map[effectiveCacheKey]effectiveCacheEntry)
	}
	if len(s.cache) >= maxEffectiveCacheEntries {
		clear(s.cache)
	}
	s.cache[key] = effectiveCacheEntry{
		profile:  config.CloneProfile(prof),
		warnings: cloneWarnings(warnings),
		err:      loadErr,
	}
	s.mu.Unlock()

	return prof, warnings, loadErr
}

func (s *Store) loadEffectiveUncached(globalPath, undoPath, wsPath string, isOverride bool) (config.Profile, []config.SecurityWarning, error) {
	base, _ := config.PresetProfile("full")
	effective := base
	var recoveryErr error

	if globalPath != "" {
		raw, err := os.ReadFile(globalPath)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				origErr := fmt.Errorf("read config %s: %w", globalPath, err)
				if !isOverride {
					if recProf, ok := tryLoadValidUndo(base, undoPath); ok {
						effective = recProf
						recoveryErr = fmt.Errorf("%w: %v", port.ErrConfigRecoveredFromUndo, origErr)
					} else {
						return base, nil, origErr
					}
				} else {
					return base, nil, origErr
				}
			}
		} else {
			parsed, _, pErr := parseProfileJSONC(raw)
			if pErr == nil {
				pErr = config.ValidateProfile(parsed, false)
			}
			if pErr != nil {
				origErr := fmt.Errorf("parse config %s: %w", globalPath, pErr)
				if !isOverride {
					if recProf, ok := tryLoadValidUndo(base, undoPath); ok {
						effective = recProf
						recoveryErr = fmt.Errorf("%w: %v", port.ErrConfigRecoveredFromUndo, origErr)
					} else {
						return base, nil, origErr
					}
				} else {
					return base, nil, origErr
				}
			} else {
				effective = applyGlobalProfile(base, parsed)
			}
		}
	}

	if isOverride || wsPath == "" {
		return effective, nil, recoveryErr
	}

	wsRaw, err := os.ReadFile(wsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return effective, nil, recoveryErr
		}
		return effective, nil, fmt.Errorf("read workspace config %s: %w", wsPath, err)
	}

	wsProfile, hasCustomKey, pErr := parseProfileJSONC(wsRaw)
	if pErr != nil {
		return effective, nil, fmt.Errorf("parse workspace config %s: %w", wsPath, pErr)
	}
	// Strip forbidden workspace customSegments first to preserve SecurityWarnings, then validate safe overlay.
	wsSafe, _ := config.MergeWorkspaceOverlay(config.Profile{}, wsProfile, hasCustomKey)
	merged, warnings := config.MergeWorkspaceOverlay(effective, wsProfile, hasCustomKey)
	for i := range warnings {
		warnings[i].SourcePath = wsPath
	}
	if vErr := config.ValidateProfile(wsSafe, true); vErr != nil {
		return effective, warnings, fmt.Errorf("validate workspace config %s: %w", wsPath, vErr)
	}
	if vErr := config.ValidateProfile(merged, false); vErr != nil {
		return effective, warnings, fmt.Errorf("validate merged config %s: %w", wsPath, vErr)
	}
	return merged, warnings, recoveryErr
}

func tryLoadValidUndo(base config.Profile, undoPath string) (config.Profile, bool) {
	if strings.TrimSpace(undoPath) == "" {
		return config.Profile{}, false
	}
	raw, err := os.ReadFile(undoPath)
	if err != nil {
		return config.Profile{}, false
	}
	parsed, _, pErr := parseProfileJSONC(raw)
	if pErr != nil {
		return config.Profile{}, false
	}
	if vErr := config.ValidateProfile(parsed, false); vErr != nil {
		return config.Profile{}, false
	}
	return applyGlobalProfile(base, parsed), true
}

func applyGlobalProfile(base, loaded config.Profile) config.Profile {
	// Reuse MergeWorkspaceOverlay for non-custom fields, then copy global CustomSegments explicitly.
	merged, _ := config.MergeWorkspaceOverlay(base, loaded, false)
	if len(loaded.CustomSegments) > 0 {
		merged.CustomSegments = make(map[string]config.CustomSegmentSpec, len(loaded.CustomSegments))
		for k, v := range loaded.CustomSegments {
			merged.CustomSegments[k] = v
		}
	}
	if len(loaded.HostOverrides) > 0 {
		for h, ov := range loaded.HostOverrides {
			if ov != nil && len(ov.CustomSegments) > 0 {
				if merged.HostOverrides == nil {
					merged.HostOverrides = make(map[string]*config.Profile)
				}
				if merged.HostOverrides[h] == nil {
					cp := *ov
					merged.HostOverrides[h] = &cp
				} else {
					merged.HostOverrides[h].CustomSegments = ov.CustomSegments
				}
			}
		}
	}
	return merged
}

func parseProfileJSONC(raw []byte) (config.Profile, bool, error) {
	v, err := hujson.Parse(raw)
	if err != nil {
		return config.Profile{}, false, err
	}
	hasCustom := v.Find("/customSegments") != nil

	std := v.Clone()
	std.Standardize()

	var p config.Profile
	if err := json.Unmarshal(std.Pack(), &p); err != nil {
		return config.Profile{}, hasCustom, err
	}
	return p, hasCustom, nil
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

	unlock, err := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
	if err != nil {
		return fmt.Errorf("acquire config lock: %w", err)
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

	if exists {
		if err := writeFileAtomic(undoPath, origBytes); err != nil {
			return fmt.Errorf("write undo backup: %w", err)
		}
	}
	if err := writeFileAtomic(cfgPath, candidateBytes); err != nil {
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

	unlock, err := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
	if err != nil {
		return fmt.Errorf("acquire config lock: %w", err)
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

	if err := writeFileAtomic(undoPath, origBytes); err != nil {
		return fmt.Errorf("write undo backup: %w", err)
	}
	if err := writeFileAtomic(cfgPath, candidateBytes); err != nil {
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
	unlock, err := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
	if err != nil {
		return fmt.Errorf("acquire config lock: %w", err)
	}
	defer unlock()

	backup, err := os.ReadFile(undoPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no undo backup found at %s", undoPath)
		}
		return err
	}
	if err := writeFileAtomic(cfgPath, backup); err != nil {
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
	unlock, err := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
	if err != nil {
		return fmt.Errorf("acquire config lock: %w", err)
	}
	defer unlock()

	origBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return err
	}
	if exists {
		if err := writeFileAtomic(undoPath, origBytes); err != nil {
			return fmt.Errorf("write undo backup: %w", err)
		}
	}
	if err := writeFileAtomic(cfgPath, []byte(defaultConfigTemplate)); err != nil {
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

	unlock, err := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
	if err != nil {
		return "", fmt.Errorf("acquire config lock: %w", err)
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

	undoRaw, err := os.ReadFile(undoPath)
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
	if err := writeFileAtomic(cfgPath, undoRaw); err != nil {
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

	unlock, err := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
	if err != nil {
		return "", fmt.Errorf("acquire config lock: %w", err)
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

	if exists {
		if err := writeFileAtomic(undoPath, diskBytes); err != nil {
			return "", fmt.Errorf("write undo backup: %w", err)
		}
	}
	if err := writeFileAtomic(cfgPath, outBytes); err != nil {
		return "", err
	}
	s.invalidateCache()
	return sha256Hex(outBytes), nil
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
	b, err := os.ReadFile(path)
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
