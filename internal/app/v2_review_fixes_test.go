package app_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestReviewClaudeTier2TranscriptOverridesTier345Fallback(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	cacheDir := filepath.Join(tmp, "cache")
	claudeDir := filepath.Join(tmp, "claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// Tier 4 settings.json sets effortLevel = "off", Tier 3 env sets "low".
	// Tier 2 transcript sets perTurnEffort = "xhigh" for claude-opus-4-6 -> Tier 2 MUST win!
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{"effortLevel":"off"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	txPath := filepath.Join(tmp, "session.jsonl")
	txLine1 := `{"type":"assistant","timestamp":"2026-12-13T10:00:00Z","message":{"role":"assistant","model":"claude-opus-4-6","perTurnEffort":"xhigh","usage":{"input_tokens":1000}}}` + "\n"
	if err := os.WriteFile(txPath, []byte(txLine1), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"HOME":                     tmp,
		"CLAUDE_CONFIG_DIR":        claudeDir,
		"CLAUDE_CODE_EFFORT_LEVEL": "low",
	}

	tr, _ := i18n.NewEmbedTranslator("")
	fileCache := cache.NewFileCache(cacheDir)
	renderSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
		jsonc.NewStore(cfgDir),
		[]port.Collector{transcript.NewCollector(fileCache, transcript.WithEnv(env))},
		cache.NewCostLedger(cacheDir),
		cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute),
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)

	payload := []byte(`{"session_id":"s-t2","transcript_path":"` + filepath.ToSlash(txPath) + `","model":{"id":"claude-opus-4-6","display_name":"Opus 4.6"}}`)
	out, err := renderSvc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      payload,
		Env:           env,
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	plain := stripTestANSI(string(out))
	if !strings.Contains(plain, "(xhigh)") {
		t.Fatalf("Tier 2 transcript effort 'xhigh' failed to override Tier 3/4 fallback; got:\n%s", plain)
	}

	// Now Tier 2 appends an assistant turn explicitly setting perTurnEffort="off" while Tier 3 env is "low".
	// Tier 2 "off" MUST terminate fallback and hide any effort suffix!
	txLine2 := `{"type":"assistant","timestamp":"2026-12-13T10:01:00Z","message":{"role":"assistant","model":"claude-opus-4-6","perTurnEffort":"off","usage":{"input_tokens":1200}}}` + "\n"
	if err := os.WriteFile(txPath, []byte(txLine1+txLine2), 0o600); err != nil {
		t.Fatal(err)
	}
	out2, err := renderSvc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      payload,
		Env:           env,
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render 2 failed: %v", err)
	}
	plain2 := stripTestANSI(string(out2))
	if strings.Contains(plain2, "(xhigh)") || strings.Contains(plain2, "(low)") {
		t.Fatalf("Tier 2 'off' failed to suppress effort fallback; got:\n%s", plain2)
	}

	// Now Tier 2 appends a turn resetting perTurnEffort="auto" (EffortUnset) -> clears stale Tier 2 "off"
	// so Tier 3 ("low") becomes active again!
	txLine3 := `{"type":"assistant","timestamp":"2026-12-13T10:02:00Z","message":{"role":"assistant","model":"claude-opus-4-6","perTurnEffort":"auto","usage":{"input_tokens":1400}}}` + "\n"
	if err := os.WriteFile(txPath, []byte(txLine1+txLine2+txLine3), 0o600); err != nil {
		t.Fatal(err)
	}
	out3, err := renderSvc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      payload,
		Env:           env,
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render 3 failed: %v", err)
	}
	plain3 := stripTestANSI(string(out3))
	if !strings.Contains(plain3, "(low)") {
		t.Fatalf("Tier 2 'auto' reset should fall back to Tier 3 '(low)', got:\n%s", plain3)
	}
}

