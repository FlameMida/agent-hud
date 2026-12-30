package agydb

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func makeAgyState(convID string) *hud.CanonicalState {
	return &hud.CanonicalState{
		HostID: "agy",
		Workspace: hud.WorkspaceInfo{
			SessionID:      "sess-" + convID,
			ConversationID: convID,
		},
	}
}

func TestAgyDBCollectorIndependentFixturesOrchestratorBreakdownAndRowVsDBFailure(t *testing.T) {
	cliDir, convDir := makeConvLayout(t)
	cacheDir := t.TempDir()
	fc := cache.NewFileCache(cacheDir)

	plannerBin := loadFixture(t, "gen_orchestrator_planner.bin")
	execBin := loadFixture(t, "gen_orchestrator_executor.bin")

	convID := "conv-orch"
	dbPath := filepath.Join(convDir, convID+".db")
	ls := openLiveSQLite(t, dbPath)
	ls.exec(t, fmt.Sprintf(`
		PRAGMA journal_mode=WAL;
		PRAGMA wal_autocheckpoint=0;
		CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
		CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);
		INSERT INTO gen_metadata VALUES (1, X'%s');
		INSERT INTO gen_metadata VALUES (2, X'%s');
	`, hex.EncodeToString(plannerBin), hex.EncodeToString(execBin)))

	col := NewCollector(fc, WithCLIDirOverride(cliDir))
	st := makeAgyState(convID)
	status, err := col.CollectWithStatus(context.Background(), st)
	if err != nil || status != port.CollectStatusOK {
		t.Fatalf("CollectWithStatus = (%v, %v), want (OK, nil)", status, err)
	}
	if st.AgyDB == nil || !st.AgyDB.Available {
		t.Fatalf("expected Available AgyDB telemetry, got %+v", st.AgyDB)
	}
	db := st.AgyDB
	if !db.IsOrchestrator || db.PlannerLimit != 512_000 || db.ExecutorLimit != 480_000 || db.CtxMax != 480_000 || db.ActiveRole != "executor" {
		t.Fatalf("orchestrator limits mismatch: %+v", db)
	}
	if db.CtxUsed != 200_000 || db.ProviderInputTokens != 225_000 || db.CumulativeReasoning != 500 {
		t.Fatalf("usage/reasoning mismatch: %+v", db)
	}
	if db.TokenBreakdown == nil || db.TokenBreakdown.Tools != 18_000 || db.TokenBreakdown.MCP != 12_000 || db.TokenBreakdown.FixedOverhead != 45_000 {
		t.Fatalf("TokenBreakdown MCP split mismatch: %+v", db.TokenBreakdown)
	}
	if !db.HasMeasuredThroughput || !db.HasMeasuredTTFT || db.MeasuredTTFTMs != 800 || db.Speed == nil || math.Abs(db.Speed.CurrentTokSec-300) > 0.1 {
		t.Fatalf("speed/TTFT mismatch: hasT=%v hasTTFT=%v ttft=%d speed=%+v", db.HasMeasuredThroughput, db.HasMeasuredTTFT, db.MeasuredTTFTMs, db.Speed)
	}

	// (i) Append malformed, empty, and >16 MiB oversized tail rows (making main DB > 16 MiB):
	// row-level rejection skips bad tail rows and falls back to earlier usable row (Available==true).
	ls.exec(t, `
		PRAGMA wal_checkpoint(TRUNCATE);
		INSERT INTO gen_metadata VALUES (3, X'FF');
		INSERT INTO gen_metadata VALUES (4, X'');
		INSERT INTO gen_metadata VALUES (5, zeroblob(17000000));
		PRAGMA wal_checkpoint(TRUNCATE);
	`)
	stFallback := makeAgyState(convID)
	status, err = col.CollectWithStatus(context.Background(), stFallback)
	if err != nil || status != port.CollectStatusOK {
		t.Fatalf("row-level fallback CollectWithStatus = (%v, %v)", status, err)
	}
	if stFallback.AgyDB == nil || !stFallback.AgyDB.Available || stFallback.AgyDB.LatestUsableGenIdx != 2 || stFallback.AgyDB.CtxUsed != 200_000 {
		t.Fatalf("expected fallback to usable idx=2 on >16 MiB DB, got %+v", stFallback.AgyDB)
	}

	// (ii) Non-empty gen_metadata where ALL rows are corrupt upgrades to DB-wide failure.
	convAllBad := "conv-allbad"
	lsBad := openLiveSQLite(t, filepath.Join(convDir, convAllBad+".db"))
	lsBad.exec(t, `
		CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
		INSERT INTO gen_metadata VALUES (1, X'FFFFFF');
		INSERT INTO gen_metadata VALUES (2, X'');
	`)
	stBad := makeAgyState(convAllBad)
	_, _ = col.CollectWithStatus(context.Background(), stBad)
	if stBad.AgyDB == nil || stBad.AgyDB.Available || !stBad.AgyDB.DBReadFailed {
		t.Fatalf("all-corrupt non-empty gen_metadata must upgrade to DBReadFailed=true, got %+v", stBad.AgyDB)
	}

	// (iii) Malformed <=16 MiB CHECKPOINT payload falls back to byte-length estimate; oversized >16 MiB CHECKPOINT payload skipped.
	convCkptBad := "conv-ckpt-bad"
	lsCkpt := openLiveSQLite(t, filepath.Join(convDir, convCkptBad+".db"))
	lsCkpt.exec(t, fmt.Sprintf(`
		CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
		CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);
		INSERT INTO gen_metadata VALUES (1, X'%s');
		INSERT INTO steps VALUES (10, 23, 3, X'FF00FF00FF00');
	`, hex.EncodeToString(plannerBin)))
	stCkpt := makeAgyState(convCkptBad)
	status, err = col.CollectWithStatus(context.Background(), stCkpt)
	if err != nil || status != port.CollectStatusOK || stCkpt.AgyDB == nil || !stCkpt.AgyDB.Available {
		t.Fatalf("malformed checkpoint should not fail DB: status=%v err=%v db=%+v", status, err, stCkpt.AgyDB)
	}
	// 6 bytes -> (6+2)/3 = 2 tokens!
	if !stCkpt.AgyDB.CompactionActive || stCkpt.AgyDB.CompactionSummaryEst != 2 {
		t.Fatalf("malformed <=16MiB checkpoint fallback mismatch: active=%v est=%d, want (true, 2)", stCkpt.AgyDB.CompactionActive, stCkpt.AgyDB.CompactionSummaryEst)
	}
	// Append >16 MiB oversized checkpoint -> skipped (CompactionSummaryEst=0), DB stays Available.
	lsCkpt.exec(t, `INSERT INTO steps VALUES (11, 23, 3, zeroblob(17000000));`)
	stCkptOver := makeAgyState(convCkptBad)
	status, err = col.CollectWithStatus(context.Background(), stCkptOver)
	if err != nil || status != port.CollectStatusOK || stCkptOver.AgyDB == nil || !stCkptOver.AgyDB.Available {
		t.Fatalf("oversized checkpoint should not fail DB: status=%v err=%v db=%+v", status, err, stCkptOver.AgyDB)
	}
	if !stCkptOver.AgyDB.CompactionActive || stCkptOver.AgyDB.CompactionSummaryEst != 0 {
		t.Fatalf("oversized checkpoint expected active=true est=0, got active=%v est=%d", stCkptOver.AgyDB.CompactionActive, stCkptOver.AgyDB.CompactionSummaryEst)
	}

	// (iv) Exhausted OperationBudget triggers DB-wide degradation.
	bZero := NewOperationBudget(context.Background())
	bZero.MaxReadBytes = 10
	stBudget := makeAgyState(convCkptBad)
	_, err = col.CollectWithStatus(WithBudget(context.Background(), bZero), stBudget)
	if err == nil || stBudget.AgyDB == nil || stBudget.AgyDB.Available || !stBudget.AgyDB.DBReadFailed {
		t.Fatalf("exhausted budget must fail DB: err=%v db=%+v", err, stBudget.AgyDB)
	}
}

