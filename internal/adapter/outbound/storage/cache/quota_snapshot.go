package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/maverick/agent-hud/internal/domain/hud"
)

const quotaSnapshotFileName = "quota-snapshot.json"

type quotaSnapshotEnvelope struct {
	Hosts map[string]hostQuotaSnapshot `json:"hosts"`
}

type hostQuotaSnapshot struct {
	SavedAtUnix int64             `json:"savedAtUnix"`
	Quotas      []hud.QuotaBucket `json:"quotas"`
}

// QuotaSnapshotStore caches recent quota buckets locally across short-lived renders.
type QuotaSnapshotStore struct {
	cacheDir string
	ttl      time.Duration
}

// NewQuotaSnapshotStore creates a local quota snapshot store with the given freshness TTL.
func NewQuotaSnapshotStore(cacheDir string, ttl time.Duration) *QuotaSnapshotStore {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &QuotaSnapshotStore{
		cacheDir: cacheDir,
		ttl:      ttl,
	}
}

// Save atomically persists the latest quota buckets for hostID.
func (s *QuotaSnapshotStore) Save(hostID string, quotas []hud.QuotaBucket, now time.Time) error {
	if s == nil || s.cacheDir == "" || hostID == "" || len(quotas) == 0 {
		return nil
	}
	path := filepath.Join(s.cacheDir, quotaSnapshotFileName)
	env := s.readEnvelope(path)
	env.Hosts[hostID] = hostQuotaSnapshot{
		SavedAtUnix: now.UTC().Unix(),
		Quotas:      append([]hud.QuotaBucket(nil), quotas...),
	}
	encoded, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return writeAtomic0600(path, encoded)
}

// LoadFresh returns cached quota buckets if stored within the configured TTL.
func (s *QuotaSnapshotStore) LoadFresh(hostID string, now time.Time) ([]hud.QuotaBucket, bool) {
	if s == nil || s.cacheDir == "" || hostID == "" {
		return nil, false
	}
	path := filepath.Join(s.cacheDir, quotaSnapshotFileName)
	env := s.readEnvelope(path)
	snap, ok := env.Hosts[hostID]
	if !ok || len(snap.Quotas) == 0 {
		return nil, false
	}
	age := now.UTC().Sub(time.Unix(snap.SavedAtUnix, 0).UTC())
	if age < 0 || age > s.ttl {
		return nil, false
	}
	return append([]hud.QuotaBucket(nil), snap.Quotas...), true
}

func (s *QuotaSnapshotStore) readEnvelope(path string) quotaSnapshotEnvelope {
	env := quotaSnapshotEnvelope{Hosts: make(map[string]hostQuotaSnapshot)}
	raw, err := os.ReadFile(path)
	if err != nil {
		return env
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Hosts == nil {
		return quotaSnapshotEnvelope{Hosts: make(map[string]hostQuotaSnapshot)}
	}
	return env
}
