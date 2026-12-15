package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

type piOriginalEntry struct {
	Index int             `json:"index"`
	Raw   json.RawMessage `json:"raw"`
}

type piWireRecord struct {
	Source          string            `json:"source"`
	WiredAt         string            `json:"wiredAt"`
	Action          string            `json:"action,omitempty"`
	OriginalEntries []piOriginalEntry `json:"originalEntries,omitempty"`
}

func (s *JSONSettingsStore) piSettingsPath() (string, error) {
	if dir := s.envVal("PI_CODING_AGENT_DIR"); strings.TrimSpace(dir) != "" {
		dir = expandTildePath(dir, paths.HomeDir(s.env))
		return filepath.Join(dir, "settings.json"), nil
	}
	home := paths.HomeDir(s.env)
	if home == "" {
		return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for pi settings.json")
	}
	return filepath.Join(home, ".pi", "agent", "settings.json"), nil
}

func (s *JSONSettingsStore) piWireRecordPath() string {
	return filepath.Join(paths.DataDir(s.env), "backups", "pi-wire.json")
}

func (s *JSONSettingsStore) readPiWireRecordFull() (piWireRecord, bool, error) {
	raw, err := os.ReadFile(s.piWireRecordPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return piWireRecord{}, false, nil
		}
		return piWireRecord{}, false, err
	}
	var rec piWireRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return piWireRecord{}, false, err
	}
	return rec, true, nil
}

func (s *JSONSettingsStore) readPiWireRecord() string {
	rec, ok, err := s.readPiWireRecordFull()
	if err != nil || !ok {
		return ""
	}
	return rec.Source
}

func (s *JSONSettingsStore) writePiWireRecordFull(rec piWireRecord) error {
	if rec.WiredAt == "" {
		rec.WiredAt = time.Now().UTC().Format(time.RFC3339)
	}
	encoded, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return s.writeAtomic(s.piWireRecordPath(), encoded, 0o600)
}

func piEntryDigest(raw json.RawMessage) string {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return sha256HexBytes(bytes.TrimSpace(raw))
	}
	norm, err := json.Marshal(v)
	if err != nil {
		return sha256HexBytes(bytes.TrimSpace(raw))
	}
	return sha256HexBytes(norm)
}

func isLegacyNpmAgentHUD(source string) bool {
	low := strings.ToLower(strings.TrimSpace(source))
	return low == "npm:agent-hud" || strings.HasPrefix(low, "npm:agent-hud@")
}

func isValidRemoteAgentHUDPiSource(source string) bool {
	low := strings.ToLower(strings.TrimSpace(source))
	if isLegacyNpmAgentHUD(low) || !isRemotePiSource(low) {
		return false
	}
	noRef := low
	lastSlash := strings.LastIndex(noRef, "/")
	if lastAt := strings.LastIndex(noRef, "@"); lastAt > lastSlash {
		noRef = noRef[:lastAt]
	}
	if lastHash := strings.LastIndex(noRef, "#"); lastHash > lastSlash {
		noRef = noRef[:lastHash]
	}
	noRef = strings.TrimSuffix(strings.TrimRight(noRef, "/"), ".git")
	return strings.HasSuffix(noRef, "/agent-hud")
}

func piConflictDigest(pkgs []json.RawMessage, settingsDir, home, recorded, managedDir string) string {
	matched := make([]any, 0)
	for _, entry := range pkgs {
		if ok, _, _ := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir); ok {
			matched = append(matched, normalizeRawJSONValue(entry))
		}
	}
	return computeConflictDigest(map[string]any{"packages": matched})
}

