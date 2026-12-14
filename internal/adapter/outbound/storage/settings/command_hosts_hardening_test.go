package settings_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

// Below: four states of a command host's files that used to end in a silent loss, a false success
// or an "internal error": a status line written inside a larger inline table, a backup file that is
// not a backup record, a second copy of agent-hud's own entry made by hand, and a settings file
// that ends inside a line comment.

const otherHudBin = "/usr/local/bin/other-hud"

// hardeningEnv prepares an isolated home with doc as host's settings file and returns the store.
func hardeningEnv(t *testing.T, host, doc string) (*settings.JSONSettingsStore, string) {
	t.Helper()
	home := t.TempDir()
	cfgHome := filepath.Join(home, "xdg-config")
	sp := commandHostPaths(home, cfgHome)[host]
	writeFile(t, sp, doc)
	return settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome))), sp
}

// assertInlineTableRefusal checks a refused command: it explains the inline-table shape for host,
// names neither an internal error nor a --replace way out (there is none for this shape).
func assertInlineTableRefusal(t *testing.T, what, host string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s %s: no error, want a refusal", what, host)
	}
	if errors.Is(err, port.ErrForeignStatusLine) {
		t.Fatalf("%s %s: ErrForeignStatusLine promises a --replace that cannot work for an inline table", what, host)
	}
	msg := err.Error()
	if strings.Contains(msg, "internal error") {
		t.Fatalf("%s %s must not leak an internal error: %q", what, host, msg)
	}
	if !strings.Contains(msg, "inline table") || !strings.Contains(msg, host) {
		t.Fatalf("%s %s should explain the inline-table shape for the host, got %q", what, host, msg)
	}
}

