package pi_test

import (
	"math"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestPiNormalizerPhase2SpeedModelUsageBranchProofAndLegacyFallback(t *testing.T) {
	norm := pi.NewNormalizer()

	t.Run("parses speed, 10-dim model_usage, branch_proof, and gateway_host", func(t *testing.T) {
		raw := []byte(`{
			"session_id": "pi-sess-1",
			"cwd": "/workspace/demo",
			"terminal_width": 120,
			"gateway_host": "https://relay.example.com/v1/messages",
			"model": {
				"id": "claude-sonnet-4-5",
				"display_name": "Sonnet 4.5",
				"provider": "anthropic"
			},
			"usage": {
				"input_tokens": 160000,
				"output_tokens": 1300,
				"cache_read_tokens": 65000,
				"cache_write_tokens": 6000,
				"total_tokens": 232300,
				"total_cost_usd": 0.42,
				"speed_tok_sec": 100.0
			},
			"speed": {
				"currentTokSec": 100.0,
				"currentProvenance": "measured",
				"sessionAvgTokSec": 85.5,
				"sampleCount": 3,
				"ttftMs": 800,
				"ttftProvenance": "measured",
				"inFlight": false
			},
			"model_usage": {
				"claude-sonnet-4-5": {
					"normal": {
						"uncachedInput": 10000,
						"output": 500,
						"cacheRead": 5000,
						"cacheWrite5m": 1000
					},
					"longContext": {
						"uncachedInput": 150000,
						"output": 800,
						"cacheRead": 60000,
						"cacheWrite5m": 5000
					}
				}
			},
			"branch_proof": {
				"baseStateRevision": 4,
				"baseLeafEntryId": "leaf-2",
				"leafEntryId": "leaf-80",
				"branchDepth": 80,
				"branchPathHash": "hash-80",
				"recentAncestorIds": ["leaf-79", "leaf-80"],
				"baseLeafFoundAtDepth": 2,
				"baseLeafPrefixHash": "hash-2",
				"branchScanComplete": true,
				"targetIsBaseAncestor": false,
				"reverseScanComplete": false
			}
		}`)

		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("Normalize: %v", err)
		}
		if st.GatewayHost != "relay.example.com" {
			t.Errorf("GatewayHost = %q, want relay.example.com", st.GatewayHost)
		}
		if st.Speed == nil {
			t.Fatalf("expected non-nil Speed")
		}
		if math.Abs(st.Speed.CurrentTokSec-100.0) > 1e-6 || st.Speed.CurrentProvenance != hud.SpeedProvenanceMeasured ||
			st.Speed.TTFTMs != 800 || st.Speed.TTFTProvenance != hud.SpeedProvenanceMeasured || st.Speed.SampleCount != 3 {
			t.Errorf("unexpected Speed: %+v", st.Speed)
		}
		if st.Tokens == nil || math.Abs(st.Tokens.SpeedTokSec-100.0) > 1e-6 {
			t.Errorf("Tokens.SpeedTokSec not mirrored: %+v", st.Tokens)
		}
		mu := st.ModelUsage["claude-sonnet-4-5"]
		if mu.Normal.UncachedInput != 10000 || mu.Normal.Output != 500 || mu.Normal.CacheRead != 5000 || mu.Normal.CacheWrite5m != 1000 {
			t.Errorf("Normal ModelUsage mismatch: %+v", mu.Normal)
		}
		if mu.LongContext.UncachedInput != 150000 || mu.LongContext.Output != 800 || mu.LongContext.CacheRead != 60000 || mu.LongContext.CacheWrite5m != 5000 {
			t.Errorf("LongContext ModelUsage mismatch: %+v", mu.LongContext)
		}
		if st.BranchProof == nil {
			t.Fatalf("expected non-nil BranchProof")
		}
		if st.BranchProof.BaseStateRevision != 4 || st.BranchProof.BaseLeafEntryID != "leaf-2" ||
			st.BranchProof.LeafEntryID != "leaf-80" || st.BranchProof.BranchDepth != 80 ||
			st.BranchProof.BaseLeafFoundAtDepth != 2 || st.BranchProof.BaseLeafPrefixHash != "hash-2" ||
			!st.BranchProof.BranchScanComplete || st.BranchProof.TargetIsBaseAncestor {
			t.Errorf("unexpected BranchProof: %+v", st.BranchProof)
		}
	})

	t.Run("backward compatible with legacy usage.speed_tok_sec only", func(t *testing.T) {
		raw := []byte(`{
			"session_id": "pi-legacy",
			"model": {"id": "gpt-5.4", "provider": "openai"},
			"usage": {
				"input_tokens": 500,
				"output_tokens": 120,
				"speed_tok_sec": 48.5
			}
		}`)
		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("Normalize legacy: %v", err)
		}
		if st.Speed == nil {
			t.Fatalf("expected Speed backfilled from legacy usage.speed_tok_sec")
		}
		if math.Abs(st.Speed.CurrentTokSec-48.5) > 1e-6 || st.Speed.TTFTProvenance != hud.SpeedProvenanceUnavailable {
			t.Errorf("legacy Speed mismatch: %+v", st.Speed)
		}
		if st.Tokens == nil || math.Abs(st.Tokens.SpeedTokSec-48.5) > 1e-6 {
			t.Errorf("legacy Tokens.SpeedTokSec mismatch: %+v", st.Tokens)
		}
	})
}
