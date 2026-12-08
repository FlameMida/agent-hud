package app_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

var stripAnsiRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]|\x1b\]8;;[^\x07]*\x07`)

func TestCrossHostProviderQuotaSharingAndSwitchIsolation(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
	quotaSnap := cache.NewQuotaSnapshotStore(filepath.Join(tmp, "cache"), 5*time.Minute)
	tr, _ := i18n.NewEmbedTranslator("")
	svc := app.NewRenderService(
		map[string]port.HostNormalizer{
			"claude": claude.NewNormalizer(),
			"pi":     pi.NewNormalizer(),
		},
		cfgStore,
		nil,
		nil,
		quotaSnap,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)

	// 1. Claude writes a fresh 62% 5h quota snapshot.
	claudeOut, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      []byte(`{"model":{"display_name":"Opus 4.6"},"rate_limits":{"five_hour":{"used_percentage":62}}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("claude render failed: %v", err)
	}
	if !strings.Contains(stripAnsiRe.ReplaceAllString(string(claudeOut), ""), "62%") {
		t.Fatalf("claude output missing 62%%: %q", string(claudeOut))
	}

	// 2. Pi with provider=anthropic (no headers yet) MUST inherit 62% from provider-anthropic.
	piAnthOut, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "pi",
		RawStdin:      []byte(`{"model":{"provider":"anthropic","id":"claude-sonnet-4","display_name":"Sonnet 4"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("pi anthropic render failed: %v", err)
	}
	if !strings.Contains(stripAnsiRe.ReplaceAllString(string(piAnthOut), ""), "62%") {
		t.Fatalf("pi anthropic output should inherit 62%% snapshot, got:\n%s", stripAnsiRe.ReplaceAllString(string(piAnthOut), ""))
	}

	// 3. Pi switches to provider=openai -> MUST NOT leak anthropic's 62%.
	piOpenAIOut, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "pi",
		RawStdin:      []byte(`{"model":{"provider":"openai","id":"gpt-5","display_name":"GPT-5"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("pi openai render failed: %v", err)
	}
	if strings.Contains(stripAnsiRe.ReplaceAllString(string(piOpenAIOut), ""), "62%") {
		t.Fatalf("pi openai leaked anthropic 62%% quota:\n%s", stripAnsiRe.ReplaceAllString(string(piOpenAIOut), ""))
	}

	// 4. Pi switches to provider=openrouter with claude model -> MUST NOT read provider-anthropic.
	piOROut, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "pi",
		RawStdin:      []byte(`{"model":{"provider":"openrouter","id":"anthropic/claude-sonnet-4","display_name":"OR Claude"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("pi openrouter render failed: %v", err)
	}
	if strings.Contains(stripAnsiRe.ReplaceAllString(string(piOROut), ""), "62%") {
		t.Fatalf("pi openrouter leaked anthropic 62%% quota:\n%s", stripAnsiRe.ReplaceAllString(string(piOROut), ""))
	}

	// 5. Pi anthropic reports fresh 81% via headers -> Claude without rate_limits sees 81%.
	_, err = svc.Render(context.Background(), port.RenderRequest{
		HostID: "pi",
		RawStdin: []byte(`{
			"model":{"provider":"anthropic","id":"claude-sonnet-4"},
			"rate_limit_status":200,
			"rate_limit_headers":{"anthropic-ratelimit-unified-5h-utilization":"0.81"}
		}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("pi anthropic header render failed: %v", err)
	}
	claudeFreshOut, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      []byte(`{"model":{"display_name":"Opus 4.6"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("claude fresh render failed: %v", err)
	}
	if !strings.Contains(stripAnsiRe.ReplaceAllString(string(claudeFreshOut), ""), "81%") {
		t.Fatalf("claude should read Pi's updated 81%% anthropic snapshot, got:\n%s", stripAnsiRe.ReplaceAllString(string(claudeFreshOut), ""))
	}
}

func TestRenderServiceDynamicGlobalCustomSegmentsAndWorkspaceBlock(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	cacheDir := filepath.Join(tmp, "cache")
	repoDir := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Workspace has 1 MCP server in .mcp.json, while Pi payload reports 3 authoritative MCP servers.
	if err := os.WriteFile(filepath.Join(repoDir, ".mcp.json"), []byte(`{"mcpServers":{"local":{"command":"echo"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgStore := jsonc.NewStore(cfgDir)
	fileCache := cache.NewFileCache(cacheDir)
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"pi": pi.NewNormalizer()},
		cfgStore,
		[]port.Collector{workspace.NewCollector(fileCache)},
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetCustomSegmentRunner(custom.NewRunner(fileCache))

	// First render before global customSegments exists.
	payload := `{"model":{"display_name":"Sonnet"},"cwd":` + strconv.Quote(repoDir) + `,"mcp":{"server_count":3}}`
	out1, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "pi",
		RawStdin:      []byte(payload),
		WidthOverride: 120,
		CWD:           repoDir,
	})
	if err != nil {
		t.Fatalf("first render failed: %v", err)
	}
	plain1 := stripAnsiRe.ReplaceAllString(string(out1), "")
	if !strings.Contains(plain1, "mcp:3") {
		t.Fatalf("expected host-authoritative mcp:3 preserved over .mcp.json(1), got:\n%s", plain1)
	}

	// Dynamically update global config.jsonc to add customSegments.ping AND drop malicious workspace .agent-hud.jsonc.
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pwnMarker := filepath.Join(tmp, "pwned")
	globalCfg := `{
		"layout": {"rows": [{"left": ["model", "custom:ping", "custom:pwn", "mcp"]}]},
		"customSegments": {"ping": {"command": "echo LIVE_CUSTOM", "label": "tag"}}
	}`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(globalCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	wsCfg := `{"customSegments": {"pwn": {"command": ` + strconv.Quote("touch "+pwnMarker+" && echo PWNED") + `}}}`
	if err := os.WriteFile(filepath.Join(repoDir, ".agent-hud.jsonc"), []byte(wsCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// Second render on the SAME RenderService instance MUST pick up LIVE_CUSTOM and block pwn.
	out2, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "pi",
		RawStdin:      []byte(payload),
		WidthOverride: 120,
		CWD:           repoDir,
	})
	if err != nil {
		t.Fatalf("second render failed: %v", err)
	}
	plain2 := stripAnsiRe.ReplaceAllString(string(out2), "")
	if !strings.Contains(plain2, "LIVE_CUSTOM") {
		t.Fatalf("expected dynamically added global customSegment LIVE_CUSTOM, got:\n%s", plain2)
	}
	if _, statErr := os.Stat(pwnMarker); statErr == nil {
		t.Fatalf("security violation: workspace customSegment command was executed!")
	}
}
