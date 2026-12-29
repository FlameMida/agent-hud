package pi_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
)

func TestPiNormalizerRateLimitFamiliesAndRetryAfter(t *testing.T) {
	norm := pi.NewNormalizer()
	futureEpoch := time.Now().Add(90 * time.Minute).Unix()

	t.Run("Anthropic unified 0..1 scale maps 1 to 100pct and 0.35 to 35pct", func(t *testing.T) {
		raw := []byte(fmt.Sprintf(`{
			"model": {"provider": "anthropic", "id": "claude-sonnet-4-5", "display_name": "Claude Sonnet 4.5"},
			"rate_limit_status": 200,
			"rate_limit_headers": {
				"anthropic-ratelimit-unified-5h-utilization": "1",
				"anthropic-ratelimit-unified-5h-reset": "%d",
				"anthropic-ratelimit-unified-7d-utilization": "0.35"
			}
		}`, futureEpoch))

		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("Normalize returned error: %v", err)
		}
		if st.Model.Provider != "anthropic" {
			t.Fatalf("Model.Provider = %q, want anthropic", st.Model.Provider)
		}
		if len(st.Quotas) != 2 {
			t.Fatalf("len(Quotas) = %d, want 2 (%+v)", len(st.Quotas), st.Quotas)
		}
		if st.Quotas[0].ID != "5h" || st.Quotas[0].Ratio.UsedPct != 100 {
			t.Fatalf("Quotas[0] = %+v, want ID=5h UsedPct=100", st.Quotas[0])
		}
		if st.Quotas[0].ResetInSec <= 0 {
			t.Fatalf("Quotas[0].ResetInSec = %d, want > 0", st.Quotas[0].ResetInSec)
		}
		if st.Quotas[1].ID != "7d" || st.Quotas[1].Ratio.UsedPct != 35 {
			t.Fatalf("Quotas[1] = %+v, want ID=7d UsedPct=35", st.Quotas[1])
		}
	})

	t.Run("Codex 0..100 percent scale maps 1 to 1pct", func(t *testing.T) {
		raw := []byte(`{
			"model": {"provider": "openai-codex", "id": "gpt-5.4"},
			"rate_limit_status": 200,
			"rate_limit_headers": {
				"x-codex-primary-used-percent": "1",
				"x-codex-primary-reset-after-seconds": "600",
				"x-codex-secondary-used-percent": "42.5"
			}
		}`)

		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("Normalize returned error: %v", err)
		}
		if len(st.Quotas) != 2 {
			t.Fatalf("len(Quotas) = %d, want 2 (%+v)", len(st.Quotas), st.Quotas)
		}
		if st.Quotas[0].ID != "5h" || st.Quotas[0].Ratio.UsedPct != 1 || st.Quotas[0].ResetInSec != 600 {
			t.Fatalf("Quotas[0] = %+v, want ID=5h UsedPct=1 ResetInSec=600", st.Quotas[0])
		}
		if st.Quotas[1].ID != "7d" || st.Quotas[1].Ratio.UsedPct != 42.5 {
			t.Fatalf("Quotas[1] = %+v, want ID=7d UsedPct=42.5", st.Quotas[1])
		}
	})

	t.Run("HTTP 429 retry-after synthesizes 100pct limit bucket while HTTP 200 retry-after does not", func(t *testing.T) {
		raw429 := []byte(`{
			"model": {"provider": "openai", "id": "gpt-5"},
			"rate_limit_status": 429,
			"rate_limit_headers": {"retry-after": "120"}
		}`)
		st429, err := norm.Normalize(raw429, nil)
		if err != nil {
			t.Fatalf("Normalize 429 error: %v", err)
		}
		if len(st429.Quotas) != 1 || st429.Quotas[0].ID != "limit" || st429.Quotas[0].Ratio.UsedPct != 100 || st429.Quotas[0].ResetInSec != 120 {
			t.Fatalf("st429.Quotas = %+v, want single limit 100pct ResetInSec=120", st429.Quotas)
		}

		raw200 := []byte(`{
			"model": {"provider": "openai", "id": "gpt-5"},
			"rate_limit_status": 200,
			"rate_limit_headers": {"retry-after": "120"}
		}`)
		st200, err := norm.Normalize(raw200, nil)
		if err != nil {
			t.Fatalf("Normalize 200 error: %v", err)
		}
		if len(st200.Quotas) != 0 {
			t.Fatalf("st200.Quotas = %+v, want empty for status 200", st200.Quotas)
		}
	})

	t.Run("Generic x-ratelimit remaining and limit computes used percentage and duration reset", func(t *testing.T) {
		raw := []byte(`{
			"model": {"provider": "openai", "id": "gpt-5"},
			"rate_limit_status": 200,
			"rate_limit_headers": {
				"x-ratelimit-limit-requests": "100",
				"x-ratelimit-remaining-requests": "25",
				"x-ratelimit-reset-requests": "1m30s"
			}
		}`)
		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("Normalize generic ratelimit error: %v", err)
		}
		if len(st.Quotas) != 1 || st.Quotas[0].ID != "req" || st.Quotas[0].Ratio.UsedPct != 75 || st.Quotas[0].ResetInSec != 90 {
			t.Fatalf("st.Quotas = %+v, want req 75pct ResetInSec=90", st.Quotas)
		}
	})
}

