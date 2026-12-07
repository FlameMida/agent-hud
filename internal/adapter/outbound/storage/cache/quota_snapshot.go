package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/maverick/agent-hud/internal/domain/hud"
)

type hostQuotaSnapshot struct {
	SavedAtUnix int64             `json:"savedAtUnix"`
	Quotas      []hud.QuotaBucket `json:"quotas"`
}

// QuotaSnapshotStore caches recent quota buckets per host in independent atomic files
// so concurrent Claude and Agy processes never overwrite each other.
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

func (s *QuotaSnapshotStore) hostFile(hostID string) string {
	return filepath.Join(s.cacheDir, "quota-snapshot-"+paths.SanitizeKeyToken(hostID)+".json")
}

// Save atomically persists the latest quota buckets for hostID.
func (s *QuotaSnapshotStore) Save(hostID string, quotas []hud.QuotaBucket, now time.Time) error {
	if s == nil || s.cacheDir == "" || hostID == "" || len(quotas) == 0 {
		return nil
	}
	encoded, err := json.Marshal(hostQuotaSnapshot{
		SavedAtUnix: now.UTC().Unix(),
		Quotas:      append([]hud.QuotaBucket(nil), quotas...),
	})
	if err != nil {
		return err
	}
	return writeAtomic0600(s.hostFile(hostID), encoded)
}

// LoadFresh returns cached quota buckets if stored within the configured TTL.
func (s *QuotaSnapshotStore) LoadFresh(hostID string, now time.Time) ([]hud.QuotaBucket, bool) {
	if s == nil || s.cacheDir == "" || hostID == "" {
		return nil, false
	}
	raw, err := os.ReadFile(s.hostFile(hostID))
	if err != nil {
		return nil, false
	}
	var snap hostQuotaSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil || len(snap.Quotas) == 0 {
		return nil, false
	}
	age := now.UTC().Sub(time.Unix(snap.SavedAtUnix, 0).UTC())
	if age < 0 || age > s.ttl {
		return nil, false
	}
	return append([]hud.QuotaBucket(nil), snap.Quotas...), true
}
