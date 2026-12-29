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

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestAgyLiveRealTranscriptOverridesHostCompactionPctAndFallbackShowsPctOnly(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	now := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	// Minimal layout with ONLY model + context (explicit physical mode verifying physical window semantics;
	// default autoCompact behavior without Agy DB is paired in TestContextAccuracyFourHosts).
	prof, _ := config.PresetProfile("zen")
	prof.Context.BudgetMode = "physical"
	prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}

	txPath := filepath.Join(tmp, "agy-live.jsonl")
	txLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-14T14:00:00Z","model":"gemini-4-neon-xhigh","input_tokens":5762,"cache_read_tokens":244521,"output_tokens":908}` + "\n"
	if err := os.WriteFile(txPath, []byte(txLine), 0o600); err != nil {
		t.Fatal(err)
	}

	fc := cache.NewFileCache(cacheDir)
	trCol := transcript.NewCollector(fc, transcript.WithNowFn(nowFn))
	snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
	ledger := cache.NewCostLedger(cacheDir)
	costState := cache.NewCostStateStore(cacheDir)
	catStore := pricing.NewCatalogStore(cacheDir)
	costResolver := app.NewCostResolver(catStore, costState, ledger)
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		[]port.Collector{trCol},
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetSessionSnapshotStore(snapStore)
	svc.SetCostResolver(costResolver)
	svc.SetNowFn(nowFn)

	// Scenario A: Agy stdin sends context_window_size=1048576 + used_percentage=45.0 (compaction threshold pct)
	// WITHOUT used_tokens/current_usage, while transcript has real 250283 prompt tokens (~23.9% of 1048576).
	agyWithTx, _ := json.Marshal(map[string]any{
		"conversation_id": "agy-real-1",
		"transcript_path": txPath,
		"model":           map[string]any{"display_name": "Gemini 4 Neon (XHigh)"},
		"context_window": map[string]any{
			"context_window_size": 1_048_576,
			"used_percentage":     45.0,
		},
	})
	outA, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyWithTx,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Scenario A failed: %v", err)
	}
	plainA := stripTestANSI(string(outA))
	if !strings.Contains(plainA, "24% 250.3k/1M") {
		t.Fatalf("Agy with transcript MUST show real 24%% 250.3k/1M, got:\n%s", plainA)
	}
	if strings.Contains(plainA, "45%") || strings.Contains(plainA, "471") || strings.Contains(plainA, "472") {
		t.Fatalf("Agy with transcript leaked bogus 45%%/472k: %s", plainA)
	}
	snap, ok := snapStore.LoadLatest("agy", "agy-real-1")
	if !ok {
		t.Fatal("missing saved Agy snapshot")
	}
	if snap.State.Context.Used != 250_283 || snap.State.Context.Limit != 1_048_576 || snap.State.Context.UsedUnknown ||
		math.Abs(snap.State.Context.UsedPct-23.9) > 1e-6 || snap.State.Context.LimitSource != "host" || snap.State.Context.PctSource != "derived" {
		t.Fatalf("saved Agy snapshot context mismatch: %+v", snap.State.Context)
	}

	// Inspect parity on persisted snapshot MUST preserve real 250283/1048576 and provenance.
	inspectSvc := app.NewInspectService(snapStore, []port.Collector{trCol}, ledger, nil)
	inspectSvc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
	inspectSvc.SetConfigStore(staticConfigStore{profile: prof})
	inspectSvc.SetCostResolver(costResolver)
	inspectSvc.SetNowFn(nowFn)
	rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "agy-real-1", CWD: tmp})
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if rep.State.Context.Used != 250_283 || rep.State.Context.Limit != 1_048_576 || math.Abs(rep.State.Context.UsedPct-23.9) > 1e-6 {
		t.Fatalf("Inspect context parity mismatch: %+v", rep.State.Context)
	}

	// Scenario B: Agy WITHOUT transcript (turn 0 / missing file) under default autoCompact -> MUST show host 45% ONLY (no 0/1M and no 471.9k/1M).
	profAutoB := config.CloneProfile(prof)
	profAutoB.Context.BudgetMode = "autoCompact"
	svcAutoB := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: profAutoB},
		[]port.Collector{trCol},
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svcAutoB.SetCostResolver(costResolver)
	svcAutoB.SetNowFn(nowFn)
	agyNoTx, _ := json.Marshal(map[string]any{
		"conversation_id": "agy-turn0",
		"model":           map[string]any{"display_name": "Gemini 4 Neon (XHigh)"},
		"context_window": map[string]any{
			"context_window_size": 1_048_576,
			"used_percentage":     45.0,
		},
	})
	outB, err := svcAutoB.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyNoTx,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Scenario B failed: %v", err)
	}
	plainB := stripTestANSI(string(outB))
	if !strings.Contains(plainB, "45%") {
		t.Fatalf("Agy without transcript should fall back to 45%%, got:\n%s", plainB)
	}
	if strings.Contains(plainB, "/1M") || strings.Contains(plainB, "471") || strings.Contains(plainB, "472") {
		t.Fatalf("Agy without transcript MUST NOT fabricate fraction (/1M or 472k), got:\n%s", plainB)
	}
}

