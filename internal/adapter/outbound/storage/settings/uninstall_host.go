package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

var _ port.UninstallHostStore = (*JSONSettingsStore)(nil)

func (s *JSONSettingsStore) acquireDataSharedLock() (func(), error) {
	lp := paths.LifecycleDataLockPath(s.env)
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

func (s *JSONSettingsStore) validateDataLease(lease port.DataExclusiveLease) error {
	if lease == nil {
		return errors.New("exclusive data lease is required for uninstall operation")
	}
	expected := paths.DataDir(s.env)
	got := lease.DataDir()
	if strings.TrimSpace(expected) == "" || strings.TrimSpace(got) == "" {
		return errors.New("invalid exclusive data lease: empty data directory")
	}
	expCanon, err1 := paths.ResolveCanonicalTarget(expected)
	gotCanon, err2 := paths.ResolveCanonicalTarget(got)
	if err1 != nil || err2 != nil {
		if !sameCanonicalPath(expected, got) {
			return fmt.Errorf("exclusive data lease directory mismatch: got %q, want %q", got, expected)
		}
		return nil
	}
	if !sameCanonicalPath(expCanon, gotCanon) {
		return fmt.Errorf("exclusive data lease directory mismatch: got %q, want %q", gotCanon, expCanon)
	}
	return nil
}

func sameCanonicalPath(a, b string) bool {
	ca := filepath.Clean(a)
	cb := filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func canonicalCompareKey(p string) string {
	c := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(c)
	}
	return c
}

// checkHostCanonicalCollisions resolves all host artifacts before acquiring any host lock and
// fails closed if any two distinct artifacts alias the same canonical file or lock file.
func (s *JSONSettingsStore) checkHostCanonicalCollisions(host string) error {
	h := strings.ToLower(strings.TrimSpace(host))
	type namedPath struct {
		label    string
		path     string
		lockPath string
		optional bool
	}
	var items []namedPath
	switch h {
	case "claude":
		sp, err := s.settingsPath("claude")
		if err != nil {
			return err
		}
		items = append(items, namedPath{label: "settings", path: sp})
	case "agy":
		sp, err := s.settingsPath("agy")
		if err != nil {
			return err
		}
		hp, err := s.AgyHooksPath()
		if err != nil {
			return err
		}
		items = append(items,
			namedPath{label: "settings", path: sp},
			namedPath{label: "hooks", path: hp},
		)
	case "codex":
		sp, err := s.codexConfigPath()
		if err != nil {
			return err
		}
		items = append(items, namedPath{label: "settings", path: sp})
	case "pi":
		sp, err := s.piSettingsPath()
		if err != nil {
			return err
		}
		items = append(items, namedPath{label: "settings", path: sp})
		if pr := s.piWireRecordPath(); strings.TrimSpace(pr) != "" {
			items = append(items, namedPath{label: "pi-wire", path: pr})
		}
	default:
		return fmt.Errorf("unsupported host %q", host)
	}

	if h != "pi" {
		if _, skillsRoot, _, skillFile, supported, err := s.skillPathComponents(h); err == nil && supported && strings.TrimSpace(skillFile) != "" {
			// A symlinked/broken skill is conservatively preserved without locking or modifying it,
			// so only check collisions when its canonical target resolves cleanly.
			// Match the actual skill lock acquired by syncManagedSkillLocked (<skillsRoot>/agent-hud.lock).
			lockP := filepath.Join(skillsRoot, "agent-hud.lock")
			if canonSR, srErr := paths.ResolveCanonicalTarget(skillsRoot); srErr == nil {
				lockP = filepath.Join(canonSR, "agent-hud.lock")
			}
			items = append(items, namedPath{label: "skill", path: skillFile, lockPath: lockP, optional: true})
		}
	}
	if ws := s.wireStatePath(h); strings.TrimSpace(ws) != "" {
		items = append(items, namedPath{label: "wire-state", path: ws})
	}

	seen := make(map[string]string, len(items))
	seenLocks := make(map[string]string, len(items))
	for _, it := range items {
		canon, err := paths.ResolveCanonicalTarget(it.path)
		if err != nil {
			if it.optional {
				continue
			}
			return fmt.Errorf("resolve canonical %s path for %s: %w", it.label, h, err)
		}
		key := canonicalCompareKey(canon)
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("canonical path collision for %s between %s and %s (%s)", h, prev, it.label, canon)
		}
		seen[key] = it.label
		actualLock := canon + ".lock"
		if it.lockPath != "" {
			actualLock = it.lockPath
		}
		lockKey := canonicalCompareKey(actualLock)
		if prev, dup := seenLocks[lockKey]; dup {
			return fmt.Errorf("canonical lock path collision for %s between %s and %s (%s)", h, prev, it.label, actualLock)
		}
		seenLocks[lockKey] = it.label
	}
	return nil
}

