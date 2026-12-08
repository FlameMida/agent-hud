package settings_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

const testBin = "/data/agent-hud/bin/agent-hud"

func isolatedEnv(home, cfgHome string) map[string]string {
	return map[string]string{
		"HOME":                home,
		"USERPROFILE":         home,
		"XDG_CONFIG_HOME":     cfgHome,
		"XDG_DATA_HOME":       filepath.Join(home, "data"),
		"PATH":                "",
		"KIMI_CODE_HOME":      "",
		"QWEN_HOME":           "",
		"CURSOR_CONFIG_DIR":   "",
		"GROK_HOME":           "",
		"COPILOT_HOME":        "",
		"CLAUDE_CONFIG_DIR":   "",
		"CODEX_HOME":          filepath.Join(home, "codex-home"),
		"PI_CODING_AGENT_DIR": "",
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func readFileT(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

// commandHostPaths returns the default settings path for each new host under home.
func commandHostPaths(home, cfgHome string) map[string]string {
	return map[string]string{
		"kimi":    filepath.Join(home, ".kimi-code", "tui.toml"),
		"qwen":    filepath.Join(home, ".qwen", "settings.json"),
		"cursor":  filepath.Join(cfgHome, "cursor", "cli-config.json"),
		"grok":    filepath.Join(home, ".grok", "config.toml"),
		"copilot": filepath.Join(home, ".copilot", "settings.json"),
	}
}

func TestCommandHostWireInspectUnwireRoundTrip(t *testing.T) {
	for _, host := range []string{"kimi", "qwen", "cursor", "grok", "copilot"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))

			// 1. Before wiring: detected once the settings file exists, not wired, no command.
			//    An empty file is the format-neutral "exists but unconfigured" state.
			writeFile(t, sp, "")
			st, err := store.Inspect(host)
			if err != nil {
				t.Fatalf("Inspect: %v", err)
			}
			if !st.Detected || st.Wired || st.ForeignOwner || st.Command != "" {
				t.Fatalf("pre-wire status = %+v", st)
			}
			if st.SettingsPath != sp {
				t.Fatalf("SettingsPath = %q, want %q", st.SettingsPath, sp)
			}
			if st.BackupExists {
				t.Fatalf("no backup expected before wiring: %+v", st)
			}

			// 2. Wire creates the status-line entry pointing at the stable binary.
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{})
			if err != nil {
				t.Fatalf("Wire: %v", err)
			}
			if res.Host != host || res.SettingsPath != sp || res.Replaced {
				t.Fatalf("WireResult = %+v", res)
			}
			wantCmd := testBin + " render --host " + host
			if res.Command != wantCmd {
				t.Fatalf("Command = %q, want %q", res.Command, wantCmd)
			}
			st, err = store.Inspect(host)
			if err != nil {
				t.Fatalf("Inspect after wire: %v", err)
			}
			if !st.Wired || st.ForeignOwner || st.Command != wantCmd {
				t.Fatalf("post-wire status = %+v", st)
			}

			// 3. Re-wiring is idempotent and needs no backup.
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{}); err != nil {
				t.Fatalf("re-wire: %v", err)
			}
			if st, _ := store.Inspect(host); st.BackupExists {
				t.Fatalf("re-wiring own command must not create a backup: %+v", st)
			}

			// 4. Unwire removes the entry and leaves other keys intact.
			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("Unwire: %v", err)
			}
			if un.Host != host || un.RestoredBackup {
				t.Fatalf("UnwireResult = %+v", un)
			}
			st, err = store.Inspect(host)
			if err != nil {
				t.Fatalf("Inspect after unwire: %v", err)
			}
			if st.Wired || st.Command != "" {
				t.Fatalf("post-unwire status = %+v", st)
			}
		})
	}
}