func TestAgyCurrentUsageDerivesPctInsteadOfHostCompactionPct(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	now := time.Date(2026, 12, 16, 10, 10, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	prof, _ := config.PresetProfile("zen")
	prof.Context.BudgetMode = "physical"
	prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}

	fc := cache.NewFileCache(cacheDir)
	trCol := transcript.NewCollector(fc, transcript.WithNowFn(nowFn))
	snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
	ledger := cache.NewCostLedger(cacheDir)
	costState := cache.NewCostStateStore(cacheDir)
	catStore := pricing.NewCatalogStore(cacheDir)
	costResolver := app.NewCostResolver(catStore, costState, ledger)
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		[]port.Collector{trCol},
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetSessionSnapshotStore(snapStore)
	svc.SetCostResolver(costResolver)
	svc.SetNowFn(nowFn)

	// Case A: Real Agy stdin sends BOTH current_usage (289,400 prompt tokens) AND context_window_size (1,048,576)
	// AND used_percentage (61.0, aligned with Agy's internal auto-compaction ceiling).
	// HUD MUST derive 27.6% -> 28% (289.4k/1M) instead of contradicting itself with 61% (289.4k/1M).
	agyLive, _ := json.Marshal(map[string]any{
		"conversation_id": "agy-live-cu",
		"model":           map[string]any{"id": "Gemini 4 Neon (XHigh)", "display_name": "Gemini 4 Neon (XHigh)"},
		"context_window": map[string]any{
			"context_window_size":  1_048_576,
			"used_percentage":      61.0,
			"remaining_percentage": 39.0,
			"current_usage": map[string]any{
				"input_tokens":                5_400,
				"output_tokens":               800,
				"cache_creation_input_tokens": 0,
				"cache_read_input_tokens":     284_000,
			},
		},
	})
	outA, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyLive,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case A failed: %v", err)
	}
	plainA := stripTestANSI(string(outA))
	if !strings.Contains(plainA, "28% 289.4k/1M") {
		t.Fatalf("Agy with current_usage MUST show 28%% 289.4k/1M, got:\n%s", plainA)
	}
	if strings.Contains(plainA, "61%") {
		t.Fatalf("Agy with current_usage leaked compaction ceiling 61%%:\n%s", plainA)
	}
	snap, ok := snapStore.LoadLatest("agy", "agy-live-cu")
	if !ok {
		t.Fatal("missing saved Agy snapshot")
	}
	if snap.State.Context.Used != 289_400 || snap.State.Context.Limit != 1_048_576 || snap.State.Context.UsedUnknown ||
		math.Abs(snap.State.Context.UsedPct-27.6) > 1e-6 || snap.State.Context.LimitSource != "host" || snap.State.Context.PctSource != "derived" {
		t.Fatalf("saved Agy snapshot context mismatch: %+v", snap.State.Context)
	}

	inspectSvc := app.NewInspectService(snapStore, []port.Collector{trCol}, ledger, nil)
	inspectSvc.SetReadOnlyCacheStore(cache.NewReadOnlyCacheStore(fc))
	inspectSvc.SetConfigStore(staticConfigStore{profile: prof})
	inspectSvc.SetCostResolver(costResolver)
	inspectSvc.SetNowFn(nowFn)
	rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "agy-live-cu", CWD: tmp})
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if rep.State.Context.Used != 289_400 || rep.State.Context.Limit != 1_048_576 || math.Abs(rep.State.Context.UsedPct-27.6) > 1e-6 {
		t.Fatalf("Inspect context parity mismatch: %+v", rep.State.Context)
	}

	// Case B: context_window_size=0 with current_usage=289,400 + used_percentage=61.0 on known model
	// -> CostResolver resolves 1M limit and MUST recalculate 28.9% -> 29% (289.4k/1M), never keeping 61%.
	txPath := filepath.Join(tmp, "agy-zero-limit.jsonl")
	_ = os.WriteFile(txPath, []byte(`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-16T10:10:00Z","model":"gemini-4-neon","input_tokens":5400,"cache_read_tokens":284000,"output_tokens":800}`+"\n"), 0o600)
	agyZeroLimit, _ := json.Marshal(map[string]any{
		"conversation_id": "agy-zero-lim",
		"transcript_path": txPath,
		"model":           map[string]any{"id": "gemini-4-neon", "display_name": "Gemini 4 Neon"},
		"context_window": map[string]any{
			"context_window_size": 0,
			"used_percentage":     61.0,
			"current_usage": map[string]any{
				"input_tokens":            5_400,
				"cache_read_input_tokens": 284_000,
			},
		},
	})
	outB, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyZeroLimit,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case B failed: %v", err)
	}
	plainB := stripTestANSI(string(outB))
	if !strings.Contains(plainB, "29% 289.4k/1M") || strings.Contains(plainB, "61%") {
		t.Fatalf("Agy zero-limit with CostResolver MUST recalculate to 29%% 289.4k/1M, got:\n%s", plainB)
	}

	// Case C: Same zero-limit payload WITHOUT CostResolver (transcript + applyContextWindowFallback only).
	svcNoCost := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		[]port.Collector{trCol},
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	outC, err := svcNoCost.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyZeroLimit,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case C failed: %v", err)
	}
	plainC := stripTestANSI(string(outC))
	if !strings.Contains(plainC, "29% 289.4k/1M") || strings.Contains(plainC, "61%") {
		t.Fatalf("Agy zero-limit without CostResolver MUST recalculate to 29%% 289.4k/1M, got:\n%s", plainC)
	}

	// Case D: Unknown model + context_window_size=0 + current_usage + used_percentage=61.0
	// under default autoCompact -> no limit can be resolved, so fallback cleanly displays host 61% without fabricating a fraction.
	profAutoD := config.CloneProfile(prof)
	profAutoD.Context.BudgetMode = "autoCompact"
	svcAutoD := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: profAutoD},
		[]port.Collector{trCol},
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svcAutoD.SetCostResolver(costResolver)
	svcAutoD.SetNowFn(nowFn)
	agyUnknownModel, _ := json.Marshal(map[string]any{
		"conversation_id": "agy-unknown-model",
		"model":           map[string]any{"id": "custom-unlisted-model-x", "display_name": "Custom X"},
		"context_window": map[string]any{
			"context_window_size": 0,
			"used_percentage":     61.0,
			"current_usage": map[string]any{
				"input_tokens":            5_400,
				"cache_read_input_tokens": 284_000,
			},
		},
	})
	outD, err := svcAutoD.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyUnknownModel,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case D failed: %v", err)
	}
	plainD := stripTestANSI(string(outD))
	if !strings.Contains(plainD, "61%") || strings.Contains(plainD, "/") {
		t.Fatalf("Agy unknown model with zero limit should fall back to 61%% without fraction, got:\n%s", plainD)
	}
}

