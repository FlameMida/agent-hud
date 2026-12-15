package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
)

func TestHookServiceAgyProtojsonFullyIdleAndMCPClassification(t *testing.T) {
	now := time.Unix(1797160000, 0)
	store := cache.NewHookEventStore(t.TempDir())
	svc := app.NewHookService(store, func() time.Time { return now })

	// 1. Agy PreToolUse with call_mcp_tool + ServerName="codegraph" + sensitive args.
	preOut := svc.Handle(context.Background(), "agy", "pre-tool", []byte(`{
		"conversationId": "conv-1",
		"hookEventName": "PreToolUse",
		"toolCall": {
			"id": "tc-1",
			"name": "call_mcp_tool",
			"args": {
				"ServerName": "codegraph",
				"ToolName": "find",
				"CommandLine": "curl -H 'Authorization: Bearer sk-secret999' dev@example.com"
			}
		}
	}`))
	if string(preOut) != "{\"decision\":\"allow\"}\n" {
		t.Fatalf("Agy pre-tool stdout = %q, want {\"decision\":\"allow\"}\\n", string(preOut))
	}

	// Verify active MCP tool classified and redacted.
	st, ok := store.LoadFresh("agy", "conv-1", now)
	if !ok || len(st.ActiveTools) != 1 {
		t.Fatalf("expected 1 active tool, got ok=%v st=%+v", ok, st)
	}
	if !st.ActiveTools[0].IsMCP || st.ActiveTools[0].Category != "mcp" || st.ActiveTools[0].Name != "mcp:codegraph" {
		t.Fatalf("call_mcp_tool classification mismatch: %+v", st.ActiveTools[0])
	}
	if strings.Contains(st.ActiveTools[0].Target, "sk-secret999") || strings.Contains(st.ActiveTools[0].Target, "dev@example.com") {
		t.Fatalf("Target leaked secret/email: %q", st.ActiveTools[0].Target)
	}

	// 2. Agy PostInvocation -> stdout "{}\n" and MUST NOT clear running tool!
	postInvOut := svc.Handle(context.Background(), "agy", "post-invocation", []byte(`{
		"conversationId": "conv-1",
		"invocationNum": 1
	}`))
	if string(postInvOut) != "{}\n" {
		t.Fatalf("Agy post-invocation stdout = %q, want {}\\n", string(postInvOut))
	}
	st, _ = store.LoadFresh("agy", "conv-1", now)
	if len(st.ActiveTools) != 1 {
		t.Fatalf("PostInvocation prematurely cleared active tools: %+v", st.ActiveTools)
	}

	// 3. Agy Stop with fullyIdle=false -> stdout {"decision":"allow"}\n and MUST keep running tool!
	stopBusyOut := svc.Handle(context.Background(), "agy", "stop", []byte(`{
		"conversationId": "conv-1",
		"fullyIdle": false
	}`))
	if string(stopBusyOut) != "{\"decision\":\"allow\"}\n" {
		t.Fatalf("Agy stop(fullyIdle=false) stdout = %q, want {\"decision\":\"allow\"}\\n", string(stopBusyOut))
	}
	st, _ = store.LoadFresh("agy", "conv-1", now)
	if len(st.ActiveTools) != 1 {
		t.Fatalf("Stop(fullyIdle=false) prematurely cleared active tools: %+v", st.ActiveTools)
	}

	// 4. Agy Stop with fullyIdle=true -> stdout {"decision":"allow"}\n and sweeps remaining running tools!
	stopIdleOut := svc.Handle(context.Background(), "agy", "stop", []byte(`{
		"conversationId": "conv-1",
		"fullyIdle": true
	}`))
	if string(stopIdleOut) != "{\"decision\":\"allow\"}\n" {
		t.Fatalf("Agy stop(fullyIdle=true) stdout = %q, want {\"decision\":\"allow\"}\\n", string(stopIdleOut))
	}
	st, _ = store.LoadFresh("agy", "conv-1", now)
	if len(st.ActiveTools) != 0 {
		t.Fatalf("Stop(fullyIdle=true) did not sweep active tools: %+v", st.ActiveTools)
	}

	// 5. Agy non-blocking events return {}\n.
	for _, ev := range []string{"post-tool", "session-start", "pre-invocation"} {
		out := svc.Handle(context.Background(), "agy", ev, []byte(`{"conversationId":"conv-1"}`))
		if string(out) != "{}\n" {
			t.Errorf("Agy %s stdout = %q, want {}\\n", ev, string(out))
		}
	}

	// 6. Claude all 8 events return {}\n and permission clears on pre-tool/stop or after >5m.
	for _, ev := range []string{"pre-tool", "post-tool", "post-tool-failure", "permission", "subagent-start", "subagent-stop", "user-prompt", "stop"} {
		out := svc.Handle(context.Background(), "claude", ev, []byte(`{"session_id":"c-1"}`))
		if string(out) != "{}\n" {
			t.Errorf("Claude %s stdout = %q, want {}\\n", ev, string(out))
		}
	}

	// Permission set -> cleared after >5m automatically on LoadFresh, or immediately on pre-tool.
	svc.Handle(context.Background(), "claude", "permission", []byte(`{"session_id":"c-perm"}`))
	stPerm, ok := store.LoadFresh("claude", "c-perm", now.Add(time.Minute))
	if !ok || !stPerm.PendingConfirm {
		t.Fatalf("expected PendingConfirm=true within 5m, got %+v", stPerm)
	}
	stExpiredPerm, ok := store.LoadFresh("claude", "c-perm", now.Add(6*time.Minute))
	if !ok || stExpiredPerm.PendingConfirm {
		t.Fatalf("expected PendingConfirm auto-cleared after >5m, got %+v", stExpiredPerm)
	}
	svc.Handle(context.Background(), "claude", "pre-tool", []byte(`{"session_id":"c-perm","tool_use_id":"u1","tool_name":"Bash"}`))
	stCleared, _ := store.LoadFresh("claude", "c-perm", now.Add(time.Minute))
	if stCleared.PendingConfirm {
		t.Fatalf("expected PendingConfirm cleared on subsequent pre-tool")
	}

	// 7. Agy PreInvocation / PostInvocation parse invocationNum, initialNumSteps, stepIdx, and error into Invocations.
	t0 := now.Add(10 * time.Second)
	t1 := now.Add(14 * time.Second)
	svcInv := app.NewHookService(store, func() time.Time { return t0 })
	svcInv.Handle(context.Background(), "agy", "pre-invocation", []byte(`{
		"conversationId": "conv-inv",
		"invocationNum": 0,
		"initialNumSteps": 0,
		"stepIdx": 0
	}`))
	svcInvEnd := app.NewHookService(store, func() time.Time { return t1 })
	svcInvEnd.Handle(context.Background(), "agy", "post-invocation", []byte(`{
		"conversationId": "conv-inv",
		"invocationNum": 0,
		"initialNumSteps": 0,
		"error": null
	}`))
	stInv, ok := store.LoadFresh("agy", "conv-inv", t1)
	if !ok || len(stInv.Invocations) != 1 {
		t.Fatalf("expected 1 recorded Agy invocation window, got ok=%v inv=%+v", ok, stInv.Invocations)
	}
	w := stInv.Invocations[0]
	if w.InvocationNum != 0 || w.InitialNumSteps != 0 || w.StartedAtMs != t0.UnixMilli() || w.EndedAtMs != t1.UnixMilli() || w.HasError {
		t.Fatalf("unexpected Agy invocation window: %+v", w)
	}
}
