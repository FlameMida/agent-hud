package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	costStateSubdir             = "cost-state"
	costStateSchemaVersion      = 1
	costStateSanitizationVer    = 1
	costStateMaxFiles           = 256
	costStateRetainAge          = 14 * 24 * time.Hour
	costStateLockStaleAge       = 2 * time.Second
	costStateLockWait           = 150 * time.Millisecond
	costStateMaxOutboxHardLimit = 4096
)

// CostStateStore persists per-session 10-dimensional token watermarks, SourceGen,
// Pi branch ancestry revision, BoundChannelHost, and causal FIFO ledger Outbox.
type CostStateStore struct {
	cacheDir            string
	locks               [32]sync.Mutex
	metaMu              sync.RWMutex
	ledgerReader        port.LedgerSessionReader
	testBeforePruneHook func(path string)
}

// NewCostStateStore constructs a CostStateStore rooted under <cacheDir>/cost-state/.
func NewCostStateStore(cacheDir string) *CostStateStore {
	return &CostStateStore{cacheDir: cacheDir}
}

// SetLedgerReader configures an optional read-only ledger watermark reader used for ABA
// validation inside SaveIfBaselineMatches and un-backfilled legacy protection inside Prune.
// Lock order is strictly L2 -> CostState lock -> CostLedger read lock.
func (s *CostStateStore) SetLedgerReader(r port.LedgerSessionReader) {
	if s == nil {
		return
	}
	s.metaMu.Lock()
	s.ledgerReader = r
	s.metaMu.Unlock()
}

// SetTestBeforePruneDeleteHook installs an optional test hook invoked in Prune right before
// acquiring the per-file lock to delete a candidate CostState file.
func (s *CostStateStore) SetTestBeforePruneDeleteHook(fn func(path string)) {
	if s == nil {
		return
	}
	s.metaMu.Lock()
	s.testBeforePruneHook = fn
	s.metaMu.Unlock()
}

func (s *CostStateStore) getLedgerReader() port.LedgerSessionReader {
	s.metaMu.RLock()
	r := s.ledgerReader
	s.metaMu.RUnlock()
	return r
}

func (s *CostStateStore) getPruneHook() func(path string) {
	s.metaMu.RLock()
	fn := s.testBeforePruneHook
	s.metaMu.RUnlock()
	return fn
}

func (s *CostStateStore) stateDir() string {
	return filepath.Join(s.cacheDir, costStateSubdir)
}

func (s *CostStateStore) stateFile(hostID, sessionID string) string {
	h := paths.SanitizeKeyToken(hostID)
	if h == "" {
		h = "unknown"
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(sessionID)))
	hash12 := hex.EncodeToString(sum[:])[:12]
	return filepath.Join(s.stateDir(), h+"-"+hash12+".json")
}

func cacheLedgerSessionKey(hostID, sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "_anonymous"
	}
	h := strings.ToLower(strings.TrimSpace(hostID))
	if h == "" || strings.HasPrefix(sid, h+":") {
		return sid
	}
	return h + ":" + sid
}

