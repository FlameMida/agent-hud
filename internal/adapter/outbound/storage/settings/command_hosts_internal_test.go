package settings

import (
	"bytes"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// TestRestorableBackupRejectsUnsupportedShape pins the one backup defect that is NOT a decode error:
// a status line written as an array of tables decodes fine and even carries a third-party command,
// so without the explicit shape check it would be classified as restorable and sent down the
// transplant path instead of being skipped like every other unusable backup.
//
// A backup is also restorable when it carries NO command — a user preset, an explicit null, a
// `type = "disabled"`, a table holding only the user's keys — because wire backs those up the
// same way and unwire must put them back. What stays rejected is a backup holding agent-hud's OWN
// command (restoring it would re-wire the host) and one holding no status line at all.
func TestRestorableBackupRejectsUnsupportedShape(t *testing.T) {
	s := &JSONSettingsStore{}
	cases := []struct {
		host    string
		payload string
		wantCmd string
		wantErr bool
	}{
		{"kimi", "[[status_line]]\ncommand = \"/usr/local/bin/other-hud\"\n", "", true},
		{"grok", "[[ui.status_line]]\ntype = \"command\"\ncommand = \"/usr/local/bin/other-hud\"\n", "", true},
		// The plain table shapes stay restorable.
		{"kimi", "[status_line]\ncommand = \"/usr/local/bin/other-hud\"\n", "/usr/local/bin/other-hud", false},
		{"grok", "[ui.status_line]\ntype = \"command\"\ncommand = \"/usr/local/bin/other-hud\"\n", "/usr/local/bin/other-hud", false},
		// A status line without a command is restorable, and reports no command.
		{"kimi", "[status_line]\nitems = [\"model\"]\n", "", false},
		{"grok", "[ui.status_line]\ntype = \"disabled\"\n", "", false},
		{"qwen", "{\n  \"ui\": { \"statusLine\": {\"type\": \"preset\", \"items\": [\"model\"]} }\n}\n", "", false},
		{"qwen", "{\n  \"ui\": { \"statusLine\": null }\n}\n", "", false},
		{"cursor", "{\n  \"statusLine\": { \"type\": \"preset\" }\n}\n", "", false},
		{"copilot", "{\n  \"statusLine\": null\n}\n", "", false},
		// Still rejected: agent-hud's own command (restoring it would re-wire the host)…
		{"kimi", "[status_line]\ncommand = \"/data/agent-hud/bin/agent-hud render --host kimi\"\n", "", true},
		{"qwen", "{\n  \"ui\": { \"statusLine\": { \"type\": \"command\", \"command\": \"/data/agent-hud/bin/agent-hud render --host qwen\" } }\n}\n", "", true},
		// …a status line in both of Qwen's slots with a third party in one (which slot is the host's?)…
		{"qwen", "{\n  \"statusLine\": { \"command\": \"/usr/local/bin/other-hud\" },\n  \"ui\": { \"statusLine\": { \"command\": \"/data/agent-hud/bin/agent-hud render --host qwen\" } }\n}\n", "", true},
		// …and no status line at all (wire never backs that up).
		{"kimi", "[ui]\ntheme = \"dark\"\n", "", true},
		{"qwen", "{\n  \"theme\": \"dark\"\n}\n", "", true},
	}
	for _, tc := range cases {
		h := commandHosts[tc.host]
		cmd, err := s.restorableCommandHostBackupCommand(h, []byte(tc.payload))
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: backup %q must be rejected, got cmd=%q", tc.host, tc.payload, cmd)
			}
			continue
		}
		if err != nil || cmd != tc.wantCmd {
			t.Errorf("%s: backup %q must be restorable, got cmd=%q err=%v", tc.host, tc.payload, cmd, err)
		}
	}
}

