package settings_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

// Below: what the TOML line editor does to a Kimi or Grok settings file it did not write itself.
// It edits the status line inside the file as it is — an inline table on its braces, a command in
// its line, a new table at the end — and leaves every other byte alone: the comment behind a
// closing brace, a sibling behind an odd number of quote characters, the blank lines that open and
// close the file, a last line without a line break, each line's own line ending and the BOM.

// tomlFidelityEnv prepares an isolated home with doc as host's settings file.
func tomlFidelityEnv(t *testing.T, host, doc string) (*settings.JSONSettingsStore, string) {
	t.Helper()
	home := t.TempDir()
	cfgHome := filepath.Join(home, "xdg-config")
	sp := commandHostPaths(home, cfgHome)[host]
	writeFile(t, sp, doc)
	return settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome))), sp
}

// TestCommandHostInlineTableKeepsTheRestOfTheLine: an inline status line is edited between its
// braces and nothing else on the line moves. The closing brace is found with the TOML lexer, so a
// brace in the comment behind the table stays a comment: looking for the last '}' of the line took
// the comment's, and wire answered "internal error". The entries are cut with the lexer as well, so
// a sibling behind a string with an odd number of quote characters — three apostrophes around a
// value holding one, three quotation marks around a value holding one — survives the wire (the
// comma-splitter took it for part of the string and dropped it), and the restored value is spelled
// as the backup spells it instead of being quoted afresh. The key keeps its quoting, and the
// indentation and the comment stay. With LF and CRLF, with and without a BOM: wire --replace,
// unwire with nothing else changed (the backup is replayed), and unwire after another setting was
// changed (the entry is put back into the file as it is now).
func TestCommandHostInlineTableKeepsTheRestOfTheLine(t *testing.T) {
	for _, tc := range []struct {
		name, host string
		before     string // the file agent-hud backs up
		wired      string // the file wire must write; %s is agent-hud's command
		after      string // the file after an edit to [other] and unwire
	}{
		{"kimi: a brace in the comment behind the table", "kimi",
			"status_line = { command = \"/old/other-hud\" } # } tail\n\n[other]\nx = 1\n",
			"status_line = { command = \"%s\" } # } tail\n\n[other]\nx = 1\n",
			"status_line = { command = \"/old/other-hud\" } # } tail\n\n[other]\nx = 2\n"},
		{"kimi: the comment glued to the brace, the line indented", "kimi",
			"  status_line = { command = \"/old/other-hud\" }# } note\n\n[other]\nx = 1\n",
			"  status_line = { command = \"%s\" }# } note\n\n[other]\nx = 1\n",
			"  status_line = { command = \"/old/other-hud\" }# } note\n\n[other]\nx = 2\n"},
		{"kimi: braces and a hash inside the value, a brace in the comment", "kimi",
			"status_line = { command = \"/old/other-hud }#\", refresh_ms = 250 } # }\n\n[other]\nx = 1\n",
			"status_line = { command = \"%s\", refresh_ms = 250 } # }\n\n[other]\nx = 1\n",
			"status_line = { command = \"/old/other-hud }#\", refresh_ms = 250 } # }\n\n[other]\nx = 2\n"},
		{"grok: braces in the comment, the type agent-hud adds goes again", "grok",
			"[ui]\nstatus_line = { command = \"/old/other-hud\" } # } and {\n\n[other]\nx = 1\n",
			"[ui]\nstatus_line = { command = \"%s\", type = \"command\" } # } and {\n\n[other]\nx = 1\n",
			"[ui]\nstatus_line = { command = \"/old/other-hud\" } # } and {\n\n[other]\nx = 2\n"},
		{"kimi: a literal string with an apostrophe, a sibling behind it", "kimi",
			"status_line = { command = '''it's ok''', refresh_ms = 250 }\n\n[other]\nx = 1\n",
			"status_line = { command = \"%s\", refresh_ms = 250 }\n\n[other]\nx = 1\n",
			"status_line = { command = '''it's ok''', refresh_ms = 250 }\n\n[other]\nx = 2\n"},
		{"kimi: a string in three quotation marks holding one, a sibling behind it", "kimi",
			"status_line = { command = \"\"\"/old/other-hud \"q\"\"\", refresh_ms = 250 }\n\n[other]\nx = 1\n",
			"status_line = { command = \"%s\", refresh_ms = 250 }\n\n[other]\nx = 1\n",
			"status_line = { command = \"\"\"/old/other-hud \"q\"\"\", refresh_ms = 250 }\n\n[other]\nx = 2\n"},
		{"grok: a literal string, a sibling, a trailing comma and a comment", "grok",
			"[ui]\nstatus_line = { command = '''it's ok''', refresh_ms = 250, } # see {x}\n\n[other]\nx = 1\n",
			"[ui]\nstatus_line = { command = \"%s\", refresh_ms = 250, type = \"command\", } # see {x}\n\n[other]\nx = 1\n",
			"[ui]\nstatus_line = { command = '''it's ok''', refresh_ms = 250, } # see {x}\n\n[other]\nx = 2\n"},
		{"kimi: the keys quoted, a literal value", "kimi",
			"\"status_line\" = { 'command' = '/old/other-hud' }\n\n[other]\nx = 1\n",
			"\"status_line\" = { 'command' = \"%s\" }\n\n[other]\nx = 1\n",
			"\"status_line\" = { 'command' = '/old/other-hud' }\n\n[other]\nx = 2\n"},
		{"kimi: the spacing between the entries", "kimi",
			"status_line = { command = \"/old/other-hud\",refresh_ms = 250,\ttheme = \"dark\" }\n\n[other]\nx = 1\n",
			"status_line = { command = \"%s\",refresh_ms = 250,\ttheme = \"dark\" }\n\n[other]\nx = 1\n",
			"status_line = { command = \"/old/other-hud\",refresh_ms = 250,\ttheme = \"dark\" }\n\n[other]\nx = 2\n"},
	} {
		// LF and CRLF, with and without a UTF-8 BOM.
		for _, eol := range []string{"\n", "\r\n"} {
			for _, bom := range []string{"", "\xef\xbb\xbf"} {
				ctx := fmt.Sprintf("eol=%q bom=%d %s", eol, len(bom), tc.name)
				home := t.TempDir()
				cfgHome := filepath.Join(home, "xdg-config")
				sp := commandHostPaths(home, cfgHome)[tc.host]
				fix := func(s string) string { return bom + strings.ReplaceAll(s, "\n", eol) }
				before := fix(tc.before)
				store := settings.NewJSONSettingsStore(settings.WithEnv(isolatedEnv(home, cfgHome)))
				wire := func() string {
					t.Helper()
					writeFile(t, sp, before)
					wres, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{Replace: true})
					if err != nil {
						t.Fatalf("%s: wire --replace: %v", ctx, err)
					}
					wired := fix(fmt.Sprintf(tc.wired, strings.ReplaceAll(wres.Command, "%", "%%")))
					if got := readFileT(t, sp); got != wired {
						t.Errorf("%s: wire did not write the file it must\nwant:\n%q\ngot:\n%q", ctx, wired, got)
					}
					requireValidCommandHostDocument(t, tc.host, wired)
					return wired
				}
				unwire := func(want string) {
					t.Helper()
					res, err := store.Unwire(tc.host)
					if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
						t.Fatalf("%s: unwire: err=%v restored=%v skip=%q", ctx, err, res.RestoredBackup, res.SkippedBackupReason)
					}
					got := readFileT(t, sp)
					if got != want {
						t.Errorf("%s: unwire did not write the file it must\nwant:\n%q\ngot:\n%q", ctx, want, got)
					}
					requireValidCommandHostDocument(t, tc.host, got)
				}

				// Wire, then unwire with nothing else changed: the backup is replayed byte for byte.
				wire()
				unwire(before)

				// Wire, change another setting, unwire: the entry is put back the way it was spelled,
				// into the file as it is now.
				wired := wire()
				edited := strings.Replace(wired, "x = 1", "x = 2", 1)
				if edited == wired {
					t.Fatalf("%s: the edit did not apply to:\n%s", ctx, wired)
				}
				writeFile(t, sp, edited)
				unwire(fix(tc.after))
				if st, err := store.Inspect(tc.host); err != nil || st.Wired || st.BackupExists {
					t.Fatalf("%s: inspect after the unwire = %+v err=%v, want unwired without a backup", ctx, st, err)
				}
			}
		}
	}
}

