package app_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type spyQuotaNoteTranslator struct {
	noteSentinel string
}

func (s *spyQuotaNoteTranslator) ResolveLocale(configured string, _ map[string]string) string {
	if configured == "" || configured == "auto" {
		return "en"
	}
	return configured
}

func (s *spyQuotaNoteTranslator) Text(_ string, key string, _ map[string]any) string {
	if key == "inspect.quota.note" {
		return s.noteSentinel
	}
	return key
}

func (s *spyQuotaNoteTranslator) HUD(_, _, key string, _ map[string]any) string {
	return key
}

func TestInspectZeroDiskWritesParityWithRenderAndZeroSensitiveLeakage(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	cacheDir := filepath.Join(tmp, "cache")
	workDir := filepath.Join(tmp, "work")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Configure catalog/override pricing so CostResolver produces deterministic known-source costs,
	// including two distinct model keys that contain secrets (must NOT collide during internal pricing!).
	cfgContent := `{
  "preset": "full",
  "cost": {"enabled": true, "source": "catalog"},
  "pricing": {
    "overrides": {
      "claude-sonnet-4-20250514": {"input": 3.0, "output": 15.0},
      "custom/relay-model?token=sk-livekey999999": {"input": 10.0, "output": 20.0, "contextWindow": 512000},
      "custom/relay-model?token=sk-otherkey888888": {"input": 100.0, "output": 200.0}
    }
  }
}`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfgContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed a Claude JSONL transcript with 1 completed response (req-1).
	transcriptPath := filepath.Join(workDir, "claude-inspect-sess.jsonl")
	line1 := `{"type":"assistant","timestamp":"2026-12-14T10:00:00.000Z","requestId":"req-1","message":{"id":"msg-1","model":"claude-sonnet-4-20250514","content":[{"type":"thinking","thinking":"plan","thinkingDurationMs":500},{"type":"text","text":"hello"}],"usage":{"input_tokens":1000000,"output_tokens":500,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}` + "\n"
	line1Req := `{"type":"api-request","timestamp":"2026-12-14T09:59:58.000Z","requestId":"req-1"}` + "\n"
	if err := os.WriteFile(transcriptPath, []byte(line1Req+line1), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 14, 10, 5, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	cfgStore := jsonc.NewStore(cfgDir)
	fileCache := cache.NewFileCache(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	sessionSnap := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
	hookStore := cache.NewHookEventStore(cacheDir)
	catStore := pricing.NewCatalogStore(cacheDir)
	costState := cache.NewCostStateStore(cacheDir)
	costResolver := app.NewCostResolver(catStore, costState, ledger)
	spyTr := &spyQuotaNoteTranslator{noteSentinel: "CUSTOM_SENTINEL_QUOTA_NOTE_V2"}

	// Seed an Agy account-scoped quota snapshot whose raw scopeKey contains agy-0123456789ab.
	if err := quotaSnap.Save("agy-0123456789ab", []hud.QuotaBucket{{
		ID:    "5h",
		Label: "5h",
		Ratio: hud.MetricRatio{UsedPct: 42, HasPct: true},
	}}, now); err != nil {
		t.Fatalf("seed agy quota snapshot: %v", err)
	}

	txCol := transcript.NewCollector(fileCache, transcript.WithNowFn(nowFn))
	renderSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
		cfgStore,
		[]port.Collector{txCol},
		ledger,
		quotaSnap,
		layout.NewBuilder(spyTr),
		ansi.NewEmitter(),
		spyTr,
	)
	renderSvc.SetSessionSnapshotStore(sessionSnap)
	renderSvc.SetHookEventStore(hookStore)
	renderSvc.SetCostResolver(costResolver)
	renderSvc.SetNowFn(nowFn)

	stdinJSON := `{"session_id":"sess-inspect-1","transcript_path":` + jsonString(transcriptPath) + `,"model":{"id":"claude-sonnet-4-20250514","display_name":"Sonnet 4"},"workspace":{"current_dir":` + jsonString(workDir) + `}}`
	if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
		HostID:   "claude",
		RawStdin: []byte(stdinJSON),
		CWD:      workDir,
		Env:      map[string]string{"HOME": tmp, "PWD": workDir},
	}); err != nil {
		t.Fatalf("initial Render failed: %v", err)
	}

	// Inject sensitive payloads into persisted snapshots (multi-session list + primary session)
	// including plaintext email, Bearer secret, sk-livekey, 64-hex AccountEmailHash, and agy-0123456789ab.
	const (
		secretEmail     = "user@corp.com"
		secretBearer    = "Bearer sk-secret123"
		secretAPIKey    = "sk-livekey999999"
		secretAgyScope  = "agy-0123456789ab"
		secretEmailHash = "deadbeef0123456789abcdef0123456789abcdef0123456789abcdef01234567"
	)

	loadedSnap, ok := sessionSnap.LoadLatest("claude", "sess-inspect-1")
	if !ok {
		t.Fatalf("expected initial session snapshot to exist")
	}
	loadedSnap.State.Session = &hud.SessionMeta{
		Title:            "Audit " + secretEmail + " with " + secretBearer + " scope=" + secretAgyScope,
		AccountEmailHash: secretEmailHash,
	}
	loadedSnap.State.Tools = []hud.ToolChip{{
		Name:   "curl",
		Target: "https://api.example.com?api_key=" + secretAPIKey + " -H '" + secretBearer + "' " + secretEmail,
		Count:  1,
	}}
	loadedSnap.State.Tasks = &hud.TaskCounts{
		Done:  0,
		Total: 1,
		Items: []hud.TaskItem{{Text: "Rotate " + secretAPIKey + " for " + secretEmail + " " + secretAgyScope}},
	}
	loadedSnap.State.Agents = &hud.AgentCounts{
		Running: 1,
		Total:   1,
		Items:   []hud.AgentItem{{Role: "Reviewer " + secretEmail + " " + secretAgyScope, Running: true}},
	}
	if err := sessionSnap.SaveIfChanged(loadedSnap, now); err != nil {
		t.Fatalf("save poisoned snapshot 1: %v", err)
	}

	// Second session in multi-session list containing secrets in SessionID, CWD, and Model.
	if err := sessionSnap.SaveIfChanged(port.SessionSnapshot{
		SchemaVersion:  1,
		CapturedAtUnix: now.Add(-10 * time.Second).Unix(),
		HostID:         "agy",
		SessionID:      "sess-" + secretAgyScope + "-" + secretEmail,
		CWD:            "/tmp/" + secretAgyScope + "/" + secretEmail,
		State: hud.CanonicalState{
			HostID: "agy",
			Model:  hud.ModelInfo{ID: "gemini-" + secretAPIKey, DisplayName: "Gemini " + secretBearer},
			Speed: &hud.SpeedInfo{
				CurrentTokSec:     88.5,
				CurrentProvenance: hud.SpeedProvenanceMeasured,
				SessionAvgTokSec:  88.5,
				SampleCount:       2,
				TTFTMs:            0,
				TTFTProvenance:    hud.SpeedProvenanceUnavailable,
			},
			Session: &hud.SessionMeta{
				Title:            "Agy " + secretEmail,
				AccountEmailHash: secretEmailHash,
			},
		},
	}, now); err != nil {
		t.Fatalf("save poisoned snapshot 2: %v", err)
	}

	// Append a NEW completed response (req-2) to the transcript AFTER the initial render
	// so Inspect MUST scan the new lines read-only without mutating cursor cache or .last-prune!
	line2Req := `{"type":"api-request","timestamp":"2026-12-14T10:00:10.000Z","requestId":"req-2"}` + "\n"
	line2 := `{"type":"assistant","timestamp":"2026-12-14T10:00:15.000Z","requestId":"req-2","message":{"id":"msg-2","model":"claude-sonnet-4-20250514","content":[{"type":"thinking","thinking":"deep","thinkingDurationMs":1000},{"type":"text","text":"done"}],"usage":{"input_tokens":1000000,"output_tokens":1000,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}` + "\n"
	f, err := os.OpenFile(transcriptPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line2Req + line2); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()

	// Record byte-for-byte disk snapshot of cacheDir BEFORE running Inspect / ListSessions / Plain / TUI!
	beforeCache := snapshotDirTree(t, cacheDir)

	roCache := cache.NewReadOnlyCacheStore(fileCache)
	inspectSvc := app.NewInspectService(
		sessionSnap,
		[]port.Collector{txCol},
		ledger,
		quotaSnap,
	)
	inspectSvc.SetReadOnlyCacheStore(roCache)
	inspectSvc.SetHookEventStore(hookStore)
	inspectSvc.SetConfigStore(cfgStore)
	inspectSvc.SetCostResolver(costResolver)
	inspectSvc.SetNowFn(nowFn)

	rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{
		HostID:    "claude",
		SessionID: "sess-inspect-1",
		CWD:       workDir,
		Env:       map[string]string{"HOME": tmp, "PWD": workDir},
	})
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}

	sessions, err := inspectSvc.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}

	plainOut := tui.FormatInspectPlain(rep, spyTr, "en")

	tuiModel := tui.NewInspectModel(tui.Deps{
		Inspect:    inspectSvc,
		Translator: spyTr,
	}, tui.InspectOptions{
		CWD:           workDir,
		Host:          "claude",
		SessionID:     "sess-inspect-1",
		Locale:        "en",
		Env:           map[string]string{"HOME": tmp, "PWD": workDir},
		ReducedMotion: true,
	})
	tuiModel.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	tuiOut := tuiModel.View().Content

	// 1. Assert byte-for-byte ZERO disk writes in cacheDir (including cursors and .last-prune)!
	afterCache := snapshotDirTree(t, cacheDir)
	assertDirTreeUnchanged(t, "inspect", beforeCache, afterCache)

	// 2. Assert 100% parity with Render on SpeedInfo (incl. ttftMs/ttftProvenance) and CostInfo/source!
	// Evaluate expected state using a fresh read-only collector + EvaluateTelemetryReadOnly (identical to Render).
	roTxCol := txCol.WithCache(roCache)
	expectedState := hud.CanonicalState{
		HostID:    "claude",
		NowUnixMs: now.UnixMilli(),
		Model:     hud.ModelInfo{ID: "claude-sonnet-4-20250514", DisplayName: "Sonnet 4"},
		Workspace: hud.WorkspaceInfo{CWD: workDir, TranscriptPath: transcriptPath, SessionID: "sess-inspect-1"},
	}
	if err := roTxCol.Collect(context.Background(), &expectedState); err != nil {
		t.Fatalf("reference transcript collect failed: %v", err)
	}
	prof, _, _ := cfgStore.LoadEffective(workDir, "")
	app.EvaluateTelemetryReadOnly(&expectedState, prof.WithHostOverride("claude"), app.TelemetryReadOnlyDeps{
		CostResolver: costResolver,
		QuotaSnap:    quotaSnap,
		HookStore:    hookStore,
	}, now)

	if rep.State.Speed == nil || expectedState.Speed == nil {
		t.Fatalf("expected non-nil SpeedInfo on both Inspect (%+v) and Render (%+v)", rep.State.Speed, expectedState.Speed)
	}
	if math.Abs(rep.State.Speed.CurrentTokSec-expectedState.Speed.CurrentTokSec) > 1e-6 ||
		rep.State.Speed.CurrentProvenance != expectedState.Speed.CurrentProvenance ||
		math.Abs(rep.State.Speed.SessionAvgTokSec-expectedState.Speed.SessionAvgTokSec) > 1e-6 ||
		rep.State.Speed.TTFTMs != expectedState.Speed.TTFTMs ||
		rep.State.Speed.TTFTProvenance != expectedState.Speed.TTFTProvenance {
		t.Fatalf("Inspect SpeedInfo mismatch vs Render:\n  inspect=%+v\n  render =%+v", rep.State.Speed, expectedState.Speed)
	}
	if rep.State.Cost == nil || expectedState.Cost == nil {
		t.Fatalf("expected non-nil CostInfo on both Inspect (%+v) and Render (%+v)", rep.State.Cost, expectedState.Cost)
	}
	if math.Abs(rep.State.Cost.SessionUSD-expectedState.Cost.SessionUSD) > 1e-6 ||
		rep.State.Cost.Source != expectedState.Cost.Source ||
		rep.State.Cost.Estimated != expectedState.Cost.Estimated {
		t.Fatalf("Inspect CostInfo mismatch vs Render:\n  inspect=%+v\n  render =%+v", rep.State.Cost, expectedState.Cost)
	}
	// Confirm newly appended line2 (each turn has 1M input > 200k long-context threshold -> 2x input $6/M + 1.5x output $22.5/M):
	// total 2M long-context input ($12.00) + 1500 long-context output ($0.03375) = $12.03375!
	if math.Abs(rep.State.Cost.SessionUSD-12.03375) > 1e-4 {
		t.Fatalf("expected Inspect to include newly appended transcript cost ~$12.03375, got $%.6f", rep.State.Cost.SessionUSD)
	}

	// 3. Assert BOTH --plain and TUI render inspect.quota.note via Translator (no hardcoded old copy!).
	if !strings.Contains(plainOut, spyTr.noteSentinel) {
		t.Fatalf("FormatInspectPlain did not render inspect.quota.note via Translator:\n%s", plainOut)
	}
	if !strings.Contains(tuiOut, spyTr.noteSentinel) {
		t.Fatalf("TUI InspectModel did not render inspect.quota.note via Translator:\n%s", tuiOut)
	}
	// Assert explicit Speed/TTFT & Cost source info are present in JSON, --plain, and TUI.
	repJSONBytes, _ := json.Marshal(rep)
	repJSON := string(repJSONBytes)
	sessJSONBytes, _ := json.Marshal(sessions)
	sessJSON := string(sessJSONBytes)

	if !strings.Contains(repJSON, `"ttftMs":`) || !strings.Contains(repJSON, `"ttftProvenance":`) {
		t.Fatalf("Inspect JSON missing explicit ttftMs/ttftProvenance: %s", repJSON)
	}
	if !strings.Contains(plainOut, "Speed:") || !strings.Contains(plainOut, "ttft=") {
		t.Fatalf("FormatInspectPlain missing Speed/TTFT output:\n%s", plainOut)
	}
	if !strings.Contains(tuiOut, "TTFT") && !strings.Contains(tuiOut, "ttft") {
		t.Fatalf("TUI InspectModel missing Speed/TTFT output:\n%s", tuiOut)
	}

	// 4. Assert ZERO sensitive leakage across JSON, ListSessions JSON, --plain, and TUI!
	forbidden := []string{
		secretEmail,
		secretBearer,
		"sk-secret123",
		secretAPIKey,
		secretAgyScope,
		secretEmailHash,
	}
	outputs := map[string]string{
		"InspectJSON":      repJSON,
		"ListSessionsJSON": sessJSON,
		"FormatPlain":      plainOut,
		"TUIView":          tuiOut,
	}
	for name, out := range outputs {
		for _, bad := range forbidden {
			if strings.Contains(out, bad) {
				t.Fatalf("%s leaked sensitive token %q:\n%s", name, bad, out)
			}
		}
	}

	// 5. Assert internal pricing keys do NOT collide when two distinct ModelUsage keys share redacted forms!
	t.Run("InternalPricingKeysUncollidedBeforeExternalDTORedaction", func(t *testing.T) {
		snapColl := port.SessionSnapshot{
			SchemaVersion:  1,
			CapturedAtUnix: now.Unix(),
			HostID:         "pi",
			SessionID:      "sess-collision-check",
			CWD:            workDir,
			State: hud.CanonicalState{
				HostID:    "pi",
				Model:     hud.ModelInfo{ID: "custom/relay-model?token=sk-livekey999999"},
				Context:   hud.MetricRatio{Used: 128_000},
				Workspace: hud.WorkspaceInfo{CWD: workDir, SessionID: "sess-collision-check"},
				ModelUsage: map[string]hud.ModelTokenUsage{
					// Two distinct override keys that BOTH redact to "custom/relay-model?token=***":
					// Key 1: 1M input @ $10 = $10.00
					// Key 2: 1M input @ $100 = $100.00
					// Exact total MUST be $110.00 (no collision during internal pricing!).
					"custom/relay-model?token=sk-livekey999999": {
						Normal: hud.TokenPricingVector{UncachedInput: 1_000_000},
					},
					"custom/relay-model?token=sk-otherkey888888": {
						Normal: hud.TokenPricingVector{UncachedInput: 1_000_000},
					},
				},
			},
		}
		if err := sessionSnap.SaveIfChanged(snapColl, now); err != nil {
			t.Fatalf("save collision snapshot: %v", err)
		}
		repColl, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{
			HostID:    "pi",
			SessionID: "sess-collision-check",
			CWD:       workDir,
			Env:       map[string]string{"HOME": tmp, "PWD": workDir},
		})
		if err != nil {
			t.Fatalf("Inspect collision session failed: %v", err)
		}
		if repColl.State.Cost == nil || math.Abs(repColl.State.Cost.SessionUSD-110.0) > 1e-4 {
			t.Fatalf("expected uncollided internal pricing $110.00, got %+v", repColl.State.Cost)
		}
		// Verify sensitive model ContextWindow override hit (R12-02) alongside $110 uncollided pricing!
		if repColl.State.Context.Limit != 512_000 || repColl.State.Context.LimitSource != "override" {
			t.Fatalf("expected sensitive model ContextWindow override 512000, got %+v", repColl.State.Context)
		}
		// External JSON DTO MUST NOT contain either raw secret key, yet preserves both display entries!
		b, _ := json.Marshal(repColl)
		s := string(b)
		if strings.Contains(s, "sk-livekey999999") || strings.Contains(s, "sk-otherkey888888") {
			t.Fatalf("InspectReport ModelUsage leaked raw secret keys: %s", s)
		}
		if len(repColl.State.ModelUsage) != 2 {
			t.Fatalf("expected 2 disambiguated redacted ModelUsage display keys, got %d (%+v)", len(repColl.State.ModelUsage), repColl.State.ModelUsage)
		}
	})
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