// TestTomlLayoutSetKeyKeepsIndentAndTrailingComment: a value replaced in place changes the value,
// not the line. Wire used to rewrite `command = "/old" # my note` as `command = "/new"`, dropping
// the note and the line's indentation, and the note only came back through the byte-exact backup
// replay, i.e. it was lost for good as soon as anything else in the file changed.
//
// The value need not be a one-line value. A value spread over several lines ends in the middle of
// its last line: a multi-line string closes behind its last words, an array or inline table behind
// its last element. That line is the tail of the value, not a line of its own: read as one, a real
// comment behind the closing delimiter was dropped and text of the string that looked like a
// comment was written behind the new value as if it were one.
func TestTomlLayoutSetKeyKeepsIndentAndTrailingComment(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"indent and comment", "[status_line]\n  command = \"/old\"  # keep\n", "  command = \"/new\"  # keep\n"},
		{"tab indent and tab before the comment", "[status_line]\n\tcommand = '/old'\t# keep\n", "\tcommand = \"/new\"\t# keep\n"},
		{"no comment gets none", "[status_line]\ncommand = \"/old\"\n", "command = \"/new\"\n"},
		{"a hash inside the string is not a comment", "[status_line]\ncommand = \"/a#b\"\n", "command = \"/new\"\n"},
		{"literal string with a hash and a quote", "[status_line]\ncommand = 'a#\"b' # note\n", "command = \"/new\" # note\n"},
		{"comment after a multi-line value", "[status_line]\ncommand = [\n  \"a\",\n]  # keep me\n", "command = \"/new\"  # keep me\n"},
		{"a multi-line string closing behind its last words", "[status_line]\ncommand = \"\"\"\n/old\"\"\" # keep me\n", "command = \"/new\" # keep me\n"},
		{"a multi-line string closing right behind an escaped quote", "[status_line]\ncommand = \"\"\"\nquote \" inside\"\"\"  # keep me\n", "command = \"/new\"  # keep me\n"},
		{"a literal multi-line string closing behind apostrophes of its own", "[status_line]\ncommand = '''\nit's ''''' # keep me\n", "command = \"/new\" # keep me\n"},
		{"an array closing behind its last element", "[status_line]\ncommand = [\n  \"a\",\n  \"b\"]\t# keep me\n", "command = \"/new\"\t# keep me\n"},
		{"an array whose last element is a multi-line string", "[status_line]\ncommand = [\n  1,\n  \"\"\"\n  text\"\"\"] # keep me\n", "command = \"/new\" # keep me\n"},
		{"comment glued to the closing delimiter", "[status_line]\ncommand = '''\n/old'''# keep me\n", "command = \"/new\"# keep me\n"},
		{"an inline table closing behind its last entry", "[status_line]\ncommand = { a = 1,\n  b = 2 }  # keep me\n", "command = \"/new\"  # keep me\n"},
		{"text of a multi-line string that looks like a comment", "[status_line]\ncommand = \"\"\"\n# not a comment\"\"\"\n", "command = \"/new\"\n"},
		{"text of a multi-line string that looks like an assignment", "[status_line]\ncommand = '''\nx = 1 # not a comment'''\n", "command = \"/new\"\n"},
		{"a hash glued to a word and the closing delimiter", "[status_line]\ncommand = \"\"\"\nhttps://example.invalid/#top\"\"\"\n", "command = \"/new\"\n"},
	} {
		if _, err := toml.Decode(tc.src, &map[string]any{}); err != nil {
			t.Errorf("%s: the input must be valid TOML: %v\n%q", tc.name, err, tc.src)
			continue
		}
		out := parseTomlLayout(tc.src)
		out.setKey([]string{"status_line"}, "command", `"/new"`)
		got := out.render()
		if want := "[status_line]\n" + tc.want; got != want {
			t.Errorf("%s: replaced line must keep its indentation and its comment\n got: %q\nwant: %q", tc.name, got, want)
		}
		if _, err := toml.Decode(got, &map[string]any{}); err != nil {
			t.Errorf("%s: output must be valid TOML: %v\n%q", tc.name, err, got)
		}
	}
}

// TestTomlValueExprAsWritten: a restored value is spelled the way the backup spells it, and the
// decoded value is only rendered afresh when that text is not found or would read back differently.
// Only a value written on one line keeps its spelling: one spread over several lines comes back as
// a basic string with the same content. The note behind a value is found behind the whole value, so
// a value that starts with three quotes on one line is not cut short, nor is its note kept as part
// of the value and written a second time.
func TestTomlValueExprAsWritten(t *testing.T) {
	section := []string{"status_line"}
	for _, tc := range []struct{ name, backup, want string }{
		{"literal string", "[status_line]\ncommand = '/old/other-hud' # note\n", `'/old/other-hud'`},
		{"escaped basic string", "[status_line]\ncommand = \"/old\\tother\"\n", `"/old\tother"`},
		{"dotted key", "status_line.command = '/old/other-hud'\n", `'/old/other-hud'`},
		{"inline table", "status_line = { command = '/old/other-hud' }\n", `'/old/other-hud'`},
		{"multi-line string written on one line, with a hash", "[status_line]\ncommand = \"\"\"a#b\"\"\" # note\n", `"""a#b"""`},
		{"multi-line string written on one line, with a comma and a note", "[status_line]\ncommand = '''a, b''' # note\n", `'''a, b'''`},
		{"literal multi-line string written on one line, glued to its note", "[status_line]\ncommand = '''x'''# note\n", `'''x'''`},
		{"a value spread over several lines comes back as a basic string", "[status_line]\ncommand = '''\n/old/other-hud --flag\n'''\n", `"/old/other-hud --flag\n"`},
	} {
		var doc map[string]any
		if _, err := toml.Decode(tc.backup, &doc); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		table, err := commandHostBackupTable([]byte(tc.backup), section)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got, err := tomlValueExprAsWritten([]byte(tc.backup), section, "command", table["command"])
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q err=%v, want %q", tc.name, got, err, tc.want)
		}
	}
	// Not found in the backup: the decoded value is rendered.
	got, err := tomlValueExprAsWritten([]byte("[other]\nx = 1\n"), section, "command", "/old/other-hud")
	if err != nil || got != `"/old/other-hud"` {
		t.Errorf("fallback: got %q err=%v", got, err)
	}
}