// TestCommandHostRefusesStatusLineInsideABiggerInlineTable: grok's `ui` may be one inline table
// that holds the status line (`ui = { status_line = { command = ... } }`), and a status line may be
// an inline table spread over several lines. The line editor finds no line of its own to edit
// there. Unwire reported success without changing anything, wire said "internal error", and doctor
// called the file wired. Every entry point now refuses with one explanation and leaves the file
// byte-identical; a one-line inline table remains editable, as before.
func TestCommandHostRefusesStatusLineInsideABiggerInlineTable(t *testing.T) {
	type fx struct{ name, doc, where string }
	grok := func(cmd string) []fx {
		return []fx{
			{"nested in a one-line inline table",
				"# Grok Build config\nui = { theme = \"dark\", status_line = { type = \"command\", command = \"" + cmd + "\" } }\n",
				"inside a larger inline table"},
			{"nested in an inline table over several lines",
				"# Grok Build config\nui = {\n  theme = \"dark\",\n  status_line = {\n    type = \"command\",\n    command = \"" + cmd + "\"\n  },\n}\n",
				"inside a larger inline table"},
			{"a dotted key inside an inline table",
				"# Grok Build config\nui = {\n  theme = \"dark\",\n  status_line.command = \"" + cmd + "\",\n}\n",
				"inside a larger inline table"},
			{"the table itself, over several lines",
				"# Grok Build config\n[ui]\ntheme = \"dark\"\nstatus_line = {\n  type = \"command\",\n  command = \"" + cmd + "\"\n}\n",
				"inline table over several lines"},
		}
	}
	kimi := func(cmd string) []fx {
		return []fx{
			{"the table itself, over several lines",
				"# Kimi TUI config\nstatus_line = {\n  command = \"" + cmd + "\"\n}\n\n[ui]\ntheme = \"dark\"\n",
				"inline table over several lines"},
		}
	}
	for _, tc := range []struct {
		host string
		rows func(string) []fx
	}{{"grok", grok}, {"kimi", kimi}} {
		for _, who := range []struct{ name, cmd string }{{"a third-party command", otherHudBin}, {"agent-hud's own command", testBin + " render --host " + tc.host}} {
			for _, row := range tc.rows(who.cmd) {
				t.Run(tc.host+"/"+row.name+"/"+who.name, func(t *testing.T) {
					store, sp := hardeningEnv(t, tc.host, row.doc)

					st, err := store.Inspect(tc.host)
					if err != nil {
						t.Fatalf("inspect: %v", err)
					}
					if st.Wired || st.BackupExists || st.Command != who.cmd {
						t.Fatalf("inspect = %+v, want the command reported and nothing wired", st)
					}
					if wantForeign := who.cmd == otherHudBin; st.ForeignOwner != wantForeign {
						t.Fatalf("inspect ForeignOwner = %v, want %v", st.ForeignOwner, wantForeign)
					}
					if !strings.Contains(st.StatusMessage, "inline table") || strings.Contains(st.StatusMessage, "internal error") {
						t.Fatalf("inspect should name the inline-table shape: %q", st.StatusMessage)
					}

					_, wErr := store.WireWithOptions(tc.host, testBin, port.WireOptions{})
					assertInlineTableRefusal(t, "wire", tc.host, wErr)
					if !strings.Contains(wErr.Error(), row.where) {
						t.Fatalf("wire should say where the status line is written (%q): %q", row.where, wErr.Error())
					}
					if !strings.Contains(wErr.Error(), "(command \""+who.cmd+"\" is left untouched)") {
						t.Fatalf("wire should say that the command is left untouched: %q", wErr.Error())
					}
					_, wErr = store.WireWithOptions(tc.host, testBin, port.WireOptions{Replace: true})
					assertInlineTableRefusal(t, "wire --replace", tc.host, wErr)
					_, uErr := store.Unwire(tc.host)
					assertInlineTableRefusal(t, "unwire", tc.host, uErr)

					// The document is byte-identical and no backup was written.
					if got := readFileT(t, sp); got != row.doc {
						t.Fatalf("a refused command changed %s:\n got: %q\nwant: %q", sp, got, row.doc)
					}
					if st, err := store.Inspect(tc.host); err != nil || st.BackupExists || st.Wired {
						t.Fatalf("inspect after the refusals = %+v err=%v, want unwired without a backup", st, err)
					}
				})
			}
		}
	}

	// An empty status line nested in an inline table holds no command; it is refused all the same.
	for _, row := range []struct{ host, doc string }{
		{"grok", "# Grok Build config\nui = { status_line = {} }\n"},
		{"grok", "# Grok Build config\nui = {\n  status_line = {}\n}\n"},
	} {
		t.Run(row.host+"/empty/"+strings.ReplaceAll(row.doc, "\n", ""), func(t *testing.T) {
			store, sp := hardeningEnv(t, row.host, row.doc)
			st, err := store.Inspect(row.host)
			if err != nil || st.Wired || st.ForeignOwner || st.Command != "" || !strings.Contains(st.StatusMessage, "inline table") {
				t.Fatalf("inspect = %+v err=%v, want nothing wired and the shape named", st, err)
			}
			_, err = store.WireWithOptions(row.host, testBin, port.WireOptions{Replace: true})
			assertInlineTableRefusal(t, "wire", row.host, err)
			_, err = store.Unwire(row.host)
			assertInlineTableRefusal(t, "unwire", row.host, err)
			if got := readFileT(t, sp); got != row.doc {
				t.Fatalf("a refused command changed %s:\n got: %q\nwant: %q", sp, got, row.doc)
			}
		})
	}

	// The contrast that makes the rule plain: a one-line inline table is the documented shape and
	// is wired and unwired as always.
	for _, row := range []struct{ host, doc, keep string }{
		{"grok", "# Grok Build config\n[ui]\ntheme = \"dark\"\nstatus_line = { type = \"command\", command = \"" + otherHudBin + "\" }\n", "theme = \"dark\""},
		{"kimi", "# Kimi TUI config\nstatus_line = { command = \"" + otherHudBin + "\" }\n\n[ui]\ntheme = \"dark\"\n", "theme = \"dark\""},
	} {
		t.Run(row.host+"/one-line inline table", func(t *testing.T) {
			store, sp := hardeningEnv(t, row.host, row.doc)
			if _, err := store.WireWithOptions(row.host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			got := readFileT(t, sp)
			if !strings.Contains(got, "agent-hud") || !strings.Contains(got, row.keep) {
				t.Fatalf("wire:\n%s", got)
			}
			un, err := store.Unwire(row.host)
			if err != nil || !un.RestoredBackup {
				t.Fatalf("unwire = %+v err=%v, want the third-party status line restored", un, err)
			}
			if got := readFileT(t, sp); got != row.doc {
				t.Fatalf("unwire:\n got: %q\nwant: %q", got, row.doc)
			}
		})
	}
}

// brokenCommandHostBackupFiles lists backup files that are not backup records at all: what a
// truncated write, a merge tool or an editor leaves behind. why is the explanation unwire gives.
func brokenCommandHostBackupFiles(host string) []struct{ name, content, why string } {
	record := func(body string) string {
		return `{"backedUpAt":"2026-01-01T00:00:00Z","host":"` + host + `"` + body + "}\n"
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(`{"statusLine":{"type":"command","command":"` + otherHudBin + `"}}`))
	return []struct{ name, content, why string }{
		{"an empty file", "", "not a valid backup record"},
		{"plain text", "previous status line: " + otherHudBin + "\n", "not a valid backup record"},
		{"truncated JSON", `{"backedUpAt":"2026-01-01T00:00:00Z","hadPrevious":true,"host":"` + host + `","previousB64":"eyJ`,
			"not a valid backup record"},
		{"no previous document", record(`,"hadPrevious":false,"previousB64":"` + encoded + `","previousCmd":"` + otherHudBin + `"`),
			"holds no previous statusLine document"},
		{"an empty previous document", record(`,"hadPrevious":true,"previousB64":"","previousCmd":""`),
			"holds no previous statusLine document"},
		{"a previous document that is not base64", record(`,"hadPrevious":true,"previousB64":"not base64 !","previousCmd":"` + otherHudBin + `"`),
			"not valid base64"},
	}
}

// TestCommandHostUnwireExplainsABrokenBackupFile: a backup file that cannot be read as a backup
// record was mistaken for "no backup". Unwire then removed agent-hud's entry without a word and
// left the file in place, so doctor went on advertising a backup that would never come back. It is
// now set aside with an explanation, as a backup that parses but is useless already was, and
// unwire still goes through: a broken file must never keep a host wired.
func TestCommandHostUnwireExplainsABrokenBackupFile(t *testing.T) {
	for host, fx := range commandHostForeignDocuments() {
		for _, v := range brokenCommandHostBackupFiles(host) {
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
				// The backup is damaged behind agent-hud's back (truncated write, merge, editor, ...).
				writeFile(t, res.BackupPath, v.content)

				un, err := store.Unwire(host)
				if err != nil {
					t.Fatalf("unwire with a broken backup file must still unwire, got: %v", err)
				}
				if un.RestoredBackup || un.RestoredCommand != "" {
					t.Fatalf("nothing was restorable but UnwireResult reports a restore: %+v", un)
				}
				for _, want := range []string{"could not be restored", v.why, res.BackupPath + ".corrupt"} {
					if !strings.Contains(un.SkippedBackupReason, want) {
						t.Fatalf("UnwireResult must say %q: %+v", want, un)
					}
				}
				if strings.Contains(un.SkippedBackupReason, "internal error") {
					t.Fatalf("the explanation must not be an internal error: %+v", un)
				}
				got := readFileT(t, sp)
				if strings.Contains(got, "agent-hud") {
					t.Fatalf("unwire with a broken backup left agent-hud wired in %s:\n%s", host, got)
				}
				if !strings.Contains(got, fx.keep) {
					t.Fatalf("unwire dropped unrelated %s content %q:\n%s", host, fx.keep, got)
				}
				requireValidCommandHostDocument(t, host, got)

				// The broken file is kept byte for byte next to where it was, and is no longer a backup.
				if aside := readFileT(t, res.BackupPath+".corrupt"); aside != v.content {
					t.Fatalf("the broken backup was not kept as it was:\n got: %q\nwant: %q", aside, v.content)
				}
				if _, err := os.Stat(res.BackupPath); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("the broken backup is still in place at %s", res.BackupPath)
				}
				st, err := store.Inspect(host)
				if err != nil || st.Wired || st.BackupExists {
					t.Fatalf("inspect after unwire = %+v err=%v, want unwired without a backup", st, err)
				}
				// A second unwire is a harmless no-op — unless the fallback left the user's own
				// status-line choice behind. For kimi it does: the fallback deletes agent-hud's keys
				// only, so `[status_line]` keeps the `items` the user configured next to the command —
				// an existing status line without a command, protected like a third-party command
				// (exit 3, nothing touched) rather than deleted on a second pass.
				_, err = store.Unwire(host)
				if userKeepsStatusLineAfterFallback(host) {
					if !errors.Is(err, port.ErrForeignStatusLine) {
						t.Fatalf("second unwire over the status line the fallback left behind for %s: err=%v, want ErrForeignStatusLine", host, err)
					}
					if got := readFileT(t, sp); strings.Contains(got, "agent-hud") || !strings.Contains(got, fx.keep) {
						t.Fatalf("the refused second unwire changed %s:\n%s", host, got)
					}
					return
				}
				if err != nil {
					t.Fatalf("second unwire: %v", err)
				}
			})
		}
	}

	// A backup file that cannot be read at all is handled the same way.
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file modes do not keep root or Windows from reading a file")
	}
	for host, fx := range commandHostForeignDocuments() {
		t.Run(host+"/unreadable", func(t *testing.T) {
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)[host]
			writeFile(t, sp, fx.doc)
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
			res, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			if err := os.Chmod(res.BackupPath, 0); err != nil {
				t.Fatalf("chmod: %v", err)
			}
			t.Cleanup(func() { _ = os.Chmod(res.BackupPath+".corrupt", 0o600) })

			un, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire with an unreadable backup must still unwire, got: %v", err)
			}
			if un.RestoredBackup || !strings.Contains(un.SkippedBackupReason, "cannot be read") || !strings.Contains(un.SkippedBackupReason, ".corrupt") {
				t.Fatalf("UnwireResult = %+v, want an explanation and the file set aside", un)
			}
			if got := readFileT(t, sp); strings.Contains(got, "agent-hud") || !strings.Contains(got, fx.keep) {
				t.Fatalf("unwire:\n%s", got)
			}
			if _, err := os.Stat(res.BackupPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the unreadable backup is still in place at %s", res.BackupPath)
			}
		})
	}
}

