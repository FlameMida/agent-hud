package settings

import (
	"strings"
	"testing"
)

// TestTomlLayoutGivesBackWhatItRead: a document the editor only reads comes back byte for byte —
// the blank lines at both ends, a last line without a line break, a line break of either kind
// behind any line, and the BOM. render used to drop the blank lines and to end the file with
// exactly one line ending of one kind.
func TestTomlLayoutGivesBackWhatItRead(t *testing.T) {
	for _, src := range []string{
		"",
		"\n",
		"\r\n",
		"\n\n\n",
		"a = 1",
		"a = 1\n",
		"a = 1\r\n",
		"# c",
		"# c\r\n",
		"\n\n[other]\nx = 1\n\n\n",
		"\xef\xbb\xbf  [other]\n  x = 1\n",
		"\xef\xbb\xbf[other]\r\nx = 1\r\n",
		"# head\r\n[other]\nx = 1\n",
		"a = 1\n\r\n",
		"a = \"\"\"\nmulti\nline\"\"\"\n\n[t]\nk = 'v'\r\n",
	} {
		if got := parseTomlLayout(src).render(); got != src {
			t.Errorf("render changed a document it only read\n got: %q\nwant: %q", got, src)
		}
	}
}

// TestTomlLayoutEditsKeepTheLineBreaks: an edit changes the lines it is about. The other lines
// keep the line break they had, whatever the document's; a value spread over several lines
// collapses onto a line that ends as the last of them did; and a last line without a line break
// hands that place to whatever is appended behind it.
func TestTomlLayoutEditsKeepTheLineBreaks(t *testing.T) {
	for _, tc := range []struct {
		name, src, want string
		edit            func(d *tomlLayout)
	}{
		{"a multi-line value at the end of a file without a line break", "[t]\nk = \"\"\"\nx\"\"\"", "[t]\nk = 1",
			func(d *tomlLayout) { d.setKey([]string{"t"}, "k", "1") }},
		{"a table appended behind a last line without a line break", "a = 1", "a = 1\n\n[t]\nk = 1",
			func(d *tomlLayout) { d.setKey([]string{"t"}, "k", "1") }},
		{"CRLF with a BOM", "\xef\xbb\xbfa = 1\r\n", "\xef\xbb\xbfa = 1\r\n\r\n[t]\r\nk = 1\r\n",
			func(d *tomlLayout) { d.setKey([]string{"t"}, "k", "1") }},
		{"the new lines take the line ending of the line they follow", "# head\r\na = 1\n", "# head\r\na = 1\n\n[t]\nk = 1\n",
			func(d *tomlLayout) { d.setKey([]string{"t"}, "k", "1") }},
		{"a key inserted behind a section body", "[t]\r\nk = 1\r\n", "[t]\r\nk = 1\r\nk2 = 1\r\n",
			func(d *tomlLayout) { d.setKey([]string{"t"}, "k2", "1") }},
		{"an empty document gets a table and a line break", "", "[t]\nk = 1\n",
			func(d *tomlLayout) { d.setKey([]string{"t"}, "k", "1") }},
		{"a lone line break stays in front of the table", "\n", "\n[t]\nk = 1\n",
			func(d *tomlLayout) { d.setKey([]string{"t"}, "k", "1") }},
		{"the one blank line in front of a table goes with it", "a = 1\n\n[t]\nk = 1\n", "a = 1\n",
			func(d *tomlLayout) { d.deleteSubtable([]string{"t"}) }},
		{"blank lines of the user's own in front of a table stay", "a = 1\n\n\n[t]\nk = 1\n", "a = 1\n\n\n",
			func(d *tomlLayout) { d.deleteSubtable([]string{"t"}) }},
		{"a table at the start of the file", "[t]\nk = 1\n\n[u]\nx = 2\n", "\n[u]\nx = 2\n",
			func(d *tomlLayout) { d.deleteSubtable([]string{"t"}) }},
		{"a value replaced keeps the key as written", "[t]\n  'k'   = \"old\"  # note\n", "[t]\n  'k'   = 1  # note\n",
			func(d *tomlLayout) { d.setKey([]string{"t"}, "k", "1") }},
		{"a dotted key in front of a table without a line break", "a.b = 1", "a.b = 1\na.c = 2",
			func(d *tomlLayout) { d.setKey([]string{"a"}, "c", "2") }},
	} {
		d := parseTomlLayout(tc.src)
		tc.edit(d)
		if got := d.render(); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestInlineTableBounds: the braces of an inline table are found with the value lexer. A brace
// inside a string of the table is the string's, and the last '}' of the line may belong to the
// comment behind the table.
func TestInlineTableBounds(t *testing.T) {
	for _, tc := range []struct {
		line   string
		behind string // what follows the closing brace
		body   string // what lies between the braces
		ok     bool
	}{
		{`status_line = { a = 1 }`, ``, ` a = 1 `, true},
		{`status_line = { a = 1 } # } note`, ` # } note`, ` a = 1 `, true},
		{`status_line = { a = "}#", b = '}' }# tail }`, `# tail }`, ` a = "}#", b = '}' `, true},
		{`  x =	{  }  `, `  `, `  `, true},
		{`x = { a = { b = 1 } }`, ``, ` a = { b = 1 } `, true},
		{`x = "not a table"`, ``, ``, false},
		{`x = [1, 2]`, ``, ``, false},
		{`x = { a = "unterminated }`, ``, ``, false},
		{`x = {`, ``, ``, false},
		{`# x = { a = 1 }`, ``, ``, false},
	} {
		open, close, ok := inlineTableBounds(tc.line)
		if ok != tc.ok {
			t.Errorf("%q: ok = %v, want %v", tc.line, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if tc.line[open] != '{' || tc.line[close] != '}' || tc.line[open+1:close] != tc.body || tc.line[close+1:] != tc.behind {
			t.Errorf("%q: braces at %d..%d give body %q and behind %q, want body %q and behind %q",
				tc.line, open, close, tc.line[open+1:close], tc.line[close+1:], tc.body, tc.behind)
		}
	}
}

// TestInlineTableEntriesFollowTheLexer: the entries of an inline table are cut at the commas
// outside strings and nested tables and arrays. Counting quote characters instead took the comma
// behind a string with an odd number of them for part of the string. A body that cannot be read
// with certainty is reported, and nothing is cut out of it.
func TestInlineTableEntriesFollowTheLexer(t *testing.T) {
	for _, tc := range []struct {
		body string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{" a = 1 ", []string{"a = 1"}},
		{" a = 1,, b = 2 ", []string{"a = 1", "b = 2"}},
		{" a = 1,  b = [1, 2], 'c' = { d = \"e,\" } ", []string{"a = 1", "b = [1, 2]", `'c' = { d = "e," }`}},
		{" command = '''it's ok''', refresh_ms = 250 ", []string{"command = '''it's ok'''", "refresh_ms = 250"}},
		{` command = """/old "q""", refresh_ms = 250 `, []string{`command = """/old "q"""`, "refresh_ms = 250"}},
		{` command = "a\"b",, x = 'y,z' `, []string{`command = "a\"b"`, `x = 'y,z'`}},
		{" a = 1979-05-27T07:32:00Z, b = nan, c = inf ", []string{"a = 1979-05-27T07:32:00Z", "b = nan", "c = inf"}},
		{" a = 1, ", []string{"a = 1"}},
		{" a = 1 # note }", []string{"a = 1"}},
	} {
		got, ok := inlineTableEntries(tc.body)
		texts := make([]string, len(got))
		for i, e := range got {
			texts[i] = tc.body[e.start:e.end]
		}
		if !ok || strings.Join(texts, "\x00") != strings.Join(tc.want, "\x00") {
			t.Errorf("entries(%q) = %q ok=%v, want %q", tc.body, texts, ok, tc.want)
		}
	}
	for _, body := range []string{` a = "unterminated`, " a = [1, 2", " a = { b = 1 ", " a = 'x", " a = '''x", ` a = """x`} {
		if got, ok := inlineTableEntries(body); ok || got != nil {
			t.Errorf("entries(%q) = %d entries ok=%v, want a body that cannot be read", body, len(got), ok)
		}
	}
}

// TestTomlExtendsInlineTable: a table header or a dotted key that reaches into a table written as
// an inline table is not TOML; the reader agent-hud uses accepts it, so the editors look for it.
func TestTomlExtendsInlineTable(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want bool
	}{
		{"ui = { theme = \"dark\" }\n\n[ui.status_line]\ncommand = \"x\"\n", true},
		{"ui = {\n  theme = \"dark\"\n}\n\n[ui.status_line]\ncommand = \"x\"\n", true},
		{"ui = { theme = \"dark\" }\nui.status_line.command = \"x\"\n", true},
		{"[a]\nb = { c = 1 }\n\n[a.b.d]\ne = 2\n", true},
		{"[a]\nb = { c = 1 }\n\n[x]\ny = 2\n", false},
		{"[ui]\ntheme = \"dark\"\n\n[ui.status_line]\ncommand = \"x\"\n", false},
		{"ui.theme = \"dark\"\n\n[ui.status_line]\ncommand = \"x\"\n", false},
		{"[ui.theme]\ncolor = \"red\"\n\n[ui.status_line]\ncommand = \"x\"\n", false},
		{"ui = { status_line = { command = \"x\" } }\n", false},
		{"a = [ { b = 1 } ]\n\n[a.c]\nd = 1\n", false},
		{"a = { b = 1 }\n\n[c]\nd = 1\n", false},
		{"", false},
	} {
		if got := tomlExtendsInlineTable(tc.src); got != tc.want {
			t.Errorf("tomlExtendsInlineTable(%q) = %v, want %v", tc.src, got, tc.want)
		}
	}
}

// TestTomlSectionWireRefusalNamesTheParent: the refusal that keeps wire from appending a table
// below a parent that cannot take it names that parent, and nothing is refused where the status
// line is written already or the parent is an ordinary table.
func TestTomlSectionWireRefusalNamesTheParent(t *testing.T) {
	grok := commandHosts["grok"]
	for _, tc := range []struct{ name, doc, want string }{
		{"an inline parent", "ui = { theme = \"dark\" }\n", "ui is written as an inline table"},
		{"an empty inline parent", "ui = {}\n", "ui is written as an inline table"},
		{"an inline parent over several lines", "ui = {\n  theme = \"dark\"\n}\n", "ui is written as an inline table"},
		{"a parent that is a number", "ui = 1\n", "ui is a number, not a table"},
		{"a parent that is a date-time", "ui = 1979-05-27T07:32:00Z\n", "ui is a date-time, not a table"},
		{"a parent that is a boolean", "ui = true\n", "ui is a boolean, not a table"},
		{"a parent that is a string", "ui = \"dark\"\n", "ui is a string, not a table"},
		{"a parent that is an inline array", "ui = [1, 2]\n", "ui is an array, not a table"},
		{"a parent that is an array of tables", "ui = [{ theme = \"dark\" }]\n", "ui is an array, not a table"},
		{"no parent at all", "[other]\nx = 1\n", ""},
		{"a parent written as a table header", "[ui]\ntheme = \"dark\"\n", ""},
		{"a parent written with dotted keys", "ui.theme = \"dark\"\n", ""},
		{"a parent that exists through a subtable only", "[ui.theme]\ncolor = \"red\"\n", ""},
		{"the status line written below an inline parent", "ui = { theme = \"dark\" }\n\n[ui.status_line]\ncommand = \"x\"\n", ""},
		{"the status line written as a dotted key", "ui.status_line.command = \"x\"\n", ""},
	} {
		err := tomlSectionWireRefusal(grok, "/cfg/config.toml", []byte(tc.doc))
		switch {
		case tc.want == "":
			if err != nil {
				t.Errorf("%s: got a refusal %q, want none", tc.name, err)
			}
		case err == nil:
			t.Errorf("%s: no refusal, want one naming %q", tc.name, tc.want)
		case !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "cannot wire grok status line in /cfg/config.toml"):
			t.Errorf("%s: refusal %q does not name the parent", tc.name, err)
		}
	}
	// A document that does not decode is the caller's to report.
	if err := tomlSectionWireRefusal(grok, "/cfg", []byte("ui = {\n")); err != nil {
		t.Errorf("a document that does not decode must not be refused here: %v", err)
	}
	// Kimi's section is at the top level: it has no parent and is never refused.
	if err := tomlSectionWireRefusal(commandHosts["kimi"], "/cfg", []byte("ui = { theme = \"dark\" }\n")); err != nil {
		t.Errorf("kimi has no parent table to be refused: %v", err)
	}
}
