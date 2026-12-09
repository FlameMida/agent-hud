package jsonc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/tailscale/hujson"
)

const sampleJSONC = "// header comment\n{\n  // keep this comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/old/agent-hud render --host copilot\" },\n  \"enableAutoUpdate\": true // trailing\n}\n"

// TestSetTopLevelObjectPreservesCommentsAndInput checks that editing one key leaves every other
// comment, member and the caller's input buffer untouched.
func TestSetTopLevelObjectPreservesCommentsAndInput(t *testing.T) {
	raw := []byte(sampleJSONC)
	before := bytes.Clone(raw)
	out, err := SetTopLevelObject(raw, "statusLine", map[string]any{"type": "command", "command": "/new/agent-hud render --host copilot", "padding": 0})
	if err != nil {
		t.Fatalf("SetTopLevelObject: %v", err)
	}
	if !bytes.Equal(raw, before) {
		t.Fatalf("input buffer mutated:\n got: %q\nwant: %q", raw, before)
	}
	for _, want := range []string{"// header comment", "// keep this comment", `"enableAutoUpdate": true`, "// trailing", "/new/agent-hud render --host copilot"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lost %q:\n%s", want, out)
		}
	}
	if !strings.HasSuffix(string(out), "\n") {
		t.Errorf("output must end with a newline:\n%q", out)
	}
	strict, err := StandardizeToJSON(out)
	if err != nil {
		t.Fatalf("StandardizeToJSON: %v", err)
	}
	if !strings.Contains(string(strict), `"statusLine"`) || strings.Contains(string(strict), "//") {
		t.Errorf("standardized output invalid:\n%s", strict)
	}
}

func TestSetTopLevelObjectEmptyAndMissingKey(t *testing.T) {
	for _, in := range [][]byte{nil, []byte(""), []byte("   \n\t")} {
		out, err := SetTopLevelObject(in, "statusLine", map[string]any{"type": "command", "command": "x"})
		if err != nil {
			t.Fatalf("SetTopLevelObject(%q): %v", in, err)
		}
		if !strings.Contains(string(out), `"statusLine"`) {
			t.Fatalf("empty document not treated as {}:\n%s", out)
		}
	}
	// Insert into a document that lacks the key: existing members and comments stay first-class.
	out, err := SetTopLevelObject([]byte("{\n  // keep\n  \"a\": 1\n}\n"), "statusLine", map[string]any{"command": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "// keep") || !strings.Contains(string(out), `"a": 1`) {
		t.Fatalf("insert lost unrelated member/comment:\n%s", out)
	}
}

func TestDeleteTopLevelKeyCommentOwnership(t *testing.T) {
	raw := []byte(sampleJSONC)
	before := bytes.Clone(raw)
	out, err := DeleteTopLevelKey(raw, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey: %v", err)
	}
	if !bytes.Equal(raw, before) {
		t.Fatalf("input buffer mutated:\n got: %q\nwant: %q", raw, before)
	}
	got := string(out)
	for _, want := range []string{"// header comment", `"enableAutoUpdate": true`, "// trailing"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lost %q:\n%s", want, got)
		}
	}
	for _, gone := range []string{"statusLine", "agent-hud", "// keep this comment"} {
		if strings.Contains(got, gone) {
			t.Errorf("output still contains %q (the removed member or its own leading comment):\n%s", gone, got)
		}
	}
	// Removing an absent key is a no-op that still produces a valid document.
	again, err := DeleteTopLevelKey(out, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey(absent): %v", err)
	}
	if string(again) != got {
		t.Fatalf("deleting an absent key changed the document:\n got: %q\nwant: %q", again, got)
	}
}

func TestJSONCHelpersRejectInvalidDocuments(t *testing.T) {
	// Documents hujson itself rejects, plus an array root (valid JSON, wrong shape for a settings file).
	malformed := [][]byte{
		[]byte("{ /* unterminated\n"),
		[]byte(`{"a": "b"`), // missing closing brace
	}
	for _, in := range malformed {
		if _, err := SetTopLevelObject(in, "k", 1); err == nil {
			t.Errorf("SetTopLevelObject(%q) err = nil, want failure", in)
		}
		if _, err := DeleteTopLevelKey(in, "k"); err == nil {
			t.Errorf("DeleteTopLevelKey(%q) err = nil, want failure", in)
		}
		if _, err := StandardizeToJSON(in); err == nil {
			t.Errorf("StandardizeToJSON(%q) err = nil, want failure", in)
		}
	}
	for _, in := range [][]byte{[]byte("[1, 2]"), []byte(`"scalar"`), []byte("null")} {
		if _, err := SetTopLevelObject(in, "k", 1); err == nil {
			t.Errorf("SetTopLevelObject(%q) err = nil, want non-object root failure", in)
		}
		if _, err := DeleteTopLevelKey(in, "k"); err == nil {
			t.Errorf("DeleteTopLevelKey(%q) err = nil, want non-object root failure", in)
		}
	}
	// A trailing comma is valid HuJSON: Set must succeed and produce a document hujson accepts.
	out, err := SetTopLevelObject([]byte(`{"a": 1,}`), "k", 1)
	if err != nil {
		t.Fatalf("SetTopLevelObject on trailing-comma document: %v", err)
	}
	if _, err := StandardizeToJSON(out); err != nil {
		t.Fatalf("edited trailing-comma document no longer parses: %v\n%s", err, out)
	}
}