func TestCommandHostWireCreatesMissingFileAndDirectories(t *testing.T) {
	for _, host := range []string{"kimi", "qwen", "cursor", "grok", "copilot"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))

			// Nothing exists yet: Detected=false, Inspect does not create anything.
			st, err := store.Inspect(host)
			if err != nil {
				t.Fatalf("Inspect on missing file: %v", err)
			}
			if st.Detected || st.Wired {
				t.Fatalf("missing-file status = %+v", st)
			}
			if _, err := os.Stat(sp); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("Inspect must not create the settings file")
			}

			res, err := store.WireWithOptions(host, testBin, port.WireOptions{})
			if err != nil {
				t.Fatalf("Wire on missing file: %v", err)
			}
			if res.Replaced || res.BackupPath != "" {
				t.Fatalf("creating a fresh file must not report a replacement: %+v", res)
			}
			fi, err := os.Stat(sp)
			if err != nil {
				t.Fatalf("settings file not created: %v", err)
			}
			if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
				t.Fatalf("new settings file perm = %o, want 0600", fi.Mode().Perm())
			}
			st, err = store.Inspect(host)
			if err != nil || !st.Detected || !st.Wired {
				t.Fatalf("post-create status = %+v err=%v", st, err)
			}
		})
	}
}

func TestCommandHostProtectsForeignStatusLineAndRestoresIt(t *testing.T) {
	type fixture struct {
		existing string
		// foreignCmd is the third-party command planted in the existing document.
		foreignCmd string
	}
	foreign := "/usr/local/bin/other-hud"
	fixtures := map[string]fixture{
		"kimi": {
			existing:   "# Kimi TUI config\n[status_line]\ncommand = \"" + foreign + " --kimi\"\nitems = [\"model\"]\n",
			foreignCmd: foreign + " --kimi",
		},
		"qwen": {
			existing:   "{\n  \"theme\": \"dark\",\n  \"ui\": {\n    \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n    \"showTips\": false\n  }\n}\n",
			foreignCmd: foreign,
		},
		"cursor": {
			existing:   "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\", \"padding\": 2 }\n}\n",
			foreignCmd: foreign,
		},
		"grok": {
			existing:   "# Grok Build config\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + " --grok\"\n\n[ui]\ntheme = \"dark\"\n",
			foreignCmd: foreign + " --grok",
		},
		"copilot": {
			existing:   "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n  \"enableAutoUpdate\": true\n}\n",
			foreignCmd: foreign,
		},
	}
	for host, fx := range fixtures {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, fx.existing)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))

			// Foreign owner is reported by Inspect.
			st, err := store.Inspect(host)
			if err != nil {
				t.Fatalf("Inspect: %v", err)
			}
			if !st.ForeignOwner || st.Wired || st.Command != fx.foreignCmd {
				t.Fatalf("foreign status = %+v, want ForeignOwner=true Command=%q", st, fx.foreignCmd)
			}

			// Wire without --replace refuses and leaves the file byte-identical.
			_, err = store.WireWithOptions(host, testBin, port.WireOptions{})
			if !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("wire without replace err = %v, want ErrForeignStatusLine", err)
			}
			if got := readFileT(t, sp); got != fx.existing {
				t.Fatalf("refused wire mutated settings:\n got: %q\nwant: %q", got, fx.existing)
			}

			// Unwire on a foreign owner also refuses (ownership guard first).
			if _, err := store.Unwire(host); !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("unwire on foreign owner err = %v, want ErrForeignStatusLine", err)
			}
			if got := readFileT(t, sp); got != fx.existing {
				t.Fatalf("refused unwire mutated settings")
			}

			// Wire --replace backs up the whole previous document and swaps the command.
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			if !res.Replaced || res.BackupPath == "" {
				t.Fatalf("WireResult = %+v, want Replaced=true with BackupPath", res)
			}
			st, err = store.Inspect(host)
			if err != nil || !st.Wired || st.ForeignOwner || !st.BackupExists {
				t.Fatalf("post-replace status = %+v err=%v", st, err)
			}

			// Unwire restores the previous document byte-exactly (comments included).
			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if !un.RestoredBackup || un.RestoredCommand != fx.foreignCmd {
				t.Fatalf("UnwireResult = %+v, want restore of %q", un, fx.foreignCmd)
			}
			if got := readFileT(t, sp); got != fx.existing {
				t.Fatalf("restored document differs:\n got: %q\nwant: %q", got, fx.existing)
			}
			if st, _ := store.Inspect(host); st.BackupExists {
				t.Fatalf("backup must be removed after restore: %+v", st)
			}
		})
	}
}

