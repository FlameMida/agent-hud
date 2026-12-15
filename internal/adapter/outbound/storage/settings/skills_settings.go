package settings

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const embeddedSkillRelPath = "skills/agent-hud/SKILL.md"

func (s *JSONSettingsStore) skillPathComponents(host string) (chain []string, skillsRoot, skillDir, skillFile string, supported bool, err error) {
	h := strings.ToLower(strings.TrimSpace(host))
	home := paths.HomeDir(s.env)
	switch h {
	case "pi":
		return nil, "", "", "", false, nil
	case "claude":
		base := s.envVal("CLAUDE_CONFIG_DIR")
		if strings.TrimSpace(base) == "" {
			if home == "" {
				return nil, "", "", "", false, fmt.Errorf("cannot resolve HOME/USERPROFILE for claude skills directory")
			}
			base = filepath.Join(home, ".claude")
		} else {
			base = expandTildePath(base, home)
		}
		skillsRoot = filepath.Join(base, "skills")
		skillDir = filepath.Join(skillsRoot, "agent-hud")
		skillFile = filepath.Join(skillDir, "SKILL.md")
		return []string{base, skillsRoot, skillDir, skillFile}, skillsRoot, skillDir, skillFile, true, nil
	case "agy":
		if dir := s.envVal("ANTIGRAVITY_SKILLS_DIR"); strings.TrimSpace(dir) != "" {
			skillsRoot = expandTildePath(dir, home)
			skillDir = filepath.Join(skillsRoot, "agent-hud")
			skillFile = filepath.Join(skillDir, "SKILL.md")
			return []string{skillsRoot, skillDir, skillFile}, skillsRoot, skillDir, skillFile, true, nil
		}
		if dir := s.envVal("AGY_SKILLS_DIR"); strings.TrimSpace(dir) != "" {
			skillsRoot = expandTildePath(dir, home)
			skillDir = filepath.Join(skillsRoot, "agent-hud")
			skillFile = filepath.Join(skillDir, "SKILL.md")
			return []string{skillsRoot, skillDir, skillFile}, skillsRoot, skillDir, skillFile, true, nil
		}
		if home == "" {
			return nil, "", "", "", false, fmt.Errorf("cannot resolve HOME/USERPROFILE for agy skills directory")
		}
		geminiDir := filepath.Join(home, ".gemini")
		cfgDir := filepath.Join(geminiDir, "config")
		skillsRoot = filepath.Join(cfgDir, "skills")
		skillDir = filepath.Join(skillsRoot, "agent-hud")
		skillFile = filepath.Join(skillDir, "SKILL.md")
		return []string{geminiDir, cfgDir, skillsRoot, skillDir, skillFile}, skillsRoot, skillDir, skillFile, true, nil
	case "codex":
		base := s.envVal("CODEX_HOME")
		if strings.TrimSpace(base) == "" {
			if home == "" {
				return nil, "", "", "", false, fmt.Errorf("cannot resolve HOME/USERPROFILE for codex skills directory")
			}
			base = filepath.Join(home, ".codex")
		} else {
			base = expandTildePath(base, home)
		}
		skillsRoot = filepath.Join(base, "skills")
		skillDir = filepath.Join(skillsRoot, "agent-hud")
		skillFile = filepath.Join(skillDir, "SKILL.md")
		return []string{base, skillsRoot, skillDir, skillFile}, skillsRoot, skillDir, skillFile, true, nil
	default:
		return nil, "", "", "", false, fmt.Errorf("unsupported host %q", host)
	}
}

func (s *JSONSettingsStore) embeddedSkillBytes() ([]byte, string, error) {
	if s.piPackageFS != nil {
		if data, err := fs.ReadFile(s.piPackageFS, embeddedSkillRelPath); err == nil {
			return data, sha256HexBytes(data), nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, "", err
		}
	}
	data, err := agenthud.PiPackageFS.ReadFile(embeddedSkillRelPath)
	if err != nil {
		return nil, "", fmt.Errorf("read embedded %s: %w", embeddedSkillRelPath, err)
	}
	return data, sha256HexBytes(data), nil
}

