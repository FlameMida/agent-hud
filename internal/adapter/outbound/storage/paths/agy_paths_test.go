package paths_test

import (
	"path/filepath"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

func TestAgyCLIConfigDirPrecedenceRelativeRejectAndMissingHome(t *testing.T) {
	base := t.TempDir()
	dir1 := filepath.Join(base, "antigravity-override")
	dir2 := filepath.Join(base, "agy-override")
	dir3 := filepath.Join(base, "gemini-home")
	home := filepath.Join(base, "home")

	// 1. Strict 4-level precedence:
	// ANTIGRAVITY_CLI_CONFIG_DIR > AGY_CONFIG_DIR > GEMINI_CLI_HOME/.gemini/antigravity-cli > HomeDir/.gemini/antigravity-cli
	got := paths.AgyCLIConfigDir(map[string]string{
		"ANTIGRAVITY_CLI_CONFIG_DIR": dir1,
		"AGY_CONFIG_DIR":             dir2,
		"GEMINI_CLI_HOME":            dir3,
		"HOME":                       home,
	})
	if got != filepath.Clean(dir1) {
		t.Fatalf("priority 1 = %q, want %q", got, filepath.Clean(dir1))
	}

	got = paths.AgyCLIConfigDir(map[string]string{
		"AGY_CONFIG_DIR":  dir2,
		"GEMINI_CLI_HOME": dir3,
		"HOME":            home,
	})
	if got != filepath.Clean(dir2) {
		t.Fatalf("priority 2 = %q, want %q", got, filepath.Clean(dir2))
	}

	got = paths.AgyCLIConfigDir(map[string]string{
		"GEMINI_CLI_HOME": dir3,
		"HOME":            home,
	})
	want3 := filepath.Join(filepath.Clean(dir3), ".gemini", "antigravity-cli")
	if got != want3 {
		t.Fatalf("priority 3 = %q, want %q", got, want3)
	}

	got = paths.AgyCLIConfigDir(map[string]string{
		"HOME": home,
	})
	want4 := filepath.Join(filepath.Clean(home), ".gemini", "antigravity-cli")
	if got != want4 {
		t.Fatalf("priority 4 = %q, want %q", got, want4)
	}

	// 2. Relative paths at ANY priority level MUST fail closed to "" without falling back to HOME.
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{
			"relative ANTIGRAVITY_CLI_CONFIG_DIR",
			map[string]string{"ANTIGRAVITY_CLI_CONFIG_DIR": "relative/agy", "AGY_CONFIG_DIR": dir2, "HOME": home},
		},
		{
			"relative AGY_CONFIG_DIR",
			map[string]string{"AGY_CONFIG_DIR": "./agy", "GEMINI_CLI_HOME": dir3, "HOME": home},
		},
		{
			"relative GEMINI_CLI_HOME",
			map[string]string{"GEMINI_CLI_HOME": "rel/gemini", "HOME": home},
		},
		{
			"relative HOME",
			map[string]string{"HOME": "relative/home"},
		},
		{
			"control char in ANTIGRAVITY_CLI_CONFIG_DIR",
			map[string]string{"ANTIGRAVITY_CLI_CONFIG_DIR": dir1 + "\n", "HOME": home},
		},
	} {
		if got := paths.AgyCLIConfigDir(tc.env); got != "" {
			t.Errorf("%s: got %q, want fail-closed empty string", tc.name, got)
		}
	}

	// 3. Missing home directory fails closed to "".
	if got := paths.AgyCLIConfigDir(map[string]string{}); got != "" {
		t.Fatalf("missing home = %q, want empty string", got)
	}
}