func TestAgyProvisional512kStartupWindowResolvesToRealModelWindowImmediately(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	now := time.Date(2026, 12, 16, 10, 32, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	prof, _ := config.PresetProfile("zen")
	prof.Context.BudgetMode = "physical"
	prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}

	catStore := pricing.NewCatalogStore(cacheDir)
	cat := domainpricing.BuiltinCatalog()
	cat.UpdatedAtUnix = now.Unix()
	cat.Source = "merged"
	cat.Models["gemini-4-neon"] = domainpricing.ModelPrice{
		InputPer1M:    3.0,
		OutputPer1M:   15.0,
		ContextWindow: 1_048_576,
	}
	if err := catStore.Save(cat); err != nil {
		t.Fatal(err)
	}

	snapStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, nowFn)
	ledger := cache.NewCostLedger(cacheDir)
	costState := cache.NewCostStateStore(cacheDir)
	costResolver := app.NewCostResolver(catStore, costState, ledger)
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		nil,
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetSessionSnapshotStore(snapStore)
	svc.SetCostResolver(costResolver)
	svc.SetNowFn(nowFn)

	// Case A: Agy cold-start / resume before remote model metadata arrives sends context_window_size=512000
	// with model.id="Gemini 4 Neon (XHigh)" and current_usage=252,034.
	// With local catalog present, HUD MUST immediately resolve 1,048,576 and render 24% (252k/1M), never 49% (252k/512k).
	agyColdStart, _ := json.Marshal(map[string]any{
		"conversation_id": "agy-cold-512k",
		"model":           map[string]any{"id": "Gemini 4 Neon (XHigh)", "display_name": "Gemini 4 Neon (XHigh)"},
		"context_window": map[string]any{
			"context_window_size": 512_000,
			"used_percentage":     50.0,
			"current_usage": map[string]any{
				"input_tokens":            2_034,
				"cache_read_input_tokens": 250_000,
			},
		},
	})
	outA, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyColdStart,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case A failed: %v", err)
	}
	plainA := stripTestANSI(string(outA))
	if !strings.Contains(plainA, "24% 252k/1M") || strings.Contains(plainA, "512k") || strings.Contains(plainA, "49%") {
		t.Fatalf("Agy cold-start 512k with catalog MUST show 24%% 252k/1M, got:\n%s", plainA)
	}
	snap, ok := snapStore.LoadLatest("agy", "agy-cold-512k")
	if !ok {
		t.Fatal("missing saved Agy cold-start snapshot")
	}
	if snap.State.Context.Limit != 1_048_576 || snap.State.Context.LimitSource != "catalog" ||
		math.Abs(snap.State.Context.UsedPct-24.0) > 1e-6 || snap.State.Context.PctSource != "derived" {
		t.Fatalf("saved cold-start snapshot mismatch: %+v", snap.State.Context)
	}

	// Case B: Offline without cached catalog -> builtin DefaultContextWindow (1M) still replaces provisional 512k.
	emptyCatDir := filepath.Join(tmp, "empty-cache")
	svcOffline := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		nil,
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svcOffline.SetCostResolver(app.NewCostResolver(pricing.NewCatalogStore(emptyCatDir), cache.NewCostStateStore(emptyCatDir), cache.NewCostLedger(emptyCatDir)))
	outB, err := svcOffline.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyColdStart,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case B failed: %v", err)
	}
	plainB := stripTestANSI(string(outB))
	if !strings.Contains(plainB, "25% 252k/1M") || strings.Contains(plainB, "512k") {
		t.Fatalf("Agy cold-start 512k offline MUST expand via builtin to 25%% 252k/1M, got:\n%s", plainB)
	}

	// Case C: Offline without catalog for Claude model whose builtin fallback is 200k (< 512k) -> MUST NOT shrink 512k to 200k!
	agyClaudeOffline, _ := json.Marshal(map[string]any{
		"conversation_id": "agy-claude-512k",
		"model":           map[string]any{"id": "Claude Sonnet 5.5 (thinking)", "display_name": "Claude Sonnet 5.5 (thinking)"},
		"context_window": map[string]any{
			"context_window_size": 512_000,
			"current_usage": map[string]any{
				"input_tokens":            2_034,
				"cache_read_input_tokens": 250_000,
			},
		},
	})
	outC, err := svcOffline.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyClaudeOffline,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case C failed: %v", err)
	}
	plainC := stripTestANSI(string(outC))
	if !strings.Contains(plainC, "49% 252k/512k") || strings.Contains(plainC, "200k") {
		t.Fatalf("Agy provisional 512k MUST NOT shrink to coarse 200k builtin, got:\n%s", plainC)
	}

	// Case D: Unknown custom BYOM model whose actual window is 512k -> keeps 49% (252k/512k) untouched.
	agyUnknown512k, _ := json.Marshal(map[string]any{
		"conversation_id": "agy-unknown-512k",
		"model":           map[string]any{"id": "custom-private-512k-model", "display_name": "Private 512k"},
		"context_window": map[string]any{
			"context_window_size": 512_000,
			"current_usage": map[string]any{
				"input_tokens":            2_034,
				"cache_read_input_tokens": 250_000,
			},
		},
	})
	outD, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyUnknown512k,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case D failed: %v", err)
	}
	plainD := stripTestANSI(string(outD))
	if !strings.Contains(plainD, "49% 252k/512k") {
		t.Fatalf("Agy unknown 512k model MUST preserve 49%% 252k/512k, got:\n%s", plainD)
	}

	// Case E: RenderService without CostResolver -> applyContextWindowFallback still expands provisional 512k to 1M.
	svcNoCost := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		nil,
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	outE, err := svcNoCost.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyColdStart,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render Case E failed: %v", err)
	}
	plainE := stripTestANSI(string(outE))
	if !strings.Contains(plainE, "25% 252k/1M") || strings.Contains(plainE, "512k") {
		t.Fatalf("Agy cold-start without CostResolver MUST expand provisional 512k to 25%% 252k/1M, got:\n%s", plainE)
	}
}

