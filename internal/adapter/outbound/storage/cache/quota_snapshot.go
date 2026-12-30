package cache

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	quotaLockStaleAge    = 2 * time.Second
	quotaLockWaitBudget  = 150 * time.Millisecond
	quotaSchemaVersionV2 = 2
)

func effectiveQuotaLockWaitBudget() time.Duration {
	if runtime.GOOS == "windows" {
		// Accommodate Windows timer granularity (~15.6ms) and NTFS atomic write overhead under
		// concurrent same-scope saves while keeping POSIX strictly at 150ms.
		return 500 * time.Millisecond
	}
	return quotaLockWaitBudget
}

// legacyHostQuotaSnapshot matches v1 quota-snapshot-<scope>.json for read-only migration.
type legacyHostQuotaSnapshot struct {
	ObservedAtUnix int64             `json:"observedAtUnix,omitempty"`
	SavedAtUnix    int64             `json:"savedAtUnix"`
	ContentHash    string            `json:"contentHash,omitempty"`
	Quotas         []hud.QuotaBucket `json:"quotas"`
}

type quotaSnapshotV2 struct {
	SchemaVersion  int                             `json:"schemaVersion"`
	SavedAtUnix    int64                           `json:"savedAtUnix"`
	ObservedAtUnix int64                           `json:"observedAtUnix,omitempty"`
	Buckets        map[string]hud.QuotaBucketState `json:"buckets"`
}

// QuotaSnapshotStore persists version-isolated lossless quota snapshots (quota-snapshot-v2-<scope>.json)
// with per-bucket <=64 lossless set-union arbitration, 30m ExpiredPassiveHashes anti-resurrection,
// and one-time read-only legacy v1 seeding.
type QuotaSnapshotStore struct {
	cacheDir string
	ttl      time.Duration
	locks    [32]sync.Mutex
}

