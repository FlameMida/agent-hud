package app_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

func boolPtrT02(v bool) *bool      { return &v }
func f64PtrT02(v float64) *float64 { return &v }

// ── Spy implementations strictly conforming to real port interfaces ──

type spyArbitratedQuotaStore struct {
	inner          port.ArbitratedQuotaSnapshotStore
	loadArbCalls   atomic.Int64
	loadFreshCalls atomic.Int64
	saveArbCalls   atomic.Int64
	saveCalls      atomic.Int64
	listAllCalls   atomic.Int64
}

func (s *spyArbitratedQuotaStore) Save(scopeKey string, quotas []hud.QuotaBucket, now time.Time) error {
	s.saveCalls.Add(1)
	return s.inner.Save(scopeKey, quotas, now)
}
func (s *spyArbitratedQuotaStore) LoadFresh(scopeKey string, now time.Time) ([]hud.QuotaBucket, bool) {
	s.loadFreshCalls.Add(1)
	return s.inner.LoadFresh(scopeKey, now)
}
func (s *spyArbitratedQuotaStore) ListAll(now time.Time) []port.ScopedQuotaSnapshot {
	s.listAllCalls.Add(1)
	return s.inner.ListAll(now)
}
func (s *spyArbitratedQuotaStore) SaveArbitrated(scopeKey string, obs []hud.QuotaObservation, now time.Time) ([]hud.QuotaBucket, error) {
	s.saveArbCalls.Add(1)
	return s.inner.SaveArbitrated(scopeKey, obs, now)
}
func (s *spyArbitratedQuotaStore) LoadArbitratedState(scopeKey string, now time.Time) (map[string]hud.QuotaBucketState, bool) {
	s.loadArbCalls.Add(1)
	return s.inner.LoadArbitratedState(scopeKey, now)
}

var _ port.ArbitratedQuotaSnapshotStore = (*spyArbitratedQuotaStore)(nil)

type spySyncTriggerT02 struct {
	mu   sync.Mutex
	reqs []port.BackgroundSyncRequest
}

func (s *spySyncTriggerT02) Trigger(req port.BackgroundSyncRequest) error {
	s.mu.Lock()
	s.reqs = append(s.reqs, req)
	s.mu.Unlock()
	return nil
}
func (s *spySyncTriggerT02) countTarget(target string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.reqs {
		if r.Target == target {
			n++
		}
	}
	return n
}

type spyCostStateStoreT02 struct {
	inner             port.CostStateStore
	loadCalls         atomic.Int64
	saveCalls         atomic.Int64
	appendOutboxCalls atomic.Int64
	ackOutboxCalls    atomic.Int64
	pruneCalls        atomic.Int64
}

func (s *spyCostStateStoreT02) Load(hostID, sessionID string) (port.CostState, bool) {
	s.loadCalls.Add(1)
	if s.inner == nil {
		return port.CostState{}, false
	}
	return s.inner.Load(hostID, sessionID)
}
func (s *spyCostStateStoreT02) Save(st port.CostState, now time.Time) error {
	s.saveCalls.Add(1)
	if s.inner == nil {
		return nil
	}
	return s.inner.Save(st, now)
}
func (s *spyCostStateStoreT02) AppendOutbox(hostID, sessionID string, entry port.LedgerOutboxEntry, now time.Time) error {
	s.appendOutboxCalls.Add(1)
	if s.inner == nil {
		return nil
	}
	return s.inner.AppendOutbox(hostID, sessionID, entry, now)
}
func (s *spyCostStateStoreT02) AckOutbox(hostID, sessionID string, acked []string, now time.Time) error {
	s.ackOutboxCalls.Add(1)
	if s.inner == nil {
		return nil
	}
	return s.inner.AckOutbox(hostID, sessionID, acked, now)
}
func (s *spyCostStateStoreT02) Prune(now time.Time) error {
	s.pruneCalls.Add(1)
	if s.inner == nil {
		return nil
	}
	return s.inner.Prune(now)
}
func (s *spyCostStateStoreT02) totalCalls() int64 {
	return s.loadCalls.Load() + s.saveCalls.Load() + s.appendOutboxCalls.Load() + s.ackOutboxCalls.Load() + s.pruneCalls.Load()
}
func (s *spyCostStateStoreT02) reset() {
	s.loadCalls.Store(0)
	s.saveCalls.Store(0)
	s.appendOutboxCalls.Store(0)
	s.ackOutboxCalls.Store(0)
	s.pruneCalls.Store(0)
}

var _ port.CostStateStore = (*spyCostStateStoreT02)(nil)

type spyLedgerStoreT02 struct {
	inner                   *cache.CostLedger
	recordAndSummarizeCalls atomic.Int64
	flushCalls              atomic.Int64
	summarizeCalls          atomic.Int64
	applyOutboxBatchCalls   atomic.Int64
	recordSessionCostCalls  atomic.Int64
	previewSessionCostCalls atomic.Int64
	flushWithContextCalls   atomic.Int64
	previewOutboxBatchCalls atomic.Int64
	previewSummaryCalls     atomic.Int64
}

func (s *spyLedgerStoreT02) RecordAndSummarize(sessionID string, sessionUSD float64, now time.Time) (float64, float64, error) {
	s.recordAndSummarizeCalls.Add(1)
	return s.inner.RecordAndSummarize(sessionID, sessionUSD, now)
}
func (s *spyLedgerStoreT02) Flush(now time.Time) error {
	s.flushCalls.Add(1)
	return s.inner.Flush(now)
}
func (s *spyLedgerStoreT02) Summarize(now time.Time) (float64, float64, int) {
	s.summarizeCalls.Add(1)
	return s.inner.Summarize(now)
}
func (s *spyLedgerStoreT02) SetPolicyVerifier(v port.PricingPolicyVerifier) {
	s.inner.SetPolicyVerifier(v)
}
func (s *spyLedgerStoreT02) ApplyOutboxBatch(commits []port.LedgerOutboxCommit, now time.Time) ([]string, float64, float64, error) {
	s.applyOutboxBatchCalls.Add(1)
	return s.inner.ApplyOutboxBatch(commits, now)
}
func (s *spyLedgerStoreT02) RecordSessionCost(commit port.LedgerOutboxCommit, now time.Time) (float64, float64, error) {
	s.recordSessionCostCalls.Add(1)
	return s.inner.RecordSessionCost(commit, now)
}
func (s *spyLedgerStoreT02) PreviewSessionCost(commit port.LedgerOutboxCommit, now time.Time) (float64, float64) {
	s.previewSessionCostCalls.Add(1)
	return s.inner.PreviewSessionCost(commit, now)
}
func (s *spyLedgerStoreT02) FlushWithContext(ctx context.Context, now time.Time) error {
	s.flushWithContextCalls.Add(1)
	return s.inner.FlushWithContext(ctx, now)
}
func (s *spyLedgerStoreT02) PreviewOutboxBatch(commits []port.LedgerOutboxCommit, now time.Time) (float64, float64) {
	s.previewOutboxBatchCalls.Add(1)
	return s.inner.PreviewOutboxBatch(commits, now)
}
func (s *spyLedgerStoreT02) PreviewSummary(sessionID string, sessionUSD float64, now time.Time) (float64, float64) {
	s.previewSummaryCalls.Add(1)
	return s.inner.PreviewSummary(sessionID, sessionUSD, now)
}
func (s *spyLedgerStoreT02) totalCalls() int64 {
	return s.recordAndSummarizeCalls.Load() +
		s.flushCalls.Load() +
		s.summarizeCalls.Load() +
		s.applyOutboxBatchCalls.Load() +
		s.recordSessionCostCalls.Load() +
		s.previewSessionCostCalls.Load() +
		s.flushWithContextCalls.Load() +
		s.previewOutboxBatchCalls.Load() +
		s.previewSummaryCalls.Load()
}
func (s *spyLedgerStoreT02) reset() {
	s.recordAndSummarizeCalls.Store(0)
	s.flushCalls.Store(0)
	s.summarizeCalls.Store(0)
	s.applyOutboxBatchCalls.Store(0)
	s.recordSessionCostCalls.Store(0)
	s.previewSessionCostCalls.Store(0)
	s.flushWithContextCalls.Store(0)
	s.previewOutboxBatchCalls.Store(0)
	s.previewSummaryCalls.Store(0)
}

