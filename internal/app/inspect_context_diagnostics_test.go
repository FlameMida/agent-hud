package app_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/agydb"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

type spyAgyDBCollector struct {
	inner       port.Collector
	collectCnt  *atomic.Int32
	sigProbeCnt *atomic.Int32
}

func (s *spyAgyDBCollector) Name() string         { return "agydb" }
func (s *spyAgyDBCollector) RequiredBy() []string { return s.inner.RequiredBy() }
func (s *spyAgyDBCollector) Collect(ctx context.Context, st *hud.CanonicalState) error {
	s.collectCnt.Add(1)
	return s.inner.Collect(ctx, st)
}
func (s *spyAgyDBCollector) CollectWithStatus(ctx context.Context, st *hud.CanonicalState) (port.CollectStatus, error) {
	s.collectCnt.Add(1)
	if sc, ok := s.inner.(port.StatusCollector); ok {
		return sc.CollectWithStatus(ctx, st)
	}
	err := s.inner.Collect(ctx, st)
	if err != nil {
		return port.CollectStatusFailedOrTimeout, err
	}
	return port.CollectStatusOK, nil
}
func (s *spyAgyDBCollector) WithCacheStore(store port.CacheStore) port.Collector {
	next := s.inner
	if sc, ok := s.inner.(port.CacheScopedCollector); ok {
		next = sc.WithCacheStore(store)
	}
	return &spyAgyDBCollector{inner: next, collectCnt: s.collectCnt, sigProbeCnt: s.sigProbeCnt}
}
func (s *spyAgyDBCollector) ChangeSignature(ctx context.Context, st *hud.CanonicalState) port.ChangeSignatureResult {
	s.sigProbeCnt.Add(1)
	if cs, ok := s.inner.(port.ChangeSignatureCollector); ok {
		return cs.ChangeSignature(ctx, st)
	}
	return port.ChangeSignatureResult{Status: port.ChangeSigAbsent}
}
func (s *spyAgyDBCollector) SWRDomainKey(st *hud.CanonicalState) string {
	if dk, ok := s.inner.(port.DomainKeyCollector); ok {
		return dk.SWRDomainKey(st)
	}
	return ""
}
func (s *spyAgyDBCollector) WithOperationBudget(ctx context.Context) context.Context {
	if sb, ok := s.inner.(port.ScopedBudgetCollector); ok {
		return sb.WithOperationBudget(ctx)
	}
	return ctx
}