// TestTomlStatusLineShapeClassification pins how the status line of a TOML document is classified.
// The documented shapes are tables, which agent-hud edits: a `[section]` table, a dotted key, a
// one-line inline table, and a section that exists only through a subtable header (nothing is
// configured there yet, but wire finds it). An array of tables and an inline table the line editor
// cannot reach (the status line nested in a larger inline table, or one spread over several lines)
// are refused instead of edited or reported wired.
func TestTomlStatusLineShapeClassification(t *testing.T) {
	for _, tc := range []struct {
		host, raw string
		want      tomlStatusLineShape
	}{
		{"kimi", "", tomlShapeNone},
		{"kimi", "[other]\nkey = 1\n", tomlShapeNone},
		{"kimi", "[status_line]\ncommand = \"x\"\n", tomlShapeTable},
		{"kimi", "status_line = { command = \"x\" }\n", tomlShapeTable},
		{"kimi", "status_line.command = \"x\"\n", tomlShapeTable},
		// Nothing is configured yet, but the section is there to write to.
		{"kimi", "[status_line.extra]\nkey = 1\n", tomlShapeNone},
		{"kimi", "[[status_line]]\ncommand = \"x\"\n", tomlShapeArray},
		{"kimi", "status_line = {\n  command = \"x\"\n}\n", tomlShapeInline},
		{"kimi", "status_line = {\n}\n", tomlShapeInline},
		{"grok", "[ui.status_line]\ntype = \"command\"\ncommand = \"x\"\n", tomlShapeTable},
		{"grok", "ui.status_line = { command = \"x\" }\n", tomlShapeTable},
		{"grok", "[ui.status_line.theme]\nkey = 1\n", tomlShapeNone},
		{"grok", "[ui]\nstatus_line = { type = \"command\", command = \"x\" }\n", tomlShapeTable},
		{"grok", "ui = { theme = \"dark\", status_line = { command = \"x\" } }\n", tomlShapeInline},
		{"grok", "ui = {\n  status_line = {\n    command = \"x\"\n  }\n}\n", tomlShapeInline},
		{"grok", "ui = {\n  status_line.command = \"x\",\n}\n", tomlShapeInline},
		{"grok", "ui = { status_line = {} }\n", tomlShapeInline},
		{"grok", "[ui]\nstatus_line = {\n  command = \"x\"\n}\n", tomlShapeInline},
		{"grok", "[[ui.status_line]]\ncommand = \"x\"\n", tomlShapeArray},
		{"grok", "[ui]\nstatus_line = [{ command = \"x\" }]\n", tomlShapeArray},
	} {
		s := &JSONSettingsStore{}
		cmd, _, shape, _, err := s.readCommandHostCommand(commandHosts[tc.host], []byte(tc.raw))
		if err != nil || shape != tc.want {
			t.Errorf("%s %q: shape = %d (cmd %q, err %v), want %d", tc.host, tc.raw, shape, cmd, err, tc.want)
		}
		if got, want := tc.want.unmanageable(), tc.want == tomlShapeArray || tc.want == tomlShapeInline; got != want {
			t.Errorf("unmanageable() = %v for shape %d, want %v", got, tc.want, want)
		}
		if tc.host != "grok" {
			continue
		}
		// The refusal tells the two inline-table shapes apart by where the table is written.
		_, layoutShape, lErr := parseTomlLayoutCommand([]byte(tc.raw), []string{"ui", "status_line"}, "command")
		own := tomlSectionIsOwnInlineTable(tc.raw, []string{"ui", "status_line"})
		switch {
		case strings.Contains(tc.raw, "[ui]\nstatus_line = {\n"):
			if !own {
				t.Errorf("%q is the section's own inline table", tc.raw)
			}
		case layoutShape == tomlShapeInline && own:
			t.Errorf("%q: the section is nested in a larger inline table, reported as its own", tc.raw)
		}
		if lErr != nil || layoutShape != tc.want {
			t.Errorf("parseTomlLayoutCommand(%q) = %d (err %v), want %d", tc.raw, layoutShape, lErr, tc.want)
		}
	}
}

// TestAgentHUDCommandsLeftLooksAtBothQwenSlots pins the post-condition behind "unwired means no
// agent-hud command is left" for the host with two status-line slots: an entry in the slot the
// host does not read is still found, so the check holds for any document.
func TestAgentHUDCommandsLeftLooksAtBothQwenSlots(t *testing.T) {
	s := &JSONSettingsStore{}
	qwen := commandHosts["qwen"]
	const ours = "/data/agent-hud/bin/agent-hud render --host qwen"
	for _, tc := range []struct {
		name, doc string
		want      int
	}{
		{"nested ours", "{\n  \"ui\": { \"statusLine\": { \"command\": \"" + ours + "\" } }\n}\n", 1},
		{"top-level ours", "{\n  \"statusLine\": { \"command\": \"" + ours + "\" }\n}\n", 1},
		{"nested third party", "{\n  \"ui\": { \"statusLine\": { \"command\": \"/x/other-hud\" } }\n}\n", 0},
		{"top-level third party", "{\n  \"statusLine\": { \"command\": \"/x/other-hud\" }\n}\n", 0},
		{"ours in both", "{\n  \"statusLine\": { \"command\": \"" + ours + "\" },\n  \"ui\": { \"statusLine\": { \"command\": \"" + ours + "\" } }\n}\n", 2},
		{"ours top-level, third party nested", "{\n  \"statusLine\": { \"command\": \"" + ours + "\" },\n  \"ui\": { \"statusLine\": { \"command\": \"/x/other-hud\" } }\n}\n", 1},
		{"top-level null", "{\n  \"statusLine\": null\n}\n", 0},
		{"nothing", "{\n  \"theme\": \"dark\"\n}\n", 0},
		{"empty", "", 0},
	} {
		left, err := s.agentHUDCommandsLeft(qwen, []byte(tc.doc))
		if err != nil || left != tc.want {
			t.Errorf("%s: left = %d err=%v, want %d", tc.name, left, err, tc.want)
		}
	}
}

