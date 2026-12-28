package pi_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestPiNormalizeObservedAtToolsMetadataAndActivityCounters(t *testing.T) {
	obsMs := int64(1797160000_000) // Unix sec 1797160000
	raw := []byte(`{
		"session_id": "pi-s1",
		"model": {"provider": "anthropic", "id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
		"rate_limit_observed_at_ms": 1797160000000,
		"rate_limit_status": 200,
		"rate_limit_headers": {
			"x-codex-primary-used-percent": "42",
			"x-codex-primary-reset-after-seconds": "600"
		},
		"tools": [
			{
				"id": "call-1",
				"name": "mcp__codegraph__find",
				"target": "curl -H 'Authorization: Bearer sk-secret999' dev@example.com",
				"running": false,
				"started_at_ms": 100000,
				"completed_at_ms": 101500,
				"duration_ms": 1500,
				"is_mcp": true,
				"has_error": true
			}
		],
		"activity": {
			"tools_completed": 25,
			"mcp_completed": 4,
			"mcp_errors": 1,
			"agents_completed": 2
		}
	}`)

	n := pi.NewNormalizer()
	st, err := n.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}

	if st.QuotaObservedAtUnix != obsMs/1000 {
		t.Fatalf("QuotaObservedAtUnix = %d, want %d", st.QuotaObservedAtUnix, obsMs/1000)
	}
	if len(st.Quotas) != 1 || st.Quotas[0].ResetAtUnix != obsMs/1000+600 {
		t.Fatalf("Quotas = %+v, want ResetAtUnix=%d", st.Quotas, obsMs/1000+600)
	}
	if len(st.Tools) != 1 {
		t.Fatalf("Tools len = %d, want 1", len(st.Tools))
	}
	tool := st.Tools[0]
	wantEscapedID := layout.SanitizeExternalToolCallID("call-1")
	if !strings.HasPrefix(wantEscapedID, "ext-") {
		t.Fatalf("expected external reserved-prefix call-1 to escape to ext-<12hex>, got %q", wantEscapedID)
	}
	if tool.ID != wantEscapedID || !tool.IsMCP || tool.Category != "mcp" || tool.StartedAtUnixMs != 100000 || tool.CompletedAtUnixMs != 101500 {
		t.Fatalf("Tool metadata mismatch: %+v (want ID=%q)", tool, wantEscapedID)
	}
	if tool.Target == "" || tool.Target == "curl -H 'Authorization: Bearer sk-secret999' dev@example.com" {
		t.Fatalf("Tool target was not redacted: %q", tool.Target)
	}
	if st.Activity == nil || st.Activity.ToolsCompleted != 25 || st.Activity.MCPCompleted != 4 || st.Activity.MCPErrors != 1 || st.Activity.AgentsCompleted != 2 {
		t.Fatalf("Activity mismatch: %+v", st.Activity)
	}

	t.Run("sanitized_identifiers_true_idempotent_preservation", func(t *testing.T) {
		rawSan := []byte(`{
			"session_id": "pi-s2",
			"sanitized_identifiers": true,
			"model": {"provider": "anthropic", "id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5"},
			"tools": [
				{
					"id": "` + wantEscapedID + `",
					"name": "mcp:codegraph",
					"running": false,
					"started_at_ms": 100000,
					"completed_at_ms": 101500,
					"duration_ms": 1500,
					"is_mcp": true,
					"has_error": true
				},
				{
					"id": "pi-call-1-1700000000000",
					"name": "read",
					"running": false,
					"completed_at_ms": 101600,
					"category": "tool"
				}
			]
		}`)
		stSan, sErr := n.Normalize(rawSan, nil)
		if sErr != nil {
			t.Fatalf("Normalize sanitized failed: %v", sErr)
		}
		if len(stSan.Tools) != 2 {
			t.Fatalf("Tools len = %d, want 2", len(stSan.Tools))
		}
		if stSan.Tools[0].ID != wantEscapedID {
			t.Fatalf("sanitized_identifiers=true double-escaped %q -> %q", wantEscapedID, stSan.Tools[0].ID)
		}
		if stSan.Tools[1].ID != "pi-call-1-1700000000000" {
			t.Fatalf("sanitized_identifiers=true mutated opaque pi-call ID: got %q", stSan.Tools[1].ID)
		}
	})
}
