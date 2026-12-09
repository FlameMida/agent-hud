package jsonc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tailscale/hujson"
)

// Below: a lone "\r" as the line break in front of a comment. A line break is what ends a value's
// own line, and a JSON reader takes "\r" alone for one (very old Mac editors wrote it, and a file
// patched by hand can hold one). The editors used to look for "\n" and "\r\n" only, so a comment
// that stood behind a lone "\r" counted as written on the value's own line: removing that setting
// took the comment along, whatever it described — a footer note in front of the closing brace, a
// comment behind the document's trailing comma, the next setting's own introduction. main keeps
// those block comments. Every test here fails on that tree and passes on this one.
//
// One place a lone "\r" is not a line break: inside a line comment. hujson reads "//" to the next
// "\n", so a comment that runs over a "\r" says something else, and a document that leans on it is
// not parsed by hujson at all — on main either. The editors follow the same rule: a line comment
// they write ends with "\n", never with a lone "\r", which would swallow what follows.

// loneCRLayouts are documents written with "\n" in which exactly one line break, marked "|", is
// replaced by the line break under test. locale is the setting that is removed; every comment in
// the document describes something else and has to stay. want is what the removal writes: the
// comment stays on the line it was written on, behind the line break it was written behind, and
// the removed setting's own line goes with it, exactly as behind "\n".
var loneCRLayouts = []struct{ name, in, want string }{
	{
		name: "footer note in front of the closing brace",
		in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\"|  /* footer: keep me */\n}\n",
		want: "{\n  \"preset\": \"full\"|  /* footer: keep me */\n}\n",
	},
	{
		name: "line comment in front of the closing brace",
		in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\"|  // footer\n}\n",
		want: "{\n  \"preset\": \"full\"|  // footer\n}\n",
	},
	{
		name: "comment behind the trailing comma",
		in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",|  /* behind comma */\n}\n",
		want: "{\n  \"preset\": \"full\",|  /* behind comma */\n}\n",
	},
	{
		name: "blank line and footer behind the trailing comma",
		in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",|\n  /* footer */\n}\n",
		want: "{\n  \"preset\": \"full\",|\n  /* footer */\n}\n",
	},
	{
		name: "introduction of the next setting",
		in:   "{\n  \"locale\": \"en\",|  /* lead of preset */\n  \"preset\": \"full\"\n}\n",
		want: "{|  /* lead of preset */\n  \"preset\": \"full\"\n}\n",
	},
	{
		name: "introduction of the next setting, removed setting on the brace line",
		in:   "{ \"locale\": \"en\",|  /* lead of preset */\n  \"preset\": \"full\"\n}\n",
		want: "{|  /* lead of preset */\n  \"preset\": \"full\"\n}\n",
	},
	{
		name: "introduction of the next setting, a line comment",
		in:   "{\n  \"locale\": \"en\",|  // lead of preset\n  \"preset\": \"full\"\n}\n",
		want: "{|  // lead of preset\n  \"preset\": \"full\"\n}\n",
	},
	{
		name: "footer behind a setting that is not the last one removed",
		in:   "{\n  \"locale\": \"en\",\n  \"locale\": \"de\"|  /* footer */\n}\n",
		want: "{|  /* footer */\n}\n",
	},
}

// TestRemovalKeepsACommentBehindALoneCR removes a setting in front of a comment that stands behind
// a lone "\r", with each line ending the document may otherwise be written with, and checks that
// the comment stays where it was, on the line break the document had.
func TestRemovalKeepsACommentBehindALoneCR(t *testing.T) {
	for _, l := range loneCRLayouts {
		for _, docEOL := range []string{"\n", "\r\n"} {
			in := withEOL(l.in, docEOL)
			want := withEOL(l.want, docEOL)
			in = strings.Replace(in, "|", "\r", 1)
			want = strings.Replace(want, "|", "\r", 1)
			if got := string(mustRemovePointer(t, in, "/locale")); got != want {
				t.Errorf("%s / document %s:\n in:  %q\ngot:  %q\nwant: %q", l.name, label(docEOL), in, got, want)
			}
		}
	}
}

// TestRemovalKeepsACommentBehindALoneCRWithAMemberBehind is the rule for a setting that is not the
// last one: a comment that stands behind a lone "\r" introduces the next setting and stays in front
// of it, as it does behind "\n" and "\r\n".
func TestRemovalKeepsACommentBehindALoneCRWithAMemberBehind(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{
			name: "block comment",
			in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",|  /* footer: keep me */\n  \"theme\": \"dark\"\n}\n",
			want: "{\n  \"preset\": \"full\",|  /* footer: keep me */\n  \"theme\": \"dark\"\n}\n",
		},
		{
			name: "line comment",
			in:   "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",|  // footer\n  \"theme\": \"dark\"\n}\n",
			want: "{\n  \"preset\": \"full\",|  // footer\n  \"theme\": \"dark\"\n}\n",
		},
	} {
		for _, docEOL := range []string{"\n", "\r\n"} {
			in := strings.Replace(withEOL(tc.in, docEOL), "|", "\r", 1)
			want := strings.Replace(withEOL(tc.want, docEOL), "|", "\r", 1)
			if got := string(mustRemovePointer(t, in, "/locale")); got != want {
				t.Errorf("%s with a member behind / document %s:\n in:  %q\ngot:  %q\nwant: %q", tc.name, label(docEOL), in, got, want)
			}
		}
	}
}