// TestReadCommandHostCommandDistinguishesAbsentFromExisting pins the predicate behind the
// non-command protection: "present and not agent-hud's" is an existing choice, scoped to the
// status line itself (a parent table without a status_line is absent), told apart from "absent"
// and from agent-hud's own entry.
func TestReadCommandHostCommandDistinguishesAbsentFromExisting(t *testing.T) {
	s := &JSONSettingsStore{}
	const ours = "/data/agent-hud/bin/agent-hud render --host kimi"
	for _, tc := range []struct {
		host, doc string
		wantCmd   string
		wantOurs  bool // agent-hud's own command present
		wantExist bool // present and not agent-hud's
	}{
		// Absent.
		{"kimi", "[ui]\ntheme = \"dark\"\n", "", false, false},
		{"kimi", "[status_line.extra]\nkey = 1\n", "", false, false},
		{"grok", "[ui.status_line.theme]\ncolor = \"red\"\n", "", false, false},
		{"grok", "ui = { theme = \"dark\" }\n", "", false, false},
		{"grok", "ui = {}\n", "", false, false},
		{"qwen", "{\n  \"theme\": \"dark\"\n}\n", "", false, false},
		{"qwen", "{\n  \"ui\": { \"showTips\": false }\n}\n", "", false, false},
		{"cursor", "{\n  \"version\": 1\n}\n", "", false, false},
		// Present without a command: an existing choice.
		{"kimi", "[status_line]\nitems = [\"model\"]\n", "", false, true},
		{"kimi", "status_line = { refresh_ms = 250 }\n", "", false, true},
		{"grok", "[ui.status_line]\ntype = \"disabled\"\n", "", false, true},
		{"qwen", "{\n  \"ui\": { \"statusLine\": { \"type\": \"preset\" } }\n}\n", "", false, true},
		{"qwen", "{\n  \"ui\": { \"statusLine\": null }\n}\n", "", false, true},
		{"qwen", "{\n  \"statusLine\": null\n}\n", "", false, true},
		{"cursor", "{\n  \"statusLine\": null\n}\n", "", false, true},
		{"copilot", "{\n  \"statusLine\": { \"type\": \"preset\" }\n}\n", "", false, true},
		// Present with a third-party command.
		{"kimi", "[status_line]\ncommand = \"/x/other-hud\"\n", "/x/other-hud", false, true},
		// agent-hud's own: present, not an existing choice.
		{"kimi", "[status_line]\ncommand = \"" + ours + "\"\n", ours, true, false},
	} {
		cmd, foreign, shape, existing, err := s.readCommandHostCommand(commandHosts[tc.host], []byte(tc.doc))
		if err != nil {
			t.Errorf("%s %q: %v", tc.host, tc.doc, err)
			continue
		}
		if shape.unmanageable() || shape.ambiguous() {
			t.Errorf("%s %q: shape %d, want a manageable one", tc.host, tc.doc, shape)
		}
		if cmd != tc.wantCmd || isAgentHUDCommand(cmd) != tc.wantOurs || foreign != (tc.wantCmd != "" && !tc.wantOurs) || existing != tc.wantExist {
			t.Errorf("%s %q: cmd=%q foreign=%v existing=%v, want cmd=%q ours=%v existing=%v", tc.host, tc.doc, cmd, foreign, existing, tc.wantCmd, tc.wantOurs, tc.wantExist)
		}
	}
}

// TestTomlValuesEqual: a decoded TOML document equals itself whatever it holds. NaN is not equal to
// itself, so without the float arm a document holding one anywhere (in a table, in an array, in an
// array of tables) compared different from its own rendering, and unwire took the transplant path
// for a file nobody had touched since the wire. Different values stay different.
func TestTomlValuesEqual(t *testing.T) {
	decode := func(src string) map[string]any {
		t.Helper()
		var doc map[string]any
		if _, err := toml.Decode(src, &doc); err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		return doc
	}
	for _, src := range []string{
		"x = 1.5\n", "x = -0.0\n", "x = inf\n", "x = -inf\n", "x = nan\n", "x = -nan\n",
		"[t]\nx = nan\n", "x = [1, nan]\n", "x = [nan]\n", "[[t]]\nx = nan\n",
		"x = 1979-05-27T07:32:00Z\n", "x = 1\n", "x = \"s\"\n",
	} {
		doc := decode(src)
		if !tomlValuesEqual(doc, doc) {
			t.Errorf("%q: a document must equal itself", src)
		}
		if same, err := sameTomlValues([]byte(src), []byte(src)); err != nil || !same {
			t.Errorf("%q: sameTomlValues(doc, doc) = %v, %v", src, same, err)
		}
	}
	for _, pair := range [][2]string{
		{"x = nan\n", "x = 1.5\n"}, {"x = 1.5\n", "x = nan\n"}, {"x = nan\n", "x = inf\n"},
		{"x = inf\n", "x = -inf\n"}, {"x = 1\n", "x = 1.5\n"}, {"x = nan\n", "x = \"nan\"\n"},
		{"x = [1, nan]\n", "x = [1, 2]\n"}, {"[t]\nx = nan\n", "[t]\nx = nan\ny = 1\n"},
	} {
		if tomlValuesEqual(decode(pair[0]), decode(pair[1])) || tomlValuesEqual(decode(pair[1]), decode(pair[0])) {
			t.Errorf("%q and %q are different values", pair[0], pair[1])
		}
	}
	// The leaf comparison itself. Both spellings of a NaN are one value here; which one the user
	// wrote is a difference of the text, and the line comparison in front of it keeps it an edit.
	if !tomlValuesEqual(math.NaN(), math.NaN()) || tomlValuesEqual(math.NaN(), 1.5) || tomlValuesEqual(1.5, math.NaN()) {
		t.Errorf("NaN equals NaN and nothing else")
	}
	if !tomlValuesEqual(decode("x = nan\n")["x"], decode("x = -nan\n")["x"]) {
		t.Errorf("nan and -nan are both NaN")
	}
	if tomlValuesEqual(float64(1), int64(1)) || tomlValuesEqual(math.NaN(), "nan") {
		t.Errorf("values of different types are different")
	}
}