func TestContextWindowOverrideRecalculatesHostPercentage(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	now := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)

	prof, _ := config.PresetProfile("zen")
	prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
	oneM := int64(1_000_000)
	prof.Pricing.Overrides = map[string]config.PricingOverrideSpec{
		"claude-sonnet-4-6": {ContextWindow: &oneM},
	}

	ledger := cache.NewCostLedger(cacheDir)
	costState := cache.NewCostStateStore(cacheDir)
	catStore := pricing.NewCatalogStore(cacheDir)
	costResolver := app.NewCostResolver(catStore, costState, ledger)
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
		staticConfigStore{profile: prof},
		nil,
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetCostResolver(costResolver)
	svc.SetNowFn(func() time.Time { return now })

	// Host reports 100k / 200k = 50% (PctSource="host"); override changes window to 1M -> MUST recalculate to 10%!
	raw := []byte(`{
		"model": {"id": "claude-sonnet-4-6", "display_name": "Sonnet 4.6"},
		"context_window": {
			"context_window_size": 200000,
			"used_percentage": 50.0,
			"current_usage": {"input_tokens": 20000, "cache_read_input_tokens": 80000}
		}
	}`)
	out, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      raw,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	plain := stripTestANSI(string(out))
	if !strings.Contains(plain, "10% 100k/1M") {
		t.Fatalf("contextWindow override failed to recalculate host percentage: want 10%% 100k/1M, got:\n%s", plain)
	}
	if strings.Contains(plain, "50%") {
		t.Fatalf("stale host 50%% leaked despite 1M override:\n%s", plain)
	}
}

func TestTranscriptBuiltinLimitDoesNotBlockCatalogOrModelTag(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	now := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	prof, _ := config.PresetProfile("zen")
	prof.Context.BudgetMode = "physical"
	prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}

	catStore := pricing.NewCatalogStore(cacheDir)
	cat := domainpricing.BuiltinCatalog()
	cat.UpdatedAtUnix = now.Unix()
	cat.Source = "merged"
	gp := cat.Models["gpt-5.4"]
	gp.ContextWindow = 1_000_000
	cat.Models["gpt-5.4"] = gp
	if err := catStore.Save(cat); err != nil {
		t.Fatal(err)
	}

	txPath := filepath.Join(tmp, "agy-gpt.jsonl")
	_ = os.WriteFile(txPath, []byte(`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-14T14:00:00Z","model":"gpt-5.4","input_tokens":100000,"output_tokens":500}`+"\n"), 0o600)

	fc := cache.NewFileCache(cacheDir)
	trCol := transcript.NewCollector(fc, transcript.WithNowFn(nowFn))
	ledger := cache.NewCostLedger(cacheDir)
	costState := cache.NewCostStateStore(cacheDir)
	costResolver := app.NewCostResolver(catStore, costState, ledger)
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		[]port.Collector{trCol},
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetCostResolver(costResolver)
	svc.SetNowFn(nowFn)

	// Stdin omits context limit -> transcript fills builtin 400k (LimitSource="builtin"),
	// CostResolver MUST let catalog (1M) win over builtin -> 10% (100k/1M) instead of 25% (100k/400k)!
	raw, _ := json.Marshal(map[string]any{
		"conversation_id": "cat-win-1",
		"transcript_path": txPath,
		"model":           map[string]any{"id": "gpt-5.4", "display_name": "GPT-5.4"},
	})
	out, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      raw,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	plain := stripTestANSI(string(out))
	if !strings.Contains(plain, "10% 100k/1M") {
		t.Fatalf("transcript builtin fallback blocked catalog 1M limit! got:\n%s", plain)
	}
}

