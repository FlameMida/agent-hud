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
	sessionsSubdir          = "sessions"
	sessionDedupeWindow     = 5 * time.Second
	sessionMaxCount         = 20
	sessionRetentionMaxAge  = 24 * time.Hour
	sessionSnapshotSchemaV1 = 1
)

type storedSessionSnapshot struct {
	port.SessionSnapshot
	ContentHash string `json:"contentHash"`
}

type sessionHashPayload struct {
	HostID    string             `json:"hostId"`
	SessionID string             `json:"sessionId"`
	CWD       string             `json:"cwd,omitempty"`
	State     hud.CanonicalState `json:"state"`
}

// SessionSnapshotStore persists recent render snapshots under <cacheDir>/sessions/
// with 0600 atomic writes, 5s content-hash dedupe, max 20 sessions, and 24h pruning.
type SessionSnapshotStore struct {
	cacheDir string
	nowFn    func() time.Time
}

// NewSessionSnapshotStore creates a SessionSnapshotStore rooted at cacheDir using the real clock.
func NewSessionSnapshotStore(cacheDir string) *SessionSnapshotStore {
	return &SessionSnapshotStore{cacheDir: cacheDir, nowFn: time.Now}
}

// NewSessionSnapshotStoreWithClock creates a SessionSnapshotStore with an injectable clock for deterministic tests.
func NewSessionSnapshotStoreWithClock(cacheDir string, nowFn func() time.Time) *SessionSnapshotStore {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SessionSnapshotStore{cacheDir: cacheDir, nowFn: nowFn}
}

func (s *SessionSnapshotStore) now() time.Time {
	if s.nowFn == nil {
		return time.Now()
	}
	return s.nowFn()
}

func (s *SessionSnapshotStore) sessionsDir() string {
	return filepath.Join(s.cacheDir, sessionsSubdir)
}

func (s *SessionSnapshotStore) snapshotPath(hostID, sessionID string) string {
	h := strings.ToLower(strings.TrimSpace(hostID))
	if h == "" {
		h = "unknown"
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "default"
	}
	sum := sha256.Sum256([]byte(h + "\x00" + sid))
	short := hex.EncodeToString(sum[:6])
	name := paths.SanitizeKeyToken(h) + "-" + paths.SanitizeKeyToken(sid) + "-" + short + ".json"
	return filepath.Join(s.sessionsDir(), name)
}

