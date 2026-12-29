package app_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestCodexFullSnapshotAndFiveMinuteProviderQuotaSharing(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgStore := jsonc.NewStore(cfgDir)
	cacheDir := filepath.Join(tmp, "cache")
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	ledger := cache.NewCostLedger(cacheDir)
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{
			"codex": codex.NewNormalizer(),
			"pi":    pi.NewNormalizer(),
		},
		cfgStore,
		nil,
		ledger,
		quotaSnap,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)

	// 1. Codex renders with OpenAI 5h=42%, 7d=18% rate limits and $0.35 session cost.
	codexRaw := []byte(`{
		"app": {"cli_version": "0.174.0", "display_mode": "standard"},
		"account": {
			"rate_limits": [{
				"limit_id": "codex",
				"limit_name": "Codex",
				"primary_limit": {"used_percent": 42, "window_minutes": 300, "resets_at": null},
				"secondary_limit": {"used_percent": 18, "window_minutes": 10080, "resets_at": null}
			}]
		},
		"config": {"statusline_items": []},
		"thread": {
			"id": "thr-1",
			"name": "Codex Quota Test",
			"agent": {"state": "working"},
			"model": {"id": "gpt-5.4", "display_name": "GPT-5.4", "provider": "openai", "reasoning_level": "high"},
			"workspace": {"cwd": "` + filepath.ToSlash(tmp) + `"},
			"usage": {
				"context": {"context_window_size": 200000, "used_tokens": 40000, "used_percentage": 20},
				"cost": {"total_cost_usd": 0.35}
			},
			"permissions": {"display_name": "Managed", "type": "managed", "file_system": {"type": "restricted"}, "network": "restricted"}
		}
	}`)
	codexOut, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "codex",
		RawStdin:      codexRaw,
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("codex render failed: %v", err)
	}
	plainCodex := stripAnsiRe.ReplaceAllString(string(codexOut), "")
	for _, want := range []string{"GPT-5.4", "42%", "18%", "$0.35"} {
		if !strings.Contains(plainCodex, want) {
			t.Fatalf("codex output missing %q:\n%s", want, plainCodex)
		}
	}

	// 2. Pi with provider=openai (no rate-limit headers) MUST inherit 42%/18% from provider-openai.
	piOpenAI, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "pi",
		RawStdin:      []byte(`{"model":{"provider":"openai","id":"gpt-5.4","display_name":"Pi GPT-5.4"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("pi openai render failed: %v", err)
	}
	plainPi := stripAnsiRe.ReplaceAllString(string(piOpenAI), "")
	if !strings.Contains(plainPi, "42%") || !strings.Contains(plainPi, "18%") {
		t.Fatalf("pi openai should inherit provider-openai 42%%/18%% snapshot, got:\n%s", plainPi)
	}

	// 3. Codex with custom provider=openrouter MUST NOT leak provider-openai 42% snapshot.
	codexOR, err := svc.Render(context.Background(), port.RenderRequest{
		HostID: "codex",
		RawStdin: []byte(`{
			"app": {"cli_version": "0.174.0", "display_mode": "standard"},
			"account": {"rate_limits": []},
			"config": {"statusline_items": []},
			"thread": {
				"id": "thr-or",
				"agent": {"state": "ready"},
				"model": {"id": "openai/gpt-5", "display_name": "OR GPT-5", "provider": "openrouter"},
				"workspace": {"cwd": "` + filepath.ToSlash(tmp) + `"},
				"usage": {"context": {}}
			}
		}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("codex openrouter render failed: %v", err)
	}
	plainOR := stripAnsiRe.ReplaceAllString(string(codexOR), "")
	if strings.Contains(plainOR, "42%") {
		t.Fatalf("codex openrouter leaked provider-openai 42%% snapshot:\n%s", plainOR)
	}

	// Flush ledger and verify host-namespaced key "codex:thr-1" is persisted to daily-cost-v2.json.
	if err := ledger.Flush(time.Now()); err != nil {
		t.Fatalf("ledger flush failed: %v", err)
	}
	ledgerRaw, err := os.ReadFile(filepath.Join(cacheDir, "daily-cost-v2.json"))
	if err != nil {
		t.Fatalf("read daily-cost-v2.json: %v", err)
	}
	if !strings.Contains(string(ledgerRaw), `"codex:thr-1"`) {
		t.Fatalf("daily-cost-v2.json missing host-namespaced codex:thr-1 key:\n%s", string(ledgerRaw))
	}

	// 4. Verify PreviewService applies hostOverrides.codex.theme to output (R2-M5).
	if err := cfgStore.Set(false, tmp, map[string]string{"hostOverrides.codex.theme.colors.model": "#12AB34"}); err != nil {
		t.Fatalf("set hostOverrides.codex.theme.colors.model failed: %v", err)
	}
	prevSvc := app.NewPreviewService(cfgStore, layout.NewBuilder(tr), ansi.NewEmitter(), tr)
	prevSvc.SetNamedEmitter("uitree", nil)
	// Reuse ansi emitter to verify hostOverrides theme is applied when Emit is called.
	prevAnsi, err := prevSvc.Preview(context.Background(), port.PreviewRequest{
		HostID: "codex",
		Width:  120,
		CWD:    tmp,
	})
	if err != nil {
		t.Fatalf("preview codex failed: %v", err)
	}
	// #12AB34 -> RGB 18;171;52
	if !strings.Contains(string(prevAnsi), "38;2;18;171;52") {
		t.Fatalf("PreviewService did not apply hostOverrides.codex.theme.colors.model=#12AB34:\n%q", string(prevAnsi))
	}

	// 5. Verify a panicking collector's partial mutation is discarded and never merged (R2-M1).
	panicSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
		cfgStore,
		[]port.Collector{panickingCollector{}},
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	pOut, err := panicSvc.Render(context.Background(), port.RenderRequest{
		HostID:        "codex",
		RawStdin:      codexRaw,
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("render with panicking collector failed: %v", err)
	}
	if strings.Contains(string(pOut), "corrupted-panic-branch") {
		t.Fatalf("panicking collector partial mutation leaked into output: %q", string(pOut))
	}
}

type panickingCollector struct{}

func (panickingCollector) Name() string         { return "panic-test" }
func (panickingCollector) RequiredBy() []string { return []string{"git"} }
func (panickingCollector) Collect(_ context.Context, st *hud.CanonicalState) error {
	st.Git = &hud.GitInfo{Branch: "corrupted-panic-branch"}
	panic("boom")
}
