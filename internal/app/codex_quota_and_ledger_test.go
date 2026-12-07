package app_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maverick/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/maverick/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/maverick/agent-hud/internal/adapter/outbound/i18n"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/maverick/agent-hud/internal/app"
	"github.com/maverick/agent-hud/internal/domain/layout"
	"github.com/maverick/agent-hud/internal/port"
)

func TestCodexFullSnapshotAndFiveMinuteProviderQuotaSharing(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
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
}
