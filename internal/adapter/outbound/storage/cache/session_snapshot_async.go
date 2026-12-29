package cache

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

const asyncSessionQueueMaxKeys = 64

type asyncSessionEntry struct {
	key              string
	running          bool
	hasPending       bool
	lastSubmittedSeq uint64
	pendingSeq       uint64
	pendingSnap      port.SessionSnapshot
	pendingNow       time.Time
	lastTouch        time.Time
}

// AsyncSessionSnapshotStore wraps a SessionSnapshotStore with per-(host,sessionID) single-writer
// coalescing, monotonic sequence ordering, deep-copied snapshots, a 64-key bound, and FlushContext.
type AsyncSessionSnapshotStore struct {
	inner port.SessionSnapshotStore
	nowFn func() time.Time

	seqCounter atomic.Uint64

	mu        sync.Mutex
	closed    bool
	entries   map[string]*asyncSessionEntry
	inflight  int
	drainedCh chan struct{}
	recorder  port.PersistenceErrorRecorder
	firstErr  error
}

// NewAsyncSessionSnapshotStore creates an asynchronous single-writer wrapper over inner.
func NewAsyncSessionSnapshotStore(inner port.SessionSnapshotStore, nowFn func() time.Time) *AsyncSessionSnapshotStore {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &AsyncSessionSnapshotStore{
		inner:   inner,
		nowFn:   nowFn,
		entries: make(map[string]*asyncSessionEntry),
	}
}

// SetPersistenceErrorRecorder attaches a service-lifetime persistence error tracker.
func (a *AsyncSessionSnapshotStore) SetPersistenceErrorRecorder(rec port.PersistenceErrorRecorder) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.recorder = rec
	a.mu.Unlock()
}

func (a *AsyncSessionSnapshotStore) recordError(err error) {
	if a == nil || err == nil {
		return
	}
	a.mu.Lock()
	if a.firstErr == nil {
		a.firstErr = err
	}
	rec := a.recorder
	a.mu.Unlock()
	if rec != nil {
		rec.RecordPersistenceError("async_session_snapshot", err)
	}
}

// NextSeq returns a strictly increasing monotonic sequence number for ordered snapshot submission.
func (a *AsyncSessionSnapshotStore) NextSeq() uint64 {
	return a.seqCounter.Add(1)
}

// SaveIfChanged enqueues a deep copy of snap under a newly assigned monotonic sequence number.
func (a *AsyncSessionSnapshotStore) SaveIfChanged(snap port.SessionSnapshot, now time.Time) error {
	return a.SaveWithSeq(a.NextSeq(), snap, now)
}

// SaveWithSeq enqueues a deep copy of snap iff seq is strictly newer than the last accepted
// sequence for the same (hostID, sessionID). Older/stale sequences are silently ignored.
func (a *AsyncSessionSnapshotStore) SaveWithSeq(seq uint64, snap port.SessionSnapshot, now time.Time) error {
	if a == nil || a.inner == nil {
		return nil
	}
	if now.IsZero() {
		now = a.nowFn()
	}
	cp := cloneSessionSnapshot(snap)
	key := asyncSessionKey(cp.HostID, cp.SessionID)

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	ent, ok := a.entries[key]
	if !ok {
		if len(a.entries) >= asyncSessionQueueMaxKeys {
			a.evictOldestIdleLocked()
		}
		if len(a.entries) >= asyncSessionQueueMaxKeys {
			// All 64 slots are actively writing; drop non-critical snapshot rather than bounding-leak.
			a.mu.Unlock()
			return nil
		}
		ent = &asyncSessionEntry{key: key}
		a.entries[key] = ent
	}

	if seq > 0 && seq <= ent.lastSubmittedSeq {
		// Stale out-of-order sequence: must never overwrite newer accepted frame.
		a.mu.Unlock()
		return nil
	}
	if seq > 0 {
		ent.lastSubmittedSeq = seq
	}
	ent.pendingSeq = seq
	ent.pendingSnap = cp
	ent.pendingNow = now
	ent.hasPending = true
	ent.lastTouch = now

	shouldSpawn := false
	if !ent.running {
		ent.running = true
		if a.inflight == 0 {
			a.drainedCh = make(chan struct{})
		}
		a.inflight++
		shouldSpawn = true
	}
	a.mu.Unlock()

	if shouldSpawn {
		go a.drainKey(key, ent)
	}
	return nil
}

