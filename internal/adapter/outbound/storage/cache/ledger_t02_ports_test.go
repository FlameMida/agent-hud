package cache_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestLedgerSessionScopedPersistedPrefixOldRootAndChannelRejection(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	day := "2026-12-20"

	// (1) Cross-session same CommitID "c1" MUST NOT cause session A's rejected "c1" to be falsely acked!
	t.Run("CrossSessionSameCommitIDNotFalselyAcked", func(t *testing.T) {
		for _, archived := range []bool{false, true} {
			name := "active"
			if archived {
				name = "archived"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				verifier := &stubPolicyVerifier{}
				verifier.Set("global", "H1")

				if archived {
					seed := map[string]any{
						"schemaVersion": 2,
						"lastWriteUnix": now.Unix() - 10,
						"nextConfigSeq": 1,
						"configLineage": map[string]any{
							"global": map[string]any{"lastSeq": 1, "currentFileHash": "H1"},
						},
						"days": map[string]map[string]int64{
							day: {"_overflow": 2_000_000_000},
						},
						"archivedSessionWatermarks": map[string]any{
							"claude:sess-B": map[string]any{
								"totalNano":           1_000_000_000,
								"updatedAtUnix":       now.Unix() - 10,
								"retainedDaysNano":    map[string]int64{day: 1_000_000_000},
								"configDomainKey":     "global",
								"configSeq":           1,
								"lastAppliedCommitId": "c1",
								"appliedCommitIds":    []string{"c1"},
							},
							"claude:sess-A": map[string]any{
								"totalNano":           1_000_000_000,
								"updatedAtUnix":       now.Unix() - 10,
								"retainedDaysNano":    map[string]int64{day: 1_000_000_000},
								"configDomainKey":     "global",
								"configSeq":           1,
								"lastAppliedCommitId": "c0",
								"appliedCommitIds":    []string{"c0"},
							},
						},
					}
					b, _ := json.Marshal(seed)
					if err := os.WriteFile(filepath.Join(dir, "daily-cost-v2.json"), b, 0o600); err != nil {
						t.Fatal(err)
					}
				} else {
					seedLedger := cache.NewCostLedger(dir)
					seedLedger.SetPolicyVerifier(verifier)
					_, _, _, err := seedLedger.ApplyOutboxBatch([]port.LedgerOutboxCommit{
						{
							CommitID: "c1", SessionID: "claude:sess-B", UTCDay: day,
							TotalNano: 1_000_000_000, TrustTier: 3, SourceGen: 1,
							ConfigDomainKey: "global", ConfigFileHash: "H1", ForceFlush: true,
						},
						{
							CommitID: "c0", SessionID: "claude:sess-A", UTCDay: day,
							TotalNano: 1_000_000_000, TrustTier: 3, SourceGen: 1,
							ConfigDomainKey: "global", ConfigFileHash: "H1", ForceFlush: true,
						},
					}, now)
					if err != nil {
						t.Fatal(err)
					}
				}

				l := cache.NewCostLedger(dir)
				l.SetPolicyVerifier(verifier)
				// Flip config hash H1 -> H2 right before disk write in FlushWithContext!
				l.SetTestBeforeDiskWriteHook(func() {
					verifier.Set("global", "H2")
				})

				acked, _, _, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
					CommitID: "c1", PrevCommitID: "c0", SessionID: "claude:sess-A", UTCDay: day,
					TotalNano: 2_000_000_000, TrustTier: 3, SourceGen: 1,
					ConfigDomainKey: "global", ConfigFileHash: "H1", ForceFlush: true,
				}}, now.Add(time.Second))
				if err != nil {
					t.Fatal(err)
				}
				// Session A's "c1" was rejected on disk under H2; it MUST NOT inherit Session B's persisted "c1"!
				if len(acked) != 0 {
					t.Fatalf("session A commit c1 was falsely acked via session B's c1: acked=%v", acked)
				}
			})
		}
	})

	// (2) Over-window old root anti-regression (R8-03)
	t.Run("OverWindowOldRootRejectedWithoutRegression", func(t *testing.T) {
		for _, archived := range []bool{false, true} {
			name := "active"
			if archived {
				name = "archived"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				sid := "claude:old-root"

				// P is long-lived in-memory with un-flushed old root c1 ($10)
				p := cache.NewCostLedger(dir)
				p.SetInMemoryHotPath(true)
				_, _, _, err := p.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
					CommitID: "c1", PrevCommitID: "", SessionID: sid, UTCDay: day,
					TotalNano: 10_000_000_000, TrustTier: 3, SourceGen: 1,
				}}, now)
				if err != nil {
					t.Fatal(err)
				}

				// Q persists c1..c65 including a legitimate downward revision to $4 at c65!
				q := cache.NewCostLedger(dir)
				batch := make([]port.LedgerOutboxCommit, 0, 65)
				prev := ""
				for i := 1; i <= 65; i++ {
					cid := fmt.Sprintf("c%d", i)
					nano := int64(10_000_000_000)
					sg := uint64(1)
					if i == 65 {
						nano = 4_000_000_000
						sg = 2
					}
					batch = append(batch, port.LedgerOutboxCommit{
						CommitID: cid, PrevCommitID: prev, SessionID: sid, UTCDay: day,
						TotalNano: nano, TrustTier: 3, SourceGen: sg, ForceFlush: i == 65,
					})
					prev = cid
				}
				ackedQ, todayQ, _, err := q.ApplyOutboxBatch(batch, now.Add(time.Second))
				if err != nil || len(ackedQ) != 65 {
					t.Fatalf("Q batch failed: len=%d err=%v", len(ackedQ), err)
				}
				if math.Abs(todayQ-4.0) > 1e-6 {
					t.Fatalf("Q today=%.4f, want 4.0", todayQ)
				}

				if archived {
					// Move session into archivedSessionWatermarks on disk preserving exact state at c65
					v2Path := filepath.Join(dir, "daily-cost-v2.json")
					raw, err := os.ReadFile(v2Path)
					if err != nil {
						t.Fatal(err)
					}
					var doc map[string]any
					if err := json.Unmarshal(raw, &doc); err != nil {
						t.Fatal(err)
					}
					sessions := doc["sessions"].(map[string]any)
					srec := sessions[sid].(map[string]any)
					delete(sessions, sid)
					doc["archivedSessionWatermarks"] = map[string]any{
						sid: map[string]any{
							"totalNano":           srec["totalNano"],
							"updatedAtUnix":       srec["updatedAtUnix"],
							"retainedDaysNano":    map[string]int64{day: 4_000_000_000},
							"trustTier":           srec["trustTier"],
							"sourceGen":           srec["sourceGen"],
							"lastAppliedCommitId": "c65",
							"appliedCommitIds":    srec["appliedCommitIds"],
						},
					}
					daysMap := doc["days"].(map[string]any)
					dayEntry := daysMap[day].(map[string]any)
					delete(dayEntry, sid)
					dayEntry["_overflow"] = int64(4_000_000_000)
					nb, _ := json.Marshal(doc)
					if err := os.WriteFile(v2Path, nb, 0o600); err != nil {
						t.Fatal(err)
					}
				}

				// Now P flushes its old root [c1(prev="", $10)] -> MUST be rejected (c1 evicted from 64-window, head is c65)!
				if err := p.FlushWithContext(context.Background(), now.Add(2*time.Second)); err != nil {
					t.Fatal(err)
				}

				fresh := cache.NewCostLedger(dir)
				todayAfter, _, _ := fresh.Summarize(now.Add(2 * time.Second))
				if math.Abs(todayAfter-4.0) > 1e-6 {
					t.Fatalf("old root c1 regressed TotalNano from $4.00 to $%.4f!", todayAfter)
				}

				// Subsequent c66(prev="c65", $5) MUST succeed!
				acked66, today66, _, err := fresh.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
					CommitID: "c66", PrevCommitID: "c65", SessionID: sid, UTCDay: day,
					TotalNano: 5_000_000_000, TrustTier: 3, SourceGen: 2, ForceFlush: true,
				}}, now.Add(3*time.Second))
				if err != nil || len(acked66) != 1 || acked66[0] != "c66" {
					t.Fatalf("c66 after old-root rejection failed: acked=%v err=%v", acked66, err)
				}
				if math.Abs(today66-5.0) > 1e-6 {
					t.Fatalf("today66=%.4f, want 5.0", today66)
				}
			})
		}
	})

	// (3) 64/65-commit over-idempotency-window restart replay (R7-03)
	t.Run("Over64WindowIdempotentRestartReplay", func(t *testing.T) {
		dir := t.TempDir()
		sid := "claude:replay-65"
		l1 := cache.NewCostLedger(dir)
		acked0, _, _, err := l1.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID: "c0", SessionID: sid, UTCDay: day, TotalNano: 1_000_000_000, TrustTier: 3, SourceGen: 1, ForceFlush: true,
		}}, now)
		if err != nil || len(acked0) != 1 {
			t.Fatalf("c0: %v %v", acked0, err)
		}

		// Build c1..c65 chained to c0 and flush them all
		batch65 := make([]port.LedgerOutboxCommit, 0, 65)
		prev := "c0"
		for i := 1; i <= 65; i++ {
			cid := fmt.Sprintf("c%d", i)
			batch65 = append(batch65, port.LedgerOutboxCommit{
				CommitID: cid, PrevCommitID: prev, SessionID: sid, UTCDay: day,
				TotalNano: int64(1+i) * 1_000_000_000, TrustTier: 3, SourceGen: 1, ForceFlush: i == 65,
			})
			prev = cid
		}
		acked65, _, _, err := l1.ApplyOutboxBatch(batch65, now.Add(time.Second))
		if err != nil || len(acked65) != 65 {
			t.Fatalf("initial c1..c65 failed: len=%d err=%v", len(acked65), err)
		}

		// Restart: CostState never acked c1..c65 and now replays [c1..c65, c66]
		l2 := cache.NewCostLedger(dir)
		replayBatch := append(append([]port.LedgerOutboxCommit(nil), batch65...), port.LedgerOutboxCommit{
			CommitID: "c66", PrevCommitID: "c65", SessionID: sid, UTCDay: day,
			TotalNano: 67_000_000_000, TrustTier: 3, SourceGen: 1, ForceFlush: true,
		})
		ackedAll, todayUSD, _, err := l2.ApplyOutboxBatch(replayBatch, now.Add(2*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if len(ackedAll) != 66 {
			t.Fatalf("expected all 66 commits [c1..c66] acked on over-window idempotent replay, got %d", len(ackedAll))
		}
		if math.Abs(todayUSD-67.0) > 1e-6 {
			t.Fatalf("expected todayUSD=67.0 (zero double-counting), got %.4f", todayUSD)
		}

		// Orphan batch still rejected!
		ackedOrphan, _, _, _ := l2.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID: "orphan-1", PrevCommitID: "missing-prev", SessionID: sid, UTCDay: day,
			TotalNano: 99_000_000_000, TrustTier: 3, SourceGen: 1,
		}}, now.Add(3*time.Second))
		if len(ackedOrphan) != 0 {
			t.Fatalf("orphan batch MUST be rejected, got acked=%v", ackedOrphan)
		}
	})

	// (4) Direct port channel conflict anti-deadlock (R8-05)
	t.Run("DirectPortChannelConflictNoDeadlock", func(t *testing.T) {
		for _, archived := range []bool{false, true} {
			name := "active"
			if archived {
				name = "archived"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				sid := "claude:chan-conflict"
				if archived {
					seed := map[string]any{
						"schemaVersion": 2,
						"lastWriteUnix": now.Unix() - 10,
						"days":          map[string]map[string]int64{day: {"_overflow": 1_000_000_000}},
						"archivedSessionWatermarks": map[string]any{
							sid: map[string]any{
								"totalNano":           1_000_000_000,
								"updatedAtUnix":       now.Unix() - 10,
								"retainedDaysNano":    map[string]int64{day: 1_000_000_000},
								"boundChannelHost":    "relay-a",
								"lastAppliedCommitId": "c0",
								"appliedCommitIds":    []string{"c0"},
							},
						},
					}
					b, _ := json.Marshal(seed)
					if err := os.WriteFile(filepath.Join(dir, "daily-cost-v2.json"), b, 0o600); err != nil {
						t.Fatal(err)
					}
				} else {
					l0 := cache.NewCostLedger(dir)
					_, _, _, err := l0.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
						CommitID: "c0", SessionID: sid, UTCDay: day, TotalNano: 1_000_000_000,
						TrustTier: 4, SourceGen: 1, BoundChannelHost: "relay-a", ForceFlush: true,
					}}, now)
					if err != nil {
						t.Fatal(err)
					}
				}

				l := cache.NewCostLedger(dir)
				acked, todayUSD, _, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{
					{
						CommitID: "c1", PrevCommitID: "c0", SessionID: sid, UTCDay: day,
						TotalNano: 9_000_000_000, TrustTier: 4, SourceGen: 1, BoundChannelHost: "relay-b",
					},
					{
						CommitID: "c2", PrevCommitID: "c1", SessionID: sid, UTCDay: day,
						TotalNano: 2_000_000_000, TrustTier: 4, SourceGen: 1, BoundChannelHost: "relay-a", ForceFlush: true,
					},
				}, now.Add(time.Second))
				if err != nil {
					t.Fatal(err)
				}
				if len(acked) != 2 || acked[0] != "c1" || acked[1] != "c2" {
					t.Fatalf("channel conflict deadlocked c2! expected [c1 c2], got %v", acked)
				}
				if math.Abs(todayUSD-2.0) > 1e-6 {
					t.Fatalf("expected todayUSD=2.0 (c1 zero-spend checkpoint + c2 applied), got %.4f", todayUSD)
				}
			})
		}
	})

	// (5) Preview isolation & concurrent -race safety (R11-07)
	t.Run("PreviewDeepCopyAndConcurrentRaceIsolation", func(t *testing.T) {
		dir := t.TempDir()
		l := cache.NewCostLedger(dir)
		l.SetInMemoryHotPath(true)
		_, _, _, _ = l.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID: "c0", SessionID: "claude:race-1", UTCDay: day, TotalNano: 1_000_000_000, TrustTier: 3, SourceGen: 1,
		}}, now)

		var wg sync.WaitGroup
		for g := 0; g < 6; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for i := 0; i < 15; i++ {
					_, _ = l.PreviewOutboxBatch([]port.LedgerOutboxCommit{{
						CommitID: fmt.Sprintf("p-%d-%d", id, i), PrevCommitID: "c0",
						SessionID: "claude:race-1", UTCDay: day, TotalNano: 2_000_000_000, TrustTier: 3, SourceGen: 1,
					}}, now)
					_, _ = l.PreviewSessionCost(port.LedgerOutboxCommit{
						SessionID: fmt.Sprintf("claude:other-%d", id), UTCDay: day, TotalNano: 500_000_000,
					}, now)
					_ = l.FlushWithContext(context.Background(), now)
				}
			}(g)
		}
		wg.Wait()
		today, _, _ := l.Summarize(now)
		if math.Abs(today-1.0) > 1e-6 {
			t.Fatalf("Preview mutated live ledger: today=%.4f, want 1.0", today)
		}
	})
}