func (s *JSONSettingsStore) inspectPi() (port.HostWireStatus, error) {
	sp, err := s.piSettingsPath()
	if err != nil {
		return port.HostWireStatus{}, err
	}
	st := port.HostWireStatus{
		Host:         "pi",
		SettingsPath: sp,
		Detected:     s.detectHost(sp, hostBinaries("pi")...),
		Ownership:    "none",
	}
	recorded := s.readPiWireRecord()
	if strings.TrimSpace(recorded) != "" {
		st.BackupExists = true
	}
	wsRec, hasWSRec, _ := s.readWireStateReadOnly("pi")

	settingsDir := filepath.Dir(sp)
	home := paths.HomeDir(s.env)
	managedDir := ""
	if dd := paths.DataDir(s.env); strings.TrimSpace(dd) != "" {
		managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
	}

	raw, err := os.ReadFile(sp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.ConflictDigest = piConflictDigest(nil, settingsDir, home, recorded, managedDir)
			s.enrichInspectStatus(&st, false)
			return st, nil
		}
		return st, err
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return st, err
	}
	pkgs, err := parsePackagesArray(doc["packages"])
	if err != nil {
		return st, err
	}
	st.ConflictDigest = piConflictDigest(pkgs, settingsDir, home, recorded, managedDir)

	var validSrc string
	var legacyNpmSrc string
	hasRecordedSource := false
	for _, entry := range pkgs {
		matched, _, src := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
		if hasWSRec && wsRec.PiPackageSource != "" && piSourceMatchesExact(src, wsRec.PiPackageSource, settingsDir, home) {
			hasRecordedSource = true
		}
		if !matched {
			continue
		}
		if isLegacyNpmAgentHUD(src) {
			if legacyNpmSrc == "" {
				legacyNpmSrc = src
			}
			continue
		}
		if validSrc == "" {
			validSrc = src
		}
	}

	if validSrc != "" {
		st.Command = validSrc
		st.Ownership = "owned"
		resolved := resolveLocalPiPath(validSrc, settingsDir, home)
		if managedDir != "" && !isRemotePiSource(validSrc) && filepath.Clean(resolved) == managedDir && s.piPackageFS != nil {
			if !VerifyEmbeddedPiPackage(managedDir, s.piPackageFS, s.binaryVersion) {
				st.Wired = false
				st.StatusMessage = "embedded Pi package is missing or corrupted; run `agent-hud doctor --fix --host pi`"
				s.enrichInspectStatus(&st, hasRecordedSource)
				return st, nil
			}
		}
		st.Wired = true
		if legacyNpmSrc != "" {
			st.StatusMessage = "legacy npm:agent-hud entry present alongside valid source; run `agent-hud doctor --fix --host pi` to clean up"
		}
		s.enrichInspectStatus(&st, hasRecordedSource)
		return st, nil
	}

	if legacyNpmSrc != "" {
		st.Wired = false
		st.Command = legacyNpmSrc
		st.Ownership = "owned"
		st.StatusMessage = "legacy invalid npm:agent-hud entry detected; run `agent-hud doctor --fix --host pi` to migrate offline"
	}
	s.enrichInspectStatus(&st, hasRecordedSource)
	return st, nil
}