// TestCommandHostInlineTableEntryGoesInAndOut: agent-hud's entry goes into an inline table that
// has none of agent-hud's yet and comes out again, behind a sibling and behind a trailing comma,
// without touching the rest of the line. A table that already holds the user's own keys is an
// existing status-line choice, not an absent one: wire needs --replace and backs the file up, and
// unwire gives the file back byte for byte from that backup. A table with nothing at all is a
// plain wire without a backup, and unwire edits the file back to what it was. (A table that held
// nothing but agent-hud's entry when unwire comes — an inline table wire filled, or one written by
// hand for agent-hud — goes with the entry, line and comment included; see
// TestCommandHostWireInlineTable.)
func TestCommandHostInlineTableEntryGoesInAndOut(t *testing.T) {
	for _, tc := range []struct {
		name, host, before, wired string
		// existing marks a table that already holds the user's own keys: an existing choice.
		existing bool
	}{
		{"kimi: behind a sibling, a brace in the comment", "kimi",
			"status_line = { refresh_ms = 250 } # } note\n\n[other]\nx = 1\n",
			"status_line = { refresh_ms = 250, command = \"%s\" } # } note\n\n[other]\nx = 1\n", true},
		{"kimi: behind a trailing comma", "kimi",
			"status_line = { refresh_ms = 250, } # } note\n\n[other]\nx = 1\n",
			"status_line = { refresh_ms = 250, command = \"%s\", } # } note\n\n[other]\nx = 1\n", true},
		{"grok: two keys of agent-hud's own behind a sibling", "grok",
			"[ui]\nstatus_line = { refresh_ms = 250 } # } note\n\n[other]\nx = 1\n",
			"[ui]\nstatus_line = { refresh_ms = 250, type = \"command\", command = \"%s\" } # } note\n\n[other]\nx = 1\n", true},
		{"grok: behind a trailing comma", "grok",
			"[ui]\nstatus_line = { refresh_ms = 250, } # } note\n\n[other]\nx = 1\n",
			"[ui]\nstatus_line = { refresh_ms = 250, type = \"command\", command = \"%s\", } # } note\n\n[other]\nx = 1\n", true},
		{"kimi: the whole table is agent-hud's and goes with the command", "kimi",
			"# Kimi TUI config\n\n[other]\nx = 1\n",
			"# Kimi TUI config\n\n[other]\nx = 1\n\n[status_line]\ncommand = \"%s\"\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, sp := tomlFidelityEnv(t, tc.host, tc.before)
			if tc.existing {
				// An existing choice is not overwritten without --replace.
				if _, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{}); !errors.Is(err, port.ErrForeignStatusLine) {
					t.Fatalf("wire over an existing status-line table without --replace: err=%v, want ErrForeignStatusLine", err)
				}
				if got := readFileT(t, sp); got != tc.before {
					t.Fatalf("the refused wire changed the file\nwant:\n%q\ngot:\n%q", tc.before, got)
				}
			}
			wres, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{Replace: tc.existing})
			if err != nil {
				t.Fatalf("wire: %v", err)
			}
			if wres.Replaced != tc.existing || (wres.BackupPath != "") != tc.existing {
				t.Fatalf("wire result = %+v, want Replaced=%v with the backup %s", wres, tc.existing, map[bool]string{true: "written", false: "absent"}[tc.existing])
			}
			wired := fmt.Sprintf(tc.wired, strings.ReplaceAll(wres.Command, "%", "%%"))
			if got := readFileT(t, sp); got != wired {
				t.Fatalf("wire did not write the file it must\nwant:\n%q\ngot:\n%q", wired, got)
			}
			requireValidCommandHostDocument(t, tc.host, wired)
			res, err := store.Unwire(tc.host)
			if err != nil || res.RestoredBackup != tc.existing || res.SkippedBackupReason != "" {
				t.Fatalf("unwire: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
			}
			if got := readFileT(t, sp); got != tc.before {
				t.Errorf("unwire did not give the file back\nwant:\n%q\ngot:\n%q", tc.before, got)
			}
		})
	}
}