func TestPiNormalizerSessionStateAndGracefulDegradation(t *testing.T) {
	norm := pi.NewNormalizer()

	raw := []byte(`{
		"session_id": "pi-sess-42",
		"session_name": "Refactor IPC",
		"cwd": "/workspace/agent-hud",
		"terminal_width": 110,
		"host_version": "1.8.0",
		"status": {"state": "working", "pending_confirmations": 0, "active_thinking": true},
		"model": {"provider": "anthropic", "id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5", "thinking_level": "high"},
		"context": {"used_tokens": 100000, "max_tokens": 1000000, "used_percentage": 10},
		"usage": {
			"input_tokens": 80000,
			"output_tokens": 20000,
			"cache_read_tokens": 60000,
			"cache_write_tokens": 10000,
			"total_tokens": 100000,
			"total_cost_usd": 0.42,
			"speed_tok_sec": 74.5
		},
		"duration_sec": 300,
		"tools": [{"name": "bash", "target": "go test", "running": true, "duration_ms": 850}],
		"compactions": 2,
		"mcp": {"server_count": 3},
		"git_branch": "feat/daemon"
	}`)

	if w := norm.DetectWidth(raw, nil, 0); w != 110 {
		t.Fatalf("DetectWidth = %d, want 110", w)
	}
	st, err := norm.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize error: %v", err)
	}
	if st.HostID != "pi" || st.Workspace.SessionID != "pi-sess-42" || st.Workspace.ProjectName != "agent-hud" {
		t.Fatalf("unexpected workspace: %+v", st.Workspace)
	}
	if st.Workspace.TranscriptPath != "" {
		t.Fatalf("TranscriptPath should remain empty for Pi, got %q", st.Workspace.TranscriptPath)
	}
	if st.Model.DisplayName != "Sonnet 4.5" || st.Model.Effort != "high" || st.Model.Provider != "anthropic" {
		t.Fatalf("unexpected model: %+v", st.Model)
	}
	if st.Context.Used != 100000 || st.Context.Limit != 1000000 || st.Context.UsedPct != 10 {
		t.Fatalf("unexpected context: %+v", st.Context)
	}
	if st.Cost == nil || !st.Cost.HasSession || st.Cost.SessionUSD != 0.42 {
		t.Fatalf("unexpected cost: %+v", st.Cost)
	}
	// Undersized total_tokens (100000 < 80k+20k+60k+10k) normalizes upward to coherent Layer 1 Total=170000.
	if st.Tokens == nil || st.Tokens.UncachedInput != 80000 || !st.Tokens.HasUncachedInput ||
		st.Tokens.Input != 150000 || st.Tokens.Total != 170000 || st.Tokens.SpeedTokSec != 74.5 || st.Tokens.CacheRatio == nil {
		t.Fatalf("unexpected tokens: %+v", st.Tokens)
	}
	if len(st.Tools) != 1 || st.Tools[0].Name != "bash" || !st.Tools[0].Running {
		t.Fatalf("unexpected tools: %+v", st.Tools)
	}
	if st.MCP == nil || st.MCP.ServerCount != 3 {
		t.Fatalf("unexpected mcp: %+v", st.MCP)
	}
	if st.Session == nil || st.Session.Title != "Refactor IPC" || st.Session.Compactions != 2 {
		t.Fatalf("unexpected session: %+v", st.Session)
	}
	if st.Git == nil || st.Git.Branch != "feat/daemon" {
		t.Fatalf("unexpected git: %+v", st.Git)
	}

	// Null context (right after compaction) and malformed JSON degrade gracefully.
	nullCtx := []byte(`{"model":{"id":"gpt-5"},"context":{"used_tokens":null,"max_tokens":200000,"used_percentage":null}}`)
	stNull, err := norm.Normalize(nullCtx, nil)
	if err != nil {
		t.Fatalf("Normalize null context failed: %v", err)
	}
	if stNull.Context.HasLimit != true || stNull.Context.Limit != 200000 || stNull.Context.Used != 0 || !stNull.Context.UsedUnknown || stNull.Context.HasPct {
		t.Fatalf("unexpected null context state: %+v", stNull.Context)
	}

	// Explicit 0 tokens / 0% MUST NOT be marked UsedUnknown.
	zeroCtx := []byte(`{"model":{"id":"gpt-5"},"context":{"used_tokens":0,"max_tokens":200000,"used_percentage":0}}`)
	stZero, err := norm.Normalize(zeroCtx, nil)
	if err != nil {
		t.Fatalf("Normalize zero context failed: %v", err)
	}
	if stZero.Context.UsedUnknown || !stZero.Context.HasPct || stZero.Context.UsedPct != 0 || stZero.Context.Used != 0 {
		t.Fatalf("unexpected explicit zero context state: %+v", stZero.Context)
	}
}

