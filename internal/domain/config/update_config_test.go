package config_test

import (
	"errors"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

func updIntPtr(v int) *int    { return &v }
func updBoolPtr(v bool) *bool { return &v }

func TestUpdateConfigWorkspaceTighteningAndPolicy(t *testing.T) {
	// Subcase A: Default interval baseline (24h) + global update.mode="off" (or global offline=true).
	t.Run("default_baseline_24_and_mode_off", func(t *testing.T) {
		global := config.Profile{
			Update: config.UpdateSpec{Mode: "off"},
		}
		ws := config.Profile{
			Update: config.UpdateSpec{
				Mode:               "auto",
				CheckIntervalHours: updIntPtr(1),
			},
		}
		merged, warns := config.MergeWorkspaceOverlay(global, ws, false)
		if len(warns) != 2 {
			t.Fatalf("expected 2 SecurityWarnings, got %d: %+v", len(warns), warns)
		}
		if merged.UpdateModeValue() != "off" {
			t.Fatalf("merged UpdateModeValue = %q, want off", merged.UpdateModeValue())
		}
		if merged.UpdateCheckIntervalHoursValue() != 24 {
			t.Fatalf("merged UpdateCheckIntervalHoursValue = %d, want 24", merged.UpdateCheckIntervalHoursValue())
		}

		// Also verify global behavior.offline=true blocks workspace update.mode="auto".
		globalOff := config.Profile{
			Behavior: config.BehaviorSpec{Offline: updBoolPtr(true)},
		}
		mergedOff, warnsOff := config.MergeWorkspaceOverlay(globalOff, ws, false)
		if len(warnsOff) != 2 {
			t.Fatalf("global offline expected 2 SecurityWarnings, got %d: %+v", len(warnsOff), warnsOff)
		}
		if mergedOff.UpdateCheckIntervalHoursValue() != 24 {
			t.Fatalf("mergedOff interval = %d, want 24", mergedOff.UpdateCheckIntervalHoursValue())
		}
	})

	// Subcase B: Explicit global baseline 48h and mode="notify".
	t.Run("explicit_baseline_48_and_mode_notify", func(t *testing.T) {
		global := config.Profile{
			Update: config.UpdateSpec{
				Mode:               "notify",
				CheckIntervalHours: updIntPtr(48),
			},
		}
		ws := config.Profile{
			Update: config.UpdateSpec{
				Mode:               "auto",
				CheckIntervalHours: updIntPtr(1),
			},
		}
		merged, warns := config.MergeWorkspaceOverlay(global, ws, false)
		if len(warns) != 2 {
			t.Fatalf("expected 2 SecurityWarnings, got %d: %+v", len(warns), warns)
		}
		if merged.UpdateModeValue() != "notify" {
			t.Fatalf("merged UpdateModeValue = %q, want notify", merged.UpdateModeValue())
		}
		if merged.UpdateCheckIntervalHoursValue() != 48 {
			t.Fatalf("merged UpdateCheckIntervalHoursValue = %d, want 48", merged.UpdateCheckIntervalHoursValue())
		}

		// Tightening workspace (mode="off", checkIntervalHours=72) IS allowed with zero warnings.
		wsTight := config.Profile{
			Update: config.UpdateSpec{
				Mode:               "off",
				CheckIntervalHours: updIntPtr(72),
			},
		}
		mergedTight, warnsTight := config.MergeWorkspaceOverlay(global, wsTight, false)
		if len(warnsTight) != 0 {
			t.Fatalf("tightening workspace produced unexpected warnings: %+v", warnsTight)
		}
		if mergedTight.UpdateModeValue() != "off" || mergedTight.UpdateCheckIntervalHoursValue() != 72 {
			t.Fatalf("tightened values lost: mode=%q interval=%d", mergedTight.UpdateModeValue(), mergedTight.UpdateCheckIntervalHoursValue())
		}
	})

	// Subcase C: hostOverrides.<h>.behavior.offline & loadErr fail-closed in EffectiveNetworkPolicy.
	t.Run("effective_network_policy_host_offline_and_load_err", func(t *testing.T) {
		global := config.Profile{
			Update: config.UpdateSpec{Mode: "auto"},
			HostOverrides: map[string]*config.Profile{
				"claude": {
					Behavior: config.BehaviorSpec{Offline: updBoolPtr(true)},
				},
			},
		}
		polClaude := config.ResolveEffectiveNetworkPolicy(global, config.Profile{}, "claude", nil, false, nil)
		if !polClaude.Offline || polClaude.UpdateCheck || polClaude.UpdateAutoApply {
			t.Fatalf("claude host offline must disable updates: %+v", polClaude)
		}

		polAgy := config.ResolveEffectiveNetworkPolicy(global, config.Profile{}, "agy", nil, false, nil)
		if polAgy.Offline || !polAgy.UpdateCheck || !polAgy.UpdateAutoApply || polAgy.UpdateMode != "auto" {
			t.Fatalf("agy host should allow auto update: %+v", polAgy)
		}

		polNotify := config.ResolveEffectiveNetworkPolicy(
			config.Profile{Update: config.UpdateSpec{Mode: "notify"}},
			config.Profile{}, "agy", nil, false, nil,
		)
		if !polNotify.UpdateCheck || polNotify.UpdateAutoApply || polNotify.UpdateMode != "notify" {
			t.Fatalf("notify policy mismatch: %+v", polNotify)
		}

		polErr := config.ResolveEffectiveNetworkPolicy(global, config.Profile{}, "agy", nil, false, errors.New("corrupt"))
		if !polErr.Offline || polErr.UpdateCheck || polErr.UpdateAutoApply || polErr.UpdateMode != "off" {
			t.Fatalf("loadErr must force fail-closed update off: %+v", polErr)
		}
	})

	// Subcase D: Reject hostOverrides.<h>.update across ValidateProfile, ValidateAndCoerceSet, ValidateUnsetPath.
	t.Run("reject_host_override_update", func(t *testing.T) {
		badProf := config.Profile{
			HostOverrides: map[string]*config.Profile{
				"claude": {
					Update: config.UpdateSpec{Mode: "off"},
				},
			},
		}
		if err := config.ValidateProfile(badProf, false); err == nil {
			t.Fatalf("ValidateProfile allowed hostOverrides.claude.update")
		}
		if _, _, err := config.ValidateAndCoerceSet("hostOverrides.claude.update.mode", "off", false); err == nil {
			t.Fatalf("ValidateAndCoerceSet allowed hostOverrides.claude.update.mode")
		}
		if _, err := config.ValidateUnsetPath("hostOverrides.claude.update.mode", false); err == nil {
			t.Fatalf("ValidateUnsetPath allowed hostOverrides.claude.update.mode")
		}
		if _, _, err := config.ValidateAndCoerceSet("update.checkIntervalHours", "0", false); err == nil {
			t.Fatalf("ValidateAndCoerceSet allowed update.checkIntervalHours=0")
		}
		if _, _, err := config.ValidateAndCoerceSet("update.checkIntervalHours", "169", false); err == nil {
			t.Fatalf("ValidateAndCoerceSet allowed update.checkIntervalHours=169")
		}
	})
}
