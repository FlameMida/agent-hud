package tui

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

func TestStudioCleanupHostOverridePreservesExplicitAgyLocalDbFalse(t *testing.T) {
	f := false
	m := &StudioModel{
		draft: config.Profile{
			HostOverrides: map[string]*config.Profile{
				"agy": {
					Behavior: config.BehaviorSpec{AgyLocalDb: &f},
				},
			},
		},
	}

	m.cleanupHostOverride("agy")

	ov, ok := m.draft.HostOverrides["agy"]
	if !ok || ov == nil {
		t.Fatalf("cleanupHostOverride deleted hostOverrides.agy despite explicit agyLocalDb=false")
	}
	if ov.Behavior.AgyLocalDb == nil || *ov.Behavior.AgyLocalDb != false {
		t.Fatalf("hostOverrides.agy.behavior.agyLocalDb = %v, want *false", ov.Behavior.AgyLocalDb)
	}

	// Clearing the only field should allow cleanupHostOverride to prune the empty host entry.
	ov.Behavior.AgyLocalDb = nil
	m.cleanupHostOverride("agy")
	if m.draft.HostOverrides != nil {
		t.Fatalf("cleanupHostOverride did not remove empty hostOverrides.agy: %+v", m.draft.HostOverrides)
	}
}