// TestRestoreCommandHostBackupReplaysWhatWireRecorded: the replay decision rests first on the
// document the wire itself recorded in the backup. A file an earlier version wired and left
// untouched since must be replayed even when the renderer of THIS build spells agent-hud's lines
// differently (this one keeps a replaced line's indentation and trailing comment, an earlier one
// dropped both). Judged by re-rendering alone such a file counts as "changed", and the transplant
// then leaves what the earlier wire dropped lost for good. The record never overrides what was made
// since the wire.
func TestRestoreCommandHostBackupReplaysWhatWireRecorded(t *testing.T) {
	s := &JSONSettingsStore{}
	kimi := commandHosts["kimi"]
	const curCmd = "/data/agent-hud/bin/agent-hud render --host kimi"
	previous := []byte("[status_line]\n  command = \"/old/other-hud\" # my note\n  items = [\"model\"]\n\n[other]\nx = 1\n")
	// What an earlier wire left behind: the command line without its indentation and its note.
	earlier := []byte("[status_line]\ncommand = \"" + curCmd + "\"\n  items = [\"model\"]\n\n[other]\nx = 1\n")
	// The entry put back into those same lines, which is what a transplant gives.
	swapped := "[status_line]\ncommand = \"/old/other-hud\"\n  items = [\"model\"]\n\n[other]\nx = 1\n"

	restore := func(current, recorded []byte) string {
		t.Helper()
		got, err := s.restoreCommandHostBackup(kimi, current, previous, recorded, curCmd)
		if err != nil {
			t.Fatalf("current=%q recorded=%q: %v", current, recorded, err)
		}
		return string(got)
	}

	if got := restore(earlier, earlier); got != string(previous) {
		t.Errorf("a file an earlier wire left untouched must be replayed from the record\n got: %q\nwant: %q", got, previous)
	}
	// Whitespace made since is not an edit, with or without a record.
	spaced := []byte("[status_line]\n\n   command = \"" + curCmd + "\"\n\n  items = [\"model\"]\n[other]\nx = 1")
	if got := restore(spaced, earlier); got != string(previous) {
		t.Errorf("whitespace-only change must still replay the backup\n got: %q\nwant: %q", got, previous)
	}
	// A backup that predates the record has only the re-render to go by, which sees a difference on
	// the command line. The file is then treated as edited and only the entry is put back, into the
	// lines as they are now.
	if got := restore(earlier, nil); got != swapped {
		t.Errorf("a backup without a record is judged by re-rendering\n got: %q\nwant: %q", got, swapped)
	}
	// The record never overrides what was made since the wire.
	edited := bytes.Replace(earlier, []byte("x = 1"), []byte("x = 2"), 1)
	if got, want := restore(edited, earlier), strings.Replace(swapped, "x = 1", "x = 2", 1); got != want {
		t.Errorf("a setting added while wired must survive\n got: %q\nwant: %q", got, want)
	}
	noted := bytes.Replace(earlier, []byte("\""+curCmd+"\"\n"), []byte("\""+curCmd+"\" # mine now\n"), 1)
	if got, want := restore(noted, earlier), strings.Replace(swapped, "\"/old/other-hud\"\n", "\"/old/other-hud\" # mine now\n", 1); got != want {
		t.Errorf("a comment written on agent-hud's own line while wired must stay\n got: %q\nwant: %q", got, want)
	}
	// A comment deleted on agent-hud's own line while wired stays deleted: the file no longer equals
	// what this build's wire wrote, so only the entry is put back, into the line as it is now.
	thisBuild, err := renderCommandHostDocument(kimi, previous, curCmd)
	if err != nil {
		t.Fatal(err)
	}
	deleted := bytes.Replace(thisBuild, []byte(" # my note"), nil, 1)
	if want := strings.Replace(string(deleted), "\""+curCmd+"\"", "\"/old/other-hud\"", 1); restore(deleted, thisBuild) != want {
		t.Errorf("a comment deleted on agent-hud's own line while wired must stay deleted\n got: %q\nwant: %q", restore(deleted, thisBuild), want)
	}
	// A record that does not hold what the file holds (here: garbage) is ignored, not reported: the
	// re-render decides.
	if got := restore(thisBuild, []byte("not = [")); got != string(previous) {
		t.Errorf("a record that does not match must fall back to re-rendering\n got: %q", got)
	}
	// The record takes the TOML value-level check too: whitespace inside a multi-line string is part
	// of the value, so an edit there is not "untouched since the wire" even though every line still
	// compares once trimmed.
	multi := []byte("[status_line]\n  command = \"/old/other-hud\" # my note\n\n[prompt]\nbanner = \"\"\"\n    Title\n      body line\n  \"\"\"\n")
	earlierMulti := []byte("[status_line]\ncommand = \"" + curCmd + "\"\n\n[prompt]\nbanner = \"\"\"\n    Title\n      body line\n  \"\"\"\n")
	inString := bytes.Replace(earlierMulti, []byte("      body line\n"), []byte("        body line\n"), 1)
	got, err := s.restoreCommandHostBackup(kimi, inString, multi, earlierMulti, curCmd)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(string(inString), "\""+curCmd+"\"", "\"/old/other-hud\"", 1); string(got) != want {
		t.Errorf("an edit inside a multi-line string must survive\n got: %q\nwant: %q", got, want)
	}

	// The same for a JSONC host: the record is compared as it is, whatever this build would render.
	copilot := commandHosts["copilot"]
	const copilotCmd = "/data/agent-hud/bin/agent-hud render --host copilot"
	prevCopilot := []byte("{\n  // keep\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/old/other-hud\" },\n  \"a\": 1\n}\n")
	wiredCopilot, err := renderCommandHostDocument(copilot, prevCopilot, copilotCmd)
	if err != nil {
		t.Fatal(err)
	}
	// An earlier wire wrote the value on one line, where this build spreads it over four.
	earlierCopilot := regexp.MustCompile(`"statusLine": \{[^}]*\}`).ReplaceAll(wiredCopilot,
		[]byte(`"statusLine": { "command": "`+copilotCmd+`", "padding": 0, "type": "command" }`))
	if sameSettingsDocument(earlierCopilot, wiredCopilot) {
		t.Fatalf("test setup: the two renderings must differ beyond whitespace\n%q\n%q", earlierCopilot, wiredCopilot)
	}
	got, err = s.restoreCommandHostBackup(copilot, earlierCopilot, prevCopilot, earlierCopilot, copilotCmd)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(prevCopilot) {
		t.Errorf("copilot: a file an earlier wire left untouched must be replayed from the record\n got: %q\nwant: %q", got, prevCopilot)
	}
	editedCopilot := bytes.Replace(earlierCopilot, []byte("\"a\": 1"), []byte("\"a\": 2"), 1)
	got, err = s.restoreCommandHostBackup(copilot, editedCopilot, prevCopilot, earlierCopilot, copilotCmd)
	if err != nil {
		t.Fatal(err)
	}
	// The entry comes back as the backup spells it, into the member agent-hud's value occupies.
	if want := strings.Replace(string(prevCopilot), `"a": 1`, `"a": 2`, 1); string(got) != want {
		t.Errorf("copilot: a setting changed while wired must survive\n got: %q\nwant: %q", got, want)
	}
}