// TestSetTopLevelValuePreservesCarriedComments: transplanting a value must keep the comments that
// traveled inside it (from a backup) as well as the member's own and unrelated comments.
func TestSetTopLevelValuePreservesCarriedComments(t *testing.T) {
	current := []byte("// header\n{\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/new/agent-hud render --host copilot\", \"padding\": 0 },\n  \"other\": 1 // keep\n}\n")
	backup := []byte("{\n  // restored line\n  \"statusLine\": {\n    \"command\": \"/old/other-hud\",\n    \"padding\": 2 // old padding\n  },\n  \"x\": 0\n}\n")
	doc, err := hujson.Parse(backup)
	if err != nil {
		t.Fatal(err)
	}
	obj := doc.Value.(*hujson.Object)
	var carried []byte
	for _, m := range obj.Members {
		if lit, ok := m.Name.Value.(hujson.Literal); ok && lit.String() == "statusLine" {
			carried = m.Value.Pack()
		}
	}
	if len(carried) == 0 {
		t.Fatal("no statusLine in backup")
	}
	before := string(current)
	out, err := SetTopLevelValue(current, "statusLine", carried, "\n  // restored line\n  ")
	if err != nil {
		t.Fatalf("SetTopLevelValue: %v", err)
	}
	got := string(out)
	if string(current) != before {
		t.Fatalf("input mutated")
	}
	// The value brings its own comments; the lead is the current member's to keep, so the backed-up
	// lead is not written in front of it (see TestSetTopLevelValueKeepsTheCurrentLead).
	for _, want := range []string{"// header", "// old padding", "/old/other-hud", "// keep", `"padding": 2`} {
		if !strings.Contains(got, want) {
			t.Errorf("output lost %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "agent-hud") || strings.Contains(got, `"padding": 0`) {
		t.Errorf("old value leaked into output:\n%s", got)
	}
	strict, err := StandardizeToJSON(out)
	if err != nil {
		t.Fatalf("result invalid: %v\n%s", err, got)
	}
	if !strings.Contains(string(strict), `"other": 1`) {
		t.Errorf("unrelated member lost:\n%s", strict)
	}
	// Inserting into a document that lacks the key works too.
	out2, err := SetTopLevelValue([]byte("{\n  \"a\": 1\n}\n"), "statusLine", carried, "// restored line\n")
	if err != nil {
		t.Fatal(err)
	}
	strict2, err := StandardizeToJSON(out2)
	if err != nil {
		t.Fatalf("insert produced invalid JSONC: %v\n%s", err, out2)
	}
	if !strings.Contains(string(strict2), "/old/other-hud") || !strings.Contains(string(strict2), `"a": 1`) {
		t.Errorf("insert lost content:\n%s", out2)
	}
	// Non-object roots and invalid values are rejected.
	for _, bad := range [][]byte{[]byte("[1]"), []byte("null")} {
		if _, err := SetTopLevelValue(bad, "k", []byte(`1`), ""); err == nil {
			t.Errorf("SetTopLevelValue(%q) err = nil, want failure", bad)
		}
	}
	if _, err := SetTopLevelValue([]byte("{}"), "k", []byte(`{not json`), ""); err == nil {
		t.Error("SetTopLevelValue with an invalid value err = nil, want failure")
	}
}

// Below: regression tests for the Copilot JSONC editor. Wire is SetTopLevelObject, the --replace
// restore is SetTopLevelValue and unwire is DeleteTopLevelKey.

const (
	// copilotStatusLineText is copilotStatusLineValue as the editor emits it (keys are sorted).
	copilotStatusLineText = "{\n    \"command\": \"agent-hud render --host copilot\",\n    \"padding\": 0,\n    \"type\": \"command\"\n  }"
	// carriedStatusLine is a backed-up third-party entry as restoreCommandHostEntry hands it over:
	// the packed value (inner comments included) and the member's Name.BeforeExtra as lead.
	carriedStatusLine = "{\n    \"type\": \"command\",\n    \"command\": \"/old/other-hud\",\n    \"padding\": 2 // old padding\n  }"
	carriedLead       = "\n  // old lead\n  "
)

var copilotStatusLineValue = map[string]any{"type": "command", "command": "agent-hud render --host copilot", "padding": 0}

// withCRLF rewrites a "\n" expectation to the "\r\n" a Windows document uses.
func withCRLF(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// assertParses fails when out is not a document hujson accepts.
func assertParses(t *testing.T, out []byte) {
	t.Helper()
	if _, err := StandardizeToJSON(out); err != nil {
		t.Fatalf("result does not parse: %v\n%q", err, string(out))
	}
}

func assertEq(t *testing.T, label string, got []byte, want string) {
	t.Helper()
	if string(got) != want {
		t.Errorf("%s:\n got: %q\nwant: %q", label, string(got), want)
	}
}

// mustDelete unwires key and fails the test when that does not succeed.
func mustDelete(t *testing.T, doc, key string) []byte {
	t.Helper()
	out, err := DeleteTopLevelKey([]byte(doc), key)
	if err != nil {
		t.Fatalf("DeleteTopLevelKey(%q): %v", doc, err)
	}
	return out
}

// TestSetTopLevelObjectKeepsEndOfLineCommentOnItsMember (defect A): hujson parks the last
// member's end-of-line comment in Object.AfterExtra. Appending after it used to re-emit the
// comment behind agent-hud's entry, and the later unwire then removed it with that entry.
func TestSetTopLevelObjectKeepsEndOfLineCommentOnItsMember(t *testing.T) {
	const in = "{\n  \"enableAutoUpdate\": true // keep\n}\n"
	const wantWired = "{\n  \"enableAutoUpdate\": true // keep\n,\n  \"statusLine\": {\n    \"command\": \"agent-hud render --host copilot\",\n    \"padding\": 0,\n    \"type\": \"command\"\n  }\n}\n"
	wired, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject: %v", err)
	}
	// The comment stays on the line of the member it annotates. A line comment runs to the end of
	// its line, so the comma that now follows that member is written on the next line.
	assertEq(t, "wire", wired, wantWired)
	assertParses(t, wired)
	if !strings.Contains(string(wired), `"enableAutoUpdate": true // keep`) {
		t.Errorf("end-of-line comment no longer sits on its member's line:\n%s", wired)
	}

	unwired, err := DeleteTopLevelKey(wired, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey: %v", err)
	}
	assertEq(t, "wire -> unwire", unwired, in)
	assertParses(t, unwired)

	// A trailing comma puts a comment written in front of it into the member's own AfterExtra. The
	// end-of-line comment is added there, never written over what the member already carries: the
	// earlier peel dropped "/* note */" from this document.
	const withNote = "{\n  \"enableAutoUpdate\": true /* note */, // keep\n}\n"
	wired, err = SetTopLevelObject([]byte(withNote), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject(trailing comma): %v", err)
	}
	// Both comments stay on the member's line. hujson writes one separator after the member's
	// extra, so the comma moves behind the comment. The document's trailing comma moves to the
	// appended member.
	assertEq(t, "wire with comment before the comma", wired,
		"{\n  \"enableAutoUpdate\": true /* note */ // keep\n,\n  \"statusLine\": "+copilotStatusLineText+",\n}\n")
	assertParses(t, wired)
	if !strings.Contains(string(wired), "/* note */") || !strings.Contains(string(wired), "// keep") {
		t.Errorf("a comment was dropped:\n%s", wired)
	}
	// Unwire puts the comment back on the member's line and the comma in front of it. It cannot go
	// back between the two comments: once both sit behind the value there is no telling where the
	// comma was written. That is the one layout a round trip does not return byte for byte; both
	// comments stay, and the document it settles on is a fixed point.
	const settled = "{\n  \"enableAutoUpdate\": true, /* note */ // keep\n}\n"
	back, err := DeleteTopLevelKey(wired, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey(trailing comma): %v", err)
	}
	assertEq(t, "wire -> unwire with comment before the comma", back, settled)
	again, err := SetTopLevelObject(back, "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject(settled): %v", err)
	}
	twice, err := DeleteTopLevelKey(again, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey(settled): %v", err)
	}
	assertEq(t, "a second round trip changes nothing", twice, settled)

	// Unwire on its own, for the layouts in which hujson's "remove" hands a comment along. A line
	// comment must never run into the closing brace, and a comment is folded back only when it ends
	// the line: an inline one written in front of the removed member keeps its comma, exactly as
	// the parser represents it.
	for _, tc := range []struct{ name, in, want string }{
		{"closing brace on the same line", "{\n  \"a\": 1 // keep\n, \"statusLine\": 1 }", "{\n  \"a\": 1 // keep\n, }\n"},
		{"closing brace on the same line, CRLF", "{\r\n  \"a\": 1 // keep\r\n, \"statusLine\": 1 }", "{\r\n  \"a\": 1 // keep\r\n, }\r\n"},
		// What is written behind the removed member on its own line goes with it, a block comment
		// exactly like a line comment: it described that setting, and left behind it sat on the
		// line of whichever member came in front of it. With the line gone, the comma of a line
		// that held nothing else goes too, as foldEndOfLineComment restores the parser's shape.
		{"block comment behind the removed member, on its line", "{\n  \"a\": 1 // keep\n,\n  \"statusLine\": 1 /* tail */\n}\n", "{\n  \"a\": 1 // keep\n}\n"},
		{"the same with a line comment", "{\n  \"a\": 1 // keep\n,\n  \"statusLine\": 1 // tail\n}\n", "{\n  \"a\": 1 // keep\n}\n"},
		{"inline comment keeps its comma", "{\n  \"a\": 1 /* keep */,\n  \"statusLine\": 1\n}\n", "{\n  \"a\": 1 /* keep */,\n}\n"},
	} {
		out := mustDelete(t, tc.in, "statusLine")
		assertEq(t, "DeleteTopLevelKey("+tc.name+")", out, tc.want)
		if _, err := StandardizeToJSON(out); err != nil {
			t.Errorf("DeleteTopLevelKey(%s): result does not parse: %v\n%q", tc.name, err, out)
		}
	}
}

// TestSetTopLevelValueAppendKeepsComments (defect C): the append branch of the restore path
// overwrote Object.AfterExtra, deleting the comments hujson keeps in front of the closing brace.
func TestSetTopLevelValueAppendKeepsComments(t *testing.T) {
	const restored = "\n  // old lead\n  \"statusLine\": " + carriedStatusLine + "\n"
	cases := []struct {
		name, in, want string
	}{
		{
			// A comment-only document: the file-level comment stays in front of the closing brace,
			// where hujson keeps it (it now follows the restored entry instead of preceding it).
			name: "comment only",
			in:   "{\n  // Copilot CLI settings. See docs.\n}\n",
			want: "{" + restored + "  // Copilot CLI settings. See docs.\n}\n",
		},
		{
			// The end-of-line comment stays with "b", it is not handed to the restored entry.
			name: "end-of-line comment on last member",
			in:   "{\n  \"a\": 2,\n  \"b\": 3 // keep\n}\n",
			want: "{\n  \"a\": 2,\n  \"b\": 3 // keep\n," + restored + "}\n",
		},
		{
			// A comment-only document: the file-level comment stays in front of the restored entry,
			// on the line of the opening brace where the user wrote it. hujson keeps it in the tail,
			// behind whatever member is last, where it would label the restored entry and travel
			// with it on the next append.
			name: "inline comment only",
			in:   "{ /* only a comment */ }",
			want: "{ /* only a comment */\n  // old lead\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			// Reachable via unwire when the current document no longer has statusLine and the
			// backup was written in a normally formatted file (whitespace-only lead).
			name: "whitespace-only lead",
			in:   "{\n  \"a\": 2,\n  \"b\": 3 // keep\n}\n",
			want: "{\n  \"a\": 2,\n  \"b\": 3 // keep\n,\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
	}
	for _, tc := range cases {
		lead := carriedLead
		if tc.name == "whitespace-only lead" {
			lead = "\n  "
		}
		out, err := SetTopLevelValue([]byte(tc.in), "statusLine", []byte(carriedStatusLine), lead)
		if err != nil {
			t.Fatalf("%s: SetTopLevelValue: %v", tc.name, err)
		}
		assertEq(t, tc.name, out, tc.want)
		assertParses(t, out)
	}
}

// TestSetTopLevelValueWhitespaceOnlyLeadIsNotAComment (defect B): the restore path passes the
// backed-up member's Name.BeforeExtra as lead. In a normally formatted file that is just layout
// ("\n  "); treating it as a comment overwrote the current member's leading comments and injected
// a blank line and an over-indentation. Only the value changes, whatever the lead holds.
func TestSetTopLevelValueWhitespaceOnlyLeadIsNotAComment(t *testing.T) {
	const cur = "{\n  \"a\": 2,\n\n  // keep my comment\n  \"statusLine\": { \"type\": \"command\", \"command\": \"/new/agent-hud render --host copilot\", \"padding\": 0 }\n}\n"
	const want = "{\n  \"a\": 2,\n\n  // keep my comment\n  \"statusLine\": " + carriedStatusLine + "\n}\n"
	for _, lead := range []string{"\n  ", "", "\r\n  ", " \t\n"} {
		out, err := SetTopLevelValue([]byte(cur), "statusLine", []byte(carriedStatusLine), lead)
		if err != nil {
			t.Fatalf("SetTopLevelValue(lead %q): %v", lead, err)
		}
		// Only the value changes: the member keeps its own leading comment and indentation.
		assertEq(t, fmt.Sprintf("lead %q", lead), out, want)
		assertParses(t, out)
	}

	// A lead that carries a real comment changes nothing either: the member keeps its own.
	out, err := SetTopLevelValue([]byte(cur), "statusLine", []byte(carriedStatusLine), carriedLead)
	if err != nil {
		t.Fatalf("SetTopLevelValue(real lead): %v", err)
	}
	assertEq(t, "real lead", out, want)
	assertParses(t, out)
	if strings.Contains(string(out), "agent-hud") || strings.Contains(string(out), "old lead") {
		t.Errorf("only the value may change; the backed-up lead is not written in:\n%s", out)
	}
}

// TestSetTopLevelValueKeepsTheCurrentLead: on a restore that finds the entry in the document only
// the value is swapped. wire put agent-hud's value into the very member the backup holds and left
// that member's lead where it was, so whatever stands in front of the entry now is either that lead
// or something written there since: both are the current document's. Writing the backed-up lead over
// it used to revert a comment the user had edited, to put a copy next to one they had kept, and to
// move a note on the opening brace line (or the user's own wording of it) onto a line of its own.
func TestSetTopLevelValueKeepsTheCurrentLead(t *testing.T) {
	const agentHud = "  \"statusLine\": {\n    \"command\": \"agent-hud render --host copilot\",\n    \"padding\": 0,\n    \"type\": \"command\"\n  },\n"
	for _, tc := range []struct{ name, current, lead string }{
		{
			// restoreCommandHostEntry hands over the whole lead of the backed-up member, which for
			// the first member begins on the brace line. The user has edited that line since.
			name:    "note on the brace line, edited since the wire",
			current: "{ /* file note, edited by me */\n" + agentHud + "  \"theme\": \"dark\"\n}\n",
			lead:    " /* file note */\n  ",
		},
		{
			name:    "note on the brace line, untouched",
			current: "{ /* file note */\n" + agentHud + "  \"theme\": \"dark\"\n}\n",
			lead:    " /* file note */\n  ",
		},
		{
			name:    "brace-line note and a lead comment in the backup, note edited since",
			current: "{ /* file note, edited by me */\n" + agentHud + "  \"theme\": \"dark\"\n}\n",
			lead:    " /* file note */\n  // old lead\n  ",
		},
		{
			name:    "line comment on the brace line, edited since the wire",
			current: "{ // file note, edited\n" + agentHud + "  \"theme\": \"dark\"\n}\n",
			lead:    " // file note\n  ",
		},
		{
			// A note put on the brace line after the wire stays when the backup has a lead comment.
			name:    "note added after the wire, the backup has a lead comment",
			current: "{ // my settings\n" + agentHud + "  \"theme\": \"dark\"\n}\n",
			lead:    "\n  // old lead\n  ",
		},
		{
			// A comment behind the previous member's comma is on that member's line, in the backup
			// and in the current document alike: nothing of it travels.
			name:    "comment behind the previous comma in the backup",
			current: "{\n  \"a\": 1, /* keep */\n  \"statusLine\": {\n    \"command\": \"agent-hud render --host copilot\"\n  },\n  \"theme\": \"dark\"\n}\n",
			lead:    " /* keep */\n  ",
		},
		{
			// The user replaced the lead comment while wired: their wording stays, the backup's
			// does not come back over it.
			name:    "lead comment edited since the wire",
			current: "{\n  \"a\": 1,\n\n  // keep my comment\n  \"statusLine\": {\n    \"command\": \"agent-hud render --host copilot\"\n  }\n}\n",
			lead:    "\n  // old lead\n  ",
		},
		{
			// Unchanged, with a comment added in front: the lead is not written a second time.
			name:    "a comment added in front of the unchanged lead",
			current: "{\n  // mine\n  // old lead\n  \"statusLine\": {\n    \"command\": \"agent-hud render --host copilot\"\n  }\n}\n",
			lead:    "\n  // old lead\n  ",
		},
		{
			name:    "lead comment deleted since the wire",
			current: "{\n  \"statusLine\": {\n    \"command\": \"agent-hud render --host copilot\"\n  }\n}\n",
			lead:    "\n  // old lead\n  ",
		},
		{
			// Re-indented since the wire: the lead keeps the document's indentation, tabs included.
			name:    "lead re-indented with tabs since the wire",
			current: "{\n\t// old lead\n\t\"statusLine\": {\n    \"command\": \"agent-hud render --host copilot\"\n  },\n\t\"theme\": \"dark\"\n}\n",
			lead:    "\n  // old lead\n  ",
		},
	} {
		// The lead, with only the value exchanged for the restored one.
		want := strings.Replace(tc.current,
			`"statusLine": {
    "command": "agent-hud render --host copilot",
    "padding": 0,
    "type": "command"
  }`, `"statusLine": `+carriedStatusLine, 1)
		if want == tc.current {
			want = strings.Replace(tc.current,
				`"statusLine": {
    "command": "agent-hud render --host copilot"
  }`, `"statusLine": `+carriedStatusLine, 1)
		}
		if want == tc.current || strings.Contains(want, "agent-hud") {
			t.Fatalf("%s: the test's expected document was not derived", tc.name)
		}
		tcWant := want
		for _, crlf := range []string{"", "\r"} {
			for _, bom := range []string{"", "\xef\xbb\xbf"} {
				current, lead, value := tc.current, tc.lead, carriedStatusLine
				if crlf != "" {
					current, lead, value, want = withCRLF(current), withCRLF(lead), withCRLF(value), withCRLF(tcWant)
				}
				name := fmt.Sprintf("%s (crlf=%q, bom=%d)", tc.name, crlf, len(bom))
				out, err := SetTopLevelValue([]byte(bom+current), "statusLine", []byte(value), lead)
				if err != nil {
					t.Fatalf("%s: SetTopLevelValue: %v", name, err)
				}
				assertEq(t, name, out, bom+want)
				assertParses(t, out)
			}
		}
	}
}

// TestSetTopLevelValueAppendCarriesTheLeadsOwnLines: when the document has no entry yet, the
// backed-up member is appended with the comments that sat on lines of their own in front of it.
// What stood on the line before those (the backup's note on its opening brace, a comment behind
// the previous member's comma) is that document's layout and is not carried, whether a line break
// separated it from the member's own line or the member followed on the same line. Every comment
// line is indented like the member that follows it.
func TestSetTopLevelValueAppendCarriesTheLeadsOwnLines(t *testing.T) {
	for _, tc := range []struct{ name, current, lead, want string }{
		{
			name:    "a lead comment on its own line",
			current: "{\n  \"a\": 1\n}\n",
			lead:    "\n  // old lead\n  ",
			want:    "{\n  \"a\": 1,\n  // old lead\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			name:    "the backup's note on its opening brace is not carried",
			current: "{\n  \"a\": 1\n}\n",
			lead:    " /* file note */\n  // old lead\n  ",
			want:    "{\n  \"a\": 1,\n  // old lead\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			name:    "only a note on the brace line",
			current: "{\n  \"a\": 1\n}\n",
			lead:    " /* file note */\n  ",
			want:    "{\n  \"a\": 1,\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			name:    "a comment behind the previous comma is not carried",
			current: "{\n  \"a\": 1\n}\n",
			lead:    " /* keep */\n  ",
			want:    "{\n  \"a\": 1,\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			// The backup was written on one line, member behind the brace and its note: the note
			// is the object's, and was carried onto a line of its own as if it introduced the member.
			name:    "a note on the brace line, the member behind it on the same line",
			current: "{\n  \"a\": 1\n}\n",
			lead:    " /* file note */ ",
			want:    "{\n  \"a\": 1,\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			name:    "two notes on the brace line, the member behind them",
			current: "{\n  \"a\": 1\n}\n",
			lead:    " /* a */ /* b */ ",
			want:    "{\n  \"a\": 1,\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			name:    "a note on the brace line that runs over two lines",
			current: "{\n  \"a\": 1\n}\n",
			lead:    " /* a\n     b */ ",
			want:    "{\n  \"a\": 1,\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			name:    "a comment behind the previous comma, the member behind it on the same line",
			current: "{\n  \"a\": 1\n}\n",
			lead:    " /* keep */ ",
			want:    "{\n  \"a\": 1,\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			// The member's own line starts with a line break: what follows it on that line, in
			// front of the name, introduces the member and travels.
			name:    "a comment on the member's own line, in front of its name",
			current: "{\n  \"a\": 1\n}\n",
			lead:    "\n  /* mine */ ",
			want:    "{\n  \"a\": 1,\n  /* mine */\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			name:    "a lead of several lines, a block comment among them",
			current: "{\n  \"a\": 1\n}\n",
			lead:    "\n  // first\n  /* second\n     continues */\n\n  ",
			want:    "{\n  \"a\": 1,\n  // first\n  /* second\n     continues */\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
		{
			// A blank line in front of the first comment is layout and stays (as a line holding
			// the member's indentation); the comments come out straight.
			name:    "a lead of several lines behind a blank line, indented with tabs",
			current: "{\n  \"a\": 1\n}\n",
			lead:    "\n\n\t// first\n\t/* second\n\t   continues */\n\t",
			want:    "{\n  \"a\": 1,\n  \n  // first\n  /* second\n     continues */\n  \"statusLine\": " + carriedStatusLine + "\n}\n",
		},
	} {
		for _, crlf := range []string{"", "\r"} {
			for _, bom := range []string{"", "\xef\xbb\xbf"} {
				current, lead, want := tc.current, tc.lead, tc.want
				if crlf != "" {
					current, lead, want = withCRLF(current), withCRLF(lead), withCRLF(want)
				}
				name := fmt.Sprintf("%s (crlf=%q, bom=%d)", tc.name, crlf, len(bom))
				out, err := SetTopLevelValue([]byte(bom+current), "statusLine", []byte(carriedStatusLine), lead)
				if err != nil {
					t.Fatalf("%s: SetTopLevelValue: %v", name, err)
				}
				assertEq(t, name, out, bom+want)
				assertParses(t, out)
			}
		}
	}
}

// TestDuplicateTopLevelKeyUsesLastAndDeleteRemovesAll (defect D): a JSON reader honors the LAST
// of duplicate names, so every editor must act on that one, and unwire must not leave one behind.
func TestDuplicateTopLevelKeyUsesLastAndDeleteRemovesAll(t *testing.T) {
	const dup = "{\n  \"statusLine\": { \"command\": \"agent-hud render --host copilot\" },\n  \"a\": 1 // keep\n,\n  \"statusLine\": { \"command\": \"/old/other-hud\" }\n}\n"
	value := map[string]any{"command": "agent-hud render --host copilot", "type": "command", "padding": 0}
	const wantValue = "{\n    \"command\": \"agent-hud render --host copilot\",\n    \"padding\": 0,\n    \"type\": \"command\"\n  }"

	// Wire replaces the entry in effect (the last one); the first is left as it was.
	out, err := SetTopLevelObject([]byte(dup), "statusLine", value)
	if err != nil {
		t.Fatalf("SetTopLevelObject: %v", err)
	}
	assertEq(t, "SetTopLevelObject", out, "{\n  \"statusLine\": { \"command\": \"agent-hud render --host copilot\" },\n  \"a\": 1 // keep\n,\n  \"statusLine\": "+wantValue+"\n}\n")
	assertParses(t, out)

	// The restore path swaps the value of the last one.
	out, err = SetTopLevelValue([]byte(dup), "statusLine", []byte(carriedStatusLine), "")
	if err != nil {
		t.Fatalf("SetTopLevelValue: %v", err)
	}
	assertEq(t, "SetTopLevelValue", out, "{\n  \"statusLine\": { \"command\": \"agent-hud render --host copilot\" },\n  \"a\": 1 // keep\n,\n  \"statusLine\": "+carriedStatusLine+"\n}\n")
	assertParses(t, out)

	// Unwire removes every member named statusLine; comments on unrelated members stay. The "a"
	// line is folded back to the way the parser represents a last member's end-of-line comment.
	out, err = DeleteTopLevelKey([]byte(dup), "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey: %v", err)
	}
	assertEq(t, "DeleteTopLevelKey", out, "{\n  \"a\": 1 // keep\n}\n")
	assertParses(t, out)
	if strings.Contains(string(out), "statusLine") || strings.Contains(string(out), "agent-hud") {
		t.Errorf("a duplicate survived unwire:\n%s", out)
	}

	// An absent key stays a no-op.
	again, err := DeleteTopLevelKey(out, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey(absent): %v", err)
	}
	assertEq(t, "DeleteTopLevelKey(absent)", again, string(out))

	// A removal in the middle leaves the following member's line exactly as it was, trailing
	// comma included: only a removal at the end folds an end-of-line comment back.
	const three = "{\n  \"statusLine\": 1,\n  \"b\": 2,\n  \"a\": 1 // keep\n,\n}\n"
	out, err = DeleteTopLevelKey([]byte(three), "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey(middle): %v", err)
	}
	assertEq(t, "DeleteTopLevelKey(middle)", out, "{\n  \"b\": 2,\n  \"a\": 1 // keep\n,\n}\n")
	assertParses(t, out)
}

// TestJSONCHelpersTolerateBOM (defect D2): Windows PowerShell 5.1 saves UTF-8 files with a BOM.
// hujson rejects it, which broke inspect/wire/unwire. The BOM is stripped before parsing and
// written back so the host keeps reading the file.
func TestJSONCHelpersTolerateBOM(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	const in = bom + "{\r\n  \"a\": 1\r\n}\r\n"
	wired := bom + withCRLF("{\n  \"a\": 1,\n  \"statusLine\": "+copilotStatusLineText+"\n}\n")

	out, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject: %v", err)
	}
	assertEq(t, "SetTopLevelObject", out, wired)
	assertParses(t, out)
	back, err := DeleteTopLevelKey(out, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey: %v", err)
	}
	assertEq(t, "wire -> unwire", back, in)

	out, err = SetTopLevelValue([]byte(in), "statusLine", []byte(carriedStatusLine), "")
	if err != nil {
		t.Fatalf("SetTopLevelValue: %v", err)
	}
	assertEq(t, "SetTopLevelValue", out, bom+withCRLF("{\n  \"a\": 1,\n  \"statusLine\": "+carriedStatusLine+"\n}\n"))
	assertParses(t, out)

	// StandardizeToJSON feeds encoding/json, which rejects a BOM too: it is dropped for good.
	strict, err := StandardizeToJSON([]byte(in))
	if err != nil {
		t.Fatalf("StandardizeToJSON: %v", err)
	}
	assertEq(t, "StandardizeToJSON", strict, "{\r\n  \"a\": 1\r\n}\r\n")
	if !json.Valid(strict) {
		t.Errorf("standardized output is not strict JSON:\n%q", strict)
	}

	// A file holding nothing but the BOM is an empty document, and keeps its BOM.
	out, err = SetTopLevelObject([]byte(bom), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject(BOM only): %v", err)
	}
	assertEq(t, "BOM only", out, bom+"{\n  \"statusLine\": "+copilotStatusLineText+"\n}\n")

	// Documents without a BOM never gain one.
	out, err = SetTopLevelObject([]byte("{}"), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject({}): %v", err)
	}
	if bytes.HasPrefix(out, []byte(bom)) {
		t.Errorf("a BOM was added to a document that had none:\n%q", out)
	}
}

