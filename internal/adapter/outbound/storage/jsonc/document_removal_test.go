package jsonc

import (
	"reflect"
	"strings"
	"testing"

	"github.com/tailscale/hujson"
)

// Below: documents that end inside a line comment, and what a removal must hand on, keep and
// restore. Each test pins a defect found by reviewing real documents: a file whose last line is a
// comment no editor ends with a line break, a setting removed although the next one continues on
// its line, a comment written behind the previous setting's comma, the blank line in front of a
// trailing comma, the whitespace in front of the closing brace, and a trailing comma written on a
// line of its own.

// withEOL rewrites a document written with "\n" in another line ending.
func withEOL(doc, eol string) string {
	if eol == "\n" {
		return doc
	}
	return strings.ReplaceAll(doc, "\n", eol)
}

// mustRemovePointer removes the setting a JSON pointer names, as `config unset` does.
func mustRemovePointer(t *testing.T, doc, ptr string) []byte {
	t.Helper()
	parsed, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("parse %q: %v", doc, err)
	}
	if _, err := removePointer(&parsed, ptr); err != nil {
		t.Fatalf("remove %s from %q: %v", ptr, doc, err)
	}
	return []byte(parsed.String())
}

// TestParseAcceptsDocumentEndingInsideLineComment: a JSONC document may end inside a line comment,
// with no line break behind it (`{"a": 1} // note`). The hosts read such a file; hujson alone
// rejects it ("parsing comment: unexpected EOF"), which made doctor, wire and unwire refuse a file
// nothing is wrong with. Parse adds the line break the comment needs, in the document's own
// spelling, and returns the document. The caller's buffer is never touched.
func TestParseAcceptsDocumentEndingInsideLineComment(t *testing.T) {
	for _, tc := range []struct{ name, in, eol, want string }{
		{"a comment behind the closing brace", "{\n  \"a\": 1\n} // end", "\n", `{"a":1}`},
		{"an empty object", "{} // end", "\n", `{}`},
		{"comment lines behind the closing brace", "// h\n{ // brace\n  \"a\": 1 /* x */\n} // one\n// two", "\n", `{"a":1}`},
		{"slashes inside strings", "{\n  \"a\": \"http://x/y\",\n  \"b\": \"q\\\"// w\"\n} // tail", "\n", `{"a":"http://x/y","b":"q\"// w"}`},
		{"CRLF", "{\r\n  \"a\": 1\r\n} // tail", "\r\n", `{"a":1}`},
	} {
		raw := []byte(tc.in)
		before := string(raw)
		v, err := Parse(raw)
		if err != nil {
			t.Fatalf("%s: Parse: %v", tc.name, err)
		}
		if string(raw) != before {
			t.Errorf("%s: Parse changed the caller's buffer:\n got: %q\nwant: %q", tc.name, raw, before)
		}
		// The line break that ends the comment is there, in the document's spelling, and the
		// document still says what it said.
		packed := v.String()
		if !strings.HasSuffix(packed, tc.eol) || strings.HasSuffix(strings.TrimSuffix(packed, tc.eol), tc.eol) {
			t.Errorf("%s: parsed document must end with exactly one %q:\n%q", tc.name, tc.eol, packed)
		}
		if n, cr := strings.Count(packed, "\n"), strings.Count(packed, "\r\n"); tc.eol == "\r\n" && n != cr {
			t.Errorf("%s: parsed document mixes line endings:\n%q", tc.name, packed)
		}
		if tc.eol == "\n" && strings.Contains(packed, "\r") {
			t.Errorf("%s: an LF document gained a carriage return:\n%q", tc.name, packed)
		}
		got, ok := decodeVerbatimJSONC([]byte(packed))
		want, wantOK := decodeVerbatim([]byte(tc.want))
		if !ok || !wantOK || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the document reads as %v, want %s", tc.name, got, tc.want)
		}
	}

	// What JSONC does not allow either stays an error: a block comment or a string that is never
	// closed, and a document that simply stops.
	for _, in := range []string{
		"{\n  \"a\": 1\n} /* note",
		"{\n  \"a\": \"x",
		"{\n  \"a\": 1\n",
		"{\n  \"a\": 1\n} garbage // and a comment",
	} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("Parse(%q) must fail", in)
		}
	}
}