func TestInspectAuthorizedAndDeniedPrivacyGatesSyncAndAsync(t *testing.T) {
	now := time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	tr, _ := i18n.NewEmbedTranslator("")

	// (a) Positive end-to-end fixtures: BOTH sync SessionSnapshotStore AND AsyncSessionSnapshotStore!
	for _, useAsync := range []bool{false, true} {
		modeName := "sync"
		if useAsync {
			modeName = "async"
		}
		t.Run("positive_authorized_"+modeName, func(t *testing.T) {
			tmp := t.TempDir()
			cfgDir := filepath.Join(tmp, "cfg")
			cacheDir := filepath.Join(tmp, "cache")
			cliDir := filepath.Join(tmp, "agy-cli")
			wsDir := filepath.Join(tmp, "ws")
			for _, d := range []string{cfgDir, cacheDir, cliDir, wsDir} {
				_ = os.MkdirAll(d, 0o700)
			}
			convDir := filepath.Join(cliDir, "conversations")
			convID := "conv-auth-" + modeName
			dbPath := filepath.Join(convDir, convID+".db")
			seedSQLiteAgyDB(t, dbPath, []string{"gen_orchestrator_planner.bin"}, "")

			cfgStore := jsonc.NewStore(cfgDir)
			fc := cache.NewFileCache(cacheDir)
			diskSnap := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
			var snapStore port.SessionSnapshotStore = diskSnap
			var asyncSnap *cache.AsyncSessionSnapshotStore
			if useAsync {
				asyncSnap = cache.NewAsyncSessionSnapshotStore(diskSnap, nowFn)
				snapStore = asyncSnap
			}
			resolverFn := func(_ map[string]string) (string, bool) { return convDir, true }

			// Render once via RenderService (writes authorized v1 snapshot + L2-signed AgyConvRootDigest).
			renderSvc := app.NewRenderService(
				map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
				cfgStore,
				[]port.Collector{agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir))},
				nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
			)
			renderSvc.SetSessionSnapshotStore(snapStore)
			renderSvc.SetStagingFactory(func() port.StagingCacheStore { return cache.NewStagingCacheStore(fc) })
			renderSvc.SetAgyConvRootResolver(resolverFn)
			renderSvc.SetNowFn(nowFn)

			raw, _ := json.Marshal(map[string]any{
				"conversation_id": convID,
				"model":           map[string]any{"id": "orchestrator", "display_name": "Orchestrator"},
				"context_window":  map[string]any{"context_window_size": 1_048_576, "used_percentage": 24.0},
			})
			if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
				HostID: "agy", RawStdin: raw, WidthOverride: 140, CWD: wsDir,
			}); err != nil {
				t.Fatal(err)
			}
			if asyncSnap != nil {
				if err := asyncSnap.FlushContext(context.Background()); err != nil {
					t.Fatal(err)
				}
			}

			// Now append executor row (480k ceiling, 225k provider input) to live DB AFTER Render!
			seedSQLiteAgyDB(t, dbPath, []string{"gen_orchestrator_planner.bin", "gen_orchestrator_executor.bin"}, "")

			var colCnt, sigCnt atomic.Int32
			spyCol := &spyAgyDBCollector{
				inner:       agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
				collectCnt:  &colCnt,
				sigProbeCnt: &sigCnt,
			}
			roCache := cache.NewReadOnlyCacheStore(fc)
			inspectSvc := app.NewInspectService(snapStore, []port.Collector{spyCol}, nil, nil)
			inspectSvc.SetReadOnlyCacheStore(roCache)
			inspectSvc.SetConfigStore(cfgStore)
			inspectSvc.SetAgyConvRootResolver(resolverFn)
			inspectSvc.SetNowFn(nowFn)

			rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{
				HostID: "agy", SessionID: convID, CWD: wsDir,
			})
			if err != nil {
				t.Fatalf("Inspect authorized failed: %v", err)
			}
			if colCnt.Load() != 1 {
				t.Fatalf("authorized Inspect expected 1 live agydb collect call, got %d", colCnt.Load())
			}
			// Must reflect updated executor DB metrics (480k ceiling, 225k used)!
			if rep.State.Context.Limit != 480_000 || rep.State.Context.Used != 225_000 {
				t.Fatalf("authorized Inspect did not merge live DB update: ctx=%+v diag=%+v", rep.State.Context, rep.State.ContextDiagnostics)
			}
			if rep.State.ContextDiagnostics == nil || rep.State.ContextDiagnostics.EffectiveLimitSource != "agy_db_orchestrator" ||
				rep.State.ContextDiagnostics.TokenBreakdown == nil || rep.State.ContextDiagnostics.TokenBreakdown.MCP != 12_000 {
				t.Fatalf("authorized Inspect missing live breakdown/orchestrator diag: %+v", rep.State.ContextDiagnostics)
			}
		})
	}

	// (b) All 9 negative privacy-gate cases: 0 agydb Collect calls, 0 ChangeSignature calls,
	//     0 .hmac.key created by Inspect, AND snapshot body preserved!
	t.Run("nine_negative_cases_zero_agydb_and_zero_hmac_creation", func(t *testing.T) {
		type negCase struct {
			name         string
			setupSnap    func(t *testing.T, cacheDir, convDir, wsDir string, diskStore *cache.SessionSnapshotStore)
			callerCWD    string
			resolverRoot string
			wantNoKey    bool
		}
		bPtr := func(v bool) *bool { return &v }
		writeRawSnap := func(t *testing.T, cacheDir, hostID, sid, jsonBody string) {
			t.Helper()
			dir := filepath.Join(cacheDir, "sessions")
			_ = os.MkdirAll(dir, 0o700)
			if err := os.WriteFile(filepath.Join(dir, hostID+"-"+sid+".json"), []byte(jsonBody), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		validRootDigest := func(t *testing.T, cacheDir, convDir string) string {
			t.Helper()
			st := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
			_ = st.SaveIfChanged(port.SessionSnapshot{
				HostID: "agy", SessionID: "helper-sign", CWD: "/tmp",
				AgyConvRoot: convDir,
				PrivacyPolicy: &port.SnapshotPrivacyPolicy{
					Version: 1, AgyLocalDbDenied: bPtr(false), ExplicitConfigUsed: bPtr(false), WorkspaceConfigMayApply: bPtr(false),
				},
				State: hud.CanonicalState{HostID: "agy"},
			}, now)
			s, _ := st.LoadLatest("agy", "helper-sign")
			return s.PrivacyPolicy.AgyConvRootDigest
		}

		cases := []negCase{
			{
				name:      "1_legacy_no_privacyPolicy",
				wantNoKey: true,
				setupSnap: func(t *testing.T, cacheDir, _, wsDir string, _ *cache.SessionSnapshotStore) {
					writeRawSnap(t, cacheDir, "agy", "conv-neg", `{"schemaVersion":1,"capturedAtUnix":`+jsonNum(now.Unix())+`,"hostId":"agy","sessionId":"conv-neg","cwd":`+jsonStr(wsDir)+`,"state":{"hostId":"agy","model":{"displayName":"KeptBody"},"workspace":{"conversationId":"conv-neg","sessionId":"conv-neg"}}}`)
				},
			},
			{
				name: "2_v1_missing_bool_field",
				setupSnap: func(t *testing.T, cacheDir, convDir, wsDir string, _ *cache.SessionSnapshotStore) {
					dig := validRootDigest(t, cacheDir, convDir)
					writeRawSnap(t, cacheDir, "agy", "conv-neg", `{"schemaVersion":1,"capturedAtUnix":`+jsonNum(now.Unix())+`,"hostId":"agy","sessionId":"conv-neg","cwd":`+jsonStr(wsDir)+`,"privacyPolicy":{"version":1,"agyLocalDbDenied":false,"explicitConfigUsed":false,"agyConvRootDigest":`+jsonStr(dig)+`},"state":{"hostId":"agy","model":{"displayName":"KeptBody"},"workspace":{"conversationId":"conv-neg","sessionId":"conv-neg"}}}`)
				},
			},
			{
				name: "3_v1_null_bool_field",
				setupSnap: func(t *testing.T, cacheDir, convDir, wsDir string, _ *cache.SessionSnapshotStore) {
					dig := validRootDigest(t, cacheDir, convDir)
					writeRawSnap(t, cacheDir, "agy", "conv-neg", `{"schemaVersion":1,"capturedAtUnix":`+jsonNum(now.Unix())+`,"hostId":"agy","sessionId":"conv-neg","cwd":`+jsonStr(wsDir)+`,"privacyPolicy":{"version":1,"agyLocalDbDenied":null,"explicitConfigUsed":false,"workspaceConfigMayApply":false,"agyConvRootDigest":`+jsonStr(dig)+`},"state":{"hostId":"agy","model":{"displayName":"KeptBody"},"workspace":{"conversationId":"conv-neg","sessionId":"conv-neg"}}}`)
				},
			},
			{
				name: "4_v1_string_bool_field",
				setupSnap: func(t *testing.T, cacheDir, convDir, wsDir string, _ *cache.SessionSnapshotStore) {
					dig := validRootDigest(t, cacheDir, convDir)
					writeRawSnap(t, cacheDir, "agy", "conv-neg", `{"schemaVersion":1,"capturedAtUnix":`+jsonNum(now.Unix())+`,"hostId":"agy","sessionId":"conv-neg","cwd":`+jsonStr(wsDir)+`,"privacyPolicy":{"version":1,"agyLocalDbDenied":"false","explicitConfigUsed":false,"workspaceConfigMayApply":false,"agyConvRootDigest":`+jsonStr(dig)+`},"state":{"hostId":"agy","model":{"displayName":"KeptBody"},"workspace":{"conversationId":"conv-neg","sessionId":"conv-neg"}}}`)
				},
			},
			{
				name: "5_unknown_version_2",
				setupSnap: func(t *testing.T, cacheDir, convDir, wsDir string, _ *cache.SessionSnapshotStore) {
					dig := validRootDigest(t, cacheDir, convDir)
					writeRawSnap(t, cacheDir, "agy", "conv-neg", `{"schemaVersion":1,"capturedAtUnix":`+jsonNum(now.Unix())+`,"hostId":"agy","sessionId":"conv-neg","cwd":`+jsonStr(wsDir)+`,"privacyPolicy":{"version":2,"agyLocalDbDenied":false,"explicitConfigUsed":false,"workspaceConfigMayApply":false,"agyConvRootDigest":`+jsonStr(dig)+`},"state":{"hostId":"agy","model":{"displayName":"KeptBody"},"workspace":{"conversationId":"conv-neg","sessionId":"conv-neg"}}}`)
				},
			},
			{
				name: "6_explicit_config_used",
				setupSnap: func(t *testing.T, _, convDir, wsDir string, diskStore *cache.SessionSnapshotStore) {
					_ = diskStore.SaveIfChanged(port.SessionSnapshot{
						HostID: "agy", SessionID: "conv-neg", CWD: wsDir, AgyConvRoot: convDir,
						PrivacyPolicy: &port.SnapshotPrivacyPolicy{
							Version: 1, AgyLocalDbDenied: bPtr(false), ExplicitConfigUsed: bPtr(true), WorkspaceConfigMayApply: bPtr(false),
						},
						State: hud.CanonicalState{HostID: "agy", Model: hud.ModelInfo{DisplayName: "KeptBody"}, Workspace: hud.WorkspaceInfo{ConversationID: "conv-neg", SessionID: "conv-neg"}},
					}, now)
				},
			},
			{
				name:      "7_redacted_cwd_hmac_fail",
				callerCWD: "/tmp/wrong-caller-dir",
				setupSnap: func(t *testing.T, _, convDir, _ string, diskStore *cache.SessionSnapshotStore) {
					_ = diskStore.SaveIfChanged(port.SessionSnapshot{
						HostID: "agy", SessionID: "conv-neg", CWD: "/tmp/user@example.com/ws", AgyConvRoot: convDir,
						PrivacyPolicy: &port.SnapshotPrivacyPolicy{
							Version: 1, AgyLocalDbDenied: bPtr(false), ExplicitConfigUsed: bPtr(false), WorkspaceConfigMayApply: bPtr(true),
						},
						State: hud.CanonicalState{HostID: "agy", Model: hud.ModelInfo{DisplayName: "KeptBody"}, Workspace: hud.WorkspaceInfo{CWD: "/tmp/user@example.com/ws", ConversationID: "conv-neg", SessionID: "conv-neg"}},
					}, now)
				},
			},
			{
				name: "8_agyLocalDbDenied_true",
				setupSnap: func(t *testing.T, _, convDir, wsDir string, diskStore *cache.SessionSnapshotStore) {
					_ = diskStore.SaveIfChanged(port.SessionSnapshot{
						HostID: "agy", SessionID: "conv-neg", CWD: wsDir, AgyConvRoot: convDir,
						PrivacyPolicy: &port.SnapshotPrivacyPolicy{
							Version: 1, AgyLocalDbDenied: bPtr(true), ExplicitConfigUsed: bPtr(false), WorkspaceConfigMayApply: bPtr(false),
						},
						State: hud.CanonicalState{HostID: "agy", Model: hud.ModelInfo{DisplayName: "KeptBody"}, Workspace: hud.WorkspaceInfo{ConversationID: "conv-neg", SessionID: "conv-neg"}},
					}, now)
				},
			},
			{
				name:         "9_agyConvRootDigest_mismatch",
				resolverRoot: "/tmp/other-cli-root/conversations",
				setupSnap: func(t *testing.T, _, convDir, wsDir string, diskStore *cache.SessionSnapshotStore) {
					_ = diskStore.SaveIfChanged(port.SessionSnapshot{
						HostID: "agy", SessionID: "conv-neg", CWD: wsDir, AgyConvRoot: convDir,
						PrivacyPolicy: &port.SnapshotPrivacyPolicy{
							Version: 1, AgyLocalDbDenied: bPtr(false), ExplicitConfigUsed: bPtr(false), WorkspaceConfigMayApply: bPtr(false),
						},
						State: hud.CanonicalState{HostID: "agy", Model: hud.ModelInfo{DisplayName: "KeptBody"}, Workspace: hud.WorkspaceInfo{ConversationID: "conv-neg", SessionID: "conv-neg"}},
					}, now)
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tmp := t.TempDir()
				cfgDir := filepath.Join(tmp, "cfg")
				cacheDir := filepath.Join(tmp, "cache")
				cliDir := filepath.Join(tmp, "agy-cli")
				wsDir := filepath.Join(tmp, "ws")
				for _, d := range []string{cfgDir, cacheDir, cliDir, wsDir} {
					_ = os.MkdirAll(d, 0o700)
				}
				convDir := filepath.Join(cliDir, "conversations")
				seedSQLiteAgyDB(t, filepath.Join(convDir, "conv-neg.db"), []string{"gen_orchestrator_planner.bin"}, "")

				diskStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
				tc.setupSnap(t, cacheDir, convDir, wsDir, diskStore)

				var colCnt, sigCnt atomic.Int32
				fc := cache.NewFileCache(cacheDir)
				spyCol := &spyAgyDBCollector{
					inner:       agydb.NewCollector(fc, agydb.WithCLIDirOverride(cliDir)),
					collectCnt:  &colCnt,
					sigProbeCnt: &sigCnt,
				}
				effRoot := convDir
				if tc.resolverRoot != "" {
					effRoot = tc.resolverRoot
				}
				inspectSvc := app.NewInspectService(diskStore, []port.Collector{spyCol}, nil, nil)
				inspectSvc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
				inspectSvc.SetConfigStore(jsonc.NewStore(cfgDir)) // global default agyLocalDb=true!
				inspectSvc.SetAgyConvRootResolver(func(_ map[string]string) (string, bool) { return effRoot, true })
				inspectSvc.SetNowFn(nowFn)

				callerCWD := wsDir
				if tc.callerCWD != "" {
					callerCWD = tc.callerCWD
				}
				rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{
					HostID: "agy", SessionID: "conv-neg", CWD: callerCWD,
				})
				if err != nil {
					t.Fatalf("Inspect failed: %v", err)
				}
				if colCnt.Load() != 0 || sigCnt.Load() != 0 {
					t.Fatalf("%s MUST make 0 agydb calls & 0 ChangeSignature probes, got collect=%d sig=%d", tc.name, colCnt.Load(), sigCnt.Load())
				}
				if rep.State.Model.DisplayName != "KeptBody" {
					t.Fatalf("%s lost snapshot body display: Model=%+v", tc.name, rep.State.Model)
				}
				if tc.wantNoKey {
					if _, err := os.Stat(filepath.Join(cacheDir, "sessions", ".hmac.key")); err == nil {
						t.Fatalf("%s: Inspect MUST NOT create .hmac.key!", tc.name)
					}
				}
			})
		}
	})
}

