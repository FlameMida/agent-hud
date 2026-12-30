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
	"syscall"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

type piOriginalEntry struct {
	Index int             `json:"index"`
	Raw   json.RawMessage `json:"raw"`
}

type piWireRecord struct {
	SettingsPath    string            `json:"settingsPath,omitempty"`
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
	raw, err := readBackupFileBounded(s.piWireRecordPath())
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

func (s *JSONSettingsStore) encodePiWireRecord(rec piWireRecord) ([]byte, error) {
	if rec.WiredAt == "" {
		rec.WiredAt = time.Now().UTC().Format(time.RFC3339)
	}
	encoded, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := checkMaxWriteBytes("pi-wire.json", encoded, paths.MaxConfigFileBytes); err != nil {
		return nil, err
	}
	return encoded, nil
}

func (s *JSONSettingsStore) writePiWireRecordFull(rec piWireRecord) error {
	encoded, err := s.encodePiWireRecord(rec)
	if err != nil {
		return err
	}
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

func piConflictDigest(pkgs []json.RawMessage, settingsDir, home, recorded, managedDir string) (string, error) {
	matched := make([]any, 0)
	for _, entry := range pkgs {
		ok, _, _, err := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
		if err != nil {
			return "", err
		}
		if ok {
			matched = append(matched, normalizeRawJSONValue(entry))
		}
	}
	return computeConflictDigest(map[string]any{"packages": matched}), nil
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
	realTarget, _ := paths.ResolveCanonicalTarget(sp)

	recorded := ""
	recPath := s.piWireRecordPath()
	if piRec, hasPiRec, prErr := s.readPiWireRecordFull(); prErr == nil && hasPiRec {
		st.BackupExists = true
		if realTarget != "" && verifyBackupTargetAttribution(recPath, piRec.SettingsPath, realTarget) == nil {
			recorded = piRec.Source
		}
	} else if prErr != nil {
		st.BackupExists = true
	}
	wsRec, hasWSRec, _ := s.readWireStateReadOnly("pi")
	wsMatches := wireStateMatchesTarget(wsRec, hasWSRec, realTarget)

	settingsDir := filepath.Dir(sp)
	home := paths.HomeDir(s.env)
	managedDir := ""
	if dd := paths.DataDir(s.env); strings.TrimSpace(dd) != "" {
		managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
	}

	raw, err := readConfigFileBounded(sp, true)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			st.ConflictDigest, _ = piConflictDigest(nil, settingsDir, home, recorded, managedDir)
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
	digest, dErr := piConflictDigest(pkgs, settingsDir, home, recorded, managedDir)
	if dErr != nil {
		return st, dErr
	}
	st.ConflictDigest = digest

	var validSrc string
	var legacyNpmSrc string
	hasRecordedSource := false
	for _, entry := range pkgs {
		matched, _, src, mErr := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
		if mErr != nil {
			return st, mErr
		}
		if wsMatches && wsRec.PiPackageSource != "" && piSourceMatchesExact(src, wsRec.PiPackageSource, settingsDir, home) {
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

func isValidNonManagedUserPiSource(src, settingsDir, home, managedDir string) (bool, error) {
	if strings.TrimSpace(src) == "" || isLegacyNpmAgentHUD(src) {
		return false, nil
	}
	if isValidRemoteAgentHUDPiSource(src) {
		return true, nil
	}
	resolved := resolveLocalPiPath(src, settingsDir, home)
	if managedDir != "" && filepath.Clean(resolved) == managedDir {
		return false, nil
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

	settingsDir := filepath.Dir(sp)
	home := paths.HomeDir(s.env)
	managedDir := ""
	if dd := paths.DataDir(s.env); strings.TrimSpace(dd) != "" {
		managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
	}

	// Pre-check whether an embedded Pi package must be extracted OUTSIDE wire-state/pi.json.lock
	// (strict acyclic lock order: L1a -> settings.lock -> pi-package.lock; release pi-package.lock -> wire-state/pi.json.lock).
	explicitOverride := strings.TrimSpace(opts.PackageDir) != "" || strings.TrimSpace(s.envVal("AGENT_HUD_PACKAGE_DIR")) != ""
	preExistingPreferred := ""
	if !explicitOverride {
		if preRaw, preErr := readConfigFileBounded(realTarget, true); preErr == nil && len(strings.TrimSpace(string(preRaw))) > 0 {
			preDoc, pErr := parseSettingsObject(preRaw)
			if pErr != nil {
				return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, pErr)
			}
			prePkgs, pkErr := parsePackagesArray(preDoc["packages"])
			if pkErr != nil {
				return port.WireResult{}, fmt.Errorf("parse packages in %s: %w", sp, pkErr)
			}
			for _, entry := range prePkgs {
				matched, _, src, mErr := matchAgentHUDPiEntry(entry, settingsDir, home, "", managedDir)
				if mErr != nil {
					return port.WireResult{}, mErr
				}
				if !matched {
					continue
				}
				validUser, vErr := isValidNonManagedUserPiSource(src, settingsDir, home, managedDir)
				if vErr != nil {
					return port.WireResult{}, vErr
				}
				if validUser {
					preExistingPreferred = src
					break
				}
			}
		} else if preErr != nil && !errors.Is(preErr, os.ErrNotExist) {
			return port.WireResult{}, preErr
		}
	}

	resolvedPkgSource := preExistingPreferred
	if resolvedPkgSource == "" {
		resolvedPkgSource, err = s.resolvePiPackageSource(binaryPath, opts)
		if err != nil {
			return port.WireResult{}, err
		}
	}

	// Acquire leaf lock wire-state/pi.json.lock, re-read settings/backup/wire-state, verify attribution,
	// enforce write-side capacity limits, commit, and roll back inside the leaf lock on any error.
	unlockWS, err := s.acquireWireStateLock("pi")
	if err != nil {
		return port.WireResult{}, fmt.Errorf("lock wire-state for pi: %w", err)
	}
	defer unlockWS()

	doc := make(map[string]json.RawMessage)
	var origSettingsBytes []byte
	hadOrigSettings := false
	if raw, rErr := readConfigFileBounded(realTarget, true); rErr == nil {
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
	prevRecBytes, prevRecReadErr := readBackupFileBounded(recPath)
	hadPrevRecFile := prevRecReadErr == nil
	var prevRec piWireRecord
	hadPrevRec := false
	if hadPrevRecFile {
		if uErr := json.Unmarshal(prevRecBytes, &prevRec); uErr != nil {
			return port.WireResult{}, fmt.Errorf("corrupt pi backup %s (%w); preserving untouched — resolve manually", recPath, uErr)
		}
		if attrErr := verifyBackupTargetAttribution(recPath, prevRec.SettingsPath, realTarget); attrErr != nil {
			return port.WireResult{}, attrErr
		}
		hadPrevRec = true
	} else if !errors.Is(prevRecReadErr, os.ErrNotExist) {
		return port.WireResult{}, prevRecReadErr
	}

	wsPrev, hasWSPrev, wsReadErr := s.readWireStateReadOnly("pi")
	if wsReadErr != nil {
		return port.WireResult{}, fmt.Errorf("read wire-state for pi: %w", wsReadErr)
	}
	if hasWSPrev {
		if attrErr := verifyWireStateTargetAttribution("pi", wsPrev, realTarget, ""); attrErr != nil {
			return port.WireResult{}, attrErr
		}
	}

	recorded := prevRec.Source
	if opts.RequireConflictDigestMatch {
		liveDigest, dErr := piConflictDigest(pkgs, settingsDir, home, recorded, managedDir)
		if dErr != nil {
			return port.WireResult{}, dErr
		}
		if liveDigest != opts.ExpectedConflictDigest {
			return port.WireResult{}, port.ErrForeignStatusLine
		}
	}

	// Re-evaluate existing non-managed user source inside leaf lock with recorded backup source.
	existingPreferred := ""
	if !explicitOverride {
		for _, entry := range pkgs {
			matched, _, src, mErr := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
			if mErr != nil {
				return port.WireResult{}, mErr
			}
			if !matched {
				continue
			}
			validUser, vErr := isValidNonManagedUserPiSource(src, settingsDir, home, managedDir)
			if vErr != nil {
				return port.WireResult{}, vErr
			}
			if validUser {
				existingPreferred = src
				break
			}
		}
	}

	targetSource := existingPreferred
	if targetSource == "" {
		targetSource = resolvedPkgSource
	}

	var nonLegacyMatched []piOriginalEntry
	hadMatched := false
	hadLegacyNpm := false
	updated := make([]json.RawMessage, 0, len(pkgs)+1)
	inserted := false
	for idx, entry := range pkgs {
		matched, isObj, src, mErr := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
		if mErr != nil {
			return port.WireResult{}, mErr
		}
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
			validUser := false
			if !isLegacyNpmAgentHUD(src) {
				var vErr error
				validUser, vErr = isValidNonManagedUserPiSource(src, settingsDir, home, managedDir)
				if vErr != nil {
					return port.WireResult{}, vErr
				}
			}
			if validUser {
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
	if err := checkMaxWriteBytes(sp, outBytes, paths.MaxConfigFileBytes); err != nil {
		return port.WireResult{}, err
	}

	// Build piWireRecord with canonical target attribution; preserve first non-empty Action & OriginalEntries.
	nextRec := piWireRecord{
		SettingsPath: realTarget,
		Source:       targetSource,
		WiredAt:      time.Now().UTC().Format(time.RFC3339),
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
				_, _, src, mErr := matchAgentHUDPiEntry(orig.Raw, settingsDir, home, recorded, managedDir)
				if mErr != nil {
					return port.WireResult{}, mErr
				}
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

	// Pre-write capacity checks for ALL output files BEFORE the first destructive disk write.
	recBytes, err := s.encodePiWireRecord(nextRec)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("encode pi wire record: %w", err)
	}
	candidateWS := wsPrev
	candidateWS.Host = "pi"
	candidateWS.BinaryPath = binaryPath
	candidateWS.SettingsPath = sp
	candidateWS.PiPackageSource = targetSource
	candidateWS.ContentSHA256 = sha256HexBytes(outBytes)
	if _, err := encodeWireState(candidateWS); err != nil {
		return port.WireResult{}, fmt.Errorf("encode wire-state for pi: %w", err)
	}

	// Write backups/pi-wire.json FIRST, then settings.json, then wire-state/pi.json inside leaf lock.
	if recErr := s.writeAtomic(recPath, recBytes, 0o600); recErr != nil {
		return port.WireResult{}, fmt.Errorf("write pi wire record: %w", recErr)
	}
	if err := s.writeAtomic(realTarget, outBytes, perm); err != nil {
		rollbackFileBytes(recPath, hadPrevRecFile, prevRecBytes, 0o600)
		return port.WireResult{}, err
	}
	if wsErr := s.mergeWireStateUnlocked("pi", func(rec *WireStateRecord) {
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
	wsPath := s.wireStatePath("pi")

	// Check shared state existence ONLY AFTER acquiring settings.lock.
	// When BOTH pi-wire.json and wire-state/pi.json are absent, skip wire-state.lock (no empty dir created)
	// and never consume any shared record that appears later, while still stripping owned settings entries.
	recExists, rExErr := fileExistsNoFollow(recPath)
	if rExErr != nil {
		res.Status = "failed"
		res.Message = rExErr.Error()
		return res, rExErr
	}
	wsExists, wExErr := fileExistsNoFollow(wsPath)
	if wExErr != nil {
		res.Status = "failed"
		res.Message = wExErr.Error()
		return res, wExErr
	}
	consumeShared := recExists || wsExists
	if consumeShared && !pinned {
		unlockWS, wsLockErr := s.acquireWireStateLock("pi")
		if wsLockErr != nil {
			res.Status = "failed"
			res.Message = wsLockErr.Error()
			return res, wsLockErr
		}
		defer unlockWS()
	}

	var piRec piWireRecord
	var hasPiRec bool
	var wsRec WireStateRecord
	var hasWSRec bool
	if consumeShared {
		var prErr error
		piRec, hasPiRec, prErr = s.readPiWireRecordFull()
		if prErr != nil {
			res.Status = "failed"
			res.Message = prErr.Error()
			return res, prErr
		}
		if hasPiRec {
			if attrErr := verifyBackupTargetAttribution(recPath, piRec.SettingsPath, realTarget); attrErr != nil {
				res.Status = "failed"
				res.Message = attrErr.Error()
				return res, attrErr
			}
		}
		var wsErr error
		wsRec, hasWSRec, wsErr = s.readWireStateReadOnly("pi")
		if wsErr != nil {
			res.Status = "failed"
			res.Message = wsErr.Error()
			return res, wsErr
		}
		if hasWSRec {
			if attrErr := verifyWireStateTargetAttribution("pi", wsRec, realTarget, ""); attrErr != nil {
				res.Status = "failed"
				res.Message = attrErr.Error()
				return res, attrErr
			}
		}
	}
	wsMatches := wireStateMatchesTarget(wsRec, hasWSRec, realTarget)

	raw, rErr := readConfigFileBounded(realTarget, true)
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
				if rmErr := s.removeWireStateUnlocked("pi"); rmErr != nil {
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
		matched, _, src, mErr := matchAgentHUDPiEntry(entry, settingsDir, home, piRec.Source, managedDir)
		if mErr != nil {
			res.Status = "failed"
			res.Message = mErr.Error()
			return res, mErr
		}
		if !matched && wsMatches && wsRec.PiPackageSource != "" && piSourceMatchesExact(src, wsRec.PiPackageSource, settingsDir, home) {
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
		if szErr := checkMaxWriteBytes(sp, outBytes, paths.MaxConfigFileBytes); szErr != nil {
			res.Status = "failed"
			res.Message = szErr.Error()
			return res, szErr
		}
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
		if rmErr := s.removeWireStateUnlocked("pi"); rmErr != nil {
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
	repoDir, rErr := findLocalAgentHUDRepo(binaryPath)
	if rErr != nil {
		return "", rErr
	}
	if repoDir != "" {
		return repoDir, nil
	}
	if exe, err := os.Executable(); err == nil && !isGoTestBinary(exe) {
		repoDir, rErr = findLocalAgentHUDRepo(exe)
		if rErr != nil {
			return "", rErr
		}
		if repoDir != "" {
			return repoDir, nil
		}
	}

	// Offline standalone binary: extract and verify embedded Pi package into <DataDir>/pi-package/.
	// Caller (wirePi) already holds L1a (SH), so call ensureEmbeddedPiPackageLocked directly without re-locking L1a.
	if s.piPackageFS != nil {
		dd := paths.DataDir(s.env)
		if strings.TrimSpace(dd) == "" {
			return "", fmt.Errorf("cannot extract embedded Pi package: empty data directory")
		}
		pkgDir, _, _, err := ensureEmbeddedPiPackageLocked(dd, s.piPackageFS, s.binaryVersion, false)
		if err != nil {
			return "", err
		}
		return pkgDir, nil
	}

	return "", fmt.Errorf("cannot resolve Pi package source: no local repository or embedded Pi package available (pass --package-dir)")
}

func findLocalAgentHUDRepo(binPath string) (string, error) {
	bin := binPath
	if strings.TrimSpace(bin) == "" {
		return "", nil
	}
	candidates := []string{bin}
	if resolved, err := filepath.EvalSymlinks(bin); err == nil && resolved != "" && resolved != bin {
		candidates = append(candidates, resolved)
	}
	for _, cand := range candidates {
		dir := filepath.Dir(cand)
		for i := 0; i < 3; i++ {
			ok, err := isAgentHUDPackageDir(dir)
			if err != nil {
				return "", err
			}
			if ok {
				if abs, err := filepath.Abs(dir); err == nil {
					return filepath.Clean(abs), nil
				}
				return filepath.Clean(dir), nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "", nil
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

func matchAgentHUDPiEntry(entry json.RawMessage, settingsDir, home, recordedSource, managedDir string) (matched bool, isObj bool, source string, err error) {
	var str string
	if json.Unmarshal(entry, &str) == nil {
		if strings.TrimSpace(str) == "" {
			return false, false, "", nil
		}
		source = str
		ok, sErr := isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir)
		return ok, false, source, sErr
	}
	var obj struct {
		Source string `json:"source"`
	}
	if json.Unmarshal(entry, &obj) == nil && strings.TrimSpace(obj.Source) != "" {
		source = obj.Source
		ok, sErr := isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir)
		return ok, true, source, sErr
	}
	return false, false, "", nil
}

func isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir string) (bool, error) {
	if strings.TrimSpace(source) == "" {
		return false, nil
	}
	// Tier 3: exact match against recorded last wired source (works even if directory was deleted).
	if strings.TrimSpace(recordedSource) != "" && source == recordedSource {
		return true, nil
	}

	trimmedLow := strings.ToLower(strings.TrimSpace(source))
	// Tier 1: legacy npm / remote git or URL agent-hud package source.
	if trimmedLow == "npm:agent-hud" || strings.HasPrefix(trimmedLow, "npm:agent-hud@") {
		return true, nil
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
		return strings.HasSuffix(noRef, "/agent-hud"), nil
	}

	// Local path: preserve trailing spaces verbatim; expand "~/" before resolving relative to settingsDir.
	localPath := expandTildePath(source, home)
	if !filepath.IsAbs(localPath) && settingsDir != "" {
		localPath = filepath.Join(settingsDir, localPath)
	}
	localPath = filepath.Clean(localPath)
	// Match managed offline embedded package directory even if package.json was corrupted/deleted.
	if managedDir != "" && localPath == filepath.Clean(managedDir) {
		return true, nil
	}
	// Match normalized recorded local path (handles ~ vs absolute path variations).
	if strings.TrimSpace(recordedSource) != "" && !isRemotePiSource(recordedSource) && !isLegacyNpmAgentHUD(recordedSource) {
		recLocal := expandTildePath(recordedSource, home)
		if !filepath.IsAbs(recLocal) && settingsDir != "" {
			recLocal = filepath.Join(settingsDir, recLocal)
		}
		if localPath == filepath.Clean(recLocal) {
			return true, nil
		}
	}
	// All other local directories MUST have a valid agent-hud package.json manifest (no blind basename match).
	return isAgentHUDPackageDir(localPath)
}

func isAgentHUDPackageDir(dir string) (bool, error) {
	raw, err := readConfigFileBounded(filepath.Join(dir, "package.json"), true)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return false, nil
		}
		return false, err
	}
	var pkg struct {
		Name string `json:"name"`
		Pi   *struct {
			Extensions []string `json:"extensions"`
		} `json:"pi"`
	}
	if json.Unmarshal(raw, &pkg) != nil {
		return false, nil
	}
	if strings.TrimSpace(pkg.Name) != "agent-hud" || pkg.Pi == nil {
		return false, nil
	}
	for _, ext := range pkg.Pi.Extensions {
		if strings.Contains(filepath.ToSlash(ext), "adapters/pi/index.ts") {
			return true, nil
		}
	}
	return false, nil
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