func TestAgyDBCollectorCheckpointSumClearCacheIdentityBoundedAllocAndStagedCommit(t *testing.T) {
	cliDir, convDir := makeConvLayout(t)
	cacheDir := t.TempDir()
	fc := cache.NewFileCache(cacheDir)

	plannerBin := loadFixture(t, "gen_orchestrator_planner.bin")
	ckptBin := loadFixture(t, "step_checkpoint_9000b.bin")
	retryBin := loadFixture(t, "gen_retry_quarantined.bin")

	convID := "conv-ckpt"
	dbPath := filepath.Join(convDir, convID+".db")
	ls := openLiveSQLite(t, dbPath)
	ls.exec(t, fmt.Sprintf(`
		PRAGMA journal_mode=WAL;
		PRAGMA wal_autocheckpoint=0;
		CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
		CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);
		INSERT INTO gen_metadata VALUES (1, X'%s');
		INSERT INTO gen_metadata VALUES (2, X'%s');
		INSERT INTO steps VALUES (10, 23, 3, X'%s');
		INSERT INTO steps VALUES (11, 23, 4, X'%s');
	`, hex.EncodeToString(plannerBin), hex.EncodeToString(retryBin), hex.EncodeToString(ckptBin), hex.EncodeToString(ckptBin)))

	col := NewCollector(fc, WithCLIDirOverride(cliDir))

	// 1. Staged commit via StagingCacheStore: ZERO disk writes before Commit(), monotonic lock after Commit().
	staging := cache.NewStagingCacheStore(fc)
	stagedCol := col.WithCacheStore(staging).(*Collector)
	st1 := makeAgyState(convID)
	status, err := stagedCol.CollectWithStatus(context.Background(), st1)
	if err != nil || status != port.CollectStatusOK {
		t.Fatalf("staged collect failed: (%v, %v)", status, err)
	}
	// Checkpoint 30.5(6000) + 30.30.1(2000) + 30.31.1(1000) = 9000B -> 3000 tokens; canceled step 11 (status=4) ignored!
	if !st1.AgyDB.CompactionActive || st1.AgyDB.CompactionSummaryEst != 3000 || st1.AgyDB.CompactionCount != 1 {
		t.Fatalf("checkpoint mismatch: active=%v est=%d count=%d", st1.AgyDB.CompactionActive, st1.AgyDB.CompactionSummaryEst, st1.AgyDB.CompactionCount)
	}
	// Before Commit(): zero files in buckets/agydb on disk!
	agydbDir := filepath.Join(cacheDir, "buckets", "agydb")
	if ents, _ := os.ReadDir(agydbDir); len(ents) != 0 {
		t.Fatalf("StagingCacheStore wrote to disk before Commit(): %+v", ents)
	}
	if err := staging.Commit(context.Background()); err != nil {
		t.Fatalf("staging.Commit failed: %v", err)
	}
	ents, err := os.ReadDir(agydbDir)
	if err != nil || len(ents) == 0 {
		t.Fatalf("expected persisted agydb cache after Commit(): err=%v ents=%v", err, ents)
	}
	// Verify cached JSON contains ZERO summary plaintext and ZERO error plaintext!
	for _, ent := range ents {
		if strings.HasSuffix(ent.Name(), ".json") {
			raw, _ := os.ReadFile(filepath.Join(agydbDir, ent.Name()))
			s := string(raw)
			if strings.Contains(s, "SECRET_SUMMARY_PLAINTEXT") || strings.Contains(s, "SECRET_ERR_TOKEN") || strings.Contains(s, "sk-ant-") {
				t.Fatalf("cache JSON leaked plaintext secret/summary/error: %s", s)
			}
		}
	}

	// 2. Second collect on unchanged DB hits EqualForCache with BTreePagesRead == 0!
	st2 := makeAgyState(convID)
	status, err = col.CollectWithStatus(context.Background(), st2)
	if err != nil || status != port.CollectStatusOK {
		t.Fatalf("cache hit collect failed: (%v, %v)", status, err)
	}
	if col.LastBTreePagesRead() != 0 {
		t.Fatalf("expected BTreePagesRead==0 on cache hit, got %d", col.LastBTreePagesRead())
	}

	// 3. Appending ONLY a completed PLANNER step (step_type=15, status=3) clears CompactionActive==false!
	ls.exec(t, `INSERT INTO steps VALUES (12, 15, 3, X'');`)
	st3 := makeAgyState(convID)
	status, err = col.CollectWithStatus(context.Background(), st3)
	if err != nil || status != port.CollectStatusOK {
		t.Fatalf("post-planner collect failed: (%v, %v)", status, err)
	}
	if st3.AgyDB.CompactionActive {
		t.Fatalf("completed PLANNER step must clear CompactionActive")
	}
	if col.LastBTreePagesRead() == 0 {
		t.Fatalf("expected cache miss and B-tree scan after WAL step insert")
	}

	// 4. Stale staged commit MUST NOT overwrite a newer scan on disk (returns ErrStagedCommitConflict).
	staleStaging := cache.NewStagingCacheStore(fc)
	staleCol := col.WithCacheStore(staleStaging).(*Collector)
	// First collect current state (2 gen rows) into staleStaging, then advance DB to 3 gen rows and commit directly.
	ls.exec(t, `INSERT INTO steps VALUES (13, 15, 3, X'');`)
	stStale := makeAgyState(convID)
	if _, err := staleCol.CollectWithStatus(context.Background(), stStale); err != nil {
		t.Fatalf("stale collect: %v", err)
	}
	ls.exec(t, fmt.Sprintf(`INSERT INTO gen_metadata VALUES (3, X'%s');`, hex.EncodeToString(plannerBin)))
	stNewer := makeAgyState(convID)
	if _, err := col.CollectWithStatus(context.Background(), stNewer); err != nil {
		t.Fatalf("newer collect: %v", err)
	}
	if err := staleStaging.Commit(context.Background()); err != port.ErrStagedCommitConflict {
		t.Fatalf("stale Commit err = %v, want ErrStagedCommitConflict", err)
	}

	// 5. Shared OperationBudget across ChangeSignature probe + CollectWithStatus accurately charges both and aborts when combined limit exceeded.
	sharedCtx := col.WithOperationBudget(context.Background())
	budget, ok := BudgetFromContext(sharedCtx)
	if !ok {
		t.Fatalf("WithOperationBudget did not attach OperationBudget")
	}
	sig := col.ChangeSignature(sharedCtx, makeAgyState(convID))
	if sig.Status != port.ChangeSigValid || sig.Signature == "" {
		t.Fatalf("ChangeSignature = %+v, want Valid", sig)
	}
	usedAfterProbe := budget.UsedReadBytes
	if usedAfterProbe <= 0 {
		t.Fatalf("ChangeSignature did not charge shared OperationBudget")
	}
	// Tighten remaining read budget to 10 bytes so combined probe+collect exceeds budget!
	budget.MaxReadBytes = usedAfterProbe + 10
	stOverBudget := makeAgyState(convID)
	_, err = col.CollectWithStatus(sharedCtx, stOverBudget)
	if err == nil || stOverBudget.AgyDB == nil || !stOverBudget.AgyDB.DBReadFailed {
		t.Fatalf("combined probe+collect budget exceeded should fail closed, got err=%v db=%+v", err, stOverBudget.AgyDB)
	}

	// 6. Sparse INT PRIMARY KEY insert idx=3 + in-place update row 1 matches fresh full scan field-for-field.
	convSparse := "conv-sparse"
	lsSp := openLiveSQLite(t, filepath.Join(convDir, convSparse+".db"))
	lsSp.exec(t, fmt.Sprintf(`
		PRAGMA journal_mode=WAL;
		PRAGMA wal_autocheckpoint=0;
		CREATE TABLE gen_metadata (idx INT PRIMARY KEY, data BLOB);
		INSERT INTO gen_metadata VALUES (1, X'%s');
		INSERT INTO gen_metadata VALUES (5, X'%s');
	`, hex.EncodeToString(plannerBin), hex.EncodeToString(loadFixture(t, "gen_burst.bin"))))
	stSp1 := makeAgyState(convSparse)
	if _, err := col.CollectWithStatus(context.Background(), stSp1); err != nil {
		t.Fatal(err)
	}
	// Insert sparse idx=3 and update row 1 in-place!
	lsSp.exec(t, fmt.Sprintf(`
		INSERT INTO gen_metadata VALUES (3, X'%s');
		UPDATE gen_metadata SET data = X'%s' WHERE idx = 1;
	`, hex.EncodeToString(loadFixture(t, "gen_orchestrator_executor.bin")), hex.EncodeToString(loadFixture(t, "gen_ttft_only.bin"))))
	stCached := makeAgyState(convSparse)
	if _, err := col.CollectWithStatus(context.Background(), stCached); err != nil {
		t.Fatal(err)
	}
	freshCol := NewCollector(cache.NewFileCache(t.TempDir()), WithCLIDirOverride(cliDir))
	stFresh := makeAgyState(convSparse)
	if _, err := freshCol.CollectWithStatus(context.Background(), stFresh); err != nil {
		t.Fatal(err)
	}
	if stCached.AgyDB.PhysicalRowCount != stFresh.AgyDB.PhysicalRowCount ||
		stCached.AgyDB.UsableGenCount != stFresh.AgyDB.UsableGenCount ||
		stCached.AgyDB.CumulativeReasoning != stFresh.AgyDB.CumulativeReasoning ||
		stCached.AgyDB.CtxUsed != stFresh.AgyDB.CtxUsed {
		t.Fatalf("cached vs fresh full scan mismatch:\ncached=%+v\nfresh=%+v", stCached.AgyDB, stFresh.AgyDB)
	}

	// 7. Collector facing a 100 MiB cache file or nearly exhausted alloc budget (1 MiB left vs 3 MiB valid cache)
	// rejects cache pre-allocation and still scans DB cleanly without allocating 100 MiB or 3 MiB.
	hugeCacheDir := t.TempDir()
	hugeFC := cache.NewFileCache(hugeCacheDir)
	hugeCol := NewCollector(hugeFC, WithCLIDirOverride(cliDir))
	_, convRoot, _, ok := hugeCol.resolveTarget(makeAgyState(convID))
	if !ok {
		t.Fatalf("resolveTarget failed")
	}
	hugeKey := agyDBCacheKey(convRoot, convID)
	if err := hugeFC.WriteAtomic("agydb", hugeKey, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	hugeDirEnts, _ := os.ReadDir(filepath.Join(hugeCacheDir, "buckets", "agydb"))
	for _, e := range hugeDirEnts {
		if strings.HasSuffix(e.Name(), ".json") {
			_ = os.Truncate(filepath.Join(hugeCacheDir, "buckets", "agydb", e.Name()), 100<<20)
		}
	}
	bHuge := NewOperationBudget(context.Background())
	stHuge := makeAgyState(convID)
	status, err = hugeCol.CollectWithStatus(WithBudget(context.Background(), bHuge), stHuge)
	if err != nil || status != port.CollectStatusOK || stHuge.AgyDB == nil || !stHuge.AgyDB.Available {
		t.Fatalf("100 MiB malformed cache should skip cache & rescan DB cleanly: status=%v err=%v", status, err)
	}
	if bHuge.UsedAllocBytes >= 10<<20 {
		t.Fatalf("100 MiB cache allocated unexpectedly large memory: UsedAllocBytes=%d", bHuge.UsedAllocBytes)
	}

	// 3 MiB valid-sized cache file when only 1 MiB alloc budget remains: pre-allocation reject, zero 3 MiB alloc!
	threeCacheDir := t.TempDir()
	threeFC := cache.NewFileCache(threeCacheDir)
	threeCol := NewCollector(threeFC, WithCLIDirOverride(cliDir))
	if err := threeFC.WriteAtomic("agydb", hugeKey, make([]byte, 3<<20)); err != nil {
		t.Fatal(err)
	}
	bTight := NewOperationBudget(context.Background())
	bTight.MaxAllocBytes = 1 << 20
	stTight := makeAgyState(convID)
	status, err = threeCol.CollectWithStatus(WithBudget(context.Background(), bTight), stTight)
	if err != nil || status != port.CollectStatusOK || stTight.AgyDB == nil || !stTight.AgyDB.Available {
		t.Fatalf("3 MiB cache under 1 MiB remaining alloc budget should skip cache & scan DB: status=%v err=%v", status, err)
	}
	if bTight.UsedAllocBytes > 1<<20 {
		t.Fatalf("exceeded 1 MiB alloc cap: UsedAllocBytes=%d", bTight.UsedAllocBytes)
	}
}

func TestAgyDBCollectorBurstTailFlushRetryQuarantineCanceledAndTTFTOnly(t *testing.T) {
	cliDir, convDir := makeConvLayout(t)
	roCacheDir := t.TempDir()
	roBase := cache.NewFileCache(roCacheDir)
	roStore := cache.NewReadOnlyCacheStore(roBase)
	col := NewCollector(roBase, WithCLIDirOverride(cliDir)).WithCacheStore(roStore).(*Collector)

	runSingle := func(convID string, fixtures ...string) *hud.AgyDBTelemetry {
		t.Helper()
		ls := openLiveSQLite(t, filepath.Join(convDir, convID+".db"))
		ls.exec(t, `CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);`)
		for i, fx := range fixtures {
			ls.exec(t, fmt.Sprintf(`INSERT INTO gen_metadata VALUES (%d, X'%s');`, i+1, hex.EncodeToString(loadFixture(t, fx))))
		}
		st := makeAgyState(convID)
		status, err := col.CollectWithStatus(context.Background(), st)
		if err != nil || status != port.CollectStatusOK || st.AgyDB == nil || !st.AgyDB.Available {
			t.Fatalf("%s collect failed: status=%v err=%v db=%+v", convID, status, err, st.AgyDB)
		}
		return st.AgyDB
	}

	// isBurst: 400 / 3.2s = 125 tok/s.
	dbBurst := runSingle("conv-burst", "gen_burst.bin")
	if !dbBurst.HasMeasuredThroughput || dbBurst.Speed == nil || math.Abs(dbBurst.Speed.CurrentTokSec-125.0) > 0.1 {
		t.Fatalf("isBurst mismatch: %+v", dbBurst.Speed)
	}

	// isTailFlush: 1050 / 10.5s = 100 tok/s.
	dbTail := runSingle("conv-tail", "gen_tail_flush.bin")
	if !dbTail.HasMeasuredThroughput || dbTail.Speed == nil || math.Abs(dbTail.Speed.CurrentTokSec-100.0) > 0.1 {
		t.Fatalf("isTailFlush mismatch: %+v", dbTail.Speed)
	}

	// RetryInfo quarantined: 400 / 4.0s = 100 tok/s, excluded from SessionAvgTokSec (only 1 non-quarantined row -> SampleCount < 2 -> SessionAvgTokSec==0).
	dbRetry := runSingle("conv-retry", "gen_burst.bin", "gen_retry_quarantined.bin")
	if !dbRetry.HasMeasuredThroughput || dbRetry.Speed == nil || math.Abs(dbRetry.Speed.CurrentTokSec-100.0) > 0.1 || dbRetry.Speed.SessionAvgTokSec != 0 {
		t.Fatalf("RetryInfo quarantine mismatch: %+v", dbRetry.Speed)
	}

	// Canceled tail row excluded from CurrentTokSec, TTFT, SessionAvgTokSec, and CumulativeReasoning!
	dbCancel := runSingle("conv-cancel", "gen_orchestrator_planner.bin", "gen_canceled.bin")
	if dbCancel.CumulativeReasoning != 200 || dbCancel.MeasuredTTFTMs != 500 || dbCancel.Speed == nil || math.Abs(dbCancel.Speed.CurrentTokSec-300.0) > 0.1 {
		t.Fatalf("canceled tail leaked into speed/TTFT/reasoning: %+v speed=%+v", dbCancel, dbCancel.Speed)
	}

	// TTFT-only row (out=0, ttft=0.9s): HasMeasuredThroughput=false, HasMeasuredTTFT=true, MeasuredTTFTMs=900!
	dbTTFT := runSingle("conv-ttft", "gen_ttft_only.bin")
	if dbTTFT.HasMeasuredThroughput || !dbTTFT.HasMeasuredTTFT || dbTTFT.MeasuredTTFTMs != 900 || dbTTFT.Speed == nil || dbTTFT.Speed.TTFTMs != 900 || dbTTFT.Speed.TTFTProvenance != hud.SpeedProvenanceMeasured {
		t.Fatalf("TTFT-only mismatch: hasT=%v hasTTFT=%v ttft=%d speed=%+v", dbTTFT.HasMeasuredThroughput, dbTTFT.HasMeasuredTTFT, dbTTFT.MeasuredTTFTMs, dbTTFT.Speed)
	}

	// ReadOnlyCacheStore performed ZERO disk writes!
	if ents, _ := os.ReadDir(roCacheDir); len(ents) != 0 {
		t.Fatalf("ReadOnlyCacheStore wrote to disk: %+v", ents)
	}
}

func TestProtoDecoderReviewFixesZeroAllocGenErrorDurationNanosRetryOverflowAndCheckpointLastWins(t *testing.T) {
	appendTag := func(dst []byte, field uint64, wt uint64) []byte {
		return binary.AppendUvarint(dst, (field<<3)|wt)
	}
	appendBytesField := func(dst []byte, field uint64, val []byte) []byte {
		dst = appendTag(dst, field, 2)
		dst = binary.AppendUvarint(dst, uint64(len(val)))
		return append(dst, val...)
	}
	appendVarintField := func(dst []byte, field uint64, val uint64) []byte {
		dst = appendTag(dst, field, 0)
		return binary.AppendUvarint(dst, val)
	}

	// 1. Oversized generationError (2 MiB) detects ABORT without multi-MiB heap allocation!
	t.Run("generation_error_zero_large_heap_alloc", func(t *testing.T) {
		bigErr := append(bytes.Repeat([]byte("x"), 2<<20), []byte("Request ABORTED")...)
		blob := appendBytesField(nil, 1, appendVarintField(nil, 3, 1667))
		blob = appendBytesField(blob, 5, bigErr)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		dec, err := DecodeGenMetadataBlob(NewOperationBudget(context.Background()), blob)
		runtime.ReadMemStats(&after)
		if err != nil || !dec.Canceled {
			t.Fatalf("expected Canceled=true, err=%v dec=%+v", err, dec)
		}
		if delta := after.TotalAlloc - before.TotalAlloc; delta > 256*1024 {
			t.Fatalf("generationError allocated %d bytes for 2 MiB error (want zero-copy scan)", delta)
		}
	})

	// 2. Duration nanos > MaxInt32 ((1<<32)+5) MUST return error (not silently truncate to 5ns)!
	t.Run("duration_nanos_int32_overflow_rejected", func(t *testing.T) {
		dur := appendVarintField(nil, 1, 1)
		dur = appendVarintField(dur, 2, (uint64(1)<<32)+5)
		cm := appendBytesField(nil, 11, dur)
		blob := appendBytesField(nil, 1, cm)
		if _, err := DecodeGenMetadataBlob(NewOperationBudget(context.Background()), blob); err == nil {
			t.Fatalf("expected error on duration nanos int32 overflow (1<<32)+5")
		}
	})

	// 3. RetryInfo outputTokens > MaxInt64 MUST return error (not silently drop)!
	t.Run("retry_info_out_overflow_rejected", func(t *testing.T) {
		retryUsage := appendVarintField(nil, 3, (uint64(1)<<63)+1)
		retryInfo := appendBytesField(nil, 2, retryUsage)
		cm := appendBytesField(nil, 17, retryInfo)
		blob := appendBytesField(nil, 1, cm)
		if _, err := DecodeGenMetadataBlob(NewOperationBudget(context.Background()), blob); err == nil {
			t.Fatalf("expected error on RetryInfo.usage.out uint64->int64 overflow")
		}
	})

	// 4. DecodeCheckpointPayloadBytes: scalar 30.5 & 30.30.1 are last-wins; multiple 30.30 messages sum!
	t.Run("checkpoint_scalar_last_wins_vs_repeated_sum", func(t *testing.T) {
		var inner1 []byte
		inner1 = appendBytesField(inner1, 5, []byte("aaaa"))       // 4B (overwritten below)
		inner1 = appendBytesField(inner1, 5, []byte("bbbbbbbbbb")) // 10B (last-wins)

		var sub30a []byte
		sub30a = appendBytesField(sub30a, 1, []byte("cc"))    // 2B (overwritten below)
		sub30a = appendBytesField(sub30a, 1, []byte("ddddd")) // 5B (last-wins inside single 30.30)
		inner1 = appendBytesField(inner1, 30, sub30a)

		sub30b := appendBytesField(nil, 1, []byte("eee")) // 3B (second repeated 30.30 -> summed!)
		inner1 = appendBytesField(inner1, 30, sub30b)

		payload := appendBytesField(nil, 30, inner1)
		got, err := DecodeCheckpointPayloadBytes(NewOperationBudget(context.Background()), payload)
		if err != nil {
			t.Fatalf("DecodeCheckpointPayloadBytes failed: %v", err)
		}
		if got != 18 {
			t.Fatalf("DecodeCheckpointPayloadBytes = %d, want 18 (10 + 5 + 3)", got)
		}
	})
}

func FuzzProtoDecoder(f *testing.F) {
	f.Add([]byte{0x0a, 0x02, 0x18, 0x01})
	f.Add([]byte{0x0b, 0x0c}) // deprecated group wire types 3/4
	f.Add([]byte{0x00, 0x01}) // illegal field number 0
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64*1024 {
			return
		}
		b := NewOperationBudget(context.Background())
		b.MaxProtoFields = 256
		_, _ = DecodeGenMetadataBlob(b, data)
		_, _ = DecodeCheckpointPayloadBytes(b, data)
	})
}