// TestJSONCEditorsUseDocumentLineEnding (defect A, CRLF): text inserted into a "\r\n" document
// must use "\r\n" as well, and a wire -> unwire round trip must not leave a lone "\n" behind.
func TestJSONCEditorsUseDocumentLineEnding(t *testing.T) {
	const in = "{\r\n  \"enableAutoUpdate\": true,\r\n  \"a\": 1\r\n}\r\n"
	wired, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject: %v", err)
	}
	assertEq(t, "wire", wired, withCRLF("{\n  \"enableAutoUpdate\": true,\n  \"a\": 1,\n  \"statusLine\": "+copilotStatusLineText+"\n}\n"))
	assertParses(t, wired)

	// The restore path appends with the document's line ending too, lead comment included.
	restored, err := SetTopLevelValue([]byte("{\r\n  \"a\": 2\r\n}\r\n"), "statusLine", []byte(carriedStatusLine), "\r\n  // old lead\r\n  ")
	if err != nil {
		t.Fatalf("SetTopLevelValue: %v", err)
	}
	assertEq(t, "restore", restored, withCRLF("{\n  \"a\": 2,\n  // old lead\n  \"statusLine\": "+carriedStatusLine+"\n}\n"))
	assertParses(t, restored)

	// Round trips give the original bytes back: hujson's own "remove" drops the '\r' of the line
	// break after a removed member, which used to leave one lone "\n" in the unwired file.
	// The last case is the layout that triggers it: a trailing comma after the removed member.
	const trailingComma = "{\r\n  \"a\": 1,\r\n  \"statusLine\": 1,\r\n}\r\n"
	for _, src := range []string{string(wired), string(restored), trailingComma} {
		out := mustDelete(t, src, "statusLine")
		if n, cr := strings.Count(string(out), "\n"), strings.Count(string(out), "\r\n"); n != cr {
			t.Errorf("document mixes line endings (%d line feeds, %d CRLF):\n%q", n, cr, out)
		}
		assertParses(t, out)
	}
	// The trailing comma moves to the appended member and back.
	assertEq(t, "wire -> unwire (trailing comma)", mustDelete(t, trailingComma, "statusLine"), "{\r\n  \"a\": 1,\r\n}\r\n")
	back, err := DeleteTopLevelKey(wired, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey: %v", err)
	}
	assertEq(t, "wire -> unwire", back, in)

	// An end-of-line comment survives a CRLF round trip untouched as well.
	const withComment = "{\r\n  \"enableAutoUpdate\": true // keep\r\n}\r\n"
	wired, err = SetTopLevelObject([]byte(withComment), "statusLine", copilotStatusLineValue)
	if err != nil {
		t.Fatalf("SetTopLevelObject: %v", err)
	}
	back, err = DeleteTopLevelKey(wired, "statusLine")
	if err != nil {
		t.Fatalf("DeleteTopLevelKey: %v", err)
	}
	assertEq(t, "wire -> unwire with comment", back, withComment)
}

