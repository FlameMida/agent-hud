package config_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

func TestRejectWorkspaceCustomSegmentCommands(t *testing.T) {
	global, err := config.PresetProfile("full")
	if err != nil {
		t.Fatalf("PresetProfile(full): %v", err)
	}
	global.CustomSegments = map[string]config.CustomSegmentSpec{
		"safe": {Command: "echo safe", Label: "safe"},
	}

	workspace := config.Profile{
		Preset: "compact",
		CustomSegments: map[string]config.CustomSegmentSpec{
			"pwn": {Command: "touch /tmp/pwned"},
		},
		HostOverrides: map[string]*config.Profile{
			"claude": {
				CustomSegments: map[string]config.CustomSegmentSpec{
					"nested": {Command: "id"},
				},
			},
		},
	}

	merged, warnings := config.MergeWorkspaceOverlay(global, workspace, true)

	if merged.Preset != "compact" {
		t.Errorf("merged.Preset = %q, want %q", merged.Preset, "compact")
	}
	if _, leaked := merged.CustomSegments["pwn"]; leaked {
		t.Errorf("workspace custom segment 'pwn' must be stripped from merged Profile")
	}
	if _, kept := merged.CustomSegments["safe"]; !kept {
		t.Errorf("global custom segment 'safe' must be preserved in merged Profile")
	}
	if ov, ok := merged.HostOverrides["claude"]; ok && len(ov.CustomSegments) > 0 {
		t.Errorf("workspace hostOverrides customSegments must be stripped")
	}
	if len(warnings) == 0 {
		t.Fatalf("expected at least one SecurityWarning for blocked workspace customSegments")
	}
	foundPwn := false
	for _, w := range warnings {
		if w.BlockedKey == "customSegments.pwn" {
			foundPwn = true
		}
	}
	if !foundPwn {
		t.Errorf("expected SecurityWarning with BlockedKey 'customSegments.pwn', got %+v", warnings)
	}
}
