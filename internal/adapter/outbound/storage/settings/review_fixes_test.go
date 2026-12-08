package settings_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestUnwireRefusesToOverwriteNewForeignStatusLineEvenWhenBackupExists(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	settingsPath := filepath.Join(claudeDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"statusLine":{"type":"command","command":"/usr/local/bin/old-hud"}}`), 0o600); err != nil {
		t.Fatalf("write initial: %v", err)
	}

	env := map[string]string{
		"HOME":          home,
		"XDG_DATA_HOME": dataHome,
	}

	// 1. wire --replace creates a backup of /usr/local/bin/old-hud.
	var out, errBuf bytes.Buffer
	if code := cli.Run(context.Background(), []string{"wire", "--host", "claude", "--replace"}, strings.NewReader(""), &out, &errBuf, env); code != 0 {
		t.Fatalf("wire --replace failed: %d %q", code, errBuf.String())
	}

	// 2. User manually switches settings.json to a brand new third-party HUD.
	newForeign := `{"statusLine":{"type":"command","command":"/opt/brand-new-hud"}}`
	if err := os.WriteFile(settingsPath, []byte(newForeign), 0o600); err != nil {
		t.Fatalf("write new foreign: %v", err)
	}

	// 3. unwire MUST refuse with exit code 3 and preserve /opt/brand-new-hud.
	out.Reset()
	errBuf.Reset()
	code := cli.Run(context.Background(), []string{"unwire", "--host", "claude"}, strings.NewReader(""), &out, &errBuf, env)
	if code != 3 {
		t.Fatalf("unwire over new foreign statusLine exit code = %d, want 3 (stderr=%q)", code, errBuf.String())
	}
	after, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read after unwire: %v", err)
	}
	var doc map[string]any
	_ = json.Unmarshal(after, &doc)
	sl, _ := doc["statusLine"].(map[string]any)
	if sl["command"] != "/opt/brand-new-hud" {
		t.Errorf("unwire overwrote new foreign statusLine! got %v, want /opt/brand-new-hud", sl["command"])
	}
}