// TestEndsWithOpenLineComment states what the scan that decides on a retry looks at: only a line
// comment that starts outside every string and block comment and is ended by the document.
func TestEndsWithOpenLineComment(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{
		{"{\n} // end", true},
		{"{\n} /* c */ // one\n// two", true},
		{"{\n} // closed\n", false},
		{"// h\n{\n}", false},
		{"{\"a\": \"// x\"}", false},
		{"{\"a\": \"q\\\"// w\"}", false},
		{"{\"a\": \"http://x/y\"}", false},
		{"{\"a\": \"ends with a slash /\"}", false},
		{"{\n} /* // inside a block */", false},
		{"{\n} /* unterminated", false},
		{"{\"a\": \"unterminated // x", false},
		{"{\n} http://x.y // note", true},
		{"", false},
	} {
		if got := endsWithOpenLineComment([]byte(tc.in)); got != tc.want {
			t.Errorf("endsWithOpenLineComment(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestEditorsAcceptDocumentEndingInsideLineComment runs every editor on a document that ends
// inside a line comment, with LF and with CRLF. All of them work, all of them keep the comment,
// and the document comes back with the line break it was missing.
func TestEditorsAcceptDocumentEndingInsideLineComment(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		const in = "{\n  \"a\": 1\n} // end"
		const settled = "{\n  \"a\": 1\n} // end\n"
		doc := []byte(withEOL(in, eol))

		// Every editor treats the document as that same document with a line break behind the
		// comment: what they return is, byte for byte, what they return for it.
		terminated := []byte(withEOL(in, eol) + eol)
		for _, op := range wireOps {
			got, err := op.wire(doc)
			if err != nil {
				t.Fatalf("%s (%q): %v", op.name, eol, err)
			}
			want, err := op.wire(terminated)
			if err != nil {
				t.Fatalf("%s, terminated (%q): %v", op.name, eol, err)
			}
			assertEq(t, op.name+" ("+eol+")", got, string(want))
			if !strings.HasSuffix(string(got), eol) {
				t.Errorf("%s (%q): the document still lacks its final line break:\n%q", op.name, eol, got)
			}
			back := mustDelete(t, string(got), "statusLine")
			assertEq(t, op.name+" -> unwire ("+eol+")", back, string(terminated))
		}
		wired, err := SetTopLevelObject(doc, "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("wire (%q): %v", eol, err)
		}
		assertEq(t, "wire, spelled out ("+eol+")", wired, withEOL("{\n  \"a\": 1,\n  \"statusLine\": "+copilotStatusLineText+"\n} // end\n", eol))

		// The entry's own document: unwire takes it out and leaves the comment where it is.
		own := []byte(withEOL("{\n  \"statusLine\": {\"command\": \"agent-hud render --host copilot\"},\n  \"a\": 1\n} // tail", eol))
		out := mustDelete(t, string(own), "statusLine")
		assertEq(t, "unwire ("+eol+")", out, withEOL("{\n  \"a\": 1\n} // tail\n", eol))

		// Reading the document is enough for doctor: it reads as the JSON it holds, comment aside.
		strict, err := StandardizeToJSON(own)
		if err != nil {
			t.Fatalf("StandardizeToJSON (%q): %v", eol, err)
		}
		got, gotOK := decodeVerbatim(strict)
		want, wantOK := decodeVerbatim([]byte(`{"statusLine":{"command":"agent-hud render --host copilot"},"a":1}`))
		if !gotOK || !wantOK || !reflect.DeepEqual(got, want) {
			t.Errorf("StandardizeToJSON (%q): the document reads as %v", eol, got)
		}

		// A byte-order mark in front of it all survives both edits.
		wired, err = SetTopLevelObject(append([]byte("\xef\xbb\xbf"), doc...), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("wire with BOM (%q): %v", eol, err)
		}
		assertEq(t, "wire with BOM ("+eol+")", wired, "\xef\xbb\xbf"+withEOL("{\n  \"a\": 1,\n  \"statusLine\": "+copilotStatusLineText+"\n} // end\n", eol))
		back := mustDelete(t, string(wired), "statusLine")
		assertEq(t, "wire -> unwire with BOM ("+eol+")", back, "\xef\xbb\xbf"+withEOL(settled, eol))
	}

	// A document that ends inside a block comment is not JSONC: no editor touches it.
	for _, op := range wireOps {
		if _, err := op.wire([]byte("{\n  \"a\": 1\n} /* note")); err == nil {
			t.Errorf("%s: a document that ends inside a block comment must be refused", op.name)
		}
	}
	if _, err := DeleteTopLevelKey([]byte("{\n  \"statusLine\": 1\n} /* note"), "statusLine"); err == nil {
		t.Error("unwire: a document that ends inside a block comment must be refused")
	}
}

// TestDeleteTopLevelKeyMatching: the restore of a replaced status line swaps the last copy of the
// entry, the one a reader honors. Copies made by hand in front of it would stay in the document,
// still naming agent-hud, and unwire reported success. Every copy that carries a given command can
// now be removed on its own; the rest of the document is untouched.
func TestDeleteTopLevelKeyMatching(t *testing.T) {
	ours := func(packed []byte) bool { return strings.Contains(string(packed), "agent-hud") }
	const in = "{\n  // ours, first copy\n  \"statusLine\": {\"command\": \"agent-hud render --host copilot\"},\n  \"a\": 1, // keep a\n  // the user's own\n  \"statusLine\": {\"command\": \"/old/other-hud\"},\n  \"statusLine\": {\"command\": \"agent-hud render --host copilot\"} // ours again\n}\n"
	out, err := DeleteTopLevelKeyMatching([]byte(in), "statusLine", ours)
	if err != nil {
		t.Fatalf("DeleteTopLevelKeyMatching: %v", err)
	}
	assertEq(t, "copies of one command removed", out,
		"{\n  \"a\": 1, // keep a\n  // the user's own\n  \"statusLine\": {\"command\": \"/old/other-hud\"}\n}\n")
	assertParses(t, out)

	// A predicate that lets nothing go changes nothing, byte for byte.
	out, err = DeleteTopLevelKeyMatching([]byte(in), "statusLine", func([]byte) bool { return false })
	if err != nil {
		t.Fatalf("DeleteTopLevelKeyMatching: %v", err)
	}
	assertEq(t, "nothing matches", out, in)

	// A predicate that lets everything go is the plain removal.
	out, err = DeleteTopLevelKeyMatching([]byte(in), "statusLine", func([]byte) bool { return true })
	if err != nil {
		t.Fatalf("DeleteTopLevelKeyMatching: %v", err)
	}
	assertEq(t, "everything matches", out, string(mustDelete(t, in, "statusLine")))

	// An absent key is a no-op, and there is no removal without a predicate.
	out, err = DeleteTopLevelKeyMatching([]byte("{\n  \"a\": 1\n}\n"), "statusLine", ours)
	if err != nil || string(out) != "{\n  \"a\": 1\n}\n" {
		t.Errorf("absent key: got %q err=%v", out, err)
	}
	if _, err := DeleteTopLevelKeyMatching([]byte(in), "statusLine", nil); err == nil {
		t.Error("a nil predicate must be refused")
	}
}

// TestRemovedFirstMemberHandsItsLineToTheNext: when the first member of an object is removed and
// the next one continues on its line, the next one takes the removed member's place at the start
// of that line. A line comment on the brace line used to swallow it (`{ // note "b": 2 }` no
// longer parses), and the indentation of the line was lost.
func TestRemovedFirstMemberHandsItsLineToTheNext(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"line comment on the brace line, next member on the same line", "{ // note\n  \"statusLine\": 1, \"b\": 2 }\n", "{ // note\n  \"b\": 2 }\n"},
		{"line comment on the brace line, next member on its own line", "{ // note\n  \"statusLine\": 1, \"b\": 2\n}\n", "{ // note\n  \"b\": 2\n}\n"},
		{"block comment on the brace line", "{ /* note */\n  \"statusLine\": 1, \"b\": 2 }\n", "{ /* note */\n  \"b\": 2 }\n"},
		{"block and line comment on the brace line", "{ /* a */ // b\n  \"statusLine\": 1, \"b\": 2 }\n", "{ /* a */ // b\n  \"b\": 2 }\n"},
		{"next member with a block comment in front of it", "{ // note\n  /* x */ \"statusLine\": 1, \"b\": 2 }\n", "{ // note\n  /* x */ \"b\": 2 }\n"},
		{"next member with its own end-of-line comment", "{ // note\n  \"statusLine\": 1, \"b\": 2 // tail\n}\n", "{ // note\n  \"b\": 2 // tail\n}\n"},
		// The blank line in front of the entry goes with it, as every blank line in front of a
		// removed setting does.
		{"a blank line in front of the entry", "{ // note\n\n  \"statusLine\": 1, \"b\": 2 }\n", "{ // note\n  \"b\": 2 }\n"},
		// A member that is not the first one hands its line on the same way.
		{"a member in the middle", "{\n  \"a\": 1,\n  \"statusLine\": 2, \"b\": 3\n}\n", "{\n  \"a\": 1,\n  \"b\": 3\n}\n"},
		{"a member in the middle, indented with a tab", "{\n  \"a\": 1,\n\t\"statusLine\": 2,\"b\": 3\n}\n", "{\n  \"a\": 1,\n\t\"b\": 3\n}\n"},
	} {
		for _, eol := range []string{"\n", "\r\n"} {
			in, want := withEOL(tc.in, eol), withEOL(tc.want, eol)
			out := mustDelete(t, in, "statusLine")
			assertEq(t, tc.name+" ("+eol+")", out, want)
			assertParses(t, out)
		}
	}
}

// TestCommentBehindPreviousCommaStays: a block comment written on the line in front of the removed
// member, behind the previous member's comma (`"a": 1, /* keep */`), belongs to that previous
// member. hujson took it along with the removed member, and it was gone; a line comment in the
// same place was handed on. Both stay now, wherever the removed member sits.
func TestCommentBehindPreviousCommaStays(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"behind the comma of the previous member", "{\n  \"a\": 1, /* keep */\n  \"statusLine\": 2,\n  \"b\": 3\n}\n", "{\n  \"a\": 1, /* keep */\n  \"b\": 3\n}\n"},
		{"two block comments", "{\n  \"a\": 1, /* keep */ /* also */\n  \"statusLine\": 2,\n  \"b\": 3\n}\n", "{\n  \"a\": 1, /* keep */ /* also */\n  \"b\": 3\n}\n"},
		{"a block comment over several lines", "{\n  \"a\": 1, /* keep\n  more */\n  \"statusLine\": 2,\n  \"b\": 3\n}\n", "{\n  \"a\": 1, /* keep\n  more */\n  \"b\": 3\n}\n"},
		{"a block comment and a line comment", "{\n  \"a\": 1, /* keep */ // also\n  \"statusLine\": 2,\n  \"b\": 3\n}\n", "{\n  \"a\": 1, /* keep */ // also\n  \"b\": 3\n}\n"},
		{"the removed member is the last one", "{\n  \"a\": 1, /* keep */\n  \"statusLine\": 2\n}\n", "{\n  \"a\": 1, /* keep */\n}\n"},
		{"the removed member is the last one and has the trailing comma", "{\n  \"a\": 1, /* keep */\n  \"statusLine\": 2,\n}\n", "{\n  \"a\": 1, /* keep */\n}\n"},
		// The contrast that makes the rule plain: a block comment on a line of its own in front
		// of the removed member introduces it, and goes with it.
		{"a block comment on its own line in front of the removed member", "{\n  \"a\": 1,\n  /* keep */\n  \"statusLine\": 2,\n  \"b\": 3\n}\n", "{\n  \"a\": 1,\n  \"b\": 3\n}\n"},
	} {
		for _, eol := range []string{"\n", "\r\n"} {
			in, want := withEOL(tc.in, eol), withEOL(tc.want, eol)
			out := mustDelete(t, in, "statusLine")
			assertEq(t, tc.name+" ("+eol+")", out, want)
			assertParses(t, out)
			// A second removal of the absent key is a no-op.
			assertEq(t, tc.name+" twice ("+eol+")", mustDelete(t, string(out), "statusLine"), want)
		}
	}

	// Wire followed by unwire returns the document behind the comma byte for byte, and so does
	// the restore.
	for _, eol := range []string{"\n", "\r\n"} {
		for _, in := range []string{
			"{\n  \"a\": 1, /* keep */\n}\n",
			"{\n  \"a\": 1, /* keep */ /* also */\n  \"b\": 2\n}\n",
		} {
			for _, op := range wireOps {
				doc := withEOL(in, eol)
				wired, err := op.wire([]byte(doc))
				if err != nil {
					t.Fatalf("%s / %q: wire: %v", op.name, doc, err)
				}
				back := mustDelete(t, string(wired), "statusLine")
				assertEq(t, op.name+" -> unwire behind a comma ("+eol+") / "+doc, back, doc)
			}
		}
	}
}