func sanitizeModelUsageMap(in map[string]hud.ModelTokenUsage, alreadyVersioned bool) map[string]hud.ModelTokenUsage {
	if len(in) == 0 {
		return nil
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]hud.ModelTokenUsage, len(in))
	for _, k := range keys {
		u := in[k]
		var sk string
		if alreadyVersioned {
			sk = layout.EnsureInternalModelSanitized(k, "model")
		} else {
			sk = layout.SanitizeExternalModelIdentifier(k, "model")
		}
		if sk == "" {
			continue
		}
		if prev, exists := out[sk]; exists {
			// Legacy key collapse safeguard: preserve monotonic 10-dimensional maximum.
			out[sk] = prev.Max(u)
		} else {
			out[sk] = u
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeCostStateForPersist(st *port.CostState) {
	if st == nil {
		return
	}
	alreadyVer := st.SanitizationVersion >= costStateSanitizationVer
	st.LockedUsage = sanitizeModelUsageMap(st.LockedUsage, alreadyVer)
	if len(st.PendingLedgerCommits) > 0 {
		cleaned := make([]port.LedgerOutboxEntry, len(st.PendingLedgerCommits))
		copy(cleaned, st.PendingLedgerCommits)
		for i := range cleaned {
			entryVer := alreadyVer || cleaned[i].RecoveryBaselineVersion >= 1
			cleaned[i].LockedUsage = sanitizeModelUsageMap(cleaned[i].LockedUsage, entryVer)
		}
		st.PendingLedgerCommits = cleaned
	}
	st.SanitizationVersion = costStateSanitizationVer
}

func normalizeLoadedCostState(st *port.CostState) {
	if st.SourceGen == 0 {
		st.SourceGen = 1
	}
	alreadyVer := st.SanitizationVersion >= costStateSanitizationVer
	st.LockedUsage = sanitizeModelUsageMap(st.LockedUsage, alreadyVer)
	if len(st.PendingLedgerCommits) > 0 {
		for i := range st.PendingLedgerCommits {
			entryVer := alreadyVer || st.PendingLedgerCommits[i].RecoveryBaselineVersion >= 1
			st.PendingLedgerCommits[i].LockedUsage = sanitizeModelUsageMap(st.PendingLedgerCommits[i].LockedUsage, entryVer)
		}
	}
}

// Load reads a persisted per-session CostState without modifying disk.
func (s *CostStateStore) Load(hostID, sessionID string) (port.CostState, bool) {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(sessionID) == "" {
		return port.CostState{}, false
	}
	raw, err := os.ReadFile(s.stateFile(hostID, sessionID))
	if err != nil {
		return port.CostState{}, false
	}
	var st port.CostState
	if err := json.Unmarshal(raw, &st); err != nil {
		return port.CostState{}, false
	}
	normalizeLoadedCostState(&st)
	return st, true
}

// Save atomically persists a per-session CostState under a per-file lock.
func (s *CostStateStore) Save(state port.CostState, now time.Time) error {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(state.SessionID) == "" {
		return nil
	}
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return l2Err
	}
	if !acquired {
		return nil
	}
	defer unlockL2()

	if now.IsZero() {
		now = time.Now()
	}
	path := s.stateFile(state.HostID, state.SessionID)
	mu := stripeMutex(&s.locks, path)
	mu.Lock()
	defer mu.Unlock()
	unlock, err := paths.AcquireFileLock(path+".lock", costStateLockStaleAge, costStateLockWait)
	if err != nil {
		return err
	}
	defer unlock()

	if state.SchemaVersion == 0 {
		state.SchemaVersion = costStateSchemaVersion
	}
	if state.SourceGen == 0 {
		state.SourceGen = 1
	}
	sanitizeCostStateForPersist(&state)
	state.UpdatedAtUnix = now.UTC().Unix()
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeAtomic0600(path, encoded)
}

// SaveIfBaselineMatches implements port.ConditionalCostStateStore with in-lock 6-field CAS
// and ABA ledger watermark validation when expected.HasDisk == false.
func (s *CostStateStore) SaveIfBaselineMatches(
	expected port.CostStateBaseline,
	next port.CostState,
	now time.Time,
) (saved bool, conflict bool, latest port.CostState, err error) {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(next.SessionID) == "" {
		return false, false, port.CostState{}, nil
	}
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return false, false, port.CostState{}, l2Err
	}
	if !acquired {
		return false, false, port.CostState{}, nil
	}
	defer unlockL2()

	if now.IsZero() {
		now = time.Now()
	}
	path := s.stateFile(next.HostID, next.SessionID)
	mu := stripeMutex(&s.locks, path)
	mu.Lock()
	defer mu.Unlock()
	unlock, fErr := paths.AcquireFileLock(path+".lock", costStateLockStaleAge, costStateLockWait)
	if fErr != nil {
		return false, false, port.CostState{}, fErr
	}
	defer unlock()

	raw, rErr := os.ReadFile(path)
	if rErr == nil {
		var cur port.CostState
		if uErr := json.Unmarshal(raw, &cur); uErr == nil {
			normalizeLoadedCostState(&cur)
			if !expected.HasDisk ||
				cur.StateRevision != expected.StateRevision ||
				cur.SourceGen != expected.SourceGen ||
				cur.LastLeafEntryID != expected.LastLeafEntryID ||
				cur.LastOutboxCommitID != expected.LastOutboxCommitID ||
				cur.ConfigSeq != expected.ConfigSeq {
				return false, true, cur, nil
			}
		} else if expected.HasDisk {
			return false, true, port.CostState{}, nil
		}
	} else if errors.Is(rErr, os.ErrNotExist) {
		if expected.HasDisk {
			return false, true, port.CostState{}, nil
		}
		// ABA defense when CostState file is absent: verify authoritative ledger commit head inside lock.
		if reader := s.getLedgerReader(); reader != nil {
			wm, found, wmErr := reader.LookupSessionWatermark(cacheLedgerSessionKey(next.HostID, next.SessionID))
			if wmErr != nil {
				return false, false, port.CostState{}, wmErr
			}
			if found && wm.Exists {
				if wm.LastAppliedCommitID != expected.ExpectedLedgerCommitID ||
					wm.ConfigSeq != expected.ConfigSeq ||
					wm.StateRevision != expected.StateRevision ||
					wm.LastLeafEntryID != expected.LastLeafEntryID {
					latestWM := port.CostState{
						StateRevision:            wm.StateRevision,
						SourceGen:                wm.SourceGen,
						LastLeafEntryID:          wm.LastLeafEntryID,
						PiUsageAccountingVersion: wm.PiUsageAccountingVersion,
					}
					if latestWM.SourceGen == 0 && (latestWM.StateRevision > 0 || latestWM.LastLeafEntryID != "") {
						latestWM.SourceGen = 1
					}
					return false, true, latestWM, nil
				}
			} else if expected.ExpectedLedgerCommitID != "" {
				return false, true, port.CostState{}, nil
			}
		}
	} else {
		return false, false, port.CostState{}, rErr
	}

	if next.SchemaVersion == 0 {
		next.SchemaVersion = costStateSchemaVersion
	}
	if next.SourceGen == 0 {
		next.SourceGen = 1
	}
	sanitizeCostStateForPersist(&next)
	next.UpdatedAtUnix = now.UTC().Unix()
	encoded, mErr := json.Marshal(next)
	if mErr != nil {
		return false, false, port.CostState{}, mErr
	}
	if wErr := writeAtomic0600(path, encoded); wErr != nil {
		return false, false, port.CostState{}, wErr
	}
	return true, false, next, nil
}

