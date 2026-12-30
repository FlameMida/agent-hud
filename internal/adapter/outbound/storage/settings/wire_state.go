package settings

import (
	"crypto/sha256"
	"encoding/hex"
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

// WireStateRecord records transactional wiring metadata and written content fingerprints
// under <DataDir>/wire-state/<host>.json (0600) for diagnostics and future multi-step uninstall.
// Historical wire-state records never override real-time disk ownership verification.
type WireStateRecord struct {
	Host            string `json:"host"`
	BinaryPath      string `json:"binaryPath,omitempty"`
	SettingsPath    string `json:"settingsPath,omitempty"`
	StatusLineCmd   string `json:"statusLineCmd,omitempty"`
	HooksPath       string `json:"hooksPath,omitempty"`
	HooksInstalled  bool   `json:"hooksInstalled,omitempty"`
	ContentSHA256   string `json:"contentSha256,omitempty"`
	PiPackageSource string `json:"piPackageSource,omitempty"`
	SkillPath       string `json:"skillPath,omitempty"`
	SkillManaged    bool   `json:"skillManaged,omitempty"`
	SkillSHA256     string `json:"skillSha256,omitempty"`
	SkillOptOut     bool   `json:"skillOptOut,omitempty"`
	SkillLastStatus string `json:"skillLastStatus,omitempty"`
	SkillLastError  string `json:"skillLastError,omitempty"`
	WiredAtUnix     int64  `json:"wiredAtUnix"`
}

func readConfigFileBounded(p string, strict bool) ([]byte, error) {
	return paths.ReadBoundedRegularFile(p, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxConfigFileBytes,
		StrictSnapshot: strict,
		RejectSymlink:  false,
	})
}

