package config_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/schemas"
)

func boolPtr(v bool) *bool { return &v }

func TestContextBudgetModeAndAgyLocalDbPolicyTruthTable(t *testing.T) {
	// 1. Defaults on zero Profile.
	var empty config.Profile
	if got := empty.ContextBudgetMode(); got != "autoCompact" {
		t.Fatalf("empty.ContextBudgetMode() = %q, want autoCompact", got)
	}
	if !empty.AgyLocalDbEnabled() {
		t.Fatalf("empty.AgyLocalDbEnabled() = false, want true")
	}
	if !config.ResolveEffectiveAgyLocalDb(empty, empty, "agy", nil) {
		t.Fatalf("ResolveEffectiveAgyLocalDb(empty, empty) = false, want true")
	}

	// 2. Context.BudgetMode validation, host override, merge, and clone.
	phys := config.Profile{
		Context: config.ContextSpec{BudgetMode: "physical"},
		HostOverrides: map[string]*config.Profile{
			"claude": {Context: config.ContextSpec{BudgetMode: "autoCompact"}},
		},
	}
	if err := config.ValidateProfile(phys, false); err != nil {
		t.Fatalf("ValidateProfile(valid physical/autoCompact) failed: %v", err)
	}
	if got := phys.ContextBudgetMode(); got != "physical" {
		t.Fatalf("phys.ContextBudgetMode() = %q, want physical", got)
	}
	if got := config.ResolveForHost(phys, "claude").ContextBudgetMode(); got != "autoCompact" {
		t.Fatalf("ResolveForHost(claude).ContextBudgetMode() = %q, want autoCompact", got)
	}
	if got := config.ResolveForHost(phys, "agy").ContextBudgetMode(); got != "physical" {
		t.Fatalf("ResolveForHost(agy).ContextBudgetMode() = %q, want physical", got)
	}

	badMode := config.Profile{Context: config.ContextSpec{BudgetMode: "hardLimit"}}
	if err := config.ValidateProfile(badMode, false); err == nil {
		t.Fatalf("ValidateProfile(invalid budgetMode) succeeded, want error")
	}
	badHostMode := config.Profile{
		HostOverrides: map[string]*config.Profile{
			"agy": {Context: config.ContextSpec{BudgetMode: "invalid"}},
		},
	}
	if err := config.ValidateProfile(badHostMode, false); err == nil {
		t.Fatalf("ValidateProfile(invalid hostOverride budgetMode) succeeded, want error")
	}

	// 3. Global behavior.agyLocalDb=false blocks workspace relaxation (root and hostOverrides) and emits SecurityWarning.
	globalRootFalse := config.Profile{Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(false)}}
	wsRelax := config.Profile{
		Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(true)},
		HostOverrides: map[string]*config.Profile{
			"agy": {Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(true)}},
		},
	}
	merged, warns := config.MergeWorkspaceOverlay(globalRootFalse, wsRelax, false)
	if merged.AgyLocalDbEnabled() {
		t.Fatalf("workspace root relaxed global agyLocalDb=false")
	}
	if config.ResolveForHost(merged, "agy").AgyLocalDbEnabled() {
		t.Fatalf("workspace hostOverride relaxed global agyLocalDb=false")
	}
	if config.ResolveEffectiveAgyLocalDb(globalRootFalse, wsRelax, "agy", nil) {
		t.Fatalf("ResolveEffectiveAgyLocalDb allowed workspace relaxation over global root false")
	}
	var sawRootWarn, sawHostWarn bool
	for _, w := range warns {
		if w.BlockedKey == "behavior.agyLocalDb" {
			sawRootWarn = true
		}
		if w.BlockedKey == "hostOverrides.agy.behavior.agyLocalDb" {
			sawHostWarn = true
		}
	}
	if !sawRootWarn || !sawHostWarn {
		t.Fatalf("expected SecurityWarnings for root and host relaxation, got: %+v", warns)
	}

	// Global hostOverrides.agy=false blocks workspace hostOverrides.agy=true.
	globalHostFalse := config.Profile{
		HostOverrides: map[string]*config.Profile{
			"agy": {Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(false)}},
		},
	}
	wsHostRelax := config.Profile{
		HostOverrides: map[string]*config.Profile{
			"agy": {Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(true)}},
		},
	}
	mergedHost, hostWarns := config.MergeWorkspaceOverlay(globalHostFalse, wsHostRelax, false)
	if config.ResolveForHost(mergedHost, "agy").AgyLocalDbEnabled() {
		t.Fatalf("workspace hostOverrides.agy relaxed global hostOverrides.agy=false")
	}
	if config.ResolveEffectiveAgyLocalDb(globalHostFalse, wsHostRelax, "agy", nil) {
		t.Fatalf("ResolveEffectiveAgyLocalDb allowed workspace host relaxation")
	}
	if !config.ResolveEffectiveAgyLocalDb(globalHostFalse, wsHostRelax, "claude", nil) {
		t.Fatalf("global hostOverrides.agy=false must not disable unrelated host claude")
	}
	if len(hostWarns) != 1 || hostWarns[0].BlockedKey != "hostOverrides.agy.behavior.agyLocalDb" {
		t.Fatalf("expected single host relaxation warning, got: %+v", hostWarns)
	}

	// 4. Workspace root false overrides global hostOverrides.agy = true in BOTH authoritative resolver and merged profile.
	globalHostTrue := config.Profile{
		HostOverrides: map[string]*config.Profile{
			"agy": {Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(true)}},
		},
	}
	wsRootFalse := config.Profile{
		Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(false)},
	}
	if config.ResolveEffectiveAgyLocalDb(globalHostTrue, wsRootFalse, "agy", nil) {
		t.Fatalf("ResolveEffectiveAgyLocalDb(global host=true, ws root=false) = true, want false")
	}
	mergedTight, _ := config.MergeWorkspaceOverlay(globalHostTrue, wsRootFalse, false)
	if config.ResolveForHost(mergedTight, "agy").AgyLocalDbEnabled() {
		t.Fatalf("merged.ResolveForHost(agy) = true when workspace root is false, want false")
	}
	if config.ResolveEffectiveAgyLocalDb(mergedTight, config.Profile{}, "agy", nil) {
		t.Fatalf("ResolveEffectiveAgyLocalDb(mergedTight, empty, agy) = true, want false")
	}

	// 5. Any non-nil loadErr forces fail-closed false.
	globalTrue := config.Profile{Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(true)}}
	if config.ResolveEffectiveAgyLocalDb(globalTrue, config.Profile{}, "agy", errors.New("corrupt")) {
		t.Fatalf("ResolveEffectiveAgyLocalDb with loadErr != nil = true, want false")
	}

	// 6. ValidateAndCoerceSet, ValidateUnsetPath, DiffProfile, and CloneProfile preserve explicit false.
	ptr, val, err := config.ValidateAndCoerceSet("context.budgetMode", "physical", false)
	if err != nil || ptr != "/context/budgetMode" || val != "physical" {
		t.Fatalf("ValidateAndCoerceSet(context.budgetMode=physical) = (%q, %v, %v)", ptr, val, err)
	}
	if _, _, err := config.ValidateAndCoerceSet("context.budgetMode", "bogus", false); err == nil {
		t.Fatalf("ValidateAndCoerceSet(context.budgetMode=bogus) succeeded, want error")
	}
	ptr, val, err = config.ValidateAndCoerceSet("hostOverrides.agy.behavior.agyLocalDb", "false", false)
	if err != nil || ptr != "/hostOverrides/agy/behavior/agyLocalDb" || val != false {
		t.Fatalf("ValidateAndCoerceSet(hostOverrides.agy.behavior.agyLocalDb=false) = (%q, %v, %v)", ptr, val, err)
	}
	if _, _, err := config.ValidateAndCoerceSet("behavior.agyLocalDb", "maybe", false); err == nil {
		t.Fatalf("ValidateAndCoerceSet(behavior.agyLocalDb=maybe) succeeded, want error")
	}
	if ptr, err := config.ValidateUnsetPath("context.budgetMode", false); err != nil || ptr != "/context/budgetMode" {
		t.Fatalf("ValidateUnsetPath(context.budgetMode) = (%q, %v)", ptr, err)
	}
	if ptr, err := config.ValidateUnsetPath("hostOverrides.agy.context.budgetMode", false); err != nil || ptr != "/hostOverrides/agy/context/budgetMode" {
		t.Fatalf("ValidateUnsetPath(hostOverrides.agy.context.budgetMode) = (%q, %v)", ptr, err)
	}
	if ptr, err := config.ValidateUnsetPath("hostOverrides.agy.behavior.agyLocalDb", false); err != nil || ptr != "/hostOverrides/agy/behavior/agyLocalDb" {
		t.Fatalf("ValidateUnsetPath(hostOverrides.agy.behavior.agyLocalDb) = (%q, %v)", ptr, err)
	}

	explicitFalseHost := config.Profile{
		Context: config.ContextSpec{BudgetMode: "physical"},
		HostOverrides: map[string]*config.Profile{
			"agy": {Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(false)}},
		},
	}
	ops := config.DiffProfile(config.Profile{}, explicitFalseHost)
	var foundBudget, foundHostFalse bool
	for _, op := range ops {
		if op.Pointer == "/context/budgetMode" && !op.Remove && op.Value == "physical" {
			foundBudget = true
		}
		if op.Pointer == "/hostOverrides/agy/behavior/agyLocalDb" && !op.Remove && op.Value == false {
			foundHostFalse = true
		}
	}
	if !foundBudget || !foundHostFalse {
		t.Fatalf("DiffProfile missing expected ops (budget=%v, hostFalse=%v): %+v", foundBudget, foundHostFalse, ops)
	}

	cloned := config.CloneProfile(explicitFalseHost)
	*cloned.HostOverrides["agy"].Behavior.AgyLocalDb = true
	if *explicitFalseHost.HostOverrides["agy"].Behavior.AgyLocalDb != false {
		t.Fatalf("CloneProfile did not deep-copy Behavior.AgyLocalDb")
	}

	// 7. Embedded JSON Schema defines context (root + hostOverrideProfile) and behaviorSpec.agyLocalDb.
	var doc map[string]any
	if err := json.Unmarshal(schemas.ConfigSchemaJSON, &doc); err != nil {
		t.Fatalf("unmarshal schemas.ConfigSchemaJSON: %v", err)
	}
	rootProps, _ := doc["properties"].(map[string]any)
	if _, ok := rootProps["context"]; !ok {
		t.Fatalf("schema root properties missing context")
	}
	defs, _ := doc["$defs"].(map[string]any)
	hostDef, _ := defs["hostOverrideProfile"].(map[string]any)
	hostProps, _ := hostDef["properties"].(map[string]any)
	if _, ok := hostProps["context"]; !ok {
		t.Fatalf("schema hostOverrideProfile.properties missing context")
	}
	ctxDef, _ := defs["contextSpec"].(map[string]any)
	ctxProps, _ := ctxDef["properties"].(map[string]any)
	if _, ok := ctxProps["budgetMode"]; !ok {
		t.Fatalf("schema contextSpec.properties missing budgetMode")
	}
	behDef, _ := defs["behaviorSpec"].(map[string]any)
	behProps, _ := behDef["properties"].(map[string]any)
	if _, ok := behProps["agyLocalDb"]; !ok {
		t.Fatalf("schema behaviorSpec.properties missing agyLocalDb")
	}
}
