package app_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type countingSilentConfigStore struct {
	port.ConfigStore
	loads atomic.Int64
}

func (c *countingSilentConfigStore) LoadEffective(cwd, overridePath string) (config.Profile, []config.SecurityWarning, error) {
	c.loads.Add(1)
	return c.ConfigStore.LoadEffective(cwd, overridePath)
}

func TestRenderFallbackSilentStatusEmptyFrame(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{
		"layout": {
			"rows": [["status"]]
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	cfgStore := &countingSilentConfigStore{ConfigStore: jsonc.NewStore(cfgDir)}
	svc := app.NewRenderService(
		map[string]port.HostNormalizer{
			"claude": claude.NewNormalizer(),
			"codex":  codex.NewNormalizer(),
		},
		cfgStore,
		nil, nil, nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNamedEmitter("uitree", uitree.NewEmitter())

	// 1. Cold RenderFallback MUST perform ZERO config disk reads.
	coldOut, err := svc.RenderFallback(port.RenderRequest{
		HostID:        "claude",
		CWD:           wsDir,
		WidthOverride: 100,
		RawStdin:      []byte(`{"model":{"display_name":"Opus 4.6"}}`),
	})
	if err != nil {
		t.Fatalf("cold RenderFallback error: %v", err)
	}
	if cfgStore.loads.Load() != 0 {
		t.Fatalf("cold RenderFallback performed %d config loads, want 0", cfgStore.loads.Load())
	}
	if !strings.Contains(stripTestANSI(string(coldOut)), "Opus 4.6") {
		t.Fatalf("cold RenderFallback missing default full preset model: %q", string(coldOut))
	}

	// 2. Preheat lastKnownProfile with pure [["status"]] layout via Render.
	if _, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		CWD:           wsDir,
		WidthOverride: 100,
		SkipSnapshot:  true,
		ReadOnly:      true,
		RawStdin:      []byte(`{"model":{"display_name":"Opus 4.6"}}`),
	}); err != nil {
		t.Fatalf("preheat claude Render failed: %v", err)
	}
	if _, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "codex",
		CWD:           wsDir,
		Format:        "uitree",
		WidthOverride: 120,
		SkipSnapshot:  true,
		ReadOnly:      true,
		RawStdin:      []byte(`{"app":{"cli_version":"0.174.0"},"thread":{"id":"thr-fb","workspace":{"cwd":"` + filepath.ToSlash(wsDir) + `"},"model":{"display_name":"GPT-5.4"},"agent":{"state":"working"}}}`),
	}); err != nil {
		t.Fatalf("preheat codex Render failed: %v", err)
	}
	loadsAfterWarm := cfgStore.loads.Load()

	// 3. Preheated RenderFallback under working/ready returns valid empty frame with ZERO additional disk reads.
	fbANSI, err := svc.RenderFallback(port.RenderRequest{
		HostID:        "claude",
		CWD:           wsDir,
		WidthOverride: 100,
		RawStdin:      []byte(`{"model":{"display_name":"Opus 4.6"}}`),
	})
	if err != nil {
		t.Fatalf("preheated ANSI RenderFallback error: %v", err)
	}
	if len(fbANSI) != 0 {
		t.Fatalf("preheated pure [[status]] ANSI RenderFallback = %q, want empty bytes", string(fbANSI))
	}

	fbUiTree, err := svc.RenderFallback(port.RenderRequest{
		HostID:        "codex",
		CWD:           wsDir,
		Format:        "uitree",
		WidthOverride: 120,
		RawStdin:      []byte(`{"app":{"cli_version":"0.174.0"},"thread":{"id":"thr-fb","workspace":{"cwd":"` + filepath.ToSlash(wsDir) + `"},"model":{"display_name":"GPT-5.4"},"agent":{"state":"working"}}}`),
	})
	if err != nil {
		t.Fatalf("preheated UiTree RenderFallback error: %v", err)
	}
	if string(fbUiTree) != "null" {
		t.Fatalf("preheated pure [[status]] UiTree RenderFallback = %q, want \"null\"", string(fbUiTree))
	}

	// 4. Confirm status under same preheated [["status"]] layout still lights up!
	fbConfirm, err := svc.RenderFallback(port.RenderRequest{
		HostID:        "codex",
		CWD:           wsDir,
		Format:        "uitree",
		WidthOverride: 120,
		RawStdin:      []byte(`{"app":{"cli_version":"0.174.0"},"thread":{"id":"thr-fb","workspace":{"cwd":"` + filepath.ToSlash(wsDir) + `"},"model":{"display_name":"GPT-5.4"},"agent":{"state":"waiting"}}}`),
	})
	if err != nil {
		t.Fatalf("confirm UiTree RenderFallback error: %v", err)
	}
	if !strings.Contains(string(fbConfirm), "CONFIRM") {
		t.Fatalf("confirm UiTree RenderFallback = %q, want CONFIRM", string(fbConfirm))
	}

	if cfgStore.loads.Load() != loadsAfterWarm {
		t.Fatalf("preheated RenderFallback performed disk config reads: before=%d after=%d", loadsAfterWarm, cfgStore.loads.Load())
	}
}
