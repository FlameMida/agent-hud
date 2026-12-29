package agy_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestAgyT05ConversationIDRawHostPctOverrideCoherentTokensAndDiskless(t *testing.T) {
	norm := agy.NewNormalizer()
	var _ port.DisklessNormalizer = norm

	raw := []byte(`{
		"session_id": "sess-outer-1",
		"conversation_id": "conv-inner-9",
		"model": {"id": "gemini-4-neon", "display_name": "Gemini 4 Neon"},
		"context_window": {
			"context_window_size": 1048576,
			"total_input_tokens": 50000,
			"total_output_tokens": 12000,
			"used_percentage": 61.0,
			"current_usage": {
				"input_tokens": 10000,
				"output_tokens": 2000,
				"cache_read_input_tokens": 0,
				"cache_creation_input_tokens": 5000
			}
		}
	}`)
	env := map[string]string{
		"AGY_CLI_AUTO_COMPACT_OVERRIDE": "75.5%",
	}

	st, err := norm.Normalize(raw, env)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Workspace.SessionID != "sess-outer-1" || st.Workspace.ConversationID != "conv-inner-9" {
		t.Fatalf("Workspace IDs = (SessionID=%q, ConversationID=%q), want (sess-outer-1, conv-inner-9)", st.Workspace.SessionID, st.Workspace.ConversationID)
	}
	if !st.Context.HasHostUsed || !st.Context.HasHostUsedPct || st.Context.HostUsedPct != 61.0 {
		t.Fatalf("Agy must preserve raw HostUsedPct=61.0 and HasHostUsed=true: %+v", st.Context)
	}
	if st.HostContextHints == nil || st.HostContextHints.AgyOverrideRaw != "75.5%" {
		t.Fatalf("AgyOverrideRaw mismatch: %+v", st.HostContextHints)
	}
	if st.Tokens == nil || !st.Tokens.HasUncachedInput || st.Tokens.UncachedInput != 50_000 ||
		st.Tokens.CacheWrite != 5_000 || st.Tokens.Input != 55_000 || st.Tokens.Total != 67_000 {
		t.Fatalf("Agy coherent write-only cache TokenStats mismatch: %+v", st.Tokens)
	}

	stDiskless, err := norm.NormalizeDiskless(raw, env)
	if err != nil {
		t.Fatalf("NormalizeDiskless: %v", err)
	}
	if stDiskless.Workspace.ConversationID != "conv-inner-9" || stDiskless.HostContextHints == nil || stDiskless.HostContextHints.AgyOverrideRaw != "75.5%" {
		t.Fatalf("NormalizeDiskless mismatch: %+v", stDiskless)
	}
}
