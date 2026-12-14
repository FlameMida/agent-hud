package settings_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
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
				if host == "grok" {
					ui, ok := doc["ui"].(map[string]any)
					if !ok {
						t.Fatalf("wired grok config lacks [ui]: %s", raw)
					}
					if typ, _ := ui["status_line"].(map[string]any)["type"].(string); typ != "command" {
						t.Fatalf("grok ui.status_line.type = %q, want command:\n%s", typ, raw)
					}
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
	// Cursor also honors XDG_CONFIG_HOME/cursor.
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
	cases := []struct{ name, host, before string }{
		{"kimi", "kimi", "status_line = { command = \"/old/agent-hud render --host kimi\" }\n"},
		{"grok", "grok", "[ui]\nstatus_line = { command = \"/old/agent-hud render --host grok\" }\ntheme = \"dark\"\n"},
		// An empty table of the user's that wire filled: nothing of the user's is left to keep once
		// agent-hud's entry is out, so the line goes with it, the comment at its end included.
		{"kimi filled from an empty table", "kimi", "status_line = {} # note\n\n[other]\nx = 1\n"},
	}
	for _, tc := range cases {
		host := tc.host
		t.Run(tc.name, func(t *testing.T) {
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
			if tc.name == "kimi filled from an empty table" && after != "\n[other]\nx = 1\n" {
				t.Fatalf("unwire of a table wire filled did not write the file it must:\n%q", after)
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

// containsLine reports whether want is a whole, exact line of lines (no trimming, no substring).
func containsLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}

// TestCommandHostUnwireKeepsWhitespaceEditInsideMultilineString is the data-loss guard for edits
// that are invisible to a line-trimming comparison: inside a TOML multi-line basic (triple double
// quote) or literal (triple single quote) string, indentation and blank lines are part of the
// VALUE. A user edit that only touches them must count as "the file changed", so unwire transplants
// the third-party status line into the current file instead of replaying the stale byte-exact
// backup over the edit.
func TestCommandHostUnwireKeepsWhitespaceEditInsideMultilineString(t *testing.T) {
	foreign := "/usr/local/bin/other-hud"
	const (
		basicBody = "  \"\"\"\n    Title\n      body line\n\n    after blank\n  \"\"\"\n"
		litBody   = "  '''\n    Title\n      body line\n\n    after blank\n  '''\n"
	)
	before := map[string]string{
		"kimi": "# Kimi TUI\n[status_line]\ncommand = \"" + foreign + "\"\n\n[prompt]\nbanner =" + basicBody,
		"grok": "# Grok Build config\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + "\"\n\n[ui]\ntheme = \"dark\"\n\n[prompt]\nbanner =" + basicBody,
	}
	cases := []struct {
		name     string
		literal  bool
		from, to string
	}{
		{
			name: "indentation inside basic multi-line string",
			from: "      body line\n",
			to:   "        body line\n",
		},
		{
			name: "blank line inside basic multi-line string",
			from: "      body line\n\n    after blank\n",
			to:   "      body line\n    after blank\n",
		},
		{
			name:    "indentation inside literal multi-line string",
			literal: true,
			from:    "      body line\n",
			to:      "        body line\n",
		},
		{
			name:    "blank line inside literal multi-line string",
			literal: true,
			from:    "      body line\n\n    after blank\n",
			to:      "      body line\n    after blank\n",
		},
	}
	for host, doc := range before {
		for _, tc := range cases {
			t.Run(host+"/"+tc.name, func(t *testing.T) {
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				sp := commandHostPaths(home, cfgHome)[host]
				initial := doc
				if tc.literal {
					initial = strings.Replace(doc, basicBody, litBody, 1)
				}
				writeFile(t, sp, initial)
				store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

				if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
					t.Fatalf("wire --replace: %v", err)
				}
				// Edit only the whitespace inside the multi-line string; agent-hud's entry stays as is.
				wired := readFileT(t, sp)
				if strings.Count(wired, tc.from) != 1 {
					t.Fatalf("test setup: edit anchor %q not unique in wired %s:\n%s", tc.from, host, wired)
				}
				edited := strings.Replace(wired, tc.from, tc.to, 1)
				writeFile(t, sp, edited)

				un, err := store.Unwire(host)
				if err != nil {
					t.Fatalf("unwire: %v", err)
				}
				if !un.RestoredBackup || !strings.Contains(un.RestoredCommand, "other-hud") {
					t.Fatalf("UnwireResult = %+v, want restore of the foreign command", un)
				}
				got := readFileT(t, sp)
				// The third-party status line is back and agent-hud is gone.
				if strings.Contains(got, "agent-hud") {
					t.Fatalf("unwire left agent-hud in %s:\n%s", host, got)
				}
				if !strings.Contains(got, "command = \""+foreign+"\"") {
					t.Fatalf("unwire did not restore the third-party command in %s:\n%s", host, got)
				}
				// The banner value equals the EDITED one: the stale backup was not replayed over
				// the whitespace edit. Decoding is the unambiguous check ("      body line" is a
				// prefix of "        body line", so a substring test would be ambiguous).
				var gotDoc, editedDoc, initialDoc map[string]any
				if _, err := toml.Decode(got, &gotDoc); err != nil {
					t.Fatalf("restored TOML invalid: %v\n%s", err, got)
				}
				if _, err := toml.Decode(edited, &editedDoc); err != nil {
					t.Fatalf("test setup: edited TOML invalid: %v\n%s", err, edited)
				}
				if _, err := toml.Decode(initial, &initialDoc); err != nil {
					t.Fatalf("test setup: initial TOML invalid: %v\n%s", err, initial)
				}
				banner := func(d map[string]any) string {
					prompt, _ := d["prompt"].(map[string]any)
					b, _ := prompt["banner"].(string)
					return b
				}
				if banner(initialDoc) == banner(editedDoc) {
					t.Fatalf("test setup: the edit did not change the banner value:\n%q\n%q", banner(initialDoc), banner(editedDoc))
				}
				if banner(gotDoc) != banner(editedDoc) {
					t.Fatalf("unwire reverted a whitespace edit made inside a multi-line string:\n got banner: %q\nwant banner: %q\nfile:\n%s", banner(gotDoc), banner(editedDoc), got)
				}
				if st, _ := store.Inspect(host); !st.ForeignOwner || st.BackupExists {
					t.Fatalf("post-restore status = %+v, want ForeignOwner=true and no backup", st)
				}
			})
		}
	}
}

// TestCommandHostUnwireReplaysBackupForWhitespaceOnlyChangeOutsideStrings pins the other side of
// the contract: whitespace that a TOML editor may normalize (indentation, blank lines, trailing
// newline OUTSIDE any string) is not a user edit, so the byte-exact backup is still replayed.
func TestCommandHostUnwireReplaysBackupForWhitespaceOnlyChangeOutsideStrings(t *testing.T) {
	foreign := "/usr/local/bin/other-hud"
	before := map[string]string{
		"kimi": "# Kimi TUI\n[status_line]\ncommand = \"" + foreign + "\"\n\n[prompt]\nbanner = \"\"\"\n    Title\n      body line\n  \"\"\"\n",
		"grok": "# Grok Build config\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + "\"\n\n[ui]\ntheme = \"dark\"\n\n[prompt]\nbanner = '''\n    Title\n      body line\n  '''\n",
	}
	for host, doc := range before {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, doc)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			// Re-indent lines, add blank lines and drop the trailing newline, but ONLY outside the
			// multi-line string body (inside it that would be a value change, see the test above).
			// A blank line may also not follow the opener line directly: TOML trims only the first
			// newline after `"""`, so the next line already belongs to the string.
			wired := readFileT(t, sp)
			var edited []string
			inString := false
			for _, line := range strings.Split(strings.TrimSuffix(wired, "\n"), "\n") {
				trimmed := strings.TrimSpace(line)
				opens := !inString && (strings.HasSuffix(trimmed, `"""`) || strings.HasSuffix(trimmed, `'''`)) &&
					strings.Count(trimmed, `"""`)+strings.Count(trimmed, `'''`) == 1
				closes := inString && (strings.HasSuffix(trimmed, `"""`) || strings.HasSuffix(trimmed, `'''`))
				if inString {
					edited = append(edited, line)
					inString = !closes
					continue
				}
				if strings.HasPrefix(line, "command = ") {
					line = "    " + line
				}
				edited = append(edited, line)
				if !opens {
					edited = append(edited, "")
				}
				inString = opens
			}
			editedDoc := strings.TrimSuffix(strings.Join(edited, "\n"), "\n")
			if editedDoc == wired {
				t.Fatalf("test setup: whitespace edit was a no-op for %s", host)
			}
			var wiredDoc, editedValues map[string]any
			if _, err := toml.Decode(wired, &wiredDoc); err != nil {
				t.Fatalf("test setup: wired TOML invalid: %v\n%s", err, wired)
			}
			if _, err := toml.Decode(editedDoc, &editedValues); err != nil {
				t.Fatalf("test setup: edited TOML invalid: %v\n%s", err, editedDoc)
			}
			if !reflect.DeepEqual(wiredDoc, editedValues) {
				t.Fatalf("test setup: whitespace-only edit changed values:\n%s", editedDoc)
			}
			writeFile(t, sp, editedDoc)

			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if !un.RestoredBackup {
				t.Fatalf("UnwireResult = %+v, want a byte-exact restore of the backup", un)
			}
			if got := readFileT(t, sp); got != doc {
				t.Fatalf("whitespace-only change outside strings must replay the backup byte-exactly:\n got: %q\nwant: %q", got, doc)
			}
		})
	}
}

