package config_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

func intPtr(v int) *int { return &v }

func TestBehaviorActivityRetentionSecZeroRoundTripAndOverrides(t *testing.T) {
	// 1. Unset defaults to 5.
	var empty config.Profile
	if got := empty.ActivityRetentionSecValue(); got != 5 {
		t.Fatalf("unset ActivityRetentionSecValue = %d, want 5", got)
	}

	// 2. Explicit 0 returns 0 and validates cleanly.
	zeroProf := config.Profile{Behavior: config.BehaviorSpec{ActivityRetentionSec: intPtr(0)}}
	if got := zeroProf.ActivityRetentionSecValue(); got != 0 {
		t.Fatalf("explicit 0 ActivityRetentionSecValue = %d, want 0", got)
	}
	if err := config.ValidateProfile(zeroProf, false); err != nil {
		t.Fatalf("ValidateProfile(0) unexpected error: %v", err)
	}

	// 3. Explicit 60 returns 60 and validates cleanly.
	sixtyProf := config.Profile{Behavior: config.BehaviorSpec{ActivityRetentionSec: intPtr(60)}}
	if got := sixtyProf.ActivityRetentionSecValue(); got != 60 {
		t.Fatalf("explicit 60 ActivityRetentionSecValue = %d, want 60", got)
	}
	if err := config.ValidateProfile(sixtyProf, false); err != nil {
		t.Fatalf("ValidateProfile(60) unexpected error: %v", err)
	}

	// 4. Out-of-range -1 and 61 must fail both ValidateProfile and ValidateAndCoerceSet.
	for _, bad := range []int{-1, 61} {
		badProf := config.Profile{Behavior: config.BehaviorSpec{ActivityRetentionSec: intPtr(bad)}}
		if err := config.ValidateProfile(badProf, false); err == nil {
			t.Errorf("ValidateProfile(%d) succeeded, want error", bad)
		}
	}
	if _, _, err := config.ValidateAndCoerceSet("behavior.activityRetentionSec", "-1", false); err == nil {
		t.Error("ValidateAndCoerceSet(-1) succeeded, want error")
	}
	if _, _, err := config.ValidateAndCoerceSet("behavior.activityRetentionSec", "61", false); err == nil {
		t.Error("ValidateAndCoerceSet(61) succeeded, want error")
	}
	ptr, val, err := config.ValidateAndCoerceSet("behavior.activityRetentionSec", "0", false)
	if err != nil || ptr != "/behavior/activityRetentionSec" || val != 0 {
		t.Fatalf("ValidateAndCoerceSet(0) = (%q, %v, %v), want (/behavior/activityRetentionSec, 0, nil)", ptr, val, err)
	}
	if _, err := config.ValidateUnsetPath("hostOverrides.claude.behavior.activityRetentionSec", false); err != nil {
		t.Fatalf("ValidateUnsetPath(hostOverrides.claude.behavior.activityRetentionSec) failed: %v", err)
	}

	// 5. Global 5 + host override 0 -> host gets 0.
	global5Host0 := config.Profile{
		Behavior: config.BehaviorSpec{ActivityRetentionSec: intPtr(5)},
		HostOverrides: map[string]*config.Profile{
			"claude": {Behavior: config.BehaviorSpec{ActivityRetentionSec: intPtr(0)}},
		},
	}
	if got := global5Host0.WithHostOverride("claude").ActivityRetentionSecValue(); got != 0 {
		t.Fatalf("global 5 + host 0 = %d, want 0", got)
	}

	// 6. Global 0 + host unset -> host inherits 0.
	global0HostUnset := config.Profile{
		Behavior: config.BehaviorSpec{ActivityRetentionSec: intPtr(0)},
		HostOverrides: map[string]*config.Profile{
			"claude": {Preset: "compact"},
		},
	}
	if got := global0HostUnset.WithHostOverride("claude").ActivityRetentionSecValue(); got != 0 {
		t.Fatalf("global 0 + host unset = %d, want 0", got)
	}

	// 7. Workspace overlay with explicit 0 overrides global 5.
	merged, _ := config.MergeWorkspaceOverlay(
		config.Profile{Behavior: config.BehaviorSpec{ActivityRetentionSec: intPtr(5)}},
		config.Profile{Behavior: config.BehaviorSpec{ActivityRetentionSec: intPtr(0)}},
		false,
	)
	if got := merged.ActivityRetentionSecValue(); got != 0 {
		t.Fatalf("workspace 0 over global 5 = %d, want 0", got)
	}

	// 8. DiffProfile preserves explicit 0 (NOT Remove) and retains host override containing only Behavior=0.
	ops := config.DiffProfile(config.Profile{}, global5Host0)
	foundRoot5 := false
	foundHost0 := false
	for _, op := range ops {
		if op.Pointer == "/behavior/activityRetentionSec" && !op.Remove && op.Value == 5 {
			foundRoot5 = true
		}
		if op.Pointer == "/hostOverrides/claude/behavior/activityRetentionSec" && !op.Remove && op.Value == 0 {
			foundHost0 = true
		}
	}
	if !foundRoot5 || !foundHost0 {
		t.Fatalf("DiffProfile missing expected ops (root5=%v, host0=%v): %+v", foundRoot5, foundHost0, ops)
	}

	// Unsetting host override from 0 to nil emits Remove for /hostOverrides/claude (since host override becomes empty).
	unsetDraft := config.CloneProfile(global5Host0)
	unsetDraft.HostOverrides["claude"].Behavior.ActivityRetentionSec = nil
	unsetOps := config.DiffProfile(global5Host0, unsetDraft)
	foundRemove := false
	for _, op := range unsetOps {
		if op.Remove && (op.Pointer == "/hostOverrides/claude" || op.Pointer == "/hostOverrides/claude/behavior/activityRetentionSec") {
			foundRemove = true
		}
	}
	if !foundRemove {
		t.Fatalf("DiffProfile unset host override expected Remove op, got %+v", unsetOps)
	}

	// 9. CloneProfile deep-copies Behavior.ActivityRetentionSec pointer isolation.
	cloned := config.CloneProfile(global5Host0)
	*cloned.Behavior.ActivityRetentionSec = 30
	*cloned.HostOverrides["claude"].Behavior.ActivityRetentionSec = 15
	if *global5Host0.Behavior.ActivityRetentionSec != 5 {
		t.Fatalf("CloneProfile mutated original root pointer: got %d", *global5Host0.Behavior.ActivityRetentionSec)
	}
	if *global5Host0.HostOverrides["claude"].Behavior.ActivityRetentionSec != 0 {
		t.Fatalf("CloneProfile mutated original host pointer: got %d", *global5Host0.HostOverrides["claude"].Behavior.ActivityRetentionSec)
	}
}