// TestGrokWireRefusesAnInlineUiTable: grok's status line lives in ui.status_line. When ui is
// written as an inline table and holds no status line, wire would append a [ui.status_line] table
// header — which TOML does not allow, an inline table being closed when its line ends. The TOML
// reader agent-hud uses accepts it, so the file was written and a stricter reader, the host's,
// would have rejected it. Wire now refuses and says what to rewrite; unwire and inspect, which
// have nothing of agent-hud's to take out or report, are not stopped by it.
func TestGrokWireRefusesAnInlineUiTable(t *testing.T) {
	const (
		inlineWhy  = "ui is written as an inline table (ui = { ... }), which TOML does not let a [ui.status_line] table extend"
		inlineHint = "write ui with a [ui] table header instead and run wire again"
	)
	for _, tc := range []struct {
		name, doc string
		why       []string
	}{
		{"a one-line inline table", "ui = { theme = \"dark\" }\n", []string{inlineWhy, inlineHint}},
		{"an empty inline table", "ui = {}\n", []string{inlineWhy, inlineHint}},
		{"an inline table over several lines", "ui = {\n  theme = \"dark\"\n}\n", []string{inlineWhy, inlineHint}},
		{"a table that is no table", "ui = \"dark\"\n", []string{
			"ui is a string, not a table, so there is no place for a [ui.status_line] entry",
			"write ui as a [ui] table, or remove it, and run wire again"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, sp := tomlFidelityEnv(t, "grok", tc.doc)
			for _, replace := range []bool{false, true} {
				_, err := store.WireWithOptions("grok", testBin, port.WireOptions{Replace: replace})
				if err == nil {
					t.Fatalf("wire (replace=%v) wrote a table below an inline table", replace)
				}
				msg := err.Error()
				if errors.Is(err, port.ErrForeignStatusLine) {
					t.Fatalf("wire (replace=%v): ErrForeignStatusLine promises a --replace that cannot work: %q", replace, msg)
				}
				if strings.Contains(msg, "internal error") {
					t.Fatalf("wire (replace=%v) must explain, not leak an internal error: %q", replace, msg)
				}
				for _, want := range append([]string{"cannot wire grok status line in " + sp}, tc.why...) {
					if !strings.Contains(msg, want) {
						t.Fatalf("wire (replace=%v) should say %q: %q", replace, want, msg)
					}
				}
			}
			// unwire has nothing to take out and is a no-op; inspect does not report the host wired.
			res, err := store.Unwire("grok")
			if err != nil || res.RestoredBackup || res.SkippedBackupReason != "" {
				t.Fatalf("unwire with nothing of agent-hud's in the file: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
			}
			if st, err := store.Inspect("grok"); err != nil || st.Wired || st.ForeignOwner || st.BackupExists {
				t.Fatalf("inspect = %+v err=%v, want not wired and no backup", st, err)
			}
			if got := readFileT(t, sp); got != tc.doc {
				t.Fatalf("the refused wire changed the file\nwant: %q\n got: %q", tc.doc, got)
			}
		})
	}

	// A [ui.status_line] table below an inline ui is the user's own layout, and it holds agent-hud's
	// command: wire edits it in place and unwire takes the entry out, as for any other table.
	{
		const doc = "ui = { theme = \"dark\" }\n\n[ui.status_line]\ntype = \"command\"\ncommand = \"" + testBin + " render --host grok\"\n"
		store, sp := tomlFidelityEnv(t, "grok", doc)
		if st, err := store.Inspect("grok"); err != nil || !st.Wired {
			t.Fatalf("inspect = %+v err=%v, want wired", st, err)
		}
		if _, err := store.WireWithOptions("grok", testBin, port.WireOptions{}); err != nil {
			t.Fatalf("wire over agent-hud's own table below an inline ui: %v", err)
		}
		if got := readFileT(t, sp); got != doc {
			t.Fatalf("wire changed a file it only had to confirm\nwant: %q\n got: %q", doc, got)
		}
		res, err := store.Unwire("grok")
		if err != nil || res.RestoredBackup {
			t.Fatalf("unwire: err=%v restored=%v", err, res.RestoredBackup)
		}
		if want := "ui = { theme = \"dark\" }\n"; readFileT(t, sp) != want {
			t.Fatalf("unwire did not take the table out\nwant: %q\n got: %q", want, readFileT(t, sp))
		}
	}

	// ui as a table header, as dotted keys, or only through a subtable of its own: a [ui.status_line]
	// table may be appended there, and unwire gives the file back byte for byte.
	for _, doc := range []string{
		"[ui]\ntheme = \"dark\"\n",
		"ui.theme = \"dark\"\n",
		"[ui.theme]\ncolor = \"red\"\n",
		"# Grok Build config\n\n[ui]\ntheme = \"dark\"\n",
	} {
		store, sp := tomlFidelityEnv(t, "grok", doc)
		if _, err := store.WireWithOptions("grok", testBin, port.WireOptions{}); err != nil {
			t.Fatalf("wire over %q: %v", doc, err)
		}
		wired := readFileT(t, sp)
		requireValidCommandHostDocument(t, "grok", wired)
		if !strings.Contains(wired, "[ui.status_line]\ntype = \"command\"\ncommand = \""+testBin+" render --host grok\"\n") {
			t.Fatalf("wire did not append its table to %q:\n%q", doc, wired)
		}
		res, err := store.Unwire("grok")
		if err != nil || res.RestoredBackup {
			t.Fatalf("unwire: err=%v restored=%v", err, res.RestoredBackup)
		}
		if got := readFileT(t, sp); got != doc {
			t.Errorf("unwire did not give the file back\nwant: %q\ngot:  %q", doc, got)
		}
	}
}

// TestCommandHostWireKeepsBlankLinesAndLineBreaks: the editor keeps the file as the user laid it
// out. The blank lines that open and close the file used to be dropped by the first wire and the
// file was ended with exactly one line ending; now a document that was only read comes back byte
// for byte, a new table takes the line ending of the line it follows, the blank lines of the file
// stay where they are, and a file without a line break at its end keeps it that way. Unwire gives
// such a file back exactly.
//
// One blank line is agent-hud's doing: it writes one in front of a table it appends when the file
// does not end with a blank line, and takes the blank line in front of the table away with the
// table. Two files it cannot give back byte for byte: one that had no line break at its end (the
// last line needs one for the table to follow) and one that ended with exactly one blank line
// (nothing tells it from the separator agent-hud writes). Both come back as a file that ends with
// one line break.
func TestCommandHostWireKeepsBlankLinesAndLineBreaks(t *testing.T) {
	for _, tc := range []struct {
		name, host, before, wired string
		after                     string // the file after unwire; before when empty
	}{
		{"kimi: blank lines opening the file", "kimi",
			"\n\n[other]\nx = 1\n",
			"\n\n[other]\nx = 1\n\n[status_line]\ncommand = \"%s\"\n",
			""},
		{"kimi: blank lines closing the file", "kimi",
			"[other]\nx = 1\n\n\n",
			"[other]\nx = 1\n\n\n[status_line]\ncommand = \"%s\"\n",
			""},
		{"kimi: no line break at the end", "kimi",
			"[other]\nx = 1",
			"[other]\nx = 1\n\n[status_line]\ncommand = \"%s\"",
			"[other]\nx = 1\n"},
		{"kimi: a comment without a line break", "kimi",
			"# Kimi TUI config",
			"# Kimi TUI config\n\n[status_line]\ncommand = \"%s\"",
			"# Kimi TUI config\n"},
		{"kimi: an empty file", "kimi",
			"",
			"[status_line]\ncommand = \"%s\"\n",
			""},
		{"kimi: a lone line break", "kimi",
			"\n",
			"\n[status_line]\ncommand = \"%s\"\n",
			""},
		{"kimi: one blank line at the end serves as the separator", "kimi",
			"[other]\nx = 1\n\n",
			"[other]\nx = 1\n\n[status_line]\ncommand = \"%s\"\n",
			"[other]\nx = 1\n"},
		{"grok: one blank line at the end serves as the separator", "grok",
			"\n[other]\nx = 1\n\n",
			"\n[other]\nx = 1\n\n[ui.status_line]\ntype = \"command\"\ncommand = \"%s\"\n",
			"\n[other]\nx = 1\n"},
		{"grok: two blank lines at the end, a blank line opening the file", "grok",
			"\n[other]\nx = 1\n\n\n",
			"\n[other]\nx = 1\n\n\n[ui.status_line]\ntype = \"command\"\ncommand = \"%s\"\n",
			""},
		{"grok: a blank line opening the file, no line break at the end", "grok",
			"\n[other]\nx = 1",
			"\n[other]\nx = 1\n\n[ui.status_line]\ntype = \"command\"\ncommand = \"%s\"",
			"\n[other]\nx = 1\n"},
		{"grok: CRLF with a BOM", "grok",
			"\xef\xbb\xbf[other]\r\nx = 1\r\n",
			"\xef\xbb\xbf[other]\r\nx = 1\r\n\r\n[ui.status_line]\r\ntype = \"command\"\r\ncommand = \"%s\"\r\n",
			""},
		{"grok: line endings of both kinds", "grok",
			"# head\r\n[other]\nx = 1\n",
			"# head\r\n[other]\nx = 1\n\n[ui.status_line]\ntype = \"command\"\ncommand = \"%s\"\n",
			""},
		{"grok: line endings of both kinds, CRLF at the end", "grok",
			"# head\n[other]\nx = 1\r\n",
			"# head\n[other]\nx = 1\r\n\r\n[ui.status_line]\r\ntype = \"command\"\r\ncommand = \"%s\"\r\n",
			""},
		{"grok: CRLF, no line break at the end", "grok",
			"[other]\r\nx = 1",
			"[other]\r\nx = 1\r\n\r\n[ui.status_line]\r\ntype = \"command\"\r\ncommand = \"%s\"",
			"[other]\r\nx = 1\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, sp := tomlFidelityEnv(t, tc.host, tc.before)
			wres, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{})
			if err != nil {
				t.Fatalf("wire: %v", err)
			}
			wired := fmt.Sprintf(tc.wired, strings.ReplaceAll(wres.Command, "%", "%%"))
			if got := readFileT(t, sp); got != wired {
				t.Fatalf("wire did not write the file it must\nwant:\n%q\ngot:\n%q", wired, got)
			}
			requireValidCommandHostDocument(t, tc.host, wired)
			res, err := store.Unwire(tc.host)
			if err != nil || res.RestoredBackup || res.SkippedBackupReason != "" {
				t.Fatalf("unwire: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
			}
			want := tc.after
			if want == "" {
				want = tc.before
			}
			if got := readFileT(t, sp); got != want {
				t.Errorf("unwire did not give the file back\nwant:\n%q\ngot:\n%q", want, got)
			}
		})
	}
}