// TestInlineTableEditsKeepATrailingComma: the TOML reader accepts a trailing comma behind the last
// entry of an inline table (TOML 1.1). Setting a key used to append `, key = value` behind that
// comma, which is not TOML ("internal error" from wire, the command left in place by unwire), and
// a replaced or removed entry dropped the comma. The comma stays the last one, whatever is done to
// the entries in front of it.
//
// The rest of the line is the user's and stays: the whitespace between the entries and in front
// of the closing brace, the key as written (quoted or bare, with its spacing), the comment behind
// the table — a brace in that comment included, which used to be taken for the table's closing
// brace — and a sibling written behind a string with an odd number of quote characters, which the
// comma-splitter used to swallow. A line that cannot be read with certainty is not edited at all.
// An inline table left without an entry goes with the entry, its line included.
func TestInlineTableEditsKeepATrailingComma(t *testing.T) {
	section := []string{"status_line"}
	// refused marks a line the editors must leave alone because it cannot be read with certainty.
	const refused = "(refused)"
	check := func(line string) {
		t.Helper()
		if _, err := toml.Decode(line, &map[string]any{}); err != nil {
			t.Errorf("%q is not valid TOML: %v", line, err)
		}
	}
	for _, tc := range []struct{ name, line, want string }{
		{"a key replaced", `status_line = { command = "/old" }`, `status_line = { command = "/new" }`},
		{"a key replaced, comma kept", `status_line = { command = "/old", }`, `status_line = { command = "/new", }`},
		{"a key replaced among siblings", `status_line = { command = "/old", refresh_ms = 250 }`, `status_line = { command = "/new", refresh_ms = 250 }`},
		{"a key appended", `status_line = { refresh_ms = 250 }`, `status_line = { refresh_ms = 250, command = "/new" }`},
		{"a key appended behind a trailing comma", `status_line = { refresh_ms = 250, }`, `status_line = { refresh_ms = 250, command = "/new", }`},
		{"whitespace in front of the closing brace stays behind the appended entry", `status_line = { refresh_ms = 250   }`, `status_line = { refresh_ms = 250, command = "/new"   }`},
		{"whitespace after a trailing comma", `status_line = { refresh_ms = 250,   }`, `status_line = { refresh_ms = 250, command = "/new",   }`},
		{"an empty table", `status_line = { }`, `status_line = { command = "/new" }`},
		{"an empty table without spaces", `status_line = {}`, `status_line = { command = "/new" }`},
		{"a comment behind the table stays", `status_line = { command = "/old", } # note`, `status_line = { command = "/new", } # note`},
		{"a brace in the comment behind the table", `status_line = { command = "/old" } # } tail {`, `status_line = { command = "/new" } # } tail {`},
		{"a brace in the comment, key appended", `status_line = { refresh_ms = 250 } # }`, `status_line = { refresh_ms = 250, command = "/new" } # }`},
		{"the key keeps its quoting and its spacing", `status_line = { 'command'   = "/old" }`, `status_line = { 'command'   = "/new" }`},
		{"the spacing between the entries stays", `status_line = { command = "/old",refresh_ms = 250 }`, `status_line = { command = "/new",refresh_ms = 250 }`},
		{"a brace inside a string of the table", `status_line = { command = "/old }", refresh_ms = 250 }`, `status_line = { command = "/new", refresh_ms = 250 }`},
		{"a hash inside a string of the table", `status_line = { command = "/a#b", refresh_ms = 250 }`, `status_line = { command = "/new", refresh_ms = 250 }`},
		{"a triple-quoted value with a quote inside, a sibling behind", `status_line = { command = """/old "q""", refresh_ms = 250 }`, `status_line = { command = "/new", refresh_ms = 250 }`},
		{"a literal string with an apostrophe, a sibling behind", `status_line = { command = '''it's ok''', refresh_ms = 250 }`, `status_line = { command = "/new", refresh_ms = 250 }`},
		{"a nested inline table behind the entry", `status_line = { command = "/old", theme = { color = "red,", bold = true } }`, `status_line = { command = "/new", theme = { color = "red,", bold = true } }`},
		{"an array behind the entry", `status_line = { command = "/old", items = [1, 2] }`, `status_line = { command = "/new", items = [1, 2] }`},
		{"indentation and the comment behind the table", `  status_line = { command = "/old" }  # note`, `  status_line = { command = "/new" }  # note`},
		{"a comma behind a string with an escaped quote", `status_line = { command = "/old \" x", refresh_ms = 250 }`, `status_line = { command = "/new", refresh_ms = 250 }`},
		{"a date-time behind the entry", `status_line = { command = "/old", at = 1979-05-27T07:32:00Z }`, `status_line = { command = "/new", at = 1979-05-27T07:32:00Z }`},
		{"a quoted key in front", `status_line = { "a.b" = 1, command = "/old" }`, `status_line = { "a.b" = 1, command = "/new" }`},
		{"no inline table", `status_line = "/old"`, refused},
		{"a string that does not close", `status_line = { command = "/old, refresh_ms = 250 }`, refused},
	} {
		got, ok := upsertInlineTableKey(tc.line, "command", `"/new"`)
		if tc.want == refused {
			if ok {
				t.Errorf("upsert, %s: %q cannot be read with certainty and must not be edited, got %q", tc.name, tc.line, got)
			}
			continue
		}
		if !ok || got != tc.want {
			t.Errorf("upsert, %s: got %q ok=%v, want %q", tc.name, got, ok, tc.want)
		}
		check(got)
	}
	for _, tc := range []struct {
		name, line, want string
		changed, empty   bool
	}{
		{"the only entry removed takes the table with it", `status_line = { command = "/old" }`, ``, true, true},
		{"the only entry removed, a trailing comma", `status_line = { command = "/old", }`, ``, true, true},
		{"the only entry removed, its comment goes with the line", `status_line = { command = "/old"   } # note }`, ``, true, true},
		{"the last own key removed, siblings stay", `status_line = { refresh_ms = 250, command = "/old", }`, `status_line = { refresh_ms = 250, }`, true, false},
		{"the own key removed among siblings", `status_line = { command = "/old", refresh_ms = 250 }`, `status_line = { refresh_ms = 250 }`, true, false},
		{"nothing to remove", `status_line = { refresh_ms = 250, }`, `status_line = { refresh_ms = 250, }`, false, false},
		{"the first of three, written compactly", `status_line = {command = "/old",refresh_ms = 250,theme = "dark"}`, `status_line = {refresh_ms = 250,theme = "dark"}`, true, false},
		{"one in the middle of three", `status_line = { theme = "dark", command = "/old", refresh_ms = 250 }`, `status_line = { theme = "dark", refresh_ms = 250 }`, true, false},
		{"the last of three", `status_line = { theme = "dark", refresh_ms = 250, command = "/old" }`, `status_line = { theme = "dark", refresh_ms = 250 }`, true, false},
		{"the last of three, trailing comma", `status_line = { theme = "dark", command = "/old", }`, `status_line = { theme = "dark", }`, true, false},
		{"the first and the last of three", `status_line = { command = "/old", theme = "dark", command = "/old" }`, `status_line = { theme = "dark" }`, true, false},
		{"the spacing between the kept entries stays", `status_line = { theme = "dark",   command = "/old"   , refresh_ms = 250 }`, `status_line = { theme = "dark",   refresh_ms = 250 }`, true, false},
		{"a brace in the comment behind the table", `status_line = { command = "/old", refresh_ms = 250 } # } note`, `status_line = { refresh_ms = 250 } # } note`, true, false},
		{"a literal string with an apostrophe", `status_line = { command = '''it's ok''', refresh_ms = 250 }`, `status_line = { refresh_ms = 250 }`, true, false},
		{"a quoted key", `status_line = { 'command' = '/old', refresh_ms = 250 }`, `status_line = { refresh_ms = 250 }`, true, false},
		{"the key is a sibling's, nested one table down", `status_line = { theme = { command = "/old" } }`, `status_line = { theme = { command = "/old" } }`, false, false},
		{"a string that does not close", `status_line = { command = "/old, refresh_ms = 250 }`, `status_line = { command = "/old, refresh_ms = 250 }`, false, false},
	} {
		doc := parseTomlLayout(tc.line + "\n")
		changed, empty := doc.deleteInlineTableKeys(section, []string{"command"})
		got := strings.TrimSuffix(doc.render(), "\n")
		if changed != tc.changed || empty != tc.empty || got != tc.want {
			t.Errorf("delete, %s: got %q changed=%v empty=%v, want %q changed=%v empty=%v", tc.name, got, changed, empty, tc.want, tc.changed, tc.empty)
		}
		if tc.changed {
			check(got)
		}
	}
	// grok owns two keys of its table; a sibling between or around them survives both removals,
	// and so does the trailing comma.
	for _, tc := range []struct{ name, line, want string }{
		{"a sibling between the own keys", `status_line = { type = "command", theme = "dark", command = "/old" }`, `status_line = { theme = "dark" }`},
		{"a sibling behind the own keys", `status_line = { type = "command", command = "/old", theme = "dark" }`, `status_line = { theme = "dark" }`},
		{"a sibling in front of the own keys, trailing comma", `status_line = { theme = "dark", type = "command", command = "/old", }`, `status_line = { theme = "dark", }`},
	} {
		doc := parseTomlLayout(tc.line + "\n")
		changed, empty := doc.deleteInlineTableKeys(section, []string{"command", "type"})
		got := strings.TrimSuffix(doc.render(), "\n")
		if !changed || empty || got != tc.want {
			t.Errorf("delete own keys, %s: got %q changed=%v empty=%v, want %q", tc.name, got, changed, empty, tc.want)
		}
		check(got)
	}
}

