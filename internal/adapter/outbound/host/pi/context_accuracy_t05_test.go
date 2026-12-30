package pi_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestPiT05CompactionSettings1120SemanticsNullContextTokensAndMigrationDecode(t *testing.T) {
	norm := pi.NewNormalizer()
	var _ port.DisklessNormalizer = norm

	basePayload := []byte(`{
		"session_id": "pi-t05",
		"cwd": "/tmp/untrusted-proj",
		"model": {"provider": "anthropic", "id": "claude-sonnet-4-5"},
		"context": {"used_tokens": 100000, "max_tokens": 200000, "used_percentage": 50}
	}`)

	t.Run("enabled_js_truthiness_and_modelOverrides_enabled_ignored", func(t *testing.T) {
		cases := []struct {
			name         string
			settingsJSON string
			wantDisabled bool
			wantInvalid  bool
			wantExplicit bool
			wantReserve  int64
		}{
			{
				name:         "enabled_string_false_is_truthy",
				settingsJSON: `{"compaction":{"enabled":"false"}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "enabled_number_1_is_truthy",
				settingsJSON: `{"compaction":{"enabled":1}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "enabled_object_is_truthy",
				settingsJSON: `{"compaction":{"enabled":{}}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "enabled_array_is_truthy",
				settingsJSON: `{"compaction":{"enabled":[]}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "enabled_null_defaults_true",
				settingsJSON: `{"compaction":{"enabled":null}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "enabled_false_disables",
				settingsJSON: `{"compaction":{"enabled":false}}`,
				wantDisabled: true, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "enabled_zero_disables",
				settingsJSON: `{"compaction":{"enabled":0}}`,
				wantDisabled: true, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "enabled_zero_float_disables",
				settingsJSON: `{"compaction":{"enabled":0.0}}`,
				wantDisabled: true, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "enabled_empty_string_disables",
				settingsJSON: `{"compaction":{"enabled":""}}`,
				wantDisabled: true, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "modelOverrides_enabled_false_is_ignored_only_top_level_applies",
				settingsJSON: `{"compaction":{"enabled":true,"modelOverrides":{"anthropic/claude-sonnet-4-5":{"enabled":false}}}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "bare_model_key_ignored_exact_provider_id_required",
				settingsJSON: `{"compaction":{"modelOverrides":{"claude-sonnet-4-5":{"reserveTokens":30000}}}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: false,
			},
			{
				name:         "exact_provider_id_override_applies",
				settingsJSON: `{"compaction":{"reserveTokens":20000,"modelOverrides":{"anthropic/claude-sonnet-4-5":{"reserveTokens":30000}}}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: true, wantReserve: 30000,
			},
			{
				name:         "explicit_zero_reserve_distinct_from_omitted",
				settingsJSON: `{"compaction":{"reserveTokens":0}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: true, wantReserve: 0,
			},
			{
				name:         "oversized_reserve_preserved_for_reconciler",
				settingsJSON: `{"compaction":{"reserveTokens":250000}}`,
				wantDisabled: false, wantInvalid: false, wantExplicit: true, wantReserve: 250000,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(tc.settingsJSON), 0o600); err != nil {
					t.Fatal(err)
				}
				st, err := norm.Normalize(basePayload, map[string]string{"PI_CODING_AGENT_DIR": dir})
				if err != nil {
					t.Fatal(err)
				}
				if st.HostContextHints == nil {
					t.Fatal("expected non-nil HostContextHints")
				}
				h := st.HostContextHints
				if h.AutoCompactDisabled != tc.wantDisabled || h.PiInvalidCompactionSetting != tc.wantInvalid || h.PiHasExplicitReserve != tc.wantExplicit {
					t.Fatalf("hints = %+v, want disabled=%v invalid=%v explicit=%v", h, tc.wantDisabled, tc.wantInvalid, tc.wantExplicit)
				}
				if tc.wantExplicit {
					if h.PiReserveTokens == nil || *h.PiReserveTokens != tc.wantReserve {
						t.Fatalf("PiReserveTokens = %v, want %d", h.PiReserveTokens, tc.wantReserve)
					}
				} else if h.PiReserveTokens != nil {
					t.Fatalf("expected nil PiReserveTokens when !explicit, got %d", *h.PiReserveTokens)
				}
			})
		}
	})

	t.Run("throwing_invalid_settings_checked_before_enabled_and_untrusted_project_ignored", func(t *testing.T) {
		invalidCases := []struct {
			name string
			json string
		}{
			{"neg_reserve", `{"compaction":{"reserveTokens":-1}}`},
			{"frac_reserve", `{"compaction":{"reserveTokens":16384.5}}`},
			{"unsafe_int_reserve", `{"compaction":{"reserveTokens":9007199254740992}}`},
			{"null_reserve", `{"compaction":{"reserveTokens":null}}`},
			{"neg_keepRecent", `{"compaction":{"keepRecentTokens":-5}}`},
			{"null_keepRecent", `{"compaction":{"keepRecentTokens":null}}`},
			{"override_null", `{"compaction":{"modelOverrides":{"anthropic/claude-sonnet-4-5":null}}}`},
			{"override_array", `{"compaction":{"modelOverrides":{"anthropic/claude-sonnet-4-5":[]}}}`},
			{"override_scalar", `{"compaction":{"modelOverrides":{"anthropic/claude-sonnet-4-5":123}}}`},
			{"invalid_top_with_valid_override", `{"compaction":{"reserveTokens":-1,"modelOverrides":{"anthropic/claude-sonnet-4-5":{"reserveTokens":20000}}}}`},
			{"invalid_top_with_enabled_false", `{"compaction":{"enabled":false,"reserveTokens":-1}}`},
		}
		for _, tc := range invalidCases {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(tc.json), 0o600); err != nil {
					t.Fatal(err)
				}
				st, err := norm.Normalize(basePayload, map[string]string{"PI_CODING_AGENT_DIR": dir})
				if err != nil {
					t.Fatal(err)
				}
				if st.HostContextHints == nil || !st.HostContextHints.PiInvalidCompactionSetting {
					t.Fatalf("case %s: expected PiInvalidCompactionSetting=true, got %+v", tc.name, st.HostContextHints)
				}
			})
		}

		// Untrusted <cwd>/.pi/settings.json MUST be ignored; NormalizeDiskless skips global settings too.
		projDir := t.TempDir()
		_ = os.MkdirAll(filepath.Join(projDir, ".pi"), 0o700)
		_ = os.WriteFile(filepath.Join(projDir, ".pi", "settings.json"), []byte(`{"compaction":{"reserveTokens":50000}}`), 0o600)
		globalDir := t.TempDir()
		_ = os.WriteFile(filepath.Join(globalDir, "settings.json"), []byte(`{"compaction":{"reserveTokens":20000}}`), 0o600)

		rawWithProj := []byte(`{"cwd":"` + filepath.ToSlash(projDir) + `","model":{"provider":"anthropic","id":"claude-sonnet-4-5"},"context":{"used_tokens":10000,"max_tokens":200000}}`)
		st, _ := norm.Normalize(rawWithProj, map[string]string{"PI_CODING_AGENT_DIR": globalDir})
		if st.HostContextHints == nil || st.HostContextHints.PiReserveTokens == nil || *st.HostContextHints.PiReserveTokens != 20000 {
			t.Fatalf("untrusted project settings must be ignored (want global 20000), got %+v", st.HostContextHints)
		}
		stDiskless, _ := norm.NormalizeDiskless(rawWithProj, map[string]string{"PI_CODING_AGENT_DIR": globalDir})
		if stDiskless.HostContextHints != nil && stDiskless.HostContextHints.PiHasExplicitReserve {
			t.Fatalf("NormalizeDiskless must not read global settings.json: %+v", stDiskless.HostContextHints)
		}
	})

	t.Run("null_context_no_backcalc_coherent_tokens_reasoning_and_pi_migration_decode", func(t *testing.T) {
		// Post-compaction {used_tokens:null, max_tokens:200k, used_percentage:null}
		stNull, _ := norm.Normalize([]byte(`{"model":{"id":"gpt-5"},"context":{"used_tokens":null,"max_tokens":200000,"used_percentage":null}}`), nil)
		if stNull.Context.HasHostUsed || stNull.Context.HasHostUsedPct || !stNull.Context.UsedUnknown || stNull.Context.HasPct || stNull.Context.Limit != 200000 {
			t.Fatalf("post-compaction null context mismatch: %+v", stNull.Context)
		}

		// Missing used_tokens with used_percentage=50 -> no back-calculation!
		stPctOnly, _ := norm.Normalize([]byte(`{"model":{"id":"gpt-5"},"context":{"used_tokens":null,"max_tokens":200000,"used_percentage":50}}`), nil)
		if stPctOnly.Context.Used != 0 || stPctOnly.Context.HasHostUsed || !stPctOnly.Context.UsedUnknown || !stPctOnly.Context.HasHostUsedPct || stPctOnly.Context.HostUsedPct != 50 {
			t.Fatalf("pct-only must not back-calc Used: %+v", stPctOnly.Context)
		}

		// Undersized total_tokens=100k normalized to 170k, reasoning_tokens=200 (subset of output, not added to total),
		// usage_accounting_version=2, compact pi_migration decoded cleanly.
		rawV2 := []byte(`{
			"session_id": "pi-mig",
			"model": {"provider": "anthropic", "id": "claude-sonnet-4-5"},
			"usage": {
				"input_tokens": 80000,
				"output_tokens": 20000,
				"reasoning_tokens": 200,
				"cache_read_tokens": 60000,
				"cache_write_tokens": 10000,
				"total_tokens": 100000
			},
			"usage_accounting_version": 2,
			"pi_migration": {
				"base_leaf_same_as_current": false,
				"entries": {
					"0123456789abcdef01234567": {
						"v2": [1000, 500, 400, 400, 600, 0, 0, 0, 0, 0],
						"v0": [1000, 500, 400, 1000, 600, 0, 0, 0, 0, 0],
						"paid": {"h": "0123456789abcdef", "m": true, "v": [1000, 500, 400, 400, 600, 0, 0, 0, 0, 0]}
					}
				}
			}
		}`)
		stV2, err := norm.Normalize(rawV2, nil)
		if err != nil {
			t.Fatal(err)
		}
		if stV2.Tokens == nil || !stV2.Tokens.HasUncachedInput || stV2.Tokens.UncachedInput != 80_000 ||
			stV2.Tokens.Input != 150_000 || stV2.Tokens.Total != 170_000 || stV2.Tokens.Reasoning != 200 {
			t.Fatalf("coherent Pi Tokens mismatch: %+v", stV2.Tokens)
		}
		if stV2.PiUsageAccountingVersion != 2 {
			t.Fatalf("PiUsageAccountingVersion = %d, want 2", stV2.PiUsageAccountingVersion)
		}
		if stV2.PiMigration == nil || stV2.PiMigration.Incomplete || len(stV2.PiMigration.EntriesByKeyHash) != 1 {
			t.Fatalf("PiMigration decode mismatch: %+v", stV2.PiMigration)
		}
		ent := stV2.PiMigration.EntriesByKeyHash["0123456789abcdef01234567"]
		if !ent.HasExplicitLegacyV0 || ent.V2Base.Normal.CacheWrite5m != 400 || ent.LegacyV0.Normal.CacheWrite5m != 1000 {
			t.Fatalf("PiMigration entry mismatch: %+v", ent)
		}
		if ent.PaidPrefix == nil || !ent.PaidPrefix.Matched || ent.PaidPrefix.TargetLegacyV0Hash != "0123456789abcdef" || ent.PaidPrefix.PaidV2.Normal.CacheWrite5m != 400 {
			t.Fatalf("PiMigration PaidPrefix mismatch: %+v", ent.PaidPrefix)
		}
	})
}

func TestBoundedHostPiCompactionConfig(t *testing.T) {
	piDir := t.TempDir()
	prefix := `{"compaction":{"enabled":false,"reserveTokens":12345}}`
	oversized := prefix + strings.Repeat(" ", int(paths.MaxConfigFileBytes)-len(prefix)+1)
	if err := os.WriteFile(filepath.Join(piDir, "settings.json"), []byte(oversized), 0o600); err != nil {
		t.Fatal(err)
	}
	c := pi.NewSettingsCompactionCache()
	hints := c.Lookup(map[string]string{"PI_CODING_AGENT_DIR": piDir}, "anthropic", "claude-sonnet-4-5")
	if hints.AutoCompactDisabled || hints.PiHasExplicitReserve {
		t.Fatalf("oversized >4MiB Pi settings.json was not ignored: %+v", hints)
	}
}
