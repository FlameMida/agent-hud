package cache

import (
	"crypto/hmac"
	"crypto/rand"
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
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	sessionsSubdir          = "sessions"
	sessionHMACKeyFileName  = ".hmac.key"
	sessionHMACKeyLen       = 32
	sessionDedupeWindow     = 5 * time.Second
	sessionMaxCount         = 20
	sessionRetentionMaxAge  = 24 * time.Hour
	sessionInPlacePruneMin  = 60 * time.Second
	sessionSnapshotSchemaV1 = 1
	agyConvRootHMACPrefix   = "agy-conv-root\x00"
)

type storedSessionSnapshot struct {
	port.SessionSnapshot
	EvidenceProvenanceVersion     int    `json:"evidenceProvenanceVersion,omitempty"`
	EvidenceTranscriptUsed        int64  `json:"evidenceTranscriptUsed,omitempty"`
	EvidenceTranscriptModelFamily string `json:"evidenceTranscriptModelFamily,omitempty"`
	ContentHash                   string `json:"contentHash"`
}

// rawStoredSessionSnapshot decodes persisted snapshots while capturing privacyPolicy as raw JSON
// so malformed, null, or wrong-typed policy fields clear PrivacyPolicy to nil without dropping the body.
type rawStoredSessionSnapshot struct {
	SchemaVersion                 int                `json:"schemaVersion"`
	CapturedAtUnix                int64              `json:"capturedAtUnix"`
	HostID                        string             `json:"hostId"`
	SessionID                     string             `json:"sessionId"`
	CWD                           string             `json:"cwd,omitempty"`
	CWDDigest                     string             `json:"cwdDigest,omitempty"`
	CWDWasRedacted                bool               `json:"cwdWasRedacted,omitempty"`
	TranscriptPathRedacted        bool               `json:"transcriptPathRedacted,omitempty"`
	NoWorkspace                   bool               `json:"noWorkspace,omitempty"`
	PrivacyPolicy                 json.RawMessage    `json:"privacyPolicy,omitempty"`
	State                         hud.CanonicalState `json:"state"`
	EvidenceProvenanceVersion     int                `json:"evidenceProvenanceVersion,omitempty"`
	EvidenceTranscriptUsed        int64              `json:"evidenceTranscriptUsed,omitempty"`
	EvidenceTranscriptModelFamily string             `json:"evidenceTranscriptModelFamily,omitempty"`
	ContentHash                   string             `json:"contentHash"`
}

type sessionHashPayload struct {
	HostID                        string                      `json:"hostId"`
	SessionID                     string                      `json:"sessionId"`
	CWD                           string                      `json:"cwd,omitempty"`
	CWDDigest                     string                      `json:"cwdDigest,omitempty"`
	CWDWasRedacted                bool                        `json:"cwdWasRedacted,omitempty"`
	TranscriptPathRedacted        bool                        `json:"transcriptPathRedacted,omitempty"`
	NoWorkspace                   bool                        `json:"noWorkspace,omitempty"`
	PrivacyPolicy                 *port.SnapshotPrivacyPolicy `json:"privacyPolicy,omitempty"`
	State                         hud.CanonicalState          `json:"state"`
	EvidenceProvenanceVersion     int                         `json:"evidenceProvenanceVersion,omitempty"`
	EvidenceTranscriptUsed        int64                       `json:"evidenceTranscriptUsed,omitempty"`
	EvidenceTranscriptModelFamily string                      `json:"evidenceTranscriptModelFamily,omitempty"`
}

// SessionSnapshotStore persists recent render snapshots under <cacheDir>/sessions/
// with 0600 atomic writes, 5s content-hash dedupe, max 20 sessions, and 24h pruning.
type SessionSnapshotStore struct {
	cacheDir  string
	nowFn     func() time.Time
	pruneMu   sync.Mutex
	lastPrune time.Time
	keyMu     sync.Mutex
	hmacKey   []byte
}

// NewSessionSnapshotStore creates a SessionSnapshotStore rooted at cacheDir using time.Now.
func NewSessionSnapshotStore(cacheDir string) *SessionSnapshotStore {
	return NewSessionSnapshotStoreWithClock(cacheDir, time.Now)
}