// TestCommandHostUnwireKeepsSemanticallyNeutralEdits pins why the TOML comparison is textual AND
// value-based rather than value-based alone: an edit that decodes to exactly the same values
// (comment text, quote style, key order) is still a user edit, so the stale backup must not be
// replayed over it.
func TestCommandHostUnwireKeepsSemanticallyNeutralEdits(t *testing.T) {
	foreign := "/usr/local/bin/other-hud"
	before := map[string]string{
		"kimi": "# header\n[status_line]\ncommand = \"" + foreign + "\"\n\n[ui]\ntheme = \"dark\"\n\n[extra]\nb = 2\na = 1\n",
		"grok": "# header\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + "\"\n\n[ui]\ntheme = \"dark\"\n\n[extra]\nb = 2\na = 1\n",
	}
	edits := []struct {
		name     string
		from, to string
		// multiline marks an edit whose old lines all still exist afterwards (a reorder), so
		// the old text must be checked as a contiguous block rather than line by line.
		multiline bool
	}{
		{"comment text", "# header", "# header edited", false},
		{"quote style", "theme = \"dark\"", "theme = 'dark'", false},
		{"key order", "b = 2\na = 1", "a = 1\nb = 2", true},
	}
	for host, doc := range before {
		for _, tc := range edits {
			t.Run(host+"/"+tc.name, func(t *testing.T) {
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				sp := commandHostPaths(home, cfgHome)[host]
				writeFile(t, sp, doc)
				store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

				if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
					t.Fatalf("wire --replace: %v", err)
				}
				wired := readFileT(t, sp)
				if strings.Count(wired, tc.from) != 1 {
					t.Fatalf("test setup: edit anchor %q not unique in wired %s:\n%s", tc.from, host, wired)
				}
				edited := strings.Replace(wired, tc.from, tc.to, 1)
				writeFile(t, sp, edited)

				un, err := store.Unwire(host)
				if err != nil {
					t.Fatalf("unwire: %v", err)
				}
				if !un.RestoredBackup || !strings.Contains(un.RestoredCommand, "other-hud") {
					t.Fatalf("UnwireResult = %+v, want restore of the foreign command", un)
				}
				got := readFileT(t, sp)
				// The edit survived: every edited line is still there and the replaced one is not.
				// Lines are matched whole, so "# header" is not confused with "# header edited".
				gotLines := strings.Split(got, "\n")
				for _, line := range strings.Split(tc.to, "\n") {
					if !containsLine(gotLines, line) {
						t.Fatalf("unwire discarded an edit that only differs textually (%s) in %s: %q is gone:\n%s", tc.name, host, line, got)
					}
				}
				// A reorder keeps every line, so only the old block's absence tells it apart.
				if tc.multiline {
					if strings.Contains(got, tc.from) {
						t.Fatalf("unwire reverted an edit that only differs textually (%s) in %s: %q is back:\n%s", tc.name, host, tc.from, got)
					}
				} else {
					for _, line := range strings.Split(tc.from, "\n") {
						if containsLine(gotLines, line) {
							t.Fatalf("unwire reverted an edit that only differs textually (%s) in %s: %q is back:\n%s", tc.name, host, line, got)
						}
					}
				}
				if strings.Contains(got, "agent-hud") {
					t.Fatalf("unwire left agent-hud in %s:\n%s", host, got)
				}
				if !strings.Contains(got, "command = \""+foreign+"\"") {
					t.Fatalf("unwire did not restore the third-party command in %s:\n%s", host, got)
				}
				var decoded map[string]any
				if _, err := toml.Decode(got, &decoded); err != nil {
					t.Fatalf("restored TOML invalid: %v\n%s", err, got)
				}
				if st, _ := store.Inspect(host); !st.ForeignOwner || st.BackupExists {
					t.Fatalf("post-restore status = %+v, want ForeignOwner=true and no backup", st)
				}
			})
		}
	}
}

// commandHostForeignDocs is, per host, a settings document owned by a third-party status-line tool
// before agent-hud ever touched the file.
var commandHostForeignDocs = map[string]string{
	"kimi":    "[status_line]\ncommand = \"/usr/local/bin/other-hud --kimi\"\n",
	"qwen":    "{\n  \"ui\": {\n    \"statusLine\": { \"type\": \"command\", \"command\": \"/usr/local/bin/other-hud\" }\n  }\n}\n",
	"cursor":  "{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/usr/local/bin/other-hud\" }\n}\n",
	"grok":    "[ui.status_line]\ntype = \"command\"\ncommand = \"/usr/local/bin/other-hud --grok\"\n",
	"copilot": "// Copilot CLI settings\n{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/usr/local/bin/other-hud\" }\n}\n",
}

// commandHostDocsWithoutStatusLine is, per host, a valid document of the same format that holds no
// status-line command at all: what the host writes when the user resets its config.
var commandHostDocsWithoutStatusLine = map[string]string{
	"kimi":    "[ui]\ntheme = \"dark\"\n",
	"qwen":    "{\n  \"theme\": \"dark\"\n}\n",
	"cursor":  "{\n  \"version\": 1\n}\n",
	"grok":    "[ui]\ntheme = \"dark\"\n",
	"copilot": "// Copilot CLI settings\n{\n  \"enableAutoUpdate\": true\n}\n",
}

// TestCommandHostUnwireWithoutOwnEntryNeverInjectsStaleBackup is the regression guard for the
// stale-backup injection. A --replace backup may only be restored while the CURRENT document still
// carries agent-hud's own command; that is the one situation in which "put the third-party status
// line back" undoes something agent-hud did. Once the file was rewritten without agent-hud, blanked
// or deleted, there is nothing of agent-hud's to take out, so unwire must leave the file byte-identical
// (or absent) instead of transplanting a status line agent-hud is no longer part of.
func TestCommandHostUnwireWithoutOwnEntryNeverInjectsStaleBackup(t *testing.T) {
	for host, foreignDoc := range commandHostForeignDocs {
		withoutStatusLine := commandHostDocsWithoutStatusLine[host]
		for _, state := range []string{"replaced-without-statusline", "blank", "deleted"} {
			t.Run(host+"/"+state, func(t *testing.T) {
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				sp := commandHostPaths(home, cfgHome)[host]
				writeFile(t, sp, foreignDoc)
				store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

				// 1. wire --replace backs up the third-party document, under a name keyed by the
				//    settings file.
				res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
				if err != nil {
					t.Fatalf("wire --replace: %v", err)
				}
				bp := res.BackupPath
				if want := filepath.Join(home, "data", "agent-hud", "backups", settings.BackupFileName(host, sp)); bp != want {
					t.Fatalf("backup path = %q, want %q", bp, want)
				}
				if _, err := os.Stat(bp); err != nil {
					t.Fatalf("backup not written: %v", err)
				}

				// 2. The file changes underneath agent-hud so that its command is gone.
				want := withoutStatusLine
				switch state {
				case "replaced-without-statusline":
					writeFile(t, sp, want)
				case "blank":
					writeFile(t, sp, "")
					want = ""
				case "deleted":
					if err := os.Remove(sp); err != nil {
						t.Fatalf("remove settings: %v", err)
					}
					want = ""
				}

				// 3. unwire neither reports a restore nor touches the settings file.
				un, err := store.Unwire(host)
				if err != nil {
					t.Fatalf("unwire without our entry: %v", err)
				}
				if un.Host != host || un.SettingsPath != sp {
					t.Fatalf("UnwireResult = %+v, want host %q path %q", un, host, sp)
				}
				if un.RestoredBackup || un.RestoredCommand != "" {
					t.Fatalf("unwire reported a restore although agent-hud is not in the file: %+v", un)
				}
				if state == "deleted" {
					if _, err := os.Stat(sp); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("unwire recreated the deleted settings file (err=%v)", err)
					}
				} else if got := readFileT(t, sp); got != want {
					t.Fatalf("unwire modified a %s settings file that no longer holds agent-hud:\n got: %q\nwant: %q", host, got, want)
				}

				// 4. The backup stays on disk and Inspect keeps reporting it truthfully, so a later
				//    wire/unwire cycle can still restore the third-party status line.
				if _, err := os.Stat(bp); err != nil {
					t.Fatalf("backup was removed by a no-op unwire: %v", err)
				}
				st, err := store.Inspect(host)
				if err != nil {
					t.Fatalf("Inspect after no-op unwire: %v", err)
				}
				if !st.BackupExists || st.Wired || st.ForeignOwner || st.Command != "" {
					t.Fatalf("status after no-op unwire = %+v, want BackupExists=true and not wired", st)
				}
			})
		}
	}
}