// TestCommandHostUnwireRemovesEveryCopyOfItsOwnEntry: the restore puts the third-party status line
// back into the copy of agent-hud's entry a reader honors, the last. A second copy made by hand
// stayed in the document in front of it, so unwire reported success and left agent-hud in the
// file. Every copy that carries agent-hud's command goes.
func TestCommandHostUnwireRemovesEveryCopyOfItsOwnEntry(t *testing.T) {
	ours := testBin + " render --host copilot"
	entry := func(cmd string) string {
		return `{ "type": "command", "command": "` + cmd + `" }`
	}
	foreign := commandHostForeignDocuments()["copilot"].doc

	t.Run("a second copy behind the backed-up entry", func(t *testing.T) {
		home := t.TempDir()
		cfgHome := filepath.Join(home, "xdg-config")
		sp := commandHostPaths(home, cfgHome)["copilot"]
		writeFile(t, sp, foreign)
		store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
		res, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true})
		if err != nil {
			t.Fatalf("wire --replace: %v", err)
		}
		// The user copies agent-hud's entry by hand to the end of the file, as it is written now.
		hand := "// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": " + entry(ours) + ",\n  \"enableAutoUpdate\": true,\n  \"statusLine\": " + entry(ours) + "\n}\n"
		writeFile(t, sp, hand)

		un, err := store.Unwire("copilot")
		if err != nil {
			t.Fatalf("unwire: %v", err)
		}
		if !un.RestoredBackup || un.RestoredCommand != otherHudBin {
			t.Fatalf("unwire = %+v, want the third-party status line restored", un)
		}
		got := readFileT(t, sp)
		if strings.Contains(got, "agent-hud") {
			t.Fatalf("unwire left agent-hud's entry in the file:\n%s", got)
		}
		if n := strings.Count(got, `"statusLine"`); n != 1 || !strings.Contains(got, otherHudBin) {
			t.Fatalf("unwire must leave exactly the third-party status line, found %d:\n%s", n, got)
		}
		// The restored entry is the copy a reader honors, the last one, where the user put it. The
		// comment in front of the first copy introduced that copy and goes with it.
		if strings.Contains(got, "// keep this comment") {
			t.Fatalf("the comment of the removed copy must go with it:\n%s", got)
		}
		for _, keep := range []string{"// Copilot CLI settings", `"enableAutoUpdate": true`} {
			if !strings.Contains(got, keep) {
				t.Fatalf("unwire dropped %q:\n%s", keep, got)
			}
		}
		requireValidCommandHostDocument(t, "copilot", got)
		if _, err := os.Stat(res.BackupPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the backup was consumed by the restore and must be gone: %s", res.BackupPath)
		}

		// The third-party status line is back and is the owner again.
		if _, err := store.Unwire("copilot"); !errors.Is(err, port.ErrForeignStatusLine) {
			t.Fatalf("second unwire = %v, want ErrForeignStatusLine", err)
		}
		if got2 := readFileT(t, sp); got2 != got {
			t.Fatalf("the second unwire changed the file:\n got: %q\nwant: %q", got2, got)
		}
	})

	t.Run("a second copy in front of the entry", func(t *testing.T) {
		home := t.TempDir()
		cfgHome := filepath.Join(home, "xdg-config")
		sp := commandHostPaths(home, cfgHome)["copilot"]
		writeFile(t, sp, foreign)
		store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
		if _, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true}); err != nil {
			t.Fatalf("wire --replace: %v", err)
		}
		hand := "// Copilot CLI settings\n{\n  \"statusLine\": " + entry(ours) + ",\n  // keep this comment\n  \"statusLine\": " + entry(ours) + ",\n  \"enableAutoUpdate\": true\n}\n"
		writeFile(t, sp, hand)

		un, err := store.Unwire("copilot")
		if err != nil {
			t.Fatalf("unwire: %v", err)
		}
		if !un.RestoredBackup {
			t.Fatalf("unwire = %+v, want the third-party status line restored", un)
		}
		got := readFileT(t, sp)
		if strings.Contains(got, "agent-hud") || strings.Count(got, `"statusLine"`) != 1 || !strings.Contains(got, otherHudBin) {
			t.Fatalf("unwire must leave exactly the third-party status line:\n%s", got)
		}
		if !strings.Contains(got, "// keep this comment") || !strings.Contains(got, `"enableAutoUpdate": true`) {
			t.Fatalf("unwire dropped a comment or a setting:\n%s", got)
		}
		requireValidCommandHostDocument(t, "copilot", got)
	})

	// Without a backup there is nothing to restore: both copies simply go.
	for name, doc := range map[string]string{
		"two copies, no backup":     "{\n  \"statusLine\": " + entry(ours) + ",\n  \"enableAutoUpdate\": true,\n  \"statusLine\": " + entry(ours) + "\n}\n",
		"three copies, no comments": "{\"statusLine\":" + entry(ours) + ",\"statusLine\":" + entry(ours) + ",\"statusLine\":" + entry(ours) + "}\n",
	} {
		t.Run(name, func(t *testing.T) {
			store, sp := hardeningEnv(t, "copilot", doc)
			if st, err := store.Inspect("copilot"); err != nil || !st.Wired || st.BackupExists {
				t.Fatalf("inspect = %+v err=%v, want wired without a backup", st, err)
			}
			un, err := store.Unwire("copilot")
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if un.RestoredBackup || un.SkippedBackupReason != "" {
				t.Fatalf("unwire = %+v, want a plain removal", un)
			}
			got := readFileT(t, sp)
			if strings.Contains(got, "agent-hud") || strings.Contains(got, `"statusLine"`) {
				t.Fatalf("unwire left agent-hud's entry in the file:\n%s", got)
			}
			requireValidCommandHostDocument(t, "copilot", got)
			if st, err := store.Inspect("copilot"); err != nil || st.Wired || st.Command != "" {
				t.Fatalf("inspect after unwire = %+v err=%v, want not wired", st, err)
			}
		})
	}
}