func TestMinimalLayoutBackfillsContextForCodexAndClaudeAndPiUnknownRendersQuestionMark(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	codexHome := filepath.Join(tmp, "codex-home")
	sessDir := filepath.Join(codexHome, "sessions", "2026", "12", "14")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(sessDir, "rollout-2026-12-14-thr-min.jsonl")
	rolloutData := "" +
		`{"ordinal":1,"type":"session_meta","timestamp":"2026-12-14T10:00:00Z","payload":{"id":"thr-min"}}` + "\n" +
		`{"ordinal":2,"type":"turn_context","timestamp":"2026-12-14T10:00:01Z","payload":{"turn_id":"t1","model":"gpt-5.4"}}` + "\n" +
		`{"ordinal":3,"type":"event_msg","timestamp":"2026-12-14T10:00:02Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":64600,"output_tokens":500},"last_token_usage":{"input_tokens":64600,"output_tokens":500},"model_context_window":258400}}}` + "\n"
	if err := os.WriteFile(rollout, []byte(rolloutData), 0o600); err != nil {
		t.Fatal(err)
	}

	claudeTx := filepath.Join(tmp, "claude-min.jsonl")
	if err := os.WriteFile(claudeTx, []byte(`{"type":"assistant","timestamp":"2026-12-14T10:00:00Z","message":{"id":"m1","role":"assistant","model":"claude-sonnet-4-6","usage":{"input_tokens":80000,"output_tokens":200}}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	prof, _ := config.PresetProfile("zen")
	prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}

	fc := cache.NewFileCache(cacheDir)
	trCol := transcript.NewCollector(fc, transcript.WithEnv(map[string]string{"CODEX_HOME": codexHome}))
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{
			"codex":  codex.NewNormalizer(),
			"claude": claude.NewNormalizer(),
			"pi":     pi.NewNormalizer(),
		},
		staticConfigStore{profile: prof},
		[]port.Collector{trCol},
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)

	// 1. Codex minimal layout missing usage.context -> backfills 64.6k / 258.4k = 25% from rollout.
	codexRaw := []byte(`{"thread":{"id":"thr-min","model":{"id":"gpt-5.4","display_name":"GPT-5.4"}}}`)
	outCodex, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "codex",
		RawStdin:      codexRaw,
		Env:           map[string]string{"CODEX_HOME": codexHome},
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Codex minimal render failed: %v", err)
	}
	if plain := stripTestANSI(string(outCodex)); !strings.Contains(plain, "25% 64.6k/258.4k") {
		t.Fatalf("Codex minimal layout failed to backfill rollout context (want 25%% 64.6k/258.4k), got:\n%s", plain)
	}

	// 2. Claude minimal layout with context_window_size=200000 and null current_usage/used_percentage -> backfills 80k/200k = 40%.
	claudeRaw, _ := json.Marshal(map[string]any{
		"session_id":      "c-min",
		"transcript_path": claudeTx,
		"model":           map[string]any{"id": "claude-sonnet-4-6", "display_name": "Sonnet 4.6"},
		"context_window":  map[string]any{"context_window_size": 200_000, "current_usage": nil, "used_percentage": nil},
	})
	outClaude, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      claudeRaw,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Claude minimal render failed: %v", err)
	}
	if plain := stripTestANSI(string(outClaude)); !strings.Contains(plain, "40% 80k/200k") {
		t.Fatalf("Claude minimal layout failed to backfill transcript context (want 40%% 80k/200k), got:\n%s", plain)
	}

	// 3. Pi post-compaction null context -> under autoCompact renders ? ?/183.6k (physical: ? ?/200k), NEVER 0% 0/200k.
	piRaw := []byte(`{"model":{"id":"gpt-5","display_name":"GPT-5"},"context":{"used_tokens":null,"max_tokens":200000,"used_percentage":null}}`)
	outPi, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "pi",
		RawStdin:      piRaw,
		WidthOverride: 140,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Pi post-compaction render failed: %v", err)
	}
	plainPi := stripTestANSI(string(outPi))
	if !strings.Contains(plainPi, "? ?/183.6k") {
		t.Fatalf("Pi post-compaction null context under autoCompact MUST render ? ?/183.6k, got:\n%s", plainPi)
	}
	if strings.Contains(plainPi, "0% 0/200k") || strings.Contains(plainPi, "0%") {
		t.Fatalf("Pi post-compaction null context wrongly rendered 0%%:\n%s", plainPi)
	}

	// Keep hud import used for sanity check on LimitSource serialization round-trip.
	var ratio hud.MetricRatio
	b, _ := json.Marshal(hud.MetricRatio{Limit: 400_000, LimitSource: "builtin", PctSource: "derived", UsedUnknown: true})
	_ = json.Unmarshal(b, &ratio)
	if ratio.LimitSource != "builtin" || ratio.PctSource != "derived" || !ratio.UsedUnknown {
		t.Fatalf("MetricRatio JSON round-trip lost provenance: %+v", ratio)
	}
}

type countingTranscriptCollector struct {
	inner port.Collector
	calls int
}

func (c *countingTranscriptCollector) Name() string         { return "transcript" }
func (c *countingTranscriptCollector) RequiredBy() []string { return c.inner.RequiredBy() }
func (c *countingTranscriptCollector) Collect(ctx context.Context, st *hud.CanonicalState) error {
	c.calls++
	return c.inner.Collect(ctx, st)
}

func TestContextAccuracyFourHosts(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 30, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }
	tr, _ := i18n.NewEmbedTranslator("")

	// 1. Claude native 1M 400K autoCompact vs physical + minimal zero-transcript gate (including official host cost + cost.enabled=true auto).
	t.Run("claude_400k_autoCompact_vs_physical_and_minimal_zero_transcript", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		fc := cache.NewFileCache(cacheDir)
		txPath := filepath.Join(tmp, "claude-s5.jsonl")
		_ = os.WriteFile(txPath, []byte(`{"type":"assistant","timestamp":"2026-12-29T14:30:00Z","message":{"id":"m1","role":"assistant","model":"claude-sonnet-5","usage":{"input_tokens":320000,"output_tokens":100}}}`+"\n"), 0o600)

		rawClaude, _ := json.Marshal(map[string]any{
			"session_id":      "c-400k",
			"transcript_path": txPath,
			"version":         "2.1.354",
			"model":           map[string]any{"id": "claude-sonnet-5", "display_name": "Sonnet 5", "effort": "high"},
			"cost":            map[string]any{"total_cost_usd": 0.42},
			"context_window": map[string]any{
				"context_window_size": 1_000_000,
				"used_percentage":     80.0,
				"current_usage":       map[string]any{"input_tokens": 320_000},
			},
		})

		// autoCompact (default) + minimal + cost.enabled=true (source=auto) + official host cost -> 80% 320k/400k AND 0 transcript calls!
		costOn := true
		profAuto, _ := config.PresetProfile("minimal")
		profAuto.Cost.Enabled = &costOn
		profAuto.Cost.Source = "auto"
		ct := &countingTranscriptCollector{inner: transcript.NewCollector(fc, transcript.WithNowFn(nowFn))}
		catStore := &stubCatalogStore{ok: true, cat: domainpricing.BuiltinCatalog()}
		res := app.NewCostResolver(catStore, cache.NewCostStateStore(cacheDir), cache.NewCostLedger(cacheDir))
		svcAuto := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: profAuto},
			[]port.Collector{ct},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svcAuto.SetCostResolver(res)
		svcAuto.SetNowFn(nowFn)
		outAuto, err := svcAuto.Render(context.Background(), port.RenderRequest{
			HostID: "claude", RawStdin: rawClaude, WidthOverride: 140, CWD: tmp,
		})
		if err != nil {
			t.Fatal(err)
		}
		if ct.calls != 0 {
			t.Fatalf("Claude minimal + official host cost (cost.enabled=true, source=auto) MUST make 0 transcript calls, got %d", ct.calls)
		}
		if plain := stripTestANSI(string(outAuto)); !strings.Contains(plain, "80% 320k/400k") {
			t.Fatalf("Claude 1M native autoCompact want 80%% 320k/400k, got:\n%s", plain)
		}

		// Positive check: cost.source="catalog" triggers transcript!
		profCat := config.CloneProfile(profAuto)
		profCat.Cost.Source = "catalog"
		ctCat := &countingTranscriptCollector{inner: transcript.NewCollector(fc, transcript.WithNowFn(nowFn))}
		svcCat := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: profCat},
			[]port.Collector{ctCat},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svcCat.SetCostResolver(res)
		svcCat.SetNowFn(nowFn)
		if _, err := svcCat.Render(context.Background(), port.RenderRequest{
			HostID: "claude", RawStdin: rawClaude, WidthOverride: 140, CWD: tmp,
		}); err != nil {
			t.Fatal(err)
		}
		if ctCat.calls != 1 {
			t.Fatalf("Claude cost.source=catalog MUST trigger transcript (1 call), got %d", ctCat.calls)
		}

		// Positive check 2: missing context triggers transcript on minimal!
		rawMissingCtx, _ := json.Marshal(map[string]any{
			"session_id":      "c-miss-ctx",
			"transcript_path": txPath,
			"model":           map[string]any{"id": "claude-sonnet-5", "effort": "high"},
			"context_window":  map[string]any{"context_window_size": 200_000, "current_usage": nil, "used_percentage": nil},
		})
		ctMissCtx := &countingTranscriptCollector{inner: transcript.NewCollector(fc, transcript.WithNowFn(nowFn))}
		svcMissCtx := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: profAuto},
			[]port.Collector{ctMissCtx},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		if _, err := svcMissCtx.Render(context.Background(), port.RenderRequest{HostID: "claude", RawStdin: rawMissingCtx, WidthOverride: 140, CWD: tmp}); err != nil {
			t.Fatal(err)
		}
		if ctMissCtx.calls != 1 {
			t.Fatalf("Claude missing context MUST trigger transcript (1 call), got %d", ctMissCtx.calls)
		}

		// Positive check 3: wide layout missing stdin effort triggers transcript on minimal!
		rawNoEffort, _ := json.Marshal(map[string]any{
			"session_id":      "c-no-eff",
			"transcript_path": txPath,
			"model":           map[string]any{"id": "claude-sonnet-5"},
			"cost":            map[string]any{"total_cost_usd": 0.42},
			"context_window":  map[string]any{"context_window_size": 200_000, "current_usage": map[string]any{"input_tokens": 50_000}},
		})
		ctNoEff := &countingTranscriptCollector{inner: transcript.NewCollector(fc, transcript.WithNowFn(nowFn))}
		svcNoEff := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: profAuto},
			[]port.Collector{ctNoEff},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		if _, err := svcNoEff.Render(context.Background(), port.RenderRequest{HostID: "claude", RawStdin: rawNoEffort, WidthOverride: 140, CWD: tmp}); err != nil {
			t.Fatal(err)
		}
		if ctNoEff.calls != 1 {
			t.Fatalf("Claude wide missing effort MUST trigger transcript (1 call), got %d", ctNoEff.calls)
		}

		// physical mode -> 32% 320k/1M!
		profPhys, _ := config.PresetProfile("zen")
		profPhys.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
		profPhys.Context.BudgetMode = "physical"
		svcPhys := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: profPhys},
			nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		svcPhys.SetNowFn(nowFn)
		outPhys, err := svcPhys.Render(context.Background(), port.RenderRequest{
			HostID: "claude", RawStdin: rawClaude, WidthOverride: 140, CWD: tmp,
		})
		if err != nil {
			t.Fatal(err)
		}
		if plain := stripTestANSI(string(outPhys)); !strings.Contains(plain, "32% 320k/1M") {
			t.Fatalf("Claude physical mode want 32%% 320k/1M, got:\n%s", plain)
		}
	})

	// 2. Pi autoCompact (default reserve 16384 -> 183.6k), physical (200k), post-compaction null (? ?/183.6k, zero fake 0%), and explicit override!
	t.Run("pi_autoCompact_physical_null_and_override", func(t *testing.T) {
		tmp := t.TempDir()
		rawPi := []byte(`{"model":{"provider":"anthropic","id":"claude-sonnet-4-5","display_name":"Sonnet 4.5"},"context":{"used_tokens":100000,"max_tokens":200000,"used_percentage":50}}`)
		profAuto, _ := config.PresetProfile("zen")
		profAuto.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
		svcAuto := app.NewRenderService(
			map[string]port.HostNormalizer{"pi": pi.NewNormalizer()},
			staticConfigStore{profile: profAuto},
			nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		outAuto, _ := svcAuto.Render(context.Background(), port.RenderRequest{HostID: "pi", RawStdin: rawPi, WidthOverride: 140, CWD: tmp})
		if plain := stripTestANSI(string(outAuto)); !strings.Contains(plain, "55% 100k/183.6k") {
			t.Fatalf("Pi autoCompact want 55%% 100k/183.6k, got:\n%s", plain)
		}

		// Pi post-compaction {used_tokens: null, max_tokens: 200000, used_percentage: null} -> ? ?/183.6k (NEVER 0%!)
		rawNull := []byte(`{"model":{"provider":"anthropic","id":"claude-sonnet-4-5","display_name":"Sonnet 4.5"},"context":{"used_tokens":null,"max_tokens":200000,"used_percentage":null}}`)
		outNull, _ := svcAuto.Render(context.Background(), port.RenderRequest{HostID: "pi", RawStdin: rawNull, WidthOverride: 140, CWD: tmp})
		plainNull := stripTestANSI(string(outNull))
		if !strings.Contains(plainNull, "? ?/183.6k") || strings.Contains(plainNull, "0%") {
			t.Fatalf("Pi post-compaction null want ? ?/183.6k with zero 0%%, got:\n%s", plainNull)
		}

		// Pi physical -> 50% 100k/200k
		profPhys := config.CloneProfile(profAuto)
		profPhys.Context.BudgetMode = "physical"
		svcPhys := app.NewRenderService(
			map[string]port.HostNormalizer{"pi": pi.NewNormalizer()},
			staticConfigStore{profile: profPhys},
			nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		outPhys, _ := svcPhys.Render(context.Background(), port.RenderRequest{HostID: "pi", RawStdin: rawPi, WidthOverride: 140, CWD: tmp})
		if plain := stripTestANSI(string(outPhys)); !strings.Contains(plain, "50% 100k/200k") {
			t.Fatalf("Pi physical want 50%% 100k/200k, got:\n%s", plain)
		}
	})

	// 3. Codex used_tokens=0 post-compaction triggers rollout ~42k estimate and preserves ~ in BOTH autoCompact & physical!
	t.Run("codex_post_compaction_zero_stdin_triggers_rollout_estimate_in_both_modes", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		codexHome := filepath.Join(tmp, "codex-home")
		sessDir := filepath.Join(codexHome, "sessions", "2026", "12", "29")
		_ = os.MkdirAll(sessDir, 0o700)
		rollout := filepath.Join(sessDir, "rollout-2026-12-29-thr-cmp.jsonl")
		lines := "" +
			`{"ordinal":1,"type":"session_meta","timestamp":"2026-12-29T10:00:00Z","payload":{"id":"thr-cmp"}}` + "\n" +
			`{"ordinal":2,"type":"turn_context","timestamp":"2026-12-29T10:00:01Z","payload":{"turn_id":"t1","model":"gpt-5.4"}}` + "\n" +
			`{"ordinal":3,"type":"event_msg","timestamp":"2026-12-29T10:00:02Z","payload":{"type":"context_compacted"}}` + "\n" +
			`{"ordinal":4,"type":"event_msg","timestamp":"2026-12-29T10:00:03Z","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":42000},"model_context_window":258400}}}` + "\n"
		_ = os.WriteFile(rollout, []byte(lines), 0o600)
		// Write config.toml with model_context_window = 400000
		_ = os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte("model_context_window = 400000\n"), 0o600)

		rawCodex := []byte(`{
			"thread": {
				"id": "thr-cmp",
				"model": {"id": "gpt-5.4", "display_name": "GPT-5.4"},
				"usage": {"context": {"used_tokens": 0, "used_percentage": 0, "context_window_size": 258400}}
			}
		}`)
		env := map[string]string{"CODEX_HOME": codexHome}
		fc := cache.NewFileCache(cacheDir)
		trCol := transcript.NewCollector(fc, transcript.WithEnv(env))

		// autoCompact: 400k * 0.9 = 360k -> ~12% ~42k/360k
		profAuto, _ := config.PresetProfile("zen")
		profAuto.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
		svcAuto := app.NewRenderService(
			map[string]port.HostNormalizer{"codex": codex.NewNormalizerWithClock(nowFn)},
			staticConfigStore{profile: profAuto},
			[]port.Collector{trCol},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		outAuto, _ := svcAuto.Render(context.Background(), port.RenderRequest{
			HostID: "codex", RawStdin: rawCodex, Env: env, WidthOverride: 140, CWD: tmp, Format: "ansi",
		})
		if plain := stripTestANSI(string(outAuto)); !strings.Contains(plain, "~12% ~42k/360k") {
			t.Fatalf("Codex post-compaction autoCompact want ~12%% ~42k/360k, got:\n%s", plain)
		}

		// physical: 400k (from config.toml) STILL keeps ~ prefix -> ~11% ~42k/400k!
		profPhys := config.CloneProfile(profAuto)
		profPhys.Context.BudgetMode = "physical"
		svcPhys := app.NewRenderService(
			map[string]port.HostNormalizer{"codex": codex.NewNormalizerWithClock(nowFn)},
			staticConfigStore{profile: profPhys},
			[]port.Collector{trCol},
			nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)
		outPhys, _ := svcPhys.Render(context.Background(), port.RenderRequest{
			HostID: "codex", RawStdin: rawCodex, Env: env, WidthOverride: 140, CWD: tmp, Format: "ansi",
		})
		if plain := stripTestANSI(string(outPhys)); !strings.Contains(plain, "~11% ~42k/400k") {
			t.Fatalf("Codex post-compaction physical want ~11%% ~42k/400k, got:\n%s", plain)
		}
	})

	// 4. Explicit pricing.overrides.*.contextWindow works across Agy (even with agyLocalDb=false & cost.enabled=false), Pi, and Codex!
	t.Run("explicit_pricing_contextWindow_override_across_agy_pi_codex", func(t *testing.T) {
		tmp := t.TempDir()
		win256 := int64(256_000)
		off := false
		prof, _ := config.PresetProfile("zen")
		prof.Layout.Rows = []config.RowSpec{{Left: []string{"model", "context"}}}
		prof.Behavior.AgyLocalDb = &off
		prof.Pricing.Overrides = map[string]config.PricingOverrideSpec{
			"gemini-4-neon":     {ContextWindow: &win256},
			"claude-sonnet-4-5": {ContextWindow: &win256},
			"gpt-5.4":           {ContextWindow: &win256},
		}
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{
				"agy":   agy.NewNormalizer(),
				"pi":    pi.NewNormalizer(),
				"codex": codex.NewNormalizerWithClock(nowFn),
			},
			staticConfigStore{profile: prof},
			nil, nil, nil, layout.NewBuilder(tr), ansi.NewEmitter(), tr,
		)

		outAgy, _ := svc.Render(context.Background(), port.RenderRequest{
			HostID:        "agy",
			RawStdin:      []byte(`{"model":{"id":"gemini-4-neon"},"context_window":{"context_window_size":1048576,"used_percentage":61,"current_usage":{"input_tokens":128000}}}`),
			WidthOverride: 140, CWD: tmp,
		})
		if plain := stripTestANSI(string(outAgy)); !strings.Contains(plain, "50% 128k/256k") {
			t.Fatalf("Agy override want 50%% 128k/256k, got:\n%s", plain)
		}

		outPi, _ := svc.Render(context.Background(), port.RenderRequest{
			HostID:        "pi",
			RawStdin:      []byte(`{"model":{"provider":"anthropic","id":"claude-sonnet-4-5"},"context":{"used_tokens":128000,"max_tokens":200000,"used_percentage":64}}`),
			WidthOverride: 140, CWD: tmp,
		})
		if plain := stripTestANSI(string(outPi)); !strings.Contains(plain, "50% 128k/256k") {
			t.Fatalf("Pi override want 50%% 128k/256k, got:\n%s", plain)
		}

		outCodex, _ := svc.Render(context.Background(), port.RenderRequest{
			HostID:        "codex",
			RawStdin:      []byte(`{"thread":{"id":"ov-c","model":{"id":"gpt-5.4"},"usage":{"context":{"used_tokens":128000,"context_window_size":258400}}}}`),
			WidthOverride: 140, CWD: tmp, Format: "ansi",
		})
		if plain := stripTestANSI(string(outCodex)); !strings.Contains(plain, "50% 128k/256k") {
			t.Fatalf("Codex override want 50%% 128k/256k, got:\n%s", plain)
		}
	})
}