// TestBlankLineBeforeTrailingCommaStays: a blank line in front of a trailing comma is the
// document's. Unwire folded it away whenever the last line carried a comment, so the document
// never came back as it was and each round trip changed it again.
func TestBlankLineBeforeTrailingCommaStays(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		for _, in := range []string{
			"{\n  \"a\": 1 // c\n\n,\n}\n",
			"{\n  \"a\": 1\n\n,\n}\n",
			"{\n  \"a\": 1 // c\n\n,\n  // footer\n}\n",
		} {
			doc := withEOL(in, eol)
			for _, op := range wireOps {
				wired, err := op.wire([]byte(doc))
				if err != nil {
					t.Fatalf("%s / %q: wire: %v", op.name, doc, err)
				}
				back := mustDelete(t, string(wired), "statusLine")
				assertEq(t, op.name+" -> unwire ("+eol+") / "+doc, back, doc)
			}
		}
		// The same when the entry is written on its own line behind that comma.
		out := mustDelete(t, withEOL("{\n  \"a\": 1 // c\n\n,\n  \"statusLine\": 2\n}\n", eol), "statusLine")
		assertEq(t, "unwire ("+eol+")", out, withEOL("{\n  \"a\": 1 // c\n\n,\n}\n", eol))
		out = mustDelete(t, withEOL("{\n  \"a\": 1 // c\n\n,\n  \"statusLine\": 2,\n}\n", eol), "statusLine")
		assertEq(t, "unwire behind a trailing comma ("+eol+")", out, withEOL("{\n  \"a\": 1 // c\n\n,\n}\n", eol))
	}
}