var _ port.VersionedLedgerStore = (*spyLedgerStoreT02)(nil)

type staticCfgStoreT02 struct {
	prof config.Profile
}

func (s *staticCfgStoreT02) LoadEffective(_, _ string) (config.Profile, []config.SecurityWarning, error) {
	return config.CloneProfile(s.prof), nil, nil
}
func (s *staticCfgStoreT02) Set(bool, string, map[string]string) error { return nil }
func (s *staticCfgStoreT02) Unset(bool, string, []string) error        { return nil }
func (s *staticCfgStoreT02) Undo(bool, string) error                   { return nil }
func (s *staticCfgStoreT02) Reset(bool, string) error                  { return nil }
func (s *staticCfgStoreT02) SchemaJSON() []byte                        { return []byte("{}") }
func (s *staticCfgStoreT02) LoadEditable(bool, string) (port.EditableConfig, error) {
	return port.EditableConfig{}, nil
}
func (s *staticCfgStoreT02) SaveDraft(bool, string, config.Profile, config.Profile, string, bool) (string, error) {
	return "", nil
}

// ── Test 1: Quota Split Slots Trigger LoadFresh + Agy BYOM Gate ──

func TestQuotaSplitSlotsTriggerLoadFreshAndAgyBYOMGate(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tr, _ := i18n.NewEmbedTranslator("")

	cases := []struct {
		name         string
		rows         []config.RowSpec
		hide         []string
		wantLoad     bool
		wantSync     bool
		wantOutQuota bool
	}{
		{
			name:         "legacy_quota_slot",
			rows:         []config.RowSpec{{Left: []string{"model"}, Right: []string{"quota"}}},
			wantLoad:     true,
			wantSync:     true,
			wantOutQuota: true,
		},
		{
			name:         "only_quota_primary",
			rows:         []config.RowSpec{{Left: []string{"model"}, Right: []string{"quota:primary"}}},
			wantLoad:     true,
			wantSync:     true,
			wantOutQuota: true,
		},
		{
			name:         "only_quota_secondary",
			rows:         []config.RowSpec{{Left: []string{"model"}, Right: []string{"quota:secondary"}}},
			wantLoad:     true,
			wantSync:     true,
			wantOutQuota: false, // T01 compat dispatch keeps quota:secondary empty until T03/T04, but capability triggers load!
		},
		{
			name: "dual_slots",
			rows: []config.RowSpec{
				{Left: []string{"model"}, Right: []string{"quota:primary"}},
				{Left: []string{"project"}, Right: []string{"quota:secondary"}},
			},
			wantLoad:     true,
			wantSync:     true,
			wantOutQuota: true,
		},
		{
			name:         "all_hidden_no_inline_quota",
			rows:         []config.RowSpec{{Left: []string{"model"}, Right: []string{"quota:primary"}}},
			hide:         []string{"quota"},
			wantLoad:     false,
			wantSync:     false,
			wantOutQuota: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			cacheDir := filepath.Join(tmp, "cache")
			realQuota := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
			spyQuota := &spyArbitratedQuotaStore{inner: realQuota}
			syncSpy := &spySyncTriggerT02{}

			// Seed subscription snapshot for alice@example.com under agy-<hash>
			agyEmail := "alice@example.com"
			normAgy := agy.NewNormalizer()
			seedState, _ := normAgy.Normalize([]byte(`{"email":"alice@example.com","plan_tier":"PRO"}`), nil)
			scopeKey := hud.QuotaScopeKey("agy", "", "", seedState.BillingMode, seedState.Session.AccountEmailHash)
			if scopeKey == "" {
				t.Fatalf("empty agy scope key")
			}
			_, err := realQuota.SaveArbitrated(scopeKey, []hud.QuotaObservation{{
				BucketID:       "gemini-5h",
				Label:          "Gemini 5h",
				SourceKind:     hud.QuotaSourceAuthoritative,
				ObservedAtUnix: now.Add(-30 * time.Second).Unix(),
				SavedAtUnix:    now.Add(-30 * time.Second).Unix(),
				UsedPct:        42,
				HasPct:         true,
				ResetInSec:     7200,
			}}, now)
			if err != nil {
				t.Fatalf("seed quota: %v", err)
			}

			txPath := filepath.Join(tmp, "agy.jsonl")
			nonBYOM := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-20T12:00:00Z","model":"gemini-2.5-pro","input_tokens":100,"output_tokens":50}` + "\n"
			if err := os.WriteFile(txPath, []byte(nonBYOM), 0o600); err != nil {
				t.Fatal(err)
			}

			prof, _ := config.PresetProfile("full")
			prof.Layout.Rows = tc.rows
			prof.ExplicitWideRows = true
			width := 120
			if len(tc.hide) > 0 {
				prof.Layout.Narrow.HideSegments = tc.hide
				prof.ExplicitHideSegments = true
				width = 80
			}

			trCol := transcript.NewCollector(cache.NewFileCache(cacheDir), transcript.WithNowFn(func() time.Time { return now }))
			svc := app.NewRenderService(
				map[string]port.HostNormalizer{"agy": normAgy},
				&staticCfgStoreT02{prof: prof},
				[]port.Collector{trCol},
				nil,
				spyQuota,
				layout.NewBuilder(tr),
				ansi.NewEmitter(),
				tr,
			)
			svc.SetNowFn(func() time.Time { return now })
			svc.SetSyncTrigger(syncSpy)

			stdinBytes, _ := json.Marshal(map[string]any{
				"email":           agyEmail,
				"plan_tier":       "PRO",
				"session_id":      "agy-s1",
				"transcript_path": txPath,
				"model":           map[string]any{"id": "gemini-2.5-pro", "display_name": "Gemini 2.5 Pro"},
			})

			out, err := svc.Render(context.Background(), port.RenderRequest{
				HostID:        "agy",
				RawStdin:      stdinBytes,
				WidthOverride: width,
				CWD:           tmp,
			})
			if err != nil {
				t.Fatalf("Render: %v", err)
			}

			if tc.wantLoad {
				if spyQuota.loadFreshCalls.Load() == 0 && spyQuota.loadArbCalls.Load() == 0 {
					t.Fatalf("expected quota snapshot read for %s, got loadFresh=0 loadArb=0", tc.name)
				}
			} else {
				if spyQuota.loadArbCalls.Load() != 0 || spyQuota.loadFreshCalls.Load() != 0 {
					t.Fatalf("hidden quota with no inline quota MUST NOT call LoadArbitratedState(%d) or LoadFresh(%d)",
						spyQuota.loadArbCalls.Load(), spyQuota.loadFreshCalls.Load())
				}
			}
			if tc.wantOutQuota && !strings.Contains(string(out), "42%") {
				t.Fatalf("expected rendered output to contain 42%% quota, got %q", string(out))
			}

			// BYOM switch check: append BYOM line -> must NOT borrow, write, or sync old subscription snapshot.
			if tc.wantLoad {
				byomTx := filepath.Join(tmp, "agy-byom.jsonl")
				byomLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-20T12:00:01Z","model":"byom/claude-sonnet-4-5","input_tokens":100,"output_tokens":50}` + "\n"
				if err := os.WriteFile(byomTx, []byte(byomLine), 0o600); err != nil {
					t.Fatal(err)
				}
				spyQuota.loadFreshCalls.Store(0)
				spyQuota.saveArbCalls.Store(0)
				beforeSync := syncSpy.countTarget("quota")
				byomStdin, _ := json.Marshal(map[string]any{
					"email":           agyEmail,
					"plan_tier":       "PRO",
					"session_id":      "agy-s-byom",
					"transcript_path": byomTx,
					"model":           map[string]any{"id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
				})
				outByom, err := svc.Render(context.Background(), port.RenderRequest{
					HostID:        "agy",
					RawStdin:      byomStdin,
					WidthOverride: 120,
					CWD:           tmp,
				})
				if err != nil {
					t.Fatalf("BYOM render: %v", err)
				}
				if strings.Contains(string(outByom), "42%") {
					t.Fatalf("BYOM session borrowed old subscription quota 42%%: %q", string(outByom))
				}
				if spyQuota.saveArbCalls.Load() != 0 {
					t.Fatalf("BYOM session wrote quota snapshot: saveArb=%d", spyQuota.saveArbCalls.Load())
				}
				if syncSpy.countTarget("quota") != beforeSync {
					t.Fatalf("BYOM session triggered background quota sync")
				}
			}
		})
	}
}