// NewSessionSnapshotStoreWithClock creates a SessionSnapshotStore with an injectable clock.
func NewSessionSnapshotStoreWithClock(cacheDir string, nowFn func() time.Time) *SessionSnapshotStore {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &SessionSnapshotStore{
		cacheDir: cacheDir,
		nowFn:    nowFn,
	}
}

func (s *SessionSnapshotStore) now() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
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

func (s *SessionSnapshotStore) hmacKeyPath() string {
	return filepath.Join(s.sessionsDir(), sessionHMACKeyFileName)
}

func (s *SessionSnapshotStore) loadExistingHMACKey() ([]byte, bool) {
	if s == nil || s.cacheDir == "" {
		return nil, false
	}
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	if len(s.hmacKey) == sessionHMACKeyLen {
		return s.hmacKey, true
	}
	raw, err := os.ReadFile(s.hmacKeyPath())
	if err != nil || len(raw) != sessionHMACKeyLen {
		return nil, false
	}
	cp := append([]byte(nil), raw...)
	s.hmacKey = cp
	return cp, true
}

func (s *SessionSnapshotStore) loadOrCreateHMACKey() ([]byte, bool) {
	if s == nil || s.cacheDir == "" {
		return nil, false
	}
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	if len(s.hmacKey) == sessionHMACKeyLen {
		return s.hmacKey, true
	}
	keyPath := s.hmacKeyPath()
	raw, err := os.ReadFile(keyPath)
	if err == nil {
		if len(raw) != sessionHMACKeyLen {
			return nil, false
		}
		cp := append([]byte(nil), raw...)
		s.hmacKey = cp
		return cp, true
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false
	}

	key := make([]byte, sessionHMACKeyLen)
	if _, rErr := rand.Read(key); rErr != nil {
		return nil, false
	}
	dir := s.sessionsDir()
	if mErr := os.MkdirAll(dir, 0o700); mErr != nil {
		return nil, false
	}

	tmp, tErr := os.CreateTemp(dir, ".hmac-*.tmp")
	if tErr != nil {
		return nil, false
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if cErr := tmp.Chmod(0o600); cErr != nil {
		_ = tmp.Close()
		return nil, false
	}
	if _, wErr := tmp.Write(key); wErr != nil {
		_ = tmp.Close()
		return nil, false
	}
	if cErr := tmp.Close(); cErr != nil {
		return nil, false
	}

	if lErr := os.Link(tmpPath, keyPath); lErr != nil {
		if errors.Is(lErr, os.ErrExist) {
			if existing, rErr := os.ReadFile(keyPath); rErr == nil && len(existing) == sessionHMACKeyLen {
				cp := append([]byte(nil), existing...)
				s.hmacKey = cp
				return cp, true
			}
			return nil, false
		}
		// Fallback for filesystems without hardlink support.
		f, oErr := os.OpenFile(keyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if oErr != nil {
			if errors.Is(oErr, os.ErrExist) {
				if existing, rErr := os.ReadFile(keyPath); rErr == nil && len(existing) == sessionHMACKeyLen {
					cp := append([]byte(nil), existing...)
					s.hmacKey = cp
					return cp, true
				}
			}
			return nil, false
		}
		if _, wErr := f.Write(key); wErr != nil {
			_ = f.Close()
			_ = os.Remove(keyPath)
			return nil, false
		}
		if cErr := f.Close(); cErr != nil {
			_ = os.Remove(keyPath)
			return nil, false
		}
	}

	s.hmacKey = key
	return key, true
}

func (s *SessionSnapshotStore) computeCWDDigest(absCWD string) string {
	if strings.TrimSpace(absCWD) == "" {
		return ""
	}
	key, ok := s.loadOrCreateHMACKey()
	if !ok {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(absCWD))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *SessionSnapshotStore) computeAgyConvRootDigest(canonicalConvRoot string) string {
	if strings.TrimSpace(canonicalConvRoot) == "" {
		return ""
	}
	key, ok := s.loadOrCreateHMACKey()
	if !ok {
		return ""
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(agyConvRootHMACPrefix))
	_, _ = mac.Write([]byte(canonicalConvRoot))
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyCWDDigest performs constant-time HMAC-SHA256 verification of absCWD against digest
// using the local 0600 key stored under <cacheDir>/sessions/. Fails closed when key is absent.
func (s *SessionSnapshotStore) VerifyCWDDigest(absCWD, digest string) bool {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(absCWD) == "" || strings.TrimSpace(digest) == "" {
		return false
	}
	wantMAC, err := hex.DecodeString(strings.TrimSpace(digest))
	if err != nil || len(wantMAC) != sha256.Size {
		return false
	}
	key, ok := s.loadExistingHMACKey()
	if !ok {
		return false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(absCWD))
	return hmac.Equal(mac.Sum(nil), wantMAC)
}

// VerifyAgyConvRootDigest performs strictly read-only constant-time domain-separated HMAC-SHA256
// verification of canonicalConvRoot against digest. NEVER creates .hmac.key; fails closed when absent.
func (s *SessionSnapshotStore) VerifyAgyConvRootDigest(canonicalConvRoot, digest string) bool {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(canonicalConvRoot) == "" || strings.TrimSpace(digest) == "" {
		return false
	}
	wantMAC, err := hex.DecodeString(strings.TrimSpace(digest))
	if err != nil || len(wantMAC) != sha256.Size {
		return false
	}
	key, ok := s.loadExistingHMACKey()
	if !ok {
		return false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(agyConvRootHMACPrefix))
	_, _ = mac.Write([]byte(canonicalConvRoot))
	return hmac.Equal(mac.Sum(nil), wantMAC)
}

var (
	_ port.SessionSnapshotStore        = (*SessionSnapshotStore)(nil)
	_ port.SnapshotCWDVerifier         = (*SessionSnapshotStore)(nil)
	_ port.SnapshotAgyConvRootVerifier = (*SessionSnapshotStore)(nil)
)

func extractEvidenceEnvelopeFields(snap port.SessionSnapshot) (provVer int, txUsed int64, txFam string) {
	if snap.State.ContextDiagnostics == nil || snap.State.ContextDiagnostics.Evidence == nil {
		return 0, 0, ""
	}
	ev := snap.State.ContextDiagnostics.Evidence
	provVer = ev.ProvenanceVersion
	txUsed = ev.TranscriptUsed
	if strings.TrimSpace(ev.TranscriptModelFamily) != "" {
		san := layout.EnsureInternalModelSanitized(ev.TranscriptModelFamily, "model")
		txFam = hud.CanonicalAgyModelFamily(san)
	}
	return provVer, txUsed, txFam
}

func computeSnapshotContentHash(snap port.SessionSnapshot) string {
	provVer, txUsed, txFam := extractEvidenceEnvelopeFields(snap)
	b, _ := json.Marshal(sessionHashPayload{
		HostID:                        snap.HostID,
		SessionID:                     snap.SessionID,
		CWD:                           snap.CWD,
		CWDDigest:                     snap.CWDDigest,
		CWDWasRedacted:                snap.CWDWasRedacted,
		TranscriptPathRedacted:        snap.TranscriptPathRedacted,
		NoWorkspace:                   snap.NoWorkspace,
		PrivacyPolicy:                 snap.PrivacyPolicy,
		State:                         snap.State,
		EvidenceProvenanceVersion:     provVer,
		EvidenceTranscriptUsed:        txUsed,
		EvidenceTranscriptModelFamily: txFam,
	})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func parseStrictPrivacyPolicy(raw json.RawMessage) *port.SnapshotPrivacyPolicy {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil
	}
	parseExactInt := func(k string) (int, bool) {
		v, ok := fields[k]
		if !ok {
			return 0, false
		}
		s := strings.TrimSpace(string(v))
		if s == "" || s == "null" || strings.HasPrefix(s, `"`) || strings.ContainsAny(s, ".eE") {
			return 0, false
		}
		var n int
		if err := json.Unmarshal(v, &n); err != nil {
			return 0, false
		}
		return n, true
	}
	parseExactBool := func(k string) (*bool, bool) {
		v, ok := fields[k]
		if !ok {
			return nil, false
		}
		switch strings.TrimSpace(string(v)) {
		case "true":
			b := true
			return &b, true
		case "false":
			b := false
			return &b, true
		default:
			return nil, false
		}
	}
	parseExactString := func(k string) (string, bool) {
		v, ok := fields[k]
		if !ok {
			return "", false
		}
		s := strings.TrimSpace(string(v))
		if len(s) < 2 || s[0] != '"' {
			return "", false
		}
		var str string
		if err := json.Unmarshal(v, &str); err != nil {
			return "", false
		}
		return str, true
	}

	ver, okVer := parseExactInt("version")
	if !okVer || ver != 1 {
		return nil
	}
	denied, okDenied := parseExactBool("agyLocalDbDenied")
	explicitCfg, okExplicit := parseExactBool("explicitConfigUsed")
	wsMayApply, okWs := parseExactBool("workspaceConfigMayApply")
	digest, okDigest := parseExactString("agyConvRootDigest")
	if !okDenied || !okExplicit || !okWs || !okDigest {
		return nil
	}
	return &port.SnapshotPrivacyPolicy{
		Version:                 ver,
		AgyLocalDbDenied:        denied,
		ExplicitConfigUsed:      explicitCfg,
		WorkspaceConfigMayApply: wsMayApply,
		AgyConvRootDigest:       digest,
	}
}

func decodeStoredSessionSnapshot(raw []byte) (storedSessionSnapshot, bool) {
	var rs rawStoredSessionSnapshot
	if err := json.Unmarshal(raw, &rs); err != nil || rs.HostID == "" {
		return storedSessionSnapshot{}, false
	}
	if rs.State.ContextDiagnostics != nil && rs.State.ContextDiagnostics.Evidence != nil {
		rs.State.ContextDiagnostics.Evidence.ProvenanceVersion = rs.EvidenceProvenanceVersion
		rs.State.ContextDiagnostics.Evidence.TranscriptUsed = rs.EvidenceTranscriptUsed
		if strings.TrimSpace(rs.EvidenceTranscriptModelFamily) != "" {
			san := layout.EnsureInternalModelSanitized(rs.EvidenceTranscriptModelFamily, "model")
			fam := hud.CanonicalAgyModelFamily(san)
			if fam == "" {
				// Fail closed if tampered/redacted evidenceTranscriptModelFamily cannot yield a safe model family.
				rs.State.ContextDiagnostics.Evidence.TranscriptModelFamily = ""
				rs.State.ContextDiagnostics.Evidence.TranscriptUsed = 0
			} else {
				rs.State.ContextDiagnostics.Evidence.TranscriptModelFamily = fam
			}
		}
	}
	return storedSessionSnapshot{
		SessionSnapshot: port.SessionSnapshot{
			SchemaVersion:          rs.SchemaVersion,
			CapturedAtUnix:         rs.CapturedAtUnix,
			HostID:                 rs.HostID,
			SessionID:              rs.SessionID,
			CWD:                    rs.CWD,
			CWDDigest:              rs.CWDDigest,
			CWDWasRedacted:         rs.CWDWasRedacted,
			TranscriptPathRedacted: rs.TranscriptPathRedacted,
			NoWorkspace:            rs.NoWorkspace,
			PrivacyPolicy:          parseStrictPrivacyPolicy(rs.PrivacyPolicy),
			State:                  rs.State,
		},
		EvidenceProvenanceVersion:     rs.EvidenceProvenanceVersion,
		EvidenceTranscriptUsed:        rs.EvidenceTranscriptUsed,
		EvidenceTranscriptModelFamily: rs.EvidenceTranscriptModelFamily,
		ContentHash:                   rs.ContentHash,
	}, true
}

// SaveIfChanged persists snap atomically when content changed or >= 5s elapsed,
// redacting sensitive targets before storage and enforcing physical cap=20 immediately on new sessions.
func (s *SessionSnapshotStore) SaveIfChanged(snap port.SessionSnapshot, now time.Time) error {
	if s == nil || s.cacheDir == "" {
		return nil
	}
	// Acquire L2 shared lifecycle lock BEFORE cloneAndRedactSessionSnapshot so .hmac.key is not
	// created on disk when an exclusive uninstall holds lifecycle-cache.flock.
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return l2Err
	}
	if !acquired {
		return nil
	}
	defer unlockL2()

	if now.IsZero() {
		now = s.now()
	}
	nowUTC := now.UTC()
	snap = cloneAndRedactSessionSnapshot(snap, s.computeCWDDigest, s.computeAgyConvRootDigest)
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

	isNewFile := false
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			isNewFile = true
		}
	} else {
		if prev, ok := decodeStoredSessionSnapshot(raw); ok && prev.ContentHash == contentHash {
			elapsed := nowUTC.Sub(time.Unix(prev.CapturedAtUnix, 0).UTC())
			if elapsed >= 0 && elapsed < sessionDedupeWindow {
				return nil
			}
		}
	}

	provVer, txUsed, txFam := extractEvidenceEnvelopeFields(snap)
	record := storedSessionSnapshot{
		SessionSnapshot:               snap,
		EvidenceProvenanceVersion:     provVer,
		EvidenceTranscriptUsed:        txUsed,
		EvidenceTranscriptModelFamily: txFam,
		ContentHash:                   contentHash,
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err := writeAtomic0600(path, encoded); err != nil {
		return err
	}
	s.maybePrune(nowUTC, isNewFile)
	return nil
}

func (s *SessionSnapshotStore) maybePrune(nowUTC time.Time, force bool) {
	s.pruneMu.Lock()
	shouldRun := force || s.lastPrune.IsZero() || nowUTC.Sub(s.lastPrune) >= sessionInPlacePruneMin
	if shouldRun {
		s.lastPrune = nowUTC
	}
	s.pruneMu.Unlock()
	if shouldRun {
		s.prune(nowUTC)
	}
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
		stored, ok := decodeStoredSessionSnapshot(raw)
		if !ok {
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

func clonePrivacyPolicy(in *port.SnapshotPrivacyPolicy) *port.SnapshotPrivacyPolicy {
	if in == nil {
		return nil
	}
	cp := &port.SnapshotPrivacyPolicy{
		Version:           in.Version,
		AgyConvRootDigest: in.AgyConvRootDigest,
	}
	if in.AgyLocalDbDenied != nil {
		v := *in.AgyLocalDbDenied
		cp.AgyLocalDbDenied = &v
	}
	if in.ExplicitConfigUsed != nil {
		v := *in.ExplicitConfigUsed
		cp.ExplicitConfigUsed = &v
	}
	if in.WorkspaceConfigMayApply != nil {
		v := *in.WorkspaceConfigMayApply
		cp.WorkspaceConfigMayApply = &v
	}
	return cp
}

func cloneSessionSnapshot(snap port.SessionSnapshot) port.SessionSnapshot {
	cp := snap
	cp.PrivacyPolicy = clonePrivacyPolicy(snap.PrivacyPolicy)
	st := snap.State
	if st.ContextDiagnostics != nil {
		st.ContextDiagnostics = hud.CloneContextDiagnostics(st.ContextDiagnostics)
	}
	if st.HostContextHints != nil {
		st.HostContextHints = hud.CloneHostContextHints(st.HostContextHints)
	}
	if st.AgyDB != nil {
		st.AgyDB = hud.CloneAgyDBTelemetry(st.AgyDB)
	}
	if st.PiMigration != nil {
		st.PiMigration = hud.ClonePiMigrationEvidence(st.PiMigration)
	}
	if st.Quotas != nil {
		st.Quotas = append([]hud.QuotaBucket(nil), st.Quotas...)
	}
	if st.Git != nil {
		g := *st.Git
		st.Git = &g
	}
	if st.Tokens != nil {
		t := *st.Tokens
		if t.CacheRatio != nil {
			cr := *t.CacheRatio
			t.CacheRatio = &cr
		}
		st.Tokens = &t
	}
	if st.Cost != nil {
		c := *st.Cost
		st.Cost = &c
	}
	if st.Speed != nil {
		sp := *st.Speed
		st.Speed = &sp
	}
	if st.ModelUsage != nil {
		mu := make(map[string]hud.ModelTokenUsage, len(st.ModelUsage))
		for k, v := range st.ModelUsage {
			mu[k] = v
		}
		st.ModelUsage = mu
	}
	if st.BranchProof != nil {
		bp := *st.BranchProof
		if st.BranchProof.RecentAncestorIDs != nil {
			bp.RecentAncestorIDs = append([]string(nil), st.BranchProof.RecentAncestorIDs...)
		}
		st.BranchProof = &bp
	}
	if st.Tools != nil {
		st.Tools = append([]hud.ToolChip(nil), st.Tools...)
	}
	if st.Activity != nil {
		a := *st.Activity
		if a.TranscriptSeenIDs != nil {
			a.TranscriptSeenIDs = append([]string(nil), a.TranscriptSeenIDs...)
		}
		st.Activity = &a
	}
	if st.Agents != nil {
		a := *st.Agents
		if a.Roles != nil {
			a.Roles = append([]string(nil), a.Roles...)
		}
		if a.Items != nil {
			a.Items = append([]hud.AgentItem(nil), a.Items...)
		}
		st.Agents = &a
	}
	if st.Tasks != nil {
		t := *st.Tasks
		if t.Items != nil {
			t.Items = append([]hud.TaskItem(nil), t.Items...)
		}
		st.Tasks = &t
	}
	if st.MCP != nil {
		st.MCP = hud.CloneMCPInfo(st.MCP)
	}
	if st.Env != nil {
		e := *st.Env
		st.Env = &e
	}
	if st.Memory != nil {
		m := *st.Memory
		st.Memory = &m
	}
	if st.Session != nil {
		se := *st.Session
		st.Session = &se
	}
	if st.Custom != nil {
		cm := make(map[string]string, len(st.Custom))
		for k, v := range st.Custom {
			cm[k] = v
		}
		st.Custom = cm
	}
	cp.State = st
	return cp
}

func cloneAndRedactSessionSnapshot(snap port.SessionSnapshot, digestFn func(string) string, agyRootDigestFn func(string) string) port.SessionSnapshot {
	cp := cloneSessionSnapshot(snap)

	if cp.PrivacyPolicy != nil && cp.PrivacyPolicy.IsCompleteV1() {
		if strings.TrimSpace(snap.AgyConvRoot) != "" && agyRootDigestFn != nil {
			cp.PrivacyPolicy.AgyConvRootDigest = agyRootDigestFn(snap.AgyConvRoot)
		}
	}
	cp.AgyConvRoot = ""

	origCWD := snap.CWD
	if strings.TrimSpace(origCWD) == "" && strings.TrimSpace(snap.State.Workspace.CWD) != "" {
		origCWD = snap.State.Workspace.CWD
	}

	if cp.NoWorkspace {
		cp.CWD = ""
		cp.CWDDigest = ""
		cp.CWDWasRedacted = false
		cp.State.Workspace.CWD = ""
		cp.State.Workspace.ProjectDir = ""
		cp.State.Workspace.ProjectName = ""
	} else {
		redCWD, sensCWD := layout.RedactPathSensitive(cp.CWD)
		redWsCWD, sensWsCWD := layout.RedactPathSensitive(cp.State.Workspace.CWD)
		redProjDir, _ := layout.RedactPathSensitive(cp.State.Workspace.ProjectDir)
		redProjName, _ := layout.RedactPathSensitive(cp.State.Workspace.ProjectName)

		cp.CWD = redCWD
		cp.State.Workspace.CWD = redWsCWD
		cp.State.Workspace.ProjectDir = redProjDir
		cp.State.Workspace.ProjectName = redProjName
		cp.CWDWasRedacted = snap.CWDWasRedacted || sensCWD || sensWsCWD

		if !snap.CWDWasRedacted && strings.TrimSpace(origCWD) != "" && digestFn != nil {
			cp.CWDDigest = digestFn(origCWD)
		}
	}

	redTP, sensTP := layout.RedactPathSensitive(cp.State.Workspace.TranscriptPath)
	cp.State.Workspace.TranscriptPath = redTP
	cp.TranscriptPathRedacted = snap.TranscriptPathRedacted || sensTP

	if len(cp.State.Custom) > 0 {
		keys := make([]string, 0, len(cp.State.Custom))
		for k := range cp.State.Custom {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		redCustom := make(map[string]string, len(cp.State.Custom))
		for _, k := range keys {
			rk := layout.RedactText(k)
			rv := layout.RedactText(cp.State.Custom[k])
			redCustom[rk] = rv
		}
		cp.State.Custom = redCustom
	}

	cp.State.Model.ID = layout.EnsureInternalModelSanitized(cp.State.Model.ID, "model")
	cp.State.Model.DisplayName = layout.EnsureInternalModelSanitized(cp.State.Model.DisplayName, "model")
	cp.State.Model.Provider = layout.EnsureInternalModelSanitized(cp.State.Model.Provider, "provider")
	cp.State.Model.Effort = layout.RedactText(cp.State.Model.Effort)
	cp.State.Model.Thinking = layout.RedactText(cp.State.Model.Thinking)
	cp.State.Model.RouteTag = layout.RedactText(cp.State.Model.RouteTag)

	if len(cp.State.ModelUsage) > 0 {
		keys := make([]string, 0, len(cp.State.ModelUsage))
		for k := range cp.State.ModelUsage {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		redUsage := make(map[string]hud.ModelTokenUsage, len(cp.State.ModelUsage))
		for _, k := range keys {
			sk := layout.EnsureInternalModelSanitized(k, "model")
			if sk == "" {
				continue
			}
			if prev, exists := redUsage[sk]; exists {
				redUsage[sk] = prev.Add(cp.State.ModelUsage[k])
			} else {
				redUsage[sk] = cp.State.ModelUsage[k]
			}
		}
		cp.State.ModelUsage = redUsage
	}

	for i := range cp.State.Tools {
		cp.State.Tools[i].ID = layout.EnsureInternalToolCallIDSanitized(cp.State.Tools[i].ID)
		cp.State.Tools[i].Name = layout.RedactSensitive(cp.State.Tools[i].Name)
		cp.State.Tools[i].Target = layout.RedactSensitive(cp.State.Tools[i].Target)
	}
	if cp.State.MCP != nil {
		sanitizeNames := func(in []string) []string {
			if len(in) == 0 {
				return nil
			}
			seen := make(map[string]struct{}, len(in))
			out := make([]string, 0, len(in))
			for _, raw := range in {
				s := layout.RedactMCPServerName(raw)
				if s == "" || strings.EqualFold(s, "agent-hud") {
					continue
				}
				if _, dup := seen[s]; dup {
					continue
				}
				seen[s] = struct{}{}
				out = append(out, s)
			}
			return out
		}
		cp.State.MCP.UsedServers = sanitizeNames(cp.State.MCP.UsedServers)
		cp.State.MCP.ConfiguredServers = sanitizeNames(cp.State.MCP.ConfiguredServers)
	}
	if cp.State.Tasks != nil {
		for i := range cp.State.Tasks.Items {
			cp.State.Tasks.Items[i].Text = layout.RedactSensitive(cp.State.Tasks.Items[i].Text)
		}
	}
	if cp.State.Agents != nil {
		for i := range cp.State.Agents.Roles {
			cp.State.Agents.Roles[i] = layout.RedactSensitive(cp.State.Agents.Roles[i])
		}
		for i := range cp.State.Agents.Items {
			cp.State.Agents.Items[i].Role = layout.RedactSensitive(cp.State.Agents.Items[i].Role)
		}
	}
	if cp.State.Session != nil {
		cp.State.Session.Title = layout.RedactSensitive(cp.State.Session.Title)
		cp.State.Session.AccountEmailHash = ""
	}
	if cp.State.ContextDiagnostics != nil {
		redactContextDiagnostics(cp.State.ContextDiagnostics)
	}
	return cp
}

func redactContextDiagnostics(d *hud.ContextDiagnostics) {
	if d == nil {
		return
	}
	d.OverrideRaw = layout.RedactSensitive(d.OverrideRaw)
	if d.Evidence != nil {
		if strings.TrimSpace(d.Evidence.ModelID) != "" {
			d.Evidence.ModelID = layout.EnsureInternalModelSanitized(d.Evidence.ModelID, "model")
		}
		if strings.TrimSpace(d.Evidence.RolloutModel) != "" {
			d.Evidence.RolloutModel = layout.EnsureInternalModelSanitized(d.Evidence.RolloutModel, "model")
		}
		if strings.TrimSpace(d.Evidence.TranscriptModelFamily) != "" {
			san := layout.EnsureInternalModelSanitized(d.Evidence.TranscriptModelFamily, "model")
			d.Evidence.TranscriptModelFamily = hud.CanonicalAgyModelFamily(san)
		}
		if d.Evidence.Hints != nil {
			d.Evidence.Hints.AgyOverrideRaw = layout.RedactSensitive(d.Evidence.Hints.AgyOverrideRaw)
			d.Evidence.Hints.ClaudeVersion = layout.RedactText(d.Evidence.Hints.ClaudeVersion)
		}
	}
}
