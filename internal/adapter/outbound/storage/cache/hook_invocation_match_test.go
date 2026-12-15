package cache_test

import (
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestHookStoreCommitMatchedInvocationsBatch2To66ProtectsZeroAndSealsPermanentGap(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	makeCand := func(invNum int) port.InvocationMatchCandidate {
		return port.InvocationMatchCandidate{
			InvocationNum:  invNum,
			OutputTokens:   100,
			EffectiveGenMs: 1000,
			SpanMs:         1000,
			CompletedAtMs:  now.UnixMilli() + int64(invNum*1000),
		}
	}

	// Strategy A: Sequential one-by-one commits: 0, then 2..66 (1 permanently lost), then replay 1 + settled calls.
	storeSeq := cache.NewHookEventStore(t.TempDir())
	stSeq, err := storeSeq.CommitMatchedInvocations("agy", "sess-70", []port.InvocationMatchCandidate{makeCand(0)}, 0, now)
	if err != nil {
		t.Fatalf("seq commit 0: %v", err)
	}
	if stSeq.MatchedCount != 1 || stSeq.MatchedHighWatermark != 0 {
		t.Fatalf("invocationNum=0 not protected: count=%d wm=%d", stSeq.MatchedCount, stSeq.MatchedHighWatermark)
	}
	for inv := 2; inv <= 66; inv++ {
		stSeq, err = storeSeq.CommitMatchedInvocations("agy", "sess-70", []port.InvocationMatchCandidate{makeCand(inv)}, inv, now)
		if err != nil {
			t.Fatalf("seq commit %d: %v", inv, err)
		}
		if len(stSeq.MatchedOutOfOrder) > 64 {
			t.Fatalf("seq out-of-order set exceeded 64 at inv=%d: len=%d", inv, len(stSeq.MatchedOutOfOrder))
		}
	}
	// Replay permanently lost invocation 1 and already settled invocations 0, 2, 10, 66.
	stSeq, err = storeSeq.CommitMatchedInvocations("agy", "sess-70", []port.InvocationMatchCandidate{
		makeCand(1), makeCand(0), makeCand(2), makeCand(10), makeCand(66),
	}, 66, now)
	if err != nil {
		t.Fatalf("seq replay: %v", err)
	}

	// Strategy B: Commit 0, then SINGLE BATCH of 2..66 (65 items at once!), then replay 1 + settled calls.
	storeBatch := cache.NewHookEventStore(t.TempDir())
	stBatch, err := storeBatch.CommitMatchedInvocations("agy", "sess-70", []port.InvocationMatchCandidate{makeCand(0)}, 0, now)
	if err != nil {
		t.Fatalf("batch commit 0: %v", err)
	}
	batch2To66 := make([]port.InvocationMatchCandidate, 0, 65)
	for inv := 2; inv <= 66; inv++ {
		batch2To66 = append(batch2To66, makeCand(inv))
	}
	stBatch, err = storeBatch.CommitMatchedInvocations("agy", "sess-70", batch2To66, 66, now)
	if err != nil {
		t.Fatalf("batch commit 2..66: %v", err)
	}
	if len(stBatch.MatchedOutOfOrder) > 64 {
		t.Fatalf("batch out-of-order set exceeded 64: len=%d", len(stBatch.MatchedOutOfOrder))
	}
	// Replay permanently lost invocation 1 and already settled invocations.
	stBatch, err = storeBatch.CommitMatchedInvocations("agy", "sess-70", []port.InvocationMatchCandidate{
		makeCand(1), makeCand(0), makeCand(2), makeCand(10), makeCand(34), makeCand(66),
	}, 66, now)
	if err != nil {
		t.Fatalf("batch replay: %v", err)
	}

	// Both strategies MUST converge identically to exactly 66 matched invocations (NOT skipping 2..34!).
	for label, st := range map[string]port.HookSessionState{"seq": stSeq, "batch": stBatch} {
		if st.MatchedCount != 66 {
			t.Errorf("%s: MatchedCount = %d, want 66", label, st.MatchedCount)
		}
		if st.MatchedOutTokens != 6600 {
			t.Errorf("%s: MatchedOutTokens = %d, want 6600", label, st.MatchedOutTokens)
		}
		if st.MatchedGenMs != 66000 {
			t.Errorf("%s: MatchedGenMs = %d, want 66000", label, st.MatchedGenMs)
		}
		if st.MatchedHighWatermark != 66 {
			t.Errorf("%s: MatchedHighWatermark = %d, want 66", label, st.MatchedHighWatermark)
		}
		if len(st.MatchedOutOfOrder) > 64 {
			t.Errorf("%s: len(MatchedOutOfOrder) = %d, want <= 64", label, len(st.MatchedOutOfOrder))
		}
	}

	// Step-range matching [S_k, S_{k+1}) + open-upper-bound time guard [StartedAtMs-1000, EndedAtMs+5000]
	// rejects ambiguous multi-step intervals, out-of-window steps, and errored invocations.
	invWindows := []hud.AgyInvocationWindow{
		{InvocationNum: 0, InitialNumSteps: 0, StartedAtMs: 10_000, EndedAtMs: 14_000},                 // [0, 3) -> step 1 unique match!
		{InvocationNum: 1, InitialNumSteps: 3, StartedAtMs: 20_000, EndedAtMs: 25_000},                 // [3, 6) -> steps 3 & 4 ambiguous -> discard!
		{InvocationNum: 2, InitialNumSteps: 6, StartedAtMs: 30_000, EndedAtMs: 32_000, HasError: true}, // errored -> discard!
		{InvocationNum: 3, InitialNumSteps: 8, StartedAtMs: 40_000, EndedAtMs: 44_000},                 // open upper bound >= 8 -> time guard [39000, 49000]
	}
	steps := []hud.AgyStepObservation{
		{StepIndex: 1, HasStepIndex: true, OutputTokens: 400, TimestampMs: 13_500},
		{StepIndex: 3, HasStepIndex: true, OutputTokens: 200, TimestampMs: 21_000},
		{StepIndex: 4, HasStepIndex: true, OutputTokens: 250, TimestampMs: 24_000},
		{StepIndex: 6, HasStepIndex: true, OutputTokens: 300, TimestampMs: 31_000},
		{StepIndex: 8, HasStepIndex: true, OutputTokens: 500, TimestampMs: 43_000},  // inside [39000, 49000] -> unique match!
		{StepIndex: 9, HasStepIndex: true, OutputTokens: 999, TimestampMs: 60_000},  // outside [39000, 49000] (late/subagent) -> excluded!
		{StepIndex: 10, HasStepIndex: true, OutputTokens: 888, TimestampMs: 35_000}, // before 39000 -> excluded!
	}

	matched := hud.MatchAgyInvocationSteps(invWindows, steps)
	if len(matched) != 2 {
		t.Fatalf("MatchAgyInvocationSteps returned %d matches (%+v), want 2 (inv 0 and inv 3)", len(matched), matched)
	}
	if matched[0].InvocationNum != 0 || matched[0].OutputTokens != 400 || matched[0].EffectiveGenMs != 4000 {
		t.Errorf("match[0] = %+v, want inv=0 out=400 genMs=4000", matched[0])
	}
	if matched[1].InvocationNum != 3 || matched[1].OutputTokens != 500 || matched[1].EffectiveGenMs != 4000 {
		t.Errorf("match[1] = %+v, want inv=3 out=500 genMs=4000", matched[1])
	}
}