// TestCommandHostRewireAfterStaleUnwireStillRestores shows why the no-op keeps the backup: once
// agent-hud is wired again, a later unwire restores the third-party status line from the original
// --replace, and only then is the backup consumed.
func TestCommandHostRewireAfterStaleUnwireStillRestores(t *testing.T) {
	for host, foreignDoc := range commandHostForeignDocs {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, foreignDoc)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			// The file loses agent-hud's entry; unwire is a no-op that keeps the backup.
			writeFile(t, sp, "")
			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("stale unwire: %v", err)
			}
			if un.RestoredBackup {
				t.Fatalf("stale unwire must not restore: %+v", un)
			}
			// Wiring again onto a status-line-free file replaces nothing, so the original backup is
			// the one the next unwire must restore.
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{})
			if err != nil {
				t.Fatalf("re-wire: %v", err)
			}
			if res.Replaced || res.BackupPath != "" {
				t.Fatalf("re-wire over a status-line-free file must not replace anything: %+v", res)
			}
			un, err = store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire after re-wire: %v", err)
			}
			if !un.RestoredBackup || !strings.Contains(un.RestoredCommand, "other-hud") {
				t.Fatalf("UnwireResult = %+v, want restore of the backed-up third-party command", un)
			}
			if got := readFileT(t, sp); !strings.Contains(got, "other-hud") || strings.Contains(got, "agent-hud") {
				t.Fatalf("restored document = %q, want the third-party command and no agent-hud", got)
			}
		})
	}
}

// commandHostForeignDocuments returns, per host, a settings document owned by a third-party status
// line plus a fragment of it that must survive every unwire.
func commandHostForeignDocuments() map[string]struct{ doc, keep string } {
	foreign := "/usr/local/bin/other-hud"
	return map[string]struct{ doc, keep string }{
		"kimi": {
			doc:  "# Kimi TUI config\n[status_line]\ncommand = \"" + foreign + " --kimi\"\nitems = [\"model\"]\n\n[other]\nkey = 1\n",
			keep: "items = [\"model\"]",
		},
		"qwen": {
			doc:  "{\n  \"theme\": \"dark\",\n  \"ui\": {\n    \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n    \"showTips\": false\n  }\n}\n",
			keep: `"showTips": false`,
		},
		"cursor": {
			doc:  "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\", \"padding\": 2 },\n  \"notifications\": { \"enabled\": true }\n}\n",
			keep: `"enabled": true`,
		},
		"grok": {
			doc:  "# Grok Build config\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + " --grok\"\n\n[ui]\ntheme = \"dark\"\n",
			keep: "theme = \"dark\"",
		},
		"copilot": {
			// The leading comment belongs to the statusLine member, so it goes with agent-hud's key.
			doc:  "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \"" + foreign + "\" },\n  \"enableAutoUpdate\": true\n}\n",
			keep: `"enableAutoUpdate": true`,
		},
	}
}

// userKeepsStatusLineAfterFallback reports whether, for a document of commandHostForeignDocuments
// whose backup cannot be restored, the fallback unwire leaves the user's own status-line choice in
// place. The fallback deletes agent-hud's keys only: a TOML table that held a key of the user's
// beside the command (kimi's `items`) keeps it, which is an existing status line without a command,
// and a second unwire must refuse over it instead of deleting the user's setting.
func userKeepsStatusLineAfterFallback(host string) bool {
	return host == "kimi"
}

// unusableCommandHostBackupPayloads lists "previous documents" that keep a backup file well-formed
// (valid JSON, hadPrevious=true, decodable base64) but useless for host: the other family's format
// copied under this host's name, a truncated payload, a document without any status line, or one
// holding agent-hud's own command.
func unusableCommandHostBackupPayloads(host string) []struct{ name, payload string } {
	ours := testBin + " render --host " + host
	const otherHud = "/usr/local/bin/other-hud"
	// A kimi-style TOML document is the "other family" for every JSON host; for the TOML hosts it is
	// the other way round (a top-level JSON statusLine).
	other := "[status_line]\ncommand = \"" + otherHud + "\"\n"
	own := `{"statusLine":{"type":"command","command":"` + ours + `"}}`
	none := `{"theme":"dark"}`
	if host == "qwen" {
		own = `{"ui":{"statusLine":{"type":"command","command":"` + ours + `"}}}`
		none = `{"ui":{"showTips":false}}`
	}
	// A status line written as an array of tables is a shape agent-hud can neither install nor
	// restore (the section is not a table), so a backup in that shape is unusable too.
	arrayShape := ""
	if host == "kimi" || host == "grok" {
		other = `{"statusLine":{"type":"command","command":"` + otherHud + `"}}`
		none = "[other]\nkey = 1\n"
		own = "[status_line]\ncommand = \"" + ours + "\"\n"
		arrayShape = "[[status_line]]\ncommand = \"" + otherHud + "\"\n"
		if host == "grok" {
			own = "[ui.status_line]\ntype = \"command\"\ncommand = \"" + ours + "\"\n"
			arrayShape = "[[ui.status_line]]\ntype = \"command\"\ncommand = \"" + otherHud + "\"\n"
		}
	}
	variants := []struct{ name, payload string }{
		{"other family format", other},
		{"truncated payload", `{"ui":{"statusLine":{"type":"com`},
		{"no status line", none},
		{"agent-hud own command", own},
	}
	if arrayShape != "" {
		variants = append(variants, struct{ name, payload string }{"array of tables shape", arrayShape})
	}
	return variants
}

// writeUnusableBackup overwrites a host's status-line backup, keeping the exact on-disk shape
// writeCommandHostBackup produces (same keys, hadPrevious=true, decodable base64) with payload as
// the "previous document". It returns the bytes written.
func writeUnusableBackup(t *testing.T, backupPath, host, payload string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"backedUpAt":  "2026-01-01T00:00:00Z",
		"hadPrevious": true,
		"host":        host,
		"previousB64": base64.StdEncoding.EncodeToString([]byte(payload)),
		"previousCmd": "/usr/local/bin/other-hud",
	})
	if err != nil {
		t.Fatalf("marshal backup: %v", err)
	}
	raw = append(raw, '\n')
	writeFile(t, backupPath, string(raw))
	return string(raw)
}