func stripeMutex(locks *[32]sync.Mutex, key string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return &locks[h.Sum32()%uint32(len(locks))]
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

func (s *QuotaSnapshotStore) ttlSec() int64 {
	return int64(s.TTL().Seconds())
}

func (s *QuotaSnapshotStore) v2File(scopeKey string) string {
	return filepath.Join(s.cacheDir, "quota-snapshot-v2-"+paths.SanitizeKeyToken(scopeKey)+".json")
}

func (s *QuotaSnapshotStore) v1File(scopeKey string) string {
	return filepath.Join(s.cacheDir, "quota-snapshot-"+paths.SanitizeKeyToken(scopeKey)+".json")
}

// Save atomically persists quota buckets as explicit observations anchored at now.
func (s *QuotaSnapshotStore) Save(scopeKey string, quotas []hud.QuotaBucket, now time.Time) error {
	return s.SaveObserved(scopeKey, quotas, now, now)
}

// SaveObserved atomically persists quota buckets under the scope lock using v2 lossless set-union.
// When observedAt is non-zero, entries are recorded as Explicit (or Authoritative if flagged);
// when observedAt is zero, entries are recorded as Passive.
func (s *QuotaSnapshotStore) SaveObserved(scopeKey string, quotas []hud.QuotaBucket, observedAt, now time.Time) error {
	if s == nil || strings.TrimSpace(s.cacheDir) == "" {
		return errors.New("quota snapshot store cacheDir is empty")
	}
	if strings.TrimSpace(scopeKey) == "" || len(quotas) == 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUnix := now.UTC().Unix()
	var obsUnix int64
	if !observedAt.IsZero() {
		obsUnix = observedAt.UTC().Unix()
	}

	obs := make([]hud.QuotaObservation, 0, len(quotas))
	for _, b := range quotas {
		kind := hud.QuotaSourcePassive
		if b.Authoritative {
			kind = hud.QuotaSourceAuthoritative
		} else if obsUnix > 0 {
			kind = hud.QuotaSourceExplicit
		}
		resetSource := b.ResetSource
		if resetSource == "" {
			if b.ResetAtUnix > 0 {
				resetSource = "absolute"
			} else if b.ResetInSec > 0 {
				resetSource = "relative"
			}
		}
		obs = append(obs, hud.QuotaObservation{
			BucketID:       b.ID,
			Label:          b.Label,
			SourceKind:     kind,
			ObservedAtUnix: obsUnix,
			SavedAtUnix:    nowUnix,
			ResetSource:    resetSource,
			ResetAtUnix:    b.ResetAtUnix,
			ResetInSec:     b.ResetInSec,
			ResetText:      b.ResetText,
			UsedPct:        b.Ratio.UsedPct,
			HasPct:         b.Ratio.HasPct,
			Used:           b.Ratio.Used,
			Limit:          b.Ratio.Limit,
			HasLimit:       b.Ratio.HasLimit,
			LeftText:       b.Ratio.LeftText,
			Unit:           b.Ratio.Unit,
		})
	}
	_, err := s.SaveArbitrated(scopeKey, obs, now)
	return err
}

// SaveArbitrated executes a lock-guarded read-union-filter-write on quota-snapshot-v2-<scope>.json
// and returns the projected sorted quota buckets at now.
func (s *QuotaSnapshotStore) SaveArbitrated(scopeKey string, obs []hud.QuotaObservation, now time.Time) ([]hud.QuotaBucket, error) {
	if s == nil || strings.TrimSpace(s.cacheDir) == "" {
		return nil, errors.New("quota snapshot store cacheDir is empty")
	}
	if strings.TrimSpace(scopeKey) == "" {
		return nil, errors.New("quota snapshot scopeKey is empty")
	}
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return nil, l2Err
	}
	if !acquired {
		return nil, port.ErrUninstallInProgress
	}
	defer unlockL2()

	if now.IsZero() {
		now = time.Now()
	}
	nowUnix := now.UTC().Unix()
	ttlSec := s.ttlSec()

	filePath := s.v2File(scopeKey)
	mu := stripeMutex(&s.locks, filePath)
	mu.Lock()
	defer mu.Unlock()
	unlock, lockErr := paths.AcquireFileLock(filePath+".lock", quotaLockStaleAge, effectiveQuotaLockWaitBudget())
	if lockErr != nil {
		return nil, lockErr
	}
	defer unlock()

	snap, existedOnDisk, futureSchema, loadErr := s.loadV2OrSeedV1Checked(scopeKey)
	if loadErr != nil {
		return nil, loadErr
	}
	if futureSchema {
		return nil, fmt.Errorf("quota snapshot %s has unsupported future schemaVersion %d", filePath, snap.SchemaVersion)
	}
	beforeBucketsJSON, _ := json.Marshal(snap.Buckets)

	if snap.Buckets == nil {
		snap.Buckets = make(map[string]hud.QuotaBucketState)
	}

	incomingByBucket := make(map[string][]hud.QuotaObservation)
	for _, raw := range obs {
		if strings.TrimSpace(raw.BucketID) == "" {
			continue
		}
		if raw.SavedAtUnix == 0 {
			raw.SavedAtUnix = nowUnix
		}
		n := hud.NormalizeQuotaObservation(raw)
		incomingByBucket[n.BucketID] = append(incomingByBucket[n.BucketID], n)
	}

	bucketIDs := make(map[string]struct{}, len(snap.Buckets)+len(incomingByBucket))
	for id := range snap.Buckets {
		bucketIDs[id] = struct{}{}
	}
	for id := range incomingByBucket {
		bucketIDs[id] = struct{}{}
	}

	for id := range bucketIDs {
		tolSec := hud.QuotaClusterToleranceSec(id)
		bState := snap.Buckets[id]
		bState.BucketID = id

		// 1. Prune ExpiredPassiveHashes older than 30 minutes.
		if len(bState.ExpiredPassiveHashes) > 0 {
			for h, expAt := range bState.ExpiredPassiveHashes {
				if nowUnix-expAt > hud.QuotaExpiredPassiveRetention {
					delete(bState.ExpiredPassiveHashes, h)
				}
			}
		}

		// 2. Filter existing observations; record expired passive observations before dropping.
		freshExisting := make([]hud.QuotaObservation, 0, len(bState.Observations))
		existingPassiveFPs := make(map[string]struct{})
		existingObservedKeys := make(map[string]struct{})
		for _, o := range bState.Observations {
			n := hud.NormalizeQuotaObservation(o)
			if !hud.IsQuotaObservationFresh(n, nowUnix, ttlSec, tolSec) {
				if isTimelessPassive(n) {
					if bState.ExpiredPassiveHashes == nil {
						bState.ExpiredPassiveHashes = make(map[string]int64)
					}
					fp := hud.QuotaObservationPassiveFingerprint(n)
					bState.ExpiredPassiveHashes[fp] = nowUnix
				}
				continue
			}
			freshExisting = append(freshExisting, n)
			if isTimelessPassive(n) {
				existingPassiveFPs[hud.QuotaObservationPassiveFingerprint(n)] = struct{}{}
			} else if n.ObservedAtUnix > 0 {
				existingObservedKeys[observedContentDedupKey(n)] = struct{}{}
			}
		}
		capExpiredPassiveHashes(bState.ExpiredPassiveHashes, hud.QuotaExpiredPassiveCap)

		// 3. Filter incoming observations:
		//    - Reject passive echoes present in ExpiredPassiveHashes (anti-resurrection).
		//    - Skip passive echoes identical to an already-fresh passive observation (no TTL renewal).
		//    - Deduplicate unchanged Explicit/Authoritative redraws with identical ObservedAtUnix (prevent 64-slot pollution & disk churn).
		combined := make([]hud.QuotaObservation, 0, len(freshExisting)+len(incomingByBucket[id]))
		combined = append(combined, freshExisting...)
		for _, in := range incomingByBucket[id] {
			if !hud.IsQuotaObservationFresh(in, nowUnix, ttlSec, tolSec) {
				continue
			}
			if isTimelessPassive(in) {
				fp := hud.QuotaObservationPassiveFingerprint(in)
				if _, expired := bState.ExpiredPassiveHashes[fp]; expired {
					continue
				}
				if _, dupFresh := existingPassiveFPs[fp]; dupFresh {
					continue
				}
				existingPassiveFPs[fp] = struct{}{}
			} else if in.ObservedAtUnix > 0 {
				dk := observedContentDedupKey(in)
				if _, dupObs := existingObservedKeys[dk]; dupObs {
					continue
				}
				existingObservedKeys[dk] = struct{}{}
			}
			combined = append(combined, in)
		}

		bState.Observations = hud.BoundQuotaObservations(combined, nowUnix, ttlSec, tolSec)
		if len(bState.Observations) == 0 && len(bState.ExpiredPassiveHashes) == 0 {
			delete(snap.Buckets, id)
		} else {
			if len(bState.ExpiredPassiveHashes) == 0 {
				bState.ExpiredPassiveHashes = nil
			}
			snap.Buckets[id] = bState
		}
	}

	afterBucketsJSON, _ := json.Marshal(snap.Buckets)
	bucketsChanged := !bytes.Equal(beforeBucketsJSON, afterBucketsJSON)
	if bucketsChanged || (!existedOnDisk && len(snap.Buckets) > 0) {
		snap.SchemaVersion = quotaSchemaVersionV2
		snap.SavedAtUnix = nowUnix
		snap.ObservedAtUnix = maxObservedAtUnixV2(snap)
		encoded, err := json.Marshal(snap)
		if err != nil {
			return nil, err
		}
		if int64(len(encoded)) > paths.MaxStateFileBytes {
			return nil, fmt.Errorf("%w: %s (%d > %d)", paths.ErrFileTooLarge, filePath, len(encoded), paths.MaxStateFileBytes)
		}
		if err := writeAtomic0600(filePath, encoded); err != nil {
			return nil, err
		}
	}

	return projectAllBuckets(snap.Buckets, nowUnix, ttlSec), nil
}

