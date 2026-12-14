package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

// tomlHost says which command hosts keep their status line in a TOML table: the editors put
// agent-hud's keys into the table and leave the user's sibling keys where they are.
var tomlHost = map[string]bool{"kimi": true, "grok": true}

// nonCommandStatusLineDocs is, per command host, a settings document whose status line is
// configured WITHOUT a command: a user preset, an explicit null, a `type = "disabled"`, or a table
// that holds only the user's own keys. Each is a choice the host acts on, and none of them is
// agent-hud's. lost is a substring of the document that must come back byte for byte after a
// wire --replace / unwire cycle. describe is what doctor's status message says about it.
var nonCommandStatusLineDocs = map[string]struct{ doc, lost, describe string }{
	"qwen": {
		doc:      "{\n  \"theme\": \"dark\",\n  \"ui\": { \"showTips\": false, \"statusLine\": {\"type\": \"preset\", \"items\": [\"model-with-reasoning\", \"git-branch\"]} }\n}\n",
		lost:     `"type": "preset"`,
		describe: `type "preset"`,
	},
	"kimi": {
		doc:      "# Kimi TUI config\n[status_line]\nitems = [\"model\"]\n\n[other]\nkey = 1\n",
		lost:     `items = ["model"]`,
		describe: "no command",
	},
	"cursor": {
		doc:      "{\n  \"version\": 1,\n  \"statusLine\": { \"type\": \"preset\", \"items\": [\"model\"] },\n  \"notifications\": { \"enabled\": true }\n}\n",
		lost:     `"type": "preset"`,
		describe: `type "preset"`,
	},
	"grok": {
		doc:      "# Grok Build\n[ui.status_line]\ntype = \"disabled\"\n\n[ui]\ntheme = \"dark\"\n",
		lost:     `type = "disabled"`,
		describe: `type = "disabled"`,
	},
	"copilot": {
		doc:      "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"preset\", \"items\": [\"model\"] },\n  \"enableAutoUpdate\": true\n}\n",
		lost:     `"type": "preset"`,
		describe: `type "preset"`,
	},
}

// explicitNullStatusLineDocs is, per JSON command host, a document whose statusLine is the literal
// null: an explicit "off" (Qwen's classic CLI reads null as status line off and an absent key as
// the built-in default, so the two are opposite states and the null must come back as a null).
var explicitNullStatusLineDocs = map[string]string{
	"qwen":    "{\n  \"ui\": { \"showTips\": false, \"statusLine\": null }\n}\n",
	"cursor":  "{\n  \"version\": 1,\n  \"statusLine\": null\n}\n",
	"copilot": "// Copilot CLI settings\n{\n  \"statusLine\": null,\n  \"enableAutoUpdate\": true\n}\n",
}

// TestCommandHostProtectsANonCommandStatusLine: a status line configured without a command used to
// read as "not wired" because only `.command` was looked at. Wire overwrote it without --replace
// and without a backup, doctor said "not wired", the wizard pre-selected the host, and unwire
// deleted the user's value. An existing choice is now told apart from an absent key: Inspect
// reports it as the foreign owner (so the wizard neither pre-selects it nor wires it silently),
// wire refuses with ErrForeignStatusLine and leaves the file byte-identical, --replace backs the
// document up and reports Replaced, and unwire puts the previous value back byte for byte — the
// literal null included, never a deleted key.
func TestCommandHostProtectsANonCommandStatusLine(t *testing.T) {
	for host, fx := range nonCommandStatusLineDocs {
		t.Run(host+"/non-command", func(t *testing.T) {
			checkNonCommandStatusLine(t, host, fx.doc, fx.lost, fx.describe)
		})
	}
	for host, doc := range explicitNullStatusLineDocs {
		t.Run(host+"/null", func(t *testing.T) {
			checkNonCommandStatusLine(t, host, doc, `"statusLine": null`, "null")
		})
	}
}

