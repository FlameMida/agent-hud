package app_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func boolPtr(v bool) *bool { return &v }

func TestPreviewDraftZeroDiskWriteCoversAll18ModulesAndCustom(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	diskOrig := "// keep untouched\n{\n  \"preset\": \"full\"\n}\n"
	if err := os.WriteFile(cfgPath, []byte(diskOrig), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	builder := layout.NewBuilder(tr)
	svc := app.NewPreviewService(cfgStore, builder, ansi.NewEmitter(), tr)
	svc.SetNamedEmitter("uitree", uitree.NewEmitter())

	draft := config.Profile{
		Preset: "full",
		Locale: "en",
		Layout: config.LayoutSpec{
			Rows: []config.RowSpec{
				{Left: []string{"status", "model", "context", "memory"}, Right: []string{"cost"}},
				{Left: []string{"quota", "mcp", "custom:k8s"}},
			},
		},
		Cost: config.CostSpec{
			Enabled:    boolPtr(true),
			Currency:   "$",
			ShowDaily:  boolPtr(true),
			ShowWeekly: boolPtr(true),
		},
		CustomSegments: map[string]config.CustomSegmentSpec{
			"k8s": {Command: "echo prod-us", Label: "k8s"},
		},
	}

	ctx := context.Background()
	out150, err := svc.Preview(ctx, port.PreviewRequest{
		HostID:       "claude",
		Width:        150,
		DraftProfile: &draft,
	})
	if err != nil {
		t.Fatalf("Preview width=150 failed: %v", err)
	}
	s150 := string(out150)
	for _, want := range []string{"mem", "mcp:", "k8s", "Week"} {
		if !strings.Contains(s150, want) {
			t.Fatalf("expected wide width=150 draft preview to contain %q, got:\n%s", want, s150)
		}
	}

	out120, err := svc.Preview(ctx, port.PreviewRequest{
		HostID:       "claude",
		Width:        120,
		DraftProfile: &draft,
	})
	if err != nil {
		t.Fatalf("Preview width=120 failed: %v", err)
	}
	s120 := string(out120)
	for _, want := range []string{"mem", "mcp:", "k8s", "$0.48"} {
		if !strings.Contains(s120, want) {
			t.Fatalf("expected width=120 draft preview to contain %q, got:\n%s", want, s120)
		}
	}

	out80, err := svc.Preview(ctx, port.PreviewRequest{
		HostID:       "claude",
		Width:        80,
		DraftProfile: &draft,
	})
	if err != nil {
		t.Fatalf("Preview width=80 failed: %v", err)
	}
	if len(out80) == 0 {
		t.Fatalf("expected non-empty width=80 draft preview")
	}

	outCodex, err := svc.Preview(ctx, port.PreviewRequest{
		HostID:       "codex",
		Width:        120,
		Format:       "uitree",
		DraftProfile: &draft,
	})
	if err != nil {
		t.Fatalf("Preview codex uitree failed: %v", err)
	}
	if !json.Valid(outCodex) {
		t.Fatalf("expected valid JSON for codex uitree preview, got:\n%s", string(outCodex))
	}

	// Disk config.jsonc MUST remain byte-for-byte unchanged.
	afterDisk, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterDisk) != diskOrig {
		t.Fatalf("disk config.jsonc mutated during draft preview!")
	}
}