// ── Test 2: Default cost.enabled=false Zero Ledger/CostState IO + Three Context Fixtures ──

func TestDefaultCostDisabledZeroLedgerIOAndThreeContextFixtures(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tr, _ := i18n.NewEmbedTranslator("")

	// Positive control: cost.enabled=true MUST hit both CostStateStore and LedgerStore spies.
	t.Run("PositiveControl_CostEnabledTrueCapturesSpyCalls", func(t *testing.T) {
		dir := t.TempDir()
		csSpy := &spyCostStateStoreT02{inner: cache.NewCostStateStore(dir)}
		lgSpy := &spyLedgerStoreT02{inner: cache.NewCostLedger(dir)}
		cat := pricing.BuiltinCatalog()
		resolver := app.NewCostResolver(&stubCatalogStore{cat: cat, ok: true}, csSpy, lgSpy)

		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		st := &hud.CanonicalState{
			HostID:    "claude",
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "ctrl-s1"},
			SourceGen: 1,
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000, Output: 100_000}},
			},
		}
		cand := resolver.EvaluateReadOnlyWithPolicy(st, prof, "global", "h1", now)
		if !cand.ShouldCommit || !cand.HasSession {
			t.Fatalf("positive control expected ShouldCommit & HasSession, got %+v", cand)
		}
		if _, _, err := resolver.CommitCandidate(cand, now); err != nil {
			t.Fatalf("positive control commit: %v", err)
		}
		if csSpy.totalCalls() == 0 || lgSpy.totalCalls() == 0 {
			t.Fatalf("positive control spy missed calls: cs=%d lg=%d", csSpy.totalCalls(), lgSpy.totalCalls())
		}
	})

	// Fixture A: Resolver + Catalog ContextWindow (1_048_576) with default cost.enabled=false
	t.Run("FixtureA_ResolverCatalogContextWindow_ZeroLedgerIO", func(t *testing.T) {
		dir := t.TempDir()
		csSpy := &spyCostStateStoreT02{inner: cache.NewCostStateStore(dir)}
		lgSpy := &spyLedgerStoreT02{inner: cache.NewCostLedger(dir)}

		cat := pricing.BuiltinCatalog()
		m := cat.Models["gemini-4-neon"]
		m.ContextWindow = 1_048_576
		cat.Models["gemini-4-neon"] = m
		resolver := app.NewCostResolver(&stubCatalogStore{cat: cat, ok: true}, csSpy, lgSpy)

		prof, _ := config.PresetProfile("full") // default CostEnabled() == false
		prof.Context.BudgetMode = "physical"
		st := &hud.CanonicalState{
			HostID:    "agy",
			Model:     hud.ModelInfo{ID: "gemini-4-neon"},
			Workspace: hud.WorkspaceInfo{SessionID: "fix-a"},
			Context:   hud.MetricRatio{Used: 524_288},
			Cost:      &hud.CostInfo{SessionUSD: 1.23, HasSession: true, Source: "host"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"gemini-4-neon": {Normal: hud.TokenPricingVector{UncachedInput: 500_000, Output: 50_000}},
			},
		}
		cand := resolver.EvaluateReadOnlyWithPolicy(st, prof, "global", "h1", now)
		if cand.ContextLimit != 1_048_576 {
			t.Fatalf("FixtureA ContextLimit=%d, want 1048576", cand.ContextLimit)
		}
		if cand.ShouldCommit {
			t.Fatalf("FixtureA ShouldCommit MUST be false when cost.enabled=false")
		}
		if cand.HasSession {
			t.Fatalf("FixtureA HasSession MUST be false when cost.enabled=false")
		}
		_ = app.EvaluateTelemetryReadOnly(st, prof, app.TelemetryReadOnlyDeps{CostResolver: resolver}, now)
		if st.Context.Limit != 1_048_576 {
			t.Fatalf("FixtureA physical applied state.Context.Limit=%d, want 1048576", st.Context.Limit)
		}
		// Paired default autoCompact check (without Agy DB): preserves PhysicalLimit=1_048_576 in diagnostics with zero ledger/cost-state IO.
		profAuto, _ := config.PresetProfile("full")
		stAuto := &hud.CanonicalState{
			HostID:    "agy",
			Model:     hud.ModelInfo{ID: "gemini-4-neon"},
			Workspace: hud.WorkspaceInfo{SessionID: "fix-a-auto"},
			Context:   hud.MetricRatio{Used: 524_288},
		}
		_ = app.EvaluateTelemetryReadOnly(stAuto, profAuto, app.TelemetryReadOnlyDeps{CostResolver: resolver}, now)
		if stAuto.ContextDiagnostics == nil || stAuto.ContextDiagnostics.PhysicalLimit != 1_048_576 {
			t.Fatalf("FixtureA autoCompact PhysicalLimit mismatch: %+v", stAuto.ContextDiagnostics)
		}
		if st.Cost != nil {
			t.Fatalf("FixtureA state.Cost MUST be nil when cost.enabled=false, got %+v", st.Cost)
		}
		if csSpy.totalCalls() != 0 {
			t.Fatalf("FixtureA CostStateStore MUST have 0 calls, got %d (load=%d save=%d append=%d ack=%d prune=%d)",
				csSpy.totalCalls(), csSpy.loadCalls.Load(), csSpy.saveCalls.Load(), csSpy.appendOutboxCalls.Load(), csSpy.ackOutboxCalls.Load(), csSpy.pruneCalls.Load())
		}
		if lgSpy.totalCalls() != 0 {
			t.Fatalf("FixtureA LedgerStore MUST have 0 calls, got %d", lgSpy.totalCalls())
		}
	})

	// Fixture B: Resolver + pricing.overrides ContextWindow (2_097_152) with default cost.enabled=false
	t.Run("FixtureB_ResolverOverrideContextWindow_ZeroLedgerIO", func(t *testing.T) {
		dir := t.TempDir()
		csSpy := &spyCostStateStoreT02{inner: cache.NewCostStateStore(dir)}
		lgSpy := &spyLedgerStoreT02{inner: cache.NewCostLedger(dir)}
		cat := pricing.BuiltinCatalog()
		resolver := app.NewCostResolver(&stubCatalogStore{cat: cat, ok: true}, csSpy, lgSpy)

		prof, _ := config.PresetProfile("full")
		prof.Pricing.Overrides = map[string]config.PricingOverrideSpec{
			"gemini-4-neon": {ContextWindow: i64Ptr(2_097_152), Input: f64PtrT02(5.0)},
		}
		st := &hud.CanonicalState{
			HostID:    "claude",
			Model:     hud.ModelInfo{ID: "gemini-4-neon"},
			Workspace: hud.WorkspaceInfo{SessionID: "fix-b"},
			Context:   hud.MetricRatio{Used: 524_288},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"gemini-4-neon": {Normal: hud.TokenPricingVector{UncachedInput: 500_000}},
			},
		}
		_ = app.EvaluateTelemetryReadOnly(st, prof, app.TelemetryReadOnlyDeps{CostResolver: resolver}, now)
		if st.Context.Limit != 2_097_152 || st.Context.LimitSource != "override" {
			t.Fatalf("FixtureB override win failed: limit=%d src=%q", st.Context.Limit, st.Context.LimitSource)
		}
		if st.Cost != nil {
			t.Fatalf("FixtureB state.Cost MUST be nil, got %+v", st.Cost)
		}
		if csSpy.totalCalls() != 0 || lgSpy.totalCalls() != 0 {
			t.Fatalf("FixtureB zero-IO violated: cs=%d lg=%d", csSpy.totalCalls(), lgSpy.totalCalls())
		}
	})

	// Fixture C: No resolver (costResolver == nil) + host direct total_cost_usd
	t.Run("FixtureC_NoResolverHostDirectCost_ZeroLedgerFileAndNilSnapshotCost", func(t *testing.T) {
		dir := t.TempDir()
		cacheDir := filepath.Join(dir, "cache")
		lgSpy := &spyLedgerStoreT02{inner: cache.NewCostLedger(cacheDir)}
		snapStore := cache.NewSessionSnapshotStore(cacheDir)
		cfgStore := jsonc.NewStore(filepath.Join(dir, "cfg")) // default cost.enabled=false

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			cfgStore,
			nil,
			lgSpy,
			nil,
			layout.NewBuilder(tr),
			ansi.NewEmitter(),
			tr,
		)
		svc.SetSessionSnapshotStore(snapStore)
		svc.SetNowFn(func() time.Time { return now })

		stdinBytes := []byte(`{
			"session_id": "fix-c",
			"cwd": "/tmp",
			"model": {"id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
			"context_window": {"current_usage": {"input_tokens": 50000}},
			"cost": {"total_cost_usd": 2.75}
		}`)
		_, err := svc.Render(context.Background(), port.RenderRequest{
			HostID:        "claude",
			RawStdin:      stdinBytes,
			WidthOverride: 120,
			CWD:           dir,
		})
		if err != nil {
			t.Fatalf("FixtureC render: %v", err)
		}
		if lgSpy.totalCalls() != 0 {
			t.Fatalf("FixtureC ledger MUST have 0 calls, got %d", lgSpy.totalCalls())
		}
		if _, err := os.Stat(filepath.Join(cacheDir, "daily-cost-v2.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("FixtureC daily-cost-v2.json MUST NOT be created, stat err=%v", err)
		}
		snap, ok := snapStore.LoadLatest("claude", "fix-c")
		if !ok {
			t.Fatalf("FixtureC expected session snapshot saved")
		}
		if snap.State.Cost != nil {
			t.Fatalf("FixtureC SessionSnapshot.State.Cost MUST be nil, got %+v", snap.State.Cost)
		}
		if snap.State.Context.Limit <= 0 {
			t.Fatalf("FixtureC static context window fallback must still populate Limit, got %+v", snap.State.Context)
		}
	})
}