func (s *JSONSettingsStore) writeAtomic(path string, data []byte, perm os.FileMode) error {
	if s.writeAtomicHook != nil {
		if err := s.writeAtomicHook(path, data); err != nil {
			return err
		}
	}
	return writeAtomicWithPerm(path, data, perm)
}

func (s *JSONSettingsStore) writeAtomicPinnedWithLabel(hookLabel, canonicalParent, baseName string, data []byte, perm os.FileMode) error {
	if s.writeAtomicHook != nil {
		if err := s.writeAtomicHook(hookLabel, data); err != nil {
			return err
		}
	}
	return paths.WriteFilePinned(canonicalParent, baseName, data, perm)
}

func (s *JSONSettingsStore) writeAtomicPinned(realTarget string, data []byte, perm os.FileMode) error {
	return s.writeAtomicPinnedWithLabel(realTarget, filepath.Dir(realTarget), filepath.Base(realTarget), data, perm)
}

func (s *JSONSettingsStore) enrichInspectStatus(st *port.HostWireStatus, piHasRecordedSource bool) {
	if st == nil {
		return
	}
	rec, hasRec, err := s.readWireStateReadOnly(st.Host)
	if err != nil {
		st.WireStatePresent = true
		st.WireStateDrift = true
		st.WireStateError = err.Error()
		diag := "corrupt_wire_state: " + err.Error()
		msg := strings.TrimSpace(st.StatusMessage)
		if msg == "" || msg == "not wired" || msg == "not detected" {
			st.StatusMessage = diag
		} else if !strings.Contains(msg, "corrupt_wire_state:") {
			st.StatusMessage = msg + "; " + diag
		}
		st.SkillPath, st.SkillStatus, st.SkillError = s.classifySkillReadOnly(st.Host, WireStateRecord{}, false)
		return
	}
	st.WireStatePresent = hasRec
	st.SkillPath, st.SkillStatus, st.SkillError = s.classifySkillReadOnly(st.Host, rec, hasRec)
	if hasRec {
		st.WireStateDrift = computeWireStateDrift(st.Host, rec, *st, piHasRecordedSource)
	}
}

func normalizeRawJSONValue(raw json.RawMessage) any {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return trimmed
	}
	return v
}

func computeConflictDigest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return sha256HexBytes([]byte(fmt.Sprintf("%v", v)))
	}
	return sha256HexBytes(b)
}