// TestCommandHostUnwireRemovesACopyOfItsOwnEntryThatCarriesAComment: the copies above are plain
// JSON. A copy made by hand may hold a comment of its own, and a packed value that keeps it no
// longer decodes as plain JSON: every copy has to be read as the JSONC it is, or one stays behind
// an unwire that reports success.
func TestCommandHostUnwireRemovesACopyOfItsOwnEntryThatCarriesAComment(t *testing.T) {
	ours := testBin + " render --host copilot"
	copied := "{ // hand-made copy\n    \"type\": \"command\",\n    \"command\": \"" + ours + "\"\n  }"
	doc := "// Copilot CLI settings\n{\n  \"statusLine\": " + copied + ",\n  \"enableAutoUpdate\": true,\n  \"statusLine\": " + copied + "\n}\n"

	home := t.TempDir()
	cfgHome := filepath.Join(home, "xdg-config")
	sp := commandHostPaths(home, cfgHome)["copilot"]
	writeFile(t, sp, commandHostForeignDocuments()["copilot"].doc)
	store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
	if _, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true}); err != nil {
		t.Fatalf("wire --replace: %v", err)
	}
	writeFile(t, sp, doc)
	un, err := store.Unwire("copilot")
	if err != nil {
		t.Fatalf("unwire: %v", err)
	}
	if !un.RestoredBackup || un.RestoredCommand != otherHudBin {
		t.Fatalf("unwire = %+v, want the third-party status line restored", un)
	}
	got := readFileT(t, sp)
	if strings.Contains(got, "agent-hud") || strings.Count(got, `"statusLine"`) != 1 || !strings.Contains(got, otherHudBin) {
		t.Fatalf("unwire must leave exactly the third-party status line:\n%s", got)
	}
	for _, keep := range []string{"// Copilot CLI settings", `"enableAutoUpdate": true`} {
		if !strings.Contains(got, keep) {
			t.Fatalf("unwire dropped %q:\n%s", keep, got)
		}
	}
	requireValidCommandHostDocument(t, "copilot", got)
}

// TestCopilotSettingsFileEndingInsideLineComment: a settings.json whose last line is a comment no
// editor ends with a line break is valid JSONC. Copilot's hosts read it; agent-hud's parser alone
// rejected it, so doctor, wire and unwire refused a file nothing is wrong with.
func TestCopilotSettingsFileEndingInsideLineComment(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		spelling := "LF"
		if eol == "\r\n" {
			spelling = "CRLF"
		}
		t.Run(spelling, func(t *testing.T) {
			doc := strings.ReplaceAll("// Copilot CLI settings\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \""+otherHudBin+"\" },\n  \"enableAutoUpdate\": true\n} // end of file", "\n", eol)
			store, sp := hardeningEnv(t, "copilot", doc)

			st, err := store.Inspect("copilot")
			if err != nil || !st.ForeignOwner || st.Command != otherHudBin {
				t.Fatalf("inspect = %+v err=%v, want the third-party status line reported", st, err)
			}
			if _, err := store.WireWithOptions("copilot", testBin, port.WireOptions{}); !errors.Is(err, port.ErrForeignStatusLine) {
				t.Fatalf("wire without --replace = %v, want ErrForeignStatusLine", err)
			}
			if got := readFileT(t, sp); got != doc {
				t.Fatalf("a refused wire changed the file:\n got: %q\nwant: %q", got, doc)
			}

			res, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			wired := readFileT(t, sp)
			if !strings.HasSuffix(wired, eol) {
				t.Fatalf("a file that ends inside a line comment must come back with the line break it lacked: %q", wired)
			}
			for _, keep := range []string{"// Copilot CLI settings", "// keep this comment", "// end of file", `"enableAutoUpdate": true`} {
				if !strings.Contains(wired, keep) {
					t.Fatalf("wire dropped %q:\n%s", keep, wired)
				}
			}
			if !strings.Contains(wired, "agent-hud") {
				t.Fatalf("wire did not write agent-hud's entry:\n%s", wired)
			}
			requireValidCommandHostDocument(t, "copilot", wired)
			if st, err := store.Inspect("copilot"); err != nil || !st.Wired || !st.BackupExists {
				t.Fatalf("inspect after wire = %+v err=%v, want wired with a backup", st, err)
			}

			un, err := store.Unwire("copilot")
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if !un.RestoredBackup || un.RestoredCommand != otherHudBin {
				t.Fatalf("unwire = %+v, want the third-party status line restored", un)
			}
			// The backup is the file byte for byte, as it was written: without the line break.
			if got := readFileT(t, sp); got != doc {
				t.Fatalf("unwire:\n got: %q\nwant: %q", got, doc)
			}
			if _, err := os.Stat(res.BackupPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the backup must be consumed by the restore: %s", res.BackupPath)
			}

			// A block comment that is never closed is not a document; nothing is done to the file.
			broken := strings.ReplaceAll("{\n  \"enableAutoUpdate\": true\n} /* never closed", "\n", eol)
			writeFile(t, sp, broken)
			if _, err := store.Inspect("copilot"); err == nil {
				t.Fatalf("inspect must refuse a document that ends inside a block comment")
			}
			if _, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true}); err == nil {
				t.Fatalf("wire must refuse a document that ends inside a block comment")
			}
			if got := readFileT(t, sp); got != broken {
				t.Fatalf("a refused wire changed the file:\n got: %q\nwant: %q", got, broken)
			}
		})
	}
}

