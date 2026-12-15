package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	// DefaultShutdownBudget is the unified <=450ms shutdown budget shared by MCP and Daemon.
	DefaultShutdownBudget = 450 * time.Millisecond

	shutdownSWRMaxBudget   = 50 * time.Millisecond
	shutdownQueueMaxBudget = 150 * time.Millisecond
	shutdownLedgerReserve  = 150 * time.Millisecond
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

// ShutdownStageReport records the outcome of a single bounded shutdown coordinator stage.
type ShutdownStageReport struct {
	Stage    string `json:"stage"`
	OK       bool   `json:"ok"`
	TimedOut bool   `json:"timedOut"`
	Panicked bool   `json:"panicked"`
	Error    string `json:"error,omitempty"`
}

// ShutdownReport summarizes the complete bounded shutdown coordinator execution.
type ShutdownReport struct {
	OK       bool                  `json:"ok"`
	TimedOut bool                  `json:"timedOut"`
	Panicked bool                  `json:"panicked"`
	Stages   []ShutdownStageReport `json:"stages"`
	Errors   []string              `json:"errors"`
}

// RunShutdownCoordinatorWithResult executes the unified bounded shutdown sequence shared by MCP and Daemon:
//  1. Stop SWR background probes (<= 50ms)
//  2. Drain async commit queues & session snapshots (<= 150ms)
//  3. Flush lock-free CostLedger v2 with a fixed >= 150ms reserved budget
//
// It returns structured per-stage status for shutdown receipt verification.
func RunShutdownCoordinatorWithResult(
	totalBudget time.Duration,
	stopSWR port.Flusher,
	drainQueues port.Flusher,
	flushLedger port.Flusher,
	nowFn func() time.Time,
) ShutdownReport {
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

	report := ShutdownReport{
		OK:     true,
		Stages: make([]ShutdownStageReport, 0, 3),
		Errors: []string{},
	}
	recordStage := func(sr ShutdownStageReport) {
		report.Stages = append(report.Stages, sr)
		if !sr.OK {
			report.OK = false
			if sr.Error != "" {
				report.Errors = append(report.Errors, fmt.Sprintf("%s: %s", sr.Stage, sr.Error))
			} else {
				report.Errors = append(report.Errors, sr.Stage+": failed")
			}
		}
		if sr.TimedOut {
			report.TimedOut = true
		}
		if sr.Panicked {
			report.Panicked = true
		}
	}

	// Stage 1: Stop SWR background refreshes (<= 50ms, never encroaching on ledger reserve).
	if stopSWR != nil {
		b := availBefore(clockLedgerCutoff, realLedgerCutoff)
		if b > shutdownSWRMaxBudget {
			b = shutdownSWRMaxBudget
		}
		recordStage(runBoundedFlusherWithResult("stopSWR", stopSWR, b))
	}

	// Stage 2: Drain async commit queues & session snapshots.
	// Keeps <=150ms cap under DefaultShutdownBudget (450ms for MCP/idle), while allowing explicit
	// uninstall callers supplying a larger totalBudget to finish bounded flushes without flakiness.
	queueMax := shutdownQueueMaxBudget
	if totalBudget > DefaultShutdownBudget {
		if expanded := totalBudget - reserve - shutdownSWRMaxBudget; expanded > queueMax {
			queueMax = expanded
		}
	}
	if drainQueues != nil {
		b := availBefore(clockLedgerCutoff, realLedgerCutoff)
		if b > queueMax {
			b = queueMax
		}
		recordStage(runBoundedFlusherWithResult("drainQueues", drainQueues, b))
	}

	// Stage 3: Flush CostLedger with the guaranteed reserved >= 150ms budget (bounded by totalBudget).
	if flushLedger != nil {
		b := availBefore(clockDeadline, realDeadline)
		recordStage(runBoundedFlusherWithResult("flushLedger", flushLedger, b))
	}

	return report
}

// RunShutdownCoordinator executes the unified bounded shutdown sequence shared by MCP and Daemon.
// It strictly NEVER waits on detached `agent-hud sync` child processes and always completes
// within totalBudget (default 450ms).
func RunShutdownCoordinator(
	totalBudget time.Duration,
	stopSWR port.Flusher,
	drainQueues port.Flusher,
	flushLedger port.Flusher,
	nowFn func() time.Time,
) {
	_ = RunShutdownCoordinatorWithResult(totalBudget, stopSWR, drainQueues, flushLedger, nowFn)
}

func runBoundedFlusherWithResult(stage string, f port.Flusher, budget time.Duration) ShutdownStageReport {
	if f == nil {
		return ShutdownStageReport{Stage: stage, OK: true}
	}
	if budget <= 0 {
		return ShutdownStageReport{
			Stage:    stage,
			OK:       false,
			TimedOut: true,
			Error:    "shutdown stage budget exhausted",
		}
	}
	stepCtx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	type outcome struct {
		err      error
		panicked bool
	}
	done := make(chan outcome, 1)
	go func() {
		var out outcome
		defer func() {
			if r := recover(); r != nil {
				out.panicked = true
				out.err = fmt.Errorf("panic: %v", r)
			}
			done <- out
		}()
		out.err = f.FlushContext(stepCtx)
	}()

	select {
	case out := <-done:
		if out.panicked {
			return ShutdownStageReport{
				Stage:    stage,
				OK:       false,
				Panicked: true,
				Error:    out.err.Error(),
			}
		}
		if out.err != nil {
			timedOut := errors.Is(out.err, context.DeadlineExceeded)
			return ShutdownStageReport{
				Stage:    stage,
				OK:       false,
				TimedOut: timedOut,
				Error:    out.err.Error(),
			}
		}
		return ShutdownStageReport{Stage: stage, OK: true}
	case <-stepCtx.Done():
		return ShutdownStageReport{
			Stage:    stage,
			OK:       false,
			TimedOut: true,
			Error:    stepCtx.Err().Error(),
		}
	}
}
