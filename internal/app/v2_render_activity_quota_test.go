package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type funcNormalizer struct {
	id    string
	width int
	fn    func(raw []byte, env map[string]string) hud.CanonicalState
}

func (f funcNormalizer) ID() string { return f.id }
func (f funcNormalizer) DetectWidth(_ []byte, _ map[string]string, _ int) int {
	if f.width > 0 {
		return f.width
	}
	return 120
}
func (f funcNormalizer) Normalize(raw []byte, env map[string]string) (hud.CanonicalState, error) {
	return f.fn(raw, env), nil
}

func TestQuotaFourHostMatrixAndObservedAtNoRedrawRenewal(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
	cacheDir := filepath.Join(tmp, "cache")
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	tr, _ := i18n.NewEmbedTranslator("")

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	// Custom Pi normalizer that carries QuotaObservedAtUnix & ResetAtUnix for redraw/renewal testing.
	var piObsUnix int64
	var piResetAtUnix int64
	var piHasQuota bool
	var piProvider string
	piStub := funcNormalizer{
		id: "pi",
		fn: func(_ []byte, _ map[string]string) hud.CanonicalState {
			st := hud.CanonicalState{
				HostID:      "pi",
				WidthBudget: 120,
				Model:       hud.ModelInfo{ID: "claude-sonnet-4", DisplayName: "Sonnet 4", Provider: piProvider},
				Workspace:   hud.WorkspaceInfo{CWD: tmp, ProjectName: "repo"},
			}
			if piHasQuota {
				st.QuotaObservedAtUnix = piObsUnix
				st.Quotas = []hud.QuotaBucket{{
					ID:          "5h",
					Label:       "5h",
					Ratio:       hud.MetricRatio{UsedPct: 62, HasPct: true},
					ResetAtUnix: piResetAtUnix,
					ResetInSec:  600,
				}}
			}
			return st
		},
	}

	// Provide verified non-BYOM transcripts for Agy subscription accounts A and B per phase-2 Agy !SawBYOM gate.
	agyTxA := filepath.Join(tmp, "agy-alice.jsonl")
	agyTxB := filepath.Join(tmp, "agy-bob.jsonl")
	nonBYOMLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-13T12:00:00Z","model":"gemini-2.5-pro","input_tokens":500,"output_tokens":100}` + "\n"
	if err := os.WriteFile(agyTxA, []byte(nonBYOMLine), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agyTxB, []byte(nonBYOMLine), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{
			"agy":    agy.NewNormalizer(),
			"claude": claude.NewNormalizer(),
			"codex":  codex.NewNormalizer(),
			"pi":     piStub,
		},
		cfgStore,
		[]port.Collector{transcript.NewCollector(cache.NewFileCache(cacheDir), transcript.WithNowFn(func() time.Time { return now }))},
		nil,
		quotaSnap,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNowFn(func() time.Time { return now })

	ctx := context.Background()

	// 1. Agy account A (alice@example.com) subscription with verified non-BYOM transcript writes 35% to agy-<hashA>.
	agyA, _ := json.Marshal(map[string]any{
		"email":           "alice@example.com",
		"plan_tier":       "PRO",
		"transcript_path": agyTxA,
		"model":           map[string]any{"id": "gemini-2.5-pro", "display_name": "Gemini 2.5 Pro"},
		"quota":           map[string]any{"gemini-5h": map[string]any{"remaining_fraction": 0.65}},
	})
	outA, err := svc.Render(ctx, port.RenderRequest{HostID: "agy", RawStdin: agyA, WidthOverride: 120, CWD: tmp})
	if err != nil {
		t.Fatalf("agy account A render failed: %v", err)
	}
	if !strings.Contains(stripAnsiRe.ReplaceAllString(string(outA), ""), "35%") {
		t.Fatalf("expected agy account A 35%%, got:\n%s", stripAnsiRe.ReplaceAllString(string(outA), ""))
	}

	// 2. Agy account B (bob@example.com) subscription with verified non-BYOM transcript writes 80% to agy-<hashB>, isolated from A.
	agyB, _ := json.Marshal(map[string]any{
		"email":           "bob@example.com",
		"plan_tier":       "PRO",
		"transcript_path": agyTxB,
		"model":           map[string]any{"id": "gemini-2.5-pro", "display_name": "Gemini 2.5 Pro"},
		"quota":           map[string]any{"gemini-5h": map[string]any{"remaining_fraction": 0.20}},
	})
	_, err = svc.Render(ctx, port.RenderRequest{HostID: "agy", RawStdin: agyB, WidthOverride: 120, CWD: tmp})
	if err != nil {
		t.Fatalf("agy account B render failed: %v", err)
	}

	// Account A without inline quota (still subscription via plan_tier + verified non-BYOM transcript) reads A's 35%, NOT B's 80%.
	agyANoQuota, _ := json.Marshal(map[string]any{
		"email":           "alice@example.com",
		"plan_tier":       "PRO",
		"transcript_path": agyTxA,
		"model":           map[string]any{"id": "gemini-2.5-pro", "display_name": "Gemini 2.5 Pro"},
	})
	outA2, err := svc.Render(ctx, port.RenderRequest{HostID: "agy", RawStdin: agyANoQuota, WidthOverride: 120, CWD: tmp})
	if err != nil {
		t.Fatalf("agy account A reload failed: %v", err)
	}
	plainA2 := stripAnsiRe.ReplaceAllString(string(outA2), "")
	if !strings.Contains(plainA2, "35%") || strings.Contains(plainA2, "80%") {
		t.Fatalf("expected agy account A to read 35%% without leaking account B 80%%, got:\n%s", plainA2)
	}

	// 3. Agy strong API signal (route_tag=byom) WITH inline subscription quota MUST clear in-memory buckets and forbid read/write.
	agyAPI := []byte(`{
		"email": "alice@example.com",
		"model": {"id": "gemini-2.5-pro", "display_name": "Gemini BYOM", "route_tag": "byom"},
		"quota": {"gemini-5h": {"remaining_fraction": 0.10}}
	}`)
	outAPI, err := svc.Render(ctx, port.RenderRequest{HostID: "agy", RawStdin: agyAPI, WidthOverride: 120, CWD: tmp})
	if err != nil {
		t.Fatalf("agy api render failed: %v", err)
	}
	plainAPI := stripAnsiRe.ReplaceAllString(string(outAPI), "")
	if strings.Contains(plainAPI, "90%") || strings.Contains(plainAPI, "35%") {
		t.Fatalf("agy strong API/BYOM MUST clear inline quota and forbid borrowing, got:\n%s", plainAPI)
	}

	// 4. Agy unknown billing mode (no plan_tier, no quota, no api tag) MUST NOT borrow account A's snapshot.
	agyUnknown := []byte(`{
		"email": "alice@example.com",
		"model": {"id": "gemini-2.5-pro", "display_name": "Gemini Unknown"}
	}`)
	outUnk, err := svc.Render(ctx, port.RenderRequest{HostID: "agy", RawStdin: agyUnknown, WidthOverride: 120, CWD: tmp})
	if err != nil {
		t.Fatalf("agy unknown render failed: %v", err)
	}
	if strings.Contains(stripAnsiRe.ReplaceAllString(string(outUnk), ""), "35%") {
		t.Fatalf("agy unknown billing mode MUST NOT borrow subscription snapshot:\n%s", stripAnsiRe.ReplaceAllString(string(outUnk), ""))
	}

	// 5. Claude <-> Pi and Codex <-> Pi official provider sharing preserved.
	_, err = svc.Render(ctx, port.RenderRequest{
		HostID:        "codex",
		RawStdin:      []byte(`{"account":{"rate_limits":[{"limit_id":"codex","primary_limit":{"used_percent":44,"window_minutes":300}}]},"thread":{"id":"t1","model":{"id":"gpt-5.4","display_name":"GPT-5.4","provider":"openai"},"workspace":{"cwd":"` + filepath.ToSlash(tmp) + `"}}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("codex render failed: %v", err)
	}
	piHasQuota = false
	piProvider = "openai"
	outPiOpenAI, err := svc.Render(ctx, port.RenderRequest{HostID: "pi", WidthOverride: 120, CWD: tmp})
	if err != nil {
		t.Fatalf("pi openai render failed: %v", err)
	}
	if !strings.Contains(stripAnsiRe.ReplaceAllString(string(outPiOpenAI), ""), "44%") {
		t.Fatalf("pi openai MUST inherit codex provider-openai 44%%, got:\n%s", stripAnsiRe.ReplaceAllString(string(outPiOpenAI), ""))
	}

	// 6. Pi redraw echo vs real second identical response with ObservedAtUnix & dynamic ResetInSec.
	t0 := now
	piProvider = "anthropic"
	piHasQuota = true
	piObsUnix = t0.Unix()
	piResetAtUnix = t0.Unix() + 600 // reset-after 600s

	// T=0s: initial real observation -> stored in provider-anthropic.
	if _, err := svc.Render(ctx, port.RenderRequest{HostID: "pi", WidthOverride: 120, CWD: tmp}); err != nil {
		t.Fatalf("pi t0 render failed: %v", err)
	}
	// T=120s: UI redraw echoing same ObservedAtUnix=t0 -> ResetInSec dynamically decrements to 480s (8m).
	now = t0.Add(120 * time.Second)
	if _, err := svc.Render(ctx, port.RenderRequest{HostID: "pi", WidthOverride: 120, CWD: tmp}); err != nil {
		t.Fatalf("pi t120 redraw failed: %v", err)
	}
	loaded120, ok := quotaSnap.LoadFresh("provider-anthropic", now)
	if !ok || len(loaded120) != 1 || loaded120[0].ResetInSec != 480 {
		t.Fatalf("at T=120s expected fresh quota with ResetInSec=480, got ok=%v buckets=%+v", ok, loaded120)
	}

	// T=360s (6 min after t0): UI redraw echoing same ObservedAtUnix=t0 -> MUST NOT renew; MUST be expired!
	now = t0.Add(360 * time.Second)
	outExpired, err := svc.Render(ctx, port.RenderRequest{HostID: "pi", WidthOverride: 120, CWD: tmp})
	if err != nil {
		t.Fatalf("pi t360 redraw failed: %v", err)
	}
	if strings.Contains(stripAnsiRe.ReplaceAllString(string(outExpired), ""), "62%") {
		t.Fatalf("UI redraw at T=360s with stale ObservedAtUnix=T0 MUST NOT render expired 62%% quota:\n%s", stripAnsiRe.ReplaceAllString(string(outExpired), ""))
	}
	if _, ok := quotaSnap.LoadFresh("provider-anthropic", now); ok {
		t.Fatalf("UI redraw echo at T=360s MUST NOT renew provider-anthropic TTL")
	}

	// Scenario B: real second identical API response at T=240s with updated ObservedAtUnix=T240 and ResetAtUnix=T240+600.
	t240 := t0.Add(240 * time.Second)
	now = t240
	piObsUnix = t240.Unix()
	piResetAtUnix = t240.Unix() + 600
	if _, err := svc.Render(ctx, port.RenderRequest{HostID: "pi", WidthOverride: 120, CWD: tmp}); err != nil {
		t.Fatalf("pi t240 real response render failed: %v", err)
	}
	// At T=360s (120s after T240): MUST still be fresh with ResetInSec == 480!
	now = t0.Add(360 * time.Second)
	loadedRenewed, ok := quotaSnap.LoadFresh("provider-anthropic", now)
	if !ok || len(loadedRenewed) != 1 || loadedRenewed[0].ResetInSec != 480 {
		t.Fatalf("after real T=240s renewal, T=360s expected fresh ResetInSec=480, got ok=%v buckets=%+v", ok, loadedRenewed)
	}
}

func TestActivityMergeWatermarkOver256NoDoubleCountAndAgyHookAuthoritative(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	hookStore := cache.NewHookEventStore(cacheDir)
	tr, _ := i18n.NewEmbedTranslator("")

	now := time.Unix(300, 0).UTC() // 300_000 ms

	// Case 1: Claude transcript has 257 completed tools (recent 256 SeenCompletedIDs: "2".."257", LastTs=200_000ms),
	// Hook sidecar still has evicted old ID "1" at CompletedAtMs=100_000ms (<= 200_000 - 5000).
	// Merged count MUST be exact 257 (NOT 258).
	seen256 := make([]string, 0, 256)
	for i := 2; i <= 257; i++ {
		seen256 = append(seen256, fmt.Sprintf("id-%d", i))
	}
	if err := hookStore.Apply(port.HookEvent{
		HostID:          "claude",
		SessionID:       "s-257",
		Event:           "post-tool",
		TimestampUnixMs: 100_000,
		ToolID:          "id-1",
		ToolName:        "Read",
		Category:        "tool",
	}, time.UnixMilli(100_000)); err != nil {
		t.Fatalf("hook Apply id-1: %v", err)
	}

	var transcriptCalls atomic.Int32
	trCol := countingCollector{
		name:       "transcript",
		requiredBy: []string{"tools"},
		calls:      &transcriptCalls,
		onCollect: func(st *hud.CanonicalState) {
			st.Activity = &hud.ActivitySummary{
				ToolsCompleted:     257,
				TranscriptLastTsMs: 200_000,
				TranscriptSeenIDs:  seen256,
			}
		},
	}

	prof, _ := config.PresetProfile("full")
	svc := app.NewRenderService(
		map[string]port.HostNormalizer{
			"claude": claude.NewNormalizer(),
			"agy":    agy.NewNormalizer(),
		},
		staticConfigStore{profile: prof},
		[]port.Collector{trCol},
		nil,
		nil,
		layout.NewBuilder(tr),
		plainCaptureEmitter{},
		tr,
	)
	svc.SetHookEventStore(hookStore)
	svc.SetNowFn(func() time.Time { return now })

	out257, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      []byte(`{"session_id":"s-257","model":{"display_name":"Opus 4.6"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("render 257 failed: %v", err)
	}
	if !strings.Contains(string(out257), "tools×257") {
		t.Fatalf("expected exact tools×257 (no double count of evicted id-1), got:\n%s", string(out257))
	}

	// Case 2: Partial overlap: transcript has 1..10 (LastTs=110_000ms), Hook has 9..12 (at 109k,110k,111k,112k) -> exact 12.
	for i := 9; i <= 12; i++ {
		ts := int64(100_000 + i*1000)
		if err := hookStore.Apply(port.HookEvent{
			HostID:          "claude",
			SessionID:       "s-overlap",
			Event:           "post-tool",
			TimestampUnixMs: ts,
			ToolID:          fmt.Sprintf("ov-%d", i),
			ToolName:        "Bash",
			Category:        "tool",
		}, time.UnixMilli(ts)); err != nil {
			t.Fatal(err)
		}
	}
	seen10 := make([]string, 0, 10)
	for i := 1; i <= 10; i++ {
		seen10 = append(seen10, fmt.Sprintf("ov-%d", i))
	}
	trOverlap := countingCollector{
		name:       "transcript",
		requiredBy: []string{"tools"},
		calls:      &transcriptCalls,
		onCollect: func(st *hud.CanonicalState) {
			st.Activity = &hud.ActivitySummary{
				ToolsCompleted:     10,
				TranscriptLastTsMs: 110_000,
				TranscriptSeenIDs:  seen10,
			}
		},
	}
	svcOverlap := app.NewRenderService(
		map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
		staticConfigStore{profile: prof},
		[]port.Collector{trOverlap},
		nil,
		nil,
		layout.NewBuilder(tr),
		plainCaptureEmitter{},
		tr,
	)
	svcOverlap.SetHookEventStore(hookStore)
	svcOverlap.SetNowFn(func() time.Time { return now })

	out12, err := svcOverlap.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      []byte(`{"session_id":"s-overlap","model":{"display_name":"Opus 4.6"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("render overlap failed: %v", err)
	}
	if !strings.Contains(string(out12), "tools×12") {
		t.Fatalf("expected exact tools×12 for overlap 1..10 + 9..12, got:\n%s", string(out12))
	}

	// Case 3: Agy with active Hook sidecar MUST treat Hook as single authoritative source (ignoring transcript count=99).
	for i := 1; i <= 3; i++ {
		ts := int64(299_000 + i*100)
		if err := hookStore.Apply(port.HookEvent{
			HostID:          "agy",
			SessionID:       "agy-auth",
			Event:           "post-tool",
			TimestampUnixMs: ts,
			ToolID:          fmt.Sprintf("call-%d", i),
			ToolName:        "run_command",
			Category:        "tool",
		}, time.UnixMilli(ts)); err != nil {
			t.Fatal(err)
		}
	}
	trAgy := countingCollector{
		name:       "transcript",
		requiredBy: []string{"tools"},
		calls:      &transcriptCalls,
		onCollect: func(st *hud.CanonicalState) {
			st.Activity = &hud.ActivitySummary{
				ToolsCompleted:     99,
				TranscriptLastTsMs: 299_000,
			}
		},
	}
	svcAgy := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: prof},
		[]port.Collector{trAgy},
		nil,
		nil,
		layout.NewBuilder(tr),
		plainCaptureEmitter{},
		tr,
	)
	svcAgy.SetHookEventStore(hookStore)
	svcAgy.SetNowFn(func() time.Time { return now })

	outAgy, err := svcAgy.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      []byte(`{"conversation_id":"agy-auth","model":{"display_name":"Gemini 4"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("render agy authoritative failed: %v", err)
	}
	if !strings.Contains(string(outAgy), "tools×3") || strings.Contains(string(outAgy), "tools×99") {
		t.Fatalf("expected Agy Hook single authoritative tools×3 (not transcript 99), got:\n%s", string(outAgy))
	}
}

func TestFiveSecondTransientExpiryCountersAndSubagentChip(t *testing.T) {
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Configure 3 MCP servers in workspace .mcp.json so renderMCP shows mcp:3 once transient error clears.
	if err := os.WriteFile(filepath.Join(wsDir, ".mcp.json"), []byte(`{"mcpServers":{"a":{"command":"x"},"b":{"command":"x"},"c":{"command":"x"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Transcript completing Bash, mcp__codegraph__find (with error), and subagent "research" at T=100s (1970-01-01T00:01:40Z = 100000ms).
	tp := filepath.Join(tmp, "sess.jsonl")
	lines := strings.Join([]string{
		`{"type":"assistant","timestamp":"1970-01-01T00:01:39Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test"}},{"type":"tool_use","id":"t2","name":"mcp__codegraph__find","input":{"query":"foo"}},{"type":"tool_use","id":"t3","name":"Agent","input":{"role":"research"}}]}}`,
		`{"type":"user","timestamp":"1970-01-01T00:01:40Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":false},{"type":"tool_result","tool_use_id":"t2","is_error":true},{"type":"tool_result","tool_use_id":"t3","is_error":false}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(tp, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	fileCache := cache.NewFileCache(filepath.Join(tmp, "cache"))
	now := time.Unix(103, 0).UTC() // T=103s (103000ms)
	tr, _ := i18n.NewEmbedTranslator("")

	prof, _ := config.PresetProfile("full")
	ret5 := 5
	prof.Behavior.ActivityRetentionSec = &ret5

	buildSvc := func(p config.Profile) *app.RenderService {
		svc := app.NewRenderService(
			map[string]port.HostNormalizer{"claude": claude.NewNormalizer()},
			staticConfigStore{profile: p},
			[]port.Collector{
				transcript.NewCollector(fileCache, transcript.WithNowFn(func() time.Time { return now })),
				workspace.NewCollector(fileCache),
			},
			nil,
			nil,
			layout.NewBuilder(tr),
			plainCaptureEmitter{},
			tr,
		)
		svc.SetNowFn(func() time.Time { return now })
		return svc
	}

	stdin, _ := json.Marshal(map[string]any{
		"session_id":      "s-5s",
		"cwd":             wsDir,
		"transcript_path": tp,
		"model":           map[string]any{"id": "claude-opus-4-6", "display_name": "Opus 4.6"},
	})

	// 1. T=103s (within 5s retention): MUST show all 3 chips + counters + NextActivityExpiryUnixMs == 105000.
	svc := buildSvc(prof)
	res103, err := svc.RenderWithMeta(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      stdin,
		WidthOverride: 160,
		CWD:           wsDir,
	})
	if err != nil {
		t.Fatalf("RenderWithMeta T=103s failed: %v", err)
	}
	out103 := string(res103.Output)
	for _, want := range []string{"✓ Bash", "⚠ mcp:codegraph", "✓ agent:research", "tools×1", "mcp×1", "agents×1"} {
		if !strings.Contains(out103, want) {
			t.Fatalf("T=103s output missing %q, got:\n%s", want, out103)
		}
	}
	if res103.NextActivityExpiryUnixMs != 105000 {
		t.Fatalf("T=103s NextActivityExpiryUnixMs = %d, want 105000", res103.NextActivityExpiryUnixMs)
	}

	// 2. T=106s (past 5s retention): transient chips cleared, counters remain, renderMCP recovers to used named mcp:codegraph (no err badge), NextActivityExpiryUnixMs == 0.
	now = time.Unix(106, 0).UTC()
	res106, err := svc.RenderWithMeta(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      stdin,
		WidthOverride: 160,
		CWD:           wsDir,
	})
	if err != nil {
		t.Fatalf("RenderWithMeta T=106s failed: %v", err)
	}
	out106 := string(res106.Output)
	for _, forbid := range []string{"✓ Bash", "⚠ mcp:codegraph", "✓ agent:research", "mcp:1 err"} {
		if strings.Contains(out106, forbid) {
			t.Fatalf("T=106s expired output MUST NOT contain %q, got:\n%s", forbid, out106)
		}
	}
	for _, want := range []string{"tools×1", "mcp×1", "agents×1", "mcp:codegraph"} {
		if !strings.Contains(out106, want) {
			t.Fatalf("T=106s output missing %q, got:\n%s", want, out106)
		}
	}
	if res106.NextActivityExpiryUnixMs != 0 {
		t.Fatalf("T=106s NextActivityExpiryUnixMs = %d, want 0", res106.NextActivityExpiryUnixMs)
	}

	// 2b. Fallback count-only subcase: when host reports ServerCount=3 without names, renderMCP falls back to mcp:3.
	t.Run("count_only_fallback_when_no_names", func(t *testing.T) {
		countDir := t.TempDir()
		svcPi := app.NewRenderService(
			map[string]port.HostNormalizer{"pi": pi.NewNormalizer()},
			staticConfigStore{profile: prof},
			nil,
			nil,
			nil,
			layout.NewBuilder(tr),
			plainCaptureEmitter{},
			tr,
		)
		svcPi.SetNowFn(func() time.Time { return time.Unix(106, 0).UTC() })
		piIn := []byte(`{"session_id":"pi-cnt","model":{"display_name":"Sonnet 4.5"},"mcp":{"server_count":3}}`)
		resPi, pErr := svcPi.RenderWithMeta(context.Background(), port.RenderRequest{
			HostID:        "pi",
			RawStdin:      piIn,
			WidthOverride: 160,
			CWD:           countDir,
		})
		if pErr != nil {
			t.Fatalf("RenderWithMeta count fallback failed: %v", pErr)
		}
		if !strings.Contains(string(resPi.Output), "mcp:3") {
			t.Fatalf("expected mcp:3 fallback without names, got:\n%s", string(resPi.Output))
		}
	})

	// 3. activityRetentionSec=0 at T=100s -> immediately cleared!
	now = time.Unix(100, 0).UTC()
	prof0 := config.CloneProfile(prof)
	ret0 := 0
	prof0.Behavior.ActivityRetentionSec = &ret0
	svc0 := buildSvc(prof0)
	res0, err := svc0.RenderWithMeta(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      stdin,
		WidthOverride: 160,
		CWD:           wsDir,
	})
	if err != nil {
		t.Fatalf("RenderWithMeta retention=0 failed: %v", err)
	}
	out0 := string(res0.Output)
	for _, forbid := range []string{"✓ Bash", "⚠ mcp:codegraph", "✓ agent:research"} {
		if strings.Contains(out0, forbid) {
			t.Fatalf("retention=0 MUST clear chip %q immediately at T=100s, got:\n%s", forbid, out0)
		}
	}
	if !strings.Contains(out0, "tools×1") || res0.NextActivityExpiryUnixMs != 0 {
		t.Fatalf("retention=0 expected counters retained and NextActivityExpiryUnixMs=0, got expiry=%d out:\n%s", res0.NextActivityExpiryUnixMs, out0)
	}
}

func TestConditionalTranscriptBackfillRespectsNarrowPruning(t *testing.T) {
	tmp := t.TempDir()
	homeDir := filepath.Join(tmp, "home")
	agyCfgDir := filepath.Join(homeDir, ".gemini", "antigravity-cli")
	agyLogsDir := filepath.Join(agyCfgDir, "brain", "conv-ctx", ".system_generated", "logs")
	if err := os.MkdirAll(agyLogsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agyTP := filepath.Join(agyLogsDir, "transcript.jsonl")
	if err := os.WriteFile(agyTP, []byte(`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-13T10:00:00Z","model":"gemini-2.5-pro","input_tokens":40201,"output_tokens":500}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Minimal narrow preset that hides ALL transcript.RequiredBy() segments (only status/model/context visible!).
	// Explicitly set physical budgetMode to test physical 1M transcript backfill without Agy DB.
	narrowProf, _ := config.PresetProfile("minimal")
	narrowProf.Context.BudgetMode = "physical"
	narrowProf.Layout.Rows = []config.RowSpec{
		{Left: []string{"model", "context"}},
	}
	narrowProf.ExplicitWideRows = true
	narrowProf.Layout.Narrow = config.NarrowSpec{
		Breakpoint:   100,
		HideSegments: []string{"git", "tools", "tokens", "speed", "cache", "duration", "agents", "tasks", "mcp", "session"},
	}

	fileCache := cache.NewFileCache(filepath.Join(tmp, "cache"))
	snapStore := cache.NewSessionSnapshotStore(filepath.Join(tmp, "cache"))
	trCol := transcript.NewCollector(fileCache, transcript.WithEnv(map[string]string{
		"HOME": homeDir,
	}))
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{
			"agy":    agy.NewNormalizer(),
			"claude": claude.NewNormalizer(),
		},
		staticConfigStore{profile: narrowProf},
		[]port.Collector{trCol},
		nil,
		nil,
		layout.NewBuilder(tr),
		plainCaptureEmitter{},
		tr,
	)
	svc.SetSessionSnapshotStore(snapStore)

	// 1. Agy missing Used (Used=0, Limit=0) with session_id="conv-ctx" -> conditionally triggers transcript backfill!
	outMissingUsed, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      []byte(`{"session_id":"conv-ctx","model":{"id":"gemini-2.5-pro","display_name":"Gemini 2.5 Pro"}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("agy missing Used render failed: %v", err)
	}
	if !strings.Contains(string(outMissingUsed), "4%") || !strings.Contains(string(outMissingUsed), "1M") {
		t.Fatalf("expected Agy missing Used backfill to render 4%% / 1M, got:\n%s", string(outMissingUsed))
	}
	snapUsed, ok := snapStore.LoadLatest("agy", "conv-ctx")
	if !ok || snapUsed.State.Context.Used != 40201 || snapUsed.State.Context.Limit != 1_000_000 || snapUsed.State.Context.UsedPct != 4.0 {
		t.Fatalf("expected backfilled Context Used=40201 Limit=1000000 UsedPct=4.0, got ok=%v ctx=%+v", ok, snapUsed.State.Context)
	}

	// 2. Agy has Used=40201 but Limit=0 -> conditionally backfills 1000000 and 4.0%!
	outMissingLimit, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      []byte(`{"session_id":"conv-ctx-lim","model":{"id":"gemini-2.5-pro","display_name":"Gemini 2.5 Pro"},"context":{"used_tokens":40201}}`),
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("agy missing Limit render failed: %v", err)
	}
	if !strings.Contains(string(outMissingLimit), "4%") || !strings.Contains(string(outMissingLimit), "1M") {
		t.Fatalf("expected Agy Used=40201 Limit=0 backfill to render 4%% / 1M, got:\n%s", string(outMissingLimit))
	}
	snapLim, ok := snapStore.LoadLatest("agy", "conv-ctx-lim")
	if !ok || snapLim.State.Context.Used != 40201 || snapLim.State.Context.Limit != 1_000_000 || snapLim.State.Context.UsedPct != 4.0 {
		t.Fatalf("expected Limit=0 backfill Context Used=40201 Limit=1000000 UsedPct=4.0, got ok=%v ctx=%+v", ok, snapLim.State.Context)
	}

	// 3. Claude wide screen (width=120 >= 100) missing effort with transcript_path -> conditionally triggers Tier 2 backfill!
	claudeTP := filepath.Join(tmp, "claude-effort.jsonl")
	if err := os.WriteFile(claudeTP, []byte(`{"type":"assistant","timestamp":"2026-12-13T10:00:00Z","message":{"role":"assistant","model":"claude-opus-4-6","perTurnEffort":"xhigh","content":[]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	claudeStdin, _ := json.Marshal(map[string]any{
		"session_id":      "c-wide",
		"transcript_path": claudeTP,
		"model":           map[string]any{"id": "claude-opus-4-6", "display_name": "Opus 4.6"},
	})
	outClaudeWide, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "claude",
		RawStdin:      claudeStdin,
		WidthOverride: 120,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("claude wide effort backfill failed: %v", err)
	}
	if !strings.Contains(string(outClaudeWide), "(xhigh)") {
		t.Fatalf("expected Claude wide screen to conditionally backfill (xhigh) from transcript, got:\n%s", string(outClaudeWide))
	}

	// 4. Narrow screen hiding detail segments with complete context -> ZERO external collector calls!
	var gitCalls, trCalls atomic.Int32
	svcPrune := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		staticConfigStore{profile: narrowProf},
		[]port.Collector{
			countingCollector{name: "git", requiredBy: []string{"git"}, calls: &gitCalls},
			countingCollector{name: "transcript", requiredBy: trCol.RequiredBy(), calls: &trCalls},
		},
		nil,
		nil,
		layout.NewBuilder(tr),
		plainCaptureEmitter{},
		tr,
	)
	_, err = svcPrune.Render(context.Background(), port.RenderRequest{
		HostID:        "agy",
		RawStdin:      []byte(`{"session_id":"conv-ctx","model":{"id":"gemini-2.5-pro","display_name":"Gemini"},"context":{"used_tokens":50000,"max_tokens":1000000,"used_percentage":5}}`),
		WidthOverride: 80,
		CWD:           tmp,
	})
	if err != nil {
		t.Fatalf("narrow complete context render failed: %v", err)
	}
	if gitCalls.Load() != 0 || trCalls.Load() != 0 {
		t.Fatalf("expected 0 external collector calls when narrow & context complete, got git=%d transcript=%d", gitCalls.Load(), trCalls.Load())
	}
}

func TestInspectRedactsTargetsAndHidesInternalAccountEmailHash(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	sessionSnap := cache.NewSessionSnapshotStoreWithClock(cacheDir, func() time.Time { return now })
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	ledger := cache.NewCostLedger(cacheDir)

	emailHash := "a1b2c3d4e5f67890abcdef1234567890"
	rawScope := hud.QuotaScopeKey("agy", "", "gemini-2.5-pro", "subscription", emailHash) // agy-a1b2c3d4e5f6
	if err := quotaSnap.SaveObserved(rawScope, []hud.QuotaBucket{{
		ID:    "gemini-5h",
		Label: "gemini-5h",
		Ratio: hud.MetricRatio{UsedPct: 25, HasPct: true},
	}}, now, now); err != nil {
		t.Fatalf("SaveObserved failed: %v", err)
	}

	if err := sessionSnap.SaveIfChanged(port.SessionSnapshot{
		HostID:         "agy",
		SessionID:      "sess-sec",
		CapturedAtUnix: now.Unix(),
		CWD:            tmp,
		State: hud.CanonicalState{
			HostID: "agy",
			Model:  hud.ModelInfo{DisplayName: "Gemini 4"},
			Tools: []hud.ToolChip{{
				Name:    "Bash",
				Target:  "curl -H 'Authorization: Bearer sk-secret999' dev@example.com",
				Running: false,
			}},
			Session: &hud.SessionMeta{
				Title:            "Debug dev@example.com with Bearer sk-secret999",
				AccountEmailHash: emailHash,
			},
		},
	}, now); err != nil {
		t.Fatalf("SaveIfChanged failed: %v", err)
	}

	inspectSvc := app.NewInspectService(sessionSnap, nil, ledger, quotaSnap)
	inspectSvc.SetNowFn(func() time.Time { return now })
	report, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{HostID: "agy", SessionID: "sess-sec", CWD: tmp})
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}

	tr, _ := i18n.NewEmbedTranslator("")
	plain := tui.FormatInspectPlain(report, tr, "en")
	repJSON, _ := json.Marshal(report)
	combined := plain + "\n" + string(repJSON)

	for _, secret := range []string{"Bearer", "sk-secret999", "dev@example.com", "a1b2c3d4e5f6", rawScope} {
		if strings.Contains(combined, secret) {
			t.Fatalf("Inspect output/JSON leaked forbidden secret %q:\nPLAIN:\n%s\nJSON:\n%s", secret, plain, string(repJSON))
		}
	}
	if !strings.Contains(plain, "agy (account)") {
		t.Fatalf("expected Inspect plain output to mask account quota scope as 'agy (account)', got:\n%s", plain)
	}
}