// ── Test 3: Inspect Cost Disabled Explicit Display & TTFT Preservation ──

func TestInspectCostDisabledExplicitDisplayAndTTFTPreservation(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	tr, _ := i18n.NewEmbedTranslator("")

	t.Run("WithHistoricalSnapshotAndTTFT", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		cfgDir := filepath.Join(tmp, "cfg")
		workDir := filepath.Join(tmp, "repo")
		_ = os.MkdirAll(workDir, 0o755)

		cfgStore := jsonc.NewStore(cfgDir) // default cost.enabled = false
		snapStore := cache.NewSessionSnapshotStore(cacheDir)
		csSpy := &spyCostStateStoreT02{inner: cache.NewCostStateStore(cacheDir)}
		lgSpy := &spyLedgerStoreT02{inner: cache.NewCostLedger(cacheDir)}
		cat := pricing.BuiltinCatalog()
		resolver := app.NewCostResolver(&stubCatalogStore{cat: cat, ok: true}, csSpy, lgSpy)

		// Save Pi snapshot with historical Cost + measured TTFT
		piSnap := port.SessionSnapshot{
			SchemaVersion:  1,
			CapturedAtUnix: now.Add(-5 * time.Second).Unix(),
			HostID:         "pi",
			SessionID:      "pi-ttft-1",
			CWD:            workDir,
			State: hud.CanonicalState{
				HostID:    "pi",
				Model:     hud.ModelInfo{ID: "claude-sonnet-4-5", DisplayName: "Sonnet 4.5"},
				Workspace: hud.WorkspaceInfo{CWD: workDir, SessionID: "pi-ttft-1"},
				Cost:      &hud.CostInfo{SessionUSD: 4.50, HasSession: true, TodayUSD: 9.00, HasToday: true, Source: "host"},
				Speed: &hud.SpeedInfo{
					CurrentTokSec:     74.2,
					CurrentProvenance: hud.SpeedProvenanceMeasured,
					SessionAvgTokSec:  62.0,
					SampleCount:       3,
					TTFTMs:            310,
					TTFTProvenance:    hud.SpeedProvenanceMeasured,
				},
			},
		}
		if err := snapStore.SaveIfChanged(piSnap, now); err != nil {
			t.Fatal(err)
		}
		// Save Claude snapshot with estimated TTFT
		clSnap := port.SessionSnapshot{
			SchemaVersion:  1,
			CapturedAtUnix: now.Add(-2 * time.Second).Unix(),
			HostID:         "claude",
			SessionID:      "cl-ttft-1",
			CWD:            workDir,
			State: hud.CanonicalState{
				HostID:    "claude",
				Model:     hud.ModelInfo{ID: "claude-opus-4-6", DisplayName: "Opus 4.6"},
				Workspace: hud.WorkspaceInfo{CWD: workDir, SessionID: "cl-ttft-1"},
				Cost:      &hud.CostInfo{SessionUSD: 2.25, HasSession: true, Source: "host"},
				Speed: &hud.SpeedInfo{
					CurrentTokSec:     48.0,
					CurrentProvenance: hud.SpeedProvenanceEstimated,
					TTFTMs:            420,
					TTFTProvenance:    hud.SpeedProvenanceEstimated,
				},
			},
		}
		if err := snapStore.SaveIfChanged(clSnap, now); err != nil {
			t.Fatal(err)
		}

		inspectSvc := app.NewInspectService(snapStore, nil, lgSpy, nil)
		inspectSvc.SetConfigStore(cfgStore)
		inspectSvc.SetCostResolver(resolver)
		inspectSvc.SetTranslator(tr)
		inspectSvc.SetNowFn(func() time.Time { return now })

		repPi, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{
			HostID:    "pi",
			SessionID: "pi-ttft-1",
			CWD:       workDir,
		})
		if err != nil {
			t.Fatalf("Inspect Pi: %v", err)
		}
		if repPi.CostEnabled {
			t.Fatalf("InspectReport.CostEnabled MUST be false when cost.enabled=false")
		}
		rawJSON, _ := json.Marshal(repPi)
		var m map[string]any
		_ = json.Unmarshal(rawJSON, &m)
		if val, exists := m["costEnabled"]; !exists || val != false {
			t.Fatalf("InspectReport JSON MUST include \"costEnabled\":false, got %s", string(rawJSON))
		}
		if repPi.State.Cost != nil {
			t.Fatalf("InspectReport.State.Cost MUST be nil when cost.enabled=false, got %+v", repPi.State.Cost)
		}
		if lgSpy.summarizeCalls.Load() != 0 {
			t.Fatalf("Inspect MUST NOT call Ledger.Summarize when cost.enabled=false, got %d", lgSpy.summarizeCalls.Load())
		}
		if csSpy.loadCalls.Load() != 0 {
			t.Fatalf("Inspect MUST NOT call CostState.Load (BoundChannelHost) when cost.enabled=false, got %d", csSpy.loadCalls.Load())
		}
		if repPi.State.Speed == nil || repPi.State.Speed.TTFTMs != 310 || repPi.State.Speed.TTFTProvenance != hud.SpeedProvenanceMeasured {
			t.Fatalf("Pi measured TTFT must be preserved: %+v", repPi.State.Speed)
		}

		plain := tui.FormatInspectPlain(repPi, tr, "en")
		if strings.Contains(plain, "$0.00") {
			t.Fatalf("FormatInspectPlain MUST show disabled notice instead of $0.00 when cost.enabled=false:\n%s", plain)
		}
		if !strings.Contains(plain, "ttft=310ms (measured)") {
			t.Fatalf("FormatInspectPlain MUST preserve Pi measured TTFT:\n%s", plain)
		}

		// Claude estimated TTFT check
		repCl, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{
			HostID:    "claude",
			SessionID: "cl-ttft-1",
			CWD:       workDir,
		})
		if err != nil {
			t.Fatalf("Inspect Claude: %v", err)
		}
		if repCl.State.Speed == nil || repCl.State.Speed.TTFTMs != 420 || repCl.State.Speed.TTFTProvenance != hud.SpeedProvenanceEstimated {
			t.Fatalf("Claude estimated TTFT must be preserved: %+v", repCl.State.Speed)
		}
		if repCl.State.Cost != nil {
			t.Fatalf("Claude Inspect State.Cost must be nil when disabled")
		}

		// TUI view must NOT display $0.00 when disabled
		model := tui.NewInspectModel(tui.Deps{Inspect: inspectSvc, Translator: tr}, tui.InspectOptions{
			CWD:           workDir,
			Host:          "pi",
			SessionID:     "pi-ttft-1",
			Locale:        "en",
			ReducedMotion: true,
		})
		v := model.View().Content
		if strings.Contains(v, "$0.00") {
			t.Fatalf("TUI Inspect view MUST NOT show $0.00 when cost.enabled=false:\n%s", v)
		}
	})

	t.Run("EmptyFallbackAndTrustedCWDOrder", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		cfgDir := filepath.Join(tmp, "cfg")
		workDir := filepath.Join(tmp, "ws-disable")
		_ = os.MkdirAll(workDir, 0o755)
		_ = os.MkdirAll(cfgDir, 0o755)

		// Global enabled=true, workspace overrides cost.enabled=false
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600)
		_ = os.WriteFile(filepath.Join(workDir, ".agent-hud.jsonc"), []byte(`{"cost":{"enabled":false}}`), 0o600)

		cfgStore := jsonc.NewStore(cfgDir)
		snapStore := cache.NewSessionSnapshotStore(cacheDir)
		lgSpy := &spyLedgerStoreT02{inner: cache.NewCostLedger(cacheDir)}

		inspectSvc := app.NewInspectService(snapStore, nil, lgSpy, nil)
		inspectSvc.SetConfigStore(cfgStore)
		inspectSvc.SetNowFn(func() time.Time { return now })

		rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{CWD: workDir})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.FallbackEmpty {
			t.Fatalf("expected FallbackEmpty=true")
		}
		if lgSpy.summarizeCalls.Load() != 0 {
			t.Fatalf("workspace cost.enabled=false MUST skip Ledger.Summarize, got %d", lgSpy.summarizeCalls.Load())
		}
	})
}

