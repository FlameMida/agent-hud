package cache_test

import (
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestLedgerV2ApplyOutboxBatch_IdempotentSkipDoesNotRewindSimHead(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	day := "2026-12-20"
	sid := "claude:sess-rewind"

	verifier := &stubPolicyVerifier{}
	verifier.Set("global", "H1")

	l := cache.NewCostLedger(dir)
	l.SetPolicyVerifier(verifier)

	// Seed c1 -> c2 under H1 so disk commit head is c2 and c1 is in appliedCommitIDs.
	acked1, _, _, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{
		{
			CommitID: "c1", PrevCommitID: "", SessionID: sid, UTCDay: day,
			TotalNano: 1_000_000_000, TrustTier: 4, SourceGen: 1,
			ConfigDomainKey: "global", ConfigFileHash: "H1", ForceFlush: true,
		},
		{
			CommitID: "c2", PrevCommitID: "c1", SessionID: sid, UTCDay: day,
			TotalNano: 2_000_000_000, TrustTier: 4, SourceGen: 1,
			ConfigDomainKey: "global", ConfigFileHash: "H1", ForceFlush: true,
		},
	}, now)
	if err != nil || len(acked1) != 2 {
		t.Fatalf("seed c1->c2 failed: acked=%v err=%v", acked1, err)
	}

	// Config advances H1 -> H2. Replay batch contains already-applied c1 alongside
	// new causal suffix c3(prev=c2, old H1) -> c4(prev=c3, current H2).
	// c1 is idempotently skipped and MUST NOT rewind simHead back from c2 to c1!
	verifier.Set("global", "H2")
	acked2, todayUSD, _, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{
		{
			CommitID: "c1", PrevCommitID: "", SessionID: sid, UTCDay: day,
			TotalNano: 1_000_000_000, TrustTier: 4, SourceGen: 1,
			ConfigDomainKey: "global", ConfigFileHash: "H1", ForceFlush: true,
		},
		{
			CommitID: "c3", PrevCommitID: "c2", SessionID: sid, UTCDay: day,
			TotalNano: 3_000_000_000, TrustTier: 4, SourceGen: 1,
			ConfigDomainKey: "global", ConfigFileHash: "H1", ForceFlush: true,
		},
		{
			CommitID: "c4", PrevCommitID: "c3", SessionID: sid, UTCDay: day,
			TotalNano: 4_000_000_000, TrustTier: 4, SourceGen: 1,
			ConfigDomainKey: "global", ConfigFileHash: "H2", ForceFlush: true,
		},
	}, now.Add(time.Second))
	if err != nil {
		t.Fatalf("mixed replay batch failed: %v", err)
	}
	if len(acked2) != 3 {
		t.Fatalf("expected all 3 commits [c1,c3,c4] acked (idempotent skip must not rewind simHead), got acked=%v", acked2)
	}
	if todayUSD < 3.99 || todayUSD > 4.01 {
		t.Fatalf("expected todayUSD=4.00 after applying c3->c4, got %.4f", todayUSD)
	}
}