func checkNonCommandStatusLine(t *testing.T, host, doc, lost, describe string) {
	t.Helper()
	home := t.TempDir()
	cfgHome := filepath.Join(home, "xdg-config")
	env := isolatedEnv(home, cfgHome)
	sp := commandHostPaths(home, cfgHome)[host]
	writeFile(t, sp, doc)
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))

	// 1. Inspect: an existing choice, reported as such — not wired, not "not wired".
	st, err := store.Inspect(host)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if st.Wired || !st.ForeignOwner || st.Command != "" {
		t.Fatalf("Inspect = %+v, want Wired=false ForeignOwner=true Command=\"\"", st)
	}
	if !strings.Contains(st.StatusMessage, describe) || strings.Contains(st.StatusMessage, "not wired") {
		t.Fatalf("Inspect message = %q, want it to describe the existing value (%s)", st.StatusMessage, describe)
	}
	if st.BackupExists {
		t.Fatalf("Inspect reports a backup before any wire: %+v", st)
	}

	// 2. wire without --replace refuses with the exit-3 sentinel and leaves the file untouched.
	res, err := store.WireWithOptions(host, testBin, port.WireOptions{})
	if !errors.Is(err, port.ErrForeignStatusLine) {
		t.Fatalf("wire without --replace over an existing status line: err=%v res=%+v, want ErrForeignStatusLine", err, res)
	}
	if got := readFileT(t, sp); got != doc {
		t.Fatalf("the refused wire changed the file:\n got: %q\nwant: %q", got, doc)
	}
	if noBackupFor(t, env, host, sp) == false {
		t.Fatalf("the refused wire left a backup behind")
	}

	// 3. wire --replace backs the document up and reports the replacement.
	res, err = store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
	if err != nil {
		t.Fatalf("wire --replace: %v", err)
	}
	if !res.Replaced || res.BackupPath == "" {
		t.Fatalf("wire --replace = %+v, want Replaced=true and a backup", res)
	}
	if want := filepath.Join(home, "data", "agent-hud", "backups", settings.BackupFileName(host, sp)); res.BackupPath != want {
		t.Fatalf("backup path = %q, want %q", res.BackupPath, want)
	}
	if _, err := os.Stat(res.BackupPath); err != nil {
		t.Fatalf("the backup named by the result does not exist: %v", err)
	}
	wired := readFileT(t, sp)
	if !strings.Contains(wired, "render --host "+host) {
		t.Fatalf("wire --replace did not put agent-hud's command in place of the existing value:\n%s", wired)
	}
	// For the JSON hosts the whole statusLine value is replaced, so the user's value must be gone
	// from the wired file; a TOML table keeps its sibling keys (kimi's items) and only takes
	// agent-hud's keys in, which is pinned by the unwire below.
	if !tomlHost[host] && strings.Contains(wired, lost) {
		t.Fatalf("wire --replace left the existing value in place:\n%s", wired)
	}
	st, err = store.Inspect(host)
	if err != nil || !st.Wired || st.ForeignOwner || !st.BackupExists {
		t.Fatalf("Inspect after wire --replace = %+v err=%v, want Wired and BackupExists", st, err)
	}

	// 4. unwire restores the previous value byte for byte — the literal null included.
	un, err := store.Unwire(host)
	if err != nil {
		t.Fatalf("unwire: %v", err)
	}
	if !un.RestoredBackup || un.SkippedBackupReason != "" {
		t.Fatalf("unwire did not restore the previous status line: %+v", un)
	}
	if un.RestoredCommand != "" {
		t.Fatalf("RestoredCommand = %q for a status line without a command, want \"\"", un.RestoredCommand)
	}
	if got := readFileT(t, sp); got != doc {
		t.Fatalf("unwire did not restore the original document\n got: %q\nwant: %q", got, doc)
	}
	if _, err := os.Stat(res.BackupPath); !os.IsNotExist(err) {
		t.Fatalf("the backup must go with the restore (stat err=%v)", err)
	}
	st, err = store.Inspect(host)
	if err != nil || st.Wired || !st.ForeignOwner || st.BackupExists {
		t.Fatalf("Inspect after unwire = %+v err=%v, want the existing choice back and no backup", st, err)
	}
}

// noBackupFor reports whether no backup exists for host's settings file sp under env (true = none).
func noBackupFor(t *testing.T, env map[string]string, host, sp string) bool {
	t.Helper()
	dir := filepath.Join(env["XDG_DATA_HOME"], "agent-hud", "backups")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return true
		}
		t.Fatalf("backups directory: %v", err)
	}
	prefix := host + "-statusline"
	for _, e := range ents {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) {
			return false
		}
	}
	return true
}