// TestCommandHostMultiLineCommandKeepsEndOfLineComment: the command wire replaces need not be a
// one-line value. A multi-line command whose closing delimiter sits behind its last words keeps
// the comment at the end of that line on wire, and unwire gives the line back with it, exactly as
// for a one-line command. And nothing is written behind agent-hud's command when the last line of
// the string merely looks like a comment or like an assignment with one. The tail of a value is
// not a line of its own: wire used to read it as one, so the note was dropped (for good as soon
// as anything else in the file changed) and text of the replaced string was written behind
// agent-hud's command as if it were a comment.
func TestCommandHostMultiLineCommandKeepsEndOfLineComment(t *testing.T) {
	const kimiOwn = `command = "/data/agent-hud/bin/agent-hud render --host kimi"`
	kimiPlain := "[status_line]\n" + kimiOwn + "\n\n[other]\nx = 1\n"
	for _, tc := range []struct {
		name, host string
		before     string // the file agent-hud backs up
		wired      string // the file wire must write
		after      string // the file after an edit to [other] and unwire
	}{
		{"kimi: a basic string closing behind its last words", "kimi",
			"[status_line]\ncommand = \"\"\"\n/old/other-hud --flag\"\"\" # my note\n\n[other]\nx = 1\n",
			"[status_line]\n" + kimiOwn + " # my note\n\n[other]\nx = 1\n",
			"[status_line]\ncommand = \"/old/other-hud --flag\" # my note\n\n[other]\nx = 2\n"},
		{"kimi: a literal string closing behind its last words", "kimi",
			"[status_line]\ncommand = '''\n/old/other-hud --flag''' # my note\n\n[other]\nx = 1\n",
			"[status_line]\n" + kimiOwn + " # my note\n\n[other]\nx = 1\n",
			"[status_line]\ncommand = \"/old/other-hud --flag\" # my note\n\n[other]\nx = 2\n"},
		{"grok: a basic string closing behind its last words", "grok",
			"[ui.status_line]\ntype = \"command\"\ncommand = \"\"\"\n/old/other-hud --flag\"\"\" # my note\n\n[other]\nx = 1\n",
			"[ui.status_line]\ntype = \"command\"\ncommand = \"/data/agent-hud/bin/agent-hud render --host grok\" # my note\n\n[other]\nx = 1\n",
			"[ui.status_line]\ntype = \"command\"\ncommand = \"/old/other-hud --flag\" # my note\n\n[other]\nx = 2\n"},
		{"kimi: the last line of the string looks like a comment", "kimi",
			"[status_line]\ncommand = '''\n# the last line of my script'''\n\n[other]\nx = 1\n",
			kimiPlain,
			"[status_line]\ncommand = \"# the last line of my script\"\n\n[other]\nx = 2\n"},
		{"kimi: the last line of the string looks like an assignment", "kimi",
			"[status_line]\ncommand = '''\nx = 1 # not a comment'''\n\n[other]\nx = 1\n",
			kimiPlain,
			"[status_line]\ncommand = \"x = 1 # not a comment\"\n\n[other]\nx = 2\n"},
		{"kimi: a hash glued to a word and the closing delimiter", "kimi",
			"[status_line]\ncommand = \"\"\"\ncurl -s https://example.invalid/status#top\"\"\"\n\n[other]\nx = 1\n",
			kimiPlain,
			"[status_line]\ncommand = \"curl -s https://example.invalid/status#top\"\n\n[other]\nx = 2\n"},
		{"kimi: an array closing behind its last element", "kimi",
			"[status_line]\nargs = [\n  \"a\",\n  \"b\"] # keep me\ncommand = \"/old/other-hud\"\n\n[other]\nx = 1\n",
			"[status_line]\nargs = [\n  \"a\",\n  \"b\"] # keep me\n" + kimiOwn + "\n\n[other]\nx = 1\n",
			"[status_line]\nargs = [\n  \"a\",\n  \"b\"] # keep me\ncommand = \"/old/other-hud\"\n\n[other]\nx = 2\n"},
	} {
		// LF and CRLF, with and without a UTF-8 BOM.
		for _, eol := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\xef\xbb\xbf"} {
				ctx := fmt.Sprintf("eol=%q bom=%d %s", eol, len(bom), tc.name)
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				sp := commandHostPaths(home, cfgHome)[tc.host]
				fix := func(s string) string { return bom + strings.ReplaceAll(s, "\n", eol) }
				before, wired, after := fix(tc.before), fix(tc.wired), fix(tc.after)
				store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
				wire := func() {
					t.Helper()
					writeFile(t, sp, before)
					if _, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{Replace: true}); err != nil {
						t.Fatalf("%s: wire --replace: %v", ctx, err)
					}
					if got := readFileT(t, sp); got != wired {
						t.Errorf("%s: wire did not write the file it must\nwant:\n%q\ngot:\n%q", ctx, wired, got)
					}
				}
				unwire := func(want string) {
					t.Helper()
					res, err := store.Unwire(tc.host)
					if err != nil {
						t.Fatalf("%s: unwire: %v", ctx, err)
					}
					if !res.RestoredBackup || res.SkippedBackupReason != "" {
						t.Fatalf("%s: backup must be restorable, got restored=%v skip=%q", ctx, res.RestoredBackup, res.SkippedBackupReason)
					}
					if got := readFileT(t, sp); got != want {
						t.Errorf("%s: unwire did not write the file it must\nwant:\n%q\ngot:\n%q", ctx, want, got)
					}
				}

				// Wire, then unwire with nothing else changed: the backup is replayed byte for byte.
				wire()
				unwire(before)

				// Wire, change another setting, unwire: the command's line comes back with its note.
				wire()
				edited := strings.Replace(wired, "x = 1", "x = 2", 1)
				if edited == wired {
					t.Fatalf("%s: the edit did not apply to:\n%s", ctx, wired)
				}
				writeFile(t, sp, edited)
				unwire(after)
			}
		}
	}
}