// requireValidCommandHostDocument fails unless raw parses as a settings document of host.
func requireValidCommandHostDocument(t *testing.T, host, raw string) {
	t.Helper()
	if host == "kimi" || host == "grok" {
		var doc map[string]any
		if _, err := toml.Decode(raw, &doc); err != nil {
			t.Fatalf("unwired %s is invalid TOML: %v\n%s", host, err, raw)
		}
		return
	}
	strict, err := jsonc.StandardizeToJSON([]byte(raw))
	if err != nil {
		t.Fatalf("unwired %s is invalid JSON(C): %v\n%s", host, err, raw)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(strict, &doc); err != nil {
		t.Fatalf("unwired %s is invalid JSON: %v\n%s", host, err, raw)
	}
}

// TestCommandHostUnwireFallsBackWhenBackupIsUnusable is the "host must never be bricked" guard.
// A backup that is a valid JSON file but cannot be restored for this host used to make unwire
// fail BEFORE removing agent-hud's entry; with no --force and no fallback the host stayed wired
// until the backup was deleted by hand. Such a backup must degrade to a plain unwire (exactly as
// corrupt JSON or hadPrevious=false already did), keep its bytes aside, and say why nothing was
// restored.
func TestCommandHostUnwireFallsBackWhenBackupIsUnusable(t *testing.T) {
	for host, fx := range commandHostForeignDocuments() {
		for _, v := range unusableCommandHostBackupPayloads(host) {
			t.Run(host+"/"+v.name, func(t *testing.T) {
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				sp := commandHostPaths(home, cfgHome)[host]
				writeFile(t, sp, fx.doc)
				store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

				res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
				if err != nil {
					t.Fatalf("wire --replace: %v", err)
				}
				// The backup is rewritten behind agent-hud's back (bad copy, truncated write, ...).
				backupDoc := writeUnusableBackup(t, res.BackupPath, host, v.payload)

				un, err := store.Unwire(host)
				if err != nil {
					t.Fatalf("unwire with an unusable backup must still remove agent-hud's entry, got: %v", err)
				}
				if un.RestoredBackup || un.RestoredCommand != "" {
					t.Fatalf("nothing was restorable but UnwireResult reports a restore: %+v", un)
				}
				if !strings.Contains(un.SkippedBackupReason, "could not be restored") ||
					!strings.Contains(un.SkippedBackupReason, res.BackupPath+".corrupt") {
					t.Fatalf("UnwireResult must say why nothing was restored and where the backup went: %+v", un)
				}
				got := readFileT(t, sp)
				if strings.Contains(got, "agent-hud") {
					t.Fatalf("unwire with an unusable backup left agent-hud wired in %s:\n%s", host, got)
				}
				if !strings.Contains(got, fx.keep) {
					t.Fatalf("fallback unwire dropped unrelated %s content %q:\n%s", host, fx.keep, got)
				}
				requireValidCommandHostDocument(t, host, got)

				// The unusable backup is set aside byte-exactly (never deleted) and is no longer
				// advertised as a restorable backup.
				if _, err := os.Stat(res.BackupPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unusable backup is still in place at %s", res.BackupPath)
				}
				if aside := readFileT(t, res.BackupPath+".corrupt"); aside != backupDoc {
					t.Fatalf("set-aside backup differs:\n got: %q\nwant: %q", aside, backupDoc)
				}
				st, err := store.Inspect(host)
				if err != nil || st.Wired || st.BackupExists {
					t.Fatalf("post-unwire status = %+v err=%v, want unwired without a backup", st, err)
				}
				// What is left is the user's own status line, when the document had one next to the
				// command: kimi's `[status_line]` keeps `items`, which is an existing choice without a
				// command — reported as such, and a second unwire refuses over it (exit 3) rather than
				// deleting the user's setting. Otherwise the host is simply not wired.
				if userKeepsStatusLineAfterFallback(host) {
					if !st.ForeignOwner {
						t.Fatalf("post-unwire status = %+v, want the status line the fallback left behind reported as the existing choice", st)
					}
					if _, err := store.Unwire(host); !errors.Is(err, port.ErrForeignStatusLine) {
						t.Fatalf("second unwire over the status line the fallback left behind for %s: err=%v, want ErrForeignStatusLine", host, err)
					}
					if got := readFileT(t, sp); strings.Contains(got, "agent-hud") || !strings.Contains(got, fx.keep) {
						t.Fatalf("the refused second unwire changed %s:\n%s", host, got)
					}
					return
				}
				if st.ForeignOwner {
					t.Fatalf("post-unwire status = %+v, want unwired and no foreign owner", st)
				}
				// Idempotent: unwiring again is a harmless no-op.
				if _, err := store.Unwire(host); err != nil {
					t.Fatalf("second unwire: %v", err)
				}
				if got := readFileT(t, sp); strings.Contains(got, "agent-hud") {
					t.Fatalf("second unwire reintroduced agent-hud:\n%s", got)
				}
			})
		}
	}
}

// TestCommandHostUnwireUnusableBackupKeepsLaterChanges: the fallback is a plain unwire, so edits
// made after wiring survive it just like they survive a normal unwire.
func TestCommandHostUnwireUnusableBackupKeepsLaterChanges(t *testing.T) {
	ours := testBin + " render --host "
	edited := map[string]struct{ doc, added string }{
		"kimi": {
			doc:   "# Kimi TUI config\n[status_line]\ncommand = \"" + ours + "kimi\"\nitems = [\"model\"]\n\n[ui]\ntheme = \"light\"   # added later\n",
			added: "theme = \"light\"",
		},
		"qwen": {
			doc:   "{\n  \"theme\": \"light\",\n  \"ui\": { \"showTips\": true, \"statusLine\": { \"type\": \"command\", \"command\": \"" + ours + "qwen\" } },\n  \"newSetting\": 42\n}\n",
			added: `"newSetting": 42`,
		},
	}
	for host, tc := range edited {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, commandHostForeignDocuments()[host].doc)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			// The file is edited after wiring (agent-hud stays the owner), then the backup breaks.
			writeFile(t, sp, tc.doc)
			writeUnusableBackup(t, res.BackupPath, host, unusableCommandHostBackupPayloads(host)[0].payload)

			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if un.RestoredBackup || un.SkippedBackupReason == "" {
				t.Fatalf("UnwireResult = %+v, want plain removal with an explanation", un)
			}
			got := readFileT(t, sp)
			if strings.Contains(got, "agent-hud") {
				t.Fatalf("agent-hud left in %s:\n%s", host, got)
			}
			if !strings.Contains(got, tc.added) {
				t.Fatalf("fallback unwire discarded a change made after wiring (%s):\n%s", tc.added, got)
			}
			requireValidCommandHostDocument(t, host, got)
		})
	}
}

// TestCommandHostWireWhenSectionExistsOnlyAsSubtable covers a settings file whose status-line table
// was created implicitly by a child table ([status_line.extra] for kimi, [ui.status_line.theme] for
// grok) and holds no direct key yet. The new key must land in the parent table itself — not inside
// the subtable — so wire succeeds, the subtable survives untouched, and unwire removes only our keys.
func TestCommandHostWireWhenSectionExistsOnlyAsSubtable(t *testing.T) {
	ours := testBin + " render --host "
	type fx struct {
		before    string
		section   string
		wantKeys  []string
		keepLines []string
	}
	cases := map[string]fx{
		"kimi": {
			before:    "[status_line.extra]\nfoo = 1\n",
			section:   "status_line",
			wantKeys:  []string{"command"},
			keepLines: []string{"[status_line.extra]", "foo = 1"},
		},
		"grok": {
			before:    "[ui.status_line.theme]\ncolor = \"red\"\n",
			section:   "ui.status_line",
			wantKeys:  []string{"type", "command"},
			keepLines: []string{"[ui.status_line.theme]", "color = \"red\""},
		},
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
				t.Fatalf("wire over subtable-only section: %v", err)
			}
			wantCmd := ours + host
			if res.Command != wantCmd || res.Replaced || res.BackupPath != "" {
				t.Fatalf("WireResult = %+v, want plain wire with %q", res, wantCmd)
			}
			got := readFileT(t, sp)
			table := decodeTOMLSection(t, got, tc.section)
			if cmd, _ := table["command"].(string); cmd != wantCmd {
				t.Fatalf("%s.command = %q, want %q:\n%s", tc.section, cmd, wantCmd, got)
			}
			if host == "grok" {
				if typ, _ := table["type"].(string); typ != "command" {
					t.Fatalf("grok ui.status_line.type = %q, want command:\n%s", typ, got)
				}
			}
			// The subtable and its own keys must survive byte-for-byte, and must not have
			// absorbed any of our keys.
			for _, keep := range tc.keepLines {
				if !strings.Contains(got, keep) {
					t.Errorf("wire lost %q:\n%s", keep, got)
				}
			}
			sub := statusLineSubtable(t, got, tc.section)
			for _, key := range tc.wantKeys {
				if _, leaked := sub[key]; leaked {
					t.Errorf("%s key %q was written into the subtable:\n%s", tc.section, key, got)
				}
			}
			if len(sub) != 1 {
				t.Errorf("subtable gained unexpected keys %v:\n%s", sub, got)
			}
			st, err := store.Inspect(host)
			if err != nil || !st.Wired || st.ForeignOwner || st.Command != wantCmd {
				t.Fatalf("post-wire status = %+v err=%v", st, err)
			}

			// Unwire removes exactly our keys and leaves the subtable as it was.
			if _, err := store.Unwire(host); err != nil {
				t.Fatalf("unwire: %v", err)
			}
			after := readFileT(t, sp)
			if strings.Contains(after, "agent-hud") || strings.Contains(after, "render --host") {
				t.Fatalf("unwire left our command behind:\n%s", after)
			}
			if host == "grok" && strings.Contains(after, "type = \"command\"") {
				t.Fatalf("unwire left grok's status_line.type behind:\n%s", after)
			}
			for _, keep := range tc.keepLines {
				if !strings.Contains(after, keep) {
					t.Errorf("unwire lost %q:\n%s", keep, after)
				}
			}
			// The user's document must be restored byte-exactly: we never needed the parent
			// header for anything but our own keys, so it goes away with them.
			if after != tc.before {
				t.Errorf("unwire did not restore the original document:\n got: %q\nwant: %q", after, tc.before)
			}
		})
	}
}