// TestCommandHostRewireOverOwnEntryAfterReplacingANonCommandStatusLine: rewiring over agent-hud's
// own entry is a plain idempotent update with no second backup, and the first backup (of the
// non-command value) survives so that unwire still restores it.
func TestCommandHostRewireOverOwnEntryAfterReplacingANonCommandStatusLine(t *testing.T) {
	for host, fx := range nonCommandStatusLineDocs {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, fx.doc)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{})
			if err != nil {
				t.Fatalf("re-wire: %v", err)
			}
			if res.Replaced || res.BackupPath != "" {
				t.Fatalf("re-wire over agent-hud's own entry = %+v, want a plain update without a backup", res)
			}
			un, err := store.Unwire(host)
			if err != nil || !un.RestoredBackup {
				t.Fatalf("unwire: err=%v restored=%v, want the restore of the non-command value", err, un.RestoredBackup)
			}
			if got := readFileT(t, sp); got != fx.doc {
				t.Fatalf("unwire did not restore the original document\n got: %q\nwant: %q", got, fx.doc)
			}
		})
	}
}

// TestCommandHostUnwireRefusesOverANonCommandStatusLine: unwire never touches an existing choice
// it did not make — a user preset or null put in after a wire is the foreign owner, exit 3.
func TestCommandHostUnwireRefusesOverANonCommandStatusLine(t *testing.T) {
	for host, fx := range nonCommandStatusLineDocs {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, fx.doc)
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			un, err := store.Unwire(host)
			if !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("unwire over an existing status line: err=%v res=%+v, want ErrForeignStatusLine", err, un)
			}
			if got := readFileT(t, sp); got != fx.doc {
				t.Fatalf("the refused unwire changed the file:\n got: %q\nwant: %q", got, fx.doc)
			}
		})
	}
	for host, doc := range explicitNullStatusLineDocs {
		t.Run(host+"/null", func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, doc)
			if _, err := settings.NewJSONSettingsStore(settings.WithEnv(env)).Unwire(host); !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("unwire over an explicit null: err=%v, want ErrForeignStatusLine", err)
			}
			if got := readFileT(t, sp); got != doc {
				t.Fatalf("the refused unwire changed the file:\n got: %q\nwant: %q", got, doc)
			}
		})
	}
}

// TestClaudeAgyProtectANonCommandStatusLine is the same contract for the two built-in JSON hosts,
// whose gate was of the same kind (only a non-empty command counted as an existing statusLine).
func TestClaudeAgyProtectANonCommandStatusLine(t *testing.T) {
	for host, dir := range map[string]string{"claude": ".claude", "agy": ".gemini/antigravity-cli"} {
		for name, doc := range map[string]string{
			"preset":   "{\n  \"theme\": \"dark\",\n  \"statusLine\": { \"type\": \"preset\", \"items\": [\"model\"] }\n}\n",
			"null":     "{\n  \"theme\": \"dark\",\n  \"statusLine\": null\n}\n",
			"no-cmd":   "{\n  \"theme\": \"dark\",\n  \"statusLine\": { \"type\": \"command\", \"command\": \"\" }\n}\n",
			"bare-obj": "{\n  \"theme\": \"dark\",\n  \"statusLine\": {}\n}\n",
		} {
			t.Run(host+"/"+name, func(t *testing.T) {
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				env := isolatedEnv(home, cfgHome)
				sp := filepath.Join(home, filepath.FromSlash(dir), "settings.json")
				writeFile(t, sp, doc)
				store := settings.NewJSONSettingsStore(settings.WithEnv(env))

				st, err := store.Inspect(host)
				if err != nil || st.Wired || !st.ForeignOwner {
					t.Fatalf("Inspect = %+v err=%v, want Wired=false ForeignOwner=true", st, err)
				}
				if _, err := store.WireWithOptions(host, testBin, port.WireOptions{}); !errors.Is(err, port.ErrForeignStatusLine) {
					t.Fatalf("wire without --replace: err=%v, want ErrForeignStatusLine", err)
				}
				if got := readFileT(t, sp); got != doc {
					t.Fatalf("the refused wire changed the file:\n got: %q\nwant: %q", got, doc)
				}
				res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
				if err != nil || !res.Replaced || res.BackupPath == "" {
					t.Fatalf("wire --replace = %+v err=%v, want Replaced=true and a backup", res, err)
				}
				if want := filepath.Join(home, "data", "agent-hud", "backups", settings.BackupFileName(host, sp)); res.BackupPath != want {
					t.Fatalf("backup path = %q, want %q", res.BackupPath, want)
				}
				un, err := store.Unwire(host)
				if err != nil || !un.RestoredBackup {
					t.Fatalf("unwire: err=%v restored=%v, want the restore", err, un.RestoredBackup)
				}
				// The value comes back as it was (the document is re-serialized by these hosts).
				assertRestored(t, host, sp, doc, "")
				st, err = store.Inspect(host)
				if err != nil || st.Wired || !st.ForeignOwner || st.BackupExists {
					t.Fatalf("Inspect after unwire = %+v err=%v, want the existing choice back and no backup", st, err)
				}
			})
		}
	}
}