// ── Test 4: Pi Same-Leaf Same-Rev-Different-Leaf & Higher-Base-Rev Authoritative Resync ──

func TestPiSameLeafSameRevDifferentLeafTriggersAuthoritativeResync(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tr, _ := i18n.NewEmbedTranslator("")

	cases := []struct {
		name       string
		baseRev    uint64
		baseLeaf   string
		targetLeaf string
	}{
		{
			name:       "same_rev_different_base_leaf",
			baseRev:    5,
			baseLeaf:   "A",
			targetLeaf: "B",
		},
		{
			name:       "ahead_base_rev_same_leaf",
			baseRev:    6,
			baseLeaf:   "B",
			targetLeaf: "B",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			cacheDir := filepath.Join(tmp, "cache")
			cfgDir := filepath.Join(tmp, "cfg")
			_ = os.MkdirAll(cfgDir, 0o755)
			_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600)

			csStore := cache.NewCostStateStore(cacheDir)
			ledger := cache.NewCostLedger(cacheDir)
			cfgStore := jsonc.NewStore(cfgDir)
			cat := pricing.BuiltinCatalog()
			resolver := app.NewCostResolver(&stubCatalogStore{cat: cat, ok: true}, csStore, ledger)

			// Seed disk CostState at (StateRevision=5, LastLeafEntryID="B", LastBranchPathHash="hash-B")
			if err := csStore.Save(port.CostState{
				HostID:             "pi",
				SessionID:          "pi-resync-1",
				SourceGen:          1,
				StateRevision:      5,
				LastLeafEntryID:    "B",
				LastBranchDepth:    3,
				LastBranchPathHash: "hash-B",
				AccumulatedNano:    2_000_000_000,
				LastPricingSource:  "catalog",
				LastTrustTier:      3,
			}, now); err != nil {
				t.Fatal(err)
			}

			svc := app.NewRenderService(
				map[string]port.HostNormalizer{"pi": pi.NewNormalizer()},
				cfgStore,
				nil,
				ledger,
				nil,
				layout.NewBuilder(tr),
				ansi.NewEmitter(),
				tr,
			)
			svc.SetCostResolver(resolver)
			svc.SetNowFn(func() time.Time { return now })

			// Spin up real daemon.Server over short /tmp Unix socket (macOS sun_path < 104B) to test full wire JSON contract
			sockDir, err := os.MkdirTemp("/tmp", "ahud-t02-*")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
			sockPath := filepath.Join(sockDir, "d.sock")
			srv := daemon.NewServer(daemon.ServerConfig{
				SocketPath:  sockPath,
				CacheDir:    cacheDir,
				IdleTimeout: 5 * time.Second,
				Version:     "2.1.0",
				Render:      svc,
				Ledger:      ledger,
				CostState:   csStore,
			})
			ctx, cancel := context.WithCancel(context.Background())
			errCh := make(chan error, 1)
			go func() { errCh <- srv.Run(ctx) }()
			defer func() {
				cancel()
				<-errCh
			}()

			// Wait for socket ready
			var conn net.Conn
			for i := 0; i < 40; i++ {
				c, err := daemon.Dial(ctx, sockPath, 100*time.Millisecond)
				if err == nil {
					conn = c
					break
				}
				time.Sleep(15 * time.Millisecond)
			}
			if conn == nil {
				t.Fatalf("failed to connect to test daemon")
			}
			defer func() { _ = conn.Close() }()

			piPayload, _ := json.Marshal(map[string]any{
				"session_id":     "pi-resync-1",
				"cwd":            tmp,
				"terminal_width": 120,
				"model":          map[string]any{"id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
				"branch_proof": map[string]any{
					"baseStateRevision":    tc.baseRev,
					"baseLeafEntryId":      tc.baseLeaf,
					"leafEntryId":          tc.targetLeaf,
					"branchDepth":          3,
					"branchPathHash":       "hash-B",
					"branchScanComplete":   true,
					"baseLeafFoundAtDepth": -1,
					"reverseScanComplete":  true,
					"targetIsBaseAncestor": false,
				},
			})
			reqLine, _ := json.Marshal(map[string]any{
				"id":        "r1",
				"type":      "render",
				"host":      "pi",
				"sessionId": "pi-resync-1",
				"width":     120,
				"cwd":       tmp,
				"payload":   json.RawMessage(piPayload),
			})
			if _, err := conn.Write(append(reqLine, '\n')); err != nil {
				t.Fatal(err)
			}
			line, err := bufio.NewReader(conn).ReadBytes('\n')
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(line, &wire); err != nil {
				t.Fatal(err)
			}
			if wire["sessionRevisionResyncNeeded"] != true {
				t.Fatalf("%s: expected wire sessionRevisionResyncNeeded=true, got %s", tc.name, string(line))
			}
			// Also verify direct CostResolver & RenderWithMeta struct fields directly.
			directRes, dErr := svc.RenderWithMeta(context.Background(), port.RenderRequest{
				HostID:        "pi",
				RawStdin:      piPayload,
				WidthOverride: 120,
				CWD:           tmp,
			})
			if dErr != nil || !directRes.SessionRevisionResyncNeeded || directRes.SessionStateRevision != 5 || directRes.SessionLeafEntryID != "B" {
				t.Fatalf("%s: direct RenderWithMeta mismatch: res=%+v err=%v", tc.name, directRes, dErr)
			}
			if gotRev, _ := wire["sessionStateRevision"].(float64); uint64(gotRev) != 5 {
				t.Fatalf("%s: expected authoritative rev=5, got %v", tc.name, wire["sessionStateRevision"])
			}
			if wire["sessionLeafEntryId"] != "B" {
				t.Fatalf("%s: expected authoritative leaf=\"B\", got %v", tc.name, wire["sessionLeafEntryId"])
			}
		})
	}
}

