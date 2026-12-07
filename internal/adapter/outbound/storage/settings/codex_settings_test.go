package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/maverick/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/maverick/agent-hud/internal/port"
)

func TestCodexWireUnwirePreservesCommentsProtectsForeignAndRestoresBackup(t *testing.T) {
	tmp := t.TempDir()
	codexHome := filepath.Join(tmp, "codex-home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(codexHome, "config.toml")
	initial := `# User global Codex settings
model = "gpt-5.4"

# Work profile (must stay untouched)
[profiles.work]
model = "o3"

[tui]
# Keep built-in item preference comment
status_line = ["model-with-reasoning", "current-dir"]
status_line_provider = { server = "other-hud", tool = "statusline" }
`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
		"HOME":          tmp,
		"XDG_DATA_HOME": dataDir,
		"CODEX_HOME":    codexHome,
	}))
	binPath := filepath.Join(dataDir, "agent-hud", "bin", "agent-hud")

	// 1. Wire without --replace MUST fail with ErrForeignStatusLine and leave file byte-identical.
	if _, err := store.Wire("codex", binPath, false); !errors.Is(err, port.ErrForeignStatusLine) {
		t.Fatalf("Wire without --replace err = %v, want ErrForeignStatusLine", err)
	}
	afterReject, _ := os.ReadFile(cfgPath)
	if string(afterReject) != initial {
		t.Fatalf("file modified on rejected wire:\ngot:\n%s\nwant:\n%s", string(afterReject), initial)
	}

	// 2. Wire with --replace succeeds, preserves comments/profile/0600, and parses cleanly via BurntSushi/toml.
	res, err := store.Wire("codex", binPath, true)
	if err != nil {
		t.Fatalf("Wire --replace failed: %v", err)
	}
	if !res.Replaced || res.BackupPath == "" {
		t.Fatalf("expected Replaced=true and BackupPath set, got %+v", res)
	}

	wiredRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	wiredStr := string(wiredRaw)
	for _, keep := range []string{"# User global Codex settings", "# Work profile (must stay untouched)", "# Keep built-in item preference comment", `[profiles.work]`, `status_line = ["model-with-reasoning", "current-dir"]`} {
		if !strings.Contains(wiredStr, keep) {
			t.Fatalf("wired config.toml lost %q:\n%s", keep, wiredStr)
		}
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(cfgPath)
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("config.toml perm = %o, want 0600", fi.Mode().Perm())
		}
	}

	var parsed map[string]any
	if _, err := toml.Decode(wiredStr, &parsed); err != nil {
		t.Fatalf("wired config.toml invalid TOML: %v\n%s", err, wiredStr)
	}
	features, _ := parsed["features"].(map[string]any)
	if enabled, _ := features["tui_extensions_statusline"].(bool); !enabled {
		t.Fatalf("features.tui_extensions_statusline = %v, want true", features)
	}
	tuiMap, _ := parsed["tui"].(map[string]any)
	prov, _ := tuiMap["status_line_provider"].(map[string]any)
	if prov["server"] != "agent-hud" || prov["tool"] != "statusline" {
		t.Fatalf("tui.status_line_provider = %+v", prov)
	}
	mcps, _ := parsed["mcp_servers"].(map[string]any)
	ahud, _ := mcps["agent-hud"].(map[string]any)
	if ahud["command"] != binPath {
		t.Fatalf("mcp_servers.agent-hud.command = %v, want %q", ahud["command"], binPath)
	}

	st, err := store.Inspect("codex")
	if err != nil || !st.Wired || st.ForeignOwner {
		t.Fatalf("Inspect after wire = %+v, err=%v", st, err)
	}

	// 3. Unwire restores backed-up third-party provider, removes [mcp_servers.agent-hud], and preserves comments.
	unRes, err := store.Unwire("codex")
	if err != nil {
		t.Fatalf("Unwire failed: %v", err)
	}
	if !unRes.RestoredBackup {
		t.Fatalf("expected RestoredBackup=true, got %+v", unRes)
	}
	unwiredRaw, _ := os.ReadFile(cfgPath)
	unwiredStr := string(unwiredRaw)
	for _, keep := range []string{"# User global Codex settings", "# Work profile (must stay untouched)", "# Keep built-in item preference comment"} {
		if !strings.Contains(unwiredStr, keep) {
			t.Fatalf("unwired config.toml lost comment %q:\n%s", keep, unwiredStr)
		}
	}
	var afterUnwire map[string]any
	if _, err := toml.Decode(unwiredStr, &afterUnwire); err != nil {
		t.Fatalf("unwired config.toml invalid TOML: %v\n%s", err, unwiredStr)
	}
	tuiAfter, _ := afterUnwire["tui"].(map[string]any)
	provAfter, _ := tuiAfter["status_line_provider"].(map[string]any)
	if provAfter["server"] != "other-hud" || provAfter["tool"] != "statusline" {
		t.Fatalf("restored status_line_provider = %+v, want other-hud/statusline", provAfter)
	}
	if mcpsAfter, ok := afterUnwire["mcp_servers"].(map[string]any); ok {
		if _, still := mcpsAfter["agent-hud"]; still {
			t.Fatalf("mcp_servers.agent-hud should have been removed: %s", unwiredStr)
		}
	}

	// 4. Subsequent Unwire when third-party provider is active MUST fail with ErrForeignStatusLine.
	if _, err := store.Unwire("codex"); !errors.Is(err, port.ErrForeignStatusLine) {
		t.Fatalf("Unwire with foreign provider err = %v, want ErrForeignStatusLine", err)
	}

	// 5. status_line_provider = "default" MUST NOT trigger foreign conflict on Wire.
	defaultCfg := `[tui]
status_line_provider = "default"
`
	if err := os.WriteFile(cfgPath, []byte(defaultCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Wire("codex", binPath, false); err != nil {
		t.Fatalf("Wire over status_line_provider=\"default\" must succeed without --replace, got: %v", err)
	}
}

func TestCodexTomlMultilineFakeHeaderQuotedTablesSubtablesAndCorruptGuard(t *testing.T) {
	tmp := t.TempDir()
	codexHome := filepath.Join(tmp, "codex-home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(codexHome, "config.toml")
	complexTOML := `# Tricky TOML with multiline string containing fake headers, subtable, quoted table, and dotted keys
instructions = """
[tui]
status_line_provider = "fake"
[mcp_servers.agent-hud]
command = "fake"
"""

features.tui_extensions_statusline = false

[mcp_servers."agent-hud"]
command = "/old/agent-hud"
args = ["mcp"]
enabled = false

[tui.status_line_provider]
server = "foreign-subtable"
tool = "bar"
`
	if err := os.WriteFile(cfgPath, []byte(complexTOML), 0o600); err != nil {
		t.Fatal(err)
	}

	store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
		"HOME":          tmp,
		"XDG_DATA_HOME": dataDir,
		"CODEX_HOME":    codexHome,
	}))
	binPath := filepath.Join(dataDir, "agent-hud", "bin", "agent-hud")

	// Inspect MUST report Wired=false and ForeignOwner=true (also enabled=false).
	stBefore, err := store.Inspect("codex")
	if err != nil {
		t.Fatalf("Inspect complex TOML failed: %v", err)
	}
	if stBefore.Wired || !stBefore.ForeignOwner {
		t.Fatalf("Inspect before wire = %+v, want Wired=false ForeignOwner=true", stBefore)
	}

	// Wire --replace must preserve the multiline string verbatim, clean old subtable & quoted table, and validate cleanly.
	if _, err := store.Wire("codex", binPath, true); err != nil {
		t.Fatalf("Wire --replace on complex TOML failed: %v", err)
	}
	outBytes, _ := os.ReadFile(cfgPath)
	outStr := string(outBytes)

	var parsed map[string]any
	if _, err := toml.Decode(outStr, &parsed); err != nil {
		t.Fatalf("post-wire complex TOML failed parse: %v\n%s", err, outStr)
	}
	wantInstructions := "[tui]\nstatus_line_provider = \"fake\"\n[mcp_servers.agent-hud]\ncommand = \"fake\"\n"
	if parsed["instructions"] != wantInstructions {
		t.Fatalf("multiline instructions corrupted!\ngot:  %q\nwant: %q", parsed["instructions"], wantInstructions)
	}
	stAfter, err := store.Inspect("codex")
	if err != nil || !stAfter.Wired || stAfter.ForeignOwner {
		t.Fatalf("Inspect after wire on complex TOML = %+v, err=%v", stAfter, err)
	}

	// Syntactically invalid TOML must fail without modifying the file.
	corruptTOML := "[tui\nstatus_line_provider = { broken\n"
	if err := os.WriteFile(cfgPath, []byte(corruptTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Wire("codex", binPath, true); err == nil {
		t.Fatalf("expected error on corrupt TOML")
	}
	stillCorrupt, _ := os.ReadFile(cfgPath)
	if string(stillCorrupt) != corruptTOML {
		t.Fatalf("corrupt TOML file should remain untouched on error")
	}
}