// skillChainHasUnsafeEntry inspects only host-local path components (not OS system prefixes
// like /var -> /private/var on macOS) and reports true if any existing parent is a symlink or
// non-directory, or the leaf SKILL.md is a symlink or non-regular file.
func skillChainHasUnsafeEntry(chain []string, skillFile string) (bool, error) {
	for _, p := range chain {
		fi, err := os.Lstat(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			return false, err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return true, nil
		}
		if p == skillFile {
			if !fi.Mode().IsRegular() {
				return true, nil
			}
		} else if !fi.IsDir() {
			return true, nil
		}
	}
	return false, nil
}

func (s *JSONSettingsStore) classifySkillReadOnly(host string, rec WireStateRecord, hasRec bool) (skillPath, status, skillErr string) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return "", "bundled_pi", ""
	}
	chain, _, _, skillFile, supported, err := s.skillPathComponents(h)
	if err != nil {
		return "", "error", err.Error()
	}
	if !supported {
		return "", "", ""
	}
	if hasRec && rec.SkillOptOut {
		return skillFile, "skipped_opt_out", ""
	}
	unsafe, uErr := skillChainHasUnsafeEntry(chain, skillFile)
	if uErr != nil {
		return skillFile, "error", uErr.Error()
	}
	if unsafe {
		return skillFile, "foreign_preserved", ""
	}
	if _, statErr := os.Lstat(skillFile); statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return skillFile, "missing", ""
		}
		return skillFile, "error", statErr.Error()
	}
	raw, rErr := os.ReadFile(skillFile)
	if rErr != nil {
		return skillFile, "error", rErr.Error()
	}
	resolved, cErr := paths.ResolveCanonicalTarget(skillFile)
	if cErr != nil {
		return skillFile, "error", cErr.Error()
	}
	liveSHA := sha256HexBytes(raw)
	if !hasRec || !rec.SkillManaged || !sameCanonicalPath(rec.SkillPath, resolved) || rec.SkillSHA256 != liveSHA {
		return skillFile, "foreign_preserved", ""
	}
	_, embSHA, eErr := s.embeddedSkillBytes()
	if eErr != nil {
		return skillFile, "error", eErr.Error()
	}
	if liveSHA == embSHA {
		return skillFile, "installed_managed", ""
	}
	return skillFile, "outdated_managed", ""
}