// TestWireUnwireRoundTripKeepsFooterComments covers the layouts a first version of the
// end-of-line fix got wrong: when the last user member carries an end-of-line comment AND comments
// of their own sit in front of the closing brace, unwire dropped those comments. hujson's "remove"
// hands whatever sits before the closing brace to a removed member that has no leading comment of
// its own and discards it with the member; agent-hud's entry never has one, so the tail must be
// kept explicitly. Every layout must come back byte for byte.
func TestWireUnwireRoundTripKeepsFooterComments(t *testing.T) {
	for _, in := range []string{
		"{\n  \"enableAutoUpdate\": true /* keep */\n  // Controls automatic updates.\n}\n",
		"{\n  \"enableAutoUpdate\": true // keep\n  // Controls automatic updates.\n}\n",
		"{\n  \"enableAutoUpdate\": true // keep\n  // footer\n}\n",
		"{\n  \"a\": 1,\n  \"enableAutoUpdate\": true // keep\n  // footer\n}\n",
		"{\n  \"enableAutoUpdate\": true /* keep */\n  /* footer */\n}\n",
		"{\n  // header\n  \"enableAutoUpdate\": true // keep\n  // footer\n\n}\n",
	} {
		wired, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("SetTopLevelObject(%q): %v", in, err)
		}
		assertParses(t, wired)
		// The end-of-line comment stays on the line of the member it annotates, not agent-hud's.
		if !strings.Contains(string(wired), "/* keep */\n,\n") && !strings.Contains(string(wired), "// keep\n,\n") {
			t.Errorf("end-of-line comment no longer ends its member's line:\n%q", wired)
		}
		back, err := DeleteTopLevelKey(wired, "statusLine")
		if err != nil {
			t.Fatalf("DeleteTopLevelKey(%q): %v", in, err)
		}
		assertEq(t, "wire -> unwire", back, in)
	}
	// CRLF variants of the same layouts.
	for _, in := range []string{
		"{\r\n  \"enableAutoUpdate\": true /* keep */\r\n  // Controls automatic updates.\r\n}\r\n",
		"{\r\n  \"a\": 1,\r\n  \"enableAutoUpdate\": true // keep\r\n  // footer\r\n}\r\n",
	} {
		wired, err := SetTopLevelObject([]byte(in), "statusLine", copilotStatusLineValue)
		if err != nil {
			t.Fatalf("SetTopLevelObject(%q): %v", in, err)
		}
		back, err := DeleteTopLevelKey(wired, "statusLine")
		if err != nil {
			t.Fatalf("DeleteTopLevelKey(%q): %v", in, err)
		}
		assertEq(t, "wire -> unwire (CRLF)", back, in)
	}
}

