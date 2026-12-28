package daemon_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
)

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func TestDaemonHudLineRolesPropagation(t *testing.T) {
	sockPath, cacheDir, cfgDir, renderSvc, ledger := newTestDaemonEnv(t)
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Enable paddingTop=1 so we verify "blank" role alignment alongside body rows.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"layout":{"paddingTop":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		srv := daemon.NewServer(daemon.ServerConfig{
			SocketPath:  sockPath,
			CacheDir:    cacheDir,
			IdleTimeout: 500 * time.Millisecond,
			Version:     "2.1.0-test",
			Render:      renderSvc,
			Ledger:      ledger,
		})
		done <- srv.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	waitForDaemonReady(t, sockPath)

	// 1. Wide 120-col Pi busy payload -> [blank, identity, metrics, activity, bottom].
	widePayload := map[string]any{
		"session_id":        "roles-wide",
		"cwd":               cfgDir,
		"terminal_width":    120,
		"terminal_height":   24,
		"surface":           "footer",
		"status":            map[string]any{"state": "working"},
		"model":             map[string]any{"provider": "anthropic", "id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
		"context":           map[string]any{"used_tokens": 200000, "max_tokens": 1000000, "used_percentage": 20},
		"rate_limit_status": 200,
		"rate_limit_headers": map[string]any{
			"anthropic-ratelimit-unified-5h-utilization": "0.42",
		},
		"tools": []map[string]any{
			{"id": "t1", "name": "read_file", "target": "main.go", "running": true, "duration_ms": 200},
		},
		"activity": map[string]any{"tools_completed": 3},
		"mcp": map[string]any{
			"server_count": 1,
			"used_servers": []string{"codegraph"},
		},
		"speed": map[string]any{"current_tok_sec": 74, "session_avg_tok_sec": 62, "sample_count": 2},
	}

	respWide := dialAndRoundTrip(t, sockPath, map[string]any{
		"id": "r-wide", "type": "render", "host": "pi", "sessionId": "roles-wide",
		"width": 120, "cwd": cfgDir, "payload": widePayload,
	})
	if respWide["ok"] != true {
		t.Fatalf("wide render failed: %+v", respWide)
	}
	wideLines := toStringSlice(respWide["lines"])
	wideRoles := toStringSlice(respWide["hudLineRoles"])
	wantWideRoles := []string{"blank", "identity", "metrics", "activity", "bottom"}
	if len(wideRoles) != len(wideLines) || !reflect.DeepEqual(wideRoles, wantWideRoles) {
		t.Fatalf("wide hudLineRoles = %v (lines=%d), want %v", wideRoles, len(wideLines), wantWideRoles)
	}

	// 2. Narrow 80-col Pi busy payload -> [blank, identity, metrics, primary_quota, activity, bottom].
	narrowPayload := make(map[string]any, len(widePayload))
	for k, v := range widePayload {
		narrowPayload[k] = v
	}
	narrowPayload["terminal_width"] = 80
	respNarrow := dialAndRoundTrip(t, sockPath, map[string]any{
		"id": "r-narrow", "type": "render", "host": "pi", "sessionId": "roles-narrow",
		"width": 80, "cwd": cfgDir, "payload": narrowPayload,
	})
	if respNarrow["ok"] != true {
		t.Fatalf("narrow render failed: %+v", respNarrow)
	}
	narrowLines := toStringSlice(respNarrow["lines"])
	narrowRoles := toStringSlice(respNarrow["hudLineRoles"])
	wantNarrowRoles := []string{"blank", "identity", "metrics", "primary_quota", "activity", "bottom"}
	if len(narrowRoles) != len(narrowLines) || !reflect.DeepEqual(narrowRoles, wantNarrowRoles) {
		t.Fatalf("narrow hudLineRoles = %v (lines=%d), want %v", narrowRoles, len(narrowLines), wantNarrowRoles)
	}

	// 3. Corrupted config triggers Notice -> trailing "notice" role appended while preserving 1:1 line parity.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{invalid jsonc`), 0o600); err != nil {
		t.Fatal(err)
	}
	respNotice := dialAndRoundTrip(t, sockPath, map[string]any{
		"id": "r-notice", "type": "render", "host": "pi", "sessionId": "roles-notice",
		"width": 120, "cwd": cfgDir, "payload": widePayload,
	})
	if respNotice["ok"] != true {
		t.Fatalf("notice render failed: %+v", respNotice)
	}
	noticeLines := toStringSlice(respNotice["lines"])
	noticeRoles := toStringSlice(respNotice["hudLineRoles"])
	if len(noticeRoles) != len(noticeLines) || len(noticeRoles) == 0 {
		t.Fatalf("notice hudLineRoles len=%d vs lines len=%d: %v", len(noticeRoles), len(noticeLines), noticeRoles)
	}
	if noticeRoles[len(noticeRoles)-1] != "notice" {
		t.Fatalf("expected trailing notice role, got %v", noticeRoles)
	}
	// Default corrupted config has paddingTop=0 and 4 wide rows + Notice -> stableMax=4 -> bodyCap=3 -> drops activity, keeps bottom + notice!
	wantNoticeRoles := []string{"identity", "metrics", "bottom", "notice"}
	if !reflect.DeepEqual(noticeRoles, wantNoticeRoles) {
		t.Fatalf("corrupted config notice roles = %v, want %v", noticeRoles, wantNoticeRoles)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("daemon shutdown err: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not exit after cancel")
	}
	// Replace cleanup drain now that done has been received.
	done = make(chan error, 1)
	close(done)
}