func piSourceMatchesExact(a, b, settingsDir, home string) bool {
	if a == b {
		return true
	}
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	if isRemotePiSource(a) || isRemotePiSource(b) {
		return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	return resolveLocalPiPath(a, settingsDir, home) == resolveLocalPiPath(b, settingsDir, home)
}

func resolveLocalPiPath(source, settingsDir, home string) string {
	p := expandTildePath(source, home)
	if !filepath.IsAbs(p) && settingsDir != "" {
		p = filepath.Join(settingsDir, p)
	}
	return filepath.Clean(p)
}

func isValidNonManagedUserPiSource(src, settingsDir, home, managedDir string) bool {
	if strings.TrimSpace(src) == "" || isLegacyNpmAgentHUD(src) {
		return false
	}
	if isValidRemoteAgentHUDPiSource(src) {
		return true
	}
	resolved := resolveLocalPiPath(src, settingsDir, home)
	if managedDir != "" && filepath.Clean(resolved) == managedDir {
		return false
	}
	return isAgentHUDPackageDir(resolved)
}

func (s *JSONSettingsStore) wirePi(binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	unlockData, err := s.acquireDataSharedLock()
	if err != nil {
		return port.WireResult{}, err
	}
	defer unlockData()

	if err := s.checkHostCanonicalCollisions("pi"); err != nil {
		return port.WireResult{}, err
	}

	sp, err := s.piSettingsPath()
	if err != nil {
		return port.WireResult{}, err
	}

	realTarget, perm, err := resolveCanonicalTargetAndPerm(sp)
	if err != nil {
		return port.WireResult{}, err
	}
	unlock, err := paths.AcquireFileLock(realTarget+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("lock %s: %w", realTarget, err)
	}
	defer unlock()

	doc := make(map[string]json.RawMessage)
	var origSettingsBytes []byte
	hadOrigSettings := false
	if raw, rErr := os.ReadFile(realTarget); rErr == nil {
		origSettingsBytes = raw
		hadOrigSettings = true
		if len(strings.TrimSpace(string(raw))) > 0 {
			parsed, pErr := parseSettingsObject(raw)
			if pErr != nil {
				return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, pErr)
			}
			doc = parsed
		}
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return port.WireResult{}, rErr
	}

	pkgs, err := parsePackagesArray(doc["packages"])
	if err != nil {
		return port.WireResult{}, fmt.Errorf("parse packages in %s: %w", sp, err)
	}

	recPath := s.piWireRecordPath()
	prevRecBytes, prevRecReadErr := os.ReadFile(recPath)
	hadPrevRecFile := prevRecReadErr == nil
	var prevRec piWireRecord
	hadPrevRec := false
	if hadPrevRecFile {
		if json.Unmarshal(prevRecBytes, &prevRec) == nil {
			hadPrevRec = true
		}
	} else if !errors.Is(prevRecReadErr, os.ErrNotExist) {
		return port.WireResult{}, prevRecReadErr
	}
	recorded := prevRec.Source
	settingsDir := filepath.Dir(sp)
	home := paths.HomeDir(s.env)
	managedDir := ""
	if dd := paths.DataDir(s.env); strings.TrimSpace(dd) != "" {
		managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
	}

	if opts.RequireConflictDigestMatch {
		liveDigest := piConflictDigest(pkgs, settingsDir, home, recorded, managedDir)
		if liveDigest != opts.ExpectedConflictDigest {
			return port.WireResult{}, port.ErrForeignStatusLine
		}
	}

	// Preserve ALL coexisting valid remote git/URL or valid local non-managed agent-hud sources
	// when no explicit --package-dir / AGENT_HUD_PACKAGE_DIR override was supplied.
	explicitOverride := strings.TrimSpace(opts.PackageDir) != "" || strings.TrimSpace(s.envVal("AGENT_HUD_PACKAGE_DIR")) != ""
	existingPreferred := ""
	if !explicitOverride {
		for _, entry := range pkgs {
			matched, _, src := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
			if !matched {
				continue
			}
			if isValidNonManagedUserPiSource(src, settingsDir, home, managedDir) {
				existingPreferred = src
				break
			}
		}
	}

	targetSource := existingPreferred
	if targetSource == "" {
		targetSource, err = s.resolvePiPackageSource(binaryPath, opts)
		if err != nil {
			return port.WireResult{}, err
		}
	}

	var nonLegacyMatched []piOriginalEntry
	hadMatched := false
	hadLegacyNpm := false
	updated := make([]json.RawMessage, 0, len(pkgs)+1)
	inserted := false
	for idx, entry := range pkgs {
		matched, isObj, src := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
		if !matched {
			updated = append(updated, entry)
			continue
		}
		hadMatched = true
		if isLegacyNpmAgentHUD(src) {
			hadLegacyNpm = true
		} else {
			rawCopy := append(json.RawMessage(nil), entry...)
			nonLegacyMatched = append(nonLegacyMatched, piOriginalEntry{Index: idx, Raw: rawCopy})
		}

		if existingPreferred != "" {
			// Retain every coexisting valid non-managed user source without collapsing duplicates;
			// drop legacy npm:agent-hud entries alongside valid user sources.
			if !isLegacyNpmAgentHUD(src) && isValidNonManagedUserPiSource(src, settingsDir, home, managedDir) {
				updated = append(updated, entry)
				inserted = true
			}
			continue
		}
		if inserted {
			continue
		}
		if isObj {
			newObj, uErr := replaceObjectSource(entry, targetSource)
			if uErr == nil {
				updated = append(updated, newObj)
				inserted = true
				continue
			}
		}
		encodedStr, _ := json.Marshal(targetSource)
		updated = append(updated, encodedStr)
		inserted = true
	}
	if !inserted {
		encodedStr, _ := json.Marshal(targetSource)
		updated = append(updated, encodedStr)
	}

	encodedPkgs, err := json.Marshal(updated)
	if err != nil {
		return port.WireResult{}, err
	}
	doc["packages"] = encodedPkgs

	outBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return port.WireResult{}, err
	}
	outBytes = append(outBytes, '\n')

	// Build piWireRecord: unconditionally inherit the first non-empty Action and OriginalEntries
	// (even when OriginalEntries is empty, e.g. "added" or "migrated_legacy_npm").
	nextRec := piWireRecord{
		Source:  targetSource,
		WiredAt: time.Now().UTC().Format(time.RFC3339),
	}
	if hadPrevRec && prevRec.Action != "" {
		nextRec.Action = prevRec.Action
		nextRec.OriginalEntries = prevRec.OriginalEntries
	} else {
		switch {
		case !hadMatched:
			nextRec.Action = "added"
		case existingPreferred != "":
			nextRec.Action = "reused_existing"
		case len(nonLegacyMatched) == 0 && hadLegacyNpm:
			nextRec.Action = "migrated_legacy_npm"
		default:
			allSameManaged := managedDir != ""
			for _, orig := range nonLegacyMatched {
				_, _, src := matchAgentHUDPiEntry(orig.Raw, settingsDir, home, recorded, managedDir)
				if isRemotePiSource(src) || filepath.Clean(resolveLocalPiPath(src, settingsDir, home)) != managedDir {
					allSameManaged = false
					break
				}
			}
			if allSameManaged {
				nextRec.Action = "reused_existing"
			} else {
				nextRec.Action = "replaced_source"
				nextRec.OriginalEntries = nonLegacyMatched
			}
		}
	}

	// Write backups/pi-wire.json FIRST, then settings.json, then wire-state/pi.json.
	if recErr := s.writePiWireRecordFull(nextRec); recErr != nil {
		return port.WireResult{}, fmt.Errorf("write pi wire record: %w", recErr)
	}
	if err := s.writeAtomic(realTarget, outBytes, perm); err != nil {
		rollbackFileBytes(recPath, hadPrevRecFile, prevRecBytes, 0o600)
		return port.WireResult{}, err
	}
	if wsErr := s.mergeWireState("pi", func(rec *WireStateRecord) {
		rec.BinaryPath = binaryPath
		rec.SettingsPath = sp
		rec.PiPackageSource = targetSource
		rec.ContentSHA256 = sha256HexBytes(outBytes)
	}); wsErr != nil {
		rollbackFileBytes(realTarget, hadOrigSettings, origSettingsBytes, perm)
		rollbackFileBytes(recPath, hadPrevRecFile, prevRecBytes, 0o600)
		return port.WireResult{}, fmt.Errorf("write wire-state for pi: %w", wsErr)
	}

	return port.WireResult{
		Host:         "pi",
		SettingsPath: sp,
		Command:      targetSource,
		SkillStatus:  "bundled_pi",
	}, nil
}

