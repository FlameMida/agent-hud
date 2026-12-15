package app

import (
	"context"
	"fmt"
	"sync"

	"github.com/FlameMida/agent-hud/internal/port"
)

const defaultAsyncCommitQueueCap = 64

type asyncCommitJob struct {
	key string
	fn  func(ctx context.Context)
}

// AsyncCommitQueue serializes non-blocking post-render persistence work (staging cache flushes,
// CostState/Outbox/Ledger commits, quota writes, background refreshes) in strict FIFO order
// under an independent service lifecycle context. It NEVER coalesces jobs across UTCDay,
// ConfigSeq, or SourceGen boundaries.
type AsyncCommitQueue struct {
	mu       sync.Mutex
	closed   bool
	ch       chan asyncCommitJob
	doneCh   chan struct{}
	svcCtx   context.Context
	cancelFn context.CancelFunc
	recorder port.PersistenceErrorRecorder
	firstErr error
}

// NewAsyncCommitQueue creates and starts an AsyncCommitQueue bound to the parent service ctx.
func NewAsyncCommitQueue(parentCtx context.Context, capacity int) *AsyncCommitQueue {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if capacity <= 0 {
		capacity = defaultAsyncCommitQueueCap
	}
	svcCtx, cancel := context.WithCancel(parentCtx)
	q := &AsyncCommitQueue{
		ch:       make(chan asyncCommitJob, capacity),
		doneCh:   make(chan struct{}),
		svcCtx:   svcCtx,
		cancelFn: cancel,
	}
	go q.worker()
	return q
}

// SetPersistenceErrorRecorder attaches a service-lifetime persistence error tracker.
func (q *AsyncCommitQueue) SetPersistenceErrorRecorder(rec port.PersistenceErrorRecorder) {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.recorder = rec
	q.mu.Unlock()
}

func (q *AsyncCommitQueue) recordFailure(err error) {
	if q == nil || err == nil {
		return
	}
	q.mu.Lock()
	if q.firstErr == nil {
		q.firstErr = err
	}
	rec := q.recorder
	q.mu.Unlock()
	if rec != nil {
		rec.RecordPersistenceError("async_commit_queue", err)
	}
}

func (q *AsyncCommitQueue) worker() {
	defer close(q.doneCh)
	for job := range q.ch {
		if q.svcCtx.Err() != nil {
			q.recordFailure(fmt.Errorf("job %q skipped: %w", job.key, q.svcCtx.Err()))
			return
		}
		if job.fn == nil {
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					q.recordFailure(fmt.Errorf("job %q panicked: %v", job.key, r))
				}
			}()
			job.fn(q.svcCtx)
		}()
	}
}

// Enqueue submits fn for asynchronous FIFO execution without ever blocking the caller.
// Returns false when the queue is closed or at capacity.
func (q *AsyncCommitQueue) Enqueue(key string, fn func(ctx context.Context)) bool {
	if q == nil || fn == nil {
		return false
	}
	q.mu.Lock()
	if q.closed {
		err := fmt.Errorf("queue closed; rejected job %q", key)
		if q.firstErr == nil {
			q.firstErr = err
		}
		rec := q.recorder
		q.mu.Unlock()
		if rec != nil {
			rec.RecordPersistenceError("async_commit_queue", err)
		}
		return false
	}
	select {
	case q.ch <- asyncCommitJob{key: key, fn: fn}:
		q.mu.Unlock()
		return true
	default:
		err := fmt.Errorf("queue full; rejected job %q", key)
		if q.firstErr == nil {
			q.firstErr = err
		}
		rec := q.recorder
		q.mu.Unlock()
		if rec != nil {
			rec.RecordPersistenceError("async_commit_queue", err)
		}
		return false
	}
}

// FlushContext stops accepting new enqueues and drains already-queued FIFO jobs up to ctx.Done().
func (q *AsyncCommitQueue) FlushContext(ctx context.Context) error {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.ch)
	}
	q.mu.Unlock()

	if ctx == nil {
		<-q.doneCh
		q.cancelFn()
		q.mu.Lock()
		err := q.firstErr
		q.mu.Unlock()
		return err
	}
	select {
	case <-q.doneCh:
		q.cancelFn()
		q.mu.Lock()
		err := q.firstErr
		q.mu.Unlock()
		return err
	case <-ctx.Done():
		q.cancelFn()
		q.recordFailure(ctx.Err())
		return ctx.Err()
	}
}

var (
	_ port.AsyncCommitQueue = (*AsyncCommitQueue)(nil)
	_ port.Flusher          = (*AsyncCommitQueue)(nil)
)