func (s *JSONSettingsStore) verifyFrozenTargets(host string, frozen *port.UninstallJournalTargets, settingsPath, hooksPath, skillPath string) error {
	if frozen == nil {
		return nil
	}
	if want, ok := frozen.ResolvedHostSettingsTargets[host]; ok && want != "" {
		got, err := paths.ResolveCanonicalTarget(settingsPath)
		if err != nil {
			return fmt.Errorf("frozen target check failed for %s settings: %w", host, err)
		}
		if !sameCanonicalPath(want, got) {
			return fmt.Errorf("frozen uninstall target drift for %s settings: got %q, want %q", host, got, want)
		}
	}
	if host == "agy" {
		if want, ok := frozen.ResolvedHostHooksTargets["agy"]; ok && want != "" {
			got, err := paths.ResolveCanonicalTarget(hooksPath)
			if err != nil {
				return fmt.Errorf("frozen target check failed for agy hooks: %w", err)
			}
			if !sameCanonicalPath(want, got) {
				return fmt.Errorf("frozen uninstall target drift for agy hooks: got %q, want %q", got, want)
			}
		}
	}
	if host != "pi" && skillPath != "" {
		if want, ok := frozen.HostSkills[host]; ok && want != "" && !sameCanonicalPath(want, skillPath) {
			return fmt.Errorf("frozen uninstall target drift for %s skill: got %q, want %q", host, skillPath, want)
		}
	}
	return nil
}