func TestSessionSnapshotDedupeDoctorNoPollutionSupplementAndEmptyFallback(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	cacheDir := filepath.Join(tmp, "cache")
	wsDir := filepath.Join(tmp, "workspace")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Create a workspace rule file so workspace collector detects RuleFiles > 0 when supplemented.
	if err := os.WriteFile(filepath.Join(wsDir, "CLAUDE.md"), []byte("# rules\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Build a transcript containing TodoWrite, Agent/Task subagent, and completed Read tool target.
	transcriptPath := filepath.Join(tmp, "session.jsonl")
	transcriptLines := strings.Join([]string{
		`{"type":"assistant","timestamp":"2026-12-07T10:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu-read","name":"Read","input":{"file_path":"/repo/internal/app/inspect_service.go"}},{"type":"tool_use","id":"tu-todo","name":"TodoWrite","input":{"todos":[{"content":"Implement snapshot store","status":"completed"},{"content":"Wire inspect CLI","status":"in_progress"}]}},{"type":"tool_use","id":"tu-agent","name":"Agent","input":{"role":"Code Reviewer","description":"Review diff"}}]}}`,
		`{"type":"user","timestamp":"2026-12-07T10:00:05Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu-read","is_error":false}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(transcriptPath, []byte(transcriptLines), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgStore := jsonc.NewStore(cfgDir)
	fileCache := cache.NewFileCache(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	sessionSnap := cache.NewSessionSnapshotStore(cacheDir)
	tr, _ := i18n.NewEmbedTranslator("")
	builder := layout.NewBuilder(tr)

	collectors := []port.Collector{
		transcript.NewCollector(fileCache),
		workspace.NewCollector(fileCache),
	}
	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"codex":  codex.NewNormalizer(),
	}
	renderSvc := app.NewRenderService(hosts, cfgStore, collectors, ledger, quotaSnap, builder, ansi.NewEmitter(), tr)
	renderSvc.SetNamedEmitter("uitree", uitree.NewEmitter())
	renderSvc.SetSessionSnapshotStore(sessionSnap)

	settingsStore := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
		"HOME": filepath.Join(tmp, "home"),
		"PATH": "",
	}))
	doctorSvc := app.NewDoctorService("test", cfgStore, renderSvc, settingsStore)

	// 1. Render real claude session at narrow width=80 (where full preset hides "environment" & "session").
	stdinPayload, _ := json.Marshal(map[string]any{
		"session_id":      "sess-real-1",
		"cwd":             wsDir,
		"transcript_path": transcriptPath,
		"model":           map[string]any{"id": "claude-opus-4-6", "display_name": "Opus 4.6"},
		"context_window":  map[string]any{"used_percentage": 42, "context_window_size": 200000},
		"cost":            map[string]any{"total_cost_usd": 0.75},
	})
	ctx := context.Background()
	if _, err := renderSvc.Render(ctx, port.RenderRequest{
		HostID:        "claude",
		RawStdin:      stdinPayload,
		WidthOverride: 80,
		CWD:           wsDir,
	}); err != nil {
		t.Fatalf("claude render failed: %v", err)
	}

	// 2. Run DoctorService.Diagnose("all", wsDir) which fires SmokeCheck renders — MUST NOT pollute snapshots!
	if _, err := doctorSvc.Diagnose(ctx, "all", wsDir); err != nil {
		t.Fatalf("doctor diagnose failed: %v", err)
	}

	// 3. InspectService MUST return real claude session (not SmokeCheck), with task items, agent items,
	//    completed tool target, AND supplemented workspace env (RuleFiles >= 1).
	inspectSvc := app.NewInspectService(sessionSnap, collectors, ledger, quotaSnap)
	report, err := inspectSvc.Inspect(ctx, port.InspectRequest{CWD: wsDir})
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if report.FallbackEmpty {
		t.Fatalf("expected non-empty snapshot report, got FallbackEmpty=true")
	}
	if report.HostID != "claude" || report.SessionID != "sess-real-1" {
		t.Fatalf("expected real claude session sess-real-1, got host=%q session=%q model=%q",
			report.HostID, report.SessionID, report.State.Model.DisplayName)
	}
	if strings.Contains(report.State.Model.DisplayName, "SmokeCheck") {
		t.Fatalf("doctor SmokeCheck polluted session snapshots!")
	}
	if report.State.Tasks == nil || len(report.State.Tasks.Items) != 2 {
		t.Fatalf("expected 2 task items from TodoWrite, got %+v", report.State.Tasks)
	}
	if report.State.Agents == nil || len(report.State.Agents.Items) == 0 || !report.State.Agents.Items[0].Running {
		t.Fatalf("expected running subagent item, got %+v", report.State.Agents)
	}
	foundReadTarget := false
	for _, tc := range report.State.Tools {
		if tc.Name == "Read" && tc.Target == "inspect_service.go" {
			foundReadTarget = true
		}
	}
	if !foundReadTarget {
		t.Fatalf("expected completed Read tool to preserve last target inspect_service.go, got %+v", report.State.Tools)
	}
	if report.State.Env == nil || report.State.Env.RuleFiles < 1 {
		t.Fatalf("expected live workspace collector supplement to populate Env.RuleFiles >= 1, got %+v", report.State.Env)
	}

	// 4. Empty cache directory MUST degrade cleanly with FallbackEmpty=true, live workspace probe,
	//    deduped quota snapshots (claude + provider-anthropic -> 1 entry) with Stale flag, and ledger totals.
	emptyCache := filepath.Join(tmp, "empty-cache")
	emptySession := cache.NewSessionSnapshotStore(emptyCache)
	emptyLedger := cache.NewCostLedger(emptyCache)
	emptyQuota := cache.NewQuotaSnapshotStore(emptyCache, 5*time.Minute)

	staleTime := time.Now().Add(-10 * time.Minute)
	sampleBuckets := []hud.QuotaBucket{{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: 60, HasPct: true}}}
	_ = emptyQuota.Save("provider-anthropic", sampleBuckets, staleTime)
	_ = emptyQuota.Save("claude", sampleBuckets, staleTime)
	_, _, _ = emptyLedger.RecordAndSummarize("claude:s1", 1.25, time.Now())

	emptyInspect := app.NewInspectService(emptySession, collectors, emptyLedger, emptyQuota)
	// Verify default cost.enabled=false control skips ledger summary cleanly.
	disabledFallback, err := emptyInspect.Inspect(ctx, port.InspectRequest{CWD: wsDir})
	if err != nil {
		t.Fatalf("default disabled fallback Inspect failed: %v", err)
	}
	if disabledFallback.CostEnabled || disabledFallback.Ledger.TodayUSD != 0 || disabledFallback.Ledger.SessionCount != 0 {
		t.Fatalf("expected default disabled fallback to have CostEnabled=false and zero ledger summary, got enabled=%v ledger=%+v",
			disabledFallback.CostEnabled, disabledFallback.Ledger)
	}
	// Inject real JSONC config enabling cost.enabled=true and verify full fallback ledger summary.
	emptyCfgDir := filepath.Join(tmp, "empty-cfg")
	if err := os.MkdirAll(emptyCfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(emptyCfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	emptyInspect.SetConfigStore(jsonc.NewStore(emptyCfgDir))
	fallback, err := emptyInspect.Inspect(ctx, port.InspectRequest{CWD: wsDir})
	if err != nil {
		t.Fatalf("empty fallback Inspect failed: %v", err)
	}
	if !fallback.CostEnabled {
		t.Fatalf("expected CostEnabled=true with cost.enabled=true config")
	}
	if !fallback.FallbackEmpty {
		t.Fatalf("expected FallbackEmpty=true on empty session store")
	}
	if fallback.State.Env == nil || fallback.State.Env.RuleFiles < 1 {
		t.Fatalf("expected fallback Inspect to run local workspace collector, got %+v", fallback.State.Env)
	}
	if len(fallback.Quotas) != 1 || !fallback.Quotas[0].Stale {
		t.Fatalf("expected 1 deduped stale quota entry, got %+v", fallback.Quotas)
	}
	if fallback.Ledger.TodayUSD < 1.24 || fallback.Ledger.SessionCount < 1 {
		t.Fatalf("expected ledger summary today>=1.25 and sessionCount>=1, got %+v", fallback.Ledger)
	}
}

func TestPreviewServiceDualBudgetModeZeroDiskWrite(t *testing.T) {
	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	orig := `{"preset":"full"}` + "\n"
	if err := os.WriteFile(cfgPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgStore := jsonc.NewStore(cfgDir)
	tr, _ := i18n.NewEmbedTranslator("")
	svc := app.NewPreviewService(cfgStore, layout.NewBuilder(tr), ansi.NewEmitter(), tr)

	// Pi synthetic sample (420k / 1M): autoCompact projects 420k/983.6k (43%), physical projects 420k/1M (42%)!
	draftAuto := config.Profile{Preset: "full", Locale: "en", Context: config.ContextSpec{BudgetMode: "autoCompact"}}
	outAuto, err := svc.Preview(context.Background(), port.PreviewRequest{HostID: "pi", Width: 140, DraftProfile: &draftAuto})
	if err != nil {
		t.Fatal(err)
	}
	plainAuto := stripTestANSI(string(outAuto))
	if !strings.Contains(plainAuto, "43% 420k/983.6k") {
		t.Fatalf("Preview Pi autoCompact want 43%% 420k/983.6k, got:\n%s", plainAuto)
	}

	draftPhys := config.Profile{Preset: "full", Locale: "en", Context: config.ContextSpec{BudgetMode: "physical"}}
	outPhys, err := svc.Preview(context.Background(), port.PreviewRequest{HostID: "pi", Width: 140, DraftProfile: &draftPhys})
	if err != nil {
		t.Fatal(err)
	}
	plainPhys := stripTestANSI(string(outPhys))
	if !strings.Contains(plainPhys, "42% 420k/1M") {
		t.Fatalf("Preview Pi physical want 42%% 420k/1M, got:\n%s", plainPhys)
	}

	// Disk config MUST remain untouched.
	after, _ := os.ReadFile(cfgPath)
	if string(after) != orig {
		t.Fatal("PreviewService mutated config.jsonc on disk!")
	}
}