func TestReviewClaudeQuotaUsesInjectedClockAndStrictBaseURLHost(t *testing.T) {
	// 1. Strict ANTHROPIC_BASE_URL hostname check: proxy URL containing "api.anthropic.com" in path MUST be "api".
	norm := claude.NewNormalizer()
	st, err := norm.Normalize(
		[]byte(`{"model":{"id":"claude-sonnet-4-6","display_name":"Sonnet 4.6"}}`),
		map[string]string{"ANTHROPIC_BASE_URL": "https://proxy.evil.example/api.anthropic.com/v1"},
	)
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if st.BillingMode != "api" {
		t.Fatalf("expected BillingMode=api for spoofed path proxy URL, got %q", st.BillingMode)
	}

	// 2. Claude quotas MUST NOT stamp wall-clock time.Now() into QuotaObservedAtUnix,
	//    so injected RenderService clock works deterministically without age<0 / age>ttl rejection.
	fixedNow := time.Unix(1700000000, 0).UTC() // historical timestamp far from wall clock
	resetAt := fixedNow.Add(30 * time.Minute).Unix()
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	tr, _ := i18n.NewEmbedTranslator("")
	renderSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": norm},
		jsonc.NewStore(filepath.Join(tmp, "cfg")),
		nil,
		cache.NewCostLedger(cacheDir),
		quotaSnap,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	renderSvc.SetNowFn(func() time.Time { return fixedNow })

	payload := []byte(`{"model":{"id":"claude-sonnet-4-6","display_name":"Sonnet 4.6"},"rate_limits":{"five_hour":{"used_percentage":42,"resets_at":` + formatInt64(resetAt) + `}}}`)
	out, err := renderSvc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      payload,
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	plain := stripTestANSI(string(out))
	if !strings.Contains(plain, "42%") || !strings.Contains(plain, "30m") {
		t.Fatalf("expected Claude quota 42%% and 30m countdown under fixed clock, got:\n%s", plain)
	}
	if qs, ok := quotaSnap.LoadFresh("provider-anthropic", fixedNow.Add(1*time.Minute)); !ok || len(qs) == 0 {
		t.Fatalf("expected saved provider-anthropic snapshot fresh at fixedNow+1m, got ok=%v qs=%+v", ok, qs)
	}
}