func readBackupFileBounded(p string) ([]byte, error) {
	return paths.ReadBoundedRegularFile(p, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxConfigFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
}

func readSkillFileBounded(p string) ([]byte, error) {
	return paths.ReadBoundedRegularFile(p, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
}

func checkMaxWriteBytes(label string, data []byte, maxBytes int64) error {
	if int64(len(data)) > maxBytes {
		return fmt.Errorf("%s exceeds %d byte limit (%d bytes): %w", label, maxBytes, len(data), paths.ErrFileTooLarge)
	}
	return nil
}

func fileExistsNoFollow(p string) (bool, error) {
	if strings.TrimSpace(p) == "" {
		return false, nil
	}
	_, err := os.Lstat(p)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func verifyBackupTargetAttribution(backupPath, recordedTarget, currentCanonTarget string) error {
	if strings.TrimSpace(recordedTarget) == "" {
		return fmt.Errorf("backup %s lacks target attribution (legacy backup); preserving backup untouched — restore or remove %s manually", backupPath, backupPath)
	}
	recCanon, err := paths.ResolveCanonicalTarget(recordedTarget)
	if err != nil {
		return fmt.Errorf("backup %s target path %q cannot be resolved (%v); preserving backup untouched — resolve manually", backupPath, recordedTarget, err)
	}
	if !sameCanonicalPath(recCanon, currentCanonTarget) {
		return fmt.Errorf("backup %s belongs to a different target (%s != %s); preserving backup untouched — switch back to the original directory or remove %s manually", backupPath, recCanon, currentCanonTarget, backupPath)
	}
	return nil
}

func verifyWireStateTargetAttribution(host string, rec WireStateRecord, currentCanonSettings, currentCanonHooks string) error {
	if strings.TrimSpace(rec.SettingsPath) != "" {
		recCanon, err := paths.ResolveCanonicalTarget(rec.SettingsPath)
		if err != nil {
			return fmt.Errorf("wire-state for %s has unresolvable settingsPath %q (%v); preserving untouched — resolve manually", host, rec.SettingsPath, err)
		}
		if !sameCanonicalPath(recCanon, currentCanonSettings) {
			return fmt.Errorf("wire-state for %s belongs to a different target (%s != %s); preserving untouched — switch back to the original directory or resolve manually", host, recCanon, currentCanonSettings)
		}
	}
	if host == "agy" && currentCanonHooks != "" && strings.TrimSpace(rec.HooksPath) != "" {
		recHooksCanon, err := paths.ResolveCanonicalTarget(rec.HooksPath)
		if err != nil {
			return fmt.Errorf("wire-state for agy has unresolvable hooksPath %q (%v); preserving untouched — resolve manually", rec.HooksPath, err)
		}
		if !sameCanonicalPath(recHooksCanon, currentCanonHooks) {
			return fmt.Errorf("wire-state for agy belongs to a different hooks target (%s != %s); preserving untouched — switch back to the original directory or resolve manually", recHooksCanon, currentCanonHooks)
		}
	}
	return nil
}

func wireStateMatchesTarget(rec WireStateRecord, hasRec bool, currentCanonSettings string) bool {
	if !hasRec || strings.TrimSpace(rec.SettingsPath) == "" || strings.TrimSpace(currentCanonSettings) == "" {
		return false
	}
	recCanon, err := paths.ResolveCanonicalTarget(rec.SettingsPath)
	if err != nil {
		return false
	}
	return sameCanonicalPath(recCanon, currentCanonSettings)
}

func (s *JSONSettingsStore) wireStatePath(host string) string {
	dd := paths.DataDir(s.env)
	if strings.TrimSpace(dd) == "" {
		return ""
	}
	return filepath.Join(dd, "wire-state", strings.ToLower(strings.TrimSpace(host))+".json")
}

// readWireStateReadOnly loads <DataDir>/wire-state/<host>.json strictly bounded to 1 MiB without
// following symlinks and without creating any directory or lock file.
func (s *JSONSettingsStore) readWireStateReadOnly(host string) (WireStateRecord, bool, error) {
	p := s.wireStatePath(host)
	if p == "" {
		return WireStateRecord{}, false, nil
	}
	raw, err := paths.ReadBoundedRegularFile(p, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return WireStateRecord{}, false, nil
		}
		return WireStateRecord{}, false, err
	}
	var rec WireStateRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return WireStateRecord{}, false, err
	}
	return rec, true, nil
}

func (s *JSONSettingsStore) acquireWireStateLock(host string) (func(), error) {
	p := s.wireStatePath(host)
	if p == "" {
		return func() {}, nil
	}
	realPath, err := paths.ResolveCanonicalTarget(p)
	if err != nil {
		return nil, err
	}
	return paths.AcquireFileLock(realPath+".lock", lockStaleAge, 200*time.Millisecond)
}

func encodeWireState(rec WireStateRecord) ([]byte, error) {
	rec.WiredAtUnix = time.Now().UTC().Unix()
	encoded, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := checkMaxWriteBytes("wire-state/"+rec.Host+".json", encoded, paths.MaxStateFileBytes); err != nil {
		return nil, err
	}
	return encoded, nil
}

func (s *JSONSettingsStore) writeWireStateUnlocked(rec WireStateRecord) error {
	p := s.wireStatePath(rec.Host)
	if p == "" {
		return nil
	}
	encoded, err := encodeWireState(rec)
	if err != nil {
		return err
	}
	return s.writeAtomic(p, encoded, 0o600)
}

// mergeWireStateUnlocked reads any existing record, applies fn, and writes atomically.
// Precondition: caller MUST already hold acquireWireStateLock(host).
func (s *JSONSettingsStore) mergeWireStateUnlocked(host string, fn func(*WireStateRecord)) error {
	h := strings.ToLower(strings.TrimSpace(host))
	rec, _, err := s.readWireStateReadOnly(h)
	if err != nil {
		return err
	}
	rec.Host = h
	fn(&rec)
	rec.Host = h
	return s.writeWireStateUnlocked(rec)
}

// removeWireStateUnlocked removes <DataDir>/wire-state/<host>.json via pinned regular file delete.
// Precondition: caller MUST already hold acquireWireStateLock(host) (or L1a exclusive data lease).
func (s *JSONSettingsStore) removeWireStateUnlocked(host string) error {
	h := strings.ToLower(strings.TrimSpace(host))
	p := s.wireStatePath(h)
	if p == "" {
		return nil
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove symlink wire-state %q", p)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("refusing to remove non-regular wire-state %q", p)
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

// mergeWireState locks <DataDir>/wire-state/<host>.json.lock, reads any existing record,
// applies fn to preserve unrelated fields (such as skill ownership/opt-out), and writes atomically.
func (s *JSONSettingsStore) mergeWireState(host string, fn func(*WireStateRecord)) error {
	h := strings.ToLower(strings.TrimSpace(host))
	unlock, err := s.acquireWireStateLock(h)
	if err != nil {
		return err
	}
	defer unlock()
	return s.mergeWireStateUnlocked(h, fn)
}

// removeWireState deletes <DataDir>/wire-state/<host>.json under its lock if present,
// returning any non-ENOENT error. It creates no lock or directory when the file does not exist.
func (s *JSONSettingsStore) removeWireState(host string) error {
	h := strings.ToLower(strings.TrimSpace(host))
	p := s.wireStatePath(h)
	if p == "" {
		return nil
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove symlink wire-state %q", p)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("refusing to remove non-regular wire-state %q", p)
	}
	unlock, err := s.acquireWireStateLock(h)
	if err != nil {
		return err
	}
	defer unlock()
	return s.removeWireStateUnlocked(h)
}

// computeWireStateDrift evaluates the 5-rule semantic drift matrix against live disk inspection.
// Unrelated config edits and explicit --no-skill opt-out never trigger false-positive drift.
func computeWireStateDrift(host string, rec WireStateRecord, live port.HostWireStatus, piHasRecordedSource bool) bool {
	if !live.Wired || live.Ownership != string(OwnershipOwned) {
		return true
	}
	if rec.HooksInstalled && !live.HooksWired {
		return true
	}
	if rec.SkillManaged && !rec.SkillOptOut && live.SkillStatus != "installed_managed" {
		return true
	}
	if rec.StatusLineCmd != "" && live.Command != "" && rec.StatusLineCmd != live.Command {
		return true
	}
	if host == "pi" && rec.PiPackageSource != "" && !piHasRecordedSource {
		return true
	}
	return false
}

func sha256HexBytes(parts ...[]byte) string {
	h := sha256.New()
	for _, b := range parts {
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}
