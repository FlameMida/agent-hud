package mcp_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/mcp"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestMCPSilentStatusEmptyFrame(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Configure pure [["status"]] silent layout.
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
	cfgStore := jsonc.NewStore(cfgDir)
	realRender := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codex.NewNormalizer()},
		cfgStore,
		nil, nil, nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	realRender.SetNamedEmitter("uitree", uitree.NewEmitter())

	blockNext := false
	blockCh := make(chan struct{})
	defer close(blockCh)

	wrapped := &controlledDeferredRender{
		prepareFn: func(ctx context.Context, req port.RenderRequest) (port.PreparedRender, error) {
			if blockNext {
				select {
				case <-blockCh:
				case <-ctx.Done():
				}
				return port.PreparedRender{}, ctx.Err()
			}
			return realRender.PrepareRender(ctx, req)
		},
		fallbackFn: func(req port.RenderRequest) ([]byte, error) {
			return realRender.RenderFallback(req)
		},
	}

	srv := mcp.NewServer(mcp.Options{
		Render:        wrapped,
		BaseEnv:       map[string]string{"HOME": tmp},
		MaxInFlight:   2,
		RenderTimeout: 120 * time.Millisecond,
	})

	makeCodexState := func(id int, threadID, agentState string) []byte {
		state := map[string]any{
			"app": map[string]any{
				"cli_version": "0.174.0",
			},
			"thread": map[string]any{
				"id":        threadID,
				"workspace": map[string]any{"cwd": wsDir},
				"model":     map[string]any{"id": "gpt-5.4", "display_name": "GPT-5.4"},
				"agent":     map[string]any{"state": agentState},
			},
		}
		req := map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  "resources/read",
			"params": map[string]any{
				"uri": mcp.ResourceURI,
				"_meta": map[string]any{
					mcp.CodexStateMetaKey: state,
				},
			},
		}
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	// 1. First render a visible non-empty frame (waiting -> confirm -> non-null) to populate MCP frame cache.
	respConfirm := srv.HandleJSONRPC(context.Background(), makeCodexState(1, "thr-silent", "waiting"))
	txtConfirm := extractReadResultText(t, respConfirm)
	if txtConfirm == "null" || txtConfirm == "" {
		t.Fatalf("confirm frame should be non-null, got %q", txtConfirm)
	}

	// 2. Next render transitions to working under pure [["status"]] -> MUST produce legal "null" winning frame (NOT WORKING).
	respWorking := srv.HandleJSONRPC(context.Background(), makeCodexState(2, "thr-silent", "working"))
	txtWorking := extractReadResultText(t, respWorking)
	if txtWorking != "null" {
		t.Fatalf("pure [[status]] silent working frame = %q, want legal \"null\"", txtWorking)
	}

	// 3. Subsequent timeout MUST hit cached valid-empty "null" frame and NEVER resurrect old confirm frame!
	blockNext = true
	respTimeout := srv.HandleJSONRPC(context.Background(), makeCodexState(3, "thr-silent", "working"))
	txtTimeout := extractReadResultText(t, respTimeout)
	if txtTimeout != "null" {
		t.Fatalf("timeout after silent empty winning frame resurrected stale frame: %q, want \"null\"", txtTimeout)
	}
}
