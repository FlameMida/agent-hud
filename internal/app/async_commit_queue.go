package app

import (
	"context"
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

func (q *AsyncCommitQueue) worker() {
	defer close(q.doneCh)
	for job := range q.ch {
		if q.svcCtx.Err() != nil {
			return
		}
		if job.fn == nil {
			continue
		}
		func() {
			defer func() { _ = recover() }()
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
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	select {
	case q.ch <- asyncCommitJob{key: key, fn: fn}:
		return true
	default:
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
		return nil
	}
	select {
	case <-q.doneCh:
		q.cancelFn()
		return nil
	case <-ctx.Done():
		q.cancelFn()
		return ctx.Err()
	}
}

var (
	_ port.AsyncCommitQueue = (*AsyncCommitQueue)(nil)
	_ port.Flusher          = (*AsyncCommitQueue)(nil)
)
