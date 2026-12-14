package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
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

// A pending provider backup must not make Unwire impossible. When the user has
// since redefined the table the backup would be restored into, in a form the
// editor refuses to touch (so the restore cannot be done safely), Unwire must
// still remove agent-hud's own keys and keep the backup file for the user to
// restore by hand — instead of failing forever with a *wire* error and leaving
// [mcp_servers.agent-hud] in place.
func TestCodexUnwireStillRemovesOwnedKeysWhenBackupRestoreIsImpossible(t *testing.T) {
	for _, tc := range []struct{ name, redefined string }{
		{"tui is a multi-line array", "tui = [\n  1,\n]\n"},
		{"tui is a scalar", "tui = \"x\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			codexHome := filepath.Join(tmp, "codex-home")
			dataDir := filepath.Join(tmp, "data")
			if err := os.MkdirAll(codexHome, 0o700); err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(codexHome, "config.toml")
			if err := os.WriteFile(cfgPath, []byte("[tui]\nstatus_line_provider = { server = \"other-hud\", tool = \"statusline\" }\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
				"HOME":          tmp,
				"XDG_DATA_HOME": dataDir,
				"CODEX_HOME":    codexHome,
			}))
			binPath := filepath.Join(dataDir, "agent-hud", "bin", "agent-hud")
			wireRes, err := store.Wire("codex", binPath, true)
			if err != nil {
				t.Fatalf("Wire --replace: %v", err)
			}
			if wireRes.BackupPath == "" {
				t.Fatalf("Wire --replace over a foreign provider must leave a backup: %+v", wireRes)
			}

			// The user rewrites the file: agent-hud's keys are still there, but the
			// table the backup would restore into is no longer a table.
			rewritten := tc.redefined + "\n[mcp_servers.agent-hud]\ncommand = " + strconv.Quote(binPath) + "\n"
			if err := os.WriteFile(cfgPath, []byte(rewritten), 0o600); err != nil {
				t.Fatal(err)
			}

			res, err := store.Unwire("codex")
			if err != nil {
				t.Fatalf("Unwire must remove agent-hud's keys even when the provider backup cannot be restored, got: %v", err)
			}
			if res.RestoredBackup {
				t.Fatalf("backup must not be reported as restored: %+v", res)
			}
			// The user must be told that the backup was kept and where, not just see "unwired".
			if !strings.Contains(res.SkippedBackupReason, wireRes.BackupPath) {
				t.Fatalf("SkippedBackupReason must name the kept backup %q, got %q", wireRes.BackupPath, res.SkippedBackupReason)
			}
			after, _ := os.ReadFile(cfgPath)
			var parsed map[string]any
			if _, err := toml.Decode(string(after), &parsed); err != nil {
				t.Fatalf("unwired config.toml invalid TOML: %v\n%s", err, after)
			}
			if mcps, ok := parsed["mcp_servers"].(map[string]any); ok {
				if _, still := mcps["agent-hud"]; still {
					t.Fatalf("mcp_servers.agent-hud must be removed:\n%s", after)
				}
			}
			// The user's own (redefined) value is untouched.
			if !strings.HasPrefix(string(after), tc.redefined) {
				t.Fatalf("user's redefined tui must be left byte-identical:\n%s", after)
			}
			// The backup is kept so the previous provider is not silently lost.
			if _, err := os.Stat(wireRes.BackupPath); err != nil {
				t.Fatalf("backup must be kept for manual restore when it could not be applied: %v", err)
			}
			// Running unwire again is a no-op success, not a permanent failure.
			if _, err := store.Unwire("codex"); err != nil {
				t.Fatalf("second Unwire must succeed: %v", err)
			}
		})
	}
}

