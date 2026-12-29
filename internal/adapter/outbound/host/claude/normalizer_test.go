package claude_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestClaudeDetectWidthAndDisklessUTC(t *testing.T) {
	norm := claude.NewNormalizer()

	// 1. DetectWidth: no artificial 20-col floor; cols - 4 <= 0 returns -1; unknown falls back to 120.
	widthCases := []struct {
		name string
		env  map[string]string
		pad  int
		want int
	}{
		{name: "cols=4 sentinel", env: map[string]string{"COLUMNS": "4"}, pad: 0, want: -1},
		{name: "cols=3 sentinel", env: map[string]string{"COLUMNS": "3"}, pad: 0, want: -1},
		{name: "cols=5 real 1", env: map[string]string{"COLUMNS": "5"}, pad: 0, want: 1},
		{name: "cols=6 real 2", env: map[string]string{"COLUMNS": "6"}, pad: 0, want: 2},
		{name: "cols=12 real 8", env: map[string]string{"COLUMNS": "12"}, pad: 0, want: 8},
		{name: "cols=20 real 16", env: map[string]string{"COLUMNS": "20"}, pad: 0, want: 16},
		{name: "cols=104 real 100", env: map[string]string{"COLUMNS": "104"}, pad: 0, want: 100},
		{name: "unknown fallback 120", env: nil, pad: 0, want: 120},
	}
	for _, tc := range widthCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := norm.DetectWidth(nil, tc.env, tc.pad); got != tc.want {
				t.Fatalf("DetectWidth(%v, %d) = %d, want %d", tc.env, tc.pad, got, tc.want)
			}
		})
	}

	// 2. Numeric timezone offset RFC3339 timestamp parses deterministically via UTC.
	rawWithReset := []byte(`{
		"cwd": "/tmp/repo ",
		"model": {"id": "claude-opus-4-6", "display_name": "Opus 4.6"},
		"rate_limits": {
			"five_hour": {
				"used_percentage": 42,
				"resets_at": "2026-12-14T20:00:00+08:00"
			}
		}
	}`)
	wantUnix := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC).Unix()

	// 3. NormalizeDiskless implements port.DisklessNormalizer and skips ~/.claude/settings.json.
	tmpHome := t.TempDir()
	claudeDir := filepath.Join(tmpHome, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{"effortLevel":"xhigh"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"HOME": tmpHome, "COLUMNS": "104"}

	stDisk, err := norm.Normalize(rawWithReset, env)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if stDisk.Model.Effort != "xhigh" {
		t.Fatalf("Normalize should read settings.json effortLevel, got %q", stDisk.Model.Effort)
	}
	if len(stDisk.Quotas) != 1 || stDisk.Quotas[0].ResetAtUnix != wantUnix {
		t.Fatalf("ResetAtUnix = %+v, want %d", stDisk.Quotas, wantUnix)
	}
	if stDisk.Workspace.CWD != "/tmp/repo " || stDisk.Workspace.ProjectName != "repo " {
		t.Fatalf("trailing space CWD must be preserved: got CWD=%q ProjectName=%q", stDisk.Workspace.CWD, stDisk.Workspace.ProjectName)
	}

	var dn port.DisklessNormalizer = norm
	stDiskless, err := dn.NormalizeDiskless(rawWithReset, env)
	if err != nil {
		t.Fatalf("NormalizeDiskless: %v", err)
	}
	if stDiskless.Model.Effort != "" {
		t.Fatalf("NormalizeDiskless must NOT read ~/.claude/settings.json, got Effort=%q", stDiskless.Model.Effort)
	}
	if len(stDiskless.Quotas) != 1 || stDiskless.Quotas[0].ResetAtUnix != wantUnix {
		t.Fatalf("NormalizeDiskless ResetAtUnix = %+v, want %d", stDiskless.Quotas, wantUnix)
	}
	if stDiskless.Workspace.CWD != "/tmp/repo " || stDiskless.Workspace.ProjectName != "repo " {
		t.Fatalf("NormalizeDiskless trailing space CWD must be preserved: got CWD=%q ProjectName=%q", stDiskless.Workspace.CWD, stDiskless.Workspace.ProjectName)
	}

	// Env-only effort (Tier 3) still works diskless.
	envWithEffort := map[string]string{"HOME": tmpHome, "CLAUDE_CODE_EFFORT_LEVEL": "high"}
	stEnvEffort, err := dn.NormalizeDiskless(rawWithReset, envWithEffort)
	if err != nil {
		t.Fatalf("NormalizeDiskless with env effort: %v", err)
	}
	if stEnvEffort.Model.Effort != "high" {
		t.Fatalf("NormalizeDiskless should still resolve env effort, got %q", stEnvEffort.Model.Effort)
	}
}

func TestClaudeNormalizePostCompactUnknownVsExplicitZeroContext(t *testing.T) {
	norm := claude.NewNormalizer()

	// Post-/compact unknown: current_usage=null, used_percentage=null, context_window_size=200000 -> UsedUnknown=true, HasPct=false.
	stUnknown, err := norm.Normalize([]byte(`{
		"context_window": {
			"context_window_size": 200000,
			"current_usage": null,
			"used_percentage": null
		}
	}`), nil)
	if err != nil {
		t.Fatalf("Normalize unknown failed: %v", err)
	}
	if !stUnknown.Context.UsedUnknown || stUnknown.Context.HasPct || stUnknown.Context.Used != 0 || stUnknown.Context.Limit != 200000 {
		t.Fatalf("Claude unknown context mismatch: %+v", stUnknown.Context)
	}

	// Explicit 0%: current_usage=null, used_percentage=0 -> UsedUnknown=true (no measured tokens),
	// HasHostUsed=false, Used=0, HasPct=true, UsedPct=0, HasHostUsedPct=true, HostUsedPct=0, PctSource="host".
	stZero, err := norm.Normalize([]byte(`{
		"context_window": {
			"context_window_size": 200000,
			"current_usage": null,
			"used_percentage": 0
		}
	}`), nil)
	if err != nil {
		t.Fatalf("Normalize explicit zero failed: %v", err)
	}
	if !stZero.Context.UsedUnknown || stZero.Context.HasHostUsed || !stZero.Context.HasPct ||
		stZero.Context.UsedPct != 0 || !stZero.Context.HasHostUsedPct || stZero.Context.HostUsedPct != 0 ||
		stZero.Context.Used != 0 || stZero.Context.PctSource != "host" {
		t.Fatalf("Claude explicit 0%% context mismatch: %+v", stZero.Context)
	}
}

func TestClaudeSettingsAutoCompactWindowHugeExponentGuard(t *testing.T) {
	cfgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"), []byte(`{"autoCompactWindow":1e999999999}`), 0o600); err != nil {
		t.Fatal(err)
	}
	norm := claude.NewNormalizer()
	st, err := norm.Normalize([]byte(`{"model":{"id":"claude-sonnet-5"}}`), map[string]string{
		"CLAUDE_CONFIG_DIR": cfgDir,
	})
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if st.HostContextHints != nil && st.HostContextHints.ClaudeSettingsWindow != 0 {
		t.Fatalf("expected huge-exponent autoCompactWindow to be ignored safely, got %d", st.HostContextHints.ClaudeSettingsWindow)
	}
}
