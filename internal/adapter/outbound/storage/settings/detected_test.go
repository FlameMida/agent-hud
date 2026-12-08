package settings_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
)

func TestHostSettingsInspectDetectedFlag(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(`{}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
		"HOME":        home,
		"USERPROFILE": home,
		"CODEX_HOME":  filepath.Join(home, ".codex"),
		"PATH":        "",
	}))

	claudeStatus, err := store.Inspect("claude")
	if err != nil {
		t.Fatalf("Inspect claude failed: %v", err)
	}
	if !claudeStatus.Detected {
		t.Fatalf("expected claude Detected=true when ~/.claude/settings.json exists, got %+v", claudeStatus)
	}

	for _, host := range []string{"agy", "pi", "codex", "kimi", "qwen", "cursor", "grok", "copilot"} {
		st, err := store.Inspect(host)
		if err != nil {
			t.Fatalf("Inspect %s failed: %v", host, err)
		}
		if st.Detected {
			t.Fatalf("expected %s Detected=false in isolated env without config or binary, got %+v", host, st)
		}
	}
}
