package cache

import (
	"crypto/sha256"
	"encoding/hex"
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

const (
	quotaLockStaleAge   = 2 * time.Second
	quotaLockWaitBudget = 150 * time.Millisecond
)

type hostQuotaSnapshot struct {
	ObservedAtUnix int64             `json:"observedAtUnix,omitempty"`
	SavedAtUnix    int64             `json:"savedAtUnix"`
	ContentHash    string            `json:"contentHash,omitempty"`
	Quotas         []hud.QuotaBucket `json:"quotas"`
}

// QuotaSnapshotStore caches recent quota buckets per scope in independent atomic files
// using ObservedAtUnix for TTL freshness and ResetAtUnix for dynamic countdown recalculation.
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

// TTL returns the configured freshness duration for cached quota snapshots.
func (s *QuotaSnapshotStore) TTL() time.Duration {
	if s == nil || s.ttl <= 0 {
		return 5 * time.Minute
	}
	return s.ttl
}

func (s *QuotaSnapshotStore) hostFile(scopeKey string) string {
	return filepath.Join(s.cacheDir, "quota-snapshot-"+paths.SanitizeKeyToken(scopeKey)+".json")
}

// Save atomically persists the latest quota buckets for scopeKey with observedAt = now.
func (s *QuotaSnapshotStore) Save(scopeKey string, quotas []hud.QuotaBucket, now time.Time) error {
	return s.SaveObserved(scopeKey, quotas, now, now)
}

// SaveObserved atomically persists quota buckets keyed by scopeKey under a file lock.
// UI redraws echoing the same ObservedAtUnix and normalized content hash are skipped without
// renewing TTL, while a genuine newer ObservedAtUnix always refreshes the snapshot even if
// bucket utilization values are unchanged.
func (s *QuotaSnapshotStore) SaveObserved(scopeKey string, quotas []hud.QuotaBucket, observedAt, now time.Time) error {
	if s == nil || s.cacheDir == "" || scopeKey == "" || len(quotas) == 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	if observedAt.IsZero() {
		observedAt = now
	}
	obsUnix := observedAt.UTC().Unix()
	nowUnix := now.UTC().Unix()

	normalized := normalizeQuotaBucketsForSave(quotas, obsUnix)
	contentHash := computeQuotaContentHash(normalized)

	filePath := s.hostFile(scopeKey)
	unlock, lockErr := paths.AcquireFileLock(filePath+".lock", quotaLockStaleAge, quotaLockWaitBudget)
	if lockErr != nil {
		return lockErr
	}
	defer unlock()

	if raw, err := os.ReadFile(filePath); err == nil {
		var prev hostQuotaSnapshot
		if json.Unmarshal(raw, &prev) == nil && len(prev.Quotas) > 0 {
			prevObs := effectiveObservedAtUnix(prev)
			if obsUnix < prevObs {
				// Never regress to an older observation.
				return nil
			}
			prevHash := prev.ContentHash
			if prevHash == "" {
				prevHash = computeQuotaContentHash(prev.Quotas)
			}
			if obsUnix == prevObs && prevHash == contentHash {
				// Redraw echo with identical ObservedAtUnix and normalized payload -> do not renew TTL.
				return nil
			}
		}
	}

	encoded, err := json.Marshal(hostQuotaSnapshot{
		ObservedAtUnix: obsUnix,
		SavedAtUnix:    nowUnix,
		ContentHash:    contentHash,
		Quotas:         normalized,
	})
	if err != nil {
		return err
	}
	return writeAtomic0600(filePath, encoded)
}

// LoadFresh returns cached quota buckets if ObservedAtUnix is within the configured TTL,
// dynamically recalculating ResetInSec from ResetAtUnix and clearing stale frozen ResetText.
func (s *QuotaSnapshotStore) LoadFresh(scopeKey string, now time.Time) ([]hud.QuotaBucket, bool) {
	if s == nil || s.cacheDir == "" || scopeKey == "" {
		return nil, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	raw, err := os.ReadFile(s.hostFile(scopeKey))
	if err != nil {
		return nil, false
	}
	var snap hostQuotaSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil || len(snap.Quotas) == 0 {
		return nil, false
	}
	obsUnix := effectiveObservedAtUnix(snap)
	age := now.UTC().Sub(time.Unix(obsUnix, 0).UTC())
	if age < 0 || age > s.ttl {
		return nil, false
	}
	return refreshQuotaBuckets(snap.Quotas, now.UTC().Unix()), true
}

// ListAll returns all locally cached quota snapshots (deduped across claude/provider-anthropic) with Stale metadata.
func (s *QuotaSnapshotStore) ListAll(now time.Time) []port.ScopedQuotaSnapshot {
	if s == nil || s.cacheDir == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUnix := now.UTC().Unix()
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
		obsUnix := effectiveObservedAtUnix(snap)
		age := now.UTC().Sub(time.Unix(obsUnix, 0).UTC())
		stale := age < 0 || age > s.ttl
		byScope[scopeKey] = port.ScopedQuotaSnapshot{
			ScopeKey:       scopeKey,
			SavedAtUnix:    snap.SavedAtUnix,
			ObservedAtUnix: obsUnix,
			Stale:          stale,
			Quotas:         refreshQuotaBuckets(snap.Quotas, nowUnix),
		}
	}

	// Deduplicate dual-written "claude" and "provider-anthropic" snapshots.
	if provSnap, hasProv := byScope["provider-anthropic"]; hasProv {
		if claudeSnap, hasClaude := byScope["claude"]; hasClaude {
			if claudeSnap.ObservedAtUnix > provSnap.ObservedAtUnix ||
				(claudeSnap.ObservedAtUnix == provSnap.ObservedAtUnix && claudeSnap.SavedAtUnix > provSnap.SavedAtUnix) {
				provSnap.SavedAtUnix = claudeSnap.SavedAtUnix
				provSnap.ObservedAtUnix = claudeSnap.ObservedAtUnix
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
		if out[i].ObservedAtUnix != out[j].ObservedAtUnix {
			return out[i].ObservedAtUnix > out[j].ObservedAtUnix
		}
		if out[i].SavedAtUnix != out[j].SavedAtUnix {
			return out[i].SavedAtUnix > out[j].SavedAtUnix
		}
		return out[i].ScopeKey < out[j].ScopeKey
	})
	return out
}

func effectiveObservedAtUnix(snap hostQuotaSnapshot) int64 {
	if snap.ObservedAtUnix > 0 {
		return snap.ObservedAtUnix
	}
	return snap.SavedAtUnix
}

func normalizeQuotaBucketsForSave(in []hud.QuotaBucket, obsUnix int64) []hud.QuotaBucket {
	out := make([]hud.QuotaBucket, len(in))
	for i, b := range in {
		if b.ResetAtUnix <= 0 && b.ResetInSec > 0 && obsUnix > 0 {
			b.ResetAtUnix = obsUnix + b.ResetInSec
		}
		if b.ResetAtUnix > 0 {
			// Clear frozen ResetText so readers compute live countdowns from ResetAtUnix.
			b.ResetText = ""
		}
		out[i] = b
	}
	return out
}

func refreshQuotaBuckets(in []hud.QuotaBucket, nowUnix int64) []hud.QuotaBucket {
	out := make([]hud.QuotaBucket, len(in))
	for i, b := range in {
		if b.ResetAtUnix > 0 {
			rem := b.ResetAtUnix - nowUnix
			if rem < 0 {
				rem = 0
			}
			b.ResetInSec = rem
			b.ResetText = ""
		}
		out[i] = b
	}
	return out
}

type quotaHashBucket struct {
	ID          string          `json:"id"`
	Label       string          `json:"label"`
	Ratio       hud.MetricRatio `json:"ratio"`
	ResetAtUnix int64           `json:"resetAtUnix"`
}

func computeQuotaContentHash(buckets []hud.QuotaBucket) string {
	norm := make([]quotaHashBucket, len(buckets))
	for i, b := range buckets {
		norm[i] = quotaHashBucket{
			ID:          b.ID,
			Label:       b.Label,
			Ratio:       b.Ratio,
			ResetAtUnix: b.ResetAtUnix,
		}
	}
	sort.Slice(norm, func(i, j int) bool {
		if norm[i].ID != norm[j].ID {
			return norm[i].ID < norm[j].ID
		}
		return norm[i].Label < norm[j].Label
	})
	b, _ := json.Marshal(norm)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