// TestCommaOnItsOwnLineStays: a trailing comma written on a line behind the last member's own, with
// blank lines or comment lines in front of it. The parser keeps all of that on the member itself,
// and hujson drops a removed member's extra whole: unwire took the blank line, a comment on the
// comma's line and the comma itself along with the setting. The lines stay, and the comma keeps
// its line: it moves behind them, to the member that is last afterwards.
func TestCommaOnItsOwnLineStays(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"a blank line in front of the comma",
			"{\n  \"a\": 1,\n  \"statusLine\": 2 // mine\n\n,\n}\n", "{\n  \"a\": 1\n\n,\n}\n"},
		{"a comment behind the comma",
			"{\n  \"a\": 1,\n  \"statusLine\": 2 // mine\n\n, // keep\n}\n", "{\n  \"a\": 1\n\n, // keep\n}\n"},
		{"a footer behind the comma",
			"{\n  \"a\": 1,\n  \"statusLine\": 2\n\n,\n  // footer\n}\n", "{\n  \"a\": 1\n\n,\n  // footer\n}\n"},
		{"a comment line in front of the comma",
			"{\n  \"a\": 1,\n  \"statusLine\": 2\n  // mine\n,\n}\n", "{\n  \"a\": 1\n  // mine\n,\n}\n"},
		{"an indented comma",
			"{\n  \"a\": 1,\n  \"statusLine\": 2\n  ,\n}\n", "{\n  \"a\": 1\n  ,\n}\n"},
		// The member in front keeps something behind its value and has a comma of its own. It is
		// left as it is; the lines go in front of the closing brace, and the comma that was goes.
		{"the previous member has a comma of its own",
			"{\n  \"a\": 1 // c\n,\n  \"statusLine\": 2\n\n,\n}\n", "{\n  \"a\": 1 // c\n,\n\n}\n"},
		{"the previous member has a comma of its own and the comma a comment",
			"{\n  \"a\": 1 // c\n,\n  \"statusLine\": 2\n\n, // keep\n}\n", "{\n  \"a\": 1 // c\n,\n\n // keep\n}\n"},
		{"the previous member keeps a block comment in front of its comma",
			"{\n  \"a\": 1 /* c */,\n  \"statusLine\": 2\n\n,\n}\n", "{\n  \"a\": 1 /* c */,\n\n}\n"},
		// What belongs to the member in front stays with it, as with every other removal.
		{"a block comment behind the previous comma",
			"{\n  \"a\": 1, /* keep */\n  \"statusLine\": 2\n\n,\n}\n", "{\n  \"a\": 1 /* keep */\n\n,\n}\n"},
		{"a block comment behind the previous comma, which has a line of its own",
			"{\n  \"a\": 1 // c\n, /* keep */\n  \"statusLine\": 2\n\n,\n}\n", "{\n  \"a\": 1 // c\n, /* keep */\n\n}\n"},
		{"a line comment on the previous member's line",
			"{\n  \"a\": 1, // keep\n  \"statusLine\": 2\n\n, // tail\n}\n", "{\n  \"a\": 1, // keep\n\n // tail\n}\n"},
		// The only member goes: the lines stay, the comma cannot, there is nothing left to end.
		{"the only member",
			"{\n  \"statusLine\": 2 // mine\n\n,\n}\n", "{\n\n}\n"},
		{"the only member, behind a note on the brace line",
			"{ // note\n  \"statusLine\": 2 // mine\n\n, // keep\n}\n", "{ // note\n\n // keep\n}\n"},
	} {
		for _, eol := range []string{"\n", "\r\n"} {
			in, want := withEOL(tc.in, eol), withEOL(tc.want, eol)
			out := mustDelete(t, in, "statusLine")
			assertEq(t, tc.name+" ("+eol+")", out, want)
			assertParses(t, out)
			// Removing again changes nothing.
			assertEq(t, tc.name+" twice ("+eol+")", mustDelete(t, string(out), "statusLine"), want)
		}
	}

	// The same for a setting inside a nested object, which is what `config unset` removes.
	for _, eol := range []string{"\n", "\r\n"} {
		in := withEOL("{\n  \"layout\": {\n    \"a\": 1,\n    \"statusLine\": 2 // mine\n\n,\n  }\n}\n", eol)
		out := mustRemovePointer(t, in, "/layout/statusLine")
		assertEq(t, "nested ("+eol+")", out, withEOL("{\n  \"layout\": {\n    \"a\": 1\n\n,\n  }\n}\n", eol))
		assertParses(t, out)
	}

	// Two copies of the name, each with the comma on a line of its own: both go, and the document
	// keeps one comma, on its line.
	out := mustDelete(t, "{\n  \"a\": 1,\n  \"statusLine\": 2\n\n,\n  \"statusLine\": 2\n\n,\n}\n", "statusLine")
	assertEq(t, "two copies", out, "{\n  \"a\": 1\n\n,\n}\n")
}

// TestWhitespaceBeforeClosingBraceStays: spaces or tabs at the end of the last member's line, in
// front of the closing brace, belong to the document. Unwire took them along with the member, so
// a round trip did not return the document.
func TestWhitespaceBeforeClosingBraceStays(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		for _, in := range []string{
			"{\n  \"a\": 1,  \n  \"b\": 2  \n}\n",
			"{\n  \"a\": 1,\t\t\n}\n",
			"{\n  \"a\": 1 \n}\n",
			"{\n  \"a\": 1, \n}\n",
		} {
			doc := withEOL(in, eol)
			for _, op := range wireOps {
				wired, err := op.wire([]byte(doc))
				if err != nil {
					t.Fatalf("%s / %q: wire: %v", op.name, doc, err)
				}
				back := mustDelete(t, string(wired), "statusLine")
				assertEq(t, op.name+" -> unwire ("+eol+") / "+doc, back, doc)
			}
		}
		for _, tc := range []struct{ in, want string }{
			{"{\n  \"a\": 1,\n  \"statusLine\": 2 \n}\n", "{\n  \"a\": 1 \n}\n"},
			{"{\n  \"a\": 1,\n  \"statusLine\": 2   }\n", "{\n  \"a\": 1   }\n"},
			{"{\n  \"a\": 1,\n  \"statusLine\": 2\t\n}\n", "{\n  \"a\": 1\t\n}\n"},
		} {
			out := mustDelete(t, withEOL(tc.in, eol), "statusLine")
			assertEq(t, "unwire ("+eol+") / "+withEOL(tc.in, eol), out, withEOL(tc.want, eol))
		}
	}

	// The one known layout change: a space written between the last member and the closing brace
	// on one and the same line goes when wire splits the line, and does not come back.
	wired, err := SetTopLevelObject([]byte("{\n  \"a\": 1 }\n"), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("wire: %v", err)
	}
	assertEq(t, "unwire of a split brace line", mustDelete(t, string(wired), "statusLine"), "{\n  \"a\": 1\n}\n")
}