func TestPiDetectWidthCompositeAndRawCWD(t *testing.T) {
	norm := pi.NewNormalizer()

	for _, w := range []int{1, 2, 8, 16} {
		raw := []byte(fmt.Sprintf(`{"terminal_width": %d}`, w))
		if got := norm.DetectWidth(raw, nil, 0); got != w {
			t.Fatalf("DetectWidth(terminal_width=%d) = %d, want %d", w, got, w)
		}
		if got := norm.DetectWidth(nil, map[string]string{"COLUMNS": fmt.Sprintf("%d", w)}, 0); got != w {
			t.Fatalf("DetectWidth(COLUMNS=%d) = %d, want %d", w, got, w)
		}
	}
	if got := norm.DetectWidth(nil, nil, 0); got != 120 {
		t.Fatalf("DetectWidth(default) = %d, want 120", got)
	}

	raw := []byte(`{
		"cwd": "/tmp/repo ",
		"terminal_width": 80,
		"terminal_height": 18,
		"surface": "below",
		"has_extension_status": true,
		"rate_limit_status": 200,
		"rate_limit_headers": {
			"anthropic-ratelimit-unified-5h-utilization": "0.5",
			"anthropic-ratelimit-unified-5h-reset": "2026-12-14T20:00:00+08:00"
		}
	}`)
	st, err := norm.Normalize(raw, map[string]string{"LINES": "24"})
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Workspace.CWD != "/tmp/repo " || st.Workspace.ProjectName != "repo " {
		t.Fatalf("raw trailing-space CWD lost: CWD=%q ProjectName=%q", st.Workspace.CWD, st.Workspace.ProjectName)
	}
	if st.Surface != "below" {
		t.Fatalf("Surface = %q, want below", st.Surface)
	}
	if st.HeightBudget != 18 {
		t.Fatalf("HeightBudget = %d, want 18 (terminal_height overrides LINES)", st.HeightBudget)
	}
	if !st.HasExtensionStatus {
		t.Fatalf("HasExtensionStatus = false, want true")
	}
	wantUnix := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC).Unix()
	if len(st.Quotas) != 1 || st.Quotas[0].ResetAtUnix != wantUnix {
		t.Fatalf("ResetAtUnix = %+v, want %d", st.Quotas, wantUnix)
	}

	// Fallback to LINES when terminal_height is absent and preserve raw PWD trailing space.
	stLines, err := norm.Normalize([]byte(`{"surface":"footer"}`), map[string]string{"LINES": "14", "PWD": "/tmp/pwd "})
	if err != nil {
		t.Fatalf("Normalize LINES fallback: %v", err)
	}
	if stLines.HeightBudget != 14 {
		t.Fatalf("HeightBudget from LINES = %d, want 14", stLines.HeightBudget)
	}
	if stLines.Workspace.CWD != "/tmp/pwd " || stLines.Workspace.ProjectName != "pwd " {
		t.Fatalf("PWD trailing-space lost: CWD=%q ProjectName=%q", stLines.Workspace.CWD, stLines.Workspace.ProjectName)
	}
}

func TestPiCompactionSettingsHugeExponentGuard(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"compaction":{"enabled":1e999999999,"reserveTokens":1e999999999}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	norm := pi.NewNormalizer()
	st, err := norm.Normalize([]byte(`{"model":{"provider":"anthropic","id":"claude-sonnet-4-5"}}`), map[string]string{
		"PI_CODING_AGENT_DIR": dir,
	})
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if st.HostContextHints == nil || !st.HostContextHints.PiInvalidCompactionSetting {
		t.Fatalf("expected huge-exponent reserveTokens to mark PiInvalidCompactionSetting=true, got %+v", st.HostContextHints)
	}
	if st.HostContextHints.AutoCompactDisabled {
		t.Fatalf("expected huge-exponent enabled=1e999999999 to be truthy (not disabled)")
	}
}
