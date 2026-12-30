package claude_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

func TestClaudeNormalizeNumericUnixResetsAtAndOfficialEffortLevel(t *testing.T) {
	// 1. Official numeric Unix resets_at + top-level effort.level + thinking.enabled:true.
	rawNumeric := []byte(`{
		"model": {"id": "claude-opus-4-6", "display_name": "Opus 4.6"},
		"effort": {"level": "xhigh"},
		"thinking": {"enabled": true},
		"rate_limits": {
			"five_hour": {
				"used_percentage": 42,
				"resets_at": 1797160000
			}
		}
	}`)
	n := claude.NewNormalizer()
	st, err := n.Normalize(rawNumeric, nil)
	if err != nil {
		t.Fatalf("Normalize with numeric resets_at failed: %v", err)
	}
	if st.Model.Effort != "xhigh" {
		t.Errorf("Model.Effort = %q, want xhigh", st.Model.Effort)
	}
	if len(st.Quotas) != 1 || st.Quotas[0].ResetAtUnix != 1797160000 {
		t.Fatalf("Quotas = %+v, want 1 bucket with ResetAtUnix=1797160000", st.Quotas)
	}

	// 2. Legacy RFC3339 string resets_at remains supported.
	rawRFC := []byte(`{
		"model": {"id": "claude-opus-4-6", "display_name": "Opus 4.6"},
		"rate_limits": {
			"five_hour": {
				"used_percentage": 55,
				"resets_at": "2026-12-13T11:06:40Z"
			}
		}
	}`)
	stRFC, err := n.Normalize(rawRFC, nil)
	if err != nil {
		t.Fatalf("Normalize with RFC3339 resets_at failed: %v", err)
	}
	if len(stRFC.Quotas) != 1 || stRFC.Quotas[0].ResetAtUnix != 1797160000 {
		t.Fatalf("RFC3339 Quotas = %+v, want ResetAtUnix=1797160000", stRFC.Quotas)
	}
}

func TestClaudeEffortFiveTierChainAndDisabledStop(t *testing.T) {
	cfgDir := t.TempDir()
	settingsPath := filepath.Join(cfgDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{
		"effortLevel": "medium",
		"modelSettings": {
			"claude-opus-4-6": {"effortLevel": "high"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cache := claude.NewSettingsEffortCache()
	envWithCfg := map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}
	envWithLevel := map[string]string{
		"CLAUDE_CONFIG_DIR":        cfgDir,
		"CLAUDE_CODE_EFFORT_LEVEL": "xhigh",
	}
	boolTrue := true
	boolFalse := false

	// Tier 1 > Tier 2 > Tier 3 > Tier 4 modelSettings > Tier 4 top effortLevel > Tier 5 model suffix.
	if got := claude.ResolveEffort("max", "low", &boolTrue, "high", envWithLevel, "claude-opus-4-6-low", cache); got != "max" {
		t.Errorf("Tier 1 stdin effort = %q, want max", got)
	}
	if got := claude.ResolveEffort("", "", &boolTrue, "high", envWithLevel, "claude-opus-4-6-low", cache); got != "high" {
		t.Errorf("Tier 2 transcript effort = %q, want high", got)
	}
	if got := claude.ResolveEffort("", "", &boolTrue, "", envWithLevel, "claude-opus-4-6-low", cache); got != "xhigh" {
		t.Errorf("Tier 3 env CLAUDE_CODE_EFFORT_LEVEL = %q, want xhigh", got)
	}
	if got := claude.ResolveEffort("", "", &boolTrue, "", envWithCfg, "claude-opus-4-6", cache); got != "high" {
		t.Errorf("Tier 4 modelSettings[modelID] = %q, want high", got)
	}
	if got := claude.ResolveEffort("", "", &boolTrue, "", envWithCfg, "claude-sonnet-4-5", cache); got != "medium" {
		t.Errorf("Tier 4 top-level effortLevel = %q, want medium", got)
	}
	// Tier 5 model suffix when no higher tier set.
	emptyCfgEnv := map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()}
	if got := claude.ResolveEffort("", "", nil, "", emptyCfgEnv, "claude-opus-4-6-xhigh", cache); got != "xhigh" {
		t.Errorf("Tier 5 model suffix = %q, want xhigh", got)
	}

	// Explicit disabled ("off") in stdin MUST immediately halt fallback (even if thinking="high" and settings="high").
	if got := claude.ResolveEffort("off", "high", &boolTrue, "max", envWithLevel, "claude-opus-4-6-max", cache); got != "" {
		t.Errorf("stdin effort=off leaked fallback %q, want empty", got)
	}

	// thinking.enabled=false MUST halt fallback; thinking.enabled=true MUST NOT fabricate a level.
	if got := claude.ResolveEffort("", "high", &boolFalse, "max", envWithLevel, "claude-opus-4-6-max", cache); got != "" {
		t.Errorf("thinking.enabled=false leaked fallback %q, want empty", got)
	}
	if got := claude.ResolveEffort("", "", &boolTrue, "", emptyCfgEnv, "claude-opus-4-6", cache); got != "" {
		t.Errorf("thinking.enabled=true fabricated %q, want empty", got)
	}

	// Corrupt settings.json must never fail and must fall back cleanly (or env wins above it).
	badDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(badDir, "settings.json"), []byte("{ BROKEN JSON"), 0o600)
	if got := claude.ResolveEffort("", "", nil, "", map[string]string{
		"CLAUDE_CONFIG_DIR":        badDir,
		"CLAUDE_CODE_EFFORT_LEVEL": "low",
	}, "claude-opus-4-6", cache); got != "low" {
		t.Errorf("corrupt settings.json with env fallback = %q, want low", got)
	}
	if got := claude.ResolveEffort("", "", nil, "", map[string]string{
		"CLAUDE_CONFIG_DIR": badDir,
	}, "claude-opus-4-6-high", cache); got != "high" {
		t.Errorf("corrupt settings.json with suffix fallback = %q, want high", got)
	}
}

func TestBoundedHostClaudeEffortConfig(t *testing.T) {
	cfgDir := t.TempDir()
	prefix := `{"effortLevel":"xhigh"}`
	oversized := prefix + strings.Repeat(" ", int(paths.MaxConfigFileBytes)-len(prefix)+1)
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(oversized), 0o600); err != nil {
		t.Fatal(err)
	}
	cache := claude.NewSettingsEffortCache()
	modEff, topEff := cache.Lookup(map[string]string{"CLAUDE_CONFIG_DIR": cfgDir}, "claude-opus-4-6")
	if modEff != "" || topEff != "" {
		t.Fatalf("oversized >4MiB Claude settings.json was not ignored: got (%q, %q)", modEff, topEff)
	}
}