// TestRestoreSweepCarriesThePreviousCommand: on every command host, whatever was made of the file
// while agent-hud was wired — a comment on agent-hud's own line, a setting added, a note elsewhere,
// another value changed, the entry's own comment rewritten — the transplant puts the previous
// third-party command back and leaves none of agent-hud's. The comparison
// restoreCommandHostBackup makes after the transplant guards against a defective editor, which a
// correct one never trips. This states the outcome for every such file, so that a refusal there is
// always a defect to report and never a layout a user wrote.
func TestRestoreSweepCarriesThePreviousCommand(t *testing.T) {
	s := &JSONSettingsStore{}
	const previous = "/old/other-hud"
	backups := map[string]string{
		"kimi":    "[status_line]\ncommand = \"/old/other-hud\"\nitems = [\"model\"]\n",
		"qwen":    "{\n  \"ui\": {\n    \"statusLine\": {\n      \"type\": \"command\",\n      \"command\": \"/old/other-hud\"\n    }\n  }\n}\n",
		"cursor":  "{\n  \"statusLine\": {\n    \"type\": \"command\",\n    \"command\": \"/old/other-hud\",\n    \"padding\": 2\n  }\n}\n",
		"grok":    "[ui.status_line]\ntype = \"command\"\ncommand = \"/old/other-hud\"\n\n[ui]\ntheme = \"dark\"\n",
		"copilot": "{\n  // keep\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/old/other-hud\" },\n  \"a\": 1\n}\n",
	}
	// strict is a host whose settings are plain JSON: no comment can be added to its file.
	strict := map[string]bool{"qwen": true, "cursor": true}
	edits := []struct {
		name  string
		apply func(host, wired string) (string, bool)
	}{
		{"nothing changed", func(_, wired string) (string, bool) { return wired, true }},
		{"a comment on agent-hud's own line", func(host, wired string) (string, bool) {
			cur := "\"/data/agent-hud/bin/agent-hud render --host " + host + "\""
			if strict[host] || !strings.Contains(wired, cur) {
				return "", false
			}
			if host == "copilot" {
				return strings.Replace(wired, cur, cur+" /* mine now */", 1), true
			}
			return strings.Replace(wired, cur, cur+" # mine now", 1), true
		}},
		{"a setting added", func(host, wired string) (string, bool) {
			if strict[host] || host == "copilot" {
				if !strings.HasSuffix(wired, "}\n") {
					return "", false
				}
				return strings.TrimSuffix(wired, "}\n") + ",\n  \"extra\": 1\n}\n", true
			}
			return wired + "\n[extra]\nk = 1\n", true
		}},
		{"a note elsewhere", func(host, wired string) (string, bool) {
			i := strings.Index(wired, "\n")
			if i < 0 {
				return "", false
			}
			note := "# a note\n"
			switch {
			case host == "copilot":
				note = "// a note\n"
			case strict[host]:
				note = "\n"
			}
			return wired[:i+1] + note + wired[i+1:], true
		}},
		{"another value changed", func(host, wired string) (string, bool) {
			switch host {
			case "kimi":
				return strings.Replace(wired, "model", "context", 1), true
			case "copilot":
				return strings.Replace(wired, "\"a\": 1", "\"a\": 2", 1), true
			case "grok":
				return strings.Replace(wired, "dark", "light", 1), true
			case "cursor":
				return strings.Replace(wired, "\"padding\": 2", "\"padding\": 3", 1), true
			}
			return strings.Replace(wired, "\"command\"", "  \"command\"", 1), true
		}},
		{"the entry's comment rewritten", func(host, wired string) (string, bool) {
			switch host {
			case "copilot":
				return strings.Replace(wired, "// keep", "// kept, rewritten", 1), true
			case "kimi", "grok":
				return strings.Replace(wired, "status_line]", "status_line] # on the header", 1), true
			}
			return "", false
		}},
	}
	restores := 0
	for id, backup := range backups {
		h := commandHosts[id]
		curCmd := "/data/agent-hud/bin/agent-hud render --host " + id
		wired, err := renderCommandHostDocument(h, []byte(backup), curCmd)
		if err != nil {
			t.Errorf("%s: render the backup with agent-hud's command: %v", id, err)
			continue
		}
		for _, e := range edits {
			current, ok := e.apply(id, string(wired))
			if !ok {
				continue
			}
			restores++
			got, err := s.restoreCommandHostBackup(h, []byte(current), []byte(backup), nil, curCmd)
			if err != nil {
				t.Errorf("%s / %s: %v\n wired:   %q\n current: %q", id, e.name, err, string(wired), current)
				continue
			}
			if cmd, foreign, shape, _, err := s.readCommandHostCommand(h, got); err != nil || cmd != previous || !foreign || shape.unmanageable() {
				t.Errorf("%s / %s: the restored file does not carry the previous status line: cmd=%q foreign=%v err=%v\n got: %q", id, e.name, cmd, foreign, err, string(got))
			}
			if left, err := s.agentHUDCommandsLeft(h, got); err != nil || left != 0 {
				t.Errorf("%s / %s: %d of agent-hud's entries left, err=%v\n got: %q", id, e.name, left, err, string(got))
			}
		}
	}
	if restores < 20 {
		t.Fatalf("the sweep shrank to %d restores; an edit does not apply any more", restores)
	}
}