// TestCommandHostWireSubtableShapes adds the neighboring layouts in which the status-line table
// exists only through its children: the subtable being followed by other tables, a comment trailing
// the subtable at EOF, and a parent that exists as an explicit header placed AFTER its subtable.
// Two hand-written layouts that unwire must leave byte-identically are pinned as well: an empty
// parent header sitting ABOVE its subtable, and our header sitting mid-file before other tables.
func TestCommandHostWireSubtableShapes(t *testing.T) {
	type fx struct {
		name        string
		before      string
		section     string
		keep        []string
		afterUnwire string // exact document expected after unwire; empty means "not checked"
		// existing marks a table that already holds the user's own key: an existing status-line
		// choice, which wire replaces only with --replace and unwire restores byte for byte.
		existing bool
	}
	cases := []fx{
		{
			name:    "kimi subtable then unrelated table",
			before:  "# Kimi TUI\n[status_line.extra]\nfoo = 1\n\n[other]\nkey = 1\n",
			section: "status_line",
			keep:    []string{"# Kimi TUI", "[status_line.extra]", "foo = 1", "[other]", "key = 1"},
		},
		{
			name:    "kimi subtable with trailing comment at EOF",
			before:  "[status_line.extra]\nfoo = 1\n# trailing note\n",
			section: "status_line",
			keep:    []string{"[status_line.extra]", "foo = 1", "# trailing note"},
		},
		{
			name:     "kimi parent header after its subtable",
			before:   "[status_line.extra]\nfoo = 1\n\n[status_line]\nrefresh_ms = 250\n",
			section:  "status_line",
			keep:     []string{"[status_line.extra]", "foo = 1", "[status_line]", "refresh_ms = 250"},
			existing: true,
		},
		{
			name:    "grok subtable then sibling ui header",
			before:  "[ui.status_line.theme]\ncolor = \"red\"\n\n[ui]\ntheme = \"dark\"\n",
			section: "ui.status_line",
			keep:    []string{"[ui.status_line.theme]", "color = \"red\"", "[ui]", "theme = \"dark\""},
		},
		{
			// Hand-written layout: [status_line] is empty and precedes its child. agent-hud adds its
			// key under that header; unwire must take the key out again and leave the user's empty
			// header exactly where it was.
			name:        "kimi hand-written empty parent header above its subtable",
			before:      "# Kimi TUI\n\n[status_line]\n# status_line.extra holds my extras\n[status_line.extra]\nfoo = 1\n\n[other]\nkey = 1\n",
			section:     "status_line",
			keep:        []string{"# Kimi TUI", "[status_line]", "# status_line.extra holds my extras", "[status_line.extra]", "foo = 1", "[other]", "key = 1"},
			afterUnwire: "# Kimi TUI\n\n[status_line]\n# status_line.extra holds my extras\n[status_line.extra]\nfoo = 1\n\n[other]\nkey = 1\n",
		},
		{
			// No subtable at all, but an unrelated table follows ours: dropping the header must not
			// leave a blank line behind where it used to be.
			name:        "kimi header in the middle of the file",
			before:      "[other]\nkey = 1\n\n[status_line]\ncommand = \"" + testBin + " render --host kimi\"\n\n[third]\nx = 2\n",
			section:     "status_line",
			keep:        []string{"[other]", "key = 1", "[third]", "x = 2"},
			afterUnwire: "[other]\nkey = 1\n\n[third]\nx = 2\n",
		},
		{
			name:        "grok header in the middle of the file",
			before:      "[ui]\ntheme = \"dark\"\n\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + testBin + " render --host grok\"\n\n[ui.telemetry]\nopt_in = true\n",
			section:     "ui.status_line",
			keep:        []string{"[ui]", "theme = \"dark\"", "[ui.telemetry]", "opt_in = true"},
			afterUnwire: "[ui]\ntheme = \"dark\"\n\n[ui.telemetry]\nopt_in = true\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := "kimi"
			if strings.HasPrefix(tc.section, "ui.") {
				host = "grok"
			}
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, tc.before)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			wantCmd := testBin + " render --host " + host
			wiredAlready := strings.Contains(tc.before, wantCmd)
			if !wiredAlready {
				wres, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: tc.existing})
				if err != nil {
					t.Fatalf("wire: %v", err)
				}
				if wres.Replaced != tc.existing || (wres.BackupPath != "") != tc.existing {
					t.Fatalf("wire result = %+v, want Replaced=%v", wres, tc.existing)
				}
			}
			got := readFileT(t, sp)
			table := decodeTOMLSection(t, got, tc.section)
			if cmd, _ := table["command"].(string); cmd != wantCmd {
				t.Fatalf("%s.command = %q, want %q:\n%s", tc.section, cmd, wantCmd, got)
			}
			for _, keep := range tc.keep {
				if !strings.Contains(got, keep) {
					t.Errorf("wire lost %q:\n%s", keep, got)
				}
			}
			if leaked := ourKeysInsideSubtables(t, got, tc.section); len(leaked) > 0 {
				t.Errorf("keys %v landed inside a subtable of [%s]:\n%s", leaked, tc.section, got)
			}
			st, err := store.Inspect(host)
			if err != nil || !st.Wired || st.Command != wantCmd {
				t.Fatalf("post-wire status = %+v err=%v", st, err)
			}
			unres, err := store.Unwire(host)
			if err != nil || unres.RestoredBackup != tc.existing {
				t.Fatalf("unwire: err=%v restored=%v, want restored=%v", err, unres.RestoredBackup, tc.existing)
			}
			after := readFileT(t, sp)
			if strings.Contains(after, "agent-hud") {
				t.Fatalf("unwire left our command behind:\n%s", after)
			}
			for _, keep := range tc.keep {
				if !strings.Contains(after, keep) {
					t.Errorf("unwire lost %q:\n%s", keep, after)
				}
			}
			var afterDoc map[string]any
			if _, err := toml.Decode(after, &afterDoc); err != nil {
				t.Fatalf("unwired TOML invalid: %v\n%s", err, after)
			}
			if tc.afterUnwire != "" && after != tc.afterUnwire {
				t.Errorf("unwire did not restore the original document:\n got: %q\nwant: %q", after, tc.afterUnwire)
			}
		})
	}
}

// ourKeysInsideSubtables returns the agent-hud status-line keys ("command", "type") that ended up
// in any child table of section, i.e. keys filed under a subtable instead of the section itself.
func ourKeysInsideSubtables(t *testing.T, raw, section string) []string {
	t.Helper()
	var leaked []string
	for name, child := range decodeTOMLSection(t, raw, section) {
		sub, ok := child.(map[string]any)
		if !ok {
			continue
		}
		for _, key := range []string{"command", "type"} {
			if _, bad := sub[key]; bad {
				leaked = append(leaked, name+"."+key)
			}
		}
	}
	return leaked
}

// TestCommandHostRestoreTransplantIntoSubtableOnlySection: the transplant path of unwire
// (third-party status line restored into a file that changed after wiring) goes through the same
// setKey call, so a section that exists only as a subtable must not make the restore fail.
// In each fixture the CURRENT file holds agent-hud's command as a root dotted key next to a subtable;
// removing our dotted key leaves the parent table represented by nothing but that subtable.
func TestCommandHostRestoreTransplantIntoSubtableOnlySection(t *testing.T) {
	foreign := "/usr/local/bin/other-hud"
	type fx struct {
		before    string
		afterWire string
		section   string
		changed   string
	}
	cases := map[string]fx{
		"kimi": {
			before:    "[status_line]\ncommand = \"" + foreign + " --kimi\"\n",
			afterWire: "status_line.command = \"" + testBin + " render --host kimi\"\n\n[status_line.extra]\nfoo = 1   # added later\n",
			section:   "status_line",
			changed:   "foo = 1   # added later",
		},
		"grok": {
			before:    "[ui.status_line]\ntype = \"command\"\ncommand = \"" + foreign + " --grok\"\n",
			afterWire: "ui.status_line.type = \"command\"\nui.status_line.command = \"" + testBin + " render --host grok\"\n\n[ui.status_line.theme]\ncolor = \"red\"   # added later\n",
			section:   "ui.status_line",
			changed:   "color = \"red\"   # added later",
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
			// The user replaces the file after wiring: our entry survives only as a root
			// dotted key and a new subtable appears. The backup therefore cannot be replayed
			// byte-exactly and unwire has to transplant the third-party status line.
			writeFile(t, sp, tc.afterWire)

			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire (transplant into subtable-only section): %v", err)
			}
			if !un.RestoredBackup || un.RestoredCommand != foreign+" --"+host {
				t.Fatalf("UnwireResult = %+v, want restore of the foreign command", un)
			}
			got := readFileT(t, sp)
			if strings.Contains(got, "agent-hud") {
				t.Fatalf("unwire left our command behind:\n%s", got)
			}
			table := decodeTOMLSection(t, got, tc.section)
			if cmd, _ := table["command"].(string); cmd != foreign+" --"+host {
				t.Fatalf("%s.command = %q, want the third-party command:\n%s", tc.section, cmd, got)
			}
			if host == "grok" {
				if typ, _ := table["type"].(string); typ != "command" {
					t.Fatalf("grok %s.type = %q, want command:\n%s", tc.section, typ, got)
				}
			}
			if !strings.Contains(got, tc.changed) {
				t.Fatalf("a change made after wiring was discarded:\n%s", got)
			}
			sub := statusLineSubtable(t, got, tc.section)
			if _, leaked := sub["command"]; leaked {
				t.Fatalf("restored command landed inside the subtable:\n%s", got)
			}
			st, err := store.Inspect(host)
			if err != nil || !st.ForeignOwner || st.BackupExists {
				t.Fatalf("post-restore status = %+v err=%v, want ForeignOwner=true and no backup", st, err)
			}
		})
	}
}