// TestRemovalPreservesMeaning states the check every removal goes through before anything is
// returned: what the document says about every other setting must be what it said before.
func TestRemovalPreservesMeaning(t *testing.T) {
	before := []byte("{\n  \"a\": 1, // c\n  \"b\": \"x\"\n}\n")
	if err := removalPreservesMeaning(before, []byte("{\n  \"a\": 1\n}\n"), []string{"/b"}); err != nil {
		t.Errorf("a plain removal must pass: %v", err)
	}
	if err := removalPreservesMeaning(before, []byte("{\n  \"a\": 1 // c\n}\n"), []string{"/b"}); err != nil {
		t.Errorf("a comment may move: %v", err)
	}
	if err := removalPreservesMeaning(before, before, []string{"/absent"}); err != nil {
		t.Errorf("removing an absent member must pass: %v", err)
	}
	// Every copy of a duplicated parent is edited: the reader merges them, or takes the last.
	dup := []byte("{\n  \"layout\": { \"rows\": [\"a\"] },\n  \"layout\": { \"rows\": [\"b\"] }\n}\n")
	if err := removalPreservesMeaning(dup, []byte("{\n  \"layout\": { },\n  \"layout\": { }\n}\n"), []string{"/layout/rows"}); err != nil {
		t.Errorf("a removal from every copy of a duplicated parent must pass: %v", err)
	}
	if err := removalPreservesMeaning(dup, []byte("{\n  \"layout\": { },\n  \"layout\": { \"rows\": [\"b\"] }\n}\n"), []string{"/layout/rows"}); err == nil {
		t.Error("a copy left in a duplicated parent must be refused")
	}

	// What must never be written.
	for name, after := range map[string]string{
		"another setting changed": "{\n  \"a\": 2,\n  \"b\": \"x\"\n}\n",
		"another setting lost":    "{\n}\n",
		"a setting added":         "{\n  \"a\": 1,\n  \"b\": \"x\",\n  \"c\": 3\n}\n",
		"the key is still there":  "{\n  \"a\": 1,\n  \"b\": \"x\"\n}\n",
	} {
		err := removalPreservesMeaning(before, []byte(after), []string{"/b"})
		if err == nil || !strings.Contains(err.Error(), "would change what the document means") {
			t.Errorf("%s: got %v, want the refusal", name, err)
		}
	}
	for name, after := range map[string]string{
		"does not parse":      "{\n  \"a\": 1 // c\n",
		"stops in the middle": "{\n  \"a\": 1\n",
	} {
		err := removalPreservesMeaning(before, []byte(after), []string{"/b"})
		if err == nil || !strings.Contains(err.Error(), "does not read as JSON") {
			t.Errorf("%s: got %v, want the refusal", name, err)
		}
	}
	// A number is compared as it is written: an editor never respells one, so a difference is
	// a change of the document.
	err := removalPreservesMeaning([]byte("{\n  \"a\": 1.0,\n  \"b\": 2\n}\n"), []byte("{\n  \"a\": 1.00\n}\n"), []string{"/b"})
	if err == nil {
		t.Error("a respelled number must be refused")
	}
}

// TestRemovalKeepsHorizontalWhitespace: the spaces and tabs a line ends with are the user's, and
// they stay where they were when agent-hud's entry is removed. hujson reduces a line of
// whitespace only (`"a": 1 \n}`) to its line break when it takes the last member away, and the
// comment an object kept on its opening brace lost the whitespace behind it twice: on wire
// (takeBraceLineComment) and on unwire (braceLineComment). While agent-hud's entry is in the
// document the whitespace of the last member's line ends up behind that entry, where the line
// break of the object's tail is; the removal puts it back. A wire -> unwire round trip gives every
// such document back byte for byte.
func TestRemovalKeepsHorizontalWhitespace(t *testing.T) {
	const entry = "{\n    \"command\": \"agent-hud render --host copilot\",\n    \"padding\": 0,\n    \"type\": \"command\"\n  }"
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range []struct{ name, in, wired string }{
			{"a space behind the brace", "{ \n}\n", "{\n  \"statusLine\": " + entry + " \n}\n"},
			{"a tab behind the brace", "{\t\n}\n", "{\n  \"statusLine\": " + entry + "\t\n}\n"},
			{"indentation behind the brace, a footer in front of the closing one", "{  \n  /* footer */\n}\n",
				"{\n  \"statusLine\": " + entry + "  \n  /* footer */\n}\n"},
			{"a line comment on the brace line, a space behind it", "{ // note \n}\n", "{ // note \n  \"statusLine\": " + entry + "\n}\n"},
			{"behind the last member", "{ \"a\": 1 \n}\n", "{ \"a\": 1,\n  \"statusLine\": " + entry + " \n}\n"},
			{"a tab behind the brace, behind the last member", "{\t\n  \"a\": 1 \n}\n", "{\t\n  \"a\": 1,\n  \"statusLine\": " + entry + " \n}\n"},
			{"behind the last member, then a footer", "{ \"a\": 1 \n  /* footer */\n}\n", "{ \"a\": 1,\n  \"statusLine\": " + entry + " \n  /* footer */\n}\n"},
			{"behind a line comment", "{ \"a\": 1 // keep \n}\n", "{ \"a\": 1 // keep \n,\n  \"statusLine\": " + entry + "\n}\n"},
			{"behind the last of two members", "{ \"a\": 1,\n  \"b\": 2 \n}\n", "{ \"a\": 1,\n  \"b\": 2,\n  \"statusLine\": " + entry + " \n}\n"},
		} {
			in, wired := withEOL(tc.in, eol), withEOL(tc.wired, eol)
			name := tc.name + " (" + strings.ReplaceAll(eol, "\n", "LF") + ")"
			out, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
			if err != nil {
				t.Fatalf("%s: wire: %v", name, err)
			}
			assertEq(t, name+" (wire)", out, wired)
			back, err := DeleteTopLevelKey(out, "statusLine")
			if err != nil {
				t.Fatalf("%s: unwire: %v", name, err)
			}
			assertEq(t, name+" (unwire)", back, in)
			assertParses(t, back)
		}
	}

	// `config unset` goes through the same removal.
	for _, tc := range []struct{ in, want string }{
		{"{\n  \"hudLocale\": \"ja\" \n}\n", "{\n  \"hudLocale\": \"ja\" \n}\n"},
		{"{\t\n}\n", "{\t\n}\n"},
		{"{\n  \"hudLocale\": \"ja\",\n  \"preset\": \"full\" \n}\n", "{\n  \"hudLocale\": \"ja\",\n  \"preset\": \"full\" \n}\n"},
		{"{ // note \n}\n", "{ // note \n}\n"},
		{"{\n  \"layout\": {\n    \"narrow\": {\n      \"hideSegments\": [ \"git\" ] \n    } \n  } \n}\n", "{\n  \"layout\": {\n    \"narrow\": {\n      \"hideSegments\": [ \"git\" ] \n    } \n  } \n}\n"},
	} {
		in := tc.in
		doc, err := Parse([]byte(in))
		if err != nil {
			t.Fatalf("parse %q: %v", in, err)
		}
		if err := setPointerLossless(&doc, "/layout/horizontalPadding", 2); err != nil {
			t.Fatalf("set in %q: %v", in, err)
		}
		added := doc.String()
		if in == added {
			t.Fatalf("the setting was not added to %q", in)
		}
		doc, err = Parse([]byte(added))
		if err != nil {
			t.Fatalf("parse %q: %v", added, err)
		}
		removed, err := removePointer(&doc, "/layout/horizontalPadding")
		if err != nil || !removed {
			t.Fatalf("remove from %q: removed=%v err=%v", added, removed, err)
		}
		if got := doc.String(); got != tc.want {
			t.Errorf("set then unset must leave the document as it was\n in: %q\nadded: %q\ngot:  %q", in, added, got)
		}
	}

	// The documented exceptions: a block comment on the brace line is followed by one space when
	// the object is empty again, and the first setting of an empty line keeps the line's
	// indentation only for the members that follow it.
	out, err := SetTopLevelObject([]byte("{ /* note */ \n}\n"), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, "wire over a brace-line block comment", out, "{ /* note */\n  \"statusLine\": "+entry+"\n}\n")
	back, err := DeleteTopLevelKey(out, "statusLine")
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, "unwire to a brace-line block comment", back, "{ /* note */ }\n")
}

