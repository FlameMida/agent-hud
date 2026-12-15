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

func (s *JSONSettingsStore) wireStatePath(host string) string {
	dd := paths.DataDir(s.env)
	if strings.TrimSpace(dd) == "" {
		return ""
	}
	return filepath.Join(dd, "wire-state", strings.ToLower(strings.TrimSpace(host))+".json")
}

// readWireStateReadOnly loads <DataDir>/wire-state/<host>.json without creating any directory or lock file.
func (s *JSONSettingsStore) readWireStateReadOnly(host string) (WireStateRecord, bool, error) {
	p := s.wireStatePath(host)
	if p == "" {
		return WireStateRecord{}, false, nil
	}
	raw, err := os.ReadFile(p)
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

func (s *JSONSettingsStore) writeWireStateUnlocked(rec WireStateRecord) error {
	p := s.wireStatePath(rec.Host)
	if p == "" {
		return nil
	}
	rec.WiredAtUnix = time.Now().UTC().Unix()
	encoded, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return s.writeAtomic(p, encoded, 0o600)
}

func (s *JSONSettingsStore) writeWireState(rec WireStateRecord) error {
	unlock, err := s.acquireWireStateLock(rec.Host)
	if err != nil {
		return err
	}
	defer unlock()
	return s.writeWireStateUnlocked(rec)
}

// mergeWireState locks <DataDir>/wire-state/<host>.lock, reads any existing record,
// applies fn to preserve unrelated fields (such as skill ownership/opt-out), and writes atomically.
func (s *JSONSettingsStore) mergeWireState(host string, fn func(*WireStateRecord)) error {
	h := strings.ToLower(strings.TrimSpace(host))
	unlock, err := s.acquireWireStateLock(h)
	if err != nil {
		return err
	}
	defer unlock()
	rec, _, err := s.readWireStateReadOnly(h)
	if err != nil {
		return err
	}
	rec.Host = h
	fn(&rec)
	rec.Host = h
	return s.writeWireStateUnlocked(rec)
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
	canonParent, err := paths.ResolveCanonicalTarget(filepath.Dir(p))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return paths.RemoveRegularFilePinned(canonParent, filepath.Base(p))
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
