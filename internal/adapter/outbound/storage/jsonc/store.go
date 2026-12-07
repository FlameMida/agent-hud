package jsonc

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/schemas"
)

const defaultConfigTemplate = `// agent-hud configuration (JSONC — comments are preserved on CLI edits)
{
  "preset": "full",
  "locale": "en",
  "hudLocale": "inherit"
}
`

// Store reads and losslessly edits global config.jsonc and workspace .agent-hud.jsonc.
type Store struct {
	configDir string
}

// NewStore creates a JSONC config store rooted at configDir.
func NewStore(configDir string) *Store {
	return &Store{configDir: configDir}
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
func (s *Store) LoadEffective(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, error) {
	base, _ := config.PresetProfile("full")

	globalPath := overridePath
	if globalPath == "" && s.configDir != "" {
		globalPath = filepath.Join(s.configDir, "config.jsonc")
	}

	effective := base
	if globalPath != "" {
		raw, err := os.ReadFile(globalPath)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return base, nil, fmt.Errorf("read config %s: %w", globalPath, err)
			}
		} else {
			parsed, _, pErr := parseProfileJSONC(raw)
			if pErr != nil {
				return base, nil, fmt.Errorf("parse config %s: %w", globalPath, pErr)
			}
			effective = applyGlobalProfile(base, parsed)
		}
	}

	if overridePath != "" || strings.TrimSpace(cwd) == "" {
		return effective, nil, nil
	}

	wsPath := filepath.Join(cwd, ".agent-hud.jsonc")
	wsRaw, err := os.ReadFile(wsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return effective, nil, nil
		}
		return effective, nil, fmt.Errorf("read workspace config %s: %w", wsPath, err)
	}

	wsProfile, hasCustomKey, pErr := parseProfileJSONC(wsRaw)
	if pErr != nil {
		return effective, nil, fmt.Errorf("parse workspace config %s: %w", wsPath, pErr)
	}
	merged, warnings := config.MergeWorkspaceOverlay(effective, wsProfile, hasCustomKey)
	for i := range warnings {
		warnings[i].SourcePath = wsPath
	}
	return merged, warnings, nil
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

	if exists {
		if err := writeFileAtomic(undoPath, origBytes); err != nil {
			return fmt.Errorf("write undo backup: %w", err)
		}
	}
	return writeFileAtomic(cfgPath, doc.Pack())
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

	if err := writeFileAtomic(undoPath, origBytes); err != nil {
		return fmt.Errorf("write undo backup: %w", err)
	}
	return writeFileAtomic(cfgPath, doc.Pack())
}

// Undo restores the most recent backup captured prior to the last write.
func (s *Store) Undo(targetProject bool, cwd string) error {
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}
	backup, err := os.ReadFile(undoPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("no undo backup found at %s", undoPath)
		}
		return err
	}
	return writeFileAtomic(cfgPath, backup)
}

// Reset backs up the current file and writes a clean default JSONC template.
func (s *Store) Reset(targetProject bool, cwd string) error {
	cfgPath, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return err
	}
	origBytes, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return err
	}
	if exists {
		if err := writeFileAtomic(undoPath, origBytes); err != nil {
			return fmt.Errorf("write undo backup: %w", err)
		}
	}
	return writeFileAtomic(cfgPath, []byte(defaultConfigTemplate))
}

// SchemaJSON returns the embedded JSON Schema document.
func (s *Store) SchemaJSON() []byte {
	return schemas.ConfigSchemaJSON
}

func setPointerLossless(doc *hujson.Value, ptr string, val any) error {
	encoded, err := json.Marshal(val)
	if err != nil {
		return err
	}
	// If the target leaf already exists, swap only its ValueTrimmed in-place so all
	// BeforeExtra and AfterExtra comments (including inline comments on the same line) remain untouched.
	if existing := doc.Find(ptr); existing != nil {
		parsedVal, pErr := hujson.Parse(encoded)
		if pErr != nil {
			return pErr
		}
		existing.Value = parsedVal.Value
		return nil
	}

	// Otherwise ensure ancestor objects exist, then add the leaf via RFC 6902 Patch.
	tokens := strings.Split(strings.TrimPrefix(ptr, "/"), "/")
	cur := ""
	for i := 0; i < len(tokens)-1; i++ {
		cur += "/" + tokens[i]
		if doc.Find(cur) == nil {
			patch, mErr := json.Marshal([]map[string]any{{"op": "add", "path": cur, "value": map[string]any{}}})
			if mErr != nil {
				return mErr
			}
			if pErr := doc.Patch(patch); pErr != nil {
				return pErr
			}
		}
	}

	patch, err := json.Marshal([]map[string]any{{"op": "add", "path": ptr, "value": val}})
	if err != nil {
		return err
	}
	return doc.Patch(patch)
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
