package cache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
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

// ListAll returns all locally cached quota snapshots (deduped across claude/provider-anthropic) with Stale metadata.
func (s *QuotaSnapshotStore) ListAll(now time.Time) []port.ScopedQuotaSnapshot {
	if s == nil || s.cacheDir == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return nil
	}

	const prefix = "quota-snapshot-"
	const suffix = ".json"
	byScope := make(map[string]port.ScopedQuotaSnapshot)

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
			continue
		}
		scopeKey := strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
		if scopeKey == "" {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(s.cacheDir, name))
		if rErr != nil {
			continue
		}
		var snap hostQuotaSnapshot
		if json.Unmarshal(raw, &snap) != nil || len(snap.Quotas) == 0 {
			continue
		}
		age := now.UTC().Sub(time.Unix(snap.SavedAtUnix, 0).UTC())
		stale := age < 0 || age > s.ttl
		byScope[scopeKey] = port.ScopedQuotaSnapshot{
			ScopeKey:    scopeKey,
			SavedAtUnix: snap.SavedAtUnix,
			Stale:       stale,
			Quotas:      append([]hud.QuotaBucket(nil), snap.Quotas...),
		}
	}

	// Deduplicate dual-written "claude" and "provider-anthropic" snapshots.
	if provSnap, hasProv := byScope["provider-anthropic"]; hasProv {
		if claudeSnap, hasClaude := byScope["claude"]; hasClaude {
			if claudeSnap.SavedAtUnix > provSnap.SavedAtUnix {
				provSnap.SavedAtUnix = claudeSnap.SavedAtUnix
				provSnap.Stale = claudeSnap.Stale
				provSnap.Quotas = claudeSnap.Quotas
				byScope["provider-anthropic"] = provSnap
			}
			delete(byScope, "claude")
		}
	}

	out := make([]port.ScopedQuotaSnapshot, 0, len(byScope))
	for _, snap := range byScope {
		out = append(out, snap)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SavedAtUnix != out[j].SavedAtUnix {
			return out[i].SavedAtUnix > out[j].SavedAtUnix
		}
		return out[i].ScopeKey < out[j].ScopeKey
	})
	return out
}