// TestStoreUnsetKeepsACommentBehindALoneCR is the same rule through the config Store, which is
// what `config unset` runs: the comment stays and the undo backup is still the previous file.
func TestStoreUnsetKeepsACommentBehindALoneCR(t *testing.T) {
	for _, l := range loneCRLayouts[:4] {
		t.Run(l.name, func(t *testing.T) {
			in := strings.Replace(l.in, "|", "\r", 1)
			store, cfgPath := newCommentStore(t, in)
			if err := store.Unset(false, "", []string{"locale"}); err != nil {
				t.Fatalf("Unset: %v", err)
			}
			assertConfigEq(t, "after unset", cfgPath, strings.Replace(l.want, "|", "\r", 1))
			backup, err := os.ReadFile(filepath.Join(filepath.Dir(cfgPath), "config.undo.jsonc"))
			if err != nil {
				t.Fatalf("undo backup: %v", err)
			}
			if string(backup) != in {
				t.Fatalf("undo backup = %q, want the previous file %q", backup, in)
			}
		})
	}
}

// TestRemovalInACROnlyDocumentKeepsTheComments removes a setting from documents whose line breaks
// are all lone "\r": nothing of what is written around the other settings may go.
func TestRemovalInACROnlyDocumentKeepsTheComments(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{
			name: "footer behind the removed setting",
			in:   "{\r  \"preset\": \"full\",\r  \"locale\": \"en\"\r  /* footer */\r}\r",
			want: "{\r  \"preset\": \"full\"\r  /* footer */\r}\r",
		},
		{
			name: "introduction of the next setting",
			in:   "{\r  \"locale\": \"en\",\r  /* lead */\r  \"preset\": \"full\"\r}\r",
			want: "{\r  /* lead */\r  \"preset\": \"full\"\r}\r",
		},
		{
			name: "comment behind the removed setting's trailing comma",
			in:   "{\r  \"preset\": \"full\",\r  \"locale\": \"en\",\r  /* footer */\r}\r",
			want: "{\r  \"preset\": \"full\",\r  /* footer */\r}\r",
		},
		{
			name: "introduction of the removed setting",
			in:   "{\r  /* about locale */\r  \"locale\": \"en\",\r  \"preset\": \"full\"\r}\r",
			want: "{\r  \"preset\": \"full\"\r}\r",
		},
	} {
		if got := string(mustRemovePointer(t, tc.in, "/locale")); got != tc.want {
			t.Errorf("%s:\n got: %q\nwant: %q", tc.name, got, tc.want)
		}
	}
}

// TestWireAndUnwireKeepALoneCRTheEditorsMoved wires the status line into a document whose last
// line ends with a lone "\r" and takes it out again: the document comes back byte for byte, and
// neither step writes a document hujson cannot read.
func TestWireAndUnwireKeepALoneCRTheEditorsMoved(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"block comment behind the last setting", "{\n  \"a\": 1 /* keep */\r}\n"},
		{"line comment on the brace line", "{ // file note\n  \"a\": 1\r }\n"},
		{"block comment on the brace line", "{ /* file note */\n  \"a\": 1\r }\n"},
		{"line comment behind the last setting, CRLF line", "{\n  \"a\": 1 // keep\r\n}\n"},
	} {
		wired, err := SetTopLevelObject([]byte(tc.in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("%s: wire: %v", tc.name, err)
		}
		if _, err := hujson.Parse(wired); err != nil {
			t.Fatalf("%s: wired document is unreadable: %q: %v", tc.name, wired, err)
		}
		back, err := DeleteTopLevelKey(wired, "statusLine")
		if err != nil {
			t.Fatalf("%s: unwire: %v", tc.name, err)
		}
		if string(back) != tc.in {
			t.Errorf("%s:\n in:  %q\nout:  %q", tc.name, tc.in, back)
		}
	}
}

// TestRemovalBehindABraceLineCommentWritesAReadableDocument removes the only setting of a document
// that keeps a comment on the line of the opening brace and closes with a lone "\r". The brace
// keeps the line it was on. Behind a line comment it starts on a "\n": hujson reads the comment to
// the next "\n", so a lone "\r" there would leave the brace inside the comment.
func TestRemovalBehindABraceLineCommentWritesAReadableDocument(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"line comment", "{ // file note\n  \"a\": 1\r }\n", "{ // file note\n }\n"},
		{"block comment", "{ /* file note */\n  \"a\": 1\r }\n", "{ /* file note */\r }\n"},
	} {
		got := string(mustRemovePointer(t, tc.in, "/a"))
		if got != tc.want {
			t.Errorf("%s:\n got: %q\nwant: %q", tc.name, got, tc.want)
		}
		if _, err := hujson.Parse([]byte(got)); err != nil {
			t.Errorf("%s: unreadable output: %v", tc.name, err)
		}
	}
}

// TestWireIntoACROnlyDocumentUsesItsLineBreak wires the status line into a document whose line
// breaks are all lone "\r". The lines the editor adds end the way the document does: a "\n" would
// mix a second line ending into a file written with one, and the round trip would not hand it back
// as it was.
func TestWireIntoACROnlyDocumentUsesItsLineBreak(t *testing.T) {
	for _, in := range []string{
		"{\r  \"a\": 1\r}\r",
		"{\r  \"a\": 1,\r  \"b\": 2\r}\r",
	} {
		wired, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("wire %q: %v", in, err)
		}
		if strings.Contains(string(wired), "\n") {
			t.Errorf("wire %q mixed a \"\\n\" into a document written with lone \"\\r\": %q", in, wired)
		}
		back, err := DeleteTopLevelKey(wired, "statusLine")
		if err != nil {
			t.Fatalf("unwire %q: %v", in, err)
		}
		if string(back) != in {
			t.Errorf("round trip:\n in:  %q\nout:  %q", in, back)
		}
	}
}

// label names a line ending in the output of a failing test.
func label(eol string) string {
	if eol == "\r\n" {
		return "CRLF"
	}
	return "LF"
}