// TestCommandHostUnwireKeepsUserSubtableUnderStatusLine pins the contract for a user table nested
// directly under the status-line section: when agent-hud's own key is the only other content of
// [section], unwire must take just that key out and leave [section.child] and everything in it.
// The header above the child is hand-written, so it stays too and the document round-trips exactly.
func TestCommandHostUnwireKeepsUserSubtableUnderStatusLine(t *testing.T) {
	ours := testBin + " render --host "
	cases := map[string]struct{ before, section, keep string }{
		"kimi": {
			before:  "[status_line]\ncommand = \"" + ours + "kimi\"\n\n[status_line.extra]\nfoo = 1   # mine\n\n[other]\nkey = 1\n",
			section: "status_line",
			keep:    "foo = 1   # mine",
		},
		"grok": {
			before:  "[ui.status_line]\ntype = \"command\"\ncommand = \"" + ours + "grok\"\n\n[ui.status_line.theme]\ncolor = \"red\"   # mine\n",
			section: "ui.status_line",
			keep:    "color = \"red\"   # mine",
		},
	}
	for host, tc := range cases {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, tc.before)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			st, err := store.Inspect(host)
			if err != nil || !st.Wired {
				t.Fatalf("precondition: file should read as wired, got %+v err=%v", st, err)
			}
			if _, err := store.Unwire(host); err != nil {
				t.Fatalf("unwire: %v", err)
			}
			after := readFileT(t, sp)
			if !strings.Contains(after, tc.keep) {
				t.Fatalf("unwire destroyed the user's subtable under [%s]:\n%s", tc.section, after)
			}
			if strings.Contains(after, "agent-hud") || strings.Contains(after, "render --host") {
				t.Fatalf("unwire left our command behind:\n%s", after)
			}
			if host == "grok" && strings.Contains(after, "type = \"command\"") {
				t.Fatalf("unwire left grok's status_line.type behind:\n%s", after)
			}
			for _, gone := range []string{"[status_line]", "[ui.status_line]"} {
				if strings.Contains(after, gone) && !strings.Contains(tc.before, gone) {
					t.Fatalf("unwire invented a header %q:\n%s", gone, after)
				}
			}
			// The hand-written parent header above the child stays, so the document is byte-identical
			// to what the user had, minus our keys.
			want := strings.Replace(tc.before, "command = \""+ours+host+"\"\n", "", 1)
			want = strings.Replace(want, "type = \"command\"\n", "", 1)
			if after != want {
				t.Errorf("unwire did not restore the original document:\n got: %q\nwant: %q", after, want)
			}
		})
	}
}

// TestCommandHostUnwireDottedKeyShapes pins which dotted keys count as content of the status-line
// table when unwire decides whether its header may go. A dotted key resolving to the table plus ONE
// segment (`status_line.refresh_ms`) is a direct key of the table and keeps it; one that reaches into
// a subtable (`status_line.extra.foo`) is not, and must not leave an empty [status_line] behind.
func TestCommandHostUnwireDottedKeyShapes(t *testing.T) {
	ours := testBin + " render --host "
	type fx struct {
		host, before, after string
	}
	cases := []fx{
		{
			// A dotted key that passes THROUGH the table into a subtable does not keep our header.
			host:   "kimi",
			before: "status_line.extra.foo = 1\n\n[status_line]\ncommand = \"" + ours + "kimi\"\n",
			after:  "status_line.extra.foo = 1\n",
		},
		{
			// Direct dotted keys written from an ancestor table: the user's key keeps the table, ours go.
			host:   "grok",
			before: "ui.status_line.refresh_ms = 250\nui.status_line.type = \"command\"\nui.status_line.command = \"" + ours + "grok\"\n\n[ui.status_line.theme]\ncolor = \"red\"\n",
			after:  "ui.status_line.refresh_ms = 250\n\n[ui.status_line.theme]\ncolor = \"red\"\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[tc.host]
			writeFile(t, sp, tc.before)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))

			if _, err := store.Unwire(tc.host); err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if after := readFileT(t, sp); after != tc.after {
				t.Errorf("unwire produced an unexpected document:\n got: %q\nwant: %q", after, tc.after)
			}
		})
	}
}

// decodeTOMLSection parses raw as TOML and returns the table at the dotted path section.
func decodeTOMLSection(t *testing.T, raw, section string) map[string]any {
	t.Helper()
	var doc map[string]any
	if _, err := toml.Decode(raw, &doc); err != nil {
		t.Fatalf("TOML is invalid: %v\n%s", err, raw)
	}
	cur := doc
	for _, seg := range strings.Split(section, ".") {
		next, ok := cur[seg].(map[string]any)
		if !ok {
			t.Fatalf("TOML lacks table [%s]:\n%s", section, raw)
		}
		cur = next
	}
	return cur
}

// statusLineSubtable returns the single child table of the status-line section, failing when there
// is not exactly one (every fixture in these tests carries exactly one subtable).
func statusLineSubtable(t *testing.T, raw, section string) map[string]any {
	t.Helper()
	table := decodeTOMLSection(t, raw, section)
	var subs []map[string]any
	for _, v := range table {
		if child, ok := v.(map[string]any); ok {
			subs = append(subs, child)
		}
	}
	if len(subs) != 1 {
		t.Fatalf("[%s] has %d child tables, want exactly one:\n%s", section, len(subs), raw)
	}
	return subs[0]
}

// TestCommandHostUnwireRestoresBOMBackup: a Copilot settings.json saved with a UTF-8 BOM can be
// wired (the editors strip and re-add the BOM), so the byte-exact backup they write carries the
// BOM too. The restore path must accept it just the same, or unwire would report the backup as
// unusable, drop the user's third-party statusLine and park the backup as .corrupt.
func TestCommandHostUnwireRestoresBOMBackup(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		home := t.TempDir()
		env := isolatedEnv(home, filepath.Join(home, "cfg"))
		sp := filepath.Join(home, ".copilot", "settings.json")
		writeFile(t, sp, "// Copilot CLI settings. See docs."+eol+"{"+eol+
			"  \"enableAutoUpdate\": true,"+eol+
			"  \"statusLine\": {"+eol+
			"    \"type\": \"command\","+eol+
			"    \"command\": \"/usr/local/bin/other-hud\","+eol+
			"    \"padding\": 2 // my padding"+eol+
			"  }"+eol+
			"}"+eol)
		raw, err := os.ReadFile(sp)
		if err != nil {
			t.Fatal(err)
		}
		withBOM := append([]byte("\xef\xbb\xbf"), raw...)
		if err := os.WriteFile(sp, withBOM, 0o600); err != nil {
			t.Fatal(err)
		}
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		wres, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true})
		if err != nil {
			t.Fatalf("eol=%q wire: %v", eol, err)
		}
		wired, err := os.ReadFile(sp)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(wired, []byte("\xef\xbb\xbf")) || bytes.Contains(wired, []byte("\r\r\n")) {
			t.Fatalf("eol=%q wired file must keep its BOM and clean line endings: %q", eol, wired)
		}
		// An unrelated edit in between forces the transplant path rather than a byte-exact replay.
		edited := bytes.Replace(wired, []byte(`"enableAutoUpdate": true`), []byte(`"enableAutoUpdate": false`), 1)
		if bytes.Equal(edited, wired) {
			t.Fatalf("eol=%q: edit did not apply", eol)
		}
		if err := os.WriteFile(sp, edited, 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := store.Unwire("copilot")
		if err != nil {
			t.Fatalf("eol=%q unwire: %v", eol, err)
		}
		if !res.RestoredBackup || res.SkippedBackupReason != "" {
			t.Fatalf("eol=%q: backup must be restorable, got restored=%v skip=%q", eol, res.RestoredBackup, res.SkippedBackupReason)
		}
		final, err := os.ReadFile(sp)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"\xef\xbb\xbf", `"enableAutoUpdate": false`, "/usr/local/bin/other-hud", "// my padding", "agent-hud"} {
			has := bytes.Contains(final, []byte(want))
			if want == "agent-hud" {
				if has {
					t.Errorf("eol=%q: agent-hud's entry survived unwire:\n%q", eol, final)
				}
				continue
			}
			if !has {
				t.Errorf("eol=%q: final file lost %q:\n%q", eol, want, final)
			}
		}
		if bytes.Contains(final, []byte("\r\r\n")) {
			t.Errorf("eol=%q: carriage return doubled:\n%q", eol, final)
		}
		if _, err := os.Stat(wres.BackupPath); !os.IsNotExist(err) {
			t.Errorf("eol=%q: consumed backup must be removed (stat err=%v)", eol, err)
		}
	}
}