// TestSetTopLevelValueFollowsTheLineEndingOfItsDocument: the backup is packed as it was written,
// with "\r\n" when the file had that line ending at the wire. When the file was rewritten with "\n"
// while it was wired and the entry has to be appended again, the value and its lead follow the
// document: they used to keep their "\r\n" and leave a file with two line endings.
func TestSetTopLevelValueFollowsTheLineEndingOfItsDocument(t *testing.T) {
	const lfValue = "{\n    \"type\": \"command\",\n    \"command\": \"/old/other-hud\",\n    \"padding\": 2 // old padding\n  }"
	for _, tc := range []struct{ name, current, lead, want string }{
		{"appended behind a lead", "{\n  \"x\": 1\n}\n", "\r\n  // old lead\r\n  ",
			"{\n  \"x\": 1,\n  // old lead\n  \"statusLine\": " + lfValue + "\n}\n"},
		{"swapped in", "{\n  \"statusLine\": 1\n}\n", "\r\n  ",
			"{\n  \"statusLine\": " + lfValue + "\n}\n"},
		{"swapped in, a note behind the value", "{\n  \"statusLine\": 1 // keep\n}\n", "\r\n  ",
			"{\n  \"statusLine\": " + lfValue + " // keep\n}\n"},
	} {
		for _, bom := range []string{"", "\xef\xbb\xbf"} {
			out, err := SetTopLevelValue([]byte(bom+tc.current), "statusLine", []byte(withCRLF(lfValue)), tc.lead)
			if err != nil {
				t.Fatalf("%s: SetTopLevelValue: %v", tc.name, err)
			}
			assertEq(t, tc.name, out, bom+tc.want)
			assertParses(t, out)
		}
	}
	// The other way round, which has always held: a value packed from an LF backup goes into a
	// "\r\n" document with "\r\n".
	out, err := SetTopLevelValue([]byte("{\r\n  \"x\": 1\r\n}\r\n"), "statusLine", []byte(lfValue), "\n  // old lead\n  ")
	if err != nil {
		t.Fatalf("SetTopLevelValue (CRLF document): %v", err)
	}
	assertEq(t, "CRLF document", out, withCRLF("{\n  \"x\": 1,\n  // old lead\n  \"statusLine\": "+lfValue+"\n}\n"))
}