func TestCommandHostPreservesUnrelatedSettingsAndComments(t *testing.T) {
	type check struct {
		host     string
		existing string
		mustKeep []string
	}
	ours := testBin + " render --host "
	checks := []check{
		{"kimi", "# kimi header\n[status_line]\ncommand = \"" + ours + "kimi\"   # inline comment\nitems = [\"model\"]\n\n[other]\nkey = 1\n", []string{"# kimi header", "items = [\"model\"]", "[other]", "key = 1"}},
		{"grok", "# grok header\n[ui.status_line]\ncommand = \"" + ours + "grok\"\n\n[ui]\ntheme = \"dark\"\n\n[agent]\nmodel = \"grok-4\"\n", []string{"# grok header", "theme = \"dark\"", "[agent]", "model = \"grok-4\""}},
		{"qwen", "{\n  \"theme\": \"dark\",\n  \"ui\": { \"showTips\": false, \"statusLine\": { \"type\": \"command\", \"command\": \"" + ours + "qwen\" } }\n}\n", []string{`"theme": "dark"`, `"showTips": false`}},
		{"cursor", "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + ours + "cursor\" },\n  \"notifications\": { \"enabled\": true }\n}\n", []string{`"version": 1`, `"enabled": true`}},
		// The "// status line lives here" comment introduces agent-hud's own key, so it is removed
		// together with the key; every other comment and setting must survive the round trip.
		{"copilot", "// header comment\n{\n  // status line lives here\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + ours + "copilot\" },\n  \"enableAutoUpdate\": true // trailing\n}\n", []string{"// header comment", `"enableAutoUpdate": true`, "// trailing"}},
	}
	for _, tc := range checks {
		t.Run(tc.host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[tc.host]
			writeFile(t, sp, tc.existing)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))

			if _, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{}); err != nil {
				t.Fatalf("wire: %v", err)
			}
			got := readFileT(t, sp)
			for _, keep := range tc.mustKeep {
				if !strings.Contains(got, keep) {
					t.Errorf("wired %s lost %q:\n%s", tc.host, keep, got)
				}
			}
			if !strings.Contains(got, "render --host "+tc.host) {
				t.Fatalf("wired %s missing render command:\n%s", tc.host, got)
			}
			// Unwire removes only agent-hud's entry.
			if _, err := store.Unwire(tc.host); err != nil {
				t.Fatalf("unwire: %v", err)
			}
			got = readFileT(t, sp)
			if strings.Contains(got, "agent-hud") {
				t.Fatalf("unwired %s still references agent-hud:\n%s", tc.host, got)
			}
			for _, keep := range tc.mustKeep {
				if !strings.Contains(got, keep) {
					t.Errorf("unwired %s lost %q:\n%s", tc.host, keep, got)
				}
			}
		})
	}
}

func TestCommandHostWireWritesValidDocuments(t *testing.T) {
	for _, host := range []string{"kimi", "qwen", "cursor", "grok", "copilot"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{}); err != nil {
				t.Fatalf("wire: %v", err)
			}
			raw := readFileT(t, sp)
			switch host {
			case "kimi", "grok":
				var doc map[string]any
				if _, err := toml.Decode(raw, &doc); err != nil {
					t.Fatalf("wired TOML is invalid: %v\n%s", err, raw)
				}
				section := "status_line"
				if host == "grok" {
					ui, ok := doc["ui"].(map[string]any)
					if !ok {
						t.Fatalf("wired grok config lacks [ui]: %s", raw)
					}
					if typ, _ := ui["status_line"].(map[string]any)["type"].(string); typ != "command" {
						t.Fatalf("grok ui.status_line.type = %q, want command:\n%s", typ, raw)
					}
					section = "status_line"
					_ = section
					if cmd, _ := ui["status_line"].(map[string]any)["command"].(string); !strings.HasSuffix(cmd, "render --host grok") {
						t.Fatalf("grok ui.status_line.command = %q:\n%s", cmd, raw)
					}
				} else {
					sl, ok := doc["status_line"].(map[string]any)
					if !ok {
						t.Fatalf("wired kimi config lacks [status_line]:\n%s", raw)
					}
					if cmd, _ := sl["command"].(string); !strings.HasSuffix(cmd, "render --host kimi") {
						t.Fatalf("kimi status_line.command = %q:\n%s", cmd, raw)
					}
				}
			default:
				var doc map[string]any
				if err := json.Unmarshal([]byte(strings.TrimPrefix(raw, "//")), &doc); err != nil {
					// copilot writes JSONC; a fresh file has no comments so strict JSON parses.
					t.Fatalf("wired JSON is invalid: %v\n%s", err, raw)
				}
				var sl map[string]any
				if host == "qwen" {
					ui, _ := doc["ui"].(map[string]any)
					sl, _ = ui["statusLine"].(map[string]any)
				} else {
					sl, _ = doc["statusLine"].(map[string]any)
				}
				if sl == nil {
					t.Fatalf("wired %s lacks statusLine:\n%s", host, raw)
				}
				if sl["type"] != "command" {
					t.Fatalf("statusLine.type = %v, want command", sl["type"])
				}
				if host == "qwen" && sl["respectUserColors"] != true {
					t.Fatalf("qwen statusLine must set respectUserColors=true so ANSI is not dimmed: %v", sl)
				}
			}
		})
	}
}

