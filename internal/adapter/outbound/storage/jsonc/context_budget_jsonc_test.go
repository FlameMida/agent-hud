package jsonc_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

func boolPtr(v bool) *bool { return &v }

func TestJSONCAgyLocalDbAndBudgetModeNullAliasDuplicateAndSentinels(t *testing.T) {
	invalidDocs := []struct {
		name string
		raw  string
	}{
		{"null agyLocalDb root", `{"behavior":{"agyLocalDb":null}}`},
		{"null agyLocalDb hostOverride", `{"hostOverrides":{"agy":{"behavior":{"agyLocalDb":null}}}}`},
		{"string agyLocalDb", `{"behavior":{"agyLocalDb":"false"}}`},
		{"int agyLocalDb", `{"behavior":{"agyLocalDb":0}}`},
		{"null context", `{"context":null}`},
		{"null behavior", `{"behavior":null}`},
		{"null budgetMode root", `{"context":{"budgetMode":null}}`},
		{"empty budgetMode root", `{"context":{"budgetMode":""}}`},
		{"null budgetMode hostOverride", `{"hostOverrides":{"agy":{"context":{"budgetMode":null}}}}`},
		{"empty budgetMode hostOverride", `{"hostOverrides":{"agy":{"context":{"budgetMode":""}}}}`},
		{"ASCII alias AgyLocalDb", `{"behavior":{"AgyLocalDb":false}}`},
		{"ASCII alias Behavior", `{"Behavior":{"agyLocalDb":false}}`},
		{"ASCII alias BudgetMode", `{"context":{"BudgetMode":"physical"}}`},
		{"ASCII alias Context", `{"Context":{"budgetMode":"physical"}}`},
		{"ASCII alias HostOverrides", `{"HostOverrides":{"agy":{"behavior":{"agyLocalDb":false}}}}`},
		{"Unicode long-s escaped ho\\u017ftOverrides", `{"ho\u017ftOverrides":{"agy":{"behavior":{"agyLocalDb":true}}},"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}}}}`},
		{"Unicode long-s literal hoſtOverrides", "{\"ho\u017ftOverrides\":{\"agy\":{\"behavior\":{\"agyLocalDb\":true}}},\"hostOverrides\":{\"agy\":{\"behavior\":{\"agyLocalDb\":false}}}}"},
		{"escaped duplicate agyLocalDb", `{"behavior":{"agyLocalDb":false,"\u0061gyLocalDb":true}}`},
		{"escaped duplicate budgetMode", `{"context":{"budgetMode":"physical","\u0062udgetMode":"autoCompact"}}`},
		{"duplicate behavior objects", `{"behavior":{"agyLocalDb":false},"behavior":{"agyLocalDb":true}}`},
		{"duplicate context objects", `{"context":{"budgetMode":"physical"},"context":{"budgetMode":"autoCompact"}}`},
		{"duplicate hostOverrides host case conflict", `{"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}},"AGY":{"behavior":{"agyLocalDb":true}}}}`},
		{"duplicate hostOverrides host exact", `{"hostOverrides":{"agy":{"behavior":{"agyLocalDb":false}},"agy":{"behavior":{"agyLocalDb":true}}}}`},
		{"null hostOverrides entry", `{"hostOverrides":{"agy":null}}`},
	}

	for _, tc := range invalidDocs {
		t.Run("global_"+tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "config.jsonc"), []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			store := jsonc.NewStore(dir)
			prof, _, err := store.LoadEffective("", "")
			if err == nil {
				t.Fatalf("LoadEffective(%s) succeeded unexpectedly, want AST validation error", tc.name)
			}
			if config.ResolveEffectiveAgyLocalDb(prof, config.Profile{}, "agy", err) {
				t.Fatalf("ResolveEffectiveAgyLocalDb(%s) returned true on load error, want fail-closed false", tc.name)
			}
		})

		t.Run("workspace_"+tc.name, func(t *testing.T) {
			cfgDir := t.TempDir()
			wsDir := t.TempDir()
			if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			store := jsonc.NewStore(cfgDir)
			prof, _, err := store.LoadEffective(wsDir, "")
			if err == nil {
				t.Fatalf("workspace LoadEffective(%s) succeeded unexpectedly, want AST validation error", tc.name)
			}
			if config.ResolveEffectiveAgyLocalDb(prof, config.Profile{}, "agy", err) {
				t.Fatalf("ResolveEffectiveAgyLocalDb(ws %s) returned true on load error, want fail-closed false", tc.name)
			}
		})
	}

	// Real port sentinel errors and missing explicit --config must all fail closed.
	allowed := config.Profile{Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(true)}}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"ErrWorkspaceConfigInvalid", port.ErrWorkspaceConfigInvalid},
		{"ErrConfigRecoveredFromUndo", port.ErrConfigRecoveredFromUndo},
		{"os.ErrNotExist", os.ErrNotExist},
	} {
		if config.ResolveEffectiveAgyLocalDb(allowed, config.Profile{}, "agy", tc.err) {
			t.Fatalf("ResolveEffectiveAgyLocalDb(%s) = true, want false", tc.name)
		}
	}

	// Missing explicit --config returns error wrapping os.ErrNotExist and fails closed.
	store := jsonc.NewStore(t.TempDir())
	prof, _, err := store.LoadEffective("", filepath.Join(t.TempDir(), "missing.jsonc"))
	if err == nil {
		t.Fatalf("expected error for missing explicit --config")
	}
	if config.ResolveEffectiveAgyLocalDb(prof, config.Profile{}, "agy", err) {
		t.Fatalf("missing explicit --config did not fail closed")
	}

	// Fresh JSONC file via SaveDraft preserves explicit false for behavior.agyLocalDb and context.budgetMode.
	freshDir := t.TempDir()
	freshStore := jsonc.NewStore(freshDir)
	draft := config.Profile{
		Context:  config.ContextSpec{BudgetMode: "physical"},
		Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(false)},
		HostOverrides: map[string]*config.Profile{
			"agy": {Behavior: config.BehaviorSpec{AgyLocalDb: boolPtr(false)}},
		},
	}
	if _, err := freshStore.SaveDraft(false, "", config.Profile{}, draft, "", true); err != nil {
		t.Fatalf("SaveDraft fresh JSONC failed: %v", err)
	}
	rawBytes, err := os.ReadFile(filepath.Join(freshDir, "config.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	rawText := string(rawBytes)
	if !strings.Contains(rawText, `"agyLocalDb": false`) || !strings.Contains(rawText, `"budgetMode": "physical"`) {
		t.Fatalf("fresh JSONC missing explicit false / physical:\n%s", rawText)
	}
	reloaded, _, err := freshStore.LoadEffective("", "")
	if err != nil {
		t.Fatalf("reload fresh JSONC failed: %v", err)
	}
	if reloaded.ContextBudgetMode() != "physical" || reloaded.AgyLocalDbEnabled() {
		t.Fatalf("reloaded profile mismatch: budgetMode=%q agyLocalDb=%v", reloaded.ContextBudgetMode(), reloaded.AgyLocalDbEnabled())
	}
}