func jsonStr(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func jsonNum(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestInspectBidirectionalReprojectionCatalogDriftFullPrefixContinuityAndRedaction(t *testing.T) {
	now := time.Date(2026, 12, 29, 16, 30, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	// (a) Offline bidirectional autoCompact <-> physical reprojection without original host env,
	//     immune to catalog drift, and redacting sensitive OverrideRaw!
	t.Run("offline_bidirectional_reprojection_agy_pi_codex_and_redaction", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)

		// 1. Agy snapshot with Orchestrator + 10-cat breakdown + sensitive OverrideRaw (no live DB!).
		agySnap := port.SessionSnapshot{
			HostID: "agy", SessionID: "agy-repro", CWD: tmp,
			State: hud.CanonicalState{
				HostID:  "agy",
				Model:   hud.ModelInfo{ID: "orchestrator", DisplayName: "Orchestrator"},
				Context: hud.MetricRatio{Used: 225_000, Limit: 480_000, HasLimit: true, UsedPct: 46.9, HasPct: true},
				ContextDiagnostics: &hud.ContextDiagnostics{
					BudgetMode:           "autoCompact",
					PhysicalLimit:        1_048_576,
					PhysicalLimitSource:  "catalog",
					EffectiveLimit:       480_000,
					EffectiveLimitSource: "agy_db_orchestrator",
					OverrideRaw:          "sk-ant-secret123456",
					Orchestrator:         &hud.OrchestratorContextInfo{PlannerLimit: 512_000, ExecutorLimit: 480_000, ActiveRole: "executor"},
					TokenBreakdown:       &hud.ContextTokenBreakdown{Source: "agy_db", System: 15_000, Tools: 18_000, MCP: 12_000, Messages: 75_000, FixedOverhead: 45_000, Total: 120_000},
					Evidence: &hud.ContextSourceEvidence{
						SchemaVersion:   1,
						ModelID:         "orchestrator",
						HostUsed:        200_000,
						HasHostUsed:     true,
						HostLimit:       512_000,
						HostLimitSource: "provisional",
						CatalogRawLimit: 1_048_576,
						ObservedUsed:    225_000,
						Hints: &hud.SanitizedHostBudgetHints{
							AgyOverrideRaw:      "sk-ant-secret123456",
							AgyDBAvailable:      true,
							AgyDBUsableGenCount: 2,
							AgyDBCtxUsed:        200_000,
							AgyDBCtxMax:         480_000,
							AgyDBProviderInput:  225_000,
							AgyDBIsOrchestrator: true,
						},
					},
				},
			},
		}
		if err := snapStore.SaveIfChanged(agySnap, now); err != nil {
			t.Fatal(err)
		}

		// Reproject Agy -> physical (immune to missing catalog via Evidence.CatalogRawLimit = 1_048_576!)
		profPhys, _ := config.PresetProfile("full")
		profPhys.Context.BudgetMode = "physical"
		inspectPhys := app.NewInspectService(snapStore, nil, nil, nil)
		inspectPhys.SetConfigStore(staticConfigStore{profile: profPhys})
		inspectPhys.SetNowFn(nowFn)
		repAgyPhys, err := inspectPhys.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "agy-repro", CWD: tmp})
		if err != nil {
			t.Fatal(err)
		}
		if repAgyPhys.State.Context.Limit != 1_048_576 || repAgyPhys.State.Context.Used != 225_000 {
			t.Fatalf("Agy physical reprojection mismatch: ctx=%+v diag=%+v", repAgyPhys.State.Context, repAgyPhys.State.ContextDiagnostics)
		}
		rawAgyJSON, _ := json.Marshal(repAgyPhys)
		if strings.Contains(string(rawAgyJSON), "sk-ant-secret123456") {
			t.Fatalf("Inspect DTO leaked OverrideRaw secret:\n%s", string(rawAgyJSON))
		}

		// Reproject Agy -> autoCompact -> restores 480_000 Orchestrator ceiling without live DB or env!
		profAuto, _ := config.PresetProfile("full")
		profAuto.Context.BudgetMode = "autoCompact"
		inspectAuto := app.NewInspectService(snapStore, nil, nil, nil)
		inspectAuto.SetConfigStore(staticConfigStore{profile: profAuto})
		inspectAuto.SetNowFn(nowFn)
		repAgyAuto, err := inspectAuto.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "agy-repro", CWD: tmp})
		if err != nil {
			t.Fatal(err)
		}
		if repAgyAuto.State.Context.Limit != 480_000 || repAgyAuto.State.ContextDiagnostics.EffectiveLimitSource != "agy_db_orchestrator" {
			t.Fatalf("Agy autoCompact reprojection mismatch: ctx=%+v diag=%+v", repAgyAuto.State.Context, repAgyAuto.State.ContextDiagnostics)
		}

		// 2. Pi custom reserve=30000, oversized=250000, and invalid settings reprojected both ways!
		res30k := int64(30_000)
		res250k := int64(250_000)
		piCases := []struct {
			sid         string
			hints       *hud.SanitizedHostBudgetHints
			wantAutoLim int64
			wantAutoSrc string
			wantPhysLim int64
		}{
			{"pi-30k", &hud.SanitizedHostBudgetHints{PiReserveTokens: &res30k, PiHasExplicitReserve: true}, 170_000, "pi_settings", 200_000},
			{"pi-over", &hud.SanitizedHostBudgetHints{PiReserveTokens: &res250k, PiHasExplicitReserve: true}, 200_000, "pi_oversized_reserve", 200_000},
			{"pi-inv", &hud.SanitizedHostBudgetHints{PiInvalidCompactionSetting: true}, 200_000, "pi_invalid_settings", 200_000},
		}
		for _, pc := range piCases {
			_ = snapStore.SaveIfChanged(port.SessionSnapshot{
				HostID: "pi", SessionID: pc.sid, CWD: tmp,
				State: hud.CanonicalState{
					HostID: "pi", Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
					Context: hud.MetricRatio{Used: 100_000, Limit: 200_000, HasLimit: true, UsedPct: 50, HasPct: true},
					ContextDiagnostics: &hud.ContextDiagnostics{
						BudgetMode: "physical",
						Evidence: &hud.ContextSourceEvidence{
							SchemaVersion: 1, ModelID: "claude-sonnet-4-5",
							HostUsed: 100_000, HasHostUsed: true, HostLimit: 200_000, HostLimitSource: "host",
							ObservedUsed: 100_000,
							Hints:        pc.hints,
						},
					},
				},
			}, now)
			rAuto, _ := inspectAuto.Inspect(context.Background(), port.InspectRequest{HostID: "pi", SessionID: pc.sid, CWD: tmp})
			if rAuto.State.Context.Limit != pc.wantAutoLim || rAuto.State.ContextDiagnostics.EffectiveLimitSource != pc.wantAutoSrc {
				t.Fatalf("%s autoCompact reprojection got (lim=%d src=%q), want (%d %q)",
					pc.sid, rAuto.State.Context.Limit, rAuto.State.ContextDiagnostics.EffectiveLimitSource, pc.wantAutoLim, pc.wantAutoSrc)
			}
			rPhys, _ := inspectPhys.Inspect(context.Background(), port.InspectRequest{HostID: "pi", SessionID: pc.sid, CWD: tmp})
			if rPhys.State.Context.Limit != pc.wantPhysLim || rPhys.State.ContextDiagnostics.ReconcileState != "physical_mode" {
				t.Fatalf("%s physical reprojection got (lim=%d state=%q), want (%d physical_mode)",
					pc.sid, rPhys.State.Context.Limit, rPhys.State.ContextDiagnostics.ReconcileState, pc.wantPhysLim)
			}
		}
	})

	// (b) Codex full-prefix SHA-256 single-FD continuity rejection & true-append replacement + physical ~ preservation!
	t.Run("codex_single_fd_full_prefix_continuity_reject_and_accept_matrix", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		rolloutPath := filepath.Join(tmp, "rollout-codex.jsonl")

		// Craft exact 102,400-byte initial prefix containing compacted estimate 42_000.
		var prefixBuf bytes.Buffer
		prefixBuf.WriteString(`{"ordinal":1,"type":"session_meta","timestamp":"2026-12-29T10:00:00Z","payload":{"id":"thr-cont"}}` + "\n")
		prefixBuf.WriteString(`{"ordinal":2,"type":"turn_context","timestamp":"2026-12-29T10:00:01Z","payload":{"turn_id":"t1","model":"gpt-5.4"}}` + "\n")
		filler := `{"ordinal":3,"type":"event_msg","timestamp":"2026-12-29T10:00:02Z","payload":{"type":"note","text":"` + strings.Repeat("A", 200) + `"}}` + "\n"
		tailLines := "" +
			`{"ordinal":998,"type":"event_msg","timestamp":"2026-12-29T10:00:03Z","payload":{"type":"context_compacted"}}` + "\n" +
			`{"ordinal":999,"type":"event_msg","timestamp":"2026-12-29T10:00:04Z","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":42000},"model_context_window":258400}}}` + "\n"
		for prefixBuf.Len()+len(filler)+len(tailLines)+100 < 102400 {
			prefixBuf.WriteString(filler)
		}
		padPrefix := `{"ordinal":997,"type":"event_msg","payload":{"type":"pad","p":"`
		padSuffix := `"}}` + "\n"
		padNeed := 102400 - prefixBuf.Len() - len(padPrefix) - len(padSuffix) - len(tailLines)
		prefixBuf.WriteString(padPrefix + strings.Repeat("B", padNeed) + padSuffix)
		prefixBuf.WriteString(tailLines)
		origPrefix := append([]byte(nil), prefixBuf.Bytes()...)
		if len(origPrefix) != 102400 {
			t.Fatalf("origPrefix len = %d, want 102400", len(origPrefix))
		}
		origSum := sha256.Sum256(origPrefix)
		origHex := hex.EncodeToString(origSum[:])

		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		codexSnap := port.SessionSnapshot{
			HostID: "codex", SessionID: "thr-cont", CWD: tmp,
			State: hud.CanonicalState{
				HostID:    "codex",
				Model:     hud.ModelInfo{ID: "gpt-5.4", DisplayName: "GPT-5.4"},
				Workspace: hud.WorkspaceInfo{SessionID: "thr-cont", TranscriptPath: rolloutPath, CWD: tmp},
				Context:   hud.MetricRatio{Used: 42_000, Limit: 360_000, HasLimit: true, UsedPct: 11.7, HasPct: true, Estimated: true},
				ContextDiagnostics: &hud.ContextDiagnostics{
					BudgetMode:              "autoCompact",
					PhysicalLimit:           400_000,
					PhysicalLimitSource:     "host",
					EffectiveLimit:          360_000,
					EffectiveLimitSource:    "codex_default",
					ReconcileState:          "compacted_estimated",
					CompactedActive:         true,
					CompactionEstimatedUsed: 42_000,
					Evidence: &hud.ContextSourceEvidence{
						SchemaVersion:           1,
						ModelID:                 "gpt-5.4",
						HostUsed:                42_000,
						HasHostUsed:             true,
						HostLimit:               258_400,
						HostLimitSource:         "host",
						ObservedUsed:            42_000,
						ObservedEstimated:       true,
						RolloutUsed:             42_000,
						RolloutLimit:            258_400,
						RolloutEstimated:        true,
						RolloutModel:            "gpt-5.4",
						RolloutCompactions:      1,
						RolloutOffset:           102400,
						RolloutSourceGen:        1,
						RolloutPrefixFullSHA256: origHex,
						Hints: &hud.SanitizedHostBudgetHints{
							CodexConfigWindow:   400_000,
							CodexWindowIsUsable: true,
						},
					},
				},
			},
		}
		if err := snapStore.SaveIfChanged(codexSnap, now); err != nil {
			t.Fatal(err)
		}

		// Physical reprojection on snapshot preserves Estimated=true (~42k / 400k)!
		profPhys, _ := config.PresetProfile("full")
		profPhys.Context.BudgetMode = "physical"
		inspectNoCol := app.NewInspectService(snapStore, nil, nil, nil)
		inspectNoCol.SetConfigStore(staticConfigStore{profile: profPhys})
		inspectNoCol.SetNowFn(nowFn)
		repPhys, _ := inspectNoCol.Inspect(context.Background(), port.InspectRequest{HostID: "codex", SessionID: "thr-cont", CWD: tmp})
		if repPhys.State.Context.Used != 42_000 || repPhys.State.Context.Limit != 400_000 || !repPhys.State.Context.Estimated {
			t.Fatalf("Codex physical reprojection lost ~ estimate: %+v", repPhys.State.Context)
		}

		runRolloutCase := func(t *testing.T, fileBytes []byte, afterOpenHook func(string)) port.InspectReport {
			t.Helper()
			if err := os.WriteFile(rolloutPath, fileBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			fc := cache.NewFileCache(t.TempDir()) // fresh evicted cursor cache!
			opts := []transcript.Option{transcript.WithNowFn(nowFn)}
			if afterOpenHook != nil {
				opts = append(opts, transcript.WithContinuityCheckAfterOpenHook(afterOpenHook))
			}
			trCol := transcript.NewCollector(fc, opts...)
			profAuto, _ := config.PresetProfile("full")
			profAuto.Context.BudgetMode = "autoCompact"
			svc := app.NewInspectService(snapStore, []port.Collector{trCol}, nil, nil)
			svc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
			svc.SetConfigStore(staticConfigStore{profile: profAuto})
			svc.SetNowFn(nowFn)
			rep, err := svc.Inspect(context.Background(), port.InspectRequest{HostID: "codex", SessionID: "thr-cont", CWD: tmp})
			if err != nil {
				t.Fatal(err)
			}
			return rep
		}

		appendFreshTurn := `{"ordinal":1000,"type":"event_msg","timestamp":"2026-12-29T10:01:00Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":55000,"output_tokens":500},"last_token_usage":{"input_tokens":55000,"output_tokens":500,"total_tokens":55500},"model_context_window":258400}}}` + "\n" +
			strings.Repeat(`{"ordinal":1001,"type":"event_msg","payload":{"type":"pad","p":"`+strings.Repeat("Z", 180)+`"}}`+"\n", 80)

		// 1. Shorter replacement file (Offset ~ 800) -> REJECTED, preserves 42k ~ estimate!
		shortFile := []byte(`{"ordinal":1,"type":"session_meta","payload":{"id":"thr-cont"}}` + "\n" + appendFreshTurn[:240] + "\n")
		repShort := runRolloutCase(t, shortFile, nil)
		if repShort.State.Context.Used != 42_000 || !repShort.State.Context.Estimated {
			t.Fatalf("shorter replacement rollout must be rejected (keep 42k ~): got %+v", repShort.State.Context)
		}

		// 2. Longer different-content replacement (evicted cursor, Offset > 120000) -> REJECTED!
		diffPrefix := bytes.ReplaceAll(origPrefix, []byte("AAAA"), []byte("XXXX"))
		repEvictedLong := runRolloutCase(t, append(diffPrefix, []byte(appendFreshTurn)...), nil)
		if repEvictedLong.State.Context.Used != 42_000 || !repEvictedLong.State.Context.Estimated {
			t.Fatalf("evicted-cursor longer different rollout must be rejected: got %+v", repEvictedLong.State.Context)
		}

		// 3. >4 KiB middle-tampered file (keeps [0..4096) AND [102144..102400) identical, mutates 50 KiB middle!) -> REJECTED!
		midTampered := append([]byte(nil), origPrefix...)
		if midTampered[50_000] == 'A' {
			midTampered[50_000] = 'Q'
		} else {
			midTampered[50_000] = 'A'
		}
		repMidTamper := runRolloutCase(t, append(midTampered, []byte(appendFreshTurn)...), nil)
		if repMidTamper.State.Context.Used != 42_000 || !repMidTamper.State.Context.Estimated {
			t.Fatalf("50 KiB middle-tampered rollout must be rejected: got %+v", repMidTamper.State.Context)
		}

		// 4. Path-swap TOCTOU injection right after open (original FD holds old prefix with no new turn,
		//    swapped path has fake 99k turn) -> single-FD reads ONLY original FD, NEVER 99k!
		fakeSwapped := append(append([]byte(nil), origPrefix...), []byte(`{"ordinal":1000,"type":"event_msg","timestamp":"2026-12-29T10:01:00Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":99000,"output_tokens":500},"last_token_usage":{"input_tokens":99000,"output_tokens":500,"total_tokens":99500},"model_context_window":258400}}}`+"\n")...)
		repSwap := runRolloutCase(t, origPrefix, func(_ string) {
			alt := rolloutPath + ".swap"
			_ = os.WriteFile(alt, fakeSwapped, 0o600)
			_ = os.Rename(alt, rolloutPath)
		})
		if repSwap.State.Context.Used != 42_000 || !repSwap.State.Context.Estimated {
			t.Fatalf("path-swap TOCTOU leaked swapped file's 99k measurement: got %+v", repSwap.State.Context)
		}

		// 5. Different model appended -> REJECTED!
		diffModelAppend := `{"ordinal":1000,"type":"turn_context","timestamp":"2026-12-29T10:01:00Z","payload":{"turn_id":"t2","model":"o3-mini"}}` + "\n" + appendFreshTurn
		repDiffModel := runRolloutCase(t, append(append([]byte(nil), origPrefix...), []byte(diffModelAppend)...), nil)
		if repDiffModel.State.Context.Used != 42_000 || !repDiffModel.State.Context.Estimated {
			t.Fatalf("different-model rollout must be rejected: got %+v", repDiffModel.State.Context)
		}

		// 6. True append (exact [0..102400) SHA-256 match + appended turn input_tokens=55_000) -> ACCEPTED (55_000, Estimated=false)!
		trueAppend := append(append([]byte(nil), origPrefix...), []byte(appendFreshTurn)...)
		repTrue := runRolloutCase(t, trueAppend, nil)
		if repTrue.State.Context.Used != 55_000 || repTrue.State.Context.Estimated {
			t.Fatalf("true-append rollout must replace estimate with 55_000 Estimated=false, got %+v", repTrue.State.Context)
		}

		// 7. Evicted cursor cache + RolloutSourceGen > 1 (e.g. 3) on true append MUST still be accepted!
		snapStoreGen3 := cache.NewSessionSnapshotStoreWithClock(t.TempDir(), nowFn)
		snapGen3 := codexSnap
		diagCopy := hud.CloneContextDiagnostics(codexSnap.State.ContextDiagnostics)
		diagCopy.Evidence.RolloutSourceGen = 3
		snapGen3.State.ContextDiagnostics = diagCopy
		if err := snapStoreGen3.SaveIfChanged(snapGen3, now); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(rolloutPath, trueAppend, 0o600); err != nil {
			t.Fatal(err)
		}
		fcEvicted := cache.NewFileCache(t.TempDir()) // empty / evicted cursor cache
		trColGen3 := transcript.NewCollector(fcEvicted, transcript.WithNowFn(nowFn))
		profAutoGen3, _ := config.PresetProfile("full")
		profAutoGen3.Context.BudgetMode = "autoCompact"
		svcGen3 := app.NewInspectService(snapStoreGen3, []port.Collector{trColGen3}, nil, nil)
		svcGen3.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fcEvicted))
		svcGen3.SetConfigStore(staticConfigStore{profile: profAutoGen3})
		svcGen3.SetNowFn(nowFn)
		repGen3, err := svcGen3.Inspect(context.Background(), port.InspectRequest{HostID: "codex", SessionID: "thr-cont", CWD: tmp})
		if err != nil {
			t.Fatal(err)
		}
		if repGen3.State.Context.Used != 55_000 || repGen3.State.Context.Estimated {
			t.Fatalf("evicted cursor with RolloutSourceGen=3 must accept verified true append: got %+v", repGen3.State.Context)
		}
	})

	// (c) Catalog-addition drift immunity when snapshot was captured with CatalogRawLimit==0!
	t.Run("catalog_addition_drift_immunity_when_evidence_catalog_raw_limit_zero", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)

		snap := port.SessionSnapshot{
			HostID: "claude", SessionID: "claude-cat0", CWD: tmp,
			State: hud.CanonicalState{
				HostID:  "claude",
				Model:   hud.ModelInfo{ID: "claude-sonnet-4-5", DisplayName: "Claude Sonnet 4.5"},
				Context: hud.MetricRatio{Used: 50_000, Limit: 200_000, HasLimit: true, UsedPct: 25, HasPct: true},
				ContextDiagnostics: &hud.ContextDiagnostics{
					BudgetMode:          "autoCompact",
					PhysicalLimit:       200_000,
					PhysicalLimitSource: "builtin",
					EffectiveLimit:      200_000,
					Evidence: &hud.ContextSourceEvidence{
						SchemaVersion:   1,
						ModelID:         "claude-sonnet-4-5",
						HostUsed:        50_000,
						HasHostUsed:     true,
						ObservedUsed:    50_000,
						CatalogRawLimit: 0, // absent from catalog at capture time!
					},
				},
			},
		}
		if err := snapStore.SaveIfChanged(snap, now); err != nil {
			t.Fatal(err)
		}

		// Live CostResolver now has a catalog entry giving claude-sonnet-4-5 1_000_000!
		catStore := &stubCatalogStore{
			ok: true,
			cat: domainpricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models:        map[string]domainpricing.ModelPrice{"claude-sonnet-4-5": {ContextWindow: 1_000_000}},
			},
		}
		resolver := app.NewCostResolver(catStore, nil, nil)
		profPhys, _ := config.PresetProfile("full")
		profPhys.Context.BudgetMode = "physical"
		svc := app.NewInspectService(snapStore, nil, nil, nil)
		svc.SetCostResolver(resolver)
		svc.SetConfigStore(staticConfigStore{profile: profPhys})
		svc.SetNowFn(nowFn)

		rep, err := svc.Inspect(context.Background(), port.InspectRequest{HostID: "claude", SessionID: "claude-cat0", CWD: tmp})
		if err != nil {
			t.Fatal(err)
		}
		if rep.State.Context.Limit != 200_000 {
			t.Fatalf("snapshot captured with CatalogRawLimit==0 drifted to live catalog %d, want 200_000", rep.State.Context.Limit)
		}
	})
}

