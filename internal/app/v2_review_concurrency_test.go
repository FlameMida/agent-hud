package app_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type modelConditionalSlowCollector struct {
	slowModel string
	delay     time.Duration
}

func (c *modelConditionalSlowCollector) Name() string         { return "git" }
func (c *modelConditionalSlowCollector) RequiredBy() []string { return []string{"git"} }
func (c *modelConditionalSlowCollector) Collect(ctx context.Context, st *hud.CanonicalState) error {
	if st.Model.DisplayName == c.slowModel {
		select {
		case <-time.After(c.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	st.Git = &hud.GitInfo{Branch: "main"}
	return nil
}

func TestReviewAsyncSnapshotIntakeSeqPreventsOutOfOrderOverwrite(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	diskSnap := cache.NewSessionSnapshotStore(cacheDir)
	asyncSnap := cache.NewAsyncSessionSnapshotStore(diskSnap, time.Now)
	tr, _ := i18n.NewEmbedTranslator("")

	slowCol := &modelConditionalSlowCollector{
		slowModel: "OldSlowModel",
		delay:     90 * time.Millisecond,
	}
	renderSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
		jsonc.NewStore(filepath.Join(tmp, "cfg")),
		[]port.Collector{slowCol},
		cache.NewCostLedger(cacheDir),
		cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute),
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	renderSvc.SetSessionSnapshotStore(asyncSnap)

	done1 := make(chan error, 1)
	go func() {
		_, err := renderSvc.Render(context.Background(), port.RenderRequest{
			HostID:        "claude",
			RawStdin:      []byte(`{"session_id":"race-seq","model":{"display_name":"OldSlowModel"}}`),
			WidthOverride: 120,
			CWD:           tmp,
		})
		done1 <- err
	}()

	// Let slow request enter renderCore first, then run fast newer request for same session.
	time.Sleep(20 * time.Millisecond)
	if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      []byte(`{"session_id":"race-seq","model":{"display_name":"NewFastModel"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	}); err != nil {
		t.Fatalf("fast render failed: %v", err)
	}
	if err := <-done1; err != nil {
		t.Fatalf("slow render failed: %v", err)
	}

	flushCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := asyncSnap.FlushContext(flushCtx); err != nil {
		t.Fatalf("FlushContext failed: %v", err)
	}

	got, ok := diskSnap.LoadLatest("claude", "race-seq")
	if !ok {
		t.Fatalf("expected persisted session snapshot")
	}
	if got.State.Model.DisplayName != "NewFastModel" {
		t.Fatalf("slow older request overwrote newer fast snapshot! got %q, want NewFastModel", got.State.Model.DisplayName)
	}
}

type blockingColdCollector struct {
	delay time.Duration
}

func (c *blockingColdCollector) Name() string         { return "git" }
func (c *blockingColdCollector) RequiredBy() []string { return []string{"git"} }
func (c *blockingColdCollector) Collect(ctx context.Context, st *hud.CanonicalState) error {
	select {
	case <-time.After(c.delay):
		st.Git = &hud.GitInfo{Branch: "late"}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestReviewPrepareRenderWithSWRTimeoutDeterministicallyFailsWithoutPartialCommit(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	tr, _ := i18n.NewEmbedTranslator("")

	// Run 10 iterations with SWR mounted and a cold blocking collector inside a 180ms PrepareRender deadline
	// (colCtx gets 60ms). Every single iteration MUST deterministically return context.DeadlineExceeded.
	for i := 0; i < 10; i++ {
		col := &blockingColdCollector{delay: 500 * time.Millisecond}
		swr := app.NewSWRCoordinator([]port.Collector{col}, time.Now)
		renderSvc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			jsonc.NewStore(filepath.Join(tmp, "cfg")),
			[]port.Collector{col},
			cache.NewCostLedger(cacheDir),
			cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute),
			layout.NewBuilder(tr),
			ansi.NewEmitter(),
			tr,
		)
		renderSvc.SetSWRCoordinator(swr)

		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
		_, err := renderSvc.PrepareRender(ctx, port.RenderRequest{
			HostID:        "claude",
			RawStdin:      []byte(`{"session_id":"swr-timeout","model":{"display_name":"Opus"}}`),
			WidthOverride: 120,
			CWD:           tmp,
		})
		cancel()
		_ = swr.FlushContext(context.Background())

		if err == nil {
			t.Fatalf("iteration %d: PrepareRender with SWR timed-out cold collector returned nil instead of DeadlineExceeded", i)
		}
	}
}

func TestReviewLedgerInMemoryHotPathPreviewPeriodicFlushAndQuotaLockRespect(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1797160000, 0).UTC()

	// 1. In-memory hot-path CostLedger: seed Session A ($1.00) in memory (not yet flushed to disk!).
	ledger := cache.NewCostLedger(cacheDir)
	ledger.SetInMemoryHotPath(true)
	if _, _, err := ledger.RecordAndSummarize("claude:sess-a", 1.00, now); err != nil {
		t.Fatalf("RecordAndSummarize sess-a: %v", err)
	}
	// Summarize MUST read in-memory state ($1.00) without re-reading empty disk ($0.00).
	gotToday, gotWeek, _ := ledger.Summarize(now)
	if gotToday != 1.00 || gotWeek != 1.00 {
		t.Fatalf("in-memory Summarize = ($%.2f, $%.2f), want ($1.00, $1.00)", gotToday, gotWeek)
	}

	// 2. PrepareRender (deferred commit) for Session B ($0.50) MUST preview today=$1.50 immediately
	//    on the first frame WITHOUT mutating ledger until Commit() is called!
	cfgDirB := filepath.Join(tmp, "cfg")
	if err := os.MkdirAll(cfgDirB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDirB, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, _ := i18n.NewEmbedTranslator("")
	renderSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
		jsonc.NewStore(cfgDirB),
		nil,
		ledger,
		cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute),
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	renderSvc.SetNowFn(func() time.Time { return now })

	prep, err := renderSvc.PrepareRender(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      []byte(`{"session_id":"sess-b","model":{"display_name":"Opus"},"cost":{"total_cost_usd":0.50}}`),
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("PrepareRender failed: %v", err)
	}
	plain := stripTestANSI(string(prep.Output))
	if !strings.Contains(plain, "$1.50") {
		t.Fatalf("deferred PrepareRender frame missed Session B delta (want Today $1.50), got:\n%s", plain)
	}
	// Before Commit(), ledger MUST still only contain Session A ($1.00).
	beforeCommitToday, _, _ := ledger.Summarize(now)
	if beforeCommitToday != 1.00 {
		t.Fatalf("PrepareRender mutated ledger before Commit(): today=$%.2f, want $1.00", beforeCommitToday)
	}
	prep.Commit()
	afterCommitToday, _, _ := ledger.Summarize(now)
	if afterCommitToday != 1.50 {
		t.Fatalf("after Commit() ledger today=$%.2f, want $1.50", afterCommitToday)
	}

	// 3. StartPeriodicFlush persists dirty in-memory ledger in the background and exits cleanly on ctx cancel.
	bgCtx, bgCancel := context.WithCancel(context.Background())
	stopFlush := ledger.StartPeriodicFlush(bgCtx, 25*time.Millisecond)
	deadline := time.Now().Add(500 * time.Millisecond)
	ledgerFile := filepath.Join(cacheDir, "daily-cost-v2.json")
	for time.Now().Before(deadline) {
		if _, statErr := os.Stat(ledgerFile); statErr == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	bgCancel()
	stopFlush()
	if _, statErr := os.Stat(ledgerFile); statErr != nil {
		t.Fatalf("periodic background flush did not persist daily-cost-v2.json: %v", statErr)
	}

	// 4. QuotaSnapshotStore.SaveObserved MUST respect held file lock instead of performing unlocked RMW.
	qStore := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	lockPath := filepath.Join(cacheDir, "quota-snapshot-v2-provider-anthropic.json.lock")
	unlock, lErr := paths.AcquireFileLock(lockPath, 10*time.Second, time.Second)
	if lErr != nil {
		t.Fatalf("acquire test lock: %v", lErr)
	}
	defer unlock()
	saveErr := qStore.SaveObserved("provider-anthropic", []hud.QuotaBucket{{ID: "5h", Ratio: hud.MetricRatio{UsedPct: 50, HasPct: true}}}, now, now)
	if saveErr == nil {
		t.Fatalf("SaveObserved succeeded despite held file lock (bypassed lock!)")
	}
}