// TestCommandHostUnwireKeepsTheCurrentLead: unwire puts the backed-up status line back into the
// member agent-hud's entry occupies and changes nothing else in front of it. Wire swapped the
// value in that very member, so whatever leads the entry in the file is the user's: a note on the
// opening brace line they have edited since, a lead comment they have rewritten, one they have
// added while wired. None of it is rewritten from the backup, and the backup's own lead is not
// written over it; only the entry itself comes back, with the comment inside it.
func TestCommandHostUnwireKeepsTheCurrentLead(t *testing.T) {
	const oldEntry = "  \"statusLine\": {\n" +
		"    \"type\": \"command\",\n" +
		"    \"command\": \"/usr/local/bin/other-hud\",\n" +
		"    \"padding\": 2 // my padding\n" +
		"  },\n"
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range []struct {
			name   string
			before string // the file agent-hud backs up
			edits  [][2]string
			after  string // what unwire must leave behind
		}{
			{
				name:   "note on the brace line edited since the wire",
				before: "{ /* file note */\n" + oldEntry + "  \"enableAutoUpdate\": true\n}\n",
				edits: [][2]string{
					{"/* file note */", "/* file note, edited by me */"},
					{`"enableAutoUpdate": true`, `"enableAutoUpdate": false`},
				},
				after: "{ /* file note, edited by me */\n" + oldEntry + "  \"enableAutoUpdate\": false\n}\n",
			},
			{
				name:   "lead comment rewritten since the wire",
				before: "{\n  \"enableAutoUpdate\": true,\n  // status line settings\n" + oldEntry + "}\n",
				edits: [][2]string{
					{"// status line settings", "// status line settings, in my words"},
				},
				after: "{\n  \"enableAutoUpdate\": true,\n  // status line settings, in my words\n" + oldEntry + "}\n",
			},
			{
				name:   "lead comment added in front of agent-hud's entry",
				before: "{\n  \"enableAutoUpdate\": true,\n" + oldEntry + "}\n",
				edits: [][2]string{
					{"\"enableAutoUpdate\": true,\n", "\"enableAutoUpdate\": false,\n\n  // added while wired\n"},
				},
				after: "{\n  \"enableAutoUpdate\": false,\n\n  // added while wired\n" + oldEntry + "}\n",
			},
		} {
			home := t.TempDir()
			env := isolatedEnv(home, filepath.Join(home, "cfg"))
			sp := filepath.Join(home, ".copilot", "settings.json")
			before := strings.ReplaceAll(tc.before, "\n", eol)
			after := strings.ReplaceAll(tc.after, "\n", eol)
			writeFile(t, sp, before)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			wres, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("eol=%q %s: wire: %v", eol, tc.name, err)
			}
			wired, err := os.ReadFile(sp)
			if err != nil {
				t.Fatal(err)
			}
			// The user's edits while wired. Each one must apply, or the test proves nothing.
			edited := wired
			for _, e := range tc.edits {
				from, to := strings.ReplaceAll(e[0], "\n", eol), strings.ReplaceAll(e[1], "\n", eol)
				next := bytes.Replace(edited, []byte(from), []byte(to), 1)
				if bytes.Equal(next, edited) {
					t.Fatalf("eol=%q %s: edit %q did not apply to:\n%q", eol, tc.name, from, wired)
				}
				edited = next
			}
			if bytes.Contains(edited, []byte("other-hud")) {
				t.Fatalf("eol=%q %s: the third-party command survived the wire:\n%q", eol, tc.name, edited)
			}
			if err := os.WriteFile(sp, edited, 0o600); err != nil {
				t.Fatal(err)
			}
			res, err := store.Unwire("copilot")
			if err != nil {
				t.Fatalf("eol=%q %s: unwire: %v", eol, tc.name, err)
			}
			if !res.RestoredBackup || res.SkippedBackupReason != "" {
				t.Fatalf("eol=%q %s: backup must be restorable, got restored=%v skip=%q", eol, tc.name, res.RestoredBackup, res.SkippedBackupReason)
			}
			final, err := os.ReadFile(sp)
			if err != nil {
				t.Fatal(err)
			}
			if string(final) != after {
				t.Errorf("eol=%q %s: unwire changed more than the entry\nwant: %q\ngot:  %q", eol, tc.name, after, final)
			}
			if _, err := os.Stat(wres.BackupPath); !os.IsNotExist(err) {
				t.Errorf("eol=%q %s: consumed backup must be removed (stat err=%v)", eol, tc.name, err)
			}
		}
	}
}

// TestCommandHostUnwireKeepsTOMLComments: for the TOML hosts (kimi, grok) a wire -> edit -> unwire
// cycle gives the file back as it was, plus whatever the user changed in between. Wire replaces the
// value on the command's own line and keeps what is written around it. Unwire, when the file was
// changed in between, puts the backed-up values back into those same lines: the table keeps its
// place in the file with its header and the comments around and inside it, a key agent-hud added
// goes, and the value keeps the quoting the user chose. When nothing changed the backup is
// replayed byte for byte.
//
// What the user made of the entry's own lines while wired stays made: a comment on the command's
// line rewritten or deleted, and a sibling key edited or deleted, even when it is named like one
// of agent-hud's (kimi's `type`, which agent-hud never writes). Only a value the backup writes on
// one line keeps its spelling: one spread over several lines comes back as a basic string.
func TestCommandHostUnwireKeepsTOMLComments(t *testing.T) {
	for _, tc := range []struct {
		name, host, before, from, to string
		after                        string // the file unwire must leave, when it is not before + edit
	}{
		{"kimi: note at the end of the command line, another setting changed", "kimi",
			"# Kimi TUI settings\n[status_line]\ncommand = \"/old/other-hud\" # my note\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"kimi: nothing changed", "kimi",
			"# Kimi TUI settings\n[status_line]\ncommand = \"/old/other-hud\" # my note\n\n[other]\nx = 1\n", "", "", ""},
		{"kimi: note on the table header", "kimi",
			"[status_line] # header note\ncommand = \"/old/other-hud\"\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"kimi: a comment inside the table", "kimi",
			"[status_line]\n# about the status line\ncommand = \"/old/other-hud\"\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"kimi: the comment in front of the table, edited while wired", "kimi",
			"# about to start\n[status_line]\ncommand = \"/old/other-hud\"\n\n[other]\nx = 1\n", "# about to start", "# about to start (edited)", ""},
		{"kimi: a literal string keeps its quoting", "kimi",
			"[status_line]\ncommand = '/old/other-hud'\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"kimi: an inline table", "kimi",
			"status_line = { command = \"/old/other-hud\" }\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"kimi: a dotted key", "kimi",
			"status_line.command = \"/old/other-hud\" # dotted\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"kimi: a sibling setting in the same table", "kimi",
			"[status_line]\ncommand = \"/old/other-hud\"\nitems = [\"model\"]\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"kimi: indentation with tabs", "kimi",
			"[status_line]\n\tcommand = \"/old/other-hud\"\t# tab note\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"grok: notes on both keys, another setting changed", "grok",
			"[ui.status_line]\ntype = \"command\" # the type\ncommand = \"/old/other-hud\" # my note\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"grok: the backup has no type, agent-hud's goes", "grok",
			"[ui.status_line]\ncommand = \"/old/other-hud\" # my note\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"grok: an inline table under [ui]", "grok",
			"[ui]\nstatus_line = { command = \"/old/other-hud\" }\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"grok: dotted keys under [ui]", "grok",
			"[ui]\nstatus_line.type = \"command\"\nstatus_line.command = \"/old/other-hud\" # note\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		// The comment on the entry's own lines, made while wired.
		{"kimi: the note on the command line, rewritten while wired", "kimi",
			"[status_line]\ncommand = \"/old/other-hud\" # third party\n\n[other]\nx = 1\n", "# third party", "# my new note", ""},
		{"kimi: the note on the command line, deleted while wired", "kimi",
			"[status_line]\ncommand = \"/old/other-hud\" # third party\n\n[other]\nx = 1\n", " # third party", "", ""},
		{"grok: the note on the type line, rewritten while wired", "grok",
			"[ui.status_line]\ntype = \"command\" # the type\ncommand = \"/old/other-hud\"\n\n[other]\nx = 1\n", "# the type", "# renamed", ""},
		// A sibling key that shares the name of one of agent-hud's. Kimi's `type` is the user's:
		// wire leaves it alone, so unwire leaves it as the user has it now.
		{"kimi: a sibling key named type, edited while wired", "kimi",
			"[status_line]\ntype = \"other\"\ncommand = \"/old/other-hud\"\n\n[other]\nx = 1\n", "type = \"other\"", "type = \"renamed\"", ""},
		{"kimi: a sibling key named type, deleted while wired", "kimi",
			"[status_line]\ntype = \"other\"\ncommand = \"/old/other-hud\"\n\n[other]\nx = 1\n", "type = \"other\"\n", "", ""},
		{"grok: a sibling key named refresh_ms, edited while wired", "grok",
			"[ui.status_line]\ntype = \"command\"\ncommand = \"/old/other-hud\"\nrefresh_ms = 250\n\n[other]\nx = 1\n", "refresh_ms = 250", "refresh_ms = 500", ""},
		// A command written on one line in triple quotes. Its opening delimiter is not the end of a
		// multi-line string: the note behind it is the line's, and is written once, as it is now.
		{"kimi: a triple-quoted command on one line with a note", "kimi",
			"[status_line]\ncommand = \"\"\"a, b\"\"\" # note\n\n[other]\nx = 1\n", "x = 1", "x = 2", ""},
		{"kimi: a triple-quoted command on one line, its note rewritten while wired", "kimi",
			"[status_line]\ncommand = '''a, b''' # note\n\n[other]\nx = 1\n", "# note", "# mine", ""},
		{"kimi: a triple-quoted command on one line, its note deleted while wired", "kimi",
			"[status_line]\ncommand = \"\"\"a b\"\"\" # note\n\n[other]\nx = 1\n", " # note", "", ""},
		// A command spread over several lines: the value is the backup's, spelled as a basic string
		// on agent-hud's line, and the note on the closing line is that line's.
		{"kimi: a command over several lines, closing behind its last words", "kimi",
			"[status_line]\ncommand = \"\"\"\n/old/other-hud --flag\"\"\" # my note\n\n[other]\nx = 1\n", "x = 1", "x = 2",
			"[status_line]\ncommand = \"/old/other-hud --flag\" # my note\n\n[other]\nx = 2\n"},
	} {
		// LF and CRLF, with and without a UTF-8 BOM (Windows PowerShell 5.1 writes one).
		for _, eol := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\xef\xbb\xbf"} {
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				env := isolatedEnv(home, cfgHome)
				sp := commandHostPaths(home, cfgHome)[tc.host]
				before := bom + strings.ReplaceAll(tc.before, "\n", eol)
				from, to := strings.ReplaceAll(tc.from, "\n", eol), strings.ReplaceAll(tc.to, "\n", eol)
				// What unwire must leave behind: the backed-up file, plus the user's edit.
				expected := strings.Replace(before, from, to, 1)
				if tc.after != "" {
					expected = bom + strings.ReplaceAll(tc.after, "\n", eol)
				}
				want := expected
				writeFile(t, sp, before)
				store := settings.NewJSONSettingsStore(settings.WithEnv(env))
				wres, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{Replace: true})
				if err != nil || !wres.Replaced {
					t.Fatalf("eol=%q bom=%d %s: wire: err=%v replaced=%v", eol, len(bom), tc.name, err, wres.Replaced)
				}
				wired := readFileT(t, sp)
				if strings.Contains(wired, "/old/other-hud") {
					t.Fatalf("eol=%q bom=%d %s: the third-party command survived the wire:\n%s", eol, len(bom), tc.name, wired)
				}
				// Wire keeps every comment that was in the file.
				for _, m := range tomlComment.FindAllString(before, -1) {
					if strings.Count(wired, m) < strings.Count(before, m) {
						t.Errorf("eol=%q bom=%d %s: wire lost the comment %q:\n%s", eol, len(bom), tc.name, m, wired)
					}
				}
				if from != "" {
					edited := strings.Replace(wired, from, to, 1)
					if edited == wired {
						t.Fatalf("eol=%q bom=%d %s: the edit did not apply to:\n%s", eol, len(bom), tc.name, wired)
					}
					writeFile(t, sp, edited)
				}
				res, err := store.Unwire(tc.host)
				if err != nil {
					t.Fatalf("eol=%q bom=%d %s: unwire: %v", eol, len(bom), tc.name, err)
				}
				if !res.RestoredBackup || res.SkippedBackupReason != "" {
					t.Fatalf("eol=%q bom=%d %s: backup must be restorable, got restored=%v skip=%q", eol, len(bom), tc.name, res.RestoredBackup, res.SkippedBackupReason)
				}
				if got := readFileT(t, sp); got != want {
					t.Errorf("eol=%q bom=%d %s: unwire did not give the file back\nwant:\n%q\ngot:\n%q", eol, len(bom), tc.name, want, got)
				}
				if _, err := os.Stat(wres.BackupPath); !os.IsNotExist(err) {
					t.Errorf("eol=%q bom=%d %s: consumed backup must be removed (stat err=%v)", eol, len(bom), tc.name, err)
				}
			}
		}
	}
}