// TestCommandHostMultiLineCommandWithALineBreakOfItsOwn: a command spread over several lines comes
// back as a basic string on agent-hud's line. The line break inside the value is the file's own: a
// CRLF file holds CRLF inside the string, and that is what the host reads and what is written back.
func TestCommandHostMultiLineCommandWithALineBreakOfItsOwn(t *testing.T) {
	for _, tc := range []struct{ eol, breakSpelling string }{{"\n", `\n`}, {"\r\n", `\r\n`}} {
		home := t.TempDir()
		cfgHome := filepath.Join(home, "xdg-config")
		sp := commandHostPaths(home, cfgHome)["grok"]
		before := "[ui.status_line]\ntype = \"command\"\ncommand = '''\ncd /tmp &&\nmy-hud --flag'''\n\n[other]\nx = 1\n"
		want := "[ui.status_line]\ntype = \"command\"\ncommand = \"cd /tmp &&" + tc.breakSpelling + "my-hud --flag\"\n\n[other]\nx = 2\n"
		store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
		writeFile(t, sp, strings.ReplaceAll(before, "\n", tc.eol))
		if _, err := store.WireWithOptions("grok", testBin, port.WireOptions{Replace: true}); err != nil {
			t.Fatalf("eol=%q: wire: %v", tc.eol, err)
		}
		wired := readFileT(t, sp)
		if strings.Contains(wired, "my-hud") {
			t.Fatalf("eol=%q: the third-party command survived the wire:\n%s", tc.eol, wired)
		}
		edited := strings.Replace(wired, "x = 1", "x = 2", 1)
		writeFile(t, sp, edited)
		res, err := store.Unwire("grok")
		if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
			t.Fatalf("eol=%q: unwire: err=%v restored=%v skip=%q", tc.eol, err, res.RestoredBackup, res.SkippedBackupReason)
		}
		got := readFileT(t, sp)
		if got != strings.ReplaceAll(want, "\n", tc.eol) {
			t.Errorf("eol=%q: unwire did not spell the value as the file does\nwant:\n%q\ngot:\n%q", tc.eol, want, got)
		}
		requireValidCommandHostDocument(t, "grok", got)
	}
}

// TestCommandHostInlineTableTrailingComma: the TOML reader accepts a comma behind the last entry of
// an inline table. Wire used to append `, command = ...` behind that comma, which is not TOML, and
// answered "internal error"; unwire then had a backup it could not use. The comma stays the last
// one through a wire and through an unwire, so the file comes back byte for byte.
func TestCommandHostInlineTableTrailingComma(t *testing.T) {
	for _, tc := range []struct {
		name, host, replace string
		before, wired       string
	}{
		{"kimi: the command replaced in place", "kimi", "replace",
			"status_line = { refresh_ms = 250, command = \"/old/other-hud\", }\n\n[other]\nx = 1\n",
			"status_line = { refresh_ms = 250, command = \"%s\", }\n\n[other]\nx = 1\n"},
		{"grok: type goes in behind the command", "grok", "replace",
			"[ui]\nstatus_line = { command = \"/old/other-hud\", }\n\n[other]\nx = 1\n",
			"[ui]\nstatus_line = { command = \"%s\", type = \"command\", }\n\n[other]\nx = 1\n"},
		// A table that holds only the user's own keys is an existing status-line choice (not "absent"):
		// wire needs --replace, backs the file up, and unwire restores it byte for byte.
		{"kimi: the command goes in behind a sibling, with a backup", "kimi", "replace",
			"status_line = { refresh_ms = 250, }\n\n[other]\nx = 1\n",
			"status_line = { refresh_ms = 250, command = \"%s\", }\n\n[other]\nx = 1\n"},
	} {
		for _, edit := range []string{"", "x = 1"} {
			t.Run(tc.name+" edit="+edit, func(t *testing.T) {
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				sp := commandHostPaths(home, cfgHome)[tc.host]
				writeFile(t, sp, tc.before)
				store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
				wres, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{Replace: tc.replace != ""})
				if err != nil {
					t.Fatalf("wire: %v", err)
				}
				wired := strings.ReplaceAll(wres.Command, "%", "%%")
				wired = fmt.Sprintf(tc.wired, wired)
				if got := readFileT(t, sp); got != wired {
					t.Fatalf("wire did not write the file it must\nwant:\n%q\ngot:\n%q", wired, got)
				}
				requireValidCommandHostDocument(t, tc.host, wired)
				if edit != "" {
					writeFile(t, sp, strings.Replace(wired, edit, "x = 2", 1))
				}
				res, err := store.Unwire(tc.host)
				if err != nil {
					t.Fatalf("unwire: %v", err)
				}
				if res.RestoredBackup != (tc.replace != "") || res.SkippedBackupReason != "" {
					t.Fatalf("restored=%v skip=%q", res.RestoredBackup, res.SkippedBackupReason)
				}
				want := tc.before
				if edit != "" {
					want = strings.Replace(want, edit, "x = 2", 1)
				}
				if got := readFileT(t, sp); got != want {
					t.Errorf("unwire did not give the file back\nwant:\n%q\ngot:\n%q", want, got)
				}
			})
		}
	}
}

// commandHostBackupOnDisk mirrors the JSON writeCommandHostBackup writes.
type commandHostBackupOnDisk struct {
	Host        string `json:"host"`
	BackedUpAt  string `json:"backedUpAt"`
	HadPrevious bool   `json:"hadPrevious"`
	PreviousB64 string `json:"previousB64"`
	PreviousCmd string `json:"previousCmd"`
	WiredB64    string `json:"wiredB64"`
}

