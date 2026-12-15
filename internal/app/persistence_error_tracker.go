package app

import (
	"fmt"
	"strings"
	"sync"

	"github.com/FlameMida/agent-hud/internal/port"
)

const defaultMaxPersistenceErrors = 64

// PersistenceErrorTracker records bounded, concurrency-safe service-lifetime persistence errors
// so daemon shutdown receipts can verify zero dropped or failed writes.
type PersistenceErrorTracker struct {
	mu         sync.Mutex
	maxEntries int
	entries    []string
	hasAny     bool
}

var _ port.PersistenceErrorRecorder = (*PersistenceErrorTracker)(nil)

// NewPersistenceErrorTracker constructs a PersistenceErrorTracker capped at maxEntries.
func NewPersistenceErrorTracker(maxEntries int) *PersistenceErrorTracker {
	if maxEntries <= 0 {
		maxEntries = defaultMaxPersistenceErrors
	}
	return &PersistenceErrorTracker{
		maxEntries: maxEntries,
		entries:    make([]string, 0, min(maxEntries, 16)),
	}
}

// RecordPersistenceError records a stage-tagged persistence error when err is non-nil.
func (t *PersistenceErrorTracker) RecordPersistenceError(stage string, err error) {
	if t == nil || err == nil {
		return
	}
	msg := err.Error()
	if s := strings.TrimSpace(stage); s != "" {
		msg = fmt.Sprintf("%s: %s", s, msg)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hasAny = true
	if len(t.entries) < t.maxEntries {
		t.entries = append(t.entries, msg)
	}
}

// SnapshotErrors returns a fresh copy of all recorded errors (always non-nil).
func (t *PersistenceErrorTracker) SnapshotErrors() []string {
	if t == nil {
		return []string{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.entries) == 0 {
		return []string{}
	}
	out := make([]string, len(t.entries))
	copy(out, t.entries)
	return out
}

// HasErrors reports whether any persistence error has been recorded.
func (t *PersistenceErrorTracker) HasErrors() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.hasAny
}