// syncManagedSkillLocked executes conservative 3-state skill synchronization after the caller
// already holds the data lock and host settings/hooks locks. Lock order:
// settings -> (agy hooks) -> <skillsRoot>/agent-hud.lock -> <DataDir>/wire-state/<host>.lock.
func (s *JSONSettingsStore) syncManagedSkillLocked(host string, skipSkill, respectOptOut bool) port.SkillSyncResult {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return port.SkillSyncResult{Host: h, Status: "bundled_pi"}
	}
	chain, skillsRoot, skillDir, skillFile, supported, err := s.skillPathComponents(h)
	if err != nil {
		return port.SkillSyncResult{Host: h, Status: "error", Error: err.Error()}
	}
	if !supported {
		return port.SkillSyncResult{Host: h}
	}

	recordSkillStatus := func(mutate func(*WireStateRecord)) error {
		return s.mergeWireState(h, mutate)
	}

	if skipSkill {
		if wsErr := recordSkillStatus(func(rec *WireStateRecord) {
			rec.SkillOptOut = true
			rec.SkillLastStatus = "skipped_opt_out"
			rec.SkillLastError = ""
		}); wsErr != nil {
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: fmt.Sprintf("persist wire-state opt-out: %v", wsErr)}
		}
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "skipped_opt_out"}
	}

	if respectOptOut {
		if rec, hasRec, rErr := s.readWireStateReadOnly(h); rErr == nil && hasRec && rec.SkillOptOut {
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "skipped_opt_out"}
		}
	}

	unsafe, uErr := skillChainHasUnsafeEntry(chain, skillFile)
	if uErr != nil {
		errMsg := uErr.Error()
		if wsErr := recordSkillStatus(func(rec *WireStateRecord) {
			rec.SkillOptOut = false
			rec.SkillLastStatus = "error"
			rec.SkillLastError = uErr.Error()
		}); wsErr != nil {
			errMsg = fmt.Sprintf("%s (wire-state: %v)", errMsg, wsErr)
		}
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: errMsg}
	}
	if unsafe {
		if wsErr := recordSkillStatus(func(rec *WireStateRecord) {
			rec.SkillOptOut = false
			rec.SkillLastStatus = "foreign_preserved"
			rec.SkillLastError = ""
		}); wsErr != nil {
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: fmt.Sprintf("persist wire-state foreign skill: %v", wsErr)}
		}
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "foreign_preserved"}
	}

	if mkErr := os.MkdirAll(skillsRoot, 0o700); mkErr != nil {
		errMsg := mkErr.Error()
		if wsErr := recordSkillStatus(func(rec *WireStateRecord) {
			rec.SkillOptOut = false
			rec.SkillLastStatus = "error"
			rec.SkillLastError = mkErr.Error()
		}); wsErr != nil {
			errMsg = fmt.Sprintf("%s (wire-state: %v)", errMsg, wsErr)
		}
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: errMsg}
	}

	// Re-verify parent chain after MkdirAll and acquire skill directory lock.
	unsafe, uErr = skillChainHasUnsafeEntry(chain, skillFile)
	if uErr != nil || unsafe {
		if uErr != nil {
			errMsg := uErr.Error()
			if wsErr := recordSkillStatus(func(rec *WireStateRecord) {
				rec.SkillOptOut = false
				rec.SkillLastStatus = "error"
				rec.SkillLastError = uErr.Error()
			}); wsErr != nil {
				errMsg = fmt.Sprintf("%s (wire-state: %v)", errMsg, wsErr)
			}
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: errMsg}
		}
		if wsErr := recordSkillStatus(func(rec *WireStateRecord) {
			rec.SkillOptOut = false
			rec.SkillLastStatus = "foreign_preserved"
			rec.SkillLastError = ""
		}); wsErr != nil {
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: fmt.Sprintf("persist wire-state foreign skill: %v", wsErr)}
		}
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "foreign_preserved"}
	}

	canonSkillsRoot, cErr := paths.ResolveCanonicalTarget(skillsRoot)
	if cErr != nil {
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: cErr.Error()}
	}
	unlockSkill, lErr := paths.AcquireFileLock(filepath.Join(canonSkillsRoot, "agent-hud.lock"), lockStaleAge, 200*time.Millisecond)
	if lErr != nil {
		errMsg := lErr.Error()
		if wsErr := recordSkillStatus(func(rec *WireStateRecord) {
			rec.SkillOptOut = false
			rec.SkillLastStatus = "error"
			rec.SkillLastError = lErr.Error()
		}); wsErr != nil {
			errMsg = fmt.Sprintf("%s (wire-state: %v)", errMsg, wsErr)
		}
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: errMsg}
	}
	defer unlockSkill()

	unlockWS, wsLockErr := s.acquireWireStateLock(h)
	if wsLockErr != nil {
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: wsLockErr.Error()}
	}
	defer unlockWS()

	rec, hasRec, rErr := s.readWireStateReadOnly(h)
	if rErr != nil {
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: rErr.Error()}
	}
	rec.Host = h
	if respectOptOut && hasRec && rec.SkillOptOut {
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "skipped_opt_out"}
	}

	unsafe, uErr = skillChainHasUnsafeEntry(chain, skillFile)
	if uErr != nil {
		return s.persistSkillError(&rec, h, skillFile, uErr)
	}
	if unsafe {
		return s.persistSkillForeign(&rec, h, skillFile)
	}

	embBytes, embSHA, eErr := s.embeddedSkillBytes()
	if eErr != nil {
		return s.persistSkillError(&rec, h, skillFile, eErr)
	}

	_, statErr := os.Lstat(skillFile)
	if statErr == nil {
		raw, rfErr := os.ReadFile(skillFile)
		if rfErr != nil {
			return s.persistSkillError(&rec, h, skillFile, rfErr)
		}
		resolvedSkill, rcErr := paths.ResolveCanonicalTarget(skillFile)
		if rcErr != nil {
			return s.persistSkillError(&rec, h, skillFile, rcErr)
		}
		liveSHA := sha256HexBytes(raw)
		if !hasRec || !rec.SkillManaged || !sameCanonicalPath(rec.SkillPath, resolvedSkill) || rec.SkillSHA256 != liveSHA {
			rec.SkillOptOut = false
			rec.SkillLastStatus = "foreign_preserved"
			rec.SkillLastError = ""
			if wsErr := s.writeWireStateUnlocked(rec); wsErr != nil {
				return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: fmt.Sprintf("persist wire-state foreign skill: %v", wsErr)}
			}
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "foreign_preserved"}
		}
		if liveSHA == embSHA {
			if rec.SkillOptOut || rec.SkillLastStatus != "installed_managed" || rec.SkillLastError != "" {
				rec.SkillOptOut = false
				rec.SkillLastStatus = "installed_managed"
				rec.SkillLastError = ""
				if wsErr := s.writeWireStateUnlocked(rec); wsErr != nil {
					return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: fmt.Sprintf("persist wire-state skill status: %v", wsErr)}
				}
			}
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "installed_managed"}
		}

		// Upgrade existing managed SKILL.md via identity-pinned os.Root.
		canonSkillDir := filepath.Dir(resolvedSkill)
		if wErr := s.writeAtomicPinnedWithLabel(skillFile, canonSkillDir, "SKILL.md", embBytes, 0o600); wErr != nil {
			// Preserve prior skillManaged=true and old skillSha256 on upgrade write error.
			rec.SkillOptOut = false
			rec.SkillLastStatus = "error"
			rec.SkillLastError = wErr.Error()
			errMsg := wErr.Error()
			if wsErr := s.writeWireStateUnlocked(rec); wsErr != nil {
				errMsg = fmt.Sprintf("%s (wire-state: %v)", errMsg, wsErr)
			}
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: errMsg}
		}
		rec.SkillManaged = true
		rec.SkillPath = resolvedSkill
		rec.SkillSHA256 = embSHA
		rec.SkillOptOut = false
		rec.SkillLastStatus = "installed_managed"
		rec.SkillLastError = ""
		if wsErr := s.writeWireStateUnlocked(rec); wsErr != nil {
			// Roll back SKILL.md to previous exact bytes so file and wire-state stay in sync.
			_ = paths.WriteFilePinned(canonSkillDir, "SKILL.md", raw, 0o600)
			return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: fmt.Sprintf("commit wire-state after skill upgrade: %v", wsErr)}
		}
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "installed_managed", Updated: true}
	}
	if !errors.Is(statErr, os.ErrNotExist) {
		return s.persistSkillError(&rec, h, skillFile, statErr)
	}

	// Fresh installation: create agent-hud subdir through pinned skillsRoot.
	root, openErr := paths.OpenPinnedRoot(canonSkillsRoot)
	if openErr != nil {
		rec.SkillManaged = false
		return s.persistSkillError(&rec, h, skillFile, openErr)
	}
	mkErr := root.Mkdir("agent-hud", 0o700)
	_ = root.Close()
	if mkErr != nil && !errors.Is(mkErr, os.ErrExist) {
		rec.SkillManaged = false
		return s.persistSkillError(&rec, h, skillFile, mkErr)
	}

	unsafe, uErr = skillChainHasUnsafeEntry(chain, skillFile)
	if uErr != nil || unsafe {
		if uErr != nil {
			return s.persistSkillError(&rec, h, skillFile, uErr)
		}
		return s.persistSkillForeign(&rec, h, skillFile)
	}

	canonSkillDir, dErr := paths.ResolveCanonicalTarget(skillDir)
	if dErr != nil {
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: dErr.Error()}
	}
	if wErr := s.writeAtomicPinnedWithLabel(skillFile, canonSkillDir, "SKILL.md", embBytes, 0o600); wErr != nil {
		rec.SkillOptOut = false
		rec.SkillLastStatus = "error"
		rec.SkillLastError = wErr.Error()
		errMsg := wErr.Error()
		if wsErr := s.writeWireStateUnlocked(rec); wsErr != nil {
			errMsg = fmt.Sprintf("%s (wire-state: %v)", errMsg, wsErr)
		}
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: errMsg}
	}
	resolvedSkill := filepath.Join(canonSkillDir, "SKILL.md")
	rec.SkillManaged = true
	rec.SkillPath = resolvedSkill
	rec.SkillSHA256 = embSHA
	rec.SkillOptOut = false
	rec.SkillLastStatus = "installed_managed"
	rec.SkillLastError = ""
	if wsErr := s.writeWireStateUnlocked(rec); wsErr != nil {
		// Roll back newly created SKILL.md and empty agent-hud directory.
		_ = paths.RemoveRegularFilePinned(canonSkillDir, "SKILL.md")
		_ = paths.RemoveFilePinned(canonSkillsRoot, "agent-hud")
		return port.SkillSyncResult{Host: h, Path: skillFile, Status: "error", Error: fmt.Sprintf("commit wire-state after skill install: %v", wsErr)}
	}
	return port.SkillSyncResult{Host: h, Path: skillFile, Status: "installed_managed", Updated: true}
}

