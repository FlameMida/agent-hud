package app

import (
	"context"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	// DefaultShutdownBudget is the unified <=450ms shutdown budget shared by MCP and Daemon.
	DefaultShutdownBudget = 450 * time.Millisecond

	shutdownSWRMaxBudget  = 50 * time.Millisecond
	shutdownQueueMaxBudget = 150 * time.Millisecond
	shutdownLedgerReserve = 150 * time.Millisecond
)

// FlusherFunc adapts a function to port.Flusher.
type FlusherFunc func(ctx context.Context) error

// FlushContext invokes f(ctx).
func (f FlusherFunc) FlushContext(ctx context.Context) error {
	if f == nil {
		return nil
	}
	return f(ctx)
}

// MultiFlusher drains a slice of flushers sequentially within a shared context deadline.
type MultiFlusher []port.Flusher

// FlushContext drains each non-nil flusher in order until ctx expires.
func (m MultiFlusher) FlushContext(ctx context.Context) error {
	var firstErr error
	for _, f := range m {
		if f == nil {
			continue
		}
		if ctx != nil && ctx.Err() != nil {
			if firstErr == nil {
				firstErr = ctx.Err()
			}
			return firstErr
		}
		if err := f.FlushContext(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// RunShutdownCoordinator executes the unified bounded shutdown sequence shared by MCP and Daemon:
//  1. Stop SWR background probes (<= 50ms)
//  2. Drain async commit queues & session snapshots (<= 150ms)
//  3. Flush lock-free CostLedger v2 with a fixed >= 150ms reserved budget
//
// It strictly NEVER waits on detached `agent-hud sync` child processes and always completes
// within totalBudget (default 450ms).
func RunShutdownCoordinator(
	totalBudget time.Duration,
	stopSWR port.Flusher,
	drainQueues port.Flusher,
	flushLedger port.Flusher,
	nowFn func() time.Time,
) {
	if totalBudget <= 0 {
		totalBudget = DefaultShutdownBudget
	}
	if nowFn == nil {
		nowFn = time.Now
	}

	reserve := shutdownLedgerReserve
	if reserve > totalBudget {
		reserve = totalBudget
	}

	clockStart := nowFn()
	realStart := time.Now()
	clockDeadline := clockStart.Add(totalBudget)
	realDeadline := realStart.Add(totalBudget)
	clockLedgerCutoff := clockDeadline.Add(-reserve)
	realLedgerCutoff := realDeadline.Add(-reserve)

	availBefore := func(cLimit, rLimit time.Time) time.Duration {
		ca := cLimit.Sub(nowFn())
		ra := rLimit.Sub(time.Now())
		if ra < ca {
			return ra
		}
		return ca
	}

	// Stage 1: Stop SWR background refreshes (<= 50ms, never encroaching on ledger reserve).
	if stopSWR != nil {
		b := availBefore(clockLedgerCutoff, realLedgerCutoff)
		if b > shutdownSWRMaxBudget {
			b = shutdownSWRMaxBudget
		}
		runBoundedFlusher(stopSWR, b)
	}

	// Stage 2: Drain async commit queues & session snapshots (<= 150ms, never encroaching on ledger reserve).
	if drainQueues != nil {
		b := availBefore(clockLedgerCutoff, realLedgerCutoff)
		if b > shutdownQueueMaxBudget {
			b = shutdownQueueMaxBudget
		}
		runBoundedFlusher(drainQueues, b)
	}

	// Stage 3: Flush CostLedger with the guaranteed reserved >= 150ms budget (bounded by totalBudget).
	if flushLedger != nil {
		b := availBefore(clockDeadline, realDeadline)
		runBoundedFlusher(flushLedger, b)
	}
}

func runBoundedFlusher(f port.Flusher, budget time.Duration) {
	if f == nil || budget <= 0 {
		return
	}
	stepCtx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		_ = f.FlushContext(stepCtx)
	}()

	select {
	case <-done:
	case <-stepCtx.Done():
	}
}