// LoadArbitratedState reads the per-bucket v2 observation state (or read-only v1 seed) without writing disk.
func (s *QuotaSnapshotStore) LoadArbitratedState(scopeKey string, now time.Time) (map[string]hud.QuotaBucketState, bool) {
	if s == nil || s.cacheDir == "" || scopeKey == "" {
		return nil, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUnix := now.UTC().Unix()
	ttlSec := s.ttlSec()

	snap, _, futureSchema := s.loadV2OrSeedV1(scopeKey)
	if futureSchema || len(snap.Buckets) == 0 {
		return nil, false
	}

	out := make(map[string]hud.QuotaBucketState, len(snap.Buckets))
	for id, bState := range snap.Buckets {
		tolSec := hud.QuotaClusterToleranceSec(id)
		var expCopy map[string]int64
		if len(bState.ExpiredPassiveHashes) > 0 {
			expCopy = make(map[string]int64, len(bState.ExpiredPassiveHashes))
			for k, v := range bState.ExpiredPassiveHashes {
				if nowUnix-v <= hud.QuotaExpiredPassiveRetention {
					expCopy[k] = v
				}
			}
		}
		// Fold any timeless passive observations that just crossed TTL into read-only expCopy
		// so in-memory projection blocks expired passive echoes even before disk persistence.
		for _, o := range bState.Observations {
			n := hud.NormalizeQuotaObservation(o)
			if isTimelessPassive(n) && !hud.IsQuotaObservationFresh(n, nowUnix, ttlSec, tolSec) {
				if expCopy == nil {
					expCopy = make(map[string]int64)
				}
				expCopy[hud.QuotaObservationPassiveFingerprint(n)] = nowUnix
			}
		}
		bounded := hud.BoundQuotaObservations(bState.Observations, nowUnix, ttlSec, tolSec)
		if len(bounded) > 0 || len(expCopy) > 0 {
			out[id] = hud.QuotaBucketState{
				BucketID:             id,
				Observations:         bounded,
				ExpiredPassiveHashes: expCopy,
			}
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func observedContentDedupKey(obs hud.QuotaObservation) string {
	return fmt.Sprintf("%s|%s|%d|%s|%d|%.4f|%t|%d|%d|%t|%s",
		obs.BucketID, obs.SourceKind, obs.ObservedAtUnix,
		obs.ResetSource, obs.EffectiveResetAt,
		obs.UsedPct, obs.HasPct, obs.Used, obs.Limit, obs.HasLimit, strings.TrimSpace(obs.LeftText))
}

// LoadFresh returns projected fresh quota buckets for scopeKey at now.
func (s *QuotaSnapshotStore) LoadFresh(scopeKey string, now time.Time) ([]hud.QuotaBucket, bool) {
	if s == nil || s.cacheDir == "" || scopeKey == "" {
		return nil, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUnix := now.UTC().Unix()
	ttlSec := s.ttlSec()

	snap, _, futureSchema := s.loadV2OrSeedV1(scopeKey)
	if futureSchema || len(snap.Buckets) == 0 {
		return nil, false
	}
	projected := projectAllBuckets(snap.Buckets, nowUnix, ttlSec)
	if len(projected) == 0 {
		return nil, false
	}
	return projected, true
}

// ListAll returns all locally cached v2 and legacy v1 quota snapshots (deduped across claude/provider-anthropic)
// preserving original ObservedAtUnix and Stale metadata.
func (s *QuotaSnapshotStore) ListAll(now time.Time) []port.ScopedQuotaSnapshot {
	if s == nil || s.cacheDir == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	nowUnix := now.UTC().Unix()
	ttlSec := s.ttlSec()

	entries, err := os.ReadDir(s.cacheDir)
	if err != nil {
		return nil
	}

	const v2Prefix = "quota-snapshot-v2-"
	const v1Prefix = "quota-snapshot-"
	const suffix = ".json"

	v2Scopes := make(map[string]quotaSnapshotV2)
	v1Scopes := make(map[string]legacyHostQuotaSnapshot)

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, suffix) {
			continue
		}
		if strings.HasPrefix(name, v2Prefix) {
			scopeKey := strings.TrimSuffix(strings.TrimPrefix(name, v2Prefix), suffix)
			if scopeKey == "" {
				continue
			}
			raw, rErr := paths.ReadBoundedRegularFile(filepath.Join(s.cacheDir, name), paths.BoundedReadOptions{
				MaxBytes:       paths.MaxStateFileBytes,
				StrictSnapshot: false,
				RejectSymlink:  true,
			})
			if rErr != nil {
				continue
			}
			var snap quotaSnapshotV2
			if json.Unmarshal(raw, &snap) != nil || len(snap.Buckets) == 0 {
				continue
			}
			v2Scopes[scopeKey] = snap
			continue
		}
		if strings.HasPrefix(name, v1Prefix) {
			scopeKey := strings.TrimSuffix(strings.TrimPrefix(name, v1Prefix), suffix)
			if scopeKey == "" {
				continue
			}
			raw, rErr := paths.ReadBoundedRegularFile(filepath.Join(s.cacheDir, name), paths.BoundedReadOptions{
				MaxBytes:       paths.MaxStateFileBytes,
				StrictSnapshot: false,
				RejectSymlink:  true,
			})
			if rErr != nil {
				continue
			}
			var snap legacyHostQuotaSnapshot
			if json.Unmarshal(raw, &snap) != nil || len(snap.Quotas) == 0 {
				continue
			}
			v1Scopes[scopeKey] = snap
		}
	}

	byScope := make(map[string]port.ScopedQuotaSnapshot)

	// Populate from v1 first, then override with v2 where present.
	for scopeKey, v1 := range v1Scopes {
		snap := convertLegacyV1ToV2(v1)
		byScope[scopeKey] = buildScopedSnapshot(scopeKey, snap, nowUnix, ttlSec)
	}
	for scopeKey, snap := range v2Scopes {
		byScope[scopeKey] = buildScopedSnapshot(scopeKey, snap, nowUnix, ttlSec)
	}

	// Deduplicate dual-written "claude" and "provider-anthropic" snapshots preserving newer ObservedAtUnix.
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
	} else if claudeSnap, hasClaude := byScope["claude"]; hasClaude {
		claudeSnap.ScopeKey = "provider-anthropic"
		byScope["provider-anthropic"] = claudeSnap
		delete(byScope, "claude")
	}

	out := make([]port.ScopedQuotaSnapshot, 0, len(byScope))
	for _, snap := range byScope {
		if len(snap.Quotas) == 0 {
			continue
		}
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

func (s *QuotaSnapshotStore) loadV2OrSeedV1Checked(scopeKey string) (snap quotaSnapshotV2, existedV2 bool, futureSchema bool, err error) {
	v2Path := s.v2File(scopeKey)
	raw, rErr := paths.ReadBoundedRegularFile(v2Path, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if rErr == nil {
		var parsed quotaSnapshotV2
		if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
			return quotaSnapshotV2{}, true, false, fmt.Errorf("parse quota snapshot %s: %w", v2Path, uErr)
		}
		if parsed.SchemaVersion > quotaSchemaVersionV2 {
			return parsed, true, true, nil
		}
		if parsed.Buckets == nil {
			parsed.Buckets = make(map[string]hud.QuotaBucketState)
		}
		return parsed, true, false, nil
	}
	if !errors.Is(rErr, os.ErrNotExist) {
		return quotaSnapshotV2{}, false, false, fmt.Errorf("read quota snapshot %s: %w", v2Path, rErr)
	}

	// One-time read-only migration seed from legacy v1 file only when v2 is genuinely absent.
	if v1Raw, v1Err := paths.ReadBoundedRegularFile(s.v1File(scopeKey), paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: false,
		RejectSymlink:  true,
	}); v1Err == nil {
		var legacy legacyHostQuotaSnapshot
		if json.Unmarshal(v1Raw, &legacy) == nil && len(legacy.Quotas) > 0 {
			return convertLegacyV1ToV2(legacy), false, false, nil
		}
	}

	return quotaSnapshotV2{
		SchemaVersion: quotaSchemaVersionV2,
		Buckets:       make(map[string]hud.QuotaBucketState),
	}, false, false, nil
}

func (s *QuotaSnapshotStore) loadV2OrSeedV1(scopeKey string) (snap quotaSnapshotV2, existedV2 bool, futureSchema bool) {
	if raw, err := paths.ReadBoundedRegularFile(s.v2File(scopeKey), paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: false,
		RejectSymlink:  true,
	}); err == nil {
		var parsed quotaSnapshotV2
		if json.Unmarshal(raw, &parsed) == nil {
			if parsed.SchemaVersion > quotaSchemaVersionV2 {
				return parsed, true, true
			}
			if parsed.Buckets == nil {
				parsed.Buckets = make(map[string]hud.QuotaBucketState)
			}
			return parsed, true, false
		}
	}

	// One-time read-only migration seed from legacy v1 file.
	if raw, err := paths.ReadBoundedRegularFile(s.v1File(scopeKey), paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: false,
		RejectSymlink:  true,
	}); err == nil {
		var legacy legacyHostQuotaSnapshot
		if json.Unmarshal(raw, &legacy) == nil && len(legacy.Quotas) > 0 {
			return convertLegacyV1ToV2(legacy), false, false
		}
	}

	return quotaSnapshotV2{
		SchemaVersion: quotaSchemaVersionV2,
		Buckets:       make(map[string]hud.QuotaBucketState),
	}, false, false
}

func convertLegacyV1ToV2(v1 legacyHostQuotaSnapshot) quotaSnapshotV2 {
	buckets := make(map[string]hud.QuotaBucketState, len(v1.Quotas))
	obsUnix := v1.ObservedAtUnix
	savedUnix := v1.SavedAtUnix
	if savedUnix == 0 {
		savedUnix = obsUnix
	}
	for _, b := range v1.Quotas {
		id := strings.TrimSpace(b.ID)
		if id == "" {
			continue
		}
		resetSource := b.ResetSource
		if resetSource == "" {
			if b.ResetAtUnix > 0 {
				resetSource = "absolute"
			} else if b.ResetInSec > 0 {
				resetSource = "relative"
			}
		}
		obs := hud.NormalizeQuotaObservation(hud.QuotaObservation{
			BucketID:       id,
			Label:          b.Label,
			SourceKind:     hud.QuotaSourceLegacyV1,
			ObservedAtUnix: obsUnix,
			SavedAtUnix:    savedUnix,
			ResetSource:    resetSource,
			ResetAtUnix:    b.ResetAtUnix,
			ResetInSec:     b.ResetInSec,
			ResetText:      b.ResetText,
			UsedPct:        b.Ratio.UsedPct,
			HasPct:         b.Ratio.HasPct,
			Used:           b.Ratio.Used,
			Limit:          b.Ratio.Limit,
			HasLimit:       b.Ratio.HasLimit,
			LeftText:       b.Ratio.LeftText,
			Unit:           b.Ratio.Unit,
		})
		st := buckets[id]
		st.BucketID = id
		st.Observations = append(st.Observations, obs)
		buckets[id] = st
	}
	return quotaSnapshotV2{
		SchemaVersion:  quotaSchemaVersionV2,
		SavedAtUnix:    savedUnix,
		ObservedAtUnix: obsUnix,
		Buckets:        buckets,
	}
}

func buildScopedSnapshot(scopeKey string, snap quotaSnapshotV2, nowUnix, ttlSec int64) port.ScopedQuotaSnapshot {
	fresh := projectAllBuckets(snap.Buckets, nowUnix, ttlSec)
	stale := len(fresh) == 0
	quotas := fresh
	if stale {
		// Project ignoring TTL so inspect can display stale cached buckets transparently.
		quotas = projectAllBuckets(snap.Buckets, 0, 0)
		// Still refresh ResetInSec countdowns relative to nowUnix.
		for i := range quotas {
			if quotas[i].ResetAtUnix > 0 {
				rem := quotas[i].ResetAtUnix - nowUnix
				if rem < 0 {
					rem = 0
				}
				quotas[i].ResetInSec = rem
				quotas[i].ResetText = ""
			}
		}
	}
	obsUnix := snap.ObservedAtUnix
	if obsUnix == 0 {
		obsUnix = maxObservedAtUnixV2(snap)
	}
	if obsUnix == 0 {
		obsUnix = snap.SavedAtUnix
	}
	return port.ScopedQuotaSnapshot{
		ScopeKey:       scopeKey,
		SavedAtUnix:    snap.SavedAtUnix,
		ObservedAtUnix: obsUnix,
		Stale:          stale,
		Quotas:         quotas,
	}
}

func projectAllBuckets(buckets map[string]hud.QuotaBucketState, nowUnix, ttlSec int64) []hud.QuotaBucket {
	if len(buckets) == 0 {
		return nil
	}
	out := make([]hud.QuotaBucket, 0, len(buckets))
	for id, bState := range buckets {
		tolSec := hud.QuotaClusterToleranceSec(id)
		if b, ok := hud.ProjectQuotaBucket(bState.Observations, nowUnix, ttlSec, tolSec); ok {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		oi, oj := hud.QuotaBucketOrder(out[i].ID), hud.QuotaBucketOrder(out[j].ID)
		if oi != oj {
			return oi < oj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func isTimelessPassive(obs hud.QuotaObservation) bool {
	return obs.SourceKind == hud.QuotaSourcePassive && obs.ObservedAtUnix == 0
}

func capExpiredPassiveHashes(m map[string]int64, maxEntries int) {
	if len(m) <= maxEntries {
		return
	}
	type kv struct {
		k string
		v int64
	}
	items := make([]kv, 0, len(m))
	for k, v := range m {
		items = append(items, kv{k: k, v: v})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].v != items[j].v {
			return items[i].v > items[j].v
		}
		return items[i].k < items[j].k
	})
	for _, it := range items[maxEntries:] {
		delete(m, it.k)
	}
}

func maxObservedAtUnixV2(snap quotaSnapshotV2) int64 {
	var maxObs int64
	for _, b := range snap.Buckets {
		for _, o := range b.Observations {
			if o.ObservedAtUnix > maxObs {
				maxObs = o.ObservedAtUnix
			}
		}
	}
	return maxObs
}

var _ port.ArbitratedQuotaSnapshotStore = (*QuotaSnapshotStore)(nil)