// ── Test 5: Full CostEnabled=true, Daemon hello zero-CostState, Broken-Chain No-Borrow, Bidirectional Auth<->Agg, $0 Baseline, Legacy JSON, Model Sanitization ──

func TestCostEnabledTrueAndPiAuthoritativeRule3ResyncRecovery(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tr, _ := i18n.NewEmbedTranslator("")

	// (1) Global cost.enabled=true + workspace hostOverrides.pi.cost.enabled=false -> daemon hello & render ZERO CostState.Load
	t.Run("DaemonHelloZeroCostStateReadWhenPiOverrideDisabled", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		cfgDir := filepath.Join(tmp, "cfg")
		workDir := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(cfgDir, 0o755)
		_ = os.MkdirAll(workDir, 0o755)
		_ = os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600)
		_ = os.WriteFile(filepath.Join(workDir, ".agent-hud.jsonc"), []byte(`{"hostOverrides":{"pi":{"cost":{"enabled":false}}}}`), 0o600)

		realCS := cache.NewCostStateStore(cacheDir)
		_ = realCS.Save(port.CostState{
			HostID: "pi", SessionID: "pi-off-1", SourceGen: 1, StateRevision: 4, LastLeafEntryID: "leaf-4",
		}, now)
		csSpy := &spyCostStateStoreT02{inner: realCS}
		lgSpy := &spyLedgerStoreT02{inner: cache.NewCostLedger(cacheDir)}
		cfgStore := jsonc.NewStore(cfgDir)
		resolver := app.NewCostResolver(&stubCatalogStore{cat: pricing.BuiltinCatalog(), ok: true}, csSpy, lgSpy)

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"pi": pi.NewNormalizer()},
			cfgStore,
			nil,
			lgSpy,
			nil,
			layout.NewBuilder(tr),
			ansi.NewEmitter(),
			tr,
		)
		svc.SetCostResolver(resolver)
		svc.SetNowFn(func() time.Time { return now })

		sockDir, err := os.MkdirTemp("/tmp", "ahud-t02-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		sockPath := filepath.Join(sockDir, "h.sock")
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockPath,
			CacheDir:    cacheDir,
			IdleTimeout: 5 * time.Second,
			Version:     "2.1.0",
			Render:      svc,
			Ledger:      lgSpy,
			CostState:   csSpy,
		})
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() { errCh <- srv.Run(ctx) }()
		defer func() {
			cancel()
			<-errCh
		}()

		var conn net.Conn
		for i := 0; i < 40; i++ {
			c, err := daemon.Dial(ctx, sockPath, 100*time.Millisecond)
			if err == nil {
				conn = c
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if conn == nil {
			t.Fatal("failed to connect to daemon")
		}
		defer func() { _ = conn.Close() }()
		rd := bufio.NewReader(conn)

		// Send hello
		helloReq, _ := json.Marshal(map[string]any{
			"id": "h1", "type": "hello", "protocol": 1, "host": "pi", "sessionId": "pi-off-1",
		})
		_, _ = conn.Write(append(helloReq, '\n'))
		if _, err := rd.ReadBytes('\n'); err != nil {
			t.Fatal(err)
		}
		if csSpy.loadCalls.Load() != 0 {
			t.Fatalf("daemon hello MUST NOT read CostState (cost.enabled unknown at hello), got loadCalls=%d", csSpy.loadCalls.Load())
		}

		// Send render for Pi with hostOverrides.pi.cost.enabled=false
		payload, _ := json.Marshal(map[string]any{
			"session_id": "pi-off-1", "cwd": workDir, "terminal_width": 120,
			"model": map[string]any{"id": "claude-sonnet-4-5"},
			"usage": map[string]any{"input_tokens": 1000, "output_tokens": 200, "total_cost_usd": 1.25},
		})
		renderReq, _ := json.Marshal(map[string]any{
			"id": "r1", "type": "render", "host": "pi", "sessionId": "pi-off-1",
			"width": 120, "cwd": workDir, "payload": json.RawMessage(payload),
		})
		_, _ = conn.Write(append(renderReq, '\n'))
		if _, err := rd.ReadBytes('\n'); err != nil {
			t.Fatal(err)
		}
		if csSpy.totalCalls() != 0 || lgSpy.totalCalls() != 0 {
			t.Fatalf("hostOverrides.pi.cost.enabled=false MUST perform 0 CostState/Ledger IO, got cs=%d lg=%d", csSpy.totalCalls(), lgSpy.totalCalls())
		}
	})

	// (2) Broken-chain successor must NEVER lend config authorization to earlier stale commit (R15-09)
	t.Run("BrokenChainSuccessorDoesNotLendConfigAuth", func(t *testing.T) {
		dir := t.TempDir()
		day1 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

		verifier := &funcPolicyVerifierT02{hash: "H0"}
		l := cache.NewCostLedger(dir)
		l.SetPolicyVerifier(verifier)

		// Commit c0 under H0 for $10.00
		acked0, _, _, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID: "c0", SessionID: "claude:s-broken", UTCDay: "2026-12-19",
			TotalNano: 10_000_000_000, TrustTier: 4, SourceGen: 1,
			ConfigDomainKey: "global", ConfigFileHash: "H0", ForceFlush: true,
		}}, day1)
		if err != nil || len(acked0) != 1 {
			t.Fatalf("c0 failed: acked=%v err=%v", acked0, err)
		}

		// Current disk hash is now H2. Submit [c1(prev=c0, H1, $6), c2(prev="bogus", H2, $10)].
		verifier.set("H2")
		acked, _, weekUSD, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{
			{
				CommitID: "c1", PrevCommitID: "c0", SessionID: "claude:s-broken", UTCDay: "2026-12-19",
				TotalNano: 6_000_000_000, TrustTier: 4, SourceGen: 1,
				ConfigDomainKey: "global", ConfigFileHash: "H1",
			},
			{
				CommitID: "c2", PrevCommitID: "bogus", SessionID: "claude:s-broken", UTCDay: "2026-12-20",
				TotalNano: 10_000_000_000, TrustTier: 4, SourceGen: 1,
				ConfigDomainKey: "global", ConfigFileHash: "H2",
			},
		}, day2)
		if err != nil {
			t.Fatal(err)
		}
		if len(acked) != 0 {
			t.Fatalf("broken-chain c2 MUST NOT lend config auth to stale c1; both must be rejected (acked=0), got acked=%v", acked)
		}
		if math.Abs(weekUSD-10.0) > 1e-6 {
			t.Fatalf("ledger MUST stay at $10.00, got weekUSD=%.4f", weekUSD)
		}
	})

	// (3) Bidirectional Aggregate <-> Authoritative & Legal $0 Baseline (R14-04 / R15-05 / R15-06)
	t.Run("BidirectionalAggregateAuthoritativeAndZeroDollarBaseline", func(t *testing.T) {
		dir := t.TempDir()
		csStore := cache.NewCostStateStore(dir)
		ledger := cache.NewCostLedger(dir)
		cat := pricing.Catalog{
			SchemaVersion: 1,
			Source:        "catalog",
			Models: map[string]pricing.ModelPrice{
				"model-a": {InputPer1M: 2.0, OutputPer1M: 10.0},
				"model-b": {InputPer1M: 2.0, OutputPer1M: 10.0},
			},
		}
		resolver := app.NewCostResolver(&stubCatalogStore{cat: cat, ok: true}, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		prof.Cost.Source = "catalog"

		// Path A: Aggregate A 1M ($2) -> Authoritative {A:0.5M, B:0.5M} ($2) -> Authoritative {A:1M, B:0.5M} ($3)
		st1 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "model-a"},
			Workspace: hud.WorkspaceInfo{SessionID: "agg-to-auth"},
			Tokens:    &hud.TokenStats{Input: 1_000_000, Total: 1_000_000},
		}
		c1 := resolver.EvaluateReadOnly(st1, prof, now)
		if math.Abs(c1.SessionUSD-2.0) > 1e-6 {
			t.Fatalf("step1 agg A 1M = %v, want 2.0", c1.SessionUSD)
		}
		if _, _, err := resolver.CommitCandidate(c1, now); err != nil {
			t.Fatal(err)
		}

		st2 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "model-a"},
			Workspace: hud.WorkspaceInfo{SessionID: "agg-to-auth"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"model-a": {Normal: hud.TokenPricingVector{UncachedInput: 500_000}},
				"model-b": {Normal: hud.TokenPricingVector{UncachedInput: 500_000}},
			},
		}
		c2 := resolver.EvaluateReadOnly(st2, prof, now.Add(time.Second))
		if math.Abs(c2.SessionUSD-2.0) > 1e-6 {
			t.Fatalf("step2 auth {A:0.5M,B:0.5M} = %v, want 2.0 (must NOT double-bill B on top of aggregate A!)", c2.SessionUSD)
		}
		if _, _, err := resolver.CommitCandidate(c2, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}

		st3 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "model-a"},
			Workspace: hud.WorkspaceInfo{SessionID: "agg-to-auth"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"model-a": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
				"model-b": {Normal: hud.TokenPricingVector{UncachedInput: 500_000}},
			},
		}
		c3 := resolver.EvaluateReadOnly(st3, prof, now.Add(2*time.Second))
		if math.Abs(c3.SessionUSD-3.0) > 1e-6 {
			t.Fatalf("step3 auth {A:1M,B:0.5M} = %v, want 3.0", c3.SessionUSD)
		}

		// Path B: Legal $0 baseline (Authoritative A 1M @ $0 override -> Agg B 1M ($2) -> Agg B 1M -> Auth A 1M + B 1M) => $0 -> $2 -> $2 -> $2
		zeroProf, _ := config.PresetProfile("full")
		zeroProf.Cost.Enabled = boolPtrT02(true)
		zeroProf.Cost.Source = "catalog"
		zeroProf.Pricing.Overrides = map[string]config.PricingOverrideSpec{
			"model-a": {Input: f64PtrT02(0.0), Output: f64PtrT02(0.0)},
		}

		z1 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "model-a"},
			Workspace: hud.WorkspaceInfo{SessionID: "zero-base"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"model-a": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
		}
		cz1 := resolver.EvaluateReadOnly(z1, zeroProf, now)
		if math.Abs(cz1.SessionUSD-0.0) > 1e-6 {
			t.Fatalf("zero step1 = %v, want 0", cz1.SessionUSD)
		}
		if _, _, err := resolver.CommitCandidate(cz1, now); err != nil {
			t.Fatal(err)
		}

		z2 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "model-b"},
			Workspace: hud.WorkspaceInfo{SessionID: "zero-base"},
			Tokens:    &hud.TokenStats{Input: 1_000_000, Total: 1_000_000},
		}
		cz2 := resolver.EvaluateReadOnly(z2, zeroProf, now.Add(time.Second))
		if math.Abs(cz2.SessionUSD-2.0) > 1e-6 {
			t.Fatalf("zero step2 agg B = %v, want 2.0", cz2.SessionUSD)
		}
		if _, _, err := resolver.CommitCandidate(cz2, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}

		z3 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "model-b"},
			Workspace: hud.WorkspaceInfo{SessionID: "zero-base"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"model-a": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
				"model-b": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
		}
		cz3 := resolver.EvaluateReadOnly(z3, zeroProf, now.Add(2*time.Second))
		if math.Abs(cz3.SessionUSD-2.0) > 1e-6 {
			t.Fatalf("zero step3 auth {A,B} = %v, want 2.0 (MUST preserve $0 baseline and NOT double-bill B to $4.0!)", cz3.SessionUSD)
		}

		// Path C: Unpriced model B must NOT enter LockedUsage so later adding price bills B completely (R15-06)
		uCat := &stubCatalogStore{
			ok: true,
			cat: pricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models: map[string]pricing.ModelPrice{
					"model-a": {InputPer1M: 2.0},
				},
			},
		}
		uResolver := app.NewCostResolver(uCat, cache.NewCostStateStore(t.TempDir()), cache.NewCostLedger(t.TempDir()))
		u1 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "model-a"},
			Workspace: hud.WorkspaceInfo{SessionID: "unpriced-b"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"model-a":        {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
				"unknown-brandx": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
		}
		cu1 := uResolver.EvaluateReadOnly(u1, prof, now)
		if math.Abs(cu1.SessionUSD-2.0) > 1e-6 {
			t.Fatalf("unpriced step1 = %v, want 2.0", cu1.SessionUSD)
		}
		if _, _, err := uResolver.CommitCandidate(cu1, now); err != nil {
			t.Fatal(err)
		}
		// Catalog adds price for unknown-brandx = $5/1M
		uCat.cat.Models["unknown-brandx"] = pricing.ModelPrice{InputPer1M: 5.0}
		cu2 := uResolver.EvaluateReadOnly(u1, prof, now.Add(time.Second))
		if math.Abs(cu2.SessionUSD-7.0) > 1e-6 {
			t.Fatalf("unpriced step2 after catalog update = %v, want 7.0 (unpriced model must NOT have been locked into LockedUsage!)", cu2.SessionUSD)
		}
	})

	// (4) Positive allowlist model sanitization, embedded Bearer/URL userinfo, sensitive mid-segment channel multiplier, deterministic case-fold (R13-02/R14-01..03/R15-01..03)
	t.Run("PositiveAllowlistRedactionAndDeterministicLookup", func(t *testing.T) {
		vectors := []struct {
			raw       string
			forbidden []string
		}{
			{"Bearer abcd/PRIVATESEG/SECRETTAIL", []string{"abcd", "PRIVATESEG", "SECRETTAIL"}},
			{"vendor__Bearer abcd/PRIVATESEG/SECRETTAIL", []string{"abcd", "PRIVATESEG", "SECRETTAIL"}},
			{"https://alice:examplePW@10.0.0.8:8443/claude-sonnet-4-5", []string{"alice", "examplePW", "10.0.0.8"}},
			{"//alice:examplePW@10.0.0.8:8443/claude-sonnet-4-5", []string{"alice", "examplePW", "10.0.0.8"}},
		}
		for _, v := range vectors {
			red := layout.RedactText(v.raw)
			if strings.Contains(red, "examplePW") || strings.Contains(red, "abcd") {
				t.Fatalf("RedactText(%q) leaked secret: %q", v.raw, red)
			}
		}

		// Sensitive middle segment openrouter/sk-ant-dummy123456/claude-sonnet-4-5 -> channel multiplier 0.5 -> $1.50
		dir := t.TempDir()
		csStore := cache.NewCostStateStore(dir)
		ledger := cache.NewCostLedger(dir)
		cat := pricing.Catalog{
			SchemaVersion: 1,
			Source:        "catalog",
			Models: map[string]pricing.ModelPrice{
				"claude-sonnet-4-5": {InputPer1M: 3.0},
			},
		}
		resolver := app.NewCostResolver(&stubCatalogStore{cat: cat, ok: true}, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		prof.Cost.Source = "catalog"
		prof.Pricing.ChannelMultipliers = map[string]float64{"openrouter": 0.5}

		stMid := &hud.CanonicalState{
			HostID:    "claude",
			Model:     hud.ModelInfo{ID: "openrouter/sk-ant-dummy123456/claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "mid-secret-ch"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"openrouter/sk-ant-dummy123456/claude-sonnet-4-5": {
					Normal: hud.TokenPricingVector{UncachedInput: 1_000_000},
				},
			},
		}
		cMid := resolver.EvaluateReadOnly(stMid, prof, now)
		if math.Abs(cMid.SessionUSD-1.50) > 1e-6 {
			t.Fatalf("sensitive mid-segment openrouter channel multiplier got %v, want 1.50", cMid.SessionUSD)
		}
		if _, _, err := resolver.CommitCandidate(cMid, now); err != nil {
			t.Fatal(err)
		}
		// Verify zero secret persisted in CostState JSON on disk
		csFiles, _ := filepath.Glob(filepath.Join(dir, "cost-state", "*.json"))
		for _, f := range csFiles {
			b, _ := os.ReadFile(f)
			if strings.Contains(string(b), "sk-ant-dummy123456") {
				t.Fatalf("CostState persisted raw secret key: %s", string(b))
			}
		}

		// Deterministic case-fold lookup across 50 runs: {"FOO": 10, "Foo": 20} -> lexicographically smallest "FOO" ($10) always wins
		overrides := map[string]pricing.PriceOverride{
			"FOO": {Input: f64PtrT02(10.0)},
			"Foo": {Input: f64PtrT02(20.0)},
		}
		for i := 0; i < 50; i++ {
			ov, ok := pricing.FindOverride(overrides, "foo")
			if !ok || ov.Input == nil || *ov.Input != 10.0 {
				t.Fatalf("iter %d: non-deterministic FindOverride(\"foo\") got %+v (want lexicographically smallest \"FOO\"=10)", i, ov)
			}
		}
	})

	// (5) Frozen legacy disk JSON migration: legacy mis-acked first commit with no ledger watermark recovers cleanly (R15-07)
	t.Run("FrozenLegacyFirstCommitMisAckWithoutLedgerWatermarkRecovers", func(t *testing.T) {
		dir := t.TempDir()
		csStore := cache.NewCostStateStore(dir)
		ledger := cache.NewCostLedger(dir)
		cat := pricing.Catalog{
			SchemaVersion: 1,
			Source:        "catalog",
			Models: map[string]pricing.ModelPrice{
				"claude-sonnet-4-5": {InputPer1M: 2.0},
			},
		}
		// Seed a frozen legacy CostState (schemaVersion=1, no causalProtocolVersion, LastOutboxCommitID="c0", empty Pending)
		// while daily-cost-v2.json has NO record for this session!
		if err := csStore.Save(port.CostState{
			SchemaVersion:      1,
			HostID:             "claude",
			SessionID:          "legacy-misack",
			SourceGen:          1,
			AccumulatedNano:    2_000_000_000,
			LastOutboxCommitID: "c0",
			LockedUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
		}, now); err != nil {
			t.Fatal(err)
		}

		resolver := app.NewCostResolver(&stubCatalogStore{cat: cat, ok: true}, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		prof.Cost.Source = "catalog"

		st := &hud.CanonicalState{
			HostID:    "claude",
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "legacy-misack"},
			SourceGen: 1,
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_500_000}},
			},
		}
		cand := resolver.EvaluateReadOnly(st, prof, now.Add(time.Second))
		todayUSD, _, err := resolver.CommitCandidate(cand, now.Add(time.Second))
		if err != nil {
			t.Fatalf("commit legacy mis-ack recovery: %v", err)
		}
		if math.Abs(todayUSD-3.0) > 1e-6 {
			t.Fatalf("legacy first-commit mis-ack MUST re-anchor root and record $3.00 to ledger, got todayUSD=%.4f", todayUSD)
		}
	})

	// (6) Eviction recovery from ledger with full LockedUsage keeps $6 instead of retroactively repricing to $9
	t.Run("EvictedCostStateRecoversLockedUsageAndKeeps6USD", func(t *testing.T) {
		dir := t.TempDir()
		csStore := cache.NewCostStateStore(dir)
		ledger := cache.NewCostLedger(dir)
		catStore := &stubCatalogStore{
			ok: true,
			cat: pricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models: map[string]pricing.ModelPrice{
					"claude-sonnet-4-5": {InputPer1M: 2.0, OutputPer1M: 10.0},
				},
			},
		}
		resolver := app.NewCostResolver(catStore, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		prof.Cost.Source = "catalog"

		// Request 1: 1M input ($2) + 100k output ($1) = $3 locked
		st1 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "evict-lock"},
			SourceGen: 1,
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000, Output: 100_000}},
			},
		}
		c1 := resolver.EvaluateReadOnly(st1, prof, now)
		if _, _, err := resolver.CommitCandidate(c1, now); err != nil {
			t.Fatal(err)
		}

		// Simulate CostState file eviction!
		csFiles, _ := filepath.Glob(filepath.Join(dir, "cost-state", "*.json"))
		for _, f := range csFiles {
			_ = os.Remove(f)
		}

		// Catalog price doubles ($4/1M in, $20/1M out)
		catStore.cat.Models["claude-sonnet-4-5"] = pricing.ModelPrice{InputPer1M: 4.0, OutputPer1M: 20.0}

		// Request 2: +500k in ($2) + +50k out ($1) => MUST recover LockedUsage from ledger and total $6.00 (NOT $9.00)!
		st2 := &hud.CanonicalState{
			HostID: "claude", Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "evict-lock"},
			SourceGen: 1,
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_500_000, Output: 150_000}},
			},
		}
		c2 := resolver.EvaluateReadOnly(st2, prof, now.Add(time.Minute))
		if math.Abs(c2.SessionUSD-6.0) > 1e-6 {
			t.Fatalf("evicted CostState recovery got SessionUSD=%.4f, want 6.0000 (not 9.0000)", c2.SessionUSD)
		}
	})
}

type funcPolicyVerifierT02 struct {
	mu   sync.RWMutex
	hash string
}

func (f *funcPolicyVerifierT02) set(h string) {
	f.mu.Lock()
	f.hash = h
	f.mu.Unlock()
}
func (f *funcPolicyVerifierT02) VerifyCurrentFileHash(_ string) (string, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.hash, f.hash != ""
}