func (s *JSONSettingsStore) persistSkillError(rec *WireStateRecord, host, skillFile string, cause error) port.SkillSyncResult {
	rec.SkillOptOut = false
	rec.SkillLastStatus = "error"
	rec.SkillLastError = cause.Error()
	msg := cause.Error()
	if wsErr := s.writeWireStateUnlocked(*rec); wsErr != nil {
		msg = fmt.Sprintf("%s (wire-state: %v)", msg, wsErr)
	}
	return port.SkillSyncResult{Host: host, Path: skillFile, Status: "error", Error: msg}
}

func (s *JSONSettingsStore) persistSkillForeign(rec *WireStateRecord, host, skillFile string) port.SkillSyncResult {
	rec.SkillOptOut = false
	rec.SkillLastStatus = "foreign_preserved"
	rec.SkillLastError = ""
	if wsErr := s.writeWireStateUnlocked(*rec); wsErr != nil {
		return port.SkillSyncResult{Host: host, Path: skillFile, Status: "error", Error: fmt.Sprintf("persist wire-state foreign skill: %v", wsErr)}
	}
	return port.SkillSyncResult{Host: host, Path: skillFile, Status: "foreign_preserved"}
}

// removeManagedSkillLocked removes SKILL.md only when it is a verified, non-symlink regular file
// registered in wire-state with matching canonical path and SHA-256 digest.
func (s *JSONSettingsStore) removeManagedSkillLocked(host string) (removed bool, removedPath string, preservedForeign bool, err error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return false, "", false, nil
	}
	chain, skillsRoot, _, skillFile, supported, pErr := s.skillPathComponents(h)
	if pErr != nil || !supported {
		return false, "", false, pErr
	}
	rec, hasRec, rErr := s.readWireStateReadOnly(h)
	if rErr != nil {
		return false, "", false, rErr
	}
	if !hasRec || !rec.SkillManaged {
		unsafe, _ := skillChainHasUnsafeEntry(chain, skillFile)
		if unsafe {
			return false, "", true, nil
		}
		if _, sErr := os.Lstat(skillFile); sErr == nil {
			return false, "", true, nil
		}
		return false, "", false, nil
	}
	unsafe, uErr := skillChainHasUnsafeEntry(chain, skillFile)
	if uErr != nil {
		return false, "", false, uErr
	}
	if unsafe {
		return false, "", true, nil
	}
	if _, sErr := os.Lstat(skillFile); sErr != nil {
		if errors.Is(sErr, os.ErrNotExist) {
			return false, "", false, nil
		}
		return false, "", false, sErr
	}

	canonSkillsRoot, cErr := paths.ResolveCanonicalTarget(skillsRoot)
	if cErr != nil {
		return false, "", false, cErr
	}
	unlockSkill, lErr := paths.AcquireFileLock(filepath.Join(canonSkillsRoot, "agent-hud.lock"), lockStaleAge, 200*time.Millisecond)
	if lErr != nil {
		return false, "", false, lErr
	}
	defer unlockSkill()

	unsafe, uErr = skillChainHasUnsafeEntry(chain, skillFile)
	if uErr != nil {
		return false, "", false, uErr
	}
	if unsafe {
		return false, "", true, nil
	}
	raw, rfErr := os.ReadFile(skillFile)
	if rfErr != nil {
		if errors.Is(rfErr, os.ErrNotExist) {
			return false, "", false, nil
		}
		return false, "", false, rfErr
	}
	resolvedSkill, rcErr := paths.ResolveCanonicalTarget(skillFile)
	if rcErr != nil {
		return false, "", false, rcErr
	}
	if !sameCanonicalPath(rec.SkillPath, resolvedSkill) || rec.SkillSHA256 != sha256HexBytes(raw) {
		return false, "", true, nil
	}
	if rmErr := paths.RemoveRegularFilePinned(filepath.Dir(resolvedSkill), "SKILL.md"); rmErr != nil {
		return false, "", false, rmErr
	}
	// Remove agent-hud directory only if now empty.
	if entries, rdErr := os.ReadDir(filepath.Dir(resolvedSkill)); rdErr == nil && len(entries) == 0 {
		_ = paths.RemoveFilePinned(canonSkillsRoot, "agent-hud")
	}
	return true, skillFile, false, nil
}