// TestCommandHostTOMLHostKeepsTheBOMAndTheIndentedFirstLine: a settings file that starts with a
// UTF-8 BOM followed by an indented first line replays byte for byte after a wire --replace and an
// unwire, and keeps its BOM and indentation when another setting changed while wired.
func TestCommandHostTOMLHostKeepsTheBOMAndTheIndentedFirstLine(t *testing.T) {
	for _, tc := range []struct {
		name, host, before, wired, added, after string
	}{
		{"kimi: the command indented behind a header", "kimi",
			"\xef\xbb\xbf  [status_line]\n  command = \"/old/other-hud\"\n",
			"\xef\xbb\xbf  [status_line]\n  command = \"%s\"\n",
			"\n[other]\nx = 1\n",
			"\xef\xbb\xbf  [status_line]\n  command = \"/old/other-hud\"\n\n[other]\nx = 1\n"},
		{"grok: the command indented below a [ui] header, CRLF", "grok",
			"\xef\xbb\xbf  [ui.status_line]\r\n  command = \"/old/other-hud\"\r\n",
			"\xef\xbb\xbf  [ui.status_line]\r\n  command = \"%s\"\r\ntype = \"command\"\r\n",
			"\r\n[other]\r\nx = 1\r\n",
			"\xef\xbb\xbf  [ui.status_line]\r\n  command = \"/old/other-hud\"\r\n\r\n[other]\r\nx = 1\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, sp := tomlFidelityEnv(t, tc.host, tc.before)
			wire := func() string {
				t.Helper()
				writeFile(t, sp, tc.before)
				wres, err := store.WireWithOptions(tc.host, testBin, port.WireOptions{Replace: true})
				if err != nil {
					t.Fatalf("wire --replace: %v", err)
				}
				want := fmt.Sprintf(tc.wired, wres.Command)
				if got := readFileT(t, sp); got != want {
					t.Fatalf("wire did not write the file it must\nwant:\n%q\ngot:\n%q", want, got)
				}
				return want
			}
			// Untouched since the wire: the backup is replayed byte for byte.
			wire()
			res, err := store.Unwire(tc.host)
			if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
				t.Fatalf("unwire: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
			}
			if got := readFileT(t, sp); got != tc.before {
				t.Errorf("unwire did not replay the backup\nwant: %q\ngot:  %q", tc.before, got)
			}
			// Another table added while wired: the entry goes back into the file as it is now, BOM
			// and indentation included.
			wired := wire()
			writeFile(t, sp, wired+tc.added)
			res, err = store.Unwire(tc.host)
			if err != nil || !res.RestoredBackup || res.SkippedBackupReason != "" {
				t.Fatalf("unwire after an edit: err=%v restored=%v skip=%q", err, res.RestoredBackup, res.SkippedBackupReason)
			}
			if res.RestoredCommand != "/old/other-hud" {
				t.Errorf("unwire after an edit reported the restored command %q", res.RestoredCommand)
			}
			if got := readFileT(t, sp); got != tc.after {
				t.Errorf("unwire after an edit did not write the file it must\nwant: %q\ngot:  %q", tc.after, got)
			}
			requireValidCommandHostDocument(t, tc.host, readFileT(t, sp))
		})
	}
}