func (s *JSONSettingsStore) unwirePi() (port.UnwireResult, error) {
	unlockData, err := s.acquireDataSharedLock()
	if err != nil {
		return port.UnwireResult{}, err
	}
	defer unlockData()

	if err := s.checkHostCanonicalCollisions("pi"); err != nil {
		return port.UnwireResult{}, err
	}
	hRes, err := s.execUnwirePi(nil, false)
	if err != nil {
		return port.UnwireResult{}, err
	}
	return port.UnwireResult{
		Host:           "pi",
		SettingsPath:   hRes.SettingsPath,
		RestoredBackup: hRes.RestoredBackup,
	}, nil
}

func (s *JSONSettingsStore) unwirePiForUninstall(opts port.HostUninstallOptions) (port.HostUninstallResult, error) {
	sp, err := s.piSettingsPath()
	if err != nil {
		res := newHostUninstallResult("pi")
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	if err := s.verifyFrozenTargets("pi", opts.FrozenTargets, sp, "", ""); err != nil {
		res := newHostUninstallResult("pi")
		res.SettingsPath = sp
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	return s.execUnwirePi(&opts, true)
}

func (s *JSONSettingsStore) execUnwirePi(opts *port.HostUninstallOptions, pinned bool) (port.HostUninstallResult, error) {
	res := newHostUninstallResult("pi")
	sp, err := s.piSettingsPath()
	if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	res.SettingsPath = sp

	realTarget, perm, err := resolveCanonicalTargetAndPerm(sp)
	if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	unlock, locked, err := acquireUnwireLock(realTarget+".lock", pinned)
	if err != nil {
		err = fmt.Errorf("lock %s: %w", realTarget, err)
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	defer unlock()

	deferBackup := opts != nil && opts.DeferBackupRemoval
	recPath := s.piWireRecordPath()
	piRec, hasPiRec, prErr := s.readPiWireRecordFull()
	if prErr != nil {
		res.Status = "failed"
		res.Message = prErr.Error()
		return res, prErr
	}
	wsRec, hasWSRec, wsErr := s.readWireStateReadOnly("pi")
	if wsErr != nil {
		res.Status = "failed"
		res.Message = wsErr.Error()
		return res, wsErr
	}

	raw, rErr := os.ReadFile(realTarget)
	if rErr != nil {
		if errors.Is(rErr, os.ErrNotExist) {
			if opts != nil && opts.PiRestoreAction == "replaced_source" && len(opts.ExpectedRestoredDigests) > 0 {
				failErr := errors.New("pi protected original entries unsatisfied: settings.json missing")
				res.Status = "failed"
				res.Message = failErr.Error()
				return res, failErr
			}
			didWork := false
			if hasPiRec && !deferBackup {
				if rmErr := removePathMaybePinned(recPath, pinned); rmErr != nil {
					res.Status = "failed"
					res.Message = rmErr.Error()
					return res, rmErr
				}
				res.RemovedArtifacts = append(res.RemovedArtifacts, recPath)
				didWork = true
			} else if hasPiRec && deferBackup {
				res.RemainingBackups = append(res.RemainingBackups, recPath)
			}
			if hasWSRec {
				if rmErr := s.removeWireState("pi"); rmErr != nil {
					res.Status = "failed"
					res.Message = rmErr.Error()
					return res, rmErr
				}
				didWork = true
			}
			if didWork {
				res.Status = "done"
			}
			return res, nil
		}
		res.Status = "failed"
		res.Message = rErr.Error()
		return res, rErr
	}

	if rErr == nil && !locked {
		cErr := fmt.Errorf("lock %s: target appeared concurrently; retry", realTarget)
		res.Status = "failed"
		res.Message = cErr.Error()
		return res, cErr
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		err = fmt.Errorf("parse %s: %w", sp, err)
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	pkgs, err := parsePackagesArray(doc["packages"])
	if err != nil {
		err = fmt.Errorf("parse packages in %s: %w", sp, err)
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}

	settingsDir := filepath.Dir(sp)
	home := paths.HomeDir(s.env)
	managedDir := ""
	if dd := paths.DataDir(s.env); strings.TrimSpace(dd) != "" {
		managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
	}

	// Step 1: Determine protected multiset (journal options take priority over pi-wire.json).
	protectedCounts := make(map[string]int)
	if opts != nil && opts.PiRestoreAction == "replaced_source" && len(opts.ExpectedRestoredDigests) > 0 {
		for _, d := range opts.ExpectedRestoredDigests {
			if d != "" {
				protectedCounts[d]++
			}
		}
	} else if hasPiRec && piRec.Action == "replaced_source" {
		for _, orig := range piRec.OriginalEntries {
			protectedCounts[piEntryDigest(orig.Raw)]++
		}
	}

	// Step 2: Single-pass scan preserving required protected counts and removing excess agent-hud entries.
	remaining := maps.Clone(protectedCounts)
	out := make([]json.RawMessage, 0, len(pkgs)+len(piRec.OriginalEntries))
	removedManaged := false
	for _, entry := range pkgs {
		d := piEntryDigest(entry)
		if remaining[d] > 0 {
			out = append(out, entry)
			remaining[d]--
			continue
		}
		matched, _, src := matchAgentHUDPiEntry(entry, settingsDir, home, piRec.Source, managedDir)
		if !matched && hasWSRec && wsRec.PiPackageSource != "" && piSourceMatchesExact(src, wsRec.PiPackageSource, settingsDir, home) {
			matched = true
		}
		if matched {
			removedManaged = true
			continue
		}
		out = append(out, entry)
	}

	// Step 3: Insert only missing original entries in ascending original index order.
	hasUnsatisfied := func() bool {
		for _, c := range remaining {
			if c > 0 {
				return true
			}
		}
		return false
	}
	if hasUnsatisfied() && hasPiRec && piRec.Action == "replaced_source" {
		sortedOrig := append([]piOriginalEntry(nil), piRec.OriginalEntries...)
		sort.SliceStable(sortedOrig, func(i, j int) bool {
			return sortedOrig[i].Index < sortedOrig[j].Index
		})
		for _, orig := range sortedOrig {
			d := piEntryDigest(orig.Raw)
			if remaining[d] <= 0 {
				continue
			}
			idx := orig.Index
			if idx < 0 {
				idx = 0
			}
			if idx > len(out) {
				idx = len(out)
			}
			out = slices.Insert(out, idx, orig.Raw)
			remaining[d]--
			res.RestoredBackup = true
		}
	}

	// Fail closed if any protected entry count remains unsatisfied.
	if hasUnsatisfied() {
		failErr := errors.New("pi protected original entries unsatisfied")
		res.Status = "failed"
		res.Message = failErr.Error()
		return res, failErr
	}

	if len(protectedCounts) > 0 && removedManaged {
		res.RestoredBackup = true
	}

	// Step 4: Write back only when packages[] actually changed.
	didWork := false
	origPkgsJSON, _ := json.Marshal(pkgs)
	nextPkgsJSON, _ := json.Marshal(out)
	if len(pkgs) == 0 && len(out) == 0 {
		origPkgsJSON = []byte("[]")
		nextPkgsJSON = []byte("[]")
	}
	if _, hadPackages := doc["packages"]; (hadPackages || len(out) > 0) && !bytes.Equal(origPkgsJSON, nextPkgsJSON) {
		doc["packages"] = nextPkgsJSON
		outBytes, mErr := json.MarshalIndent(doc, "", "  ")
		if mErr != nil {
			res.Status = "failed"
			res.Message = mErr.Error()
			return res, mErr
		}
		outBytes = append(outBytes, '\n')
		var wErr error
		if pinned {
			wErr = s.writeAtomicPinned(realTarget, outBytes, perm)
		} else {
			wErr = s.writeAtomic(realTarget, outBytes, perm)
		}
		if wErr != nil {
			res.Status = "failed"
			res.Message = wErr.Error()
			return res, wErr
		}
		res.AffectedPaths = appendUnique(res.AffectedPaths, sp)
		didWork = true
	}

	if hasWSRec {
		if rmErr := s.removeWireState("pi"); rmErr != nil {
			res.Status = "failed"
			res.Message = rmErr.Error()
			return res, rmErr
		}
		didWork = true
	}
	if hasPiRec {
		if !deferBackup {
			if rmErr := removePathMaybePinned(recPath, pinned); rmErr != nil {
				res.Status = "failed"
				res.Message = rmErr.Error()
				return res, rmErr
			}
			res.RemovedArtifacts = append(res.RemovedArtifacts, recPath)
			didWork = true
		} else {
			res.RemainingBackups = append(res.RemainingBackups, recPath)
		}
	}

	if didWork {
		res.Status = "done"
	} else {
		res.Status = "skipped"
	}
	return res, nil
}

func removePathMaybePinned(p string, pinned bool) error {
	if strings.TrimSpace(p) == "" {
		return nil
	}
	fi, lErr := os.Lstat(p)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return nil
		}
		return lErr
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove symlink %q", p)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("refusing to remove non-regular file %q", p)
	}
	if !pinned {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	canonParent, err := paths.ResolveCanonicalTarget(filepath.Dir(p))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return paths.RemoveRegularFilePinned(canonParent, filepath.Base(p))
}

func (s *JSONSettingsStore) resolvePiPackageSource(binaryPath string, opts port.WireOptions) (string, error) {
	cwd := opts.CWD
	if strings.TrimSpace(cwd) == "" {
		cwd = s.envVal("PWD")
	}
	if strings.TrimSpace(cwd) == "" {
		cwd, _ = os.Getwd()
	}

	raw := opts.PackageDir
	if strings.TrimSpace(raw) == "" {
		raw = s.envVal("AGENT_HUD_PACKAGE_DIR")
	}
	if strings.TrimSpace(raw) != "" {
		return normalizePiSource(raw, cwd, paths.HomeDir(s.env))
	}

	// Check if binaryPath or running os.Executable() sits inside a local agent-hud package tree.
	if repoDir := findLocalAgentHUDRepo(binaryPath); repoDir != "" {
		return repoDir, nil
	}
	if exe, err := os.Executable(); err == nil && !isGoTestBinary(exe) {
		if repoDir := findLocalAgentHUDRepo(exe); repoDir != "" {
			return repoDir, nil
		}
	}

	// Offline standalone binary: extract and verify embedded Pi package into <DataDir>/pi-package/.
	if s.piPackageFS != nil {
		pkgDir, _, err := EnsureEmbeddedPiPackage(paths.DataDir(s.env), s.piPackageFS, s.binaryVersion)
		if err != nil {
			return "", err
		}
		return pkgDir, nil
	}

	return "", fmt.Errorf("cannot resolve Pi package source: no local repository or embedded Pi package available (pass --package-dir)")
}

func findLocalAgentHUDRepo(binPath string) string {
	bin := binPath
	if strings.TrimSpace(bin) == "" {
		return ""
	}
	candidates := []string{bin}
	if resolved, err := filepath.EvalSymlinks(bin); err == nil && resolved != "" && resolved != bin {
		candidates = append(candidates, resolved)
	}
	for _, cand := range candidates {
		dir := filepath.Dir(cand)
		for i := 0; i < 3; i++ {
			if isAgentHUDPackageDir(dir) {
				if abs, err := filepath.Abs(dir); err == nil {
					return filepath.Clean(abs)
				}
				return filepath.Clean(dir)
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func isGoTestBinary(exePath string) bool {
	base := strings.ToLower(filepath.Base(exePath))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

func normalizePiSource(raw, cwd, home string) (string, error) {
	if isRemotePiSource(raw) {
		return strings.TrimSpace(raw), nil
	}
	p := expandTildePath(raw, home)
	if !filepath.IsAbs(p) {
		if strings.TrimSpace(cwd) != "" {
			p = filepath.Join(cwd, p)
		} else {
			abs, err := filepath.Abs(p)
			if err != nil {
				return "", err
			}
			p = abs
		}
	}
	return filepath.Clean(p), nil
}

func isRemotePiSource(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(low, "npm:") ||
		strings.HasPrefix(low, "git:") ||
		strings.HasPrefix(low, "http://") ||
		strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "ssh://")
}

func expandTildePath(p, home string) string {
	if p == "~" && home != "" {
		return home
	}
	if strings.HasPrefix(p, "~/") && home != "" {
		return filepath.Join(home, p[2:])
	}
	return p
}

func parsePackagesArray(raw json.RawMessage) ([]json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func matchAgentHUDPiEntry(entry json.RawMessage, settingsDir, home, recordedSource, managedDir string) (matched bool, isObj bool, source string) {
	var str string
	if json.Unmarshal(entry, &str) == nil {
		if strings.TrimSpace(str) == "" {
			return false, false, ""
		}
		source = str
		return isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir), false, source
	}
	var obj struct {
		Source string `json:"source"`
	}
	if json.Unmarshal(entry, &obj) == nil && strings.TrimSpace(obj.Source) != "" {
		source = obj.Source
		return isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir), true, source
	}
	return false, false, ""
}

func isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir string) bool {
	if strings.TrimSpace(source) == "" {
		return false
	}
	// Tier 3: exact match against recorded last wired source (works even if directory was deleted).
	if strings.TrimSpace(recordedSource) != "" && source == recordedSource {
		return true
	}

	trimmedLow := strings.ToLower(strings.TrimSpace(source))
	// Tier 1: legacy npm / remote git or URL agent-hud package source.
	if trimmedLow == "npm:agent-hud" || strings.HasPrefix(trimmedLow, "npm:agent-hud@") {
		return true
	}
	if isRemotePiSource(source) {
		noRef := trimmedLow
		// Strip trailing @ref or #ref ONLY after the final "/" so user@host or @scope is preserved.
		lastSlash := strings.LastIndex(noRef, "/")
		if lastAt := strings.LastIndex(noRef, "@"); lastAt > lastSlash {
			noRef = noRef[:lastAt]
		}
		if lastHash := strings.LastIndex(noRef, "#"); lastHash > lastSlash {
			noRef = noRef[:lastHash]
		}
		noRef = strings.TrimSuffix(strings.TrimRight(noRef, "/"), ".git")
		return strings.HasSuffix(noRef, "/agent-hud")
	}

	// Local path: preserve trailing spaces verbatim; expand "~/" before resolving relative to settingsDir.
	localPath := expandTildePath(source, home)
	if !filepath.IsAbs(localPath) && settingsDir != "" {
		localPath = filepath.Join(settingsDir, localPath)
	}
	localPath = filepath.Clean(localPath)
	// Match managed offline embedded package directory even if package.json was corrupted/deleted.
	if managedDir != "" && localPath == filepath.Clean(managedDir) {
		return true
	}
	// Match normalized recorded local path (handles ~ vs absolute path variations).
	if strings.TrimSpace(recordedSource) != "" && !isRemotePiSource(recordedSource) && !isLegacyNpmAgentHUD(recordedSource) {
		recLocal := expandTildePath(recordedSource, home)
		if !filepath.IsAbs(recLocal) && settingsDir != "" {
			recLocal = filepath.Join(settingsDir, recLocal)
		}
		if localPath == filepath.Clean(recLocal) {
			return true
		}
	}
	// All other local directories MUST have a valid agent-hud package.json manifest (no blind basename match).
	return isAgentHUDPackageDir(localPath)
}

func isAgentHUDPackageDir(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return false
	}
	var pkg struct {
		Name string `json:"name"`
		Pi   *struct {
			Extensions []string `json:"extensions"`
		} `json:"pi"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return false
	}
	if strings.TrimSpace(pkg.Name) != "agent-hud" || pkg.Pi == nil {
		return false
	}
	for _, ext := range pkg.Pi.Extensions {
		if strings.Contains(filepath.ToSlash(ext), "adapters/pi/index.ts") {
			return true
		}
	}
	return false
}

func replaceObjectSource(entry json.RawMessage, newSource string) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(entry, &m); err != nil {
		return nil, err
	}
	encodedSrc, err := json.Marshal(newSource)
	if err != nil {
		return nil, err
	}
	m["source"] = encodedSrc
	return json.Marshal(m)
}