// TestClaudeAgyNullComesBackAsNull pins the literal for the built-in hosts: the previous value is
// restored as the JSON null, not as a deleted key.
func TestClaudeAgyNullComesBackAsNull(t *testing.T) {
	for host, dir := range map[string]string{"claude": ".claude", "agy": ".gemini/antigravity-cli"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := filepath.Join(home, filepath.FromSlash(dir), "settings.json")
			writeFile(t, sp, "{\n  \"theme\": \"dark\",\n  \"statusLine\": null\n}\n")
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Unwire(host); err != nil {
				t.Fatal(err)
			}
			got := readFileT(t, sp)
			if !strings.Contains(got, `"statusLine": null`) || strings.Contains(got, "agent-hud") {
				t.Fatalf("the explicit null must come back as null:\n%s", got)
			}
		})
	}
}

// TestClaudeAgyUnwireLeavesANonCommandStatusLineAlone: the ownership guard on the built-in hosts
// refuses a preset or a null that was put in after the wire (it is somebody else's), and the
// file stays byte-identical.
func TestClaudeAgyUnwireLeavesANonCommandStatusLineAlone(t *testing.T) {
	for host, dir := range map[string]string{"claude": ".claude", "agy": ".gemini/antigravity-cli"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := filepath.Join(home, filepath.FromSlash(dir), "settings.json")
			doc := "{\n  \"theme\": \"dark\",\n  \"statusLine\": { \"type\": \"preset\", \"items\": [\"model\"] }\n}\n"
			writeFile(t, sp, doc)
			if _, err := settings.NewJSONSettingsStore(settings.WithEnv(env)).Unwire(host); !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("unwire over a preset: err=%v, want ErrForeignStatusLine", err)
			}
			if got := readFileT(t, sp); got != doc {
				t.Fatalf("the refused unwire changed the file:\n got: %q\nwant: %q", got, doc)
			}
		})
	}
}

// TestClaudeAgyUnwireWithoutOwnEntryKeepsTheBackup: like the command hosts, a file rewritten
// without agent-hud's command is left alone by unwire and the backup is kept for a later cycle.
// unwire used to restore whatever record sat at the host's path into any such file.
func TestClaudeAgyUnwireWithoutOwnEntryKeepsTheBackup(t *testing.T) {
	for host, dir := range map[string]string{"claude": ".claude", "agy": ".gemini/antigravity-cli"} {
		t.Run(host, func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			env := isolatedEnv(home, cfgHome)
			sp := filepath.Join(home, filepath.FromSlash(dir), "settings.json")
			writeFile(t, sp, foreignDocForDir(host, "a"))
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatal(err)
			}
			rewritten := "{\n  \"theme\": \"light\"\n}\n"
			writeFile(t, sp, rewritten)
			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if un.RestoredBackup || un.SkippedBackupReason != "" {
				t.Fatalf("unwire must be a no-op without agent-hud's entry: %+v", un)
			}
			if got := readFileT(t, sp); got != rewritten {
				t.Fatalf("unwire injected a status line into a file it is not part of:\n got: %q\nwant: %q", got, rewritten)
			}
			if _, err := os.Stat(res.BackupPath); err != nil {
				t.Fatalf("the backup must survive a no-op unwire: %v", err)
			}
		})
	}
}