// TestCommandHostBackupRecordsWhatWireWrote: unwire tells "untouched since the wire" by the document
// the wire itself recorded, not by rendering the backup again with whichever renderer runs at
// unwire time. Each backup holds the file as it was before the wire and as the wire left it.
func TestCommandHostBackupRecordsWhatWireWrote(t *testing.T) {
	for host, fx := range commandHostForeignDocuments() {
		t.Run(host, func(t *testing.T) {
			store, sp := hardeningEnv(t, host, fx.doc)
			wres, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("wire: %v", err)
			}
			raw, err := os.ReadFile(wres.BackupPath)
			if err != nil {
				t.Fatal(err)
			}
			var rec commandHostBackupOnDisk
			if err := json.Unmarshal(raw, &rec); err != nil {
				t.Fatalf("backup is not a JSON record: %v\n%s", err, raw)
			}
			previous, err := base64.StdEncoding.DecodeString(rec.PreviousB64)
			if err != nil || string(previous) != fx.doc {
				t.Errorf("previousB64 must hold the document as it was before the wire (err=%v)\n got: %q\nwant: %q", err, previous, fx.doc)
			}
			wired, err := base64.StdEncoding.DecodeString(rec.WiredB64)
			if got := readFileT(t, sp); err != nil || string(wired) != got {
				t.Errorf("wiredB64 must hold the file as the wire left it (err=%v)\n got: %q\nwant: %q", err, wired, got)
			}
			res, err := store.Unwire(host)
			if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
				t.Fatalf("unwire: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
			}
			if got := readFileT(t, sp); got != fx.doc {
				t.Errorf("unwire must replay the backup byte for byte\n got: %q\nwant: %q", got, fx.doc)
			}
		})
	}
}

// TestCommandHostUnwireAcceptsBackupWithoutRecordedWire: a backup written before the record existed
// has no wiredB64. It stays usable: the file is then judged by rendering the backup, which is right
// for a file the same build wired.
func TestCommandHostUnwireAcceptsBackupWithoutRecordedWire(t *testing.T) {
	for host, fx := range commandHostForeignDocuments() {
		t.Run(host, func(t *testing.T) {
			store, sp := hardeningEnv(t, host, fx.doc)
			wres, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("wire: %v", err)
			}
			raw, err := os.ReadFile(wres.BackupPath)
			if err != nil {
				t.Fatal(err)
			}
			// The shape a build that predates the record writes: no wiredB64 key at all.
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			delete(fields, "wiredB64")
			older, err := json.MarshalIndent(fields, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, wres.BackupPath, string(older)+"\n")
			// The same with a record that does not decode: treated as absent, not as a broken backup.
			if err := os.WriteFile(wres.BackupPath+".undecodable", []byte(strings.Replace(string(older), "\n}", ",\n  \"wiredB64\": \"%%%\"\n}", 1)), 0o600); err != nil {
				t.Fatal(err)
			}

			res, err := store.Unwire(host)
			if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
				t.Fatalf("unwire: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
			}
			if got := readFileT(t, sp); got != fx.doc {
				t.Errorf("unwire must replay the backup byte for byte\n got: %q\nwant: %q", got, fx.doc)
			}
			if _, err := os.Stat(wres.BackupPath); !os.IsNotExist(err) {
				t.Errorf("consumed backup must be removed (stat err=%v)", err)
			}

			// Wire again, swap the undecodable record in: same outcome.
			if _, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("second wire: %v", err)
			}
			bad, err := os.ReadFile(wres.BackupPath + ".undecodable")
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, wres.BackupPath, string(bad))
			res, err = store.Unwire(host)
			if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
				t.Fatalf("unwire with an undecodable record: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
			}
			if got := readFileT(t, sp); got != fx.doc {
				t.Errorf("unwire must replay the backup byte for byte\n got: %q\nwant: %q", got, fx.doc)
			}
		})
	}
}

// TestCommandHostUnwireNeverReplaysABackupHoldingItsOwnCommand: the record only widens the cases in
// which a backup is replayed. A backup whose document carries agent-hud's own command is never
// one, whatever the file holds: it is set aside with the reason and agent-hud's entry goes.
func TestCommandHostUnwireNeverReplaysABackupHoldingItsOwnCommand(t *testing.T) {
	for host, fx := range commandHostForeignDocuments() {
		t.Run(host, func(t *testing.T) {
			store, sp := hardeningEnv(t, host, fx.doc)
			wres, err := store.WireWithOptions(host, testBin, port.WireOptions{Replace: true})
			if err != nil {
				t.Fatalf("wire: %v", err)
			}
			// A backup whose previous document is the wired file itself: current, previous and the
			// record are now one document, the case the replay path must still refuse.
			raw, err := os.ReadFile(wres.BackupPath)
			if err != nil {
				t.Fatal(err)
			}
			var rec commandHostBackupOnDisk
			if err := json.Unmarshal(raw, &rec); err != nil {
				t.Fatal(err)
			}
			rec.PreviousB64, rec.PreviousCmd = rec.WiredB64, testBin+" render --host "+host
			handMade, err := json.MarshalIndent(rec, "", " ")
			if err != nil {
				t.Fatal(err)
			}
			handMade = append(handMade, '\n')
			writeFile(t, wres.BackupPath, string(handMade))

			res, err := store.Unwire(host)
			if err != nil {
				t.Fatalf("unwire: %v", err)
			}
			if res.RestoredBackup || !strings.Contains(res.SkippedBackupReason, "does not contain a previous statusLine") {
				t.Fatalf("a backup holding agent-hud's own command must not be replayed: restored=%v skip=%q", res.RestoredBackup, res.SkippedBackupReason)
			}
			got := readFileT(t, sp)
			requireValidCommandHostDocument(t, host, got)
			if strings.Contains(got, "agent-hud") {
				t.Errorf("agent-hud's command survived the unwire:\n%s", got)
			}
			aside, err := os.ReadFile(wres.BackupPath + ".corrupt")
			if err != nil || string(aside) != string(handMade) {
				t.Errorf("the unusable backup must be set aside as it is (err=%v)", err)
			}
			if _, err := os.Stat(wres.BackupPath); !os.IsNotExist(err) {
				t.Errorf("the backup must have left its path (stat err=%v)", err)
			}
		})
	}
}