func TestCommandHostCorruptFileIsNeverModified(t *testing.T) {
	corrupt := map[string]string{
		"kimi":    "[status_line\ncommand = \"x\"\n",
		"grok":    "[ui.status_line\ncommand = \"x\"\n",
		"qwen":    "{ \"ui\": { \"statusLine\": ",
		"cursor":  "{ \"statusLine\": { \"command\": ",
		"copilot": "{ /* unterminated\n",
	}
	for host, content := range corrupt {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, content)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))

			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err == nil {
				t.Fatalf("wire on corrupt %s settings must fail", host)
			}
			if _, err := store.Unwire(host); err == nil {
				t.Fatalf("unwire on corrupt %s settings must fail", host)
			}
			_, err := store.Inspect(host)
			if err == nil {
				t.Fatalf("inspect on corrupt %s settings must fail", host)
			}
			if got := readFileT(t, sp); got != content {
				t.Fatalf("corrupt %s settings were modified:\n got: %q\nwant: %q", host, got, content)
			}
		})
	}
}

func TestCommandHostEnvOverridesRelocateSettings(t *testing.T) {
	cases := []struct {
		host    string
		envKey  string
		envVal  string
		wantRel string
	}{
		{"kimi", "KIMI_CODE_HOME", "/custom/kimi", "tui.toml"},
		{"qwen", "QWEN_HOME", "/custom/qwen", "settings.json"},
		{"grok", "GROK_HOME", "/custom/grok", "config.toml"},
		{"copilot", "COPILOT_HOME", "/custom/copilot", "settings.json"},
		{"cursor", "CURSOR_CONFIG_DIR", "/custom/cursor", "cli-config.json"},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			home := t.TempDir()
			env := isolatedEnv(home, filepath.Join(home, "xdg-config"))
			env[tc.envKey] = tc.envVal
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			st, err := store.Inspect(tc.host)
			if err != nil {
				t.Fatalf("Inspect: %v", err)
			}
			want := filepath.Join(tc.envVal, tc.wantRel)
			if st.SettingsPath != want {
				t.Fatalf("SettingsPath = %q, want %q", st.SettingsPath, want)
			}
		})
	}
	// Cursor also honours XDG_CONFIG_HOME/cursor.
	t.Run("cursor xdg", func(t *testing.T) {
		home := t.TempDir()
		env := isolatedEnv(home, filepath.Join(home, "xdg-config"))
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		st, _ := store.Inspect("cursor")
		if want := filepath.Join(home, "xdg-config", "cursor", "cli-config.json"); st.SettingsPath != want {
			t.Fatalf("SettingsPath = %q, want %q", st.SettingsPath, want)
		}
	})
}

func TestCommandHostDetectsBinaryInPath(t *testing.T) {
	home := t.TempDir()
	env := isolatedEnv(home, filepath.Join(home, "xdg-config"))
	binDir := t.TempDir()
	name := "kimi"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env["PATH"] = binDir
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	st, err := store.Inspect("kimi")
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if !st.Detected {
		t.Fatalf("expected kimi Detected=true with binary on PATH, got %+v", st)
	}
}

func TestCommandHostQuotedBinaryPath(t *testing.T) {
	home := t.TempDir()
	cfgHome := filepath.Join(home, "xdg-config")
	env := isolatedEnv(home, cfgHome)
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	sp := commandHostPaths(home, cfgHome)["grok"]
	if runtime.GOOS == "windows" {
		t.Skip("POSIX quoting rules")
	}
	res, err := store.WireWithOptions("grok", "/opt/my hud/agent-hud", port.WireOptions{})
	if err != nil {
		t.Fatalf("wire: %v", err)
	}
	if !strings.HasPrefix(res.Command, `'/opt/my hud/agent-hud' render --host grok`) {
		t.Fatalf("Command = %q, want single-quoted path", res.Command)
	}
	var doc map[string]any
	if _, err := toml.Decode(readFileT(t, sp), &doc); err != nil {
		t.Fatalf("wired TOML invalid: %v", err)
	}
}