func TestReviewAgyStopOmittedFullyIdleSubagentMutualExclusionAndTasksMerge(t *testing.T) {
	now := time.Unix(1797160000, 0)
	cacheDir := t.TempDir()
	hookStore := cache.NewHookEventStore(cacheDir)
	hookSvc := app.NewHookService(hookStore, func() time.Time { return now })

	// 1. Agy Stop with protojson-omitted fullyIdle (default false -> nil) MUST keep running tools.
	hookSvc.Handle(context.Background(), "agy", "pre-tool", []byte(`{"conversationId":"conv-omit","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"make"}}}`))
	hookSvc.Handle(context.Background(), "agy", "stop", []byte(`{"conversationId":"conv-omit"}`))
	stAgy, ok := hookStore.LoadFresh("agy", "conv-omit", now)
	if !ok || len(stAgy.ActiveTools) != 1 {
		t.Fatalf("Agy Stop with omitted fullyIdle wrongly cleared active tools: ok=%v st=%+v", ok, stAgy)
	}

	// 2. Agy invoke_subagent MUST classify as "agent" (AgentsCompleted++), NOT "tool" (ToolsCompleted==0).
	hookSvc.Handle(context.Background(), "agy", "pre-tool", []byte(`{"conversationId":"conv-agent","toolCall":{"id":"sa-1","name":"invoke_subagent","args":{"Role":"Reviewer"}}}`))
	hookSvc.Handle(context.Background(), "agy", "post-tool", []byte(`{"conversationId":"conv-agent","toolCall":{"id":"sa-1","name":"invoke_subagent","args":{"Role":"Reviewer"}}}`))
	stAgent, ok := hookStore.LoadFresh("agy", "conv-agent", now)
	if !ok || stAgent.ToolsCompleted != 0 || stAgent.AgentsCompleted != 1 {
		t.Fatalf("Agy invoke_subagent misclassified: ToolsCompleted=%d AgentsCompleted=%d (want 0, 1)", stAgent.ToolsCompleted, stAgent.AgentsCompleted)
	}

	// 3. Claude PostToolUse(Agent) + SubagentStop MUST keep ToolsCompleted==0 and AgentsCompleted==1 (no cross-category or double count).
	hookSvc.Handle(context.Background(), "claude", "pre-tool", []byte(`{"session_id":"cc-agent","tool_use_id":"tu-1","tool_name":"Agent","tool_input":{"description":"check"}}`))
	hookSvc.Handle(context.Background(), "claude", "subagent-start", []byte(`{"session_id":"cc-agent","agent_id":"ag-1","agent_type":"Explore"}`))
	hookSvc.Handle(context.Background(), "claude", "subagent-stop", []byte(`{"session_id":"cc-agent","agent_id":"ag-1","agent_type":"Explore"}`))
	hookSvc.Handle(context.Background(), "claude", "post-tool", []byte(`{"session_id":"cc-agent","tool_use_id":"tu-1","tool_name":"Agent"}`))
	stCC, ok := hookStore.LoadFresh("claude", "cc-agent", now)
	if !ok || stCC.ToolsCompleted != 0 || stCC.AgentsCompleted != 1 {
		t.Fatalf("Claude Agent hook double/cross counted: ToolsCompleted=%d AgentsCompleted=%d (want 0, 1)", stCC.ToolsCompleted, stCC.AgentsCompleted)
	}

	// 4. Agy stdin task_count=3 & artifact_count=2 MUST NOT be wiped when transcript also has TodoWrite tasks.
	tmp := t.TempDir()
	txPath := filepath.Join(tmp, "transcript.jsonl")
	txTodo := `{"type":"assistant","timestamp":"2026-12-13T10:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"td1","name":"TodoWrite","input":{"todos":[{"content":"step1","status":"in_progress"}]}}]}}` + "\n"
	if err := os.WriteFile(txPath, []byte(txTodo), 0o600); err != nil {
		t.Fatal(err)
	}
	snapStore := cache.NewSessionSnapshotStoreWithClock(filepath.Join(tmp, "cache"), func() time.Time { return now })
	cfgDirAgy := filepath.Join(tmp, "cfg")
	if err := os.MkdirAll(cfgDirAgy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDirAgy, "config.jsonc"), []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, _ := i18n.NewEmbedTranslator("")
	renderSvc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		jsonc.NewStore(cfgDirAgy),
		[]port.Collector{transcript.NewCollector(cache.NewFileCache(filepath.Join(tmp, "cache")))},
		cache.NewCostLedger(filepath.Join(tmp, "cache")),
		cache.NewQuotaSnapshotStore(filepath.Join(tmp, "cache"), 5*time.Minute),
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	renderSvc.SetSessionSnapshotStore(snapStore)
	renderSvc.SetNowFn(func() time.Time { return now })

	agyPayload := []byte(`{"conversation_id":"agy-bg","transcript_path":"` + filepath.ToSlash(txPath) + `","model":{"display_name":"Gemini 3 Pro"},"task_count":3,"artifact_count":2,"cost":{"subagent_usd":0.25}}`)
	if _, err := renderSvc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      agyPayload,
		WidthOverride: 140,
		CWD:           tmp,
	}); err != nil {
		t.Fatalf("Agy render failed: %v", err)
	}
	snap, ok := snapStore.LoadLatest("agy", "agy-bg")
	if !ok {
		t.Fatalf("missing saved Agy session snapshot")
	}
	if snap.State.Tasks == nil || snap.State.Tasks.Background != 3 || snap.State.Tasks.ArtifactCount != 2 {
		t.Fatalf("mergeCollectorResult wiped Agy Tasks.Background/ArtifactCount: got %+v", snap.State.Tasks)
	}
	if snap.State.Cost == nil || !snap.State.Cost.HasSession || snap.State.Cost.SessionUSD != 0.25 {
		t.Fatalf("Agy cost.subagent_usd not mapped: got %+v", snap.State.Cost)
	}
}

func formatInt64(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [24]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func stripTestANSI(s string) string {
	var out strings.Builder
	inEsc := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' {
			inEsc = true
			continue
		}
		if inEsc {
			if (s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z') {
				inEsc = false
			}
			continue
		}
		out.WriteByte(s[i])
	}
	return out.String()
}
