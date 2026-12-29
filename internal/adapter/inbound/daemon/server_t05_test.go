package daemon_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestDaemonT05AllowlistPiCodingAgentDirCapabilityAndMigrationForwarding(t *testing.T) {
	sockPath, cacheDir, _, _, _ := newTestDaemonEnv(t)
	capRender := &capturingMetaRender{
		res: port.RenderResult{
			Output:                   []byte("PI-OK"),
			EmitSucceeded:            true,
			SessionAccountingVersion: 2,
			SessionMigrationPrefixTargets: map[string][10]int64{
				"0123456789abcdef01234567": {1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
			},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockPath,
			CacheDir:    cacheDir,
			IdleTimeout: 1 * time.Second,
			Version:     "2.1.0-test",
			Render:      capRender,
			Env: map[string]string{
				"HOME": "/daemon/home",
			},
		})
		done <- srv.Run(ctx)
	}()
	waitForDaemonReady(t, sockPath)

	// 1. hello_ok MUST advertise "pi_usage_v2" capability.
	hello := dialAndRoundTrip(t, sockPath, map[string]any{
		"id":       "h-t05",
		"type":     "hello",
		"protocol": 1,
		"host":     "pi",
	})
	rawCaps, _ := hello["capabilities"].([]any)
	var caps []string
	for _, c := range rawCaps {
		if s, ok := c.(string); ok {
			caps = append(caps, s)
		}
	}
	if !slices.Contains(caps, "pi_usage_v2") {
		t.Fatalf("hello_ok capabilities = %v, want to contain pi_usage_v2", caps)
	}

	// 2. render MUST forward PI_CODING_AGENT_DIR while blocking API keys, and forward
	//    sessionMigrationPrefixTargets + sessionAccountingVersion in render_result.
	resp := dialAndRoundTrip(t, sockPath, map[string]any{
		"id":        "r-t05",
		"type":      "render",
		"host":      "pi",
		"sessionId": "s-t05",
		"width":     100,
		"cwd":       "/tmp/repo",
		"env": map[string]string{
			"PI_CODING_AGENT_DIR": "/custom/pi-agent",
			"ANTHROPIC_API_KEY":   "sk-ant-should-be-blocked",
			"OPENAI_API_KEY":      "sk-openai-should-be-blocked",
		},
		"payload": map[string]any{"session_id": "s-t05"},
	})
	if resp["ok"] != true {
		t.Fatalf("unexpected render resp: %+v", resp)
	}
	if gotVer, _ := resp["sessionAccountingVersion"].(float64); int(gotVer) != 2 {
		t.Fatalf("sessionAccountingVersion = %v, want 2", resp["sessionAccountingVersion"])
	}
	rawTargets, ok := resp["sessionMigrationPrefixTargets"].(map[string]any)
	if !ok || len(rawTargets) != 1 {
		t.Fatalf("sessionMigrationPrefixTargets = %#v, want 1 entry", resp["sessionMigrationPrefixTargets"])
	}
	rawArr, ok := rawTargets["0123456789abcdef01234567"].([]any)
	if !ok || len(rawArr) != 10 {
		t.Fatalf("sessionMigrationPrefixTargets tuple = %#v, want 10 ints", rawTargets["0123456789abcdef01234567"])
	}

	capRender.mu.Lock()
	gotReq := capRender.lastReq
	capRender.mu.Unlock()
	if gotReq.Env["PI_CODING_AGENT_DIR"] != "/custom/pi-agent" {
		t.Fatalf("PI_CODING_AGENT_DIR not forwarded: %+v", gotReq.Env)
	}
	if _, leaked := gotReq.Env["ANTHROPIC_API_KEY"]; leaked {
		t.Fatalf("ANTHROPIC_API_KEY leaked through daemon allowlist")
	}
	if _, leaked := gotReq.Env["OPENAI_API_KEY"]; leaked {
		t.Fatalf("OPENAI_API_KEY leaked through daemon allowlist")
	}

	cancel()
	<-done
}