func TestInspectOfflineReprojectionPreservesBothAgySwitchedStatesAndCodexBoundary(t *testing.T) {
	now := time.Date(2026, 12, 29, 19, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	t.Run("offline_agy_ordinary_model_preserves_switched_false_and_true", func(t *testing.T) {
		tmp := t.TempDir()
		snapStore := cache.NewSessionSnapshotStoreWithClock(filepath.Join(tmp, "cache"), nowFn)

		// 1. Ordinary model snapshot with AgyDBModelSwitched=false -> autoCompact (479601/512000) <-> physical (479601/1048576).
		snapFalse := port.SessionSnapshot{
			HostID: "agy", SessionID: "agy-off-false", CWD: tmp,
			State: hud.CanonicalState{
				HostID: "agy",
				Model:  hud.ModelInfo{ID: "gemini-4-neon-xhigh", DisplayName: "Gemini Neon (XHigh)"},
				ContextDiagnostics: &hud.ContextDiagnostics{
					BudgetMode: "autoCompact",
					Evidence: &hud.ContextSourceEvidence{
						SchemaVersion:     1,
						ProvenanceVersion: 2,
						ModelID:           "gemini-4-neon-xhigh",
						HostLimit:         1_048_576,
						HostLimitSource:   "host",
						HostUsedPct:       93.8,
						HasHostUsedPct:    true,
						ObservedUsed:      479_601,
						Hints: &hud.SanitizedHostBudgetHints{
							AgyDBAvailable:      true,
							AgyDBUsableGenCount: 1,
							AgyDBCtxUsed:        479_601,
							AgyDBCtxMax:         512_000,
							AgyDBModelSwitched:  false,
						},
					},
				},
			},
		}
		if err := snapStore.SaveIfChanged(snapFalse, now); err != nil {
			t.Fatal(err)
		}

		// 2. Ordinary model snapshot with AgyDBModelSwitched=true -> preserves AgyDBAvailable=true & AgyDBModelSwitched=true in both modes!
		snapTrue := port.SessionSnapshot{
			HostID: "agy", SessionID: "agy-off-true", CWD: tmp,
			State: hud.CanonicalState{
				HostID: "agy",
				Model:  hud.ModelInfo{ID: "gemini-5-neon-xhigh", DisplayName: "Gemini Neon (XHigh)"},
				ContextDiagnostics: &hud.ContextDiagnostics{
					BudgetMode: "autoCompact",
					Evidence: &hud.ContextSourceEvidence{
						SchemaVersion:     1,
						ProvenanceVersion: 2,
						ModelID:           "gemini-5-neon-xhigh",
						HostLimit:         1_048_576,
						HostLimitSource:   "host",
						HostUsedPct:       61.0,
						HasHostUsedPct:    true,
						Hints: &hud.SanitizedHostBudgetHints{
							AgyDBAvailable:      true,
							AgyDBUsableGenCount: 1,
							AgyDBCtxUsed:        479_601,
							AgyDBCtxMax:         512_000,
							AgyDBModelSwitched:  true,
						},
					},
				},
			},
		}
		if err := snapStore.SaveIfChanged(snapTrue, now); err != nil {
			t.Fatal(err)
		}

		profAuto, _ := config.PresetProfile("full")
		profAuto.Context.BudgetMode = "autoCompact"
		inspectAuto := app.NewInspectService(snapStore, nil, nil, nil)
		inspectAuto.SetConfigStore(staticConfigStore{profile: profAuto})
		inspectAuto.SetNowFn(nowFn)

		profPhys, _ := config.PresetProfile("full")
		profPhys.Context.BudgetMode = "physical"
		inspectPhys := app.NewInspectService(snapStore, nil, nil, nil)
		inspectPhys.SetConfigStore(staticConfigStore{profile: profPhys})
		inspectPhys.SetNowFn(nowFn)

		// Verify AgyDBModelSwitched=false bidirectional reprojection
		rFalseAuto, err := inspectAuto.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "agy-off-false", CWD: tmp})
		if err != nil {
			t.Fatal(err)
		}
		if rFalseAuto.State.Context.Used != 479_601 || rFalseAuto.State.Context.Limit != 512_000 ||
			rFalseAuto.State.ContextDiagnostics.Evidence.Hints.AgyDBModelSwitched {
			t.Fatalf("offline switched=false autoCompact mismatch: ctx=%+v diag=%+v", rFalseAuto.State.Context, rFalseAuto.State.ContextDiagnostics)
		}
		rFalsePhys, err := inspectPhys.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "agy-off-false", CWD: tmp})
		if err != nil {
			t.Fatal(err)
		}
		if rFalsePhys.State.Context.Used != 479_601 || rFalsePhys.State.Context.Limit != 1_048_576 ||
			rFalsePhys.State.ContextDiagnostics.Evidence.Hints.AgyDBModelSwitched {
			t.Fatalf("offline switched=false physical mismatch: ctx=%+v diag=%+v", rFalsePhys.State.Context, rFalsePhys.State.ContextDiagnostics)
		}

		// Verify AgyDBModelSwitched=true bidirectional reprojection preserves AgyDBAvailable=true & AgyDBModelSwitched=true!
		for _, pair := range []struct {
			name string
			svc  *app.InspectService
		}{
			{"autoCompact", inspectAuto},
			{"physical", inspectPhys},
		} {
			rep, err := pair.svc.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "agy-off-true", CWD: tmp})
			if err != nil {
				t.Fatal(err)
			}
			if rep.State.ContextDiagnostics == nil || rep.State.ContextDiagnostics.Evidence == nil ||
				rep.State.ContextDiagnostics.Evidence.Hints == nil ||
				!rep.State.ContextDiagnostics.Evidence.Hints.AgyDBAvailable ||
				!rep.State.ContextDiagnostics.Evidence.Hints.AgyDBModelSwitched {
				t.Fatalf("offline switched=true (%s) lost AgyDBAvailable/AgyDBModelSwitched: %+v", pair.name, rep.State.ContextDiagnostics)
			}
			if rep.State.Context.Used != 0 {
				t.Fatalf("offline switched=true (%s) leaked stale DB used: %+v", pair.name, rep.State.Context)
			}
		}
	})

	t.Run("codex_snapshot_custom_model_rejects_live_rollout_custom_model_fast", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		rolloutPath := filepath.Join(tmp, "rollout-fast.jsonl")

		prefix := "" +
			`{"ordinal":1,"type":"session_meta","timestamp":"2026-12-29T10:00:00Z","payload":{"id":"thr-fast"}}` + "\n" +
			`{"ordinal":2,"type":"turn_context","timestamp":"2026-12-29T10:00:01Z","payload":{"turn_id":"t1","model":"custom-model"}}` + "\n" +
			`{"ordinal":3,"type":"event_msg","timestamp":"2026-12-29T10:00:02Z","payload":{"type":"context_compacted"}}` + "\n" +
			`{"ordinal":4,"type":"event_msg","timestamp":"2026-12-29T10:00:03Z","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":42000},"model_context_window":258400}}}` + "\n"
		origSum := sha256.Sum256([]byte(prefix))
		origHex := hex.EncodeToString(origSum[:])

		appended := "" +
			`{"ordinal":5,"type":"turn_context","timestamp":"2026-12-29T10:01:00Z","payload":{"turn_id":"t2","model":"custom-model-fast"}}` + "\n" +
			`{"ordinal":6,"type":"event_msg","timestamp":"2026-12-29T10:01:01Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":88000,"output_tokens":500},"last_token_usage":{"input_tokens":88000,"output_tokens":500,"total_tokens":88500},"model_context_window":258400}}}` + "\n"
		if err := os.WriteFile(rolloutPath, []byte(prefix+appended), 0o600); err != nil {
			t.Fatal(err)
		}

		snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
		if err := snapStore.SaveIfChanged(port.SessionSnapshot{
			HostID: "codex", SessionID: "thr-fast", CWD: tmp,
			State: hud.CanonicalState{
				HostID:    "codex",
				Model:     hud.ModelInfo{ID: "custom-model", DisplayName: "Custom Model"},
				Workspace: hud.WorkspaceInfo{SessionID: "thr-fast", TranscriptPath: rolloutPath, CWD: tmp},
				Context:   hud.MetricRatio{Used: 42_000, Limit: 360_000, HasLimit: true, UsedPct: 11.7, HasPct: true, Estimated: true},
				ContextDiagnostics: &hud.ContextDiagnostics{
					BudgetMode: "autoCompact",
					Evidence: &hud.ContextSourceEvidence{
						SchemaVersion:           1,
						ModelID:                 "custom-model",
						HostUsed:                42_000,
						HasHostUsed:             true,
						HostLimit:               258_400,
						HostLimitSource:         "host",
						ObservedUsed:            42_000,
						ObservedEstimated:       true,
						RolloutUsed:             42_000,
						RolloutLimit:            258_400,
						RolloutEstimated:        true,
						RolloutModel:            "custom-model",
						RolloutCompactions:      1,
						RolloutOffset:           int64(len(prefix)),
						RolloutSourceGen:        1,
						RolloutPrefixFullSHA256: origHex,
						Hints: &hud.SanitizedHostBudgetHints{
							CodexConfigWindow:   400_000,
							CodexWindowIsUsable: true,
						},
					},
				},
			},
		}, now); err != nil {
			t.Fatal(err)
		}

		fc := cache.NewFileCache(t.TempDir())
		trCol := transcript.NewCollector(fc, transcript.WithNowFn(nowFn))
		profAuto, _ := config.PresetProfile("full")
		profAuto.Context.BudgetMode = "autoCompact"
		svc := app.NewInspectService(snapStore, []port.Collector{trCol}, nil, nil)
		svc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
		svc.SetConfigStore(staticConfigStore{profile: profAuto})
		svc.SetNowFn(nowFn)

		rep, err := svc.Inspect(context.Background(), port.InspectRequest{HostID: "codex", SessionID: "thr-fast", CWD: tmp})
		if err != nil {
			t.Fatal(err)
		}
		if rep.State.Context.Used != 42_000 || !rep.State.Context.Estimated {
			t.Fatalf("Codex custom-model must reject custom-model-fast rollout replacement: got %+v", rep.State.Context)
		}
	})
}