// InspectHostDependencies returns a read-only dependency snapshot for the given host without
// creating any directories or lock files.
func (s *JSONSettingsStore) InspectHostDependencies(host string) (port.HostDependencySnapshot, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	snap := port.HostDependencySnapshot{
		Host:                   h,
		ProbeComplete:          true,
		PrimarySlotOwnership:   string(OwnershipNone),
		BoundBinaryPaths:       []string{},
		ActiveArtifacts:        []string{},
		PendingRestoreDigests:  []string{},
		ObservedPackageDigests: []string{},
	}
	appendErr := func(msg string) {
		snap.ProbeComplete = false
		if snap.ProbeError == "" {
			snap.ProbeError = msg
		} else {
			snap.ProbeError += "; " + msg
		}
	}

	var sp string
	var err error
	switch h {
	case "claude", "agy":
		sp, err = s.settingsPath(h)
	case "codex":
		sp, err = s.codexConfigPath()
	case "pi":
		sp, err = s.piSettingsPath()
	default:
		return port.HostDependencySnapshot{}, fmt.Errorf("unsupported host %q", host)
	}
	if err != nil {
		appendErr(err.Error())
		return snap, nil
	}
	snap.SettingsPath = sp
	if resolved, rErr := paths.ResolveCanonicalTarget(sp); rErr != nil {
		appendErr(fmt.Sprintf("resolve settings target: %v", rErr))
	} else {
		snap.ResolvedSettingsTarget = resolved
	}

	switch h {
	case "agy":
		if hp, hErr := s.AgyHooksPath(); hErr != nil {
			appendErr(fmt.Sprintf("resolve agy hooks path: %v", hErr))
		} else {
			snap.HooksPath = hp
			if resolved, rErr := paths.ResolveCanonicalTarget(hp); rErr != nil {
				appendErr(fmt.Sprintf("resolve hooks target: %v", rErr))
			} else {
				snap.ResolvedHooksTarget = resolved
			}
		}
	case "claude":
		snap.HooksPath = sp
		snap.ResolvedHooksTarget = snap.ResolvedSettingsTarget
	}

	if h == "pi" {
		snap.SkillStatus = "bundled_pi"
	} else if _, _, _, sf, supported, sErr := s.skillPathComponents(h); sErr == nil && supported {
		snap.SkillPath = sf
	}

	rec, hasRec, wsErr := s.readWireStateReadOnly(h)
	if wsErr != nil {
		appendErr(fmt.Sprintf("read wire-state: %v", wsErr))
	} else {
		wsForSkill := rec
		hasWSForSkill := hasRec && snap.ResolvedSettingsTarget != "" && wireStateMatchesTarget(rec, hasRec, snap.ResolvedSettingsTarget)
		if hasWSForSkill && h == "agy" && snap.ResolvedHooksTarget != "" && strings.TrimSpace(rec.HooksPath) != "" {
			if verifyWireStateTargetAttribution("agy", rec, snap.ResolvedSettingsTarget, snap.ResolvedHooksTarget) != nil {
				hasWSForSkill = false
			}
		}
		if !hasWSForSkill {
			wsForSkill = WireStateRecord{}
		}
		_, snap.SkillStatus, _ = s.classifySkillReadOnly(h, wsForSkill, hasWSForSkill)
		if snap.SkillPath != "" && (snap.SkillStatus == "installed_managed" || snap.SkillStatus == "outdated_managed") {
			snap.ActiveArtifacts = append(snap.ActiveArtifacts, snap.SkillPath)
		}
	}

	seenBin := make(map[string]struct{})
	addBoundBinary := func(tok string) {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			return
		}
		if _, ok := seenBin[tok]; !ok {
			seenBin[tok] = struct{}{}
			snap.BoundBinaryPaths = append(snap.BoundBinaryPaths, tok)
		}
		refManaged, refCurrent := s.classifyBinaryReference(tok)
		if refManaged {
			snap.ReferencesManagedBinary = true
		}
		if refCurrent {
			snap.ReferencesCurrentBinary = true
		}
	}

	switch h {
	case "claude", "agy":
		if _, bErr := os.Lstat(s.backupPath(h)); bErr == nil {
			snap.BackupAvailable = true
		}
		if h == "agy" {
			if _, bErr := os.Lstat(s.agyHooksBackupPath()); bErr == nil {
				snap.BackupAvailable = true
			}
		}
		if snap.ResolvedSettingsTarget != "" {
			raw, rErr := readConfigFileBounded(snap.ResolvedSettingsTarget, true)
			if rErr == nil && len(strings.TrimSpace(string(raw))) > 0 {
				doc, pErr := parseSettingsObject(raw)
				if pErr != nil {
					snap.PrimarySlotOwnership = string(OwnershipUnknown)
					appendErr(fmt.Sprintf("parse settings: %v", pErr))
				} else {
					own, cmd := ClassifyStatusLineOwnership(h, doc["statusLine"])
					snap.PrimarySlotOwnership = string(own)
					snap.PrimarySlotCommand = cmd
					if own == OwnershipOwned {
						snap.ActiveArtifacts = append(snap.ActiveArtifacts, sp)
						if toks := splitCommandTokens(cmd); len(toks) > 0 {
							addBoundBinary(toks[0])
						}
					}
					if h == "claude" {
						bins := collectOwnedClaudeHookBinaries(doc)
						if len(bins) > 0 {
							snap.HooksOwned = true
							snap.ActiveArtifacts = appendUnique(snap.ActiveArtifacts, sp)
							for _, b := range bins {
								addBoundBinary(b)
							}
						}
					}
				}
			} else if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				appendErr(fmt.Sprintf("read settings: %v", rErr))
			}
		}
		if h == "agy" && snap.ResolvedHooksTarget != "" {
			raw, rErr := readConfigFileBounded(snap.ResolvedHooksTarget, true)
			if rErr == nil && len(strings.TrimSpace(string(raw))) > 0 {
				doc, pErr := parseSettingsObject(raw)
				if pErr != nil {
					appendErr(fmt.Sprintf("parse hooks: %v", pErr))
				} else {
					hOwn, _ := classifyAgyHooksEntry(doc["agent-hud"])
					if hOwn == OwnershipOwned {
						snap.HooksOwned = true
						snap.ActiveArtifacts = appendUnique(snap.ActiveArtifacts, snap.HooksPath)
						for _, b := range collectOwnedAgyHookBinaries(doc["agent-hud"]) {
							addBoundBinary(b)
						}
					}
				}
			} else if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				appendErr(fmt.Sprintf("read hooks: %v", rErr))
			}
		}

	case "codex":
		if _, bErr := os.Lstat(s.codexBackupPath()); bErr == nil {
			snap.BackupAvailable = true
		}
		if snap.ResolvedSettingsTarget != "" {
			raw, rErr := readConfigFileBounded(snap.ResolvedSettingsTarget, true)
			if rErr == nil && len(strings.TrimSpace(string(raw))) > 0 {
				parsed, pErr := analyzeCodexTOML(string(raw))
				if pErr != nil {
					snap.PrimarySlotOwnership = string(OwnershipUnknown)
					appendErr(fmt.Sprintf("parse codex config: %v", pErr))
				} else {
					snap.PrimarySlotOwnership = string(parsed.providerOwnership)
					if parsed.mcpCommand != "" {
						snap.PrimarySlotCommand = parsed.mcpCommand + " mcp"
					} else if parsed.hasEnabledPlugin {
						snap.PrimarySlotCommand = "plugin:agent-hud"
					}
					snap.MCPOwned = parsed.mcpOwnership == OwnershipOwned
					snap.PluginEnabled = parsed.hasEnabledPlugin
					if parsed.providerOurs || snap.MCPOwned || snap.PluginEnabled {
						snap.ActiveArtifacts = appendUnique(snap.ActiveArtifacts, sp)
					}
					if snap.MCPOwned && parsed.mcpCommand != "" {
						addBoundBinary(parsed.mcpCommand)
					}
					if snap.PluginEnabled {
						// Enabled plugins."agent-hud@..." invokes bare `agent-hud mcp`.
						addBoundBinary("agent-hud")
					}
				}
			} else if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				appendErr(fmt.Sprintf("read codex config: %v", rErr))
			}
		}

	case "pi":
		piRecordedSource := ""
		piRec, hasPiRec, prErr := s.readPiWireRecordFull()
		if prErr != nil {
			snap.BackupAvailable = true
			appendErr(fmt.Sprintf("read pi wire record: %v", prErr))
		} else if hasPiRec {
			snap.BackupAvailable = true
			if snap.ResolvedSettingsTarget != "" && verifyBackupTargetAttribution(s.piWireRecordPath(), piRec.SettingsPath, snap.ResolvedSettingsTarget) == nil {
				piRecordedSource = piRec.Source
				snap.PiRestoreAction = piRec.Action
				if piRec.Action == "replaced_source" {
					for _, orig := range piRec.OriginalEntries {
						snap.PendingRestoreDigests = append(snap.PendingRestoreDigests, piEntryDigest(orig.Raw))
					}
				}
			}
		}
		if snap.ResolvedSettingsTarget != "" {
			raw, rErr := readConfigFileBounded(snap.ResolvedSettingsTarget, true)
			if rErr == nil && len(strings.TrimSpace(string(raw))) > 0 {
				doc, pErr := parseSettingsObject(raw)
				if pErr != nil {
					snap.PrimarySlotOwnership = string(OwnershipUnknown)
					appendErr(fmt.Sprintf("parse pi settings: %v", pErr))
				} else {
					pkgs, pkErr := parsePackagesArray(doc["packages"])
					if pkErr != nil {
						appendErr(fmt.Sprintf("parse pi packages: %v", pkErr))
					} else {
						settingsDir := filepath.Dir(sp)
						home := paths.HomeDir(s.env)
						managedDir := ""
						if dd := paths.DataDir(s.env); dd != "" {
							managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
						}
						for _, entry := range pkgs {
							snap.ObservedPackageDigests = append(snap.ObservedPackageDigests, piEntryDigest(entry))
							matched, _, src, mErr := matchAgentHUDPiEntry(entry, settingsDir, home, piRecordedSource, managedDir)
							if mErr != nil {
								appendErr(fmt.Sprintf("inspect pi package %q: %v", src, mErr))
								continue
							}
							if !matched {
								continue
							}
							snap.PrimarySlotOwnership = string(OwnershipOwned)
							if snap.PrimarySlotCommand == "" {
								snap.PrimarySlotCommand = src
							}
							snap.ActiveArtifacts = appendUnique(snap.ActiveArtifacts, sp)
							// Any active agent-hud Pi package entry (including custom local/git) implicitly
							// depends on the managed/stable agent-hud binary.
							snap.ReferencesManagedBinary = true
							if managedDir != "" && !isRemotePiSource(src) {
								resolvedLocal := filepath.Clean(resolveLocalPiPath(src, settingsDir, home))
								resolvedManaged := managedDir
								if cl, err := paths.ResolveCanonicalTarget(resolvedLocal); err == nil {
									resolvedLocal = cl
								}
								if cm, err := paths.ResolveCanonicalTarget(resolvedManaged); err == nil {
									resolvedManaged = cm
								}
								if sameCanonicalPath(resolvedLocal, resolvedManaged) {
									snap.ReferencesManagedPiPackage = true
								}
							}
						}
					}
				}
			} else if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				appendErr(fmt.Sprintf("read pi settings: %v", rErr))
			}
		}
	}

	return snap, nil
}