// TestSetTopLevelValueDoesNotDoubleCarriageReturns pins useLineEnding as idempotent: a value
// packed from a CRLF document already carries "\r\n", and rewriting its "\n" again produced
// "\r\r\n" inside the restored statusLine, growing with every re-transplant.
func TestSetTopLevelValueDoesNotDoubleCarriageReturns(t *testing.T) {
	// A value exactly as restoreCommandHostEntry packs it from a CRLF backup.
	crlfValue := "{\r\n    \"type\": \"command\",\r\n    \"command\": \"/old/other-hud\",\r\n    \"padding\": 2 // old padding\r\n  }"
	for _, cur := range []string{"{\r\n  \"statusLine\": 1\r\n}\r\n", "{\r\n  \"x\": 1\r\n}\r\n"} {
		out, err := SetTopLevelValue([]byte(cur), "statusLine", []byte(crlfValue), "\r\n  ")
		if err != nil {
			t.Fatalf("SetTopLevelValue(%q): %v", cur, err)
		}
		if bytes.Contains(out, []byte("\r\r\n")) {
			t.Errorf("carriage return doubled:\n%q", out)
		}
		assertParses(t, out)
		if n, cr := strings.Count(string(out), "\n"), strings.Count(string(out), "\r\n"); n != cr {
			t.Errorf("document mixes line endings:\n%q", out)
		}
	}
	// Transplanting the value again out of the result must be stable, not compound.
	first, err := SetTopLevelValue([]byte("{\r\n  \"x\": 1\r\n}\r\n"), "statusLine", []byte(crlfValue), "")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := hujson.Parse(first)
	if err != nil {
		t.Fatal(err)
	}
	var packed []byte
	for _, m := range doc.Value.(*hujson.Object).Members {
		if lit, ok := m.Name.Value.(hujson.Literal); ok && lit.String() == "statusLine" {
			packed = m.Value.Pack()
		}
	}
	second, err := SetTopLevelValue([]byte("{\r\n  \"x\": 1\r\n}\r\n"), "statusLine", packed, "")
	if err != nil {
		t.Fatal(err)
	}
	assertEq(t, "second transplant", second, string(first))

	// A comment-only document keeps its comment when a value is appended and removed again.
	const commentOnly = "{ /* only a comment */ }"
	wired, err := SetTopLevelValue([]byte(commentOnly), "statusLine", []byte(crlfValue), "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wired), "/* only a comment */") {
		t.Errorf("comment before the closing brace lost:\n%q", wired)
	}
	back := mustDelete(t, string(wired), "statusLine")
	if !strings.Contains(string(back), "/* only a comment */") {
		t.Errorf("comment before the closing brace lost after unwire:\n%q", back)
	}
}
