package app_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/app"
)

func TestRunShutdownCoordinatorWithResultAndPersistenceErrorTracker(t *testing.T) {
	// Bounded, concurrency-safe PersistenceErrorTracker.
	tracker := app.NewPersistenceErrorTracker(5)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			tracker.RecordPersistenceError("stage", fmt.Errorf("err-%d", n))
		}(i)
	}
	wg.Wait()
	if !tracker.HasErrors() {
		t.Fatalf("expected HasErrors=true")
	}
	snap := tracker.SnapshotErrors()
	if len(snap) != 5 {
		t.Fatalf("expected bounded snapshot len=5, got %d (%v)", len(snap), snap)
	}
	tracker.RecordPersistenceError("ignored", nil)
	if len(tracker.SnapshotErrors()) != 5 {
		t.Fatalf("nil error must not alter snapshot")
	}

	// Normal healthy shutdown completes within 450ms with OK=true.
	repOK := app.RunShutdownCoordinatorWithResult(
		app.DefaultShutdownBudget,
		app.FlusherFunc(func(context.Context) error { return nil }),
		app.FlusherFunc(func(context.Context) error { return nil }),
		app.FlusherFunc(func(context.Context) error { return nil }),
		time.Now,
	)
	if !repOK.OK || repOK.TimedOut || repOK.Panicked || len(repOK.Errors) != 0 {
		t.Fatalf("expected OK shutdown report, got %+v", repOK)
	}

	// Stage error propagates to report.OK=false.
	repErr := app.RunShutdownCoordinatorWithResult(
		200*time.Millisecond,
		nil,
		app.FlusherFunc(func(context.Context) error { return errors.New("queue disk full") }),
		nil,
		time.Now,
	)
	if repErr.OK || len(repErr.Errors) == 0 {
		t.Fatalf("expected failed report on stage error, got %+v", repErr)
	}

	// Real AsyncCommitQueue rejection & task panic recorded and returned via FlushContext.
	qTracker := app.NewPersistenceErrorTracker(16)
	q := app.NewAsyncCommitQueue(context.Background(), 1)
	q.SetPersistenceErrorRecorder(qTracker)
	block := make(chan struct{})
	started := make(chan struct{})
	q.Enqueue("k1", func(context.Context) {
		close(started)
		<-block
	})
	<-started
	q.Enqueue("k2", func(context.Context) {
		panic("boom-commit")
	})
	if ok := q.Enqueue("k3-drop", func(context.Context) {}); ok {
		t.Fatalf("expected full queue to reject k3-drop")
	}
	close(block)
	fErr := q.FlushContext(context.Background())
	if fErr == nil {
		t.Fatalf("expected FlushContext to surface rejection/panic error")
	}
	if !qTracker.HasErrors() || len(qTracker.SnapshotErrors()) < 2 {
		t.Fatalf("expected rejection and panic recorded in tracker, got %v", qTracker.SnapshotErrors())
	}

	// Timeout propagation.
	qSlow := app.NewAsyncCommitQueue(context.Background(), 1)
	qSlow.Enqueue("slow", func(context.Context) { time.Sleep(250 * time.Millisecond) })
	repTO := app.RunShutdownCoordinatorWithResult(180*time.Millisecond, nil, qSlow, nil, time.Now)
	if repTO.OK || !repTO.TimedOut {
		t.Fatalf("expected TimedOut report, got %+v", repTO)
	}
}