func TestCostStateAppendOutboxOver64NoHeadTruncation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	day := "2026-12-20"
	sid := "over64-sess"
	ledgerSID := "claude:" + sid

	csStore := cache.NewCostStateStore(dir)
	ledger := cache.NewCostLedger(dir)

	// Commit c0 to ledger and CostState
	_, _, _, err := ledger.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
		CommitID: "c0", SessionID: ledgerSID, UTCDay: day, TotalNano: 1_000_000_000, TrustTier: 3, SourceGen: 1, ForceFlush: true,
	}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := csStore.Save(port.CostState{
		HostID: "claude", SessionID: sid, SourceGen: 1,
		AccumulatedNano: 1_000_000_000, LastOutboxCommitID: "c0",
	}, now); err != nil {
		t.Fatal(err)
	}

	// Append 65 un-flushed outbox entries c1..c65 via AppendOutbox
	for i := 1; i <= 65; i++ {
		cid := fmt.Sprintf("c%d", i)
		if err := csStore.AppendOutbox("claude", sid, port.LedgerOutboxEntry{
			CommitID:  cid,
			SessionID: ledgerSID,
			UTCDay:    day,
			TotalNano: int64(1+i) * 1_000_000_000,
			TrustTier: 3,
			SourceGen: 1,
		}, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatalf("AppendOutbox %s: %v", cid, err)
		}
	}

	st, ok := csStore.Load("claude", sid)
	if !ok {
		t.Fatal("CostState Load failed")
	}
	if len(st.PendingLedgerCommits) != 65 {
		t.Fatalf("AppendOutbox truncated head at 64! got len=%d, want 65", len(st.PendingLedgerCommits))
	}
	if st.PendingLedgerCommits[0].CommitID != "c1" || st.PendingLedgerCommits[0].PrevCommitID != "c0" {
		t.Fatalf("first entry broken: %+v", st.PendingLedgerCommits[0])
	}

	// Apply full pending queue to ledger in one batch -> MUST succeed cleanly without deadlock!
	commits := make([]port.LedgerOutboxCommit, len(st.PendingLedgerCommits))
	for i, e := range st.PendingLedgerCommits {
		commits[i] = port.LedgerOutboxCommit{
			CommitID: e.CommitID, PrevCommitID: e.PrevCommitID, SessionID: e.SessionID,
			UTCDay: e.UTCDay, TotalNano: e.TotalNano, TrustTier: e.TrustTier, SourceGen: e.SourceGen,
			ForceFlush: i == len(st.PendingLedgerCommits)-1,
		}
	}
	acked, todayUSD, _, err := ledger.ApplyOutboxBatch(commits, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(acked) != 65 || math.Abs(todayUSD-66.0) > 1e-6 {
		t.Fatalf("expected 65 acked and todayUSD=66.0, got acked=%d todayUSD=%.4f", len(acked), todayUSD)
	}
}