func (a *AsyncSessionSnapshotStore) drainKey(key string, ent *asyncSessionEntry) {
	for {
		a.mu.Lock()
		if !ent.hasPending {
			ent.running = false
			a.inflight--
			if a.inflight == 0 && a.drainedCh != nil {
				close(a.drainedCh)
				a.drainedCh = nil
			}
			// Keep key metadata while below cap to preserve lastSubmittedSeq against late stale arrivals;
			// eviction happens lazily when cap is reached.
			a.mu.Unlock()
			return
		}
		snap := ent.pendingSnap
		ts := ent.pendingNow
		ent.hasPending = false
		a.mu.Unlock()

		if sErr := a.inner.SaveIfChanged(snap, ts); sErr != nil {
			a.recordError(sErr)
		}
	}
}

func (a *AsyncSessionSnapshotStore) evictOldestIdleLocked() {
	var oldestKey string
	var oldestTime time.Time
	for k, e := range a.entries {
		if e.running || e.hasPending {
			continue
		}
		if oldestKey == "" || e.lastTouch.Before(oldestTime) {
			oldestKey = k
			oldestTime = e.lastTouch
		}
	}
	if oldestKey != "" {
		delete(a.entries, oldestKey)
	}
}

// FlushContext waits for all currently queued single-writer snapshot tasks to finish,
// bounded by ctx. Implements port.Flusher.
func (a *AsyncSessionSnapshotStore) FlushContext(ctx context.Context) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	ch := a.drainedCh
	errNow := a.firstErr
	a.mu.Unlock()
	if ch == nil {
		return errNow
	}
	select {
	case <-ch:
		a.mu.Lock()
		err := a.firstErr
		a.mu.Unlock()
		return err
	case <-ctx.Done():
		a.recordError(ctx.Err())
		return ctx.Err()
	}
}

// Close stops accepting new snapshots and flushes already-accepted work within ctx.
func (a *AsyncSessionSnapshotStore) Close(ctx context.Context) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	a.closed = true
	ch := a.drainedCh
	errNow := a.firstErr
	a.mu.Unlock()
	if ch == nil {
		return errNow
	}
	if ctx == nil {
		<-ch
		a.mu.Lock()
		err := a.firstErr
		a.mu.Unlock()
		return err
	}
	select {
	case <-ch:
		a.mu.Lock()
		err := a.firstErr
		a.mu.Unlock()
		return err
	case <-ctx.Done():
		a.recordError(ctx.Err())
		return ctx.Err()
	}
}

// LoadLatest delegates reads to the underlying store.
func (a *AsyncSessionSnapshotStore) LoadLatest(hostFilter, sessionID string) (port.SessionSnapshot, bool) {
	if a == nil || a.inner == nil {
		return port.SessionSnapshot{}, false
	}
	return a.inner.LoadLatest(hostFilter, sessionID)
}

// List delegates session listing to the underlying store.
func (a *AsyncSessionSnapshotStore) List(now time.Time) []port.SessionSnapshot {
	if a == nil || a.inner == nil {
		return nil
	}
	return a.inner.List(now)
}

// VerifyCWDDigest delegates constant-time HMAC verification to the underlying store when supported.
func (a *AsyncSessionSnapshotStore) VerifyCWDDigest(absCWD, digest string) bool {
	if a == nil || a.inner == nil {
		return false
	}
	if v, ok := a.inner.(port.SnapshotCWDVerifier); ok {
		return v.VerifyCWDDigest(absCWD, digest)
	}
	return false
}

// VerifyAgyConvRootDigest delegates strictly read-only constant-time HMAC verification to the
// underlying store when supported.
func (a *AsyncSessionSnapshotStore) VerifyAgyConvRootDigest(canonicalConvRoot, digest string) bool {
	if a == nil || a.inner == nil {
		return false
	}
	if v, ok := a.inner.(port.SnapshotAgyConvRootVerifier); ok {
		return v.VerifyAgyConvRootDigest(canonicalConvRoot, digest)
	}
	return false
}

func asyncSessionKey(hostID, sessionID string) string {
	h := strings.ToLower(strings.TrimSpace(hostID))
	if h == "" {
		h = "unknown"
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "default"
	}
	return h + "\x00" + sid
}

var (
	_ port.SessionSnapshotStore        = (*AsyncSessionSnapshotStore)(nil)
	_ port.SnapshotCWDVerifier         = (*AsyncSessionSnapshotStore)(nil)
	_ port.SnapshotAgyConvRootVerifier = (*AsyncSessionSnapshotStore)(nil)
	_ port.Flusher                     = (*AsyncSessionSnapshotStore)(nil)
)