// TestIndentedClosingBraceKeepsItsLineBehindABraceLineComment: the comment an object keeps on the
// line of its opening brace goes back there when its last member is removed. A closing brace that
// was written on a line of its own, indented, keeps that line; the removal used to pull it up onto
// the comment's line. An unindented brace is written behind the comment on its line, as before
// (`{ // note }` is not JSONC, so a line comment gets a line break, and a block comment a space).
func TestIndentedClosingBraceKeepsItsLineBehindABraceLineComment(t *testing.T) {
	const entry = "{\n    \"command\": \"agent-hud render --host copilot\",\n    \"padding\": 0,\n    \"type\": \"command\"\n  }"
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range []struct{ name, in, wired string }{
			{"a line comment", "{ // note\n  }\n", "{ // note\n  \"statusLine\": " + entry + "\n  }\n"},
			{"a block comment", "{ /* note */\n  }\n", "{ /* note */\n  \"statusLine\": " + entry + "\n  }\n"},
			{"a block comment, a blank line in front of the brace", "{ /* note */\n\n  }\n", "{ /* note */\n  \"statusLine\": " + entry + "\n\n  }\n"},
			{"a tab in front of the brace", "{ // note\n\t}\n", "{ // note\n  \"statusLine\": " + entry + "\n\t}\n"},
			// The trailing comma moves to the appended entry while it is in, and back.
			{"a line comment, another member", "{ // note\n  \"a\": 1,\n  }\n", "{ // note\n  \"a\": 1,\n  \"statusLine\": " + entry + ",\n  }\n"},
			{"spaces at the end of the last member's line", "{ // note\n  \"a\": 1 \n  }\n", "{ // note\n  \"a\": 1,\n  \"statusLine\": " + entry + " \n  }\n"},
		} {
			in, wired := withEOL(tc.in, eol), withEOL(tc.wired, eol)
			name := tc.name + " (" + strings.ReplaceAll(eol, "\n", "LF") + ")"
			out, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
			if err != nil {
				t.Fatalf("%s: wire: %v", name, err)
			}
			assertEq(t, name+" (wire)", out, wired)
			back, err := DeleteTopLevelKey(out, "statusLine")
			if err != nil {
				t.Fatalf("%s: unwire: %v", name, err)
			}
			assertEq(t, name+" (unwire)", back, in)
			assertParses(t, back)
		}
	}

	// Unindented, the brace follows the comment on its line.
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range []struct{ name, in, back string }{
			{"a line comment", "{ // note\n}\n", "{ // note\n}\n"},
			{"a block comment", "{ /* note */\n}\n", "{ /* note */ }\n"},
			{"a block comment on one line", "{ /* note */}\n", "{ /* note */ }\n"},
			{"a block comment, a blank line in front of the brace", "{ /* note */\n\n}\n", "{ /* note */ }\n"},
		} {
			in := withEOL(tc.in, eol)
			out, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
			if err != nil {
				t.Fatalf("%s: wire: %v", tc.name, err)
			}
			back, err := DeleteTopLevelKey(out, "statusLine")
			if err != nil {
				t.Fatalf("%s: unwire: %v", tc.name, err)
			}
			assertEq(t, tc.name+" (unwire)", back, withEOL(tc.back, eol))
			assertParses(t, back)
		}
	}
}

// TestFooterCommentBehindABraceLineCommentKeepsItsLine: a comment that remains in front of the
// closing brace, even one written at the very start of its line, stays on that line behind the
// object's own note on the brace line. The two never stand back to back, so nothing has to be put
// between them: a comment that stood behind the removed member on its own line is the member's and
// went with it (pinned here as well, so that the rule stays what it is).
func TestFooterCommentBehindABraceLineCommentKeepsItsLine(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range []struct{ name, in, want string }{
			{"a footer at the start of its line", "{ /* a */\n  \"k\": 1,\n/* b */\n}\n", "{ /* a */\n/* b */\n}\n"},
			{"a blank line in front of the footer", "{ /* a */\n  \"k\": 1,\n\n/* b */\n}\n", "{ /* a */\n\n/* b */\n}\n"},
			{"no comma behind the member", "{ /* a */\n  \"k\": 1\n/* b */\n}\n", "{ /* a */\n/* b */\n}\n"},
			{"two comments in the footer", "{ /* a */\n  \"k\": 1,\n/* b */\n  /* c */\n}\n", "{ /* a */\n/* b */\n  /* c */\n}\n"},
			{"a line comment in the footer", "{ /* a */\n  \"k\": 1,\n/* b */ // c\n}\n", "{ /* a */\n/* b */ // c\n}\n"},
			{"a block and a line comment on the brace line", "{ /* a */ // z\n  \"k\": 1,\n/* b */\n}\n", "{ /* a */ // z\n/* b */\n}\n"},
			{"a member in front stays", "{ /* a */\n  \"j\": 2,\n  \"k\": 1,\n/* b */\n}\n", "{ /* a */\n  \"j\": 2,\n/* b */\n}\n"},
			// On the removed member's own line, behind its value or its comma, a comment is its own.
			{"a comment behind the member's comma goes with it", "{ /* a */\n  \"k\": 1, /* b */\n}\n", "{ /* a */ }\n"},
			{"a comment behind the member's value goes with it", "{ /* a */\n  \"k\": 1 /* b */\n}\n", "{ /* a */ }\n"},
		} {
			in, want := withEOL(tc.in, eol), withEOL(tc.want, eol)
			out, err := DeleteTopLevelKey([]byte(in), "k")
			if err != nil {
				t.Fatalf("%s (%q): %v", tc.name, eol, err)
			}
			assertEq(t, tc.name+" ("+strings.ReplaceAll(eol, "\n", "LF")+")", out, want)
			assertParses(t, out)
		}
	}

	// The same inside a nested object, where config unset removes the last member.
	nested := []struct{ name, in, ptr, want string }{
		{"a footer at the start of its line", "{ /* a */\n  \"ui\": {\n    \"k\": 1,\n/* b */\n  }\n}\n", "/ui/k",
			"{ /* a */\n  \"ui\": {\n/* b */\n  }\n}\n"},
		{"compact", "{ /* a */ \"ui\": { /* c */ \"k\": 1,\n/* b */ }}", "/ui/k", "{ /* a */ \"ui\": { /* c */\n/* b */ }}"},
	}
	for _, tc := range nested {
		doc, err := Parse([]byte(tc.in))
		if err != nil {
			t.Fatalf("%s: parse: %v", tc.name, err)
		}
		if removed, err := removePointer(&doc, tc.ptr); err != nil || !removed {
			t.Fatalf("%s: remove %s: removed=%v err=%v", tc.name, tc.ptr, removed, err)
		}
		packed := doc.Pack()
		assertEq(t, "nested, "+tc.name, packed, tc.want)
		assertParses(t, packed)
	}
}