func computeSnapshotContentHash(snap port.SessionSnapshot) string {
	b, _ := json.Marshal(sessionHashPayload{
		HostID:    snap.HostID,
		SessionID: snap.SessionID,
		CWD:       snap.CWD,
		State:     snap.State,
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SaveIfChanged persists snap atomically when content changed or >= 5s elapsed, enforcing cap=20 and 24h TTL.
func (s *SessionSnapshotStore) SaveIfChanged(snap port.SessionSnapshot, now time.Time) error {
	if s == nil || s.cacheDir == "" {
		return nil
	}
	if now.IsZero() {
		now = s.now()
	}
	nowUTC := now.UTC()
	if snap.SchemaVersion <= 0 {
		snap.SchemaVersion = sessionSnapshotSchemaV1
	}
	if snap.CapturedAtUnix == 0 {
		snap.CapturedAtUnix = nowUTC.Unix()
	}
	snap.HostID = strings.ToLower(strings.TrimSpace(snap.HostID))
	snap.SessionID = strings.TrimSpace(snap.SessionID)
	if snap.SessionID == "" {
		snap.SessionID = "default"
	}

	contentHash := computeSnapshotContentHash(snap)
	path := s.snapshotPath(snap.HostID, snap.SessionID)

	if raw, err := os.ReadFile(path); err == nil {
		var prev storedSessionSnapshot
		if json.Unmarshal(raw, &prev) == nil && prev.ContentHash == contentHash {
			elapsed := nowUTC.Sub(time.Unix(prev.CapturedAtUnix, 0).UTC())
			if elapsed >= 0 && elapsed < sessionDedupeWindow {
				return nil
			}
		}
	}

	record := storedSessionSnapshot{
		SessionSnapshot: snap,
		ContentHash:     contentHash,
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := writeAtomic0600(path, encoded); err != nil {
		return err
	}
	s.prune(nowUTC)
	return nil
}

// LoadLatest returns the most recent non-expired snapshot matching optional hostFilter and sessionID.
func (s *SessionSnapshotStore) LoadLatest(hostFilter, sessionID string) (port.SessionSnapshot, bool) {
	if s == nil || s.cacheDir == "" {
		return port.SessionSnapshot{}, false
	}
	hf := strings.ToLower(strings.TrimSpace(hostFilter))
	sf := strings.TrimSpace(sessionID)
	nowUTC := s.now().UTC()

	records := s.readAllSorted()
	for _, rec := range records {
		if rec.snap.CapturedAtUnix > 0 && nowUTC.Sub(time.Unix(rec.snap.CapturedAtUnix, 0).UTC()) > sessionRetentionMaxAge {
			continue
		}
		if hf != "" && !strings.EqualFold(rec.snap.HostID, hf) {
			continue
		}
		if sf != "" && rec.snap.SessionID != sf {
			continue
		}
		return rec.snap, true
	}
	return port.SessionSnapshot{}, false
}

// List returns up to 20 non-expired snapshots sorted newest first.
func (s *SessionSnapshotStore) List(now time.Time) []port.SessionSnapshot {
	if s == nil || s.cacheDir == "" {
		return nil
	}
	records := s.readAllSorted()
	var out []port.SessionSnapshot
	for _, rec := range records {
		if !now.IsZero() && rec.snap.CapturedAtUnix > 0 {
			age := now.UTC().Sub(time.Unix(rec.snap.CapturedAtUnix, 0).UTC())
			if age > sessionRetentionMaxAge {
				continue
			}
		}
		out = append(out, rec.snap)
		if len(out) >= sessionMaxCount {
			break
		}
	}
	return out
}

type loadedSessionEntry struct {
	path    string
	modTime time.Time
	snap    port.SessionSnapshot
}

func (s *SessionSnapshotStore) readAllSorted() []loadedSessionEntry {
	dir := s.sessionsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var loaded []loadedSessionEntry
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		fullPath := filepath.Join(dir, entry.Name())
		raw, rErr := os.ReadFile(fullPath)
		if rErr != nil {
			continue
		}
		var stored storedSessionSnapshot
		if json.Unmarshal(raw, &stored) != nil || stored.HostID == "" {
			continue
		}
		var modTime time.Time
		if info, iErr := entry.Info(); iErr == nil {
			modTime = info.ModTime()
		}
		loaded = append(loaded, loadedSessionEntry{
			path:    fullPath,
			modTime: modTime,
			snap:    stored.SessionSnapshot,
		})
	}
	sort.Slice(loaded, func(i, j int) bool {
		if loaded[i].snap.CapturedAtUnix != loaded[j].snap.CapturedAtUnix {
			return loaded[i].snap.CapturedAtUnix > loaded[j].snap.CapturedAtUnix
		}
		if !loaded[i].modTime.Equal(loaded[j].modTime) {
			return loaded[i].modTime.After(loaded[j].modTime)
		}
		return loaded[i].path > loaded[j].path
	})
	return loaded
}

func (s *SessionSnapshotStore) prune(nowUTC time.Time) {
	records := s.readAllSorted()
	kept := 0
	for _, rec := range records {
		expired := rec.snap.CapturedAtUnix > 0 && nowUTC.Sub(time.Unix(rec.snap.CapturedAtUnix, 0).UTC()) > sessionRetentionMaxAge
		if expired || kept >= sessionMaxCount {
			_ = os.Remove(rec.path)
			continue
		}
		kept++
	}
}