func makeGenMetadataBlob(displayName, responseModel string, ctxUsed, ctxMax int64) []byte {
	appendVar := func(dst []byte, field uint64, val uint64) []byte {
		dst = binary.AppendUvarint(dst, field<<3) // wire type 0 (varint)
		return binary.AppendUvarint(dst, val)
	}
	appendBytes := func(dst []byte, field uint64, val []byte) []byte {
		dst = binary.AppendUvarint(dst, (field<<3)|2)
		dst = binary.AppendUvarint(dst, uint64(len(val)))
		return append(dst, val...)
	}
	var cw []byte
	if ctxUsed > 0 {
		cw = appendVar(cw, 1, uint64(ctxUsed))
	}
	if ctxMax > 0 {
		cw = appendVar(cw, 4, uint64(ctxMax))
	}
	var cm []byte
	if len(cw) > 0 {
		wrap := appendBytes(nil, 10, cw)
		cm = appendBytes(cm, 9, wrap)
	}
	if responseModel != "" {
		cm = appendBytes(cm, 19, []byte(responseModel))
	}
	if displayName != "" {
		cm = appendBytes(cm, 21, []byte(displayName))
	}
	return appendBytes(nil, 1, cm)
}

func TestAgyDBCacheV2InvalidatesV1AndSanitizesModelFields(t *testing.T) {
	// 1. Pre-seed schemaVersion=1 cache -> must invalidate, rescan, write schemaVersion=2,
	//    and then hit v2 cache with 0 B-tree reads preserving LastResponseModelFamily & LastModelRedacted=false.
	t.Run("v1_cache_invalidated_and_normal_v2_roundtrip", func(t *testing.T) {
		cliDir, convDir := makeConvLayout(t)
		cacheDir := t.TempDir()
		fc := cache.NewFileCache(cacheDir)

		convID := "conv-v2-normal"
		dbPath := filepath.Join(convDir, convID+".db")
		blob := makeGenMetadataBlob("Gemini Neon (XHigh)", "gemini-4-neon", 479_601, 512_000)
		ls := openLiveSQLite(t, dbPath)
		ls.exec(t, fmt.Sprintf(`
			PRAGMA journal_mode=WAL;
			PRAGMA wal_autocheckpoint=0;
			CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
			CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);
			INSERT INTO gen_metadata VALUES (1, X'%s');
		`, hex.EncodeToString(blob)))

		col := NewCollector(fc, WithCLIDirOverride(cliDir))
		_, convRoot, _, ok := col.resolveTarget(makeAgyState(convID))
		if !ok {
			t.Fatal("resolveTarget failed")
		}
		id, err := ReadFileVersionTag(NewOperationBudget(context.Background()), cliDir, convID)
		if err != nil {
			t.Fatalf("ReadFileVersionTag: %v", err)
		}
		v1Snap := cachedAgyDBSnapshot{
			SchemaVersion: 1,
			Identity:      id,
			Telemetry: hud.AgyDBTelemetry{
				Available:       true,
				UsableGenCount:  1,
				CtxUsed:         111_111,
				CtxMax:          512_000,
				LastModelName:   "Gemini Neon (XHigh)",
				LastModelFamily: "gemini-neon",
			},
		}
		v1Bytes, _ := json.Marshal(v1Snap)
		key := agyDBCacheKey(convRoot, convID)
		if err := fc.WriteAtomic(agyDBCacheBucket, key, v1Bytes); err != nil {
			t.Fatal(err)
		}

		// First collect must miss v1 cache, rescan DB, populate LastResponseModelFamily, and persist v2.
		st1 := makeAgyState(convID)
		status, err := col.CollectWithStatus(context.Background(), st1)
		if err != nil || status != port.CollectStatusOK {
			t.Fatalf("first collect = (%v, %v)", status, err)
		}
		if col.LastBTreePagesRead() == 0 {
			t.Fatalf("expected v1 cache invalidation to trigger B-tree scan, got 0 pages read")
		}
		if st1.AgyDB == nil || st1.AgyDB.CtxUsed != 479_601 || st1.AgyDB.LastResponseModelFamily != "gemini-4-neon" || st1.AgyDB.LastModelRedacted {
			t.Fatalf("unexpected v2 scan telemetry: %+v", st1.AgyDB)
		}

		// Check persisted cache JSON has schemaVersion=2.
		rawCached, _, hit := fc.Read(agyDBCacheBucket, key)
		if !hit || !strings.Contains(string(rawCached), `"schemaVersion":2`) {
			t.Fatalf("expected persisted schemaVersion=2 cache, hit=%v raw=%s", hit, string(rawCached))
		}

		// Second collect hits v2 cache with 0 B-tree reads and preserves fields + PreEvaluatedSwitched==nil.
		st2 := makeAgyState(convID)
		status, err = col.CollectWithStatus(context.Background(), st2)
		if err != nil || status != port.CollectStatusOK {
			t.Fatalf("second collect = (%v, %v)", status, err)
		}
		if col.LastBTreePagesRead() != 0 {
			t.Fatalf("expected 0 B-tree reads on v2 cache hit, got %d", col.LastBTreePagesRead())
		}
		if st2.AgyDB == nil || st2.AgyDB.LastResponseModelFamily != "gemini-4-neon" || st2.AgyDB.LastModelRedacted || st2.AgyDB.PreEvaluatedSwitched != nil {
			t.Fatalf("v2 cache roundtrip lost fields: %+v", st2.AgyDB)
		}
	})

	// 2. Redacted / secret / @v model inputs -> zero secrets in cache JSON & telemetry,
	//    LastModelRedacted=true, LastResponseModelFamily="", preserved across v2 cache roundtrip.
	t.Run("sanitizes_secrets_and_at_version_and_roundtrips_redacted_v2", func(t *testing.T) {
		cases := []struct {
			name   string
			disp   string
			resp   string
			forbid []string
		}{
			{"secret_display", "sk-secret123456", "gemini-4-neon", []string{"sk-secret123456"}},
			{"secret_url_response", "Gemini Neon (XHigh)", "https://user:pass@host/sk-secret123456", []string{"sk-secret123456", "user:pass"}},
			{"at_version_response", "Gemini 2.5 Pro", "gemini-2.5-pro@v1.2", []string{"@v1.2"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				cliDir, convDir := makeConvLayout(t)
				cacheDir := t.TempDir()
				fc := cache.NewFileCache(cacheDir)

				convID := "conv-" + tc.name
				dbPath := filepath.Join(convDir, convID+".db")
				blob := makeGenMetadataBlob(tc.disp, tc.resp, 123_456, 512_000)
				ls := openLiveSQLite(t, dbPath)
				ls.exec(t, fmt.Sprintf(`
					PRAGMA journal_mode=WAL;
					PRAGMA wal_autocheckpoint=0;
					CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
					CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, status INTEGER, step_payload BLOB);
					INSERT INTO gen_metadata VALUES (1, X'%s');
				`, hex.EncodeToString(blob)))

				col := NewCollector(fc, WithCLIDirOverride(cliDir))
				st1 := makeAgyState(convID)
				status, err := col.CollectWithStatus(context.Background(), st1)
				if err != nil || status != port.CollectStatusOK {
					t.Fatalf("first collect = (%v, %v)", status, err)
				}
				if st1.AgyDB == nil || !st1.AgyDB.LastModelRedacted || st1.AgyDB.LastResponseModelFamily != "" {
					t.Fatalf("expected LastModelRedacted=true & LastResponseModelFamily=\"\", got %+v", st1.AgyDB)
				}
				_, convRoot, _, _ := col.resolveTarget(st1)
				rawCached, _, hit := fc.Read(agyDBCacheBucket, agyDBCacheKey(convRoot, convID))
				if !hit {
					t.Fatalf("expected v2 cache written for %s", tc.name)
				}
				for _, bad := range tc.forbid {
					if strings.Contains(string(rawCached), bad) || strings.Contains(st1.AgyDB.LastModelName, bad) {
						t.Fatalf("leaked sensitive token %q in cache/telemetry: name=%q cache=%s", bad, st1.AgyDB.LastModelName, string(rawCached))
					}
				}

				// Second collect hits v2 cache with 0 B-tree reads and preserves LastModelRedacted=true & PreEvaluatedSwitched==nil.
				st2 := makeAgyState(convID)
				status, err = col.CollectWithStatus(context.Background(), st2)
				if err != nil || status != port.CollectStatusOK {
					t.Fatalf("second collect = (%v, %v)", status, err)
				}
				if col.LastBTreePagesRead() != 0 {
					t.Fatalf("expected 0 B-tree reads on redacted v2 cache hit, got %d", col.LastBTreePagesRead())
				}
				if st2.AgyDB == nil || !st2.AgyDB.LastModelRedacted || st2.AgyDB.LastResponseModelFamily != "" || st2.AgyDB.PreEvaluatedSwitched != nil {
					t.Fatalf("redacted v2 cache roundtrip mismatch: %+v", st2.AgyDB)
				}
			})
		}
	})
}
