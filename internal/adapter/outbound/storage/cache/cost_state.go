package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	costStateSubdir        = "cost-state"
	costStateSchemaVersion = 1
	costStateMaxFiles      = 256
	costStateRetainAge     = 14 * 24 * time.Hour
	costStateLockStaleAge  = 2 * time.Second
	costStateLockWait      = 150 * time.Millisecond
	costStateMaxOutbox     = 64
)

// CostStateStore persists per-session 10-dimensional token watermarks, SourceGen,
// Pi branch ancestry revision, BoundChannelHost, and causal FIFO ledger Outbox.
type CostStateStore struct {
	cacheDir string
	locks    [32]sync.Mutex
}

// NewCostStateStore constructs a CostStateStore rooted under <cacheDir>/cost-state/.
func NewCostStateStore(cacheDir string) *CostStateStore {
	return &CostStateStore{cacheDir: cacheDir}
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
	if st.SourceGen == 0 {
		st.SourceGen = 1
	}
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
	state.UpdatedAtUnix = now.UTC().Unix()
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeAtomic0600(path, encoded)
}

// AppendOutbox atomically appends a causal LedgerOutboxEntry chained to LastOutboxCommitID.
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
	if entry.PrevCommitID == "" && st.LastOutboxCommitID != "" {
		entry.PrevCommitID = st.LastOutboxCommitID
	}
	if entry.CreatedAtUnix == 0 {
		entry.CreatedAtUnix = now.UTC().Unix()
	}
	st.PendingLedgerCommits = append(st.PendingLedgerCommits, entry)
	if len(st.PendingLedgerCommits) > costStateMaxOutbox {
		st.PendingLedgerCommits = st.PendingLedgerCommits[len(st.PendingLedgerCommits)-costStateMaxOutbox:]
	}
	st.LastOutboxCommitID = entry.CommitID
	st.UpdatedAtUnix = now.UTC().Unix()
	if st.SchemaVersion == 0 {
		st.SchemaVersion = costStateSchemaVersion
	}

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
	encoded, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeAtomic0600(path, encoded)
}

// Prune enforces the 14-day retention window and 256-file cap while strictly protecting
// any file with a non-empty PendingLedgerCommits outbox from eviction.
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
			// Corrupt file: eligible for cleanup if aged.
			if fi, sErr := ent.Info(); sErr == nil {
				evictable = append(evictable, fileRec{path: full, updatedAt: fi.ModTime().UTC().Unix()})
			}
			continue
		}
		if len(st.PendingLedgerCommits) > 0 {
			// Non-empty causal Outbox MUST NEVER be evicted.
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

	// 1. Delete aged evictable files (> 14 days).
	kept := make([]fileRec, 0, len(evictable))
	for _, f := range evictable {
		if f.updatedAt > 0 && f.updatedAt < cutoffUnix {
			_ = os.Remove(f.path)
			continue
		}
		kept = append(kept, f)
	}

	// 2. Enforce total <= 256 by evicting oldest evictable files (protected files untouched).
	total := protectedCount + len(kept)
	if total > costStateMaxFiles && len(kept) > 0 {
		sort.Slice(kept, func(i, j int) bool {
			if kept[i].updatedAt != kept[j].updatedAt {
				return kept[i].updatedAt < kept[j].updatedAt
			}
			return kept[i].path < kept[j].path
		})
		toRemove := total - costStateMaxFiles
		if toRemove > len(kept) {
			toRemove = len(kept)
		}
		for i := 0; i < toRemove; i++ {
			_ = os.Remove(kept[i].path)
		}
	}
	return nil
}

var _ port.CostStateStore = (*CostStateStore)(nil)
