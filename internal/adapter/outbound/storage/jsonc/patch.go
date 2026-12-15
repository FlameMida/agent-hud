package jsonc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/tailscale/hujson"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

var _ port.ConfigPatchStore = (*Store)(nil)

var allSupportedHosts = []string{"claude", "agy", "pi", "codex"}

// SetWriteFileHook injects an optional atomic write interceptor for deterministic failure tests.
func (s *Store) SetWriteFileHook(fn func(path string, data []byte) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writeFileHook = fn
}

// SetBeforeLockHook injects an optional hook executed after pre-check read and before acquiring locks.
func (s *Store) SetBeforeLockHook(fn func(project bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.beforeLockHook = fn
}

// HasUndo reports whether a sibling undo backup file exists for the targeted scope (read-only, zero locks).
func (s *Store) HasUndo(targetProject bool, cwd string) bool {
	_, undoPath, err := s.targetPaths(targetProject, cwd)
	if err != nil || strings.TrimSpace(undoPath) == "" {
		return false
	}
	fi, err := os.Stat(undoPath)
	return err == nil && fi.Mode().IsRegular()
}

// LoadRawSparse returns the raw sparse JSON object for the targeted scope without merging defaults.
func (s *Store) LoadRawSparse(targetProject bool, cwd string) (map[string]any, error) {
	cfgPath, _, err := s.targetPaths(targetProject, cwd)
	if err != nil {
		return nil, err
	}
	raw, exists, err := readFileOrEmpty(cfgPath)
	if err != nil {
		return nil, err
	}
	if !exists || len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	v, err := hujson.Parse(raw)
	if err != nil {
		return nil, err
	}
	std := v.Clone()
	std.Standardize()
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(std.Pack()))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

type patchPathEntry struct {
	raw   string
	parts []string
}

func checkPatchPathConflicts(setKeys, unsetKeys []string) error {
	entries := make([]patchPathEntry, 0, len(setKeys)+len(unsetKeys))
	for _, k := range setKeys {
		parts, err := config.ParseConfigPath(k)
		if err != nil {
			return err
		}
		entries = append(entries, patchPathEntry{raw: k, parts: parts})
	}
	for _, k := range unsetKeys {
		parts, err := config.ParseConfigPath(k)
		if err != nil {
			return err
		}
		entries = append(entries, patchPathEntry{raw: k, parts: parts})
	}
	for i := 0; i < len(entries); i++ {
		for j := i + 1; j < len(entries); j++ {
			a, b := entries[i], entries[j]
			if pathsEqual(a.parts, b.parts) {
				return fmt.Errorf("duplicate or aliased config path %q and %q", a.raw, b.raw)
			}
			if pathIsPrefix(a.parts, b.parts) || pathIsPrefix(b.parts, a.parts) {
				return fmt.Errorf("overlapping parent/child config paths %q and %q", a.raw, b.raw)
			}
		}
	}
	return nil
}

func pathsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func pathIsPrefix(prefix, full []string) bool {
	if len(prefix) >= len(full) {
		return false
	}
	for i := range prefix {
		if prefix[i] != full[i] {
			return false
		}
	}
	return true
}

func validateAllHosts(p config.Profile) error {
	for _, h := range allSupportedHosts {
		resolved := config.ResolveForHost(p, h)
		if err := config.ValidateProfile(resolved, false); err != nil {
			return fmt.Errorf("host %s effective config invalid: %w", h, err)
		}
	}
	return nil
}

func hujsonValueMatchesTyped(existing *hujson.Value, val any) bool {
	if existing == nil {
		return false
	}
	std := existing.Clone()
	std.Standardize()
	wantBytes, err := json.Marshal(val)
	if err != nil {
		return false
	}
	var gotAny, wantAny any
	decGot := json.NewDecoder(bytes.NewReader(std.Pack()))
	decGot.UseNumber()
	if err := decGot.Decode(&gotAny); err != nil {
		return false
	}
	decWant := json.NewDecoder(bytes.NewReader(wantBytes))
	decWant.UseNumber()
	if err := decWant.Decode(&wantAny); err != nil {
		return false
	}
	return canonicalJSONEqual(gotAny, wantAny)
}

func canonicalJSONEqual(a, b any) bool {
	na, okA := a.(json.Number)
	nb, okB := b.(json.Number)
	if okA && okB {
		fa, errA := na.Float64()
		fb, errB := nb.Float64()
		if errA == nil && errB == nil {
			return fa == fb
		}
		return na.String() == nb.String()
	}
	ma, okA := a.(map[string]any)
	mb, okB := b.(map[string]any)
	if okA && okB {
		if len(ma) != len(mb) {
			return false
		}
		for k, va := range ma {
			vb, ok := mb[k]
			if !ok || !canonicalJSONEqual(va, vb) {
				return false
			}
		}
		return true
	}
	sa, okA := a.([]any)
	sb, okB := b.([]any)
	if okA && okB {
		if len(sa) != len(sb) {
			return false
		}
		for i := range sa {
			if !canonicalJSONEqual(sa[i], sb[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

type validatedSetOp struct {
	key string
	ptr string
	val any
}

type validatedUnsetOp struct {
	key string
	ptr string
}

// ApplyPatch applies combined set and unset edits atomically under fixed cross-scope lock ordering:
// lifecycle-config.flock (LOCK_SH) -> global config.jsonc.lock -> (when --project) .agent-hud.jsonc.lock.
// When DryRun=true it runs strictly read-only with zero locks and zero disk writes.
func (s *Store) ApplyPatch(req port.ConfigPatchRequest) (port.ConfigPatchResult, error) {
	scope := "global"
	if req.Project {
		scope = "project"
	}
	cfgPath, undoPath, err := s.targetPaths(req.Project, req.CWD)
	if err != nil {
		return port.ConfigPatchResult{}, err
	}

	setKeys := make([]string, 0, len(req.Set))
	for k := range req.Set {
		setKeys = append(setKeys, k)
	}
	sort.Strings(setKeys)

	unsetKeys := append([]string(nil), req.Unset...)
	sort.Strings(unsetKeys)

	if err := checkPatchPathConflicts(setKeys, unsetKeys); err != nil {
		return port.ConfigPatchResult{}, err
	}

	setOps := make([]validatedSetOp, 0, len(setKeys))
	for _, k := range setKeys {
		ptr, typed, vErr := config.ValidateAndCoerceSet(k, req.Set[k], req.Project)
		if vErr != nil {
			return port.ConfigPatchResult{}, vErr
		}
		setOps = append(setOps, validatedSetOp{key: k, ptr: ptr, val: typed})
	}
	unsetOps := make([]validatedUnsetOp, 0, len(unsetKeys))
	for _, k := range unsetKeys {
		ptr, vErr := config.ValidateUnsetPath(k, req.Project)
		if vErr != nil {
			return port.ConfigPatchResult{}, vErr
		}
		unsetOps = append(unsetOps, validatedUnsetOp{key: k, ptr: ptr})
	}

	// Optional test hook invoked after an unlocked pre-check read and before acquiring locks,
	// allowing concurrent cross-scope serialization tests to synchronize cleanly.
	s.mu.Lock()
	beforeHook := s.beforeLockHook
	s.mu.Unlock()
	if beforeHook != nil && !req.DryRun {
		_, _, _, preBytes, _, _, _, preErr := s.evaluatePatchCandidate(req, cfgPath, setOps, unsetOps)
		if preErr != nil {
			return port.ConfigPatchResult{}, preErr
		}
		if _, _, vErr := s.validateCandidateCrossScope(req, cfgPath, preBytes); vErr != nil {
			return port.ConfigPatchResult{}, vErr
		}
		beforeHook(req.Project)
	}

	// Acquire fixed total lock order only when committing (!DryRun).
	if !req.DryRun {
		unlockLifecycle, lErr := s.acquireConfigLifecycleSharedLock()
		if lErr != nil {
			return port.ConfigPatchResult{}, lErr
		}
		defer unlockLifecycle()

		if strings.TrimSpace(s.configDir) != "" {
			globalCfgPath, _ := s.globalPaths()
			unlockGlobal, gErr := paths.AcquireFileLock(globalCfgPath+".lock", 30*time.Second, 2*time.Second)
			if gErr != nil {
				return port.ConfigPatchResult{}, fmt.Errorf("acquire global config lock: %w", gErr)
			}
			defer unlockGlobal()
		}
		if req.Project {
			unlockProj, pErr := paths.AcquireFileLock(cfgPath+".lock", 30*time.Second, 2*time.Second)
			if pErr != nil {
				return port.ConfigPatchResult{}, fmt.Errorf("acquire project config lock: %w", pErr)
			}
			defer unlockProj()
		}
	}

	origBytes, exists, prevSHA, candidateBytes, changed, changedKeys, removedKeys, evalErr := s.evaluatePatchCandidate(req, cfgPath, setOps, unsetOps)
	if evalErr != nil {
		return port.ConfigPatchResult{}, evalErr
	}

	effective, warnings, valErr := s.validateCandidateCrossScope(req, cfgPath, candidateBytes)
	if valErr != nil {
		return port.ConfigPatchResult{}, valErr
	}

	newSHA := prevSHA
	if changed {
		newSHA = sha256Hex(candidateBytes)
	}
	effCopy := config.CloneProfile(effective)
	if warnings == nil {
		warnings = []config.SecurityWarning{}
	}

	if req.DryRun {
		return port.ConfigPatchResult{
			OK:               true,
			DryRun:           true,
			Changed:          changed,
			Scope:            scope,
			Path:             cfgPath,
			PreviousSHA256:   prevSHA,
			NewSHA256:        newSHA,
			ChangedKeys:      changedKeys,
			RemovedKeys:      removedKeys,
			UndoAvailable:    s.HasUndo(req.Project, req.CWD),
			EffectiveProfile: &effCopy,
			SecurityWarnings: warnings,
		}, nil
	}

	if changed {
		prevUndo, hadPrevUndo, _ := readFileOrEmpty(undoPath)
		wroteUndo := false
		if exists {
			if err := s.writeFile(undoPath, origBytes); err != nil {
				return port.ConfigPatchResult{}, fmt.Errorf("write undo backup: %w", err)
			}
			wroteUndo = true
		}
		if err := s.writeFile(cfgPath, candidateBytes); err != nil {
			if wroteUndo {
				if hadPrevUndo {
					_ = writeFileAtomic(undoPath, prevUndo)
				} else {
					_ = os.Remove(undoPath)
				}
			}
			return port.ConfigPatchResult{}, err
		}
		s.invalidateCache()
	}

	return port.ConfigPatchResult{
		OK:               true,
		DryRun:           false,
		Changed:          changed,
		Scope:            scope,
		Path:             cfgPath,
		PreviousSHA256:   prevSHA,
		NewSHA256:        newSHA,
		ChangedKeys:      changedKeys,
		RemovedKeys:      removedKeys,
		UndoAvailable:    s.HasUndo(req.Project, req.CWD),
		EffectiveProfile: &effCopy,
		SecurityWarnings: warnings,
	}, nil
}

func (s *Store) evaluatePatchCandidate(
	req port.ConfigPatchRequest,
	cfgPath string,
	setOps []validatedSetOp,
	unsetOps []validatedUnsetOp,
) (origBytes []byte, exists bool, prevSHA string, candidateBytes []byte, changed bool, changedKeys []string, removedKeys []string, err error) {
	origBytes, exists, err = readFileOrEmpty(cfgPath)
	if err != nil {
		return nil, false, "", nil, false, nil, nil, err
	}
	if exists {
		prevSHA = sha256Hex(origBytes)
	}
	if req.CheckSHA256 && prevSHA != req.ExpectedSHA256 {
		return nil, false, "", nil, false, nil, nil, fmt.Errorf("%w: %s", port.ErrConfigConflict, cfgPath)
	}

	changedKeys = []string{}
	removedKeys = []string{}

	if !exists && len(setOps) == 0 {
		return origBytes, false, prevSHA, origBytes, false, changedKeys, removedKeys, nil
	}

	src := origBytes
	if !exists || len(bytes.TrimSpace(src)) == 0 {
		src = []byte(defaultConfigHeader + "{\n}\n")
	}

	doc, err := hujson.Parse(src)
	if err != nil {
		return nil, false, "", nil, false, nil, nil, fmt.Errorf("parse %s: %w", cfgPath, err)
	}

	for _, op := range setOps {
		if exists {
			if existing := doc.Find(op.ptr); existing != nil && hujsonValueMatchesTyped(existing, op.val) {
				continue
			}
		}
		if err := setPointerLossless(&doc, op.ptr, op.val); err != nil {
			return nil, false, "", nil, false, nil, nil, fmt.Errorf("apply %s: %w", op.ptr, err)
		}
		changedKeys = append(changedKeys, op.key)
	}
	for _, op := range unsetOps {
		if doc.Find(op.ptr) == nil {
			continue
		}
		patchBytes, mErr := json.Marshal([]map[string]any{{"op": "remove", "path": op.ptr}})
		if mErr != nil {
			return nil, false, "", nil, false, nil, nil, mErr
		}
		if pErr := doc.Patch(patchBytes); pErr != nil {
			return nil, false, "", nil, false, nil, nil, fmt.Errorf("remove %s: %w", op.ptr, pErr)
		}
		removedKeys = append(removedKeys, op.key)
	}

	changed = len(changedKeys) > 0 || len(removedKeys) > 0
	if !changed {
		return origBytes, exists, prevSHA, origBytes, false, changedKeys, removedKeys, nil
	}
	return origBytes, exists, prevSHA, doc.Pack(), true, changedKeys, removedKeys, nil
}

func (s *Store) validateCandidateCrossScope(req port.ConfigPatchRequest, cfgPath string, candidateBytes []byte) (config.Profile, []config.SecurityWarning, error) {
	var candidate config.Profile
	if len(bytes.TrimSpace(candidateBytes)) > 0 {
		parsed, _, pErr := parseProfileJSONC(candidateBytes)
		if pErr != nil {
			return config.Profile{}, nil, fmt.Errorf("validate candidate config: %w", pErr)
		}
		if vErr := config.ValidateProfile(parsed, req.Project); vErr != nil {
			return config.Profile{}, nil, vErr
		}
		candidate = parsed
	}

	base, _ := config.PresetProfile("full")

	if !req.Project {
		globalEff := config.ApplyGlobalProfile(base, candidate)
		if err := config.ValidateProfile(globalEff, false); err != nil {
			return config.Profile{}, nil, err
		}
		// Independent 4-host global validation prevents workspace overrides from hiding invalid global host combinations.
		if err := validateAllHosts(globalEff); err != nil {
			return config.Profile{}, nil, err
		}

		effective := globalEff
		var warnings []config.SecurityWarning
		if strings.TrimSpace(req.CWD) != "" {
			wsPath := filepath.Join(req.CWD, ".agent-hud.jsonc")
			wsRaw, wsExists, wsErr := readFileOrEmpty(wsPath)
			if wsErr == nil && wsExists && len(bytes.TrimSpace(wsRaw)) > 0 {
				if wsProf, hasCustom, pErr := parseProfileJSONC(wsRaw); pErr == nil {
					wsSafe := stripWorkspaceCustomSegments(wsProf)
					if config.ValidateProfile(wsSafe, true) == nil {
						merged, wsWarnings := config.MergeWorkspaceOverlay(globalEff, wsProf, hasCustom)
						for i := range wsWarnings {
							wsWarnings[i].SourcePath = wsPath
						}
						if err := config.ValidateProfile(merged, false); err != nil {
							return config.Profile{}, nil, err
						}
						if err := validateAllHosts(merged); err != nil {
							return config.Profile{}, nil, err
						}
						effective = merged
						warnings = wsWarnings
					}
				}
			}
		}
		return effective, warnings, nil
	}

	// Project scope: read latest global layer, merge workspace candidate safely, and validate merged + 4 hosts.
	globalEff := base
	if strings.TrimSpace(s.configDir) != "" {
		globalPath, _ := s.globalPaths()
		gRaw, gExists, gErr := readFileOrEmpty(globalPath)
		if gErr != nil {
			return config.Profile{}, nil, fmt.Errorf("read global config %s: %w", globalPath, gErr)
		}
		if gExists && len(bytes.TrimSpace(gRaw)) > 0 {
			gProf, _, pErr := parseProfileJSONC(gRaw)
			if pErr != nil {
				return config.Profile{}, nil, fmt.Errorf("parse global config %s: %w", globalPath, pErr)
			}
			if vErr := config.ValidateProfile(gProf, false); vErr != nil {
				return config.Profile{}, nil, fmt.Errorf("invalid global config %s: %w", globalPath, vErr)
			}
			globalEff = config.ApplyGlobalProfile(base, gProf)
		}
	}

	merged, warnings := config.MergeWorkspaceOverlay(globalEff, candidate, false)
	for i := range warnings {
		warnings[i].SourcePath = cfgPath
	}
	if err := config.ValidateProfile(merged, false); err != nil {
		return config.Profile{}, nil, err
	}
	if err := validateAllHosts(merged); err != nil {
		return config.Profile{}, nil, err
	}
	return merged, warnings, nil
}