// EnsureManagedSkillOnly synchronizes the single-source embedded SKILL.md for an already-owned host.
func (s *JSONSettingsStore) EnsureManagedSkillOnly(host string) (port.SkillSyncResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return port.SkillSyncResult{Host: h, Status: "bundled_pi"}, nil
	}
	if h != "claude" && h != "agy" && h != "codex" {
		return port.SkillSyncResult{}, fmt.Errorf("unsupported host %q", host)
	}

	unlockData, err := s.acquireDataSharedLock()
	if err != nil {
		return port.SkillSyncResult{}, err
	}
	defer unlockData()

	if err := s.checkHostCanonicalCollisions(h); err != nil {
		return port.SkillSyncResult{}, err
	}

	var sp string
	switch h {
	case "claude", "agy":
		sp, err = s.settingsPath(h)
	case "codex":
		sp, err = s.codexConfigPath()
	}
	if err != nil {
		return port.SkillSyncResult{}, err
	}
	realSettings, err := paths.ResolveCanonicalTarget(sp)
	if err != nil {
		return port.SkillSyncResult{}, err
	}
	unlockSettings, err := paths.AcquireFileLock(realSettings+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return port.SkillSyncResult{}, fmt.Errorf("lock %s: %w", realSettings, err)
	}
	defer unlockSettings()

	if h == "agy" {
		hp, hErr := s.AgyHooksPath()
		if hErr != nil {
			return port.SkillSyncResult{}, hErr
		}
		realHooks, rErr := paths.ResolveCanonicalTarget(hp)
		if rErr != nil {
			return port.SkillSyncResult{}, rErr
		}
		unlockHooks, lErr := paths.AcquireFileLock(realHooks+".lock", lockStaleAge, 200*time.Millisecond)
		if lErr != nil {
			return port.SkillSyncResult{}, fmt.Errorf("lock %s: %w", realHooks, lErr)
		}
		defer unlockHooks()
	}

	raw, rErr := os.ReadFile(realSettings)
	if rErr != nil {
		return port.SkillSyncResult{}, rErr
	}
	switch h {
	case "claude", "agy":
		doc, pErr := parseSettingsObject(raw)
		if pErr != nil {
			return port.SkillSyncResult{}, fmt.Errorf("parse %s: %w", sp, pErr)
		}
		own, _ := ClassifyStatusLineOwnership(h, doc["statusLine"])
		if own != OwnershipOwned {
			return port.SkillSyncResult{}, port.ErrForeignStatusLine
		}
	case "codex":
		parsed, pErr := analyzeCodexTOML(string(raw))
		if pErr != nil {
			return port.SkillSyncResult{}, fmt.Errorf("parse %s: %w", sp, pErr)
		}
		if !parsed.providerOurs && parsed.mcpOwnership != OwnershipOwned && !parsed.hasEnabledPlugin {
			return port.SkillSyncResult{}, port.ErrForeignStatusLine
		}
	}

	res := s.syncManagedSkillLocked(h, false, true)
	if res.Status == "error" {
		return res, errors.New(res.Error)
	}
	return res, nil
}