// TestCommandHostCorruptTOMLInspectFails guards against a corrupt TOML file being reported as a
// healthy "not wired" host: every entry point must surface the parse error instead.
func TestCommandHostCorruptTOMLInspectFails(t *testing.T) {
	cases := map[string]string{
		"kimi": "[status_line\ncommand = \"x\"\n",
		"grok": "[ui.status_line\ncommand = \"x\"\n",
	}
	for host, content := range cases {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, content)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			st, err := store.Inspect(host)
			if err == nil {
				t.Fatalf("Inspect on corrupt TOML err = nil, want parse error (status %+v)", st)
			}
			if !strings.Contains(err.Error(), "parse ") {
				t.Fatalf("Inspect error = %v, want it to name the unparsable file", err)
			}
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err == nil {
				t.Fatal("Wire on corrupt TOML must fail")
			}
			if _, err := store.Unwire(host); err == nil {
				t.Fatal("Unwire on corrupt TOML must fail")
			}
		})
	}
}

// TestCommandHostUnwireKeepsSiblingTOMLKeys verifies that unwiring deletes only agent-hud's own
// keys, so a user who placed additional settings in the same table does not lose them.
func TestCommandHostUnwireKeepsSiblingTOMLKeys(t *testing.T) {
	ours := testBin + " render --host "
	cases := map[string]struct{ before, keep, gone string }{
		"kimi": {
			before: "# Kimi TUI\n[status_line]\ncommand = \"" + ours + "kimi\"\nitems = [\"model\"]\nrefresh_ms = 250\n\n[other]\nkey = 1\n",
			keep:   "items = [\"model\"]",
			gone:   "render --host kimi",
		},
		"grok": {
			before: "[ui.status_line]\ntype = \"command\"\ncommand = \"" + ours + "grok\"\nrefresh_ms = 250\n\n[ui]\ntheme = \"dark\"\n",
			keep:   "refresh_ms = 250",
			gone:   "render --host grok",
		},
	}
	for host, tc := range cases {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, tc.before)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			if _, err := store.Unwire(host); err != nil {
				t.Fatalf("unwire: %v", err)
			}
			got := readFileT(t, sp)
			if !strings.Contains(got, tc.keep) {
				t.Fatalf("unwire dropped sibling key %q:\n%s", tc.keep, got)
			}
			if strings.Contains(got, tc.gone) || strings.Contains(got, "agent-hud") {
				t.Fatalf("unwire left agent-hud command behind:\n%s", got)
			}
			if host == "grok" && strings.Contains(got, "type = \"command\"") {
				t.Fatalf("unwire left grok's status_line.type behind:\n%s", got)
			}
			var doc map[string]any
			if _, err := toml.Decode(got, &doc); err != nil {
				t.Fatalf("unwired TOML invalid: %v\n%s", err, got)
			}
		})
	}
}

// TestCommandHostEmptyTableHeaderRemovedAfterUnwire verifies that a table agent-hud created from
// scratch disappears completely once its only keys are gone.
func TestCommandHostEmptyTableHeaderRemovedAfterUnwire(t *testing.T) {
	for _, host := range []string{"kimi", "grok"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, "# my config\n\n[other]\nkey = 1\n")
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{}); err != nil {
				t.Fatalf("wire: %v", err)
			}
			if _, err := store.Unwire(host); err != nil {
				t.Fatalf("unwire: %v", err)
			}
			got := readFileT(t, sp)
			if strings.Contains(got, "status_line") || strings.Contains(got, "agent-hud") {
				t.Fatalf("unwire left an empty status-line table behind:\n%s", got)
			}
			if !strings.Contains(got, "# my config") || !strings.Contains(got, "key = 1") {
				t.Fatalf("unwire lost unrelated content:\n%s", got)
			}
		})
	}
}