// TestDedentAndTheAbsentKeySayWhatTheyDo: two sentences of the code's own documentation, pinned.
func TestDedentAndTheAbsentKeySayWhatTheyDo(t *testing.T) {
	// A blank line takes no part in finding the common indentation, and loses it like every other
	// line when it carries it; a blank line that is less indented stays as it is.
	for _, tc := range []struct{ in, want string }{
		{"  // a\n  \n  // b\n", "// a\n\n// b\n"},
		{"  // a\n  \t\n  // b\n", "// a\n\t\n// b\n"},
		{"    // a\n  \n    // b\n", "// a\n  \n// b\n"},
		{"\n  // a\n", "\n// a\n"},
		{"  // a\n  // b\n", "// a\n// b\n"},
		{"// a\n// b\n", "// a\n// b\n"},
	} {
		if got := dedent(tc.in); got != tc.want {
			t.Errorf("dedent(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Removing an absent key changes nothing but the final line break the function always ensures.
	for _, tc := range []struct{ in, want string }{
		{"{\"a\": 1}\n", "{\"a\": 1}\n"},
		{"{\"a\": 1}", "{\"a\": 1}\n"},
		{"{\n  \"a\": 1\n}\n", "{\n  \"a\": 1\n}\n"},
		{"{ // note\n  \"a\": 1\n}", "{ // note\n  \"a\": 1\n}\n"},
		{"{\n  \"a\": 1\r\n}\r\n", "{\n  \"a\": 1\r\n}\r\n"},
	} {
		out, err := DeleteTopLevelKey([]byte(tc.in), "zz")
		if err != nil {
			t.Fatalf("DeleteTopLevelKey(%q, zz): %v", tc.in, err)
		}
		assertEq(t, "absent key in "+tc.in, out, tc.want)
	}
}

// TestBraceLineCommentKeepsItsLineEndingWhenItIsTheOnlyOne: the '\r' of the line break that ends
// a note on the opening brace lives in the lead of the member that carries the note. Once that
// member is gone the object may hold no "\r\n" at all, and the line break written behind the note
// was a bare "\n", mixed into a "\r\n" document. The ending is taken from the note's own line while
// the member is still there.
func TestBraceLineCommentKeepsItsLineEndingWhenItIsTheOnlyOne(t *testing.T) {
	for _, tc := range []struct{ name, in, key, want string }{
		{"a line comment, the last setting removed",
			"{ // note\r\n  \"locale\": \"en\" }\r\n", "locale",
			"{ // note\r\n}\r\n"},
		{"a line comment on a nested object",
			"{\r\n  \"layout\": { // layout\r\n    \"horizontalPadding\": 2 }\r\n}\r\n", "layout.horizontalPadding",
			"{\r\n  \"layout\": { // layout\r\n}\r\n}\r\n"},
		{"a block comment",
			"{ /* note */\r\n  \"locale\": \"en\"\r\n}\r\n", "locale",
			"{ /* note */ }\r\n"},
	} {
		store, cfgPath := newCommentStore(t, tc.in)
		if err := store.Unset(false, "", []string{tc.key}); err != nil {
			t.Fatalf("%s: Unset: %v", tc.name, err)
		}
		got := readConfig(t, cfgPath)
		assertEq(t, tc.name, []byte(got), tc.want)
		if n := strings.Count(got, "\n") - strings.Count(got, "\r\n"); n != 0 {
			t.Errorf("%s: %d bare line feed(s) in a \"\\r\\n\" document: %q", tc.name, n, got)
		}
	}

	// Through the wire: the note's line ending is the document's, and unwire gives the document back.
	const in = "{ // note\r\n  \"a\": 1,\r\n  \"b\": 2\r\n}\r\n"
	out, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ReplaceAll(string(out), "\r\n", ""), "\n") {
		t.Errorf("wire mixed a bare \"\\n\" into a \"\\r\\n\" document: %q", out)
	}
	back, err := DeleteTopLevelKey(out, "statusLine")
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, "wire -> unwire in a \"\\r\\n\" document", back, in)
}

// TestRemovalKeepsTheLinesAroundAForwardedComment: what a removal must not add to a document.
// Each case was found by mutation probing: with the rule it pins removed, the document on the
// right came out of the one on the left, and nothing in the suite noticed.
//
//   - A setting that stood between the previous setting's end-of-line comment and a blank line
//     takes its own line with it. The comment is forwarded in front of what follows; the
//     indentation of the removed line is not part of that, and a line holding nothing but it is
//     not left behind.
//   - Behind a note on the opening brace, the removed line's trailing blanks stay on their own
//     line when comment lines follow, instead of being appended to the note's line; and the
//     comment lines keep the line they were on in front of the closing brace.
//   - A comment of the next setting that continues on the removed line keeps the indentation
//     the user gave it (the line is handed over with its indentation).
//   - A block comment the removed setting kept behind the previous comma, on a line of its own
//     behind a block comment on the brace, is separated from the note by the line break that
//     was between them.
func TestRemovalKeepsTheLinesAroundAForwardedComment(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		for _, tc := range []struct{ name, in, want string }{
			{"a blank line behind the forwarded comment",
				"{\n  \"a\": 1, // keep\n  \"statusLine\": 1,\n\n  \"b\": 2\n}\n",
				"{\n  \"a\": 1, // keep\n\n  \"b\": 2\n}\n"},
			{"comment lines behind the forwarded comment",
				"{\n  \"a\": 1, // keep\n  \"statusLine\": 1,\n\n  // next\n  \"b\": 2\n}\n",
				"{\n  \"a\": 1, // keep\n\n  // next\n  \"b\": 2\n}\n"},
			{"a comment behind the previous comma, a blank line behind the removed setting",
				"{ /* note */ \"a\": 1, /* c */\n  \"b\": 2, \"statusLine\": 1 ,// x\n\n  \"c\": 3 /* a */ /* b */\n /* t */ }\n",
				"{ /* note */ \"a\": 1, /* c */\n  \"b\": 2,\n\n  \"c\": 3 /* a */ /* b */\n /* t */ }\n"},
			// Behind a note on the brace: the removed line's blanks stay on their line.
			{"the removed line's trailing blanks behind a brace-line note, comment lines behind",
				"{  // x\n \"statusLine\": 1 \n\n  // footer\n  }\n",
				"{  // x\n \n\n  // footer\n  }\n"},
			{"a tab at the end of the removed line behind a brace-line note",
				"{// x\n \"statusLine\": 1\t\n  // footer\n}\n",
				"{// x\n\t\n  // footer\n}\n"},
			// The next setting continues on the removed line, behind a comment of its own.
			{"a comment of the next setting continuing on the removed line",
				"{ // note\n  \"statusLine\": 1, /* a */ \"b\": 2 }\n",
				"{ // note\n  /* a */ \"b\": 2 }\n"},
			{"a block comment of the next setting, another member behind it on the same line",
				"{ // note\n  \"a\": 1, \"statusLine\": 1, /* keep */ \"b\": 2 }\n",
				"{ // note\n  \"a\": 1, /* keep */ \"b\": 2 }\n"},
			// A block comment behind the previous comma, in front of a closing brace.
			{"a block comment behind the previous comma in front of the closing brace",
				"{ /* note */ \"a\": 1, /* c */\n  \"statusLine\": 1 }\n",
				"{ /* note */ \"a\": 1, /* c */\n}\n"},
			// The removed setting's own end-of-line comment goes with it, wherever it stands.
			{"the removed setting's own line comment behind a forwarded one",
				"{\n  \"a\": 1, // keep\n  \"statusLine\": 1, // own\n\n  \"b\": 2\n}\n",
				"{\n  \"a\": 1, // keep\n\n  \"b\": 2\n}\n"},
			{"a block comment behind the removed setting's comma, the next setting behind a blank line",
				"{ \"n0\": 1\t,/* b */\n   \"n1\": 1/* own */,// x\n \"statusLine\": 1 ,// x\n\n   \"n3\": 1 /* a */ /* b */\n /* t */ }\n",
				"{ \"n0\": 1\t,/* b */\n   \"n1\": 1/* own */,// x\n\n   \"n3\": 1 /* a */ /* b */\n /* t */ }\n"},
		} {
			in, want := withEOL(tc.in, eol), withEOL(tc.want, eol)
			name := tc.name + " (" + strings.ReplaceAll(eol, "\n", "LF") + ")"
			out, err := DeleteTopLevelKey([]byte(in), "statusLine")
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			assertEq(t, name, out, want)
			assertParses(t, out)
			if n := strings.Count(string(out), "\n") - strings.Count(string(out), "\r\n"); (eol == "\r\n" && n != 0) || (eol == "\n" && strings.Contains(string(out), "\r")) {
				t.Errorf("%s: mixed line endings: %q", name, out)
			}
		}
	}
}