// TestCodexUnwireRefusesWhenOwnedKeyIsOutOfReach pins the reviewer's P1: a
// multi-line array elsewhere in the same inline table makes the `tui = {…}`
// assignment span lines, so the line-based deleters skip it and
// tui.status_line_provider — which names agent-hud — survives the edit. The
// old behavior removed [mcp_servers.agent-hud] anyway and exited 0, leaving
// Codex pointing at a server that no longer exists. Unwire must now refuse,
// leave the file byte-identical and keep the backup.
func TestCodexUnwireRefusesWhenOwnedKeyIsOutOfReach(t *testing.T) {
	for _, tc := range []struct{ name, tuiTable string }{
		{"multi-line array sibling", "tui = { status_line_provider = { server = \"agent-hud\", tool = \"statusline\" }, status_line = [\n  \"model\",\n] }\n"},
		{"multi-line array before the provider", "tui = { status_line = [\n  \"model\",\n], status_line_provider = { server = \"agent-hud\", tool = \"statusline\" } }\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			codexHome := filepath.Join(tmp, "codex-home")
			dataDir := filepath.Join(tmp, "data")
			if err := os.MkdirAll(codexHome, 0o700); err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(codexHome, "config.toml")
			store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
				"HOME":          tmp,
				"XDG_DATA_HOME": dataDir,
				"CODEX_HOME":    codexHome,
			}))
			binPath := filepath.Join(dataDir, "agent-hud", "bin", "agent-hud")

			// Wire over a foreign provider so that a backup exists, then rewrite the
			// file the way the user did in the review: the provider is kept (it is
			// agent-hud's) but `tui` now holds a multi-line array.
			if err := os.WriteFile(cfgPath, []byte("[tui]\nstatus_line_provider = { server = \"other-hud\", tool = \"statusline\" }\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			wireRes, err := store.Wire("codex", binPath, true)
			if err != nil {
				t.Fatalf("Wire --replace: %v", err)
			}
			rewritten := tc.tuiTable + "\n[mcp_servers.agent-hud]\ncommand = " + strconv.Quote(binPath) + "\nargs = [\"mcp\"]\n\n[features]\ntui_extensions_statusline = true\n"
			if err := os.WriteFile(cfgPath, []byte(rewritten), 0o600); err != nil {
				t.Fatal(err)
			}

			res, err := store.Unwire("codex")
			if err == nil {
				t.Fatalf("Unwire must refuse when agent-hud's provider cannot be removed, got %+v\nfile:\n%s", res, mustRead(t, cfgPath))
			}
			if !strings.Contains(err.Error(), "status_line_provider") {
				t.Fatalf("the error must name the key that blocks the edit, got: %v", err)
			}
			// The file was not touched, and the backup is still there for a manual restore.
			if got := mustRead(t, cfgPath); got != rewritten {
				t.Fatalf("a refused Unwire must leave config.toml byte-identical\n got: %q\nwant: %q", got, rewritten)
			}
			if _, err := os.Stat(wireRes.BackupPath); err != nil {
				t.Fatalf("backup must be kept when Unwire is refused: %v", err)
			}
		})
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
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