// TestCommandHostUnwireKeepsChangesMadeAfterWiring is the data-loss guard for the restore path:
// settings a user added between wire and unwire MUST survive, while the third-party status line
// comes back. The byte-exact backup is only replayed when nothing else changed.
func TestCommandHostUnwireKeepsChangesMadeAfterWiring(t *testing.T) {
	foreign := "/usr/local/bin/other-hud"
	type fx struct{ before, afterWire string }
	cases := map[string]fx{
		"kimi": {
			before:    "# Kimi TUI\n[status_line]\ncommand = \"" + foreign + " --kimi\"\nitems = [\"model\"]\n",
			afterWire: "# Kimi TUI\n[status_line]\ncommand = \"" + foreign + " --kimi\"\nitems = [\"model\"]\n\n[ui]\ntheme = \"light\"   # added later\n",
		},
		"grok": {
			before:    "[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + " --grok\"\n\n[ui]\ntheme = \"dark\"\n",
			afterWire: "[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + " --grok\"\n\n[ui]\ntheme = \"dark\"\n\n[agent]\nmodel = \"grok-4\"   # added later\n",
		},
		"qwen": {
			before:    "{\n  \"theme\": \"dark\",\n  \"ui\": { \"showTips\": false, \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" } }\n}\n",
			afterWire: "{\n  \"theme\": \"light\",\n  \"ui\": { \"showTips\": true, \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" } },\n  \"newSetting\": 42\n}\n",
		},
		"cursor": {
			before:    "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\", \"padding\": 2 },\n  \"notifications\": { \"enabled\": true }\n}\n",
			afterWire: "{\n  \"version\": 2,\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\", \"padding\": 2 },\n  \"notifications\": { \"enabled\": false },\n  \"addedLater\": \"yes\"\n}\n",
		},
		"copilot": {
			before:    "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n  \"enableAutoUpdate\": true\n}\n",
			afterWire: "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n  \"enableAutoUpdate\": false,\n  // added later\n  \"addedLater\": \"yes\"\n}\n",
		},
	}
	for host, tc := range cases {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, tc.before)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			// The user (or the host itself) edits the file after wiring: swap in the "afterWire"
			// document but keep agent-hud's own status line as the current owner.
			wiredCmd := testBin + " render --host " + host
			edited := tc.afterWire
			edited = strings.Replace(edited, foreign+" --"+host, wiredCmd, 1)
			edited = strings.Replace(edited, `"`+foreign+`"`, `"`+wiredCmd+`"`, 1)
			if !strings.Contains(edited, "agent-hud") {
				t.Fatalf("test setup: could not inject wired command into afterWire for %s", host)
			}
			writeFile(t, sp, edited)

			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if !un.RestoredBackup || !strings.Contains(un.RestoredCommand, "other-hud") {
				t.Fatalf("UnwireResult = %+v, want restore of the foreign command", un)
			}
			got := readFileT(t, sp)
			if strings.Contains(got, "agent-hud") {
				t.Fatalf("unwire left agent-hud in %s:\n%s", host, got)
			}
			if !strings.Contains(got, foreign) {
				t.Fatalf("unwire did not restore the foreign command in %s:\n%s", host, got)
			}
			// Settings added after wiring survive.
			for _, added := range []string{"theme = \"light\"", "model = \"grok-4\"", "\"newSetting\": 42", "\"version\": 2", "\"addedLater\": \"yes\""} {
				if strings.Contains(edited, added) && !strings.Contains(got, added) {
					t.Fatalf("unwire discarded a change made after wiring (%s) in %s:\n%s", added, host, got)
				}
			}
			// And the result must still be a valid document for the host.
			switch host {
			case "kimi", "grok":
				var doc map[string]any
				if _, err := toml.Decode(got, &doc); err != nil {
					t.Fatalf("restored TOML invalid: %v\n%s", err, got)
				}
			default:
				strict, sErr := jsonc.StandardizeToJSON([]byte(got))
				if sErr != nil {
					t.Fatalf("restored JSON invalid: %v\n%s", sErr, got)
				}
				var doc map[string]json.RawMessage
				if err := json.Unmarshal(strict, &doc); err != nil {
					t.Fatalf("restored JSON invalid: %v\n%s", err, got)
				}
			}
			if st, _ := store.Inspect(host); !st.ForeignOwner || st.BackupExists {
				t.Fatalf("post-restore status = %+v, want ForeignOwner=true and no backup", st)
			}
		})
	}
}