// AppendOutbox atomically appends a causal LedgerOutboxEntry chained to LastOutboxCommitID.
// Never truncates the head of unacknowledged commits; enforces an explicit 4096 hard ceiling.
func (s *CostStateStore) AppendOutbox(hostID, sessionID string, entry port.LedgerOutboxEntry, now time.Time) error {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(entry.CommitID) == "" {
		return nil
	}
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return l2Err
	}
	if !acquired {
		return nil
	}
	defer unlockL2()

	if now.IsZero() {
		now = time.Now()
	}
	path := s.stateFile(hostID, sessionID)
	mu := stripeMutex(&s.locks, path)
	mu.Lock()
	defer mu.Unlock()
	unlock, err := paths.AcquireFileLock(path+".lock", costStateLockStaleAge, costStateLockWait)
	if err != nil {
		return err
	}
	defer unlock()

	st := port.CostState{
		SchemaVersion: costStateSchemaVersion,
		HostID:        hostID,
		SessionID:     sessionID,
		SourceGen:     1,
	}
	if raw, rErr := os.ReadFile(path); rErr == nil {
		var prev port.CostState
		if json.Unmarshal(raw, &prev) == nil {
			st = prev
		}
	}

	// Idempotent deduplication by CommitID.
	for _, existing := range st.PendingLedgerCommits {
		if existing.CommitID == entry.CommitID {
			return nil
		}
	}
	if len(st.PendingLedgerCommits) >= costStateMaxOutboxHardLimit {
		return fmt.Errorf("cost_state pending outbox limit (%d) exceeded for %s:%s", costStateMaxOutboxHardLimit, hostID, sessionID)
	}
	if entry.PrevCommitID == "" && st.LastOutboxCommitID != "" {
		entry.PrevCommitID = st.LastOutboxCommitID
	}
	if entry.CreatedAtUnix == 0 {
		entry.CreatedAtUnix = now.UTC().Unix()
	}
	entry.LockedUsage = sanitizeModelUsageMap(entry.LockedUsage, entry.RecoveryBaselineVersion >= 1)
	st.PendingLedgerCommits = append(st.PendingLedgerCommits, entry)
	st.LastOutboxCommitID = entry.CommitID
	st.UpdatedAtUnix = now.UTC().Unix()
	if st.SchemaVersion == 0 {
		st.SchemaVersion = costStateSchemaVersion
	}
	sanitizeCostStateForPersist(&st)

	encoded, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeAtomic0600(path, encoded)
}

