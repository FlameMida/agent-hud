package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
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
	WiredAtUnix     int64  `json:"wiredAtUnix"`
}

func (s *JSONSettingsStore) wireStatePath(host string) string {
	dd := paths.DataDir(s.env)
	if strings.TrimSpace(dd) == "" {
		return ""
	}
	return filepath.Join(dd, "wire-state", strings.ToLower(strings.TrimSpace(host))+".json")
}

func (s *JSONSettingsStore) writeWireState(rec WireStateRecord) error {
	p := s.wireStatePath(rec.Host)
	if p == "" {
		return nil
	}
	if rec.WiredAtUnix == 0 {
		rec.WiredAtUnix = time.Now().UTC().Unix()
	}
	encoded, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeAtomicWithPerm(p, encoded, 0o600)
}

func (s *JSONSettingsStore) removeWireState(host string) {
	if p := s.wireStatePath(host); p != "" {
		_ = os.Remove(p)
	}
}

func sha256HexBytes(parts ...[]byte) string {
	h := sha256.New()
	for _, b := range parts {
		_, _ = h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}