// TestCommandHostWireInlineTable covers kimi/grok configs that define the status line as a TOML
// inline table (`status_line = { command = "..." }`), which must be edited in place, never duplicated.
func TestCommandHostWireInlineTable(t *testing.T) {
	cases := map[string]struct{ before string }{
		"kimi": {before: "status_line = { command = \"/old/agent-hud render --host kimi\" }\n"},
		"grok": {before: "[ui]\nstatus_line = { command = \"/old/agent-hud render --host grok\" }\ntheme = \"dark\"\n"},
	}
	for host, tc := range cases {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, tc.before)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			res, err := store.WireWithOptions(host, testBin, port.WireOptions{})
			if err != nil {
				t.Fatalf("wire over inline table: %v", err)
			}
			got := readFileT(t, sp)
			if strings.Count(got, "command =") != 1 {
				t.Fatalf("inline table edit duplicated the command key:\n%s", got)
			}
			var doc map[string]any
			if _, err := toml.Decode(got, &doc); err != nil {
				t.Fatalf("edited inline table invalid: %v\n%s", err, got)
			}
			st, err := store.Inspect(host)
			if err != nil || !st.Wired || st.Command != res.Command {
				t.Fatalf("inspect after inline wire = %+v err=%v (want Wired with %q)", st, err, res.Command)
			}
			if host == "grok" {
				ui, _ := doc["ui"].(map[string]any)
				sl, _ := ui["status_line"].(map[string]any)
				if sl["type"] != "command" || sl["theme"] != nil {
					t.Fatalf("grok inline status_line = %v", sl)
				}
			}
			// Unwire removes the inline entry (and the assignment when it becomes empty).
			if _, err := store.Unwire(host); err != nil {
				t.Fatalf("unwire inline table: %v", err)
			}
			after := readFileT(t, sp)
			if strings.Contains(after, "agent-hud") || strings.Contains(after, "status_line") {
				t.Fatalf("unwire left the inline status_line behind:\n%s", after)
			}
			if host == "grok" && !strings.Contains(after, "theme = \"dark\"") {
				t.Fatalf("unwire dropped sibling [ui] settings:\n%s", after)
			}
		})
	}
}

// TestCommandHostInlineTableKeepsSiblingKeys: an inline status_line table with extra keys keeps them.
func TestCommandHostInlineTableKeepsSiblingKeys(t *testing.T) {
	home := t.TempDir()
	cfgHome := filepath.Join(home, "xdg-config")
	sp := commandHostPaths(home, cfgHome)["kimi"]
	writeFile(t, sp, "status_line = { command = \"/old/agent-hud render --host kimi\", refresh_ms = 250, enabled = true }\n")
	store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
	if _, err := store.WireWithOptions("kimi", testBin, port.WireOptions{}); err != nil {
		t.Fatalf("wire: %v", err)
	}
	wired := readFileT(t, sp)
	if strings.Count(wired, "command =") != 1 || !strings.Contains(wired, "refresh_ms = 250") {
		t.Fatalf("inline wire lost siblings or duplicated command:\n%s", wired)
	}
	if _, err := store.Unwire("kimi"); err != nil {
		t.Fatalf("unwire: %v", err)
	}
	after := readFileT(t, sp)
	if strings.Contains(after, "agent-hud") {
		t.Fatalf("unwire left agent-hud behind:\n%s", after)
	}
	if !strings.Contains(after, "refresh_ms = 250") || !strings.Contains(after, "enabled = true") {
		t.Fatalf("unwire dropped inline sibling keys:\n%s", after)
	}
	var doc map[string]any
	if _, err := toml.Decode(after, &doc); err != nil {
		t.Fatalf("unwired inline table invalid: %v\n%s", err, after)
	}
}

// TestCommandHostUnwireOnBlankFileIsNoop: a 0-byte settings file must not fail or be rewritten.
func TestCommandHostUnwireOnBlankFileIsNoop(t *testing.T) {
	for _, host := range []string{"kimi", "qwen", "cursor", "grok", "copilot"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, "")
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire on blank %s: %v", host, err)
			}
			if un.RestoredBackup {
				t.Fatalf("blank file must not report a restore: %+v", un)
			}
			if fi, err := os.Stat(sp); err != nil || fi.Size() != 0 {
				t.Fatalf("blank file was rewritten (size=%v err=%v)", fi, err)
			}
		})
	}
}
