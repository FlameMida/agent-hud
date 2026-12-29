package cache

import (
	"context"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

type stagingKey struct {
	bucket string
	key    string
}

type stagingEntry struct {
	data     []byte
	modTime  time.Time
	commitFn func(ctx context.Context) error
}

// StagingCacheStore provides a request-scoped read-through cache view that buffers all
// WriteAtomic calls in memory (zero disk writes, zero .last-prune updates) until Commit is invoked.
type StagingCacheStore struct {
	base   port.CacheStore
	mu     sync.RWMutex
	staged map[stagingKey]stagingEntry
	order  []stagingKey
}

// NewStagingCacheStore wraps base with an isolated in-memory write staging buffer.
func NewStagingCacheStore(base port.CacheStore) *StagingCacheStore {
	return &StagingCacheStore{
		base:   base,
		staged: make(map[stagingKey]stagingEntry),
	}
}

// Read checks the in-memory staged buffer first, then falls through to base without any writes.
func (s *StagingCacheStore) Read(bucket, key string) ([]byte, time.Time, bool) {
	if s == nil {
		return nil, time.Time{}, false
	}
	k := stagingKey{bucket: bucket, key: key}
	s.mu.RLock()
	if ent, ok := s.staged[k]; ok {
		cp := append([]byte(nil), ent.data...)
		mt := ent.modTime
		s.mu.RUnlock()
		return cp, mt, true
	}
	s.mu.RUnlock()
	if s.base == nil {
		return nil, time.Time{}, false
	}
	return s.base.Read(bucket, key)
}

// ReadBounded checks staged entries first with pre-copy maxBytes enforcement, then delegates
// to an underlying port.BoundedCacheStore (failing closed if base is not bounded).
func (s *StagingCacheStore) ReadBounded(bucket, key string, maxBytes int64) port.BoundedReadResult {
	if s == nil || maxBytes <= 0 {
		return port.BoundedReadResult{}
	}
	k := stagingKey{bucket: bucket, key: key}
	s.mu.RLock()
	if ent, ok := s.staged[k]; ok {
		if int64(len(ent.data)) > maxBytes {
			s.mu.RUnlock()
			return port.BoundedReadResult{Oversized: true}
		}
		cp := make([]byte, len(ent.data))
		copy(cp, ent.data)
		mt := ent.modTime
		s.mu.RUnlock()
		return port.BoundedReadResult{
			Data:       cp,
			ModTime:    mt,
			BytesRead:  int64(len(cp)),
			AllocBytes: int64(cap(cp)),
			Found:      true,
		}
	}
	s.mu.RUnlock()
	if bs, ok := s.base.(port.BoundedCacheStore); ok {
		return bs.ReadBounded(bucket, key, maxBytes)
	}
	return port.BoundedReadResult{}
}

// WriteAtomic buffers a defensive copy of data in memory with zero disk side effects.
func (s *StagingCacheStore) WriteAtomic(bucket, key string, data []byte) error {
	if s == nil {
		return nil
	}
	k := stagingKey{bucket: bucket, key: key}
	cp := append([]byte(nil), data...)
	s.mu.Lock()
	if s.staged == nil {
		s.staged = make(map[stagingKey]stagingEntry)
	}
	if _, exists := s.staged[k]; !exists {
		s.order = append(s.order, k)
	}
	s.staged[k] = stagingEntry{
		data:    cp,
		modTime: time.Now(),
	}
	s.mu.Unlock()
	return nil
}

// StageConditional buffers previewBytes in memory for read-your-writes while deferring
// final verification and atomic persistence to commitFn during Commit.
func (s *StagingCacheStore) StageConditional(bucket, key string, previewBytes []byte, commitFn func(ctx context.Context) error) {
	if s == nil {
		return
	}
	k := stagingKey{bucket: bucket, key: key}
	cp := append([]byte(nil), previewBytes...)
	s.mu.Lock()
	if s.staged == nil {
		s.staged = make(map[stagingKey]stagingEntry)
	}
	if _, exists := s.staged[k]; !exists {
		s.order = append(s.order, k)
	}
	s.staged[k] = stagingEntry{
		data:     cp,
		modTime:  time.Now(),
		commitFn: commitFn,
	}
	s.mu.Unlock()
}

// PruneOlderThan is a strict no-op during staged execution.
func (s *StagingCacheStore) PruneOlderThan(time.Duration) error {
	return nil
}

// StagedCount returns the number of unique buffered write entries pending Commit.
func (s *StagingCacheStore) StagedCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.staged)
}

// Commit flushes all buffered writes to the underlying base CacheStore in deterministic order.
func (s *StagingCacheStore) Commit(ctx context.Context) error {
	if s == nil || s.base == nil {
		return nil
	}
	type item struct {
		k        stagingKey
		data     []byte
		commitFn func(ctx context.Context) error
	}
	s.mu.RLock()
	items := make([]item, 0, len(s.order))
	for _, k := range s.order {
		if ent, ok := s.staged[k]; ok {
			items = append(items, item{
				k:        k,
				data:     append([]byte(nil), ent.data...),
				commitFn: ent.commitFn,
			})
		}
	}
	s.mu.RUnlock()

	for _, it := range items {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if it.commitFn != nil {
			if err := it.commitFn(ctx); err != nil {
				return err
			}
			continue
		}
		if err := s.base.WriteAtomic(it.k.bucket, it.k.key, it.data); err != nil {
			return err
		}
	}
	return nil
}

// ReadOnlyCacheStore wraps a CacheStore with strict zero-disk-write enforcement for Inspect/Doctor.
type ReadOnlyCacheStore struct {
	base port.CacheStore
}

// NewReadOnlyCacheStore constructs a strictly read-only CacheStore wrapper.
func NewReadOnlyCacheStore(base port.CacheStore) *ReadOnlyCacheStore {
	return &ReadOnlyCacheStore{base: base}
}

// Read delegates directly to the underlying store without performing any writes or pruning.
func (r *ReadOnlyCacheStore) Read(bucket, key string) ([]byte, time.Time, bool) {
	if r == nil || r.base == nil {
		return nil, time.Time{}, false
	}
	return r.base.Read(bucket, key)
}

// ReadBounded delegates directly to an underlying port.BoundedCacheStore (failing closed otherwise).
func (r *ReadOnlyCacheStore) ReadBounded(bucket, key string, maxBytes int64) port.BoundedReadResult {
	if r == nil || r.base == nil || maxBytes <= 0 {
		return port.BoundedReadResult{}
	}
	if bs, ok := r.base.(port.BoundedCacheStore); ok {
		return bs.ReadBounded(bucket, key, maxBytes)
	}
	return port.BoundedReadResult{}
}

// WriteAtomic is a strict no-op returning nil with zero disk writes or .last-prune mutations.
func (r *ReadOnlyCacheStore) WriteAtomic(string, string, []byte) error {
	return nil
}

// PruneOlderThan is a strict no-op returning nil.
func (r *ReadOnlyCacheStore) PruneOlderThan(time.Duration) error {
	return nil
}

// IsReadOnly always returns true.
func (r *ReadOnlyCacheStore) IsReadOnly() bool {
	return true
}

var (
	_ port.StagingCacheStore            = (*StagingCacheStore)(nil)
	_ port.ConditionalStagingCacheStore = (*StagingCacheStore)(nil)
	_ port.BoundedCacheStore            = (*StagingCacheStore)(nil)
	_ port.ReadOnlyCacheStore           = (*ReadOnlyCacheStore)(nil)
	_ port.BoundedCacheStore            = (*ReadOnlyCacheStore)(nil)
)