func (s *JSONSettingsStore) classifyBinaryReference(cmdToken string) (refManaged, refCurrent bool) {
	tok := expandTildePath(strings.TrimSpace(cmdToken), paths.HomeDir(s.env))
	if tok == "" {
		return false, false
	}
	stable := paths.StableBinaryPath(s.env)
	stableCanon, stableErr := paths.ResolveCanonicalTarget(stable)

	curExe, curErr := os.Executable()
	var curCanon string
	if curErr == nil && !isGoTestBinary(curExe) {
		curCanon, _ = paths.ResolveCanonicalTarget(curExe)
	}

	if !strings.ContainsAny(tok, `/\`) {
		resolvedInPath, found := s.lookupBinaryInPath(tok)
		if !found {
			// Bare command missing from PATH or ambiguous: fail closed for managed binary protection.
			return true, false
		}
		resCanon, rErr := paths.ResolveCanonicalTarget(resolvedInPath)
		if rErr != nil || stableErr != nil {
			return true, false
		}
		refManaged = sameCanonicalPath(resCanon, stableCanon)
		if curCanon != "" && sameCanonicalPath(resCanon, curCanon) {
			refCurrent = true
		}
		return refManaged, refCurrent
	}

	tokCanon, tErr := paths.ResolveCanonicalTarget(tok)
	if tErr != nil || stableErr != nil {
		refManaged = sameCanonicalPath(tok, stable)
	} else {
		refManaged = sameCanonicalPath(tokCanon, stableCanon)
	}
	if curCanon != "" && tErr == nil && sameCanonicalPath(tokCanon, curCanon) {
		refCurrent = true
	}
	return refManaged, refCurrent
}

func (s *JSONSettingsStore) lookupBinaryInPath(name string) (string, bool) {
	pathEnv := s.envVal("PATH")
	if pathEnv == "" && runtime.GOOS == "windows" {
		pathEnv = s.envVal("Path")
	}
	if strings.TrimSpace(pathEnv) == "" || strings.TrimSpace(name) == "" {
		return "", false
	}
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{"", ".exe", ".cmd", ".bat"}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, ext := range exts {
			cand := filepath.Join(dir, name+ext)
			fi, err := os.Stat(cand)
			if err != nil || fi.IsDir() {
				continue
			}
			if runtime.GOOS == "windows" || fi.Mode().Perm()&0o111 != 0 {
				return cand, true
			}
		}
	}
	return "", false
}

func collectOwnedClaudeHookBinaries(doc map[string]json.RawMessage) []string {
	raw, ok := doc["hooks"]
	if !ok || len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return nil
	}
	var hooksMap map[string][]hookMatcherGroup
	if json.Unmarshal(raw, &hooksMap) != nil {
		return nil
	}
	var out []string
	for _, groups := range hooksMap {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if IsOwnedHookCommand("claude", "", h.Command) {
					if toks := splitCommandTokens(h.Command); len(toks) > 0 {
						out = append(out, toks[0])
					}
				}
			}
		}
	}
	return out
}

func collectOwnedAgyHookBinaries(raw json.RawMessage) []string {
	var evMap map[string][]json.RawMessage
	if json.Unmarshal(raw, &evMap) != nil {
		return nil
	}
	var out []string
	for _, items := range evMap {
		for _, item := range items {
			var g struct {
				Hooks []hookHandlerEntry `json:"hooks"`
			}
			if json.Unmarshal(item, &g) == nil && len(g.Hooks) > 0 {
				for _, h := range g.Hooks {
					if IsOwnedHookCommand("agy", "", h.Command) {
						if toks := splitCommandTokens(h.Command); len(toks) > 0 {
							out = append(out, toks[0])
						}
					}
				}
				continue
			}
			var h hookHandlerEntry
			if json.Unmarshal(item, &h) == nil && IsOwnedHookCommand("agy", "", h.Command) {
				if toks := splitCommandTokens(h.Command); len(toks) > 0 {
					out = append(out, toks[0])
				}
			}
		}
	}
	return out
}

func appendUnique(dst []string, val string) []string {
	if val == "" {
		return dst
	}
	for _, x := range dst {
		if x == val {
			return dst
		}
	}
	return append(dst, val)
}

// InspectWireState returns the read-only persisted wire-state summary for the given host.
func (s *JSONSettingsStore) InspectWireState(host string) (port.WireStateInfo, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h != "claude" && h != "agy" && h != "codex" && h != "pi" {
		return port.WireStateInfo{}, fmt.Errorf("unsupported host %q", host)
	}
	rec, hasRec, err := s.readWireStateReadOnly(h)
	if err != nil {
		return port.WireStateInfo{}, err
	}
	if !hasRec {
		return port.WireStateInfo{Present: false}, nil
	}
	info := port.WireStateInfo{
		Present:         true,
		HooksInstalled:  rec.HooksInstalled,
		SkillManaged:    rec.SkillManaged,
		SkillOptOut:     rec.SkillOptOut,
		BinaryPath:      rec.BinaryPath,
		SettingsPath:    rec.SettingsPath,
		StatusLineCmd:   rec.StatusLineCmd,
		HooksPath:       rec.HooksPath,
		PiPackageSource: rec.PiPackageSource,
		SkillPath:       rec.SkillPath,
		SkillSHA256:     rec.SkillSHA256,
		SkillLastStatus: rec.SkillLastStatus,
		SkillLastError:  rec.SkillLastError,
		WiredAtUnix:     rec.WiredAtUnix,
	}
	if st, iErr := s.Inspect(h); iErr == nil {
		info.Drift = st.WireStateDrift
	}
	return info, nil
}

func newHostUninstallResult(host string) port.HostUninstallResult {
	return port.HostUninstallResult{
		Host:                  host,
		Status:                "skipped",
		PreservedForeignSlots: []string{},
		RemovedArtifacts:      []string{},
		RemainingBackups:      []string{},
		AffectedPaths:         []string{},
	}
}

// UnwireForUninstall safely unwires a host using the caller-held exclusive data lease and frozen targets.
// It never re-acquires lifecycle-data.flock (LOCK_SH), eliminating self-conflict with the caller's LOCK_EX.
func (s *JSONSettingsStore) UnwireForUninstall(host string, opts port.HostUninstallOptions) (port.HostUninstallResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	res := newHostUninstallResult(h)
	if err := s.validateDataLease(opts.DataLease); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	if h != "claude" && h != "agy" && h != "codex" && h != "pi" {
		err := fmt.Errorf("unsupported host %q", host)
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	if err := s.checkHostCanonicalCollisions(h); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}

	switch h {
	case "pi":
		return s.unwirePiForUninstall(opts)
	case "codex":
		return s.unwireCodexForUninstall(opts)
	default:
		return s.unwireClaudeAgyForUninstall(h, opts)
	}
}

// FinalizeHostUninstall removes deferred host backup artifacts (e.g. pi-wire.json) once the uninstall journal completes.
// Runs under caller-held L1a DataExclusiveLease without acquiring host asset locks, verifying target attribution first.
func (s *JSONSettingsStore) FinalizeHostUninstall(host string, lease port.DataExclusiveLease) error {
	if err := s.validateDataLease(lease); err != nil {
		return err
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if h != "pi" {
		return nil
	}
	p := s.piWireRecordPath()
	if strings.TrimSpace(p) == "" {
		return nil
	}
	raw, rErr := readBackupFileBounded(p)
	if rErr != nil {
		if errors.Is(rErr, os.ErrNotExist) {
			return nil
		}
		return rErr
	}
	var piRec piWireRecord
	if uErr := json.Unmarshal(raw, &piRec); uErr != nil {
		return fmt.Errorf("corrupt backup %s (%w); preserving untouched — resolve manually", p, uErr)
	}
	sp, spErr := s.piSettingsPath()
	if spErr != nil {
		return fmt.Errorf("resolve pi settings path for backup attribution: %w", spErr)
	}
	realTarget, rtErr := paths.ResolveCanonicalTarget(sp)
	if rtErr != nil {
		return fmt.Errorf("resolve canonical pi settings target for backup attribution: %w", rtErr)
	}
	if attrErr := verifyBackupTargetAttribution(p, piRec.SettingsPath, realTarget); attrErr != nil {
		return attrErr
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

// acquireFileLockIfParentExists acquires lockPath only when its parent directory already exists,
// preventing uninstall from creating empty directories for uninstalled hosts while failing closed
// on non-ENOENT stat errors (such as EACCES or ENOTDIR).
func acquireFileLockIfParentExists(lockPath string, staleAge, waitBudget time.Duration) (func(), bool, error) {
	if _, err := os.Lstat(filepath.Dir(lockPath)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return func() {}, false, nil
		}
		return nil, false, err
	}
	unlock, err := paths.AcquireFileLock(lockPath, staleAge, waitBudget)
	if err != nil {
		return nil, false, err
	}
	return unlock, true, nil
}

func acquireUnwireLock(lockPath string, skipMissingParent bool) (func(), bool, error) {
	if skipMissingParent {
		return acquireFileLockIfParentExists(lockPath, lockStaleAge, 200*time.Millisecond)
	}
	unlock, err := paths.AcquireFileLock(lockPath, lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return nil, false, err
	}
	return unlock, true, nil
}

func (s *JSONSettingsStore) unwireClaudeAgyForUninstall(h string, opts port.HostUninstallOptions) (port.HostUninstallResult, error) {
	res := newHostUninstallResult(h)
	sp, err := s.settingsPath(h)
	if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	res.SettingsPath = sp

	var hp string
	if h == "agy" {
		hp, err = s.AgyHooksPath()
		if err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res, err
		}
	}
	_, _, _, skillFile, _, _ := s.skillPathComponents(h)
	if err := s.verifyFrozenTargets(h, opts.FrozenTargets, sp, hp, skillFile); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}

	realTarget, perm, err := resolveCanonicalTargetAndPerm(sp)
	if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	unlock, settingsLocked, err := acquireFileLockIfParentExists(realTarget+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		err = fmt.Errorf("lock %s: %w", realTarget, err)
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	defer unlock()

	var realHooks string
	var hooksPerm os.FileMode
	hooksLocked := true
	if h == "agy" {
		realHooks, hooksPerm, err = resolveCanonicalTargetAndPerm(hp)
		if err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res, err
		}
		unlockHooks, lLocked, lErr := acquireFileLockIfParentExists(realHooks+".lock", lockStaleAge, 200*time.Millisecond)
		if lErr != nil {
			lErr = fmt.Errorf("lock %s: %w", realHooks, lErr)
			res.Status = "failed"
			res.Message = lErr.Error()
			return res, lErr
		}
		hooksLocked = lLocked
		defer unlockHooks()
	}

	_, err = s.execUnwireClaudeAgy(h, sp, realTarget, perm, hp, realHooks, hooksPerm, true, settingsLocked, hooksLocked, &res)
	if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res, err
	}
	return res, nil
}
