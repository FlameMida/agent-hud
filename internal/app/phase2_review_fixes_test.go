package app_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestPhase2ReviewFixes_CatalogSourceAndLedgerNamespaceAndNoContextWindowRepriceAndSWRAndInspectGatewayAndSameLenBYOM(t *testing.T) {
	t.Run("H1_CatalogSourceOverridesHostCostAndTriggersTranscriptOnNarrowClaude", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		workDir := filepath.Join(tmp, "work")
		_ = os.MkdirAll(cfgDir, 0o700)
		_ = os.MkdirAll(workDir, 0o755)

		// Valid JSONC config using "cost": {"source": "catalog"} (with NO price overrides/multipliers).
		cfg := `{
  "preset": "minimal",
  "layout": {"narrowRows": [{"left": ["model", "cost"]}]},
  "cost": {"enabled": true, "source": "catalog"}
}`
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}

		// Claude transcript with 100k input tokens of claude-sonnet-4 ($3/M builtin -> $0.30).
		txPath := filepath.Join(workDir, "s-catalog.jsonl")
		txLine := `{"type":"assistant","timestamp":"2026-12-14T10:00:00.000Z","requestId":"r1","message":{"id":"m1","model":"claude-sonnet-4-20250514","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":100000,"output_tokens":0}}}` + "\n"
		if err := os.WriteFile(txPath, []byte(txLine), 0o600); err != nil {
			t.Fatal(err)
		}

		cfgStore := jsonc.NewStore(cfgDir)
		fileCache := cache.NewFileCache(cacheDir)
		ledger := cache.NewCostLedger(cacheDir)
		costState := cache.NewCostStateStore(cacheDir)
		catStore := pricing.NewCatalogStore(cacheDir)
		costResolver := app.NewCostResolver(catStore, costState, ledger)
		tr, _ := i18n.NewEmbedTranslator("")

		txCol := transcript.NewCollector(fileCache)
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			cfgStore,
			[]port.Collector{txCol},
			ledger,
			nil,
			layout.NewBuilder(tr),
			ansi.NewEmitter(),
			tr,
		)
		svc.SetCostResolver(costResolver)

		// Narrow width (80 cols), host reports $9.99, but cost.source=="catalog" MUST scan transcript and price ~$0.30!
		stdin := `{"session_id":"s-cat-1","transcript_path":` + jsonString(txPath) + `,"model":{"id":"claude-sonnet-4-20250514","display_name":"Sonnet 4"},"cost":{"total_cost_usd":9.99},"workspace":{"current_dir":` + jsonString(workDir) + `}}`
		out, err := svc.Render(context.Background(), port.RenderRequest{
			HostID:        "claude",
			RawStdin:      []byte(stdin),
			WidthOverride: 80,
			CWD:           workDir,
		})
		if err != nil {
			t.Fatal(err)
		}
		plain := stripAnsiRe.ReplaceAllString(string(out), "")
		if !strings.Contains(plain, "$0.30") || strings.Contains(plain, "$9.99") {
			t.Fatalf("cost.source=\"catalog\" failed to override host $9.99 with catalog ~$0.30: got %q", plain)
		}
	})

	t.Run("H6_VerifyAgyCompleteNonBYOMDetectsSameLengthInPlaceBYOMOverwrite", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		fileCache := cache.NewFileCache(cacheDir)
		txCol := transcript.NewCollector(fileCache)

		txPath := filepath.Join(tmp, "agy-same-len.jsonl")
		// Two lines of IDENTICAL byte length: one non-BYOM, one BYOM!
		nonBYOM := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","model":"MODEL_GOOD_0001","input_tokens":100,"output_tokens":50}` + "\n"
		yesBYOM := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","model":"MODEL_GOOD_BYOM","input_tokens":100,"output_tokens":50}` + "\n"
		if len(nonBYOM) != len(yesBYOM) {
			t.Fatalf("test setup error: lengths differ (%d vs %d)", len(nonBYOM), len(yesBYOM))
		}
		if err := os.WriteFile(txPath, []byte(nonBYOM), 0o600); err != nil {
			t.Fatal(err)
		}

		st := hud.CanonicalState{
			HostID:    "agy",
			Workspace: hud.WorkspaceInfo{SessionID: "agy-same", TranscriptPath: txPath},
		}
		// Seed v3 cursor with SawBYOM=false at offset == len(nonBYOM).
		if err := txCol.Collect(context.Background(), &st); err != nil {
			t.Fatal(err)
		}
		ok1, saw1 := txCol.VerifyAgyCompleteNonBYOM(context.Background(), &st)
		if !ok1 || saw1 {
			t.Fatalf("initial non-BYOM verify = (%v, %v), want (true, false)", ok1, saw1)
		}

		// Overwrite in-place with EXACT same length containing MODEL_GOOD_BYOM!
		if err := os.WriteFile(txPath, []byte(yesBYOM), 0o600); err != nil {
			t.Fatal(err)
		}
		ok2, saw2 := txCol.VerifyAgyCompleteNonBYOM(context.Background(), &st)
		if ok2 || !saw2 {
			t.Fatalf("same-length in-place BYOM overwrite bypassed VerifyAgyCompleteNonBYOM! got (%v, %v), want (false, true)", ok2, saw2)
		}
	})

	t.Run("H7_SWRRemembersCodexResolvedFilePathAndDeferredBgWritesRealCache", func(t *testing.T) {
		tmp := t.TempDir()
		codexHome := filepath.Join(tmp, "codex-home")
		sessDir := filepath.Join(codexHome, "sessions", "2026", "12", "14")
		_ = os.MkdirAll(sessDir, 0o755)

		tid := "thr-swr-codex-pen"
		rolloutPath := filepath.Join(sessDir, "rollout-2026-12-14-"+tid+".jsonl")
		line1 := `{"type":"event_msg","timestamp":"2026-12-14T10:00:00.000Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"output_tokens":100,"total_tokens":1100}}}}` + "\n"
		if err := os.WriteFile(rolloutPath, []byte(line1), 0o600); err != nil {
			t.Fatal(err)
		}

		cacheDir := filepath.Join(tmp, "cache")
		cfgDir := filepath.Join(tmp, "cfg")
		fileCache := cache.NewFileCache(cacheDir)
		cfgStore := jsonc.NewStore(cfgDir)
		tr, _ := i18n.NewEmbedTranslator("")

		now := time.Date(2026, 12, 14, 10, 0, 1, 0, time.UTC)
		nowFn := func() time.Time { return now }

		txCol := transcript.NewCollector(fileCache, transcript.WithEnv(map[string]string{"CODEX_HOME": codexHome}), transcript.WithNowFn(nowFn))
		swr := app.NewSWRCoordinator([]port.Collector{txCol}, nowFn)
		defer func() { _ = swr.Close(context.Background()) }()

		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
			cfgStore,
			[]port.Collector{txCol},
			nil,
			nil,
			layout.NewBuilder(tr),
			ansi.NewEmitter(),
			tr,
		)
		svc.SetNamedEmitter("uitree", uitree.NewEmitter())
		svc.SetSWRCoordinator(swr)
		svc.SetNowFn(nowFn)
		svc.SetStagingFactory(func() port.StagingCacheStore {
			return cache.NewStagingCacheStore(fileCache)
		})

		// Notice Codex stdin has NO workspace.transcript_path (real Codex MCP payload!).
		codexStdin := `{"app":{"cli_version":"0.174.0"},"thread":{"id":"` + tid + `","model":{"id":"gpt-5.4","display_name":"GPT-5.4","provider":"openai"},"workspace":{"cwd":` + jsonString(tmp) + `}}}`
		req := port.RenderRequest{
			HostID:   "codex",
			RawStdin: []byte(codexStdin),
			Env:      map[string]string{"HOME": tmp, "PWD": tmp, "CODEX_HOME": codexHome},
			CWD:      tmp,
			Format:   "uitree",
		}

		// Render 1 (cold): resolves rolloutPath via CODEX_HOME and caches it inside SWRCoordinator.
		ctx1, cancel1 := context.WithTimeout(context.Background(), 500*time.Millisecond)
		prep1, err := svc.PrepareRender(ctx1, req)
		cancel1()
		if err != nil {
			t.Fatal(err)
		}
		if prep1.Commit != nil {
			prep1.Commit()
		}

		// Append line2 ONLY 100ms later (well inside 1s fresh TTL!): SWR MUST recognize fileChanged via resolvedFilePath and penetrate!
		now = now.Add(100 * time.Millisecond)
		line2 := `{"type":"event_msg","timestamp":"2026-12-14T10:00:05.000Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":50000,"output_tokens":5000,"total_tokens":55000}}}}` + "\n"
		f, _ := os.OpenFile(rolloutPath, os.O_APPEND|os.O_WRONLY, 0o600)
		_, _ = f.WriteString(line2)
		_ = f.Close()

		ctx2, cancel2 := context.WithTimeout(context.Background(), 500*time.Millisecond)
		prep2, err := svc.PrepareRender(ctx2, req)
		cancel2()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(prep2.Output), "55") {
			t.Fatalf("Codex SWR failed to penetrate via resolvedFilePath within 1s TTL: got %s", string(prep2.Output))
		}
	})

	t.Run("H8_CostResolverNamespacesLedgerKeyByHostPreventingCrossHostCollisionAndV1DoubleCount", func(t *testing.T) {
		tmp := t.TempDir()
		cacheDir := filepath.Join(tmp, "cache")
		// Seed v1 daily-cost.json with existing "claude:shared-sid": $1.00.
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			t.Fatal(err)
		}
		v1 := `{"lastWriteUnix":1797200000,"days":{"2026-12-14":{"claude:shared-sid":1.00}}}`
		if err := os.WriteFile(filepath.Join(cacheDir, "daily-cost.json"), []byte(v1), 0o600); err != nil {
			t.Fatal(err)
		}

		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		ledger := cache.NewCostLedger(cacheDir)
		costState := cache.NewCostStateStore(cacheDir)
		catStore := pricing.NewCatalogStore(cacheDir)
		resolver := app.NewCostResolver(catStore, costState, ledger)

		cfgDirH8 := filepath.Join(tmp, "cfg")
		_ = os.MkdirAll(cfgDirH8, 0o700)
		_ = os.WriteFile(filepath.Join(cfgDirH8, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600)
		prof, _, _ := jsonc.NewStore(cfgDirH8).LoadEffective(tmp, "")

		// Claude reports $1.50 on "shared-sid" -> MUST update "claude:shared-sid" (+0.50 -> total $1.50, NOT $2.50!).
		stClaude := hud.CanonicalState{
			HostID:    "claude",
			Workspace: hud.WorkspaceInfo{SessionID: "shared-sid"},
			Cost:      &hud.CostInfo{SessionUSD: 1.50, HasSession: true},
		}
		c1 := resolver.EvaluateReadOnly(&stClaude, prof, now)
		if _, _, err := resolver.CommitCandidate(c1, now); err != nil {
			t.Fatal(err)
		}

		// Codex reports $2.00 on SAME bare ID "shared-sid" -> MUST isolate under "codex:shared-sid" (total $3.50, count 2!).
		stCodex := hud.CanonicalState{
			HostID:    "codex",
			Workspace: hud.WorkspaceInfo{SessionID: "shared-sid"},
			Cost:      &hud.CostInfo{SessionUSD: 2.00, HasSession: true},
		}
		c2 := resolver.EvaluateReadOnly(&stCodex, prof, now)
		if _, _, err := resolver.CommitCandidate(c2, now); err != nil {
			t.Fatal(err)
		}

		todayUSD, _, count := ledger.Summarize(now)
		if math.Abs(todayUSD-3.50) > 1e-6 || count != 2 {
			t.Fatalf("expected claude:shared-sid($1.50) + codex:shared-sid($2.00) = $3.50 (2 sessions), got $%.4f (%d sessions)", todayUSD, count)
		}
	})

	t.Run("M1_ContextWindowOrPresetEditDoesNotTriggerHistoricalRepricing", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		_ = os.MkdirAll(cfgDir, 0o700)

		cfg1 := `{"preset":"full","locale":"en","cost":{"enabled":true}}`
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfg1), 0o600); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		cfgStore := jsonc.NewStore(cfgDir)
		ledger := cache.NewCostLedger(cacheDir)
		costState := cache.NewCostStateStore(cacheDir)
		catStore := pricing.NewCatalogStore(cacheDir)
		resolver := app.NewCostResolver(catStore, costState, ledger)

		// Turn 1: lock 1M input tokens at catalog price $2.00/M -> $2.00.
		_ = catStore.Save(pricingCatalogWithPrice("gpt-5.4", 2.0))
		prof1, _, _ := cfgStore.LoadEffective(tmp, "")
		dk1, fh1, _ := cfgStore.ConfigDomainDigest(tmp, "")
		st1 := hud.CanonicalState{
			HostID:    "codex",
			SourceGen: 1,
			Workspace: hud.WorkspaceInfo{SessionID: "s-no-reprice"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"gpt-5.4": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
		}
		cand1 := resolver.EvaluateReadOnlyWithPolicy(&st1, prof1, dk1, fh1, now)
		if _, _, err := resolver.CommitCandidate(cand1, now); err != nil {
			t.Fatal(err)
		}
		if math.Abs(cand1.SessionUSD-2.00) > 1e-6 {
			t.Fatalf("turn 1 want $2.00, got $%.4f", cand1.SessionUSD)
		}

		// Catalog refreshes to $5.00/M AND user edits ONLY contextWindow + preset in config.jsonc!
		_ = catStore.Save(pricingCatalogWithPrice("gpt-5.4", 5.0))
		cfg2 := `{"preset":"compact","locale":"zh-CN","cost":{"enabled":true},"pricing":{"overrides":{"gpt-5.4":{"contextWindow":400000}}}}`
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfg2), 0o600); err != nil {
			t.Fatal(err)
		}
		prof2, _, _ := cfgStore.LoadEffective(tmp, "")
		dk2, fh2, _ := cfgStore.ConfigDomainDigest(tmp, "")
		st2 := hud.CanonicalState{
			HostID:    "codex",
			SourceGen: 1,
			Workspace: hud.WorkspaceInfo{SessionID: "s-no-reprice"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				// +1M new input tokens (total 2M): historical 1M stays locked @ $2.00 + new 1M @ $5.00 = $7.00 (NOT $10.00!).
				"gpt-5.4": {Normal: hud.TokenPricingVector{UncachedInput: 2_000_000}},
			},
		}
		cand2 := resolver.EvaluateReadOnlyWithPolicy(&st2, prof2, dk2, fh2, now.Add(time.Minute))
		if math.Abs(cand2.SessionUSD-7.00) > 1e-6 {
			t.Fatalf("contextWindow/preset edit caused retroactive repricing! got $%.4f, want $7.00 (locked $2 + delta $5)", cand2.SessionUSD)
		}
	})

	t.Run("M4_InspectRestoresGatewayHostForChannelMultiplierParityWithRender", func(t *testing.T) {
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cacheDir := filepath.Join(tmp, "cache")
		_ = os.MkdirAll(cfgDir, 0o700)

		// Tier 2 channel multiplier applies over catalog/builtin prices (Tier 1 price overrides bypass channelMultipliers).
		cfg := `{
  "preset": "full",
  "cost": {"enabled": true},
  "pricing": {
    "overrides": {"gpt-5.4": {"contextWindow": 400000}},
    "channelMultipliers": {"relay.example.com": 0.5}
  }
}`
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		cfgStore := jsonc.NewStore(cfgDir)
		ledger := cache.NewCostLedger(cacheDir)
		costState := cache.NewCostStateStore(cacheDir)
		catStore := pricing.NewCatalogStore(cacheDir)
		if err := catStore.Save(pricingCatalogWithPrice("gpt-5.4", 10.0)); err != nil {
			t.Fatal(err)
		}
		resolver := app.NewCostResolver(catStore, costState, ledger)
		sessionSnap := cache.NewSessionSnapshotStoreWithClock(cacheDir, func() time.Time { return now })

		// Commit initial 1M tokens with GatewayHost relay.example.com -> 1M * $10 * 0.5 = $5.00, binding BoundChannelHost.
		prof, _, _ := cfgStore.LoadEffective(tmp, "")
		stInit := hud.CanonicalState{
			HostID:      "codex",
			GatewayHost: "relay.example.com",
			Workspace:   hud.WorkspaceInfo{CWD: tmp, SessionID: "s-gw-parity"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"gpt-5.4": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
		}
		candInit := resolver.EvaluateReadOnly(&stInit, prof, now)
		if math.Abs(candInit.SessionUSD-5.00) > 1e-4 {
			t.Fatalf("expected initial render with 0.5x multiplier = $5.00, got %+v", candInit)
		}
		if _, _, err := resolver.CommitCandidate(candInit, now); err != nil {
			t.Fatal(err)
		}

		// Persist session snapshot WITHOUT GatewayHost and with +1M new tokens (2M total):
		// Inspect MUST restore BoundChannelHost="relay.example.com" so the live +1M delta prices at $5.00 ($10.00 total, NOT $15.00),
		// and MUST still redact GatewayHost before returning InspectReport!
		stSnap := port.SessionSnapshot{
			SchemaVersion:  1,
			CapturedAtUnix: now.Unix(),
			HostID:         "codex",
			SessionID:      "s-gw-parity",
			CWD:            tmp,
			State: hud.CanonicalState{
				HostID:    "codex",
				Workspace: hud.WorkspaceInfo{CWD: tmp, SessionID: "s-gw-parity"},
				ModelUsage: map[string]hud.ModelTokenUsage{
					"gpt-5.4": {Normal: hud.TokenPricingVector{UncachedInput: 2_000_000}},
				},
			},
		}
		_ = sessionSnap.SaveIfChanged(stSnap, now)

		inspectSvc := app.NewInspectService(sessionSnap, nil, ledger, nil)
		inspectSvc.SetConfigStore(cfgStore)
		inspectSvc.SetCostResolver(resolver)
		inspectSvc.SetNowFn(func() time.Time { return now })

		rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{
			HostID:    "codex",
			SessionID: "s-gw-parity",
			CWD:       tmp,
		})
		if err != nil {
			t.Fatal(err)
		}
		if rep.State.Cost == nil || math.Abs(rep.State.Cost.SessionUSD-10.00) > 1e-4 {
			t.Fatalf("Inspect failed to restore channel multiplier ($10.00 for 2M @ $10*0.5): got %+v", rep.State.Cost)
		}
		if rep.State.GatewayHost != "" {
			t.Fatalf("expected InspectReport.State.GatewayHost redacted, got %q", rep.State.GatewayHost)
		}
	})
}

func pricingCatalogWithPrice(model string, inputPerM float64) domainpricing.Catalog {
	models := map[string]domainpricing.ModelPrice{
		model: {InputPer1M: inputPerM, OutputPer1M: inputPerM},
	}
	for i := 0; i < 10; i++ {
		models["pad-model-"+string(rune('a'+i))] = domainpricing.ModelPrice{InputPer1M: 1.0, OutputPer1M: 2.0}
	}
	return domainpricing.Catalog{
		SchemaVersion: 1,
		UpdatedAtUnix: time.Now().Unix(),
		Source:        "litellm",
		Models:        models,
	}
}