func TestCodexTomlReviewFindingsEdgeCases(t *testing.T) {
	tmp := t.TempDir()
	codexHome := filepath.Join(tmp, "codex-home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(codexHome, "config.toml")
	store := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{
		"HOME":          tmp,
		"XDG_DATA_HOME": dataDir,
		"CODEX_HOME":    codexHome,
	}))
	binPath := filepath.Join(dataDir, "agent-hud", "bin", "agent-hud")

	// 1. H1/H3: Comment right above next section MUST survive unwire + deleteSubtable,
	//    nested [mcp_servers.agent-hud.env] MUST be removed on unwire,
	//    and setKey MUST NOT insert between comment and next [section].
	withCommentBelow := `[tui]
status_line = ["model"]

# Important comment belonging to mcp_servers
[mcp_servers.agent-hud]
command = "` + filepath.ToSlash(binPath) + `"
args = ["mcp"]

[mcp_servers.agent-hud.env]
FOO = "bar"

# Work profile — MUST stay untouched after unwire!
[profiles.work]
model = "o3"
`
	if err := os.WriteFile(cfgPath, []byte(withCommentBelow), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Wire("codex", binPath, false); err != nil {
		t.Fatalf("Wire failed: %v", err)
	}
	afterWireBytes, _ := os.ReadFile(cfgPath)
	afterWireStr := string(afterWireBytes)
	if !strings.Contains(afterWireStr, "# Important comment belonging to mcp_servers\n[mcp_servers.agent-hud]") {
		t.Fatalf("setKey misplaced key between comment and [mcp_servers.agent-hud]:\n%s", afterWireStr)
	}

	if _, err := store.Unwire("codex"); err != nil {
		t.Fatalf("Unwire failed: %v", err)
	}
	afterUnwireBytes, _ := os.ReadFile(cfgPath)
	afterUnwireStr := string(afterUnwireBytes)
	if !strings.Contains(afterUnwireStr, "# Work profile — MUST stay untouched after unwire!") {
		t.Fatalf("deleteSubtable deleted comment belonging to next section:\n%s", afterUnwireStr)
	}
	if strings.Contains(afterUnwireStr, "[mcp_servers.agent-hud.env]") {
		t.Fatalf("nested subtable [mcp_servers.agent-hud.env] leaked after unwire:\n%s", afterUnwireStr)
	}
	stAfterUnwire, err := store.Inspect("codex")
	if err != nil {
		t.Fatalf("Inspect after unwire failed: %v", err)
	}
	if stAfterUnwire.Wired || strings.Contains(stAfterUnwire.StatusMessage, "status_line_provider not configured") {
		t.Fatalf("stale mcp_servers.agent-hud detected after unwire: %+v", stAfterUnwire)
	}

	// 2. H2: Top-level dotted keys for sibling fields (features.unified_exec / tui.notifications) + UTF-8 BOM.
	dottedWithBOM := "\xef\xbb\xbf# BOM header\nmodel = \"gpt-5.4\"\nfeatures.unified_exec = true\ntui.notifications = true\n"
	if err := os.WriteFile(cfgPath, []byte(dottedWithBOM), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Wire("codex", binPath, false); err != nil {
		t.Fatalf("Wire with top-level sibling dotted keys + BOM failed: %v", err)
	}
	stDotted, err := store.Inspect("codex")
	if err != nil || !stDotted.Wired {
		t.Fatalf("Inspect after dotted-key wire = %+v, err=%v", stDotted, err)
	}

	// 3. R2-H1: Multiline string ending with 4 quotes inside array before [tui].
	fourQuotes := "prompts = [\"\"\"Say \"hello\"\"\"\"]\n\n[tui]\nstatus_line_provider = { server = \"other\", tool = \"statusline\" }\n"
	if err := os.WriteFile(cfgPath, []byte(fourQuotes), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Wire("codex", binPath, true); err != nil {
		t.Fatalf("Wire with 4-quote multiline closing delimiter failed: %v", err)
	}

	// 4. R1-M2: Remote HTTP [mcp_servers.agent-hud] (url only, no command) MUST NOT be deleted by unwire.
	remoteMCP := `[mcp_servers.agent-hud]
url = "https://remote.example.com/mcp"
`
	if err := os.WriteFile(cfgPath, []byte(remoteMCP), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Unwire("codex"); err != nil {
		t.Fatalf("Unwire with remote URL server failed: %v", err)
	}
	remoteAfter, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(remoteAfter), `url = "https://remote.example.com/mcp"`) {
		t.Fatalf("unwire wrongly deleted remote HTTP mcp_servers.agent-hud:\n%s", string(remoteAfter))
	}

	// 5. Plugin-enabled inspect + disabled local MCP server check.
	pluginCfg := `[features]
tui_extensions_statusline = true

[tui]
status_line_provider = { server = "agent-hud", tool = "statusline" }

[plugins."agent-hud@agent-hud"]
enabled = true
`
	if err := os.WriteFile(cfgPath, []byte(pluginCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	stPlug, err := store.Inspect("codex")
	if err != nil || !stPlug.Wired {
		t.Fatalf("Inspect with enabled plugin expected Wired=true, got %+v, err=%v", stPlug, err)
	}
}