// TestRemovalSweepNeverChangesMeaning: over a generated sweep of documents — a comment on the brace
// line, members with comments of their own, a name written twice, a trailing comma on a line of its
// own, a footer of every shape, an indented closing brace — and the corpus above, a removal by
// pointer never fails, never yields a document that does not read, and never changes what the
// document says about the other members. removalPreservesMeaning is the check every removal goes
// through before anything is written; here it has nothing to refuse. A refusal in this sweep would
// be a file a user may well have written, on which `config unset` fails.
func TestRemovalSweepNeverChangesMeaning(t *testing.T) {
	var layouts []string
	for _, head := range []string{"{ /* a */", "{ /* a */ /* z */", "{", "{\n"} {
		for _, members := range []string{
			"\n  \"k\": 1,", "\n  \"k\": 1", "\n\"k\":1,", "\n  \"j\": 2,\n  \"k\": 1,",
			"\n  \"j\": 2 /* j */, \"k\": 1 // k\n",
			"\n  \"k\": 1,\n  \"k\": 2,", "\n  \"k\": 1, // one\n  \"k\": 2, // two\n",
			"\n  \"k\": 1,\n\n  \"j\": 2,\n  \"k\": 3,",
		} {
			for _, commaLine := range []string{"", "\n,", "\n  ,"} {
				for _, before := range []string{"\n", "\n\n", "\n  ", " ", ""} {
					for _, indent := range []string{"", "  ", "\t"} {
						for _, footer := range []string{"/* b */", "// c", "/* multi\n   line */", "/* b */ // c"} {
							for _, end := range []string{"\n}\n", " }", "}\n", "\n  }\n"} {
								layouts = append(layouts, head+members+commaLine+before+indent+footer+end)
							}
						}
					}
				}
			}
		}
	}
	for _, d := range corpusDocs() {
		layouts = append(layouts, string(stripBOMClone([]byte(d.in))))
	}
	removals, refused, failed := 0, 0, 0
	for _, layout := range layouts {
		for _, eol := range []string{"\n", "\r\n"} {
			doc := withEOL(layout, eol)
			if _, err := StandardizeToJSON([]byte(doc)); err != nil {
				continue // not a document: the sweep generates layouts, and some are not JSONC
			}
			parsed, err := Parse([]byte(doc))
			if err != nil {
				continue
			}
			obj, ok := parsed.Value.(*hujson.Object)
			if !ok {
				continue
			}
			for _, key := range []string{"k", "j"} {
				if firstMember(obj, key) < 0 {
					continue
				}
				removals++
				edit, err := Parse([]byte(doc))
				if err != nil {
					failed++
					continue
				}
				removed, pruned, err := removePointerReporting(&edit, "/"+key)
				if err != nil || !removed {
					failed++
					t.Errorf("removing /%s: removed=%v err=%v\n doc: %q", key, removed, err, doc)
					continue
				}
				packed := edit.Pack()
				if _, err := StandardizeToJSON(packed); err != nil {
					refused++
					t.Errorf("removing /%s leaves a document that does not read: %v\n doc: %q\n out: %q", key, err, doc, packed)
					continue
				}
				if err := removalPreservesMeaning([]byte(doc), packed, append([]string{"/" + key}, pruned...)); err != nil {
					refused++
					t.Errorf("removing /%s changes what the document means: %v\n doc: %q\n out: %q", key, err, doc, packed)
				}
			}
		}
	}
	if removals < 20000 {
		t.Fatalf("the sweep shrank to %d removals; a layout dimension was lost", removals)
	}
	if failed != 0 || refused != 0 {
		t.Errorf("%d of %d removals failed or changed what the document means", failed+refused, removals)
	}
}