// AckOutbox removes acknowledged CommitIDs from PendingLedgerCommits atomically.
func (s *CostStateStore) AckOutbox(hostID, sessionID string, ackedCommitIDs []string, now time.Time) error {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(sessionID) == "" || len(ackedCommitIDs) == 0 {
		return nil
	}
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return l2Err
	}
	if !acquired {
		return nil
	}
	defer unlockL2()

	if now.IsZero() {
		now = time.Now()
	}
	path := s.stateFile(hostID, sessionID)
	mu := stripeMutex(&s.locks, path)
	mu.Lock()
	defer mu.Unlock()
	unlock, err := paths.AcquireFileLock(path+".lock", costStateLockStaleAge, costStateLockWait)
	if err != nil {
		return err
	}
	defer unlock()

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var st port.CostState
	if err := json.Unmarshal(raw, &st); err != nil {
		return err
	}
	if len(st.PendingLedgerCommits) == 0 {
		return nil
	}

	ackSet := make(map[string]struct{}, len(ackedCommitIDs))
	for _, id := range ackedCommitIDs {
		ackSet[id] = struct{}{}
	}
	kept := make([]port.LedgerOutboxEntry, 0, len(st.PendingLedgerCommits))
	for _, e := range st.PendingLedgerCommits {
		if _, ok := ackSet[e.CommitID]; ok {
			continue
		}
		kept = append(kept, e)
	}
	if len(kept) == len(st.PendingLedgerCommits) {
		return nil
	}
	st.PendingLedgerCommits = kept
	st.UpdatedAtUnix = now.UTC().Unix()
	sanitizeCostStateForPersist(&st)
	encoded, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeAtomic0600(path, encoded)
}