// tomlComment matches a comment in the documents of the test above (none of them holds a '#' in a
// value).
var tomlComment = regexp.MustCompile(`#[^\n\r]*`)

// TestCommandHostRestoreUsesLastDuplicateStatusLine: the reader honors the LAST of duplicated
// top-level keys (encoding/json into a map keeps the later one), so the transplant must carry
// that member over. Taking the first would restore a stale entry the host never ran.
func TestCommandHostRestoreUsesLastDuplicateStatusLine(t *testing.T) {
	home := t.TempDir()
	env := isolatedEnv(home, filepath.Join(home, "cfg"))
	sp := filepath.Join(home, ".copilot", "settings.json")
	// Duplicated statusLine, as a hand-edited or tool-merged file may contain. The host runs the
	// second one, so that is the status line a backup must bring back.
	writeFile(t, sp, "{\n"+
		"  \"statusLine\": { \"type\": \"command\", \"command\": \"/stale/other-hud\" },\n"+
		"  \"enableAutoUpdate\": true,\n"+
		"  \"statusLine\": { \"type\": \"command\", \"command\": \"/live/other-hud\" }\n"+
		"}\n")
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	if _, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true}); err != nil {
		t.Fatalf("wire: %v", err)
	}
	wired, err := os.ReadFile(sp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wired), "/stale/other-hud") || strings.Contains(string(wired), "/live/other-hud") {
		t.Fatalf("wire must replace the effective (last) entry and keep the stale one:\n%s", wired)
	}
	// An unrelated edit forces the transplant path.
	edited := bytes.Replace(wired, []byte(`"enableAutoUpdate": true`), []byte(`"enableAutoUpdate": false`), 1)
	if err := os.WriteFile(sp, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := store.Unwire("copilot")
	if err != nil {
		t.Fatalf("unwire: %v", err)
	}
	if !res.RestoredBackup || res.RestoredCommand != "/live/other-hud" {
		t.Fatalf("restore must bring back the effective entry: restored=%v cmd=%q skip=%q", res.RestoredBackup, res.RestoredCommand, res.SkippedBackupReason)
	}
	final, err := os.ReadFile(sp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(final), "/live/other-hud") || strings.Contains(string(final), "agent-hud") {
		t.Fatalf("final file must carry the live third-party statusLine and no agent-hud entry:\n%s", final)
	}
	if n := strings.Count(string(final), "/stale/other-hud"); n != 1 {
		t.Fatalf("the stale duplicate must be left exactly as it was (found %d):\n%s", n, final)
	}
}

// writeExecutableName writes an executable file named name into dir (appending the Windows suffix)
// and returns the file name as it is spelled on PATH.
func writeExecutableName(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return name
}

// TestCommandHostDetectIgnoresGenericAgentAlias pins the detection evidence a command host accepts.
// A generic word on PATH ("agent", "agent-host") must never mark Grok Build or Cursor CLI as
// detected: such a name is as likely to be another product's launcher or an alias pointing at one,
// and a false Detected makes the setup wizard pre-select the host and write it a settings file.
// Only the host's own program name, its settings file or the settings directory count.
func TestCommandHostDetectIgnoresGenericAgentAlias(t *testing.T) {
	cases := []struct {
		name string
		// executables lists programs placed into a fresh PATH directory, each an executable file.
		executables []string
		// aliasOf, when set, adds a symlink named aliasOf that points at the first executable: the
		// reviewer's setup, an "agent" that resolves to cursor-agent.
		aliasOf  string
		pathOff  bool   // PATH stays empty; the evidence is on disk instead
		grokDir  bool   // ~/.grok exists but holds no config.toml
		grokFile bool   // ~/.grok/config.toml exists
		host     string // the host under inspection
		want     bool   // expected Detected
	}{
		{name: "cursor-agent plus agent symlink to it: grok not detected", executables: []string{"cursor-agent"}, aliasOf: "agent", host: "grok", want: false},
		{name: "cursor-agent plus agent symlink to it: cursor detected by its own name", executables: []string{"cursor-agent"}, aliasOf: "agent", host: "cursor", want: true},
		{name: "bare agent only: grok not detected", executables: []string{"agent"}, host: "grok", want: false},
		{name: "bare agent-host only: cursor not detected", executables: []string{"agent-host"}, host: "cursor", want: false},
		{name: "agent and agent-host together: grok not detected", executables: []string{"agent", "agent-host"}, host: "grok", want: false},
		{name: "grok: grok detected", executables: []string{"grok"}, host: "grok", want: true},
		{name: "empty PATH, ~/.grok directory: grok detected", pathOff: true, grokDir: true, host: "grok", want: true},
		{name: "empty PATH, ~/.grok/config.toml: grok detected", pathOff: true, grokFile: true, host: "grok", want: true},
		{name: "empty PATH, empty HOME: grok not detected", pathOff: true, host: "grok", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			if !tc.pathOff {
				binDir := filepath.Join(home, "bin")
				var written []string
				for _, exe := range tc.executables {
					written = append(written, writeExecutableName(t, binDir, exe))
				}
				if tc.aliasOf != "" {
					if err := os.Symlink(written[0], filepath.Join(binDir, tc.aliasOf+pathExt())); err != nil {
						t.Fatalf("symlink %s: %v", tc.aliasOf, err)
					}
				}
				env["PATH"] = binDir
			}
			switch {
			case tc.grokDir:
				if err := os.MkdirAll(filepath.Join(home, ".grok"), 0o700); err != nil {
					t.Fatal(err)
				}
			case tc.grokFile:
				writeFile(t, filepath.Join(home, ".grok", "config.toml"), "")
			}

			st, err := settings.NewJSONSettingsStore(settings.WithEnv(env)).Inspect(tc.host)
			if err != nil {
				t.Fatalf("Inspect %s: %v", tc.host, err)
			}
			if st.Detected != tc.want {
				t.Fatalf("%s Detected = %v, want %v (status %+v)", tc.host, st.Detected, tc.want, st)
			}
		})
	}
}

// pathExt is the executable suffix on PATH for this OS.
func pathExt() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}
