package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

type piWireRecord struct {
	Source  string `json:"source"`
	WiredAt string `json:"wiredAt"`
}

func (s *JSONSettingsStore) piSettingsPath() (string, error) {
	if dir := strings.TrimSpace(s.envVal("PI_CODING_AGENT_DIR")); dir != "" {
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

func (s *JSONSettingsStore) readPiWireRecord() string {
	raw, err := os.ReadFile(s.piWireRecordPath())
	if err != nil {
		return ""
	}
	var rec piWireRecord
	if json.Unmarshal(raw, &rec) != nil {
		return ""
	}
	return strings.TrimSpace(rec.Source)
}

func (s *JSONSettingsStore) writePiWireRecord(source string) error {
	encoded, err := json.MarshalIndent(piWireRecord{
		Source:  source,
		WiredAt: time.Now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeAtomicWithPerm(s.piWireRecordPath(), encoded, 0o600)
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
	if recorded != "" {
		st.BackupExists = true
	}

	raw, err := os.ReadFile(sp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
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
	settingsDir := filepath.Dir(sp)
	home := paths.HomeDir(s.env)
	managedDir := ""
	if dd := paths.DataDir(s.env); dd != "" {
		managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
	}

	var validSrc string
	var legacyNpmSrc string
	for _, entry := range pkgs {
		matched, _, src := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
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
				return st, nil
			}
		}
		st.Wired = true
		if legacyNpmSrc != "" {
			st.StatusMessage = "legacy npm:agent-hud entry present alongside valid source; run `agent-hud doctor --fix --host pi` to clean up"
		}
		return st, nil
	}

	if legacyNpmSrc != "" {
		st.Wired = false
		st.Command = legacyNpmSrc
		st.Ownership = "owned"
		st.StatusMessage = "legacy invalid npm:agent-hud entry detected; run `agent-hud doctor --fix --host pi` to migrate offline"
	}
	return st, nil
}

func resolveLocalPiPath(source, settingsDir, home string) string {
	p := expandTildePath(source, home)
	if !filepath.IsAbs(p) && settingsDir != "" {
		p = filepath.Join(settingsDir, p)
	}
	return filepath.Clean(p)
}

func (s *JSONSettingsStore) wirePi(binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	sp, err := s.piSettingsPath()
	if err != nil {
		return port.WireResult{}, err
	}

	realTarget, perm, err := resolveTargetAndPerm(sp)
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

	recorded := s.readPiWireRecord()
	settingsDir := filepath.Dir(sp)
	home := paths.HomeDir(s.env)
	managedDir := ""
	if dd := paths.DataDir(s.env); dd != "" {
		managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
	}

	// Preserve an existing valid remote git/URL or valid local non-managed agent-hud source
	// when no explicit --package-dir / AGENT_HUD_PACKAGE_DIR override was supplied.
	explicitOverride := strings.TrimSpace(opts.PackageDir) != "" || strings.TrimSpace(s.envVal("AGENT_HUD_PACKAGE_DIR")) != ""
	existingPreferred := ""
	if !explicitOverride {
		for _, entry := range pkgs {
			matched, _, src := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
			if !matched || isLegacyNpmAgentHUD(src) {
				continue
			}
			if isValidRemoteAgentHUDPiSource(src) {
				existingPreferred = src
				break
			}
			resolved := resolveLocalPiPath(src, settingsDir, home)
			if managedDir != "" && filepath.Clean(resolved) == managedDir {
				continue
			}
			if isAgentHUDPackageDir(resolved) {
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

	updated := make([]json.RawMessage, 0, len(pkgs)+1)
	inserted := false
	for _, entry := range pkgs {
		matched, isObj, src := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir)
		if !matched {
			updated = append(updated, entry)
			continue
		}
		if existingPreferred != "" {
			if src == existingPreferred && !inserted {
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

	prevRecBytes, prevRecErr := os.ReadFile(s.piWireRecordPath())
	hadPrevRec := prevRecErr == nil

	if err := writeAtomicWithPerm(realTarget, outBytes, perm); err != nil {
		return port.WireResult{}, err
	}
	if recErr := s.writePiWireRecord(targetSource); recErr != nil {
		rollbackFileBytes(realTarget, hadOrigSettings, origSettingsBytes, perm)
		return port.WireResult{}, fmt.Errorf("write pi wire record: %w", recErr)
	}
	if wsErr := s.writeWireState(WireStateRecord{
		Host:            "pi",
		BinaryPath:      binaryPath,
		SettingsPath:    sp,
		PiPackageSource: targetSource,
		ContentSHA256:   sha256HexBytes(outBytes),
	}); wsErr != nil {
		rollbackFileBytes(realTarget, hadOrigSettings, origSettingsBytes, perm)
		rollbackFileBytes(s.piWireRecordPath(), hadPrevRec, prevRecBytes, 0o600)
		return port.WireResult{}, fmt.Errorf("write wire-state for pi: %w", wsErr)
	}

	return port.WireResult{
		Host:         "pi",
		SettingsPath: sp,
		Command:      targetSource,
	}, nil
}

func (s *JSONSettingsStore) unwirePi() (port.UnwireResult, error) {
	sp, err := s.piSettingsPath()
	if err != nil {
		return port.UnwireResult{}, err
	}

	realTarget, perm, err := resolveTargetAndPerm(sp)
	if err != nil {
		return port.UnwireResult{}, err
	}
	unlock, err := paths.AcquireFileLock(realTarget+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("lock %s: %w", realTarget, err)
	}
	defer unlock()

	raw, err := os.ReadFile(realTarget)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(s.piWireRecordPath())
			return port.UnwireResult{Host: "pi", SettingsPath: sp}, nil
		}
		return port.UnwireResult{}, err
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}

	pkgs, err := parsePackagesArray(doc["packages"])
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("parse packages in %s: %w", sp, err)
	}

	recorded := s.readPiWireRecord()
	settingsDir := filepath.Dir(sp)
	home := paths.HomeDir(s.env)
	managedDir := ""
	if dd := paths.DataDir(s.env); dd != "" {
		managedDir = filepath.Clean(filepath.Join(dd, piPackageDirName))
	}
	kept := make([]json.RawMessage, 0, len(pkgs))
	for _, entry := range pkgs {
		if matched, _, _ := matchAgentHUDPiEntry(entry, settingsDir, home, recorded, managedDir); matched {
			continue
		}
		kept = append(kept, entry)
	}

	if _, hadPackages := doc["packages"]; hadPackages {
		encodedPkgs, mErr := json.Marshal(kept)
		if mErr != nil {
			return port.UnwireResult{}, mErr
		}
		doc["packages"] = encodedPkgs
		outBytes, mErr := json.MarshalIndent(doc, "", "  ")
		if mErr != nil {
			return port.UnwireResult{}, mErr
		}
		outBytes = append(outBytes, '\n')
		if wErr := writeAtomicWithPerm(realTarget, outBytes, perm); wErr != nil {
			return port.UnwireResult{}, wErr
		}
	}
	_ = os.Remove(s.piWireRecordPath())
	s.removeWireState("pi")

	return port.UnwireResult{
		Host:         "pi",
		SettingsPath: sp,
	}, nil
}

func (s *JSONSettingsStore) resolvePiPackageSource(binaryPath string, opts port.WireOptions) (string, error) {
	cwd := strings.TrimSpace(opts.CWD)
	if cwd == "" {
		cwd = strings.TrimSpace(s.envVal("PWD"))
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}

	raw := strings.TrimSpace(opts.PackageDir)
	if raw == "" {
		raw = strings.TrimSpace(s.envVal("AGENT_HUD_PACKAGE_DIR"))
	}
	if raw != "" {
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
	bin := strings.TrimSpace(binPath)
	if bin == "" {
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
		return raw, nil
	}
	p := expandTildePath(raw, home)
	if !filepath.IsAbs(p) {
		if cwd != "" {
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
		source = strings.TrimSpace(str)
		return isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir), false, source
	}
	var obj struct {
		Source string `json:"source"`
	}
	if json.Unmarshal(entry, &obj) == nil && strings.TrimSpace(obj.Source) != "" {
		source = strings.TrimSpace(obj.Source)
		return isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir), true, source
	}
	return false, false, ""
}

func isAgentHUDPiSource(source, settingsDir, home, recordedSource, managedDir string) bool {
	if source == "" {
		return false
	}
	// Tier 3: exact match against recorded last wired source (works even if directory was deleted).
	if recordedSource != "" && source == recordedSource {
		return true
	}

	low := strings.ToLower(source)
	// Tier 1: legacy npm / remote git or URL agent-hud package source.
	if low == "npm:agent-hud" || strings.HasPrefix(low, "npm:agent-hud@") {
		return true
	}
	if isRemotePiSource(low) {
		noRef := low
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

	// Local path: expand "~/" before resolving relative to settingsDir.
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
	if recordedSource != "" && !isRemotePiSource(strings.ToLower(recordedSource)) && !isLegacyNpmAgentHUD(recordedSource) {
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