func (s *CostStateStore) removeEvictableLocked(fullPath string, expectedUpdatedAt int64, requireOlderThan int64) bool {
	if hook := s.getPruneHook(); hook != nil {
		hook(fullPath)
	}
	mu := stripeMutex(&s.locks, fullPath)
	mu.Lock()
	defer mu.Unlock()
	unlock, err := paths.AcquireFileLock(fullPath+".lock", costStateLockStaleAge, costStateLockWait)
	if err != nil {
		return false
	}
	defer unlock()

	fi, statErr := os.Lstat(fullPath)
	if statErr != nil || !fi.Mode().IsRegular() {
		return false
	}
	raw, rErr := os.ReadFile(fullPath)
	if rErr != nil {
		return false
	}
	var st port.CostState
	if json.Unmarshal(raw, &st) == nil {
		if len(st.PendingLedgerCommits) > 0 {
			return false
		}
		ts := st.UpdatedAtUnix
		if ts <= 0 {
			ts = fi.ModTime().UTC().Unix()
		}
		if expectedUpdatedAt > 0 && ts > expectedUpdatedAt {
			return false
		}
		if requireOlderThan > 0 && ts >= requireOlderThan {
			return false
		}
		if reader := s.getLedgerReader(); reader != nil && strings.TrimSpace(st.SessionID) != "" {
			wm, found, wmErr := reader.LookupSessionWatermark(cacheLedgerSessionKey(st.HostID, st.SessionID))
			if wmErr != nil {
				return false
			}
			if found && wm.Exists && wm.RecoveryBaselineVersion < 1 {
				return false
			}
		}
	} else {
		ts := fi.ModTime().UTC().Unix()
		if expectedUpdatedAt > 0 && ts > expectedUpdatedAt {
			return false
		}
		if requireOlderThan > 0 && ts >= requireOlderThan {
			return false
		}
	}
	return os.Remove(fullPath) == nil
}

// Prune enforces the 14-day retention window and 256-file cap while strictly protecting
// non-empty Outbox files, recently refreshed files, and un-backfilled legacy ledger baselines.
func (s *CostStateStore) Prune(now time.Time) error {
	if s == nil || s.cacheDir == "" {
		return nil
	}
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return l2Err
	}
	if !acquired {
		return nil
	}
	defer unlockL2()

	if now.IsZero() {
		now = time.Now()
	}
	dir := s.stateDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	type fileRec struct {
		path      string
		updatedAt int64
	}
	var evictable []fileRec
	protectedCount := 0
	cutoffUnix := now.UTC().Add(-costStateRetainAge).Unix()

	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		full := filepath.Join(dir, ent.Name())
		raw, rErr := os.ReadFile(full)
		if rErr != nil {
			continue
		}
		var st port.CostState
		if json.Unmarshal(raw, &st) != nil {
			if fi, sErr := ent.Info(); sErr == nil {
				evictable = append(evictable, fileRec{path: full, updatedAt: fi.ModTime().UTC().Unix()})
			}
			continue
		}
		if len(st.PendingLedgerCommits) > 0 {
			protectedCount++
			continue
		}
		ts := st.UpdatedAtUnix
		if ts <= 0 {
			if fi, sErr := ent.Info(); sErr == nil {
				ts = fi.ModTime().UTC().Unix()
			}
		}
		evictable = append(evictable, fileRec{
			path:      full,
			updatedAt: ts,
		})
	}

	// 1. Delete aged evictable files (> 14 days) with in-lock verification.
	kept := make([]fileRec, 0, len(evictable))
	for _, f := range evictable {
		if f.updatedAt > 0 && f.updatedAt < cutoffUnix {
			if s.removeEvictableLocked(f.path, f.updatedAt, cutoffUnix) {
				continue
			}
		}
		kept = append(kept, f)
	}

	// 2. Enforce total <= 256 by evicting oldest evictable files (protected/un-backfilled untouched).
	total := protectedCount + len(kept)
	if total > costStateMaxFiles && len(kept) > 0 {
		sort.Slice(kept, func(i, j int) bool {
			if kept[i].updatedAt != kept[j].updatedAt {
				return kept[i].updatedAt < kept[j].updatedAt
			}
			return kept[i].path < kept[j].path
		})
		toRemove := total - costStateMaxFiles
		removed := 0
		for i := 0; i < len(kept) && removed < toRemove; i++ {
			if s.removeEvictableLocked(kept[i].path, kept[i].updatedAt, 0) {
				removed++
			}
		}
	}
	return nil
}

var (
	_ port.CostStateStore            = (*CostStateStore)(nil)
	_ port.ConditionalCostStateStore = (*CostStateStore)(nil)
)