// TestCommandHostUnwireReplaysAnUntouchedFileHoldingNaN: NaN is not equal to itself, so a Kimi or
// Grok file holding one anywhere compared different from its own rendering and was judged edited
// although nobody had touched it: the backup was not replayed and the blank lines the wire
// normalizes stayed gone. A NaN next to the command used to do worse: the transplant could not
// spell it back and set a perfectly good backup aside as unusable.
func TestCommandHostUnwireReplaysAnUntouchedFileHoldingNaN(t *testing.T) {
	for _, tc := range []struct{ host, doc string }{
		{"kimi", "\n\n# Kimi TUI settings\n[status_line]\ncommand = \"/old/other-hud\" # my note\n\n[other]\nx = nan\n"},
		{"kimi", "[status_line]\ncommand = \"/old/other-hud\" # my note\nrefresh_ms = -nan\n\n[other]\ny = [1, nan]\n"},
		{"grok", "\n# Grok Build config\n[ui.status_line]\ntype = \"command\" # the type\ncommand = '/old/other-hud' # my note\n\n[ui]\nratio = nan\n"},
	} {
		// Nothing changed since the wire: byte for byte.
		store, sp := hardeningEnv(t, tc.host, tc.doc)
		if _, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{Replace: true}); err != nil {
			t.Fatalf("%s: wire: %v", tc.host, err)
		}
		res, err := store.Unwire(tc.host)
		if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
			t.Fatalf("%s: unwire: err=%v restored=%v skip=%q", tc.host, err, res.RestoredBackup, res.SkippedBackupReason)
		}
		if got := readFileT(t, sp); got != tc.doc {
			t.Errorf("%s: an untouched file must come back byte for byte\nwant: %q\ngot:  %q", tc.host, tc.doc, got)
		}
	}
	// grok's type is agent-hud's key there: a NaN written in it is put back as it is spelled.
	store, sp := hardeningEnv(t, "grok", "[ui.status_line]\ntype = nan # the type\ncommand = \"/old/other-hud\"\n\n[other]\nx = 1\n")
	if _, err := store.WireWithOptions("grok", testBin, port.WireOptions{Replace: true}); err != nil {
		t.Fatalf("grok type = nan: wire: %v", err)
	}
	wired := readFileT(t, sp)
	if !strings.Contains(wired, "type = \"command\" # the type") {
		t.Fatalf("grok type = nan: wire did not write its own type\n%s", wired)
	}
	writeFile(t, sp, strings.Replace(wired, "x = 1", "x = 2", 1))
	res, err := store.Unwire("grok")
	if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
		t.Fatalf("grok type = nan: unwire: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
	}
	want := "[ui.status_line]\ntype = nan # the type\ncommand = \"/old/other-hud\"\n\n[other]\nx = 2\n"
	if got := readFileT(t, sp); got != want {
		t.Errorf("grok type = nan: unwire did not put the value back as spelled\nwant: %q\ngot:  %q", want, got)
	}
}

// TestCopilotRestoreFollowsTheLineEndingOfTheCurrentFile: the backup is a CRLF file and the file on
// disk was rewritten with LF while it was wired, another setting changed besides. The entry restored
// from the backup is a multi-line value packed with CRLF; it is written into the file with the line
// ending of that file. It used to bring its CRLF along and leave a document with two line endings.
// The same the other way round.
func TestCopilotRestoreFollowsTheLineEndingOfTheCurrentFile(t *testing.T) {
	for _, tc := range []struct{ name, atWire, whileWired string }{
		{"CRLF at wire, LF while wired", "\r\n", "\n"},
		{"LF at wire, CRLF while wired", "\n", "\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const before = "// Copilot CLI settings\n{\n  \"statusLine\": {\n    \"type\": \"command\",\n    \"command\": \"" + otherHudBin + "\"\n  },\n  \"enableAutoUpdate\": true\n}\n"
			home := t.TempDir()
			cfgHome := filepath.Join(home, "xdg-config")
			sp := commandHostPaths(home, cfgHome)["copilot"]
			store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
			writeFile(t, sp, strings.ReplaceAll(before, "\n", tc.atWire))
			if _, err := store.WireWithOptions("copilot", testBin, port.WireOptions{Replace: true}); err != nil {
				t.Fatalf("wire --replace: %v", err)
			}
			wired := readFileT(t, sp)
			if n, cr := strings.Count(wired, "\n"), strings.Count(wired, "\r\n"); (tc.atWire == "\r\n" && n != cr) || (tc.atWire == "\n" && cr != 0) {
				t.Fatalf("wire did not keep the file's line ending:\n%q", wired)
			}
			if !strings.Contains(wired, "agent-hud") || strings.Contains(wired, otherHudBin) {
				t.Fatalf("wire did not replace the command:\n%s", wired)
			}

			// While wired the file is rewritten with the other line ending, and another setting is
			// changed besides, so that the backup is not replayed: the backed-up entry is put back
			// into the file as it is now.
			rewritten := strings.ReplaceAll(wired, tc.atWire, tc.whileWired)
			now := strings.Replace(rewritten, `"enableAutoUpdate": true`, `"enableAutoUpdate": false`, 1)
			if now == rewritten {
				t.Fatalf("the edit did not apply to:\n%q", rewritten)
			}
			writeFile(t, sp, now)
			res, err := store.Unwire("copilot")
			if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" || res.RestoredCommand != otherHudBin {
				t.Fatalf("unwire = %+v err=%v, want the third-party status line restored", res, err)
			}
			got := readFileT(t, sp)
			const want = "// Copilot CLI settings\n{\n  \"statusLine\": {\n    \"type\": \"command\",\n    \"command\": \"" + otherHudBin + "\"\n  },\n  \"enableAutoUpdate\": false\n}\n"
			if got != strings.ReplaceAll(want, "\n", tc.whileWired) {
				t.Errorf("the restored entry does not follow the line ending of the current file:\nwant: %q\ngot:  %q", strings.ReplaceAll(want, "\n", tc.whileWired), got)
			}
			if st, err := store.Inspect("copilot"); err != nil || st.Wired || !st.ForeignOwner || st.Command != otherHudBin || st.BackupExists {
				t.Fatalf("inspect = %+v err=%v, want the third-party status line and no backup left", st, err)
			}
		})
	}
}
